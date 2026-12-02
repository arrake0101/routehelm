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
	"sync"
	"time"
	"unicode"
)

var ErrSSRFBlocked = errors.New("ssrf blocked: target host or IP is not a public routable address")

// LookupIPAddrFunc matches net.Resolver.LookupIPAddr for testable DNS resolution.
type LookupIPAddrFunc func(ctx context.Context, host string) ([]net.IPAddr, error)

// Desktop TUN Fake-IP pools used by Clash, Mihomo, sing-box, and Surge when resolving
// validated public domain names. Literal IP targets in these ranges remain blocked.
var (
	fakeIPv4Prefix = netip.MustParsePrefix("198.18.0.0/15")
	fakeIPv6Prefix = netip.MustParsePrefix("fc00::/18")
)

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
	"198.18.0.0/15",      // Benchmarking (blocked as literal IP; allowed only for validated public-domain TUN Fake-IP resolution)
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
	"fc00::/7",           // Unique local IPv6 (standalone always blocked; fc00::/18 skipped only when paired with 198.18/15 Fake-IP v4)
	"fe80::/10",          // Link-local IPv6
	"fec0::/10",          // Deprecated site-local IPv6
	"ff00::/8",           // Multicast IPv6
)

var forbiddenHostSuffixes = []string{
	".local",
	".internal",
	".lan",
	".home.arpa",
	".localdomain",
}

func mustParsePrefixes(cidrs ...string) []netip.Prefix {
	out := make([]netip.Prefix, 0, len(cidrs))
	for _, c := range cidrs {
		out = append(out, netip.MustParsePrefix(c))
	}
	return out
}

// IsFakeIPv4 reports whether ip falls within the 198.18.0.0/15 desktop TUN Fake-IP v4 range.
func IsFakeIPv4(ip net.IP) bool {
	if ip == nil {
		return false
	}
	addr, ok := netip.AddrFromSlice(ip)
	if !ok {
		return false
	}
	addr = addr.Unmap()
	return addr.Is4() && fakeIPv4Prefix.Contains(addr)
}

// IsFakeIPv6 reports whether ip falls within the fc00::/18 desktop TUN Fake-IP v6 pool.
func IsFakeIPv6(ip net.IP) bool {
	if ip == nil {
		return false
	}
	addr, ok := netip.AddrFromSlice(ip)
	if !ok {
		return false
	}
	addr = addr.Unmap()
	return addr.Is6() && fakeIPv6Prefix.Contains(addr)
}

// IsDisallowedIP returns true for loopback, private, link-local, metadata, reserved,
// multicast, CGNAT, benchmarking/Fake-IP literals, and IPv6 transition/encapsulation prefixes
// (NAT64, 6to4, Teredo, IPv4-compat).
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
	return !addr.IsGlobalUnicast()
}

func normalizeHost(rawHost string) string {
	h := strings.ToLower(strings.TrimSpace(rawHost))
	if strings.HasPrefix(h, "[") && strings.HasSuffix(h, "]") {
		h = h[1 : len(h)-1]
	}
	h = strings.TrimSuffix(h, ".")
	return h
}

// isValidatedPublicDomain returns true only for syntactically valid multi-label DNS hostnames
// with an alphabetic/IDN TLD and no local/private suffixes (rejects IP literals, single-label
// hosts, octal/hex/short IPv4 forms such as 0177.0.0.1 or 127.1, and local suffixes).
func isValidatedPublicDomain(h string) bool {
	if h == "" || len(h) > 253 {
		return false
	}
	if strings.ContainsAny(h, "* \t\r\n/\\@?#%:") {
		return false
	}
	if h == "localhost" || strings.HasSuffix(h, ".localhost") {
		return false
	}
	for _, suf := range forbiddenHostSuffixes {
		if strings.HasSuffix(h, suf) || h == strings.TrimPrefix(suf, ".") {
			return false
		}
	}
	if net.ParseIP(h) != nil {
		return false
	}
	if strings.HasPrefix(h, ".") || strings.HasSuffix(h, ".") || strings.Contains(h, "..") {
		return false
	}
	labels := strings.Split(h, ".")
	if len(labels) < 2 {
		return false
	}
	for _, lbl := range labels {
		if len(lbl) == 0 || len(lbl) > 63 {
			return false
		}
		if lbl[0] == '-' || lbl[len(lbl)-1] == '-' {
			return false
		}
		for i := 0; i < len(lbl); i++ {
			c := lbl[i]
			if !((c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '-') {
				return false
			}
		}
	}
	tld := labels[len(labels)-1]
	// Valid public TLDs are always alphabetic (e.g. com, me, io) or punycode (xn--...).
	// Rejecting numeric/0x-prefixed/alphanumeric non-IDN TLDs blocks alternate IPv4 notations
	// like 0177.0.0.1 and 127.1 as well as synthetic non-public hostnames.
	if len(tld) < 2 {
		return false
	}
	if strings.HasPrefix(tld, "xn--") {
		if len(tld) <= 4 {
			return false
		}
	} else {
		for i := 0; i < len(tld); i++ {
			if tld[i] < 'a' || tld[i] > 'z' {
				return false
			}
		}
	}
	return true
}

// ValidatePublicHost rejects wildcards, localhost/internal/local suffixes, single-label
// hostnames, IPv6 zone IDs, and non-public IP literals (including literal 198.18.0.0/15
// and fc00::/7 addresses).
func ValidatePublicHost(rawHost string, allowLoopback bool) error {
	trimmed := strings.TrimSpace(rawHost)
	if trimmed == "" {
		return fmt.Errorf("%w: host cannot be empty", ErrSSRFBlocked)
	}
	if strings.ContainsAny(trimmed, "* \t\r\n/\\@?#%") {
		return fmt.Errorf("%w: invalid host %q", ErrSSRFBlocked, rawHost)
	}
	h := normalizeHost(trimmed)
	if h == "" || strings.HasPrefix(h, ".") || strings.HasSuffix(h, ".") || strings.Contains(h, "..") {
		return fmt.Errorf("%w: invalid host %q", ErrSSRFBlocked, rawHost)
	}
	if h == "localhost" || strings.HasSuffix(h, ".localhost") {
		if allowLoopback {
			return nil
		}
		return fmt.Errorf("%w: localhost is forbidden", ErrSSRFBlocked)
	}
	for _, suf := range forbiddenHostSuffixes {
		if strings.HasSuffix(h, suf) || h == strings.TrimPrefix(suf, ".") {
			return fmt.Errorf("%w: private/local hostname %q is forbidden", ErrSSRFBlocked, rawHost)
		}
	}
	if ip := net.ParseIP(h); ip != nil {
		if allowLoopback && ip.IsLoopback() {
			return nil
		}
		if IsDisallowedIP(ip) {
			return fmt.Errorf("%w: IP address %s is forbidden", ErrSSRFBlocked, ip.String())
		}
		return nil
	}
	if !isValidatedPublicDomain(h) {
		return fmt.Errorf("%w: non-public or invalid hostname %q is forbidden", ErrSSRFBlocked, rawHost)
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

// filterResolvedIPs inspects every IP returned by DNS for host (which must already have passed
// ValidatePublicHost). It enforces:
//   - If ANY resolved IP is a hard-blocked private/loopback/metadata/CGNAT/link-local/transition/
//     non-FakeIP-ULA address, the entire resolution is rejected immediately.
//   - For validated multi-label public domains (not IP literals, not local/internal/single-label),
//     desktop TUN Fake-IP v4 (198.18.0.0/15) is permitted.
//   - Dual-stack TUN Fake-IP v6 (fc00::/18) is skipped (not fatal) ONLY when accompanied by at
//     least one 198.18.0.0/15 Fake-IP v4 entry; standalone fc00::/7 remains strictly blocked.
func filterResolvedIPs(host string, ips []net.IP, allowLoopback bool) ([]netip.Addr, error) {
	if len(ips) == 0 {
		return nil, fmt.Errorf("%w: host %q resolved to no IP addresses", ErrSSRFBlocked, host)
	}
	cleanHost := normalizeHost(host)
	isLiteral := net.ParseIP(cleanHost) != nil
	allowFakeIP := !isLiteral && isValidatedPublicDomain(cleanHost)

	var publicAddrs []netip.Addr
	var fakeV4Addrs []netip.Addr
	var fakeV6Addrs []netip.Addr

	for _, rawIP := range ips {
		if rawIP == nil {
			return nil, fmt.Errorf("%w: host %q resolved to nil IP", ErrSSRFBlocked, host)
		}
		addr, ok := netip.AddrFromSlice(rawIP)
		if !ok {
			return nil, fmt.Errorf("%w: host %q resolved to invalid IP %q", ErrSSRFBlocked, host, rawIP.String())
		}
		addr = addr.Unmap()
		if allowLoopback && addr.IsLoopback() {
			publicAddrs = append(publicAddrs, addr)
			continue
		}
		if !IsDisallowedAddr(addr) {
			publicAddrs = append(publicAddrs, addr)
			continue
		}
		if allowFakeIP && addr.Is4() && fakeIPv4Prefix.Contains(addr) {
			fakeV4Addrs = append(fakeV4Addrs, addr)
			continue
		}
		if allowFakeIP && addr.Is6() && fakeIPv6Prefix.Contains(addr) {
			fakeV6Addrs = append(fakeV6Addrs, addr)
			continue
		}
		return nil, fmt.Errorf("%w: host %q resolved to disallowed IP %s", ErrSSRFBlocked, host, addr.String())
	}

	// Standalone fc00::/18 (without a paired 198.18.0.0/15 Fake-IP v4) could be a local ULA host -> block!
	if len(fakeV6Addrs) > 0 && len(fakeV4Addrs) == 0 {
		return nil, fmt.Errorf("%w: host %q resolved to disallowed IP %s", ErrSSRFBlocked, host, fakeV6Addrs[0].String())
	}

	valid := make([]netip.Addr, 0, len(publicAddrs)+len(fakeV4Addrs))
	valid = append(valid, publicAddrs...)
	valid = append(valid, fakeV4Addrs...)
	if len(valid) == 0 {
		return nil, fmt.Errorf("%w: host %q resolved to no routable IP addresses", ErrSSRFBlocked, host)
	}
	return valid, nil
}

// SafeDialContext resolves DNS, rejects disallowed IPs (preventing DNS rebinding) while
// permitting desktop TUN Fake-IP (198.18.0.0/15, skipping paired dual-stack fc00::/18) ONLY
// for validated multi-label public domains, and dials the validated IP directly.
func SafeDialContext(allowLoopback bool, dialer *net.Dialer) func(ctx context.Context, network, addr string) (net.Conn, error) {
	return safeDialContextWithLookup(allowLoopback, dialer, nil)
}

func safeDialContextWithLookup(
	allowLoopback bool,
	dialer *net.Dialer,
	lookup LookupIPAddrFunc,
) func(ctx context.Context, network, addr string) (net.Conn, error) {
	if dialer == nil {
		dialer = &net.Dialer{Timeout: 10 * time.Second, KeepAlive: 15 * time.Second}
	}
	if lookup == nil {
		lookup = net.DefaultResolver.LookupIPAddr
	}
	return func(ctx context.Context, network, addr string) (net.Conn, error) {
		host, port, err := net.SplitHostPort(addr)
		if err != nil {
			return nil, fmt.Errorf("%w: invalid dial address %q", ErrSSRFBlocked, addr)
		}
		if err := ValidatePublicHost(host, allowLoopback); err != nil {
			return nil, err
		}
		cleanHost := normalizeHost(host)
		if litIP := net.ParseIP(cleanHost); litIP != nil {
			return dialer.DialContext(ctx, network, net.JoinHostPort(cleanHost, port))
		}
		ipAddrs, err := lookup(ctx, cleanHost)
		if err != nil {
			return nil, err
		}
		rawIPs := make([]net.IP, 0, len(ipAddrs))
		for _, ipa := range ipAddrs {
			rawIPs = append(rawIPs, ipa.IP)
		}
		validAddrs, err := filterResolvedIPs(cleanHost, rawIPs, allowLoopback)
		if err != nil {
			return nil, err
		}
		var lastErr error
		for _, ip := range validAddrs {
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

type safeTransport struct {
	allowLoopback bool
	pooled        bool
	proxyFn       func(*http.Request) (*url.URL, error)
	lookup        LookupIPAddrFunc
	directTr      *http.Transport
	proxyDialer   *net.Dialer
	headerTimeout time.Duration

	mu        sync.Mutex
	proxyPool map[string]*http.Transport
}

func (st *safeTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if req == nil || req.URL == nil {
		return nil, fmt.Errorf("%w: missing request URL", ErrSSRFBlocked)
	}
	if _, err := ValidatePublicURL(req.URL.String(), st.allowLoopback); err != nil {
		return nil, err
	}

	var proxyURL *url.URL
	if !st.allowLoopback && st.proxyFn != nil {
		pu, perr := st.proxyFn(req)
		if perr != nil {
			return nil, perr
		}
		if pu != nil && !strings.EqualFold(req.URL.Host, pu.Host) {
			proxyURL = pu
		}
	}

	if proxyURL == nil {
		return st.directTr.RoundTrip(req)
	}

	// Proxy forwarding selected for a validated public target: pre-check local DNS so a public
	// domain resolving to hard-blocked internal/loopback/metadata/standalone-ULA IPs is blocked
	// BEFORE forwarding to the proxy. If local DNS returns 198.18/15 Fake-IP (or fails locally in
	// proxy-only environments), allow forwarding through the trusted desktop proxy.
	cleanHost := normalizeHost(req.URL.Hostname())
	if net.ParseIP(cleanHost) == nil {
		lookup := st.lookup
		if lookup == nil {
			lookup = net.DefaultResolver.LookupIPAddr
		}
		dnsCtx, cancel := context.WithTimeout(req.Context(), 1*time.Second)
		ipAddrs, derr := lookup(dnsCtx, cleanHost)
		cancel()
		if req.Context().Err() != nil {
			return nil, req.Context().Err()
		}
		if derr == nil && len(ipAddrs) > 0 {
			rawIPs := make([]net.IP, 0, len(ipAddrs))
			for _, ipa := range ipAddrs {
				rawIPs = append(rawIPs, ipa.IP)
			}
			if _, ferr := filterResolvedIPs(cleanHost, rawIPs, false); ferr != nil {
				return nil, ferr
			}
		}
	}

	proxyTr := st.getOrCreateProxyTransport(proxyURL)
	return proxyTr.RoundTrip(req)
}

func (st *safeTransport) getOrCreateProxyTransport(proxyURL *url.URL) *http.Transport {
	key := proxyURL.String()
	st.mu.Lock()
	defer st.mu.Unlock()
	if st.proxyPool == nil {
		st.proxyPool = make(map[string]*http.Transport)
	}
	if existing, ok := st.proxyPool[key]; ok {
		return existing
	}
	idleTimeout := 15 * time.Second
	maxIdle := 0
	maxIdlePerHost := 0
	if st.pooled {
		idleTimeout = 30 * time.Second
		maxIdle = 16
		maxIdlePerHost = 4
	}
	tr := &http.Transport{
		Proxy:                 http.ProxyURL(proxyURL),
		DialContext:           st.proxyDialer.DialContext,
		DisableKeepAlives:     !st.pooled,
		MaxIdleConns:          maxIdle,
		MaxIdleConnsPerHost:   maxIdlePerHost,
		IdleConnTimeout:       idleTimeout,
		TLSHandshakeTimeout:   10 * time.Second,
		ResponseHeaderTimeout: st.headerTimeout,
		ExpectContinueTimeout: 1 * time.Second,
	}
	st.proxyPool[key] = tr
	return tr
}

func (st *safeTransport) CloseIdleConnections() {
	if st.directTr != nil {
		st.directTr.CloseIdleConnections()
	}
	st.mu.Lock()
	defer st.mu.Unlock()
	for _, tr := range st.proxyPool {
		tr.CloseIdleConnections()
	}
}

// NewSafeHTTPClient builds a short-lived SSRF-hardened *http.Client with DisableKeepAlives=true
// (preventing idle transport socket leaks), desktop TUN Fake-IP & system/env proxy support for
// validated public domains (never proxying when allowLoopback is true), and cross-host/downgrade
// sensitive header stripping on redirects.
func NewSafeHTTPClient(timeout time.Duration, allowLoopback bool, extraSensitiveHeaders []string, extraCheckRedirect func(req *http.Request, via []*http.Request) error) *http.Client {
	return newSafeHTTPClientWithOptions(timeout, allowLoopback, false, extraSensitiveHeaders, extraCheckRedirect, ResolveDesktopProxy, nil)
}

// NewPooledSafeHTTPClient builds a long-lived SSRF-hardened *http.Client with bounded HTTP/TLS
// keep-alive pooling (MaxIdleConns=16, MaxIdleConnsPerHost=4, IdleConnTimeout=30s). Callers MUST
// own the client's lifecycle and call CloseIdleConnections() on shutdown.
func NewPooledSafeHTTPClient(timeout time.Duration, allowLoopback bool, extraSensitiveHeaders []string, extraCheckRedirect func(req *http.Request, via []*http.Request) error) *http.Client {
	return newSafeHTTPClientWithOptions(timeout, allowLoopback, true, extraSensitiveHeaders, extraCheckRedirect, ResolveDesktopProxy, nil)
}

func newSafeHTTPClientWithHooks(
	timeout time.Duration,
	allowLoopback bool,
	extraSensitiveHeaders []string,
	extraCheckRedirect func(req *http.Request, via []*http.Request) error,
	proxyFn func(*http.Request) (*url.URL, error),
	lookup LookupIPAddrFunc,
) *http.Client {
	return newSafeHTTPClientWithOptions(timeout, allowLoopback, false, extraSensitiveHeaders, extraCheckRedirect, proxyFn, lookup)
}

func newSafeHTTPClientWithOptions(
	timeout time.Duration,
	allowLoopback bool,
	pooled bool,
	extraSensitiveHeaders []string,
	extraCheckRedirect func(req *http.Request, via []*http.Request) error,
	proxyFn func(*http.Request) (*url.URL, error),
	lookup LookupIPAddrFunc,
) *http.Client {
	if timeout <= 0 {
		timeout = 30 * time.Second
	}
	headerTimeout := timeout
	if headerTimeout > 30*time.Second {
		headerTimeout = 30 * time.Second
	}
	idleTimeout := 15 * time.Second
	maxIdle := 0
	maxIdlePerHost := 0
	if pooled {
		idleTimeout = 30 * time.Second
		maxIdle = 16
		maxIdlePerHost = 4
	}
	directDialer := &net.Dialer{Timeout: 10 * time.Second, KeepAlive: 15 * time.Second}
	directTr := &http.Transport{
		Proxy:                 nil,
		DialContext:           safeDialContextWithLookup(allowLoopback, directDialer, lookup),
		DisableKeepAlives:     !pooled,
		MaxIdleConns:          maxIdle,
		MaxIdleConnsPerHost:   maxIdlePerHost,
		IdleConnTimeout:       idleTimeout,
		TLSHandshakeTimeout:   10 * time.Second,
		ResponseHeaderTimeout: headerTimeout,
		ExpectContinueTimeout: 1 * time.Second,
	}
	st := &safeTransport{
		allowLoopback: allowLoopback,
		pooled:        pooled,
		proxyFn:       proxyFn,
		lookup:        lookup,
		directTr:      directTr,
		proxyDialer:   &net.Dialer{Timeout: 10 * time.Second, KeepAlive: 15 * time.Second},
		headerTimeout: headerTimeout,
	}
	return &http.Client{
		Transport: st,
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
