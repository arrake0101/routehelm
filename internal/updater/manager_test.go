package updater

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"routehelm/internal/config"
	"routehelm/internal/store"
	"routehelm/internal/vault"
)

func TestDownloadRelease_RejectsPathTraversalVersionAndQueryFilename(t *testing.T) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("GenerateKey: %v", err)
	}
	pubHex := hex.EncodeToString(pub)
	t.Setenv("ROUTEHELM_UPDATER_PUBKEY", pubHex)
	t.Setenv("ROUTEHELM_APP_VERSION", "1.0.0")

	payload := []byte("routehelm-signed-binary-payload-v210")
	sum := sha256.Sum256(payload)
	shaHex := hex.EncodeToString(sum[:])
	plat := runtime.GOOS + "/" + runtime.GOARCH

	var currentManifest Manifest
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/manifest.json"):
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(currentManifest)
		case strings.HasSuffix(r.URL.Path, "/update.exe"):
			w.Header().Set("Accept-Ranges", "bytes")
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write(payload)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	t.Setenv("ROUTEHELM_UPDATER_URL", srv.URL+"/releases")
	paths, err := config.ResolveHomePathsAt(t.TempDir())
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
	cfgMgr, err := config.NewManager(paths.SettingsPath)
	if err != nil {
		t.Fatalf("config.NewManager: %v", err)
	}
	mgr := NewManager(ManagerConfig{
		Paths:       paths,
		Store:       st,
		Vault:       v,
		Config:      cfgMgr,
		HTTPTimeout: 10 * time.Second,
	})
	defer func() { _ = mgr.Close() }()

	signManifest := func(ver, assetURL string) Manifest {
		sigMsg := CanonicalAssetMessage("stable", ver, plat, int64(len(payload)), shaHex)
		sig := ed25519.Sign(priv, sigMsg)
		return Manifest{
			Version:     ver,
			Channel:     "stable",
			PublishedAt: "2026-11-28T00:00:00Z",
			Changelog:   "test",
			Assets: map[string]ManifestAsset{
				plat: {
					URL:        assetURL,
					Size:       int64(len(payload)),
					SHA256:     shaHex,
					Ed25519Sig: hex.EncodeToString(sig),
				},
			},
		}
	}

	// 1. Path traversal in prerelease version MUST be rejected and write nothing outside updates/staging
	badVer := `9.9.9-..\..\..\..\escaped_outside_home`
	currentManifest = signManifest(badVer, srv.URL+"/releases/assets/stable/update.exe")
	if _, err := mgr.CheckNow(context.Background()); !errors.Is(err, ErrInvalidManifest) {
		t.Fatalf("expected ErrInvalidManifest for traversal version, got %v", err)
	}
	if _, statErr := os.Stat(filepath.Join(paths.HomeDir, "escaped_outside_home")); !os.IsNotExist(statErr) {
		t.Fatalf("traversal version created artifact outside staging: %v", statErr)
	}
	// Even if latestManifest was somehow injected with traversal version, StartDownload must reject it
	mgr.mu.Lock()
	mgr.latestManifest = &currentManifest
	mgr.mu.Unlock()
	if _, err := mgr.StartDownload(context.Background()); err == nil {
		t.Fatalf("expected StartDownload to reject traversal version")
	}
	if _, statErr := os.Stat(filepath.Join(paths.HomeDir, "escaped_outside_home")); !os.IsNotExist(statErr) {
		t.Fatalf("StartDownload wrote file outside staging: %v", statErr)
	}

	// 2. Valid version + URL with query/fragment (?token=1#frag) strips query/fragment and stages inside updates/staging
	currentManifest = signManifest("2.1.0", srv.URL+"/releases/assets/stable/update.exe?token=1#frag")
	if _, err := mgr.CheckNow(context.Background()); err != nil {
		t.Fatalf("CheckNow valid version: %v", err)
	}
	dlStatus, err := mgr.StartDownload(context.Background())
	if err != nil {
		t.Fatalf("StartDownload with query string failed: %v", err)
	}
	if !dlStatus.Verified || dlStatus.VerifyStatus != "pass" {
		t.Fatalf("expected verified staged status, got %+v", dlStatus)
	}
	expectedPrefix := filepath.Clean(filepath.Join(paths.HomeDir, "updates", "staging", "2.1.0")) + string(filepath.Separator)
	if !strings.HasPrefix(filepath.Clean(dlStatus.StagedPath), expectedPrefix) {
		t.Fatalf("stagedPath %q escaped %q", dlStatus.StagedPath, expectedPrefix)
	}
	if filepath.Base(dlStatus.StagedPath) != "update.exe" {
		t.Fatalf("expected stripped filename update.exe, got %q", dlStatus.StagedPath)
	}
}

func TestSemverAndNoProxyMatches(t *testing.T) {
	// ParseSemver rejections
	for _, bad := range []string{
		"",
		"1.2",
		"1.2.3-",
		"1.2.3+",
		"1.2.3-../evil",
		"1.2.3-a/b",
		`1.2.3-a\b`,
		"1.2.3+../../evil",
		"1.2.3-bad\nline",
	} {
		if _, err := ParseSemver(bad); err == nil {
			t.Fatalf("expected ParseSemver(%q) to fail", bad)
		}
	}

	// CompareSemver prerelease precedence
	pairs := []struct {
		a, b string
		want int
	}{
		{"1.0.0-alpha", "1.0.0-alpha.1", -1},
		{"1.0.0-alpha.1", "1.0.0-1", 1},
		{"1.0.0-1", "1.0.0-beta", -1},
		{"1.0.0-beta", "1.0.0", -1},
		{"v2.0.0+build.1", "2.0.0+build.2", 0},
	}
	for _, p := range pairs {
		got, err := CompareSemver(p.a, p.b)
		if err != nil || got != p.want {
			t.Fatalf("CompareSemver(%q, %q) = (%d, %v), want (%d, nil)", p.a, p.b, got, err, p.want)
		}
	}

	// noProxyMatches: CIDR, wildcard, host:port, suffix
	if !noProxyMatches("10.24.0.5", "192.168.0.0/16,10.0.0.0/8") {
		t.Fatalf("expected CIDR 10.0.0.0/8 to match 10.24.0.5")
	}
	if noProxyMatches("172.16.0.1", "192.168.0.0/16,10.0.0.0/8") {
		t.Fatalf("did not expect 172.16.0.1 to match")
	}
	if !noProxyMatches("api.internal.local", "*") {
		t.Fatalf("expected wildcard * to match")
	}
	if !noProxyMatches("sub.example.com", ".example.com:8080") {
		t.Fatalf("expected .example.com:8080 to match sub.example.com")
	}
	if !noProxyMatches("mirror.local", "mirror.local:8443") {
		t.Fatalf("expected host:port to match exact host")
	}
}
