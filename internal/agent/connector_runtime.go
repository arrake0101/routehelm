package agent

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"

	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"routehelm/internal/config"
	"routehelm/internal/lazyre"
	"routehelm/internal/netsec"
	"routehelm/internal/vault"
)

var (
	ErrSSRFBlocked              = errors.New("SSRF guard blocked disallowed network target")
	ErrCrossScopeVaultForbidden = errors.New("cross-scope vault reference forbidden in connector call")
	ErrConnectorDisabled        = errors.New("connector is disabled")
	ErrHostNotAllowed           = errors.New("target host is not in connector allowedHosts")
)

const (
	docFetchMaxBytes     = 5 * 1024 * 1024 // 5 MB
	docFetchCacheTTL     = 24 * time.Hour
	docFetchDiskCacheTTL = 24 * time.Hour
	docFetchMaxCacheSize = 16
	docFetchDiskMaxFiles = 32
	docFetchDefaultLimit = 12000
	docFetchMaxLimit     = 32000

	connectorHTTPMaxRespBytes = 2 * 1024 * 1024 // 2 MB
	connectorHTTPMaxRedirects = 5
	connectorHTTPTimeout      = 25 * time.Second
)

var (
	reVaultPlaceholder = lazyre.Regexp{Pattern: `\{\{(vault://[^}\s]+)\}\}`}
	reHTMLScriptStyle  = lazyre.Regexp{Pattern: `(?is)<(script|style|noscript|svg|head)[^>]*>.*?</(script|style|noscript|svg|head)>`}
	reHTMLBlockBreak   = lazyre.Regexp{Pattern: `(?i)</?(?:p|div|br|li|tr|h[1-6]|section|article|header|footer|pre|blockquote)[^>]*>`}
	reHTMLTag          = lazyre.Regexp{Pattern: `<[^>]+>`}
	reMultiBlankLines  = lazyre.Regexp{Pattern: `\n{3,}`}
	reMultiSpaces      = lazyre.Regexp{Pattern: `[ \t]{2,}`}
	reConnectorSlug    = lazyre.Regexp{Pattern: `[^a-z0-9_-]+`}
)

type cachedDoc struct {
	resolvedURL string
	contentType string
	text        string
	fetchedAt   time.Time
}

// ConnectorRuntime provides SSRF-hardened HTTP, persistent disk + RAM doc caching/search,
// scoped Vault injection, and zero-trust ephemeral response interception for Agent API connectors.
type ConnectorRuntime struct {
	mu                   sync.Mutex
	diskMu               sync.Mutex
	docCache             map[string]cachedDoc
	cacheDir             string
	allowLoopbackForTest bool // test-only unexported hook; NEVER exposed via config or RPC
	pooledTransport      http.RoundTripper
	pooledAllowLoopback  bool
	onAuthExpired        func(connectorID string, statusCode int, reason string)
}

func NewConnectorRuntime() *ConnectorRuntime {
	return &ConnectorRuntime{
		docCache: make(map[string]cachedDoc),
	}
}

func NewConnectorRuntimeWithCacheDir(homeDir string) *ConnectorRuntime {
	rt := NewConnectorRuntime()
	if trimmed := strings.TrimSpace(homeDir); trimmed != "" {
		rt.cacheDir = filepath.Join(trimmed, "connectors", "_doc_cache")
	}
	return rt
}

// SetAllowLoopbackForTest enables loopback connector targets strictly for unit tests using httptest.NewServer.
// Never call from production code paths or expose via config/RPC.
func (r *ConnectorRuntime) SetAllowLoopbackForTest(allow bool) {
	if r == nil {
		return
	}
	r.mu.Lock()
	if r.allowLoopbackForTest != allow {
		r.allowLoopbackForTest = allow
		if r.pooledTransport != nil {
			if ci, ok := r.pooledTransport.(interface{ CloseIdleConnections() }); ok {
				ci.CloseIdleConnections()
			}
			r.pooledTransport = nil
		}
	}
	r.mu.Unlock()
}

// SetOnAuthExpired registers a passive E7 callback invoked ONLY when an external connector
// call receives an explicit HTTP 401 Unauthorized or explicit Cloudflare expired/disabled token
// response. Network timeouts, DNS errors, 5xx, 404, and 403 permission errors NEVER fire it.
func (r *ConnectorRuntime) SetOnAuthExpired(fn func(connectorID string, statusCode int, reason string)) {
	if r == nil {
		return
	}
	r.mu.Lock()
	r.onAuthExpired = fn
	r.mu.Unlock()
}

func (r *ConnectorRuntime) notifyAuthExpired(connectorID string, statusCode int, reason string) {
	if r == nil {
		return
	}
	r.mu.Lock()
	cb := r.onAuthExpired
	r.mu.Unlock()
	if cb != nil {
		cb(connectorID, statusCode, reason)
	}
}

func detectPassiveAuthExpiry(conn config.ConnectorConfig, reqPath string, statusCode int, rawResp []byte) (bool, string) {
	if statusCode == http.StatusUnauthorized {
		return true, "HTTP 401 Unauthorized"
	}
	if statusCode < 200 || statusCode >= 500 {
		return false, ""
	}
	cleanPath := strings.TrimRight(strings.ToLower(strings.TrimSpace(reqPath)), "/")
	if !strings.HasSuffix(cleanPath, "/user/tokens/verify") {
		return false, ""
	}
	if spec, ok := config.MatchBuiltinConnectorFamily(conn.ID, conn.BaseURL); ok && spec.ID == config.BuiltinConnectorCloudflare {
		trimmed := bytes.TrimSpace(rawResp)
		if len(trimmed) > 0 && trimmed[0] == '{' {
			var cfResp struct {
				Success bool `json:"success"`
				Result  struct {
					Status string `json:"status"`
				} `json:"result"`
			}
			if json.Unmarshal(trimmed, &cfResp) == nil {
				st := strings.ToLower(strings.TrimSpace(cfResp.Result.Status))
				if st == "expired" || st == "disabled" || st == "revoked" {
					return true, fmt.Sprintf("Cloudflare token status: %s", st)
				}
			}
		}
	}
	return false, ""
}

// CloseIdleConnections releases idle keep-alive sockets owned by the pooled SSRF-safe transport.
func (r *ConnectorRuntime) CloseIdleConnections() {
	if r == nil {
		return
	}
	r.mu.Lock()
	tr := r.pooledTransport
	r.mu.Unlock()
	if ci, ok := tr.(interface{ CloseIdleConnections() }); ok {
		ci.CloseIdleConnections()
	}
}

func (r *ConnectorRuntime) getPooledTransport(allowLoopback bool) http.RoundTripper {
	if r == nil {
		base := netsec.NewPooledSafeHTTPClient(connectorHTTPTimeout, allowLoopback, nil, nil)
		return &ssrfWrapTransport{base: base.Transport}
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.pooledTransport != nil && r.pooledAllowLoopback == allowLoopback {
		return r.pooledTransport
	}
	if r.pooledTransport != nil {
		if ci, ok := r.pooledTransport.(interface{ CloseIdleConnections() }); ok {
			ci.CloseIdleConnections()
		}
	}
	base := netsec.NewPooledSafeHTTPClient(connectorHTTPTimeout, allowLoopback, nil, nil)
	r.pooledTransport = &ssrfWrapTransport{base: base.Transport}
	r.pooledAllowLoopback = allowLoopback
	return r.pooledTransport
}

// ValidateSafeDocURL verifies an optional connector docUrl complies with SSRF rules.
func (r *ConnectorRuntime) ValidateSafeDocURL(rawURL string) error {
	allowLoopback := r != nil && r.allowLoopbackForTest
	_, err := validateSafeURL(rawURL, allowLoopback)
	return err
}

// ValidateConnectorNetworkPolicy verifies baseUrl and allowedHosts comply with SSRF rules.
func (r *ConnectorRuntime) ValidateConnectorNetworkPolicy(baseURL string, allowedHosts []string) error {
	allowLoopback := r != nil && r.allowLoopbackForTest
	u, err := validateSafeURL(baseURL, allowLoopback)
	if err != nil {
		return err
	}
	normHosts := config.NormalizeAllowedHosts(allowedHosts)
	if len(normHosts) == 0 {
		return fmt.Errorf("%w: allowedHosts cannot be empty", ErrInvalidInput)
	}
	for _, ah := range normHosts {
		if err := config.ValidateConnectorAllowedHost(ah); err != nil {
			return fmt.Errorf("%w: %v", ErrInvalidInput, err)
		}
		if err := validateAllowedHostSSRF(ah, allowLoopback); err != nil {
			return err
		}
	}
	if !config.HostMatchesAllowed(u.Host, normHosts) {
		return fmt.Errorf("%w: baseUrl host %q must be included in allowedHosts", ErrHostNotAllowed, u.Host)
	}
	return nil
}

type diskDocCacheMeta struct {
	URL         string `json:"url"`
	ResolvedURL string `json:"resolvedUrl"`
	ContentType string `json:"contentType"`
	FetchedAt   string `json:"fetchedAt"`
}

func docCacheKeyHash(resolvedURL string) string {
	sum := sha256.Sum256([]byte(strings.TrimSpace(resolvedURL)))
	return hex.EncodeToString(sum[:])
}

func (r *ConnectorRuntime) loadDiskDocCache(resolvedURL string) (cachedDoc, bool) {
	if r == nil || strings.TrimSpace(r.cacheDir) == "" {
		return cachedDoc{}, false
	}
	r.diskMu.Lock()
	defer r.diskMu.Unlock()

	hash := docCacheKeyHash(resolvedURL)
	metaPath := filepath.Join(r.cacheDir, hash+".meta.json")
	dataPath := filepath.Join(r.cacheDir, hash+".cache")

	metaBytes, err := os.ReadFile(metaPath)
	if err != nil || len(metaBytes) == 0 || len(metaBytes) > 16*1024 {
		return cachedDoc{}, false
	}
	var meta diskDocCacheMeta
	if err := json.Unmarshal(metaBytes, &meta); err != nil {
		return cachedDoc{}, false
	}
	fetchedAt, err := time.Parse(time.RFC3339, strings.TrimSpace(meta.FetchedAt))
	if err != nil || time.Since(fetchedAt) >= docFetchDiskCacheTTL {
		return cachedDoc{}, false
	}
	f, err := os.Open(dataPath)
	if err != nil {
		return cachedDoc{}, false
	}
	defer f.Close()
	rawBytes, err := io.ReadAll(io.LimitReader(f, docFetchMaxBytes+1))
	if err != nil || len(rawBytes) > docFetchMaxBytes {
		return cachedDoc{}, false
	}
	// Refresh mtime for LRU eviction ordering on disk cache hits.
	now := time.Now()
	_ = os.Chtimes(metaPath, now, now)

	resURL := strings.TrimSpace(meta.ResolvedURL)
	if resURL == "" {
		resURL = resolvedURL
	}
	return cachedDoc{
		resolvedURL: resURL,
		contentType: strings.TrimSpace(meta.ContentType),
		text:        string(rawBytes),
		fetchedAt:   fetchedAt,
	}, true
}

func writeCacheFileAtomic(dstPath string, data []byte) error {
	dir := filepath.Dir(dstPath)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, filepath.Base(dstPath)+".*.tmp")
	if err != nil {
		return err
	}
	tmp := f.Name()
	if _, err := f.Write(data); err != nil {
		_ = f.Close()
		_ = os.Remove(tmp)
		return err
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	_ = os.Chmod(tmp, 0o600)
	if err := os.Rename(tmp, dstPath); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

func truncateUTF8Bytes(s string, maxBytes int) string {
	if len(s) <= maxBytes {
		return s
	}
	end := maxBytes
	for end > 0 && !utf8.RuneStart(s[end]) {
		end--
	}
	return s[:end]
}

func (r *ConnectorRuntime) saveDiskDocCache(cacheKey, origURL string, doc cachedDoc) {
	if r == nil || strings.TrimSpace(r.cacheDir) == "" {
		return
	}
	r.diskMu.Lock()
	defer r.diskMu.Unlock()

	if len(doc.text) > docFetchMaxBytes {
		doc.text = truncateUTF8Bytes(doc.text, docFetchMaxBytes)
	}
	hash := docCacheKeyHash(cacheKey)
	metaPath := filepath.Join(r.cacheDir, hash+".meta.json")
	dataPath := filepath.Join(r.cacheDir, hash+".cache")

	if err := writeCacheFileAtomic(dataPath, []byte(doc.text)); err != nil {
		return
	}
	scrubber := &vault.Vault{}
	metaBytes, err := json.Marshal(diskDocCacheMeta{
		URL:         scrubber.ScrubText(origURL),
		ResolvedURL: scrubber.ScrubText(doc.resolvedURL),
		ContentType: doc.contentType,
		FetchedAt:   doc.fetchedAt.UTC().Format(time.RFC3339),
	})
	if err != nil {
		return
	}
	_ = writeCacheFileAtomic(metaPath, metaBytes)
	r.pruneDiskDocCache()
}

func (r *ConnectorRuntime) pruneDiskDocCache() {
	if r == nil || strings.TrimSpace(r.cacheDir) == "" {
		return
	}
	entries, err := os.ReadDir(r.cacheDir)
	if err != nil {
		return
	}
	type item struct {
		hash    string
		modTime time.Time
	}
	var metas []item
	for _, ent := range entries {
		if ent.IsDir() || !strings.HasSuffix(ent.Name(), ".meta.json") {
			continue
		}
		info, ierr := ent.Info()
		if ierr != nil {
			continue
		}
		metas = append(metas, item{
			hash:    strings.TrimSuffix(ent.Name(), ".meta.json"),
			modTime: info.ModTime(),
		})
	}
	if len(metas) <= docFetchDiskMaxFiles {
		return
	}
	sort.Slice(metas, func(i, j int) bool { return metas[i].modTime.Before(metas[j].modTime) })
	for i := 0; i < len(metas)-docFetchDiskMaxFiles; i++ {
		_ = os.Remove(filepath.Join(r.cacheDir, metas[i].hash+".meta.json"))
		_ = os.Remove(filepath.Join(r.cacheDir, metas[i].hash+".cache"))
	}
}

func normalizeDocMatchURL(raw string) string {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Host == "" {
		return strings.ToLower(strings.TrimRight(strings.TrimSpace(raw), "/"))
	}
	u.Scheme = strings.ToLower(u.Scheme)
	u.Host = strings.ToLower(u.Host)
	u.Path = strings.TrimRight(u.Path, "/")
	u.Fragment = ""
	return u.String()
}

func unwrapSwaggerInnerURL(raw string) string {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return ""
	}
	inner := strings.TrimSpace(u.Query().Get("url"))
	low := strings.ToLower(inner)
	if strings.HasPrefix(low, "http://") || strings.HasPrefix(low, "https://") {
		return inner
	}
	return ""
}

func findRegisteredConnectorForDocURL(origURL, resolvedURL string, connectors []config.ConnectorConfig) (config.ConnectorConfig, bool) {
	if len(connectors) == 0 {
		return config.ConnectorConfig{}, false
	}
	normOrig := normalizeDocMatchURL(origURL)
	normResolved := normalizeDocMatchURL(resolvedURL)
	resolvedU, _ := url.Parse(resolvedURL)

	// Pass 1: exact docUrl match (direct or Swagger ?url= unwrapped), including unconfigured built-in presets.
	for _, c := range connectors {
		if (!c.Enabled && !c.Builtin) || strings.TrimSpace(c.DocURL) == "" {
			continue
		}
		normConnDoc := normalizeDocMatchURL(c.DocURL)
		if normConnDoc != "" && (normConnDoc == normOrig || normConnDoc == normResolved) {
			return c, true
		}
		if inner := unwrapSwaggerInnerURL(c.DocURL); inner != "" {
			normInner := normalizeDocMatchURL(inner)
			if normInner != "" && (normInner == normOrig || normInner == normResolved) {
				return c, true
			}
		}
	}

	// Pass 2: enabled or built-in connector already carrying learned endpoints or a playbook on the same host.
	if resolvedU != nil && resolvedU.Host != "" {
		for _, c := range connectors {
			if (!c.Enabled && !c.Builtin) || (len(c.Endpoints) == 0 && strings.TrimSpace(c.PlaybookSkill) == "") {
				continue
			}
			if config.HostMatchesAllowed(resolvedU.Host, c.AllowedHosts) {
				return c, true
			}
		}
	}
	return config.ConnectorConfig{}, false
}

func connectorIsConfigured(c config.ConnectorConfig) bool {
	if !c.Enabled {
		return false
	}
	if strings.EqualFold(strings.TrimSpace(c.AuthType), "none") {
		return true
	}
	return strings.TrimSpace(c.SecretRef) != ""
}

func formatAlreadyRegisteredDocHint(c config.ConnectorConfig) string {
	epCount := len(c.Endpoints)
	slug := strings.TrimSpace(c.PlaybookSkill)
	if c.Builtin && !connectorIsConfigured(c) {
		if slug != "" {
			return fmt.Sprintf(
				"Built-in connector '%s' already includes %d endpoints and playbook '%s' (configured=false; no API key bound yet). Call read_skill('%s') or ask the user to bind an API key via /init %s.",
				c.ID, epCount, slug, slug, c.ID,
			)
		}
		return fmt.Sprintf(
			"Built-in connector '%s' already includes %d endpoints (configured=false; no API key bound yet). Ask the user to bind an API key via /init %s.",
			c.ID, epCount, c.ID,
		)
	}
	switch {
	case epCount > 0 && slug != "":
		return fmt.Sprintf(
			"Connector '%s' is already registered with %d endpoints and playbook '%s'; call connector_http_call directly or read_skill('%s') instead of re-fetching docs.",
			c.ID, epCount, slug, slug,
		)
	case epCount > 0:
		return fmt.Sprintf(
			"Connector '%s' is already registered with %d endpoints; call connector_http_call directly instead of re-fetching docs.",
			c.ID, epCount,
		)
	case slug != "":
		return fmt.Sprintf(
			"Connector '%s' is already registered with playbook '%s'; call read_skill('%s') or connector_http_call directly instead of re-fetching docs.",
			c.ID, slug, slug,
		)
	default:
		return fmt.Sprintf(
			"Connector '%s' is already registered; call connector_http_call directly and save newly learned endpoints via connector_update_endpoints instead of re-fetching docs.",
			c.ID,
		)
	}
}

// DocFetch fetches, caches (RAM + persistent disk), searches, and slices external API documentation
// (Swagger ?url= unwrap, OpenAPI YAML/JSON, Markdown, HTML).
func (r *ConnectorRuntime) DocFetch(ctx context.Context, rawURL, query, section string, offset, limit int) (map[string]any, error) {
	return r.DocFetchWithOptions(ctx, rawURL, query, section, offset, limit, false, nil)
}

// DocFetchWithOptions extends DocFetch with forceRefresh and an already-registered connector guard.
func (r *ConnectorRuntime) DocFetchWithOptions(
	ctx context.Context,
	rawURL, query, section string,
	offset, limit int,
	forceRefresh bool,
	existingConnectors []config.ConnectorConfig,
) (map[string]any, error) {
	allowLoopback := r != nil && r.allowLoopbackForTest
	origURL := strings.TrimSpace(rawURL)
	u, err := validateSafeURL(origURL, allowLoopback)
	if err != nil {
		return nil, err
	}

	resolvedURL := u.String()
	// Auto-unwrap Swagger UI ?url=https://.../openapi.yaml links
	if inner := strings.TrimSpace(u.Query().Get("url")); inner != "" {
		lowerInner := strings.ToLower(inner)
		if strings.HasPrefix(lowerInner, "http://") || strings.HasPrefix(lowerInner, "https://") {
			iu, ierr := validateSafeURL(inner, allowLoopback)
			if ierr != nil {
				return nil, fmt.Errorf("swagger unwrapped url rejected: %w", ierr)
			}
			resolvedURL = iu.String()
		}
	}

	if offset < 0 {
		offset = 0
	}
	if limit <= 0 {
		limit = docFetchDefaultLimit
	}
	if limit > docFetchMaxLimit {
		limit = docFetchMaxLimit
	}

	var doc cachedDoc
	var fromCache bool
	var fromDiskCache bool
	if r != nil && !forceRefresh {
		r.mu.Lock()
		if c, ok := r.docCache[resolvedURL]; ok && time.Since(c.fetchedAt) < docFetchCacheTTL {
			doc = c
			fromCache = true
		}
		r.mu.Unlock()
		if !fromCache {
			if dc, ok := r.loadDiskDocCache(resolvedURL); ok {
				doc = dc
				fromDiskCache = true
				r.mu.Lock()
				r.docCache[resolvedURL] = dc
				r.mu.Unlock()
			}
		}
	}

	if !fromCache && !fromDiskCache {
		client := r.newSafeHTTPClient(nil, nil)
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, resolvedURL, nil)
		if err != nil {
			return nil, fmt.Errorf("build doc_fetch request: %w", err)
		}
		req.Header.Set("User-Agent", "RouteHelm-DocFetch/1.0")
		req.Header.Set("Accept", "application/yaml, application/x-yaml, text/yaml, application/json, text/markdown, text/plain, text/html;q=0.8, */*;q=0.5")

		resp, err := client.Do(req)
		if err != nil {
			return nil, fmt.Errorf("doc_fetch request failed: %w", err)
		}
		defer resp.Body.Close()

		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			snippet, _ := io.ReadAll(io.LimitReader(resp.Body, 2048))
			return nil, fmt.Errorf("doc_fetch HTTP %d from %s: %s", resp.StatusCode, resolvedURL, strings.TrimSpace(string(snippet)))
		}
		rawBytes, err := io.ReadAll(io.LimitReader(resp.Body, docFetchMaxBytes+1))
		if err != nil {
			return nil, fmt.Errorf("read doc_fetch body: %w", err)
		}
		if len(rawBytes) > docFetchMaxBytes {
			rawBytes = rawBytes[:docFetchMaxBytes]
		}
		ct := strings.TrimSpace(resp.Header.Get("Content-Type"))
		text := normalizeDocText(ct, string(rawBytes))

		finalResolved := resolvedURL
		if resp.Request != nil && resp.Request.URL != nil {
			finalResolved = resp.Request.URL.String()
		}
		doc = cachedDoc{
			resolvedURL: finalResolved,
			contentType: ct,
			text:        text,
			fetchedAt:   time.Now(),
		}
		if r != nil {
			r.mu.Lock()
			if len(r.docCache) >= docFetchMaxCacheSize {
				var oldestKey string
				var oldestTime time.Time
				for k, v := range r.docCache {
					if oldestKey == "" || v.fetchedAt.Before(oldestTime) {
						oldestKey = k
						oldestTime = v.fetchedAt
					}
				}
				if oldestKey != "" {
					delete(r.docCache, oldestKey)
				}
			}
			r.docCache[resolvedURL] = doc
			r.mu.Unlock()
			r.saveDiskDocCache(resolvedURL, origURL, doc)
		}
	}

	filtered := doc.text
	matchCount := 0
	searchTerm := strings.TrimSpace(query)
	if searchTerm == "" {
		searchTerm = strings.TrimSpace(section)
	} else if strings.TrimSpace(section) != "" {
		searchTerm = searchTerm + " " + strings.TrimSpace(section)
	}
	if searchTerm != "" {
		filtered, matchCount = searchDocLines(doc.text, searchTerm)
	}

	runes := []rune(filtered)
	totalChars := len(runes)
	if offset > totalChars {
		offset = totalChars
	}
	end := offset + limit
	if end > totalChars {
		end = totalChars
	}
	sliceText := string(runes[offset:end])
	hasMore := end < totalChars
	nextOffset := end
	if !hasMore {
		nextOffset = 0
	}

	res := map[string]any{
		"url":           origURL,
		"resolvedUrl":   doc.resolvedURL,
		"contentType":   doc.contentType,
		"totalChars":    totalChars,
		"offset":        offset,
		"limit":         limit,
		"hasMore":       hasMore,
		"nextOffset":    nextOffset,
		"cached":        fromCache || fromDiskCache,
		"fromDiskCache": fromDiskCache,
		"matchCount":    matchCount,
		"content":       sliceText,
	}
	if !forceRefresh {
		if matchedConn, ok := findRegisteredConnectorForDocURL(origURL, resolvedURL, existingConnectors); ok {
			hint := formatAlreadyRegisteredDocHint(matchedConn)
			res["alreadyRegistered"] = true
			res["registeredConnectorId"] = matchedConn.ID
			res["builtin"] = matchedConn.Builtin
			res["configured"] = connectorIsConfigured(matchedConn)
			res["endpointCount"] = len(matchedConn.Endpoints)
			if matchedConn.PlaybookSkill != "" {
				res["playbookSkill"] = matchedConn.PlaybookSkill
			}
			res["warning"] = hint
			res["hint"] = hint
		}
	}
	return res, nil
}

// PreparedHTTPCall holds a validated, domain-locked, placeholder-checked connector HTTP call.
type PreparedHTTPCall struct {
	SessionID     string               `json:"sessionId,omitempty"`
	ConnectorID   string               `json:"connectorId"`
	ConnectorName string               `json:"connectorName"`
	Method        string               `json:"method"`
	URL           string               `json:"url"`
	Path          string               `json:"path"`
	Headers       map[string]string    `json:"headers,omitempty"`
	Query         map[string]string    `json:"query,omitempty"`
	BodyRaw       string               `json:"bodyRaw,omitempty"`
	BodyIsJSON    bool                 `json:"bodyIsJson,omitempty"`
	ReadOnly      bool                 `json:"readOnly"`
	Preview       ConnectorHITLPreview `json:"preview"`
}

func (r *ConnectorRuntime) PrepareHTTPCall(
	v *vault.Vault,
	sessionID string,
	conn config.ConnectorConfig,
	method string,
	rawPath string,
	query map[string]string,
	headers map[string]string,
	body any,
) (PreparedHTTPCall, error) {
	if !conn.Enabled {
		return PreparedHTTPCall{}, fmt.Errorf("%w: connector %q is disabled", ErrConnectorDisabled, conn.ID)
	}
	allowLoopback := r != nil && r.allowLoopbackForTest
	cleanSessionID := strings.TrimSpace(sessionID)

	normMethod := strings.ToUpper(strings.TrimSpace(method))
	if normMethod == "" {
		normMethod = http.MethodGet
	}
	switch normMethod {
	case http.MethodGet, http.MethodHead, http.MethodOptions,
		http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete:
	default:
		return PreparedHTTPCall{}, fmt.Errorf("%w: unsupported HTTP method %q", ErrInvalidInput, method)
	}

	// Validate placeholders BEFORE q.Encode() so URL-encoded placeholders can never bypass scope checks.
	if err := validateScopedPlaceholders(v, cleanSessionID, rawPath, conn); err != nil {
		return PreparedHTTPCall{}, err
	}
	for _, val := range query {
		if err := validateScopedPlaceholders(v, cleanSessionID, val, conn); err != nil {
			return PreparedHTTPCall{}, err
		}
	}

	targetURL, displayPath, err := resolveConnectorRequestURL(conn.BaseURL, rawPath, query)
	if err != nil {
		return PreparedHTTPCall{}, err
	}
	if _, err := validateSafeURL(targetURL.String(), allowLoopback); err != nil {
		return PreparedHTTPCall{}, err
	}
	if !config.HostMatchesAllowed(targetURL.Host, conn.AllowedHosts) {
		return PreparedHTTPCall{}, fmt.Errorf("%w: %q is outside allowedHosts %v", ErrHostNotAllowed, targetURL.Host, conn.AllowedHosts)
	}

	// Merge default headers + request headers (case-insensitive key deduplication so caller headers cleanly override defaults)
	mergedHeaders := make(map[string]string)
	setMergedHeader := func(rawKey, val string) {
		ck := strings.TrimSpace(rawKey)
		if ck == "" {
			return
		}
		for existingKey := range mergedHeaders {
			if strings.EqualFold(existingKey, ck) && existingKey != ck {
				delete(mergedHeaders, existingKey)
			}
		}
		mergedHeaders[ck] = val
	}
	for k, val := range conn.DefaultHeaders {
		setMergedHeader(k, val)
	}
	callerProvidedAuth := false
	callerClearedAuth := false
	for k, val := range headers {
		ck := strings.TrimSpace(k)
		if ck == "" {
			continue
		}
		if strings.EqualFold(ck, "Authorization") {
			callerProvidedAuth = true
			if strings.TrimSpace(val) == "" {
				callerClearedAuth = true
				for existingKey := range mergedHeaders {
					if strings.EqualFold(existingKey, "Authorization") {
						delete(mergedHeaders, existingKey)
					}
				}
				continue
			}
		}
		setMergedHeader(ck, val)
	}

	// Auto-inject Authorization: Bearer {{secretRef}} when authType == "bearer" and no Authorization header was supplied.
	if !callerProvidedAuth && !callerClearedAuth && strings.EqualFold(strings.TrimSpace(conn.AuthType), "bearer") {
		secRef := strings.TrimSpace(conn.SecretRef)
		if secRef != "" && strings.HasPrefix(secRef, "vault://connector/") {
			hasAuthHeader := false
			for existingKey, existingVal := range mergedHeaders {
				if strings.EqualFold(existingKey, "Authorization") && strings.TrimSpace(existingVal) != "" {
					hasAuthHeader = true
					break
				}
			}
			if !hasAuthHeader {
				setMergedHeader("Authorization", "Bearer {{"+secRef+"}}")
			}
		}
	}

	var bodyRaw string
	bodyIsJSON := false
	if body != nil {
		switch tv := body.(type) {
		case string:
			bodyRaw = tv
			trimmed := strings.TrimSpace(tv)
			if strings.HasPrefix(trimmed, "{") || strings.HasPrefix(trimmed, "[") {
				bodyIsJSON = true
			}
		default:
			b, merr := json.Marshal(tv)
			if merr != nil {
				return PreparedHTTPCall{}, fmt.Errorf("marshal request body: %w", merr)
			}
			bodyRaw = string(b)
			bodyIsJSON = true
		}
	}

	// Strict cross-scope Vault placeholder validation across URL, decoded query values, headers, and body!
	if err := validateScopedPlaceholders(v, cleanSessionID, targetURL.String(), conn); err != nil {
		return PreparedHTTPCall{}, err
	}
	for _, vals := range targetURL.Query() {
		for _, val := range vals {
			if err := validateScopedPlaceholders(v, cleanSessionID, val, conn); err != nil {
				return PreparedHTTPCall{}, err
			}
		}
	}
	for _, val := range mergedHeaders {
		if err := validateScopedPlaceholders(v, cleanSessionID, val, conn); err != nil {
			return PreparedHTTPCall{}, err
		}
	}
	if err := validateScopedPlaceholders(v, cleanSessionID, bodyRaw, conn); err != nil {
		return PreparedHTTPCall{}, err
	}

	// Build scrubbed preview for HITL card (preserves {{vault://...}} placeholders, scrubs any literal secrets)
	scrubText := func(s string) string {
		if v != nil {
			return v.ScrubText(s)
		}
		return s
	}
	previewHeaders := make(map[string]string, len(mergedHeaders))
	for k, val := range mergedHeaders {
		if strings.Contains(val, "{{vault://") {
			previewHeaders[k] = val
		} else {
			previewHeaders[k] = scrubText(val)
		}
	}
	previewQuery := make(map[string]string, len(query))
	for k, val := range query {
		if strings.Contains(val, "{{vault://") {
			previewQuery[k] = val
		} else {
			previewQuery[k] = scrubText(val)
		}
	}
	bodyPreview := scrubText(bodyRaw)
	if bodyIsJSON && bodyPreview != "" {
		var pretty bytes.Buffer
		if json.Indent(&pretty, []byte(bodyPreview), "", "  ") == nil {
			bodyPreview = pretty.String()
		}
	}
	if len(bodyPreview) > 4000 {
		bodyPreview = bodyPreview[:4000] + "\n... [truncated]"
	}

	isReadOnly := normMethod == http.MethodGet || normMethod == http.MethodHead || normMethod == http.MethodOptions
	return PreparedHTTPCall{
		SessionID:     cleanSessionID,
		ConnectorID:   conn.ID,
		ConnectorName: conn.Name,
		Method:        normMethod,
		URL:           targetURL.String(),
		Path:          displayPath,
		Headers:       mergedHeaders,
		Query:         query,
		BodyRaw:       bodyRaw,
		BodyIsJSON:    bodyIsJSON,
		ReadOnly:      isReadOnly,
		Preview: ConnectorHITLPreview{
			ConnectorID: conn.ID,
			Name:        conn.Name,
			BaseURL:     conn.BaseURL,
			Method:      normMethod,
			URL:         scrubText(targetURL.String()),
			Path:        displayPath,
			Headers:     previewHeaders,
			Query:       previewQuery,
			BodyPreview: bodyPreview,
		},
	}, nil
}

// ExecuteHTTPCall injects scoped Vault credentials strictly in Go memory right before dispatch,
// enforces SSRF + allowedHosts across redirects, and intercepts sensitive JSON response fields into ephemeral Vault.
func (r *ConnectorRuntime) ExecuteHTTPCall(
	ctx context.Context,
	v *vault.Vault,
	conn config.ConnectorConfig,
	prep PreparedHTTPCall,
) (map[string]any, error) {
	if !conn.Enabled {
		return nil, fmt.Errorf("%w: connector %q is disabled", ErrConnectorDisabled, conn.ID)
	}
	allowLoopback := r != nil && r.allowLoopbackForTest
	cleanSessionID := strings.TrimSpace(prep.SessionID)

	// Re-validate target URL and allowedHosts right before dispatch
	u, err := validateSafeURL(prep.URL, allowLoopback)
	if err != nil {
		return nil, err
	}
	if !config.HostMatchesAllowed(u.Host, conn.AllowedHosts) {
		return nil, fmt.Errorf("%w: %q is outside allowedHosts %v", ErrHostNotAllowed, u.Host, conn.AllowedHosts)
	}

	// Resolve placeholders strictly in memory with strict session + connector scope enforcement
	var injectedSecrets []string
	resolvePlaceholders := func(input string) (string, bool, error) {
		if !strings.Contains(input, "{{vault://") {
			if unescaped, uerr := url.QueryUnescape(input); uerr == nil && strings.Contains(unescaped, "{{vault://") {
				if err := validateScopedPlaceholders(v, cleanSessionID, unescaped, conn); err != nil {
					return "", false, err
				}
			}
			return input, false, nil
		}
		if err := validateScopedPlaceholders(v, cleanSessionID, input, conn); err != nil {
			return "", false, err
		}
		var replaceErr error
		injected := false
		out := reVaultPlaceholder.ReplaceAllStringFunc(input, func(match string) string {
			if replaceErr != nil {
				return match
			}
			sub := reVaultPlaceholder.FindStringSubmatch(match)
			if len(sub) != 2 {
				return match
			}
			ref := sub[1]
			if vault.IsEphemeralVaultRef(ref) {
				if v == nil {
					replaceErr = errors.New("vault not configured")
					return match
				}
				sec, _, rerr := v.ResolveEphemeralScoped(ref, cleanSessionID, conn.ID, true)
				if rerr != nil {
					if errors.Is(rerr, vault.ErrEphemeralScopeForbidden) {
						replaceErr = fmt.Errorf("%w: %v", ErrCrossScopeVaultForbidden, rerr)
					} else {
						replaceErr = fmt.Errorf("resolve ephemeral ref %s: %w", ref, rerr)
					}
					return match
				}
				injected = true
				injectedSecrets = append(injectedSecrets, sec)
				return sec
			}
			if ref != conn.SecretRef {
				replaceErr = fmt.Errorf("%w: ref %q is not bound to connector %q", ErrCrossScopeVaultForbidden, ref, conn.ID)
				return match
			}
			if v == nil {
				replaceErr = errors.New("vault not configured")
				return match
			}
			payload, _, rerr := v.Resolve(ctx, ref)
			if rerr != nil {
				replaceErr = fmt.Errorf("resolve connector secret %s: %w", ref, rerr)
				return match
			}
			injected = true
			injectedSecrets = append(injectedSecrets, payload.Secret)
			return payload.Secret
		})
		return out, injected, replaceErr
	}

	// Inject URL path AND query placeholders if any {{vault://...}} lived in URL path or query values
	dispatchURL := prep.URL
	if strings.Contains(dispatchURL, "{{vault://") || strings.Contains(strings.ToLower(dispatchURL), "%7b%7bvault") {
		parsedU, _ := url.Parse(prep.URL)
		if parsedU != nil {
			if strings.Contains(parsedU.Path, "{{vault://") {
				repPath, _, rerr := resolvePlaceholders(parsedU.Path)
				if rerr != nil {
					return nil, rerr
				}
				parsedU.Path = repPath
				parsedU.RawPath = ""
			}
			q := parsedU.Query()
			for k, vals := range q {
				for i, val := range vals {
					rep, _, rerr := resolvePlaceholders(val)
					if rerr != nil {
						return nil, rerr
					}
					vals[i] = rep
				}
				q[k] = vals
			}
			parsedU.RawQuery = q.Encode()
			dispatchURL = parsedU.String()
		}
	}

	dispatchBody := prep.BodyRaw
	if dispatchBody != "" {
		var rerr error
		dispatchBody, _, rerr = resolvePlaceholders(dispatchBody)
		if rerr != nil {
			return nil, rerr
		}
	}

	var bodyReader io.Reader
	if dispatchBody != "" {
		bodyReader = strings.NewReader(dispatchBody)
	}
	req, err := http.NewRequestWithContext(ctx, prep.Method, dispatchURL, bodyReader)
	if err != nil {
		return nil, fmt.Errorf("build connector HTTP request: %w", err)
	}
	hasContentType := false
	var injectedHeaders []string
	for k, val := range prep.Headers {
		resolvedVal, wasInjected, rerr := resolvePlaceholders(val)
		if rerr != nil {
			return nil, rerr
		}
		if wasInjected {
			injectedHeaders = append(injectedHeaders, k)
		}
		if strings.EqualFold(k, "Content-Type") {
			hasContentType = true
		}
		req.Header.Set(k, resolvedVal)
	}
	if !hasContentType && prep.BodyIsJSON && dispatchBody != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	if req.Header.Get("User-Agent") == "" {
		req.Header.Set("User-Agent", "RouteHelm-Connector/1.0")
	}

	client := r.newSafeHTTPClient(conn.AllowedHosts, injectedHeaders)
	resp, err := client.Do(req)
	// Wipe in-memory copies of dispatched body right after client.Do
	dispatchBody = ""
	if err != nil {
		errMsg := err.Error()
		if v != nil {
			errMsg = v.ScrubText(errMsg, injectedSecrets...)
		}
		return nil, fmt.Errorf("connector_http_call failed: %s", errMsg)
	}
	defer resp.Body.Close()

	rawResp, err := io.ReadAll(io.LimitReader(resp.Body, connectorHTTPMaxRespBytes+1))
	if err != nil {
		errMsg := err.Error()
		if v != nil {
			errMsg = v.ScrubText(errMsg, injectedSecrets...)
		}
		return nil, fmt.Errorf("read connector HTTP response: %s", errMsg)
	}
	truncated := len(rawResp) > connectorHTTPMaxRespBytes
	if truncated {
		rawResp = rawResp[:connectorHTTPMaxRespBytes]
	}

	if expired, reason := detectPassiveAuthExpiry(conn, req.URL.Path, resp.StatusCode, rawResp); expired {
		r.notifyAuthExpired(conn.ID, resp.StatusCode, reason)
	}

	contentType := strings.TrimSpace(resp.Header.Get("Content-Type"))
	if v != nil {
		contentType = v.ScrubText(contentType, injectedSecrets...)
	}
	intercepted := make(map[string]string)

	// Intercept sensitive auth response headers (Set-Cookie, Authorization, X-Auth-Token, etc.)
	// into ephemeral Vault slots so multi-step cookie/token login flows work zero-trust!
	authRespHeaders := []string{
		"Set-Cookie",
		"Authorization",
		"X-Auth-Token",
		"X-Access-Token",
		"X-Refresh-Token",
		"X-Session-Token",
		"X-Api-Key",
		"X-Csrf-Token",
	}
	safeRespHeaders := make(map[string]string)
	for _, hName := range authRespHeaders {
		vals := resp.Header.Values(hName)
		if len(vals) == 0 {
			continue
		}
		joined := strings.TrimSpace(strings.Join(vals, "; "))
		if joined == "" {
			continue
		}
		if v != nil && !strings.HasPrefix(joined, "vault://") {
			if ref, serr := v.StoreEphemeral(joined, 0, vault.EphemeralMeta{
				SessionID:   cleanSessionID,
				ConnectorID: conn.ID,
				FieldPath:   "header." + strings.ToLower(hName),
			}); serr == nil {
				intercepted["header."+strings.ToLower(hName)] = ref
				safeRespHeaders[hName] = ref
				continue
			}
		}
		if v != nil {
			safeRespHeaders[hName] = v.ScrubText(joined, injectedSecrets...)
		} else {
			safeRespHeaders[hName] = vault.RedactedPlaceholder
		}
	}

	var bodyOut any
	trimmedResp := bytes.TrimSpace(rawResp)
	isJSON := strings.Contains(strings.ToLower(contentType), "json") ||
		(len(trimmedResp) > 0 && (trimmedResp[0] == '{' || trimmedResp[0] == '['))

	if isJSON && len(trimmedResp) > 0 {
		var parsed any
		if uerr := json.Unmarshal(trimmedResp, &parsed); uerr == nil {
			sanitized := interceptAndScrubJSON(v, cleanSessionID, conn, parsed, "", intercepted, injectedSecrets)
			bodyOut = sanitized
		}
	}
	if bodyOut == nil {
		txt := string(rawResp)
		if v != nil {
			txt = v.ScrubText(txt, injectedSecrets...)
		}
		if len(txt) > 16000 {
			txt = txt[:16000] + "\n... [truncated]"
		}
		bodyOut = txt
	}

	// Scrub URL reported back to caller
	safeURL := prep.URL
	if v != nil {
		safeURL = v.ScrubText(safeURL, injectedSecrets...)
	}

	res := map[string]any{
		"statusCode":       resp.StatusCode,
		"ok":               resp.StatusCode >= 200 && resp.StatusCode < 300,
		"connectorId":      conn.ID,
		"method":           prep.Method,
		"url":              safeURL,
		"contentType":      contentType,
		"body":             bodyOut,
		"interceptedCount": len(intercepted),
	}
	if len(intercepted) > 0 {
		res["interceptedSecrets"] = intercepted
	}
	if len(safeRespHeaders) > 0 {
		res["responseHeaders"] = safeRespHeaders
	}
	if truncated {
		res["truncated"] = true
	}
	return res, nil
}

type ssrfWrapTransport struct {
	base http.RoundTripper
}

func (t *ssrfWrapTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	resp, err := t.base.RoundTrip(req)
	if err != nil && errors.Is(err, netsec.ErrSSRFBlocked) && !errors.Is(err, ErrSSRFBlocked) {
		return nil, fmt.Errorf("%w: %w", ErrSSRFBlocked, err)
	}
	return resp, err
}

func (t *ssrfWrapTransport) CloseIdleConnections() {
	type closeIdler interface {
		CloseIdleConnections()
	}
	if ci, ok := t.base.(closeIdler); ok {
		ci.CloseIdleConnections()
	}
}

func (r *ConnectorRuntime) newSafeHTTPClient(allowedHosts []string, extraStripHeaders []string) *http.Client {
	allowLoopback := r != nil && r.allowLoopbackForTest
	client := netsec.NewPooledSafeHTTPClient(
		connectorHTTPTimeout,
		allowLoopback,
		extraStripHeaders,
		func(req *http.Request, via []*http.Request) error {
			if len(via) >= connectorHTTPMaxRedirects {
				return fmt.Errorf("%w: exceeded %d redirects", ErrSSRFBlocked, connectorHTTPMaxRedirects)
			}
			if _, err := validateSafeURL(req.URL.String(), allowLoopback); err != nil {
				return fmt.Errorf("redirect blocked: %w", err)
			}
			if len(allowedHosts) > 0 && !config.HostMatchesAllowed(req.URL.Host, allowedHosts) {
				return fmt.Errorf("redirect blocked: %w: %q not in allowedHosts", ErrHostNotAllowed, req.URL.Host)
			}
			return nil
		},
	)
	baseCheckRedirect := client.CheckRedirect
	client.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if err := baseCheckRedirect(req, via); err != nil {
			if errors.Is(err, netsec.ErrSSRFBlocked) && !errors.Is(err, ErrSSRFBlocked) {
				return fmt.Errorf("%w: %w", ErrSSRFBlocked, err)
			}
			return err
		}
		return nil
	}
	client.Transport = r.getPooledTransport(allowLoopback)
	return client
}

func validateSafeURL(raw string, allowLoopback bool) (*url.URL, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return nil, fmt.Errorf("%w: URL cannot be empty", ErrInvalidInput)
	}
	u, err := url.Parse(trimmed)
	if err != nil {
		return nil, fmt.Errorf("%w: invalid URL: %v", ErrInvalidInput, err)
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" {
		return nil, fmt.Errorf("%w: scheme %q forbidden (only http/https allowed)", ErrSSRFBlocked, u.Scheme)
	}
	if u.User != nil {
		return nil, fmt.Errorf("%w: embedded URL credentials are forbidden", ErrSSRFBlocked)
	}
	host := strings.TrimSpace(u.Hostname())
	if host == "" {
		return nil, fmt.Errorf("%w: URL host cannot be empty", ErrInvalidInput)
	}
	if err := validateHostnameSSRF(host, allowLoopback); err != nil {
		return nil, err
	}
	return u, nil
}

func validateAllowedHostSSRF(entry string, allowLoopback bool) error {
	host := strings.ToLower(strings.TrimSpace(entry))
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	host = strings.Trim(host, "[]")
	return validateHostnameSSRF(host, allowLoopback)
}

func validateHostnameSSRF(host string, allowLoopback bool) error {
	if err := netsec.ValidatePublicHost(host, allowLoopback); err != nil {
		return fmt.Errorf("%w: %v", ErrSSRFBlocked, err)
	}
	return nil
}

func resolveConnectorRequestURL(baseRaw, pathRaw string, query map[string]string) (*url.URL, string, error) {
	baseU, err := url.Parse(strings.TrimSpace(baseRaw))
	if err != nil {
		return nil, "", fmt.Errorf("%w: invalid baseUrl: %v", ErrInvalidInput, err)
	}
	p := strings.TrimSpace(pathRaw)
	var target *url.URL
	if strings.HasPrefix(strings.ToLower(p), "http://") || strings.HasPrefix(strings.ToLower(p), "https://") {
		target, err = url.Parse(p)
		if err != nil {
			return nil, "", fmt.Errorf("%w: invalid request URL: %v", ErrInvalidInput, err)
		}
	} else {
		cp := *baseU
		relU, rerr := url.Parse(p)
		if rerr != nil {
			return nil, "", fmt.Errorf("%w: invalid request path: %v", ErrInvalidInput, rerr)
		}
		basePath := strings.TrimRight(cp.Path, "/")
		relPath := relU.Path
		if relPath == "" {
			cp.Path = basePath
			if cp.Path == "" {
				cp.Path = "/"
			}
		} else {
			if !strings.HasPrefix(relPath, "/") {
				relPath = "/" + relPath
			}
			// Avoid duplicating basePath if caller already included it
			if basePath != "" && (relPath == basePath || strings.HasPrefix(relPath, basePath+"/")) {
				cp.Path = relPath
			} else {
				cp.Path = basePath + relPath
			}
		}
		q := cp.Query()
		for k, vals := range relU.Query() {
			for _, val := range vals {
				q.Add(k, val)
			}
		}
		cp.RawQuery = q.Encode()
		target = &cp
	}

	if len(query) > 0 {
		q := target.Query()
		keys := make([]string, 0, len(query))
		for k := range query {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			q.Set(k, query[k])
		}
		target.RawQuery = q.Encode()
	}
	displayPath := target.Path
	if target.RawQuery != "" {
		displayPath += "?" + target.RawQuery
	}
	return target, displayPath, nil
}

func validateScopedPlaceholders(v *vault.Vault, sessionID, text string, conn config.ConnectorConfig) error {
	candidates := []string{text}
	if unescaped, err := url.QueryUnescape(text); err == nil && unescaped != text {
		candidates = append(candidates, unescaped)
	}
	for _, cand := range candidates {
		if !strings.Contains(cand, "{{vault://") {
			continue
		}
		matches := reVaultPlaceholder.FindAllStringSubmatch(cand, -1)
		for _, m := range matches {
			if len(m) != 2 {
				continue
			}
			ref := m[1]
			if vault.IsEphemeralVaultRef(ref) {
				if v == nil {
					return fmt.Errorf("%w: vault unavailable for ephemeral placeholder %q", ErrCrossScopeVaultForbidden, ref)
				}
				if _, err := v.CheckEphemeralScope(ref, sessionID, conn.ID, true); err != nil {
					return fmt.Errorf("%w: %v", ErrCrossScopeVaultForbidden, err)
				}
				continue
			}
			if strings.HasPrefix(ref, "vault://connector/") {
				if conn.SecretRef == "" || ref != conn.SecretRef {
					return fmt.Errorf("%w: placeholder %q is not bound to connector %q (bound=%q)", ErrCrossScopeVaultForbidden, ref, conn.ID, conn.SecretRef)
				}
				continue
			}
			return fmt.Errorf("%w: scope in %q cannot be injected into external API connectors", ErrCrossScopeVaultForbidden, ref)
		}
	}
	return nil
}

func interceptAndScrubJSON(
	v *vault.Vault,
	sessionID string,
	conn config.ConnectorConfig,
	node any,
	dotPath string,
	intercepted map[string]string,
	extraSecrets []string,
) any {
	switch cur := node.(type) {
	case map[string]any:
		out := make(map[string]any, len(cur))
		keys := make([]string, 0, len(cur))
		for k := range cur {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			val := cur[k]
			nextPath := k
			if dotPath != "" {
				nextPath = dotPath + "." + k
			}
			if strVal, ok := val.(string); ok {
				if shouldInterceptSecretField(k, nextPath, strVal, conn.SecretPaths) {
					if v != nil {
						if ephRef, err := v.StoreEphemeral(strVal, vault.DefaultEphemeralTTL, vault.EphemeralMeta{
							SessionID:   sessionID,
							ConnectorID: conn.ID,
							FieldPath:   nextPath,
						}); err == nil {
							intercepted[nextPath] = ephRef
							out[k] = ephRef
							continue
						}
					}
					out[k] = vault.RedactedPlaceholder
					continue
				}
				if v != nil {
					out[k] = v.ScrubText(strVal, extraSecrets...)
				} else {
					out[k] = strVal
				}
				continue
			}
			if arrVal, ok := val.([]any); ok && shouldInterceptSecretArrayKey(k, nextPath, conn.SecretPaths) {
				outArr := make([]any, len(arrVal))
				for i, item := range arrVal {
					elemPath := fmt.Sprintf("%s[%d]", nextPath, i)
					if s, ok := item.(string); ok {
						trimmed := strings.TrimSpace(s)
						if trimmed != "" && !vault.IsAnyVaultRef(trimmed) && !strings.HasPrefix(trimmed, "[REDACTED") {
							if v != nil {
								if ephRef, err := v.StoreEphemeral(s, vault.DefaultEphemeralTTL, vault.EphemeralMeta{
									SessionID:   sessionID,
									ConnectorID: conn.ID,
									FieldPath:   elemPath,
								}); err == nil {
									intercepted[elemPath] = ephRef
									outArr[i] = ephRef
									continue
								}
							}
							outArr[i] = vault.RedactedPlaceholder
							continue
						}
						outArr[i] = s
						continue
					}
					outArr[i] = interceptAndScrubJSON(v, sessionID, conn, item, elemPath, intercepted, extraSecrets)
				}
				out[k] = outArr
				continue
			}
			out[k] = interceptAndScrubJSON(v, sessionID, conn, val, nextPath, intercepted, extraSecrets)
		}
		return out
	case []any:
		out := make([]any, len(cur))
		for i, item := range cur {
			nextPath := fmt.Sprintf("[%d]", i)
			if dotPath != "" {
				nextPath = fmt.Sprintf("%s[%d]", dotPath, i)
			}
			if s, ok := item.(string); ok && strings.Contains(s, "-----BEGIN ") && strings.Contains(s, "PRIVATE KEY-----") {
				if v != nil {
					if ephRef, err := v.StoreEphemeral(s, vault.DefaultEphemeralTTL, vault.EphemeralMeta{
						SessionID:   sessionID,
						ConnectorID: conn.ID,
						FieldPath:   nextPath,
					}); err == nil {
						intercepted[nextPath] = ephRef
						out[i] = ephRef
						continue
					}
				}
				out[i] = vault.RedactedPlaceholder
				continue
			}
			out[i] = interceptAndScrubJSON(v, sessionID, conn, item, nextPath, intercepted, extraSecrets)
		}
		return out
	case string:
		if v != nil {
			return v.ScrubText(cur, extraSecrets...)
		}
		return cur
	default:
		return node
	}
}

func shouldInterceptSecretArrayKey(key, dotPath string, customPaths []string) bool {
	normPath := normalizeDotPathForMatch(dotPath)
	for _, cp := range customPaths {
		ncp := normalizeDotPathForMatch(cp)
		if ncp == "" {
			continue
		}
		if strings.EqualFold(normPath, ncp) || strings.HasSuffix(strings.ToLower(normPath), "."+strings.ToLower(ncp)) {
			return true
		}
	}
	k := strings.ToLower(strings.TrimSpace(key))
	if k == "" {
		return false
	}
	if vault.IsSensitiveFieldName(k) {
		return true
	}
	singular := strings.TrimSuffix(k, "s")
	if singular != k && vault.IsSensitiveFieldName(singular) {
		return true
	}
	switch k {
	case "passwords", "root_passwords", "secrets", "tokens", "api_keys", "apikeys", "private_keys", "ssh_keys", "cookies", "credentials":
		return true
	}
	return false
}

func shouldInterceptSecretField(key, dotPath, val string, customPaths []string) bool {
	trimmed := strings.TrimSpace(val)
	if trimmed == "" || vault.IsAnyVaultRef(trimmed) || strings.HasPrefix(trimmed, "[REDACTED") {
		return false
	}
	// Check explicit connector secretPaths (normalize array indices e.g. items[0].credentials.password -> items.credentials.password)
	normPath := normalizeDotPathForMatch(dotPath)
	for _, cp := range customPaths {
		ncp := normalizeDotPathForMatch(cp)
		if ncp == "" {
			continue
		}
		if strings.EqualFold(normPath, ncp) || strings.HasSuffix(strings.ToLower(normPath), "."+strings.ToLower(ncp)) {
			return true
		}
	}
	k := strings.ToLower(strings.TrimSpace(key))
	// Exclude non-secret metadata fields
	switch k {
	case "token_type", "tokentype", "password_set", "has_password", "token_expires_at", "token_expiry", "secret_ref", "secretref", "auth_type", "authtype", "turnstile_token_required", "cookie_policy":
		return false
	}
	switch k {
	case "password", "root_password", "rootpassword", "initial_password", "ssh_password", "passwd",
		"secret", "client_secret", "clientsecret", "api_secret", "apisecret",
		"private_key", "privatekey", "ssh_key", "sshkey", "ssh_private_key",
		"token", "access_token", "accesstoken", "refresh_token", "refreshtoken", "auth_token", "authtoken",
		"api_key", "apikey", "passphrase", "cookie", "set_cookie", "set-cookie":
		return true
	}
	if vault.IsSensitiveFieldName(k) {
		return true
	}
	return strings.Contains(trimmed, "-----BEGIN ") && strings.Contains(trimmed, "PRIVATE KEY-----")
}

var reBracketIndex = lazyre.Regexp{Pattern: `\[\d+\]`}

func normalizeDotPathForMatch(p string) string {
	cleaned := reBracketIndex.ReplaceAllString(strings.TrimSpace(p), "")
	cleaned = strings.TrimPrefix(cleaned, ".")
	return strings.ReplaceAll(cleaned, "..", ".")
}

func normalizeDocText(contentType, raw string) string {
	ct := strings.ToLower(contentType)
	trimmed := strings.TrimSpace(raw)
	isHTML := strings.Contains(ct, "text/html") ||
		strings.HasPrefix(strings.ToLower(trimmed), "<!doctype html") ||
		strings.HasPrefix(strings.ToLower(trimmed), "<html")
	if !isHTML {
		return strings.ReplaceAll(raw, "\r\n", "\n")
	}
	cleaned := reHTMLScriptStyle.ReplaceAllString(raw, "\n")
	cleaned = reHTMLBlockBreak.ReplaceAllString(cleaned, "\n")
	cleaned = reHTMLTag.ReplaceAllString(cleaned, " ")
	cleaned = html.UnescapeString(cleaned)
	cleaned = strings.ReplaceAll(cleaned, "\r\n", "\n")
	cleaned = reMultiSpaces.ReplaceAllString(cleaned, " ")
	lines := strings.Split(cleaned, "\n")
	out := make([]string, 0, len(lines))
	for _, ln := range lines {
		t := strings.TrimSpace(ln)
		if t != "" {
			out = append(out, t)
		}
	}
	return reMultiBlankLines.ReplaceAllString(strings.Join(out, "\n"), "\n\n")
}

func searchDocLines(docText, query string) (string, int) {
	lines := strings.Split(docText, "\n")
	rawTerms := strings.Fields(strings.ToLower(query))
	if len(rawTerms) == 0 {
		return docText, 0
	}
	type span struct{ start, end int }
	var spans []span
	hits := 0
	for i, ln := range lines {
		lower := strings.ToLower(ln)
		matched := false
		for _, term := range rawTerms {
			if strings.Contains(lower, term) {
				matched = true
				break
			}
		}
		if matched {
			hits++
			s := i - 2
			if s < 0 {
				s = 0
			}
			e := i + 26
			if e > len(lines) {
				e = len(lines)
			}
			if len(spans) > 0 && s <= spans[len(spans)-1].end {
				if e > spans[len(spans)-1].end {
					spans[len(spans)-1].end = e
				}
			} else {
				spans = append(spans, span{start: s, end: e})
			}
		}
	}
	if len(spans) == 0 {
		return fmt.Sprintf("(no matches for %q in %d lines)", query, len(lines)), 0
	}
	var sb strings.Builder
	for idx, sp := range spans {
		if idx > 0 {
			sb.WriteString("\n---\n")
		}
		sb.WriteString(fmt.Sprintf("# lines %d-%d\n", sp.start+1, sp.end))
		for i := sp.start; i < sp.end; i++ {
			sb.WriteString(lines[i])
			sb.WriteByte('\n')
		}
	}
	return sb.String(), hits
}

func slugifyConnectorID(raw string) string {
	s := strings.ToLower(strings.TrimSpace(raw))
	s = reConnectorSlug.ReplaceAllString(s, "-")
	s = strings.Trim(s, "-_")
	if len(s) > 48 {
		s = s[:48]
	}
	if s == "" || !config.IsValidConnectorID(s) {
		return "connector-" + strings.ReplaceAll(strings.ToLower(time.Now().UTC().Format("150405")), ":", "")
	}
	return s
}
