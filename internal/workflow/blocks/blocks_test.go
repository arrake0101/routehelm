package blocks_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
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
	probeTS *httptest.Server
	wfMgr   *workflow.Manager
	reg     *blocks.Registry
}

func newBlocksHarness(t *testing.T) *testHarness {
	t.Helper()
	blocks.SetAllowLoopbackHTTPForTest(true)
	t.Cleanup(func() { blocks.SetAllowLoopbackHTTPForTest(false) })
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

	probeTS := httptest.NewServer(sshSrv.ProbeHTTPHandler())
	t.Cleanup(probeTS.Close)
	t.Setenv("ROUTEHELM_SCAMALYTICS_URL", probeTS.URL+"/ip/{ip}")
	t.Setenv("ROUTEHELM_SPEEDTEST_URL", probeTS.URL+"/speedtest/stream?mb=32")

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
	komariMeta, err := v.Store(ctx, vault.ScopeGeneric, "Komari Token", vault.KindGenericSecret, vault.SecretPayload{
		Secret: "km_live_998877",
	})
	if err != nil {
		t.Fatalf("v.Store komari: %v", err)
	}
	_ = komariMeta
	_, _ = v.Store(ctx, vault.ScopeGeneric, "Test OAI Secret", vault.KindGenericSecret, vault.SecretPayload{
		Secret: "sk-test-secret-TOKEN12345",
	})

	for _, p := range sshserver.DefaultProfiles() {
		tagsJSON, _ := json.Marshal(p.Tags)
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
			NetworkMode: func() string {
				if p.NATPortRange != "" {
					return "nat"
				}
				return "public_ip"
			}(),
			PortRange: p.NATPortRange,
		}); err != nil {
			t.Fatalf("UpsertHost %s: %v", p.HostID, err)
		}
	}

	sshMgr := ssh.NewManager(st, v, cfg, nil, nil)
	t.Cleanup(func() { _ = sshMgr.CloseAll() })

	// Configure opencode-go provider pointing to Fixture #2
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
		probeTS: probeTS,
		wfMgr:   wfMgr,
		reg:     wfMgr.Registry(),
	}
}

type directDeps struct{ h *testHarness }

func (d directDeps) Store() *store.Store          { return d.h.st }
func (d directDeps) Vault() *vault.Vault          { return d.h.v }
func (d directDeps) Config() *config.Manager      { return d.h.cfg }
func (d directDeps) I18n() *i18n.Engine           { return d.h.eng }
func (d directDeps) SSH() *ssh.Manager            { return d.h.sshMgr }
func (d directDeps) Agent() *agent.Manager        { return d.h.agtMgr }
func (d directDeps) HTTPClient() *http.Client     { return http.DefaultClient }
func (d directDeps) Emit(_ string, _ any)         {}
func (d directDeps) Log(_, _, _, _ string, _ map[string]any) {}
func (d directDeps) EvalBool(expr string, vars map[string]any) (bool, error) {
	return workflow.EvalBool(expr, vars)
}
func (d directDeps) InterpolateParams(params map[string]any, vars map[string]any) (map[string]any, error) {
	return workflow.InterpolateParams(params, vars)
}

func TestRegistry27BlocksAndCategories(t *testing.T) {
	reg := blocks.NewRegistry()
	summary := reg.CountSummary()
	if summary["total"] != 27 || summary["core"] != 22 || summary["subVariants"] != 5 {
		t.Fatalf("expected 22 core + 5 subVariants = 27 total, got %+v", summary)
	}
	expectedCats := map[string]int{
		"cat.trigger": 4,
		"cat.scope":   3,
		"cat.inspect": 6,
		"cat.gate":    4,
		"cat.action":  7,
		"cat.agent":   3,
	}
	for k, want := range expectedCats {
		if summary[k] != want {
			t.Fatalf("category %s: want %d, got %d", k, want, summary[k])
		}
	}
}

func TestReadOnlyInspectBlocksAndZeroWrite(t *testing.T) {
	h := newBlocksHarness(t)
	ctx := context.Background()
	deps := directDeps{h: h}
	host, err := h.st.GetHost(ctx, "jp-tokyo-01")
	if err != nil {
		t.Fatalf("GetHost: %v", err)
	}
	h.sshSrv.SetJournalErrors("jp-tokyo-01", true)

	for _, bType := range []string{
		"inspect.hostfacts",
		"inspect.rtt_loss",
		"inspect.fraud_unlock",
		"inspect.return_route",
		"inspect.speedtest_capped",
		"inspect.logs_pull",
	} {
		ex, ok := h.reg.Get(bType)
		if !ok {
			t.Fatalf("missing block %s", bType)
		}
		out, err := ex.Execute(ctx, blocks.ExecContext{
			RunID:  "r1",
			Host:   host,
			Params: map[string]any{"maxMb": 10},
		}, deps)
		if err != nil || out.Status != "pass" || !out.ZeroWrite {
			t.Fatalf("block %s failed: out=%+v err=%v", bType, out, err)
		}
		if bType == "inspect.speedtest_capped" {
			bytesVal, _ := out.Output["bytesTransferred"].(int64)
			if bytesVal <= 0 || bytesVal > 10*1024*1024 {
				t.Fatalf("speedtest bytes out of cap: %d", bytesVal)
			}
		}
		if bType == "inspect.logs_pull" {
			if strings.Contains(out.Logs, "sk-test-secret-TOKEN12345") || strings.Contains(out.Logs, "km_live_998877") {
				t.Fatalf("plaintext secret leaked in I6 logs: %s", out.Logs)
			}
		}
	}
	if h.sshSrv.MutatingCount("jp-tokyo-01") != 0 {
		t.Fatalf("expected 0 mutating ops on jp-tokyo-01 after I1-I6, got %d", h.sshSrv.MutatingCount("jp-tokyo-01"))
	}
}

func TestActionBlocksSOPsAndBoundaries(t *testing.T) {
	h := newBlocksHarness(t)
	ctx := context.Background()
	deps := directDeps{h: h}

	// 1. A1 timeout cancellation (T2-F17-03: sleep 30 with timeout 1s)
	jpHost, _ := h.st.GetHost(ctx, "jp-tokyo-01")
	a1, _ := h.reg.Get("action.ssh_exec")
	tCtx, cancel := context.WithTimeout(ctx, 1*time.Second)
	start := time.Now()
	outA1, _ := a1.Execute(tCtx, blocks.ExecContext{
		Host:       jpHost,
		TimeoutSec: 1,
		Params:     map[string]any{"command": "sleep 30", "mutating": false},
	}, deps)
	cancel()
	if outA1.Status != "error" || time.Since(start) > 3*time.Second {
		t.Fatalf("expected A1 timeout error promptly, got %+v in %s", outA1, time.Since(start))
	}

	// 2. A2 missing variable prevents SFTP write (T2-F17-04), valid render creates .bak
	a2, _ := h.reg.Get("action.sftp_render")
	outA2Bad, _ := a2.Execute(ctx, blocks.ExecContext{
		Host:   jpHost,
		Vars:   map[string]any{"host": map[string]any{"name": jpHost.Name}},
		Params: map[string]any{"remotePath": "/etc/sing-box/no-write.conf", "content": "{{ missing.var }}"},
	}, deps)
	if outA2Bad.Status != "error" {
		t.Fatalf("expected A2 error on missing var")
	}
	if _, err := os.Stat(filepath.Join(h.sshSrv.FSRoot("jp-tokyo-01"), "etc", "sing-box", "no-write.conf")); !os.IsNotExist(err) {
		t.Fatalf("expected no-write.conf not created on template error")
	}
	outA2OK, _ := a2.Execute(ctx, blocks.ExecContext{
		Host:   jpHost,
		Vars:   map[string]any{"host": map[string]any{"name": jpHost.Name}},
		Params: map[string]any{"remotePath": "/etc/sing-box/config.json", "content": `{"note":"JP-Tokyo-01"}`, "createBackup": true},
	}, deps)
	if outA2OK.Status != "pass" || outA2OK.Output["backupPath"] == "" {
		t.Fatalf("expected A2 pass with .bak backup, got %+v", outA2OK)
	}

	// 3. A3 + A4 + A5 on lxc-nat-05 (nat-lxc-bbr + komari/cfsm SOPs)
	lxcHost, _ := h.st.GetHost(ctx, "lxc-nat-05")
	a3, _ := h.reg.Get("action.linux_init")
	outA3, _ := a3.Execute(ctx, blocks.ExecContext{
		Host: lxcHost,
		Vars: map[string]any{"画像": map[string]any{"virt": "lxc", "os": "Alpine Linux v3.20", "privilegeCmd": "doas"}},
		Params: map[string]any{"enableBbr": true, "enableFirewall": true, "allowPorts": "22,10010"},
	}, deps)
	if outA3.Status != "pass" || outA3.Output["patch_blocked_lxc"] != true {
		t.Fatalf("expected A3 pass with patch_blocked_lxc=true, got %+v", outA3)
	}

	a4, _ := h.reg.Get("action.probe_deploy")
	outA4, _ := a4.Execute(ctx, blocks.ExecContext{
		Host:   lxcHost,
		Params: map[string]any{"driver": "komari", "endpoint": "https://probe.local", "token": "km_live_998877"},
	}, deps)
	if outA4.Status != "pass" || outA4.Output["disableWebSsh"] != true || outA4.Output["openrc"] != true {
		t.Fatalf("expected A4 pass with disableWebSsh & openrc, got %+v", outA4)
	}
	if strings.Contains(outA4.Logs, "km_live_998877") {
		t.Fatalf("A4 logs leaked token: %s", outA4.Logs)
	}

	// A5 SOP rejection tests (T2-F17-01): 127.0.0.1:40000, urltest in AI shunt, NAT out-of-range
	a5, _ := h.reg.Get("action.protocol_deploy")
	outSOP1, _ := a5.Execute(ctx, blocks.ExecContext{
		Host:   lxcHost,
		Params: map[string]any{"listenPort": 443},
	}, deps)
	if outSOP1.Status != "error" || outSOP1.Output["sopRejected"] != true {
		t.Fatalf("expected NAT port 443 rejected on 10000-10050, got %+v", outSOP1)
	}
	outSOP2, _ := a5.Execute(ctx, blocks.ExecContext{
		Host:   jpHost,
		Params: map[string]any{"listenPort": 443, "configJson": `{"outbounds":[{"type":"socks","server":"127.0.0.1","server_port":40000}]}`},
	}, deps)
	if outSOP2.Status != "error" || outSOP2.Output["sopRejected"] != true {
		t.Fatalf("expected blind 127.0.0.1:40000 WARP blackhole rejected, got %+v", outSOP2)
	}
	outSOP3, _ := a5.Execute(ctx, blocks.ExecContext{
		Host:   jpHost,
		Params: map[string]any{"listenPort": 443, "configJson": `{"outbounds":[{"type":"urltest","tag":"🤖 AI 稳定专线"}]}`},
	}, deps)
	if outSOP3.Status != "error" || outSOP3.Output["sopRejected"] != true {
		t.Fatalf("expected urltest inside AI 稳定专线 rejected, got %+v", outSOP3)
	}

	// 4. A7 mobile stripping (<=10 rule_sets, no process_*) + SHA-256 readback verification
	a7, _ := h.reg.Get("action.notify_export")
	outA7, _ := a7.Execute(ctx, blocks.ExecContext{
		Host:         jpHost,
		WorkflowID:   "wf_test",
		WorkflowName: "Test",
		Params: map[string]any{
			"targetClient": "mobile",
			"publishMode":  "ssh_caddy",
			"remotePath":   "/var/www/sub/mobile.json",
			"publishUrl":   h.probeTS.URL + "/sub/mobile.json?hostId=jp-tokyo-01",
		},
	}, deps)
	if outA7.Status != "pass" || outA7.Output["readbackVerified"] != true {
		t.Fatalf("expected A7 mobile + SHA-256 readback pass, got %+v", outA7)
	}
	art, _ := outA7.Output["artifact"].(map[string]any)
	if _, hasProc := art["find-process-mode"]; hasProc {
		t.Fatalf("mobile artifact must strip find-process-mode")
	}
	// Verify SHA-256 matches file on disk
	rawSub, err := os.ReadFile(filepath.Join(h.sshSrv.FSRoot("jp-tokyo-01"), "var", "www", "sub", "mobile.json"))
	if err != nil {
		t.Fatalf("read mobile.json on disk: %v", err)
	}
	diskSum := sha256.Sum256(rawSub)
	if hex.EncodeToString(diskSum[:]) != outA7.Output["sha256"] {
		t.Fatalf("SHA-256 mismatch")
	}
}

func TestAI2StructuredExtractAndTriggers(t *testing.T) {
	h := newBlocksHarness(t)
	ctx := context.Background()
	deps := directDeps{h: h}

	h.httpSrv.SetLLMRules([]agenthttp.LLMRule{
		{
			Target:             "oai",
			UserPromptContains: "Extract merchant",
			Action:             "stream_script",
			Script: []agenthttp.ScriptStep{
				{Kind: "text", Text: `{"host":"203.0.113.55","port":22022,"username":"root","region":"JP"}`},
			},
		},
	})
	ai2, _ := h.reg.Get("agent.structured_extract")
	out, err := ai2.Execute(ctx, blocks.ExecContext{
		Params: map[string]any{
			"rawText": "Extract merchant VPS: IP 203.0.113.55 port 22022 user root",
		},
	}, deps)
	if err != nil || out.Status != "pass" {
		t.Fatalf("AI2 failed: %+v (%v)", out, err)
	}
	ext, _ := out.Output["extracted"].(map[string]any)
	if ext["host"] != "203.0.113.55" {
		t.Fatalf("unexpected extracted JSON: %+v", ext)
	}

	// Verify T1, T2, T3, T4, S1, S2, S3 execute cleanly
	jpHost, _ := h.st.GetHost(ctx, "jp-tokyo-01")
	for _, bt := range []string{
		"trigger.manual", "trigger.merchant_email", "trigger.cron", "trigger.threshold_alert",
		"target.host_filter", "target.multihost_strategy", "target.result_aggregator",
	} {
		ex, _ := h.reg.Get(bt)
		res, err := ex.Execute(ctx, blocks.ExecContext{
			Host:       jpHost,
			AllHostIDs: []string{"jp-tokyo-01"},
			Params: map[string]any{
				"rawEmail": "Host: 203.0.113.10\nPort: 22\nUser: root\nPassword: SecretEmailPass!\nTag: 直连",
			},
		}, deps)
		if err != nil || (res.Status != "pass" && res.Status != "fail") {
			t.Fatalf("block %s failed: %+v (%v)", bt, res, err)
		}
		if strings.Contains(res.Logs, "SecretEmailPass!") {
			t.Fatalf("T2 leaked email password")
		}
	}
}

func TestInspectSpeedtestCappedSSHAndReturnRouteErrors(t *testing.T) {
	h := newBlocksHarness(t)
	// Explicitly clear ROUTEHELM_SPEEDTEST_URL so SSH execution path runs
	t.Setenv("ROUTEHELM_SPEEDTEST_URL", "")
	ctx := context.Background()
	deps := directDeps{h: h}

	jpHost, err := h.st.GetHost(ctx, "jp-tokyo-01")
	if err != nil {
		t.Fatalf("GetHost jp-tokyo-01: %v", err)
	}
	lxcHost, err := h.st.GetHost(ctx, "lxc-nat-05")
	if err != nil {
		t.Fatalf("GetHost lxc-nat-05: %v", err)
	}

	i5, _ := h.reg.Get("inspect.speedtest_capped")

	// 1. Dynamic maxMb=2 on jp-tokyo-01 (no url param, no env override)
	outJP, err := i5.Execute(ctx, blocks.ExecContext{
		RunID:  "r-speed-jp",
		Host:   jpHost,
		Params: map[string]any{"maxMb": 2, "reserveMinGb": 10.0},
	}, deps)
	if err != nil || outJP.Status != "pass" || !outJP.ZeroWrite {
		t.Fatalf("expected jp-tokyo-01 SSH speedtest pass, got out=%+v err=%v", outJP, err)
	}
	if gotBytes, _ := outJP.Output["bytesTransferred"].(int64); gotBytes != 2*1024*1024 {
		t.Fatalf("expected dynamic 2MB (%d), got %d", 2*1024*1024, gotBytes)
	}
	mbps, _ := outJP.Output["mbps"].(float64)
	elapsedMs, _ := outJP.Output["elapsedMs"].(int64)
	if mbps <= 0 || elapsedMs <= 0 || mbps == 420.5 {
		t.Fatalf("expected real computed mbps/elapsedMs, got mbps=%v elapsedMs=%v", mbps, elapsedMs)
	}

	// 2. Dynamic maxMb=3 on Alpine lxc-nat-05 (wget branch)
	outLXC, err := i5.Execute(ctx, blocks.ExecContext{
		RunID:  "r-speed-lxc",
		Host:   lxcHost,
		Params: map[string]any{"maxMb": 3, "reserveMinGb": 10.0},
	}, deps)
	if err != nil || outLXC.Status != "pass" || !outLXC.ZeroWrite {
		t.Fatalf("expected lxc-nat-05 SSH speedtest pass, got out=%+v err=%v", outLXC, err)
	}
	if gotBytes, _ := outLXC.Output["bytesTransferred"].(int64); gotBytes != 3*1024*1024 {
		t.Fatalf("expected dynamic 3MB (%d), got %d", 3*1024*1024, gotBytes)
	}
	if h.sshSrv.MutatingCount("jp-tokyo-01") != 0 || h.sshSrv.MutatingCount("lxc-nat-05") != 0 {
		t.Fatalf("expected 0 mutating commands for inspect.speedtest_capped")
	}

	// 3. Non-zero exit code fault
	h.sshSrv.SetSpeedtestFault("jp-tokyo-01", 28, "curl: (28) Operation timed out")
	outFault, _ := i5.Execute(ctx, blocks.ExecContext{
		RunID:  "r-speed-fault",
		Host:   jpHost,
		Params: map[string]any{"maxMb": 2},
	}, deps)
	if outFault.Status != "error" || outFault.OutPort != "error" || !outFault.ZeroWrite {
		t.Fatalf("expected error on non-zero exit, got %+v", outFault)
	}
	h.sshSrv.SetSpeedtestFault("jp-tokyo-01", 0, "")

	// 4. Malformed stdout (exit 0 without SPEEDTEST_BYTES=)
	h.sshSrv.SetSpeedtestMalformed("jp-tokyo-01", true)
	outMalformed, _ := i5.Execute(ctx, blocks.ExecContext{
		RunID:  "r-speed-malformed",
		Host:   jpHost,
		Params: map[string]any{"maxMb": 2},
	}, deps)
	if outMalformed.Status != "error" || outMalformed.OutPort != "error" || !outMalformed.ZeroWrite {
		t.Fatalf("expected error on malformed stdout, got %+v", outMalformed)
	}
	h.sshSrv.SetSpeedtestMalformed("jp-tokyo-01", false)

	// 5. Invalid URL rejected before calling SSH
	beforeAudit := len(h.sshSrv.AuditLog("jp-tokyo-01"))
	outBadURL, _ := i5.Execute(ctx, blocks.ExecContext{
		RunID:  "r-speed-badurl",
		Host:   jpHost,
		Params: map[string]any{"maxMb": 2, "url": "ftp://bad;id"},
	}, deps)
	if outBadURL.Status != "error" || outBadURL.OutPort != "error" || !outBadURL.ZeroWrite {
		t.Fatalf("expected error on invalid url, got %+v", outBadURL)
	}
	if afterAudit := len(h.sshSrv.AuditLog("jp-tokyo-01")); afterAudit != beforeAudit {
		t.Fatalf("expected no SSH command executed for invalid URL (%d -> %d)", beforeAudit, afterAudit)
	}

	// 6. Quota guard skips transfer when remaining < reserveMinGb
	lowQuotaHost := jpHost
	lowQuotaHost.MonthlyBwGB = 100
	lowQuotaHost.UsedBwGB = 95
	outQuota, _ := i5.Execute(ctx, blocks.ExecContext{
		RunID:  "r-speed-quota",
		Host:   lowQuotaHost,
		Params: map[string]any{"maxMb": 2, "reserveMinGb": 10.0},
	}, deps)
	if outQuota.Status != "fail" || outQuota.OutPort != "fail" || outQuota.Output["skippedQuota"] != true {
		t.Fatalf("expected fail/skippedQuota when remaining < reserve, got %+v", outQuota)
	}

	// 7. inspect.return_route fails on non-zero exit code & invalid targetIp
	i4, _ := h.reg.Get("inspect.return_route")
	h.sshSrv.SetReturnRouteFault("jp-tokyo-01", true)
	outRouteErr, _ := i4.Execute(ctx, blocks.ExecContext{
		RunID:  "r-route-err",
		Host:   jpHost,
		Params: map[string]any{"targetIp": "202.97.33.1"},
	}, deps)
	if outRouteErr.Status != "error" || outRouteErr.OutPort != "error" || !outRouteErr.ZeroWrite {
		t.Fatalf("expected inspect.return_route error on exit 127, got %+v", outRouteErr)
	}
	h.sshSrv.SetReturnRouteFault("jp-tokyo-01", false)

	outRouteBadIP, _ := i4.Execute(ctx, blocks.ExecContext{
		RunID:  "r-route-badip",
		Host:   jpHost,
		Params: map[string]any{"targetIp": "1.1.1.1; rm -rf /"},
	}, deps)
	if outRouteBadIP.Status != "error" || outRouteBadIP.OutPort != "error" {
		t.Fatalf("expected inspect.return_route error on invalid targetIp, got %+v", outRouteBadIP)
	}
}

func TestActionNotifyExportCloudflareR2SigV4(t *testing.T) {
	h := newBlocksHarness(t)
	ctx := context.Background()
	deps := directDeps{h: h}
	jpHost, _ := h.st.GetHost(ctx, "jp-tokyo-01")

	const r2Access = "R2ACCESSKEY12345"
	const r2Secret = "r2-super-secret-signing-key-9988"
	r2Meta, err := h.v.Store(ctx, vault.ScopeGeneric, "R2 Key", vault.KindGenericSecret, vault.SecretPayload{
		Username: r2Access,
		Secret:   r2Secret,
	})
	if err != nil {
		t.Fatalf("v.Store R2 key: %v", err)
	}

	var mu sync.Mutex
	objects := map[string][]byte{}
	var gotAuth, gotPayloadHash, gotMethod string

	r2Server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodPut:
			body, _ := io.ReadAll(r.Body)
			mu.Lock()
			gotMethod = r.Method
			gotAuth = r.Header.Get("Authorization")
			gotPayloadHash = r.Header.Get("x-amz-content-sha256")
			objects[r.URL.Path] = body
			mu.Unlock()
			w.WriteHeader(http.StatusOK)
		case http.MethodGet:
			mu.Lock()
			data, ok := objects[r.URL.Path]
			mu.Unlock()
			if !ok {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write(data)
		default:
			w.WriteHeader(http.StatusMethodNotAllowed)
		}
	}))
	defer r2Server.Close()

	a7, _ := h.reg.Get("action.notify_export")
	out, err := a7.Execute(ctx, blocks.ExecContext{
		Host:         jpHost,
		WorkflowID:   "wf_r2",
		WorkflowName: "R2 Export",
		Params: map[string]any{
			"targetClient": "mobile",
			"publishMode":  "cloudflare_r2",
			"remotePath":   "sub/mobile.json",
			"r2Endpoint":   r2Server.URL + "/bucket",
			"r2SecretRef":  r2Meta.Ref,
			"publishUrl":   r2Server.URL + "/bucket/sub/mobile.json",
		},
	}, deps)
	if err != nil || out.Status != "pass" || out.Output["readbackVerified"] != true || out.Output["r2Uploaded"] != true {
		t.Fatalf("expected cloudflare_r2 SigV4 PUT + readback pass, got out=%+v err=%v", out, err)
	}

	mu.Lock()
	defer mu.Unlock()
	if gotMethod != http.MethodPut || !strings.HasPrefix(gotAuth, "AWS4-HMAC-SHA256 Credential="+r2Access+"/") || !strings.Contains(gotAuth, "Signature=") {
		t.Fatalf("unexpected SigV4 headers: method=%s auth=%q", gotMethod, gotAuth)
	}
	if gotPayloadHash != out.Output["sha256"] {
		t.Fatalf("x-amz-content-sha256 mismatch: got %s want %v", gotPayloadHash, out.Output["sha256"])
	}
	if strings.Contains(out.Logs, r2Secret) || strings.Contains(out.Error, r2Secret) {
		t.Fatalf("R2 secret leaked in output/logs")
	}

	// Missing endpoint/secretRef fails cleanly
	outMissing, _ := a7.Execute(ctx, blocks.ExecContext{
		Host:   jpHost,
		Params: map[string]any{"publishMode": "cloudflare_r2"},
	}, deps)
	if outMissing.Status != "error" || outMissing.OutPort != "error" {
		t.Fatalf("expected error on missing R2 config, got %+v", outMissing)
	}

	// Unsupported publishMode fails cleanly
	outUnsupported, _ := a7.Execute(ctx, blocks.ExecContext{
		Host:   jpHost,
		Params: map[string]any{"publishMode": "ftp_legacy"},
	}, deps)
	if outUnsupported.Status != "error" || outUnsupported.OutPort != "error" {
		t.Fatalf("expected error on unsupported publishMode, got %+v", outUnsupported)
	}
}

func TestBlocks_RejectShellMetacharactersInPortsUnitAndConfigPath(t *testing.T) {
	h := newBlocksHarness(t)
	ctx := context.Background()
	jpHost, _ := h.st.GetHost(ctx, "jp-tokyo-01")
	deps := directDeps{h: h}

	// 1. action.linux_init rejects shell metacharacters in allowPorts
	a3, _ := h.reg.Get("action.linux_init")
	for _, badPorts := range []string{"22; id > /tmp/pwned", "22 | cat /etc/passwd", "22$(id)", "22\n443", "99999"} {
		if err := a3.Validate(map[string]any{"enableFirewall": true, "allowPorts": badPorts}); err == nil {
			t.Fatalf("expected Validate to reject allowPorts=%q", badPorts)
		}
		out, err := a3.Execute(ctx, blocks.ExecContext{
			Host:   jpHost,
			Params: map[string]any{"enableBbr": false, "enableFirewall": true, "allowPorts": badPorts},
		}, deps)
		if err == nil || out.Status != "error" {
			t.Fatalf("expected Execute to reject allowPorts=%q, got out=%+v err=%v", badPorts, out, err)
		}
	}

	// 2. inspect.logs_pull rejects shell metacharacters in unit
	logsBlk, _ := h.reg.Get("inspect.logs_pull")
	for _, badUnit := range []string{"ssh; rm -rf /", "sing-box && id", "unit`id`", "../etc/passwd"} {
		if err := logsBlk.Validate(map[string]any{"unit": badUnit}); err == nil {
			t.Fatalf("expected Validate to reject unit=%q", badUnit)
		}
		out, err := logsBlk.Execute(ctx, blocks.ExecContext{
			Host:   jpHost,
			Params: map[string]any{"unit": badUnit, "lines": 10},
		}, deps)
		if err == nil || out.Status != "error" {
			t.Fatalf("expected Execute to reject unit=%q, got out=%+v err=%v", badUnit, out, err)
		}
	}

	// 3. action.protocol_deploy rejects unsafe configPath
	a5, _ := h.reg.Get("action.protocol_deploy")
	for _, badPath := range []string{`/tmp/"$(id)".json`, "/etc/sing-box/config.json;id", "/etc/sing-box/`id`.json"} {
		if err := a5.Validate(map[string]any{"configPath": badPath}); err == nil {
			t.Fatalf("expected Validate to reject configPath=%q", badPath)
		}
		out, err := a5.Execute(ctx, blocks.ExecContext{
			Host:   jpHost,
			Params: map[string]any{"configPath": badPath},
		}, deps)
		if err == nil || out.Status != "error" {
			t.Fatalf("expected Execute to reject configPath=%q, got out=%+v err=%v", badPath, out, err)
		}
	}

	// 4. action.probe_deploy rejects unsafe endpoints/control-char tokens and POSIX-quotes endpoint/token/host.Name
	a4, _ := h.reg.Get("action.probe_deploy")
	beforeProbeAudit := len(h.sshSrv.AuditLog("jp-tokyo-01"))
	for _, badEndpoint := range []string{
		"https://probe.local; id > /tmp/pwned",
		"https://probe.local$(id)",
		"https://probe.local\nid",
		"https://probe.local extra",
		"ftp://probe.local",
		"javascript:alert(1)",
	} {
		if err := a4.Validate(map[string]any{"driver": "komari", "endpoint": badEndpoint}); err == nil {
			t.Fatalf("expected Validate to reject endpoint=%q", badEndpoint)
		}
		out, err := a4.Execute(ctx, blocks.ExecContext{
			Host:   jpHost,
			Params: map[string]any{"driver": "komari", "endpoint": badEndpoint, "token": "tok"},
		}, deps)
		if err == nil || out.Status != "error" {
			t.Fatalf("expected Execute to reject endpoint=%q, got out=%+v err=%v", badEndpoint, out, err)
		}
	}
	for _, badToken := range []string{"tok\nid", "tok\rid", "tok\x00id"} {
		if err := a4.Validate(map[string]any{"driver": "cfsm", "endpoint": "https://probe.local", "token": badToken}); err == nil {
			t.Fatalf("expected Validate to reject control-char token=%q", badToken)
		}
		out, err := a4.Execute(ctx, blocks.ExecContext{
			Host:   jpHost,
			Params: map[string]any{"driver": "cfsm", "endpoint": "https://probe.local", "token": badToken},
		}, deps)
		if err == nil || out.Status != "error" {
			t.Fatalf("expected Execute to reject control-char token=%q, got out=%+v err=%v", badToken, out, err)
		}
	}
	if len(h.sshSrv.AuditLog("jp-tokyo-01")) != beforeProbeAudit {
		t.Fatalf("expected zero SSH commands executed for rejected probe_deploy params")
	}

	// Verify POSIX single-quoting in komari and cfsm when token or host.Name contains metacharacters
	injectHost := jpHost
	injectHost.Name = "Node; echo PWNED_NAME $(id)"
	for _, drv := range []string{"komari", "cfsm"} {
		outSafe, err := a4.Execute(ctx, blocks.ExecContext{
			Host: injectHost,
			Params: map[string]any{
				"driver":   drv,
				"endpoint": "https://probe.local:8443",
				"token":    "tok; id $(whoami)'quote",
			},
		}, deps)
		if err != nil || outSafe.Status != "pass" {
			t.Fatalf("expected %s with quoted metacharacters to pass, got out=%+v err=%v", drv, outSafe, err)
		}
	}
	audit := h.sshSrv.AuditLog("jp-tokyo-01")
	var komariCmd, cfsmCmd string
	for _, entry := range audit[beforeProbeAudit:] {
		if strings.Contains(entry.Detail, "komari-agent -e ") {
			komariCmd = entry.Detail
		}
		if strings.Contains(entry.Detail, "CFSM_SECRET=") {
			cfsmCmd = entry.Detail
		}
	}
	wantQuotedEndpoint := "'https://probe.local:8443'"
	wantQuotedToken := `'tok; id $(whoami)'\''quote'`
	wantQuotedHost := `'Node; echo PWNED_NAME $(id)'`
	if !strings.Contains(komariCmd, "KOMARI_TOKEN="+wantQuotedToken) ||
		!strings.Contains(komariCmd, "-e "+wantQuotedEndpoint) ||
		strings.Contains(komariCmd, " -t ") {
		t.Fatalf("expected komari command to pass POSIX-quoted KOMARI_TOKEN env (no -t CLI arg), got %q", komariCmd)
	}
	if !strings.Contains(cfsmCmd, "CFSM_SECRET="+wantQuotedToken) ||
		strings.Contains(cfsmCmd, "-secret=") ||
		!strings.Contains(cfsmCmd, "-url="+wantQuotedEndpoint) ||
		!strings.Contains(cfsmCmd, "-name="+wantQuotedHost) {
		t.Fatalf("expected cfsm command to pass POSIX-quoted CFSM_SECRET env (no -secret= CLI arg), got %q", cfsmCmd)
	}
}

func TestBlocks_TemplateInterpolationInValidateAndExecute(t *testing.T) {
	h := newBlocksHarness(t)
	ctx := context.Background()

	// Rename jp-tokyo-01 to an ASCII systemd-unit-safe name so {{ host.name }} works in unit and configPath
	jpHost, err := h.st.GetHost(ctx, "jp-tokyo-01")
	if err != nil {
		t.Fatalf("GetHost: %v", err)
	}
	jpHost.Name = "sing-box"
	if err := h.st.UpsertHost(ctx, jpHost); err != nil {
		t.Fatalf("UpsertHost: %v", err)
	}

	def := workflow.Definition{
		ID:   "wf_interp_validate_exec",
		Name: "Interpolated Params Workflow",
		Nodes: []workflow.Node{
			{ID: "t1", BlockType: "trigger.manual", Title: "Trigger"},
			{ID: "a3", BlockType: "action.linux_init", Title: "Init", Params: map[string]any{"enableBbr": false, "enableFirewall": true, "allowPorts": "{{ trigger.ports }}"}},
			{ID: "i6", BlockType: "inspect.logs_pull", Title: "Logs", Params: map[string]any{"unit": "{{ host.name }}", "lines": 10}},
			{ID: "a5", BlockType: "action.protocol_deploy", Title: "Deploy", Params: map[string]any{"listenPort": 443, "configPath": "/etc/sing-box/{{ host.name }}.json"}},
			{ID: "a4", BlockType: "action.probe_deploy", Title: "Probe", Params: map[string]any{"driver": "komari", "endpoint": "{{ trigger.endpoint }}", "token": "safe-tok"}},
		},
		Edges: []workflow.Edge{
			{ID: "e1", FromNodeID: "t1", FromPort: "pass", ToNodeID: "a3"},
			{ID: "e2", FromNodeID: "a3", FromPort: "pass", ToNodeID: "i6"},
			{ID: "e3", FromNodeID: "i6", FromPort: "pass", ToNodeID: "a5"},
			{ID: "e4", FromNodeID: "a5", FromPort: "pass", ToNodeID: "a4"},
		},
	}

	rep := h.wfMgr.ValidateWorkflow(def)
	if !rep.Valid {
		t.Fatalf("expected ValidateWorkflow to accept {{ }} templates, got %+v", rep)
	}

	runOK, err := h.wfMgr.RunWorkflow(ctx, workflow.RunRequest{
		Definition: &def,
		HostIDs:    []string{"jp-tokyo-01"},
		TriggerPayload: map[string]any{
			"ports":    "22,443",
			"endpoint": "https://probe.local",
		},
	})
	if err != nil || runOK.Status != "passed" {
		t.Fatalf("expected interpolated workflow to pass, got %+v (%v)", runOK, err)
	}

	// Interpolated shell metacharacters must STILL be rejected at Execute time
	runBadPorts, err := h.wfMgr.RunWorkflow(ctx, workflow.RunRequest{
		Definition: &def,
		HostIDs:    []string{"jp-tokyo-01"},
		TriggerPayload: map[string]any{
			"ports":    "22; id",
			"endpoint": "https://probe.local",
		},
	})
	if err != nil {
		t.Fatalf("RunWorkflow bad ports unexpected error: %v", err)
	}
	if runBadPorts.Status != "failed" || !strings.Contains(runBadPorts.HostStates["jp-tokyo-01"].Error, "allowPorts") {
		t.Fatalf("expected interpolated metacharacter ports rejected, got %+v", runBadPorts)
	}

	runBadEndpoint, err := h.wfMgr.RunWorkflow(ctx, workflow.RunRequest{
		Definition: &def,
		HostIDs:    []string{"jp-tokyo-01"},
		TriggerPayload: map[string]any{
			"ports":    "22,443",
			"endpoint": "https://probe.local; id",
		},
	})
	if err != nil {
		t.Fatalf("RunWorkflow bad endpoint unexpected error: %v", err)
	}
	if runBadEndpoint.Status != "failed" || !strings.Contains(runBadEndpoint.HostStates["jp-tokyo-01"].Error, "endpoint") {
		t.Fatalf("expected interpolated metacharacter endpoint rejected, got %+v", runBadEndpoint)
	}
}

func TestBlocks_GateAgentAndE2EVerifyUnitCoverage(t *testing.T) {
	h := newBlocksHarness(t)
	ctx := context.Background()
	jpHost, _ := h.st.GetHost(ctx, "jp-tokyo-01")
	deps := directDeps{h: h}

	// gate.if_switch pass, fail, and invalid expression error
	g1, _ := h.reg.Get("gate.if_switch")
	outPass, _ := g1.Execute(ctx, blocks.ExecContext{
		Host:   jpHost,
		Vars:   map[string]any{"画像": map[string]any{"virt": "kvm"}},
		Params: map[string]any{"expression": "{{ 画像.virt != 'openvz' }}"},
	}, deps)
	if outPass.OutPort != "pass" {
		t.Fatalf("expected pass, got %+v", outPass)
	}
	outFail, _ := g1.Execute(ctx, blocks.ExecContext{
		Host:   jpHost,
		Vars:   map[string]any{"画像": map[string]any{"virt": "openvz"}},
		Params: map[string]any{"expression": "{{ 画像.virt != 'openvz' }}"},
	}, deps)
	if outFail.OutPort != "fail" {
		t.Fatalf("expected fail, got %+v", outFail)
	}
	outErr, _ := g1.Execute(ctx, blocks.ExecContext{
		Host:   jpHost,
		Params: map[string]any{"expression": "{{ unknown_var.x == 1 }}"},
	}, deps)
	if outErr.Status != "error" {
		t.Fatalf("expected error on unknown var, got %+v", outErr)
	}

	// gate.manual_gate waiting_gate -> resumed pass/fail
	g4, _ := h.reg.Get("gate.manual_gate")
	mgWait, _ := g4.Execute(ctx, blocks.ExecContext{
		Host:   jpHost,
		RunID:  "run_mg_1",
		NodeID: "gate_m",
		Params: map[string]any{"title": "Confirm Rollout"},
	}, deps)
	if mgWait.Status != "waiting_gate" || mgWait.Output["waitingGate"] != true {
		t.Fatalf("expected waiting_gate, got %+v", mgWait)
	}
	mgResumed, _ := g4.Execute(ctx, blocks.ExecContext{
		Host:         jpHost,
		IsResumed:    true,
		ManualOption: "fail",
	}, deps)
	if mgResumed.OutPort != "fail" {
		t.Fatalf("expected manual_gate fail branch, got %+v", mgResumed)
	}

	// agent.log_analyze & agent.structured_extract
	h.httpSrv.SetLLMRules([]agenthttp.LLMRule{
		{Target: "oai", Action: "stream_script", Script: []agenthttp.ScriptStep{{Kind: "text", Text: `{"host":"10.0.0.2","port":22,"username":"root","summary":"ok"}`}}},
		{Target: "magpie", Action: "stream_script", Script: []agenthttp.ScriptStep{{Kind: "text", Text: `{"host":"10.0.0.2","port":22,"username":"root","summary":"ok"}`}}},
	})
	ai1, _ := h.reg.Get("agent.log_analyze")
	ai1Out, _ := ai1.Execute(ctx, blocks.ExecContext{
		Host:       jpHost,
		WorkflowID: "wf_unit",
		RunID:      "run_unit",
		NodeID:     "n_ai1",
		Params:     map[string]any{"logsText": "ERROR[01] TLS handshake timeout"},
	}, deps)
	if ai1Out.Status != "pass" || ai1Out.Output["sessionId"] == "" {
		t.Fatalf("expected agent.log_analyze pass, got %+v", ai1Out)
	}
	ai2, _ := h.reg.Get("agent.structured_extract")
	ai2Out, _ := ai2.Execute(ctx, blocks.ExecContext{
		Host:   jpHost,
		Params: map[string]any{"rawText": "IP 10.0.0.2 port 22 user root"},
	}, deps)
	if ai2Out.Status != "pass" || ai2Out.Output["extracted"] == nil {
		t.Fatalf("expected agent.structured_extract pass, got %+v", ai2Out)
	}

	// action.e2e_verify pass & fail-with-rollback
	a6, _ := h.reg.Get("action.e2e_verify")
	_, _ = h.sshMgr.SaveTextFile(ctx, "jp-tokyo-01", "/etc/sing-box/config.json.prev", `{"log":{"level":"warn"}}`, false)
	e2ePass, _ := a6.Execute(ctx, blocks.ExecContext{
		Host:   jpHost,
		Params: map[string]any{"configPath": "/etc/sing-box/config.json", "e2eUrl": h.probeTS.URL + "/e2e-check?hostId=jp-tokyo-01"},
	}, deps)
	if e2ePass.Status != "pass" {
		t.Fatalf("expected action.e2e_verify pass, got %+v", e2ePass)
	}
	h.sshSrv.SetServiceActionFault("jp-tokyo-01", true, true)
	defer h.sshSrv.SetServiceActionFault("jp-tokyo-01", false, false)
	e2eFail, _ := a6.Execute(ctx, blocks.ExecContext{
		Host:   jpHost,
		Params: map[string]any{"configPath": "/etc/sing-box/config.json"},
	}, deps)
	if e2eFail.Status != "error" || e2eFail.Output["rolledBack"] != true {
		t.Fatalf("expected action.e2e_verify rollback on failure, got %+v", e2eFail)
	}
}
