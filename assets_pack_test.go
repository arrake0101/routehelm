package routehelm

import (
	"bytes"
	"compress/gzip"
	"encoding/binary"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"testing"
	"testing/fstest"

	"github.com/wailsapp/wails/v3/pkg/application"
)

func buildTestPack(t *testing.T, entries map[string][]byte) []byte {
	t.Helper()
	var raw bytes.Buffer
	raw.WriteString(packedAssetMagic)
	var hdr [4]byte
	for name, body := range entries {
		binary.BigEndian.PutUint32(hdr[:], uint32(len(name)))
		raw.Write(hdr[:])
		raw.WriteString(name)
		binary.BigEndian.PutUint32(hdr[:], uint32(len(body)))
		raw.Write(hdr[:])
		raw.Write(body)
	}
	var gz bytes.Buffer
	zw, err := gzip.NewWriterLevel(&gz, gzip.BestCompression)
	if err != nil {
		t.Fatalf("gzip writer: %v", err)
	}
	if _, err := zw.Write(raw.Bytes()); err != nil {
		t.Fatalf("gzip write: %v", err)
	}
	if err := zw.Close(); err != nil {
		t.Fatalf("gzip close: %v", err)
	}
	return gz.Bytes()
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
