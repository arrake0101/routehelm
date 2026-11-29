package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"routehelm/internal/config"
	"routehelm/internal/store"
	"routehelm/internal/vault"
)

func TestMagpieDefaultSettingsEndpoint(t *testing.T) {
	cfg := config.DefaultSettings()
	p, ok := cfg.Agent.Providers["magpie-local"]
	if !ok {
		t.Fatalf("expected default magpie-local provider")
	}
	if p.Endpoint != "http://127.0.0.1:3425/v1" {
		t.Fatalf("expected default magpie endpoint http://127.0.0.1:3425/v1, got %q", p.Endpoint)
	}
}

func TestMagpieCandidatePriorityAndSecurity(t *testing.T) {
	// 1. ROUTEHELM_MAGPIE_URL is strictly exclusive.
	t.Setenv("ROUTEHELM_MAGPIE_URL", "http://127.0.0.1:19999")
	t.Setenv("MAGPIE_ADDR", "127.0.0.1:18888")
	cfg := config.DefaultSettings()
	cands := magpieProbeCandidates(cfg)
	if len(cands) != 1 || cands[0] != "http://127.0.0.1:19999/v1" {
		t.Fatalf("expected exclusive ROUTEHELM_MAGPIE_URL candidate, got %v", cands)
	}

	// 2. Without ROUTEHELM_MAGPIE_URL: custom endpoint > MAGPIE_ADDR > gateway.json > 3425 > legacy 4190/11435.
	t.Setenv("ROUTEHELM_MAGPIE_URL", "")
	tmpDir := t.TempDir()
	gwPath := filepath.Join(tmpDir, "gateway.json")
	if err := os.WriteFile(gwPath, []byte(`{"addr":"127.0.0.1:17777","pid":42,"serves":"app","version":"0.1.5106"}`), 0o600); err != nil {
		t.Fatalf("write gateway.json: %v", err)
	}
	t.Setenv("MAGPIE_DATA_DIR", tmpDir)
	t.Setenv("MAGPIE_ADDR", ":18888")
	t.Setenv("MAGPIE_URL", "")

	cfg = config.DefaultSettings()
	cfg.Agent.Providers["magpie-local"] = config.ProviderConfig{
		Kind:     "magpie",
		Endpoint: "http://127.0.0.1:4190/v1",
		Enabled:  true,
		Priority: 2,
	}
	cfg.Agent.Providers["magpie-custom"] = config.ProviderConfig{
		Kind:     "magpie",
		Endpoint: "http://127.0.0.1:16666/v1",
		Enabled:  true,
		Priority: 1,
	}
	cands = magpieProbeCandidates(cfg)
	indexOf := func(target string) int {
		for i, c := range cands {
			if c == target {
				return i
			}
		}
		return -1
	}
	iCustom := indexOf("http://127.0.0.1:16666/v1")
	iEnv := indexOf("http://127.0.0.1:18888/v1")
	iGW := indexOf("http://127.0.0.1:17777/v1")
	iDefault := indexOf("http://127.0.0.1:3425/v1")
	iLegacy := indexOf("http://127.0.0.1:4190/v1")
	if iCustom < 0 || iEnv < 0 || iGW < 0 || iDefault < 0 || iLegacy < 0 {
		t.Fatalf("missing expected candidates in %v", cands)
	}
	if !(iCustom < iEnv && iEnv < iGW && iGW < iDefault && iDefault < iLegacy) {
		t.Fatalf("unexpected candidate priority order: %v", cands)
	}

	// 3. Gateway address normalization & SSRF loopback validation.
	for _, tc := range []struct {
		raw             string
		requireLoopback bool
		want            string
	}{
		{":3425", true, "http://127.0.0.1:3425/v1"},
		{"0.0.0.0:3425", true, "http://127.0.0.1:3425/v1"},
		{"[::]:3425", true, "http://127.0.0.1:3425/v1"},
		{"[::1]:3425", true, "http://[::1]:3425/v1"},
		{"localhost:3425", true, "http://localhost:3425/v1"},
		{"http://127.0.0.1:3425/v1/", true, "http://127.0.0.1:3425/v1"},
		{"192.168.1.99:3425", true, ""},
		{"https://evil.example/v1", true, ""},
		{"http://127.0.0.1:3425@evil.example", true, ""},
		{"http://user:secret@127.0.0.1:3425", true, ""},
		{"http://192.168.1.99:3425", false, "http://192.168.1.99:3425/v1"},
	} {
		got := normalizeMagpieAddr(tc.raw, tc.requireLoopback)
		if got != tc.want {
			t.Fatalf("normalizeMagpieAddr(%q, %v) = %q, want %q", tc.raw, tc.requireLoopback, got, tc.want)
		}
	}

	// Non-loopback gateway.json must be rejected.
	badGW := filepath.Join(t.TempDir(), "gateway.json")
	if err := os.WriteFile(badGW, []byte(`{"addr":"192.168.1.50:3425"}`), 0o600); err != nil {
		t.Fatalf("write bad gateway.json: %v", err)
	}
	if ep := readGatewayEndpoint(badGW); ep != "" {
		t.Fatalf("expected non-loopback gateway.json rejected, got %q", ep)
	}
}

func TestMagpieGatewayJSONDiscoveryAndLLMRouting(t *testing.T) {
	t.Setenv("ROUTEHELM_MAGPIE_URL", "")
	t.Setenv("MAGPIE_ADDR", "")
	t.Setenv("MAGPIE_URL", "")

	newFakeRealMagpie := func(modelID, replyText string, chatModelCapture *atomic.Value) *httptest.Server {
		mux := http.NewServeMux()
		mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != "/" {
				http.NotFound(w, r)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"name":    "magpie",
				"version": "0.1.5106",
				"serves":  "app",
				"models":  1,
			})
		})
		mux.HandleFunc("/health", func(w http.ResponseWriter, _ *http.Request) {
			// Real Magpie returns 404 on /health.
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"error":{"type":"not_found_error","message":"magpie serves /v1/chat/completions"}}`))
		})
		mux.HandleFunc("/v1/models", func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"data": []map[string]any{
					{"id": modelID, "object": "model", "owned_by": "opencode-go"},
				},
			})
		})
		mux.HandleFunc("/v1/chat/completions", func(w http.ResponseWriter, r *http.Request) {
			var body struct {
				Model string `json:"model"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			if chatModelCapture != nil {
				chatModelCapture.Store(body.Model)
			}
			w.Header().Set("Content-Type", "text/event-stream")
			fmt.Fprintf(w, "data: {\"model\":%q,\"choices\":[{\"delta\":{\"content\":%q},\"finish_reason\":\"stop\"}]}\n\n", body.Model, replyText)
			fmt.Fprint(w, "data: [DONE]\n\n")
		})
		return httptest.NewServer(mux)
	}

	var capturedModel1 atomic.Value
	srv1 := newFakeRealMagpie("auto/deepseek-v4.1-flash", "hello-from-magpie-1", &capturedModel1)
	defer srv1.Close()

	dataDir := t.TempDir()
	gwPath := filepath.Join(dataDir, "gateway.json")
	addr1 := strings.TrimPrefix(srv1.URL, "http://")
	if err := os.WriteFile(gwPath, []byte(fmt.Sprintf(`{"addr":%q,"pid":25232,"serves":"app","version":"0.1.5106"}`, addr1)), 0o600); err != nil {
		t.Fatalf("write gateway.json: %v", err)
	}
	t.Setenv("MAGPIE_DATA_DIR", dataDir)

	// Simulate an existing user's ~/.routehelm/settings.json that still contains legacy port 4190 and placeholder model.
	cfg := config.DefaultSettings()
	cfg.Agent.Providers["magpie-local"] = config.ProviderConfig{
		Kind:     "magpie",
		Endpoint: "http://127.0.0.1:4190/v1",
		Enabled:  true,
		Priority: 1,
		Models:   []string{"magpie-default"},
	}

	ctx := context.Background()
	st := ProbeMagpie(ctx, cfg)
	if !st.Detected {
		t.Fatalf("expected Magpie detected via gateway.json despite legacy 4190 settings, got %+v", st)
	}
	if st.Endpoint != srv1.URL+"/v1" {
		t.Fatalf("expected endpoint %s/v1, got %q", srv1.URL, st.Endpoint)
	}
	if len(st.Models) != 1 || st.Models[0] != "auto/deepseek-v4.1-flash" {
		t.Fatalf("unexpected discovered models: %v", st.Models)
	}

	// LLMClient should route legacy 4190 settings to the live discovered Magpie endpoint and substitute real discovered model.
	llm := NewLLMClient(nil)
	res, err := llm.StreamWithFailover(
		ctx,
		cfg,
		"magpie-local",
		"magpie-default",
		"chat",
		[]LLMMessage{{Role: "user", Content: "ping"}},
		nil,
		nil,
		nil,
	)
	if err != nil {
		t.Fatalf("StreamWithFailover with legacy 4190 settings failed: %v", err)
	}
	if res.Text != "hello-from-magpie-1" {
		t.Fatalf("unexpected reply text: %q", res.Text)
	}
	if gotModel, _ := capturedModel1.Load().(string); gotModel != "auto/deepseek-v4.1-flash" {
		t.Fatalf("expected real discovered model sent to Magpie, got %q", gotModel)
	}

	// Simulate Magpie restarting on a new port while app stays open: LLMClient should re-probe and recover automatically.
	srv1.Close()
	var capturedModel2 atomic.Value
	srv2 := newFakeRealMagpie("auto/glm-5.3", "hello-from-magpie-2", &capturedModel2)
	defer srv2.Close()

	addr2 := strings.TrimPrefix(srv2.URL, "http://")
	if err := os.WriteFile(gwPath, []byte(fmt.Sprintf(`{"addr":%q,"pid":25233,"serves":"app","version":"0.1.5106"}`, addr2)), 0o600); err != nil {
		t.Fatalf("update gateway.json: %v", err)
	}

	res2, err := llm.StreamWithFailover(
		ctx,
		cfg,
		"magpie-local",
		"",
		"chat",
		[]LLMMessage{{Role: "user", Content: "ping again"}},
		nil,
		nil,
		nil,
	)
	if err != nil {
		t.Fatalf("StreamWithFailover after Magpie port change failed: %v", err)
	}
	if res2.Text != "hello-from-magpie-2" {
		t.Fatalf("unexpected reply after port change: %q", res2.Text)
	}
	if gotModel, _ := capturedModel2.Load().(string); gotModel != "auto/glm-5.3" {
		t.Fatalf("expected refreshed model auto/glm-5.3, got %q", gotModel)
	}
}

func TestMagpieRootFallbackAndNonMagpieHTMLRejection(t *testing.T) {
	ctx := context.Background()
	cfg := config.DefaultSettings()

	// Case 1: /v1/models returns 401 and /health returns 404, but GET / returns real Magpie identity JSON.
	rootOnlySrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/models":
			w.WriteHeader(http.StatusUnauthorized)
		case "/":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"name":"magpie","version":"0.1.5106","serves":"app"}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer rootOnlySrv.Close()

	t.Setenv("ROUTEHELM_MAGPIE_URL", rootOnlySrv.URL)
	st := ProbeMagpie(ctx, cfg)
	if !st.Detected || st.Endpoint != rootOnlySrv.URL+"/v1" {
		t.Fatalf("expected detection via GET / identity fallback, got %+v", st)
	}

	// Case 2: Unrelated SPA web server returning 200 HTML on every route must NOT be falsely detected.
	htmlSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`<!doctype html><html><body>Not Magpie</body></html>`))
	}))
	defer htmlSrv.Close()

	t.Setenv("ROUTEHELM_MAGPIE_URL", htmlSrv.URL)
	stHTML := ProbeMagpie(ctx, cfg)
	if stHTML.Detected {
		t.Fatalf("expected non-Magpie HTML server rejected, got %+v", stHTML)
	}

	// Case 3: Health-only Magpie fixture (GET /health -> {"ok":true,"service":"magpie"}) remains compatible.
	healthSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/health" {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"ok":true,"service":"magpie"}`))
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	defer healthSrv.Close()

	t.Setenv("ROUTEHELM_MAGPIE_URL", healthSrv.URL)
	stHealth := ProbeMagpie(ctx, cfg)
	if !stHealth.Detected {
		t.Fatalf("expected health-only fixture detected, got %+v", stHealth)
	}
}

func TestMagpieLoopbackBypassesHTTPProxy(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/models":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"object":"list","data":[{"id":"auto/kimi-k3"}]}`))
		case "/v1/chat/completions":
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = w.Write([]byte("data: {\"model\":\"auto/kimi-k3\",\"choices\":[{\"delta\":{\"content\":\"direct-loopback-ok\"},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n"))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	t.Setenv("HTTP_PROXY", "http://127.0.0.1:1")
	t.Setenv("HTTPS_PROXY", "http://127.0.0.1:1")
	t.Setenv("ALL_PROXY", "http://127.0.0.1:1")
	t.Setenv("NO_PROXY", "")
	t.Setenv("ROUTEHELM_MAGPIE_URL", srv.URL)

	cfg := config.DefaultSettings()
	ctx := context.Background()

	st := ProbeMagpie(ctx, cfg)
	if !st.Detected || len(st.Models) != 1 || st.Models[0] != "auto/kimi-k3" {
		t.Fatalf("expected loopback probe to bypass broken proxy, got %+v", st)
	}

	llm := NewLLMClient(nil)
	res, err := llm.StreamWithFailover(
		ctx,
		cfg,
		"magpie-local",
		"auto/kimi-k3",
		"chat",
		[]LLMMessage{{Role: "user", Content: "hi"}},
		nil,
		nil,
		nil,
	)
	if err != nil {
		t.Fatalf("expected loopback LLM request to bypass broken proxy, got error: %v", err)
	}
	if res.Text != "direct-loopback-ok" {
		t.Fatalf("unexpected response text: %q", res.Text)
	}
}

func TestMagpieVaultSecretResolutionAndScrubbing(t *testing.T) {
	const secret = "sk-magpie-caller-secret-778899"

	stDB, err := store.Open(filepath.Join(t.TempDir(), "routehelm.db"))
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	t.Cleanup(func() { _ = stDB.Close() })

	v, err := vault.OpenWithKey(stDB.DB(), []byte("0123456789abcdef0123456789abcdef"))
	if err != nil {
		t.Fatalf("vault.OpenWithKey: %v", err)
	}
	ctx := context.Background()
	meta, err := v.Store(ctx, vault.ScopeProviders, "magpie-key", vault.KindLLMAPIKey, vault.SecretPayload{Secret: secret})
	if err != nil {
		t.Fatalf("vault.Store: %v", err)
	}

	// Authenticated Magpie server that succeeds when given the right Bearer token.
	authSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+secret {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte("denied " + secret))
			return
		}
		if r.URL.Path == "/v1/models" {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"data":[{"id":"auto/deepseek-v4.1-flash"}]}`))
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	defer authSrv.Close()

	t.Setenv("ROUTEHELM_MAGPIE_URL", authSrv.URL)
	cfg := config.DefaultSettings()
	p := cfg.Agent.Providers["magpie-local"]
	p.SecretRef = meta.Ref
	cfg.Agent.Providers["magpie-local"] = p

	st := probeMagpieWithVault(ctx, cfg, v)
	if !st.Detected || len(st.Models) != 1 || st.Models[0] != "auto/deepseek-v4.1-flash" {
		t.Fatalf("expected authenticated Magpie detected via Vault SecretRef, got %+v", st)
	}

	// Ensure errors containing a secret are scrubbed before returning.
	leakSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Location", "http://127.0.0.1:1/"+secret)
		w.WriteHeader(http.StatusFound)
	}))
	defer leakSrv.Close()

	t.Setenv("ROUTEHELM_MAGPIE_URL", leakSrv.URL)
	stErr := probeMagpieWithVault(ctx, cfg, v)
	if stErr.Detected {
		t.Fatalf("expected redirect to closed port to fail, got %+v", stErr)
	}
	if strings.Contains(stErr.Error, secret) {
		t.Fatalf("plaintext secret leaked into MagpieStatus.Error: %q", stErr.Error)
	}
}

// TestMagpieLiveLocalDetection is an opt-in diagnostic test verifying live discovery
// against a locally running Magpie gateway without touching ~/.routehelm.
func TestMagpieLiveLocalDetection(t *testing.T) {
	if os.Getenv("ROUTEHELM_TEST_LIVE_MAGPIE") != "1" {
		t.Skip("set ROUTEHELM_TEST_LIVE_MAGPIE=1 to run against live local Magpie")
	}
	t.Setenv("ROUTEHELM_MAGPIE_URL", "")
	ctx := context.Background()

	stDefault := ProbeMagpie(ctx, config.DefaultSettings())
	if !stDefault.Detected || len(stDefault.Models) == 0 {
		t.Fatalf("live default probe failed: %+v", stDefault)
	}
	t.Logf("live default probe OK: endpoint=%s models=%d first=%s latencyMs=%d",
		stDefault.Endpoint, len(stDefault.Models), stDefault.Models[0], stDefault.LatencyMs)

	// Also verify legacy ~/.routehelm/settings.json (port 4190) still discovers real Magpie.
	legacyCfg := config.DefaultSettings()
	p := legacyCfg.Agent.Providers["magpie-local"]
	p.Endpoint = "http://127.0.0.1:4190/v1"
	legacyCfg.Agent.Providers["magpie-local"] = p

	stLegacy := ProbeMagpie(ctx, legacyCfg)
	if !stLegacy.Detected || len(stLegacy.Models) == 0 {
		t.Fatalf("live legacy-4190 probe failed: %+v", stLegacy)
	}
	t.Logf("live legacy-4190 probe OK: endpoint=%s models=%d first=%s latencyMs=%d",
		stLegacy.Endpoint, len(stLegacy.Models), stLegacy.Models[0], stLegacy.LatencyMs)
}
