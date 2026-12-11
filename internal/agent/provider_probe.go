package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"routehelm/internal/netsec"
	"routehelm/internal/updater"
)

// ProviderModelProbeInput describes an ad-hoc "does this endpoint+key work, and
// what models does it serve?" check performed before a provider is saved.
//
// APIKey is transient plaintext typed by the user in the settings form. It is
// never persisted here: the caller stores it in Vault first and passes SecretRef
// once the provider is actually saved. Exactly one of APIKey / SecretRef is used.
type ProviderModelProbeInput struct {
	// Endpoint accepts either a bare base ("https://api.openai.com") or one that
	// already ends in /v1, with or without a trailing slash.
	Endpoint string `json:"endpoint"`
	// Kind selects the auth header dialect: "anthropic-compat" uses
	// x-api-key + anthropic-version, everything else uses Authorization: Bearer.
	Kind string `json:"kind"`
	// APIKey is optional transient plaintext. Probe works without it for
	// unauthenticated gateways.
	APIKey string `json:"apiKey,omitempty"`
	// SecretRef is an alternative to APIKey, resolved from Vault in-memory.
	SecretRef string `json:"secretRef,omitempty"`
}

// ProviderModelProbeResult is the scrubbed outcome of a probe. It never carries
// the API key or any Authorization value back to the caller.
type ProviderModelProbeResult struct {
	OK        bool     `json:"ok"`
	Endpoint  string   `json:"endpoint"`  // normalized base actually queried
	ModelsURL string   `json:"modelsUrl"` // full URL queried (safe: no credentials)
	Models    []string `json:"models"`
	LatencyMs int64    `json:"latencyMs"`
	// AuthUsed reports which header dialect was sent, never the value.
	AuthUsed string `json:"authUsed"`
	Error    string   `json:"error,omitempty"`
	// Hint is a human-readable diagnostic when OK is false.
	Hint string `json:"hint,omitempty"`
}

const (
	providerProbeTimeout  = 12 * time.Second
	providerProbeMaxBytes = 8 * 1024 * 1024
)

// normalizeProviderBase turns a user-typed endpoint into the base URL the agent
// runtime actually calls. OpenAI-compatible endpoints get a /v1 suffix appended
// when absent (mirroring normalizeOpenAIBase); Anthropic endpoints keep whatever
// the user typed because anthropic-compat gateways commonly expose /v1 too.
func normalizeProviderBase(raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", errors.New("endpoint is required")
	}
	u, err := netsec.ValidatePublicURL(trimmed, true)
	if err != nil {
		return "", err
	}
	base := strings.TrimRight(u.String(), "/")
	if !strings.HasSuffix(strings.ToLower(base), "/v1") {
		base += "/v1"
	}
	return base, nil
}

// ProbeProviderModels queries GET {base}/models for an OpenAI-compatible or
// Anthropic-compatible provider, so the settings form can replace the hand-typed
// comma-separated model list with a real one.
func (m *Manager) ProbeProviderModels(ctx context.Context, in ProviderModelProbeInput) ProviderModelProbeResult {
	base, err := normalizeProviderBase(in.Endpoint)
	if err != nil {
		return ProviderModelProbeResult{Error: m.scrubText(err.Error()), Hint: "invalid_endpoint"}
	}
	modelsURL := base + "/models"

	secret := strings.TrimSpace(in.APIKey)
	if secret == "" && strings.TrimSpace(in.SecretRef) != "" {
		if m.vault == nil {
			return ProviderModelProbeResult{Error: "vault unavailable to resolve provider secretRef"}
		}
		payload, _, rerr := m.vault.Resolve(ctx, strings.TrimSpace(in.SecretRef))
		if rerr != nil {
			return ProviderModelProbeResult{
				Endpoint: base,
				ModelsURL: modelsURL,
				Error:     m.scrubText("resolve provider secret: " + rerr.Error()),
			}
		}
		secret = payload.Secret
	}

	kind := strings.ToLower(strings.TrimSpace(in.Kind))
	authUsed := "none"
	if secret != "" {
		if kind == "anthropic-compat" {
			authUsed = "x-api-key"
		} else {
			authUsed = "bearer"
		}
	}

	// allowLoopback=true: local gateways (Ollama, LM Studio, Magpie) are a normal
	// use case for this app. The SSRF guard still rejects private/metadata ranges.
	client := netsec.NewSafeHTTPClient(providerProbeTimeout, true, nil, func(req *http.Request, via []*http.Request) error {
		if len(via) >= 3 {
			return errors.New("stopped after 3 redirects during provider probe")
		}
		return nil
	})

	start := time.Now()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, modelsURL, nil)
	if err != nil {
		return ProviderModelProbeResult{Endpoint: base, ModelsURL: modelsURL, Error: m.scrubText(err.Error())}
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "RouteHelm-Agent/"+updater.CurrentAppVersion())
	if secret != "" {
		if kind == "anthropic-compat" {
			req.Header.Set("x-api-key", secret)
			req.Header.Set("anthropic-version", "2023-06-01")
		} else {
			req.Header.Set("Authorization", "Bearer "+secret)
		}
	}

	resp, err := client.Do(req)
	if err != nil {
		out := ProviderModelProbeResult{
			Endpoint:  base,
			ModelsURL: modelsURL,
			AuthUsed:  authUsed,
			LatencyMs: time.Since(start).Milliseconds(),
			Error:     m.scrubText(redactProbeSecret(err.Error(), secret)),
		}
		if strings.Contains(strings.ToLower(err.Error()), "ssrf") {
			out.Hint = "ssrf_blocked"
		} else {
			out.Hint = "network_error"
		}
		return out
	}
	defer resp.Body.Close()

	latency := time.Since(start).Milliseconds()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		out := ProviderModelProbeResult{
			Endpoint:  base,
			ModelsURL: modelsURL,
			AuthUsed:  authUsed,
			LatencyMs: latency,
			Error:     m.scrubText(redactProbeSecret(fmt.Sprintf("HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(body))), secret)),
		}
		switch {
		case resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden:
			out.Hint = "auth_rejected"
		case resp.StatusCode == http.StatusNotFound:
			out.Hint = "models_endpoint_not_found"
		default:
			out.Hint = "http_error"
		}
		return out
	}

	models, perr := parseProviderModels(resp.Body)
	if perr != nil {
		return ProviderModelProbeResult{
			Endpoint:  base,
			ModelsURL: modelsURL,
			AuthUsed:  authUsed,
			LatencyMs: latency,
			Error:     m.scrubText(redactProbeSecret(perr.Error(), secret)),
			Hint:      "malformed_response",
		}
	}
	return ProviderModelProbeResult{
		OK:        true,
		Endpoint:  base,
		ModelsURL: modelsURL,
		Models:    models,
		LatencyMs: latency,
		AuthUsed:  authUsed,
	}
}

// redactProbeSecret replaces any occurrence of the probe's own credential in an
// outgoing message. The vault scrubber is layered on top elsewhere, but it is not
// enough here: a nil/unavailable vault degrades scrubbing to identity, and some
// gateways echo the submitted key back inside a 401 body. That body would then be
// rendered in the settings UI, so the probe must strip its own secret first.
func redactProbeSecret(text, secret string) string {
	secret = strings.TrimSpace(secret)
	if secret == "" || strings.TrimSpace(text) == "" {
		return text
	}
	out := strings.ReplaceAll(text, secret, "[REDACTED]")
	// Also catch common JSON-escaped renderings of the same value.
	if escaped, err := json.Marshal(secret); err == nil {
		var quoted string
		if json.Unmarshal(escaped, &quoted) == nil && quoted != secret {
			out = strings.ReplaceAll(out, quoted, "[REDACTED]")
		}
	}
	if mid := len(secret) / 2; mid > 3 {
		// Last-resort guard against partial echo (some proxies truncate bodies).
		out = strings.ReplaceAll(out, secret[:mid], "[REDACTED")
	}
	return out
}

// parseProviderModels accepts the three shapes seen in the wild:
//   - OpenAI:    {"object":"list","data":[{"id":"gpt-4o"},...]}
//   - Anthropic: {"data":[{"id":"claude-sonnet-4",...}],"has_more":false}
//   - Bare:      [{"id":"..."}] or {"models":["a","b"]}
func parseProviderModels(body io.Reader) ([]string, error) {
	raw, err := io.ReadAll(io.LimitReader(body, providerProbeMaxBytes))
	if err != nil {
		return nil, err
	}
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" {
		return nil, errors.New("empty response body")
	}

	var openAI struct {
		Object string `json:"object"`
		Data   []struct {
			ID string `json:"id"`
		} `json:"data"`
		Models []string `json:"models"`
	}
	if err := json.Unmarshal(raw, &openAI); err == nil && (openAI.Data != nil || openAI.Models != nil || openAI.Object == "list") {
		return dedupeNonEmpty(collectIDs(openAI.Data), openAI.Models), nil
	}

	var bare []struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(raw, &bare); err == nil && len(bare) > 0 {
		ids := make([]string, 0, len(bare))
		for _, m := range bare {
			ids = append(ids, m.ID)
		}
		return dedupeNonEmpty(ids, nil), nil
	}

	return nil, fmt.Errorf("unrecognized models response (first 200 bytes: %s)", truncateForError(trimmed, 200))
}

func collectIDs(data []struct {
	ID string `json:"id"`
}) []string {
	ids := make([]string, 0, len(data))
	for _, m := range data {
		ids = append(ids, m.ID)
	}
	return ids
}

func dedupeNonEmpty(groups ...[]string) []string {
	seen := make(map[string]bool)
	out := make([]string, 0)
	for _, group := range groups {
		for _, raw := range group {
			id := strings.TrimSpace(raw)
			if id == "" || seen[id] {
				continue
			}
			seen[id] = true
			out = append(out, id)
		}
	}
	return out
}

func truncateForError(s string, limit int) string {
	if len(s) <= limit {
		return s
	}
	return s[:limit] + "..."
}
