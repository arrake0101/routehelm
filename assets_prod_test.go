//go:build production

package routehelm

import (
	"io/fs"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/wailsapp/wails/v3/pkg/application"
)

func TestProductionFrontendAssets_AssetFileServerFS(t *testing.T) {
	_, errBin := prodFrontendPack.Open("frontend/dist-embed/assets.rhpack.bin")
	_, errGz := prodFrontendPack.Open("frontend/dist-embed/assets.rhpack.gz")
	if errBin != nil && errGz != nil {
		t.Skip("frontend/dist-embed/assets.rhpack.{bin,gz} not built yet")
	}

	handler := application.AssetFileServerFS(FrontendAssets)

	rootRec := httptest.NewRecorder()
	handler.ServeHTTP(rootRec, httptest.NewRequest(http.MethodGet, "/", nil))
	if rootRec.Code != http.StatusOK || !strings.Contains(rootRec.Body.String(), "<div id=\"root\">") {
		t.Fatalf("GET / status=%d bodyLen=%d", rootRec.Code, rootRec.Body.Len())
	}

	entries, err := fs.ReadDir(FrontendAssets, "frontend/dist/assets")
	if err != nil {
		t.Fatalf("ReadDir assets: %v", err)
	}
	var jsName string
	for _, entry := range entries {
		if !entry.IsDir() && strings.HasSuffix(entry.Name(), ".js") {
			jsName = entry.Name()
			break
		}
	}
	if jsName == "" {
		t.Fatalf("no JS chunk found in embedded production pack")
	}

	wantBytes, err := fs.ReadFile(FrontendAssets, "frontend/dist/assets/"+jsName)
	if err != nil {
		t.Fatalf("ReadFile %s: %v", jsName, err)
	}

	jsRec := httptest.NewRecorder()
	handler.ServeHTTP(jsRec, httptest.NewRequest(http.MethodGet, "/assets/"+jsName, nil))
	if jsRec.Code != http.StatusOK {
		t.Fatalf("GET /assets/%s status=%d", jsName, jsRec.Code)
	}
	if jsRec.Body.Len() != len(wantBytes) || jsRec.Body.String() != string(wantBytes) {
		t.Fatalf("GET /assets/%s byte mismatch: got %d want %d", jsName, jsRec.Body.Len(), len(wantBytes))
	}
}
