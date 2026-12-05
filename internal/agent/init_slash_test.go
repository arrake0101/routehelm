package agent

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"routehelm/internal/config"
	"routehelm/internal/vault"
)

type mockInitStatusPort struct {
	payload any
	err     error
}

func (m *mockInitStatusPort) GetSetupInboxStatus(_ context.Context) (any, error) {
	return m.payload, m.err
}

func TestInitSlashCommandZeroLLMAndSystemInitCheckTool(t *testing.T) {
	mgr, st, v, cfg, _, _, _, _, _, _ := newWave21TestHarness(t)
	ctx := context.Background()

	// Configure a mock LLM server that MUST NEVER be called during `/init`!
	var llmCalls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		llmCalls.Add(1)
		http.Error(w, "LLM must never be invoked for deterministic /init", http.StatusInternalServerError)
	}))
	defer srv.Close()

	_, _ = v.StoreWithRef(ctx, "vault://providers/test-llm", "Test LLM", vault.KindAPIKey, "", vault.SecretPayload{Secret: "sk-test-1234567890"})
	out, err := cfg.Patch(config.PatchRequest{
		Caller: "user",
		Ops: []config.PatchOp{
			{
				Path: "agent.providers",
				Value: map[string]config.ProviderConfig{
					"test-llm": {
						Kind:      "openai-compat",
						Endpoint:  srv.URL + "/v1",
						SecretRef: "vault://providers/test-llm",
						Enabled:   true,
						Priority:  1,
						Models:    []string{"gpt-test"},
					},
				},
			},
			{Path: "agent.routing.primary", Value: "test-llm"},
		},
	})
	if out.HITLCard != nil {
		if _, aerr := cfg.ApprovePatch(out.HITLCard.Token); aerr != nil {
			t.Fatalf("ApprovePatch LLM provider: %v", aerr)
		}
	} else if err != nil {
		t.Fatalf("Patch LLM provider: %v", err)
	}

	sess, err := mgr.CreateSession(ctx, CreateSessionInput{Title: "P2 /init test"})
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}

	// 1. `!llmReady` gate state -> 0 LLM calls, emits system_init_check tool-result with llmReady=false
	mgr.SetInitStatusPort(&mockInitStatusPort{
		payload: map[string]any{
			"llmReady":     false,
			"llmProvider":  "",
			"pendingCount": 0,
			"expiredCount": 0,
			"items":        []any{},
			"probePanel": map[string]any{
				"configured":    false,
				"activeBackend": "none",
				"eligibleHosts": []any{},
				"excludedHosts": []any{},
			},
		},
	})

	ackGate, err := mgr.SendMessage(ctx, SendMessageInput{SessionID: sess.ID, Prompt: "/init"})
	if err != nil {
		t.Fatalf("SendMessage(/init gate): %v", err)
	}
	if err := mgr.WaitRun(ctx, ackGate.RunID); err != nil {
		t.Fatalf("WaitRun(/init gate): %v", err)
	}
	if llmCalls.Load() != 0 {
		t.Fatalf("CRITICAL: deterministic /init invoked LLM %d times", llmCalls.Load())
	}

	msgs, err := st.ListChatMessages(ctx, sess.ID, true)
	if err != nil || len(msgs) < 2 {
		t.Fatalf("ListChatMessages(gate): len=%d err=%v", len(msgs), err)
	}
	last := msgs[len(msgs)-1]
	if !strings.Contains(last.PlainText, "AI 助手") && !strings.Contains(last.PlainText, "AI Assistant") {
		t.Fatalf("expected prerequisite gate message mentioning Settings -> AI Assistant, got: %q", last.PlainText)
	}
	var gateParts []UIMessagePart
	if err := json.Unmarshal([]byte(last.PartsJSON), &gateParts); err != nil {
		t.Fatalf("unmarshal gate parts: %v", err)
	}
	var foundGateCard bool
	for _, p := range gateParts {
		if p.Type == "tool-result" && p.ToolName == "system_init_check" {
			foundGateCard = true
			m, ok := p.Result.(map[string]any)
			if !ok || m["llmReady"] != false {
				t.Fatalf("expected llmReady=false in gate tool-result, got %#v", p.Result)
			}
		}
	}
	if !foundGateCard {
		t.Fatalf("expected system_init_check tool-result part in /init gate response, got parts=%+v", gateParts)
	}

	// 2. `llmReady == true` with `/init cloudflare` -> 0 LLM calls, concise connectors + probe panel ONLY (no kernel/node dump)
	mgr.SetInitStatusPort(&mockInitStatusPort{
		payload: map[string]any{
			"llmReady":     true,
			"llmProvider":  "deepseek",
			"pendingCount": 3,
			"expiredCount": 0,
			"items": []map[string]any{
				{"id": "narwhal-cloud", "name": "独角鲸云", "nameEn": "Narwhal Cloud", "builtin": true, "status": "ready", "accountLabel": "arrake@narwhal"},
				{"id": "cloudflare", "name": "Cloudflare", "nameEn": "Cloudflare", "builtin": true, "status": "unconfigured"},
				{"id": "webshare", "name": "Webshare", "nameEn": "Webshare", "builtin": true, "status": "unconfigured"},
			},
			"probePanel": map[string]any{
				"configured":    false,
				"activeBackend": "none",
				"eligibleHosts": []map[string]any{{"hostId": "pub-1", "name": "154.49.152.2"}},
				"excludedHosts": []map[string]any{{"hostId": "nat-1", "name": "绿云软银"}},
			},
		},
	})

	ackReady, err := mgr.SendMessage(ctx, SendMessageInput{SessionID: sess.ID, Prompt: "/init cloudflare"})
	if err != nil {
		t.Fatalf("SendMessage(/init cloudflare): %v", err)
	}
	if err := mgr.WaitRun(ctx, ackReady.RunID); err != nil {
		t.Fatalf("WaitRun(/init cloudflare): %v", err)
	}
	if llmCalls.Load() != 0 {
		t.Fatalf("CRITICAL: deterministic /init cloudflare invoked LLM %d times", llmCalls.Load())
	}

	msgs, err = st.ListChatMessages(ctx, sess.ID, true)
	if err != nil {
		t.Fatalf("ListChatMessages(ready): %v", err)
	}
	last = msgs[len(msgs)-1]
	if !strings.Contains(last.PlainText, "narwhal-cloud") || !strings.Contains(last.PlainText, "cloudflare") || !strings.Contains(last.PlainText, "webshare") {
		t.Fatalf("expected /init summary to list built-in connectors, got: %q", last.PlainText)
	}
	if strings.Contains(strings.ToLower(last.PlainText), "sing-box") || strings.Contains(strings.ToLower(last.PlainText), "proxy_nodes") {
		t.Fatalf("expected concise /init summary with ZERO kernel/node dumps, got: %q", last.PlainText)
	}

	var readyParts []UIMessagePart
	if err := json.Unmarshal([]byte(last.PartsJSON), &readyParts); err != nil {
		t.Fatalf("unmarshal ready parts: %v", err)
	}
	var foundReadyCard bool
	for _, p := range readyParts {
		if p.Type == "tool-result" && p.ToolName == "system_init_check" {
			foundReadyCard = true
			m, ok := p.Result.(map[string]any)
			if !ok || m["llmReady"] != true || m["focusTarget"] != "cloudflare" {
				t.Fatalf("expected llmReady=true & focusTarget=cloudflare, got %#v", p.Result)
			}
		}
	}
	if !foundReadyCard {
		t.Fatalf("expected system_init_check tool-result part in /init ready response")
	}

	// 3. L0 read-only tool `system_init_check` via ExecuteTool (no HITL)
	outcome, err := mgr.caps.ExecuteTool(ctx, sess.ID, "run-test", nil, LLMToolCall{
		ID:        "tc-init-1",
		Name:      "system_init_check",
		Arguments: `{"target":"webshare"}`,
	})
	if err != nil {
		t.Fatalf("ExecuteTool(system_init_check): %v", err)
	}
	if !outcome.ReadOnly || outcome.PendingHITL != nil {
		t.Fatalf("expected system_init_check to be L0 read-only with no HITL, got %+v", outcome)
	}
	rawJSON, _ := json.Marshal(outcome.Result)
	if !strings.Contains(string(rawJSON), `"focusTarget":"webshare"`) || !strings.Contains(string(rawJSON), `"narwhal-cloud"`) {
		t.Fatalf("unexpected system_init_check tool result: %s", rawJSON)
	}

	// 4. System prompt mentions /init alongside /flow and enforces panel host hard guard
	llmMsgs := mgr.buildLLMMessages(ctx, sess.ID, "zh-CN", nil)
	sys := llmMsgs[0].Content
	if !strings.Contains(sys, "/init") || !strings.Contains(sys, "/flow") || !strings.Contains(sys, "system_init_check") {
		t.Fatalf("expected system prompt to mention /init, /flow, and system_init_check: %s", sys)
	}
	if !strings.Contains(sys, "512MB") || !strings.Contains(sys, "1.5GB") || !strings.Contains(sys, "NAT") {
		t.Fatalf("expected system prompt to include panel host hard guard (NAT / 512MB / 1.5GB): %s", sys)
	}

	// 5. Embedded built-in Playbook Skills (cloudflare, webshare, narwhal-cloud) always load even outside repo cwd
	//    and user <homeDir>/skills/<slug>/SKILL.md overrides built-in cleanly.
	skills := LoadSkillsWithUserDir(t.TempDir())
	skillByID := make(map[string]SkillSOP, len(skills))
	for _, sk := range skills {
		skillByID[sk.ID] = sk
	}
	for _, want := range []string{"cloudflare", "webshare", "narwhal-cloud"} {
		sk, ok := skillByID[want]
		if !ok || sk.Source != "builtin" || strings.TrimSpace(sk.Content) == "" {
			t.Fatalf("expected embedded builtin playbook skill %q, got ok=%v sk=%+v", want, ok, sk)
		}
	}
	overrideHome := t.TempDir()
	if _, serr := SaveUserSkill(overrideHome, "cloudflare", "Custom CF", "User override", "# Custom Cloudflare Override"); serr != nil {
		t.Fatalf("SaveUserSkill: %v", serr)
	}
	overridden := LoadSkillsWithUserDir(overrideHome)
	foundOverride := false
	for _, sk := range overridden {
		if sk.ID == "cloudflare" {
			foundOverride = sk.Source == "user" && strings.Contains(sk.Content, "Custom Cloudflare Override")
		}
	}
	if !foundOverride {
		t.Fatalf("expected user skill override to win over embedded builtin skill")
	}

	// 6. Setup session category (`setup`) + SetupKey injects dedicated setup context system message
	setupSess, err := mgr.CreateSession(ctx, CreateSessionInput{
		Title:    "[配置] Cloudflare",
		Category: "setup",
		SetupKey: "setup:connector:cloudflare",
	})
	if err != nil {
		t.Fatalf("CreateSession(setup): %v", err)
	}
	if setupSess.Category != "setup" || setupSess.SetupKey != "setup:connector:cloudflare" {
		t.Fatalf("unexpected setup session DTO: %+v", setupSess)
	}
	setupLLMMsgs := mgr.buildLLMMessages(ctx, setupSess.ID, "zh-CN", nil)
	if len(setupLLMMsgs) < 2 || setupLLMMsgs[1].Role != "system" || !strings.Contains(setupLLMMsgs[1].Content, "setup:connector:cloudflare") {
		t.Fatalf("expected dedicated setup context system message, got %+v", setupLLMMsgs)
	}
}
