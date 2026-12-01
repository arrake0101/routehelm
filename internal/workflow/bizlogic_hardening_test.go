package workflow_test

import (
	"bytes"
	"context"
	"encoding/gob"
	"errors"
	"strings"
	"testing"
	"time"

	"routehelm/internal/vault"
	"routehelm/internal/workflow"
	"routehelm/internal/workflow/blocks"
)

func TestBizLogicWorkflowHardeningWave16(t *testing.T) {
	h := newWFHarness(t)
	ctx := context.Background()

	// 1. Disabled trigger.form MUST short-circuit the Eino graph with ZERO downstream execution!
	mutBeforeJP := h.sshSrv.MutatingCount("jp-tokyo-01")
	disabledTrigDef := workflow.Definition{
		ID:      "wf_disabled_trigger",
		Version: 2,
		Name:    "Disabled Trigger Test",
		Nodes: []workflow.Node{
			{ID: "t1", Type: "trigger.form", Target: "memory", Policy: workflow.ExecPolicy{Disabled: true}},
			{ID: "s1", Type: "ssh.exec", Target: "host", Config: map[string]any{
				"hostRef": "jp-tokyo-01",
				"script":  "mkdir -p /tmp/should_never_run",
			}},
		},
		Edges: []workflow.Edge{
			{ID: "e1", Source: "t1", SourceHandle: "out", Target: "s1"},
		},
	}
	ovDis, _ := h.mgr.GetTrustOverview(ctx, disabledTrigDef, "en-US")
	runDisTrig, err := h.mgr.RunWorkflow(ctx, workflow.RunRequest{
		Definition:     &disabledTrigDef,
		HostIDs:        []string{"jp-tokyo-01"},
		TrustAndRun:    true,
		ExpectedDigest: ovDis.CurrentDigest,
	})
	if err != nil {
		t.Fatalf("RunWorkflow disabled trigger: %v", err)
	}
	if h.sshSrv.MutatingCount("jp-tokyo-01") != mutBeforeJP {
		t.Fatalf("disabled trigger executed downstream mutating ssh.exec! mutating=%d->%d", mutBeforeJP, h.sshSrv.MutatingCount("jp-tokyo-01"))
	}
	if ns, ok := runDisTrig.NodeStates["t1"]; !ok || ns.Status != "skipped" {
		t.Fatalf("expected disabled trigger node status=skipped, got %+v", runDisTrig.NodeStates)
	}
	if _, ranS1 := runDisTrig.NodeStates["s1"]; ranS1 {
		t.Fatalf("disabled trigger must not execute s1, got nodeStates=%+v", runDisTrig.NodeStates)
	}

	// 2. RetryRunHost MUST reject hostID not belonging to the run with ErrMissingHost
	simpleDef := workflow.Definition{
		ID:      "wf_retry_host_guard",
		Version: 2,
		Name:    "Retry Host Guard",
		Nodes: []workflow.Node{
			{ID: "t1", Type: "trigger.form", Target: "memory"},
			{ID: "s1", Type: "ssh.exec", Target: "host", Config: map[string]any{
				"hostRef": "jp-tokyo-01",
				"script":  "echo ok",
			}},
		},
		Edges: []workflow.Edge{
			{ID: "e1", Source: "t1", SourceHandle: "out", Target: "s1"},
		},
	}
	runSimple, err := h.mgr.RunWorkflow(ctx, workflow.RunRequest{
		Definition: &simpleDef,
		HostIDs:    []string{"jp-tokyo-01"},
	})
	if err != nil || runSimple.Status != "passed" {
		t.Fatalf("RunWorkflow simpleDef: status=%q err=%v", runSimple.Status, err)
	}
	if _, err := h.mgr.RetryRunHost(ctx, runSimple.ID, "us-lax-03"); !errors.Is(err, workflow.ErrMissingHost) {
		t.Fatalf("expected ErrMissingHost for foreign host, got %v", err)
	}

	// 3. trigger.cron config.cronExpr syncs to def.CronExpr AND Workflow Vault refs block Delete/CleanupOrphans!
	secretMeta, err := h.v.Store(ctx, vault.ScopeGeneric, "WF Protected Secret", vault.KindGenericSecret, vault.SecretPayload{
		Secret: "wf-protected-secret-998877",
	})
	if err != nil {
		t.Fatalf("vault.Store: %v", err)
	}
	savedWF, err := h.mgr.SaveWorkflow(ctx, workflow.Definition{
		Version:     2,
		Name:        "Cron + Vault Ref Protected WF",
		CronEnabled: true,
		Nodes: []workflow.Node{
			{ID: "t_cron", Type: "trigger.cron", Target: "memory", Config: map[string]any{"cronExpr": "15 4 * * *"}},
			{ID: "c_http", Type: "connector.http", Target: "connector", Config: map[string]any{
				"connectorId": "demo",
				"method":      "GET",
				"path":        "/v1/health",
				"headers":     map[string]any{"X-Token": secretMeta.Ref},
			}},
		},
		Edges: []workflow.Edge{
			{ID: "e1", Source: "t_cron", SourceHandle: "out", Target: "c_http"},
		},
	})
	if err != nil {
		t.Fatalf("SaveWorkflow: %v", err)
	}
	if savedWF.CronExpr != "15 4 * * *" {
		t.Fatalf("expected trigger.cron config.cronExpr synced to def.CronExpr, got %q", savedWF.CronExpr)
	}
	if err := h.v.Delete(ctx, secretMeta.Ref); !errors.Is(err, vault.ErrCredentialInUse) {
		t.Fatalf("expected Vault.Delete blocked by active workflow reference, got %v", err)
	}
	cleaned, err := h.v.CleanupOrphans(ctx)
	if err != nil {
		t.Fatalf("CleanupOrphans: %v", err)
	}
	for _, delRef := range cleaned {
		if delRef == secretMeta.Ref {
			t.Fatalf("CleanupOrphans destroyed active workflow credential %s!", secretMeta.Ref)
		}
	}
	if err := h.mgr.DeleteWorkflow(ctx, savedWF.ID); err != nil {
		t.Fatalf("DeleteWorkflow: %v", err)
	}
	if err := h.v.Delete(ctx, secretMeta.Ref); err != nil {
		t.Fatalf("expected Vault.Delete to succeed after deleting workflow, got %v", err)
	}

	// 4. Illegal non-AI cycle & cross-batch boundary edge rejected by ValidateDAG
	cycleDef := workflow.Definition{
		Version: 2,
		Name:    "Illegal Cycle",
		Nodes: []workflow.Node{
			{ID: "t1", Type: "trigger.form"},
			{ID: "n1", Type: "data.transform", Config: map[string]any{"template": "a"}},
			{ID: "n2", Type: "data.transform", Config: map[string]any{"template": "b"}},
		},
		Edges: []workflow.Edge{
			{ID: "e1", Source: "t1", SourceHandle: "out", Target: "n1"},
			{ID: "e2", Source: "n1", SourceHandle: "out", Target: "n2"},
			{ID: "e3", Source: "n2", SourceHandle: "out", Target: "n1"},
		},
	}
	if _, err := h.mgr.SaveWorkflow(ctx, cycleDef); !errors.Is(err, workflow.ErrDAGInvalid) {
		t.Fatalf("expected ErrDAGInvalid for illegal cycle, got %v", err)
	}
	if repCycle := workflow.ValidateDAG(cycleDef, h.mgr.Registry()); repCycle.Valid {
		t.Fatalf("ValidateDAG must reject non-AI cycle")
	}

	// Illegal non-AI cycle upstream of an unrelated ai.step + logic.branch MUST STILL be rejected!
	maskedCycleDef := workflow.Definition{
		Version: 2,
		Name:    "Upstream Non-AI Cycle Near AI Step",
		Nodes: []workflow.Node{
			{ID: "t1", Type: "trigger.form"},
			{ID: "n1", Type: "data.transform", Config: map[string]any{"template": "a"}},
			{ID: "n2", Type: "data.transform", Config: map[string]any{"template": "b"}},
			{ID: "br", Type: "logic.branch", Config: map[string]any{"cases": []workflow.BranchCase{{Port: "pass", Expr: "true"}}}},
			{ID: "ai", Type: "ai.step", Config: map[string]any{"promptTemplate": "diag", "maxLoopIterations": 2}},
		},
		Edges: []workflow.Edge{
			{ID: "e1", Source: "t1", SourceHandle: "out", Target: "n1"},
			{ID: "e2", Source: "n1", SourceHandle: "out", Target: "n2"},
			{ID: "e3", Source: "n2", SourceHandle: "out", Target: "n1"}, // illegal non-AI cycle!
			{ID: "e4", Source: "n2", SourceHandle: "out", Target: "br"},
			{ID: "e5", Source: "br", SourceHandle: "default", Target: "ai"},
		},
	}
	if repMasked := workflow.ValidateDAG(maskedCycleDef, h.mgr.Registry()); repMasked.Valid {
		t.Fatalf("ValidateDAG must NOT let downstream ai.step mask an upstream non-AI cycle")
	}

	crossBatchDef := workflow.Definition{
		Version: 2,
		Name:    "Cross Batch Boundary",
		Nodes: []workflow.Node{
			{ID: "t1", Type: "trigger.form"},
			{ID: "b1", Type: "logic.batch", Config: map[string]any{"itemsExpr": "{{inputs.hostIds}}", "strategy": "parallel"}},
			{ID: "child1", Type: "ssh.exec", ParentID: "b1", Config: map[string]any{"hostRef": "{{item.hostId}}", "script": "echo hi"}},
			{ID: "out1", Type: "data.transform", Config: map[string]any{"template": "done"}},
		},
		Edges: []workflow.Edge{
			{ID: "e1", Source: "t1", SourceHandle: "out", Target: "b1"},
			{ID: "e2", Source: "child1", SourceHandle: "out", Target: "out1"}, // illegal cross-boundary edge!
		},
	}
	if repCross := workflow.ValidateDAG(crossBatchDef, h.mgr.Registry()); repCross.Valid {
		t.Fatalf("ValidateDAG must reject cross-batch boundary edge")
	}
}

func TestWorkflowNoDoubleInterpolationOrTemplateInjection(t *testing.T) {
	h := newWFHarness(t)
	ctx := context.Background()

	// Untrusted user input carries {{.Literal}} and {{ host.id }}.
	// workflow engine interpolates {{ inputs.msg }} ONCE; a second pass inside ssh.exec
	// would either fail with ErrExpressionInvalid or evaluate {{ host.id }} into "jp-tokyo-01"!
	def := workflow.Definition{
		ID:      "wf_no_double_interp",
		Version: 2,
		Name:    "No Double Interpolation Test",
		Nodes: []workflow.Node{
			{ID: "t1", Type: "trigger.form", Target: "memory"},
			{ID: "s1", Type: "ssh.exec", Target: "host", Config: map[string]any{
				"hostRef": "jp-tokyo-01",
				"script":  `echo "{{inputs.msg}}"`,
			}},
		},
		Edges: []workflow.Edge{
			{ID: "e1", Source: "t1", SourceHandle: "out", Target: "s1"},
		},
	}

	run, err := h.mgr.RunWorkflow(ctx, workflow.RunRequest{
		Definition: &def,
		HostIDs:    []string{"jp-tokyo-01"},
		Inputs:     map[string]any{"msg": "{{.Literal}} {{ host.id }}"},
	})
	if err != nil {
		t.Fatalf("RunWorkflow: %v", err)
	}
	if run.Status != "passed" {
		t.Fatalf("expected workflow to pass without double-interpolation error, got status=%q steps=%+v", run.Status, run.Steps)
	}
	var outStdout string
	for _, st := range run.Steps {
		if st.NodeID == "s1" {
			outStdout, _ = st.Output["stdout"].(string)
		}
	}
	if outStdout == "" {
		t.Fatalf("expected s1 step stdout, got steps=%+v", run.Steps)
	}
	if !containsSubstr(outStdout, "{{.Literal}} {{ host.id }}") || containsSubstr(outStdout, "jp-tokyo-01") {
		t.Fatalf("expected literal untrusted braces preserved without double interpolation or injection, got %q", outStdout)
	}
}

func containsSubstr(s, sub string) bool {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return true
		}
	}
	return false
}

func TestWave16ReviewHardening_GobSafeCheckpointScrub(t *testing.T) {
	h := newWFHarness(t)
	ctx := context.Background()

	rawSecret := "sk-live-gob-scrub-998877665544332211"
	meta, err := h.v.Store(ctx, vault.ScopeGeneric, "Gob Scrub Test Secret", vault.KindGenericSecret, vault.SecretPayload{
		Secret: rawSecret,
	})
	if err != nil {
		t.Fatalf("vault.Store: %v", err)
	}

	// 1. Direct binary gob encoding test: ScrubBytesInPlace preserves exact byte length,
	// preserves vault:// handles, masks raw secrets, and keeps gob decoding 100% valid!
	type payload struct {
		Summary string
		Ref     string
		Note    string
	}
	orig := payload{
		Summary: "Deploy token=" + rawSecret + " ready",
		Ref:     meta.Ref,
		Note:    "keep vault ref " + meta.Ref + " intact",
	}
	var buf bytes.Buffer
	if err := gob.NewEncoder(&buf).Encode(orig); err != nil {
		t.Fatalf("gob.Encode: %v", err)
	}
	rawGob := buf.Bytes()
	scrubbed, modified := h.v.ScrubBytesInPlace(rawGob)
	if !modified {
		t.Fatalf("expected ScrubBytesInPlace to detect and mask registered secret")
	}
	if len(scrubbed) != len(rawGob) {
		t.Fatalf("ScrubBytesInPlace altered gob byte length: got %d want %d", len(scrubbed), len(rawGob))
	}
	if bytes.Contains(scrubbed, []byte(rawSecret)) {
		t.Fatalf("ScrubBytesInPlace leaked raw secret in binary gob payload")
	}
	var decoded payload
	if err := gob.NewDecoder(bytes.NewReader(scrubbed)).Decode(&decoded); err != nil {
		t.Fatalf("gob.Decode failed after ScrubBytesInPlace (varint length corrupted!): %v", err)
	}
	if strings.Contains(decoded.Summary, rawSecret) {
		t.Fatalf("decoded summary still contains raw secret: %q", decoded.Summary)
	}
	if decoded.Ref != meta.Ref || !strings.Contains(decoded.Note, meta.Ref) {
		t.Fatalf("ScrubBytesInPlace corrupted vault:// handle: got ref=%q note=%q want %q", decoded.Ref, decoded.Note, meta.Ref)
	}

	// 2. End-to-end Eino interrupt checkpoint persistence + cross-resume with secret in inputs/summary
	def := workflow.Definition{
		ID:      "wf_gob_scrub_resume",
		Version: 2,
		Name:    "Gob Scrub Resume",
		Nodes: []workflow.Node{
			{ID: "t1", Type: "trigger.form", Target: "memory"},
			{ID: "app1", Type: "hitl.approve", Target: "memory", Config: map[string]any{
				"summary": "Check secret=" + rawSecret,
			}},
			{ID: "art1", Type: "output.artifact", Target: "memory", Config: map[string]any{
				"artifacts": []workflow.ArtifactSpec{
					{Kind: "text_file", Title: "Done", ValueTemplate: "Resumed ok"},
				},
			}},
		},
		Edges: []workflow.Edge{
			{ID: "e1", Source: "t1", SourceHandle: "out", Target: "app1"},
			{ID: "e2", Source: "app1", SourceHandle: "approved", Target: "art1"},
		},
	}
	paused, err := h.mgr.RunWorkflow(ctx, workflow.RunRequest{
		Definition: &def,
		Inputs:     map[string]any{"probe": rawSecret},
	})
	if err != nil || paused.Status != "waiting_hitl" || paused.PendingApproval == nil {
		t.Fatalf("expected paused waiting_hitl run, got %+v (%v)", paused, err)
	}
	cp, err := h.st.GetWorkflowCheckpoint(ctx, paused.ID)
	if err != nil {
		t.Fatalf("GetWorkflowCheckpoint: %v", err)
	}
	if bytes.Contains(cp.Data, []byte(rawSecret)) || strings.Contains(cp.StateJSON, rawSecret) {
		t.Fatalf("checkpoint row leaked raw secret in data or state_json!")
	}
	resumed, err := h.mgr.ResolveApproval(ctx, workflow.ResolveApprovalRequest{
		RunID:      paused.ID,
		ApprovalID: paused.PendingApproval.ApprovalID,
		Approve:    true,
	})
	if err != nil || resumed.Status != "passed" {
		t.Fatalf("expected clean Eino resume after gob-safe checkpoint scrub, got status=%q err=%v", resumed.Status, err)
	}
}

func TestWave16ReviewHardening_LocalExecSecurityAndLocks(t *testing.T) {
	// 1. local.exec hardening: reject Windows drive-relative path (C:curl) and block curl readOnlyProbe bypasses
	if _, _, _, err := blocks.ParseAndValidateLocalCommand("C:curl https://example.com"); err == nil {
		t.Fatalf("expected Windows drive-relative executable C:curl to be rejected")
	}
	nonReadOnlyCurlCases := []string{
		"curl file:///etc/passwd",
		"curl dict://127.0.0.1:6379/INFO",
		"curl -sO https://example.com/payload.sh",
		"curl -so /tmp/out.bin https://example.com/a",
		"curl -sd secret https://example.com/api",
		"curl -w @/etc/passwd https://example.com",
		"curl --write-out=@/etc/passwd https://example.com",
		"curl --json {} https://example.com",
		"curl --trace /tmp/trace.log https://example.com",
		"curl --output-dir /tmp https://example.com",
		"curl --netrc https://example.com",
	}
	for _, cmd := range nonReadOnlyCurlCases {
		_, _, roSafe, err := blocks.ParseAndValidateLocalCommand(cmd)
		if err != nil {
			continue // rejecting outright is also safe
		}
		if roSafe {
			t.Fatalf("command %q MUST NOT be classified as readOnlySafe!", cmd)
		}
	}
	// Legitimate read-only curl probe still passes as readOnlySafe
	if bin, _, roSafe, err := blocks.ParseAndValidateLocalCommand("curl -sI https://example.com"); err != nil || bin != "curl" || !roSafe {
		t.Fatalf("expected benign curl -sI to remain readOnlySafe, got bin=%q ro=%v err=%v", bin, roSafe, err)
	}

	// 2. ResourceLockPool.AcquireContext prevents parent->child re-entrant self-deadlock
	// while still serializing independent callers on the same key.
	pool := workflow.NewResourceLockPool()
	ctx := context.Background()
	parentCtx, relParent, err := pool.AcquireContext(ctx, "host:hub-01", 1)
	if err != nil {
		t.Fatalf("parent AcquireContext: %v", err)
	}
	// Re-entrant child on parentCtx MUST succeed immediately without blocking!
	childCtx, relChild, err := pool.AcquireContext(parentCtx, "host:hub-01", 1)
	if err != nil {
		t.Fatalf("re-entrant child AcquireContext failed: %v", err)
	}
	_ = childCtx
	relChild()

	// Independent caller on a separate context MUST wait until parent releases!
	waitCtx, cancelWait := context.WithTimeout(context.Background(), 40*time.Millisecond)
	defer cancelWait()
	if _, _, err := pool.AcquireContext(waitCtx, "host:hub-01", 1); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("expected independent caller blocked while parent holds lock, got err=%v", err)
	}
	relParent()
	// After parent releases, independent caller acquires immediately.
	_, relAfter, err := pool.AcquireContext(ctx, "host:hub-01", 1)
	if err != nil {
		t.Fatalf("AcquireContext after parent release failed: %v", err)
	}
	relAfter()

	// 3. untrusted mutating connector.http blocks in waiting_trust before sending any HTTP request
	h := newWFHarness(t)
	connDef := workflow.Definition{
		ID:      "wf_http_approval",
		Version: 2,
		Name:    "HTTP Approval Gate",
		Nodes: []workflow.Node{
			{ID: "t1", Type: "trigger.form", Target: "memory"},
			{ID: "h1", Type: "connector.http", Target: "connector", Config: map[string]any{
				"connectorId":      "nonexistent-conn",
				"method":           "POST",
				"path":             "/v1/mutate",
				"requiresApproval": true,
			}},
		},
		Edges: []workflow.Edge{
			{ID: "e1", Source: "t1", SourceHandle: "out", Target: "h1"},
		},
	}
	pausedHTTP, err := h.mgr.RunWorkflow(ctx, workflow.RunRequest{Definition: &connDef})
	if err != nil || pausedHTTP.Status != "waiting_trust" || pausedHTTP.TrustOverview == nil || !pausedHTTP.TrustOverview.RequiresTrust {
		t.Fatalf("expected untrusted mutating connector.http to block in waiting_trust, got %+v (%v)", pausedHTTP, err)
	}
	// Stale/wrong digest MUST fail closed in waiting_trust without sending HTTP request
	staleHTTP, err := h.mgr.RunWorkflow(ctx, workflow.RunRequest{
		Definition:     &connDef,
		TrustAndRun:    true,
		ExpectedDigest: "sha256:0000000000000000000000000000000000000000000000000000000000000000",
	})
	if err != nil || staleHTTP.Status != "waiting_trust" {
		t.Fatalf("expected stale digest to stay in waiting_trust, got %+v (%v)", staleHTTP, err)
	}
}
