package store

import (
	"context"
	"fmt"
	"testing"
	"time"
)

func TestWaitingChoiceActiveRetentionReconcileAndScheduleVaultScanner(t *testing.T) {
	st, v := openFlowTestStoreAndVault(t)
	ctx := context.Background()

	if _, err := st.UpsertFlowRun(ctx, v, FlowRunRecord{
		ID:        "run-choice-1",
		Slug:      "vps-onboarding",
		Status:    "waiting_choice",
		CreatedAt: time.Now().UTC().Add(-48 * time.Hour).Format(time.RFC3339Nano),
	}); err != nil {
		t.Fatalf("UpsertFlowRun waiting_choice: %v", err)
	}

	activeCnt, err := st.CountActiveFlowRuns(ctx)
	if err != nil || activeCnt != 1 {
		t.Fatalf("expected CountActiveFlowRuns=1 for waiting_choice, got %d err=%v", activeCnt, err)
	}

	base := time.Now().UTC().Add(-24 * time.Hour)
	for i := 0; i < 502; i++ {
		ts := base.Add(time.Duration(i) * time.Second).Format(time.RFC3339Nano)
		if _, err := st.UpsertFlowRun(ctx, nil, FlowRunRecord{
			ID:         fmt.Sprintf("choice-term-%04d", i),
			Slug:       "vps-onboarding",
			Status:     "succeeded",
			StartedAt:  ts,
			FinishedAt: ts,
			CreatedAt:  ts,
		}); err != nil {
			t.Fatalf("insert terminal run %d: %v", i, err)
		}
	}

	if _, err := st.PruneRetention(ctx); err != nil {
		t.Fatalf("PruneRetention: %v", err)
	}
	keptChoice, err := st.GetFlowRun(ctx, "run-choice-1")
	if err != nil || keptChoice.Status != "waiting_choice" {
		t.Fatalf("PruneRetention must preserve waiting_choice run, got %+v err=%v", keptChoice, err)
	}

	reconciled, err := st.ReconcileOrphanedFlowRuns(ctx)
	if err != nil || reconciled != 1 {
		t.Fatalf("expected ReconcileOrphanedFlowRuns to reconcile 1 waiting_choice run, got %d err=%v", reconciled, err)
	}
	afterReconcile, err := st.GetFlowRun(ctx, "run-choice-1")
	if err != nil || afterReconcile.Status != "failed" {
		t.Fatalf("expected waiting_choice reconciled to failed on restart, got %+v err=%v", afterReconcile, err)
	}

	schedRef := "vault://flow/sched_secret_99"
	if _, err := st.UpsertFlowSchedule(ctx, FlowScheduleRecord{
		ID:          "fls-vault-scan-1",
		Slug:        "vps-onboarding",
		Name:        "nightly-secret",
		CronExpr:    "0 4 * * *",
		Enabled:     true,
		BindingJSON: fmt.Sprintf(`{"mode":"static","hostIds":["h1"],"params":{"cfsm_api_secret":%q}}`, schedRef),
	}); err != nil {
		t.Fatalf("UpsertFlowSchedule: %v", err)
	}

	refs, err := st.FlowVaultRefScanner()(ctx)
	if err != nil {
		t.Fatalf("FlowVaultRefScanner: %v", err)
	}
	usages := refs[schedRef]
	if len(usages) == 0 || usages[0].OwnerType != "flow_schedule" {
		t.Fatalf("expected FlowVaultRefScanner to report flow_schedule usage for %q, got %+v", schedRef, usages)
	}
}
