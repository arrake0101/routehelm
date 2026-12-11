package routehelm

import (
	"bytes"
	"compress/gzip"
	"encoding/binary"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/ulikunitz/xz/lzma"
	"github.com/wailsapp/wails/v3/pkg/application"
)

func buildRawRHPK(entries map[string][]byte) []byte {
	names := make([]string, 0, len(entries))
	for name := range entries {
		names = append(names, name)
	}
	sort.Strings(names)
	var raw bytes.Buffer
	raw.WriteString(packedAssetMagic)
	var hdr [4]byte
	for _, name := range names {
		body := entries[name]
		binary.BigEndian.PutUint32(hdr[:], uint32(len(name)))
		raw.Write(hdr[:])
		raw.WriteString(name)
		binary.BigEndian.PutUint32(hdr[:], uint32(len(body)))
		raw.Write(hdr[:])
		raw.Write(body)
	}
	return raw.Bytes()
}

func buildTestPack(t *testing.T, entries map[string][]byte) []byte {
	t.Helper()
	raw := buildRawRHPK(entries)
	var gz bytes.Buffer
	zw, err := gzip.NewWriterLevel(&gz, gzip.BestCompression)
	if err != nil {
		t.Fatalf("gzip writer: %v", err)
	}
	if _, err := zw.Write(raw); err != nil {
		t.Fatalf("gzip write: %v", err)
	}
	if err := zw.Close(); err != nil {
		t.Fatalf("gzip close: %v", err)
	}
	return gz.Bytes()
}

func buildTestLZMA1Pack(t *testing.T, entries map[string][]byte, withRHLZHeader bool) []byte {
	t.Helper()
	raw := buildRawRHPK(entries)
	dictCap := 3 << 20
	if len(raw) < dictCap {
		dictCap = len(raw)
	}
	if dictCap < lzma.MinDictCap {
		dictCap = lzma.MinDictCap
	}
	var out bytes.Buffer
	if withRHLZHeader {
		out.WriteString(packedLZMAHeaderMagic)
		var sz [4]byte
		binary.BigEndian.PutUint32(sz[:], uint32(len(raw)))
		out.Write(sz[:])
	}
	cfg := lzma.WriterConfig{DictCap: dictCap}
	if !withRHLZHeader {
		cfg.Size = int64(len(raw))
	}
	lw, err := cfg.NewWriter(&out)
	if err != nil {
		t.Fatalf("lzma writer: %v", err)
	}
	if _, err := lw.Write(raw); err != nil {
		t.Fatalf("lzma write: %v", err)
	}
	if err := lw.Close(); err != nil {
		t.Fatalf("lzma close: %v", err)
	}
	return out.Bytes()
}

func TestLazyPackedFS_ConformanceAndSubFS(t *testing.T) {
	pack := buildTestPack(t, map[string][]byte{
		"frontend/dist/index.html":           []byte("<!doctype html><html></html>"),
		"frontend/dist/assets/index-abc.js":  []byte("console.log('ok');"),
		"frontend/dist/assets/style-def.css": []byte("body{margin:0}"),
		"frontend/dist/favicon.svg":          []byte("<svg/>"),
	})
	src := fstest.MapFS{
		"frontend/dist-embed/assets.rhpack.gz": &fstest.MapFile{Data: pack},
	}
	pfs := newLazyPackedFS(src, "frontend/dist-embed/assets.rhpack.gz")

	if err := fstest.TestFS(pfs,
		"frontend/dist/index.html",
		"frontend/dist/assets/index-abc.js",
		"frontend/dist/assets/style-def.css",
		"frontend/dist/favicon.svg",
	); err != nil {
		t.Fatalf("fstest.TestFS(pfs): %v", err)
	}

	sub, err := fs.Sub(pfs, "frontend/dist")
	if err != nil {
		t.Fatalf("fs.Sub: %v", err)
	}
	if err := fstest.TestFS(sub, "index.html", "assets/index-abc.js", "assets/style-def.css", "favicon.svg"); err != nil {
		t.Fatalf("fstest.TestFS(sub): %v", err)
	}
	got, err := fs.ReadFile(sub, "assets/index-abc.js")
	if err != nil || string(got) != "console.log('ok');" {
		t.Fatalf("unexpected read: %q err=%v", string(got), err)
	}
}

func TestLazyPackedFS_MissingPackReturnsEmptyFS(t *testing.T) {
	pfs := newLazyPackedFS(fstest.MapFS{}, "frontend/dist-embed/assets.rhpack.gz")
	if _, err := pfs.Open("frontend/dist/index.html"); err == nil {
		t.Fatalf("expected not-exist error when pack is absent")
	}
}

func TestLazyPackedFS_AssetFileServerFS(t *testing.T) {
	pack := buildTestPack(t, map[string][]byte{
		"frontend/dist/index.html":          []byte("<!doctype html><html><body>ok</body></html>"),
		"frontend/dist/assets/index-abc.js": []byte("export const ok = 1;"),
	})
	src := fstest.MapFS{
		"frontend/dist-embed/assets.rhpack.gz": &fstest.MapFile{Data: pack},
	}
	handler := application.AssetFileServerFS(newLazyPackedFS(src, "frontend/dist-embed/assets.rhpack.gz"))

	rootRec := httptest.NewRecorder()
	handler.ServeHTTP(rootRec, httptest.NewRequest(http.MethodGet, "/", nil))
	if rootRec.Code != http.StatusOK || rootRec.Body.String() != "<!doctype html><html><body>ok</body></html>" {
		t.Fatalf("GET / status=%d body=%q", rootRec.Code, rootRec.Body.String())
	}

	jsRec := httptest.NewRecorder()
	handler.ServeHTTP(jsRec, httptest.NewRequest(http.MethodGet, "/assets/index-abc.js", nil))
	if jsRec.Code != http.StatusOK || jsRec.Body.String() != "export const ok = 1;" {
		t.Fatalf("GET /assets/index-abc.js status=%d body=%q", jsRec.Code, jsRec.Body.String())
	}
}

func TestLazyPackedFS_LZMA1AndDualMagicFallback(t *testing.T) {
	entries := map[string][]byte{
		"frontend/dist/index.html":           []byte("<!doctype html><html><body>lzma</body></html>"),
		"frontend/dist/assets/index-abc.js":  bytes.Repeat([]byte("export const ok = 42;\n"), 128),
		"frontend/dist/assets/style-def.css": []byte("body{margin:0;background:#111}"),
		"frontend/dist/favicon.svg":          []byte("<svg viewBox='0 0 16 16'/>"),
	}

	cases := []struct {
		name string
		path string
		data []byte
	}{
		{"rhlz-lzma1", "frontend/dist-embed/assets.rhpack.bin", buildTestLZMA1Pack(t, entries, true)},
		{"raw-lzma1", "frontend/dist-embed/assets.rhpack.bin", buildTestLZMA1Pack(t, entries, false)},
		{"gzip-fallback", "frontend/dist-embed/assets.rhpack.gz", buildTestPack(t, entries)},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			src := fstest.MapFS{tc.path: &fstest.MapFile{Data: tc.data}}
			pfs := newLazyPackedFS(src, "frontend/dist-embed/assets.rhpack.bin", "frontend/dist-embed/assets.rhpack.gz")
			if err := fstest.TestFS(pfs,
				"frontend/dist/index.html",
				"frontend/dist/assets/index-abc.js",
				"frontend/dist/assets/style-def.css",
				"frontend/dist/favicon.svg",
			); err != nil {
				t.Fatalf("fstest.TestFS(%s): %v", tc.name, err)
			}
			for path, want := range entries {
				got, err := fs.ReadFile(pfs, path)
				if err != nil {
					t.Fatalf("ReadFile(%s): %v", path, err)
				}
				if !bytes.Equal(got, want) {
					t.Fatalf("content mismatch for %s: got %d B want %d B", path, len(got), len(want))
				}
			}
		})
	}
}

func TestLazyPackedFS_InvalidHeadersRejected(t *testing.T) {
	badPayloads := [][]byte{
		{},
		{0x00},
		[]byte("BAD!"),
		append([]byte("RHLZ"), 0, 0, 0, 0), // zero rawLen
		append([]byte("RHLZ"), 0xff, 0xff, 0xff, 0xff),
		append([]byte("RHLZ"), 0, 0, 0, 10, 0x5d, 0x00), // truncated LZMA stream
	}
	for i, payload := range badPayloads {
		src := fstest.MapFS{"pack.bin": &fstest.MapFile{Data: payload}}
		pfs := newLazyPackedFS(src, "pack.bin")
		if _, err := pfs.Open("frontend/dist/index.html"); err == nil {
			t.Fatalf("case %d: expected error for malformed payload, got nil", i)
		}
	}
}

func TestLazyPackedFS_ByteIdenticalRoundTrip(t *testing.T) {
	// 1. Deterministic multi-type source tree round-trip through RHLZ+LZMA1, raw LZMA1, and gzip.
	pseudoRand := make([]byte, 4096)
	var x uint32 = 0x12345678
	for i := range pseudoRand {
		x ^= x << 13
		x ^= x >> 17
		x ^= x << 5
		pseudoRand[i] = byte(x)
	}
	source := map[string][]byte{
		"frontend/dist/index.html":           []byte("<!doctype html><html><head><meta charset=\"utf-8\"></head><body><div id=\"root\"></div></body></html>"),
		"frontend/dist/assets/index-001.js":  bytes.Repeat([]byte("export function boot(x){return x*2+1;}\n"), 1024),
		"frontend/dist/assets/style-002.css": bytes.Repeat([]byte(".rh-card{display:flex;gap:8px;padding:12px}\n"), 512),
		"frontend/dist/assets/bin-003.wasm":  pseudoRand,
		"frontend/dist/assets/empty.txt":     {},
		"frontend/dist/nested/deep/data.json": []byte(`{"ok":true,"items":[1,2,3]}`),
	}

	packs := []struct {
		name string
		path string
		data []byte
	}{
		{"rhlz-lzma1", "frontend/dist-embed/assets.rhpack.bin", buildTestLZMA1Pack(t, source, true)},
		{"raw-lzma1", "frontend/dist-embed/assets.rhpack.bin", buildTestLZMA1Pack(t, source, false)},
		{"gzip-fallback", "frontend/dist-embed/assets.rhpack.gz", buildTestPack(t, source)},
	}
	for _, tc := range packs {
		t.Run(tc.name, func(t *testing.T) {
			pfs := newLazyPackedFS(fstest.MapFS{tc.path: &fstest.MapFile{Data: tc.data}}, tc.path)
			if err := pfs.load(); err != nil {
				t.Fatalf("load: %v", err)
			}
			if len(pfs.files) != len(source) {
				t.Fatalf("file count mismatch: got %d want %d", len(pfs.files), len(source))
			}
			for name, want := range source {
				got, err := fs.ReadFile(pfs, name)
				if err != nil {
					t.Fatalf("ReadFile(%s): %v", name, err)
				}
				if !bytes.Equal(got, want) {
					t.Fatalf("byte mismatch for %s: got %d B want %d B", name, len(got), len(want))
				}
			}
		})
	}

	// 2. When a built frontend/dist and embedded pack both exist on disk, verify every single file
	// in frontend/dist matches the unpacked bundle byte-for-byte.
	var packFile string
	for _, cand := range []string{"frontend/dist-embed/assets.rhpack.bin", "frontend/dist-embed/assets.rhpack.gz"} {
		if _, err := os.Stat(cand); err == nil {
			packFile = cand
			break
		}
	}
	if packFile == "" {
		return
	}
	distFiles := map[string][]byte{}
	_ = filepath.WalkDir("frontend/dist", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		if d.Name() == ".gitkeep" {
			return nil
		}
		rel := filepath.ToSlash(p)
		// Standalone mock chunks stay in frontend/dist for `spec ui-check` / browser
		// preview, but emitPackedEmbedBundlePlugin intentionally omits them from the
		// embedded production pack.
		if strings.HasPrefix(rel, "frontend/dist/assets/standalone-") && strings.HasSuffix(rel, ".js") && !strings.Contains(strings.TrimPrefix(rel, "frontend/dist/assets/"), "/") {
			return nil
		}
		data, rerr := os.ReadFile(p)
		if rerr != nil {
			return rerr
		}
		distFiles[rel] = data
		return nil
	})
	if len(distFiles) == 0 {
		return
	}
	rawPack, err := os.ReadFile(packFile)
	if err != nil {
		t.Fatalf("read %s: %v", packFile, err)
	}
	pfs := newLazyPackedFS(fstest.MapFS{packFile: &fstest.MapFile{Data: rawPack}}, packFile)
	if err := pfs.load(); err != nil {
		t.Fatalf("load %s: %v", packFile, err)
	}
	for rel := range pfs.files {
		if strings.HasPrefix(rel, "frontend/dist/assets/standalone-") && strings.HasSuffix(rel, ".js") {
			t.Fatalf("standalone-only chunk leaked into embedded pack: %s", rel)
		}
	}
	if len(pfs.files) != len(distFiles) {
		t.Fatalf("disk pack file count %d != expected non-standalone frontend/dist count %d", len(pfs.files), len(distFiles))
	}
	for rel, want := range distFiles {
		got, err := fs.ReadFile(pfs, rel)
		if err != nil {
			t.Fatalf("ReadFile(%s): %v", rel, err)
		}
		if !bytes.Equal(got, want) {
			t.Fatalf("byte mismatch against frontend/dist for %s", rel)
		}
	}
}

func BenchmarkLazyPackedFS_Unpack(b *testing.B) {
	var packPath string
	var packData []byte
	for _, cand := range []string{"frontend/dist-embed/assets.rhpack.bin", "frontend/dist-embed/assets.rhpack.gz"} {
		if raw, err := os.ReadFile(cand); err == nil && len(raw) > 0 {
			packPath = cand
			packData = raw
			break
		}
	}
	if len(packData) == 0 {
		packPath = "frontend/dist-embed/assets.rhpack.bin"
		entries := map[string][]byte{
			"frontend/dist/index.html":          []byte("<!doctype html><html><body><div id=\"root\"></div></body></html>"),
			"frontend/dist/assets/index-app.js": []byte(strings.Repeat("export function render(n){return n+1;}\n", 12000)),
			"frontend/dist/assets/vendor-ui.js": []byte(strings.Repeat("const btn=(p)=>`<button>${p}</button>`;\n", 12000)),
			"frontend/dist/assets/index.css":    []byte(strings.Repeat(".rh-box{display:grid;gap:8px;margin:0}\n", 4000)),
		}
		raw := buildRawRHPK(entries)
		var out bytes.Buffer
		out.WriteString(packedLZMAHeaderMagic)
		var sz [4]byte
		binary.BigEndian.PutUint32(sz[:], uint32(len(raw)))
		out.Write(sz[:])
		lw, err := (lzma.WriterConfig{DictCap: 3 << 20}).NewWriter(&out)
		if err != nil {
			b.Fatalf("lzma writer: %v", err)
		}
		if _, err := lw.Write(raw); err != nil {
			b.Fatalf("lzma write: %v", err)
		}
		if err := lw.Close(); err != nil {
			b.Fatalf("lzma close: %v", err)
		}
		packData = out.Bytes()
	}

	src := fstest.MapFS{
		packPath: &fstest.MapFile{Data: packData},
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		pfs := newLazyPackedFS(src, packPath)
		if err := pfs.load(); err != nil {
			b.Fatalf("load: %v", err)
		}
	}
}
