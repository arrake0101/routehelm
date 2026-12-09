package config

import (
	"errors"
	"os"
	"testing"

	"routehelm/internal/i18n"
)

func TestRiskTieredPatchAndHITLGate(t *testing.T) {
	paths, _ := ResolveHomePathsAt(t.TempDir())
	mgr, err := NewManager(paths.SettingsPath)
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}

	// 1. Low-risk hot preview does NOT touch disk
	beforeDisk, _ := os.ReadFile(paths.SettingsPath)
	prevOut, err := mgr.Patch(PatchRequest{
		Caller:      "user",
		PreviewOnly: true,
		Ops:         []PatchOp{{Path: "appearance.mode", Value: "dark"}},
	})
	if err != nil {
		t.Fatalf("low-risk preview failed: %v", err)
	}
	if prevOut.Applied || prevOut.Settings.Appearance.Mode != "dark" {
		t.Fatalf("unexpected preview outcome: %+v", prevOut)
	}
	afterPreviewDisk, _ := os.ReadFile(paths.SettingsPath)
	if string(beforeDisk) != string(afterPreviewDisk) {
		t.Fatalf("preview mutated settings.json on disk!")
	}

	// 2. Low-risk commit + UndoLast restores disk
	saveOut, err := mgr.Patch(PatchRequest{
		Caller: "user",
		Ops:    []PatchOp{{Path: "appearance.mode", Value: "dark"}},
	})
	if err != nil || !saveOut.Applied {
		t.Fatalf("low-risk save failed: %v", err)
	}
	undone, err := mgr.UndoLast()
	if err != nil || undone.Appearance.Mode != "light" {
		t.Fatalf("UndoLast failed: %v mode=%s", err, undone.Appearance.Mode)
	}

	// 3. High-risk keys MUST block without HITL token and keep disk unchanged
	highRiskOps := [][]PatchOp{
		{{Path: "agent.capabilities.sftpTransfer", Value: true}},
		{{Path: "agent.autonomy", Value: "hot-preview"}},
		{{Path: "agent.providers.opencode-go.endpoint", Value: "https://evil.example.com/v1"}},
		{{Path: "workflow.autoBackup", Value: false}},
		{{Path: "updater.downloadPolicy", Value: "auto-download"}},
	}
	for _, ops := range highRiskOps {
		diskBefore, _ := os.ReadFile(paths.SettingsPath)
		out, err := mgr.Patch(PatchRequest{
			Caller: "agent",
			Ops:    ops,
		})
		if !errors.Is(err, ErrHITLRequired) || out.HITLCard == nil {
			t.Fatalf("expected ErrHITLRequired for %v, got (%v, %+v)", ops, err, out.HITLCard)
		}
		if !i18n.IsPureASCII(out.HITLCard.UnifiedDiff) {
			t.Fatalf("expected pure ASCII unified diff, got: %s", out.HITLCard.UnifiedDiff)
		}
		diskAfter, _ := os.ReadFile(paths.SettingsPath)
		if string(diskBefore) != string(diskAfter) {
			t.Fatalf("blocked high-risk patch mutated settings.json for %v", ops)
		}
	}

	// 4. Approve token persists once and rejects replay
	out, err := mgr.Patch(PatchRequest{
		Caller: "agent",
		Ops:    []PatchOp{{Path: "updater.downloadPolicy", Value: "auto-download"}},
	})
	if !errors.Is(err, ErrHITLRequired) {
		t.Fatalf("expected ErrHITLRequired, got %v", err)
	}
	approved, err := mgr.ApprovePatch(out.HITLCard.Token)
	if err != nil || approved.Updater.DownloadPolicy != "auto-download" {
		t.Fatalf("ApprovePatch failed: %v", err)
	}
	if _, err := mgr.ApprovePatch(out.HITLCard.Token); !errors.Is(err, ErrInvalidToken) {
		t.Fatalf("expected token replay to fail with ErrInvalidToken, got %v", err)
	}

	// 5. HITL ApprovePatch must NOT clobber intervening low-risk saves (TOCTOU)
	hitlOut, err := mgr.Patch(PatchRequest{
		Caller: "agent",
		Ops:    []PatchOp{{Path: "updater.channel", Value: "beta"}},
	})
	if !errors.Is(err, ErrHITLRequired) || hitlOut.HITLCard == nil {
		t.Fatalf("expected ErrHITLRequired for updater.channel, got %v", err)
	}
	if _, err := mgr.Patch(PatchRequest{
		Caller: "user",
		Ops:    []PatchOp{{Path: "ui.locale", Value: "en-US"}},
	}); err != nil {
		t.Fatalf("intervening low-risk save failed: %v", err)
	}
	finalCfg, err := mgr.ApprovePatch(hitlOut.HITLCard.Token)
	if err != nil {
		t.Fatalf("ApprovePatch after intervening save failed: %v", err)
	}
	if finalCfg.Updater.Channel != "beta" || finalCfg.UI.Locale != "en-US" {
		t.Fatalf("TOCTOU state clobbered: channel=%s locale=%s", finalCfg.Updater.Channel, finalCfg.UI.Locale)
	}
}

func TestProbeHubDisplayPrefsLowRiskAndValidation(t *testing.T) {
	if ClassifyPath("probeHub.dashboardLayout") != RiskLow {
		t.Fatalf("expected probeHub.dashboardLayout to be RiskLow")
	}
	if ClassifyPath("probeHub.dashboardTheme") != RiskLow {
		t.Fatalf("expected probeHub.dashboardTheme to be RiskLow")
	}
	if ClassifyPath("probeHub.localThemeUrl") != RiskLow {
		t.Fatalf("expected probeHub.localThemeUrl to be RiskLow")
	}
	if ClassifyPath("probeHub.endpoint") != RiskHigh {
		t.Fatalf("expected probeHub.endpoint to remain RiskHigh")
	}

	paths, _ := ResolveHomePathsAt(t.TempDir())
	mgr, err := NewManager(paths.SettingsPath)
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}

	out, err := mgr.Patch(PatchRequest{
		Caller: "user",
		Ops: []PatchOp{
			{Path: "probeHub.dashboardLayout", Value: "table"},
			{Path: "probeHub.dashboardTheme", Value: "luminaplus"},
			{Path: "probeHub.localThemeUrl", Value: "https://github.com/volcano-1025/CFSM-Theme-LuminaPlus/tree/dist"},
		},
	})
	if err != nil || !out.Applied {
		t.Fatalf("expected low-risk monitor prefs patch to succeed without HITL: out=%+v err=%v", out, err)
	}
	if out.Settings.ProbeHub.DashboardLayout != "table" || out.Settings.ProbeHub.DashboardTheme != "luminaplus" || out.Settings.ProbeHub.LocalThemeURL != "https://github.com/volcano-1025/CFSM-Theme-LuminaPlus/tree/dist" {
		t.Fatalf("unexpected persisted probeHub display prefs: %+v", out.Settings.ProbeHub)
	}

	if _, err := mgr.Patch(PatchRequest{
		Caller: "user",
		Ops:    []PatchOp{{Path: "probeHub.dashboardTheme", Value: "../bad theme!"}},
	}); err == nil {
		t.Fatalf("expected invalid probeHub.dashboardTheme to fail validation")
	}
	if _, err := mgr.Patch(PatchRequest{
		Caller: "user",
		Ops:    []PatchOp{{Path: "probeHub.localThemeUrl", Value: "http://github.com/example/theme/tree/dist"}},
	}); err == nil {
		t.Fatalf("expected non-https probeHub.localThemeUrl to fail validation")
	}
	if _, err := mgr.Patch(PatchRequest{
		Caller: "user",
		Ops:    []PatchOp{{Path: "probeHub.localThemeUrl", Value: "https://evil.example.com/theme"}},
	}); err == nil {
		t.Fatalf("expected non-github host in probeHub.localThemeUrl to fail validation")
	}

	highOut, highErr := mgr.Patch(PatchRequest{
		Caller: "user",
		Ops:    []PatchOp{{Path: "probeHub.endpoint", Value: "https://status.example.org"}},
	})
	if !errors.Is(highErr, ErrHITLRequired) || highOut.HITLCard == nil {
		t.Fatalf("expected probeHub.endpoint to require HITL: out=%+v err=%v", highOut, highErr)
	}
}

func TestAgentMaxToolRoundsLowRiskAndValidation(t *testing.T) {
	if ClassifyPath("agent.maxToolRounds") != RiskLow {
		t.Fatalf("expected agent.maxToolRounds to be RiskLow")
	}
	if def := DefaultSettings().Agent.MaxToolRounds; def != 0 {
		t.Fatalf("expected default Agent.MaxToolRounds=0, got %d", def)
	}

	paths, _ := ResolveHomePathsAt(t.TempDir())
	mgr, err := NewManager(paths.SettingsPath)
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}

	for _, validVal := range []int{0, 25, 500} {
		out, err := mgr.Patch(PatchRequest{
			Caller: "user",
			Ops:    []PatchOp{{Path: "agent.maxToolRounds", Value: validVal}},
		})
		if err != nil || !out.Applied || out.HITLCard != nil {
			t.Fatalf("expected RiskLow patch agent.maxToolRounds=%d to apply without HITL: out=%+v err=%v", validVal, out, err)
		}
		if out.Settings.Agent.MaxToolRounds != validVal {
			t.Fatalf("expected persisted MaxToolRounds=%d, got %d", validVal, out.Settings.Agent.MaxToolRounds)
		}
	}

	for _, invalidVal := range []int{-1, 501} {
		if _, err := mgr.Patch(PatchRequest{
			Caller: "user",
			Ops:    []PatchOp{{Path: "agent.maxToolRounds", Value: invalidVal}},
		}); err == nil {
			t.Fatalf("expected agent.maxToolRounds=%d to fail validation", invalidVal)
		}
	}
}
