package store

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestRestoreFromFileCorruptRollbackAndIntegrity(t *testing.T) {
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "routehelm.db")
	st, err := Open(dbPath)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer st.Close()

	ctx := context.Background()
	if err := st.UpsertHost(ctx, HostRecord{
		ID:       "live-host-1",
		Name:     "LiveHost",
		Host:     "1.2.3.4",
		Port:     22,
		Username: "root",
		CredRef:  "vault://ssh/test1",
	}); err != nil {
		t.Fatalf("UpsertHost: %v", err)
	}

	// Attempting RestoreFromFile with a corrupt file MUST fail and leave live DB open & intact!
	corruptPath := filepath.Join(dir, "corrupt.db")
	if err := os.WriteFile(corruptPath, []byte("not-a-valid-sqlite-database"), 0o600); err != nil {
		t.Fatalf("write corrupt file: %v", err)
	}
	if _, err := st.RestoreFromFile(ctx, corruptPath); err == nil {
		t.Fatalf("expected RestoreFromFile to fail on corrupt DB file")
	}
	if st.DB() == nil {
		t.Fatalf("Store.DB() became nil after failed RestoreFromFile!")
	}
	h, err := st.GetHost(ctx, "live-host-1")
	if err != nil || h.Name != "LiveHost" {
		t.Fatalf("expected original live host intact after failed restore, got %+v (%v)", h, err)
	}
}

func TestAtomicHITLAndSecretPromptClaimAndStartupReconcile(t *testing.T) {
	dir := t.TempDir()
	st, err := Open(filepath.Join(dir, "routehelm.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer st.Close()

	ctx := context.Background()
	sess, err := st.CreateChatSession(ctx, nil, ChatSessionRecord{Title: "Claim Test"})
	if err != nil {
		t.Fatalf("CreateChatSession: %v", err)
	}
	run, err := st.CreateAgentRun(ctx, nil, AgentRunRecord{
		ID:        "run_orphan_1",
		SessionID: sess.ID,
		Status:    "running",
	})
	if err != nil {
		t.Fatalf("CreateAgentRun: %v", err)
	}

	// 1. Concurrent ClaimHITLRequest -> strictly 1 winner across 10 goroutines
	futureExp := time.Now().UTC().Add(15 * time.Minute).Format(time.RFC3339)
	if _, err := st.UpsertHITLRequest(ctx, nil, AgentHITLRecord{
		ID:        "hitl_race_1",
		RunID:     run.ID,
		SessionID: sess.ID,
		Kind:      "ssh_exec",
		Status:    "pending",
		Summary:   "test",
		ExpiresAt: futureExp,
	}); err != nil {
		t.Fatalf("UpsertHITLRequest: %v", err)
	}
	var winners atomic.Int32
	var claimedErrs atomic.Int32
	var wg sync.WaitGroup
	for i := 0; i < 10; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, cerr := st.ClaimHITLRequest(ctx, "hitl_race_1", time.Now().UTC())
			if cerr == nil {
				winners.Add(1)
			} else if errors.Is(cerr, ErrHITLAlreadyClaimed) {
				claimedErrs.Add(1)
			}
		}()
	}
	wg.Wait()
	if winners.Load() != 1 || claimedErrs.Load() != 9 {
		t.Fatalf("expected 1 winner and 9 ErrHITLAlreadyClaimed, got winners=%d alreadyClaimed=%d", winners.Load(), claimedErrs.Load())
	}

	// 2. Expired HITL & SecretPrompt rejected by Claim
	pastExp := time.Now().UTC().Add(-5 * time.Minute).Format(time.RFC3339)
	if _, err := st.UpsertHITLRequest(ctx, nil, AgentHITLRecord{
		ID:        "hitl_expired_1",
		RunID:     run.ID,
		SessionID: sess.ID,
		Kind:      "ssh_exec",
		Status:    "pending",
		Summary:   "expired",
		ExpiresAt: pastExp,
	}); err != nil {
		t.Fatalf("UpsertHITLRequest expired: %v", err)
	}
	if _, err := st.ClaimHITLRequest(ctx, "hitl_expired_1", time.Now().UTC()); !errors.Is(err, ErrHITLAlreadyClaimed) {
		t.Fatalf("expected expired HITL claim rejected, got %v", err)
	}

	sp, err := st.CreateSecretPrompt(ctx, nil, AgentSecretPromptRecord{
		RunID:       run.ID,
		SessionID:   sess.ID,
		Kind:        "api_key",
		Status:      "awaiting_secret_input",
		Label:       "Expired Prompt",
		VaultPrefix: "vault://api/",
		ExpiresAt:   pastExp,
	})
	if err != nil {
		t.Fatalf("CreateSecretPrompt: %v", err)
	}
	if _, err := st.ClaimSecretPrompt(ctx, sp.ID, time.Now().UTC()); !errors.Is(err, ErrSecretPromptAlreadyClaimed) {
		t.Fatalf("expected expired SecretPrompt claim rejected, got %v", err)
	}

	// 3. ReconcileOrphanedAgentState marks orphaned run interrupted and expires overdue HITL/prompts
	reconciled, err := st.ReconcileOrphanedAgentState(ctx)
	if err != nil || reconciled < 1 {
		t.Fatalf("ReconcileOrphanedAgentState: count=%d err=%v", reconciled, err)
	}
	runAfter, err := st.GetAgentRun(ctx, run.ID)
	if err != nil || runAfter.Status != "interrupted" {
		t.Fatalf("expected reconciled run status=interrupted, got %+v (%v)", runAfter, err)
	}
	hitlExpAfter, _ := st.GetHITLRequest(ctx, "hitl_expired_1")
	if hitlExpAfter.Status != "expired" {
		t.Fatalf("expected overdue HITL marked expired, got %q", hitlExpAfter.Status)
	}
	spAfter, _ := st.GetSecretPrompt(ctx, sp.ID)
	if spAfter.Status != "expired" {
		t.Fatalf("expected overdue secret prompt marked expired, got %q", spAfter.Status)
	}

	// 4. Deleting session removes its agent_secret_prompts rows cleanly (FK cascade + cleanup)
	if err := st.DeleteChatSession(ctx, sess.ID); err != nil {
		t.Fatalf("DeleteChatSession: %v", err)
	}
	if _, err := st.GetSecretPrompt(ctx, sp.ID); !errors.Is(err, ErrSecretPromptNotFound) {
		t.Fatalf("expected secret prompt deleted with session, got err=%v", err)
	}
}
