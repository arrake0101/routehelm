package app

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"routehelm/internal/proxy"
	"routehelm/internal/proxyservice"
)

func TestProxyServiceTunAndCoreServiceRPCs(t *testing.T) {
	proxy.SetAllowLoopbackRuleSetCacheForTest(true)
	defer proxy.SetAllowLoopbackRuleSetCacheForTest(false)

	deps := newTestProxyDeps(t)
	handler := NewHTTPHandler(deps, nil)

	rec, _ := callProxyRPC(t, handler, "ProxyService.SetTunMode", map[string]any{"enabled": true})
	if rec.Code != http.StatusOK {
		t.Fatalf("SetTunMode(true) failed: code=%d body=%s", rec.Code, rec.Body.String())
	}
	if rec.Header().Get("X-RouteHelm-Settings-Rev") == "" {
		t.Fatalf("expected X-RouteHelm-Settings-Rev header on SetTunMode")
	}
	var setRes struct {
		Result ProxyRuntimeStatusDTO `json:"result"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &setRes); err != nil {
		t.Fatalf("unmarshal SetTunMode response: %v", err)
	}
	if setRes.Result.TunMode != proxy.TunModeEnabled {
		t.Fatalf("expected tunMode=enabled, got %+v", setRes.Result)
	}

	rec, _ = callProxyRPC(t, handler, "ProxyService.SetTunMode", map[string]any{"enabled": false})
	if rec.Code != http.StatusOK {
		t.Fatalf("SetTunMode(false) failed: code=%d body=%s", rec.Code, rec.Body.String())
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &setRes); err != nil {
		t.Fatalf("unmarshal SetTunMode(false): %v", err)
	}
	if setRes.Result.TunMode != proxy.TunModeDisabled {
		t.Fatalf("expected tunMode=disabled, got %+v", setRes.Result)
	}

	rec, _ = callProxyRPC(t, handler, "ProxyService.GetCoreServiceStatus", map[string]any{})
	if rec.Code != http.StatusOK {
		t.Fatalf("GetCoreServiceStatus failed: code=%d body=%s", rec.Code, rec.Body.String())
	}
	var svcRes struct {
		Result proxyservice.ServiceStatus `json:"result"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &svcRes); err != nil {
		t.Fatalf("unmarshal GetCoreServiceStatus: %v", err)
	}
	if svcRes.Result.Platform != runtime.GOOS || !svcRes.Result.Supported {
		t.Fatalf("unexpected core service status: %+v", svcRes.Result)
	}

	rsSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("SRS-BINARY-TEST"))
	}))
	defer rsSrv.Close()

	extPath := filepath.Join(t.TempDir(), "ruleset-ext.json")
	extCfg := `{
  "outbounds": [{"type": "direct", "tag": "Direct"}],
  "route": {
    "rule_set": [
      {"type": "remote", "tag": "geoip-test", "format": "binary", "url": "` + rsSrv.URL + `/geoip-test.srs"}
    ],
    "rules": [{"rule_set": ["geoip-test"], "outbound": "Direct"}],
    "final": "Direct"
  }
}`
	if err := os.WriteFile(extPath, []byte(extCfg), 0o600); err != nil {
		t.Fatalf("write ext config: %v", err)
	}
	prof, err := deps.ProxySvc.ImportExternalProfile(ProxyImportExternalRequest{Name: "RS Ext", Path: extPath})
	if err != nil {
		t.Fatalf("ImportExternalProfile: %v", err)
	}
	if _, err := deps.ProxySvc.SelectProfile(proxy.SourceExternalFile, prof.ID); err != nil {
		t.Fatalf("SelectProfile: %v", err)
	}

	rec, _ = callProxyRPC(t, handler, "ProxyService.WarmupRuleSetCache", map[string]any{})
	if rec.Code != http.StatusOK {
		t.Fatalf("WarmupRuleSetCache failed: code=%d body=%s", rec.Code, rec.Body.String())
	}
	var warmRes struct {
		Result int `json:"result"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &warmRes); err != nil {
		t.Fatalf("unmarshal WarmupRuleSetCache: %v", err)
	}
	if warmRes.Result != 1 {
		t.Fatalf("expected WarmupRuleSetCache to update 1 ruleset, got %d", warmRes.Result)
	}

	statusDTO, err := deps.ProxySvc.GetStatus()
	if err != nil {
		t.Fatalf("GetStatus: %v", err)
	}
	if statusDTO.CachedRuleSets != 1 {
		t.Fatalf("expected status.CachedRuleSets=1, got %d", statusDTO.CachedRuleSets)
	}
}
