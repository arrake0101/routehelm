package netsec

import (
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
)

// ResolveDesktopProxy resolves an outbound HTTP/HTTPS/SOCKS5 proxy for req from:
//  1. Environment variables (HTTP_PROXY / HTTPS_PROXY / ALL_PROXY, honoring NO_PROXY), or
//  2. OS system proxy settings (e.g. Windows Internet Settings registry when ProxyEnable=1).
//
// Loopback hosts (localhost, *.localhost, 127.0.0.0/8, ::1) ALWAYS bypass proxy so local
// services such as Magpie (127.0.0.1:3425) and Ollama (127.0.0.1:11434) connect directly.
func ResolveDesktopProxy(req *http.Request) (*url.URL, error) {
	if req == nil || req.URL == nil {
		return nil, nil
	}
	host := normalizeHost(req.URL.Hostname())
	if host == "" || isLoopbackHostname(host) {
		return nil, nil
	}
	if noProxyMatches(host, envAny("NO_PROXY", "no_proxy")) {
		return nil, nil
	}
	if u, err := resolveEnvProxyURL(req.URL); err != nil {
		return nil, err
	} else if u != nil {
		if strings.EqualFold(req.URL.Host, u.Host) {
			return nil, nil
		}
		return u, nil
	}
	u, err := resolveSystemProxy(req.URL)
	if err != nil || u == nil {
		return nil, err
	}
	if strings.EqualFold(req.URL.Host, u.Host) {
		return nil, nil
	}
	return u, nil
}

func isLoopbackHostname(host string) bool {
	h := normalizeHost(host)
	if h == "" {
		return false
	}
	if h == "localhost" || strings.HasSuffix(h, ".localhost") {
		return true
	}
	if ip := net.ParseIP(h); ip != nil {
		return ip.IsLoopback()
	}
	return false
}

func resolveEnvProxyURL(target *url.URL) (*url.URL, error) {
	if target == nil {
		return nil, nil
	}
	var raw string
	switch strings.ToLower(strings.TrimSpace(target.Scheme)) {
	case "https":
		raw = envAny("HTTPS_PROXY", "https_proxy")
	case "http":
		raw = envAny("HTTP_PROXY", "http_proxy")
	}
	if raw == "" {
		raw = envAny("ALL_PROXY", "all_proxy")
	}
	if raw == "" {
		return nil, nil
	}
	return parseNormalizedProxyURL(raw, "http")
}

func parseNormalizedProxyURL(raw, defaultScheme string) (*url.URL, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return nil, nil
	}
	if !strings.Contains(s, "://") {
		if defaultScheme == "" {
			defaultScheme = "http"
		}
		s = defaultScheme + "://" + s
	}
	u, err := url.Parse(s)
	if err != nil {
		return nil, err
	}
	switch strings.ToLower(u.Scheme) {
	case "http", "https", "socks5", "socks5h":
		u.Scheme = strings.ToLower(u.Scheme)
	case "socks":
		u.Scheme = "socks5"
	default:
		return nil, nil
	}
	if strings.TrimSpace(u.Host) == "" {
		return nil, nil
	}
	return u, nil
}

// parseWindowsProxyServer parses the Windows Internet Settings ProxyServer value, which can be:
//   - a single "host:port" or "http://host:port" applying to all schemes, or
//   - a semicolon-separated scheme map such as "http=127.0.0.1:7890;https=127.0.0.1:7890;socks=127.0.0.1:7891".
func parseWindowsProxyServer(rawServer, targetScheme string) (*url.URL, error) {
	s := strings.TrimSpace(rawServer)
	if s == "" {
		return nil, nil
	}
	if !strings.Contains(s, "=") {
		return parseNormalizedProxyURL(s, "http")
	}
	byScheme := make(map[string]string)
	for _, entry := range strings.Split(s, ";") {
		entry = strings.TrimSpace(entry)
		if entry == "" {
			continue
		}
		k, v, ok := strings.Cut(entry, "=")
		if !ok {
			continue
		}
		k = strings.ToLower(strings.TrimSpace(k))
		v = strings.TrimSpace(v)
		if k != "" && v != "" {
			byScheme[k] = v
		}
	}
	scheme := strings.ToLower(strings.TrimSpace(targetScheme))
	switch scheme {
	case "https":
		if v := byScheme["https"]; v != "" {
			return parseNormalizedProxyURL(v, "http")
		}
		if v := byScheme["http"]; v != "" {
			return parseNormalizedProxyURL(v, "http")
		}
		if v := byScheme["socks"]; v != "" {
			return parseNormalizedProxyURL(v, "socks5")
		}
	case "http":
		if v := byScheme["http"]; v != "" {
			return parseNormalizedProxyURL(v, "http")
		}
		if v := byScheme["socks"]; v != "" {
			return parseNormalizedProxyURL(v, "socks5")
		}
	default:
		if v := byScheme["socks"]; v != "" {
			return parseNormalizedProxyURL(v, "socks5")
		}
	}
	return nil, nil
}

// windowsProxyOverrideMatches checks whether host matches a semicolon-separated
// Windows ProxyOverride string (e.g. "localhost;127.*;10.*;*.local;<local>").
func windowsProxyOverrideMatches(host, override string) bool {
	ov := strings.TrimSpace(override)
	if ov == "" {
		return false
	}
	h := normalizeHost(host)
	if h == "" {
		return false
	}
	for _, item := range strings.Split(ov, ";") {
		p := strings.ToLower(strings.TrimSpace(item))
		if p == "" {
			continue
		}
		if p == "<local>" {
			if !strings.Contains(h, ".") || isLoopbackHostname(h) {
				return true
			}
			continue
		}
		if idx := strings.Index(p, "://"); idx >= 0 {
			p = p[idx+3:]
		}
		if ph, _, err := net.SplitHostPort(p); err == nil {
			p = ph
		}
		p = strings.Trim(p, "[]")
		if wildcardHostMatch(p, h) {
			return true
		}
	}
	return false
}

func wildcardHostMatch(pattern, host string) bool {
	if pattern == "*" || pattern == host {
		return true
	}
	if !strings.Contains(pattern, "*") {
		return false
	}
	parts := strings.Split(pattern, "*")
	if !strings.HasPrefix(host, parts[0]) {
		return false
	}
	rem := host[len(parts[0]):]
	for i := 1; i < len(parts)-1; i++ {
		if parts[i] == "" {
			continue
		}
		pos := strings.Index(rem, parts[i])
		if pos < 0 {
			return false
		}
		rem = rem[pos+len(parts[i]):]
	}
	last := parts[len(parts)-1]
	return strings.HasSuffix(rem, last)
}

func envAny(keys ...string) string {
	for _, k := range keys {
		if v := strings.TrimSpace(os.Getenv(k)); v != "" {
			return v
		}
	}
	return ""
}

func noProxyMatches(host, noProxy string) bool {
	np := strings.TrimSpace(noProxy)
	if np == "" {
		return false
	}
	h := normalizeHost(host)
	hostIP := net.ParseIP(h)
	for _, item := range strings.Split(np, ",") {
		p := strings.ToLower(strings.TrimSpace(item))
		if p == "" {
			continue
		}
		if p == "*" {
			return true
		}
		if _, ipNet, err := net.ParseCIDR(p); err == nil {
			if hostIP != nil && ipNet.Contains(hostIP) {
				return true
			}
			continue
		}
		if pHost, _, err := net.SplitHostPort(p); err == nil {
			p = pHost
		}
		p = strings.Trim(p, "[]")
		if strings.HasPrefix(p, "*.") {
			p = p[1:]
		}
		if h == p {
			return true
		}
		if strings.HasPrefix(p, ".") && (strings.HasSuffix(h, p) || h == strings.TrimPrefix(p, ".")) {
			return true
		}
		if !strings.HasPrefix(p, ".") && strings.HasSuffix(h, "."+p) {
			return true
		}
	}
	return false
}
