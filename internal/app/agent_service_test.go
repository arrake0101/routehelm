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

	handler := NewHTTPHandler(deps, nil)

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

	// 2. Trigger pending HITL -> ShellService.CanQuit() MUST deny quit
	hasToolFalse := false
	httpSrv.SetLLMRules([]agenthttp.LLMRule{
		{
			Target:        "magpie",
			HasToolResult: &hasToolFalse,
			Action:        "stream_script",
			Script: []agenthttp.ScriptStep{
				{Kind: "tool_call", ToolCallID: "c1", ToolName: "ssh_exec", Arguments: `{"hostId":"jp-tokyo-01","command":"sing-box check -c /etc/sing-box/config.json"}`},
			},
		},
	})

	ack, err := deps.AgentSvc.SendMessage(agent.SendMessageInput{
		Prompt:  "Check config",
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

	if q2 := deps.Shell.CanQuit(); !q2.Allowed {
		t.Fatalf("expected CanQuit=true after rejecting HITL, got %+v", q2)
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

	handler := NewHTTPHandler(deps, nil)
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

	if q := deps.Shell.CanQuit(); q.Allowed {
		t.Fatalf("expected CanQuit=false during pending settings_patch HITL, got %+v", q)
	}

	pending, err := deps.AgentSvc.ListPendingHITL()
	if err != nil || len(pending) != 1 || pending[0].DiffCard == nil {
		t.Fatalf("expected 1 pending settings_patch HITL, got %+v (%v)", pending, err)
	}
	if strings.Contains(pending[0].DiffCard.UnifiedDiff, mirrorSecret) || !strings.Contains(pending[0].DiffCard.UnifiedDiff, vault.RedactedPlaceholder) {
		t.Fatalf("expected scrubbed UnifiedDiff, got %q", pending[0].DiffCard.UnifiedDiff)
	}

	// Approve via HTTP RPC -> settings updated & CanQuit unblocked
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
	if q := deps.Shell.CanQuit(); !q.Allowed {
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
	if q := deps.Shell.CanQuit(); !q.Allowed {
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

	handler := NewHTTPHandler(deps, nil)
	patchReqBody, _ := json.Marshal(config.PatchRequest{
		Caller: "user",
		Ops: []config.PatchOp{
			{Path: "updater.channel", Value: "beta"},
			{Path: "updater.mirrorUrl", Value: "https://bot:" + mirrorSecret + "@mirror.example.com/v1"},
			{
				Path: "agent.providers.custom-" + mirrorSecret,
				Value: config.ProviderConfig{
					Kind:     "openai-compat",
					Endpoint: "https://bot:" + mirrorSecret + "@llm.example.com/v1",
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
