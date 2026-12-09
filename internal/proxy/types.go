package proxy

import (
	"errors"
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Runtime lifecycle states for ProxyRuntimeStatus.State.
const (
	StateStopped  = "stopped"
	StateStarting = "starting"
	StateRunning  = "running"
	StateStopping = "stopping"
	StateError    = "error"
)

// Routing modes supported by sing-box Clash API.
const (
	ModeRule   = "rule"
	ModeGlobal = "global"
	ModeDirect = "direct"
)

// Active configuration source kinds.
const (
	SourceSubscriptionProfile = "subscription_profile"
	SourceExternalFile        = "external_file"
)

// Managed external profile types and auto-update defaults.
const (
	ProfileTypeLocal  = "local"
	ProfileTypeRemote = "remote"

	DefaultAutoUpdateIntervalMinutes = 60
	MinAutoUpdateIntervalMinutes     = 15
)

// TUN mode values.
const (
	TunModeDisabled = "disabled"
	TunModeEnabled  = "enabled"
	TunModeReserved = "reserved"
)

// Default local proxy inbound settings.
const (
	DefaultMixedHost = "127.0.0.1"
	DefaultMixedPort = 7897
)

// Event names emitted via EmitFunc.
const (
	EventProxyStatus      = "proxy:status"
	EventProxyTraffic     = "proxy:traffic"
	EventProxyMemory      = "proxy:memory"
	EventProxyLog         = "proxy:log"
	EventProxyConnections = "proxy:connections"
)

// Sentinel errors returned by the proxy runtime package.
var (
	ErrPortInUse          = errors.New("proxy listen port already in use")
	ErrKernelMissing      = errors.New("sing-box kernel binary is not installed")
	ErrNotRunning         = errors.New("proxy sidecar is not running")
	ErrAlreadyRunning     = errors.New("proxy sidecar is already running")
	ErrInvalidMode          = errors.New("invalid proxy routing mode")
	ErrInvalidProfilePath   = errors.New("invalid external proxy profile path")
	ErrTunPrivilegeRequired = errors.New("administrator privileges or RouteHelm Core Service required for TUN mode")
)

// PortInUseError reports a pre-flight TCP bind conflict before spawning sing-box.
type PortInUseError struct {
	Addr string
	Port int
	Err  error
}

func (e *PortInUseError) Error() string {
	if e == nil {
		return ErrPortInUse.Error()
	}
	if e.Addr != "" {
		return fmt.Sprintf("proxy port %d (%s) is already in use: %v", e.Port, e.Addr, e.Err)
	}
	return fmt.Sprintf("proxy port %d is already in use: %v", e.Port, e.Err)
}

func (e *PortInUseError) Unwrap() error {
	return ErrPortInUse
}

// ProxyRuntimeStatus represents the full runtime snapshot exposed to the UI.
type ProxyRuntimeStatus struct {
	Running             bool     `json:"running"`
	State               string   `json:"state"`
	PID                 int      `json:"pid"`
	StartedAt           string   `json:"startedAt,omitempty"`
	UptimeSec           int64    `json:"uptimeSec"`
	KernelVersion       string   `json:"kernelVersion"`
	KernelSource        string   `json:"kernelSource"`
	KernelPath          string   `json:"kernelPath"`
	KernelInstalled     bool     `json:"kernelInstalled"`
	Mode                string   `json:"mode"`
	ModeList            []string `json:"modeList"`
	GroupCount          int      `json:"groupCount"`
	HasGroups           bool     `json:"hasGroups"`
	MixedListen         string   `json:"mixedListen"`
	MixedPort           int      `json:"mixedPort"`
	AllowLAN            bool     `json:"allowLan"`
	SystemProxyEnabled              bool     `json:"systemProxyEnabled"`
	SysProxyGuardActive             bool     `json:"sysProxyGuardActive"`
	TunEnabled                      bool     `json:"tunEnabled"`
	TunMode                         string   `json:"tunMode"`
	TunStack                        string   `json:"tunStack,omitempty"`
	TunInterface                    string   `json:"tunInterface,omitempty"`
	ServiceInstalled                bool     `json:"serviceInstalled"`
	ServiceRunning                  bool     `json:"serviceRunning"`
	ServiceVersion                  string   `json:"serviceVersion,omitempty"`
	RunningViaService               bool     `json:"runningViaService"`
	StartupMs                       int64    `json:"startupMs,omitempty"`
	CachedRuleSets                  int      `json:"cachedRuleSets"`
	ActiveSourceKind                string   `json:"activeSourceKind"`
	ActiveProfileID                 string   `json:"activeProfileId"`
	ActiveProfileName               string   `json:"activeProfileName"`
	ActiveProfileVersion            int      `json:"activeProfileVersion,omitempty"`
	LatestPublishedVersion          int      `json:"latestPublishedVersion,omitempty"`
	ActiveProfileLastUpdated        string   `json:"activeProfileLastUpdated,omitempty"`
	ActiveProfileAutoUpdate         bool     `json:"activeProfileAutoUpdate,omitempty"`
	ActiveProfileAutoUpdateInterval int      `json:"activeProfileAutoUpdateInterval,omitempty"`
	UpRateBps           int64    `json:"upRateBps"`
	DownRateBps         int64    `json:"downRateBps"`
	UpTotalBytes        int64    `json:"upTotalBytes"`
	DownTotalBytes      int64    `json:"downTotalBytes"`
	MemoryBytes         int64    `json:"memoryBytes"`
	ActiveConnections   int      `json:"activeConnections"`
	AntiLoopHostCount   int      `json:"antiLoopHostCount"`
	AntiLoopProbeDomain string   `json:"antiLoopProbeDomain,omitempty"`
	LastError           string   `json:"lastError,omitempty"`
}

// ProxyGroupDTO describes an outbound proxy group (selector / urltest / fallback).
type ProxyGroupDTO struct {
	Name  string              `json:"name"`
	Type  string              `json:"type"`
	Now   string              `json:"now"`
	All   []string            `json:"all"`
	Nodes []ProxyGroupNodeDTO `json:"nodes"`
}

// ProxyGroupNodeDTO describes a node inside a proxy group.
type ProxyGroupNodeDTO struct {
	Name        string   `json:"name"`
	Type        string   `json:"type"`
	DelayMs     int      `json:"delayMs"`
	SelfHosted  bool     `json:"selfHosted"`
	HostID      string   `json:"hostId,omitempty"`
	ProbeOnline *bool    `json:"probeOnline,omitempty"`
	QuotaPct    *float64 `json:"quotaPct,omitempty"`
}

// ProxyConnectionDTO represents an active or recently closed proxied connection.
type ProxyConnectionDTO struct {
	ID              string   `json:"id"`
	Host            string   `json:"host"`
	DestinationIP   string   `json:"destinationIp"`
	DestinationPort string   `json:"destinationPort"`
	Network         string   `json:"network"`
	Type            string   `json:"type"`
	Inbound         string   `json:"inbound,omitempty"`
	InboundType     string   `json:"inboundType,omitempty"`
	Outbound        string   `json:"outbound,omitempty"`
	Source          string   `json:"source,omitempty"`
	Process         string   `json:"process"`
	ProcessPath     string   `json:"processPath"`
	Rule            string   `json:"rule"`
	RulePayload     string   `json:"rulePayload"`
	Chains          []string `json:"chains"`
	UploadBytes     int64    `json:"uploadBytes"`
	DownloadBytes   int64    `json:"downloadBytes"`
	UpRateBps       int64    `json:"upRateBps"`
	DownRateBps     int64    `json:"downRateBps"`
	Start           string   `json:"start"`
	ClosedAt        string   `json:"closedAt,omitempty"`
	Closed          bool     `json:"closed"`
}

// ConnectionsSnapshotDTO aggregates traffic totals along with active and recently closed connections.
type ConnectionsSnapshotDTO struct {
	UploadTotal   int64                `json:"uploadTotal"`
	DownloadTotal int64                `json:"downloadTotal"`
	Active        []ProxyConnectionDTO `json:"active"`
	Closed        []ProxyConnectionDTO `json:"closed"`
}

// ProxyRuleDTO represents a single routing rule returned by Clash API /rules.
type ProxyRuleDTO struct {
	Index    int    `json:"index"`
	Type     string `json:"type"`
	Payload  string `json:"payload"`
	Proxy    string `json:"proxy"`
	AntiLoop bool   `json:"antiLoop"`
}

// ProxyLogEntry represents a single scrubbed sidecar or Clash API log line.
type ProxyLogEntry struct {
	Timestamp string `json:"timestamp"`
	Level     string `json:"level"`
	Payload   string `json:"payload"`
}

// ExternalProxyProfile represents a user-imported local or remote sing-box .json/.jsonc configuration.
type ExternalProxyProfile struct {
	ID                        string `json:"id"`
	Name                      string `json:"name"`
	Type                      string `json:"type"` // "local" | "remote" (default "local" if empty)
	Path                      string `json:"path"`
	RemoteURL                 string `json:"remoteUrl,omitempty"` // scrubbed of userinfo password
	AutoUpdate                bool   `json:"autoUpdate"`
	AutoUpdateIntervalMinutes int    `json:"autoUpdateIntervalMinutes"` // default 60, min 15
	LastUpdated               string `json:"lastUpdated,omitempty"`     // RFC3339
	UpdatedAt                 string `json:"updatedAt"`
}

// BuiltinProfileSnapshotMeta records the pinned local snapshot metadata for a built-in SubscriptionProfile
// under <DataDir>/proxy_profiles/builtin_<profileId>.json so Local Proxy stays decoupled from draft pool edits.
type BuiltinProfileSnapshotMeta struct {
	ProfileID                 string `json:"profileId"`
	SnapshotPath              string `json:"snapshotPath"`
	LoadedVersion             int    `json:"loadedVersion"`
	LastUpdated               string `json:"lastUpdated,omitempty"`     // RFC3339
	AutoUpdate                bool   `json:"autoUpdate"`
	AutoUpdateIntervalMinutes int    `json:"autoUpdateIntervalMinutes"` // default 60, min 15
}

// STUNCheckResult reports the outcome of an RFC 5389 UDP STUN Binding Request.
type STUNCheckResult struct {
	Server        string `json:"server"`
	Reachable     bool   `json:"reachable"`
	MappedAddress string `json:"mappedAddress"`
	NATBehavior   string `json:"natBehavior"`
	LatencyMs     int    `json:"latencyMs"`
	Error         string `json:"error,omitempty"`
}

// ConnectivityTarget specifies a target endpoint for proxy reachability testing.
type ConnectivityTarget struct {
	Target string `json:"target"`
	URL    string `json:"url"`
}

// ConnectivityCheckResult reports the outcome of dialing a target through the active local proxy.
type ConnectivityCheckResult struct {
	Target    string `json:"target"`
	URL       string `json:"url"`
	Reachable bool   `json:"reachable"`
	LatencyMs int    `json:"latencyMs"`
	Error     string `json:"error,omitempty"`
}

// TrafficSample represents an incremental bandwidth tick from Clash API /traffic.
type TrafficSample struct {
	UpRateBps      int64 `json:"upRateBps"`
	DownRateBps    int64 `json:"downRateBps"`
	UpTotalBytes   int64 `json:"upTotalBytes"`
	DownTotalBytes int64 `json:"downTotalBytes"`
}

// MemorySample represents memory usage reported by Clash API /memory.
type MemorySample struct {
	MemoryBytes int64 `json:"memoryBytes"`
}

// DefaultConnectivityTargets returns the built-in connectivity targets.
func DefaultConnectivityTargets() []ConnectivityTarget {
	return []ConnectivityTarget{
		{Target: "Anthropic", URL: "https://api.anthropic.com/"},
		{Target: "OpenAI", URL: "https://api.openai.com/"},
		{Target: "GitHub", URL: "https://github.com/"},
		{Target: "Google", URL: "https://www.google.com/generate_204"},
		{Target: "Cloudflare", URL: "https://cp.cloudflare.com/generate_204"},
	}
}

// ValidateMode validates any non-empty trimmed custom or built-in routing mode name
// (<= 64 printable UTF-8 runes, no control characters).
func ValidateMode(mode string) (string, error) {
	trimmed := strings.TrimSpace(mode)
	if trimmed == "" {
		return "", fmt.Errorf("%w: mode is empty", ErrInvalidMode)
	}
	if !utf8.ValidString(trimmed) {
		return "", fmt.Errorf("%w: mode contains invalid UTF-8", ErrInvalidMode)
	}
	if utf8.RuneCountInString(trimmed) > 64 {
		return "", fmt.Errorf("%w: mode exceeds 64 characters", ErrInvalidMode)
	}
	for _, r := range trimmed {
		if unicode.IsControl(r) || !unicode.IsPrint(r) {
			return "", fmt.Errorf("%w: mode contains control or non-printable characters", ErrInvalidMode)
		}
	}
	return trimmed, nil
}

// MatchModeInList matches mode case-insensitively against modeList and returns the canonical entry.
func MatchModeInList(mode string, modeList []string) (string, bool) {
	trimmed := strings.TrimSpace(mode)
	if trimmed == "" || len(modeList) == 0 {
		return "", false
	}
	for _, item := range modeList {
		if strings.EqualFold(item, trimmed) {
			return item, true
		}
	}
	return "", false
}

// NormalizeMode validates and normalizes a routing mode string.
// Built-in modes normalize to lowercase when empty, while custom printable modes (<= 64 chars) are preserved.
func NormalizeMode(mode string) (string, error) {
	trimmed := strings.TrimSpace(mode)
	if trimmed == "" {
		return ModeRule, nil
	}
	return ValidateMode(trimmed)
}
