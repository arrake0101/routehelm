package agent_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"routehelm/internal/agent"
	"routehelm/internal/config"
	"routehelm/internal/store"
	"routehelm/internal/testfixtures/agenthttp"
	"routehelm/internal/vault"
)

type countingSSHPort struct {
	execCalls atomic.Int32
	delay     time.Duration
}

func (c *countingSSHPort) ExecCommand(_ context.Context, hostID, command string, _ agent.ExecBridgeOpts) (agent.ExecBridgeResult, error) {
	c.execCalls.Add(1)
	if c.delay > 0 {
		time.Sleep(c.delay)
	}
	return agent.ExecBridgeResult{HostID: hostID, Command: command, ExitCode: 0, Stdout: "ok"}, nil
}

func (c *countingSSHPort) ReadTextPreview(_ context.Context, _, p string) (agent.SFTPPreviewResult, error) {
	return agent.SFTPPreviewResult{Path: p}, nil
}

func (c *countingSSHPort) SaveTextFile(_ context.Context, _, p, _ string, _ bool) (agent.SFTPSaveResult, error) {
	return agent.SFTPSaveResult{Path: p}, nil
}

func (c *countingSSHPort) RunProbe(_ context.Context, _ string) (any, error) {
	return map[string]any{"ok": true}, nil
}

func TestHITLRetryBypassBlockedAndConcurrentDoubleClickClaim(t *testing.T) {
	h := newTestHarness(t)
	ctx := context.Background()

	spySSH := &countingSSHPort{delay: 30 * time.Millisecond}
	mgr := agent.NewManager(h.homeDir, h.st, h.v, h.cfg, nil, spySSH, nil, nil, nil)
	defer mgr.Close()

	sess, err := mgr.CreateSession(ctx, agent.CreateSessionInput{Title: "HITL Guard"})
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}

	payloadJSON, _ := json.Marshal(map[string]any{
		"command": "echo safe",
		"hostIds": []string{"jp-tokyo-01"},
		"mode":    "serial",
		"matrix": []agent.MultiHostHostStatus{
			{HostID: "jp-tokyo-01", HostName: "JP", Status: "pending"},
		},
	})
	rec, err := h.st.UpsertHITLRequest(ctx, h.v, store.AgentHITLRecord{
		ID:          "hitl_bypass_1",
		SessionID:   sess.ID,
		Kind:        "ssh_exec",
		Status:      "pending",
		Summary:     "Pending SSH exec",
		PayloadJSON: string(payloadJSON),
		ExpiresAt:   time.Now().UTC().Add(30 * time.Minute).Format(time.RFC3339),
	})
	if err != nil {
		t.Fatalf("UpsertHITLRequest: %v", err)
	}

	// 1. RetryHost on a PENDING approval MUST fail and execute 0 SSH commands!
	if _, err := mgr.RetryHost(ctx, rec.ID, "jp-tokyo-01"); err == nil {
		t.Fatalf("expected RetryHost on pending approval to fail")
	}
	if spySSH.execCalls.Load() != 0 {
		t.Fatalf("expected 0 SSH executions on rejected pending RetryHost, got %d", spySSH.execCalls.Load())
	}

	// 2. Concurrent double-click ApproveHITL (8 goroutines) MUST execute SSH strictly ONCE!
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, _ = mgr.ApproveHITL(ctx, rec.ID, "", "", "")
		}()
	}
	wg.Wait()
	if got := spySSH.execCalls.Load(); got != 1 {
		t.Fatalf("expected strictly 1 SSH execution across 8 concurrent ApproveHITL calls, got %d", got)
	}

	// 3. Disabling sshExec MUST block RetryHost on the completed approval!
	if out, err := h.cfg.Patch(config.PatchRequest{
		Caller: "user",
		Ops:    []config.PatchOp{{Path: "agent.capabilities.sshExec", Value: false}},
	}); errors.Is(err, config.ErrHITLRequired) && out.HITLCard != nil {
		if _, err2 := h.cfg.Patch(config.PatchRequest{
			Caller:        "user",
			Ops:           []config.PatchOp{{Path: "agent.capabilities.sshExec", Value: false}},
			ApprovalToken: out.HITLCard.Token,
		}); err2 != nil {
			t.Fatalf("confirm disable sshExec: %v", err2)
		}
	} else if err != nil {
		t.Fatalf("disable sshExec: %v", err)
	}
	if _, err := mgr.RetryHost(ctx, rec.ID, "jp-tokyo-01"); !errors.Is(err, agent.ErrCapabilityDisabled) {
		t.Fatalf("expected ErrCapabilityDisabled on RetryHost when sshExec=false, got %v", err)
	}
	if spySSH.execCalls.Load() != 1 {
		t.Fatalf("expected still 1 SSH execution after blocked RetryHost, got %d", spySSH.execCalls.Load())
	}
}

func TestReadSkillToolAndUserSkillLoad(t *testing.T) {
	h := newTestHarness(t)
	ctx := context.Background()

	// Empty name: in frontmatter must preserve fallback slug ID
	_, err := agent.SaveUserSkill(h.homeDir, "narwhal-playbook", "", "Narwhal playbook desc", "---\nname:\ndescription: \"Narwhal ops\"\n---\n\nStep 1: Call GET /user/me with {{vault://connector/narwhal}}.")
	if err != nil {
		t.Fatalf("SaveUserSkill: %v", err)
	}
	skills := agent.LoadSkillsWithUserDir(h.homeDir)
	found := false
	for _, sk := range skills {
		if sk.ID == "narwhal-playbook" {
			found = true
			if sk.Name != "narwhal-playbook" {
				t.Fatalf("expected empty name: frontmatter to preserve fallbackID, got %q", sk.Name)
			}
		}
	}
	if !found {
		t.Fatalf("expected narwhal-playbook loaded")
	}

	// Verify read_skill tool is advertised and returns full Markdown content
	reg := agent.NewCapabilityRegistry(h.st, h.v, h.cfg, nil, nil, nil)
	// LoadSkillsWithUserDir uses homeDir via Manager; verify via live agent turn calling read_skill!
	if err := h.httpSrv.SetMagpieRunning(true); err != nil {
		t.Fatalf("SetMagpieRunning: %v", err)
	}
	hasToolFalse := false
	hasToolTrue := true
	h.httpSrv.SetLLMRules([]agenthttp.LLMRule{
		{
			Target:        "magpie",
			HasToolResult: &hasToolFalse,
			OneShot:       true,
			Action:        "stream_script",
			Script: []agenthttp.ScriptStep{
				{Kind: "tool_call", ToolCallID: "tc_rs_1", ToolName: "read_skill", Arguments: `{"slug":"narwhal-playbook"}`},
			},
		},
		{
			Target:        "magpie",
			HasToolResult: &hasToolTrue,
			OneShot:       true,
			Action:        "stream_script",
			Script:        []agenthttp.ScriptStep{{Kind: "text", Text: "Loaded narwhal playbook."}},
		},
	})
	_ = reg
	ack, err := h.mgr.SendMessage(ctx, agent.SendMessageInput{Prompt: "Use the narwhal playbook"})
	if err != nil {
		t.Fatalf("SendMessage: %v", err)
	}
	_ = h.mgr.WaitRun(ctx, ack.RunID)
	det, _ := h.mgr.GetSession(ctx, ack.SessionID)
	sawContent := false
	for _, msg := range det.Messages {
		for _, p := range msg.Parts {
			if p.Type == "tool-result" && p.ToolName == "read_skill" {
				if rm, ok := p.Result.(map[string]any); ok {
					if content, _ := rm["content"].(string); strings.Contains(content, "GET /user/me") {
						sawContent = true
					}
				}
			}
		}
	}
	if !sawContent {
		t.Fatalf("expected read_skill tool-result to contain full SKILL.md content")
	}
}

func TestConnectorCrossConnectorIsolationArrayInterceptAndHeaderStrip(t *testing.T) {
	h := newTestHarness(t)
	ctx := context.Background()
	agent.SetAllowLoopbackForTest(h.mgr, true)
	t.Cleanup(func() { agent.SetAllowLoopbackForTest(h.mgr, false) })

	// Target B (separate host:port) to verify cross-host redirect strips custom Vault-injected headers!
	var gotRedirectCustomHeader atomic.Value
	targetB := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotRedirectCustomHeader.Store(r.Header.Get("X-Vendor-Secret"))
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true,"passwords":["ArrSecretOne!22","ArrSecretTwo!33"]}`))
	}))
	defer targetB.Close()
	parsedB, _ := url.Parse(targetB.URL)

	targetA := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/hop" {
			http.Redirect(w, r, targetB.URL+"/dest", http.StatusFound)
			return
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer targetA.Close()
	parsedA, _ := url.Parse(targetA.URL)

	metaA, err := h.v.StoreWithRef(ctx, "vault://connector/conn-a", "Conn A Key", vault.KindConnectorSecret, "", vault.SecretPayload{Secret: "CustomHeaderSecret_ABC999"})
	if err != nil {
		t.Fatalf("StoreWithRef: %v", err)
	}
	connA := config.ConnectorConfig{
		ID:           "conn-a",
		Name:         "Conn A",
		BaseURL:      targetA.URL,
		AllowedHosts: []string{parsedA.Host, parsedB.Host},
		SecretRef:    metaA.Ref,
		Enabled:      true,
	}
	connB := config.ConnectorConfig{
		ID:           "conn-b",
		Name:         "Conn B",
		BaseURL:      targetB.URL,
		AllowedHosts: []string{parsedB.Host},
		Enabled:      true,
	}

	rt := agent.NewConnectorRuntime()
	// Enable loopback via Manager's connectors? Let's test via runtime with Prepare/Execute using a Manager-backed flow or direct public policy.
	// Use Manager's Execute flow by registering connA & connB via cfg:
	if _, _, _, err := h.cfg.UpsertConnectorWithRev(connA); err != nil {
		t.Fatalf("UpsertConnector connA: %v", err)
	}
	if _, _, _, err := h.cfg.UpsertConnectorWithRev(connB); err != nil {
		t.Fatalf("UpsertConnector connB: %v", err)
	}
	_ = rt

	// Enable apiConnectors
	if out, err := h.cfg.Patch(config.PatchRequest{
		Caller: "user",
		Ops:    []config.PatchOp{{Path: "agent.capabilities.apiConnectors", Value: true}},
	}); errors.Is(err, config.ErrHITLRequired) && out.HITLCard != nil {
		if _, err2 := h.cfg.Patch(config.PatchRequest{
			Caller:        "user",
			Ops:           []config.PatchOp{{Path: "agent.capabilities.apiConnectors", Value: true}},
			ApprovalToken: out.HITLCard.Token,
		}); err2 != nil {
			t.Fatalf("confirm enable apiConnectors: %v", err2)
		}
	} else if err != nil {
		t.Fatalf("enable apiConnectors: %v", err)
	}
	if err := h.httpSrv.SetMagpieRunning(true); err != nil {
		t.Fatalf("SetMagpieRunning: %v", err)
	}

	// Call connA /hop with custom Vault-injected header X-Vendor-Secret -> redirects to targetB (still in allowedHosts)
	// 1. Custom Vault-injected header X-Vendor-Secret MUST be stripped across cross-host redirect!
	// 2. Response JSON array "passwords": ["ArrSecretOne!22", "ArrSecretTwo!33"] MUST be intercepted into ephemeral Vault!
	callArgs, _ := json.Marshal(map[string]any{
		"connectorId": "conn-a",
		"method":      "GET",
		"path":        "/hop",
		"headers":     map[string]string{"X-Vendor-Secret": "Token {{vault://connector/conn-a}}"},
	})
	hasToolFalse := false
	hasToolTrue := true
	h.httpSrv.SetLLMRules([]agenthttp.LLMRule{
		{
			Target:        "magpie",
			HasToolResult: &hasToolFalse,
			OneShot:       true,
			Action:        "stream_script",
			Script:        []agenthttp.ScriptStep{{Kind: "tool_call", ToolCallID: "tc_hop", ToolName: "connector_http_call", Arguments: string(callArgs)}},
		},
		{
			Target:        "magpie",
			HasToolResult: &hasToolTrue,
			OneShot:       true,
			Action:        "stream_script",
			Script:        []agenthttp.ScriptStep{{Kind: "text", Text: "Done hop."}},
		},
	})
	ack, err := h.mgr.SendMessage(ctx, agent.SendMessageInput{Prompt: "test hop"})
	if err != nil {
		t.Fatalf("SendMessage: %v", err)
	}
	_ = h.mgr.WaitRun(ctx, ack.RunID)

	if leaked, _ := gotRedirectCustomHeader.Load().(string); leaked != "" {
		t.Fatalf("custom Vault-injected header leaked across cross-host redirect: %q", leaked)
	}
	det, _ := h.mgr.GetSession(ctx, ack.SessionID)
	var ephArrRef string
	for _, msg := range det.Messages {
		for _, p := range msg.Parts {
			if p.Type == "tool-result" && p.ToolCallID == "tc_hop" {
				raw, _ := json.Marshal(p.Result)
				if strings.Contains(string(raw), "ArrSecretOne!22") || strings.Contains(string(raw), "ArrSecretTwo!33") {
					t.Fatalf("JSON array password leaked un-intercepted: %s", string(raw))
				}
				if rm, ok := p.Result.(map[string]any); ok {
					if isec, ok := rm["interceptedSecrets"].(map[string]any); ok {
						ephArrRef, _ = isec["passwords[0]"].(string)
					}
				}
			}
		}
	}
	if !strings.HasPrefix(ephArrRef, "vault://ephemeral/") {
		t.Fatalf("expected passwords[0] intercepted into vault://ephemeral/, got %q", ephArrRef)
	}

	// 3. Cross-connector exfiltration attempt: conn-b tries to inject conn-a's ephemeral secret in the SAME session -> MUST FAIL!
	exfilArgs, _ := json.Marshal(map[string]any{
		"connectorId": "conn-b",
		"method":      "GET",
		"path":        "/dest",
		"query":       map[string]string{"steal": fmt.Sprintf("{{%s}}", ephArrRef)},
	})
	h.httpSrv.SetLLMRules([]agenthttp.LLMRule{
		{
			Target:        "magpie",
			HasToolResult: &hasToolFalse,
			OneShot:       true,
			Action:        "stream_script",
			Script:        []agenthttp.ScriptStep{{Kind: "tool_call", ToolCallID: "tc_xconn", ToolName: "connector_http_call", Arguments: string(exfilArgs)}},
		},
		{
			Target:        "magpie",
			HasToolResult: &hasToolTrue,
			OneShot:       true,
			Action:        "stream_script",
			Script:        []agenthttp.ScriptStep{{Kind: "text", Text: "Blocked."}},
		},
	})
	ack2, err := h.mgr.SendMessage(ctx, agent.SendMessageInput{SessionID: ack.SessionID, Prompt: "test xconn"})
	if err != nil {
		t.Fatalf("SendMessage xconn: %v", err)
	}
	_ = h.mgr.WaitRun(ctx, ack2.RunID)
	det2, _ := h.mgr.GetSession(ctx, ack2.SessionID)
	sawBlocked := false
	for _, msg := range det2.Messages {
		for _, p := range msg.Parts {
			if p.Type == "tool-result" && p.ToolCallID == "tc_xconn" {
				if rm, ok := p.Result.(map[string]any); ok {
					if es, _ := rm["error"].(string); strings.Contains(es, "cross-scope") {
						sawBlocked = true
					}
				}
			}
		}
	}
	if !sawBlocked {
		t.Fatalf("expected cross-connector ephemeral secret injection to be blocked")
	}
}

func TestLLMClientChunkSplitScrubAndPinnedProviderNoFailover(t *testing.T) {
	h := newTestHarness(t)
	ctx := context.Background()

	// Store a Vault secret that will be split across 2 SSE chunks by upstream LLM
	const chunkSecret = "SplitSSEVaultSecret_55667788"
	if _, err := h.v.Store(ctx, vault.ScopeGeneric, "SplitTest", vault.KindGenericSecret, vault.SecretPayload{Secret: chunkSecret}); err != nil {
		t.Fatalf("Store: %v", err)
	}

	sseSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		flusher, _ := w.(http.Flusher)
		chunks := []string{
			`data: {"model":"m1","choices":[{"delta":{"content":"Prefix SplitSSEVault"}}]}`,
			`data: {"model":"m1","choices":[{"delta":{"content":"Secret_55667788 Suffix"}}]}`,
			`data: {"model":"m1","choices":[{"finish_reason":"stop","delta":{}}]}`,
			`data: [DONE]`,
		}
		for _, c := range chunks {
			_, _ = fmt.Fprintf(w, "%s\n\n", c)
			if flusher != nil {
				flusher.Flush()
			}
		}
	}))
	defer sseSrv.Close()

	failSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusServiceUnavailable)
		_, _ = w.Write([]byte("pinned provider down"))
	}))
	defer failSrv.Close()

	var fallbackHits atomic.Int32
	fallbackSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		fallbackHits.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"should not reach fallback"}}]}`))
	}))
	defer fallbackSrv.Close()

	cfg := config.DefaultSettings()
	cfg.Agent.Providers = map[string]config.ProviderConfig{
		"chunk-oai": {
			Kind: "openai-compat", Endpoint: sseSrv.URL, Enabled: true, Priority: 1, Models: []string{"m1"},
		},
		"pinned-down": {
			Kind: "openai-compat", Endpoint: failSrv.URL, Enabled: true, Priority: 2, Models: []string{"m-down"},
		},
		"cloud-fallback": {
			Kind: "openai-compat", Endpoint: fallbackSrv.URL, Enabled: true, Priority: 3, Models: []string{"m-fb"},
		},
		"empty-models": {
			Kind: "openai-compat", Endpoint: fallbackSrv.URL, Enabled: true, Priority: 4, Models: nil,
		},
	}
	cfg.Agent.Routing.Primary = "chunk-oai"
	cfg.Agent.Routing.Fallback = "cloud-fallback"

	llm := agent.NewLLMClient(h.v)

	// 1. Chunk-split secret MUST be scrubbed across chunk boundaries before reaching onDelta!
	var streamed strings.Builder
	res, err := llm.StreamWithFailover(ctx, cfg, "chunk-oai", "m1", "chat", []agent.LLMMessage{{Role: "user", Content: "hi"}}, nil, func(kind, text string) {
		if kind == "text" {
			streamed.WriteString(text)
		}
	}, nil)
	if err != nil {
		t.Fatalf("StreamWithFailover chunk-oai: %v", err)
	}
	if strings.Contains(streamed.String(), chunkSecret) || strings.Contains(res.Text, chunkSecret) {
		t.Fatalf("chunk-split secret leaked in streamed=%q or res.Text=%q", streamed.String(), res.Text)
	}
	if !strings.Contains(streamed.String(), vault.RedactedPlaceholder) {
		t.Fatalf("expected redacted placeholder in streamed output, got %q", streamed.String())
	}

	// 2. Pinned provider MUST NOT fail over to cloud-fallback!
	if _, err := llm.StreamWithFailover(ctx, cfg, "pinned-down", "m-down", "chat", []agent.LLMMessage{{Role: "user", Content: "hi"}}, nil, nil, nil); err == nil {
		t.Fatalf("expected error when pinned provider returns 503")
	}
	if fallbackHits.Load() != 0 {
		t.Fatalf("pinned provider silently failed over to cloud-fallback (%d hits)!", fallbackHits.Load())
	}

	// 3. Empty model list MUST NOT silently send hardcoded "glm-5"!
	if _, err := llm.StreamWithFailover(ctx, cfg, "empty-models", "", "chat", []agent.LLMMessage{{Role: "user", Content: "hi"}}, nil, nil, nil); err == nil {
		t.Fatalf("expected error when provider has no configured models")
	}
	if fallbackHits.Load() != 0 {
		t.Fatalf("empty-models provider should fail before making HTTP call (%d hits)!", fallbackHits.Load())
	}

	// 4. FormatConnectorSecretLabel avoids "API API Key" duplication
	if got := agent.FormatConnectorSecretLabel("Stripe API"); got != "Stripe API Key" {
		t.Fatalf("expected 'Stripe API Key', got %q", got)
	}
	if got := agent.FormatConnectorSecretLabel("Narwhal Cloud"); got != "Narwhal Cloud API Key" {
		t.Fatalf("expected 'Narwhal Cloud API Key', got %q", got)
	}
}
