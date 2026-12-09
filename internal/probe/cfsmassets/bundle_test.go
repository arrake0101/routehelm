package cfsmassets

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"os"
	"sort"
	"strings"
	"sync"
	"testing"

	"github.com/ulikunitz/xz/lzma"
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

func buildTestRHP2(t *testing.T, files map[string][]byte) string {
	t.Helper()
	paths := make([]string, 0, len(files))
	for p := range files {
		paths = append(paths, p)
	}
	sort.Strings(paths)

	type blobInfo struct {
		data  []byte
		paths []string
	}
	byHash := map[[32]byte]*blobInfo{}
	var hashOrder [][32]byte
	for _, p := range paths {
		h := sha256.Sum256(files[p])
		if _, exists := byHash[h]; !exists {
			byHash[h] = &blobInfo{data: files[p]}
			hashOrder = append(hashOrder, h)
		}
		byHash[h].paths = append(byHash[h].paths, p)
	}

	type chunkSpec struct {
		codec   uint8
		rawLen  uint32
		payload []byte
	}
	type loc struct {
		chunkIdx uint32
		blobOff  uint32
		blobLen  uint32
	}
	var chunks []chunkSpec
	locs := map[[32]byte]loc{}

	// Encode chunk 0 as RAW (for small/binary files), chunk 1 as LZMA1, chunk 2 as GZIP.
	var rawChunk, lzmaChunk, gzChunk bytes.Buffer
	var rawHashes, lzmaHashes, gzHashes [][32]byte
	for i, h := range hashOrder {
		b := byHash[h]
		switch i % 3 {
		case 0:
			locs[h] = loc{chunkIdx: 0, blobOff: uint32(rawChunk.Len()), blobLen: uint32(len(b.data))}
			rawChunk.Write(b.data)
			rawHashes = append(rawHashes, h)
		case 1:
			locs[h] = loc{chunkIdx: 1, blobOff: uint32(lzmaChunk.Len()), blobLen: uint32(len(b.data))}
			lzmaChunk.Write(b.data)
			lzmaHashes = append(lzmaHashes, h)
		case 2:
			locs[h] = loc{chunkIdx: 2, blobOff: uint32(gzChunk.Len()), blobLen: uint32(len(b.data))}
			gzChunk.Write(b.data)
			gzHashes = append(gzHashes, h)
		}
	}
	_ = rawHashes
	_ = lzmaHashes
	_ = gzHashes

	chunks = append(chunks, chunkSpec{
		codec:   rhp2CodecRaw,
		rawLen:  uint32(rawChunk.Len()),
		payload: rawChunk.Bytes(),
	})

	var lzBuf bytes.Buffer
	dictCap := lzmaChunk.Len()
	if dictCap < lzma.MinDictCap {
		dictCap = lzma.MinDictCap
	}
	lw, err := (lzma.WriterConfig{DictCap: dictCap}).NewWriter(&lzBuf)
	if err != nil {
		t.Fatalf("lzma writer: %v", err)
	}
	if _, err := lw.Write(lzmaChunk.Bytes()); err != nil {
		t.Fatalf("lzma write: %v", err)
	}
	if err := lw.Close(); err != nil {
		t.Fatalf("lzma close: %v", err)
	}
	chunks = append(chunks, chunkSpec{
		codec:   rhp2CodecLZMA1,
		rawLen:  uint32(lzmaChunk.Len()),
		payload: lzBuf.Bytes(),
	})

	var gzBuf bytes.Buffer
	zw := gzip.NewWriter(&gzBuf)
	if _, err := zw.Write(gzChunk.Bytes()); err != nil {
		t.Fatalf("gzip write: %v", err)
	}
	if err := zw.Close(); err != nil {
		t.Fatalf("gzip close: %v", err)
	}
	chunks = append(chunks, chunkSpec{
		codec:   rhp2CodecGzip,
		rawLen:  uint32(gzChunk.Len()),
		payload: gzBuf.Bytes(),
	})

	entryTableSize := 0
	for _, p := range paths {
		entryTableSize += 2 + len(p) + 12
	}
	dataOff := uint32(12 + len(chunks)*13 + entryTableSize)

	var out bytes.Buffer
	out.WriteString(packedAssetV2Magic)
	_ = binary.Write(&out, binary.BigEndian, uint32(len(chunks)))
	_ = binary.Write(&out, binary.BigEndian, uint32(len(paths)))
	for _, ch := range chunks {
		out.WriteByte(ch.codec)
		_ = binary.Write(&out, binary.BigEndian, dataOff)
		_ = binary.Write(&out, binary.BigEndian, uint32(len(ch.payload)))
		_ = binary.Write(&out, binary.BigEndian, ch.rawLen)
		dataOff += uint32(len(ch.payload))
	}
	for _, p := range paths {
		h := sha256.Sum256(files[p])
		l := locs[h]
		_ = binary.Write(&out, binary.BigEndian, uint16(len(p)))
		out.WriteString(p)
		_ = binary.Write(&out, binary.BigEndian, l.chunkIdx)
		_ = binary.Write(&out, binary.BigEndian, l.blobOff)
		_ = binary.Write(&out, binary.BigEndian, l.blobLen)
	}
	for _, ch := range chunks {
		out.Write(ch.payload)
	}
	return out.String()
}

func TestCFSMAssets_ByteIdenticalRoundTrip(t *testing.T) {
	// 1. Synthetic multi-codec + deduplicated RHP2 round-trip against exact source bytes.
	sharedFont := bytes.Repeat([]byte{0x77, 0x4f, 0x46, 0x32, 0x00, 0x01, 0x02, 0x03}, 512)
	sharedJS := bytes.Repeat([]byte("export const reactRuntime = 1;\n"), 256)
	source := map[string][]byte{
		"themes/official-default/index.html": []byte("<!doctype html><html>official</html>"),
		"themes/alpha/index.html":            []byte("<!doctype html><html>alpha</html>"),
		"themes/alpha/assets/inter.woff2":    sharedFont,
		"themes/alpha/assets/react.js":       sharedJS,
		"themes/beta/index.html":             []byte("<!doctype html><html>beta</html>"),
		"themes/beta/assets/inter.woff2":     sharedFont,
		"themes/beta/assets/react.js":        sharedJS,
		"shared/flags/jp.svg":                []byte("<svg viewBox='0 0 10 10'><circle cx='5' cy='5' r='3'/></svg>"),
		"shared/static/app.css":              bytes.Repeat([]byte("body{color:#fff}\n"), 128),
	}

	rawRHP2 := buildTestRHP2(t, source)
	store, err := parseBundleStore(rawRHP2)
	if err != nil {
		t.Fatalf("parseBundleStore(test RHP2): %v", err)
	}
	if len(store.sortedPaths) != len(source) {
		t.Fatalf("entry count mismatch: got %d want %d", len(store.sortedPaths), len(source))
	}
	for p, want := range source {
		got, ok := store.readFile(p)
		if !ok {
			t.Fatalf("readFile(%s) failed", p)
		}
		if !bytes.Equal(got, want) {
			t.Fatalf("byte mismatch for %s: got %d B want %d B", p, len(got), len(want))
		}
	}

	// 2. Verify every single file in the embedded production CFSM bundle decodes cleanly and
	// matches manifest.json per-theme file counts and exact byte totals.
	allPaths := ListBundlePaths()
	if len(allPaths) == 0 {
		t.Fatalf("ListBundlePaths returned empty")
	}
	themeCounts := map[string]int{}
	themeBytes := map[string]int64{}
	var sharedStaticCount int
	var sharedStaticBytes int64

	for _, fullPath := range allPaths {
		var data []byte
		var ok bool
		if strings.HasPrefix(fullPath, "themes/") {
			rest := strings.TrimPrefix(fullPath, "themes/")
			slash := strings.IndexByte(rest, '/')
			if slash <= 0 {
				t.Fatalf("malformed theme path %q", fullPath)
			}
			themeID, rel := rest[:slash], rest[slash+1:]
			data, _, ok = OpenThemeFile(themeID, rel)
			if !ok {
				t.Fatalf("OpenThemeFile(%q, %q) failed", themeID, rel)
			}
			themeCounts[themeID]++
			themeBytes[themeID] += int64(len(data))
		} else if strings.HasPrefix(fullPath, "shared/") {
			rel := strings.TrimPrefix(fullPath, "shared/")
			data, _, ok = OpenSharedFile(rel)
			if !ok {
				t.Fatalf("OpenSharedFile(%q) failed", rel)
			}
			if strings.HasPrefix(fullPath, "shared/static/") {
				sharedStaticCount++
				sharedStaticBytes += int64(len(data))
			}
		} else {
			t.Fatalf("unexpected bundle path prefix: %q", fullPath)
		}
	}

	for _, entry := range ThemeList() {
		if !entry.Bundled {
			continue
		}
		gotCount := themeCounts[entry.ID]
		gotBytes := themeBytes[entry.ID]
		if entry.ID == "official-default" {
			gotCount += sharedStaticCount
			gotBytes += sharedStaticBytes
		}
		if gotCount != entry.FileCount || gotBytes != entry.RawBytes {
			t.Errorf("theme %q manifest stats mismatch: decoded (%d files, %d B) vs manifest (%d files, %d B)",
				entry.ID, gotCount, gotBytes, entry.FileCount, entry.RawBytes)
		}
	}
}

func BenchmarkCFSMAssets_OpenOfficialIndex(b *testing.B) {
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		store, err := parseBundleStore(embeddedBundle)
		if err != nil {
			b.Fatalf("parseBundleStore: %v", err)
		}
		data, ok := store.readFile("themes/official-default/index.html")
		if !ok || len(data) == 0 {
			b.Fatalf("readFile(themes/official-default/index.html) failed")
		}
	}
}
