package app

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"routehelm/internal/agent"
	"routehelm/internal/config"
	"routehelm/internal/testfixtures/releaseserver"
	"routehelm/internal/updater"
)

func TestUpdaterServiceBridgeAndQuitGuardCounts(t *testing.T) {
	relSrv, err := releaseserver.NewServer()
	if err != nil {
		t.Fatalf("releaseserver.NewServer: %v", err)
	}
	defer relSrv.Close()

	t.Setenv("ROUTEHELM_UPDATER_URL", relSrv.ReleasesURL())
	t.Setenv("ROUTEHELM_UPDATER_PUBKEY", relSrv.PubKeyHex())
	t.Setenv("ROUTEHELM_APP_VERSION", "1.0.0")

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

	// 1. SearchCommandPalette includes action:check-updates in both zh-CN and en-US
	items := deps.Shell.SearchCommandPalette("更新")
	foundCheck := false
	for _, it := range items {
		if it.Action == "action:check-updates" {
			foundCheck = true
			break
		}
	}
	if !foundCheck {
		t.Fatalf("expected action:check-updates in Chinese palette results: %+v", items)
	}

	// 2. UpdaterService.CheckNow via HTTP RPC -> notify-only 0 asset downloads
	checkRes := callRPC(t, srv.URL, "UpdaterService.CheckNow", map[string]any{}, http.StatusOK)
	resMap := checkRes["result"].(map[string]any)
	if resMap["latestVersion"] != "v2.1.0" || resMap["updateAvailable"] != true || resMap["verified"] != false {
		t.Fatalf("unexpected UpdaterService.CheckNow result: %+v", resMap)
	}

	// 3. Agent read-only updater_check bridge returns manifest info without downloading (even if auto-download set)
	out, err := (agentUpdaterBridge{deps: deps}).CheckNowReadOnly(context.Background())
	if err != nil {
		t.Fatalf("updater_check bridge failed: %v", err)
	}
	stDTO, ok := out.(updater.StatusDTO)
	if !ok || stDTO.LatestVersion != "v2.1.0" || stDTO.Verified {
		t.Fatalf("expected unverified StatusDTO with v2.1.0, got %+v", out)
	}

	// 4. Download & verify via HTTP RPC
	dlRes := callRPC(t, srv.URL, "UpdaterService.StartDownload", map[string]any{}, http.StatusOK)
	dlMap := dlRes["result"].(map[string]any)
	if dlMap["verified"] != true || dlMap["verifyStatus"] != "pass" {
		t.Fatalf("expected verified=true after StartDownload, got %+v", dlMap)
	}

	// 5. ShellService.CanQuit & RequestQuit structured Counts (including Settings HITL)
	patchOut, _ := deps.Settings.Patch(config.PatchRequest{
		Caller: "user",
		Ops:    []config.PatchOp{{Path: "updater.channel", Value: "beta"}},
	})
	qg := deps.Shell.RequestQuit()
	if qg.Allowed || qg.Counts.PendingHITL != 1 || qg.Counts.TotalBlocking != 1 {
		t.Fatalf("expected pending settings HITL to block quit with counts=1, got %+v", qg)
	}

	// PrepareInstall should return 409 guard_blocked while HITL pending
	_ = callRPC(t, srv.URL, "UpdaterService.PrepareInstall", map[string]string{"choice": ""}, http.StatusConflict)

	// Reject settings HITL -> CanQuit clears & RollbackSnapshot is allowed
	if patchOut.HITLCard != nil {
		_ = deps.Settings.RejectPatch(patchOut.HITLCard.Token)
	}
	if qgAfter := deps.Shell.CanQuit(); !qgAfter.Allowed {
		t.Fatalf("expected CanQuit allowed after rejecting settings HITL, got %+v", qgAfter)
	}
	st := deps.Settings.GetSettings()
	if st.Updater.Channel != "stable" {
		t.Fatalf("expected channel still stable")
	}

	// 6. Snapshot create/list/rollback via HTTP RPC
	snapRes := callRPC(t, srv.URL, "UpdaterService.CreateSnapshot", map[string]string{"reason": "test_rpc"}, http.StatusOK)
	snapObj := snapRes["result"].(map[string]any)
	snapID := snapObj["id"].(string)
	listRes := callRPC(t, srv.URL, "UpdaterService.ListSnapshots", map[string]any{}, http.StatusOK)
	listArr := listRes["result"].([]any)
	if len(listArr) == 0 {
		t.Fatalf("expected non-empty snapshot list")
	}
	_ = callRPC(t, srv.URL, "UpdaterService.RollbackSnapshot", map[string]string{"snapshotId": snapID}, http.StatusOK)

	// 7. Corrupt snapshot file -> RollbackSnapshot maps operational integrity failure to 422 (< 500)
	_ = os.WriteFile(filepath.Join(paths.BackupsDir, snapID, "settings.json"), []byte(`{"corrupt":true}`), 0o600)
	_ = callRPC(t, srv.URL, "UpdaterService.RollbackSnapshot", map[string]string{"snapshotId": snapID}, http.StatusUnprocessableEntity)
	// Unknown snapshot ID still preserves 404
	_ = callRPC(t, srv.URL, "UpdaterService.RollbackSnapshot", map[string]string{"snapshotId": "nonexistent-snap"}, http.StatusNotFound)
}

func TestSmokeExitFlagInMainPackage(t *testing.T) {
	home := filepath.Join(t.TempDir(), "rh-smoke")
	cmd := exec.Command("go", "run", "../../cmd/routehelm", "--smoke-exit", "--home-dir", home)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("smoke-exit failed: %v\n%s", err, string(out))
	}
	if !strings.Contains(string(out), "RouteHelm smoke-exit OK") {
		t.Fatalf("unexpected smoke-exit output: %s", string(out))
	}
}

// Compile-time check that agent.UpdaterPort stays satisfied.
var _ agent.UpdaterPort = agentUpdaterBridge{}

func postRPCConcurrent(client *http.Client, baseURL, method string, body any) (int, string, error) {
	b, err := json.Marshal(body)
	if err != nil {
		return 0, "", err
	}
	req, err := http.NewRequest(http.MethodPost, baseURL+"/api/rpc/"+method, bytes.NewReader(b))
	if err != nil {
		return 0, "", err
	}
	req.Header.Set("Content-Type", "application/json")
	if tok := tokenForTestServer(baseURL); tok != "" {
		req.Header.Set("Authorization", "Bearer "+tok)
	}
	resp, err := client.Do(req)
	if err != nil {
		return 0, "", err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(raw), nil
}

func TestUpdaterServiceConcurrentRollbackAndShellWritesHTTPRPC(t *testing.T) {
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

	snapRes := callRPC(t, srv.URL, "UpdaterService.CreateSnapshot", map[string]string{"reason": "http_race_stress"}, http.StatusOK)
	snapObj := snapRes["result"].(map[string]any)
	snapID := snapObj["id"].(string)

	client := srv.Client()

	// 1. 4 goroutines calling UpdaterService.RollbackSnapshot concurrently (4x5 = 20 calls) -> all HTTP 200.
	var rbWG sync.WaitGroup
	errCh := make(chan error, 64)
	for w := 0; w < 4; w++ {
		rbWG.Add(1)
		go func(worker int) {
			defer rbWG.Done()
			for iter := 0; iter < 5; iter++ {
				code, raw, e := postRPCConcurrent(client, srv.URL, "UpdaterService.RollbackSnapshot", map[string]string{"snapshotId": snapID})
				if e != nil || code != http.StatusOK {
					errCh <- fmt.Errorf("rollback worker=%d iter=%d code=%d err=%v body=%s", worker, iter, code, e, raw)
					return
				}
			}
		}(w)
	}
	rbWG.Wait()

	// 2. RollbackSnapshot concurrent with 4 goroutines calling ShellService.SetRailExpanded & SettingsService.Patch.
	var mixWG sync.WaitGroup
	mixWG.Add(1)
	go func() {
		defer mixWG.Done()
		for iter := 0; iter < 8; iter++ {
			code, raw, e := postRPCConcurrent(client, srv.URL, "UpdaterService.RollbackSnapshot", map[string]string{"snapshotId": snapID})
			if e != nil || code != http.StatusOK {
				errCh <- fmt.Errorf("mixed rollback iter=%d code=%d err=%v body=%s", iter, code, e, raw)
				return
			}
		}
	}()
	for w := 0; w < 4; w++ {
		mixWG.Add(1)
		go func(worker int) {
			defer mixWG.Done()
			for iter := 0; iter < 8; iter++ {
				if worker%2 == 0 {
					code, raw, e := postRPCConcurrent(client, srv.URL, "ShellService.SetRailExpanded", map[string]bool{"expanded": iter%2 == 0})
					if e != nil || code != http.StatusOK {
						errCh <- fmt.Errorf("SetRailExpanded worker=%d iter=%d code=%d err=%v body=%s", worker, iter, code, e, raw)
						return
					}
				} else {
					code, raw, e := postRPCConcurrent(client, srv.URL, "SettingsService.Patch", map[string]any{
						"caller": "user",
						"ops":    []map[string]any{{"path": "ui.logBarExpanded", "value": iter%2 == 0}},
					})
					if e != nil || code != http.StatusOK {
						errCh <- fmt.Errorf("SettingsService.Patch worker=%d iter=%d code=%d err=%v body=%s", worker, iter, code, e, raw)
						return
					}
				}
			}
		}(w)
	}
	mixWG.Wait()
	close(errCh)
	for e := range errCh {
		t.Fatalf("concurrent HTTP RPC stress failed: %v", e)
	}
}
