package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"routehelm/internal/config"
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
	docFetchCacheTTL     = 15 * time.Minute
	docFetchMaxCacheSize = 16
	docFetchDefaultLimit = 12000
	docFetchMaxLimit     = 32000

	connectorHTTPMaxRespBytes = 2 * 1024 * 1024 // 2 MB
	connectorHTTPMaxRedirects = 5
	connectorHTTPTimeout      = 25 * time.Second
)

var (
	reVaultPlaceholder = regexp.MustCompile(`\{\{(vault://[^}\s]+)\}\}`)
	reHTMLScriptStyle  = regexp.MustCompile(`(?is)<(script|style|noscript|svg|head)[^>]*>.*?</(script|style|noscript|svg|head)>`)
	reHTMLBlockBreak   = regexp.MustCompile(`(?i)</?(?:p|div|br|li|tr|h[1-6]|section|article|header|footer|pre|blockquote)[^>]*>`)
	reHTMLTag          = regexp.MustCompile(`<[^>]+>`)
	reMultiBlankLines  = regexp.MustCompile(`\n{3,}`)
	reMultiSpaces      = regexp.MustCompile(`[ \t]{2,}`)
	reConnectorSlug    = regexp.MustCompile(`[^a-z0-9_-]+`)
)

type cachedDoc struct {
	resolvedURL string
	contentType string
	text        string
	fetchedAt   time.Time
}

// ConnectorRuntime provides SSRF-hardened HTTP, doc caching/search, scoped Vault injection,
// and zero-trust ephemeral response interception for Agent API connectors.
type ConnectorRuntime struct {
	mu                   sync.Mutex
	docCache             map[string]cachedDoc
	allowLoopbackForTest bool // test-only unexported hook; NEVER exposed via config or RPC
}

func NewConnectorRuntime() *ConnectorRuntime {
	return &ConnectorRuntime{
		docCache: make(map[string]cachedDoc),
	}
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

// DocFetch fetches, caches, searches, and slices external API documentation (Swagger ?url= unwrap, OpenAPI YAML/JSON, Markdown, HTML).
func (r *ConnectorRuntime) DocFetch(ctx context.Context, rawURL, query, section string, offset, limit int) (map[string]any, error) {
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
	if r != nil {
		r.mu.Lock()
		if c, ok := r.docCache[resolvedURL]; ok && time.Since(c.fetchedAt) < docFetchCacheTTL {
			doc = c
			fromCache = true
		}
		r.mu.Unlock()
	}

	if !fromCache {
		client := r.newSafeHTTPClient(nil)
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

	return map[string]any{
		"url":         origURL,
		"resolvedUrl": doc.resolvedURL,
		"contentType": doc.contentType,
		"totalChars":  totalChars,
		"offset":      offset,
		"limit":       limit,
		"hasMore":     hasMore,
		"nextOffset":  nextOffset,
		"cached":      fromCache,
		"matchCount":  matchCount,
		"content":     sliceText,
	}, nil
}

// PreparedHTTPCall holds a validated, domain-locked, placeholder-checked connector HTTP call.
type PreparedHTTPCall struct {
	ConnectorID   string            `json:"connectorId"`
	ConnectorName string            `json:"connectorName"`
	Method        string            `json:"method"`
	URL           string            `json:"url"`
	Path          string            `json:"path"`
	Headers       map[string]string `json:"headers,omitempty"`
	Query         map[string]string `json:"query,omitempty"`
	BodyRaw       string            `json:"bodyRaw,omitempty"`
	BodyIsJSON    bool              `json:"bodyIsJson,omitempty"`
	ReadOnly      bool              `json:"readOnly"`
	Preview       ConnectorHITLPreview `json:"preview"`
}

func (r *ConnectorRuntime) PrepareHTTPCall(
	v *vault.Vault,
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

	// Merge default headers + request headers
	mergedHeaders := make(map[string]string)
	for k, val := range conn.DefaultHeaders {
		ck := strings.TrimSpace(k)
		if ck != "" {
			mergedHeaders[ck] = val
		}
	}
	for k, val := range headers {
		ck := strings.TrimSpace(k)
		if ck != "" {
			mergedHeaders[ck] = val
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

	// Strict cross-scope Vault placeholder validation across URL, query, headers, and body!
	if err := validateScopedPlaceholders(targetURL.String(), conn); err != nil {
		return PreparedHTTPCall{}, err
	}
	for _, val := range query {
		if err := validateScopedPlaceholders(val, conn); err != nil {
			return PreparedHTTPCall{}, err
		}
	}
	for _, val := range mergedHeaders {
		if err := validateScopedPlaceholders(val, conn); err != nil {
			return PreparedHTTPCall{}, err
		}
	}
	if err := validateScopedPlaceholders(bodyRaw, conn); err != nil {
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

	// Re-validate target URL and allowedHosts right before dispatch
	u, err := validateSafeURL(prep.URL, allowLoopback)
	if err != nil {
		return nil, err
	}
	if !config.HostMatchesAllowed(u.Host, conn.AllowedHosts) {
		return nil, fmt.Errorf("%w: %q is outside allowedHosts %v", ErrHostNotAllowed, u.Host, conn.AllowedHosts)
	}

	// Resolve placeholders strictly in memory
	var injectedSecrets []string
	resolvePlaceholders := func(input string) (string, error) {
		if !strings.Contains(input, "{{vault://") {
			return input, nil
		}
		if err := validateScopedPlaceholders(input, conn); err != nil {
			return "", err
		}
		var replaceErr error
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
				sec, _, rerr := v.ResolveEphemeral(ref)
				if rerr != nil {
					replaceErr = fmt.Errorf("resolve ephemeral ref %s: %w", ref, rerr)
					return match
				}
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
			injectedSecrets = append(injectedSecrets, payload.Secret)
			return payload.Secret
		})
		return out, replaceErr
	}

	// Inject query params if any placeholder lived in query values
	dispatchURL := prep.URL
	if strings.Contains(dispatchURL, "{{vault://") || strings.Contains(dispatchURL, "%7B%7Bvault") {
		parsedU, _ := url.Parse(prep.URL)
		q := parsedU.Query()
		for k, vals := range q {
			for i, val := range vals {
				rep, rerr := resolvePlaceholders(val)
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

	dispatchBody := prep.BodyRaw
	if dispatchBody != "" {
		var rerr error
		dispatchBody, rerr = resolvePlaceholders(dispatchBody)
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
	for k, val := range prep.Headers {
		resolvedVal, rerr := resolvePlaceholders(val)
		if rerr != nil {
			return nil, rerr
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

	client := r.newSafeHTTPClient(conn.AllowedHosts)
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
		return nil, fmt.Errorf("read connector HTTP response: %w", err)
	}
	truncated := len(rawResp) > connectorHTTPMaxRespBytes
	if truncated {
		rawResp = rawResp[:connectorHTTPMaxRespBytes]
	}

	contentType := strings.TrimSpace(resp.Header.Get("Content-Type"))
	intercepted := make(map[string]string)

	var bodyOut any
	trimmedResp := bytes.TrimSpace(rawResp)
	isJSON := strings.Contains(strings.ToLower(contentType), "json") ||
		(len(trimmedResp) > 0 && (trimmedResp[0] == '{' || trimmedResp[0] == '['))

	if isJSON && len(trimmedResp) > 0 {
		var parsed any
		if uerr := json.Unmarshal(trimmedResp, &parsed); uerr == nil {
			sanitized := interceptAndScrubJSON(v, conn, parsed, "", intercepted, injectedSecrets)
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
	if truncated {
		res["truncated"] = true
	}
	return res, nil
}

func (r *ConnectorRuntime) newSafeHTTPClient(allowedHosts []string) *http.Client {
	allowLoopback := r != nil && r.allowLoopbackForTest
	dialer := &net.Dialer{
		Timeout:   10 * time.Second,
		KeepAlive: 30 * time.Second,
	}
	tr := &http.Transport{
		Proxy: nil, // Never leak SSRF-checked requests through an unintended local proxy
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			host, port, err := net.SplitHostPort(addr)
			if err != nil {
				return nil, fmt.Errorf("%w: invalid dial address %q", ErrSSRFBlocked, addr)
			}
			ips, err := net.DefaultResolver.LookupIPAddr(ctx, host)
			if err != nil {
				return nil, err
			}
			if len(ips) == 0 {
				return nil, fmt.Errorf("%w: host %q resolved to no IPs", ErrSSRFBlocked, host)
			}
			var chosen net.IP
			for _, ipAddr := range ips {
				if !allowLoopback && isDisallowedIP(ipAddr.IP) {
					return nil, fmt.Errorf("%w: resolved IP %s for %q is private/loopback/link-local", ErrSSRFBlocked, ipAddr.IP.String(), host)
				}
				if chosen == nil {
					chosen = ipAddr.IP
				}
			}
			return dialer.DialContext(ctx, network, net.JoinHostPort(chosen.String(), port))
		},
		TLSHandshakeTimeout:   10 * time.Second,
		ResponseHeaderTimeout: 20 * time.Second,
	}

	return &http.Client{
		Transport: tr,
		Timeout:   connectorHTTPTimeout,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= connectorHTTPMaxRedirects {
				return fmt.Errorf("%w: exceeded %d redirects", ErrSSRFBlocked, connectorHTTPMaxRedirects)
			}
			if _, err := validateSafeURL(req.URL.String(), allowLoopback); err != nil {
				return fmt.Errorf("redirect blocked: %w", err)
			}
			if len(allowedHosts) > 0 && !config.HostMatchesAllowed(req.URL.Host, allowedHosts) {
				return fmt.Errorf("redirect blocked: %w: %q not in allowedHosts", ErrHostNotAllowed, req.URL.Host)
			}
			// Strip sensitive headers if host changed across redirect
			if len(via) > 0 && !strings.EqualFold(via[len(via)-1].URL.Host, req.URL.Host) {
				req.Header.Del("Authorization")
				req.Header.Del("X-API-Key")
				req.Header.Del("Cookie")
			}
			return nil
		},
	}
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
	h := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(host), "."))
	if h == "" {
		return fmt.Errorf("%w: empty hostname", ErrSSRFBlocked)
	}
	if !allowLoopback {
		if h == "localhost" || strings.HasSuffix(h, ".localhost") ||
			strings.HasSuffix(h, ".local") || strings.HasSuffix(h, ".internal") ||
			h == "metadata.google.internal" || h == "metadata" {
			return fmt.Errorf("%w: local/internal hostname %q is forbidden", ErrSSRFBlocked, host)
		}
	}
	if ip := net.ParseIP(h); ip != nil {
		if !allowLoopback && isDisallowedIP(ip) {
			return fmt.Errorf("%w: IP %s is loopback, private, link-local, or non-routable", ErrSSRFBlocked, ip.String())
		}
	}
	return nil
}

var (
	_, cgnatNet, _     = net.ParseCIDR("100.64.0.0/10")
	_, benchmarkNet, _ = net.ParseCIDR("198.18.0.0/15")
	_, ietfNet, _      = net.ParseCIDR("192.0.0.0/24")
)

func isDisallowedIP(ip net.IP) bool {
	if ip == nil {
		return true
	}
	if ip4 := ip.To4(); ip4 != nil {
		ip = ip4
		if ip4[0] == 0 || ip4[0] == 127 || ip4[0] == 255 {
			return true
		}
		if cgnatNet.Contains(ip4) || benchmarkNet.Contains(ip4) || ietfNet.Contains(ip4) {
			return true
		}
	}
	if ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() ||
		ip.IsLinkLocalMulticast() || ip.IsUnspecified() || ip.IsMulticast() || !ip.IsGlobalUnicast() {
		return true
	}
	return false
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

func validateScopedPlaceholders(text string, conn config.ConnectorConfig) error {
	if !strings.Contains(text, "{{vault://") {
		return nil
	}
	matches := reVaultPlaceholder.FindAllStringSubmatch(text, -1)
	for _, m := range matches {
		if len(m) != 2 {
			continue
		}
		ref := m[1]
		if vault.IsEphemeralVaultRef(ref) {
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
	return nil
}

func interceptAndScrubJSON(
	v *vault.Vault,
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
			out[k] = interceptAndScrubJSON(v, conn, val, nextPath, intercepted, extraSecrets)
		}
		return out
	case []any:
		out := make([]any, len(cur))
		for i, item := range cur {
			nextPath := fmt.Sprintf("[%d]", i)
			if dotPath != "" {
				nextPath = fmt.Sprintf("%s[%d]", dotPath, i)
			}
			out[i] = interceptAndScrubJSON(v, conn, item, nextPath, intercepted, extraSecrets)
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
	case "token_type", "tokentype", "password_set", "has_password", "token_expires_at", "token_expiry", "secret_ref", "secretref", "auth_type", "authtype", "turnstile_token_required":
		return false
	}
	switch k {
	case "password", "root_password", "rootpassword", "initial_password", "ssh_password", "passwd",
		"secret", "client_secret", "clientsecret", "api_secret", "apisecret",
		"private_key", "privatekey", "ssh_key", "sshkey", "ssh_private_key",
		"token", "access_token", "accesstoken", "refresh_token", "refreshtoken", "auth_token", "authtoken",
		"api_key", "apikey", "passphrase":
		return true
	}
	return strings.Contains(trimmed, "-----BEGIN ") && strings.Contains(trimmed, "PRIVATE KEY-----")
}

var reBracketIndex = regexp.MustCompile(`\[\d+\]`)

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
