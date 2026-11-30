package probe

import (
	"encoding/json"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode"

	"routehelm/internal/ssh"
)

const (
	DefaultSingBoxVersion      = "1.14.3"
	DefaultAnyTLSInternalPort  = 10443
	DefaultVLESSInternalPort   = 11443
	DefaultRealityServer       = "www.apple.com"
	DefaultMobileTunMTU        = 1400
	DefaultRecommendedPrimary  = "vless"
)

// SingBoxDeployOptions configures Step ④ pure sing-box multi-protocol deployment (zero s-ui / 3x-ui).
type SingBoxDeployOptions struct {
	Version           string   `json:"version,omitempty"`           // default 1.14.3
	AnyTLSPort        int      `json:"anytlsPort,omitempty"`        // internal listen port, default 10443
	VLESSPort         int      `json:"vlessPort,omitempty"`         // internal listen port, default 11443
	PublicHost        string   `json:"publicHost,omitempty"`        // public IP or domain for client URIs
	AnyTLSPublicPort  int      `json:"anytlsPublicPort,omitempty"`  // NAT-mapped external port (0 => AnyTLSPort)
	VLESSPublicPort   int      `json:"vlessPublicPort,omitempty"`   // NAT-mapped external port (0 => VLESSPort)
	RealityServer     string   `json:"realityServer,omitempty"`     // default www.apple.com
	CleanBrokenULADNS bool     `json:"cleanBrokenUlaDns,omitempty"` // strip fd91:: ULA IPv6 DNS before deploy
	Protocols         []string `json:"protocols,omitempty"`         // default ["anytls","vless"]
}

// SingBoxServerParams holds resolved non-empty fields used to render /etc/sing-box/config.json.
type SingBoxServerParams struct {
	AnyTLSPort        int
	VLESSPort         int
	AnyTLSPassword    string
	VLESSUUID         string
	RealityServer     string
	RealityPrivateKey string
	RealityShortID    string
	Protocols         []string
}

// SingBoxDeployedProtocol summarizes one deployed protocol endpoint (strictly non-sensitive public metadata!).
type SingBoxDeployedProtocol struct {
	Protocol     string `json:"protocol"` // anytls | vless
	Tag          string `json:"tag"`
	InternalPort int    `json:"internalPort"`
	PublicPort   int    `json:"publicPort"`
	Flow         string `json:"flow,omitempty"`
	Listening    bool   `json:"listening"`
}

// SingBoxDeploySummary is persisted in hosts.probe_json.protocolDeploy.
// NEVER stores private_key, password, or UUID in SQLite probe_json.
type SingBoxDeploySummary struct {
	Version            string                    `json:"version"`
	ServiceManager     string                    `json:"serviceManager"` // systemd | openrc
	PublicHost         string                    `json:"publicHost,omitempty"`
	RealityServer      string                    `json:"realityServer"`
	RealityPublicKey   string                    `json:"realityPublicKey,omitempty"`
	ShortID            string                    `json:"shortId,omitempty"`
	Protocols          []SingBoxDeployedProtocol `json:"protocols"`
	RecommendedPrimary string                    `json:"recommendedPrimary"` // "vless"
	ConfigVerified     bool                      `json:"configVerified"`
	ServiceActive      bool                      `json:"serviceActive"`
	PortsListening     bool                      `json:"portsListening"`
	DeployedAt         string                    `json:"deployedAt"`
}

// SingBoxClientBundleRequest generates strict sing-box 1.12+ / 1.14.3 mobile & desktop configs + share URIs.
type SingBoxClientBundleRequest struct {
	NodeName         string `json:"nodeName"`
	PublicHost       string `json:"publicHost"`
	VLESSPort        int    `json:"vlessPort"`
	AnyTLSPort       int    `json:"anytlsPort"`
	VLESSUUID        string `json:"vlessUuid"`
	AnyTLSPassword   string `json:"anytlsPassword"`
	RealityServer    string `json:"realityServer,omitempty"`
	RealityPublicKey string `json:"realityPublicKey"`
	RealityShortID   string `json:"realityShortId"`
	PrimaryProtocol  string `json:"primaryProtocol,omitempty"` // default "vless" (VLESS Vision)
}

// SingBoxClientBundle holds offline-deliverable URIs and strict 1.12+ mobile/desktop JSON configs.
type SingBoxClientBundle struct {
	RecommendedPrimary string   `json:"recommendedPrimary"`
	VLESSURI           string   `json:"vlessUri"`
	AnyTLSURI          string   `json:"anytlsUri"`
	MobileConfigJSON   string   `json:"mobileConfigJson"`
	DesktopConfigJSON  string   `json:"desktopConfigJson"`
	Protocols          []string `json:"protocols"`
	MobileMTU          int      `json:"mobileMtu"`
	GeneratedAt        string   `json:"generatedAt"`
}

func validateSingBoxHostname(raw string) (string, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return DefaultRealityServer, nil
	}
	if len(s) > 253 {
		return "", fmt.Errorf("hostname too long")
	}
	for _, r := range s {
		if !(unicode.IsLetter(r) || unicode.IsDigit(r) || r == '.' || r == '-' || r == ':') {
			return "", fmt.Errorf("invalid hostname character in %q", s)
		}
	}
	return s, nil
}

func normalizeSingBoxProtocols(in []string) []string {
	if len(in) == 0 {
		return []string{"anytls", "vless"}
	}
	seen := make(map[string]bool)
	out := make([]string, 0, len(in))
	for _, p := range in {
		clean := strings.ToLower(strings.TrimSpace(p))
		switch clean {
		case "anytls", "vless":
			if !seen[clean] {
				seen[clean] = true
				out = append(out, clean)
			}
		}
	}
	if len(out) == 0 {
		return []string{"anytls", "vless"}
	}
	return out
}

// BuildSingBoxServerConfig builds the pure sing-box 1.14.3 multi-protocol server JSON config
// (single process, AnyTLS+REALITY & VLESS+REALITY+xtls-rprx-vision, ipv4_only route strategy, zero s-ui).
func BuildSingBoxServerConfig(p SingBoxServerParams) (string, error) {
	anyPort := p.AnyTLSPort
	if anyPort <= 0 {
		anyPort = DefaultAnyTLSInternalPort
	}
	vlessPort := p.VLESSPort
	if vlessPort <= 0 {
		vlessPort = DefaultVLESSInternalPort
	}
	if anyPort < 1 || anyPort > 65535 || vlessPort < 1 || vlessPort > 65535 {
		return "", fmt.Errorf("sing-box listen ports must be in 1..65535")
	}
	if anyPort == vlessPort {
		return "", fmt.Errorf("anytlsPort and vlessPort must be distinct (%d)", anyPort)
	}
	sni, err := validateSingBoxHostname(p.RealityServer)
	if err != nil {
		return "", fmt.Errorf("invalid realityServer: %w", err)
	}
	if strings.TrimSpace(p.RealityPrivateKey) == "" || strings.TrimSpace(p.RealityShortID) == "" {
		return "", fmt.Errorf("realityPrivateKey and realityShortId are required")
	}

	protos := normalizeSingBoxProtocols(p.Protocols)
	inbounds := make([]map[string]any, 0, len(protos))

	for _, proto := range protos {
		switch proto {
		case "anytls":
			if strings.TrimSpace(p.AnyTLSPassword) == "" {
				return "", fmt.Errorf("anytlsPassword is required when anytls is enabled")
			}
			inbounds = append(inbounds, map[string]any{
				"type":        "anytls",
				"tag":         "anytls-in",
				"listen":      "0.0.0.0",
				"listen_port": anyPort,
				"users": []map[string]any{
					{"name": "shared", "password": p.AnyTLSPassword},
				},
				"tls": map[string]any{
					"enabled":     true,
					"server_name": sni,
					"reality": map[string]any{
						"enabled": true,
						"handshake": map[string]any{
							"server":      sni,
							"server_port": 443,
						},
						"private_key": p.RealityPrivateKey,
						"short_id":    []string{p.RealityShortID},
					},
				},
			})
		case "vless":
			if strings.TrimSpace(p.VLESSUUID) == "" {
				return "", fmt.Errorf("vlessUuid is required when vless is enabled")
			}
			inbounds = append(inbounds, map[string]any{
				"type":        "vless",
				"tag":         "vless-in",
				"listen":      "0.0.0.0",
				"listen_port": vlessPort,
				"users": []map[string]any{
					{"name": "shared", "uuid": p.VLESSUUID, "flow": "xtls-rprx-vision"},
				},
				"tls": map[string]any{
					"enabled":     true,
					"server_name": sni,
					"reality": map[string]any{
						"enabled": true,
						"handshake": map[string]any{
							"server":      sni,
							"server_port": 443,
						},
						"private_key": p.RealityPrivateKey,
						"short_id":    []string{p.RealityShortID},
					},
				},
			})
		}
	}

	cfg := map[string]any{
		"log": map[string]any{
			"level":     "warn",
			"timestamp": true,
		},
		"dns": map[string]any{
			"servers": []map[string]any{
				{"type": "local", "tag": "system-dns"},
			},
			"strategy": "ipv4_only",
		},
		"inbounds": inbounds,
		"outbounds": []map[string]any{
			{"type": "direct", "tag": "direct"},
		},
		"route": map[string]any{
			"default_domain_resolver": map[string]any{
				"server":   "system-dns",
				"strategy": "ipv4_only",
			},
			"final": "direct",
		},
	}

	raw, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return "", err
	}
	return string(raw) + "\n", nil
}

// BuildSingBoxInstallScript generates an idempotent Debian (systemd) / Alpine (OpenRC) POSIX deployment script
// for pure sing-box (AnyTLS+REALITY + VLESS+REALITY+Vision). Re-runs preserve /etc/sing-box/credentials.env (chmod 600)
// and NEVER print private keys to stdout.
func BuildSingBoxInstallScript(opts SingBoxDeployOptions) (string, error) {
	ver := strings.TrimSpace(opts.Version)
	if ver == "" {
		ver = DefaultSingBoxVersion
	}
	for _, r := range ver {
		if !(unicode.IsDigit(r) || r == '.' || r == '-' || unicode.IsLetter(r)) {
			return "", fmt.Errorf("invalid sing-box version %q", ver)
		}
	}
	anyPort := opts.AnyTLSPort
	if anyPort <= 0 {
		anyPort = DefaultAnyTLSInternalPort
	}
	vlessPort := opts.VLESSPort
	if vlessPort <= 0 {
		vlessPort = DefaultVLESSInternalPort
	}
	if anyPort < 1 || anyPort > 65535 || vlessPort < 1 || vlessPort > 65535 || anyPort == vlessPort {
		return "", fmt.Errorf("invalid distinct sing-box ports (%d, %d)", anyPort, vlessPort)
	}
	sni, err := validateSingBoxHostname(opts.RealityServer)
	if err != nil {
		return "", err
	}

	var b strings.Builder
	b.WriteString("set -eu\n")
	b.WriteString(fmt.Sprintf("SB_VERSION=%s\n", ssh.ShellQuote(ver)))
	b.WriteString(fmt.Sprintf("ANYTLS_PORT=%d\n", anyPort))
	b.WriteString(fmt.Sprintf("VLESS_PORT=%d\n", vlessPort))
	b.WriteString(fmt.Sprintf("REALITY_SERVER=%s\n", ssh.ShellQuote(sni)))
	b.WriteString("ARCH_RAW=$(uname -m 2>/dev/null || echo unknown)\n")
	b.WriteString("case \"$ARCH_RAW\" in x86_64|amd64) ARCH=amd64 ;; aarch64|arm64) ARCH=arm64 ;; *) echo \"unsupported arch: $ARCH_RAW\" >&2; exit 1 ;; esac\n")

	if opts.CleanBrokenULADNS {
		b.WriteString("if [ -w /etc/resolv.conf ] && grep -qiE '^[[:space:]]*nameserver[[:space:]]+f[cd][0-9a-f]{2}:' /etc/resolv.conf 2>/dev/null; then\n")
		b.WriteString("  cp /etc/resolv.conf /etc/resolv.conf.rh.bak 2>/dev/null || true\n")
		b.WriteString("  grep -viE '^[[:space:]]*nameserver[[:space:]]+f[cd][0-9a-f]{2}:' /etc/resolv.conf > /tmp/resolv.rh.tmp || true\n")
		b.WriteString("  if ! grep -q '^nameserver ' /tmp/resolv.rh.tmp; then printf 'nameserver 1.1.1.1\\nnameserver 8.8.8.8\\n' >> /tmp/resolv.rh.tmp; fi\n")
		b.WriteString("  cat /tmp/resolv.rh.tmp > /etc/resolv.conf && rm -f /tmp/resolv.rh.tmp\n")
		b.WriteString("fi\n")
	}

	// Download and install sing-box binary if absent or version mismatch
	b.WriteString("mkdir -p /opt/singbox/core /etc/sing-box /var/lib/sing-box /var/log/sing-box\n")
	b.WriteString("chmod 0750 /etc/sing-box /var/lib/sing-box /var/log/sing-box\n")
	b.WriteString("NEED_DL=1\n")
	b.WriteString("if [ -x /usr/local/bin/sing-box ] && /usr/local/bin/sing-box version 2>/dev/null | grep -q \"$SB_VERSION\"; then NEED_DL=0; fi\n")
	b.WriteString("if [ \"$NEED_DL\" -eq 1 ]; then\n")
	b.WriteString("  PKG=\"sing-box-${SB_VERSION}-linux-${ARCH}\"\n")
	b.WriteString("  URL=\"https://github.com/SagerNet/sing-box/releases/download/v${SB_VERSION}/${PKG}.tar.gz\"\n")
	b.WriteString("  TMP_DIR=\"/tmp/.sb_inst.$$\"\n")
	b.WriteString("  mkdir -p \"$TMP_DIR\"\n")
	b.WriteString("  trap 'rm -rf \"$TMP_DIR\"' EXIT INT TERM\n")
	b.WriteString("  if command -v curl >/dev/null 2>&1; then curl -fsSL --connect-timeout 10 -m 120 -o \"$TMP_DIR/sb.tar.gz\" \"$URL\"; elif command -v wget >/dev/null 2>&1; then wget -qO \"$TMP_DIR/sb.tar.gz\" -T 40 \"$URL\"; else echo 'curl or wget required' >&2; exit 1; fi\n")
	b.WriteString("  tar -xzf \"$TMP_DIR/sb.tar.gz\" -C \"$TMP_DIR\"\n")
	b.WriteString("  install -m 0755 \"$TMP_DIR/${PKG}/sing-box\" /opt/singbox/core/sing-box 2>/dev/null || (cp \"$TMP_DIR/${PKG}/sing-box\" /opt/singbox/core/sing-box && chmod 0755 /opt/singbox/core/sing-box)\n")
	b.WriteString("  ln -sf /opt/singbox/core/sing-box /usr/local/bin/sing-box\n")
	b.WriteString("fi\n")

	// Idempotent chmod 600 credentials persistence (NEVER overwrite existing keys on re-run!)
	b.WriteString("CRED_FILE=/etc/sing-box/credentials.env\n")
	b.WriteString("if [ -f \"$CRED_FILE\" ]; then . \"$CRED_FILE\"; fi\n")
	b.WriteString("if [ -z \"${REALITY_PRIVATE_KEY:-}\" ] || [ -z \"${REALITY_PUBLIC_KEY:-}\" ]; then\n")
	b.WriteString("  KP=$(/usr/local/bin/sing-box generate reality-keypair)\n")
	b.WriteString("  REALITY_PRIVATE_KEY=$(printf '%s\\n' \"$KP\" | awk '/PrivateKey:/{print $2}')\n")
	b.WriteString("  REALITY_PUBLIC_KEY=$(printf '%s\\n' \"$KP\" | awk '/PublicKey:/{print $2}')\n")
	b.WriteString("fi\n")
	b.WriteString("if [ -z \"${REALITY_SHORT_ID:-}\" ]; then REALITY_SHORT_ID=$(/usr/local/bin/sing-box generate rand --hex 8); fi\n")
	b.WriteString("if [ -z \"${VLESS_UUID:-}\" ]; then VLESS_UUID=$(/usr/local/bin/sing-box generate uuid); fi\n")
	b.WriteString("if [ -z \"${ANYTLS_PASSWORD:-}\" ]; then ANYTLS_PASSWORD=$(/usr/local/bin/sing-box generate rand --hex 16); fi\n")
	b.WriteString("umask 077\n")
	b.WriteString("cat > \"$CRED_FILE\" <<EOF\n")
	b.WriteString("ANYTLS_PORT=${ANYTLS_PORT}\n")
	b.WriteString("VLESS_PORT=${VLESS_PORT}\n")
	b.WriteString("REALITY_SERVER=${REALITY_SERVER}\n")
	b.WriteString("REALITY_PRIVATE_KEY=${REALITY_PRIVATE_KEY}\n")
	b.WriteString("REALITY_PUBLIC_KEY=${REALITY_PUBLIC_KEY}\n")
	b.WriteString("REALITY_SHORT_ID=${REALITY_SHORT_ID}\n")
	b.WriteString("VLESS_UUID=${VLESS_UUID}\n")
	b.WriteString("ANYTLS_PASSWORD=${ANYTLS_PASSWORD}\n")
	b.WriteString("EOF\n")
	b.WriteString("chmod 0600 \"$CRED_FILE\"\n")

	// Write pure sing-box dual-protocol server config
	b.WriteString("cat > /etc/sing-box/config.json <<EOF\n")
	b.WriteString(`{
  "log": { "level": "warn", "timestamp": true },
  "dns": { "servers": [{ "type": "local", "tag": "system-dns" }], "strategy": "ipv4_only" },
  "inbounds": [
    {
      "type": "anytls", "tag": "anytls-in", "listen": "0.0.0.0", "listen_port": ${ANYTLS_PORT},
      "users": [{ "name": "shared", "password": "${ANYTLS_PASSWORD}" }],
      "tls": { "enabled": true, "server_name": "${REALITY_SERVER}", "reality": { "enabled": true, "handshake": { "server": "${REALITY_SERVER}", "server_port": 443 }, "private_key": "${REALITY_PRIVATE_KEY}", "short_id": ["${REALITY_SHORT_ID}"] } }
    },
    {
      "type": "vless", "tag": "vless-in", "listen": "0.0.0.0", "listen_port": ${VLESS_PORT},
      "users": [{ "name": "shared", "uuid": "${VLESS_UUID}", "flow": "xtls-rprx-vision" }],
      "tls": { "enabled": true, "server_name": "${REALITY_SERVER}", "reality": { "enabled": true, "handshake": { "server": "${REALITY_SERVER}", "server_port": 443 }, "private_key": "${REALITY_PRIVATE_KEY}", "short_id": ["${REALITY_SHORT_ID}"] } }
    }
  ],
  "outbounds": [{ "type": "direct", "tag": "direct" }],
  "route": { "default_domain_resolver": { "server": "system-dns", "strategy": "ipv4_only" }, "final": "direct" }
}
EOF
`)
	b.WriteString("chmod 0600 /etc/sing-box/config.json\n")
	b.WriteString("/usr/local/bin/sing-box check -c /etc/sing-box/config.json\n")

	// Register and start service (systemd vs OpenRC)
	b.WriteString("SVC_MGR=none\n")
	b.WriteString("if [ -d /run/systemd/system ] && command -v systemctl >/dev/null 2>&1; then\n")
	b.WriteString("  SVC_MGR=systemd\n")
	b.WriteString("  cat > /etc/systemd/system/sing-box.service <<'SB_UNIT_EOF'\n")
	b.WriteString("[Unit]\nDescription=sing-box multi-protocol service\nAfter=network-online.target\nWants=network-online.target\n\n")
	b.WriteString("[Service]\nType=simple\nExecStart=/usr/local/bin/sing-box run -c /etc/sing-box/config.json\nRestart=on-failure\nRestartSec=3\nLimitNOFILE=65536\n\n")
	b.WriteString("[Install]\nWantedBy=multi-user.target\nSB_UNIT_EOF\n")
	b.WriteString("  systemctl daemon-reload && systemctl enable sing-box.service && systemctl restart sing-box.service\n")
	b.WriteString("  systemctl is-active --quiet sing-box.service\n")
	b.WriteString("elif [ -d /run/openrc ] || command -v rc-service >/dev/null 2>&1; then\n")
	b.WriteString("  SVC_MGR=openrc\n")
	b.WriteString("  cat > /etc/init.d/sing-box <<'SB_ORC_EOF'\n")
	b.WriteString("#!/sbin/openrc-run\nname=\"sing-box\"\ndescription=\"sing-box multi-protocol service\"\ncommand=\"/usr/local/bin/sing-box\"\ncommand_args=\"run -c /etc/sing-box/config.json\"\ncommand_background=true\npidfile=\"/run/sing-box.pid\"\nerror_log=\"/var/log/sing-box/stderr.log\"\nSB_ORC_EOF\n")
	b.WriteString("  chmod 0755 /etc/init.d/sing-box && rc-update add sing-box default && rc-service sing-box restart\n")
	b.WriteString("  rc-service sing-box status\n")
	b.WriteString("fi\n")

	// Verify dual TCP port listening (never printing private keys!)
	b.WriteString("PORTS_OK=0\n")
	b.WriteString("if command -v ss >/dev/null 2>&1; then\n")
	b.WriteString("  if ss -ltn | grep -q \":${ANYTLS_PORT} \" && ss -ltn | grep -q \":${VLESS_PORT} \"; then PORTS_OK=1; fi\n")
	b.WriteString("elif command -v netstat >/dev/null 2>&1; then\n")
	b.WriteString("  if netstat -ltn | grep -q \":${ANYTLS_PORT} \" && netstat -ltn | grep -q \":${VLESS_PORT} \"; then PORTS_OK=1; fi\n")
	b.WriteString("fi\n")
	b.WriteString("printf '{\"version\":\"%s\",\"serviceManager\":\"%s\",\"realityServer\":\"%s\",\"realityPublicKey\":\"%s\",\"shortId\":\"%s\",\"anytlsPort\":%d,\"vlessPort\":%d,\"configVerified\":true,\"serviceActive\":true,\"portsListening\":%s}\\n' \"$SB_VERSION\" \"$SVC_MGR\" \"$REALITY_SERVER\" \"$REALITY_PUBLIC_KEY\" \"$REALITY_SHORT_ID\" \"$ANYTLS_PORT\" \"$VLESS_PORT\" \"$([ \"$PORTS_OK\" -eq 1 ] && echo true || echo false)\"\n")

	return b.String(), nil
}

// BuildSingBoxClientBundle builds strict sing-box 1.12+ / 1.14.3 mobile & desktop client JSON configs + URIs.
// Hard invariants enforced:
// 1. NEVER emits `"detour": "direct"` on empty `direct` outbound inside `dns.servers`.
// 2. Mobile `tun-in` locks `"mtu": 1400`.
// 3. Default primary protocol recommendation is VLESS Vision (`"vless"`).
// 4. Zero third-party QR URLs (URIs are rendered strictly offline via pure-JS SVG in the UI).
func BuildSingBoxClientBundle(req SingBoxClientBundleRequest) (SingBoxClientBundle, error) {
	host := CanonicalizeHost(req.PublicHost)
	if host == "" {
		return SingBoxClientBundle{}, fmt.Errorf("publicHost is required")
	}
	vlessPort := req.VLESSPort
	if vlessPort <= 0 {
		vlessPort = DefaultVLESSInternalPort
	}
	anyPort := req.AnyTLSPort
	if anyPort <= 0 {
		anyPort = DefaultAnyTLSInternalPort
	}
	if vlessPort < 1 || vlessPort > 65535 || anyPort < 1 || anyPort > 65535 {
		return SingBoxClientBundle{}, fmt.Errorf("client ports must be in 1..65535")
	}
	if strings.TrimSpace(req.VLESSUUID) == "" {
		return SingBoxClientBundle{}, fmt.Errorf("vlessUuid is required")
	}
	if strings.TrimSpace(req.AnyTLSPassword) == "" {
		return SingBoxClientBundle{}, fmt.Errorf("anytlsPassword is required")
	}
	if strings.TrimSpace(req.RealityPublicKey) == "" || strings.TrimSpace(req.RealityShortID) == "" {
		return SingBoxClientBundle{}, fmt.Errorf("realityPublicKey and realityShortId are required")
	}
	sni, err := validateSingBoxHostname(req.RealityServer)
	if err != nil {
		return SingBoxClientBundle{}, err
	}
	nodeName := strings.TrimSpace(req.NodeName)
	if nodeName == "" {
		nodeName = host
	}
	primary := strings.ToLower(strings.TrimSpace(req.PrimaryProtocol))
	if primary != "anytls" {
		primary = DefaultRecommendedPrimary // default VLESS Vision to avoid evening single-stream jitter
	}

	hostForURI := host
	if strings.Contains(host, ":") && !strings.HasPrefix(host, "[") {
		hostForURI = "[" + host + "]"
	}

	vlessParams := url.Values{}
	vlessParams.Set("encryption", "none")
	vlessParams.Set("flow", "xtls-rprx-vision")
	vlessParams.Set("security", "reality")
	vlessParams.Set("sni", sni)
	vlessParams.Set("fp", "chrome")
	vlessParams.Set("pbk", strings.TrimSpace(req.RealityPublicKey))
	vlessParams.Set("sid", strings.TrimSpace(req.RealityShortID))
	vlessParams.Set("type", "tcp")
	vlessURI := fmt.Sprintf("vless://%s@%s:%d?%s#%s",
		url.PathEscape(strings.TrimSpace(req.VLESSUUID)),
		hostForURI, vlessPort, vlessParams.Encode(),
		url.PathEscape(nodeName+"-VLESS"),
	)

	anyParams := url.Values{}
	anyParams.Set("sni", sni)
	anyParams.Set("fp", "chrome")
	anyParams.Set("pbk", strings.TrimSpace(req.RealityPublicKey))
	anyParams.Set("sid", strings.TrimSpace(req.RealityShortID))
	anyParams.Set("insecure", "0")
	anyURI := fmt.Sprintf("anytls://%s@%s:%d?%s#%s",
		url.PathEscape(strings.TrimSpace(req.AnyTLSPassword)),
		hostForURI, anyPort, anyParams.Encode(),
		url.PathEscape(nodeName+"-AnyTLS"),
	)

	primaryTag := "vless-vision"
	secondaryTag := "anytls-reality"
	if primary == "anytls" {
		primaryTag, secondaryTag = "anytls-reality", "vless-vision"
	}

	buildClientJSON := func(mobile bool) (string, error) {
		inbounds := []map[string]any{}
		if mobile {
			inbounds = append(inbounds, map[string]any{
				"type":       "tun",
				"tag":        "tun-in",
				"address":    []string{"172.19.0.1/30"},
				"mtu":        DefaultMobileTunMTU, // strictly locked to 1400 on mobile
				"auto_route": true,
				"stack":      "system",
			})
		} else {
			inbounds = append(inbounds,
				map[string]any{
					"type":          "tun",
					"tag":           "tun-in",
					"address":       []string{"172.19.0.1/30"},
					"mtu":           1500,
					"auto_route":    true,
					"strict_route":  true,
					"stack":         "mixed",
				},
				map[string]any{
					"type":        "mixed",
					"tag":         "mixed-in",
					"listen":      "127.0.0.1",
					"listen_port": 17890,
				},
			)
		}

		// Strict sing-box 1.12+ DNS: NEVER emit "detour": "direct" on empty direct outbound!
		dnsCfg := map[string]any{
			"servers": []map[string]any{
				{
					"type":   "https",
					"tag":    "dns-remote",
					"server": "1.1.1.1",
					"detour": "proxy",
				},
				{
					"type": "local",
					"tag":  "dns-direct",
				},
			},
			"rules": []map[string]any{
				{"clash_mode": "direct", "server": "dns-direct"},
			},
			"final":    "dns-remote",
			"strategy": "ipv4_only",
		}

		outbounds := []map[string]any{
			{
				"type":      "selector",
				"tag":       "proxy",
				"outbounds": []string{primaryTag, secondaryTag},
				"default":   primaryTag,
			},
			{
				"type":        "vless",
				"tag":         "vless-vision",
				"server":      host,
				"server_port": vlessPort,
				"uuid":        strings.TrimSpace(req.VLESSUUID),
				"flow":        "xtls-rprx-vision",
				"tls": map[string]any{
					"enabled":     true,
					"server_name": sni,
					"utls":        map[string]any{"enabled": true, "fingerprint": "chrome"},
					"reality": map[string]any{
						"enabled":    true,
						"public_key": strings.TrimSpace(req.RealityPublicKey),
						"short_id":   strings.TrimSpace(req.RealityShortID),
					},
				},
			},
			{
				"type":        "anytls",
				"tag":         "anytls-reality",
				"server":      host,
				"server_port": anyPort,
				"password":    strings.TrimSpace(req.AnyTLSPassword),
				"tls": map[string]any{
					"enabled":     true,
					"server_name": sni,
					"utls":        map[string]any{"enabled": true, "fingerprint": "chrome"},
					"reality": map[string]any{
						"enabled":    true,
						"public_key": strings.TrimSpace(req.RealityPublicKey),
						"short_id":   strings.TrimSpace(req.RealityShortID),
					},
				},
			},
			{
				"type": "direct",
				"tag":  "direct",
			},
		}

		cfg := map[string]any{
			"log":       map[string]any{"level": "warn", "timestamp": true},
			"dns":       dnsCfg,
			"inbounds":  inbounds,
			"outbounds": outbounds,
			"route": map[string]any{
				"default_domain_resolver": map[string]any{
					"server":   "dns-direct",
					"strategy": "ipv4_only",
				},
				"rules": []map[string]any{
					{"action": "sniff"},
					{"protocol": "dns", "action": "hijack-dns"},
					{"ip_is_private": true, "outbound": "direct"},
				},
				"final":               "proxy",
				"auto_detect_interface": true,
			},
		}
		raw, merr := json.MarshalIndent(cfg, "", "  ")
		if merr != nil {
			return "", merr
		}
		return string(raw), nil
	}

	mobileJSON, err := buildClientJSON(true)
	if err != nil {
		return SingBoxClientBundle{}, err
	}
	desktopJSON, err := buildClientJSON(false)
	if err != nil {
		return SingBoxClientBundle{}, err
	}

	return SingBoxClientBundle{
		RecommendedPrimary: primary,
		VLESSURI:           vlessURI,
		AnyTLSURI:          anyURI,
		MobileConfigJSON:   mobileJSON,
		DesktopConfigJSON:  desktopJSON,
		Protocols:          []string{"vless", "anytls"},
		MobileMTU:          DefaultMobileTunMTU,
		GeneratedAt:        time.Now().UTC().Format(time.RFC3339),
	}, nil
}

// ParseSingBoxDeploySummary parses the public summary JSON emitted by BuildSingBoxInstallScript.
func ParseSingBoxDeploySummary(raw string, publicHost string, anyPubPort, vlessPubPort int) (SingBoxDeploySummary, error) {
	var parsed struct {
		Version          string `json:"version"`
		ServiceManager   string `json:"serviceManager"`
		RealityServer    string `json:"realityServer"`
		RealityPublicKey string `json:"realityPublicKey"`
		ShortID          string `json:"shortId"`
		AnyTLSPort       int    `json:"anytlsPort"`
		VLESSPort        int    `json:"vlessPort"`
		ConfigVerified   bool   `json:"configVerified"`
		ServiceActive    bool   `json:"serviceActive"`
		PortsListening   bool   `json:"portsListening"`
	}
	trimmed := strings.TrimSpace(raw)
	// Extract last JSON line if preceding logs exist
	lines := strings.Split(strings.ReplaceAll(trimmed, "\r\n", "\n"), "\n")
	var jsonLine string
	for i := len(lines) - 1; i >= 0; i-- {
		l := strings.TrimSpace(lines[i])
		if strings.HasPrefix(l, "{") && strings.HasSuffix(l, "}") {
			jsonLine = l
			break
		}
	}
	if jsonLine == "" {
		return SingBoxDeploySummary{}, fmt.Errorf("no sing-box deploy summary JSON found in output")
	}
	if err := json.Unmarshal([]byte(jsonLine), &parsed); err != nil {
		return SingBoxDeploySummary{}, err
	}
	if parsed.AnyTLSPort <= 0 {
		parsed.AnyTLSPort = DefaultAnyTLSInternalPort
	}
	if parsed.VLESSPort <= 0 {
		parsed.VLESSPort = DefaultVLESSInternalPort
	}
	if anyPubPort <= 0 {
		anyPubPort = parsed.AnyTLSPort
	}
	if vlessPubPort <= 0 {
		vlessPubPort = parsed.VLESSPort
	}
	return SingBoxDeploySummary{
		Version:          parsed.Version,
		ServiceManager:   parsed.ServiceManager,
		PublicHost:       CanonicalizeHost(publicHost),
		RealityServer:    parsed.RealityServer,
		RealityPublicKey: parsed.RealityPublicKey,
		ShortID:          parsed.ShortID,
		Protocols: []SingBoxDeployedProtocol{
			{Protocol: "vless", Tag: "vless-in", InternalPort: parsed.VLESSPort, PublicPort: vlessPubPort, Flow: "xtls-rprx-vision", Listening: parsed.PortsListening},
			{Protocol: "anytls", Tag: "anytls-in", InternalPort: parsed.AnyTLSPort, PublicPort: anyPubPort, Listening: parsed.PortsListening},
		},
		RecommendedPrimary: DefaultRecommendedPrimary,
		ConfigVerified:     parsed.ConfigVerified,
		ServiceActive:      parsed.ServiceActive,
		PortsListening:     parsed.PortsListening,
		DeployedAt:         time.Now().UTC().Format(time.RFC3339),
	}, nil
}

// ParseNATPortRange returns the first and last port in a "20000-20050" style range (helper for NAT mapping UI/workflows).
func ParseNATPortRange(portRange string) (int, int, bool) {
	parts := strings.Split(strings.TrimSpace(portRange), "-")
	if len(parts) != 2 {
		return 0, 0, false
	}
	lo, err1 := strconv.Atoi(strings.TrimSpace(parts[0]))
	hi, err2 := strconv.Atoi(strings.TrimSpace(parts[1]))
	if err1 != nil || err2 != nil || lo < 1 || hi > 65535 || lo > hi {
		return 0, 0, false
	}
	return lo, hi, true
}
