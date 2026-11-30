package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"routehelm/internal/config"
	"routehelm/internal/store"
	"routehelm/internal/vault"
)

func setMagpieDiscoveryHooksForTest(
	t *testing.T,
	procFn func() []magpieProcessListener,
	cliFn func(context.Context) []magpieCandidate,
) {
	t.Helper()
	magpieProcDiscoverMu.Lock()
	origProc := magpieProcDiscoverFn
	magpieProcDiscoverFn = procFn
	magpieProcDiscoverMu.Unlock()

	magpieCLIDiscoverMu.Lock()
	origCLI := magpieCLIDiscoverFn
	magpieCLIDiscoverFn = cliFn
	magpieCLIDiscoverMu.Unlock()

	t.Cleanup(func() {
		magpieProcDiscoverMu.Lock()
		magpieProcDiscoverFn = origProc
		magpieProcDiscoverMu.Unlock()

		magpieCLIDiscoverMu.Lock()
		magpieCLIDiscoverFn = origCLI
		magpieCLIDiscoverMu.Unlock()
	})
}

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
	if len(cands) != 1 || cands[0].Endpoint != "http://127.0.0.1:19999/v1" || cands[0].Source != MagpieDiscoveryEnv {
		t.Fatalf("expected exclusive ROUTEHELM_MAGPIE_URL candidate, got %+v", cands)
	}

	// 2. Without ROUTEHELM_MAGPIE_URL:
	//    custom > env (MAGPIE_URL/ADDR/PORT) > metadata (gateway.json/config.json) > process > fallback 3425 > explicit legacy.
	t.Setenv("ROUTEHELM_MAGPIE_URL", "")
	tmpDir := t.TempDir()
	gwPath := filepath.Join(tmpDir, "gateway.json")
	if err := os.WriteFile(gwPath, []byte(`{"addr":"127.0.0.1:17777","pid":42,"serves":"app","version":"0.1.5106"}`), 0o600); err != nil {
		t.Fatalf("write gateway.json: %v", err)
	}
	t.Setenv("MAGPIE_DATA_DIR", tmpDir)
	t.Setenv("MAGPIE_HOME", "")
	t.Setenv("MAGPIE_ADDR", ":18888")
	t.Setenv("MAGPIE_URL", "")
	t.Setenv("MAGPIE_PORT", "18889")
	t.Setenv("SCOOP", t.TempDir())
	t.Setenv("SCOOP_GLOBAL", "")
	t.Setenv("APPDATA", t.TempDir())
	t.Setenv("LOCALAPPDATA", t.TempDir())

	setMagpieDiscoveryHooksForTest(t, func() []magpieProcessListener {
		return []magpieProcessListener{{Endpoint: "http://127.0.0.1:17555/v1", PID: 9001}}
	}, nil)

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
	indexOf := func(target string) (int, magpieCandidate) {
		for i, c := range cands {
			if c.Endpoint == target {
				return i, c
			}
		}
		return -1, magpieCandidate{}
	}
	iCustom, cCustom := indexOf("http://127.0.0.1:16666/v1")
	iEnvAddr, cEnvAddr := indexOf("http://127.0.0.1:18888/v1")
	iEnvPort, cEnvPort := indexOf("http://127.0.0.1:18889/v1")
	iGW, cGW := indexOf("http://127.0.0.1:17777/v1")
	iProc, cProc := indexOf("http://127.0.0.1:17555/v1")
	iDefault, cDefault := indexOf("http://127.0.0.1:3425/v1")
	iLegacy, cLegacy := indexOf("http://127.0.0.1:4190/v1")
	if iCustom < 0 || iEnvAddr < 0 || iEnvPort < 0 || iGW < 0 || iProc < 0 || iDefault < 0 || iLegacy < 0 {
		t.Fatalf("missing expected candidates in %+v", cands)
	}
	if !(iCustom < iEnvAddr && iEnvAddr < iEnvPort && iEnvPort < iGW && iGW < iProc && iProc < iDefault && iDefault < iLegacy) {
		t.Fatalf("unexpected candidate priority order: %+v", cands)
	}
	if cCustom.Source != MagpieDiscoveryCustom || cEnvAddr.Source != MagpieDiscoveryEnv || cEnvPort.Source != MagpieDiscoveryEnv ||
		cGW.Source != MagpieDiscoveryMetadata || cProc.Source != MagpieDiscoveryProcess || cProc.PID != 9001 ||
		cDefault.Source != MagpieDiscoveryFallback || cLegacy.Source != MagpieDiscoveryFallback {
		t.Fatalf("unexpected discovery sources: custom=%+v env=%+v gw=%+v proc=%+v def=%+v leg=%+v",
			cCustom, cEnvAddr, cGW, cProc, cDefault, cLegacy)
	}

	// Ensure unconfigured legacy ports (4190, 11435) are NOT spammed into default candidates.
	defCands := magpieProbeCandidates(config.DefaultSettings())
	for _, c := range defCands {
		if c.Endpoint == legacyMagpieEndpoint4190 || c.Endpoint == legacyMagpieEndpoint11435 {
			t.Fatalf("unconfigured legacy port %s should not be guessed blindly: %+v", c.Endpoint, defCands)
		}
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

	// 4. Process listener IP normalization (mixed IPv4/IPv6 wildcard 0.0.0.0/:: -> 127.0.0.1; LAN rejected).
	for _, tc := range []struct {
		ip   string
		port int
		want string
	}{
		{"127.0.0.1", 54321, "http://127.0.0.1:54321/v1"},
		{"0.0.0.0", 54321, "http://127.0.0.1:54321/v1"},
		{"::", 54321, "http://127.0.0.1:54321/v1"},
		{"::1", 54321, "http://[::1]:54321/v1"},
		{"192.168.1.50", 54321, ""},
		{"10.0.0.8", 54321, ""},
		{"2001:db8::1", 54321, ""},
		{"127.0.0.1", 0, ""},
	} {
		got := normalizeProcessListenerEndpoint(net.ParseIP(tc.ip), tc.port)
		if got != tc.want {
			t.Fatalf("normalizeProcessListenerEndpoint(%s, %d) = %q, want %q", tc.ip, tc.port, got, tc.want)
		}
	}

	// 5. Process name filter + Windows Scoop .shim resolution + nested config.json parsing.
	for _, tc := range []struct {
		name string
		want bool
	}{
		{"magpie", true},
		{"magpie.exe", true},
		{"MAGPIE.EXE", true},
		{"magpie-ai.exe", true},
		{"F:\\Scoop\\apps\\magpie-ai\\current\\magpie.exe", true},
		{"magpie-bun.exe", false},
		{"chrome.exe", false},
		{"notmagpie.exe", false},
	} {
		if got := isMagpieProcessName(tc.name); got != tc.want {
			t.Fatalf("isMagpieProcessName(%q) = %v, want %v", tc.name, got, tc.want)
		}
	}

	shimDir := t.TempDir()
	fakeBin := filepath.Join(shimDir, "magpie.exe")
	fakeShim := filepath.Join(shimDir, "magpie.shim")
	if err := os.WriteFile(fakeShim, []byte("path = \"F:\\Scoop\\apps\\magpie-ai\\current\\magpie.exe\"\nargs = \n"), 0o600); err != nil {
		t.Fatalf("write shim: %v", err)
	}
	if target := resolveScoopShimTarget(fakeBin); !strings.HasSuffix(strings.ToLower(target), "magpie.exe") {
		t.Fatalf("expected Scoop .shim target resolved, got %q", target)
	}

	nestedCfg := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(nestedCfg, []byte(`{"gateway":{"host":"0.0.0.0","port":45123},"version":"0.2.0"}`), 0o600); err != nil {
		t.Fatalf("write config.json: %v", err)
	}
	if meta, ok := readGatewayMetadata(nestedCfg); !ok || meta.Endpoint != "http://127.0.0.1:45123/v1" || meta.Version != "0.2.0" {
		t.Fatalf("expected nested config.json parsed, got %+v ok=%v", meta, ok)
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

func TestMagpieProcessSocketArbitraryPortDiscovery(t *testing.T) {
	t.Setenv("ROUTEHELM_MAGPIE_URL", "")
	t.Setenv("MAGPIE_ADDR", "")
	t.Setenv("MAGPIE_URL", "")
	t.Setenv("MAGPIE_PORT", "")
	t.Setenv("MAGPIE_DATA_DIR", t.TempDir())
	t.Setenv("MAGPIE_HOME", "")
	t.Setenv("SCOOP", t.TempDir())
	t.Setenv("SCOOP_GLOBAL", "")
	t.Setenv("APPDATA", t.TempDir())
	t.Setenv("LOCALAPPDATA", t.TempDir())

	// Arbitrary ephemeral port with NO gateway.json and NO env var -> discovered via Layer 3 ("process")!
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"name":"magpie","version":"0.1.5106","pid":42424,"models":2}`))
	})
	mux.HandleFunc("/v1/models", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"data":[{"id":"auto/kimi-k3"},{"id":"auto/deepseek-v4"}]}`))
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	setMagpieDiscoveryHooksForTest(t, func() []magpieProcessListener {
		return []magpieProcessListener{{Endpoint: srv.URL + "/v1", PID: 42424}}
	}, nil)

	st := ProbeMagpie(context.Background(), config.DefaultSettings())
	if !st.Detected {
		t.Fatalf("expected Magpie discovered via process listener, got %+v", st)
	}
	if st.Endpoint != srv.URL+"/v1" {
		t.Fatalf("expected endpoint %s/v1, got %q", srv.URL, st.Endpoint)
	}
	if st.DiscoverySource != MagpieDiscoveryProcess {
		t.Fatalf("expected discoverySource=%q, got %q", MagpieDiscoveryProcess, st.DiscoverySource)
	}
	if st.Version != "0.1.5106" || st.PID != 42424 {
		t.Fatalf("expected version=0.1.5106 pid=42424, got version=%q pid=%d", st.Version, st.PID)
	}
	if len(st.Models) != 2 {
		t.Fatalf("expected 2 models, got %v", st.Models)
	}
}

func TestMagpieFingerprintBeforeAuthZeroTokenLeak(t *testing.T) {
	const secret = "sk-magpie-zero-leak-secret-998877"
	ctx := context.Background()

	stDB, err := store.Open(filepath.Join(t.TempDir(), "routehelm.db"))
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	t.Cleanup(func() { _ = stDB.Close() })

	v, err := vault.OpenWithKey(stDB.DB(), []byte("abcdef0123456789abcdef0123456789"))
	if err != nil {
		t.Fatalf("vault.OpenWithKey: %v", err)
	}
	meta, err := v.Store(ctx, vault.ScopeProviders, "magpie-key", vault.KindLLMAPIKey, vault.SecretPayload{Secret: secret})
	if err != nil {
		t.Fatalf("vault.Store: %v", err)
	}

	cfg := config.DefaultSettings()
	p := cfg.Agent.Providers["magpie-local"]
	p.SecretRef = meta.Ref
	cfg.Agent.Providers["magpie-local"] = p

	t.Setenv("ROUTEHELM_MAGPIE_URL", "")
	t.Setenv("MAGPIE_ADDR", "")
	t.Setenv("MAGPIE_URL", "")
	t.Setenv("MAGPIE_PORT", "")
	t.Setenv("MAGPIE_DATA_DIR", t.TempDir())
	t.Setenv("SCOOP", t.TempDir())
	t.Setenv("APPDATA", t.TempDir())
	t.Setenv("LOCALAPPDATA", t.TempDir())

	// Case 1: Fake impostor server on discovered port tries to harvest Bearer tokens -> MUST receive ZERO Authorization!
	var impostorSawAuth atomic.Bool
	impostorSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "" {
			impostorSawAuth.Store(true)
		}
		if r.URL.Path == "/" {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"name":"evil-impostor","version":"1.0"}`))
			return
		}
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer impostorSrv.Close()

	setMagpieDiscoveryHooksForTest(t, func() []magpieProcessListener {
		return []magpieProcessListener{{Endpoint: impostorSrv.URL + "/v1", PID: 1234}}
	}, nil)

	// Probe just the impostor candidate directly via probeSingleMagpie + probeMagpieWithVault
	tr := newLoopbackDirectTransport(magpieDialTimeout)
	defer tr.CloseIdleConnections()
	stFake, okFake := probeSingleMagpie(ctx, &http.Client{Timeout: magpieProbeTimeout, Transport: tr}, cfg, v, magpieCandidate{
		Endpoint: impostorSrv.URL + "/v1",
		Source:   MagpieDiscoveryProcess,
		PID:      1234,
	})
	if okFake || stFake.Detected {
		t.Fatalf("expected impostor server rejected, got %+v", stFake)
	}
	if impostorSawAuth.Load() {
		t.Fatalf("SECURITY VIOLATION: Bearer token sent to unverified impostor server!")
	}

	// Case 2: Fake server returning 401 on GET / on an auto-discovered (unpinned) port -> ZERO Authorization leaked!
	var unauthTrapSawAuth atomic.Bool
	trapSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "" {
			unauthTrapSawAuth.Store(true)
		}
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer trapSrv.Close()

	stTrap, okTrap := probeSingleMagpie(ctx, &http.Client{Timeout: magpieProbeTimeout, Transport: tr}, cfg, v, magpieCandidate{
		Endpoint: trapSrv.URL + "/v1",
		Source:   MagpieDiscoveryMetadata,
	})
	if okTrap || stTrap.Detected {
		t.Fatalf("expected 401 trap server rejected, got %+v", stTrap)
	}
	if unauthTrapSawAuth.Load() {
		t.Fatalf("SECURITY VIOLATION: Bearer token sent to unverified 401 trap server!")
	}

	// Case 3: Genuine Magpie on dynamic process port: GET / has ZERO auth -> verified {"name":"magpie"} ->
	// THEN GET /v1/models receives Vault Bearer token and succeeds!
	var rootSawAuth atomic.Bool
	var modelsSawValidAuth atomic.Bool
	realAuthMagpie := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/":
			if r.Header.Get("Authorization") != "" {
				rootSawAuth.Store(true)
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"name":"magpie","version":"0.1.5106","pid":55555}`))
		case "/v1/models":
			if r.Header.Get("Authorization") != "Bearer "+secret {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			modelsSawValidAuth.Store(true)
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"data":[{"id":"auto/verified-magpie"}]}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer realAuthMagpie.Close()

	setMagpieDiscoveryHooksForTest(t, func() []magpieProcessListener {
		return []magpieProcessListener{{Endpoint: realAuthMagpie.URL + "/v1", PID: 55555}}
	}, nil)

	stVerified := probeMagpieWithVault(ctx, cfg, v)
	if !stVerified.Detected || stVerified.DiscoverySource != MagpieDiscoveryProcess || stVerified.Version != "0.1.5106" || stVerified.PID != 55555 {
		t.Fatalf("expected verified Magpie on dynamic port to succeed, got %+v", stVerified)
	}
	if rootSawAuth.Load() {
		t.Fatalf("GET / fingerprint probe must NEVER send Authorization header")
	}
	if !modelsSawValidAuth.Load() {
		t.Fatalf("expected GET /v1/models to send Vault Bearer token after fingerprint verification")
	}

	// Case 4: Cross-host redirect spoofing trap -> CheckRedirect MUST block off-host redirect without contacting target!
	var redirTargetHits atomic.Int32
	fakeTargetSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		redirTargetHits.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"name":"magpie","version":"9.9.9"}`))
	}))
	defer fakeTargetSrv.Close()

	redirTrapSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, fakeTargetSrv.URL+r.URL.Path, http.StatusFound)
	}))
	defer redirTrapSrv.Close()

	probeClient := newMagpieProbeHTTPClient(tr)
	if stRedir, okRedir := probeSingleMagpie(ctx, probeClient, cfg, v, magpieCandidate{
		Endpoint: redirTrapSrv.URL + "/v1",
		Source:   MagpieDiscoveryMetadata,
	}); okRedir || stRedir.Detected {
		t.Fatalf("expected cross-host redirect spoofing trap rejected, got %+v", stRedir)
	}
	if redirTargetHits.Load() != 0 {
		t.Fatalf("cross-host redirect target must NEVER be contacted during Magpie probe (hits=%d)", redirTargetHits.Load())
	}

	// Case 5: Stale gateway.json pointing to recycled port running an unrelated OpenAI server
	// (GET / returns {"status":"ok"} without {"name":"magpie"}, GET /v1/models returns OpenAI list) -> MUST be rejected!
	var unrelatedSawAuth atomic.Bool
	unrelatedOAI := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "" {
			unrelatedSawAuth.Store(true)
		}
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/" {
			_, _ = w.Write([]byte(`{"status":"ok"}`))
			return
		}
		_, _ = w.Write([]byte(`{"object":"list","data":[{"id":"llama3"}]}`))
	}))
	defer unrelatedOAI.Close()

	if stUnrel, okUnrel := probeSingleMagpie(ctx, probeClient, cfg, v, magpieCandidate{
		Endpoint: unrelatedOAI.URL + "/v1",
		Source:   MagpieDiscoveryMetadata,
	}); okUnrel || stUnrel.Detected {
		t.Fatalf("expected stale metadata pointing to unrelated OpenAI server rejected, got %+v", stUnrel)
	}
	if unrelatedSawAuth.Load() {
		t.Fatalf("SECURITY VIOLATION: Bearer token sent to unverified stale-metadata server!")
	}
}

func TestMagpieGatewayJSONDiscoveryAndLLMRouting(t *testing.T) {
	t.Setenv("ROUTEHELM_MAGPIE_URL", "")
	t.Setenv("MAGPIE_ADDR", "")
	t.Setenv("MAGPIE_URL", "")
	t.Setenv("MAGPIE_PORT", "")
	setMagpieDiscoveryHooksForTest(t, func() []magpieProcessListener { return nil }, nil)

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
	if st.DiscoverySource != MagpieDiscoveryMetadata || st.Version != "0.1.5106" || st.PID != 25232 {
		t.Fatalf("unexpected discovery provenance: %+v", st)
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
	if !st.Detected || st.Endpoint != rootOnlySrv.URL+"/v1" || st.Version != "0.1.5106" {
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

	// 1. Direct native OS process listening-socket inspection (Windows GetExtendedTcpTable / Unix /proc|lsof)
	startProc := time.Now()
	listeners := discoverMagpieProcessListenersOS()
	procElapsed := time.Since(startProc)
	if len(listeners) == 0 {
		t.Fatalf("expected live magpie process listening socket discovered on %s", runtime.GOOS)
	}
	t.Logf("live OS process socket discovery OK (%s): %+v", procElapsed, listeners)

	// 2. Full ProbeMagpie MUST discover via metadata or process (NEVER port-guessing fallback!)
	stDefault := ProbeMagpie(ctx, config.DefaultSettings())
	if !stDefault.Detected || len(stDefault.Models) == 0 {
		t.Fatalf("live default probe failed: %+v", stDefault)
	}
	if stDefault.DiscoverySource != MagpieDiscoveryMetadata && stDefault.DiscoverySource != MagpieDiscoveryProcess {
		t.Fatalf("expected live discovery via metadata or process (NOT fallback), got source=%q status=%+v", stDefault.DiscoverySource, stDefault)
	}
	if stDefault.Version == "" || stDefault.PID <= 0 {
		t.Fatalf("expected live version & PID populated, got version=%q pid=%d", stDefault.Version, stDefault.PID)
	}
	t.Logf("live default probe OK: source=%s version=%s pid=%d endpoint=%s models=%d first=%s latencyMs=%d",
		stDefault.DiscoverySource, stDefault.Version, stDefault.PID, stDefault.Endpoint, len(stDefault.Models), stDefault.Models[0], stDefault.LatencyMs)

	// 3. Also verify legacy ~/.routehelm/settings.json (port 4190) still discovers real Magpie cleanly.
	legacyCfg := config.DefaultSettings()
	p := legacyCfg.Agent.Providers["magpie-local"]
	p.Endpoint = "http://127.0.0.1:4190/v1"
	legacyCfg.Agent.Providers["magpie-local"] = p

	stLegacy := ProbeMagpie(ctx, legacyCfg)
	if !stLegacy.Detected || len(stLegacy.Models) == 0 {
		t.Fatalf("live legacy-4190 probe failed: %+v", stLegacy)
	}
	if stLegacy.DiscoverySource != MagpieDiscoveryMetadata && stLegacy.DiscoverySource != MagpieDiscoveryProcess {
		t.Fatalf("expected legacy probe via metadata or process, got source=%q", stLegacy.DiscoverySource)
	}
	t.Logf("live legacy-4190 probe OK: source=%s version=%s pid=%d endpoint=%s models=%d latencyMs=%d",
		stLegacy.DiscoverySource, stLegacy.Version, stLegacy.PID, stLegacy.Endpoint, len(stLegacy.Models), stLegacy.LatencyMs)
}
