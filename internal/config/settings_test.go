package config

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

func TestResolveHomePathsIsolation(t *testing.T) {
	custom := t.TempDir()
	t.Setenv("ROUTEHELM_HOME", custom)

	paths, err := ResolveHomePaths()
	if err != nil {
		t.Fatalf("ResolveHomePaths: %v", err)
	}
	absCustom, _ := filepath.Abs(custom)
	if paths.HomeDir != absCustom {
		t.Fatalf("expected HomeDir=%s, got %s", absCustom, paths.HomeDir)
	}
	if strings.Contains(strings.ToLower(paths.DBPath), `\routehelm\data\`) {
		t.Fatalf("HomePaths leaked into workspace data/: %s", paths.DBPath)
	}
}

func TestSchemaValidationRejectsUnknownFieldsAndPlaintextSecrets(t *testing.T) {
	// Unknown field rejected
	rawUnknown := `{"$schema":"routehelm://schemas/settings.v1.json","unknownKey":123}`
	if _, err := ParseAndValidateJSON([]byte(rawUnknown)); err == nil {
		t.Fatalf("expected unknown field to be rejected")
	}

	// Plaintext API key in secretRef rejected
	s := DefaultSettings()
	p := s.Agent.Providers["opencode-go"]
	p.SecretRef = "sk-live-plaintext-key-123456"
	s.Agent.Providers["opencode-go"] = p
	if err := ValidateSettings(s); err == nil {
		t.Fatalf("expected plaintext secretRef to fail validation")
	}

	// Valid vault:// handle passes
	p.SecretRef = "vault://providers/opencode_01"
	s.Agent.Providers["opencode-go"] = p
	if err := ValidateSettings(s); err != nil {
		t.Fatalf("expected valid vault:// secretRef to pass, got %v", err)
	}

	// Invalid enum / range rejected
	s.Appearance.Radius = 99
	if err := ValidateSettings(s); err == nil {
		t.Fatalf("expected invalid radius=99 to fail")
	}
	s.Appearance.Radius = 8
	s.Terminal.FontSize = 40
	if err := ValidateSettings(s); err == nil {
		t.Fatalf("expected fontSize=40 to fail")
	}
}

func TestManagerCreatesDefaultSettingsOnFreshHome(t *testing.T) {
	paths, err := ResolveHomePathsAt(t.TempDir())
	if err != nil {
		t.Fatalf("ResolveHomePathsAt: %v", err)
	}
	mgr, err := NewManager(paths.SettingsPath)
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	if _, err := os.Stat(paths.SettingsPath); err != nil {
		t.Fatalf("expected settings.json created on disk: %v", err)
	}
	if mgr.Get().Updater.DownloadPolicy != "notify-only" {
		t.Fatalf("expected default notify-only downloadPolicy")
	}
}

func TestManagerRestoreFromFileAndConcurrentPersistRace(t *testing.T) {
	paths, err := ResolveHomePathsAt(t.TempDir())
	if err != nil {
		t.Fatalf("ResolveHomePathsAt: %v", err)
	}
	mgr, err := NewManager(paths.SettingsPath)
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}

	snapPath := filepath.Join(paths.BackupsDir, "settings.snapshot.json")
	if err := mgr.SnapshotTo(snapPath); err != nil {
		t.Fatalf("SnapshotTo: %v", err)
	}

	// Mutate settings after snapshot
	if _, err := mgr.Patch(PatchRequest{
		Caller: "user",
		Ops:    []PatchOp{{Path: "ui.locale", Value: "en-US"}},
	}); err != nil {
		t.Fatalf("Patch: %v", err)
	}

	// Invalid snapshot file must be rejected without modifying current settings
	badSnap := filepath.Join(paths.BackupsDir, "bad.json")
	if err := os.WriteFile(badSnap, []byte(`{"invalidField":true}`), 0o600); err != nil {
		t.Fatalf("WriteFile badSnap: %v", err)
	}
	if err := mgr.RestoreFromFile(badSnap); err == nil {
		t.Fatalf("expected RestoreFromFile on invalid JSON to fail")
	}
	if mgr.Get().UI.Locale != "en-US" {
		t.Fatalf("expected in-memory locale to stay en-US after failed restore")
	}

	// Valid RestoreFromFile restores disk & memory & clears undo stack
	if err := mgr.RestoreFromFile(snapPath); err != nil {
		t.Fatalf("RestoreFromFile: %v", err)
	}
	if mgr.Get().UI.Locale != "zh-CN" {
		t.Fatalf("expected locale restored to zh-CN, got %s", mgr.Get().UI.Locale)
	}
	if _, err := mgr.UndoLast(); err != ErrNothingUndo {
		t.Fatalf("expected undoStack cleared after RestoreFromFile, got %v", err)
	}

	// Stress concurrent Patch, SnapshotTo, and RestoreFromFile under -race
	var wg sync.WaitGroup
	errCh := make(chan error, 64)
	for w := 0; w < 4; w++ {
		wg.Add(1)
		go func(worker int) {
			defer wg.Done()
			for i := 0; i < 8; i++ {
				if _, e := mgr.Patch(PatchRequest{
					Caller: "user",
					Ops:    []PatchOp{{Path: "ui.railExpanded", Value: (i+worker)%2 == 0}},
				}); e != nil {
					errCh <- fmt.Errorf("patch worker %d iter %d: %w", worker, i, e)
					return
				}
			}
		}(w)
	}
	for w := 0; w < 2; w++ {
		wg.Add(1)
		go func(worker int) {
			defer wg.Done()
			for i := 0; i < 8; i++ {
				if e := mgr.RestoreFromFile(snapPath); e != nil {
					errCh <- fmt.Errorf("restore worker %d iter %d: %w", worker, i, e)
					return
				}
				dst := filepath.Join(paths.BackupsDir, fmt.Sprintf("snap-%d-%d.json", worker, i))
				if e := mgr.SnapshotTo(dst); e != nil {
					errCh <- fmt.Errorf("snapshot worker %d iter %d: %w", worker, i, e)
					return
				}
			}
		}(w)
	}
	wg.Wait()
	close(errCh)
	for e := range errCh {
		t.Fatalf("concurrent config stress failed: %v", e)
	}
}

func TestManagerToggleThemeAndLocaleConcurrentRace(t *testing.T) {
	paths, err := ResolveHomePathsAt(t.TempDir())
	if err != nil {
		t.Fatalf("ResolveHomePathsAt: %v", err)
	}
	mgr, err := NewManager(paths.SettingsPath)
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}

	// Sequential odd-parity check (3 toggles from light -> dark)
	var lastRev uint64
	for i := 0; i < 3; i++ {
		s, rev, terr := mgr.ToggleThemeMode()
		if terr != nil {
			t.Fatalf("ToggleThemeMode %d: %v", i, terr)
		}
		if rev <= lastRev {
			t.Fatalf("expected monotonic rev > %d, got %d", lastRev, rev)
		}
		lastRev = rev
		wantMode := "dark"
		if i%2 == 1 {
			wantMode = "light"
		}
		if s.Appearance.Mode != wantMode {
			t.Fatalf("toggle %d expected mode=%s, got %s", i, wantMode, s.Appearance.Mode)
		}
	}

	// Concurrent theme toggles (even count = 20) + locale patches + GetWithRev
	var wg sync.WaitGroup
	errCh := make(chan error, 64)
	for w := 0; w < 2; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			var prev uint64
			for i := 0; i < 10; i++ {
				_, rev, terr := mgr.ToggleThemeMode()
				if terr != nil {
					errCh <- terr
					return
				}
				if rev <= prev {
					errCh <- fmt.Errorf("non-monotonic toggle rev: %d <= %d", rev, prev)
					return
				}
				prev = rev
			}
		}()
	}
	wg.Add(1)
	go func() {
		defer wg.Done()
		for i := 0; i < 10; i++ {
			loc := "en-US"
			if i%2 == 1 {
				loc = "zh-CN"
			}
			if _, perr := mgr.Patch(PatchRequest{
				Caller: "user",
				Ops:    []PatchOp{{Path: "ui.locale", Value: loc}},
			}); perr != nil {
				errCh <- perr
				return
			}
		}
	}()
	wg.Add(1)
	go func() {
		defer wg.Done()
		var prev uint64
		for i := 0; i < 20; i++ {
			_, rev := mgr.GetWithRev()
			if rev < prev {
				errCh <- fmt.Errorf("GetWithRev went backwards: %d < %d", rev, prev)
				return
			}
			prev = rev
		}
	}()
	wg.Wait()
	close(errCh)
	for e := range errCh {
		t.Fatalf("concurrent ToggleThemeMode/Patch failed: %v", e)
	}

	// 20 concurrent toggles from dark must end back on dark (exact parity preserved, no lost updates!)
	finalSettings, finalRev := mgr.GetWithRev()
	if finalRev <= lastRev {
		t.Fatalf("expected finalRev > %d, got %d", lastRev, finalRev)
	}
	if finalSettings.Appearance.Mode != "dark" {
		t.Fatalf("expected exact even-toggle parity back to dark, got %s", finalSettings.Appearance.Mode)
	}
	raw, err := os.ReadFile(paths.SettingsPath)
	if err != nil {
		t.Fatalf("ReadFile settings.json: %v", err)
	}
	if _, err := ParseAndValidateJSON(raw); err != nil {
		t.Fatalf("settings.json invalid after concurrent stress: %v", err)
	}
}
