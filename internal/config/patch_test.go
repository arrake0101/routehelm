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
