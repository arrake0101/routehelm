package agent

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"routehelm/internal/config"
)

func TestBlock45_SubAgentContextRef_AssemblyHITLPreview_AndSanitizedDelivery(t *testing.T) {
	mgr, _, _, cfg, subPort, _, _, _, _, _ := newWave21TestHarness(t)
	setCapTest(t, cfg, config.PatchOp{Path: "agent.autonomy", Value: "strict"})
	ctx := context.Background()

	const rawSubToken = "super_secret_cf_sub_token_abcdef1234567890"
	subPort.secretTokenToTestScrub = rawSubToken
	subPort.overview = map[string]any{
		"nodes": []map[string]any{
			{"id": "n-self-1", "name": "JP-VLESS", "sourceType": "self_hosted", "tier": "strict"},
			{"id": "n-ext-1", "name": "Sakura-SG-01", "sourceType": "subscription", "subscriptionId": "src-sakura", "tier": "proxy"},
		},
		"sources": []map[string]any{
			{"id": "src-sakura", "name": "SakuraCat", "defaultTier": "proxy", "nodeCount": 12, "totalNodeCount": 104},
		},
		"subscriptionProfiles": []map[string]any{
			{
				"id":                     "sp_cf_unified",
				"name":                   "Unified CF Profile",
				"targetFormat":           "singbox_mobile",
				"publishMode":            "cloudflare_worker",
				"cloudflareConnectorId":  "cloudflare",
				"cloudflareWorkerName":   "routehelm-sub",
				"regionAutoGroups":       true,
				"remoteQuotaHeaderMode":  "auto",
				"injectRemoteQuotaNodes": true,
				"strictGuard":            true,
				"publishVersion":         3,
				"nodeFilter": map[string]any{
					"selectionMode": "rule",
					"sourceIds":     []string{"src-sakura"},
				},
			},
		},
	}

	// 1. Test subscription_profile ContextRef hydration (redacted, includes profile + counts)
	hydrated := mgr.hydrateContextRefsForLLM(ctx, []ContextRef{
		{Type: "subscription_profile", ID: "sp_cf_unified", Label: "Unified CF Profile"},
	})
	if !strings.Contains(hydrated, "sp_cf_unified") || !strings.Contains(hydrated, "cloudflare_worker") || !strings.Contains(hydrated, `"totalSources":1`) {
		t.Fatalf("unexpected subscription_profile ContextRef hydration:\n%s", hydrated)
	}
	if strings.Contains(hydrated, rawSubToken) {
		t.Fatalf("SECRET LEAK in ContextRef hydration!")
	}

	sess, err := mgr.CreateSession(ctx, CreateSessionInput{Title: "Block45 Sub Agent Test"})
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}

	// 2. Test sub_preview_compile attaches assemblySummary without leaking raw token
	prevOut, err := mustExecTool(t, mgr, sess.ID, "sub_preview_compile", map[string]any{
		"profileId": "sp_cf_unified",
	})
	if err != nil {
		t.Fatalf("sub_preview_compile: %v", err)
	}
	prevJSON, _ := json.Marshal(prevOut.Result)
	if !strings.Contains(string(prevJSON), `"assemblySummary"`) || !strings.Contains(string(prevJSON), `"cloudflare_worker"`) {
		t.Fatalf("expected assemblySummary in sub_preview_compile result: %s", string(prevJSON))
	}
	if strings.Contains(string(prevJSON), rawSubToken) {
		t.Fatalf("SECRET LEAK in sub_preview_compile result!")
	}

	// 3. Test sub_profile_publish action=save with Cloudflare Worker + all 4 assembly options populates HITL SubscriptionPreview
	saveOut, err := mustExecTool(t, mgr, sess.ID, "sub_profile_publish", map[string]any{
		"action":                 "save",
		"name":                   "Unified CF Profile",
		"targetFormat":           "singbox_mobile",
		"publishMode":            "cloudflare_worker",
		"regionAutoGroups":       true,
		"remoteQuotaHeaderMode":  "tightest",
		"injectRemoteQuotaNodes": true,
		"cloudflareConnectorId":  "cloudflare",
		"cloudflareWorkerName":   "routehelm-sub",
		"nodeFilter": map[string]any{
			"selectionMode": "rule",
			"sourceIds":     []string{"src-sakura"},
		},
	})
	if err != nil {
		t.Fatalf("sub_profile_publish save: %v", err)
	}
	if saveOut.PendingHITL == nil || saveOut.ApprovalPart == nil {
		t.Fatalf("expected HITL approval for sub_profile_publish save")
	}
	if saveOut.PendingHITL.SubscriptionPreview == nil || saveOut.ApprovalPart.SubscriptionPreview == nil {
		t.Fatalf("expected SubscriptionPreview attached to HITLState and UIMessagePart")
	}
	sp := saveOut.PendingHITL.SubscriptionPreview
	if sp.PublishMode != "cloudflare_worker" || !sp.RegionAutoGroups || sp.RemoteQuotaHeaderMode != "tightest" || !sp.InjectRemoteQuotaNodes || sp.ExternalSourceCount != 1 {
		t.Fatalf("unexpected SubscriptionPreview on save: %+v", sp)
	}

	// 4. Test sub_profile_publish action=publish -> HITL preview + approved sanitized delivery card (ZERO raw token!)
	pubProp, err := mustExecTool(t, mgr, sess.ID, "sub_profile_publish", map[string]any{
		"action":    "publish",
		"profileId": "sp_cf_unified",
	})
	if err != nil {
		t.Fatalf("sub_profile_publish publish proposal: %v", err)
	}
	if pubProp.PendingHITL == nil || pubProp.PendingHITL.SubscriptionPreview == nil {
		t.Fatalf("expected SubscriptionPreview on publish HITL proposal")
	}
	if pubProp.PendingHITL.SubscriptionPreview.CloudflareWorkerName != "routehelm-sub" {
		t.Fatalf("expected worker name on publish HITL preview, got %+v", pubProp.PendingHITL.SubscriptionPreview)
	}

	// Verify hitlRecordToState persists & restores SubscriptionPreview from SQLite!
	rec, err := mgr.store.GetHITLRequest(ctx, pubProp.PendingHITL.ApprovalID)
	if err != nil {
		t.Fatalf("GetHITLRequest: %v", err)
	}
	restored := hitlRecordToState(rec)
	if restored.SubscriptionPreview == nil || restored.SubscriptionPreview.PublishMode != "cloudflare_worker" {
		t.Fatalf("expected hitlRecordToState to restore SubscriptionPreview, got %+v", restored.SubscriptionPreview)
	}

	// Execute approved publish via executeApprovedManagedHITL and check sanitized delivery metadata
	execRes, err := mgr.executeApprovedManagedHITL(ctx, rec)
	if err != nil {
		t.Fatalf("executeApprovedManagedHITL publish: %v", err)
	}
	execJSON, _ := json.Marshal(execRes)
	if strings.Contains(string(execJSON), rawSubToken) {
		t.Fatalf("SECRET LEAK: raw publish token leaked into executeWave21HITL result: %s", string(execJSON))
	}
	delivery, ok := execRes["delivery"].(map[string]any)
	if !ok || delivery == nil {
		t.Fatalf("expected structured delivery object in publish result: %s", string(execJSON))
	}
	if delivery["profileId"] != "sp_cf_unified" || delivery["verified"] != true || intFromMap(delivery, "nodeCount") != 4 {
		t.Fatalf("unexpected delivery metadata: %+v", delivery)
	}
	if delivery["deployMode"] != delivery["publishMode"] {
		t.Fatalf("expected deployMode to match publishMode in delivery: %+v", delivery)
	}
	if _, hasTargetFormat := delivery["targetFormat"]; !hasTargetFormat {
		t.Fatalf("expected targetFormat field in delivery: %+v", delivery)
	}
}

func TestBlock45_CloudflareSkillSyncAndPrefilledURL(t *testing.T) {
	var wantURL string
	for _, spec := range config.DefaultBuiltinConnectorSpecs() {
		if spec.ID == config.BuiltinConnectorCloudflare {
			wantURL = strings.TrimSpace(spec.ConsoleURL)
			break
		}
	}
	if wantURL == "" || !strings.Contains(wantURL, "permissionGroupKeys=") {
		t.Fatalf("expected pre-filled Cloudflare ConsoleURL in default_connectors.go, got %q", wantURL)
	}

	origWD, err := os.Getwd()
	if err != nil {
		t.Fatalf("Getwd: %v", err)
	}
	repoRoot := filepath.Clean(filepath.Join(origWD, "..", ".."))
	if err := os.Chdir(repoRoot); err != nil {
		t.Fatalf("Chdir repo root %s: %v", repoRoot, err)
	}
	t.Cleanup(func() { _ = os.Chdir(origWD) })

	// 1. Verify embedded skill exists and matches disk data/skills overlay whenever present locally
	// (data/ is gitignored on clean CI checkouts, where embedded builtin_skills is the source of truth).
	embedBytes, err := os.ReadFile(filepath.Join(repoRoot, "internal", "agent", "builtin_skills", "cloudflare", "SKILL.md"))
	if err != nil {
		t.Fatalf("read builtin cloudflare SKILL.md: %v", err)
	}
	norm := func(b []byte) string { return strings.ReplaceAll(string(b), "\r\n", "\n") }
	if !strings.Contains(norm(embedBytes), wantURL) {
		t.Fatalf("internal/agent/builtin_skills/cloudflare/SKILL.md missing pre-filled URL %q", wantURL)
	}
	if diskBytes, derr := os.ReadFile(filepath.Join(repoRoot, "data", "skills", "cloudflare", "SKILL.md")); derr == nil {
		if norm(embedBytes) != norm(diskBytes) {
			t.Fatalf("data/skills/cloudflare/SKILL.md drifted from internal/agent/builtin_skills/cloudflare/SKILL.md")
		}
	} else if !os.IsNotExist(derr) {
		t.Fatalf("read data/skills/cloudflare/SKILL.md: %v", derr)
	}

	// 2. Verify LoadSkillsReadOnly() from repo root returns the cloudflare skill WITH the pre-filled URL.
	var cfSkill *SkillSOP
	for _, s := range LoadSkillsReadOnly() {
		if s.ID == "cloudflare" {
			cp := s
			cfSkill = &cp
			break
		}
	}
	if cfSkill == nil {
		t.Fatalf("cloudflare skill not found via LoadSkillsReadOnly()")
	}
	if !strings.Contains(cfSkill.Content, wantURL) {
		t.Fatalf("LoadSkillsReadOnly() cloudflare skill missing pre-filled URL %q", wantURL)
	}
}
