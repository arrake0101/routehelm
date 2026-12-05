package app

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"routehelm/internal/proxy"
	"routehelm/internal/subscription"
	"routehelm/internal/vault"
)

func TestProxyService_BuiltinSnapshotDecouplingManualAndAutoUpdate(t *testing.T) {
	deps := newTestProxyDeps(t)
	ctx := context.Background()

	// Seed initial self-hosted proxy node + built-in subscription profile
	sec1, err := deps.Vault.Store(ctx, vault.ScopeNode, "Node1", vault.KindNodeSecret, vault.SecretPayload{
		Secret: `{"password":"pass-node-1"}`,
	})
	if err != nil {
		t.Fatalf("vault.Store node1: %v", err)
	}
	if _, err := deps.Subscription.SaveNode(ctx, subscription.ProxyNode{
		Name:       "Node-Alpha",
		SourceType: "self_hosted",
		HostID:     "h-alpha",
		Protocol:   "trojan",
		Server:     "198.51.100.41",
		Port:       443,
		ConfigJSON: `{"sni":"alpha.example.com"}`,
		SecretRef:  sec1.Ref,
		Tier:       "quality",
		IsPrimary:  true,
		Region:     "JP",
	}); err != nil {
		t.Fatalf("SaveNode alpha: %v", err)
	}

	prof, err := deps.Subscription.SaveSubscriptionProfile(ctx, subscription.SubscriptionProfile{
		Name:         "Desktop Main",
		TargetFormat: "singbox_desktop",
		PublishMode:  "local_export",
		FileSlug:     "desktop-main",
		StrictGuard:  false,
		NodeFilter: subscription.SubscriptionNodeFilter{
			SelectionMode: "rule",
		},
	})
	if err != nil {
		t.Fatalf("SaveSubscriptionProfile: %v", err)
	}

	// Publish once (local_export) so PublishVersion becomes 1
	pub1, err := deps.Subscription.ExportLocalSubscription(ctx, prof.ID, "")
	if err != nil {
		t.Fatalf("ExportLocalSubscription v1: %v", err)
	}
	if pub1.Profile.PublishVersion != 1 {
		t.Fatalf("expected PublishVersion=1, got %d", pub1.Profile.PublishVersion)
	}

	// Select built-in profile in ProxyService and trigger first snapshot pinning via RefreshBuiltinProfile
	if _, err := deps.ProxySvc.SelectProfile(proxy.SourceSubscriptionProfile, prof.ID); err != nil {
		t.Fatalf("SelectProfile: %v", err)
	}
	st1, err := deps.ProxySvc.RefreshBuiltinProfile(prof.ID)
	if err != nil {
		t.Fatalf("RefreshBuiltinProfile v1: %v", err)
	}
	if st1.ActiveProfileVersion != 1 || st1.LatestPublishedVersion != 1 {
		t.Fatalf("expected loaded=1 latest=1, got loaded=%d latest=%d", st1.ActiveProfileVersion, st1.LatestPublishedVersion)
	}
	if st1.ActiveProfileLastUpdated == "" {
		t.Fatalf("expected ActiveProfileLastUpdated populated")
	}

	snapPath, err := proxy.BuiltinSnapshotFilePath(deps.Paths.DataDir, prof.ID)
	if err != nil {
		t.Fatalf("BuiltinSnapshotFilePath: %v", err)
	}
	rawSnap1, err := os.ReadFile(snapPath)
	if err != nil {
		t.Fatalf("expected pinned snapshot file at %s: %v", snapPath, err)
	}
	if !strings.Contains(string(rawSnap1), "Node-Alpha") {
		t.Fatalf("pinned snapshot missing Node-Alpha")
	}

	// Now add a draft Node-Beta to the Node Pool WITHOUT publishing or refreshing Local Proxy!
	sec2, err := deps.Vault.Store(ctx, vault.ScopeNode, "Node2", vault.KindNodeSecret, vault.SecretPayload{
		Secret: `{"password":"pass-node-2"}`,
	})
	if err != nil {
		t.Fatalf("vault.Store node2: %v", err)
	}
	if _, err := deps.Subscription.SaveNode(ctx, subscription.ProxyNode{
		Name:       "Node-Beta-Draft",
		SourceType: "self_hosted",
		HostID:     "h-beta",
		Protocol:   "trojan",
		Server:     "198.51.100.42",
		Port:       443,
		ConfigJSON: `{"sni":"beta.example.com"}`,
		SecretRef:  sec2.Ref,
		Tier:       "quality",
		IsPrimary:  true,
		Region:     "SG",
	}); err != nil {
		t.Fatalf("SaveNode beta: %v", err)
	}

	// Verify pinned snapshot file was NOT mutated by draft node pool edit!
	rawSnapAfterDraft, err := os.ReadFile(snapPath)
	if err != nil {
		t.Fatalf("ReadFile after draft: %v", err)
	}
	if strings.Contains(string(rawSnapAfterDraft), "Node-Beta-Draft") {
		t.Fatalf("draft node edit mutated pinned built-in snapshot!")
	}

	// Verify CompileForSidecar using the pinned snapshot stays decoupled from draft pool!
	compiledDecoupled, err := deps.Subscription.CompileForSidecar(ctx, subscription.SidecarCompileOptions{
		SourceKind:       proxy.SourceSubscriptionProfile,
		ProfileID:        prof.ID,
		SnapshotFilePath: snapPath,
	})
	if err != nil {
		t.Fatalf("CompileForSidecar from snapshot: %v", err)
	}
	if strings.Contains(string(compiledDecoupled.ConfigJSON), "Node-Beta-Draft") {
		t.Fatalf("CompileForSidecar with SnapshotFilePath pulled draft Node-Beta-Draft!")
	}
	if compiledDecoupled.ProfileName != "Desktop Main" {
		t.Fatalf("expected ProfileName='Desktop Main', got %q", compiledDecoupled.ProfileName)
	}
	foundSnapSecret := false
	for _, s := range compiledDecoupled.ExtraSecrets {
		if s == "pass-node-1" {
			foundSnapSecret = true
			break
		}
	}
	if !foundSnapSecret {
		t.Fatalf("expected CompileForSidecar snapshot path to retain ExtraSecrets for log scrubbing, got %v", compiledDecoupled.ExtraSecrets)
	}

	// Configure autoUpdate via HTTP Bridge RPC and verify interval clamping (>=15)
	handler := NewHTTPHandler(deps, nil)
	recSet, bodySet := callProxyRPC(t, handler, "ProxyService.UpdateBuiltinProfileSettings", map[string]any{
		"profileId":       prof.ID,
		"autoUpdate":      true,
		"intervalMinutes": 10, // should clamp to 15
	})
	if recSet.Code != http.StatusOK {
		t.Fatalf("UpdateBuiltinProfileSettings HTTP %d: %v", recSet.Code, bodySet)
	}
	resMap, _ := bodySet["result"].(map[string]any)
	if resMap["activeProfileAutoUpdate"] != true {
		t.Fatalf("expected activeProfileAutoUpdate=true, got %v", resMap["activeProfileAutoUpdate"])
	}
	if gotInt, _ := resMap["activeProfileAutoUpdateInterval"].(float64); int(gotInt) != 15 {
		t.Fatalf("expected clamped interval=15, got %v", resMap["activeProfileAutoUpdateInterval"])
	}

	// Auto-updater must NOT refresh while latestPublishedVersion == activeProfileVersion (even if draft nodes changed!)
	if cnt := deps.ProxySvc.runDueBuiltinProfileUpdates(ctx); cnt != 0 {
		t.Fatalf("expected 0 auto-updates when no newer published version exists, got %d", cnt)
	}

	// Publish v2 -> LatestPublishedVersion becomes 2 while ActiveProfileVersion stays 1
	pub2, err := deps.Subscription.ExportLocalSubscription(ctx, prof.ID, "")
	if err != nil {
		t.Fatalf("ExportLocalSubscription v2: %v", err)
	}
	if pub2.Profile.PublishVersion != 2 {
		t.Fatalf("expected PublishVersion=2, got %d", pub2.Profile.PublishVersion)
	}
	stPending, err := deps.ProxySvc.GetStatus()
	if err != nil {
		t.Fatalf("GetStatus: %v", err)
	}
	if stPending.ActiveProfileVersion != 1 || stPending.LatestPublishedVersion != 2 {
		t.Fatalf("expected loaded=1 latest=2 before refresh, got loaded=%d latest=%d", stPending.ActiveProfileVersion, stPending.LatestPublishedVersion)
	}

	// Backdate LastUpdated so interval has elapsed -> auto-updater smoothly refreshes to v2!
	idxPath := proxy.ExternalProfilesIndexPath(deps.Paths.DataDir)
	idxBytes, err := os.ReadFile(idxPath)
	if err != nil {
		t.Fatalf("read index.json: %v", err)
	}
	var rawIdx map[string]any
	if err := json.Unmarshal(idxBytes, &rawIdx); err != nil {
		t.Fatalf("unmarshal index.json: %v", err)
	}
	bpMap := rawIdx["builtinProfiles"].(map[string]any)
	entry := bpMap[prof.ID].(map[string]any)
	entry["lastUpdated"] = time.Now().UTC().Add(-2 * time.Hour).Format(time.RFC3339)
	updatedIdx, _ := json.MarshalIndent(rawIdx, "", "  ")
	if err := os.WriteFile(idxPath, updatedIdx, 0o600); err != nil {
		t.Fatalf("rewrite index.json: %v", err)
	}

	if cnt := deps.ProxySvc.runDueBuiltinProfileUpdates(ctx); cnt != 1 {
		t.Fatalf("expected 1 auto-update when v2 > v1 and interval elapsed, got %d", cnt)
	}
	stAfterAuto, err := deps.ProxySvc.GetStatus()
	if err != nil {
		t.Fatalf("GetStatus after auto-update: %v", err)
	}
	if stAfterAuto.ActiveProfileVersion != 2 || stAfterAuto.LatestPublishedVersion != 2 {
		t.Fatalf("expected loaded=2 latest=2 after auto-update, got loaded=%d latest=%d", stAfterAuto.ActiveProfileVersion, stAfterAuto.LatestPublishedVersion)
	}
	rawSnap2, _ := os.ReadFile(snapPath)
	if !strings.Contains(string(rawSnap2), "Node-Beta-Draft") {
		t.Fatalf("expected updated v2 snapshot to contain Node-Beta-Draft")
	}

	// Also exercise RefreshBuiltinProfile over HTTP Bridge RPC directly
	recRef, bodyRef := callProxyRPC(t, handler, "ProxyService.RefreshBuiltinProfile", map[string]any{
		"profileId": prof.ID,
	})
	if recRef.Code != http.StatusOK {
		t.Fatalf("RefreshBuiltinProfile HTTP %d: %v", recRef.Code, bodyRef)
	}
}
