package store

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"routehelm/internal/vault"
)

func openFlowTestStoreAndVault(t *testing.T) (*Store, *vault.Vault) {
	t.Helper()
	dir := t.TempDir()
	st, err := Open(filepath.Join(dir, "routehelm.db"))
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	v, err := vault.OpenWithKey(st.DB(), []byte("0123456789abcdef0123456789abcdef"))
	if err != nil {
		t.Fatalf("vault.OpenWithKey: %v", err)
	}
	return st, v
}

func TestMigrationV15TablesIndexesAndFlowCRUD(t *testing.T) {
	st, v := openFlowTestStoreAndVault(t)
	ctx := context.Background()

	// Verify schema version >= 15 and required tables/indexes exist
	var maxVer int
	if err := st.DB().QueryRowContext(ctx, `SELECT MAX(version) FROM schema_migrations`).Scan(&maxVer); err != nil {
		t.Fatalf("query schema_migrations: %v", err)
	}
	if maxVer < 15 {
		t.Fatalf("expected schema migration >= 15, got %d", maxVer)
	}
	for _, tbl := range []string{"flow_bindings", "flow_schedules", "flow_trust", "flow_runs", "flow_run_steps"} {
		var name string
		if err := st.DB().QueryRowContext(ctx, `SELECT name FROM sqlite_master WHERE type='table' AND name=?`, tbl).Scan(&name); err != nil {
			t.Fatalf("expected table %s: %v", tbl, err)
		}
	}
	for _, idx := range []string{"idx_flow_run_steps_run_host_step", "idx_flow_run_steps_backfill", "idx_flow_runs_slug_created"} {
		var name string
		if err := st.DB().QueryRowContext(ctx, `SELECT name FROM sqlite_master WHERE type='index' AND name=?`, idx).Scan(&name); err != nil {
			t.Fatalf("expected index %s: %v", idx, err)
		}
	}

	// Store a Flow-scoped Vault secret & verify vault://flow/... handle validation + scrubbing behavior
	secretVal := "cfsm-super-secret-value-998877"
	meta, err := v.Store(ctx, vault.ScopeFlow, "CFSM API Secret", vault.KindFlowSecret, vault.SecretPayload{
		Secret: secretVal,
	})
	if err != nil {
		t.Fatalf("vault.Store flow scope: %v", err)
	}
	flowRef := meta.Ref
	if !strings.HasPrefix(flowRef, "vault://flow/") || !vault.IsAnyVaultRef(flowRef) {
		t.Fatalf("invalid flow vault ref: %q", flowRef)
	}
	scrubbedSample := v.ScrubText("keep " + flowRef + " hide " + secretVal)
	if !strings.Contains(scrubbedSample, flowRef) || strings.Contains(scrubbedSample, secretVal) {
		t.Fatalf("ScrubText must preserve %q while scrubbing plaintext: got %q", flowRef, scrubbedSample)
	}

	// 1. FlowBinding CRUD + secret scrubbing in params_json
	binding, err := st.UpsertFlowBinding(ctx, v, FlowBindingRecord{
		Slug:        "vps-proxy-suite",
		Mode:        "static",
		HostIDsJSON: `["h1","h2"]`,
		ParamsJSON:  fmt.Sprintf(`{"apiSecretRef":%q,"leaked":%q}`, flowRef, secretVal),
		CanaryFirst: true,
	})
	if err != nil {
		t.Fatalf("UpsertFlowBinding: %v", err)
	}
	if strings.Contains(binding.ParamsJSON, secretVal) {
		t.Fatalf("flow binding params_json leaked plaintext secret: %s", binding.ParamsJSON)
	}
	if !strings.Contains(binding.ParamsJSON, flowRef) {
		t.Fatalf("flow binding params_json must preserve vault ref %q: %s", flowRef, binding.ParamsJSON)
	}
	gotBinding, err := st.GetFlowBinding(ctx, "vps-proxy-suite")
	if err != nil || !gotBinding.CanaryFirst || gotBinding.HostIDsJSON != `["h1","h2"]` {
		t.Fatalf("GetFlowBinding mismatch: %+v err=%v", gotBinding, err)
	}

	// 2. FlowSchedule CRUD
	sched, err := st.UpsertFlowSchedule(ctx, FlowScheduleRecord{
		ID:       "sched-daily-check",
		Slug:     "vps-proxy-suite",
		Name:     "Daily Check",
		CronExpr: "0 4 * * *",
		Enabled:  true,
	})
	if err != nil {
		t.Fatalf("UpsertFlowSchedule: %v", err)
	}
	sched.LastRunAt = "2026-12-01T04:00:00Z"
	sched.NextRunAt = "2026-12-02T04:00:00Z"
	if _, err := st.UpsertFlowSchedule(ctx, sched); err != nil {
		t.Fatalf("UpsertFlowSchedule update: %v", err)
	}
	scheds, err := st.ListFlowSchedules(ctx, "vps-proxy-suite")
	if err != nil || len(scheds) != 1 || scheds[0].NextRunAt != "2026-12-02T04:00:00Z" {
		t.Fatalf("ListFlowSchedules mismatch: %+v err=%v", scheds, err)
	}

	// 3. FlowTrust CRUD
	if _, err := st.UpsertFlowTrust(ctx, FlowTrustRecord{
		Slug:                "vps-proxy-suite",
		CodeDigest:          "sha256:abcdef123456",
		TrustedSnapshotJSON: `{"files":{"flow.yaml":"abc"}}`,
	}); err != nil {
		t.Fatalf("UpsertFlowTrust: %v", err)
	}
	trust, err := st.GetFlowTrust(ctx, "vps-proxy-suite")
	if err != nil || trust.CodeDigest != "sha256:abcdef123456" {
		t.Fatalf("GetFlowTrust mismatch: %+v err=%v", trust, err)
	}

	// 4. FlowRun + FlowRunStep CRUD + O(1) backfill + Vault Ref Scanner
	run1, err := st.UpsertFlowRun(ctx, v, FlowRunRecord{
		ID:            "frun-1",
		Slug:          "vps-proxy-suite",
		FlowName:      "VPS Proxy Suite",
		TriggerSource: "manual",
		Status:        "succeeded",
		CodeDigest:    "sha256:abcdef123456",
		HostIDsJSON:   `["h1"]`,
	})
	if err != nil {
		t.Fatalf("UpsertFlowRun run1: %v", err)
	}
	step1, err := st.InsertFlowRunStep(ctx, v, FlowRunStepRecord{
		RunID:           run1.ID,
		Slug:            "vps-proxy-suite",
		HostID:          "h1",
		StepID:          "install_singbox",
		StepIndex:       0,
		Kind:            "script",
		Status:          "succeeded",
		Summary:         "installed with secret " + secretVal,
		OutputJSON:      `{"vless_port":443,"public_key":"pk1"}`,
		SecretsRefsJSON: fmt.Sprintf(`{"vless_uuid":%q}`, flowRef),
		LogText:         "stdout leaked " + secretVal,
	})
	if err != nil {
		t.Fatalf("InsertFlowRunStep step1: %v", err)
	}
	if strings.Contains(step1.Summary, secretVal) || strings.Contains(step1.LogText, secretVal) {
		t.Fatalf("InsertFlowRunStep leaked plaintext secret: summary=%q log=%q", step1.Summary, step1.LogText)
	}

	// Second run: step succeeds with newer output, plus a third failed attempt that MUST NOT shadow backfill
	_, err = st.UpsertFlowRun(ctx, v, FlowRunRecord{
		ID:     "frun-2",
		Slug:   "vps-proxy-suite",
		Status: "succeeded",
	})
	if err != nil {
		t.Fatalf("UpsertFlowRun run2: %v", err)
	}
	step2, err := st.InsertFlowRunStep(ctx, v, FlowRunStepRecord{
		RunID:           "frun-2",
		Slug:            "vps-proxy-suite",
		HostID:          "h1",
		StepID:          "install_singbox",
		StepIndex:       0,
		Kind:            "script",
		Status:          "succeeded",
		OutputJSON:      `{"vless_port":8443,"public_key":"pk2"}`,
		SecretsRefsJSON: fmt.Sprintf(`{"vless_uuid":%q}`, flowRef),
	})
	if err != nil {
		t.Fatalf("InsertFlowRunStep step2: %v", err)
	}
	_, err = st.InsertFlowRunStep(ctx, v, FlowRunStepRecord{
		RunID:      "frun-2",
		Slug:       "vps-proxy-suite",
		HostID:     "h1",
		StepID:     "install_singbox",
		StepIndex:  0,
		Kind:       "script",
		Status:     "failed",
		OutputJSON: `{"vless_port":9999}`,
	})
	if err != nil {
		t.Fatalf("InsertFlowRunStep failed step: %v", err)
	}
	_, err = st.InsertFlowRunStep(ctx, v, FlowRunStepRecord{
		RunID:      "frun-2",
		Slug:       "vps-proxy-suite",
		HostID:     "h1",
		StepID:     "install_cfsm",
		StepIndex:  1,
		Kind:       "script",
		Status:     "succeeded",
		OutputJSON: `{"agent_service":"cfsm-agent"}`,
	})
	if err != nil {
		t.Fatalf("InsertFlowRunStep cfsm: %v", err)
	}

	// O(1) single-step backfill MUST pick step2 (latest succeeded), ignoring newer failed attempt!
	latest, err := st.GetLatestSucceededFlowStep(ctx, "vps-proxy-suite", "h1", "install_singbox")
	if err != nil {
		t.Fatalf("GetLatestSucceededFlowStep: %v", err)
	}
	if latest.ID != step2.ID || !strings.Contains(latest.OutputJSON, "8443") {
		t.Fatalf("expected step2 (id=%d), got %+v", step2.ID, latest)
	}

	allLatest, err := st.GetLatestSucceededFlowStepsForHost(ctx, "vps-proxy-suite", "h1")
	if err != nil {
		t.Fatalf("GetLatestSucceededFlowStepsForHost: %v", err)
	}
	if len(allLatest) != 2 || allLatest["install_singbox"].ID != step2.ID || allLatest["install_cfsm"].OutputJSON == "" {
		t.Fatalf("GetLatestSucceededFlowStepsForHost mismatch: %+v", allLatest)
	}

	// Vault Ref Scanner must find vault://flow/... in both flow_bindings and flow_run_steps
	refs, err := st.FlowVaultRefScanner()(ctx)
	if err != nil {
		t.Fatalf("FlowVaultRefScanner: %v", err)
	}
	usages := refs[flowRef]
	if len(usages) < 2 {
		t.Fatalf("expected >=2 vault ref usages for %q, got %+v", flowRef, usages)
	}

	// DeleteFlowTrust / DeleteFlowSchedule / DeleteFlowBinding cleanup
	if err := st.DeleteFlowSchedule(ctx, sched.ID); err != nil {
		t.Fatalf("DeleteFlowSchedule: %v", err)
	}
	if err := st.DeleteFlowTrust(ctx, "vps-proxy-suite"); err != nil {
		t.Fatalf("DeleteFlowTrust: %v", err)
	}
	if _, err := st.GetFlowTrust(ctx, "vps-proxy-suite"); !errors.Is(err, ErrFlowTrustNotFound) {
		t.Fatalf("expected ErrFlowTrustNotFound, got %v", err)
	}
	if err := st.DeleteFlowBinding(ctx, "vps-proxy-suite"); err != nil {
		t.Fatalf("DeleteFlowBinding: %v", err)
	}
}

func TestReconcileOrphanedFlowRunsAndPruneRetention(t *testing.T) {
	st, v := openFlowTestStoreAndVault(t)
	ctx := context.Background()

	// Insert active + terminal runs to verify startup orphan reconciliation
	for _, r := range []FlowRunRecord{
		{ID: "run-active-1", Slug: "demo", Status: "running"},
		{ID: "run-canary-1", Slug: "demo", Status: "waiting_canary"},
		{ID: "run-done-1", Slug: "demo", Status: "succeeded"},
	} {
		if _, err := st.UpsertFlowRun(ctx, v, r); err != nil {
			t.Fatalf("UpsertFlowRun %s: %v", r.ID, err)
		}
	}
	reconciled, err := st.ReconcileOrphanedFlowRuns(ctx)
	if err != nil || reconciled != 2 {
		t.Fatalf("expected 2 reconciled runs, got %d err=%v", reconciled, err)
	}
	rActive, err := st.GetFlowRun(ctx, "run-active-1")
	if err != nil || rActive.Status != "failed" || rActive.ErrorMessage == "" {
		t.Fatalf("expected run-active-1 reconciled to failed, got %+v err=%v", rActive, err)
	}
	rDone, err := st.GetFlowRun(ctx, "run-done-1")
	if err != nil || rDone.Status != "succeeded" {
		t.Fatalf("succeeded run must remain succeeded: %+v", rDone)
	}

	// Retention pruning: insert 505 old terminal runs + 1 brand-new running run; PruneRetention caps terminal runs at 500
	// and cascades flow_run_steps while preserving the active run!
	base := time.Now().UTC().Add(-24 * time.Hour)
	for i := 0; i < 505; i++ {
		id := fmt.Sprintf("term-%04d", i)
		ts := base.Add(time.Duration(i) * time.Second).Format(time.RFC3339Nano)
		if _, err := st.UpsertFlowRun(ctx, nil, FlowRunRecord{
			ID:         id,
			Slug:       "prune-slug",
			Status:     "succeeded",
			StartedAt:  ts,
			FinishedAt: ts,
			CreatedAt:  ts,
		}); err != nil {
			t.Fatalf("insert terminal run %d: %v", i, err)
		}
		if i < 3 {
			if _, err := st.InsertFlowRunStep(ctx, nil, FlowRunStepRecord{
				RunID:  id,
				Slug:   "prune-slug",
				HostID: "h1",
				StepID: "s1",
				Status: "succeeded",
			}); err != nil {
				t.Fatalf("insert step for %s: %v", id, err)
			}
		}
	}
	if _, err := st.UpsertFlowRun(ctx, nil, FlowRunRecord{
		ID:     "keep-running",
		Slug:   "prune-slug",
		Status: "running",
	}); err != nil {
		t.Fatalf("insert keep-running: %v", err)
	}

	pruneRes, err := st.PruneRetention(ctx)
	if err != nil {
		t.Fatalf("PruneRetention: %v", err)
	}
	if pruneRes.FlowRunsDeleted < 5 {
		t.Fatalf("expected >=5 pruned terminal flow_runs, got %+v", pruneRes)
	}
	// Active run MUST still exist
	if _, err := st.GetFlowRun(ctx, "keep-running"); err != nil {
		t.Fatalf("PruneRetention must NOT delete running flow_run: %v", err)
	}
	// Oldest run's steps must have been cascade-deleted
	steps, err := st.ListFlowRunSteps(ctx, "term-0000", "")
	if err != nil {
		t.Fatalf("ListFlowRunSteps term-0000: %v", err)
	}
	if len(steps) != 0 {
		t.Fatalf("expected cascade delete of pruned run steps, found %d", len(steps))
	}
}

func TestMigrationV16FlowTrustProvenanceAndTrustMode(t *testing.T) {
	st, _ := openFlowTestStoreAndVault(t)
	ctx := context.Background()

	var maxVer int
	if err := st.DB().QueryRowContext(ctx, `SELECT MAX(version) FROM schema_migrations`).Scan(&maxVer); err != nil {
		t.Fatalf("query schema_migrations: %v", err)
	}
	if maxVer < 16 {
		t.Fatalf("expected schema migration >= 16, got %d", maxVer)
	}

	// 1. Imported zip marks import_reviewed=false, code_digest='', trust_mode='digest'
	falseVal := false
	if err := st.RecordFlowAppWrite(ctx, "imported-flow", "sha256:imp1", "imported", &falseVal); err != nil {
		t.Fatalf("RecordFlowAppWrite import: %v", err)
	}
	rec, err := st.GetFlowTrust(ctx, "imported-flow")
	if err != nil {
		t.Fatalf("GetFlowTrust imported-flow: %v", err)
	}
	if rec.ImportReviewed || rec.CodeDigest != "" || rec.TrustMode != "digest" || rec.LastAppDigest != "sha256:imp1" || rec.LastAppActor != "imported" {
		t.Fatalf("unexpected imported trust row: %+v", rec)
	}

	// 2. Agent editing an imported flow MUST NOT clear sticky import_reviewed=false
	if err := st.RecordFlowAppWrite(ctx, "imported-flow", "sha256:imp2", "agent", nil); err != nil {
		t.Fatalf("RecordFlowAppWrite agent: %v", err)
	}
	rec, err = st.GetFlowTrust(ctx, "imported-flow")
	if err != nil {
		t.Fatalf("GetFlowTrust after agent edit: %v", err)
	}
	if rec.ImportReviewed || rec.LastAppDigest != "sha256:imp2" || rec.LastAppActor != "agent" {
		t.Fatalf("sticky import_reviewed must survive agent write: %+v", rec)
	}

	// 3. Defense-in-depth: agent_* UpsertFlowTrust cannot flip import_reviewed=false to true
	rec, err = st.UpsertFlowTrust(ctx, FlowTrustRecord{
		Slug:       "imported-flow",
		CodeDigest: "sha256:imp2",
		TrustedBy:  "agent_managed",
	})
	if err != nil {
		t.Fatalf("UpsertFlowTrust agent_managed: %v", err)
	}
	if rec.ImportReviewed {
		t.Fatalf("agent_managed UpsertFlowTrust must NOT flip import_reviewed to true: %+v", rec)
	}

	// 4. Explicit human TrustFlow ("user") flips import_reviewed=true
	rec, err = st.UpsertFlowTrust(ctx, FlowTrustRecord{
		Slug:                "imported-flow",
		CodeDigest:          "sha256:imp2",
		TrustedBy:           "user",
		TrustedSnapshotJSON: `{"files":{"flow.yaml":"ok"}}`,
	})
	if err != nil {
		t.Fatalf("UpsertFlowTrust user: %v", err)
	}
	if !rec.ImportReviewed || rec.TrustedBy != "user" || rec.CodeDigest != "sha256:imp2" {
		t.Fatalf("explicit human trust must set import_reviewed=true: %+v", rec)
	}

	// 5. SetFlowTrustMode toggles agent_managed & rejects invalid values
	if _, err := st.SetFlowTrustMode(ctx, "imported-flow", "bogus"); err == nil {
		t.Fatalf("expected error on invalid trust mode")
	}
	rec, err = st.SetFlowTrustMode(ctx, "imported-flow", "agent_managed")
	if err != nil || rec.TrustMode != "agent_managed" {
		t.Fatalf("SetFlowTrustMode agent_managed failed: %+v err=%v", rec, err)
	}

	// Subsequent UpsertFlowTrust with empty TrustMode preserves agent_managed
	rec, err = st.UpsertFlowTrust(ctx, FlowTrustRecord{
		Slug:       "imported-flow",
		CodeDigest: "sha256:imp3",
		TrustedBy:  "user_edit",
	})
	if err != nil || rec.TrustMode != "agent_managed" || rec.TrustedBy != "user_edit" {
		t.Fatalf("UpsertFlowTrust with empty TrustMode must preserve agent_managed: %+v err=%v", rec, err)
	}

	// 6. Overwrite import resets code_digest='', trust_mode='digest', import_reviewed=false
	if err := st.RecordFlowAppWrite(ctx, "imported-flow", "sha256:imp4", "imported", &falseVal); err != nil {
		t.Fatalf("RecordFlowAppWrite overwrite import: %v", err)
	}
	rec, err = st.GetFlowTrust(ctx, "imported-flow")
	if err != nil {
		t.Fatalf("GetFlowTrust after overwrite import: %v", err)
	}
	if rec.ImportReviewed || rec.CodeDigest != "" || rec.TrustMode != "digest" {
		t.Fatalf("overwrite import must reset trust state: %+v", rec)
	}

	// 7. ListFlowTrusts returns all extended fields
	all, err := st.ListFlowTrusts(ctx)
	if err != nil || len(all) != 1 || all[0].LastAppDigest != "sha256:imp4" {
		t.Fatalf("ListFlowTrusts mismatch: %+v err=%v", all, err)
	}
}
