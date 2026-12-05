package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"routehelm/internal/agent"
	"routehelm/internal/config"
	"routehelm/internal/probe"
	"routehelm/internal/store"
	"routehelm/internal/vault"
)

func newP2SetupTestDeps(t *testing.T, withLLM bool) *Deps {
	t.Helper()
	paths, err := config.ResolveHomePathsAt(t.TempDir())
	if err != nil {
		t.Fatalf("ResolveHomePathsAt: %v", err)
	}
	deps, err := NewDeps(paths)
	if err != nil {
		t.Fatalf("NewDeps: %v", err)
	}
	t.Cleanup(func() { _ = deps.Close() })
	deps.Settings.allowLoopbackVerifyForTest = true
	deps.Settings.verifyTimeout = 2 * time.Second
	if withLLM {
		ctx := context.Background()
		_, err := deps.Vault.StoreWithRef(ctx, "vault://providers/deepseek", "DeepSeek API Key", vault.KindAPIKey, "", vault.SecretPayload{
			Secret: "sk-deepseek-test-valid-1234567890",
		})
		if err != nil {
			t.Fatalf("store LLM key: %v", err)
		}
		out, err := deps.Config.Patch(config.PatchRequest{
			Caller: "user",
			Ops: []config.PatchOp{
				{
					Path: "agent.providers",
					Value: map[string]config.ProviderConfig{
						"deepseek": {
							Kind:      "openai-compat",
							Endpoint:  "https://api.deepseek.com/v1",
							SecretRef: "vault://providers/deepseek",
							Enabled:   true,
							Priority:  1,
							Models:    []string{"deepseek-chat"},
						},
					},
				},
				{Path: "agent.routing.primary", Value: "deepseek"},
			},
		})
		if out.HITLCard != nil {
			if _, aerr := deps.Config.ApprovePatch(out.HITLCard.Token); aerr != nil {
				t.Fatalf("ApprovePatch LLM provider: %v", aerr)
			}
		} else if err != nil {
			t.Fatalf("patch LLM provider: %v", err)
		}
	}
	return deps
}

func TestSetupInboxLLMPrerequisiteAndBuiltinsMerge(t *testing.T) {
	ctx := context.Background()

	// 1. Fresh store without configured LLM -> llmReady=false, pendingCount=0, items=[]
	depsNoLLM := newP2SetupTestDeps(t, false)
	stGate := depsNoLLM.Settings.GetSetupInboxStatus()
	if stGate.LLMReady {
		t.Fatalf("expected llmReady=false on fresh DefaultSettings, got %+v", stGate)
	}
	if stGate.PendingCount != 0 || stGate.ExpiredCount != 0 || len(stGate.Items) != 0 {
		t.Fatalf("expected pendingCount=0 and empty items when !llmReady, got %+v", stGate)
	}

	// 2. With LLM configured + pre-existing narwhal-cloud + eligible & NAT hosts
	deps := newP2SetupTestDeps(t, true)
	_, err := deps.Vault.StoreWithRef(ctx, "vault://connector/narwhal-cloud", "Narwhal Cloud API Key", vault.KindConnectorSecret, "", vault.SecretPayload{
		Secret: "rnm_existing_user_key_12345678",
	})
	if err != nil {
		t.Fatalf("store narwhal secret: %v", err)
	}
	_, _, _, err = deps.Config.UpsertConnectorWithRev(config.ConnectorConfig{
		ID:           "narwhal-cloud",
		Name:         "Narwhal Cloud",
		BaseURL:      "https://api.fuckip.me/api/v1",
		AllowedHosts: []string{"api.fuckip.me"},
		AuthType:     "bearer",
		SecretRef:    "vault://connector/narwhal-cloud",
		Endpoints: []config.ConnectorEndpoint{
			{Method: "GET", Path: "/custom/existing", Summary: "Existing learned endpoint"},
		},
		Enabled: true,
	})
	if err != nil {
		t.Fatalf("UpsertConnectorWithRev: %v", err)
	}

	// Seed 1 eligible public host + 2 excluded NAT/low-spec hosts
	_ = deps.Store.UpsertHost(ctx, store.HostRecord{
		ID: "pub-1", Name: "154.49.152.2", Host: "154.49.152.2", Port: 20020,
		Username: "root", CredRef: "vault://hosts/pub-1", NetworkMode: "public_ip",
		FactsJSON: `{"networkMode":"public_ip","ramTotalMb":2048,"diskTotalGb":30.0,"diskUsedGb":2.0}`,
	})
	_ = deps.Store.UpsertHost(ctx, store.HostRecord{
		ID: "nat-1", Name: "绿云软银", Host: "167.253.156.4", Port: 31133,
		Username: "root", CredRef: "vault://hosts/nat-1", NetworkMode: "nat",
		ProbeJSON: `{"hostfacts":{"networkMode":"nat","ramTotalMb":256,"diskTotalGb":2.0,"diskUsedGb":1.0}}`,
	})
	_ = deps.Store.UpsertHost(ctx, store.HostRecord{
		ID: "lowram-1", Name: "SmallPublic", Host: "198.51.100.88", Port: 22,
		Username: "root", CredRef: "vault://hosts/lowram-1", NetworkMode: "public_ip",
		FactsJSON: `{"networkMode":"public_ip","ramTotalMb":256,"diskTotalGb":10.0,"diskUsedGb":1.0}`,
	})

	inbox := deps.Settings.GetSetupInboxStatus()
	if !inbox.LLMReady || inbox.LLMProvider != "deepseek" {
		t.Fatalf("expected llmReady=true provider=deepseek, got %+v", inbox)
	}
	if len(inbox.Items) != 3 {
		t.Fatalf("expected 3 builtin items, got %d", len(inbox.Items))
	}
	// Pending: cloudflare (unconfigured) + webshare (unconfigured) + probePanel (not configured) = 3
	if inbox.PendingCount != 3 || inbox.ExpiredCount != 0 {
		t.Fatalf("expected pendingCount=3 expiredCount=0, got pending=%d expired=%d", inbox.PendingCount, inbox.ExpiredCount)
	}
	byID := map[string]SetupInboxItem{}
	for _, it := range inbox.Items {
		byID[it.ID] = it
	}
	if byID["narwhal-cloud"].Status != "ready" || byID["cloudflare"].Status != "unconfigured" || byID["webshare"].Status != "unconfigured" {
		t.Fatalf("unexpected builtin statuses: nw=%s cf=%s ws=%s", byID["narwhal-cloud"].Status, byID["cloudflare"].Status, byID["webshare"].Status)
	}
	if len(inbox.ProbePanel.EligibleHosts) != 1 || inbox.ProbePanel.EligibleHosts[0].HostID != "pub-1" {
		t.Fatalf("expected 1 eligible host (pub-1), got %+v", inbox.ProbePanel.EligibleHosts)
	}
	if len(inbox.ProbePanel.ExcludedHosts) != 2 {
		t.Fatalf("expected 2 excluded hosts, got %+v", inbox.ProbePanel.ExcludedHosts)
	}

	// Verify InitPublishHost also enforces the hard host eligibility guard before touching SSH!
	_, err = deps.Subscription.InitPublishHost(ctx, "nat-1", "/srv/routehelm-sub", "https://sub.example.com", false)
	if !errors.Is(err, probe.ErrHostIneligibleForPanel) {
		t.Fatalf("expected InitPublishHost to reject NAT host with ErrHostIneligibleForPanel, got %v", err)
	}
	_, err = deps.Subscription.InitPublishHost(ctx, "lowram-1", "/srv/routehelm-sub", "https://sub.example.com", false)
	if !errors.Is(err, probe.ErrHostIneligibleForPanel) {
		t.Fatalf("expected InitPublishHost to reject <512MB host with ErrHostIneligibleForPanel, got %v", err)
	}
}

func TestVerifyAndSaveConnectorKey_E1ToE8(t *testing.T) {
	ctx := context.Background()
	deps := newP2SetupTestDeps(t, true)

	var cfHits, wsHits, nwHits atomic.Int32
	expSoon := time.Now().UTC().Add(3 * 24 * time.Hour).Format(time.RFC3339)

	cfSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cfHits.Add(1)
		auth := r.Header.Get("Authorization")
		tok := strings.TrimPrefix(auth, "Bearer ")
		w.Header().Set("Content-Type", "application/json")

		switch {
		case strings.HasPrefix(tok, "cf_timeout_"):
			time.Sleep(400 * time.Millisecond)
			w.WriteHeader(http.StatusGatewayTimeout)
			return
		case strings.HasPrefix(tok, "cf_bad_401_"):
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"success":false,"errors":[{"code":1000,"message":"Invalid access token"}]}`))
			return
		case strings.HasPrefix(tok, "cf_partial_"):
			switch r.URL.Path {
			case "/user/tokens/verify":
				_, _ = w.Write([]byte(`{"success":true,"result":{"id":"tok-partial-1","status":"active","expires_on":"` + expSoon + `"}}`))
			case "/zones":
				_, _ = w.Write([]byte(`{"success":true,"result":[{"name":"example-ops.com"}]}`))
			case "/accounts":
				w.WriteHeader(http.StatusForbidden)
				_, _ = w.Write([]byte(`{"success":false,"errors":[{"code":9109,"message":"Unauthorized to access requested resource"}]}`))
			}
			return
		case strings.HasPrefix(tok, "cf_acct_b_"):
			switch r.URL.Path {
			case "/user/tokens/verify":
				_, _ = w.Write([]byte(`{"success":true,"result":{"id":"tok-b","status":"active"}}`))
			case "/zones":
				_, _ = w.Write([]byte(`{"success":true,"result":[{"name":"other-org.net"}]}`))
			case "/accounts":
				_, _ = w.Write([]byte(`{"success":true,"result":[{"id":"acc-b","name":"Work Org Account"}]}`))
			case "/accounts/acc-b/workers/scripts":
				_, _ = w.Write([]byte(`{"success":true,"result":[]}`))
			}
			return
		case strings.HasPrefix(tok, "cf_valid_full_"):
			switch r.URL.Path {
			case "/user/tokens/verify":
				_, _ = w.Write([]byte(`{"success":true,"result":{"id":"tok-a","status":"active","expires_on":"` + expSoon + `"}}`))
			case "/zones":
				_, _ = w.Write([]byte(`{"success":true,"result":[{"name":"prod-ops.com"}]}`))
			case "/accounts":
				_, _ = w.Write([]byte(`{"success":true,"result":[{"id":"acc-a","name":"Prod Main Account"}]}`))
			case "/accounts/acc-a/workers/scripts":
				_, _ = w.Write([]byte(`{"success":true,"result":[]}`))
			}
			return
		default:
			w.WriteHeader(http.StatusUnauthorized)
		}
	}))
	defer cfSrv.Close()

	wsSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		wsHits.Add(1)
		auth := r.Header.Get("Authorization")
		w.Header().Set("Content-Type", "application/json")
		if auth == "Token ws_valid_token_99887766" && r.URL.Path == "/proxy/config/" {
			_, _ = w.Write([]byte(`{"id":42,"username":"arrake_ws","proxy_list_download_token":"SUPER_SECRET_DOWNLOAD_TOKEN"}`))
			return
		}
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer wsSrv.Close()

	nwSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		nwHits.Add(1)
		auth := r.Header.Get("Authorization")
		w.Header().Set("Content-Type", "application/json")
		if auth == "Bearer rnm_valid_primary_11223344" && r.URL.Path == "/user/me" {
			_, _ = w.Write([]byte(`{"data":{"email":"arrake@narwhal.test"}}`))
			return
		}
		if auth == "Bearer rnm_bad_401_999999" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer nwSrv.Close()

	// Mock local HTTP proxy server for E4 retry test
	var proxyHits atomic.Int32
	proxySrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		proxyHits.Add(1)
		// Forward absolute-URI proxy request to cfSrv / wsSrv
		outReq, err := http.NewRequestWithContext(r.Context(), r.Method, r.URL.String(), r.Body)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		outReq.Header = r.Header.Clone()
		// Rewrite cf_timeout_ to cf_valid_full_ when traversing proxy to simulate direct-blocked / proxy-reachable!
		if strings.HasPrefix(outReq.Header.Get("Authorization"), "Bearer cf_timeout_") {
			outReq.Header.Set("Authorization", "Bearer cf_valid_full_proxied_123456")
		}
		resp, err := http.DefaultTransport.RoundTrip(outReq)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadGateway)
			return
		}
		defer resp.Body.Close()
		for k, vals := range resp.Header {
			for _, v := range vals {
				w.Header().Add(k, v)
			}
		}
		w.WriteHeader(resp.StatusCode)
		_, _ = io.Copy(w, resp.Body)
	}))
	defer proxySrv.Close()

	deps.Settings.builtinBaseURLOverrides = map[string]string{
		config.BuiltinConnectorCloudflare: cfSrv.URL,
		config.BuiltinConnectorWebshare:   wsSrv.URL,
		config.BuiltinConnectorNarwhal:    nwSrv.URL,
	}
	deps.Settings.localProxyStatusOverride = func() (bool, string) {
		return true, strings.TrimPrefix(proxySrv.URL, "http://")
	}

	// --- E1: Local format rejections (MUST make ZERO HTTP calls!) ---
	e1Cases := []struct {
		id     string
		secret string
	}{
		{"cloudflare", "a1b2c3d4e5f6a1b2c3d4e5f6a1b2c3d4e5f6a"},          // 37-char hex Global API Key
		{"cloudflare", "https://dash.cloudflare.com/profile/api-tokens"}, // URL
		{"cloudflare", "admin@example.com"},                              // email
		{"webshare", "http://user:pass@198.51.100.10:8080"},              // proxy URL
		{"webshare", "socks5://user:pass@198.51.100.10:1080"},            // socks5 URL
		{"narwhal-cloud", "eyJhbGciOiJIUzI1NiJ9.eyJzdWIiOiIxIn0.sig"},    // JWT
		{"narwhal-cloud", "not_rnm_prefix_123456"},                       // missing rnm_
	}
	for _, tc := range e1Cases {
		res, err := deps.Settings.VerifyAndSaveConnectorKey(VerifyConnectorKeyInput{
			ID:     tc.id,
			Secret: tc.secret,
		})
		if err != nil {
			t.Fatalf("E1(%s): unexpected error: %v", tc.id, err)
		}
		if res.OK || res.Outcome != "format_error" {
			t.Fatalf("E1(%s, %q): expected format_error, got %+v", tc.id, tc.secret, res)
		}
	}
	if cfHits.Load() != 0 || wsHits.Load() != 0 || nwHits.Load() != 0 {
		t.Fatalf("E1 format errors MUST make 0 HTTP calls, got cf=%d ws=%d nw=%d", cfHits.Load(), wsHits.Load(), nwHits.Load())
	}

	// --- E1 prefix strip + Webshare save + NEVER leak secret/download token ---
	wsRes, err := deps.Settings.VerifyAndSaveConnectorKey(VerifyConnectorKeyInput{
		ID:     "webshare",
		Secret: "  \nToken ws_valid_token_99887766\r\n ",
	})
	if err != nil || !wsRes.OK || wsRes.Outcome != "saved" || !wsRes.StrippedPrefix {
		t.Fatalf("Webshare verify+strip failed: res=%+v err=%v", wsRes, err)
	}
	if wsRes.AccountLabel != "arrake_ws" {
		t.Fatalf("expected safe Webshare accountLabel=arrake_ws, got %q", wsRes.AccountLabel)
	}
	wsJSON, _ := json.Marshal(wsRes)
	if strings.Contains(string(wsJSON), "ws_valid_token_99887766") || strings.Contains(string(wsJSON), "SUPER_SECRET_DOWNLOAD_TOKEN") {
		t.Fatalf("E8 violation: plaintext secret leaked in VerifyAndSaveConnectorKey response: %s", wsJSON)
	}

	// --- E3: Cloudflare partial scopes (missing Workers/Accounts) ---
	cfPartialDeny, err := deps.Settings.VerifyAndSaveConnectorKey(VerifyConnectorKeyInput{
		ID:     "cloudflare",
		Secret: "  Bearer cf_partial_dns_only_12345678  ",
	})
	if err != nil || cfPartialDeny.OK || cfPartialDeny.Outcome != "partial_scopes" || !cfPartialDeny.StrippedPrefix {
		t.Fatalf("E3 expected partial_scopes, got res=%+v err=%v", cfPartialDeny, err)
	}
	if len(cfPartialDeny.ScopeChecks) != 3 {
		t.Fatalf("E3 expected 3 scopeChecks, got %+v", cfPartialDeny.ScopeChecks)
	}
	if _, _, verr := deps.Vault.Resolve(ctx, "vault://connector/cloudflare"); verr == nil {
		t.Fatalf("E3 without acceptPartialScopes must NOT write Vault")
	}

	// Accept partial scopes -> saved_partial + expiringSoon=true (expires in 3 days)
	cfPartialSave, err := deps.Settings.VerifyAndSaveConnectorKey(VerifyConnectorKeyInput{
		ID:                  "cloudflare",
		Secret:              "cf_partial_dns_only_12345678",
		AcceptPartialScopes: true,
	})
	if err != nil || !cfPartialSave.OK || cfPartialSave.Outcome != "saved_partial" {
		t.Fatalf("E3 acceptPartialScopes expected saved_partial, got res=%+v err=%v", cfPartialSave, err)
	}
	if cfPartialSave.Inbox == nil {
		t.Fatalf("expected updated inbox on saved_partial")
	}
	for _, it := range cfPartialSave.Inbox.Items {
		if it.ID == "cloudflare" {
			if it.Status != "partial" || !it.ExpiringSoon {
				t.Fatalf("expected cloudflare status=partial expiringSoon=true, got %+v", it)
			}
		}
	}

	// --- Save full Cloudflare key (overwrite partial -> ready, keyVersion=2) ---
	cfFull, err := deps.Settings.VerifyAndSaveConnectorKey(VerifyConnectorKeyInput{
		ID:                   "cloudflare",
		Secret:               "cf_valid_full_main_1234567890",
		ConfirmAccountSwitch: true,
	})
	if err != nil || !cfFull.OK || cfFull.Outcome != "saved" || cfFull.KeyVersion != 2 {
		t.Fatalf("expected full CF save keyVersion=2, got res=%+v err=%v", cfFull, err)
	}

	// --- E6: Identical key fingerprint dedup -> outcome=unchanged, keyVersion stays 2 ---
	cfSame, err := deps.Settings.VerifyAndSaveConnectorKey(VerifyConnectorKeyInput{
		ID:     "cloudflare",
		Secret: "cf_valid_full_main_1234567890",
	})
	if err != nil || !cfSame.OK || cfSame.Outcome != "unchanged" || cfSame.KeyVersion != 2 {
		t.Fatalf("E6 expected unchanged with keyVersion=2, got res=%+v err=%v", cfSame, err)
	}

	// --- E2: HTTP 401 auth_failed MUST preserve existing Vault secret untouched! ---
	cfBad, err := deps.Settings.VerifyAndSaveConnectorKey(VerifyConnectorKeyInput{
		ID:     "cloudflare",
		Secret: "cf_bad_401_wrong_key_12345678",
	})
	if err != nil || cfBad.OK || cfBad.Outcome != "auth_failed" {
		t.Fatalf("E2 expected auth_failed, got res=%+v err=%v", cfBad, err)
	}
	storedCF, _, err := deps.Vault.Resolve(ctx, "vault://connector/cloudflare")
	if err != nil || storedCF.Secret != "cf_valid_full_main_1234567890" {
		t.Fatalf("E2 violation: old Vault secret was mutated after 401! got=%q err=%v", storedCF.Secret, err)
	}

	// --- E4: Network timeout / 5xx -> network_timeout, canRetryViaLocalProxy=true, old key untouched ---
	cfTimeout, err := deps.Settings.VerifyAndSaveConnectorKey(VerifyConnectorKeyInput{
		ID:     "cloudflare",
		Secret: "cf_timeout_direct_1234567890",
	})
	if err != nil || cfTimeout.OK || cfTimeout.Outcome != "network_timeout" || !cfTimeout.CanRetryViaLocalProxy || cfTimeout.LocalProxyListen == "" {
		t.Fatalf("E4 expected network_timeout with canRetryViaLocalProxy=true, got res=%+v err=%v", cfTimeout, err)
	}
	// Retry E4 via local proxy -> hits proxySrv and succeeds!
	cfProxyRetry, err := deps.Settings.VerifyAndSaveConnectorKey(VerifyConnectorKeyInput{
		ID:            "cloudflare",
		Secret:        "cf_timeout_direct_1234567890",
		UseLocalProxy: true,
	})
	if err != nil || !cfProxyRetry.OK || cfProxyRetry.Outcome != "saved" || proxyHits.Load() == 0 {
		t.Fatalf("E4 retry via local proxy failed: res=%+v proxyHits=%d err=%v", cfProxyRetry, proxyHits.Load(), err)
	}

	// --- E5: Cross-account conflict -> account_conflict, then saveAsNew -> cloudflare-2 ---
	cfConflict, err := deps.Settings.VerifyAndSaveConnectorKey(VerifyConnectorKeyInput{
		ID:     "cloudflare",
		Secret: "cf_acct_b_other_org_1234567890",
	})
	if err != nil || cfConflict.OK || cfConflict.Outcome != "account_conflict" ||
		cfConflict.PrevAccountLabel != "Prod Main Account" || cfConflict.AccountLabel != "Work Org Account" {
		t.Fatalf("E5 expected account_conflict (Prod Main Account -> Work Org Account), got res=%+v err=%v", cfConflict, err)
	}

	cfSaveNew, err := deps.Settings.VerifyAndSaveConnectorKey(VerifyConnectorKeyInput{
		ID:        "cloudflare",
		Secret:    "cf_acct_b_other_org_1234567890",
		SaveAsNew: true,
	})
	if err != nil || !cfSaveNew.OK || cfSaveNew.Outcome != "saved_as_new" || cfSaveNew.ConnectorID != "cloudflare-2" {
		t.Fatalf("E5 saveAsNew expected cloudflare-2, got res=%+v err=%v", cfSaveNew, err)
	}
	// Original cloudflare Vault secret must remain untouched!
	origAfterSaveNew, _, _ := deps.Vault.Resolve(ctx, "vault://connector/cloudflare")
	if origAfterSaveNew.Secret != "cf_timeout_direct_1234567890" {
		t.Fatalf("E5 saveAsNew must not modify original cloudflare secret, got %q", origAfterSaveNew.Secret)
	}
	secNew, _, err := deps.Vault.Resolve(ctx, "vault://connector/cloudflare-2")
	if err != nil || secNew.Secret != "cf_acct_b_other_org_1234567890" {
		t.Fatalf("E5 saveAsNew secret missing in vault://connector/cloudflare-2: err=%v", err)
	}

	// --- ClearConnectorKey: removes Vault key without touching hosts ---
	_ = deps.Store.UpsertHost(ctx, store.HostRecord{
		ID: "keep-host", Name: "KeepHost", Host: "154.49.152.2", Port: 22, Username: "root", CredRef: "vault://hosts/keep-host",
	})
	clearedInbox, err := deps.Settings.ClearConnectorKey("cloudflare-2", "")
	if err != nil {
		t.Fatalf("ClearConnectorKey(cloudflare-2): %v", err)
	}
	if _, _, verr := deps.Vault.Resolve(ctx, "vault://connector/cloudflare-2"); verr == nil {
		t.Fatalf("expected vault://connector/cloudflare-2 deleted")
	}
	for _, it := range clearedInbox.Items {
		if it.ID == "cloudflare-2" {
			t.Fatalf("expected non-builtin cloudflare-2 removed from inbox after ClearConnectorKey")
		}
	}
	if _, err := deps.Store.GetHost(ctx, "keep-host"); err != nil {
		t.Fatalf("ClearConnectorKey must never touch hosts: %v", err)
	}
}

func TestRefreshConnectorHealthCooldownTimeoutAndPassive401(t *testing.T) {
	ctx := context.Background()
	deps := newP2SetupTestDeps(t, true)
	config.SetAllowLoopbackConnectorsForTest(true)
	t.Cleanup(func() { config.SetAllowLoopbackConnectorsForTest(false) })

	var mode atomic.Int32 // 0=200 OK, 1=503 unreachable, 2=401 expired
	var hits atomic.Int32
	nwSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.Header().Set("Content-Type", "application/json")
		switch mode.Load() {
		case 1:
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = w.Write([]byte(`{"error":"upstream maintenance"}`))
		case 2:
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"error":"token expired"}`))
		default:
			_, _ = w.Write([]byte(`{"data":{"email":"arrake@narwhal.test"}}`))
		}
	}))
	defer nwSrv.Close()

	deps.Settings.builtinBaseURLOverrides = map[string]string{
		config.BuiltinConnectorNarwhal: nwSrv.URL,
	}

	// Save Narwhal Cloud key (sets LastVerifiedAt = now)
	res, err := deps.Settings.VerifyAndSaveConnectorKey(VerifyConnectorKeyInput{
		ID:     "narwhal-cloud",
		Secret: "rnm_health_check_key_123456",
	})
	if err != nil || !res.OK {
		t.Fatalf("VerifyAndSaveConnectorKey(narwhal): res=%+v err=%v", res, err)
	}
	hitsAfterSave := hits.Load()

	// 1. RefreshConnectorHealth(force=false) within 12h cooldown -> 0 extra HTTP hits!
	_, err = deps.Settings.RefreshConnectorHealth(false)
	if err != nil {
		t.Fatalf("RefreshConnectorHealth(false): %v", err)
	}
	if hits.Load() != hitsAfterSave {
		t.Fatalf("expected 12h cooldown to skip HTTP call, got %d extra hits", hits.Load()-hitsAfterSave)
	}

	// 2. RefreshConnectorHealth(force=true) on HTTP 503 -> MUST mark "unreachable", NEVER "expired"!
	mode.Store(1)
	inbox503, err := deps.Settings.RefreshConnectorHealth(true)
	if err != nil {
		t.Fatalf("RefreshConnectorHealth(true, 503): %v", err)
	}
	if inbox503.ExpiredCount != 0 {
		t.Fatalf("CRITICAL: 503 must NEVER mark connector expired! got %+v", inbox503)
	}
	for _, it := range inbox503.Items {
		if it.ID == "narwhal-cloud" && it.Status != "unreachable" {
			t.Fatalf("expected narwhal-cloud status=unreachable on 503, got %q", it.Status)
		}
	}

	// 3. RefreshConnectorHealth(force=true) on explicit HTTP 401 -> marks "expired" (expiredCount=1)
	mode.Store(2)
	inbox401, err := deps.Settings.RefreshConnectorHealth(true)
	if err != nil {
		t.Fatalf("RefreshConnectorHealth(true, 401): %v", err)
	}
	if inbox401.ExpiredCount != 1 {
		t.Fatalf("expected expiredCount=1 on explicit 401, got %+v", inbox401)
	}

	// Restore to ready
	mode.Store(0)
	inboxOK, _ := deps.Settings.RefreshConnectorHealth(true)
	if inboxOK.ExpiredCount != 0 {
		t.Fatalf("expected recovered expiredCount=0, got %+v", inboxOK)
	}

	// 4. Passive 401 callback from ConnectorRuntime -> marks connector "expired" immediately, ignores 503!
	rt := agent.NewConnectorRuntime()
	rt.SetAllowLoopbackForTest(true)
	rt.SetOnAuthExpired(func(connectorID string, _ int, reason string) {
		deps.Settings.MarkConnectorExpired(connectorID, reason)
	})

	conn := config.ConnectorConfig{
		ID:           "narwhal-cloud",
		Name:         "Narwhal Cloud",
		BaseURL:      nwSrv.URL,
		AllowedHosts: []string{strings.TrimPrefix(nwSrv.URL, "http://")},
		AuthType:     "bearer",
		SecretRef:    "vault://connector/narwhal-cloud",
		Enabled:      true,
	}

	// 503 via ConnectorRuntime must NOT trigger passive expired!
	mode.Store(1)
	prep503, err := rt.PrepareHTTPCall(deps.Vault, "sess-1", conn, http.MethodGet, "/user/me", nil, nil, nil)
	if err != nil {
		t.Fatalf("PrepareHTTPCall(503): %v", err)
	}
	if _, err := rt.ExecuteHTTPCall(ctx, deps.Vault, conn, prep503); err != nil {
		t.Fatalf("ExecuteHTTPCall(503): %v", err)
	}
	if st := deps.Settings.GetSetupInboxStatus(); st.ExpiredCount != 0 {
		t.Fatalf("passive 503 must NOT mark expired, got %+v", st)
	}

	// 401 via ConnectorRuntime MUST trigger passive expired immediately!
	mode.Store(2)
	prep401, err := rt.PrepareHTTPCall(deps.Vault, "sess-1", conn, http.MethodGet, "/user/me", nil, nil, nil)
	if err != nil {
		t.Fatalf("PrepareHTTPCall(401): %v", err)
	}
	if _, err := rt.ExecuteHTTPCall(ctx, deps.Vault, conn, prep401); err != nil {
		t.Fatalf("ExecuteHTTPCall(401): %v", err)
	}
	stAfter401 := deps.Settings.GetSetupInboxStatus()
	if stAfter401.ExpiredCount != 1 {
		t.Fatalf("expected passive 401 to mark narwhal-cloud expired immediately, got %+v", stAfter401)
	}

	// 5. Verify HTTP Bridge RPC wiring for all 4 new SettingsService RPCs
	handler := NewHTTPHandler(deps, nil)
	token := BridgeTokenOf(handler)
	callBridge := func(method string, payload any) map[string]any {
		raw, _ := json.Marshal(payload)
		req := httptest.NewRequest(http.MethodPost, "/api/rpc/"+method, bytes.NewReader(raw))
		req.Header.Set("Authorization", "Bearer "+token)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("%s HTTP %d: %s", method, rec.Code, rec.Body.String())
		}
		var env struct {
			Result map[string]any `json:"result"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
			t.Fatalf("unmarshal %s: %v", method, err)
		}
		return env.Result
	}

	rpcInbox := callBridge("SettingsService.GetSetupInboxStatus", map[string]any{})
	if rpcInbox["llmReady"] != true {
		t.Fatalf("RPC GetSetupInboxStatus unexpected: %+v", rpcInbox)
	}
	rpcBadFmt := callBridge("SettingsService.VerifyAndSaveConnectorKey", map[string]any{
		"id":     "webshare",
		"secret": "http://u:p@1.2.3.4:8080",
	})
	if rpcBadFmt["outcome"] != "format_error" {
		t.Fatalf("RPC VerifyAndSaveConnectorKey E1 unexpected: %+v", rpcBadFmt)
	}
	rpcCleared := callBridge("SettingsService.ClearConnectorKey", map[string]any{"id": "narwhal-cloud"})
	if rpcCleared["expiredCount"].(float64) != 0 {
		t.Fatalf("RPC ClearConnectorKey unexpected: %+v", rpcCleared)
	}
}

func TestP25OpenOrResumeSetupSessionAuditAndListConnectors(t *testing.T) {
	deps := newP2SetupTestDeps(t, true)
	cfSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/user/tokens/verify":
			_, _ = w.Write([]byte(`{"success":true,"result":{"id":"tok-p25","status":"active"}}`))
		case "/zones":
			_, _ = w.Write([]byte(`{"success":true,"result":[{"name":"ops.example.com"}]}`))
		case "/accounts":
			_, _ = w.Write([]byte(`{"success":true,"result":[{"id":"acc-p25","name":"Arrake CF"}]}`))
		case "/accounts/acc-p25/workers/scripts":
			_, _ = w.Write([]byte(`{"success":true,"result":[]}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer cfSrv.Close()
	deps.Settings.builtinBaseURLOverrides = map[string]string{
		config.BuiltinConnectorCloudflare: cfSrv.URL,
	}

	// 1. SettingsService.ListConnectors immediately surfaces all 3 built-in connectors with full endpoints & playbookSkill
	conns := deps.Settings.ListConnectors()
	if len(conns) != 3 {
		t.Fatalf("expected 3 default-visible built-in connectors, got %d", len(conns))
	}
	for _, c := range conns {
		if !c.Builtin || c.PlaybookSkill == "" || len(c.Endpoints) < 6 || c.HealthStatus != "unconfigured" {
			t.Fatalf("unexpected built-in connector in ListConnectors: %+v", c)
		}
	}

	// 2. OpenOrResumeSetupSession via HTTP Bridge (first call creates session + 1 active setup_wizard_card)
	handler := NewHTTPHandler(deps, nil)
	token := BridgeTokenOf(handler)
	callRPC := func(method string, payload any) []byte {
		raw, _ := json.Marshal(payload)
		req := httptest.NewRequest(http.MethodPost, "/api/rpc/"+method, bytes.NewReader(raw))
		req.Header.Set("Authorization", "Bearer "+token)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("%s HTTP %d: %s", method, rec.Code, rec.Body.String())
		}
		return rec.Body.Bytes()
	}

	var firstEnv struct {
		Result OpenSetupSessionResult `json:"result"`
	}
	if err := json.Unmarshal(callRPC("AgentService.OpenOrResumeSetupSession", OpenSetupSessionInput{
		TargetKind: "connector",
		TargetID:   "cloudflare",
		Mode:       "setup",
		Locale:     "zh-CN",
	}), &firstEnv); err != nil {
		t.Fatalf("unmarshal first OpenOrResumeSetupSession: %v", err)
	}
	r1 := firstEnv.Result
	if !r1.Created || r1.Resumed || r1.SetupKey != "setup:connector:cloudflare" ||
		r1.Session.Session.Category != "setup" || r1.Session.Session.Title != "[配置] Cloudflare" || len(r1.Session.Messages) != 1 {
		t.Fatalf("unexpected first setup session result: %+v", r1)
	}

	// 3. Second call with exact same (connector, cloudflare, setup) resumes SAME session with 0 duplicate cards!
	var secondEnv struct {
		Result OpenSetupSessionResult `json:"result"`
	}
	if err := json.Unmarshal(callRPC("AgentService.OpenOrResumeSetupSession", OpenSetupSessionInput{
		TargetKind: "connector",
		TargetID:   "cloudflare",
		Mode:       "setup",
		Locale:     "zh-CN",
	}), &secondEnv); err != nil {
		t.Fatalf("unmarshal second OpenOrResumeSetupSession: %v", err)
	}
	r2 := secondEnv.Result
	if r2.Created || !r2.Resumed || r2.SessionID != r1.SessionID || len(r2.Session.Messages) != 1 {
		t.Fatalf("Option A idempotency broken: r1=%s (msgs=%d) r2=%+v", r1.SessionID, len(r1.Session.Messages), r2)
	}

	// 4. VerifyAndSaveConnectorKey with sessionId marks active card completed & appends sanitized audit note (0 plaintext secret!)
	const rawCFSecret = "cf_p25_super_secret_token_99887766"
	verifyRes, err := deps.Settings.VerifyAndSaveConnectorKey(VerifyConnectorKeyInput{
		ID:        "cloudflare",
		Secret:    rawCFSecret,
		SessionID: r1.SessionID,
	})
	if err != nil || !verifyRes.OK || verifyRes.Outcome != "saved" {
		t.Fatalf("VerifyAndSaveConnectorKey with sessionId failed: res=%+v err=%v", verifyRes, err)
	}
	detailAfterSave, err := deps.AgentSvc.GetSession(r1.SessionID)
	if err != nil || len(detailAfterSave.Messages) != 2 {
		t.Fatalf("expected 2 messages (completed wizard card + audit note), got len=%d err=%v", len(detailAfterSave.Messages), err)
	}
	detailJSON, _ := json.Marshal(detailAfterSave)
	if strings.Contains(string(detailJSON), rawCFSecret) {
		t.Fatalf("CRITICAL: plaintext API key leaked into setup session history!")
	}
	cardMap, _ := detailAfterSave.Messages[0].Parts[0].Result.(map[string]any)
	if cardMap["status"] != "completed" || cardMap["outcome"] != "saved" {
		t.Fatalf("expected wizard card marked completed/saved, got %+v", cardMap)
	}

	// 5. Re-opening with mode="rotate" resumes SAME session and appends a fresh active card while preserving history!
	r3, err := deps.AgentSvc.OpenOrResumeSetupSession(OpenSetupSessionInput{
		TargetKind: "connector",
		TargetID:   "cloudflare",
		Mode:       "rotate",
		Locale:     "zh-CN",
	})
	if err != nil || r3.Created || !r3.Resumed || r3.SessionID != r1.SessionID || len(r3.Session.Messages) != 3 {
		t.Fatalf("expected rotate resume to append fresh card (3 msgs total), got %+v err=%v", r3, err)
	}

	// 6. ClearConnectorKey with sessionId marks active card cleared & appends sanitized audit note
	if _, err := deps.Settings.ClearConnectorKey("cloudflare", r1.SessionID); err != nil {
		t.Fatalf("ClearConnectorKey(sessionId): %v", err)
	}
	detailAfterClear, err := deps.AgentSvc.GetSession(r1.SessionID)
	if err != nil || len(detailAfterClear.Messages) != 4 {
		t.Fatalf("expected 4 messages after clear audit, got len=%d err=%v", len(detailAfterClear.Messages), err)
	}
	lastCardMap, _ := detailAfterClear.Messages[2].Parts[0].Result.(map[string]any)
	if lastCardMap["status"] != "cleared" {
		t.Fatalf("expected rotated active card marked cleared, got %+v", lastCardMap)
	}

	// 7. AgentService.ListSessions(category="setup") surfaces the reusable setup session
	setupSessions, err := deps.AgentSvc.ListSessions(agent.SessionFilter{Category: "setup"})
	if err != nil || len(setupSessions) != 1 || setupSessions[0].ID != r1.SessionID {
		t.Fatalf("expected 1 setup session in ListSessions(category=setup), got %+v err=%v", setupSessions, err)
	}
}

func TestNormalizeLoopbackProxyListenAndNilVaultHealthRefresh(t *testing.T) {
	cases := map[string]string{
		"0.0.0.0:7897":        "127.0.0.1:7897",
		"[::]:7897":           "127.0.0.1:7897",
		"http://0.0.0.0:7897": "http://127.0.0.1:7897",
		"127.0.0.1:7897":      "127.0.0.1:7897",
	}
	for in, want := range cases {
		if got := normalizeLoopbackProxyListen(in); got != want {
			t.Fatalf("normalizeLoopbackProxyListen(%q) = %q, want %q", in, got, want)
		}
	}

	svc := &SettingsService{deps: &Deps{}}
	if _, err := svc.RefreshConnectorHealth(true); err == nil {
		t.Fatalf("expected error instead of panic when Vault is nil")
	}
}
