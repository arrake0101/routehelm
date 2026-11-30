package netsec

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sync/atomic"
	"testing"
	"time"
)

func TestIsDisallowedIPBypassRanges(t *testing.T) {
	disallowed := []string{
		"127.0.0.1",
		"10.0.0.1",
		"172.16.0.1",
		"192.168.1.1",
		"169.254.169.254",
		"100.64.0.1",
		"198.18.0.1",
		"198.19.0.13",
		"240.0.0.1",
		"0.0.0.0",
		"::1",
		"fe80::1",
		"fc00::1",
		"fc00::13",
		"fd12::1",
		"64:ff9b::169.254.169.254", // NAT64
		"2002:a9fe:a9fe::1",        // 6to4
		"2001:0000:4136:e378::1",   // Teredo
		"::127.0.0.1",              // IPv4-compatible IPv6
		"::ffff:127.0.0.1",         // IPv4-mapped IPv6
		"::ffff:198.19.0.13",       // IPv4-mapped Fake-IP
	}
	for _, raw := range disallowed {
		ip := net.ParseIP(raw)
		if ip == nil {
			t.Fatalf("failed to parse test IP %q", raw)
		}
		if !IsDisallowedIP(ip) {
			t.Errorf("expected IsDisallowedIP(%s) == true", raw)
		}
	}

	allowed := []string{
		"1.1.1.1",
		"8.8.8.8",
		"93.184.216.34",
		"2606:4700:4700::1111",
	}
	for _, raw := range allowed {
		ip := net.ParseIP(raw)
		if ip == nil {
			t.Fatalf("failed to parse test IP %q", raw)
		}
		if IsDisallowedIP(ip) {
			t.Errorf("expected IsDisallowedIP(%s) == false", raw)
		}
	}
}

func TestStripSensitiveHeadersOnRedirect(t *testing.T) {
	// Cross-host redirect must strip Authorization, X-Api-Key, Cookie, AND extra custom Vault headers
	prevReq, _ := http.NewRequest("GET", "https://api-a.example.com/start", nil)
	nextReq, _ := http.NewRequest("GET", "https://api-b.example.com/hop", nil)
	nextReq.Header.Set("Authorization", "Bearer secret")
	nextReq.Header.Set("X-Api-Key", "anth-secret")
	nextReq.Header.Set("Cookie", "sid=secret")
	nextReq.Header.Set("X-Custom-Vault", "tok-secret")
	nextReq.Header.Set("Accept", "application/json")

	StripSensitiveHeadersOnRedirect(nextReq, []*http.Request{prevReq}, []string{"X-Custom-Vault"})
	for _, h := range []string{"Authorization", "X-Api-Key", "Cookie", "X-Custom-Vault"} {
		if got := nextReq.Header.Get(h); got != "" {
			t.Errorf("cross-host redirect kept sensitive header %s=%q", h, got)
		}
	}
	if got := nextReq.Header.Get("Accept"); got != "application/json" {
		t.Errorf("expected benign Accept header preserved, got %q", got)
	}

	// Same-host HTTPS -> HTTP downgrade must ALSO strip sensitive headers!
	prevHTTPS, _ := http.NewRequest("GET", "https://api-a.example.com/start", nil)
	nextHTTP, _ := http.NewRequest("GET", "http://api-a.example.com/downgrade", nil)
	nextHTTP.Header.Set("Authorization", "Bearer secret")
	nextHTTP.Header.Set("X-Custom-Vault", "tok-secret")
	StripSensitiveHeadersOnRedirect(nextHTTP, []*http.Request{prevHTTPS}, []string{"X-Custom-Vault"})
	if nextHTTP.Header.Get("Authorization") != "" || nextHTTP.Header.Get("X-Custom-Vault") != "" {
		t.Errorf("HTTPS->HTTP downgrade failed to strip sensitive headers: %+v", nextHTTP.Header)
	}

	// Same-origin HTTPS -> HTTPS should preserve headers
	sameNext, _ := http.NewRequest("GET", "https://api-a.example.com/next", nil)
	sameNext.Header.Set("Authorization", "Bearer keep")
	StripSensitiveHeadersOnRedirect(sameNext, []*http.Request{prevHTTPS}, nil)
	if sameNext.Header.Get("Authorization") != "Bearer keep" {
		t.Errorf("same-origin HTTPS redirect unexpectedly stripped Authorization")
	}
}

func TestValidatePublicHostAdversarial(t *testing.T) {
	blocked := []string{
		"",
		"localhost",
		"sub.localhost",
		"foo.local",
		"foo.internal",
		"foo.lan",
		"foo.home.arpa",
		"foo.localdomain",
		"intranet",
		"metadata",
		"127.0.0.1",
		"10.0.0.1",
		"169.254.169.254",
		"198.18.0.1",
		"198.19.0.13",
		"::ffff:198.19.0.13",
		"[::ffff:198.19.0.13]",
		"fc00::1",
		"fc00::13",
		"fd12::1",
		"fe80::1%eth0",
		"[fe80::1%25eth0]",
		"0177.0.0.1",
		"127.1",
		"2130706433",
		"0x7f000001",
		"0x7f.0.0.1",
		"198.19.0.013",
		"foo.a1",
		"198.19.0.a1",
		"sub.xn--",
		"*.example.com",
		"bad..example.com",
		".example.com",
	}
	for _, host := range blocked {
		err := ValidatePublicHost(host, false)
		if !errors.Is(err, ErrSSRFBlocked) {
			t.Errorf("ValidatePublicHost(%q, false): expected ErrSSRFBlocked, got %v", host, err)
		}
	}

	allowed := []string{
		"api.fuckip.me",
		"petstore.swagger.io",
		"api.example.com",
		"api.example.com.",
		"sub.xn--p1ai",
		"1.1.1.1",
		"2606:4700:4700::1111",
	}
	for _, host := range allowed {
		if err := ValidatePublicHost(host, false); err != nil {
			t.Errorf("ValidatePublicHost(%q, false): expected allowed, got %v", host, err)
		}
	}
}

func TestFilterResolvedIPsAndFakeIPPolicy(t *testing.T) {
	parseIPs := func(raws ...string) []net.IP {
		out := make([]net.IP, 0, len(raws))
		for _, r := range raws {
			ip := net.ParseIP(r)
			if ip == nil {
				t.Fatalf("bad IP literal in test: %q", r)
			}
			out = append(out, ip)
		}
		return out
	}

	// 1. Validated public domain resolving to Clash/sing-box TUN Fake-IP v4 -> ALLOWED
	got, err := filterResolvedIPs("api.fuckip.me", parseIPs("198.19.0.13"), false)
	if err != nil || len(got) != 1 || got[0].String() != "198.19.0.13" {
		t.Fatalf("expected Fake-IP v4 allowed for public domain, got %v err=%v", got, err)
	}

	// 2. Dual-stack TUN Fake-IP [198.19.0.13, fc00::13] (in either order) -> skips fc00::13, dials 198.19.0.13
	for _, pair := range [][]string{
		{"198.19.0.13", "fc00::13"},
		{"fc00::13", "198.19.0.13"},
	} {
		got, err := filterResolvedIPs("api.fuckip.me", parseIPs(pair...), false)
		if err != nil || len(got) != 1 || got[0].String() != "198.19.0.13" {
			t.Fatalf("dual-stack %v: expected only [198.19.0.13], got %v err=%v", pair, got, err)
		}
	}

	// 3. Mixed Fake-IP + hard-blocked IP -> MUST REJECT!
	mixedBlocked := [][]string{
		{"198.19.0.13", "127.0.0.1"},
		{"198.19.0.13", "169.254.169.254"},
		{"198.19.0.13", "10.0.0.1"},
		{"198.19.0.13", "192.168.1.1"},
		{"198.19.0.13", "172.16.0.1"},
		{"198.19.0.13", "::1"},
		{"198.19.0.13", "fd12::1"},
		{"198.19.0.13", "fe80::1"},
		{"198.19.0.13", "64:ff9b::169.254.169.254"},
		// Standalone ULA (even inside fc00::/18) without paired 198.18/15 Fake-IP v4 -> MUST REJECT!
		{"fc00::1"},
		{"fc00::13"},
		{"fd12::1"},
		{"93.184.216.34", "fc00::13"},
	}
	for _, list := range mixedBlocked {
		got, err := filterResolvedIPs("api.fuckip.me", parseIPs(list...), false)
		if !errors.Is(err, ErrSSRFBlocked) {
			t.Errorf("expected ErrSSRFBlocked for api.fuckip.me -> %v, got addrs=%v err=%v", list, got, err)
		}
	}

	// 4. Local / single-label / literal hosts MUST NEVER be allowed even if resolving to 198.19.0.13!
	for _, host := range []string{"198.19.0.13", "localhost", "foo.local", "foo.internal", "foo.lan", "foo.localdomain", "intranet"} {
		if _, err := filterResolvedIPs(host, parseIPs("198.19.0.13"), false); !errors.Is(err, ErrSSRFBlocked) {
			t.Errorf("filterResolvedIPs(%q -> 198.19.0.13): expected ErrSSRFBlocked, got %v", host, err)
		}
		dialFn := safeDialContextWithLookup(false, &net.Dialer{Timeout: time.Second}, func(_ context.Context, _ string) ([]net.IPAddr, error) {
			return []net.IPAddr{{IP: net.ParseIP("198.19.0.13")}}, nil
		})
		if _, err := dialFn(context.Background(), "tcp", net.JoinHostPort(host, "443")); !errors.Is(err, ErrSSRFBlocked) {
			t.Errorf("SafeDialContext(%q -> 198.19.0.13): expected ErrSSRFBlocked, got %v", host, err)
		}
	}
}

func TestSafeHTTPClientWithProxyForwardingAndSSRFGuards(t *testing.T) {
	var proxyHits atomic.Int32
	var hop2Auth atomic.Value
	var hop2Custom atomic.Value
	var hop2Accept atomic.Value

	// Mock desktop HTTP proxy server (handles absolute-form proxy requests)
	proxySrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		proxyHits.Add(1)
		switch r.URL.Host + r.URL.Path {
		case "api.fuckip.me/openapi.yaml":
			w.Header().Set("Content-Type", "application/yaml")
			_, _ = w.Write([]byte("openapi: 3.0.3\ninfo:\n  title: FuckIP\n"))
		case "api.fuckip.me/offline-dns":
			w.Header().Set("Content-Type", "text/plain")
			_, _ = w.Write([]byte("proxied-without-local-dns"))
		case "api.fuckip.me/redir-metadata":
			http.Redirect(w, r, "http://169.254.169.254/latest/meta-data/", http.StatusFound)
		case "api.fuckip.me/redir-fakeip-literal":
			http.Redirect(w, r, "https://198.19.0.13/secret", http.StatusFound)
		case "api-a.example.com/redir-cross":
			http.Redirect(w, r, "http://api-b.example.com/final", http.StatusFound)
		case "api-b.example.com/final":
			hop2Auth.Store(r.Header.Get("Authorization"))
			hop2Custom.Store(r.Header.Get("X-Vault-Custom"))
			hop2Accept.Store(r.Header.Get("Accept"))
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte("hop2-ok"))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer proxySrv.Close()

	proxyURL, err := url.Parse(proxySrv.URL)
	if err != nil {
		t.Fatalf("parse proxy URL: %v", err)
	}
	fixedProxy := func(_ *http.Request) (*url.URL, error) { return proxyURL, nil }

	dnsTable := map[string][]net.IPAddr{
		"api.fuckip.me":     {{IP: net.ParseIP("198.19.0.13")}, {IP: net.ParseIP("fc00::13")}},
		"api-a.example.com": {{IP: net.ParseIP("93.184.216.34")}},
		"api-b.example.com": {{IP: net.ParseIP("93.184.216.35")}},
		"rebind.evil.com":   {{IP: net.ParseIP("127.0.0.1")}},
		"mixed.evil.com":    {{IP: net.ParseIP("198.19.0.13")}, {IP: net.ParseIP("169.254.169.254")}},
		"ula.evil.com":      {{IP: net.ParseIP("fc00::1")}},
	}
	mockLookup := func(_ context.Context, host string) ([]net.IPAddr, error) {
		if addrs, ok := dnsTable[host]; ok {
			return addrs, nil
		}
		return nil, &net.DNSError{Err: "no such host", Name: host, IsNotFound: true}
	}

	client := newSafeHTTPClientWithHooks(10*time.Second, false, []string{"X-Vault-Custom"}, nil, fixedProxy, mockLookup)
	defer client.CloseIdleConnections()

	// A. Public domain resolving to dual-stack Fake-IP -> succeeds via proxy
	resp, err := client.Get("http://api.fuckip.me/openapi.yaml")
	if err != nil {
		t.Fatalf("expected proxied request for Fake-IP domain to succeed, got %v", err)
	}
	body, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != 200 || string(body) == "" {
		t.Fatalf("unexpected proxied response: status=%d body=%q", resp.StatusCode, string(body))
	}

	// B. Public domain when local DNS fails (proxy-only environment) -> succeeds via proxy
	clientNoDNS := newSafeHTTPClientWithHooks(10*time.Second, false, nil, nil, fixedProxy, func(_ context.Context, host string) ([]net.IPAddr, error) {
		return nil, &net.DNSError{Err: "local dns unreachable", Name: host}
	})
	defer clientNoDNS.CloseIdleConnections()
	respB, err := clientNoDNS.Get("http://api.fuckip.me/offline-dns")
	if err != nil {
		t.Fatalf("expected proxy forwarding when local DNS fails, got %v", err)
	}
	bodyB, _ := io.ReadAll(respB.Body)
	_ = respB.Body.Close()
	if string(bodyB) != "proxied-without-local-dns" {
		t.Fatalf("unexpected bodyB: %q", string(bodyB))
	}

	// C. Hard-blocked DNS targets MUST be blocked BEFORE contacting proxy!
	hitsBefore := proxyHits.Load()
	for _, blockedURL := range []string{
		"http://rebind.evil.com/secret",
		"http://mixed.evil.com/secret",
		"http://ula.evil.com/secret",
		"https://198.19.0.13/openapi.yaml",
		"http://127.0.0.1:8080/secret",
		"http://foo.local/secret",
		"http://foo.internal/secret",
		"http://intranet/secret",
	} {
		if _, err := client.Get(blockedURL); !errors.Is(err, ErrSSRFBlocked) {
			t.Errorf("GET %s: expected ErrSSRFBlocked, got %v", blockedURL, err)
		}
	}
	if proxyHits.Load() != hitsBefore {
		t.Fatalf("proxy should NEVER have been contacted for SSRF-blocked targets (hits before=%d after=%d)", hitsBefore, proxyHits.Load())
	}

	// D. Redirect from proxied public URL to metadata IP or literal Fake-IP MUST be blocked!
	for _, redirURL := range []string{
		"http://api.fuckip.me/redir-metadata",
		"http://api.fuckip.me/redir-fakeip-literal",
	} {
		if _, err := client.Get(redirURL); !errors.Is(err, ErrSSRFBlocked) {
			t.Errorf("GET %s: expected redirect blocked with ErrSSRFBlocked, got %v", redirURL, err)
		}
	}

	// E. Cross-host redirect through proxy MUST strip sensitive & custom Vault headers!
	req, _ := http.NewRequest(http.MethodGet, "http://api-a.example.com/redir-cross", nil)
	req.Header.Set("Authorization", "Bearer super-secret")
	req.Header.Set("X-Vault-Custom", "vault-injected-tok")
	req.Header.Set("Accept", "application/json")
	respE, err := client.Do(req)
	if err != nil {
		t.Fatalf("cross-host redirect via proxy failed: %v", err)
	}
	_ = respE.Body.Close()
	if got := hop2Auth.Load(); got != "" {
		t.Errorf("expected Authorization stripped on cross-host proxied redirect, got %q", got)
	}
	if got := hop2Custom.Load(); got != "" {
		t.Errorf("expected X-Vault-Custom stripped on cross-host proxied redirect, got %q", got)
	}
	if got := hop2Accept.Load(); got != "application/json" {
		t.Errorf("expected benign Accept preserved, got %q", got)
	}

	// F. allowLoopback=true MUST bypass proxy completely (for local test fixtures)
	localSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("direct-local"))
	}))
	defer localSrv.Close()
	brokenProxy := func(_ *http.Request) (*url.URL, error) {
		return url.Parse("http://127.0.0.1:1")
	}
	loopClient := newSafeHTTPClientWithHooks(5*time.Second, true, nil, nil, brokenProxy, nil)
	defer loopClient.CloseIdleConnections()
	respF, err := loopClient.Get(localSrv.URL)
	if err != nil {
		t.Fatalf("allowLoopback=true must ignore proxy, got %v", err)
	}
	bodyF, _ := io.ReadAll(respF.Body)
	_ = respF.Body.Close()
	if string(bodyF) != "direct-local" {
		t.Fatalf("unexpected local response: %q", string(bodyF))
	}
}

func TestDesktopProxyResolutionAndLoopbackBypass(t *testing.T) {
	t.Setenv("HTTP_PROXY", "http://127.0.0.1:7890")
	t.Setenv("HTTPS_PROXY", "http://127.0.0.1:7891")
	t.Setenv("ALL_PROXY", "")
	t.Setenv("NO_PROXY", "direct.example.com,.bypass.io,*.wildcard.test")

	// Local Magpie & Ollama MUST ALWAYS bypass proxy
	for _, localURL := range []string{
		"http://127.0.0.1:3425/v1/models",
		"http://127.0.0.1:11434/api/tags",
		"http://localhost:3425/v1/chat/completions",
		"http://[::1]:3425/v1/models",
	} {
		req, _ := http.NewRequest(http.MethodGet, localURL, nil)
		pu, err := ResolveDesktopProxy(req)
		if err != nil || pu != nil {
			t.Errorf("ResolveDesktopProxy(%s): expected nil proxy (loopback bypass), got %v err=%v", localURL, pu, err)
		}
	}

	// NO_PROXY respected (exact, dot-suffix, and *.wildcard forms)
	for _, npURL := range []string{
		"https://direct.example.com/a",
		"https://sub.bypass.io/b",
		"https://api.wildcard.test/c",
	} {
		req, _ := http.NewRequest(http.MethodGet, npURL, nil)
		pu, err := ResolveDesktopProxy(req)
		if err != nil || pu != nil {
			t.Errorf("ResolveDesktopProxy(%s): expected NO_PROXY bypass, got %v err=%v", npURL, pu, err)
		}
	}

	// Public HTTPS uses HTTPS_PROXY; public HTTP uses HTTP_PROXY
	reqHTTPS, _ := http.NewRequest(http.MethodGet, "https://api.fuckip.me/openapi.yaml", nil)
	if pu, err := ResolveDesktopProxy(reqHTTPS); err != nil || pu == nil || pu.String() != "http://127.0.0.1:7891" {
		t.Errorf("expected HTTPS_PROXY http://127.0.0.1:7891, got %v err=%v", pu, err)
	}
	reqHTTP, _ := http.NewRequest(http.MethodGet, "http://api.fuckip.me/openapi.yaml", nil)
	if pu, err := ResolveDesktopProxy(reqHTTP); err != nil || pu == nil || pu.String() != "http://127.0.0.1:7890" {
		t.Errorf("expected HTTP_PROXY http://127.0.0.1:7890, got %v err=%v", pu, err)
	}

	// Windows ProxyServer parser & ProxyOverride matcher
	if pu, err := parseWindowsProxyServer("127.0.0.1:7890", "https"); err != nil || pu == nil || pu.String() != "http://127.0.0.1:7890" {
		t.Errorf("single ProxyServer parse failed: %v %v", pu, err)
	}
	if pu, err := parseWindowsProxyServer("http=127.0.0.1:7890;https=127.0.0.1:7892;socks=127.0.0.1:7891", "https"); err != nil || pu == nil || pu.String() != "http://127.0.0.1:7892" {
		t.Errorf("scheme-map https parse failed: %v %v", pu, err)
	}
	if pu, err := parseWindowsProxyServer("socks=127.0.0.1:7891", "https"); err != nil || pu == nil || pu.String() != "socks5://127.0.0.1:7891" {
		t.Errorf("socks fallback parse failed: %v %v", pu, err)
	}
	if pu, err := parseWindowsProxyServer("socks=socks://127.0.0.1:7891", "https"); err != nil || pu == nil || pu.String() != "socks5://127.0.0.1:7891" {
		t.Errorf("socks:// scheme normalization parse failed: %v %v", pu, err)
	}
	override := "localhost;127.*;10.*;192.168.*;*.local;<local>"
	if !windowsProxyOverrideMatches("127.0.0.1", override) || !windowsProxyOverrideMatches("foo.local", override) || !windowsProxyOverrideMatches("intranet", override) {
		t.Errorf("expected ProxyOverride to match local/intranet entries")
	}
	if windowsProxyOverrideMatches("api.fuckip.me", override) {
		t.Errorf("expected ProxyOverride NOT to match api.fuckip.me")
	}
}
