package app

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"testing/fstest"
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
