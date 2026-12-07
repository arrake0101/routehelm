package agent

import (
	"context"
	"encoding/json"
	"path/filepath"
	"reflect"
	"sync"
	"testing"

	"routehelm/internal/config"
	"routehelm/internal/store"
	"routehelm/internal/vault"
)

func openPerfTestVault(t *testing.T, secrets ...string) *vault.Vault {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "state.db"))
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	v, err := vault.OpenWithKey(st.DB(), []byte("0123456789abcdef0123456789abcdef"))
	if err != nil {
		t.Fatalf("vault.OpenWithKey: %v", err)
	}
	for _, sec := range secrets {
		if _, err := v.Store(context.Background(), vault.ScopeSecret, "perf-test", vault.KindAPIKey, vault.SecretPayload{Secret: sec}); err != nil {
			t.Fatalf("vault.Store: %v", err)
		}
	}
	return v
}

func toolNames(defs []LLMToolDef) []string {
	out := make([]string, len(defs))
	for i, d := range defs {
		out[i] = d.Name
	}
	return out
}

func TestToolDefinitions_ParityAndLiveInvalidation(t *testing.T) {
	reg := NewCapabilityRegistry(nil, nil, nil, nil, nil, nil)

	allOffCfg := config.DefaultSettings()
	allOffCfg.Agent.Capabilities = config.AgentCapabilities{}
	wantAlwaysOn := []string{"read_skill", "updater_check", "system_init_check", "session_rename"}
	if got := toolNames(reg.ToolDefinitions(allOffCfg)); !reflect.DeepEqual(got, wantAlwaysOn) {
		t.Fatalf("all-off tools mismatch:\ngot:  %v\nwant: %v", got, wantAlwaysOn)
	}

	allOnCfg := benchAllCapabilitiesSettings()
	allOnDefs := reg.ToolDefinitions(allOnCfg)
	wantAllOn := []string{
		"ui_nav",
		"settings_patch",
		"vps_facts_read",
		"probe_doh",
		"vps_create_host",
		"vps_update_host",
		"vps_rotate_credential",
		"vault_request_secret",
		"logs_search",
		"flow_list",
		"flow_inspect",
		"flow_runs_read",
		"flow_upsert",
		"flow_run",
		"multihost_exec",
		"ssh_exec",
		"sftp_read",
		"sftp_write",
		"doc_fetch",
		"connector_register",
		"connector_http_call",
		"connector_save_skill",
		"connector_update_endpoints",
		"probe_telemetry_read",
		"vps_direct_nic_probe",
		"probe_hub_manage",
		"sub_overview_read",
		"sub_preview_compile",
		"sub_source_manage",
		"sub_node_manage",
		"sub_routing_save",
		"sub_profile_publish",
		"sub_route_test",
		"terminal_snippet_manage",
		"sftp_chmod",
		"proxy_status_read",
		"speedtest_run",
		"speedtest_logs_read",
		"route_trace_run",
		"read_skill",
		"updater_check",
		"system_init_check",
		"session_rename",
	}
	if got := toolNames(allOnDefs); !reflect.DeepEqual(got, wantAllOn) {
		t.Fatalf("all-on tools mismatch:\ngot:  %v\nwant: %v", got, wantAllOn)
	}
	for _, d := range allOnDefs {
		if d.Description == "" {
			t.Fatalf("tool %q has empty description", d.Name)
		}
		if d.Parameters == nil {
			t.Fatalf("tool %q has nil parameters", d.Name)
		}
		if _, err := json.Marshal(d); err != nil {
			t.Fatalf("tool %q failed to marshal: %v", d.Name, err)
		}
	}

	pairedCfg := config.DefaultSettings()
	pairedCfg.Agent.Capabilities = config.AgentCapabilities{
		VPSManage:        true,
		WorkflowDispatch: true,
	}
	pairedNames := toolNames(reg.ToolDefinitions(pairedCfg))
	for _, forbidden := range []string{"vps_rotate_credential", "multihost_exec", "flow_upsert"} {
		for _, got := range pairedNames {
			if got == forbidden {
				t.Fatalf("paired tool %q must not appear when companion capability is disabled", forbidden)
			}
		}
	}

	defCfg := config.DefaultSettings()
	defDefs := reg.ToolDefinitions(defCfg)
	if len(defDefs) != 35 {
		t.Fatalf("expected 35 default tools, got %d", len(defDefs))
	}

	freshReg := NewCapabilityRegistry(nil, nil, nil, nil, nil, nil)
	if !reflect.DeepEqual(toolNames(freshReg.ToolDefinitions(allOnCfg)), wantAllOn) {
		t.Fatalf("fresh registry all-on tools mismatch")
	}
}

func TestToolDefinitions_ReturnedSliceIsolation(t *testing.T) {
	cfg := benchAllCapabilitiesSettings()
	reg := NewCapabilityRegistry(nil, nil, nil, nil, nil, nil)

	defs1 := reg.ToolDefinitions(cfg)
	origName := defs1[0].Name
	origLen := len(defs1)
	defs1[0].Name = "mutated_tool_name"
	_ = append(defs1, LLMToolDef{Name: "extra_bogus"})

	defs2 := reg.ToolDefinitions(cfg)
	if len(defs2) != origLen {
		t.Fatalf("cache length corrupted: got %d, want %d", len(defs2), origLen)
	}
	if defs2[0].Name != origName {
		t.Fatalf("cache element corrupted: got %q, want %q", defs2[0].Name, origName)
	}
}

func TestToolDefinitions_ConcurrentRace(t *testing.T) {
	configs := []config.Settings{
		config.DefaultSettings(),
		benchAllCapabilitiesSettings(),
		func() config.Settings {
			c := config.DefaultSettings()
			c.Agent.Capabilities = config.AgentCapabilities{}
			return c
		}(),
		func() config.Settings {
			c := config.DefaultSettings()
			c.Agent.Capabilities = config.AgentCapabilities{UINav: true, VPSRead: true, APIConnectors: true}
			return c
		}(),
	}

	var wg sync.WaitGroup
	for g := 0; g < 16; g++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for i := 0; i < 200; i++ {
				reg := NewCapabilityRegistry(nil, nil, nil, nil, nil, nil)
				cfg := configs[(id+i)%len(configs)]
				defs := reg.ToolDefinitions(cfg)
				if len(defs) < 4 {
					t.Errorf("unexpected tool count %d", len(defs))
					return
				}
				defs[0].Name = "local_mutation"
			}
		}(g)
	}
	wg.Wait()
}

func TestCapabilityRegistry_LazyConnectorRuntimeConcurrent(t *testing.T) {
	reg := NewCapabilityRegistry(nil, nil, nil, nil, nil, nil)
	if reg.existingConnectorRuntime() != nil {
		t.Fatalf("expected connectors to be lazily initialized")
	}

	const workers = 16
	results := make([]*ConnectorRuntime, workers)
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			results[idx] = reg.connectorRuntime()
		}(i)
	}
	wg.Wait()

	if results[0] == nil {
		t.Fatalf("expected non-nil ConnectorRuntime")
	}
	for i := 1; i < workers; i++ {
		if results[i] != results[0] {
			t.Fatalf("worker %d received different ConnectorRuntime instance", i)
		}
	}
}

func TestIsSensitiveToolArgKey_ParityWithVault(t *testing.T) {
	cases := []string{
		"", "a", "ab", "   ",
		"hostId", "name", "command", "headers", "Accept", "tags", "nestedItems", "region",
		"secretRef", "credRef", "apiSecretRef", "cfTokenSecretRef",
		"patchToken", "approvalToken", "hitlToken", "maxTokens", "promptTokens",
		"completionTokens", "totalTokens", "tokenUsage", "token_usage_json",
		"passwordHint", "password_len", "tokenCount", "apiKeyId", "secretPath",
		"secret", "SECRET", "  secret  ", "secrets",
		"password", "Password", "passwords", "passwd", "pwd", "pass", "passphrase",
		"privateKey", "private_key", "apiKey", "api_key", "API-KEY",
		"token", "Token", "tokens", "cfApiToken", "access_token", "refreshToken",
		"Authorization", "authorization", "AUTHORIZATION",
		"cookie", "Cookie", "Set-Cookie", "cookies",
		"credential", "credentials", "clientSecret", "signingKey", "ssh_key", "master_key",
		"api_ke_y", "secret_", "password-", "token ", "  privateKey\t",
		"pass\u212A", "\u00a0password\u00a0", "密钥_password", "密钥_name",
	}

	for _, k := range cases {
		got := isSensitiveToolArgKey(k)
		want := vault.IsSensitiveFieldName(k)
		if got != want {
			t.Errorf("isSensitiveToolArgKey(%q) = %v, want %v (vault.IsSensitiveFieldName)", k, got, want)
		}
	}
}

func TestSanitizeToolCallArgs_NestedSecurityAndImmutability(t *testing.T) {
	const registeredSecret = "rh_live_super_secret_token_987654"
	v := openPerfTestVault(t, registeredSecret)

	rawEmail := "Host: 203.0.113.10\nPort: 22\nUser: root\nPassword: EmailPlainPassword99!"
	origTags := []any{"edge", "jp", "reality"}
	origHeader := map[string]any{
		"Authorization": "Bearer tok_12345",
		"X-Vault-Auth":  "Bearer {{vault://connector/cloudflare}}",
		"Accept":        "application/json",
	}
	origItem := map[string]any{"token": "cf_tok_999", "region": "JP"}
	origArgs := map[string]any{
		"hostId":      "host-jp-01",
		"name":        "JP Edge",
		"password":    "super-secret-password-value",
		"privateKey":  "-----BEGIN OPENSSH PRIVATE KEY-----\nabc123\n-----END OPENSSH PRIVATE KEY-----",
		"credRef":     "vault://ssh/host-jp-01",
		"airlockPass": "{{SSH_PASSWORD_1}}",
		"vaultPass":   "vault://ephemeral/slot-1",
		"secret":      "{{SSH_PASSWORD_1}}",
		"apiKey":      "vault://connector/cloudflare",
		"emptySecret": "   ",
		"command":     "echo " + registeredSecret,
		"rawText":     rawEmail,
		"headers":     origHeader,
		"tags":        origTags,
		"nestedItems": []any{origItem},
		"mapSlice":    []map[string]any{{"api_key": "sk_nested_1", "ok": true}},
		"passwords":   []any{"pw_one", "vault://ssh/safe"},
		"tokens":      []string{"tok_one", "{{SECRET_TOKEN_1}}"},
	}

	outNoVault := sanitizeToolCallArgs(nil, "VPS.Create.Host", origArgs)
	if outNoVault["password"] != vault.RedactedPlaceholder {
		t.Fatalf("expected password redacted, got %v", outNoVault["password"])
	}
	if outNoVault["privateKey"] != vault.RedactedPlaceholder {
		t.Fatalf("expected privateKey redacted, got %v", outNoVault["privateKey"])
	}
	if outNoVault["secret"] != "{{SSH_PASSWORD_1}}" {
		t.Fatalf("expected Airlock placeholder preserved, got %v", outNoVault["secret"])
	}
	if outNoVault["apiKey"] != "vault://connector/cloudflare" {
		t.Fatalf("expected vault:// ref preserved, got %v", outNoVault["apiKey"])
	}
	if outNoVault["emptySecret"] != "   " {
		t.Fatalf("expected blank sensitive value preserved, got %q", outNoVault["emptySecret"])
	}
	if rawOut, _ := outNoVault["rawText"].(string); rawOut == rawEmail || rawOut == "" {
		t.Fatalf("expected rawText password redacted for vps_create_host, got %q", rawOut)
	}
	hdrOut := outNoVault["headers"].(map[string]any)
	if hdrOut["Authorization"] != vault.RedactedPlaceholder {
		t.Fatalf("expected Authorization redacted, got %v", hdrOut["Authorization"])
	}
	if hdrOut["X-Vault-Auth"] != "Bearer {{vault://connector/cloudflare}}" {
		t.Fatalf("expected {{vault:// header preserved, got %v", hdrOut["X-Vault-Auth"])
	}
	itemsOut := outNoVault["nestedItems"].([]any)
	item0Out := itemsOut[0].(map[string]any)
	if item0Out["token"] != vault.RedactedPlaceholder || item0Out["region"] != "JP" {
		t.Fatalf("expected nestedItems[0].token redacted, got %+v", item0Out)
	}
	msOut := outNoVault["mapSlice"].([]map[string]any)
	if msOut[0]["api_key"] != vault.RedactedPlaceholder {
		t.Fatalf("expected mapSlice[0].api_key redacted, got %+v", msOut[0])
	}
	pwsOut := outNoVault["passwords"].([]any)
	if pwsOut[0] != vault.RedactedPlaceholder || pwsOut[1] != "vault://ssh/safe" {
		t.Fatalf("expected passwords slice sanitized, got %+v", pwsOut)
	}
	toksOut := outNoVault["tokens"].([]string)
	if toksOut[0] != vault.RedactedPlaceholder || toksOut[1] != "{{SECRET_TOKEN_1}}" {
		t.Fatalf("expected tokens slice sanitized, got %+v", toksOut)
	}
	tagsOut := outNoVault["tags"].([]any)
	if &tagsOut[0] != &origTags[0] {
		t.Fatalf("expected clean tags slice reused without extra allocation")
	}

	if origArgs["password"] != "super-secret-password-value" ||
		origHeader["Authorization"] != "Bearer tok_12345" ||
		origItem["token"] != "cf_tok_999" {
		t.Fatalf("caller maps were mutated during sanitization")
	}

	outWithVault := sanitizeToolCallArgs(v, "vps_create_host", origArgs)
	if cmdOut, _ := outWithVault["command"].(string); cmdOut != "echo "+vault.RedactedPlaceholder {
		t.Fatalf("expected registered Vault secret scrubbed in command, got %q", cmdOut)
	}
	if outWithVault["headers"].(map[string]any)["Authorization"] != vault.RedactedPlaceholder {
		t.Fatalf("expected Authorization redacted with vault")
	}
	if outWithVault["nestedItems"].([]any)[0].(map[string]any)["token"] != vault.RedactedPlaceholder {
		t.Fatalf("expected nestedItems[0].token redacted with vault")
	}

	sourceArgs := map[string]any{
		"toolName": "flow_upsert",
		"files": map[string]any{
			"scripts/check_token.sh": "echo ok\n",
		},
	}
	sourceOut := sanitizeToolCallArgs(v, "flow_upsert", sourceArgs)
	filesOut := sourceOut["files"].(map[string]any)
	if filesOut["scripts/check_token.sh"] != "echo ok\n" {
		t.Fatalf("expected source-mode file path key preserved, got %q", filesOut["scripts/check_token.sh"])
	}
}

func TestSanitizeToolCallArgs_ConcurrentRace(t *testing.T) {
	v := openPerfTestVault(t, "rh_concurrent_secret_abc123")

	sharedArgs := map[string]any{
		"hostId":      "host-jp-01",
		"password":    "super-secret-password-value",
		"command":     "curl -H 'X-Test: rh_concurrent_secret_abc123' https://example.com",
		"headers":     map[string]any{"Authorization": "Bearer tok_12345", "Accept": "application/json"},
		"tags":        []any{"edge", "jp", "reality"},
		"nestedItems": []any{map[string]any{"token": "cf_tok_999", "region": "JP"}},
	}

	var wg sync.WaitGroup
	for g := 0; g < 16; g++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for i := 0; i < 200; i++ {
				var curVault *vault.Vault
				if (id+i)%2 == 0 {
					curVault = v
				}
				out := sanitizeToolCallArgs(curVault, "vps_create_host", sharedArgs)
				if out["password"] != vault.RedactedPlaceholder {
					t.Errorf("password not redacted")
					return
				}
				if out["headers"].(map[string]any)["Authorization"] != vault.RedactedPlaceholder {
					t.Errorf("Authorization not redacted")
					return
				}
				if out["nestedItems"].([]any)[0].(map[string]any)["token"] != vault.RedactedPlaceholder {
					t.Errorf("nested token not redacted")
					return
				}
			}
		}(g)
	}
	wg.Wait()

	if sharedArgs["password"] != "super-secret-password-value" ||
		sharedArgs["headers"].(map[string]any)["Authorization"] != "Bearer tok_12345" ||
		sharedArgs["nestedItems"].([]any)[0].(map[string]any)["token"] != "cf_tok_999" {
		t.Fatalf("shared input mutated under concurrency")
	}
}
