package agent

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"strings"
	"time"

	"routehelm/internal/config"
)

// ProbeMagpie probes local Magpie endpoints in priority order.
// When ROUTEHELM_MAGPIE_URL is set, only that URL is probed so isolated test fixtures never collide.
func ProbeMagpie(ctx context.Context, cfg config.Settings) MagpieStatus {
	candidates := magpieProbeCandidates(cfg)
	client := &http.Client{Timeout: 1500 * time.Millisecond}

	var lastErr string
	for _, base := range candidates {
		st, ok := probeSingleMagpie(ctx, client, base)
		if ok {
			return st
		}
		if st.Error != "" {
			lastErr = st.Error
		}
	}
	return MagpieStatus{
		Detected: false,
		Endpoint: candidates[0],
		Error:    lastErr,
	}
}

func magpieProbeCandidates(cfg config.Settings) []string {
	if env := strings.TrimSpace(os.Getenv("ROUTEHELM_MAGPIE_URL")); env != "" {
		return []string{normalizeOpenAIBase(env)}
	}
	seen := make(map[string]bool)
	var out []string
	add := func(u string) {
		n := normalizeOpenAIBase(u)
		if n != "" && !seen[n] {
			seen[n] = true
			out = append(out, n)
		}
	}
	for _, p := range cfg.Agent.Providers {
		if p.Kind == "magpie" && strings.TrimSpace(p.Endpoint) != "" {
			add(p.Endpoint)
		}
	}
	add("http://127.0.0.1:4190/v1")
	add("http://127.0.0.1:11435/v1")
	return out
}

func normalizeOpenAIBase(raw string) string {
	u := strings.TrimRight(strings.TrimSpace(raw), "/")
	if u == "" {
		return ""
	}
	if !strings.HasSuffix(u, "/v1") {
		u += "/v1"
	}
	return u
}

func probeSingleMagpie(ctx context.Context, client *http.Client, v1Endpoint string) (MagpieStatus, bool) {
	baseRoot := strings.TrimSuffix(v1Endpoint, "/v1")
	start := time.Now()

	// 1. Try GET /v1/models
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, v1Endpoint+"/models", nil)
	if err != nil {
		return MagpieStatus{Endpoint: v1Endpoint, Error: err.Error()}, false
	}
	resp, err := client.Do(req)
	if err == nil {
		defer resp.Body.Close()
		if resp.StatusCode == http.StatusOK {
			var parsed struct {
				Data []struct {
					ID string `json:"id"`
				} `json:"data"`
			}
			_ = json.NewDecoder(resp.Body).Decode(&parsed)
			models := make([]string, 0, len(parsed.Data))
			for _, m := range parsed.Data {
				if m.ID != "" {
					models = append(models, m.ID)
				}
			}
			if len(models) == 0 {
				models = []string{"magpie-default"}
			}
			return MagpieStatus{
				Detected:  true,
				Endpoint:  v1Endpoint,
				Models:    models,
				LatencyMs: time.Since(start).Milliseconds(),
			}, true
		}
	}

	// 2. Fallback to GET /health
	hReq, herr := http.NewRequestWithContext(ctx, http.MethodGet, baseRoot+"/health", nil)
	if herr != nil {
		return MagpieStatus{Endpoint: v1Endpoint, Error: herr.Error()}, false
	}
	hResp, herr := client.Do(hReq)
	if herr != nil {
		if err != nil {
			return MagpieStatus{Endpoint: v1Endpoint, Error: err.Error()}, false
		}
		return MagpieStatus{Endpoint: v1Endpoint, Error: herr.Error()}, false
	}
	defer hResp.Body.Close()
	if hResp.StatusCode == http.StatusOK {
		return MagpieStatus{
			Detected:  true,
			Endpoint:  v1Endpoint,
			Models:    []string{"magpie-default"},
			LatencyMs: time.Since(start).Milliseconds(),
		}, true
	}
	return MagpieStatus{Endpoint: v1Endpoint, Error: hResp.Status}, false
}
