package workflow

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"routehelm/internal/netsec"
	"routehelm/internal/ssh"
	"routehelm/internal/vault"
	"routehelm/internal/workflow/blocks"
)

const (
	maxBundleSizeBytes int64 = 32 << 20 // 32 MiB
	maxBundleFiles     int   = 2000
	maxScriptFileBytes int64 = 16 << 20 // 16 MiB
	maxFileReadBytes   int64 = 1 << 20  // 1 MiB
	maxSubflowDepth    int   = 4
)

type subflowStackKeyType struct{}

var subflowStackKey = subflowStackKeyType{}

var reSafeGitRef = regexp.MustCompile(`^[A-Za-z0-9._/-]{1,128}$`)

// PackLocalBundle walks localDir, skips ignorePatterns + default VCS/build ignores,
// rejects '..' and symlink escapes outside root, enforces a 32 MiB cap, converts UTF-8
// text CRLF -> LF (preserving binary files cleanly), and packs a deterministic tar.gz.
func PackLocalBundle(localDir string, ignorePatterns []string, convertCRLF bool) (tarGz []byte, fileCount int, rawBytes int64, digestSHA256 string, err error) {
	trimmed := strings.TrimSpace(localDir)
	if trimmed == "" || strings.ContainsRune(trimmed, 0) {
		return nil, 0, 0, "", fmt.Errorf("%w: invalid localDir", ErrCustomNodeInvalid)
	}
	absDir, err := filepath.Abs(trimmed)
	if err != nil {
		return nil, 0, 0, "", err
	}
	info, err := os.Stat(absDir)
	if err != nil {
		return nil, 0, 0, "", fmt.Errorf("stat local_bundle dir: %w", err)
	}
	if !info.IsDir() {
		return nil, 0, 0, "", fmt.Errorf("local_bundle path %q is not a directory", absDir)
	}
	absRoot, err := filepath.EvalSymlinks(absDir)
	if err != nil {
		absRoot = absDir
	}

	mergedIgnores := append([]string(nil), DefaultBundleIgnorePatterns...)
	mergedIgnores = append(mergedIgnores, ignorePatterns...)

	type packedFile struct {
		rel  string
		mode int64
		data []byte
	}
	var files []packedFile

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
		for _, seg := range strings.Split(relSlash, "/") {
			if seg == ".." {
				return fmt.Errorf("bundle path traversal segment '..' rejected in %q", relSlash)
			}
		}
		if matchesAnyIgnorePattern(relSlash, d.Name(), mergedIgnores) {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		// Reject symlinks escaping bundle root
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
		if !d.Type().IsRegular() && d.Type()&os.ModeSymlink == 0 {
			return fmt.Errorf("unsupported non-regular file %q in bundle", relSlash)
		}
		fi, fiErr := os.Stat(p)
		if fiErr != nil {
			return fiErr
		}
		if !fi.Mode().IsRegular() {
			return fmt.Errorf("unsupported non-regular file %q in bundle", relSlash)
		}
		fileCount++
		if fileCount > maxBundleFiles {
			return fmt.Errorf("bundle exceeds max %d files", maxBundleFiles)
		}
		remaining := maxBundleSizeBytes - rawBytes
		if fi.Size() > remaining {
			return fmt.Errorf("bundle exceeds max 32 MiB unpacked size")
		}
		f, oerr := os.Open(p)
		if oerr != nil {
			return oerr
		}
		data, rerr := io.ReadAll(io.LimitReader(f, remaining+1))
		_ = f.Close()
		if rerr != nil {
			return rerr
		}
		if int64(len(data)) > remaining {
			return fmt.Errorf("bundle exceeds max 32 MiB unpacked size")
		}
		rawBytes += int64(len(data))
		if convertCRLF && !bytesContainsNUL(data) && utf8.Valid(data) {
			data = bytes.ReplaceAll(data, []byte("\r\n"), []byte("\n"))
		}
		mode := int64(0o644)
		ext := strings.ToLower(filepath.Ext(relSlash))
		if fi.Mode().Perm()&0o111 != 0 || ext == ".sh" || ext == ".bash" || ext == ".py" {
			mode = 0o755
		}
		files = append(files, packedFile{rel: relSlash, mode: mode, data: data})
		return nil
	})
	if walkErr != nil {
		return nil, 0, 0, "", walkErr
	}

	sort.Slice(files, func(i, j int) bool { return files[i].rel < files[j].rel })

	var buf bytes.Buffer
	gzw := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gzw)
	manifestHash := sha256.New()

	for _, f := range files {
		fh := sha256.Sum256(f.data)
		_, _ = fmt.Fprintf(manifestHash, "%s:%x\n", f.rel, fh)
		hdr := &tar.Header{
			Name:     f.rel,
			Mode:     f.mode,
			Size:     int64(len(f.data)),
			Typeflag: tar.TypeReg,
			ModTime:  time.Unix(0, 0).UTC(),
		}
		if err := tw.WriteHeader(hdr); err != nil {
			_ = tw.Close()
			_ = gzw.Close()
			return nil, 0, 0, "", err
		}
		if _, err := tw.Write(f.data); err != nil {
			_ = tw.Close()
			_ = gzw.Close()
			return nil, 0, 0, "", err
		}
	}
	if err := tw.Close(); err != nil {
		_ = gzw.Close()
		return nil, 0, 0, "", err
	}
	if err := gzw.Close(); err != nil {
		return nil, 0, 0, "", err
	}
	return buf.Bytes(), len(files), rawBytes, hex.EncodeToString(manifestHash.Sum(nil)), nil
}

// customNodePrepared holds pre-execution metadata used both for HITL approval transparency
// and for executing the custom node without mutating external script bodies.
type customNodePrepared struct {
	Def             CustomNodeDef
	NeedsApproval   bool
	ApprovalSummary string
	ApprovalCmd     string
	ScriptPath      string
	ScriptSHA256    string
	Interpreter     string
	SourceKind      string
	EnvKeys         []string
	RawEnv          map[string]string // may contain vault:// handles; resolved strictly at exec instant!
	CLIArgs         []string
	HostID          string
	TimeoutSec      int
	InputValues     map[string]any
}

func (m *Manager) prepareCustomNode(
	def CustomNodeDef,
	n Node,
	st WorkflowState,
	vars map[string]any,
	hostIDs []string,
) (customNodePrepared, error) {
	prep := customNodePrepared{
		Def:         def,
		RawEnv:      make(map[string]string),
		InputValues: make(map[string]any),
		TimeoutSec:  def.Runner.TimeoutSec,
	}
	if n.Policy.TimeoutSec > 0 {
		prep.TimeoutSec = n.Policy.TimeoutSec
	}
	if prep.TimeoutSec <= 0 {
		prep.TimeoutSec = 120
	}
	if prep.TimeoutSec > 1800 {
		prep.TimeoutSec = 1800
	}

	wfInputs := decodeMapJSON(st.InputsJSON)
	item := decodeMapJSON(st.ItemJSON)

	// Resolve declared input values (only input params, CLI args, and env mappings are interpolated — NEVER script bodies!)
	nestedInputs, _ := n.Config["inputValues"].(map[string]any)
	for _, inp := range def.Inputs {
		var val any
		if nestedInputs != nil {
			if rawV, ok := nestedInputs[inp.Key]; ok && rawV != nil && fmt.Sprintf("%v", rawV) != "" {
				val = rawV
			}
		}
		if val == nil {
			if rawV, ok := n.Config[inp.Key]; ok && rawV != nil && fmt.Sprintf("%v", rawV) != "" {
				val = rawV
			} else if rawV, ok := wfInputs[inp.Key]; ok && rawV != nil && fmt.Sprintf("%v", rawV) != "" {
				val = rawV
			} else {
				val = inp.DefaultValue
			}
		}
		if s, ok := val.(string); ok && strings.Contains(s, "{{") {
			if interp, err := InterpolateString(s, vars); err == nil {
				val = interp
			}
		}
		prep.InputValues[inp.Key] = val
		valStr := stringifyAnyValue(val)
		if inp.EnvName != "" && isValidEnvVarName(inp.EnvName) {
			prep.RawEnv[inp.EnvName] = valStr
		}
		if inp.CLIFlag != "" && valStr != "" {
			prep.CLIArgs = append(prep.CLIArgs, inp.CLIFlag, valStr)
		}
	}

	// Extra explicit envMap from runner
	for k, v := range def.Runner.EnvMap {
		if !isValidEnvVarName(k) {
			continue
		}
		val := v
		if strings.Contains(val, "{{") {
			if interp, err := InterpolateString(val, vars); err == nil {
				val = interp
			}
		}
		prep.RawEnv[k] = val
	}

	// Extra explicit CLI args from runner
	for _, rawArg := range def.Runner.Args {
		a := rawArg
		if strings.Contains(a, "{{") {
			if interp, err := InterpolateString(a, vars); err == nil {
				a = interp
			}
		}
		prep.CLIArgs = append(prep.CLIArgs, a)
	}

	// Sorted env keys (names ONLY — zero values!) for approval card transparency
	for k := range prep.RawEnv {
		prep.EnvKeys = append(prep.EnvKeys, k)
	}
	sort.Strings(prep.EnvKeys)

	// Target host resolution
	cfgForHost := cloneAnyMap(n.Config)
	if th, ok := prep.InputValues["targetHostId"].(string); ok && strings.TrimSpace(th) != "" {
		cfgForHost["hostRef"] = th
	}
	if hr, ok := cfgForHost["hostRef"].(string); ok && strings.Contains(hr, "{{") {
		if interp, err := InterpolateString(hr, vars); err == nil {
			cfgForHost["hostRef"] = interp
		}
	}
	prep.HostID = resolveNodeTargetHostID(cfgForHost, item, wfInputs, hostIDs)

	// Determine script metadata & mandatory HITL gate
	src := def.Runner.Source
	if src != nil {
		prep.SourceKind = strings.TrimSpace(src.Kind)
		prep.Interpreter = strings.TrimSpace(src.Interpreter)
		switch prep.SourceKind {
		case "local_file":
			prep.ScriptPath = strings.TrimSpace(src.LocalPath)
			meta := InspectLocalScriptMeta(prep.ScriptPath, false, m.scrubStr)
			if meta.Exists && meta.Error == "" {
				prep.ScriptSHA256 = meta.SHA256
				if prep.Interpreter == "" || prep.Interpreter == "auto" {
					prep.Interpreter = meta.DetectedInterpreter
				}
			}
			// MANDATORY HITL unless trustedSha256 explicitly matches live file SHA-256!
			trusted := strings.TrimSpace(src.TrustedSHA256)
			if trusted == "" || prep.ScriptSHA256 == "" || !strings.EqualFold(trusted, prep.ScriptSHA256) {
				prep.NeedsApproval = true
			}
			prep.ApprovalCmd = strings.TrimSpace(prep.Interpreter + " " + prep.ScriptPath + " " + strings.Join(prep.CLIArgs, " "))
			prep.ApprovalSummary = fmt.Sprintf("确认执行本地脚本 %s (SHA-256: %s)", filepath.Base(prep.ScriptPath), shortSHA(prep.ScriptSHA256))
		case "local_bundle":
			prep.ScriptPath = strings.TrimSpace(src.LocalDir)
			meta := InspectLocalScriptMeta(prep.ScriptPath, true, m.scrubStr)
			if meta.Exists && meta.Error == "" {
				prep.ScriptSHA256 = meta.SHA256
			}
			if prep.Interpreter == "" {
				prep.Interpreter = "sh"
			}
			prep.ApprovalCmd = strings.TrimSpace(src.EntryCommand + " " + strings.Join(prep.CLIArgs, " "))
			prep.ApprovalSummary = fmt.Sprintf("确认打包上传目录 %s (%d files) 并执行 %s", filepath.Base(prep.ScriptPath), meta.FileCount, src.EntryCommand)
			trusted := strings.TrimSpace(src.TrustedSHA256)
			if def.Runner.Kind == "script_local" || def.RiskLevel == "local_confirm" {
				if trusted == "" || prep.ScriptSHA256 == "" || !strings.EqualFold(trusted, prep.ScriptSHA256) {
					prep.NeedsApproval = true
				}
			} else if boolFromMap(n.Config, "requiresApproval", false) {
				prep.NeedsApproval = true
			}
		case "remote_url":
			prep.ScriptPath = strings.TrimSpace(src.URL)
			prep.ScriptSHA256 = strings.TrimSpace(src.ExpectedSHA256)
			if prep.Interpreter == "" {
				prep.Interpreter = "sh"
			}
			// Unpinned remote scripts MUST always require HITL approval!
			if prep.ScriptSHA256 == "" || def.Runner.Kind == "script_local" || boolFromMap(n.Config, "requiresApproval", false) {
				prep.NeedsApproval = true
			}
			prep.ApprovalCmd = strings.TrimSpace(src.URL + " " + src.EntryCommand)
			prep.ApprovalSummary = fmt.Sprintf("确认拉取并执行远程脚本 %s", src.URL)
		case "inline":
			if prep.Interpreter == "" {
				prep.Interpreter = "auto"
			}
			prep.ApprovalCmd = truncateOneLine(src.InlineScript, 180)
			prep.ApprovalSummary = fmt.Sprintf("确认执行节点「%s」", def.Name)
			if def.Runner.Kind == "script_local" || def.RiskLevel == "local_confirm" {
				if boolFromMap(n.Config, "requiresApproval", true) {
					prep.NeedsApproval = true
				}
			} else if boolFromMap(n.Config, "requiresApproval", false) {
				prep.NeedsApproval = true
			}
		}
	}
	if boolFromMap(n.Config, "requiresApproval", false) {
		prep.NeedsApproval = true
	}
	return prep, nil
}

// resolveEnvSecrets resolves any vault:// handles strictly at execution instant and returns
// both the resolved env map and the plaintext list for guaranteed scrubbing + deferred zeroing.
func (m *Manager) resolveEnvSecrets(ctx context.Context, rawEnv map[string]string, cliArgs []string) (resolvedEnv map[string]string, resolvedArgs []string, extraSecrets []string, cleanup func(), err error) {
	resolvedEnv = make(map[string]string, len(rawEnv))
	resolvedArgs = make([]string, len(cliArgs))
	copy(resolvedArgs, cliArgs)

	for k, v := range rawEnv {
		trimmed := strings.TrimSpace(v)
		if vault.IsValidVaultRef(trimmed) {
			if m.vault == nil {
				return nil, nil, nil, func() {}, fmt.Errorf("vault unavailable for ref %s", trimmed)
			}
			payload, _, rerr := m.vault.Resolve(ctx, trimmed)
			if rerr != nil {
				return nil, nil, nil, func() {}, fmt.Errorf("resolve vault ref for env %s: %w", k, rerr)
			}
			resolvedEnv[k] = payload.Secret
			if payload.Secret != "" {
				extraSecrets = append(extraSecrets, payload.Secret)
			}
		} else {
			resolvedEnv[k] = v
		}
	}
	for i, a := range resolvedArgs {
		trimmed := strings.TrimSpace(a)
		if vault.IsValidVaultRef(trimmed) {
			if m.vault == nil {
				return nil, nil, nil, func() {}, fmt.Errorf("vault unavailable for ref %s", trimmed)
			}
			payload, _, rerr := m.vault.Resolve(ctx, trimmed)
			if rerr != nil {
				return nil, nil, nil, func() {}, fmt.Errorf("resolve vault ref for arg: %w", rerr)
			}
			resolvedArgs[i] = payload.Secret
			if payload.Secret != "" {
				extraSecrets = append(extraSecrets, payload.Secret)
			}
		}
	}
	cleanup = func() {
		for k := range resolvedEnv {
			resolvedEnv[k] = ""
		}
		for i := range resolvedArgs {
			resolvedArgs[i] = ""
		}
		for i := range extraSecrets {
			extraSecrets[i] = ""
		}
	}
	return resolvedEnv, resolvedArgs, extraSecrets, cleanup, nil
}

func (m *Manager) scrubWithExtras(s string, extras []string) string {
	if m != nil && m.vault != nil {
		return m.vault.ScrubText(s, extras...)
	}
	out := s
	for _, sec := range extras {
		if len(sec) >= 4 {
			out = strings.ReplaceAll(out, sec, "[REDACTED]")
		}
	}
	return out
}

func (m *Manager) emitStepLog(runID, nodeID, stream, chunk string, extras []string) {
	if chunk == "" {
		return
	}
	clean := m.scrubWithExtras(chunk, extras)
	m.emit("workflow:step_log", StepLogStreamChunk{
		RunID:  runID,
		NodeID: nodeID,
		Stream: stream,
		Chunk:  clean,
		TS:     time.Now().UTC().Format(time.RFC3339Nano),
	})
}

func (m *Manager) executeCustomNode(
	ctx context.Context,
	def Definition,
	n Node,
	st WorkflowState,
	prep customNodePrepared,
	editedCmd string,
) (blocks.StepOutput, error) {
	// Native Go integration for the 6th official preset node (official.sub.sync_and_publish)
	// when running its built-in inline source; if the user swaps source to local_file/local_bundle/remote_url,
	// it transparently runs their custom script instead.
	if prep.Def.ID == "official.sub.sync_and_publish" && m.SubscriptionPort() != nil &&
		(prep.Def.Runner.Source == nil || strings.TrimSpace(prep.Def.Runner.Source.Kind) == "inline") {
		profileID := strings.TrimSpace(stringifyAnyValue(prep.InputValues["subscriptionProfileId"]))
		syncExt := false
		switch sv := prep.InputValues["syncExternalSources"].(type) {
		case bool:
			syncExt = sv
		case string:
			syncExt = strings.EqualFold(strings.TrimSpace(sv), "true") || strings.TrimSpace(sv) == "1"
		}
		m.emitStepLog(st.RunID, n.ID, "system", fmt.Sprintf("[subscription] syncing & publishing profile %q (syncExternalSources=%v)\n", profileID, syncExt), nil)
		outMap, perr := m.SubscriptionPort().SyncAndPublishForWorkflow(ctx, profileID, syncExt)
		if perr != nil {
			errMsg := m.scrubStr(perr.Error())
			m.emitStepLog(st.RunID, n.ID, "stderr", "[subscription] failed: "+errMsg+"\n", nil)
			return blocks.StepOutput{
				Status:     "error",
				OutPort:    "error",
				Error:      errMsg,
				Logs:       "official.sub.sync_and_publish failed: " + errMsg,
				ZeroTokens: true,
			}, nil
		}
		if outMap == nil {
			outMap = map[string]any{}
		}
		outMap["customNodeId"] = prep.Def.ID
		outMap["exitCode"] = 0
		outBytes, _ := json.Marshal(outMap)
		stdout := m.scrubStr(string(outBytes)) + "\n"
		outMap["stdout"] = stdout
		m.emitStepLog(st.RunID, n.ID, "stdout", stdout, nil)
		return blocks.StepOutput{
			Status:     "pass",
			OutPort:    "out",
			Output:     m.scrubAnyMap(outMap),
			Logs:       "official.sub.sync_and_publish completed: " + strings.TrimSpace(stdout),
			ZeroTokens: true,
		}, nil
	}

	runner := prep.Def.Runner
	switch runner.Kind {
	case "script_remote":
		return m.executeCustomScriptRemote(ctx, n, st, prep, editedCmd)
	case "script_local":
		return m.executeCustomScriptLocal(ctx, n, st, prep, editedCmd)
	case "subflow":
		return m.executeCustomSubflow(ctx, n, st, prep)
	case "connector_http":
		return m.executeCustomDelegatedBlock(ctx, n, st, prep, "connector.http")
	case "sftp_render":
		return m.executeCustomDelegatedBlock(ctx, n, st, prep, "sftp.render")
	default:
		return blocks.StepOutput{
			Status:  "error",
			OutPort: "error",
			Error:   fmt.Sprintf("unsupported custom node runner kind %q", runner.Kind),
		}, nil
	}
}

func (m *Manager) executeCustomDelegatedBlock(
	ctx context.Context,
	n Node,
	st WorkflowState,
	prep customNodePrepared,
	blockType string,
) (blocks.StepOutput, error) {
	exec, ok := m.reg.Get(blockType)
	if !ok {
		return blocks.StepOutput{Status: "error", OutPort: "error", Error: fmt.Sprintf("block %s unavailable", blockType)}, nil
	}
	params := cloneAnyMap(n.Config)
	if blockType == "connector.http" {
		if strAnyParam(params, "connectorId") == "" && prep.Def.Runner.ConnectorID != "" {
			params["connectorId"] = prep.Def.Runner.ConnectorID
		}
		if strAnyParam(params, "method") == "" && prep.Def.Runner.HTTPMethod != "" {
			params["method"] = prep.Def.Runner.HTTPMethod
		}
		if strAnyParam(params, "path") == "" && prep.Def.Runner.HTTPPath != "" {
			params["path"] = prep.Def.Runner.HTTPPath
		}
	} else if blockType == "sftp.render" {
		if strAnyParam(params, "remotePath") == "" && prep.Def.Runner.RemotePath != "" {
			params["remotePath"] = prep.Def.Runner.RemotePath
		}
		if strAnyParam(params, "template") == "" && prep.Def.Runner.Template != "" {
			params["template"] = prep.Def.Runner.Template
		}
		if prep.HostID != "" {
			params["hostRef"] = prep.HostID
		}
	}
	vars := m.buildVarsFromState(st, params)
	interp, err := InterpolateParams(params, vars)
	if err == nil {
		params = interp
	}
	ec := blocks.ExecContext{
		RunID:              st.RunID,
		WorkflowID:         st.WorkflowID,
		WorkflowName:       st.WorkflowName,
		NodeID:             n.ID,
		AllHostIDs:         decodeStringSliceJSON(st.HostIDsJSON),
		Inputs:             decodeMapJSON(st.InputsJSON),
		Item:               decodeMapJSON(st.ItemJSON),
		Vars:               vars,
		Params:             params,
		ParamsInterpolated: err == nil,
		TimeoutSec:         prep.TimeoutSec,
	}
	return exec.Execute(ctx, ec, m.runtimeDeps())
}

func (m *Manager) executeCustomScriptRemote(
	ctx context.Context,
	n Node,
	st WorkflowState,
	prep customNodePrepared,
	editedCmd string,
) (blocks.StepOutput, error) {
	if m.sshMgr == nil {
		return blocks.StepOutput{Status: "error", OutPort: "error", Error: "ssh manager unavailable"}, nil
	}
	hostID := strings.TrimSpace(prep.HostID)
	if hostID == "" {
		return blocks.StepOutput{Status: "error", OutPort: "error", Error: "custom.node (script_remote): target hostId resolved empty"}, nil
	}
	if m.store != nil {
		if _, gerr := m.store.GetHost(ctx, hostID); gerr != nil {
			return blocks.StepOutput{Status: "error", OutPort: "error", Error: fmt.Sprintf("custom.node: host %q not found", hostID)}, nil
		}
	}

	resolvedEnv, resolvedArgs, extraSecrets, wipeSecrets, err := m.resolveEnvSecrets(ctx, prep.RawEnv, prep.CLIArgs)
	if err != nil {
		return blocks.StepOutput{Status: "error", OutPort: "error", Error: m.scrubStr(err.Error())}, nil
	}
	defer wipeSecrets()

	// Wave 21: auto-inject active Probe Hub endpoint + per-host derived HMAC write token for official.probe.cfsm
	// whenever the caller left cfsmWorkerUrl empty.
	if prep.Def.ID == "official.probe.cfsm" && strings.TrimSpace(resolvedEnv["CFSM_WORKER_URL"]) == "" {
		if pp := m.ProbeHubPort(); pp != nil {
			if ep, tok, ok := pp.ResolveHostProbeInjection(ctx, hostID); ok {
				if resolvedEnv == nil {
					resolvedEnv = make(map[string]string, 3)
				}
				resolvedEnv["CFSM_WORKER_URL"] = ep
				resolvedEnv["CFSM_SECRET"] = tok
				resolvedEnv["CFSM_HOST_ID"] = hostID
				extraSecrets = append(extraSecrets, tok)
				defer func() {
					resolvedEnv["CFSM_SECRET"] = ""
				}()
			}
		}
	}

	src := prep.Def.Runner.Source
	if src == nil {
		return blocks.StepOutput{Status: "error", OutPort: "error", Error: "custom.node: missing runner.source"}, nil
	}

	randID := randomHex(8)
	var (
		remoteCmd     string
		remoteWorkDir string
		cleanupPaths  []string
	)
	defer func() {
		if len(cleanupPaths) == 0 {
			return
		}
		quoted := make([]string, 0, len(cleanupPaths))
		for _, p := range cleanupPaths {
			quoted = append(quoted, posixQuote(p))
		}
		cleanCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		_, _ = m.sshMgr.ExecCommand(cleanCtx, hostID, "rm -rf "+strings.Join(quoted, " "), ssh.ExecOptions{
			Timeout:  12 * time.Second,
			Mutating: false,
		})
	}()

	uploadEnvFile := func(envPath string) (string, error) {
		if len(resolvedEnv) == 0 {
			return "", nil
		}
		envBody := buildPOSIXEnvFile(resolvedEnv)
		if uerr := m.sshMgr.UploadSecretBytes(ctx, hostID, envPath, []byte(envBody)); uerr != nil {
			return "", fmt.Errorf("upload remote env file: %w", uerr)
		}
		cleanupPaths = append(cleanupPaths, envPath)
		return fmt.Sprintf("trap 'rm -f %s' EXIT && chmod 600 %s && . %s && rm -f %s && ", posixQuote(envPath), posixQuote(envPath), posixQuote(envPath), posixQuote(envPath)), nil
	}

	switch strings.TrimSpace(src.Kind) {
	case "local_bundle":
		tarBytes, fileCount, _, _, perr := PackLocalBundle(src.LocalDir, src.IgnorePatterns, src.ShouldConvertCRLFToLF())
		if perr != nil {
			return blocks.StepOutput{Status: "error", OutPort: "error", Error: m.scrubWithExtras(perr.Error(), extraSecrets)}, nil
		}
		remoteWorkDir = "/tmp/rh-bundle-" + randID
		remoteTar := remoteWorkDir + ".tar.gz"
		remoteEnv := remoteWorkDir + ".env"
		m.emitStepLog(st.RunID, n.ID, "system", fmt.Sprintf("[bundle] packed %d files (%d bytes) -> uploading to %s\n", fileCount, len(tarBytes), remoteTar), extraSecrets)
		if uerr := m.sshMgr.UploadBytes(ctx, hostID, remoteTar, tarBytes); uerr != nil {
			return blocks.StepOutput{Status: "error", OutPort: "error", Error: m.scrubWithExtras(uerr.Error(), extraSecrets)}, nil
		}
		cleanupPaths = append(cleanupPaths, remoteTar)
		if !src.KeepRemoteTempDir {
			cleanupPaths = append(cleanupPaths, remoteWorkDir)
		}
		envPrefix, eerr := uploadEnvFile(remoteEnv)
		if eerr != nil {
			return blocks.StepOutput{Status: "error", OutPort: "error", Error: m.scrubWithExtras(eerr.Error(), extraSecrets)}, nil
		}
		entry := strings.TrimSpace(src.EntryCommand)
		if strings.TrimSpace(editedCmd) != "" {
			entry = strings.TrimSpace(editedCmd)
		}
		argSuffix := joinPOSIXArgs(resolvedArgs)
		remoteCmd = fmt.Sprintf(
			"mkdir -p %s && tar -xzf %s -C %s && rm -f %s && cd %s && %s%s%s",
			posixQuote(remoteWorkDir), posixQuote(remoteTar), posixQuote(remoteWorkDir), posixQuote(remoteTar),
			posixQuote(remoteWorkDir), envPrefix, entry, argSuffix,
		)

	case "local_file":
		rawBytes, liveSHA, rerr := readLocalScriptFile(src.LocalPath, src.ShouldConvertCRLFToLF())
		if rerr != nil {
			return blocks.StepOutput{Status: "error", OutPort: "error", Error: m.scrubWithExtras(rerr.Error(), extraSecrets)}, nil
		}
		if expectedSHA := strings.TrimSpace(prep.ScriptSHA256); expectedSHA != "" && !strings.EqualFold(expectedSHA, liveSHA) {
			return blocks.StepOutput{
				Status:    "error",
				OutPort:   "error",
				Error:     fmt.Sprintf("local_file SHA-256 changed before execution (expected=%s live=%s)", shortSHA(expectedSHA), shortSHA(liveSHA)),
				ZeroWrite: true,
			}, nil
		}
		ext := filepath.Ext(src.LocalPath)
		if ext == "" || len(ext) > 10 || strings.ContainsAny(ext, `/\ '"`) {
			ext = ".sh"
		}
		remoteScript := "/tmp/rh-script-" + randID + ext
		remoteEnv := "/tmp/rh-script-" + randID + ".env"
		m.emitStepLog(st.RunID, n.ID, "system", fmt.Sprintf("[local_file] sha256=%s -> uploading to %s\n", shortSHA(liveSHA), remoteScript), extraSecrets)
		if uerr := m.sshMgr.UploadBytes(ctx, hostID, remoteScript, rawBytes); uerr != nil {
			return blocks.StepOutput{Status: "error", OutPort: "error", Error: m.scrubWithExtras(uerr.Error(), extraSecrets)}, nil
		}
		cleanupPaths = append(cleanupPaths, remoteScript)
		envPrefix, eerr := uploadEnvFile(remoteEnv)
		if eerr != nil {
			return blocks.StepOutput{Status: "error", OutPort: "error", Error: m.scrubWithExtras(eerr.Error(), extraSecrets)}, nil
		}
		interp := resolveRemoteInterpreter(src.Interpreter, src.LocalPath, rawBytes)
		remoteCmd = fmt.Sprintf("chmod 700 %s && %s%s %s%s", posixQuote(remoteScript), envPrefix, interp, posixQuote(remoteScript), joinPOSIXArgs(resolvedArgs))

	case "remote_url":
		if strings.EqualFold(strings.TrimSpace(src.RemoteKind), "git_repo") {
			tmpDir, cerr := m.cloneGitRepoToTemp(ctx, src.URL, src.GitRef)
			if cerr != nil {
				return blocks.StepOutput{Status: "error", OutPort: "error", Error: m.scrubWithExtras(cerr.Error(), extraSecrets)}, nil
			}
			defer os.RemoveAll(tmpDir)
			tarBytes, fileCount, _, bundleDigest, perr := PackLocalBundle(tmpDir, src.IgnorePatterns, src.ShouldConvertCRLFToLF())
			if perr != nil {
				return blocks.StepOutput{Status: "error", OutPort: "error", Error: m.scrubWithExtras(perr.Error(), extraSecrets)}, nil
			}
			if exp := strings.TrimSpace(src.ExpectedSHA256); exp != "" && !strings.EqualFold(exp, bundleDigest) {
				return blocks.StepOutput{
					Status:    "error",
					OutPort:   "error",
					Error:     fmt.Sprintf("git_repo bundle SHA-256 mismatch: expected %s, got %s", exp, bundleDigest),
					ZeroWrite: true,
				}, nil
			}
			remoteWorkDir = "/tmp/rh-bundle-" + randID
			remoteTar := remoteWorkDir + ".tar.gz"
			remoteEnv := remoteWorkDir + ".env"
			m.emitStepLog(st.RunID, n.ID, "system", fmt.Sprintf("[git_repo] packed %d files (sha256=%s) -> uploading to %s\n", fileCount, shortSHA(bundleDigest), remoteTar), extraSecrets)
			if uerr := m.sshMgr.UploadBytes(ctx, hostID, remoteTar, tarBytes); uerr != nil {
				return blocks.StepOutput{Status: "error", OutPort: "error", Error: m.scrubWithExtras(uerr.Error(), extraSecrets)}, nil
			}
			cleanupPaths = append(cleanupPaths, remoteTar)
			if !src.KeepRemoteTempDir {
				cleanupPaths = append(cleanupPaths, remoteWorkDir)
			}
			envPrefix, eerr := uploadEnvFile(remoteEnv)
			if eerr != nil {
				return blocks.StepOutput{Status: "error", OutPort: "error", Error: m.scrubWithExtras(eerr.Error(), extraSecrets)}, nil
			}
			entry := strings.TrimSpace(src.EntryCommand)
			if strings.TrimSpace(editedCmd) != "" {
				entry = strings.TrimSpace(editedCmd)
			}
			if entry == "" {
				entry = "sh ./install.sh"
			}
			remoteCmd = fmt.Sprintf(
				"mkdir -p %s && tar -xzf %s -C %s && rm -f %s && cd %s && %s%s%s",
				posixQuote(remoteWorkDir), posixQuote(remoteTar), posixQuote(remoteWorkDir), posixQuote(remoteTar),
				posixQuote(remoteWorkDir), envPrefix, entry, joinPOSIXArgs(resolvedArgs),
			)
		} else {
			scriptBytes, liveSHA, ferr := m.fetchRemoteScript(ctx, src.URL, src.ExpectedSHA256)
			if ferr != nil {
				return blocks.StepOutput{Status: "error", OutPort: "error", Error: m.scrubWithExtras(ferr.Error(), extraSecrets)}, nil
			}
			if src.ShouldConvertCRLFToLF() && !bytesContainsNUL(scriptBytes) && utf8.Valid(scriptBytes) {
				scriptBytes = bytes.ReplaceAll(scriptBytes, []byte("\r\n"), []byte("\n"))
			}
			remoteScript := "/tmp/rh-remote-" + randID + ".sh"
			remoteEnv := "/tmp/rh-remote-" + randID + ".env"
			m.emitStepLog(st.RunID, n.ID, "system", fmt.Sprintf("[remote_url] fetched sha256=%s -> uploading to %s\n", shortSHA(liveSHA), remoteScript), extraSecrets)
			if uerr := m.sshMgr.UploadBytes(ctx, hostID, remoteScript, scriptBytes); uerr != nil {
				return blocks.StepOutput{Status: "error", OutPort: "error", Error: m.scrubWithExtras(uerr.Error(), extraSecrets)}, nil
			}
			cleanupPaths = append(cleanupPaths, remoteScript)
			envPrefix, eerr := uploadEnvFile(remoteEnv)
			if eerr != nil {
				return blocks.StepOutput{Status: "error", OutPort: "error", Error: m.scrubWithExtras(eerr.Error(), extraSecrets)}, nil
			}
			interp := resolveRemoteInterpreter(src.Interpreter, src.URL, scriptBytes)
			remoteCmd = fmt.Sprintf("chmod 700 %s && %s%s %s%s", posixQuote(remoteScript), envPrefix, interp, posixQuote(remoteScript), joinPOSIXArgs(resolvedArgs))
		}

	case "inline":
		script := strings.TrimSpace(src.InlineScript)
		if strings.TrimSpace(editedCmd) != "" {
			script = strings.TrimSpace(editedCmd)
		}
		if len(resolvedEnv) > 0 {
			remoteEnv := "/tmp/rh-env-" + randID + ".sh"
			envPrefix, eerr := uploadEnvFile(remoteEnv)
			if eerr != nil {
				return blocks.StepOutput{Status: "error", OutPort: "error", Error: m.scrubWithExtras(eerr.Error(), extraSecrets)}, nil
			}
			interp := resolveRemoteInterpreter(src.Interpreter, "", []byte(script))
			remoteCmd = fmt.Sprintf("%s%s -c %s _%s", envPrefix, interp, posixQuote(script), joinPOSIXArgs(resolvedArgs))
		} else if len(resolvedArgs) > 0 {
			interp := resolveRemoteInterpreter(src.Interpreter, "", []byte(script))
			remoteCmd = fmt.Sprintf("%s -c %s _%s", interp, posixQuote(script), joinPOSIXArgs(resolvedArgs))
		} else {
			interp := resolveRemoteInterpreter(src.Interpreter, "", []byte(script))
			remoteCmd = fmt.Sprintf("%s -c %s", interp, posixQuote(script))
		}
	default:
		return blocks.StepOutput{Status: "error", OutPort: "error", Error: fmt.Sprintf("unsupported script source kind %q", src.Kind)}, nil
	}

	mutating := prep.Def.RiskLevel != "read_only"
	res, execErr := m.sshMgr.ExecStream(ctx, hostID, remoteCmd, ssh.ExecOptions{
		Timeout:  time.Duration(prep.TimeoutSec) * time.Second,
		Mutating: mutating,
	}, func(stream, chunk string) {
		m.emitStepLog(st.RunID, n.ID, stream, chunk, extraSecrets)
	})

	stdout := m.scrubWithExtras(res.Stdout, extraSecrets)
	stderr := m.scrubWithExtras(res.Stderr, extraSecrets)

	// Extract declared outputs BEFORE deferred cleanup runs!
	readFileFn := func(filePath string) ([]byte, error) {
		rp := strings.TrimSpace(filePath)
		if rp == "" || strings.ContainsRune(rp, 0) || strings.Contains(rp, "\\") {
			return nil, fmt.Errorf("invalid remote file_read path %q", filePath)
		}
		if !strings.HasPrefix(rp, "/") {
			if remoteWorkDir == "" {
				return nil, fmt.Errorf("relative file_read path %q requires a remote bundle directory", rp)
			}
			for _, seg := range strings.Split(rp, "/") {
				if seg == ".." {
					return nil, fmt.Errorf("relative file_read path %q escapes remote bundle directory", filePath)
				}
			}
			joined := path.Clean(path.Join(remoteWorkDir, rp))
			cleanRoot := path.Clean(remoteWorkDir)
			if joined != cleanRoot && !strings.HasPrefix(joined, cleanRoot+"/") {
				return nil, fmt.Errorf("relative file_read path %q escapes remote bundle directory", filePath)
			}
			rp = joined
		}
		return m.sshMgr.ReadBytes(ctx, hostID, rp, maxFileReadBytes)
	}
	out := m.extractCustomNodeOutputs(prep.Def.Outputs, stdout, stderr, res.ExitCode, readFileFn, extraSecrets)
	out["hostId"] = hostID
	out["customNodeId"] = prep.Def.ID

	logs := m.scrubWithExtras(fmt.Sprintf("custom.node[%s] host=%s exit=%d\n%s", prep.Def.ID, hostID, res.ExitCode, strings.TrimSpace(stdout+"\n"+stderr)), extraSecrets)
	if execErr != nil || res.ExitCode != 0 {
		errMsg := stderr
		if execErr != nil {
			errMsg = execErr.Error()
		}
		if strings.TrimSpace(errMsg) == "" {
			errMsg = fmt.Sprintf("exit code %d", res.ExitCode)
		}
		return blocks.StepOutput{
			Status:     "error",
			OutPort:    "error",
			Output:     out,
			Logs:       logs,
			Error:      m.scrubWithExtras(errMsg, extraSecrets),
			ZeroWrite:  !mutating,
			ZeroTokens: true,
		}, nil
	}
	return blocks.StepOutput{
		Status:     "pass",
		OutPort:    "out",
		Output:     out,
		Logs:       logs,
		ZeroWrite:  !mutating,
		ZeroTokens: true,
	}, nil
}

func (m *Manager) executeCustomScriptLocal(
	ctx context.Context,
	n Node,
	st WorkflowState,
	prep customNodePrepared,
	editedCmd string,
) (blocks.StepOutput, error) {
	resolvedEnv, resolvedArgs, extraSecrets, wipeSecrets, err := m.resolveEnvSecrets(ctx, prep.RawEnv, prep.CLIArgs)
	if err != nil {
		return blocks.StepOutput{Status: "error", OutPort: "error", Error: m.scrubStr(err.Error())}, nil
	}
	defer wipeSecrets()

	src := prep.Def.Runner.Source
	if src == nil {
		return blocks.StepOutput{Status: "error", OutPort: "error", Error: "custom.node: missing runner.source"}, nil
	}

	execCtx, cancel := context.WithTimeout(ctx, time.Duration(prep.TimeoutSec)*time.Second)
	defer cancel()

	var (
		workDir  string
		cmdBin   string
		cmdArgs  []string
		tempDirs []string
	)
	defer func() {
		for _, td := range tempDirs {
			_ = os.RemoveAll(td)
		}
	}()

	switch strings.TrimSpace(src.Kind) {
	case "inline":
		inlineCmd := strings.TrimSpace(src.InlineScript)
		if strings.TrimSpace(editedCmd) != "" {
			inlineCmd = strings.TrimSpace(editedCmd)
		}
		// Pure-Go cross-platform echo shortcut for lightweight deterministic inline tests/defaults
		if strings.HasPrefix(inlineCmd, "echo ") && !strings.ContainsAny(inlineCmd, "\n\r;|&`$") {
			payload := strings.TrimSpace(strings.TrimPrefix(inlineCmd, "echo "))
			stdout := m.scrubWithExtras(payload+"\n", extraSecrets)
			m.emitStepLog(st.RunID, n.ID, "stdout", stdout, extraSecrets)
			out := m.extractCustomNodeOutputs(prep.Def.Outputs, stdout, "", 0, nil, extraSecrets)
			out["customNodeId"] = prep.Def.ID
			return blocks.StepOutput{
				Status:     "pass",
				OutPort:    "out",
				Output:     out,
				Logs:       m.scrubWithExtras(fmt.Sprintf("custom.node[%s] local builtin echo exit=0\n%s", prep.Def.ID, strings.TrimSpace(stdout)), extraSecrets),
				ZeroWrite:  true,
				ZeroTokens: true,
			}, nil
		}
		cmdBin, cmdArgs = resolveLocalInlineCommand(src.Interpreter, inlineCmd, resolvedArgs)

	case "local_file":
		absPath, err := filepath.Abs(strings.TrimSpace(src.LocalPath))
		if err != nil {
			return blocks.StepOutput{Status: "error", OutPort: "error", Error: err.Error()}, nil
		}
		rawBytes, liveSHA, rerr := readLocalScriptFile(absPath, false)
		if rerr != nil {
			return blocks.StepOutput{Status: "error", OutPort: "error", Error: m.scrubWithExtras(rerr.Error(), extraSecrets)}, nil
		}
		if expectedSHA := strings.TrimSpace(prep.ScriptSHA256); expectedSHA != "" && !strings.EqualFold(expectedSHA, liveSHA) {
			return blocks.StepOutput{
				Status:    "error",
				OutPort:   "error",
				Error:     fmt.Sprintf("local_file SHA-256 changed before execution (expected=%s live=%s)", shortSHA(expectedSHA), shortSHA(liveSHA)),
				ZeroWrite: true,
			}, nil
		}
		workDir = filepath.Dir(absPath)
		m.emitStepLog(st.RunID, n.ID, "system", fmt.Sprintf("[local_file] executing %s (sha256=%s)\n", filepath.Base(absPath), shortSHA(liveSHA)), extraSecrets)
		cmdBin, cmdArgs = resolveLocalFileCommand(src.Interpreter, absPath, rawBytes, resolvedArgs)

	case "local_bundle":
		absDir, err := filepath.Abs(strings.TrimSpace(src.LocalDir))
		if err != nil {
			return blocks.StepOutput{Status: "error", OutPort: "error", Error: err.Error()}, nil
		}
		info, serr := os.Stat(absDir)
		if serr != nil || !info.IsDir() {
			return blocks.StepOutput{Status: "error", OutPort: "error", Error: fmt.Sprintf("local_bundle directory %q not found", absDir)}, nil
		}
		workDir = absDir
		entry := strings.TrimSpace(src.EntryCommand)
		if strings.TrimSpace(editedCmd) != "" {
			entry = strings.TrimSpace(editedCmd)
		}
		cmdBin, cmdArgs = resolveLocalInlineCommand(src.Interpreter, entry, resolvedArgs)

	case "remote_url":
		if strings.EqualFold(strings.TrimSpace(src.RemoteKind), "git_repo") {
			tmpDir, cerr := m.cloneGitRepoToTemp(execCtx, src.URL, src.GitRef)
			if cerr != nil {
				return blocks.StepOutput{Status: "error", OutPort: "error", Error: m.scrubWithExtras(cerr.Error(), extraSecrets)}, nil
			}
			tempDirs = append(tempDirs, tmpDir)
			// Validate cloned repo against symlink escapes & verify expectedSha256 if pinned!
			_, _, _, bundleDigest, perr := PackLocalBundle(tmpDir, src.IgnorePatterns, src.ShouldConvertCRLFToLF())
			if perr != nil {
				return blocks.StepOutput{Status: "error", OutPort: "error", Error: m.scrubWithExtras(perr.Error(), extraSecrets)}, nil
			}
			if exp := strings.TrimSpace(src.ExpectedSHA256); exp != "" && !strings.EqualFold(exp, bundleDigest) {
				return blocks.StepOutput{
					Status:    "error",
					OutPort:   "error",
					Error:     fmt.Sprintf("git_repo bundle SHA-256 mismatch: expected %s, got %s", exp, bundleDigest),
					ZeroWrite: true,
				}, nil
			}
			workDir = tmpDir
			entry := strings.TrimSpace(src.EntryCommand)
			if strings.TrimSpace(editedCmd) != "" {
				entry = strings.TrimSpace(editedCmd)
			}
			if entry == "" {
				entry = "sh ./install.sh"
			}
			cmdBin, cmdArgs = resolveLocalInlineCommand(src.Interpreter, entry, resolvedArgs)
		} else {
			scriptBytes, liveSHA, ferr := m.fetchRemoteScript(execCtx, src.URL, src.ExpectedSHA256)
			if ferr != nil {
				return blocks.StepOutput{Status: "error", OutPort: "error", Error: m.scrubWithExtras(ferr.Error(), extraSecrets)}, nil
			}
			tmpDir, terr := os.MkdirTemp("", "rh-local-remote-*")
			if terr != nil {
				return blocks.StepOutput{Status: "error", OutPort: "error", Error: terr.Error()}, nil
			}
			tempDirs = append(tempDirs, tmpDir)
			ext := filepath.Ext(src.URL)
			if ext == "" || len(ext) > 8 || strings.ContainsAny(ext, `/\?&# `) {
				ext = ".sh"
			}
			scriptFile := filepath.Join(tmpDir, "script"+ext)
			if werr := os.WriteFile(scriptFile, scriptBytes, 0o700); werr != nil {
				return blocks.StepOutput{Status: "error", OutPort: "error", Error: werr.Error()}, nil
			}
			workDir = tmpDir
			m.emitStepLog(st.RunID, n.ID, "system", fmt.Sprintf("[remote_url] fetched sha256=%s -> running locally\n", shortSHA(liveSHA)), extraSecrets)
			cmdBin, cmdArgs = resolveLocalFileCommand(src.Interpreter, scriptFile, scriptBytes, resolvedArgs)
		}
	default:
		return blocks.StepOutput{Status: "error", OutPort: "error", Error: fmt.Sprintf("unsupported script source kind %q", src.Kind)}, nil
	}

	cmd := exec.CommandContext(execCtx, cmdBin, cmdArgs...)
	if workDir != "" {
		cmd.Dir = workDir
	}
	envList := append([]string(nil), os.Environ()...)
	for k, v := range resolvedEnv {
		envList = append(envList, k+"="+v)
	}
	cmd.Env = envList

	stdoutPipe, errOut := cmd.StdoutPipe()
	stderrPipe, errErr := cmd.StderrPipe()
	if errOut != nil || errErr != nil {
		return blocks.StepOutput{Status: "error", OutPort: "error", Error: "failed to attach local process pipes"}, nil
	}

	if startErr := cmd.Start(); startErr != nil {
		return blocks.StepOutput{Status: "error", OutPort: "error", Error: m.scrubWithExtras(startErr.Error(), extraSecrets)}, nil
	}

	var (
		stdoutBuf bytes.Buffer
		stderrBuf bytes.Buffer
		wg        sync.WaitGroup
	)
	const maxCap = 256 * 1024
	pump := func(r io.Reader, dst *bytes.Buffer, streamName string) {
		defer wg.Done()
		var (
			pending      bytes.Buffer
			inPEM        bool
			pemTruncated bool
			pemBuffer    bytes.Buffer
			readBuf      = make([]byte, 4096)
		)
		for {
			nRead, rerr := r.Read(readBuf)
			if nRead > 0 {
				p := readBuf[:nRead]
				if dst.Len() < maxCap {
					rem := maxCap - dst.Len()
					if len(p) > rem {
						dst.Write(p[:rem])
					} else {
						dst.Write(p)
					}
				}
				pending.Write(p)
				for {
					data := pending.Bytes()
					idx := bytes.IndexByte(data, '\n')
					if idx < 0 {
						if inPEM && pending.Len() >= 16384 {
							pending.Reset()
							if !pemTruncated {
								m.emitStepLog(st.RunID, n.ID, streamName, "[REDACTED_SECRET]\n", extraSecrets)
								pemTruncated = true
							}
							pemBuffer.Reset()
						} else if !inPEM && pending.Len() >= 2048 {
							chunk := pending.String()
							pending.Reset()
							if strings.Contains(chunk, "-----BEGIN ") {
								inPEM = true
								pemTruncated = false
								pemBuffer.Reset()
								pemBuffer.WriteString(chunk)
							} else {
								m.emitStepLog(st.RunID, n.ID, streamName, chunk, extraSecrets)
							}
						}
						break
					}
					line := string(data[:idx+1])
					pending.Next(idx + 1)
					if !inPEM && strings.Contains(line, "-----BEGIN ") {
						inPEM = true
						pemTruncated = false
						pemBuffer.Reset()
						pemBuffer.WriteString(line)
						continue
					}
					if inPEM {
						if strings.Contains(line, "-----END ") {
							if !pemTruncated {
								pemBuffer.WriteString(line)
								m.emitStepLog(st.RunID, n.ID, streamName, pemBuffer.String(), extraSecrets)
							}
							pemBuffer.Reset()
							inPEM = false
							pemTruncated = false
						} else if !pemTruncated {
							pemBuffer.WriteString(line)
							if pemBuffer.Len() >= 16384 {
								m.emitStepLog(st.RunID, n.ID, streamName, "[REDACTED_SECRET]\n", extraSecrets)
								pemBuffer.Reset()
								pemTruncated = true
							}
						}
						continue
					}
					m.emitStepLog(st.RunID, n.ID, streamName, line, extraSecrets)
				}
			}
			if rerr != nil {
				if inPEM {
					if !pemTruncated {
						if pending.Len() > 0 {
							pemBuffer.Write(pending.Bytes())
						}
						if pemBuffer.Len() > 0 {
							m.emitStepLog(st.RunID, n.ID, streamName, pemBuffer.String(), extraSecrets)
						}
					}
				} else if pending.Len() > 0 {
					m.emitStepLog(st.RunID, n.ID, streamName, pending.String(), extraSecrets)
				}
				return
			}
		}
	}
	wg.Add(2)
	go pump(stdoutPipe, &stdoutBuf, "stdout")
	go pump(stderrPipe, &stderrBuf, "stderr")
	wg.Wait()

	runErr := cmd.Wait()
	exitCode := 0
	if runErr != nil {
		var ee *exec.ExitError
		if errors.As(runErr, &ee) {
			exitCode = ee.ExitCode()
		} else {
			exitCode = -1
		}
	}

	stdout := m.scrubWithExtras(stdoutBuf.String(), extraSecrets)
	stderr := m.scrubWithExtras(stderrBuf.String(), extraSecrets)

	readLocalFileFn := func(filePath string) ([]byte, error) {
		fp := strings.TrimSpace(filePath)
		if fp == "" || strings.ContainsRune(fp, 0) {
			return nil, errors.New("empty file_read path")
		}
		if !filepath.IsAbs(fp) {
			if workDir == "" {
				return nil, fmt.Errorf("relative file_read %q requires working directory", fp)
			}
			joined := filepath.Join(workDir, fp)
			if !isSubPath(workDir, joined) {
				return nil, fmt.Errorf("file_read path %q escapes working directory", fp)
			}
			resolvedRoot, rerr1 := filepath.EvalSymlinks(workDir)
			resolvedTarget, rerr2 := filepath.EvalSymlinks(joined)
			if rerr1 != nil || rerr2 != nil || !isSubPath(resolvedRoot, resolvedTarget) {
				return nil, fmt.Errorf("file_read path %q escapes working directory via symlink", fp)
			}
			fp = resolvedTarget
		}
		f, ferr := os.Open(fp)
		if ferr != nil {
			return nil, ferr
		}
		defer f.Close()
		return io.ReadAll(io.LimitReader(f, maxFileReadBytes))
	}

	out := m.extractCustomNodeOutputs(prep.Def.Outputs, stdout, stderr, exitCode, readLocalFileFn, extraSecrets)
	out["customNodeId"] = prep.Def.ID

	logs := m.scrubWithExtras(fmt.Sprintf("custom.node[%s] local exit=%d\n%s", prep.Def.ID, exitCode, strings.TrimSpace(stdout+"\n"+stderr)), extraSecrets)
	if runErr != nil || exitCode != 0 {
		errMsg := stderr
		if strings.TrimSpace(errMsg) == "" && runErr != nil {
			errMsg = runErr.Error()
		}
		if strings.TrimSpace(errMsg) == "" {
			errMsg = fmt.Sprintf("exit code %d", exitCode)
		}
		return blocks.StepOutput{
			Status:     "error",
			OutPort:    "error",
			Output:     out,
			Logs:       logs,
			Error:      m.scrubWithExtras(errMsg, extraSecrets),
			ZeroWrite:  prep.Def.RiskLevel == "read_only",
			ZeroTokens: true,
		}, nil
	}
	return blocks.StepOutput{
		Status:     "pass",
		OutPort:    "out",
		Output:     out,
		Logs:       logs,
		ZeroWrite:  prep.Def.RiskLevel == "read_only",
		ZeroTokens: true,
	}, nil
}

func (m *Manager) executeCustomSubflow(
	ctx context.Context,
	n Node,
	st WorkflowState,
	prep customNodePrepared,
) (blocks.StepOutput, error) {
	subWFID := strings.TrimSpace(prep.Def.Runner.SubflowWorkflowID)
	if subWFID == "" {
		return blocks.StepOutput{Status: "error", OutPort: "error", Error: "subflow runner missing subflowWorkflowId"}, nil
	}

	// Recursion & depth guard
	stack, _ := ctx.Value(subflowStackKey).([]string)
	if len(stack) == 0 && strings.TrimSpace(st.WorkflowID) != "" {
		stack = []string{strings.TrimSpace(st.WorkflowID)}
	}
	for _, seen := range stack {
		if seen == subWFID {
			return blocks.StepOutput{
				Status:  "error",
				OutPort: "error",
				Error:   fmt.Sprintf("%v: %s already active in call stack %v", ErrSubflowCycle, subWFID, stack),
			}, nil
		}
	}
	if len(stack) >= maxSubflowDepth {
		return blocks.StepOutput{
			Status:  "error",
			OutPort: "error",
			Error:   fmt.Sprintf("%v: max subflow nesting depth (%d) exceeded", ErrSubflowCycle, maxSubflowDepth),
		}, nil
	}
	nextStack := append(append([]string(nil), stack...), subWFID)
	subCtx := context.WithValue(ctx, subflowStackKey, nextStack)

	subDef, err := m.GetWorkflow(subCtx, subWFID)
	if err != nil {
		return blocks.StepOutput{Status: "error", OutPort: "error", Error: fmt.Sprintf("load subflow %q: %v", subWFID, err)}, nil
	}
	rep := m.ValidateWorkflow(subDef)
	if !rep.Valid {
		return blocks.StepOutput{Status: "error", OutPort: "error", Error: fmt.Sprintf("subflow %q DAG invalid: %+v", subWFID, rep.Issues)}, nil
	}

	// Build subflow inputs from parent inputs + resolved custom node inputs + subflowInputMap
	subInputs := make(map[string]any)
	for k, v := range prep.InputValues {
		subInputs[k] = v
	}
	vars := m.buildVarsFromState(st, n.Config)
	for k, expr := range prep.Def.Runner.SubflowInputMap {
		if strings.Contains(expr, "{{") {
			if interp, ierr := InterpolateString(expr, vars); ierr == nil {
				subInputs[k] = interp
			} else {
				subInputs[k] = expr
			}
		} else {
			subInputs[k] = expr
		}
	}
	hostIDs := decodeStringSliceJSON(st.HostIDsJSON)
	if prep.HostID != "" {
		subInputs["targetHostId"] = prep.HostID
		if len(hostIDs) == 0 {
			hostIDs = []string{prep.HostID}
		}
	}

	subGraph, err := m.compileEinoGraph(subCtx, subDef, "", nil, 48)
	if err != nil {
		return blocks.StepOutput{Status: "error", OutPort: "error", Error: fmt.Sprintf("compile subflow %q: %v", subWFID, err)}, nil
	}
	subInit := newInitialWorkflowState(
		st.RunID, subDef.ID, subDef.Name, "subflow", subDef.DefaultFailPolicy,
		subInputs, hostIDs, nil, nil, nil, "", 0, 0,
	)
	subOutSt, runErr := subGraph.Invoke(subCtx, subInit)
	subSteps := decodeStepsJSON(subOutSt.StepsJSON)
	subArts := decodeArtifactsJSON(subOutSt.ArtifactsJSON)

	out := map[string]any{
		"subflowWorkflowId": subWFID,
		"steps":             m.scrubAny(subSteps),
		"artifacts":         m.scrubAny(subArts),
		"lastNodeId":        subOutSt.LastNodeID,
		"lastStatus":        subOutSt.LastStatus,
	}
	// Flatten last step output keys for convenient downstream access
	if lastEntry, ok := subSteps[subOutSt.LastNodeID]; ok {
		if om, ok2 := lastEntry["output"].(map[string]any); ok2 {
			for k, v := range om {
				if _, exists := out[k]; !exists {
					out[k] = v
				}
			}
		}
	}
	if runErr != nil || subOutSt.LastStatus == "error" || subOutSt.LastStatus == "fail" || subOutSt.ErrorText != "" {
		errMsg := subOutSt.ErrorText
		if runErr != nil {
			errMsg = runErr.Error()
		}
		if strings.TrimSpace(errMsg) == "" {
			errMsg = "subflow execution failed"
		}
		return blocks.StepOutput{
			Status:     "error",
			OutPort:    "error",
			Output:     out,
			Logs:       fmt.Sprintf("subflow %s failed: %s", subWFID, m.scrubStr(errMsg)),
			Error:      m.scrubStr(errMsg),
			ZeroTokens: subOutSt.ZeroTokens,
		}, nil
	}
	return blocks.StepOutput{
		Status:     "pass",
		OutPort:    "out",
		Output:     out,
		Logs:       fmt.Sprintf("subflow %s completed (%d step(s))", subWFID, len(subSteps)),
		ZeroTokens: subOutSt.ZeroTokens,
	}, nil
}

func (m *Manager) extractCustomNodeOutputs(
	specs []CustomNodeOutputSpec,
	stdout, stderr string,
	exitCode int,
	readFileFn func(filePath string) ([]byte, error),
	extraSecrets []string,
) map[string]any {
	out := map[string]any{
		"stdout":   stdout,
		"stderr":   stderr,
		"exitCode": exitCode,
	}
	var allSensitiveKeys []string
	for _, spec := range specs {
		allSensitiveKeys = append(allSensitiveKeys, spec.SensitiveKeys...)
	}
	parsedJSON := parseBestEffortJSONObj(stdout)
	if parsedJSON != nil {
		cleanedJSON := stripSensitiveKeysAny(parsedJSON, allSensitiveKeys)
		out["json"] = m.scrubAnyWithExtras(cleanedJSON, extraSecrets)
	}

	for _, spec := range specs {
		switch strings.TrimSpace(spec.Extractor) {
		case "stdout":
			out[spec.Key] = stdout
		case "exit_code":
			out[spec.Key] = exitCode
		case "stdout_json":
			var val any
			if parsedJSON != nil {
				if strings.TrimSpace(spec.Path) == "" {
					val = parsedJSON
				} else {
					val = blocks.ExtractJSONPath(parsedJSON, spec.Path)
				}
			}
			val = stripSensitiveKeysAny(val, spec.SensitiveKeys)
			out[spec.Key] = m.scrubAnyWithExtras(val, extraSecrets)
		case "stdout_regex":
			if re, err := regexp.Compile(spec.Pattern); err == nil {
				if matches := re.FindStringSubmatch(stdout); len(matches) > 0 {
					chosen := matches[0]
					if len(matches) > 1 {
						chosen = matches[1]
					}
					out[spec.Key] = m.scrubWithExtras(chosen, extraSecrets)
				}
			}
		case "file_read":
			if readFileFn == nil {
				continue
			}
			raw, rerr := readFileFn(spec.FilePath)
			if rerr != nil {
				continue
			}
			text := m.scrubWithExtras(string(raw), extraSecrets)
			if spec.Type == "json" || spec.Type == "metrics_table" {
				var js any
				if json.Unmarshal([]byte(text), &js) == nil {
					js = stripSensitiveKeysAny(js, spec.SensitiveKeys)
					out[spec.Key] = m.scrubAnyWithExtras(js, extraSecrets)
					continue
				}
			}
			out[spec.Key] = text
		}
	}
	return out
}

func (m *Manager) scrubAnyWithExtras(v any, extras []string) any {
	if m != nil && m.vault != nil {
		return m.vault.ScrubAny(v, extras...)
	}
	if len(extras) == 0 || v == nil {
		return v
	}
	var walk func(x any) any
	walk = func(x any) any {
		switch tv := x.(type) {
		case string:
			return m.scrubWithExtras(tv, extras)
		case map[string]any:
			cp := make(map[string]any, len(tv))
			for k, val := range tv {
				cp[k] = walk(val)
			}
			return cp
		case []any:
			cp := make([]any, len(tv))
			for i, it := range tv {
				cp[i] = walk(it)
			}
			return cp
		default:
			return x
		}
	}
	return walk(v)
}

var defaultRedactedOutputKeys = map[string]bool{
	"private_key":       true,
	"privatekey":        true,
	"privkey":           true,
	"secret_key":        true,
	"secretkey":         true,
	"client_secret":     true,
	"password":          true,
	"passwd":            true,
	"passphrase":        true,
	"root_password":     true,
	"access_token":      true,
	"refresh_token":     true,
	"auth_token":        true,
	"api_key":           true,
	"apikey":            true,
	"ssh_private_key":   true,
	"tls_private_key":   true,
	"reality_priv_key":  true,
	"realityprivatekey": true,
}

func stripSensitiveKeysAny(v any, extraKeys []string) any {
	if v == nil {
		return nil
	}
	extraSet := make(map[string]bool, len(extraKeys))
	for _, k := range extraKeys {
		lk := strings.ToLower(strings.TrimSpace(k))
		if lk != "" {
			extraSet[lk] = true
		}
	}
	var walk func(x any) any
	walk = func(x any) any {
		switch tv := x.(type) {
		case map[string]any:
			cp := make(map[string]any, len(tv))
			for k, val := range tv {
				lk := strings.ToLower(strings.TrimSpace(k))
				if defaultRedactedOutputKeys[lk] || extraSet[lk] || strings.Contains(lk, "private_key") || strings.Contains(lk, "privatekey") {
					cp[k] = "[REDACTED]"
					continue
				}
				cp[k] = walk(val)
			}
			return cp
		case []any:
			out := make([]any, len(tv))
			for i, it := range tv {
				out[i] = walk(it)
			}
			return out
		case string:
			if strings.Contains(tv, "-----BEGIN ") && strings.Contains(tv, "PRIVATE KEY-----") {
				return "[REDACTED_PEM_KEY]"
			}
			return tv
		default:
			return x
		}
	}
	return walk(v)
}

func (m *Manager) fetchRemoteScript(ctx context.Context, rawURL, expectedSHA256 string) ([]byte, string, error) {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") {
		return nil, "", fmt.Errorf("invalid remote script URL %q", rawURL)
	}
	if u.User != nil {
		return nil, "", errors.New("embedded credentials in remote script URL are forbidden")
	}
	allowLoopback := blocks.AllowLoopbackHTTPForTest()
	if _, err := netsec.ValidatePublicURL(rawURL, allowLoopback); err != nil {
		return nil, "", err
	}
	client := netsec.NewSafeHTTPClient(45*time.Second, allowLoopback, nil, nil)
	if allowLoopback && m.httpClient != nil {
		client = m.httpClient
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, "", err
	}
	req.Header.Set("User-Agent", "RouteHelm-Workflow/1.0")
	resp, err := client.Do(req)
	if err != nil {
		return nil, "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, "", fmt.Errorf("fetch remote script failed: HTTP %d", resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxScriptFileBytes+1))
	if err != nil {
		return nil, "", err
	}
	if int64(len(data)) > maxScriptFileBytes {
		return nil, "", fmt.Errorf("remote script exceeds 16 MiB size cap")
	}
	sum := sha256.Sum256(data)
	liveSHA := hex.EncodeToString(sum[:])
	if exp := strings.TrimSpace(expectedSHA256); exp != "" && !strings.EqualFold(exp, liveSHA) {
		return nil, liveSHA, fmt.Errorf("remote script SHA-256 mismatch: expected %s, got %s", exp, liveSHA)
	}
	return data, liveSHA, nil
}

func (m *Manager) cloneGitRepoToTemp(ctx context.Context, rawURL, gitRef string) (string, error) {
	cleanURL := strings.TrimSpace(rawURL)
	u, err := url.Parse(cleanURL)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") {
		return "", fmt.Errorf("git_repo requires an https:// or http:// URL")
	}
	if u.User != nil {
		return "", errors.New("embedded credentials in git_repo URL are forbidden")
	}
	if _, err := netsec.ValidatePublicURL(cleanURL, blocks.AllowLoopbackHTTPForTest()); err != nil {
		return "", err
	}
	ref := strings.TrimSpace(gitRef)
	if ref != "" {
		if strings.HasPrefix(ref, "-") || strings.Contains(ref, "..") || !reSafeGitRef.MatchString(ref) {
			return "", fmt.Errorf("invalid gitRef %q", ref)
		}
	}
	tmpDir, err := os.MkdirTemp("", "rh-git-*")
	if err != nil {
		return "", err
	}
	cloneCtx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	args := []string{"clone", "--depth", "1"}
	if ref != "" {
		args = append(args, "--branch", ref)
	}
	args = append(args, "--", cleanURL, tmpDir)
	cmd := exec.CommandContext(cloneCtx, "git", args...)
	cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0")
	if out, cerr := cmd.CombinedOutput(); cerr != nil {
		_ = os.RemoveAll(tmpDir)
		return "", fmt.Errorf("git clone failed: %s (%v)", m.scrubStr(strings.TrimSpace(string(out))), cerr)
	}
	return tmpDir, nil
}

func readLocalScriptFile(p string, convertCRLF bool) ([]byte, string, error) {
	absPath, err := filepath.Abs(strings.TrimSpace(p))
	if err != nil {
		return nil, "", err
	}
	info, err := os.Stat(absPath)
	if err != nil {
		return nil, "", fmt.Errorf("stat local_file %q: %w", absPath, err)
	}
	if info.IsDir() {
		return nil, "", fmt.Errorf("local_file %q is a directory (use local_bundle instead)", absPath)
	}
	if info.Size() > maxScriptFileBytes {
		return nil, "", fmt.Errorf("local_file %q (%d bytes) exceeds 16 MiB cap", absPath, info.Size())
	}
	raw, err := os.ReadFile(absPath)
	if err != nil {
		return nil, "", err
	}
	sum := sha256.Sum256(raw)
	liveSHA := hex.EncodeToString(sum[:])
	if convertCRLF && !bytesContainsNUL(raw) && utf8.Valid(raw) {
		raw = bytes.ReplaceAll(raw, []byte("\r\n"), []byte("\n"))
	}
	return raw, liveSHA, nil
}

func resolveRemoteInterpreter(configured, filePath string, content []byte) string {
	switch strings.TrimSpace(configured) {
	case "sh", "bash", "python3", "node":
		return strings.TrimSpace(configured)
	}
	det := detectInterpreterFromPathAndBytes(filePath, content)
	switch det {
	case "bash", "python3", "node", "sh":
		return det
	default:
		return "sh"
	}
}

func resolveLocalFileCommand(configured, absPath string, content []byte, extraArgs []string) (string, []string) {
	interp := strings.TrimSpace(configured)
	if interp == "" || interp == "auto" {
		interp = detectInterpreterFromPathAndBytes(absPath, content)
	}
	switch interp {
	case "pwsh":
		bin := "pwsh"
		if _, err := exec.LookPath("pwsh"); err != nil && runtime.GOOS == "windows" {
			bin = "powershell"
		}
		args := append([]string{"-NoProfile", "-ExecutionPolicy", "Bypass", "-File", absPath}, extraArgs...)
		return bin, args
	case "python3":
		bin := "python3"
		if _, err := exec.LookPath("python3"); err != nil {
			if _, err2 := exec.LookPath("python"); err2 == nil {
				bin = "python"
			}
		}
		return bin, append([]string{absPath}, extraArgs...)
	case "node":
		return "node", append([]string{absPath}, extraArgs...)
	case "bash":
		return "bash", append([]string{absPath}, extraArgs...)
	case "sh":
		return "sh", append([]string{absPath}, extraArgs...)
	default:
		return absPath, extraArgs
	}
}

func resolveLocalInlineCommand(configured, script string, extraArgs []string) (string, []string) {
	interp := strings.TrimSpace(configured)
	if interp == "" || interp == "auto" {
		if runtime.GOOS == "windows" {
			interp = "pwsh"
		} else {
			interp = "sh"
		}
	}
	switch interp {
	case "pwsh":
		bin := "pwsh"
		if _, err := exec.LookPath("pwsh"); err != nil && runtime.GOOS == "windows" {
			bin = "powershell"
		}
		return bin, []string{"-NoProfile", "-Command", script}
	case "python3":
		bin := "python3"
		if _, err := exec.LookPath("python3"); err != nil {
			if _, err2 := exec.LookPath("python"); err2 == nil {
				bin = "python"
			}
		}
		return bin, append([]string{"-c", script}, extraArgs...)
	case "node":
		return "node", append([]string{"-e", script}, extraArgs...)
	case "bash":
		if len(extraArgs) > 0 {
			return "bash", append([]string{"-c", script, "_"}, extraArgs...)
		}
		return "bash", []string{"-c", script}
	default:
		if len(extraArgs) > 0 {
			return "sh", append([]string{"-c", script, "_"}, extraArgs...)
		}
		return "sh", []string{"-c", script}
	}
}

func buildPOSIXEnvFile(env map[string]string) string {
	keys := make([]string, 0, len(env))
	for k := range env {
		if isValidEnvVarName(k) {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	var b strings.Builder
	for _, k := range keys {
		b.WriteString("export ")
		b.WriteString(k)
		b.WriteByte('=')
		b.WriteString(posixQuote(env[k]))
		b.WriteByte('\n')
	}
	return b.String()
}

func posixQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

func joinPOSIXArgs(args []string) string {
	if len(args) == 0 {
		return ""
	}
	var b strings.Builder
	for _, a := range args {
		b.WriteByte(' ')
		b.WriteString(posixQuote(a))
	}
	return b.String()
}

func randomHex(nBytes int) string {
	b := make([]byte, nBytes)
	if _, err := rand.Read(b); err != nil {
		return fmt.Sprintf("%d", time.Now().UnixNano())
	}
	return hex.EncodeToString(b)
}

func shortSHA(sha string) string {
	if len(sha) > 12 {
		return sha[:12]
	}
	if sha == "" {
		return "uncomputed"
	}
	return sha
}

func truncateOneLine(s string, maxLen int) string {
	one := strings.Join(strings.Fields(s), " ")
	if len(one) > maxLen {
		return one[:maxLen] + "..."
	}
	return one
}

func stringifyAnyValue(v any) string {
	if v == nil {
		return ""
	}
	switch x := v.(type) {
	case string:
		return x
	case bool:
		if x {
			return "true"
		}
		return "false"
	case float64:
		if x == float64(int64(x)) {
			return fmt.Sprintf("%d", int64(x))
		}
		return fmt.Sprintf("%v", x)
	default:
		return fmt.Sprintf("%v", x)
	}
}

func parseBestEffortJSONObj(stdout string) any {
	trimmed := strings.TrimSpace(stdout)
	if trimmed == "" {
		return nil
	}
	var parsed any
	if json.Unmarshal([]byte(trimmed), &parsed) == nil {
		return parsed
	}
	lines := strings.Split(trimmed, "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		line := strings.TrimSpace(lines[i])
		if line == "" {
			continue
		}
		if json.Unmarshal([]byte(line), &parsed) == nil {
			return parsed
		}
		if start := strings.IndexByte(line, '{'); start >= 0 {
			if end := strings.LastIndexByte(line, '}'); end > start {
				if json.Unmarshal([]byte(line[start:end+1]), &parsed) == nil {
					return parsed
				}
			}
		}
	}
	return nil
}
