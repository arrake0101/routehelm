package agenthttp

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

type ScriptStep struct {
	Kind      string `json:"kind"` // "reasoning" | "tool_call" | "text"
	Text      string `json:"text,omitempty"`
	ToolCallID string `json:"toolCallId,omitempty"`
	ToolName  string `json:"toolName,omitempty"`
	Arguments string `json:"arguments,omitempty"`
}

type LLMRule struct {
	ID                 string       `json:"id,omitempty"`
	Target             string       `json:"target,omitempty"` // "oai" | "anthropic" | "magpie" | ""
	Model              string       `json:"model,omitempty"`
	PromptContains     string       `json:"promptContains,omitempty"`
	UserPromptContains string       `json:"userPromptContains,omitempty"`
	HasToolResult      *bool        `json:"hasToolResult,omitempty"`
	OneShot            bool         `json:"oneShot,omitempty"`
	Action             string       `json:"action"` // "stream_script" | "http_error" | "hang_ms" | "drop_mid_stream"
	StatusCode         int          `json:"statusCode,omitempty"`
	ErrorBody          string       `json:"errorBody,omitempty"`
	HangMs             int          `json:"hangMs,omitempty"`
	TokenDelayMs       int          `json:"tokenDelayMs,omitempty"`
	DropAfterChunks    int          `json:"dropAfterChunks,omitempty"`
	Script             []ScriptStep `json:"script,omitempty"`
}

func (s *Server) SetLLMRules(rules []LLMRule) {
	s.llmMu.Lock()
	defer s.llmMu.Unlock()
	s.llmRules = append([]LLMRule(nil), rules...)
}

func (s *Server) AddLLMRule(rule LLMRule) {
	s.llmMu.Lock()
	defer s.llmMu.Unlock()
	s.llmRules = append(s.llmRules, rule)
}

func (s *Server) matchRule(target, model, promptText, userPromptText string, hasToolResult bool) (LLMRule, bool) {
	s.llmMu.Lock()
	defer s.llmMu.Unlock()

	for i, rule := range s.llmRules {
		if rule.Target != "" && rule.Target != target {
			continue
		}
		if rule.Model != "" && rule.Model != model {
			continue
		}
		if rule.PromptContains != "" && !strings.Contains(strings.ToLower(promptText), strings.ToLower(rule.PromptContains)) {
			continue
		}
		if rule.UserPromptContains != "" && !strings.Contains(strings.ToLower(userPromptText), strings.ToLower(rule.UserPromptContains)) {
			continue
		}
		if rule.HasToolResult != nil && *rule.HasToolResult != hasToolResult {
			continue
		}
		if rule.OneShot {
			s.llmRules = append(s.llmRules[:i], s.llmRules[i+1:]...)
		}
		return rule, true
	}
	return LLMRule{}, false
}

func (s *Server) oaiHandler() http.Handler {
	mux := http.NewServeMux()
	s.registerControlRoutes(mux)
	mux.HandleFunc("/v1/chat/completions", func(w http.ResponseWriter, r *http.Request) {
		s.handleOpenAIChat("oai", w, r)
	})
	mux.HandleFunc("/v1/models", func(w http.ResponseWriter, r *http.Request) {
		writeJSONResp(w, http.StatusOK, map[string]any{
			"object": "list",
			"data": []map[string]any{
				{"id": "glm-5", "object": "model"},
				{"id": "kimi-k2.5", "object": "model"},
				{"id": "claude-sonnet-4", "object": "model"},
				{"id": "qwen2.5-72b", "object": "model"},
			},
		})
	})
	return mux
}

func (s *Server) anthHandler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/v1/messages", func(w http.ResponseWriter, r *http.Request) {
		s.handleAnthropicMessages(w, r)
	})
	return mux
}

type openAIChatReq struct {
	Model    string `json:"model"`
	Stream   bool   `json:"stream"`
	Messages []struct {
		Role    string `json:"role"`
		Content any    `json:"content"`
	} `json:"messages"`
}

func extractPromptAndToolStateOAI(req openAIChatReq) (string, string, bool) {
	var parts []string
	var userParts []string
	hasToolResult := false
	for _, m := range req.Messages {
		if m.Role == "tool" {
			hasToolResult = true
		}
		var text string
		switch v := m.Content.(type) {
		case string:
			text = v
		default:
			b, _ := json.Marshal(v)
			text = string(b)
		}
		parts = append(parts, text)
		if m.Role == "user" {
			userParts = append(userParts, text)
		}
	}
	return strings.Join(parts, "\n"), strings.Join(userParts, "\n"), hasToolResult
}

func (s *Server) handleOpenAIChat(target string, w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSONResp(w, http.StatusMethodNotAllowed, map[string]string{"error": "POST required"})
		return
	}
	bodyBytes, err := io.ReadAll(r.Body)
	if err != nil {
		writeJSONResp(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	var req openAIChatReq
	if err := json.Unmarshal(bodyBytes, &req); err != nil {
		writeJSONResp(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	if req.Model == "" {
		req.Model = "magpie/qwen3-32b"
	}
	promptText, userPromptText, hasToolResult := extractPromptAndToolStateOAI(req)

	rule, matched := s.matchRule(target, req.Model, promptText, userPromptText, hasToolResult)
	if !matched {
		rule = LLMRule{
			Action: "stream_script",
			Script: []ScriptStep{
				{Kind: "text", Text: fmt.Sprintf("[%s:%s] Diagnostic summary completed.", target, req.Model)},
			},
		}
	}

	switch rule.Action {
	case "http_error":
		code := rule.StatusCode
		if code == 0 {
			code = http.StatusServiceUnavailable
		}
		msg := rule.ErrorBody
		if msg == "" {
			msg = fmt.Sprintf("simulated HTTP %d from %s", code, target)
		}
		writeJSONResp(w, code, map[string]any{
			"error": map[string]any{
				"message": msg,
				"type":    "fixture_error",
				"code":    code,
			},
		})
		return

	case "hang_ms":
		delay := time.Duration(rule.HangMs) * time.Millisecond
		if delay <= 0 {
			delay = 5 * time.Second
		}
		select {
		case <-time.After(delay):
		case <-r.Context().Done():
			return
		}
	}

	if !req.Stream {
		var content, reasoning string
		var toolCalls []map[string]any
		for i, st := range rule.Script {
			switch st.Kind {
			case "reasoning":
				reasoning += st.Text
			case "tool_call":
				id := st.ToolCallID
				if id == "" {
					id = fmt.Sprintf("call_%d", i+1)
				}
				toolCalls = append(toolCalls, map[string]any{
					"id":   id,
					"type": "function",
					"function": map[string]any{
						"name":      st.ToolName,
						"arguments": st.Arguments,
					},
				})
			case "text":
				content += st.Text
			}
		}
		finishReason := "stop"
		if len(toolCalls) > 0 {
			finishReason = "tool_calls"
		}
		msg := map[string]any{
			"role":    "assistant",
			"content": content,
		}
		if reasoning != "" {
			msg["reasoning_content"] = reasoning
		}
		if len(toolCalls) > 0 {
			msg["tool_calls"] = toolCalls
		}
		writeJSONResp(w, http.StatusOK, map[string]any{
			"id":      "chatcmpl-fixture",
			"object":  "chat.completion",
			"model":   req.Model,
			"choices": []map[string]any{{"index": 0, "message": msg, "finish_reason": finishReason}},
		})
		return
	}

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.WriteHeader(http.StatusOK)
	flusher, _ := w.(http.Flusher)

	chunksSent := 0
	sendChunk := func(delta map[string]any, finishReason *string) bool {
		if rule.TokenDelayMs > 0 {
			select {
			case <-time.After(time.Duration(rule.TokenDelayMs) * time.Millisecond):
			case <-r.Context().Done():
				return false
			}
		}
		payload := map[string]any{
			"id":     "chatcmpl-fixture",
			"object": "chat.completion.chunk",
			"model":  req.Model,
			"choices": []map[string]any{
				{
					"index":         0,
					"delta":         delta,
					"finish_reason": finishReason,
				},
			},
		}
		b, _ := json.Marshal(payload)
		_, _ = fmt.Fprintf(w, "data: %s\n\n", b)
		if flusher != nil {
			flusher.Flush()
		}
		chunksSent++
		if rule.Action == "drop_mid_stream" && rule.DropAfterChunks > 0 && chunksSent >= rule.DropAfterChunks {
			if hj, ok := w.(http.Hijacker); ok {
				if conn, _, err := hj.Hijack(); err == nil {
					_ = conn.Close()
				}
			}
			return false
		}
		return true
	}

	hasToolCall := false
	for i, st := range rule.Script {
		switch st.Kind {
		case "reasoning":
			if !sendChunk(map[string]any{"reasoning_content": st.Text}, nil) {
				return
			}
		case "tool_call":
			hasToolCall = true
			id := st.ToolCallID
			if id == "" {
				id = fmt.Sprintf("call_%d", i+1)
			}
			if !sendChunk(map[string]any{
				"tool_calls": []map[string]any{{
					"index": i,
					"id":    id,
					"type":  "function",
					"function": map[string]any{
						"name":      st.ToolName,
						"arguments": "",
					},
				}},
			}, nil) {
				return
			}
			// Emit arguments incrementally in 2 chunks to exercise SSE delta merging
			args := st.Arguments
			mid := len(args) / 2
			parts := []string{args}
			if len(args) > 2 {
				parts = []string{args[:mid], args[mid:]}
			}
			for _, part := range parts {
				if !sendChunk(map[string]any{
					"tool_calls": []map[string]any{{
						"index": i,
						"function": map[string]any{
							"arguments": part,
						},
					}},
				}, nil) {
					return
				}
			}
		case "text":
			if !sendChunk(map[string]any{"content": st.Text}, nil) {
				return
			}
		}
	}
	if rule.Action == "drop_mid_stream" {
		if hj, ok := w.(http.Hijacker); ok {
			if conn, _, err := hj.Hijack(); err == nil {
				_ = conn.Close()
			}
		}
		return
	}
	fr := "stop"
	if hasToolCall {
		fr = "tool_calls"
	}
	if !sendChunk(map[string]any{}, &fr) {
		return
	}
	_, _ = fmt.Fprint(w, "data: [DONE]\n\n")
	if flusher != nil {
		flusher.Flush()
	}
}

type anthropicReq struct {
	Model    string `json:"model"`
	Stream   bool   `json:"stream"`
	Messages []struct {
		Role    string `json:"role"`
		Content any    `json:"content"`
	} `json:"messages"`
}

func (s *Server) handleAnthropicMessages(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSONResp(w, http.StatusMethodNotAllowed, map[string]string{"error": "POST required"})
		return
	}
	if strings.TrimSpace(r.Header.Get("x-api-key")) == "" {
		writeJSONResp(w, http.StatusUnauthorized, map[string]any{
			"type":  "error",
			"error": map[string]string{"type": "authentication_error", "message": "missing x-api-key header"},
		})
		return
	}
	if strings.TrimSpace(r.Header.Get("anthropic-version")) == "" {
		writeJSONResp(w, http.StatusBadRequest, map[string]any{
			"type":  "error",
			"error": map[string]string{"type": "invalid_request_error", "message": "missing anthropic-version header"},
		})
		return
	}
	bodyBytes, err := io.ReadAll(r.Body)
	if err != nil {
		writeJSONResp(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	var req anthropicReq
	if err := json.Unmarshal(bodyBytes, &req); err != nil {
		writeJSONResp(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	if req.Model == "" {
		req.Model = "claude-sonnet-4"
	}
	var promptParts []string
	var userPromptParts []string
	hasToolResult := false
	for i, m := range req.Messages {
		if i > 0 && m.Role == "user" && req.Messages[i-1].Role == "user" {
			writeJSONResp(w, http.StatusBadRequest, map[string]any{
				"type":  "error",
				"error": map[string]string{"type": "invalid_request_error", "message": "messages: roles must alternate between \"user\" and \"assistant\""},
			})
			return
		}
		raw, _ := json.Marshal(m.Content)
		txt := string(raw)
		if strings.Contains(txt, "tool_result") {
			hasToolResult = true
		}
		promptParts = append(promptParts, txt)
		if m.Role == "user" {
			userPromptParts = append(userPromptParts, txt)
		}
	}
	rule, matched := s.matchRule("anthropic", req.Model, strings.Join(promptParts, "\n"), strings.Join(userPromptParts, "\n"), hasToolResult)
	if !matched {
		rule = LLMRule{
			Action: "stream_script",
			Script: []ScriptStep{
				{Kind: "text", Text: fmt.Sprintf("[anthropic:%s] Analysis completed.", req.Model)},
			},
		}
	}

	if rule.Action == "http_error" {
		code := rule.StatusCode
		if code == 0 {
			code = http.StatusServiceUnavailable
		}
		writeJSONResp(w, code, map[string]any{
			"type":  "error",
			"error": map[string]string{"type": "api_error", "message": rule.ErrorBody},
		})
		return
	}
	if rule.Action == "hang_ms" {
		delay := time.Duration(rule.HangMs) * time.Millisecond
		if delay <= 0 {
			delay = 5 * time.Second
		}
		select {
		case <-time.After(delay):
		case <-r.Context().Done():
			return
		}
	}

	if !req.Stream {
		blocks := make([]map[string]any, 0, len(rule.Script))
		stopReason := "end_turn"
		for i, st := range rule.Script {
			switch st.Kind {
			case "reasoning":
				blocks = append(blocks, map[string]any{"type": "thinking", "thinking": st.Text})
			case "tool_call":
				stopReason = "tool_use"
				id := st.ToolCallID
				if id == "" {
					id = fmt.Sprintf("toolu_%d", i+1)
				}
				var inputObj any = map[string]any{}
				if st.Arguments != "" {
					_ = json.Unmarshal([]byte(st.Arguments), &inputObj)
				}
				blocks = append(blocks, map[string]any{"type": "tool_use", "id": id, "name": st.ToolName, "input": inputObj})
			case "text":
				blocks = append(blocks, map[string]any{"type": "text", "text": st.Text})
			}
		}
		writeJSONResp(w, http.StatusOK, map[string]any{
			"id":          "msg_fixture",
			"type":        "message",
			"role":        "assistant",
			"model":       req.Model,
			"content":     blocks,
			"stop_reason": stopReason,
		})
		return
	}

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.WriteHeader(http.StatusOK)
	flusher, _ := w.(http.Flusher)

	emit := func(eventName string, payload any) bool {
		if rule.TokenDelayMs > 0 {
			select {
			case <-time.After(time.Duration(rule.TokenDelayMs) * time.Millisecond):
			case <-r.Context().Done():
				return false
			}
		}
		b, _ := json.Marshal(payload)
		_, _ = fmt.Fprintf(w, "event: %s\ndata: %s\n\n", eventName, b)
		if flusher != nil {
			flusher.Flush()
		}
		return true
	}

	if !emit("message_start", map[string]any{
		"type": "message_start",
		"message": map[string]any{
			"id":    "msg_fixture",
			"type":  "message",
			"role":  "assistant",
			"model": req.Model,
		},
	}) {
		return
	}

	stopReason := "end_turn"
	chunks := 0
	for idx, st := range rule.Script {
		switch st.Kind {
		case "reasoning":
			if !emit("content_block_start", map[string]any{"type": "content_block_start", "index": idx, "content_block": map[string]any{"type": "thinking", "thinking": ""}}) {
				return
			}
			if !emit("content_block_delta", map[string]any{"type": "content_block_delta", "index": idx, "delta": map[string]any{"type": "thinking_delta", "thinking": st.Text}}) {
				return
			}
			if !emit("content_block_stop", map[string]any{"type": "content_block_stop", "index": idx}) {
				return
			}
		case "tool_call":
			stopReason = "tool_use"
			id := st.ToolCallID
			if id == "" {
				id = fmt.Sprintf("toolu_%d", idx+1)
			}
			if !emit("content_block_start", map[string]any{
				"type":          "content_block_start",
				"index":         idx,
				"content_block": map[string]any{"type": "tool_use", "id": id, "name": st.ToolName, "input": map[string]any{}},
			}) {
				return
			}
			args := st.Arguments
			if args == "" {
				args = "{}"
			}
			mid := len(args) / 2
			parts := []string{args}
			if len(args) > 2 {
				parts = []string{args[:mid], args[mid:]}
			}
			for _, p := range parts {
				if !emit("content_block_delta", map[string]any{
					"type":  "content_block_delta",
					"index": idx,
					"delta": map[string]any{"type": "input_json_delta", "partial_json": p},
				}) {
					return
				}
			}
			if !emit("content_block_stop", map[string]any{"type": "content_block_stop", "index": idx}) {
				return
			}
		case "text":
			if !emit("content_block_start", map[string]any{"type": "content_block_start", "index": idx, "content_block": map[string]any{"type": "text", "text": ""}}) {
				return
			}
			if !emit("content_block_delta", map[string]any{"type": "content_block_delta", "index": idx, "delta": map[string]any{"type": "text_delta", "text": st.Text}}) {
				return
			}
			if !emit("content_block_stop", map[string]any{"type": "content_block_stop", "index": idx}) {
				return
			}
		}
		chunks++
		if rule.Action == "drop_mid_stream" && rule.DropAfterChunks > 0 && chunks >= rule.DropAfterChunks {
			if hj, ok := w.(http.Hijacker); ok {
				if conn, _, err := hj.Hijack(); err == nil {
					_ = conn.Close()
				}
			}
			return
		}
	}

	_ = emit("message_delta", map[string]any{
		"type":  "message_delta",
		"delta": map[string]any{"stop_reason": stopReason},
	})
	_ = emit("message_stop", map[string]any{"type": "message_stop"})
}

func (s *Server) handleLLMRulesControl(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodPost:
		var body struct {
			Rules []LLMRule `json:"rules"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			writeJSONResp(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		s.SetLLMRules(body.Rules)
		writeJSONResp(w, http.StatusOK, map[string]any{"ok": true, "count": len(body.Rules)})
	case http.MethodDelete:
		s.SetLLMRules(nil)
		writeJSONResp(w, http.StatusOK, map[string]any{"ok": true})
	default:
		writeJSONResp(w, http.StatusMethodNotAllowed, map[string]string{"error": "POST or DELETE required"})
	}
}
