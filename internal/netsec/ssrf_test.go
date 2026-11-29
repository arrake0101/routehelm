package netsec

import (
	"net"
	"net/http"
	"testing"
)

func TestIsDisallowedIPBypassRanges(t *testing.T) {
	disallowed := []string{
		"127.0.0.1",
		"10.0.0.1",
		"172.16.0.1",
		"192.168.1.1",
		"169.254.169.254",
		"100.64.0.1",
		"240.0.0.1",
		"0.0.0.0",
		"::1",
		"fe80::1",
		"fc00::1",
		"64:ff9b::169.254.169.254", // NAT64
		"2002:a9fe:a9fe::1",        // 6to4
		"2001:0000:4136:e378::1",   // Teredo
		"::127.0.0.1",              // IPv4-compatible IPv6
		"::ffff:127.0.0.1",         // IPv4-mapped IPv6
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

func TestValidatePublicHostRejectsIPv6Zone(t *testing.T) {
	if err := ValidatePublicHost("fe80::1%eth0", false); err == nil {
		t.Fatalf("expected ValidatePublicHost to reject IPv6 link-local with zone ID")
	}
	if err := ValidatePublicHost("[fe80::1%25eth0]", false); err == nil {
		t.Fatalf("expected ValidatePublicHost to reject bracketed IPv6 with percent-encoded zone ID")
	}
}
