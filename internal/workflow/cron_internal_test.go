package workflow

import (
	"context"
	"testing"
	"time"

	"routehelm/internal/config"
	"routehelm/internal/i18n"
	"routehelm/internal/store"
	"routehelm/internal/vault"
)

func TestEvaluateCronTick_ConcurrentDispatchNoHoLBlocking(t *testing.T) {
	home := t.TempDir()
	t.Setenv("ROUTEHELM_HOME", home)
	paths, err := config.ResolveHomePathsAt(home)
	if err != nil {
		t.Fatalf("ResolveHomePathsAt: %v", err)
	}
	if err := paths.EnsureDirs(); err != nil {
		t.Fatalf("EnsureDirs: %v", err)
	}
	st, err := store.Open(paths.DBPath)
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	defer st.Close()
	v, err := vault.OpenWithKey(st.DB(), []byte("0123456789abcdef0123456789abcdef"))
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
	mgr := NewManager(st, v, cfg, eng, nil, nil, nil, nil, nil)
	defer mgr.Close()

	ctx := context.Background()
	_ = st.UpsertHost(ctx, store.HostRecord{ID: "h-cron", Name: "CronHost", Host: "127.0.0.1", Port: 22})

	for _, id := range []string{"wf_cron_a", "wf_cron_b"} {
		def := Definition{
			ID:            id,
			Name:          id,
			CronExpr:      "* * * * *",
			CronEnabled:   true,
			TargetHostIDs: []string{"h-cron"},
			Nodes: []Node{
				{ID: "t1", BlockType: "trigger.cron", Title: "Cron"},
			},
		}
		if _, err := mgr.SaveWorkflow(ctx, def); err != nil {
			t.Fatalf("SaveWorkflow %s: %v", id, err)
		}
	}

	now := time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC)
	mgr.evaluateCronTick(now)
	mgr.cronWg.Wait()

	for _, id := range []string{"wf_cron_a", "wf_cron_b"} {
		runs, err := mgr.ListRuns(ctx, id, 10)
		if err != nil || len(runs) != 1 {
			t.Fatalf("expected 1 cron run for %s, got %+v (%v)", id, runs, err)
		}
	}
}
