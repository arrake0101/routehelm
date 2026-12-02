package probe

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"

	"routehelm/internal/store"
	"routehelm/internal/vault"
)

func openProbeTestVault(t *testing.T) *vault.Vault {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "probe.db"))
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	v, err := vault.OpenWithKey(st.DB(), []byte("0123456789abcdef0123456789abcdef"))
	if err != nil {
		t.Fatalf("vault.OpenWithKey: %v", err)
	}
	return v
}

func TestBuildSingBoxOutboundAnyTLSNoRealityFields(t *testing.T) {
	anyTLSTarget := SpeedtestProtocolTarget{
		Protocol:   "anytls",
		Host:       "198.51.100.10",
		Port:       8443,
		ServerName: "www.cloudflare.com",
		Password:   "strong-anytls-pass",
		Insecure:   true,
	}
	if !canBuildSingBoxOutbound(anyTLSTarget) {
		t.Fatalf("canBuildSingBoxOutbound must allow AnyTLS without Reality keys")
	}
	outAny := buildSingBoxOutbound(anyTLSTarget, "eth0", net.ParseIP("192.168.1.50"))
	tlsAny, ok := outAny["tls"].(map[string]any)
	if !ok {
		t.Fatalf("expected tls map on AnyTLS outbound: %+v", outAny)
	}
	if _, hasReality := tlsAny["reality"]; hasReality {
		t.Fatalf("AnyTLS outbound MUST NOT contain bogus reality block: %+v", tlsAny)
	}
	if outAny["password"] != "strong-anytls-pass" || tlsAny["insecure"] != true {
		t.Fatalf("unexpected AnyTLS outbound fields: %+v", outAny)
	}

	vlessTarget := SpeedtestProtocolTarget{
		Protocol:         "vless",
		Host:             "198.51.100.10",
		Port:             443,
		ServerName:       "www.microsoft.com",
		UUID:             "11111111-2222-3333-4444-555555555555",
		RealityPublicKey: "pubKeyDemo123",
		RealityShortID:   "a1b2c3d4",
	}
	if !canBuildSingBoxOutbound(vlessTarget) {
		t.Fatalf("canBuildSingBoxOutbound must accept valid VLESS-Reality target")
	}
	outVLESS := buildSingBoxOutbound(vlessTarget, "", nil)
	tlsVLESS := outVLESS["tls"].(map[string]any)
	reality, ok := tlsVLESS["reality"].(map[string]any)
	if !ok || reality["public_key"] != "pubKeyDemo123" || reality["short_id"] != "a1b2c3d4" {
		t.Fatalf("VLESS outbound missing reality block: %+v", outVLESS)
	}
	if outVLESS["flow"] != "xtls-rprx-vision" {
		t.Fatalf("VLESS outbound missing vision flow: %+v", outVLESS)
	}

	// AnyTLS + REALITY (sing-box 1.14.3 canonical stack) MUST emit tls.reality & pbk/sid share URI
	anyRealityTarget := SpeedtestProtocolTarget{
		Protocol:         "anytls",
		Host:             "198.51.100.10",
		Port:             40200,
		ServerName:       "www.apple.com",
		Password:         "strong-anytls-pass",
		RealityPublicKey: "pubKeyDemo123",
		RealityShortID:   "a1b2c3d4",
	}
	outAnyR := buildSingBoxOutbound(anyRealityTarget, "WLAN", net.ParseIP("192.168.1.50"))
	tlsAnyR := outAnyR["tls"].(map[string]any)
	anyR, ok := tlsAnyR["reality"].(map[string]any)
	if !ok || anyR["public_key"] != "pubKeyDemo123" || anyR["short_id"] != "a1b2c3d4" {
		t.Fatalf("AnyTLS+REALITY outbound missing reality block: %+v", outAnyR)
	}
	if _, hasIns := tlsAnyR["insecure"]; hasIns {
		t.Fatalf("AnyTLS+REALITY must not set insecure=true: %+v", tlsAnyR)
	}
	fullURI, redURI := buildProtocolShareURIs(anyRealityTarget, "JP-01")
	if !strings.Contains(fullURI, "pbk=pubKeyDemo123") || !strings.Contains(fullURI, "sid=a1b2c3d4") || !strings.Contains(fullURI, "insecure=0") {
		t.Fatalf("unexpected AnyTLS+REALITY ShareURI: %q", fullURI)
	}
	if strings.Contains(redURI, "strong-anytls-pass") {
		t.Fatalf("AnyTLS+REALITY RedactedURI leaked password: %q", redURI)
	}
}

func TestManagedSingBoxMissingExplicitErrorAndManagedPathPriority(t *testing.T) {
	t.Setenv("ROUTEHELM_SINGBOX_BIN", "")
	t.Setenv("PATH", t.TempDir())
	SetSpeedtestRunnerForTest(nil)

	dataDir := t.TempDir()
	status := ManagedSingBoxStatus(dataDir)
	if status.Installed || status.Source != "missing" {
		t.Fatalf("expected missing managed sing-box, got %+v", status)
	}

	// RunManagedSingBoxSpeedtest MUST explicitly return ErrManagedSingBoxMissing (never fake 0 Mbps!)
	rep, err := RunManagedSingBoxSpeedtest(context.Background(), nil, ManagedSpeedtestRequest{
		HostID:  "h1",
		DataDir: dataDir,
		Protocols: []SpeedtestProtocolTarget{
			{Protocol: "anytls", Host: "198.51.100.10", Port: 8443, Password: "pw"},
		},
	})
	if !errors.Is(err, ErrManagedSingBoxMissing) {
		t.Fatalf("expected ErrManagedSingBoxMissing, got err=%v report=%+v", err, rep)
	}
	if rep.RunnerMode != "missing" {
		t.Fatalf("expected RunnerMode=missing, got %q", rep.RunnerMode)
	}

	// Place a file at <DataDir>/workspace/bin/sing-box(.exe) -> ManagedSingBoxStatus must prefer "managed"
	managedPath := ManagedSingBoxPath(dataDir)
	if err := os.MkdirAll(filepath.Dir(managedPath), 0o700); err != nil {
		t.Fatalf("mkdir managed bin dir: %v", err)
	}
	if err := os.WriteFile(managedPath, []byte("stub-binary"), 0o700); err != nil {
		t.Fatalf("write stub binary: %v", err)
	}
	st2 := ManagedSingBoxStatus(dataDir)
	if !st2.Installed || st2.Source != "managed" || st2.Path != managedPath {
		t.Fatalf("expected managed source at %q, got %+v", managedPath, st2)
	}
}

func TestDownloadManagedSingBoxVerifiesSHA256(t *testing.T) {
	SetAllowLoopbackCFSMForTest(true)
	t.Cleanup(func() {
		SetAllowLoopbackCFSMForTest(false)
		SetManagedSingBoxDownloadOverrideForTest("", nil)
	})
	t.Setenv("ROUTEHELM_SINGBOX_BIN", "")
	t.Setenv("PATH", t.TempDir())

	osName, archName, ext, err := singBoxPlatformAssetSpec(runtime.GOOS, runtime.GOARCH)
	if err != nil {
		t.Skipf("unsupported platform %s/%s: %v", runtime.GOOS, runtime.GOARCH, err)
	}
	ver := "1.12.15"
	assetName := fmt.Sprintf("sing-box-%s-%s-%s.%s", ver, osName, archName, ext)
	binName := "sing-box"
	if runtime.GOOS == "windows" {
		binName = "sing-box.exe"
	}
	fakeBinary := []byte("ELF-OR-PE-FAKE-SINGBOX-BINARY-WAVE29")

	var archiveBuf bytes.Buffer
	if ext == "zip" {
		zw := zip.NewWriter(&archiveBuf)
		fw, err := zw.Create(fmt.Sprintf("sing-box-%s-%s-%s/%s", ver, osName, archName, binName))
		if err != nil {
			t.Fatalf("zip create: %v", err)
		}
		_, _ = fw.Write(fakeBinary)
		_ = zw.Close()
	} else {
		gz := gzip.NewWriter(&archiveBuf)
		tw := tar.NewWriter(gz)
		_ = tw.WriteHeader(&tar.Header{
			Name:     fmt.Sprintf("sing-box-%s-%s-%s/%s", ver, osName, archName, binName),
			Typeflag: tar.TypeReg,
			Mode:     0o755,
			Size:     int64(len(fakeBinary)),
		})
		_, _ = tw.Write(fakeBinary)
		_ = tw.Close()
		_ = gz.Close()
	}
	archiveBytes := archiveBuf.Bytes()
	sum := sha256.Sum256(archiveBytes)
	validSHA := hex.EncodeToString(sum[:])
	serveSHA := validSHA

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "sha256sums.txt"):
			fmt.Fprintf(w, "%s  %s\n", serveSHA, assetName)
		case strings.HasSuffix(r.URL.Path, assetName):
			_, _ = w.Write(archiveBytes)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()
	SetManagedSingBoxDownloadOverrideForTest(srv.URL, srv.Client())

	// 1. Valid SHA-256 succeeds and places binary under <DataDir>/workspace/bin/
	dataDir := t.TempDir()
	info, err := DownloadManagedSingBox(context.Background(), dataDir, ver)
	if err != nil {
		t.Fatalf("DownloadManagedSingBox valid: %v", err)
	}
	if !info.Installed || info.Source != "managed" {
		t.Fatalf("unexpected ManagedSingBoxInfo: %+v", info)
	}
	gotBytes, err := os.ReadFile(ManagedSingBoxPath(dataDir))
	if err != nil || !bytes.Equal(gotBytes, fakeBinary) {
		t.Fatalf("installed binary bytes mismatch: err=%v len=%d", err, len(gotBytes))
	}

	// 2. Tampered SHA-256 fails and writes NOTHING to target dir
	serveSHA = strings.Repeat("0", 64)
	badDir := t.TempDir()
	if _, err := DownloadManagedSingBox(context.Background(), badDir, ver); err == nil || !strings.Contains(err.Error(), "SHA-256 mismatch") {
		t.Fatalf("expected SHA-256 mismatch error, got %v", err)
	}
	if _, err := os.Stat(ManagedSingBoxPath(badDir)); !os.IsNotExist(err) {
		t.Fatalf("tampered download must not create target binary")
	}
}

func TestRunManagedSingBoxSpeedtestWithVaultRefsAndShareURIs(t *testing.T) {
	v := openProbeTestVault(t)
	ctx := context.Background()

	vlessUUID := "aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee"
	anyTLSPass := "SuperSecretAnyTLSPass9988!"

	uuidMeta, err := v.Store(ctx, vault.ScopeFlow, "vless uuid", vault.KindFlowSecret, vault.SecretPayload{
		Secret: vlessUUID,
	})
	if err != nil {
		t.Fatalf("vault Store uuid: %v", err)
	}
	uuidRef := uuidMeta.Ref
	passMeta, err := v.Store(ctx, vault.ScopeFlow, "anytls pass", vault.KindFlowSecret, vault.SecretPayload{
		Secret: anyTLSPass,
	})
	if err != nil {
		t.Fatalf("vault Store pass: %v", err)
	}
	passRef := passMeta.Ref

	SetSpeedtestRunnerForTest(func(_ context.Context, _ string, _ net.IP, tgt SpeedtestProtocolTarget, _ string, _ int64, _ int) SpeedtestProtocolResult {
		if tgt.Protocol == "vless" {
			if tgt.UUID != vlessUUID {
				t.Errorf("expected resolved vless UUID, got %q", tgt.UUID)
			}
			return SpeedtestProtocolResult{
				Protocol:         "vless",
				Host:             tgt.Host,
				Port:             tgt.Port,
				Reachable:        true,
				TTFBMs:           85,
				SingleStreamMbps: 145.5,
				ConcurrentMbps:   320.2,
			}
		}
		if tgt.Password != anyTLSPass {
			t.Errorf("expected resolved anytls password, got %q", tgt.Password)
		}
		return SpeedtestProtocolResult{
			Protocol:         "anytls",
			Host:             tgt.Host,
			Port:             tgt.Port,
			Reachable:        true,
			TTFBMs:           92,
			SingleStreamMbps: 110.0,
			ConcurrentMbps:   250.0,
		}
	})
	t.Cleanup(func() { SetSpeedtestRunnerForTest(nil) })

	rep, err := RunManagedSingBoxSpeedtest(ctx, v, ManagedSpeedtestRequest{
		HostID:   "h-tokyo-1",
		HostName: "Tokyo-01",
		DataDir:  t.TempDir(),
		Protocols: []SpeedtestProtocolTarget{
			{
				Protocol:         "vless",
				Host:             "198.51.100.22",
				Port:             443,
				ServerName:       "www.microsoft.com",
				RealityPublicKey: "pubKeyXYZ",
				RealityShortID:   "abcd1234",
				UUIDSecretRef:    uuidRef,
			},
			{
				Protocol:          "anytls",
				Host:              "198.51.100.22",
				Port:              8443,
				ServerName:        "www.cloudflare.com",
				PasswordSecretRef: passRef,
				Insecure:          true,
			},
		},
	})
	if err != nil {
		t.Fatalf("RunManagedSingBoxSpeedtest: %v", err)
	}
	if rep.RecommendedProto != "vless" || len(rep.ShareNodes) != 2 {
		t.Fatalf("unexpected managed speedtest report: %+v", rep)
	}

	n0 := rep.ShareNodes[0]
	if !strings.HasPrefix(n0.ShareURI, "vless://"+vlessUUID+"@198.51.100.22:443?") || !strings.Contains(n0.ShareURI, "pbk=pubKeyXYZ") {
		t.Fatalf("unexpected VLESS ShareURI: %q", n0.ShareURI)
	}
	if strings.Contains(n0.RedactedURI, vlessUUID) || !strings.Contains(n0.RedactedURI, "[REDACTED]") {
		t.Fatalf("VLESS RedactedURI leaked secret: %q", n0.RedactedURI)
	}
	if n0.QRPayload != n0.ShareURI || n0.SecretRef != uuidRef || !n0.Recommended {
		t.Fatalf("VLESS ShareNode metadata mismatch: %+v", n0)
	}

	n1 := rep.ShareNodes[1]
	if !strings.HasPrefix(n1.ShareURI, "anytls://") || !strings.Contains(n1.ShareURI, "insecure=1") {
		t.Fatalf("unexpected AnyTLS ShareURI: %q", n1.ShareURI)
	}
	if strings.Contains(n1.RedactedURI, anyTLSPass) || !strings.Contains(n1.RedactedURI, "[REDACTED]") {
		t.Fatalf("AnyTLS RedactedURI leaked secret: %q", n1.RedactedURI)
	}
}

func TestVerifyCFSMMonitorHeartbeatEndpointsFreshnessAndWSFallback(t *testing.T) {
	SetAllowLoopbackCFSMForTest(true)
	t.Cleanup(func() { SetAllowLoopbackCFSMForTest(false) })

	v := openProbeTestVault(t)
	ctx := context.Background()
	apiSecret := "cfsm-panel-api-secret-xyz789"
	secretMeta, err := v.Store(ctx, vault.ScopeFlow, "CFSM API Secret", vault.KindFlowSecret, vault.SecretPayload{
		Secret: apiSecret,
	})
	if err != nil {
		t.Fatalf("vault Store: %v", err)
	}
	secretRef := secretMeta.Ref

	startedAt := time.Now().UTC().Truncate(time.Second)

	// Case 1: Primary GET /api/servers with fresh timestamp + Vault secret auth
	t.Run("PrimaryAPIServersFreshMatch", func(t *testing.T) {
		var sawAuth, sawHeader string
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			sawAuth = r.Header.Get("Authorization")
			sawHeader = r.Header.Get("X-API-Secret")
			if r.URL.Path == "/api/servers" {
				_ = json.NewEncoder(w).Encode(map[string]any{
					"servers": []map[string]any{
						{
							"id":         "node-tokyo",
							"name":       "Tokyo Edge",
							"ip":         "203.0.113.55",
							"online":     true,
							"cpu":        12.5,
							"mem":        41.2,
							"latencyMs":  28,
							"updated_at": startedAt.Add(3 * time.Second).Format(time.RFC3339),
						},
					},
				})
				return
			}
			w.WriteHeader(http.StatusNotFound)
		}))
		defer srv.Close()

		res, err := VerifyCFSMMonitorHeartbeat(ctx, v, CFSMMonitorVerifyRequest{
			PanelURL:     srv.URL + "/update", // verifies /update suffix stripping!
			APISecretRef: secretRef,
			HostIP:       "203.0.113.55",
			StartedAt:    startedAt,
			Timeout:      2 * time.Second,
			PollInterval: 50 * time.Millisecond,
		})
		if err != nil {
			t.Fatalf("VerifyCFSMMonitorHeartbeat: %v", err)
		}
		if !res.Online || res.MatchedBy != "ip" || res.SourceEndpoint != "/api/servers" || res.CPU != 12.5 || res.Mem != 41.2 {
			t.Fatalf("unexpected verify result: %+v", res)
		}
		if sawAuth != "Bearer "+apiSecret || sawHeader != apiSecret {
			t.Fatalf("expected API_SECRET auth headers, got auth=%q x-api-secret=%q", sawAuth, sawHeader)
		}
	})

	// Case 2: Stale pre-install timestamp MUST be rejected (Online == false + TroubleshootHints)
	t.Run("RejectStalePreInstallTimestamp", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/api/servers" {
				_ = json.NewEncoder(w).Encode([]map[string]any{
					{
						"id":         "node-stale",
						"name":       "Stale Node",
						"online":     true,
						"updated_at": startedAt.Add(-10 * time.Minute).Format(time.RFC3339),
					},
				})
				return
			}
			w.WriteHeader(http.StatusNotFound)
		}))
		defer srv.Close()

		res, err := VerifyCFSMMonitorHeartbeat(ctx, v, CFSMMonitorVerifyRequest{
			PanelURL:     srv.URL,
			HostID:       "node-stale",
			StartedAt:    startedAt,
			Timeout:      180 * time.Millisecond,
			PollInterval: 50 * time.Millisecond,
		})
		if err != nil {
			t.Fatalf("expected nil error on timeout result, got %v", err)
		}
		if res.Online || len(res.TroubleshootHints) == 0 {
			t.Fatalf("stale timestamp must not pass verification: %+v", res)
		}
	})

	// Case 3: Fallback to /api/server when /api/servers returns 404
	t.Run("FallbackAPIServerSingular", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/api/server" {
				_ = json.NewEncoder(w).Encode(map[string]any{
					"data": []map[string]any{
						{
							"id":        "node-hk",
							"name":      "HK-01",
							"status":    "online",
							"timestamp": startedAt.Add(2 * time.Second).Unix(),
						},
					},
				})
				return
			}
			w.WriteHeader(http.StatusNotFound)
		}))
		defer srv.Close()

		res, err := VerifyCFSMMonitorHeartbeat(ctx, nil, CFSMMonitorVerifyRequest{
			PanelURL:     srv.URL,
			HostName:     "HK-01",
			StartedAt:    startedAt,
			Timeout:      2 * time.Second,
			PollInterval: 50 * time.Millisecond,
		})
		if err != nil {
			t.Fatalf("VerifyCFSMMonitorHeartbeat: %v", err)
		}
		if !res.Online || res.MatchedBy != "name" || res.SourceEndpoint != "/api/server" {
			t.Fatalf("expected /api/server match, got %+v", res)
		}
	})

	// Case 4: Fallback to /api/ws?subscribe=all WebSocket snapshot when REST endpoints 404
	t.Run("FallbackWebSocketSubscribeAll", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/api/ws" {
				c, err := websocket.Accept(w, r, nil)
				if err != nil {
					return
				}
				defer c.CloseNow()
				payload, _ := json.Marshal(map[string]any{
					"type": "servers",
					"servers": []map[string]any{
						{
							"id":         "ws-node-1",
							"name":       "SG-WS",
							"online":     true,
							"cpu":        7.5,
							"updated_at": startedAt.Add(1 * time.Second).Format(time.RFC3339),
						},
					},
				})
				_ = c.Write(r.Context(), websocket.MessageText, payload)
				_ = c.Close(websocket.StatusNormalClosure, "done")
				return
			}
			w.WriteHeader(http.StatusNotFound)
		}))
		defer srv.Close()

		res, err := VerifyCFSMMonitorHeartbeat(ctx, nil, CFSMMonitorVerifyRequest{
			PanelURL:     srv.URL,
			HostID:       "ws-node-1",
			StartedAt:    startedAt,
			Timeout:      2 * time.Second,
			PollInterval: 50 * time.Millisecond,
		})
		if err != nil {
			t.Fatalf("VerifyCFSMMonitorHeartbeat WS: %v", err)
		}
		if !res.Online || res.MatchedBy != "id" || res.SourceEndpoint != "/api/ws" || res.CPU != 7.5 {
			t.Fatalf("expected /api/ws match, got %+v", res)
		}
	})
}

func TestVerifyCFSMMonitorHeartbeatUpstreamAPIContract(t *testing.T) {
	SetAllowLoopbackCFSMForTest(true)
	t.Cleanup(func() { SetAllowLoopbackCFSMForTest(false) })

	ctx := context.Background()
	startedAt := time.Now().UTC().Truncate(time.Second)

	// 1. Upstream GET /api/servers: static creation `timestamp` (old), `last_updated: 0`,
	//    real-time DO `latestReportUpdates` with `ram_used`/`ram_total` -> MUST match & compute Mem%.
	t.Run("LatestReportUpdatesAndRamUsedTotal", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/api/servers" {
				_ = json.NewEncoder(w).Encode(map[string]any{
					"servers": []map[string]any{
						{
							"id":           "9b2c4d3e-1a2b-4c5d-9e8f-7a6b5c4d3e2f",
							"name":         "JP-Edge-01",
							"timestamp":    startedAt.Add(-24 * time.Hour).UnixMilli(),
							"last_updated": 0,
							"cpu":          0,
							"ram_used":     0,
							"ram_total":    256,
						},
					},
					"latestReportUpdates": []map[string]any{
						{
							"serverId": "9b2c4d3e-1a2b-4c5d-9e8f-7a6b5c4d3e2f",
							"reportTs": startedAt.Add(2 * time.Second).UnixMilli(),
							"samples": []map[string]any{
								{
									"ts": startedAt.Add(2 * time.Second).UnixMilli(),
									"data": map[string]any{
										"cpu":       18.4,
										"ram_used":  128,
										"ram_total": 256,
									},
								},
							},
						},
					},
				})
				return
			}
			w.WriteHeader(http.StatusNotFound)
		}))
		defer srv.Close()

		res, err := VerifyCFSMMonitorHeartbeat(ctx, nil, CFSMMonitorVerifyRequest{
			PanelURL:     srv.URL,
			HostName:     "JP-Edge-01",
			StartedAt:    startedAt,
			Timeout:      2 * time.Second,
			PollInterval: 50 * time.Millisecond,
		})
		if err != nil {
			t.Fatalf("VerifyCFSMMonitorHeartbeat: %v", err)
		}
		if !res.Online || res.MatchedBy != "name" || res.CPU != 18.4 || res.Mem != 50.0 {
			t.Fatalf("unexpected upstream verify result: %+v", res)
		}
	})

	// 2. Freshly created server with `timestamp: now` but `last_updated: 0` MUST NOT pass as online.
	t.Run("RejectZeroLastUpdatedEvenIfCreationTimestampFresh", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/api/servers" {
				_ = json.NewEncoder(w).Encode(map[string]any{
					"servers": []map[string]any{
						{
							"id":           "uuid-fresh-row-no-hb",
							"name":         "NoHeartbeatYet",
							"timestamp":    startedAt.Add(1 * time.Second).UnixMilli(),
							"last_updated": 0,
						},
					},
				})
				return
			}
			w.WriteHeader(http.StatusNotFound)
		}))
		defer srv.Close()

		res, err := VerifyCFSMMonitorHeartbeat(ctx, nil, CFSMMonitorVerifyRequest{
			PanelURL:     srv.URL,
			HostName:     "NoHeartbeatYet",
			StartedAt:    startedAt,
			Timeout:      160 * time.Millisecond,
			PollInterval: 40 * time.Millisecond,
		})
		if err != nil {
			t.Fatalf("unexpected err: %v", err)
		}
		if res.Online {
			t.Fatalf("server with last_updated=0 must not be marked online: %+v", res)
		}
	})

	// 3. Private panel (401 on /api/servers without JWT) -> auto login via POST /admin/api -> JWT succeeds.
	t.Run("PrivatePanelAdminJWTLoginFallback", func(t *testing.T) {
		const secret = "real-api-secret-001"
		const fakeJWT = "eyJhbGciOiJIUzI1NiJ9.eyJzdWIiOiJhZG1pbiJ9.sig"
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/admin/api" && r.Method == http.MethodPost {
				var body map[string]any
				_ = json.NewDecoder(r.Body).Decode(&body)
				if body["action"] == "login" && body["password"] == secret {
					_ = json.NewEncoder(w).Encode(map[string]any{"token": fakeJWT})
					return
				}
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			if r.URL.Path == "/api/servers" {
				if r.Header.Get("Authorization") != "Bearer "+fakeJWT {
					w.WriteHeader(http.StatusUnauthorized)
					return
				}
				_ = json.NewEncoder(w).Encode(map[string]any{
					"servers": []map[string]any{
						{
							"id":           "uuid-priv-1",
							"name":         "PrivateNode",
							"last_updated": startedAt.Add(3 * time.Second).UnixMilli(),
							"cpu":          9.5,
							"ram_used":     64,
							"ram_total":    256,
						},
					},
				})
				return
			}
			w.WriteHeader(http.StatusNotFound)
		}))
		defer srv.Close()

		res, err := VerifyCFSMMonitorHeartbeat(ctx, nil, CFSMMonitorVerifyRequest{
			PanelURL:     srv.URL,
			APISecret:    secret,
			HostName:     "PrivateNode",
			StartedAt:    startedAt,
			Timeout:      2 * time.Second,
			PollInterval: 50 * time.Millisecond,
		})
		if err != nil {
			t.Fatalf("VerifyCFSMMonitorHeartbeat private: %v", err)
		}
		if !res.Online || res.CPU != 9.5 || res.Mem != 25.0 {
			t.Fatalf("expected private JWT match, got %+v", res)
		}
	})

	// 4. Upstream WS /api/ws?subscribe=all requires client {"type":"subscribe"} before sending batchUpdate.
	t.Run("UpstreamWSSubscribeHandshakeAndBatchUpdate", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/api/ws" {
				c, err := websocket.Accept(w, r, nil)
				if err != nil {
					return
				}
				defer c.CloseNow()
				_ = c.Write(r.Context(), websocket.MessageText, []byte(`{"type":"hello","ts":1737638400000,"subscribed":"all"}`))
				_, subRaw, err := c.Read(r.Context())
				if err != nil {
					return
				}
				var sub map[string]any
				_ = json.Unmarshal(subRaw, &sub)
				if sub["type"] != "subscribe" {
					return
				}
				_ = c.Write(r.Context(), websocket.MessageText, []byte(`{"type":"subscribed","count":1}`))
				upd, _ := json.Marshal(map[string]any{
					"type": "batchUpdate",
					"updates": []map[string]any{
						{
							"serverId": "ws-uuid-42",
							"samples": []map[string]any{
								{
									"ts": startedAt.Add(4 * time.Second).UnixMilli(),
									"data": map[string]any{
										"cpu":       22.0,
										"ram_used":  50,
										"ram_total": 200,
									},
								},
							},
						},
					},
				})
				_ = c.Write(r.Context(), websocket.MessageText, upd)
				_ = c.Close(websocket.StatusNormalClosure, "done")
				return
			}
			w.WriteHeader(http.StatusNotFound)
		}))
		defer srv.Close()

		res, err := VerifyCFSMMonitorHeartbeat(ctx, nil, CFSMMonitorVerifyRequest{
			PanelURL:     srv.URL,
			HostID:       "ws-uuid-42",
			StartedAt:    startedAt,
			Timeout:      2 * time.Second,
			PollInterval: 50 * time.Millisecond,
		})
		if err != nil {
			t.Fatalf("VerifyCFSMMonitorHeartbeat WS batchUpdate: %v", err)
		}
		if !res.Online || res.SourceEndpoint != "/api/ws" || res.CPU != 22.0 || res.Mem != 25.0 {
			t.Fatalf("expected WS batchUpdate match, got %+v", res)
		}
	})

	// 5. Explicit `last_updated: 0` MUST be rejected even when stale `is_online: true` is present.
	t.Run("RejectZeroLastUpdatedEvenWithOnlineFlagTrue", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/api/servers" {
				_ = json.NewEncoder(w).Encode(map[string]any{
					"servers": []map[string]any{
						{
							"id":           "uuid-stale-flag-0",
							"name":         "StaleOnlineFlag",
							"is_online":    true,
							"online":       true,
							"timestamp":    startedAt.Add(1 * time.Second).UnixMilli(),
							"last_updated": 0,
						},
					},
				})
				return
			}
			w.WriteHeader(http.StatusNotFound)
		}))
		defer srv.Close()

		res, err := VerifyCFSMMonitorHeartbeat(ctx, nil, CFSMMonitorVerifyRequest{
			PanelURL:     srv.URL,
			HostName:     "StaleOnlineFlag",
			StartedAt:    startedAt,
			Timeout:      160 * time.Millisecond,
			PollInterval: 40 * time.Millisecond,
		})
		if err != nil {
			t.Fatalf("unexpected err: %v", err)
		}
		if res.Online {
			t.Fatalf("server with explicit last_updated=0 must NEVER pass online even when is_online=true: %+v", res)
		}
	})

	// 6. scrubCFSMVerifyErr MUST redact BOTH API secret and admin JWT (raw + query-escaped).
	t.Run("ScrubsAdminJWTFromVerifyErrors", func(t *testing.T) {
		const rawSecret = "cfsm-secret-alpha+1/2"
		const rawJWT = "eyJhbGciOiJIUzI1NiJ9.eyJzdWIiOiJhZG1pbiJ9.sigToken99"
		errMsg := fmt.Sprintf("dial wss://panel.example/api/ws?token=%s&s=%s failed (%s)", rawJWT, rawSecret, rawSecret)
		scrubbed := scrubCFSMVerifyErr(nil, errMsg, rawSecret, rawJWT)
		if strings.Contains(scrubbed, rawSecret) || strings.Contains(scrubbed, rawJWT) {
			t.Fatalf("scrubCFSMVerifyErr leaked secret or adminJWT: %q", scrubbed)
		}
	})
}
