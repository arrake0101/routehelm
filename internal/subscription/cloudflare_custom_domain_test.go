package subscription_test

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"gopkg.in/yaml.v3"

	"routehelm/internal/subscription"
	"routehelm/internal/vault"
)

// hostRewriteRoundTripper routes requests for targetHost to localServer while preserving
// the original r.Host header (so tests can exercise https://sub.example.com/... against httptest).
type hostRewriteRoundTripper struct {
	targetHost string
	localBase  *url.URL
	base       http.RoundTripper
}

func (rt *hostRewriteRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	clone := req.Clone(req.Context())
	if strings.EqualFold(clone.URL.Hostname(), rt.targetHost) {
		origHost := clone.URL.Hostname()
		clone.URL.Scheme = rt.localBase.Scheme
		clone.URL.Host = rt.localBase.Host
		clone.Host = origHost
	}
	return rt.base.RoundTrip(clone)
}

func extractCFWorkerJSConst(script, name string) string {
	re := regexp.MustCompile(`const ` + regexp.QuoteMeta(name) + ` = (".*?");`)
	m := re.FindStringSubmatch(script)
	if len(m) < 2 {
		return ""
	}
	var out string
	_ = json.Unmarshal([]byte(m[1]), &out)
	return out
}

func seedSelfHostedAnyTLSAndVLESSSiblings(t *testing.T, h *subHarness) {
	t.Helper()
	ctx := context.Background()

	type nodeSpec struct {
		node       subscription.ProxyNode
		secretJSON string
		makeStrict bool
	}

	specs := []nodeSpec{
		{
			node: subscription.ProxyNode{
				Name:       "HostDzire-SG AnyTLS",
				SourceType: "self_hosted",
				HostID:     "host-sg-1",
				Protocol:   "anytls",
				Server:     "198.51.100.10",
				Port:       443,
				Tier:       "proxy",
				Region:     "SG",
				IsPrimary:  true,
				ConfigJSON: `{"security":"reality","sni":"www.microsoft.com","pbk":"AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA","shortId":"a1b2c3d4"}`,
			},
			secretJSON: `{"password":"sg-anytls-pass"}`,
		},
		{
			node: subscription.ProxyNode{
				Name:       "HostDzire-SG VLESS",
				SourceType: "self_hosted",
				HostID:     "host-sg-1",
				Protocol:   "vless",
				Server:     "198.51.100.10",
				Port:       8443,
				Tier:       "proxy",
				Region:     "SG",
				IsPrimary:  false,
				ConfigJSON: `{"security":"reality","sni":"www.microsoft.com","flow":"xtls-rprx-vision","pbk":"AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA","shortId":"a1b2c3d4","fp":"chrome"}`,
			},
			secretJSON: `{"uuid":"11111111-2222-3333-4444-555555555555"}`,
		},
		{
			node: subscription.ProxyNode{
				Name:       "HKT-Strict AnyTLS",
				SourceType: "self_hosted",
				HostID:     "host-hk-1",
				Protocol:   "anytls",
				Server:     "198.51.100.20",
				Port:       443,
				Tier:       "quality",
				Region:     "HK",
				IsPrimary:  true,
				ConfigJSON: `{"security":"reality","sni":"www.apple.com","pbk":"BBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBB","shortId":"deadbeef"}`,
			},
			secretJSON: `{"password":"hk-anytls-pass"}`,
			makeStrict: true,
		},
		{
			node: subscription.ProxyNode{
				Name:       "HKT-Strict VLESS",
				SourceType: "self_hosted",
				HostID:     "host-hk-1",
				Protocol:   "vless",
				Server:     "198.51.100.20",
				Port:       8443,
				Tier:       "quality",
				Region:     "HK",
				IsPrimary:  false,
				ConfigJSON: `{"security":"reality","sni":"www.apple.com","flow":"xtls-rprx-vision","pbk":"BBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBB","shortId":"deadbeef","fp":"chrome"}`,
			},
			secretJSON: `{"uuid":"66666666-7777-8888-9999-aaaaaaaaaaaa"}`,
			makeStrict: true,
		},
		{
			node: subscription.ProxyNode{
				Name:       "US-Quality VLESS",
				SourceType: "self_hosted",
				HostID:     "host-us-1",
				Protocol:   "vless",
				Server:     "198.51.100.30",
				Port:       443,
				Tier:       "quality",
				Region:     "US",
				IsPrimary:  true,
				ConfigJSON: `{"security":"reality","sni":"www.cloudflare.com","flow":"xtls-rprx-vision","pbk":"CCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCC","shortId":"01020304","fp":"chrome"}`,
			},
			secretJSON: `{"uuid":"bbbbbbbb-cccc-dddd-eeee-ffffffffffff"}`,
		},
		{
			node: subscription.ProxyNode{
				Name:       "SG-Backup VLESS",
				SourceType: "self_hosted",
				HostID:     "host-sg-2",
				Protocol:   "vless",
				Server:     "198.51.100.40",
				Port:       443,
				Tier:       "proxy",
				Region:     "SG",
				IsPrimary:  true,
				ConfigJSON: `{"security":"reality","sni":"www.cloudflare.com","flow":"xtls-rprx-vision","pbk":"DDDDDDDDDDDDDDDDDDDDDDDDDDDDDDDDDDDDDDDDDDD","shortId":"05060708","fp":"chrome"}`,
			},
			secretJSON: `{"uuid":"12121212-3434-5656-7878-909090909090"}`,
		},
	}

	for _, sp := range specs {
		meta, err := h.v.Store(ctx, vault.ScopeNode, sp.node.Name, vault.KindNodeSecret, vault.SecretPayload{
			Secret: sp.secretJSON,
		})
		if err != nil {
			t.Fatalf("vault.Store %s: %v", sp.node.Name, err)
		}
		sp.node.SecretRef = meta.Ref
		saved, err := h.mgr.SaveNode(ctx, sp.node)
		if err != nil {
			t.Fatalf("SaveNode %s: %v", sp.node.Name, err)
		}
		if sp.makeStrict {
			if _, err := h.mgr.UpdateNodeTier(ctx, saved.ID, "strict", true); err != nil {
				t.Fatalf("UpdateNodeTier strict %s: %v", sp.node.Name, err)
			}
		}
	}
}

func TestCloudflareWorker_CustomDomainBind_VerifyRetry_AndURL(t *testing.T) {
	h := newSubHarness(t)
	ctx := context.Background()

	const (
		cfSecretToken = "cf_custom_domain_tok_secret_9876543210"
		cfAccountID   = "acct_cf_custom_01"
		workerSlug    = "routehelm-sub"
		customHost    = "sub.example.com"
	)

	if _, err := h.v.StoreWithRef(ctx, "vault://connector/cloudflare", "Cloudflare Token", vault.KindConnectorSecret, "", vault.SecretPayload{
		Secret: cfSecretToken,
	}); err != nil {
		t.Fatalf("StoreWithRef CF token: %v", err)
	}

	var (
		mu             sync.Mutex
		bindCalls      int
		gotBindPayload map[string]any
		edgeAttempts   int
		gotEdgeHost    string
		deployedScript string
		deployedHash   string
		deployedSB     string
		subdomainRead  int
	)

	cfSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/s/") {
			mu.Lock()
			edgeAttempts++
			attempt := edgeAttempts
			gotEdgeHost = r.Host
			tokHash := deployedHash
			payloadSB := deployedSB
			mu.Unlock()

			// Simulate brief DNS/TLS propagation 404 on attempt 1, then 200 OK on attempt 2.
			if attempt == 1 {
				http.NotFound(w, r)
				return
			}
			rawTok := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/s/"), "/")
			sum := sha256.Sum256([]byte(rawTok))
			if hex.EncodeToString(sum[:]) != tokHash {
				http.NotFound(w, r)
				return
			}
			w.Header().Set("Content-Type", "application/json; charset=utf-8")
			_, _ = io.WriteString(w, payloadSB)
			return
		}

		if r.Header.Get("Authorization") != "Bearer "+cfSecretToken {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"success":false,"errors":[{"message":"unauthorized"}]}`))
			return
		}

		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/client/v4/accounts":
			_, _ = fmt.Fprintf(w, `{"success":true,"result":[{"id":%q}]}`, cfAccountID)

		case r.Method == http.MethodPut && r.URL.Path == fmt.Sprintf("/client/v4/accounts/%s/workers/scripts/%s", cfAccountID, workerSlug):
			mr, err := r.MultipartReader()
			if err != nil {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			var scriptStr string
			for {
				p, err := mr.NextPart()
				if err == io.EOF {
					break
				}
				if err != nil {
					w.WriteHeader(http.StatusBadRequest)
					return
				}
				b, _ := io.ReadAll(p)
				if p.FormName() == "worker.mjs" {
					scriptStr = string(b)
				}
			}
			mu.Lock()
			deployedScript = scriptStr
			deployedHash = extractCFWorkerJSConst(scriptStr, "EXPECTED_TOKEN_HASH")
			deployedSB = extractCFWorkerJSConst(scriptStr, "PAYLOAD_SINGBOX")
			mu.Unlock()
			_, _ = w.Write([]byte(`{"success":true,"result":{"id":"ok"}}`))

		case r.Method == http.MethodPost && r.URL.Path == fmt.Sprintf("/client/v4/accounts/%s/workers/scripts/%s/subdomain", cfAccountID, workerSlug):
			_, _ = w.Write([]byte(`{"success":true,"result":{"enabled":true}}`))

		case r.Method == http.MethodGet && r.URL.Path == "/client/v4/zones":
			_, _ = w.Write([]byte(`{"success":true,"result":[
				{"id":"zone_other_02","name":"other.org","status":"active"},
				{"id":"zone_ex_01","name":"example.com","status":"active"}
			]}`))

		case r.Method == http.MethodPut && r.URL.Path == fmt.Sprintf("/client/v4/accounts/%s/workers/domains", cfAccountID):
			bodyBytes, _ := io.ReadAll(r.Body)
			var payload map[string]any
			_ = json.Unmarshal(bodyBytes, &payload)
			mu.Lock()
			bindCalls++
			gotBindPayload = payload
			mu.Unlock()
			_, _ = w.Write([]byte(`{"success":true,"result":{"id":"dom_bind_01","hostname":"sub.example.com"}}`))

		case r.Method == http.MethodGet && r.URL.Path == fmt.Sprintf("/client/v4/accounts/%s/workers/subdomain", cfAccountID):
			mu.Lock()
			subdomainRead++
			mu.Unlock()
			_, _ = w.Write([]byte(`{"success":true,"result":{"subdomain":"shouldnotbeused"}}`))

		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(cfSrv.Close)

	srvURL, err := url.Parse(cfSrv.URL)
	if err != nil {
		t.Fatalf("parse cfSrv URL: %v", err)
	}
	rewriteClient := &http.Client{
		Timeout: 10 * time.Second,
		Transport: &hostRewriteRoundTripper{
			targetHost: customHost,
			localBase:  srvURL,
			base:       http.DefaultTransport,
		},
	}
	h.mgr = subscription.NewManager(h.homeDir, h.st, h.v, h.sshMgr, rewriteClient, nil, nil)
	h.mgr.SetCloudflareDeps(subscription.CloudflarePublishDeps{
		APIBaseURL:        cfSrv.URL + "/client/v4",
		VerifyRetryDelays: []time.Duration{time.Millisecond, time.Millisecond},
	})

	seedSelfHostedAnyTLSAndVLESSSiblings(t, h)

	prof, err := h.mgr.SaveSubscriptionProfile(ctx, subscription.SubscriptionProfile{
		Name:                   "Custom Domain CF Sub",
		TargetFormat:           "singbox_mobile",
		PublishMode:            "cloudflare_worker",
		CloudflareConnectorID:  "cloudflare",
		CloudflareWorkerName:   workerSlug,
		CloudflareCustomDomain: customHost, // bare host without https://
		RoutingProfileID:       "rp_official_tiered",
		FileSlug:               "custom-sub",
		StrictGuard:            true,
		RegionAutoGroups:       true,
		NodeFilter: subscription.SubscriptionNodeFilter{
			SelectionMode:      "rule",
			PrimaryPerHostOnly: true,
		},
	})
	if err != nil {
		t.Fatalf("SaveSubscriptionProfile: %v", err)
	}
	if prof.CloudflareCustomDomain != "https://sub.example.com" {
		t.Fatalf("expected normalized CloudflareCustomDomain https://sub.example.com, got %q", prof.CloudflareCustomDomain)
	}
	if prof.PublicBaseURL != "https://sub.example.com" {
		t.Fatalf("expected SaveSubscriptionProfile to sync PublicBaseURL to custom domain, got %q", prof.PublicBaseURL)
	}

	pubRes, err := h.mgr.PublishSubscription(ctx, prof.ID)
	if err != nil {
		t.Fatalf("PublishSubscription custom domain: %v", err)
	}
	if pubRes.VerifyStatus != "verified" {
		t.Fatalf("expected verified, got %q (%s)", pubRes.VerifyStatus, pubRes.VerifyMessage)
	}
	if pubRes.MaskedURL != "https://sub.example.com/s/****" {
		t.Fatalf("expected MaskedURL https://sub.example.com/s/****, got %q", pubRes.MaskedURL)
	}
	if pubRes.Profile.PublicBaseURL != "https://sub.example.com" {
		t.Fatalf("expected persisted PublicBaseURL https://sub.example.com, got %q", pubRes.Profile.PublicBaseURL)
	}

	mu.Lock()
	if bindCalls != 1 {
		t.Fatalf("expected exactly 1 PUT /workers/domains call, got %d", bindCalls)
	}
	if gotBindPayload["hostname"] != customHost ||
		gotBindPayload["service"] != workerSlug ||
		gotBindPayload["zone_id"] != "zone_ex_01" ||
		gotBindPayload["environment"] != "production" {
		t.Fatalf("unexpected PUT /workers/domains payload: %+v", gotBindPayload)
	}
	if subdomainRead != 0 {
		t.Fatalf("expected workers.dev subdomain discovery to be skipped when custom domain is set, got %d calls", subdomainRead)
	}
	if edgeAttempts != 2 {
		t.Fatalf("expected 2 edge verify attempts (404 propagation retry -> 200), got %d", edgeAttempts)
	}
	if gotEdgeHost != customHost {
		t.Fatalf("expected edge verify Host %q, got %q", customHost, gotEdgeHost)
	}
	scriptCopy := deployedScript
	mu.Unlock()

	rev, err := h.mgr.RevealPublishURL(ctx, prof.ID)
	if err != nil {
		t.Fatalf("RevealPublishURL: %v", err)
	}
	if !strings.HasPrefix(rev.SubscribeURL, "https://sub.example.com/s/") {
		t.Fatalf("expected SubscribeURL to start with https://sub.example.com/s/, got %q", rev.SubscribeURL)
	}
	if strings.Contains(rev.SubscribeURL, "workers.dev") {
		t.Fatalf("SubscribeURL must NOT fall back to workers.dev: %q", rev.SubscribeURL)
	}

	rawTok := strings.TrimPrefix(rev.SubscribeURL, "https://sub.example.com/s/")
	pubJSON, _ := json.Marshal(pubRes)
	if strings.Contains(string(pubJSON), rawTok) || strings.Contains(string(pubJSON), cfSecretToken) {
		t.Fatalf("SECRET LEAK in PublishResult JSON")
	}
	if strings.Contains(scriptCopy, rawTok) || strings.Contains(scriptCopy, cfSecretToken) {
		t.Fatalf("SECRET LEAK in uploaded Worker script")
	}
}

func TestCloudflareWorker_CustomDomainBind_FailureNoSilentFallback(t *testing.T) {
	cases := []struct {
		name           string
		customDomain   string
		zonesResp      string
		bindStatus     int
		bindResp       string
		wantErrContain string
	}{
		{
			name:           "unmatched_zone_fails_cleanly",
			customDomain:   "sub.unmanaged.io",
			zonesResp:      `{"success":true,"result":[{"id":"zone_ex_01","name":"example.com","status":"active"}]}`,
			bindStatus:     http.StatusOK,
			bindResp:       `{"success":true}`,
			wantErrContain: "no active Cloudflare zone matches",
		},
		{
			name:           "bind_http_403_fails_cleanly",
			customDomain:   "sub.example.com",
			zonesResp:      `{"success":true,"result":[{"id":"zone_ex_01","name":"example.com","status":"active"}]}`,
			bindStatus:     http.StatusForbidden,
			bindResp:       `{"success":false,"errors":[{"code":10000,"message":"Authentication error"}]}`,
			wantErrContain: "bind Cloudflare Workers custom domain",
		},
		{
			name:           "bind_success_false_fails_cleanly",
			customDomain:   "sub.example.com",
			zonesResp:      `{"success":true,"result":[{"id":"zone_ex_01","name":"example.com","status":"active"}]}`,
			bindStatus:     http.StatusOK,
			bindResp:       `{"success":false,"errors":[{"code":100108,"message":"hostname already has externally managed DNS records"}]}`,
			wantErrContain: "externally managed DNS records",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h := newSubHarness(t)
			ctx := context.Background()

			const cfSecretToken = "cf_fail_tok_secret_1234567890"
			if _, err := h.v.StoreWithRef(ctx, "vault://connector/cloudflare", "CF Token", vault.KindConnectorSecret, "", vault.SecretPayload{
				Secret: cfSecretToken,
			}); err != nil {
				t.Fatalf("StoreWithRef: %v", err)
			}

			seedSelfHostedAnyTLSAndVLESSSiblings(t, h)

			var subdomainFetched bool
			cfSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch {
				case r.Method == http.MethodGet && r.URL.Path == "/client/v4/accounts":
					_, _ = w.Write([]byte(`{"success":true,"result":[{"id":"acct_fail_1"}]}`))
				case r.Method == http.MethodPut && r.URL.Path == "/client/v4/accounts/acct_fail_1/workers/scripts/routehelm-sub":
					_, _ = w.Write([]byte(`{"success":true,"result":{"id":"ok"}}`))
				case r.Method == http.MethodPost && r.URL.Path == "/client/v4/accounts/acct_fail_1/workers/scripts/routehelm-sub/subdomain":
					_, _ = w.Write([]byte(`{"success":true}`))
				case r.Method == http.MethodGet && r.URL.Path == "/client/v4/zones":
					_, _ = io.WriteString(w, tc.zonesResp)
				case r.Method == http.MethodPut && r.URL.Path == "/client/v4/accounts/acct_fail_1/workers/domains":
					w.WriteHeader(tc.bindStatus)
					_, _ = io.WriteString(w, tc.bindResp)
				case r.Method == http.MethodGet && r.URL.Path == "/client/v4/accounts/acct_fail_1/workers/subdomain":
					subdomainFetched = true
					_, _ = w.Write([]byte(`{"success":true,"result":{"subdomain":"fallbacksub"}}`))
				default:
					w.WriteHeader(http.StatusNotFound)
				}
			}))
			t.Cleanup(cfSrv.Close)

			h.mgr.SetCloudflareDeps(subscription.CloudflarePublishDeps{
				APIBaseURL: cfSrv.URL + "/client/v4",
			})

			prof, err := h.mgr.SaveSubscriptionProfile(ctx, subscription.SubscriptionProfile{
				Name:                   "Fail Custom Domain",
				TargetFormat:           "singbox_mobile",
				PublishMode:            "cloudflare_worker",
				CloudflareConnectorID:  "cloudflare",
				CloudflareWorkerName:   "routehelm-sub",
				CloudflareCustomDomain: tc.customDomain,
				NodeFilter: subscription.SubscriptionNodeFilter{
					SelectionMode:      "rule",
					PrimaryPerHostOnly: true,
				},
			})
			if err != nil {
				t.Fatalf("SaveSubscriptionProfile: %v", err)
			}

			pubRes, err := h.mgr.PublishSubscription(ctx, prof.ID)
			if err == nil {
				t.Fatalf("expected publish to fail when custom domain bind fails, got success (maskedURL=%q)", pubRes.MaskedURL)
			}
			if !strings.Contains(err.Error(), tc.wantErrContain) {
				t.Fatalf("expected error containing %q, got: %v", tc.wantErrContain, err)
			}
			if subdomainFetched {
				t.Fatalf("must NEVER fall back to workers.dev subdomain discovery when custom domain fails")
			}
			if strings.Contains(pubRes.MaskedURL, "workers.dev") {
				t.Fatalf("MaskedURL must NEVER fall back to workers.dev: %q", pubRes.MaskedURL)
			}
		})
	}
}

func TestCloudflareWorker_GeneratedScriptSyntaxAndLiveJSExecution(t *testing.T) {
	nodeBin, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not installed in PATH; skipping live Worker JS execution test")
	}

	h := newSubHarness(t)
	ctx := context.Background()

	if _, err := h.v.StoreWithRef(ctx, "vault://connector/cloudflare", "CF Token", vault.KindConnectorSecret, "", vault.SecretPayload{
		Secret: "cf_js_exec_tok_secret_1234567890",
	}); err != nil {
		t.Fatalf("StoreWithRef: %v", err)
	}

	// Add an external source with quota metadata so Subscription-Userinfo is populated.
	extSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Subscription-Userinfo", "upload=100; download=200; total=50000; expire=1900000000")
		_, _ = io.WriteString(w, "proxies:\n  - { name: \"Ext-SG-01\", type: trojan, server: ext.example.com, port: 443, password: extpass }\n")
	}))
	t.Cleanup(extSrv.Close)

	src, err := h.mgr.SaveSource(ctx, subscription.SaveSourceInput{
		Name:        "ExtJS",
		URL:         extSrv.URL + "/sub",
		DefaultTier: "proxy",
	})
	if err != nil {
		t.Fatalf("SaveSource: %v", err)
	}
	if _, err := h.mgr.SyncSource(ctx, src.ID); err != nil {
		t.Fatalf("SyncSource: %v", err)
	}
	seedSelfHostedAnyTLSAndVLESSSiblings(t, h)

	var (
		mu             sync.Mutex
		capturedScript string
		capturedSB     string
	)
	var cfSrv *httptest.Server
	cfSrv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/s/") {
			mu.Lock()
			sb := capturedSB
			mu.Unlock()
			w.Header().Set("Content-Type", "application/json; charset=utf-8")
			_, _ = io.WriteString(w, sb)
			return
		}
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/client/v4/accounts":
			_, _ = w.Write([]byte(`{"success":true,"result":[{"id":"acct_js_1"}]}`))
		case r.Method == http.MethodPut && r.URL.Path == "/client/v4/accounts/acct_js_1/workers/scripts/routehelm-sub":
			mr, _ := r.MultipartReader()
			for {
				p, err := mr.NextPart()
				if err != nil {
					break
				}
				b, _ := io.ReadAll(p)
				if p.FormName() == "worker.mjs" {
					s := string(b)
					mu.Lock()
					capturedScript = s
					capturedSB = extractCFWorkerJSConst(s, "PAYLOAD_SINGBOX")
					mu.Unlock()
				}
			}
			_, _ = w.Write([]byte(`{"success":true,"result":{"id":"ok"}}`))
		case r.Method == http.MethodPost && r.URL.Path == "/client/v4/accounts/acct_js_1/workers/scripts/routehelm-sub/subdomain":
			_, _ = w.Write([]byte(`{"success":true}`))
		case r.Method == http.MethodGet && r.URL.Path == "/client/v4/accounts/acct_js_1/workers/subdomain":
			_, _ = fmt.Fprintf(w, `{"success":true,"result":{"subdomain":"jsmock","workerUrl":%q}}`, cfSrv.URL)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(cfSrv.Close)

	h.mgr.SetCloudflareDeps(subscription.CloudflarePublishDeps{
		APIBaseURL: cfSrv.URL + "/client/v4",
	})

	prof, err := h.mgr.SaveSubscriptionProfile(ctx, subscription.SubscriptionProfile{
		Name:                  "JS Exec Worker Sub",
		TargetFormat:          "singbox_mobile",
		PublishMode:           "cloudflare_worker",
		CloudflareConnectorID: "cloudflare",
		CloudflareWorkerName:  "routehelm-sub",
		RoutingProfileID:      "rp_official_tiered",
		FileSlug:              "js-exec",
		StrictGuard:           true,
		RegionAutoGroups:      true,
		RemoteQuotaHeaderMode: "auto",
		NodeFilter: subscription.SubscriptionNodeFilter{
			SelectionMode:      "rule",
			SourceIDs:          []string{src.ID},
			PrimaryPerHostOnly: true,
		},
	})
	if err != nil {
		t.Fatalf("SaveSubscriptionProfile: %v", err)
	}
	if _, err := h.mgr.PublishSubscription(ctx, prof.ID); err != nil {
		t.Fatalf("PublishSubscription: %v", err)
	}
	rev, err := h.mgr.RevealPublishURL(ctx, prof.ID)
	if err != nil {
		t.Fatalf("RevealPublishURL: %v", err)
	}
	rawTok := strings.TrimPrefix(rev.SubscribeURL, cfSrv.URL+"/s/")

	tmpDir := t.TempDir()
	workerPath := filepath.Join(tmpDir, "worker.mjs")
	if err := os.WriteFile(workerPath, []byte(capturedScript), 0o600); err != nil {
		t.Fatalf("write worker.mjs: %v", err)
	}

	// 1. Verify ES module syntax via `node --check`.
	chkCmd := exec.Command(nodeBin, "--check", workerPath)
	if out, err := chkCmd.CombinedOutput(); err != nil {
		t.Fatalf("node --check worker.mjs failed: %v\n%s", err, string(out))
	}

	// 2. Execute the real exported `fetch(request)` handler across all major proxy client UAs & formats!
	harnessJS := `
import assert from "node:assert/strict";
import worker from "./worker.mjs";

const token = process.env.TEST_TOKEN;
const base = "https://sub.example.com/s/" + token;

async function call(url, ua = "", method = "GET") {
  const headers = ua ? { "User-Agent": ua } : {};
  const res = await worker.fetch(new Request(url, { method, headers }));
  const text = await res.text();
  return { status: res.status, headers: res.headers, text };
}

// Clash Verge Rev -> Clash YAML
for (const ua of ["clash-verge/v2.1.0", "FlClash/0.8.70", "Mihomo/1.19.0", "ClashMetaForAndroid/2.11"]) {
  const r = await call(base, ua);
  assert.equal(r.status, 200, "UA " + ua);
  assert.match(r.headers.get("content-type"), /text\/yaml/i);
  assert.equal(r.headers.get("profile-update-interval"), "24");
  assert.match(r.headers.get("subscription-userinfo") || "", /total=50000/);
  assert.equal(r.headers.get("cache-control"), "no-store");
  assert.match(r.text, /proxies:/);
  assert.match(r.text, /proxy-groups:/);
  assert.doesNotMatch(r.text, /geosite\/npm\.mrs/);
  assert.match(r.text, /geosite\/npmjs\.mrs/);
}

// sing-box family -> JSON + headers
for (const ua of ["sing-box/1.14.0", "SFA/1.14.0", "SFI/1.14.0", "SFM/1.14.0", "GUI.for.SingBox/1.9"]) {
  const r = await call(base, ua);
  assert.equal(r.status, 200, "UA " + ua);
  assert.match(r.headers.get("content-type"), /application\/json/i);
  assert.equal(r.headers.get("profile-update-interval"), "24");
  assert.match(r.headers.get("subscription-userinfo") || "", /total=50000/);
  const parsed = JSON.parse(r.text);
  assert.ok(Array.isArray(parsed.outbounds) && parsed.outbounds.length > 0);
}

// Shadowrocket / v2rayN -> Base64 URI list
for (const ua of ["Shadowrocket/2.2.50", "v2rayN/7.10.0", "v2rayNG/1.9.0", "curl/8.5"]) {
  const r = await call(base, ua);
  assert.equal(r.status, 200, "UA " + ua);
  assert.match(r.headers.get("content-type"), /text\/plain/i);
  const decoded = Buffer.from(r.text.trim(), "base64").toString("utf8");
  assert.match(decoded, /vless:\/\//);
}

// Explicit ?format overrides
{
  const r = await call(base + "?format=clash", "curl/8.5");
  assert.equal(r.status, 200);
  assert.match(r.headers.get("content-type"), /text\/yaml/i);
}
{
  const r = await call(base + "?format=mihomo", "sing-box/1.14.0");
  assert.equal(r.status, 200);
  assert.match(r.headers.get("content-type"), /text\/yaml/i);
}
{
  const r = await call(base + "?format=singbox", "clash-verge/v2.1.0");
  assert.equal(r.status, 200);
  assert.match(r.headers.get("content-type"), /application\/json/i);
}
for (const alias of ["uri", "base64", "v2ray", "shadowrocket"]) {
  const r = await call(base + "?format=" + alias, "clash-verge/v2.1.0");
  assert.equal(r.status, 200, "format=" + alias);
  assert.match(r.headers.get("content-type"), /text\/plain/i);
  const decoded = Buffer.from(r.text.trim(), "base64").toString("utf8");
  assert.match(decoded, /vless:\/\//);
}

// HEAD support
{
  const r = await call(base, "clash-verge/v2.1.0", "HEAD");
  assert.equal(r.status, 200);
  assert.equal(r.text, "");
  assert.match(r.headers.get("content-type"), /text\/yaml/i);
}

// Negative security cases -> 404
{
  const rBadTok = await call("https://sub.example.com/s/wrong_token_12345", "clash-verge/v2.1.0");
  assert.equal(rBadTok.status, 404);
  const rBadPath = await call("https://sub.example.com/other/" + token, "clash-verge/v2.1.0");
  assert.equal(rBadPath.status, 404);
  const rPost = await call(base, "clash-verge/v2.1.0", "POST");
  assert.equal(rPost.status, 404);
}
console.log("WORKER_JS_OK");
`
	harnessPath := filepath.Join(tmpDir, "run_worker_test.mjs")
	if err := os.WriteFile(harnessPath, []byte(harnessJS), 0o600); err != nil {
		t.Fatalf("write harness: %v", err)
	}
	runCmd := exec.Command(nodeBin, harnessPath)
	runCmd.Dir = tmpDir
	runCmd.Env = append(os.Environ(), "TEST_TOKEN="+rawTok)
	out, err := runCmd.CombinedOutput()
	if err != nil || !strings.Contains(string(out), "WORKER_JS_OK") {
		t.Fatalf("live Worker JS execution failed: %v\n%s", err, string(out))
	}
}

func TestCompiler_MihomoAndURI_AnyTLSRealitySiblingSubstitution_AndMihomoFixes(t *testing.T) {
	h := newSubHarness(t)
	ctx := context.Background()
	seedSelfHostedAnyTLSAndVLESSSiblings(t, h)

	baseProfile := subscription.SubscriptionProfile{
		Name:             "Real Topology Sub",
		RoutingProfileID: "rp_official_tiered",
		StrictGuard:      true,
		RegionAutoGroups: true,
		NodeFilter: subscription.SubscriptionNodeFilter{
			SelectionMode:      "rule",
			PrimaryPerHostOnly: true,
		},
	}

	// 1. Clash/Mihomo: substitutes AnyTLS+Reality with same-host VLESS+Reality siblings, fixes npmjs.mrs, sniffer.sniff, and url-test!
	mihomoProf := baseProfile
	mihomoProf.TargetFormat = "clash_mihomo"
	mihomoProf.Name = "Mihomo Real"
	savedMihomo, err := h.mgr.SaveSubscriptionProfile(ctx, mihomoProf)
	if err != nil {
		t.Fatalf("SaveSubscriptionProfile mihomo: %v", err)
	}
	mihomoPrev, err := h.mgr.PreviewCompile(ctx, savedMihomo.ID)
	if err != nil {
		t.Fatalf("PreviewCompile mihomo: %v", err)
	}
	if !mihomoPrev.OK {
		t.Fatalf("expected Mihomo preview OK, got warnings=%v errors=%v", mihomoPrev.Warnings, mihomoPrev.Errors)
	}
	rawYAML := mihomoPrev.RedactedPreview
	if err := subscription.ValidateMihomoConfig([]byte(rawYAML), false, nil); err != nil {
		t.Fatalf("ValidateMihomoConfig failed on compiled YAML: %v\n%s", err, rawYAML)
	}

	var doc struct {
		Proxies []struct {
			Name string `yaml:"name"`
			Type string `yaml:"type"`
		} `yaml:"proxies"`
		ProxyGroups []struct {
			Name    string   `yaml:"name"`
			Type    string   `yaml:"type"`
			Proxies []string `yaml:"proxies"`
		} `yaml:"proxy-groups"`
		RuleProviders map[string]struct {
			URL string `yaml:"url"`
		} `yaml:"rule-providers"`
		Sniffer struct {
			Enable bool           `yaml:"enable"`
			Sniff  map[string]any `yaml:"sniff"`
		} `yaml:"sniffer"`
	}
	if err := yaml.Unmarshal([]byte(rawYAML), &doc); err != nil {
		t.Fatalf("yaml.Unmarshal compiled Mihomo config: %v", err)
	}
	proxyByName := map[string]string{}
	for _, p := range doc.Proxies {
		proxyByName[p.Name] = p.Type
		if p.Type == "anytls" {
			t.Fatalf("expected AnyTLS+Reality node %q to be substituted for Mihomo, still emitted as anytls", p.Name)
		}
	}
	for _, want := range []string{"HostDzire-SG VLESS", "HKT-Strict VLESS", "US-Quality VLESS"} {
		if proxyByName[want] != "vless" {
			t.Fatalf("expected substituted VLESS node %q in Mihomo proxies, got map=%+v", want, proxyByName)
		}
	}
	// Verify Strict group still contains the substituted HK strict sibling!
	strictFound := false
	urlTestCount := 0
	for _, g := range doc.ProxyGroups {
		if g.Type == "urltest" {
			t.Fatalf("group %q emitted invalid Mihomo type 'urltest' (must be 'url-test')", g.Name)
		}
		if g.Type == "url-test" {
			urlTestCount++
		}
		if g.Name == "Strict" {
			strictFound = true
			hasHK := false
			for _, member := range g.Proxies {
				if member == "HKT-Strict VLESS" {
					hasHK = true
				}
			}
			if !hasHK {
				t.Fatalf("expected Strict group to retain substituted HKT-Strict VLESS sibling, got %+v", g.Proxies)
			}
		}
	}
	if !strictFound || urlTestCount == 0 {
		t.Fatalf("expected Strict group (%v) and >=1 url-test region group (%d)", strictFound, urlTestCount)
	}
	// Verify sniffer.sniff block exists when enabled
	if !doc.Sniffer.Enable || len(doc.Sniffer.Sniff) < 3 {
		t.Fatalf("expected sniffer.enable=true with HTTP/TLS/QUIC sniff block, got %+v", doc.Sniffer)
	}
	// Verify geosite-npm uses npmjs.mrs (not 404 npm.mrs)
	if rp, ok := doc.RuleProviders["geosite-npm"]; ok {
		if strings.HasSuffix(rp.URL, "/npm.mrs") || !strings.HasSuffix(rp.URL, "/npmjs.mrs") {
			t.Fatalf("expected geosite-npm rule-provider URL to end in /npmjs.mrs, got %q", rp.URL)
		}
	}

	// 2. URI list: substitutes AnyTLS+Reality with VLESS+Reality siblings, emits type=tcp, security=reality, %20 fragment escaping
	uriProf := baseProfile
	uriProf.TargetFormat = "uri_list"
	uriProf.Name = "URI Real"
	savedURI, err := h.mgr.SaveSubscriptionProfile(ctx, uriProf)
	if err != nil {
		t.Fatalf("SaveSubscriptionProfile uri_list: %v", err)
	}
	uriPrev, err := h.mgr.PreviewCompile(ctx, savedURI.ID)
	if err != nil {
		t.Fatalf("PreviewCompile uri_list: %v", err)
	}
	if !uriPrev.OK {
		t.Fatalf("expected URI preview OK, got warnings=%v errors=%v", uriPrev.Warnings, uriPrev.Errors)
	}
	// RedactedPreview for uri_list shows human-readable redacted URI lines (while published payload is Base64-encoded).
	uriText := strings.TrimSpace(uriPrev.RedactedPreview)
	if decoded, decErr := base64.StdEncoding.DecodeString(uriText); decErr == nil && len(decoded) > 0 {
		uriText = string(decoded)
	}
	if strings.Contains(uriText, "anytls://") {
		t.Fatalf("expected AnyTLS+Reality nodes to be substituted in URI list, got:\n%s", uriText)
	}
	for _, wantSub := range []string{"type=tcp", "security=reality", "pbk=", "sid=", "HostDzire-SG%20VLESS", "HKT-Strict%20VLESS"} {
		if !strings.Contains(uriText, wantSub) {
			t.Fatalf("expected URI list to contain %q, got:\n%s", wantSub, uriText)
		}
	}
	if strings.Contains(uriText, "#HostDzire-SG+VLESS") {
		t.Fatalf("URI fragment should use %%20 instead of '+':\n%s", uriText)
	}

	// 3. sing-box mobile: preserves native AnyTLS+Reality primary nodes untouched!
	sbProf := baseProfile
	sbProf.TargetFormat = "singbox_mobile"
	sbProf.Name = "Singbox Real"
	savedSB, err := h.mgr.SaveSubscriptionProfile(ctx, sbProf)
	if err != nil {
		t.Fatalf("SaveSubscriptionProfile singbox: %v", err)
	}
	sbPrev, err := h.mgr.PreviewCompile(ctx, savedSB.ID)
	if err != nil {
		t.Fatalf("PreviewCompile singbox: %v", err)
	}
	if !sbPrev.OK {
		t.Fatalf("expected singbox preview OK, got errors=%v", sbPrev.Errors)
	}
	if !strings.Contains(sbPrev.RedactedPreview, `"HostDzire-SG AnyTLS"`) || !strings.Contains(sbPrev.RedactedPreview, `"HKT-Strict AnyTLS"`) {
		t.Fatalf("expected sing-box config to retain native AnyTLS+Reality primaries")
	}

	// 4. ValidateMihomoConfig regression guards reject broken YAML patterns!
	badURLTest := `
proxies:
  - name: p1
    type: trojan
    server: a.example.com
    port: 443
    password: secret
proxy-groups:
  - name: Auto
    type: urltest
    proxies: [p1]
rules:
  - MATCH,Auto
`
	if err := subscription.ValidateMihomoConfig([]byte(badURLTest), false, nil); err == nil || !strings.Contains(err.Error(), "urltest") {
		t.Fatalf("expected ValidateMihomoConfig to reject 'urltest', got %v", err)
	}

	badSniffer := `
proxies:
  - name: p1
    type: trojan
    server: a.example.com
    port: 443
    password: secret
proxy-groups:
  - name: Proxy
    type: select
    proxies: [p1]
sniffer:
  enable: true
  skip-domain: [Mijia Cloud]
rules:
  - MATCH,Proxy
`
	if err := subscription.ValidateMihomoConfig([]byte(badSniffer), false, nil); err == nil || !strings.Contains(err.Error(), "sniffer") {
		t.Fatalf("expected ValidateMihomoConfig to reject sniffer without sniff map, got %v", err)
	}

	badNpmURL := `
proxies:
  - name: p1
    type: trojan
    server: a.example.com
    port: 443
    password: secret
proxy-groups:
  - name: Proxy
    type: select
    proxies: [p1]
rule-providers:
  geosite-npm:
    type: http
    behavior: domain
    url: https://raw.githubusercontent.com/MetaCubeX/meta-rules-dat/meta/geo/geosite/npm.mrs
rules:
  - MATCH,Proxy
`
	if err := subscription.ValidateMihomoConfig([]byte(badNpmURL), false, nil); err == nil || !strings.Contains(err.Error(), "npmjs.mrs") {
		t.Fatalf("expected ValidateMihomoConfig to reject 404 npm.mrs URL, got %v", err)
	}
}

func TestRevealPublishURL_DeepLinkSchemes_CloudflareAndStaticFormats(t *testing.T) {
	h := newSubHarness(t)
	ctx := context.Background()

	const rawToken = "abcdef0123456789ABCDEF0123456789"
	tokMeta, err := h.v.Store(ctx, vault.ScopeSub, "Publish Token Test", vault.KindPublishToken, vault.SecretPayload{
		Secret: rawToken,
	})
	if err != nil {
		t.Fatalf("vault.Store publish token: %v", err)
	}

	t.Run("cloudflare_worker_emits_all_three_format_pinned_schemes", func(t *testing.T) {
		saved, err := h.mgr.SaveSubscriptionProfile(ctx, subscription.SubscriptionProfile{
			Name:                   "My Mobile Sub",
			TargetFormat:           "singbox_mobile",
			RoutingProfileID:       subscription.OfficialRoutingProfileID,
			PublishMode:            "cloudflare_worker",
			CloudflareCustomDomain: "https://sub.example.com",
			FileSlug:               "mobile-cf",
		})
		if err != nil {
			t.Fatalf("SaveSubscriptionProfile: %v", err)
		}
		rec, err := h.st.GetSubscriptionProfile(ctx, saved.ID)
		if err != nil {
			t.Fatalf("GetSubscriptionProfile: %v", err)
		}
		rec.PublicBaseURL = "https://sub.example.com"
		rec.TokenSecretRef = tokMeta.Ref
		if _, err := h.st.UpsertSubscriptionProfile(ctx, h.v, rec); err != nil {
			t.Fatalf("UpsertSubscriptionProfile: %v", err)
		}

		rev, err := h.mgr.RevealPublishURL(ctx, saved.ID)
		if err != nil {
			t.Fatalf("RevealPublishURL: %v", err)
		}
		wantBase := "https://sub.example.com/s/" + rawToken
		if rev.SubscribeURL != wantBase {
			t.Fatalf("SubscribeURL = %q, want %q", rev.SubscribeURL, wantBase)
		}
		wantSB := "sing-box://import-remote-profile?url=" + url.QueryEscape(wantBase+"?format=singbox") + "#" + url.PathEscape("My Mobile Sub")
		if rev.SingboxImportURL != wantSB {
			t.Fatalf("SingboxImportURL = %q, want %q", rev.SingboxImportURL, wantSB)
		}
		if strings.Contains(rev.SingboxImportURL, "#My+Mobile+Sub") || !strings.HasSuffix(rev.SingboxImportURL, "#My%20Mobile%20Sub") {
			t.Fatalf("SingboxImportURL fragment must encode spaces as %%20, got %q", rev.SingboxImportURL)
		}
		wantClash := "clash://install-config?url=" + url.QueryEscape(wantBase+"?format=clash") + "&name=" + url.QueryEscape("My Mobile Sub")
		if rev.ClashImportURL != wantClash {
			t.Fatalf("ClashImportURL = %q, want %q", rev.ClashImportURL, wantClash)
		}
		wantSR := "shadowrocket://add/sub://" + base64.StdEncoding.EncodeToString([]byte(wantBase+"?format=uri")) + "?remark=" + url.QueryEscape("My Mobile Sub")
		if rev.ShadowrocketImportURL != wantSR {
			t.Fatalf("ShadowrocketImportURL = %q, want %q", rev.ShadowrocketImportURL, wantSR)
		}
		if rev.DeployMode != "cloudflare_worker" || rev.TargetFormat != "singbox_mobile" || rev.ProfileName != "My Mobile Sub" {
			t.Fatalf("unexpected reveal metadata: %+v", rev)
		}
	})

	t.Run("sftp_static_per_format_schemes", func(t *testing.T) {
		cases := []struct {
			name         string
			profileName  string
			targetFormat string
			slug         string
			wantExt      string
			wantSB       bool
			wantClash    bool
			wantSR       bool
		}{
			{"singbox_mobile", "Static Mobile Box", "singbox_mobile", "st-mob", ".json", true, false, false},
			{"singbox_desktop", "Static Desktop Box", "singbox_desktop", "st-desk", ".json", true, false, false},
			{"clash_mihomo", "Static Clash Sub", "clash_mihomo", "st-clash", ".yaml", false, true, false},
			{"uri_list", "Static Rocket List", "uri_list", "st-uri", ".txt", false, false, true},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				saved, err := h.mgr.SaveSubscriptionProfile(ctx, subscription.SubscriptionProfile{
					Name:             tc.profileName,
					TargetFormat:     tc.targetFormat,
					RoutingProfileID: subscription.OfficialRoutingProfileID,
					PublishMode:      "sftp_static",
					PublicBaseURL:    "https://static.example.com",
					RemoteDir:        "/srv/routehelm-sub",
					FileSlug:         tc.slug,
				})
				if err != nil {
					t.Fatalf("SaveSubscriptionProfile: %v", err)
				}
				rec, err := h.st.GetSubscriptionProfile(ctx, saved.ID)
				if err != nil {
					t.Fatalf("GetSubscriptionProfile: %v", err)
				}
				rec.TokenSecretRef = tokMeta.Ref
				if _, err := h.st.UpsertSubscriptionProfile(ctx, h.v, rec); err != nil {
					t.Fatalf("UpsertSubscriptionProfile: %v", err)
				}

				rev, err := h.mgr.RevealPublishURL(ctx, saved.ID)
				if err != nil {
					t.Fatalf("RevealPublishURL: %v", err)
				}
				wantSub := "https://static.example.com/s/" + rawToken + "/" + tc.slug + tc.wantExt
				if rev.SubscribeURL != wantSub {
					t.Fatalf("SubscribeURL = %q, want %q", rev.SubscribeURL, wantSub)
				}
				if tc.wantSB {
					want := "sing-box://import-remote-profile?url=" + url.QueryEscape(wantSub) + "#" + url.PathEscape(tc.profileName)
					if rev.SingboxImportURL != want {
						t.Fatalf("SingboxImportURL = %q, want %q", rev.SingboxImportURL, want)
					}
					if strings.Contains(rev.SingboxImportURL, "+") {
						t.Fatalf("SingboxImportURL must not contain '+' in fragment: %q", rev.SingboxImportURL)
					}
				} else if rev.SingboxImportURL != "" {
					t.Fatalf("expected empty SingboxImportURL for %s, got %q", tc.targetFormat, rev.SingboxImportURL)
				}
				if tc.wantClash {
					want := "clash://install-config?url=" + url.QueryEscape(wantSub) + "&name=" + url.QueryEscape(tc.profileName)
					if rev.ClashImportURL != want {
						t.Fatalf("ClashImportURL = %q, want %q", rev.ClashImportURL, want)
					}
				} else if rev.ClashImportURL != "" {
					t.Fatalf("expected empty ClashImportURL for %s, got %q", tc.targetFormat, rev.ClashImportURL)
				}
				if tc.wantSR {
					want := "shadowrocket://add/sub://" + base64.StdEncoding.EncodeToString([]byte(wantSub)) + "?remark=" + url.QueryEscape(tc.profileName)
					if rev.ShadowrocketImportURL != want {
						t.Fatalf("ShadowrocketImportURL = %q, want %q", rev.ShadowrocketImportURL, want)
					}
				} else if rev.ShadowrocketImportURL != "" {
					t.Fatalf("expected empty ShadowrocketImportURL for %s, got %q", tc.targetFormat, rev.ShadowrocketImportURL)
				}
				if rev.DeployMode != "sftp_static" || rev.TargetFormat != tc.targetFormat || rev.ProfileName != tc.profileName {
					t.Fatalf("unexpected reveal metadata: %+v", rev)
				}
			})
		}
	})
}
