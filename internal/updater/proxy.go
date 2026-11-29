package updater

import (
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"routehelm/internal/config"
)

// BuildHTTPClient builds a dedicated *http.Client honoring updater.proxyMode:
//   - "direct": disables proxy entirely
//   - "custom": routes through updater.customProxyUrl (http|https|socks5|socks5h)
//   - "system": reads HTTP_PROXY/HTTPS_PROXY/ALL_PROXY dynamically (even for loopback
//     127.0.0.1/localhost when ROUTEHELM_UPDATER_URL or mirrorUrl is active, because
//     stdlib http.ProxyFromEnvironment skips loopback addresses by default) while
//     still honoring explicit NO_PROXY entries.
func BuildHTTPClient(cfg config.UpdaterSettings, timeout time.Duration) (*http.Client, error) {
	mode := strings.ToLower(strings.TrimSpace(cfg.ProxyMode))
	if mode == "" {
		mode = "system"
	}

	var proxyFn func(*http.Request) (*url.URL, error)

	switch mode {
	case "direct":
		proxyFn = nil
	case "custom":
		rawProxy := strings.TrimSpace(cfg.CustomProxyURL)
		if rawProxy == "" {
			return nil, fmt.Errorf("%w: customProxyUrl is required when proxyMode is custom", ErrInvalidProxyConfig)
		}
		parsed, err := url.Parse(rawProxy)
		if err != nil {
			return nil, fmt.Errorf("%w: %v", ErrInvalidProxyConfig, err)
		}
		switch strings.ToLower(parsed.Scheme) {
		case "http", "https", "socks5", "socks5h":
		default:
			return nil, fmt.Errorf("%w: unsupported proxy scheme %q", ErrInvalidProxyConfig, parsed.Scheme)
		}
		if strings.TrimSpace(parsed.Host) == "" {
			return nil, fmt.Errorf("%w: proxy host cannot be empty", ErrInvalidProxyConfig)
		}
		proxyFn = func(req *http.Request) (*url.URL, error) {
			if req != nil && req.URL != nil && strings.EqualFold(req.URL.Host, parsed.Host) {
				return nil, nil
			}
			return parsed, nil
		}
	case "system":
		allowLoopbackProxy := strings.TrimSpace(os.Getenv("ROUTEHELM_UPDATER_URL")) != "" ||
			strings.TrimSpace(cfg.MirrorURL) != ""
		proxyFn = func(req *http.Request) (*url.URL, error) {
			if req == nil || req.URL == nil {
				return nil, nil
			}
			// Always check NO_PROXY dynamically first.
			if noProxyMatches(req.URL.Hostname(), envAny("NO_PROXY", "no_proxy")) {
				return nil, nil
			}
			if u, err := resolveEnvProxyForURL(req.URL, allowLoopbackProxy); err != nil {
				return nil, err
			} else if u != nil {
				if strings.EqualFold(req.URL.Host, u.Host) {
					return nil, nil
				}
				return u, nil
			}
			return http.ProxyFromEnvironment(req)
		}
	default:
		return nil, fmt.Errorf("%w: unknown proxyMode %q", ErrInvalidProxyConfig, cfg.ProxyMode)
	}

	headerTimeout := 30 * time.Second
	if timeout > 0 && timeout < headerTimeout {
		headerTimeout = timeout
	}
	tr := &http.Transport{
		Proxy:                 proxyFn,
		DialContext:           (&net.Dialer{Timeout: 10 * time.Second, KeepAlive: 30 * time.Second}).DialContext,
		ForceAttemptHTTP2:     false,
		DisableKeepAlives:     true,
		IdleConnTimeout:       15 * time.Second,
		TLSHandshakeTimeout:   10 * time.Second,
		ResponseHeaderTimeout: headerTimeout,
		ExpectContinueTimeout: 1 * time.Second,
	}
	return &http.Client{
		Transport: tr,
		Timeout:   timeout,
	}, nil
}

func resolveEnvProxyForURL(target *url.URL, allowLoopback bool) (*url.URL, error) {
	host := target.Hostname()
	if isLoopbackHost(host) && !allowLoopback {
		return nil, nil
	}
	var raw string
	switch strings.ToLower(target.Scheme) {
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
	if !strings.Contains(raw, "://") {
		raw = "http://" + raw
	}
	u, err := url.Parse(raw)
	if err != nil {
		return nil, err
	}
	if u.Host == "" {
		return nil, nil
	}
	return u, nil
}

func envAny(keys ...string) string {
	for _, k := range keys {
		if v := strings.TrimSpace(os.Getenv(k)); v != "" {
			return v
		}
	}
	return ""
}

func isLoopbackHost(host string) bool {
	h := strings.ToLower(strings.TrimSpace(host))
	if h == "localhost" {
		return true
	}
	if ip := net.ParseIP(h); ip != nil {
		return ip.IsLoopback()
	}
	return false
}

func noProxyMatches(host, noProxy string) bool {
	np := strings.TrimSpace(noProxy)
	if np == "" {
		return false
	}
	h := strings.ToLower(strings.TrimSpace(host))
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
