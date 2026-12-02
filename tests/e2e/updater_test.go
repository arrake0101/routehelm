package e2e

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"routehelm/internal/testfixtures/agenthttp"
)

func TestUpdaterPolicyVerifyAndGuard(t *testing.T) {
	rig := startRig(t, rigOptions{
		EnvOverrides: map[string]string{
			"ROUTEHELM_APP_VERSION": "2.0.0",
		},
	})

	// T1-F19-01: Default notify-only -> CheckNow discovers v2.1.0 with ZERO asset downloads
	rig.releaseSrv.ClearRequests()
	var st1 struct {
		CurrentVersion  string `json:"currentVersion"`
		LatestVersion   string `json:"latestVersion"`
		UpdateAvailable bool   `json:"updateAvailable"`
		DownloadPolicy  string `json:"downloadPolicy"`
		LastCheckedAt   string `json:"lastCheckedAt"`
	}
	rig.rpc("UpdaterService.CheckNow", nil, &st1)
	if st1.CurrentVersion != "2.0.0" || st1.LatestVersion != "v2.1.0" || !st1.UpdateAvailable || st1.DownloadPolicy != "notify-only" || st1.LastCheckedAt == "" {
		t.Fatalf("unexpected notify-only CheckNow status: %+v", st1)
	}
	for _, req := range rig.releaseSrv.Requests() {
		if strings.Contains(req.Path, "/assets/") {
			t.Fatalf("notify-only unexpectedly downloaded asset: %+v", req)
		}
	}

	// T1-F19-02: checkInterval options persistence
	rig.patchSettingsApproved("user", []map[string]any{
		{"path": "updater.checkInterval", "value": "manual"},
	})
	rawDisk, _ := os.ReadFile(filepath.Join(rig.homeDir, "settings.json"))
	if !strings.Contains(string(rawDisk), `"checkInterval": "manual"`) {
		t.Fatalf("expected checkInterval=manual persisted on disk")
	}

	// T1-F19-03: Switch channel stable -> beta (HITL-protected) -> discovers v2.2.0-beta.1
	rig.patchSettingsApproved("user", []map[string]any{
		{"path": "updater.channel", "value": "beta"},
	})
	var stBeta struct {
		Channel       string `json:"channel"`
		LatestVersion string `json:"latestVersion"`
	}
	rig.rpc("UpdaterService.CheckNow", nil, &stBeta)
	if stBeta.Channel != "beta" || stBeta.LatestVersion != "v2.2.0-beta.1" {
		t.Fatalf("expected beta channel v2.2.0-beta.1, got: %+v", stBeta)
	}
	// Switch back to stable
	rig.patchSettingsApproved("user", []map[string]any{
		{"path": "updater.channel", "value": "stable"},
	})

	// T2-F19-01, T2-F19-02, T2-F19-03: Malformed manifest, missing_sig, downgrade_version, http_503
	for _, mode := range []string{"malformed_manifest", "missing_sig", "http_503"} {
		rig.releaseSrv.SetMode(mode)
		stCode, _, _, _ := rig.rpcRaw("UpdaterService.CheckNow", nil)
		if stCode == http.StatusOK {
			t.Fatalf("expected CheckNow to fail cleanly in mode=%s", mode)
		}
	}
	rig.releaseSrv.SetMode("downgrade_version")
	var stDown struct {
		UpdateAvailable bool `json:"updateAvailable"`
	}
	rig.rpc("UpdaterService.CheckNow", nil, &stDown)
	if stDown.UpdateAvailable {
		t.Fatalf("expected UpdateAvailable=false on downgrade_version")
	}
	rig.releaseSrv.SetMode("normal")
	rig.rpc("UpdaterService.CheckNow", nil, nil)

	// T1-F19-05: SkipVersion(v2.1.0) suppresses notification, then bump to v2.1.1 re-notifies
	var stSkip struct {
		Skipped bool `json:"skipped"`
	}
	rig.rpc("UpdaterService.SkipVersion", map[string]string{"version": "v2.1.0"}, &stSkip)
	if !stSkip.Skipped {
		t.Fatalf("expected v2.1.0 marked skipped")
	}
	rig.releaseSrv.SetChannelVersion("stable", "v2.1.1")
	var stBump struct {
		LatestVersion   string `json:"latestVersion"`
		UpdateAvailable bool   `json:"updateAvailable"`
		Skipped         bool   `json:"skipped"`
	}
	rig.rpc("UpdaterService.CheckNow", nil, &stBump)
	if stBump.LatestVersion != "v2.1.1" || !stBump.UpdateAvailable || stBump.Skipped {
		t.Fatalf("expected v2.1.1 unskipped update notification, got: %+v", stBump)
	}
	rig.releaseSrv.SetChannelVersion("stable", "v2.1.0")
	rig.rpc("UpdaterService.SkipVersion", map[string]string{"version": "v0.0.0"}, nil)

	// T2-F20-01 & T2-F20-02: Tampered SHA-256 and Tampered Ed25519 Sig reject & discard staged binary
	for _, tamperMode := range []string{"tampered_sha256", "tampered_ed25519_sig"} {
		rig.releaseSrv.SetMode(tamperMode)
		rig.rpc("UpdaterService.CheckNow", nil, nil)
		stCode, _, _, _ := rig.rpcRaw("UpdaterService.StartDownload", nil)
		if stCode == http.StatusOK {
			t.Fatalf("expected StartDownload to reject %s", tamperMode)
		}
		var stCheck struct {
			Verified   bool   `json:"verified"`
			StagedPath string `json:"stagedPath"`
		}
		rig.rpc("UpdaterService.GetStatus", nil, &stCheck)
		if stCheck.Verified || stCheck.StagedPath != "" {
			t.Fatalf("tampered artifact (%s) was not discarded: %+v", tamperMode, stCheck)
		}
	}
	rig.releaseSrv.SetMode("normal")

	// T1-F20-03: Mid-stream abort followed by Range 206 resume -> verified!
	rig.releaseSrv.SetMode("mid_stream_abort")
	rig.releaseSrv.ClearRequests()
	rig.rpc("UpdaterService.CheckNow", nil, nil)
	stAbort, _, _, _ := rig.rpcRaw("UpdaterService.StartDownload", nil)
	if stAbort == http.StatusOK {
		t.Fatalf("expected first StartDownload under mid_stream_abort to abort cleanly")
	}
	var stResume struct {
		Verified   bool   `json:"verified"`
		StagedPath string `json:"stagedPath"`
	}
	rig.rpc("UpdaterService.StartDownload", nil, &stResume)
	if !stResume.Verified || stResume.StagedPath == "" {
		t.Fatalf("expected Range resume download to verify cleanly, got: %+v", stResume)
	}
	saw206 := false
	for _, req := range rig.releaseSrv.Requests() {
		if req.RangeHeader != "" && req.StatusCode == http.StatusPartialContent {
			saw206 = true
		}
	}
	if !saw206 {
		t.Fatalf("expected HTTP 206 Partial Content Range resume request, requests=%+v", rig.releaseSrv.Requests())
	}
	rig.releaseSrv.SetMode("normal")

	// T1-F20-01: Download via custom mirrorUrl (HITL-protected)
	rig.patchSettingsApproved("user", []map[string]any{
		{"path": "updater.mirrorUrl", "value": rig.releaseSrv.MirrorURL()},
	})
	rig.releaseSrv.ClearRequests()
	rig.rpc("UpdaterService.CheckNow", nil, nil)
	rig.rpc("UpdaterService.StartDownload", nil, nil)
	sawMirror := false
	for _, req := range rig.releaseSrv.Requests() {
		if strings.HasPrefix(req.Path, "/mirror/") {
			sawMirror = true
		}
	}
	if !sawMirror {
		t.Fatalf("expected /mirror/ requests when mirrorUrl configured")
	}
	rig.patchSettingsApproved("user", []map[string]any{
		{"path": "updater.mirrorUrl", "value": ""},
	})

	// T1-F20-02: System HTTP Proxy (HTTP_PROXY + proxyMode=system) -> viaProxy: true
	rig.restart(map[string]string{
		"HTTP_PROXY":  rig.releaseSrv.ProxyURL(),
		"HTTPS_PROXY": rig.releaseSrv.ProxyURL(),
	})
	rig.releaseSrv.ClearRequests()
	rig.rpc("UpdaterService.CheckNow", nil, nil)
	rig.rpc("UpdaterService.StartDownload", nil, nil)
	sawProxy := false
	for _, req := range rig.releaseSrv.Requests() {
		if req.ViaProxy {
			sawProxy = true
		}
	}
	if !sawProxy {
		t.Fatalf("expected viaProxy=true requests under HTTP_PROXY")
	}
	rig.restart(map[string]string{
		"HTTP_PROXY":  "__UNSET__",
		"HTTPS_PROXY": "__UNSET__",
	})

	// T1-F19-04: auto-download opt-in (HITL-protected) triggers automatic download during CheckNow
	rig.patchSettingsApproved("user", []map[string]any{
		{"path": "updater.downloadPolicy", "value": "auto-download"},
	})
	rig.releaseSrv.ClearRequests()
	rig.releaseSrv.SetChannelVersion("stable", "v2.1.2")
	var stAuto struct {
		LatestVersion string `json:"latestVersion"`
		Verified      bool   `json:"verified"`
	}
	rig.rpc("UpdaterService.CheckNow", nil, &stAuto)
	// Wait briefly if auto-download runs asynchronously or finishes synchronously
	deadline := time.Now().Add(8 * time.Second)
	for !stAuto.Verified && time.Now().Before(deadline) {
		time.Sleep(100 * time.Millisecond)
		rig.rpc("UpdaterService.GetStatus", nil, &stAuto)
	}
	if !stAuto.Verified {
		t.Fatalf("expected auto-download to fetch and verify v2.1.2, got: %+v", stAuto)
	}

	// T1-F20-05, T2-F20-06, T3-33: Snapshot creation + state mutation + RollbackSnapshot restores config & DB
	rig.addDefaultHost("jp-tokyo-01", "password", true)
	var sessKeep struct {
		ID string `json:"id"`
	}
	rig.rpc("AgentService.CreateSession", map[string]any{
		"title": "Pre-Upgrade Session", "category": "manual",
	}, &sessKeep)
	var snap struct {
		ID string `json:"id"`
	}
	rig.rpc("UpdaterService.CreateSnapshot", map[string]string{"reason": "pre-upgrade"}, &snap)
	if snap.ID == "" {
		t.Fatalf("expected snapshot ID")
	}
	// Mutate settings & delete session
	rig.patchSettingsApproved("user", []map[string]any{
		{"path": "appearance.density", "value": "comfortable"},
	})
	rig.rpc("AgentService.DeleteSession", map[string]string{"sessionId": sessKeep.ID}, nil)
	// Rollback
	rig.rpc("UpdaterService.RollbackSnapshot", map[string]string{"snapshotId": snap.ID}, nil)
	var afterRollbackCfg map[string]any
	rig.rpc("SettingsService.GetSettings", nil, &afterRollbackCfg)
	if afterRollbackCfg["appearance"].(map[string]any)["density"] != "balanced" {
		t.Fatalf("RollbackSnapshot did not restore settings.json density=balanced")
	}
	var restoredSess struct {
		Session struct {
			ID    string `json:"id"`
			Title string `json:"title"`
		} `json:"session"`
	}
	rig.rpc("AgentService.GetSession", map[string]string{"sessionId": sessKeep.ID}, &restoredSess)
	if restoredSess.Session.ID != sessKeep.ID || restoredSess.Session.Title != "Pre-Upgrade Session" {
		t.Fatalf("RollbackSnapshot did not restore session properly: %+v", restoredSess)
	}

	// T1-F20-06, T2-F20-03, T2-F20-04, T3-07, T3-10: Anti-Kill Guard with active SSH + active workflow + pending HITL (Settings & Agent)
	var ptyRes struct {
		SessionID string `json:"sessionId"`
	}
	rig.rpc("SSHService.OpenOrAttachPTY", map[string]any{"hostId": "jp-tokyo-01", "cols": 80, "rows": 24}, &ptyRes)

	var guardRes struct {
		Allowed bool `json:"allowed"`
		Counts  struct {
			SSHSessions   int `json:"sshSessions"`
			WorkflowRuns  int `json:"workflowRuns"`
			PendingHITL   int `json:"pendingHitl"`
			TotalBlocking int `json:"totalBlocking"`
		} `json:"counts"`
	}
	rig.rpc("UpdaterService.CheckRestartGuard", nil, &guardRes)
	if guardRes.Allowed || guardRes.Counts.SSHSessions == 0 || guardRes.Counts.TotalBlocking == 0 {
		t.Fatalf("expected Anti-Kill Guard to block while SSH active, got: %+v", guardRes)
	}

	stBlocked, _, errBlocked, _ := rig.rpcRaw("UpdaterService.PrepareInstall", map[string]string{"choice": ""})
	if stBlocked != http.StatusConflict || errBlocked == nil || errBlocked.Code != "guard_blocked" {
		t.Fatalf("expected 409 guard_blocked, got status=%d err=%+v", stBlocked, errBlocked)
	}

	// While SSH active: test install_on_quit choice under guard, then wait_completion
	var stQuit struct {
		InstallOnQuit bool   `json:"installOnQuit"`
		PendingChoice string `json:"pendingChoice"`
	}
	rig.rpc("UpdaterService.PrepareInstall", map[string]string{"choice": "install_on_quit"}, &stQuit)
	if !stQuit.InstallOnQuit || stQuit.PendingChoice != "install_on_quit" {
		t.Fatalf("expected installOnQuit=true under guard, got: %+v", stQuit)
	}

	// Test wait_completion then close active SSH -> check Pending Settings HITL, Pending Agent HITL, and Active Workflow guards
	rig.rpc("UpdaterService.PrepareInstall", map[string]string{"choice": "wait_completion"}, nil)
	rig.rpc("SSHService.CloseSession", map[string]string{"sessionId": ptyRes.SessionID}, nil)
	time.Sleep(150 * time.Millisecond)
	rig.rpc("UpdaterService.CancelWait", nil, nil)

	// 1) T2-F20-04: Pending Settings HITL blocks CheckRestartGuard & PrepareInstall
	var patchRes struct {
		Applied  bool `json:"applied"`
		HITLCard *struct {
			Token string `json:"token"`
		} `json:"hitlCard"`
	}
	rig.rpc("SettingsService.Patch", map[string]any{
		"caller": "user",
		"ops":    []map[string]any{{"path": "updater.channel", "value": "beta"}},
	}, &patchRes)
	if patchRes.Applied || patchRes.HITLCard == nil || patchRes.HITLCard.Token == "" {
		t.Fatalf("expected pending Settings HITL card, got: %+v", patchRes)
	}
	rig.rpc("UpdaterService.CheckRestartGuard", nil, &guardRes)
	if guardRes.Allowed || guardRes.Counts.PendingHITL == 0 || guardRes.Counts.TotalBlocking == 0 {
		t.Fatalf("expected guard blocked by pending Settings HITL, got: %+v", guardRes)
	}
	stHitlBlocked, _, errHitlBlocked, _ := rig.rpcRaw("UpdaterService.PrepareInstall", map[string]string{"choice": ""})
	if stHitlBlocked != http.StatusConflict || errHitlBlocked == nil || errHitlBlocked.Code != "guard_blocked" {
		t.Fatalf("expected 409 guard_blocked with pending Settings HITL, got status=%d err=%+v", stHitlBlocked, errHitlBlocked)
	}
	rig.rpc("SettingsService.RejectPatch", map[string]string{"token": patchRes.HITLCard.Token}, nil)

	// 2) T2-F20-04: Pending Agent HITL blocks CheckRestartGuard
	sse := rig.openSSE()
	hasToolFalse := false
	rig.agentSrv.SetLLMRules([]agenthttp.LLMRule{
		{
			Target: "magpie", UserPromptContains: "guard-hitl", HasToolResult: &hasToolFalse, OneShot: true, Action: "stream_script",
			Script: []agenthttp.ScriptStep{
				{Kind: "tool_call", ToolCallID: "tc_guard", ToolName: "ssh_exec", Arguments: `{"hostId":"jp-tokyo-01","command":"echo GUARD_CHECK"}`},
			},
		},
	})
	var sessGuard struct {
		ID string `json:"id"`
	}
	rig.rpc("AgentService.CreateSession", map[string]any{"title": "Guard Agent HITL", "category": "manual"}, &sessGuard)
	rig.rpc("AgentService.SendMessage", map[string]any{
		"sessionId": sessGuard.ID, "prompt": "guard-hitl", "hostIds": []string{"jp-tokyo-01"},
	}, nil)
	if _, ok := sse.waitFor("agent:hitl", func(data string) bool {
		return strings.Contains(data, `"sessionId":"`+sessGuard.ID+`"`)
	}, 8*time.Second); !ok {
		t.Fatalf("expected agent:hitl event for guard check")
	}
	var pendingAgentHITL []struct {
		ApprovalID string `json:"approvalId"`
	}
	rig.rpc("AgentService.ListPendingHITL", nil, &pendingAgentHITL)
	if len(pendingAgentHITL) == 0 {
		t.Fatalf("expected pending Agent HITL")
	}
	rig.rpc("UpdaterService.CheckRestartGuard", nil, &guardRes)
	if guardRes.Allowed || guardRes.Counts.PendingHITL == 0 || guardRes.Counts.TotalBlocking == 0 {
		t.Fatalf("expected guard blocked by pending Agent HITL, got: %+v", guardRes)
	}
	rig.rpc("AgentService.RejectHITL", map[string]string{"approvalId": pendingAgentHITL[0].ApprovalID, "reason": "done"}, nil)

	// 3) T2-F20-03: Active/Paused Flow v2 canaryFirst run blocks CheckRestartGuard
	rig.addDefaultHost("sg-bgp-02", "password", false)
	rig.rpc("FlowService.CreateFlow", map[string]any{
		"slug": "guard-canary-flow",
		"name": "Guard Canary Flow",
		"rawYaml": `version: 2
name: "Guard Canary Flow"
read_only: true
steps:
  - id: 01-check
    title: "Guard Check"
    kind: script
    read_only: true
    entry: scripts/01-check/run.sh
`,
		"files": map[string]string{
			"scripts/01-check/run.sh": "#!/usr/bin/env sh\nset -eu\necho \"guard-ok-$RH_HOST_ID\"\n",
		},
	}, nil)

	runDone := make(chan struct{})
	go func() {
		defer close(runDone)
		var out map[string]any
		_, _, _, _ = rig.rpcRaw("FlowService.RunFlow", map[string]any{
			"slug":            "guard-canary-flow",
			"hostIdsOverride": []string{"jp-tokyo-01", "sg-bgp-02"},
			"canaryFirst":     true,
		})
		_ = out
	}()

	canaryEv, ok := sse.waitFor("flow:run", func(data string) bool {
		return strings.Contains(data, `"flow:canary_paused"`) && strings.Contains(data, `"guard-canary-flow"`)
	}, 10*time.Second)
	if !ok {
		t.Fatalf("expected flow:run canary_paused event for guard check")
	}
	var canaryPayload struct {
		RunID string `json:"runId"`
	}
	if err := json.Unmarshal([]byte(canaryEv.Data), &canaryPayload); err != nil || canaryPayload.RunID == "" {
		t.Fatalf("expected runId in canary_paused payload: %s", canaryEv.Data)
	}
	rig.rpc("UpdaterService.CheckRestartGuard", nil, &guardRes)
	if guardRes.Allowed || guardRes.Counts.WorkflowRuns == 0 || guardRes.Counts.TotalBlocking == 0 {
		t.Fatalf("expected guard blocked by waiting_canary flow run, got: %+v", guardRes)
	}
	rig.rpc("FlowService.ResumeCanary", map[string]any{
		"runId":   canaryPayload.RunID,
		"approve": true,
	}, nil)
	select {
	case <-runDone:
	case <-time.After(15 * time.Second):
		t.Fatalf("timed out waiting for resumed canary flow run to finish")
	}

	var guardCleared struct {
		Allowed bool `json:"allowed"`
	}
	rig.rpc("UpdaterService.CheckRestartGuard", nil, &guardCleared)
	if !guardCleared.Allowed {
		t.Fatalf("expected guard allowed after clearing SSH, HITL, and workflow tasks")
	}

	var beforeSnaps []struct {
		ID string `json:"id"`
	}
	rig.rpc("UpdaterService.ListSnapshots", nil, &beforeSnaps)
	beforeSnapIDs := make(map[string]bool, len(beforeSnaps))
	for _, s := range beforeSnaps {
		beforeSnapIDs[s.ID] = true
	}

	var stZero struct {
		RestartPending   bool   `json:"restartPending"`
		ActiveSnapshotID string `json:"activeSnapshotId"`
	}
	rig.rpc("UpdaterService.PrepareInstall", map[string]string{"choice": ""}, &stZero)
	if !stZero.RestartPending {
		t.Fatalf("expected restartPending=true with zero active tasks, got: %+v", stZero)
	}

	var afterSnaps []struct {
		ID     string `json:"id"`
		Reason string `json:"reason"`
	}
	rig.rpc("UpdaterService.ListSnapshots", nil, &afterSnaps)
	foundPreUpgrade := false
	for _, s := range afterSnaps {
		if !beforeSnapIDs[s.ID] && s.Reason == "pre_upgrade" {
			foundPreUpgrade = true
			break
		}
	}
	if !foundPreUpgrade {
		t.Fatalf("expected PrepareInstall to automatically create a pre_upgrade snapshot, before=%+v after=%+v", beforeSnaps, afterSnaps)
	}
}

// T2-F20-05: Mid-flight CancelDownload aborts stream, cleans partial .part file, and returns to resumable available state.
func TestUpdaterCancelDownload(t *testing.T) {
	rig := startRig(t, rigOptions{
		EnvOverrides: map[string]string{
			"ROUTEHELM_APP_VERSION": "2.0.0",
		},
	})

	rig.releaseSrv.SetThrottle(150 * time.Millisecond)
	defer rig.releaseSrv.SetThrottle(0)

	var stAvail struct {
		State           string `json:"state"`
		LatestVersion   string `json:"latestVersion"`
		UpdateAvailable bool   `json:"updateAvailable"`
	}
	rig.rpc("UpdaterService.CheckNow", nil, &stAvail)
	if !stAvail.UpdateAvailable || stAvail.LatestVersion != "v2.1.0" || stAvail.State != "available" {
		t.Fatalf("expected available v2.1.0 before cancel test, got: %+v", stAvail)
	}

	type dlResult struct {
		status int
		err    *rpcErrorBody
		raw    []byte
	}
	dlCh := make(chan dlResult, 1)
	go func() {
		st, _, rErr, raw := rig.rpcRaw("UpdaterService.StartDownload", nil)
		dlCh <- dlResult{status: st, err: rErr, raw: raw}
	}()

	// Wait until download is genuinely mid-flight (> 0 bytes downloaded into .part)
	midFlight := false
	deadline := time.Now().Add(8 * time.Second)
	for time.Now().Before(deadline) {
		var stDl struct {
			State           string `json:"state"`
			DownloadedBytes int64  `json:"downloadedBytes"`
		}
		rig.rpc("UpdaterService.GetStatus", nil, &stDl)
		if stDl.State == "downloading" && stDl.DownloadedBytes > 0 {
			midFlight = true
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if !midFlight {
		t.Fatalf("download never reached mid-flight downloading state with DownloadedBytes > 0")
	}

	rig.rpc("UpdaterService.CancelDownload", nil, nil)

	res := <-dlCh
	if res.status == http.StatusOK {
		t.Fatalf("expected StartDownload to abort on CancelDownload, got 200: %s", string(res.raw))
	}

	rig.releaseSrv.SetThrottle(0)

	var stAfterCancel struct {
		State           string  `json:"state"`
		Verified        bool    `json:"verified"`
		StagedPath      string  `json:"stagedPath"`
		DownloadedBytes int64   `json:"downloadedBytes"`
		ProgressPercent float64 `json:"progressPercent"`
	}
	rig.rpc("UpdaterService.GetStatus", nil, &stAfterCancel)
	if stAfterCancel.State != "available" || stAfterCancel.Verified || stAfterCancel.StagedPath != "" || stAfterCancel.DownloadedBytes != 0 || stAfterCancel.ProgressPercent != 0 {
		t.Fatalf("expected clean resumable/available state after CancelDownload, got: %+v", stAfterCancel)
	}

	// Verify partial .part staging file was cleaned up on disk
	updatesDir := filepath.Join(rig.homeDir, "updates")
	_ = filepath.WalkDir(updatesDir, func(p string, ent os.DirEntry, walkErr error) error {
		if walkErr != nil || ent.IsDir() {
			return nil
		}
		if strings.HasSuffix(ent.Name(), ".part") {
			t.Fatalf("expected partial .part file cleaned after CancelDownload, still found: %s", p)
		}
		return nil
	})

	// Confirm clean re-download/resume succeeds and verifies
	var stReDownload struct {
		State      string `json:"state"`
		Verified   bool   `json:"verified"`
		StagedPath string `json:"stagedPath"`
	}
	rig.rpc("UpdaterService.StartDownload", nil, &stReDownload)
	if stReDownload.State != "staged" || !stReDownload.Verified || stReDownload.StagedPath == "" {
		t.Fatalf("expected re-download after cancel to succeed and verify, got: %+v", stReDownload)
	}
}
