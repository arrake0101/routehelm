package flow

import (
	"fmt"
	"strings"
)

const (
	TemplateVPSOnboarding          = "vps-onboarding"
	TemplateVPS5StepOnboarding     = "vps-5step-onboarding"
	TemplateReadOnlyInspect        = "read-only-inspect"
	TemplateNodeSpeedtestScheduled = "node-speedtest-scheduled"
)

// ListTemplates returns metadata for all official materializable flow templates.
// Once materialized via MaterializeTemplate, every template is an ordinary editable folder on disk.
func ListTemplates() []TemplateMeta {
	return []TemplateMeta{
		{
			ID:          TemplateVPSOnboarding,
			DefaultSlug: "vps-onboarding",
			Name:        "节点上线与测速",
			Description: "状态调谐的四步标准上线流程：采集主机环境与 NAT 端口池、评估 IP 风险与流媒体/AI 解锁、自动探测存量 sing-box（支持直接测速复用或快照重装，空机使用 singbox-deploy 默认部署 AnyTLS+REALITY，可选加装 VLESS / Hysteria2 自签 TLS）、本机网卡互斥直连测速入池。",
			StepCount:   4,
			ReadOnly:    false,
			Effects: []string{
				EffectHostUpdateFacts,
				EffectHostUpdateIPQuality,
				EffectHostSetTags,
				EffectNodeUpsert,
				EffectArtifactEmit,
			},
		},
		{
			ID:          TemplateReadOnlyInspect,
			DefaultSlug: "read-only-inspect",
			Name:        "主机只读巡检（硬件环境 · IP 质量与流媒体解锁）",
			Description: "零写入、免审批的 2 步只读巡检流程，自动采集系统硬件/BBR/NAT/DNS 与 IP 风险/AI 解锁并刷新主机自动标签。",
			StepCount:   2,
			ReadOnly:    true,
			Effects: []string{
				EffectHostUpdateFacts,
				EffectHostUpdateIPQuality,
				EffectHostSetTags,
			},
		},
		{
			ID:          TemplateNodeSpeedtestScheduled,
			DefaultSlug: "node-speedtest-scheduled",
			Name:        "节点定时单飞测速（Single 默认单线程 · 流量配额熔断）",
			Description: "基于 speed.skk.moe 1:1 统计标准的节点测速流程：全局网卡互斥单飞队列、默认 Single 单线程且省流关闭上行、主机月流量 >= 85% 自动熔断。",
			StepCount:   1,
			ReadOnly:    false,
			Effects: []string{
				EffectHostSetTags,
				EffectArtifactEmit,
			},
		},
	}
}

// MaterializeTemplate writes an official template into <DataDir>/flows/<targetSlug>/ as an ordinary editable folder.
func (r *Repo) MaterializeTemplate(templateID, targetSlug, displayName string, overwrite bool) (FlowDetail, error) {
	id := strings.TrimSpace(templateID)
	slug := strings.TrimSpace(targetSlug)
	var rawYAML string
	var files map[string][]byte

	switch id {
	case TemplateVPSOnboarding:
		if slug == "" {
			slug = "vps-onboarding"
		}
		rawYAML, files = buildVPS4StepRunbookTemplateFiles(displayName)
	case TemplateVPS5StepOnboarding:
		if slug == "" {
			slug = "vps-5step-onboarding"
		}
		rawYAML, files = buildVPS5StepTemplateFiles(displayName)
	case TemplateReadOnlyInspect:
		if slug == "" {
			slug = "read-only-inspect"
		}
		rawYAML, files = buildReadOnlyInspectTemplateFiles(displayName)
	case TemplateNodeSpeedtestScheduled:
		if slug == "" {
			slug = "node-speedtest-scheduled"
		}
		rawYAML, files = buildNodeSpeedtestScheduledTemplateFiles(displayName)
	default:
		return FlowDetail{}, fmt.Errorf("%w: unknown template %q", ErrFlowNotFound, templateID)
	}
	return r.CreateFlow(slug, []byte(rawYAML), files, overwrite)
}

// CreateBlankFlow creates a minimal valid Schema v2 flow folder with a starter script.
func (r *Repo) CreateBlankFlow(slug, name, description string, overwrite bool) (FlowDetail, error) {
	cleanSlug := strings.TrimSpace(slug)
	if cleanSlug == "" {
		cleanSlug = SanitizeSlug(name)
	}
	cleanName := strings.TrimSpace(name)
	if cleanName == "" {
		cleanName = cleanSlug
	}
	cleanDesc := strings.TrimSpace(description)
	if cleanDesc == "" {
		cleanDesc = "自定义线性运维流程"
	}

	rawYAML := fmt.Sprintf(`# RouteHelm Flow v2 (Folder-as-Flow)
version: 2
name: %q
description: %q
origin: user
params: []
steps:
  - id: 01-check
    title: "远端连通性与环境检查"
    kind: script
    read_only: true
    entry: scripts/01-check/run.sh
    on_error: stop
    timeout_sec: 60
`, cleanName, cleanDesc)

	starterScript := `#!/usr/bin/env sh
set -eu

HOST_NAME="${RH_HOST_NAME:-$(hostname 2>/dev/null || echo unknown)}"
UPTIME_STR="$(uptime -p 2>/dev/null || uptime 2>/dev/null || echo ok)"

if [ -n "${RH_OUTPUT_FILE:-}" ]; then
  cat > "$RH_OUTPUT_FILE" <<EOF
{
  "summary": "主机 ${HOST_NAME} 连通正常 (${UPTIME_STR})",
  "data": {
    "hostname": "${HOST_NAME}",
    "uptime": "${UPTIME_STR}"
  }
}
EOF
fi
printf 'Host %s ready: %s\n' "$HOST_NAME" "$UPTIME_STR"
`
	return r.CreateFlow(cleanSlug, []byte(rawYAML), map[string][]byte{
		"scripts/01-check/run.sh": []byte(starterScript),
	}, overwrite)
}

func buildVPS4StepRunbookTemplateFiles(displayName string) (string, map[string][]byte) {
	name := strings.TrimSpace(displayName)
	if name == "" {
		name = "节点上线与测速"
	}

	flowYAML := fmt.Sprintf(`# RouteHelm Standardized 4-Step State-Reconciling Runbook
version: 2
name: %q
description: "采集主机环境 -> 评估 IP 与解锁 -> 检查与部署 sing-box（存量探测/快照回滚/按环境自适应部署） -> 本机网卡直连测速"
origin: template
params:
  - name: reconcile_action
    label: "存量 sing-box 策略（auto 询问 / reuse 复用 / reinstall 备份重装 / unattended 自动复用）"
    type: select
    default: "auto"
    options: ["auto", "reuse", "reinstall", "unattended"]
  - name: protocols
    label: "部署协议组合（默认 anytls；可选加装 vless、hy2，如 anytls,hy2）"
    type: string
    default: "anytls"
  - name: singbox_version
    label: "sing-box 版本"
    type: string
    default: "1.14.3"
  - name: service_manager
    label: "服务管理器（auto / systemd / openrc / pidfile）"
    type: string
    default: "auto"
  - name: anytls_port
    label: "AnyTLS 内网监听端口（0 按公网/NAT 自动分配）"
    type: int
    default: 0
  - name: anytls_public_port
    label: "AnyTLS 公网映射端口（0 同监听端口）"
    type: int
    default: 0
  - name: vless_port
    label: "VLESS 内网监听端口（0 按公网/NAT 自动分配）"
    type: int
    default: 0
  - name: vless_public_port
    label: "VLESS 公网映射端口（0 同监听端口）"
    type: int
    default: 0
  - name: hy2_port
    label: "Hysteria2 内网 UDP 监听端口（0 按公网/NAT 自动分配）"
    type: int
    default: 0
  - name: hy2_public_port
    label: "Hysteria2 公网 UDP 映射端口（0 同监听端口）"
    type: int
    default: 0
  - name: reality_server
    label: "Reality 伪装域名"
    type: string
    default: "www.apple.com"
  - name: hy2_sni
    label: "Hysteria2 自签证书 SNI"
    type: string
    default: "www.bing.com"
  - name: preferred_nic
    label: "本机测速网卡（留空自动探测）"
    type: string
    default: ""
steps:
  - id: 01-inspect
    title: "采集主机环境"
    description: "只读采集 OS、内核、架构、Init 系统 (systemd/OpenRC)、CPU/内存/磁盘、BBR 与 NAT 端口信息"
    kind: script
    read_only: true
    entry: scripts/01-inspect/run.sh
    on_error: stop
    timeout_sec: 60
    effects:
      - host.update_facts
      - host.set_tags

  - id: 02-ip-quality
    title: "评估 IP 与解锁"
    description: "检测 IP 风险评分、原生/广播属性与 ChatGPT/Claude/Gemini/Netflix/YouTube/Disney+ 解锁状态"
    kind: script
    read_only: true
    entry: scripts/02-ip-quality/run.sh
    on_error: continue
    timeout_sec: 90
    effects:
      - host.update_ip_quality
      - host.set_tags

  - id: 03-reconcile-singbox
    title: "检查与部署 sing-box"
    description: "先只读探测存量 sing-box 配置并推导 Reality 公钥；遇存量协议按策略询问复用或快照重装，空机调用 singbox-deploy 按所选协议（默认 AnyTLS+REALITY，可选 VLESS / Hysteria2 自签 TLS）自适应部署并封存密钥至本地凭据库"
    kind: app
    uses: app.singbox_reconcile
    on_error: stop
    timeout_sec: 180
    params:
      reconcile_action: "{{params.reconcile_action}}"
      protocols: "{{params.protocols}}"
      singbox_version: "{{params.singbox_version}}"
      service_manager: "{{params.service_manager}}"
      anytls_port: "{{params.anytls_port}}"
      anytls_public_port: "{{params.anytls_public_port}}"
      vless_port: "{{params.vless_port}}"
      vless_public_port: "{{params.vless_public_port}}"
      hy2_port: "{{params.hy2_port}}"
      hy2_public_port: "{{params.hy2_public_port}}"
      reality_server: "{{params.reality_server}}"
      hy2_sni: "{{params.hy2_sni}}"

  - id: 04-speedtest
    title: "本机网卡直连测速"
    description: "全局本机网卡互斥锁保护下，拉起受管本地 sing-box 绕过系统代理实测单线程/多线程吞吐与首包延迟，并注册订阅节点"
    kind: app
    uses: app.speedtest_and_register
    on_error: stop
    timeout_sec: 90
    effects:
      - node.upsert
      - host.set_tags
      - artifact.emit
    params:
      preferred_nic: "{{params.preferred_nic}}"
      public_host: "{{steps.03-reconcile-singbox.data.publicHost}}"
      vless_port: "{{steps.03-reconcile-singbox.data.vlessPort}}"
      vless_public_port: "{{steps.03-reconcile-singbox.data.vlessPublicPort}}"
      anytls_port: "{{steps.03-reconcile-singbox.data.anytlsPort}}"
      anytls_public_port: "{{steps.03-reconcile-singbox.data.anytlsPublicPort}}"
      hy2_port: "{{steps.03-reconcile-singbox.data.hy2Port}}"
      hy2_public_port: "{{steps.03-reconcile-singbox.data.hy2PublicPort}}"
      reality_server: "{{steps.03-reconcile-singbox.data.realityServer}}"
      reality_public_key: "{{steps.03-reconcile-singbox.data.realityPublicKey}}"
      reality_short_id: "{{steps.03-reconcile-singbox.data.shortId}}"
      vless_flow: "{{steps.03-reconcile-singbox.data.vlessFlow}}"
      vless_sni: "{{steps.03-reconcile-singbox.data.vlessSni}}"
      vless_reality_public_key: "{{steps.03-reconcile-singbox.data.vlessRealityPublicKey}}"
      vless_reality_short_id: "{{steps.03-reconcile-singbox.data.vlessRealityShortId}}"
      anytls_sni: "{{steps.03-reconcile-singbox.data.anytlsSni}}"
      anytls_reality: "{{steps.03-reconcile-singbox.data.anytlsReality}}"
      anytls_reality_public_key: "{{steps.03-reconcile-singbox.data.anytlsRealityPublicKey}}"
      anytls_reality_short_id: "{{steps.03-reconcile-singbox.data.anytlsRealityShortId}}"
      hy2_sni: "{{steps.03-reconcile-singbox.data.hy2Sni}}"
      hy2_cert_pem: "{{steps.03-reconcile-singbox.data.hy2CertPem}}"
      hy2_cert_sha256: "{{steps.03-reconcile-singbox.data.hy2CertSha256}}"
      vless_uuid_ref: "{{steps.03-reconcile-singbox.secrets.vless_uuid}}"
      anytls_pass_ref: "{{steps.03-reconcile-singbox.secrets.anytls_password}}"
      hy2_pass_ref: "{{steps.03-reconcile-singbox.secrets.hy2_password}}"
`, name)

	files := map[string][]byte{
		"scripts/01-inspect/run.sh":    []byte(script01Inspect),
		"scripts/02-ip-quality/run.sh": []byte(script02IPQuality),
	}
	return flowYAML, files
}

func buildVPS5StepTemplateFiles(displayName string) (string, map[string][]byte) {
	name := strings.TrimSpace(displayName)
	if name == "" {
		name = "主机五步上线"
	}

	flowYAML := fmt.Sprintf(`# RouteHelm Flow v2 — 官方五步上线模板（已实体化为普通可编辑目录）
version: 2
name: %q
description: "环境采集 -> 隐私 IP 评估 -> 调用 singbox-deploy 按需部署纯 sing-box (默认 AnyTLS+REALITY，可选 VLESS / Hysteria2 自签 TLS) -> 本机网卡直连测速入池 -> 安装上游 cf-probe 并核验 CF-Server-Monitor 实时心跳"
origin: template
params:
  - name: protocols
    label: "部署协议组合（默认 anytls；可选加装 vless、hy2，如 anytls,hy2）"
    type: string
    default: "anytls"
  - name: singbox_version
    label: "sing-box 版本"
    type: string
    default: "1.14.3"
  - name: anytls_port
    label: "AnyTLS 内网监听端口"
    type: int
    default: 10443
  - name: anytls_public_port
    label: "AnyTLS 公网映射端口（NAT 留空同内网）"
    type: int
    default: 0
  - name: vless_port
    label: "VLESS 内网监听端口"
    type: int
    default: 11443
  - name: vless_public_port
    label: "VLESS 公网映射端口（NAT 留空同内网）"
    type: int
    default: 0
  - name: hy2_port
    label: "Hysteria2 内网 UDP 监听端口"
    type: int
    default: 12443
  - name: hy2_public_port
    label: "Hysteria2 公网 UDP 映射端口（NAT 留空同内网）"
    type: int
    default: 0
  - name: reality_server
    label: "Reality 伪装域名"
    type: string
    default: "www.apple.com"
  - name: hy2_sni
    label: "Hysteria2 自签证书 SNI"
    type: string
    default: "www.bing.com"
  - name: preferred_nic
    label: "本机测速网卡（留空自动探测）"
    type: string
    default: ""
  - name: cfsm_panel_url
    label: "CF-Server-Monitor 面板地址"
    type: string
    default: ""
  - name: cfsm_api_secret
    label: "CF-Server-Monitor API Secret（Vault 引用）"
    type: secret_ref
    secret: true
    default: ""
  - name: cfsm_server_id
    label: "CF-Server-Monitor 节点 UUID（留空自动发现）"
    type: string
    default: ""
  - name: cfsm_agent_version
    label: "cf-probe 版本（留空使用 latest）"
    type: string
    default: "latest"
steps:
  - id: 01-inspect
    title: "① 远端验机与基础画像"
    description: "只读采集 OS、内核、架构、CPU/内存/磁盘、BBR、DNS、NAT 与公网 IP（兼容 KVM/podman/LXC），自动刷新主机画像与标签"
    kind: script
    read_only: true
    entry: scripts/01-inspect/run.sh
    on_error: stop
    timeout_sec: 60
    effects:
      - host.update_facts
      - host.set_tags

  - id: 02-ip-quality
    title: "② 隐私验 IP 与流媒体/AI 解锁"
    description: "检测 IP 风险评分、原生/广播属性与 ChatGPT/Claude/Gemini/Netflix/YouTube/Disney+ 解锁状态（允许降级继续）"
    kind: script
    read_only: true
    entry: scripts/02-ip-quality/run.sh
    on_error: continue
    timeout_sec: 90
    effects:
      - host.update_ip_quality
      - host.set_tags

  - id: 03-deploy-singbox
    title: "③ 部署纯 sing-box（默认 AnyTLS+REALITY，可选 VLESS / Hysteria2）"
    description: "调用 singbox-deploy 多文件包部署纯 sing-box 1.14.3（兼容主流 Linux 主机、systemd/OpenRC/容器及 NAT 端口映射），密钥严格经 $RH_SECRETS_FILE 封入本地 Vault"
    kind: script
    script_dir: scripts/03-deploy-singbox
    entry: run.sh
    on_error: stop
    timeout_sec: 180
    params:
      protocols: "{{params.protocols}}"
      singbox_version: "{{params.singbox_version}}"
      anytls_port: "{{params.anytls_port}}"
      anytls_public_port: "{{params.anytls_public_port}}"
      vless_port: "{{params.vless_port}}"
      vless_public_port: "{{params.vless_public_port}}"
      hy2_port: "{{params.hy2_port}}"
      hy2_public_port: "{{params.hy2_public_port}}"
      reality_server: "{{params.reality_server}}"
      hy2_sni: "{{params.hy2_sni}}"

  - id: 04-speedtest
    title: "④ 本机网卡真测速 · 节点入池 · 离线二维码"
    description: "消费第 3 步 Vault 凭据句柄与公网映射端口，拉起受管本地 sing-box 绕过系统 TUN 实测吞吐，登记订阅节点并输出离线 URI/QR"
    kind: app
    uses: app.speedtest_and_register
    on_error: stop
    timeout_sec: 90
    effects:
      - node.upsert
      - host.set_tags
      - artifact.emit
    params:
      preferred_nic: "{{params.preferred_nic}}"
      public_host: "{{steps.03-deploy-singbox.data.publicHost}}"
      vless_port: "{{steps.03-deploy-singbox.data.vlessPort}}"
      vless_public_port: "{{steps.03-deploy-singbox.data.vlessPublicPort}}"
      anytls_port: "{{steps.03-deploy-singbox.data.anytlsPort}}"
      anytls_public_port: "{{steps.03-deploy-singbox.data.anytlsPublicPort}}"
      hy2_port: "{{steps.03-deploy-singbox.data.hy2Port}}"
      hy2_public_port: "{{steps.03-deploy-singbox.data.hy2PublicPort}}"
      reality_server: "{{steps.03-deploy-singbox.data.realityServer}}"
      reality_public_key: "{{steps.03-deploy-singbox.data.realityPublicKey}}"
      reality_short_id: "{{steps.03-deploy-singbox.data.shortId}}"
      hy2_sni: "{{steps.03-deploy-singbox.data.hy2Sni}}"
      hy2_cert_pem: "{{steps.03-deploy-singbox.data.hy2CertPem}}"
      hy2_cert_sha256: "{{steps.03-deploy-singbox.data.hy2CertSha256}}"
      vless_uuid_ref: "{{steps.03-deploy-singbox.secrets.vless_uuid}}"
      anytls_pass_ref: "{{steps.03-deploy-singbox.secrets.anytls_password}}"
      hy2_pass_ref: "{{steps.03-deploy-singbox.secrets.hy2_password}}"

  - id: 05-install-probe
    title: "⑤ 安装 cf-probe 探针并核验实时心跳"
    description: "安装上游 huilang-me/cfsm-agent (cf-probe，兼容 systemd / systemd --user / OpenRC / procd / 容器) 并核验 CF-Server-Monitor 心跳；未配置面板地址时自动标记待装探针"
    kind: script
    entry: scripts/05-install-probe/run.sh
    on_error: continue
    timeout_sec: 120
    effects:
      - probe.verify_heartbeat
      - host.set_tags
    params:
      cfsm_panel_url: "{{params.cfsm_panel_url}}"
      cfsm_api_secret: "{{params.cfsm_api_secret}}"
      cfsm_server_id: "{{params.cfsm_server_id}}"
      cfsm_agent_version: "{{params.cfsm_agent_version}}"
`, name)

	files := loadSingboxDeployBundleFiles("scripts/03-deploy-singbox")
	files["scripts/01-inspect/run.sh"] = []byte(script01Inspect)
	files["scripts/02-ip-quality/run.sh"] = []byte(script02IPQuality)
	files["scripts/03-deploy-singbox/run.sh"] = []byte(script03DeployRun)
	files["scripts/05-install-probe/run.sh"] = []byte(script05InstallProbe)
	return flowYAML, files
}

func buildReadOnlyInspectTemplateFiles(displayName string) (string, map[string][]byte) {
	name := strings.TrimSpace(displayName)
	if name == "" {
		name = "主机只读巡检"
	}

	flowYAML := fmt.Sprintf(`# RouteHelm Flow v2 — 只读巡检模板（零写入 · 免审批）
version: 2
name: %q
description: "零写入采集远端主机硬件/BBR/NAT/DNS 信息与 IP 风险/解锁状态，并自动刷新主机标签"
origin: template
read_only: true
params: []
steps:
  - id: 01-inspect
    title: "① 远端验机与基础画像"
    kind: script
    read_only: true
    entry: scripts/01-inspect/run.sh
    on_error: stop
    timeout_sec: 60
    effects:
      - host.update_facts
      - host.set_tags

  - id: 02-ip-quality
    title: "② 隐私验 IP 与流媒体/AI 解锁"
    kind: script
    read_only: true
    entry: scripts/02-ip-quality/run.sh
    on_error: continue
    timeout_sec: 90
    effects:
      - host.update_ip_quality
      - host.set_tags
`, name)

	files := map[string][]byte{
		"scripts/01-inspect/run.sh":    []byte(script01Inspect),
		"scripts/02-ip-quality/run.sh": []byte(script02IPQuality),
	}
	return flowYAML, files
}

const script01Inspect = `#!/usr/bin/env sh
# RouteHelm Step 01: Read-only remote host inspection (Debian 12/13, Alpine, KVM, podman/LXC containers)
set -eu

json_escape() {
  printf '%s' "$1" | sed 's/\\/\\\\/g; s/"/\\"/g' | tr '\n\r\t' '   '
}

fetch_text() {
  url="$1"
  fam="$2"
  cto="${3:-2}"
  mto="${4:-4}"
  if command -v curl >/dev/null 2>&1; then
    if [ -n "$fam" ]; then
      curl "-${fam}" -fsS --connect-timeout "$cto" -m "$mto" "$url" 2>/dev/null || true
    else
      curl -fsS --connect-timeout "$cto" -m "$mto" "$url" 2>/dev/null || true
    fi
  elif command -v wget >/dev/null 2>&1; then
    if [ -n "$fam" ]; then
      wget "-${fam}" -qO- -T "$mto" "$url" 2>/dev/null || true
    else
      wget -qO- -T "$mto" "$url" 2>/dev/null || true
    fi
  elif command -v python3 >/dev/null 2>&1; then
    python3 -c "import urllib.request,sys; print(urllib.request.urlopen(sys.argv[1], timeout=int(sys.argv[2])).read().decode().strip())" "$url" "$mto" 2>/dev/null || true
  fi
}

# Probe public IPv4 & IPv6 concurrently (overlapping with local system inspection) so IPv4-only hosts never stall on IPv6.
PROBE_PFX="${RH_WORK_DIR:-/tmp}/.rh_insp_$$"
(
  v4="$(fetch_text 'https://api.ipify.org' '4' 2 4 | tr -d ' \r\n')"
  if [ -z "$v4" ]; then
    v4="$(fetch_text 'https://ifconfig.me/ip' '4' 2 4 | tr -d ' \r\n')"
  fi
  printf '%s' "$v4" > "${PROBE_PFX}_v4"
) &
PID_V4=$!
(
  v6="$(fetch_text 'https://api6.ipify.org' '6' 2 3 | tr -d ' \r\n')"
  printf '%s' "$v6" > "${PROBE_PFX}_v6"
) &
PID_V6=$!

OS_NAME="$(. /etc/os-release 2>/dev/null && printf '%s' "${PRETTY_NAME:-${NAME:-linux}}" || uname -s)"
KERNEL="$(uname -r 2>/dev/null || echo unknown)"
ARCH="$(uname -m 2>/dev/null || echo unknown)"

VIRT="none"
if command -v systemd-detect-virt >/dev/null 2>&1; then
  v_det="$(systemd-detect-virt 2>/dev/null || true)"
  if [ -n "$v_det" ] && [ "$v_det" != "none" ]; then
    VIRT="$v_det"
  fi
fi
if [ "$VIRT" = "none" ]; then
  if [ -f /run/.containerenv ]; then
    VIRT="podman"
  elif [ -f /.dockerenv ]; then
    VIRT="docker"
  elif [ -r /proc/1/environ ]; then
    if tr '\0' '\n' < /proc/1/environ 2>/dev/null | grep -qi '^container=podman'; then
      VIRT="podman"
    elif tr '\0' '\n' < /proc/1/environ 2>/dev/null | grep -qi '^container=lxc'; then
      VIRT="lxc"
    elif tr '\0' '\n' < /proc/1/environ 2>/dev/null | grep -qi '^container='; then
      VIRT="container"
    fi
  fi
fi

PID1_COMM="$(cat /proc/1/comm 2>/dev/null || true)"
SVC_MGR="none"
if [ -d /run/systemd/system ] && command -v systemctl >/dev/null 2>&1 && { [ "$PID1_COMM" = "systemd" ] || systemctl is-system-running >/dev/null 2>&1; }; then
  SVC_MGR="systemd"
elif [ -d /run/openrc ] || command -v rc-service >/dev/null 2>&1; then
  SVC_MGR="openrc"
elif [ -f /etc/openwrt_release ]; then
  SVC_MGR="procd"
elif [ "$VIRT" = "podman" ] || [ "$VIRT" = "docker" ] || [ "$VIRT" = "lxc" ] || [ "$VIRT" = "container" ]; then
  SVC_MGR="container"
fi

CPU_CORES="$(nproc 2>/dev/null || grep -c '^processor' /proc/cpuinfo 2>/dev/null || echo 1)"
RAM_TOTAL_MB="$(awk '/MemTotal:/ {printf "%d", $2/1024}' /proc/meminfo 2>/dev/null || echo 0)"
RAM_AVAIL_MB="$(awk '/MemAvailable:/ {printf "%d", $2/1024}' /proc/meminfo 2>/dev/null || echo 0)"
RAM_USED_MB=$((RAM_TOTAL_MB - RAM_AVAIL_MB))
if [ "$RAM_USED_MB" -lt 0 ]; then RAM_USED_MB=0; fi

# Respect cgroup v2 memory cap on podman/Docker/LXC containers if smaller than host MemTotal.
if [ -r /sys/fs/cgroup/memory.max ]; then
  CG_MAX="$(cat /sys/fs/cgroup/memory.max 2>/dev/null || true)"
  case "$CG_MAX" in
    ''|*[!0-9]*) ;;
    *)
      CG_MB=$((CG_MAX / 1048576))
      if [ "$CG_MB" -gt 0 ] && { [ "$RAM_TOTAL_MB" -le 0 ] || [ "$CG_MB" -lt "$RAM_TOTAL_MB" ]; }; then
        RAM_TOTAL_MB="$CG_MB"
        if [ -r /sys/fs/cgroup/memory.current ]; then
          CG_CUR="$(cat /sys/fs/cgroup/memory.current 2>/dev/null || echo 0)"
          case "$CG_CUR" in
            ''|*[!0-9]*) ;;
            *) RAM_USED_MB=$((CG_CUR / 1048576)) ;;
          esac
        fi
      fi
      ;;
  esac
fi

# POSIX df -k works identically on GNU coreutils, Debian, Alpine, and BusyBox containers.
DISK_KB_LINE="$(df -kP / 2>/dev/null | awk 'NR==2 {print $3 " " $2}' || df -k / 2>/dev/null | awk 'NR==2 {print $3 " " $2}' || echo '0 0')"
DISK_USED_GB="$(printf '%s' "$DISK_KB_LINE" | awk '{printf "%.2f", ($1+0)/1048576}')"
DISK_TOTAL_GB="$(printf '%s' "$DISK_KB_LINE" | awk '{printf "%.2f", ($2+0)/1048576}')"

BBR_STATUS="$(cat /proc/sys/net/ipv4/tcp_congestion_control 2>/dev/null || sysctl -n net.ipv4.tcp_congestion_control 2>/dev/null || echo unknown)"

DNS_LIST="$(awk '/^[[:space:]]*nameserver[[:space:]]+/ {printf "%s,", $2}' /etc/resolv.conf 2>/dev/null | sed 's/,$//')"
DNS_WARN=""
if grep -qiE '^[[:space:]]*nameserver[[:space:]]+f[cd][0-9a-f]{2}:' /etc/resolv.conf 2>/dev/null; then
  DNS_WARN="broken_ula_ipv6_dns"
fi

wait "$PID_V4" 2>/dev/null || true
wait "$PID_V6" 2>/dev/null || true
PUB_V4="$(cat "${PROBE_PFX}_v4" 2>/dev/null | tr -d ' \r\n' || true)"
PUB_V6="$(cat "${PROBE_PFX}_v6" 2>/dev/null | tr -d ' \r\n' || true)"
rm -f "${PROBE_PFX}_v4" "${PROBE_PFX}_v6" 2>/dev/null || true

LOCAL_IPS=""
if command -v ip >/dev/null 2>&1; then
  LOCAL_IPS="$(ip -4 -o addr show 2>/dev/null | awk '{print $4}' | cut -d/ -f1 || true)"
elif command -v hostname >/dev/null 2>&1; then
  LOCAL_IPS="$(hostname -I 2>/dev/null | tr ' ' '\n' || true)"
fi

IS_NAT="false"
NET_ENV_TAG="独立IP"
NET_MODE="${RH_HOST_NETWORK_MODE:-public_ip}"
PORT_RANGE="${RH_HOST_PORT_RANGE:-}"
if [ -n "$PUB_V4" ] && ! printf '%s\n' "$LOCAL_IPS" | grep -qx "$PUB_V4"; then
  IS_NAT="true"
  NET_ENV_TAG="NAT主机"
  if [ -z "${RH_HOST_NETWORK_MODE:-}" ] || [ "$NET_MODE" = "public_ip" ] || [ "$NET_MODE" = "dedicated" ]; then
    NET_MODE="nat"
  fi
fi
if [ -z "$PUB_V4" ] && [ -n "$PUB_V6" ]; then
  NET_ENV_TAG="纯IPv6"
  if [ -z "${RH_HOST_NETWORK_MODE:-}" ] || [ "$NET_MODE" = "public_ip" ] || [ "$NET_MODE" = "dedicated" ]; then
    NET_MODE="ipv6_only"
  fi
fi
PUB_IP="${PUB_V4:-${PUB_V6:-${RH_HOST_ADDR:-}}}"

SUMMARY="${OS_NAME} · ${CPU_CORES}C / ${RAM_TOTAL_MB}MB / ${DISK_TOTAL_GB}GB · ${VIRT}/${SVC_MGR} · BBR=${BBR_STATUS} · ${NET_ENV_TAG} (${PUB_IP:-unknown})"

if [ -n "${RH_OUTPUT_FILE:-}" ]; then
  cat > "$RH_OUTPUT_FILE" <<EOF
{
  "summary": "$(json_escape "$SUMMARY")",
  "data": {
    "os": "$(json_escape "$OS_NAME")",
    "kernel": "$(json_escape "$KERNEL")",
    "arch": "$(json_escape "$ARCH")",
    "virtualization": "$(json_escape "$VIRT")",
    "serviceManager": "$(json_escape "$SVC_MGR")",
    "initSystem": "$(json_escape "$SVC_MGR")",
    "cpuCores": ${CPU_CORES},
    "ramUsedMb": ${RAM_USED_MB},
    "ramTotalMb": ${RAM_TOTAL_MB},
    "diskUsedGb": ${DISK_USED_GB},
    "diskTotalGb": ${DISK_TOTAL_GB},
    "bbrStatus": "$(json_escape "$BBR_STATUS")",
    "dns": "$(json_escape "$DNS_LIST")",
    "dnsWarning": "$(json_escape "$DNS_WARN")",
    "networkMode": "$(json_escape "$NET_MODE")",
    "portRange": "$(json_escape "$PORT_RANGE")",
    "publicIp": "$(json_escape "$PUB_IP")",
    "publicIpv4": "$(json_escape "$PUB_V4")",
    "publicIpv6": "$(json_escape "$PUB_V6")",
    "isNatEgress": ${IS_NAT}
  },
  "effects": [
    {
      "type": "host.update_facts",
      "payload": {
        "os": "$(json_escape "$OS_NAME")",
        "kernel": "$(json_escape "$KERNEL")",
        "arch": "$(json_escape "$ARCH")",
        "virtualization": "$(json_escape "$VIRT")",
        "serviceManager": "$(json_escape "$SVC_MGR")",
        "initSystem": "$(json_escape "$SVC_MGR")",
        "cpuCores": ${CPU_CORES},
        "ramUsedMb": ${RAM_USED_MB},
        "ramTotalMb": ${RAM_TOTAL_MB},
        "diskUsedGb": ${DISK_USED_GB},
        "diskTotalGb": ${DISK_TOTAL_GB},
        "bbrStatus": "$(json_escape "$BBR_STATUS")",
        "dns": "$(json_escape "$DNS_LIST")",
        "dnsWarning": "$(json_escape "$DNS_WARN")",
        "networkMode": "$(json_escape "$NET_MODE")",
        "portRange": "$(json_escape "$PORT_RANGE")",
        "publicIp": "$(json_escape "$PUB_IP")",
        "publicIpv4": "$(json_escape "$PUB_V4")",
        "publicIpv6": "$(json_escape "$PUB_V6")",
        "isNatEgress": ${IS_NAT}
      }
    },
    {
      "type": "host.set_tags",
      "payload": {
        "net_env": "$(json_escape "$NET_ENV_TAG")"
      }
    }
  ]
}
EOF
fi
printf '[01-inspect] %s\n' "$SUMMARY"
`

const script02IPQuality = `#!/usr/bin/env sh
# RouteHelm Step 02: Privacy-mode multi-source IP risk, native/broadcast classification & AI/streaming unlock check
set -eu

json_escape() {
  printf '%s' "$1" | sed 's/\\/\\\\/g; s/"/\\"/g' | tr '\n\r\t' '   '
}

fetch_json() {
  url="$1"
  out=""
  if command -v curl >/dev/null 2>&1; then
    out="$(curl -4 -fsS --connect-timeout 3 -m 6 -H 'Accept: application/json' "$url" 2>/dev/null || true)"
    if [ -z "$out" ]; then
      out="$(curl -fsS --connect-timeout 3 -m 6 -H 'Accept: application/json' "$url" 2>/dev/null || true)"
    fi
  elif command -v wget >/dev/null 2>&1; then
    out="$(wget -4 -qO- -T 6 "$url" 2>/dev/null || true)"
    if [ -z "$out" ]; then
      out="$(wget -qO- -T 6 "$url" 2>/dev/null || true)"
    fi
  fi
  printf '%s' "$out"
}

check_http_code() {
  url="$1"
  code="000"
  if command -v curl >/dev/null 2>&1; then
    code="$(curl -4 -sS -o /dev/null -w '%{http_code}' --connect-timeout 3 -m 6 -L \
      -A 'Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36' \
      "$url" 2>/dev/null || echo "000")"
    if [ -z "$code" ] || [ "$code" = "000" ]; then
      code="$(curl -sS -o /dev/null -w '%{http_code}' --connect-timeout 3 -m 6 -L \
        -A 'Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36' \
        "$url" 2>/dev/null || echo "000")"
    fi
  elif command -v wget >/dev/null 2>&1; then
    code="$(wget -4 --spider -S -T 6 "$url" 2>&1 | awk '/^  HTTP\//{c=$2} END{print (c==""?"000":c)}')"
    if [ -z "$code" ] || [ "$code" = "000" ]; then
      code="$(wget --spider -S -T 6 "$url" 2>&1 | awk '/^  HTTP\//{c=$2} END{print (c==""?"000":c)}')"
    fi
  fi
  printf '%s' "${code:-000}"
}

jstr() {
  printf '%s' "$1" | tr -d '\r\n' | sed -n "s/.*\"$2\"[[:space:]]*:[[:space:]]*\"\([^\"]*\)\".*/\1/p" | head -n1
}

jnum() {
  printf '%s' "$1" | tr -d '\r\n' | sed -n "s/.*\"$2\"[[:space:]]*:[[:space:]]*\(-\?[0-9][0-9]*\).*/\1/p" | head -n1
}

jbool() {
  val="$(printf '%s' "$1" | tr -d '\r\n' | sed -n "s/.*\"$2\"[[:space:]]*:[[:space:]]*\(true\|false\).*/\1/p" | head -n1)"
  printf '%s' "$val"
}

# Run all 10 external HTTPS probes concurrently into $RH_WORK_DIR temp files (~2-3s wall time instead of 12-30s serial).
PDIR="${RH_WORK_DIR:-/tmp}"
PFX="${PDIR}/.p_$$"
(fetch_json 'https://my.ippure.com/v1/info' > "${PFX}_ippure" 2>/dev/null || true) &
(fetch_json 'https://ipinfo.io/json' > "${PFX}_ipinfo" 2>/dev/null || true) &
(fetch_json 'https://api.ipapi.is/' > "${PFX}_ipapi" 2>/dev/null || true) &
(check_http_code 'https://api.openai.com/v1/models' > "${PFX}_openai" 2>/dev/null || true) &
(fetch_json 'https://chatgpt.com/cdn-cgi/trace' > "${PFX}_chatgpt" 2>/dev/null || true) &
(check_http_code 'https://claude.ai/login' > "${PFX}_claude" 2>/dev/null || true) &
(check_http_code 'https://gemini.google.com/' > "${PFX}_gemini" 2>/dev/null || true) &
(check_http_code 'https://www.netflix.com/title/81280792' > "${PFX}_netflix" 2>/dev/null || true) &
(check_http_code 'https://www.youtube.com/premium' > "${PFX}_youtube" 2>/dev/null || true) &
(check_http_code 'https://www.disneyplus.com/' > "${PFX}_disney" 2>/dev/null || true) &
wait || true

IPPURE_JSON="$(cat "${PFX}_ippure" 2>/dev/null || true)"
IPINFO_JSON="$(cat "${PFX}_ipinfo" 2>/dev/null || true)"
IPAPI_JSON="$(cat "${PFX}_ipapi" 2>/dev/null || true)"
OPENAI_CODE="$(cat "${PFX}_openai" 2>/dev/null | tr -d ' \r\n' || true)"
CHATGPT_TRACE="$(cat "${PFX}_chatgpt" 2>/dev/null || true)"
CLAUDE_CODE="$(cat "${PFX}_claude" 2>/dev/null | tr -d ' \r\n' || true)"
GEMINI_CODE="$(cat "${PFX}_gemini" 2>/dev/null | tr -d ' \r\n' || true)"
NETFLIX_CODE="$(cat "${PFX}_netflix" 2>/dev/null | tr -d ' \r\n' || true)"
YOUTUBE_CODE="$(cat "${PFX}_youtube" 2>/dev/null | tr -d ' \r\n' || true)"
DISNEY_CODE="$(cat "${PFX}_disney" 2>/dev/null | tr -d ' \r\n' || true)"
rm -f "${PFX}_ippure" "${PFX}_ipinfo" "${PFX}_ipapi" "${PFX}_openai" "${PFX}_chatgpt" "${PFX}_claude" "${PFX}_gemini" "${PFX}_netflix" "${PFX}_youtube" "${PFX}_disney" 2>/dev/null || true
[ -z "$OPENAI_CODE" ] && OPENAI_CODE="000"
[ -z "$CLAUDE_CODE" ] && CLAUDE_CODE="000"
[ -z "$GEMINI_CODE" ] && GEMINI_CODE="000"
[ -z "$NETFLIX_CODE" ] && NETFLIX_CODE="000"
[ -z "$YOUTUBE_CODE" ] && YOUTUBE_CODE="000"
[ -z "$DISNEY_CODE" ] && DISNEY_CODE="000"

COUNTRY="$(jstr "$IPPURE_JSON" countryCode)"
[ -z "$COUNTRY" ] && COUNTRY="$(jstr "$IPINFO_JSON" country)"
[ -z "$COUNTRY" ] && COUNTRY="unknown"

ORG="$(jstr "$IPPURE_JSON" asOrganization)"
[ -z "$ORG" ] && ORG="$(jstr "$IPINFO_JSON" org)"
[ -z "$ORG" ] && ORG="unknown"

ASN_NUM="$(jnum "$IPPURE_JSON" asn)"
ASN=""
if [ -n "$ASN_NUM" ] && [ "$ASN_NUM" -gt 0 ] 2>/dev/null; then
  ASN="AS${ASN_NUM}"
else
  case "$ORG" in
    AS[0-9]*) ASN="$(printf '%s' "$ORG" | awk '{print $1}')" ;;
  esac
fi

FRAUD_SCORE="$(jnum "$IPPURE_JSON" fraudScore)"
[ -z "$FRAUD_SCORE" ] && FRAUD_SCORE="-1"

IS_RESIDENTIAL="$(jbool "$IPPURE_JSON" isResidential)"
[ -z "$IS_RESIDENTIAL" ] && IS_RESIDENTIAL="false"

IS_BROADCAST="$(jbool "$IPPURE_JSON" isBroadcast)"
[ -z "$IS_BROADCAST" ] && IS_BROADCAST="false"

IS_PROXY="$(jbool "$IPAPI_JSON" is_proxy)"
IS_DATACENTER="$(jbool "$IPAPI_JSON" is_datacenter)"

IP_TYPE_TAG="机房IP"
if [ "$IS_RESIDENTIAL" = "true" ]; then
  IP_TYPE_TAG="住宅原生"
elif [ "$IS_BROADCAST" = "true" ]; then
  IP_TYPE_TAG="广播IP"
else
  case "$(printf '%s' "$ORG" | tr '[:upper:]' '[:lower:]')" in
    *comcast*|*verizon*|*ntt*|*kddi*|*softbank*|*singtel*|*hkt*|*starhub*|*telecom*|*broadband*|*residential*)
      IP_TYPE_TAG="原生IP"
      ;;
    *)
      if [ "$IS_DATACENTER" = "false" ] && [ "$IS_PROXY" = "false" ]; then
        IP_TYPE_TAG="原生IP"
      fi
      ;;
  esac
fi

OPENAI_OK="false"
if [ "$OPENAI_CODE" = "401" ] || [ "$OPENAI_CODE" = "200" ] || printf '%s' "$CHATGPT_TRACE" | grep -q 'ip='; then
  OPENAI_OK="true"
fi
CLAUDE_OK="false"
if [ "$CLAUDE_CODE" = "200" ] || [ "$CLAUDE_CODE" = "302" ]; then
  CLAUDE_OK="true"
fi
GEMINI_OK="false"
if [ "$GEMINI_CODE" = "200" ] || [ "$GEMINI_CODE" = "302" ]; then
  GEMINI_OK="true"
fi
NETFLIX_OK="false"
if [ "$NETFLIX_CODE" = "200" ]; then
  NETFLIX_OK="true"
fi
YOUTUBE_OK="false"
if [ "$YOUTUBE_CODE" = "200" ] || [ "$YOUTUBE_CODE" = "302" ]; then
  YOUTUBE_OK="true"
fi
DISNEY_OK="false"
if [ "$DISNEY_CODE" = "200" ] || [ "$DISNEY_CODE" = "302" ]; then
  DISNEY_OK="true"
fi

AI_OK="false"
if [ "$OPENAI_OK" = "true" ] || [ "$CLAUDE_OK" = "true" ] || [ "$GEMINI_OK" = "true" ]; then
  AI_OK="true"
fi
STREAM_OK="false"
if [ "$NETFLIX_OK" = "true" ] || [ "$DISNEY_OK" = "true" ]; then
  STREAM_OK="true"
fi

UNLOCK_TAG="基础连通"
if [ "$AI_OK" = "true" ] && [ "$STREAM_OK" = "true" ]; then
  UNLOCK_TAG="AI+流媒体解锁"
elif [ "$AI_OK" = "true" ]; then
  UNLOCK_TAG="AI解锁"
elif [ "$STREAM_OK" = "true" ]; then
  UNLOCK_TAG="流媒体解锁"
fi

RISK_LEVEL=""
case "$FRAUD_SCORE" in
  ''|*[!0-9]*) ;;
  *)
    if [ "$FRAUD_SCORE" -ge 70 ]; then
      RISK_LEVEL="高风险"
    elif [ "$FRAUD_SCORE" -ge 30 ]; then
      RISK_LEVEL="中风险"
    else
      RISK_LEVEL="低风险"
    fi
    ;;
esac

SUMMARY="地区=${COUNTRY} · ${IP_TYPE_TAG} · 风险=${FRAUD_SCORE} · ${UNLOCK_TAG} (ChatGPT=${OPENAI_OK}, Claude=${CLAUDE_OK}, Gemini=${GEMINI_OK}, Netflix=${NETFLIX_OK}, YouTube=${YOUTUBE_OK}, Disney=${DISNEY_OK})"

if [ -n "${RH_OUTPUT_FILE:-}" ]; then
  cat > "$RH_OUTPUT_FILE" <<EOF
{
  "summary": "$(json_escape "$SUMMARY")",
  "data": {
    "country": "$(json_escape "$COUNTRY")",
    "asn": "$(json_escape "$ASN")",
    "org": "$(json_escape "$ORG")",
    "isp": "$(json_escape "$ORG")",
    "lineType": "$(json_escape "$IP_TYPE_TAG")",
    "fraudScore": ${FRAUD_SCORE},
    "riskLevel": "$(json_escape "$RISK_LEVEL")",
    "isResidential": ${IS_RESIDENTIAL},
    "isBroadcast": ${IS_BROADCAST},
    "ipTypeTag": "$(json_escape "$IP_TYPE_TAG")",
    "unlock": {
      "openai": ${OPENAI_OK},
      "chatgpt": ${OPENAI_OK},
      "claude": ${CLAUDE_OK},
      "gemini": ${GEMINI_OK},
      "netflix": ${NETFLIX_OK},
      "youtube": ${YOUTUBE_OK},
      "disney": ${DISNEY_OK}
    }
  },
  "effects": [
    {
      "type": "host.update_ip_quality",
      "payload": {
        "country": "$(json_escape "$COUNTRY")",
        "asn": "$(json_escape "$ASN")",
        "org": "$(json_escape "$ORG")",
        "fraudScore": ${FRAUD_SCORE},
        "isResidential": ${IS_RESIDENTIAL},
        "isBroadcast": ${IS_BROADCAST},
        "ipTypeTag": "$(json_escape "$IP_TYPE_TAG")",
        "openai": ${OPENAI_OK},
        "claude": ${CLAUDE_OK},
        "gemini": ${GEMINI_OK},
        "netflix": ${NETFLIX_OK},
        "youtube": ${YOUTUBE_OK},
        "disney": ${DISNEY_OK}
      }
    },
    {
      "type": "host.set_tags",
      "payload": {
        "ip_type": "$(json_escape "$IP_TYPE_TAG")",
        "ip_risk": "$(json_escape "$RISK_LEVEL")",
        "unlock": "$(json_escape "$UNLOCK_TAG")"
      }
    }
  ]
}
EOF
fi
printf '[02-ip-quality] %s\n' "$SUMMARY"
`

const script03DeployRun = `#!/usr/bin/env sh
# RouteHelm Step 03: Invoke bundled arrake0101/singbox-deploy (default AnyTLS+REALITY, optional VLESS / Hysteria2 self-signed TLS)
# Supports mainstream Linux hosts (Debian/Ubuntu/Rocky/CentOS/Arch/openSUSE/Alpine/OpenWrt), systemd/OpenRC/pidfile containers, and NAT port mapping.
# Zero plaintext secrets printed to stdout/stderr; secrets handed back strictly via $RH_SECRETS_FILE (0600).
set -eu

SCRIPT_DIR="$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)"
. "${SCRIPT_DIR}/lib/platform.sh"

PROTOCOLS_RAW="${RH_PARAM_PROTOCOLS:-}"
SB_VERSION="${RH_PARAM_SINGBOX_VERSION:-1.14.3}"
ANYTLS_PORT="${RH_PARAM_ANYTLS_PORT:-10443}"
VLESS_PORT="${RH_PARAM_VLESS_PORT:-11443}"
HY2_PORT="${RH_PARAM_HY2_PORT:-12443}"
ANYTLS_PUBLIC_PORT="${RH_PARAM_ANYTLS_PUBLIC_PORT:-0}"
VLESS_PUBLIC_PORT="${RH_PARAM_VLESS_PUBLIC_PORT:-0}"
HY2_PUBLIC_PORT="${RH_PARAM_HY2_PUBLIC_PORT:-0}"
REALITY_SERVER="${RH_PARAM_REALITY_SERVER:-www.apple.com}"
HY2_SNI="${RH_PARAM_HY2_SNI:-www.bing.com}"
PUBLIC_HOST="${RH_FACTS_PUBLIC_IP:-${RH_HOST_ADDR:-}}"
SB_CONFIG_PATH="${RH_PARAM_SINGBOX_CONFIG_PATH:-/etc/sing-box/config.json}"
SB_CONFIG_DIR="$(dirname "$SB_CONFIG_PATH")"

if [ -z "$ANYTLS_PORT" ] || [ "$ANYTLS_PORT" = "0" ]; then
  ANYTLS_PORT="0"
  ANYTLS_PUBLIC_PORT="0"
fi
if [ -z "$VLESS_PORT" ] || [ "$VLESS_PORT" = "0" ]; then
  VLESS_PORT="0"
  VLESS_PUBLIC_PORT="0"
fi
if [ -z "$HY2_PORT" ] || [ "$HY2_PORT" = "0" ]; then
  HY2_PORT="0"
  HY2_PUBLIC_PORT="0"
fi

if [ -z "$PROTOCOLS_RAW" ]; then
  if [ "$ANYTLS_PORT" = "0" ] && [ "$VLESS_PORT" != "0" ]; then
    PROTOCOLS_RAW="vless"
  else
    PROTOCOLS_RAW="anytls"
  fi
fi
sb_normalize_protocols "$PROTOCOLS_RAW"

CFG_ANYTLS_PORT="$ANYTLS_PORT"
if [ "$CFG_ANYTLS_PORT" = "0" ]; then CFG_ANYTLS_PORT="10443"; fi
CFG_VLESS_PORT="$VLESS_PORT"
if [ "$CFG_VLESS_PORT" = "0" ]; then CFG_VLESS_PORT="11443"; fi
CFG_HY2_PORT="$HY2_PORT"
if [ "$CFG_HY2_PORT" = "0" ]; then CFG_HY2_PORT="12443"; fi
if [ "$SB_HAS_ANYTLS" = true ] && [ "$SB_HAS_VLESS" = true ] && [ "$CFG_ANYTLS_PORT" = "$CFG_VLESS_PORT" ]; then
  CFG_VLESS_PORT=$((CFG_ANYTLS_PORT + 1))
fi

OUT_ANYTLS_PORT=0
OUT_ANYTLS_PUBLIC_PORT=0
if [ "$SB_HAS_ANYTLS" = true ]; then
  OUT_ANYTLS_PORT="$CFG_ANYTLS_PORT"
  if [ -z "$ANYTLS_PUBLIC_PORT" ] || [ "$ANYTLS_PUBLIC_PORT" = "0" ]; then
    OUT_ANYTLS_PUBLIC_PORT="$OUT_ANYTLS_PORT"
  else
    OUT_ANYTLS_PUBLIC_PORT="$ANYTLS_PUBLIC_PORT"
  fi
fi

OUT_VLESS_PORT=0
OUT_VLESS_PUBLIC_PORT=0
if [ "$SB_HAS_VLESS" = true ]; then
  OUT_VLESS_PORT="$CFG_VLESS_PORT"
  if [ -z "$VLESS_PUBLIC_PORT" ] || [ "$VLESS_PUBLIC_PORT" = "0" ]; then
    OUT_VLESS_PUBLIC_PORT="$OUT_VLESS_PORT"
  else
    OUT_VLESS_PUBLIC_PORT="$VLESS_PUBLIC_PORT"
  fi
fi

OUT_HY2_PORT=0
OUT_HY2_PUBLIC_PORT=0
if [ "$SB_HAS_HY2" = true ]; then
  OUT_HY2_PORT="$CFG_HY2_PORT"
  if [ -z "$HY2_PUBLIC_PORT" ] || [ "$HY2_PUBLIC_PORT" = "0" ]; then
    OUT_HY2_PUBLIC_PORT="$OUT_HY2_PORT"
  else
    OUT_HY2_PUBLIC_PORT="$HY2_PUBLIC_PORT"
  fi
fi

sed_escape() {
  printf '%s' "$1" | sed 's/[\\|&]/\\&/g'
}

json_escape() {
  printf '%s' "$1" | sed 's/\\/\\\\/g; s/"/\\"/g' | awk 'NR>1{printf "\\n"}{printf "%s", $0}' | tr '\r\t' '  '
}

read_cred_key() {
  awk -F= -v k="$1" '$1==k { sub(/^[^=]*=/, ""); print; exit }' "$2" 2>/dev/null || true
}

sb_detect_platform
SVC_MGR="$SB_SERVICE_RUNTIME"

# __RH_SNAPSHOT_HOOK__
if [ "$SB_CONFIG_PATH" = "/etc/sing-box/config.json" ]; then
  PROTOCOLS="$SB_PROTOCOLS" \
  ANYTLS_PORT="$CFG_ANYTLS_PORT" \
  VLESS_PORT="$CFG_VLESS_PORT" \
  HY2_PORT="$CFG_HY2_PORT" \
  REALITY_SERVER="$REALITY_SERVER" \
  HY2_SNI="$HY2_SNI" \
    sh "${SCRIPT_DIR}/install.sh"
else
  # Non-default config path (e.g. /usr/local/etc/sing-box/config.json): use singbox-deploy step scripts directly.
  sh "${SCRIPT_DIR}/scripts/01-inspect.sh"
  sh "${SCRIPT_DIR}/scripts/02-download-core.sh"
  sh "${SCRIPT_DIR}/scripts/03-install-core.sh"
  mkdir -p "$SB_CONFIG_DIR" /var/lib/sing-box /var/log/sing-box
  PROTOCOLS="$SB_PROTOCOLS" \
  CONFIG_DIR="$SB_CONFIG_DIR" \
  ANYTLS_PORT="$CFG_ANYTLS_PORT" \
  VLESS_PORT="$CFG_VLESS_PORT" \
  HY2_PORT="$CFG_HY2_PORT" \
  REALITY_SERVER="$REALITY_SERVER" \
  HY2_SNI="$HY2_SNI" \
    sh "${SCRIPT_DIR}/scripts/05-configure-server.sh"
  if [ "$SVC_MGR" = "systemd" ]; then
    sed "s|/etc/sing-box/config.json|$(sed_escape "$SB_CONFIG_PATH")|g" "${SCRIPT_DIR}/service/sing-box.service" > /etc/systemd/system/sing-box.service
    systemctl daemon-reload
    systemctl enable sing-box.service >/dev/null 2>&1 || true
    systemctl restart sing-box.service
  elif [ "$SVC_MGR" = "openrc" ]; then
    sed "s|/etc/sing-box/config.json|$(sed_escape "$SB_CONFIG_PATH")|g" "${SCRIPT_DIR}/service/sing-box.openrc-bg" > /etc/init.d/sing-box
    chmod 0755 /etc/init.d/sing-box
    rc-update add sing-box default >/dev/null 2>&1 || true
    rc-service sing-box restart
  else
    PID_FILE="/var/lib/sing-box/sing-box.pid"
    if [ -f "$PID_FILE" ]; then
      OLD_PID="$(cat "$PID_FILE" 2>/dev/null || true)"
      case "$OLD_PID" in
        ''|*[!0-9]*) ;;
        *)
          if [ "$(readlink "/proc/$OLD_PID/exe" 2>/dev/null || true)" = "$(readlink -f /usr/local/bin/sing-box 2>/dev/null || true)" ]; then
            kill "$OLD_PID" 2>/dev/null || true
            sleep 1
          fi
          ;;
      esac
      rm -f "$PID_FILE"
    fi
    nohup /usr/local/bin/sing-box run -c "$SB_CONFIG_PATH" -D /var/lib/sing-box </dev/null >>/var/log/sing-box/stdout.log 2>>/var/log/sing-box/stderr.log &
    printf '%s\n' "$!" > "$PID_FILE"
    sleep 1
  fi
fi

CONFIG_DIR="$SB_CONFIG_DIR" sh "${SCRIPT_DIR}/scripts/07-export-endpoints.sh" --redacted

CRED_FILE="${SB_CONFIG_DIR}/credentials.env"
ANYTLS_PASSWORD="$(read_cred_key ANYTLS_PASSWORD "$CRED_FILE")"
VLESS_UUID="$(read_cred_key VLESS_UUID "$CRED_FILE")"
HY2_PASSWORD="$(read_cred_key HY2_PASSWORD "$CRED_FILE")"
REALITY_PUBLIC_KEY="$(read_cred_key REALITY_PUBLIC_KEY "$CRED_FILE")"
REALITY_SHORT_ID="$(read_cred_key REALITY_SHORT_ID "$CRED_FILE")"
HY2_CERT_SHA256="$(read_cred_key HY2_CERT_SHA256 "$CRED_FILE")"
HY2_CERT_PEM=""
if [ "$SB_HAS_HY2" = true ] && [ -f "${SB_CONFIG_DIR}/certs/hy2.pem" ] && [ ! -L "${SB_CONFIG_DIR}/certs/hy2.pem" ]; then
  HY2_CERT_PEM="$(cat "${SB_CONFIG_DIR}/certs/hy2.pem")"
fi

# Persist NAT public port mapping annotations (without altering singbox-manual-v2 keys) so ProbeRemoteSingBox reuse stays aware of NAT ports.
if [ -f "$CRED_FILE" ] && [ ! -L "$CRED_FILE" ]; then
  awk '!/^(ANYTLS_PUBLIC_PORT|VLESS_PUBLIC_PORT|HY2_PUBLIC_PORT)=/' "$CRED_FILE" > "${CRED_FILE}.rh.tmp"
  cat >> "${CRED_FILE}.rh.tmp" <<EOF
ANYTLS_PUBLIC_PORT=${OUT_ANYTLS_PUBLIC_PORT}
VLESS_PUBLIC_PORT=${OUT_VLESS_PUBLIC_PORT}
HY2_PUBLIC_PORT=${OUT_HY2_PUBLIC_PORT}
EOF
  chmod 0600 "${CRED_FILE}.rh.tmp"
  mv "${CRED_FILE}.rh.tmp" "$CRED_FILE"
fi

# Zero-trust secret bridge: write ONLY active protocol secrets to 0600 $RH_SECRETS_FILE (pulled & wiped by Go).
if [ -n "${RH_SECRETS_FILE:-}" ]; then
  umask 077
  sec_lines=""
  if [ "$SB_HAS_ANYTLS" = true ] && [ -n "$ANYTLS_PASSWORD" ]; then
    sec_lines="  \"anytls_password\": \"$(json_escape "$ANYTLS_PASSWORD")\""
  fi
  if [ "$SB_HAS_VLESS" = true ] && [ -n "$VLESS_UUID" ]; then
    if [ -n "$sec_lines" ]; then sec_lines="${sec_lines},\n"; fi
    sec_lines="${sec_lines}  \"vless_uuid\": \"$(json_escape "$VLESS_UUID")\""
  fi
  if [ "$SB_HAS_HY2" = true ] && [ -n "$HY2_PASSWORD" ]; then
    if [ -n "$sec_lines" ]; then sec_lines="${sec_lines},\n"; fi
    sec_lines="${sec_lines}  \"hy2_password\": \"$(json_escape "$HY2_PASSWORD")\""
  fi
  printf '{\n%b\n}\n' "$sec_lines" > "$RH_SECRETS_FILE"
  chmod 0600 "$RH_SECRETS_FILE"
fi

# Public metadata ONLY to $RH_OUTPUT_FILE (never private_key / uuid / password).
if [ -n "${RH_OUTPUT_FILE:-}" ]; then
  SUMMARY_PARTS=""
  if [ "$SB_HAS_ANYTLS" = true ]; then
    SUMMARY_PARTS="AnyTLS:${OUT_ANYTLS_PORT}->${OUT_ANYTLS_PUBLIC_PORT}"
  fi
  if [ "$SB_HAS_VLESS" = true ]; then
    SUMMARY_PARTS="${SUMMARY_PARTS:+$SUMMARY_PARTS / }VLESS:${OUT_VLESS_PORT}->${OUT_VLESS_PUBLIC_PORT}"
  fi
  if [ "$SB_HAS_HY2" = true ]; then
    SUMMARY_PARTS="${SUMMARY_PARTS:+$SUMMARY_PARTS / }Hy2(UDP):${OUT_HY2_PORT}->${OUT_HY2_PUBLIC_PORT}"
  fi
  SUMMARY_TEXT="sing-box v${SB_VERSION} 已启动 (${SVC_MGR}, 0.0.0.0) · ${SUMMARY_PARTS}"
  cat > "$RH_OUTPUT_FILE" <<EOF
{
  "summary": "$(json_escape "$SUMMARY_TEXT")",
  "data": {
    "version": "$(json_escape "$SB_VERSION")",
    "protocols": "$(json_escape "$SB_PROTOCOLS")",
    "serviceManager": "$(json_escape "$SVC_MGR")",
    "configPath": "$(json_escape "$SB_CONFIG_PATH")",
    "listenAddr": "0.0.0.0",
    "publicHost": "$(json_escape "$PUBLIC_HOST")",
    "realityServer": "$(json_escape "$REALITY_SERVER")",
    "sni": "$(json_escape "$REALITY_SERVER")",
    "realityPublicKey": "$(json_escape "$REALITY_PUBLIC_KEY")",
    "shortId": "$(json_escape "$REALITY_SHORT_ID")",
    "anytlsPort": ${OUT_ANYTLS_PORT},
    "vlessPort": ${OUT_VLESS_PORT},
    "hy2Port": ${OUT_HY2_PORT},
    "anytlsPublicPort": ${OUT_ANYTLS_PUBLIC_PORT},
    "vlessPublicPort": ${OUT_VLESS_PUBLIC_PORT},
    "hy2PublicPort": ${OUT_HY2_PUBLIC_PORT},
    "hy2Sni": "$(json_escape "$HY2_SNI")",
    "hy2CertSha256": "$(json_escape "$HY2_CERT_SHA256")",
    "hy2CertPem": "$(json_escape "$HY2_CERT_PEM")",
    "portsListening": true
  }
}
EOF
fi
printf '[03-deploy-singbox] deployed sing-box %s (%s/%s, protocols=%s)\n' \
  "$SB_VERSION" "$SVC_MGR" "$SB_LIBC" "$SB_PROTOCOLS"
`

const script05InstallProbe = `#!/usr/bin/env sh
# RouteHelm Step 05: Install real upstream huilang-me/cfsm-agent (cf-probe v1.1.4+) & trigger CF-Server-Monitor heartbeat verification
# Uses real upstream cf-probe install (supports systemd, systemd --user, OpenRC, procd, and container nohup fallback natively).
# NEVER echoes API secret to stdout/stderr; gracefully marks 待装探针 when cfsm_panel_url is unconfigured.
set -eu

json_escape() {
  printf '%s' "$1" | sed 's/\\/\\\\/g; s/"/\\"/g' | tr '\n\r\t' '   '
}

PANEL_URL="${RH_PARAM_CFSM_PANEL_URL:-}"
SERVER_ID="${RH_PARAM_CFSM_SERVER_ID:-}"
AGENT_VER="${RH_PARAM_CFSM_AGENT_VERSION:-latest}"
HOST_NAME="${RH_HOST_NAME:-$(hostname 2>/dev/null || echo host)}"

# Explicit skip_if_unready when CF-Server-Monitor panel URL is not configured yet (zero silent fake pass!).
if [ -z "$PANEL_URL" ]; then
  if [ -n "${RH_OUTPUT_FILE:-}" ]; then
    cat > "$RH_OUTPUT_FILE" <<EOF
{
  "summary": "未配置 CF-Server-Monitor 面板地址，已跳过探针安装（标记 待装探针）",
  "data": {
    "skipped": true,
    "reason": "skip_if_unready",
    "probeTag": "待装探针"
  },
  "effects": [
    {
      "type": "host.set_tags",
      "payload": {
        "probe": "待装探针"
      }
    }
  ]
}
EOF
  fi
  printf '[05-install-probe] cfsm_panel_url unconfigured; marked 待装探针\n'
  exit 0
fi

# Strip trailing slash so update endpoint is strictly <panel>/update
PANEL_BASE="$(printf '%s' "$PANEL_URL" | sed 's:/*$::')"
UPDATE_URL="${PANEL_BASE}/update"

# Read API secret strictly from 0600 env/file without logging it
SECRET_VAL=""
if [ -n "${RH_PARAM_CFSM_API_SECRET_FILE:-}" ] && [ -f "$RH_PARAM_CFSM_API_SECRET_FILE" ]; then
  SECRET_VAL="$(cat "$RH_PARAM_CFSM_API_SECRET_FILE")"
  rm -f "$RH_PARAM_CFSM_API_SECRET_FILE"
elif [ -n "${RH_PARAM_CFSM_API_SECRET:-}" ]; then
  SECRET_VAL="$RH_PARAM_CFSM_API_SECRET"
fi

if [ -z "$SECRET_VAL" ]; then
  echo "cfsm_api_secret is required for cf-probe installation" >&2
  exit 1
fi

ARCH_RAW="$(uname -m 2>/dev/null || echo unknown)"
case "$ARCH_RAW" in
  x86_64|amd64) ARCH="amd64" ;;
  aarch64|arm64) ARCH="arm64" ;;
  armv7l|armv7) ARCH="armv7" ;;
  *) echo "unsupported arch for cf-probe: $ARCH_RAW" >&2; exit 1 ;;
esac

ASSET_NAME="cf-probe-linux-${ARCH}"
if [ "$AGENT_VER" = "latest" ] || [ -z "$AGENT_VER" ]; then
  BASE_REL_URL="https://github.com/huilang-me/cfsm-agent/releases/latest/download"
else
  BASE_REL_URL="https://github.com/huilang-me/cfsm-agent/releases/download/${AGENT_VER}"
fi
DL_URL="${BASE_REL_URL}/${ASSET_NAME}"
SUM_URL="${BASE_REL_URL}/checksums.txt"

TMP_DIR="$(mktemp -d /tmp/.rh-cfsm.XXXXXX)"
TMP_BIN="${TMP_DIR}/${ASSET_NAME}"
INSTALL_LOG="${TMP_DIR}/install.log"
trap 'rm -rf "$TMP_DIR"' EXIT INT TERM

if command -v curl >/dev/null 2>&1; then
  curl -fsSL --connect-timeout 10 -m 120 -o "$TMP_BIN" "$DL_URL"
  curl -fsSL --connect-timeout 6 -m 20 -o "${TMP_DIR}/checksums.txt" "$SUM_URL" 2>/dev/null || true
elif command -v wget >/dev/null 2>&1; then
  wget -qO "$TMP_BIN" -T 40 "$DL_URL"
  wget -qO "${TMP_DIR}/checksums.txt" -T 15 "$SUM_URL" 2>/dev/null || true
else
  echo "curl or wget is required to download cf-probe" >&2
  exit 1
fi

if [ ! -s "$TMP_BIN" ]; then
  echo "downloaded cf-probe binary is empty" >&2
  exit 1
fi

if [ -s "${TMP_DIR}/checksums.txt" ] && command -v sha256sum >/dev/null 2>&1; then
  EXP_SUM="$(awk -v a="$ASSET_NAME" '$2==a || $2==("./" a) {print $1; exit}' "${TMP_DIR}/checksums.txt" 2>/dev/null || true)"
  if [ -n "$EXP_SUM" ]; then
    GOT_SUM="$(sha256sum "$TMP_BIN" | awk '{print $1}')"
    if [ "$GOT_SUM" != "$EXP_SUM" ]; then
      echo "cf-probe SHA-256 mismatch: expected ${EXP_SUM}, got ${GOT_SUM}" >&2
      exit 1
    fi
  fi
fi
chmod 0755 "$TMP_BIN"

PID1_COMM="$(cat /proc/1/comm 2>/dev/null || true)"
SVC_MODE="nohup"
INSTALL_BIN="/usr/local/bin/cf-probe"
if [ "$(id -u)" -ne 0 ]; then
  SVC_MODE="systemd-user"
  INSTALL_BIN="${HOME}/.cf-probe/bin/cf-probe"
elif [ -d /run/systemd/system ] && command -v systemctl >/dev/null 2>&1 && { [ "$PID1_COMM" = "systemd" ] || systemctl is-system-running >/dev/null 2>&1; }; then
  SVC_MODE="systemd"
elif [ -d /run/openrc ] || command -v rc-service >/dev/null 2>&1; then
  SVC_MODE="openrc"
elif [ -f /etc/openwrt_release ]; then
  SVC_MODE="procd"
fi

# Detect panel migration: if cfsm_server_id is empty AND an existing config.conf points to a different
# WORKER_URL, explicitly pass -id="" so upstream cf-probe clears the stale SERVER_ID and runs Auto-Discovery.
RESET_STALE_ID="false"
if [ -z "$SERVER_ID" ]; then
  EXISTING_CONF=""
  if [ "$SVC_MODE" = "systemd-user" ] && [ -r "${HOME}/.cf-probe/config.conf" ]; then
    EXISTING_CONF="${HOME}/.cf-probe/config.conf"
  elif [ -r "/etc/config/cf-probe/config.conf" ]; then
    EXISTING_CONF="/etc/config/cf-probe/config.conf"
  elif [ -r "${HOME}/.cf-probe/config.conf" ]; then
    EXISTING_CONF="${HOME}/.cf-probe/config.conf"
  fi
  if [ -n "$EXISTING_CONF" ]; then
    OLD_WORKER_URL="$(awk -F= '/^[[:space:]]*WORKER_URL[[:space:]]*=/{sub(/^[^=]*=/, ""); gsub(/^[[:space:]"\047]+|[[:space:]"\047]+$/, ""); print; exit}' "$EXISTING_CONF" 2>/dev/null || true)"
    OLD_WORKER_URL="$(printf '%s' "$OLD_WORKER_URL" | sed 's:/*$::')"
    NEW_WORKER_URL="$(printf '%s' "$UPDATE_URL" | sed 's:/*$::')"
    if [ -n "$OLD_WORKER_URL" ] && [ "$OLD_WORKER_URL" != "$NEW_WORKER_URL" ]; then
      RESET_STALE_ID="true"
    fi
  fi
fi

# Execute real upstream cf-probe install (passes -id ONLY when explicit cfsm_server_id UUID is provided,
# or -id="" when migrating to a different panel URL; omitting -id otherwise preserves same-panel Auto-Discovery ID).
umask 077
INSTALL_RC=0
if [ -n "$SERVER_ID" ]; then
  "$TMP_BIN" install -url="$UPDATE_URL" -secret="$SECRET_VAL" -name="$HOST_NAME" -id="$SERVER_ID" </dev/null >"$INSTALL_LOG" 2>&1 || INSTALL_RC=$?
elif [ "$RESET_STALE_ID" = "true" ]; then
  "$TMP_BIN" install -url="$UPDATE_URL" -secret="$SECRET_VAL" -name="$HOST_NAME" -id="" </dev/null >"$INSTALL_LOG" 2>&1 || INSTALL_RC=$?
else
  "$TMP_BIN" install -url="$UPDATE_URL" -secret="$SECRET_VAL" -name="$HOST_NAME" </dev/null >"$INSTALL_LOG" 2>&1 || INSTALL_RC=$?
fi

if [ "$INSTALL_RC" -ne 0 ]; then
  echo "cf-probe install exited with code ${INSTALL_RC}" >&2
  grep -viE 'secret|token|auth|password' "$INSTALL_LOG" 2>/dev/null | tail -n 15 >&2 || true
  exit "$INSTALL_RC"
fi

# Verify daemon is running (container fallback if cf-probe install did not leave daemon active)
cfprobe_running() {
  if [ "$SVC_MODE" = "systemd" ] && systemctl is-active --quiet cf-probe 2>/dev/null; then
    return 0
  fi
  if [ "$SVC_MODE" = "systemd-user" ] && systemctl --user is-active --quiet cf-probe 2>/dev/null; then
    return 0
  fi
  if [ "$SVC_MODE" = "openrc" ] && rc-service cf-probe status >/dev/null 2>&1; then
    return 0
  fi
  if command -v pgrep >/dev/null 2>&1 && pgrep -x cf-probe >/dev/null 2>&1; then
    return 0
  fi
  grep -ql '^cf-probe$' /proc/[0-9]*/comm 2>/dev/null && return 0
  return 1
}

if ! cfprobe_running && [ -x "$INSTALL_BIN" ]; then
  nohup "$INSTALL_BIN" run </dev/null >/var/log/cf-probe.log 2>&1 &
  sleep 1
fi

RUNNING="false"
if cfprobe_running; then
  RUNNING="true"
fi

if [ -n "${RH_OUTPUT_FILE:-}" ]; then
  cat > "$RH_OUTPUT_FILE" <<EOF
{
  "summary": "cf-probe 已安装 (${SVC_MODE}, running=${RUNNING})，正在核验 CF-Server-Monitor 面板心跳",
  "data": {
    "panelUrl": "$(json_escape "$PANEL_BASE")",
    "serviceMode": "$(json_escape "$SVC_MODE")",
    "hostName": "$(json_escape "$HOST_NAME")",
    "serverId": "$(json_escape "$SERVER_ID")",
    "agentBinary": "$(json_escape "$INSTALL_BIN")",
    "running": ${RUNNING}
  },
  "effects": [
    {
      "type": "probe.verify_heartbeat",
      "payload": {
        "panelUrl": "$(json_escape "$PANEL_BASE")",
        "hostName": "$(json_escape "$HOST_NAME")",
        "hostId": "$(json_escape "$SERVER_ID")"
      }
    }
  ]
}
EOF
fi
printf '[05-install-probe] installed cf-probe (%s, running=%s) targeting %s\n' "$SVC_MODE" "$RUNNING" "$PANEL_BASE"
`

func buildNodeSpeedtestScheduledTemplateFiles(displayName string) (string, map[string][]byte) {
	name := strings.TrimSpace(displayName)
	if name == "" {
		name = "节点定时单飞测速"
	}
	flowYAML := fmt.Sprintf(`# RouteHelm Node Single-Flight Speedtest Flow (speed.skk.moe 1:1)
version: 2
name: %q
description: "按全局单飞网卡互斥队列执行 ProxyNode 节点测速：默认 Single 单线程、默认关闭上行省流、主机月流量 >= 85%% 自动熔断。"
origin: template
params:
  - name: mode
    label: "测速模式 (默认 Single 单线程)"
    type: select
    default: "single"
    options: ["single", "multi"]
  - name: target_group
    label: "测速公共源"
    type: select
    default: "cloudflare"
    options: ["cloudflare", "cachefly"]
  - name: upload
    label: "测量上行吞吐 (默认关闭省流)"
    type: bool
    default: false
  - name: quota_break_pct
    label: "主机月流量熔断百分比"
    type: int
    default: 85
steps:
  - id: 01-node-speedtest
    title: "节点单飞测速 (speed.skk.moe 1:1)"
    kind: app
    uses: app.speedtest
    timeout_sec: 900
    on_error: continue
    effects:
      - host.set_tags
      - artifact.emit
`, name)
	return flowYAML, map[string][]byte{}
}

