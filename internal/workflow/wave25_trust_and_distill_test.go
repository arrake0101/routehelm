package workflow_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"routehelm/internal/agent"
	"routehelm/internal/probe"
	"routehelm/internal/ssh"
	"routehelm/internal/store"
	"routehelm/internal/testfixtures/agenthttp"
	"routehelm/internal/vault"
	"routehelm/internal/workflow"
)

func TestWave25_SQLiteV12PersistenceAndHostSelector(t *testing.T) {
	h := newWFHarness(t)
	ctx := context.Background()

	// Seed rich host tags/regions/status on existing harness hosts
	for _, upd := range []struct {
		id     string
		region string
		tags   string
		status string
	}{
		{"jp-tokyo-01", "JP", `["prod","edge"]`, "online"},
		{"sg-bgp-02", "SG", `["prod","bgp"]`, "online"},
		{"us-lax-03", "US", `["staging"]`, "offline"},
	} {
		rec, err := h.st.GetHost(ctx, upd.id)
		if err != nil {
			t.Fatalf("GetHost %s: %v", upd.id, err)
		}
		rec.Region = upd.region
		rec.TagsJSON = upd.tags
		rec.Status = upd.status
		if err := h.st.UpsertHost(ctx, rec); err != nil {
			t.Fatalf("UpsertHost %s: %v", upd.id, err)
		}
	}

	// 1. ResolveHostSelector dynamic filtering (tags + onlineOnly + regions)
	prodOnline, err := h.mgr.ResolveHostSelector(ctx, workflow.HostSelector{
		Mode:       "dynamic",
		Tags:       []string{"prod"},
		OnlineOnly: true,
	})
	if err != nil {
		t.Fatalf("ResolveHostSelector prod online: %v", err)
	}
	if len(prodOnline) != 2 {
		t.Fatalf("expected 2 prod online hosts, got %+v", prodOnline)
	}
	jpOnly, err := h.mgr.ResolveHostSelector(ctx, workflow.HostSelector{
		Mode:    "dynamic",
		Regions: []string{"JP"},
	})
	if err != nil || len(jpOnly) != 1 || jpOnly[0].ID != "jp-tokyo-01" {
		t.Fatalf("expected 1 JP host jp-tokyo-01, got %+v (%v)", jpOnly, err)
	}

	// 2. PreviewStepPlan SampleHostID switches host preview cleanly
	wf := workflow.Definition{
		Version:         2,
		Name:            "Wave 25 V12 Persistence Flow",
		BatchFirstGuard: true,
		IsDraftFromChat: true,
		HostSelector: &workflow.HostSelector{
			Mode:       "dynamic",
			Tags:       []string{"prod"},
			OnlineOnly: true,
		},
		Nodes: []workflow.Node{
			{ID: "trg", Type: "trigger.form", Target: "memory"},
			{ID: "s1", Type: "ssh.exec", Label: "Restart Nginx", Target: "host", Config: map[string]any{
				"script": "systemctl restart nginx",
			}},
		},
		Edges: []workflow.Edge{
			{ID: "e1", Source: "trg", SourceHandle: "out", Target: "s1"},
		},
	}
	saved, err := h.mgr.SaveWorkflow(ctx, wf)
	if err != nil {
		t.Fatalf("SaveWorkflow: %v", err)
	}
	if saved.IsTrusted || saved.TrustReason != "draft_from_chat" {
		t.Fatalf("expected saved draft_from_chat untrusted, got isTrusted=%v reason=%q", saved.IsTrusted, saved.TrustReason)
	}

	pJP, err := h.mgr.PreviewStepPlan(ctx, workflow.PreviewStepPlanRequest{
		Workflow:     saved,
		NodeID:       "s1",
		SampleHostID: "jp-tokyo-01",
		Locale:       "en-US",
	})
	if err != nil || len(pJP.ResolvedHosts) == 0 || pJP.ResolvedHosts[0].ID != "jp-tokyo-01" {
		t.Fatalf("expected SampleHostID jp-tokyo-01 first in PreviewStepPlan, got %+v (%v)", pJP.ResolvedHosts, err)
	}
	pSG, err := h.mgr.PreviewStepPlan(ctx, workflow.PreviewStepPlanRequest{
		Workflow:     saved,
		NodeID:       "s1",
		SampleHostID: "sg-bgp-02",
		Locale:       "en-US",
	})
	if err != nil || len(pSG.ResolvedHosts) == 0 || pSG.ResolvedHosts[0].ID != "sg-bgp-02" {
		t.Fatalf("expected SampleHostID sg-bgp-02 first in PreviewStepPlan, got %+v (%v)", pSG.ResolvedHosts, err)
	}

	// 3. TrustWorkflow and verify ALL v12 fields survive full SQLite close & reopen!
	ov, err := h.mgr.GetTrustOverview(ctx, saved, "en-US")
	if err != nil {
		t.Fatalf("GetTrustOverview: %v", err)
	}
	trusted, err := h.mgr.TrustWorkflow(ctx, saved.ID, ov.CurrentDigest)
	if err != nil {
		t.Fatalf("TrustWorkflow: %v", err)
	}
	if !trusted.IsTrusted || trusted.TrustedDigest != ov.CurrentDigest || trusted.TrustedAt == "" || trusted.IsDraftFromChat {
		t.Fatalf("unexpected trusted workflow state: %+v", trusted)
	}

	_ = h.mgr.Close()
	_ = h.agtMgr.Close()
	_ = h.sshMgr.CloseAll()
	_ = h.st.Close()

	st2, err := store.Open(h.dbPath)
	if err != nil {
		t.Fatalf("reopen store: %v", err)
	}
	t.Cleanup(func() { _ = st2.Close() })
	v2, err := vault.OpenWithKey(st2.DB(), h.key)
	if err != nil {
		t.Fatalf("reopen vault: %v", err)
	}
	sshMgr2 := ssh.NewManager(st2, v2, h.cfg, nil, nil)
	t.Cleanup(func() { _ = sshMgr2.CloseAll() })
	mgr2 := workflow.NewManager(st2, v2, h.cfg, h.eng, sshMgr2, nil, http.DefaultClient, nil, nil)
	t.Cleanup(func() { _ = mgr2.Close() })

	reloaded, err := mgr2.GetWorkflow(ctx, saved.ID)
	if err != nil {
		t.Fatalf("GetWorkflow after reopen: %v", err)
	}
	if !reloaded.IsTrusted || reloaded.TrustedDigest != ov.CurrentDigest || reloaded.TrustedAt == "" {
		t.Fatalf("expected TrustDigest persisted across SQLite reopen, got %+v", reloaded)
	}
	if !reloaded.BatchFirstGuard || reloaded.HostSelector == nil || reloaded.HostSelector.Mode != "dynamic" || len(reloaded.HostSelector.Tags) != 1 || reloaded.HostSelector.Tags[0] != "prod" {
		t.Fatalf("expected BatchFirstGuard + HostSelector persisted across reopen, got %+v", reloaded)
	}
}

func TestWave25_TrustDigestDeterminismDriftAndCronGate(t *testing.T) {
	h := newWFHarness(t)
	ctx := context.Background()
	h.mgr.SetNodesDir(filepath.Join(h.homeDir, "nodes"))

	scriptPath := filepath.Join(t.TempDir(), "patrol_disk.sh")
	if err := os.WriteFile(scriptPath, []byte("#!/bin/sh\necho 'patrol-v1'\n"), 0o700); err != nil {
		t.Fatalf("write script: %v", err)
	}
	cn, err := h.mgr.SaveCustomNode(workflow.CustomNodeDef{
		ID:            "custom.wave25.drift",
		Name:          "Wave25 Local Script",
		Category:      "remote",
		Origin:        "user",
		RiskLevel:     "write_confirm",
		DefaultTarget: "host",
		Runner: workflow.CustomNodeRunner{
			Kind: "script_remote",
			Source: &workflow.ScriptSource{
				Kind:        "local_file",
				LocalPath:   scriptPath,
				Interpreter: "sh",
			},
		},
	})
	if err != nil {
		t.Fatalf("SaveCustomNode: %v", err)
	}

	wf, err := h.mgr.SaveWorkflow(ctx, workflow.Definition{
		Version:       2,
		Name:          "Cron Drift Flow",
		Description:   "Original desc",
		CronExpr:      "0 3 * * *",
		CronEnabled:   true,
		TargetHostIDs: []string{"jp-tokyo-01"},
		Nodes: []workflow.Node{
			{ID: "trg", Type: "trigger.cron", Target: "memory", Config: map[string]any{"cronExpr": "0 3 * * *"}},
			{ID: "s1", Type: workflow.CustomNodeType, CustomNodeID: cn.ID, Label: "Run Local Script", Target: "host", Position: workflow.Point2D{X: 10, Y: 20}, Config: map[string]any{"targetHostId": "jp-tokyo-01"}},
		},
		Edges: []workflow.Edge{{ID: "e1", Source: "trg", SourceHandle: "out", Target: "s1"}},
	})
	if err != nil {
		t.Fatalf("SaveWorkflow: %v", err)
	}

	// 1. Untrusted cron MUST safely skip with waiting_trust!
	cronSkipped, err := h.mgr.TriggerCronNow(ctx, wf.ID)
	if err != nil {
		t.Fatalf("TriggerCronNow untrusted: %v", err)
	}
	if cronSkipped.Status != "waiting_trust" || cronSkipped.TrustOverview == nil {
		t.Fatalf("expected untrusted cron to skip with waiting_trust, got %+v", cronSkipped)
	}

	// 2. TrustWorkflow -> Cron auto-runs and passes with 0 popups!
	trusted, err := h.mgr.TrustWorkflow(ctx, wf.ID, cronSkipped.TrustOverview.CurrentDigest)
	if err != nil {
		t.Fatalf("TrustWorkflow: %v", err)
	}
	if !trusted.IsTrusted {
		t.Fatalf("expected IsTrusted=true after TrustWorkflow")
	}
	cronPassed, err := h.mgr.TriggerCronNow(ctx, wf.ID)
	if err != nil || cronPassed.Status != "passed" {
		t.Fatalf("expected trusted cron to pass with 0 popups, got status=%s err=%v", cronPassed.Status, err)
	}

	// 3. Non-functional metadata change (rename / description / node position) MUST preserve trust!
	renamed := trusted
	renamed.Name = "Cron Drift Flow Renamed"
	renamed.Description = "Updated description only"
	renamed.Nodes[1].Position = workflow.Point2D{X: 300, Y: 400}
	afterRename, err := h.mgr.SaveWorkflow(ctx, renamed)
	if err != nil {
		t.Fatalf("SaveWorkflow rename: %v", err)
	}
	if !afterRename.IsTrusted || afterRename.CurrentDigest != trusted.TrustedDigest {
		t.Fatalf("non-functional rename/position change invalidated trust! before=%s after=%s isTrusted=%v",
			trusted.TrustedDigest, afterRename.CurrentDigest, afterRename.IsTrusted)
	}

	// 4. 1-byte disk tamper on local_file (even without TrustedSHA256 pinned on custom node!) invalidates trust -> script_file_changed!
	if err := os.WriteFile(scriptPath, []byte("#!/bin/sh\necho 'patrol-v2'\n"), 0o700); err != nil {
		t.Fatalf("tamper script: %v", err)
	}
	ovDrift, err := h.mgr.GetTrustOverview(ctx, afterRename, "en-US")
	if err != nil {
		t.Fatalf("GetTrustOverview after tamper: %v", err)
	}
	if ovDrift.IsTrusted || !ovDrift.ScriptDrifted || ovDrift.Reason != "script_file_changed" {
		t.Fatalf("expected ScriptDrifted=true reason=script_file_changed after 1-byte tamper, got %+v", ovDrift)
	}
	if _, err := h.mgr.TrustWorkflow(ctx, wf.ID, trusted.TrustedDigest); !errors.Is(err, workflow.ErrTrustDigestMismatch) {
		t.Fatalf("expected ErrTrustDigestMismatch for stale digest, got %v", err)
	}
	if cronDrift, err := h.mgr.TriggerCronNow(ctx, wf.ID); err != nil || cronDrift.Status != "waiting_trust" {
		t.Fatalf("expected cron after script tamper to block with waiting_trust, got %+v (%v)", cronDrift, err)
	}

	// 5. Re-trust with new live digest, then RevokeWorkflowTrust -> untrusted again!
	retrusted, err := h.mgr.TrustWorkflow(ctx, wf.ID, ovDrift.CurrentDigest)
	if err != nil || !retrusted.IsTrusted {
		t.Fatalf("expected re-trust with fresh live digest to succeed, got %+v (%v)", retrusted, err)
	}
	revoked, err := h.mgr.RevokeWorkflowTrust(ctx, wf.ID)
	if err != nil || revoked.IsTrusted || revoked.TrustedDigest != "" {
		t.Fatalf("expected RevokeWorkflowTrust to clear trust, got %+v (%v)", revoked, err)
	}
}

func TestWave25_MultiHostIsolationBatchFirstGuardAndRetryFailed(t *testing.T) {
	h := newWFHarness(t)
	ctx := context.Background()

	wf, err := h.mgr.SaveWorkflow(ctx, workflow.Definition{
		Version:         2,
		Name:            "Multi-Host Guarded Rollout",
		BatchFirstGuard: true,
		TargetHostIDs:   []string{"jp-tokyo-01", "sg-bgp-02", "us-lax-03"},
		Nodes: []workflow.Node{
			{ID: "trg", Type: "trigger.form", Target: "memory"},
			{ID: "s_rollout", Type: "ssh.exec", Label: "Create Marker", Target: "host", Config: map[string]any{
				"script": "mkdir -p /tmp/wave25_rollout && echo ROLLOUT_OK",
			}},
		},
		Edges: []workflow.Edge{{ID: "e1", Source: "trg", SourceHandle: "out", Target: "s_rollout"}},
	})
	if err != nil {
		t.Fatalf("SaveWorkflow: %v", err)
	}
	ov, _ := h.mgr.GetTrustOverview(ctx, wf, "en-US")
	if _, err := h.mgr.TrustWorkflow(ctx, wf.ID, ov.CurrentDigest); err != nil {
		t.Fatalf("TrustWorkflow: %v", err)
	}

	jpBefore := h.sshSrv.MutatingCount("jp-tokyo-01")
	sgBefore := h.sshSrv.MutatingCount("sg-bgp-02")
	usBefore := h.sshSrv.MutatingCount("us-lax-03")

	// 1. Run across 3 hosts with BatchFirstGuard=true -> runs host 0 (jp-tokyo-01), then pauses!
	paused, err := h.mgr.RunWorkflow(ctx, workflow.RunRequest{
		WorkflowID: wf.ID,
		HostIDs:    []string{"jp-tokyo-01", "sg-bgp-02", "us-lax-03"},
	})
	if err != nil {
		t.Fatalf("RunWorkflow BatchFirstGuard: %v", err)
	}
	if paused.Status != "waiting_hitl" || paused.PendingApproval == nil || paused.PendingApproval.Kind != "batch_first_guard" {
		t.Fatalf("expected waiting_hitl with kind=batch_first_guard, got status=%s approval=%+v", paused.Status, paused.PendingApproval)
	}
	if h.sshSrv.MutatingCount("jp-tokyo-01") != jpBefore+1 || h.sshSrv.MutatingCount("sg-bgp-02") != sgBefore || h.sshSrv.MutatingCount("us-lax-03") != usBefore {
		t.Fatalf("expected ONLY host 0 executed before BatchFirstGuard pause: jp=%d sg=%d us=%d",
			h.sshSrv.MutatingCount("jp-tokyo-01")-jpBefore,
			h.sshSrv.MutatingCount("sg-bgp-02")-sgBefore,
			h.sshSrv.MutatingCount("us-lax-03")-usBefore)
	}

	// 2. Break sg-bgp-02 auth before approving remaining hosts -> per-host isolation MUST let us-lax-03 pass!
	h.sshSrv.ForceAuthFail("sg-bgp-02", true)
	h.sshSrv.DropActiveConnections("sg-bgp-02")

	partial, err := h.mgr.ResolveApproval(ctx, workflow.ResolveApprovalRequest{
		RunID:      paused.ID,
		ApprovalID: paused.PendingApproval.ApprovalID,
		Approve:    true,
	})
	if err != nil {
		t.Fatalf("ResolveApproval BatchFirstGuard: %v", err)
	}
	if partial.Status != "partial" {
		t.Fatalf("expected status=partial when 1 of 3 hosts failed, got status=%s hostStates=%+v", partial.Status, partial.HostStates)
	}
	if len(partial.FailedHostIDs) != 1 || partial.FailedHostIDs[0] != "sg-bgp-02" {
		t.Fatalf("expected FailedHostIDs=[sg-bgp-02], got %+v", partial.FailedHostIDs)
	}
	if h.sshSrv.MutatingCount("us-lax-03") != usBefore+1 {
		t.Fatalf("expected us-lax-03 to succeed in isolation despite sg-bgp-02 failure")
	}

	// 3. Recover sg-bgp-02 and call RetryFailedHosts -> re-runs ONLY sg-bgp-02 (0 extra runs on jp & us)!
	h.sshSrv.ForceAuthFail("sg-bgp-02", false)
	jpPreRetry := h.sshSrv.MutatingCount("jp-tokyo-01")
	usPreRetry := h.sshSrv.MutatingCount("us-lax-03")

	retried, err := h.mgr.RetryFailedHosts(ctx, partial.ID)
	if err != nil {
		t.Fatalf("RetryFailedHosts: %v", err)
	}
	if retried.Status != "passed" || len(retried.FailedHostIDs) != 0 {
		t.Fatalf("expected RetryFailedHosts passed with 0 failed hosts, got status=%s failed=%+v", retried.Status, retried.FailedHostIDs)
	}
	if h.sshSrv.MutatingCount("jp-tokyo-01") != jpPreRetry || h.sshSrv.MutatingCount("us-lax-03") != usPreRetry {
		t.Fatalf("RetryFailedHosts unexpectedly re-ran already-passed hosts!")
	}
	if h.sshSrv.MutatingCount("sg-bgp-02") != sgBefore+1 {
		t.Fatalf("expected sg-bgp-02 to execute once during RetryFailedHosts")
	}
}

func TestWave25_StepRetriesAndAIStepStopEarly(t *testing.T) {
	h := newWFHarness(t)
	ctx := context.Background()

	// 1. Policy.Retries=2 recovers a command that fails on attempt 1 and succeeds on attempt 2!
	// Uses remote filesystem sentinel in mock SSH server.
	retryDef := workflow.Definition{
		ID:      "wf_retry_transient",
		Version: 2,
		Name:    "Transient Retry Flow",
		Nodes: []workflow.Node{
			{ID: "trg", Type: "trigger.form", Target: "memory"},
			{
				ID:     "s_flaky",
				Type:   "ssh.exec",
				Label:  "Flaky Step",
				Target: "host",
				Policy: workflow.ExecPolicy{Retries: 2, TimeoutSec: 15},
				Config: map[string]any{
					"hostRef": "jp-tokyo-01",
					"script":  "if [ -f /tmp/retry_ok_flag ]; then echo RETRY_SUCCESS; else touch /tmp/retry_ok_flag; exit 1; fi",
				},
			},
		},
		Edges: []workflow.Edge{{ID: "e1", Source: "trg", SourceHandle: "out", Target: "s_flaky"}},
	}
	ovRetry, _ := h.mgr.GetTrustOverview(ctx, retryDef, "en-US")
	retryRes, err := h.mgr.RunWorkflow(ctx, workflow.RunRequest{
		Definition:     &retryDef,
		HostIDs:        []string{"jp-tokyo-01"},
		TrustAndRun:    true,
		ExpectedDigest: ovRetry.CurrentDigest,
	})
	if err != nil || retryRes.Status != "passed" {
		t.Fatalf("expected Policy.Retries=2 to recover flaky step, got status=%s err=%v steps=%+v", retryRes.Status, err, retryRes.Steps)
	}

	// 2. ai.step with stopOnFalse=true returning decision=stop_early MUST skip downstream mutating step!
	h.httpSrv.SetLLMRules([]agenthttp.LLMRule{
		{
			Target:         "oai",
			PromptContains: "Check if restart is needed",
			Action:         "stream_script",
			Script: []agenthttp.ScriptStep{
				{Kind: "text", Text: `{"decision":"stop_early","summary":"Service is completely healthy, skip restart"}`},
			},
		},
	})
	mutBefore := h.sshSrv.MutatingCount("jp-tokyo-01")
	aiStopDef := workflow.Definition{
		ID:      "wf_ai_stop_early",
		Version: 2,
		Name:    "AI Stop Early Flow",
		Nodes: []workflow.Node{
			{ID: "trg", Type: "trigger.form", Target: "memory"},
			{
				ID:     "ai_judge",
				Type:   "ai.step",
				Label:  "AI Health Judge",
				Target: "ai",
				Config: map[string]any{
					"promptTemplate": "Check if restart is needed on jp-tokyo-01",
					"stopOnFalse":    true,
					"maxToolSteps":   0,
				},
			},
			{
				ID:     "s_restart",
				Type:   "ssh.exec",
				Label:  "Restart Service",
				Target: "host",
				Config: map[string]any{
					"hostRef": "jp-tokyo-01",
					"script":  "mkdir -p /tmp/should_be_skipped_by_ai && systemctl restart sing-box",
				},
			},
		},
		Edges: []workflow.Edge{
			{ID: "e1", Source: "trg", SourceHandle: "out", Target: "ai_judge"},
			{ID: "e2", Source: "ai_judge", SourceHandle: "out", Target: "s_restart"},
		},
	}
	ovAI, _ := h.mgr.GetTrustOverview(ctx, aiStopDef, "en-US")
	aiRes, err := h.mgr.RunWorkflow(ctx, workflow.RunRequest{
		Definition:     &aiStopDef,
		HostIDs:        []string{"jp-tokyo-01"},
		TrustAndRun:    true,
		ExpectedDigest: ovAI.CurrentDigest,
	})
	if err != nil {
		t.Fatalf("RunWorkflow ai stop_early: %v", err)
	}
	if aiRes.Status != "passed" || !aiRes.StoppedEarlyByAI {
		t.Fatalf("expected status=passed with StoppedEarlyByAI=true, got status=%s stoppedEarly=%v steps=%+v", aiRes.Status, aiRes.StoppedEarlyByAI, aiRes.Steps)
	}
	if h.sshSrv.MutatingCount("jp-tokyo-01") != mutBefore {
		t.Fatalf("ai.step stop_early failed to skip downstream mutating ssh.exec! mutating=%d->%d", mutBefore, h.sshSrv.MutatingCount("jp-tokyo-01"))
	}
}

func TestWave25_GenerateStepFromPromptAndDistillSession(t *testing.T) {
	h := newWFHarness(t)
	ctx := context.Background()

	// Seed HostFacts on jp-tokyo-01 (Debian/systemd) and alpine-nat-04 (Alpine/OpenRC)
	setFacts := func(hostID, osName, svcMgr string) {
		rec, err := h.st.GetHost(ctx, hostID)
		if err != nil {
			t.Fatalf("GetHost %s: %v", hostID, err)
		}
		b, _ := json.Marshal(probe.HostFacts{OS: osName, ServiceManager: svcMgr})
		rec.FactsJSON = string(b)
		if err := h.st.UpsertHost(ctx, rec); err != nil {
			t.Fatalf("UpsertHost facts %s: %v", hostID, err)
		}
	}
	setFacts("jp-tokyo-01", "Debian GNU/Linux 12", "systemd")
	setFacts("sg-bgp-02", "Alpine Linux 3.20", "openrc")

	// Disable Magpie so deterministic host-OS-aware synthesizer + static risk classifier are exercised cleanly
	_ = h.httpSrv.SetMagpieRunning(false)
	t.Cleanup(func() { _ = h.httpSrv.SetMagpieRunning(true) })

	// 1. GenerateStepFromPrompt: systemd vs OpenRC adaptation + mandatory static risk classification
	debDraft, err := h.mgr.GenerateStepFromPrompt(ctx, workflow.GenerateStepRequest{
		Prompt:       "重启 nginx 服务",
		TargetHostID: "jp-tokyo-01",
		Locale:       "zh-CN",
	})
	if err != nil {
		t.Fatalf("GenerateStepFromPrompt Debian: %v", err)
	}
	if !strings.Contains(debDraft.Command, "systemctl") || debDraft.RiskLevel != "write_confirm" {
		t.Fatalf("expected systemd command + write_confirm on Debian, got %+v", debDraft)
	}

	alpDraft, err := h.mgr.GenerateStepFromPrompt(ctx, workflow.GenerateStepRequest{
		Prompt:       "重启 nginx 服务",
		TargetHostID: "sg-bgp-02",
		Locale:       "zh-CN",
	})
	if err != nil {
		t.Fatalf("GenerateStepFromPrompt Alpine: %v", err)
	}
	if !strings.Contains(alpDraft.Command, "rc-service") || alpDraft.RiskLevel != "write_confirm" {
		t.Fatalf("expected rc-service OpenRC command + write_confirm on Alpine, got %+v", alpDraft)
	}

	roDraft, err := h.mgr.GenerateStepFromPrompt(ctx, workflow.GenerateStepRequest{
		Prompt:       "检查磁盘和内存负载",
		TargetHostID: "jp-tokyo-01",
		Locale:       "zh-CN",
	})
	if err != nil {
		t.Fatalf("GenerateStepFromPrompt read-only: %v", err)
	}
	if roDraft.RiskLevel != "read_only" {
		t.Fatalf("expected read_only risk for disk/memory check, got %+v", roDraft)
	}

	// 2. DistillWorkflowFromSession (/flow):
	//    Seed a realistic session with: failed tool call (filtered!), duplicate noisy probe (deduped!),
	//    succeeded ssh_exec containing a Vault secret (scrubbed!), and succeeded sftp_write!
	const rawLeakSecret = "rh-distill-secret-DO-NOT-LEAK-778899"
	_, err = h.v.Store(ctx, vault.ScopeGeneric, "Distill Secret", vault.KindGenericSecret, vault.SecretPayload{Secret: rawLeakSecret})
	if err != nil {
		t.Fatalf("vault.Store: %v", err)
	}
	sess, err := h.st.CreateChatSession(ctx, h.v, store.ChatSessionRecord{
		Title: "Nginx Upgrade Chat",
	})
	if err != nil {
		t.Fatalf("CreateChatSession: %v", err)
	}
	parts := []agent.UIMessagePart{
		// 1. Failed command -> MUST be filtered out!
		{
			Type:       "tool-call",
			ToolCallID: "tc_fail",
			ToolName:   "ssh_exec",
			Args:       map[string]any{"hostId": "jp-tokyo-01", "command": "systemctl restart broken-svc"},
		},
		{
			Type:       "tool-result",
			ToolCallID: "tc_fail",
			ToolName:   "ssh_exec",
			Status:     "error",
			Result:     map[string]any{"exitCode": 1, "stderr": "Unit broken-svc not found"},
		},
		// 2. Duplicate read-only probe (twice) -> second one deduped!
		{
			Type:       "tool-call",
			ToolCallID: "tc_ro1",
			ToolName:   "ssh_exec",
			Args:       map[string]any{"hostId": "jp-tokyo-01", "command": "ls -la /etc/nginx"},
		},
		{
			Type:       "tool-result",
			ToolCallID: "tc_ro1",
			ToolName:   "ssh_exec",
			Status:     "ok",
			Result:     map[string]any{"exitCode": 0, "stdout": "nginx.conf"},
		},
		{
			Type:       "tool-call",
			ToolCallID: "tc_ro2",
			ToolName:   "ssh_exec",
			Args:       map[string]any{"hostId": "jp-tokyo-01", "command": "ls -la /etc/nginx"},
		},
		{
			Type:       "tool-result",
			ToolCallID: "tc_ro2",
			ToolName:   "ssh_exec",
			Status:     "ok",
			Result:     map[string]any{"exitCode": 0, "stdout": "nginx.conf"},
		},
		// 3. Succeeded sftp_write -> retained!
		{
			Type:       "tool-call",
			ToolCallID: "tc_sftp",
			ToolName:   "sftp_write",
			Args:       map[string]any{"hostId": "jp-tokyo-01", "path": "/etc/nginx/conf.d/app.conf", "content": "server { listen 80; }\n"},
		},
		{
			Type:       "tool-result",
			ToolCallID: "tc_sftp",
			ToolName:   "sftp_write",
			Status:     "ok",
			Result:     map[string]any{"ok": true, "path": "/etc/nginx/conf.d/app.conf"},
		},
		// 4. Succeeded ssh_exec with plaintext Vault secret -> retained AND scrubbed!
		{
			Type:       "tool-call",
			ToolCallID: "tc_reload",
			ToolName:   "ssh_exec",
			Args:       map[string]any{"hostId": "jp-tokyo-01", "command": fmt.Sprintf("TOKEN=%s nginx -t && systemctl reload nginx", rawLeakSecret)},
		},
		{
			Type:       "tool-result",
			ToolCallID: "tc_reload",
			ToolName:   "ssh_exec",
			Status:     "ok",
			Result:     map[string]any{"exitCode": 0, "stdout": "reloaded"},
		},
	}
	partsBytes, _ := json.Marshal(parts)
	if _, err := h.st.AppendChatMessage(ctx, h.v, store.ChatMessageRecord{
		SessionID: sess.ID,
		Role:      "assistant",
		PlainText: "Updated nginx config and reloaded.",
		PartsJSON: string(partsBytes),
	}); err != nil {
		t.Fatalf("AppendChatMessage: %v", err)
	}

	distilled, err := h.mgr.DistillWorkflowFromSession(ctx, workflow.DistillWorkflowRequest{
		SessionID: sess.ID,
		Name:      "Nginx Reload Playbook",
		Locale:    "zh-CN",
	})
	if err != nil {
		t.Fatalf("DistillWorkflowFromSession: %v", err)
	}
	if !distilled.Workflow.IsDraftFromChat || distilled.Workflow.IsTrusted || distilled.Workflow.TrustedDigest != "" {
		t.Fatalf("expected distilled workflow marked IsDraftFromChat=true, IsTrusted=false, TrustedDigest='', got %+v", distilled.Workflow)
	}
	if distilled.FilteredNoiseCount == 0 {
		t.Fatalf("expected failed/noisy exploratory steps filtered out, got FilteredNoiseCount=0")
	}
	if len(distilled.Steps) < 2 {
		t.Fatalf("expected at least 2 retained ops steps (sftp.render + ssh.exec), got %+v", distilled.Steps)
	}
	rawDistilled, _ := json.Marshal(distilled)
	if strings.Contains(string(rawDistilled), rawLeakSecret) {
		t.Fatalf("ZERO-TRUST VIOLATION: plaintext Vault secret leaked into distilled workflow! %s", string(rawDistilled))
	}
	if strings.Contains(string(rawDistilled), "broken-svc") {
		t.Fatalf("failed tool call leaked into distilled workflow: %s", string(rawDistilled))
	}
}

func TestWave25ReviewTrustDigestSecurityAndDistillRegressions(t *testing.T) {
	h := newWFHarness(t)
	ctx := context.Background()

	// 1. Modifying InlineDef.Inputs[0].DefaultValue MUST change ComputeWorkflowTrustDigest!
	makeInlineDef := func(defVal string) workflow.Definition {
		return workflow.Definition{
			ID:            "wf-inline-input-hash",
			Version:       2,
			Name:          "Inline Input Digest Check",
			TargetHostIDs: []string{"jp-tokyo-01"},
			Nodes: []workflow.Node{
				{ID: "trg", Type: "trigger.form", Target: "memory"},
				{
					ID:     "s1",
					Type:   workflow.CustomNodeType,
					Label:  "Custom Param Step",
					Target: "host",
					InlineDef: &workflow.CustomNodeDef{
						ID:            "custom.inline.param",
						Name:          "Inline Param",
						RiskLevel:     "write_confirm",
						DefaultTarget: "host",
						Inputs:        []workflow.CustomNodeInputField{{Key: "targetArg", Type: "string", DefaultValue: defVal}},
						Runner: workflow.CustomNodeRunner{
							Kind:   "script_remote",
							Source: &workflow.ScriptSource{Kind: "inline", Interpreter: "sh", InlineScript: "echo $TARGET_ARG"},
						},
					},
					Config: map[string]any{},
				},
			},
			Edges: []workflow.Edge{{ID: "e1", Source: "trg", SourceHandle: "out", Target: "s1"}},
		}
	}
	d1, _, _ := h.mgr.ComputeWorkflowTrustDigest(ctx, makeInlineDef("safe-val"))
	d2, _, _ := h.mgr.ComputeWorkflowTrustDigest(ctx, makeInlineDef("safe-val; rm -rf /tmp/pwn"))
	if d1 == d2 {
		t.Fatalf("SECURITY VIOLATION: modifying InlineDef.Inputs.DefaultValue did not invalidate TrustDigest (%s)", d1)
	}

	// 2. Adversarial SSH commands MUST NOT be misclassified as read-only (must require trust)!
	for _, sneaky := range []string{
		"env rm -rf /tmp/pwn",
		"find /tmp -fls /tmp/pwn",
		"cat /etc/shadow",
		"sort -uo /tmp/pwn /etc/hosts",
		"systemctl -t status stop sing-box",
	} {
		wfSneaky := workflow.Definition{
			Version:       2,
			Name:          "Sneaky Check",
			TargetHostIDs: []string{"jp-tokyo-01"},
			Nodes: []workflow.Node{
				{ID: "trg", Type: "trigger.form", Target: "memory"},
				{ID: "s1", Type: "ssh.exec", Label: "Sneaky", Target: "host", Config: map[string]any{"script": sneaky}},
			},
			Edges: []workflow.Edge{{ID: "e1", Source: "trg", SourceHandle: "out", Target: "s1"}},
		}
		ov, err := h.mgr.GetTrustOverview(ctx, wfSneaky, "en-US")
		if err != nil {
			t.Fatalf("GetTrustOverview(%q): %v", sneaky, err)
		}
		if ov.IsTrusted || !ov.RequiresTrust {
			t.Fatalf("SECURITY VIOLATION: sneaky ssh.exec %q bypassed TrustDigest gate (isTrusted=%v requiresTrust=%v)", sneaky, ov.IsTrusted, ov.RequiresTrust)
		}
	}

	// 3. TrustWorkflow with empty expectedDigest MUST fail, AND RunWorkflow with Definition!=nil + TrustAndRun=true
	//    MUST persist TrustDigest in SQLite (0-popup repeat run), while TrustAndRun=false + ExpectedDigest runs ONCE without persisting!
	savedWf, err := h.mgr.SaveWorkflow(ctx, workflow.Definition{
		Version:       2,
		Name:          "Persist Trust Flow",
		TargetHostIDs: []string{"jp-tokyo-01"},
		Nodes: []workflow.Node{
			{ID: "trg", Type: "trigger.form", Target: "memory"},
			{ID: "s1", Type: "ssh.exec", Label: "Write Marker", Target: "host", Config: map[string]any{"script": "mkdir -p /tmp/w25_persist_ok"}},
		},
		Edges: []workflow.Edge{{ID: "e1", Source: "trg", SourceHandle: "out", Target: "s1"}},
	})
	if err != nil {
		t.Fatalf("SaveWorkflow: %v", err)
	}
	if _, err := h.mgr.TrustWorkflow(ctx, savedWf.ID, ""); !errors.Is(err, workflow.ErrTrustDigestMismatch) {
		t.Fatalf("expected empty expectedDigest to fail with ErrTrustDigestMismatch, got %v", err)
	}
	ovSaved, _ := h.mgr.GetTrustOverview(ctx, savedWf, "en-US")

	// 3a. One-time run (TrustAndRun=false, ExpectedDigest=liveDigest) runs ONCE and does NOT persist trust!
	oneTimeRun, err := h.mgr.RunWorkflow(ctx, workflow.RunRequest{
		WorkflowID:     savedWf.ID,
		Definition:     &savedWf,
		HostIDs:        []string{"jp-tokyo-01"},
		TrustAndRun:    false,
		ExpectedDigest: ovSaved.CurrentDigest,
	})
	if err != nil || oneTimeRun.Status != "passed" {
		t.Fatalf("expected one-time reviewed run to pass, got status=%s err=%v", oneTimeRun.Status, err)
	}
	afterOneTime, _ := h.mgr.GetWorkflow(ctx, savedWf.ID)
	if afterOneTime.IsTrusted || afterOneTime.TrustedDigest != "" {
		t.Fatalf("one-time run (TrustAndRun=false) must NOT persist TrustedDigest, got %+v", afterOneTime)
	}

	// 3b. TrustAndRun=true EVEN WITH Definition=&savedWf MUST persist TrustedDigest in SQLite!
	trustRun, err := h.mgr.RunWorkflow(ctx, workflow.RunRequest{
		WorkflowID:     savedWf.ID,
		Definition:     &savedWf,
		HostIDs:        []string{"jp-tokyo-01"},
		TrustAndRun:    true,
		ExpectedDigest: ovSaved.CurrentDigest,
	})
	if err != nil || trustRun.Status != "passed" {
		t.Fatalf("expected TrustAndRun with Definition!=nil to pass, got status=%s err=%v", trustRun.Status, err)
	}
	afterTrustRun, _ := h.mgr.GetWorkflow(ctx, savedWf.ID)
	if !afterTrustRun.IsTrusted || afterTrustRun.TrustedDigest != ovSaved.CurrentDigest {
		t.Fatalf("expected TrustAndRun with matching Definition to persist TrustedDigest, got isTrusted=%v digest=%q", afterTrustRun.IsTrusted, afterTrustRun.TrustedDigest)
	}

	// 4. DistillWorkflowFromSession MUST NOT distill rejected HITL commands (pending_hitl tool-result)
	//    AND MUST scrub non-Vault inline secrets while preserving vault:// handles!
	sess, err := h.st.CreateChatSession(ctx, h.v, store.ChatSessionRecord{Title: "Rejected HITL Distill Audit"})
	if err != nil {
		t.Fatalf("CreateChatSession: %v", err)
	}
	parts := []agent.UIMessagePart{
		// Rejected HITL command -> tool-result has status="pending_hitl", approval-request has status="rejected" -> MUST NOT be distilled!
		{
			Type:       "tool-call",
			ToolCallID: "tc_rej",
			ToolName:   "ssh_exec",
			Args:       map[string]any{"hostId": "jp-tokyo-01", "command": "rm -rf /tmp/must_not_distill"},
		},
		{
			Type:       "tool-result",
			ToolCallID: "tc_rej",
			ToolName:   "ssh_exec",
			Status:     "ok",
			Result:     map[string]any{"status": "pending_hitl", "approvalId": "hitl_rej_1", "command": "rm -rf /tmp/must_not_distill"},
		},
		{
			Type:           "approval-request",
			ApprovalID:     "hitl_rej_1",
			ApprovalKind:   "ssh_exec",
			ApprovalStatus: "rejected",
			Command:        "rm -rf /tmp/must_not_distill",
			HostIDs:        []string{"jp-tokyo-01"},
		},
		// Succeeded ssh_exec with ad-hoc non-Vault plaintext token + valid vault:// ref -> ad-hoc token scrubbed, vault:// kept!
		{
			Type:       "tool-call",
			ToolCallID: "tc_ok",
			ToolName:   "ssh_exec",
			Args:       map[string]any{"hostId": "jp-tokyo-01", "command": "API_KEY=sk-unvaultedplainsecret123456 REF=vault://generic/my-ref systemctl reload nginx"},
		},
		{
			Type:       "tool-result",
			ToolCallID: "tc_ok",
			ToolName:   "ssh_exec",
			Status:     "ok",
			Result:     map[string]any{"exitCode": 0, "stdout": "ok"},
		},
	}
	pb, _ := json.Marshal(parts)
	if _, err := h.st.AppendChatMessage(ctx, h.v, store.ChatMessageRecord{
		SessionID: sess.ID,
		Role:      "assistant",
		PlainText: "Done.",
		PartsJSON: string(pb),
	}); err != nil {
		t.Fatalf("AppendChatMessage: %v", err)
	}
	distilled, err := h.mgr.DistillWorkflowFromSession(ctx, workflow.DistillWorkflowRequest{
		SessionID: sess.ID,
		Name:      "Clean Distilled Audit",
		Locale:    "en-US",
	})
	if err != nil {
		t.Fatalf("DistillWorkflowFromSession: %v", err)
	}
	rawDist, _ := json.Marshal(distilled)
	if strings.Contains(string(rawDist), "must_not_distill") {
		t.Fatalf("SECURITY VIOLATION: rejected HITL command leaked into distilled workflow! %s", string(rawDist))
	}
	if strings.Contains(string(rawDist), "sk-unvaultedplainsecret123456") {
		t.Fatalf("SECURITY VIOLATION: ad-hoc plaintext secret leaked into distilled workflow! %s", string(rawDist))
	}
	if !strings.Contains(string(rawDist), "vault://generic/my-ref") {
		t.Fatalf("expected opaque vault:// reference to be preserved in distilled workflow: %s", string(rawDist))
	}
}
