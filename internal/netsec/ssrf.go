package netsec

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"time"
	"unicode"
)

var ErrSSRFBlocked = errors.New("ssrf blocked: target host or IP is not a public routable address")

var disallowedPrefixes = mustParsePrefixes(
	"0.0.0.0/8",          // RFC 1122 "this network"
	"10.0.0.0/8",         // RFC 1918 private
	"100.64.0.0/10",      // RFC 6598 CGNAT
	"127.0.0.0/8",        // Loopback
	"169.254.0.0/16",     // Link-local / cloud metadata
	"172.16.0.0/12",      // RFC 1918 private
	"192.0.0.0/24",       // IETF protocol assignments
	"192.0.2.0/24",       // TEST-NET-1
	"192.168.0.0/16",     // RFC 1918 private
	"198.18.0.0/15",      // Benchmarking
	"198.51.100.0/24",    // TEST-NET-2
	"203.0.113.0/24",     // TEST-NET-3
	"224.0.0.0/4",        // Multicast
	"240.0.0.0/4",        // Reserved / future use (includes 255.255.255.255)
	"::/128",             // Unspecified
	"::1/128",            // Loopback
	"::/96",              // Deprecated IPv4-compatible IPv6
	"::ffff:0:0/96",      // IPv4-mapped IPv6
	"64:ff9b::/96",       // RFC 6052 NAT64 well-known prefix
	"64:ff9b:1::/48",     // RFC 8215 NAT64 local-use prefix
	"100::/64",           // RFC 6666 discard-only
	"2001::/32",          // RFC 4380 Teredo tunneling
	"2001:2::/48",        // Benchmarking
	"2001:db8::/32",      // Documentation
	"2002::/16",          // RFC 3056 6to4 tunneling
	"fc00::/7",           // Unique local IPv6
	"fe80::/10",          // Link-local IPv6
	"fec0::/10",          // Deprecated site-local IPv6
	"ff00::/8",           // Multicast IPv6
)

func mustParsePrefixes(cidrs ...string) []netip.Prefix {
	out := make([]netip.Prefix, 0, len(cidrs))
	for _, c := range cidrs {
		out = append(out, netip.MustParsePrefix(c))
	}
	return out
}

// IsDisallowedIP returns true for loopback, private, link-local, metadata, reserved,
// multicast, CGNAT, and IPv6 transition/encapsulation prefixes (NAT64, 6to4, Teredo, IPv4-compat).
func IsDisallowedIP(ip net.IP) bool {
	if ip == nil {
		return true
	}
	addr, ok := netip.AddrFromSlice(ip)
	if !ok {
		return true
	}
	return IsDisallowedAddr(addr)
}

// IsDisallowedAddr checks a netip.Addr (unmapping IPv4-in-IPv6 first).
func IsDisallowedAddr(addr netip.Addr) bool {
	if !addr.IsValid() {
		return true
	}
	addr = addr.Unmap()
	if addr.IsLoopback() || addr.IsPrivate() || addr.IsLinkLocalUnicast() ||
		addr.IsLinkLocalMulticast() || addr.IsMulticast() || addr.IsUnspecified() ||
		addr.IsInterfaceLocalMulticast() {
		return true
	}
	for _, p := range disallowedPrefixes {
		if p.Contains(addr) {
			return true
		}
	}
	// Check embedded IPv4 inside IPv6 transition schemes just in case.
	if addr.Is6() {
		b := addr.As16()
		// 64:ff9b::/96 (already blocked above) and 2002::/16 (already blocked above)
		_ = b
	}
	return !addr.IsGlobalUnicast()
}

// ValidatePublicHost rejects wildcards, localhost/internal suffixes, and non-public IP literals.
func ValidatePublicHost(rawHost string, allowLoopback bool) error {
	h := strings.ToLower(strings.TrimSpace(rawHost))
	h = strings.TrimPrefix(h, "[")
	h = strings.TrimSuffix(h, "]")
	h = strings.TrimSuffix(h, ".")
	if h == "" {
		return fmt.Errorf("%w: host cannot be empty", ErrSSRFBlocked)
	}
	if strings.ContainsAny(h, "* \t\r\n/\\@?#%") {
		return fmt.Errorf("%w: invalid host %q", ErrSSRFBlocked, rawHost)
	}
	if h == "localhost" || strings.HasSuffix(h, ".localhost") {
		if allowLoopback {
			return nil
		}
		return fmt.Errorf("%w: localhost is forbidden", ErrSSRFBlocked)
	}
	if strings.HasSuffix(h, ".local") || strings.HasSuffix(h, ".internal") || strings.HasSuffix(h, ".home.arpa") {
		return fmt.Errorf("%w: private/local hostname %q is forbidden", ErrSSRFBlocked, rawHost)
	}
	if ip := net.ParseIP(h); ip != nil {
		if allowLoopback && ip.IsLoopback() {
			return nil
		}
		if IsDisallowedIP(ip) {
			return fmt.Errorf("%w: IP address %s is forbidden", ErrSSRFBlocked, ip.String())
		}
	}
	return nil
}

// ValidatePublicURL validates an http/https URL, rejects control chars and embedded credentials,
// and enforces public-host SSRF rules unless allowLoopback is true.
func ValidatePublicURL(rawURL string, allowLoopback bool) (*url.URL, error) {
	s := strings.TrimSpace(rawURL)
	if s == "" {
		return nil, fmt.Errorf("%w: url cannot be empty", ErrSSRFBlocked)
	}
	for _, r := range s {
		if r < 0x20 || r == 0x7f || unicode.IsSpace(r) {
			return nil, fmt.Errorf("%w: url contains invalid whitespace or control character", ErrSSRFBlocked)
		}
	}
	u, err := url.Parse(s)
	if err != nil {
		return nil, fmt.Errorf("invalid url: %w", err)
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" {
		return nil, fmt.Errorf("url must use http:// or https:// scheme")
	}
	if u.User != nil {
		return nil, fmt.Errorf("url must not contain embedded userinfo credentials")
	}
	host := u.Hostname()
	if host == "" {
		return nil, fmt.Errorf("url missing hostname")
	}
	if err := ValidatePublicHost(host, allowLoopback); err != nil {
		return nil, err
	}
	return u, nil
}

// DefaultSensitiveHeaders lists auth headers stripped on cross-host redirects or https->http downgrades.
var DefaultSensitiveHeaders = []string{
	"Authorization",
	"Proxy-Authorization",
	"Cookie",
	"X-Api-Key",
	"X-Auth-Token",
	"X-Amz-Security-Token",
}

// StripSensitiveHeadersOnRedirect strips auth headers when redirecting across host/port or downgrading https -> http.
func StripSensitiveHeadersOnRedirect(req *http.Request, via []*http.Request, extraSensitiveHeaders []string) {
	if req == nil || len(via) == 0 {
		return
	}
	prev := via[len(via)-1]
	if prev == nil || prev.URL == nil || req.URL == nil {
		return
	}
	crossHost := !strings.EqualFold(req.URL.Host, prev.URL.Host)
	downgrade := strings.EqualFold(prev.URL.Scheme, "https") && !strings.EqualFold(req.URL.Scheme, "https")
	if !crossHost && !downgrade {
		return
	}
	for _, h := range DefaultSensitiveHeaders {
		req.Header.Del(h)
	}
	for _, h := range extraSensitiveHeaders {
		if trimmed := strings.TrimSpace(h); trimmed != "" {
			req.Header.Del(trimmed)
		}
	}
}

// SafeDialContext resolves DNS, rejects disallowed IPs (preventing DNS rebinding), and connects to the validated IP.
func SafeDialContext(allowLoopback bool, dialer *net.Dialer) func(ctx context.Context, network, addr string) (net.Conn, error) {
	if dialer == nil {
		dialer = &net.Dialer{Timeout: 10 * time.Second, KeepAlive: 15 * time.Second}
	}
	return func(ctx context.Context, network, addr string) (net.Conn, error) {
		host, port, err := net.SplitHostPort(addr)
		if err != nil {
			return nil, fmt.Errorf("%w: invalid dial address %q", ErrSSRFBlocked, addr)
		}
		if err := ValidatePublicHost(host, allowLoopback); err != nil {
			return nil, err
		}
		ips, err := net.DefaultResolver.LookupIPAddr(ctx, host)
		if err != nil {
			return nil, err
		}
		if len(ips) == 0 {
			return nil, fmt.Errorf("%w: host %q resolved to no IP addresses", ErrSSRFBlocked, host)
		}
		var validIPs []net.IP
		for _, ipAddr := range ips {
			if allowLoopback && ipAddr.IP.IsLoopback() {
				validIPs = append(validIPs, ipAddr.IP)
				continue
			}
			if IsDisallowedIP(ipAddr.IP) {
				return nil, fmt.Errorf("%w: host %q resolved to disallowed IP %s", ErrSSRFBlocked, host, ipAddr.IP.String())
			}
			validIPs = append(validIPs, ipAddr.IP)
		}
		var lastErr error
		for _, ip := range validIPs {
			conn, derr := dialer.DialContext(ctx, network, net.JoinHostPort(ip.String(), port))
			if derr == nil {
				return conn, nil
			}
			lastErr = derr
		}
		if lastErr != nil {
			return nil, lastErr
		}
		return nil, fmt.Errorf("%w: failed to connect to %q", ErrSSRFBlocked, host)
	}
}

// NewSafeHTTPClient builds a short-lived SSRF-hardened *http.Client with DisableKeepAlives=true
// (preventing idle transport socket leaks) and cross-host/downgrade header stripping on redirects.
func NewSafeHTTPClient(timeout time.Duration, allowLoopback bool, extraSensitiveHeaders []string, extraCheckRedirect func(req *http.Request, via []*http.Request) error) *http.Client {
	if timeout <= 0 {
		timeout = 30 * time.Second
	}
	headerTimeout := timeout
	if headerTimeout > 30*time.Second {
		headerTimeout = 30 * time.Second
	}
	tr := &http.Transport{
		Proxy:                 nil,
		DialContext:           SafeDialContext(allowLoopback, &net.Dialer{Timeout: 10 * time.Second}),
		DisableKeepAlives:     true,
		IdleConnTimeout:       15 * time.Second,
		TLSHandshakeTimeout:   10 * time.Second,
		ResponseHeaderTimeout: headerTimeout,
		ExpectContinueTimeout: 1 * time.Second,
	}
	return &http.Client{
		Transport: tr,
		Timeout:   timeout,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 5 {
				return errors.New("stopped after 5 redirects")
			}
			if req.URL != nil {
				if _, err := ValidatePublicURL(req.URL.String(), allowLoopback); err != nil {
					return err
				}
			}
			StripSensitiveHeadersOnRedirect(req, via, extraSensitiveHeaders)
			if extraCheckRedirect != nil {
				return extraCheckRedirect(req, via)
			}
			return nil
		},
	}
}
