package agent

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func probeTestManager() *Manager {
	// ProbeProviderModels only needs scrubText to work; a nil vault degrades to
	// identity scrubbing, which is exactly what we want for endpoint-only tests.
	return &Manager{}
}

func TestNormalizeProviderBaseAddsV1AndTrimsSlash(t *testing.T) {
	cases := []struct{ in, want string }{
		{"https://api.openai.com", "https://api.openai.com/v1"},
		{"https://api.openai.com/", "https://api.openai.com/v1"},
		{"https://api.openai.com/v1", "https://api.openai.com/v1"},
		{"https://api.openai.com/v1/", "https://api.openai.com/v1"},
		{"  https://api.example.com  ", "https://api.example.com/v1"},
	}
	for _, tc := range cases {
		got, err := normalizeProviderBase(tc.in)
		if err != nil {
			t.Fatalf("normalizeProviderBase(%q) error: %v", tc.in, err)
		}
		if got != tc.want {
			t.Fatalf("normalizeProviderBase(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestNormalizeProviderBaseRejectsBadInput(t *testing.T) {
	bad := []string{
		"",
		"ftp://api.example.com",
		"not-a-url",
		"http://198.51.100.7/v1", // documentation IP is not routable
	}
	for _, in := range bad {
		if got, err := normalizeProviderBase(in); err == nil {
			t.Fatalf("normalizeProviderBase(%q) unexpectedly succeeded -> %q", in, got)
		}
	}
	// Loopback must be allowed: local gateways are a first-class use case.
	if _, err := normalizeProviderBase("http://127.0.0.1:11434"); err != nil {
		t.Fatalf("loopback endpoint should be allowed, got %v", err)
	}
}

func TestProbeProviderModelsOpenAIShapeAndBearerAuth(t *testing.T) {
	var gotAuth, gotPath string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		gotPath = r.URL.Path
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"object": "list",
			"data": []map[string]string{
				{"id": "gpt-4o"},
				{"id": "gpt-4o-mini"},
				{"id": "gpt-4o"}, // duplicate must be collapsed
				{"id": "  "},     // blank must be dropped
			},
		})
	}))
	defer srv.Close()

	res := probeTestManager().ProbeProviderModels(context.Background(), ProviderModelProbeInput{
		Endpoint: srv.URL,
		Kind:     "openai-compat",
		APIKey:   "sk-test-123",
	})
	if !res.OK {
		t.Fatalf("probe failed: %+v", res)
	}
	if gotPath != "/v1/models" {
		t.Fatalf("requested path = %q, want /v1/models", gotPath)
	}
	if gotAuth != "Bearer sk-test-123" {
		t.Fatalf("Authorization = %q, want Bearer sk-test-123", gotAuth)
	}
	if res.AuthUsed != "bearer" {
		t.Fatalf("AuthUsed = %q, want bearer", res.AuthUsed)
	}
	want := []string{"gpt-4o", "gpt-4o-mini"}
	if len(res.Models) != len(want) {
		t.Fatalf("models = %v, want %v", res.Models, want)
	}
	for i := range want {
		if res.Models[i] != want[i] {
			t.Fatalf("models = %v, want %v", res.Models, want)
		}
	}
}

func TestProbeProviderModelsAnthropicUsesXAPIKey(t *testing.T) {
	var gotKey, gotVersion, gotAuth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotKey = r.Header.Get("x-api-key")
		gotVersion = r.Header.Get("anthropic-version")
		gotAuth = r.Header.Get("Authorization")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"data": []map[string]string{{"id": "claude-sonnet-4"}, {"id": "claude-opus-4"}},
		})
	}))
	defer srv.Close()

	res := probeTestManager().ProbeProviderModels(context.Background(), ProviderModelProbeInput{
		Endpoint: srv.URL + "/v1",
		Kind:     "anthropic-compat",
		APIKey:   "sk-ant-xyz",
	})
	if !res.OK {
		t.Fatalf("probe failed: %+v", res)
	}
	if gotKey != "sk-ant-xyz" {
		t.Fatalf("x-api-key = %q", gotKey)
	}
	if gotVersion != "2023-06-01" {
		t.Fatalf("anthropic-version = %q", gotVersion)
	}
	if gotAuth != "" {
		t.Fatalf("Authorization must stay empty for anthropic-compat, got %q", gotAuth)
	}
	if res.AuthUsed != "x-api-key" {
		t.Fatalf("AuthUsed = %q, want x-api-key", res.AuthUsed)
	}
	if len(res.Models) != 2 || res.Models[0] != "claude-sonnet-4" {
		t.Fatalf("models = %v", res.Models)
	}
}

func TestProbeProviderModelsFailureDiagnostics(t *testing.T) {
	cases := []struct {
		name       string
		status     int
		body       string
		wantHint   string
		wantStatus string
	}{
		{"unauthorized", http.StatusUnauthorized, `{"error":"bad key"}`, "auth_rejected", "HTTP 401"},
		{"forbidden", http.StatusForbidden, `{"error":"no"}`, "auth_rejected", "HTTP 403"},
		{"missing models route", http.StatusNotFound, `not found`, "models_endpoint_not_found", "HTTP 404"},
		{"server error", http.StatusInternalServerError, `boom`, "http_error", "HTTP 500"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(tc.status)
				_, _ = w.Write([]byte(tc.body))
			}))
			defer srv.Close()

			res := probeTestManager().ProbeProviderModels(context.Background(), ProviderModelProbeInput{
				Endpoint: srv.URL,
				Kind:     "openai-compat",
			})
			if res.OK {
				t.Fatalf("expected failure, got %+v", res)
			}
			if res.Hint != tc.wantHint {
				t.Fatalf("Hint = %q, want %q", res.Hint, tc.wantHint)
			}
			if !strings.Contains(res.Error, tc.wantStatus) {
				t.Fatalf("Error = %q, want it to contain %q", res.Error, tc.wantStatus)
			}
		})
	}
}

func TestProbeProviderModelsMalformedPayload(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`<html>definitely not json</html>`))
	}))
	defer srv.Close()

	res := probeTestManager().ProbeProviderModels(context.Background(), ProviderModelProbeInput{
		Endpoint: srv.URL,
		Kind:     "openai-compat",
	})
	if res.OK {
		t.Fatalf("expected malformed response to fail, got %+v", res)
	}
	if res.Hint != "malformed_response" {
		t.Fatalf("Hint = %q, want malformed_response", res.Hint)
	}
}

func TestProbeProviderModelsEmptyListIsStillOK(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"object": "list", "data": []map[string]string{}})
	}))
	defer srv.Close()

	res := probeTestManager().ProbeProviderModels(context.Background(), ProviderModelProbeInput{
		Endpoint: srv.URL,
		Kind:     "openai-compat",
	})
	if !res.OK {
		t.Fatalf("empty model list should still be a successful probe: %+v", res)
	}
	if len(res.Models) != 0 {
		t.Fatalf("models = %v, want empty", res.Models)
	}
}

func TestProbeProviderModelsBareArrayShape(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode([]map[string]string{{"id": "m-a"}, {"id": "m-b"}})
	}))
	defer srv.Close()

	res := probeTestManager().ProbeProviderModels(context.Background(), ProviderModelProbeInput{
		Endpoint: srv.URL,
	})
	if !res.OK || len(res.Models) != 2 {
		t.Fatalf("bare array shape not parsed: %+v", res)
	}
}

func TestProbeProviderModelsModelsKeyShape(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"models": []string{"x", "y", "x"}})
	}))
	defer srv.Close()

	res := probeTestManager().ProbeProviderModels(context.Background(), ProviderModelProbeInput{
		Endpoint: srv.URL,
	})
	if !res.OK || len(res.Models) != 2 || res.Models[0] != "x" || res.Models[1] != "y" {
		t.Fatalf("models-key shape not parsed/deduped: %+v", res)
	}
}

func TestProbeProviderModelsTimesOutInsteadOfHanging(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(2 * time.Second)
	}))
	defer srv.Close()

	start := time.Now()
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	res := probeTestManager().ProbeProviderModels(ctx, ProviderModelProbeInput{
		Endpoint: srv.URL,
	})
	if res.OK {
		t.Fatalf("expected timeout failure, got %+v", res)
	}
	if elapsed := time.Since(start); elapsed > 1500*time.Millisecond {
		t.Fatalf("probe ignored the context deadline (took %v)", elapsed)
	}
}

func TestProbeProviderModelsNeverEchoesSecret(t *testing.T) {
	const secret = "sk-super-secret-value-999"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"error":"invalid key ` + secret + `"}`))
	}))
	defer srv.Close()

	res := probeTestManager().ProbeProviderModels(context.Background(), ProviderModelProbeInput{
		Endpoint: srv.URL,
		Kind:     "openai-compat",
		APIKey:   secret,
	})
	if strings.Contains(res.Error, secret) {
		t.Fatalf("probe result leaked the API key: %q", res.Error)
	}
}
