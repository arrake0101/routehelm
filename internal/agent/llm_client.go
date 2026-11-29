package agent

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"sort"
	"strings"
	"sync"
	"time"

	"routehelm/internal/config"
	"routehelm/internal/vault"
)

type LLMMessage struct {
	Role       string        `json:"role"` // "system" | "user" | "assistant" | "tool"
	Content    string        `json:"content,omitempty"`
	ToolCallID string        `json:"tool_call_id,omitempty"`
	ToolCalls  []LLMToolCall `json:"tool_calls,omitempty"`
}

type LLMToolCall struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Arguments string `json:"arguments"`
}

type LLMToolDef struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	Parameters  map[string]any `json:"parameters"`
}

type LLMTurnResult struct {
	ProviderID string
	ModelID    string
	Reasoning  string
	Text       string
	ToolCalls  []LLMToolCall
}

type StreamDeltaCallback func(kind string, text string)

type providerCandidate struct {
	id            string
	cfg           config.ProviderConfig
	dynamicMagpie bool
}

type httpStatusError struct {
	statusCode int
	body       string
}

func (e *httpStatusError) Error() string {
	return fmt.Sprintf("HTTP %d: %s", e.statusCode, e.body)
}

type LLMClient struct {
	vault      *vault.Vault
	httpClient *http.Client

	mu                     sync.RWMutex
	detectedMagpieEndpoint string
	detectedMagpieModels   []string
}

func NewLLMClient(v *vault.Vault) *LLMClient {
	return &LLMClient{
		vault: v,
		httpClient: &http.Client{
			Timeout:   90 * time.Second,
			Transport: newLoopbackDirectTransport(15 * time.Second),
		},
	}
}

func (c *LLMClient) UpdateDetectedMagpie(st MagpieStatus) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if st.Detected && strings.TrimSpace(st.Endpoint) != "" {
		c.detectedMagpieEndpoint = normalizeOpenAIBase(st.Endpoint)
		c.detectedMagpieModels = append([]string(nil), st.Models...)
		return
	}
	c.detectedMagpieEndpoint = ""
	c.detectedMagpieModels = nil
}

func (c *LLMClient) detectedMagpieSnapshot() (string, []string) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.detectedMagpieEndpoint, append([]string(nil), c.detectedMagpieModels...)
}

func (c *LLMClient) scrub(s string) string {
	if c.vault != nil {
		return c.vault.ScrubText(s)
	}
	return s
}

func (c *LLMClient) resolveCandidates(ctx context.Context, cfg config.Settings, explicitProviderID, scenario string) []providerCandidate {
	providers := cfg.Agent.Providers
	seen := make(map[string]bool)
	var out []providerCandidate
	probedMagpie := false

	resolveMagpieEndpoint := func(p config.ProviderConfig) (string, bool) {
		if env := strings.TrimSpace(os.Getenv("ROUTEHELM_MAGPIE_URL")); env != "" {
			return normalizeOpenAIBase(env), false
		}
		if !isDefaultOrLegacyMagpieEndpoint(p.Endpoint) {
			return normalizeOpenAIBase(p.Endpoint), false
		}
		if ep, _ := c.detectedMagpieSnapshot(); ep != "" {
			return ep, true
		}
		if !probedMagpie {
			probedMagpie = true
			probeCtx, cancel := context.WithTimeout(ctx, 2500*time.Millisecond)
			st := probeMagpieWithVault(probeCtx, cfg, c.vault)
			cancel()
			if st.Detected && strings.TrimSpace(st.Endpoint) != "" {
				c.UpdateDetectedMagpie(st)
				return normalizeOpenAIBase(st.Endpoint), true
			}
		}
		return normalizeOpenAIBase(p.Endpoint), true
	}

	add := func(id string, requireEnabled bool) {
		id = strings.TrimSpace(id)
		if id == "" || seen[id] {
			return
		}
		p, ok := providers[id]
		if !ok {
			return
		}
		if requireEnabled && !p.Enabled {
			return
		}
		dynamicMagpie := false
		if p.Kind == "magpie" {
			p.Endpoint, dynamicMagpie = resolveMagpieEndpoint(p)
		}
		if strings.TrimSpace(p.Endpoint) == "" {
			return
		}
		seen[id] = true
		out = append(out, providerCandidate{id: id, cfg: p, dynamicMagpie: dynamicMagpie})
	}

	if explicitProviderID != "" {
		add(explicitProviderID, true)
	}
	if scenario == "patrol" || scenario == "cron_report" {
		add(cfg.Agent.Routing.PatrolModel, true)
	}
	add(cfg.Agent.Routing.Primary, true)
	add(cfg.Agent.Routing.Fallback, true)

	// Remaining enabled providers sorted by priority
	var rest []providerCandidate
	for id, p := range providers {
		if !seen[id] && p.Enabled {
			dynamicMagpie := false
			if p.Kind == "magpie" {
				p.Endpoint, dynamicMagpie = resolveMagpieEndpoint(p)
			}
			if strings.TrimSpace(p.Endpoint) != "" {
				rest = append(rest, providerCandidate{id: id, cfg: p, dynamicMagpie: dynamicMagpie})
			}
		}
	}
	sort.Slice(rest, func(i, j int) bool {
		if rest[i].cfg.Priority != rest[j].cfg.Priority {
			return rest[i].cfg.Priority < rest[j].cfg.Priority
		}
		return rest[i].id < rest[j].id
	})
	out = append(out, rest...)
	return out
}

func firstRealModel(models []string) string {
	for _, m := range models {
		m = strings.TrimSpace(m)
		if m != "" && m != "magpie-default" {
			return m
		}
	}
	return ""
}

func resolveModelForCandidate(cand providerCandidate, explicitModel string, detectedMagpieModels []string) string {
	m := strings.TrimSpace(explicitModel)
	if m != "" && (cand.cfg.Kind != "magpie" || m != "magpie-default") {
		// If explicit model is prefixed with another provider's id or matches candidate models, pick appropriately
		if len(cand.cfg.Models) == 0 {
			return m
		}
		for _, cm := range cand.cfg.Models {
			if cm == m {
				return m
			}
		}
		// If explicitModel was supplied by user for the primary candidate, use it directly
		return m
	}
	if cand.cfg.Kind == "magpie" {
		if realCfg := firstRealModel(cand.cfg.Models); realCfg != "" {
			return realCfg
		}
		if realDetected := firstRealModel(detectedMagpieModels); realDetected != "" {
			return realDetected
		}
		if m != "" {
			return m
		}
		if len(cand.cfg.Models) > 0 && cand.cfg.Models[0] != "" {
			return cand.cfg.Models[0]
		}
		return "magpie/qwen3-32b"
	}
	if len(cand.cfg.Models) > 0 && cand.cfg.Models[0] != "" {
		return cand.cfg.Models[0]
	}
	return "glm-5"
}

func (c *LLMClient) StreamWithFailover(
	ctx context.Context,
	cfg config.Settings,
	explicitProviderID, explicitModel, scenario string,
	messages []LLMMessage,
	tools []LLMToolDef,
	onDelta StreamDeltaCallback,
	onFailover func(fromProvider, toProvider, reason string),
) (LLMTurnResult, error) {
	if eid := strings.TrimSpace(explicitProviderID); eid != "" {
		p, ok := cfg.Agent.Providers[eid]
		if !ok {
			return LLMTurnResult{}, fmt.Errorf("%w: provider %q is not configured; configure it in Settings", ErrInvalidProvider, eid)
		}
		if !p.Enabled {
			return LLMTurnResult{}, fmt.Errorf("%w: provider %q is disabled; enable it in Settings", ErrInvalidProvider, eid)
		}
	}
	candidates := c.resolveCandidates(ctx, cfg, explicitProviderID, scenario)
	if len(candidates) == 0 {
		return LLMTurnResult{}, fmt.Errorf("%w: no enabled LLM provider configured", ErrInvalidProvider)
	}
	_, detectedMagpieModels := c.detectedMagpieSnapshot()

	// Defense in depth: scrub all outgoing message bodies so no Vault secret ever reaches HTTP bodyRaw.
	scrubbedMsgs := make([]LLMMessage, len(messages))
	for i, m := range messages {
		cp := m
		cp.Content = c.scrub(cp.Content)
		if len(cp.ToolCalls) > 0 {
			tcs := make([]LLMToolCall, len(cp.ToolCalls))
			for j, tc := range cp.ToolCalls {
				tcs[j] = tc
				tcs[j].Arguments = c.scrub(tc.Arguments)
			}
			cp.ToolCalls = tcs
		}
		scrubbedMsgs[i] = cp
	}

	var errs []string
	for idx, cand := range candidates {
		explicit := ""
		if idx == 0 {
			explicit = explicitModel
		}
		model := resolveModelForCandidate(cand, explicit, detectedMagpieModels)

		var res LLMTurnResult
		var err error
		if cand.cfg.Kind == "anthropic-compat" {
			res, err = c.callAnthropicStream(ctx, cand, model, scrubbedMsgs, tools, onDelta)
		} else {
			res, err = c.callOpenAIStream(ctx, cand, model, scrubbedMsgs, tools, onDelta)
			if err != nil && cand.dynamicMagpie && strings.TrimSpace(os.Getenv("ROUTEHELM_MAGPIE_URL")) == "" &&
				!errors.Is(err, context.Canceled) && !errors.Is(err, context.DeadlineExceeded) {
				var statusErr *httpStatusError
				if !errors.As(err, &statusErr) {
					// Cached Magpie endpoint may have moved (e.g. Magpie restarted on a new port); refresh once.
					probeCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
					st := probeMagpieWithVault(probeCtx, cfg, c.vault)
					cancel()
					c.UpdateDetectedMagpie(st)
					if st.Detected && strings.TrimSpace(st.Endpoint) != "" {
						nextEP := normalizeOpenAIBase(st.Endpoint)
						if nextEP != "" && nextEP != cand.cfg.Endpoint {
							cand.cfg.Endpoint = nextEP
							detectedMagpieModels = append([]string(nil), st.Models...)
							model = resolveModelForCandidate(cand, explicit, detectedMagpieModels)
							res, err = c.callOpenAIStream(ctx, cand, model, scrubbedMsgs, tools, onDelta)
						}
					}
				}
			}
		}
		if err == nil {
			return res, nil
		}
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			return res, err
		}
		cleanErr := c.scrub(err.Error())
		errs = append(errs, fmt.Sprintf("%s: %s", cand.id, cleanErr))
		if idx+1 < len(candidates) && onFailover != nil {
			onFailover(cand.id, candidates[idx+1].id, cleanErr)
		}
	}
	return LLMTurnResult{}, fmt.Errorf("all LLM providers failed: %s", strings.Join(errs, "; "))
}

func (c *LLMClient) resolveSecretHeader(ctx context.Context, cand providerCandidate) (string, error) {
	ref := strings.TrimSpace(cand.cfg.SecretRef)
	if ref == "" {
		if cand.cfg.Kind == "magpie" {
			return "local-none", nil
		}
		return "", nil
	}
	if c.vault == nil {
		return "", errors.New("vault unavailable to resolve provider secretRef")
	}
	payload, _, err := c.vault.Resolve(ctx, ref)
	if err != nil {
		return "", fmt.Errorf("resolve provider secret: %s", c.scrub(err.Error()))
	}
	return payload.Secret, nil
}

func (c *LLMClient) callOpenAIStream(
	ctx context.Context,
	cand providerCandidate,
	model string,
	messages []LLMMessage,
	tools []LLMToolDef,
	onDelta StreamDeltaCallback,
) (LLMTurnResult, error) {
	endpoint := strings.TrimRight(cand.cfg.Endpoint, "/")
	if !strings.HasSuffix(endpoint, "/chat/completions") {
		endpoint += "/chat/completions"
	}

	oaiMsgs := make([]map[string]any, 0, len(messages))
	for _, m := range messages {
		entry := map[string]any{"role": m.Role}
		if m.Content != "" || m.Role != "assistant" || len(m.ToolCalls) == 0 {
			entry["content"] = m.Content
		}
		if m.ToolCallID != "" {
			entry["tool_call_id"] = m.ToolCallID
		}
		if len(m.ToolCalls) > 0 {
			tcs := make([]map[string]any, 0, len(m.ToolCalls))
			for _, tc := range m.ToolCalls {
				tcs = append(tcs, map[string]any{
					"id":   tc.ID,
					"type": "function",
					"function": map[string]any{
						"name":      tc.Name,
						"arguments": tc.Arguments,
					},
				})
			}
			entry["tool_calls"] = tcs
		}
		oaiMsgs = append(oaiMsgs, entry)
	}

	payload := map[string]any{
		"model":    model,
		"stream":   true,
		"messages": oaiMsgs,
	}
	if len(tools) > 0 {
		oaiTools := make([]map[string]any, 0, len(tools))
		for _, td := range tools {
			oaiTools = append(oaiTools, map[string]any{
				"type": "function",
				"function": map[string]any{
					"name":        td.Name,
					"description": td.Description,
					"parameters":  td.Parameters,
				},
			})
		}
		payload["tools"] = oaiTools
	}

	bodyBytes, err := json.Marshal(payload)
	if err != nil {
		return LLMTurnResult{}, err
	}

	secret, err := c.resolveSecretHeader(ctx, cand)
	if err != nil {
		return LLMTurnResult{}, err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(bodyBytes))
	if err != nil {
		return LLMTurnResult{}, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "text/event-stream")
	if secret != "" {
		req.Header.Set("Authorization", "Bearer "+secret)
	}

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return LLMTurnResult{}, err
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		errBody, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return LLMTurnResult{}, &httpStatusError{
			statusCode: resp.StatusCode,
			body:       c.scrub(strings.TrimSpace(string(errBody))),
		}
	}

	res := LLMTurnResult{ProviderID: cand.id, ModelID: model}
	if strings.Contains(strings.ToLower(resp.Header.Get("Content-Type")), "application/json") {
		// Non-stream fallback JSON response
		var j struct {
			Choices []struct {
				Message struct {
					Content          string `json:"content"`
					ReasoningContent string `json:"reasoning_content"`
					ToolCalls        []struct {
						ID       string `json:"id"`
						Function struct {
							Name      string `json:"name"`
							Arguments string `json:"arguments"`
						} `json:"function"`
					} `json:"tool_calls"`
				} `json:"message"`
			} `json:"choices"`
		}
		if err := json.NewDecoder(resp.Body).Decode(&j); err != nil {
			return res, err
		}
		if len(j.Choices) > 0 {
			m := j.Choices[0].Message
			res.Reasoning = c.scrub(m.ReasoningContent)
			res.Text = c.scrub(m.Content)
			if res.Reasoning != "" && onDelta != nil {
				onDelta("reasoning", res.Reasoning)
			}
			if res.Text != "" && onDelta != nil {
				onDelta("text", res.Text)
			}
			for _, tc := range m.ToolCalls {
				args := tc.Function.Arguments
				if canonicalToolName(tc.Function.Name) != "vps_create_host" {
					args = c.scrub(args)
				}
				res.ToolCalls = append(res.ToolCalls, LLMToolCall{
					ID:        tc.ID,
					Name:      tc.Function.Name,
					Arguments: args,
				})
			}
		}
		return res, nil
	}

	scanner := bufio.NewScanner(resp.Body)
	scanner.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)

	toolMap := make(map[int]*LLMToolCall)
	sawDone := false
	sawFinish := false

	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, ":") {
			continue
		}
		if !strings.HasPrefix(line, "data:") {
			continue
		}
		dataStr := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
		if dataStr == "[DONE]" {
			sawDone = true
			break
		}
		var chunk struct {
			Model   string `json:"model"`
			Choices []struct {
				FinishReason *string `json:"finish_reason"`
				Delta        struct {
					Content          string `json:"content"`
					ReasoningContent string `json:"reasoning_content"`
					ToolCalls        []struct {
						Index    int    `json:"index"`
						ID       string `json:"id"`
						Function struct {
							Name      string `json:"name"`
							Arguments string `json:"arguments"`
						} `json:"function"`
					} `json:"tool_calls"`
				} `json:"delta"`
			} `json:"choices"`
		}
		if err := json.Unmarshal([]byte(dataStr), &chunk); err != nil {
			continue
		}
		if chunk.Model != "" {
			res.ModelID = chunk.Model
		}
		for _, ch := range chunk.Choices {
			if ch.FinishReason != nil && *ch.FinishReason != "" {
				sawFinish = true
			}
			if ch.Delta.ReasoningContent != "" {
				clean := c.scrub(ch.Delta.ReasoningContent)
				res.Reasoning += clean
				if onDelta != nil {
					onDelta("reasoning", clean)
				}
			}
			if ch.Delta.Content != "" {
				clean := c.scrub(ch.Delta.Content)
				res.Text += clean
				if onDelta != nil {
					onDelta("text", clean)
				}
			}
			for _, tc := range ch.Delta.ToolCalls {
				entry, ok := toolMap[tc.Index]
				if !ok {
					entry = &LLMToolCall{}
					toolMap[tc.Index] = entry
				}
				if tc.ID != "" {
					entry.ID = tc.ID
				}
				if tc.Function.Name != "" {
					entry.Name += tc.Function.Name
				}
				if tc.Function.Arguments != "" {
					entry.Arguments += tc.Function.Arguments
				}
			}
		}
	}

	if err := scanner.Err(); err != nil {
		return res, fmt.Errorf("read SSE stream: %w", err)
	}

	indices := make([]int, 0, len(toolMap))
	for idx := range toolMap {
		indices = append(indices, idx)
	}
	sort.Ints(indices)
	for _, idx := range indices {
		tc := *toolMap[idx]
		if canonicalToolName(tc.Name) != "vps_create_host" {
			tc.Arguments = c.scrub(tc.Arguments)
		}
		res.ToolCalls = append(res.ToolCalls, tc)
	}

	if !sawDone && !sawFinish {
		return res, errors.New("SSE stream dropped unexpectedly before completion")
	}
	return res, nil
}

func (c *LLMClient) callAnthropicStream(
	ctx context.Context,
	cand providerCandidate,
	model string,
	messages []LLMMessage,
	tools []LLMToolDef,
	onDelta StreamDeltaCallback,
) (LLMTurnResult, error) {
	endpoint := strings.TrimRight(cand.cfg.Endpoint, "/")
	if !strings.HasSuffix(endpoint, "/messages") {
		endpoint += "/messages"
	}

	var sysParts []string
	var anthMsgs []map[string]any
	appendUserBlock := func(block map[string]any) {
		if len(anthMsgs) > 0 && anthMsgs[len(anthMsgs)-1]["role"] == "user" {
			switch existing := anthMsgs[len(anthMsgs)-1]["content"].(type) {
			case []map[string]any:
				anthMsgs[len(anthMsgs)-1]["content"] = append(existing, block)
				return
			case string:
				anthMsgs[len(anthMsgs)-1]["content"] = []map[string]any{
					{"type": "text", "text": existing},
					block,
				}
				return
			}
		}
		anthMsgs = append(anthMsgs, map[string]any{
			"role":    "user",
			"content": []map[string]any{block},
		})
	}

	appendAssistantBlocks := func(blocks []map[string]any) {
		if len(blocks) == 0 {
			return
		}
		if len(anthMsgs) > 0 && anthMsgs[len(anthMsgs)-1]["role"] == "assistant" {
			switch existing := anthMsgs[len(anthMsgs)-1]["content"].(type) {
			case []map[string]any:
				anthMsgs[len(anthMsgs)-1]["content"] = append(existing, blocks...)
				return
			case string:
				merged := make([]map[string]any, 0, len(blocks)+1)
				if existing != "" {
					merged = append(merged, map[string]any{"type": "text", "text": existing})
				}
				merged = append(merged, blocks...)
				anthMsgs[len(anthMsgs)-1]["content"] = merged
				return
			}
		}
		anthMsgs = append(anthMsgs, map[string]any{
			"role":    "assistant",
			"content": blocks,
		})
	}

	for _, m := range messages {
		switch m.Role {
		case "system":
			if m.Content != "" {
				sysParts = append(sysParts, m.Content)
			}
		case "user":
			if len(anthMsgs) > 0 && anthMsgs[len(anthMsgs)-1]["role"] == "user" {
				appendUserBlock(map[string]any{"type": "text", "text": m.Content})
			} else {
				anthMsgs = append(anthMsgs, map[string]any{
					"role":    "user",
					"content": m.Content,
				})
			}
		case "assistant":
			blocks := make([]map[string]any, 0)
			if m.Content != "" {
				blocks = append(blocks, map[string]any{"type": "text", "text": m.Content})
			}
			for _, tc := range m.ToolCalls {
				var inp any = map[string]any{}
				if tc.Arguments != "" {
					_ = json.Unmarshal([]byte(tc.Arguments), &inp)
				}
				blocks = append(blocks, map[string]any{
					"type":  "tool_use",
					"id":    tc.ID,
					"name":  tc.Name,
					"input": inp,
				})
			}
			appendAssistantBlocks(blocks)
		case "tool":
			appendUserBlock(map[string]any{
				"type":        "tool_result",
				"tool_use_id": m.ToolCallID,
				"content":     m.Content,
			})
		}
	}

	payload := map[string]any{
		"model":      model,
		"max_tokens": 4096,
		"stream":     true,
		"messages":   anthMsgs,
	}
	if len(sysParts) > 0 {
		payload["system"] = strings.Join(sysParts, "\n\n")
	}
	if len(tools) > 0 {
		anthTools := make([]map[string]any, 0, len(tools))
		for _, td := range tools {
			anthTools = append(anthTools, map[string]any{
				"name":         td.Name,
				"description":  td.Description,
				"input_schema": td.Parameters,
			})
		}
		payload["tools"] = anthTools
	}

	bodyBytes, err := json.Marshal(payload)
	if err != nil {
		return LLMTurnResult{}, err
	}
	secret, err := c.resolveSecretHeader(ctx, cand)
	if err != nil {
		return LLMTurnResult{}, err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(bodyBytes))
	if err != nil {
		return LLMTurnResult{}, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "text/event-stream")
	req.Header.Set("anthropic-version", "2023-06-01")
	if secret != "" {
		req.Header.Set("x-api-key", secret)
	}

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return LLMTurnResult{}, err
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		errBody, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return LLMTurnResult{}, &httpStatusError{
			statusCode: resp.StatusCode,
			body:       c.scrub(strings.TrimSpace(string(errBody))),
		}
	}

	res := LLMTurnResult{ProviderID: cand.id, ModelID: model}
	scanner := bufio.NewScanner(resp.Body)
	scanner.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)

	blocks := make(map[int]*LLMToolCall)
	sawStop := false

	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "event:") || strings.HasPrefix(line, ":") {
			continue
		}
		if !strings.HasPrefix(line, "data:") {
			continue
		}
		dataStr := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
		var ev struct {
			Type         string `json:"type"`
			Index        int    `json:"index"`
			ContentBlock struct {
				Type string `json:"type"`
				ID   string `json:"id"`
				Name string `json:"name"`
			} `json:"content_block"`
			Delta struct {
				Type        string `json:"type"`
				Text        string `json:"text"`
				Thinking    string `json:"thinking"`
				PartialJSON string `json:"partial_json"`
			} `json:"delta"`
		}
		if err := json.Unmarshal([]byte(dataStr), &ev); err != nil {
			continue
		}
		switch ev.Type {
		case "content_block_start":
			if ev.ContentBlock.Type == "tool_use" {
				blocks[ev.Index] = &LLMToolCall{
					ID:   ev.ContentBlock.ID,
					Name: ev.ContentBlock.Name,
				}
			}
		case "content_block_delta":
			switch ev.Delta.Type {
			case "thinking_delta":
				clean := c.scrub(ev.Delta.Thinking)
				res.Reasoning += clean
				if onDelta != nil {
					onDelta("reasoning", clean)
				}
			case "text_delta":
				clean := c.scrub(ev.Delta.Text)
				res.Text += clean
				if onDelta != nil {
					onDelta("text", clean)
				}
			case "input_json_delta":
				if b, ok := blocks[ev.Index]; ok {
					b.Arguments += ev.Delta.PartialJSON
				}
			}
		case "message_stop":
			sawStop = true
		}
	}

	if err := scanner.Err(); err != nil {
		return res, fmt.Errorf("read anthropic SSE: %w", err)
	}

	indices := make([]int, 0, len(blocks))
	for idx := range blocks {
		indices = append(indices, idx)
	}
	sort.Ints(indices)
	for _, idx := range indices {
		tc := *blocks[idx]
		if canonicalToolName(tc.Name) != "vps_create_host" {
			tc.Arguments = c.scrub(tc.Arguments)
		}
		res.ToolCalls = append(res.ToolCalls, tc)
	}
	if !sawStop {
		return res, errors.New("Anthropic SSE stream dropped unexpectedly before message_stop")
	}
	return res, nil
}
