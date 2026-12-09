package subscription_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"routehelm/internal/probe"
	"routehelm/internal/proxy"
	"routehelm/internal/subscription"
)

func buildFakeSingBoxChecker(t *testing.T, shouldFail bool, errMsg string) string {
	t.Helper()
	srcDir := t.TempDir()
	mainSrc := fmt.Sprintf(`package main
import (
	"fmt"
	"os"
)
func main() {
	if len(os.Args) >= 4 && os.Args[1] == "check" && os.Args[2] == "-c" {
		if _, err := os.Stat(os.Args[3]); err != nil {
			fmt.Fprintf(os.Stderr, "config missing: %%v\n", err)
			os.Exit(2)
		}
		if %t {
			fmt.Fprintln(os.Stderr, %q)
			os.Exit(1)
		}
		return
	}
	if len(os.Args) >= 2 && os.Args[1] == "version" {
		fmt.Println("sing-box version 1.14.3")
		return
	}
}
`, shouldFail, errMsg)
	srcPath := filepath.Join(srcDir, "main.go")
	if err := os.WriteFile(srcPath, []byte(mainSrc), 0o600); err != nil {
		t.Fatalf("write fake checker: %v", err)
	}
	name := "sing-box"
	if runtime.GOOS == "windows" {
		name = "sing-box.exe"
	}
	outPath := filepath.Join(srcDir, name)
	cmd := exec.Command("go", "build", "-o", outPath, srcPath)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("go build fake checker failed: %v\n%s", err, string(out))
	}
	return outPath
}

func seedSidecarTestProfile(t *testing.T, h *subHarness) (subscription.SubscriptionProfile, string, string) {
	t.Helper()
	ctx := context.Background()

	vlessUUID := "11111111-2222-3333-4444-555555555555"
	anyTLSPass := "SidecarSecretAnyTLS#9988"

	_, err := h.mgr.UpsertSelfHostedNodes(ctx, "jp-tokyo-01", []subscription.SelfHostedNodeSpec{
		{
			Name:             "JP-Tokyo-VLESS",
			Protocol:         "vless",
			Server:           "203.0.113.10",
			Port:             443,
			UUID:             vlessUUID,
			Flow:             "xtls-rprx-vision",
			RealityServer:    "www.microsoft.com",
			RealityPublicKey: "MDEyMzQ1Njc4OWFiY2RlZjAxMjM0NTY3ODlhYmNkZWY",
			RealityShortID:   "a1b2c3d4",
			IsPrimary:        true,
			Region:           "JP",
			Tier:             "quality",
		},
		{
			Name:          "JP-Tokyo-AnyTLS",
			Protocol:      "anytls",
			Server:        "203.0.113.10",
			Port:          8443,
			Password:      anyTLSPass,
			RealityServer: "www.apple.com",
			Region:        "JP",
			Tier:          "proxy",
		},
	})
	if err != nil {
		t.Fatalf("UpsertSelfHostedHostNodes: %v", err)
	}

	nodes, err := h.mgr.ListNodes(ctx, subscription.SubscriptionNodeFilter{})
	if err != nil || len(nodes) < 2 {
		t.Fatalf("ListNodes: err=%v count=%d", err, len(nodes))
	}
	// Promote primary VLESS node to strict explicitly
	for _, n := range nodes {
		if n.Protocol == "vless" {
			if _, err := h.mgr.UpdateNodeTier(ctx, n.ID, "strict", true); err != nil {
				t.Fatalf("UpdateNodeTier strict: %v", err)
			}
		}
	}

	profile, err := h.mgr.SaveSubscriptionProfile(ctx, subscription.SubscriptionProfile{
		Name:             "Desktop Sidecar Test",
		TargetFormat:     "singbox_mobile", // intentionally mobile to prove Sidecar forces desktop/non-TUN!
		RoutingProfileID: subscription.OfficialRoutingProfileID,
		StrictGuard:      true,
		PublishMode:      "local_export",
		FileSlug:         "sidecar-test",
	})
	if err != nil {
		t.Fatalf("SaveSubscriptionProfile: %v", err)
	}
	return profile, vlessUUID, anyTLSPass
}

func TestRunSingBoxValidationGatePicksUpManagedBinary(t *testing.T) {
	h := newSubHarness(t)
	profile, _, _ := seedSidecarTestProfile(t, h)
	ctx := context.Background()

	// Build helper binaries before clearing PATH so `go build` can locate the Go toolchain.
	checkerSrc := buildFakeSingBoxChecker(t, false, "")
	failChecker := buildFakeSingBoxChecker(t, true, "bad config near secret 11111111-2222-3333-4444-555555555555")

	// Clear env and PATH so ONLY <homeDir>/workspace/bin/sing-box(.exe) exists
	t.Setenv("ROUTEHELM_SINGBOX_BIN", "")
	t.Setenv("PATH", t.TempDir())

	// 1. Place fake sing-box checker into managed workspace/bin
	managedDst := probe.ManagedSingBoxPath(h.homeDir)
	if err := os.MkdirAll(filepath.Dir(managedDst), 0o700); err != nil {
		t.Fatalf("mkdir managed bin: %v", err)
	}
	binBytes, err := os.ReadFile(checkerSrc)
	if err != nil {
		t.Fatalf("read checker: %v", err)
	}
	if err := os.WriteFile(managedDst, binBytes, 0o755); err != nil {
		t.Fatalf("write managed checker: %v", err)
	}

	prev, err := h.mgr.PreviewCompile(ctx, profile.ID)
	if err != nil {
		t.Fatalf("PreviewCompile: %v", err)
	}
	if !prev.OK || prev.ValidatorMode != "sing-box" || !strings.Contains(prev.ValidatorMessage, "(managed)") {
		t.Fatalf("expected managed sing-box check pickup, got OK=%v mode=%q msg=%q", prev.OK, prev.ValidatorMode, prev.ValidatorMessage)
	}

	// 2. Failing checker via ROUTEHELM_SINGBOX_BIN takes precedence over managed and scrubs secrets
	t.Setenv("ROUTEHELM_SINGBOX_BIN", failChecker)

	prevFail, err := h.mgr.PreviewCompile(ctx, profile.ID)
	if err != nil {
		t.Fatalf("PreviewCompile fail gate should return structured preview: %v", err)
	}
	if prevFail.OK || prevFail.ValidatorMode != "sing-box" {
		t.Fatalf("expected failed sing-box gate, got %+v", prevFail)
	}
	if strings.Contains(prevFail.ValidatorMessage, "11111111-2222-3333-4444-555555555555") {
		t.Fatalf("ValidatorMessage leaked secret: %q", prevFail.ValidatorMessage)
	}
}

func TestCompileForSidecarSubscriptionProfile(t *testing.T) {
	h := newSubHarness(t)
	profile, vlessUUID, anyTLSPass := seedSidecarTestProfile(t, h)
	ctx := context.Background()

	t.Setenv("ROUTEHELM_SINGBOX_BIN", "")
	t.Setenv("PATH", t.TempDir())

	clashSecret := "clash-api-ephemeral-secret-32bytes"
	cachePath := filepath.Join(t.TempDir(), "cache.db")

	res, err := h.mgr.CompileForSidecar(ctx, subscription.SidecarCompileOptions{
		SourceKind:          "subscription_profile",
		ProfileID:           profile.ID,
		MixedPort:           7897,
		AllowLAN:            true,
		ClashAPIAddr:        "127.0.0.1:19090",
		ClashAPISecret:      clashSecret,
		DefaultMode:         "rule",
		CacheFilePath:       cachePath,
		DirectBypassIPs:     []string{"203.0.113.10", "2001:db8::5", "198.51.100.7/24", "::ffff:203.0.113.10"},
		DirectBypassDomains: []string{"https://probe.example.com:8443/v1", "VPS1.EXAMPLE.COM."},
	})
	if err != nil {
		t.Fatalf("CompileForSidecar: %v", err)
	}
	if res.ProfileName != "Desktop Sidecar Test" || res.NodeCount != 2 {
		t.Fatalf("unexpected metadata: %+v", res)
	}
	if res.DirectIPCount != 3 || res.DirectDomainCount != 2 {
		t.Fatalf("expected 3 direct IPs and 2 direct domains, got ip=%d domain=%d", res.DirectIPCount, res.DirectDomainCount)
	}

	// Must pass sing-box 1.12+ structural validation
	if err := subscription.ValidateSingBox112Config(res.ConfigJSON, false); err != nil {
		t.Fatalf("ValidateSingBox112Config failed: %v", err)
	}

	// Secrets resolved strictly in memory and tracked in ExtraSecrets
	rawStr := string(res.ConfigJSON)
	if !strings.Contains(rawStr, vlessUUID) || !strings.Contains(rawStr, anyTLSPass) {
		t.Fatalf("expected resolved node secrets in memory ConfigJSON")
	}
	hasClashSecret := false
	for _, s := range res.ExtraSecrets {
		if s == clashSecret {
			hasClashSecret = true
		}
	}
	if !hasClashSecret {
		t.Fatalf("expected ClashAPISecret in ExtraSecrets")
	}

	var doc map[string]any
	if err := json.Unmarshal(res.ConfigJSON, &doc); err != nil {
		t.Fatalf("unmarshal ConfigJSON: %v", err)
	}

	// 1. Inbounds: zero TUN/redirect/tproxy; single mixed-in on 0.0.0.0:7897
	inbs, _ := doc["inbounds"].([]any)
	if len(inbs) != 1 {
		t.Fatalf("expected exactly 1 mixed inbound, got %d: %+v", len(inbs), inbs)
	}
	inb0 := inbs[0].(map[string]any)
	if inb0["type"] != "mixed" || inb0["tag"] != "mixed-in" || inb0["listen"] != "0.0.0.0" || int(inb0["listen_port"].(float64)) != 7897 {
		t.Fatalf("unexpected mixed inbound: %+v", inb0)
	}

	// 2. Experimental: clash_api + cache_file
	exp := doc["experimental"].(map[string]any)
	clashAPI := exp["clash_api"].(map[string]any)
	if clashAPI["external_controller"] != "127.0.0.1:19090" || clashAPI["secret"] != clashSecret || clashAPI["default_mode"] != "Rule" {
		t.Fatalf("unexpected clash_api: %+v", clashAPI)
	}
	cacheFile := exp["cache_file"].(map[string]any)
	if cacheFile["enabled"] != true || cacheFile["path"] != cachePath {
		t.Fatalf("unexpected cache_file: %+v", cacheFile)
	}

	// 3. Anti-Loop rules immediately after sniff & hijack-dns, followed by clash_mode Direct & Global before L1/L2
	route := doc["route"].(map[string]any)
	rules := route["rules"].([]any)
	if len(rules) < 7 {
		t.Fatalf("expected >=7 route rules, got %d", len(rules))
	}
	r0 := rules[0].(map[string]any)
	r1 := rules[1].(map[string]any)
	r2 := rules[2].(map[string]any)
	r3 := rules[3].(map[string]any)
	r4 := rules[4].(map[string]any)
	r5 := rules[5].(map[string]any)
	r6 := rules[6].(map[string]any)
	if r0["action"] != "sniff" || r1["action"] != "hijack-dns" {
		t.Fatalf("expected sniff and hijack-dns first, got %+v, %+v", r0, r1)
	}
	if r2["outbound"] != "Direct" {
		t.Fatalf("expected ip_cidr anti-loop rule -> Direct at index 2, got %+v", r2)
	}
	gotCIDRs := toStringSlice(r2["ip_cidr"])
	wantCIDRs := []string{"198.51.100.0/24", "2001:db8::5/128", "203.0.113.10/32"}
	if strings.Join(gotCIDRs, ",") != strings.Join(wantCIDRs, ",") {
		t.Fatalf("expected CIDRs %v, got %v", wantCIDRs, gotCIDRs)
	}
	if r3["outbound"] != "Direct" {
		t.Fatalf("expected domain anti-loop rule -> Direct at index 3, got %+v", r3)
	}
	gotDomains := toStringSlice(r3["domain"])
	wantDomains := []string{"probe.example.com", "vps1.example.com"}
	if strings.Join(gotDomains, ",") != strings.Join(wantDomains, ",") {
		t.Fatalf("expected domains %v, got %v", wantDomains, gotDomains)
	}
	if r4["ip_is_private"] != true || r4["outbound"] != "Direct" {
		t.Fatalf("expected ip_is_private -> Direct at index 4, got %+v", r4)
	}
	if r5["clash_mode"] != "Direct" || r5["outbound"] != "Direct" {
		t.Fatalf("expected clash_mode Direct -> Direct at index 5, got %+v", r5)
	}
	if r6["clash_mode"] != "Global" || r6["outbound"] != "Proxy" {
		t.Fatalf("expected clash_mode Global -> Proxy at index 6, got %+v", r6)
	}
}

func TestCompileForSidecarExternalJSONCSanitization(t *testing.T) {
	h := newSubHarness(t)
	ctx := context.Background()

	extPath := filepath.Join(t.TempDir(), "user-external.jsonc")
	jsonc := `{
  // External sing-box config with JSONC comments, trailing commas, TUN, and legacy detour:direct!
  "dns": {
    "servers": [
      {
        "tag": "local_dns",
        "type": "https",
        "server": "1.1.1.1",
        "detour": "direct", // must be stripped!
      },
    ],
  },
  /* Privileged inbounds must all be stripped */
  "inbounds": [
    { "type": "tun", "tag": "tun-in", "address": ["172.19.0.1/30"], "auto_route": true },
    { "type": "redirect", "tag": "redir-in", "listen_port": 7892 },
    { "type": "tproxy", "tag": "tproxy-in", "listen_port": 7893 },
    { "type": "mixed", "tag": "old-mixed", "listen": "127.0.0.1", "listen_port": 1080 },
  ],
  "outbounds": [
    {
      "type": "selector",
      "tag": "Proxy",
      "outbounds": ["Node-A"],
    },
    {
      "type": "vless",
      "tag": "Node-A",
      "server": "198.51.100.55",
      "server_port": 443,
      "uuid": "aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee",
      "detour": "Direct", // legacy direct detour must be stripped!
    },
  ],
  "route": {
    "rules": [
      { "action": "sniff" },
      { "domain_suffix": ["example.org"], "outbound": "Proxy" },
    ],
    "rule_set": [
      {
        "tag": "geosite-cn",
        "type": "remote",
        "format": "binary",
        "url": "https://raw.githubusercontent.com/SagerNet/sing-geosite/rule-set/geosite-cn.srs",
      },
    ],
    "final": "Proxy",
  },
}`
	if err := os.WriteFile(extPath, []byte(jsonc), 0o600); err != nil {
		t.Fatalf("write external jsonc: %v", err)
	}

	res, err := h.mgr.CompileForSidecar(ctx, subscription.SidecarCompileOptions{
		SourceKind:          "external_file",
		ExternalFilePath:    extPath,
		ClashAPIAddr:        "127.0.0.1:19099",
		ClashAPISecret:      "ext-secret-1234",
		DefaultMode:         "global",
		DirectBypassIPs:     []string{"198.51.100.55"},
		DirectBypassDomains: []string{"hub.routehelm.example"},
	})
	if err != nil {
		t.Fatalf("CompileForSidecar external_file: %v", err)
	}
	if res.ProfileName != "user-external.jsonc" || res.NodeCount != 1 {
		t.Fatalf("unexpected external metadata: %+v", res)
	}

	// Must pass sing-box 1.12+ structural validation (zero "detour": "direct"!)
	if err := subscription.ValidateSingBox112Config(res.ConfigJSON, false); err != nil {
		t.Fatalf("ValidateSingBox112Config failed on sanitized external config: %v", err)
	}
	raw := string(res.ConfigJSON)
	if strings.Contains(strings.ToLower(raw), `"detour"`) {
		t.Fatalf("expected all legacy direct detours stripped, got:\n%s", raw)
	}
	if !strings.Contains(raw, "https://raw.githubusercontent.com/SagerNet/sing-geosite/rule-set/geosite-cn.srs") {
		t.Fatalf("StripJSONC damaged https:// URL inside string literal")
	}

	var doc map[string]any
	if err := json.Unmarshal(res.ConfigJSON, &doc); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	// Only 1 mixed inbound remains on default 127.0.0.1:7897
	inbs := doc["inbounds"].([]any)
	if len(inbs) != 1 {
		t.Fatalf("expected all tun/redirect/tproxy/old-mixed stripped -> 1 mixed inbound, got %d: %+v", len(inbs), inbs)
	}
	inb0 := inbs[0].(map[string]any)
	if inb0["type"] != "mixed" || inb0["tag"] != "mixed-in" || inb0["listen"] != "127.0.0.1" || int(inb0["listen_port"].(float64)) != 7897 {
		t.Fatalf("unexpected mixed inbound: %+v", inb0)
	}

	// Auto-added Direct outbound exists
	foundDirect := false
	for _, it := range doc["outbounds"].([]any) {
		ob := it.(map[string]any)
		if ob["type"] == "direct" && ob["tag"] == "Direct" {
			foundDirect = true
		}
	}
	if !foundDirect {
		t.Fatalf("expected Direct outbound to be auto-injected")
	}

	// Anti-loop rules inserted right after sniff (index 0) and BEFORE user domain_suffix rule
	rules := doc["route"].(map[string]any)["rules"].([]any)
	if len(rules) < 5 {
		t.Fatalf("expected >=5 route rules, got %d", len(rules))
	}
	if rules[0].(map[string]any)["action"] != "sniff" {
		t.Fatalf("expected sniff at index 0, got %+v", rules[0])
	}
	if rules[1].(map[string]any)["outbound"] != "Direct" || rules[2].(map[string]any)["outbound"] != "Direct" || rules[3].(map[string]any)["ip_is_private"] != true {
		t.Fatalf("expected anti-loop rules at indices 1..3, got %+v, %+v, %+v", rules[1], rules[2], rules[3])
	}
	if rules[4].(map[string]any)["outbound"] != "Proxy" {
		t.Fatalf("expected original user rule preserved after anti-loop rules, got %+v", rules[4])
	}
}

func TestCompileForSidecarExternalFileReusesExistingDirectTag(t *testing.T) {
	h := newSubHarness(t)
	extPath := filepath.Join(t.TempDir(), "custom-direct-tag.json")
	cfg := `{
  "outbounds": [
    { "type": "direct", "tag": "DIRECT_OUT" },
    { "type": "trojan", "tag": "T1", "server": "198.51.100.2", "server_port": 443, "password": "pw", "detour": "DIRECT_OUT" }
  ],
  "route": { "rules": [], "final": "T1" }
}`
	if err := os.WriteFile(extPath, []byte(cfg), 0o600); err != nil {
		t.Fatalf("write: %v", err)
	}
	res, err := h.mgr.CompileForSidecar(context.Background(), subscription.SidecarCompileOptions{
		SourceKind:       "external_file",
		ExternalFilePath: extPath,
		DirectBypassIPs:  []string{"198.51.100.2"},
	})
	if err != nil {
		t.Fatalf("CompileForSidecar: %v", err)
	}
	if res.DirectTag != "DIRECT_OUT" {
		t.Fatalf("expected DirectTag DIRECT_OUT, got %q", res.DirectTag)
	}
	var doc map[string]any
	_ = json.Unmarshal(res.ConfigJSON, &doc)
	rules := doc["route"].(map[string]any)["rules"].([]any)
	if rules[0].(map[string]any)["outbound"] != "DIRECT_OUT" {
		t.Fatalf("expected existing direct outbound tag DIRECT_OUT to be reused, got %+v", rules[0])
	}
	if strings.Contains(string(res.ConfigJSON), `"detour"`) {
		t.Fatalf("expected detour targeting direct tag to be stripped")
	}
}

func TestCompileForSidecarExternalFileSecurityRejections(t *testing.T) {
	h := newSubHarness(t)
	ctx := context.Background()

	// Seed internal RouteHelm files inside homeDir
	settingsPath := filepath.Join(h.homeDir, "settings.json")
	_ = os.WriteFile(settingsPath, []byte(`{"outbounds":[{"type":"direct","tag":"Direct"}]}`), 0o600)
	vaultKeyPath := filepath.Join(h.homeDir, "vault.key")
	_ = os.WriteFile(vaultKeyPath, []byte(`secret`), 0o600)
	backupsDir := filepath.Join(h.homeDir, "backups")
	_ = os.MkdirAll(backupsDir, 0o700)
	backupJSON := filepath.Join(backupsDir, "snap.json")
	_ = os.WriteFile(backupJSON, []byte(`{"outbounds":[{"type":"direct","tag":"Direct"}]}`), 0o600)

	// Invalid sing-box 1.12+ config (deprecated "block" outbound)
	deprecatedPath := filepath.Join(t.TempDir(), "deprecated.json")
	_ = os.WriteFile(deprecatedPath, []byte(`{"outbounds":[{"type":"block","tag":"blk"}]}`), 0o600)

	// Oversized file (> 4 MiB)
	bigPath := filepath.Join(t.TempDir(), "huge.json")
	_ = os.WriteFile(bigPath, make([]byte, (4<<20)+16), 0o600)

	cases := []struct {
		name string
		opts subscription.SidecarCompileOptions
	}{
		{"unc_path", subscription.SidecarCompileOptions{SourceKind: "external_file", ExternalFilePath: `\\server\share\cfg.json`}},
		{"nul_byte", subscription.SidecarCompileOptions{SourceKind: "external_file", ExternalFilePath: "cfg\x00.json"}},
		{"settings_json", subscription.SidecarCompileOptions{SourceKind: "external_file", ExternalFilePath: settingsPath}},
		{"vault_key", subscription.SidecarCompileOptions{SourceKind: "external_file", ExternalFilePath: vaultKeyPath}},
		{"sqlite_db", subscription.SidecarCompileOptions{SourceKind: "external_file", ExternalFilePath: filepath.Join(h.homeDir, "routehelm.db")}},
		{"backups_dir", subscription.SidecarCompileOptions{SourceKind: "external_file", ExternalFilePath: backupJSON}},
		{"oversized", subscription.SidecarCompileOptions{SourceKind: "external_file", ExternalFilePath: bigPath}},
		{"deprecated_block_outbound", subscription.SidecarCompileOptions{SourceKind: "external_file", ExternalFilePath: deprecatedPath}},
		{"non_loopback_clash_api", subscription.SidecarCompileOptions{SourceKind: "external_file", ExternalFilePath: deprecatedPath, ClashAPIAddr: "0.0.0.0:9090"}},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := h.mgr.CompileForSidecar(ctx, tc.opts)
			if err == nil {
				t.Fatalf("expected error for %s", tc.name)
			}
			if !errors.Is(err, subscription.ErrInvalidInput) {
				t.Fatalf("expected ErrInvalidInput for %s, got %v", tc.name, err)
			}
		})
	}
}

func toStringSlice(v any) []string {
	arr, ok := v.([]any)
	if !ok {
		return nil
	}
	out := make([]string, 0, len(arr))
	for _, it := range arr {
		if s, ok := it.(string); ok {
			out = append(out, s)
		}
	}
	return out
}

func TestCompileForSidecarStripsDownloadDetourAndAppliesMirrorURL(t *testing.T) {
	h := newSubHarness(t)
	profile, _, _ := seedSidecarTestProfile(t, h)
	ctx := context.Background()

	// Note: do NOT clear PATH here so if real sing-box 1.14+ is installed on the machine,
	// CompileForSidecar exercises the real `sing-box check -c` validation gate as well!
	res, err := h.mgr.CompileForSidecar(ctx, subscription.SidecarCompileOptions{
		SourceKind:          "subscription_profile",
		ProfileID:           profile.ID,
		ClashAPIAddr:        "127.0.0.1:19091",
		ClashAPISecret:      "mirror-test-secret",
		MirrorURL:           "https://gh-proxy.example/",
		DirectBypassDomains: []string{"probe.example.org"},
	})
	if err != nil {
		t.Fatalf("CompileForSidecar with MirrorURL: %v", err)
	}
	if res.DirectTag != "Direct" {
		t.Fatalf("expected DirectTag=Direct, got %q", res.DirectTag)
	}

	var doc map[string]any
	if err := json.Unmarshal(res.ConfigJSON, &doc); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	route := doc["route"].(map[string]any)
	if _, hasAutoDetect := route["auto_detect_interface"]; hasAutoDetect {
		t.Fatalf("Sidecar config must NOT keep route.auto_detect_interface, got %v", route["auto_detect_interface"])
	}
	if route["default_http_client"] != "rh-http-direct" {
		t.Fatalf("expected route.default_http_client == rh-http-direct, got %v", route["default_http_client"])
	}
	httpClients, ok := doc["http_clients"].([]any)
	if !ok || len(httpClients) == 0 {
		t.Fatalf("expected top-level http_clients with rh-http-direct, got %+v", doc["http_clients"])
	}
	foundDirectHTTP := false
	for _, item := range httpClients {
		hc := item.(map[string]any)
		if hc["tag"] == "rh-http-direct" {
			if _, hasDetour := hc["detour"]; hasDetour {
				t.Fatalf("rh-http-direct must NOT have detour, got %+v", hc)
			}
			foundDirectHTTP = true
		}
	}
	if !foundDirectHTTP {
		t.Fatalf("expected rh-http-direct in http_clients, got %+v", httpClients)
	}
	ruleSets, ok := route["rule_set"].([]any)
	if !ok || len(ruleSets) == 0 {
		t.Fatalf("expected remote rule_set entries in official routing profile")
	}
	sawNpmJS := false
	sawTelegramGeoIP := false
	for i, item := range ruleSets {
		rs := item.(map[string]any)
		if _, hasDetour := rs["download_detour"]; hasDetour {
			t.Fatalf("rule_set[%d] (%v) must NOT have download_detour in Sidecar config", i, rs["tag"])
		}
		if _, hasClient := rs["http_client"]; hasClient {
			t.Fatalf("rule_set[%d] (%v) must NOT override http_client in Sidecar config", i, rs["tag"])
		}
		u, _ := rs["url"].(string)
		if !strings.HasPrefix(u, "https://gh-proxy.example/https://raw.githubusercontent.com/") {
			t.Fatalf("expected MirrorURL-rewritten rule_set[%d] url, got %q", i, u)
		}
		switch rs["tag"] {
		case "geosite-npm":
			if !strings.HasSuffix(u, "/SagerNet/sing-geosite/rule-set/geosite-npmjs.srs") {
				t.Fatalf("expected geosite-npm mapped to geosite-npmjs.srs, got %q", u)
			}
			sawNpmJS = true
		case "geoip-telegram":
			if !strings.HasSuffix(u, "/MetaCubeX/meta-rules-dat/sing/geo/geoip/telegram.srs") {
				t.Fatalf("expected geoip-telegram mapped to MetaCubeX telegram.srs, got %q", u)
			}
			sawTelegramGeoIP = true
		}
	}
	if !sawNpmJS || !sawTelegramGeoIP {
		t.Fatalf("expected geosite-npm (%v) and geoip-telegram (%v) in official routing profile rule_set", sawNpmJS, sawTelegramGeoIP)
	}

	// Verify {url} template mirror format too
	resTmpl, err := h.mgr.CompileForSidecar(ctx, subscription.SidecarCompileOptions{
		SourceKind: "subscription_profile",
		ProfileID:  profile.ID,
		MirrorURL:  "https://mirror.example/fetch?target={url}",
	})
	if err != nil {
		t.Fatalf("CompileForSidecar with {url} MirrorURL: %v", err)
	}
	var docTmpl map[string]any
	_ = json.Unmarshal(resTmpl.ConfigJSON, &docTmpl)
	rs0 := docTmpl["route"].(map[string]any)["rule_set"].([]any)[0].(map[string]any)
	if u, _ := rs0["url"].(string); !strings.HasPrefix(u, "https://mirror.example/fetch?target=https://raw.githubusercontent.com/") {
		t.Fatalf("expected {url} template rewritten url, got %q", u)
	}
}

func TestCompileForSidecarAntiLoopDNSBypass(t *testing.T) {
	h := newSubHarness(t)
	profile, _, _ := seedSidecarTestProfile(t, h)
	ctx := context.Background()

	// 1. subscription_profile: reuses existing dns_direct and prepends at dns.rules[0]
	res, err := h.mgr.CompileForSidecar(ctx, subscription.SidecarCompileOptions{
		SourceKind:          "subscription_profile",
		ProfileID:           profile.ID,
		DirectBypassDomains: []string{"https://probe.example.org:8443/v1", "VPS-EDGE.EXAMPLE.COM."},
	})
	if err != nil {
		t.Fatalf("CompileForSidecar subscription_profile: %v", err)
	}
	var doc map[string]any
	if err := json.Unmarshal(res.ConfigJSON, &doc); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	dnsObj := doc["dns"].(map[string]any)
	dnsRules := dnsObj["rules"].([]any)
	if len(dnsRules) == 0 {
		t.Fatalf("expected anti-loop rule in dns.rules")
	}
	r0 := dnsRules[0].(map[string]any)
	if r0["server"] != "dns_direct" {
		t.Fatalf("expected dns.rules[0].server == dns_direct, got %+v", r0)
	}
	gotDomains := toStringSlice(r0["domain"])
	wantDomains := []string{"probe.example.org", "vps-edge.example.com"}
	if strings.Join(gotDomains, ",") != strings.Join(wantDomains, ",") {
		t.Fatalf("expected dns.rules[0].domain %v, got %v", wantDomains, gotDomains)
	}

	// 2. external_file with ONLY proxy-detoured + fakeip DNS servers -> appends {"type":"local","tag":"rh-dns-direct"}
	extPath := filepath.Join(t.TempDir(), "fakeip-only-dns.json")
	extCfg := `{
  "dns": {
    "servers": [
      { "tag": "dns_remote", "type": "https", "server": "1.1.1.1", "detour": "Proxy" },
      { "tag": "dns_fakeip", "type": "fakeip", "inet4_range": "198.18.0.0/15" }
    ],
    "rules": [
      { "query_type": ["A", "AAAA"], "server": "dns_fakeip" }
    ],
    "final": "dns_remote"
  },
  "outbounds": [
    { "type": "vless", "tag": "Proxy", "server": "198.51.100.20", "server_port": 443, "uuid": "11111111-2222-3333-4444-555555555555" }
  ],
  "route": { "rules": [], "final": "Proxy" }
}`
	if err := os.WriteFile(extPath, []byte(extCfg), 0o600); err != nil {
		t.Fatalf("write extCfg: %v", err)
	}

	resExt, err := h.mgr.CompileForSidecar(ctx, subscription.SidecarCompileOptions{
		SourceKind:          "external_file",
		ExternalFilePath:    extPath,
		DirectBypassDomains: []string{"ssh.vps.example", "hub.workers.dev"},
	})
	if err != nil {
		t.Fatalf("CompileForSidecar external fakeip dns: %v", err)
	}
	var docExt map[string]any
	if err := json.Unmarshal(resExt.ConfigJSON, &docExt); err != nil {
		t.Fatalf("unmarshal ext: %v", err)
	}
	dnsExt := docExt["dns"].(map[string]any)
	servers := dnsExt["servers"].([]any)
	foundLocal := false
	for _, it := range servers {
		srv := it.(map[string]any)
		if srv["tag"] == "rh-dns-direct" && srv["type"] == "local" {
			foundLocal = true
		}
	}
	if !foundLocal {
		t.Fatalf("expected rh-dns-direct local server appended to dns.servers, got %+v", servers)
	}
	extRules := dnsExt["rules"].([]any)
	if len(extRules) < 2 {
		t.Fatalf("expected prepended anti-loop dns rule + existing rule, got %+v", extRules)
	}
	extR0 := extRules[0].(map[string]any)
	if extR0["server"] != "rh-dns-direct" {
		t.Fatalf("expected dns.rules[0].server == rh-dns-direct, got %+v", extR0)
	}
	if strings.Join(toStringSlice(extR0["domain"]), ",") != "hub.workers.dev,ssh.vps.example" {
		t.Fatalf("unexpected anti-loop dns domains: %+v", extR0["domain"])
	}
}

func TestCompileForSidecarExternalSanitizationHardening(t *testing.T) {
	h := newSubHarness(t)
	ctx := context.Background()

	cachePath := filepath.Join(t.TempDir(), "managed-cache.db")
	extPath := filepath.Join(t.TempDir(), "hardening.jsonc")
	jsonc := `{
  "dns": {
    "servers": [
      { "tag": "sys_local", "address": "local" },
      { "tag": "ali_ip", "address": "223.5.5.5" }
    ]
  },
  "inbounds": [
    { "type": "tun", "tag": "tun-in", "address": ["172.19.0.1/30"] },
    { "type": "redirect", "tag": "redir-in", "listen_port": 7892 },
    { "type": "tproxy", "tag": "tproxy-in", "listen_port": 7893 },
    { "type": "mixed", "tag": "old-mixed", "listen": "127.0.0.1", "listen_port": 1080 },
    { "type": "http", "tag": "http-in", "listen": "127.0.0.1", "listen_port": 8080 },
    { "type": "socks", "tag": "socks-in", "listen": "127.0.0.1", "listen_port": 1081 },
    { "type": "direct", "tag": "direct-in", "listen": "127.0.0.1", "listen_port": 5353 }
  ],
  "outbounds": [
    { "type": "direct", "tag": "DIRECT_OUT" },
    { "type": "vless", "tag": "Node-1", "server": "198.51.100.44", "server_port": 443, "uuid": "11111111-2222-3333-4444-555555555555" }
  ],
  "http_clients": [
    { "tag": "proxy-http", "detour": "Node-1" }
  ],
  "route": {
    "auto_detect_interface": true,
    "rules": [],
    "rule_set": [
      {
        "tag": "geosite-cn",
        "type": "remote",
        "format": "binary",
        "url": "https://raw.githubusercontent.com/SagerNet/sing-geosite/rule-set/geosite-cn.srs",
        "download_detour": "DIRECT",
        "http_client": "proxy-http"
      }
    ],
    "final": "Node-1"
  },
  "experimental": {
    "cache_file": {
      "enabled": false,
      "path": "/some/other/cache.db",
      "store_fakeip": true,
      "store_rdrc": true
    },
    "clash_api": {
      "external_controller": "0.0.0.0:9090",
      "external_ui": "ui",
      "external_ui_download_url": "https://example.invalid/yacd.zip",
      "external_ui_download_detour": "direct"
    }
  }
}`
	if err := os.WriteFile(extPath, []byte(jsonc), 0o600); err != nil {
		t.Fatalf("write jsonc: %v", err)
	}

	res, err := h.mgr.CompileForSidecar(ctx, subscription.SidecarCompileOptions{
		SourceKind:          "external_file",
		ExternalFilePath:    extPath,
		MixedPort:           7898,
		ClashAPIAddr:        "127.0.0.1:19092",
		ClashAPISecret:      "hardening-secret",
		CacheFilePath:       cachePath,
		DirectBypassDomains: []string{"ops.example.com"},
	})
	if err != nil {
		t.Fatalf("CompileForSidecar hardening: %v", err)
	}
	if res.DirectTag != "DIRECT_OUT" {
		t.Fatalf("expected DirectTag DIRECT_OUT, got %q", res.DirectTag)
	}

	var doc map[string]any
	if err := json.Unmarshal(res.ConfigJSON, &doc); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}

	// 1. ALL external inbounds stripped -> ONLY single managed mixed-in remains
	inbs := doc["inbounds"].([]any)
	if len(inbs) != 1 {
		t.Fatalf("expected exactly 1 mixed-in inbound (all http/socks/direct/tun stripped), got %d: %+v", len(inbs), inbs)
	}
	inb0 := inbs[0].(map[string]any)
	if inb0["type"] != "mixed" || inb0["tag"] != "mixed-in" || int(inb0["listen_port"].(float64)) != 7898 {
		t.Fatalf("unexpected mixed inbound: %+v", inb0)
	}

	// 2. experimental.cache_file merged (store_fakeip & store_rdrc preserved; enabled & path enforced)
	exp := doc["experimental"].(map[string]any)
	cf := exp["cache_file"].(map[string]any)
	if cf["enabled"] != true || cf["path"] != cachePath || cf["store_fakeip"] != true || cf["store_rdrc"] != true {
		t.Fatalf("unexpected merged cache_file: %+v", cf)
	}

	// 3. experimental.clash_api stripped external_ui* keys
	ca := exp["clash_api"].(map[string]any)
	for _, forbidden := range []string{"external_ui", "external_ui_download_url", "external_ui_download_detour"} {
		if _, exists := ca[forbidden]; exists {
			t.Fatalf("expected %q deleted from clash_api, got %+v", forbidden, ca)
		}
	}

	// 4. download_detour & proxy http_client stripped from route.rule_set; route.default_http_client == rh-http-direct; auto_detect_interface stripped
	routeDoc := doc["route"].(map[string]any)
	if _, hasAutoDetect := routeDoc["auto_detect_interface"]; hasAutoDetect {
		t.Fatalf("expected auto_detect_interface stripped from external Sidecar config, got %v", routeDoc["auto_detect_interface"])
	}
	if routeDoc["default_http_client"] != "rh-http-direct" {
		t.Fatalf("expected route.default_http_client == rh-http-direct, got %v", routeDoc["default_http_client"])
	}
	rs0 := routeDoc["rule_set"].([]any)[0].(map[string]any)
	if _, exists := rs0["download_detour"]; exists {
		t.Fatalf("expected download_detour stripped from rule_set, got %+v", rs0)
	}
	if _, exists := rs0["http_client"]; exists {
		t.Fatalf("expected proxy http_client stripped from rule_set, got %+v", rs0)
	}

	// 5. Simple legacy dns.servers[].address migrated to typed format
	dnsServers := doc["dns"].(map[string]any)["servers"].([]any)
	s0 := dnsServers[0].(map[string]any)
	s1 := dnsServers[1].(map[string]any)
	if s0["type"] != "local" || s0["address"] != nil {
		t.Fatalf("expected address:local migrated to type:local, got %+v", s0)
	}
	if s1["type"] != "udp" || s1["server"] != "223.5.5.5" || s1["address"] != nil {
		t.Fatalf("expected address:223.5.5.5 migrated to type:udp/server:223.5.5.5, got %+v", s1)
	}
}

func TestValidateSingBox112ConfigAndSidecarValidationGate(t *testing.T) {
	// 1. ValidateSingBox112Config rejects download_detour: "direct" (case-insensitive)
	for _, val := range []string{"direct", "Direct", "DIRECT"} {
		cfg := fmt.Sprintf(`{
			"outbounds": [{"type":"direct","tag":"Direct"}],
			"route": {"rule_set":[{"tag":"rs","type":"remote","format":"binary","url":"https://example.com/a.srs","download_detour":%q}]}
		}`, val)
		if err := subscription.ValidateSingBox112Config([]byte(cfg), false); err == nil {
			t.Fatalf("expected ValidateSingBox112Config to reject download_detour=%q", val)
		}
	}

	// 2. ValidateSingBox112Config rejects legacy dns.servers[].address
	legacyDNSCfg := `{
		"dns": {"servers": [{"tag": "remote", "address": "https://1.1.1.1/dns-query"}]},
		"outbounds": [{"type":"direct","tag":"Direct"}]
	}`
	if err := subscription.ValidateSingBox112Config([]byte(legacyDNSCfg), false); err == nil || !strings.Contains(err.Error(), `legacy "address"`) {
		t.Fatalf("expected legacy dns address rejection, got %v", err)
	}

	// 3. CompileForSidecar rejects unmigratable legacy dns.servers[].address in external_file
	h := newSubHarness(t)
	ctx := context.Background()
	legacyPath := filepath.Join(t.TempDir(), "legacy-dns.json")
	if err := os.WriteFile(legacyPath, []byte(legacyDNSCfg), 0o600); err != nil {
		t.Fatalf("write legacy-dns.json: %v", err)
	}
	if _, err := h.mgr.CompileForSidecar(ctx, subscription.SidecarCompileOptions{
		SourceKind:       "external_file",
		ExternalFilePath: legacyPath,
	}); err == nil || !errors.Is(err, subscription.ErrInvalidInput) {
		t.Fatalf("expected ErrInvalidInput for legacy dns address in external_file, got %v", err)
	}

	// 4. CompileForSidecar runs sing-box check -c validation gate on external_file and scrubs secrets on failure
	clashSecret := "super-secret-clash-token-xyz987"
	failChecker := buildFakeSingBoxChecker(t, true, "sing-box syntax error near "+clashSecret)
	validExtPath := filepath.Join(t.TempDir(), "valid-for-gate.json")
	if err := os.WriteFile(validExtPath, []byte(`{"outbounds":[{"type":"direct","tag":"Direct"}]}`), 0o600); err != nil {
		t.Fatalf("write valid-for-gate.json: %v", err)
	}
	t.Setenv("ROUTEHELM_SINGBOX_BIN", failChecker)
	_, err := h.mgr.CompileForSidecar(ctx, subscription.SidecarCompileOptions{
		SourceKind:       "external_file",
		ExternalFilePath: validExtPath,
		ClashAPIAddr:     "127.0.0.1:19093",
		ClashAPISecret:   clashSecret,
	})
	if err == nil || !errors.Is(err, subscription.ErrInvalidInput) {
		t.Fatalf("expected sing-box check gate failure on external_file, got %v", err)
	}
	if strings.Contains(err.Error(), clashSecret) {
		t.Fatalf("validation gate error leaked ClashAPISecret: %v", err)
	}
}

func collectTestDocClashModes(doc map[string]any) []string {
	var modes []string
	seen := map[string]bool{}
	var walk func(rules []any)
	walk = func(rules []any) {
		for _, item := range rules {
			m, ok := item.(map[string]any)
			if !ok {
				continue
			}
			if cm, ok := m["clash_mode"].(string); ok && cm != "" && !seen[cm] {
				seen[cm] = true
				modes = append(modes, cm)
			}
			if nested, ok := m["rules"].([]any); ok {
				walk(nested)
			}
		}
	}
	if route, ok := doc["route"].(map[string]any); ok {
		if rules, ok := route["rules"].([]any); ok {
			walk(rules)
		}
	}
	if dnsObj, ok := doc["dns"].(map[string]any); ok {
		if rules, ok := dnsObj["rules"].([]any); ok {
			walk(rules)
		}
	}
	return modes
}

func TestCompileForSidecarClashModeAlignment(t *testing.T) {
	h := newSubHarness(t)
	profile, _, _ := seedSidecarTestProfile(t, h)
	ctx := context.Background()

	// Note: intentionally keep PATH intact so real `sing-box check -c` validates every compiled config when installed!
	t.Run("subscription_profile_emits_clash_mode_rules_and_canonical_default_mode", func(t *testing.T) {
		cases := []struct {
			inputMode string
			wantMode  string
		}{
			{"", "Rule"},
			{"rule", "Rule"},
			{"global", "Global"},
			{"direct", "Direct"},
			{"Global", "Global"},
		}
		for _, tc := range cases {
			res, err := h.mgr.CompileForSidecar(ctx, subscription.SidecarCompileOptions{
				SourceKind:          "subscription_profile",
				ProfileID:           profile.ID,
				ClashAPIAddr:        "127.0.0.1:19094",
				ClashAPISecret:      "mode-test-secret",
				DefaultMode:         tc.inputMode,
				DirectBypassIPs:     []string{"203.0.113.10"},
				DirectBypassDomains: []string{"ops.routehelm.example"},
			})
			if err != nil {
				t.Fatalf("CompileForSidecar(defaultMode=%q): %v", tc.inputMode, err)
			}

			var doc map[string]any
			if err := json.Unmarshal(res.ConfigJSON, &doc); err != nil {
				t.Fatalf("unmarshal: %v", err)
			}

			clashAPI := doc["experimental"].(map[string]any)["clash_api"].(map[string]any)
			if clashAPI["default_mode"] != tc.wantMode {
				t.Fatalf("defaultMode=%q: expected clash_api.default_mode=%q, got %v", tc.inputMode, tc.wantMode, clashAPI["default_mode"])
			}

			// Verify route.rules placement: sniff, hijack-dns, ip_cidr, domain, ip_is_private, clash_mode Direct, clash_mode Global, then L1/L2, then trailing Rule
			routeRules := doc["route"].(map[string]any)["rules"].([]any)
			if len(routeRules) < 8 {
				t.Fatalf("expected >=8 route rules, got %d", len(routeRules))
			}
			r5 := routeRules[5].(map[string]any)
			r6 := routeRules[6].(map[string]any)
			if r5["clash_mode"] != "Direct" || r5["outbound"] != "Direct" {
				t.Fatalf("expected route.rules[5] clash_mode=Direct -> Direct, got %+v", r5)
			}
			if r6["clash_mode"] != "Global" || r6["outbound"] != "Proxy" {
				t.Fatalf("expected route.rules[6] clash_mode=Global -> Proxy, got %+v", r6)
			}
			lastRule := routeRules[len(routeRules)-1].(map[string]any)
			if lastRule["clash_mode"] != "Rule" {
				t.Fatalf("expected trailing clash_mode=Rule fallback rule, got %+v", lastRule)
			}

			// Verify dns.rules placement: anti-loop domain bypass at [0], clash_mode Direct & Global BEFORE any L1/L2 rule_set DNS rule
			dnsRules := doc["dns"].(map[string]any)["rules"].([]any)
			if dnsRules[0].(map[string]any)["server"] != "dns_direct" || len(toStringSlice(dnsRules[0].(map[string]any)["domain"])) == 0 {
				t.Fatalf("expected anti-loop DNS bypass at dns.rules[0], got %+v", dnsRules[0])
			}
			directDNSIdx, globalDNSIdx, firstRuleSetDNSIdx := -1, -1, -1
			for i, item := range dnsRules {
				m := item.(map[string]any)
				if m["clash_mode"] == "Direct" && m["server"] == "dns_direct" && directDNSIdx == -1 {
					directDNSIdx = i
				}
				if m["clash_mode"] == "Global" && m["server"] == "dns_proxy" && globalDNSIdx == -1 {
					globalDNSIdx = i
				}
				if _, hasRS := m["rule_set"]; hasRS && firstRuleSetDNSIdx == -1 {
					firstRuleSetDNSIdx = i
				}
			}
			if directDNSIdx <= 0 || globalDNSIdx != directDNSIdx+1 {
				t.Fatalf("expected dns clash_mode Direct then Global after anti-loop rule, got direct=%d global=%d", directDNSIdx, globalDNSIdx)
			}
			if firstRuleSetDNSIdx != -1 && globalDNSIdx >= firstRuleSetDNSIdx {
				t.Fatalf("expected dns clash_mode rules (%d,%d) before L1/L2 rule_set rules (%d)", directDNSIdx, globalDNSIdx, firstRuleSetDNSIdx)
			}

			// All 3 canonical modes ("Direct", "Global", "Rule") are declared
			modes := collectTestDocClashModes(doc)
			modeSet := map[string]bool{}
			for _, m := range modes {
				modeSet[m] = true
			}
			for _, want := range []string{"Rule", "Global", "Direct"} {
				if !modeSet[want] {
					t.Fatalf("expected mode %q present in compiled doc modes %v", want, modes)
				}
			}
		}

		// Unsupported custom defaultMode on standard subscription_profile is rejected
		if _, err := h.mgr.CompileForSidecar(ctx, subscription.SidecarCompileOptions{
			SourceKind:  "subscription_profile",
			ProfileID:   profile.ID,
			DefaultMode: "nonexistent_mode",
		}); !errors.Is(err, subscription.ErrInvalidInput) {
			t.Fatalf("expected ErrInvalidInput for unsupported subscription_profile defaultMode, got %v", err)
		}
	})

	t.Run("external_file_zero_clash_modes_injects_none_and_omits_spurious_default_mode", func(t *testing.T) {
		extPath := filepath.Join(t.TempDir(), "no-clash-mode.json")
		cfg := `{
  "outbounds": [
    { "type": "selector", "tag": "Proxy", "outbounds": ["Node-1"] },
    { "type": "vless", "tag": "Node-1", "server": "198.51.100.30", "server_port": 443, "uuid": "11111111-2222-3333-4444-555555555555" },
    { "type": "direct", "tag": "Direct" }
  ],
  "route": {
    "rules": [
      { "action": "sniff" },
      { "domain_suffix": ["example.com"], "outbound": "Proxy" }
    ],
    "final": "Proxy"
  }
}`
		if err := os.WriteFile(extPath, []byte(cfg), 0o600); err != nil {
			t.Fatalf("write: %v", err)
		}

		for _, reqMode := range []string{"", "rule", "global"} {
			res, err := h.mgr.CompileForSidecar(ctx, subscription.SidecarCompileOptions{
				SourceKind:       "external_file",
				ExternalFilePath: extPath,
				ClashAPIAddr:     "127.0.0.1:19095",
				ClashAPISecret:   "ext-zero-secret",
				DefaultMode:      reqMode,
				DirectBypassIPs:  []string{"198.51.100.30"},
			})
			if err != nil {
				t.Fatalf("CompileForSidecar external zero clash_mode (reqMode=%q): %v", reqMode, err)
			}
			var doc map[string]any
			if err := json.Unmarshal(res.ConfigJSON, &doc); err != nil {
				t.Fatalf("unmarshal: %v", err)
			}
			if modes := collectTestDocClashModes(doc); len(modes) != 0 {
				t.Fatalf("external_file must NOT inject synthetic clash_mode rules, found %v", modes)
			}
			clashAPI := doc["experimental"].(map[string]any)["clash_api"].(map[string]any)
			if v, exists := clashAPI["default_mode"]; exists {
				t.Fatalf("expected default_mode omitted for unmatched external_file (reqMode=%q), got %q", reqMode, v)
			}
		}

		// When external_file explicitly declares default_mode: "Rule", preserve it even if caller passes unmatched "global"
		extWithDefaultPath := filepath.Join(t.TempDir(), "explicit-default-mode.json")
		cfgWithDefault := `{
  "outbounds": [
    { "type": "direct", "tag": "Direct" }
  ],
  "route": { "rules": [], "final": "Direct" },
  "experimental": {
    "clash_api": { "default_mode": "Rule" }
  }
}`
		if err := os.WriteFile(extWithDefaultPath, []byte(cfgWithDefault), 0o600); err != nil {
			t.Fatalf("write: %v", err)
		}
		resKeep, err := h.mgr.CompileForSidecar(ctx, subscription.SidecarCompileOptions{
			SourceKind:       "external_file",
			ExternalFilePath: extWithDefaultPath,
			ClashAPIAddr:     "127.0.0.1:19095",
			DefaultMode:      "global",
		})
		if err != nil {
			t.Fatalf("CompileForSidecar external explicit default_mode: %v", err)
		}
		var docKeep map[string]any
		_ = json.Unmarshal(resKeep.ConfigJSON, &docKeep)
		if got := docKeep["experimental"].(map[string]any)["clash_api"].(map[string]any)["default_mode"]; got != "Rule" {
			t.Fatalf("expected existing external default_mode \"Rule\" preserved, got %v", got)
		}
	})

	t.Run("external_file_custom_clash_modes_and_nested_logical_preserved", func(t *testing.T) {
		extPath := filepath.Join(t.TempDir(), "custom-gaming-mode.json")
		cfg := `{
  "dns": {
    "servers": [
      { "tag": "dns_local", "type": "udp", "server": "223.5.5.5" },
      { "tag": "dns_remote", "type": "https", "server": "1.1.1.1", "detour": "Proxy" }
    ],
    "rules": [
      { "clash_mode": "CN", "server": "dns_local" }
    ],
    "final": "dns_remote"
  },
  "outbounds": [
    { "type": "selector", "tag": "Proxy", "outbounds": ["Game-Node"] },
    { "type": "vless", "tag": "Game-Node", "server": "198.51.100.40", "server_port": 443, "uuid": "11111111-2222-3333-4444-555555555555" },
    { "type": "direct", "tag": "Direct" }
  ],
  "route": {
    "rules": [
      { "action": "sniff" },
      {
        "type": "logical",
        "mode": "and",
        "rules": [
          { "clash_mode": "Gaming" },
          { "domain_suffix": ["steampowered.com"] }
        ],
        "outbound": "Proxy"
      }
    ],
    "final": "Direct"
  }
}`
		if err := os.WriteFile(extPath, []byte(cfg), 0o600); err != nil {
			t.Fatalf("write: %v", err)
		}

		// Case 1: lowercase "gaming" matches nested logical clash_mode "Gaming" -> canonical "Gaming"
		resGaming, err := h.mgr.CompileForSidecar(ctx, subscription.SidecarCompileOptions{
			SourceKind:       "external_file",
			ExternalFilePath: extPath,
			ClashAPIAddr:     "127.0.0.1:19096",
			ClashAPISecret:   "gaming-secret",
			DefaultMode:      "gaming",
		})
		if err != nil {
			t.Fatalf("CompileForSidecar external custom Gaming: %v", err)
		}
		var docGaming map[string]any
		_ = json.Unmarshal(resGaming.ConfigJSON, &docGaming)
		if got := docGaming["experimental"].(map[string]any)["clash_api"].(map[string]any)["default_mode"]; got != "Gaming" {
			t.Fatalf("expected canonical default_mode \"Gaming\", got %v", got)
		}
		modes := collectTestDocClashModes(docGaming)
		if len(modes) != 2 || modes[0] != "Gaming" || modes[1] != "CN" {
			t.Fatalf("expected only external modes [Gaming CN] preserved without synthetic rules, got %v", modes)
		}

		// Case 2: lowercase "cn" matches dns.rules clash_mode "CN" -> canonical "CN"
		resCN, err := h.mgr.CompileForSidecar(ctx, subscription.SidecarCompileOptions{
			SourceKind:       "external_file",
			ExternalFilePath: extPath,
			ClashAPIAddr:     "127.0.0.1:19096",
			DefaultMode:      "cn",
		})
		if err != nil {
			t.Fatalf("CompileForSidecar external custom CN: %v", err)
		}
		var docCN map[string]any
		_ = json.Unmarshal(resCN.ConfigJSON, &docCN)
		if got := docCN["experimental"].(map[string]any)["clash_api"].(map[string]any)["default_mode"]; got != "CN" {
			t.Fatalf("expected canonical default_mode \"CN\", got %v", got)
		}

		// Case 3: unmatched "rule" with empty existing default_mode -> omits default_mode so sing-box defaults cleanly to "Rule"
		resRule, err := h.mgr.CompileForSidecar(ctx, subscription.SidecarCompileOptions{
			SourceKind:       "external_file",
			ExternalFilePath: extPath,
			ClashAPIAddr:     "127.0.0.1:19096",
			DefaultMode:      "rule",
		})
		if err != nil {
			t.Fatalf("CompileForSidecar external custom unmatched rule: %v", err)
		}
		var docRule map[string]any
		_ = json.Unmarshal(resRule.ConfigJSON, &docRule)
		if v, exists := docRule["experimental"].(map[string]any)["clash_api"].(map[string]any)["default_mode"]; exists {
			t.Fatalf("expected default_mode omitted when unmatched and empty, got %v", v)
		}
	})
}

func TestCompileForSidecarTunAndRuleSetCacheAndValidationCache(t *testing.T) {
	h := newSubHarness(t)
	ctx := context.Background()

	countFile := filepath.Join(t.TempDir(), "check-count.txt")
	counterSrcDir := t.TempDir()
	counterSrc := fmt.Sprintf(`package main
import (
	"fmt"
	"os"
)
func main() {
	if len(os.Args) >= 4 && os.Args[1] == "check" && os.Args[2] == "-c" {
		f, _ := os.OpenFile(%q, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
		if f != nil {
			_, _ = f.WriteString("1\n")
			_ = f.Close()
		}
		return
	}
	if len(os.Args) >= 2 && os.Args[1] == "version" {
		fmt.Println("sing-box version 1.14.3")
	}
}
`, countFile)
	counterGo := filepath.Join(counterSrcDir, "main.go")
	_ = os.WriteFile(counterGo, []byte(counterSrc), 0o600)
	binName := "sing-box"
	if runtime.GOOS == "windows" {
		binName = "sing-box.exe"
	}
	counterBin := filepath.Join(counterSrcDir, binName)
	if out, berr := exec.Command("go", "build", "-o", counterBin, counterGo).CombinedOutput(); berr != nil {
		t.Fatalf("build counter sing-box: %v\n%s", berr, string(out))
	}

	t.Setenv("ROUTEHELM_SINGBOX_BIN", "")
	t.Setenv("PATH", t.TempDir())

	extPath := filepath.Join(t.TempDir(), "minimal-tun-ext.json")
	extCfg := `{
  "outbounds": [
    {"type": "direct", "tag": "Direct"}
  ],
  "route": {
    "rule_set": [
      {"type": "remote", "tag": "geoip-cn", "format": "binary", "url": "https://testingcf.jsdelivr.net/gh/SagerNet/sing-geoip@rule-set/geoip-cn.srs"},
      {"type": "remote", "tag": "geosite-cn", "format": "binary", "url": "https://testingcf.jsdelivr.net/gh/SagerNet/sing-geosite@rule-set/geosite-cn.srs"}
    ],
    "rules": [
      {"rule_set": ["geoip-cn"], "outbound": "Direct"}
    ],
    "final": "Direct"
  }
}`
	if err := os.WriteFile(extPath, []byte(extCfg), 0o600); err != nil {
		t.Fatalf("write ext: %v", err)
	}

	cacheDir := t.TempDir()
	cachedURL := "https://testingcf.jsdelivr.net/gh/SagerNet/sing-geoip@rule-set/geoip-cn.srs"
	rsDir := proxy.RuleSetCacheDir(cacheDir)
	if err := os.MkdirAll(rsDir, 0o700); err != nil {
		t.Fatalf("mkdir rulesets: %v", err)
	}
	cachedFile := filepath.Join(rsDir, proxy.RuleSetCacheKey(cachedURL)+".srs")
	if err := os.WriteFile(cachedFile, []byte("SRS-DATA"), 0o600); err != nil {
		t.Fatalf("write cached srs: %v", err)
	}

	resWin, err := h.mgr.CompileForSidecar(ctx, subscription.SidecarCompileOptions{
		SourceKind:          "external_file",
		ExternalFilePath:    extPath,
		MixedPort:           7897,
		ClashAPIAddr:        "127.0.0.1:19190",
		RuleSetCacheDir:     cacheDir,
		DirectBypassIPs:     []string{"203.0.113.42"},
		TunEnabled:          true,
		TunStack:            "mixed",
		TunMTU:              9000,
		TunStrictRoute:      false,
		TunAutoRoute:        true,
		TunAddress:          "172.19.0.1/30",
		TunExcludeProcesses: []string{"steam.exe"},
		TargetOS:            "windows",
	})
	if err != nil {
		t.Fatalf("CompileForSidecar TUN windows: %v", err)
	}
	if resWin.TunInterface != "RouteHelmTun" || resWin.TunStack != "mixed" {
		t.Fatalf("unexpected TUN metadata: iface=%q stack=%q", resWin.TunInterface, resWin.TunStack)
	}
	if len(resWin.RemoteRuleSetURLs) != 2 {
		t.Fatalf("expected 2 RemoteRuleSetURLs, got %v", resWin.RemoteRuleSetURLs)
	}

	var doc map[string]any
	if err := json.Unmarshal(resWin.ConfigJSON, &doc); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	inbs := doc["inbounds"].([]any)
	if len(inbs) != 2 {
		t.Fatalf("expected mixed-in + tun-in (2 inbounds), got %d", len(inbs))
	}
	tunIn := inbs[1].(map[string]any)
	if tunIn["type"] != "tun" || tunIn["tag"] != "tun-in" || tunIn["interface_name"] != "RouteHelmTun" || tunIn["strict_route"] != false {
		t.Fatalf("unexpected tun-in: %+v", tunIn)
	}
	exclRaw, _ := json.Marshal(tunIn["route_exclude_address"])
	for _, want := range []string{"127.0.0.0/8", "169.254.0.0/16", "224.0.0.0/4", "255.255.255.255/32", "203.0.113.42/32"} {
		if !strings.Contains(string(exclRaw), want) {
			t.Fatalf("expected %s in route_exclude_address: %s", want, string(exclRaw))
		}
	}

	routeObj := doc["route"].(map[string]any)
	if routeObj["auto_detect_interface"] != true {
		t.Fatalf("expected route.auto_detect_interface=true for TUN")
	}
	rules := routeObj["rules"].([]any)
	if len(rules) < 4 {
		t.Fatalf("expected sniff + hijack-dns + process_name + antiloop rules, got %d", len(rules))
	}
	if rules[0].(map[string]any)["action"] != "sniff" || rules[1].(map[string]any)["action"] != "hijack-dns" {
		t.Fatalf("expected sniff & hijack-dns prepended, got %+v %+v", rules[0], rules[1])
	}
	procRuleRaw, _ := json.Marshal(rules[2])
	for _, procName := range []string{"routehelm.exe", "routehelm-service.exe", "steam.exe"} {
		if !strings.Contains(string(procRuleRaw), procName) {
			t.Fatalf("expected %s in process_name bypass rule: %s", procName, string(procRuleRaw))
		}
	}

	dnsObj, ok := doc["dns"].(map[string]any)
	if !ok || len(dnsObj["servers"].([]any)) == 0 {
		t.Fatalf("expected synthesized sing-box 1.14 typed dns section when omitted")
	}
	if routeObj["default_domain_resolver"] == nil {
		t.Fatalf("expected route.default_domain_resolver to be populated")
	}

	rsList := routeObj["rule_set"].([]any)
	rs0 := rsList[0].(map[string]any)
	rs1 := rsList[1].(map[string]any)
	if rs0["type"] != "local" || rs0["path"] != cachedFile {
		t.Fatalf("expected cached geoip-cn rewritten to local path %q, got %+v", cachedFile, rs0)
	}
	if rs1["type"] != "remote" {
		t.Fatalf("expected uncached geosite-cn to remain remote, got %+v", rs1)
	}

	resDarwinAuto, err := h.mgr.CompileForSidecar(ctx, subscription.SidecarCompileOptions{
		SourceKind:       "external_file",
		ExternalFilePath: extPath,
		TunEnabled:       true,
		TunAutoRoute:     true,
		TunInterfaceName: "RouteHelmTun",
		TargetOS:         "darwin",
	})
	if err != nil {
		t.Fatalf("CompileForSidecar darwin: %v", err)
	}
	var docDarwin map[string]any
	_ = json.Unmarshal(resDarwinAuto.ConfigJSON, &docDarwin)
	darwinTun := docDarwin["inbounds"].([]any)[1].(map[string]any)
	if _, hasIface := darwinTun["interface_name"]; hasIface {
		t.Fatalf("darwin must omit non-utun interface_name, got %v", darwinTun["interface_name"])
	}

	resLinux, err := h.mgr.CompileForSidecar(ctx, subscription.SidecarCompileOptions{
		SourceKind:       "external_file",
		ExternalFilePath: extPath,
		TunEnabled:       true,
		TunAutoRoute:     true,
		TargetOS:         "linux",
	})
	if err != nil {
		t.Fatalf("CompileForSidecar linux: %v", err)
	}
	if resLinux.TunInterface != "rhtun0" {
		t.Fatalf("expected linux default TunInterface=rhtun0, got %q", resLinux.TunInterface)
	}

	optsCache := subscription.SidecarCompileOptions{
		SourceKind:        "external_file",
		ExternalFilePath:  extPath,
		MixedPort:         7897,
		ClashAPIAddr:      "127.0.0.1:19191",
		CustomSingBoxPath: counterBin,
	}
	if _, err := h.mgr.CompileForSidecar(ctx, optsCache); err != nil {
		t.Fatalf("first CompileForSidecar with checker: %v", err)
	}
	if _, err := h.mgr.CompileForSidecar(ctx, optsCache); err != nil {
		t.Fatalf("second CompileForSidecar with checker: %v", err)
	}
	rawCounts, err := os.ReadFile(countFile)
	if err != nil {
		t.Fatalf("read count file: %v", err)
	}
	lines := strings.Split(strings.TrimSpace(string(rawCounts)), "\n")
	if len(lines) != 1 {
		t.Fatalf("expected validation gate cache to skip second sing-box check subprocess (want 1 invocation, got %d)", len(lines))
	}
}
