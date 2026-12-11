package updater

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// releaseWorkflowPath locates .github/workflows/release.yml relative to this
// package, so the assertions below run in any checkout (local or CI).
func releaseWorkflowPath(t *testing.T) string {
	t.Helper()
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("runtime.Caller failed")
	}
	root := filepath.Clean(filepath.Join(filepath.Dir(file), "..", ".."))
	return filepath.Join(root, ".github", "workflows", "release.yml")
}

func readReleaseWorkflow(t *testing.T) string {
	t.Helper()
	raw, err := os.ReadFile(releaseWorkflowPath(t))
	if err != nil {
		t.Fatalf("read release workflow: %v", err)
	}
	return string(raw)
}

// TestReleaseWorkflowInjectsDefaultRepoBase guards the fork/repo-move fix: the
// release build must rebake DefaultRepoBase from ${{ github.repository }} so a
// fork never silently points its updater at the upstream repository.
func TestReleaseWorkflowInjectsDefaultRepoBase(t *testing.T) {
	wf := readReleaseWorkflow(t)
	if !strings.Contains(wf, "-X routehelm/internal/updater.DefaultRepoBase=https://github.com/${GITHUB_REPOSITORY}") {
		t.Fatalf("release workflow must rebake DefaultRepoBase from GITHUB_REPOSITORY")
	}
}

// TestReleaseWorkflowFailsWithoutUpdaterPrivateKey guards the silent-skip bug:
// v1.3.0-v1.5.0 published releases with no signed manifest because the step
// logged a warning and exited 0, leaving every client unable to update.
func TestReleaseWorkflowFailsWithoutUpdaterPrivateKey(t *testing.T) {
	wf := readReleaseWorkflow(t)
	if strings.Contains(wf, "skipping latest.json generation") {
		t.Fatalf("release workflow still silently skips manifest generation when the signing secret is missing")
	}
	if !strings.Contains(wf, "ROUTEHELM_UPDATER_PRIVATE_KEY secret is not set") {
		t.Fatalf("release workflow must explain the missing signing key")
	}
	if !strings.Contains(wf, "process.exit(1)") {
		t.Fatalf("release workflow must fail the publish job when the signing key is missing")
	}
}

// TestReleaseWorkflowPublishesBetaManifest pins the beta channel delivery path.
// GitHub's releases/latest alias never resolves to a prerelease, so the beta
// manifest must be mirrored onto a rolling stable-named release tag.
func TestReleaseWorkflowPublishesBetaManifest(t *testing.T) {
	wf := readReleaseWorkflow(t)
	if !strings.Contains(wf, "gh release upload beta release-assets/latest.json") {
		t.Fatalf("release workflow must mirror latest.json onto the rolling beta release")
	}
	if !strings.Contains(wf, "gh release view beta --repo") {
		t.Fatalf("release workflow must create the rolling beta release if missing")
	}
}

// TestBetaChannelTagMatchesWorkflow keeps the client-side tag and the workflow
// mirror target in sync.
func TestBetaChannelTagMatchesWorkflow(t *testing.T) {
	wf := readReleaseWorkflow(t)
	if !strings.Contains(wf, "gh release upload "+betaChannelTag+" ") {
		t.Fatalf("client betaChannelTag %q is not the tag the workflow publishes", betaChannelTag)
	}
}

func TestReleaseWorkflowPortableArchivesAtRoot(t *testing.T) {
	wf := readReleaseWorkflow(t)
	for _, forbidden := range []string{`"$slimStageDir/*"`, `"$fullStageDir/*"`, `"$stageDir/*"`} {
		if strings.Contains(wf, forbidden) {
			t.Fatalf("release workflow must pack portable archives via Push-Location, not %s (keeps stage prefix in 7-Zip)", forbidden)
		}
	}
	for _, required := range []string{"Push-Location $slimStageDir", "Push-Location $fullStageDir", `$paths -notcontains "routehelm.exe"`} {
		if !strings.Contains(wf, required) {
			t.Fatalf("release workflow missing root-layout portable archive guard %q", required)
		}
	}
}
