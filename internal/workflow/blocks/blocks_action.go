package blocks

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
	"unicode"

	"github.com/google/uuid"

	"routehelm/internal/netsec"
	"routehelm/internal/ssh"
	"routehelm/internal/vault"
)

var allowLoopbackHTTP atomic.Bool

// SetAllowLoopbackHTTPForTest toggles loopback HTTP access strictly for unit tests using httptest.NewServer.
func SetAllowLoopbackHTTPForTest(allow bool) {
	allowLoopbackHTTP.Store(allow)
}

func doSafeWorkflowHTTP(deps RuntimeDeps, req *http.Request, extraSensitiveHeaders []string) (*http.Response, error) {
	allowLoop := allowLoopbackHTTP.Load()
	if req == nil || req.URL == nil {
		return nil, fmt.Errorf("request URL cannot be empty")
	}
	if _, err := netsec.ValidatePublicURL(req.URL.String(), allowLoop); err != nil {
		return nil, err
	}
	if allowLoop && deps.HTTPClient() != nil {
		base := deps.HTTPClient()
		cloned := *base
		prevCheck := base.CheckRedirect
		cloned.CheckRedirect = func(r *http.Request, via []*http.Request) error {
			if len(via) >= 5 {
				return fmt.Errorf("stopped after 5 redirects")
			}
			if r.URL != nil {
				if _, err := netsec.ValidatePublicURL(r.URL.String(), true); err != nil {
					return err
				}
			}
			netsec.StripSensitiveHeadersOnRedirect(r, via, extraSensitiveHeaders)
			if prevCheck != nil {
				return prevCheck(r, via)
			}
			return nil
		}
		return cloned.Do(req)
	}
	client := netsec.NewSafeHTTPClient(30*time.Second, allowLoop, extraSensitiveHeaders, nil)
	defer client.CloseIdleConnections()
	return client.Do(req)
}

func (r *Registry) registerAction() {
	r.register(actionSSHExecBlock{})
	r.register(actionSFTPRenderBlock{})
	r.register(actionLinuxInitBlock{})
	r.register(actionProbeDeployBlock{})
	r.register(actionProtocolDeployBlock{})
	r.register(actionE2EVerifyBlock{})
	r.register(actionNotifyExportBlock{})
}

// A1: action.ssh_exec
type actionSSHExecBlock struct{}

func (actionSSHExecBlock) Meta() BlockMeta {
	return BlockMeta{
		Type:      "action.ssh_exec",
		Code:      "A1",
		Category:  "action",
		RiskBadge: "remote-write",
		TitleZH:   "执行 SSH 命令 / 自定义脚本",
		TitleEN:   "Execute SSH Command / Script",
		SummaryZH: "在远端主机执行带超时、重试与异常出口的 SSH 命令",
		SummaryEN: "Execute remote SSH command with timeout, retries & Error exit",
		Ports:     []string{"pass", "error"},
		ZeroWrite: false,
		DefaultParams: map[string]any{
			"command":  "uname -a",
			"mutating": true,
		},
		Fields: []BlockParamField{
			{Key: "command", LabelZH: "SSH 命令 / 脚本", LabelEN: "SSH Command", Kind: "textarea"},
			{Key: "mutating", LabelZH: "标记为写入操作", LabelEN: "Mark as Mutating", Kind: "boolean"},
		},
	}
}
func (actionSSHExecBlock) Validate(params map[string]any) error {
	if strings.TrimSpace(strParam(params, "command", "")) == "" {
		return fmt.Errorf("action.ssh_exec requires non-empty command")
	}
	return nil
}
func (actionSSHExecBlock) Execute(ctx context.Context, ec ExecContext, deps RuntimeDeps) (StepOutput, error) {
	interp, err := deps.InterpolateParams(ec.Params, ec.Vars)
	if err != nil {
		return StepOutput{Status: "error", OutPort: "error", Error: scrub(deps, err.Error()), ZeroWrite: true}, nil
	}
	cmd := strings.TrimSpace(strParam(interp, "command", ""))
	if cmd == "" {
		return StepOutput{Status: "error", OutPort: "error", Error: "command is empty", ZeroWrite: true}, nil
	}
	mut := boolParam(interp, "mutating", true)
	timeout := time.Duration(ec.TimeoutSec) * time.Second
	if timeout <= 0 {
		timeout = 30 * time.Second
	}
	res, err := deps.SSH().ExecCommand(ctx, ec.Host.ID, cmd, ssh.ExecOptions{
		Timeout:  timeout,
		Mutating: mut,
	})
	combined := scrub(deps, strings.TrimSpace(res.Stdout+"\n"+res.Stderr))
	if err != nil || res.ExitCode != 0 {
		errMsg := fmt.Sprintf("exit=%d", res.ExitCode)
		if err != nil {
			errMsg = scrub(deps, err.Error())
		} else if res.Stderr != "" {
			errMsg = scrub(deps, strings.TrimSpace(res.Stderr))
		}
		return StepOutput{
			Status:    "error",
			OutPort:   "error",
			Error:     errMsg,
			ZeroWrite: !mut,
			Output: map[string]any{
				"exitCode": res.ExitCode,
				"stdout":   scrub(deps, res.Stdout),
				"stderr":   scrub(deps, res.Stderr),
			},
			Logs: combined,
		}, nil
	}
	return StepOutput{
		Status:    "pass",
		OutPort:   "pass",
		ZeroWrite: !mut,
		Output: map[string]any{
			"exitCode": res.ExitCode,
			"stdout":   scrub(deps, res.Stdout),
			"stderr":   scrub(deps, res.Stderr),
		},
		Logs: combined,
	}, nil
}

// A2: action.sftp_render
type actionSFTPRenderBlock struct{}

func (actionSFTPRenderBlock) Meta() BlockMeta {
	return BlockMeta{
		Type:      "action.sftp_render",
		Code:      "A2",
		Category:  "action",
		RiskBadge: "remote-write",
		TitleZH:   "SFTP 上传与配置模板渲染",
		TitleEN:   "SFTP Upload & Template Render",
		SummaryZH: "渲染 {{ }} 变量后原子写入远端文件并自动保留 .bak 备份",
		SummaryEN: "Render {{ }} template and upload via SFTP with .bak backup",
		Ports:     []string{"pass", "error"},
		ZeroWrite: false,
		DefaultParams: map[string]any{
			"remotePath":   "/etc/sing-box/note.conf",
			"content":      "# host={{ host.name }}\n",
			"createBackup": true,
		},
		Fields: []BlockParamField{
			{Key: "remotePath", LabelZH: "远端文件路径", LabelEN: "Remote File Path", Kind: "text"},
			{Key: "content", LabelZH: "模板内容（支持 {{ }}）", LabelEN: "Template Content", Kind: "textarea"},
			{Key: "createBackup", LabelZH: "覆盖前创建 .bak 备份", LabelEN: "Create .bak Backup", Kind: "boolean"},
		},
	}
}
func (actionSFTPRenderBlock) Validate(params map[string]any) error {
	if strings.TrimSpace(strParam(params, "remotePath", "")) == "" {
		return fmt.Errorf("action.sftp_render requires remotePath")
	}
	return nil
}
func (actionSFTPRenderBlock) Execute(ctx context.Context, ec ExecContext, deps RuntimeDeps) (StepOutput, error) {
	// Strict pre-write interpolation so missing {{ var }} leaves remote FS completely untouched (T2-F17-04)
	interp, err := deps.InterpolateParams(ec.Params, ec.Vars)
	if err != nil {
		return StepOutput{Status: "error", OutPort: "error", Error: scrub(deps, err.Error()), ZeroWrite: true}, nil
	}
	remotePath := strings.TrimSpace(strParam(interp, "remotePath", ""))
	content := strParam(interp, "content", "")
	backup := boolParam(interp, "createBackup", true)
	if remotePath == "" {
		return StepOutput{Status: "error", OutPort: "error", Error: "remotePath cannot be empty", ZeroWrite: true}, nil
	}
	saveRes, err := deps.SSH().SaveTextFile(ctx, ec.Host.ID, remotePath, content, backup)
	if err != nil {
		return StepOutput{Status: "error", OutPort: "error", Error: scrub(deps, err.Error()), ZeroWrite: true}, nil
	}
	return StepOutput{
		Status:    "pass",
		OutPort:   "pass",
		ZeroWrite: false,
		Output: map[string]any{
			"path":       saveRes.Path,
			"backupPath": saveRes.BackupPath,
			"bytes":      saveRes.Bytes,
		},
		Logs: scrub(deps, fmt.Sprintf("action.sftp_render uploaded %s (%d bytes, bak=%q)", saveRes.Path, saveRes.Bytes, saveRes.BackupPath)),
	}, nil
}

// A3: action.linux_init
type actionLinuxInitBlock struct{}

func (actionLinuxInitBlock) Meta() BlockMeta {
	return BlockMeta{
		Type:      "action.linux_init",
		Code:      "A3",
		Category:  "action",
		RiskBadge: "remote-write",
		TitleZH:   "Linux 基础初始化（依赖/BBR/防火墙）",
		TitleEN:   "Linux Init & Hardening (Deps/BBR/Firewall)",
		SummaryZH: "自动适配 Debian/Alpine 与 KVM/LXC（LXC 自动安全跳过内核参数写入）",
		SummaryEN: "Adapt apt/apk, sudo/doas & BBR (safe LXC skip when sysctl is read-only)",
		Ports:     []string{"pass", "error"},
		ZeroWrite: false,
		DefaultParams: map[string]any{
			"enableBbr":      true,
			"enableFirewall": true,
			"allowPorts":     "22,443",
		},
		Fields: []BlockParamField{
			{Key: "enableBbr", LabelZH: "开启 BBR + fq 拥塞控制", LabelEN: "Enable BBR + fq", Kind: "boolean"},
			{Key: "enableFirewall", LabelZH: "配置防火墙与 SSH 加固", LabelEN: "Configure Firewall & SSH Hardening", Kind: "boolean"},
			{Key: "allowPorts", LabelZH: "放行端口", LabelEN: "Allowed Ports", Kind: "text"},
		},
	}
}
var rePortToken = regexp.MustCompile(`^(\d{1,5})(?::(\d{1,5}))?(?:/(?:tcp|udp))?$`)

func validateAllowPorts(raw string) ([]string, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return nil, fmt.Errorf("allowPorts cannot be empty")
	}
	if strings.ContainsAny(s, ";|&$`\r\n\x00'\"\\<>()") {
		return nil, fmt.Errorf("invalid characters in allowPorts %q", raw)
	}
	parts := strings.Split(s, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		tok := strings.TrimSpace(p)
		m := rePortToken.FindStringSubmatch(tok)
		if m == nil {
			return nil, fmt.Errorf("invalid port specification %q in allowPorts", tok)
		}
		p1, err := strconv.Atoi(m[1])
		if err != nil || p1 < 1 || p1 > 65535 {
			return nil, fmt.Errorf("port %q out of range [1..65535]", m[1])
		}
		if m[2] != "" {
			p2, err := strconv.Atoi(m[2])
			if err != nil || p2 < 1 || p2 > 65535 || p2 < p1 {
				return nil, fmt.Errorf("invalid port range %q", tok)
			}
		}
		out = append(out, tok)
	}
	return out, nil
}

func validateConfigPath(raw string) (string, error) {
	p := strings.TrimSpace(raw)
	if p == "" {
		return "", fmt.Errorf("configPath cannot be empty")
	}
	if strings.ContainsAny(p, ";|&$`\r\n\x00'\"\\<>()") {
		return "", fmt.Errorf("unsafe characters in configPath %q", raw)
	}
	return p, nil
}

func posixShellQuote(s string) string {
	return ssh.ShellQuote(s)
}

func (actionLinuxInitBlock) Validate(params map[string]any) error {
	if !boolParam(params, "enableFirewall", true) {
		return nil
	}
	raw := strParam(params, "allowPorts", "22,443")
	if strings.Contains(raw, "{{") {
		return nil
	}
	_, err := validateAllowPorts(raw)
	return err
}
func resolvePrivilegePrefix(ec ExecContext) string {
	priv := ""
	if fMap, ok := ec.Vars["画像"].(map[string]any); ok {
		priv = strings.ToLower(strings.TrimSpace(strParam(fMap, "privilegeCmd", "")))
	}
	if priv == "" && strings.TrimSpace(ec.Host.FactsJSON) != "" {
		var f struct {
			PrivilegeCmd string `json:"privilegeCmd"`
		}
		if json.Unmarshal([]byte(ec.Host.FactsJSON), &f) == nil {
			priv = strings.ToLower(strings.TrimSpace(f.PrivilegeCmd))
		}
	}
	if priv == "sudo" || priv == "doas" {
		return priv + " "
	}
	return ""
}

func splitPortProto(tok string) (portSpec, proto string) {
	t := strings.TrimSpace(tok)
	if strings.HasSuffix(t, "/udp") {
		return strings.TrimSuffix(t, "/udp"), "udp"
	}
	if strings.HasSuffix(t, "/tcp") {
		return strings.TrimSuffix(t, "/tcp"), "tcp"
	}
	return t, "tcp"
}

func ensureSSHPortAllowed(ports []string, sshPort int) []string {
	if sshPort <= 0 || sshPort > 65535 {
		return ports
	}
	sshPortStr := strconv.Itoa(sshPort)
	for _, p := range ports {
		spec, proto := splitPortProto(p)
		if proto == "tcp" && spec == sshPortStr {
			return ports
		}
	}
	return append([]string{sshPortStr + "/tcp"}, ports...)
}

func (actionLinuxInitBlock) Execute(ctx context.Context, ec ExecContext, deps RuntimeDeps) (StepOutput, error) {
	interp, err := deps.InterpolateParams(ec.Params, ec.Vars)
	if err != nil {
		return StepOutput{Status: "error", OutPort: "error", Error: scrub(deps, err.Error()), ZeroWrite: true}, err
	}
	enableBBR := boolParam(interp, "enableBbr", true)
	enableFW := boolParam(interp, "enableFirewall", true)
	allowPorts := strParam(interp, "allowPorts", "22,443")
	var validatedPorts []string
	if enableFW {
		var err error
		validatedPorts, err = validateAllowPorts(allowPorts)
		if err != nil {
			return StepOutput{Status: "error", OutPort: "error", Error: err.Error(), ZeroWrite: true}, err
		}
		// Always ensure the active SSH port is allowed so custom/NAT SSH ports are NEVER locked out!
		validatedPorts = ensureSSHPortAllowed(validatedPorts, ec.Host.Port)
	}

	virt := "kvm"
	osName := "Debian"
	priv := "root"
	if fMap, ok := ec.Vars["画像"].(map[string]any); ok {
		if v := strParam(fMap, "virt", ""); v != "" {
			virt = strings.ToLower(v)
		}
		if o := strParam(fMap, "os", ""); o != "" {
			osName = o
		}
		if p := strParam(fMap, "privilegeCmd", ""); p != "" {
			priv = p
		}
	}
	prefix := resolvePrivilegePrefix(ec)
	if prefix == "" && (priv == "sudo" || priv == "doas") {
		prefix = priv + " "
	}

	var logs []string
	osLow := strings.ToLower(osName)
	// Detect Alpine reliably via OS string, /etc/alpine-release, or apk (NEVER missing curl!)
	isAlpine := strings.Contains(osLow, "alpine")
	if !isAlpine {
		if res, err := deps.SSH().ExecCommand(ctx, ec.Host.ID, "test -f /etc/alpine-release || command -v apk", ssh.ExecOptions{Timeout: 10 * time.Second, Mutating: false}); err == nil && res.ExitCode == 0 {
			isAlpine = true
		}
	}
	isRHEL := !isAlpine && (strings.Contains(osLow, "centos") || strings.Contains(osLow, "rocky") ||
		strings.Contains(osLow, "alma") || strings.Contains(osLow, "fedora") ||
		strings.Contains(osLow, "rhel") || strings.Contains(osLow, "red hat") || strings.Contains(osLow, "oracle"))
	pkgMgr := "apt"
	if isAlpine {
		pkgMgr = "apk"
	} else if isRHEL {
		if res, err := deps.SSH().ExecCommand(ctx, ec.Host.ID, "command -v dnf", ssh.ExecOptions{Timeout: 10 * time.Second, Mutating: false}); err == nil && res.ExitCode == 0 {
			pkgMgr = "dnf"
		} else {
			pkgMgr = "yum"
		}
	}

	pkgCmd := prefix + "apt-get update -y"
	switch pkgMgr {
	case "apk":
		pkgCmd = prefix + "apk update"
	case "dnf":
		pkgCmd = prefix + "dnf makecache -y"
	case "yum":
		pkgCmd = prefix + "yum makecache -y"
	}
	pkgRes, err := deps.SSH().ExecCommand(ctx, ec.Host.ID, pkgCmd, ssh.ExecOptions{Timeout: 30 * time.Second, Mutating: true})
	if err != nil || pkgRes.ExitCode != 0 {
		return StepOutput{Status: "error", OutPort: "error", Error: fmt.Sprintf("pkg init failed: %v", err), Logs: pkgRes.Stderr}, nil
	}
	logs = append(logs, fmt.Sprintf("pkg=%q ok", pkgCmd))

	patchBlockedLXC := false
	bbrResult := "skipped"
	if enableBBR {
		// Use privilege prefix so non-root KVM hosts with sudo/doas are NOT falsely flagged as patch_blocked_lxc!
		wrRes, wrErr := deps.SSH().ExecCommand(ctx, ec.Host.ID, prefix+"test -w /proc/sys/net/ipv4/tcp_congestion_control", ssh.ExecOptions{Timeout: 10 * time.Second, Mutating: false})
		if wrErr != nil || wrRes.ExitCode != 0 || virt == "lxc" || virt == "openvz" {
			// Per nat-lxc-bbr SOP: record patch_blocked_lxc and do NOT crash subsequent steps!
			patchBlockedLXC = true
			bbrResult = "patch_blocked_lxc"
			logs = append(logs, "patch_blocked_lxc: /proc/sys/net/ipv4/tcp_congestion_control read-only in "+virt)
		} else {
			bbrCmd := fmt.Sprintf(
				"%ssysctl -w net.core.default_qdisc=fq && %ssysctl -w net.ipv4.tcp_congestion_control=bbr && printf 'net.core.default_qdisc=fq\\nnet.ipv4.tcp_congestion_control=bbr\\n' | %stee /etc/sysctl.d/99-routehelm-bbr.conf >/dev/null",
				prefix, prefix, prefix,
			)
			bbrRes, bbrErr := deps.SSH().ExecCommand(ctx, ec.Host.ID, bbrCmd, ssh.ExecOptions{Timeout: 10 * time.Second, Mutating: true})
			if bbrErr != nil || bbrRes.ExitCode != 0 {
				if virt == "lxc" || virt == "openvz" {
					patchBlockedLXC = true
					bbrResult = "patch_blocked_lxc"
					logs = append(logs, "patch_blocked_lxc: "+strings.TrimSpace(bbrRes.Stderr))
				} else {
					return StepOutput{Status: "error", OutPort: "error", Error: "bbr sysctl failed: " + bbrRes.Stderr, Logs: strings.Join(logs, "\n")}, nil
				}
			} else {
				bbrResult = "bbr+fq"
				logs = append(logs, "bbr=enabled (persisted /etc/sysctl.d/99-routehelm-bbr.conf)")
			}
		}
	}

	if enableFW {
		var fwCmds []string
		switch {
		case isAlpine:
			// Idempotent iptables rules per port/protocol (parse /tcp and /udp explicitly, check -C before -A)
			for _, p := range validatedPorts {
				spec, proto := splitPortProto(p)
				fwCmds = append(fwCmds, fmt.Sprintf(
					"(%siptables -C INPUT -p %s --dport %s -j ACCEPT 2>/dev/null || %siptables -A INPUT -p %s --dport %s -j ACCEPT)",
					prefix, proto, spec, prefix, proto, spec,
				))
			}
		case isRHEL:
			for _, p := range validatedPorts {
				spec, proto := splitPortProto(p)
				fwSpec := strings.ReplaceAll(spec, ":", "-")
				fwCmds = append(fwCmds, fmt.Sprintf("%sfirewall-cmd --permanent --add-port=%s/%s", prefix, fwSpec, proto))
			}
			fwCmds = append(fwCmds, prefix+"firewall-cmd --reload")
		default:
			// UFW accepts strictly ONE port argument per `ufw allow` invocation!
			for _, p := range validatedPorts {
				fwCmds = append(fwCmds, fmt.Sprintf("%sufw allow %s", prefix, p))
			}
		}
		fwCmd := strings.Join(fwCmds, " && ")
		fwRes, fwErr := deps.SSH().ExecCommand(ctx, ec.Host.ID, fwCmd, ssh.ExecOptions{Timeout: 15 * time.Second, Mutating: true})
		if fwErr != nil || fwRes.ExitCode != 0 {
			return StepOutput{Status: "error", OutPort: "error", Error: "firewall failed: " + fwRes.Stderr, Logs: strings.Join(logs, "\n")}, nil
		}
		logs = append(logs, fmt.Sprintf("firewall=%q ok", fwCmd))
	}

	return StepOutput{
		Status:    "pass",
		OutPort:   "pass",
		ZeroWrite: false,
		Output: map[string]any{
			"os":                osName,
			"virt":              virt,
			"privilegeCmd":      priv,
			"isAlpine":          isAlpine,
			"pkgManager":        pkgMgr,
			"allowedPorts":      validatedPorts,
			"bbrResult":         bbrResult,
			"patch_blocked_lxc": patchBlockedLXC,
			"firewallApplied":   enableFW,
		},
		Logs: scrub(deps, strings.Join(logs, "\n")),
	}, nil
}

// A4: action.probe_deploy
type actionProbeDeployBlock struct{}

func (actionProbeDeployBlock) Meta() BlockMeta {
	return BlockMeta{
		Type:      "action.probe_deploy",
		Code:      "A4",
		Category:  "action",
		RiskBadge: "remote-write",
		TitleZH:   "监控探针部署（默认禁用 WebSSH）",
		TitleEN:   "Deploy Probe Agent (WebSSH Disabled)",
		SummaryZH: "支持 Komari（强制 --disable-web-ssh）与 CFSM 单向上报，自动兼容 OpenRC",
		SummaryEN: "Deploy Komari (--disable-web-ssh) or CFSM one-way probe",
		Ports:     []string{"pass", "error"},
		ZeroWrite: false,
		DefaultParams: map[string]any{
			"driver":   "komari",
			"endpoint": "https://probe.example.internal",
		},
		Fields: []BlockParamField{
			{Key: "driver", LabelZH: "探针驱动", LabelEN: "Probe Driver", Kind: "select", Options: []string{"komari", "cfsm"}},
			{Key: "endpoint", LabelZH: "面板 Endpoint", LabelEN: "Panel Endpoint", Kind: "text"},
			{Key: "secretRef", LabelZH: "Vault Token 引用", LabelEN: "Vault Token Ref", Kind: "text", Placeholder: "vault://probe/..."},
			{Key: "token", LabelZH: "Token（测试兼容，日志将脱敏）", LabelEN: "Token (Redacted in Logs)", Kind: "text"},
		},
	}
}
func validateProbeEndpoint(raw string) (string, error) {
	ep := strings.TrimSpace(raw)
	if ep == "" {
		return "", fmt.Errorf("probe endpoint cannot be empty")
	}
	for _, r := range ep {
		if r < 0x20 || r == 0x7f || unicode.IsSpace(r) {
			return "", fmt.Errorf("invalid whitespace or control character in probe endpoint %q", raw)
		}
	}
	if strings.ContainsAny(ep, ";|&$`'\"\\<>()") {
		return "", fmt.Errorf("unsafe shell characters in probe endpoint %q", raw)
	}
	u, err := url.Parse(ep)
	if err != nil {
		return "", fmt.Errorf("invalid probe endpoint URL %q: %w", raw, err)
	}
	scheme := strings.ToLower(u.Scheme)
	if (scheme != "http" && scheme != "https") || u.Host == "" || u.Hostname() == "" {
		return "", fmt.Errorf("probe endpoint %q must be a valid http:// or https:// URL", raw)
	}
	return ep, nil
}

func validateProbeToken(raw string) error {
	for _, r := range raw {
		if r < 0x20 || r == 0x7f {
			return fmt.Errorf("probe token contains invalid control characters")
		}
	}
	return nil
}

func (actionProbeDeployBlock) Validate(params map[string]any) error {
	endpoint := strParam(params, "endpoint", "https://probe.example.internal")
	if !strings.Contains(endpoint, "{{") {
		if _, err := validateProbeEndpoint(endpoint); err != nil {
			return err
		}
	}
	token := strParam(params, "token", "")
	if token != "" && !strings.Contains(token, "{{") {
		if err := validateProbeToken(token); err != nil {
			return err
		}
	}
	return nil
}
func (actionProbeDeployBlock) Execute(ctx context.Context, ec ExecContext, deps RuntimeDeps) (StepOutput, error) {
	interp, err := deps.InterpolateParams(ec.Params, ec.Vars)
	if err != nil {
		return StepOutput{Status: "error", OutPort: "error", Error: scrub(deps, err.Error()), ZeroWrite: true}, err
	}
	driver := strings.ToLower(strParam(interp, "driver", "komari"))
	endpoint, err := validateProbeEndpoint(strParam(interp, "endpoint", "https://probe.example.internal"))
	if err != nil {
		return StepOutput{Status: "error", OutPort: "error", Error: scrub(deps, err.Error()), ZeroWrite: true}, err
	}
	secretRef := strings.TrimSpace(strParam(interp, "secretRef", ""))
	token := strParam(interp, "token", "")
	if token == "" && secretRef != "" {
		if !vault.HasScopePrefix(secretRef, vault.ScopeProbe, vault.ScopeScripts, vault.ScopeGeneric, vault.ScopeSecret, vault.ScopeAPI, vault.ScopeConnector) {
			return StepOutput{
				Status:    "error",
				OutPort:   "error",
				Error:     fmt.Sprintf("probe_deploy secretRef %q has disallowed vault scope", secretRef),
				ZeroWrite: true,
			}, nil
		}
		if deps.Vault() == nil {
			return StepOutput{Status: "error", OutPort: "error", Error: "vault is not initialized", ZeroWrite: true}, nil
		}
		payload, _, rerr := deps.Vault().Resolve(ctx, secretRef)
		if rerr != nil || strings.TrimSpace(payload.Secret) == "" {
			return StepOutput{
				Status:    "error",
				OutPort:   "error",
				Error:     scrub(deps, fmt.Sprintf("resolve probe secretRef %s failed: %v", secretRef, rerr)),
				ZeroWrite: true,
			}, nil
		}
		token = payload.Secret
	}
	if err := validateProbeToken(token); err != nil {
		return StepOutput{Status: "error", OutPort: "error", Error: scrub(deps, err.Error()), ZeroWrite: true}, err
	}
	privPrefix := resolvePrivilegePrefix(ec)

	// Detect Alpine/OpenRC vs systemd per komari-probe / cfsm-probe SOPs
	hasSystemctl := true
	if res, err := deps.SSH().ExecCommand(ctx, ec.Host.ID, "command -v systemctl", ssh.ExecOptions{Timeout: 10 * time.Second, Mutating: false}); err != nil || res.ExitCode != 0 {
		hasSystemctl = false
	}
	hasCurl := true
	if res, err := deps.SSH().ExecCommand(ctx, ec.Host.ID, "command -v curl", ssh.ExecOptions{Timeout: 10 * time.Second, Mutating: false}); err != nil || res.ExitCode != 0 {
		hasCurl = false
	}

	var installCmd string
	var verifyCmd string
	if driver == "cfsm" {
		fetchTool := "curl -sSL"
		if !hasCurl {
			fetchTool = "wget -qO-"
		}
		envPrefix := ""
		if token != "" {
			envPrefix = "CFSM_SECRET=" + posixShellQuote(token) + " "
		}
		// Pass secret via environment variable (not CLI argv) so it is not exposed in remote `ps`.
		installCmd = fmt.Sprintf("%s%s https://raw.githubusercontent.com/huilang-me/cfsm-agent/main/install.sh | %ssh -s -- install -url=%s -name=%s",
			envPrefix, fetchTool, privPrefix, posixShellQuote(endpoint), posixShellQuote(ec.Host.Name))
		if hasSystemctl {
			verifyCmd = privPrefix + "systemctl is-active cfsm-agent"
		} else {
			verifyCmd = privPrefix + "rc-service cfsm-agent status"
		}
	} else {
		// komari-probe SOP: mandatory --disable-web-ssh; pass token via KOMARI_TOKEN env (not CLI argv),
		// and daemonize via nohup with closed FDs so SSH never hangs 30s waiting on a foreground agent!
		tokenEnv := ""
		if token != "" {
			tokenEnv = "KOMARI_TOKEN=" + posixShellQuote(token) + " "
		}
		if !hasSystemctl {
			installCmd = fmt.Sprintf("rc_ulimit='-n 65535' %snohup %skomari-agent -e %s --disable-web-ssh >/var/log/komari-agent.log 2>&1 </dev/null &", tokenEnv, privPrefix, posixShellQuote(endpoint))
			verifyCmd = privPrefix + "rc-service komari-agent status"
		} else {
			installCmd = fmt.Sprintf("%snohup %skomari-agent -e %s --disable-web-ssh >/var/log/komari-agent.log 2>&1 </dev/null &", tokenEnv, privPrefix, posixShellQuote(endpoint))
			verifyCmd = privPrefix + "systemctl is-active komari-agent"
		}
	}

	res, err := deps.SSH().ExecCommand(ctx, ec.Host.ID, installCmd, ssh.ExecOptions{Timeout: 30 * time.Second, Mutating: true})
	if err != nil || res.ExitCode != 0 {
		return StepOutput{
			Status:  "error",
			OutPort: "error",
			Error:   scrub(deps, fmt.Sprintf("probe install failed: %v %s", err, res.Stderr)),
			Logs:    scrub(deps, res.Stdout+"\n"+res.Stderr),
		}, nil
	}
	verRes, verErr := deps.SSH().ExecCommand(ctx, ec.Host.ID, verifyCmd, ssh.ExecOptions{Timeout: 15 * time.Second, Mutating: false})
	if verErr != nil || verRes.ExitCode != 0 {
		return StepOutput{
			Status:  "error",
			OutPort: "error",
			Error:   scrub(deps, fmt.Sprintf("probe service check failed: %v %s", verErr, verRes.Stderr)),
			Logs:    scrub(deps, verRes.Stdout+"\n"+verRes.Stderr),
		}, nil
	}

	// Explicitly redact token in addition to Vault.ScrubText (T2-F17-05)
	logLine := fmt.Sprintf("action.probe_deploy driver=%s endpoint=%s disable_web_ssh=%v openrc=%v verify=%s",
		driver, endpoint, driver != "cfsm", !hasSystemctl, strings.TrimSpace(verRes.Stdout))
	if token != "" {
		logLine = strings.ReplaceAll(logLine, token, "[REDACTED]")
	}
	return StepOutput{
		Status:    "pass",
		OutPort:   "pass",
		ZeroWrite: false,
		Output: map[string]any{
			"driver":        driver,
			"endpoint":      endpoint,
			"disableWebSsh": driver != "cfsm",
			"openrc":        !hasSystemctl,
			"wgetFallback":  !hasCurl,
			"secretRef":     secretRef,
			"serviceStatus": strings.TrimSpace(verRes.Stdout),
		},
		Logs: scrub(deps, logLine),
	}, nil
}

// A5: action.protocol_deploy
type actionProtocolDeployBlock struct{}

func (actionProtocolDeployBlock) Meta() BlockMeta {
	return BlockMeta{
		Type:      "action.protocol_deploy",
		Code:      "A5",
		Category:  "action",
		RiskBadge: "remote-write",
		TitleZH:   "翻墙协议栈部署（sing-box）",
		TitleEN:   "Protocol Stack Deploy (sing-box)",
		SummaryZH: "校验 NAT 端口段与 AI 专线 SOP，备份 .prev 并执行 sing-box check",
		SummaryEN: "Validate SOP/NAT port range, backup .prev, sing-box check & restart",
		Ports:     []string{"pass", "error"},
		ZeroWrite: false,
		DefaultParams: map[string]any{
			"mode":       "direct",
			"listenPort": 443,
			"configPath": "/etc/sing-box/config.json",
		},
		Fields: []BlockParamField{
			{Key: "mode", LabelZH: "部署模式", LabelEN: "Deploy Mode", Kind: "select", Options: []string{"direct", "landing"}},
			{Key: "listenPort", LabelZH: "入站监听端口", LabelEN: "Inbound Listen Port", Kind: "number"},
			{Key: "configPath", LabelZH: "配置文件路径", LabelEN: "Config Path", Kind: "text"},
			{Key: "configJson", LabelZH: "Sing-Box JSON（可选）", LabelEN: "Sing-Box JSON Override", Kind: "textarea"},
		},
	}
}
func (actionProtocolDeployBlock) Validate(params map[string]any) error {
	raw := strParam(params, "configPath", "/etc/sing-box/config.json")
	if strings.Contains(raw, "{{") {
		return nil
	}
	_, err := validateConfigPath(raw)
	return err
}
func (actionProtocolDeployBlock) Execute(ctx context.Context, ec ExecContext, deps RuntimeDeps) (StepOutput, error) {
	interp, err := deps.InterpolateParams(ec.Params, ec.Vars)
	if err != nil {
		return StepOutput{Status: "error", OutPort: "error", Error: scrub(deps, err.Error()), ZeroWrite: true}, err
	}
	mode := strParam(interp, "mode", "direct")
	listenPort := intParam(interp, "listenPort", 443)
	configPath, err := validateConfigPath(strParam(interp, "configPath", "/etc/sing-box/config.json"))
	if err != nil {
		return StepOutput{Status: "error", OutPort: "error", Error: err.Error(), ZeroWrite: true}, err
	}
	rawConfig := strings.TrimSpace(strParam(interp, "configJson", ""))

	// Resolve port range from HostRecord or upstream HostFacts
	portRange := strings.TrimSpace(ec.Host.PortRange)
	netMode := strings.TrimSpace(ec.Host.NetworkMode)
	if fMap, ok := ec.Vars["画像"].(map[string]any); ok {
		if pr := strParam(fMap, "portRange", ""); pr != "" {
			portRange = pr
		}
		if nm := strParam(fMap, "networkMode", ""); nm != "" {
			netMode = nm
		}
	}

	hasCustomConfig := rawConfig != ""
	if rawConfig == "" {
		vlessUUID := uuid.NewString()
		rawConfig = fmt.Sprintf(`{
  "log": {"level": "info"},
  "inbounds": [{"type": "vless", "tag": "in-%s", "listen": "0.0.0.0", "listen_port": %d, "users": [{"uuid": "%s"}]}],
  "outbounds": [{"type": "direct", "tag": "direct"}]
}`, mode, listenPort, vlessUUID)
	}

	// Enforce singbox-shunt-webshare & nat-lxc-bbr SOPs BEFORE touching remote config (T2-F17-01)
	if err := validateSingBoxSOP(rawConfig, listenPort, hasCustomConfig, netMode, portRange); err != nil {
		return StepOutput{
			Status:    "error",
			OutPort:   "error",
			Error:     err.Error(),
			ZeroWrite: true,
			Output:    map[string]any{"sopRejected": true, "reason": err.Error()},
			Logs:      "SOP guard rejected config before remote write: " + err.Error(),
		}, nil
	}
	privPrefix := resolvePrivilegePrefix(ec)

	// Backup current config to .prev (T2-F18-03)
	prevPath := configPath + ".prev"
	if curPrev, err := deps.SSH().ReadTextPreview(ctx, ec.Host.ID, configPath, 256*1024); err == nil && !curPrev.IsBinary && curPrev.Content != "" {
		if _, berr := deps.SSH().SaveTextFile(ctx, ec.Host.ID, prevPath, curPrev.Content, false); berr != nil {
			return StepOutput{Status: "error", OutPort: "error", Error: "backup .prev failed: " + berr.Error()}, nil
		}
	}

	// Upload candidate config
	if _, err := deps.SSH().SaveTextFile(ctx, ec.Host.ID, configPath, rawConfig, false); err != nil {
		return StepOutput{Status: "error", OutPort: "error", Error: "upload config failed: " + err.Error()}, nil
	}

	// Run sing-box check before restart
	checkRes, checkErr := deps.SSH().ExecCommand(ctx, ec.Host.ID, privPrefix+"sing-box check -c "+posixShellQuote(configPath), ssh.ExecOptions{
		Timeout:  15 * time.Second,
		Mutating: false,
	})
	if checkErr != nil || checkRes.ExitCode != 0 {
		_ = restorePrevConfig(ctx, deps, ec.Host.ID, configPath, prevPath, privPrefix)
		return StepOutput{
			Status:  "error",
			OutPort: "error",
			Error:   "sing-box check failed (rolled back .prev): " + strings.TrimSpace(checkRes.Stderr),
			Output:  map[string]any{"rolledBack": true},
			Logs:    scrub(deps, checkRes.Stdout+"\n"+checkRes.Stderr),
		}, nil
	}

	// Restart service (systemd vs OpenRC)
	restartCmd := privPrefix + "systemctl restart sing-box"
	if res, err := deps.SSH().ExecCommand(ctx, ec.Host.ID, "command -v systemctl", ssh.ExecOptions{Timeout: 10 * time.Second, Mutating: false}); err != nil || res.ExitCode != 0 {
		restartCmd = privPrefix + "rc-service sing-box restart"
	}
	res, err := deps.SSH().ExecCommand(ctx, ec.Host.ID, restartCmd, ssh.ExecOptions{Timeout: 20 * time.Second, Mutating: true})
	if err != nil || res.ExitCode != 0 {
		return StepOutput{
			Status:  "error",
			OutPort: "error",
			Error:   scrub(deps, fmt.Sprintf("service restart failed: %v %s", err, res.Stderr)),
			Output: map[string]any{
				"configPath":     configPath,
				"prevPath":       prevPath,
				"proposedFixCmd": restartCmd,
			},
			Logs: scrub(deps, res.Stdout+"\n"+res.Stderr),
		}, nil
	}

	return StepOutput{
		Status:    "pass",
		OutPort:   "pass",
		ZeroWrite: false,
		Output: map[string]any{
			"mode":       mode,
			"listenPort": listenPort,
			"configPath": configPath,
			"prevPath":   prevPath,
			"check":      "passed",
		},
		Logs: fmt.Sprintf("action.protocol_deploy mode=%s port=%d sing-box check=passed restart=ok", mode, listenPort),
	}, nil
}

func validateSingBoxSOP(rawJSON string, listenPort int, hasCustomConfig bool, netMode, portRange string) error {
	var doc map[string]any
	if err := json.Unmarshal([]byte(rawJSON), &doc); err != nil {
		return fmt.Errorf("invalid sing-box JSON: %w", err)
	}
	// Check NAT port range: when custom configJson is provided, validate ONLY inbounds[].listen_port
	// so default listenPort=443 does not falsely reject valid custom NAT configs.
	if netMode == "nat" || portRange != "" {
		var ports []int
		if !hasCustomConfig && listenPort > 0 {
			ports = append(ports, listenPort)
		}
		if inbounds, ok := doc["inbounds"].([]any); ok {
			for _, ib := range inbounds {
				if m, ok := ib.(map[string]any); ok {
					if p, ok := m["listen_port"].(float64); ok && p > 0 {
						ports = append(ports, int(p))
					}
				}
			}
		}
		if len(ports) == 0 && listenPort > 0 {
			ports = append(ports, listenPort)
		}
		if minP, maxP, ok := parsePortRange(portRange); ok {
			for _, p := range ports {
				if p < minP || p > maxP {
					return fmt.Errorf("listen_port %d outside nat_port_range %s", p, portRange)
				}
			}
		}
	}

	// Check blind 127.0.0.1:40000 WARP blackhole & urltest/fallback inside AI 稳定专线
	hasNativeProxyOutbound := false
	if outbounds, ok := doc["outbounds"].([]any); ok {
		for _, ob := range outbounds {
			m, ok := ob.(map[string]any)
			if !ok {
				continue
			}
			tp := strings.ToLower(fmt.Sprintf("%v", m["type"]))
			tag := fmt.Sprintf("%v", m["tag"])
			if tp == "wireguard" || tp == "socks" || tp == "socks5" || tp == "http" {
				srv := fmt.Sprintf("%v", m["server"])
				portVal, _ := m["server_port"].(float64)
				if srv != "127.0.0.1" || int(portVal) != 40000 {
					hasNativeProxyOutbound = true
				}
			}
			if (strings.Contains(tag, "AI") || strings.Contains(tag, "ai_shunt")) && (tp == "urltest" || tp == "fallback") {
				return fmt.Errorf("SOP violation: urltest/fallback prohibited inside AI 稳定专线 (%s)", tag)
			}
		}
	}
	if strings.Contains(rawJSON, "127.0.0.1") && strings.Contains(rawJSON, "40000") && !hasNativeProxyOutbound {
		return fmt.Errorf("SOP violation: blind 127.0.0.1:40000 WARP blackhole without native outbound")
	}
	return nil
}

func parsePortRange(r string) (int, int, bool) {
	parts := strings.Split(strings.TrimSpace(r), "-")
	if len(parts) != 2 {
		return 0, 0, false
	}
	a, err1 := strconv.Atoi(strings.TrimSpace(parts[0]))
	b, err2 := strconv.Atoi(strings.TrimSpace(parts[1]))
	if err1 != nil || err2 != nil || a <= 0 || b < a {
		return 0, 0, false
	}
	return a, b, true
}

func restorePrevConfig(ctx context.Context, deps RuntimeDeps, hostID, configPath, prevPath, privPrefix string) bool {
	prev, err := deps.SSH().ReadTextPreview(ctx, hostID, prevPath, 256*1024)
	if err != nil || prev.Content == "" {
		return false
	}
	if _, werr := deps.SSH().SaveTextFile(ctx, hostID, configPath, prev.Content, false); werr != nil {
		return false
	}
	// Restart sing-box after restoring .prev so the rolled-back configuration is actually active!
	restartCmd := privPrefix + "systemctl restart sing-box"
	if res, rerr := deps.SSH().ExecCommand(ctx, hostID, "command -v systemctl", ssh.ExecOptions{Timeout: 10 * time.Second, Mutating: false}); rerr != nil || res.ExitCode != 0 {
		restartCmd = privPrefix + "rc-service sing-box restart"
	}
	_, _ = deps.SSH().ExecCommand(ctx, hostID, restartCmd, ssh.ExecOptions{Timeout: 15 * time.Second, Mutating: true})
	return true
}

// A6 (+2 sub-variant): action.e2e_verify
type actionE2EVerifyBlock struct{}

func (actionE2EVerifyBlock) Meta() BlockMeta {
	return BlockMeta{
		Type:         "action.e2e_verify",
		Code:         "A6",
		Category:     "action",
		RiskBadge:    "remote-write",
		TitleZH:      "物理网卡端到端真连验收（失败自动回滚）",
		TitleEN:      "E2E NIC Verify & Auto-Rollback",
		SummaryZH:    "探测进程/端口监听与远端可达性，失败立即恢复 .prev 快照",
		SummaryEN:    "Verify process, listening port & readback; auto-rollback .prev on fail",
		IsSubVariant: true,
		VariantOf:    "action.protocol_deploy",
		Ports:        []string{"pass", "error"},
		ZeroWrite:    false,
		DefaultParams: map[string]any{
			"configPath": "/etc/sing-box/config.json",
		},
		Fields: []BlockParamField{
			{Key: "configPath", LabelZH: "待回滚配置文件路径", LabelEN: "Config Path for Rollback", Kind: "text"},
			{Key: "e2eUrl", LabelZH: "HTTP 真连校验 URL（可选）", LabelEN: "HTTP E2E Verify URL", Kind: "text"},
		},
	}
}
func (actionE2EVerifyBlock) Validate(_ map[string]any) error { return nil }
func (actionE2EVerifyBlock) Execute(ctx context.Context, ec ExecContext, deps RuntimeDeps) (StepOutput, error) {
	interp, err := deps.InterpolateParams(ec.Params, ec.Vars)
	if err != nil {
		return StepOutput{Status: "error", OutPort: "error", Error: scrub(deps, err.Error()), ZeroWrite: true}, err
	}
	configPath := strParam(interp, "configPath", "/etc/sing-box/config.json")
	prevPath := configPath + ".prev"
	e2eURL := strings.TrimSpace(strParam(interp, "e2eUrl", ""))

	failReason := ""
	ssRes, ssErr := deps.SSH().ExecCommand(ctx, ec.Host.ID, "ss -tulnp", ssh.ExecOptions{Timeout: 10 * time.Second, Mutating: false})
	if ssErr != nil || ssRes.ExitCode != 0 {
		failReason = "port listener probe failed"
	}
	if failReason == "" {
		pgRes, pgErr := deps.SSH().ExecCommand(ctx, ec.Host.ID, "pgrep sing-box", ssh.ExecOptions{Timeout: 10 * time.Second, Mutating: false})
		if pgErr != nil || pgRes.ExitCode != 0 {
			failReason = "process sing-box not running"
		}
	}
	if failReason == "" && e2eURL != "" && deps.HTTPClient() != nil {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, e2eURL, nil)
		if err != nil {
			failReason = scrub(deps, err.Error())
		} else if resp, derr := doSafeWorkflowHTTP(deps, req, nil); derr != nil {
			failReason = scrub(deps, derr.Error())
		} else {
			_ = resp.Body.Close()
			if resp.StatusCode >= 400 {
				failReason = fmt.Sprintf("e2e HTTP %d", resp.StatusCode)
			}
		}
	}

	if failReason != "" {
		failReason = scrub(deps, failReason)
		rolledBack := restorePrevConfig(ctx, deps, ec.Host.ID, configPath, prevPath, resolvePrivilegePrefix(ec))
		return StepOutput{
			Status:    "error",
			OutPort:   "error",
			Error:     failReason,
			ZeroWrite: !rolledBack,
			Output: map[string]any{
				"verified":   false,
				"rolledBack": rolledBack,
				"status":     "ROLLED_BACK",
				"reason":     failReason,
			},
			Logs: scrub(deps, fmt.Sprintf("action.e2e_verify FAILED (%s); rolledBack=%v -> ROLLED_BACK", failReason, rolledBack)),
		}, nil
	}

	return StepOutput{
		Status:    "pass",
		OutPort:   "pass",
		ZeroWrite: true,
		Output: map[string]any{
			"verified":   true,
			"rolledBack": false,
			"listeners":  strings.TrimSpace(ssRes.Stdout),
		},
		Logs: fmt.Sprintf("action.e2e_verify PASS host=%s", ec.Host.ID),
	}, nil
}

// A7 (+2 sub-variant): action.notify_export
type actionNotifyExportBlock struct{}

func (actionNotifyExportBlock) Meta() BlockMeta {
	return BlockMeta{
		Type:         "action.notify_export",
		Code:         "A7",
		Category:     "action",
		RiskBadge:    "remote-write",
		TitleZH:      "通知与产物导出",
		TitleEN:      "Notify & Artifact Export",
		SummaryZH:    "生成 Desktop/Mobile 双端产物（Mobile 自动精简规则）并支持 SHA-256 远端回读校验",
		SummaryEN:    "Export Desktop/Mobile artifacts, verify SHA-256 readback & notify",
		IsSubVariant: true,
		VariantOf:    "action.sftp_render",
		Ports:        []string{"pass", "error"},
		ZeroWrite:    false,
		DefaultParams: map[string]any{
			"targetClient": "desktop",
			"publishMode":  "local_http",
		},
		Fields: []BlockParamField{
			{Key: "targetClient", LabelZH: "产物端类型", LabelEN: "Target Client", Kind: "select", Options: []string{"desktop", "mobile"}},
			{Key: "publishMode", LabelZH: "发布方式", LabelEN: "Publish Mode", Kind: "select", Options: []string{"local_http", "ssh_caddy", "ssh_nginx", "cloudflare_r2"}},
			{Key: "remotePath", LabelZH: "远端发布路径（可选）", LabelEN: "Remote Publish Path", Kind: "text"},
			{Key: "publishUrl", LabelZH: "公开回读校验 URL（可选）", LabelEN: "Public Readback URL", Kind: "text"},
			{Key: "r2Endpoint", LabelZH: "R2 S3 对象端点 URL（可选）", LabelEN: "R2 S3 Object Endpoint URL", Kind: "text"},
			{Key: "r2SecretRef", LabelZH: "R2 Vault 凭据句柄（可选）", LabelEN: "R2 Vault Secret Ref", Kind: "text"},
			{Key: "message", LabelZH: "通知消息", LabelEN: "Notification Message", Kind: "text"},
		},
	}
}
func (actionNotifyExportBlock) Validate(_ map[string]any) error { return nil }
func (actionNotifyExportBlock) Execute(ctx context.Context, ec ExecContext, deps RuntimeDeps) (StepOutput, error) {
	interp, err := deps.InterpolateParams(ec.Params, ec.Vars)
	if err != nil {
		return StepOutput{Status: "error", OutPort: "error", Error: scrub(deps, err.Error()), ZeroWrite: true}, err
	}
	clientType := strings.ToLower(strParam(interp, "targetClient", "desktop"))
	publishMode := strParam(interp, "publishMode", "local_http")
	remotePath := strings.TrimSpace(strParam(interp, "remotePath", ""))
	publishURL := strings.TrimSpace(strParam(interp, "publishUrl", ""))
	r2Endpoint := strings.TrimSpace(strParam(interp, "r2Endpoint", ""))
	r2SecretRef := strings.TrimSpace(strParam(interp, "r2SecretRef", ""))
	msg := strParam(interp, "message", fmt.Sprintf("Workflow %s completed on %s", ec.WorkflowName, ec.Host.Name))

	// Build real subscription & audit artifact from actual upstream deploy/audit/probe outputs
	// while enforcing singbox-shunt-webshare Desktop vs Mobile constraints (mobile <= 10 rule-sets, no process matching).
	ruleSets := []string{"geosite-cn", "geoip-cn", "geosite-openai", "geosite-anthropic", "geosite-google", "geosite-netflix", "geosite-youtube", "geosite-disney", "geosite-geolocation-!cn", "geosite-private"}
	if clientType != "mobile" {
		ruleSets = append(ruleSets, "geosite-category-ads-all", "geosite-github")
	}
	upstreamSummary := map[string]any{}
	for _, key := range []string{"画像", "延迟", "欺诈", "解锁", "路由", "测速"} {
		if m, ok := ec.Vars[key]; ok {
			upstreamSummary[key] = m
		}
	}
	if len(ec.UpstreamOutputs) > 0 {
		stepsOut := make(map[string]any, len(ec.UpstreamOutputs))
		for nodeID, outMap := range ec.UpstreamOutputs {
			stepsOut[nodeID] = outMap
		}
		upstreamSummary["steps"] = stepsOut
	}
	if deps.Vault() != nil {
		if scrubbed, ok := deps.Vault().ScrubAny(upstreamSummary).(map[string]any); ok {
			upstreamSummary = scrubbed
		}
	}
	artifact := map[string]any{
		"workflowId":        ec.WorkflowID,
		"workflowName":      ec.WorkflowName,
		"hostId":            ec.Host.ID,
		"host":              ec.Host.Name,
		"hostAddress":       ec.Host.Host,
		"hostPort":          ec.Host.Port,
		"networkMode":       ec.Host.NetworkMode,
		"client":            clientType,
		"generatedAt":       time.Now().UTC().Format(time.RFC3339),
		"message":           scrub(deps, msg),
		"find-process-mode": "strict",
		"rule_set":          ruleSets,
		"upstream":          upstreamSummary,
	}
	if clientType == "mobile" {
		delete(artifact, "find-process-mode")
		delete(artifact, "process_name")
		if len(ruleSets) > 10 {
			artifact["rule_set"] = ruleSets[:10]
		}
	}
	artBytes, _ := json.MarshalIndent(artifact, "", "  ")
	sum := sha256.Sum256(artBytes)
	localSHA := hex.EncodeToString(sum[:])

	zeroWrite := true
	r2Uploaded := false
	switch publishMode {
	case "local_http":
		// Local export artifact only; no remote host mutation.
	case "ssh_caddy", "ssh_nginx":
		if remotePath != "" {
			if _, err := deps.SSH().SaveTextFile(ctx, ec.Host.ID, remotePath, string(artBytes), true); err != nil {
				return StepOutput{Status: "error", OutPort: "error", Error: scrub(deps, err.Error()), ZeroWrite: true}, nil
			}
			zeroWrite = false
		}
	case "cloudflare_r2":
		if r2Endpoint == "" || r2SecretRef == "" {
			return StepOutput{
				Status:    "error",
				OutPort:   "error",
				Error:     "cloudflare_r2 requires r2Endpoint and r2SecretRef",
				ZeroWrite: true,
			}, nil
		}
		if !vault.HasScopePrefix(r2SecretRef, vault.ScopeGeneric, vault.ScopeSecret, vault.ScopeAPI, vault.ScopeConnector, vault.ScopeScripts) {
			return StepOutput{
				Status:    "error",
				OutPort:   "error",
				Error:     fmt.Sprintf("r2SecretRef %q has disallowed vault scope (ssh/providers/ephemeral forbidden)", r2SecretRef),
				ZeroWrite: true,
			}, nil
		}
		if deps.Vault() == nil || deps.HTTPClient() == nil {
			return StepOutput{
				Status:    "error",
				OutPort:   "error",
				Error:     "cloudflare_r2 requires vault and http client dependencies",
				ZeroWrite: true,
			}, nil
		}
		payload, _, err := deps.Vault().Resolve(ctx, r2SecretRef)
		if err != nil {
			return StepOutput{
				Status:    "error",
				OutPort:   "error",
				Error:     scrub(deps, fmt.Sprintf("resolve r2SecretRef failed: %v", err)),
				ZeroWrite: true,
			}, nil
		}
		accessKey := strings.TrimSpace(payload.Username)
		secretKey := strings.TrimSpace(payload.Secret)
		if accessKey == "" && strings.Contains(secretKey, ":") {
			accessKey, secretKey, _ = strings.Cut(secretKey, ":")
			accessKey = strings.TrimSpace(accessKey)
			secretKey = strings.TrimSpace(secretKey)
		}
		if accessKey == "" || secretKey == "" {
			return StepOutput{
				Status:    "error",
				OutPort:   "error",
				Error:     "r2SecretRef missing accessKey (username) or secretKey (secret)",
				ZeroWrite: true,
			}, nil
		}
		redactR2 := func(s string) string {
			out := s
			if accessKey != "" {
				out = strings.ReplaceAll(out, accessKey, "[REDACTED]")
			}
			if secretKey != "" {
				out = strings.ReplaceAll(out, secretKey, "[REDACTED]")
			}
			return scrub(deps, out)
		}
		targetURL, err := buildR2ObjectURL(r2Endpoint, remotePath)
		if err != nil {
			return StepOutput{
				Status:    "error",
				OutPort:   "error",
				Error:     redactR2(err.Error()),
				ZeroWrite: true,
			}, nil
		}
		req, err := signS3PutSigV4(ctx, targetURL, artBytes, localSHA, accessKey, secretKey, "auto", time.Now().UTC())
		if err != nil {
			return StepOutput{
				Status:    "error",
				OutPort:   "error",
				Error:     redactR2(err.Error()),
				ZeroWrite: true,
			}, nil
		}
		resp, err := doSafeWorkflowHTTP(deps, req, []string{"Authorization", "X-Amz-Date", "X-Amz-Content-Sha256"})
		if err != nil {
			return StepOutput{
				Status:    "error",
				OutPort:   "error",
				Error:     redactR2(err.Error()),
				ZeroWrite: true,
			}, nil
		}
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 64*1024))
		_ = resp.Body.Close()
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			return StepOutput{
				Status:    "error",
				OutPort:   "error",
				Error:     redactR2(fmt.Sprintf("cloudflare_r2 PUT HTTP %d", resp.StatusCode)),
				ZeroWrite: true,
			}, nil
		}
		zeroWrite = false
		r2Uploaded = true
	default:
		return StepOutput{
			Status:    "error",
			OutPort:   "error",
			Error:     fmt.Sprintf("unsupported publishMode %q", publishMode),
			ZeroWrite: true,
		}, nil
	}

	readbackVerified := false
	if publishURL != "" && deps.HTTPClient() != nil {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, publishURL, nil)
		if err != nil {
			return StepOutput{Status: "error", OutPort: "error", Error: scrub(deps, err.Error()), ZeroWrite: zeroWrite}, nil
		}
		resp, err := doSafeWorkflowHTTP(deps, req, nil)
		if err != nil {
			return StepOutput{Status: "error", OutPort: "error", Error: scrub(deps, err.Error()), ZeroWrite: zeroWrite}, nil
		}
		gotBytes, _ := io.ReadAll(io.LimitReader(resp.Body, 2*1024*1024))
		_ = resp.Body.Close()
		if resp.StatusCode >= 400 {
			return StepOutput{Status: "error", OutPort: "error", Error: fmt.Sprintf("readback HTTP %d", resp.StatusCode), ZeroWrite: zeroWrite}, nil
		}
		gotSum := sha256.Sum256(gotBytes)
		gotSHA := hex.EncodeToString(gotSum[:])
		if gotSHA != localSHA {
			return StepOutput{
				Status:    "error",
				OutPort:   "error",
				Error:     fmt.Sprintf("SHA-256 readback mismatch: local=%s remote=%s", localSHA, gotSHA),
				ZeroWrite: zeroWrite,
			}, nil
		}
		readbackVerified = true
	}

	cleanMsg := scrub(deps, msg)
	deps.Log("workflow", "info", "workflow.notify", cleanMsg, map[string]any{
		"workflowId": ec.WorkflowID,
		"hostId":     ec.Host.ID,
		"sha256":     localSHA,
	})
	deps.Emit("workflow:notification", map[string]any{
		"workflowId": ec.WorkflowID,
		"runId":      ec.RunID,
		"hostId":     ec.Host.ID,
		"message":    cleanMsg,
		"sha256":     localSHA,
	})

	return StepOutput{
		Status:    "pass",
		OutPort:   "pass",
		ZeroWrite: zeroWrite,
		Output: map[string]any{
			"client":           clientType,
			"publishMode":      publishMode,
			"sha256":           localSHA,
			"readbackVerified": readbackVerified,
			"r2Uploaded":       r2Uploaded,
			"artifact":         artifact,
			"message":          cleanMsg,
		},
		Logs: fmt.Sprintf("action.notify_export client=%s mode=%s sha256=%s readback=%v", clientType, publishMode, localSHA[:12], readbackVerified),
	}, nil
}

func buildR2ObjectURL(endpoint, remotePath string) (string, error) {
	u, err := url.Parse(strings.TrimSpace(endpoint))
	if err != nil {
		return "", fmt.Errorf("invalid r2Endpoint: %w", err)
	}
	scheme := strings.ToLower(u.Scheme)
	if (scheme != "http" && scheme != "https") || u.Host == "" {
		return "", fmt.Errorf("invalid r2Endpoint: must be http(s) URL with host")
	}
	objPath := strings.TrimPrefix(strings.TrimSpace(remotePath), "/")
	if objPath != "" {
		base := strings.TrimRight(u.Path, "/")
		if base == "" {
			u.Path = "/" + objPath
		} else if !strings.HasSuffix(base, "/"+objPath) {
			u.Path = base + "/" + objPath
		}
	}
	if u.Path == "" {
		u.Path = "/"
	}
	return u.String(), nil
}

func hmacSHA256(key []byte, data string) []byte {
	mac := hmac.New(sha256.New, key)
	_, _ = mac.Write([]byte(data))
	return mac.Sum(nil)
}

func signS3PutSigV4(ctx context.Context, targetURL string, body []byte, payloadSHA256, accessKey, secretKey, region string, now time.Time) (*http.Request, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPut, targetURL, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	if region == "" {
		region = "auto"
	}
	const service = "s3"
	amzDate := now.UTC().Format("20060102T150405Z")
	dateStamp := now.UTC().Format("20060102")

	hostHeader := req.URL.Host
	canonicalURI := req.URL.EscapedPath()
	if canonicalURI == "" {
		canonicalURI = "/"
	}
	q := req.URL.Query()
	qKeys := make([]string, 0, len(q))
	for k := range q {
		qKeys = append(qKeys, k)
	}
	sort.Strings(qKeys)
	qParts := make([]string, 0, len(qKeys))
	for _, k := range qKeys {
		vals := append([]string(nil), q[k]...)
		sort.Strings(vals)
		for _, v := range vals {
			qParts = append(qParts, url.QueryEscape(k)+"="+url.QueryEscape(v))
		}
	}
	canonicalQuery := strings.Join(qParts, "&")

	canonicalHeaders := fmt.Sprintf("host:%s\nx-amz-content-sha256:%s\nx-amz-date:%s\n", hostHeader, payloadSHA256, amzDate)
	const signedHeaders = "host;x-amz-content-sha256;x-amz-date"
	canonicalRequest := strings.Join([]string{
		http.MethodPut,
		canonicalURI,
		canonicalQuery,
		canonicalHeaders,
		signedHeaders,
		payloadSHA256,
	}, "\n")

	crSum := sha256.Sum256([]byte(canonicalRequest))
	credentialScope := fmt.Sprintf("%s/%s/%s/aws4_request", dateStamp, region, service)
	stringToSign := strings.Join([]string{
		"AWS4-HMAC-SHA256",
		amzDate,
		credentialScope,
		hex.EncodeToString(crSum[:]),
	}, "\n")

	kDate := hmacSHA256([]byte("AWS4"+secretKey), dateStamp)
	kRegion := hmacSHA256(kDate, region)
	kService := hmacSHA256(kRegion, service)
	kSigning := hmacSHA256(kService, "aws4_request")
	signature := hex.EncodeToString(hmacSHA256(kSigning, stringToSign))

	authHeader := fmt.Sprintf("AWS4-HMAC-SHA256 Credential=%s/%s, SignedHeaders=%s, Signature=%s",
		accessKey, credentialScope, signedHeaders, signature)

	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("x-amz-content-sha256", payloadSHA256)
	req.Header.Set("x-amz-date", amzDate)
	req.Header.Set("Authorization", authHeader)
	return req, nil
}
