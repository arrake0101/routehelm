package workflow_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"routehelm/internal/agent"
	"routehelm/internal/config"
	"routehelm/internal/i18n"
	"routehelm/internal/ssh"
	"routehelm/internal/store"
	"routehelm/internal/testfixtures/agenthttp"
	"routehelm/internal/testfixtures/sshserver"
	"routehelm/internal/vault"
	"routehelm/internal/workflow"
)

type wfHarness struct {
	homeDir string
	st      *store.Store
	v       *vault.Vault
	cfg     *config.Manager
	eng     *i18n.Engine
	sshMgr  *ssh.Manager
	httpSrv *agenthttp.Server
	agtMgr  *agent.Manager
	sshSrv  *sshserver.Server
	mgr     *workflow.Manager
}

func newWFHarness(t *testing.T) *wfHarness {
	t.Helper()
	home := t.TempDir()
	t.Setenv("ROUTEHELM_HOME", home)
	paths, err := config.ResolveHomePaths()
	if err != nil {
		t.Fatalf("ResolveHomePaths: %v", err)
	}
	if err := paths.EnsureDirs(); err != nil {
		t.Fatalf("EnsureDirs: %v", err)
	}
	st, err := store.Open(paths.DBPath)
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	key := make([]byte, 32)
	for i := range key {
		key[i] = byte(i + 11)
	}
	v, err := vault.OpenWithKey(st.DB(), key)
	if err != nil {
		t.Fatalf("vault.OpenWithKey: %v", err)
	}
	cfg, err := config.NewManager(paths.SettingsPath)
	if err != nil {
		t.Fatalf("config.NewManager: %v", err)
	}
	eng, err := i18n.NewEngine(paths.LocalesDir, nil)
	if err != nil {
		t.Fatalf("i18n.NewEngine: %v", err)
	}

	sshSrv, err := sshserver.NewServer(t.TempDir())
	if err != nil {
		t.Fatalf("sshserver.NewServer: %v", err)
	}
	t.Cleanup(func() { _ = sshSrv.Close() })

	probeTS := httptest.NewServer(sshSrv.ProbeHTTPHandler())
	t.Cleanup(probeTS.Close)
	t.Setenv("ROUTEHELM_SCAMALYTICS_URL", probeTS.URL+"/ip/{ip}")
	t.Setenv("ROUTEHELM_SPEEDTEST_URL", probeTS.URL+"/speedtest/stream?mb=8")

	httpSrv, err := agenthttp.NewServer()
	if err != nil {
		t.Fatalf("agenthttp.NewServer: %v", err)
	}
	t.Cleanup(func() { _ = httpSrv.Close() })
	if err := httpSrv.SetMagpieRunning(true); err != nil {
		t.Fatalf("SetMagpieRunning: %v", err)
	}
	t.Setenv("ROUTEHELM_MAGPIE_URL", httpSrv.MagpieURL())
	t.Setenv("ROUTEHELM_MODELSDEV_URL", httpSrv.ModelsDevURL())

	ctx := context.Background()
	pwMeta, _ := v.Store(ctx, vault.ScopeSSH, "Shared PW", vault.KindSSHPassword, vault.SecretPayload{
		Secret:   sshserver.DefaultTestPassword,
		Username: "root",
	})
	_, _ = v.Store(ctx, vault.ScopeGeneric, "Secret1", vault.KindGenericSecret, vault.SecretPayload{Secret: "sk-test-secret-TOKEN12345"})
	_, _ = v.Store(ctx, vault.ScopeGeneric, "Secret2", vault.KindGenericSecret, vault.SecretPayload{Secret: "km_live_998877"})

	for _, p := range sshserver.DefaultProfiles() {
		tagsJSON, _ := json.Marshal(p.Tags)
		netMode := "public_ip"
		if p.NATPortRange != "" {
			netMode = "nat"
		}
		if err := st.UpsertHost(ctx, store.HostRecord{
			ID:          p.HostID,
			Name:        p.Name,
			Host:        "127.0.0.1",
			Port:        sshSrv.Port(p.HostID),
			Username:    p.Username,
			CredRef:     pwMeta.Ref,
			TagsJSON:    string(tagsJSON),
			Role:        p.Role,
			MonthlyBwGB: p.MonthlyBwGB,
			UsedBwGB:    p.UsedBwGB,
			NetworkMode: netMode,
			PortRange:   p.NATPortRange,
		}); err != nil {
			t.Fatalf("UpsertHost %s: %v", p.HostID, err)
		}
	}

	sshMgr := ssh.NewManager(st, v, cfg, nil, nil)
	t.Cleanup(func() { _ = sshMgr.CloseAll() })

	oaiKeyMeta, _ := v.Store(ctx, vault.ScopeProviders, "OAI Key", vault.KindLLMAPIKey, vault.SecretPayload{Secret: "sk-oai-test"})
	prov := cfg.Get().Agent.Providers["opencode-go"]
	prov.Endpoint = httpSrv.OpenAIURL()
	prov.SecretRef = oaiKeyMeta.Ref
	prov.Enabled = true
	out, _ := cfg.Patch(config.PatchRequest{
		Caller: "user",
		Ops: []config.PatchOp{
			{Path: "agent.providers.opencode-go", Value: prov},
			{Path: "agent.routing.primary", Value: "opencode-go"},
			{Path: "agent.routing.patrolModel", Value: "opencode-go"},
		},
	})
	if out.HITLCard != nil {
		_, _ = cfg.ApprovePatch(out.HITLCard.Token)
	}

	agtMgr := agent.NewManager(home, st, v, cfg, eng, sshPortAdapter{sshMgr: sshMgr}, nil, nil, nil)
	t.Cleanup(func() { _ = agtMgr.Close() })

	wfMgr := workflow.NewManager(st, v, cfg, eng, sshMgr, agtMgr, http.DefaultClient, nil, nil)
	t.Cleanup(func() { _ = wfMgr.Close() })
	agtMgr.SetWorkflowPort(wfMgr)
	agtMgr.SetWorkflowHITLCallback(func(ctx context.Context, approvalID, wfRunID, wfNodeID string, approved bool, editedCommand, reason string) {
		_, _ = wfMgr.ResumeFromHITLByApproval(ctx, wfRunID, wfNodeID, approvalID, approved, editedCommand, reason)
	})

	return &wfHarness{
		homeDir: home,
		st:      st,
		v:       v,
		cfg:     cfg,
		eng:     eng,
		sshMgr:  sshMgr,
		httpSrv: httpSrv,
		agtMgr:  agtMgr,
		sshSrv:  sshSrv,
		mgr:     wfMgr,
	}
}

type sshPortAdapter struct{ sshMgr *ssh.Manager }

func (a sshPortAdapter) ExecCommand(ctx context.Context, hostID, command string, opts agent.ExecBridgeOpts) (agent.ExecBridgeResult, error) {
	res, err := a.sshMgr.ExecCommand(ctx, hostID, command, ssh.ExecOptions{
		Timeout:        opts.Timeout,
		MaxOutputBytes: opts.MaxOutputBytes,
		Mutating:       opts.Mutating,
	})
	return agent.ExecBridgeResult{
		HostID: res.HostID, Command: res.Command, ExitCode: res.ExitCode,
		Stdout: res.Stdout, Stderr: res.Stderr, DurationMs: res.DurationMs, Truncated: res.Truncated,
	}, err
}
func (a sshPortAdapter) ReadTextPreview(ctx context.Context, hostID, remotePath string) (agent.SFTPPreviewResult, error) {
	res, err := a.sshMgr.ReadTextPreview(ctx, hostID, remotePath, 64*1024)
	return agent.SFTPPreviewResult{Path: res.Path, Size: res.Size, Content: res.Content, IsBinary: res.IsBinary, TooLarge: res.TooLarge}, err
}
func (a sshPortAdapter) SaveTextFile(ctx context.Context, hostID, remotePath, content string, createBackup bool) (agent.SFTPSaveResult, error) {
	res, err := a.sshMgr.SaveTextFile(ctx, hostID, remotePath, content, createBackup)
	return agent.SFTPSaveResult{Path: res.Path, BackupPath: res.BackupPath, Bytes: res.Bytes}, err
}
func (a sshPortAdapter) RunProbe(ctx context.Context, hostID string) (any, error) { return nil, nil }

func cloneWithMaxRTT(t *testing.T, ctx context.Context, mgr *workflow.Manager, tplID, name string, hostIDs []string, maxRTT int) workflow.Definition {
	t.Helper()
	cloned, err := mgr.CloneTemplate(ctx, tplID, name, hostIDs)
	if err != nil {
		t.Fatalf("CloneTemplate %s: %v", tplID, err)
	}
	updatedGate := false
	for i := range cloned.Nodes {
		if cloned.Nodes[i].ID == "gate_risk_04" {
			if cloned.Nodes[i].Params == nil {
				cloned.Nodes[i].Params = map[string]any{}
			}
			cloned.Nodes[i].Params["maxRttMs"] = maxRTT
			updatedGate = true
			break
		}
	}
	if !updatedGate {
		t.Fatalf("expected gate_risk_04 node in cloned %s", tplID)
	}
	saved, err := mgr.SaveWorkflow(ctx, cloned)
	if err != nil {
		t.Fatalf("SaveWorkflow %s: %v", cloned.ID, err)
	}
	return saved
}

func TestDAGValidationAndExpressionEngine(t *testing.T) {
	h := newWFHarness(t)

	// 1. Cycle detection (T2-F16-01)
	cycleDef := workflow.Definition{
		ID:   "cyc",
		Name: "Cycle",
		Nodes: []workflow.Node{
			{ID: "t1", BlockType: "trigger.manual"},
			{ID: "a", BlockType: "inspect.hostfacts"},
			{ID: "b", BlockType: "gate.if_switch", Params: map[string]any{"expression": "true"}},
		},
		Edges: []workflow.Edge{
			{ID: "e1", FromNodeID: "t1", FromPort: "pass", ToNodeID: "a"},
			{ID: "e2", FromNodeID: "a", FromPort: "pass", ToNodeID: "b"},
			{ID: "e3", FromNodeID: "b", FromPort: "pass", ToNodeID: "a"},
		},
	}
	rep := h.mgr.ValidateWorkflow(cycleDef)
	if rep.Valid {
		t.Fatalf("expected cycle DAG invalid")
	}

	// 2. Orphan node & malformed/unknown expression (T2-F16-02, T2-F16-03)
	badExprDef := workflow.Definition{
		ID:   "bad_expr",
		Name: "BadExpr",
		Nodes: []workflow.Node{
			{ID: "t1", BlockType: "trigger.manual"},
			{ID: "g1", BlockType: "gate.if_switch", Params: map[string]any{"expression": "{{ nonexistent.x == 1 }}"}},
			{ID: "orphan", BlockType: "inspect.hostfacts"},
		},
		Edges: []workflow.Edge{
			{ID: "e1", FromNodeID: "t1", FromPort: "pass", ToNodeID: "g1"},
		},
	}
	rep2 := h.mgr.ValidateWorkflow(badExprDef)
	if rep2.Valid || len(rep2.Issues) < 2 {
		t.Fatalf("expected invalid expr + orphan issues, got %+v", rep2)
	}

	// 3. Expression evaluation with English IDs & Chinese aliases
	vars := map[string]any{
		"inspect_02": map[string]any{"fraud_score": 18, "loss_pct": 0.0},
		"画像":         map[string]any{"os": "Debian 12", "virt": "kvm"},
	}
	ok1, err := workflow.EvalBool("{{ inspect_02.fraud_score <= 45 && inspect_02.loss_pct <= 2 }}", vars)
	if err != nil || !ok1 {
		t.Fatalf("expected English expression true, got %v %v", ok1, err)
	}
	interp, err := workflow.InterpolateString("OS={{ 画像.os }}", vars)
	if err != nil || interp != "OS=Debian 12" {
		t.Fatalf("expected Chinese alias interpolation, got %q (%v)", interp, err)
	}
}

func TestOfficialTemplatesImmutabilityCloneAndCron(t *testing.T) {
	h := newWFHarness(t)
	ctx := context.Background()

	tpls := h.mgr.ListTemplates()
	if len(tpls) != 5 {
		t.Fatalf("expected 5 official templates, got %d", len(tpls))
	}

	// Immutability check (T2-F15-04)
	if _, err := h.mgr.SaveWorkflow(ctx, tpls[0].Definition); !errors.Is(err, workflow.ErrOfficialImmutable) {
		t.Fatalf("expected ErrOfficialImmutable on overwrite, got %v", err)
	}
	if err := h.mgr.DeleteWorkflow(ctx, tpls[0].ID); !errors.Is(err, workflow.ErrOfficialImmutable) {
		t.Fatalf("expected ErrOfficialImmutable on delete, got %v", err)
	}

	// Clone with duplicate name auto-suffixing (T2-F15-02)
	c1, err := h.mgr.CloneTemplate(ctx, "tpl-02-direct-proxy", "东京直连开荒定制流", []string{"jp-tokyo-01"})
	if err != nil {
		t.Fatalf("CloneTemplate 1: %v", err)
	}
	c2, err := h.mgr.CloneTemplate(ctx, "tpl-02-direct-proxy", "东京直连开荒定制流", []string{"jp-tokyo-01"})
	if err != nil {
		t.Fatalf("CloneTemplate 2: %v", err)
	}
	if c1.Name == c2.Name {
		t.Fatalf("expected duplicate workflow name to auto-suffix, both got %q", c1.Name)
	}

	// Invalid Cron rejected (T2-F15-01)
	for _, bad := range []string{"99 * * * *", "* * *", "invalid-cron"} {
		if _, err := h.mgr.SetCronEnabled(ctx, c1.ID, bad, true); !errors.Is(err, workflow.ErrInvalidCron) {
			t.Fatalf("expected ErrInvalidCron for %q, got %v", bad, err)
		}
	}

	// Missing host rejected before run (T2-F15-03)
	if _, err := h.mgr.RunWorkflow(ctx, workflow.RunRequest{
		WorkflowID: c1.ID,
		HostIDs:    []string{"deleted-host-99"},
	}); !errors.Is(err, workflow.ErrMissingHost) {
		t.Fatalf("expected ErrMissingHost, got %v", err)
	}

	// Template 05 Cron + 0-Token clean vs error_with_secrets (T1-F15-05)
	c5, err := h.mgr.CloneTemplate(ctx, "tpl-05-cron-log-agent", "Hourly Patrol", []string{"jp-tokyo-01"})
	if err != nil {
		t.Fatalf("CloneTemplate 05: %v", err)
	}
	c5, err = h.mgr.SetCronEnabled(ctx, c5.ID, "*/5 * * * *", true)
	if err != nil || !c5.CronEnabled {
		t.Fatalf("SetCronEnabled: %v", err)
	}
	if len(h.mgr.ListActiveCronSessions()) != 1 {
		t.Fatalf("expected 1 active cron session")
	}

	h.sshSrv.SetJournalErrors("jp-tokyo-01", false)
	h.httpSrv.ClearRequests()
	runClean, err := h.mgr.TriggerCronNow(ctx, c5.ID)
	if err != nil || runClean.Status != "passed" || !runClean.ZeroTokens {
		t.Fatalf("expected clean cron run with ZeroTokens=true, got %+v (%v)", runClean, err)
	}
	if reqs := h.httpSrv.Requests(); len(reqs) != 0 {
		t.Fatalf("expected 0 LLM calls on clean rule_prefilter, got %d", len(reqs))
	}

	h.sshSrv.SetJournalErrors("jp-tokyo-01", true)
	runErrLogs, err := h.mgr.TriggerCronNow(ctx, c5.ID)
	if err != nil || runErrLogs.Status != "passed" || runErrLogs.ZeroTokens {
		t.Fatalf("expected error-log cron run to invoke AI (ZeroTokens=false), got %+v (%v)", runErrLogs, err)
	}
	if reqs := h.httpSrv.Requests(); len(reqs) == 0 {
		t.Fatalf("expected LLM call on error logs")
	}
	// Verify no secrets leaked to LLM inspector or step logs
	if leaks := h.httpSrv.AssertNoLeaks(); len(leaks) != 0 {
		t.Fatalf("inspector detected secret leak: %+v", leaks)
	}

	// Disable Cron and Delete workflow (T2-F15-05)
	if _, err := h.mgr.SetCronEnabled(ctx, c5.ID, "", false); err != nil {
		t.Fatalf("disable cron: %v", err)
	}
	if err := h.mgr.DeleteWorkflow(ctx, c5.ID); err != nil {
		t.Fatalf("DeleteWorkflow: %v", err)
	}
	if len(h.mgr.ListActiveCronSessions()) != 0 {
		t.Fatalf("expected 0 cron sessions after delete")
	}
}

func TestTemplates01To04CircuitBreakerCanaryAndRescueHITL(t *testing.T) {
	h := newWFHarness(t)
	ctx := context.Background()

	// 1. Template 01 on bad-vps-04 -> hard circuit-breaker zero-write + en-US refund evidence (T1-F15-03, T1-F18-04)
	runT01, err := h.mgr.RunWorkflow(ctx, workflow.RunRequest{
		WorkflowID: "tpl-01-new-vps-audit",
		HostIDs:    []string{"bad-vps-04"},
	})
	if err != nil {
		t.Fatalf("Run T01: %v", err)
	}
	if runT01.Status != "circuit_broken" {
		t.Fatalf("expected circuit_broken on bad-vps-04, got %s", runT01.Status)
	}
	if h.sshSrv.MutatingCount("bad-vps-04") != 0 {
		t.Fatalf("expected 0 mutating commands on bad-vps-04, got %d", h.sshSrv.MutatingCount("bad-vps-04"))
	}
	ev, ok := runT01.RefundEvidence["bad-vps-04"]
	if !ok || !ev.ZeroWrite || !ev.IsPureASCII {
		t.Fatalf("expected pure-ASCII ZeroWrite refund evidence, got %+v", ev)
	}

	// 2. Template 03 on us-lax-03 -> skips direct RTT (142ms) and passes! (T1-F15-03)
	runT03, err := h.mgr.RunWorkflow(ctx, workflow.RunRequest{
		WorkflowID: "tpl-03-unlock-landing",
		HostIDs:    []string{"us-lax-03"},
	})
	if err != nil || runT03.Status != "passed" {
		t.Fatalf("expected Template 03 PASS on us-lax-03, got %+v (%v)", runT03, err)
	}

	// 3. Canary Stage 1 stop_on_error halts before Stage 2 (T2-F18-01)
	runCanaryStop, err := h.mgr.RunWorkflow(ctx, workflow.RunRequest{
		WorkflowID: "tpl-02-direct-proxy",
		HostIDs:    []string{"bad-vps-04", "jp-tokyo-01", "sg-bgp-02"},
		Mode:       "canary",
		FailPolicy: "stop_on_error",
	})
	if err != nil {
		t.Fatalf("Run canary stop: %v", err)
	}
	if runCanaryStop.HostStates["jp-tokyo-01"].Status != "skipped" || h.sshSrv.MutatingCount("jp-tokyo-01") != 0 {
		t.Fatalf("expected jp-tokyo-01 skipped with 0 writes on canary failure, got %+v", runCanaryStop.HostStates["jp-tokyo-01"])
	}

	// 4. Canary Stage 1 pass -> Stage 2 continue_on_error + single-host retry (T2-F18-02)
	runCanaryCont, err := h.mgr.RunWorkflow(ctx, workflow.RunRequest{
		WorkflowID: "tpl-04-linux-harden",
		HostIDs:    []string{"jp-tokyo-01", "bad-vps-04", "lxc-nat-05"},
		Mode:       "canary",
		FailPolicy: "continue_on_error",
	})
	if err != nil {
		t.Fatalf("Run T04 canary: %v", err)
	}
	if runCanaryCont.HostStates["jp-tokyo-01"].Status != "pass" || runCanaryCont.HostStates["lxc-nat-05"].Status != "pass" {
		t.Fatalf("expected jp-tokyo-01 and lxc-nat-05 pass, got %+v", runCanaryCont.HostStates)
	}
	// Force auth fail on bad-vps-04 (and drop pooled conn), run again, then clear and RetryRunHost ONLY on bad-vps-04
	h.sshSrv.ForceAuthFail("bad-vps-04", true)
	h.sshSrv.DropActiveConnections("bad-vps-04")
	runRetryBase, err := h.mgr.RunWorkflow(ctx, workflow.RunRequest{
		WorkflowID: "tpl-04-linux-harden",
		HostIDs:    []string{"jp-tokyo-01", "bad-vps-04", "sg-bgp-02"},
		Mode:       "canary",
		FailPolicy: "continue_on_error",
	})
	if err != nil || runRetryBase.HostStates["bad-vps-04"].Status != "fail" || runRetryBase.HostStates["sg-bgp-02"].Status != "pass" {
		t.Fatalf("expected bad-vps-04 fail and sg-bgp-02 pass, got %+v", runRetryBase.HostStates)
	}
	sgAuditBefore := len(h.sshSrv.AuditLog("sg-bgp-02"))
	h.sshSrv.ForceAuthFail("bad-vps-04", false)
	retried, err := h.mgr.RetryRunHost(ctx, runRetryBase.ID, "bad-vps-04")
	if err != nil || retried.HostStates["bad-vps-04"].Status != "pass" {
		t.Fatalf("expected RetryRunHost pass on bad-vps-04, got %+v (%v)", retried.HostStates["bad-vps-04"], err)
	}
	if len(h.sshSrv.AuditLog("sg-bgp-02")) != sgAuditBefore {
		t.Fatalf("RetryRunHost must not re-run sg-bgp-02")
	}

	// 5. E2E failure auto-rollback .prev -> ROLLED_BACK (T2-F18-03)
	// Clone tpl-02-direct-proxy with relaxed maxRttMs=1500 so localhost -race jitter on jp-tokyo-01
	// cannot spuriously trip gate_risk_04 before deploy_06/verify_08.
	clonedT2Rescue := cloneWithMaxRTT(t, ctx, h.mgr, "tpl-02-direct-proxy", "Rescue Rollback Flow", []string{"jp-tokyo-01"}, 1500)
	origCfg := `{"log":{"level":"info"},"good_v1":true}`
	_, _ = h.sshMgr.SaveTextFile(ctx, "jp-tokyo-01", "/etc/sing-box/config.json", origCfg, false)
	h.sshSrv.SetServiceActionFault("jp-tokyo-01", false, true)
	runRollback, err := h.mgr.RunWorkflow(ctx, workflow.RunRequest{
		WorkflowID: clonedT2Rescue.ID,
		HostIDs:    []string{"jp-tokyo-01"},
	})
	if err != nil || runRollback.HostStates["jp-tokyo-01"].Status != "rolled_back" {
		t.Fatalf("expected rolled_back status on failE2EVerify, got %+v (%v)", runRollback.HostStates["jp-tokyo-01"], err)
	}
	diskAfter, _ := os.ReadFile(filepath.Join(h.sshSrv.FSRoot("jp-tokyo-01"), "etc", "sing-box", "config.json"))
	if strings.TrimSpace(string(diskAfter)) != origCfg {
		t.Fatalf("expected /etc/sing-box/config.json restored to GOOD_V1, got %s", string(diskAfter))
	}

	// 6. Error-port -> AI3 HITL breakpoint pause & ApproveHITL resume (T1-F18-05) & RejectHITL abort (T2-F18-04)
	h.sshSrv.SetServiceActionFault("jp-tokyo-01", true, false)
	runPaused, err := h.mgr.RunWorkflow(ctx, workflow.RunRequest{
		WorkflowID: clonedT2Rescue.ID,
		HostIDs:    []string{"jp-tokyo-01"},
	})
	if err != nil || runPaused.Status != "waiting_hitl" || runPaused.PendingHITLID == "" {
		t.Fatalf("expected waiting_hitl breakpoint on sing-box restart fault, got %+v (%v)", runPaused, err)
	}
	// Fix fault and ApproveHITL -> resumes and passes A6 E2E verify!
	h.sshSrv.SetServiceActionFault("jp-tokyo-01", false, false)
	if _, err := h.agtMgr.ApproveHITL(ctx, runPaused.PendingHITLID, "systemctl restart sing-box", "", ""); err != nil {
		t.Fatalf("ApproveHITL rescue: %v", err)
	}
	runResumed, err := h.mgr.GetRunDetail(ctx, runPaused.ID)
	if err != nil || runResumed.Status != "passed" {
		t.Fatalf("expected resumed workflow passed, got %+v (%v)", runResumed, err)
	}

	// RejectHITL aborts cleanly (T2-F18-04)
	h.sshSrv.SetServiceActionFault("jp-tokyo-01", true, false)
	runPaused2, err := h.mgr.RunWorkflow(ctx, workflow.RunRequest{
		WorkflowID: clonedT2Rescue.ID,
		HostIDs:    []string{"jp-tokyo-01"},
	})
	if err != nil || runPaused2.Status != "waiting_hitl" {
		t.Fatalf("expected waiting_hitl #2, got %+v (%v)", runPaused2, err)
	}
	if _, err := h.agtMgr.RejectHITL(ctx, runPaused2.PendingHITLID, "abort repair"); err != nil {
		t.Fatalf("RejectHITL rescue: %v", err)
	}
	runAborted, _ := h.mgr.GetRunDetail(ctx, runPaused2.ID)
	if runAborted.Status != "aborted" {
		t.Fatalf("expected aborted status after RejectHITL, got %+v", runAborted)
	}
}

func TestParallelMultiHostRaceAndDualPauseResume(t *testing.T) {
	var emitMu sync.Mutex
	var emittedRuns []workflow.RunDetail
	home := t.TempDir()
	t.Setenv("ROUTEHELM_HOME", home)
	paths, _ := config.ResolveHomePaths()
	_ = paths.EnsureDirs()
	st, err := store.Open(paths.DBPath)
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	key := make([]byte, 32)
	for i := range key {
		key[i] = byte(i + 21)
	}
	v, _ := vault.OpenWithKey(st.DB(), key)
	cfg, _ := config.NewManager(paths.SettingsPath)
	eng, _ := i18n.NewEngine(paths.LocalesDir, nil)
	sshSrv, err := sshserver.NewServer(t.TempDir())
	if err != nil {
		t.Fatalf("sshserver.NewServer: %v", err)
	}
	t.Cleanup(func() { _ = sshSrv.Close() })
	probeTS := httptest.NewServer(sshSrv.ProbeHTTPHandler())
	t.Cleanup(probeTS.Close)
	t.Setenv("ROUTEHELM_SCAMALYTICS_URL", probeTS.URL+"/ip/{ip}")
	t.Setenv("ROUTEHELM_SPEEDTEST_URL", probeTS.URL+"/speedtest/stream?mb=4")

	httpSrv, _ := agenthttp.NewServer()
	t.Cleanup(func() { _ = httpSrv.Close() })
	_ = httpSrv.SetMagpieRunning(true)
	t.Setenv("ROUTEHELM_MAGPIE_URL", httpSrv.MagpieURL())
	t.Setenv("ROUTEHELM_MODELSDEV_URL", httpSrv.ModelsDevURL())

	ctx := context.Background()
	pwMeta, _ := v.Store(ctx, vault.ScopeSSH, "Shared PW", vault.KindSSHPassword, vault.SecretPayload{
		Secret:   sshserver.DefaultTestPassword,
		Username: "root",
	})
	for _, p := range sshserver.DefaultProfiles() {
		tagsJSON, _ := json.Marshal(p.Tags)
		netMode := "public_ip"
		if p.NATPortRange != "" {
			netMode = "nat"
		}
		_ = st.UpsertHost(ctx, store.HostRecord{
			ID:          p.HostID,
			Name:        p.Name,
			Host:        "127.0.0.1",
			Port:        sshSrv.Port(p.HostID),
			Username:    p.Username,
			CredRef:     pwMeta.Ref,
			TagsJSON:    string(tagsJSON),
			Role:        p.Role,
			MonthlyBwGB: p.MonthlyBwGB,
			UsedBwGB:    p.UsedBwGB,
			NetworkMode: netMode,
			PortRange:   p.NATPortRange,
		})
	}
	sshMgr := ssh.NewManager(st, v, cfg, nil, nil)
	t.Cleanup(func() { _ = sshMgr.CloseAll() })
	agtMgr := agent.NewManager(home, st, v, cfg, eng, sshPortAdapter{sshMgr: sshMgr}, nil, nil, nil)
	t.Cleanup(func() { _ = agtMgr.Close() })

	wfMgr := workflow.NewManager(st, v, cfg, eng, sshMgr, agtMgr, http.DefaultClient, func(ev string, data any) {
		if ev == "workflow:run_updated" {
			b, _ := json.Marshal(data)
			if strings.Contains(string(b), `"steps":null`) {
				t.Errorf("workflow:run_updated emitted steps:null: %s", string(b))
			}
			var rd workflow.RunDetail
			_ = json.Unmarshal(b, &rd)
			emitMu.Lock()
			emittedRuns = append(emittedRuns, rd)
			emitMu.Unlock()
		}
	}, nil)
	t.Cleanup(func() { _ = wfMgr.Close() })
	agtMgr.SetWorkflowPort(wfMgr)
	agtMgr.SetWorkflowHITLCallback(func(ctx context.Context, approvalID, wfRunID, wfNodeID string, approved bool, editedCommand, reason string) {
		_, _ = wfMgr.ResumeFromHITLByApproval(ctx, wfRunID, wfNodeID, approvalID, approved, editedCommand, reason)
	})

	// 1. Parallel 3-host run under -race + Steps non-nil verification
	clonedT1 := cloneWithMaxRTT(t, ctx, wfMgr, "tpl-01-new-vps-audit", "Parallel Race Audit Flow", []string{"jp-tokyo-01", "sg-bgp-02", "lxc-nat-05"}, 1500)
	runPar, err := wfMgr.RunWorkflow(ctx, workflow.RunRequest{
		WorkflowID: clonedT1.ID,
		HostIDs:    []string{"jp-tokyo-01", "sg-bgp-02", "lxc-nat-05"},
		Mode:       "parallel",
	})
	if err != nil || runPar.Status != "passed" {
		t.Fatalf("expected parallel 3-host pass, got %+v (%v)", runPar, err)
	}
	runsList, _ := wfMgr.ListRuns(ctx, clonedT1.ID, 5)
	if len(runsList) == 0 || runsList[0].Steps == nil {
		t.Fatalf("expected non-nil Steps in ListRuns")
	}
	listJSON, _ := json.Marshal(runsList)
	if strings.Contains(string(listJSON), `"steps":null`) {
		t.Fatalf("ListRuns serialized steps:null")
	}
	emitMu.Lock()
	if len(emittedRuns) == 0 {
		emitMu.Unlock()
		t.Fatalf("expected emitted workflow:run_updated events")
	}
	emitMu.Unlock()

	// Clone tpl-02-direct-proxy for parallel -race tests with relaxed maxRttMs (1500ms) so localhost CPU jitter
	// under -race never trips gate_risk_04 on healthy hosts (jp-tokyo-01, sg-bgp-02), while bad-vps-04 still
	// deterministically trips circuit_broken via fraud_score=88 > 45 and lossPct.
	clonedT2, err := wfMgr.CloneTemplate(ctx, "tpl-02-direct-proxy", "Parallel Race Flow", []string{"jp-tokyo-01", "sg-bgp-02", "bad-vps-04"})
	if err != nil {
		t.Fatalf("CloneTemplate tpl-02-direct-proxy: %v", err)
	}
	updatedGate := false
	for i := range clonedT2.Nodes {
		if clonedT2.Nodes[i].ID == "gate_risk_04" {
			if clonedT2.Nodes[i].Params == nil {
				clonedT2.Nodes[i].Params = map[string]any{}
			}
			clonedT2.Nodes[i].Params["maxRttMs"] = 1500
			updatedGate = true
			break
		}
	}
	if !updatedGate {
		t.Fatalf("expected gate_risk_04 node in cloned tpl-02-direct-proxy")
	}
	clonedT2, err = wfMgr.SaveWorkflow(ctx, clonedT2)
	if err != nil {
		t.Fatalf("SaveWorkflow clonedT2: %v", err)
	}

	// 2. Parallel dual pause on BOTH jp-tokyo-01 and sg-bgp-02, approve Host 2 FIRST!
	sshSrv.SetServiceActionFault("jp-tokyo-01", true, false)
	sshSrv.SetServiceActionFault("sg-bgp-02", true, false)
	dualRun, err := wfMgr.RunWorkflow(ctx, workflow.RunRequest{
		WorkflowID: clonedT2.ID,
		HostIDs:    []string{"jp-tokyo-01", "sg-bgp-02"},
		Mode:       "parallel",
		FailPolicy: "continue_on_error",
	})
	if err != nil || dualRun.Status != "waiting_hitl" {
		t.Fatalf("expected dual waiting_hitl, got %+v (%v)", dualRun, err)
	}
	jpHITL := dualRun.HostStates["jp-tokyo-01"].PendingHITLID
	sgHITL := dualRun.HostStates["sg-bgp-02"].PendingHITLID
	if jpHITL == "" || sgHITL == "" || jpHITL == sgHITL {
		t.Fatalf("expected distinct non-empty HITL IDs for both hosts, got jp=%q sg=%q", jpHITL, sgHITL)
	}

	sshSrv.SetServiceActionFault("sg-bgp-02", false, false)
	if _, err := agtMgr.ApproveHITL(ctx, sgHITL, "systemctl restart sing-box", "", ""); err != nil {
		t.Fatalf("ApproveHITL sg-bgp-02: %v", err)
	}
	mid, err := wfMgr.GetRunDetail(ctx, dualRun.ID)
	if err != nil || mid.Status != "waiting_hitl" || mid.HostStates["sg-bgp-02"].Status != "pass" || mid.HostStates["jp-tokyo-01"].Status != "waiting_hitl" {
		t.Fatalf("expected sg pass and jp still waiting_hitl, got status=%s states=%+v", mid.Status, mid.HostStates)
	}

	sshSrv.SetServiceActionFault("jp-tokyo-01", false, false)
	if _, err := agtMgr.ApproveHITL(ctx, jpHITL, "systemctl restart sing-box", "", ""); err != nil {
		t.Fatalf("ApproveHITL jp-tokyo-01: %v", err)
	}
	fin, err := wfMgr.GetRunDetail(ctx, dualRun.ID)
	if err != nil || fin.Status != "passed" {
		t.Fatalf("expected dual parallel run passed after second approve, got %+v (%v)", fin, err)
	}

	// 3. Mixed pass + waiting_hitl in parallel mode across multiple rounds (regression for syncHostWorkflowRunRecord RunDetail race)
	t.Run("MixedPassAndWaitingHITL", func(t *testing.T) {
		hosts := []string{"jp-tokyo-01", "sg-bgp-02"}
		for round := 0; round < 4; round++ {
			pausedHost := hosts[round%len(hosts)]
			for _, hid := range hosts {
				sshSrv.SetServiceActionFault(hid, hid == pausedHost, false)
			}
			mixedRun, err := wfMgr.RunWorkflow(ctx, workflow.RunRequest{
				WorkflowID: clonedT2.ID,
				HostIDs:    hosts,
				Mode:       "parallel",
				FailPolicy: "continue_on_error",
			})
			if err != nil || mixedRun.Status != "waiting_hitl" {
				t.Fatalf("round %d: expected waiting_hitl, got %+v (%v)", round, mixedRun, err)
			}
			pausedState := mixedRun.HostStates[pausedHost]
			if pausedState.Status != "waiting_hitl" || pausedState.PendingHITLID == "" {
				t.Fatalf("round %d: expected %s waiting_hitl with PendingHITLID, got %+v", round, pausedHost, pausedState)
			}
			if mixedRun.PendingHITLID != pausedState.PendingHITLID {
				t.Fatalf("round %d: expected run PendingHITLID=%q, got %q", round, pausedState.PendingHITLID, mixedRun.PendingHITLID)
			}

			for _, hid := range hosts {
				if hid == pausedHost {
					continue
				}
				if got := mixedRun.HostStates[hid].Status; got != "pass" {
					t.Fatalf("round %d: expected passing host %s status=pass, got %+v", round, hid, mixedRun.HostStates[hid])
				}
				rows, rerr := st.ListHostWorkflowRuns(ctx, hid, 5)
				if rerr != nil || len(rows) == 0 {
					t.Fatalf("round %d: ListHostWorkflowRuns(%s): %+v (%v)", round, hid, rows, rerr)
				}
				wantID := mixedRun.ID + "::" + hid
				if rows[0].ID != wantID || rows[0].WorkflowRunID != mixedRun.ID || rows[0].Status != "passed" {
					t.Fatalf("round %d: expected host_workflow_runs[%s] id=%s wfRunId=%s status=passed, got %+v",
						round, hid, wantID, mixedRun.ID, rows[0])
				}
			}

			sshSrv.SetServiceActionFault(pausedHost, false, false)
			if _, err := agtMgr.ApproveHITL(ctx, pausedState.PendingHITLID, "systemctl restart sing-box", "", ""); err != nil {
				t.Fatalf("round %d: ApproveHITL(%s): %v", round, pausedHost, err)
			}
			resumed, err := wfMgr.GetRunDetail(ctx, mixedRun.ID)
			if err != nil || resumed.Status != "passed" || resumed.PendingHITLID != "" || resumed.PendingNodeID != "" {
				t.Fatalf("round %d: expected resumed run passed with cleared pending HITL, got %+v (%v)", round, resumed, err)
			}
			for _, hid := range hosts {
				if got := resumed.HostStates[hid].Status; got != "pass" {
					t.Fatalf("round %d: expected final host %s status=pass, got %+v", round, hid, resumed.HostStates[hid])
				}
				rows, rerr := st.ListHostWorkflowRuns(ctx, hid, 5)
				if rerr != nil || len(rows) == 0 {
					t.Fatalf("round %d: final ListHostWorkflowRuns(%s): %+v (%v)", round, hid, rows, rerr)
				}
				wantID := mixedRun.ID + "::" + hid
				if rows[0].ID != wantID || rows[0].WorkflowRunID != mixedRun.ID || rows[0].Status != "passed" {
					t.Fatalf("round %d: expected final host_workflow_runs[%s] id=%s wfRunId=%s status=passed, got %+v",
						round, hid, wantID, mixedRun.ID, rows[0])
				}
			}
		}

		// 3-host parallel mixed: jp-tokyo-01 (pass) + bad-vps-04 (circuit_broken) + sg-bgp-02 (waiting_hitl)
		sshSrv.SetServiceActionFault("jp-tokyo-01", false, false)
		sshSrv.SetServiceActionFault("sg-bgp-02", true, false)
		triRun, err := wfMgr.RunWorkflow(ctx, workflow.RunRequest{
			WorkflowID: clonedT2.ID,
			HostIDs:    []string{"jp-tokyo-01", "sg-bgp-02", "bad-vps-04"},
			Mode:       "parallel",
			FailPolicy: "continue_on_error",
		})
		if err != nil || triRun.Status != "waiting_hitl" {
			t.Fatalf("3-host mixed: expected waiting_hitl, got %+v (%v)", triRun, err)
		}
		if triRun.HostStates["jp-tokyo-01"].Status != "pass" ||
			triRun.HostStates["bad-vps-04"].Status != "circuit_broken" ||
			triRun.HostStates["sg-bgp-02"].Status != "waiting_hitl" {
			t.Fatalf("3-host mixed: unexpected hostStates %+v", triRun.HostStates)
		}
		sshSrv.SetServiceActionFault("sg-bgp-02", false, false)
		if _, err := agtMgr.ApproveHITL(ctx, triRun.HostStates["sg-bgp-02"].PendingHITLID, "systemctl restart sing-box", "", ""); err != nil {
			t.Fatalf("3-host mixed: ApproveHITL sg-bgp-02: %v", err)
		}
		triFinal, err := wfMgr.GetRunDetail(ctx, triRun.ID)
		if err != nil || triFinal.Status != "failed" ||
			triFinal.HostStates["jp-tokyo-01"].Status != "pass" ||
			triFinal.HostStates["sg-bgp-02"].Status != "pass" ||
			triFinal.HostStates["bad-vps-04"].Status != "circuit_broken" {
			t.Fatalf("3-host mixed: unexpected final run %+v (%v)", triFinal, err)
		}
		if _, ok := triFinal.RefundEvidence["bad-vps-04"]; !ok {
			t.Fatalf("3-host mixed: expected bad-vps-04 RefundEvidence preserved")
		}
	})
}

func TestCanaryMultiHostSequentialHITLAndHostQueue(t *testing.T) {
	h := newWFHarness(t)
	ctx := context.Background()

	// Clone tpl-02-direct-proxy with maxRttMs=1500 so Stage 1 jp-tokyo-01 and Stage 2 sg-bgp-02
	// cannot spuriously trip under -race CPU load, while Host 3 (bad-vps-04) deterministically
	// trips gate_risk_04 via fraud_score=88 > 45 and lossPct.
	clonedT2 := cloneWithMaxRTT(t, ctx, h.mgr, "tpl-02-direct-proxy", "Canary Sequential HITL Flow", []string{"jp-tokyo-01", "sg-bgp-02", "bad-vps-04"}, 1500)

	h.sshSrv.SetServiceActionFault("jp-tokyo-01", true, false)
	h.sshSrv.SetServiceActionFault("sg-bgp-02", true, false)

	run, err := h.mgr.RunWorkflow(ctx, workflow.RunRequest{
		WorkflowID: clonedT2.ID,
		HostIDs:    []string{"jp-tokyo-01", "sg-bgp-02", "bad-vps-04"},
		Mode:       "canary",
		FailPolicy: "stop_on_error",
	})
	if err != nil || run.Status != "waiting_hitl" {
		t.Fatalf("expected canary stage1 waiting_hitl, got %+v (%v)", run, err)
	}
	if run.HostStates["sg-bgp-02"].Status != "pending" || run.HostStates["bad-vps-04"].Status != "pending" {
		t.Fatalf("expected queued hosts still pending, got %+v", run.HostStates)
	}

	// Approve Host 1 -> Host 2 pauses at HITL, Host 3 MUST remain pending (not executed prematurely!)
	h.sshSrv.SetServiceActionFault("jp-tokyo-01", false, false)
	if _, err := h.agtMgr.ApproveHITL(ctx, run.PendingHITLID, "systemctl restart sing-box", "", ""); err != nil {
		t.Fatalf("ApproveHITL host 1: %v", err)
	}
	mid, err := h.mgr.GetRunDetail(ctx, run.ID)
	if err != nil || mid.Status != "waiting_hitl" || mid.PendingHITLID == "" {
		t.Fatalf("expected waiting_hitl on host 2, got %+v (%v)", mid, err)
	}
	if mid.HostStates["jp-tokyo-01"].Status != "pass" || mid.HostStates["sg-bgp-02"].Status != "waiting_hitl" || mid.HostStates["bad-vps-04"].Status != "pending" {
		t.Fatalf("unexpected sequential hostStates after host1 approve: %+v", mid.HostStates)
	}

	// Approve Host 2 -> Host 3 executes and hits circuit_broken (fraud_score=88 > 45 & lossPct)
	h.sshSrv.SetServiceActionFault("sg-bgp-02", false, false)
	if _, err := h.agtMgr.ApproveHITL(ctx, mid.PendingHITLID, "systemctl restart sing-box", "", ""); err != nil {
		t.Fatalf("ApproveHITL host 2: %v", err)
	}
	fin, err := h.mgr.GetRunDetail(ctx, run.ID)
	if err != nil {
		t.Fatalf("GetRunDetail final: %v", err)
	}
	if fin.HostStates["jp-tokyo-01"].Status != "pass" || fin.HostStates["sg-bgp-02"].Status != "pass" || fin.HostStates["bad-vps-04"].Status != "circuit_broken" {
		t.Fatalf("expected jp=pass sg=pass bad-vps-04=circuit_broken, got %+v", fin.HostStates)
	}
}

func TestTemplate05CronReportCategoryAndUnreadCount(t *testing.T) {
	h := newWFHarness(t)
	ctx := context.Background()

	c5, err := h.mgr.CloneTemplate(ctx, "tpl-05-cron-log-agent", "Patrol Cron Test", []string{"jp-tokyo-01"})
	if err != nil {
		t.Fatalf("CloneTemplate: %v", err)
	}
	h.sshSrv.SetJournalErrors("jp-tokyo-01", true)
	run, err := h.mgr.TriggerCronNow(ctx, c5.ID)
	if err != nil || run.Status != "passed" || run.ZeroTokens {
		t.Fatalf("expected error cron run passed with AI, got %+v (%v)", run, err)
	}
	cronSessions, err := h.agtMgr.ListSessions(ctx, agent.SessionFilter{Category: store.CategoryCronReport})
	if err != nil || len(cronSessions) == 0 {
		t.Fatalf("expected >=1 cron_report session, got %+v (%v)", cronSessions, err)
	}
	if !cronSessions[0].Pinned || !cronSessions[0].Unread {
		t.Fatalf("expected high-severity cron_report pinned & unread, got %+v", cronSessions[0])
	}
	if cnt := h.agtMgr.UnreadCronCount(ctx); cnt < 1 {
		t.Fatalf("expected UnreadCronCount >= 1, got %d", cnt)
	}
	autoDiagSessions, _ := h.agtMgr.ListSessions(ctx, agent.SessionFilter{Category: store.CategoryAutoDiag})
	if len(autoDiagSessions) != 0 {
		t.Fatalf("expected 0 auto_diag sessions for cron_report patrol, got %d", len(autoDiagSessions))
	}
}

func TestTargetHostFilterAndCircuitBreakerEdgeCases(t *testing.T) {
	h := newWFHarness(t)
	ctx := context.Background()

	// 1. target.host_filter resolution when HostIDs is empty
	filterDef := workflow.Definition{
		ID:   "wf_filter_only",
		Name: "Filter Only",
		Nodes: []workflow.Node{
			{ID: "t1", BlockType: "trigger.manual"},
			{ID: "s1", BlockType: "target.host_filter", Params: map[string]any{"tag": "直连", "role": "direct"}},
			{ID: "i1", BlockType: "inspect.hostfacts"},
		},
		Edges: []workflow.Edge{
			{ID: "e1", FromNodeID: "t1", FromPort: "pass", ToNodeID: "s1"},
			{ID: "e2", FromNodeID: "s1", FromPort: "pass", ToNodeID: "i1"},
		},
	}
	runFilter, err := h.mgr.RunWorkflow(ctx, workflow.RunRequest{
		Definition: &filterDef,
		Mode:       "parallel",
	})
	if err != nil || runFilter.Status != "passed" || len(runFilter.HostIDs) == 0 {
		t.Fatalf("expected target.host_filter matched hosts executed, got %+v (%v)", runFilter, err)
	}

	// 2. Prior mutation before gate.circuit_breaker + fail-port aggregator execution without mutating action
	mutBefore := h.sshSrv.MutatingCount("bad-vps-04")
	cbDef := workflow.Definition{
		ID:   "wf_cb_mutated",
		Name: "CB With Prior Mutation",
		Nodes: []workflow.Node{
			{ID: "t1", BlockType: "trigger.manual"},
			{ID: "a1", BlockType: "action.ssh_exec", Params: map[string]any{"command": "mkdir -p /tmp/cbtest", "mutating": true}},
			{ID: "i3", BlockType: "inspect.fraud_unlock"},
			{ID: "g2", BlockType: "gate.circuit_breaker", Params: map[string]any{"expression": "{{ 欺诈.fraud_score <= 45 }}"}},
			{ID: "agg", BlockType: "target.result_aggregator"},
			{ID: "mut_after", BlockType: "action.ssh_exec", Params: map[string]any{"command": "mkdir -p /tmp/should_not_run", "mutating": true}},
		},
		Edges: []workflow.Edge{
			{ID: "e1", FromNodeID: "t1", FromPort: "pass", ToNodeID: "a1"},
			{ID: "e2", FromNodeID: "a1", FromPort: "pass", ToNodeID: "i3"},
			{ID: "e3", FromNodeID: "i3", FromPort: "pass", ToNodeID: "g2"},
			{ID: "e4", FromNodeID: "g2", FromPort: "fail", ToNodeID: "agg"},
			{ID: "e5", FromNodeID: "g2", FromPort: "pass", ToNodeID: "mut_after"},
			{ID: "e6", FromNodeID: "agg", FromPort: "pass", ToNodeID: "mut_after"},
		},
	}
	runCB, err := h.mgr.RunWorkflow(ctx, workflow.RunRequest{
		Definition: &cbDef,
		HostIDs:    []string{"bad-vps-04"},
	})
	if err != nil {
		t.Fatalf("RunWorkflow cbDef: %v", err)
	}
	hs := runCB.HostStates["bad-vps-04"]
	if hs.Status != "circuit_broken" || hs.ZeroWrite {
		t.Fatalf("expected circuit_broken with ZeroWrite=false, got %+v", hs)
	}
	if hs.Summary != "Hard circuit-breaker tripped (prior host mutations present)" {
		t.Fatalf("unexpected circuit-breaker summary: %q", hs.Summary)
	}
	aggRan := false
	mutAfterRan := false
	for _, st := range runCB.Steps {
		if st.NodeID == "agg" {
			aggRan = true
		}
		if st.NodeID == "mut_after" {
			mutAfterRan = true
		}
	}
	if !aggRan || mutAfterRan {
		t.Fatalf("expected agg ran (%v) and mut_after skipped (%v)", aggRan, mutAfterRan)
	}
	if h.sshSrv.MutatingCount("bad-vps-04") != mutBefore+1 {
		t.Fatalf("expected exactly 1 mutating op (a1 only), got delta %d", h.sshSrv.MutatingCount("bad-vps-04")-mutBefore)
	}
}

func TestHostWorkflowRunIDAlignmentAndRetry(t *testing.T) {
	h := newWFHarness(t)
	ctx := context.Background()

	// Single-host run -> HostWorkflowRunRecord.ID == run.ID and WorkflowRunID == run.ID
	singleRun, err := h.mgr.RunWorkflow(ctx, workflow.RunRequest{
		WorkflowID: "tpl-01-new-vps-audit",
		HostIDs:    []string{"jp-tokyo-01"},
	})
	if err != nil {
		t.Fatalf("singleRun: %v", err)
	}
	jpRows, err := h.st.ListHostWorkflowRuns(ctx, "jp-tokyo-01", 10)
	if err != nil || len(jpRows) == 0 {
		t.Fatalf("ListHostWorkflowRuns jp: %+v (%v)", jpRows, err)
	}
	if jpRows[0].ID != singleRun.ID || jpRows[0].WorkflowRunID != singleRun.ID {
		t.Fatalf("expected single host run ID alignment %s, got id=%s wfRunId=%s", singleRun.ID, jpRows[0].ID, jpRows[0].WorkflowRunID)
	}
	if _, err := h.mgr.GetRunDetail(ctx, jpRows[0].ID); err != nil {
		t.Fatalf("GetRunDetail(%s): %v", jpRows[0].ID, err)
	}

	// Multi-host run + RetryRunHost -> distinct composite IDs, WorkflowRunID == multiRun.ID, GetRunDetail works on :: ID
	h.sshSrv.ForceAuthFail("bad-vps-04", true)
	h.sshSrv.DropActiveConnections("bad-vps-04")
	multiRun, err := h.mgr.RunWorkflow(ctx, workflow.RunRequest{
		WorkflowID: "tpl-04-linux-harden",
		HostIDs:    []string{"jp-tokyo-01", "bad-vps-04"},
		Mode:       "canary",
		FailPolicy: "continue_on_error",
	})
	if err != nil {
		t.Fatalf("multiRun: %v", err)
	}
	h.sshSrv.ForceAuthFail("bad-vps-04", false)
	if _, err := h.mgr.RetryRunHost(ctx, multiRun.ID, "bad-vps-04"); err != nil {
		t.Fatalf("RetryRunHost: %v", err)
	}
	badRows, err := h.st.ListHostWorkflowRuns(ctx, "bad-vps-04", 10)
	if err != nil || len(badRows) == 0 {
		t.Fatalf("ListHostWorkflowRuns bad-vps-04: %+v (%v)", badRows, err)
	}
	if badRows[0].WorkflowRunID != multiRun.ID || badRows[0].Status != "passed" {
		t.Fatalf("expected updated retry row with wfRunId=%s status=passed, got %+v", multiRun.ID, badRows[0])
	}
	if det, err := h.mgr.GetRunDetail(ctx, badRows[0].ID); err != nil || det.ID != multiRun.ID {
		t.Fatalf("GetRunDetail on composite ID %s failed: %+v (%v)", badRows[0].ID, det, err)
	}
}

func TestExecuteHostDAG_AsymmetricDiamondOrdersAllBranchesBeforeJoin(t *testing.T) {
	h := newWFHarness(t)
	ctx := context.Background()

	def := workflow.Definition{
		ID:   "wf_diamond_3hop",
		Name: "Asymmetric Diamond",
		Nodes: []workflow.Node{
			{ID: "t1", BlockType: "trigger.manual", Title: "Trigger"},
			{ID: "a1", BlockType: "action.ssh_exec", Title: "A1", Params: map[string]any{"command": "echo A1"}},
			{ID: "mid1", BlockType: "action.ssh_exec", Title: "Mid1", Params: map[string]any{"command": "echo MID1"}},
			{ID: "mid2", BlockType: "action.ssh_exec", Title: "Mid2", Params: map[string]any{"command": "echo MID2"}},
			{ID: "b1", BlockType: "action.ssh_exec", Title: "B1", Params: map[string]any{"command": "echo B1"}},
			{ID: "join1", BlockType: "action.ssh_exec", Title: "Join", Params: map[string]any{"command": "echo {{ mid2.stdout }}:{{ b1.stdout }}"}},
		},
		Edges: []workflow.Edge{
			{ID: "e1", FromNodeID: "t1", FromPort: "pass", ToNodeID: "a1"},
			{ID: "e2", FromNodeID: "a1", FromPort: "pass", ToNodeID: "mid1"},
			{ID: "e3", FromNodeID: "mid1", FromPort: "pass", ToNodeID: "mid2"},
			{ID: "e4", FromNodeID: "mid2", FromPort: "pass", ToNodeID: "join1"},
			{ID: "e5", FromNodeID: "t1", FromPort: "pass", ToNodeID: "b1"},
			{ID: "e6", FromNodeID: "b1", FromPort: "pass", ToNodeID: "join1"},
		},
	}

	run, err := h.mgr.RunWorkflow(ctx, workflow.RunRequest{
		Definition: &def,
		HostIDs:    []string{"jp-tokyo-01"},
	})
	if err != nil {
		t.Fatalf("RunWorkflow diamond: %v", err)
	}
	if run.Status != "passed" {
		t.Fatalf("expected diamond run passed, got %+v", run)
	}

	pos := map[string]int{}
	for idx, st := range run.Steps {
		pos[st.NodeID] = idx
	}
	for _, pred := range []string{"t1", "a1", "mid1", "mid2", "b1"} {
		if _, ok := pos[pred]; !ok {
			t.Fatalf("expected predecessor %s to execute, steps=%+v", pred, run.Steps)
		}
		if pos[pred] >= pos["join1"] {
			t.Fatalf("expected %s (idx %d) before join1 (idx %d)", pred, pos[pred], pos["join1"])
		}
	}
}

func TestValidateTemplateReferences_RejectsReversedBraces(t *testing.T) {
	upstream := map[string]bool{"host": true}
	for _, bad := range []string{
		"echo {{ host.name }} }} {{",
		"}} {{ host.name",
		"prefix {{ host.name ",
		"prefix }} suffix",
		"{{ {{ host.name }} }}",
	} {
		if err := workflow.ValidateTemplateReferences(bad, upstream); !errors.Is(err, workflow.ErrExpressionInvalid) {
			t.Fatalf("ValidateTemplateReferences(%q) expected ErrExpressionInvalid, got %v", bad, err)
		}
		if _, err := workflow.InterpolateString(bad, map[string]any{"host": map[string]any{"name": "jp"}}); !errors.Is(err, workflow.ErrExpressionInvalid) {
			t.Fatalf("InterpolateString(%q) expected ErrExpressionInvalid, got %v", bad, err)
		}
	}
}

func TestRetryRunHost_PersistsPausedHITLAndLockSafety(t *testing.T) {
	h := newWFHarness(t)
	ctx := context.Background()

	def := workflow.Definition{
		ID:                "wf_retry_hitl",
		Name:              "Retry HITL",
		DefaultMode:       "parallel",
		DefaultFailPolicy: "continue_on_error",
		Nodes: []workflow.Node{
			{ID: "t1", BlockType: "trigger.manual", Title: "Trigger"},
			{ID: "cmd1", BlockType: "action.ssh_exec", Title: "Run", Params: map[string]any{"command": "systemctl reload sing-box"}},
			{ID: "rescue", BlockType: "agent.rescue_hitl", Title: "Rescue", Params: map[string]any{"proposedCommand": "echo fixed"}},
		},
		Edges: []workflow.Edge{
			{ID: "e1", FromNodeID: "t1", FromPort: "pass", ToNodeID: "cmd1"},
			{ID: "e2", FromNodeID: "cmd1", FromPort: "error", ToNodeID: "rescue"},
		},
	}

	// Run 1: cmd1 errors -> enters waiting_hitl -> reject HITL so host enters aborted state
	h.sshSrv.SetServiceActionFault("bad-vps-04", true, false)
	defer h.sshSrv.SetServiceActionFault("bad-vps-04", false, false)
	run1, err := h.mgr.RunWorkflow(ctx, workflow.RunRequest{
		Definition: &def,
		HostIDs:    []string{"bad-vps-04"},
	})
	if err != nil || run1.Status != "waiting_hitl" {
		t.Fatalf("expected initial waiting_hitl run, got %+v (%v)", run1, err)
	}
	abortedRun, err := h.mgr.ResumeFromHITLByApproval(ctx, run1.ID, "rescue", run1.PendingHITLID, false, "", "retry later")
	if err != nil || abortedRun.HostStates["bad-vps-04"].Status != "aborted" {
		t.Fatalf("expected aborted status after rejection, got %+v (%v)", abortedRun, err)
	}

	// Now RetryRunHost -> cmd1 errors again -> enters agent.rescue_hitl (waiting_hitl) and persists paused state
	retried, err := h.mgr.RetryRunHost(ctx, abortedRun.ID, "bad-vps-04")
	if err != nil {
		t.Fatalf("RetryRunHost: %v", err)
	}
	if retried.Status != "waiting_hitl" || retried.PendingNodeID != "rescue" || retried.PendingHITLID == "" {
		t.Fatalf("expected waiting_hitl persisted at rescue, got %+v", retried)
	}

	// Resuming the HITL approval now succeeds cleanly using the persisted pausedHostCtx
	h.sshSrv.SetServiceActionFault("bad-vps-04", false, false)
	resumed, err := h.mgr.ResumeFromHITLByApproval(ctx, abortedRun.ID, "rescue", retried.PendingHITLID, true, "echo fixed", "approved")
	if err != nil {
		t.Fatalf("ResumeFromHITLByApproval: %v", err)
	}
	if resumed.Status != "passed" {
		t.Fatalf("expected passed after resuming retried HITL host, got %+v", resumed)
	}
}

func TestCronMatchesAndNextAfter(t *testing.T) {
	cs, err := workflow.ParseCron("15 2 * * 1-5")
	if err != nil {
		t.Fatalf("ParseCron: %v", err)
	}
	// 2026-11-30 is Monday (Weekday=1)
	mon := parseUTC(t, "2026-11-30T02:15:00Z")
	if !cs.Matches(mon) {
		t.Fatalf("expected %v to match 15 2 * * 1-5", mon)
	}
	// 2026-11-29 is Sunday (Weekday=0) -> should NOT match 1-5
	sun := parseUTC(t, "2026-11-29T02:15:00Z")
	if cs.Matches(sun) {
		t.Fatalf("did not expect Sunday %v to match 1-5", sun)
	}
	next, err := cs.NextAfter(parseUTC(t, "2026-11-28T10:00:00Z"))
	if err != nil || !next.Equal(mon) {
		t.Fatalf("NextAfter got (%v, %v), want %v", next, err, mon)
	}

	// Macro & step syntax + impossible date (Feb 31)
	hourly, err := workflow.ParseCron("@hourly")
	if err != nil || !hourly.Matches(parseUTC(t, "2026-11-28T13:00:00Z")) {
		t.Fatalf("expected @hourly match")
	}
	feb31, err := workflow.ParseCron("0 0 31 2 *")
	if err != nil {
		t.Fatalf("ParseCron feb31: %v", err)
	}
	if _, err := feb31.NextAfter(parseUTC(t, "2026-11-28T00:00:00Z")); err == nil {
		t.Fatalf("expected Feb 31 NextAfter to fail within 1 year")
	}
	if (*workflow.CronSchedule)(nil).Matches(mon) {
		t.Fatalf("nil CronSchedule should return false")
	}
	if _, err := (*workflow.CronSchedule)(nil).NextAfter(mon); !errors.Is(err, workflow.ErrInvalidCron) {
		t.Fatalf("nil CronSchedule NextAfter should return ErrInvalidCron")
	}
}

func parseUTC(t *testing.T, s string) time.Time {
	t.Helper()
	tm, err := time.Parse(time.RFC3339, s)
	if err != nil {
		t.Fatalf("time.Parse(%q): %v", s, err)
	}
	return tm.UTC()
}

func TestExecuteHostDAG_PauseResumePreservesParallelBranches(t *testing.T) {
	h := newWFHarness(t)
	ctx := context.Background()

	// 1. waiting_gate diamond: t1 -> g_pause (manual_gate) -> join1, t1 -> b_branch (if_switch) -> join1 -> agg1
	gateDef := workflow.Definition{
		ID:   "wf_diamond_pause_gate",
		Name: "Diamond Pause Gate",
		Nodes: []workflow.Node{
			{ID: "t1", BlockType: "trigger.manual", Title: "Trigger"},
			{ID: "g_pause", BlockType: "gate.manual_gate", Title: "Manual Gate", Params: map[string]any{"prompt": "Approve branch"}},
			{ID: "b_branch", BlockType: "gate.if_switch", Title: "Parallel Branch", Params: map[string]any{"expression": "{{ host.id != '' }}"}},
			{ID: "join1", BlockType: "gate.if_switch", Title: "Join Check", Params: map[string]any{"expression": "{{ b_branch.matched == true }}"}},
			{ID: "agg1", BlockType: "target.result_aggregator", Title: "Aggregate"},
		},
		Edges: []workflow.Edge{
			{ID: "e1", FromNodeID: "t1", FromPort: "pass", ToNodeID: "g_pause"},
			{ID: "e2", FromNodeID: "t1", FromPort: "pass", ToNodeID: "b_branch"},
			{ID: "e3", FromNodeID: "g_pause", FromPort: "pass", ToNodeID: "join1"},
			{ID: "e4", FromNodeID: "b_branch", FromPort: "pass", ToNodeID: "join1"},
			{ID: "e5", FromNodeID: "join1", FromPort: "pass", ToNodeID: "agg1"},
		},
	}

	runGate, err := h.mgr.RunWorkflow(ctx, workflow.RunRequest{
		Definition: &gateDef,
		HostIDs:    []string{"jp-tokyo-01"},
	})
	if err != nil || runGate.Status != "waiting_gate" || runGate.PendingNodeID != "g_pause" {
		t.Fatalf("expected waiting_gate at g_pause, got %+v (%v)", runGate, err)
	}

	resumedGate, err := h.mgr.ResolveManualGate(ctx, runGate.ID, "g_pause", "pass")
	if err != nil {
		t.Fatalf("ResolveManualGate: %v", err)
	}
	if resumedGate.Status != "passed" || resumedGate.HostStates["jp-tokyo-01"].Status != "pass" {
		t.Fatalf("expected diamond gate run passed, got %+v", resumedGate)
	}
	gatePos := map[string]int{}
	for idx, st := range resumedGate.Steps {
		gatePos[st.NodeID] = idx
	}
	for _, pred := range []string{"t1", "g_pause", "b_branch"} {
		idx, ok := gatePos[pred]
		if !ok {
			t.Fatalf("expected predecessor %s executed, steps=%+v", pred, resumedGate.Steps)
		}
		if idx >= gatePos["join1"] {
			t.Fatalf("expected %s (idx %d) before join1 (idx %d)", pred, idx, gatePos["join1"])
		}
	}
	if _, ok := gatePos["agg1"]; !ok || gatePos["join1"] >= gatePos["agg1"] {
		t.Fatalf("expected join1 before agg1, pos=%+v", gatePos)
	}

	// 2. waiting_hitl diamond via agent.rescue_hitl + ApproveHITL
	hitlDef := workflow.Definition{
		ID:   "wf_diamond_pause_hitl",
		Name: "Diamond Pause HITL",
		Nodes: []workflow.Node{
			{ID: "t1", BlockType: "trigger.manual", Title: "Trigger"},
			{ID: "cmd_err", BlockType: "action.ssh_exec", Title: "Failing Cmd", Params: map[string]any{"command": "systemctl reload sing-box"}},
			{ID: "rescue", BlockType: "agent.rescue_hitl", Title: "Rescue HITL", Params: map[string]any{"proposedCommand": "echo fixed"}},
			{ID: "b_branch", BlockType: "gate.if_switch", Title: "Parallel Branch", Params: map[string]any{"expression": "{{ host.id != '' }}"}},
			{ID: "join1", BlockType: "gate.if_switch", Title: "Join Check", Params: map[string]any{"expression": "{{ b_branch.matched == true }}"}},
			{ID: "agg1", BlockType: "target.result_aggregator", Title: "Aggregate"},
		},
		Edges: []workflow.Edge{
			{ID: "e1", FromNodeID: "t1", FromPort: "pass", ToNodeID: "cmd_err"},
			{ID: "e2", FromNodeID: "cmd_err", FromPort: "error", ToNodeID: "rescue"},
			{ID: "e3", FromNodeID: "rescue", FromPort: "pass", ToNodeID: "join1"},
			{ID: "e4", FromNodeID: "t1", FromPort: "pass", ToNodeID: "b_branch"},
			{ID: "e5", FromNodeID: "b_branch", FromPort: "pass", ToNodeID: "join1"},
			{ID: "e6", FromNodeID: "join1", FromPort: "pass", ToNodeID: "agg1"},
		},
	}

	h.sshSrv.SetServiceActionFault("jp-tokyo-01", true, false)
	defer h.sshSrv.SetServiceActionFault("jp-tokyo-01", false, false)
	runHITL, err := h.mgr.RunWorkflow(ctx, workflow.RunRequest{
		Definition: &hitlDef,
		HostIDs:    []string{"jp-tokyo-01"},
	})
	if err != nil || runHITL.Status != "waiting_hitl" || runHITL.PendingHITLID == "" {
		t.Fatalf("expected waiting_hitl at rescue, got %+v (%v)", runHITL, err)
	}
	h.sshSrv.SetServiceActionFault("jp-tokyo-01", false, false)
	if _, err := h.agtMgr.ApproveHITL(ctx, runHITL.PendingHITLID, "echo fixed", "", ""); err != nil {
		t.Fatalf("ApproveHITL: %v", err)
	}
	resumedHITL, err := h.mgr.GetRunDetail(ctx, runHITL.ID)
	if err != nil || resumedHITL.Status != "passed" {
		t.Fatalf("expected diamond HITL run passed, got %+v (%v)", resumedHITL, err)
	}
	hitlPos := map[string]int{}
	for idx, st := range resumedHITL.Steps {
		hitlPos[st.NodeID] = idx
	}
	if _, ok := hitlPos["b_branch"]; !ok || hitlPos["b_branch"] >= hitlPos["join1"] || hitlPos["join1"] >= hitlPos["agg1"] {
		t.Fatalf("expected b_branch -> join1 -> agg1 ordering, pos=%+v steps=%+v", hitlPos, resumedHITL.Steps)
	}

	// 3. RetryRunHost on paused diamond preserves parallel branch upon subsequent resume
	runRetryBase, err := h.mgr.RunWorkflow(ctx, workflow.RunRequest{
		Definition: &gateDef,
		HostIDs:    []string{"jp-tokyo-01"},
	})
	if err != nil || runRetryBase.Status != "waiting_gate" {
		t.Fatalf("expected waiting_gate before retry, got %+v (%v)", runRetryBase, err)
	}
	aborted, err := h.mgr.ResumeFromHITL(ctx, runRetryBase.ID, "g_pause", false, "", "reject before retry")
	if err != nil || aborted.Status != "aborted" {
		t.Fatalf("expected aborted before RetryRunHost, got %+v (%v)", aborted, err)
	}
	retried, err := h.mgr.RetryRunHost(ctx, runRetryBase.ID, "jp-tokyo-01")
	if err != nil || retried.Status != "waiting_gate" {
		t.Fatalf("expected waiting_gate after RetryRunHost, got %+v (%v)", retried, err)
	}
	resumedRetry, err := h.mgr.ResolveManualGate(ctx, runRetryBase.ID, "g_pause", "pass")
	if err != nil || resumedRetry.Status != "passed" {
		t.Fatalf("expected passed after ResolveManualGate on retried diamond, got %+v (%v)", resumedRetry, err)
	}
}
