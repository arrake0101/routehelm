package agent

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"routehelm/internal/config"
)

type stubProxyStatusPort struct {
	snap map[string]any
}

func (s stubProxyStatusPort) GetDiagnosticSnapshot(_ context.Context, _ int) (map[string]any, error) {
	return s.snap, nil
}

func TestProxyStatusReadToolReadOnlyAndScrubsClashSecrets(t *testing.T) {
	paths, err := config.ResolveHomePathsAt(t.TempDir())
	if err != nil {
		t.Fatalf("ResolveHomePathsAt: %v", err)
	}
	cfgMgr, err := config.NewManager(paths.SettingsPath)
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	reg := NewCapabilityRegistry(nil, nil, cfgMgr, nil, nil, nil)
	reg.proxyStatusPort = stubProxyStatusPort{
		snap: map[string]any{
			"running":             true,
			"state":               "running",
			"mode":                "rule",
			"activeConnections":   7,
			"antiLoopHostCount":   3,
			"antiLoopProbeDomain": "probe.example.com",
			// Intentionally inject forbidden fields to confirm defensive stripping!
			"clashApiPort":       19090,
			"clashApiSecret":     "SUPER_SECRET_CLASH_BEARER_TOKEN_123456",
			"externalController": "127.0.0.1:19090",
			"kernel": map[string]any{
				"installed": true,
				"version":   "1.14.3",
				"source":    "managed",
			},
			"recentWarnErrorLogs": []map[string]any{
				{"timestamp": "2026-12-04T00:00:00Z", "level": "warn", "payload": "dial timeout"},
			},
		},
	}

	// Tool definition must be exposed when SubscriptionRead is enabled.
	defs := reg.ToolDefinitions(cfgMgr.Get())
	found := false
	for _, d := range defs {
		if d.Name == "proxy_status_read" {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("expected proxy_status_read in ToolDefinitions")
	}

	// Execute tool: must be L0 read-only (no HITL) and strip all Clash API secret/port fields.
	out, err := reg.ExecuteTool(context.Background(), "sess-1", "run-1", nil, LLMToolCall{
		ID:        "tc-1",
		Name:      "proxy_status_read",
		Arguments: `{"logLimit":10}`,
	})
	if err != nil {
		t.Fatalf("ExecuteTool(proxy_status_read): %v", err)
	}
	if !out.ReadOnly || out.PendingHITL != nil {
		t.Fatalf("expected read-only L0 execution with no HITL, got readOnly=%v hitl=%v", out.ReadOnly, out.PendingHITL)
	}
	raw, _ := json.Marshal(out.Result)
	text := string(raw)
	for _, forbidden := range []string{"clashApiPort", "clashApiSecret", "externalController", "SUPER_SECRET_CLASH_BEARER_TOKEN_123456", "19090"} {
		if strings.Contains(text, forbidden) {
			t.Fatalf("proxy_status_read leaked forbidden value %q in %s", forbidden, text)
		}
	}
	if !strings.Contains(text, `"antiLoopHostCount":3`) || !strings.Contains(text, `"activeConnections":7`) {
		t.Fatalf("expected diagnostic fields present, got %s", text)
	}
}
