package probe

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"routehelm/internal/store"
)

func TestWave27_MergeSparklineRingChronologicalAndCopyOnWrite(t *testing.T) {
	orig := []TelemetrySparkPoint{
		{TS: "2026-12-02T07:00:00Z", CT: 20},
		{TS: "2026-12-02T07:02:00Z", CT: 24},
		{TS: "2026-12-02T07:04:00Z", CT: 28},
	}

	// Out-of-order point inserts chronologically without mutating orig backing slice
	merged1 := mergeSparklineRing(orig, []TelemetrySparkPoint{
		{TS: "2026-12-02T07:01:00Z", CT: 22},
	})
	if len(orig) != 3 || orig[1].TS != "2026-12-02T07:02:00Z" {
		t.Fatalf("orig slice was mutated in-place: %+v", orig)
	}
	wantTS := []string{
		"2026-12-02T07:00:00Z",
		"2026-12-02T07:01:00Z",
		"2026-12-02T07:02:00Z",
		"2026-12-02T07:04:00Z",
	}
	if len(merged1) != len(wantTS) {
		t.Fatalf("expected %d points, got %d: %+v", len(wantTS), len(merged1), merged1)
	}
	for i, w := range wantTS {
		if merged1[i].TS != w {
			t.Fatalf("merged1[%d].TS = %q, want %q", i, merged1[i].TS, w)
		}
	}

	// Non-tail duplicate timestamp replaces existing bucket cleanly instead of appending duplicate
	merged2 := mergeSparklineRing(merged1, []TelemetrySparkPoint{
		{TS: "2026-12-02T07:02:00Z", CT: 99},
	})
	if len(merged2) != 4 || merged2[2].CT != 99 {
		t.Fatalf("expected non-tail duplicate replaced in place, got %+v", merged2)
	}
}

func TestWave27_SyncHostProbeAutoTagTTLAndExternalResetRecovery(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(filepath.Join(t.TempDir(), "probe_ttl.db"))
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	defer st.Close()
	if err := st.UpsertHost(ctx, store.HostRecord{
		ID:       "h-ttl",
		Name:     "TTL-Host",
		Host:     "203.0.113.50",
		Port:     22,
		Username: "root",
	}); err != nil {
		t.Fatalf("UpsertHost: %v", err)
	}

	hm := NewHubManager(nil, st, nil, nil, nil, nil)
	hm.syncHostProbeAutoTag(ctx, "h-ttl", true)

	// Simulate an external DB reset (e.g. ResetHostProbeState / Step 5 pending_report)
	if _, err := st.UpsertHostAutoTags(ctx, "h-ttl", map[string]store.AutoTagEntry{
		store.AutoTagDimProbe: BuildProbeAutoTag("pending_report", "test.reset"),
	}, nil); err != nil {
		t.Fatalf("external reset auto-tag: %v", err)
	}

	// Backdate memo entry beyond 30s TTL -> next online heartbeat must reconcile DB back to "online"!
	hm.mu.Lock()
	hm.syncedProbeOnline["h-ttl"] = syncedProbeEntry{online: true, at: time.Now().Add(-probeAutoTagCacheTTL - time.Second)}
	hm.mu.Unlock()

	hm.syncHostProbeAutoTag(ctx, "h-ttl", true)
	at, err := st.GetHostAutoTags(ctx, "h-ttl")
	if err != nil {
		t.Fatalf("GetHostAutoTags: %v", err)
	}
	if at.Dims[store.AutoTagDimProbe].Value != "online" {
		t.Fatalf("expected probe auto-tag reconciled to online after TTL expiry, got %q", at.Dims[store.AutoTagDimProbe].Value)
	}
}
