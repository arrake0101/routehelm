package agent

import (
	"context"
	"encoding/json"
	"testing"

	"routehelm/internal/config"
)

func TestSubProfilePublish_CustomDomain_Schema_InPlaceSave_AndPublishOverride(t *testing.T) {
	mgr, _, _, cfg, subPort, _, _, _, _, _ := newWave21TestHarness(t)
	setCapTest(t, cfg, config.PatchOp{Path: "agent.autonomy", Value: "strict"})
	ctx := context.Background()

	// 1. Verify sub_profile_publish tool schema exposes cloudflareCustomDomain and cloudflareWorkerName.
	defs := getOrBuildToolDefinitions(cfg.Get().Agent.Capabilities)
	var subPubDef *LLMToolDef
	for i := range defs {
		if defs[i].Name == "sub_profile_publish" {
			subPubDef = &defs[i]
			break
		}
	}
	if subPubDef == nil {
		t.Fatalf("sub_profile_publish tool definition not found")
	}
	props, _ := subPubDef.Parameters["properties"].(map[string]any)
	if _, ok := props["cloudflareCustomDomain"]; !ok {
		t.Fatalf("expected cloudflareCustomDomain property in sub_profile_publish schema")
	}
	if _, ok := props["cloudflareWorkerName"]; !ok {
		t.Fatalf("expected cloudflareWorkerName property in sub_profile_publish schema")
	}

	subPort.overview = map[string]any{
		"nodes": []map[string]any{
			{"id": "n-self-1", "name": "HK-VLESS", "sourceType": "self_hosted", "tier": "strict"},
		},
		"sources": []map[string]any{},
		"subscriptionProfiles": []map[string]any{
			{
				"id":                    "sp_existing_cf",
				"name":                  "Existing CF Sub",
				"targetFormat":          "singbox_mobile",
				"publishMode":           "cloudflare_worker",
				"cloudflareConnectorId": "cloudflare",
				"cloudflareWorkerName":  "routehelm-sub",
				"publicBaseUrl":         "https://routehelm-sub.oldsub.workers.dev",
				"publishVersion":        2,
			},
		},
	}

	sess, err := mgr.CreateSession(ctx, CreateSessionInput{Title: "Sub CF Custom Domain Agent Test"})
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}

	// 2. action=save with top-level profileId + publicBaseUrl (non-workers.dev) must:
	//    - propagate profileId into nested profile.id (in-place update, no duplicate profile!)
	//    - auto-promote publicBaseUrl -> cloudflareCustomDomain in cloudflare_worker mode!
	saveProp, err := mustExecTool(t, mgr, sess.ID, "sub_profile_publish", map[string]any{
		"action":    "save",
		"profileId": "sp_existing_cf",
		"profile": map[string]any{
			"name":          "Existing CF Sub",
			"targetFormat":  "singbox_mobile",
			"publishMode":   "cloudflare_worker",
			"publicBaseUrl": "https://sub.mydomain.xyz",
		},
	})
	if err != nil {
		t.Fatalf("sub_profile_publish save: %v", err)
	}
	if saveProp.PendingHITL == nil || saveProp.PendingHITL.SubscriptionPreview == nil {
		t.Fatalf("expected HITL SubscriptionPreview on save")
	}
	if saveProp.PendingHITL.SubscriptionPreview.CloudflareCustomDomain != "https://sub.mydomain.xyz" {
		t.Fatalf("expected promoted CloudflareCustomDomain in HITL preview, got %+v", saveProp.PendingHITL.SubscriptionPreview)
	}
	saveRec, err := mgr.store.GetHITLRequest(ctx, saveProp.PendingHITL.ApprovalID)
	if err != nil {
		t.Fatalf("GetHITLRequest save: %v", err)
	}
	if _, err := mgr.executeApprovedManagedHITL(ctx, saveRec); err != nil {
		t.Fatalf("executeApprovedManagedHITL save: %v", err)
	}
	subPort.mu.Lock()
	if len(subPort.savedSubProfiles) != 1 {
		subPort.mu.Unlock()
		t.Fatalf("expected 1 SaveSubscriptionProfile call, got %d", len(subPort.savedSubProfiles))
	}
	saved1 := subPort.savedSubProfiles[0]
	subPort.mu.Unlock()
	if saved1["id"] != "sp_existing_cf" {
		t.Fatalf("expected top-level profileId to propagate into saved profile.id (in-place update), got %v", saved1["id"])
	}
	if saved1["cloudflareCustomDomain"] != "https://sub.mydomain.xyz" {
		t.Fatalf("expected publicBaseUrl promoted to cloudflareCustomDomain, got %v", saved1["cloudflareCustomDomain"])
	}

	// 3. action=save with customDomain alias (snake/camel) normalizes to cloudflareCustomDomain.
	aliasProp, err := mustExecTool(t, mgr, sess.ID, "sub_profile_publish", map[string]any{
		"action":        "save",
		"profileId":     "sp_existing_cf",
		"name":          "Existing CF Sub",
		"publishMode":   "cloudflare_worker",
		"custom_domain": "sub.alias.example.org",
	})
	if err != nil {
		t.Fatalf("sub_profile_publish save alias: %v", err)
	}
	aliasRec, err := mgr.store.GetHITLRequest(ctx, aliasProp.PendingHITL.ApprovalID)
	if err != nil {
		t.Fatalf("GetHITLRequest alias: %v", err)
	}
	if _, err := mgr.executeApprovedManagedHITL(ctx, aliasRec); err != nil {
		t.Fatalf("executeApprovedManagedHITL alias: %v", err)
	}
	subPort.mu.Lock()
	saved2 := subPort.savedSubProfiles[len(subPort.savedSubProfiles)-1]
	subPort.mu.Unlock()
	if saved2["cloudflareCustomDomain"] != "sub.alias.example.org" {
		t.Fatalf("expected custom_domain alias normalized to cloudflareCustomDomain, got %v", saved2["cloudflareCustomDomain"])
	}

	// 4. action=publish with direct cloudflareCustomDomain override merges & saves BEFORE PublishSubscription!
	pubProp, err := mustExecTool(t, mgr, sess.ID, "sub_profile_publish", map[string]any{
		"action":                 "publish",
		"profileId":              "sp_existing_cf",
		"cloudflareCustomDomain": "sub.direct-publish.example.net",
		"cloudflareWorkerName":   "my-custom-worker",
	})
	if err != nil {
		t.Fatalf("sub_profile_publish publish with override: %v", err)
	}
	if pubProp.PendingHITL == nil || pubProp.PendingHITL.SubscriptionPreview == nil {
		t.Fatalf("expected SubscriptionPreview on publish with override")
	}
	sp := pubProp.PendingHITL.SubscriptionPreview
	if sp.CloudflareCustomDomain != "sub.direct-publish.example.net" || sp.CloudflareWorkerName != "my-custom-worker" {
		t.Fatalf("expected HITL preview to reflect publish overrides, got %+v", sp)
	}
	pubRec, err := mgr.store.GetHITLRequest(ctx, pubProp.PendingHITL.ApprovalID)
	if err != nil {
		t.Fatalf("GetHITLRequest publish: %v", err)
	}
	res, err := mgr.executeApprovedManagedHITL(ctx, pubRec)
	if err != nil {
		t.Fatalf("executeApprovedManagedHITL publish: %v", err)
	}
	resBytes, _ := json.Marshal(res)
	if len(resBytes) == 0 {
		t.Fatalf("empty publish result")
	}

	subPort.mu.Lock()
	savedCount := len(subPort.savedSubProfiles)
	lastSaved := subPort.savedSubProfiles[savedCount-1]
	pubCount := len(subPort.publishedProfiles)
	lastPubID := subPort.publishedProfiles[pubCount-1]
	subPort.mu.Unlock()

	if savedCount != 3 {
		t.Fatalf("expected publish override to persist via SaveSubscriptionProfile before publishing (want 3 saves, got %d)", savedCount)
	}
	if lastSaved["id"] != "sp_existing_cf" ||
		lastSaved["cloudflareCustomDomain"] != "sub.direct-publish.example.net" ||
		lastSaved["cloudflareWorkerName"] != "my-custom-worker" {
		t.Fatalf("unexpected merged profile saved before publish: %+v", lastSaved)
	}
	if lastPubID != "sp_existing_cf" {
		t.Fatalf("expected PublishSubscription called for sp_existing_cf, got %q", lastPubID)
	}
}
