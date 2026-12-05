package subscription_test

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net"
	"strconv"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"

	"routehelm/internal/store"
	"routehelm/internal/subscription"
	"routehelm/internal/vault"
)

func TestV4_ResidentialHTTPSOCKS_RelayGroup_And_ExitRelayGuard(t *testing.T) {
	h := newSubHarness(t)
	ctx := context.Background()

	const (
		httpUser  = "ws_static_user_156"
		httpPass  = "ws_super_secret_pass_156"
		socksUser = "socks_res_user_145"
		socksPass = "socks_ultra_secret_pass_145"
	)

	// 1. Parse HTTP & SOCKS5 across URI (plain + base64), Clash YAML, and Sing-box JSON with zero secret leaks
	uriList := strings.Join([]string{
		"http://" + httpUser + ":" + httpPass + "@198.51.100.156:8080#US-Webshare-156",
		"socks5://" + socksUser + ":" + socksPass + "@198.51.100.145:1080#US-Residential-145",
		"http://ws_session_b:" + httpPass + "@198.51.100.156:8080#US-Webshare-SessionB",
	}, "\n")
	b64URI := base64.StdEncoding.EncodeToString([]byte(uriList))
	parsedURI, fmtURI, _, err := subscription.ParseSubscriptionPayload([]byte(b64URI))
	if err != nil || fmtURI != "uri_base64" || len(parsedURI) != 3 {
		t.Fatalf("ParseSubscriptionPayload(http/socks5 b64): fmt=%q len=%d err=%v", fmtURI, len(parsedURI), err)
	}
	if parsedURI[0].Protocol != "http" || parsedURI[1].Protocol != "socks" {
		t.Fatalf("expected http and normalized socks protocols, got %q and %q", parsedURI[0].Protocol, parsedURI[1].Protocol)
	}
	if parsedURI[0].StableFingerprint == parsedURI[2].StableFingerprint {
		t.Fatalf("sticky-session residential accounts on same ip:port must have distinct fingerprints")
	}
	for _, pn := range parsedURI {
		pubJSON, _ := json.Marshal(pn.PublicConfig)
		for _, sec := range []string{httpUser, httpPass, socksUser, socksPass, "ws_session_b"} {
			if strings.Contains(string(pubJSON), sec) || strings.Contains(pn.StableFingerprint, sec) {
				t.Fatalf("residential credential %q leaked into PublicConfig/fingerprint: %s", sec, string(pubJSON))
			}
		}
	}

	clashYAML := `
proxies:
  - name: "Clash-HTTP-Res"
    type: http
    server: 198.51.100.201
    port: 8000
    username: ` + httpUser + `
    password: ` + httpPass + `
  - name: "Clash-SOCKS5-Res"
    type: socks5
    server: 198.51.100.202
    port: 1080
    username: ` + socksUser + `
    password: ` + socksPass + `
`
	parsedClash, fmtClash, _, err := subscription.ParseSubscriptionPayload([]byte(clashYAML))
	if err != nil || fmtClash != "clash_yaml" || len(parsedClash) != 2 {
		t.Fatalf("ParseSubscriptionPayload(clash http/socks5): fmt=%q len=%d err=%v", fmtClash, len(parsedClash), err)
	}
	if parsedClash[0].Protocol != "http" || parsedClash[1].Protocol != "socks" {
		t.Fatalf("unexpected Clash residential protocols: %+v", parsedClash)
	}

	sbJSON := `{"outbounds":[
		{"type":"http","tag":"SB-HTTP","server":"198.51.100.210","server_port":8080,"username":"` + httpUser + `","password":"` + httpPass + `"},
		{"type":"socks","tag":"SB-SOCKS","server":"198.51.100.211","server_port":1080,"version":"5","username":"` + socksUser + `","password":"` + socksPass + `"}
	]}`
	parsedSB, fmtSB, _, err := subscription.ParseSubscriptionPayload([]byte(sbJSON))
	if err != nil || fmtSB != "singbox_json" || len(parsedSB) != 2 {
		t.Fatalf("ParseSubscriptionPayload(singbox http/socks): fmt=%q len=%d err=%v", fmtSB, len(parsedSB), err)
	}

	// Verify random HTML page with http:// link is still rejected cleanly
	if _, _, _, err := subscription.ParseSubscriptionPayload([]byte(`<html><body><a href="http://example.com/login">Login</a></body></html>`)); err == nil {
		t.Fatalf("expected HTML payload without host:port proxy URI to be rejected")
	}

	// 2. ImportNodesFromText auto-defaults http/socks to DetourRelayGroupSentinel ("__relay_group__")
	imp, err := h.mgr.ImportNodesFromText(ctx, subscription.ImportNodesInput{
		RawText: strings.Join([]string{
			"http://" + httpUser + ":" + httpPass + "@198.51.100.156:8080#US-Res-156",
			"socks5://" + socksUser + ":" + socksPass + "@198.51.100.145:1080#US-Res-145",
		}, "\n"),
		DefaultTier: "proxy",
	})
	if err != nil || imp.ImportedCount != 2 {
		t.Fatalf("ImportNodesFromText residential: %+v err=%v", imp, err)
	}
	httpNode := imp.Nodes[0]
	socksNode := imp.Nodes[1]
	if httpNode.DetourNodeID != subscription.DetourRelayGroupSentinel || socksNode.DetourNodeID != subscription.DetourRelayGroupSentinel {
		t.Fatalf("expected imported http/socks nodes to auto-default detourNodeId=%q, got %q and %q",
			subscription.DetourRelayGroupSentinel, httpNode.DetourNodeID, socksNode.DetourNodeID)
	}

	// 3. SaveNode MUST block clearing detourNodeId ("none" / "") on active http/socks nodes (exit_relay_guard)
	badDirect := httpNode
	badDirect.DetourNodeID = "none"
	if _, err := h.mgr.SaveNode(ctx, badDirect); !errors.Is(err, subscription.ErrExitRelayGuard) || !errors.Is(err, subscription.ErrInvalidInput) {
		t.Fatalf("expected SaveNode(http, detour=none) blocked by ErrExitRelayGuard + ErrInvalidInput, got %v", err)
	}
	// Normalization of "中转" -> "__relay_group__"
	normCheck := socksNode
	normCheck.DetourNodeID = "中转"
	normSaved, err := h.mgr.SaveNode(ctx, normCheck)
	if err != nil || normSaved.DetourNodeID != subscription.DetourRelayGroupSentinel {
		t.Fatalf("expected DetourNodeID '中转' normalized to %q, got %q (err=%v)", subscription.DetourRelayGroupSentinel, normSaved.DetourNodeID, err)
	}

	// 4. Compile MUST fail exit_relay_guard when 0 encrypted direct-dialing relay nodes exist!
	if _, err := h.mgr.UpdateNodeTier(ctx, httpNode.ID, "strict", true); err != nil {
		t.Fatalf("promote httpNode to strict: %v", err)
	}
	mobProf, err := h.mgr.SaveSubscriptionProfile(ctx, subscription.SubscriptionProfile{
		Name:             "Mobile Residential",
		TargetFormat:     "singbox_mobile",
		RoutingProfileID: subscription.OfficialRoutingProfileID,
		StrictGuard:      true,
		PublishMode:      "local_export",
		FileSlug:         "mob-res",
	})
	if err != nil {
		t.Fatalf("SaveSubscriptionProfile: %v", err)
	}
	prevNoRelay, err := h.mgr.PreviewCompile(ctx, mobProf.ID)
	if err != nil {
		t.Fatalf("PreviewCompile(no relay): %v", err)
	}
	if prevNoRelay.OK {
		t.Fatalf("expected compile to fail exit_relay_guard when 0 encrypted relay nodes exist")
	}

	// 5. Add 2 encrypted direct transit nodes + 1 chained node; verify ONLY the 2 direct encrypted nodes enter "中转"
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen local tcp: %v", err)
	}
	defer ln.Close()
	go func() {
		for {
			c, aerr := ln.Accept()
			if aerr != nil {
				return
			}
			_ = c.Close()
		}
	}()
	_, portStr, _ := net.SplitHostPort(ln.Addr().String())
	localPort, _ := strconv.Atoi(portStr)

	selfNodes, err := h.mgr.UpsertSelfHostedNodes(ctx, "jp-tokyo-01", []subscription.SelfHostedNodeSpec{
		{
			Name:          "JP-Softbank-Relay",
			Protocol:      "anytls",
			Server:        "127.0.0.1",
			Port:          localPort,
			Password:      "relay-secret-sb-111",
			RealityServer: "www.apple.com",
			IsPrimary:     true,
			Region:        "JP",
			Tier:          "proxy",
		},
		{
			Name:             "JP-IIJ-Relay",
			Protocol:         "vless",
			Server:           "127.0.0.1",
			Port:             localPort,
			UUID:             "22222222-3333-4444-8555-666666666666",
			RealityServer:    "www.apple.com",
			RealityPublicKey: "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA",
			RealityShortID:   "ab12",
			Region:           "JP",
			Tier:             "download",
		},
	})
	if err != nil || len(selfNodes) != 2 {
		t.Fatalf("UpsertSelfHostedNodes relays: %v", err)
	}
	// Also add an encrypted node that ALREADY has a detour (must NOT enter "中转" to prevent multi-hop cycles!)
	chainedSec, _ := h.v.Store(ctx, vault.ScopeNode, "chained", vault.KindNodeSecret, vault.SecretPayload{Secret: `{"password":"chained-pw-999"}`})
	chainedNode, err := h.mgr.SaveNode(ctx, subscription.ProxyNode{
		Name:         "SG-Chained-Trojan",
		SourceType:   "manual",
		Protocol:     "trojan",
		Server:       "sg-chain.example.net",
		Port:         443,
		SecretRef:    chainedSec.Ref,
		DetourNodeID: selfNodes[0].ID,
		Tier:         "quality",
		Status:       "active",
	})
	if err != nil {
		t.Fatalf("SaveNode chained: %v", err)
	}

	// 6. Compile Sing-box Desktop, Sing-box Mobile, Clash Mihomo, Sidecar, and URI list!
	// Customize routing profile with a custom "流媒体" group, pinned relay default, and L1 process_name rule
	rps, err := h.mgr.ListRoutingProfiles(ctx)
	if err != nil || len(rps) == 0 {
		t.Fatalf("ListRoutingProfiles: %v", err)
	}
	rp := rps[0] // rp_official_tiered with V4 defaults
	for i := range rp.PolicyGroups {
		if rp.PolicyGroups[i].Role == "relay" {
			rp.PolicyGroups[i].DefaultNodeID = selfNodes[1].ID // pin JP-IIJ-Relay as default in "中转"
		}
		if rp.PolicyGroups[i].Role == "quality" {
			rp.PolicyGroups[i].DefaultNodeID = socksNode.ID
		}
	}
	rp.PolicyGroups = append(rp.PolicyGroups, subscription.PolicyGroupSpec{
		ID:            "streaming",
		Name:          "流媒体",
		NameEN:        "Streaming",
		Role:          "custom",
		DefaultNodeID: chainedNode.ID,
	})
	rp.L1CustomRules = []subscription.RoutingRule{
		{ID: "r-anydesk-proc", Enabled: true, MatchType: "process_name", Values: []string{"AnyDesk.exe"}, Slot: "direct"},
		{ID: "r-netflix", Enabled: true, MatchType: "domain_suffix", Values: []string{"netflix.com"}, Slot: "streaming"},
	}
	rp, err = h.mgr.SaveRoutingProfile(ctx, rp)
	if err != nil {
		t.Fatalf("SaveRoutingProfile V4: %v", err)
	}

	// 6a. Sing-box Mobile: must strip ALL process_name rules (L1 AnyDesk.exe + scenario ToDesk.exe/Weixin.exe/claude.exe) and pass real sing-box check!
	prevMob, err := h.mgr.PreviewCompile(ctx, mobProf.ID)
	if err != nil || !prevMob.OK {
		t.Fatalf("PreviewCompile(singbox_mobile): ok=%v err=%v errors=%v", prevMob.OK, err, prevMob.Errors)
	}
	if strings.Contains(prevMob.RedactedPreview, `"process_name"`) {
		t.Fatalf("CRITICAL: singbox_mobile leaked process_name rule:\n%s", prevMob.RedactedPreview)
	}
	for _, sec := range []string{httpUser, httpPass, socksUser, socksPass, "relay-secret-sb-111", "chained-pw-999"} {
		if strings.Contains(prevMob.RedactedPreview, sec) {
			t.Fatalf("CRITICAL: secret %q leaked into singbox_mobile preview!", sec)
		}
	}

	var mobDoc map[string]any
	if err := json.Unmarshal([]byte(prevMob.RedactedPreview), &mobDoc); err != nil {
		t.Fatalf("unmarshal mobDoc: %v", err)
	}
	outbounds := mobDoc["outbounds"].([]any)
	var relayMembers []string
	var sawGlobalMeta, sawStreamingGroup, sawHTTPDetourRelay bool
	for _, raw := range outbounds {
		ob := raw.(map[string]any)
		tag, _ := ob["tag"].(string)
		switch tag {
		case subscription.GlobalSelectorTag:
			sawGlobalMeta = ob["interrupt_exist_connections"] == true
		case "流媒体":
			sawStreamingGroup = ob["default"] == "SG-Chained-Trojan"
		case subscription.RelaySelectorTag:
			relayMembers = toStringSlice(ob["outbounds"])
			if ob["default"] != "JP-IIJ-Relay" {
				t.Fatalf("expected 中转 default == JP-IIJ-Relay, got %v", ob["default"])
			}
		case "US-Res-156":
			if ob["type"] != "http" || ob["detour"] != subscription.RelaySelectorTag || ob["username"] != "[REDACTED]" || ob["password"] != "[REDACTED]" {
				t.Fatalf("unexpected HTTP outbound in preview: %+v", ob)
			}
			sawHTTPDetourRelay = true
		case "JP-Softbank-Relay":
			if ob["domain_resolver"] != "dns_direct" {
				t.Fatalf("expected direct transit outbound to set domain_resolver=dns_direct, got %+v", ob)
			}
		}
	}
	if !sawGlobalMeta || !sawStreamingGroup || !sawHTTPDetourRelay {
		t.Fatalf("missing expected V4 outbounds: global=%v streaming=%v httpDetour=%v", sawGlobalMeta, sawStreamingGroup, sawHTTPDetourRelay)
	}
	// Verify "中转" has ONLY the 2 direct encrypted nodes (excludes US-Res-156, US-Res-145, and SG-Chained-Trojan!)
	if len(relayMembers) != 2 || strings.Join(relayMembers, ",") != "JP-IIJ-Relay,JP-Softbank-Relay" {
		t.Fatalf("unexpected 中转 members (must exclude http/socks and chained nodes): %v", relayMembers)
	}
	// Verify V4 DNS features in Sing-box (FakeIP 198.19.0.0/16, predefined NOERROR, ECS evaluate 223.5.5.0/24, inline rule-sets, CDN srs without download_detour)
	if !strings.Contains(prevMob.RedactedPreview, `"inet4_range": "198.19.0.0/16"`) ||
		!strings.Contains(prevMob.RedactedPreview, `"store_fakeip": true`) ||
		!strings.Contains(prevMob.RedactedPreview, `"rcode": "NOERROR"`) ||
		!strings.Contains(prevMob.RedactedPreview, `"client_subnet": "223.5.5.0/24"`) ||
		!strings.Contains(prevMob.RedactedPreview, `"no_drop": true`) ||
		!strings.Contains(prevMob.RedactedPreview, `"tag": "scene-remote-desktop"`) {
		t.Fatalf("missing V4 DNS/QUIC/inline-scenario constructs in Sing-box config:\n%s", prevMob.RedactedPreview)
	}

	// 6b. Sing-box Desktop: MUST preserve process_name rules (AnyDesk.exe & ToDesk.exe)!
	deskProf, err := h.mgr.SaveSubscriptionProfile(ctx, subscription.SubscriptionProfile{
		Name:             "Desktop Sing-box",
		TargetFormat:     "singbox_desktop",
		RoutingProfileID: subscription.OfficialRoutingProfileID,
		StrictGuard:      true,
		PublishMode:      "local_export",
		FileSlug:         "desk-sb",
	})
	if err != nil {
		t.Fatalf("SaveSubscriptionProfile(desktop): %v", err)
	}
	prevDesk, err := h.mgr.PreviewCompile(ctx, deskProf.ID)
	if err != nil || !prevDesk.OK {
		t.Fatalf("PreviewCompile(singbox_desktop): ok=%v err=%v errors=%v", prevDesk.OK, err, prevDesk.Errors)
	}
	if !strings.Contains(prevDesk.RedactedPreview, "AnyDesk.exe") || !strings.Contains(prevDesk.RedactedPreview, "ToDesk.exe") {
		t.Fatalf("expected singbox_desktop to keep desktop process_name rules")
	}

	// 6c. Clash Mihomo: verify http/socks5 proxies, dialer-proxy: 中转, scene-download BEFORE scene-ai, zero secret leaks
	mihomoProf, err := h.mgr.SaveSubscriptionProfile(ctx, subscription.SubscriptionProfile{
		Name:             "Clash Mihomo V4",
		TargetFormat:     "clash_mihomo",
		RoutingProfileID: subscription.OfficialRoutingProfileID,
		StrictGuard:      true,
		PublishMode:      "local_export",
		FileSlug:         "mihomo-v4",
	})
	if err != nil {
		t.Fatalf("SaveSubscriptionProfile(mihomo): %v", err)
	}
	prevMihomo, err := h.mgr.PreviewCompile(ctx, mihomoProf.ID)
	if err != nil || !prevMihomo.OK {
		t.Fatalf("PreviewCompile(clash_mihomo): ok=%v err=%v errors=%v", prevMihomo.OK, err, prevMihomo.Errors)
	}
	for _, sec := range []string{httpUser, httpPass, socksUser, socksPass} {
		if strings.Contains(prevMihomo.RedactedPreview, sec) {
			t.Fatalf("secret %q leaked into Mihomo preview", sec)
		}
	}
	idxHFWeights := strings.Index(prevMihomo.RedactedPreview, "DOMAIN-SUFFIX,hf.co,Download")
	idxHFWeb := strings.Index(prevMihomo.RedactedPreview, "DOMAIN-SUFFIX,huggingface.co,Quality")
	if idxHFWeights < 0 || idxHFWeb < 0 || idxHFWeights >= idxHFWeb {
		t.Fatalf("expected Mihomo scene-download (hf.co -> Download at %d) before scene-ai (huggingface.co -> Quality at %d)", idxHFWeights, idxHFWeb)
	}
	var mihomoDoc map[string]any
	if err := yaml.Unmarshal([]byte(prevMihomo.RedactedPreview), &mihomoDoc); err != nil {
		t.Fatalf("yaml.Unmarshal mihomo preview: %v", err)
	}
	if !strings.Contains(prevMihomo.RedactedPreview, "dialer-proxy: 中转") {
		t.Fatalf("expected dialer-proxy: 中转 in Mihomo YAML:\n%s", prevMihomo.RedactedPreview)
	}

	// 6d. Sidecar Compiler compatibility with HTTP + __relay_group__ + V4 routing
	sidecarRes, err := h.mgr.CompileForSidecar(ctx, subscription.SidecarCompileOptions{
		SourceKind:          "subscription_profile",
		ProfileID:           mobProf.ID,
		ClashAPIAddr:        "127.0.0.1:19095",
		DirectBypassIPs:     []string{"203.0.113.77"},
		DirectBypassDomains: []string{"vps.internal.example"},
	})
	if err != nil {
		t.Fatalf("CompileForSidecar with V4 + __relay_group__: %v", err)
	}
	if !strings.Contains(string(sidecarRes.ConfigJSON), `"detour": "中转"`) {
		t.Fatalf("expected Sidecar config to preserve detour: 中转")
	}

	// 7. SimulateRoute V4 checks: ToDesk.exe, todesk.com, claude.ai (with 跟随「中转」组 hopChain),
	//    huggingface.co vs cdn-lfs-us-1.hf.co, oa.newcorp.cn (ECSEvaluate on/off), and QUIC rejection!
	simToDeskProc, err := h.mgr.SimulateRoute(ctx, subscription.SimulateRouteInput{
		RoutingProfileID: subscription.OfficialRoutingProfileID,
		Target:           "ToDesk.exe",
		QueryType:        "A",
	})
	if err != nil || simToDeskProc.TargetSlot != "direct" || !simToDeskProc.MobileStrippedProcess || simToDeskProc.MatchedPresetID != "sc_remote_desktop" {
		t.Fatalf("SimulateRoute(ToDesk.exe) unexpected: %+v err=%v", simToDeskProc, err)
	}

	simToDeskQUIC, err := h.mgr.SimulateRoute(ctx, subscription.SimulateRouteInput{
		RoutingProfileID: subscription.OfficialRoutingProfileID,
		Target:           "todesk.com",
		QueryType:        "QUIC",
	})
	if err != nil || simToDeskQUIC.TargetSlot != "direct" {
		t.Fatalf("expected domestic todesk.com QUIC to stay direct, got %+v err=%v", simToDeskQUIC, err)
	}

	simClaude, err := h.mgr.SimulateRoute(ctx, subscription.SimulateRouteInput{
		RoutingProfileID: subscription.OfficialRoutingProfileID,
		Target:           "claude.ai",
		QueryType:        "A",
	})
	if err != nil || simClaude.TargetSlot != "strict" || simClaude.TargetGroupName != "Claude" {
		t.Fatalf("SimulateRoute(claude.ai): %+v err=%v", simClaude, err)
	}
	if !strings.Contains(strings.Join(simClaude.HopChain, " -> "), "跟随「中转」组 (JP-IIJ-Relay)") {
		t.Fatalf("expected HopChain to include 跟随「中转」组 (JP-IIJ-Relay), got %v", simClaude.HopChain)
	}

	simClaudeQUIC, err := h.mgr.SimulateRoute(ctx, subscription.SimulateRouteInput{
		RoutingProfileID: subscription.OfficialRoutingProfileID,
		Target:           "claude.ai",
		QueryType:        "QUIC",
	})
	if err != nil || simClaudeQUIC.TargetSlot != "block" || simClaudeQUIC.MatchedLayer != "L0" {
		t.Fatalf("expected overseas claude.ai QUIC rejected to trigger TCP fallback, got %+v err=%v", simClaudeQUIC, err)
	}

	simHFWeb, err := h.mgr.SimulateRoute(ctx, subscription.SimulateRouteInput{
		RoutingProfileID: subscription.OfficialRoutingProfileID,
		Target:           "huggingface.co",
	})
	simHFWeights, err2 := h.mgr.SimulateRoute(ctx, subscription.SimulateRouteInput{
		RoutingProfileID: subscription.OfficialRoutingProfileID,
		Target:           "cdn-lfs-us-1.hf.co",
	})
	if err != nil || err2 != nil || simHFWeb.TargetSlot != "quality" || simHFWeights.TargetSlot != "download" {
		t.Fatalf("expected huggingface.co -> quality (%s) and cdn-lfs-us-1.hf.co -> download (%s)", simHFWeb.TargetSlot, simHFWeights.TargetSlot)
	}

	simUnknownCN, err := h.mgr.SimulateRoute(ctx, subscription.SimulateRouteInput{
		RoutingProfileID: subscription.OfficialRoutingProfileID,
		Target:           "oa.newcorp.cn",
	})
	if err != nil || simUnknownCN.TargetSlot != "direct" || !strings.Contains(simUnknownCN.DNSRouteNote, "ECS") {
		t.Fatalf("expected unknown .cn under ECSEvaluate=true to route direct via ECS, got %+v err=%v", simUnknownCN, err)
	}

	// Turn ECSEvaluate off on a clone and verify oa.newcorp.cn falls back to FINAL
	rpNoECS := rp
	rpNoECS.ID = ""
	rpNoECS.Name = "No ECS Clone"
	rpNoECS.L0Baseline.ECSEvaluate = false
	rpNoECS, err = h.mgr.SaveRoutingProfile(ctx, rpNoECS)
	if err != nil {
		t.Fatalf("SaveRoutingProfile(no ECS): %v", err)
	}
	simNoECS, err := h.mgr.SimulateRoute(ctx, subscription.SimulateRouteInput{
		RoutingProfileID: rpNoECS.ID,
		Target:           "oa.newcorp.cn",
	})
	if err != nil || simNoECS.MatchedLayer != "FINAL" || simNoECS.TargetSlot != "proxy" {
		t.Fatalf("expected unknown .cn with ECSEvaluate=false to hit FINAL/proxy, got %+v err=%v", simNoECS, err)
	}

	// 8. On-Demand TestProfileConnectivity (verifies compile + entry relay TCP reachability on 127.0.0.1:localPort)
	connRes, err := h.mgr.TestProfileConnectivity(ctx, mobProf.ID)
	if err != nil {
		t.Fatalf("TestProfileConnectivity: %v", err)
	}
	if !connRes.CompileOK || !connRes.OK || connRes.ReachableGroups < 4 {
		t.Fatalf("expected TestProfileConnectivity OK with >=4 reachable groups, got %+v", connRes)
	}
	sawClaudeViaRelay := false
	for _, g := range connRes.Groups {
		if g.Role == "strict" && g.ViaRelayGroup && g.RelayNode == "JP-IIJ-Relay" && g.Reachable {
			sawClaudeViaRelay = true
		}
	}
	if !sawClaudeViaRelay {
		t.Fatalf("expected Claude group connectivity check to dial via JP-IIJ-Relay and succeed, got %+v", connRes.Groups)
	}

	// 9. Store safety: deleting a concrete relay node falls back dependent http/socks node to "__relay_group__" (never "")
	pinnedHTTP := httpNode
	pinnedHTTP.DetourNodeID = selfNodes[0].ID
	pinnedHTTP, err = h.mgr.SaveNode(ctx, pinnedHTTP)
	if err != nil {
		t.Fatalf("SaveNode(pinned relay): %v", err)
	}
	if err := h.mgr.DeleteNode(ctx, selfNodes[0].ID); err != nil {
		t.Fatalf("DeleteNode(relay): %v", err)
	}
	reloadedRec, err := h.st.GetProxyNode(ctx, pinnedHTTP.ID)
	if err != nil {
		t.Fatalf("GetProxyNode: %v", err)
	}
	if reloadedRec.DetourNodeID != subscription.DetourRelayGroupSentinel {
		t.Fatalf("expected deleted transit node on http proxy to fall back to %q, got %q", subscription.DetourRelayGroupSentinel, reloadedRec.DetourNodeID)
	}
	_ = store.BuiltinOfficialRoutingProfileID
}
