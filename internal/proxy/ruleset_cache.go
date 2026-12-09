package proxy

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"routehelm/internal/netsec"
)

const (
	ruleSetCacheSubdirName = "rulesets"
	ruleSetCacheFreshTTL   = 24 * time.Hour
	maxRuleSetBytes        = 25 << 20
	ruleSetWarmupWorkers   = 4
)

var allowLoopbackRuleSetCache atomic.Bool

// SetAllowLoopbackRuleSetCacheForTest permits loopback HTTP URLs during unit tests.
func SetAllowLoopbackRuleSetCacheForTest(allow bool) {
	allowLoopbackRuleSetCache.Store(allow)
}

// RuleSetCacheMeta records freshness and integrity metadata alongside a cached .srs file.
type RuleSetCacheMeta struct {
	URL       string `json:"url"`
	ETag      string `json:"etag,omitempty"`
	FetchedAt string `json:"fetchedAt"`
	SizeBytes int64  `json:"sizeBytes"`
	SHA256    string `json:"sha256"`
}

// RuleSetCacheDir returns <cacheDir>/rulesets.
func RuleSetCacheDir(cacheDir string) string {
	clean := strings.TrimSpace(cacheDir)
	if clean == "" {
		return ""
	}
	return filepath.Join(clean, ruleSetCacheSubdirName)
}

// RuleSetCacheKey returns the 16-hex-character SHA-256 prefix for canonicalURL.
func RuleSetCacheKey(canonicalURL string) string {
	sum := sha256.Sum256([]byte(strings.TrimSpace(canonicalURL)))
	return hex.EncodeToString(sum[:])[:16]
}

// LookupCachedRuleSet checks whether a valid (>0 byte) cached .srs file exists on disk for rawURL.
func LookupCachedRuleSet(cacheDir, rawURL string) (localPath string, fresh bool, ok bool) {
	dir := RuleSetCacheDir(cacheDir)
	canonical := strings.TrimSpace(rawURL)
	if dir == "" || canonical == "" {
		return "", false, false
	}
	key := RuleSetCacheKey(canonical)
	srsPath := filepath.Join(dir, key+".srs")
	st, err := os.Stat(srsPath)
	if err != nil || st.IsDir() || !st.Mode().IsRegular() || st.Size() <= 0 {
		return "", false, false
	}

	metaPath := filepath.Join(dir, key+".meta.json")
	if rawMeta, merr := os.ReadFile(metaPath); merr == nil {
		var meta RuleSetCacheMeta
		if json.Unmarshal(rawMeta, &meta) == nil {
			if fetchedAt, perr := time.Parse(time.RFC3339, strings.TrimSpace(meta.FetchedAt)); perr == nil {
				return srsPath, time.Since(fetchedAt) < ruleSetCacheFreshTTL, true
			}
		}
	}
	return srsPath, time.Since(st.ModTime()) < ruleSetCacheFreshTTL, true
}

// CountCachedRuleSets returns the number of non-empty cached .srs files under <cacheDir>/rulesets.
func CountCachedRuleSets(cacheDir string) int {
	dir := RuleSetCacheDir(cacheDir)
	if dir == "" {
		return 0
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return 0
	}
	count := 0
	for _, entry := range entries {
		if entry.IsDir() || !strings.EqualFold(filepath.Ext(entry.Name()), ".srs") {
			continue
		}
		if info, ierr := entry.Info(); ierr == nil && info.Mode().IsRegular() && info.Size() > 0 {
			count++
		}
	}
	return count
}

// WarmupRuleSetCache concurrently downloads uncached or stale (>24h) .srs rule-set files.
func WarmupRuleSetCache(ctx context.Context, cacheDir string, urls []string, mirrorURL string, proxyAddr string) (int, []error) {
	if ctx == nil {
		ctx = context.Background()
	}
	dir := RuleSetCacheDir(cacheDir)
	if dir == "" || len(urls) == 0 {
		return 0, nil
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return 0, []error{fmt.Errorf("create ruleset cache dir: %w", err)}
	}

	seen := make(map[string]struct{}, len(urls))
	pending := make([]string, 0, len(urls))
	for _, raw := range urls {
		canonical := strings.TrimSpace(raw)
		if canonical == "" {
			continue
		}
		if _, dup := seen[canonical]; dup {
			continue
		}
		seen[canonical] = struct{}{}
		if _, fresh, ok := LookupCachedRuleSet(cacheDir, canonical); ok && fresh {
			continue
		}
		pending = append(pending, canonical)
	}
	if len(pending) == 0 {
		return 0, nil
	}

	allowLoop := allowLoopbackRuleSetCache.Load()
	directClient := netsec.NewSafeHTTPClient(15*time.Second, allowLoop, nil, nil)
	defer directClient.CloseIdleConnections()

	var proxyClient *http.Client
	if cleanProxy := strings.TrimSpace(proxyAddr); cleanProxy != "" {
		if !strings.Contains(cleanProxy, "://") {
			cleanProxy = "http://" + cleanProxy
		}
		if pu, err := url.Parse(cleanProxy); err == nil && pu.Host != "" {
			tr := &http.Transport{
				Proxy:               http.ProxyURL(pu),
				TLSHandshakeTimeout: 8 * time.Second,
				DisableKeepAlives:   true,
			}
			proxyClient = &http.Client{
				Transport: tr,
				Timeout:   20 * time.Second,
			}
			defer tr.CloseIdleConnections()
		}
	}

	workerCount := ruleSetWarmupWorkers
	if len(pending) < workerCount {
		workerCount = len(pending)
	}
	jobs := make(chan string, len(pending))
	for _, u := range pending {
		jobs <- u
	}
	close(jobs)

	var (
		wg      sync.WaitGroup
		mu      sync.Mutex
		updated int
		errs    []error
	)

	for i := 0; i < workerCount; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for canonicalURL := range jobs {
				if ctx.Err() != nil {
					return
				}
				didUpdate, err := fetchAndStoreRuleSet(ctx, dir, canonicalURL, mirrorURL, directClient, proxyClient, allowLoop)
				mu.Lock()
				if err != nil {
					errs = append(errs, fmt.Errorf("%s: %w", canonicalURL, err))
				} else if didUpdate {
					updated++
				}
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	return updated, errs
}

func fetchAndStoreRuleSet(
	ctx context.Context,
	dir string,
	canonicalURL string,
	mirrorURL string,
	directClient *http.Client,
	proxyClient *http.Client,
	allowLoop bool,
) (bool, error) {
	fetchURL := applyRuleSetMirrorURL(canonicalURL, mirrorURL)
	if _, err := netsec.ValidatePublicURL(fetchURL, allowLoop); err != nil {
		return false, err
	}

	key := RuleSetCacheKey(canonicalURL)
	srsPath := filepath.Join(dir, key+".srs")
	metaPath := filepath.Join(dir, key+".meta.json")

	var prevMeta RuleSetCacheMeta
	if raw, err := os.ReadFile(metaPath); err == nil {
		_ = json.Unmarshal(raw, &prevMeta)
	}
	hasLocal := false
	if st, err := os.Stat(srsPath); err == nil && !st.IsDir() && st.Size() > 0 {
		hasLocal = true
	}
	etag := ""
	if hasLocal {
		etag = strings.TrimSpace(prevMeta.ETag)
	}

	data, respETag, notModified, err := downloadRuleSetOnce(ctx, directClient, fetchURL, etag)
	if err != nil && proxyClient != nil && ctx.Err() == nil {
		fallbackURL := canonicalURL
		if _, verr := netsec.ValidatePublicURL(fallbackURL, allowLoop); verr == nil {
			data, respETag, notModified, err = downloadRuleSetOnce(ctx, proxyClient, fallbackURL, etag)
		}
	}
	if err != nil {
		return false, err
	}

	nowStr := time.Now().UTC().Format(time.RFC3339)
	if notModified && hasLocal {
		prevMeta.URL = canonicalURL
		if respETag != "" {
			prevMeta.ETag = respETag
		}
		prevMeta.FetchedAt = nowStr
		if rawMeta, merr := json.MarshalIndent(prevMeta, "", "  "); merr == nil {
			_ = writeFileAtomic(metaPath, append(rawMeta, '\n'), 0o600)
		}
		return false, nil
	}

	if err := writeFileAtomic(srsPath, data, 0o600); err != nil {
		return false, err
	}
	sum := sha256.Sum256(data)
	meta := RuleSetCacheMeta{
		URL:       canonicalURL,
		ETag:      respETag,
		FetchedAt: nowStr,
		SizeBytes: int64(len(data)),
		SHA256:    hex.EncodeToString(sum[:]),
	}
	if rawMeta, merr := json.MarshalIndent(meta, "", "  "); merr == nil {
		_ = writeFileAtomic(metaPath, append(rawMeta, '\n'), 0o600)
	}
	return true, nil
}

func downloadRuleSetOnce(ctx context.Context, hc *http.Client, targetURL, ifNoneMatch string) ([]byte, string, bool, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, targetURL, nil)
	if err != nil {
		return nil, "", false, err
	}
	req.Header.Set("User-Agent", "RouteHelm-RuleSetCache/1.0")
	if ifNoneMatch != "" {
		req.Header.Set("If-None-Match", ifNoneMatch)
	}
	resp, err := hc.Do(req)
	if err != nil {
		return nil, "", false, err
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusNotModified {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1024))
		return nil, strings.TrimSpace(resp.Header.Get("ETag")), true, nil
	}
	if resp.StatusCode != http.StatusOK {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		return nil, "", false, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxRuleSetBytes+1))
	if err != nil {
		return nil, "", false, err
	}
	if len(data) == 0 {
		return nil, "", false, errors.New("empty ruleset body")
	}
	if int64(len(data)) > maxRuleSetBytes {
		return nil, "", false, fmt.Errorf("ruleset exceeds %d MiB limit", maxRuleSetBytes>>20)
	}
	return data, strings.TrimSpace(resp.Header.Get("ETag")), false, nil
}

func applyRuleSetMirrorURL(rawURL, mirrorURL string) string {
	mirror := strings.TrimRight(strings.TrimSpace(mirrorURL), "/")
	if mirror == "" {
		return rawURL
	}
	lowerURL := strings.ToLower(rawURL)
	if !strings.HasPrefix(lowerURL, "https://raw.githubusercontent.com/") &&
		!strings.HasPrefix(lowerURL, "https://github.com/") {
		return rawURL
	}
	if strings.Contains(mirror, "{url}") {
		return strings.ReplaceAll(mirror, "{url}", rawURL)
	}
	if strings.HasSuffix(strings.ToLower(mirror), "/releases/download") {
		return rawURL
	}
	return mirror + "/" + rawURL
}
