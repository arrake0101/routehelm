package store

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"
)

func TestMigrate_SelfHealsWhenVersion19And20PreExistWithoutSpeedtestTables(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "preexisting.db")

	// 1. Open once cleanly, then simulate a user DB from an earlier experimental branch
	// where schema_migrations already had versions 19..25 recorded while speedtest_runs
	// and route_trace_runs did not exist yet.
	st0, err := Open(dbPath)
	if err != nil {
		t.Fatalf("initial Open: %v", err)
	}
	ctx := context.Background()
	rawDB := st0.DB()
	for _, stmt := range []string{
		`DROP TABLE IF EXISTS speedtest_runs;`,
		`DROP TABLE IF EXISTS route_trace_runs;`,
		`INSERT OR REPLACE INTO schema_migrations (version, applied_at) VALUES (19, '2026-12-06T14:55:31Z');`,
		`INSERT OR REPLACE INTO schema_migrations (version, applied_at) VALUES (20, '2026-12-06T14:55:31Z');`,
		`INSERT OR REPLACE INTO schema_migrations (version, applied_at) VALUES (21, '2026-12-06T14:55:31Z');`,
	} {
		if _, err := rawDB.ExecContext(ctx, stmt); err != nil {
			t.Fatalf("exec %s: %v", stmt, err)
		}
	}
	if err := st0.Close(); err != nil {
		t.Fatalf("Close st0: %v", err)
	}

	// Verify tables are truly absent before re-opening Store
	chkDB, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatalf("sql.Open: %v", err)
	}
	var cnt int
	if err := chkDB.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND name IN ('speedtest_runs', 'route_trace_runs')`).Scan(&cnt); err != nil {
		t.Fatalf("check sqlite_master: %v", err)
	}
	_ = chkDB.Close()
	if cnt != 0 {
		t.Fatalf("expected 0 speedtest/route tables before reopen, got %d", cnt)
	}

	// 2. Re-open Store -> self-healing migration MUST recreate both tables seamlessly!
	st, err := Open(dbPath)
	if err != nil {
		t.Fatalf("re-Open failed: %v", err)
	}
	defer st.Close()

	runs, err := st.ListSpeedtestRuns(ctx, SpeedtestRunFilter{Limit: 10})
	if err != nil {
		t.Fatalf("ListSpeedtestRuns failed after self-heal: %v", err)
	}
	if len(runs) != 0 {
		t.Fatalf("expected 0 runs, got %d", len(runs))
	}

	traces, err := st.ListRouteTraceRuns(ctx, "", "", 10)
	if err != nil {
		t.Fatalf("ListRouteTraceRuns failed after self-heal: %v", err)
	}
	if len(traces) != 0 {
		t.Fatalf("expected 0 route traces, got %d", len(traces))
	}

	if _, err := st.PruneRetention(ctx); err != nil {
		t.Fatalf("PruneRetention failed after self-heal: %v", err)
	}
}
