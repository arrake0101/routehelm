package routehelm

import (
	"bytes"
	"compress/gzip"
	"encoding/binary"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"sort"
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
