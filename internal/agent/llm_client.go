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
	"sync/atomic"
	"time"

	"routehelm/internal/config"
	"routehelm/internal/netsec"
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
	Usage      TokenUsage
	StopReason string // canonical: "stop" | "length" | "tool_calls" | "content_filter"
}

func normalizeLLMStopReason(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "":
		return ""
	case "stop", "end_turn", "stop_sequence":
		return "stop"
	case "length", "max_tokens":
		return "length"
	case "tool_calls", "function_call", "tool_use":
		return "tool_calls"
	case "content_filter", "refusal":
		return "content_filter"
	default:
		return strings.ToLower(strings.TrimSpace(raw))
	}
}

func isAnthropicMaxTokensError(statusCode int, body string) bool {
	if statusCode != http.StatusBadRequest {
		return false
	}
	lower := strings.ToLower(body)
	return strings.Contains(lower, "max_tokens")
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

var (
	llmResponseHeaderTimeout = 120 * time.Second
	llmStreamIdleTimeout     = 120 * time.Second
	anthropicMaxTokensTiers  = []int{16384, 8192, 4096}
)

const (
	llmMaxNonStreamRespBytes = 8 * 1024 * 1024 // 8 MiB cap on non-streaming JSON body
)

type idleTimeoutReadCloser struct {
	rc       io.ReadCloser
	timeout  time.Duration
	timedOut atomic.Bool
	mu       sync.Mutex
	timer    *time.Timer
	closed   bool
}

func newIdleTimeoutReadCloser(rc io.ReadCloser, timeout time.Duration) *idleTimeoutReadCloser {
	return &idleTimeoutReadCloser{rc: rc, timeout: timeout}
}

func (r *idleTimeoutReadCloser) onTimeout() {
	r.timedOut.Store(true)
	_ = r.rc.Close()
}

func (r *idleTimeoutReadCloser) Read(p []byte) (int, error) {
	if r.timeout <= 0 {
		return r.rc.Read(p)
	}
	r.mu.Lock()
	if !r.closed {
		if r.timer == nil {
			r.timer = time.AfterFunc(r.timeout, r.onTimeout)
		} else {
			r.timer.Reset(r.timeout)
		}
	}
	r.mu.Unlock()

	n, err := r.rc.Read(p)

	r.mu.Lock()
	if r.timer != nil {
		r.timer.Stop()
	}
	r.mu.Unlock()

	if err != nil && r.timedOut.Load() {
		return n, fmt.Errorf("LLM stream read idle timeout (%s): %w", r.timeout, context.DeadlineExceeded)
	}
	return n, err
}

func (r *idleTimeoutReadCloser) Close() error {
	r.mu.Lock()
	r.closed = true
	if r.timer != nil {
		r.timer.Stop()
	}
	r.mu.Unlock()
	return r.rc.Close()
}

func NewLLMClient(v *vault.Vault) *LLMClient {
	tr := newLoopbackDirectTransport(15 * time.Second)
	tr.ResponseHeaderTimeout = llmResponseHeaderTimeout
	return &LLMClient{
		vault: v,
		httpClient: &http.Client{
			Timeout:   0, // Never kill active long SSE streams; bounded by ResponseHeaderTimeout + per-read idle timeout + ctx
			Transport: tr,
			CheckRedirect: func(req *http.Request, via []*http.Request) error {
				if len(via) >= 10 {
					return errors.New("stopped after 10 redirects")
				}
				netsec.StripSensitiveHeadersOnRedirect(req, via, []string{"x-api-key"})
				return nil
			},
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

	if strings.TrimSpace(explicitProviderID) != "" {
		// When the user explicitly pins a provider (e.g. local Magpie), never silently fail over to another provider!
		add(explicitProviderID, true)
		return out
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
		if len(cand.cfg.Models) == 0 {
			return m
		}
		for _, cm := range cand.cfg.Models {
			if cm == m {
				return m
			}
		}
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
		if len(cand.cfg.Models) > 0 && strings.TrimSpace(cand.cfg.Models[0]) != "" {
			return strings.TrimSpace(cand.cfg.Models[0])
		}
		return "magpie/qwen3-32b"
	}
	for _, cm := range cand.cfg.Models {
		if t := strings.TrimSpace(cm); t != "" {
			return t
		}
	}
	return ""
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
		if model == "" {
			cleanErr := fmt.Sprintf("no model configured for provider %q", cand.id)
			errs = append(errs, fmt.Sprintf("%s: %s", cand.id, cleanErr))
			if idx+1 < len(candidates) && onFailover != nil {
				onFailover(cand.id, candidates[idx+1].id, cleanErr)
			}
			continue
		}

		emittedAnyDelta := false
		trackedDelta := func(kind, text string) {
			if text != "" {
				emittedAnyDelta = true
			}
			if onDelta != nil {
				onDelta(kind, text)
			}
		}

		var res LLMTurnResult
		var err error
		if cand.cfg.Kind == "anthropic-compat" {
			res, err = c.callAnthropicStream(ctx, cand, model, scrubbedMsgs, tools, trackedDelta)
		} else {
			res, err = c.callOpenAIStream(ctx, cand, model, scrubbedMsgs, tools, trackedDelta)
			if err != nil && !emittedAnyDelta && cand.dynamicMagpie && strings.TrimSpace(os.Getenv("ROUTEHELM_MAGPIE_URL")) == "" &&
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
							if model != "" {
								res, err = c.callOpenAIStream(ctx, cand, model, scrubbedMsgs, tools, trackedDelta)
							}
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
		if emittedAnyDelta {
			// NEVER fail over after streaming deltas to the UI: concatenating two providers corrupts the reply.
			return res, fmt.Errorf("LLM stream from %s interrupted after partial output: %s", cand.id, cleanErr)
		}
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

type openAIUsagePayload struct {
	PromptTokens        int `json:"prompt_tokens"`
	CompletionTokens    int `json:"completion_tokens"`
	TotalTokens         int `json:"total_tokens"`
	PromptTokensDetails *struct {
		CachedTokens int `json:"cached_tokens"`
	} `json:"prompt_tokens_details"`
	PromptCacheHitTokens int `json:"prompt_cache_hit_tokens"`
}

func (u *openAIUsagePayload) toTokenUsage() TokenUsage {
	if u == nil {
		return TokenUsage{}
	}
	cached := u.PromptCacheHitTokens
	if u.PromptTokensDetails != nil && u.PromptTokensDetails.CachedTokens > cached {
		cached = u.PromptTokensDetails.CachedTokens
	}
	total := u.TotalTokens
	if total == 0 {
		total = u.PromptTokens + u.CompletionTokens
	}
	return TokenUsage{
		PromptTokens:     u.PromptTokens,
		CompletionTokens: u.CompletionTokens,
		TotalTokens:      total,
		CachedTokens:     cached,
	}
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
		"model":          model,
		"stream":         true,
		"stream_options": map[string]any{"include_usage": true},
		"messages":       oaiMsgs,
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

	secret, err := c.resolveSecretHeader(ctx, cand)
	if err != nil {
		return LLMTurnResult{}, err
	}

	doRequest := func(p map[string]any) (*http.Response, error) {
		bodyBytes, merr := json.Marshal(p)
		if merr != nil {
			return nil, merr
		}
		req, rerr := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(bodyBytes))
		if rerr != nil {
			return nil, rerr
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "text/event-stream")
		if secret != "" {
			req.Header.Set("Authorization", "Bearer "+secret)
		}
		return c.httpClient.Do(req)
	}

	resp, err := doRequest(payload)
	if err != nil {
		return LLMTurnResult{}, err
	}
	if resp.StatusCode == http.StatusBadRequest {
		errBody, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		_ = resp.Body.Close()
		errStr := strings.TrimSpace(string(errBody))
		if strings.Contains(strings.ToLower(errStr), "stream_options") {
			delete(payload, "stream_options")
			resp, err = doRequest(payload)
			if err != nil {
				return LLMTurnResult{}, err
			}
		} else {
			return LLMTurnResult{}, &httpStatusError{
				statusCode: http.StatusBadRequest,
				body:       c.scrub(errStr),
			}
		}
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
		// Non-stream fallback JSON response (bounded with io.LimitReader)
		var j struct {
			Error *struct {
				Message string `json:"message"`
				Type    string `json:"type"`
			} `json:"error"`
			Usage   *openAIUsagePayload `json:"usage"`
			Choices []struct {
				FinishReason string `json:"finish_reason"`
				Message      struct {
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
		if err := json.NewDecoder(io.LimitReader(resp.Body, llmMaxNonStreamRespBytes)).Decode(&j); err != nil {
			return res, err
		}
		if j.Error != nil && strings.TrimSpace(j.Error.Message) != "" {
			return res, fmt.Errorf("upstream LLM error: %s", c.scrub(j.Error.Message))
		}
		if j.Usage != nil {
			res.Usage = j.Usage.toTokenUsage()
		}
		if len(j.Choices) > 0 {
			res.StopReason = normalizeLLMStopReason(j.Choices[0].FinishReason)
			m := j.Choices[0].Message
			res.Reasoning = c.scrub(m.ReasoningContent)
			res.Text = c.scrub(m.Content)
			if res.Reasoning != "" && onDelta != nil {
				onDelta("reasoning", res.Reasoning)
			}
			if res.Text != "" && onDelta != nil {
				onDelta("text", res.Text)
			}
			for i, tc := range m.ToolCalls {
				args := tc.Function.Arguments
				if canonicalToolName(tc.Function.Name) != "vps_create_host" {
					args = c.scrub(args)
				}
				tcID := strings.TrimSpace(tc.ID)
				if tcID == "" {
					tcID = fmt.Sprintf("call_%d", i)
				}
				res.ToolCalls = append(res.ToolCalls, LLMToolCall{
					ID:        tcID,
					Name:      tc.Function.Name,
					Arguments: args,
				})
			}
		}
		return res, nil
	}

	idleBody := newIdleTimeoutReadCloser(resp.Body, llmStreamIdleTimeout)
	scanner := bufio.NewScanner(idleBody)
	scanner.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)

	reasonScrub := vault.NewStreamScrubber(c.vault)
	textScrub := vault.NewStreamScrubber(c.vault)
	flushScrubbers := func() {
		if tail := reasonScrub.Flush(); tail != "" {
			res.Reasoning += tail
			if onDelta != nil {
				onDelta("reasoning", tail)
			}
		}
		if tail := textScrub.Flush(); tail != "" {
			res.Text += tail
			if onDelta != nil {
				onDelta("text", tail)
			}
		}
	}

	toolMap := make(map[int]*LLMToolCall)
	sawDone := false
	sawFinish := false
	lastFinishReason := ""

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
			Model string `json:"model"`
			Error *struct {
				Message string `json:"message"`
				Type    string `json:"type"`
			} `json:"error"`
			Usage   *openAIUsagePayload `json:"usage"`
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
		if chunk.Error != nil && (strings.TrimSpace(chunk.Error.Message) != "" || strings.TrimSpace(chunk.Error.Type) != "") {
			flushScrubbers()
			msg := strings.TrimSpace(chunk.Error.Message)
			if msg == "" {
				msg = strings.TrimSpace(chunk.Error.Type)
			}
			return res, fmt.Errorf("upstream SSE error: %s", c.scrub(msg))
		}
		if chunk.Model != "" {
			res.ModelID = chunk.Model
		}
		if chunk.Usage != nil {
			if u := chunk.Usage.toTokenUsage(); !u.IsZero() {
				res.Usage = u
			}
		}
		for _, ch := range chunk.Choices {
			if ch.FinishReason != nil && strings.TrimSpace(*ch.FinishReason) != "" {
				sawFinish = true
				lastFinishReason = normalizeLLMStopReason(*ch.FinishReason)
			}
			if ch.Delta.ReasoningContent != "" {
				if clean := reasonScrub.Push(ch.Delta.ReasoningContent); clean != "" {
					res.Reasoning += clean
					if onDelta != nil {
						onDelta("reasoning", clean)
					}
				}
			}
			if ch.Delta.Content != "" {
				if clean := textScrub.Push(ch.Delta.Content); clean != "" {
					res.Text += clean
					if onDelta != nil {
						onDelta("text", clean)
					}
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

	flushScrubbers()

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
		if strings.TrimSpace(tc.ID) == "" {
			tc.ID = fmt.Sprintf("call_%d", idx)
		}
		if canonicalToolName(tc.Name) != "vps_create_host" {
			tc.Arguments = c.scrub(tc.Arguments)
		}
		res.ToolCalls = append(res.ToolCalls, tc)
	}

	res.StopReason = lastFinishReason
	if !sawDone && !sawFinish {
		// Accept clean EOF from OpenAI-compatible proxies that omit `data: [DONE]` / `finish_reason`
		// ONLY when we received substantive valid output (and every tool call has valid JSON args).
		hasValidOutput := strings.TrimSpace(res.Text) != ""
		if len(res.ToolCalls) > 0 {
			for _, tc := range res.ToolCalls {
				trimmedArgs := strings.TrimSpace(tc.Arguments)
				if strings.TrimSpace(tc.Name) == "" || (trimmedArgs != "" && !json.Valid([]byte(trimmedArgs))) {
					return res, errors.New("SSE stream dropped unexpectedly before completion")
				}
			}
			hasValidOutput = true
		}
		if !hasValidOutput {
			return res, errors.New("SSE stream dropped unexpectedly before completion")
		}
		if res.StopReason == "" {
			res.StopReason = "stop"
		}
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
			for i, tc := range m.ToolCalls {
				// Anthropic API strictly requires tool_use.input to be a JSON object!
				inp := map[string]any{}
				if strings.TrimSpace(tc.Arguments) != "" {
					var parsedObj map[string]any
					if uerr := json.Unmarshal([]byte(tc.Arguments), &parsedObj); uerr == nil && parsedObj != nil {
						inp = parsedObj
					}
				}
				tcID := strings.TrimSpace(tc.ID)
				if tcID == "" {
					tcID = fmt.Sprintf("toolu_%d", i)
				}
				blocks = append(blocks, map[string]any{
					"type":  "tool_use",
					"id":    tcID,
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

	// Wave 27: Attach Anthropic ephemeral prompt cache breakpoint on the penultimate message
	// so multi-turn chats and multi-round tool loops cache the entire stable prefix.
	if len(anthMsgs) >= 2 {
		attachAnthropicMessageCacheControl(anthMsgs[len(anthMsgs)-2])
	}

	payload := map[string]any{
		"model":    model,
		"stream":   true,
		"messages": anthMsgs,
	}
	if sysBlocks := buildAnthropicSystemBlocks(sysParts); len(sysBlocks) > 0 {
		payload["system"] = sysBlocks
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
		anthTools[len(anthTools)-1]["cache_control"] = map[string]any{"type": "ephemeral"}
		payload["tools"] = anthTools
	}

	secret, err := c.resolveSecretHeader(ctx, cand)
	if err != nil {
		return LLMTurnResult{}, err
	}

	tiers := anthropicMaxTokensTiers
	if len(tiers) == 0 {
		tiers = []int{16384, 8192, 4096}
	}
	var resp *http.Response
	for idx, maxTok := range tiers {
		payload["max_tokens"] = maxTok
		bodyBytes, merr := json.Marshal(payload)
		if merr != nil {
			return LLMTurnResult{}, merr
		}
		req, rerr := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(bodyBytes))
		if rerr != nil {
			return LLMTurnResult{}, rerr
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "text/event-stream")
		req.Header.Set("anthropic-version", "2023-06-01")
		if secret != "" {
			req.Header.Set("x-api-key", secret)
		}

		curResp, derr := c.httpClient.Do(req)
		if derr != nil {
			return LLMTurnResult{}, derr
		}
		if curResp.StatusCode >= 200 && curResp.StatusCode < 300 {
			resp = curResp
			break
		}
		errBody, _ := io.ReadAll(io.LimitReader(curResp.Body, 4096))
		_ = curResp.Body.Close()
		errStr := strings.TrimSpace(string(errBody))
		if idx+1 < len(tiers) && isAnthropicMaxTokensError(curResp.StatusCode, errStr) {
			continue
		}
		return LLMTurnResult{}, &httpStatusError{
			statusCode: curResp.StatusCode,
			body:       c.scrub(errStr),
		}
	}
	if resp == nil {
		return LLMTurnResult{}, errors.New("anthropic request failed without HTTP response")
	}
	defer resp.Body.Close()

	res := LLMTurnResult{ProviderID: cand.id, ModelID: model}
	if strings.Contains(strings.ToLower(resp.Header.Get("Content-Type")), "application/json") {
		// Non-stream fallback Anthropic JSON response (bounded with io.LimitReader)
		var j struct {
			Model      string `json:"model"`
			StopReason string `json:"stop_reason"`
			Error      *struct {
				Type    string `json:"type"`
				Message string `json:"message"`
			} `json:"error"`
			Usage   *anthropicUsagePayload `json:"usage"`
			Content []struct {
				Type     string          `json:"type"`
				Text     string          `json:"text"`
				Thinking string          `json:"thinking"`
				ID       string          `json:"id"`
				Name     string          `json:"name"`
				Input    json.RawMessage `json:"input"`
			} `json:"content"`
		}
		if err := json.NewDecoder(io.LimitReader(resp.Body, llmMaxNonStreamRespBytes)).Decode(&j); err != nil {
			return res, err
		}
		if j.Error != nil && strings.TrimSpace(j.Error.Message) != "" {
			return res, fmt.Errorf("upstream Anthropic error: %s", c.scrub(j.Error.Message))
		}
		if j.Model != "" {
			res.ModelID = j.Model
		}
		if sr := normalizeLLMStopReason(j.StopReason); sr != "" {
			res.StopReason = sr
		}
		if j.Usage != nil {
			res.Usage = j.Usage.toTokenUsage()
		}
		for i, blk := range j.Content {
			switch blk.Type {
			case "thinking":
				clean := c.scrub(blk.Thinking)
				res.Reasoning += clean
				if clean != "" && onDelta != nil {
					onDelta("reasoning", clean)
				}
			case "text":
				clean := c.scrub(blk.Text)
				res.Text += clean
				if clean != "" && onDelta != nil {
					onDelta("text", clean)
				}
			case "tool_use":
				args := strings.TrimSpace(string(blk.Input))
				if args == "" || args == "null" {
					args = "{}"
				}
				if canonicalToolName(blk.Name) != "vps_create_host" {
					args = c.scrub(args)
				}
				tcID := strings.TrimSpace(blk.ID)
				if tcID == "" {
					tcID = fmt.Sprintf("toolu_%d", i)
				}
				res.ToolCalls = append(res.ToolCalls, LLMToolCall{
					ID:        tcID,
					Name:      blk.Name,
					Arguments: args,
				})
			}
		}
		return res, nil
	}

	idleBody := newIdleTimeoutReadCloser(resp.Body, llmStreamIdleTimeout)
	scanner := bufio.NewScanner(idleBody)
	scanner.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)

	reasonScrub := vault.NewStreamScrubber(c.vault)
	textScrub := vault.NewStreamScrubber(c.vault)
	flushScrubbers := func() {
		if tail := reasonScrub.Flush(); tail != "" {
			res.Reasoning += tail
			if onDelta != nil {
				onDelta("reasoning", tail)
			}
		}
		if tail := textScrub.Flush(); tail != "" {
			res.Text += tail
			if onDelta != nil {
				onDelta("text", tail)
			}
		}
	}

	blocks := make(map[int]*LLMToolCall)
	sawStop := false
	var anthUsage anthropicUsagePayload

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
			Type  string `json:"type"`
			Index int    `json:"index"`
			Error *struct {
				Type    string `json:"type"`
				Message string `json:"message"`
			} `json:"error"`
			Message *struct {
				Model      string                 `json:"model"`
				StopReason string                 `json:"stop_reason"`
				Usage      *anthropicUsagePayload `json:"usage"`
			} `json:"message"`
			Usage        *anthropicUsagePayload `json:"usage"`
			ContentBlock struct {
				Type  string          `json:"type"`
				ID    string          `json:"id"`
				Name  string          `json:"name"`
				Input json.RawMessage `json:"input"`
			} `json:"content_block"`
			Delta struct {
				Type        string `json:"type"`
				Text        string `json:"text"`
				Thinking    string `json:"thinking"`
				PartialJSON string `json:"partial_json"`
				StopReason  string `json:"stop_reason"`
			} `json:"delta"`
		}
		if err := json.Unmarshal([]byte(dataStr), &ev); err != nil {
			continue
		}
		switch ev.Type {
		case "message_start":
			if ev.Message != nil {
				if ev.Message.Model != "" {
					res.ModelID = ev.Message.Model
				}
				if sr := normalizeLLMStopReason(ev.Message.StopReason); sr != "" {
					res.StopReason = sr
				}
				if ev.Message.Usage != nil {
					anthUsage.merge(*ev.Message.Usage)
				}
			}
		case "message_delta":
			if ev.Usage != nil {
				anthUsage.merge(*ev.Usage)
			}
			if sr := normalizeLLMStopReason(ev.Delta.StopReason); sr != "" {
				res.StopReason = sr
			}
		case "error":
			flushScrubbers()
			msg := "anthropic stream error"
			if ev.Error != nil {
				if strings.TrimSpace(ev.Error.Message) != "" {
					msg = strings.TrimSpace(ev.Error.Message)
				} else if strings.TrimSpace(ev.Error.Type) != "" {
					msg = strings.TrimSpace(ev.Error.Type)
				}
			}
			return res, fmt.Errorf("upstream Anthropic SSE error: %s", c.scrub(msg))
		case "content_block_start":
			if ev.ContentBlock.Type == "tool_use" {
				initArgs := ""
				if trimmed := strings.TrimSpace(string(ev.ContentBlock.Input)); trimmed != "" && trimmed != "{}" && trimmed != "null" {
					initArgs = trimmed
				}
				blocks[ev.Index] = &LLMToolCall{
					ID:        ev.ContentBlock.ID,
					Name:      ev.ContentBlock.Name,
					Arguments: initArgs,
				}
			}
		case "content_block_delta":
			switch ev.Delta.Type {
			case "thinking_delta":
				if clean := reasonScrub.Push(ev.Delta.Thinking); clean != "" {
					res.Reasoning += clean
					if onDelta != nil {
						onDelta("reasoning", clean)
					}
				}
			case "text_delta":
				if clean := textScrub.Push(ev.Delta.Text); clean != "" {
					res.Text += clean
					if onDelta != nil {
						onDelta("text", clean)
					}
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

	flushScrubbers()
	res.Usage = anthUsage.toTokenUsage()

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
		if strings.TrimSpace(tc.ID) == "" {
			tc.ID = fmt.Sprintf("toolu_%d", idx)
		}
		if canonicalToolName(tc.Name) != "vps_create_host" {
			tc.Arguments = c.scrub(tc.Arguments)
		}
		res.ToolCalls = append(res.ToolCalls, tc)
	}
	if !sawStop {
		// Accept clean EOF from Anthropic-compatible proxies that omit `message_stop`
		// after already delivering valid text/reasoning/tool output (or hitting max_tokens).
		hasValidOutput := res.StopReason == "length" || strings.TrimSpace(res.Text) != "" || strings.TrimSpace(res.Reasoning) != ""
		if len(res.ToolCalls) > 0 {
			for _, tc := range res.ToolCalls {
				trimmedArgs := strings.TrimSpace(tc.Arguments)
				if strings.TrimSpace(tc.Name) == "" || (trimmedArgs != "" && !json.Valid([]byte(trimmedArgs))) {
					if res.StopReason != "length" {
						return res, errors.New("Anthropic SSE stream dropped unexpectedly before message_stop")
					}
				}
			}
			hasValidOutput = true
		}
		if !hasValidOutput {
			return res, errors.New("Anthropic SSE stream dropped unexpectedly before message_stop")
		}
	}
	return res, nil
}

type anthropicUsagePayload struct {
	InputTokens              int `json:"input_tokens"`
	OutputTokens             int `json:"output_tokens"`
	CacheCreationInputTokens int `json:"cache_creation_input_tokens"`
	CacheReadInputTokens     int `json:"cache_read_input_tokens"`
}

func (u *anthropicUsagePayload) merge(other anthropicUsagePayload) {
	if other.InputTokens > 0 {
		u.InputTokens = other.InputTokens
	}
	if other.OutputTokens > 0 {
		u.OutputTokens = other.OutputTokens
	}
	if other.CacheCreationInputTokens > 0 {
		u.CacheCreationInputTokens = other.CacheCreationInputTokens
	}
	if other.CacheReadInputTokens > 0 {
		u.CacheReadInputTokens = other.CacheReadInputTokens
	}
}

func (u anthropicUsagePayload) toTokenUsage() TokenUsage {
	prompt := u.InputTokens + u.CacheCreationInputTokens + u.CacheReadInputTokens
	total := prompt + u.OutputTokens
	return TokenUsage{
		PromptTokens:      prompt,
		CompletionTokens:  u.OutputTokens,
		TotalTokens:       total,
		CachedTokens:      u.CacheReadInputTokens,
		CacheCreateTokens: u.CacheCreationInputTokens,
	}
}

const replyLocalePromptMarker = "\n\nReply locale:"

func buildAnthropicSystemBlocks(sysParts []string) []map[string]any {
	blocks := make([]map[string]any, 0, len(sysParts)+1)
	attachedStatic := false
	for _, part := range sysParts {
		if strings.TrimSpace(part) == "" {
			continue
		}
		if !attachedStatic {
			attachedStatic = true
			if idx := strings.Index(part, replyLocalePromptMarker); idx > 0 {
				staticPart := strings.TrimSpace(part[:idx])
				dynamicPart := strings.TrimSpace(part[idx:])
				if staticPart != "" {
					blocks = append(blocks, map[string]any{
						"type":          "text",
						"text":          staticPart,
						"cache_control": map[string]any{"type": "ephemeral"},
					})
				}
				if dynamicPart != "" {
					blocks = append(blocks, map[string]any{
						"type": "text",
						"text": dynamicPart,
					})
				}
				continue
			}
			blocks = append(blocks, map[string]any{
				"type":          "text",
				"text":          part,
				"cache_control": map[string]any{"type": "ephemeral"},
			})
			continue
		}
		blocks = append(blocks, map[string]any{
			"type": "text",
			"text": part,
		})
	}
	return blocks
}

func attachAnthropicMessageCacheControl(msg map[string]any) {
	if msg == nil {
		return
	}
	cc := map[string]any{"type": "ephemeral"}
	switch content := msg["content"].(type) {
	case string:
		if strings.TrimSpace(content) != "" {
			msg["content"] = []map[string]any{
				{
					"type":          "text",
					"text":          content,
					"cache_control": cc,
				},
			}
		}
	case []map[string]any:
		for i := len(content) - 1; i >= 0; i-- {
			blk := content[i]
			if blk == nil {
				continue
			}
			if typ, _ := blk["type"].(string); typ == "text" {
				if txt, _ := blk["text"].(string); strings.TrimSpace(txt) == "" {
					continue
				}
			}
			blk["cache_control"] = cc
			return
		}
	}
}
