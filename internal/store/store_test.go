package store

import (
	"context"
	"path/filepath"
	"sync"
	"testing"

	"routehelm/internal/vault"
)

func TestStoreMigrationsAndForeignKeys(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "routehelm.db")

	st, err := Open(dbPath)
	if err != nil {
		t.Fatalf("Open store: %v", err)
	}
	defer st.Close()

	// Verify WAL mode and foreign_keys=ON
	var journalMode string
	if err := st.DB().QueryRow(`PRAGMA journal_mode;`).Scan(&journalMode); err != nil {
		t.Fatalf("query journal_mode: %v", err)
	}
	if journalMode != "wal" {
		t.Fatalf("expected journal_mode=wal, got %q", journalMode)
	}

	var fk int
	if err := st.DB().QueryRow(`PRAGMA foreign_keys;`).Scan(&fk); err != nil || fk != 1 {
		t.Fatalf("expected foreign_keys=1, got (%d, %v)", fk, err)
	}

	// Migration idempotency: re-open same DB.
	st2, err := Open(dbPath)
	if err != nil {
		t.Fatalf("re-open store: %v", err)
	}
	_ = st2.Close()

	// ON DELETE RESTRICT enforces credential_refs integrity at SQLite level.
	v, err := vault.OpenWithKey(st.DB(), []byte("0123456789abcdef0123456789abcdef"))
	if err != nil {
		t.Fatalf("OpenWithKey: %v", err)
	}
	meta, err := v.Store(ctx, vault.ScopeSSH, "Node 1", vault.KindSSHPassword, vault.SecretPayload{Secret: "pw-12345"})
	if err != nil {
		t.Fatalf("Store: %v", err)
	}
	if err := v.BindReference(ctx, meta.Ref, "host", "h1", "credRef"); err != nil {
		t.Fatalf("BindReference: %v", err)
	}
	if _, err := st.DB().Exec(`DELETE FROM credentials WHERE ref = ?`, meta.Ref); err == nil {
		t.Fatalf("expected SQLite ON DELETE RESTRICT to block direct credential delete")
	}

	if err := st.SetKV(ctx, "boot", "ok"); err != nil {
		t.Fatalf("SetKV: %v", err)
	}
	got, err := st.GetKV(ctx, "boot")
	if err != nil || got != "ok" {
		t.Fatalf("GetKV got (%q, %v)", got, err)
	}
}

func TestStoreHostV2LifecycleAndScrubbing(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "routehelm.db")

	st, err := Open(dbPath)
	if err != nil {
		t.Fatalf("Open store: %v", err)
	}
	defer st.Close()

	v, err := vault.OpenWithKey(st.DB(), []byte("0123456789abcdef0123456789abcdef"))
	if err != nil {
		t.Fatalf("OpenWithKey: %v", err)
	}

	meta, err := v.Store(ctx, vault.ScopeSSH, "Tokyo", vault.KindSSHPassword, vault.SecretPayload{
		Secret: "SuperSecretSSHPass#999",
	})
	if err != nil {
		t.Fatalf("Store cred: %v", err)
	}

	host := HostRecord{
		ID:          "jp-tokyo-01",
		Name:        "JP-Tokyo-01",
		Host:        "127.0.0.1",
		Port:        2222,
		Username:    "root",
		CredRef:     meta.Ref,
		TagsJSON:    `["直连","日本"]`,
		Role:        "direct",
		MonthlyBwGB: 1000,
		NetworkMode: "nat",
		PortRange:   "10000-10050",
		InternalIP:  "10.0.0.5",
	}
	if err := st.UpsertHost(ctx, host); err != nil {
		t.Fatalf("UpsertHost: %v", err)
	}
	if err := v.BindReference(ctx, meta.Ref, "host", host.ID, "credRef"); err != nil {
		t.Fatalf("BindReference: %v", err)
	}

	got, err := st.GetHost(ctx, "jp-tokyo-01")
	if err != nil {
		t.Fatalf("GetHost: %v", err)
	}
	if !got.ZeroWrite || got.MutatingOps != 0 || got.NetworkMode != "nat" || got.PortRange != "10000-10050" || got.InternalIP != "10.0.0.5" {
		t.Fatalf("unexpected initial host state: %+v", got)
	}

	if err := st.UpdateHostProbe(ctx, "jp-tokyo-01", "online", 38, `{"os":"Debian 12"}`, `{"fraudScore":18}`, 312.5); err != nil {
		t.Fatalf("UpdateHostProbe: %v", err)
	}
	got, _ = st.GetHost(ctx, "jp-tokyo-01")
	if got.Status != "online" || got.LastRTTMs != 38 || got.UsedBwGB != 312.5 || !got.ZeroWrite {
		t.Fatalf("unexpected probed host state: %+v", got)
	}

	// Mutating op flips ZeroWrite to false and survives subsequent UpsertHost metadata edit
	if err := st.MarkHostMutated(ctx, "jp-tokyo-01"); err != nil {
		t.Fatalf("MarkHostMutated: %v", err)
	}
	mutated, err := st.HasHostMutated(ctx, "jp-tokyo-01")
	if err != nil || !mutated {
		t.Fatalf("expected HasHostMutated=true, got (%v, %v)", mutated, err)
	}
	host.Notes = "updated note"
	if err := st.UpsertHost(ctx, host); err != nil {
		t.Fatalf("UpsertHost update: %v", err)
	}
	got, _ = st.GetHost(ctx, "jp-tokyo-01")
	if got.ZeroWrite || got.MutatingOps != 1 {
		t.Fatalf("UpsertHost clobbered zero_write/mutating_ops: %+v", got)
	}

	// AppendHostLog & RecordHostWorkflowRun must scrub plaintext secrets
	logged, err := st.AppendHostLog(ctx, v, HostLogRecord{
		HostID:   "jp-tokyo-01",
		Category: "ssh",
		Level:    "warn",
		Source:   "ssh.dialer",
		Message:  "Auth check with SuperSecretSSHPass#999 for " + meta.Ref,
	})
	if err != nil {
		t.Fatalf("AppendHostLog: %v", err)
	}
	if logged.Message == "" || contains(logged.Message, "SuperSecretSSHPass#999") || !contains(logged.Message, meta.Ref) {
		t.Fatalf("host log not properly scrubbed: %q", logged.Message)
	}

	logs, err := st.ListHostLogs(ctx, "jp-tokyo-01", 20)
	if err != nil || len(logs) != 1 {
		t.Fatalf("ListHostLogs got len=%d err=%v", len(logs), err)
	}

	run, err := st.RecordHostWorkflowRun(ctx, v, HostWorkflowRunRecord{
		HostID:       "jp-tokyo-01",
		WorkflowName: "01 New VPS Audit",
		Status:       "passed",
		Summary:      "Completed audit (token SuperSecretSSHPass#999)",
		ZeroWrite:    false,
	})
	if err != nil {
		t.Fatalf("RecordHostWorkflowRun: %v", err)
	}
	if contains(run.Summary, "SuperSecretSSHPass#999") {
		t.Fatalf("workflow run summary leaked secret: %q", run.Summary)
	}
	runs, err := st.ListHostWorkflowRuns(ctx, "jp-tokyo-01", 20)
	if err != nil || len(runs) != 1 {
		t.Fatalf("ListHostWorkflowRuns got len=%d err=%v", len(runs), err)
	}

	if err := v.UnbindReference(ctx, meta.Ref, "host", "jp-tokyo-01", "credRef"); err != nil {
		t.Fatalf("UnbindReference: %v", err)
	}
	if err := st.DeleteHost(ctx, "jp-tokyo-01"); err != nil {
		t.Fatalf("DeleteHost: %v", err)
	}
	if _, err := st.GetHost(ctx, "jp-tokyo-01"); err == nil {
		t.Fatalf("expected ErrHostNotFound after DeleteHost")
	}
}

func contains(s, sub string) bool {
	return len(sub) > 0 && len(s) >= len(sub) && (func() bool {
		for i := 0; i <= len(s)-len(sub); i++ {
			if s[i:i+len(sub)] == sub {
				return true
			}
		}
		return false
	})()
}

func TestStore_WorkflowCRUD_BackupRestore_AuditLog_AndConcurrentRace(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "routehelm.db")
	st, err := Open(dbPath)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer st.Close()

	v, err := vault.OpenWithKey(st.DB(), []byte("0123456789abcdef0123456789abcdef"))
	if err != nil {
		t.Fatalf("OpenWithKey: %v", err)
	}

	// Host Key FP & AuditLog
	if err := st.UpsertHost(ctx, HostRecord{ID: "h1", Name: "H1", Host: "127.0.0.1", Port: 22}); err != nil {
		t.Fatalf("UpsertHost: %v", err)
	}
	if err := st.UpdateHostKeyFP(ctx, "h1", "SHA256:abc123"); err != nil {
		t.Fatalf("UpdateHostKeyFP: %v", err)
	}
	if h, err := st.GetHost(ctx, "h1"); err != nil || h.HostKeyFP != "SHA256:abc123" {
		t.Fatalf("GetHost after UpdateHostKeyFP: %+v (%v)", h, err)
	}
	if err := st.RecordAuditLog(ctx, "aud_1", "security", "host.fp", "verified fingerprint", `{"host":"h1"}`); err != nil {
		t.Fatalf("RecordAuditLog: %v", err)
	}

	// Workflow CRUD + Runs + StepLogs
	wf, err := st.UpsertWorkflow(ctx, v, WorkflowRecord{
		ID:             "wf_store_1",
		Name:           "Store WF",
		DefinitionJSON: `{"id":"wf_store_1","nodes":[]}`,
	})
	if err != nil {
		t.Fatalf("UpsertWorkflow: %v", err)
	}
	if err := st.UpdateWorkflowCron(ctx, wf.ID, "*/10 * * * *", true, "2026-11-28T00:00:00Z"); err != nil {
		t.Fatalf("UpdateWorkflowCron: %v", err)
	}
	if list, err := st.ListWorkflows(ctx); err != nil || len(list) != 1 || !list[0].CronEnabled {
		t.Fatalf("ListWorkflows: %+v (%v)", list, err)
	}
	run, err := st.CreateWorkflowRun(ctx, v, WorkflowRunRecord{
		ID:           "wfr_store_1",
		WorkflowID:   wf.ID,
		WorkflowName: wf.Name,
		Status:       "running",
		HostIDsJSON:  `["h1"]`,
	})
	if err != nil {
		t.Fatalf("CreateWorkflowRun: %v", err)
	}
	run.Status = "passed"
	if _, err := st.UpdateWorkflowRun(ctx, v, run); err != nil {
		t.Fatalf("UpdateWorkflowRun: %v", err)
	}
	if _, err := st.UpsertWorkflowStepLog(ctx, v, WorkflowStepLogRecord{
		RunID:     run.ID,
		HostID:    "h1",
		NodeID:    "n1",
		BlockType: "trigger.manual",
		Status:    "pass",
		LogsText:  "token=sk-leak-secret-12345678",
	}); err != nil {
		t.Fatalf("UpsertWorkflowStepLog: %v", err)
	}
	logs, err := st.ListWorkflowStepLogs(ctx, run.ID, "h1")
	if err != nil || len(logs) != 1 || contains(logs[0].LogsText, "sk-leak-secret") {
		t.Fatalf("ListWorkflowStepLogs unexpected: %+v (%v)", logs, err)
	}
	if runs, err := st.ListWorkflowRuns(ctx, wf.ID, 10); err != nil || len(runs) != 1 {
		t.Fatalf("ListWorkflowRuns: %+v (%v)", runs, err)
	}
	if gotRun, err := st.GetWorkflowRun(ctx, run.ID); err != nil || gotRun.Status != "passed" {
		t.Fatalf("GetWorkflowRun: %+v (%v)", gotRun, err)
	}

	// Agent Store methods: UpdateChatSessionMeta, CreateAgentRun, UpdateAgentRunStatus, UpsertHITLRequest, ResolveHITLRequest
	sess, err := st.CreateChatSession(ctx, v, ChatSessionRecord{ID: "cs_1", Title: "Initial", Category: CategoryManual})
	if err != nil {
		t.Fatalf("CreateChatSession: %v", err)
	}
	pinned := true
	renamed := "Renamed"
	if updated, err := st.UpdateChatSessionMeta(ctx, v, sess.ID, UpdateChatSessionMetaInput{Title: &renamed, Pinned: &pinned}); err != nil || !updated.Pinned || updated.Title != "Renamed" {
		t.Fatalf("UpdateChatSessionMeta: %+v (%v)", updated, err)
	}
	if _, err := st.CreateAgentRun(ctx, v, AgentRunRecord{ID: "ar_1", SessionID: sess.ID, Status: "running", TriggerSource: "manual"}); err != nil {
		t.Fatalf("CreateAgentRun: %v", err)
	}
	if err := st.UpdateAgentRunStatus(ctx, v, "ar_1", "completed", ""); err != nil {
		t.Fatalf("UpdateAgentRunStatus: %v", err)
	}
	if _, err := st.UpsertHITLRequest(ctx, v, AgentHITLRecord{
		ID:          "hitl_s1",
		RunID:       "ar_1",
		SessionID:   sess.ID,
		Kind:        "ssh_exec",
		Status:      "pending",
		PayloadJSON: `{"cmd":"ls"}`,
	}); err != nil {
		t.Fatalf("UpsertHITLRequest: %v", err)
	}
	if res, err := st.ResolveHITLRequest(ctx, v, "hitl_s1", "approved", `{"ok":true}`); err != nil || res.Status != "approved" {
		t.Fatalf("ResolveHITLRequest: %+v (%v)", res, err)
	}

	// BackupTo & RestoreFromFile
	backupFile := filepath.Join(t.TempDir(), "snap.db")
	if err := st.BackupTo(ctx, backupFile); err != nil {
		t.Fatalf("BackupTo: %v", err)
	}
	if err := st.DeleteWorkflow(ctx, wf.ID); err != nil {
		t.Fatalf("DeleteWorkflow: %v", err)
	}
	newDB, err := st.RestoreFromFile(ctx, backupFile)
	if err != nil || newDB == nil {
		t.Fatalf("RestoreFromFile: %v", err)
	}
	v.SetDB(newDB)
	if restoredWF, err := st.GetWorkflow(ctx, wf.ID); err != nil || restoredWF.Name != "Store WF" {
		t.Fatalf("expected workflow restored after RestoreFromFile, got %+v (%v)", restoredWF, err)
	}

	// Concurrent reads/writes under -race
	var wg sync.WaitGroup
	for g := 0; g < 4; g++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for i := 0; i < 5; i++ {
				_, _ = st.ListWorkflows(ctx)
				_, _ = st.ListWorkflowRuns(ctx, wf.ID, 5)
				_, _ = st.GetHost(ctx, "h1")
			}
		}(g)
	}
	wg.Wait()
}
