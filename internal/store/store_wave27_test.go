package store

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"routehelm/internal/vault"
)

func TestWave27_SQLitePragmas_V14Indexes_Retention_And_LightweightQueries(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "wave27.db")
	st, err := Open(dbPath)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer st.Close()

	// 1. Verify performance PRAGMAs
	var syncMode, tempStore, cacheSize int
	var journalLimit int64
	if err := st.DB().QueryRow(`PRAGMA synchronous;`).Scan(&syncMode); err != nil || syncMode != 1 {
		t.Fatalf("expected PRAGMA synchronous=1 (NORMAL), got %d (err=%v)", syncMode, err)
	}
	if err := st.DB().QueryRow(`PRAGMA temp_store;`).Scan(&tempStore); err != nil || tempStore != 2 {
		t.Fatalf("expected PRAGMA temp_store=2 (MEMORY), got %d (err=%v)", tempStore, err)
	}
	if err := st.DB().QueryRow(`PRAGMA cache_size;`).Scan(&cacheSize); err != nil || cacheSize != -16000 {
		t.Fatalf("expected PRAGMA cache_size=-16000, got %d (err=%v)", cacheSize, err)
	}
	if err := st.DB().QueryRow(`PRAGMA journal_size_limit;`).Scan(&journalLimit); err != nil || journalLimit != 67108864 {
		t.Fatalf("expected PRAGMA journal_size_limit=67108864, got %d (err=%v)", journalLimit, err)
	}

	// 2. Verify all 6 migration v14 indexes exist
	wantIndexes := []string{
		"idx_audit_logs_created",
		"idx_audit_logs_cat_created",
		"idx_agent_hitl_run_status",
		"idx_agent_secret_prompts_run_status",
		"idx_workflow_runs_created",
		"idx_sub_publish_logs_created",
	}
	for _, idx := range wantIndexes {
		var cnt int
		if err := st.DB().QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE type='index' AND name=?`, idx).Scan(&cnt); err != nil || cnt != 1 {
			t.Fatalf("expected v14 index %s to exist, got cnt=%d err=%v", idx, cnt, err)
		}
	}

	// 3. Lightweight host queries: CountHosts, GetHostMonthlyBwGB, GetHostAutoTags
	if err := st.UpsertHost(ctx, HostRecord{
		ID:          "h-1",
		Name:        "Tokyo-1",
		Host:        "203.0.113.10",
		Port:        22,
		Username:    "root",
		MonthlyBwGB: 2048,
	}); err != nil {
		t.Fatalf("UpsertHost: %v", err)
	}
	if _, err := st.UpsertHostAutoTags(ctx, "h-1", map[string]AutoTagEntry{
		AutoTagDimProbe: {Value: "online", LabelZh: "探针在线", LabelEn: "Probe Online", Tone: "success"},
	}, nil); err != nil {
		t.Fatalf("UpsertHostAutoTags: %v", err)
	}
	nHosts, err := st.CountHosts(ctx)
	if err != nil || nHosts != 1 {
		t.Fatalf("CountHosts = %d, err=%v; want 1", nHosts, err)
	}
	bw, err := st.GetHostMonthlyBwGB(ctx, "h-1")
	if err != nil || bw != 2048 {
		t.Fatalf("GetHostMonthlyBwGB = %v, err=%v; want 2048", bw, err)
	}
	at, err := st.GetHostAutoTags(ctx, "h-1")
	if err != nil || at.Dims[AutoTagDimProbe].Value != "online" {
		t.Fatalf("GetHostAutoTags = %+v, err=%v", at, err)
	}

	// 4. UpsertHostTelemetryCacheBatch writes multiple rows in one tx
	if err := st.UpsertHostTelemetryCacheBatch(ctx, nil, []HostTelemetryCacheRecord{
		{HostID: "h-1", FrameJSON: `{"hostId":"h-1"}`, SparklineJSON: `[{"ts":"2026-12-01T00:00:00Z"}]`, Online: true, ReportedAt: "2026-12-01T00:00:00Z"},
		{HostID: "h-2", FrameJSON: `{"hostId":"h-2"}`, SparklineJSON: `[]`, Online: false, ReportedAt: "2026-12-01T00:00:00Z"},
	}); err != nil {
		t.Fatalf("UpsertHostTelemetryCacheBatch: %v", err)
	}
	cached, err := st.ListHostTelemetryCache(ctx)
	if err != nil || len(cached) != 2 {
		t.Fatalf("ListHostTelemetryCache len=%d err=%v; want 2", len(cached), err)
	}

	// 5. ListChatSessions LEFT JOIN GROUP BY msg_count accuracy
	s1, err := st.CreateChatSession(ctx, nil, ChatSessionRecord{ID: "sess-1", Title: "Alpha"})
	if err != nil {
		t.Fatalf("CreateChatSession 1: %v", err)
	}
	s2, err := st.CreateChatSession(ctx, nil, ChatSessionRecord{ID: "sess-2", Title: "Beta"})
	if err != nil {
		t.Fatalf("CreateChatSession 2: %v", err)
	}
	for i := 0; i < 3; i++ {
		if _, err := st.AppendChatMessage(ctx, nil, ChatMessageRecord{
			SessionID: s1.ID,
			Role:      "user",
			PlainText: "hello",
		}); err != nil {
			t.Fatalf("AppendChatMessage: %v", err)
		}
	}
	sessions, err := st.ListChatSessions(ctx, ChatSessionFilter{Limit: 10})
	if err != nil || len(sessions) != 2 {
		t.Fatalf("ListChatSessions len=%d err=%v", len(sessions), err)
	}
	counts := map[string]int{}
	for _, s := range sessions {
		counts[s.ID] = s.MessageCount
	}
	if counts[s1.ID] != 3 || counts[s2.ID] != 0 {
		t.Fatalf("unexpected LEFT JOIN msg_count: %+v", counts)
	}

	// 6. PruneRetention removes old audit_logs (>90d) while preserving recent rows and active workflow runs
	oldTS := time.Now().UTC().Add(-120 * 24 * time.Hour).Format(time.RFC3339Nano)
	nowTS := time.Now().UTC().Format(time.RFC3339Nano)
	if _, err := st.DB().ExecContext(ctx, `INSERT INTO audit_logs (id, category, action, summary, meta_json, created_at) VALUES (?, 'system', 'old', 'stale', '{}', ?)`, "aud-old", oldTS); err != nil {
		t.Fatalf("insert old audit: %v", err)
	}
	if _, err := st.DB().ExecContext(ctx, `INSERT INTO audit_logs (id, category, action, summary, meta_json, created_at) VALUES (?, 'system', 'new', 'fresh', '{}', ?)`, "aud-new", nowTS); err != nil {
		t.Fatalf("insert new audit: %v", err)
	}
	if _, err := st.DB().ExecContext(ctx, `INSERT INTO workflow_runs (id, workflow_id, workflow_name, status, started_at, created_at) VALUES ('wf-active', 'wf1', 'Playbook', 'running', ?, ?)`, oldTS, oldTS); err != nil {
		t.Fatalf("insert active wf run: %v", err)
	}
	if _, err := st.DB().ExecContext(ctx, `INSERT INTO workflow_runs (id, workflow_id, workflow_name, status, started_at, created_at) VALUES ('wf-trust', 'wf1', 'Playbook', 'waiting_trust', ?, ?)`, oldTS, oldTS); err != nil {
		t.Fatalf("insert waiting_trust wf run: %v", err)
	}
	if _, err := st.DB().ExecContext(ctx, `INSERT INTO workflow_runs (id, workflow_id, workflow_name, status, pending_hitl_id, started_at, created_at) VALUES ('wf-hitl', 'wf1', 'Playbook', 'paused', 'hitl-1', ?, ?)`, oldTS, oldTS); err != nil {
		t.Fatalf("insert pending_hitl wf run: %v", err)
	}
	if _, err := st.DB().ExecContext(ctx, `INSERT INTO agent_runs (id, session_id, status, started_at, created_at) VALUES ('run-wait-sec', 'sess-1', 'waiting_secret', ?, ?)`, oldTS, oldTS); err != nil {
		t.Fatalf("insert waiting_secret agent run: %v", err)
	}
	if _, err := st.DB().ExecContext(ctx, `INSERT INTO agent_runs (id, session_id, status, started_at, created_at) VALUES ('run-pend-hitl', 'sess-1', 'paused', ?, ?)`, oldTS, oldTS); err != nil {
		t.Fatalf("insert pending-hitl agent run: %v", err)
	}
	if _, err := st.DB().ExecContext(ctx, `INSERT INTO agent_hitl_requests (id, run_id, session_id, kind, status, summary, created_at) VALUES ('h-pend', 'run-pend-hitl', 'sess-1', 'ssh_exec', 'pending', 'Confirm', ?)`, oldTS); err != nil {
		t.Fatalf("insert pending agent hitl: %v", err)
	}
	// Seed 501 terminal workflow_runs and 1001 terminal agent_runs newer than oldTS so retention
	// actually exercises the 500/1000 pruning caps while protecting active/waiting/pending-HITL runs!
	txSeed, err := st.DB().BeginTx(ctx, nil)
	if err != nil {
		t.Fatalf("begin seed tx: %v", err)
	}
	for i := 0; i < 501; i++ {
		ts := time.Now().UTC().Add(-time.Duration(501-i) * time.Second).Format(time.RFC3339Nano)
		if _, err := txSeed.ExecContext(ctx, `INSERT INTO workflow_runs (id, workflow_id, workflow_name, status, started_at, created_at) VALUES (?, 'wf1', 'Playbook', 'passed', ?, ?)`, "wf-done-"+time.Duration(i).String(), ts, ts); err != nil {
			_ = txSeed.Rollback()
			t.Fatalf("seed wf run %d: %v", i, err)
		}
	}
	for i := 0; i < 1001; i++ {
		ts := time.Now().UTC().Add(-time.Duration(1001-i) * time.Second).Format(time.RFC3339Nano)
		if _, err := txSeed.ExecContext(ctx, `INSERT INTO agent_runs (id, session_id, status, started_at, created_at) VALUES (?, 'sess-1', 'completed', ?, ?)`, "run-done-"+time.Duration(i).String(), ts, ts); err != nil {
			_ = txSeed.Rollback()
			t.Fatalf("seed agent run %d: %v", i, err)
		}
	}
	if err := txSeed.Commit(); err != nil {
		t.Fatalf("commit seed tx: %v", err)
	}

	stats, err := st.PruneRetention(ctx)
	if err != nil {
		t.Fatalf("PruneRetention: %v", err)
	}
	if stats.AuditLogsDeleted != 1 || stats.WorkflowRunsDeleted != 1 || stats.AgentRunsDeleted != 1 {
		t.Fatalf("expected 1 old audit log, 1 overflow workflow run, and 1 overflow agent run pruned, got %+v", stats)
	}
	var auditLeft, wfProtectedLeft, agentProtectedLeft int
	_ = st.DB().QueryRow(`SELECT COUNT(*) FROM audit_logs`).Scan(&auditLeft)
	_ = st.DB().QueryRow(`SELECT COUNT(*) FROM workflow_runs WHERE id IN ('wf-active','wf-trust','wf-hitl')`).Scan(&wfProtectedLeft)
	_ = st.DB().QueryRow(`SELECT COUNT(*) FROM agent_runs WHERE id IN ('run-wait-sec','run-pend-hitl')`).Scan(&agentProtectedLeft)
	if auditLeft != 1 || wfProtectedLeft != 3 || agentProtectedLeft != 2 {
		t.Fatalf("retention protection failed: audit=%d wfProtected=%d agentProtected=%d", auditLeft, wfProtectedLeft, agentProtectedLeft)
	}

	// 7. RestoreFromFile re-applies Wave 27 SQLite performance PRAGMAs cleanly
	backupPath := filepath.Join(t.TempDir(), "backup.db")
	if err := st.BackupTo(ctx, backupPath); err != nil {
		t.Fatalf("BackupTo: %v", err)
	}
	if _, err := st.RestoreFromFile(ctx, backupPath); err != nil {
		t.Fatalf("RestoreFromFile: %v", err)
	}
	var restoredSync, restoredTemp, restoredCache int
	_ = st.DB().QueryRow(`PRAGMA synchronous;`).Scan(&restoredSync)
	_ = st.DB().QueryRow(`PRAGMA temp_store;`).Scan(&restoredTemp)
	_ = st.DB().QueryRow(`PRAGMA cache_size;`).Scan(&restoredCache)
	if restoredSync != 1 || restoredTemp != 2 || restoredCache != -16000 {
		t.Fatalf("RestoreFromFile did not re-apply performance PRAGMAs: sync=%d temp=%d cache=%d", restoredSync, restoredTemp, restoredCache)
	}
}

func TestV16PanelServersCache_ScrubRedaction_And_AtomicTelemetryMigration(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "v16.db")
	st, err := Open(dbPath)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer st.Close()

	// Verify schema version >= 16 and flow_trust v16 columns exist
	var flowCols int
	if err := st.DB().QueryRow(`SELECT COUNT(*) FROM pragma_table_info('flow_trust') WHERE name IN ('trust_mode','trusted_by','last_app_digest','last_app_actor','import_reviewed')`).Scan(&flowCols); err != nil || flowCols != 5 {
		t.Fatalf("expected all 5 v16 flow_trust columns, got %d (err=%v)", flowCols, err)
	}

	v, err := vault.OpenWithKey(st.DB(), []byte("0123456789abcdef0123456789abcdef"))
	if err != nil {
		t.Fatalf("vault.OpenWithKey: %v", err)
	}
	secretVal := "super-secret-cfsm-token-xyz999"
	if _, err := v.Store(ctx, vault.ScopeProbe, "cfsm-secret", vault.KindProbeSecret, vault.SecretPayload{Secret: secretVal}); err != nil {
		t.Fatalf("vault.Store: %v", err)
	}

	rawEP := "https://admin:topsecret@panel.example.com:8443/sub?token=" + secretVal + "#frag"
	if err := st.UpsertPanelServersCache(ctx, v, PanelServersCacheRecord{
		Endpoint:    rawEP,
		ServersJSON: `[{"serverId":"srv-1","name":"JP Node","note":"leak ` + secretVal + `"}]`,
		UpdatedAt:   "2026-12-04T00:00:00Z",
	}); err != nil {
		t.Fatalf("UpsertPanelServersCache: %v", err)
	}

	got, err := st.GetPanelServersCache(ctx, "https://panel.example.com:8443/sub")
	if err != nil {
		t.Fatalf("GetPanelServersCache: %v", err)
	}
	if strings.Contains(got.Endpoint, "topsecret") || strings.Contains(got.Endpoint, "token=") || strings.Contains(got.Endpoint, "#frag") {
		t.Fatalf("endpoint not redacted: %q", got.Endpoint)
	}
	if strings.Contains(got.ServersJSON, secretVal) {
		t.Fatalf("vault secret leaked into panel_servers_cache: %s", got.ServersJSON)
	}
	list, err := st.ListPanelServersCache(ctx)
	if err != nil || len(list) != 1 {
		t.Fatalf("ListPanelServersCache len=%d err=%v", len(list), err)
	}
	if err := st.DeletePanelServersCache(ctx, rawEP); err != nil {
		t.Fatalf("DeletePanelServersCache: %v", err)
	}
	if _, err := st.GetPanelServersCache(ctx, rawEP); err != ErrPanelServersCacheNotFound {
		t.Fatalf("expected ErrPanelServersCacheNotFound after delete, got %v", err)
	}

	// Verify atomic host_telemetry_cache ID migration (unbound serverId -> bound hostId)
	if err := st.UpsertHostTelemetryCacheBatch(ctx, v, []HostTelemetryCacheRecord{
		{
			HostID:        "srv-unbound-9",
			FrameJSON:     `{"hostId":"srv-unbound-9","cpuPct":18.5}`,
			SparklineJSON: `[{"ts":"2026-12-04T00:00:00Z","CT":32}]`,
			Online:        true,
			ReportedAt:    "2026-12-04T00:00:00Z",
		},
	}); err != nil {
		t.Fatalf("seed unbound telemetry cache: %v", err)
	}
	if err := st.MigrateHostTelemetryCacheID(ctx, v, "srv-unbound-9", HostTelemetryCacheRecord{
		HostID:        "host-bound-9",
		FrameJSON:     `{"hostId":"host-bound-9","cpuPct":18.5}`,
		SparklineJSON: `[{"ts":"2026-12-04T00:00:00Z","CT":32}]`,
		Online:        true,
		ReportedAt:    "2026-12-04T00:00:00Z",
	}); err != nil {
		t.Fatalf("MigrateHostTelemetryCacheID: %v", err)
	}
	if _, err := st.GetHostTelemetryCache(ctx, "srv-unbound-9"); err == nil {
		t.Fatalf("expected old unbound serverId row to be deleted atomically")
	}
	migrated, err := st.GetHostTelemetryCache(ctx, "host-bound-9")
	if err != nil || !strings.Contains(migrated.SparklineJSON, `"CT":32`) {
		t.Fatalf("expected migrated bound hostId row with preserved sparkline, got %+v err=%v", migrated, err)
	}
}
