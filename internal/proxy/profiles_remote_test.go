package proxy

import (
	"context"
	"encoding/base64"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"routehelm/internal/netsec"
)

func TestParseAndScrubRemoteURL(t *testing.T) {
	parsed, err := ParseAndScrubRemoteURL("https://alice:TopSecretPass99@sub.example.com/configs/main.json?token=ok")
	if err != nil {
		t.Fatalf("ParseAndScrubRemoteURL failed: %v", err)
	}
	if !parsed.HasAuth || parsed.Username != "alice" || parsed.Password != "TopSecretPass99" {
		t.Fatalf("unexpected auth extraction: %+v", parsed)
	}
	if strings.Contains(parsed.ScrubbedURL, "TopSecretPass99") || strings.Contains(parsed.ScrubbedURL, "alice@") {
		t.Fatalf("expected userinfo scrubbed from URL, got %q", parsed.ScrubbedURL)
	}
	if parsed.ScrubbedURL != "https://sub.example.com/configs/main.json?token=ok" {
		t.Fatalf("unexpected scrubbed URL: %q", parsed.ScrubbedURL)
	}
	if got := DeriveRemoteProfileName(parsed.ScrubbedURL); got != "main" {
		t.Fatalf("expected derived name 'main', got %q", got)
	}
	if _, err := ParseAndScrubRemoteURL("ftp://example.com/a.json"); !errors.Is(err, ErrInvalidProfilePath) {
		t.Fatalf("expected ErrInvalidProfilePath for ftp scheme, got %v", err)
	}
}

func TestFetchRemoteProfile_UserAgentBasicAuthScrubbingAndSSRF(t *testing.T) {
	var gotUA string
	var gotAuth string
	statusCode := http.StatusOK
	bodyPayload := `{"outbounds":[{"type":"direct","tag":"Direct"}]}`

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotUA = r.Header.Get("User-Agent")
		gotAuth = r.Header.Get("Authorization")
		w.WriteHeader(statusCode)
		_, _ = w.Write([]byte(bodyPayload))
	}))
	defer srv.Close()

	// Without test loopback override, SSRF client must block 127.0.0.1.
	restore := SetRemoteProfileAllowLoopbackForTest(false)
	_, _, err := FetchRemoteProfile(context.Background(), srv.URL+"/sub.json", "", "")
	restore()
	if !errors.Is(err, netsec.ErrSSRFBlocked) {
		t.Fatalf("expected SSRF block on loopback when disabled, got %v", err)
	}

	// Enable loopback override for httptest.Server.
	defer SetRemoteProfileAllowLoopbackForTest(true)()

	withAuthURL := strings.Replace(srv.URL, "http://", "http://myuser:MySecretPwd123@", 1) + "/sub.json"
	body, parsed, err := FetchRemoteProfile(context.Background(), withAuthURL, "", "")
	if err != nil {
		t.Fatalf("FetchRemoteProfile with Basic auth failed: %v", err)
	}
	if gotUA != RemoteProfileUserAgent {
		t.Fatalf("expected User-Agent %q, got %q", RemoteProfileUserAgent, gotUA)
	}
	wantAuth := "Basic " + base64.StdEncoding.EncodeToString([]byte("myuser:MySecretPwd123"))
	if gotAuth != wantAuth {
		t.Fatalf("expected Authorization %q, got %q", wantAuth, gotAuth)
	}
	if strings.Contains(parsed.ScrubbedURL, "MySecretPwd123") {
		t.Fatalf("expected scrubbed URL without password, got %q", parsed.ScrubbedURL)
	}
	if string(body) != bodyPayload {
		t.Fatalf("unexpected body: %q", string(body))
	}

	// Non-200 response must fail and scrub password from error text.
	statusCode = http.StatusForbidden
	bodyPayload = "denied for MySecretPwd123"
	_, _, err = FetchRemoteProfile(context.Background(), withAuthURL, "", "")
	if err == nil {
		t.Fatalf("expected error on HTTP 403")
	}
	if strings.Contains(err.Error(), "MySecretPwd123") {
		t.Fatalf("expected password scrubbed from HTTP error, got %q", err.Error())
	}
}

func TestManagedProfiles_LegacyIndexCompatDedupeAndDeleteCleanup(t *testing.T) {
	dataDir := t.TempDir()
	mgr := NewManager(ManagerConfig{DataDir: dataDir, CacheDir: t.TempDir()})

	// Write a legacy index.json without "type" field.
	legacyFile := filepath.Join(t.TempDir(), "user-ext.json")
	if err := os.WriteFile(legacyFile, []byte(`{"outbounds":[{"type":"direct","tag":"Direct"}]}`), 0o600); err != nil {
		t.Fatalf("write legacy file: %v", err)
	}
	legacyJSON := `{"profiles":[{"id":"legacy-1","name":"Legacy Profile","path":` + `"` + filepath.ToSlash(legacyFile) + `"` + `,"updatedAt":"2026-01-01T00:00:00Z"}]}`
	if err := writeFileAtomic(ExternalProfilesIndexPath(dataDir), []byte(legacyJSON), 0o600); err != nil {
		t.Fatalf("write legacy index: %v", err)
	}

	list, err := mgr.ListExternalProfiles()
	if err != nil || len(list) != 1 || list[0].Type != ProfileTypeLocal {
		t.Fatalf("expected legacy profile to default to type=local, got list=%+v err=%v", list, err)
	}

	// Upsert duplicate names -> should append " (1)".
	managedPath, err := mgr.WriteManagedProfileContent("managed-1", []byte(`{"outbounds":[{"type":"direct","tag":"Direct"}]}`))
	if err != nil {
		t.Fatalf("WriteManagedProfileContent: %v", err)
	}
	p1, err := mgr.UpsertManagedProfile(ExternalProxyProfile{
		ID:                        "managed-1",
		Name:                      "Legacy Profile",
		Type:                      ProfileTypeRemote,
		Path:                      managedPath,
		RemoteURL:                 "https://user:leak@example.com/a.json",
		AutoUpdate:                true,
		AutoUpdateIntervalMinutes: 5, // should clamp to 15
	}, "vault://proxy/auth1", true)
	if err != nil {
		t.Fatalf("UpsertManagedProfile: %v", err)
	}
	if p1.Name != "Legacy Profile (1)" {
		t.Fatalf("expected deduplicated name 'Legacy Profile (1)', got %q", p1.Name)
	}
	if p1.AutoUpdateIntervalMinutes != MinAutoUpdateIntervalMinutes {
		t.Fatalf("expected interval clamped to 15, got %d", p1.AutoUpdateIntervalMinutes)
	}
	if strings.Contains(p1.RemoteURL, "leak") {
		t.Fatalf("expected remoteUrl scrubbed, got %q", p1.RemoteURL)
	}

	// Deleting managed profile removes its managed file under proxy_profiles/ and returns authSecretRef.
	_, authRef, removedFile, err := mgr.DeleteExternalProfileWithMeta("managed-1")
	if err != nil || authRef != "vault://proxy/auth1" || !removedFile {
		t.Fatalf("expected managed file removed and authRef returned, got authRef=%q removed=%v err=%v", authRef, removedFile, err)
	}
	if _, statErr := os.Stat(managedPath); !os.IsNotExist(statErr) {
		t.Fatalf("expected managed file deleted from disk, stat err=%v", statErr)
	}

	// Deleting legacy external profile MUST NOT delete user's file outside proxy_profiles/.
	_, _, removedLegacy, err := mgr.DeleteExternalProfileWithMeta("legacy-1")
	if err != nil || removedLegacy {
		t.Fatalf("expected external user file preserved, got removed=%v err=%v", removedLegacy, err)
	}
	if _, statErr := os.Stat(legacyFile); statErr != nil {
		t.Fatalf("expected user file still on disk, stat err=%v", statErr)
	}
}
