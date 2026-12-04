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
			RealityPublicKey: "pubKeySidecar123",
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
	if clashAPI["external_controller"] != "127.0.0.1:19090" || clashAPI["secret"] != clashSecret || clashAPI["default_mode"] != "rule" {
		t.Fatalf("unexpected clash_api: %+v", clashAPI)
	}
	cacheFile := exp["cache_file"].(map[string]any)
	if cacheFile["enabled"] != true || cacheFile["path"] != cachePath {
		t.Fatalf("unexpected cache_file: %+v", cacheFile)
	}

	// 3. Anti-Loop rules immediately after sniff & hijack-dns
	route := doc["route"].(map[string]any)
	rules := route["rules"].([]any)
	if len(rules) < 5 {
		t.Fatalf("expected >=5 route rules, got %d", len(rules))
	}
	r0 := rules[0].(map[string]any)
	r1 := rules[1].(map[string]any)
	r2 := rules[2].(map[string]any)
	r3 := rules[3].(map[string]any)
	r4 := rules[4].(map[string]any)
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
		SourceKind:      "external_file",
		ExternalFilePath: extPath,
		DirectBypassIPs: []string{"198.51.100.2"},
	})
	if err != nil {
		t.Fatalf("CompileForSidecar: %v", err)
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
