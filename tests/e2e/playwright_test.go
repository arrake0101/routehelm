package e2e

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestSpecUICheckGates(t *testing.T) {
	if _, err := exec.LookPath("spec"); err != nil {
		t.Skip("spec CLI not found on PATH")
	}
	repoRoot := findRepoRoot(t)

	// 1. Offline built frontend/dist across 3 viewports (T1-F01-06)
	cmd1 := exec.Command("spec", "ui-check", "--entry", "frontend/dist", "--viewports", "1280x800,720x800,390x844", "--json")
	cmd1.Dir = repoRoot
	out1, err1 := cmd1.CombinedOutput()
	if err1 != nil {
		t.Fatalf("spec ui-check --entry frontend/dist failed: %v\n%s", err1, string(out1))
	}
	var rep1 struct {
		Passed bool `json:"passed"`
	}
	if err := json.Unmarshal(out1, &rep1); err != nil || !rep1.Passed {
		t.Fatalf("spec ui-check --entry frontend/dist did not pass: err=%v out=%s", err, string(out1))
	}

	// 2. Live headless server URL across desktop & Figma viewports (1280x800, 1360x840)
	rig := startRig(t, rigOptions{})
	cmd2 := exec.Command("spec", "ui-check", "--url", rig.appURL, "--viewports", "1280x800,1360x840", "--json")
	cmd2.Dir = repoRoot
	out2, err2 := cmd2.CombinedOutput()
	if err2 != nil {
		t.Fatalf("spec ui-check --url %s failed: %v\n%s", rig.appURL, err2, string(out2))
	}
	var rep2 struct {
		Passed bool `json:"passed"`
	}
	if err := json.Unmarshal(out2, &rep2); err != nil || !rep2.Passed {
		t.Fatalf("spec ui-check --url %s did not pass: err=%v out=%s", rig.appURL, err, string(out2))
	}
}

func TestPlaywrightE2E(t *testing.T) {
	repoRoot := findRepoRoot(t)
	pwDir := filepath.Join(repoRoot, "frontend", "e2e")
	if _, err := os.Stat(filepath.Join(pwDir, "playwright.config.ts")); err != nil {
		t.Fatalf("frontend/e2e/playwright.config.ts missing: %v", err)
	}
	specsDir := filepath.Join(pwDir, "specs")
	entries, err := os.ReadDir(specsDir)
	if err != nil || len(entries) == 0 {
		t.Skip("frontend/e2e/specs not populated yet")
	}

	// Start shared e2eenv daemon once and pass RH_E2E_ENV_JSON so Playwright globalSetup reuses it cleanly
	daemonBin := filepath.Join(t.TempDir(), "e2eenv.exe")
	buildCmd := exec.Command("go", "build", "-o", daemonBin, "./tests/e2e/cmd/e2eenv")
	buildCmd.Dir = repoRoot
	if out, err := buildCmd.CombinedOutput(); err != nil {
		t.Fatalf("build e2eenv: %v\n%s", err, string(out))
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	dCmd := exec.CommandContext(ctx, daemonBin, "--repo-root", repoRoot)
	dCmd.Dir = repoRoot
	stdin, err := dCmd.StdinPipe()
	if err != nil {
		t.Fatalf("stdin pipe: %v", err)
	}
	stdout, err := dCmd.StdoutPipe()
	if err != nil {
		t.Fatalf("stdout pipe: %v", err)
	}
	if err := dCmd.Start(); err != nil {
		t.Fatalf("start e2eenv: %v", err)
	}
	done := make(chan error, 1)
	go func() { done <- dCmd.Wait() }()
	defer func() {
		_ = stdin.Close()
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			cancel()
		}
	}()

	readyCh := make(chan string, 1)
	go func() {
		sc := bufio.NewScanner(stdout)
		for sc.Scan() {
			line := sc.Text()
			if strings.HasPrefix(line, "E2E_ENV_READY:") {
				readyCh <- strings.TrimPrefix(line, "E2E_ENV_READY:")
				return
			}
		}
	}()

	var readyJSON string
	select {
	case readyJSON = <-readyCh:
	case <-time.After(15 * time.Second):
		t.Fatalf("timed out waiting for E2E_ENV_READY from e2eenv")
	}

	// Verify e2eenv ctrlUrl responds healthy
	var parsed struct {
		CtrlURL string `json:"ctrlUrl"`
	}
	if err := json.Unmarshal([]byte(readyJSON), &parsed); err != nil || parsed.CtrlURL == "" {
		t.Fatalf("invalid E2E_ENV_READY json: %s", readyJSON)
	}
	hResp, err := http.Get(parsed.CtrlURL + "/health")
	if err != nil || hResp.StatusCode != http.StatusOK {
		t.Fatalf("e2eenv /health failed: %v %+v", err, hResp)
	}
	_ = hResp.Body.Close()

	// Run npx playwright test inside frontend/e2e with PLAYWRIGHT_SKIP_BROWSER_DOWNLOAD=1
	pwCmd := exec.Command("npx", "playwright", "test")
	pwCmd.Dir = pwDir
	pwCmd.Env = append(os.Environ(),
		"PLAYWRIGHT_SKIP_BROWSER_DOWNLOAD=1",
		"RH_E2E_ENV_JSON="+readyJSON,
	)
	var outBuf bytes.Buffer
	mw := io.MultiWriter(&outBuf, os.Stdout)
	pwCmd.Stdout = mw
	pwCmd.Stderr = mw
	if err := pwCmd.Run(); err != nil {
		t.Fatalf("npx playwright test failed: %v\n%s", err, outBuf.String())
	}
	t.Logf("Playwright E2E output:\n%s", outBuf.String())
}
