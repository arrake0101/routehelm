package proxy

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"
)

func TestRuleSetCacheWarmupAndLookup(t *testing.T) {
	SetAllowLoopbackRuleSetCacheForTest(true)
	defer SetAllowLoopbackRuleSetCacheForTest(false)

	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		if r.Header.Get("If-None-Match") == `"v1"` {
			w.WriteHeader(http.StatusNotModified)
			return
		}
		w.Header().Set("ETag", `"v1"`)
		_, _ = w.Write([]byte("SRS-BINARY-PAYLOAD-" + r.URL.Path))
	}))
	defer srv.Close()

	cacheDir := t.TempDir()
	u1 := srv.URL + "/geoip-cn.srs"
	u2 := srv.URL + "/geosite-cn.srs"

	if _, _, ok := LookupCachedRuleSet(cacheDir, u1); ok {
		t.Fatalf("expected cache miss before warmup")
	}

	updated, errs := WarmupRuleSetCache(context.Background(), cacheDir, []string{u1, u2, u1}, "", "")
	if len(errs) != 0 || updated != 2 {
		t.Fatalf("WarmupRuleSetCache: updated=%d errs=%v", updated, errs)
	}
	if CountCachedRuleSets(cacheDir) != 2 {
		t.Fatalf("expected CountCachedRuleSets=2, got %d", CountCachedRuleSets(cacheDir))
	}

	localPath, fresh, ok := LookupCachedRuleSet(cacheDir, u1)
	if !ok || !fresh || localPath == "" {
		t.Fatalf("expected fresh cache hit, got path=%q fresh=%v ok=%v", localPath, fresh, ok)
	}

	hitsBefore := hits.Load()
	updated2, errs2 := WarmupRuleSetCache(context.Background(), cacheDir, []string{u1, u2}, "", "")
	if len(errs2) != 0 || updated2 != 0 || hits.Load() != hitsBefore {
		t.Fatalf("expected fresh cache warmup to skip HTTP fetches: updated=%d errs=%v hits=%d->%d", updated2, errs2, hitsBefore, hits.Load())
	}

	metaPath := filepath.Join(RuleSetCacheDir(cacheDir), RuleSetCacheKey(u1)+".meta.json")
	staleMeta := RuleSetCacheMeta{
		URL:       u1,
		ETag:      `"v1"`,
		FetchedAt: time.Now().UTC().Add(-48 * time.Hour).Format(time.RFC3339),
	}
	rawMeta, _ := json.Marshal(staleMeta)
	if err := os.WriteFile(metaPath, rawMeta, 0o600); err != nil {
		t.Fatalf("write stale meta: %v", err)
	}
	_, fresh, ok = LookupCachedRuleSet(cacheDir, u1)
	if !ok || fresh {
		t.Fatalf("expected stale hit (ok=true, fresh=false), got ok=%v fresh=%v", ok, fresh)
	}

	updated3, errs3 := WarmupRuleSetCache(context.Background(), cacheDir, []string{u1}, "", "")
	if len(errs3) != 0 || updated3 != 0 {
		t.Fatalf("expected 304 Not Modified to refresh timestamp without rewrite: updated=%d errs=%v", updated3, errs3)
	}
	_, fresh, ok = LookupCachedRuleSet(cacheDir, u1)
	if !ok || !fresh {
		t.Fatalf("expected refreshed cache entry to be fresh again, got ok=%v fresh=%v", ok, fresh)
	}
}
