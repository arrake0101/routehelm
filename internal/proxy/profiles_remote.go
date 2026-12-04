package proxy

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path"
	"strings"
	"sync/atomic"
	"time"

	"routehelm/internal/netsec"
)

const (
	// RemoteProfileUserAgent matches upstream sing-box-for-desktop User-Agent convention.
	RemoteProfileUserAgent    = "SFW (sing-box 1.14.3; RouteHelm)"
	MaxRemoteProfileBytes     = 16 << 20 // 16 MiB
	RemoteProfileFetchTimeout = 30 * time.Second
)

var remoteProfileAllowLoopbackForTest atomic.Bool

// SetRemoteProfileAllowLoopbackForTest toggles loopback allowance for remote profile
// HTTP fetches in unit tests and returns a cleanup callback restoring the previous setting.
func SetRemoteProfileAllowLoopbackForTest(allow bool) func() {
	prev := remoteProfileAllowLoopbackForTest.Swap(allow)
	return func() {
		remoteProfileAllowLoopbackForTest.Store(prev)
	}
}

// ParsedRemoteURL holds the sanitized remote URL alongside extracted Basic-Auth userinfo.
type ParsedRemoteURL struct {
	ScrubbedURL string
	Username    string
	Password    string
	HasAuth     bool
}

// ParseAndScrubRemoteURL validates an HTTP/HTTPS remote profile URL, extracts any
// embedded Basic-Auth userinfo, and strips userinfo from the returned ScrubbedURL.
func ParseAndScrubRemoteURL(rawURL string) (ParsedRemoteURL, error) {
	trimmed := strings.TrimSpace(rawURL)
	if trimmed == "" {
		return ParsedRemoteURL{}, fmt.Errorf("%w: remoteUrl is empty", ErrInvalidProfilePath)
	}
	if strings.ContainsAny(trimmed, " \t\r\n\x00") {
		return ParsedRemoteURL{}, fmt.Errorf("%w: remoteUrl contains whitespace or control characters", ErrInvalidProfilePath)
	}
	u, err := url.Parse(trimmed)
	if err != nil {
		return ParsedRemoteURL{}, fmt.Errorf("%w: invalid remoteUrl", ErrInvalidProfilePath)
	}
	scheme := strings.ToLower(strings.TrimSpace(u.Scheme))
	if scheme != "http" && scheme != "https" {
		return ParsedRemoteURL{}, fmt.Errorf("%w: remoteUrl must use http or https scheme", ErrInvalidProfilePath)
	}
	if strings.TrimSpace(u.Host) == "" {
		return ParsedRemoteURL{}, fmt.Errorf("%w: remoteUrl host is empty", ErrInvalidProfilePath)
	}

	out := ParsedRemoteURL{}
	if u.User != nil {
		user := u.User.Username()
		pass, hasPass := u.User.Password()
		if user != "" || hasPass {
			out.Username = user
			out.Password = pass
			out.HasAuth = true
		}
		u.User = nil
	}
	u.Scheme = scheme
	out.ScrubbedURL = u.String()
	return out, nil
}

// ScrubRemoteURL removes any userinfo (username/password) from a URL string.
func ScrubRemoteURL(rawURL string) string {
	trimmed := strings.TrimSpace(rawURL)
	if trimmed == "" {
		return ""
	}
	u, err := url.Parse(trimmed)
	if err != nil {
		return trimmed
	}
	if u.User != nil {
		u.User = nil
		return u.String()
	}
	return trimmed
}

// DeriveRemoteProfileName picks a clean default profile name from a remote URL.
func DeriveRemoteProfileName(rawURL string) string {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil {
		return "Remote Profile"
	}
	base := strings.TrimSpace(path.Base(u.Path))
	if base != "" && base != "." && base != "/" {
		for _, ext := range []string{".jsonc", ".json", ".yaml", ".yml", ".txt"} {
			if strings.HasSuffix(strings.ToLower(base), ext) {
				base = base[:len(base)-len(ext)]
				break
			}
		}
		base = strings.TrimSpace(base)
		if base != "" {
			return base
		}
	}
	if host := strings.TrimSpace(u.Hostname()); host != "" {
		return host
	}
	return "Remote Profile"
}

// NormalizeAutoUpdateIntervalMinutes applies the upstream default (60) and minimum (15).
func NormalizeAutoUpdateIntervalMinutes(minutes int) int {
	if minutes <= 0 {
		return DefaultAutoUpdateIntervalMinutes
	}
	if minutes < MinAutoUpdateIntervalMinutes {
		return MinAutoUpdateIntervalMinutes
	}
	return minutes
}

// FetchRemoteProfile downloads a remote sing-box configuration using an SSRF-hardened HTTP client,
// official SFW User-Agent, Basic-Auth header extraction (stripping userinfo from URL/errors),
// HTTP 200 enforcement, 30s timeout, and 16 MiB body cap.
func FetchRemoteProfile(ctx context.Context, rawURL, overrideUser, overridePass string) ([]byte, ParsedRemoteURL, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	parsed, err := ParseAndScrubRemoteURL(rawURL)
	if err != nil {
		return nil, ParsedRemoteURL{}, err
	}

	authUser := parsed.Username
	authPass := parsed.Password
	useAuth := parsed.HasAuth
	if !useAuth && (overrideUser != "" || overridePass != "") {
		authUser = overrideUser
		authPass = overridePass
		useAuth = true
	}

	scrubErr := func(err error) error {
		if err == nil {
			return nil
		}
		msg := err.Error()
		if raw := strings.TrimSpace(rawURL); raw != "" && raw != parsed.ScrubbedURL {
			msg = strings.ReplaceAll(msg, raw, parsed.ScrubbedURL)
		}
		if authPass != "" {
			msg = strings.ReplaceAll(msg, authPass, "[REDACTED]")
		}
		if errors.Is(err, netsec.ErrSSRFBlocked) {
			return fmt.Errorf("%w: %s", netsec.ErrSSRFBlocked, msg)
		}
		return errors.New(msg)
	}

	reqCtx, cancel := context.WithTimeout(ctx, RemoteProfileFetchTimeout)
	defer cancel()

	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, parsed.ScrubbedURL, nil)
	if err != nil {
		return nil, parsed, scrubErr(err)
	}
	req.Header.Set("User-Agent", RemoteProfileUserAgent)
	if useAuth {
		req.SetBasicAuth(authUser, authPass)
	}

	client := netsec.NewSafeHTTPClient(RemoteProfileFetchTimeout, remoteProfileAllowLoopbackForTest.Load(), nil, nil)
	resp, err := client.Do(req)
	if err != nil {
		return nil, parsed, scrubErr(err)
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusOK {
		errBody, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		snippet := strings.TrimSpace(string(errBody))
		if authPass != "" {
			snippet = strings.ReplaceAll(snippet, authPass, "[REDACTED]")
		}
		if snippet != "" {
			return nil, parsed, fmt.Errorf("HTTP %d: %s", resp.StatusCode, snippet)
		}
		return nil, parsed, fmt.Errorf("HTTP %d", resp.StatusCode)
	}

	body, err := io.ReadAll(io.LimitReader(resp.Body, MaxRemoteProfileBytes+1))
	if err != nil {
		return nil, parsed, scrubErr(err)
	}
	if len(body) > MaxRemoteProfileBytes {
		return nil, parsed, fmt.Errorf("%w: remote profile exceeds 16 MiB limit", ErrInvalidProfilePath)
	}
	if len(bytes.TrimSpace(body)) == 0 {
		return nil, parsed, fmt.Errorf("%w: remote profile response is empty", ErrInvalidProfilePath)
	}
	return body, parsed, nil
}

// ContentSHA256 returns the lowercase hex SHA-256 digest of data.
func ContentSHA256(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// FileSHA256 returns the lowercase hex SHA-256 digest of the file at path.
func FileSHA256(filePath string) (string, error) {
	raw, err := os.ReadFile(filePath)
	if err != nil {
		return "", err
	}
	return ContentSHA256(raw), nil
}
