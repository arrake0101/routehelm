package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestEnvOrFallback(t *testing.T) {
	if got := envOr("ROUTEHELM_UNSET_TEST_ENV_KEY", "127.0.0.1:18490"); got != "127.0.0.1:18490" {
		t.Fatalf("unexpected fallback: %q", got)
	}
	t.Setenv("ROUTEHELM_TEST_ENV_KEY", "127.0.0.1:19999")
	if got := envOr("ROUTEHELM_TEST_ENV_KEY", "127.0.0.1:18490"); got != "127.0.0.1:19999" {
		t.Fatalf("unexpected env value: %q", got)
	}
}

func TestMain_CLIFlagsAndExitCodes(t *testing.T) {
	// 1. Unknown flag returns error
	var out, errBuf bytes.Buffer
	if err := run([]string{"--no-such-flag"}, &out, &errBuf); err == nil {
		t.Fatalf("expected error on unknown flag")
	}

	// 2. --smoke-exit with --home-dir initializes cleanly and prints OK
	home1 := filepath.Join(t.TempDir(), "rh1")
	out.Reset()
	errBuf.Reset()
	if err := run([]string{"--home-dir", home1, "--smoke-exit"}, &out, &errBuf); err != nil {
		t.Fatalf("run --smoke-exit --home-dir failed: %v", err)
	}
	if !strings.Contains(out.String(), "RouteHelm smoke-exit OK") {
		t.Fatalf("unexpected smoke-exit output: %q", out.String())
	}
	if _, err := os.Stat(filepath.Join(home1, "settings.json")); err != nil {
		t.Fatalf("expected settings.json initialized in %s: %v", home1, err)
	}

	// 3. --data-dir alias works identically
	home2 := filepath.Join(t.TempDir(), "rh2")
	out.Reset()
	errBuf.Reset()
	if err := run([]string{"--data-dir", home2, "--smoke-exit"}, &out, &errBuf); err != nil {
		t.Fatalf("run --smoke-exit --data-dir failed: %v", err)
	}
	if _, err := os.Stat(filepath.Join(home2, "routehelm.db")); err != nil {
		t.Fatalf("expected routehelm.db initialized in %s: %v", home2, err)
	}
}
