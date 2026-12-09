package app

import (
	"context"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"testing/fstest"
	"time"
)

func TestAssetImmutableCacheControlHeaders(t *testing.T) {
	const wantImmutable = "public, max-age=31536000, immutable"

	// 1. Wails AssetOptions handler wrapper.
	wailsHandler := withImmutableAssetCache(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	for _, tc := range []struct {
		path      string
		wantCache string
	}{
		{"/assets/index-AbC123.js", wantImmutable},
		{"/assets/style-XyZ999.css", wantImmutable},
		{"/", ""},
		{"/index.html", ""},
		{"/favicon.ico", ""},
	} {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, tc.path, nil)
		wailsHandler.ServeHTTP(rec, req)
		if got := rec.Header().Get("Cache-Control"); got != tc.wantCache {
			t.Errorf("wails %s: Cache-Control = %q, want %q", tc.path, got, tc.wantCache)
		}
	}

	// 2. Headless HTTP bridge static asset handler.
	memFS := fstest.MapFS{
		"frontend/dist/index.html":              {Data: []byte("<html><head></head><body>ok</body></html>")},
		"frontend/dist/assets/chunk-12345.js":   {Data: []byte("console.log(1)")},
		"frontend/dist/assets/style-12345.css":  {Data: []byte("body{}")},
		"frontend/dist/robots.txt":              {Data: []byte("User-agent: *")},
	}
	h := NewHTTPHandler(&Deps{}, memFS)

	recAsset := httptest.NewRecorder()
	h.ServeHTTP(recAsset, httptest.NewRequest(http.MethodGet, "/assets/chunk-12345.js", nil))
	if recAsset.Code != http.StatusOK || recAsset.Header().Get("Cache-Control") != wantImmutable {
		t.Fatalf("headless /assets/*: code=%d cache=%q", recAsset.Code, recAsset.Header().Get("Cache-Control"))
	}

	recIndex := httptest.NewRecorder()
	h.ServeHTTP(recIndex, httptest.NewRequest(http.MethodGet, "/", nil))
	if recIndex.Code != http.StatusOK || recIndex.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("headless /: code=%d cache=%q", recIndex.Code, recIndex.Header().Get("Cache-Control"))
	}

	recRootFile := httptest.NewRecorder()
	h.ServeHTTP(recRootFile, httptest.NewRequest(http.MethodGet, "/robots.txt", nil))
	if recRootFile.Code != http.StatusOK || recRootFile.Header().Get("Cache-Control") != "" {
		t.Fatalf("headless /robots.txt: code=%d cache=%q", recRootFile.Code, recRootFile.Header().Get("Cache-Control"))
	}
}

type spyLazyFS struct {
	inner     fstest.MapFS
	once      sync.Once
	loadCount atomic.Int32
	loadedCh  chan struct{}
}

func newSpyLazyFS() *spyLazyFS {
	return &spyLazyFS{
		inner: fstest.MapFS{
			"frontend/dist/index.html": {Data: []byte("<html><head></head><body>ok</body></html>")},
		},
		loadedCh: make(chan struct{}),
	}
}

func (s *spyLazyFS) load() {
	s.once.Do(func() {
		s.loadCount.Add(1)
		close(s.loadedCh)
	})
}

func (s *spyLazyFS) Open(name string) (fs.File, error) {
	s.load()
	return s.inner.Open(name)
}

func (s *spyLazyFS) Stat(name string) (fs.FileInfo, error) {
	s.load()
	return s.inner.Stat(name)
}

func TestPrewarmFrontendAssets(t *testing.T) {
	// nil fs must be a safe no-op.
	prewarmFrontendAssets(nil)

	spy := newSpyLazyFS()
	prewarmFrontendAssets(spy)

	// Concurrent Stat/Open while prewarm is running must be race-free and run load once.
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, _ = fs.Stat(spy, "frontend/dist/index.html")
		}()
	}
	wg.Wait()

	select {
	case <-spy.loadedCh:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for async prewarm")
	}
	if got := spy.loadCount.Load(); got != 1 {
		t.Fatalf("expected exactly 1 lazy load, got %d", got)
	}

	// ServeHeadless triggers prewarm before any HTTP request is served.
	headlessSpy := newSpyLazyFS()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		done <- ServeHeadless(ctx, &Deps{}, headlessSpy, "127.0.0.1:0")
	}()
	select {
	case <-headlessSpy.loadedCh:
	case <-time.After(2 * time.Second):
		cancel()
		t.Fatal("ServeHeadless did not trigger async FrontendAssets prewarm")
	}
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("ServeHeadless returned error: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("ServeHeadless did not shut down cleanly")
	}
}
