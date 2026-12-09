package subscription

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net"
	"net/http"
	"net/textproto"
	"net/url"

	"strings"
	"time"

	"routehelm/internal/lazyre"
	"routehelm/internal/netsec"
	"routehelm/internal/store"
	"routehelm/internal/vault"
)

const defaultCloudflareAPIBase = "https://api.cloudflare.com/client/v4"

var reCFSubWorkerName = lazyre.Regexp{Pattern: `^[a-z0-9][a-z0-9-]{0,62}$`}

// CloudflarePublishDeps supplies optional Cloudflare connector resolution and test API overrides.
type CloudflarePublishDeps struct {
	// APIBaseURL overrides the Cloudflare API base (used by httptest.NewServer unit tests).
	APIBaseURL string
	// ResolveConnector maps a connector ID (e.g. "cloudflare" or "cloudflare-2") to its Vault secretRef,
	// optional base URL override, and optional cached account ID hint.
	ResolveConnector func(ctx context.Context, connectorID string) (secretRef string, apiBase string, accountIDHint string, err error)
	// VerifyRetryDelays overrides custom-domain post-bind verification retry backoff (used by unit tests).
	VerifyRetryDelays []time.Duration
}

func (m *Manager) SetCloudflareDeps(deps CloudflarePublishDeps) {
	if m == nil {
		return
	}
	m.cfDeps = deps
}

func ValidateCloudflareWorkerName(raw string) (string, error) {
	name := strings.ToLower(strings.TrimSpace(raw))
	if name == "" {
		name = DefaultCloudflareWorkerName
	}
	if !reCFSubWorkerName.MatchString(name) {
		return "", fmt.Errorf("%w: cloudflareWorkerName %q must match ^[a-z0-9][a-z0-9-]{0,62}$", ErrInvalidInput, raw)
	}
	return name, nil
}

func ValidateCloudflareCustomDomain(raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", nil
	}
	if !strings.Contains(trimmed, "://") {
		trimmed = "https://" + trimmed
	}
	normalized, err := ValidatePublicBaseURL(trimmed)
	if err != nil {
		return "", fmt.Errorf("%w: invalid cloudflareCustomDomain: %v", ErrInvalidInput, err)
	}
	u, err := url.Parse(normalized)
	if err != nil {
		return "", fmt.Errorf("%w: invalid cloudflareCustomDomain", ErrInvalidInput)
	}
	if u.Path != "" && u.Path != "/" {
		return "", fmt.Errorf("%w: cloudflareCustomDomain must be a domain root without path", ErrInvalidInput)
	}
	return normalized, nil
}

func buildMaskedCloudflareURL(baseURL string) string {
	base := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if base == "" {
		return ""
	}
	return base + "/s/****"
}

func (m *Manager) resolveCloudflareAPIAuth(ctx context.Context, connectorID string) (apiBase, cfToken, accountIDHint string, err error) {
	if m.vault == nil {
		return "", "", "", errors.New("vault unavailable")
	}
	cleanConnID := strings.TrimSpace(connectorID)
	if cleanConnID == "" {
		cleanConnID = DefaultCloudflareConnectorID
	}
	secretRef := "vault://connector/" + cleanConnID
	if m.cfDeps.ResolveConnector != nil {
		ref, base, hint, rerr := m.cfDeps.ResolveConnector(ctx, cleanConnID)
		if rerr != nil {
			return "", "", "", rerr
		}
		if strings.TrimSpace(ref) != "" {
			secretRef = strings.TrimSpace(ref)
		}
		if strings.TrimSpace(base) != "" {
			apiBase = strings.TrimSpace(base)
		}
		accountIDHint = strings.TrimSpace(hint)
	}
	if strings.TrimSpace(m.cfDeps.APIBaseURL) != "" {
		apiBase = strings.TrimSpace(m.cfDeps.APIBaseURL)
	}
	if apiBase == "" {
		apiBase = defaultCloudflareAPIBase
	}
	apiBase = strings.TrimRight(apiBase, "/")

	if !vault.IsValidVaultRef(secretRef) || !vault.HasScopePrefix(secretRef, vault.ScopeConnector, vault.ScopeAPI, vault.ScopeProbe) {
		return "", "", "", fmt.Errorf("%w: cloudflare connector secretRef %q has disallowed scope", ErrInvalidInput, secretRef)
	}
	payload, meta, verr := m.vault.Resolve(ctx, secretRef)
	if verr != nil {
		return "", "", "", fmt.Errorf("resolve Cloudflare connector token (%s): %w", secretRef, verr)
	}
	if meta.Kind == vault.KindPublishToken || meta.Kind == vault.KindNodeSecret || meta.Kind == vault.KindSubscriptionURL {
		return "", "", "", fmt.Errorf("%w: cloudflare connector secretRef %q has unexpected kind %q", ErrInvalidInput, secretRef, meta.Kind)
	}
	cfToken = strings.TrimSpace(payload.Secret)
	if cfToken == "" {
		return "", "", "", fmt.Errorf("%w: Cloudflare API token in %s is empty", ErrInvalidInput, secretRef)
	}
	if _, uerr := netsec.ValidatePublicURL(apiBase, allowLoopbackHTTP()); uerr != nil {
		return "", "", "", fmt.Errorf("Cloudflare API URL blocked: %w", uerr)
	}
	return apiBase, cfToken, accountIDHint, nil
}

func (m *Manager) cfAPIRequest(ctx context.Context, client *http.Client, method, endpoint, bearerToken, contentType string, body []byte) ([]byte, int, error) {
	var rdr io.Reader
	if len(body) > 0 {
		rdr = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, endpoint, rdr)
	if err != nil {
		return nil, 0, err
	}
	req.Header.Set("Authorization", "Bearer "+bearerToken)
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, 0, errors.New(m.scrubWithExtras(err.Error(), []string{bearerToken}))
	}
	defer resp.Body.Close()
	respBytes, _ := io.ReadAll(io.LimitReader(resp.Body, 512*1024))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		snippet := strings.TrimSpace(string(respBytes))
		if len(snippet) > 300 {
			snippet = snippet[:300]
		}
		snippet = m.scrubWithExtras(snippet, []string{bearerToken})
		return respBytes, resp.StatusCode, fmt.Errorf("Cloudflare API HTTP %d: %s", resp.StatusCode, snippet)
	}
	return respBytes, resp.StatusCode, nil
}

func (m *Manager) discoverCloudflareAccountID(ctx context.Context, client *http.Client, apiBase, cfToken, accountIDHint string) (string, error) {
	acctURL := fmt.Sprintf("%s/accounts?per_page=5", apiBase)
	raw, _, err := m.cfAPIRequest(ctx, client, http.MethodGet, acctURL, cfToken, "", nil)
	if err == nil {
		var parsed struct {
			Success bool `json:"success"`
			Result  []struct {
				ID string `json:"id"`
			} `json:"result"`
		}
		if json.Unmarshal(raw, &parsed) == nil {
			for _, acct := range parsed.Result {
				if id := strings.TrimSpace(acct.ID); id != "" {
					return id, nil
				}
			}
		}
	}
	if hint := strings.TrimSpace(accountIDHint); hint != "" {
		return hint, nil
	}
	if err != nil {
		return "", fmt.Errorf("discover Cloudflare account_id failed: %w", err)
	}
	return "", fmt.Errorf("%w: no Cloudflare account returned for API token", ErrInvalidInput)
}

func buildCloudflareSubWorkerScript(token string, singboxJSON, clashYAML, uriList []byte, userInfoHeader, fileSlug string) string {
	tokSum := sha256.Sum256([]byte(token))
	expectedHash := hex.EncodeToString(tokSum[:])

	sbLit, _ := json.Marshal(string(singboxJSON))
	clashLit, _ := json.Marshal(string(clashYAML))
	uriLit, _ := json.Marshal(string(uriList))
	uiLit, _ := json.Marshal(strings.TrimSpace(userInfoHeader))
	slugLit, _ := json.Marshal(firstNonEmpty(fileSlug, "subscription"))
	hashLit, _ := json.Marshal(expectedHash)

	return fmt.Sprintf(`// Managed by RouteHelm — UA-Adaptive Single-Link Subscription Worker
const EXPECTED_TOKEN_HASH = %s;
const PAYLOAD_SINGBOX = %s;
const PAYLOAD_CLASH = %s;
const PAYLOAD_URI = %s;
const SUBSCRIPTION_USERINFO = %s;
const FILE_SLUG = %s;

async function sha256Hex(input) {
  const data = new TextEncoder().encode(input);
  const digest = await crypto.subtle.digest("SHA-256", data);
  return Array.from(new Uint8Array(digest))
    .map((b) => b.toString(16).padStart(2, "0"))
    .join("");
}

function timingSafeEqualHex(a, b) {
  if (a.length !== b.length) return false;
  let diff = 0;
  for (let i = 0; i < a.length; i++) {
    diff |= a.charCodeAt(i) ^ b.charCodeAt(i);
  }
  return diff === 0;
}

function selectFormat(url, ua) {
  const q = (url.searchParams.get("format") || "").trim().toLowerCase();
  if (q === "clash" || q === "mihomo" || q === "yaml") return "clash";
  if (q === "singbox" || q === "sing-box" || q === "json") return "singbox";
  if (q === "uri" || q === "base64" || q === "v2ray" || q === "shadowrocket") return "uri";
  if (/clash|mihomo|verge|stash|flclash|metacubex|sparkle|nyanpasu/i.test(ua)) return "clash";
  if (/sing-?box|\bsfa\b|\bsfi\b|\bsfm\b|\bsfw\b|\bsfl\b|gui\.for\.singbox/i.test(ua)) return "singbox";
  if (/shadowrocket|v2rayn|v2rayng|streisand/i.test(ua)) return "uri";
  return "uri";
}

export default {
  async fetch(request) {
    const baseHeaders = {
      "Cache-Control": "no-store",
      "X-Robots-Tag": "noindex, nofollow",
    };
    if (request.method !== "GET" && request.method !== "HEAD") {
      return new Response("Not Found", { status: 404, headers: baseHeaders });
    }
    const url = new URL(request.url);
    if (!url.pathname.startsWith("/s/")) {
      return new Response("Not Found", { status: 404, headers: baseHeaders });
    }
    const rawToken = url.pathname.slice(3).replace(/\/+$/, "");
    if (!rawToken || rawToken.includes("/")) {
      return new Response("Not Found", { status: 404, headers: baseHeaders });
    }
    const gotHash = await sha256Hex(rawToken);
    if (!timingSafeEqualHex(gotHash, EXPECTED_TOKEN_HASH)) {
      return new Response("Not Found", { status: 404, headers: baseHeaders });
    }

    const ua = request.headers.get("User-Agent") || "";
    const fmt = selectFormat(url, ua);
    const headers = new Headers(baseHeaders);
    let body = "";

    if (fmt === "clash") {
      body = PAYLOAD_CLASH;
      headers.set("Content-Type", "text/yaml; charset=utf-8");
      headers.set("profile-update-interval", "24");
      headers.set("Content-Disposition", "attachment; filename=\"" + FILE_SLUG + ".yaml\"");
      if (SUBSCRIPTION_USERINFO) {
        headers.set("Subscription-Userinfo", SUBSCRIPTION_USERINFO);
      }
    } else if (fmt === "singbox") {
      body = PAYLOAD_SINGBOX;
      headers.set("Content-Type", "application/json; charset=utf-8");
      headers.set("profile-update-interval", "24");
      if (SUBSCRIPTION_USERINFO) {
        headers.set("Subscription-Userinfo", SUBSCRIPTION_USERINFO);
      }
    } else {
      body = PAYLOAD_URI;
      headers.set("Content-Type", "text/plain; charset=utf-8");
      headers.set("profile-update-interval", "24");
      if (SUBSCRIPTION_USERINFO) {
        headers.set("Subscription-Userinfo", SUBSCRIPTION_USERINFO);
      }
    }

    if (request.method === "HEAD") {
      return new Response(null, { status: 200, headers });
    }
    return new Response(body, { status: 200, headers });
  },
};
`, string(hashLit), string(sbLit), string(clashLit), string(uriLit), string(uiLit), string(slugLit))
}

func (m *Manager) uploadCloudflareSubWorker(ctx context.Context, client *http.Client, apiBase, accountID, cfToken, workerName, script string) error {
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)

	metaJSON, _ := json.Marshal(map[string]any{
		"main_module":        "worker.mjs",
		"compatibility_date": "2025-02-01",
	})
	metaHdr := make(textproto.MIMEHeader)
	metaHdr.Set("Content-Disposition", `form-data; name="metadata"`)
	metaHdr.Set("Content-Type", "application/json")
	partMeta, err := mw.CreatePart(metaHdr)
	if err != nil {
		return err
	}
	_, _ = partMeta.Write(metaJSON)

	scriptHdr := make(textproto.MIMEHeader)
	scriptHdr.Set("Content-Disposition", `form-data; name="worker.mjs"; filename="worker.mjs"`)
	scriptHdr.Set("Content-Type", "application/javascript+module")
	partScript, err := mw.CreatePart(scriptHdr)
	if err != nil {
		return err
	}
	_, _ = io.WriteString(partScript, script)
	if err := mw.Close(); err != nil {
		return err
	}

	uploadURL := fmt.Sprintf("%s/accounts/%s/workers/scripts/%s", apiBase, url.PathEscape(accountID), url.PathEscape(workerName))
	_, _, err = m.cfAPIRequest(ctx, client, http.MethodPut, uploadURL, cfToken, mw.FormDataContentType(), body.Bytes())
	if err != nil {
		return fmt.Errorf("upload Cloudflare Worker %q failed: %w", workerName, err)
	}
	return nil
}

func (m *Manager) resolveCloudflareZoneForHost(ctx context.Context, client *http.Client, apiBase, cfToken, hostname string) (zoneID, zoneName string, err error) {
	cleanHost := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(hostname), "."))
	if cleanHost == "" {
		return "", "", fmt.Errorf("%w: empty Cloudflare custom domain hostname", ErrInvalidInput)
	}

	type cfZone struct {
		ID     string `json:"id"`
		Name   string `json:"name"`
		Status string `json:"status"`
	}
	pickLongestMatch := func(zones []cfZone) (string, string) {
		var bestID, bestName string
		for _, z := range zones {
			zid := strings.TrimSpace(z.ID)
			zname := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(z.Name), "."))
			if zid == "" || zname == "" {
				continue
			}
			if z.Status != "" && !strings.EqualFold(strings.TrimSpace(z.Status), "active") {
				continue
			}
			if cleanHost == zname || strings.HasSuffix(cleanHost, "."+zname) {
				if len(zname) > len(bestName) {
					bestID = zid
					bestName = zname
				}
			}
		}
		return bestID, bestName
	}

	var lastErr error
	zonesURL := fmt.Sprintf("%s/zones?per_page=50&status=active", apiBase)
	raw, _, reqErr := m.cfAPIRequest(ctx, client, http.MethodGet, zonesURL, cfToken, "", nil)
	if reqErr == nil {
		var parsed struct {
			Success bool     `json:"success"`
			Result  []cfZone `json:"result"`
		}
		if json.Unmarshal(raw, &parsed) == nil {
			if zid, zname := pickLongestMatch(parsed.Result); zid != "" {
				return zid, zname, nil
			}
		}
	} else {
		lastErr = reqErr
	}

	// Fallback: walk candidate parent domain suffixes (handles >50 zones or zone-scoped tokens).
	labels := strings.Split(cleanHost, ".")
	for i := 0; i <= len(labels)-2; i++ {
		cand := strings.Join(labels[i:], ".")
		qURL := fmt.Sprintf("%s/zones?name=%s&status=active", apiBase, url.QueryEscape(cand))
		qRaw, _, qErr := m.cfAPIRequest(ctx, client, http.MethodGet, qURL, cfToken, "", nil)
		if qErr != nil {
			lastErr = qErr
			continue
		}
		var parsed struct {
			Success bool     `json:"success"`
			Result  []cfZone `json:"result"`
		}
		if json.Unmarshal(qRaw, &parsed) == nil {
			if zid, zname := pickLongestMatch(parsed.Result); zid != "" {
				return zid, zname, nil
			}
		}
	}

	if lastErr != nil {
		return "", "", fmt.Errorf("resolve Cloudflare zone for custom domain %q failed (ensure API token has Zone:Read + DNS:Edit + Workers Routes:Edit permissions): %w", cleanHost, lastErr)
	}
	return "", "", fmt.Errorf("%w: Cloudflare custom domain %q cannot be bound: no active Cloudflare zone matches %q in this account", ErrInvalidInput, cleanHost, cleanHost)
}

func (m *Manager) bindCloudflareWorkerCustomDomain(ctx context.Context, client *http.Client, apiBase, accountID, cfToken, workerName, customDomain string) error {
	u, err := url.Parse(strings.TrimSpace(customDomain))
	if err != nil || strings.TrimSpace(u.Hostname()) == "" {
		return fmt.Errorf("%w: invalid cloudflareCustomDomain %q", ErrInvalidInput, customDomain)
	}
	hostname := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(u.Hostname()), "."))
	if allowLoopbackHTTP() {
		if hostname == "localhost" {
			return nil
		}
		if ip := net.ParseIP(hostname); ip != nil && ip.IsLoopback() {
			return nil
		}
	}

	zoneID, zoneName, zerr := m.resolveCloudflareZoneForHost(ctx, client, apiBase, cfToken, hostname)
	if zerr != nil {
		return zerr
	}

	putPayload, _ := json.Marshal(map[string]any{
		"environment": "production",
		"hostname":    hostname,
		"service":     workerName,
		"zone_id":     zoneID,
	})
	bindURL := fmt.Sprintf("%s/accounts/%s/workers/domains", apiBase, url.PathEscape(accountID))
	raw, _, berr := m.cfAPIRequest(ctx, client, http.MethodPut, bindURL, cfToken, "application/json", putPayload)
	if berr != nil {
		return fmt.Errorf("bind Cloudflare Workers custom domain %q (zone %s) to worker %q failed (ensure API token has Workers Scripts:Edit, Workers Routes:Edit, Zone:Read, DNS:Edit): %w", hostname, zoneName, workerName, berr)
	}
	var parsed struct {
		Success bool `json:"success"`
		Errors  []struct {
			Code    int    `json:"code"`
			Message string `json:"message"`
		} `json:"errors"`
	}
	if len(raw) > 0 && json.Unmarshal(raw, &parsed) == nil && !parsed.Success {
		msg := "unknown Cloudflare API error"
		if len(parsed.Errors) > 0 && strings.TrimSpace(parsed.Errors[0].Message) != "" {
			msg = fmt.Sprintf("[%d] %s", parsed.Errors[0].Code, strings.TrimSpace(parsed.Errors[0].Message))
		}
		return fmt.Errorf("bind Cloudflare Workers custom domain %q to worker %q rejected: %s", hostname, workerName, m.scrubWithExtras(msg, []string{cfToken}))
	}
	return nil
}

func (m *Manager) enableAndDiscoverCloudflareWorkerURL(ctx context.Context, client *http.Client, apiBase, accountID, cfToken, workerName, customDomain, fallbackBase string) (string, error) {
	subEnableURL := fmt.Sprintf("%s/accounts/%s/workers/scripts/%s/subdomain", apiBase, url.PathEscape(accountID), url.PathEscape(workerName))
	_, _, _ = m.cfAPIRequest(ctx, client, http.MethodPost, subEnableURL, cfToken, "application/json", []byte(`{"enabled":true}`))

	if customDomain != "" {
		if err := m.bindCloudflareWorkerCustomDomain(ctx, client, apiBase, accountID, cfToken, workerName, customDomain); err != nil {
			return "", err
		}
		return customDomain, nil
	}

	subInfoURL := fmt.Sprintf("%s/accounts/%s/workers/subdomain", apiBase, url.PathEscape(accountID))
	raw, _, serr := m.cfAPIRequest(ctx, client, http.MethodGet, subInfoURL, cfToken, "", nil)
	if serr == nil {
		var parsed struct {
			Result struct {
				Subdomain string `json:"subdomain"`
				WorkerURL string `json:"workerUrl"`
			} `json:"result"`
		}
		if json.Unmarshal(raw, &parsed) == nil {
			if wu := strings.TrimRight(strings.TrimSpace(parsed.Result.WorkerURL), "/"); wu != "" {
				return wu, nil
			}
			if sub := strings.TrimSpace(parsed.Result.Subdomain); sub != "" {
				return fmt.Sprintf("https://%s.%s.workers.dev", workerName, sub), nil
			}
		}
	}
	if fb := strings.TrimRight(strings.TrimSpace(fallbackBase), "/"); fb != "" {
		return fb, nil
	}
	if serr != nil {
		return "", fmt.Errorf("discover Cloudflare workers.dev subdomain failed: %w", serr)
	}
	return "", fmt.Errorf("%w: Cloudflare workers.dev subdomain not configured; set a custom domain or enable workers.dev", ErrInvalidInput)
}

func (m *Manager) verifyCloudflareOriginURL(ctx context.Context, subscribeURL, expectedSHA256, token string, retryDelays []time.Duration) (status, message string, err error) {
	allowLoop := allowLoopbackHTTP()
	if _, verr := netsec.ValidatePublicURL(subscribeURL, allowLoop); verr != nil {
		return "failed", "origin URL failed SSRF validation", verr
	}
	client := netsec.NewSafeHTTPClient(20*time.Second, allowLoop, nil, nil)
	if allowLoop && m.httpClient != nil {
		client = m.httpClient
	}

	attemptVerify := func() (st, msg string, aerr error, retryable bool) {
		req, rerr := http.NewRequestWithContext(ctx, http.MethodGet, subscribeURL, nil)
		if rerr != nil {
			return "failed", "build Cloudflare verify request failed", rerr, false
		}
		req.Header.Set("User-Agent", "sing-box/1.14.0")
		req.Header.Set("Cache-Control", "no-cache")
		resp, derr := client.Do(req)
		if derr != nil {
			cleanMsg := m.scrubWithExtras(derr.Error(), []string{token, subscribeURL})
			return "failed", "Cloudflare Worker fetch failed: " + cleanMsg, fmt.Errorf("%w: %s", ErrPublishVerifyFailed, cleanMsg), ctx.Err() == nil
		}
		defer resp.Body.Close()

		body, rdErr := io.ReadAll(io.LimitReader(resp.Body, 16<<20))
		if rdErr != nil {
			return "failed", "Cloudflare Worker read body failed", fmt.Errorf("%w: %v", ErrPublishVerifyFailed, rdErr), ctx.Err() == nil
		}
		if resp.StatusCode != http.StatusOK {
			msg := fmt.Sprintf("Cloudflare Worker returned HTTP %d (expected 200 OK)", resp.StatusCode)
			canRetry := resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode >= 500
			return "failed", msg, fmt.Errorf("%w: %s", ErrPublishVerifyFailed, msg), canRetry
		}
		sum := sha256.Sum256(body)
		gotSHA := hex.EncodeToString(sum[:])
		if !strings.EqualFold(gotSHA, expectedSHA256) {
			msg := fmt.Sprintf("Cloudflare Worker SHA-256 mismatch (got %s, want %s)", gotSHA[:12], expectedSHA256[:12])
			return "failed", msg, fmt.Errorf("%w: %s", ErrPublishVerifyFailed, msg), false
		}
		return "verified", fmt.Sprintf("Cloudflare Worker HTTP 200 OK · SHA-256 matched (%s)", gotSHA[:12]), nil, false
	}

	st, msg, aerr, retryable := attemptVerify()
	if aerr == nil || !retryable || len(retryDelays) == 0 {
		return st, msg, aerr
	}
	for _, wait := range retryDelays {
		if wait > 0 {
			timer := time.NewTimer(wait)
			select {
			case <-ctx.Done():
				timer.Stop()
				return st, msg, aerr
			case <-timer.C:
			}
		}
		st, msg, aerr, retryable = attemptVerify()
		if aerr == nil || !retryable {
			return st, msg, aerr
		}
	}
	return st, msg, aerr
}

func (m *Manager) deleteCloudflareSubWorker(ctx context.Context, connectorID, workerName string) error {
	cleanWorker, err := ValidateCloudflareWorkerName(workerName)
	if err != nil {
		return err
	}
	apiBase, cfToken, acctHint, err := m.resolveCloudflareAPIAuth(ctx, connectorID)
	if err != nil {
		return err
	}
	defer func() { cfToken = "" }()

	client := m.getHTTPClient(allowLoopbackHTTP())
	accountID, err := m.discoverCloudflareAccountID(ctx, client, apiBase, cfToken, acctHint)
	if err != nil {
		return err
	}
	delURL := fmt.Sprintf("%s/accounts/%s/workers/scripts/%s", apiBase, url.PathEscape(accountID), url.PathEscape(cleanWorker))
	_, statusCode, derr := m.cfAPIRequest(ctx, client, http.MethodDelete, delURL, cfToken, "", nil)
	if derr != nil && statusCode != http.StatusNotFound {
		return fmt.Errorf("delete Cloudflare Worker %q failed: %w", cleanWorker, derr)
	}
	return nil
}

func (m *Manager) publishCloudflareWorker(ctx context.Context, rec store.SubscriptionProfileRecord, profile SubscriptionProfile, action string) (PublishResult, error) {
	workerName, err := ValidateCloudflareWorkerName(profile.CloudflareWorkerName)
	if err != nil {
		return PublishResult{}, err
	}
	customDomain, err := ValidateCloudflareCustomDomain(profile.CloudflareCustomDomain)
	if err != nil {
		return PublishResult{}, err
	}
	connectorID := firstNonEmpty(profile.CloudflareConnectorID, DefaultCloudflareConnectorID)

	// 1. Compile & validate all 3 client formats (sing-box JSON validated via sing-box check, Clash YAML, Base64 URI list)
	sbArt, sbErr := m.compileProfileForFormat(ctx, profile, "singbox_mobile")
	defer func() {
		wipeSecrets(sbArt.ExtraSecrets)
		clear(sbArt.Content)
	}()
	if sbErr != nil || !sbArt.Preview.OK {
		errMsg := "sing-box compile pre-publish gates failed"
		if sbErr != nil {
			errMsg = sbErr.Error()
		} else {
			sbErr = fmt.Errorf("%w: %s", ErrInvalidInput, errMsg)
		}
		logRec, _ := m.store.InsertPublishLog(ctx, m.vault, store.PublishLogRecord{
			ProfileID: rec.ID,
			Action:    action,
			Status:    "failed",
			NodeCount: sbArt.Preview.NodeCount,
			ErrorText: errMsg,
		})
		rec.LastError = errMsg
		_, _ = m.store.UpsertSubscriptionProfile(ctx, m.vault, rec)
		return PublishResult{
			Profile: subProfileRecordToDTO(rec),
			Log:     publishLogRecordToDTO(logRec),
			Preview: &sbArt.Preview,
		}, sbErr
	}

	clashArt, clashErr := m.compileProfileForFormat(ctx, profile, "clash_mihomo")
	defer func() {
		wipeSecrets(clashArt.ExtraSecrets)
		clear(clashArt.Content)
	}()
	if clashErr != nil {
		errMsg := "clash_mihomo compile failed: " + clashErr.Error()
		logRec, _ := m.store.InsertPublishLog(ctx, m.vault, store.PublishLogRecord{
			ProfileID: rec.ID,
			Action:    action,
			Status:    "failed",
			NodeCount: sbArt.Preview.NodeCount,
			ErrorText: errMsg,
		})
		rec.LastError = errMsg
		_, _ = m.store.UpsertSubscriptionProfile(ctx, m.vault, rec)
		return PublishResult{
			Profile: subProfileRecordToDTO(rec),
			Log:     publishLogRecordToDTO(logRec),
			Preview: &sbArt.Preview,
		}, clashErr
	}

	uriArt, uriErr := m.compileProfileForFormat(ctx, profile, "uri_list")
	defer func() {
		wipeSecrets(uriArt.ExtraSecrets)
		clear(uriArt.Content)
	}()
	if uriErr != nil {
		errMsg := "uri_list compile failed: " + uriErr.Error()
		logRec, _ := m.store.InsertPublishLog(ctx, m.vault, store.PublishLogRecord{
			ProfileID: rec.ID,
			Action:    action,
			Status:    "failed",
			NodeCount: sbArt.Preview.NodeCount,
			ErrorText: errMsg,
		})
		rec.LastError = errMsg
		_, _ = m.store.UpsertSubscriptionProfile(ctx, m.vault, rec)
		return PublishResult{
			Profile: subProfileRecordToDTO(rec),
			Log:     publishLogRecordToDTO(logRec),
			Preview: &sbArt.Preview,
		}, uriErr
	}

	// 2. Compute optional Subscription-Userinfo header ONLY when assembled profile includes >=1 external subscription node
	allNodes, _ := m.listAllNodes(ctx)
	sources, _ := m.ListSources(ctx)
	selectedNodes, _, _ := filterNodes(allNodes, profile.NodeFilter)
	userInfoHeader := ComputeSubscriptionUserInfoHeader(profile.RemoteQuotaHeaderMode, selectedNodes, sources)

	// 3. Resolve Cloudflare API token from Vault (ZERO plaintext leaks)
	apiBase, cfToken, acctHint, authErr := m.resolveCloudflareAPIAuth(ctx, connectorID)
	if authErr != nil {
		cleanErr := m.scrubStr(authErr.Error())
		logRec, _ := m.store.InsertPublishLog(ctx, m.vault, store.PublishLogRecord{
			ProfileID: rec.ID,
			Action:    action,
			Status:    "failed",
			NodeCount: sbArt.Preview.NodeCount,
			SHA256:    sbArt.SHA256,
			ErrorText: cleanErr,
		})
		rec.LastError = cleanErr
		_, _ = m.store.UpsertSubscriptionProfile(ctx, m.vault, rec)
		return PublishResult{
			Profile: subProfileRecordToDTO(rec),
			Log:     publishLogRecordToDTO(logRec),
			Preview: &sbArt.Preview,
		}, authErr
	}
	defer func() { cfToken = "" }()

	// 4. Ensure 32-byte publish token in Vault
	var token string
	if rec.TokenSecretRef == "" {
		newTok, gerr := generatePublishToken()
		if gerr != nil {
			return PublishResult{}, gerr
		}
		meta, serr := m.vault.Store(ctx, vault.ScopeSub, "Publish Token: "+profile.Name, vault.KindPublishToken, vault.SecretPayload{
			Secret: newTok,
		})
		if serr != nil {
			return PublishResult{}, serr
		}
		rec.TokenSecretRef = meta.Ref
		token = newTok
	} else {
		if !vault.IsValidVaultRef(rec.TokenSecretRef) || !strings.HasPrefix(rec.TokenSecretRef, "vault://sub/") {
			return PublishResult{}, fmt.Errorf("%w: invalid publish tokenSecretRef scope", ErrInvalidInput)
		}
		p, meta, rerr := m.vault.Resolve(ctx, rec.TokenSecretRef)
		if rerr != nil {
			return PublishResult{}, fmt.Errorf("resolve publish token: %w", rerr)
		}
		if meta.Kind != "" && meta.Kind != vault.KindPublishToken {
			return PublishResult{}, fmt.Errorf("%w: tokenSecretRef is not a publish_token", ErrInvalidInput)
		}
		token = strings.TrimSpace(p.Secret)
		if !rePublishToken.MatchString(token) {
			return PublishResult{}, fmt.Errorf("%w: invalid publish token format", ErrInvalidInput)
		}
	}
	defer func() { token = "" }()

	// 5. Discover Cloudflare account_id & deploy self-contained UA-adaptive ES Module Worker
	client := m.getHTTPClient(allowLoopbackHTTP())
	accountID, acctErr := m.discoverCloudflareAccountID(ctx, client, apiBase, cfToken, acctHint)
	if acctErr != nil {
		cleanErr := m.scrubWithExtras(acctErr.Error(), []string{cfToken, token})
		logRec, _ := m.store.InsertPublishLog(ctx, m.vault, store.PublishLogRecord{
			ProfileID: rec.ID,
			Action:    action,
			Status:    "failed",
			NodeCount: sbArt.Preview.NodeCount,
			SHA256:    sbArt.SHA256,
			ErrorText: cleanErr,
		})
		rec.LastError = cleanErr
		_, _ = m.store.UpsertSubscriptionProfile(ctx, m.vault, rec)
		return PublishResult{
			Profile: subProfileRecordToDTO(rec),
			Log:     publishLogRecordToDTO(logRec),
			Preview: &sbArt.Preview,
		}, acctErr
	}

	uriBase64 := []byte(base64.StdEncoding.EncodeToString(uriArt.Content))
	script := buildCloudflareSubWorkerScript(token, sbArt.Content, clashArt.Content, uriBase64, userInfoHeader, profile.FileSlug)
	if upErr := m.uploadCloudflareSubWorker(ctx, client, apiBase, accountID, cfToken, workerName, script); upErr != nil {
		cleanErr := m.scrubWithExtras(upErr.Error(), []string{cfToken, token})
		logRec, _ := m.store.InsertPublishLog(ctx, m.vault, store.PublishLogRecord{
			ProfileID: rec.ID,
			Action:    action,
			Status:    "failed",
			NodeCount: sbArt.Preview.NodeCount,
			SHA256:    sbArt.SHA256,
			ErrorText: cleanErr,
		})
		rec.LastError = cleanErr
		_, _ = m.store.UpsertSubscriptionProfile(ctx, m.vault, rec)
		return PublishResult{
			Profile: subProfileRecordToDTO(rec),
			Log:     publishLogRecordToDTO(logRec),
			Preview: &sbArt.Preview,
		}, upErr
	}

	baseURL, urlErr := m.enableAndDiscoverCloudflareWorkerURL(ctx, client, apiBase, accountID, cfToken, workerName, customDomain, rec.PublicBaseURL)
	if urlErr != nil {
		cleanErr := m.scrubWithExtras(urlErr.Error(), []string{cfToken, token})
		logRec, _ := m.store.InsertPublishLog(ctx, m.vault, store.PublishLogRecord{
			ProfileID: rec.ID,
			Action:    action,
			Status:    "failed",
			NodeCount: sbArt.Preview.NodeCount,
			SHA256:    sbArt.SHA256,
			ErrorText: cleanErr,
		})
		rec.LastError = cleanErr
		_, _ = m.store.UpsertSubscriptionProfile(ctx, m.vault, rec)
		return PublishResult{
			Profile: subProfileRecordToDTO(rec),
			Log:     publishLogRecordToDTO(logRec),
			Preview: &sbArt.Preview,
		}, urlErr
	}

	// 6. Verify live Worker URL returns HTTP 200 + exact SHA-256 of sing-box JSON
	subscribeURL := strings.TrimRight(baseURL, "/") + "/s/" + token
	var verifyRetries []time.Duration
	if customDomain != "" {
		if m.cfDeps.VerifyRetryDelays != nil {
			verifyRetries = m.cfDeps.VerifyRetryDelays
		} else {
			verifyRetries = []time.Duration{2 * time.Second, 3 * time.Second, 5 * time.Second, 5 * time.Second}
		}
	}
	verifyStatus, verifyMsg, verifyErr := m.verifyCloudflareOriginURL(ctx, subscribeURL, sbArt.SHA256, token, verifyRetries)
	if verifyErr != nil {
		cleanErr := m.scrubWithExtras(verifyErr.Error(), []string{cfToken, token, subscribeURL})
		logRec, _ := m.store.InsertPublishLog(ctx, m.vault, store.PublishLogRecord{
			ProfileID:     rec.ID,
			Action:        action,
			Status:        "failed",
			NodeCount:     sbArt.Preview.NodeCount,
			SHA256:        sbArt.SHA256,
			VerifyStatus:  verifyStatus,
			VerifyMessage: verifyMsg,
			ErrorText:     cleanErr,
		})
		rec.LastError = verifyMsg
		_, _ = m.store.UpsertSubscriptionProfile(ctx, m.vault, rec)
		return PublishResult{
			Profile:       subProfileRecordToDTO(rec),
			Log:           publishLogRecordToDTO(logRec),
			Preview:       &sbArt.Preview,
			MaskedURL:     buildMaskedCloudflareURL(baseURL),
			RemotePath:    "cf-worker://" + workerName,
			VerifyStatus:  verifyStatus,
			VerifyMessage: verifyMsg,
		}, verifyErr
	}

	// 7. Persist version bump, resolved base URL, and audit publish log
	now := time.Now().UTC().Format(time.RFC3339Nano)
	rec.PublicBaseURL = strings.TrimRight(baseURL, "/")
	rec.CloudflareConnectorID = connectorID
	rec.CloudflareWorkerName = workerName
	rec.CloudflareCustomDomain = customDomain
	rec.PublishVersion++
	rec.LastPublishedAt = now
	rec.LastSHA256 = sbArt.SHA256
	rec.LastError = ""
	updatedRec, err := m.store.UpsertSubscriptionProfile(ctx, m.vault, rec)
	if err != nil {
		return PublishResult{}, err
	}
	logRec, _ := m.store.InsertPublishLog(ctx, m.vault, store.PublishLogRecord{
		ProfileID:     rec.ID,
		Action:        action,
		Status:        "succeeded",
		NodeCount:     sbArt.Preview.NodeCount,
		SHA256:        sbArt.SHA256,
		VerifyStatus:  verifyStatus,
		VerifyMessage: verifyMsg,
	})
	logDTO := publishLogRecordToDTO(logRec)
	m.emit("subscription:updated", map[string]any{"kind": "profile", "action": action, "id": rec.ID})
	m.emit("subscription:published", map[string]any{"profileId": rec.ID, "log": logDTO})
	return PublishResult{
		Profile:       subProfileRecordToDTO(updatedRec),
		Log:           logDTO,
		Preview:       &sbArt.Preview,
		MaskedURL:     buildMaskedCloudflareURL(baseURL),
		RemotePath:    "cf-worker://" + workerName,
		VerifyStatus:  verifyStatus,
		VerifyMessage: verifyMsg,
	}, nil
}
