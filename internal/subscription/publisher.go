package subscription

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"

	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"routehelm/internal/lazyre"
	"routehelm/internal/netsec"
	"routehelm/internal/probe"
	"routehelm/internal/ssh"
)

var allowLoopbackPublishHTTP atomic.Bool

// SetAllowLoopbackHTTPForTest enables loopback HTTP for unit tests using httptest.NewServer.
func SetAllowLoopbackHTTPForTest(allow bool) {
	allowLoopbackPublishHTTP.Store(allow)
}

func allowLoopbackHTTP() bool {
	return allowLoopbackPublishHTTP.Load()
}

var allowedRemoteDirPrefixes = []string{
	"/srv/",
	"/var/www/",
	"/opt/",
	"/home/",
	"/tmp/",
}

func ValidateRemoteDir(raw string) (string, error) {
	clean, err := ssh.CleanRemotePath(strings.TrimSpace(raw))
	if err != nil {
		return "", fmt.Errorf("%w: invalid remoteDir: %v", ErrInvalidInput, err)
	}
	if strings.ContainsAny(clean, "'\"`$;&|<> \t\r\n") {
		return "", fmt.Errorf("%w: remoteDir contains forbidden shell characters", ErrInvalidInput)
	}
	allowed := false
	for _, pfx := range allowedRemoteDirPrefixes {
		if strings.HasPrefix(clean, pfx) && len(clean) > len(pfx) {
			allowed = true
			break
		}
	}
	if !allowed {
		return "", fmt.Errorf("%w: remoteDir %q must be a subdirectory under /srv/, /var/www/, /opt/, /home/, or /tmp/", ErrInvalidInput, clean)
	}
	return clean, nil
}

var reValidPublicHostname = lazyre.Regexp{Pattern: `^[a-zA-Z0-9](?:[a-zA-Z0-9-]{0,61}[a-zA-Z0-9])?(?:\.[a-zA-Z0-9](?:[a-zA-Z0-9-]{0,61}[a-zA-Z0-9])?)*$`}

func validatePublicHostPort(rawHost string) error {
	host := strings.TrimSpace(rawHost)
	if host == "" || strings.ContainsAny(host, "{} \t\r\n;'\"`\\/$&|<>") {
		return fmt.Errorf("%w: publicBaseUrl host contains forbidden characters", ErrInvalidInput)
	}
	hostname := host
	if strings.Contains(host, ":") {
		if h, p, err := net.SplitHostPort(host); err == nil {
			hostname = h
			portNum, perr := strconv.Atoi(p)
			if perr != nil || portNum < 1 || portNum > 65535 {
				return fmt.Errorf("%w: publicBaseUrl port out of range", ErrInvalidInput)
			}
		} else {
			hostname = strings.Trim(host, "[]")
		}
	}
	if net.ParseIP(hostname) != nil {
		return nil
	}
	if !reValidPublicHostname.MatchString(hostname) {
		return fmt.Errorf("%w: publicBaseUrl hostname %q is invalid", ErrInvalidInput, hostname)
	}
	return nil
}

func ValidatePublicBaseURL(raw string) (string, error) {
	trimmed := strings.TrimRight(strings.TrimSpace(raw), "/")
	if trimmed == "" {
		return "", fmt.Errorf("%w: publicBaseUrl is required for sftp_static publish", ErrInvalidInput)
	}
	u, err := url.Parse(trimmed)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || strings.TrimSpace(u.Host) == "" {
		return "", fmt.Errorf("%w: publicBaseUrl must be a valid http(s) URL", ErrInvalidInput)
	}
	if u.User != nil {
		return "", fmt.Errorf("%w: embedded credentials in publicBaseUrl are forbidden", ErrInvalidInput)
	}
	if u.RawQuery != "" || u.Fragment != "" {
		return "", fmt.Errorf("%w: publicBaseUrl must not contain query or fragment", ErrInvalidInput)
	}
	if err := validatePublicHostPort(u.Host); err != nil {
		return "", err
	}
	if _, err := netsec.ValidatePublicURL(trimmed, allowLoopbackHTTP()); err != nil {
		return "", err
	}
	return trimmed, nil
}

func generatePublishToken() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", fmt.Errorf("generate random publish token: %w", err)
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

func fileExtensionForFormat(format string) string {
	switch strings.ToLower(strings.TrimSpace(format)) {
	case "uri_list":
		return ".txt"
	case "clash_mihomo":
		return ".yaml"
	default:
		return ".json"
	}
}

func buildPublishedFileName(fileSlug, targetFormat string) string {
	ext := fileExtensionForFormat(targetFormat)
	if strings.HasSuffix(strings.ToLower(fileSlug), ext) {
		return fileSlug
	}
	return fileSlug + ext
}

func buildMaskedPublishURL(baseURL, fileName string) string {
	base := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if base == "" {
		return ""
	}
	return base + "/s/****/" + fileName
}

func posixQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

func (m *Manager) pushRemoteAtomic(ctx context.Context, hostID, remoteDir, token, fileName string, content []byte) (string, error) {
	if m.sshMgr == nil {
		return "", errors.New("ssh manager unavailable")
	}
	cleanDir, err := ValidateRemoteDir(remoteDir)
	if err != nil {
		return "", err
	}
	if !rePublishToken.MatchString(token) {
		return "", fmt.Errorf("%w: invalid publish token format", ErrInvalidInput)
	}
	slugBase := fileName
	for _, ext := range []string{".json", ".txt", ".yaml", ".yml"} {
		if strings.HasSuffix(strings.ToLower(slugBase), ext) {
			slugBase = slugBase[:len(slugBase)-len(ext)]
			break
		}
	}
	if _, err := ValidateFileSlug(slugBase); err != nil {
		return "", err
	}

	sRoot := path.Join(cleanDir, "s")
	tokenDir := path.Join(sRoot, token)
	finalPath := path.Join(tokenDir, fileName)
	tmpPath := finalPath + ".tmp"
	bakPath := finalPath + ".bak"

	// 1. Ensure directory exists with safe 0755 permissions
	mkdirCmd := fmt.Sprintf("mkdir -p %s && chmod 755 %s %s", posixQuote(tokenDir), posixQuote(sRoot), posixQuote(tokenDir))
	res, err := m.sshMgr.ExecCommand(ctx, hostID, mkdirCmd, ssh.ExecOptions{Timeout: 20 * time.Second, Mutating: true})
	if err != nil || res.ExitCode != 0 {
		detail := strings.TrimSpace(res.Stderr)
		if detail == "" && err != nil {
			detail = err.Error()
		}
		return "", fmt.Errorf("prepare remote publish dir failed (exit=%d): %s", res.ExitCode, m.scrubWithExtras(detail, []string{token}))
	}

	// 2. Upload to .tmp via SFTP
	if err := m.sshMgr.UploadBytes(ctx, hostID, tmpPath, content); err != nil {
		return "", fmt.Errorf("sftp upload staged subscription: %s", m.scrubWithExtras(err.Error(), []string{token}))
	}

	// 3. Atomic swap: chmod 0644 -> preserve .bak -> mv -f .tmp -> final
	swapCmd := fmt.Sprintf(
		"chmod 0644 %s && ([ -f %s ] && cp -f %s %s || true) && mv -f %s %s",
		posixQuote(tmpPath), posixQuote(finalPath), posixQuote(finalPath), posixQuote(bakPath), posixQuote(tmpPath), posixQuote(finalPath),
	)
	res2, err := m.sshMgr.ExecCommand(ctx, hostID, swapCmd, ssh.ExecOptions{Timeout: 20 * time.Second, Mutating: true})
	if err != nil || res2.ExitCode != 0 {
		// Best-effort cleanup of staged .tmp file so partial uploads never linger under /s/<token>/
		_, _ = m.sshMgr.ExecCommand(ctx, hostID, fmt.Sprintf("rm -f %s", posixQuote(tmpPath)), ssh.ExecOptions{Timeout: 10 * time.Second, Mutating: true})
		detail := strings.TrimSpace(res2.Stderr)
		if detail == "" && err != nil {
			detail = err.Error()
		}
		return "", fmt.Errorf("atomic rename failed (exit=%d): %s", res2.ExitCode, m.scrubWithExtras(detail, []string{token}))
	}
	return finalPath, nil
}

func (m *Manager) removeRemoteTokenDir(ctx context.Context, hostID, remoteDir, token string) error {
	if m.sshMgr == nil {
		return errors.New("ssh manager unavailable")
	}
	cleanDir, err := ValidateRemoteDir(remoteDir)
	if err != nil {
		return err
	}
	if !rePublishToken.MatchString(token) {
		return fmt.Errorf("%w: invalid publish token", ErrInvalidInput)
	}
	tokenDir := path.Join(cleanDir, "s", token)
	cmd := fmt.Sprintf("rm -rf %s", posixQuote(tokenDir))
	res, err := m.sshMgr.ExecCommand(ctx, hostID, cmd, ssh.ExecOptions{Timeout: 20 * time.Second, Mutating: true})
	if err != nil || res.ExitCode != 0 {
		detail := strings.TrimSpace(res.Stderr)
		if detail == "" && err != nil {
			detail = err.Error()
		}
		return fmt.Errorf("remove remote token dir failed (exit=%d): %s", res.ExitCode, m.scrubWithExtras(detail, []string{token}))
	}
	return nil
}

func (m *Manager) verifyOriginURL(ctx context.Context, subscribeURL, expectedSHA256, token string) (status, message string, err error) {
	allowLoop := allowLoopbackHTTP()
	if _, verr := netsec.ValidatePublicURL(subscribeURL, allowLoop); verr != nil {
		return "failed", "origin URL failed SSRF validation", verr
	}
	client := netsec.NewSafeHTTPClient(20*time.Second, allowLoop, nil, nil)
	if allowLoop && m.httpClient != nil {
		client = m.httpClient
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, subscribeURL, nil)
	if err != nil {
		return "failed", "build origin verify request failed", err
	}
	req.Header.Set("User-Agent", "RouteHelm-OriginVerify/1.0")
	req.Header.Set("Cache-Control", "no-cache")
	resp, err := client.Do(req)
	if err != nil {
		cleanMsg := m.scrubWithExtras(err.Error(), []string{token, subscribeURL})
		return "failed", "origin HTTP fetch failed: " + cleanMsg, fmt.Errorf("%w: %s", ErrPublishVerifyFailed, cleanMsg)
	}
	defer resp.Body.Close()

	body, rerr := io.ReadAll(io.LimitReader(resp.Body, 16<<20))
	if rerr != nil {
		return "failed", "origin read body failed", fmt.Errorf("%w: %v", ErrPublishVerifyFailed, rerr)
	}
	if resp.StatusCode != http.StatusOK {
		msg := fmt.Sprintf("origin returned HTTP %d (expected 200 OK)", resp.StatusCode)
		return "failed", msg, fmt.Errorf("%w: %s", ErrPublishVerifyFailed, msg)
	}
	sum := sha256.Sum256(body)
	gotSHA := hex.EncodeToString(sum[:])
	if !strings.EqualFold(gotSHA, expectedSHA256) {
		msg := fmt.Sprintf("origin SHA-256 mismatch (got %s, want %s)", gotSHA[:12], expectedSHA256[:12])
		return "failed", msg, fmt.Errorf("%w: %s", ErrPublishVerifyFailed, msg)
	}
	return "verified", fmt.Sprintf("HTTP 200 OK · SHA-256 matched (%s)", gotSHA[:12]), nil
}

// InitPublishHost probes the bound public host for Caddy/Nginx; when confirmed==true it ensures
// <remoteDir>/s exists and, if bare, installs/configures lightweight single-binary Caddy serving ONLY /s/*.
func (m *Manager) InitPublishHost(ctx context.Context, hostID, remoteDir, publicBaseURL string, confirmed bool) (PublishHostProbeResult, error) {
	cleanHostID := strings.TrimSpace(hostID)
	if cleanHostID == "" {
		return PublishHostProbeResult{}, fmt.Errorf("%w: hostId is required", ErrInvalidInput)
	}
	if m.sshMgr == nil {
		return PublishHostProbeResult{}, errors.New("ssh manager unavailable")
	}
	if m.store != nil {
		hostRec, err := m.store.GetHost(ctx, cleanHostID)
		if err != nil {
			return PublishHostProbeResult{}, fmt.Errorf("host %q not found: %w", cleanHostID, err)
		}
		if elig := probe.EvaluatePanelHostEligibility(hostRec); !elig.Eligible {
			return PublishHostProbeResult{}, fmt.Errorf("%w: host %q (%s) rejected — %s (%s)", probe.ErrHostIneligibleForPanel, elig.Name, cleanHostID, elig.Reason, elig.ReasonEn)
		}
		// Auto-discover remoteDir / publicBaseURL from any profile bound to this host when omitted
		if strings.TrimSpace(remoteDir) == "" || strings.TrimSpace(publicBaseURL) == "" {
			if profiles, perr := m.store.ListSubscriptionProfiles(ctx); perr == nil {
				for _, p := range profiles {
					if strings.TrimSpace(p.PublishHostID) == cleanHostID {
						if strings.TrimSpace(remoteDir) == "" && strings.TrimSpace(p.RemoteDir) != "" {
							remoteDir = p.RemoteDir
						}
						if strings.TrimSpace(publicBaseURL) == "" && strings.TrimSpace(p.PublicBaseURL) != "" {
							publicBaseURL = p.PublicBaseURL
						}
						break
					}
				}
			}
		}
	}
	cleanDir := "/srv/routehelm-sub"
	if strings.TrimSpace(remoteDir) != "" {
		var derr error
		cleanDir, derr = ValidateRemoteDir(remoteDir)
		if derr != nil {
			return PublishHostProbeResult{}, derr
		}
	}

	probeCmd := `sh -c 'C=0; N=0; command -v caddy >/dev/null 2>&1 && C=1; command -v nginx >/dev/null 2>&1 && N=1; echo "CADDY=$C NGINX=$N"'`
	res, err := m.sshMgr.ExecCommand(ctx, cleanHostID, probeCmd, ssh.ExecOptions{Timeout: 20 * time.Second, Mutating: false})
	if err != nil {
		return PublishHostProbeResult{}, err
	}
	hasCaddy := strings.Contains(res.Stdout, "CADDY=1")
	hasNginx := strings.Contains(res.Stdout, "NGINX=1")

	detected := "none"
	if hasCaddy {
		detected = "caddy"
	} else if hasNginx {
		detected = "nginx"
	}

	out := PublishHostProbeResult{
		HostID:               cleanHostID,
		DetectedServer:       detected,
		CaddyInstalled:       hasCaddy,
		NginxInstalled:       hasNginx,
		RecommendedRemoteDir: cleanDir,
		Ready:                hasCaddy || hasNginx,
		RequiresConfirm:      !confirmed,
	}

	if !confirmed {
		if hasCaddy {
			out.Summary = fmt.Sprintf("检测到已安装 Caddy，确认后将初始化目录 %s/s 并应用只读 /s/* 静态托管规则。", cleanDir)
		} else if hasNginx {
			out.Summary = fmt.Sprintf("检测到已安装 Nginx，确认后将初始化目录 %s/s（请确保 Nginx 已反代 /s/* 指向该目录）。", cleanDir)
		} else {
			out.Summary = fmt.Sprintf("目标主机尚未安装 Web 服务，确认后将安装轻量单二进制 Caddy，仅只读暴露 %s/s/*（禁止列目录、关闭缓存与索引）。", cleanDir)
		}
		return out, nil
	}

	// Confirmed initialization
	siteAddr := ":80"
	if trimmedBase := strings.TrimSpace(publicBaseURL); trimmedBase != "" {
		validBase, berr := ValidatePublicBaseURL(trimmedBase)
		if berr != nil {
			return out, berr
		}
		if u, perr := url.Parse(validBase); perr == nil && u.Host != "" {
			if u.Scheme == "https" {
				siteAddr = u.Host
			} else {
				siteAddr = "http://" + u.Host
			}
		}
	}
	caddyfile := fmt.Sprintf(`%s {
	handle /s/* {
		root * %s
		header Cache-Control "no-store"
		header X-Robots-Tag "noindex, nofollow"
		header -Server
		file_server {
			hide *.tmp *.bak
		}
	}
	handle {
		respond 404
	}
}
`, siteAddr, cleanDir)

	initCmd := fmt.Sprintf(
		"mkdir -p %s && chmod 755 %s %s",
		posixQuote(path.Join(cleanDir, "s")), posixQuote(cleanDir), posixQuote(path.Join(cleanDir, "s")),
	)
	if !hasCaddy && !hasNginx {
		initCmd += ` && if ! command -v caddy >/dev/null 2>&1; then (command -v apt-get >/dev/null 2>&1 && apt-get update -qq && apt-get install -y -qq caddy || command -v apk >/dev/null 2>&1 && apk add --no-cache caddy || true); fi`
	}
	resInit, err := m.sshMgr.ExecCommand(ctx, cleanHostID, initCmd, ssh.ExecOptions{Timeout: 90 * time.Second, Mutating: true})
	if err != nil || resInit.ExitCode != 0 {
		detail := strings.TrimSpace(resInit.Stderr)
		if detail == "" && err != nil {
			detail = err.Error()
		}
		return out, fmt.Errorf("init publish host failed (exit=%d): %s", resInit.ExitCode, m.scrubStr(detail))
	}

	if hasCaddy || !hasNginx {
		// Write hardened Caddyfile via SFTP (safe backup!)
		if _, serr := m.sshMgr.SaveTextFile(ctx, cleanHostID, "/etc/caddy/Caddyfile", caddyfile, true); serr != nil {
			return out, fmt.Errorf("write /etc/caddy/Caddyfile failed: %w", serr)
		}
		_, _ = m.sshMgr.ExecCommand(ctx, cleanHostID, "systemctl reload caddy || systemctl restart caddy || rc-service caddy restart || true", ssh.ExecOptions{
			Timeout:  20 * time.Second,
			Mutating: true,
		})
		out.DetectedServer = "caddy"
		out.CaddyInstalled = true
		out.InstalledNow = !hasCaddy
	}
	out.Ready = true
	out.RequiresConfirm = false
	out.Summary = fmt.Sprintf("发布主机已就绪（%s），静态目录 %s/s 已初始化，仅只读托管 /s/* 路径。", out.DetectedServer, cleanDir)
	return out, nil
}

func writeFileAtomic0600(destPath string, data []byte) error {
	cleanPath, err := filepath.Abs(strings.TrimSpace(destPath))
	if err != nil {
		return err
	}
	if strings.ContainsRune(cleanPath, 0) {
		return fmt.Errorf("%w: invalid export path", ErrInvalidInput)
	}
	dir := filepath.Dir(cleanPath)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".sub-export-*.tmp")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	ok := false
	defer func() {
		if !ok {
			_ = os.Remove(tmpName)
		}
	}()
	_ = tmp.Chmod(0o600)
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpName, cleanPath); err != nil {
		_ = os.Remove(cleanPath)
		if rerr := os.Rename(tmpName, cleanPath); rerr != nil {
			return rerr
		}
	}
	_ = os.Chmod(cleanPath, 0o600)
	ok = true
	return nil
}
