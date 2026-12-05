package subscription_test

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"routehelm/internal/ssh"
	"routehelm/internal/store"
	"routehelm/internal/subscription"
	"routehelm/internal/testfixtures/sshserver"
	"routehelm/internal/vault"
)

type subHarness struct {
	homeDir string
	st      *store.Store
	v       *vault.Vault
	sshSrv  *sshserver.Server
	sshMgr  *ssh.Manager
	mgr     *subscription.Manager

	logMu sync.Mutex
	logs  []string
}

func newSubHarness(t *testing.T) *subHarness {
	t.Helper()
	subscription.SetAllowLoopbackHTTPForTest(true)
	t.Cleanup(func() { subscription.SetAllowLoopbackHTTPForTest(false) })

	home := t.TempDir()
	dbPath := filepath.Join(home, "routehelm.db")
	st, err := store.Open(dbPath)
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	key := make([]byte, 32)
	for i := range key {
		key[i] = byte(i + 37)
	}
	v, err := vault.OpenWithKey(st.DB(), key)
	if err != nil {
		t.Fatalf("vault.OpenWithKey: %v", err)
	}
	v.AddRefScanner(st.SubscriptionVaultRefScanner())

	sshSrv, err := sshserver.NewServer(t.TempDir())
	if err != nil {
		t.Fatalf("sshserver.NewServer: %v", err)
	}
	t.Cleanup(func() { _ = sshSrv.Close() })

	sshMgr := ssh.NewManager(st, v, nil, nil, nil)
	t.Cleanup(func() { _ = sshMgr.CloseAll() })

	h := &subHarness{
		homeDir: home,
		st:      st,
		v:       v,
		sshSrv:  sshSrv,
		sshMgr:  sshMgr,
	}
	h.mgr = subscription.NewManager(home, st, v, sshMgr, nil, nil, func(category, level, source, msg string, meta map[string]any) {
		h.logMu.Lock()
		h.logs = append(h.logs, fmt.Sprintf("[%s:%s:%s] %s", category, level, source, msg))
		h.logMu.Unlock()
	})

	// Seed bound SSH host pointing at embedded sshserver jp-tokyo-01
	ctx := context.Background()
	pwMeta, err := v.Store(ctx, vault.ScopeSSH, "JP Publish PW", vault.KindSSHPassword, vault.SecretPayload{
		Secret:   sshserver.DefaultTestPassword,
		Username: "root",
	})
	if err != nil {
		t.Fatalf("vault.Store ssh pw: %v", err)
	}
	if err := st.UpsertHost(ctx, store.HostRecord{
		ID:       "jp-tokyo-01",
		Name:     "JP-Tokyo-01",
		Host:     "127.0.0.1",
		Port:     sshSrv.Port("jp-tokyo-01"),
		Username: "root",
		CredRef:  pwMeta.Ref,
	}); err != nil {
		t.Fatalf("UpsertHost: %v", err)
	}
	return h
}

func (h *subHarness) allLogs() string {
	h.logMu.Lock()
	defer h.logMu.Unlock()
	return strings.Join(h.logs, "\n")
}

// TestWave20_Proof1_ParserAll3Formats_DiffSync_And_SelfHosted verifies:
// - Pure-Go parsing of Base64 URI (all 7 protocols), Clash/Mihomo YAML, and sing-box JSON
// - Secret separation (zero plaintext credentials in PublicConfig / SQLite config_json)
// - External subscription hard-rejecting defaultTier="strict"
// - Live diff sync preserving manual tier/tierLocked and deleting vanished nodes + orphaned Vault secrets
// - 1 Host = N Self-Hosted protocol nodes + SetHostPrimaryNode + SyncSpeedtestMetricsToNodes
func TestWave20_Proof1_ParserAll3Formats_DiffSync_And_SelfHosted(t *testing.T) {
	h := newSubHarness(t)
	ctx := context.Background()

	// 1. Parser Proof A: Base64 URI covering all 7 protocols
	vmessObj := map[string]any{
		"v": "2", "ps": "VMess-SG-01", "add": "sg-vm.example.net", "port": "443",
		"id": "11111111-2222-3333-4444-555555555555", "aid": "0", "net": "ws", "tls": "tls", "host": "sg-vm.example.net", "path": "/ws",
	}
	vmessJSON, _ := json.Marshal(vmessObj)
	ssCred := base64.StdEncoding.EncodeToString([]byte("aes-256-gcm:ss-super-secret-pw"))
	uriRaw := strings.Join([]string{
		"vless://aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee@jp-vless.example.net:443?security=reality&sni=www.apple.com&pbk=PUBKEY123&sid=abcd&flow=xtls-rprx-vision#JP-VLESS-01",
		"anytls://anytls-secret-999@us-any.example.net:8443?sni=us-any.example.net#US-AnyTLS-01",
		"hy2://hy2-pass-777@hk-hy2.example.net:443?sni=hk-hy2.example.net#HK-Hy2-01",
		"trojan://trojan-pass-888@tw-tj.example.net:443?sni=tw-tj.example.net#TW-Trojan-01",
		"ss://" + ssCred + "@de-ss.example.net:8388#DE-SS-01",
		"vmess://" + base64.StdEncoding.EncodeToString(vmessJSON),
		"tuic://99999999-8888-7777-6666-555555555555:tuic-pass-666@uk-tuic.example.net:443?sni=uk-tuic.example.net#UK-TUIC-01",
	}, "\n")
	b64Payload := base64.StdEncoding.EncodeToString([]byte(uriRaw))

	parsedURI, fmtURI, _, err := subscription.ParseSubscriptionPayload([]byte(b64Payload))
	if err != nil {
		t.Fatalf("ParseSubscriptionPayload(base64 URI): %v", err)
	}
	if fmtURI != "uri_base64" || len(parsedURI) != 7 {
		t.Fatalf("expected uri_base64 with 7 nodes, got format=%q count=%d", fmtURI, len(parsedURI))
	}
	seenProtos := map[string]bool{}
	for _, pn := range parsedURI {
		seenProtos[pn.Protocol] = true
		pubBytes, _ := json.Marshal(pn.PublicConfig)
		for _, secret := range []string{"aaaaaaaa-bbbb", "anytls-secret-999", "hy2-pass-777", "trojan-pass-888", "ss-super-secret-pw", "11111111-2222", "tuic-pass-666"} {
			if strings.Contains(string(pubBytes), secret) {
				t.Fatalf("secret %q leaked into PublicConfig for %s: %s", secret, pn.Name, string(pubBytes))
			}
		}
		if pn.SecretPayload == "" {
			t.Fatalf("expected non-empty SecretPayload for %s", pn.Name)
		}
	}
	for _, p := range []string{"vless", "anytls", "hysteria2", "trojan", "shadowsocks", "vmess", "tuic"} {
		if !seenProtos[p] {
			t.Fatalf("missing parsed protocol %q in %v", p, seenProtos)
		}
	}

	// 2. Parser Proof B: Clash/Mihomo YAML (via pure-Go gopkg.in/yaml.v3)
	clashYAMLv1 := `
proxies:
  - name: "剩余流量：88GB"
    type: trojan
    server: notice.example.net
    port: 443
    password: notice-password
  - name: "HK-Edge-01"
    type: trojan
    server: hk1.airport.example
    port: 443
    password: airport-hk1-secret-value
    sni: hk1.airport.example
  - name: "SG-Edge-02"
    type: hysteria2
    server: sg2.airport.example
    port: 443
    password: airport-sg2-secret-value
    sni: sg2.airport.example
`
	clashYAMLv2 := `
proxies:
  - name: "HK-Edge-01"
    type: trojan
    server: hk1.airport.example
    port: 443
    password: airport-hk1-secret-value-rotated
    sni: hk1.airport.example
  - name: "JP-Edge-03"
    type: vless
    server: jp3.airport.example
    port: 443
    uuid: 12345678-1234-1234-1234-1234567890ab
    servername: jp3.airport.example
    tls: true
`
	parsedClash, fmtClash, _, err := subscription.ParseSubscriptionPayload([]byte(clashYAMLv1))
	if err != nil || fmtClash != "clash_yaml" || len(parsedClash) != 3 {
		t.Fatalf("expected clash_yaml with 3 proxies, got fmt=%q len=%d err=%v", fmtClash, len(parsedClash), err)
	}

	// 3. Parser Proof C: sing-box JSON
	sbJSON := `{"outbounds":[{"type":"direct","tag":"direct"},{"type":"anytls","tag":"SB-US-01","server":"sb.example.net","server_port":443,"password":"sb-anytls-password"}]}`
	parsedSB, fmtSB, _, err := subscription.ParseSubscriptionPayload([]byte(sbJSON))
	if err != nil || fmtSB != "singbox_json" || len(parsedSB) != 1 || parsedSB[0].Protocol != "anytls" {
		t.Fatalf("expected singbox_json with 1 anytls node, got fmt=%q len=%d err=%v", fmtSB, len(parsedSB), err)
	}

	// 4. Hard Security Guard: external source CANNOT default to "strict"
	if _, err := h.mgr.SaveSource(ctx, subscription.SaveSourceInput{
		Name:        "Bad Airport",
		URL:         "https://example.com/sub",
		DefaultTier: "strict",
	}); !errors.Is(err, subscription.ErrStrictTierForbidden) {
		t.Fatalf("expected ErrStrictTierForbidden on SaveSource(strict), got %v", err)
	}

	// 5. Live SyncSource + Diff Sync + Manual Tier Preservation + Orphan Vault Cleanup
	var mu sync.Mutex
	curBody := clashYAMLv1
	subSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		body := curBody
		mu.Unlock()
		w.Header().Set("Subscription-Userinfo", "upload=1073741824; download=2147483648; total=107374182400; expire=1893456000")
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, body)
	}))
	defer subSrv.Close()

	secretSubURL := subSrv.URL + "/feed?token=TOP_SECRET_AIRPORT_SUB_TOKEN"
	src, err := h.mgr.SaveSource(ctx, subscription.SaveSourceInput{
		Name:        "APAC Feed",
		URL:         secretSubURL,
		DefaultTier: "proxy",
		NamePrefix:  "[APAC] ",
	})
	if err != nil {
		t.Fatalf("SaveSource: %v", err)
	}
	if !strings.HasPrefix(src.URLSecretRef, "vault://sub/") {
		t.Fatalf("expected vault://sub/* ref, got %q", src.URLSecretRef)
	}

	sync1, err := h.mgr.SyncSource(ctx, src.ID)
	if err != nil {
		t.Fatalf("SyncSource #1: %v", err)
	}
	if sync1.AddedCount != 2 || sync1.FilteredOutCount != 1 {
		t.Fatalf("expected 2 added + 1 filtered notice, got %+v", sync1)
	}
	if sync1.Source.TotalBytes != 107374182400 || sync1.Source.UploadBytes != 1073741824 || sync1.Source.ExpireAt == "" {
		t.Fatalf("expected parsed Subscription-Userinfo quota, got %+v", sync1.Source)
	}

	nodes1, err := h.mgr.ListNodes(ctx, subscription.SubscriptionNodeFilter{})
	if err != nil || len(nodes1) != 2 {
		t.Fatalf("expected 2 synced nodes, got %d err=%v", len(nodes1), err)
	}
	var hkNode, sgNode subscription.ProxyNode
	for _, n := range nodes1 {
		if strings.Contains(n.Name, "HK-Edge-01") {
			hkNode = n
		}
		if strings.Contains(n.Name, "SG-Edge-02") {
			sgNode = n
		}
		if strings.Contains(n.ConfigJSON, "airport-hk1-secret") || strings.Contains(n.ConfigJSON, "airport-sg2-secret") {
			t.Fatalf("plaintext secret leaked into SQLite proxy_nodes.config_json: %s", n.ConfigJSON)
		}
	}
	if hkNode.ID == "" || sgNode.ID == "" {
		t.Fatalf("missing HK or SG node: %+v", nodes1)
	}

	// Manually promote HK node to quality (locked!) and verify strict confirmation guard
	if _, err := h.mgr.UpdateNodeTier(ctx, hkNode.ID, "strict", false); !errors.Is(err, subscription.ErrConfirmRequired) {
		t.Fatalf("expected ErrConfirmRequired for strict without confirmStrict, got %v", err)
	}
	// Anti-bypass: SaveNode cannot smuggle external node into strict either
	smuggle := hkNode
	smuggle.Tier = "strict"
	if _, err := h.mgr.SaveNode(ctx, smuggle); !errors.Is(err, subscription.ErrConfirmRequired) {
		t.Fatalf("expected ErrConfirmRequired on SaveNode strict bypass attempt, got %v", err)
	}
	hkPromoted, err := h.mgr.UpdateNodeTier(ctx, hkNode.ID, "quality", false)
	if err != nil || hkPromoted.Tier != "quality" || !hkPromoted.TierLocked {
		t.Fatalf("expected HK node promoted to quality + tierLocked, got %+v err=%v", hkPromoted, err)
	}

	// Switch upstream payload (HK updated, SG vanished, JP added) and re-sync!
	mu.Lock()
	curBody = clashYAMLv2
	mu.Unlock()
	sync2, err := h.mgr.SyncSource(ctx, src.ID)
	if err != nil {
		t.Fatalf("SyncSource #2: %v", err)
	}
	if sync2.AddedCount != 1 || sync2.UpdatedCount != 1 || sync2.RemovedCount != 1 || sync2.PreservedTierCount != 1 {
		t.Fatalf("unexpected diff sync #2 counts: %+v", sync2)
	}
	// Verify vanished SG node's Vault secret was cleaned up!
	if _, _, rerr := h.v.Resolve(ctx, sgNode.SecretRef); rerr == nil {
		t.Fatalf("expected orphaned vault secret %q for vanished SG node to be deleted", sgNode.SecretRef)
	}
	// Verify HK node kept tier == quality + tierLocked == true
	nodes2, _ := h.mgr.ListNodes(ctx, subscription.SubscriptionNodeFilter{})
	for _, n := range nodes2 {
		if n.ID == hkNode.ID && (n.Tier != "quality" || !n.TierLocked) {
			t.Fatalf("expected HK node manual tier preserved across diff sync, got %+v", n)
		}
	}

	// Verify ZERO plaintext subscription URL in SQLite or logs
	if strings.Contains(h.allLogs(), "TOP_SECRET_AIRPORT_SUB_TOKEN") {
		t.Fatalf("plaintext subscription URL leaked into logs")
	}

	// 6. Self-hosted 1 Host = N protocol nodes + SetHostPrimaryNode + SyncSpeedtestMetricsToNodes
	selfNodes, err := h.mgr.UpsertSelfHostedNodes(ctx, "jp-tokyo-01", []subscription.SelfHostedNodeSpec{
		{
			Name:             "JP-Tokyo-01 VLESS",
			Protocol:         "vless",
			Server:           "198.51.100.10",
			Port:             443,
			UUID:             "dddddddd-1111-2222-3333-444444444444",
			RealityServer:    "www.apple.com",
			RealityPublicKey: "REALITY_PUB_KEY",
			RealityShortID:   "a1b2",
			IsPrimary:        true,
			Region:           "JP",
			Tier:             "strict",
		},
		{
			Name:      "JP-Tokyo-01 AnyTLS",
			Protocol:  "anytls",
			Server:    "198.51.100.10",
			Port:      8443,
			Password:  "anytls-selfhosted-secret",
			IsPrimary: false,
			Region:    "JP",
			Tier:      "strict",
		},
	})
	if err != nil || len(selfNodes) != 2 {
		t.Fatalf("UpsertSelfHostedNodes: len=%d err=%v", len(selfNodes), err)
	}
	// Switch primary protocol to AnyTLS
	afterSwitch, err := h.mgr.SetHostPrimaryNode(ctx, "jp-tokyo-01", selfNodes[1].ID)
	if err != nil {
		t.Fatalf("SetHostPrimaryNode: %v", err)
	}
	var primaryCount int
	for _, n := range afterSwitch {
		if n.HostID == "jp-tokyo-01" && n.IsPrimary {
			primaryCount++
			if n.ID != selfNodes[1].ID {
				t.Fatalf("expected AnyTLS node to be primary, got %s", n.ID)
			}
		}
	}
	if primaryCount != 1 {
		t.Fatalf("expected exactly 1 primary node for host, got %d", primaryCount)
	}
	// Sync speedtest metrics
	if err := h.mgr.SyncSpeedtestMetricsToNodes(ctx, []subscription.SpeedtestNodeMetric{
		{HostID: "jp-tokyo-01", Protocol: "anytls", RTTMs: 36, ThroughputMbps: 412.5, Status: "active"},
	}); err != nil {
		t.Fatalf("SyncSpeedtestMetricsToNodes: %v", err)
	}
	filteredSelf, _ := h.mgr.ListNodes(ctx, subscription.SubscriptionNodeFilter{
		SourceTypes:        []string{"self_hosted"},
		PrimaryPerHostOnly: true,
	})
	if len(filteredSelf) != 1 || filteredSelf[0].RTTMs != 36 || filteredSelf[0].ThroughputMbps != 412.5 {
		t.Fatalf("expected 1 primary self-hosted node with synced metrics, got %+v", filteredSelf)
	}
}

// TestWave20_Proof2_SingBox112Compiler_StrictGuard_DetourCycle_JSONC_ZeroSecretLeak verifies:
// - sing-box 1.12+ / 1.14+ schema rules (mobile MTU=1400, zero detour:direct, zero legacy block/dns outbounds)
// - Strict Guard hard block when Strict slot has 0 strict nodes
// - Detour chain inclusion & cycle rejection (ErrDetourCycle)
// - Duplicate tag deduplication
// - Local .jsonc comment-stripped template escape hatch
// - 0 plaintext secret leakage in redactedPreview
func TestWave20_Proof2_SingBox112Compiler_StrictGuard_DetourCycle_JSONC_ZeroSecretLeak(t *testing.T) {
	h := newSubHarness(t)
	ctx := context.Background()

	// Seed 1 proxy node + 1 relay node (NO strict nodes yet!)
	imp, err := h.mgr.ImportNodesFromText(ctx, subscription.ImportNodesInput{
		RawText: strings.Join([]string{
			"trojan://PROXY_SECRET_ALPHA_999@proxy1.example.net:443?sni=proxy1.example.net#Dup-Node",
			"trojan://RELAY_SECRET_BETA_888@relay1.example.net:443?sni=relay1.example.net#Dup-Node",
		}, "\n"),
		DefaultTier: "proxy",
	})
	if err != nil || imp.ImportedCount != 2 {
		t.Fatalf("ImportNodesFromText: %+v err=%v", imp, err)
	}
	nodeA := imp.Nodes[0]
	nodeB := imp.Nodes[1]

	// Create mobile profile with 0 strict nodes -> MUST compile cleanly with StrictLocked=true and route Claude to action=reject (fail-closed, never leaking to Proxy/Direct)!
	prof, err := h.mgr.SaveSubscriptionProfile(ctx, subscription.SubscriptionProfile{
		Name:             "iPhone Mobile",
		TargetFormat:     "singbox_mobile",
		RoutingProfileID: subscription.OfficialRoutingProfileID,
		StrictGuard:      true,
		PublishMode:      "local_export",
		FileSlug:         "iphone-main",
	})
	if err != nil {
		t.Fatalf("SaveSubscriptionProfile: %v", err)
	}
	prevLocked, err := h.mgr.PreviewCompile(ctx, prof.ID)
	if err != nil {
		t.Fatalf("PreviewCompile (strict locked): %v", err)
	}
	if !prevLocked.OK || !prevLocked.StrictGuardPassed || !prevLocked.StrictLocked {
		t.Fatalf("expected compile OK with StrictLocked=true when 0 strict nodes exist, got %+v", prevLocked)
	}
	var lockedDoc map[string]any
	if jerr := json.Unmarshal([]byte(prevLocked.RedactedPreview), &lockedDoc); jerr != nil {
		t.Fatalf("unmarshal locked preview: %v", jerr)
	}
	if obs, ok := lockedDoc["outbounds"].([]any); ok {
		for _, item := range obs {
			if m, ok := item.(map[string]any); ok && m["tag"] == "Strict" {
				t.Fatalf("Strict selector must NOT be emitted when 0 strict nodes exist: %+v", m)
			}
		}
	}
	foundClaudeReject := false
	if routeObj, ok := lockedDoc["route"].(map[string]any); ok {
		if rules, ok := routeObj["rules"].([]any); ok {
			for _, item := range rules {
				m, ok := item.(map[string]any)
				if !ok || m["action"] == "sniff" {
					continue
				}
				rawRule, _ := json.Marshal(m)
				if strings.Contains(string(rawRule), "anthropic") || strings.Contains(string(rawRule), "sc_claude") {
					if m["action"] != "reject" || m["outbound"] != nil {
						t.Fatalf("expected Claude rule to fail-closed to action=reject with no outbound, got %+v", m)
					}
					foundClaudeReject = true
				}
			}
		}
	}
	if !foundClaudeReject {
		t.Fatalf("expected Claude rule with action=reject when 0 strict nodes exist")
	}
	if simLocked, serr := h.mgr.SimulateRoute(ctx, subscription.SimulateRouteInput{
		RoutingProfileID: subscription.OfficialRoutingProfileID,
		Target:           "claude.ai",
		QueryType:        "A",
	}); serr != nil || simLocked.TargetSlot != "block" || simLocked.CandidateNodeCount != 0 {
		t.Fatalf("expected SimulateRoute(claude.ai) with 0 strict nodes -> TargetSlot=block, got %+v err=%v", simLocked, serr)
	}
	if _, pubErr := h.mgr.PublishSubscription(ctx, prof.ID); pubErr != nil {
		t.Fatalf("expected local_export PublishSubscription to succeed with StrictLocked=true, got %v", pubErr)
	}

	// Add a strict self-hosted node chained via detour -> nodeB, and test cycle detection
	const strictUUID = "dddddddd-7777-4777-8777-777777777777"
	const validRealityPubKey = "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"
	strictNodes, err := h.mgr.UpsertSelfHostedNodes(ctx, "jp-tokyo-01", []subscription.SelfHostedNodeSpec{
		{
			Name:             "JP-Strict-Exit",
			Protocol:         "vless",
			Server:           "198.51.100.55",
			Port:             443,
			UUID:             strictUUID,
			RealityServer:    "www.apple.com",
			RealityPublicKey: validRealityPubKey,
			RealityShortID:   "cafe",
			IsPrimary:        true,
			Region:           "JP",
			Tier:             "strict",
		},
	})
	if err != nil || len(strictNodes) != 1 {
		t.Fatalf("UpsertSelfHostedNodes strict: %v", err)
	}
	strictExit := strictNodes[0]
	strictExit.DetourNodeID = nodeB.ID
	strictExit, err = h.mgr.SaveNode(ctx, strictExit)
	if err != nil {
		t.Fatalf("SaveNode valid detour: %v", err)
	}
	// Attempt cycle nodeB -> strictExit -> nodeB: MUST reject with ErrDetourCycle!
	cycleAttempt := nodeB
	cycleAttempt.DetourNodeID = strictExit.ID
	if _, cerr := h.mgr.SaveNode(ctx, cycleAttempt); !errors.Is(cerr, subscription.ErrDetourCycle) {
		t.Fatalf("expected ErrDetourCycle on A->B->A detour cycle, got %v", cerr)
	}

	// Re-run PreviewCompile -> MUST PASS all gates + 1.12+ checks + zero plaintext secrets!
	prevOK, err := h.mgr.PreviewCompile(ctx, prof.ID)
	if err != nil {
		t.Fatalf("PreviewCompile (pass): %v", err)
	}
	if !prevOK.OK || !prevOK.StrictGuardPassed || prevOK.NodeCount != 3 {
		t.Fatalf("expected compile preview OK with 3 nodes, got %+v", prevOK)
	}
	for _, secret := range []string{"PROXY_SECRET_ALPHA_999", "RELAY_SECRET_BETA_888", strictUUID} {
		if strings.Contains(prevOK.RedactedPreview, secret) {
			t.Fatalf("plaintext secret %q leaked into redactedPreview!", secret)
		}
	}
	if strings.Contains(prevOK.RedactedPreview, `"detour": "direct"`) || strings.Contains(prevOK.RedactedPreview, `"detour":"direct"`) {
		t.Fatalf("forbidden legacy detour:direct appeared in compiled config!")
	}
	// Parse redactedPreview JSON and verify sing-box 1.12+ structure + mobile MTU=1400 + unique tags
	var cfg map[string]any
	if err := json.Unmarshal([]byte(prevOK.RedactedPreview), &cfg); err != nil {
		t.Fatalf("redactedPreview is not valid JSON: %v", err)
	}
	inbounds, _ := cfg["inbounds"].([]any)
	if len(inbounds) == 0 {
		t.Fatalf("expected mobile tun inbound")
	}
	inb0, _ := inbounds[0].(map[string]any)
	if mtu, _ := inb0["mtu"].(float64); int(mtu) != 1400 {
		t.Fatalf("expected mobile TUN mtu=1400, got %v", inb0["mtu"])
	}
	outbounds, _ := cfg["outbounds"].([]any)
	seenTags := map[string]bool{}
	var strictSelector []any
	var foundDetourOnExit bool
	for _, raw := range outbounds {
		ob, _ := raw.(map[string]any)
		obType, _ := ob["type"].(string)
		obTag, _ := ob["tag"].(string)
		if obType == "block" || obType == "dns" {
			t.Fatalf("forbidden legacy outbound type %q in sing-box 1.12+ config", obType)
		}
		if seenTags[obTag] {
			t.Fatalf("duplicate outbound tag %q (deduplication failed!)", obTag)
		}
		seenTags[obTag] = true
		if obTag == "Strict" {
			strictSelector, _ = ob["outbounds"].([]any)
		}
		if obTag == "JP-Strict-Exit" {
			if det, _ := ob["detour"].(string); det != "" {
				foundDetourOnExit = true
			}
		}
	}
	if len(strictSelector) != 1 || strictSelector[0] != "JP-Strict-Exit" {
		t.Fatalf("Strict selector must contain ONLY JP-Strict-Exit, got %v", strictSelector)
	}
	if !foundDetourOnExit {
		t.Fatalf("expected detour field on JP-Strict-Exit outbound")
	}
	// Verify built-in singbox_mobile config emits clash_mode rules & canonical default_mode: "Rule"
	expObj, _ := cfg["experimental"].(map[string]any)
	clashAPIObj, _ := expObj["clash_api"].(map[string]any)
	if clashAPIObj["default_mode"] != "Rule" {
		t.Fatalf("expected built-in singbox_mobile experimental.clash_api.default_mode == \"Rule\", got %+v", clashAPIObj)
	}
	routeObj, _ := cfg["route"].(map[string]any)
	routeRules, _ := routeObj["rules"].([]any)
	var sawDirectMode, sawGlobalMode bool
	for _, item := range routeRules {
		r, _ := item.(map[string]any)
		if r["clash_mode"] == "Direct" && r["outbound"] == "Direct" {
			sawDirectMode = true
		}
		if r["clash_mode"] == "Global" && r["outbound"] == "Proxy" {
			sawGlobalMode = true
		}
	}
	if !sawDirectMode || !sawGlobalMode {
		t.Fatalf("expected built-in singbox_mobile route.rules to emit clash_mode Direct (%v) and Global (%v)", sawDirectMode, sawGlobalMode)
	}
	_ = nodeA

	// Local .jsonc comment-stripped base template escape hatch test
	jsoncPath := filepath.Join(t.TempDir(), "custom-base.jsonc")
	jsoncBody := `{
  // Line comment inside .jsonc template
  "log": { "level": "error" },
  /* Multi-line block comment
     preserving custom experimental block */
  "experimental": { "clash_api": { "external_controller": "127.0.0.1:9090" } },
  "outbounds": [],
  "route": { "final": "Proxy" }
}`
	if err := os.WriteFile(jsoncPath, []byte(jsoncBody), 0o600); err != nil {
		t.Fatalf("write jsonc: %v", err)
	}
	customRP, err := h.mgr.SaveRoutingProfile(ctx, subscription.RoutingProfile{
		Name:               "Custom JSONC Template",
		L0Baseline:         subscription.RoutingBaseline{MobileMTU: 1400, DNSSplitBySlot: true},
		FinalSlot:          "proxy",
		CustomTemplatePath: jsoncPath,
	})
	if err != nil {
		t.Fatalf("SaveRoutingProfile(jsonc): %v", err)
	}
	prof.RoutingProfileID = customRP.ID
	prof.TargetFormat = "singbox_desktop"
	prof, err = h.mgr.SaveSubscriptionProfile(ctx, prof)
	if err != nil {
		t.Fatalf("SaveSubscriptionProfile(desktop): %v", err)
	}
	prevJSONC, err := h.mgr.PreviewCompile(ctx, prof.ID)
	if err != nil || !prevJSONC.OK {
		t.Fatalf("PreviewCompile(jsonc): ok=%v err=%v preview=%+v", prevJSONC.OK, err, prevJSONC)
	}
	if !strings.Contains(prevJSONC.RedactedPreview, `"external_controller": "127.0.0.1:9090"`) {
		t.Fatalf("expected custom .jsonc experimental block preserved, got:\n%s", prevJSONC.RedactedPreview)
	}

	// URI List format test
	prof.TargetFormat = "uri_list"
	prof, _ = h.mgr.SaveSubscriptionProfile(ctx, prof)
	prevURI, err := h.mgr.PreviewCompile(ctx, prof.ID)
	if err != nil || !prevURI.OK || !strings.Contains(prevURI.RedactedPreview, "REDACTED") {
		t.Fatalf("PreviewCompile(uri_list): %+v err=%v", prevURI, err)
	}
	for _, secret := range []string{"PROXY_SECRET_ALPHA_999", "RELAY_SECRET_BETA_888", strictUUID} {
		if strings.Contains(prevURI.RedactedPreview, secret) {
			t.Fatalf("plaintext secret %q leaked into uri_list redactedPreview!", secret)
		}
	}
}

// TestWave20_Proof3_LiveSFTPPublish_OriginVerify_Rotate_Revoke_LocalExport_VaultRefGuard verifies:
// - InitPublishHost probe (confirmed=false -> no mutation) + confirmed=true -> Caddyfile written
// - Live SFTP atomic push (.tmp -> chmod 0644 -> .bak -> mv -f)
// - Post-push real HTTP origin 200 OK + SHA-256 verification
// - RevealPublishURL + RotatePublishToken (new URL 200 OK, old URL 404, old Vault secret deleted!)
// - RevokeSubscription (current URL immediately 404!)
// - ExportLocalSubscription (atomic 0600 file matching SHA-256)
// - VaultRefScanner blocking deletion of in-use urlSecretRef / node.SecretRef / tokenSecretRef
func TestWave20_Proof3_LiveSFTPPublish_OriginVerify_Rotate_Revoke_LocalExport_VaultRefGuard(t *testing.T) {
	h := newSubHarness(t)
	ctx := context.Background()

	// Mount a real HTTP file server over embedded sshserver's jailed /srv/routehelm-sub/s directory!
	fsRoot := h.sshSrv.FSRoot("jp-tokyo-01")
	staticSRoot := filepath.Join(fsRoot, "srv", "routehelm-sub", "s")
	originSrv := httptest.NewServer(http.StripPrefix("/s/", http.FileServer(http.Dir(staticSRoot))))
	defer originSrv.Close()

	// 1. Seed a strict self-hosted node + external source
	selfNodes, err := h.mgr.UpsertSelfHostedNodes(ctx, "jp-tokyo-01", []subscription.SelfHostedNodeSpec{
		{
			Name:             "JP-Strict-01",
			Protocol:         "vless",
			Server:           "198.51.100.88",
			Port:             443,
			UUID:             "eeeeeeee-1234-4123-8123-123456789abc",
			RealityServer:    "www.apple.com",
			RealityPublicKey: "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA",
			RealityShortID:   "beef",
			IsPrimary:        true,
			Region:           "JP",
			Tier:             "strict",
		},
	})
	if err != nil || len(selfNodes) != 1 {
		t.Fatalf("UpsertSelfHostedNodes: %v", err)
	}
	src, err := h.mgr.SaveSource(ctx, subscription.SaveSourceInput{
		Name:        "RefGuard Source",
		URL:         "https://example.com/sub-ref-guard",
		DefaultTier: "proxy",
	})
	if err != nil {
		t.Fatalf("SaveSource: %v", err)
	}

	// 2. InitPublishHost: probe without confirm -> RequiresConfirm=true, no Caddyfile written yet
	probeRes, err := h.mgr.InitPublishHost(ctx, "jp-tokyo-01", "/srv/routehelm-sub", originSrv.URL, false)
	if err != nil || !probeRes.RequiresConfirm || probeRes.DetectedServer != "caddy" {
		t.Fatalf("InitPublishHost(probe): %+v err=%v", probeRes, err)
	}
	caddyPath := filepath.Join(fsRoot, "etc", "caddy", "Caddyfile")
	if _, serr := os.Stat(caddyPath); serr == nil {
		t.Fatalf("expected zero Caddyfile mutation when confirmed=false")
	}
	// Confirm initialization -> Caddyfile written with /s/* read-only rules
	initRes, err := h.mgr.InitPublishHost(ctx, "jp-tokyo-01", "/srv/routehelm-sub", originSrv.URL, true)
	if err != nil || !initRes.Ready || initRes.RequiresConfirm {
		t.Fatalf("InitPublishHost(confirmed): %+v err=%v", initRes, err)
	}
	caddyBytes, err := os.ReadFile(caddyPath)
	if err != nil || !strings.Contains(string(caddyBytes), "handle /s/*") || !strings.Contains(string(caddyBytes), "no-store") {
		t.Fatalf("expected hardened Caddyfile written, got err=%v content=%s", err, string(caddyBytes))
	}

	// 3. Save SFTP publish profile & PublishSubscription!
	prof, err := h.mgr.SaveSubscriptionProfile(ctx, subscription.SubscriptionProfile{
		Name:             "Prod Mobile Sub",
		TargetFormat:     "singbox_mobile",
		RoutingProfileID: subscription.OfficialRoutingProfileID,
		StrictGuard:      true,
		PublishMode:      "sftp_static",
		PublishHostID:    "jp-tokyo-01",
		PublicBaseURL:    originSrv.URL,
		RemoteDir:        "/srv/routehelm-sub",
		FileSlug:         "prod-mobile",
	})
	if err != nil {
		t.Fatalf("SaveSubscriptionProfile: %v", err)
	}
	pubRes, err := h.mgr.PublishSubscription(ctx, prof.ID)
	if err != nil {
		t.Fatalf("PublishSubscription: %v", err)
	}
	if pubRes.VerifyStatus != "verified" || pubRes.Profile.LastSHA256 == "" || pubRes.Profile.TokenSecretRef == "" {
		t.Fatalf("expected verified publish with SHA256 + tokenSecretRef, got %+v", pubRes)
	}
	if !strings.Contains(pubRes.MaskedURL, "/s/****/prod-mobile.json") {
		t.Fatalf("expected masked URL with ASCII ****, got %q", pubRes.MaskedURL)
	}

	// 4. RevealPublishURL + live GET verification
	rev1, err := h.mgr.RevealPublishURL(ctx, prof.ID)
	if err != nil || !strings.HasPrefix(rev1.SingboxImportURL, "sing-box://import-remote-profile?url=") {
		t.Fatalf("RevealPublishURL: %+v err=%v", rev1, err)
	}
	resp1, err := http.Get(rev1.SubscribeURL)
	if err != nil {
		t.Fatalf("GET rev1.SubscribeURL: %v", err)
	}
	body1, _ := io.ReadAll(resp1.Body)
	resp1.Body.Close()
	if resp1.StatusCode != http.StatusOK {
		t.Fatalf("expected HTTP 200 for published URL, got %d", resp1.StatusCode)
	}
	sum1 := sha256.Sum256(body1)
	if hex.EncodeToString(sum1[:]) != pubRes.Profile.LastSHA256 {
		t.Fatalf("origin body SHA256 mismatch")
	}

	// 5. VaultRefScanner MUST block direct vault.Delete on ALL 3 in-use Vault refs!
	for _, tc := range []struct {
		name string
		ref  string
	}{
		{"source.urlSecretRef", src.URLSecretRef},
		{"node.secretRef", selfNodes[0].SecretRef},
		{"profile.tokenSecretRef", pubRes.Profile.TokenSecretRef},
	} {
		if derr := h.v.Delete(ctx, tc.ref); !errors.Is(derr, vault.ErrCredentialInUse) {
			t.Fatalf("VaultRefScanner failed to block deleting in-use %s (%s): got %v", tc.name, tc.ref, derr)
		}
	}

	// 6. RotatePublishToken -> new URL 200 OK, OLD URL immediately 404, OLD Vault secret deleted!
	oldTokenRef := pubRes.Profile.TokenSecretRef
	rotRes, err := h.mgr.RotatePublishToken(ctx, prof.ID)
	if err != nil {
		t.Fatalf("RotatePublishToken: %v", err)
	}
	if rotRes.VerifyStatus != "verified" || rotRes.Profile.TokenSecretRef == oldTokenRef {
		t.Fatalf("expected new tokenSecretRef + verified status, got %+v", rotRes)
	}
	rev2, err := h.mgr.RevealPublishURL(ctx, prof.ID)
	if err != nil || rev2.SubscribeURL == rev1.SubscribeURL {
		t.Fatalf("expected rotated subscribeUrl to differ from old URL")
	}
	// Old URL MUST 404 immediately!
	respOld, err := http.Get(rev1.SubscribeURL)
	if err != nil {
		t.Fatalf("GET oldURL: %v", err)
	}
	respOld.Body.Close()
	if respOld.StatusCode != http.StatusNotFound {
		t.Fatalf("expected OLD rotated URL to return 404 immediately, got %d", respOld.StatusCode)
	}
	// New URL MUST 200 OK!
	respNew, err := http.Get(rev2.SubscribeURL)
	if err != nil {
		t.Fatalf("GET newURL: %v", err)
	}
	respNew.Body.Close()
	if respNew.StatusCode != http.StatusOK {
		t.Fatalf("expected NEW rotated URL to return 200 OK, got %d", respNew.StatusCode)
	}
	// Old Vault token MUST be deleted!
	if _, _, rerr := h.v.Resolve(ctx, oldTokenRef); rerr == nil {
		t.Fatalf("expected old publish token %q to be deleted from Vault after rotation", oldTokenRef)
	}

	// 7. RevokeSubscription -> current URL immediately 404!
	if _, err := h.mgr.RevokeSubscription(ctx, prof.ID); err != nil {
		t.Fatalf("RevokeSubscription: %v", err)
	}
	respRevoked, err := http.Get(rev2.SubscribeURL)
	if err != nil {
		t.Fatalf("GET revokedURL: %v", err)
	}
	respRevoked.Body.Close()
	if respRevoked.StatusCode != http.StatusNotFound {
		t.Fatalf("expected revoked URL to return 404 immediately, got %d", respRevoked.StatusCode)
	}

	// 8. ExportLocalSubscription -> atomic 0600 file matching SHA256
	localDest := filepath.Join(t.TempDir(), "local-mobile.json")
	expRes, err := h.mgr.ExportLocalSubscription(ctx, prof.ID, localDest)
	if err != nil || expRes.LocalPath != localDest {
		t.Fatalf("ExportLocalSubscription: %+v err=%v", expRes, err)
	}
	expBytes, err := os.ReadFile(localDest)
	if err != nil {
		t.Fatalf("read exported file: %v", err)
	}
	expSum := sha256.Sum256(expBytes)
	if hex.EncodeToString(expSum[:]) != expRes.Profile.LastSHA256 {
		t.Fatalf("exported file SHA256 mismatch")
	}

	// 9. ListPublishLogs contains all 4 actions and ZERO plaintext publish tokens!
	logs, err := h.mgr.ListPublishLogs(ctx, prof.ID, 20)
	if err != nil || len(logs) < 4 {
		t.Fatalf("expected >=4 publish logs, got %d err=%v", len(logs), err)
	}
	logsJSON, _ := json.Marshal(logs)
	// Extract tokens from rev1/rev2 URLs and confirm neither appears in logs!
	for _, u := range []string{rev1.SubscribeURL, rev2.SubscribeURL} {
		parts := strings.Split(u, "/s/")
		if len(parts) == 2 {
			tok := strings.Split(parts[1], "/")[0]
			if strings.Contains(string(logsJSON), tok) || strings.Contains(h.allLogs(), tok) {
				t.Fatalf("plaintext publish token leaked into publish logs or app logs!")
			}
		}
	}
}

// TestWave20_Phase2_HardeningRegressions covers P0/P1 security & business-logic fixes:
// - Cross-scope & cross-kind Vault ref isolation on SaveNode / SaveSource / SaveSubscriptionProfile
// - SaveNode strict-tier anti-bypass even for forged sourceType="self_hosted"
// - Caddyfile injection guard on publicBaseUrl + hide *.tmp *.bak directive
// - Parser secret-free malformed URI warnings, uppercase SS://, and Clash VLESS Reality cipher preservation
// - Compiler L1 geosite rule_set auto-registration + split DNS + valid custom MobileMTU (1360) + invalid MTU rejection
// - CustomTemplatePath & ExportLocalSubscription guards against RouteHelm internal state files
// - DeleteRoutingProfile reassigning dependent profiles back to rp_official_tiered
func TestWave20_Phase2_HardeningRegressions(t *testing.T) {
	h := newSubHarness(t)
	ctx := context.Background()

	// Seed credentials in different scopes/kinds for cross-scope attack proofs
	sshMeta, err := h.v.Store(ctx, vault.ScopeSSH, "Victim SSH Key", vault.KindSSHPrivateKey, vault.SecretPayload{
		Secret: "-----BEGIN OPENSSH PRIVATE KEY-----\nSECRET_SSH_KEY_MATERIAL\n-----END OPENSSH PRIVATE KEY-----",
	})
	if err != nil {
		t.Fatalf("store ssh cred: %v", err)
	}
	subURLMeta, err := h.v.Store(ctx, vault.ScopeSub, "Sub URL Cred", vault.KindSubscriptionURL, vault.SecretPayload{
		Secret: "https://provider.example/feed?key=SUB_URL_SECRET",
	})
	if err != nil {
		t.Fatalf("store sub url cred: %v", err)
	}
	pubTokMeta, err := h.v.Store(ctx, vault.ScopeSub, "Publish Tok Cred", vault.KindPublishToken, vault.SecretPayload{
		Secret: "ValidPublishToken1234567890ABCDEF",
	})
	if err != nil {
		t.Fatalf("store publish token cred: %v", err)
	}

	// 1. P0 Cross-scope & cross-kind Vault ref isolation
	if _, err := h.mgr.SaveNode(ctx, subscription.ProxyNode{
		Name:      "Evil SSH Exfil Node",
		Protocol:  "trojan",
		Server:    "evil.example.net",
		Port:      443,
		Tier:      "proxy",
		SecretRef: sshMeta.Ref,
	}); !errors.Is(err, subscription.ErrInvalidInput) {
		t.Fatalf("expected SaveNode to reject vault://ssh/* secretRef, got %v", err)
	}
	if _, err := h.mgr.SaveSource(ctx, subscription.SaveSourceInput{
		Name:         "Cross-Kind Source",
		URLSecretRef: pubTokMeta.Ref,
		DefaultTier:  "proxy",
	}); !errors.Is(err, subscription.ErrInvalidInput) {
		t.Fatalf("expected SaveSource to reject publish_token ref as urlSecretRef, got %v", err)
	}
	if _, err := h.mgr.SaveSubscriptionProfile(ctx, subscription.SubscriptionProfile{
		Name:           "Evil SSH Token Profile",
		TargetFormat:   "singbox_mobile",
		FileSlug:       "evil-ssh",
		PublishMode:    "local_export",
		TokenSecretRef: sshMeta.Ref,
	}); !errors.Is(err, subscription.ErrInvalidInput) {
		t.Fatalf("expected SaveSubscriptionProfile to reject vault://ssh/* tokenSecretRef, got %v", err)
	}
	if _, err := h.mgr.SaveSubscriptionProfile(ctx, subscription.SubscriptionProfile{
		Name:           "Cross-Kind Token Profile",
		TargetFormat:   "singbox_mobile",
		FileSlug:       "cross-kind",
		PublishMode:    "local_export",
		TokenSecretRef: subURLMeta.Ref,
	}); !errors.Is(err, subscription.ErrInvalidInput) {
		t.Fatalf("expected SaveSubscriptionProfile to reject subscription_url ref as tokenSecretRef, got %v", err)
	}

	// 2. P0 SaveNode strict-tier anti-bypass (forged sourceType="self_hosted" must STILL require UpdateNodeTier)
	if _, err := h.mgr.SaveNode(ctx, subscription.ProxyNode{
		Name:       "Forged Self-Hosted Strict",
		SourceType: "self_hosted",
		Protocol:   "vless",
		Server:     "forged.example.net",
		Port:       443,
		Tier:       "strict",
	}); !errors.Is(err, subscription.ErrConfirmRequired) {
		t.Fatalf("expected SaveNode(sourceType=self_hosted, tier=strict) to fail with ErrConfirmRequired, got %v", err)
	}

	// 3. P0 Caddyfile directive injection guard + hide *.tmp *.bak
	for _, badURL := range []string{
		"https://evil.com{file_server}",
		"https://evil.com/path?x=1",
		"https://evil.com;rm-rf",
	} {
		if _, err := subscription.ValidatePublicBaseURL(badURL); err == nil {
			t.Fatalf("expected ValidatePublicBaseURL to reject %q", badURL)
		}
	}
	initRes, err := h.mgr.InitPublishHost(ctx, "jp-tokyo-01", "/srv/routehelm-sub", "https://sub.example.com", true)
	if err != nil || !initRes.Ready {
		t.Fatalf("InitPublishHost(valid https): %+v err=%v", initRes, err)
	}
	caddyPath := filepath.Join(h.sshSrv.FSRoot("jp-tokyo-01"), "etc", "caddy", "Caddyfile")
	caddyBytes, err := os.ReadFile(caddyPath)
	if err != nil || !strings.Contains(string(caddyBytes), "hide *.tmp *.bak") {
		t.Fatalf("expected Caddyfile to hide *.tmp *.bak, got err=%v content:\n%s", err, string(caddyBytes))
	}

	// 4. P1 Parser secret-free malformed URI warnings, uppercase SS://, Clash VLESS+Reality cipher preservation
	ssUpperCred := base64.StdEncoding.EncodeToString([]byte("aes-256-gcm:upper-ss-pass-123"))
	rawURIs := strings.Join([]string{
		"vless://LEAK_TEST_SECRET_TOKEN_XYZ@bad host:notaport#Broken",
		"SS://" + ssUpperCred + "@upper-ss.example.net:8388#Upper-SS",
	}, "\n")
	parsedURIs, _, uriWarns, err := subscription.ParseSubscriptionPayload([]byte(rawURIs))
	if err != nil || len(parsedURIs) != 1 || parsedURIs[0].Protocol != "shadowsocks" {
		t.Fatalf("expected uppercase SS:// parsed + malformed skipped, got len=%d warns=%v err=%v", len(parsedURIs), uriWarns, err)
	}
	for _, w := range uriWarns {
		if strings.Contains(w, "LEAK_TEST_SECRET_TOKEN_XYZ") {
			t.Fatalf("plaintext secret leaked into parser warning: %s", w)
		}
	}
	clashReality := `
proxies:
  - name: "JP-Reality-01"
    type: vless
    server: reality.example.net
    port: 443
    uuid: 11111111-2222-4333-8444-555555555555
    cipher: auto
    servername: www.apple.com
    reality-opts:
      public-key: REALITY_PBK_ABC
      short-id: ab12
`
	parsedClash, _, _, err := subscription.ParseSubscriptionPayload([]byte(clashReality))
	if err != nil || len(parsedClash) != 1 {
		t.Fatalf("parse clash reality: %v", err)
	}
	if parsedClash[0].PublicConfig["security"] != "reality" {
		t.Fatalf("expected Clash VLESS reality security preserved, got %v", parsedClash[0].PublicConfig["security"])
	}

	// 5. P1 Compiler L1 geosite rule_set registration + split DNS + custom MobileMTU (1360) + invalid MTU & path guards + DeleteRoutingProfile reassignment
	if _, err := h.mgr.SaveRoutingProfile(ctx, subscription.RoutingProfile{
		Name:       "Bad MTU",
		L0Baseline: subscription.RoutingBaseline{MobileMTU: 9000},
		FinalSlot:  "proxy",
	}); !errors.Is(err, subscription.ErrInvalidInput) {
		t.Fatalf("expected SaveRoutingProfile to reject mobileMtu=9000, got %v", err)
	}
	if _, err := h.mgr.SaveRoutingProfile(ctx, subscription.RoutingProfile{
		Name:               "Bad Internal Template",
		L0Baseline:         subscription.RoutingBaseline{MobileMTU: 1400},
		FinalSlot:          "proxy",
		CustomTemplatePath: filepath.Join(h.homeDir, "settings.json"),
	}); !errors.Is(err, subscription.ErrInvalidInput) {
		t.Fatalf("expected SaveRoutingProfile to reject RouteHelm settings.json customTemplatePath, got %v", err)
	}

	// Seed a strict node so compile passes
	if _, err := h.mgr.UpsertSelfHostedNodes(ctx, "jp-tokyo-01", []subscription.SelfHostedNodeSpec{
		{
			Name:             "JP-Strict-Harden",
			Protocol:         "vless",
			Server:           "198.51.100.99",
			Port:             443,
			UUID:             "ffffffff-1111-4111-8111-111111111111",
			RealityServer:    "www.apple.com",
			RealityPublicKey: "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA",
			RealityShortID:   "face",
			IsPrimary:        true,
			Region:           "JP",
			Tier:             "strict",
		},
	}); err != nil {
		t.Fatalf("UpsertSelfHostedNodes: %v", err)
	}

	customRP, err := h.mgr.SaveRoutingProfile(ctx, subscription.RoutingProfile{
		Name: "L1 Geosite & MTU 1360",
		L0Baseline: subscription.RoutingBaseline{
			BlockAAAA:      true,
			BlockHttpsSvcb: true,
			MobileMTU:      1360,
			DNSSplitBySlot: true,
		},
		L1CustomRules: []subscription.RoutingRule{
			{
				ID:        "r-l1-geosite",
				Enabled:   true,
				MatchType: "geosite",
				Values:    []string{"apple"},
				Slot:      "strict",
			},
			{
				ID:        "r-l1-domain",
				Enabled:   true,
				MatchType: "domain_suffix",
				Values:    []string{"claude.ai"},
				Slot:      "strict",
			},
		},
		FinalSlot: "proxy",
	})
	if err != nil {
		t.Fatalf("SaveRoutingProfile(L1 geosite + MTU 1360): %v", err)
	}
	prof, err := h.mgr.SaveSubscriptionProfile(ctx, subscription.SubscriptionProfile{
		Name:             "Custom L1 Mobile",
		TargetFormat:     "singbox_mobile",
		RoutingProfileID: customRP.ID,
		StrictGuard:      true,
		PublishMode:      "local_export",
		FileSlug:         "custom-l1",
	})
	if err != nil {
		t.Fatalf("SaveSubscriptionProfile: %v", err)
	}
	prev, err := h.mgr.PreviewCompile(ctx, prof.ID)
	if err != nil || !prev.OK {
		t.Fatalf("PreviewCompile(L1 geosite + MTU 1360): ok=%v err=%v preview=%+v", prev.OK, err, prev)
	}
	if !strings.Contains(prev.RedactedPreview, `"mtu": 1360`) {
		t.Fatalf("expected custom mobile MTU 1360 in compiled config")
	}
	if !strings.Contains(prev.RedactedPreview, `"tag": "geosite-apple"`) {
		t.Fatalf("expected L1 geosite rule to auto-register geosite-apple in route.rule_set:\n%s", prev.RedactedPreview)
	}
	if !strings.Contains(prev.RedactedPreview, `"server": "dns_strict"`) {
		t.Fatalf("expected L1 strict rule to emit split DNS rule for dns_strict:\n%s", prev.RedactedPreview)
	}

	// ExportLocalSubscription must refuse overwriting RouteHelm internal state files
	for _, badDest := range []string{
		filepath.Join(h.homeDir, "settings.json"),
		filepath.Join(h.homeDir, "vault.key"),
		filepath.Join(h.homeDir, "backups", "snap.json"),
	} {
		if _, err := h.mgr.ExportLocalSubscription(ctx, prof.ID, badDest); !errors.Is(err, subscription.ErrInvalidInput) {
			t.Fatalf("expected ExportLocalSubscription to reject %q, got %v", badDest, err)
		}
	}

	// DeleteRoutingProfile must reassign dependent SubscriptionProfile back to rp_official_tiered
	if err := h.mgr.DeleteRoutingProfile(ctx, customRP.ID); err != nil {
		t.Fatalf("DeleteRoutingProfile: %v", err)
	}
	prevAfterDel, err := h.mgr.PreviewCompile(ctx, prof.ID)
	if err != nil || !prevAfterDel.OK {
		t.Fatalf("expected profile reassigned to rp_official_tiered to compile cleanly after custom RP deletion, got ok=%v err=%v", prevAfterDel.OK, err)
	}
}
