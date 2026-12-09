package flow

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"path"

	"strconv"
	"strings"
	"time"

	"golang.org/x/crypto/curve25519"
	"routehelm/internal/lazyre"
)

var errWaitingSingBoxChoice = errors.New("waiting_choice: existing sing-box detected")

var rePortRangeSpan = lazyre.Regexp{Pattern: `(\d{2,5})\s*[-~:]\s*(\d{2,5})`}
var reExplicitPortMap = lazyre.Regexp{Pattern: `(\d{1,5})\s*(?:→|->|=>)\s*(\d{1,5})`}

// SingBoxInboundSummary describes one non-secret inbound entry parsed from /etc/sing-box/config.json.
type SingBoxInboundSummary struct {
	Type           string `json:"type"`
	Tag            string `json:"tag,omitempty"`
	ListenPort     int    `json:"listenPort"`
	SNI            string `json:"sni,omitempty"`
	RealityEnabled bool   `json:"realityEnabled,omitempty"`
}

// SingBoxParsedConfig holds public metadata + private extracted secrets from an existing sing-box config.
// Secret fields carry json:"-" so they can never be accidentally serialized.
type SingBoxParsedConfig struct {
	Inbounds         []SingBoxInboundSummary `json:"inbounds"`
	ProtocolSummary  string                  `json:"protocolSummary"`
	VLESSPort        int                     `json:"vlessPort,omitempty"`
	VLESSFlow        string                  `json:"vlessFlow,omitempty"`
	VLESSSNI         string                  `json:"vlessSni,omitempty"`
	VLESSReality     bool                    `json:"vlessReality,omitempty"`
	VLESSPublicKey   string                  `json:"vlessRealityPublicKey,omitempty"`
	VLESSShortID     string                  `json:"vlessRealityShortId,omitempty"`
	AnyTLSPort       int                     `json:"anytlsPort,omitempty"`
	AnyTLSSNI        string                  `json:"anytlsSni,omitempty"`
	AnyTLSReality    bool                    `json:"anytlsReality,omitempty"`
	AnyTLSPublicKey  string                  `json:"anytlsRealityPublicKey,omitempty"`
	AnyTLSShortID    string                  `json:"anytlsRealityShortId,omitempty"`
	RealityServer    string                  `json:"realityServer,omitempty"`
	RealityPublicKey string                  `json:"realityPublicKey,omitempty"`
	RealityShortID   string                  `json:"realityShortId,omitempty"`

	vlessUUID      string `json:"-"`
	anytlsPassword string `json:"-"`
	realityPrivKey string `json:"-"`
}

// ZeroSecrets wipes in-memory secret strings best-effort after sealing into Vault.
func (c *SingBoxParsedConfig) ZeroSecrets() {
	if c == nil {
		return
	}
	c.vlessUUID = ""
	c.anytlsPassword = ""
	c.realityPrivKey = ""
}

func (c SingBoxParsedConfig) hasReusableVLESS() bool {
	if c.VLESSPort <= 0 || strings.TrimSpace(c.vlessUUID) == "" {
		return false
	}
	pub := strings.TrimSpace(c.VLESSPublicKey)
	sid := strings.TrimSpace(c.VLESSShortID)
	if pub == "" && c.VLESSReality {
		pub = strings.TrimSpace(c.RealityPublicKey)
	}
	if sid == "" && c.VLESSReality {
		sid = strings.TrimSpace(c.RealityShortID)
	}
	return pub != "" && sid != ""
}

func (c SingBoxParsedConfig) hasReusableAnyTLS() bool {
	return c.AnyTLSPort > 0 && strings.TrimSpace(c.anytlsPassword) != ""
}

// HasReusableEndpoint reports whether at least one VLESS or AnyTLS inbound satisfies
// the exact outbound requirements needed by Step 4 speedtest & subscription registration.
func (c SingBoxParsedConfig) HasReusableEndpoint() bool {
	return c.hasReusableVLESS() || c.hasReusableAnyTLS()
}

// SingBoxRemoteProbe holds the result of probing sing-box on a remote VPS.
type SingBoxRemoteProbe struct {
	Installed        bool
	Running          bool
	Version          string
	BinaryPath       string
	ConfigPath       string
	VLESSPublicPort  int
	AnyTLSPublicPort int
	Parsed           SingBoxParsedConfig
}

// DeriveRealityPublicKey computes the X25519 Reality client public_key (RawURLEncoding)
// from a sing-box server tls.reality.private_key so existing secondhand sing-box configs
// (which store only private_key on disk) can be speedtested & subscribed directly.
func DeriveRealityPublicKey(privateKeyB64 string) (string, error) {
	trimmed := strings.TrimSpace(privateKeyB64)
	if trimmed == "" {
		return "", errors.New("empty reality private_key")
	}
	var privBytes []byte
	var decErr error
	for _, enc := range []*base64.Encoding{
		base64.RawURLEncoding,
		base64.URLEncoding,
		base64.RawStdEncoding,
		base64.StdEncoding,
	} {
		privBytes, decErr = enc.DecodeString(trimmed)
		if decErr == nil && len(privBytes) == 32 {
			break
		}
	}
	if len(privBytes) != 32 {
		return "", fmt.Errorf("invalid reality private_key length %d (expected 32 bytes)", len(privBytes))
	}
	defer func() {
		for i := range privBytes {
			privBytes[i] = 0
		}
	}()

	pubBytes, err := curve25519.X25519(privBytes, curve25519.Basepoint)
	if err != nil {
		return "", fmt.Errorf("derive x25519 public key: %w", err)
	}
	return base64.RawURLEncoding.EncodeToString(pubBytes), nil
}

type rawSingBoxConfigDoc struct {
	Inbounds []rawSingBoxInbound `json:"inbounds"`
}

type rawSingBoxInbound struct {
	Type       string          `json:"type"`
	Tag        string          `json:"tag"`
	ListenPort int             `json:"listen_port"`
	Users      []rawSingBoxUsr `json:"users"`
	TLS        *rawSingBoxTLS  `json:"tls"`
}

type rawSingBoxUsr struct {
	Name     string `json:"name"`
	UUID     string `json:"uuid"`
	Password string `json:"password"`
	Flow     string `json:"flow"`
}

type rawSingBoxTLS struct {
	Enabled    bool               `json:"enabled"`
	ServerName string             `json:"server_name"`
	Reality    *rawSingBoxReality `json:"reality"`
}

type rawSingBoxReality struct {
	Enabled    bool            `json:"enabled"`
	PrivateKey string          `json:"private_key"`
	PublicKey  string          `json:"public_key"`
	ShortID    json.RawMessage `json:"short_id"`
	Handshake  struct {
		Server string `json:"server"`
	} `json:"handshake"`
}

// stripJSONCComments strips // and /* */ comments outside string literals so hand-edited sing-box JSONC configs parse cleanly.
func stripJSONCComments(src []byte) []byte {
	out := make([]byte, 0, len(src))
	inStr := false
	escaped := false
	for i := 0; i < len(src); i++ {
		c := src[i]
		if inStr {
			out = append(out, c)
			if escaped {
				escaped = false
			} else if c == '\\' {
				escaped = true
			} else if c == '"' {
				inStr = false
			}
			continue
		}
		if c == '"' {
			inStr = true
			out = append(out, c)
			continue
		}
		if c == '/' && i+1 < len(src) {
			if src[i+1] == '/' {
				i += 2
				for i < len(src) && src[i] != '\n' {
					i++
				}
				if i < len(src) {
					out = append(out, '\n')
				}
				continue
			}
			if src[i+1] == '*' {
				i += 2
				for i+1 < len(src) && !(src[i] == '*' && src[i+1] == '/') {
					if src[i] == '\n' {
						out = append(out, '\n')
					}
					i++
				}
				i++
				continue
			}
		}
		out = append(out, c)
	}
	return out
}

func parseShortIDFirst(raw json.RawMessage) string {
	if len(bytes.TrimSpace(raw)) == 0 {
		return ""
	}
	var single string
	if err := json.Unmarshal(raw, &single); err == nil {
		return strings.TrimSpace(single)
	}
	var list []string
	if err := json.Unmarshal(raw, &list); err == nil {
		for _, item := range list {
			if strings.TrimSpace(item) != "" {
				return strings.TrimSpace(item)
			}
		}
	}
	return ""
}

// ParseExistingSingBoxConfig extracts active inbound metadata and derives Reality client public_key from private_key.
func ParseExistingSingBoxConfig(rawJSON []byte) (SingBoxParsedConfig, error) {
	cleaned := bytes.TrimSpace(stripJSONCComments(rawJSON))
	if len(cleaned) == 0 {
		return SingBoxParsedConfig{}, errors.New("empty sing-box config")
	}
	var doc rawSingBoxConfigDoc
	if err := json.Unmarshal(cleaned, &doc); err != nil {
		return SingBoxParsedConfig{}, fmt.Errorf("parse sing-box config: %w", err)
	}

	var out SingBoxParsedConfig
	var summaryParts []string

	for _, ib := range doc.Inbounds {
		ibType := strings.ToLower(strings.TrimSpace(ib.Type))
		if ibType == "" || ibType == "direct" || ibType == "mixed" || ibType == "tun" || ib.ListenPort <= 0 {
			continue
		}
		sni := ""
		realityOn := false
		privKey := ""
		pubKey := ""
		shortID := ""
		if ib.TLS != nil && ib.TLS.Enabled {
			sni = strings.TrimSpace(ib.TLS.ServerName)
			if ib.TLS.Reality != nil && ib.TLS.Reality.Enabled {
				realityOn = true
				privKey = strings.TrimSpace(ib.TLS.Reality.PrivateKey)
				pubKey = strings.TrimSpace(ib.TLS.Reality.PublicKey)
				shortID = parseShortIDFirst(ib.TLS.Reality.ShortID)
				if sni == "" {
					sni = strings.TrimSpace(ib.TLS.Reality.Handshake.Server)
				}
			}
		}

		out.Inbounds = append(out.Inbounds, SingBoxInboundSummary{
			Type:           ibType,
			Tag:            strings.TrimSpace(ib.Tag),
			ListenPort:     ib.ListenPort,
			SNI:            sni,
			RealityEnabled: realityOn,
		})

		label := strings.ToUpper(ibType)
		switch ibType {
		case "vless":
			label = "VLESS"
		case "anytls":
			label = "AnyTLS"
		case "hysteria2":
			label = "Hysteria2"
		case "shadowsocks":
			label = "Shadowsocks"
		}
		if realityOn {
			label += " + Reality"
		}
		part := fmt.Sprintf("%s :%d", label, ib.ListenPort)
		if sni != "" {
			part += fmt.Sprintf(" (sni: %s)", sni)
		}
		summaryParts = append(summaryParts, part)

		derivedPub := ""
		if realityOn {
			if pubKey != "" {
				derivedPub = pubKey
			} else if privKey != "" {
				if derived, derr := DeriveRealityPublicKey(privKey); derr == nil {
					derivedPub = derived
				}
			}
		}

		if realityOn && out.RealityPublicKey == "" && derivedPub != "" {
			out.RealityPublicKey = derivedPub
			if privKey != "" {
				out.realityPrivKey = privKey
			}
			if out.RealityServer == "" && sni != "" {
				out.RealityServer = sni
			}
			if out.RealityShortID == "" && shortID != "" {
				out.RealityShortID = shortID
			}
		}

		switch ibType {
		case "vless":
			if out.VLESSPort == 0 && len(ib.Users) > 0 && strings.TrimSpace(ib.Users[0].UUID) != "" {
				out.VLESSPort = ib.ListenPort
				out.vlessUUID = strings.TrimSpace(ib.Users[0].UUID)
				out.VLESSFlow = strings.TrimSpace(ib.Users[0].Flow)
				out.VLESSSNI = sni
				out.VLESSReality = realityOn
				if realityOn {
					out.VLESSPublicKey = derivedPub
					out.VLESSShortID = shortID
				}
				if out.RealityServer == "" && sni != "" {
					out.RealityServer = sni
				}
			}
		case "anytls":
			if out.AnyTLSPort == 0 && len(ib.Users) > 0 && strings.TrimSpace(ib.Users[0].Password) != "" {
				out.AnyTLSPort = ib.ListenPort
				out.anytlsPassword = strings.TrimSpace(ib.Users[0].Password)
				out.AnyTLSSNI = sni
				out.AnyTLSReality = realityOn
				if realityOn {
					out.AnyTLSPublicKey = derivedPub
					out.AnyTLSShortID = shortID
				}
				if out.RealityServer == "" && sni != "" {
					out.RealityServer = sni
				}
			}
		}
	}

	out.ProtocolSummary = strings.Join(summaryParts, " · ")
	return out, nil
}

// NormalizeDeployProtocols normalizes a comma/space-separated protocol selector
// (default "anytls"; choices: "anytls", "vless", "hy2") matching singbox-deploy's sb_normalize_protocols.
func NormalizeDeployProtocols(raw string) (canonical string, hasAnyTLS, hasVLESS, hasHy2 bool, err error) {
	cleaned := strings.NewReplacer(",", " ", ";", " ").Replace(strings.TrimSpace(raw))
	if cleaned == "" {
		return "anytls", true, false, false, nil
	}
	tokens := strings.Fields(cleaned)
	if len(tokens) == 0 {
		return "anytls", true, false, false, nil
	}
	for _, tok := range tokens {
		switch strings.ToLower(tok) {
		case "anytls", "anytls-reality":
			hasAnyTLS = true
		case "vless", "vless-reality", "vless-vision":
			hasVLESS = true
		case "hy2", "hysteria2":
			hasHy2 = true
		default:
			return "", false, false, false, fmt.Errorf("unsupported deploy protocol %q (expected anytls, vless or hy2)", tok)
		}
	}
	var parts []string
	if hasAnyTLS {
		parts = append(parts, "anytls")
	}
	if hasVLESS {
		parts = append(parts, "vless")
	}
	if hasHy2 {
		parts = append(parts, "hy2")
	}
	return strings.Join(parts, ","), hasAnyTLS, hasVLESS, hasHy2, nil
}

// AllocateNATSafeProtocolPorts resolves enabled protocol ports against an optional NAT port range.
// Disabled protocols return 0; on a single-port NAT host with multiple TCP protocols requested,
// gracefully falls back to a single protocol rather than failing with a port conflict.
func AllocateNATSafeProtocolPorts(portRange, protocols string, reqAnyTLS, reqVLESS, reqHy2 int) (canonicalProtos string, anytlsPort, vlessPort, hy2Port int, err error) {
	canonicalProtos, hasAnyTLS, hasVLESS, hasHy2, err := NormalizeDeployProtocols(protocols)
	if err != nil {
		return "", 0, 0, 0, err
	}
	trimmedRange := strings.TrimSpace(portRange)
	m := rePortRangeSpan.FindStringSubmatch(trimmedRange)
	hasNATBounds := trimmedRange != "" && len(m) >= 3
	var lo, hi int
	if hasNATBounds {
		var err1, err2 error
		lo, err1 = strconv.Atoi(m[1])
		hi, err2 = strconv.Atoi(m[2])
		if err1 != nil || err2 != nil || lo <= 0 || hi < lo || hi > 65535 {
			return "", 0, 0, 0, fmt.Errorf("invalid host NAT port range %q", portRange)
		}
		if hasAnyTLS && reqAnyTLS > 0 && (reqAnyTLS < lo || reqAnyTLS > hi) {
			return "", 0, 0, 0, fmt.Errorf("AnyTLS port %d is outside host NAT port range %d-%d", reqAnyTLS, lo, hi)
		}
		if hasVLESS && reqVLESS > 0 && (reqVLESS < lo || reqVLESS > hi) {
			return "", 0, 0, 0, fmt.Errorf("VLESS port %d is outside host NAT port range %d-%d", reqVLESS, lo, hi)
		}
		if hasHy2 && reqHy2 > 0 && (reqHy2 < lo || reqHy2 > hi) {
			return "", 0, 0, 0, fmt.Errorf("Hysteria2 port %d is outside host NAT port range %d-%d", reqHy2, lo, hi)
		}
	}

	if hasAnyTLS && hasVLESS {
		vp, ap, aerr := AllocateNATSafePorts(portRange, reqVLESS, reqAnyTLS)
		if aerr != nil {
			return "", 0, 0, 0, aerr
		}
		vlessPort = vp
		anytlsPort = ap
		if anytlsPort == 0 {
			hasAnyTLS = false
		}
	} else if hasAnyTLS {
		if reqAnyTLS > 0 {
			anytlsPort = reqAnyTLS
		} else if hasNATBounds {
			anytlsPort = lo
		} else {
			anytlsPort = 10443
		}
	} else if hasVLESS {
		if reqVLESS > 0 {
			vlessPort = reqVLESS
		} else if hasNATBounds {
			vlessPort = lo
		} else {
			vlessPort = 11443
		}
	}

	if hasHy2 {
		if reqHy2 > 0 {
			hy2Port = reqHy2
		} else if hasNATBounds {
			hy2Port = lo
			for cand := lo; cand <= hi; cand++ {
				if cand != anytlsPort && cand != vlessPort {
					hy2Port = cand
					break
				}
			}
		} else {
			hy2Port = 12443
		}
	}

	var active []string
	if hasAnyTLS && anytlsPort > 0 {
		active = append(active, "anytls")
	}
	if hasVLESS && vlessPort > 0 {
		active = append(active, "vless")
	}
	if hasHy2 && hy2Port > 0 {
		active = append(active, "hy2")
	}
	return strings.Join(active, ","), anytlsPort, vlessPort, hy2Port, nil
}

// AllocateNATSafePorts resolves VLESS & AnyTLS ports against an optional NAT port range (e.g. "30100-30120").
// When requested ports are 0 (auto), selects two distinct ports inside the NAT range (or 11443/10443 on public IP).
// When explicit non-zero ports fall outside an active NAT port range, returns a clear diagnostic error.
func AllocateNATSafePorts(portRange string, reqVLESS, reqAnyTLS int) (vlessPort, anytlsPort int, err error) {
	trimmedRange := strings.TrimSpace(portRange)
	if trimmedRange == "" {
		v := reqVLESS
		if v <= 0 {
			v = 11443
		}
		a := reqAnyTLS
		if a <= 0 {
			a = 10443
		}
		if a == v {
			a = v + 1
		}
		return v, a, nil
	}

	m := rePortRangeSpan.FindStringSubmatch(trimmedRange)
	if len(m) < 3 {
		v := reqVLESS
		if v <= 0 {
			v = 11443
		}
		a := reqAnyTLS
		if a <= 0 {
			a = 10443
		}
		return v, a, nil
	}
	lo, err1 := strconv.Atoi(m[1])
	hi, err2 := strconv.Atoi(m[2])
	if err1 != nil || err2 != nil || lo <= 0 || hi < lo || hi > 65535 {
		return 0, 0, fmt.Errorf("invalid host NAT port range %q", portRange)
	}

	if reqVLESS > 0 && (reqVLESS < lo || reqVLESS > hi) {
		return 0, 0, fmt.Errorf("VLESS port %d is outside host NAT port range %d-%d", reqVLESS, lo, hi)
	}
	if reqAnyTLS > 0 && (reqAnyTLS < lo || reqAnyTLS > hi) {
		return 0, 0, fmt.Errorf("AnyTLS port %d is outside host NAT port range %d-%d", reqAnyTLS, lo, hi)
	}

	vlessPort = reqVLESS
	if vlessPort <= 0 {
		if hi-lo >= 2 {
			vlessPort = lo + 1
		} else {
			vlessPort = lo
		}
	}
	anytlsPort = reqAnyTLS
	if anytlsPort <= 0 {
		for cand := lo + 2; cand <= hi; cand++ {
			if cand != vlessPort {
				anytlsPort = cand
				break
			}
		}
		if anytlsPort <= 0 {
			for cand := lo; cand <= hi; cand++ {
				if cand != vlessPort {
					anytlsPort = cand
					break
				}
			}
		}
	}
	if anytlsPort <= 0 || anytlsPort == vlessPort {
		return vlessPort, 0, nil
	}
	return vlessPort, anytlsPort, nil
}

// ProbeRemoteSingBox performs a read-only check on the remote host to detect an existing sing-box
// installation and parse its /etc/sing-box/config.json over a suppressed channel (zero secrets on stdout).
func (r *Runner) ProbeRemoteSingBox(ctx context.Context, hostID string, timeout time.Duration) (SingBoxRemoteProbe, error) {
	if r.ssh == nil {
		return SingBoxRemoteProbe{}, errors.New("ssh port unavailable")
	}
	if timeout <= 0 {
		timeout = 20 * time.Second
	}

	nonce := newFastExecNonce()
	marker := "__RH_SBPROBE_" + nonce

	probeScript := `set -u
SB_BIN=""
for cand in /usr/local/bin/sing-box /opt/singbox/core/sing-box /usr/bin/sing-box; do
  if [ -x "$cand" ]; then SB_BIN="$cand"; break; fi
done
if [ -z "$SB_BIN" ] && command -v sing-box >/dev/null 2>&1; then
  SB_BIN="$(command -v sing-box)"
fi
SB_VER=""
if [ -n "$SB_BIN" ]; then
  SB_VER="$("$SB_BIN" version 2>/dev/null | awk 'NR==1{for(i=1;i<=NF;i++) if ($i ~ /^[0-9]+\.[0-9]+/) {print $i; exit}}')"
fi
SB_RUN="false"
if command -v systemctl >/dev/null 2>&1 && systemctl is-active --quiet sing-box 2>/dev/null; then
  SB_RUN="true"
elif command -v rc-service >/dev/null 2>&1 && rc-service sing-box status >/dev/null 2>&1; then
  SB_RUN="true"
elif command -v pgrep >/dev/null 2>&1 && pgrep -x sing-box >/dev/null 2>&1; then
  SB_RUN="true"
elif grep -ql '^sing-box$' /proc/[0-9]*/comm 2>/dev/null; then
  SB_RUN="true"
fi
CFG_PATH=""
for cp in /etc/sing-box/config.json /usr/local/etc/sing-box/config.json; do
  if [ -s "$cp" ]; then CFG_PATH="$cp"; break; fi
done
VLESS_PUB=""
ANYTLS_PUB=""
if [ -n "$CFG_PATH" ]; then
  CRED_ENV="$(dirname "$CFG_PATH")/credentials.env"
  if [ -r "$CRED_ENV" ]; then
    VLESS_PUB="$(awk -F= '/^VLESS_PUBLIC_PORT=/{gsub(/[^0-9]/,"",$2); print $2; exit}' "$CRED_ENV" 2>/dev/null || true)"
    ANYTLS_PUB="$(awk -F= '/^ANYTLS_PUBLIC_PORT=/{gsub(/[^0-9]/,"",$2); print $2; exit}' "$CRED_ENV" 2>/dev/null || true)"
  fi
fi
printf 'INSTALLED=%s\nRUNNING=%s\nVERSION=%s\nBIN=%s\nCFG=%s\nVLESS_PUBLIC_PORT=%s\nANYTLS_PUBLIC_PORT=%s\n' \
  "$([ -n "$SB_BIN" ] && echo true || echo false)" "$SB_RUN" "$SB_VER" "$SB_BIN" "$CFG_PATH" "$VLESS_PUB" "$ANYTLS_PUB"
`
	var probeOut SingBoxRemoteProbe
	var rawCfg []byte

	if fastPort, ok := r.ssh.(FastSSHPort); ok {
		fastScript := probeScript + fmt.Sprintf(`
printf '%%s\n' %s
if [ -n "$CFG_PATH" ] && [ -r "$CFG_PATH" ]; then
  if command -v base64 >/dev/null 2>&1; then
    printf '__RH_SBCFG_B64:'
    base64 < "$CFG_PATH" | tr -d '\r\n'
    printf '\n'
  elif command -v openssl >/dev/null 2>&1; then
    printf '__RH_SBCFG_B64:'
    openssl base64 -A < "$CFG_PATH" | tr -d '\r\n'
    printf '\n'
  fi
fi
`, ShellQuote(marker))
		res, err := fastPort.ExecStreamFast(ctx, hostID, "sh -s", strings.NewReader(fastScript), marker, timeout, false, nil)
		if err != nil {
			return SingBoxRemoteProbe{}, err
		}
		parseProbeKeyLines(res.Stdout, &probeOut)
		if idx := strings.Index(res.MetaOutput, "__RH_SBCFG_B64:"); idx >= 0 {
			line := res.MetaOutput[idx+len("__RH_SBCFG_B64:"):]
			if nl := strings.IndexAny(line, "\r\n"); nl >= 0 {
				line = line[:nl]
			}
			if decoded, derr := base64.StdEncoding.DecodeString(strings.TrimSpace(line)); derr == nil {
				rawCfg = decoded
			}
		}
	} else {
		res, err := r.ssh.ExecStream(ctx, hostID, probeScript, timeout, false, nil)
		if err != nil {
			return SingBoxRemoteProbe{}, err
		}
		parseProbeKeyLines(res.Stdout, &probeOut)
	}

	if len(rawCfg) == 0 && probeOut.ConfigPath != "" {
		if b, rerr := r.ssh.ReadFile(ctx, hostID, probeOut.ConfigPath, maxSecretsFileReadBytes); rerr == nil {
			rawCfg = b
		}
	}

	if len(bytes.TrimSpace(rawCfg)) > 0 {
		parsed, perr := ParseExistingSingBoxConfig(rawCfg)
		for i := range rawCfg {
			rawCfg[i] = 0
		}
		if perr == nil {
			probeOut.Parsed = parsed
		}
	}
	return probeOut, nil
}

func parseProbeKeyLines(stdout string, out *SingBoxRemoteProbe) {
	for _, raw := range strings.Split(stdout, "\n") {
		line := strings.TrimSpace(raw)
		k, v, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		switch strings.TrimSpace(k) {
		case "INSTALLED":
			out.Installed = strings.EqualFold(strings.TrimSpace(v), "true")
		case "RUNNING":
			out.Running = strings.EqualFold(strings.TrimSpace(v), "true")
		case "VERSION":
			out.Version = strings.TrimSpace(v)
		case "BIN":
			out.BinaryPath = strings.TrimSpace(v)
		case "CFG":
			out.ConfigPath = strings.TrimSpace(v)
		case "VLESS_PUBLIC_PORT":
			if p, perr := strconv.Atoi(strings.TrimSpace(v)); perr == nil && p > 0 && p <= 65535 {
				out.VLESSPublicPort = p
			}
		case "ANYTLS_PUBLIC_PORT":
			if p, perr := strconv.Atoi(strings.TrimSpace(v)); perr == nil && p > 0 && p <= 65535 {
				out.AnyTLSPublicPort = p
			}
		}
	}
}

// parseExplicitMappedPublicPort parses explicit NAT port-forwarding notation such as
// "22083→10443(AnyTLS) / 28431→11443(VLESS)" or "22083->10443" and returns the external
// public port mapped to listenPort (or 0 if no explicit mapping matches).
func parseExplicitMappedPublicPort(portRange string, listenPort int) int {
	if listenPort <= 0 || strings.TrimSpace(portRange) == "" {
		return 0
	}
	for _, m := range reExplicitPortMap.FindAllStringSubmatch(portRange, -1) {
		if len(m) < 3 {
			continue
		}
		extPort, err1 := strconv.Atoi(strings.TrimSpace(m[1]))
		intPort, err2 := strconv.Atoi(strings.TrimSpace(m[2]))
		if err1 == nil && err2 == nil && intPort == listenPort && extPort > 0 && extPort <= 65535 {
			return extPort
		}
	}
	return 0
}

func isNATHostState(state *hostExecState) bool {
	if state == nil {
		return false
	}
	if strings.EqualFold(strings.TrimSpace(state.host.NetworkMode), "nat") {
		return true
	}
	if strings.EqualFold(state.factString("networkMode"), "nat") {
		return true
	}
	if isTruthy(state.hostFacts["isNatEgress"]) {
		return true
	}
	if insp, ok := state.stepData["01-inspect"]; ok && insp != nil {
		if isTruthy(insp["isNatEgress"]) || strings.EqualFold(strings.TrimSpace(toStringValue(insp["networkMode"])), "nat") {
			return true
		}
	}
	if strings.TrimSpace(state.host.PortRange) != "" || state.factString("portRange") != "" {
		return true
	}
	return false
}

// resolveEndpointPublicHost determines the real inbound address clients must dial.
// On NAT hosts/containers, outbound SNAT egress IPs reported by ipinfo/ifconfig do NOT accept
// inbound proxy connections, so the configured SSH/NAT entrance host (state.host.Host) wins
// over outbound publicIpv4 facts unless explicitly overridden by stepParams["public_host"].
func resolveEndpointPublicHost(stepParams map[string]any, state *hostExecState) string {
	if explicit := strings.TrimSpace(toStringValue(stepParams["public_host"])); explicit != "" {
		return explicit
	}
	if state == nil {
		return ""
	}
	hostAddr := strings.TrimSpace(state.host.Host)
	if isNATHostState(state) && hostAddr != "" {
		ip := net.ParseIP(strings.Trim(hostAddr, "[]"))
		if ip == nil || (!ip.IsLoopback() && !ip.IsPrivate()) {
			return hostAddr
		}
	}
	if pub := state.factString("publicIp", "publicIpv4", "publicIPv4"); pub != "" {
		return pub
	}
	if insp, ok := state.stepData["01-inspect"]; ok && insp != nil {
		if v4 := strings.TrimSpace(toStringValue(insp["publicIpv4"])); v4 != "" {
			return v4
		}
	}
	return hostAddr
}

func resolveEffectivePortRange(state *hostExecState) string {
	if state == nil {
		return ""
	}
	if pr := strings.TrimSpace(state.host.PortRange); pr != "" {
		return pr
	}
	if pr := state.factString("portRange"); pr != "" {
		return pr
	}
	if insp, ok := state.stepData["01-inspect"]; ok && insp != nil {
		if pr := strings.TrimSpace(toStringValue(insp["portRange"])); pr != "" {
			return pr
		}
	}
	return ""
}

func formatSingBoxDeployCommand(protoCanonical string, anytlsPort, vlessPort, hy2Port int) string {
	parts := make([]string, 0, 5)
	if p := strings.TrimSpace(protoCanonical); p != "" {
		parts = append(parts, "PROTOCOLS="+p)
	} else {
		parts = append(parts, "PROTOCOLS=anytls")
	}
	if anytlsPort > 0 {
		parts = append(parts, fmt.Sprintf("ANYTLS_PORT=%d", anytlsPort))
	}
	if vlessPort > 0 {
		parts = append(parts, fmt.Sprintf("VLESS_PORT=%d", vlessPort))
	}
	if hy2Port > 0 {
		parts = append(parts, fmt.Sprintf("HY2_PORT=%d", hy2Port))
	}
	parts = append(parts, "sh install.sh")
	return strings.Join(parts, " ")
}

func resolveReusePublicPort(listenPort, paramPublicPort, probePublicPort, mappedPublicPort, storedPublicPort int) int {
	if listenPort <= 0 {
		return 0
	}
	for _, candidate := range []int{paramPublicPort, probePublicPort, mappedPublicPort, storedPublicPort, listenPort} {
		if candidate > 0 && candidate <= 65535 {
			return candidate
		}
	}
	return listenPort
}

func (r *Runner) execSingBoxReconcileStep(
	ctx context.Context,
	runID string,
	det FlowDetail,
	step FlowStep,
	state *hostExecState,
	stepParams map[string]any,
	rec *FlowRunStepRecord,
) ([]map[string]any, error) {
	if r.ssh == nil {
		return nil, fmt.Errorf("ssh port unavailable for %s", AppSingBoxReconcile)
	}

	action := strings.ToLower(strings.TrimSpace(toStringValue(stepParams["reconcile_action"])))
	if action == "" {
		action = "auto"
	}

	r.emitEvent("flow:step_log", map[string]any{
		"runId":  runID,
		"slug":   det.Summary.Slug,
		"hostId": state.host.ID,
		"stepId": step.ID,
		"stream": "stdout",
		"chunk":  "[reconcile] 正在只读探测远端 sing-box 状态与活跃协议...\n",
	})

	probeRes, probeErr := r.ProbeRemoteSingBox(ctx, state.host.ID, 25*time.Second)
	defer probeRes.Parsed.ZeroSecrets()
	if probeErr != nil {
		return nil, fmt.Errorf("probe remote sing-box failed: %w", probeErr)
	}

	publicHost := resolveEndpointPublicHost(stepParams, state)
	effectivePortRange := resolveEffectivePortRange(state)

	hasActiveExisting := probeRes.Installed && probeRes.Running && len(probeRes.Parsed.Inbounds) > 0
	cfgPath := normalizeRemoteSingBoxConfigPath(probeRes.ConfigPath)
	snapPath := path.Join(path.Dir(cfgPath), "config.snapshot.json")
	probeCmdLine := fmt.Sprintf("sing-box version && read %s", cfgPath)

	// Phase 1A: Existing active sing-box detected -> reuse in-place, reject invalid reuse, or pause safely!
	if hasActiveExisting && action != "reinstall" {
		if action == "reuse" {
			if !probeRes.Parsed.HasReusableEndpoint() {
				reuseErr := fmt.Errorf("existing sing-box config (%s) has no reusable VLESS/AnyTLS credentials (%s); choose reinstall to back up and deploy cleanly", cfgPath, probeRes.Parsed.ProtocolSummary)
				rec.Summary = "存量 sing-box 不含可直接复用的 VLESS/AnyTLS 凭据，已阻止覆盖并等待确认备份重装"
				rec.LogText = fmt.Sprintf("[reconcile] 存量 sing-box (%s) 不可直接复用: %s\n", cfgPath, probeRes.Parsed.ProtocolSummary)
				rec.Output = map[string]any{
					"command":           probeCmdLine,
					"reconcileState":    "non_reusable",
					"existingInstalled": true,
					"existingRunning":   true,
					"configPath":        cfgPath,
					"protocolSummary":   probeRes.Parsed.ProtocolSummary,
					"inbounds":          probeRes.Parsed.Inbounds,
					"canReuseDirectly":  false,
					"diagnostics":       r.buildStepDiagnostics(step.ID, 1, reuseErr.Error(), state),
				}
				return nil, reuseErr
			}
		}

		if (action == "reuse" || action == "unattended") && probeRes.Parsed.HasReusableEndpoint() {
			refs := make(map[string]string)
			reusableVLESS := probeRes.Parsed.hasReusableVLESS()
			reusableAnyTLS := probeRes.Parsed.hasReusableAnyTLS()
			vlessPortOut := 0
			if reusableVLESS {
				vlessPortOut = probeRes.Parsed.VLESSPort
				if r.vault != nil {
					ref, err := r.vault.StoreFlowSecret(ctx, "flow", fmt.Sprintf("%s/%s/vless_uuid", state.host.ID, step.ID), probeRes.Parsed.vlessUUID)
					if err != nil {
						return nil, fmt.Errorf("seal existing vless_uuid into vault: %w", err)
					}
					refs["vless_uuid"] = ref
				}
			}
			anytlsPortOut := 0
			if reusableAnyTLS {
				anytlsPortOut = probeRes.Parsed.AnyTLSPort
				if r.vault != nil {
					ref, err := r.vault.StoreFlowSecret(ctx, "flow", fmt.Sprintf("%s/%s/anytls_password", state.host.ID, step.ID), probeRes.Parsed.anytlsPassword)
					if err != nil {
						return nil, fmt.Errorf("seal existing anytls_password into vault: %w", err)
					}
					refs["anytls_password"] = ref
				}
			}
			storedPorts := map[string]int(nil)
			if lookupPort, ok := r.subs.(HostPublicPortsLookupPort); ok && r.subs != nil {
				storedPorts = lookupPort.LookupHostPublicPorts(ctx, state.host.ID)
			}
			vlessPublicOut := resolveReusePublicPort(
				vlessPortOut,
				toIntValue(stepParams["vless_public_port"], 0),
				probeRes.VLESSPublicPort,
				parseExplicitMappedPublicPort(effectivePortRange, vlessPortOut),
				storedPorts["vless"],
			)
			anytlsPublicOut := resolveReusePublicPort(
				anytlsPortOut,
				toIntValue(stepParams["anytls_public_port"], 0),
				probeRes.AnyTLSPublicPort,
				parseExplicitMappedPublicPort(effectivePortRange, anytlsPortOut),
				storedPorts["anytls"],
			)
			rec.SecretsRefs = refs
			ver := probeRes.Version
			if ver == "" {
				ver = "existing"
			}
			reuseSummary := probeRes.Parsed.ProtocolSummary
			if (vlessPublicOut > 0 && vlessPublicOut != vlessPortOut) || (anytlsPublicOut > 0 && anytlsPublicOut != anytlsPortOut) {
				var mapped []string
				if vlessPublicOut > 0 {
					mapped = append(mapped, fmt.Sprintf("VLESS :%d", vlessPublicOut))
				}
				if anytlsPublicOut > 0 {
					mapped = append(mapped, fmt.Sprintf("AnyTLS :%d", anytlsPublicOut))
				}
				if len(mapped) > 0 {
					reuseSummary = fmt.Sprintf("%s (公网映射 %s)", reuseSummary, strings.Join(mapped, " / "))
				}
			}
			rec.Summary = fmt.Sprintf("已复用存量 sing-box v%s · %s", ver, reuseSummary)
			rec.LogText = fmt.Sprintf("[reconcile] 复用存量 sing-box v%s (%s) -> %s\n", ver, cfgPath, reuseSummary)
			rec.Output = map[string]any{
				"command":                probeCmdLine,
				"reconcileState":         "reused",
				"reusedExisting":         true,
				"version":                ver,
				"configPath":             cfgPath,
				"publicHost":             publicHost,
				"realityServer":          probeRes.Parsed.RealityServer,
				"sni":                    probeRes.Parsed.RealityServer,
				"realityPublicKey":       probeRes.Parsed.RealityPublicKey,
				"shortId":                probeRes.Parsed.RealityShortID,
				"vlessPort":              vlessPortOut,
				"vlessPublicPort":        vlessPublicOut,
				"vlessFlow":              probeRes.Parsed.VLESSFlow,
				"vlessFlowExplicit":      true,
				"vlessSni":               probeRes.Parsed.VLESSSNI,
				"vlessReality":           probeRes.Parsed.VLESSReality,
				"vlessRealityPublicKey":  probeRes.Parsed.VLESSPublicKey,
				"vlessRealityShortId":    probeRes.Parsed.VLESSShortID,
				"anytlsPort":             anytlsPortOut,
				"anytlsPublicPort":       anytlsPublicOut,
				"anytlsSni":              probeRes.Parsed.AnyTLSSNI,
				"anytlsReality":          probeRes.Parsed.AnyTLSReality,
				"anytlsRealityPublicKey": probeRes.Parsed.AnyTLSPublicKey,
				"anytlsRealityShortId":   probeRes.Parsed.AnyTLSShortID,
				"protocolSummary":        reuseSummary,
				"inbounds":               probeRes.Parsed.Inbounds,
				"portsListening":         true,
			}
			return nil, nil
		}

		// Both "auto" and non-reusable "unattended" pause safely at waiting_choice so active
		// third-party configs (e.g. Hysteria2 / Shadowsocks) are NEVER silently overwritten!
		if action == "auto" || action == "unattended" {
			ver := probeRes.Version
			if ver == "" {
				ver = "detected"
			}
			choices := []map[string]any{}
			if probeRes.Parsed.HasReusableEndpoint() {
				choices = append(choices, map[string]any{
					"id":          "reuse",
					"label":       "直接测速现有协议",
					"description": "不改动远端配置，提取现有入站参数并推导 Reality 公钥直接进入本机测速",
				})
			}
			choices = append(choices, map[string]any{
				"id":          "reinstall",
				"label":       "备份并重新部署",
				"description": fmt.Sprintf("先备份 %s，再按标准协议重新部署（公网预检失败自动回滚）", snapPath),
			})
			rec.Status = StepStatusWaitingChoice
			rec.Summary = fmt.Sprintf("检测到运行中的 sing-box v%s（%s），等待确认复用或备份重装", ver, probeRes.Parsed.ProtocolSummary)
			rec.LogText = fmt.Sprintf("[reconcile] 发现存量 sing-box v%s (%s): %s\n", ver, cfgPath, probeRes.Parsed.ProtocolSummary)
			rec.Output = map[string]any{
				"command":           probeCmdLine,
				"reconcileState":    "waiting_choice",
				"existingInstalled": true,
				"existingRunning":   true,
				"existingVersion":   ver,
				"configPath":        cfgPath,
				"protocolSummary":   probeRes.Parsed.ProtocolSummary,
				"inbounds":          probeRes.Parsed.Inbounds,
				"canReuseDirectly":  probeRes.Parsed.HasReusableEndpoint(),
				"choices":           choices,
			}
			return nil, errWaitingSingBoxChoice
		}
	}

	// Phase 2: Fresh provisioning or backup-and-reinstall!
	reqVLESS := toIntValue(stepParams["vless_port"], 0)
	reqAnyTLS := toIntValue(stepParams["anytls_port"], 0)
	reqHy2 := toIntValue(stepParams["hy2_port"], 0)
	rawProtos := strings.TrimSpace(toStringValue(stepParams["protocols"]))
	protoCanonical, anytlsPort, vlessPort, hy2Port, portErr := AllocateNATSafeProtocolPorts(effectivePortRange, rawProtos, reqAnyTLS, reqVLESS, reqHy2)
	if portErr != nil {
		rec.Summary = portErr.Error()
		rec.Output = map[string]any{
			"command":     formatSingBoxDeployCommand(rawProtos, reqAnyTLS, reqVLESS, reqHy2),
			"diagnostics": r.buildStepDiagnostics(step.ID, 1, portErr.Error(), state),
		}
		return nil, portErr
	}

	vlessPubPort := 0
	if vlessPort > 0 {
		vlessPubPort = toIntValue(stepParams["vless_public_port"], 0)
		if vlessPubPort <= 0 {
			vlessPubPort = parseExplicitMappedPublicPort(effectivePortRange, vlessPort)
		}
		if vlessPubPort <= 0 {
			vlessPubPort = vlessPort
		}
	}
	anytlsPubPort := 0
	if anytlsPort > 0 {
		anytlsPubPort = toIntValue(stepParams["anytls_public_port"], 0)
		if anytlsPubPort <= 0 {
			anytlsPubPort = parseExplicitMappedPublicPort(effectivePortRange, anytlsPort)
		}
		if anytlsPubPort <= 0 {
			anytlsPubPort = anytlsPort
		}
	}
	hy2PubPort := 0
	if hy2Port > 0 {
		hy2PubPort = toIntValue(stepParams["hy2_public_port"], 0)
		if hy2PubPort <= 0 {
			hy2PubPort = parseExplicitMappedPublicPort(effectivePortRange, hy2Port)
		}
		if hy2PubPort <= 0 {
			hy2PubPort = hy2Port
		}
	}

	deployCmdLine := formatSingBoxDeployCommand(protoCanonical, anytlsPort, vlessPort, hy2Port)

	sbVer := strings.TrimSpace(toStringValue(stepParams["singbox_version"]))
	if sbVer == "" {
		sbVer = "1.14.3"
	}
	realityServer := strings.TrimSpace(toStringValue(stepParams["reality_server"]))
	if realityServer == "" {
		realityServer = "www.apple.com"
	}
	hy2SNI := strings.TrimSpace(toStringValue(stepParams["hy2_sni"]))
	if hy2SNI == "" {
		hy2SNI = "www.bing.com"
	}
	svcMgrOverride := strings.ToLower(strings.TrimSpace(toStringValue(stepParams["service_manager"])))
	if svcMgrOverride == "auto" {
		svcMgrOverride = ""
	}
	if svcMgrOverride == "background" {
		svcMgrOverride = "pidfile"
	}

	hasSnapshotBackup := hasActiveExisting
	provBundle := buildReconcileProvisionBundle(hasSnapshotBackup, svcMgrOverride, cfgPath)

	provParams := map[string]any{
		"protocols":           protoCanonical,
		"singbox_version":     sbVer,
		"singbox_config_path": cfgPath,
		"vless_port":          vlessPort,
		"vless_public_port":   vlessPubPort,
		"anytls_port":         anytlsPort,
		"anytls_public_port":  anytlsPubPort,
		"hy2_port":            hy2Port,
		"hy2_public_port":     hy2PubPort,
		"reality_server":      realityServer,
		"hy2_sni":             hy2SNI,
	}

	arts, execErr := r.execInlineBundleScript(ctx, runID, det.Summary.Slug, step, state, provParams, provBundle, rec)
	if execErr != nil {
		if rec.Output == nil {
			rec.Output = map[string]any{}
		}
		rec.Output["command"] = deployCmdLine
		if _, hasDiag := rec.Output["diagnostics"]; !hasDiag {
			errDetail := strings.TrimSpace(rec.LogText)
			if errDetail == "" {
				errDetail = strings.TrimSpace(execErr.Error())
			}
			rec.Output["diagnostics"] = r.buildStepDiagnostics(step.ID, 1, errDetail, state)
		}
		return arts, execErr
	}

	stagedSecretsRefs := rec.SecretsRefs
	rec.SecretsRefs = nil

	// Post-reinstall external TCP reachability pre-flight with automatic snapshot rollback!
	if hasSnapshotBackup && r.shouldVerifyExternalTCP(publicHost, stepParams) {
		checkPort := vlessPubPort
		if checkPort <= 0 {
			checkPort = anytlsPubPort
		}
		if checkPort > 0 && !r.checkExternalPortReachable(ctx, publicHost, checkPort) {
			rbErr := r.rollbackSingBoxSnapshot(ctx, state.host.ID, cfgPath, probeRes.BinaryPath)
			if rec.Output == nil {
				rec.Output = map[string]any{}
			}
			rec.Output["command"] = deployCmdLine
			var rollbackErr error
			if rbErr != nil {
				rec.Output["rolledBack"] = false
				rec.Output["rollbackError"] = ScrubPlainValues(rbErr.Error(), nil, r.vault)
				rec.Summary = fmt.Sprintf("新端口公网预检不可达，自动回滚 %s 失败: %s", snapPath, ScrubPlainValues(rbErr.Error(), nil, r.vault))
				rollbackErr = fmt.Errorf("reinstalled port %s:%d failed external TCP pre-flight and rollback failed: %w", publicHost, checkPort, rbErr)
			} else {
				rec.Output["rolledBack"] = true
				rec.Output["backupPath"] = snapPath
				rec.Summary = "新端口公网预检不可达，已自动回滚至备份配置 config.snapshot.json"
				rollbackErr = fmt.Errorf("reinstalled port %s:%d failed external TCP pre-flight; automatically rolled back %s", publicHost, checkPort, snapPath)
			}
			rec.Output["diagnostics"] = r.buildStepDiagnostics(step.ID, 2, rollbackErr.Error(), state)
			return nil, rollbackErr
		}
	}
	rec.SecretsRefs = stagedSecretsRefs

	// Enrich provisioned / reinstalled output with clean structured inbounds & reconcile metadata
	// so both FlowRunbookStepDetail and RunbookSheetCard render consistent structured views.
	if rec.Output == nil {
		rec.Output = map[string]any{}
	}
	rec.Output["command"] = deployCmdLine
	if hasSnapshotBackup {
		rec.Output["reconcileState"] = "reinstalled_with_backup"
		rec.Output["backupPath"] = snapPath
	} else {
		rec.Output["reconcileState"] = "provisioned"
	}
	if strings.TrimSpace(toStringValue(rec.Output["version"])) == "" {
		rec.Output["version"] = sbVer
	}
	if strings.TrimSpace(toStringValue(rec.Output["configPath"])) == "" {
		rec.Output["configPath"] = cfgPath
	}
	if strings.TrimSpace(toStringValue(rec.Output["publicHost"])) == "" {
		rec.Output["publicHost"] = publicHost
	}
	if strings.TrimSpace(toStringValue(rec.Output["protocols"])) == "" {
		rec.Output["protocols"] = protoCanonical
	}
	rec.Output["portsListening"] = true
	pubKeyOut := strings.TrimSpace(toStringValue(rec.Output["realityPublicKey"]))
	shortIDOut := strings.TrimSpace(toStringValue(rec.Output["shortId"]))
	if vlessPort <= 0 {
		rec.Output["vlessPort"] = 0
		rec.Output["vlessPublicPort"] = 0
	} else {
		rec.Output["vlessFlow"] = "xtls-rprx-vision"
		rec.Output["vlessFlowExplicit"] = true
		rec.Output["vlessSni"] = realityServer
		rec.Output["vlessReality"] = true
		rec.Output["vlessRealityPublicKey"] = pubKeyOut
		rec.Output["vlessRealityShortId"] = shortIDOut
	}
	if anytlsPort <= 0 {
		rec.Output["anytlsPort"] = 0
		rec.Output["anytlsPublicPort"] = 0
		rec.Output["anytlsReality"] = false
	} else {
		rec.Output["anytlsSni"] = realityServer
		rec.Output["anytlsReality"] = true
		rec.Output["anytlsRealityPublicKey"] = pubKeyOut
		rec.Output["anytlsRealityShortId"] = shortIDOut
	}
	if hy2Port <= 0 {
		rec.Output["hy2Port"] = 0
		rec.Output["hy2PublicPort"] = 0
	} else if strings.TrimSpace(toStringValue(rec.Output["hy2Sni"])) == "" {
		rec.Output["hy2Sni"] = hy2SNI
	}
	if _, hasInbounds := rec.Output["inbounds"]; !hasInbounds {
		deployedInbounds := make([]SingBoxInboundSummary, 0, 3)
		var protoParts []string
		if anytlsPort > 0 {
			deployedInbounds = append(deployedInbounds, SingBoxInboundSummary{
				Type:           "anytls",
				Tag:            "anytls-in",
				ListenPort:     anytlsPort,
				SNI:            realityServer,
				RealityEnabled: true,
			})
			protoParts = append(protoParts, fmt.Sprintf("AnyTLS + Reality :%d (sni: %s)", anytlsPubPort, realityServer))
		}
		if vlessPort > 0 && vlessPort != anytlsPort {
			deployedInbounds = append(deployedInbounds, SingBoxInboundSummary{
				Type:           "vless",
				Tag:            "vless-in",
				ListenPort:     vlessPort,
				SNI:            realityServer,
				RealityEnabled: true,
			})
			protoParts = append(protoParts, fmt.Sprintf("VLESS + Reality :%d (sni: %s)", vlessPubPort, realityServer))
		}
		if hy2Port > 0 {
			deployedInbounds = append(deployedInbounds, SingBoxInboundSummary{
				Type:           "hysteria2",
				Tag:            "hy2-in",
				ListenPort:     hy2Port,
				SNI:            hy2SNI,
				RealityEnabled: false,
			})
			protoParts = append(protoParts, fmt.Sprintf("Hysteria2 (UDP) :%d (sni: %s)", hy2PubPort, hy2SNI))
		}
		if len(deployedInbounds) > 0 {
			rec.Output["inbounds"] = deployedInbounds
		}
		if strings.TrimSpace(toStringValue(rec.Output["protocolSummary"])) == "" && len(protoParts) > 0 {
			rec.Output["protocolSummary"] = strings.Join(protoParts, " · ")
		}
	}

	return arts, nil
}

func (r *Runner) shouldVerifyExternalTCP(publicHost string, stepParams map[string]any) bool {
	if v, ok := stepParams["verify_external_tcp"]; ok {
		return isTruthy(v)
	}
	if r.externalPreflightFn != nil {
		return true
	}
	ip := net.ParseIP(strings.TrimSpace(publicHost))
	if ip != nil && (ip.IsLoopback() || ip.IsPrivate()) {
		return false
	}
	return strings.TrimSpace(publicHost) != "" && strings.TrimSpace(publicHost) != "localhost"
}

func resolveNonTUNLocalIP(targetHost string) net.IP {
	ifaces, err := net.Interfaces()
	if err != nil {
		return nil
	}
	wantV6 := false
	if tip := net.ParseIP(strings.Trim(strings.TrimSpace(targetHost), "[]")); tip != nil && tip.To4() == nil {
		wantV6 = true
	}
	isVirtual := func(name string) bool {
		low := strings.ToLower(strings.TrimSpace(name))
		for _, tok := range []string{
			"tun", "tap", "utun", "wintun", "sing-tun", "singbox", "mihomo", "clash",
			"tailscale", "zerotier", "wg", "wireguard", "docker", "veth", "br-",
			"virbr", "vethernet", "hyper-v", "vmware", "virtualbox", "loopback",
		} {
			if strings.Contains(low, tok) {
				return true
			}
		}
		return false
	}
	var fallback net.IP
	for _, iface := range ifaces {
		if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagLoopback != 0 || iface.Flags&net.FlagPointToPoint != 0 {
			continue
		}
		if isVirtual(iface.Name) {
			continue
		}
		addrs, aerr := iface.Addrs()
		if aerr != nil {
			continue
		}
		for _, a := range addrs {
			ipNet, ok := a.(*net.IPNet)
			if !ok || ipNet.IP == nil || ipNet.IP.IsLoopback() || ipNet.IP.IsLinkLocalUnicast() || ipNet.IP.IsLinkLocalMulticast() {
				continue
			}
			isV4 := ipNet.IP.To4() != nil
			if (!wantV6 && isV4) || (wantV6 && !isV4) {
				return ipNet.IP
			}
			if fallback == nil {
				fallback = ipNet.IP
			}
		}
	}
	return fallback
}

func (r *Runner) checkExternalPortReachable(ctx context.Context, host string, port int) bool {
	if r.externalPreflightFn != nil {
		return r.externalPreflightFn(ctx, host, port)
	}
	cleanHost := strings.TrimSpace(host)
	addr := net.JoinHostPort(cleanHost, strconv.Itoa(port))
	d := net.Dialer{Timeout: 4 * time.Second}
	var localIP net.IP
	if r.resolvePhysicalLocalIPFn != nil {
		localIP = r.resolvePhysicalLocalIPFn(cleanHost)
	} else {
		localIP = resolveNonTUNLocalIP(cleanHost)
	}
	if localIP != nil {
		d.LocalAddr = &net.TCPAddr{IP: localIP}
	}
	conn, err := d.DialContext(ctx, "tcp", addr)
	if err != nil {
		return false
	}
	_ = conn.Close()
	return true
}

var reSafeRemoteAbsPath = lazyre.Regexp{Pattern: `^/[A-Za-z0-9._/-]+$`}

func normalizeRemoteSingBoxConfigPath(raw string) string {
	p := path.Clean(strings.TrimSpace(raw))
	if p == "" || p == "." || p == "/" || strings.Contains(p, "..") || !reSafeRemoteAbsPath.MatchString(p) {
		return "/etc/sing-box/config.json"
	}
	return p
}

func normalizeRemoteSingBoxBinPath(raw string) string {
	p := path.Clean(strings.TrimSpace(raw))
	if p == "" || p == "." || p == "/" || strings.Contains(p, "..") || !reSafeRemoteAbsPath.MatchString(p) {
		return "/usr/local/bin/sing-box"
	}
	return p
}

func (r *Runner) rollbackSingBoxSnapshot(ctx context.Context, hostID, configPath, binPath string) error {
	rbCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 20*time.Second)
	defer cancel()
	cfgPath := normalizeRemoteSingBoxConfigPath(configPath)
	snapPath := path.Join(path.Dir(cfgPath), "config.snapshot.json")
	credSnapPath := path.Join(path.Dir(cfgPath), "credentials.snapshot.env")
	sbBin := normalizeRemoteSingBoxBinPath(binPath)

	script := fmt.Sprintf(`set -e
if [ -f %s ]; then
  cp -f %s %s
  chmod 0600 %s
  if [ -f %s ]; then
    cp -f %s /etc/sing-box/credentials.env
    chmod 0600 /etc/sing-box/credentials.env
  fi
  if command -v systemctl >/dev/null 2>&1 && [ -d /run/systemd/system ]; then
    systemctl restart sing-box.service 2>/dev/null || systemctl restart sing-box 2>/dev/null || true
  elif command -v rc-service >/dev/null 2>&1; then
    rc-service sing-box restart 2>/dev/null || true
  else
    PID_FILE="/run/sing-box.pid"
    if [ -f "$PID_FILE" ]; then
      OLD_PID="$(cat "$PID_FILE" 2>/dev/null || true)"
      if [ -n "$OLD_PID" ] && kill -0 "$OLD_PID" 2>/dev/null; then
        kill "$OLD_PID" 2>/dev/null || true
        sleep 1
      fi
      rm -f "$PID_FILE"
    fi
    if command -v pkill >/dev/null 2>&1; then
      pkill -x sing-box 2>/dev/null || true
    fi
    mkdir -p /var/log/sing-box
    nohup %s run -c %s </dev/null >/var/log/sing-box/stderr.log 2>&1 &
    printf '%%s\n' "$!" > "$PID_FILE"
  fi
fi
`, snapPath, snapPath, cfgPath, cfgPath, credSnapPath, credSnapPath, sbBin, cfgPath)
	res, err := r.ssh.ExecStream(rbCtx, hostID, script, 20*time.Second, true, nil)
	if err != nil {
		return err
	}
	if res.ExitCode != 0 {
		return fmt.Errorf("rollback exited with code %d: %s", res.ExitCode, strings.TrimSpace(res.Stderr))
	}
	return nil
}

func buildReconcileProvisionBundle(backupExisting bool, svcMgrOverride, configPath string) map[string][]byte {
	runScript := script03DeployRun
	if backupExisting {
		cfgPath := normalizeRemoteSingBoxConfigPath(configPath)
		snapPath := path.Join(path.Dir(cfgPath), "config.snapshot.json")
		credSnapPath := path.Join(path.Dir(cfgPath), "credentials.snapshot.env")
		backupHook := fmt.Sprintf(
			"# Snapshot existing config & rotate credentials.env before clean reinstall\nif [ -f %s ]; then\n  cp -f %s %s\n  chmod 0600 %s\nfi\nif [ -f /etc/sing-box/credentials.env ]; then\n  cp -f /etc/sing-box/credentials.env %s\n  chmod 0600 %s\n  rm -f /etc/sing-box/credentials.env\nfi",
			cfgPath, cfgPath, snapPath, snapPath, credSnapPath, credSnapPath,
		)
		runScript = strings.Replace(runScript, "# __RH_SNAPSHOT_HOOK__", backupHook, 1)
	}
	if svcMgrOverride != "" {
		runScript = strings.Replace(runScript, "SVC_MGR=\"$SB_SERVICE_RUNTIME\"", "SVC_MGR="+ShellQuote(svcMgrOverride), 1)
	}
	bundle := loadSingboxDeployBundleFiles("")
	bundle["run.sh"] = []byte(runScript)
	return bundle
}

func (r *Runner) execInlineBundleScript(
	ctx context.Context,
	runID string,
	slug string,
	step FlowStep,
	state *hostExecState,
	stepParams map[string]any,
	bundleFiles map[string][]byte,
	rec *FlowRunStepRecord,
) ([]map[string]any, error) {
	tarBytes, err := packInMemoryTarGz(bundleFiles)
	if err != nil {
		return nil, err
	}

	safeStepSeg := SanitizeSlug(step.ID)
	runDir := fmt.Sprintf("/tmp/rh-run-%s", runID)
	workDir := fmt.Sprintf("%s/%s", runDir, safeStepSeg)
	outputPath := workDir + "/output.json"
	secretsPath := workDir + "/secrets.json"

	envLines := []string{
		"export RH_RUN_ID=" + ShellQuote(runID),
		"export RH_FLOW_SLUG=" + ShellQuote(slug),
		"export RH_STEP_ID=" + ShellQuote(step.ID),
		"export RH_WORK_DIR=" + ShellQuote(workDir),
		"export RH_OUTPUT_FILE=" + ShellQuote(outputPath),
		"export RH_SECRETS_FILE=" + ShellQuote(secretsPath),
		"export RH_HOST_ID=" + ShellQuote(state.host.ID),
		"export RH_HOST_NAME=" + ShellQuote(state.host.Name),
		"export RH_HOST_ADDR=" + ShellQuote(state.host.Host),
		"export RH_HOST_REGION=" + ShellQuote(state.host.Region),
		"export RH_HOST_ROLE=" + ShellQuote(state.host.Role),
		"export RH_HOST_NETWORK_MODE=" + ShellQuote(state.host.NetworkMode),
		"export RH_HOST_PORT_RANGE=" + ShellQuote(state.host.PortRange),
		"export RH_HOST_INTERNAL_IP=" + ShellQuote(state.host.InternalIP),
	}
	envLines = state.appendFactsEnvLines(envLines)
	for _, k := range sortedMapKeys(stepParams) {
		envKey := "RH_PARAM_" + sanitizeEnvName(k)
		envLines = append(envLines, fmt.Sprintf("export %s=%s", envKey, ShellQuote(toStringValue(stepParams[k]))))
	}

	timeout := time.Duration(step.TimeoutSec) * time.Second
	if timeout <= 0 {
		timeout = 180 * time.Second
	}

	var logBuf strings.Builder
	onChunk := func(stream, chunk string) {
		cleanChunk := ScrubPlainValues(chunk, nil, r.vault)
		logBuf.WriteString(cleanChunk)
		r.emitEvent("flow:step_log", map[string]any{
			"runId":  runID,
			"slug":   slug,
			"hostId": state.host.ID,
			"stepId": step.ID,
			"stream": stream,
			"chunk":  cleanChunk,
		})
	}

	nonce := newFastExecNonce()
	marker := "__RH_META_BEGIN_" + nonce
	wrapper := buildFastRemoteWrapper(
		nonce, marker, runDir, workDir, outputPath, secretsPath,
		"run.sh", true, nil, tarBytes, false, envLines, nil,
	)

	var (
		res           SSHExecResult
		execErr       error
		rawSec        []byte
		rawOut        []byte
		remoteCleaned bool
	)

	defer func() {
		if remoteCleaned {
			return
		}
		cleanCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		_ = r.ssh.RemovePath(cleanCtx, state.host.ID, workDir)
		cancel()
	}()

	if fastPort, ok := r.ssh.(FastSSHPort); ok {
		res, execErr = fastPort.ExecStreamFast(ctx, state.host.ID, "sh -s", strings.NewReader(wrapper), marker, timeout, true, onChunk)
		meta := parseFastExecMeta(marker, res.MetaOutput)
		res.MetaOutput = ""
		if meta.HasExitCode {
			res.ExitCode = meta.ExitCode
		}
		if meta.HasMeta && !meta.NeedSFTP {
			remoteCleaned = true
			rawSec = meta.RawSec
			rawOut = meta.RawOut
		} else {
			if meta.HasMeta && meta.NeedSFTP {
				if meta.NeedSFTPSec {
					if b, rserr := r.ssh.ReadFile(ctx, state.host.ID, secretsPath, maxSecretsFileReadBytes); rserr == nil {
						_ = r.ssh.RemovePath(context.WithoutCancel(ctx), state.host.ID, secretsPath)
						rawSec = b
					}
				}
				if meta.NeedSFTPOut {
					rawOut, _ = r.ssh.ReadFile(ctx, state.host.ID, outputPath, maxOutputFileReadBytes)
				}
			} else if ctx.Err() == nil && execErr == nil {
				if b, rserr := r.ssh.ReadFile(ctx, state.host.ID, secretsPath, maxSecretsFileReadBytes); rserr == nil {
					_ = r.ssh.RemovePath(context.WithoutCancel(ctx), state.host.ID, secretsPath)
					rawSec = b
				}
				rawOut, _ = r.ssh.ReadFile(ctx, state.host.ID, outputPath, maxOutputFileReadBytes)
			}
		}
	} else {
		// Fallback for mock SSHPort implementations in unit tests that only implement ExecStream + UploadBytes/ReadFile
		bundleRemote := workDir + "/bundle.tar.gz"
		if uerr := r.ssh.UploadBytes(ctx, state.host.ID, bundleRemote, tarBytes, 0o600); uerr != nil {
			return nil, fmt.Errorf("upload provisioning bundle: %w", uerr)
		}
		var cmd strings.Builder
		cmd.WriteString("set -eu\n")
		cmd.WriteString("mkdir -p " + ShellQuote(workDir) + " && chmod 0700 " + ShellQuote(workDir) + "\n")
		cmd.WriteString("cd " + ShellQuote(workDir) + "\n")
		cmd.WriteString("tar -xzf " + ShellQuote(bundleRemote) + " -C " + ShellQuote(workDir) + "\n")
		cmd.WriteString("rm -f " + ShellQuote(bundleRemote) + "\n")
		for _, line := range envLines {
			cmd.WriteString(line + "\n")
		}
		cmd.WriteString("sh ./run.sh\n")
		res, execErr = r.ssh.ExecStream(ctx, state.host.ID, cmd.String(), timeout, true, onChunk)
		if b, rserr := r.ssh.ReadFile(ctx, state.host.ID, secretsPath, maxSecretsFileReadBytes); rserr == nil && len(bytes.TrimSpace(b)) > 0 {
			_ = r.ssh.RemovePath(context.WithoutCancel(ctx), state.host.ID, secretsPath)
			rawSec = b
		}
		rawOut, _ = r.ssh.ReadFile(ctx, state.host.ID, outputPath, maxOutputFileReadBytes)
	}

	var sealedPlain []string
	if len(bytes.TrimSpace(rawSec)) > 0 {
		refs, plainVals, serr := SealSecretsIntoVault(ctx, r.vault, slug, state.host.ID, step.ID, rawSec)
		for i := range rawSec {
			rawSec[i] = 0
		}
		sealedPlain = append(sealedPlain, plainVals...)
		if serr != nil {
			return nil, serr
		}
		rec.SecretsRefs = refs
	}

	cleanStdout := ScrubPlainValues(res.Stdout, sealedPlain, r.vault)
	cleanStderr := ScrubPlainValues(res.Stderr, sealedPlain, r.vault)
	env := ParseStepOutputEnvelope(rawOut, cleanStdout)
	rec.Summary = ScrubPlainValues(env.Summary, sealedPlain, r.vault)
	if env.Data != nil {
		if scrubbedData, ok := ScrubAnyValue(env.Data, sealedPlain, r.vault).(map[string]any); ok {
			rec.Output = scrubbedData
		}
	}
	fullLog := logBuf.String()
	if fullLog == "" {
		fullLog = cleanStdout
		if cleanStderr != "" {
			if fullLog != "" {
				fullLog += "\n"
			}
			fullLog += cleanStderr
		}
	}
	rec.LogText = ScrubPlainValues(fullLog, sealedPlain, r.vault)

	if execErr != nil || res.ExitCode != 0 {
		if rec.Output == nil {
			rec.Output = map[string]any{}
		}
		exitCode := res.ExitCode
		if exitCode == 0 {
			exitCode = 1
		}
		errDetail := strings.TrimSpace(cleanStderr)
		if errDetail == "" {
			errDetail = strings.TrimSpace(rec.LogText)
		}
		if errDetail == "" && execErr != nil {
			errDetail = ScrubPlainValues(execErr.Error(), sealedPlain, r.vault)
		}
		rec.Output["diagnostics"] = r.buildStepDiagnostics(step.ID, exitCode, errDetail, state)
		if execErr != nil {
			return nil, fmt.Errorf("reconcile sing-box failed: %w", execErr)
		}
		return nil, fmt.Errorf("reconcile sing-box exited with code %d", res.ExitCode)
	}
	return nil, nil
}

func (r *Runner) buildStepDiagnostics(stepID string, exitCode int, stderrOrLog string, state *hostExecState) map[string]any {
	tail := strings.TrimSpace(ScrubPlainValues(stderrOrLog, nil, r.vault))
	if len(tail) > 1200 {
		tail = tail[len(tail)-1200:]
	}

	facts := state.snapshotHostFacts(r.vault)
	osName := diagFactStr(facts, "os", "distro", "prettyName")
	svcMgr := diagFactStr(facts, "serviceManager", "initSystem", "init")
	netMode := diagFactStr(facts, "networkMode")
	if netMode == "" && state != nil {
		netMode = strings.TrimSpace(state.host.NetworkMode)
	}
	if netMode == "" && isTruthy(facts["isNatEgress"]) {
		netMode = "nat"
	}
	portRange := diagFactStr(facts, "portRange")
	if portRange == "" && state != nil {
		portRange = strings.TrimSpace(state.host.PortRange)
	}
	publicIP := ""
	if strings.EqualFold(netMode, "nat") && state != nil && strings.TrimSpace(state.host.Host) != "" {
		publicIP = strings.TrimSpace(state.host.Host)
	}
	if publicIP == "" {
		publicIP = diagFactStr(facts, "publicIp", "publicIpv4", "publicIPv4")
	}
	if publicIP == "" && state != nil {
		publicIP = strings.TrimSpace(state.host.Host)
	}
	dnsWarn := diagFactStr(facts, "dnsWarning")

	fixCode, fixNote, fixNoteEn, suggestedDiff := synthesizeStepFixDiagnosis(stepID, exitCode, tail, osName, svcMgr, netMode, portRange, publicIP, dnsWarn)

	diag := map[string]any{
		"failedStepId": stepID,
		"exitCode":     exitCode,
		"stderrTail":   tail,
		"networkMode":  netMode,
		"portRange":    portRange,
		"fixCode":      fixCode,
		"fixNote":      ScrubPlainValues(fixNote, nil, r.vault),
		"fixNoteEn":    ScrubPlainValues(fixNoteEn, nil, r.vault),
	}
	if suggestedDiff != "" {
		diag["suggestedDiff"] = toStrictASCIIDiag(ScrubPlainValues(suggestedDiff, nil, r.vault))
	}
	if len(facts) > 0 {
		diag["hostFacts"] = facts
	}
	return diag
}

func diagFactStr(facts map[string]any, keys ...string) string {
	if len(facts) == 0 {
		return ""
	}
	for _, k := range keys {
		if raw, ok := facts[k]; ok && raw != nil {
			if s := strings.TrimSpace(toStringValue(raw)); s != "" {
				return s
			}
		}
	}
	return ""
}

func synthesizeStepFixDiagnosis(
	stepID string,
	exitCode int,
	stderrTail string,
	osName string,
	svcMgr string,
	netMode string,
	portRange string,
	publicIP string,
	dnsWarn string,
) (fixCode string, fixNote string, fixNoteEn string, suggestedDiff string) {
	lower := strings.ToLower(stderrTail)
	lowerOS := strings.ToLower(osName)
	lowerSvc := strings.ToLower(svcMgr)

	// 0. Non-reusable existing sing-box config (K-03)
	if strings.Contains(lower, "no reusable vless/anytls credentials") {
		return "non_reusable_existing_config",
			"现有 sing-box 配置不包含可直接复用的 VLESS/AnyTLS 凭据。为避免破坏现有服务，请选择「备份并重新部署」后再继续。",
			"Existing sing-box config has no directly reusable VLESS/AnyTLS credentials. Choose Backup & Reinstall to snapshot it safely before provisioning.",
			""
	}

	// 0b. Local direct speedtest failures (Step 4) — diagnose NAT port forwarding / connectivity directly
	// instead of falling through to remote SSH shell error hints.
	lowerStep := strings.ToLower(strings.TrimSpace(stepID))
	if strings.Contains(lowerStep, "speedtest") ||
		strings.Contains(lower, "[speedtest]") ||
		strings.Contains(lower, "managed sing-box speedtest failed") ||
		strings.Contains(lower, "protocols unreachable") ||
		strings.Contains(lower, "general socks server failure") {
		if strings.Contains(lower, "sing-box") &&
			(strings.Contains(lower, "missing") || strings.Contains(lower, "not found") || strings.Contains(lower, "expected at")) {
			return "speedtest_singbox_missing",
				"本机未找到受管 sing-box 测速内核，无法执行隔离直连测速。请先在系统设置中下载或指定本机 sing-box 可执行文件后重试本步。",
				"Local managed sing-box binary not found. Download or configure the local sing-box binary in Settings before retrying this step.",
				""
		}
		targetLabel := publicIP
		targetLabelEn := publicIP
		if targetLabel == "" {
			targetLabel = "目标节点"
			targetLabelEn = "target node"
		}
		if strings.EqualFold(strings.TrimSpace(netMode), "nat") {
			if portRange != "" {
				fixNote = fmt.Sprintf("本机直连测速未能连通目标节点（%s，NAT 端口配置：%s）。请确认服务商面板已将外网映射端口正确转发到容器内监听端口，且对应端口已放行后重试本步。", targetLabel, portRange)
				fixNoteEn = fmt.Sprintf("Local direct speedtest could not reach the NAT endpoint (%s, port config: %s). Verify provider NAT port forwarding maps the external port to the listening port and retry.", targetLabelEn, portRange)
			} else {
				fixNote = fmt.Sprintf("本机直连测速未能连通 NAT 主机（%s），且当前主机尚未配置外网到内网的端口映射。请先在主机配置中填写端口映射（例如 22083→10443）或确认服务商面板已转发端口后重试本步。", targetLabel)
				fixNoteEn = fmt.Sprintf("Local direct speedtest could not reach the NAT host (%s) and no port mapping is configured. Add the external-to-internal port mapping in host settings (e.g. 22083->10443) or verify provider port forwarding, then retry.", targetLabelEn)
			}
			return "speedtest_nat_port_unreachable", fixNote, fixNoteEn, ""
		}
		fixNote = fmt.Sprintf("本机直连测速未能连通目标节点（%s）。请检查服务器防火墙或云安全组是否已放行监听端口，以及远端 sing-box 服务是否正常运行，然后重试本步。", targetLabel)
		fixNoteEn = fmt.Sprintf("Local direct speedtest could not reach the node (%s). Check firewall/security-group rules for the listening port and confirm sing-box is running, then retry.", targetLabelEn)
		return "speedtest_unreachable", fixNote, fixNoteEn, ""
	}

	// 1. Missing systemctl / non-systemd host (OpenRC / Alpine / container / procd)
	if strings.Contains(lower, "systemctl: not found") ||
		strings.Contains(lower, "systemctl: command not found") ||
		strings.Contains(lower, "system has not been booted with systemd") ||
		strings.Contains(lower, "failed to connect to bus") ||
		(strings.Contains(lower, "systemctl") && (lowerSvc == "openrc" || lowerSvc == "container" || lowerSvc == "procd" || lowerSvc == "background" || strings.Contains(lowerOS, "alpine"))) {
		envDesc := osName
		envDescEn := osName
		if envDesc == "" {
			envDesc = "非 systemd Linux"
			envDescEn = "non-systemd Linux"
		}
		initLabel := svcMgr
		if initLabel == "" {
			if strings.Contains(lowerOS, "alpine") {
				initLabel = "openrc"
			} else {
				initLabel = "background"
			}
		}
		useOpenRC := strings.EqualFold(initLabel, "openrc") || strings.Contains(lowerOS, "alpine")
		var diffLines []string
		diffLines = append(diffLines,
			"--- a/step/"+stepID,
			"+++ b/step/"+stepID,
			"- systemctl enable --now sing-box",
		)
		if useOpenRC {
			diffLines = append(diffLines, "+ rc-update add sing-box default && rc-service sing-box restart")
		} else {
			diffLines = append(diffLines, "+ nohup /usr/local/bin/sing-box run -c /etc/sing-box/config.json >/var/log/sing-box.log 2>&1 &")
		}
		if portRange != "" {
			if startPort, _, ok := parseFirstNATRange(portRange); ok {
				diffLines = append(diffLines,
					"- listen_port: 443",
					fmt.Sprintf("+ listen_port: %d # NAT range %s", startPort, portRange),
				)
			}
			fixNote = fmt.Sprintf("目标主机为 %s（服务管理：%s，NAT 端口段 %s），不包含 systemctl。建议改用 %s 方式启动服务，并将入站端口分配在 %s 范围内后继续执行。", envDesc, initLabel, portRange, initLabel, portRange)
			fixNoteEn = fmt.Sprintf("Target host runs %s (init: %s, NAT range %s) without systemctl. Switch service management to %s and bind inbound ports within %s before resuming.", envDescEn, initLabel, portRange, initLabel, portRange)
		} else {
			fixNote = fmt.Sprintf("目标主机为 %s（服务管理：%s），不包含 systemctl。建议改用 %s 方式启动服务并从当前步骤继续执行。", envDesc, initLabel, initLabel)
			fixNoteEn = fmt.Sprintf("Target host runs %s (init: %s) without systemctl. Switch service management to %s and resume from this step.", envDescEn, initLabel, initLabel)
		}
		return "missing_systemctl_non_systemd", fixNote, fixNoteEn, strings.Join(diffLines, "\n")
	}

	// 2. Port conflict / NAT port range violation / external TCP pre-flight unreachable
	if strings.Contains(lower, "address already in use") ||
		strings.Contains(lower, "outside host nat port range") ||
		strings.Contains(lower, "port range") ||
		strings.Contains(lower, "failed external tcp pre-flight") ||
		(strings.Contains(lower, "bind:") && strings.Contains(lower, "port")) {
		var diffLines []string
		diffLines = append(diffLines,
			"--- a/flow.yaml",
			"+++ b/flow.yaml",
		)
		if portRange != "" {
			if startPort, endPort, ok := parseFirstNATRange(portRange); ok {
				altPort := startPort + 1
				if altPort > endPort {
					altPort = startPort
				}
				diffLines = append(diffLines,
					"- vless_port: 11443",
					fmt.Sprintf("+ vless_port: %d # inside NAT range %s", startPort, portRange),
					fmt.Sprintf("+ anytls_port: %d # inside NAT range %s", altPort, portRange),
				)
			} else {
				diffLines = append(diffLines, "- vless_port: 11443", "+ vless_port: 0 # auto-allocate within NAT range")
			}
			fixNote = fmt.Sprintf("端口冲突、超出 NAT 端口段 %s 或公网预检不可达。建议在 %s 范围内重新分配空闲端口并放行防火墙规则后重试。", portRange, portRange)
			fixNoteEn = fmt.Sprintf("Port conflict, port outside NAT range %s, or external TCP pre-flight unreachable. Allocate free ports inside %s and verify firewall rules before retrying.", portRange, portRange)
		} else {
			diffLines = append(diffLines,
				"- vless_port: 11443",
				"+ vless_port: 0 # auto-allocate free listening port",
			)
			fixNote = "监听端口已被占用或公网探测不可达。建议更换空闲端口并确认远端防火墙/安全组已放行对应 TCP 端口后重试。"
			fixNoteEn = "Listening port is already in use or unreachable from external pre-flight. Pick a free TCP port and verify remote firewall/security-group rules before retrying."
		}
		return "port_conflict_or_nat_range", fixNote, fixNoteEn, strings.Join(diffLines, "\n")
	}

	// 3. Network / curl / wget / DNS / TLS error
	if strings.Contains(lower, "curl:") ||
		strings.Contains(lower, "wget:") ||
		strings.Contains(lower, "could not resolve host") ||
		strings.Contains(lower, "temporary failure in name resolution") ||
		strings.Contains(lower, "connection timed out") ||
		strings.Contains(lower, "connection refused") ||
		strings.Contains(lower, "network is unreachable") ||
		strings.Contains(lower, "tls handshake timeout") ||
		strings.Contains(lower, "ssl") {
		targetLabel := publicIP
		targetLabelEn := publicIP
		if targetLabel == "" {
			targetLabel = "远端主机"
			targetLabelEn = "remote host"
		}
		if dnsWarn != "" {
			fixNote = fmt.Sprintf("目标主机（%s）检测到异常 DNS（%s）并导致外部访问超时。建议先修复 /etc/resolv.conf（如写入 1.1.1.1 / 8.8.8.8）后重试。", targetLabel, dnsWarn)
			fixNoteEn = fmt.Sprintf("Target host (%s) reported DNS issue (%s) causing outbound timeout. Update /etc/resolv.conf (e.g. 1.1.1.1 / 8.8.8.8) and retry.", targetLabelEn, dnsWarn)
			return "network_or_dns_failure", fixNote, fixNoteEn, strings.Join([]string{
				"--- a/etc/resolv.conf",
				"+++ b/etc/resolv.conf",
				"- nameserver fd00::1",
				"+ nameserver 1.1.1.1",
				"+ nameserver 8.8.8.8",
			}, "\n")
		}
		fixNote = fmt.Sprintf("目标主机（%s）访问外部下载源或接口失败。建议检查 DNS 解析、IPv4/IPv6 连通性或增加重试超时参数后重试。", targetLabel)
		fixNoteEn = fmt.Sprintf("Target host (%s) failed to reach external download/API endpoint. Check DNS resolution, IPv4/IPv6 connectivity, or increase retry timeouts before retrying.", targetLabelEn)
		return "network_or_dns_failure", fixNote, fixNoteEn, strings.Join([]string{
			"--- a/step/" + stepID,
			"+++ b/step/" + stepID,
			"- curl -fsSL <url>",
			"+ curl -4 -fsSL --retry 3 --connect-timeout 10 <url>",
		}, "\n")
	}

	// 4. SSH auth or permission denied
	if strings.Contains(lower, "unable to authenticate") ||
		strings.Contains(lower, "handshake failed") ||
		strings.Contains(lower, "ssh:") && strings.Contains(lower, "auth") {
		targetLabel := publicIP
		targetLabelEn := publicIP
		if targetLabel == "" {
			targetLabel = "目标主机"
			targetLabelEn = "target host"
		}
		fixNote = fmt.Sprintf("SSH 认证或握手失败（%s）。请核对主机用户名、端口以及本地凭据库中的密码或私钥配置后重试。", targetLabel)
		fixNoteEn = fmt.Sprintf("SSH authentication or handshake failed (%s). Verify username, SSH port, and stored password or private key before retrying.", targetLabelEn)
		return "ssh_auth_failed", fixNote, fixNoteEn, ""
	}
	if strings.Contains(lower, "permission denied") ||
		strings.Contains(lower, "operation not permitted") ||
		strings.Contains(lower, "read-only file system") {
		fixNote = "远端执行权限不足或目标目录只读。建议使用具备 root / 免密 sudo 权限的账号，或将工作路径调整到可写目录后重试。"
		fixNoteEn = "Insufficient remote permissions or read-only filesystem. Use a root/passwordless-sudo account or switch to a writable path before retrying."
		return "permission_denied", fixNote, fixNoteEn, strings.Join([]string{
			"--- a/step/" + stepID,
			"+++ b/step/" + stepID,
			"- mkdir -p /etc/sing-box",
			"+ sudo mkdir -p /etc/sing-box && sudo chmod 0700 /etc/sing-box",
		}, "\n")
	}

	// 5. Generic fallback grounded in hostFacts
	var envBits []string
	if osName != "" {
		envBits = append(envBits, osName)
	}
	if svcMgr != "" {
		envBits = append(envBits, svcMgr)
	}
	if netMode != "" && portRange != "" {
		envBits = append(envBits, netMode+" "+portRange)
	} else if portRange != "" {
		envBits = append(envBits, "NAT "+portRange)
	}
	if len(envBits) > 0 {
		envStr := strings.Join(envBits, " | ")
		fixNote = fmt.Sprintf("步骤 %s 执行失败（退出码 %d，主机环境：%s）。请结合终端错误输出调整脚本或参数后重试。", stepID, exitCode, strings.Join(envBits, " · "))
		fixNoteEn = fmt.Sprintf("Step %s failed (exit %d, host context: %s). Inspect terminal stderr and adjust parameters or script before retrying.", stepID, exitCode, envStr)
	} else {
		fixNote = fmt.Sprintf("步骤 %s 执行失败（退出码 %d）。请结合终端错误输出定位原因并重试当前步骤。", stepID, exitCode)
		fixNoteEn = fmt.Sprintf("Step %s failed (exit %d). Inspect terminal stderr to diagnose the failure and retry this step.", stepID, exitCode)
	}
	return "step_failed_generic", fixNote, fixNoteEn, ""
}

func parseFirstNATRange(portRange string) (int, int, bool) {
	for _, seg := range strings.Split(portRange, ",") {
		seg = strings.TrimSpace(seg)
		if seg == "" {
			continue
		}
		if strings.Contains(seg, "-") {
			parts := strings.SplitN(seg, "-", 2)
			lo, err1 := strconv.Atoi(strings.TrimSpace(parts[0]))
			hi, err2 := strconv.Atoi(strings.TrimSpace(parts[1]))
			if err1 == nil && err2 == nil && lo > 0 && hi >= lo && hi <= 65535 {
				return lo, hi, true
			}
		} else if p, err := strconv.Atoi(seg); err == nil && p > 0 && p <= 65535 {
			return p, p, true
		}
	}
	return 0, 0, false
}

// toStrictASCIIDiag ensures every character in suggestedDiff is pure 7-bit ASCII (\t, \n, \r, 0x20-0x7E).
func toStrictASCIIDiag(raw string) string {
	if raw == "" {
		return ""
	}
	var b strings.Builder
	b.Grow(len(raw))
	for _, r := range raw {
		if r == '\t' || r == '\n' || r == '\r' || (r >= 0x20 && r <= 0x7e) {
			b.WriteRune(r)
		} else {
			b.WriteByte(' ')
		}
	}
	return strings.TrimSpace(b.String())
}

// buildStructuredSpeedtestOutput normalizes AppSpeedtestAndRegister results into the
// canonical `speedtest` sub-object consumed by FlowRunbookStepDetail, RunbookSheetCard, and UpsertFlowNode.
func buildStructuredSpeedtestOutput(res ManagedSpeedtestResult, vlessPort, anytlsPort int) map[string]any {
	protos := make([]map[string]any, 0, len(res.Protocols)+1)
	recLower := strings.ToLower(strings.TrimSpace(res.RecommendedPrimary))
	for _, p := range res.Protocols {
		if len(p) == 0 {
			continue
		}
		cp := make(map[string]any, len(p)+6)
		for k, v := range p {
			cp[k] = v
		}
		single := toFloat64Value(cp["singleMbps"])
		if single <= 0 {
			single = toFloat64Value(cp["singleStreamMbps"])
		}
		multi := toFloat64Value(cp["multiMbps"])
		if multi <= 0 {
			multi = toFloat64Value(cp["concurrentMbps"])
		}
		if multi <= 0 {
			multi = single
		}
		if single <= 0 {
			single = multi
		}
		ttfb := toFloat64Value(cp["ttfbMs"])
		if ttfb <= 0 {
			ttfb = toFloat64Value(cp["latencyMs"])
		}
		cp["singleMbps"] = single
		cp["singleStreamMbps"] = single
		cp["multiMbps"] = multi
		cp["concurrentMbps"] = multi
		cp["ttfbMs"] = ttfb
		cp["latencyMs"] = ttfb

		if _, ok := cp["recommended"]; !ok && recLower != "" {
			pname := strings.ToLower(strings.TrimSpace(toStringValue(cp["protocol"])))
			if pname == "" {
				pname = strings.ToLower(strings.TrimSpace(toStringValue(cp["name"])))
			}
			if pname == recLower || strings.HasPrefix(pname, recLower) {
				cp["recommended"] = true
			}
		}
		protos = append(protos, cp)
	}
	if len(protos) == 0 && res.Reachable && (res.DownloadMbps > 0 || res.LatencyMs > 0) {
		proto := strings.TrimSpace(res.RecommendedPrimary)
		if proto == "" {
			proto = "vless-reality"
		}
		port := vlessPort
		if strings.Contains(strings.ToLower(proto), "anytls") && anytlsPort > 0 {
			port = anytlsPort
		}
		entry := map[string]any{
			"protocol":         proto,
			"singleMbps":       res.DownloadMbps,
			"singleStreamMbps": res.DownloadMbps,
			"multiMbps":        res.DownloadMbps,
			"concurrentMbps":   res.DownloadMbps,
			"ttfbMs":           res.LatencyMs,
			"latencyMs":        res.LatencyMs,
			"reachable":        res.Reachable,
			"recommended":      true,
		}
		if port > 0 {
			entry["port"] = port
		}
		protos = append(protos, entry)
	}
	return map[string]any{
		"reachable":          res.Reachable,
		"recommendedProto":   res.RecommendedPrimary,
		"recommendedPrimary": res.RecommendedPrimary,
		"nic":                res.PhysicalNIC,
		"tunBypassVerified":  res.TunBypassVerified,
		"downloadMbps":       res.DownloadMbps,
		"latencyMs":          res.LatencyMs,
		"speedTag":           res.SpeedTag,
		"protocols":          protos,
	}
}

func toFloat64Value(v any) float64 {
	switch n := v.(type) {
	case float64:
		return n
	case float32:
		return float64(n)
	case int:
		return float64(n)
	case int64:
		return float64(n)
	case json.Number:
		f, _ := n.Float64()
		return f
	case string:
		f, _ := strconv.ParseFloat(strings.TrimSpace(n), 64)
		return f
	default:
		return 0
	}
}
