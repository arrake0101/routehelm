package config

import (
	"path/filepath"
	"testing"
)

func TestDefaultBuiltinConnectorSpecsAndEmptyListContract(t *testing.T) {
	specs := DefaultBuiltinConnectorSpecs()
	if len(specs) != 3 {
		t.Fatalf("expected 3 builtin connector specs, got %d", len(specs))
	}

	byID := make(map[string]BuiltinConnectorSpec, len(specs))
	for _, sp := range specs {
		byID[sp.ID] = sp
		if len(sp.GuideSteps) == 0 || len(sp.GuideStepsEn) == 0 {
			t.Fatalf("builtin %s missing guideSteps", sp.ID)
		}
		if len(sp.QuickActions) == 0 {
			t.Fatalf("builtin %s missing quickActions", sp.ID)
		}
		if sp.ConsoleURL == "" || sp.FormatHint == "" || sp.FormatHintEn == "" {
			t.Fatalf("builtin %s missing console/format metadata", sp.ID)
		}
	}

	nw, ok := byID[BuiltinConnectorNarwhal]
	if !ok || nw.BaseURL != "https://api.fuckip.me/api/v1" || nw.AuthType != "bearer" || nw.DocURL != "https://api.fuckip.me/openapi.yaml" || nw.PlaybookSkill != "narwhal-cloud" {
		t.Fatalf("unexpected narwhal-cloud spec: %+v", nw)
	}
	hasVMs := false
	for _, ep := range nw.Endpoints {
		if ep.Path == "/vms" {
			hasVMs = true
		}
		if ep.Path == "/vps" {
			t.Fatalf("narwhal-cloud must use V2.0 /vms paths, not /vps")
		}
	}
	if !hasVMs || len(nw.Endpoints) < 15 {
		t.Fatalf("expected complete Narwhal V2.0 /vms endpoints, got %d", len(nw.Endpoints))
	}
	cf, ok := byID[BuiltinConnectorCloudflare]
	if !ok || cf.BaseURL != "https://api.cloudflare.com/client/v4" || cf.AuthType != "bearer" || cf.DocURL != "https://developers.cloudflare.com/api/" || cf.PlaybookSkill != "cloudflare" || len(cf.Endpoints) < 15 {
		t.Fatalf("unexpected cloudflare spec: %+v (endpoints=%d)", cf, len(cf.Endpoints))
	}
	ws, ok := byID[BuiltinConnectorWebshare]
	if !ok || ws.BaseURL != "https://proxy.webshare.io/api/v2" || ws.AuthType != "header" ||
		ws.DefaultHeaders["Authorization"] != "Token {{vault://connector/webshare}}" || ws.PlaybookSkill != "webshare" || len(ws.Endpoints) < 6 {
		t.Fatalf("unexpected webshare spec: %+v (endpoints=%d)", ws, len(ws.Endpoints))
	}

	// MergeBuiltinConnectors on empty persisted list exposes all 3 built-ins with Builtin=true and unconfigured status.
	merged := MergeBuiltinConnectors(nil)
	if len(merged) != 3 {
		t.Fatalf("expected MergeBuiltinConnectors(nil) to return 3 built-ins, got %d", len(merged))
	}
	for _, c := range merged {
		if !c.Builtin || c.Enabled || c.SecretRef != "" || c.HealthStatus != "unconfigured" || c.PlaybookSkill == "" || len(c.Endpoints) == 0 {
			t.Fatalf("unexpected unconfigured built-in connector: %+v", c)
		}
	}

	// Persisted config.Manager.ListConnectors() remains empty on fresh store (user overrides only).
	mgr, err := NewManager(filepath.Join(t.TempDir(), "settings.json"))
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	if got := mgr.ListConnectors(); len(got) != 0 {
		t.Fatalf("fresh config.Manager.ListConnectors() must be empty (0), got %d", len(got))
	}
}

func TestBuildConnectorConfigFromBuiltinPreservesExistingNarwhal(t *testing.T) {
	spec, ok := FindBuiltinConnectorSpec(BuiltinConnectorNarwhal)
	if !ok {
		t.Fatalf("FindBuiltinConnectorSpec(narwhal-cloud) returned false")
	}
	existing := ConnectorConfig{
		ID:            "narwhal-cloud",
		Name:          "My Narwhal",
		BaseURL:       "https://api.fuckip.me/api/v1",
		AllowedHosts:  []string{"api.fuckip.me"},
		AuthType:      "bearer",
		SecretRef:     "vault://connector/narwhal-cloud",
		DocURL:        "https://api.fuckip.me/openapi.yaml",
		PlaybookSkill: "narwhal-ops",
		Endpoints: []ConnectorEndpoint{
			{Method: "GET", Path: "/custom/endpoint", Summary: "Custom learned endpoint"},
		},
		Notes:     "keep my notes",
		CreatedAt: "2026-01-01T00:00:00Z",
	}

	merged := BuildConnectorConfigFromBuiltin(spec, "narwhal-cloud", "", "", &existing)
	if merged.SecretRef != "vault://connector/narwhal-cloud" {
		t.Fatalf("expected SecretRef preserved, got %q", merged.SecretRef)
	}
	if merged.PlaybookSkill != "narwhal-ops" || merged.Notes != "keep my notes" || merged.CreatedAt != "2026-01-01T00:00:00Z" {
		t.Fatalf("expected existing metadata preserved, got %+v", merged)
	}
	foundCustom := false
	for _, ep := range merged.Endpoints {
		if ep.Path == "/custom/endpoint" {
			foundCustom = true
		}
	}
	if !foundCustom {
		t.Fatalf("expected custom learned endpoint preserved in merged endpoints: %+v", merged.Endpoints)
	}

	// Secondary multi-account copy updates Webshare Authorization header placeholder
	wsSpec, _ := FindBuiltinConnectorSpec(BuiltinConnectorWebshare)
	ws2 := BuildConnectorConfigFromBuiltin(wsSpec, "webshare-2", "Webshare #2", "vault://connector/webshare-2", nil)
	if ws2.DefaultHeaders["Authorization"] != "Token {{vault://connector/webshare-2}}" {
		t.Fatalf("expected secondary webshare header placeholder updated, got %q", ws2.DefaultHeaders["Authorization"])
	}
}

func TestUpdateConnectorHealthWithRevSanitizesFingerprintAndPreservesSecret(t *testing.T) {
	mgr, err := NewManager(filepath.Join(t.TempDir(), "settings.json"))
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	_, saved, _, err := mgr.UpsertConnectorWithRev(ConnectorConfig{
		ID:             "narwhal-cloud",
		Name:           "Narwhal Cloud",
		BaseURL:        "https://api.fuckip.me/api/v1",
		AllowedHosts:   []string{"api.fuckip.me"},
		AuthType:       "bearer",
		SecretRef:      "vault://connector/narwhal-cloud",
		Enabled:        true,
		KeyFingerprint: "ABCDEF0123456789deadbeefEXTRA",
		KeyVersion:     1,
	})
	if err != nil {
		t.Fatalf("UpsertConnectorWithRev: %v", err)
	}
	if saved.KeyFingerprint != "abcdef0123456789" {
		t.Fatalf("expected 16-char lowercase hex fingerprint, got %q", saved.KeyFingerprint)
	}

	acct := "user@narwhal"
	exp := "2026-12-31T00:00:00Z"
	errMsg := "HTTP 401 Unauthorized"
	_, updated, _, err := mgr.UpdateConnectorHealthWithRev("narwhal-cloud", ConnectorHealthUpdate{
		HealthStatus: "expired",
		AccountLabel: &acct,
		ExpiresOn:    &exp,
		LastError:    &errMsg,
	})
	if err != nil {
		t.Fatalf("UpdateConnectorHealthWithRev: %v", err)
	}
	if updated.HealthStatus != "expired" || updated.AccountLabel != acct || updated.ExpiresOn != exp || updated.LastError != errMsg {
		t.Fatalf("unexpected health update result: %+v", updated)
	}
	if updated.SecretRef != "vault://connector/narwhal-cloud" {
		t.Fatalf("UpdateConnectorHealthWithRev must never alter SecretRef, got %q", updated.SecretRef)
	}
}

func TestSetConnectorEnabledMaterializesUnconfiguredBuiltinPreset(t *testing.T) {
	mgr, err := NewManager(filepath.Join(t.TempDir(), "settings.json"))
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	_, saved, _, err := mgr.SetConnectorEnabledWithRev("cloudflare", true)
	if err != nil {
		t.Fatalf("SetConnectorEnabledWithRev on unconfigured builtin preset: %v", err)
	}
	if !saved.Builtin || !saved.Enabled || saved.ID != "cloudflare" {
		t.Fatalf("unexpected materialized preset: %+v", saved)
	}
}
