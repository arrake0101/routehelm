package app

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"

	"routehelm/internal/config"
	"routehelm/internal/vault"
)

func TestHTTPBridgeEndToEndFlow(t *testing.T) {
	paths, err := config.ResolveHomePathsAt(t.TempDir())
	if err != nil {
		t.Fatalf("ResolveHomePathsAt: %v", err)
	}
	deps, err := NewDeps(paths)
	if err != nil {
		t.Fatalf("NewDeps: %v", err)
	}
	defer deps.Close()

	srv := httptest.NewServer(NewHTTPHandler(deps, nil))
	defer srv.Close()

	// 1. Health check & /wails/custom.js 200
	resp, err := http.Get(srv.URL + "/api/health")
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("health check failed: %v %+v", err, resp)
	}
	_ = resp.Body.Close()

	headResp, err := http.Head(srv.URL + "/wails/custom.js")
	if err != nil || headResp.StatusCode != http.StatusOK {
		t.Fatalf("HEAD /wails/custom.js failed: %v %+v", err, headResp)
	}
	_ = headResp.Body.Close()

	// 2. Store provider credential via VaultService RPC
	storeRes := callRPC(t, srv.URL, "VaultService.StoreCredential", StoreCredentialInput{
		Scope:  vault.ScopeProviders,
		Label:  "OpenCode Key",
		Kind:   vault.KindLLMAPIKey,
		Secret: "sk-live-bridge-test-987654321",
	}, http.StatusOK)
	credMap := storeRes["result"].(map[string]any)
	credRef := credMap["ref"].(string)
	if !strings.HasPrefix(credRef, "vault://providers/") {
		t.Fatalf("unexpected ref: %s", credRef)
	}

	// 3. Attempt high-risk SettingsService.Patch binding provider -> expect 200 with hitlCard
	prov := deps.Settings.GetSettings().Agent.Providers["opencode-go"]
	prov.SecretRef = credRef
	prov.Enabled = true
	hitlRes := callRPC(t, srv.URL, "SettingsService.Patch", config.PatchRequest{
		Caller: "agent",
		Ops:    []config.PatchOp{{Path: "agent.providers.opencode-go", Value: prov}},
	}, http.StatusOK)
	resObj := hitlRes["result"].(map[string]any)
	if applied, _ := resObj["applied"].(bool); applied {
		t.Fatalf("expected applied=false before HITL approval")
	}
	card := resObj["hitlCard"].(map[string]any)
	token := card["token"].(string)

	// 4. Approve HITL token -> persists settings.json
	_ = callRPC(t, srv.URL, "SettingsService.ApprovePatch", map[string]string{"token": token}, http.StatusOK)

	// 4b. Verify SaveRawJSON high-risk also returns 200 with hitlCard
	rawCfg, err := deps.Settings.GetRawJSON()
	if err != nil {
		t.Fatalf("GetRawJSON: %v", err)
	}
	rawModified := strings.Replace(rawCfg, `"channel": "stable"`, `"channel": "beta"`, 1)
	rawHitl := callRPC(t, srv.URL, "SettingsService.SaveRawJSON", map[string]string{
		"raw":    rawModified,
		"caller": "user",
	}, http.StatusOK)
	rawObj := rawHitl["result"].(map[string]any)
	if rawObj["hitlCard"] == nil {
		t.Fatalf("expected hitlCard on SaveRawJSON high-risk edit")
	}

	// 4c. Verify LogService.PublishClientAudit scrubs source & URL password with @
	auditRes := callRPC(t, srv.URL, "LogService.PublishClientAudit", map[string]string{
		"category": "alert",
		"level":    "warn",
		"source":   "sk-ant-api03-secretinsource999",
		"message":  "proxy=socks5://alice:P@ssw0rd!@1.2.3.4:1080",
	}, http.StatusOK)
	auditBytes, _ := json.Marshal(auditRes)
	if strings.Contains(string(auditBytes), "secretinsource999") || strings.Contains(string(auditBytes), "ssw0rd!") {
		t.Fatalf("PublishClientAudit leaked secret: %s", string(auditBytes))
	}

	// 4d. Verify VaultService.StoreCredential SSE emission scrubs CredentialMeta.Label
	evCh, unsub := deps.SubscribeEvents()
	defer unsub()
	_ = callRPC(t, srv.URL, "VaultService.StoreCredential", StoreCredentialInput{
		Scope:  vault.ScopeGeneric,
		Label:  "sk-ant-api03-secretinlabel999",
		Kind:   vault.KindGenericSecret,
		Secret: "TopSecretValue999!",
	}, http.StatusOK)
	ev := <-evCh
	evBytes, _ := json.Marshal(ev)
	if strings.Contains(string(evBytes), "secretinlabel999") {
		t.Fatalf("SSE event leaked secret in struct label: %s", string(evBytes))
	}

	// 4e. Verify ImportThemeSlice rejects vault:// / personal path injection -> 400 and ExportThemeSlice still works
	_ = callRPC(t, srv.URL, "SettingsService.ImportThemeSlice", map[string]string{
		"rawJson": `{"schemaVersion":2,"name":"vault://ssh/leak","author":"C:\\Users\\Alice\\secret","mode":"dark","appearance":{"mode":"dark","theme":"vault://ssh/leak","density":"balanced","radius":8}}`,
	}, http.StatusBadRequest)

	// 5. Attempt to delete referenced credential -> expect 409 credential_in_use
	_ = callRPC(t, srv.URL, "VaultService.DeleteCredential", map[string]string{"ref": credRef}, http.StatusConflict)

	// 6. Export theme slice -> must contain zero vault:// or secret
	sliceRes := callRPC(t, srv.URL, "SettingsService.ExportThemeSlice", map[string]any{}, http.StatusOK)
	sliceBytes, _ := json.Marshal(sliceRes)
	if strings.Contains(string(sliceBytes), "vault://") || strings.Contains(string(sliceBytes), "sk-live") {
		t.Fatalf("theme slice leaked sensitive data: %s", string(sliceBytes))
	}

	// 7. Verify index.html injection in headless asset serving
	mockFS := fstest.MapFS{
		"frontend/dist/index.html": &fstest.MapFile{
			Data: []byte("<html><head><title>Test</title></head><body></body></html>"),
		},
	}
	assetSrv := httptest.NewServer(NewHTTPHandler(deps, mockFS))
	defer assetSrv.Close()
	idxResp, err := http.Get(assetSrv.URL + "/")
	if err != nil || idxResp.StatusCode != http.StatusOK {
		t.Fatalf("GET / failed: %v %+v", err, idxResp)
	}
	idxBytes, _ := io.ReadAll(idxResp.Body)
	_ = idxResp.Body.Close()
	if !strings.Contains(string(idxBytes), "__ROUTEHELM_HTTP_API__") {
		t.Fatalf("expected headless bridge script injection in index.html, got: %s", string(idxBytes))
	}
}

func callRPC(t *testing.T, baseURL, method string, body any, wantStatus int) map[string]any {
	t.Helper()
	b, _ := json.Marshal(body)
	resp, err := http.Post(baseURL+"/api/rpc/"+method, "application/json", bytes.NewReader(b))
	if err != nil {
		t.Fatalf("POST %s: %v", method, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != wantStatus {
		t.Fatalf("POST %s status=%d, want %d", method, resp.StatusCode, wantStatus)
	}
	var out map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		t.Fatalf("decode %s response: %v", method, err)
	}
	return out
}
