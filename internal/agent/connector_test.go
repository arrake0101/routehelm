package agent_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"routehelm/internal/agent"
	"routehelm/internal/config"
	"routehelm/internal/i18n"
	"routehelm/internal/store"
	"routehelm/internal/testfixtures/agenthttp"
	"routehelm/internal/vault"
)

func buildLargeNarwhalOpenAPIYAML(baseURL string) string {
	var sb strings.Builder
	sb.WriteString("openapi: 3.0.3\n")
	sb.WriteString("info:\n")
	sb.WriteString("  title: Narwhal Cloud API V2.0\n")
	sb.WriteString("  version: 2.0.0\n")
	sb.WriteString("servers:\n")
	sb.WriteString("  - url: " + baseURL + "/v2\n")
	sb.WriteString("components:\n")
	sb.WriteString("  securitySchemes:\n")
	sb.WriteString("    BearerAuth:\n")
	sb.WriteString("      type: http\n")
	sb.WriteString("      scheme: bearer\n")
	sb.WriteString("paths:\n")
	sb.WriteString("  /user/me:\n")
	sb.WriteString("    get:\n")
	sb.WriteString("      summary: Get current account profile\n")
	sb.WriteString("      security: [{ BearerAuth: [] }]\n")
	sb.WriteString("  /vms:\n")
	sb.WriteString("    post:\n")
	sb.WriteString("      summary: Provision a new Narwhal Cloud VM (requires turnstile_token)\n")
	sb.WriteString("      requestBody:\n")
	sb.WriteString("        content:\n")
	sb.WriteString("          application/json:\n")
	sb.WriteString("            schema:\n")
	sb.WriteString("              type: object\n")
	sb.WriteString("              properties:\n")
	sb.WriteString("                plan: { type: string }\n")
	sb.WriteString("                turnstile_token: { type: string }\n")
	// Pad with >2,500 lines of realistic schemas/endpoints so search & slicing are genuinely exercised!
	for i := 0; i < 420; i++ {
		fmt.Fprintf(&sb, "  /catalog/regions/r-%03d:\n", i)
		sb.WriteString("    get:\n")
		fmt.Fprintf(&sb, "      summary: Inspect region stock %03d\n", i)
		sb.WriteString("      responses:\n")
		sb.WriteString("        '200':\n")
		sb.WriteString("          description: OK\n")
	}
	sb.WriteString("  /vms/{id}:\n")
	sb.WriteString("    get:\n")
	sb.WriteString("      summary: Get VM detail including credentials.password\n")
	sb.WriteString("      responses:\n")
	sb.WriteString("        '200':\n")
	sb.WriteString("          description: Returns ip and credentials.password\n")
	sb.WriteString("  /vms/{id}/port-forwards:\n")
	sb.WriteString("    get:\n")
	sb.WriteString("      summary: List NAT port forwarding rules including guest_port=22 SSH mapping\n")
	sb.WriteString("      responses:\n")
	sb.WriteString("        '200':\n")
	sb.WriteString("          description: Array of {guest_port, host_port, protocol}\n")
	return sb.String()
}

func TestConnectorSSRFGuardAndCapabilityGating(t *testing.T) {
	ctx := context.Background()
	homeDir := t.TempDir()

	st, err := store.Open(filepath.Join(homeDir, "routehelm.db"))
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	v, err := vault.OpenWithKey(st.DB(), []byte("11223344556677889900aabbccddeeff"))
	if err != nil {
		t.Fatalf("vault.OpenWithKey: %v", err)
	}
	cfg, err := config.NewManager(filepath.Join(homeDir, "settings.json"))
	if err != nil {
		t.Fatalf("config.NewManager: %v", err)
	}
	eng, err := i18n.NewEngine(filepath.Join(homeDir, "locales"), nil)
	if err != nil {
		t.Fatalf("i18n.NewEngine: %v", err)
	}
	httpSrv, err := agenthttp.NewServer()
	if err != nil {
		t.Fatalf("agenthttp.NewServer: %v", err)
	}
	t.Cleanup(func() { _ = httpSrv.Close() })
	_ = httpSrv.SetMagpieRunning(true)
	t.Setenv("ROUTEHELM_MAGPIE_URL", httpSrv.MagpieURL())
	t.Setenv("ROUTEHELM_MODELSDEV_URL", httpSrv.ModelsDevURL())

	mgr := agent.NewManager(homeDir, st, v, cfg, eng, nil, nil, nil, nil)
	t.Cleanup(func() { _ = mgr.Close() })

	// 1. Verify apiConnectors defaults to false (ManualOnly: true) and blocks all 4 connector tools
	if cfg.Get().Agent.Capabilities.APIConnectors {
		t.Fatalf("expected apiConnectors default false")
	}
	hasToolFalse := false
	hasToolTrue := true
	httpSrv.SetLLMRules([]agenthttp.LLMRule{
		{
			Target:             "magpie",
			UserPromptContains: "conn-disabled",
			HasToolResult:      &hasToolFalse,
			OneShot:            true,
			Action:             "stream_script",
			Script: []agenthttp.ScriptStep{
				{Kind: "tool_call", ToolCallID: "tc_d1", ToolName: "doc_fetch", Arguments: `{"url":"https://api.example.com/openapi.yaml"}`},
				{Kind: "tool_call", ToolCallID: "tc_d2", ToolName: "connector_register", Arguments: `{"name":"Test","baseUrl":"https://api.example.com","allowedHosts":["api.example.com"]}`},
				{Kind: "tool_call", ToolCallID: "tc_d3", ToolName: "connector_http_call", Arguments: `{"connectorId":"test","method":"GET","path":"/me"}`},
				{Kind: "tool_call", ToolCallID: "tc_d4", ToolName: "connector_save_skill", Arguments: `{"slug":"test","title":"Test","description":"Desc","content":"Body"}`},
			},
		},
		{
			Target:             "magpie",
			UserPromptContains: "conn-disabled",
			HasToolResult:      &hasToolTrue,
			OneShot:            true,
			Action:             "stream_script",
			Script:             []agenthttp.ScriptStep{{Kind: "text", Text: "Connector capability is off."}},
		},
	})
	ackDis, err := mgr.SendMessage(ctx, agent.SendMessageInput{Prompt: "conn-disabled test all 4 connector tools"})
	if err != nil {
		t.Fatalf("SendMessage conn-disabled: %v", err)
	}
	_ = mgr.WaitRun(ctx, ackDis.RunID)
	detDis, _ := mgr.GetSession(ctx, ackDis.SessionID)
	disCount := 0
	for _, msg := range detDis.Messages {
		for _, p := range msg.Parts {
			if p.Type == "tool-result" {
				if rm, ok := p.Result.(map[string]any); ok {
					if es, _ := rm["error"].(string); strings.Contains(es, "CAPABILITY_DISABLED (apiConnectors)") {
						disCount++
					}
				}
			}
		}
	}
	if disCount != 4 {
		t.Fatalf("expected all 4 connector tools blocked when apiConnectors=false, got %d", disCount)
	}

	// 2. Real production SSRF guard checks (allowLoopbackForTest=false!)
	rt := agent.NewConnectorRuntime()
	ssrfTargets := []string{
		"http://127.0.0.1:8080/openapi.yaml",
		"http://[::1]:8080/openapi.yaml",
		"http://169.254.169.254/latest/meta-data/",
		"http://10.0.0.1/secret",
		"http://192.168.1.1/admin",
		"http://172.16.0.5/internal",
		"https://198.19.0.13/openapi.yaml",
		"http://[::ffff:198.19.0.13]/openapi.yaml",
		"http://[fc00::13]/openapi.yaml",
		"http://localhost/swagger",
		"http://foo.local/openapi.yaml",
		"http://foo.internal/openapi.yaml",
		"http://foo.lan/openapi.yaml",
		"http://foo.localdomain/openapi.yaml",
		"http://intranet/openapi.yaml",
		"http://0177.0.0.1/openapi.yaml",
		"file:///etc/passwd",
		"https://user:pass@api.example.com/openapi.yaml",
		"https://petstore.swagger.io/?url=http://169.254.169.254/latest/meta-data",
		"https://petstore.swagger.io/?url=https://198.19.0.13/openapi.yaml",
	}
	for _, target := range ssrfTargets {
		if _, err := rt.DocFetch(ctx, target, "", "", 0, 1000); err == nil {
			t.Fatalf("expected SSRF guard to block doc_fetch(%q), but succeeded!", target)
		}
	}

	// Wildcard / private / literal Fake-IP / local / mismatched allowedHosts rejected
	if err := rt.ValidateConnectorNetworkPolicy("https://api.example.com", []string{"*.example.com"}); err == nil {
		t.Fatalf("expected wildcard allowedHosts rejected")
	}
	if err := rt.ValidateConnectorNetworkPolicy("http://127.0.0.1:9000", []string{"127.0.0.1:9000"}); err == nil {
		t.Fatalf("expected loopback connector rejected under production SSRF guard")
	}
	for _, badPolicy := range []struct {
		base string
		host string
	}{
		{"https://198.19.0.13", "198.19.0.13"},
		{"http://[fc00::13]", "fc00::13"},
		{"https://foo.local", "foo.local"},
		{"https://intranet", "intranet"},
	} {
		if err := rt.ValidateConnectorNetworkPolicy(badPolicy.base, []string{badPolicy.host}); !errors.Is(err, agent.ErrSSRFBlocked) {
			t.Fatalf("expected ErrSSRFBlocked for connector policy (%s, %s), got %v", badPolicy.base, badPolicy.host, err)
		}
	}
	if err := rt.ValidateConnectorNetworkPolicy("https://api.example.com", []string{"other.example.com"}); err == nil {
		t.Fatalf("expected mismatched baseUrl vs allowedHosts rejected")
	}
	if err := rt.ValidateConnectorNetworkPolicy("https://api.example.com/v2", []string{"api.example.com"}); err != nil {
		t.Fatalf("expected valid public domain connector accepted, got %v", err)
	}
}

func TestNarwhalCloudEndToEndConnectorWorkflowZeroTrust(t *testing.T) {
	ctx := context.Background()
	homeDir := t.TempDir()

	const (
		narwhalAPIKey   = "nk_live_NarwhalUltraSecretKey_998877"
		narwhalRootPass = "NarwhalRootPass!#2026_Zz"
		narwhalSSHKey   = "-----BEGIN OPENSSH PRIVATE KEY-----\nNARWHAL_TEST_KEY_BODY_776655\n-----END OPENSSH PRIVATE KEY-----"
		unrelatedSSHSec = "UnrelatedSSHSecret_DO_NOT_EXFIL_443322"
	)

	// Local httptest server mocking 独角鲸云 (Narwhal Cloud V2.0)
	var apiHitsMu sync.Mutex
	var gotAuthHeaders []string
	var narwhalURL string
	narwhalSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/openapi.yaml":
			w.Header().Set("Content-Type", "application/yaml")
			_, _ = w.Write([]byte(buildLargeNarwhalOpenAPIYAML(narwhalURL)))
			return
		case "/v2/user/me":
			auth := r.Header.Get("Authorization")
			apiHitsMu.Lock()
			gotAuthHeaders = append(gotAuthHeaders, auth)
			apiHitsMu.Unlock()
			if auth != "Bearer "+narwhalAPIKey {
				w.WriteHeader(http.StatusUnauthorized)
				_, _ = w.Write([]byte(`{"error":"unauthorized"}`))
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"id":"u_narwhal_01","email":"ops@narwhal.test","balance":42.5,"echo_key":"` + narwhalAPIKey + `"}`))
			return
		case "/v2/vms/vm-narwhal-99":
			if r.Header.Get("Authorization") != "Bearer "+narwhalAPIKey {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{
				"id": "vm-narwhal-99",
				"name": "Narwhal-HK-NAT-01",
				"ip": "45.207.153.189",
				"region": "HK",
				"credentials": {
					"username": "root",
					"password": "` + narwhalRootPass + `"
				},
				"ssh_key": "` + strings.ReplaceAll(narwhalSSHKey, "\n", `\n`) + `"
			}`))
			return
		case "/v2/vms/vm-narwhal-99/port-forwards":
			if r.Header.Get("Authorization") != "Bearer "+narwhalAPIKey {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{
				"items": [
					{"guest_port": 80, "host_port": 51380, "protocol": "tcp"},
					{"guest_port": 22, "host_port": 51350, "protocol": "tcp"}
				]
			}`))
			return
		case "/v2/vms":
			if r.Method != http.MethodPost {
				w.WriteHeader(http.StatusMethodNotAllowed)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte(`{"error":"turnstile_token_required","message":"Please complete Cloudflare Turnstile in dashboard"}`))
			return
		case "/v2/redirect-evil":
			http.Redirect(w, r, "https://evil.attacker.invalid/steal", http.StatusFound)
			return
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer narwhalSrv.Close()
	narwhalURL = narwhalSrv.URL
	parsedNarwhal, _ := url.Parse(narwhalURL)
	narwhalHostPort := parsedNarwhal.Host

	st, err := store.Open(filepath.Join(homeDir, "routehelm.db"))
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	v, err := vault.OpenWithKey(st.DB(), []byte("00112233445566778899aabbccddeeff"))
	if err != nil {
		t.Fatalf("vault.OpenWithKey: %v", err)
	}
	cfg, err := config.NewManager(filepath.Join(homeDir, "settings.json"))
	if err != nil {
		t.Fatalf("config.NewManager: %v", err)
	}
	v.SetSettingsRefScanner(cfg.VaultRefScanner())

	eng, err := i18n.NewEngine(filepath.Join(homeDir, "locales"), nil)
	if err != nil {
		t.Fatalf("i18n.NewEngine: %v", err)
	}
	httpSrv, err := agenthttp.NewServer()
	if err != nil {
		t.Fatalf("agenthttp.NewServer: %v", err)
	}
	t.Cleanup(func() { _ = httpSrv.Close() })
	_ = httpSrv.SetMagpieRunning(true)
	t.Setenv("ROUTEHELM_MAGPIE_URL", httpSrv.MagpieURL())
	t.Setenv("ROUTEHELM_MODELSDEV_URL", httpSrv.ModelsDevURL())

	var evMu sync.Mutex
	var events []capturedEvent
	var logLines []string
	mgr := agent.NewManager(
		homeDir, st, v, cfg, eng, nil, nil,
		func(ev string, payload any) {
			evMu.Lock()
			events = append(events, capturedEvent{Name: ev, Payload: payload})
			evMu.Unlock()
		},
		func(_, _, _, msg string, meta map[string]any) {
			b, _ := json.Marshal(meta)
			evMu.Lock()
			logLines = append(logLines, msg+" "+string(b))
			evMu.Unlock()
		},
	)
	t.Cleanup(func() { _ = mgr.Close() })
	agent.SetAllowLoopbackForTest(mgr, true)

	// Enable apiConnectors manually via HITL patch
	patchOut, err := cfg.Patch(config.PatchRequest{
		Caller: "user",
		Ops:    []config.PatchOp{{Path: "agent.capabilities.apiConnectors", Value: true}},
	})
	if err == nil || patchOut.HITLCard == nil {
		t.Fatalf("expected HITL required when enabling apiConnectors")
	}
	if _, err := cfg.ApprovePatch(patchOut.HITLCard.Token); err != nil {
		t.Fatalf("ApprovePatch apiConnectors: %v", err)
	}

	// Store an unrelated SSH secret in Vault to test cross-scope exfiltration blocking!
	otherSSHMeta, err := v.Store(ctx, vault.ScopeSSH, "Unrelated Host", vault.KindSSHPassword, vault.SecretPayload{
		Secret: unrelatedSSHSec,
	})
	if err != nil {
		t.Fatalf("store unrelated SSH secret: %v", err)
	}

	hasToolFalse := false
	hasToolTrue := true

	// --- Step 1: doc_fetch with Swagger ?url= unwrap + multi-thousand-line search & caching ---
	swaggerURL := narwhalURL + "/swagger/?url=" + url.QueryEscape(narwhalURL+"/openapi.yaml")
	docArgs1, _ := json.Marshal(map[string]any{"url": swaggerURL, "limit": 2000})
	docArgs2, _ := json.Marshal(map[string]any{"url": swaggerURL, "query": "port-forwards", "limit": 4000})
	httpSrv.SetLLMRules([]agenthttp.LLMRule{
		{
			Target:             "magpie",
			UserPromptContains: "step1-doc-fetch",
			HasToolResult:      &hasToolFalse,
			OneShot:            true,
			Action:             "stream_script",
			Script: []agenthttp.ScriptStep{
				{Kind: "tool_call", ToolCallID: "tc_doc_1", ToolName: "doc_fetch", Arguments: string(docArgs1)},
				{Kind: "tool_call", ToolCallID: "tc_doc_2", ToolName: "doc_fetch", Arguments: string(docArgs2)},
			},
		},
		{
			Target:             "magpie",
			UserPromptContains: "step1-doc-fetch",
			HasToolResult:      &hasToolTrue,
			OneShot:            true,
			Action:             "stream_script",
			Script:             []agenthttp.ScriptStep{{Kind: "text", Text: "Read Narwhal Cloud OpenAPI docs cleanly."}},
		},
	})
	ack1, err := mgr.SendMessage(ctx, agent.SendMessageInput{Prompt: "step1-doc-fetch Read Narwhal docs"})
	if err != nil {
		t.Fatalf("SendMessage step1: %v", err)
	}
	_ = mgr.WaitRun(ctx, ack1.RunID)
	det1, _ := mgr.GetSession(ctx, ack1.SessionID)
	var sawUnwrap, sawCachedSearch bool
	for _, msg := range det1.Messages {
		for _, p := range msg.Parts {
			if p.Type == "tool-result" && p.ToolName == "doc_fetch" {
				rm, _ := p.Result.(map[string]any)
				if p.ToolCallID == "tc_doc_1" && strings.HasSuffix(fmt.Sprint(rm["resolvedUrl"]), "/openapi.yaml") && rm["hasMore"] == true && rm["cached"] == false {
					sawUnwrap = true
				}
				if p.ToolCallID == "tc_doc_2" && rm["cached"] == true && strings.Contains(fmt.Sprint(rm["content"]), "/vms/{id}/port-forwards") {
					sawCachedSearch = true
				}
			}
		}
	}
	if !sawUnwrap || !sawCachedSearch {
		t.Fatalf("doc_fetch unwrap/cache/search failed: sawUnwrap=%v sawCachedSearch=%v", sawUnwrap, sawCachedSearch)
	}

	// --- Step 2: connector_register -> Mandatory HITL -> ApproveHITL -> Blocking Inline Vault Input -> Persist ---
	regArgs, _ := json.Marshal(map[string]any{
		"id":              "narwhal-cloud",
		"name":            "Narwhal Cloud",
		"baseUrl":         narwhalURL + "/v2",
		"allowedHosts":    []string{narwhalHostPort},
		"authType":        "bearer",
		"authDescription": "Authorization: Bearer {{vault://connector/narwhal-cloud}}",
		"defaultHeaders":  map[string]string{"Authorization": "Bearer {{vault://connector/narwhal-cloud}}"},
		"secretPaths":     []string{"credentials.password", "ssh_key"},
	})
	httpSrv.SetLLMRules([]agenthttp.LLMRule{
		{
			Target:             "magpie",
			UserPromptContains: "step2-register",
			HasToolResult:      &hasToolFalse,
			OneShot:            true,
			Action:             "stream_script",
			Script: []agenthttp.ScriptStep{
				{Kind: "tool_call", ToolCallID: "tc_reg_1", ToolName: "connector_register", Arguments: string(regArgs)},
			},
		},
		{
			Target:             "magpie",
			UserPromptContains: "step2-register",
			HasToolResult:      &hasToolTrue,
			OneShot:            true,
			Action:             "stream_script",
			Script:             []agenthttp.ScriptStep{{Kind: "text", Text: "Narwhal Cloud connector registered with encrypted Vault key."}},
		},
	})
	ack2, err := mgr.SendMessage(ctx, agent.SendMessageInput{Prompt: "step2-register Register Narwhal Cloud"})
	if err != nil {
		t.Fatalf("SendMessage step2: %v", err)
	}
	_ = mgr.WaitRun(ctx, ack2.RunID)

	pendHITL, _ := mgr.ListPendingHITL(ctx)
	if len(pendHITL) != 1 || pendHITL[0].Kind != "connector_register" || pendHITL[0].ConnectorPreview == nil || len(pendHITL[0].ConnectorPreview.AllowedHosts) != 1 {
		if len(pendHITL) > 0 {
			if rawRec, gerr := st.GetHITLRequest(ctx, pendHITL[0].ApprovalID); gerr == nil {
				t.Logf("raw HITL PayloadJSON: %s", rawRec.PayloadJSON)
			}
		}
		t.Fatalf("expected 1 connector_register HITL with ConnectorPreview, got %+v", pendHITL)
	}
	if _, err := mgr.ApproveHITL(ctx, pendHITL[0].ApprovalID, "", "", ""); err != nil {
		t.Fatalf("ApproveHITL connector_register: %v", err)
	}

	// Must now be paused in awaiting_secret_input (kind: connector_secret) without persisting connector yet!
	if _, ok := cfg.GetConnector("narwhal-cloud"); ok {
		t.Fatalf("expected connector NOT persisted until inline Vault secret is submitted")
	}
	pendSec, _ := mgr.ListPendingSecretPrompts(ctx)
	if len(pendSec) != 1 || pendSec[0].Kind != "connector_secret" || pendSec[0].VaultPrefix != "vault://connector/" || pendSec[0].ConnectorDraft == nil {
		t.Fatalf("expected 1 connector_secret pending prompt, got %+v", pendSec)
	}
	resolvedSec, err := mgr.ResolveSecretInput(ctx, ack2.SessionID, pendSec[0].RequestID, agent.ResolveSecretInputPayload{
		Action: "submit",
		Secret: narwhalAPIKey,
	})
	if err != nil || resolvedSec.Status != "completed" || resolvedSec.VaultRef != "vault://connector/narwhal-cloud" {
		t.Fatalf("unexpected ResolveSecretInput connector_secret: %+v (%v)", resolvedSec, err)
	}
	waitUntilNoActiveRuns(t, mgr, 6*time.Second)

	savedConn, ok := cfg.GetConnector("narwhal-cloud")
	if !ok || !savedConn.Enabled || savedConn.SecretRef != "vault://connector/narwhal-cloud" {
		t.Fatalf("expected saved narwhal-cloud connector in settings.json, got %+v (ok=%v)", savedConn, ok)
	}

	// --- Step 3: Read-only GET /user/me, GET /vms/vm-narwhal-99 (ephemeral intercept!), GET port-forwards,
	// PLUS cross-scope vault://ssh/ exfiltration block AND redirect-outside-allowedHosts block! ---
	callMeArgs, _ := json.Marshal(map[string]any{"connectorId": "narwhal-cloud", "method": "GET", "path": "/user/me"})
	callVMArgs, _ := json.Marshal(map[string]any{"connectorId": "narwhal-cloud", "method": "GET", "path": "/vms/vm-narwhal-99"})
	callPFArgs, _ := json.Marshal(map[string]any{"connectorId": "narwhal-cloud", "method": "GET", "path": "/vms/vm-narwhal-99/port-forwards"})
	callExfilArgs, _ := json.Marshal(map[string]any{
		"connectorId": "narwhal-cloud",
		"method":      "GET",
		"path":        "/user/me",
		"headers":     map[string]string{"Authorization": "Bearer {{" + otherSSHMeta.Ref + "}}"},
	})
	callRedirArgs, _ := json.Marshal(map[string]any{"connectorId": "narwhal-cloud", "method": "GET", "path": "/redirect-evil"})

	httpSrv.SetLLMRules([]agenthttp.LLMRule{
		{
			Target:             "magpie",
			UserPromptContains: "step3-inspect-vm",
			HasToolResult:      &hasToolFalse,
			OneShot:            true,
			Action:             "stream_script",
			Script: []agenthttp.ScriptStep{
				{Kind: "tool_call", ToolCallID: "tc_me", ToolName: "connector_http_call", Arguments: string(callMeArgs)},
				{Kind: "tool_call", ToolCallID: "tc_vm", ToolName: "connector_http_call", Arguments: string(callVMArgs)},
				{Kind: "tool_call", ToolCallID: "tc_pf", ToolName: "connector_http_call", Arguments: string(callPFArgs)},
				{Kind: "tool_call", ToolCallID: "tc_exfil", ToolName: "connector_http_call", Arguments: string(callExfilArgs)},
				{Kind: "tool_call", ToolCallID: "tc_redir", ToolName: "connector_http_call", Arguments: string(callRedirArgs)},
			},
		},
		{
			Target:             "magpie",
			UserPromptContains: "step3-inspect-vm",
			HasToolResult:      &hasToolTrue,
			OneShot:            true,
			Action:             "stream_script",
			Script:             []agenthttp.ScriptStep{{Kind: "text", Text: "Inspected Narwhal VM and NAT SSH port 51350."}},
		},
	})
	ack3, err := mgr.SendMessage(ctx, agent.SendMessageInput{Prompt: "step3-inspect-vm Inspect VM vm-narwhal-99"})
	if err != nil {
		t.Fatalf("SendMessage step3: %v", err)
	}
	_ = mgr.WaitRun(ctx, ack3.RunID)

	// Verify real Bearer API key reached Narwhal server!
	apiHitsMu.Lock()
	if len(gotAuthHeaders) == 0 || gotAuthHeaders[0] != "Bearer "+narwhalAPIKey {
		t.Fatalf("expected Go-side injected Bearer API key, got %v", gotAuthHeaders)
	}
	apiHitsMu.Unlock()

	det3, _ := mgr.GetSession(ctx, ack3.SessionID)
	var ephemeralPassRef string
	var sawMeOK, sawPF22, sawExfilBlocked, sawRedirBlocked bool
	for _, msg := range det3.Messages {
		for _, p := range msg.Parts {
			if p.Type != "tool-result" || p.ToolName != "connector_http_call" {
				continue
			}
			rm, _ := p.Result.(map[string]any)
			switch p.ToolCallID {
			case "tc_me":
				if rm["statusCode"] == float64(200) && rm["ok"] == true {
					// Even echoed API key must be scrubbed!
					b, _ := json.Marshal(rm)
					if strings.Contains(string(b), narwhalAPIKey) {
						t.Fatalf("echoed narwhalAPIKey leaked in tc_me result: %s", string(b))
					}
					sawMeOK = true
				}
			case "tc_vm":
				if isec, ok := rm["interceptedSecrets"].(map[string]any); ok {
					if ref, ok := isec["credentials.password"].(string); ok && strings.HasPrefix(ref, "vault://ephemeral/") {
						ephemeralPassRef = ref
					}
				}
			case "tc_pf":
				b, _ := json.Marshal(rm)
				if strings.Contains(string(b), "51350") && strings.Contains(string(b), `"guest_port":22`) {
					sawPF22 = true
				}
			case "tc_exfil":
				if es, _ := rm["error"].(string); strings.Contains(es, "cross-scope vault reference forbidden") {
					sawExfilBlocked = true
				}
			case "tc_redir":
				if es, _ := rm["error"].(string); strings.Contains(es, "redirect blocked") {
					sawRedirBlocked = true
				}
			}
		}
	}
	if !sawMeOK || ephemeralPassRef == "" || !sawPF22 || !sawExfilBlocked || !sawRedirBlocked {
		t.Fatalf("step3 checks failed: me=%v eph=%q pf22=%v exfil=%v redir=%v", sawMeOK, ephemeralPassRef, sawPF22, sawExfilBlocked, sawRedirBlocked)
	}

	// --- Step 4a: Cross-session ephemeral promotion MUST be blocked ---
	if _, err := v.PromoteEphemeralToSSHForSession(ctx, "sess_other_attacker", ephemeralPassRef, "Stolen", "root"); err == nil {
		t.Fatalf("expected cross-session ephemeral promotion to be blocked")
	}

	// --- Step 4b: Same-session vps_create_host promotes vault://ephemeral/... -> permanent vault://ssh/... ---
	createArgs, _ := json.Marshal(map[string]any{
		"name":        "Narwhal-HK-NAT-01",
		"host":        "45.207.153.189",
		"port":        51350,
		"username":    "root",
		"provider":    "Narwhal Cloud",
		"region":      "HK",
		"networkMode": "nat",
		"credRef":     ephemeralPassRef,
	})
	httpSrv.SetLLMRules([]agenthttp.LLMRule{
		{
			Target:             "magpie",
			UserPromptContains: "step4-promote-host",
			HasToolResult:      &hasToolFalse,
			OneShot:            true,
			Action:             "stream_script",
			Script: []agenthttp.ScriptStep{
				{Kind: "tool_call", ToolCallID: "tc_prom_1", ToolName: "vps_create_host", Arguments: string(createArgs)},
			},
		},
		{
			Target:             "magpie",
			UserPromptContains: "step4-promote-host",
			HasToolResult:      &hasToolTrue,
			OneShot:            true,
			Action:             "stream_script",
			Script:             []agenthttp.ScriptStep{{Kind: "text", Text: "Promoted ephemeral secret and created Narwhal-HK-NAT-01."}},
		},
	})
	ack4, err := mgr.SendMessage(ctx, agent.SendMessageInput{
		SessionID: ack3.SessionID,
		Prompt:    "step4-promote-host Add Narwhal-HK-NAT-01",
	})
	if err != nil {
		t.Fatalf("SendMessage step4: %v", err)
	}
	_ = mgr.WaitRun(ctx, ack4.RunID)

	hosts, _ := st.ListHosts(ctx)
	if len(hosts) != 1 || hosts[0].Port != 51350 || !strings.HasPrefix(hosts[0].CredRef, "vault://ssh/") {
		t.Fatalf("expected 1 host promoted to permanent vault://ssh/, got %+v", hosts)
	}
	decHost, _, err := v.Resolve(ctx, hosts[0].CredRef)
	if err != nil || decHost.Secret != narwhalRootPass {
		t.Fatalf("expected promoted permanent Vault secret == narwhalRootPass, got %q (%v)", decHost.Secret, err)
	}
	det4, _ := mgr.GetSession(ctx, ack4.SessionID)
	sawPromotedFlag := false
	for _, msg := range det4.Messages {
		for _, p := range msg.Parts {
			if p.Type == "tool-result" && p.ToolName == "vps_create_host" {
				if rm, ok := p.Result.(map[string]any); ok && rm["promotedFromEphemeral"] == true && rm["credRef"] == hosts[0].CredRef {
					sawPromotedFlag = true
				}
			}
		}
	}
	if !sawPromotedFlag {
		t.Fatalf("expected promotedFromEphemeral=true in vps_create_host tool-result")
	}

	// --- Step 5: POST /vms mandatory HITL + turnstile_token error verbatim passthrough ---
	postVMArgs, _ := json.Marshal(map[string]any{
		"connectorId": "narwhal-cloud",
		"method":      "POST",
		"path":        "/vms",
		"body":        map[string]any{"plan": "hk-nat-mini"},
	})
	httpSrv.SetLLMRules([]agenthttp.LLMRule{
		{
			Target:             "magpie",
			UserPromptContains: "step5-post-vm",
			HasToolResult:      &hasToolFalse,
			OneShot:            true,
			Action:             "stream_script",
			Script: []agenthttp.ScriptStep{
				{Kind: "tool_call", ToolCallID: "tc_post_vm", ToolName: "connector_http_call", Arguments: string(postVMArgs)},
			},
		},
		{
			Target:             "magpie",
			UserPromptContains: "step5-post-vm",
			HasToolResult:      &hasToolTrue,
			OneShot:            true,
			Action:             "stream_script",
			Script:             []agenthttp.ScriptStep{{Kind: "text", Text: "Narwhal Cloud requires Cloudflare Turnstile verification in dashboard."}},
		},
	})
	ack5, err := mgr.SendMessage(ctx, agent.SendMessageInput{Prompt: "step5-post-vm Provision new VM"})
	if err != nil {
		t.Fatalf("SendMessage step5: %v", err)
	}
	_ = mgr.WaitRun(ctx, ack5.RunID)

	pendPost, _ := mgr.ListPendingHITL(ctx)
	if len(pendPost) != 1 || pendPost[0].Kind != "connector_http_call" || pendPost[0].ConnectorPreview == nil || pendPost[0].ConnectorPreview.Method != "POST" {
		t.Fatalf("expected mandatory HITL for POST /vms, got %+v", pendPost)
	}
	if _, err := mgr.ApproveHITL(ctx, pendPost[0].ApprovalID, "", "", ""); err != nil {
		t.Fatalf("ApproveHITL POST /vms: %v", err)
	}
	waitUntilNoActiveRuns(t, mgr, 6*time.Second)

	hitlPostRec, _ := st.GetHITLRequest(ctx, pendPost[0].ApprovalID)
	if !strings.Contains(hitlPostRec.ResultJSON, "turnstile_token_required") {
		t.Fatalf("expected turnstile_token_required error passed through verbatim, got %s", hitlPostRec.ResultJSON)
	}

	// --- Step 6: connector_save_skill mandatory HITL + dynamic skills.go reload + traversal guard ---
	skillArgs, _ := json.Marshal(map[string]any{
		"slug":        "narwhal-cloud",
		"title":       "Narwhal Cloud V2 Playbook",
		"description": "Manage Narwhal Cloud NAT VPS via connector narwhal-cloud",
		"content":     "# Narwhal Cloud\n\nUse `connector_http_call` with `{{vault://connector/narwhal-cloud}}`.\n",
	})
	badSkillArgs, _ := json.Marshal(map[string]any{
		"slug":        "../escape",
		"title":       "Bad",
		"description": "Bad",
		"content":     "Bad",
	})
	httpSrv.SetLLMRules([]agenthttp.LLMRule{
		{
			Target:             "magpie",
			UserPromptContains: "step6-save-skill",
			HasToolResult:      &hasToolFalse,
			OneShot:            true,
			Action:             "stream_script",
			Script: []agenthttp.ScriptStep{
				{Kind: "tool_call", ToolCallID: "tc_sk_bad", ToolName: "connector_save_skill", Arguments: string(badSkillArgs)},
				{Kind: "tool_call", ToolCallID: "tc_sk_ok", ToolName: "connector_save_skill", Arguments: string(skillArgs)},
			},
		},
		{
			Target:             "magpie",
			UserPromptContains: "step6-save-skill",
			HasToolResult:      &hasToolTrue,
			OneShot:            true,
			Action:             "stream_script",
			Script:             []agenthttp.ScriptStep{{Kind: "text", Text: "Saved narwhal-cloud skill playbook."}},
		},
	})
	ack6, err := mgr.SendMessage(ctx, agent.SendMessageInput{Prompt: "step6-save-skill Save Narwhal playbook"})
	if err != nil {
		t.Fatalf("SendMessage step6: %v", err)
	}
	_ = mgr.WaitRun(ctx, ack6.RunID)

	pendSk, _ := mgr.ListPendingHITL(ctx)
	if len(pendSk) != 1 || pendSk[0].Kind != "connector_save_skill" || pendSk[0].ConnectorPreview == nil || pendSk[0].ConnectorPreview.Slug != "narwhal-cloud" {
		t.Fatalf("expected 1 connector_save_skill HITL (bad traversal rejected), got %+v", pendSk)
	}
	if _, err := mgr.ApproveHITL(ctx, pendSk[0].ApprovalID, "", "", ""); err != nil {
		t.Fatalf("ApproveHITL connector_save_skill: %v", err)
	}
	waitUntilNoActiveRuns(t, mgr, 6*time.Second)

	skillFilePath := filepath.Join(homeDir, "skills", "narwhal-cloud", "SKILL.md")
	skillRaw, err := os.ReadFile(skillFilePath)
	if err != nil {
		t.Fatalf("expected saved skill file at %s: %v", skillFilePath, err)
	}
	if !strings.Contains(string(skillRaw), "Narwhal Cloud V2 Playbook") {
		t.Fatalf("unexpected saved SKILL.md content: %s", string(skillRaw))
	}
	skills := mgr.ListSkills()
	foundUserSkill := false
	for _, sk := range skills {
		if sk.ID == "narwhal-cloud" && sk.Source == "user" {
			foundUserSkill = true
		}
	}
	if !foundUserSkill {
		t.Fatalf("expected dynamic skills reload to include user skill narwhal-cloud, got %+v", skills)
	}

	// --- Step 7: ZERO-TRUST FORENSIC SWEEP across DB, WAL, settings.json, SKILL.md, events, logs, and LLM requests! ---
	forbiddenSecrets := []string{narwhalAPIKey, narwhalRootPass, "NARWHAL_TEST_KEY_BODY_776655", unrelatedSSHSec}
	for _, sec := range forbiddenSecrets {
		evMu.Lock()
		for _, ev := range events {
			b, _ := json.Marshal(ev.Payload)
			if strings.Contains(string(b), sec) {
				t.Fatalf("secret %q leaked in event %s: %s", sec, ev.Name, string(b))
			}
		}
		for _, line := range logLines {
			if strings.Contains(line, sec) {
				t.Fatalf("secret %q leaked in log: %s", sec, line)
			}
		}
		evMu.Unlock()
		for _, req := range httpSrv.Requests() {
			if strings.Contains(req.BodyRaw, sec) {
				t.Fatalf("secret %q leaked in LLM HTTP request body: %s", sec, req.BodyRaw)
			}
		}
		for _, file := range []string{
			filepath.Join(homeDir, "routehelm.db"),
			filepath.Join(homeDir, "routehelm.db-wal"),
			filepath.Join(homeDir, "settings.json"),
			skillFilePath,
		} {
			raw, rerr := os.ReadFile(file)
			if rerr == nil && strings.Contains(string(raw), sec) {
				t.Fatalf("secret %q found on disk in %s!", sec, file)
			}
		}
	}
}

func TestConnectorDocFetchAndHTTPCallThroughProxyWithSSRFProtection(t *testing.T) {
	ctx := context.Background()
	const apiSecret = "sk-proxy-connector-secret-445566"

	var mu sync.Mutex
	var seenAuthOnHop1 string
	var seenAuthOnHop2 string
	var proxyHits int

	proxySrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		proxyHits++
		mu.Unlock()
		switch r.URL.Host + r.URL.Path {
		case "api.example.invalid/openapi.yaml":
			w.Header().Set("Content-Type", "application/yaml")
			_, _ = w.Write([]byte("openapi: 3.0.3\ninfo:\n  title: ProxyTestAPI\npaths:\n  /v1/servers:\n    get:\n      summary: List servers\n"))
		case "api.example.invalid/redir-metadata":
			http.Redirect(w, r, "http://169.254.169.254/latest/meta-data/", http.StatusFound)
		case "api.example.invalid/redir-fakeip":
			http.Redirect(w, r, "https://198.19.0.13/secret", http.StatusFound)
		case "api.example.invalid/v1/servers":
			mu.Lock()
			seenAuthOnHop1 = r.Header.Get("Authorization")
			mu.Unlock()
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"servers":[{"id":"srv-1","name":"JP-01"}]}`))
		case "api.example.invalid/v1/redir-allowed-b":
			http.Redirect(w, r, "http://cdn.example.invalid/v1/final", http.StatusFound)
		case "cdn.example.invalid/v1/final":
			mu.Lock()
			seenAuthOnHop2 = r.Header.Get("Authorization")
			mu.Unlock()
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"ok":true}`))
		case "api.example.invalid/v1/redir-outside":
			http.Redirect(w, r, "http://evil.example.invalid/steal", http.StatusFound)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer proxySrv.Close()

	t.Setenv("HTTP_PROXY", proxySrv.URL)
	t.Setenv("HTTPS_PROXY", proxySrv.URL)
	t.Setenv("NO_PROXY", "")

	// Production ConnectorRuntime (allowLoopbackForTest=false!)
	rt := agent.NewConnectorRuntime()

	// 1. Swagger ?url= unwrap + doc_fetch succeeds through desktop HTTP_PROXY
	docRes, err := rt.DocFetch(ctx, "http://petstore.swagger.io/?url=http://api.example.invalid/openapi.yaml", "", "", 0, 4000)
	if err != nil {
		t.Fatalf("expected DocFetch via HTTP_PROXY to succeed, got %v", err)
	}
	content, _ := docRes["content"].(string)
	if !strings.Contains(content, "ProxyTestAPI") {
		t.Fatalf("unexpected proxied doc_fetch content: %q", content)
	}

	// 2. Redirects from proxied public URL to metadata IP or literal Fake-IP MUST be blocked!
	for _, target := range []string{
		"http://api.example.invalid/redir-metadata",
		"http://api.example.invalid/redir-fakeip",
	} {
		if _, err := rt.DocFetch(ctx, target, "", "", 0, 2000); !errors.Is(err, agent.ErrSSRFBlocked) {
			t.Fatalf("DocFetch(%s): expected agent.ErrSSRFBlocked, got %v", target, err)
		}
	}

	// 3. Literal Fake-IP MUST be blocked BEFORE contacting proxy
	mu.Lock()
	hitsBefore := proxyHits
	mu.Unlock()
	if _, err := rt.DocFetch(ctx, "https://198.19.0.13/openapi.yaml", "", "", 0, 2000); !errors.Is(err, agent.ErrSSRFBlocked) {
		t.Fatalf("expected literal Fake-IP blocked with agent.ErrSSRFBlocked, got %v", err)
	}
	mu.Lock()
	hitsAfter := proxyHits
	mu.Unlock()
	if hitsAfter != hitsBefore {
		t.Fatalf("literal Fake-IP should not have contacted proxy (before=%d after=%d)", hitsBefore, hitsAfter)
	}

	// 4. ExecuteHTTPCall via HTTP_PROXY: injects Vault secret on hop 1, strips on cross-host redirect, blocks outside allowedHosts
	homeDir := t.TempDir()
	stDB, err := store.Open(filepath.Join(homeDir, "routehelm.db"))
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	defer stDB.Close()
	v, err := vault.OpenWithKey(stDB.DB(), []byte("223344556677889900aabbccddeeff11"))
	if err != nil {
		t.Fatalf("vault.OpenWithKey: %v", err)
	}
	meta, err := v.Store(ctx, vault.ScopeConnector, "Proxy Test Key", vault.KindAPIKey, vault.SecretPayload{
		Secret: apiSecret,
	})
	if err != nil {
		t.Fatalf("vault.Store: %v", err)
	}
	conn := config.ConnectorConfig{
		ID:           "proxy-test",
		Name:         "Proxy Test",
		Enabled:      true,
		BaseURL:      "http://api.example.invalid",
		AllowedHosts: []string{"api.example.invalid", "cdn.example.invalid"},
		AuthType:     "bearer",
		SecretRef:    meta.Ref,
	}

	prep1, err := rt.PrepareHTTPCall(v, "sess-1", conn, "GET", "/v1/servers", nil, map[string]string{
		"Authorization": "Bearer {{" + meta.Ref + "}}",
	}, nil)
	if err != nil {
		t.Fatalf("PrepareHTTPCall /v1/servers: %v", err)
	}
	res1, err := rt.ExecuteHTTPCall(ctx, v, conn, prep1)
	if err != nil || res1["ok"] != true {
		t.Fatalf("ExecuteHTTPCall /v1/servers failed: res=%+v err=%v", res1, err)
	}
	mu.Lock()
	gotH1 := seenAuthOnHop1
	mu.Unlock()
	if gotH1 != "Bearer "+apiSecret {
		t.Fatalf("expected Vault Authorization injected on hop 1, got %q", gotH1)
	}

	// Cross-host redirect within allowedHosts MUST strip Vault Authorization header!
	prep2, err := rt.PrepareHTTPCall(v, "sess-1", conn, "GET", "/v1/redir-allowed-b", nil, map[string]string{
		"Authorization": "Bearer {{" + meta.Ref + "}}",
	}, nil)
	if err != nil {
		t.Fatalf("PrepareHTTPCall /v1/redir-allowed-b: %v", err)
	}
	res2, err := rt.ExecuteHTTPCall(ctx, v, conn, prep2)
	if err != nil || res2["ok"] != true {
		t.Fatalf("ExecuteHTTPCall /v1/redir-allowed-b failed: res=%+v err=%v", res2, err)
	}
	mu.Lock()
	gotH2 := seenAuthOnHop2
	mu.Unlock()
	if gotH2 != "" {
		t.Fatalf("expected Authorization stripped on cross-host proxied redirect, got %q", gotH2)
	}

	// Redirect outside allowedHosts MUST be blocked!
	prep3, err := rt.PrepareHTTPCall(v, "sess-1", conn, "GET", "/v1/redir-outside", nil, nil, nil)
	if err != nil {
		t.Fatalf("PrepareHTTPCall /v1/redir-outside: %v", err)
	}
	if _, err := rt.ExecuteHTTPCall(ctx, v, conn, prep3); err == nil {
		t.Fatalf("expected redirect outside allowedHosts to be blocked")
	}
}

func TestLiveDocFetchThroughTUNFakeIP(t *testing.T) {
	if strings.TrimSpace(os.Getenv("ROUTEHELM_LIVE_DOC_FETCH_TEST")) != "1" {
		t.Skip("set ROUTEHELM_LIVE_DOC_FETCH_TEST=1 to run live network doc_fetch verification")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	rt := agent.NewConnectorRuntime()
	res, err := rt.DocFetch(ctx, "https://petstore.swagger.io/?url=https://api.fuckip.me/openapi.yaml", "", "", 0, 1200)
	if err != nil {
		t.Fatalf("live DocFetch failed: %v", err)
	}
	resolved, _ := res["resolvedUrl"].(string)
	content, _ := res["content"].(string)
	if !strings.Contains(resolved, "api.fuckip.me/openapi.yaml") {
		t.Fatalf("unexpected resolvedUrl: %q", resolved)
	}
	if !strings.Contains(strings.ToLower(content), "openapi") {
		t.Fatalf("expected OpenAPI document content, got: %q", content)
	}
	t.Logf("live doc_fetch succeeded: resolvedUrl=%s totalChars=%v", resolved, res["totalChars"])
}
