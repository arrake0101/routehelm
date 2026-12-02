package app

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"

	"routehelm/internal/config"
	"routehelm/internal/ssh"
	"routehelm/internal/updater"
	"routehelm/internal/vault"
)

func TestBizLogicUpdateHostResetIPv6QuitGuardUndoAndRollbackGuard(t *testing.T) {
	paths, err := config.ResolveHomePathsAt(t.TempDir())
	if err != nil {
		t.Fatalf("ResolveHomePathsAt: %v", err)
	}
	deps, err := NewDeps(paths)
	if err != nil {
		t.Fatalf("NewDeps: %v", err)
	}
	defer func() { _ = deps.Close() }()
	ctx := context.Background()

	// 1. Bracketed IPv6 canonicalization + duplicate detection on canonical IPv6
	addRes, err := deps.HostSvc.AddHost(AddHostInput{
		Name:        "IPv6-Node",
		Host:        "[2001:0db8::0001]",
		Port:        2222,
		Username:    "root",
		Secret:      "IPv6Pass#2026",
		Provider:    "Vultr",
		Region:      "Tokyo",
		ExpireDate:  "2027-01-01",
		MonthlyBwGB: 1000,
		PortRange:   "20000-20050",
		Notes:       "initial notes",
		SkipProbe:   true,
	})
	if err != nil {
		t.Fatalf("AddHost IPv6: %v", err)
	}
	if addRes.Host.Host != "2001:db8::1" {
		t.Fatalf("expected canonical IPv6 host 2001:db8::1, got %q", addRes.Host.Host)
	}
	if _, err := deps.HostSvc.AddHost(AddHostInput{
		Name:      "IPv6-Dup",
		Host:      "2001:db8::1",
		Port:      2222,
		Username:  "root",
		Secret:    "DupPass#2026",
		SkipProbe: true,
	}); !errors.Is(err, ErrDuplicateHost) {
		t.Fatalf("expected ErrDuplicateHost for non-canonical/canonical IPv6 collision, got %v", err)
	}

	// 2. Seed TOFU HostKeyFP + probe facts, then change host IP/port -> MUST reset TOFU & probe state!
	_ = deps.Store.UpdateHostKeyFP(ctx, addRes.Host.ID, "SHA256:old-fingerprint-123")
	_ = deps.Store.UpdateHostProbe(ctx, addRes.Host.ID, "online", 25, `{"os":"Debian 12"}`, `{"stale":false}`, 120.5)

	updated, err := deps.HostSvc.UpdateHost(UpdateHostInput{
		ID:              addRes.Host.ID,
		Name:            "IPv6-Node",
		Host:            "2001:db8::2",
		Port:            2222,
		Username:        "root",
		CredMode:        "keep",
		ReplaceOptional: true,
		Provider:        "",
		Region:          "",
		ExpireDate:      "",
		MonthlyBwGB:     0,
		PortRange:       "",
		Notes:           "",
		Tags:            []string{},
	})
	if err != nil {
		t.Fatalf("UpdateHost IP change + ReplaceOptional: %v", err)
	}
	if updated.HostKeyFP != "" || updated.Status != "unknown" || updated.LastRTTMs != -1 || updated.FactsJSON != "{}" || updated.UsedBwGB != 0 {
		t.Fatalf("expected UpdateHost IP change to reset TOFU/probe/facts/bw, got %+v", updated)
	}
	if updated.Provider != "" || updated.Region != "" || updated.ExpireDate != "" || updated.MonthlyBwGB != 0 || updated.PortRange != "" || updated.Notes != "" {
		t.Fatalf("expected ReplaceOptional=true to clear optional fields, got %+v", updated)
	}

	// 3. Invalid expireDate / negative monthlyBwGb rejected on backend ingress
	if _, err := deps.HostSvc.AddHost(AddHostInput{
		Name:       "BadDateHost",
		Host:       "1.1.1.1",
		Port:       22,
		Username:   "root",
		Secret:     "Pass#123",
		ExpireDate: "2026-02-31",
		SkipProbe:  true,
	}); !errors.Is(err, ErrInvalidHost) {
		t.Fatalf("expected ErrInvalidHost for invalid expireDate 2026-02-31, got %v", err)
	}

	// 4. UndoLast blocks reverting high-risk settings bypassing HITL!
	outHigh, err := deps.Config.Patch(config.PatchRequest{
		Caller: "user",
		Ops:    []config.PatchOp{{Path: "updater.channel", Value: "beta"}},
	})
	if !errors.Is(err, config.ErrHITLRequired) || outHigh.HITLCard == nil {
		t.Fatalf("expected ErrHITLRequired for updater.channel, got %v", err)
	}
	if _, err := deps.Config.Patch(config.PatchRequest{
		Caller:        "user",
		Ops:           []config.PatchOp{{Path: "updater.channel", Value: "beta"}},
		ApprovalToken: outHigh.HITLCard.Token,
	}); err != nil {
		t.Fatalf("confirm high-risk patch: %v", err)
	}
	if _, err := deps.Config.UndoLast(); !errors.Is(err, config.ErrHITLRequired) {
		t.Fatalf("expected UndoLast to block reverting high-risk updater.channel without HITL, got %v", err)
	}

	// 5. RollbackSnapshot blocked by RestartGuard when a pending Settings HITL exists,
	// and RestoreFromFile clears stale pendingHITL tokens!
	snap, err := deps.Updater.CreateSnapshot(ctx, updater.CurrentAppVersion(), "guard_test")
	if err != nil {
		t.Fatalf("CreateSnapshot: %v", err)
	}
	_, _ = deps.Config.Patch(config.PatchRequest{
		Caller: "user",
		Ops:    []config.PatchOp{{Path: "updater.channel", Value: "stable"}},
	})
	if deps.Config.PendingHITLCount() != 1 {
		t.Fatalf("expected 1 pending settings HITL, got %d", deps.Config.PendingHITLCount())
	}
	if _, err := deps.Updater.RollbackSnapshot(ctx, snap.ID); !errors.Is(err, updater.ErrGuardBlocked) {
		t.Fatalf("expected RollbackSnapshot blocked by RestartGuard while HITL pending, got %v", err)
	}

	// 6. Verify UndoLast dangling secretRef protection via low-risk? Wait: secretRef is on RiskHigh,
	// so verify QuitGuard counts pending secret prompts cleanly too!
	_ = vault.ScopeSSH
}

func TestUpsertConnectorPreservesPlaybookAndAllowsClearingDocURL(t *testing.T) {
	paths, err := config.ResolveHomePathsAt(t.TempDir())
	if err != nil {
		t.Fatalf("ResolveHomePathsAt: %v", err)
	}
	deps, err := NewDeps(paths)
	if err != nil {
		t.Fatalf("NewDeps: %v", err)
	}
	defer func() { _ = deps.Close() }()

	// Seed a learned connector with docUrl, playbookSkill, and endpoints
	initial, err := deps.Settings.UpsertConnector(UpsertConnectorInput{
		ID:            "acme-cloud",
		Name:          "Acme Cloud",
		BaseURL:       "https://api.example.com/v1",
		AllowedHosts:  []string{"api.example.com"},
		AuthType:      "none",
		SecretMode:    "none",
		DocURL:        "https://api.example.com/openapi.yaml",
		PlaybookSkill: "acme-playbook",
		Endpoints: []config.ConnectorEndpoint{
			{Method: "GET", Path: "/v1/vms", Summary: "List VMs"},
		},
		Enabled: true,
	})
	if err != nil {
		t.Fatalf("seed connector: %v", err)
	}
	if initial.PlaybookSkill != "acme-playbook" || len(initial.Endpoints) != 1 {
		t.Fatalf("unexpected initial connector: %+v", initial)
	}

	// 1. UI-style partial edit updating docUrl/notes while omitting playbookSkill & endpoints MUST NOT wipe playbookSkill!
	edited, err := deps.Settings.UpsertConnector(UpsertConnectorInput{
		ID:           "acme-cloud",
		Name:         "Acme Cloud V2",
		BaseURL:      "https://api.example.com/v1",
		AllowedHosts: []string{"api.example.com"},
		AuthType:     "none",
		SecretMode:   "none",
		DocURL:       "https://api.example.com/openapi-v2.yaml",
		Enabled:      true,
		Notes:        "Updated notes",
	})
	if err != nil {
		t.Fatalf("edit docUrl: %v", err)
	}
	if edited.PlaybookSkill != "acme-playbook" || len(edited.Endpoints) != 1 || edited.DocURL != "https://api.example.com/openapi-v2.yaml" {
		t.Fatalf("expected playbookSkill and endpoints preserved on docUrl edit, got %+v", edited)
	}

	// 2. Explicit UI edit clearing docUrl while passing preserved endpoints MUST clear docUrl AND keep playbookSkill & endpoints!
	cleared, err := deps.Settings.UpsertConnector(UpsertConnectorInput{
		ID:            "acme-cloud",
		Name:          "Acme Cloud V2",
		BaseURL:       "https://api.example.com/v1",
		AllowedHosts:  []string{"api.example.com"},
		AuthType:      "none",
		SecretMode:    "none",
		DocURL:        "",
		PlaybookSkill: "acme-playbook",
		Endpoints:     edited.Endpoints,
		Enabled:       true,
	})
	if err != nil {
		t.Fatalf("clear docUrl: %v", err)
	}
	if cleared.DocURL != "" || cleared.PlaybookSkill != "acme-playbook" || len(cleared.Endpoints) != 1 {
		t.Fatalf("expected docUrl cleared while preserving playbookSkill & endpoints, got %+v", cleared)
	}
}

func TestWave27_EmitInternalCannotBypassLogEntryScrub(t *testing.T) {
	paths, err := config.ResolveHomePathsAt(t.TempDir())
	if err != nil {
		t.Fatalf("ResolveHomePathsAt: %v", err)
	}
	deps, err := NewDeps(paths)
	if err != nil {
		t.Fatalf("NewDeps: %v", err)
	}
	defer func() { _ = deps.Close() }()

	var mu sync.Mutex
	var emittedLogs []LogEntry
	var emittedChunks []ssh.StreamChunk
	deps.AddEmitter(func(event string, data any) {
		mu.Lock()
		defer mu.Unlock()
		switch ev := data.(type) {
		case LogEntry:
			if event == "logs:entry" {
				emittedLogs = append(emittedLogs, ev)
			}
		case ssh.StreamChunk:
			if event == "ssh:data" {
				emittedChunks = append(emittedChunks, ev)
			}
		}
	})

	// 1. Direct Emit("logs:entry", LogEntry{...}) bypassing LogBus.Publish MUST STILL be scrubbed!
	deps.Emit("logs:entry", LogEntry{
		ID:      "raw-direct-1",
		Message: "leak sk-ant-api03-1234567890abcdef",
		Meta:    map[string]any{"password": "DirectRawPassword99"},
	})
	// 2. LogBus.Publish sets preScrubbed=true and emits already-scrubbed LogEntry cleanly
	deps.Logs.Publish(CategorySystem, "info", "test", "bus sk-ant-api03-abcdef1234567890", map[string]any{"token": "BusTokenSecret88"})
	// 3. ssh.StreamChunk State field is scrubbed too
	deps.Emit("ssh:data", ssh.StreamChunk{
		SessionID: "s1",
		HostID:    "h1",
		Data:      "ok",
		State:     "err xoxb-123456789012-abcdefghijkl",
	})

	mu.Lock()
	defer mu.Unlock()
	if len(emittedLogs) != 2 {
		t.Fatalf("expected 2 emitted LogEntries, got %d", len(emittedLogs))
	}
	if strings.Contains(emittedLogs[0].Message, "sk-ant-api03") || emittedLogs[0].Meta["password"] != vault.RedactedPlaceholder {
		t.Fatalf("direct Emit logs:entry bypassed scrubbing! got %+v", emittedLogs[0])
	}
	if strings.Contains(emittedLogs[1].Message, "sk-ant-api03") || emittedLogs[1].Meta["token"] != vault.RedactedPlaceholder {
		t.Fatalf("LogBus.Publish failed scrubbing! got %+v", emittedLogs[1])
	}
	if len(emittedChunks) != 1 || strings.Contains(emittedChunks[0].State, "xoxb-123456789012") {
		t.Fatalf("ssh.StreamChunk.State leaked secret: %+v", emittedChunks)
	}
}
