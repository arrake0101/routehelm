package workflow

import (
	"bufio"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"routehelm/internal/probe"
)

const CustomNodeType = "custom.node"

var reCustomNodeID = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._-]{1,79}$`)

// StepLogStreamChunk is emitted on "workflow:step_log" in real time while remote/local scripts run.
type StepLogStreamChunk struct {
	RunID  string `json:"runId"`
	NodeID string `json:"nodeId"`
	StepID string `json:"stepId,omitempty"`
	Stream string `json:"stream"` // "stdout" | "stderr" | "system"
	Chunk  string `json:"chunk"`
	TS     string `json:"ts"`
}

type CustomNodeInputField struct {
	Key          string                `json:"key"`
	Label        string                `json:"label"`
	LabelEN      string                `json:"labelEn,omitempty"`
	Type         string                `json:"type"` // "text" | "textarea" | "secret" | "host" | "hosts" | "select" | "number" | "boolean"
	Required     bool                  `json:"required,omitempty"`
	DefaultValue any                   `json:"defaultValue,omitempty"`
	Options      []WorkflowInputOption `json:"options,omitempty"`
	Placeholder  string                `json:"placeholder,omitempty"`
	Description  string                `json:"description,omitempty"`
	EnvName      string                `json:"envName,omitempty"`
	CLIFlag      string                `json:"cliFlag,omitempty"`
}

type ScriptSource struct {
	Kind              string   `json:"kind"` // "local_bundle" | "local_file" | "remote_url" | "inline"
	LocalDir          string   `json:"localDir,omitempty"`
	EntryCommand      string   `json:"entryCommand,omitempty"`
	IgnorePatterns    []string `json:"ignorePatterns,omitempty"`
	KeepRemoteTempDir bool     `json:"keepRemoteTempDir,omitempty"`
	ConvertCRLFToLF   *bool    `json:"convertCrlfToLf,omitempty"`
	LocalPath         string   `json:"localPath,omitempty"`
	TrustedSHA256     string   `json:"trustedSha256,omitempty"`
	URL               string   `json:"url,omitempty"`
	RemoteKind        string   `json:"remoteKind,omitempty"` // "script" | "git_repo"
	GitRef            string   `json:"gitRef,omitempty"`
	ExpectedSHA256    string   `json:"expectedSha256,omitempty"`
	InlineScript      string   `json:"inlineScript,omitempty"`
	Interpreter       string   `json:"interpreter,omitempty"` // "auto" | "sh" | "bash" | "python3" | "pwsh" | "node"
}

func (s *ScriptSource) ShouldConvertCRLFToLF() bool {
	if s == nil || s.ConvertCRLFToLF == nil {
		return true
	}
	return *s.ConvertCRLFToLF
}

type CustomNodeRunner struct {
	Kind              string            `json:"kind"` // "script_remote" | "script_local" | "connector_http" | "sftp_render" | "subflow"
	Source            *ScriptSource     `json:"source,omitempty"`
	Args              []string          `json:"args,omitempty"`
	EnvMap            map[string]string `json:"envMap,omitempty"`
	TimeoutSec        int               `json:"timeoutSec,omitempty"`
	SubflowWorkflowID string            `json:"subflowWorkflowId,omitempty"`
	SubflowInputMap   map[string]string `json:"subflowInputMap,omitempty"`
	ConnectorID       string            `json:"connectorId,omitempty"`
	HTTPMethod        string            `json:"httpMethod,omitempty"`
	HTTPPath          string            `json:"httpPath,omitempty"`
	RemotePath        string            `json:"remotePath,omitempty"`
	Template          string            `json:"template,omitempty"`
}

type CustomNodeOutputSpec struct {
	Key           string   `json:"key"`
	Label         string   `json:"label"`
	LabelEN       string   `json:"labelEn,omitempty"`
	Type          string   `json:"type"`      // "string" | "number" | "boolean" | "json" | "metrics_table"
	Extractor     string   `json:"extractor"` // "stdout_json" | "stdout_regex" | "file_read" | "stdout" | "exit_code"
	Path          string   `json:"path,omitempty"`
	Pattern       string   `json:"pattern,omitempty"`
	FilePath      string   `json:"filePath,omitempty"`
	SensitiveKeys []string `json:"sensitiveKeys,omitempty"`
}

type CustomNodeDef struct {
	ID                      string                 `json:"id"`
	Version                 int                    `json:"version"`
	Name                    string                 `json:"name"`
	NameEN                  string                 `json:"nameEn,omitempty"`
	Description             string                 `json:"description"`
	DescriptionEN           string                 `json:"descriptionEn,omitempty"`
	Category                string                 `json:"category"`       // "trigger" | "remote" | "local" | "logic" | "ai" | "output" | "custom"
	Origin                  string                 `json:"origin"`         // "official" | "user" | "agent"
	RiskLevel               string                 `json:"riskLevel"`      // "read_only" | "write_confirm" | "local_confirm"
	DefaultTarget           string                 `json:"defaultTarget"`  // "host" | "local" | "connector" | "ai" | "memory"
	DefaultConcurrencyKey   string                 `json:"defaultConcurrencyKey,omitempty"`
	DefaultConcurrencyLimit int                    `json:"defaultConcurrencyLimit,omitempty"`
	Inputs                  []CustomNodeInputField `json:"inputs"`
	Runner                  CustomNodeRunner       `json:"runner"`
	Outputs                 []CustomNodeOutputSpec `json:"outputs"`
	CreatedAt               string                 `json:"createdAt,omitempty"`
	UpdatedAt               string                 `json:"updatedAt,omitempty"`
}

type LocalScriptMeta struct {
	Path                 string   `json:"path"`
	IsDir                bool     `json:"isDir"`
	Exists               bool     `json:"exists"`
	SizeBytes            int64    `json:"sizeBytes"`
	SHA256               string   `json:"sha256"`
	FileCount            int      `json:"fileCount"`
	PreviewLines         []string `json:"previewLines"`
	DetectedInterpreter  string   `json:"detectedInterpreter"`
	Error                string   `json:"error,omitempty"`
	TextPreview          string   `json:"-"` // Up to 16 KiB UTF-8 text preview captured during single-pass SHA-256 read
	TextPreviewTruncated bool     `json:"-"`
	TextPreviewBinary    bool     `json:"-"`
}

func boolPtr(v bool) *bool { return &v }

var officialCustomNodeOrder = []string{
	"official.host.facts",
	"official.ip.quality",
	"official.probe.cfsm",
	"official.protocol.singbox",
	"official.speedtest.nic",
	"official.sub.sync_and_publish",
}

var (
	officialCustomNodesOnce sync.Once
	officialCustomNodesList []CustomNodeDef
	officialCustomNodesByID map[string]CustomNodeDef
)

func initOfficialCustomNodes() {
	officialCustomNodesOnce.Do(func() {
		officialCustomNodesList = []CustomNodeDef{
			officialNodeHostFacts(),
			officialNodeIPQuality(),
			officialNodeProbeCFSM(),
			officialNodeProtocolSingbox(),
			officialNodeSpeedtestNIC(),
			officialNodeSubSyncAndPublish(),
		}
		officialCustomNodesByID = make(map[string]CustomNodeDef, len(officialCustomNodesList))
		for _, d := range officialCustomNodesList {
			officialCustomNodesByID[d.ID] = d
		}
	})
}

// OfficialCustomNodes returns fresh cloned copies of the 6 transparent, editable, source-swappable
// official preset nodes, backed by a sync.Once cache so script generators never rebuild on every lookup.
func OfficialCustomNodes() []CustomNodeDef {
	initOfficialCustomNodes()
	out := make([]CustomNodeDef, len(officialCustomNodesList))
	for i, d := range officialCustomNodesList {
		out[i] = cloneCustomNodeDef(d)
	}
	return out
}

func officialCustomNodeByID(id string) (CustomNodeDef, bool) {
	initOfficialCustomNodes()
	if d, ok := officialCustomNodesByID[id]; ok {
		return cloneCustomNodeDef(d), true
	}
	return CustomNodeDef{}, false
}

// OfficialCustomNodeDefault returns a fresh pristine copy of a built-in official preset node,
// unaffected by any user overrides in ~/.routehelm/nodes/*.json (for Wave 23 "Reset to Default").
func OfficialCustomNodeDefault(id string) (CustomNodeDef, bool) {
	return officialCustomNodeByID(strings.TrimSpace(id))
}

// ResolveNodeCustomDef resolves the effective CustomNodeDef for a workflow node:
// Priority 1: Wave 23 Copy-on-Insert self-contained node.InlineDef (validated in place).
// Priority 2: Legacy node.CustomNodeID / config.customNodeId lookup in registry (or official built-ins).
func ResolveNodeCustomDef(n Node, reg *CustomNodeRegistry) (CustomNodeDef, bool, error) {
	if n.InlineDef != nil {
		cand := cloneCustomNodeDef(*n.InlineDef)
		if strings.TrimSpace(cand.Name) == "" {
			if lbl := strings.TrimSpace(n.Label); lbl != "" {
				cand.Name = lbl
			} else if cid := strings.TrimSpace(n.CustomNodeID); cid != "" {
				cand.Name = cid
			} else if nid := strings.TrimSpace(n.ID); nid != "" {
				cand.Name = nid
			} else {
				cand.Name = "Inline Step"
			}
		}
		if strings.TrimSpace(cand.ID) == "" {
			if cid := strings.TrimSpace(n.CustomNodeID); cid != "" {
				cand.ID = cid
			} else {
				cand.ID = slugifyCustomNodeID(cand.Name)
			}
		}
		validated, err := ValidateCustomNodeDef(cand)
		if err != nil {
			return CustomNodeDef{}, false, err
		}
		return validated, true, nil
	}
	if n.Type != CustomNodeType {
		return CustomNodeDef{}, false, nil
	}
	cid := strings.TrimSpace(n.CustomNodeID)
	if cid == "" && n.Config != nil {
		if rawCID, ok := n.Config["customNodeId"].(string); ok {
			cid = strings.TrimSpace(rawCID)
		}
	}
	if cid == "" {
		return CustomNodeDef{}, false, fmt.Errorf("%w: custom.node requires inlineDef or customNodeId", ErrCustomNodeInvalid)
	}
	if reg != nil {
		cdef, err := reg.Get(cid)
		if err != nil {
			return CustomNodeDef{}, false, err
		}
		return cdef, true, nil
	}
	if cdef, ok := officialCustomNodeByID(cid); ok {
		return cdef, true, nil
	}
	return CustomNodeDef{}, false, fmt.Errorf("%w: %s", ErrCustomNodeNotFound, cid)
}

func isOfficialCustomNodeID(id string) bool {
	_, ok := officialCustomNodeByID(id)
	return ok
}

func officialNodeHostFacts() CustomNodeDef {
	return CustomNodeDef{
		ID:            "official.host.facts",
		Version:       1,
		Name:          "① 主机基本信息采集",
		NameEN:        "1 · Host System Profile",
		Description:   "纯只读零写入采集系统版本、虚拟化/容器、服务管理器、CPU、公网出口与 DNS 健检",
		DescriptionEN: "Zero-write read-only collection of OS, virtualization/Podman, service manager, CPU, public egress, and DNS health",
		Category:      "remote",
		Origin:        "official",
		RiskLevel:     "read_only",
		DefaultTarget: "host",
		Inputs: []CustomNodeInputField{
			{
				Key:         "targetHostId",
				Label:       "目标主机",
				LabelEN:     "Target Host",
				Type:        "host",
				Required:    true,
				Placeholder: "选择目标主机",
			},
		},
		Runner: CustomNodeRunner{
			Kind:       "script_remote",
			TimeoutSec: 45,
			Source: &ScriptSource{
				Kind:         "inline",
				Interpreter:  "sh",
				InlineScript: probe.HostFactsProbeScript(),
			},
		},
		Outputs: []CustomNodeOutputSpec{
			{Key: "os", Label: "操作系统", LabelEN: "Operating System", Type: "string", Extractor: "stdout_json", Path: "os"},
			{Key: "virtualization", Label: "虚拟化 / 容器", LabelEN: "Virtualization", Type: "string", Extractor: "stdout_json", Path: "virtualization"},
			{Key: "serviceManager", Label: "服务管理器", LabelEN: "Service Manager", Type: "string", Extractor: "stdout_json", Path: "serviceManager"},
			{Key: "publicIPv4", Label: "公网 IPv4", LabelEN: "Public IPv4", Type: "string", Extractor: "stdout_json", Path: "publicIPv4"},
			{Key: "publicIPv6", Label: "公网 IPv6", LabelEN: "Public IPv6", Type: "string", Extractor: "stdout_json", Path: "publicIPv6"},
			{Key: "isNatEgress", Label: "是否 NAT 出口", LabelEN: "NAT Egress", Type: "boolean", Extractor: "stdout_json", Path: "isNatEgress"},
			{Key: "dnsWarning", Label: "DNS 异常预警", LabelEN: "DNS Warning", Type: "boolean", Extractor: "stdout_json", Path: "dnsWarning"},
			{Key: "cpuModel", Label: "CPU 型号", LabelEN: "CPU Model", Type: "string", Extractor: "stdout_json", Path: "cpuModel"},
		},
	}
}

func officialNodeIPQuality() CustomNodeDef {
	return CustomNodeDef{
		ID:            "official.ip.quality",
		Version:       1,
		Name:          "② 验 IP · 多源风控与解锁",
		NameEN:        "2 · Privacy-Mode IP Quality & Unlock",
		Description:   "隐私模式运行 xykt/IPQuality（默认 Check.Place，可随时切换本地脚本），读取 /tmp/ipq.json 并降级不阻断",
		DescriptionEN: "Privacy-mode xykt/IPQuality multi-source risk & streaming unlock check (swappable to local script), reads /tmp/ipq.json with graceful degradation",
		Category:      "remote",
		Origin:        "official",
		RiskLevel:     "read_only",
		DefaultTarget: "host",
		Inputs: []CustomNodeInputField{
			{
				Key:      "targetHostId",
				Label:    "目标主机",
				LabelEN:  "Target Host",
				Type:     "host",
				Required: true,
			},
			{
				Key:          "ipVersion",
				Label:        "IP 栈检验范围",
				LabelEN:      "IP Stack Scope",
				Type:         "select",
				Required:     false,
				DefaultValue: "dual",
				EnvName:      "IP_VERSION",
				Options: []WorkflowInputOption{
					{Value: "dual", Label: "双栈 (IPv4+IPv6)"},
					{Value: "4", Label: "仅 IPv4"},
					{Value: "6", Label: "仅 IPv6"},
				},
			},
		},
		Runner: CustomNodeRunner{
			Kind:       "script_remote",
			TimeoutSec: 60,
			Source: &ScriptSource{
				Kind:         "inline",
				Interpreter:  "sh",
				InlineScript: probe.BuildIPQualityCommand(probe.IPQualityOptions{}),
			},
		},
		Outputs: []CustomNodeOutputSpec{
			{Key: "ipType", Label: "IP 属性类型", LabelEN: "IP Type", Type: "string", Extractor: "stdout_json", Path: "ipType"},
			{Key: "riskScore", Label: "综合风控分", LabelEN: "Risk Score", Type: "number", Extractor: "stdout_json", Path: "riskScore"},
			{Key: "degraded", Label: "是否降级", LabelEN: "Degraded", Type: "boolean", Extractor: "stdout_json", Path: "degraded"},
			{Key: "reportJson", Label: "完整检验报告", LabelEN: "Full IPQuality Report", Type: "json", Extractor: "file_read", FilePath: "/tmp/ipq.json"},
		},
	}
}

func officialNodeProbeCFSM() CustomNodeDef {
	_, previewScript, _ := probe.BuildCFSMInstallScript(probe.CFSMInstallConfig{
		WorkerURL: "https://probe-hub.example/api/report",
		HostLabel: "target-host",
		NiceLevel: probe.DefaultCFSMNiceLevel,
	}, "[VAULT_SECRET]")
	return CustomNodeDef{
		ID:            "official.probe.cfsm",
		Version:       1,
		Name:          "⑤ 安装轻量探针 (cfsm-agent)",
		NameEN:        "5 · Install Lightweight Probe (cfsm-agent)",
		Description:   "部署单向轻量 Go 探针（nice 19），通过密钥库注入凭据并验证真实首条心跳；可一键指向本地 go-install.sh 或自定义脚本",
		DescriptionEN: "Deploy unidirectional lightweight Go probe (nice 19) with Vault env injection and live heartbeat verification; swappable to local go-install.sh or custom source",
		Category:      "remote",
		Origin:        "official",
		RiskLevel:     "write_confirm",
		DefaultTarget: "host",
		Inputs: []CustomNodeInputField{
			{
				Key:      "targetHostId",
				Label:    "目标主机",
				LabelEN:  "Target Host",
				Type:     "host",
				Required: true,
			},
			{
				Key:          "cfsmWorkerUrl",
				Label:        "探针汇总接口地址",
				LabelEN:      "Probe Worker URL",
				Type:         "text",
				Required:     false,
				DefaultValue: "",
				Placeholder:  "可选探针中枢上报地址（留空自动使用已配置的探针中枢）",
				EnvName:      "CFSM_WORKER_URL",
			},
			{
				Key:          "cfsmSecretRef",
				Label:        "探针接入密钥引用",
				LabelEN:      "Probe Secret Ref",
				Type:         "secret",
				Required:     false,
				DefaultValue: "",
				Placeholder:  "可选 vault://probe/... 密钥句柄",
				EnvName:      "CFSM_SECRET",
			},
			{
				Key:          "skipProbeIfUnready",
				Label:        "探针中枢未就绪时跳过并打标待装探针",
				LabelEN:      "Skip and Tag Needs Probe if Hub Unready",
				Type:         "boolean",
				Required:     false,
				DefaultValue: false,
			},
		},
		Runner: CustomNodeRunner{
			Kind:       "script_remote",
			TimeoutSec: 90,
			Source: &ScriptSource{
				Kind:         "inline",
				Interpreter:  "sh",
				InlineScript: previewScript,
			},
		},
		Outputs: []CustomNodeOutputSpec{
			{Key: "installed", Label: "探针已安装", LabelEN: "Probe Installed", Type: "boolean", Extractor: "stdout_json", Path: "installed"},
			{Key: "skipped", Label: "是否跳过", LabelEN: "Skipped", Type: "boolean", Extractor: "stdout_json", Path: "skipped"},
			{Key: "probeStatus", Label: "探针状态", LabelEN: "Probe Status", Type: "string", Extractor: "stdout_json", Path: "probeStatus"},
			{Key: "heartbeatVerified", Label: "心跳已验证", LabelEN: "Heartbeat Verified", Type: "boolean", Extractor: "stdout_json", Path: "heartbeatVerified"},
			{Key: "agent", Label: "探针名称", LabelEN: "Probe Agent", Type: "string", Extractor: "stdout_json", Path: "agent"},
		},
	}
}

func officialNodeProtocolSingbox() CustomNodeDef {
	singboxScript, _ := probe.BuildSingBoxInstallScript(probe.SingBoxDeployOptions{
		Version:       probe.DefaultSingBoxVersion,
		AnyTLSPort:    probe.DefaultAnyTLSInternalPort,
		VLESSPort:     probe.DefaultVLESSInternalPort,
		RealityServer: probe.DefaultRealityServer,
	})
	return CustomNodeDef{
		ID:                      "official.protocol.singbox",
		Version:                 1,
		Name:                    "③ 部署纯 sing-box 双协议栈",
		NameEN:                  "3 · Deploy Pure sing-box Dual Stack",
		Description:             "按主机并发锁部署纯 sing-box 1.12+（VLESS Vision 主力 + AnyTLS 备用，移动端 MTU 1400，零 s-ui），支持一键指向本地 singbox-manual 目录包",
		DescriptionEN:           "Per-host locked pure sing-box 1.12+ deployment (VLESS Vision primary + AnyTLS fallback, mobile MTU 1400, zero s-ui), swappable to local singbox-manual directory bundle",
		Category:                "remote",
		Origin:                  "official",
		RiskLevel:               "write_confirm",
		DefaultTarget:           "host",
		DefaultConcurrencyKey:   "host:{{inputs.targetHostId}}",
		DefaultConcurrencyLimit: 1,
		Inputs: []CustomNodeInputField{
			{
				Key:      "targetHostId",
				Label:    "目标主机",
				LabelEN:  "Target Host",
				Type:     "host",
				Required: true,
			},
			{
				Key:          "anytlsPort",
				Label:        "AnyTLS 监听端口",
				LabelEN:      "AnyTLS Port",
				Type:         "number",
				Required:     true,
				DefaultValue: 10443,
				EnvName:      "ANYTLS_PORT",
			},
			{
				Key:          "vlessPort",
				Label:        "VLESS 监听端口",
				LabelEN:      "VLESS Port",
				Type:         "number",
				Required:     true,
				DefaultValue: 11443,
				EnvName:      "VLESS_PORT",
			},
			{
				Key:          "realityServer",
				Label:        "伪装握手目标域名",
				LabelEN:      "Reality SNI Domain",
				Type:         "text",
				Required:     true,
				DefaultValue: "www.apple.com",
				Placeholder:  "www.apple.com",
				EnvName:      "REALITY_SERVER",
			},
		},
		Runner: CustomNodeRunner{
			Kind:       "script_remote",
			TimeoutSec: 120,
			Source: &ScriptSource{
				Kind:         "inline",
				Interpreter:  "sh",
				InlineScript: singboxScript,
			},
		},
		Outputs: []CustomNodeOutputSpec{
			{Key: "version", Label: "核心版本", LabelEN: "Core Version", Type: "string", Extractor: "stdout_json", Path: "version"},
			{Key: "recommendedPrimary", Label: "推荐主力协议", LabelEN: "Recommended Primary", Type: "string", Extractor: "stdout_json", Path: "recommendedPrimary"},
			{Key: "vlessPort", Label: "VLESS 端口", LabelEN: "VLESS Port", Type: "number", Extractor: "stdout_json", Path: "vlessPort"},
			{Key: "anytlsPort", Label: "AnyTLS 端口", LabelEN: "AnyTLS Port", Type: "number", Extractor: "stdout_json", Path: "anytlsPort"},
			{Key: "realityServer", Label: "伪装域名", LabelEN: "Reality SNI", Type: "string", Extractor: "stdout_json", Path: "realityServer"},
			{Key: "mobileMtu", Label: "移动端 MTU", LabelEN: "Mobile MTU", Type: "number", Extractor: "stdout_json", Path: "mobileMtu"},
			{Key: "configVerified", Label: "配置校验通过", LabelEN: "Config Verified", Type: "boolean", Extractor: "stdout_json", Path: "configVerified", SensitiveKeys: []string{"private_key", "privateKey", "password", "secret"}},
		},
	}
}

func officialNodeSpeedtestNIC() CustomNodeDef {
	return CustomNodeDef{
		ID:                      "official.speedtest.nic",
		Version:                 1,
		Name:                    "④ 本机网卡隔离轻量快测",
		NameEN:                  "4 · Local NIC Isolated Quick Speedtest",
		Description:             "独占本机网卡锁执行 VLESS Vision / AnyTLS 隔离轻量快测，输出结构化延迟与吞吐对比表",
		DescriptionEN:           "Acquires exclusive local-nic lock to run isolated VLESS Vision / AnyTLS quick speedtest and outputs a structured metrics comparison table",
		Category:                "local",
		Origin:                  "official",
		RiskLevel:               "local_confirm",
		DefaultTarget:           "local",
		DefaultConcurrencyKey:   "local-nic",
		DefaultConcurrencyLimit: 1,
		Inputs: []CustomNodeInputField{
			{
				Key:      "targetHostId",
				Label:    "目标主机",
				LabelEN:  "Target Host",
				Type:     "host",
				Required: false,
			},
			{
				Key:          "vlessPort",
				Label:        "VLESS 监听端口",
				LabelEN:      "VLESS Port",
				Type:         "number",
				Required:     false,
				DefaultValue: 11443,
				EnvName:      "VLESS_PORT",
			},
			{
				Key:          "anytlsPort",
				Label:        "AnyTLS 监听端口",
				LabelEN:      "AnyTLS Port",
				Type:         "number",
				Required:     false,
				DefaultValue: 10443,
				EnvName:      "ANYTLS_PORT",
			},
			{
				Key:          "preferredNic",
				Label:        "本机测速网卡",
				LabelEN:      "Preferred Local NIC",
				Type:         "text",
				Required:     false,
				DefaultValue: "",
				Placeholder:  "留空自动选择 WLAN / 以太网",
				EnvName:      "PREFERRED_NIC",
			},
		},
		Runner: CustomNodeRunner{
			Kind:       "script_local",
			TimeoutSec: 45,
			Source: &ScriptSource{
				Kind:         "inline",
				Interpreter:  "auto",
				InlineScript: officialNativeSpeedtestScript,
			},
		},
		Outputs: []CustomNodeOutputSpec{
			{Key: "exitCode", Label: "退出码", LabelEN: "Exit Code", Type: "number", Extractor: "exit_code"},
			{Key: "recommendedPrimary", Label: "推荐主力协议", LabelEN: "Recommended Primary", Type: "string", Extractor: "stdout_json", Path: "recommendedPrimary"},
			{Key: "metricsTable", Label: "协议快测对比表", LabelEN: "Protocol Metrics Table", Type: "metrics_table", Extractor: "stdout_json", Path: "rows"},
			{Key: "stdout", Label: "快测原始输出", LabelEN: "Raw Output", Type: "string", Extractor: "stdout"},
		},
	}
}

func officialNodeSubSyncAndPublish() CustomNodeDef {
	return CustomNodeDef{
		ID:                      "official.sub.sync_and_publish",
		Version:                 1,
		Name:                    "⑥ 入池并推送发布订阅",
		NameEN:                  "6 · Sync Pool & Publish Subscription",
		Description:             "将本流程自建节点与测速指标同步入池，编译 sing-box 分级订阅并通过三道安全门禁推送发布至绑定公网主机",
		DescriptionEN:           "Sync provisioned nodes and speedtest metrics into the node pool, compile tiered sing-box subscription through 3 safety gates, and publish to the bound public host",
		Category:                "output",
		Origin:                  "official",
		RiskLevel:               "write_confirm",
		DefaultTarget:           "memory",
		DefaultConcurrencyKey:   "subscription:{{inputs.subscriptionProfileId}}",
		DefaultConcurrencyLimit: 1,
		Inputs: []CustomNodeInputField{
			{
				Key:          "subscriptionProfileId",
				Label:        "订阅发布方案",
				LabelEN:      "Subscription Profile",
				Type:         "text",
				Required:     true,
				DefaultValue: "sp_mobile_main",
				Placeholder:  "输入订阅发布方案 ID（如 sp_mobile_main）",
				EnvName:      "SUB_PROFILE_ID",
			},
			{
				Key:          "syncExternalSources",
				Label:        "同步外部订阅源",
				LabelEN:      "Sync External Sources",
				Type:         "boolean",
				Required:     false,
				DefaultValue: false,
				EnvName:      "SUB_SYNC_SOURCES",
			},
			{
				Key:          "targetHostId",
				Label:        "关联自建主机",
				LabelEN:      "Self-Hosted Node Host",
				Type:         "host",
				Required:     false,
				DefaultValue: "",
				EnvName:      "TARGET_HOST_ID",
			},
		},
		Runner: CustomNodeRunner{
			Kind:       "script_local",
			TimeoutSec: 90,
			Source: &ScriptSource{
				Kind:         "inline",
				Interpreter:  "auto",
				InlineScript: officialNativeSubPublishScript,
			},
		},
		Outputs: []CustomNodeOutputSpec{
			{Key: "published", Label: "发布成功", LabelEN: "Published", Type: "boolean", Extractor: "stdout_json", Path: "published"},
			{Key: "nodeCount", Label: "入池节点数", LabelEN: "Node Count", Type: "number", Extractor: "stdout_json", Path: "nodeCount"},
			{Key: "sha256", Label: "产物校验值", LabelEN: "SHA-256 Digest", Type: "string", Extractor: "stdout_json", Path: "sha256"},
			{Key: "verifyStatus", Label: "回源验真状态", LabelEN: "Origin Verify", Type: "string", Extractor: "stdout_json", Path: "verifyStatus"},
			{Key: "fileSlug", Label: "订阅文件名", LabelEN: "File Slug", Type: "string", Extractor: "stdout_json", Path: "fileSlug"},
		},
	}
}

var windowsReservedNames = map[string]bool{
	"CON": true, "PRN": true, "AUX": true, "NUL": true,
	"COM1": true, "COM2": true, "COM3": true, "COM4": true, "COM5": true, "COM6": true, "COM7": true, "COM8": true, "COM9": true,
	"LPT1": true, "LPT2": true, "LPT3": true, "LPT4": true, "LPT5": true, "LPT6": true, "LPT7": true, "LPT8": true, "LPT9": true,
}

// ValidateCustomNodeID validates a safe filename-friendly slug ID (no traversal, separators, or Windows reserved device names).
func ValidateCustomNodeID(raw string) (string, error) {
	id := strings.TrimSpace(raw)
	if id == "" {
		return "", fmt.Errorf("%w: id cannot be empty", ErrCustomNodeInvalid)
	}
	if strings.Contains(id, "..") || strings.ContainsAny(id, `/\:`+"\x00") {
		return "", fmt.Errorf("%w: id %q contains illegal path characters", ErrCustomNodeInvalid, id)
	}
	if !reCustomNodeID.MatchString(id) {
		return "", fmt.Errorf("%w: id %q must match %s", ErrCustomNodeInvalid, id, reCustomNodeID.String())
	}
	baseUpper := strings.ToUpper(strings.SplitN(id, ".", 2)[0])
	if windowsReservedNames[baseUpper] {
		return "", fmt.Errorf("%w: id %q uses a reserved OS filename", ErrCustomNodeInvalid, id)
	}
	return id, nil
}

// ValidateCustomNodeDef checks schema, runner, script source, and output extractor invariants.
func ValidateCustomNodeDef(raw CustomNodeDef) (CustomNodeDef, error) {
	def := cloneCustomNodeDef(raw)
	if strings.TrimSpace(def.ID) == "" {
		def.ID = slugifyCustomNodeID(def.Name)
	}
	cleanID, err := ValidateCustomNodeID(def.ID)
	if err != nil {
		return CustomNodeDef{}, err
	}
	def.ID = cleanID
	if def.Version <= 0 {
		def.Version = 1
	}
	def.Name = strings.TrimSpace(def.Name)
	if def.Name == "" {
		return CustomNodeDef{}, fmt.Errorf("%w: name cannot be empty", ErrCustomNodeInvalid)
	}
	def.Description = strings.TrimSpace(def.Description)

	switch strings.TrimSpace(def.Category) {
	case "trigger", "remote", "local", "logic", "ai", "output", "custom":
	case "":
		def.Category = "custom"
	default:
		return CustomNodeDef{}, fmt.Errorf("%w: unsupported category %q", ErrCustomNodeInvalid, def.Category)
	}

	switch strings.TrimSpace(def.Origin) {
	case "official", "user", "agent":
	case "":
		if isOfficialCustomNodeID(def.ID) {
			def.Origin = "official"
		} else {
			def.Origin = "user"
		}
	default:
		return CustomNodeDef{}, fmt.Errorf("%w: unsupported origin %q", ErrCustomNodeInvalid, def.Origin)
	}

	switch strings.TrimSpace(def.RiskLevel) {
	case "read_only", "write_confirm", "local_confirm":
	case "":
		if def.Runner.Kind == "script_local" {
			def.RiskLevel = "local_confirm"
		} else {
			def.RiskLevel = "write_confirm"
		}
	default:
		return CustomNodeDef{}, fmt.Errorf("%w: unsupported riskLevel %q", ErrCustomNodeInvalid, def.RiskLevel)
	}

	if strings.TrimSpace(def.Runner.Kind) == "" {
		def.Runner.Kind = "script_remote"
	}
	switch def.Runner.Kind {
	case "script_remote", "script_local":
		if def.Runner.Source == nil {
			return CustomNodeDef{}, fmt.Errorf("%w: runner.source is required for %s", ErrCustomNodeInvalid, def.Runner.Kind)
		}
		if err := validateScriptSource(def.Runner.Source); err != nil {
			return CustomNodeDef{}, err
		}
	case "connector_http":
		if strings.TrimSpace(def.Runner.HTTPMethod) == "" {
			def.Runner.HTTPMethod = "GET"
		}
		if strings.TrimSpace(def.Runner.HTTPPath) == "" {
			def.Runner.HTTPPath = "/"
		}
	case "sftp_render":
		if strings.TrimSpace(def.Runner.RemotePath) == "" {
			return CustomNodeDef{}, fmt.Errorf("%w: sftp_render runner requires remotePath", ErrCustomNodeInvalid)
		}
	case "subflow":
		if strings.TrimSpace(def.Runner.SubflowWorkflowID) == "" {
			return CustomNodeDef{}, fmt.Errorf("%w: subflow runner requires subflowWorkflowId", ErrCustomNodeInvalid)
		}
	default:
		return CustomNodeDef{}, fmt.Errorf("%w: unsupported runner kind %q", ErrCustomNodeInvalid, def.Runner.Kind)
	}

	if strings.TrimSpace(def.DefaultTarget) == "" {
		switch def.Runner.Kind {
		case "script_local":
			def.DefaultTarget = "local"
		case "connector_http":
			def.DefaultTarget = "connector"
		case "subflow":
			def.DefaultTarget = "memory"
		default:
			def.DefaultTarget = "host"
		}
	}

	seenInputs := make(map[string]bool, len(def.Inputs))
	for i := range def.Inputs {
		k := strings.TrimSpace(def.Inputs[i].Key)
		if k == "" {
			return CustomNodeDef{}, fmt.Errorf("%w: input[%d].key cannot be empty", ErrCustomNodeInvalid, i)
		}
		if seenInputs[k] {
			return CustomNodeDef{}, fmt.Errorf("%w: duplicate input key %q", ErrCustomNodeInvalid, k)
		}
		seenInputs[k] = true
		def.Inputs[i].Key = k
		if strings.TrimSpace(def.Inputs[i].Label) == "" {
			def.Inputs[i].Label = k
		}
		if strings.TrimSpace(def.Inputs[i].Type) == "" {
			def.Inputs[i].Type = "text"
		}
		if env := strings.TrimSpace(def.Inputs[i].EnvName); env != "" && !isValidEnvVarName(env) {
			return CustomNodeDef{}, fmt.Errorf("%w: invalid envName %q", ErrCustomNodeInvalid, env)
		}
	}
	for envK := range def.Runner.EnvMap {
		if !isValidEnvVarName(envK) {
			return CustomNodeDef{}, fmt.Errorf("%w: invalid envMap key %q", ErrCustomNodeInvalid, envK)
		}
	}

	seenOutputs := make(map[string]bool, len(def.Outputs))
	for i := range def.Outputs {
		o := &def.Outputs[i]
		o.Key = strings.TrimSpace(o.Key)
		if o.Key == "" {
			return CustomNodeDef{}, fmt.Errorf("%w: output[%d].key cannot be empty", ErrCustomNodeInvalid, i)
		}
		if seenOutputs[o.Key] {
			return CustomNodeDef{}, fmt.Errorf("%w: duplicate output key %q", ErrCustomNodeInvalid, o.Key)
		}
		seenOutputs[o.Key] = true
		if strings.TrimSpace(o.Label) == "" {
			o.Label = o.Key
		}
		switch strings.TrimSpace(o.Type) {
		case "string", "number", "boolean", "json", "metrics_table":
		case "":
			o.Type = "string"
		default:
			return CustomNodeDef{}, fmt.Errorf("%w: unsupported output type %q", ErrCustomNodeInvalid, o.Type)
		}
		switch strings.TrimSpace(o.Extractor) {
		case "stdout_json", "stdout", "exit_code":
		case "stdout_regex":
			if strings.TrimSpace(o.Pattern) == "" {
				return CustomNodeDef{}, fmt.Errorf("%w: output %q stdout_regex requires pattern", ErrCustomNodeInvalid, o.Key)
			}
			if _, rerr := regexp.Compile(o.Pattern); rerr != nil {
				return CustomNodeDef{}, fmt.Errorf("%w: output %q invalid regex: %v", ErrCustomNodeInvalid, o.Key, rerr)
			}
		case "file_read":
			if strings.TrimSpace(o.FilePath) == "" {
				return CustomNodeDef{}, fmt.Errorf("%w: output %q file_read requires filePath", ErrCustomNodeInvalid, o.Key)
			}
		default:
			return CustomNodeDef{}, fmt.Errorf("%w: unsupported output extractor %q", ErrCustomNodeInvalid, o.Extractor)
		}
	}

	if def.Inputs == nil {
		def.Inputs = []CustomNodeInputField{}
	}
	if def.Outputs == nil {
		def.Outputs = []CustomNodeOutputSpec{}
	}
	return def, nil
}

func validateScriptSource(src *ScriptSource) error {
	if src == nil {
		return fmt.Errorf("%w: script source is required", ErrCustomNodeInvalid)
	}
	switch strings.TrimSpace(src.Kind) {
	case "local_bundle":
		if strings.TrimSpace(src.LocalDir) == "" {
			return fmt.Errorf("%w: local_bundle requires localDir", ErrCustomNodeInvalid)
		}
		if strings.ContainsRune(src.LocalDir, 0) {
			return fmt.Errorf("%w: localDir contains NUL byte", ErrCustomNodeInvalid)
		}
		if strings.TrimSpace(src.EntryCommand) == "" {
			return fmt.Errorf("%w: local_bundle requires entryCommand", ErrCustomNodeInvalid)
		}
		if sha := strings.TrimSpace(src.TrustedSHA256); sha != "" && !isHexSHA256(sha) {
			return fmt.Errorf("%w: trustedSha256 must be a 64-char hex SHA-256", ErrCustomNodeInvalid)
		}
	case "local_file":
		if strings.TrimSpace(src.LocalPath) == "" {
			return fmt.Errorf("%w: local_file requires localPath", ErrCustomNodeInvalid)
		}
		if strings.ContainsRune(src.LocalPath, 0) {
			return fmt.Errorf("%w: localPath contains NUL byte", ErrCustomNodeInvalid)
		}
		if sha := strings.TrimSpace(src.TrustedSHA256); sha != "" && !isHexSHA256(sha) {
			return fmt.Errorf("%w: trustedSha256 must be a 64-char hex SHA-256", ErrCustomNodeInvalid)
		}
	case "remote_url":
		u := strings.TrimSpace(src.URL)
		if u == "" || (!strings.HasPrefix(strings.ToLower(u), "https://") && !strings.HasPrefix(strings.ToLower(u), "http://")) {
			return fmt.Errorf("%w: remote_url requires an http:// or https:// url", ErrCustomNodeInvalid)
		}
		if sha := strings.TrimSpace(src.ExpectedSHA256); sha != "" && !isHexSHA256(sha) {
			return fmt.Errorf("%w: expectedSha256 must be a 64-char hex SHA-256", ErrCustomNodeInvalid)
		}
		rk := strings.TrimSpace(src.RemoteKind)
		if rk != "" && rk != "script" && rk != "git_repo" {
			return fmt.Errorf("%w: unsupported remoteKind %q", ErrCustomNodeInvalid, rk)
		}
	case "inline":
		if strings.TrimSpace(src.InlineScript) == "" {
			return fmt.Errorf("%w: inline source requires inlineScript", ErrCustomNodeInvalid)
		}
	default:
		return fmt.Errorf("%w: unsupported script source kind %q", ErrCustomNodeInvalid, src.Kind)
	}
	if interp := strings.TrimSpace(src.Interpreter); interp != "" {
		switch interp {
		case "auto", "sh", "bash", "python3", "pwsh", "node":
		default:
			return fmt.Errorf("%w: unsupported interpreter %q", ErrCustomNodeInvalid, interp)
		}
	}
	return nil
}

var reEnvVarName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]{0,63}$`)

func isValidEnvVarName(name string) bool {
	return reEnvVarName.MatchString(strings.TrimSpace(name))
}

func isHexSHA256(s string) bool {
	if len(s) != 64 {
		return false
	}
	_, err := hex.DecodeString(s)
	return err == nil
}

func slugifyCustomNodeID(name string) string {
	var b strings.Builder
	b.WriteString("custom.")
	prevDash := false
	for _, r := range strings.ToLower(strings.TrimSpace(name)) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
			prevDash = false
		} else if !prevDash && b.Len() > len("custom.") {
			b.WriteByte('-')
			prevDash = true
		}
		if b.Len() >= 48 {
			break
		}
	}
	out := strings.Trim(b.String(), "-.")
	if out == "custom" || len(out) < 8 {
		out = fmt.Sprintf("custom.node-%d", time.Now().UnixNano()%1_000_000)
	}
	return out
}

func cloneCustomNodeDef(in CustomNodeDef) CustomNodeDef {
	b, err := json.Marshal(in)
	if err != nil {
		return in
	}
	var out CustomNodeDef
	if json.Unmarshal(b, &out) != nil {
		return in
	}
	return out
}

// CustomNodeRegistry manages transparent local JSON node definitions under <homeDir>/nodes/*.json
// and seeds the 5 official transparent preset nodes.
type CustomNodeRegistry struct {
	mu       sync.RWMutex
	nodesDir string
	nodes    map[string]CustomNodeDef
}

// NewCustomNodeRegistry initializes a registry rooted at nodesDir (empty string runs purely in-memory).
func NewCustomNodeRegistry(nodesDir string) *CustomNodeRegistry {
	r := &CustomNodeRegistry{
		nodesDir: strings.TrimSpace(nodesDir),
		nodes:    make(map[string]CustomNodeDef),
	}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	for _, def := range OfficialCustomNodes() {
		def.CreatedAt = now
		def.UpdatedAt = now
		r.nodes[def.ID] = def
	}
	if r.nodesDir != "" {
		_ = os.MkdirAll(r.nodesDir, 0o700)
		r.loadFromDiskLocked()
		r.seedMissingOfficialsLocked()
	}
	return r
}

func (r *CustomNodeRegistry) NodesDir() string {
	if r == nil {
		return ""
	}
	return r.nodesDir
}

func (r *CustomNodeRegistry) filePathForID(id string) (string, error) {
	cleanID, err := ValidateCustomNodeID(id)
	if err != nil {
		return "", err
	}
	if r.nodesDir == "" {
		return "", nil
	}
	absRoot, err := filepath.Abs(r.nodesDir)
	if err != nil {
		return "", err
	}
	target := filepath.Join(absRoot, cleanID+".json")
	rel, err := filepath.Rel(absRoot, target)
	if err != nil || strings.HasPrefix(rel, "..") || filepath.IsAbs(rel) {
		return "", fmt.Errorf("%w: resolved path escapes nodes directory", ErrCustomNodeInvalid)
	}
	return target, nil
}

func (r *CustomNodeRegistry) loadFromDiskLocked() {
	entries, err := os.ReadDir(r.nodesDir)
	if err != nil {
		return
	}
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(strings.ToLower(e.Name()), ".json") {
			continue
		}
		info, ierr := e.Info()
		if ierr != nil || info.Size() > 1<<20 {
			continue
		}
		raw, rerr := os.ReadFile(filepath.Join(r.nodesDir, e.Name()))
		if rerr != nil {
			continue
		}
		var def CustomNodeDef
		if json.Unmarshal(raw, &def) != nil {
			continue
		}
		validDef, verr := ValidateCustomNodeDef(def)
		if verr != nil {
			continue
		}
		r.nodes[validDef.ID] = validDef
	}
}

func (r *CustomNodeRegistry) seedMissingOfficialsLocked() {
	for _, def := range OfficialCustomNodes() {
		fp, err := r.filePathForID(def.ID)
		if err != nil || fp == "" {
			continue
		}
		if _, serr := os.Stat(fp); errors.Is(serr, os.ErrNotExist) {
			if stored, ok := r.nodes[def.ID]; ok {
				_ = writeJSONAtomic(fp, stored)
			}
		}
	}
}

func writeJSONAtomic(destPath string, v any) error {
	if destPath == "" {
		return nil
	}
	dir := filepath.Dir(destPath)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	data, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	tmp, err := os.CreateTemp(dir, ".node-*.tmp")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	ok := false
	defer func() {
		if !ok {
			_ = os.Remove(tmpName)
		}
	}()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Chmod(0o600); err != nil {
		// Best effort on Windows
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpName, destPath); err != nil {
		// Windows overwrite fallback if target exists
		_ = os.Remove(destPath)
		if rerr := os.Rename(tmpName, destPath); rerr != nil {
			return rerr
		}
	}
	ok = true
	return nil
}

func (r *CustomNodeRegistry) List() []CustomNodeDef {
	if r == nil {
		return OfficialCustomNodes()
	}
	r.mu.RLock()
	defer r.mu.RUnlock()

	seen := make(map[string]bool, len(r.nodes))
	out := make([]CustomNodeDef, 0, len(r.nodes))
	for _, id := range officialCustomNodeOrder {
		if d, ok := r.nodes[id]; ok {
			out = append(out, cloneCustomNodeDef(d))
			seen[id] = true
		}
	}
	var others []string
	for id := range r.nodes {
		if !seen[id] {
			others = append(others, id)
		}
	}
	sort.Strings(others)
	for _, id := range others {
		out = append(out, cloneCustomNodeDef(r.nodes[id]))
	}
	return out
}

func (r *CustomNodeRegistry) Get(id string) (CustomNodeDef, error) {
	if r == nil {
		if d, ok := officialCustomNodeByID(strings.TrimSpace(id)); ok {
			return d, nil
		}
		return CustomNodeDef{}, ErrCustomNodeNotFound
	}
	cleanID := strings.TrimSpace(id)
	r.mu.RLock()
	defer r.mu.RUnlock()
	d, ok := r.nodes[cleanID]
	if !ok {
		return CustomNodeDef{}, fmt.Errorf("%w: %s", ErrCustomNodeNotFound, cleanID)
	}
	return cloneCustomNodeDef(d), nil
}

func (r *CustomNodeRegistry) Save(raw CustomNodeDef) (CustomNodeDef, error) {
	if r == nil {
		return CustomNodeDef{}, errors.New("custom node registry unavailable")
	}
	def, err := ValidateCustomNodeDef(raw)
	if err != nil {
		return CustomNodeDef{}, err
	}
	r.mu.Lock()
	defer r.mu.Unlock()

	now := time.Now().UTC().Format(time.RFC3339Nano)
	if prev, ok := r.nodes[def.ID]; ok {
		if def.CreatedAt == "" {
			def.CreatedAt = prev.CreatedAt
		}
		if prev.Origin == "official" && isOfficialCustomNodeID(def.ID) {
			def.Origin = "official"
		}
	}
	if def.CreatedAt == "" {
		def.CreatedAt = now
	}
	def.UpdatedAt = now

	if r.nodesDir != "" {
		fp, ferr := r.filePathForID(def.ID)
		if ferr != nil {
			return CustomNodeDef{}, ferr
		}
		if werr := writeJSONAtomic(fp, def); werr != nil {
			return CustomNodeDef{}, fmt.Errorf("persist custom node %s: %w", def.ID, werr)
		}
	}
	r.nodes[def.ID] = cloneCustomNodeDef(def)
	return cloneCustomNodeDef(def), nil
}

func (r *CustomNodeRegistry) Delete(id string) error {
	if r == nil {
		return errors.New("custom node registry unavailable")
	}
	cleanID, err := ValidateCustomNodeID(id)
	if err != nil {
		return err
	}
	if isOfficialCustomNodeID(cleanID) {
		return fmt.Errorf("%w: official preset node %s cannot be deleted (use reset instead)", ErrOfficialImmutable, cleanID)
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, ok := r.nodes[cleanID]; !ok {
		return fmt.Errorf("%w: %s", ErrCustomNodeNotFound, cleanID)
	}
	if r.nodesDir != "" {
		if fp, ferr := r.filePathForID(cleanID); ferr == nil && fp != "" {
			if rerr := os.Remove(fp); rerr != nil && !errors.Is(rerr, os.ErrNotExist) {
				return fmt.Errorf("delete custom node file: %w", rerr)
			}
		}
	}
	delete(r.nodes, cleanID)
	return nil
}

func (r *CustomNodeRegistry) Duplicate(id, newName string) (CustomNodeDef, error) {
	if r == nil {
		return CustomNodeDef{}, errors.New("custom node registry unavailable")
	}
	src, err := r.Get(id)
	if err != nil {
		return CustomNodeDef{}, err
	}
	baseName := strings.TrimSpace(newName)
	if baseName == "" {
		baseName = src.Name + " (副本)"
	}

	r.mu.RLock()
	baseSlug := strings.TrimPrefix(src.ID, "official.")
	baseSlug = strings.TrimPrefix(baseSlug, "custom.")
	candidate := "custom." + baseSlug + "-copy"
	for idx := 2; ; idx++ {
		if _, exists := r.nodes[candidate]; !exists {
			break
		}
		candidate = fmt.Sprintf("custom.%s-copy-%d", baseSlug, idx)
	}
	r.mu.RUnlock()

	clone := cloneCustomNodeDef(src)
	clone.ID = candidate
	clone.Name = baseName
	if clone.NameEN != "" {
		clone.NameEN = clone.NameEN + " (Copy)"
	}
	clone.Origin = "user"
	clone.CreatedAt = ""
	clone.UpdatedAt = ""
	return r.Save(clone)
}

func (r *CustomNodeRegistry) ResetOfficial(id string) (CustomNodeDef, error) {
	if r == nil {
		return CustomNodeDef{}, errors.New("custom node registry unavailable")
	}
	cleanID := strings.TrimSpace(id)
	def, ok := officialCustomNodeByID(cleanID)
	if !ok {
		return CustomNodeDef{}, fmt.Errorf("%w: %s is not an official preset node", ErrCustomNodeNotFound, cleanID)
	}
	return r.Save(def)
}

func (r *CustomNodeRegistry) ImportJSON(rawJSON string) (CustomNodeDef, error) {
	trimmed := strings.TrimSpace(rawJSON)
	if trimmed == "" {
		return CustomNodeDef{}, fmt.Errorf("%w: JSON payload cannot be empty", ErrCustomNodeInvalid)
	}
	if len(trimmed) > 512*1024 {
		return CustomNodeDef{}, fmt.Errorf("%w: JSON payload exceeds 512 KiB limit", ErrCustomNodeInvalid)
	}
	var def CustomNodeDef
	if err := json.Unmarshal([]byte(trimmed), &def); err != nil {
		return CustomNodeDef{}, fmt.Errorf("%w: parse JSON: %v", ErrCustomNodeInvalid, err)
	}
	if strings.TrimSpace(def.ID) == "" || isOfficialCustomNodeID(strings.TrimSpace(def.ID)) {
		def.ID = slugifyCustomNodeID(def.Name)
	}
	r.mu.RLock()
	if _, exists := r.nodes[def.ID]; exists {
		base := def.ID
		for i := 2; ; i++ {
			cand := fmt.Sprintf("%s-%d", base, i)
			if _, taken := r.nodes[cand]; !taken {
				def.ID = cand
				break
			}
		}
	}
	r.mu.RUnlock()
	if def.Origin == "" || def.Origin == "official" {
		def.Origin = "user"
	}
	return r.Save(def)
}

func (r *CustomNodeRegistry) ExportJSON(id string) (string, error) {
	def, err := r.Get(id)
	if err != nil {
		return "", err
	}
	b, err := json.MarshalIndent(def, "", "  ")
	if err != nil {
		return "", err
	}
	return string(b) + "\n", nil
}

// DefaultBundleIgnorePatterns lists standard VCS/build artifacts excluded when inspecting/packing local bundles.
var DefaultBundleIgnorePatterns = []string{
	".git",
	"node_modules",
	"generated",
	".DS_Store",
	"*.tmp",
	"*.bak",
	"*.swp",
}

// InspectLocalScriptMeta reads read-only metadata, SHA-256 fingerprint, file count, preview lines,
// and detected interpreter for a local script file or bundle directory.
func InspectLocalScriptMeta(rawPath string, isDir bool, scrubFn func(string) string) LocalScriptMeta {
	meta := LocalScriptMeta{
		Path:         strings.TrimSpace(rawPath),
		IsDir:        isDir,
		PreviewLines: []string{},
	}
	if meta.Path == "" {
		meta.Error = "path cannot be empty"
		return meta
	}
	if strings.ContainsRune(meta.Path, 0) {
		meta.Error = "path contains illegal NUL byte"
		return meta
	}
	absPath, err := filepath.Abs(meta.Path)
	if err != nil {
		meta.Error = err.Error()
		return meta
	}
	meta.Path = absPath
	info, err := os.Stat(absPath)
	if err != nil {
		meta.Error = err.Error()
		return meta
	}
	meta.Exists = true
	meta.IsDir = info.IsDir()

	if !info.IsDir() {
		meta.FileCount = 1
		meta.SizeBytes = info.Size()
		const maxInspectBytes int64 = 32 << 20
		if info.Size() > maxInspectBytes {
			meta.Error = fmt.Sprintf("file size %d exceeds 32 MiB inspection limit", info.Size())
			return meta
		}
		f, ferr := os.Open(absPath)
		if ferr != nil {
			meta.Error = ferr.Error()
			return meta
		}
		defer f.Close()
		h := sha256.New()
		rawBytes, rerr := io.ReadAll(io.TeeReader(io.LimitReader(f, maxInspectBytes+1), h))
		if rerr != nil {
			meta.Error = rerr.Error()
			return meta
		}
		meta.SHA256 = hex.EncodeToString(h.Sum(nil))
		meta.DetectedInterpreter = detectInterpreterFromPathAndBytes(absPath, rawBytes)
		if utf8.Valid(rawBytes) && !bytesContainsNUL(rawBytes) {
			const maxTextPreviewBytes = 16384
			if len(rawBytes) > maxTextPreviewBytes {
				cut := maxTextPreviewBytes
				for cut > 0 && !utf8.RuneStart(rawBytes[cut]) {
					cut--
				}
				meta.TextPreview = string(rawBytes[:cut])
				meta.TextPreviewTruncated = true
			} else {
				meta.TextPreview = string(rawBytes)
			}
			sc := bufio.NewScanner(strings.NewReader(meta.TextPreview))
			for len(meta.PreviewLines) < 24 && sc.Scan() {
				line := sc.Text()
				if scrubFn != nil {
					line = scrubFn(line)
				}
				if len(line) > 240 {
					line = line[:240] + "..."
				}
				meta.PreviewLines = append(meta.PreviewLines, line)
			}
		} else {
			meta.TextPreviewBinary = true
		}
		return meta
	}

	// Directory bundle inspection (skips ignores, rejects symlink escapes outside root)
	absRoot, err := filepath.EvalSymlinks(absPath)
	if err != nil {
		absRoot = absPath
	}
	type fileEntry struct {
		rel  string
		size int64
		sha  string
	}
	var entries []fileEntry
	var totalBytes int64
	const maxBundleBytes int64 = 32 << 20

	walkErr := filepath.WalkDir(absRoot, func(p string, d fs.DirEntry, werr error) error {
		if werr != nil {
			return werr
		}
		rel, rerr := filepath.Rel(absRoot, p)
		if rerr != nil {
			return rerr
		}
		if rel == "." {
			return nil
		}
		relSlash := filepath.ToSlash(rel)
		if matchesAnyIgnorePattern(relSlash, d.Name(), DefaultBundleIgnorePatterns) {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if d.Type()&os.ModeSymlink != 0 {
			resolved, serr := filepath.EvalSymlinks(p)
			if serr != nil || !isSubPath(absRoot, resolved) {
				return fmt.Errorf("symlink %q escapes bundle root", relSlash)
			}
			stInfo, stErr := os.Stat(resolved)
			if stErr != nil {
				return stErr
			}
			if stInfo.IsDir() {
				return fmt.Errorf("directory symlink %q inside bundle is not supported", relSlash)
			}
		}
		if d.IsDir() {
			return nil
		}
		if len(entries) >= maxBundleFiles {
			return fmt.Errorf("bundle exceeds max %d files", maxBundleFiles)
		}
		fi, fiErr := os.Stat(p)
		if fiErr != nil {
			return fiErr
		}
		if !fi.Mode().IsRegular() {
			return fmt.Errorf("unsupported non-regular file %q in bundle", relSlash)
		}
		totalBytes += fi.Size()
		if totalBytes > maxBundleBytes {
			return fmt.Errorf("bundle size exceeds 32 MiB limit")
		}
		sha, serr := sha256File(p)
		if serr != nil {
			return serr
		}
		entries = append(entries, fileEntry{rel: relSlash, size: fi.Size(), sha: sha})
		return nil
	})
	if walkErr != nil {
		meta.Error = walkErr.Error()
		return meta
	}

	sort.Slice(entries, func(i, j int) bool { return entries[i].rel < entries[j].rel })
	dirHash := sha256.New()
	for _, e := range entries {
		_, _ = fmt.Fprintf(dirHash, "%s:%s\n", e.rel, e.sha)
		if len(meta.PreviewLines) < 24 {
			meta.PreviewLines = append(meta.PreviewLines, e.rel)
		}
		if meta.DetectedInterpreter == "" {
			if interp := detectInterpreterByExt(e.rel); interp != "" && interp != "auto" {
				meta.DetectedInterpreter = interp
			}
		}
	}
	if meta.DetectedInterpreter == "" {
		meta.DetectedInterpreter = "sh"
	}
	meta.FileCount = len(entries)
	meta.SizeBytes = totalBytes
	meta.SHA256 = hex.EncodeToString(dirHash.Sum(nil))
	return meta
}

func sha256File(p string) (string, error) {
	f, err := os.Open(p)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func detectInterpreterByExt(p string) string {
	switch strings.ToLower(filepath.Ext(strings.TrimSpace(p))) {
	case ".sh":
		return "sh"
	case ".bash":
		return "bash"
	case ".py":
		return "python3"
	case ".ps1":
		return "pwsh"
	case ".js", ".mjs", ".cjs":
		return "node"
	default:
		return "auto"
	}
}

func detectInterpreterFromPathAndBytes(p string, content []byte) string {
	// Check shebang first when present
	if len(content) >= 2 && content[0] == '#' && content[1] == '!' {
		lineEnd := len(content)
		if idx := strings.IndexByte(string(content), '\n'); idx >= 0 {
			lineEnd = idx
		}
		shebang := strings.ToLower(strings.TrimSpace(string(content[:lineEnd])))
		switch {
		case strings.Contains(shebang, "bash"):
			return "bash"
		case strings.Contains(shebang, "python"):
			return "python3"
		case strings.Contains(shebang, "node"):
			return "node"
		case strings.Contains(shebang, "pwsh"):
			return "pwsh"
		case strings.Contains(shebang, "sh"):
			return "sh"
		}
	}
	return detectInterpreterByExt(p)
}

func bytesContainsNUL(data []byte) bool {
	for _, b := range data {
		if b == 0 {
			return true
		}
	}
	return false
}

func isSubPath(root, target string) bool {
	absRoot, err1 := filepath.Abs(root)
	absTarget, err2 := filepath.Abs(target)
	if err1 != nil || err2 != nil {
		return false
	}
	rel, err := filepath.Rel(absRoot, absTarget)
	if err != nil {
		return false
	}
	return rel != ".." && !strings.HasPrefix(rel, ".."+string(os.PathSeparator)) && !filepath.IsAbs(rel)
}

func matchesAnyIgnorePattern(relSlash, baseName string, patterns []string) bool {
	for _, rawPat := range patterns {
		pat := strings.TrimSpace(rawPat)
		if pat == "" {
			continue
		}
		pat = strings.TrimSuffix(filepath.ToSlash(pat), "/")
		if baseName == pat || relSlash == pat {
			return true
		}
		if ok, _ := filepath.Match(pat, baseName); ok {
			return true
		}
		if ok, _ := filepath.Match(pat, relSlash); ok {
			return true
		}
		for _, seg := range strings.Split(relSlash, "/") {
			if seg == pat {
				return true
			}
			if ok, _ := filepath.Match(pat, seg); ok {
				return true
			}
		}
	}
	return false
}
