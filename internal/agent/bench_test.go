package agent

import (
	"testing"

	"routehelm/internal/config"
)

var benchAgentSink int

func benchAllCapabilitiesSettings() config.Settings {
	cfg := config.DefaultSettings()
	cfg.Agent.Capabilities = config.AgentCapabilities{
		UINav:              true,
		SettingsPatch:      true,
		VPSRead:            true,
		VPSManage:          true,
		VaultInput:         true,
		LogSearch:          true,
		WorkflowEdit:       true,
		WorkflowDispatch:   true,
		SSHExec:            true,
		SFTPTransfer:       true,
		APIConnectors:      true,
		SubscriptionRead:   true,
		SubscriptionManage: true,
	}
	return cfg
}

func BenchmarkCapabilityRegistry_ToolDefinitions_Cold(b *testing.B) {
	cfg := benchAllCapabilitiesSettings()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		reg := NewCapabilityRegistry(nil, nil, nil, nil, nil, nil)
		defs := reg.ToolDefinitions(cfg)
		if len(defs) < 25 {
			b.Fatalf("expected >= 25 tool definitions, got %d", len(defs))
		}
		benchAgentSink += len(defs)
	}
}

func BenchmarkSanitizeToolCallArgs_NestedPayload(b *testing.B) {
	args := map[string]any{
		"hostId":      "host-jp-01",
		"name":        "JP Edge",
		"password":    "super-secret-password-value",
		"privateKey":  "-----BEGIN OPENSSH PRIVATE KEY-----\nabc123\n-----END OPENSSH PRIVATE KEY-----",
		"command":     "systemctl status sing-box",
		"headers":     map[string]any{"Authorization": "Bearer tok_12345", "Accept": "application/json"},
		"tags":        []any{"edge", "jp", "reality"},
		"nestedItems": []any{map[string]any{"token": "cf_tok_999", "region": "JP"}},
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		out := sanitizeToolCallArgs(nil, "vps_create_host", args)
		if len(out) == 0 {
			b.Fatalf("expected non-empty sanitized args")
		}
		benchAgentSink += len(out)
	}
}
