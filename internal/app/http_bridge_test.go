package app

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"testing/fstest"
	"time"

	"routehelm/internal/config"
	"routehelm/internal/store"
	"routehelm/internal/testfixtures/agenthttp"
	"routehelm/internal/testfixtures/sshserver"
	"routehelm/internal/vault"
	"routehelm/internal/workflow"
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

		srv := httptest.NewServer(NewHTTPHandler(deps, nil))
		defer srv.Close()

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
					resp, err := client.Post(srv.URL+"/api/rpc/LogService.PublishClientAudit", "application/json", bytes.NewReader(body))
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

		srv := httptest.NewServer(NewHTTPHandler(deps, nil))
		defer srv.Close()

		cloneRes := callRPC(t, srv.URL, "WorkflowService.CloneTemplate", map[string]any{
			"templateId":    "tpl-02-direct-proxy",
			"customName":    "SSE Churn Parallel Flow",
			"targetHostIds": []string{"jp-tokyo-01", "sg-bgp-02"},
		}, http.StatusOK)
		clonedMap, _ := cloneRes["result"].(map[string]any)
		clonedBytes, err := json.Marshal(clonedMap)
		if err != nil {
			t.Fatalf("marshal cloned workflow: %v", err)
		}
		var clonedDef workflow.Definition
		if err := json.Unmarshal(clonedBytes, &clonedDef); err != nil {
			t.Fatalf("unmarshal cloned workflow: %v", err)
		}
		if clonedDef.ID == "" {
			t.Fatalf("expected cloned workflow ID, got %+v", clonedMap)
		}
		updatedGate := false
		for i := range clonedDef.Nodes {
			if clonedDef.Nodes[i].ID == "gate_risk_04" {
				if clonedDef.Nodes[i].Params == nil {
					clonedDef.Nodes[i].Params = map[string]any{}
				}
				clonedDef.Nodes[i].Params["maxRttMs"] = 1500
				updatedGate = true
				break
			}
		}
		if !updatedGate {
			t.Fatalf("expected gate_risk_04 node in cloned tpl-02-direct-proxy")
		}
		_ = callRPC(t, srv.URL, "WorkflowService.SaveWorkflow", clonedDef, http.StatusOK)
		clonedID := clonedDef.ID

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
			runRes := callRPC(t, srv.URL, "WorkflowService.RunWorkflow", map[string]any{
				"workflowId": clonedID,
				"hostIds":    []string{"jp-tokyo-01", "sg-bgp-02"},
				"mode":       "parallel",
				"failPolicy": "continue_on_error",
			}, http.StatusOK)
			runMap, _ := runRes["result"].(map[string]any)
			if runMap["status"] != "passed" {
				churnCancel()
				sseWG.Wait()
				t.Fatalf("round %d expected passed workflow run, got %+v", round, runMap)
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
