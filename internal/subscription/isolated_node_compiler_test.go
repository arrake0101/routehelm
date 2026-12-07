package subscription_test

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"testing"

	"routehelm/internal/store"
	"routehelm/internal/subscription"
	"routehelm/internal/vault"
)

func TestCompileIsolatedNodeTestConfig_RelayChainAndExitGuard(t *testing.T) {
	h := newSubHarness(t)
	ctx := context.Background()

	// 1. Seed a self-hosted VLESS relay node
	vlessSec, err := h.v.Store(ctx, vault.ScopeNode, "VLESS UUID", vault.KindNodeSecret, vault.SecretPayload{
		Secret: `{"uuid":"4d4f1190-5d9a-4f10-811b-8a0e65aa1111"}`,
	})
	if err != nil {
		t.Fatalf("store vless secret: %v", err)
	}
	if _, err := h.st.UpsertProxyNode(ctx, h.v, store.ProxyNodeRecord{
		ID:         "node-relay-vless",
		SourceType: "self_hosted",
		HostID:     "jp-tokyo-01",
		Name:       "JP-Relay-VLESS",
		Protocol:   "vless",
		Server:     "198.51.100.10",
		Port:       443,
		Region:     "JP",
		Tier:       "proxy",
		IsPrimary:  true,
		Status:     "healthy",
		SecretRef:  vlessSec.Ref,
		ConfigJSON: `{"tls":{"enabled":true,"server_name":"example.com"}}`,
	}); err != nil {
		t.Fatalf("upsert relay vless: %v", err)
	}

	// 2. Seed an UNCHAINED plaintext residential SOCKS5 node -> MUST fail ErrExitRelayGuard!
	socksSec, err := h.v.Store(ctx, vault.ScopeNode, "Webshare SOCKS", vault.KindNodeSecret, vault.SecretPayload{
		Secret: `{"username":"res_user","password":"res_super_secret_pw"}`,
	})
	if err != nil {
		t.Fatalf("store socks secret: %v", err)
	}
	if _, err := h.st.UpsertProxyNode(ctx, h.v, store.ProxyNodeRecord{
		ID:           "node-res-unchained",
		SourceType:   "manual",
		Name:         "US-Res-Unchained",
		Protocol:     "socks",
		Server:       "203.0.113.55",
		Port:         1080,
		Region:       "US",
		Tier:         "strict",
		DetourNodeID: "",
		Status:       "unknown",
		SecretRef:    socksSec.Ref,
		ConfigJSON:   `{"version":"5"}`,
	}); err != nil {
		t.Fatalf("upsert unchained socks: %v", err)
	}

	_, err = h.mgr.CompileIsolatedNodeTestConfig(ctx, subscription.IsolatedNodeCompileOptions{
		NodeID:    "node-res-unchained",
		SocksPort: 19080,
	})
	if !errors.Is(err, subscription.ErrExitRelayGuard) {
		t.Fatalf("expected ErrExitRelayGuard for unchained plaintext socks node, got %v", err)
	}

	// 3. Seed a CHAINED residential SOCKS5 node using "__relay_group__"
	if _, err := h.st.UpsertProxyNode(ctx, h.v, store.ProxyNodeRecord{
		ID:           "node-res-chained",
		SourceType:   "manual",
		Name:         "US-Webshare-Chained",
		Protocol:     "socks",
		Server:       "203.0.113.55",
		Port:         1080,
		Region:       "US",
		Tier:         "strict",
		DetourNodeID: subscription.DetourRelayGroupSentinel,
		Status:       "healthy",
		SecretRef:    socksSec.Ref,
		ConfigJSON:   `{"version":"5"}`,
	}); err != nil {
		t.Fatalf("upsert chained socks: %v", err)
	}

	compiled, err := h.mgr.CompileIsolatedNodeTestConfig(ctx, subscription.IsolatedNodeCompileOptions{
		NodeID:      "node-res-chained",
		SocksPort:   19081,
		BindNIC:     "eth0",
		BindLocalIP: net.ParseIP("192.168.50.10"),
	})
	if err != nil {
		t.Fatalf("CompileIsolatedNodeTestConfig chained failed: %v", err)
	}
	if compiled.HopCount != 2 || compiled.EntryServer != "198.51.100.10" {
		t.Fatalf("expected HopCount=2 & EntryServer=198.51.100.10, got hops=%d entry=%s", compiled.HopCount, compiled.EntryServer)
	}

	var parsed map[string]any
	if err := json.Unmarshal(compiled.ConfigJSON, &parsed); err != nil {
		t.Fatalf("unmarshal compiled sing-box JSON: %v", err)
	}
	outbounds, _ := parsed["outbounds"].([]any)
	if len(outbounds) != 3 { // target-out + relay-1 + direct
		t.Fatalf("expected 3 outbounds (target-out, relay-1, direct), got %d", len(outbounds))
	}
	targetOut := outbounds[0].(map[string]any)
	relayOut := outbounds[1].(map[string]any)

	// CRITICAL sing-box 1.12+ dialer invariant:
	// target-out has detour="relay-1" so it MUST NOT carry bind_interface or inet4_bind_address!
	if targetOut["detour"] != "relay-1" {
		t.Fatalf("expected target-out detour='relay-1', got %v", targetOut["detour"])
	}
	if _, conflict := targetOut["bind_interface"]; conflict {
		t.Fatalf("sing-box 1.12+ conflict: target-out with detour must NOT set bind_interface")
	}
	if _, conflict := targetOut["inet4_bind_address"]; conflict {
		t.Fatalf("sing-box 1.12+ conflict: target-out with detour must NOT set inet4_bind_address")
	}
	// Direct-dialing entry outbound relay-1 MUST bind physical NIC & IPv4!
	if relayOut["bind_interface"] != "eth0" || relayOut["inet4_bind_address"] != "192.168.50.10" {
		t.Fatalf("expected relay-1 to bind eth0 / 192.168.50.10, got %+v", relayOut)
	}

	subscription.WipeSecrets(compiled.ExtraSecrets)
	for _, s := range compiled.ExtraSecrets {
		if s != "" {
			t.Fatalf("WipeSecrets did not zero secret slice")
		}
	}
}
