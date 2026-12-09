package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"routehelm/internal/config"
	"routehelm/internal/vault"
)

type wave28StubSSHPort struct{}

func (wave28StubSSHPort) ExecCommand(_ context.Context, hostID, command string, _ ExecBridgeOpts) (ExecBridgeResult, error) {
	return ExecBridgeResult{ExitCode: 0, Stdout: fmt.Sprintf("ok:%s:%s", hostID, command)}, nil
}

func (wave28StubSSHPort) ReadTextPreview(_ context.Context, _, _ string) (SFTPPreviewResult, error) {
	return SFTPPreviewResult{}, nil
}

func (wave28StubSSHPort) SaveTextFile(_ context.Context, _, _, _ string, _ bool) (SFTPSaveResult, error) {
	return SFTPSaveResult{}, nil
}

func (wave28StubSSHPort) RunProbe(_ context.Context, _ string) (any, error) {
	return map[string]any{"ok": true}, nil
}

func attachWave28StubSSH(mgr *Manager) {
	stub := wave28StubSSHPort{}
	mgr.sshPort = stub
	if mgr.caps != nil {
		mgr.caps.sshPort = stub
	}
}

func patchTestProvider(t *testing.T, cfg *config.Manager, providerID string, pcfg config.ProviderConfig) {
	t.Helper()
	patchOut, err := cfg.Patch(config.PatchRequest{
		Caller: "user",
		Ops: []config.PatchOp{
			{
				Path:  "agent.providers",
				Value: map[string]config.ProviderConfig{providerID: pcfg},
			},
			{Path: "agent.routing.primary", Value: providerID},
		},
	})
	if patchOut.HITLCard != nil {
		if _, aerr := cfg.ApprovePatch(patchOut.HITLCard.Token); aerr != nil {
			t.Fatalf("ApprovePatch: %v", aerr)
		}
		return
	}
	if err != nil {
		t.Fatalf("cfg.Patch: %v", err)
	}
}

func collectStreamEvents(emitted *[]map[string]any, evMu *sync.Mutex) []StreamEvent {
	evMu.Lock()
	defer evMu.Unlock()
	out := make([]StreamEvent, 0, len(*emitted))
	for _, ev := range *emitted {
		if ev["event"] == "agent:stream" {
			if se, ok := ev["data"].(StreamEvent); ok {
				out = append(out, se)
			}
		}
	}
	return out
}

func TestWave28DefaultsAndTimeoutConstants(t *testing.T) {
	if defaultMaxToolRounds != 0 {
		t.Fatalf("expected defaultMaxToolRounds=0 (unlimited DSH mode), got %d", defaultMaxToolRounds)
	}
	if defaultMaxContinuationRounds != 0 {
		t.Fatalf("expected defaultMaxContinuationRounds=0 (unlimited DSH mode), got %d", defaultMaxContinuationRounds)
	}
	if defaultContinuationTimeout != 5*time.Minute {
		t.Fatalf("expected defaultContinuationTimeout=5m, got %s", defaultContinuationTimeout)
	}
	if llmResponseHeaderTimeout != 120*time.Second {
		t.Fatalf("expected llmResponseHeaderTimeout=120s, got %s", llmResponseHeaderTimeout)
	}
	if llmStreamIdleTimeout != 120*time.Second {
		t.Fatalf("expected llmStreamIdleTimeout=120s, got %s", llmStreamIdleTimeout)
	}
	if len(anthropicMaxTokensTiers) != 3 || anthropicMaxTokensTiers[0] != 16384 || anthropicMaxTokensTiers[1] != 8192 || anthropicMaxTokensTiers[2] != 4096 {
		t.Fatalf("unexpected anthropicMaxTokensTiers: %+v", anthropicMaxTokensTiers)
	}
}

func TestWave28AnthropicMaxTokensFallbackAndStopReason(t *testing.T) {
	t.Run("StreamMaxTokens400FallbackAndLengthStopReason", func(t *testing.T) {
		mgr, _, v, cfg, _, _, _, _, emitted, evMu := newWave21TestHarness(t)
		ctx := context.Background()

		var reqMu sync.Mutex
		var triedMaxTokens []int

		anthSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			raw, _ := io.ReadAll(r.Body)
			var parsed struct {
				MaxTokens int `json:"max_tokens"`
			}
			_ = json.Unmarshal(raw, &parsed)
			reqMu.Lock()
			triedMaxTokens = append(triedMaxTokens, parsed.MaxTokens)
			reqMu.Unlock()

			if parsed.MaxTokens > 4096 {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusBadRequest)
				fmt.Fprintf(w, `{"type":"error","error":{"type":"invalid_request_error","message":"max_tokens: %d > 4096, which is the maximum allowed number of output tokens for this model"}}`, parsed.MaxTokens)
				return
			}
			w.Header().Set("Content-Type", "text/event-stream")
			flusher, _ := w.(http.Flusher)
			fmt.Fprint(w, "event: message_start\ndata: {\"type\":\"message_start\",\"message\":{\"model\":\"claude-3-haiku\",\"usage\":{\"input_tokens\":80,\"output_tokens\":2}}}\n\n")
			fmt.Fprint(w, "event: content_block_delta\ndata: {\"type\":\"content_block_delta\",\"index\":0,\"delta\":{\"type\":\"text_delta\",\"text\":\"Partial long response cut by token cap\"}}\n\n")
			fmt.Fprint(w, "event: message_delta\ndata: {\"type\":\"message_delta\",\"delta\":{\"stop_reason\":\"max_tokens\"},\"usage\":{\"output_tokens\":4096}}\n\n")
			fmt.Fprint(w, "event: message_stop\ndata: {\"type\":\"message_stop\"}\n\n")
			if flusher != nil {
				flusher.Flush()
			}
		}))
		defer anthSrv.Close()

		keyMeta, err := v.Store(ctx, vault.ScopeProviders, "anth-w28", vault.KindLLMAPIKey, vault.SecretPayload{Secret: "sk-ant-wave28-key"})
		if err != nil {
			t.Fatalf("v.Store: %v", err)
		}
		patchTestProvider(t, cfg, "anth-w28", config.ProviderConfig{
			Kind:      "anthropic-compat",
			Endpoint:  anthSrv.URL + "/v1/messages",
			SecretRef: keyMeta.Ref,
			Enabled:   true,
			Priority:  1,
			Models:    []string{"claude-3-haiku"},
		})

		ack, err := mgr.SendMessage(ctx, SendMessageInput{Prompt: "Generate full audit"})
		if err != nil {
			t.Fatalf("SendMessage: %v", err)
		}
		if err := mgr.WaitRun(ctx, ack.RunID); err != nil {
			t.Fatalf("WaitRun: %v", err)
		}

		reqMu.Lock()
		gotTiers := append([]int(nil), triedMaxTokens...)
		reqMu.Unlock()
		if len(gotTiers) != 3 || gotTiers[0] != 16384 || gotTiers[1] != 8192 || gotTiers[2] != 4096 {
			t.Fatalf("expected Anthropic max_tokens fallback sequence [16384 8192 4096], got %v", gotTiers)
		}

		var finishEv *StreamEvent
		for _, se := range collectStreamEvents(emitted, evMu) {
			if se.RunID == ack.RunID && se.EventType == "finish" {
				cp := se
				finishEv = &cp
			}
		}
		if finishEv == nil {
			t.Fatalf("expected finish StreamEvent for run %s", ack.RunID)
		}
		if finishEv.StopReason != "length" || !finishEv.Truncated {
			t.Fatalf("expected finish StopReason=length Truncated=true, got %+v", *finishEv)
		}
	})

	t.Run("NonStreamAnthropicJSONStopReason", func(t *testing.T) {
		anthSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"model":"claude-sonnet-4","stop_reason":"max_tokens","content":[{"type":"text","text":"truncated json reply"}],"usage":{"input_tokens":50,"output_tokens":4096}}`))
		}))
		defer anthSrv.Close()

		llm := NewLLMClient(nil)
		cfg := config.DefaultSettings()
		cfg.Agent.Providers = map[string]config.ProviderConfig{
			"anth-json": {Kind: "anthropic-compat", Endpoint: anthSrv.URL + "/v1/messages", Enabled: true, Priority: 1, Models: []string{"claude-sonnet-4"}},
		}
		cfg.Agent.Routing.Primary = "anth-json"

		res, err := llm.StreamWithFailover(context.Background(), cfg, "anth-json", "claude-sonnet-4", "chat", []LLMMessage{{Role: "user", Content: "hi"}}, nil, nil, nil)
		if err != nil {
			t.Fatalf("StreamWithFailover: %v", err)
		}
		if res.StopReason != "length" {
			t.Fatalf("expected normalized StopReason=length for Anthropic non-stream JSON, got %q", res.StopReason)
		}
	})
}

func TestWave28OpenAIStopReasonLengthAndProxyEOFWithoutDone(t *testing.T) {
	t.Run("ProxyCleanEOFWithoutDoneSucceedsWithValidText", func(t *testing.T) {
		oaiSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "text/event-stream")
			// Proxy streams valid text and closes cleanly WITHOUT `finish_reason` or `data: [DONE]`
			_, _ = w.Write([]byte("data: {\"model\":\"gpt-4o\",\"choices\":[{\"delta\":{\"content\":\"Clean proxy answer without DONE\"}}]}\n\n"))
		}))
		defer oaiSrv.Close()

		llm := NewLLMClient(nil)
		cfg := config.DefaultSettings()
		cfg.Agent.Providers = map[string]config.ProviderConfig{
			"proxy-oai": {Kind: "openai-compat", Endpoint: oaiSrv.URL + "/v1", Enabled: true, Priority: 1, Models: []string{"gpt-4o"}},
		}
		cfg.Agent.Routing.Primary = "proxy-oai"

		res, err := llm.StreamWithFailover(context.Background(), cfg, "proxy-oai", "gpt-4o", "chat", []LLMMessage{{Role: "user", Content: "ping"}}, nil, nil, nil)
		if err != nil {
			t.Fatalf("expected clean proxy EOF with valid text to succeed, got err: %v", err)
		}
		if res.Text != "Clean proxy answer without DONE" || res.StopReason != "stop" {
			t.Fatalf("unexpected proxy result: %+v", res)
		}
	})

	t.Run("ProxyBrokenToolJSONWithoutDoneStillErrors", func(t *testing.T) {
		oaiSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = w.Write([]byte("data: {\"model\":\"gpt-4o\",\"choices\":[{\"delta\":{\"tool_calls\":[{\"index\":0,\"id\":\"call_1\",\"function\":{\"name\":\"vps_facts_read\",\"arguments\":\"{\\\"hostId\\\":\\\"jp-\"}}]}}]}\n\n"))
		}))
		defer oaiSrv.Close()

		llm := NewLLMClient(nil)
		cfg := config.DefaultSettings()
		cfg.Agent.Providers = map[string]config.ProviderConfig{
			"broken-oai": {Kind: "openai-compat", Endpoint: oaiSrv.URL + "/v1", Enabled: true, Priority: 1, Models: []string{"gpt-4o"}},
		}
		cfg.Agent.Routing.Primary = "broken-oai"

		_, err := llm.StreamWithFailover(context.Background(), cfg, "broken-oai", "gpt-4o", "chat", []LLMMessage{{Role: "user", Content: "ping"}}, nil, nil, nil)
		if err == nil {
			t.Fatalf("expected truncated malformed tool-call SSE without [DONE] to error")
		}
	})

	t.Run("OpenAIFinishReasonLengthTruncatedToolDoesNotExecuteTool", func(t *testing.T) {
		mgr, _, _, cfg, _, _, _, _, emitted, evMu := newWave21TestHarness(t)
		ctx := context.Background()

		oaiSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = w.Write([]byte("data: {\"model\":\"gpt-4o\",\"choices\":[{\"delta\":{\"content\":\"Starting tool...\"}}]}\n\n"))
			_, _ = w.Write([]byte("data: {\"model\":\"gpt-4o\",\"choices\":[{\"delta\":{\"tool_calls\":[{\"index\":0,\"id\":\"call_trunc\",\"function\":{\"name\":\"vps_facts_read\",\"arguments\":\"{\\\"hostId\\\":\\\"jp-\"}}]},\"finish_reason\":\"length\"}]}\n\n"))
			_, _ = w.Write([]byte("data: [DONE]\n\n"))
		}))
		defer oaiSrv.Close()

		patchTestProvider(t, cfg, "oai-trunc", config.ProviderConfig{
			Kind: "openai-compat", Endpoint: oaiSrv.URL + "/v1", Enabled: true, Priority: 1, Models: []string{"gpt-4o"},
		})

		ack, err := mgr.SendMessage(ctx, SendMessageInput{Prompt: "Check host"})
		if err != nil {
			t.Fatalf("SendMessage: %v", err)
		}
		if err := mgr.WaitRun(ctx, ack.RunID); err != nil {
			t.Fatalf("WaitRun: %v", err)
		}

		var finishEv *StreamEvent
		for _, se := range collectStreamEvents(emitted, evMu) {
			if se.RunID == ack.RunID && se.EventType == "finish" {
				cp := se
				finishEv = &cp
			}
			if se.RunID == ack.RunID && se.EventType == "part" && se.Part != nil && se.Part.Type == "tool-call" {
				t.Fatalf("truncated malformed tool call must NOT be executed when finish_reason=length")
			}
		}
		if finishEv == nil || finishEv.StopReason != "length" || !finishEv.Truncated {
			t.Fatalf("expected finish StopReason=length Truncated=true, got %+v", finishEv)
		}
	})
}

func TestWave28MaxToolRoundsTwentyAndFinalWrapUpCall(t *testing.T) {
	t.Run("Progressing25ToolRoundsCompleteCleanlyInUnlimitedDSHMode", func(t *testing.T) {
		mgr, st, _, cfg, _, _, _, _, emitted, evMu := newWave21TestHarness(t)
		seedWave26AutoTagHosts(t, st)
		ctx := context.Background()

		var reqCount atomic.Int32
		oaiSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			n := reqCount.Add(1)
			w.Header().Set("Content-Type", "text/event-stream")
			if n <= 25 {
				fmt.Fprintf(w, "data: {\"model\":\"gpt-4o\",\"choices\":[{\"delta\":{\"tool_calls\":[{\"index\":0,\"id\":\"call_%d\",\"function\":{\"name\":\"logs_search\",\"arguments\":\"{\\\"query\\\":\\\"step-%d\\\"}\"}}]},\"finish_reason\":\"tool_calls\"}]}\n\n", n, n)
				_, _ = w.Write([]byte("data: [DONE]\n\n"))
				return
			}
			_, _ = w.Write([]byte("data: {\"model\":\"gpt-4o\",\"choices\":[{\"delta\":{\"content\":\"Completed all 25 progressing tool inspections cleanly.\"},\"finish_reason\":\"stop\"}]}\n\n"))
			_, _ = w.Write([]byte("data: [DONE]\n\n"))
		}))
		defer oaiSrv.Close()

		patchTestProvider(t, cfg, "oai-multiround", config.ProviderConfig{
			Kind: "openai-compat", Endpoint: oaiSrv.URL + "/v1", Enabled: true, Priority: 1, Models: []string{"gpt-4o"},
		})

		ack, err := mgr.SendMessage(ctx, SendMessageInput{Prompt: "Run 25 progressing inspections"})
		if err != nil {
			t.Fatalf("SendMessage: %v", err)
		}
		if err := mgr.WaitRun(ctx, ack.RunID); err != nil {
			t.Fatalf("WaitRun: %v", err)
		}

		if got := reqCount.Load(); got != 26 {
			t.Fatalf("expected 26 LLM turns (25 progressing tool rounds + 1 final answer), got %d", got)
		}
		var finishEv *StreamEvent
		for _, se := range collectStreamEvents(emitted, evMu) {
			if se.RunID == ack.RunID && se.EventType == "finish" {
				cp := se
				finishEv = &cp
			}
		}
		if finishEv == nil || finishEv.StopReason != "stop" || finishEv.Truncated {
			t.Fatalf("expected clean StopReason=stop Truncated=false after 25 progressing tool rounds, got %+v", finishEv)
		}
	})

	t.Run("ExhaustedToolRoundsTriggersFinalToolLessWrapUpCall", func(t *testing.T) {
		mgr, st, _, cfg, _, _, _, _, emitted, evMu := newWave21TestHarness(t)
		seedWave26AutoTagHosts(t, st)
		mgr.SetMaxToolRounds(3)
		ctx := context.Background()

		var reqMu sync.Mutex
		var toolCounts []int
		oaiSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			raw, _ := io.ReadAll(r.Body)
			var parsed struct {
				Tools []any `json:"tools"`
			}
			_ = json.Unmarshal(raw, &parsed)
			reqMu.Lock()
			toolCounts = append(toolCounts, len(parsed.Tools))
			idx := len(toolCounts)
			reqMu.Unlock()

			w.Header().Set("Content-Type", "text/event-stream")
			if idx <= 3 {
				fmt.Fprintf(w, "data: {\"model\":\"gpt-4o\",\"choices\":[{\"delta\":{\"tool_calls\":[{\"index\":0,\"id\":\"call_cap_%d\",\"function\":{\"name\":\"vps_facts_read\",\"arguments\":\"{\\\"hostId\\\":\\\"jp-01\\\"}\"}}]},\"finish_reason\":\"tool_calls\"}]}\n\n", idx)
				_, _ = w.Write([]byte("data: [DONE]\n\n"))
				return
			}
			_, _ = w.Write([]byte("data: {\"model\":\"gpt-4o\",\"choices\":[{\"delta\":{\"content\":\"Wrap-up summary after reaching tool limit.\"},\"finish_reason\":\"stop\"}]}\n\n"))
			_, _ = w.Write([]byte("data: [DONE]\n\n"))
		}))
		defer oaiSrv.Close()

		patchTestProvider(t, cfg, "oai-cap", config.ProviderConfig{
			Kind: "openai-compat", Endpoint: oaiSrv.URL + "/v1", Enabled: true, Priority: 1, Models: []string{"gpt-4o"},
		})

		ack, err := mgr.SendMessage(ctx, SendMessageInput{Prompt: "Inspect endlessly"})
		if err != nil {
			t.Fatalf("SendMessage: %v", err)
		}
		if err := mgr.WaitRun(ctx, ack.RunID); err != nil {
			t.Fatalf("WaitRun: %v", err)
		}

		reqMu.Lock()
		gotCounts := append([]int(nil), toolCounts...)
		reqMu.Unlock()
		if len(gotCounts) != 4 {
			t.Fatalf("expected 4 LLM calls (3 tool rounds + 1 tool-less wrap-up), got %d (%v)", len(gotCounts), gotCounts)
		}
		if gotCounts[3] != 0 {
			t.Fatalf("expected final wrap-up call to pass 0 tools, got %d", gotCounts[3])
		}

		detail, err := mgr.GetSession(ctx, ack.SessionID)
		if err != nil {
			t.Fatalf("GetSession: %v", err)
		}
		last := detail.Messages[len(detail.Messages)-1]
		if !strings.Contains(last.PlainText, "Wrap-up summary after reaching tool limit.") {
			t.Fatalf("expected persisted wrap-up summary text, got %q", last.PlainText)
		}

		var finishEv *StreamEvent
		for _, se := range collectStreamEvents(emitted, evMu) {
			if se.RunID == ack.RunID && se.EventType == "finish" {
				cp := se
				finishEv = &cp
			}
		}
		if finishEv == nil || finishEv.StopReason != "max_tool_rounds" || !finishEv.Truncated {
			t.Fatalf("expected finish StopReason=max_tool_rounds Truncated=true, got %+v", finishEv)
		}
	})
}

func TestWave28HITLSecretStopReasonsAndContinuationPartialError(t *testing.T) {
	mgr, st, _, cfg, _, _, _, _, emitted, evMu := newWave21TestHarness(t)
	setCapTest(t, cfg, config.PatchOp{Path: "agent.autonomy", Value: "strict"})
	attachWave28StubSSH(mgr)
	seedWave26AutoTagHosts(t, st)
	ctx := context.Background()

	var reqNum atomic.Int32
	oaiSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		n := reqNum.Add(1)
		w.Header().Set("Content-Type", "text/event-stream")
		switch n {
		case 1:
			// Turn 1 -> triggers HITL approval for write SSH command
			_, _ = w.Write([]byte("data: {\"model\":\"gpt-4o\",\"choices\":[{\"delta\":{\"tool_calls\":[{\"index\":0,\"id\":\"call_hitl\",\"function\":{\"name\":\"ssh_exec\",\"arguments\":\"{\\\"hostId\\\":\\\"jp-01\\\",\\\"command\\\":\\\"systemctl restart nginx\\\"}\"}}]},\"finish_reason\":\"tool_calls\"}]}\n\n"))
			_, _ = w.Write([]byte("data: [DONE]\n\n"))
		case 2:
			// Post-HITL continuation -> streams partial text then emits upstream SSE error!
			_, _ = w.Write([]byte("data: {\"model\":\"gpt-4o\",\"choices\":[{\"delta\":{\"content\":\"Partial continuation progress...\"}}]}\n\n"))
			_, _ = w.Write([]byte("data: {\"error\":{\"message\":\"upstream rate limit mid-stream\",\"type\":\"server_error\"}}\n\n"))
		default:
			// Turn 2 -> triggers vault_request_secret -> awaiting_secret_input
			_, _ = w.Write([]byte("data: {\"model\":\"gpt-4o\",\"choices\":[{\"delta\":{\"tool_calls\":[{\"index\":0,\"id\":\"call_sec\",\"function\":{\"name\":\"vault_request_secret\",\"arguments\":\"{\\\"kind\\\":\\\"api_key\\\",\\\"label\\\":\\\"Demo Token\\\"}\"}}]},\"finish_reason\":\"tool_calls\"}]}\n\n"))
			_, _ = w.Write([]byte("data: [DONE]\n\n"))
		}
	}))
	defer oaiSrv.Close()

	patchTestProvider(t, cfg, "oai-hitl", config.ProviderConfig{
		Kind: "openai-compat", Endpoint: oaiSrv.URL + "/v1", Enabled: true, Priority: 1, Models: []string{"gpt-4o"},
	})

	// 1. HITL pause StopReason = "waiting_hitl"
	ack1, err := mgr.SendMessage(ctx, SendMessageInput{Prompt: "Restart nginx", HostIDs: []string{"jp-01"}})
	if err != nil {
		t.Fatalf("SendMessage 1: %v", err)
	}
	if err := mgr.WaitRun(ctx, ack1.RunID); err != nil {
		t.Fatalf("WaitRun 1: %v", err)
	}
	var hitlFinish *StreamEvent
	for _, se := range collectStreamEvents(emitted, evMu) {
		if se.RunID == ack1.RunID && se.EventType == "finish" {
			cp := se
			hitlFinish = &cp
		}
	}
	if hitlFinish == nil || hitlFinish.StopReason != "waiting_hitl" || hitlFinish.Truncated {
		t.Fatalf("expected waiting_hitl finish event, got %+v", hitlFinish)
	}

	// 2. Approve HITL -> continuation crashes mid-stream after partial text -> MUST emit EventType="error" (NOT "finish")!
	pending, err := mgr.ListPendingHITL(ctx)
	if err != nil || len(pending) == 0 {
		t.Fatalf("ListPendingHITL: %+v (%v)", pending, err)
	}
	if _, err := mgr.ApproveHITL(ctx, pending[0].ApprovalID, "", "", ""); err != nil {
		t.Fatalf("ApproveHITL: %v", err)
	}
	waitCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if err := mgr.WaitAllContinuations(waitCtx); err != nil {
		t.Fatalf("WaitAllContinuations: %v", err)
	}
	sawContError := false
	sawContFinish := false
	for _, se := range collectStreamEvents(emitted, evMu) {
		if strings.HasPrefix(se.RunID, "cont_") {
			if se.EventType == "error" && se.StopReason == "error" && strings.Contains(se.Error, "rate limit") {
				sawContError = true
			}
			if se.EventType == "finish" {
				sawContFinish = true
			}
		}
	}
	if !sawContError || sawContFinish {
		t.Fatalf("expected continuation partial-text crash to emit error (not finish); sawError=%v sawFinish=%v", sawContError, sawContFinish)
	}
	det, err := mgr.GetSession(ctx, ack1.SessionID)
	if err != nil {
		t.Fatalf("GetSession: %v", err)
	}
	last := det.Messages[len(det.Messages)-1]
	if !strings.Contains(last.PlainText, "Partial continuation progress...") {
		t.Fatalf("expected partial continuation text preserved in DB, got %q", last.PlainText)
	}

	// 3. Vault secret pause StopReason = "awaiting_secret_input"
	ack2, err := mgr.SendMessage(ctx, SendMessageInput{SessionID: ack1.SessionID, Prompt: "Ask for API key"})
	if err != nil {
		t.Fatalf("SendMessage 2: %v", err)
	}
	if err := mgr.WaitRun(ctx, ack2.RunID); err != nil {
		t.Fatalf("WaitRun 2: %v", err)
	}
	var secFinish *StreamEvent
	for _, se := range collectStreamEvents(emitted, evMu) {
		if se.RunID == ack2.RunID && se.EventType == "finish" {
			cp := se
			secFinish = &cp
		}
	}
	if secFinish == nil || secFinish.StopReason != "awaiting_secret_input" || secFinish.Truncated {
		t.Fatalf("expected awaiting_secret_input finish event, got %+v", secFinish)
	}
}

func TestWave28AtomicInterruptAndSteerAndActiveRunReAttach(t *testing.T) {
	t.Run("InterruptWithPartialTextPreservesOrderAndReAttachesActiveRunID", func(t *testing.T) {
		mgr, _, _, cfg, _, _, _, _, emitted, evMu := newWave21TestHarness(t)
		ctx := context.Background()

		partialSent := make(chan struct{})
		stopSrv := make(chan struct{})
		var turnNum atomic.Int32

		oaiSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			n := turnNum.Add(1)
			w.Header().Set("Content-Type", "text/event-stream")
			flusher, _ := w.(http.Flusher)
			if n == 1 {
				_, _ = w.Write([]byte("data: {\"model\":\"gpt-4o\",\"choices\":[{\"delta\":{\"content\":\"Halfway through run 1...\"}}]}\n\n"))
				if flusher != nil {
					flusher.Flush()
				}
				close(partialSent)
				select {
				case <-r.Context().Done():
				case <-stopSrv:
				}
				return
			}
			_, _ = w.Write([]byte("data: {\"model\":\"gpt-4o\",\"choices\":[{\"delta\":{\"content\":\"Steered run 2 complete!\"},\"finish_reason\":\"stop\"}]}\n\n"))
			_, _ = w.Write([]byte("data: [DONE]\n\n"))
		}))
		defer func() {
			close(stopSrv)
			oaiSrv.CloseClientConnections()
			oaiSrv.Close()
		}()

		patchTestProvider(t, cfg, "oai-steer", config.ProviderConfig{
			Kind: "openai-compat", Endpoint: oaiSrv.URL + "/v1", Enabled: true, Priority: 1, Models: []string{"gpt-4o"},
		})

		ack1, err := mgr.SendMessage(ctx, SendMessageInput{Prompt: "Long task 1"})
		if err != nil {
			t.Fatalf("SendMessage 1: %v", err)
		}
		select {
		case <-partialSent:
		case <-time.After(3 * time.Second):
			t.Fatalf("timed out waiting for run1 partial delta")
		}
		// Give event loop a brief moment to ingest the streamed delta
		time.Sleep(30 * time.Millisecond)

		// Verify GetSession exposes ActiveRunID while run1 is active!
		midDet, err := mgr.GetSession(ctx, ack1.SessionID)
		if err != nil {
			t.Fatalf("GetSession mid-run: %v", err)
		}
		if midDet.ActiveRunID != ack1.RunID {
			t.Fatalf("expected ActiveRunID=%q while running, got %q", ack1.RunID, midDet.ActiveRunID)
		}

		// Atomic Interrupt-and-Steer!
		ack2, err := mgr.SendMessage(ctx, SendMessageInput{
			SessionID: ack1.SessionID,
			Prompt:    "Change direction now",
			Interrupt: true,
		})
		if err != nil {
			t.Fatalf("SendMessage interrupt: %v", err)
		}
		if ack2.RunID == ack1.RunID {
			t.Fatalf("expected distinct RunID for steered run")
		}
		if err := mgr.WaitRun(ctx, ack2.RunID); err != nil {
			t.Fatalf("WaitRun 2: %v", err)
		}

		// Verify strict transcript order: [user1, partial_assistant1, user2, assistant2]
		finalDet, err := mgr.GetSession(ctx, ack1.SessionID)
		if err != nil {
			t.Fatalf("GetSession final: %v", err)
		}
		if finalDet.ActiveRunID != "" {
			t.Fatalf("expected ActiveRunID empty after completion, got %q", finalDet.ActiveRunID)
		}
		if len(finalDet.Messages) != 4 {
			t.Fatalf("expected 4 ordered messages [user1, partial_asst1, user2, asst2], got %d: %+v", len(finalDet.Messages), finalDet.Messages)
		}
		if finalDet.Messages[0].Role != "user" || finalDet.Messages[0].PlainText != "Long task 1" ||
			finalDet.Messages[1].Role != "assistant" || !strings.Contains(finalDet.Messages[1].PlainText, "Halfway through run 1...") ||
			finalDet.Messages[2].Role != "user" || finalDet.Messages[2].PlainText != "Change direction now" ||
			finalDet.Messages[3].Role != "assistant" || finalDet.Messages[3].PlainText != "Steered run 2 complete!" {
			t.Fatalf("unexpected transcript order/contents: %+v", finalDet.Messages)
		}

		// Verify run1 emitted aborted with StopReason="aborted" and run2 emitted finish with StopReason="stop"
		sawRun1Aborted := false
		sawRun2Finish := false
		for _, se := range collectStreamEvents(emitted, evMu) {
			if se.RunID == ack1.RunID && se.EventType == "aborted" && se.StopReason == "aborted" {
				sawRun1Aborted = true
			}
			if se.RunID == ack2.RunID && se.EventType == "finish" && se.StopReason == "stop" {
				sawRun2Finish = true
			}
		}
		if !sawRun1Aborted || !sawRun2Finish {
			t.Fatalf("expected run1 aborted + run2 finish; sawRun1Aborted=%v sawRun2Finish=%v", sawRun1Aborted, sawRun2Finish)
		}
	})

	t.Run("InterruptBeforeAnyDeltaDeletesBlankAssistantRow", func(t *testing.T) {
		mgr, _, _, cfg, _, _, _, _, _, _ := newWave21TestHarness(t)
		ctx := context.Background()

		reqStarted := make(chan struct{})
		stopSrv := make(chan struct{})
		var turnNum atomic.Int32
		oaiSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			n := turnNum.Add(1)
			if n == 1 {
				close(reqStarted)
				select {
				case <-r.Context().Done():
				case <-stopSrv:
				}
				return
			}
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = w.Write([]byte("data: {\"model\":\"gpt-4o\",\"choices\":[{\"delta\":{\"content\":\"Fresh reply after blank abort\"},\"finish_reason\":\"stop\"}]}\n\n"))
			_, _ = w.Write([]byte("data: [DONE]\n\n"))
		}))
		defer func() {
			close(stopSrv)
			oaiSrv.CloseClientConnections()
			oaiSrv.Close()
		}()

		patchTestProvider(t, cfg, "oai-blank-abort", config.ProviderConfig{
			Kind: "openai-compat", Endpoint: oaiSrv.URL + "/v1", Enabled: true, Priority: 1, Models: []string{"gpt-4o"},
		})

		ack1, err := mgr.SendMessage(ctx, SendMessageInput{Prompt: "Slow thinking turn"})
		if err != nil {
			t.Fatalf("SendMessage 1: %v", err)
		}
		select {
		case <-reqStarted:
		case <-time.After(3 * time.Second):
			t.Fatalf("timed out waiting for run1 HTTP request")
		}

		ack2, err := mgr.SendMessage(ctx, SendMessageInput{
			SessionID: ack1.SessionID,
			Prompt:    "Actually do this instead",
			Interrupt: true,
		})
		if err != nil {
			t.Fatalf("SendMessage interrupt: %v", err)
		}
		if err := mgr.WaitRun(ctx, ack2.RunID); err != nil {
			t.Fatalf("WaitRun 2: %v", err)
		}

		det, err := mgr.GetSession(ctx, ack1.SessionID)
		if err != nil {
			t.Fatalf("GetSession: %v", err)
		}
		// Blank assistant1 row MUST be deleted -> only [user1, user2, assistant2] remain!
		if len(det.Messages) != 3 {
			t.Fatalf("expected blank assistant1 deleted leaving 3 messages, got %d: %+v", len(det.Messages), det.Messages)
		}
		if det.Messages[0].Role != "user" || det.Messages[1].Role != "user" || det.Messages[2].Role != "assistant" || det.Messages[2].PlainText != "Fresh reply after blank abort" {
			t.Fatalf("unexpected messages after blank abort cleanup: %+v", det.Messages)
		}
	})

	t.Run("InterruptCancelsActivePostHITLContinuationAndSemCancelEmitsAborted", func(t *testing.T) {
		mgr, st, _, cfg, _, _, _, _, emitted, evMu := newWave21TestHarness(t)
		setCapTest(t, cfg, config.PatchOp{Path: "agent.autonomy", Value: "strict"})
		attachWave28StubSSH(mgr)
		seedWave26AutoTagHosts(t, st)
		ctx := context.Background()

		contStarted := make(chan struct{})
		stopSrv := make(chan struct{})
		var turnNum atomic.Int32
		oaiSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			n := turnNum.Add(1)
			w.Header().Set("Content-Type", "text/event-stream")
			switch n {
			case 1:
				_, _ = w.Write([]byte("data: {\"model\":\"gpt-4o\",\"choices\":[{\"delta\":{\"tool_calls\":[{\"index\":0,\"id\":\"call_h2\",\"function\":{\"name\":\"ssh_exec\",\"arguments\":\"{\\\"hostId\\\":\\\"jp-01\\\",\\\"command\\\":\\\"systemctl restart nginx\\\"}\"}}]},\"finish_reason\":\"tool_calls\"}]}\n\n"))
				_, _ = w.Write([]byte("data: [DONE]\n\n"))
			case 2:
				// Post-HITL continuation hangs until interrupted
				close(contStarted)
				select {
				case <-r.Context().Done():
				case <-stopSrv:
				}
			case 3:
				// Steered run holds semaphore briefly so we can also test canceling a queued run waiting on acquireSessionRunSem
				flusher, _ := w.(http.Flusher)
				_, _ = w.Write([]byte("data: {\"model\":\"gpt-4o\",\"choices\":[{\"delta\":{\"content\":\"Steered after cont_ abort\"}}]}\n\n"))
				if flusher != nil {
					flusher.Flush()
				}
				select {
				case <-time.After(150 * time.Millisecond):
				case <-r.Context().Done():
					return
				case <-stopSrv:
					return
				}
				_, _ = w.Write([]byte("data: {\"model\":\"gpt-4o\",\"choices\":[{\"delta\":{},\"finish_reason\":\"stop\"}]}\n\n"))
				_, _ = w.Write([]byte("data: [DONE]\n\n"))
			}
		}))
		defer func() {
			close(stopSrv)
			oaiSrv.CloseClientConnections()
			oaiSrv.Close()
		}()

		patchTestProvider(t, cfg, "oai-cont-int", config.ProviderConfig{
			Kind: "openai-compat", Endpoint: oaiSrv.URL + "/v1", Enabled: true, Priority: 1, Models: []string{"gpt-4o"},
		})

		ack1, err := mgr.SendMessage(ctx, SendMessageInput{Prompt: "Restart nginx", HostIDs: []string{"jp-01"}})
		if err != nil {
			t.Fatalf("SendMessage 1: %v", err)
		}
		if err := mgr.WaitRun(ctx, ack1.RunID); err != nil {
			t.Fatalf("WaitRun 1: %v", err)
		}
		pending, err := mgr.ListPendingHITL(ctx)
		if err != nil || len(pending) == 0 {
			t.Fatalf("ListPendingHITL: %+v (%v)", pending, err)
		}
		if _, err := mgr.ApproveHITL(ctx, pending[0].ApprovalID, "", "", ""); err != nil {
			t.Fatalf("ApproveHITL: %v", err)
		}
		select {
		case <-contStarted:
		case <-time.After(3 * time.Second):
			t.Fatalf("timed out waiting for cont_ continuation to start")
		}

		// Verify GetSession reports active cont_* run ID!
		contDet, err := mgr.GetSession(ctx, ack1.SessionID)
		if err != nil {
			t.Fatalf("GetSession during cont_: %v", err)
		}
		if !strings.HasPrefix(contDet.ActiveRunID, "cont_") {
			t.Fatalf("expected ActiveRunID with cont_ prefix, got %q", contDet.ActiveRunID)
		}
		contRunID := contDet.ActiveRunID

		// Interrupt the active cont_* continuation atomically!
		ackSteer, err := mgr.SendMessage(ctx, SendMessageInput{
			SessionID: ack1.SessionID,
			Prompt:    "Cancel continuation and pivot",
			Interrupt: true,
		})
		if err != nil {
			t.Fatalf("SendMessage interrupt cont_: %v", err)
		}

		// Start a non-interrupt run that blocks on acquireSessionRunSem, then StopRun it -> MUST emit aborted!
		ackQueued, err := mgr.SendMessage(ctx, SendMessageInput{
			SessionID: ack1.SessionID,
			Prompt:    "Queued waiting on semaphore",
		})
		if err != nil {
			t.Fatalf("SendMessage queued: %v", err)
		}
		if err := mgr.StopRun(ackQueued.RunID); err != nil {
			t.Fatalf("StopRun queued: %v", err)
		}
		if err := mgr.WaitRun(ctx, ackSteer.RunID); err != nil {
			t.Fatalf("WaitRun steer: %v", err)
		}

		sawContAborted := false
		sawQueuedAborted := false
		for _, se := range collectStreamEvents(emitted, evMu) {
			if se.RunID == contRunID && se.EventType == "aborted" && se.StopReason == "aborted" {
				sawContAborted = true
			}
			if se.RunID == ackQueued.RunID && se.EventType == "aborted" && se.StopReason == "aborted" {
				sawQueuedAborted = true
			}
		}
		if !sawContAborted {
			t.Fatalf("expected active cont_* (%s) to emit aborted event on Interrupt=true", contRunID)
		}
		if !sawQueuedAborted {
			t.Fatalf("expected semaphore-blocked run (%s) to emit aborted event on StopRun", ackQueued.RunID)
		}
	})
}

func TestWave28AdversarialReviewRegressions(t *testing.T) {
	t.Run("AnthropicEmptyProxyEOFWithEndTurnStillRejects", func(t *testing.T) {
		anthSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "text/event-stream")
			// Buggy proxy sends end_turn with zero text/reasoning/tools and drops before message_stop
			_, _ = w.Write([]byte("event: message_start\ndata: {\"type\":\"message_start\",\"message\":{\"model\":\"claude-sonnet-4\",\"usage\":{\"input_tokens\":10}}}\n\n"))
			_, _ = w.Write([]byte("event: message_delta\ndata: {\"type\":\"message_delta\",\"delta\":{\"stop_reason\":\"end_turn\"}}\n\n"))
		}))
		defer anthSrv.Close()

		llm := NewLLMClient(nil)
		cfg := config.DefaultSettings()
		cfg.Agent.Providers = map[string]config.ProviderConfig{
			"anth-empty": {Kind: "anthropic-compat", Endpoint: anthSrv.URL + "/v1/messages", Enabled: true, Priority: 1, Models: []string{"claude-sonnet-4"}},
		}
		cfg.Agent.Routing.Primary = "anth-empty"

		_, err := llm.StreamWithFailover(context.Background(), cfg, "anth-empty", "claude-sonnet-4", "chat", []LLMMessage{{Role: "user", Content: "ping"}}, nil, nil, nil)
		if err == nil {
			t.Fatalf("expected empty Anthropic EOF without message_stop to fail instead of returning blank reply")
		}
	})

	t.Run("ConcurrentBackToBackInterruptTrueZeroDeadlock", func(t *testing.T) {
		mgr, _, _, cfg, _, _, _, _, _, _ := newWave21TestHarness(t)
		ctx := context.Background()

		oaiSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/event-stream")
			flusher, _ := w.(http.Flusher)
			_, _ = w.Write([]byte("data: {\"model\":\"gpt-4o\",\"choices\":[{\"delta\":{\"content\":\"chunk\"}}]}\n\n"))
			if flusher != nil {
				flusher.Flush()
			}
			select {
			case <-r.Context().Done():
				return
			case <-time.After(80 * time.Millisecond):
			}
			_, _ = w.Write([]byte("data: {\"model\":\"gpt-4o\",\"choices\":[{\"delta\":{\"content\":\" done\"},\"finish_reason\":\"stop\"}]}\n\n"))
			_, _ = w.Write([]byte("data: [DONE]\n\n"))
		}))
		defer oaiSrv.Close()

		patchTestProvider(t, cfg, "oai-stress", config.ProviderConfig{
			Kind: "openai-compat", Endpoint: oaiSrv.URL + "/v1", Enabled: true, Priority: 1, Models: []string{"gpt-4o"},
		})

		sess, err := mgr.CreateSession(ctx, CreateSessionInput{Title: "Interrupt Stress"})
		if err != nil {
			t.Fatalf("CreateSession: %v", err)
		}
		var wg sync.WaitGroup
		var ackMu sync.Mutex
		var lastRunID string
		for i := 0; i < 6; i++ {
			i := i
			wg.Add(1)
			go func() {
				defer wg.Done()
				ack, serr := mgr.SendMessage(ctx, SendMessageInput{
					SessionID: sess.ID,
					Prompt:    fmt.Sprintf("Steer burst #%d", i),
					Interrupt: true,
				})
				if serr != nil {
					t.Errorf("burst %d SendMessage(Interrupt:true): %v", i, serr)
					return
				}
				ackMu.Lock()
				lastRunID = ack.RunID
				ackMu.Unlock()
			}()
		}
		wg.Wait()
		if lastRunID != "" {
			if err := mgr.WaitRun(ctx, lastRunID); err != nil {
				t.Fatalf("WaitRun final: %v", err)
			}
		}
		// Ensure all active runs drain cleanly with ActiveRunID == ""
		deadline := time.Now().Add(3 * time.Second)
		for time.Now().Before(deadline) {
			det, gerr := mgr.GetSession(ctx, sess.ID)
			if gerr == nil && det.ActiveRunID == "" {
				break
			}
			time.Sleep(20 * time.Millisecond)
		}
		det, err := mgr.GetSession(ctx, sess.ID)
		if err != nil {
			t.Fatalf("GetSession: %v", err)
		}
		if det.ActiveRunID != "" {
			t.Fatalf("expected ActiveRunID empty after stress drain, got %q", det.ActiveRunID)
		}
	})
}
