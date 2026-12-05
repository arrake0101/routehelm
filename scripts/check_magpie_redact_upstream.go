//go:build ignore

// check_magpie_redact_upstream.go runs as an Antigravity SessionStart hook (.agents/hooks.json).
// It checks whether yetone/magpie's internal/redact directory on GitHub has advanced past the
// recorded baselineSha in internal/vault/magpie_redact_upstream.json (with a 24h local cache
// and 3s HTTP timeout so offline/slow networks never block or fail session startup).
// When an upstream update is detected, it injects a SessionStart systemMessage prompting the
// agent to notify the user and ask whether to review & sync relevant VPS/SSH redaction improvements.
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

type hookStdin struct {
	WorkspacePaths []string `json:"workspacePaths"`
}

type baselineConfig struct {
	UpstreamRepo       string `json:"upstreamRepo"`
	UpstreamPath       string `json:"upstreamPath"`
	BaselineSHA        string `json:"baselineSha"`
	BaselineCommitDate string `json:"baselineCommitDate"`
	LocalTarget        string `json:"localTarget"`
}

type ghCommit struct {
	SHA    string `json:"sha"`
	HTML   string `json:"html_url"`
	Commit struct {
		Message   string `json:"message"`
		Committer struct {
			Date string `json:"date"`
		} `json:"committer"`
	} `json:"commit"`
}

type checkCache struct {
	CheckedAtUnix int64    `json:"checkedAtUnix"`
	LatestSHA     string   `json:"latestSha"`
	LatestDate    string   `json:"latestDate"`
	LatestSubject string   `json:"latestSubject"`
	RecentSummary []string `json:"recentSummary,omitempty"`
}

type hookOutput struct {
	InjectSteps []hookStep `json:"injectSteps,omitempty"`
}

type hookStep struct {
	SystemMessage *hookSystemMsg `json:"systemMessage,omitempty"`
}

type hookSystemMsg struct {
	SystemMessage string `json:"systemMessage"`
}

func main() {
	simSHA := flag.String("simulate-latest", "", "simulate upstream commit SHA for self-test")
	noCache := flag.Bool("no-cache", false, "bypass 24h cache")
	flag.Parse()

	// Drain stdin non-destructively for hook contract compatibility without hanging interactive invocations.
	var in hookStdin
	if rawIn := readStdinBounded(200 * time.Millisecond); len(rawIn) > 0 {
		_ = json.Unmarshal(rawIn, &in)
	}

	root := resolveRepoRoot(in.WorkspacePaths)
	if root == "" {
		emitEmpty()
		return
	}

	cfgPath := filepath.Join(root, "internal", "vault", "magpie_redact_upstream.json")
	rawCfg, err := os.ReadFile(cfgPath)
	if err != nil {
		emitEmpty()
		return
	}
	var cfg baselineConfig
	if err := json.Unmarshal(rawCfg, &cfg); err != nil || strings.TrimSpace(cfg.BaselineSHA) == "" {
		emitEmpty()
		return
	}

	cachePath := filepath.Join(os.TempDir(), "routehelm-magpie-redact-upstream-cache.json")
	var latestSHA, latestDate, latestSubject string
	var recentSummary []string

	if strings.TrimSpace(*simSHA) != "" {
		latestSHA = strings.TrimSpace(*simSHA)
		latestDate = time.Now().UTC().Format(time.RFC3339)
		latestSubject = "simulated upstream internal/redact commit"
		recentSummary = []string{shortSHA(latestSHA) + " " + latestSubject}
	} else {
		if !*noCache {
			if rawCache, err := os.ReadFile(cachePath); err == nil {
				var c checkCache
				if json.Unmarshal(rawCache, &c) == nil && c.LatestSHA != "" && time.Since(time.Unix(c.CheckedAtUnix, 0)) < 24*time.Hour {
					latestSHA = c.LatestSHA
					latestDate = c.LatestDate
					latestSubject = c.LatestSubject
					recentSummary = c.RecentSummary
				}
			}
		}
		if latestSHA == "" {
			sha, date, subj, summary, ok := fetchLatestGitHubCommits(cfg.UpstreamRepo, cfg.UpstreamPath, cfg.BaselineSHA)
			if !ok {
				emitEmpty()
				return
			}
			latestSHA, latestDate, latestSubject, recentSummary = sha, date, subj, summary
			if b, err := json.Marshal(checkCache{
				CheckedAtUnix: time.Now().Unix(),
				LatestSHA:     latestSHA,
				LatestDate:    latestDate,
				LatestSubject: latestSubject,
				RecentSummary: recentSummary,
			}); err == nil {
				_ = os.WriteFile(cachePath, b, 0o600)
			}
		}
	}

	if strings.EqualFold(strings.TrimSpace(latestSHA), strings.TrimSpace(cfg.BaselineSHA)) {
		emitEmpty()
		return
	}

	shortBase := shortSHA(cfg.BaselineSHA)
	shortLatest := shortSHA(latestSHA)
	summaryPart := latestSubject
	if len(recentSummary) > 0 {
		summaryPart = strings.Join(recentSummary, "; ")
	}
	msg := fmt.Sprintf(
		"[Upstream Sync Notice] %s (%s) has new upstream commits (%s -> %s, latest %s; summary: %s). "+
			"Proactively remind the user in 1-2 concise sentences that yetone/magpie's redaction rules have updated upstream, "+
			"and ask whether they want you to manually inspect https://github.com/%s/compare/%s...%s covering %s for any relevant "+
			"VPS/SSH credential airlock improvements for %s (NEVER auto-overwrite local customized code without explicit user review; "+
			"update internal/vault/magpie_redact_upstream.json only after manual evaluation).",
		cfg.UpstreamRepo, cfg.UpstreamPath, shortBase, shortLatest, latestDate, summaryPart,
		cfg.UpstreamRepo, shortBase, shortLatest, cfg.UpstreamPath, cfg.LocalTarget,
	)

	out := hookOutput{
		InjectSteps: []hookStep{
			{
				SystemMessage: &hookSystemMsg{SystemMessage: msg},
			},
		},
	}
	enc := json.NewEncoder(os.Stdout)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(out)
}

func resolveRepoRoot(workspacePaths []string) string {
	candidates := make([]string, 0, len(workspacePaths)+2)
	candidates = append(candidates, workspacePaths...)
	if wd, err := os.Getwd(); err == nil {
		candidates = append(candidates, wd, filepath.Dir(wd))
	}
	for _, c := range candidates {
		if c == "" {
			continue
		}
		p := filepath.Join(c, "internal", "vault", "magpie_redact_upstream.json")
		if st, err := os.Stat(p); err == nil && !st.IsDir() {
			return c
		}
	}
	return ""
}

func fetchLatestGitHubCommits(repo, path, baselineSHA string) (sha, date, subject string, summary []string, ok bool) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()

	apiURL := fmt.Sprintf("https://api.github.com/repos/%s/commits?path=%s&per_page=5", repo, path)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, apiURL, nil)
	if err != nil {
		return "", "", "", nil, false
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "routehelm-magpie-upstream-hook")

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return "", "", "", nil, false
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", "", "", nil, false
	}

	var commits []ghCommit
	if err := json.NewDecoder(io.LimitReader(resp.Body, 128*1024)).Decode(&commits); err != nil || len(commits) == 0 {
		return "", "", "", nil, false
	}
	firstLine := strings.TrimSpace(strings.Split(commits[0].Commit.Message, "\n")[0])
	base := strings.TrimSpace(baselineSHA)
	for _, c := range commits {
		cSHA := strings.TrimSpace(c.SHA)
		if cSHA == "" || strings.EqualFold(cSHA, base) {
			break
		}
		subj := strings.TrimSpace(strings.Split(c.Commit.Message, "\n")[0])
		summary = append(summary, fmt.Sprintf("%s %s", shortSHA(cSHA), subj))
	}
	return strings.TrimSpace(commits[0].SHA), strings.TrimSpace(commits[0].Commit.Committer.Date), firstLine, summary, commits[0].SHA != ""
}

func shortSHA(s string) string {
	s = strings.TrimSpace(s)
	if len(s) > 10 {
		return s[:10]
	}
	return s
}

func readStdinBounded(timeout time.Duration) []byte {
	fi, err := os.Stdin.Stat()
	if err != nil || (fi.Mode()&os.ModeCharDevice) != 0 {
		return nil
	}
	ch := make(chan []byte, 1)
	go func() {
		raw, _ := io.ReadAll(io.LimitReader(os.Stdin, 256*1024))
		ch <- raw
	}()
	select {
	case b := <-ch:
		return b
	case <-time.After(timeout):
		return nil
	}
}

func emitEmpty() {
	_, _ = os.Stdout.WriteString("{}\n")
}
