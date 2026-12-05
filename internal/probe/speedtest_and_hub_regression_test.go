package probe

import (
	"context"
	"net"
	"path/filepath"
	"strings"
	"testing"

	"routehelm/internal/store"
)

func TestSpeedtestOutboundVLESSFlowAndDirectDNSConfig(t *testing.T) {
	nonVision := SpeedtestProtocolTarget{
		Protocol:         "vless",
		Host:             "203.0.113.44",
		Port:             443,
		Flow:             "",
		FlowExplicit:     true,
		ServerName:       "www.apple.com",
		RealityPublicKey: "PUBKEY123",
		RealityShortID:   "a1b2c3d4",
		UUID:             "11111111-2222-3333-4444-555555555555",
	}
	obNonVision := buildSingBoxOutbound(nonVision, "eth0", net.ParseIP("192.168.1.50"))
	if _, hasFlow := obNonVision["flow"]; hasFlow {
		t.Fatalf("expected non-vision VLESS outbound to omit flow, got %+v", obNonVision)
	}
	fullURI, _ := buildProtocolShareURIs(nonVision, "Node1")
	if strings.Contains(fullURI, "flow=") {
		t.Fatalf("expected non-vision VLESS share URI to omit flow param, got %q", fullURI)
	}

	legacyVision := nonVision
	legacyVision.FlowExplicit = false
	obLegacy := buildSingBoxOutbound(legacyVision, "eth0", net.ParseIP("192.168.1.50"))
	if obLegacy["flow"] != "xtls-rprx-vision" {
		t.Fatalf("expected default VLESS outbound flow xtls-rprx-vision, got %+v", obLegacy["flow"])
	}

	domainAnyTLS := SpeedtestProtocolTarget{
		Protocol: "anytls",
		Host:     "edge.example.com",
		Port:     8443,
		Password: "secret",
		Insecure: true,
	}
	cfgResolved := buildIsolatedSingBoxConfig(domainAnyTLS, 18080, "eth0", net.ParseIP("192.168.1.50"), "198.51.100.88")
	obsResolved := cfgResolved["outbounds"].([]map[string]any)
	if obsResolved[0]["server"] != "198.51.100.88" {
		t.Fatalf("expected pre-resolved server IP, got %+v", obsResolved[0]["server"])
	}
	tlsMap := obsResolved[0]["tls"].(map[string]any)
	if tlsMap["server_name"] != "edge.example.com" {
		t.Fatalf("expected domain preserved as SNI when pre-resolved, got %+v", tlsMap["server_name"])
	}

	cfgUnresolved := buildIsolatedSingBoxConfig(domainAnyTLS, 18080, "eth0", net.ParseIP("192.168.1.50"), "")
	if _, hasDNS := cfgUnresolved["dns"]; !hasDNS {
		t.Fatalf("expected direct NIC-bound dns config when domain was not pre-resolved")
	}
	obsUnresolved := cfgUnresolved["outbounds"].([]map[string]any)
	if obsUnresolved[0]["domain_resolver"] != "dns-direct" {
		t.Fatalf("expected outbound domain_resolver=dns-direct, got %+v", obsUnresolved[0])
	}
}

func TestHubManagerOfflineTransitionFromFlowV2OnlineTag(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(filepath.Join(t.TempDir(), "probe_offline_transition.db"))
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	defer st.Close()

	if err := st.UpsertHost(ctx, store.HostRecord{
		ID:       "h-cfsm-off",
		Name:     "CFSM-Host",
		Host:     "203.0.113.99",
		Port:     22,
		Username: "root",
	}); err != nil {
		t.Fatalf("UpsertHost: %v", err)
	}

	if _, err := st.UpsertHostAutoTags(ctx, "h-cfsm-off", map[string]store.AutoTagEntry{
		store.AutoTagDimProbe: BuildProbeAutoTag("online", "flow_v2"),
	}, nil); err != nil {
		t.Fatalf("UpsertHostAutoTags: %v", err)
	}

	hm := NewHubManager(nil, st, nil, nil, nil, nil)
	hm.syncHostProbeAutoTag(ctx, "h-cfsm-off", false)

	got, err := st.GetHostAutoTags(ctx, "h-cfsm-off")
	if err != nil {
		t.Fatalf("GetHostAutoTags: %v", err)
	}
	if got.Dims[store.AutoTagDimProbe].Value != "offline" || got.Dims[store.AutoTagDimProbe].Tone != "danger" {
		t.Fatalf("expected probe auto-tag transition online -> offline, got %+v", got.Dims[store.AutoTagDimProbe])
	}
}
