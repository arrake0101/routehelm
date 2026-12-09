package agent_test

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	"routehelm/internal/agent"
	"routehelm/internal/config"
	"routehelm/internal/i18n"
	"routehelm/internal/probe"
	"routehelm/internal/ssh"
	"routehelm/internal/store"
	"routehelm/internal/testfixtures/agenthttp"
	"routehelm/internal/testfixtures/sshserver"
	"routehelm/internal/vault"
)

type sshPortAdapter struct {
	mgr *ssh.Manager
	st  *store.Store
}

func (a sshPortAdapter) ExecCommand(ctx context.Context, hostID, command string, opts agent.ExecBridgeOpts) (agent.ExecBridgeResult, error) {
	res, err := a.mgr.ExecCommand(ctx, hostID, command, ssh.ExecOptions{
		Timeout:        opts.Timeout,
		MaxOutputBytes: opts.MaxOutputBytes,
		Mutating:       opts.Mutating,
	})
	return agent.ExecBridgeResult{
		HostID:     res.HostID,
		Command:    res.Command,
		ExitCode:   res.ExitCode,
		Stdout:     res.Stdout,
		Stderr:     res.Stderr,
		DurationMs: res.DurationMs,
		Truncated:  res.Truncated,
	}, err
}

func (a sshPortAdapter) ReadTextPreview(ctx context.Context, hostID, remotePath string) (agent.SFTPPreviewResult, error) {
	res, err := a.mgr.ReadTextPreview(ctx, hostID, remotePath, 64*1024)
	return agent.SFTPPreviewResult{
		Path:     res.Path,
		Size:     res.Size,
		Content:  res.Content,
		IsBinary: res.IsBinary,
		TooLarge: res.TooLarge,
	}, err
}

func (a sshPortAdapter) SaveTextFile(ctx context.Context, hostID, remotePath, content string, createBackup bool) (agent.SFTPSaveResult, error) {
	res, err := a.mgr.SaveTextFile(ctx, hostID, remotePath, content, createBackup)
	return agent.SFTPSaveResult{
		Path:       res.Path,
		BackupPath: res.BackupPath,
		Bytes:      res.Bytes,
	}, err
}

func (a sshPortAdapter) RunProbe(ctx context.Context, hostID string) (any, error) {
	return probe.RunHostProbe(ctx, a.mgr, a.st, hostID)
}

type testHarness struct {
	homeDir string
	st      *store.Store
	v       *vault.Vault
	cfg     *config.Manager
	sshMgr  *ssh.Manager
	sshSrv  *sshserver.Server
	httpSrv *agenthttp.Server
	mgr     *agent.Manager

	mu           sync.Mutex
	events       []string
	streamEvents []agent.StreamEvent
}

func newTestHarness(t *testing.T) *testHarness {
	t.Helper()
	ctx := context.Background()
	homeDir := t.TempDir()

	st, err := store.Open(filepath.Join(homeDir, "routehelm.db"))
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	v, err := vault.OpenWithKey(st.DB(), []byte("0123456789abcdef0123456789abcdef"))
	if err != nil {
		t.Fatalf("vault.OpenWithKey: %v", err)
	}

	cfg, err := config.NewManager(filepath.Join(homeDir, "settings.json"))
	if err != nil {
		t.Fatalf("config.NewManager: %v", err)
	}
	v.SetSettingsRefScanner(cfg.VaultRefScanner())

	eng, err := i18n.NewEngine(filepath.Join(homeDir, "locales"), nil)
	if err != nil {
		t.Fatalf("i18n.NewEngine: %v", err)
	}

	sshSrv, err := sshserver.NewServer(t.TempDir())
	if err != nil {
		t.Fatalf("sshserver.NewServer: %v", err)
	}
	t.Cleanup(func() { _ = sshSrv.Close() })

	httpSrv, err := agenthttp.NewServer()
	if err != nil {
		t.Fatalf("agenthttp.NewServer: %v", err)
	}
	t.Cleanup(func() { _ = httpSrv.Close() })

	t.Setenv("ROUTEHELM_MAGPIE_URL", httpSrv.MagpieURL())
	t.Setenv("ROUTEHELM_MODELSDEV_URL", httpSrv.ModelsDevURL())

	pwMeta, err := v.Store(ctx, vault.ScopeSSH, "JP Password", vault.KindSSHPassword, vault.SecretPayload{
		Secret:   sshserver.DefaultTestPassword,
		Username: "root",
	})
	if err != nil {
		t.Fatalf("v.Store ssh pw: %v", err)
	}
	rsaMeta, err := v.Store(ctx, vault.ScopeSSH, "SG RSA", vault.KindSSHPrivateKey, vault.SecretPayload{
		Secret:   sshSrv.ClientRSAPrivateKeyPEM(),
		Username: "ubuntu",
	})
	if err != nil {
		t.Fatalf("v.Store ssh rsa: %v", err)
	}
	for _, h := range []store.HostRecord{
		{ID: "jp-tokyo-01", Name: "JP-Tokyo-01", Host: "127.0.0.1", Port: sshSrv.Port("jp-tokyo-01"), Username: "root", CredRef: pwMeta.Ref},
		{ID: "sg-bgp-02", Name: "SG-BGP-02", Host: "127.0.0.1", Port: sshSrv.Port("sg-bgp-02"), Username: "ubuntu", CredRef: rsaMeta.Ref},
	} {
		if err := st.UpsertHost(ctx, h); err != nil {
			t.Fatalf("UpsertHost: %v", err)
		}
	}

	sshMgr := ssh.NewManager(st, v, cfg, nil, nil)
	t.Cleanup(func() { _ = sshMgr.CloseAll() })

	h := &testHarness{
		homeDir: homeDir,
		st:      st,
		v:       v,
		cfg:     cfg,
		sshMgr:  sshMgr,
		sshSrv:  sshSrv,
		httpSrv: httpSrv,
	}

	h.mgr = agent.NewManager(
		homeDir,
		st,
		v,
		cfg,
		eng,
		sshPortAdapter{mgr: sshMgr, st: st},
		func(_, _ string, _ int) []agent.LogEntryView {
			return []agent.LogEntryView{{ID: "l1", Category: "system", Level: "error", Source: "sing-box", Message: "TLS handshake timeout"}}
		},
		func(ev string, payload any) {
			h.mu.Lock()
			h.events = append(h.events, ev)
			if ev == "agent:stream" {
				if se, ok := payload.(agent.StreamEvent); ok {
					h.streamEvents = append(h.streamEvents, se)
				}
			}
			h.mu.Unlock()
		},
		nil,
	)
	t.Cleanup(func() { _ = h.mgr.Close() })
	return h
}

func TestMagpieModelsDevFailoverAndZeroLeak(t *testing.T) {
	h := newTestHarness(t)
	ctx := context.Background()

	// 1. Magpie probe succeeds when running, fails gracefully when stopped
	mp := h.mgr.ProbeMagpie(ctx)
	if !mp.Detected || len(mp.Models) == 0 {
		t.Fatalf("expected Magpie detected, got %+v", mp)
	}
	if err := h.httpSrv.SetMagpieRunning(false); err != nil {
		t.Fatalf("SetMagpieRunning(false): %v", err)
	}
	mpOff := h.mgr.ProbeMagpie(ctx)
	if mpOff.Detected {
		t.Fatalf("expected Magpie offline after stop, got %+v", mpOff)
	}

	// 2. models.dev sync -> 7 providers; HTTP 500 & malformed_json retain offline cache
	cat := h.mgr.SyncModelsDev(ctx)
	if cat.Source != "online" || cat.ProviderCount < 7 || cat.SyncWarning != "" {
		t.Fatalf("expected online 7-provider sync, got %+v", cat)
	}
	h.httpSrv.SetModelsDevMode("http500")
	catFallback := h.mgr.SyncModelsDev(ctx)
	if catFallback.SyncWarning == "" || catFallback.ProviderCount < 7 {
		t.Fatalf("expected sync warning + preserved 7 providers, got %+v", catFallback)
	}
	h.httpSrv.SetModelsDevMode("malformed_json")
	catMalformed := h.mgr.SyncModelsDev(ctx)
	if catMalformed.SyncWarning == "" || catMalformed.ProviderCount < 7 {
		t.Fatalf("expected malformed warning + preserved providers, got %+v", catMalformed)
	}

	// 3. Configure opencode-go (primary, OAI) -> 503 failover to custom-anth (Anthropic SSE)
	const oaiSecret = "sk-test-ocgo-secret-999"
	const anthSecret = "sk-test-anth-secret-777"
	oaiMeta, err := h.v.Store(ctx, vault.ScopeProviders, "ocgo-key", vault.KindLLMAPIKey, vault.SecretPayload{Secret: oaiSecret})
	if err != nil {
		t.Fatalf("store oai secret: %v", err)
	}
	anthMeta, err := h.v.Store(ctx, vault.ScopeProviders, "anth-key", vault.KindLLMAPIKey, vault.SecretPayload{Secret: anthSecret})
	if err != nil {
		t.Fatalf("store anth secret: %v", err)
	}

	h.httpSrv.RegisterSecrets([]agenthttp.SecretRule{
		{Value: oaiSecret, AllowedTarget: "oai", AllowedHeader: "Authorization"},
		{Value: anthSecret, AllowedTarget: "anthropic", AllowedHeader: "x-api-key"},
		{Value: sshserver.DefaultTestPassword, AllowedTarget: "", AllowedHeader: ""},
	})

	providers := map[string]config.ProviderConfig{
		"opencode-go": {
			Kind: "opencode-go", Endpoint: h.httpSrv.OpenAIURL(), SecretRef: oaiMeta.Ref, Enabled: true, Priority: 1, Models: []string{"claude-sonnet-4"},
		},
		"custom-anth": {
			Kind: "anthropic-compat", Endpoint: h.httpSrv.AnthropicURL(), SecretRef: anthMeta.Ref, Enabled: true, Priority: 2, Models: []string{"claude-sonnet-4"},
		},
	}
	patchOut, err := h.cfg.Patch(config.PatchRequest{
		Caller: "user",
		Ops: []config.PatchOp{
			{Path: "agent.providers", Value: providers},
			{Path: "agent.routing.primary", Value: "opencode-go"},
			{Path: "agent.routing.fallback", Value: "custom-anth"},
		},
	})
	if patchOut.HITLCard == nil {
		t.Fatalf("expected HITLCard for high-risk provider patch")
	}
	if _, err := h.cfg.ApprovePatch(patchOut.HITLCard.Token); err != nil {
		t.Fatalf("ApprovePatch: %v", err)
	}

	// Primary returns 503 -> failover to Anthropic SSE
	h.httpSrv.SetLLMRules([]agenthttp.LLMRule{
		{Target: "oai", Action: "http_error", StatusCode: 503, ErrorBody: "upstream overloaded"},
		{Target: "anthropic", Action: "stream_script", Script: []agenthttp.ScriptStep{
			{Kind: "reasoning", Text: "Analyzing failover"},
			{Kind: "text", Text: "Handled by Anthropic fallback."},
		}},
	})

	ack, err := h.mgr.SendMessage(ctx, agent.SendMessageInput{
		Prompt: "Check why auth failed with " + sshserver.DefaultTestPassword,
		HostIDs: []string{"jp-tokyo-01"},
	})
	if err != nil {
		t.Fatalf("SendMessage: %v", err)
	}
	if err := h.mgr.WaitRun(ctx, ack.RunID); err != nil {
		t.Fatalf("WaitRun: %v", err)
	}

	detail, err := h.mgr.GetSession(ctx, ack.SessionID)
	if err != nil || len(detail.Messages) < 2 {
		t.Fatalf("GetSession failed: %v %+v", err, detail)
	}
	last := detail.Messages[len(detail.Messages)-1]
	if last.ProviderID != "custom-anth" || !strings.Contains(last.PlainText, "Anthropic fallback") {
		t.Fatalf("expected failover to custom-anth, got %+v", last)
	}
	if violations := h.httpSrv.AssertNoLeaks(); len(violations) > 0 {
		t.Fatalf("FIX2-INSPECTOR detected secret leaks: %+v", violations)
	}
}

func TestCapabilityBusReadOnlyManualGuardAndMultiHostCanaryHITL(t *testing.T) {
	h := newTestHarness(t)
	ctx := context.Background()

	// Configure Magpie as primary
	if err := h.httpSrv.SetMagpieRunning(true); err != nil {
		t.Fatalf("SetMagpieRunning: %v", err)
	}

	// 1. Default 7/8 capabilities: SFTP is disabled -> sftp_write NOT in ToolDefinitions
	cfg := h.cfg.Get()
	for _, td := range agent.NewCapabilityRegistry(h.st, h.v, h.cfg, nil, nil, nil).ToolDefinitions(cfg) {
		if strings.HasPrefix(td.Name, "sftp_") {
			t.Fatalf("sftp tool %s should not be advertised when sftpTransfer=false", td.Name)
		}
	}

	// 2. Manual-only guard rejects Agent settings_patch on agent.capabilities.*
	hasToolFalse := false
	hasToolTrue := true
	h.httpSrv.SetLLMRules([]agenthttp.LLMRule{
		{
			Target:        "magpie",
			HasToolResult: &hasToolFalse,
			Action:        "stream_script",
			Script: []agenthttp.ScriptStep{
				{Kind: "tool_call", ToolCallID: "c1", ToolName: "settings_patch", Arguments: `{"ops":[{"path":"agent.capabilities.sftpTransfer","value":true}]}`},
				{Kind: "tool_call", ToolCallID: "c2", ToolName: "vps_facts_read", Arguments: `{"hostId":"jp-tokyo-01"}`},
			},
		},
		{
			Target:        "magpie",
			HasToolResult: &hasToolTrue,
			Action:        "stream_script",
			Script: []agenthttp.ScriptStep{
				{Kind: "text", Text: "Checked facts; capability change blocked by manual-only policy."},
			},
		},
	})

	ack1, err := h.mgr.SendMessage(ctx, agent.SendMessageInput{
		Prompt:  "Enable SFTP and read host",
		HostIDs: []string{"jp-tokyo-01"},
	})
	if err != nil {
		t.Fatalf("SendMessage: %v", err)
	}
	_ = h.mgr.WaitRun(ctx, ack1.RunID)
	if h.cfg.Get().Agent.Capabilities.SFTPTransfer {
		t.Fatalf("manual-only guard failed: SFTPTransfer was flipped!")
	}

	// 3. Multi-host canary HITL -> edit command -> approve canary host 1 -> approve host 2 -> verify sshserver audit
	h.httpSrv.SetLLMRules([]agenthttp.LLMRule{
		{
			Target:        "magpie",
			HasToolResult: &hasToolFalse,
			Action:        "stream_script",
			Script: []agenthttp.ScriptStep{
				{
					Kind:       "tool_call",
					ToolCallID: "c_mh",
					ToolName:   "ssh_exec",
					Arguments:  `{"hostIds":["jp-tokyo-01","sg-bgp-02"],"command":"systemctl restart nginx","strategy":"canary","failPolicy":"stop_on_error"}`,
				},
			},
		},
	})

	ack2, err := h.mgr.SendMessage(ctx, agent.SendMessageInput{
		Prompt:  "Restart sing-box canary",
		HostIDs: []string{"jp-tokyo-01", "sg-bgp-02"},
	})
	if err != nil {
		t.Fatalf("SendMessage multihost: %v", err)
	}
	_ = h.mgr.WaitRun(ctx, ack2.RunID)

	if h.mgr.PendingHITLCount(ctx) == 0 {
		t.Fatalf("expected pending HITL approval")
	}
	if len(h.sshSrv.AuditLog("jp-tokyo-01")) != 0 {
		t.Fatalf("expected 0 SSH exec calls prior to HITL approval")
	}

	pending, err := h.mgr.ListPendingHITL(ctx)
	if err != nil || len(pending) == 0 {
		t.Fatalf("ListPendingHITL: %v", err)
	}
	hitlID := pending[0].ApprovalID

	// Rejecting whitespace edited command fails validation
	if _, err := h.mgr.ApproveHITL(ctx, hitlID, "   ", "", ""); err == nil {
		t.Fatalf("expected error on whitespace editedCommand")
	}

	// Approve canary stage 1 with edited command
	st1, err := h.mgr.ApproveHITL(ctx, hitlID, "sing-box check -c /etc/sing-box/config.json", "canary", "stop_on_error")
	if err != nil {
		t.Fatalf("ApproveHITL canary stage 1: %v", err)
	}
	if !st1.CanaryPending || st1.Matrix[0].Status != "pass" || st1.Matrix[1].Status != "waiting_confirm" {
		t.Fatalf("unexpected canary stage 1 matrix: %+v", st1)
	}

	// Simulate host 2 fault then approve stage 2 -> host 2 fails -> RetryHost succeeds
	h.sshSrv.SetServiceActionFault("sg-bgp-02", true, false)
	st2, err := h.mgr.ApproveHITL(ctx, hitlID, "systemctl restart sing-box", "", "")
	if err != nil {
		t.Fatalf("ApproveHITL canary stage 2: %v", err)
	}
	if st2.Matrix[1].Status != "fail" {
		t.Fatalf("expected sg-bgp-02 fail under fault, got %+v", st2.Matrix[1])
	}
	h.sshSrv.SetServiceActionFault("sg-bgp-02", false, false)
	stRetry, err := h.mgr.RetryHost(ctx, hitlID, "sg-bgp-02")
	if err != nil || stRetry.Matrix[1].Status != "pass" {
		t.Fatalf("expected RetryHost pass, got %+v (%v)", stRetry, err)
	}

	// Verify MD export & skills loaded read-only
	exp, err := h.mgr.ExportSession(ctx, ack2.SessionID, "md")
	if err != nil || !strings.Contains(exp.Content, "HITL Approval") {
		t.Fatalf("unexpected ExportSession MD: %v %s", err, exp.Content)
	}
}

func TestMidStreamAbortStopRun(t *testing.T) {
	h := newTestHarness(t)
	ctx := context.Background()
	if err := h.httpSrv.SetMagpieRunning(true); err != nil {
		t.Fatalf("SetMagpieRunning: %v", err)
	}

	h.httpSrv.SetLLMRules([]agenthttp.LLMRule{
		{
			Target:       "magpie",
			Action:       "stream_script",
			TokenDelayMs: 60,
			Script: []agenthttp.ScriptStep{
				{Kind: "text", Text: "Chunk1 "},
				{Kind: "text", Text: "Chunk2 "},
				{Kind: "text", Text: "Chunk3 "},
				{Kind: "text", Text: "Chunk4 "},
				{Kind: "text", Text: "Chunk5 "},
			},
		},
	})

	ack, err := h.mgr.SendMessage(ctx, agent.SendMessageInput{Prompt: "Stream slowly"})
	if err != nil {
		t.Fatalf("SendMessage: %v", err)
	}
	time.Sleep(90 * time.Millisecond)
	if err := h.mgr.StopRun(ack.RunID); err != nil {
		t.Fatalf("StopRun: %v", err)
	}
	if h.mgr.ActiveRunsCount() != 0 {
		t.Fatalf("expected 0 active runs after StopRun")
	}
}

func TestParallelMultiHostRaceLogExcerptAndRunStatus(t *testing.T) {
	h := newTestHarness(t)
	ctx := context.Background()
	if err := h.httpSrv.SetMagpieRunning(true); err != nil {
		t.Fatalf("SetMagpieRunning: %v", err)
	}

	// Register the remaining 3 sshserver hosts (5 hosts total)
	pwMeta, err := h.v.Store(ctx, vault.ScopeSSH, "Shared PW", vault.KindSSHPassword, vault.SecretPayload{
		Secret:   sshserver.DefaultTestPassword,
		Username: "root",
	})
	if err != nil {
		t.Fatalf("v.Store: %v", err)
	}
	for _, extra := range []struct{ id, name string }{
		{"us-lax-03", "US-LAX-03"},
		{"bad-vps-04", "Bad-VPS-04"},
		{"lxc-nat-05", "LXC-NAT-05"},
	} {
		if err := h.st.UpsertHost(ctx, store.HostRecord{
			ID: extra.id, Name: extra.name, Host: "127.0.0.1", Port: h.sshSrv.Port(extra.id), Username: "root", CredRef: pwMeta.Ref,
		}); err != nil {
			t.Fatalf("UpsertHost %s: %v", extra.id, err)
		}
	}

	hasToolFalse := false
	h.httpSrv.SetLLMRules([]agenthttp.LLMRule{
		{
			Target:        "magpie",
			HasToolResult: &hasToolFalse,
			Action:        "stream_script",
			Script: []agenthttp.ScriptStep{
				{
					Kind:       "tool_call",
					ToolCallID: "c_par_1",
					ToolName:   "multihost_exec",
					Arguments:  `{"hostIds":["jp-tokyo-01","sg-bgp-02","us-lax-03","bad-vps-04","lxc-nat-05"],"command":"systemctl restart sing-box","strategy":"parallel","failPolicy":"continue_on_error"}`,
				},
			},
		},
	})

	ack, err := h.mgr.SendMessage(ctx, agent.SendMessageInput{
		Prompt:  "Restart sing-box in parallel on all 5 hosts",
		HostIDs: []string{"jp-tokyo-01", "sg-bgp-02", "us-lax-03", "bad-vps-04", "lxc-nat-05"},
	})
	if err != nil {
		t.Fatalf("SendMessage: %v", err)
	}
	_ = h.mgr.WaitRun(ctx, ack.RunID)

	// Force auth failure on bad-vps-04 so ExecCommand returns error with empty stdout/stderr
	h.sshSrv.ForceAuthFail("bad-vps-04", true)

	pending, err := h.mgr.ListPendingHITL(ctx)
	if err != nil || len(pending) == 0 {
		t.Fatalf("ListPendingHITL: %v", err)
	}
	st, err := h.mgr.ApproveHITL(ctx, pending[0].ApprovalID, "", "parallel", "continue_on_error")
	if err != nil {
		t.Fatalf("ApproveHITL parallel: %v", err)
	}
	if len(st.Matrix) != 5 {
		t.Fatalf("expected 5 matrix rows, got %d", len(st.Matrix))
	}
	var badRow *agent.MultiHostHostStatus
	for i := range st.Matrix {
		if st.Matrix[i].HostID == "bad-vps-04" {
			badRow = &st.Matrix[i]
		}
	}
	if badRow == nil || badRow.Status != "fail" || badRow.LogExcerpt != "" || badRow.Error == "" {
		t.Fatalf("expected failed bad-vps-04 with empty LogExcerpt and non-empty Error, got %+v", badRow)
	}

	runRec, err := h.st.GetAgentRun(ctx, ack.RunID)
	if err != nil {
		t.Fatalf("GetAgentRun: %v", err)
	}
	if runRec.Status != "failed" || runRec.FinishedAt == "" {
		t.Fatalf("expected terminal failed agent_runs status (not waiting_hitl), got %+v", runRec)
	}

	// Recover bad-vps-04 and retry -> run status becomes completed
	h.sshSrv.ForceAuthFail("bad-vps-04", false)
	stRetry, err := h.mgr.RetryHost(ctx, pending[0].ApprovalID, "bad-vps-04")
	if err != nil {
		t.Fatalf("RetryHost: %v", err)
	}
	if stRetry.Matrix[3].Status != "pass" {
		t.Fatalf("expected bad-vps-04 pass after retry, got %+v", stRetry.Matrix[3])
	}
	runRecAfter, err := h.st.GetAgentRun(ctx, ack.RunID)
	if err != nil {
		t.Fatalf("GetAgentRun after retry: %v", err)
	}
	if runRecAfter.Status != "completed" {
		t.Fatalf("expected completed agent_runs status after retry, got %+v", runRecAfter)
	}
}

func TestPositiveSFTPWriteHITLAndBackup(t *testing.T) {
	h := newTestHarness(t)
	ctx := context.Background()
	if err := h.httpSrv.SetMagpieRunning(true); err != nil {
		t.Fatalf("SetMagpieRunning: %v", err)
	}

	// Manually enable sftpTransfer and set strict autonomy so L1 SFTP write pauses for HITL verification
	patchOut, err := h.cfg.Patch(config.PatchRequest{
		Caller: "user",
		Ops: []config.PatchOp{
			{Path: "agent.capabilities.sftpTransfer", Value: true},
			{Path: "agent.autonomy", Value: "strict"},
		},
	})
	if patchOut.HITLCard == nil {
		t.Fatalf("expected HITLCard for sftpTransfer enable, err=%v", err)
	}
	if _, err := h.cfg.ApprovePatch(patchOut.HITLCard.Token); err != nil {
		t.Fatalf("ApprovePatch: %v", err)
	}

	// Seed initial file via SFTP so overwrite creates .bak
	const remotePath = "/etc/sing-box/agent-test.json"
	if _, err := h.sshMgr.SaveTextFile(ctx, "jp-tokyo-01", remotePath, `{"version":1}`, false); err != nil {
		t.Fatalf("seed SaveTextFile: %v", err)
	}

	hasToolFalse := false
	h.httpSrv.SetLLMRules([]agenthttp.LLMRule{
		{
			Target:        "magpie",
			HasToolResult: &hasToolFalse,
			Action:        "stream_script",
			Script: []agenthttp.ScriptStep{
				{
					Kind:       "tool_call",
					ToolCallID: "c_sftp_w",
					ToolName:   "sftp_write",
					Arguments:  `{"hostId":"jp-tokyo-01","remotePath":"/etc/sing-box/agent-test.json","content":"{\"version\":2}"}`,
				},
			},
		},
	})

	ack, err := h.mgr.SendMessage(ctx, agent.SendMessageInput{
		Prompt:  "Update agent-test.json via SFTP",
		HostIDs: []string{"jp-tokyo-01"},
	})
	if err != nil {
		t.Fatalf("SendMessage sftp_write: %v", err)
	}
	_ = h.mgr.WaitRun(ctx, ack.RunID)

	pending, err := h.mgr.ListPendingHITL(ctx)
	if err != nil || len(pending) == 0 {
		t.Fatalf("expected pending sftp_transfer HITL, got %v %d", err, len(pending))
	}
	if pending[0].Kind != "sftp_transfer" {
		t.Fatalf("expected sftp_transfer kind, got %s", pending[0].Kind)
	}

	// Prior to approval, file still has version 1
	before, err := h.sshMgr.ReadTextPreview(ctx, "jp-tokyo-01", remotePath, 4096)
	if err != nil || !strings.Contains(before.Content, `"version":1`) {
		t.Fatalf("expected original content before approval, got %+v (%v)", before, err)
	}

	st, err := h.mgr.ApproveHITL(ctx, pending[0].ApprovalID, "", "", "")
	if err != nil || st.Status != "completed" {
		t.Fatalf("ApproveHITL sftp_write failed: %v %+v", err, st)
	}

	after, err := h.sshMgr.ReadTextPreview(ctx, "jp-tokyo-01", remotePath, 4096)
	if err != nil || !strings.Contains(after.Content, `"version":2`) {
		t.Fatalf("expected updated content after approval, got %+v (%v)", after, err)
	}
	bak, err := h.sshMgr.ReadTextPreview(ctx, "jp-tokyo-01", remotePath+".bak", 4096)
	if err != nil || !strings.Contains(bak.Content, `"version":1`) {
		t.Fatalf("expected .bak backup file on sshserver, got %+v (%v)", bak, err)
	}

	runRec, err := h.st.GetAgentRun(ctx, ack.RunID)
	if err != nil || runRec.Status != "completed" {
		t.Fatalf("expected terminal completed run status for sftp_transfer, got %+v (%v)", runRec, err)
	}
}

func TestVaultRedactionInTitleAndContextRefsWithSpecialChars(t *testing.T) {
	h := newTestHarness(t)
	ctx := context.Background()
	if err := h.httpSrv.SetMagpieRunning(true); err != nil {
		t.Fatalf("SetMagpieRunning: %v", err)
	}

	// Secret contains '&' which json.Marshal HTML-escapes to '\u0026'.
	// Place it spanning rune 42 in Prompt AND inside ContextRefs.Excerpt.
	prompt := "Investigate SSH failure with secret key " + sshserver.DefaultTestPassword + " right now"
	if len([]rune(prompt)) < 60 {
		t.Fatalf("prompt too short")
	}

	ack, err := h.mgr.SendMessage(ctx, agent.SendMessageInput{
		Prompt: prompt,
		ContextRefs: []agent.ContextRef{
			{
				Type:    "logs",
				ID:      "log-ref-1",
				Label:   "auth.log",
				Excerpt: "Password=" + sshserver.DefaultTestPassword + " failed",
			},
		},
	})
	if err != nil {
		t.Fatalf("SendMessage: %v", err)
	}
	_ = h.mgr.WaitRun(ctx, ack.RunID)

	detail, err := h.mgr.GetSession(ctx, ack.SessionID)
	if err != nil {
		t.Fatalf("GetSession: %v", err)
	}
	if strings.Contains(detail.Session.Title, "Tr0ub4dor") {
		t.Fatalf("secret prefix leaked in session title: %q", detail.Session.Title)
	}
	detailJSON, _ := json.Marshal(detail)
	if strings.Contains(string(detailJSON), "Tr0ub4dor") {
		t.Fatalf("secret leaked in GetSession payload: %s", string(detailJSON))
	}

	for _, fmtName := range []string{"md", "json"} {
		exp, err := h.mgr.ExportSession(ctx, ack.SessionID, fmtName)
		if err != nil {
			t.Fatalf("ExportSession(%s): %v", fmtName, err)
		}
		if strings.Contains(exp.Content, "Tr0ub4dor") {
			t.Fatalf("secret leaked in ExportSession(%s): %s", fmtName, exp.Content)
		}
	}

	// Verify SQLite tables directly have zero occurrences of Tr0ub4dor
	var count int
	if err := h.st.DB().QueryRow(`
		SELECT (SELECT COUNT(*) FROM chat_sessions WHERE title LIKE '%Tr0ub4dor%')
		     + (SELECT COUNT(*) FROM chat_messages WHERE plain_text LIKE '%Tr0ub4dor%' OR context_refs_json LIKE '%Tr0ub4dor%' OR parts_json LIKE '%Tr0ub4dor%')
		     + (SELECT COUNT(*) FROM chat_messages_fts WHERE title LIKE '%Tr0ub4dor%' OR plain_text LIKE '%Tr0ub4dor%')
	`).Scan(&count); err != nil {
		t.Fatalf("sqlite leak query: %v", err)
	}
	if count != 0 {
		t.Fatalf("found %d SQLite rows containing Tr0ub4dor", count)
	}
}

func TestManualOnlyGuardRejectsMixedCaseAndWholeAgentObject(t *testing.T) {
	h := newTestHarness(t)
	ctx := context.Background()
	reg := agent.NewCapabilityRegistry(h.st, h.v, h.cfg, nil, nil, nil)

	for _, tc := range []agent.LLMToolCall{
		{
			ID:        "tc_mixed",
			Name:      "settings_patch",
			Arguments: `{"ops":[{"path":"Agent.Capabilities.sftpTransfer","value":true}]}`,
		},
		{
			ID:        "tc_whole",
			Name:      "settings_patch",
			Arguments: `{"ops":[{"path":"agent","value":{"capabilities":{"sftpTransfer":true}}}]}`,
		},
		{
			ID:        "tc_caps_obj",
			Name:      "settings_patch",
			Arguments: `{"ops":[{"path":"Agent.Capabilities","value":{"sftpTransfer":true}}]}`,
		},
	} {
		_, err := reg.ExecuteTool(ctx, "sess_x", "run_x", nil, tc)
		if !errors.Is(err, agent.ErrManualOnlySetting) {
			t.Fatalf("expected ErrManualOnlySetting for %s, got %v", tc.Arguments, err)
		}
	}
	if pending, _ := h.mgr.ListPendingHITL(ctx); len(pending) != 0 {
		t.Fatalf("expected 0 HITL requests created, got %d", len(pending))
	}
	if h.cfg.Get().Agent.Capabilities.SFTPTransfer {
		t.Fatalf("SFTPTransfer must remain false")
	}
}

func TestCompactSessionUTF8SafeTruncation(t *testing.T) {
	h := newTestHarness(t)
	ctx := context.Background()
	if err := h.httpSrv.SetMagpieRunning(true); err != nil {
		t.Fatalf("SetMagpieRunning: %v", err)
	}

	cjkPrompt := "a" + strings.Repeat("中", 60)
	var sessID string
	for i := 0; i < 5; i++ {
		ack, err := h.mgr.SendMessage(ctx, agent.SendMessageInput{
			SessionID: sessID,
			Prompt:    cjkPrompt,
		})
		if err != nil {
			t.Fatalf("SendMessage turn %d: %v", i, err)
		}
		sessID = ack.SessionID
		_ = h.mgr.WaitRun(ctx, ack.RunID)
	}

	detail, err := h.mgr.CompactSession(ctx, sessID)
	if err != nil {
		t.Fatalf("CompactSession: %v", err)
	}
	summary := detail.Session.CompactedSummary
	if !utf8.ValidString(summary) {
		t.Fatalf("compacted summary is not valid UTF-8: %q", summary)
	}
	if strings.ContainsRune(summary, '\uFFFD') {
		t.Fatalf("compacted summary contains U+FFFD replacement rune: %q", summary)
	}
	if !strings.Contains(summary, "中") {
		t.Fatalf("expected CJK content preserved in summary: %q", summary)
	}
}

func TestAnthropicMultiToolTurnCoalescesToolResultsAndDisabledProviderGuard(t *testing.T) {
	h := newTestHarness(t)
	ctx := context.Background()

	anthMeta, err := h.v.Store(ctx, vault.ScopeProviders, "anth-multi", vault.KindLLMAPIKey, vault.SecretPayload{
		Secret: "sk-ant-multi-tool-123456",
	})
	if err != nil {
		t.Fatalf("store anth key: %v", err)
	}
	patchOut, err := h.cfg.Patch(config.PatchRequest{
		Caller: "user",
		Ops: []config.PatchOp{
			{
				Path: "agent.providers",
				Value: map[string]config.ProviderConfig{
					"custom-anth": {
						Kind: "anthropic-compat", Endpoint: h.httpSrv.AnthropicURL(), SecretRef: anthMeta.Ref, Enabled: true, Priority: 1, Models: []string{"claude-sonnet-4"},
					},
					"disabled-oai": {
						Kind: "openai-compat", Endpoint: h.httpSrv.OpenAIURL(), Enabled: false, Priority: 2, Models: []string{"glm-5"},
					},
				},
			},
			{Path: "agent.routing.primary", Value: "custom-anth"},
			{Path: "agent.routing.fallback", Value: "custom-anth"},
		},
	})
	if patchOut.HITLCard == nil {
		t.Fatalf("expected HITLCard")
	}
	if _, err := h.cfg.ApprovePatch(patchOut.HITLCard.Token); err != nil {
		t.Fatalf("ApprovePatch: %v", err)
	}

	// Disabled provider must NOT be silently called when explicitly requested
	ackDisabled, err := h.mgr.SendMessage(ctx, agent.SendMessageInput{
		Prompt:     "Test disabled provider",
		ProviderID: "disabled-oai",
		ModelID:    "glm-5",
	})
	if err != nil {
		t.Fatalf("SendMessage disabled: %v", err)
	}
	_ = h.mgr.WaitRun(ctx, ackDisabled.RunID)
	runDisabled, err := h.st.GetAgentRun(ctx, ackDisabled.RunID)
	if err != nil || runDisabled.Status != "failed" || !strings.Contains(runDisabled.ErrorText, "disabled") {
		t.Fatalf("expected failed run for disabled provider, got %+v (%v)", runDisabled, err)
	}

	// Multi-tool turn on Anthropic: 2 parallel tool calls -> must coalesce into 1 user message with 2 tool_result blocks
	h.httpSrv.ClearRequests()
	hasToolFalse := false
	hasToolTrue := true
	h.httpSrv.SetLLMRules([]agenthttp.LLMRule{
		{
			Target:        "anthropic",
			HasToolResult: &hasToolFalse,
			Action:        "stream_script",
			Script: []agenthttp.ScriptStep{
				{Kind: "tool_call", ToolCallID: "toolu_1", ToolName: "vps_facts_read", Arguments: `{"hostId":"jp-tokyo-01"}`},
				{Kind: "tool_call", ToolCallID: "toolu_2", ToolName: "logs_search", Arguments: `{"query":"sing-box"}`},
			},
		},
		{
			Target:        "anthropic",
			HasToolResult: &hasToolTrue,
			Action:        "stream_script",
			Script: []agenthttp.ScriptStep{
				{Kind: "text", Text: "Both tool results received in single coalesced user turn."},
			},
		},
	})

	ack, err := h.mgr.SendMessage(ctx, agent.SendMessageInput{
		Prompt:  "Check host facts and logs together",
		HostIDs: []string{"jp-tokyo-01"},
	})
	if err != nil {
		t.Fatalf("SendMessage anthropic multi-tool: %v", err)
	}
	_ = h.mgr.WaitRun(ctx, ack.RunID)

	detail, err := h.mgr.GetSession(ctx, ack.SessionID)
	if err != nil || len(detail.Messages) < 2 {
		t.Fatalf("GetSession: %v", err)
	}
	last := detail.Messages[len(detail.Messages)-1]
	if !strings.Contains(last.PlainText, "single coalesced user turn") {
		t.Fatalf("expected final Anthropic response after multi-tool turn, got %+v", last)
	}

	var anthSecondBody map[string]any
	anthReqs := 0
	for _, req := range h.httpSrv.Requests() {
		if req.Target == "anthropic" {
			anthReqs++
			if anthReqs == 2 {
				anthSecondBody, _ = req.BodyJSON.(map[string]any)
			}
		}
	}
	if anthReqs != 2 || anthSecondBody == nil {
		t.Fatalf("expected 2 Anthropic requests, got %d", anthReqs)
	}
	msgsRaw, _ := anthSecondBody["messages"].([]any)
	if len(msgsRaw) != 3 {
		t.Fatalf("expected 3 messages [user, assistant(2 tool_use), user(2 tool_result)], got %d: %s", len(msgsRaw), func() string { b, _ := json.Marshal(msgsRaw); return string(b) }())
	}
	for i := 1; i < len(msgsRaw); i++ {
		prevM, _ := msgsRaw[i-1].(map[string]any)
		curM, _ := msgsRaw[i].(map[string]any)
		if prevM["role"] == "user" && curM["role"] == "user" {
			t.Fatalf("consecutive user messages found in Anthropic payload at index %d", i)
		}
	}
	thirdMsg, _ := msgsRaw[2].(map[string]any)
	contentArr, _ := thirdMsg["content"].([]any)
	if thirdMsg["role"] != "user" || len(contentArr) != 2 {
		t.Fatalf("expected coalesced user message with 2 tool_result blocks, got %+v", thirdMsg)
	}
}

func extractPatchTokenFromHITLRecord(t *testing.T, rawPayloadJSON string, card *config.HITLApprovalCard) string {
	t.Helper()
	if card != nil && strings.HasPrefix(card.Token, "hitl_") {
		return card.Token
	}
	var p struct {
		PatchToken string                   `json:"patchToken"`
		Token      string                   `json:"token"`
		DiffCard   *config.HITLApprovalCard `json:"diffCard"`
	}
	if err := json.Unmarshal([]byte(rawPayloadJSON), &p); err != nil {
		t.Fatalf("unmarshal payload_json: %v", err)
	}
	if strings.HasPrefix(p.PatchToken, "hitl_") {
		return p.PatchToken
	}
	if strings.HasPrefix(p.Token, "hitl_") {
		return p.Token
	}
	if p.DiffCard != nil && strings.HasPrefix(p.DiffCard.Token, "hitl_") {
		return p.DiffCard.Token
	}
	t.Fatalf("expected hitl_ token in HITL record payload, got payload=%s", rawPayloadJSON)
	return ""
}

func TestSettingsPatchHITLApproveRejectScrubAndTokenInvalidation(t *testing.T) {
	t.Run("ApprovePersistsSettingsAndScrubsEmbeddedVaultSecrets", func(t *testing.T) {
		h := newTestHarness(t)
		ctx := context.Background()
		if err := h.httpSrv.SetMagpieRunning(true); err != nil {
			t.Fatalf("SetMagpieRunning: %v", err)
		}

		const patchSecret = "VaultMirrorSecret99"
		if _, err := h.v.Store(ctx, vault.ScopeGeneric, "Mirror Auth", vault.KindGenericSecret, vault.SecretPayload{
			Secret: patchSecret,
		}); err != nil {
			t.Fatalf("v.Store patchSecret: %v", err)
		}

		argsJSON, err := json.Marshal(map[string]any{
			"ops": []map[string]any{
				{"path": "updater.channel", "value": "beta"},
				{"path": "updater.mirrorUrl", "value": "https://mirror.example.com/" + patchSecret + "/v1"},
				{
					"path": "agent.providers.custom-" + patchSecret,
					"value": map[string]any{
						"kind":     "openai-compat",
						"endpoint": "https://llm.example.com/" + patchSecret + "/v1",
						"enabled":  false,
						"priority": 3,
					},
				},
			},
		})
		if err != nil {
			t.Fatalf("marshal settings_patch args: %v", err)
		}

		hasToolFalse := false
		h.httpSrv.SetLLMRules([]agenthttp.LLMRule{
			{
				Target:        "magpie",
				HasToolResult: &hasToolFalse,
				Action:        "stream_script",
				Script: []agenthttp.ScriptStep{
					{Kind: "tool_call", ToolCallID: "c_sp_ok", ToolName: "settings_patch", Arguments: string(argsJSON)},
				},
			},
		})

		ack, err := h.mgr.SendMessage(ctx, agent.SendMessageInput{
			Prompt: "Switch updater channel to beta and configure mirror",
		})
		if err != nil {
			t.Fatalf("SendMessage: %v", err)
		}
		if err := h.mgr.WaitRun(ctx, ack.RunID); err != nil {
			t.Fatalf("WaitRun: %v", err)
		}

		pending, err := h.mgr.ListPendingHITL(ctx)
		if err != nil || len(pending) != 1 {
			t.Fatalf("expected 1 pending HITL, got %d (%v)", len(pending), err)
		}
		if pending[0].Kind != "settings_patch" || pending[0].DiffCard == nil {
			t.Fatalf("expected settings_patch with DiffCard, got %+v", pending[0])
		}
		if pending[0].DiffCard.Token != vault.RedactedPlaceholder {
			t.Fatalf("expected redacted DiffCard.Token in HITLState, got %q", pending[0].DiffCard.Token)
		}

		// Verify Summary, UnifiedDiff, and Diffs scrub embedded Vault secrets to [REDACTED_SECRET]
		if strings.Contains(pending[0].Summary, patchSecret) || strings.Contains(pending[0].DiffCard.Summary, patchSecret) {
			t.Fatalf("secret leaked in settings_patch Summary: %q / %q", pending[0].Summary, pending[0].DiffCard.Summary)
		}
		if !strings.Contains(pending[0].DiffCard.Summary, vault.RedactedPlaceholder) {
			t.Fatalf("expected [REDACTED_SECRET] in DiffCard.Summary, got %q", pending[0].DiffCard.Summary)
		}
		if strings.Contains(pending[0].DiffCard.UnifiedDiff, patchSecret) || !strings.Contains(pending[0].DiffCard.UnifiedDiff, vault.RedactedPlaceholder) {
			t.Fatalf("expected scrubbed UnifiedDiff without raw secret, got %q", pending[0].DiffCard.UnifiedDiff)
		}
		diffsBytes, _ := json.Marshal(pending[0].DiffCard.Diffs)
		if strings.Contains(string(diffsBytes), patchSecret) || !strings.Contains(string(diffsBytes), vault.RedactedPlaceholder) {
			t.Fatalf("expected scrubbed Diffs without raw secret, got %s", string(diffsBytes))
		}

		// Also verify session detail & export scrub patchSecret and never expose live hitl_ token
		detail, err := h.mgr.GetSession(ctx, ack.SessionID)
		if err != nil {
			t.Fatalf("GetSession: %v", err)
		}
		detailJSON, _ := json.Marshal(detail)
		if strings.Contains(string(detailJSON), patchSecret) || strings.Contains(string(detailJSON), "hitl_") && strings.Contains(string(detailJSON), `"token":"hitl_`) {
			t.Fatalf("session leaked secret or live patch token: %s", string(detailJSON))
		}
		exported, err := h.mgr.ExportSession(ctx, ack.SessionID, "json")
		if err != nil {
			t.Fatalf("ExportSession: %v", err)
		}
		if strings.Contains(exported.Content, patchSecret) || strings.Contains(exported.Content, `"token": "hitl_`) || strings.Contains(exported.Content, `"token":"hitl_`) {
			t.Fatalf("exported session leaked secret or live patch token: %s", exported.Content)
		}

		// ApproveHITL must succeed (must NOT fail with ErrInvalidToken)
		st, err := h.mgr.ApproveHITL(ctx, pending[0].ApprovalID, "", "", "")
		if err != nil {
			t.Fatalf("ApproveHITL settings_patch failed: %v", err)
		}
		if st.Status != "completed" {
			t.Fatalf("expected completed HITL status, got %+v", st)
		}
		if h.mgr.PendingHITLCount(ctx) != 0 {
			t.Fatalf("expected 0 pending HITL after ApproveHITL, got %d", h.mgr.PendingHITLCount(ctx))
		}
		if got := h.cfg.Get().Updater.Channel; got != "beta" {
			t.Fatalf("expected Updater.Channel == beta after ApproveHITL, got %q", got)
		}

		// Verify persisted on disk in settings.json
		reloaded, err := config.NewManager(filepath.Join(h.homeDir, "settings.json"))
		if err != nil {
			t.Fatalf("reload settings.json: %v", err)
		}
		if reloaded.Get().Updater.Channel != "beta" {
			t.Fatalf("expected persisted settings.json Updater.Channel == beta, got %q", reloaded.Get().Updater.Channel)
		}
		runRec, err := h.st.GetAgentRun(ctx, ack.RunID)
		if err != nil || runRec.Status != "completed" {
			t.Fatalf("expected completed agent run, got %+v (%v)", runRec, err)
		}

		// Verify embedded credentials in updater.mirrorUrl are strictly rejected by schema validation.
		reg := agent.NewCapabilityRegistry(h.st, h.v, h.cfg, nil, nil, nil)
		badCredArgs, _ := json.Marshal(map[string]any{
			"ops": []map[string]any{
				{"path": "updater.mirrorUrl", "value": "https://bot:" + patchSecret + "@direct.example.com/v1"},
			},
		})
		if _, err := reg.ExecuteTool(ctx, ack.SessionID, "run_direct_sp_bad", nil, agent.LLMToolCall{
			ID:        "c_sp_bad_url",
			Name:      "settings_patch",
			Arguments: string(badCredArgs),
		}); err == nil {
			t.Fatalf("expected embedded credentials in updater.mirrorUrl to be rejected")
		}

		// Also verify CapabilityRegistry.ExecuteTool directly scrubs raw Vault secrets in HITLApprovalCard
		// even when LLM SSE pre-scrubbing is not in the path.
		directArgs, _ := json.Marshal(map[string]any{
			"ops": []map[string]any{
				{"path": "updater.mirrorUrl", "value": "https://direct.example.com/v1/" + patchSecret},
			},
		})
		directOut, err := reg.ExecuteTool(ctx, ack.SessionID, "run_direct_sp", nil, agent.LLMToolCall{
			ID:        "c_sp_direct",
			Name:      "settings_patch",
			Arguments: string(directArgs),
		})
		if err != nil {
			t.Fatalf("direct ExecuteTool settings_patch: %v", err)
		}
		if directOut.PendingHITL == nil || directOut.PendingHITL.DiffCard == nil {
			t.Fatalf("expected direct PendingHITL with DiffCard, got %+v", directOut)
		}
		if directOut.PendingHITL.DiffCard.Token != vault.RedactedPlaceholder {
			t.Fatalf("expected redacted DiffCard.Token, got %q", directOut.PendingHITL.DiffCard.Token)
		}
		if strings.Contains(directOut.PendingHITL.DiffCard.UnifiedDiff, patchSecret) || !strings.Contains(directOut.PendingHITL.DiffCard.UnifiedDiff, vault.RedactedPlaceholder) {
			t.Fatalf("expected scrubbed direct UnifiedDiff, got %q", directOut.PendingHITL.DiffCard.UnifiedDiff)
		}
		if _, err := h.mgr.ApproveHITL(ctx, directOut.PendingHITL.ApprovalID, "", "", ""); err != nil {
			t.Fatalf("ApproveHITL on direct settings_patch failed: %v", err)
		}
	})

	t.Run("RejectLeavesConfigUnchangedAndInvalidatesPatchToken", func(t *testing.T) {
		h := newTestHarness(t)
		ctx := context.Background()
		if err := h.httpSrv.SetMagpieRunning(true); err != nil {
			t.Fatalf("SetMagpieRunning: %v", err)
		}

		hasToolFalse := false
		h.httpSrv.SetLLMRules([]agenthttp.LLMRule{
			{
				Target:        "magpie",
				HasToolResult: &hasToolFalse,
				Action:        "stream_script",
				Script: []agenthttp.ScriptStep{
					{
						Kind:       "tool_call",
						ToolCallID: "c_sp_rej",
						ToolName:   "settings_patch",
						Arguments:  `{"ops":[{"path":"updater.channel","value":"beta"}]}`,
					},
				},
			},
		})

		ack, err := h.mgr.SendMessage(ctx, agent.SendMessageInput{
			Prompt: "Propose updater.channel beta",
		})
		if err != nil {
			t.Fatalf("SendMessage: %v", err)
		}
		if err := h.mgr.WaitRun(ctx, ack.RunID); err != nil {
			t.Fatalf("WaitRun: %v", err)
		}

		pending, err := h.mgr.ListPendingHITL(ctx)
		if err != nil || len(pending) != 1 {
			t.Fatalf("expected 1 pending HITL, got %d (%v)", len(pending), err)
		}
		rec, err := h.st.GetHITLRequest(ctx, pending[0].ApprovalID)
		if err != nil {
			t.Fatalf("GetHITLRequest: %v", err)
		}
		origToken := extractPatchTokenFromHITLRecord(t, rec.PayloadJSON, pending[0].DiffCard)

		rejState, err := h.mgr.RejectHITL(ctx, pending[0].ApprovalID, "user rejected")
		if err != nil {
			t.Fatalf("RejectHITL: %v", err)
		}
		if rejState.Status != "rejected" {
			t.Fatalf("expected rejected status, got %+v", rejState)
		}
		if got := h.cfg.Get().Updater.Channel; got != "stable" {
			t.Fatalf("expected Updater.Channel unchanged (stable), got %q", got)
		}
		if h.mgr.PendingHITLCount(ctx) != 0 {
			t.Fatalf("expected 0 pending HITL after RejectHITL")
		}

		// Original patch token in config.Manager.pendingHITL must have been deleted/invalidated
		if _, err := h.cfg.ApprovePatch(origToken); !errors.Is(err, config.ErrInvalidToken) {
			t.Fatalf("expected ErrInvalidToken for rejected patch token %q, got %v", origToken, err)
		}
		runRec, err := h.st.GetAgentRun(ctx, ack.RunID)
		if err != nil || runRec.Status != "rejected" {
			t.Fatalf("expected rejected agent run, got %+v (%v)", runRec, err)
		}
	})
}

func TestRejectHITLTerminalGuard(t *testing.T) {
	h := newTestHarness(t)
	if po, _ := h.cfg.Patch(config.PatchRequest{Caller: "user", Ops: []config.PatchOp{{Path: "agent.autonomy", Value: "strict"}}}); po.HITLCard != nil {
		if _, err := h.cfg.ApprovePatch(po.HITLCard.Token); err != nil {
			t.Fatalf("ApprovePatch strict: %v", err)
		}
	}
	ctx := context.Background()
	if err := h.httpSrv.SetMagpieRunning(true); err != nil {
		t.Fatalf("SetMagpieRunning: %v", err)
	}

	hasToolFalse := false
	h.httpSrv.SetLLMRules([]agenthttp.LLMRule{
		{
			Target:        "magpie",
			HasToolResult: &hasToolFalse,
			Action:        "stream_script",
			Script: []agenthttp.ScriptStep{
				{
					Kind:       "tool_call",
					ToolCallID: "c_term_1",
					ToolName:   "ssh_exec",
					Arguments:  `{"hostId":"jp-tokyo-01","command":"systemctl restart sing-box"}`,
				},
			},
		},
	})

	ack, err := h.mgr.SendMessage(ctx, agent.SendMessageInput{
		Prompt:  "Run terminal guard command",
		HostIDs: []string{"jp-tokyo-01"},
	})
	if err != nil {
		t.Fatalf("SendMessage: %v", err)
	}
	if err := h.mgr.WaitRun(ctx, ack.RunID); err != nil {
		t.Fatalf("WaitRun: %v", err)
	}
	pending, err := h.mgr.ListPendingHITL(ctx)
	if err != nil || len(pending) != 1 {
		t.Fatalf("ListPendingHITL: %v (len=%d)", err, len(pending))
	}
	approvalID := pending[0].ApprovalID

	approved, err := h.mgr.ApproveHITL(ctx, approvalID, "", "", "")
	if err != nil || approved.Status != "completed" {
		t.Fatalf("ApproveHITL: %+v (%v)", approved, err)
	}

	// M3 Advisory 1: Calling RejectHITL on a completed HITL request must NOT overwrite status to rejected.
	afterReject, err := h.mgr.RejectHITL(ctx, approvalID, "late reject")
	if err != nil {
		t.Fatalf("RejectHITL on completed: %v", err)
	}
	if afterReject.Status != "completed" {
		t.Fatalf("expected terminal completed status preserved, got %q", afterReject.Status)
	}
	rec, err := h.st.GetHITLRequest(ctx, approvalID)
	if err != nil || rec.Status != "completed" {
		t.Fatalf("expected DB status completed, got %+v (%v)", rec, err)
	}
	runRec, err := h.st.GetAgentRun(ctx, ack.RunID)
	if err != nil || runRec.Status != "completed" {
		t.Fatalf("expected agent_runs status completed, got %+v (%v)", runRec, err)
	}
}

func TestUpdaterCheckToolIsReadOnlyAndListed(t *testing.T) {
	h := newTestHarness(t)
	ctx := context.Background()
	reg := agent.NewCapabilityRegistry(h.st, h.v, h.cfg, nil, nil, nil)

	defs := reg.ToolDefinitions(h.cfg.Get())
	found := false
	for _, d := range defs {
		if d.Name == "updater_check" {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("expected updater_check in ToolDefinitions")
	}
	out, err := reg.ExecuteTool(ctx, "s_upd", "r_upd", nil, agent.LLMToolCall{
		ID:        "c_upd_1",
		Name:      "updater.check",
		Arguments: `{}`,
	})
	if err != nil || !out.ReadOnly {
		t.Fatalf("expected read-only updater.check execution, got err=%v out=%+v", err, out)
	}
}

func TestPostHITLContinuationApproveRejectAndOfflineFallback(t *testing.T) {
	h := newTestHarness(t)
	if po, _ := h.cfg.Patch(config.PatchRequest{Caller: "user", Ops: []config.PatchOp{{Path: "agent.autonomy", Value: "strict"}}}); po.HITLCard != nil {
		if _, err := h.cfg.ApprovePatch(po.HITLCard.Token); err != nil {
			t.Fatalf("ApprovePatch strict: %v", err)
		}
	}
	ctx := context.Background()
	if err := h.httpSrv.SetMagpieRunning(true); err != nil {
		t.Fatalf("SetMagpieRunning: %v", err)
	}

	hasToolFalse := false
	hasToolTrue := true
	h.httpSrv.SetLLMRules([]agenthttp.LLMRule{
		{
			Target:             "magpie",
			UserPromptContains: "Restart sing-box now",
			HasToolResult:      &hasToolFalse,
			Action:             "stream_script",
			Script: []agenthttp.ScriptStep{
				{
					Kind:       "tool_call",
					ToolCallID: "tc_cont_1",
					ToolName:   "ssh_exec",
					Arguments:  `{"hostId":"jp-tokyo-01","command":"systemctl restart sing-box"}`,
				},
			},
		},
		{
			Target:             "magpie",
			UserPromptContains: "Restart sing-box now",
			HasToolResult:      &hasToolTrue,
			Action:             "stream_script",
			Script: []agenthttp.ScriptStep{
				{Kind: "text", Text: "Post-HITL LLM summary: sing-box restarted cleanly."},
			},
		},
		{
			Target:             "magpie",
			UserPromptContains: "Change updater beta",
			HasToolResult:      &hasToolFalse,
			Action:             "stream_script",
			Script: []agenthttp.ScriptStep{
				{
					Kind:       "tool_call",
					ToolCallID: "tc_cont_2",
					ToolName:   "settings_patch",
					Arguments:  `{"ops":[{"path":"updater.channel","value":"beta"}]}`,
				},
			},
		},
	})

	// 1. ApproveHITL -> triggers LLM follow-up summary
	ack1, err := h.mgr.SendMessage(ctx, agent.SendMessageInput{
		Prompt:  "Restart sing-box now",
		HostIDs: []string{"jp-tokyo-01"},
	})
	if err != nil {
		t.Fatalf("SendMessage 1: %v", err)
	}
	if err := h.mgr.WaitRun(ctx, ack1.RunID); err != nil {
		t.Fatalf("WaitRun 1: %v", err)
	}
	pending1, err := h.mgr.ListPendingHITL(ctx)
	if err != nil || len(pending1) == 0 {
		t.Fatalf("ListPendingHITL 1: %+v (%v)", pending1, err)
	}
	if _, err := h.mgr.ApproveHITL(ctx, pending1[0].ApprovalID, "", "", ""); err != nil {
		t.Fatalf("ApproveHITL 1: %v", err)
	}
	if err := h.mgr.WaitAllContinuations(ctx); err != nil {
		t.Fatalf("WaitAllContinuations 1: %v", err)
	}
	detail1, err := h.mgr.GetSession(ctx, ack1.SessionID)
	if err != nil {
		t.Fatalf("GetSession 1: %v", err)
	}
	last1 := detail1.Messages[len(detail1.Messages)-1]
	if last1.Role != "assistant" || !strings.Contains(last1.PlainText, "Post-HITL LLM summary") {
		t.Fatalf("expected post-HITL LLM continuation message, got %+v", last1)
	}

	// 2. RejectHITL while Magpie offline -> gracefully appends structured fallback summary
	ack2, err := h.mgr.SendMessage(ctx, agent.SendMessageInput{
		Prompt: "Change updater beta",
	})
	if err != nil {
		t.Fatalf("SendMessage 2: %v", err)
	}
	if err := h.mgr.WaitRun(ctx, ack2.RunID); err != nil {
		t.Fatalf("WaitRun 2: %v", err)
	}
	pending2, err := h.mgr.ListPendingHITL(ctx)
	if err != nil || len(pending2) == 0 {
		t.Fatalf("ListPendingHITL 2: %+v (%v)", pending2, err)
	}
	if err := h.httpSrv.SetMagpieRunning(false); err != nil {
		t.Fatalf("SetMagpieRunning(false): %v", err)
	}
	if _, err := h.mgr.RejectHITL(ctx, pending2[0].ApprovalID, "keep stable"); err != nil {
		t.Fatalf("RejectHITL 2: %v", err)
	}
	if err := h.mgr.WaitAllContinuations(ctx); err != nil {
		t.Fatalf("WaitAllContinuations 2: %v", err)
	}
	detail2, err := h.mgr.GetSession(ctx, ack2.SessionID)
	if err != nil {
		t.Fatalf("GetSession 2: %v", err)
	}
	last2 := detail2.Messages[len(detail2.Messages)-1]
	if last2.Role != "assistant" || (!strings.Contains(last2.PlainText, "Rejected") && !strings.Contains(last2.PlainText, "已拒绝")) {
		t.Fatalf("expected structured fallback rejection summary, got %+v", last2)
	}
}

func TestPostHITLContinuationTimeoutCancelAndAnthropicCoalescing(t *testing.T) {
	t.Run("TimeoutFallsBackAndEmitsFinish", func(t *testing.T) {
		h := newTestHarness(t)
		if po, _ := h.cfg.Patch(config.PatchRequest{Caller: "user", Ops: []config.PatchOp{{Path: "agent.autonomy", Value: "strict"}}}); po.HITLCard != nil {
			if _, err := h.cfg.ApprovePatch(po.HITLCard.Token); err != nil {
				t.Fatalf("ApprovePatch strict: %v", err)
			}
		}
		ctx := context.Background()
		if err := h.httpSrv.SetMagpieRunning(true); err != nil {
			t.Fatalf("SetMagpieRunning: %v", err)
		}
		h.mgr.SetContinuationTimeout(120 * time.Millisecond)

		hasToolFalse := false
		hasToolTrue := true
		h.httpSrv.SetLLMRules([]agenthttp.LLMRule{
			{
				Target:        "magpie",
				HasToolResult: &hasToolFalse,
				Action:        "stream_script",
				Script: []agenthttp.ScriptStep{
					{
						Kind:       "tool_call",
						ToolCallID: "tc_to_1",
						ToolName:   "ssh_exec",
						Arguments:  `{"hostId":"jp-tokyo-01","command":"systemctl restart sing-box"}`,
					},
				},
			},
			{
				Target:        "magpie",
				HasToolResult: &hasToolTrue,
				Action:        "hang_ms",
				HangMs:        3000,
			},
		})

		ack, err := h.mgr.SendMessage(ctx, agent.SendMessageInput{
			Prompt:  "Restart sing-box with slow continuation",
			HostIDs: []string{"jp-tokyo-01"},
		})
		if err != nil {
			t.Fatalf("SendMessage: %v", err)
		}
		if err := h.mgr.WaitRun(ctx, ack.RunID); err != nil {
			t.Fatalf("WaitRun: %v", err)
		}
		pending, err := h.mgr.ListPendingHITL(ctx)
		if err != nil || len(pending) == 0 {
			t.Fatalf("ListPendingHITL: %+v (%v)", pending, err)
		}
		if _, err := h.mgr.ApproveHITL(ctx, pending[0].ApprovalID, "", "", ""); err != nil {
			t.Fatalf("ApproveHITL: %v", err)
		}
		if err := h.mgr.WaitAllContinuations(ctx); err != nil {
			t.Fatalf("WaitAllContinuations: %v", err)
		}

		detail, err := h.mgr.GetSession(ctx, ack.SessionID)
		if err != nil {
			t.Fatalf("GetSession: %v", err)
		}
		last := detail.Messages[len(detail.Messages)-1]
		if last.Role != "assistant" || strings.TrimSpace(last.PlainText) == "" {
			t.Fatalf("expected persisted fallback summary after timeout, got %+v", last)
		}
		h.mu.Lock()
		sawContFinish := false
		for _, se := range h.streamEvents {
			if strings.HasPrefix(se.RunID, "cont_") && se.EventType == "finish" {
				sawContFinish = true
			}
		}
		h.mu.Unlock()
		if !sawContFinish {
			t.Fatalf("expected finish stream event after continuation timeout fallback")
		}
	})

	t.Run("CancelCleansBlankRowAndEmitsAborted", func(t *testing.T) {
		h := newTestHarness(t)
		if po, _ := h.cfg.Patch(config.PatchRequest{Caller: "user", Ops: []config.PatchOp{{Path: "agent.autonomy", Value: "strict"}}}); po.HITLCard != nil {
			if _, err := h.cfg.ApprovePatch(po.HITLCard.Token); err != nil {
				t.Fatalf("ApprovePatch strict: %v", err)
			}
		}
		ctx := context.Background()
		if err := h.httpSrv.SetMagpieRunning(true); err != nil {
			t.Fatalf("SetMagpieRunning: %v", err)
		}
		h.mgr.SetContinuationTimeout(5 * time.Second)

		hasToolFalse := false
		hasToolTrue := true
		h.httpSrv.SetLLMRules([]agenthttp.LLMRule{
			{
				Target:        "magpie",
				HasToolResult: &hasToolFalse,
				Action:        "stream_script",
				Script: []agenthttp.ScriptStep{
					{
						Kind:       "tool_call",
						ToolCallID: "tc_cancel_1",
						ToolName:   "ssh_exec",
						Arguments:  `{"hostId":"jp-tokyo-01","command":"systemctl restart sing-box"}`,
					},
				},
			},
			{
				Target:        "magpie",
				HasToolResult: &hasToolTrue,
				Action:        "hang_ms",
				HangMs:        5000,
			},
		})

		ack, err := h.mgr.SendMessage(ctx, agent.SendMessageInput{
			Prompt:  "Cancelable continuation",
			HostIDs: []string{"jp-tokyo-01"},
		})
		if err != nil {
			t.Fatalf("SendMessage: %v", err)
		}
		if err := h.mgr.WaitRun(ctx, ack.RunID); err != nil {
			t.Fatalf("WaitRun: %v", err)
		}
		beforeDetail, err := h.mgr.GetSession(ctx, ack.SessionID)
		if err != nil {
			t.Fatalf("GetSession before: %v", err)
		}
		beforeCount := len(beforeDetail.Messages)

		pending, err := h.mgr.ListPendingHITL(ctx)
		if err != nil || len(pending) == 0 {
			t.Fatalf("ListPendingHITL: %+v (%v)", pending, err)
		}
		if _, err := h.mgr.ApproveHITL(ctx, pending[0].ApprovalID, "", "", ""); err != nil {
			t.Fatalf("ApproveHITL: %v", err)
		}

		// Wait briefly for continuation "start" stream event, then cancel via StopRun
		var contRunID string
		deadline := time.Now().Add(2 * time.Second)
		for time.Now().Before(deadline) {
			h.mu.Lock()
			for _, se := range h.streamEvents {
				if strings.HasPrefix(se.RunID, "cont_") && se.EventType == "start" {
					contRunID = se.RunID
					break
				}
			}
			h.mu.Unlock()
			if contRunID != "" {
				break
			}
			time.Sleep(10 * time.Millisecond)
		}
		if contRunID == "" {
			t.Fatalf("expected continuation start event with cont_ runID")
		}
		if err := h.mgr.StopRun(contRunID); err != nil {
			t.Fatalf("StopRun(%s): %v", contRunID, err)
		}
		if err := h.mgr.WaitAllContinuations(ctx); err != nil {
			t.Fatalf("WaitAllContinuations: %v", err)
		}

		afterDetail, err := h.mgr.GetSession(ctx, ack.SessionID)
		if err != nil {
			t.Fatalf("GetSession after: %v", err)
		}
		if len(afterDetail.Messages) != beforeCount {
			t.Fatalf("expected blank canceled continuation message to be deleted (want %d msgs, got %d)", beforeCount, len(afterDetail.Messages))
		}
		h.mu.Lock()
		sawAborted := false
		for _, se := range h.streamEvents {
			if se.RunID == contRunID && se.EventType == "aborted" {
				sawAborted = true
			}
		}
		h.mu.Unlock()
		if !sawAborted {
			t.Fatalf("expected aborted stream event for canceled continuation run %s", contRunID)
		}
	})

	t.Run("AnthropicCoalescesConsecutiveAssistantTurnsOnPostHITL", func(t *testing.T) {
		h := newTestHarness(t)
		ctx := context.Background()
		keyMeta, err := h.v.Store(ctx, vault.ScopeProviders, "AnthKeyCont", vault.KindLLMAPIKey, vault.SecretPayload{
			Secret: "sk-anth-cont-test",
		})
		if err != nil {
			t.Fatalf("Store key: %v", err)
		}
		patchOut, _ := h.cfg.Patch(config.PatchRequest{
			Caller: "user",
			Ops: []config.PatchOp{
				{
					Path: "agent.providers.anth-cont",
					Value: map[string]any{
						"kind":      "anthropic-compat",
						"endpoint":  h.httpSrv.AnthropicURL(),
						"secretRef": keyMeta.Ref,
						"enabled":   true,
						"priority":  1,
						"models":    []string{"claude-sonnet-4"},
					},
				},
				{Path: "agent.routing.primary", Value: "anth-cont"},
				{Path: "agent.routing.fallback", Value: "anth-cont"},
				{Path: "agent.autonomy", Value: "strict"},
			},
		})
		if patchOut.HITLCard == nil {
			t.Fatalf("expected HITLCard for anthropic provider patch, got %+v", patchOut)
		}
		if _, err := h.cfg.ApprovePatch(patchOut.HITLCard.Token); err != nil {
			t.Fatalf("ApprovePatch: %v", err)
		}

		hasToolFalse := false
		hasToolTrue := true
		h.httpSrv.ClearRequests()
		h.httpSrv.SetLLMRules([]agenthttp.LLMRule{
			{
				Target:        "anthropic",
				HasToolResult: &hasToolFalse,
				Action:        "stream_script",
				Script: []agenthttp.ScriptStep{
					{Kind: "text", Text: "I will request approval to restart sing-box."},
					{
						Kind:       "tool_call",
						ToolCallID: "toolu_anth_hitl",
						ToolName:   "ssh_exec",
						Arguments:  `{"hostId":"jp-tokyo-01","command":"systemctl restart sing-box"}`,
					},
				},
			},
			{
				Target:        "anthropic",
				HasToolResult: &hasToolTrue,
				Action:        "stream_script",
				Script: []agenthttp.ScriptStep{
					{Kind: "text", Text: "Anthropic post-HITL summary succeeded with coalesced assistant message."},
				},
			},
		})

		ack, err := h.mgr.SendMessage(ctx, agent.SendMessageInput{
			Prompt:  "Restart sing-box via Anthropic",
			HostIDs: []string{"jp-tokyo-01"},
		})
		if err != nil {
			t.Fatalf("SendMessage: %v", err)
		}
		if err := h.mgr.WaitRun(ctx, ack.RunID); err != nil {
			t.Fatalf("WaitRun: %v", err)
		}
		pending, err := h.mgr.ListPendingHITL(ctx)
		if err != nil || len(pending) == 0 {
			t.Fatalf("ListPendingHITL: %+v (%v)", pending, err)
		}
		if _, err := h.mgr.ApproveHITL(ctx, pending[0].ApprovalID, "", "", ""); err != nil {
			t.Fatalf("ApproveHITL: %v", err)
		}
		if err := h.mgr.WaitAllContinuations(ctx); err != nil {
			t.Fatalf("WaitAllContinuations: %v", err)
		}

		// Verify the 2nd Anthropic request had zero consecutive assistant messages
		var secondBody map[string]any
		anthCount := 0
		for _, req := range h.httpSrv.Requests() {
			if req.Target == "anthropic" {
				anthCount++
				if anthCount == 2 {
					secondBody, _ = req.BodyJSON.(map[string]any)
				}
			}
		}
		if anthCount != 2 || secondBody == nil {
			t.Fatalf("expected 2 Anthropic requests, got %d", anthCount)
		}
		msgsRaw, _ := secondBody["messages"].([]any)
		for i := 1; i < len(msgsRaw); i++ {
			prevM, _ := msgsRaw[i-1].(map[string]any)
			curM, _ := msgsRaw[i].(map[string]any)
			if prevM["role"] == curM["role"] {
				t.Fatalf("consecutive %q messages found in Anthropic payload at index %d", curM["role"], i)
			}
		}
	})
}

func TestSystemPromptIncludesMarkdownHygieneRules(t *testing.T) {
	h := newTestHarness(t)
	ctx := context.Background()
	if err := h.httpSrv.SetMagpieRunning(true); err != nil {
		t.Fatalf("SetMagpieRunning: %v", err)
	}
	h.httpSrv.ClearRequests()
	h.httpSrv.SetLLMRules([]agenthttp.LLMRule{
		{
			Target:             "magpie",
			UserPromptContains: "markdown-hygiene-check",
			OneShot:            true,
			Action:             "stream_script",
			Script:             []agenthttp.ScriptStep{{Kind: "text", Text: "# Hello Markdown"}},
		},
	})
	ack, err := h.mgr.SendMessage(ctx, agent.SendMessageInput{Prompt: "markdown-hygiene-check please render markdown"})
	if err != nil {
		t.Fatalf("SendMessage: %v", err)
	}
	if err := h.mgr.WaitRun(ctx, ack.RunID); err != nil {
		t.Fatalf("WaitRun: %v", err)
	}
	reqs := h.httpSrv.Requests()
	if len(reqs) == 0 {
		t.Fatalf("expected outbound LLM request")
	}
	body := reqs[0].BodyRaw
	for _, want := range []string{
		"Markdown formatting rules:",
		"output the rendered Markdown directly rather than wrapping it inside a ```markdown code block",
		"wrap the outer block with 4 backticks (````markdown ... ````)",
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("expected system prompt to contain %q, got body=%s", want, body)
		}
	}
}
