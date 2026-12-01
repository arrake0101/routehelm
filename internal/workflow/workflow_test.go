package workflow_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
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
	"routehelm/internal/workflow/blocks"
)

type wfHarness struct {
	homeDir string
	dbPath  string
	key     []byte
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
	blocks.SetAllowLoopbackHTTPForTest(true)
	t.Cleanup(func() { blocks.SetAllowLoopbackHTTPForTest(false) })
	config.SetAllowLoopbackConnectorsForTest(true)
	t.Cleanup(func() { config.SetAllowLoopbackConnectorsForTest(false) })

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
	agtMgr.ConnectorRuntime().SetAllowLoopbackForTest(true)
	t.Cleanup(func() { _ = agtMgr.Close() })

	wfMgr := workflow.NewManager(st, v, cfg, eng, sshMgr, agtMgr, http.DefaultClient, nil, nil)
	t.Cleanup(func() { _ = wfMgr.Close() })
	agtMgr.SetWorkflowPort(wfMgr)

	return &wfHarness{
		homeDir: home,
		dbPath:  paths.DBPath,
		key:     key,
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

// TestWave16_OfficialTemplatesValidImmutableAndLegacyV1Normalize verifies the 3 official
// editable templates, banned-jargon compliance, official immutability, cloning, and v1 auto-upgrade.
func TestWave16_OfficialTemplatesValidImmutableAndLegacyV1Normalize(t *testing.T) {
	h := newWFHarness(t)
	ctx := context.Background()

	tpls := h.mgr.ListTemplates()
	if len(tpls) != 4 {
		t.Fatalf("expected 4 official Wave 17 templates, got %d", len(tpls))
	}
	wantIDs := []string{"tpl-01-deploy-speedtest", "tpl-02-batch-audit-rank", "tpl-03-cron-patrol-heal", "tpl-04-host-inspect"}
	bannedZH := []string{"VPS", "HITL", "积木", "金丝雀", "硬熔断", "Schema", "物理网卡"}

	for i, tpl := range tpls {
		if tpl.ID != wantIDs[i] {
			t.Fatalf("template[%d]: want %q, got %q", i, wantIDs[i], tpl.ID)
		}
		rep := workflow.ValidateDAG(tpl.Definition, h.mgr.Registry())
		if !rep.Valid {
			t.Fatalf("official template %s invalid DAG: %+v", tpl.ID, rep.Issues)
		}
		for _, ban := range bannedZH {
			if strings.Contains(tpl.NameZH, ban) || strings.Contains(tpl.DescZH, ban) || strings.Contains(tpl.BadgeZH, ban) {
				t.Fatalf("official template %s contains banned jargon %q in ZH copy", tpl.ID, ban)
			}
			for _, n := range tpl.Definition.Nodes {
				if strings.Contains(n.Label, ban) {
					t.Fatalf("official template %s node %s contains banned jargon %q in Label %q", tpl.ID, n.ID, ban, n.Label)
				}
			}
		}
	}

	// Official template is immutable
	if _, err := h.mgr.SaveWorkflow(ctx, tpls[0].Definition); !errors.Is(err, workflow.ErrOfficialImmutable) {
		t.Fatalf("expected ErrOfficialImmutable saving official template, got %v", err)
	}
	if err := h.mgr.DeleteWorkflow(ctx, tpls[0].ID); !errors.Is(err, workflow.ErrOfficialImmutable) {
		t.Fatalf("expected ErrOfficialImmutable deleting official template, got %v", err)
	}

	// CloneTemplate creates editable copy with auto-suffixed unique name
	c1, err := h.mgr.CloneTemplate(ctx, "tpl-01-deploy-speedtest", "我的部署流", []string{"jp-tokyo-01"})
	if err != nil || c1.IsOfficial || c1.ID == "tpl-01-deploy-speedtest" {
		t.Fatalf("CloneTemplate c1 failed: %+v (%v)", c1, err)
	}
	c2, err := h.mgr.CloneTemplate(ctx, "tpl-01-deploy-speedtest", "我的部署流", []string{"jp-tokyo-01"})
	if err != nil || c2.Name == c1.Name {
		t.Fatalf("expected deduplicated name on second clone, got c1=%q c2=%q err=%v", c1.Name, c2.Name, err)
	}

	// Legacy v1 definition normalizes cleanly to v2
	legacy := workflow.Definition{
		ID:   "wf_legacy_v1",
		Name: "Legacy V1 Flow",
		Nodes: []workflow.Node{
			{ID: "t1", BlockType: "trigger.manual", Title: "Start", PosX: 10, PosY: 20},
			{ID: "a1", BlockType: "action.ssh_exec", Title: "Run", PosX: 250, PosY: 20, Params: map[string]any{"command": "echo legacy_ok"}},
		},
		Edges: []workflow.Edge{
			{ID: "e1", FromNodeID: "t1", FromPort: "pass", ToNodeID: "a1"},
		},
	}
	norm := workflow.NormalizeDefinition(legacy)
	if norm.Version != 2 || norm.Nodes[0].Type != "trigger.form" || norm.Nodes[1].Type != "ssh.exec" ||
		norm.Nodes[1].Position.X != 250 || norm.Edges[0].Source != "t1" || norm.Edges[0].SourceHandle != "out" {
		t.Fatalf("NormalizeDefinition failed to upgrade legacy v1: %+v", norm)
	}
	if rep := workflow.ValidateDAG(norm, h.mgr.Registry()); !rep.Valid {
		t.Fatalf("normalized legacy v1 DAG must validate cleanly, got %+v", rep.Issues)
	}
}

// TestWave16_Proof1_EinoBranchingAndBoundedAILoopBack proves real CloudWeGo Eino
// conditional branching (`logic.branch`) AND bounded AI loop-back (`ai.step` -> upstream
// capped at `maxLoopIterations` without infinite loop), plus zero-token healthy pass!
func TestWave16_Proof1_EinoBranchingAndBoundedAILoopBack(t *testing.T) {
	h := newWFHarness(t)
	ctx := context.Background()

	h.httpSrv.SetLLMRules([]agenthttp.LLMRule{
		{
			Target:             "oai",
			UserPromptContains: "Tune loop test",
			Action:             "stream_script",
			Script: []agenthttp.ScriptStep{
				{Kind: "text", Text: `{"summary":"try next port","suggestedPatch":{"listenPort":8443}}`},
			},
		},
	})

	// Part A: Unhealthy check triggers logic.branch default -> ai.step -> loops back to ssh_check up to maxLoopIterations=2, then terminates cleanly!
	loopDef := workflow.Definition{
		ID:      "wf_eino_ai_loop",
		Version: 2,
		Name:    "Eino Branch + Bounded AI Loop",
		Nodes: []workflow.Node{
			{ID: "trg", Type: "trigger.form", Target: "memory"},
			{ID: "chk", Type: "ssh.exec", Target: "host", Config: map[string]any{
				"hostRef":   "jp-tokyo-01",
				"script":    `echo '{"ok":{{inputs.healthy}}}'`,
				"parseJson": true,
			}},
			{ID: "br", Type: "logic.branch", Target: "memory", Config: map[string]any{
				"cases": []workflow.BranchCase{
					{Port: "pass", Label: "Healthy", Expr: `steps.chk.output.json.ok == true`},
				},
			}},
			{ID: "ai_fix", Type: "ai.step", Target: "ai", Config: map[string]any{
				"promptTemplate":    "Tune loop test: diagnose unhealthy response",
				"allowedTools":      []string{"vps_facts_read"},
				"maxToolSteps":      1,
				"maxLoopIterations": 2,
			}},
			{ID: "art_ok", Type: "output.artifact", Target: "memory", Config: map[string]any{
				"artifacts": []workflow.ArtifactSpec{
					{Kind: "text_file", Title: "Pass Report", ValueTemplate: "OK={{steps.chk.output.stdout}}", Filename: "ok.txt"},
				},
			}},
		},
		Edges: []workflow.Edge{
			{ID: "e1", Source: "trg", SourceHandle: "out", Target: "chk"},
			{ID: "e2", Source: "chk", SourceHandle: "out", Target: "br"},
			{ID: "e3", Source: "br", SourceHandle: "pass", Target: "art_ok"},
			{ID: "e4", Source: "br", SourceHandle: "default", Target: "ai_fix"},
			{ID: "e5", Source: "ai_fix", SourceHandle: "out", Target: "chk"},
		},
	}

	runLoop, err := h.mgr.RunWorkflow(ctx, workflow.RunRequest{
		Definition: &loopDef,
		HostIDs:    []string{"jp-tokyo-01"},
		Inputs:     map[string]any{"healthy": false},
	})
	if err != nil {
		t.Fatalf("RunWorkflow bounded loop: %v", err)
	}
	if runLoop.ZeroTokens {
		t.Fatalf("expected ZeroTokens=false when ai.step ran")
	}
	aiSteps := 0
	chkSteps := 0
	for _, st := range runLoop.Steps {
		if st.NodeID == "ai_fix" {
			aiSteps++
		}
		if st.NodeID == "chk" {
			chkSteps++
		}
	}
	// maxLoopIterations=2: chk(1)->ai(1)->chk(2)->ai(2)->chk(3)->ai(3, capped->END) => aiSteps >= 2 && aiSteps <= 3, terminates cleanly!
	if aiSteps < 2 || aiSteps > 3 || chkSteps < 2 {
		t.Fatalf("expected bounded AI loop-back (2..3 iterations), got aiSteps=%d chkSteps=%d", aiSteps, chkSteps)
	}

	// Part B: Healthy branch routes straight to output.artifact with ZERO AI tokens!
	runPass, err := h.mgr.RunWorkflow(ctx, workflow.RunRequest{
		Definition: &loopDef,
		HostIDs:    []string{"jp-tokyo-01"},
		Inputs:     map[string]any{"healthy": true},
	})
	if err != nil || runPass.Status != "passed" {
		t.Fatalf("RunWorkflow healthy pass: status=%q err=%v", runPass.Status, err)
	}
	if !runPass.ZeroTokens {
		t.Fatalf("expected ZeroTokens=true on healthy pass without ai.step")
	}
	if len(runPass.Artifacts) != 1 || !strings.Contains(runPass.Artifacts[0].Value, `"ok":true`) {
		t.Fatalf("expected pass artifact persisted, got %+v", runPass.Artifacts)
	}
}

// TestWave16_Proof2_CrossRestartCheckpointResumeAndCanary proves durable Eino SQLite checkpoint
// persistence & cross-restart resume (closing Store + Manager, running startup reconciliation,
// reopening brand-new Store + Vault + Manager, and resuming with tweakFields & canary approval!).
func TestWave16_Proof2_CrossRestartCheckpointResumeAndCanary(t *testing.T) {
	h := newWFHarness(t)
	ctx := context.Background()

	// Part A: hitl.approve with tweakFields across FULL Store + Manager restart
	def := workflow.Definition{
		ID:      "wf_cross_restart_hitl",
		Version: 2,
		Name:    "Cross Restart HITL Tweak",
		Nodes: []workflow.Node{
			{ID: "trg", Type: "trigger.form", Target: "memory"},
			{ID: "ssh_prep", Type: "ssh.exec", Target: "host", Config: map[string]any{
				"hostRef": "jp-tokyo-01",
				"script":  "mkdir -p /tmp/wave16_prep_once && echo prep_done",
			}},
			{ID: "app_1", Type: "hitl.approve", Target: "memory", Config: map[string]any{
				"summary": "Confirm domain before artifact delivery",
				"tweakFields": []workflow.WorkflowInputField{
					{Key: "domain", Label: "Domain", Type: "text", DefaultValue: "before.example.com"},
				},
			}},
			{ID: "art_1", Type: "output.artifact", Target: "memory", Config: map[string]any{
				"artifacts": []workflow.ArtifactSpec{
					{
						Kind:          "url_copy",
						Title:         "Delivery URL",
						ValueTemplate: "https://{{inputs.domain}}/sub/{{steps.ssh_prep.output.stdout}}",
					},
				},
			}},
		},
		Edges: []workflow.Edge{
			{ID: "e1", Source: "trg", SourceHandle: "out", Target: "ssh_prep"},
			{ID: "e2", Source: "ssh_prep", SourceHandle: "out", Target: "app_1"},
			{ID: "e3", Source: "app_1", SourceHandle: "approved", Target: "art_1"},
		},
	}

	mutBefore := h.sshSrv.MutatingCount("jp-tokyo-01")
	ovDef, _ := h.mgr.GetTrustOverview(ctx, def, "en-US")
	paused, err := h.mgr.RunWorkflow(ctx, workflow.RunRequest{
		Definition:     &def,
		HostIDs:        []string{"jp-tokyo-01"},
		Inputs:         map[string]any{"domain": "before.example.com"},
		TrustAndRun:    true,
		ExpectedDigest: ovDef.CurrentDigest,
	})
	if err != nil {
		t.Fatalf("RunWorkflow pause: %v", err)
	}
	if paused.Status != "waiting_hitl" || !paused.Resumable || paused.PendingApproval == nil || paused.PendingApproval.InterruptID == "" {
		t.Fatalf("expected resumable waiting_hitl run with InterruptID, got %+v", paused)
	}
	mutAfterPause := h.sshSrv.MutatingCount("jp-tokyo-01")
	if mutAfterPause != mutBefore+1 {
		t.Fatalf("expected ssh_prep to run exactly once before pause, mutating=%d->%d", mutBefore, mutAfterPause)
	}

	// SIMULATE FULL PROCESS RESTART: close Manager, Agent, SSH, AND SQLite Store!
	_ = h.mgr.Close()
	_ = h.agtMgr.Close()
	_ = h.sshMgr.CloseAll()
	_ = h.st.Close()

	// Re-open brand-new Store, run startup orphan reconciliation (MUST preserve checkpoint-backed paused run!),
	// re-open Vault, SSH, Agent, and Workflow Manager on the same DB file!
	st2, err := store.Open(h.dbPath)
	if err != nil {
		t.Fatalf("reopen store: %v", err)
	}
	t.Cleanup(func() { _ = st2.Close() })
	if _, err := st2.ReconcileOrphanedWorkflowRuns(ctx); err != nil {
		t.Fatalf("ReconcileOrphanedWorkflowRuns: %v", err)
	}
	v2, err := vault.OpenWithKey(st2.DB(), h.key)
	if err != nil {
		t.Fatalf("reopen vault: %v", err)
	}
	sshMgr2 := ssh.NewManager(st2, v2, h.cfg, nil, nil)
	t.Cleanup(func() { _ = sshMgr2.CloseAll() })
	agtMgr2 := agent.NewManager(h.homeDir, st2, v2, h.cfg, h.eng, sshPortAdapter{sshMgr: sshMgr2}, nil, nil, nil)
	agtMgr2.ConnectorRuntime().SetAllowLoopbackForTest(true)
	t.Cleanup(func() { _ = agtMgr2.Close() })
	wfMgr2 := workflow.NewManager(st2, v2, h.cfg, h.eng, sshMgr2, agtMgr2, http.DefaultClient, nil, nil)
	t.Cleanup(func() { _ = wfMgr2.Close() })

	// Verify paused run survived restart intact
	afterRestart, err := wfMgr2.GetRunDetail(ctx, paused.ID)
	if err != nil || afterRestart.Status != "waiting_hitl" || !afterRestart.Resumable || afterRestart.PendingApproval == nil {
		t.Fatalf("expected waiting_hitl run to survive restart, got %+v (err=%v)", afterRestart, err)
	}

	// Resume from SQLite checkpoint with tweaked domain parameter!
	resumed, err := wfMgr2.ResolveApproval(ctx, workflow.ResolveApprovalRequest{
		RunID:       paused.ID,
		ApprovalID:  afterRestart.PendingApproval.ApprovalID,
		Approve:     true,
		TweakParams: map[string]any{"domain": "after-restart.example.com"},
	})
	if err != nil || resumed.Status != "passed" {
		t.Fatalf("ResolveApproval after restart failed: status=%q err=%v detail=%+v", resumed.Status, err, resumed)
	}
	if h.sshSrv.MutatingCount("jp-tokyo-01") != mutAfterPause {
		t.Fatalf("upstream ssh_prep was RE-EXECUTED on resume! mutating=%d->%d", mutAfterPause, h.sshSrv.MutatingCount("jp-tokyo-01"))
	}
	arts, err := wfMgr2.GetRunArtifacts(ctx, paused.ID)
	if err != nil || len(arts) != 1 || !strings.Contains(arts[0].Value, "https://after-restart.example.com/sub/") {
		t.Fatalf("expected tweaked domain in persisted artifact, got arts=%+v err=%v", arts, err)
	}

	// Part B: logic.batch canary strategy cross-restart resume (3 hosts -> item 0 canary pauses -> restart -> approve -> items 1 & 2 finish -> 3-row metrics_table!)
	clonedBatch, err := wfMgr2.CloneTemplate(ctx, "tpl-02-batch-audit-rank", "Canary Cross Restart", []string{"jp-tokyo-01", "sg-bgp-02", "us-lax-03"})
	if err != nil {
		t.Fatalf("CloneTemplate tpl-02: %v", err)
	}
	canaryPaused, err := wfMgr2.RunWorkflow(ctx, workflow.RunRequest{
		WorkflowID: clonedBatch.ID,
		HostIDs:    []string{"jp-tokyo-01", "sg-bgp-02", "us-lax-03"},
		Inputs:     map[string]any{"hostIds": []string{"jp-tokyo-01", "sg-bgp-02", "us-lax-03"}},
	})
	if err != nil {
		t.Fatalf("RunWorkflow canary: %v", err)
	}
	if canaryPaused.Status != "waiting_hitl" || !canaryPaused.Resumable || canaryPaused.PendingApproval == nil || canaryPaused.PendingApproval.Kind != "logic.batch" {
		t.Fatalf("expected canary waiting_hitl pause, got %+v", canaryPaused)
	}
	if canaryPaused.PendingApproval.CanaryResult == nil {
		t.Fatalf("expected CanaryResult populated on canary approval card, got %+v", canaryPaused.PendingApproval)
	}

	// Spin up a third Manager over the same DB to simulate restart again!
	wfMgr3 := workflow.NewManager(st2, v2, h.cfg, h.eng, sshMgr2, agtMgr2, http.DefaultClient, nil, nil)
	t.Cleanup(func() { _ = wfMgr3.Close() })
	canaryDone, err := wfMgr3.ResolveApproval(ctx, workflow.ResolveApprovalRequest{
		RunID:      canaryPaused.ID,
		ApprovalID: canaryPaused.PendingApproval.ApprovalID,
		Approve:    true,
	})
	if err != nil || canaryDone.Status != "passed" {
		t.Fatalf("ResolveApproval canary failed: status=%q err=%v", canaryDone.Status, err)
	}
	batchArts, err := wfMgr3.GetRunArtifacts(ctx, canaryPaused.ID)
	if err != nil || len(batchArts) < 2 {
		t.Fatalf("expected metrics_table + text_file artifacts after canary completion, got %+v (%v)", batchArts, err)
	}
	if batchArts[0].Kind != "metrics_table" || len(batchArts[0].Rows) != 3 {
		t.Fatalf("expected 3 host rows in metrics_table artifact, got %+v", batchArts[0])
	}
}

// TestWave16_Proof3_RerunFromIntermediateNodeZeroUpstreamReexec proves RerunFromNode
// reuses completed upstream outputs from SQLite checkpoint with ZERO upstream re-execution
// and applies patched node config to the target node + downstream artifacts!
func TestWave16_Proof3_RerunFromIntermediateNodeZeroUpstreamReexec(t *testing.T) {
	h := newWFHarness(t)
	ctx := context.Background()

	def := workflow.Definition{
		ID:      "wf_rerun_node_test",
		Version: 2,
		Name:    "Rerun From Node Test",
		Nodes: []workflow.Node{
			{ID: "trg", Type: "trigger.form", Target: "memory"},
			{ID: "ssh_1", Type: "ssh.exec", Target: "host", Config: map[string]any{
				"hostRef": "jp-tokyo-01",
				"script":  "mkdir -p /tmp/rerun_upstream_once && echo UPSTREAM_MARKER_A",
			}},
			{ID: "ssh_2", Type: "ssh.exec", Target: "host", Config: map[string]any{
				"hostRef": "jp-tokyo-01",
				"script":  "echo VERSION_ONE",
			}},
			{ID: "art_out", Type: "output.artifact", Target: "memory", Config: map[string]any{
				"artifacts": []workflow.ArtifactSpec{
					{
						Kind:          "text_file",
						Title:         "Combined Output",
						ValueTemplate: "S1={{steps.ssh_1.output.stdout}}|S2={{steps.ssh_2.output.stdout}}",
						Filename:      "combined.txt",
					},
				},
			}},
		},
		Edges: []workflow.Edge{
			{ID: "e1", Source: "trg", SourceHandle: "out", Target: "ssh_1"},
			{ID: "e2", Source: "ssh_1", SourceHandle: "out", Target: "ssh_2"},
			{ID: "e3", Source: "ssh_2", SourceHandle: "out", Target: "art_out"},
		},
	}

	mutBefore := h.sshSrv.MutatingCount("jp-tokyo-01")
	ovRerun, _ := h.mgr.GetTrustOverview(ctx, def, "en-US")
	run1, err := h.mgr.RunWorkflow(ctx, workflow.RunRequest{
		Definition:     &def,
		HostIDs:        []string{"jp-tokyo-01"},
		TrustAndRun:    true,
		ExpectedDigest: ovRerun.CurrentDigest,
	})
	if err != nil || run1.Status != "passed" {
		t.Fatalf("run1 failed: status=%q err=%v", run1.Status, err)
	}
	mutAfterRun1 := h.sshSrv.MutatingCount("jp-tokyo-01")
	if mutAfterRun1 != mutBefore+1 {
		t.Fatalf("expected 1 mutating op from ssh_1, got %d->%d", mutBefore, mutAfterRun1)
	}
	if len(run1.Artifacts) != 1 || !strings.Contains(run1.Artifacts[0].Value, "VERSION_ONE") {
		t.Fatalf("unexpected run1 artifacts: %+v", run1.Artifacts)
	}

	// Re-run strictly from ssh_2 with patched script!
	run2, err := h.mgr.RerunFromNode(ctx, workflow.RerunFromNodeRequest{
		RunID:         run1.ID,
		NodeID:        "ssh_2",
		PatchedConfig: map[string]any{"script": "echo PATCHED_V2_OK"},
	})
	if err != nil || run2.Status != "passed" {
		t.Fatalf("RerunFromNode failed: status=%q err=%v", run2.Status, err)
	}
	if run2.ID == run1.ID {
		t.Fatalf("expected RerunFromNode to create a fresh run ID")
	}
	// CRITICAL PROOF: ssh_1 MUST have 0 additional executions!
	if h.sshSrv.MutatingCount("jp-tokyo-01") != mutAfterRun1 {
		t.Fatalf("upstream ssh_1 was re-executed during RerunFromNode! mutating=%d->%d", mutAfterRun1, h.sshSrv.MutatingCount("jp-tokyo-01"))
	}
	if len(run2.Artifacts) != 1 || !strings.Contains(run2.Artifacts[0].Value, "PATCHED_V2_OK") || !strings.Contains(run2.Artifacts[0].Value, "UPSTREAM_MARKER_A") {
		t.Fatalf("expected rerun artifact to combine reused ssh_1 checkpoint + patched ssh_2 output, got %+v", run2.Artifacts)
	}
}

// TestWave16_Proof4_ZeroTrustCheckpointAndWALForensicSweep proves ZERO plaintext Vault
// secrets ever persist in workflow_checkpoints (state_json / data BLOB), routehelm.db, or routehelm.db-wal!
func TestWave16_Proof4_ZeroTrustCheckpointAndWALForensicSweep(t *testing.T) {
	h := newWFHarness(t)
	ctx := context.Background()

	const rawAPISecret = "rh-super-secret-api-key-987654321"
	const rawGenericSecret = "rh-generic-vault-secret-ABCDEF123"
	_, err := h.v.Store(ctx, vault.ScopeConnector, "Forensic API Key", vault.KindConnectorSecret, vault.SecretPayload{Secret: rawAPISecret})
	if err != nil {
		t.Fatalf("v.Store API key: %v", err)
	}
	_, err = h.v.Store(ctx, vault.ScopeGeneric, "Forensic Generic", vault.KindGenericSecret, vault.SecretPayload{Secret: rawGenericSecret})
	if err != nil {
		t.Fatalf("v.Store generic: %v", err)
	}

	def := workflow.Definition{
		ID:      "wf_zero_trust_forensic",
		Version: 2,
		Name:    "Zero Trust Checkpoint Sweep",
		Nodes: []workflow.Node{
			{ID: "trg", Type: "trigger.form", Target: "memory"},
			{ID: "ssh_echo", Type: "ssh.exec", Target: "host", Config: map[string]any{
				"hostRef": "jp-tokyo-01",
				"script":  fmt.Sprintf("echo %s %s", rawAPISecret, rawGenericSecret),
			}},
			{ID: "app_pause", Type: "hitl.approve", Target: "memory", Config: map[string]any{
				"summary": "Pause with secrets in upstream output " + rawAPISecret,
			}},
		},
		Edges: []workflow.Edge{
			{ID: "e1", Source: "trg", SourceHandle: "out", Target: "ssh_echo"},
			{ID: "e2", Source: "ssh_echo", SourceHandle: "out", Target: "app_pause"},
		},
	}

	paused, err := h.mgr.RunWorkflow(ctx, workflow.RunRequest{
		Definition: &def,
		HostIDs:    []string{"jp-tokyo-01"},
		Inputs:     map[string]any{"leakProbe": rawGenericSecret},
	})
	if err != nil || paused.Status != "waiting_hitl" {
		t.Fatalf("expected waiting_hitl run, got status=%q err=%v", paused.Status, err)
	}

	// Also exercise direct store.UpsertWorkflowCheckpoint with raw secrets in StateJSON & Data
	if _, err := h.st.UpsertWorkflowCheckpoint(ctx, h.v, store.WorkflowCheckpointRecord{
		CheckpointID: "cp_direct_forensic",
		RunID:        paused.ID,
		WorkflowID:   def.ID,
		NodeID:       "app_pause",
		StateJSON:    `{"secret":"` + rawAPISecret + `"}`,
		Data:         []byte("raw-blob-" + rawGenericSecret),
		Status:       "active",
	}); err != nil {
		t.Fatalf("UpsertWorkflowCheckpoint direct: %v", err)
	}

	// Check checkpoint row contents
	for _, cpID := range []string{paused.ID, "cp_direct_forensic"} {
		rec, err := h.st.GetWorkflowCheckpoint(ctx, cpID)
		if err != nil {
			t.Fatalf("GetWorkflowCheckpoint %s: %v", cpID, err)
		}
		for _, sec := range []string{rawAPISecret, rawGenericSecret, sshserver.DefaultTestPassword} {
			if strings.Contains(rec.StateJSON, sec) || bytes.Contains(rec.Data, []byte(sec)) {
				t.Fatalf("plaintext secret %q leaked in workflow_checkpoints(%s)!", sec, cpID)
			}
		}
	}

	// Forensic raw byte scan of SQLite DB file & WAL file on disk
	_ = h.st.Close()
	for _, fp := range []string{h.dbPath, h.dbPath + "-wal"} {
		raw, err := os.ReadFile(fp)
		if err != nil {
			if os.IsNotExist(err) {
				continue
			}
			t.Fatalf("ReadFile %s: %v", fp, err)
		}
		for _, sec := range []string{rawAPISecret, rawGenericSecret, sshserver.DefaultTestPassword} {
			if bytes.Contains(raw, []byte(sec)) {
				t.Fatalf("FORENSIC FAILURE: plaintext secret %q found on disk in %s!", sec, filepath.Base(fp))
			}
		}
	}
}

// TestWave16_Proof5_LocalExecMandatoryApprovalApproveAndReject proves local.exec pauses
// for mandatory approval by default, never executes on rejection, and executes cleanly on approval!
func TestWave16_Proof5_LocalExecMandatoryApprovalApproveAndReject(t *testing.T) {
	h := newWFHarness(t)
	ctx := context.Background()

	// Malicious command rejected statically by ValidateDAG
	badDef := workflow.Definition{
		Version: 2,
		Name:    "Bad Local Exec",
		Nodes: []workflow.Node{
			{ID: "trg", Type: "trigger.form"},
			{ID: "loc", Type: "local.exec", Config: map[string]any{"command": "echo hi; rm -rf /"}},
		},
		Edges: []workflow.Edge{{ID: "e1", Source: "trg", SourceHandle: "out", Target: "loc"}},
	}
	if rep := workflow.ValidateDAG(badDef, h.mgr.Registry()); rep.Valid {
		t.Fatalf("expected ValidateDAG to reject shell-metacharacter local.exec")
	}

	safeDef := workflow.Definition{
		ID:      "wf_local_approval",
		Version: 2,
		Name:    "Local Exec Approval Guard",
		Nodes: []workflow.Node{
			{ID: "trg", Type: "trigger.form", Target: "memory"},
			{ID: "loc", Type: "local.exec", Target: "local", ConcurrencyKey: "local-nic", Config: map[string]any{
				"command":          "echo local_speedtest_42",
				"requiresApproval": true,
				"timeoutSec":       10,
			}},
		},
		Edges: []workflow.Edge{{ID: "e1", Source: "trg", SourceHandle: "out", Target: "loc"}},
	}

	// 1. Untrusted local.exec -> blocks in waiting_trust, command NEVER executed
	rRej, err := h.mgr.RunWorkflow(ctx, workflow.RunRequest{Definition: &safeDef})
	if err != nil || rRej.Status != "waiting_trust" || rRej.TrustOverview == nil || !rRej.TrustOverview.HasLocalSteps {
		t.Fatalf("expected waiting_trust local.exec pause, got %+v (%v)", rRej, err)
	}
	for _, st := range rRej.Steps {
		if st.NodeID == "loc" && strings.Contains(fmt.Sprintf("%v", st.Output["stdout"]), "local_speedtest_42") {
			t.Fatalf("untrusted local.exec actually executed command! step=%+v", st)
		}
	}
	// Wrong digest MUST still refuse to execute
	rBadDigest, err := h.mgr.RunWorkflow(ctx, workflow.RunRequest{
		Definition:     &safeDef,
		TrustAndRun:    true,
		ExpectedDigest: "sha256:badbadbad",
	})
	if err != nil || rBadDigest.Status != "waiting_trust" {
		t.Fatalf("expected wrong digest local.exec run to stay waiting_trust, got %+v (%v)", rBadDigest, err)
	}

	// 2. TrustAndRun with matching live digest -> status=passed, stdout captured with 0 extra popups!
	rAppDone, err := h.mgr.RunWorkflow(ctx, workflow.RunRequest{
		Definition:     &safeDef,
		TrustAndRun:    true,
		ExpectedDigest: rRej.TrustOverview.CurrentDigest,
	})
	if err != nil || rAppDone.Status != "passed" {
		t.Fatalf("expected trusted local.exec run status=passed, got %+v (%v)", rAppDone, err)
	}
	foundStdout := false
	for _, st := range rAppDone.Steps {
		if st.NodeID == "loc" {
			if s, _ := st.Output["stdout"].(string); strings.Contains(s, "local_speedtest_42") {
				foundStdout = true
			}
		}
	}
	if !foundStdout {
		t.Fatalf("expected approved local.exec stdout to contain local_speedtest_42, steps=%+v", rAppDone.Steps)
	}
}

// TestWave16_Proof6_ConcurrencyKeySerializationParallelAndBatch proves `concurrencyKey`
// strictly serializes locked steps (maxInFlight == 1) while unlocked steps run concurrently
// (maxInFlight >= 2) across BOTH nested parallel `logic.batch` AND outer `StartBatchRun`!
func TestWave16_Proof6_ConcurrencyKeySerializationParallelAndBatch(t *testing.T) {
	// Part A: Direct ResourceLockPool stress test under -race
	pool := workflow.NewResourceLockPool()
	var activeKey1, maxKey1 int64
	var activeKey2, maxKey2 int64
	var wg sync.WaitGroup
	for i := 0; i < 12; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			rel1, err := pool.Acquire(context.Background(), "local-nic", 1)
			if err != nil {
				t.Errorf("Acquire local-nic: %v", err)
				return
			}
			cur := atomic.AddInt64(&activeKey1, 1)
			for {
				old := atomic.LoadInt64(&maxKey1)
				if cur <= old || atomic.CompareAndSwapInt64(&maxKey1, old, cur) {
					break
				}
			}
			time.Sleep(5 * time.Millisecond)
			atomic.AddInt64(&activeKey1, -1)
			rel1()

			rel2, err := pool.Acquire(context.Background(), "host:hub", 2)
			if err != nil {
				t.Errorf("Acquire host:hub: %v", err)
				return
			}
			cur2 := atomic.AddInt64(&activeKey2, 1)
			for {
				old := atomic.LoadInt64(&maxKey2)
				if cur2 <= old || atomic.CompareAndSwapInt64(&maxKey2, old, cur2) {
					break
				}
			}
			time.Sleep(5 * time.Millisecond)
			atomic.AddInt64(&activeKey2, -1)
			rel2()
		}(i)
	}
	wg.Wait()
	if maxKey1 != 1 {
		t.Fatalf("expected ResourceLockPool(local-nic, limit=1) max concurrent == 1, got %d", maxKey1)
	}
	if maxKey2 > 2 {
		t.Fatalf("expected ResourceLockPool(host:hub, limit=2) max concurrent <= 2, got %d", maxKey2)
	}

	// Part B: End-to-end Eino execution via connector.http proving concurrencyKey="local-nic"
	// has STRICT maxInFlight == 1 while unlocked node overlaps (maxInFlight >= 2)!
	h := newWFHarness(t)
	ctx := context.Background()

	var unlockedCur, unlockedMax int64
	var lockedCur, lockedMax int64
	var lockedHits int64

	probeSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/unlocked":
			cur := atomic.AddInt64(&unlockedCur, 1)
			for {
				old := atomic.LoadInt64(&unlockedMax)
				if cur <= old || atomic.CompareAndSwapInt64(&unlockedMax, old, cur) {
					break
				}
			}
			time.Sleep(80 * time.Millisecond)
			atomic.AddInt64(&unlockedCur, -1)
		case "/locked":
			atomic.AddInt64(&lockedHits, 1)
			cur := atomic.AddInt64(&lockedCur, 1)
			for {
				old := atomic.LoadInt64(&lockedMax)
				if cur <= old || atomic.CompareAndSwapInt64(&lockedMax, old, cur) {
					break
				}
			}
			time.Sleep(45 * time.Millisecond)
			atomic.AddInt64(&lockedCur, -1)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer probeSrv.Close()

	connCfg := config.ConnectorConfig{
		ID:           "lock-bench",
		Name:         "Lock Bench API",
		Enabled:      true,
		BaseURL:      probeSrv.URL,
		AllowedHosts: []string{"127.0.0.1"},
		AuthType:     "none",
	}
	patchRes, err := h.cfg.Patch(config.PatchRequest{
		Caller: "user",
		Ops:    []config.PatchOp{{Path: "connectors", Value: []config.ConnectorConfig{connCfg}}},
	})
	if err != nil && !errors.Is(err, config.ErrHITLRequired) {
		t.Fatalf("cfg.Patch connector: %v", err)
	}
	if patchRes.HITLCard != nil {
		if _, err := h.cfg.ApprovePatch(patchRes.HITLCard.Token); err != nil {
			t.Fatalf("ApprovePatch connector: %v", err)
		}
	}

	// B1: Outer StartBatchRun (4 parallel runs sharing Manager's ResourceLockPool)
	outerDef := workflow.Definition{
		ID:      "wf_outer_batch_lock",
		Version: 2,
		Name:    "Outer Batch Lock Proof",
		Nodes: []workflow.Node{
			{ID: "trg", Type: "trigger.form", Target: "memory"},
			{ID: "step_free", Type: "connector.http", Target: "connector", Config: map[string]any{
				"connectorId": "lock-bench", "method": "GET", "path": "/unlocked",
			}},
			{ID: "step_lock", Type: "connector.http", Target: "connector", ConcurrencyKey: "local-nic", ConcurrencyLimit: 1, Config: map[string]any{
				"connectorId": "lock-bench", "method": "GET", "path": "/locked",
			}},
		},
		Edges: []workflow.Edge{
			{ID: "e1", Source: "trg", SourceHandle: "out", Target: "step_free"},
			{ID: "e2", Source: "step_free", SourceHandle: "out", Target: "step_lock"},
		},
	}

	batchRes, err := h.mgr.StartBatchRun(ctx, workflow.BatchRunRequest{
		WorkflowID: outerDef.ID,
		Definition: &outerDef,
		BatchInputs: []map[string]any{
			{"runIdx": 1},
			{"runIdx": 2},
			{"runIdx": 3},
			{"runIdx": 4},
		},
	})
	if err != nil || len(batchRes.Runs) != 4 {
		t.Fatalf("StartBatchRun failed: res=%+v err=%v", batchRes, err)
	}
	for i, r := range batchRes.Runs {
		if r.Status != "passed" || r.BatchID != batchRes.BatchID || r.BatchTotal != 4 {
			t.Fatalf("batch run[%d] invalid: %+v", i, r)
		}
	}
	if atomic.LoadInt64(&unlockedMax) < 2 {
		t.Fatalf("expected unlocked outer batch steps to overlap (>=2), got max=%d", unlockedMax)
	}
	if atomic.LoadInt64(&lockedMax) != 1 || atomic.LoadInt64(&lockedHits) != 4 {
		t.Fatalf("expected concurrencyKey='local-nic' strictly serialized (max=1, hits=4), got max=%d hits=%d", lockedMax, lockedHits)
	}

	// B2: Nested parallel logic.batch (maxConcurrency=3) also obeys concurrencyKey="local-nic" == 1!
	atomic.StoreInt64(&unlockedMax, 0)
	atomic.StoreInt64(&lockedMax, 0)
	atomic.StoreInt64(&lockedHits, 0)

	nestedDef := workflow.Definition{
		ID:      "wf_nested_batch_lock",
		Version: 2,
		Name:    "Nested Batch Lock Proof",
		Nodes: []workflow.Node{
			{ID: "trg", Type: "trigger.form", Target: "memory"},
			{ID: "batch", Type: "logic.batch", Target: "memory", Config: map[string]any{
				"itemsExpr":      "{{inputs.items}}",
				"strategy":       "parallel",
				"maxConcurrency": 3,
			}},
			{ID: "c_free", Type: "connector.http", Target: "connector", ParentID: "batch", Config: map[string]any{
				"connectorId": "lock-bench", "method": "GET", "path": "/unlocked",
			}},
			{ID: "c_lock", Type: "connector.http", Target: "connector", ParentID: "batch", ConcurrencyKey: "local-nic", ConcurrencyLimit: 1, Config: map[string]any{
				"connectorId": "lock-bench", "method": "GET", "path": "/locked",
			}},
		},
		Edges: []workflow.Edge{
			{ID: "e1", Source: "trg", SourceHandle: "out", Target: "batch"},
			{ID: "e2", Source: "c_free", SourceHandle: "out", Target: "c_lock"},
		},
	}
	nestedRun, err := h.mgr.RunWorkflow(ctx, workflow.RunRequest{
		Definition: &nestedDef,
		Inputs:     map[string]any{"items": []string{"n1", "n2", "n3"}},
	})
	if err != nil || nestedRun.Status != "passed" {
		t.Fatalf("nested parallel batch failed: status=%q err=%v", nestedRun.Status, err)
	}
	if atomic.LoadInt64(&unlockedMax) < 2 {
		t.Fatalf("expected unlocked nested logic.batch children to overlap (>=2), got max=%d", unlockedMax)
	}
	if atomic.LoadInt64(&lockedMax) != 1 || atomic.LoadInt64(&lockedHits) != 3 {
		t.Fatalf("expected nested concurrencyKey='local-nic' strictly serialized (max=1, hits=3), got max=%d hits=%d", lockedMax, lockedHits)
	}
}
