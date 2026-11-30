package blocks

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"routehelm/internal/agent"
	"routehelm/internal/ssh"
)

var allowLoopbackHTTP atomic.Bool

// SetAllowLoopbackHTTPForTest toggles loopback HTTP access strictly for unit tests using httptest.NewServer.
func SetAllowLoopbackHTTPForTest(allow bool) {
	allowLoopbackHTTP.Store(allow)
}

// AllowLoopbackHTTPForTest reports whether the test-only loopback HTTP toggle is enabled.
func AllowLoopbackHTTPForTest() bool {
	return allowLoopbackHTTP.Load()
}

// ============================================================
// 3. connector.http — External Service HTTP Connector Node
// ============================================================

type connectorHTTPBlock struct{}

func (connectorHTTPBlock) Meta() BlockMeta {
	defCfg := map[string]any{
		"connectorId":     "",
		"method":          "GET",
		"path":            "/",
		"query":           map[string]any{},
		"headers":         map[string]any{},
		"body":            "",
		"extractJsonPath": "",
		"timeoutSec":      30,
	}
	return BlockMeta{
		Type:          "connector.http",
		Code:          "API-HTTP",
		Category:      "remote",
		Target:        "connector",
		RiskBadge:     "read-only",
		TitleZH:       "外部服务调用",
		TitleEN:       "External Service HTTP",
		SummaryZH:     "调用已配置的外部 API 连接器并按路径提取结果",
		SummaryEN:     "Invoke a configured external API connector with Vault auth & JSONPath extract",
		Ports:         []string{"out", "error"},
		ZeroWrite:     true,
		DefaultConfig: defCfg,
		DefaultParams: defCfg,
	}
}

func (connectorHTTPBlock) Validate(params map[string]any) error {
	method := strings.ToUpper(strings.TrimSpace(strParam(params, "method", "GET")))
	switch method {
	case "GET", "POST", "PUT", "PATCH", "DELETE", "HEAD", "OPTIONS":
	default:
		return fmt.Errorf("connector.http: unsupported HTTP method %q", method)
	}
	return nil
}

func (connectorHTTPBlock) Execute(ctx context.Context, ec ExecContext, deps RuntimeDeps) (StepOutput, error) {
	params, err := resolveParams(ec, deps)
	if err != nil {
		return StepOutput{Status: "error", OutPort: "error", Error: scrub(deps, err.Error()), ZeroWrite: true}, nil
	}
	if deps == nil || deps.Config() == nil {
		return StepOutput{Status: "error", OutPort: "error", Error: "config manager unavailable", ZeroWrite: true}, nil
	}
	connID := strings.TrimSpace(strParam(params, "connectorId", ""))
	if connID == "" {
		return StepOutput{Status: "error", OutPort: "error", Error: "connector.http requires connectorId", ZeroWrite: true}, nil
	}
	conn, ok := deps.Config().GetConnector(connID)
	if !ok {
		return StepOutput{Status: "error", OutPort: "error", Error: fmt.Sprintf("connector %q not found", connID), ZeroWrite: true}, nil
	}
	if !conn.Enabled {
		return StepOutput{Status: "error", OutPort: "error", Error: fmt.Sprintf("connector %q is disabled", connID), ZeroWrite: true}, nil
	}

	method := strings.ToUpper(strings.TrimSpace(strParam(params, "method", "GET")))
	reqPath := strings.TrimSpace(strParam(params, "path", "/"))
	query := strMapParam(params, "query")
	headers := strMapParam(params, "headers")
	var body any = params["body"]
	if bs, ok := body.(string); ok && strings.TrimSpace(bs) == "" {
		body = nil
	}

	timeoutSec := intParam(params, "timeoutSec", 30)
	if timeoutSec <= 0 || timeoutSec > 300 {
		timeoutSec = 30
	}
	callCtx, cancel := context.WithTimeout(ctx, time.Duration(timeoutSec)*time.Second)
	defer cancel()

	var rt *agent.ConnectorRuntime
	if deps.Agent() != nil {
		rt = deps.Agent().ConnectorRuntime()
	}
	if rt == nil {
		rt = agent.NewConnectorRuntime()
	}

	sessionScope := "wf_" + ec.RunID
	prep, err := rt.PrepareHTTPCall(deps.Vault(), sessionScope, conn, method, reqPath, query, headers, body)
	if err != nil {
		return StepOutput{Status: "error", OutPort: "error", Error: scrub(deps, err.Error()), ZeroWrite: true}, nil
	}
	res, err := rt.ExecuteHTTPCall(callCtx, deps.Vault(), conn, prep)
	if err != nil {
		return StepOutput{Status: "error", OutPort: "error", Error: scrub(deps, err.Error()), ZeroWrite: true}, nil
	}

	statusCode, _ := res["statusCode"].(int)
	if statusCode == 0 {
		if f, ok := res["statusCode"].(float64); ok {
			statusCode = int(f)
		}
	}
	okFlag, _ := res["ok"].(bool)
	respBody := res["body"]
	extracted := any(nil)
	if jp := strings.TrimSpace(strParam(params, "extractJsonPath", "")); jp != "" {
		extracted = ExtractJSONPath(respBody, jp)
	}

	out := map[string]any{
		"connectorId": connID,
		"method":      method,
		"path":        reqPath,
		"status":      statusCode,
		"ok":          okFlag,
		"body":        scrubAny(deps, respBody),
		"extracted":   scrubAny(deps, extracted),
	}
	if intercepted, ok := res["interceptedSecrets"]; ok {
		out["interceptedSecrets"] = intercepted
	}

	zeroWrite := method == "GET" || method == "HEAD" || method == "OPTIONS"
	logLine := scrub(deps, fmt.Sprintf("connector.http %s %s (%s) -> HTTP %d", method, reqPath, connID, statusCode))
	if !okFlag {
		return StepOutput{
			Status:    "error",
			OutPort:   "error",
			Output:    out,
			Logs:      logLine,
			Error:     fmt.Sprintf("HTTP %d from connector %s", statusCode, connID),
			ZeroWrite: zeroWrite,
		}, nil
	}
	return StepOutput{
		Status:    "pass",
		OutPort:   "out",
		Output:    out,
		Logs:      logLine,
		ZeroWrite: zeroWrite,
	}, nil
}

// ============================================================
// 4. ssh.exec — Remote Host Editable Script Node
// ============================================================

type sshExecBlock struct{}

func (sshExecBlock) Meta() BlockMeta {
	defCfg := map[string]any{
		"hostRef":          "{{inputs.targetHostId}}",
		"script":           "uname -a",
		"parseJson":        false,
		"captureRegex":     "",
		"timeoutSec":       60,
		"retries":          0,
		"requiresApproval": false,
	}
	return BlockMeta{
		Type:          "ssh.exec",
		Code:          "SSH-EXEC",
		Category:      "remote",
		Target:        "host",
		RiskBadge:     "remote-write",
		TitleZH:       "远端命令执行",
		TitleEN:       "Remote SSH Command",
		SummaryZH:     "在指定目标主机执行可编辑脚本，支持 JSON 解析与正则提取",
		SummaryEN:     "Run editable shell script on target host with JSON parse & regex capture",
		Ports:         []string{"out", "error"},
		ZeroWrite:     false,
		DefaultConfig: defCfg,
		DefaultParams: defCfg,
	}
}

func (sshExecBlock) Validate(params map[string]any) error {
	script := strings.TrimSpace(strParam(params, "script", ""))
	if script == "" {
		script = strings.TrimSpace(strParam(params, "command", ""))
	}
	if script == "" {
		return fmt.Errorf("ssh.exec: script cannot be empty")
	}
	if pat := strings.TrimSpace(strParam(params, "captureRegex", "")); pat != "" && !strings.Contains(pat, "{{") {
		if _, err := regexp.Compile(pat); err != nil {
			return fmt.Errorf("ssh.exec: invalid captureRegex: %w", err)
		}
	}
	return nil
}

func resolveHostID(params map[string]any, ec ExecContext) string {
	hostRef := strings.TrimSpace(strParam(params, "hostRef", ""))
	if hostRef != "" && !strings.Contains(hostRef, "{{") {
		return hostRef
	}
	if ec.Item != nil {
		if hid, ok := ec.Item["hostId"].(string); ok && strings.TrimSpace(hid) != "" {
			return strings.TrimSpace(hid)
		}
		if id, ok := ec.Item["id"].(string); ok && strings.TrimSpace(id) != "" {
			return strings.TrimSpace(id)
		}
	}
	if strings.TrimSpace(ec.Host.ID) != "" {
		return strings.TrimSpace(ec.Host.ID)
	}
	if ec.Inputs != nil {
		for _, k := range []string{"targetHostId", "hostId"} {
			if v, ok := ec.Inputs[k].(string); ok && strings.TrimSpace(v) != "" {
				return strings.TrimSpace(v)
			}
		}
	}
	if len(ec.AllHostIDs) > 0 {
		return strings.TrimSpace(ec.AllHostIDs[0])
	}
	return ""
}

func (sshExecBlock) Execute(ctx context.Context, ec ExecContext, deps RuntimeDeps) (StepOutput, error) {
	params, err := resolveParams(ec, deps)
	if err != nil {
		return StepOutput{Status: "error", OutPort: "error", Error: scrub(deps, err.Error())}, nil
	}
	if deps == nil || deps.SSH() == nil {
		return StepOutput{Status: "error", OutPort: "error", Error: "ssh manager unavailable"}, nil
	}

	hostID := resolveHostID(params, ec)
	if hostID == "" {
		return StepOutput{Status: "error", OutPort: "error", Error: "ssh.exec: target hostRef resolved empty"}, nil
	}
	if deps.Store() != nil {
		if _, gerr := deps.Store().GetHost(ctx, hostID); gerr != nil {
			return StepOutput{Status: "error", OutPort: "error", Error: fmt.Sprintf("ssh.exec: host %q not found", hostID)}, nil
		}
	}

	script := strings.TrimSpace(strParam(params, "script", ""))
	if script == "" {
		script = strings.TrimSpace(strParam(params, "command", ""))
	}
	if strings.TrimSpace(ec.EditedCommand) != "" {
		script = strings.TrimSpace(ec.EditedCommand)
	}
	if script == "" {
		return StepOutput{Status: "error", OutPort: "error", Error: "ssh.exec: script is empty"}, nil
	}

	timeoutSec := intParam(params, "timeoutSec", ec.TimeoutSec)
	if timeoutSec <= 0 {
		timeoutSec = 60
	}
	if timeoutSec > 600 {
		timeoutSec = 600
	}
	retries := intParam(params, "retries", 0)
	if retries < 0 {
		retries = 0
	}
	if retries > 3 {
		retries = 3
	}

	var res ssh.ExecResult
	var execErr error
	streamCb := func(stream, chunk string) {
		if deps == nil || chunk == "" {
			return
		}
		deps.Emit("workflow:step_log", map[string]any{
			"runId":  ec.RunID,
			"nodeId": ec.NodeID,
			"stream": stream,
			"chunk":  scrub(deps, chunk),
			"ts":     time.Now().UTC().Format(time.RFC3339Nano),
		})
	}
	for attempt := 0; attempt <= retries; attempt++ {
		res, execErr = deps.SSH().ExecStream(ctx, hostID, script, ssh.ExecOptions{
			Timeout:  time.Duration(timeoutSec) * time.Second,
			Mutating: true,
		}, streamCb)
		if execErr == nil && res.ExitCode == 0 {
			break
		}
		if ctx.Err() != nil {
			break
		}
	}

	stdout := scrub(deps, res.Stdout)
	stderr := scrub(deps, res.Stderr)
	out := map[string]any{
		"hostId":   hostID,
		"stdout":   stdout,
		"stderr":   stderr,
		"exitCode": res.ExitCode,
	}

	if boolParam(params, "parseJson", false) && strings.TrimSpace(stdout) != "" {
		if parsed := parseBestEffortJSON(stdout); parsed != nil {
			out["json"] = scrubAny(deps, parsed)
		}
	}
	if pat := strings.TrimSpace(strParam(params, "captureRegex", "")); pat != "" {
		if re, rerr := regexp.Compile(pat); rerr == nil {
			if m := re.FindStringSubmatch(stdout); len(m) > 0 {
				caps := make(map[string]any, len(m))
				names := re.SubexpNames()
				for i, val := range m {
					caps[fmt.Sprintf("$%d", i)] = scrub(deps, val)
					if i < len(names) && names[i] != "" {
						caps[names[i]] = scrub(deps, val)
					}
				}
				out["captures"] = caps
			}
		}
	}

	logs := scrub(deps, fmt.Sprintf("ssh.exec host=%s exit=%d\n%s", hostID, res.ExitCode, strings.TrimSpace(stdout+"\n"+stderr)))
	if execErr != nil || res.ExitCode != 0 {
		errMsg := stderr
		if execErr != nil {
			errMsg = execErr.Error()
		}
		if strings.TrimSpace(errMsg) == "" {
			errMsg = fmt.Sprintf("exit code %d", res.ExitCode)
		}
		return StepOutput{
			Status:    "error",
			OutPort:   "error",
			Output:    out,
			Logs:      logs,
			Error:     scrub(deps, errMsg),
			ZeroWrite: false,
		}, nil
	}
	return StepOutput{
		Status:    "pass",
		OutPort:   "out",
		Output:    out,
		Logs:      logs,
		ZeroWrite: false,
	}, nil
}

// ============================================================
// 5. sftp.render — Remote Config Template Render + Backup + Readback
// ============================================================

var reOctalMode = regexp.MustCompile(`^0?[0-7]{3,4}$`)

type sftpRenderBlock struct{}

func (sftpRenderBlock) Meta() BlockMeta {
	defCfg := map[string]any{
		"hostRef":          "{{inputs.targetHostId}}",
		"remotePath":       "/etc/sing-box/config.json",
		"template":         "{}",
		"mode":             "0644",
		"readbackVerify":   true,
		"rollbackOnFail":   true,
		"requiresApproval": false,
	}
	return BlockMeta{
		Type:          "sftp.render",
		Code:          "SFTP-TPL",
		Category:      "remote",
		Target:        "host",
		RiskBadge:     "remote-write",
		TitleZH:       "配置模板下发",
		TitleEN:       "SFTP Config Render",
		SummaryZH:     "渲染变量模板写入远程文件，自动备份并支持失败回滚",
		SummaryEN:     "Render template to remote file with automatic .bak backup and rollback",
		Ports:         []string{"out", "error"},
		ZeroWrite:     false,
		DefaultConfig: defCfg,
		DefaultParams: defCfg,
	}
}

func (sftpRenderBlock) Validate(params map[string]any) error {
	if strings.TrimSpace(strParam(params, "remotePath", "")) == "" {
		return fmt.Errorf("sftp.render: remotePath cannot be empty")
	}
	if mode := strings.TrimSpace(strParam(params, "mode", "")); mode != "" && !reOctalMode.MatchString(mode) {
		return fmt.Errorf("sftp.render: invalid octal mode %q", mode)
	}
	return nil
}

func posixSingleQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

func (sftpRenderBlock) Execute(ctx context.Context, ec ExecContext, deps RuntimeDeps) (StepOutput, error) {
	params, err := resolveParams(ec, deps)
	if err != nil {
		return StepOutput{Status: "error", OutPort: "error", Error: scrub(deps, err.Error())}, nil
	}
	if deps == nil || deps.SSH() == nil {
		return StepOutput{Status: "error", OutPort: "error", Error: "ssh manager unavailable"}, nil
	}
	hostID := resolveHostID(params, ec)
	if hostID == "" {
		return StepOutput{Status: "error", OutPort: "error", Error: "sftp.render: target hostRef resolved empty"}, nil
	}
	remotePath := strings.TrimSpace(strParam(params, "remotePath", ""))
	if remotePath == "" {
		return StepOutput{Status: "error", OutPort: "error", Error: "sftp.render: remotePath cannot be empty"}, nil
	}
	content := strParam(params, "template", "")
	if content == "" {
		content = strParam(params, "content", "")
	}

	saveRes, err := deps.SSH().SaveTextFile(ctx, hostID, remotePath, content, true)
	if err != nil {
		return StepOutput{Status: "error", OutPort: "error", Error: scrub(deps, err.Error())}, nil
	}

	if mode := strings.TrimSpace(strParam(params, "mode", "")); mode != "" && reOctalMode.MatchString(mode) {
		_, _ = deps.SSH().ExecCommand(ctx, hostID, "chmod "+mode+" "+posixSingleQuote(remotePath), ssh.ExecOptions{
			Timeout:  15 * time.Second,
			Mutating: true,
		})
	}

	verified := true
	if boolParam(params, "readbackVerify", true) {
		limit := int64(len(content) + 4096)
		if limit < 64*1024 {
			limit = 64 * 1024
		}
		prev, rerr := deps.SSH().ReadTextPreview(ctx, hostID, remotePath, limit)
		if rerr != nil || prev.Content != content {
			verified = false
			if boolParam(params, "rollbackOnFail", true) && saveRes.BackupPath != "" {
				if bakPrev, berr := deps.SSH().ReadTextPreview(ctx, hostID, saveRes.BackupPath, limit); berr == nil {
					_, _ = deps.SSH().SaveTextFile(ctx, hostID, remotePath, bakPrev.Content, false)
				}
			}
			return StepOutput{
				Status:  "error",
				OutPort: "error",
				Output: map[string]any{
					"hostId":     hostID,
					"remotePath": remotePath,
					"backupPath": saveRes.BackupPath,
					"verified":   false,
				},
				Error:     "sftp.render readback verification failed (rolled back if backup existed)",
				ZeroWrite: false,
			}, nil
		}
	}

	return StepOutput{
		Status:  "pass",
		OutPort: "out",
		Output: map[string]any{
			"hostId":     hostID,
			"remotePath": saveRes.Path,
			"backupPath": saveRes.BackupPath,
			"bytes":      saveRes.Bytes,
			"verified":   verified,
		},
		Logs:      scrub(deps, fmt.Sprintf("sftp.render host=%s path=%s bytes=%d backup=%s verified=%v", hostID, saveRes.Path, saveRes.Bytes, saveRes.BackupPath, verified)),
		ZeroWrite: false,
	}, nil
}

// ============================================================
// JSONPath & Best-Effort JSON Helpers
// ============================================================

func parseBestEffortJSON(raw string) any {
	trimmed := strings.TrimSpace(raw)
	var v any
	if json.Unmarshal([]byte(trimmed), &v) == nil {
		return v
	}
	// Fallback: try parsing the last non-empty JSON line (or embedded JSON object/array on that line)
	lines := strings.Split(trimmed, "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		line := strings.TrimSpace(lines[i])
		if line == "" {
			continue
		}
		if strings.HasPrefix(line, "{") || strings.HasPrefix(line, "[") {
			if json.Unmarshal([]byte(line), &v) == nil {
				return v
			}
		}
		if start := strings.IndexByte(line, '{'); start >= 0 {
			if end := strings.LastIndexByte(line, '}'); end > start {
				if json.Unmarshal([]byte(line[start:end+1]), &v) == nil {
					return v
				}
			}
		}
		if start := strings.IndexByte(line, '['); start >= 0 {
			if end := strings.LastIndexByte(line, ']'); end > start {
				if json.Unmarshal([]byte(line[start:end+1]), &v) == nil {
					return v
				}
			}
		}
	}
	return nil
}

// ExtractJSONPath traverses dot & bracket segments (e.g. "$.data.vms[0].ip" or "servers[0].host").
func ExtractJSONPath(root any, path string) any {
	clean := strings.TrimSpace(path)
	clean = strings.TrimPrefix(clean, "$.")
	clean = strings.TrimPrefix(clean, "$")
	clean = strings.TrimPrefix(clean, ".")
	if clean == "" || root == nil {
		return root
	}
	// If root is a JSON string, unmarshal once before traversing
	if s, ok := root.(string); ok {
		var parsed any
		if json.Unmarshal([]byte(strings.TrimSpace(s)), &parsed) == nil {
			root = parsed
		}
	}

	cur := root
	for _, seg := range splitJSONPathSegments(clean) {
		if cur == nil {
			return nil
		}
		if idx, err := strconv.Atoi(seg); err == nil {
			switch arr := cur.(type) {
			case []any:
				if idx >= 0 && idx < len(arr) {
					cur = arr[idx]
				} else {
					return nil
				}
			case []map[string]any:
				if idx >= 0 && idx < len(arr) {
					cur = arr[idx]
				} else {
					return nil
				}
			default:
				return nil
			}
			continue
		}
		switch mp := cur.(type) {
		case map[string]any:
			cur = mp[seg]
		case map[string]map[string]any:
			cur = mp[seg]
		case map[string]string:
			cur = mp[seg]
		default:
			return nil
		}
	}
	return cur
}

func splitJSONPathSegments(path string) []string {
	var out []string
	var cur strings.Builder
	for i := 0; i < len(path); i++ {
		ch := path[i]
		switch ch {
		case '.', '[', ']':
			if cur.Len() > 0 {
				out = append(out, strings.Trim(cur.String(), `"'`))
				cur.Reset()
			}
		default:
			cur.WriteByte(ch)
		}
	}
	if cur.Len() > 0 {
		out = append(out, strings.Trim(cur.String(), `"'`))
	}
	return out
}
