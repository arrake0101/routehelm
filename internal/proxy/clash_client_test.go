package proxy

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"
)

func TestGenerateClashSecret(t *testing.T) {
	s1, err := GenerateClashSecret()
	if err != nil {
		t.Fatalf("GenerateClashSecret error: %v", err)
	}
	s2, err := GenerateClashSecret()
	if err != nil {
		t.Fatalf("GenerateClashSecret second call error: %v", err)
	}
	if len(s1) != 64 || len(s2) != 64 {
		t.Fatalf("expected 64-char hex secret, got %d and %d", len(s1), len(s2))
	}
	if s1 == s2 {
		t.Fatalf("expected distinct random secrets")
	}
}

func TestClashClient_BearerAuthAndREST(t *testing.T) {
	secret, err := GenerateClashSecret()
	if err != nil {
		t.Fatalf("GenerateClashSecret: %v", err)
	}

	var mu sync.Mutex
	curMode := "rule"
	selectedNode := "Tokyo-01"
	closedIDs := []string{}
	closedAll := false
	groupDelay404 := false

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+secret {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		mu.Lock()
		defer mu.Unlock()

		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/configs":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"mode":       curMode,
				"mixed-port": 7897,
				"allow-lan":  false,
				"log-level":  "info",
			})
		case r.Method == http.MethodPatch && r.URL.Path == "/configs":
			var body map[string]string
			_ = json.NewDecoder(r.Body).Decode(&body)
			curMode = body["mode"]
			w.WriteHeader(http.StatusNoContent)
		case r.Method == http.MethodGet && r.URL.Path == "/proxies":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"proxies": map[string]any{
					"Proxy": map[string]any{
						"name": "Proxy",
						"type": "Selector",
						"now":  selectedNode,
						"all":  []string{"Tokyo-01", "SG-02"},
					},
					"GLOBAL": map[string]any{
						"name": "GLOBAL",
						"type": "Selector",
						"now":  "Proxy",
						"all":  []string{"Proxy"},
					},
					"Tokyo-01": map[string]any{
						"name":    "Tokyo-01",
						"type":    "VLESS",
						"history": []map[string]any{{"delay": 42}},
					},
					"SG-02": map[string]any{
						"name":    "SG-02",
						"type":    "AnyTLS",
						"history": []map[string]any{{"delay": 78}},
					},
				},
			})
		case r.Method == http.MethodPut && r.URL.Path == "/proxies/Proxy":
			var body map[string]string
			_ = json.NewDecoder(r.Body).Decode(&body)
			selectedNode = body["name"]
			w.WriteHeader(http.StatusNoContent)
		case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/proxies/") && strings.HasSuffix(r.URL.Path, "/delay"):
			node := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/proxies/"), "/delay")
			delay := 55
			if node == "SG-02" {
				delay = 88
			}
			_ = json.NewEncoder(w).Encode(map[string]int{"delay": delay})
		case r.Method == http.MethodGet && r.URL.Path == "/group/Proxy/delay":
			if groupDelay404 {
				http.NotFound(w, r)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]int{"Tokyo-01": 41, "SG-02": 77})
		case r.Method == http.MethodGet && r.URL.Path == "/rules":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"rules": []map[string]string{
					{"type": "IPCIDR", "payload": "203.0.113.10/32", "proxy": "Direct"},
					{"type": "DOMAIN-SUFFIX", "payload": "openai.com", "proxy": "Proxy"},
				},
			})
		case r.Method == http.MethodDelete && strings.HasPrefix(r.URL.Path, "/connections/"):
			closedIDs = append(closedIDs, strings.TrimPrefix(r.URL.Path, "/connections/"))
			w.WriteHeader(http.StatusNoContent)
		case r.Method == http.MethodDelete && r.URL.Path == "/connections":
			closedAll = true
			w.WriteHeader(http.StatusNoContent)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	// Wrong secret must be rejected.
	badClient := NewClashClient(ClashClientOptions{BaseURL: srv.URL, Secret: "wrong-secret"})
	if _, err := badClient.GetConfigs(context.Background()); err == nil {
		t.Fatalf("expected unauthorized error with wrong Bearer secret")
	}

	client := NewClashClient(ClashClientOptions{BaseURL: srv.URL, Secret: secret})
	ctx := context.Background()

	cfg, err := client.GetConfigs(ctx)
	if err != nil || cfg.Mode != "rule" || cfg.MixedPort != 7897 {
		t.Fatalf("unexpected GetConfigs result: cfg=%+v err=%v", cfg, err)
	}

	if err := client.PatchMode(ctx, ModeGlobal); err != nil {
		t.Fatalf("PatchMode error: %v", err)
	}
	cfg, err = client.GetConfigs(ctx)
	if err != nil || cfg.Mode != ModeGlobal {
		t.Fatalf("expected mode global after PatchMode, got %+v err=%v", cfg, err)
	}

	groups, err := client.GetProxies(ctx)
	if err != nil {
		t.Fatalf("GetProxies error: %v", err)
	}
	if len(groups) != 2 || groups[0].Name != "Proxy" || groups[1].Name != "GLOBAL" {
		t.Fatalf("expected Proxy before GLOBAL, got %+v", groups)
	}
	if len(groups[0].Nodes) != 2 || groups[0].Nodes[0].DelayMs != 42 {
		t.Fatalf("unexpected nodes in Proxy group: %+v", groups[0].Nodes)
	}

	if err := client.SelectOutbound(ctx, "Proxy", "SG-02"); err != nil {
		t.Fatalf("SelectOutbound error: %v", err)
	}
	groups, _ = client.GetProxies(ctx)
	if groups[0].Now != "SG-02" {
		t.Fatalf("expected selected outbound SG-02, got %q", groups[0].Now)
	}

	delay, err := client.TestNodeDelay(ctx, "Tokyo-01", "", 0)
	if err != nil || delay != 55 {
		t.Fatalf("expected node delay 55, got %d err=%v", delay, err)
	}

	delays, err := client.TestGroupDelay(ctx, "Proxy", "", 0)
	if err != nil || delays["Tokyo-01"] != 41 || delays["SG-02"] != 77 {
		t.Fatalf("unexpected TestGroupDelay: %+v err=%v", delays, err)
	}

	// Test fallback when /group/{group}/delay returns 404.
	mu.Lock()
	groupDelay404 = true
	mu.Unlock()
	delays, err = client.TestGroupDelay(ctx, "Proxy", "", 0)
	if err != nil || delays["Tokyo-01"] != 55 || delays["SG-02"] != 88 {
		t.Fatalf("unexpected fallback TestGroupDelay: %+v err=%v", delays, err)
	}

	rules, err := client.GetRules(ctx)
	if err != nil || len(rules) != 2 || rules[0].Payload != "203.0.113.10/32" {
		t.Fatalf("unexpected GetRules: %+v err=%v", rules, err)
	}

	if err := client.CloseConnection(ctx, "conn-42"); err != nil {
		t.Fatalf("CloseConnection error: %v", err)
	}
	if err := client.CloseAllConnections(ctx); err != nil {
		t.Fatalf("CloseAllConnections error: %v", err)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(closedIDs) != 1 || closedIDs[0] != "conn-42" || !closedAll {
		t.Fatalf("expected close calls recorded, got ids=%v all=%v", closedIDs, closedAll)
	}
}

func TestClashClient_ClosedConnectionsRingBuffer(t *testing.T) {
	secret := "test-secret-ring"
	var step atomic.Int32

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+secret {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		curStep := step.Load()
		var conns []map[string]any
		switch curStep {
		case 0:
			// 120 active connections initially.
			for i := 0; i < 120; i++ {
				conns = append(conns, map[string]any{
					"id":       fmt.Sprintf("c-%03d", i),
					"upload":   100,
					"download": 200,
					"start":    fmt.Sprintf("2026-12-03T10:00:%02dZ", i%60),
					"chains":   []string{"Proxy", "Tokyo-01"},
					"rule":     "DOMAIN-SUFFIX",
					"metadata": map[string]any{
						"network":         "tcp",
						"type":            "Mixed",
						"host":            fmt.Sprintf("host-%03d.example.com", i),
						"destinationIP":   "93.184.216.34",
						"destinationPort": "443",
					},
				})
			}
		case 1:
			// Only 5 remain active; 115 disappear -> should cap closed ring buffer at 100.
			for i := 0; i < 5; i++ {
				conns = append(conns, map[string]any{
					"id":       fmt.Sprintf("c-%03d", i),
					"upload":   150,
					"download": 300,
					"start":    "2026-12-03T10:00:00Z",
					"chains":   []string{"Proxy"},
					"metadata": map[string]any{"host": "stay.example.com"},
				})
			}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"uploadTotal":   12345,
			"downloadTotal": 67890,
			"connections":   conns,
		})
	}))
	defer srv.Close()

	client := NewClashClient(ClashClientOptions{BaseURL: srv.URL, Secret: secret})
	ctx := context.Background()

	snap0, err := client.GetConnections(ctx)
	if err != nil {
		t.Fatalf("GetConnections step 0: %v", err)
	}
	if len(snap0.Active) != 120 || len(snap0.Closed) != 0 {
		t.Fatalf("step 0: want 120 active / 0 closed, got %d / %d", len(snap0.Active), len(snap0.Closed))
	}

	step.Store(1)
	snap1, err := client.GetConnections(ctx)
	if err != nil {
		t.Fatalf("GetConnections step 1: %v", err)
	}
	if len(snap1.Active) != 5 {
		t.Fatalf("step 1: want 5 active, got %d", len(snap1.Active))
	}
	if len(snap1.Closed) != 100 {
		t.Fatalf("step 1: want closed ring buffer capped at 100, got %d", len(snap1.Closed))
	}
	for _, c := range snap1.Closed {
		if !c.Closed {
			t.Fatalf("expected closed connection flag true on %s", c.ID)
		}
	}
}

func TestClashClient_StreamsWebSocketAndHTTPFallback(t *testing.T) {
	secret := "ws-and-http-secret-0123456789"

	// 1. WebSocket server
	wsSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+secret {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer func() { _ = conn.Close(websocket.StatusNormalClosure, "") }()

		switch r.URL.Path {
		case "/traffic":
			_ = conn.Write(r.Context(), websocket.MessageText, []byte(`{"up":1024,"down":4096}`))
		case "/memory":
			_ = conn.Write(r.Context(), websocket.MessageText, []byte(`{"inuse":24576000}`))
		case "/logs":
			_ = conn.Write(r.Context(), websocket.MessageText, []byte(`{"type":"info","payload":"dial token=SUPER_SECRET_KEY clash=`+secret+`"}`))
		}
		time.Sleep(30 * time.Millisecond)
	}))
	defer wsSrv.Close()

	client := NewClashClient(ClashClientOptions{
		BaseURL: wsSrv.URL,
		Secret:  secret,
		ScrubFunc: func(s string) string {
			return strings.ReplaceAll(s, "SUPER_SECRET_KEY", "[SCRUBBED]")
		},
	})

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	var gotUp, gotDown, gotMem int64
	_ = client.StreamTraffic(ctx, func(up, down int64) {
		gotUp, gotDown = up, down
	})
	if gotUp != 1024 || gotDown != 4096 {
		t.Fatalf("WS traffic mismatch: up=%d down=%d", gotUp, gotDown)
	}

	_ = client.StreamMemory(ctx, func(inuse int64) {
		gotMem = inuse
	})
	if gotMem != 24576000 {
		t.Fatalf("WS memory mismatch: %d", gotMem)
	}

	var gotLog ProxyLogEntry
	_ = client.StreamLogs(ctx, "info", func(e ProxyLogEntry) {
		gotLog = e
	})
	if strings.Contains(gotLog.Payload, "SUPER_SECRET_KEY") || strings.Contains(gotLog.Payload, secret) {
		t.Fatalf("secret leaked in WS log entry: %q", gotLog.Payload)
	}
	if !strings.Contains(gotLog.Payload, "[SCRUBBED]") || !strings.Contains(gotLog.Payload, "[REDACTED]") {
		t.Fatalf("expected scrubbed markers in log entry, got %q", gotLog.Payload)
	}

	// 2. HTTP chunked NDJSON fallback server (no WebSocket upgrade)
	httpSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+secret {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		switch r.URL.Path {
		case "/traffic":
			_, _ = w.Write([]byte("{\"up\":500,\"down\":900}\n"))
		case "/logs":
			_, _ = w.Write([]byte("{\"type\":\"warn\",\"payload\":\"http fallback key=SUPER_SECRET_KEY\"}\n"))
		}
	}))
	defer httpSrv.Close()

	httpClient := NewClashClient(ClashClientOptions{
		BaseURL: httpSrv.URL,
		Secret:  secret,
		ScrubFunc: func(s string) string {
			return strings.ReplaceAll(s, "SUPER_SECRET_KEY", "[SCRUBBED]")
		},
	})

	var httpUp, httpDown int64
	if err := httpClient.StreamTraffic(ctx, func(up, down int64) { httpUp, httpDown = up, down }); err != nil {
		t.Fatalf("HTTP NDJSON traffic fallback error: %v", err)
	}
	if httpUp != 500 || httpDown != 900 {
		t.Fatalf("HTTP NDJSON traffic mismatch: up=%d down=%d", httpUp, httpDown)
	}

	var httpLog ProxyLogEntry
	if err := httpClient.StreamLogs(ctx, "info", func(e ProxyLogEntry) { httpLog = e }); err != nil {
		t.Fatalf("HTTP NDJSON logs fallback error: %v", err)
	}
	if httpLog.Level != "WARN" || strings.Contains(httpLog.Payload, "SUPER_SECRET_KEY") {
		t.Fatalf("HTTP NDJSON log unexpected: %+v", httpLog)
	}
}

func TestClashClient_LogRingBufferCapacity(t *testing.T) {
	client := NewClashClient(ClashClientOptions{
		BaseURL:     "http://127.0.0.1:59876",
		Secret:      "my-secret",
		LogCapacity: 400,
	})
	for i := 0; i < 450; i++ {
		client.AppendLog("info", fmt.Sprintf("line-%03d my-secret listening at 127.0.0.1:59876", i))
	}
	logs := client.Logs(0)
	if len(logs) != 400 {
		t.Fatalf("expected 400 buffered logs, got %d", len(logs))
	}
	if !strings.HasPrefix(logs[0].Payload, "line-050 ") {
		t.Fatalf("expected oldest retained entry to be line-050, got %q", logs[0].Payload)
	}
	if !strings.HasPrefix(logs[399].Payload, "line-449 ") {
		t.Fatalf("expected newest retained entry to be line-449, got %q", logs[399].Payload)
	}
	if strings.Contains(logs[399].Payload, "my-secret") {
		t.Fatalf("expected secret to be redacted in ring buffer")
	}
	if strings.Contains(logs[399].Payload, "127.0.0.1:59876") {
		t.Fatalf("expected Clash API host:port to be redacted in ring buffer, got %q", logs[399].Payload)
	}
	limited := client.Logs(10)
	if len(limited) != 10 || !strings.HasPrefix(limited[0].Payload, "line-440 ") {
		t.Fatalf("expected limited tail of 10 starting at line-440, got len=%d first=%q", len(limited), limited[0].Payload)
	}
}

func TestClashClient_ModeListAndEnrichedConnectionsRates(t *testing.T) {
	secret := "test-secret-enriched"
	var step atomic.Int32
	var patchedMode atomic.Value

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+secret {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/configs":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"mode":      "Rule",
				"mode-list": []string{"CN", "Gaming", "Rule"},
			})
		case r.Method == http.MethodPatch && r.URL.Path == "/configs":
			var body map[string]string
			_ = json.NewDecoder(r.Body).Decode(&body)
			patchedMode.Store(body["mode"])
			w.WriteHeader(http.StatusNoContent)
		case r.Method == http.MethodGet && r.URL.Path == "/connections":
			switch step.Load() {
			case 0:
				_ = json.NewEncoder(w).Encode(map[string]any{
					"uploadTotal":   1000,
					"downloadTotal": 2000,
					"connections": []map[string]any{
						{
							"id":       "conn-live",
							"upload":   1000,
							"download": 2000,
							"start":    "2026-12-04T01:00:00Z",
							"chains":   []string{"Tokyo-01", "Proxy"},
							"rule":     "DOMAIN-SUFFIX",
							"metadata": map[string]any{
								"network":         "tcp",
								"type":            "mixed/mixed-in",
								"sourceIP":        "127.0.0.1",
								"sourcePort":      "54321",
								"host":            "api.github.com",
								"destinationIP":   "140.82.114.6",
								"destinationPort": "443",
							},
						},
						{
							"id":       "conn-closing",
							"upload":   500,
							"download": 800,
							"start":    "2026-12-04T01:00:01Z",
							"chains":   []string{"Direct"},
							"rule":     "IP-CIDR",
							"metadata": map[string]any{
								"network":         "udp",
								"type":            "Mixed",
								"inbound":         "mixed-in",
								"inboundType":     "mixed",
								"sourceIP":        "127.0.0.1",
								"sourcePort":      "55555",
								"destinationIP":   "1.1.1.1",
								"destinationPort": "53",
							},
						},
					},
				})
			default:
				_ = json.NewEncoder(w).Encode(map[string]any{
					"uploadTotal":   5000,
					"downloadTotal": 12000,
					"connections": []map[string]any{
						{
							"id":       "conn-live",
							"upload":   5000,
							"download": 12000,
							"start":    "2026-12-04T01:00:00Z",
							"chains":   []string{"Tokyo-01", "Proxy"},
							"rule":     "DOMAIN-SUFFIX",
							"metadata": map[string]any{
								"network":         "tcp",
								"type":            "mixed/mixed-in",
								"sourceIP":        "127.0.0.1",
								"sourcePort":      "54321",
								"host":            "api.github.com",
								"destinationIP":   "140.82.114.6",
								"destinationPort": "443",
							},
						},
					},
				})
			}
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	client := NewClashClient(ClashClientOptions{BaseURL: srv.URL, Secret: secret})
	ctx := context.Background()

	cfg, err := client.GetConfigs(ctx)
	if err != nil {
		t.Fatalf("GetConfigs failed: %v", err)
	}
	if cfg.Mode != "Rule" || len(cfg.ModeList) != 3 || cfg.ModeList[0] != "CN" || cfg.ModeList[1] != "Gaming" {
		t.Fatalf("unexpected ModeList from GetConfigs: %+v", cfg)
	}
	if err := client.PatchMode(ctx, "Gaming"); err != nil {
		t.Fatalf("PatchMode(Gaming) failed: %v", err)
	}
	if got, _ := patchedMode.Load().(string); got != "Gaming" {
		t.Fatalf("expected canonical mode Gaming patched, got %q", got)
	}

	snap1, err := client.GetConnections(ctx)
	if err != nil {
		t.Fatalf("first GetConnections failed: %v", err)
	}
	if len(snap1.Active) != 2 {
		t.Fatalf("expected 2 active connections, got %d", len(snap1.Active))
	}
	c0 := snap1.Active[0]
	if c0.Inbound != "mixed-in" || c0.InboundType != "mixed" || c0.Outbound != "Tokyo-01" || c0.Source != "127.0.0.1:54321" {
		t.Fatalf("unexpected enriched metadata on conn-live: %+v", c0)
	}

	time.Sleep(60 * time.Millisecond)
	step.Store(1)
	snap2, err := client.GetConnections(ctx)
	if err != nil {
		t.Fatalf("second GetConnections failed: %v", err)
	}
	if len(snap2.Active) != 1 || snap2.Active[0].UpRateBps <= 0 || snap2.Active[0].DownRateBps <= 0 {
		t.Fatalf("expected positive per-connection rates on second poll, got %+v", snap2.Active)
	}
	if len(snap2.Closed) != 1 || snap2.Closed[0].ID != "conn-closing" || !snap2.Closed[0].Closed || snap2.Closed[0].ClosedAt == "" {
		t.Fatalf("expected closed connection with ClosedAt stamped, got %+v", snap2.Closed)
	}
	if _, perr := time.Parse(time.RFC3339, snap2.Closed[0].ClosedAt); perr != nil {
		t.Fatalf("expected RFC3339 ClosedAt, got %q: %v", snap2.Closed[0].ClosedAt, perr)
	}
}

func TestClashClient_GetProxiesSkipsSyntheticGlobalFallbackAndEmptyGroups(t *testing.T) {
	secret := "test-secret-global-fallback"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+secret {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"proxies": map[string]any{
				"GLOBAL": map[string]any{
					"name": "GLOBAL",
					"type": "Fallback",
					"now":  "direct",
					"all":  []string{},
				},
				"EmptySelector": map[string]any{
					"name": "EmptySelector",
					"type": "Selector",
					"now":  "",
					"all":  []string{},
				},
				"direct": map[string]any{
					"name": "direct",
					"type": "Direct",
				},
			},
		})
	}))
	defer srv.Close()

	client := NewClashClient(ClashClientOptions{BaseURL: srv.URL, Secret: secret})
	groups, err := client.GetProxies(context.Background())
	if err != nil {
		t.Fatalf("GetProxies failed: %v", err)
	}
	if len(groups) != 0 {
		t.Fatalf("expected 0 groups when only synthetic GLOBAL Fallback and empty groups exist, got %+v", groups)
	}

	// Also verify synthetic GLOBAL Fallback with non-empty standalone outbounds is skipped.
	srv2 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"proxies": map[string]any{
				"GLOBAL": map[string]any{
					"name": "GLOBAL",
					"type": "Fallback",
					"now":  "node-1",
					"all":  []string{"node-1", "direct"},
				},
				"node-1": map[string]any{"name": "node-1", "type": "VLESS"},
				"direct": map[string]any{"name": "direct", "type": "Direct"},
			},
		})
	}))
	defer srv2.Close()

	client2 := NewClashClient(ClashClientOptions{BaseURL: srv2.URL, Secret: secret})
	groups2, err := client2.GetProxies(context.Background())
	if err != nil {
		t.Fatalf("GetProxies(srv2) failed: %v", err)
	}
	if len(groups2) != 0 {
		t.Fatalf("expected 0 groups for synthetic GLOBAL Fallback with standalone outbounds, got %+v", groups2)
	}
}
