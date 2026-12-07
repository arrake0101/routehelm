package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"routehelm/internal/config"
	"routehelm/internal/store"
	"routehelm/internal/vault"
)

func TestWave27BoilerplateTokenDietAndCapabilityGating(t *testing.T) {
	mgr, _, _, cfg, _, _, _, _, _, _ := newWave21TestHarness(t)
	ctx := context.Background()
	sess, err := mgr.CreateSession(ctx, CreateSessionInput{Title: "Wave27 Token Diet"})
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}

	// 1. Default settings (11/13 caps enabled, sftpTransfer=false & apiConnectors=false)
	defCfg := cfg.Get()
	defMsgs := mgr.buildLLMMessages(ctx, sess.ID, "zh-CN", nil)
	if len(defMsgs) == 0 {
		t.Fatalf("expected system message")
	}
	defSys := defMsgs[0].Content
	// Disabled capabilities MUST NOT bloat default system prompt!
	if strings.Contains(defSys, "External API Connectors:") || strings.Contains(defSys, "sftp_chmod") {
		t.Fatalf("disabled apiConnectors/sftpTransfer prose leaked into default system prompt: %s", defSys)
	}
	// Dynamic replyLocale MUST be at the very end for prefix prompt caching!
	if !strings.HasSuffix(defSys, replyLocalePromptMarker+" zh-CN.") {
		t.Fatalf("expected replyLocale at end of system prompt, got tail: %q", defSys[max(0, len(defSys)-80):])
	}

	defTools := mgr.caps.ToolDefinitions(defCfg)
	if len(defTools) != 35 {
		t.Fatalf("expected 35 default tools (32 + speedtest_run, speedtest_logs_read, route_trace_run), got %d", len(defTools))
	}
	defToolsJSON, _ := json.Marshal(defTools)
	defTotalBytes := len(defSys) + len(defToolsJSON)
	t.Logf("[Wave31 Measured Default 31-tool] system=%d B, toolsJSON=%d B, total=%d B (~%d est tokens)",
		len(defSys), len(defToolsJSON), defTotalBytes, (defTotalBytes+3)/4)

	// Baseline was ~8,354 B system + ~29,051 B tools = ~37,405 B (excl. skills); enforce >50% savings!
	defSysExclSkills := defSys
	if skIdx := strings.Index(defSysExclSkills, "Operational skills (call read_skill(slug) on demand):\n"); skIdx >= 0 {
		if locIdx := strings.Index(defSysExclSkills[skIdx:], replyLocalePromptMarker); locIdx >= 0 {
			defSysExclSkills = defSysExclSkills[:skIdx] + defSysExclSkills[skIdx+locIdx:]
		}
	}
	if len(defSysExclSkills) > 3600 {
		t.Fatalf("expected compact default system prompt (excl. skills) <=3600 B (was 8354 B), got %d B", len(defSysExclSkills))
	}
	if len(defSys) > 5200 {
		t.Fatalf("expected total default system prompt incl. embedded built-in skills <=5200 B, got %d B", len(defSys))
	}
	if len(defToolsJSON) > 16800 {
		t.Fatalf("expected slimmed default 35-tool JSON <=16800 B (was ~29051 B), got %d B", len(defToolsJSON))
	}

	// 2. Cached ToolDefinitions hit & live invalidation when enabling all 13 capabilities
	defToolsAgain := mgr.caps.ToolDefinitions(defCfg)
	if len(defToolsAgain) != len(defTools) {
		t.Fatalf("expected cached ToolDefinitions to return %d tools, got %d", len(defTools), len(defToolsAgain))
	}
	setCapTest(t, cfg, config.PatchOp{Path: "agent.capabilities.sftpTransfer", Value: true})
	setCapTest(t, cfg, config.PatchOp{Path: "agent.capabilities.apiConnectors", Value: true})
	allCfg := cfg.Get()
	allTools := mgr.caps.ToolDefinitions(allCfg)
	if len(allTools) != 43 {
		t.Fatalf("expected 43 tools with all 13 capabilities enabled, got %d", len(allTools))
	}
	allToolsJSON, _ := json.Marshal(allTools)
	allSys := mgr.buildLLMMessages(ctx, sess.ID, "zh-CN", nil)[0].Content
	t.Logf("[Wave27 Measured All 44-tool] system=%d B, toolsJSON=%d B, total=%d B (~%d est tokens)",
		len(allSys), len(allToolsJSON), len(allSys)+len(allToolsJSON), (len(allSys)+len(allToolsJSON)+3)/4)
	if !strings.Contains(allSys, "External API Connectors:") || !strings.Contains(allSys, "sftp_chmod") {
		t.Fatalf("expected enabled apiConnectors/sftpTransfer sections in system prompt")
	}
}

func TestWave27AnthropicPromptCachingUsageAndAnchoredContext(t *testing.T) {
	mgr, st, v, cfg, _, _, _, _, emitted, evMu := newWave21TestHarness(t)
	seedWave26AutoTagHosts(t, st)
	ctx := context.Background()

	var reqMu sync.Mutex
	var capturedBodies []map[string]any

	anthSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var parsed map[string]any
		_ = json.Unmarshal(raw, &parsed)
		reqMu.Lock()
		capturedBodies = append(capturedBodies, parsed)
		reqIdx := len(capturedBodies)
		reqMu.Unlock()

		w.Header().Set("Content-Type", "text/event-stream")
		flusher, _ := w.(http.Flusher)
		cacheCreate := 4200
		cacheRead := 0
		if reqIdx >= 2 {
			cacheCreate = 0
			cacheRead = 4200
		}
		fmt.Fprintf(w, "event: message_start\ndata: {\"type\":\"message_start\",\"message\":{\"model\":\"claude-sonnet-4\",\"usage\":{\"input_tokens\":120,\"output_tokens\":4,\"cache_creation_input_tokens\":%d,\"cache_read_input_tokens\":%d}}}\n\n", cacheCreate, cacheRead)
		fmt.Fprintf(w, "event: content_block_delta\ndata: {\"type\":\"content_block_delta\",\"index\":0,\"delta\":{\"type\":\"text_delta\",\"text\":\"Turn %d OK\"}}\n\n", reqIdx)
		fmt.Fprintf(w, "event: message_delta\ndata: {\"type\":\"message_delta\",\"usage\":{\"output_tokens\":42}}\n\n")
		fmt.Fprintf(w, "event: message_stop\ndata: {\"type\":\"message_stop\"}\n\n")
		if flusher != nil {
			flusher.Flush()
		}
	}))
	defer anthSrv.Close()

	// Configure Anthropic-compatible provider with Vault secret
	anthMeta, err := v.Store(ctx, vault.ScopeProviders, "anth-key", vault.KindLLMAPIKey, vault.SecretPayload{Secret: "sk-ant-test-wave27"})
	if err != nil {
		t.Fatalf("v.Store: %v", err)
	}
	patchOut, err := cfg.Patch(config.PatchRequest{
		Caller: "user",
		Ops: []config.PatchOp{
			{
				Path: "agent.providers",
				Value: map[string]config.ProviderConfig{
					"anth-w27": {
						Kind:      "anthropic-compat",
						Endpoint:  anthSrv.URL + "/v1/messages",
						SecretRef: anthMeta.Ref,
						Enabled:   true,
						Priority:  1,
						Models:    []string{"claude-sonnet-4"},
					},
				},
			},
			{Path: "agent.routing.primary", Value: "anth-w27"},
			{Path: "agent.replyLanguage", Value: "follow-prompt"},
		},
	})
	if patchOut.HITLCard != nil {
		if _, err := cfg.ApprovePatch(patchOut.HITLCard.Token); err != nil {
			t.Fatalf("ApprovePatch: %v", err)
		}
	} else if err != nil {
		t.Fatalf("cfg.Patch: %v", err)
	}

	// Turn 1 (zh-CN) with @host context ref
	ack1, err := mgr.SendMessage(ctx, SendMessageInput{
		Prompt:      "请检查日本节点状态",
		ContextRefs: []ContextRef{{Type: "host", HostID: "jp-01", Label: "JP-Tokyo-01"}},
	})
	if err != nil {
		t.Fatalf("SendMessage turn 1: %v", err)
	}
	if err := mgr.WaitRun(ctx, ack1.RunID); err != nil {
		t.Fatalf("WaitRun turn 1: %v", err)
	}

	// Turn 2 (en-US) WITHOUT re-attaching @host -> Turn 1's hydrated ref MUST stay anchored on Turn 1!
	ack2, err := mgr.SendMessage(ctx, SendMessageInput{
		SessionID: ack1.SessionID,
		Prompt:    "Now summarize in English please",
	})
	if err != nil {
		t.Fatalf("SendMessage turn 2: %v", err)
	}
	if err := mgr.WaitRun(ctx, ack2.RunID); err != nil {
		t.Fatalf("WaitRun turn 2: %v", err)
	}

	reqMu.Lock()
	defer reqMu.Unlock()
	if len(capturedBodies) != 2 {
		t.Fatalf("expected 2 Anthropic requests, got %d", len(capturedBodies))
	}

	// 1. Verify system blocks carry cache_control: ephemeral on Block 0 AND Block 0 stays byte-identical across zh -> en!
	sys1, ok1 := capturedBodies[0]["system"].([]any)
	sys2, ok2 := capturedBodies[1]["system"].([]any)
	if !ok1 || !ok2 || len(sys1) < 2 || len(sys2) < 2 {
		t.Fatalf("expected system block array split into [static cached, dynamic locale], got %#v / %#v", capturedBodies[0]["system"], capturedBodies[1]["system"])
	}
	b1, _ := sys1[0].(map[string]any)
	b2, _ := sys2[0].(map[string]any)
	if cc, _ := b1["cache_control"].(map[string]any); cc["type"] != "ephemeral" {
		t.Fatalf("expected cache_control=ephemeral on static system block, got %#v", b1)
	}
	if b1["text"] != b2["text"] {
		t.Fatalf("static cached system block mutated across zh->en switch!\nturn1=%v\nturn2=%v", b1["text"], b2["text"])
	}

	// 2. Verify last tool has cache_control: ephemeral
	tools1, _ := capturedBodies[0]["tools"].([]any)
	if len(tools1) == 0 {
		t.Fatalf("expected tools in Anthropic payload")
	}
	lastTool, _ := tools1[len(tools1)-1].(map[string]any)
	if cc, _ := lastTool["cache_control"].(map[string]any); cc["type"] != "ephemeral" {
		t.Fatalf("expected cache_control=ephemeral on last Anthropic tool, got %#v", lastTool)
	}

	// 3. Verify Turn 2 has cache_control on penultimate message AND Turn 1's user message kept its anchored @host hydration!
	msgs1, _ := capturedBodies[0]["messages"].([]any)
	msgs2, _ := capturedBodies[1]["messages"].([]any)
	if len(msgs1) != 1 || len(msgs2) != 3 {
		t.Fatalf("expected 1 message in turn 1 and 3 in turn 2, got %d and %d", len(msgs1), len(msgs2))
	}
	u1Turn1, _ := msgs1[0].(map[string]any)["content"].(string)
	u1Turn2, _ := msgs2[0].(map[string]any)["content"].(string)
	if u1Turn1 != u1Turn2 || !strings.Contains(u1Turn2, "Attached context references:") {
		t.Fatalf("expected Turn 1 @host hydration to remain anchored & immutable on Turn 2!\nturn1=%q\nturn2=%q", u1Turn1, u1Turn2)
	}
	u2Turn2, _ := msgs2[2].(map[string]any)["content"].(string)
	if strings.Contains(u2Turn2, "Attached context references:") {
		t.Fatalf("Turn 1 @host context must NOT be shifted onto Turn 2: %q", u2Turn2)
	}
	penultMsg, _ := msgs2[1].(map[string]any)
	penultBlocks, _ := penultMsg["content"].([]any)
	if len(penultBlocks) == 0 {
		t.Fatalf("expected penultimate message content converted to block array with cache_control, got %#v", penultMsg["content"])
	}
	lastPenultBlk, _ := penultBlocks[len(penultBlocks)-1].(map[string]any)
	if cc, _ := lastPenultBlk["cache_control"].(map[string]any); cc["type"] != "ephemeral" {
		t.Fatalf("expected cache_control=ephemeral on penultimate message block, got %#v", lastPenultBlk)
	}

	// 4. Verify TokenUsage persisted to SQLite & returned via GetSession AND emitted on finish StreamEvent!
	detail, err := mgr.GetSession(ctx, ack1.SessionID)
	if err != nil {
		t.Fatalf("GetSession: %v", err)
	}
	var lastAssistant *MessageDTO
	for i := range detail.Messages {
		if detail.Messages[i].Role == "assistant" {
			lastAssistant = &detail.Messages[i]
		}
	}
	if lastAssistant == nil || lastAssistant.TokenUsage == nil {
		t.Fatalf("expected persisted TokenUsage on assistant MessageDTO, got %+v", lastAssistant)
	}
	if lastAssistant.TokenUsage.PromptTokens != 4320 || lastAssistant.TokenUsage.CompletionTokens != 42 || lastAssistant.TokenUsage.CachedTokens != 4200 {
		t.Fatalf("unexpected Anthropic TokenUsage on turn 2: %+v", lastAssistant.TokenUsage)
	}

	evMu.Lock()
	sawFinishUsage := false
	for _, ev := range *emitted {
		if ev["event"] == "agent:stream" {
			if se, ok := ev["data"].(StreamEvent); ok && se.EventType == "finish" && se.Usage != nil && se.Usage.CachedTokens == 4200 {
				sawFinishUsage = true
			}
		}
	}
	evMu.Unlock()
	if !sawFinishUsage {
		t.Fatalf("expected finish StreamEvent to include Usage with CachedTokens=4200")
	}
}

func TestWave27OpenAIUsageTelemetryAndStreamOptionsFallback(t *testing.T) {
	var mu sync.Mutex
	calls := 0
	sawIncludeUsage := false
	sawRetryWithoutStreamOpts := false

	oaiSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var parsed map[string]any
		_ = json.Unmarshal(raw, &parsed)
		mu.Lock()
		calls++
		callNum := calls
		_, hasStreamOpts := parsed["stream_options"]
		if callNum == 1 && hasStreamOpts {
			sawIncludeUsage = true
		}
		if callNum == 2 && !hasStreamOpts {
			sawRetryWithoutStreamOpts = true
		}
		mu.Unlock()

		// Call 1: simulate legacy proxy rejecting stream_options with 400 -> must auto-retry without it!
		if callNum == 1 {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"error":{"message":"Unrecognized request argument supplied: stream_options"}}`))
			return
		}
		// Call 2 & 3: stream response with final OpenAI usage chunk (incl. cached_tokens)
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte("data: {\"id\":\"c1\",\"model\":\"gpt-4o\",\"choices\":[{\"index\":0,\"delta\":{\"content\":\"OK\"},\"finish_reason\":\"stop\"}]}\n\n"))
		_, _ = w.Write([]byte("data: {\"id\":\"c1\",\"model\":\"gpt-4o\",\"choices\":[],\"usage\":{\"prompt_tokens\":1800,\"completion_tokens\":25,\"total_tokens\":1825,\"prompt_tokens_details\":{\"cached_tokens\":1400}}}\n\n"))
		_, _ = w.Write([]byte("data: [DONE]\n\n"))
	}))
	defer oaiSrv.Close()

	client := NewLLMClient(nil)
	cfg := config.DefaultSettings()
	cfg.Agent.Providers = map[string]config.ProviderConfig{
		"oai-w27": {
			Kind:     "openai-compat",
			Endpoint: oaiSrv.URL + "/v1",
			Enabled:  true,
			Priority: 1,
			Models:   []string{"gpt-4o"},
		},
	}
	cfg.Agent.Routing.Primary = "oai-w27"

	res, err := client.StreamWithFailover(context.Background(), cfg, "oai-w27", "gpt-4o", "chat", []LLMMessage{
		{Role: "user", Content: "ping"},
	}, nil, nil, nil)
	if err != nil {
		t.Fatalf("StreamWithFailover: %v", err)
	}
	if !sawIncludeUsage || !sawRetryWithoutStreamOpts {
		t.Fatalf("expected stream_options attempt + clean fallback retry, sawInclude=%v sawRetry=%v", sawIncludeUsage, sawRetryWithoutStreamOpts)
	}
	if res.Usage.PromptTokens != 1800 || res.Usage.CompletionTokens != 25 || res.Usage.CachedTokens != 1400 || res.Usage.TotalTokens != 1825 {
		t.Fatalf("unexpected OpenAI TokenUsage: %+v", res.Usage)
	}
}

func TestWave27BoundedToolResultsAutoTagsSlimAndSkillsMtimeCache(t *testing.T) {
	// 1. Oversized tool output (40k runes) is bounded to ~12k runes valid JSON & preserves middle vault:// handles!
	bigMiddle := strings.Repeat("A", 18000) + " vault://ephemeral/tok-mid-999 " + strings.Repeat("B", 18000)
	rawBig := `{"stdout":"HEAD_MARKER ` + bigMiddle + ` TAIL_MARKER"}`
	bounded := boundToolResultForLLM(rawBig, maxLLMToolResultRunes)
	if len([]rune(bounded)) > maxLLMToolResultRunes+800 {
		t.Fatalf("expected bounded tool result near %d runes, got %d", maxLLMToolResultRunes, len([]rune(bounded)))
	}
	var env map[string]any
	if err := json.Unmarshal([]byte(bounded), &env); err != nil {
		t.Fatalf("expected valid JSON envelope from boundToolResultForLLM: %v", err)
	}
	if env["truncated"] != true {
		t.Fatalf("expected truncated=true, got %+v", env)
	}
	if !strings.Contains(bounded, "HEAD_MARKER") || !strings.Contains(bounded, "TAIL_MARKER") {
		t.Fatalf("expected both head and tail preserved")
	}
	if !strings.Contains(bounded, "vault://ephemeral/tok-mid-999") {
		t.Fatalf("expected middle vault://ephemeral handle preserved in truncated envelope: %s", bounded)
	}

	// 2. Slimmed buildAgentAutoTagsView drops UI-only tone/updatedAt/source while keeping active/activeLabels/dims!
	rawAuto, _ := json.Marshal(store.HostAutoTags{
		Dims: map[string]store.AutoTagEntry{
			store.AutoTagDimNetEnv: {Value: "dual_stack", LabelZh: "公网双栈", LabelEn: "Dual-Stack", Tone: "primary", Source: "host_facts", UpdatedAt: "2026-12-01T00:00:00Z"},
			store.AutoTagDimIPType: {Value: "native", LabelZh: "原生IP", LabelEn: "Native IP", Tone: "success", Source: "ip_quality", UpdatedAt: "2026-12-01T00:00:00Z"},
			store.AutoTagDimSpeed:  {Value: "fast", LabelZh: "高速", LabelEn: "Fast", Tone: "success", Source: "speedtest", UpdatedAt: "2026-12-01T00:00:00Z"},
		},
	})
	view, muted := buildAgentAutoTagsView(string(rawAuto))
	if len(muted) != 0 {
		t.Fatalf("expected 0 muted dims, got %v", muted)
	}
	viewJSON, _ := json.Marshal(view)
	sView := string(viewJSON)
	if strings.Contains(sView, `"tone"`) || strings.Contains(sView, `"updatedAt"`) || strings.Contains(sView, `"source"`) {
		t.Fatalf("UI-only autoTag fields leaked into Agent view: %s", sView)
	}
	if !strings.Contains(sView, `"active"`) || !strings.Contains(sView, `"activeLabels"`) || !strings.Contains(sView, `"dims"`) || !strings.Contains(sView, "原生IP") {
		t.Fatalf("required autoTags contract keys missing: %s", sView)
	}

	// 3. Aged history tool-result decay preserves recent turns at 900 runes and compacts older turns to 240 runes + vault:// handles!
	mgr, st, v, _, _, _, _, _, _, _ := newWave21TestHarness(t)
	ctx := context.Background()
	sess, err := mgr.CreateSession(ctx, CreateSessionInput{Title: "Wave27 Decay"})
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}
	longRes := strings.Repeat("x", 700) + " vault://ssh/old-host-77 " + strings.Repeat("y", 100)
	partsBytes, _ := json.Marshal([]UIMessagePart{{Type: "tool-result", ToolName: "ssh_exec", Result: map[string]any{"out": longRes}}})
	for turn := 1; turn <= 4; turn++ {
		_, _ = st.AppendChatMessage(ctx, v, store.ChatMessageRecord{SessionID: sess.ID, Role: "user", PlainText: fmt.Sprintf("turn %d", turn), PartsJSON: "[]"})
		_, _ = st.AppendChatMessage(ctx, v, store.ChatMessageRecord{SessionID: sess.ID, Role: "assistant", PlainText: fmt.Sprintf("reply %d", turn), PartsJSON: string(partsBytes)})
	}
	msgs := mgr.buildLLMMessages(ctx, sess.ID, "en-US", nil)
	// msgs[0]=system, msgs[1]=u1, msgs[2]=a1 (aged!), ..., msgs[8]=a4 (recent!)
	if len(msgs) != 9 {
		t.Fatalf("expected 9 LLM messages, got %d", len(msgs))
	}
	agedAssistant := msgs[2].Content
	recentAssistant := msgs[8].Content
	if len(agedAssistant) >= len(recentAssistant) {
		t.Fatalf("expected aged assistant tool summary (%d B) shorter than recent (%d B)", len(agedAssistant), len(recentAssistant))
	}
	if !strings.Contains(agedAssistant, "vault://ssh/old-host-77") {
		t.Fatalf("expected vault:// handle preserved even in aged assistant tool summary: %s", agedAssistant)
	}

	// 4. Mtime skill cache hits when unchanged and invalidates cleanly on SaveUserSkill
	tmpHome := t.TempDir()
	mgr.homeDir = tmpHome
	mgr.invalidateSkillsCache()
	beforeSkills := mgr.reloadSkills()
	if _, err := SaveUserSkill(tmpHome, "wave27-cache-skill", "Wave27 Skill", "Cache test", "Step 1: verify"); err != nil {
		t.Fatalf("SaveUserSkill: %v", err)
	}
	afterSkills := mgr.reloadSkills()
	foundNew := false
	for _, sk := range afterSkills {
		if sk.ID == "wave27-cache-skill" {
			foundNew = true
		}
	}
	if !foundNew || len(afterSkills) < len(beforeSkills) {
		t.Fatalf("expected mtime skill cache to detect newly saved skill in %s", filepath.Join(tmpHome, "skills"))
	}
}

func TestWave27_AnthropicCacheEdgeCasesAndBoundedToolBoundaryRef(t *testing.T) {
	// 1. Leading blank system part must not prevent cache_control on first non-empty block; all-blank returns empty
	sysEmpty := buildAnthropicSystemBlocks([]string{"   ", "\n\t"})
	if len(sysEmpty) != 0 {
		t.Fatalf("expected empty system blocks for blank input, got %#v", sysEmpty)
	}
	sysBlocks := buildAnthropicSystemBlocks([]string{"  ", "Static Core Rules" + replyLocalePromptMarker + " en-US."})
	if len(sysBlocks) != 2 {
		t.Fatalf("expected 2 split system blocks, got %#v", sysBlocks)
	}
	if cc, _ := sysBlocks[0]["cache_control"].(map[string]any); cc["type"] != "ephemeral" {
		t.Fatalf("expected ephemeral cache_control on first non-empty system block, got %#v", sysBlocks[0])
	}

	// 2. attachAnthropicMessageCacheControl must skip trailing blank text block to avoid Anthropic 400
	msg := map[string]any{
		"role": "assistant",
		"content": []map[string]any{
			{"type": "tool_use", "id": "t1", "name": "vps_list_hosts", "input": map[string]any{}},
			{"type": "text", "text": "   "},
		},
	}
	attachAnthropicMessageCacheControl(msg)
	blocks := msg["content"].([]map[string]any)
	if _, hasOnBlank := blocks[1]["cache_control"]; hasOnBlank {
		t.Fatalf("must not attach cache_control to blank text block: %#v", blocks[1])
	}
	if cc, _ := blocks[0]["cache_control"].(map[string]any); cc["type"] != "ephemeral" {
		t.Fatalf("expected cache_control attached to previous non-empty block, got %#v", blocks[0])
	}

	// 3. boundToolResultForLLM preserves vault:// ref straddling exact head|middle cut AND lifts ok/error/status/runId
	maxR := 1000
	headLen := (maxR * 65) / 100 // 650
	prefix := `{"ok":false,"status":"failed","runId":"run-42","error":"disk full","data":"`
	// Place handle right across rune 650!
	padLen := headLen - len(prefix) - 9
	ref := "vault://ephemeral/split-boundary-ref-42"
	raw := prefix + strings.Repeat("X", padLen) + " " + ref + " " + strings.Repeat("Y", 2000) + `"}`
	bounded := boundToolResultForLLM(raw, maxR)
	var env map[string]any
	if err := json.Unmarshal([]byte(bounded), &env); err != nil {
		t.Fatalf("expected valid JSON envelope: %v", err)
	}
	if env["ok"] != false || env["status"] != "failed" || env["runId"] != "run-42" || env["error"] != "disk full" {
		t.Fatalf("expected top-level JSON metadata lifted onto truncated envelope, got %+v", env)
	}
	refsAny, _ := env["preservedVaultRefs"].([]any)
	foundRef := false
	for _, r := range refsAny {
		if r == ref {
			foundRef = true
		}
	}
	if !foundRef {
		t.Fatalf("expected boundary-straddling vault ref %q preserved in %+v", ref, env["preservedVaultRefs"])
	}
}
