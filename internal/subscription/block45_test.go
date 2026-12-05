package subscription_test

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"sync"
	"testing"

	"gopkg.in/yaml.v3"

	"routehelm/internal/subscription"
	"routehelm/internal/vault"
)

func boolPtr(b bool) *bool { return &b }

func TestBlock45_SyncAutoUA_NoticeQuotaFallback_Multiplier_TotalCount(t *testing.T) {
	h := newSubHarness(t)
	ctx := context.Background()

	var (
		mu       sync.Mutex
		gotUAs   []string
		modeFlag = "header_clash"
	)

	clashYAML := `proxies:
  - name: "🇯🇵 日本东京 0.5x"
    type: trojan
    server: jp1.example.com
    port: 443
    password: pass-jp-1
  - name: "🇸🇬 新加坡直连 2倍"
    type: trojan
    server: sg1.example.com
    port: 443
    password: pass-sg-1
  - name: "🇭🇰 香港 IEPL x1.5"
    type: trojan
    server: hk1.example.com
    port: 443
    password: pass-hk-1
  - name: "剩余流量：85 GB"
    type: trojan
    server: notice1.example.com
    port: 443
    password: dummy
  - name: "套餐到期：2028-12-31"
    type: trojan
    server: notice2.example.com
    port: 443
    password: dummy
`
	fallbackURIs := strings.Join([]string{
		"trojan://dummy1@notice.example.com:443#%E5%89%A9%E4%BD%99%E6%B5%81%E9%87%8F%EF%BC%9A42.5%20GB",
		"trojan://dummy2@notice.example.com:443#%E5%A5%97%E9%A4%90%E5%88%B0%E6%9C%9F%EF%BC%9A2027-06-15",
		"trojan://realjp@jp2.example.com:443#%F0%9F%87%AF%F0%9F%87%B5%20%E6%97%A5%E6%9C%AC%2001%20%C3%972",
		"trojan://realus@us2.example.com:443#%F0%9F%87%BA%F0%9F%87%B8%20%E7%BE%8E%E5%9B%BD%201x",
	}, "\n")
	fallbackB64 := base64.StdEncoding.EncodeToString([]byte(fallbackURIs))

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		gotUAs = append(gotUAs, r.Header.Get("User-Agent"))
		curMode := modeFlag
		mu.Unlock()

		if curMode == "header_clash" {
			w.Header().Set("Subscription-Userinfo", "upload=1073741824; download=2147483648; total=107374182400; expire=1893456000")
			_, _ = w.Write([]byte(clashYAML))
			return
		}
		// No Subscription-Userinfo header -> fallback must parse notice pseudo-nodes!
		_, _ = w.Write([]byte(fallbackB64))
	}))
	t.Cleanup(srv.Close)

	// 1. Source A: empty UserAgent -> defaults to "auto" -> sends clash-verge/v2.0.0
	srcA, err := h.mgr.SaveSource(ctx, subscription.SaveSourceInput{
		Name:        "SakuraCat Mock",
		URL:         srv.URL + "/subA",
		DefaultTier: "proxy",
	})
	if err != nil {
		t.Fatalf("SaveSource A: %v", err)
	}
	if srcA.UserAgent != "auto" {
		t.Fatalf("expected default UserAgent='auto', got %q", srcA.UserAgent)
	}
	resA, err := h.mgr.SyncSource(ctx, srcA.ID)
	if err != nil {
		t.Fatalf("SyncSource A: %v", err)
	}
	if resA.Source.TotalNodeCount != 5 || resA.Source.NodeCount != 3 {
		t.Fatalf("expected 3 / 5 node counts, got %d / %d", resA.Source.NodeCount, resA.Source.TotalNodeCount)
	}
	if resA.Source.TotalBytes != 107374182400 || resA.Source.DownloadBytes != 2147483648 {
		t.Fatalf("unexpected header quota: total=%d download=%d", resA.Source.TotalBytes, resA.Source.DownloadBytes)
	}
	nodesA, err := h.mgr.ListNodes(ctx, subscription.SubscriptionNodeFilter{SourceIDs: []string{srcA.ID}})
	if err != nil {
		t.Fatalf("ListNodes A: %v", err)
	}
	if len(nodesA) != 3 {
		t.Fatalf("expected 3 in-pool nodes for source A, got %d", len(nodesA))
	}
	multByServer := map[string]string{}
	for _, n := range nodesA {
		multByServer[n.Server] = n.Multiplier
	}
	if multByServer["jp1.example.com"] != "0.5x" {
		t.Fatalf("expected 0.5x multiplier for jp1, got %q", multByServer["jp1.example.com"])
	}
	if multByServer["sg1.example.com"] != "2x" {
		t.Fatalf("expected 2x multiplier for sg1, got %q", multByServer["sg1.example.com"])
	}
	if multByServer["hk1.example.com"] != "1.5x" {
		t.Fatalf("expected 1.5x multiplier for hk1, got %q", multByServer["hk1.example.com"])
	}

	// 2. Source B: explicit UserAgent="auto", no Subscription-Userinfo header -> notice pseudo-node fallback!
	mu.Lock()
	modeFlag = "notice_fallback"
	mu.Unlock()

	srcB, err := h.mgr.SaveSource(ctx, subscription.SaveSourceInput{
		Name:        "Fallback Airport",
		URL:         srv.URL + "/subB",
		UserAgent:   "auto",
		DefaultTier: "download",
	})
	if err != nil {
		t.Fatalf("SaveSource B: %v", err)
	}
	resB, err := h.mgr.SyncSource(ctx, srcB.ID)
	if err != nil {
		t.Fatalf("SyncSource B: %v", err)
	}
	if resB.Source.TotalNodeCount != 4 || resB.Source.NodeCount != 2 {
		t.Fatalf("expected 2 / 4 node counts for source B, got %d / %d", resB.Source.NodeCount, resB.Source.TotalNodeCount)
	}
	wantMinBytes := int64(42 * 1024 * 1024 * 1024)
	if resB.Source.TotalBytes < wantMinBytes {
		t.Fatalf("expected fallback TotalBytes >= %d (42.5 GB), got %d", wantMinBytes, resB.Source.TotalBytes)
	}
	if !strings.HasPrefix(resB.Source.ExpireAt, "2027-06-15") {
		t.Fatalf("expected fallback ExpireAt 2027-06-15..., got %q", resB.Source.ExpireAt)
	}

	nodesB, err := h.mgr.ListNodes(ctx, subscription.SubscriptionNodeFilter{SourceIDs: []string{srcB.ID}})
	if err != nil {
		t.Fatalf("ListNodes B: %v", err)
	}
	if len(nodesB) != 2 {
		t.Fatalf("expected 2 in-pool nodes for source B (notice nodes hidden), got %d", len(nodesB))
	}
	for _, n := range nodesB {
		switch n.Server {
		case "jp2.example.com":
			if n.Multiplier != "2x" {
				t.Fatalf("expected 2x for jp2, got %q", n.Multiplier)
			}
		case "us2.example.com":
			if n.Multiplier != "" {
				t.Fatalf("expected blank multiplier for 1x node us2, got %q", n.Multiplier)
			}
		}
	}

	mu.Lock()
	defer mu.Unlock()
	if len(gotUAs) != 2 {
		t.Fatalf("expected 2 fetches, got %d", len(gotUAs))
	}
	for i, ua := range gotUAs {
		if ua != subscription.DefaultAutoSubscriptionUserAgent {
			t.Fatalf("fetch #%d expected Auto-UA %q, got %q", i, subscription.DefaultAutoSubscriptionUserAgent, ua)
		}
	}
}

func TestBlock45_AssemblyBlocks_OptInExternal_Manual_DetourDep_RegionAuto_QuotaControls(t *testing.T) {
	h := newSubHarness(t)
	ctx := context.Background()

	// Seed self-hosted nodes (2 JP + 1 fixed jump HK + 1 residential SOCKS using fixed jump + 1 residential SOCKS using __relay_group__)
	mkNodeSecret := func(sec string) string {
		m, err := h.v.Store(ctx, vault.ScopeNode, "Node Sec", vault.KindNodeSecret, vault.SecretPayload{Secret: sec})
		if err != nil {
			t.Fatalf("vault.Store node secret: %v", err)
		}
		return m.Ref
	}

	jpSelf1, err := h.mgr.SaveNode(ctx, subscription.ProxyNode{
		Name:       "JP-Self-01",
		SourceType: "self_hosted",
		HostID:     "h-jp-1",
		Protocol:   "vless",
		Server:     "198.51.100.11",
		Port:       443,
		ConfigJSON: `{"security":"reality","sni":"www.apple.com","pbk":"AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA","shortId":"aa11"}`,
		SecretRef:  mkNodeSecret(`{"uuid":"11111111-1111-4111-8111-111111111111"}`),
		Tier:       "quality",
		IsPrimary:  true,
		Region:     "JP",
	})
	if err != nil {
		t.Fatalf("SaveNode jpSelf1: %v", err)
	}
	jpSelf1, err = h.mgr.UpdateNodeTier(ctx, jpSelf1.ID, "strict", true)
	if err != nil {
		t.Fatalf("UpdateNodeTier strict: %v", err)
	}

	jpSelf2, err := h.mgr.SaveNode(ctx, subscription.ProxyNode{
		Name:       "JP-Self-02",
		SourceType: "self_hosted",
		HostID:     "h-jp-2",
		Protocol:   "anytls",
		Server:     "198.51.100.12",
		Port:       8443,
		ConfigJSON: `{"sni":"www.apple.com"}`,
		SecretRef:  mkNodeSecret(`{"password":"anytls-pass-2"}`),
		Tier:       "quality",
		IsPrimary:  true,
		Region:     "JP",
	})
	if err != nil {
		t.Fatalf("SaveNode jpSelf2: %v", err)
	}

	hkJump, err := h.mgr.SaveNode(ctx, subscription.ProxyNode{
		Name:       "HK-Jump-01",
		SourceType: "self_hosted",
		HostID:     "h-hk-1",
		Protocol:   "trojan",
		Server:     "198.51.100.21",
		Port:       443,
		ConfigJSON: `{"sni":"hk.example.com"}`,
		SecretRef:  mkNodeSecret(`{"password":"hk-jump-pass"}`),
		Tier:       "proxy",
		IsPrimary:  true,
		Region:     "HK",
	})
	if err != nil {
		t.Fatalf("SaveNode hkJump: %v", err)
	}

	usResFixed, err := h.mgr.SaveNode(ctx, subscription.ProxyNode{
		Name:         "US-Res-Fixed",
		SourceType:   "manual",
		Protocol:     "socks",
		Server:       "198.51.100.90",
		Port:         1080,
		SecretRef:    mkNodeSecret(`{"username":"u1","password":"p1"}`),
		DetourNodeID: hkJump.ID,
		Tier:         "quality",
		Region:       "US",
	})
	if err != nil {
		t.Fatalf("SaveNode usResFixed: %v", err)
	}

	// Seed two external airport sources via mock server
	subSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/a":
			w.Header().Set("Subscription-Userinfo", "upload=1000; download=2000; total=100000; expire=1900000000")
			_, _ = w.Write([]byte(`proxies:
  - { name: "SG-AirportA-1", type: trojan, server: sga1.example.com, port: 443, password: p1 }
  - { name: "SG-AirportA-2", type: trojan, server: sga2.example.com, port: 443, password: p2 }
`))
		case "/b":
			// Tighter quota (90% used)
			w.Header().Set("Subscription-Userinfo", "upload=40000; download=50000; total=100000; expire=1800000000")
			_, _ = w.Write([]byte(`proxies:
  - { name: "HK-AirportB-1", type: trojan, server: hkb1.example.com, port: 443, password: p3 }
`))
		}
	}))
	t.Cleanup(subSrv.Close)

	srcA, err := h.mgr.SaveSource(ctx, subscription.SaveSourceInput{Name: "AirportA", URL: subSrv.URL + "/a", DefaultTier: "proxy"})
	if err != nil {
		t.Fatalf("SaveSource A: %v", err)
	}
	if _, err := h.mgr.SyncSource(ctx, srcA.ID); err != nil {
		t.Fatalf("SyncSource A: %v", err)
	}
	srcB, err := h.mgr.SaveSource(ctx, subscription.SaveSourceInput{Name: "AirportB", URL: subSrv.URL + "/b", DefaultTier: "proxy"})
	if err != nil {
		t.Fatalf("SaveSource B: %v", err)
	}
	if _, err := h.mgr.SyncSource(ctx, srcB.ID); err != nil {
		t.Fatalf("SyncSource B: %v", err)
	}

	// Case 1: Rule mode with external opt-in OFF by default -> excludes AirportA & AirportB, NO quota lines in Clash YAML!
	profSelfOnly, err := h.mgr.SaveSubscriptionProfile(ctx, subscription.SubscriptionProfile{
		Name:                   "SelfOnly Clash",
		TargetFormat:           "clash_mihomo",
		PublishMode:            "local_export",
		FileSlug:               "selfonly",
		StrictGuard:            true,
		RegionAutoGroups:       true,
		RemoteQuotaHeaderMode:  "auto",
		InjectRemoteQuotaNodes: true,
		NodeFilter: subscription.SubscriptionNodeFilter{
			SelectionMode: "rule",
		},
	})
	if err != nil {
		t.Fatalf("SaveSubscriptionProfile selfOnly: %v", err)
	}
	prevSelf, err := h.mgr.PreviewCompile(ctx, profSelfOnly.ID)
	if err != nil {
		t.Fatalf("PreviewCompile selfOnly: %v", err)
	}
	if !prevSelf.OK {
		t.Fatalf("expected selfOnly preview OK, errors=%v gates=%v", prevSelf.Errors, prevSelf.Gates)
	}
	parseClashGroupNames := func(yamlStr string) (map[string][]string, map[string]bool) {
		var doc struct {
			Proxies []struct {
				Name string `yaml:"name"`
			} `yaml:"proxies"`
			Groups []struct {
				Name    string   `yaml:"name"`
				Type    string   `yaml:"type"`
				Proxies []string `yaml:"proxies"`
			} `yaml:"proxy-groups"`
		}
		if err := yaml.Unmarshal([]byte(yamlStr), &doc); err != nil {
			t.Fatalf("yaml.Unmarshal clash preview: %v", err)
		}
		groups := map[string][]string{}
		for _, g := range doc.Groups {
			groups[g.Name] = g.Proxies
		}
		proxies := map[string]bool{}
		for _, p := range doc.Proxies {
			proxies[p.Name] = true
		}
		return groups, proxies
	}

	selfGroups, selfProxies := parseClashGroupNames(prevSelf.RedactedPreview)
	if selfProxies["SG-AirportA-1"] || selfProxies["HK-AirportB-1"] {
		t.Fatalf("external subscription nodes leaked into rule-mode profile without opt-in: %v", selfProxies)
	}
	for name := range selfProxies {
		if strings.Contains(name, "📊") {
			t.Fatalf("pure self-hosted profile must NOT inject remote quota status lines: %q", name)
		}
	}
	if _, ok := selfGroups["🇯🇵 日本自动"]; !ok {
		t.Fatalf("expected 🇯🇵 日本自动 urltest group for 2 JP self-hosted nodes; groups=%v", selfGroups)
	}
	for _, member := range selfGroups["Strict"] {
		if member == "🇯🇵 日本自动" {
			t.Fatalf("Strict group must NEVER include region auto group")
		}
	}

	// Case 2: Rule mode with explicit SourceIDs=[srcA.ID] -> includes AirportA ONLY, injects SG auto group + AirportA quota line ONLY
	profWithA, err := h.mgr.SaveSubscriptionProfile(ctx, subscription.SubscriptionProfile{
		Name:                   "WithAirportA Clash",
		TargetFormat:           "clash_mihomo",
		PublishMode:            "local_export",
		FileSlug:               "witha",
		StrictGuard:            true,
		RegionAutoGroups:       true,
		RemoteQuotaHeaderMode:  "auto",
		InjectRemoteQuotaNodes: true,
		NodeFilter: subscription.SubscriptionNodeFilter{
			SelectionMode: "rule",
			SourceIDs:     []string{srcA.ID},
		},
	})
	if err != nil {
		t.Fatalf("SaveSubscriptionProfile withA: %v", err)
	}
	prevA, err := h.mgr.PreviewCompile(ctx, profWithA.ID)
	if err != nil {
		t.Fatalf("PreviewCompile withA: %v", err)
	}
	aGroups, aProxies := parseClashGroupNames(prevA.RedactedPreview)
	if !aProxies["SG-AirportA-1"] || aProxies["HK-AirportB-1"] {
		t.Fatalf("expected ONLY AirportA nodes in compiled Clash YAML: %v", aProxies)
	}
	if _, ok := aGroups["🇸🇬 新加坡自动"]; !ok {
		t.Fatalf("expected 🇸🇬 新加坡自动 urltest group: %v", aGroups)
	}
	foundQuotaA := false
	for name := range aProxies {
		if strings.Contains(name, "📊 AirportA") {
			foundQuotaA = true
		}
		if strings.Contains(name, "AirportB") {
			t.Fatalf("unexpected AirportB quota/node line: %q", name)
		}
	}
	if !foundQuotaA {
		t.Fatalf("expected AirportA remote quota status line in proxies: %v", aProxies)
	}
	if len(aGroups["Proxy"]) > 0 && strings.Contains(aGroups["Proxy"][0], "📊") {
		t.Fatalf("quota pseudo-node must not occupy Proxy[0] default slot: %v", aGroups["Proxy"])
	}

	// Case 3: Manual mode picking ONLY usResFixed -> auto-pulls hkJump fixed detour dependency!
	profManual, err := h.mgr.SaveSubscriptionProfile(ctx, subscription.SubscriptionProfile{
		Name:             "Manual Detour Dep",
		TargetFormat:     "singbox_mobile",
		PublishMode:      "local_export",
		FileSlug:         "manualdep",
		StrictGuard:      false,
		RegionAutoGroups: true,
		NodeFilter: subscription.SubscriptionNodeFilter{
			SelectionMode:  "manual",
			IncludeNodeIDs: []string{jpSelf1.ID, jpSelf2.ID, usResFixed.ID},
		},
	})
	if err != nil {
		t.Fatalf("SaveSubscriptionProfile manual: %v", err)
	}
	prevManual, err := h.mgr.PreviewCompile(ctx, profManual.ID)
	if err != nil {
		t.Fatalf("PreviewCompile manual: %v", err)
	}
	if !prevManual.OK {
		t.Fatalf("expected manual preview OK, gates=%v", prevManual.Gates)
	}
	if !strings.Contains(prevManual.RedactedPreview, "HK-Jump-01") {
		t.Fatalf("expected fixed detourNodeId dependency HK-Jump-01 auto-pulled into sing-box JSON:\n%s", prevManual.RedactedPreview)
	}
	if !strings.Contains(prevManual.RedactedPreview, "🇯🇵 日本自动") {
		t.Fatalf("expected 🇯🇵 日本自动 urltest outbound in sing-box JSON:\n%s", prevManual.RedactedPreview)
	}

	// Case 4: ComputeSubscriptionUserInfoHeader modes (off / tightest / specific sourceId / pure self-hosted)
	allNodes, _ := h.mgr.ListNodes(ctx, subscription.SubscriptionNodeFilter{})
	allSources, _ := h.mgr.ListSources(ctx)

	if hdr := subscription.ComputeSubscriptionUserInfoHeader("auto", []subscription.ProxyNode{jpSelf1}, allSources); hdr != "" {
		t.Fatalf("pure self-hosted nodes must yield empty Subscription-Userinfo, got %q", hdr)
	}
	if hdr := subscription.ComputeSubscriptionUserInfoHeader("off", allNodes, allSources); hdr != "" {
		t.Fatalf("mode=off must yield empty Subscription-Userinfo, got %q", hdr)
	}
	if hdr := subscription.ComputeSubscriptionUserInfoHeader("tightest", allNodes, allSources); !strings.Contains(hdr, "download=50000") {
		t.Fatalf("mode=tightest should select AirportB (download=50000), got %q", hdr)
	}
	if hdr := subscription.ComputeSubscriptionUserInfoHeader(srcA.ID, allNodes, allSources); !strings.Contains(hdr, "download=2000") {
		t.Fatalf("mode=%s should select AirportA (download=2000), got %q", srcA.ID, hdr)
	}
}

func TestBlock45_CloudflareWorker_Lifecycle_UADispatch_Rotate_Revoke_NoLeak(t *testing.T) {
	h := newSubHarness(t)
	ctx := context.Background()

	const (
		cfSecretToken = "cf_live_super_secret_token_987654321"
		cfAccountID   = "acct_cf_test_001"
		workerSlug    = "routehelm-sub-test"
	)

	// Store Cloudflare connector token in Vault under vault://connector/cloudflare
	_, err := h.v.StoreWithRef(ctx, "vault://connector/cloudflare", "Cloudflare Connector", vault.KindConnectorSecret, "", vault.SecretPayload{
		Secret: cfSecretToken,
	})
	if err != nil {
		t.Fatalf("StoreWithRef cloudflare: %v", err)
	}

	// Seed 1 strict self-hosted node + 1 external airport source
	secMeta, err := h.v.Store(ctx, vault.ScopeNode, "Strict Node", vault.KindNodeSecret, vault.SecretPayload{
		Secret: `{"uuid":"22222222-2222-4222-8222-222222222222"}`,
	})
	if err != nil {
		t.Fatalf("vault.Store node: %v", err)
	}
	selfNode, err := h.mgr.SaveNode(ctx, subscription.ProxyNode{
		Name:       "JP-CF-Strict",
		SourceType: "self_hosted",
		HostID:     "h-cf-1",
		Protocol:   "vless",
		Server:     "198.51.100.55",
		Port:       443,
		ConfigJSON: `{"security":"reality","sni":"www.apple.com","pbk":"AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA","shortId":"cf01"}`,
		SecretRef:  secMeta.Ref,
		Tier:       "quality",
		IsPrimary:  true,
		Region:     "JP",
	})
	if err != nil {
		t.Fatalf("SaveNode: %v", err)
	}
	if _, err := h.mgr.UpdateNodeTier(ctx, selfNode.ID, "strict", true); err != nil {
		t.Fatalf("UpdateNodeTier: %v", err)
	}

	extSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Subscription-Userinfo", "upload=500; download=1500; total=50000; expire=1900000000")
		_, _ = w.Write([]byte("proxies:\n  - { name: \"SG-Ext-1\", type: trojan, server: sgext.example.com, port: 443, password: extp }\n"))
	}))
	t.Cleanup(extSrv.Close)

	src, err := h.mgr.SaveSource(ctx, subscription.SaveSourceInput{Name: "ExtCF", URL: extSrv.URL, DefaultTier: "proxy"})
	if err != nil {
		t.Fatalf("SaveSource: %v", err)
	}
	if _, err := h.mgr.SyncSource(ctx, src.ID); err != nil {
		t.Fatalf("SyncSource: %v", err)
	}

	// Build mock Cloudflare REST API + live edge Worker simulator
	type deployedWorker struct {
		rawScript     string
		tokenHash     string
		payloadSB     string
		payloadClash  string
		payloadURI    string
		subUserInfo   string
	}
	var (
		cfMu      sync.Mutex
		deployed  *deployedWorker
		uploadCnt int
		deleteCnt int
	)

	extractJSConst := func(script, name string) string {
		re := regexp.MustCompile(`const ` + regexp.QuoteMeta(name) + ` = (".*?");`)
		m := re.FindStringSubmatch(script)
		if len(m) < 2 {
			return ""
		}
		var out string
		_ = json.Unmarshal([]byte(m[1]), &out)
		return out
	}

	var cfSrv *httptest.Server
	cfSrv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// 1. Live edge Worker route /s/<token>
		if strings.HasPrefix(r.URL.Path, "/s/") {
			w.Header().Set("Cache-Control", "no-store")
			w.Header().Set("X-Robots-Tag", "noindex, nofollow")

			cfMu.Lock()
			dw := deployed
			cfMu.Unlock()
			if dw == nil {
				http.NotFound(w, r)
				return
			}
			rawTok := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/s/"), "/")
			if rawTok == "" || strings.Contains(rawTok, "/") {
				http.NotFound(w, r)
				return
			}
			sum := sha256.Sum256([]byte(rawTok))
			if hex.EncodeToString(sum[:]) != dw.tokenHash {
				http.NotFound(w, r)
				return
			}

			qFmt := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("format")))
			ua := strings.ToLower(r.Header.Get("User-Agent"))
			chosen := "uri"
			switch qFmt {
			case "clash", "mihomo", "yaml":
				chosen = "clash"
			case "singbox", "sing-box", "json":
				chosen = "singbox"
			case "uri", "base64", "shadowrocket":
				chosen = "uri"
			default:
				if strings.Contains(ua, "clash") || strings.Contains(ua, "mihomo") || strings.Contains(ua, "verge") || strings.Contains(ua, "stash") {
					chosen = "clash"
				} else if strings.Contains(ua, "sing-box") || strings.Contains(ua, "sfa") || strings.Contains(ua, "sfi") || strings.Contains(ua, "sfm") || strings.Contains(ua, "sfw") {
					chosen = "singbox"
				}
			}
			switch chosen {
			case "clash":
				w.Header().Set("Content-Type", "text/yaml; charset=utf-8")
				w.Header().Set("profile-update-interval", "24")
				if dw.subUserInfo != "" {
					w.Header().Set("Subscription-Userinfo", dw.subUserInfo)
				}
				_, _ = io.WriteString(w, dw.payloadClash)
			case "singbox":
				w.Header().Set("Content-Type", "application/json; charset=utf-8")
				_, _ = io.WriteString(w, dw.payloadSB)
			default:
				w.Header().Set("Content-Type", "text/plain; charset=utf-8")
				w.Header().Set("profile-update-interval", "24")
				if dw.subUserInfo != "" {
					w.Header().Set("Subscription-Userinfo", dw.subUserInfo)
				}
				_, _ = io.WriteString(w, dw.payloadURI)
			}
			return
		}

		// 2. Cloudflare v4 API routes (strict Bearer check)
		if r.Header.Get("Authorization") != "Bearer "+cfSecretToken {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"success":false,"errors":[{"message":"unauthorized"}]}`))
			return
		}
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/client/v4/accounts":
			_, _ = fmt.Fprintf(w, `{"success":true,"result":[{"id":%q}]}`, cfAccountID)
		case r.Method == http.MethodPut && r.URL.Path == fmt.Sprintf("/client/v4/accounts/%s/workers/scripts/%s", cfAccountID, workerSlug):
			mr, err := r.MultipartReader()
			if err != nil {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			var scriptStr string
			for {
				p, err := mr.NextPart()
				if err == io.EOF {
					break
				}
				if err != nil {
					w.WriteHeader(http.StatusBadRequest)
					return
				}
				b, _ := io.ReadAll(p)
				if p.FormName() == "worker.mjs" {
					scriptStr = string(b)
				}
			}
			cfMu.Lock()
			uploadCnt++
			deployed = &deployedWorker{
				rawScript:    scriptStr,
				tokenHash:    extractJSConst(scriptStr, "EXPECTED_TOKEN_HASH"),
				payloadSB:    extractJSConst(scriptStr, "PAYLOAD_SINGBOX"),
				payloadClash: extractJSConst(scriptStr, "PAYLOAD_CLASH"),
				payloadURI:   extractJSConst(scriptStr, "PAYLOAD_URI"),
				subUserInfo:  extractJSConst(scriptStr, "SUBSCRIPTION_USERINFO"),
			}
			cfMu.Unlock()
			_, _ = w.Write([]byte(`{"success":true,"result":{"id":"ok"}}`))
		case r.Method == http.MethodPost && r.URL.Path == fmt.Sprintf("/client/v4/accounts/%s/workers/scripts/%s/subdomain", cfAccountID, workerSlug):
			_, _ = w.Write([]byte(`{"success":true,"result":{"enabled":true}}`))
		case r.Method == http.MethodGet && r.URL.Path == fmt.Sprintf("/client/v4/accounts/%s/workers/subdomain", cfAccountID):
			_, _ = fmt.Fprintf(w, `{"success":true,"result":{"subdomain":"testsub","workerUrl":%q}}`, cfSrv.URL)
		case r.Method == http.MethodDelete && r.URL.Path == fmt.Sprintf("/client/v4/accounts/%s/workers/scripts/%s", cfAccountID, workerSlug):
			cfMu.Lock()
			deleteCnt++
			deployed = nil
			cfMu.Unlock()
			_, _ = w.Write([]byte(`{"success":true}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(cfSrv.Close)

	h.mgr.SetCloudflareDeps(subscription.CloudflarePublishDeps{
		APIBaseURL: cfSrv.URL + "/client/v4",
	})

	prof, err := h.mgr.SaveSubscriptionProfile(ctx, subscription.SubscriptionProfile{
		Name:                   "Unified CF Sub",
		TargetFormat:           "singbox_mobile",
		PublishMode:            "cloudflare_worker",
		CloudflareConnectorID:  "cloudflare",
		CloudflareWorkerName:   workerSlug,
		FileSlug:               "unified",
		StrictGuard:            true,
		RegionAutoGroups:       true,
		RemoteQuotaHeaderMode:  "auto",
		InjectRemoteQuotaNodes: true,
		NodeFilter: subscription.SubscriptionNodeFilter{
			SelectionMode: "rule",
			SourceIDs:     []string{src.ID},
		},
	})
	if err != nil {
		t.Fatalf("SaveSubscriptionProfile: %v", err)
	}

	// 1. Publish to Cloudflare Worker
	pubRes, err := h.mgr.PublishSubscription(ctx, prof.ID)
	if err != nil {
		t.Fatalf("PublishSubscription cloudflare_worker: %v", err)
	}
	if pubRes.VerifyStatus != "verified" {
		t.Fatalf("expected verified, got %q (%s)", pubRes.VerifyStatus, pubRes.VerifyMessage)
	}
	if pubRes.Profile.PublishVersion != 1 {
		t.Fatalf("expected PublishVersion=1, got %d", pubRes.Profile.PublishVersion)
	}
	if pubRes.MaskedURL != cfSrv.URL+"/s/****" {
		t.Fatalf("unexpected maskedUrl %q", pubRes.MaskedURL)
	}

	// 2. Reveal single URL and verify zero secret leak in PublishResult & Worker JS
	rev1, err := h.mgr.RevealPublishURL(ctx, prof.ID)
	if err != nil {
		t.Fatalf("RevealPublishURL: %v", err)
	}
	if !strings.HasPrefix(rev1.SubscribeURL, cfSrv.URL+"/s/") || strings.HasSuffix(rev1.SubscribeURL, ".json") {
		t.Fatalf("expected single URL <base>/s/<token>, got %q", rev1.SubscribeURL)
	}
	if rev1.SingboxImportURL == "" || rev1.ClashImportURL == "" {
		t.Fatalf("expected both SingboxImportURL and ClashImportURL on cloudflare_worker")
	}
	tok1 := strings.TrimPrefix(rev1.SubscribeURL, cfSrv.URL+"/s/")

	pubJSON, _ := json.Marshal(pubRes)
	if strings.Contains(string(pubJSON), tok1) || strings.Contains(string(pubJSON), cfSecretToken) {
		t.Fatalf("SECRET LEAK in PublishResult JSON!")
	}
	cfMu.Lock()
	if strings.Contains(deployed.rawScript, tok1) || strings.Contains(deployed.rawScript, cfSecretToken) {
		cfMu.Unlock()
		t.Fatalf("SECRET LEAK: raw publish token or CF API token found in uploaded Worker JS!")
	}
	cfMu.Unlock()

	// 3. Test UA-adaptive & ?format= dispatch + 404 on wrong token
	fetch := func(targetURL, ua string) (*http.Response, string) {
		req, _ := http.NewRequest(http.MethodGet, targetURL, nil)
		if ua != "" {
			req.Header.Set("User-Agent", ua)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatalf("GET %s: %v", targetURL, err)
		}
		b, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		return resp, string(b)
	}

	// Clash UA -> Clash YAML + Subscription-Userinfo + profile-update-interval: 24 + security headers
	rClash, bClash := fetch(rev1.SubscribeURL, "clash-verge/v2.0.0")
	var parsedClash struct {
		Proxies []struct {
			Name string `yaml:"name"`
		} `yaml:"proxies"`
	}
	if rClash.StatusCode != 200 || yaml.Unmarshal([]byte(bClash), &parsedClash) != nil || len(parsedClash.Proxies) == 0 {
		t.Fatalf("Clash UA dispatch failed: status=%d body=%s", rClash.StatusCode, bClash)
	}
	hasExtQuota := false
	for _, p := range parsedClash.Proxies {
		if strings.Contains(p.Name, "📊 ExtCF") {
			hasExtQuota = true
		}
	}
	if !hasExtQuota {
		t.Fatalf("expected 📊 ExtCF status line in Clash YAML proxies: %+v", parsedClash.Proxies)
	}
	if rClash.Header.Get("profile-update-interval") != "24" || !strings.Contains(rClash.Header.Get("Subscription-Userinfo"), "total=50000") {
		t.Fatalf("missing Clash headers: interval=%q userinfo=%q", rClash.Header.Get("profile-update-interval"), rClash.Header.Get("Subscription-Userinfo"))
	}
	if rClash.Header.Get("Cache-Control") != "no-store" || rClash.Header.Get("X-Robots-Tag") != "noindex, nofollow" {
		t.Fatalf("missing security headers on Clash response")
	}

	// sing-box UA -> sing-box JSON
	rSB, bSB := fetch(rev1.SubscribeURL, "SFA/1.14.0")
	var sbDoc map[string]any
	if rSB.StatusCode != 200 || json.Unmarshal([]byte(bSB), &sbDoc) != nil || sbDoc["outbounds"] == nil {
		t.Fatalf("sing-box UA dispatch failed: status=%d", rSB.StatusCode)
	}

	// Shadowrocket UA -> Base64 URI list + Subscription-Userinfo
	rSR, bSR := fetch(rev1.SubscribeURL, "Shadowrocket/2.2.50")
	decodedURI, decErr := base64.StdEncoding.DecodeString(strings.TrimSpace(bSR))
	if rSR.StatusCode != 200 || decErr != nil || !strings.Contains(string(decodedURI), "vless://") {
		t.Fatalf("Shadowrocket UA dispatch failed: status=%d err=%v decoded=%q", rSR.StatusCode, decErr, string(decodedURI))
	}
	if !strings.Contains(rSR.Header.Get("Subscription-Userinfo"), "total=50000") {
		t.Fatalf("expected Subscription-Userinfo on URI response")
	}

	// Explicit ?format=clash overrides generic UA
	rQClash, bQClash := fetch(rev1.SubscribeURL+"?format=clash", "curl/8.0")
	if rQClash.StatusCode != 200 || !strings.Contains(bQClash, "proxy-groups:") {
		t.Fatalf("?format=clash override failed")
	}

	// Wrong token -> 404
	rBad, _ := fetch(cfSrv.URL+"/s/invalid_token_00000000000000000000", "clash-verge/v2.0.0")
	if rBad.StatusCode != http.StatusNotFound {
		t.Fatalf("expected 404 on wrong token, got %d", rBad.StatusCode)
	}

	// 4. RotatePublishToken -> increments PublishVersion to 2, new URL works, old URL 404s immediately!
	rotRes, err := h.mgr.RotatePublishToken(ctx, prof.ID)
	if err != nil {
		t.Fatalf("RotatePublishToken: %v", err)
	}
	if rotRes.Profile.PublishVersion != 2 {
		t.Fatalf("expected PublishVersion=2 after rotate, got %d", rotRes.Profile.PublishVersion)
	}
	rev2, err := h.mgr.RevealPublishURL(ctx, prof.ID)
	if err != nil {
		t.Fatalf("RevealPublishURL after rotate: %v", err)
	}
	if rev2.SubscribeURL == rev1.SubscribeURL {
		t.Fatalf("expected new subscribe URL after rotate")
	}
	rOld, _ := fetch(rev1.SubscribeURL, "sing-box/1.14.0")
	if rOld.StatusCode != http.StatusNotFound {
		t.Fatalf("expected old URL to 404 immediately after rotate, got %d", rOld.StatusCode)
	}
	rNew, _ := fetch(rev2.SubscribeURL, "sing-box/1.14.0")
	if rNew.StatusCode != http.StatusOK {
		t.Fatalf("expected new URL to return 200 after rotate, got %d", rNew.StatusCode)
	}

	// 5. RevokeSubscription -> deletes Worker, new URL now 404s!
	if _, err := h.mgr.RevokeSubscription(ctx, prof.ID); err != nil {
		t.Fatalf("RevokeSubscription: %v", err)
	}
	rRevoked, _ := fetch(rev2.SubscribeURL, "sing-box/1.14.0")
	if rRevoked.StatusCode != http.StatusNotFound {
		t.Fatalf("expected 404 after RevokeSubscription, got %d", rRevoked.StatusCode)
	}
	cfMu.Lock()
	if uploadCnt != 2 || deleteCnt != 1 {
		t.Fatalf("expected 2 worker uploads and 1 delete, got uploads=%d deletes=%d", uploadCnt, deleteCnt)
	}
	cfMu.Unlock()
}
