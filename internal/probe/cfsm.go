package probe

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"

	"strconv"
	"strings"
	"sync/atomic"
	"time"
	"unicode"

	gossh "golang.org/x/crypto/ssh"

	"routehelm/internal/lazyre"
	"routehelm/internal/netsec"
	"routehelm/internal/ssh"
)

const (
	DefaultCFSMVersion   = "v1.1.2"
	DefaultCFSMRepo      = "huilang-me/cfsm-agent"
	DefaultCFSMNiceLevel = 19
	cfsmHeartbeatMaxAgeS = 30
)

var allowLoopbackCFSMForTest atomic.Bool

// SetAllowLoopbackCFSMForTest enables loopback panel URLs strictly for unit tests using httptest.NewServer.
func SetAllowLoopbackCFSMForTest(allow bool) {
	allowLoopbackCFSMForTest.Store(allow)
}

var reTCPPingTarget = lazyre.Regexp{Pattern: `^[a-zA-Z0-9.-]+:[0-9]{1,5}$`}

// CFSMInstallConfig defines idempotent installation options for CF-Server-Monitor Go light agent (cfsm-agent).
type CFSMInstallConfig struct {
	WorkerURL      string   `json:"workerUrl"`
	SecretRef      string   `json:"secretRef"` // vault:// handle (never plaintext in config/UI!)
	HostLabel      string   `json:"hostLabel"`
	HostID         string   `json:"hostId,omitempty"`
	MirrorBase     string   `json:"mirrorBase,omitempty"`
	Version        string   `json:"version,omitempty"`
	TCPPingTargets []string `json:"tcpPingTargets,omitempty"` // e.g. ["ct.example:443","cu.example:443","cm.example:443"]
	NiceLevel      int      `json:"niceLevel,omitempty"`      // default 19 (256MB Podman friendly)
}

// CFSMVerifyResult reports remote cf-probe service health and optional central panel heartbeat status.
type CFSMVerifyResult struct {
	ServiceActive      bool           `json:"serviceActive"`
	ServiceManager     string         `json:"serviceManager"`
	HeartbeatFresh     bool           `json:"heartbeatFresh"`
	HeartbeatAgeSec    int            `json:"heartbeatAgeSec"`
	CarrierLatenciesMs map[string]int `json:"carrierLatenciesMs,omitempty"`
	PanelChecked       bool           `json:"panelChecked"`
	VerifiedAt         string         `json:"verifiedAt"`
	Error              string         `json:"error,omitempty"`
}

// BuildCFSMInstallScript generates an idempotent POSIX installer script for cfsm-agent (linux/amd64 & arm64,
// removes legacy cf-probe.sh, supports systemd + OpenRC with Nice=19, strictly unidirectional telemetry).
// The workerSecret is passed ONLY via a POSIX-quoted environment variable (never CLI args) and scrubbedPreview
// replaces the secret with [VAULT_SECRET] for HITL review cards and audit logs.
func BuildCFSMInstallScript(cfg CFSMInstallConfig, workerSecret string) (script string, scrubbedPreview string, err error) {
	workerURL, err := validateProbeURL(cfg.WorkerURL)
	if err != nil {
		return "", "", fmt.Errorf("invalid cfsm workerUrl: %w", err)
	}
	if strings.TrimSpace(workerSecret) == "" {
		return "", "", fmt.Errorf("cfsm worker secret is required (resolve from Vault first)")
	}
	for _, r := range workerSecret {
		if r < 0x20 || r == 0x7f {
			return "", "", fmt.Errorf("cfsm worker secret contains invalid control characters")
		}
	}
	mirrorBase := strings.TrimSpace(cfg.MirrorBase)
	if mirrorBase != "" {
		mirrorBase, err = validateProbeURL(mirrorBase)
		if err != nil {
			return "", "", fmt.Errorf("invalid cfsm mirrorBase: %w", err)
		}
	}
	ver := strings.TrimSpace(cfg.Version)
	if ver == "" {
		ver = DefaultCFSMVersion
	}
	for _, r := range ver {
		if !(unicode.IsLetter(r) || unicode.IsDigit(r) || r == '.' || r == '-' || r == '_') {
			return "", "", fmt.Errorf("invalid cfsm version %q", ver)
		}
	}
	label := strings.TrimSpace(cfg.HostLabel)
	if label == "" {
		label = "routehelm-node"
	}
	for _, r := range label {
		if r < 0x20 || r == 0x7f {
			return "", "", fmt.Errorf("invalid cfsm hostLabel control char")
		}
	}
	if hid := strings.TrimSpace(cfg.HostID); hid != "" {
		if err := ValidateHubHostID(hid); err != nil {
			return "", "", fmt.Errorf("invalid cfsm hostId: %w", err)
		}
	}
	for _, tgt := range cfg.TCPPingTargets {
		clean := strings.TrimSpace(tgt)
		if clean == "" {
			continue
		}
		if !reTCPPingTarget.MatchString(clean) {
			return "", "", fmt.Errorf("invalid cfsm tcpPingTarget %q (expected host:port)", clean)
		}
	}
	nice := cfg.NiceLevel
	if nice <= 0 || nice > 19 {
		nice = DefaultCFSMNiceLevel
	}

	build := func(secretVal string) string {
		var b strings.Builder
		b.WriteString("set -eu\n")
		b.WriteString("ARCH_RAW=$(uname -m 2>/dev/null || echo unknown)\n")
		b.WriteString("case \"$ARCH_RAW\" in x86_64|amd64) ARCH=amd64 ;; aarch64|arm64) ARCH=arm64 ;; *) echo \"unsupported arch: $ARCH_RAW\" >&2; exit 1 ;; esac\n")
		b.WriteString("ASSET=\"cf-probe-linux-${ARCH}\"\n")
		b.WriteString("BIN=/usr/local/bin/cf-probe\n")
		b.WriteString("TMP=\"/tmp/.cf-probe-dl.$$\"\n")
		b.WriteString("trap 'rm -f \"$TMP\"' EXIT INT TERM\n")
		// Clean up legacy shell probe processes and script
		b.WriteString("if [ -d /proc ]; then for p in /proc/[0-9]*; do c=$(tr '\\000' ' ' < \"$p/cmdline\" 2>/dev/null || true); case \"$c\" in *\"/usr/local/bin/cf-probe.sh\"*) kill -9 \"${p#/proc/}\" 2>/dev/null || true ;; esac; done; fi\n")
		b.WriteString("rm -f /usr/local/bin/cf-probe.sh /etc/systemd/system/cf-probe-legacy.service 2>/dev/null || true\n")
		b.WriteString("dl() { if command -v curl >/dev/null 2>&1; then curl -fsSL --connect-timeout 8 -m 90 -o \"$2\" \"$1\"; elif command -v wget >/dev/null 2>&1; then wget -qO \"$2\" -T 30 \"$1\"; else echo 'curl or wget required' >&2; return 1; fi; }\n")
		if mirrorBase != "" {
			b.WriteString(fmt.Sprintf("MIRROR=%s\n", ssh.ShellQuote(strings.TrimRight(mirrorBase, "/"))))
			b.WriteString("if ! dl \"${MIRROR}/${ASSET}\" \"$TMP\" || [ ! -s \"$TMP\" ]; then\n")
			b.WriteString(fmt.Sprintf("  dl \"https://github.com/%s/releases/download/%s/${ASSET}\" \"$TMP\"\n", DefaultCFSMRepo, ver))
			b.WriteString("fi\n")
		} else {
			b.WriteString(fmt.Sprintf("dl \"https://github.com/%s/releases/download/%s/${ASSET}\" \"$TMP\"\n", DefaultCFSMRepo, ver))
		}
		b.WriteString("install -m 0755 \"$TMP\" \"$BIN\" 2>/dev/null || (cp \"$TMP\" \"$BIN\" && chmod 0755 \"$BIN\")\n")
		b.WriteString("mkdir -p /etc/cf-probe && chmod 0700 /etc/cf-probe\n")
		b.WriteString("cat > /etc/cf-probe/env <<'CFSM_ENV_EOF'\n")
		b.WriteString(fmt.Sprintf("CFSM_URL=%s\n", workerURL))
		b.WriteString(fmt.Sprintf("CFSM_SECRET=%s\n", secretVal))
		b.WriteString(fmt.Sprintf("CFSM_NAME=%s\n", label))
		if hid := strings.TrimSpace(cfg.HostID); hid != "" {
			b.WriteString(fmt.Sprintf("CFSM_HOST_ID=%s\n", hid))
		}
		if len(cfg.TCPPingTargets) > 0 {
			b.WriteString(fmt.Sprintf("CFSM_TCPPING=%s\n", strings.Join(cfg.TCPPingTargets, ",")))
		}
		b.WriteString("CFSM_UNIDIRECTIONAL=1\n")
		b.WriteString("CFSM_ENV_EOF\n")
		b.WriteString("chmod 0600 /etc/cf-probe/env\n")
		// systemd vs OpenRC service installation (Nice=19, unidirectional telemetry, Podman/256MB safe)
		b.WriteString("if [ -d /run/systemd/system ] && command -v systemctl >/dev/null 2>&1; then\n")
		b.WriteString("  cat > /etc/systemd/system/cf-probe.service <<'CFSM_UNIT_EOF'\n")
		b.WriteString("[Unit]\nDescription=CF-Server-Monitor Go Agent (cfsm-agent)\nAfter=network-online.target\nWants=network-online.target\n\n")
		b.WriteString(fmt.Sprintf("[Service]\nType=simple\nEnvironmentFile=/etc/cf-probe/env\nExecStart=/usr/local/bin/cf-probe run\nRestart=always\nRestartSec=5\nNice=%d\nMemoryMax=64M\n\n", nice))
		b.WriteString("[Install]\nWantedBy=multi-user.target\nCFSM_UNIT_EOF\n")
		b.WriteString("  systemctl daemon-reload && systemctl enable cf-probe.service && systemctl restart cf-probe.service\n")
		b.WriteString("  echo 'CFSM_SVC=systemd'\n")
		b.WriteString("  systemctl is-active cf-probe.service >/dev/null 2>&1 && echo 'CFSM_ACTIVE=1' || echo 'CFSM_ACTIVE=0'\n")
		b.WriteString("elif [ -d /run/openrc ] || command -v rc-service >/dev/null 2>&1; then\n")
		b.WriteString("  cat > /etc/init.d/cf-probe <<'CFSM_ORC_EOF'\n")
		b.WriteString("#!/sbin/openrc-run\nname=\"cf-probe\"\ndescription=\"CF-Server-Monitor Go Agent\"\ncommand=\"/usr/local/bin/cf-probe\"\ncommand_args=\"run\"\ncommand_background=true\npidfile=\"/run/cf-probe.pid\"\n")
		b.WriteString(fmt.Sprintf("start_stop_daemon_args=\"--nicelevel %d\"\n", nice))
		b.WriteString("start_pre() { [ -f /etc/cf-probe/env ] && while IFS='=' read -r k v; do case \"$k\" in ''|\\#*) continue;; esac; export \"$k=$v\"; done < /etc/cf-probe/env; }\nCFSM_ORC_EOF\n")
		b.WriteString("  chmod 0755 /etc/init.d/cf-probe && rc-update add cf-probe default && rc-service cf-probe restart\n")
		b.WriteString("  echo 'CFSM_SVC=openrc'\n")
		b.WriteString("  rc-service cf-probe status >/dev/null 2>&1 && echo 'CFSM_ACTIVE=1' || echo 'CFSM_ACTIVE=0'\n")
		b.WriteString("else\n")
		b.WriteString(fmt.Sprintf("  (while IFS='=' read -r k v; do case \"$k\" in ''|\\#*) continue;; esac; export \"$k=$v\"; done < /etc/cf-probe/env; nice -n %d nohup \"$BIN\" run >/var/log/cf-probe.log 2>&1 &)\n", nice))
		b.WriteString("  echo 'CFSM_SVC=none'\n")
		b.WriteString("  pgrep -f cf-probe >/dev/null 2>&1 && echo 'CFSM_ACTIVE=1' || echo 'CFSM_ACTIVE=0'\n")
		b.WriteString("fi\n")
		b.WriteString("echo 'CFSM_INSTALLED=ok'\n")
		return b.String()
	}

	return build(workerSecret), build("[VAULT_SECRET]"), nil
}

// ParseCFSMInstallStatus parses fused CFSM_SVC=<systemd|openrc|none> and CFSM_ACTIVE=<1|0> markers
// printed by BuildCFSMInstallScript so callers can skip a redundant post-install SSH verification session.
func ParseCFSMInstallStatus(stdout string) (serviceManager string, serviceActive bool, ok bool) {
	hasSvc := false
	hasActive := false
	for _, line := range strings.Split(strings.ReplaceAll(stdout, "\r\n", "\n"), "\n") {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "CFSM_SVC=") {
			svc := strings.TrimSpace(strings.TrimPrefix(trimmed, "CFSM_SVC="))
			if svc != "" {
				serviceManager = svc
				hasSvc = true
			}
		} else if trimmed == "CFSM_ACTIVE=1" {
			serviceActive = true
			hasActive = true
		} else if trimmed == "CFSM_ACTIVE=0" {
			serviceActive = false
			hasActive = true
		}
	}
	return serviceManager, serviceActive, hasSvc && hasActive
}

// VerifyCFSMHeartbeat checks remote cf-probe service status over SSH and (when panelAPIURL is provided)
// queries the central panel API via SSRF-safe HTTP to confirm a fresh <=30s heartbeat & three-carrier latencies.
func VerifyCFSMHeartbeat(ctx context.Context, client *gossh.Client, httpClient *http.Client, panelAPIURL, nodeKey string) (CFSMVerifyResult, error) {
	res := CFSMVerifyResult{
		HeartbeatAgeSec:    -1,
		CarrierLatenciesMs: make(map[string]int),
		VerifiedAt:         time.Now().UTC().Format(time.RFC3339),
	}

	if client != nil {
		checkCmd := `sh -c 'if [ -d /run/systemd/system ] && command -v systemctl >/dev/null 2>&1; then echo "SVC=systemd"; systemctl is-active cf-probe.service 2>/dev/null && echo "ACTIVE=1" || echo "ACTIVE=0"; elif command -v rc-service >/dev/null 2>&1; then echo "SVC=openrc"; rc-service cf-probe status >/dev/null 2>&1 && echo "ACTIVE=1" || echo "ACTIVE=0"; else echo "SVC=none"; pgrep -f cf-probe >/dev/null 2>&1 && echo "ACTIVE=1" || echo "ACTIVE=0"; fi'`
		out, err := runSSHReadOnlyCmd(ctx, client, checkCmd)
		if err != nil && strings.TrimSpace(out) == "" {
			res.Error = err.Error()
		}
		for _, line := range strings.Split(strings.ReplaceAll(out, "\r\n", "\n"), "\n") {
			line = strings.TrimSpace(line)
			if strings.HasPrefix(line, "SVC=") {
				res.ServiceManager = strings.TrimPrefix(line, "SVC=")
			} else if line == "ACTIVE=1" {
				res.ServiceActive = true
			}
		}
	}

	cleanPanel := strings.TrimSpace(panelAPIURL)
	if cleanPanel == "" {
		return res, nil
	}
	validURL, verr := validateProbeURL(cleanPanel)
	if verr != nil {
		res.Error = verr.Error()
		return res, verr
	}
	res.PanelChecked = true

	hc := httpClient
	if hc == nil {
		hc = buildSSRFSafeProbeHTTPClient(allowLoopbackCFSMForTest.Load())
		defer hc.CloseIdleConnections()
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, validURL, nil)
	if err != nil {
		res.Error = err.Error()
		return res, err
	}
	resp, err := hc.Do(req)
	if err != nil {
		res.Error = err.Error()
		return res, err
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 512*1024))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		res.Error = fmt.Sprintf("panel API returned HTTP %d", resp.StatusCode)
		return res, fmt.Errorf("%s", res.Error)
	}

	var parsed any
	if err := json.Unmarshal(body, &parsed); err != nil {
		res.Error = fmt.Sprintf("invalid panel API JSON: %v", err)
		return res, err
	}

	now := time.Now().UTC()
	if nodeObj := findPanelNode(parsed, nodeKey); nodeObj != nil {
		if ts := extractNodeTimestamp(nodeObj); !ts.IsZero() {
			age := int(now.Sub(ts).Seconds())
			if age < 0 {
				age = 0
			}
			res.HeartbeatAgeSec = age
			res.HeartbeatFresh = age <= cfsmHeartbeatMaxAgeS
		}
		for _, carrier := range []string{"ct", "cu", "cm", "CT", "CU", "CM"} {
			if v, ok := lookupCaseInsensitive(nodeObj, carrier); ok {
				if ms, ok2 := anyToInt(v); ok2 && ms >= 0 {
					res.CarrierLatenciesMs[strings.ToUpper(carrier)] = ms
				}
			}
		}
		if pings := firstMap(nodeObj["tcpping"], nodeObj["pings"], nodeObj["carriers"]); pings != nil {
			for k, v := range pings {
				if ms, ok := anyToInt(v); ok && ms >= 0 {
					res.CarrierLatenciesMs[strings.ToUpper(k)] = ms
				}
			}
		}
	}
	return res, nil
}

func buildSSRFSafeProbeHTTPClient(allowLoopback bool) *http.Client {
	dialer := &net.Dialer{Timeout: 5 * time.Second}
	tr := &http.Transport{
		DisableKeepAlives:     true,
		ResponseHeaderTimeout: 8 * time.Second,
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			host, port, err := net.SplitHostPort(addr)
			if err != nil {
				return nil, err
			}
			if ip := net.ParseIP(strings.Trim(host, "[]")); ip != nil {
				if !(allowLoopback && ip.IsLoopback()) && netsec.IsDisallowedIP(ip) {
					return nil, fmt.Errorf("SSRF guard blocked IP %s", ip.String())
				}
				return dialer.DialContext(ctx, network, net.JoinHostPort(ip.String(), port))
			}
			ips, err := net.DefaultResolver.LookupIPAddr(ctx, host)
			if err != nil || len(ips) == 0 {
				return nil, fmt.Errorf("dns lookup failed for %s", host)
			}
			for _, ipAddr := range ips {
				if !(allowLoopback && ipAddr.IP.IsLoopback()) && netsec.IsDisallowedIP(ipAddr.IP) {
					return nil, fmt.Errorf("SSRF guard blocked resolved IP %s", ipAddr.IP.String())
				}
			}
			return dialer.DialContext(ctx, network, net.JoinHostPort(ips[0].IP.String(), port))
		},
	}
	return &http.Client{
		Transport: tr,
		Timeout:   10 * time.Second,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 3 {
				return fmt.Errorf("too many redirects")
			}
			if _, err := validateProbeURL(req.URL.String()); err != nil {
				return err
			}
			return nil
		},
	}
}

func findPanelNode(parsed any, nodeKey string) map[string]any {
	want := strings.ToLower(strings.TrimSpace(nodeKey))
	var list []any
	switch tv := parsed.(type) {
	case []any:
		list = tv
	case map[string]any:
		if arr, ok := tv["nodes"].([]any); ok {
			list = arr
		} else if arr, ok := tv["servers"].([]any); ok {
			list = arr
		} else if arr, ok := tv["data"].([]any); ok {
			list = arr
		} else {
			return tv
		}
	}
	for _, it := range list {
		m, ok := it.(map[string]any)
		if !ok {
			continue
		}
		if want == "" {
			return m
		}
		for _, field := range []string{"id", "name", "host", "hostId", "label"} {
			if strings.EqualFold(pickJSONString(m, field), want) {
				return m
			}
		}
	}
	return nil
}

func extractNodeTimestamp(m map[string]any) time.Time {
	for _, key := range []string{"last_updated", "lastUpdated", "reportTs", "report_ts", "lastHeartbeat", "last_seen", "updatedAt", "updated_at", "timestamp", "ts"} {
		v, ok := m[key]
		if !ok || v == nil {
			continue
		}
		switch tv := v.(type) {
		case float64:
			if tv > 1e12 {
				return time.UnixMilli(int64(tv)).UTC()
			}
			if tv > 1e9 {
				return time.Unix(int64(tv), 0).UTC()
			}
		case string:
			s := strings.TrimSpace(tv)
			if t, err := time.Parse(time.RFC3339Nano, s); err == nil {
				return t.UTC()
			}
			if t, err := time.Parse(time.RFC3339, s); err == nil {
				return t.UTC()
			}
			if n, err := strconv.ParseInt(s, 10, 64); err == nil && n > 1e9 {
				if n > 1e12 {
					return time.UnixMilli(n).UTC()
				}
				return time.Unix(n, 0).UTC()
			}
		}
	}
	return time.Time{}
}
