package app

import (
	"bufio"
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"testing/fstest"
	"time"

	"github.com/coder/websocket"
	gossh "golang.org/x/crypto/ssh"

	"routehelm/internal/agent"
	"routehelm/internal/config"
	"routehelm/internal/store"
	"routehelm/internal/testfixtures/agenthttp"
	"routehelm/internal/testfixtures/sshserver"
	"routehelm/internal/vault"
)

var (
	testServerTokensMu sync.RWMutex
	testServerTokens   = make(map[string]string)
)

func newTestBridgeServer(t *testing.T, deps *Deps, assets fs.FS) (*httptest.Server, string) {
	t.Helper()
	h := NewHTTPHandler(deps, assets)
	tok := BridgeTokenOf(h)
	srv := httptest.NewServer(h)
	testServerTokensMu.Lock()
	testServerTokens[srv.URL] = tok
	testServerTokensMu.Unlock()
	t.Cleanup(func() {
		srv.Close()
		testServerTokensMu.Lock()
		delete(testServerTokens, srv.URL)
		testServerTokensMu.Unlock()
	})
	return srv, tok
}

func tokenForTestServer(baseURL string) string {
	testServerTokensMu.RLock()
	defer testServerTokensMu.RUnlock()
	return testServerTokens[baseURL]
}

func newAuthTestHandler(deps *Deps, assets fs.FS) http.Handler {
	h := NewHTTPHandler(deps, assets)
	tok := BridgeTokenOf(h)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") == "" && tok != "" {
			r.Header.Set("Authorization", "Bearer "+tok)
		}
		h.ServeHTTP(w, r)
	})
}

func doAuthPost(client *http.Client, baseURL, path string, body []byte) (*http.Response, error) {
	if client == nil {
		client = http.DefaultClient
	}
	req, err := http.NewRequest(http.MethodPost, baseURL+path, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	if tok := tokenForTestServer(baseURL); tok != "" {
		req.Header.Set("Authorization", "Bearer "+tok)
	}
	return client.Do(req)
}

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

	srv, _ := newTestBridgeServer(t, deps, nil)

	resp, err := http.Get(srv.URL + "/api/health")
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("health check failed: %v %+v", err, resp)
	}
	_ = resp.Body.Close()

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

	// 7. Verify index.html injection in headless asset serving (both API base & bridge token meta)
	mockFS := fstest.MapFS{
		"frontend/dist/index.html": &fstest.MapFile{
			Data: []byte("<html><head><title>Test</title></head><body></body></html>"),
		},
	}
	assetSrv, assetTok := newTestBridgeServer(t, deps, mockFS)
	idxResp, err := http.Get(assetSrv.URL + "/")
	if err != nil || idxResp.StatusCode != http.StatusOK {
		t.Fatalf("GET / failed: %v %+v", err, idxResp)
	}
	idxBytes, _ := io.ReadAll(idxResp.Body)
	_ = idxResp.Body.Close()
	if !strings.Contains(string(idxBytes), "__ROUTEHELM_HTTP_API__") || !strings.Contains(string(idxBytes), `<meta name="rh-bridge-token" content="`+assetTok+`"`) {
		t.Fatalf("expected headless bridge script + rh-bridge-token meta injection in index.html, got: %s", string(idxBytes))
	}
}

func callRPC(t *testing.T, baseURL, method string, body any, wantStatus int) map[string]any {
	t.Helper()
	b, _ := json.Marshal(body)
	resp, err := doAuthPost(http.DefaultClient, baseURL, "/api/rpc/"+method, b)
	if err != nil {
		t.Fatalf("POST %s: %v", method, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != wantStatus {
		raw, _ := io.ReadAll(resp.Body)
		t.Fatalf("POST %s status=%d, want %d (body=%s)", method, resp.StatusCode, wantStatus, string(raw))
	}
	var out map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		t.Fatalf("decode %s response: %v", method, err)
	}
	return out
}

func TestHTTPBridgeSSEDisconnectChurnRace(t *testing.T) {
	t.Run("AuditAndEmitChurn", func(t *testing.T) {
		home := t.TempDir()
		t.Setenv("ROUTEHELM_HOME", home)
		paths, err := config.ResolveHomePathsAt(home)
		if err != nil {
			t.Fatalf("ResolveHomePathsAt: %v", err)
		}
		deps, err := NewDeps(paths)
		if err != nil {
			t.Fatalf("NewDeps: %v", err)
		}
		defer deps.Close()

		srv, tok := newTestBridgeServer(t, deps, nil)

		stopCtx, stopCancel := context.WithCancel(context.Background())
		defer stopCancel()

		var errMu sync.Mutex
		var errs []string
		recordErr := func(msg string) {
			errMu.Lock()
			errs = append(errs, msg)
			errMu.Unlock()
		}

		client := &http.Client{
			Transport: &http.Transport{
				DisableKeepAlives: true,
			},
		}
		defer client.CloseIdleConnections()

		// 1. Concurrent SSE /api/events clients connecting and immediately disconnecting after initial chunk.
		var sseWG sync.WaitGroup
		for w := 0; w < 8; w++ {
			sseWG.Add(1)
			go func(workerID int) {
				defer sseWG.Done()
				for i := 0; i < 40; i++ {
					if stopCtx.Err() != nil {
						return
					}
					reqCtx, cancel := context.WithTimeout(stopCtx, 200*time.Millisecond)
					req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, srv.URL+"/api/events", nil)
					if err != nil {
						cancel()
						continue
					}
					req.Header.Set("Authorization", "Bearer "+tok)
					resp, err := client.Do(req)
					if err == nil && resp != nil {
						buf := make([]byte, 64)
						_, _ = resp.Body.Read(buf)
						_ = resp.Body.Close()
					}
					cancel()
				}
			}(w)
		}

		// 2. Concurrent LogBus.Subscribe / unsub churn to verify LogBus.Publish vs Subscribe synchronization.
		var logSubWG sync.WaitGroup
		for w := 0; w < 4; w++ {
			logSubWG.Add(1)
			go func() {
				defer logSubWG.Done()
				for i := 0; i < 60; i++ {
					if stopCtx.Err() != nil {
						return
					}
					ch, unsub := deps.Logs.Subscribe()
					select {
					case <-ch:
					case <-time.After(time.Millisecond):
					}
					unsub()
				}
			}()
		}

		// 3. Concurrent LogService.PublishClientAudit HTTP RPC + Deps.Emit storm.
		var emitWG sync.WaitGroup
		for w := 0; w < 4; w++ {
			emitWG.Add(1)
			go func(workerID int) {
				defer emitWG.Done()
				for i := 0; i < 50; i++ {
					body, _ := json.Marshal(map[string]string{
						"category": "workflow",
						"level":    "info",
						"source":   fmt.Sprintf("churn.worker.%d", workerID),
						"message":  fmt.Sprintf("sse disconnect churn event %d", i),
					})
					resp, err := doAuthPost(client, srv.URL, "/api/rpc/LogService.PublishClientAudit", body)
					if err != nil {
						recordErr(fmt.Sprintf("PublishClientAudit w=%d i=%d err=%v", workerID, i, err))
						return
					}
					_ = resp.Body.Close()
					if resp.StatusCode != http.StatusOK {
						recordErr(fmt.Sprintf("PublishClientAudit w=%d i=%d status=%d", workerID, i, resp.StatusCode))
						return
					}
					deps.Emit("workflow:event", map[string]any{
						"worker": workerID,
						"seq":    i,
					})
				}
			}(w)
		}

		emitWG.Wait()
		stopCancel()
		sseWG.Wait()
		logSubWG.Wait()

		if len(errs) > 0 {
			t.Fatalf("unexpected churn errors: %v", errs)
		}
		healthResp, err := client.Get(srv.URL + "/api/health")
		if err != nil || healthResp.StatusCode != http.StatusOK {
			t.Fatalf("server unhealthy after SSE churn: err=%v resp=%+v", err, healthResp)
		}
		_ = healthResp.Body.Close()
	})

	t.Run("ParallelWorkflowRunWithSSEChurn", func(t *testing.T) {
		home := t.TempDir()
		t.Setenv("ROUTEHELM_HOME", home)
		paths, err := config.ResolveHomePathsAt(home)
		if err != nil {
			t.Fatalf("ResolveHomePathsAt: %v", err)
		}
		deps, err := NewDeps(paths)
		if err != nil {
			t.Fatalf("NewDeps: %v", err)
		}
		defer deps.Close()

		sshSrv, err := sshserver.NewServer(t.TempDir())
		if err != nil {
			t.Fatalf("sshserver.NewServer: %v", err)
		}
		defer sshSrv.Close()

		probeTS := httptest.NewServer(sshSrv.ProbeHTTPHandler())
		defer probeTS.Close()
		t.Setenv("ROUTEHELM_SCAMALYTICS_URL", probeTS.URL+"/ip/{ip}")
		t.Setenv("ROUTEHELM_SPEEDTEST_URL", probeTS.URL+"/speedtest/stream?mb=8")

		httpSrv, err := agenthttp.NewServer()
		if err != nil {
			t.Fatalf("agenthttp.NewServer: %v", err)
		}
		defer httpSrv.Close()
		_ = httpSrv.SetMagpieRunning(true)
		t.Setenv("ROUTEHELM_MAGPIE_URL", httpSrv.MagpieURL())

		ctx := context.Background()
		pwMeta, err := deps.Vault.Store(ctx, vault.ScopeSSH, "Churn SSH PW", vault.KindSSHPassword, vault.SecretPayload{
			Secret:   sshserver.DefaultTestPassword,
			Username: "root",
		})
		if err != nil {
			t.Fatalf("Vault.Store: %v", err)
		}
		for _, p := range sshserver.DefaultProfiles() {
			if p.HostID != "jp-tokyo-01" && p.HostID != "sg-bgp-02" {
				continue
			}
			if err := deps.Store.UpsertHost(ctx, store.HostRecord{
				ID:          p.HostID,
				Name:        p.Name,
				Host:        "127.0.0.1",
				Port:        sshSrv.Port(p.HostID),
				Username:    p.Username,
				CredRef:     pwMeta.Ref,
				Role:        p.Role,
				MonthlyBwGB: p.MonthlyBwGB,
				UsedBwGB:    p.UsedBwGB,
				NetworkMode: "public_ip",
			}); err != nil {
				t.Fatalf("UpsertHost %s: %v", p.HostID, err)
			}
		}

		srv, tok := newTestBridgeServer(t, deps, nil)

		createRes := callRPC(t, srv.URL, "FlowService.CreateFlow", map[string]any{
			"slug": "sse-churn-readonly",
			"name": "SSE Churn Parallel Flow",
			"rawYaml": `version: 2
name: "SSE Churn Parallel Flow"
read_only: true
steps:
  - id: 01-ping
    title: "Readonly Ping"
    kind: script
    read_only: true
    entry: scripts/01-ping/run.sh
`,
			"files": map[string]string{
				"scripts/01-ping/run.sh": "#!/usr/bin/env sh\nset -eu\necho \"ok-$RH_HOST_ID\"\n",
			},
		}, http.StatusOK)
		if createRes["result"] == nil {
			t.Fatalf("expected created flow result, got %+v", createRes)
		}

		churnCtx, churnCancel := context.WithCancel(context.Background())
		defer churnCancel()

		sseClient := &http.Client{
			Transport: &http.Transport{
				DisableKeepAlives: true,
			},
		}
		defer sseClient.CloseIdleConnections()
		var sseWG sync.WaitGroup
		for w := 0; w < 4; w++ {
			sseWG.Add(1)
			go func() {
				defer sseWG.Done()
				for churnCtx.Err() == nil {
					reqCtx, cancel := context.WithTimeout(churnCtx, 250*time.Millisecond)
					req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, srv.URL+"/api/events", nil)
					if err != nil {
						cancel()
						return
					}
					req.Header.Set("Authorization", "Bearer "+tok)
					resp, err := sseClient.Do(req)
					if err == nil && resp != nil {
						buf := make([]byte, 128)
						_, _ = resp.Body.Read(buf)
						_ = resp.Body.Close()
					}
					cancel()
					select {
					case <-churnCtx.Done():
						return
					case <-time.After(2 * time.Millisecond):
					}
				}
			}()
		}

		for round := 0; round < 3; round++ {
			runRes := callRPC(t, srv.URL, "FlowService.RunFlow", map[string]any{
				"slug":            "sse-churn-readonly",
				"hostIdsOverride": []string{"jp-tokyo-01", "sg-bgp-02"},
			}, http.StatusOK)
			runWrap, _ := runRes["result"].(map[string]any)
			resObj, _ := runWrap["result"].(map[string]any)
			runRec, _ := resObj["run"].(map[string]any)
			if runRec["status"] != "succeeded" {
				churnCancel()
				sseWG.Wait()
				t.Fatalf("round %d expected succeeded flow run, got %+v", round, runWrap)
			}
		}

		churnCancel()
		sseWG.Wait()

		healthResp, err := sseClient.Get(srv.URL + "/api/health")
		if err != nil || healthResp.StatusCode != http.StatusOK {
			t.Fatalf("server unhealthy after parallel workflow + SSE churn: err=%v resp=%+v", err, healthResp)
		}
		_ = healthResp.Body.Close()
	})
}

func TestHTTPBridgeConcurrentThemeAndLocaleOrdering(t *testing.T) {
	home := t.TempDir()
	t.Setenv("ROUTEHELM_HOME", home)
	paths, err := config.ResolveHomePathsAt(home)
	if err != nil {
		t.Fatalf("ResolveHomePathsAt: %v", err)
	}
	deps, err := NewDeps(paths)
	if err != nil {
		t.Fatalf("NewDeps: %v", err)
	}
	defer deps.Close()

	srv, tok := newTestBridgeServer(t, deps, nil)

	sseCtx, sseCancel := context.WithCancel(context.Background())
	defer sseCancel()
	sseReq, err := http.NewRequestWithContext(sseCtx, http.MethodGet, srv.URL+"/api/events", nil)
	if err != nil {
		t.Fatalf("NewRequest SSE: %v", err)
	}
	sseReq.Header.Set("Authorization", "Bearer "+tok)
	sseResp, err := http.DefaultClient.Do(sseReq)
	if err != nil {
		t.Fatalf("GET /api/events: %v", err)
	}
	defer sseResp.Body.Close()

	type sseFrame struct {
		id    uint64
		event string
		data  string
	}
	sseCh := make(chan sseFrame, 128)
	sseDone := make(chan struct{})
	go func() {
		defer close(sseDone)
		scanner := bufio.NewScanner(sseResp.Body)
		var curID uint64
		var curEv, curData string
		for scanner.Scan() {
			line := scanner.Text()
			if line == "" {
				if curEv != "" {
					sseCh <- sseFrame{id: curID, event: curEv, data: curData}
				}
				curID = 0
				curEv = ""
				curData = ""
				continue
			}
			if strings.HasPrefix(line, "id: ") {
				curID, _ = strconv.ParseUint(strings.TrimPrefix(line, "id: "), 10, 64)
			} else if strings.HasPrefix(line, "event: ") {
				curEv = strings.TrimPrefix(line, "event: ")
			} else if strings.HasPrefix(line, "data: ") {
				curData = strings.TrimPrefix(line, "data: ")
			}
		}
	}()

	// Wait for ready frame
	select {
	case f := <-sseCh:
		if f.event != "ready" {
			t.Fatalf("expected ready SSE event first, got %+v", f)
		}
	case <-time.After(2 * time.Second):
		t.Fatalf("timed out waiting for SSE ready frame")
	}

	var wg sync.WaitGroup
	errCh := make(chan error, 64)
	revCh := make(chan uint64, 64)

	wg.Add(1)
	go func() {
		defer wg.Done()
		for i := 0; i < 8; i++ {
			resp, rerr := doAuthPost(http.DefaultClient, srv.URL, "/api/rpc/ShellService.ToggleThemeMode", []byte(`{}`))
			if rerr != nil {
				errCh <- rerr
				return
			}
			rev, _ := strconv.ParseUint(resp.Header.Get("X-RouteHelm-Settings-Rev"), 10, 64)
			_ = resp.Body.Close()
			if resp.StatusCode != http.StatusOK || rev == 0 {
				errCh <- fmt.Errorf("ToggleThemeMode status=%d rev=%d", resp.StatusCode, rev)
				return
			}
			revCh <- rev
		}
	}()

	wg.Add(1)
	go func() {
		defer wg.Done()
		for i := 0; i < 8; i++ {
			loc := "en-US"
			if i%2 == 1 {
				loc = "zh-CN"
			}
			b, _ := json.Marshal(map[string]string{"locale": loc})
			resp, rerr := doAuthPost(http.DefaultClient, srv.URL, "/api/rpc/I18nService.SetUILocale", b)
			if rerr != nil {
				errCh <- rerr
				return
			}
			rev, _ := strconv.ParseUint(resp.Header.Get("X-RouteHelm-Settings-Rev"), 10, 64)
			_ = resp.Body.Close()
			if resp.StatusCode != http.StatusOK || rev == 0 {
				errCh <- fmt.Errorf("SetUILocale status=%d rev=%d", resp.StatusCode, rev)
				return
			}
			revCh <- rev
		}
	}()

	wg.Wait()
	close(errCh)
	close(revCh)
	for e := range errCh {
		t.Fatalf("concurrent RPC error: %v", e)
	}
	seenRevs := make(map[uint64]bool)
	for r := range revCh {
		if seenRevs[r] {
			t.Fatalf("duplicate X-RouteHelm-Settings-Rev %d", r)
		}
		seenRevs[r] = true
	}

	// Drain SSE frames briefly and confirm strictly monotonic settings:updated IDs
	time.Sleep(100 * time.Millisecond)
	sseCancel()
	<-sseDone

	var lastSSEID uint64
	settingsEvents := 0
	for len(sseCh) > 0 {
		f := <-sseCh
		if f.event == "settings:updated" {
			settingsEvents++
			if f.id == 0 || f.id <= lastSSEID {
				t.Fatalf("SSE settings:updated ID not strictly monotonic: got %d after %d", f.id, lastSSEID)
			}
			lastSSEID = f.id
		}
	}
	if settingsEvents == 0 {
		t.Fatalf("expected at least one SSE settings:updated frame")
	}
}

func TestHTTPBridgeSSHResizeAndDropErrors(t *testing.T) {
	home := t.TempDir()
	t.Setenv("ROUTEHELM_HOME", home)
	paths, err := config.ResolveHomePathsAt(home)
	if err != nil {
		t.Fatalf("ResolveHomePathsAt: %v", err)
	}
	deps, err := NewDeps(paths)
	if err != nil {
		t.Fatalf("NewDeps: %v", err)
	}
	defer deps.Close()

	sshSrv, err := sshserver.NewServer(t.TempDir())
	if err != nil {
		t.Fatalf("sshserver.NewServer: %v", err)
	}
	defer sshSrv.Close()

	ctx := context.Background()
	pwMeta, err := deps.Vault.Store(ctx, vault.ScopeSSH, "JP PW", vault.KindSSHPassword, vault.SecretPayload{
		Secret:   sshserver.DefaultTestPassword,
		Username: "root",
	})
	if err != nil {
		t.Fatalf("Vault.Store: %v", err)
	}
	_ = deps.Store.UpsertHost(ctx, store.HostRecord{
		ID:       "jp-tokyo-01",
		Name:     "JP-Tokyo-01",
		Host:     "127.0.0.1",
		Port:     sshSrv.Port("jp-tokyo-01"),
		Username: "root",
		CredRef:  pwMeta.Ref,
	})

	srv, tok := newTestBridgeServer(t, deps, nil)

	// 1. Unknown sessionId -> 404 (not 500)
	_ = callRPC(t, srv.URL, "SSHService.ResizePTY", map[string]any{
		"sessionId": "pty_nonexistent",
		"cols":      80,
		"rows":      24,
	}, http.StatusNotFound)

	// 2. Non-positive dimensions -> 400 (not 500)
	_ = callRPC(t, srv.URL, "SSHService.ResizePTY", map[string]any{
		"sessionId": "pty_nonexistent",
		"cols":      0,
		"rows":      0,
	}, http.StatusBadRequest)

	// 3. Open live PTY + WS subscriber, fire concurrent ResizePTY & SendInput with ZERO pre-request sleep across 5 DropActiveConnections rounds -> strictly 200 or 404 (< 500)
	for round := 0; round < 5; round++ {
		openRes := callRPC(t, srv.URL, "SSHService.OpenOrAttachPTY", map[string]any{
			"hostId": "jp-tokyo-01",
			"cols":   100,
			"rows":   30,
		}, http.StatusOK)
		snap := openRes["result"].(map[string]any)
		sessionID := snap["sessionId"].(string)

		wsURL := "ws" + strings.TrimPrefix(srv.URL, "http") + "/api/ws/ssh/" + sessionID + "?scrollback=1&token=" + tok
		wsCtx, wsCancel := context.WithTimeout(ctx, 5*time.Second)
		wsConn, _, werr := websocket.Dial(wsCtx, wsURL, nil)
		if werr != nil {
			wsCancel()
			t.Fatalf("round %d websocket.Dial: %v", round, werr)
		}
		wsDone := make(chan struct{})
		go func() {
			defer close(wsDone)
			for {
				if _, _, rerr := wsConn.Read(wsCtx); rerr != nil {
					return
				}
			}
		}()

		var wg sync.WaitGroup
		type statusFailure struct {
			method string
			status int
			body   string
		}
		failCh := make(chan statusFailure, 256)

		for g := 0; g < 10; g++ {
			wg.Add(1)
			go func(gid int) {
				defer wg.Done()
				method := "SSHService.ResizePTY"
				if gid%2 == 1 {
					method = "SSHService.SendInput"
				}
				for i := 0; i < 20; i++ {
					var payload any = map[string]any{"sessionId": sessionID, "cols": 80 + i, "rows": 24 + gid}
					if method == "SSHService.SendInput" {
						payload = map[string]any{"sessionId": sessionID, "data": "echo hi\n"}
					}
					b, _ := json.Marshal(payload)
					resp, perr := doAuthPost(http.DefaultClient, srv.URL, "/api/rpc/"+method, b)
					if perr != nil {
						continue
					}
					rawBody, _ := io.ReadAll(resp.Body)
					_ = resp.Body.Close()
					if resp.StatusCode >= 500 || (resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusNotFound) {
						failCh <- statusFailure{method: method, status: resp.StatusCode, body: string(rawBody)}
					}
				}
			}(g)
		}

		time.Sleep(15 * time.Millisecond)
		sshSrv.DropActiveConnections("jp-tokyo-01")
		wg.Wait()
		close(failCh)

		_ = wsConn.CloseNow()
		wsCancel()
		<-wsDone

		for f := range failCh {
			t.Fatalf("round %d: POST %s returned unexpected HTTP %d body=%s", round, f.method, f.status, f.body)
		}
	}

	// Clean recovery after repeated drops
	_ = callRPC(t, srv.URL, "SSHService.OpenOrAttachPTY", map[string]any{
		"hostId": "jp-tokyo-01",
		"cols":   100,
		"rows":   30,
	}, http.StatusOK)
}

func TestHTTPBridgeSFTPDropActiveConnectionsNo500AndRecovers(t *testing.T) {
	home := t.TempDir()
	t.Setenv("ROUTEHELM_HOME", home)
	paths, err := config.ResolveHomePathsAt(home)
	if err != nil {
		t.Fatalf("ResolveHomePathsAt: %v", err)
	}
	deps, err := NewDeps(paths)
	if err != nil {
		t.Fatalf("NewDeps: %v", err)
	}
	defer deps.Close()

	sshSrv, err := sshserver.NewServer(t.TempDir())
	if err != nil {
		t.Fatalf("sshserver.NewServer: %v", err)
	}
	defer sshSrv.Close()

	ctx := context.Background()
	pwMeta, err := deps.Vault.Store(ctx, vault.ScopeSSH, "JP PW", vault.KindSSHPassword, vault.SecretPayload{
		Secret:   sshserver.DefaultTestPassword,
		Username: "root",
	})
	if err != nil {
		t.Fatalf("Vault.Store: %v", err)
	}
	_ = deps.Store.UpsertHost(ctx, store.HostRecord{
		ID:       "jp-tokyo-01",
		Name:     "JP-Tokyo-01",
		Host:     "127.0.0.1",
		Port:     sshSrv.Port("jp-tokyo-01"),
		Username: "root",
		CredRef:  pwMeta.Ref,
	})

	// Seed a 1MB read-only file for concurrent downloads
	seedBytes := bytes.Repeat([]byte("R"), 1024*1024)
	if err := deps.SSH.UploadBytes(ctx, "jp-tokyo-01", "/tmp/drop-seed-ro.bin", seedBytes); err != nil {
		t.Fatalf("seed UploadBytes: %v", err)
	}

	srv, tok := newTestBridgeServer(t, deps, nil)

	client := &http.Client{Timeout: 10 * time.Second}
	uploadPayload := bytes.Repeat([]byte("U"), 1024*1024)
	b64Payload := base64.StdEncoding.EncodeToString([]byte("small-base64-payload"))

	for round := 0; round < 3; round++ {
		var wg sync.WaitGroup
		type sftpFail struct {
			op     string
			status int
			body   string
		}
		failCh := make(chan sftpFail, 128)

		for g := 0; g < 6; g++ {
			wg.Add(1)
			go func(gid int) {
				defer wg.Done()
				switch gid {
				case 0:
					req, _ := http.NewRequest(http.MethodPost, srv.URL+"/api/sftp/upload?hostId=jp-tokyo-01&path=/tmp/drop-http-up-0.bin", bytes.NewReader(uploadPayload))
					req.Header.Set("Authorization", "Bearer "+tok)
					resp, perr := client.Do(req)
					if perr == nil {
						body, _ := io.ReadAll(resp.Body)
						_ = resp.Body.Close()
						if resp.StatusCode >= 500 {
							failCh <- sftpFail{"/api/sftp/upload", resp.StatusCode, string(body)}
						}
					}
				case 1:
					resp, gerr := client.Get(srv.URL + "/api/sftp/download?hostId=jp-tokyo-01&path=/tmp/drop-seed-ro.bin&token=" + tok)
					if gerr == nil {
						body, _ := io.ReadAll(resp.Body)
						_ = resp.Body.Close()
						if resp.StatusCode >= 500 {
							failCh <- sftpFail{"/api/sftp/download", resp.StatusCode, string(body)}
						}
					}
				case 2:
					b, _ := json.Marshal(map[string]any{"hostId": "jp-tokyo-01", "remoteDir": "/tmp"})
					resp, perr := doAuthPost(client, srv.URL, "/api/rpc/SFTPService.ListDir", b)
					if perr == nil {
						body, _ := io.ReadAll(resp.Body)
						_ = resp.Body.Close()
						if resp.StatusCode >= 500 {
							failCh <- sftpFail{"SFTPService.ListDir", resp.StatusCode, string(body)}
						}
					}
				case 3:
					b, _ := json.Marshal(map[string]any{"hostId": "jp-tokyo-01", "remotePath": fmt.Sprintf("/tmp/drop-save-%d.txt", round), "content": "hello", "createBackup": false})
					resp, perr := doAuthPost(client, srv.URL, "/api/rpc/SFTPService.SaveTextFile", b)
					if perr == nil {
						body, _ := io.ReadAll(resp.Body)
						_ = resp.Body.Close()
						if resp.StatusCode >= 500 {
							failCh <- sftpFail{"SFTPService.SaveTextFile", resp.StatusCode, string(body)}
						}
					}
				case 4:
					b, _ := json.Marshal(map[string]any{"hostId": "jp-tokyo-01", "remotePath": fmt.Sprintf("/tmp/drop-b64-%d.bin", round), "base64Data": b64Payload})
					resp, perr := doAuthPost(client, srv.URL, "/api/rpc/SFTPService.UploadBase64", b)
					if perr == nil {
						body, _ := io.ReadAll(resp.Body)
						_ = resp.Body.Close()
						if resp.StatusCode >= 500 {
							failCh <- sftpFail{"SFTPService.UploadBase64", resp.StatusCode, string(body)}
						}
					}
				case 5:
					b, _ := json.Marshal(map[string]any{"hostId": "jp-tokyo-01", "remotePath": "/tmp/drop-seed-ro.bin"})
					resp, perr := doAuthPost(client, srv.URL, "/api/rpc/SFTPService.DownloadBase64", b)
					if perr == nil {
						body, _ := io.ReadAll(resp.Body)
						_ = resp.Body.Close()
						if resp.StatusCode >= 500 {
							failCh <- sftpFail{"SFTPService.DownloadBase64", resp.StatusCode, string(body)}
						}
					}
				}
			}(g)
		}

		time.Sleep(10 * time.Millisecond)
		sshSrv.DropActiveConnections("jp-tokyo-01")
		wg.Wait()
		close(failCh)

		for f := range failCh {
			t.Fatalf("round %d: %s returned HTTP %d (>= 500) body=%s", round, f.op, f.status, f.body)
		}
	}

	if active := deps.SSH.ActiveSFTPTransfers(); active != 0 {
		t.Fatalf("expected ActiveSFTPTransfers() == 0, got %d", active)
	}

	// Verify immediate clean recovery (200 OK)
	_ = callRPC(t, srv.URL, "SFTPService.ListDir", map[string]any{"hostId": "jp-tokyo-01", "remoteDir": "/tmp"}, http.StatusOK)
	dlResp, err := client.Get(srv.URL + "/api/sftp/download?hostId=jp-tokyo-01&path=/tmp/drop-seed-ro.bin&token=" + tok)
	if err != nil {
		t.Fatalf("recovery /api/sftp/download: %v", err)
	}
	gotDL, _ := io.ReadAll(dlResp.Body)
	_ = dlResp.Body.Close()
	if dlResp.StatusCode != http.StatusOK || !bytes.Equal(gotDL, seedBytes) {
		t.Fatalf("recovery download failed: status=%d len=%d", dlResp.StatusCode, len(gotDL))
	}
}

func TestHTTPBridge_DomainErrorsMapTo4xx(t *testing.T) {
	paths, err := config.ResolveHomePathsAt(t.TempDir())
	if err != nil {
		t.Fatalf("ResolveHomePathsAt: %v", err)
	}
	deps, err := NewDeps(paths)
	if err != nil {
		t.Fatalf("NewDeps: %v", err)
	}
	defer deps.Close()

	// Minimal SSH server that drops TCP immediately on pty-req
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("GenerateKey: %v", err)
	}
	signer, _ := gossh.NewSignerFromKey(priv)
	srvCfg := &gossh.ServerConfig{
		PasswordCallback: func(_ gossh.ConnMetadata, pass []byte) (*gossh.Permissions, error) {
			return nil, nil
		},
	}
	srvCfg.AddHostKey(signer)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("Listen: %v", err)
	}
	defer ln.Close()
	go func() {
		for {
			nc, aerr := ln.Accept()
			if aerr != nil {
				return
			}
			go func(conn net.Conn) {
				defer conn.Close()
				sc, chans, reqs, serr := gossh.NewServerConn(conn, srvCfg)
				if serr != nil {
					return
				}
				defer sc.Close()
				go gossh.DiscardRequests(reqs)
				for newCh := range chans {
					ch, chReqs, _ := newCh.Accept()
					go func() {
						defer ch.Close()
						for req := range chReqs {
							if req.Type == "pty-req" {
								if tc, ok := conn.(*net.TCPConn); ok {
									_ = tc.SetLinger(0)
								}
								_ = conn.Close()
								return
							}
							if req.WantReply {
								_ = req.Reply(true, nil)
							}
						}
					}()
				}
			}(nc)
		}
	}()
	_, portStr, _ := net.SplitHostPort(ln.Addr().String())
	dropPort, _ := strconv.Atoi(portStr)

	srv, _ := newTestBridgeServer(t, deps, nil)

	_ = callRPC(t, srv.URL, "HostService.AddHost", AddHostInput{
		ID:        "h-dup-1",
		Name:      "HostOne",
		Host:      "127.0.0.1",
		Port:      dropPort,
		Username:  "root",
		Secret:    "pass-1234",
		SkipProbe: true,
	}, http.StatusOK)

	// 1. AddHost duplicate ID -> 409
	_ = callRPC(t, srv.URL, "HostService.AddHost", AddHostInput{
		ID:        "h-dup-1",
		Name:      "HostTwo",
		Host:      "127.0.0.1",
		Port:      dropPort + 1,
		Username:  "root",
		Secret:    "pass-1234",
		SkipProbe: true,
	}, http.StatusConflict)

	// 2. UploadBase64 invalid base64 -> 400
	_ = callRPC(t, srv.URL, "SFTPService.UploadBase64", map[string]string{
		"hostId":     "h-dup-1",
		"remotePath": "/tmp/x.txt",
		"base64Data": "!not-base64!",
	}, http.StatusBadRequest)

	// 3. UpdateHost bad credRef -> 400
	_ = callRPC(t, srv.URL, "HostService.UpdateHost", UpdateHostInput{
		ID:      "h-dup-1",
		Name:    "HostOne",
		Host:    "127.0.0.1",
		Port:    dropPort,
		CredRef: "vault://ssh/../evil",
	}, http.StatusBadRequest)

	// 4. StoreCredential empty secret -> 400
	_ = callRPC(t, srv.URL, "VaultService.StoreCredential", StoreCredentialInput{
		Scope:  vault.ScopeGeneric,
		Label:  "Empty",
		Kind:   vault.KindGenericSecret,
		Secret: "",
	}, http.StatusBadRequest)

	// 5. ImportEncryptedBackup bad base64 -> 400
	_ = callRPC(t, srv.URL, "VaultService.ImportEncryptedBackup", map[string]string{
		"base64Blob": "!bad-base64!",
		"passphrase": "pass",
	}, http.StatusBadRequest)

	// 6. ForkSession / CompactSession missing session -> 404
	_ = callRPC(t, srv.URL, "AgentService.ForkSession", map[string]string{
		"sessionId": "nonexistent-sess",
	}, http.StatusNotFound)
	_ = callRPC(t, srv.URL, "AgentService.CompactSession", map[string]string{
		"sessionId": "nonexistent-sess",
	}, http.StatusNotFound)

	// 7. OpenOrAttachPTY mid-handshake pty-req drop -> 409
	_ = callRPC(t, srv.URL, "SSHService.OpenOrAttachPTY", map[string]any{
		"hostId": "h-dup-1",
		"cols":   80,
		"rows":   24,
	}, http.StatusConflict)

	// 8. ExportEncryptedBackup empty passphrase -> 400
	_ = callRPC(t, srv.URL, "VaultService.ExportEncryptedBackup", map[string]string{
		"passphrase": "",
	}, http.StatusBadRequest)

	// 9. ImportLegacyFromDataDir empty dataDir -> 400
	t.Setenv("ROUTEHELM_LEGACY_DATA_DIR", "")
	_ = callRPC(t, srv.URL, "VaultService.ImportLegacyFromDataDir", map[string]string{
		"dataDir": "",
	}, http.StatusBadRequest)
}

func TestHTTPBridgeAgentRewindEndpoint(t *testing.T) {
	ctx := context.Background()
	paths, err := config.ResolveHomePathsAt(t.TempDir())
	if err != nil {
		t.Fatalf("ResolveHomePathsAt: %v", err)
	}
	deps, err := NewDeps(paths)
	if err != nil {
		t.Fatalf("NewDeps: %v", err)
	}
	defer deps.Close()

	srv, _ := newTestBridgeServer(t, deps, nil)

	sess, err := deps.AgentSvc.CreateSession(agent.CreateSessionInput{Title: "Bridge Rewind Test"})
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}
	u1, err := deps.Store.AppendChatMessage(ctx, deps.Vault, store.ChatMessageRecord{
		SessionID: sess.ID, Role: "user", PlainText: "Turn 1", PartsJSON: `[{"type":"text","text":"Turn 1"}]`,
	})
	if err != nil {
		t.Fatalf("AppendChatMessage u1: %v", err)
	}
	_, err = deps.Store.AppendChatMessage(ctx, deps.Vault, store.ChatMessageRecord{
		SessionID: sess.ID, Role: "assistant", PlainText: "Reply 1", PartsJSON: `[{"type":"text","text":"Reply 1"}]`,
	})
	if err != nil {
		t.Fatalf("AppendChatMessage a1: %v", err)
	}
	u2, err := deps.Store.AppendChatMessage(ctx, deps.Vault, store.ChatMessageRecord{
		SessionID: sess.ID, Role: "user", PlainText: "Turn 2", PartsJSON: `[{"type":"text","text":"Turn 2"}]`,
	})
	if err != nil {
		t.Fatalf("AppendChatMessage u2: %v", err)
	}
	_, err = deps.Store.AppendChatMessage(ctx, deps.Vault, store.ChatMessageRecord{
		SessionID: sess.ID, Role: "assistant", PlainText: "Reply 2", PartsJSON: `[{"type":"text","text":"Reply 2"}]`,
	})
	if err != nil {
		t.Fatalf("AppendChatMessage a2: %v", err)
	}

	unauthResp, err := http.Post(srv.URL+"/api/rpc/AgentService.RewindSession", "application/json", strings.NewReader(`{"sessionId":"`+sess.ID+`","fromMessageId":"`+u2.ID+`"}`))
	if err != nil {
		t.Fatalf("unauth POST rewind: %v", err)
	}
	_ = unauthResp.Body.Close()
	if unauthResp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 for unauthenticated rewind, got %d", unauthResp.StatusCode)
	}

	firstRPCRes := callRPC(t, srv.URL, "AgentService.RewindSession", map[string]string{
		"sessionId":     sess.ID,
		"fromMessageId": u2.ID,
	}, http.StatusOK)
	msgsList := firstRPCRes["result"].(map[string]any)["messages"].([]any)
	if len(msgsList) != 2 {
		t.Fatalf("expected 2 messages remaining after RPC rewind to U2, got %d (%+v)", len(msgsList), msgsList)
	}

	_ = callRPC(t, srv.URL, "AgentService.RewindSession", map[string]string{
		"sessionId":     sess.ID,
		"fromMessageId": "msg_missing_404",
	}, http.StatusNotFound)

	rpcRes := callRPC(t, srv.URL, "AgentService.RewindSession", map[string]string{
		"sessionId":     sess.ID,
		"fromMessageId": u1.ID,
	}, http.StatusOK)
	rpcMsgs := rpcRes["result"].(map[string]any)["messages"].([]any)
	if len(rpcMsgs) != 0 {
		t.Fatalf("expected 0 messages remaining after rewinding to U1, got %d", len(rpcMsgs))
	}

	badRouteResp, err := doAuthPost(http.DefaultClient, srv.URL, "/api/agent/sessions/"+sess.ID+"/unknown", []byte(`{}`))
	if err != nil {
		t.Fatalf("POST unknown route: %v", err)
	}
	_ = badRouteResp.Body.Close()
	if badRouteResp.StatusCode != http.StatusNotFound {
		t.Fatalf("expected 404 for unknown session subpath, got %d", badRouteResp.StatusCode)
	}
}

func TestHTTPBridgeSubscriptionV4AndAgentIntegration(t *testing.T) {
	ctx := context.Background()
	paths, err := config.ResolveHomePathsAt(t.TempDir())
	if err != nil {
		t.Fatalf("ResolveHomePathsAt: %v", err)
	}
	deps, err := NewDeps(paths)
	if err != nil {
		t.Fatalf("NewDeps: %v", err)
	}
	defer deps.Close()

	srv, _ := newTestBridgeServer(t, deps, nil)

	// 1. Import encrypted transit node + Webshare HTTP residential node via RPC
	wsSecret := "ws_bridge_secret_778899"
	impRes := callRPC(t, srv.URL, "SubscriptionService.ImportNodesFromText", map[string]any{
		"rawText": strings.Join([]string{
			"trojan://transit_relay_pw_123@203.0.113.10:443?sni=sub.example.com#JP-Transit-01",
			"http://ws_bridge_u88:" + wsSecret + "@198.51.100.88:8080#US-Static-88",
		}, "\n"),
		"defaultTier": "proxy",
	}, http.StatusOK)
	impBytes, _ := json.Marshal(impRes)
	if strings.Contains(string(impBytes), wsSecret) {
		t.Fatalf("ImportNodesFromText RPC leaked residential password: %s", string(impBytes))
	}
	impObj := impRes["result"].(map[string]any)
	nodesList := impObj["nodes"].([]any)
	if len(nodesList) != 2 {
		t.Fatalf("expected 2 imported nodes, got %+v", nodesList)
	}
	var httpNode map[string]any
	for _, rawN := range nodesList {
		nm := rawN.(map[string]any)
		if nm["protocol"] == "http" {
			httpNode = nm
		}
	}
	if httpNode == nil || httpNode["detourNodeId"] != "__relay_group__" {
		t.Fatalf("expected imported HTTP residential node auto-defaulted to __relay_group__, got %+v", httpNode)
	}

	// 2. Attempting SaveNode with empty detourNodeId on active HTTP residential node -> 400 invalid_request (ErrExitRelayGuard)
	badNode := make(map[string]any, len(httpNode))
	for k, v := range httpNode {
		badNode[k] = v
	}
	badNode["detourNodeId"] = ""
	_ = callRPC(t, srv.URL, "SubscriptionService.SaveNode", badNode, http.StatusBadRequest)

	// 3. Create a subscription profile first, then test connectivity over RPC, REST, and Agent adapter!
	savedProfRPC := callRPC(t, srv.URL, "SubscriptionService.SaveSubscriptionProfile", map[string]any{
		"name":             "Mobile Main",
		"targetFormat":     "singbox_mobile",
		"routingProfileId": "rp_official_tiered",
		"publishMode":      "local_export",
		"fileSlug":         "mobile",
	}, http.StatusOK)
	savedProf := savedProfRPC["result"].(map[string]any)
	profID := savedProf["id"].(string)

	unauthResp, err := http.Post(srv.URL+"/api/rpc/SubscriptionService.TestProfileConnectivity", "application/json", strings.NewReader(`{"profileId":"`+profID+`"}`))
	if err != nil {
		t.Fatalf("unauth POST SubscriptionService.TestProfileConnectivity: %v", err)
	}
	_ = unauthResp.Body.Close()
	if unauthResp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 on unauthenticated SubscriptionService.TestProfileConnectivity, got %d", unauthResp.StatusCode)
	}

	_ = callRPC(t, srv.URL, "SubscriptionService.TestProfileConnectivity", map[string]any{
		"profileId": "sp_nonexistent_404",
	}, http.StatusNotFound)

	connRPC := callRPC(t, srv.URL, "SubscriptionService.TestProfileConnectivity", map[string]any{
		"profileId": profID,
	}, http.StatusOK)
	connRes := connRPC["result"].(map[string]any)
	if connRes["compileOk"] != true {
		t.Fatalf("expected compileOk=true from SubscriptionService.TestProfileConnectivity, got %+v", connRes)
	}

	simPayload := callRPC(t, srv.URL, "SubscriptionService.SimulateRoute", map[string]any{
		"routingProfileId": "rp_official_tiered",
		"target":           "ToDesk.exe",
		"queryType":        "A",
	}, http.StatusOK)
	simResult := simPayload["result"].(map[string]any)
	if simResult["targetSlot"] != "direct" {
		t.Fatalf("expected ToDesk.exe to hit direct slot, got %+v", simResult)
	}

	// 5. Verify agentSubscriptionPortBridge.TestProfileConnectivity adapter
	adapterOut, err := (agentSubscriptionPortBridge{deps: deps}).TestProfileConnectivity(ctx, profID)
	if err != nil || adapterOut["compileOk"] != true {
		t.Fatalf("agentSubscriptionPortBridge.TestProfileConnectivity failed: err=%v out=%+v", err, adapterOut)
	}
}

func TestShellServiceGetBootstrapStateLeanAndComplete(t *testing.T) {
	home := t.TempDir()
	t.Setenv("ROUTEHELM_HOME", home)
	paths, err := config.ResolveHomePathsAt(home)
	if err != nil {
		t.Fatalf("ResolveHomePathsAt: %v", err)
	}
	deps, err := NewDeps(paths)
	if err != nil {
		t.Fatalf("NewDeps: %v", err)
	}
	defer deps.Close()

	ctx := context.Background()
	if _, err := deps.Vault.Store(ctx, "connector", "CF Token", "api_key", vault.SecretPayload{Secret: "cf-tok-secret"}); err != nil {
		t.Fatalf("Vault.Store: %v", err)
	}
	if _, err := deps.Store.UpsertFlowSchedule(ctx, store.FlowScheduleRecord{
		ID:       "sch-boot-1",
		Slug:     "nightly-check",
		Name:     "Nightly Health Check",
		CronExpr: "0 3 * * *",
		Enabled:  true,
	}); err != nil {
		t.Fatalf("UpsertFlowSchedule enabled: %v", err)
	}
	if _, err := deps.Store.UpsertFlowSchedule(ctx, store.FlowScheduleRecord{
		ID:       "sch-boot-2",
		Slug:     "disabled-check",
		Name:     "Disabled Check",
		CronExpr: "0 4 * * *",
		Enabled:  false,
	}); err != nil {
		t.Fatalf("UpsertFlowSchedule disabled: %v", err)
	}

	lean := deps.Shell.GetBootstrapState()
	if len(lean.Catalog) != 0 {
		t.Fatalf("expected default GetBootstrapState to omit unused Catalog, got %d keys", len(lean.Catalog))
	}
	if len(lean.Locales) < 2 {
		t.Fatalf("expected built-in locales in GetBootstrapState, got %d", len(lean.Locales))
	}
	if len(lean.Credentials) != 1 {
		t.Fatalf("expected 1 credential meta in GetBootstrapState, got %d", len(lean.Credentials))
	}
	if len(lean.CronSessions) != 1 || lean.CronSessions[0].ScheduleID != "sch-boot-1" || lean.CronSessions[0].Name != "Nightly Health Check" {
		t.Fatalf("expected 1 enabled SQLite cron session without YAML scan, got %+v", lean.CronSessions)
	}
	if lean.UpdaterStatus == nil || lean.SetupInbox == nil || lean.ProxyStatus == nil || lean.MonitorSnapshot == nil {
		t.Fatalf("expected updater/setupInbox/proxyStatus/monitorSnapshot in GetBootstrapState, got updater=%v setupInbox=%v proxy=%v monitor=%v",
			lean.UpdaterStatus != nil, lean.SetupInbox != nil, lean.ProxyStatus != nil, lean.MonitorSnapshot != nil)
	}

	leanBytes, err := json.Marshal(lean)
	if err != nil {
		t.Fatalf("marshal lean BootstrapState: %v", err)
	}
	withCat := deps.Shell.getBootstrapState(true)
	if len(withCat.Catalog) < 500 {
		t.Fatalf("expected includeCatalog=true to populate full catalog, got %d keys", len(withCat.Catalog))
	}
	fullBytes, err := json.Marshal(withCat)
	if err != nil {
		t.Fatalf("marshal full BootstrapState: %v", err)
	}
	t.Logf("BootstrapState JSON bytes: lean=%d B, withCatalog=%d B (saved=%d B)", len(leanBytes), len(fullBytes), len(fullBytes)-len(leanBytes))
	if len(fullBytes)-len(leanBytes) < 100_000 {
		t.Fatalf("expected omitting Catalog to save >100 KB, saved only %d B", len(fullBytes)-len(leanBytes))
	}

	// Verify HTTP bridge default omits catalog and includeCatalog=true restores it.
	srv, _ := newTestBridgeServer(t, deps, nil)
	defaultRPC := callRPC(t, srv.URL, "ShellService.GetBootstrapState", map[string]any{}, http.StatusOK)
	defaultRes := defaultRPC["result"].(map[string]any)
	if _, hasCat := defaultRes["catalog"]; hasCat {
		t.Fatalf("expected HTTP default GetBootstrapState to omit catalog key")
	}
	optInRPC := callRPC(t, srv.URL, "ShellService.GetBootstrapState", map[string]any{"includeCatalog": true}, http.StatusOK)
	optInRes := optInRPC["result"].(map[string]any)
	catMap, ok := optInRes["catalog"].(map[string]any)
	if !ok || len(catMap) < 500 {
		t.Fatalf("expected HTTP includeCatalog=true to return full catalog, got %T len=%d", optInRes["catalog"], len(catMap))
	}
}
