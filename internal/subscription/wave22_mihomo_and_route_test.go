package subscription

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"

	"routehelm/internal/config"
	"routehelm/internal/ssh"
	"routehelm/internal/store"
	"routehelm/internal/testfixtures/sshserver"
	"routehelm/internal/vault"
)

func TestMihomoCompilerAll7ProtocolsStrictGuardAndRedaction(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	st, err := store.Open(filepath.Join(tmp, "test.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()
	v, err := vault.Open(st.DB(), filepath.Join(tmp, "vault.key"))
	if err != nil {
		t.Fatalf("open vault: %v", err)
	}
	mgr := NewManager(tmp, st, v, nil, nil, nil, nil)

	storeNodeSec := func(label string, payload map[string]string) string {
		raw, _ := json.Marshal(payload)
		meta, serr := v.Store(ctx, vault.ScopeNode, label, vault.KindNodeSecret, vault.SecretPayload{Secret: string(raw)})
		if serr != nil {
			t.Fatalf("vault store %s: %v", label, serr)
		}
		return meta.Ref
	}

	secrets := map[string]string{
		"vlessUUID":  "11111111-2222-3333-4444-555555555555",
		"anytlsPass": "AnyTLS-SuperSecret-Pass-99",
		"hy2Pass":    "Hy2-UltraSecret-Pass-88",
		"hy2Obfs":    "Hy2-ObfsSecret-77",
		"trojanPass": "Trojan-Secret-66",
		"ssPass":     "SS2022-Secret-Key-55",
		"vmessUUID":  "aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee",
		"tuicUUID":   "99999999-8888-7777-6666-555555555555",
		"tuicPass":   "Tuic-Secret-44",
	}

	// Relay node first so chain node can reference it via DetourNodeID
	relayNode, err := mgr.SaveNode(ctx, ProxyNode{
		ID:         "node-relay-ss",
		Name:       "Relay-SS-HK",
		SourceType: "manual",
		Protocol:   "shadowsocks",
		Server:     "relay.example.net",
		Port:       8388,
		ConfigJSON: `{"method":"2022-blake3-aes-128-gcm"}`,
		SecretRef:  storeNodeSec("relay-ss", map[string]string{"password": secrets["ssPass"]}),
		Tier:       "proxy",
		Region:     "HK",
		Status:     "active",
	})
	if err != nil {
		t.Fatalf("save relay node: %v", err)
	}

	vlessNode, err := mgr.SaveNode(ctx, ProxyNode{
		ID:           "node-vless-strict",
		Name:         "US-Strict-VLESS",
		SourceType:   "self_hosted",
		Protocol:     "vless",
		Server:       "strict-us.example.net",
		Port:         443,
		ConfigJSON:   `{"flow":"xtls-rprx-vision","security":"reality","sni":"www.microsoft.com","fp":"chrome","pbk":"AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA","shortId":"ab12"}`,
		SecretRef:    storeNodeSec("vless", map[string]string{"uuid": secrets["vlessUUID"]}),
		DetourNodeID: relayNode.ID,
		Tier:         "quality",
		Region:       "US",
		Status:       "active",
	})
	if err != nil {
		t.Fatalf("save vless: %v", err)
	}
	if _, err := mgr.UpdateNodeTier(ctx, vlessNode.ID, "strict", true); err != nil {
		t.Fatalf("promote vless to strict: %v", err)
	}

	anytlsNode, err := mgr.SaveNode(ctx, ProxyNode{
		ID:         "node-anytls-strict",
		Name:       "JP-Strict-AnyTLS",
		SourceType: "self_hosted",
		Protocol:   "anytls",
		Server:     "strict-jp.example.net",
		Port:       8443,
		ConfigJSON: `{"sni":"jp.example.net","fp":"safari","insecure":false}`,
		SecretRef:  storeNodeSec("anytls", map[string]string{"password": secrets["anytlsPass"]}),
		Tier:       "quality",
		Region:     "JP",
		Status:     "active",
	})
	if err != nil {
		t.Fatalf("save anytls: %v", err)
	}
	if _, err := mgr.UpdateNodeTier(ctx, anytlsNode.ID, "strict", true); err != nil {
		t.Fatalf("promote anytls to strict: %v", err)
	}

	extraNodes := []ProxyNode{
		{
			ID:         "node-hy2-dl",
			Name:       "SG-Download-Hy2",
			SourceType: "manual",
			Protocol:   "hysteria2",
			Server:     "hy2.example.net",
			Port:       4433,
			ConfigJSON: `{"sni":"hy2.example.net","obfs":"salamander"}`,
			SecretRef:  storeNodeSec("hy2", map[string]string{"password": secrets["hy2Pass"], "obfs_password": secrets["hy2Obfs"]}),
			Tier:       "download",
			Region:     "SG",
			Status:     "active",
		},
		{
			ID:         "node-trojan-q",
			Name:       "TW-Quality-Trojan",
			SourceType: "manual",
			Protocol:   "trojan",
			Server:     "trojan.example.net",
			Port:       443,
			ConfigJSON: `{"sni":"trojan.example.net","type":"ws","path":"/tr","host":"cdn.example.net"}`,
			SecretRef:  storeNodeSec("trojan", map[string]string{"password": secrets["trojanPass"]}),
			Tier:       "quality",
			Region:     "TW",
			Status:     "active",
		},
		{
			ID:         "node-vmess-p",
			Name:       "DE-Proxy-VMess",
			SourceType: "manual",
			Protocol:   "vmess",
			Server:     "vmess.example.net",
			Port:       443,
			ConfigJSON: `{"security":"auto","alterId":0,"tls":true,"sni":"vmess.example.net","type":"grpc","serviceName":"vmgrpc"}`,
			SecretRef:  storeNodeSec("vmess", map[string]string{"uuid": secrets["vmessUUID"]}),
			Tier:       "proxy",
			Region:     "DE",
			Status:     "active",
		},
		{
			ID:         "node-tuic-p",
			Name:       "NL-Proxy-TUIC",
			SourceType: "manual",
			Protocol:   "tuic",
			Server:     "tuic.example.net",
			Port:       4430,
			ConfigJSON: `{"sni":"tuic.example.net","congestionControl":"bbr","udpRelayMode":"native"}`,
			SecretRef:  storeNodeSec("tuic", map[string]string{"uuid": secrets["tuicUUID"], "password": secrets["tuicPass"]}),
			Tier:       "proxy",
			Region:     "NL",
			Status:     "active",
		},
	}
	for _, n := range extraNodes {
		if _, err := mgr.SaveNode(ctx, n); err != nil {
			t.Fatalf("save node %s: %v", n.ID, err)
		}
	}

	// Add L1 process_name & custom rules on a custom routing profile cloned from official
	routings, err := mgr.ListRoutingProfiles(ctx)
	if err != nil || len(routings) == 0 {
		t.Fatalf("list routings: %v", err)
	}
	rp := routings[0]
	rp.ID = "rp-mihomo-test"
	rp.Name = "Mihomo Test Routing"
	rp.IsBuiltin = false
	rp.L1CustomRules = []RoutingRule{
		{ID: "r-proc", Enabled: true, MatchType: "process_name", Values: []string{"curl.exe"}, Slot: "direct"},
		{ID: "r-sfx", Enabled: true, MatchType: "domain_suffix", Values: []string{"corp.internal"}, Slot: "direct"},
		{ID: "r-cidr", Enabled: true, MatchType: "ip_cidr", Values: []string{"198.51.100.0/24"}, Slot: "quality"},
	}
	rp, err = mgr.SaveRoutingProfile(ctx, rp)
	if err != nil {
		t.Fatalf("save routing profile: %v", err)
	}

	prof, err := mgr.SaveSubscriptionProfile(ctx, SubscriptionProfile{
		ID:               "sub-mihomo-1",
		Name:             "Mihomo All7",
		TargetFormat:     "clash_mihomo",
		RoutingProfileID: rp.ID,
		StrictGuard:      true,
		PublishMode:      "local_export",
		FileSlug:         "mihomo-all7",
	})
	if err != nil {
		t.Fatalf("save mihomo profile: %v", err)
	}

	art, err := mgr.compileProfile(ctx, prof)
	if err != nil {
		t.Fatalf("compileProfile clash_mihomo failed: %v", err)
	}
	if !art.Preview.OK || !art.Preview.StrictGuardPassed {
		t.Fatalf("expected OK & StrictGuardPassed, got preview=%+v", art.Preview)
	}
	if art.Preview.TargetFormat != "clash_mihomo" || art.Preview.NodeCount != 7 {
		t.Fatalf("unexpected format/count: format=%q count=%d", art.Preview.TargetFormat, art.Preview.NodeCount)
	}

	// Verify ZERO plaintext secrets in RedactedPreview
	for name, sec := range secrets {
		if strings.Contains(art.Preview.RedactedPreview, sec) {
			t.Fatalf("CRITICAL: plaintext secret %s leaked in redactedPreview!", name)
		}
	}
	if !strings.Contains(art.Preview.RedactedPreview, "[REDACTED]") {
		t.Fatalf("expected [REDACTED] marker in redactedPreview")
	}

	// Parse real YAML bytes and verify all 7 protocols, dialer-proxy, groups, rules, TUN/DNS
	var doc map[string]any
	if err := yaml.Unmarshal(art.Content, &doc); err != nil {
		t.Fatalf("yaml.Unmarshal compiled mihomo failed: %v", err)
	}
	proxies, _ := doc["proxies"].([]any)
	if len(proxies) != 7 {
		t.Fatalf("expected 7 proxies in YAML, got %d", len(proxies))
	}
	seenTypes := map[string]bool{}
	foundDialer := false
	foundReality := false
	for _, raw := range proxies {
		pm, _ := raw.(map[string]any)
		tp := strFromAny(pm["type"])
		seenTypes[tp] = true
		if strFromAny(pm["name"]) == "US-Strict-VLESS" {
			if strFromAny(pm["dialer-proxy"]) == "Relay-SS-HK" {
				foundDialer = true
			}
			if _, ok := pm["reality-opts"].(map[string]any); ok {
				foundReality = true
			}
			if strFromAny(pm["uuid"]) != secrets["vlessUUID"] {
				t.Fatalf("expected resolved vless uuid in raw artifact")
			}
		}
	}
	for _, wantType := range []string{"vless", "anytls", "hysteria2", "trojan", "ss", "vmess", "tuic"} {
		if !seenTypes[wantType] {
			t.Fatalf("missing Mihomo proxy type %q in compiled YAML (seen=%v)", wantType, seenTypes)
		}
	}
	if !foundDialer || !foundReality {
		t.Fatalf("expected dialer-proxy (%v) and reality-opts (%v) on US-Strict-VLESS", foundDialer, foundReality)
	}

	// Verify Strict proxy-group ONLY contains strict-tier nodes
	groups, _ := doc["proxy-groups"].([]any)
	strictFound := false
	for _, raw := range groups {
		gm, _ := raw.(map[string]any)
		if strFromAny(gm["name"]) == "Strict" {
			strictFound = true
			members, _ := gm["proxies"].([]any)
			if len(members) != 2 {
				t.Fatalf("expected exactly 2 strict nodes in Strict group, got %v", members)
			}
		}
	}
	if !strictFound {
		t.Fatalf("missing Strict proxy-group")
	}

	// Verify L1 PROCESS-NAME rule and MATCH tail
	yamlText := string(art.Content)
	if !strings.Contains(yamlText, "PROCESS-NAME,curl.exe,Direct") {
		t.Fatalf("expected PROCESS-NAME rule in compiled Mihomo YAML:\n%s", yamlText)
	}
	if !strings.Contains(yamlText, "IP-CIDR,198.51.100.0/24,Quality,no-resolve") {
		t.Fatalf("expected L1 IP-CIDR rule in compiled Mihomo YAML")
	}

	// Local export to .yaml succeeds with 0600 permissions
	exportPath := filepath.Join(tmp, "out-mihomo.yaml")
	expRes, err := mgr.ExportLocalSubscription(ctx, prof.ID, exportPath)
	if err != nil {
		t.Fatalf("ExportLocalSubscription .yaml failed: %v", err)
	}
	if !strings.HasSuffix(expRes.LocalPath, ".yaml") {
		t.Fatalf("expected .yaml export path, got %q", expRes.LocalPath)
	}
	if _, err := os.Stat(exportPath); err != nil {
		t.Fatalf("exported yaml file missing: %v", err)
	}

	// Test fail-closed Strict auto-REJECT when zero strict nodes match filter
	noStrictProf, err := mgr.SaveSubscriptionProfile(ctx, SubscriptionProfile{
		ID:               "sub-mihomo-nostrict",
		Name:             "Mihomo No Strict",
		TargetFormat:     "clash_mihomo",
		RoutingProfileID: rp.ID,
		NodeFilter:       SubscriptionNodeFilter{Tiers: []string{"proxy"}},
		StrictGuard:      true,
		PublishMode:      "local_export",
		FileSlug:         "no-strict",
	})
	if err != nil {
		t.Fatalf("save noStrictProf: %v", err)
	}
	noStrictArt, err := mgr.compileProfile(ctx, noStrictProf)
	if err != nil {
		t.Fatalf("expected Mihomo compile to succeed with StrictLocked=true when 0 strict nodes exist, got %v", err)
	}
	if !noStrictArt.Preview.OK || !noStrictArt.Preview.StrictGuardPassed || !noStrictArt.Preview.StrictLocked {
		t.Fatalf("expected OK & StrictLocked=true, got preview=%+v", noStrictArt.Preview)
	}
	noStrictYAML := string(noStrictArt.Content)
	if strings.Contains(noStrictYAML, "name: Strict\n") {
		t.Fatalf("Strict proxy-group must not be emitted when 0 strict nodes exist")
	}
	if !strings.Contains(noStrictYAML, "geosite-anthropic,REJECT") {
		t.Fatalf("expected Claude rule-set to fail-closed to REJECT in Mihomo YAML, got:\n%s", noStrictYAML)
	}
}

func TestMihomoPublishYAMLAndClashImportURL(t *testing.T) {
	SetAllowLoopbackHTTPForTest(true)
	defer SetAllowLoopbackHTTPForTest(false)

	ctx := context.Background()
	tmp := t.TempDir()
	srv, err := sshserver.NewServer(filepath.Join(tmp, "ssh-fixtures"))
	if err != nil {
		t.Fatalf("sshserver.NewServer: %v", err)
	}
	defer srv.Close()

	st, err := store.Open(filepath.Join(tmp, "test.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()
	v, err := vault.Open(st.DB(), filepath.Join(tmp, "vault.key"))
	if err != nil {
		t.Fatalf("open vault: %v", err)
	}
	cfgMgr, err := config.NewManager(filepath.Join(tmp, "settings.json"))
	if err != nil {
		t.Fatalf("config.NewManager: %v", err)
	}
	sshMgr := ssh.NewManager(st, v, cfgMgr, nil, nil)
	defer sshMgr.CloseAll()

	prof := sshserver.DefaultProfiles()[0]
	port := srv.Port(prof.HostID)
	credMeta, err := v.Store(ctx, vault.ScopeSSH, "pub-host", vault.KindSSHPassword, vault.SecretPayload{Secret: prof.Password, Username: prof.Username})
	if err != nil {
		t.Fatalf("store ssh cred: %v", err)
	}
	if err := st.UpsertHost(ctx, store.HostRecord{
		ID: prof.HostID, Name: "PubHost", Host: "127.0.0.1", Port: port,
		Username: prof.Username, CredRef: credMeta.Ref, Status: "online",
	}); err != nil {
		t.Fatalf("upsert host: %v", err)
	}

	// Serve the mock SSH server's jailed /srv/routehelm-sub/s/* directory over HTTP for origin verification
	fsRoot := srv.FSRoot(prof.HostID)
	originSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.URL.Path, "/s/") {
			http.NotFound(w, r)
			return
		}
		diskPath := filepath.Join(fsRoot, "srv", "routehelm-sub", filepath.FromSlash(strings.TrimPrefix(r.URL.Path, "/")))
		data, rerr := os.ReadFile(diskPath)
		if rerr != nil {
			http.NotFound(w, r)
			return
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(data)
	}))
	defer originSrv.Close()

	mgr := NewManager(tmp, st, v, sshMgr, originSrv.Client(), nil, nil)

	secMeta, err := v.Store(ctx, vault.ScopeNode, "strict-node", vault.KindNodeSecret, vault.SecretPayload{Secret: `{"uuid":"12345678-1234-1234-1234-1234567890ab"}`})
	if err != nil {
		t.Fatalf("store node secret: %v", err)
	}
	n, err := mgr.SaveNode(ctx, ProxyNode{
		ID: "n-strict-1", Name: "US-Strict-01", SourceType: "self_hosted",
		Protocol: "vless", Server: "us.example.net", Port: 443,
		ConfigJSON: `{"flow":"xtls-rprx-vision","security":"reality","sni":"www.microsoft.com","pbk":"AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA","shortId":"11"}`,
		SecretRef:  secMeta.Ref, Tier: "quality", Status: "active",
	})
	if err != nil {
		t.Fatalf("save node: %v", err)
	}
	if _, err := mgr.UpdateNodeTier(ctx, n.ID, "strict", true); err != nil {
		t.Fatalf("promote strict: %v", err)
	}

	subProf, err := mgr.SaveSubscriptionProfile(ctx, SubscriptionProfile{
		ID:               "pub-mihomo",
		Name:             "Clash Desk",
		TargetFormat:     "clash_mihomo",
		RoutingProfileID: OfficialRoutingProfileID,
		StrictGuard:      true,
		PublishMode:      "sftp_static",
		PublishHostID:    prof.HostID,
		PublicBaseURL:    originSrv.URL,
		RemoteDir:        "/srv/routehelm-sub",
		FileSlug:         "clash-desk",
	})
	if err != nil {
		t.Fatalf("save pub profile: %v", err)
	}

	pubRes, err := mgr.PublishSubscription(ctx, subProf.ID)
	if err != nil {
		t.Fatalf("PublishSubscription clash_mihomo failed: %v", err)
	}
	if !strings.HasSuffix(pubRes.MaskedURL, "/clash-desk.yaml") {
		t.Fatalf("expected .yaml masked URL, got %q", pubRes.MaskedURL)
	}
	if pubRes.VerifyStatus != "verified" {
		t.Fatalf("expected verified origin status, got %q (%s)", pubRes.VerifyStatus, pubRes.VerifyMessage)
	}

	revealed, err := mgr.RevealPublishURL(ctx, subProf.ID)
	if err != nil {
		t.Fatalf("RevealPublishURL: %v", err)
	}
	if !strings.HasSuffix(revealed.FileName, ".yaml") {
		t.Fatalf("expected .yaml fileName, got %q", revealed.FileName)
	}
	wantPrefix := "clash://install-config?url=" + url.QueryEscape(revealed.SubscribeURL)
	if !strings.HasPrefix(revealed.ClashImportURL, wantPrefix) {
		t.Fatalf("unexpected ClashImportURL: got %q, want prefix %q", revealed.ClashImportURL, wantPrefix)
	}

	// Verify actual HTTP fetch matches SHA-256
	resp, err := originSrv.Client().Get(revealed.SubscribeURL)
	if err != nil {
		t.Fatalf("fetch published yaml: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 OK, got %d", resp.StatusCode)
	}
	var rawBuf strings.Builder
	buf := make([]byte, 4096)
	for {
		n, rerr := resp.Body.Read(buf)
		if n > 0 {
			rawBuf.Write(buf[:n])
		}
		if rerr != nil {
			break
		}
	}
	sum := sha256.Sum256([]byte(rawBuf.String()))
	if hex.EncodeToString(sum[:]) != revealed.SHA256 {
		t.Fatalf("SHA256 mismatch on fetched yaml")
	}
}

func TestSimulateRouteDeterministicLayers(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	st, err := store.Open(filepath.Join(tmp, "test.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()
	v, err := vault.Open(st.DB(), filepath.Join(tmp, "vault.key"))
	if err != nil {
		t.Fatalf("open vault: %v", err)
	}
	mgr := NewManager(tmp, st, v, nil, nil, nil, nil)

	// Seed 1 strict, 1 quality, 1 proxy, 1 download node
	seedNode := func(id, name, tier string) {
		sec, _ := v.Store(ctx, vault.ScopeNode, id, vault.KindNodeSecret, vault.SecretPayload{Secret: `{"password":"pass"}`})
		n, serr := mgr.SaveNode(ctx, ProxyNode{
			ID: id, Name: name, SourceType: "self_hosted", Protocol: "anytls",
			Server: id + ".example.net", Port: 443, SecretRef: sec.Ref, Tier: "quality", Status: "active",
		})
		if serr != nil {
			t.Fatalf("save %s: %v", id, serr)
		}
		if tier != "quality" {
			if _, uerr := mgr.UpdateNodeTier(ctx, n.ID, tier, tier == "strict"); uerr != nil {
				t.Fatalf("tier %s: %v", id, uerr)
			}
		}
	}
	seedNode("n-strict", "US-Strict-Home", "strict")
	seedNode("n-quality", "JP-Quality-01", "quality")
	seedNode("n-proxy", "SG-Proxy-01", "proxy")
	seedNode("n-dl", "HK-Download-01", "download")

	// Customize routing profile with L1 rules covering domain, suffix, keyword, ip_cidr, process_name
	routings, err := mgr.ListRoutingProfiles(ctx)
	if err != nil || len(routings) == 0 {
		t.Fatalf("list routings: %v", err)
	}
	rp := routings[0]
	rp.ID = "rp-sim-test"
	rp.Name = "Sim Test"
	rp.IsBuiltin = false
	rp.L1CustomRules = []RoutingRule{
		{ID: "l1-dom", Enabled: true, MatchType: "domain", Values: []string{"exact.corp.test"}, Slot: "strict"},
		{ID: "l1-sfx", Enabled: true, MatchType: "domain_suffix", Values: []string{"internal.example"}, Slot: "direct"},
		{ID: "l1-kw", Enabled: true, MatchType: "domain_keyword", Values: []string{"telemetry-block"}, Slot: "block"},
		{ID: "l1-cidr", Enabled: true, MatchType: "ip_cidr", Values: []string{"198.51.100.0/24"}, Slot: "quality"},
		{ID: "l1-proc", Enabled: true, MatchType: "process_name", Values: []string{"curl.exe"}, Slot: "download"},
	}
	rp, err = mgr.SaveRoutingProfile(ctx, rp)
	if err != nil {
		t.Fatalf("save rp: %v", err)
	}

	cases := []struct {
		name         string
		target       string
		qtype        string
		wantLayer    string
		wantSlot     string
		wantKind     string
		wantMinCands int
		wantRuleID   string
	}{
		{"L0 blockAAAA via queryType", "claude.ai", "AAAA", "L0", "block", "domain", 0, ""},
		{"L0 blockAAAA via IPv6", "2606:4700::1", "A", "L0", "block", "ipv6", 0, ""},
		{"L0 blockHttpsSvcb", "openai.com", "HTTPS", "L0", "block", "domain", 0, ""},
		{"L1 exact domain", "exact.corp.test", "A", "L1", "strict", "domain", 1, "l1-dom"},
		{"L1 domain_suffix", "sub.internal.example", "A", "L1", "direct", "domain", 0, "l1-sfx"},
		{"L1 domain_keyword", "ads.telemetry-block.net", "A", "L1", "block", "domain", 0, "l1-kw"},
		{"L1 ip_cidr match", "198.51.100.42", "A", "L1", "quality", "ipv4", 1, "l1-cidr"},
		{"L1 process_name", "curl.exe", "A", "L1", "download", "process", 1, "l1-proc"},
		{"L2 anthropic strict", "claude.ai", "A", "L2", "strict", "domain", 1, ""},
		{"L2 openai quality", "chatgpt.com", "A", "L2", "quality", "domain", 1, ""},
		{"L2 github download", "github.com", "A", "L2", "download", "domain", 1, ""},
		{"L2 cn direct", "baidu.com", "A", "L2", "direct", "domain", 0, ""},
		{"FINAL fallback", "never-matched-xyz.example", "A", "FINAL", rp.FinalSlot, "domain", 1, ""},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			res, err := mgr.SimulateRoute(ctx, SimulateRouteInput{
				RoutingProfileID: rp.ID,
				Target:           tc.target,
				QueryType:        tc.qtype,
			})
			if err != nil {
				t.Fatalf("SimulateRoute(%q) error: %v", tc.target, err)
			}
			if res.MatchedLayer != tc.wantLayer || res.TargetSlot != tc.wantSlot || res.TargetKind != tc.wantKind {
				t.Fatalf("got (%s, %s, %s), want (%s, %s, %s); full=%+v",
					res.MatchedLayer, res.TargetSlot, res.TargetKind,
					tc.wantLayer, tc.wantSlot, tc.wantKind, res)
			}
			if tc.wantRuleID != "" && res.MatchedRuleID != tc.wantRuleID {
				t.Fatalf("got matchedRuleId=%q, want %q", res.MatchedRuleID, tc.wantRuleID)
			}
			if res.CandidateNodeCount < tc.wantMinCands {
				t.Fatalf("expected >=%d candidates, got %d (%v)", tc.wantMinCands, res.CandidateNodeCount, res.CandidateSample)
			}
			if res.DNSRouteNote == "" {
				t.Fatalf("expected non-empty dnsRouteNote")
			}
		})
	}

	// Negative validation tests
	if _, err := mgr.SimulateRoute(ctx, SimulateRouteInput{RoutingProfileID: rp.ID, Target: ""}); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("expected ErrInvalidInput on empty target, got %v", err)
	}
	if _, err := mgr.SimulateRoute(ctx, SimulateRouteInput{RoutingProfileID: rp.ID, Target: "claude.ai", QueryType: "MX"}); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("expected ErrInvalidInput on invalid queryType, got %v", err)
	}
	if _, err := mgr.SimulateRoute(ctx, SimulateRouteInput{RoutingProfileID: rp.ID, Target: "process:   "}); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("expected ErrInvalidInput on empty process: target, got %v", err)
	}
}

func TestWave22_MihomoAndRouteHardeningRegressions(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	st, err := store.Open(filepath.Join(tmp, "test.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()
	v, err := vault.Open(st.DB(), filepath.Join(tmp, "vault.key"))
	if err != nil {
		t.Fatalf("open vault: %v", err)
	}
	mgr := NewManager(tmp, st, v, nil, nil, nil, nil)

	// 1. SaveRoutingProfile MUST reject commas/newlines in L1 rule values & L2 rule-set tags (blocks Mihomo CSV rule injection)
	if _, err := mgr.SaveRoutingProfile(ctx, RoutingProfile{
		Name:      "Injected L1",
		FinalSlot: "proxy",
		L1CustomRules: []RoutingRule{
			{ID: "r1", Enabled: true, MatchType: "domain", Values: []string{"evil.com,DIRECT"}, Slot: "strict"},
		},
	}); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("expected SaveRoutingProfile to reject comma-injected L1 value, got %v", err)
	}
	if _, err := mgr.SaveRoutingProfile(ctx, RoutingProfile{
		Name:      "Injected L2",
		FinalSlot: "proxy",
		L2RuleSets: []RuleSetPreset{
			{ID: "rs1", Enabled: true, Name: "Bad", RuleSetTags: []string{"geosite-cn,DIRECT"}, Slot: "strict"},
		},
	}); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("expected SaveRoutingProfile to reject comma-injected L2 tag, got %v", err)
	}

	// 2. ValidateMihomoConfig MUST reject dialer-proxy cycles (self & multi-hop) and proxy/group name collisions
	cycleYAML := []byte(`
proxies:
  - name: NodeA
    type: vless
    server: a.example.com
    port: 443
    dialer-proxy: NodeB
  - name: NodeB
    type: trojan
    server: b.example.com
    port: 443
    dialer-proxy: NodeA
proxy-groups:
  - name: Proxy
    type: select
    proxies: [NodeA, NodeB]
rules:
  - MATCH,Proxy
`)
	if err := ValidateMihomoConfig(cycleYAML, true, nil); err == nil || !strings.Contains(strings.ToLower(err.Error()), "cycle") {
		t.Fatalf("expected ValidateMihomoConfig to reject dialer-proxy cycle, got %v", err)
	}

	collideYAML := []byte(`
proxies:
  - name: Proxy
    type: trojan
    server: a.example.com
    port: 443
proxy-groups:
  - name: Proxy
    type: select
    proxies: [DIRECT]
rules:
  - MATCH,Proxy
`)
	if err := ValidateMihomoConfig(collideYAML, false, nil); err == nil || !strings.Contains(strings.ToLower(err.Error()), "collides") {
		t.Fatalf("expected ValidateMihomoConfig to reject proxy/group name collision, got %v", err)
	}

	// 3. EvaluateRouteSimulation MUST NOT match an IPv4 target against a process_name rule
	rp := RoutingProfile{
		ID:        "rp-ip-proc",
		Name:      "IP Proc Guard",
		FinalSlot: "proxy",
		L1CustomRules: []RoutingRule{
			{ID: "r-proc-ip", Enabled: true, MatchType: "process_name", Values: []string{"8.8.8.8"}, Slot: "direct"},
		},
	}
	res := EvaluateRouteSimulation(rp, nil, "8.8.8.8", "A")
	if res.MatchedLayer == "L1" || res.TargetKind != "ipv4" {
		t.Fatalf("IPv4 target must not match process_name rule, got %+v", res)
	}
}
