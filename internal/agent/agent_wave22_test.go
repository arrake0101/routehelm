package agent

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"routehelm/internal/config"
	"routehelm/internal/vault"
)

type mockWave22SubPort struct {
	*mockSubscriptionPort
	routeCalls []map[string]any
}

func (m *mockWave22SubPort) SimulateRoute(_ context.Context, raw map[string]any) (map[string]any, error) {
	m.routeCalls = append(m.routeCalls, raw)
	return map[string]any{
		"routingProfileId":   stringArg(raw, "routingProfileId"),
		"target":             stringArg(raw, "target"),
		"targetKind":         "domain",
		"queryType":          stringArg(raw, "queryType"),
		"matchedLayer":       "L1",
		"matchedRule":        "domain_suffix:openai.com",
		"targetSlot":         "strict",
		"dnsRouteNote":       "Strict slot DoH (IPv4 only)",
		"candidateNodeCount": 2,
		"candidateSample":    []string{"JP-Strict-01", "SG-Strict-02"},
		"clashImportUrl":        "clash://install-config?url=https://sub.example.com/s/LEAKED_CLASH_TOKEN_444.yaml",
		"shadowrocketImportUrl": "shadowrocket://add/sub://LEAKED_SR_TOKEN_555?remark=Test",
	}, nil
}

type mockWave22ChmodPort struct {
	calls []struct {
		HostID     string
		RemotePath string
		ModeOctal  string
	}
}

func (m *mockWave22ChmodPort) Chmod(_ context.Context, hostID, remotePath, modeOctal string) (map[string]any, error) {
	m.calls = append(m.calls, struct {
		HostID     string
		RemotePath string
		ModeOctal  string
	}{hostID, remotePath, modeOctal})
	return map[string]any{
		"name":       "config.json",
		"path":       remotePath,
		"mode":       modeOctal,
		"isDir":      false,
		"size":       512,
		"token":      "MUST_NEVER_LEAK_SFTP_TOKEN",
	}, nil
}

type mockWave22SnippetPort struct {
	snippets []map[string]any
	saveCnt  int
}

func (m *mockWave22SnippetPort) ListSnippets(_ context.Context) ([]map[string]any, error) {
	out := make([]map[string]any, len(m.snippets))
	copy(out, m.snippets)
	return out, nil
}

func (m *mockWave22SnippetPort) SaveSnippets(_ context.Context, snippets []map[string]any) ([]map[string]any, error) {
	m.saveCnt++
	m.snippets = make([]map[string]any, len(snippets))
	copy(m.snippets, snippets)
	return m.snippets, nil
}

func TestWave22CapabilitySwitchesAndToolDefs(t *testing.T) {
	mgr, _, _, cfg, _, _, _, _, _, _ := newWave21TestHarness(t)
	ctx := context.Background()
	sess, err := mgr.CreateSession(ctx, CreateSessionInput{Title: "Wave22 Cap Test"})
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}

	// 1. Exact 13 capabilities with Wave 22 tools wired into expected switches.
	caps := mgr.ListCapabilities()
	if len(caps) != 13 {
		t.Fatalf("expected 13 capabilities, got %d", len(caps))
	}
	hasTool := func(capKey, toolName string) bool {
		for _, c := range caps {
			if c.Key == capKey {
				for _, tn := range c.ToolNames {
					if tn == toolName {
						return true
					}
				}
			}
		}
		return false
	}
	if !hasTool("subscriptionRead", "sub_route_test") {
		t.Fatalf("expected sub_route_test under subscriptionRead")
	}
	if !hasTool("vpsManage", "terminal_snippet_manage") {
		t.Fatalf("expected terminal_snippet_manage under vpsManage")
	}
	if !hasTool("sftpTransfer", "sftp_chmod") {
		t.Fatalf("expected sftp_chmod under sftpTransfer")
	}

	// 2. sftpTransfer defaults OFF -> sftp_chmod hidden & blocked.
	for _, td := range mgr.caps.ToolDefinitions(cfg.Get()) {
		if td.Name == "sftp_chmod" {
			t.Fatalf("sftp_chmod must not be advertised while sftpTransfer=false")
		}
	}
	if _, err := mustExecTool(t, mgr, sess.ID, "sftp_chmod", map[string]any{
		"hostId":     "jp-01",
		"remotePath": "/etc/sing-box/config.json",
		"modeOctal":  "0600",
	}); !errors.Is(err, ErrCapabilityDisabled) {
		t.Fatalf("expected ErrCapabilityDisabled for sftp_chmod by default, got %v", err)
	}

	// 3. Disable subscriptionRead -> hides & blocks sub_route_test.
	setCapTest(t, cfg, config.PatchOp{Path: "agent.capabilities.subscriptionRead", Value: false})
	for _, td := range mgr.caps.ToolDefinitions(cfg.Get()) {
		if td.Name == "sub_route_test" {
			t.Fatalf("sub_route_test must be hidden when subscriptionRead=false")
		}
	}
	if _, err := mustExecTool(t, mgr, sess.ID, "sub_route_test", map[string]any{"target": "api.openai.com"}); !errors.Is(err, ErrCapabilityDisabled) {
		t.Fatalf("expected ErrCapabilityDisabled for sub_route_test, got %v", err)
	}

	// 4. Disable vpsManage -> hides & blocks terminal_snippet_manage (even read-only list).
	setCapTest(t, cfg, config.PatchOp{Path: "agent.capabilities.vpsManage", Value: false})
	for _, td := range mgr.caps.ToolDefinitions(cfg.Get()) {
		if td.Name == "terminal_snippet_manage" {
			t.Fatalf("terminal_snippet_manage must be hidden when vpsManage=false")
		}
	}
	if _, err := mustExecTool(t, mgr, sess.ID, "terminal_snippet_manage", map[string]any{"action": "list"}); !errors.Is(err, ErrCapabilityDisabled) {
		t.Fatalf("expected ErrCapabilityDisabled for terminal_snippet_manage, got %v", err)
	}

	// 5. Capability-gated system prompt omits disabled capability sections, and includes Wave 22 rules when enabled.
	msgsDisabled := mgr.buildLLMMessages(ctx, sess.ID, "zh-CN", nil)
	if len(msgsDisabled) == 0 || strings.Contains(msgsDisabled[0].Content, "sftp_chmod") || strings.Contains(msgsDisabled[0].Content, "terminal_snippet_manage") {
		t.Fatalf("expected capability-gated system prompt to omit disabled sftpTransfer/vpsManage guidance")
	}
	setCapTest(t, cfg, config.PatchOp{Path: "agent.capabilities.subscriptionRead", Value: true})
	setCapTest(t, cfg, config.PatchOp{Path: "agent.capabilities.vpsManage", Value: true})
	setCapTest(t, cfg, config.PatchOp{Path: "agent.capabilities.sftpTransfer", Value: true})
	msgs := mgr.buildLLMMessages(ctx, sess.ID, "zh-CN", nil)
	if len(msgs) == 0 ||
		!strings.Contains(msgs[0].Content, "sub_route_test") ||
		!strings.Contains(msgs[0].Content, "clash_mihomo") ||
		!strings.Contains(msgs[0].Content, "terminal_snippet_manage") ||
		!strings.Contains(msgs[0].Content, "sftp_chmod") {
		t.Fatalf("expected system prompt to include Wave 22 routing rules when capabilities are enabled")
	}
}

func TestWave22SubRouteTestAndClashMihomo(t *testing.T) {
	mgr, st, _, cfg, baseSubPort, _, _, _, _, _ := newWave21TestHarness(t)
	setCapTest(t, cfg, config.PatchOp{Path: "agent.autonomy", Value: "strict"})
	ctx := context.Background()
	sess, err := mgr.CreateSession(ctx, CreateSessionInput{Title: "Wave22 Sub & Mihomo"})
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}

	// Wire upgraded SubscriptionPort (auto-detected as SubscriptionRouteTestPort without explicit setter!).
	w22Sub := &mockWave22SubPort{mockSubscriptionPort: baseSubPort}
	mgr.SetSubscriptionPort(w22Sub)

	// 1. Validation errors on sub_route_test.
	if _, err := mustExecTool(t, mgr, sess.ID, "sub_route_test", map[string]any{"target": ""}); err == nil {
		t.Fatalf("expected empty target rejected")
	}
	if _, err := mustExecTool(t, mgr, sess.ID, "sub_route_test", map[string]any{"target": "api.openai.com", "queryType": "MX"}); err == nil {
		t.Fatalf("expected invalid queryType rejected")
	}

	// 2. Valid read-only sub_route_test executes automatically and scrubs clashImportUrl!
	rtOut, err := mustExecTool(t, mgr, sess.ID, "sub_route_test", map[string]any{
		"target":    "api.openai.com",
		"queryType": "aaaa",
	})
	if err != nil || !rtOut.ReadOnly || rtOut.PendingHITL != nil {
		t.Fatalf("sub_route_test failed: err=%v readOnly=%v hitl=%+v", err, rtOut.ReadOnly, rtOut.PendingHITL)
	}
	if len(w22Sub.routeCalls) != 1 || stringArg(w22Sub.routeCalls[0], "queryType") != "AAAA" || stringArg(w22Sub.routeCalls[0], "routingProfileId") != "rp_official_tiered" {
		t.Fatalf("unexpected SimulateRoute call args: %+v", w22Sub.routeCalls)
	}
	rtJSON, _ := json.Marshal(rtOut.Result)
	if strings.Contains(string(rtJSON), "LEAKED_CLASH_TOKEN_444") || strings.Contains(string(rtJSON), "LEAKED_SR_TOKEN_555") {
		t.Fatalf("sub_route_test leaked import URL token: %s", string(rtJSON))
	}

	// 3. sub_profile_publish supports targetFormat="clash_mihomo" and rejects invalid targetFormat!
	if _, err := mustExecTool(t, mgr, sess.ID, "sub_profile_publish", map[string]any{
		"action":       "save",
		"name":         "Broken Format Profile",
		"targetFormat": "unknown_client",
	}); err == nil {
		t.Fatalf("expected invalid targetFormat to be rejected")
	}

	mihomoOut, err := mustExecTool(t, mgr, sess.ID, "sub_profile_publish", map[string]any{
		"action":           "save",
		"name":             "Desktop Clash Mihomo",
		"targetFormat":     "clash_mihomo",
		"routingProfileId": "rp_official_tiered",
	})
	if err != nil || mihomoOut.PendingHITL == nil || mihomoOut.PendingHITL.Kind != "sub_profile_publish" {
		t.Fatalf("expected pending HITL for clash_mihomo save, got err=%v", err)
	}
	stDone, err := mgr.ApproveHITL(ctx, mihomoOut.PendingHITL.ApprovalID, "", "", "")
	if err != nil || stDone.Status != "completed" {
		t.Fatalf("ApproveHITL(clash_mihomo save) failed: err=%v status=%q", err, stDone.Status)
	}
	rec, _ := st.GetHITLRequest(ctx, mihomoOut.PendingHITL.ApprovalID)
	if !strings.Contains(rec.PayloadJSON, "clash_mihomo") {
		t.Fatalf("expected clash_mihomo in saved HITL payload, got %s", rec.PayloadJSON)
	}
}

func TestWave22TerminalSnippetManageZeroTrustAndHITL(t *testing.T) {
	mgr, _, v, cfg, _, _, _, _, emitted, evMu := newWave21TestHarness(t)
	setCapTest(t, cfg, config.PatchOp{Path: "agent.autonomy", Value: "strict"})
	ctx := context.Background()
	sess, err := mgr.CreateSession(ctx, CreateSessionInput{Title: "Wave22 Snippets"})
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}

	// 1. Read-only list returns the 4 pre-seeded default snippets.
	listOut, err := mustExecTool(t, mgr, sess.ID, "terminal_snippet_manage", map[string]any{"action": "list"})
	if err != nil || !listOut.ReadOnly || listOut.PendingHITL != nil {
		t.Fatalf("terminal_snippet_manage(list) failed: err=%v readOnly=%v", err, listOut.ReadOnly)
	}
	listMap, _ := listOut.Result.(map[string]any)
	if intArg(listMap, "count", 0) != 4 {
		t.Fatalf("expected 4 default terminal snippets, got %+v", listMap)
	}

	// 2. Zero-trust secret & validation guards on save!
	// Seed a real secret in Vault so we verify live vaulted secrets are also blocked in snippets.
	_, verr := v.Store(ctx, vault.ScopeSSH, "Prod SSH Pass", vault.KindSSHPassword, vault.SecretPayload{Secret: "UltraSecretRootPass!9876"})
	if verr != nil {
		t.Fatalf("vault.Store: %v", verr)
	}
	for _, bad := range []map[string]any{
		{"action": "save", "label": "SSHPass Leak", "command": "sshpass -p hunter22 ssh root@1.2.3.4"},
		{"action": "save", "label": "API Key Leak", "command": "curl -H 'Authorization: Bearer sk-1234567890abcdef1234567890' https://example.com"},
		{"action": "save", "label": "Env Pass Leak", "command": "PASSWORD=mySuperSecret123 ./deploy.sh"},
		{"action": "save", "label": "Vaulted Secret Leak", "command": "echo UltraSecretRootPass!9876"},
		{"action": "save", "label": "NUL Byte", "command": "ls -la\x00whoami"},
		{"action": "save", "label": "Too Long", "command": strings.Repeat("a", config.MaxTerminalSnippetCmdLen+1)},
		{"action": "save", "label": "", "command": "uptime"},
	} {
		if _, err := mustExecTool(t, mgr, sess.ID, "terminal_snippet_manage", bad); err == nil {
			t.Fatalf("expected invalid/secret snippet %+v to be rejected", bad)
		}
	}

	// 3. Valid save requires HITL and re-checks vpsManage at ApproveHITL time!
	saveOut, err := mustExecTool(t, mgr, sess.ID, "terminal_snippet_manage", map[string]any{
		"action":   "save",
		"id":       "snip-caddy-status",
		"label":    "Caddy Status",
		"command":  "systemctl status caddy --no-pager",
		"category": "proxy",
		"autoRun":  false,
	})
	if err != nil || saveOut.PendingHITL == nil || saveOut.PendingHITL.Kind != "terminal_snippet_manage" {
		t.Fatalf("expected pending terminal_snippet_manage HITL, got err=%v hitl=%+v", err, saveOut.PendingHITL)
	}

	setCapTest(t, cfg, config.PatchOp{Path: "agent.capabilities.vpsManage", Value: false})
	if _, err := mgr.ApproveHITL(ctx, saveOut.PendingHITL.ApprovalID, "", "", ""); !errors.Is(err, ErrCapabilityDisabled) {
		t.Fatalf("expected ApproveHITL blocked when vpsManage disabled, got %v", err)
	}
	setCapTest(t, cfg, config.PatchOp{Path: "agent.capabilities.vpsManage", Value: true})

	stApproved, err := mgr.ApproveHITL(ctx, saveOut.PendingHITL.ApprovalID, "", "", "")
	if err != nil || stApproved.Status != "completed" {
		t.Fatalf("ApproveHITL(terminal_snippet_manage save) failed: err=%v status=%q", err, stApproved.Status)
	}
	if len(cfg.ListTerminalSnippets()) != 5 {
		t.Fatalf("expected 5 snippets persisted in config.Manager, got %d", len(cfg.ListTerminalSnippets()))
	}
	evMu.Lock()
	foundSettingsEvent := false
	for _, e := range *emitted {
		if e["event"] == "settings:updated" {
			foundSettingsEvent = true
		}
	}
	evMu.Unlock()
	if !foundSettingsEvent {
		t.Fatalf("expected settings:updated event emitted after snippet save")
	}

	// 4. Rejecting delete leaves snippets untouched; approving delete removes the snippet.
	delRejectOut, err := mustExecTool(t, mgr, sess.ID, "terminal_snippet_manage", map[string]any{
		"action": "delete",
		"id":     "snip-caddy-status",
	})
	if err != nil || delRejectOut.PendingHITL == nil {
		t.Fatalf("expected HITL for delete, got err=%v", err)
	}
	if _, err := mgr.RejectHITL(ctx, delRejectOut.PendingHITL.ApprovalID, "keep it"); err != nil {
		t.Fatalf("RejectHITL(delete): %v", err)
	}
	if len(cfg.ListTerminalSnippets()) != 5 {
		t.Fatalf("expected 5 snippets after rejection, got %d", len(cfg.ListTerminalSnippets()))
	}

	delOut, err := mustExecTool(t, mgr, sess.ID, "terminal_snippet_manage", map[string]any{
		"action": "delete",
		"id":     "snip-caddy-status",
	})
	if err != nil || delOut.PendingHITL == nil {
		t.Fatalf("expected HITL for delete #2, got err=%v", err)
	}
	if _, err := mgr.ApproveHITL(ctx, delOut.PendingHITL.ApprovalID, "", "", ""); err != nil {
		t.Fatalf("ApproveHITL(delete): %v", err)
	}
	if len(cfg.ListTerminalSnippets()) != 4 {
		t.Fatalf("expected 4 snippets after approved delete, got %d", len(cfg.ListTerminalSnippets()))
	}

	// 5. Explicit TerminalSnippetPort override works seamlessly.
	mockPort := &mockWave22SnippetPort{
		snippets: []map[string]any{{"id": "snip-custom", "label": "Uptime", "command": "uptime", "autoRun": false}},
	}
	mgr.SetTerminalSnippetPort(mockPort)
	portList, err := mustExecTool(t, mgr, sess.ID, "terminal_snippet_manage", map[string]any{"action": "list"})
	if err != nil || intArg(portList.Result.(map[string]any), "count", 0) != 1 {
		t.Fatalf("expected TerminalSnippetPort list count=1, got err=%v res=%+v", err, portList.Result)
	}
	portSave, err := mustExecTool(t, mgr, sess.ID, "terminal_snippet_manage", map[string]any{
		"action":  "save",
		"id":      "snip-mem",
		"label":   "Memory",
		"command": "free -m",
	})
	if err != nil || portSave.PendingHITL == nil {
		t.Fatalf("expected HITL for port save, got err=%v", err)
	}
	if _, err := mgr.ApproveHITL(ctx, portSave.PendingHITL.ApprovalID, "", "", ""); err != nil {
		t.Fatalf("ApproveHITL(port save): %v", err)
	}
	if mockPort.saveCnt != 1 || len(mockPort.snippets) != 2 {
		t.Fatalf("expected TerminalSnippetPort.SaveSnippets called once with 2 items, got cnt=%d len=%d", mockPort.saveCnt, len(mockPort.snippets))
	}
}

func TestWave22SFTPChmodSecurityAndHITL(t *testing.T) {
	mgr, st, _, cfg, _, _, _, _, _, _ := newWave21TestHarness(t)
	ctx := context.Background()
	sess, err := mgr.CreateSession(ctx, CreateSessionInput{Title: "Wave22 SFTP Chmod"})
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}
	chmodPort := &mockWave22ChmodPort{}
	mgr.SetSFTPChmodPort(chmodPort)

	// Enable sftpTransfer manually first.
	setCapTest(t, cfg,
		config.PatchOp{Path: "agent.capabilities.sftpTransfer", Value: true},
		config.PatchOp{Path: "agent.autonomy", Value: "strict"},
	)

	// 1. Strictly reject SUID/SGID/sticky, invalid octal, root "/", and ".." traversal!
	for _, tc := range []struct {
		path string
		mode string
	}{
		{"/etc/sing-box/config.json", "4755"}, // SUID forbidden
		{"/etc/sing-box/config.json", "2755"}, // SGID forbidden
		{"/etc/sing-box/config.json", "1777"}, // sticky forbidden
		{"/etc/sing-box/config.json", "07777"},
		{"/etc/sing-box/config.json", "0888"},
		{"/etc/sing-box/config.json", "rwxr-xr-x"},
		{"/etc/sing-box/config.json", ""},
		{"/", "0755"},
		{"///", "0755"},
		{"/.", "0755"},
		{"/etc/../etc/passwd", "0644"},
		{"etc/sing-box/config.json", "0644"},
		{"/etc/sing-box/config.json\x00", "0644"},
	} {
		if _, err := mustExecTool(t, mgr, sess.ID, "sftp_chmod", map[string]any{
			"hostId":     "jp-01",
			"remotePath": tc.path,
			"modeOctal":  tc.mode,
		}); err == nil {
			t.Fatalf("expected sftp_chmod(%q, %q) to be rejected", tc.path, tc.mode)
		}
	}

	// 2. Valid 3-digit mode "600" normalizes to "0600" and requires high-risk HITL!
	chOut, err := mustExecTool(t, mgr, sess.ID, "sftp_chmod", map[string]any{
		"hostId":     "jp-01",
		"remotePath": "/etc/sing-box/config.json",
		"modeOctal":  "600",
	})
	if err != nil || chOut.PendingHITL == nil || chOut.PendingHITL.Kind != "sftp_chmod" {
		t.Fatalf("expected pending sftp_chmod HITL, got err=%v hitl=%+v", err, chOut.PendingHITL)
	}
	if chOut.PendingHITL.RemotePath != "/etc/sing-box/config.json" || chOut.PendingHITL.Command != "chmod 0600 /etc/sing-box/config.json" {
		t.Fatalf("unexpected HITLState fields: %+v", chOut.PendingHITL)
	}

	// Toggle sftpTransfer OFF before approval -> ApproveHITL MUST fail with ErrCapabilityDisabled!
	setCapTest(t, cfg, config.PatchOp{Path: "agent.capabilities.sftpTransfer", Value: false})
	if _, err := mgr.ApproveHITL(ctx, chOut.PendingHITL.ApprovalID, "", "", ""); !errors.Is(err, ErrCapabilityDisabled) {
		t.Fatalf("expected ApproveHITL(sftp_chmod) blocked when sftpTransfer=false, got %v", err)
	}
	setCapTest(t, cfg, config.PatchOp{Path: "agent.capabilities.sftpTransfer", Value: true})

	// Approve -> executes Chmod with normalized "0600" and scrubs any secret token in result!
	stDone, err := mgr.ApproveHITL(ctx, chOut.PendingHITL.ApprovalID, "", "", "")
	if err != nil || stDone.Status != "completed" {
		t.Fatalf("ApproveHITL(sftp_chmod) failed: err=%v status=%q", err, stDone.Status)
	}
	if len(chmodPort.calls) != 1 || chmodPort.calls[0].HostID != "jp-01" || chmodPort.calls[0].RemotePath != "/etc/sing-box/config.json" || chmodPort.calls[0].ModeOctal != "0600" {
		t.Fatalf("unexpected Chmod calls: %+v", chmodPort.calls)
	}
	rec, _ := st.GetHITLRequest(ctx, chOut.PendingHITL.ApprovalID)
	if strings.Contains(rec.ResultJSON, "MUST_NEVER_LEAK_SFTP_TOKEN") {
		t.Fatalf("sftp_chmod result leaked secret token: %s", rec.ResultJSON)
	}

	// 3. Rejecting sftp_chmod never invokes Chmod.
	chRej, err := mustExecTool(t, mgr, sess.ID, "sftp_chmod", map[string]any{
		"hostId":     "jp-01",
		"remotePath": "/usr/local/bin/check.sh",
		"modeOctal":  "0755",
	})
	if err != nil || chRej.PendingHITL == nil {
		t.Fatalf("expected HITL for second sftp_chmod, got err=%v", err)
	}
	if _, err := mgr.RejectHITL(ctx, chRej.PendingHITL.ApprovalID, "not needed"); err != nil {
		t.Fatalf("RejectHITL(sftp_chmod): %v", err)
	}
	if len(chmodPort.calls) != 1 {
		t.Fatalf("expected no additional Chmod calls after reject, got %d", len(chmodPort.calls))
	}

	// 4. sub_profile_publish(save) propagates top-level targetFormat into profile object when omitted inside profile
	pubOut, err := mustExecTool(t, mgr, sess.ID, "sub_profile_publish", map[string]any{
		"action":       "save",
		"profile":      map[string]any{"name": "Clash Top-Level Format"},
		"targetFormat": "clash_mihomo",
	})
	if err != nil || pubOut.PendingHITL == nil {
		t.Fatalf("sub_profile_publish(save) with top-level targetFormat failed: err=%v", err)
	}
	pubRec, _ := st.GetHITLRequest(ctx, pubOut.PendingHITL.ApprovalID)
	var pubPayload map[string]any
	_ = json.Unmarshal([]byte(pubRec.PayloadJSON), &pubPayload)
	profMap, _ := pubPayload["profile"].(map[string]any)
	if stringArg(profMap, "targetFormat") != "clash_mihomo" {
		t.Fatalf("expected top-level targetFormat propagated into profile, got %+v", profMap)
	}
}
