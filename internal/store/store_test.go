package store

import (
	"context"
	"path/filepath"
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
