package agenthttp

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestFixture2ListenersAndMagpieToggle(t *testing.T) {
	srv, err := NewServer()
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}
	defer srv.Close()

	// All 4 listeners must be distinct
	urls := map[string]bool{
		srv.MagpieURL():    true,
		srv.ModelsDevURL(): true,
		srv.OpenAIURL():    true,
		srv.AnthropicURL(): true,
	}
	if len(urls) != 4 {
		t.Fatalf("expected 4 distinct URLs, got %v", urls)
	}

	// Magpie /v1/models responds
	resp, err := http.Get(srv.MagpieURL() + "/v1/models")
	if err != nil {
		t.Fatalf("GET magpie /v1/models: %v", err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200, got %d", resp.StatusCode)
	}

	// Stop Magpie -> connection refused, while OAI & ModelsDev stay healthy
	if err := srv.SetMagpieRunning(false); err != nil {
		t.Fatalf("SetMagpieRunning(false): %v", err)
	}
	if _, err := http.Get(srv.MagpieURL() + "/health"); err == nil {
		t.Fatalf("expected connection refused after Magpie stop")
	}
	if mdResp, err := http.Get(srv.ModelsDevURL()); err != nil {
		t.Fatalf("modelsdev should remain reachable: %v", err)
	} else {
		_ = mdResp.Body.Close()
		if mdResp.StatusCode != http.StatusOK {
			t.Fatalf("modelsdev expected 200, got %d", mdResp.StatusCode)
		}
	}

	// Re-start Magpie on same port
	if err := srv.SetMagpieRunning(true); err != nil {
		t.Fatalf("SetMagpieRunning(true): %v", err)
	}
	resp2, err := http.Get(srv.MagpieURL() + "/health")
	if err != nil {
		t.Fatalf("GET magpie after restart: %v", err)
	}
	_ = resp2.Body.Close()
	if resp2.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 after restart, got %d", resp2.StatusCode)
	}
}

func TestFixture2ModelsDevModesAnd7Providers(t *testing.T) {
	srv, err := NewServer()
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}
	defer srv.Close()

	resp, err := http.Get(srv.ModelsDevURL())
	if err != nil {
		t.Fatalf("GET models.dev: %v", err)
	}
	var cat map[string]ModelsDevProvider
	if err := json.NewDecoder(resp.Body).Decode(&cat); err != nil {
		_ = resp.Body.Close()
		t.Fatalf("decode models.dev: %v", err)
	}
	_ = resp.Body.Close()

	for _, id := range []string{"opencode-go", "ollama-cloud", "openrouter", "openai", "anthropic", "deepseek", "google"} {
		if _, ok := cat[id]; !ok {
			t.Fatalf("missing provider %s in models.dev fixture", id)
		}
	}

	srv.SetModelsDevMode("http500")
	r500, err := http.Get(srv.ModelsDevURL())
	if err != nil {
		t.Fatalf("GET http500: %v", err)
	}
	_ = r500.Body.Close()
	if r500.StatusCode != http.StatusInternalServerError {
		t.Fatalf("expected 500, got %d", r500.StatusCode)
	}

	srv.SetModelsDevMode("malformed_json")
	rmal, err := http.Get(srv.ModelsDevURL())
	if err != nil {
		t.Fatalf("GET malformed: %v", err)
	}
	var tmp any
	decErr := json.NewDecoder(rmal.Body).Decode(&tmp)
	_ = rmal.Body.Close()
	if decErr == nil {
		t.Fatalf("expected JSON decode failure in malformed_json mode")
	}

	srv.SetModelsDevMode("timeout")
	ctx, cancel := context.WithTimeout(context.Background(), 80*time.Millisecond)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, srv.ModelsDevURL(), nil)
	if _, err := http.DefaultClient.Do(req); err == nil {
		t.Fatalf("expected timeout error in timeout mode")
	}
}

func TestFixture2SSEStreamsAndInspectorZeroLeak(t *testing.T) {
	srv, err := NewServer()
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}
	defer srv.Close()

	srv.RegisterSecrets([]SecretRule{
		{Value: "sk-oai-allowed-1234", AllowedTarget: "oai", AllowedHeader: "Authorization"},
		{Value: "sk-anth-allowed-5678", AllowedTarget: "anthropic", AllowedHeader: "x-api-key"},
		{Value: "RootPass!2026", AllowedTarget: "", AllowedHeader: ""},
	})

	srv.SetLLMRules([]LLMRule{
		{
			Target: "oai",
			Action: "stream_script",
			Script: []ScriptStep{
				{Kind: "reasoning", Text: "Checking host facts"},
				{Kind: "tool_call", ToolCallID: "call_1", ToolName: "vps_facts_read", Arguments: `{"hostId":"jp-tokyo-01"}`},
				{Kind: "text", Text: "Done."},
			},
		},
		{
			Target: "anthropic",
			Action: "stream_script",
			Script: []ScriptStep{
				{Kind: "reasoning", Text: "Thinking in Claude"},
				{Kind: "tool_call", ToolCallID: "toolu_1", ToolName: "logs_search", Arguments: `{"query":"timeout"}`},
				{Kind: "text", Text: "Anthropic ready."},
			},
		},
	})

	// OpenAI SSE request with allowed key only in Authorization header
	oaiReq, _ := http.NewRequest(http.MethodPost, srv.OpenAIURL()+"/chat/completions", strings.NewReader(`{"model":"glm-5","stream":true,"messages":[{"role":"user","content":"Check host"}]}`))
	oaiReq.Header.Set("Content-Type", "application/json")
	oaiReq.Header.Set("Authorization", "Bearer sk-oai-allowed-1234")
	oaiResp, err := http.DefaultClient.Do(oaiReq)
	if err != nil {
		t.Fatalf("OAI SSE request: %v", err)
	}
	oaiBody, _ := io.ReadAll(oaiResp.Body)
	_ = oaiResp.Body.Close()
	if !strings.Contains(string(oaiBody), "reasoning_content") || !strings.Contains(string(oaiBody), "vps_facts_read") || !strings.Contains(string(oaiBody), "[DONE]") {
		t.Fatalf("unexpected OAI SSE body: %s", string(oaiBody))
	}

	// Anthropic SSE request with allowed key only in x-api-key header
	anthReq, _ := http.NewRequest(http.MethodPost, srv.AnthropicURL()+"/messages", strings.NewReader(`{"model":"claude-sonnet-4","stream":true,"messages":[{"role":"user","content":"Check logs"}]}`))
	anthReq.Header.Set("Content-Type", "application/json")
	anthReq.Header.Set("x-api-key", "sk-anth-allowed-5678")
	anthReq.Header.Set("anthropic-version", "2023-06-01")
	anthResp, err := http.DefaultClient.Do(anthReq)
	if err != nil {
		t.Fatalf("Anthropic SSE request: %v", err)
	}
	anthBody, _ := io.ReadAll(anthResp.Body)
	_ = anthResp.Body.Close()
	if !strings.Contains(string(anthBody), "thinking_delta") || !strings.Contains(string(anthBody), "input_json_delta") || !strings.Contains(string(anthBody), "message_stop") {
		t.Fatalf("unexpected Anthropic SSE body: %s", string(anthBody))
	}

	if v := srv.AssertNoLeaks(); len(v) != 0 {
		t.Fatalf("expected 0 leaks, got %+v", v)
	}

	// Now inject a body leak and assert Inspector catches it via HTTP control API
	leakReq, _ := http.NewRequest(http.MethodPost, srv.OpenAIURL()+"/chat/completions", bytes.NewBufferString(`{"model":"glm-5","stream":false,"messages":[{"role":"user","content":"RootPass!2026"}]}`))
	leakReq.Header.Set("Content-Type", "application/json")
	leakReq.Header.Set("Authorization", "Bearer sk-oai-allowed-1234")
	leakResp, err := http.DefaultClient.Do(leakReq)
	if err == nil {
		_ = leakResp.Body.Close()
	}

	ctrlResp, err := http.Post(srv.ControlURL()+"/__test__/inspector/assert-no-leaks", "application/json", nil)
	if err != nil {
		t.Fatalf("control assert-no-leaks: %v", err)
	}
	_ = ctrlResp.Body.Close()
	if ctrlResp.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400 when secret leaked in body, got %d", ctrlResp.StatusCode)
	}
}

func TestFixture2UserPromptContainsIgnoresSystemPrompt(t *testing.T) {
	srv, err := NewServer()
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}
	defer srv.Close()

	srv.SetLLMRules([]LLMRule{
		{
			Target:             "oai",
			UserPromptContains: "workflow_secret_needle",
			Action:             "stream_script",
			Script:             []ScriptStep{{Kind: "text", Text: "MATCHED_USER_ONLY"}},
		},
	})

	// System prompt contains the needle, user prompt does NOT -> should NOT match
	req1, _ := http.NewRequest(http.MethodPost, srv.OpenAIURL()+"/chat/completions", strings.NewReader(`{
		"model":"glm-5",
		"stream":false,
		"messages":[
			{"role":"system","content":"system mentions workflow_secret_needle"},
			{"role":"user","content":"hello"}
		]
	}`))
	req1.Header.Set("Content-Type", "application/json")
	resp1, err := http.DefaultClient.Do(req1)
	if err != nil {
		t.Fatalf("req1: %v", err)
	}
	b1, _ := io.ReadAll(resp1.Body)
	_ = resp1.Body.Close()
	if strings.Contains(string(b1), "MATCHED_USER_ONLY") {
		t.Fatalf("expected system prompt NOT to match UserPromptContains: %s", string(b1))
	}

	// User prompt contains the needle -> SHOULD match
	req2, _ := http.NewRequest(http.MethodPost, srv.OpenAIURL()+"/chat/completions", strings.NewReader(`{
		"model":"glm-5",
		"stream":false,
		"messages":[
			{"role":"system","content":"system"},
			{"role":"user","content":"please run workflow_secret_needle"}
		]
	}`))
	req2.Header.Set("Content-Type", "application/json")
	resp2, err := http.DefaultClient.Do(req2)
	if err != nil {
		t.Fatalf("req2: %v", err)
	}
	b2, _ := io.ReadAll(resp2.Body)
	_ = resp2.Body.Close()
	if !strings.Contains(string(b2), "MATCHED_USER_ONLY") {
		t.Fatalf("expected user prompt to match UserPromptContains: %s", string(b2))
	}
}
