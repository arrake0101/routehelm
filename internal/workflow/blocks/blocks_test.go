package blocks_test

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"routehelm/internal/agent"
	"routehelm/internal/config"
	"routehelm/internal/i18n"
	"routehelm/internal/ssh"
	"routehelm/internal/store"
	"routehelm/internal/testfixtures/agenthttp"
	"routehelm/internal/testfixtures/sshserver"
	"routehelm/internal/vault"
	"routehelm/internal/workflow"
	"routehelm/internal/workflow/blocks"
)

type testHarness struct {
	homeDir string
	st      *store.Store
	v       *vault.Vault
	cfg     *config.Manager
	eng     *i18n.Engine
	sshMgr  *ssh.Manager
	httpSrv *agenthttp.Server
	agtMgr  *agent.Manager
	sshSrv  *sshserver.Server
	wfMgr   *workflow.Manager
	reg     *blocks.Registry
}

func newBlocksHarness(t *testing.T) *testHarness {
	t.Helper()
	blocks.SetAllowLoopbackHTTPForTest(true)
	t.Cleanup(func() { blocks.SetAllowLoopbackHTTPForTest(false) })
	config.SetAllowLoopbackConnectorsForTest(true)
	t.Cleanup(func() { config.SetAllowLoopbackConnectorsForTest(false) })

	home := t.TempDir()
	t.Setenv("ROUTEHELM_HOME", home)
	paths, err := config.ResolveHomePaths()
	if err != nil {
		t.Fatalf("ResolveHomePaths: %v", err)
	}
	if err := paths.EnsureDirs(); err != nil {
		t.Fatalf("EnsureDirs: %v", err)
	}
	st, err := store.Open(paths.DBPath)
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	key := make([]byte, 32)
	for i := range key {
		key[i] = byte(i + 7)
	}
	v, err := vault.OpenWithKey(st.DB(), key)
	if err != nil {
		t.Fatalf("vault.OpenWithKey: %v", err)
	}
	cfg, err := config.NewManager(paths.SettingsPath)
	if err != nil {
		t.Fatalf("config.NewManager: %v", err)
	}
	eng, err := i18n.NewEngine(paths.LocalesDir, nil)
	if err != nil {
		t.Fatalf("i18n.NewEngine: %v", err)
	}

	sshSrv, err := sshserver.NewServer(t.TempDir())
	if err != nil {
		t.Fatalf("sshserver.NewServer: %v", err)
	}
	t.Cleanup(func() { _ = sshSrv.Close() })

	httpSrv, err := agenthttp.NewServer()
	if err != nil {
		t.Fatalf("agenthttp.NewServer: %v", err)
	}
	t.Cleanup(func() { _ = httpSrv.Close() })
	if err := httpSrv.SetMagpieRunning(true); err != nil {
		t.Fatalf("SetMagpieRunning: %v", err)
	}
	t.Setenv("ROUTEHELM_MAGPIE_URL", httpSrv.MagpieURL())
	t.Setenv("ROUTEHELM_MODELSDEV_URL", httpSrv.ModelsDevURL())

	ctx := context.Background()
	pwMeta, err := v.Store(ctx, vault.ScopeSSH, "Shared Test PW", vault.KindSSHPassword, vault.SecretPayload{
		Secret:   sshserver.DefaultTestPassword,
		Username: "root",
	})
	if err != nil {
		t.Fatalf("v.Store ssh pw: %v", err)
	}
	_, _ = v.Store(ctx, vault.ScopeGeneric, "Test Secret Token", vault.KindGenericSecret, vault.SecretPayload{
		Secret: "sk-test-secret-TOKEN12345",
	})

	for _, p := range sshserver.DefaultProfiles() {
		tagsJSON, _ := json.Marshal(p.Tags)
		netMode := "public_ip"
		if p.NATPortRange != "" {
			netMode = "nat"
		}
		if err := st.UpsertHost(ctx, store.HostRecord{
			ID:          p.HostID,
			Name:        p.Name,
			Host:        "127.0.0.1",
			Port:        sshSrv.Port(p.HostID),
			Username:    p.Username,
			CredRef:     pwMeta.Ref,
			TagsJSON:    string(tagsJSON),
			Role:        p.Role,
			MonthlyBwGB: p.MonthlyBwGB,
			UsedBwGB:    p.UsedBwGB,
			NetworkMode: netMode,
			PortRange:   p.NATPortRange,
		}); err != nil {
			t.Fatalf("UpsertHost %s: %v", p.HostID, err)
		}
	}

	sshMgr := ssh.NewManager(st, v, cfg, nil, nil)
	t.Cleanup(func() { _ = sshMgr.CloseAll() })

	oaiKeyMeta, _ := v.Store(ctx, vault.ScopeProviders, "OAI Key", vault.KindLLMAPIKey, vault.SecretPayload{
		Secret: "sk-oai-test-key-1234",
	})
	prov := cfg.Get().Agent.Providers["opencode-go"]
	prov.Endpoint = httpSrv.OpenAIURL()
	prov.SecretRef = oaiKeyMeta.Ref
	prov.Enabled = true
	out, _ := cfg.Patch(config.PatchRequest{
		Caller: "user",
		Ops: []config.PatchOp{
			{Path: "agent.providers.opencode-go", Value: prov},
			{Path: "agent.routing.primary", Value: "opencode-go"},
			{Path: "agent.routing.patrolModel", Value: "opencode-go"},
		},
	})
	if out.HITLCard != nil {
		_, _ = cfg.ApprovePatch(out.HITLCard.Token)
	}

	agtMgr := agent.NewManager(home, st, v, cfg, eng, nil, nil, nil, nil)
	agtMgr.ConnectorRuntime().SetAllowLoopbackForTest(true)
	t.Cleanup(func() { _ = agtMgr.Close() })

	wfMgr := workflow.NewManager(st, v, cfg, eng, sshMgr, agtMgr, http.DefaultClient, nil, nil)
	t.Cleanup(func() { _ = wfMgr.Close() })

	return &testHarness{
		homeDir: home,
		st:      st,
		v:       v,
		cfg:     cfg,
		eng:     eng,
		sshMgr:  sshMgr,
		httpSrv: httpSrv,
		agtMgr:  agtMgr,
		sshSrv:  sshSrv,
		wfMgr:   wfMgr,
		reg:     wfMgr.Registry(),
	}
}

type directDeps struct{ h *testHarness }

func (d directDeps) Store() *store.Store                      { return d.h.st }
func (d directDeps) Vault() *vault.Vault                      { return d.h.v }
func (d directDeps) Config() *config.Manager                  { return d.h.cfg }
func (d directDeps) I18n() *i18n.Engine                       { return d.h.eng }
func (d directDeps) SSH() *ssh.Manager                        { return d.h.sshMgr }
func (d directDeps) Agent() *agent.Manager                    { return d.h.agtMgr }
func (d directDeps) HTTPClient() *http.Client                 { return http.DefaultClient }
func (d directDeps) Emit(_ string, _ any)                     {}
func (d directDeps) Log(_, _, _, _ string, _ map[string]any)  {}
func (d directDeps) EvalBool(expr string, vars map[string]any) (bool, error) {
	return workflow.EvalBool(expr, vars)
}
func (d directDeps) InterpolateParams(params map[string]any, vars map[string]any) (map[string]any, error) {
	return workflow.InterpolateParams(params, vars)
}
func (d directDeps) InterpolateString(s string, vars map[string]any) (string, error) {
	return workflow.InterpolateString(s, vars)
}

func TestRegistry12AtomicBlocksAndCategories(t *testing.T) {
	reg := blocks.NewRegistry()
	metas := reg.ListMeta()
	if len(metas) != 12 {
		t.Fatalf("expected exactly 12 atomic nodes in Wave 16 registry, got %d", len(metas))
	}
	summary := reg.CountSummary()
	if summary["total"] != 12 || summary["core"] != 12 || summary["subVariants"] != 0 {
		t.Fatalf("unexpected count summary: %+v", summary)
	}

	wantOrder := []string{
		"trigger.form",
		"trigger.cron",
		"connector.http",
		"ssh.exec",
		"sftp.render",
		"local.exec",
		"data.transform",
		"logic.branch",
		"logic.batch",
		"hitl.approve",
		"ai.step",
		"output.artifact",
	}
	for i, want := range wantOrder {
		if metas[i].Type != want {
			t.Fatalf("index %d: want block type %q, got %q", i, want, metas[i].Type)
		}
		if metas[i].Target == "" || metas[i].Category == "" {
			t.Fatalf("incomplete metadata for %s: %+v", want, metas[i])
		}
		if want == "output.artifact" {
			if len(metas[i].Ports) != 0 {
				t.Fatalf("terminal node output.artifact should have 0 outgoing ports, got %+v", metas[i].Ports)
			}
		} else if len(metas[i].Ports) == 0 {
			t.Fatalf("non-terminal block %s missing outgoing ports: %+v", want, metas[i])
		}
		if want == "logic.batch" && !metas[i].IsContainer {
			t.Fatalf("logic.batch must have IsContainer=true")
		}
		if want != "logic.batch" && metas[i].IsContainer {
			t.Fatalf("non-batch block %s must not have IsContainer=true", want)
		}
	}

	expectedCats := map[string]int{
		"cat.trigger": 2,
		"cat.remote":  3,
		"cat.local":   1,
		"cat.logic":   4,
		"cat.ai":      1,
		"cat.output":  1,
	}
	for k, want := range expectedCats {
		if summary[k] != want {
			t.Fatalf("category %s: want %d, got %d (summary=%+v)", k, want, summary[k], summary)
		}
	}
}

func TestLocalExecSandboxSecurityBoundary(t *testing.T) {
	h := newBlocksHarness(t)
	ctx := context.Background()
	deps := directDeps{h: h}

	// 1. Forbidden shell metacharacters, explicit paths, non-allowlisted binaries, and unclosed quotes
	badCommands := []string{
		"",
		"echo ok; id",
		"echo ok && whoami",
		"echo ok || whoami",
		"echo ok | cat",
		"echo $(whoami)",
		"echo `whoami`",
		"echo ok > /tmp/pwn",
		"echo ok < /etc/passwd",
		"echo line1\necho line2",
		"/bin/sh -c id",
		`C:\Windows\System32\cmd.exe /c dir`,
		"sh -c id",
		"bash -c id",
		"cmd /c dir",
		"powershell -Command Get-Date",
		"rm -rf /tmp/foo",
		"go version",
		"python3 -c print(1)",
		`echo "unclosed quote`,
	}
	for _, cmd := range badCommands {
		if _, _, _, err := blocks.ParseAndValidateLocalCommand(cmd); err == nil {
			t.Fatalf("expected ParseAndValidateLocalCommand to reject %q", cmd)
		}
	}

	// 2. LocalExecRequiresApproval defaults & strict curl mutating flag detection
	mustRequireApproval := []map[string]any{
		{"command": "echo hi"}, // requiresApproval defaults to true
		{"command": "echo hi", "requiresApproval": false},                         // readOnlyProbe not opted in
		{"command": "echo {{inputs.x}}", "requiresApproval": false, "readOnlyProbe": true}, // unresolved template
		{"command": "wg show", "requiresApproval": false, "readOnlyProbe": true},           // allowed bin, NOT read-only bin
		{"command": "curl -X POST https://example.com", "requiresApproval": false, "readOnlyProbe": true},
		{"command": "curl -XPUT https://example.com", "requiresApproval": false, "readOnlyProbe": true},
		{"command": "curl --request=DELETE https://example.com", "requiresApproval": false, "readOnlyProbe": true},
		{"command": "curl -d key=val https://example.com", "requiresApproval": false, "readOnlyProbe": true},
		{"command": "curl -o /tmp/leak.txt https://example.com", "requiresApproval": false, "readOnlyProbe": true},
		{"command": "curl --output=/tmp/leak.txt https://example.com", "requiresApproval": false, "readOnlyProbe": true},
		{"command": "curl -O https://example.com/file", "requiresApproval": false, "readOnlyProbe": true},
		{"command": "curl -F file=@/etc/hosts https://example.com", "requiresApproval": false, "readOnlyProbe": true},
		{"command": "curl -T /etc/hosts https://example.com", "requiresApproval": false, "readOnlyProbe": true},
		{"command": "curl -D /tmp/headers.txt https://example.com", "requiresApproval": false, "readOnlyProbe": true},
		{"command": "curl -c /tmp/cookies.txt https://example.com", "requiresApproval": false, "readOnlyProbe": true},
		{"command": "curl -K /tmp/curl.cfg https://example.com", "requiresApproval": false, "readOnlyProbe": true},
	}
	for _, p := range mustRequireApproval {
		if !blocks.LocalExecRequiresApproval(p) {
			t.Fatalf("expected LocalExecRequiresApproval=true for %+v", p)
		}
	}

	safeReadOnly := []map[string]any{
		{"command": "echo probe_ok", "requiresApproval": false, "readOnlyProbe": true},
		{"command": "curl -sS -o /dev/null https://example.com", "requiresApproval": false, "readOnlyProbe": true},
		{"command": "curl -sS --output=nul -X HEAD https://example.com", "requiresApproval": false, "readOnlyProbe": true},
		{"command": "ping -c 1 1.1.1.1", "requiresApproval": false, "readOnlyProbe": true},
	}
	for _, p := range safeReadOnly {
		if blocks.LocalExecRequiresApproval(p) {
			t.Fatalf("expected LocalExecRequiresApproval=false for safe read-only probe %+v", p)
		}
	}

	// 3. Built-in cross-platform echo execution + Vault secret scrubbing
	ex, ok := h.reg.Get("local.exec")
	if !ok {
		t.Fatalf("missing local.exec block")
	}
	out, err := ex.Execute(ctx, blocks.ExecContext{
		RunID: "r-local-1",
		Params: map[string]any{
			"command":    "echo hello_local sk-test-secret-TOKEN12345",
			"timeoutSec": 10,
		},
	}, deps)
	if err != nil || out.Status != "pass" {
		t.Fatalf("local.exec echo failed: out=%+v err=%v", out, err)
	}
	stdout, _ := out.Output["stdout"].(string)
	if !strings.Contains(stdout, "hello_local") {
		t.Fatalf("expected stdout to contain hello_local, got %q", stdout)
	}
	if strings.Contains(stdout, "sk-test-secret-TOKEN12345") || strings.Contains(out.Logs, "sk-test-secret-TOKEN12345") {
		t.Fatalf("local.exec leaked Vault secret! stdout=%q logs=%q", stdout, out.Logs)
	}
}

func TestRemoteBlocksSSHExecSFTPRenderAndConnectorHTTP(t *testing.T) {
	h := newBlocksHarness(t)
	ctx := context.Background()
	deps := directDeps{h: h}

	jpHost, err := h.st.GetHost(ctx, "jp-tokyo-01")
	if err != nil {
		t.Fatalf("GetHost: %v", err)
	}

	// 1. ssh.exec: JSON parse + captureRegex + Vault scrubbing
	sshBlk, _ := h.reg.Get("ssh.exec")
	outJSON, err := sshBlk.Execute(ctx, blocks.ExecContext{
		RunID: "r-ssh-1",
		Host:  jpHost,
		Params: map[string]any{
			"hostRef":      "jp-tokyo-01",
			"script":       `echo '{"region":"JP","rttMs":28,"secret":"sk-test-secret-TOKEN12345"}'`,
			"parseJson":    true,
			"captureRegex": `"region":"(?P<region>[A-Z]+)"`,
			"timeoutSec":   15,
		},
	}, deps)
	if err != nil || outJSON.Status != "pass" {
		t.Fatalf("ssh.exec JSON failed: out=%+v err=%v", outJSON, err)
	}
	parsed, _ := outJSON.Output["json"].(map[string]any)
	if parsed["region"] != "JP" {
		t.Fatalf("expected parsed JSON region=JP, got %+v", parsed)
	}
	if strings.Contains(outJSON.Logs, "sk-test-secret-TOKEN12345") || strings.Contains(parsed["secret"].(string), "sk-test-secret-TOKEN12345") {
		t.Fatalf("ssh.exec leaked Vault secret: %+v", outJSON)
	}
	caps, _ := outJSON.Output["captures"].(map[string]any)
	if caps["region"] != "JP" {
		t.Fatalf("expected regex capture region=JP, got %+v", caps)
	}

	// 2. ssh.exec timeout cancellation
	tCtx, cancel := context.WithTimeout(ctx, 1*time.Second)
	start := time.Now()
	outTimeout, _ := sshBlk.Execute(tCtx, blocks.ExecContext{
		Host: jpHost,
		Params: map[string]any{
			"hostRef":    "jp-tokyo-01",
			"script":     "sleep 30",
			"timeoutSec": 1,
		},
	}, deps)
	cancel()
	if outTimeout.Status != "error" || time.Since(start) > 3*time.Second {
		t.Fatalf("expected prompt ssh.exec timeout error, got %+v in %s", outTimeout, time.Since(start))
	}

	// 3. sftp.render: missing var aborts before write; valid render creates .bak + readbackVerify
	sftpBlk, _ := h.reg.Get("sftp.render")
	outBadSFTP, _ := sftpBlk.Execute(ctx, blocks.ExecContext{
		Host: jpHost,
		Vars: map[string]any{"inputs": map[string]any{"domain": "edge.test"}},
		Params: map[string]any{
			"hostRef":    "jp-tokyo-01",
			"remotePath": "/etc/sing-box/should-not-write.json",
			"template":   `{"bad":"{{missing.key}}"}`,
		},
	}, deps)
	if outBadSFTP.Status != "error" {
		t.Fatalf("expected sftp.render error on missing var, got %+v", outBadSFTP)
	}
	if _, err := os.Stat(filepath.Join(h.sshSrv.FSRoot("jp-tokyo-01"), "etc", "sing-box", "should-not-write.json")); !os.IsNotExist(err) {
		t.Fatalf("sftp.render must not write file when template interpolation fails")
	}

	outOKSFTP, _ := sftpBlk.Execute(ctx, blocks.ExecContext{
		Host: jpHost,
		Vars: map[string]any{"inputs": map[string]any{"domain": "edge.test"}},
		Params: map[string]any{
			"hostRef":        "jp-tokyo-01",
			"remotePath":     "/etc/sing-box/config.json",
			"template":       `{"domain":"{{inputs.domain}}"}`,
			"readbackVerify": true,
			"rollbackOnFail": true,
		},
	}, deps)
	if outOKSFTP.Status != "pass" || outOKSFTP.Output["backupPath"] == "" || outOKSFTP.Output["verified"] != true {
		t.Fatalf("expected sftp.render pass with .bak & verified, got %+v", outOKSFTP)
	}
	onDisk, err := os.ReadFile(filepath.Join(h.sshSrv.FSRoot("jp-tokyo-01"), "etc", "sing-box", "config.json"))
	if err != nil || string(onDisk) != `{"domain":"edge.test"}` {
		t.Fatalf("unexpected sftp.render disk content: %q (err=%v)", string(onDisk), err)
	}

	// 4. connector.http: real Vault Bearer header injection + extractJsonPath + scrubbing
	const connToken = "conn-secret-bearer-XYZ9876"
	connMeta, err := h.v.Store(ctx, vault.ScopeConnector, "Test API Key", vault.KindConnectorSecret, vault.SecretPayload{
		Secret: connToken,
	})
	if err != nil {
		t.Fatalf("v.Store connector token: %v", err)
	}
	var gotAuth string
	apiSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"data":{"node":{"ip":"203.0.113.9","region":"JP"}},"echo":"` + connToken + `"}`))
	}))
	defer apiSrv.Close()

	connCfg := config.ConnectorConfig{
		ID:           "test-cloud",
		Name:         "Test Cloud API",
		Enabled:      true,
		BaseURL:      apiSrv.URL,
		AllowedHosts: []string{"127.0.0.1"},
		AuthType:     "bearer",
		SecretRef:    connMeta.Ref,
		DefaultHeaders: map[string]string{
			"Authorization": "Bearer {{" + connMeta.Ref + "}}",
		},
	}
	patchRes, err := h.cfg.Patch(config.PatchRequest{
		Caller: "user",
		Ops:    []config.PatchOp{{Path: "connectors", Value: []config.ConnectorConfig{connCfg}}},
	})
	if err != nil && patchRes.HITLCard == nil {
		t.Fatalf("cfg.Patch connector: %v", err)
	}
	if patchRes.HITLCard != nil {
		if _, err := h.cfg.ApprovePatch(patchRes.HITLCard.Token); err != nil {
			t.Fatalf("ApprovePatch connector: %v", err)
		}
	}

	connBlk, _ := h.reg.Get("connector.http")
	outHTTP, err := connBlk.Execute(ctx, blocks.ExecContext{
		RunID: "r-conn-1",
		Params: map[string]any{
			"connectorId":     "test-cloud",
			"method":          "GET",
			"path":            "/v1/nodes",
			"extractJsonPath": "data.node.ip",
			"timeoutSec":      15,
		},
	}, deps)
	if err != nil || outHTTP.Status != "pass" {
		t.Fatalf("connector.http failed: out=%+v err=%v", outHTTP, err)
	}
	if gotAuth != "Bearer "+connToken {
		t.Fatalf("expected Vault Bearer auth header, got %q", gotAuth)
	}
	if outHTTP.Output["extracted"] != "203.0.113.9" {
		t.Fatalf("expected extracted=203.0.113.9, got %+v", outHTTP.Output)
	}
	rawOut, _ := json.Marshal(outHTTP.Output)
	if strings.Contains(string(rawOut), connToken) || strings.Contains(outHTTP.Logs, connToken) {
		t.Fatalf("connector.http leaked connector token: out=%s logs=%s", string(rawOut), outHTTP.Logs)
	}
}

func TestLogicTransformBranchAIStepAndArtifacts(t *testing.T) {
	h := newBlocksHarness(t)
	ctx := context.Background()
	deps := directDeps{h: h}

	// 1. data.transform (template + base64 + regex + metrics_rows)
	xfmBlk, _ := h.reg.Get("data.transform")
	outXfm, err := xfmBlk.Execute(ctx, blocks.ExecContext{
		Vars: map[string]any{"inputs": map[string]any{"domain": "edge.example.com"}},
		Params: map[string]any{
			"mode":         "template",
			"template":     "host={{inputs.domain}}",
			"encodeBase64": true,
		},
	}, deps)
	if err != nil || outXfm.Status != "pass" {
		t.Fatalf("data.transform failed: %+v (%v)", outXfm, err)
	}
	wantB64 := base64.StdEncoding.EncodeToString([]byte("host=edge.example.com"))
	if outXfm.Output["text"] != "host=edge.example.com" || outXfm.Output["base64"] != wantB64 {
		t.Fatalf("unexpected data.transform output: %+v", outXfm.Output)
	}

	outRows, _ := xfmBlk.Execute(ctx, blocks.ExecContext{
		Vars: map[string]any{
			"steps": map[string]any{
				"b1": map[string]any{
					"output": map[string]any{
						"results": []any{
							map[string]any{"hostId": "jp-tokyo-01", "status": "pass", "load": "0.10"},
							map[string]any{"hostId": "sg-bgp-02", "status": "pass", "load": "0.22"},
						},
					},
				},
			},
		},
		Params: map[string]any{
			"mode":     "metrics_rows",
			"rowsExpr": "{{steps.b1.output.results}}",
		},
	}, deps)
	rowsSlice, _ := outRows.Output["rows"].([]any)
	if len(rowsSlice) == 0 {
		// Direct map slice before JSON round-trip
		if typedRows, ok := outRows.Output["rows"].([]map[string]any); !ok || len(typedRows) != 2 {
			t.Fatalf("expected 2 metrics rows, got %#v", outRows.Output["rows"])
		}
	}

	// 2. logic.branch (case match & default fallback)
	brBlk, _ := h.reg.Get("logic.branch")
	brPass, _ := brBlk.Execute(ctx, blocks.ExecContext{
		Vars: map[string]any{"steps": map[string]any{"s1": map[string]any{"output": map[string]any{"exitCode": 0}}}},
		Params: map[string]any{
			"cases": []any{
				map[string]any{"port": "pass", "expr": "steps.s1.output.exitCode == 0"},
			},
		},
	}, deps)
	if brPass.OutPort != "pass" {
		t.Fatalf("expected logic.branch port=pass, got %+v", brPass)
	}
	brDefault, _ := brBlk.Execute(ctx, blocks.ExecContext{
		Vars: map[string]any{"steps": map[string]any{"s1": map[string]any{"output": map[string]any{"exitCode": 1}}}},
		Params: map[string]any{
			"cases": []any{
				map[string]any{"port": "pass", "expr": "steps.s1.output.exitCode == 0"},
			},
		},
	}, deps)
	if brDefault.OutPort != "default" {
		t.Fatalf("expected logic.branch port=default, got %+v", brDefault)
	}

	// 3. ai.step (read-only LLM analysis returning JSON)
	h.httpSrv.SetLLMRules([]agenthttp.LLMRule{
		{
			Target:             "oai",
			UserPromptContains: "Diagnose latency",
			Action:             "stream_script",
			Script: []agenthttp.ScriptStep{
				{Kind: "text", Text: `{"summary":"Switch to port 8443","suggestedPatch":{"listenPort":8443}}`},
			},
		},
	})
	aiBlk, _ := h.reg.Get("ai.step")
	outAI, err := aiBlk.Execute(ctx, blocks.ExecContext{
		RunID: "r-ai-1",
		Params: map[string]any{
			"promptTemplate": "Diagnose latency spike on edge node",
			"allowedTools":   []string{"vps_facts_read", "ssh_exec"}, // ssh_exec must be filtered out by read-only allowlist
			"maxToolSteps":   2,
		},
	}, deps)
	if err != nil || outAI.Status != "pass" || !outAI.ZeroWrite {
		t.Fatalf("ai.step failed: out=%+v err=%v", outAI, err)
	}
	aiJSON, _ := outAI.Output["json"].(map[string]any)
	if aiJSON["summary"] != "Switch to port 8443" {
		t.Fatalf("unexpected ai.step JSON output: %+v", outAI.Output)
	}

	// 4. output.artifact (url_copy, qr, metrics_table, text_file)
	artBlk, _ := h.reg.Get("output.artifact")
	outArt, err := artBlk.Execute(ctx, blocks.ExecContext{
		RunID:  "r-art-1",
		NodeID: "art_1",
		Vars: map[string]any{
			"inputs": map[string]any{"domain": "deliver.example.com", "port": 443},
			"steps": map[string]any{
				"xfm": map[string]any{
					"output": map[string]any{
						"rows": []map[string]any{{"hostId": "jp-tokyo-01", "status": "pass"}},
					},
				},
			},
		},
		Params: map[string]any{
			"artifacts": []any{
				map[string]any{"kind": "url_copy", "title": "Sub URL", "valueTemplate": "https://{{inputs.domain}}:{{inputs.port}}/sub"},
				map[string]any{"kind": "qr", "title": "QR Code", "valueTemplate": "https://{{inputs.domain}}:{{inputs.port}}/sub"},
				map[string]any{"kind": "metrics_table", "title": "Rankings", "columns": []string{"hostId", "status"}, "rowsExpr": "{{steps.xfm.output.rows}}"},
				map[string]any{"kind": "text_file", "title": "Report", "valueTemplate": "Domain={{inputs.domain}}", "filename": "report.txt"},
			},
		},
	}, deps)
	if err != nil || outArt.Status != "pass" {
		t.Fatalf("output.artifact failed: out=%+v err=%v", outArt, err)
	}
	arts, _ := outArt.Output["artifacts"].([]map[string]any)
	if len(arts) != 4 {
		t.Fatalf("expected 4 rendered artifacts, got %#v", outArt.Output["artifacts"])
	}
	if arts[0]["value"] != "https://deliver.example.com:443/sub" {
		t.Fatalf("unexpected url_copy artifact: %+v", arts[0])
	}
	if arts[3]["filename"] != "report.txt" || arts[3]["value"] != "Domain=deliver.example.com" {
		t.Fatalf("unexpected text_file artifact: %+v", arts[3])
	}
}
