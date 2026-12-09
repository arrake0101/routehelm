package probe

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"

	"strconv"
	"strings"

	"routehelm/internal/config"
	"routehelm/internal/lazyre"
)

const (
	probeTokenDomainWrite = "routehelm-probe-v1:write:"
	MaxSparklinePoints    = 1440 // 24h at 1-minute resolution
	MaxReportBodyBytes    = 64 * 1024
)

var (
	ErrProbeHubDisabled  = errors.New("probe hub is disabled or not configured")
	ErrProbeHubAuth      = errors.New("probe hub authentication failed")
	ErrInvalidProbeInput = errors.New("invalid probe hub input")
	reValidHubHostID     = lazyre.Regexp{Pattern: `^[a-zA-Z0-9][a-zA-Z0-9._-]{0,127}$`}
)

// CarrierRTTMs holds 3-carrier TCP latency measurements (ms).
type CarrierRTTMs struct {
	CT int `json:"CT"`
	CU int `json:"CU"`
	CM int `json:"CM"`
}

// TelemetrySparkPoint represents one 1-minute aggregated telemetry sample for sparkline rendering.
type TelemetrySparkPoint struct {
	TS     string   `json:"ts"`
	CT     int      `json:"CT"`
	CU     int      `json:"CU"`
	CM     int      `json:"CM"`
	CPUPct *float64 `json:"cpuPct,omitempty"`
	RxBps  *int64   `json:"rxBps,omitempty"`
	TxBps  *int64   `json:"txBps,omitempty"`
}

// HostTelemetryFrame is the canonical per-host real-time telemetry payload shared across
// Cloudflare Worker DO, Go Fallback Probe Hub, Desktop passive WS receiver, and Frontend UI.
type HostTelemetryFrame struct {
	HostID       string                `json:"hostId"`
	ReportedAt   string                `json:"reportedAt"`
	Online       bool                  `json:"online"`
	UptimeSec    int64                 `json:"uptimeSec"`
	CPUPct       float64               `json:"cpuPct"`
	MemUsedMB    int64                 `json:"memUsedMb"`
	MemTotalMB   int64                 `json:"memTotalMb"`
	SwapUsedMB   int64                 `json:"swapUsedMb"`
	DiskUsedPct  float64               `json:"diskUsedPct"`
	NetRxBps     int64                 `json:"netRxBps"`
	NetTxBps     int64                 `json:"netTxBps"`
	MonthRxBytes int64                 `json:"monthRxBytes"`
	MonthTxBytes int64                 `json:"monthTxBytes"`
	CarrierRTTMs CarrierRTTMs          `json:"carrierRttMs"`
	LossPct      float64               `json:"lossPct"`
	AgentVersion string                `json:"agentVersion"`
	Sparkline    []TelemetrySparkPoint `json:"sparkline"`
}

// ProbeHubStatus summarizes the active Probe Hub backend and passive WS receiver state.
type ProbeHubStatus struct {
	ConfiguredMode   string `json:"configuredMode"` // "auto" | "cloudflare" | "cfsm" | "host" | "disabled"
	ActiveBackend    string `json:"activeBackend"`  // "cloudflare" | "cfsm" | "host" | "none"
	ActiveEndpoint   string `json:"activeEndpoint"` // redacted public base URL
	PanelURL         string `json:"panelUrl,omitempty"`
	HasAPISecret     bool   `json:"hasApiSecret"`
	HasDeployToken   bool   `json:"hasDeployToken"`
	Protocol         string `json:"protocol,omitempty"` // "cfsm" | "legacy"
	ConnectionState  string `json:"connectionState"`    // "connected" | "connecting" | "fallback_http" | "disconnected" | "disabled"
	LastPushAt       string `json:"lastPushAt,omitempty"`
	OnlineHosts      int    `json:"onlineHosts"`
	TotalHosts       int    `json:"totalHosts"`
	LastError        string `json:"lastError,omitempty"`
	WSReconnectCount int    `json:"wsReconnectCount"`
}

// ProbeTelemetryEvent is emitted on Wails & SSE event "probe:telemetry".
type ProbeTelemetryEvent struct {
	Status                ProbeHubStatus       `json:"status"`
	Frames                []HostTelemetryFrame `json:"frames"`
	DeltaHostID           string               `json:"deltaHostId,omitempty"`
	EventType             string               `json:"eventType"` // "snapshot_init" | "telemetry_delta" | "history_backfill" | "host_offline" | "status_change"
	Seq                   uint64               `json:"seq,omitempty"`
	PanelServers          []CFPanelServerDTO   `json:"panelServers,omitempty"`
	PanelServersUpdatedAt string               `json:"panelServersUpdatedAt,omitempty"`
	PrunedHostIDs         []string             `json:"prunedHostIds,omitempty"`
}

// MonitorSnapshotDTO is returned purely from local Go memory + SQLite host enrichment (0 remote network calls)
// for <50ms instant Monitor Wall first paint and SSE reconnect reconciliation.
type MonitorSnapshotDTO struct {
	Status                ProbeHubStatus       `json:"status"`
	Frames                []HostTelemetryFrame `json:"frames"`
	PanelServers          []CFPanelServerDTO   `json:"panelServers"`
	PanelServersUpdatedAt string               `json:"panelServersUpdatedAt,omitempty"`
	PanelServersStale     bool                 `json:"panelServersStale"`
	Syncing               bool                 `json:"syncing"`
	ActiveThemeName       string               `json:"activeThemeName,omitempty"`
	ActiveThemeURL        string               `json:"activeThemeUrl"`
	SiteTitle             string               `json:"siteTitle"`
	Seq                   uint64               `json:"seq"`
}

// HubWireMessage is the canonical JSON envelope pushed over /v1/ws/client.
type HubWireMessage struct {
	Type   string               `json:"type"` // "snapshot_init" | "telemetry_delta" | "host_offline" | "ping" | "pong"
	Frames []HostTelemetryFrame `json:"frames,omitempty"`
	Frame  *HostTelemetryFrame  `json:"frame,omitempty"`
	HostID string               `json:"hostId,omitempty"`
	TS     int64                `json:"ts"`
}

// AgentReportPayload is submitted by remote host probes via /v1/ws/agent or POST /v1/report.
type AgentReportPayload struct {
	HostID       string       `json:"hostId"`
	ReportedAt   string       `json:"reportedAt,omitempty"`
	UptimeSec    int64        `json:"uptimeSec"`
	CPUPct       float64      `json:"cpuPct"`
	MemUsedMB    int64        `json:"memUsedMb"`
	MemTotalMB   int64        `json:"memTotalMb"`
	SwapUsedMB   int64        `json:"swapUsedMb"`
	DiskUsedPct  float64      `json:"diskUsedPct"`
	NetRxBps     int64        `json:"netRxBps"`
	NetTxBps     int64        `json:"netTxBps"`
	MonthRxBytes int64        `json:"monthRxBytes"`
	MonthTxBytes int64        `json:"monthTxBytes"`
	CarrierRTTMs CarrierRTTMs `json:"carrierRttMs"`
	LossPct      float64      `json:"lossPct"`
	AgentVersion string       `json:"agentVersion,omitempty"`
}

// DeployCloudflareHubRequest drives one-click Cloudflare Worker + Durable Object deployment.
type DeployCloudflareHubRequest struct {
	AccountID      string `json:"accountId"`
	APIToken       string `json:"apiToken,omitempty"` // transient plaintext stored into Vault as vault://probe/...
	TokenSecretRef string `json:"tokenSecretRef,omitempty"`
	WorkerName     string `json:"workerName,omitempty"`
	CustomDomain   string `json:"customDomain,omitempty"`
}

// DeployCloudflareHubResult reports the outcome of deploying the Cloudflare Worker + DO hub.
type DeployCloudflareHubResult struct {
	OK             bool            `json:"ok"`
	WorkerURL      string          `json:"workerUrl"`
	HealthOK       bool            `json:"healthOk"`
	WriteSecretRef string          `json:"writeSecretRef,omitempty"`
	ReadSecretRef  string          `json:"readSecretRef,omitempty"`
	TokenSecretRef string          `json:"tokenSecretRef,omitempty"`
	Message        string          `json:"message"`
	Status         *ProbeHubStatus `json:"status,omitempty"`
}

// DeployHostHubRequest drives one-click Fallback Host Probe Hub daemon + Caddy /probe/* setup.
type DeployHostHubRequest struct {
	HostID           string `json:"hostId"`
	PublicBaseURL    string `json:"publicBaseUrl,omitempty"`
	Port             int    `json:"port,omitempty"`
	ConfirmCaddyInit bool   `json:"confirmCaddyInit"`
}

// DeployHostHubResult reports the outcome of deploying the Fallback Host Probe Hub.
type DeployHostHubResult struct {
	OK              bool            `json:"ok"`
	Endpoint        string          `json:"endpoint"`
	HealthOK        bool            `json:"healthOk"`
	CaddyConfigured bool            `json:"caddyConfigured"`
	WriteSecretRef  string          `json:"writeSecretRef,omitempty"`
	ReadSecretRef   string          `json:"readSecretRef,omitempty"`
	Message         string          `json:"message"`
	Status          *ProbeHubStatus `json:"status,omitempty"`
}

// TestHubConnectionResult reports live /healthz + authenticated read check results.
type TestHubConnectionResult struct {
	OK            bool   `json:"ok"`
	ActiveBackend string `json:"activeBackend"`
	Endpoint      string `json:"endpoint"`
	LatencyMs     int64  `json:"latencyMs"`
	OnlineHosts   int    `json:"onlineHosts"`
	Message       string `json:"message"`
	Error         string `json:"error,omitempty"`
}

// RotateHubTokensResult reports the outcome of rotating Probe Hub write master secret + read token.
type RotateHubTokensResult struct {
	OK              bool            `json:"ok"`
	WriteSecretRef  string          `json:"writeSecretRef"`
	ReadSecretRef   string          `json:"readSecretRef"`
	RedeployedHosts int             `json:"redeployedHosts,omitempty"`
	Warnings        []string        `json:"warnings,omitempty"`
	Message         string          `json:"message"`
	Status          *ProbeHubStatus `json:"status,omitempty"`
}

// DeployProbeToHostsRequest batch-deploys or switches existing hosts to the active Probe Hub.
type DeployProbeToHostsRequest struct {
	HostIDs        []string `json:"hostIds"`
	TCPPingTargets []string `json:"tcpPingTargets,omitempty"`
	MirrorBase     string   `json:"mirrorBase,omitempty"`
	Version        string   `json:"version,omitempty"`
}

// HostProbeDeployItem reports per-host probe deployment status.
type HostProbeDeployItem struct {
	HostID   string `json:"hostId"`
	HostName string `json:"hostName,omitempty"`
	OK       bool   `json:"ok"`
	Message  string `json:"message,omitempty"`
	Error    string `json:"error,omitempty"`
}

// DeployProbeToHostsResult aggregates batch probe deployment outcomes.
type DeployProbeToHostsResult struct {
	Total     int                   `json:"total"`
	Succeeded int                   `json:"succeeded"`
	Failed    int                   `json:"failed"`
	Results   []HostProbeDeployItem `json:"results"`
	Message   string                `json:"message"`
}

// ValidateHubHostID ensures a hostId is safe for HMAC derivation, URL paths, and SQLite keys.
func ValidateHubHostID(hostID string) error {
	clean := strings.TrimSpace(hostID)
	if !reValidHubHostID.MatchString(clean) {
		return fmt.Errorf("%w: invalid hostId %q", ErrInvalidProbeInput, hostID)
	}
	return nil
}

// DeriveHostReportToken derives a domain-separated, per-host write-only token using HMAC-SHA256.
// Compromising one host's token NEVER exposes the master secret, cannot forge reports for other hosts,
// and CANNOT authenticate against desktop read endpoints (/v1/ws/client, /v1/snapshot, /v1/history).
func DeriveHostReportToken(masterSecret, hostID string) string {
	cleanMaster := strings.TrimSpace(masterSecret)
	cleanHost := strings.TrimSpace(hostID)
	if cleanMaster == "" || cleanHost == "" {
		return ""
	}
	mac := hmac.New(sha256.New, []byte(cleanMaster))
	mac.Write([]byte(probeTokenDomainWrite))
	mac.Write([]byte(cleanHost))
	return base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}

// VerifyHostReportToken verifies a presented per-host write token in constant time.
func VerifyHostReportToken(masterSecret, hostID, presented string) bool {
	if err := ValidateHubHostID(hostID); err != nil {
		return false
	}
	cleanMaster := strings.TrimSpace(masterSecret)
	cleanPresented := strings.TrimSpace(presented)
	if cleanMaster == "" || cleanPresented == "" {
		return false
	}
	expected := DeriveHostReportToken(cleanMaster, strings.TrimSpace(hostID))
	if expected == "" {
		return false
	}
	return hmac.Equal([]byte(expected), []byte(cleanPresented))
}

// VerifyReadToken checks a presented desktop read bearer token in constant time.
func VerifyReadToken(expectedReadToken, presented string) bool {
	cleanExpected := strings.TrimSpace(expectedReadToken)
	cleanPresented := strings.TrimSpace(presented)
	if cleanExpected == "" || cleanPresented == "" {
		return false
	}
	return hmac.Equal([]byte(cleanExpected), []byte(cleanPresented))
}

// GenerateRandomHubSecret creates a 32-byte cryptographically random URL-safe secret string.
func GenerateRandomHubSecret() (string, error) {
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		return "", fmt.Errorf("generate random probe hub secret: %w", err)
	}
	return base64.RawURLEncoding.EncodeToString(buf), nil
}

// ExtractBearerToken extracts an Authorization: Bearer <token> header value.
// Query-string tokens are intentionally NEVER accepted to prevent access-log secret leakage.
func ExtractBearerToken(r *http.Request) string {
	if r == nil {
		return ""
	}
	auth := strings.TrimSpace(r.Header.Get("Authorization"))
	if len(auth) > 7 && strings.EqualFold(auth[:7], "Bearer ") {
		return strings.TrimSpace(auth[7:])
	}
	return ""
}

// ValidateLoopbackListenAddr strictly restricts standalone --probe-hub-listen to 127.0.0.1:<port> or [::1]:<port>.
func ValidateLoopbackListenAddr(addr string) (string, error) {
	clean := strings.TrimSpace(addr)
	if clean == "" {
		return "127.0.0.1:19080", nil
	}
	host, portStr, err := net.SplitHostPort(clean)
	if err != nil {
		return "", fmt.Errorf("%w: invalid listen address %q", ErrInvalidProbeInput, addr)
	}
	port, err := strconv.Atoi(portStr)
	if err != nil || port < 1024 || port > 65535 {
		return "", fmt.Errorf("%w: listen port must be in [1024..65535], got %q", ErrInvalidProbeInput, portStr)
	}
	ip := net.ParseIP(strings.Trim(host, "[]"))
	if ip == nil || !ip.IsLoopback() {
		return "", fmt.Errorf("%w: probe hub must listen on loopback only (127.0.0.1 or ::1), got %q", ErrInvalidProbeInput, host)
	}
	return net.JoinHostPort(ip.String(), strconv.Itoa(port)), nil
}

// IsNativeCFSMHub reports whether Settings.ProbeHub is configured for native upstream CF-Server-Monitor protocol.
func IsNativeCFSMHub(cfg config.ProbeHubSettings) bool {
	mode := strings.ToLower(strings.TrimSpace(cfg.Mode))
	if mode == "disabled" {
		return false
	}
	if mode == "cfsm" {
		return true
	}
	if strings.TrimSpace(cfg.Endpoint) != "" || strings.TrimSpace(cfg.APISecretRef) != "" || strings.TrimSpace(cfg.AppPasswordRef) != "" {
		return true
	}
	return false
}

// ResolveActiveHub selects the active Probe Hub backend ("cloudflare" | "cfsm" | "host" | "none")
// and normalized public base endpoint according to Settings.ProbeHub.Mode.
func ResolveActiveHub(cfg config.ProbeHubSettings) (backend string, endpoint string) {
	mode := strings.ToLower(strings.TrimSpace(cfg.Mode))
	if mode == "" {
		mode = "auto"
	}
	if mode == "disabled" {
		return "none", ""
	}

	cfsmEndpoint := normalizeEndpointBase(cfg.Endpoint)
	cfEndpoint := normalizeEndpointBase(cfg.CFCustomDomain)
	if cfEndpoint == "" {
		cfEndpoint = normalizeEndpointBase(cfg.CFWorkerURL)
	}
	if cfsmEndpoint == "" {
		cfsmEndpoint = cfEndpoint
	}
	hostEndpoint := normalizeHostHubBase(cfg.FallbackPublicBaseURL)

	switch mode {
	case "cfsm":
		if cfsmEndpoint != "" {
			return "cfsm", cfsmEndpoint
		}
		return "none", ""
	case "cloudflare":
		if cfsmEndpoint != "" {
			return "cloudflare", cfsmEndpoint
		}
		return "none", ""
	case "host":
		if hostEndpoint != "" {
			return "host", hostEndpoint
		}
		return "none", ""
	default: // "auto": Native CFSM / Cloudflare priority -> Fallback host
		if cfsmEndpoint != "" {
			if IsNativeCFSMHub(cfg) && cfEndpoint == "" {
				return "cfsm", cfsmEndpoint
			}
			return "cloudflare", cfsmEndpoint
		}
		if hostEndpoint != "" {
			return "host", hostEndpoint
		}
		return "none", ""
	}
}

func normalizeEndpointBase(raw string) string {
	s := strings.TrimRight(strings.TrimSpace(raw), "/")
	if s == "" {
		return ""
	}
	if !strings.Contains(s, "://") {
		s = "https://" + s
	}
	u, err := url.Parse(s)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil {
		return ""
	}
	return strings.TrimRight(u.Scheme+"://"+u.Host+u.Path, "/")
}

func normalizeHostHubBase(raw string) string {
	base := normalizeEndpointBase(raw)
	if base == "" {
		return ""
	}
	// If the user supplied the root domain (e.g. https://sub.example.com), mount under /probe.
	// If they already passed .../probe or an explicit path, preserve it without double-prefixing.
	u, err := url.Parse(base)
	if err != nil {
		return base
	}
	if u.Path == "" || u.Path == "/" {
		return base + "/probe"
	}
	return base
}

// RedactEndpointForDisplay removes any accidental query/userinfo and returns clean scheme://host[/path].
func RedactEndpointForDisplay(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	u, err := url.Parse(s)
	if err != nil || u.Host == "" {
		return ""
	}
	u.User = nil
	u.RawQuery = ""
	u.Fragment = ""
	return strings.TrimRight(u.String(), "/")
}

// HTTPToWSURL converts http(s)://... to ws(s)://... safely.
func HTTPToWSURL(httpURL string) (string, error) {
	u, err := url.Parse(strings.TrimSpace(httpURL))
	if err != nil {
		return "", err
	}
	switch strings.ToLower(u.Scheme) {
	case "https":
		u.Scheme = "wss"
	case "http":
		u.Scheme = "ws"
	case "ws", "wss":
	default:
		return "", fmt.Errorf("unsupported scheme %q for websocket URL", u.Scheme)
	}
	return u.String(), nil
}
