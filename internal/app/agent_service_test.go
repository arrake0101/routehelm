package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"routehelm/internal/agent"
	"routehelm/internal/config"
	"routehelm/internal/store"
	"routehelm/internal/testfixtures/agenthttp"
	"routehelm/internal/testfixtures/sshserver"
	"routehelm/internal/vault"
)

func TestAgentServiceHTTPBridgeAndCanQuitHITLGuard(t *testing.T) {
	paths, err := config.ResolveHomePathsAt(t.TempDir())
	if err != nil {
		t.Fatalf("ResolveHomePathsAt: %v", err)
	}

	httpSrv, err := agenthttp.NewServer()
	if err != nil {
		t.Fatalf("agenthttp.NewServer: %v", err)
	}
	defer httpSrv.Close()

	sshSrv, err := sshserver.NewServer(t.TempDir())
	if err != nil {
		t.Fatalf("sshserver.NewServer: %v", err)
	}
	defer sshSrv.Close()

	t.Setenv("ROUTEHELM_MAGPIE_URL", httpSrv.MagpieURL())
	t.Setenv("ROUTEHELM_MODELSDEV_URL", httpSrv.ModelsDevURL())

	deps, err := NewDeps(paths)
	if err != nil {
		t.Fatalf("NewDeps: %v", err)
	}
	defer deps.Close()

	ctx := context.Background()
	meta, err := deps.VaultSvc.StoreCredential(StoreCredentialInput{
		Scope:  vault.ScopeSSH,
		Label:  "JP Root",
		Kind:   vault.KindSSHPassword,
		Secret: sshserver.DefaultTestPassword,
	})
	if err != nil {
		t.Fatalf("StoreCredential: %v", err)
	}
	if err := deps.Store.UpsertHost(ctx, store.HostRecord{
		ID: "jp-tokyo-01", Name: "JP-Tokyo-01", Host: "127.0.0.1", Port: sshSrv.Port("jp-tokyo-01"), Username: "root", CredRef: meta.Ref,
	}); err != nil {
		t.Fatalf("UpsertHost: %v", err)
	}

	handler := newAuthTestHandler(deps, nil)

	// 1. ProbeMagpie & SyncModelsDev via HTTP RPC
	req := httptest.NewRequest(http.MethodPost, "/api/rpc/AgentService.ProbeMagpie", bytes.NewReader([]byte(`{}`)))
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("ProbeMagpie HTTP %d: %s", rec.Code, rec.Body.String())
	}
	var mpResp struct {
		Result agent.MagpieStatus `json:"result"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &mpResp)
	if !mpResp.Result.Detected {
		t.Fatalf("expected Magpie detected via RPC, got %+v", mpResp.Result)
	}

	// 2. Trigger pending HITL (L1 mutating command under strict autonomy) -> ShellService.CanQuit() MUST deny quit
	if po, _ := deps.Config.Patch(config.PatchRequest{
		Caller: "user",
		Ops:    []config.PatchOp{{Path: "agent.autonomy", Value: "strict"}},
	}); po.HITLCard != nil {
		if _, err := deps.Config.ApprovePatch(po.HITLCard.Token); err != nil {
			t.Fatalf("ApprovePatch strict: %v", err)
		}
	}
	hasToolFalse := false
	httpSrv.SetLLMRules([]agenthttp.LLMRule{
		{
			Target:        "magpie",
			HasToolResult: &hasToolFalse,
			Action:        "stream_script",
			Script: []agenthttp.ScriptStep{
				{Kind: "tool_call", ToolCallID: "c1", ToolName: "ssh_exec", Arguments: `{"hostId":"jp-tokyo-01","command":"systemctl restart sing-box"}`},
			},
		},
	})

	ack, err := deps.AgentSvc.SendMessage(agent.SendMessageInput{
		Prompt:  "Restart sing-box",
		HostIDs: []string{"jp-tokyo-01"},
	})
	if err != nil {
		t.Fatalf("SendMessage: %v", err)
	}
	_ = deps.Agent.WaitRun(ctx, ack.RunID)

	quitStatus := deps.Shell.CanQuit()
	if quitStatus.Allowed || len(quitStatus.Reasons) == 0 {
		t.Fatalf("expected CanQuit=false during pending Agent HITL, got %+v", quitStatus)
	}

	// 3. Reject HITL via HTTP RPC -> CanQuit() becomes allowed again
	pending, err := deps.AgentSvc.ListPendingHITL()
	if err != nil || len(pending) != 1 {
		t.Fatalf("expected 1 pending HITL, got %+v (%v)", pending, err)
	}
	rejBody, _ := json.Marshal(map[string]string{"approvalId": pending[0].ApprovalID, "reason": "user cancelled"})
	rejReq := httptest.NewRequest(http.MethodPost, "/api/rpc/AgentService.RejectHITL", bytes.NewReader(rejBody))
	rejRec := httptest.NewRecorder()
	handler.ServeHTTP(rejRec, rejReq)
	if rejRec.Code != http.StatusOK {
		t.Fatalf("RejectHITL HTTP %d: %s", rejRec.Code, rejRec.Body.String())
	}

	if q2 := waitCanQuitAllowed(deps.Shell, 5*time.Second); !q2.Allowed {
		t.Fatalf("expected CanQuit=true after rejecting HITL and continuation finishes, got %+v", q2)
	}
}

func waitCanQuitAllowed(sh *ShellService, maxWait time.Duration) QuitGuardStatus {
	deadline := time.Now().Add(maxWait)
	for {
		st := sh.CanQuit()
		if st.Allowed || time.Now().After(deadline) {
			return st
		}
		time.Sleep(25 * time.Millisecond)
	}
}

func TestAgentServiceSettingsPatchHITLApproveRejectAndCanQuit(t *testing.T) {
	paths, err := config.ResolveHomePathsAt(t.TempDir())
	if err != nil {
		t.Fatalf("ResolveHomePathsAt: %v", err)
	}
	httpSrv, err := agenthttp.NewServer()
	if err != nil {
		t.Fatalf("agenthttp.NewServer: %v", err)
	}
	defer httpSrv.Close()

	t.Setenv("ROUTEHELM_MAGPIE_URL", httpSrv.MagpieURL())
	t.Setenv("ROUTEHELM_MODELSDEV_URL", httpSrv.ModelsDevURL())

	deps, err := NewDeps(paths)
	if err != nil {
		t.Fatalf("NewDeps: %v", err)
	}
	defer deps.Close()

	ctx := context.Background()
	const mirrorSecret = "AppPatchVaultSecret99"
	if _, err := deps.VaultSvc.StoreCredential(StoreCredentialInput{
		Scope:  vault.ScopeGeneric,
		Label:  "Mirror Cred",
		Kind:   vault.KindGenericSecret,
		Secret: mirrorSecret,
	}); err != nil {
		t.Fatalf("StoreCredential: %v", err)
	}

	handler := newAuthTestHandler(deps, nil)
	hasToolFalse := false
	args1, _ := json.Marshal(map[string]any{
		"ops": []map[string]any{
			{"path": "updater.channel", "value": "beta"},
			{"path": "updater.mirrorUrl", "value": "https://mirror.example.com/" + mirrorSecret + "/v1"},
		},
	})
	httpSrv.SetLLMRules([]agenthttp.LLMRule{
		{
			Target:        "magpie",
			HasToolResult: &hasToolFalse,
			Action:        "stream_script",
			Script: []agenthttp.ScriptStep{
				{Kind: "tool_call", ToolCallID: "c_app_sp1", ToolName: "settings_patch", Arguments: string(args1)},
			},
		},
	})

	ack1, err := deps.AgentSvc.SendMessage(agent.SendMessageInput{Prompt: "Enable beta channel"})
	if err != nil {
		t.Fatalf("SendMessage 1: %v", err)
	}
	_ = deps.Agent.WaitRun(ctx, ack1.RunID)

	if q := deps.Shell.CanQuit(); q.Allowed || q.Counts.PendingHITL != 1 {
		t.Fatalf("expected CanQuit=false with deduplicated PendingHITL=1 during pending settings_patch HITL, got %+v", q)
	}

	pending, err := deps.AgentSvc.ListPendingHITL()
	if err != nil || len(pending) != 1 || pending[0].DiffCard == nil {
		t.Fatalf("expected 1 pending settings_patch HITL, got %+v (%v)", pending, err)
	}
	if strings.Contains(pending[0].DiffCard.UnifiedDiff, mirrorSecret) || !strings.Contains(pending[0].DiffCard.UnifiedDiff, vault.RedactedPlaceholder) {
		t.Fatalf("expected scrubbed UnifiedDiff, got %q", pending[0].DiffCard.UnifiedDiff)
	}

	// Approve via HTTP RPC -> settings updated & CanQuit unblocked once continuation finishes
	appBody, _ := json.Marshal(map[string]string{"approvalId": pending[0].ApprovalID})
	appReq := httptest.NewRequest(http.MethodPost, "/api/rpc/AgentService.ApproveHITL", bytes.NewReader(appBody))
	appRec := httptest.NewRecorder()
	handler.ServeHTTP(appRec, appReq)
	if appRec.Code != http.StatusOK {
		t.Fatalf("ApproveHITL HTTP %d: %s", appRec.Code, appRec.Body.String())
	}
	if got := deps.Config.Get().Updater.Channel; got != "beta" {
		t.Fatalf("expected Updater.Channel == beta, got %q", got)
	}
	if q := waitCanQuitAllowed(deps.Shell, 5*time.Second); !q.Allowed {
		t.Fatalf("expected CanQuit=true after approving settings_patch HITL, got %+v", q)
	}

	// Second turn: RejectHITL leaves cfg unchanged, invalidates token, and unblocks CanQuit
	httpSrv.SetLLMRules([]agenthttp.LLMRule{
		{
			Target:        "magpie",
			HasToolResult: &hasToolFalse,
			Action:        "stream_script",
			Script: []agenthttp.ScriptStep{
				{Kind: "tool_call", ToolCallID: "c_app_sp2", ToolName: "settings_patch", Arguments: `{"ops":[{"path":"updater.channel","value":"stable"}]}`},
			},
		},
	})
	ack2, err := deps.AgentSvc.SendMessage(agent.SendMessageInput{Prompt: "Revert updater channel to stable"})
	if err != nil {
		t.Fatalf("SendMessage 2: %v", err)
	}
	_ = deps.Agent.WaitRun(ctx, ack2.RunID)

	pending2, err := deps.AgentSvc.ListPendingHITL()
	if err != nil || len(pending2) != 1 {
		t.Fatalf("expected 1 pending HITL for reject test, got %+v (%v)", pending2, err)
	}
	rec2, err := deps.Store.GetHITLRequest(ctx, pending2[0].ApprovalID)
	if err != nil {
		t.Fatalf("GetHITLRequest: %v", err)
	}
	var rawPayload struct {
		PatchToken string                   `json:"patchToken"`
		Token      string                   `json:"token"`
		DiffCard   *config.HITLApprovalCard `json:"diffCard"`
	}
	_ = json.Unmarshal([]byte(rec2.PayloadJSON), &rawPayload)
	origToken := rawPayload.PatchToken
	if !strings.HasPrefix(origToken, "hitl_") {
		origToken = rawPayload.Token
	}
	if !strings.HasPrefix(origToken, "hitl_") && rawPayload.DiffCard != nil {
		origToken = rawPayload.DiffCard.Token
	}
	if !strings.HasPrefix(origToken, "hitl_") {
		t.Fatalf("expected real hitl_ token in stored payload, got %s", rec2.PayloadJSON)
	}

	rejBody, _ := json.Marshal(map[string]string{"approvalId": pending2[0].ApprovalID, "reason": "keep beta"})
	rejReq := httptest.NewRequest(http.MethodPost, "/api/rpc/AgentService.RejectHITL", bytes.NewReader(rejBody))
	rejRec := httptest.NewRecorder()
	handler.ServeHTTP(rejRec, rejReq)
	if rejRec.Code != http.StatusOK {
		t.Fatalf("RejectHITL HTTP %d: %s", rejRec.Code, rejRec.Body.String())
	}
	if got := deps.Config.Get().Updater.Channel; got != "beta" {
		t.Fatalf("expected Updater.Channel unchanged (beta), got %q", got)
	}
	if q := waitCanQuitAllowed(deps.Shell, 5*time.Second); !q.Allowed {
		t.Fatalf("expected CanQuit=true after rejecting settings_patch HITL, got %+v", q)
	}
	if _, err := deps.Config.ApprovePatch(origToken); !errors.Is(err, config.ErrInvalidToken) {
		t.Fatalf("expected ErrInvalidToken for rejected token %q, got %v", origToken, err)
	}
}

func TestSettingsServicePatchHITLRequiredEventPreservesTokenAndScrubsSecrets(t *testing.T) {
	paths, err := config.ResolveHomePathsAt(t.TempDir())
	if err != nil {
		t.Fatalf("ResolveHomePathsAt: %v", err)
	}
	deps, err := NewDeps(paths)
	if err != nil {
		t.Fatalf("NewDeps: %v", err)
	}
	defer deps.Close()

	const mirrorSecret = "SSESettingsSecret99"
	if _, err := deps.VaultSvc.StoreCredential(StoreCredentialInput{
		Scope:  vault.ScopeGeneric,
		Label:  "SSE Mirror Secret",
		Kind:   vault.KindGenericSecret,
		Secret: mirrorSecret,
	}); err != nil {
		t.Fatalf("StoreCredential: %v", err)
	}

	evCh, unsub := deps.SubscribeEvents()
	defer unsub()

	handler := newAuthTestHandler(deps, nil)
	// Verify embedded credentials in URLs are strictly rejected AND error.details scrubs mirrorSecret!
	badCredBody, _ := json.Marshal(config.PatchRequest{
		Caller: "user",
		Ops: []config.PatchOp{
			{Path: "updater.mirrorUrl", Value: "https://bot:" + mirrorSecret + "@mirror.example.com/v1"},
		},
	})
	badCredReq := httptest.NewRequest(http.MethodPost, "/api/rpc/SettingsService.Patch", bytes.NewReader(badCredBody))
	badCredRec := httptest.NewRecorder()
	handler.ServeHTTP(badCredRec, badCredReq)
	if badCredRec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for embedded URL credentials, got %d: %s", badCredRec.Code, badCredRec.Body.String())
	}
	if strings.Contains(badCredRec.Body.String(), mirrorSecret) {
		t.Fatalf("RPC validation error leaked Vault secret: %s", badCredRec.Body.String())
	}

	patchReqBody, _ := json.Marshal(config.PatchRequest{
		Caller: "user",
		Ops: []config.PatchOp{
			{Path: "updater.channel", Value: "beta"},
			{Path: "updater.mirrorUrl", Value: "https://mirror.example.com/v1/" + mirrorSecret},
			{
				Path: "agent.providers.custom-" + mirrorSecret,
				Value: config.ProviderConfig{
					Kind:     "openai-compat",
					Endpoint: "https://llm.example.com/v1/" + mirrorSecret,
					Enabled:  false,
					Priority: 3,
				},
			},
		},
	})
	req := httptest.NewRequest(http.MethodPost, "/api/rpc/SettingsService.Patch", bytes.NewReader(patchReqBody))
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("SettingsService.Patch HTTP %d: %s", rec.Code, rec.Body.String())
	}

	var rpcResp struct {
		Result config.PatchOutcome `json:"result"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &rpcResp); err != nil {
		t.Fatalf("decode Patch response: %v", err)
	}
	if rpcResp.Result.HITLCard == nil || !strings.HasPrefix(rpcResp.Result.HITLCard.Token, "hitl_") {
		t.Fatalf("expected hitl_ token in RPC response, got %+v", rpcResp.Result.HITLCard)
	}

	// Read SSE event stream until settings:hitl_required arrives (skipping any logs:entry)
	var hitlEv *SSEEvent
	deadline := time.After(2 * time.Second)
	for hitlEv == nil {
		select {
		case ev := <-evCh:
			if ev.Event == "settings:hitl_required" {
				evCopy := ev
				hitlEv = &evCopy
			}
		case <-deadline:
			t.Fatalf("timed out waiting for settings:hitl_required event")
		}
	}

	payloadBytes, err := json.Marshal(hitlEv.Data)
	if err != nil {
		t.Fatalf("marshal settings:hitl_required data: %v", err)
	}
	payloadStr := string(payloadBytes)

	var evCard config.HITLApprovalCard
	if err := json.Unmarshal(payloadBytes, &evCard); err != nil {
		t.Fatalf("unmarshal settings:hitl_required card: %v", err)
	}

	// Token MUST be preserved as hitl_... (NOT [REDACTED_SECRET]) and match RPC token
	if !strings.HasPrefix(evCard.Token, "hitl_") || evCard.Token == vault.RedactedPlaceholder {
		t.Fatalf("settings:hitl_required corrupted token: %q (raw=%s)", evCard.Token, payloadStr)
	}
	if evCard.Token != rpcResp.Result.HITLCard.Token {
		t.Fatalf("SSE token %q != RPC token %q", evCard.Token, rpcResp.Result.HITLCard.Token)
	}

	// Any secrets in summary / unifiedDiff / diffs (and RPC card) MUST still be scrubbed
	if strings.Contains(payloadStr, mirrorSecret) {
		t.Fatalf("settings:hitl_required leaked plaintext secret: %s", payloadStr)
	}
	rpcCardBytes, _ := json.Marshal(rpcResp.Result.HITLCard)
	if strings.Contains(string(rpcCardBytes), mirrorSecret) {
		t.Fatalf("SettingsService.Patch RPC HITLCard leaked plaintext secret: %s", string(rpcCardBytes))
	}
	if !strings.Contains(evCard.Summary, vault.RedactedPlaceholder) || !strings.Contains(evCard.UnifiedDiff, vault.RedactedPlaceholder) {
		t.Fatalf("expected [REDACTED_SECRET] in SSE summary & unifiedDiff, got summary=%q unifiedDiff=%q", evCard.Summary, evCard.UnifiedDiff)
	}
	diffsJSON, _ := json.Marshal(evCard.Diffs)
	if strings.Contains(string(diffsJSON), mirrorSecret) || !strings.Contains(string(diffsJSON), vault.RedactedPlaceholder) {
		t.Fatalf("expected scrubbed SSE diffs, got %s", string(diffsJSON))
	}

	// Confirm the token received via settings:hitl_required actually works for SettingsService.ApprovePatch
	appBody, _ := json.Marshal(map[string]string{"token": evCard.Token})
	appReq := httptest.NewRequest(http.MethodPost, "/api/rpc/SettingsService.ApprovePatch", bytes.NewReader(appBody))
	appRec := httptest.NewRecorder()
	handler.ServeHTTP(appRec, appReq)
	if appRec.Code != http.StatusOK {
		t.Fatalf("SettingsService.ApprovePatch with SSE token failed HTTP %d: %s", appRec.Code, appRec.Body.String())
	}
	if got := deps.Config.Get().Updater.Channel; got != "beta" {
		t.Fatalf("expected Updater.Channel == beta after approving SSE token, got %q", got)
	}
}

func TestAgentVPSCreateHostBridgeAndCredentialPromptEvent(t *testing.T) {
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

	httpSrv, err := agenthttp.NewServer()
	if err != nil {
		t.Fatalf("agenthttp.NewServer: %v", err)
	}
	defer httpSrv.Close()
	if err := httpSrv.SetMagpieRunning(true); err != nil {
		t.Fatalf("SetMagpieRunning: %v", err)
	}
	t.Setenv("ROUTEHELM_MAGPIE_URL", httpSrv.MagpieURL())
	t.Setenv("ROUTEHELM_MODELSDEV_URL", httpSrv.ModelsDevURL())

	evCh, unsub := deps.SubscribeEvents()
	defer unsub()

	hasToolFalse := false
	hasToolTrue := true

	// 1. Path A via real HostService.AddHost bridge: encrypts password into Vault and creates host record
	const bridgePass = "BridgePass!2026_99"
	httpSrv.SetLLMRules([]agenthttp.LLMRule{
		{
			Target:             "magpie",
			UserPromptContains: "bridge-create-a",
			HasToolResult:      &hasToolFalse,
			OneShot:            true,
			Action:             "stream_script",
			Script: []agenthttp.ScriptStep{
				{
					Kind:       "tool_call",
					ToolCallID: "tc_bridge_a",
					ToolName:   "vps_create_host",
					Arguments:  `{"name":"Bridge-Host-01","host":"45.207.153.189","port":51350,"username":"root","expireDate":"2026-12-10","monthlyBwGb":9999,"secret":"` + bridgePass + `"}`,
				},
			},
		},
		{
			Target:             "magpie",
			UserPromptContains: "bridge-create-a",
			HasToolResult:      &hasToolTrue,
			OneShot:            true,
			Action:             "stream_script",
			Script:             []agenthttp.ScriptStep{{Kind: "text", Text: "Created Bridge-Host-01 via Vault."}},
		},
	})

	ackA, err := deps.AgentSvc.SendMessage(agent.SendMessageInput{Prompt: "bridge-create-a"})
	if err != nil {
		t.Fatalf("SendMessage Path A: %v", err)
	}
	_ = deps.Agent.WaitRun(ctx, ackA.RunID)

	hosts, err := deps.HostSvc.ListHosts()
	if err != nil || len(hosts) != 1 {
		t.Fatalf("expected 1 host via HostService.AddHost bridge, got %+v (%v)", hosts, err)
	}
	if hosts[0].Name != "Bridge-Host-01" || hosts[0].ExpireDate != "2026-12-10" || !strings.HasPrefix(hosts[0].CredRef, "vault://ssh/") {
		t.Fatalf("unexpected host from bridge: %+v", hosts[0])
	}
	resolved, _, err := deps.Vault.Resolve(ctx, hosts[0].CredRef)
	if err != nil || resolved.Secret != bridgePass {
		t.Fatalf("expected Vault secret %q, got %q (%v)", bridgePass, resolved.Secret, err)
	}

	// 2. Path B: emits agent:secret_prompt (blocking inline flow), lists pending via HTTP RPC,
	// resolves via HTTP RPC AgentService.ResolveSecretInput, creates host & rotates credential via HostService.UpdateHost!
	const inlinePass = "InlineBridgePass#2026!"
	const rotatedBridgePass = "RotatedBridgePass#2027!"
	handler := newAuthTestHandler(deps, nil)

	httpSrv.SetLLMRules([]agenthttp.LLMRule{
		{
			Target:             "magpie",
			UserPromptContains: "bridge-create-b",
			HasToolResult:      &hasToolFalse,
			OneShot:            true,
			Action:             "stream_script",
			Script: []agenthttp.ScriptStep{
				{
					Kind:       "tool_call",
					ToolCallID: "tc_bridge_b",
					ToolName:   "vps_create_host",
					Arguments:  `{"name":"Bridge-NoCred-02","host":"198.51.100.22","port":22022,"username":"admin","expireDate":"2027-01-15"}`,
				},
			},
		},
		{
			Target:             "magpie",
			UserPromptContains: "bridge-create-b",
			HasToolResult:      &hasToolTrue,
			OneShot:            true,
			Action:             "stream_script",
			Script:             []agenthttp.ScriptStep{{Kind: "text", Text: "Bridge-NoCred-02 created and bound to Vault."}},
		},
	})

	ackB, err := deps.AgentSvc.SendMessage(agent.SendMessageInput{Prompt: "bridge-create-b"})
	if err != nil {
		t.Fatalf("SendMessage Path B: %v", err)
	}
	_ = deps.Agent.WaitRun(ctx, ackB.RunID)

	var foundPrompt *agent.SecretPromptState
	drainTimeout := time.After(2 * time.Second)
	for foundPrompt == nil {
		select {
		case ev := <-evCh:
			b, _ := json.Marshal(ev.Data)
			if strings.Contains(string(b), bridgePass) {
				t.Fatalf("plaintext password leaked in event %s: %s", ev.Event, string(b))
			}
			if ev.Event == "agent:secret_prompt" {
				var p agent.SecretPromptState
				_ = json.Unmarshal(b, &p)
				if p.Status == "awaiting_secret_input" && p.Kind == "host_create" && p.HostDraft != nil &&
					p.HostDraft.Host == "198.51.100.22" && p.HostDraft.Port == 22022 && p.HostDraft.Username == "admin" &&
					p.HostDraft.ExpireDate == "2027-01-15" && p.RequestID != "" {
					cp := p
					foundPrompt = &cp
				}
			}
		case <-drainTimeout:
			t.Fatalf("timed out waiting for agent:secret_prompt event")
		}
	}

	hostsAfterPause, _ := deps.HostSvc.ListHosts()
	if len(hostsAfterPause) != 1 {
		t.Fatalf("expected Path B not to insert host while awaiting secret input, got %d hosts", len(hostsAfterPause))
	}

	// List pending secret prompts via HTTP RPC
	listReq := httptest.NewRequest(http.MethodPost, "/api/rpc/AgentService.ListPendingSecretPrompts", bytes.NewReader([]byte(`{}`)))
	listRec := httptest.NewRecorder()
	handler.ServeHTTP(listRec, listReq)
	if listRec.Code != http.StatusOK {
		t.Fatalf("ListPendingSecretPrompts HTTP %d: %s", listRec.Code, listRec.Body.String())
	}
	var listResp struct {
		Result []agent.SecretPromptState `json:"result"`
	}
	if err := json.Unmarshal(listRec.Body.Bytes(), &listResp); err != nil || len(listResp.Result) != 1 || listResp.Result[0].RequestID != foundPrompt.RequestID {
		t.Fatalf("unexpected ListPendingSecretPrompts response: %s (%v)", listRec.Body.String(), err)
	}

	// Resolve via HTTP RPC (nested payload shape)
	resolveBody, _ := json.Marshal(map[string]any{
		"sessionId": ackB.SessionID,
		"requestId": foundPrompt.RequestID,
		"payload": map[string]any{
			"action":   "submit",
			"credMode": vault.KindSSHPassword,
			"secret":   inlinePass,
		},
	})
	resReq := httptest.NewRequest(http.MethodPost, "/api/rpc/AgentService.ResolveSecretInput", bytes.NewReader(resolveBody))
	resRec := httptest.NewRecorder()
	handler.ServeHTTP(resRec, resReq)
	if resRec.Code != http.StatusOK {
		t.Fatalf("ResolveSecretInput HTTP %d: %s", resRec.Code, resRec.Body.String())
	}
	if strings.Contains(resRec.Body.String(), inlinePass) {
		t.Fatalf("ResolveSecretInput HTTP response leaked plaintext secret: %s", resRec.Body.String())
	}
	var resOut struct {
		Result agent.SecretPromptState `json:"result"`
	}
	if err := json.Unmarshal(resRec.Body.Bytes(), &resOut); err != nil || resOut.Result.Status != "completed" || !strings.HasPrefix(resOut.Result.VaultRef, "vault://ssh/") || resOut.Result.HostID == "" {
		t.Fatalf("unexpected ResolveSecretInput response: %s (%v)", resRec.Body.String(), err)
	}

	// Verify host created & Vault decrypts inlinePass
	createdB, err := deps.HostSvc.GetHost(resOut.Result.HostID)
	if err != nil || createdB.Name != "Bridge-NoCred-02" || createdB.CredRef != resOut.Result.VaultRef {
		t.Fatalf("unexpected Path B created host: %+v (%v)", createdB, err)
	}
	decInline, _, err := deps.Vault.Resolve(ctx, createdB.CredRef)
	if err != nil || decInline.Secret != inlinePass {
		t.Fatalf("expected Vault decrypted inlinePass %q, got %q (%v)", inlinePass, decInline.Secret, err)
	}

	// Rotate password via HTTP RPC HostService.UpdateHost
	updBody, _ := json.Marshal(map[string]any{
		"id":       createdB.ID,
		"name":     createdB.Name,
		"host":     createdB.Host,
		"port":     createdB.Port,
		"username": createdB.Username,
		"credMode": vault.KindSSHPassword,
		"secret":   rotatedBridgePass,
		"notes":    "rotated via RPC",
	})
	updReq := httptest.NewRequest(http.MethodPost, "/api/rpc/HostService.UpdateHost", bytes.NewReader(updBody))
	updRec := httptest.NewRecorder()
	handler.ServeHTTP(updRec, updReq)
	if updRec.Code != http.StatusOK {
		t.Fatalf("HostService.UpdateHost HTTP %d: %s", updRec.Code, updRec.Body.String())
	}
	if strings.Contains(updRec.Body.String(), rotatedBridgePass) {
		t.Fatalf("HostService.UpdateHost response leaked plaintext secret: %s", updRec.Body.String())
	}
	rotatedHost, _ := deps.HostSvc.GetHost(createdB.ID)
	if rotatedHost.CredRef == createdB.CredRef || rotatedHost.Notes != "rotated via RPC" {
		t.Fatalf("expected rotated credRef and updated notes, got %+v", rotatedHost)
	}
	decRot, _, err := deps.Vault.Resolve(ctx, rotatedHost.CredRef)
	if err != nil || decRot.Secret != rotatedBridgePass {
		t.Fatalf("expected rotated Vault secret %q, got %q (%v)", rotatedBridgePass, decRot.Secret, err)
	}

	// Drain buffered events and verify zero plaintext leaked for either secret
	for {
		select {
		case ev := <-evCh:
			b, _ := json.Marshal(ev.Data)
			if strings.Contains(string(b), inlinePass) || strings.Contains(string(b), rotatedBridgePass) {
				t.Fatalf("plaintext secret leaked in event %s: %s", ev.Event, string(b))
			}
		default:
			return
		}
	}
}

func TestAgentSessionRenameHTTPBridgeRoutes(t *testing.T) {
	paths, err := config.ResolveHomePathsAt(t.TempDir())
	if err != nil {
		t.Fatalf("ResolveHomePathsAt: %v", err)
	}
	deps, err := NewDeps(paths)
	if err != nil {
		t.Fatalf("NewDeps: %v", err)
	}
	defer deps.Close()

	handler := newAuthTestHandler(deps, nil)
	evCh, unsub := deps.SubscribeEvents()
	defer unsub()

	sess, err := deps.AgentSvc.CreateSession(agent.CreateSessionInput{Title: "hi"})
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}

	// 1. POST /api/rpc/AgentService.RenameSession
	rpcBody, _ := json.Marshal(map[string]string{"sessionId": sess.ID, "title": "RPC Renamed Chat"})
	rpcReq := httptest.NewRequest(http.MethodPost, "/api/rpc/AgentService.RenameSession", bytes.NewReader(rpcBody))
	rpcRec := httptest.NewRecorder()
	handler.ServeHTTP(rpcRec, rpcReq)
	if rpcRec.Code != http.StatusOK {
		t.Fatalf("RPC RenameSession HTTP %d: %s", rpcRec.Code, rpcRec.Body.String())
	}
	var rpcOut struct {
		Result agent.SessionDTO `json:"result"`
	}
	if err := json.Unmarshal(rpcRec.Body.Bytes(), &rpcOut); err != nil || rpcOut.Result.Title != "RPC Renamed Chat" {
		t.Fatalf("unexpected RPC RenameSession response: %s (%v)", rpcRec.Body.String(), err)
	}

	sanitizedBody, _ := json.Marshal(map[string]string{"sessionId": sess.ID, "title": "REST\nRenamed\tChat"})
	sanitizedReq := httptest.NewRequest(http.MethodPost, "/api/rpc/AgentService.RenameSession", bytes.NewReader(sanitizedBody))
	sanitizedRec := httptest.NewRecorder()
	handler.ServeHTTP(sanitizedRec, sanitizedReq)
	if sanitizedRec.Code != http.StatusOK {
		t.Fatalf("RPC rename HTTP %d: %s", sanitizedRec.Code, sanitizedRec.Body.String())
	}
	var sanitizedOut struct {
		Result agent.SessionDTO `json:"result"`
	}
	if err := json.Unmarshal(sanitizedRec.Body.Bytes(), &sanitizedOut); err != nil || sanitizedOut.Result.Title != "REST Renamed Chat" {
		t.Fatalf("unexpected RPC rename response: %s (%v)", sanitizedRec.Body.String(), err)
	}

	badReq := httptest.NewRequest(http.MethodPost, "/api/rpc/AgentService.RenameSession", bytes.NewReader([]byte(`{"sessionId":"`+sess.ID+`","title":"   "}`)))
	badRec := httptest.NewRecorder()
	handler.ServeHTTP(badRec, badReq)
	if badRec.Code != http.StatusBadRequest {
		t.Fatalf("expected HTTP 400 on empty title, got %d: %s", badRec.Code, badRec.Body.String())
	}

	missReq := httptest.NewRequest(http.MethodPost, "/api/rpc/AgentService.RenameSession", bytes.NewReader([]byte(`{"sessionId":"sess_missing","title":"Ok"}`)))
	missRec := httptest.NewRecorder()
	handler.ServeHTTP(missRec, missReq)
	if missRec.Code != http.StatusNotFound {
		t.Fatalf("expected HTTP 404 on unknown session, got %d: %s", missRec.Code, missRec.Body.String())
	}

	// 4. Verify agent:session_updated event delivered on event bus
	foundUpdated := false
	timeout := time.After(2 * time.Second)
	for !foundUpdated {
		select {
		case ev := <-evCh:
			if ev.Event == "agent:session_updated" {
				b, _ := json.Marshal(ev.Data)
				var payload agent.SessionUpdatedEvent
				_ = json.Unmarshal(b, &payload)
				if payload.SessionID == sess.ID && payload.Title == "REST Renamed Chat" && payload.Source == "user" {
					foundUpdated = true
				}
			}
		case <-timeout:
			t.Fatalf("timed out waiting for agent:session_updated event")
		}
	}
}

func TestSettingsServiceConnectorsCRUDHTTPBridge(t *testing.T) {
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

	handler := newAuthTestHandler(deps, nil)
	const connAPIKey = "conn_live_secret_88776655"

	// 1. SSRF guard rejects private IP connector creation via HTTP RPC (403)
	badBody, _ := json.Marshal(UpsertConnectorInput{
		Name:         "Local Bad",
		BaseURL:      "http://127.0.0.1:9999/v1",
		AllowedHosts: []string{"127.0.0.1:9999"},
		Secret:       connAPIKey,
		Enabled:      true,
	})
	badReq := httptest.NewRequest(http.MethodPost, "/api/rpc/SettingsService.UpsertConnector", bytes.NewReader(badBody))
	badRec := httptest.NewRecorder()
	handler.ServeHTTP(badRec, badReq)
	if badRec.Code != http.StatusForbidden {
		t.Fatalf("expected HTTP 403 for loopback connector, got %d: %s", badRec.Code, badRec.Body.String())
	}

	// 2. UpsertConnector stores secret in Vault as vault://connector/<id> and never returns plaintext
	upBody, _ := json.Marshal(UpsertConnectorInput{
		ID:              "narwhal-cloud",
		Name:            "Narwhal Cloud",
		BaseURL:         "https://api.narwhal.example/v2",
		AllowedHosts:    []string{"api.narwhal.example"},
		AuthType:        "bearer",
		AuthDescription: "Bearer token",
		SecretMode:      "new",
		Secret:          connAPIKey,
		SecretPaths:     []string{"credentials.password"},
		Enabled:         true,
	})
	upReq := httptest.NewRequest(http.MethodPost, "/api/rpc/SettingsService.UpsertConnector", bytes.NewReader(upBody))
	upRec := httptest.NewRecorder()
	handler.ServeHTTP(upRec, upReq)
	if upRec.Code != http.StatusOK {
		t.Fatalf("UpsertConnector HTTP %d: %s", upRec.Code, upRec.Body.String())
	}
	if strings.Contains(upRec.Body.String(), connAPIKey) {
		t.Fatalf("UpsertConnector HTTP response leaked plaintext API key: %s", upRec.Body.String())
	}
	var upOut struct {
		Result config.ConnectorConfig `json:"result"`
	}
	if err := json.Unmarshal(upRec.Body.Bytes(), &upOut); err != nil || upOut.Result.SecretRef != "vault://connector/narwhal-cloud" {
		t.Fatalf("unexpected UpsertConnector result: %s (%v)", upRec.Body.String(), err)
	}
	dec, _, err := deps.Vault.Resolve(ctx, upOut.Result.SecretRef)
	if err != nil || dec.Secret != connAPIKey {
		t.Fatalf("expected Vault decrypted connector secret %q, got %q (%v)", connAPIKey, dec.Secret, err)
	}

	// 3. ListConnectors & SetConnectorEnabled (built-ins narwhal-cloud/cloudflare/webshare are default-visible)
	listReq := httptest.NewRequest(http.MethodPost, "/api/rpc/SettingsService.ListConnectors", bytes.NewReader([]byte(`{}`)))
	listRec := httptest.NewRecorder()
	handler.ServeHTTP(listRec, listReq)
	if listRec.Code != http.StatusOK {
		t.Fatalf("ListConnectors HTTP %d: %s", listRec.Code, listRec.Body.String())
	}
	var listOut struct {
		Result []config.ConnectorConfig `json:"result"`
	}
	if err := json.Unmarshal(listRec.Body.Bytes(), &listOut); err != nil || len(listOut.Result) != 3 {
		t.Fatalf("unexpected ListConnectors response (expected 3 built-ins): %s (%v)", listRec.Body.String(), err)
	}
	byID := make(map[string]config.ConnectorConfig, len(listOut.Result))
	for _, c := range listOut.Result {
		byID[c.ID] = c
	}
	if !byID["narwhal-cloud"].Enabled || !byID["narwhal-cloud"].Builtin || byID["cloudflare"].Enabled || !byID["cloudflare"].Builtin || byID["webshare"].Enabled || !byID["webshare"].Builtin {
		t.Fatalf("unexpected built-in connector merge states: %+v", byID)
	}

	togReq := httptest.NewRequest(http.MethodPost, "/api/rpc/SettingsService.SetConnectorEnabled", bytes.NewReader([]byte(`{"id":"narwhal-cloud","enabled":false}`)))
	togRec := httptest.NewRecorder()
	handler.ServeHTTP(togRec, togReq)
	if togRec.Code != http.StatusOK {
		t.Fatalf("SetConnectorEnabled HTTP %d: %s", togRec.Code, togRec.Body.String())
	}
	if c, ok := deps.Config.GetConnector("narwhal-cloud"); !ok || c.Enabled {
		t.Fatalf("expected connector disabled after SetConnectorEnabled(false), got %+v", c)
	}

	// 4. DeleteConnector on a built-in connector cleans up its Vault secret & resets it back to unconfigured preset
	delReq := httptest.NewRequest(http.MethodPost, "/api/rpc/SettingsService.DeleteConnector", bytes.NewReader([]byte(`{"id":"narwhal-cloud"}`)))
	delRec := httptest.NewRecorder()
	handler.ServeHTTP(delRec, delReq)
	if delRec.Code != http.StatusOK {
		t.Fatalf("DeleteConnector HTTP %d: %s", delRec.Code, delRec.Body.String())
	}
	afterDel := deps.Settings.ListConnectors()
	if len(afterDel) != 3 {
		t.Fatalf("expected 3 built-in presets to remain visible after resetting built-in narwhal-cloud, got %d", len(afterDel))
	}
	for _, c := range afterDel {
		if c.ID == "narwhal-cloud" && (c.Enabled || c.SecretRef != "" || c.HealthStatus != "unconfigured") {
			t.Fatalf("expected narwhal-cloud reset to unconfigured built-in preset, got %+v", c)
		}
	}
	if _, _, rerr := deps.Vault.Resolve(ctx, "vault://connector/narwhal-cloud"); !errors.Is(rerr, vault.ErrCredentialNotFound) {
		t.Fatalf("expected unused connector Vault secret cleaned up on delete, got %v", rerr)
	}
}
