package subscription

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
)

const (
	DefaultSourceExcludeRegex = `剩余流量|到期|官网|重置|套餐|过期`
	OfficialRoutingProfileID  = "rp_official_tiered"
	DefaultMobileMTU          = 1400
)

var (
	ErrInvalidInput        = errors.New("invalid subscription input")
	ErrStrictTierForbidden = errors.New("external subscription sources cannot default to 'strict' tier")
	ErrStrictGuardBlocked  = errors.New("strict guard blocked publish")
	ErrDetourCycle         = errors.New("detour node chain contains a cycle")
	ErrConfirmRequired     = errors.New("explicit user confirmation required")
	ErrPublishVerifyFailed = errors.New("origin publish verification failed")
	ErrHostNotBound        = errors.New("publish host is not configured")
)

type SubscriptionSource struct {
	ID                 string `json:"id"`
	Name               string `json:"name"`
	URLSecretRef       string `json:"urlSecretRef"`
	UserAgent          string `json:"userAgent"`
	SyncCron           string `json:"syncCron,omitempty"`
	FilterIncludeRegex string `json:"filterIncludeRegex,omitempty"`
	FilterExcludeRegex string `json:"filterExcludeRegex,omitempty"`
	NamePrefix         string `json:"namePrefix,omitempty"`
	DefaultTier        string `json:"defaultTier"` // strictly "proxy" | "download"
	UploadBytes        int64  `json:"uploadBytes"`
	DownloadBytes      int64  `json:"downloadBytes"`
	TotalBytes         int64  `json:"totalBytes"`
	ExpireAt           string `json:"expireAt,omitempty"`
	LastSyncedAt       string `json:"lastSyncedAt,omitempty"`
	LastError          string `json:"lastError,omitempty"`
	NodeCount          int    `json:"nodeCount,omitempty"`
	CreatedAt          string `json:"createdAt,omitempty"`
	UpdatedAt          string `json:"updatedAt,omitempty"`
}

type SaveSourceInput struct {
	ID                 string `json:"id,omitempty"`
	Name               string `json:"name"`
	URL                string `json:"url,omitempty"` // transient plaintext; stored encrypted into Vault
	URLSecretRef       string `json:"urlSecretRef,omitempty"`
	UserAgent          string `json:"userAgent,omitempty"`
	SyncCron           string `json:"syncCron,omitempty"`
	FilterIncludeRegex string `json:"filterIncludeRegex,omitempty"`
	FilterExcludeRegex string `json:"filterExcludeRegex,omitempty"`
	NamePrefix         string `json:"namePrefix,omitempty"`
	DefaultTier        string `json:"defaultTier"` // strictly "proxy" | "download"
}

type SyncSourceResult struct {
	Source             SubscriptionSource `json:"source"`
	FormatDetected     string             `json:"formatDetected"`
	AddedCount         int                `json:"addedCount"`
	UpdatedCount       int                `json:"updatedCount"`
	RemovedCount       int                `json:"removedCount"`
	FilteredOutCount   int                `json:"filteredOutCount"`
	PreservedTierCount int                `json:"preservedTierCount"`
	TotalNodes         int                `json:"totalNodes"`
	Warnings           []string           `json:"warnings,omitempty"`
}

type ProxyNode struct {
	ID                string   `json:"id"`
	Name              string   `json:"name"`
	SourceType        string   `json:"sourceType"` // "self_hosted" | "subscription" | "manual"
	HostID            string   `json:"hostId,omitempty"`
	SubscriptionID    string   `json:"subscriptionId,omitempty"`
	StableFingerprint string   `json:"stableFingerprint"`
	Protocol          string   `json:"protocol"` // "vless" | "anytls" | "hysteria2" | "trojan" | "shadowsocks" | "vmess" | "tuic"
	Server            string   `json:"server"`
	Port              int      `json:"port"`
	ConfigJSON        string   `json:"configJson"`
	SecretRef         string   `json:"secretRef"`
	DetourNodeID      string   `json:"detourNodeId,omitempty"`
	Tier              string   `json:"tier"` // "strict" | "quality" | "proxy" | "download" | "disabled"
	TierLocked        bool     `json:"tierLocked"`
	IsPrimary         bool     `json:"isPrimary"`
	Region            string   `json:"region,omitempty"`
	Tags              []string `json:"tags"`
	IPQualitySummary  string   `json:"ipQualitySummary,omitempty"`
	RTTMs             int      `json:"rttMs"`
	ThroughputMbps    float64  `json:"throughputMbps"`
	Status            string   `json:"status"` // "active" | "degraded" | "dead" | "disabled"
	LastTestedAt      string   `json:"lastTestedAt,omitempty"`
	CreatedAt         string   `json:"createdAt,omitempty"`
	UpdatedAt         string   `json:"updatedAt,omitempty"`
}

type SubscriptionNodeFilter struct {
	SourceTypes        []string `json:"sourceTypes,omitempty"`
	Tiers              []string `json:"tiers,omitempty"`
	Regions            []string `json:"regions,omitempty"`
	Protocols          []string `json:"protocols,omitempty"`
	ActiveOnly         *bool    `json:"activeOnly,omitempty"`
	PrimaryPerHostOnly bool     `json:"primaryPerHostOnly,omitempty"`
}

type RoutingBaseline struct {
	BlockAAAA      bool `json:"blockAAAA"`
	BlockHttpsSvcb bool `json:"blockHttpsSvcb"`
	MobileMTU      int  `json:"mobileMtu"`
	DNSSplitBySlot bool `json:"dnsSplitBySlot"`
}

type RoutingRule struct {
	ID        string   `json:"id"`
	Enabled   bool     `json:"enabled"`
	MatchType string   `json:"matchType"` // "domain" | "domain_suffix" | "domain_keyword" | "ip_cidr" | "geosite" | "geoip" | "process_name"
	Values    []string `json:"values"`
	Slot      string   `json:"slot"` // "strict" | "quality" | "proxy" | "download" | "direct" | "block"
	Comment   string   `json:"comment,omitempty"`
}

type RuleSetPreset struct {
	ID            string   `json:"id"`
	Name          string   `json:"name"`
	NameEN        string   `json:"nameEn,omitempty"`
	Description   string   `json:"description,omitempty"`
	DescriptionEN string   `json:"descriptionEn,omitempty"`
	Enabled       bool     `json:"enabled"`
	Slot          string   `json:"slot"` // "strict" | "quality" | "proxy" | "download" | "direct" | "block"
	RuleSetTags   []string `json:"ruleSetTags"`
	RuleSetURLs   []string `json:"ruleSetUrls,omitempty"`
}

type RoutingProfile struct {
	ID                 string          `json:"id"`
	Name               string          `json:"name"`
	NameEN             string          `json:"nameEn,omitempty"`
	IsBuiltin          bool            `json:"isBuiltin"`
	Description        string          `json:"description,omitempty"`
	DescriptionEN      string          `json:"descriptionEn,omitempty"`
	L0Baseline         RoutingBaseline `json:"l0Baseline"`
	L1CustomRules      []RoutingRule   `json:"l1CustomRules"`
	L2RuleSets         []RuleSetPreset `json:"l2RuleSets"`
	FinalSlot          string          `json:"finalSlot"` // "strict" | "quality" | "proxy" | "download" | "direct" | "block"
	CustomTemplatePath string          `json:"customTemplatePath,omitempty"`
	CreatedAt          string          `json:"createdAt,omitempty"`
	UpdatedAt          string          `json:"updatedAt,omitempty"`
}

type SubscriptionProfile struct {
	ID               string                 `json:"id"`
	Name             string                 `json:"name"`
	TargetFormat     string                 `json:"targetFormat"` // "singbox_mobile" | "singbox_desktop" | "clash_mihomo" | "uri_list"
	RoutingProfileID string                 `json:"routingProfileId"`
	NodeFilter       SubscriptionNodeFilter `json:"nodeFilter"`
	StrictGuard      bool                   `json:"strictGuard"`
	PublishMode      string                 `json:"publishMode"` // "sftp_static" | "local_export"
	PublishHostID    string                 `json:"publishHostId,omitempty"`
	PublicBaseURL    string                 `json:"publicBaseUrl,omitempty"`
	RemoteDir        string                 `json:"remoteDir,omitempty"`
	FileSlug         string                 `json:"fileSlug"`
	TokenSecretRef   string                 `json:"tokenSecretRef,omitempty"`
	LastPublishedAt  string                 `json:"lastPublishedAt,omitempty"`
	LastSHA256       string                 `json:"lastSha256,omitempty"`
	LastError        string                 `json:"lastError,omitempty"`
	CreatedAt        string                 `json:"createdAt,omitempty"`
	UpdatedAt        string                 `json:"updatedAt,omitempty"`
}

type PublishLog struct {
	ID            string `json:"id"`
	ProfileID     string `json:"profileId"`
	Action        string `json:"action"` // "publish" | "rotate" | "revoke" | "local_export"
	Status        string `json:"status"` // "succeeded" | "failed"
	NodeCount     int    `json:"nodeCount"`
	SHA256        string `json:"sha256,omitempty"`
	VerifyStatus  string `json:"verifyStatus,omitempty"`
	VerifyMessage string `json:"verifyMessage,omitempty"`
	ErrorText     string `json:"errorText,omitempty"`
	CreatedAt     string `json:"createdAt"`
}

type CompileGateResult struct {
	Name     string `json:"name"`
	Passed   bool   `json:"passed"`
	Message  string `json:"message"`
	Severity string `json:"severity,omitempty"` // "error" | "warn" | "info"
}

type CompilePreviewResult struct {
	ProfileID         string              `json:"profileId"`
	TargetFormat      string              `json:"targetFormat"`
	OK                bool                `json:"ok"`
	StrictGuardPassed bool                `json:"strictGuardPassed"`
	ValidatorMode     string              `json:"validatorMode"` // "sing-box" | "builtin"
	ValidatorMessage  string              `json:"validatorMessage,omitempty"`
	Gates             []CompileGateResult `json:"gates"`
	NodeCount         int                 `json:"nodeCount"`
	SlotCounts        map[string]int      `json:"slotCounts"`
	AddedTags         []string            `json:"addedTags,omitempty"`
	RemovedTags       []string            `json:"removedTags,omitempty"`
	SHA256            string              `json:"sha256"`
	RedactedPreview   string              `json:"redactedPreview"`
	Errors            []string            `json:"errors,omitempty"`
	Warnings          []string            `json:"warnings,omitempty"`
}

type PublishResult struct {
	Profile       SubscriptionProfile   `json:"profile"`
	Log           PublishLog            `json:"log"`
	Preview       *CompilePreviewResult `json:"preview,omitempty"`
	MaskedURL     string                `json:"maskedUrl,omitempty"`
	RemotePath    string                `json:"remotePath,omitempty"`
	LocalPath     string                `json:"localPath,omitempty"`
	VerifyStatus  string                `json:"verifyStatus,omitempty"`
	VerifyMessage string                `json:"verifyMessage,omitempty"`
}

type PublishHostProbeResult struct {
	HostID               string   `json:"hostId"`
	DetectedServer       string   `json:"detectedServer"` // "caddy" | "nginx" | "none"
	CaddyInstalled       bool     `json:"caddyInstalled"`
	NginxInstalled       bool     `json:"nginxInstalled"`
	RecommendedRemoteDir string   `json:"recommendedRemoteDir"`
	Ready                bool     `json:"ready"`
	InstalledNow         bool     `json:"installedNow,omitempty"`
	RequiresConfirm      bool     `json:"requiresConfirm,omitempty"`
	Summary              string   `json:"summary"`
	Warnings             []string `json:"warnings,omitempty"`
}

type RevealedPublishURL struct {
	SubscribeURL     string `json:"subscribeUrl"`
	SingboxImportURL string `json:"singboxImportUrl"`
	ClashImportURL   string `json:"clashImportUrl,omitempty"`
	FileName         string `json:"fileName"`
	SHA256           string `json:"sha256,omitempty"`
}

type SimulateRouteInput struct {
	RoutingProfileID string `json:"routingProfileId"`
	Target           string `json:"target"`
	QueryType        string `json:"queryType,omitempty"` // "A" | "AAAA" | "HTTPS" (default "A")
}

type SimulateRouteResult struct {
	RoutingProfileID   string   `json:"routingProfileId"`
	Target             string   `json:"target"`
	TargetKind         string   `json:"targetKind"`   // "domain" | "ipv4" | "ipv6" | "process"
	QueryType          string   `json:"queryType"`    // "A" | "AAAA" | "HTTPS"
	MatchedLayer       string   `json:"matchedLayer"` // "L0" | "L1" | "L2" | "FINAL"
	MatchedRule        string   `json:"matchedRule"`
	MatchedRuleID      string   `json:"matchedRuleId,omitempty"`
	MatchedPresetID    string   `json:"matchedPresetId,omitempty"`
	TargetSlot         string   `json:"targetSlot"` // "strict" | "quality" | "proxy" | "download" | "direct" | "block"
	DNSRouteNote       string   `json:"dnsRouteNote"`
	CandidateNodeCount int      `json:"candidateNodeCount"`
	CandidateSample    []string `json:"candidateSample"`
}

type ImportNodesInput struct {
	RawText     string `json:"rawText"`
	DefaultTier string `json:"defaultTier,omitempty"` // strictly "proxy" | "download"
	NamePrefix  string `json:"namePrefix,omitempty"`
}

type ImportNodesResult struct {
	FormatDetected string      `json:"formatDetected"`
	ImportedCount  int         `json:"importedCount"`
	SkippedCount   int         `json:"skippedCount"`
	Nodes          []ProxyNode `json:"nodes"`
	Warnings       []string    `json:"warnings,omitempty"`
}

// SelfHostedNodeSpec describes one protocol endpoint deployed on a RouteHelm-managed host.
type SelfHostedNodeSpec struct {
	Name             string
	Protocol         string // "vless" | "anytls"
	Server           string
	Port             int
	UUID             string
	Password         string
	Flow             string
	RealityServer    string
	RealityPublicKey string
	RealityShortID   string
	IsPrimary        bool
	Region           string
	Tier             string // optional initial tier for self-hosted node (default "quality")
	IPQualitySummary string
}

// SpeedtestNodeMetric carries v1 quick speedtest results synced onto proxy_nodes.
type SpeedtestNodeMetric struct {
	HostID         string
	Protocol       string
	RTTMs          int
	ThroughputMbps float64
	Status         string // "active" | "degraded" | "dead"
}

var (
	reFileSlug     = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._-]{0,63}$`)
	rePublishToken = regexp.MustCompile(`^[a-zA-Z0-9_-]{16,128}$`)
)

func ValidateSourceDefaultTier(tier string) (string, error) {
	t := strings.ToLower(strings.TrimSpace(tier))
	if t == "" {
		return "proxy", nil
	}
	if t == "strict" {
		return "", ErrStrictTierForbidden
	}
	if t != "proxy" && t != "download" {
		return "", fmt.Errorf("%w: source defaultTier must be 'proxy' or 'download', got %q", ErrInvalidInput, tier)
	}
	return t, nil
}

func ValidateNodeTier(tier string) (string, error) {
	t := strings.ToLower(strings.TrimSpace(tier))
	switch t {
	case "strict", "quality", "proxy", "download", "disabled":
		return t, nil
	default:
		return "", fmt.Errorf("%w: unsupported node tier %q", ErrInvalidInput, tier)
	}
}

func ValidateRoutingSlot(slot string) (string, error) {
	s := strings.ToLower(strings.TrimSpace(slot))
	switch s {
	case "strict", "quality", "proxy", "download", "direct", "block":
		return s, nil
	default:
		return "", fmt.Errorf("%w: unsupported routing slot %q", ErrInvalidInput, slot)
	}
}

func ValidateProtocol(proto string) (string, error) {
	p := strings.ToLower(strings.TrimSpace(proto))
	switch p {
	case "vless", "anytls", "hysteria2", "trojan", "shadowsocks", "vmess", "tuic":
		return p, nil
	case "hy2":
		return "hysteria2", nil
	case "ss":
		return "shadowsocks", nil
	default:
		return "", fmt.Errorf("%w: unsupported proxy protocol %q", ErrInvalidInput, proto)
	}
}

func ValidateTargetFormat(f string) (string, error) {
	tf := strings.ToLower(strings.TrimSpace(f))
	switch tf {
	case "singbox_mobile", "singbox_desktop", "clash_mihomo", "uri_list":
		return tf, nil
	default:
		return "", fmt.Errorf("%w: unsupported targetFormat %q", ErrInvalidInput, f)
	}
}

func ValidateRoutingMatchType(mt string) (string, error) {
	m := strings.ToLower(strings.TrimSpace(mt))
	switch m {
	case "domain", "domain_suffix", "domain_keyword", "ip_cidr", "geosite", "geoip", "process_name":
		return m, nil
	default:
		return "", fmt.Errorf("%w: unsupported routing matchType %q", ErrInvalidInput, mt)
	}
}

func ValidateFileSlug(slug string) (string, error) {
	s := strings.TrimSpace(slug)
	if s == "" || strings.Contains(s, "..") || !reFileSlug.MatchString(s) {
		return "", fmt.Errorf("%w: invalid fileSlug %q", ErrInvalidInput, slug)
	}
	return s, nil
}
