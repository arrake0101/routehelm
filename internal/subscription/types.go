package subscription

import (
	"errors"
	"fmt"

	"routehelm/internal/lazyre"
	"strings"
)

const (
	DefaultSourceExcludeRegex        = `剩余流量|到期|官网|重置|套餐|过期`
	OfficialRoutingProfileID         = "rp_official_tiered"
	DefaultMobileMTU                 = 1400
	DetourRelayGroupSentinel         = "__relay_group__"
	RelaySelectorTag                 = "中转"
	GlobalSelectorTag                = "全局"
	DefaultAutoSubscriptionUserAgent = "clash-verge/v2.0.0"
	DefaultCloudflareConnectorID     = "cloudflare"
	DefaultCloudflareWorkerName      = "routehelm-sub"
)

var (
	ErrInvalidInput        = errors.New("invalid subscription input")
	ErrStrictTierForbidden = errors.New("external subscription sources cannot default to 'strict' tier")
	ErrStrictGuardBlocked  = errors.New("strict guard blocked publish")
	ErrExitRelayGuard      = errors.New("plaintext residential proxy node requires a detour relay")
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
	TotalNodeCount     int    `json:"totalNodeCount,omitempty"`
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
	Protocol          string   `json:"protocol"` // "vless" | "anytls" | "hysteria2" | "trojan" | "shadowsocks" | "vmess" | "tuic" | "http" | "socks"
	Server            string   `json:"server"`
	Port              int      `json:"port"`
	ConfigJSON        string   `json:"configJson"`
	SecretRef         string   `json:"secretRef"`
	DetourNodeID      string   `json:"detourNodeId,omitempty"` // "" | "__relay_group__" | "<nodeId>"
	Tier              string   `json:"tier"`                   // "strict" | "quality" | "proxy" | "download" | "disabled"
	TierLocked        bool     `json:"tierLocked"`
	IsPrimary         bool     `json:"isPrimary"`
	Region            string   `json:"region,omitempty"`
	Multiplier        string   `json:"multiplier,omitempty"`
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
	SelectionMode                string   `json:"selectionMode,omitempty"` // "rule" (default) | "manual"
	SourceTypes                  []string `json:"sourceTypes,omitempty"`
	SourceIDs                    []string `json:"sourceIds,omitempty"`
	Tiers                        []string `json:"tiers,omitempty"`
	Regions                      []string `json:"regions,omitempty"`
	Protocols                    []string `json:"protocols,omitempty"`
	IncludeNodeIDs               []string `json:"includeNodeIds,omitempty"`
	ExcludeNodeIDs               []string `json:"excludeNodeIds,omitempty"`
	IncludeExternalSubscriptions *bool    `json:"includeExternalSubscriptions,omitempty"`
	ActiveOnly                   *bool    `json:"activeOnly,omitempty"`
	PrimaryPerHostOnly           bool     `json:"primaryPerHostOnly,omitempty"`
}

type PolicyGroupSpec struct {
	ID                  string `json:"id"`
	Name                string `json:"name"`
	NameEN              string `json:"nameEn,omitempty"`
	Description         string `json:"description,omitempty"`
	DescriptionEN       string `json:"descriptionEn,omitempty"`
	Role                string `json:"role"` // "strict" | "quality" | "proxy" | "download" | "custom" | "relay"
	DefaultNodeID       string `json:"defaultNodeId,omitempty"`
	StrictNoExternalSub bool   `json:"strictNoExternalSub,omitempty"`
}

type RoutingBaseline struct {
	BlockAAAA              bool `json:"blockAAAA"`
	BlockHttpsSvcb         bool `json:"blockHttpsSvcb"`
	MobileMTU              int  `json:"mobileMtu"`
	DNSSplitBySlot         bool `json:"dnsSplitBySlot"`
	EnableFakeIP           bool `json:"enableFakeIp"`
	ECSEvaluate            bool `json:"ecsEvaluate"`
	PredefinedNoErrorAAAA  bool `json:"predefinedNoErrorAaaa"`
	RejectQUIC             bool `json:"rejectQuic"`
	RuleSetBootstrapDirect bool `json:"ruleSetBootstrapDirect"`
}

type RoutingRule struct {
	ID        string   `json:"id"`
	Enabled   bool     `json:"enabled"`
	MatchType string   `json:"matchType"` // "domain" | "domain_suffix" | "domain_keyword" | "ip_cidr" | "geosite" | "geoip" | "process_name" | "process_path"
	Values    []string `json:"values"`
	Slot      string   `json:"slot"` // "strict" | "quality" | "proxy" | "download" | "direct" | "block" | <customGroupId>
	Comment   string   `json:"comment,omitempty"`
}

type RuleSetPreset struct {
	ID                 string   `json:"id"`
	Name               string   `json:"name"`
	NameEN             string   `json:"nameEn,omitempty"`
	Description        string   `json:"description,omitempty"`
	DescriptionEN      string   `json:"descriptionEn,omitempty"`
	Enabled            bool     `json:"enabled"`
	Slot               string   `json:"slot"` // "strict" | "quality" | "proxy" | "download" | "direct" | "block" | <customGroupId>
	RuleSetTags        []string `json:"ruleSetTags"`
	ExcludeRuleSetTags []string `json:"excludeRuleSetTags,omitempty"`
	RuleSetURLs        []string `json:"ruleSetUrls,omitempty"`
	Domains            []string `json:"domains,omitempty"`
	ProcessNames       []string `json:"processNames,omitempty"`
}

type ScenarioPreset struct {
	ID                  string   `json:"id"` // "sc_remote_desktop" | "sc_wechat_meeting" | "sc_cn_mirrors" | "sc_claude" | "sc_ai_split" | "sc_dev_dl" | "sc_cn_base"
	Name                string   `json:"name"`
	NameEN              string   `json:"nameEn,omitempty"`
	Description         string   `json:"description,omitempty"`
	DescriptionEN       string   `json:"descriptionEn,omitempty"`
	Enabled             bool     `json:"enabled"`
	Slot                string   `json:"slot"` // "direct" | "strict" | "quality" | "download" | "proxy" | "block" | <customGroupId>
	Domains             []string `json:"domains,omitempty"`
	ProcessNames        []string `json:"processNames,omitempty"` // desktop-only; auto-stripped on singbox_mobile
	IPCIDRs             []string `json:"ipCidrs,omitempty"`
	RuleSetTags         []string `json:"ruleSetTags,omitempty"`
	ExcludeRuleSetTags  []string `json:"excludeRuleSetTags,omitempty"`
	SniffExcludeDomains []string `json:"sniffExcludeDomains,omitempty"`
}

type RoutingProfile struct {
	ID                 string            `json:"id"`
	Name               string            `json:"name"`
	NameEN             string            `json:"nameEn,omitempty"`
	IsBuiltin          bool              `json:"isBuiltin"`
	Description        string            `json:"description,omitempty"`
	DescriptionEN      string            `json:"descriptionEn,omitempty"`
	PolicyGroups       []PolicyGroupSpec `json:"policyGroups"`
	L0Baseline         RoutingBaseline   `json:"l0Baseline"`
	ScenarioPresets    []ScenarioPreset  `json:"scenarioPresets"`
	L1CustomRules      []RoutingRule     `json:"l1CustomRules"`
	L2RuleSets         []RuleSetPreset   `json:"l2RuleSets"`
	FinalSlot          string            `json:"finalSlot"` // "strict" | "quality" | "proxy" | "download" | "direct" | "block" | <customGroupId>
	CustomTemplatePath string            `json:"customTemplatePath,omitempty"`
	CreatedAt          string            `json:"createdAt,omitempty"`
	UpdatedAt          string            `json:"updatedAt,omitempty"`
}

type SubscriptionProfile struct {
	ID                     string                 `json:"id"`
	Name                   string                 `json:"name"`
	TargetFormat           string                 `json:"targetFormat"` // "singbox_mobile" | "singbox_desktop" | "clash_mihomo" | "uri_list"
	RoutingProfileID       string                 `json:"routingProfileId"`
	NodeFilter             SubscriptionNodeFilter `json:"nodeFilter"`
	StrictGuard            bool                   `json:"strictGuard"`
	PublishMode            string                 `json:"publishMode"` // "cloudflare_worker" | "sftp_static" | "local_export"
	PublishHostID          string                 `json:"publishHostId,omitempty"`
	PublicBaseURL          string                 `json:"publicBaseUrl,omitempty"`
	RemoteDir              string                 `json:"remoteDir,omitempty"`
	FileSlug               string                 `json:"fileSlug"`
	TokenSecretRef         string                 `json:"tokenSecretRef,omitempty"`
	LastPublishedAt        string                 `json:"lastPublishedAt,omitempty"`
	LastSHA256             string                 `json:"lastSha256,omitempty"`
	LastError              string                 `json:"lastError,omitempty"`
	RegionAutoGroups       bool                   `json:"regionAutoGroups,omitempty"`
	RemoteQuotaHeaderMode  string                 `json:"remoteQuotaHeaderMode,omitempty"` // "auto" | "tightest" | "off" | "<sourceId>"
	InjectRemoteQuotaNodes bool                   `json:"injectRemoteQuotaNodes,omitempty"`
	CloudflareConnectorID  string                 `json:"cloudflareConnectorId,omitempty"`
	CloudflareWorkerName   string                 `json:"cloudflareWorkerName,omitempty"`
	CloudflareCustomDomain string                 `json:"cloudflareCustomDomain,omitempty"`
	PublishVersion         int                    `json:"publishVersion,omitempty"`
	CreatedAt              string                 `json:"createdAt,omitempty"`
	UpdatedAt              string                 `json:"updatedAt,omitempty"`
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
	StrictLocked      bool                `json:"strictLocked,omitempty"`
	ValidatorMode     string              `json:"validatorMode"` // "sing-box" | "mihomo" | "builtin"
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
	SubscribeURL          string `json:"subscribeUrl"`
	SingboxImportURL      string `json:"singboxImportUrl"`
	ClashImportURL        string `json:"clashImportUrl,omitempty"`
	ShadowrocketImportURL string `json:"shadowrocketImportUrl,omitempty"`
	DeployMode            string `json:"deployMode,omitempty"`
	TargetFormat          string `json:"targetFormat,omitempty"`
	ProfileName           string `json:"profileName,omitempty"`
	FileName              string `json:"fileName"`
	SHA256                string `json:"sha256,omitempty"`
}

type SimulateRouteInput struct {
	RoutingProfileID string `json:"routingProfileId"`
	Target           string `json:"target"`
	QueryType        string `json:"queryType,omitempty"` // "A" | "AAAA" | "HTTPS" | "QUIC" (default "A")
}

type SimulateRouteResult struct {
	RoutingProfileID      string   `json:"routingProfileId"`
	Target                string   `json:"target"`
	TargetKind            string   `json:"targetKind"`   // "domain" | "ipv4" | "ipv6" | "process"
	QueryType             string   `json:"queryType"`    // "A" | "AAAA" | "HTTPS" | "QUIC"
	MatchedLayer          string   `json:"matchedLayer"` // "L0" | "L1" | "L2" | "FINAL"
	MatchedRule           string   `json:"matchedRule"`
	MatchedRuleID         string   `json:"matchedRuleId,omitempty"`
	MatchedPresetID       string   `json:"matchedPresetId,omitempty"`
	TargetSlot            string   `json:"targetSlot"` // "strict" | "quality" | "proxy" | "download" | "direct" | "block" | <customGroupId>
	TargetGroupName       string   `json:"targetGroupName,omitempty"`
	DNSRouteNote          string   `json:"dnsRouteNote"`
	HopChain              []string `json:"hopChain"`
	MobileStrippedProcess bool     `json:"mobileStrippedProcess,omitempty"`
	MobileFallbackNote    string   `json:"mobileFallbackNote,omitempty"`
	CandidateNodeCount    int      `json:"candidateNodeCount"`
	CandidateSample       []string `json:"candidateSample"`
}

type GroupConnectivityCheck struct {
	GroupID       string `json:"groupId"`
	GroupName     string `json:"groupName"`
	GroupNameEN   string `json:"groupNameEn,omitempty"`
	Role          string `json:"role"`
	SelectedNode  string `json:"selectedNode,omitempty"`
	Protocol      string `json:"protocol,omitempty"`
	ViaRelayGroup bool   `json:"viaRelayGroup,omitempty"`
	RelayNode     string `json:"relayNode,omitempty"`
	Reachable     bool   `json:"reachable"`
	LatencyMs     int64  `json:"latencyMs"`
	Endpoint      string `json:"endpoint,omitempty"`
	Message       string `json:"message,omitempty"`
}

type ProfileConnectivityResult struct {
	ProfileID       string                   `json:"profileId"`
	ProfileName     string                   `json:"profileName"`
	TargetFormat    string                   `json:"targetFormat"`
	OK              bool                     `json:"ok"`
	CompileOK       bool                     `json:"compileOk"`
	ValidatorMode   string                   `json:"validatorMode"`
	NodeCount       int                      `json:"nodeCount"`
	ReachableGroups int                      `json:"reachableGroups"`
	TotalGroups     int                      `json:"totalGroups"`
	DurationMs      int64                    `json:"durationMs"`
	Summary         string                   `json:"summary"`
	Groups          []GroupConnectivityCheck `json:"groups"`
	Warnings        []string                 `json:"warnings,omitempty"`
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
	Protocol         string // "vless" | "anytls" | "hysteria2"
	Server           string
	Port             int
	UUID             string
	Password         string
	Flow             string
	RealityServer    string
	RealityPublicKey string
	RealityShortID   string
	CertPEM          string
	CertSHA256       string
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
	reFileSlug     = lazyre.Regexp{Pattern: `^[a-zA-Z0-9][a-zA-Z0-9._-]{0,63}$`}
	rePublishToken = lazyre.Regexp{Pattern: `^[a-zA-Z0-9_-]{16,128}$`}
)

// DefaultOfficialPolicyGroups returns the default policy groups for rp_official_tiered.
func DefaultOfficialPolicyGroups() []PolicyGroupSpec {
	return []PolicyGroupSpec{
		{
			ID:            "proxy",
			Name:          "日常",
			NameEN:        "Daily",
			Description:   "普通海外网站默认兜底出口",
			DescriptionEN: "Default outbound for general global sites",
			Role:          "proxy",
		},
		{
			ID:                  "strict",
			Name:                "Claude",
			NameEN:              "Claude",
			Description:         "严选独立出口防风控，禁止外部机场订阅混入",
			DescriptionEN:       "Dedicated anti-risk exit; external subscriptions blocked",
			Role:                "strict",
			StrictNoExternalSub: true,
		},
		{
			ID:            "quality",
			Name:          "AI",
			NameEN:        "AI",
			Description:   "ChatGPT / Gemini / Cursor 等主流 AI 平台",
			DescriptionEN: "ChatGPT / Gemini / Cursor & mainstream AI services",
			Role:          "quality",
		},
		{
			ID:            "download",
			Name:          "下载",
			NameEN:        "Download",
			Description:   "GitHub / Docker / 模型权重与大体积下载",
			DescriptionEN: "GitHub / Docker / model weights & bulk downloads",
			Role:          "download",
		},
		{
			ID:            "relay",
			Name:          "中转",
			NameEN:        "Relay",
			Description:   "为静态住宅与链式节点提供共用加密前置跳板",
			DescriptionEN: "Shared encrypted transit hop for static residential & chained nodes",
			Role:          "relay",
		},
	}
}

// DefaultOfficialScenarioPresets returns the 7 built-in toggleable scenario optimization presets.
func DefaultOfficialScenarioPresets() []ScenarioPreset {
	return []ScenarioPreset{
		{
			ID:                  "sc_remote_desktop",
			Name:                "远程桌面强制直连 (ToDesk / 向日葵 / RustDesk)",
			NameEN:              "Remote Desktop Direct (ToDesk / Sunlogin / RustDesk)",
			Description:         "远控域名与桌面主进程强制走本机网卡直连，避免代理中转掉帧（移动端自动剥离进程规则）",
			DescriptionEN:       "Force remote desktop domains and desktop processes direct to avoid relay lag (process rules auto-stripped on mobile)",
			Enabled:             true,
			Slot:                "direct",
			Domains:             []string{"todesk.com", "oray.com", "oray.net", "sunlogin.oray.com", "rustdesk.com"},
			ProcessNames:        []string{"ToDesk.exe", "ToDesk_Service.exe", "SunloginClient.exe", "rustdesk.exe"},
			SniffExcludeDomains: []string{"todesk.com", "oray.com", "oray.net", "rustdesk.com"},
		},
		{
			ID:                  "sc_wechat_meeting",
			Name:                "国内即时通讯与会议直连 (微信 / 腾讯会议 / 飞书)",
			NameEN:              "Domestic IM & Conferencing Direct (WeChat / Tencent Meeting / Feishu)",
			Description:         "即时通讯、音视频会议与 Apple 推送走直连并开启协议嗅探豁免，防止长连接断流",
			DescriptionEN:       "Direct routing and sniff bypass for WeChat, Tencent Meeting, Feishu, and Apple Push",
			Enabled:             true,
			Slot:                "direct",
			Domains:             []string{"weixin.qq.com", "wechat.com", "qpic.cn", "wemeet.qq.com", "meeting.tencent.com", "feishu.cn", "larksuite.com", "push.apple.com"},
			ProcessNames:        []string{"Weixin.exe", "WeChat.exe", "wemeetapp.exe", "Feishu.exe"},
			SniffExcludeDomains: []string{"weixin.qq.com", "wechat.com", "wemeet.qq.com", "feishu.cn", "push.apple.com", "telegram.org", "t.me"},
		},
		{
			ID:            "sc_cn_mirrors",
			Name:          "国内开发镜像源直连 (npmmirror / 清华 TUNA / 中科大)",
			NameEN:        "Domestic Dev Mirrors Direct (npmmirror / TUNA / USTC)",
			Description:   "国内软件包与容器镜像源走本机直连跑满本地带宽，不消耗海外代理流量",
			DescriptionEN: "Route Mainland China package mirrors direct at full local ISP speed",
			Enabled:       true,
			Slot:          "direct",
			Domains:       []string{"registry.npmmirror.com", "npmmirror.com", "mirrors.tuna.tsinghua.edu.cn", "mirrors.ustc.edu.cn", "mirrors.aliyun.com", "rsproxy.cn", "pub.flutter-io.cn", "storage.flutter-io.cn", "goproxy.cn"},
		},
		{
			ID:                  "sc_claude",
			Name:                "Claude 独立防风控通道",
			NameEN:              "Claude Dedicated Anti-Risk Channel",
			Description:         "Anthropic / Claude 网页、API 与桌面客户端固定走严选槽位并豁免嗅探",
			DescriptionEN:       "Pin Anthropic / Claude web, API, and desktop app to Strict group with sniff bypass",
			Enabled:             true,
			Slot:                "strict",
			Domains:             []string{"claude.ai", "anthropic.com", "claude.com", "claudeusercontent.com"},
			ProcessNames:        []string{"claude.exe", "Claude.exe"},
			RuleSetTags:         []string{"geosite-anthropic"},
			SniffExcludeDomains: []string{"claude.ai", "anthropic.com", "claudeusercontent.com"},
		},
		{
			ID:                 "sc_ai_split",
			Name:               "主流 AI 自动剥离模型大文件下载",
			NameEN:             "Mainstream AI with Model Weight Split",
			Description:        "OpenAI / Gemini / Cursor / Grok / HuggingFace 网页走 AI 组，自动排除 *.hf.co 模型权重交由下载组",
			DescriptionEN:      "Route OpenAI, Gemini, Cursor, Grok, and HuggingFace web via AI group while offloading *.hf.co weights to Download",
			Enabled:            true,
			Slot:               "quality",
			Domains:            []string{"openai.com", "chatgpt.com", "oaistatic.com", "oaiusercontent.com", "gemini.google.com", "aistudio.google.com", "generativelanguage.googleapis.com", "cursor.sh", "cursor.com", "cursorapi.com", "perplexity.ai", "x.ai", "grok.com", "huggingface.co"},
			RuleSetTags:        []string{"geosite-openai", "geosite-google-gemini"},
			ExcludeRuleSetTags: []string{"scene-download"},
		},
		{
			ID:            "sc_dev_dl",
			Name:          "代码仓库与大体积下载 (GitHub / Docker / HF 权重 / Steam)",
			NameEN:        "Code Registries & Bulk Downloads (GitHub / Docker / HF Weights / Steam)",
			Description:   "GitHub Release/Objects、Docker/GHCR、PyPI/npm/Crates、*.hf.co 权重与 Steam 下载走下载组",
			DescriptionEN: "Offload GitHub releases, Docker/GHCR, PyPI, npm, Crates, *.hf.co model weights, and Steam CDN to Download group",
			Enabled:       true,
			Slot:          "download",
			Domains:       []string{"hf.co", "cdn-lfs.huggingface.co", "objects.githubusercontent.com", "release-assets.githubusercontent.com", "ghcr.io", "registry-1.docker.io", "production.cloudflare.docker.com", "files.pythonhosted.org", "pypi.org", "registry.npmjs.org", "static.crates.io", "crates.io", "steamcontent.com", "steampipe.akamaized.net"},
			RuleSetTags:   []string{"geosite-github", "geosite-docker", "geosite-python", "geosite-npm"},
		},
		{
			ID:            "sc_cn_base",
			Name:          "中国大陆域名与 IP 库兜底直连",
			NameEN:        "Mainland China Geosite & GeoIP Direct",
			Description:   "geosite-cn 与 geoip-cn 全量大陆站点与 IP 段走本机直连",
			DescriptionEN: "Route Mainland China domains (geosite-cn) and IPs (geoip-cn) direct",
			Enabled:       true,
			Slot:          "direct",
			RuleSetTags:   []string{"geosite-cn", "geoip-cn"},
		},
	}
}

// NormalizeDetourNodeID normalizes detour target input, mapping "relay_group" / "中转" to "__relay_group__"
// and "none" / "__none__" / "direct" / "直连" to "".
func NormalizeDetourNodeID(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	low := strings.ToLower(s)
	switch low {
	case "none", "__none__", "direct", "直连":
		return ""
	case DetourRelayGroupSentinel, "relay_group", "relay", "__relay__", "中转":
		return DetourRelayGroupSentinel
	default:
		return s
	}
}

// IsPlaintextResidentialProtocol reports whether proto is an unencrypted residential proxy protocol (http / socks)
// that MUST dial through an encrypted detour relay rather than directly over the local ISP.
func IsPlaintextResidentialProtocol(proto string) bool {
	p := strings.ToLower(strings.TrimSpace(proto))
	return p == "http" || p == "https" || p == "socks" || p == "socks5" || p == "socks5h"
}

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

func ValidatePolicyGroupRole(role string) (string, error) {
	r := strings.ToLower(strings.TrimSpace(role))
	if r == "" {
		return "custom", nil
	}
	switch r {
	case "strict", "quality", "proxy", "download", "custom", "relay":
		return r, nil
	default:
		return "", fmt.Errorf("%w: unsupported policy group role %q", ErrInvalidInput, role)
	}
}

func ValidateRoutingSlot(slot string) (string, error) {
	return ValidateRoutingSlotWithGroups(slot, nil)
}

func ValidateRoutingSlotWithGroups(slot string, groups []PolicyGroupSpec) (string, error) {
	raw := strings.TrimSpace(slot)
	if raw == "" || strings.ContainsAny(raw, ",\r\n\x00") {
		return "", fmt.Errorf("%w: unsupported routing slot %q", ErrInvalidInput, slot)
	}
	s := strings.ToLower(raw)
	switch s {
	case "strict", "quality", "proxy", "download", "direct", "block":
		return s, nil
	}
	for _, g := range groups {
		if strings.EqualFold(g.Role, "relay") {
			continue
		}
		if (g.ID != "" && strings.EqualFold(raw, strings.TrimSpace(g.ID))) ||
			(g.Name != "" && strings.EqualFold(raw, strings.TrimSpace(g.Name))) ||
			(g.NameEN != "" && strings.EqualFold(raw, strings.TrimSpace(g.NameEN))) {
			switch strings.ToLower(strings.TrimSpace(g.Role)) {
			case "strict", "quality", "proxy", "download":
				if g.ID == "" || strings.EqualFold(g.ID, g.Role) {
					return strings.ToLower(strings.TrimSpace(g.Role)), nil
				}
			}
			return firstNonEmptyStr(strings.TrimSpace(g.ID), strings.TrimSpace(g.Name)), nil
		}
	}
	return "", fmt.Errorf("%w: unsupported routing slot %q", ErrInvalidInput, slot)
}

func firstNonEmptyStr(vals ...string) string {
	for _, v := range vals {
		if v != "" {
			return v
		}
	}
	return ""
}

func ValidateProtocol(proto string) (string, error) {
	p := strings.ToLower(strings.TrimSpace(proto))
	switch p {
	case "vless", "anytls", "hysteria2", "trojan", "shadowsocks", "vmess", "tuic", "http", "socks":
		return p, nil
	case "hy2":
		return "hysteria2", nil
	case "ss":
		return "shadowsocks", nil
	case "socks5", "socks5h":
		return "socks", nil
	case "https":
		return "http", nil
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
	case "domain", "domain_suffix", "domain_keyword", "ip_cidr", "geosite", "geoip", "process_name", "process_path":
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
