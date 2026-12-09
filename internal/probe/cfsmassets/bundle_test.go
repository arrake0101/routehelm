package cfsmassets

import (
	"bytes"
	"compress/gzip"
	"encoding/binary"
	"encoding/json"
	"os"
	"strings"
	"sync"
	"testing"
)

func TestManifestContainsAll19Themes(t *testing.T) {
	m := Manifest()
	if m.Schema != 1 {
		t.Fatalf("expected manifest schema 1, got %d", m.Schema)
	}
	if m.UpstreamPanel.Repo != "huilang-me/CF-Server-Monitor" {
		t.Fatalf("unexpected upstream repo: %q", m.UpstreamPanel.Repo)
	}
	if m.UpstreamPanel.Commit != "9e21fa8c9a804bb2332dcc8ef833cab4f23a2c6c" {
		t.Fatalf("unexpected upstream commit: %q", m.UpstreamPanel.Commit)
	}
	if m.UpstreamPanel.License != "MIT" {
		t.Fatalf("unexpected upstream license: %q", m.UpstreamPanel.License)
	}
	if strings.TrimSpace(m.UpstreamPanel.Version) == "" {
		t.Fatalf("expected non-empty upstream panel version")
	}

	if len(m.Themes) != 19 {
		t.Fatalf("expected 19 themes in manifest, got %d", len(m.Themes))
	}

	wantBundled := map[string]bool{
		"official-default":  true,
		"emerald":           true,
		"luminaplus":        true,
		"horizon":           true,
		"junimo":            true,
		"shadcn":            true,
		"glassmorphism":     true,
		"win2000":           true,
		"sao":               true,
		"anotherluminaplus": true,
		"hahaha":            true,
		"crt":               true,
		"ascii-pond":        true,
		"luminalite":        true,
		"glyphscape":        true,
	}
	wantOnDemand := map[string]bool{
		"pulse":           true,
		"stardew-monitor": true,
		"emerald-light":   true,
		"cfsmonond":       true,
	}

	bundledCount := 0
	onDemandCount := 0
	for _, entry := range m.Themes {
		if entry.Bundled {
			bundledCount++
			if !wantBundled[entry.ID] {
				t.Errorf("unexpected bundled theme %q", entry.ID)
			}
			if !HasTheme(entry.ID) {
				t.Errorf("HasTheme(%q) returned false for bundled theme", entry.ID)
			}
			if entry.License != "MIT" && entry.License != "Apache-2.0" {
				t.Errorf("bundled theme %q has unexpected license %q", entry.ID, entry.License)
			}
			if entry.FileCount <= 0 || entry.RawBytes <= 0 {
				t.Errorf("bundled theme %q missing file/size stats: files=%d rawBytes=%d", entry.ID, entry.FileCount, entry.RawBytes)
			}
		} else {
			onDemandCount++
			if !wantOnDemand[entry.ID] {
				t.Errorf("unexpected non-bundled theme %q", entry.ID)
			}
			if HasTheme(entry.ID) {
				t.Errorf("HasTheme(%q) returned true for non-bundled theme", entry.ID)
			}
			if _, _, ok := OpenThemeFile(entry.ID, "index.html"); ok {
				t.Errorf("OpenThemeFile(%q, index.html) unexpectedly succeeded for non-bundled theme", entry.ID)
			}
		}
	}
	if bundledCount != 15 || onDemandCount != 4 {
		t.Fatalf("expected 15 bundled + 4 on-demand themes, got %d + %d", bundledCount, onDemandCount)
	}

	m.Themes[0].Name = "mutated"
	if len(m.Themes[0].Tags) > 0 {
		m.Themes[0].Tags[0] = "mutated"
	}
	if m.Themes[0].Description != nil {
		m.Themes[0].Description["en"] = "mutated"
	}
	fresh := ThemeList()
	if fresh[0].Name == "mutated" || (len(fresh[0].Tags) > 0 && fresh[0].Tags[0] == "mutated") || fresh[0].Description["en"] == "mutated" {
		t.Fatalf("Manifest/ThemeList returned aliased mutable state")
	}
}

func TestBundledThemesContainValidIndexAndAssets(t *testing.T) {
	paths := ListBundlePaths()
	if len(paths) == 0 {
		t.Fatalf("expected non-empty bundle paths")
	}
	hasAssetsPrefix := make(map[string]bool)
	for _, p := range paths {
		if strings.HasPrefix(p, "themes/") {
			parts := strings.SplitN(p, "/", 4)
			if len(parts) >= 4 && parts[2] == "assets" {
				hasAssetsPrefix[parts[1]] = true
			}
		}
	}

	for _, entry := range ThemeList() {
		if !entry.Bundled {
			continue
		}
		htmlBytes, ct, ok := OpenThemeFile(entry.ID, "index.html")
		if !ok {
			t.Fatalf("OpenThemeFile(%q, index.html) failed", entry.ID)
		}
		if ct != "text/html; charset=utf-8" {
			t.Errorf("theme %q index.html content-type = %q", entry.ID, ct)
		}
		lower := strings.ToLower(string(htmlBytes))
		if !strings.Contains(lower, "<html") && !strings.Contains(lower, "<!doctype") {
			t.Errorf("theme %q index.html does not look like valid HTML", entry.ID)
		}

		defaultBytes, _, okDefault := OpenThemeFile(entry.ID, "")
		if !okDefault || !bytes.Equal(defaultBytes, htmlBytes) {
			t.Errorf("OpenThemeFile(%q, \"\") should resolve to index.html", entry.ID)
		}

		htmlBytes[0] = 'X'
		againBytes, _, okAgain := OpenThemeFile(entry.ID, "/index.html")
		if !okAgain || againBytes[0] == 'X' {
			t.Errorf("OpenThemeFile(%q) returned mutable aliased slice", entry.ID)
		}

		if entry.ID != "official-default" && !hasAssetsPrefix[entry.ID] {
			t.Errorf("bundled community theme %q has no assets/ files in archive", entry.ID)
		}
	}
}

func TestSharedAssetsLoadCleanly(t *testing.T) {
	jpFlag, ct, ok := OpenSharedFile("/flags/jp.svg")
	if !ok || ct != "image/svg+xml" || !strings.Contains(strings.ToLower(string(jpFlag)), "<svg") {
		t.Fatalf("failed loading shared /flags/jp.svg: ok=%v ct=%q len=%d", ok, ct, len(jpFlag))
	}

	osIcon, ct, ok := OpenSharedFile("/os-icons/os-debian.svg")
	if !ok || ct != "image/svg+xml" || !strings.Contains(strings.ToLower(string(osIcon)), "<svg") {
		t.Fatalf("failed loading shared /os-icons/os-debian.svg: ok=%v ct=%q len=%d", ok, ct, len(osIcon))
	}

	worldJSON, ct, ok := OpenSharedFile("files/world.zh.json")
	if !ok || ct != "application/json; charset=utf-8" || !json.Valid(worldJSON) {
		t.Fatalf("failed loading shared files/world.zh.json: ok=%v ct=%q len=%d", ok, ct, len(worldJSON))
	}

	var foundJS, foundCSS bool
	for _, p := range ListBundlePaths() {
		if !strings.HasPrefix(p, "shared/static/") {
			continue
		}
		rel := strings.TrimPrefix(p, "shared/")
		data, mediaType, ok := OpenSharedFile(rel)
		if !ok || len(data) == 0 {
			t.Fatalf("OpenSharedFile(%q) failed", rel)
		}
		if strings.HasSuffix(rel, ".js") && mediaType == "application/javascript; charset=utf-8" {
			foundJS = true
		}
		if strings.HasSuffix(rel, ".css") && mediaType == "text/css; charset=utf-8" {
			foundCSS = true
		}
	}
	if !foundJS || !foundCSS {
		t.Fatalf("expected built official panel JS and CSS under shared/static/, got js=%v css=%v", foundJS, foundCSS)
	}
}

func TestPathTraversalRejected(t *testing.T) {
	badThemeIDs := []string{
		"",
		"../shared",
		"emerald/..",
		"emerald\\x",
		"foo/bar",
		"bad id",
	}
	for _, id := range badThemeIDs {
		if HasTheme(id) {
			t.Errorf("HasTheme(%q) should be false", id)
		}
		if _, _, ok := OpenThemeFile(id, "index.html"); ok {
			t.Errorf("OpenThemeFile(%q, index.html) should fail", id)
		}
	}

	badRelPaths := []string{
		"../official-default/index.html",
		"assets/../../index.html",
		"/../shared/flags/jp.svg",
		"..\\index.html",
		"assets\\index.js",
		"index.html\x00.txt",
		"..",
	}
	for _, rel := range badRelPaths {
		if _, _, ok := OpenThemeFile("emerald", rel); ok {
			t.Errorf("OpenThemeFile(emerald, %q) should reject traversal", rel)
		}
		if _, _, ok := OpenSharedFile(rel); ok {
			t.Errorf("OpenSharedFile(%q) should reject traversal", rel)
		}
	}
	if _, _, ok := OpenSharedFile(""); ok {
		t.Errorf("OpenSharedFile(\"\") should be false")
	}
}

func TestThirdPartyNoticesPresent(t *testing.T) {
	raw, err := os.ReadFile("THIRD_PARTY_NOTICES.txt")
	if err != nil {
		t.Fatalf("read THIRD_PARTY_NOTICES.txt: %v", err)
	}
	txt := string(raw)
	for _, entry := range ThemeList() {
		if !entry.Bundled {
			continue
		}
		if !strings.Contains(txt, entry.Repo) {
			t.Errorf("THIRD_PARTY_NOTICES.txt missing attribution for %s (%s)", entry.ID, entry.Repo)
		}
	}
}

func TestRHP2LazyPerChunkDecodingAndDedup(t *testing.T) {
	store, err := parseBundleStore(embeddedBundle)
	if err != nil {
		t.Fatalf("parseBundleStore: %v", err)
	}
	if store.legacyFiles != nil {
		t.Fatalf("expected embedded bundle to use indexed RHP2 format, got legacy RHPK")
	}
	if got := store.decodedChunkCount(); got != 0 {
		t.Fatalf("expected 0 decoded chunks after index parse, got %d", got)
	}

	// Opening official-default/index.html must decode ONLY its single tiny chunk.
	html, ok := store.readFile("themes/official-default/index.html")
	if !ok || len(html) == 0 {
		t.Fatalf("readFile(themes/official-default/index.html) failed")
	}
	if got := store.decodedChunkCount(); got != 1 {
		t.Fatalf("expected exactly 1 decoded chunk after opening official-default/index.html, got %d", got)
	}

	// Opening a deduplicated Inter woff2 (stored RAW) must decode 0 additional compressed chunks,
	// and all 5 theme copies must point to the exact same (chunkIdx, blobOff, blobLen).
	fontPaths := []string{
		"themes/anotherluminaplus/assets/inter-latin-ext-wght-normal-DO1Apj_S.woff2",
		"themes/junimo/assets/inter-latin-ext-wght-normal-DO1Apj_S.woff2",
		"themes/luminalite/assets/inter-latin-ext-wght-normal-DO1Apj_S.woff2",
		"themes/luminaplus/assets/inter-latin-ext-wght-normal-DO1Apj_S.woff2",
		"themes/sao/assets/inter-latin-ext-wght-normal-DO1Apj_S.woff2",
	}
	firstLoc, ok := store.entries[fontPaths[0]]
	if !ok {
		t.Fatalf("missing expected font entry %s", fontPaths[0])
	}
	firstBytes, ok := store.readFile(fontPaths[0])
	if !ok || len(firstBytes) == 0 {
		t.Fatalf("readFile(%s) failed", fontPaths[0])
	}
	for _, p := range fontPaths[1:] {
		loc, ok := store.entries[p]
		if !ok {
			t.Fatalf("missing deduplicated font entry %s", p)
		}
		if loc != firstLoc {
			t.Fatalf("expected %s to share content-addressed blob %+v, got %+v", p, firstLoc, loc)
		}
		gotBytes, ok := store.readFile(p)
		if !ok || !bytes.Equal(gotBytes, firstBytes) {
			t.Fatalf("content mismatch for deduplicated font %s", p)
		}
	}
	if got := store.decodedChunkCount(); got != 1 {
		t.Fatalf("expected RAW woff2 reads not to decode compressed chunks, decoded=%d", got)
	}

	// Deduplicated compressible JS must also share the same content-addressed entry.
	r1, ok1 := store.entries["themes/anotherluminaplus/assets/react-CXxcg5zG.js"]
	r2, ok2 := store.entries["themes/luminalite/assets/react-CXxcg5zG.js"]
	if !ok1 || !ok2 || r1 != r2 {
		t.Fatalf("expected react-CXxcg5zG.js to be deduplicated: ok=(%v,%v) loc=(%+v,%+v)", ok1, ok2, r1, r2)
	}

	// Concurrent reads across multiple themes must be race-free.
	var wg sync.WaitGroup
	for _, id := range []string{"official-default", "emerald", "horizon", "crt", "win2000"} {
		themeID := id
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < 4; i++ {
				if data, ok := store.readFile("themes/" + themeID + "/index.html"); !ok || len(data) == 0 {
					t.Errorf("concurrent read failed for %s", themeID)
				}
			}
		}()
	}
	wg.Wait()
}

func TestLegacyGzipRHPKFallback(t *testing.T) {
	var raw bytes.Buffer
	raw.WriteString(packedAssetMagic)
	writeEntry := func(name string, body []byte) {
		var hdr [4]byte
		binary.BigEndian.PutUint32(hdr[:], uint32(len(name)))
		raw.Write(hdr[:])
		raw.WriteString(name)
		binary.BigEndian.PutUint32(hdr[:], uint32(len(body)))
		raw.Write(hdr[:])
		raw.Write(body)
	}
	writeEntry("themes/official-default/index.html", []byte("<!doctype html><title>legacy</title>"))
	writeEntry("shared/flags/jp.svg", []byte("<svg/>"))

	var gz bytes.Buffer
	zw := gzip.NewWriter(&gz)
	if _, err := zw.Write(raw.Bytes()); err != nil {
		t.Fatalf("gzip write: %v", err)
	}
	if err := zw.Close(); err != nil {
		t.Fatalf("gzip close: %v", err)
	}

	store, err := parseBundleStore(gz.String())
	if err != nil {
		t.Fatalf("parseBundleStore(legacy gzip): %v", err)
	}
	got, ok := store.readFile("themes/official-default/index.html")
	if !ok || string(got) != "<!doctype html><title>legacy</title>" {
		t.Fatalf("unexpected legacy read: ok=%v got=%q", ok, string(got))
	}
}
