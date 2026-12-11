package probe

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"

	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"

	gossh "golang.org/x/crypto/ssh"

	"routehelm/internal/lazyre"
	"routehelm/internal/ssh"
	"routehelm/internal/store"
	"routehelm/internal/vault"
)

type NetworkMetrics struct {
	AvgRTTMs  int     `json:"avgRttMs"`
	MinRTTMs  int     `json:"minRttMs"`
	MaxRTTMs  int     `json:"maxRttMs"`
	LossPct   float64 `json:"lossPct"`
	Samples   int     `json:"samples"`
	Reachable bool    `json:"reachable"`
	Error     string  `json:"error,omitempty"`
}

type UnlockStatus struct {
	Service string `json:"service"`
	Status  string `json:"status"` // Unlocked | Blocked | Unknown
	Region  string `json:"region,omitempty"`
	Detail  string `json:"detail,omitempty"`
}

type FraudReport struct {
	Score     int    `json:"score"`
	RiskLevel string `json:"riskLevel"` // low | medium | high | unknown
	Provider  string `json:"provider"`
	PublicIP  string `json:"publicIp,omitempty"`
	Error     string `json:"error,omitempty"`
}

type PhysicalDirectProbeResult struct {
	PhysicalDirectReachable bool   `json:"physicalDirectReachable"`
	PhysicalDirectRttMs     int    `json:"physicalDirectRttMs"`
	PhysicalNicName         string `json:"physicalNicName,omitempty"`
	PhysicalLocalIP         string `json:"physicalLocalIp,omitempty"`
	TargetHost              string `json:"targetHost,omitempty"`
	TargetPort              int    `json:"targetPort,omitempty"`
	ResolvedIP              string `json:"resolvedIp,omitempty"`
	TunBypassVerified       bool   `json:"tunBypassVerified"`
	ErrorCode               string `json:"errorCode,omitempty"`
	PhysicalDirectError     string `json:"physicalDirectError,omitempty"`
	ProbedAt                string `json:"probedAt"`
}

type ProbeSnapshot struct {
	HostID         string                     `json:"hostId"`
	Facts          HostFacts                  `json:"facts"`
	HostFacts      *HostFacts                 `json:"hostfacts,omitempty"`
	Network        NetworkMetrics             `json:"network"`
	DirectProbe    *PhysicalDirectProbeResult `json:"directProbe,omitempty"`
	IPQuality      *IPQualityReport           `json:"ipQuality,omitempty"`
	ProtocolDeploy *SingBoxDeploySummary      `json:"protocolDeploy,omitempty"`
	Speedtest      *SpeedtestV1Report         `json:"speedtest,omitempty"`
	Unlock         []UnlockStatus             `json:"unlock"`
	Fraud          FraudReport                `json:"fraud"`
	ProbedAt       string                     `json:"probedAt"`
	Stale          bool                       `json:"stale"`
	Error          string                     `json:"error,omitempty"`
}

// ListPhysicalNICs returns all active local non-TUN, non-loopback physical network adapters.
func ListPhysicalNICs() ([]ssh.PhysicalNICInfo, error) {
	return ssh.ListPhysicalNICs()
}

// ProbePhysicalDirectTCP explicitly binds a local non-TUN physical NIC to test genuine direct TCP reachability
// and RTT to host:port — completely separated from TUN-routed or proxied SSH management channels!
func ProbePhysicalDirectTCP(ctx context.Context, host string, port int, preferredNic string) PhysicalDirectProbeResult {
	return probePhysicalDirectTCP(ctx, host, port, preferredNic, false)
}

func probePhysicalDirectTCP(ctx context.Context, host string, port int, preferredNic string, verifySSHBanner bool) PhysicalDirectProbeResult {
	now := time.Now().UTC().Format(time.RFC3339)
	if port <= 0 {
		port = 22
	}
	canonical := CanonicalizeHost(host)
	res := PhysicalDirectProbeResult{
		PhysicalDirectRttMs: -1,
		TargetHost:          canonical,
		TargetPort:          port,
		ProbedAt:            now,
	}
	if canonical == "" {
		res.ErrorCode = DirectProbeErrEmptyHost
		res.PhysicalDirectError = "target host is empty"
		return res
	}

	hooks := activeDirectProbeHooks()
	resolved := resolvePhysicalDirectTarget(ctx, canonical, preferredNic, hooks)
	if resolved.nicName != "" {
		res.PhysicalNicName = resolved.nicName
	}
	if resolved.localIP != nil {
		res.PhysicalLocalIP = resolved.localIP.String()
		res.TunBypassVerified = true
	}
	if resolved.errorCode != "" {
		res.PhysicalDirectReachable = false
		res.ErrorCode = resolved.errorCode
		res.PhysicalDirectError = resolved.errorText
		if resolved.sawFakeIP != "" {
			res.ResolvedIP = resolved.sawFakeIP
		} else if len(resolved.ips) > 0 {
			res.ResolvedIP = resolved.ips[0].String()
		}
		return res
	}
	if len(resolved.ips) == 0 {
		res.PhysicalDirectReachable = false
		res.ErrorCode = DirectProbeErrDNSFailed
		res.PhysicalDirectError = fmt.Sprintf("no routable IP resolved for %s", canonical)
		return res
	}

	maxCandidates := len(resolved.ips)
	if maxCandidates > 2 {
		maxCandidates = 2
	}
	perAttemptTimeout := 3 * time.Second
	if maxCandidates > 1 {
		perAttemptTimeout = 2500 * time.Millisecond
	}

	var lastErr error
	var lastErrCode string
	var lastErrText string
	var lastIP string

	for i := 0; i < maxCandidates; i++ {
		if ctx.Err() != nil {
			lastErr = ctx.Err()
			lastErrCode = ClassifyDirectProbeError(lastErr, lastErr.Error())
			lastErrText = lastErr.Error()
			break
		}
		candIP := resolved.ips[i]
		lastIP = candIP.String()

		timeout := perAttemptTimeout
		if dl, ok := ctx.Deadline(); ok {
			rem := time.Until(dl)
			if rem <= 0 {
				lastErr = context.DeadlineExceeded
				lastErrCode = DirectProbeErrTimeout
				lastErrText = context.DeadlineExceeded.Error()
				break
			}
			if rem < timeout {
				timeout = rem
			}
		}

		var bindIP net.IP
		network := "tcp"
		if resolved.bindLocal && resolved.localIP != nil && !candIP.IsLoopback() {
			bindIP = resolved.localIP
			if candIP.To4() != nil {
				network = "tcp4"
			} else {
				network = "tcp6"
			}
		}

		// Measure pure direct TCP connect RTT (excluding DNS lookup latency)
		start := time.Now()
		conn, derr := hooks.dialTCP(ctx, network, directDialAddr(candIP, port), bindIP, timeout)
		if derr != nil {
			lastErr = derr
			lastErrCode = ClassifyDirectProbeError(derr, derr.Error())
			lastErrText = derr.Error()
			continue
		}
		if verifySSHBanner {
			_ = conn.SetReadDeadline(time.Now().Add(timeout))
			line, rerr := bufio.NewReader(conn).ReadString('\n')
			_ = conn.Close()
			if rerr != nil || !strings.HasPrefix(line, "SSH-") {
				res.PhysicalDirectReachable = false
				res.ResolvedIP = lastIP
				res.ErrorCode = DirectProbeErrSSHBanner
				if rerr != nil {
					res.PhysicalDirectError = "ssh banner: " + rerr.Error()
				} else {
					res.PhysicalDirectError = "ssh banner timeout"
				}
				return res
			}
		} else {
			_ = conn.Close()
		}
		ms := int(time.Since(start).Milliseconds())
		if ms < 1 {
			ms = 1
		}
		res.PhysicalDirectReachable = true
		res.PhysicalDirectRttMs = ms
		res.ResolvedIP = lastIP
		res.ErrorCode = ""
		res.PhysicalDirectError = ""
		return res
	}

	res.PhysicalDirectReachable = false
	res.ResolvedIP = lastIP
	if lastErrCode == "" {
		lastErrCode = ClassifyDirectProbeError(lastErr, lastErrText)
	}
	res.ErrorCode = lastErrCode
	res.PhysicalDirectError = lastErrText
	return res
}

// MeasureDirectRTT performs N paced sequential TCP + SSH-2.0 banner probes against host:port
// to measure genuine RTT and connection/banner drop loss without triggering ufw limit / fail2ban bursts.
func MeasureDirectRTT(ctx context.Context, host string, port int, samples int) NetworkMetrics {
	if samples <= 0 {
		samples = 4
	}
	if port <= 0 {
		port = 22
	}
	canonical := CanonicalizeHost(host)
	addr := net.JoinHostPort(canonical, strconv.Itoa(port))

	type sampleRes struct {
		rttMs int
		ok    bool
		err   string
	}
	results := make([]sampleRes, samples)
	for i := 0; i < samples; i++ {
		if i > 0 {
			timer := time.NewTimer(40 * time.Millisecond)
			select {
			case <-ctx.Done():
				timer.Stop()
				results[i] = sampleRes{ok: false, err: ctx.Err().Error()}
				continue
			case <-timer.C:
			}
		}
		timeout := 3 * time.Second
		if dl, ok := ctx.Deadline(); ok {
			if rem := time.Until(dl); rem > 0 && rem < timeout {
				timeout = rem
			}
		}
		start := time.Now()
		dialer := &net.Dialer{Timeout: timeout}
		conn, err := dialer.DialContext(ctx, "tcp", addr)
		if err != nil {
			results[i] = sampleRes{ok: false, err: err.Error()}
			continue
		}
		_ = conn.SetReadDeadline(time.Now().Add(timeout))
		line, rerr := bufio.NewReader(conn).ReadString('\n')
		_ = conn.Close()
		if rerr != nil || !strings.HasPrefix(line, "SSH-") {
			errStr := "banner timeout"
			if rerr != nil {
				errStr = rerr.Error()
			}
			results[i] = sampleRes{ok: false, err: errStr}
			continue
		}
		ms := int(time.Since(start).Milliseconds())
		if ms < 1 {
			ms = 1
		}
		results[i] = sampleRes{rttMs: ms, ok: true}
	}

	var okCount, sum, minRTT, maxRTT int
	var lastErr string
	for _, r := range results {
		if r.ok {
			okCount++
			sum += r.rttMs
			if minRTT == 0 || r.rttMs < minRTT {
				minRTT = r.rttMs
			}
			if r.rttMs > maxRTT {
				maxRTT = r.rttMs
			}
		} else if r.err != "" {
			lastErr = r.err
		}
	}

	loss := float64(samples-okCount) * 100.0 / float64(samples)
	if okCount == 0 {
		return NetworkMetrics{
			AvgRTTMs:  -1,
			MinRTTMs:  -1,
			MaxRTTMs:  -1,
			LossPct:   100.0,
			Samples:   samples,
			Reachable: false,
			Error:     lastErr,
		}
	}
	return NetworkMetrics{
		AvgRTTMs:  sum / okCount,
		MinRTTMs:  minRTT,
		MaxRTTMs:  maxRTT,
		LossPct:   loss,
		Samples:   samples,
		Reachable: true,
	}
}

type unlockTarget struct {
	Service string
	URL     string
}

var defaultUnlockTargets = []unlockTarget{
	{Service: "ChatGPT", URL: "https://chatgpt.com/cdn-cgi/trace"},
	{Service: "Claude", URL: "https://claude.ai/"},
	{Service: "Gemini", URL: "https://gemini.google.com/"},
	{Service: "Netflix", URL: "https://www.netflix.com/title/80018499"},
	{Service: "YouTube", URL: "https://www.youtube.com/"},
	{Service: "Disney+", URL: "https://www.disneyplus.com/"},
}

// IsNonPublicIP reports whether ip is RFC1918, CGNAT (100.64.0.0/10), loopback, link-local,
// multicast, or unspecified — i.e., not a publicly routable address suitable for Scamalytics.
func IsNonPublicIP(ip net.IP) bool {
	if ip == nil {
		return true
	}
	if ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsMulticast() || ip.IsUnspecified() {
		return true
	}
	if ip4 := ip.To4(); ip4 != nil {
		// Carrier-Grade NAT 100.64.0.0/10 (RFC 6598)
		if ip4[0] == 100 && ip4[1] >= 64 && ip4[1] <= 127 {
			return true
		}
	}
	return false
}

func validateProbeURL(raw string) (string, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return "", fmt.Errorf("probe URL cannot be empty")
	}
	for _, r := range s {
		if r < 0x20 || r == 0x7f || unicode.IsSpace(r) {
			return "", fmt.Errorf("probe URL contains invalid whitespace or control characters")
		}
	}
	if strings.ContainsAny(s, "$`;|&<>\\\"'") {
		return "", fmt.Errorf("probe URL contains disallowed shell metacharacters")
	}
	u, err := url.Parse(s)
	if err != nil {
		return "", fmt.Errorf("invalid probe URL: %w", err)
	}
	scheme := strings.ToLower(u.Scheme)
	if (scheme != "http" && scheme != "https") || u.Hostname() == "" {
		return "", fmt.Errorf("probe URL must use http:// or https:// with a valid host")
	}
	return s, nil
}

// ProbeUnlockMatrix runs real read-only HTTP checks from inside the remote VPS via curl/wget (IPv4/IPv6 dual-stack).
func ProbeUnlockMatrix(ctx context.Context, client *gossh.Client) []UnlockStatus {
	targets := loadUnlockTargets()
	out := make([]UnlockStatus, 0, len(targets))
	if client == nil {
		for _, t := range targets {
			out = append(out, UnlockStatus{Service: t.Service, Status: "Unknown", Detail: "no ssh client"})
		}
		return out
	}

	var scriptLines []string
	for _, t := range targets {
		validURL, uerr := validateProbeURL(t.URL)
		if uerr != nil {
			continue
		}
		quotedURL := ssh.ShellQuote(validURL)
		quotedSvc := ssh.ShellQuote(t.Service)
		// Emit HTTP_CODE BEFORE body via awk so large HTML pages NEVER truncate the HTTP status code,
		// and omit -4 so IPv6-only hosts work natively on both curl and BusyBox wget.
		scriptLines = append(scriptLines, fmt.Sprintf(
			`if command -v curl >/dev/null 2>&1; then `+
				`RES=$(curl -sSL -m 6 -w '\n__RH_CODE__=%%{http_code}' %s 2>/dev/null | awk '/^__RH_CODE__=/{c=substr($0,13); next} {if(n<400){b=b $0 " "; n+=length($0)+1}} END{printf "HTTP_CODE=%%s %%s", (c!=""?c:"000"), b}'); `+
				`elif command -v wget >/dev/null 2>&1; then `+
				`RES=$(wget -S -qO- -T 6 %s 2>&1 | awk '/^[[:space:]]*HTTP\/[0-9.]+[[:space:]]+[0-9]{3}/{c=$2; next} {if(n<400){b=b $0 " "; n+=length($0)+1}} END{printf "HTTP_CODE=%%s %%s", (c!=""?c:"000"), b}'); `+
				`else RES=""; fi; `+
				`printf 'UNLOCK|%%s|%%s\n' %s "$(printf '%%s' "$RES" | tr '\r\n' '  ' | head -c 512)"`,
			quotedURL, quotedURL, quotedSvc,
		))
	}
	if len(scriptLines) == 0 {
		for _, t := range targets {
			out = append(out, UnlockStatus{Service: t.Service, Status: "Unknown", Detail: "no valid unlock probe targets"})
		}
		return out
	}
	cmd := "sh -c " + ssh.ShellQuote(strings.Join(scriptLines, "; "))

	sess, err := client.NewSession()
	if err != nil {
		for _, t := range targets {
			out = append(out, UnlockStatus{Service: t.Service, Status: "Unknown", Detail: err.Error()})
		}
		return out
	}
	defer sess.Close()

	type cmdRes struct {
		out []byte
		err error
	}
	ch := make(chan cmdRes, 1)
	go func() {
		rawOut, cerr := sess.CombinedOutput(cmd)
		ch <- cmdRes{out: rawOut, err: cerr}
	}()

	var raw []byte
	select {
	case <-ctx.Done():
		_ = sess.Close()
		for _, t := range targets {
			out = append(out, UnlockStatus{Service: t.Service, Status: "Unknown", Detail: ctx.Err().Error()})
		}
		return out
	case r := <-ch:
		raw = r.out
	}
	parsed := parseUnlockLines(string(raw), targets)
	return parsed
}

func loadUnlockTargets() []unlockTarget {
	out := append([]unlockTarget(nil), defaultUnlockTargets...)
	raw := strings.TrimSpace(os.Getenv("ROUTEHELM_UNLOCK_PROBE_MAP"))
	if raw == "" {
		return out
	}
	var custom map[string]string
	if err := json.Unmarshal([]byte(raw), &custom); err != nil {
		return out
	}
	for i := range out {
		if u, ok := custom[out[i].Service]; ok && strings.TrimSpace(u) != "" {
			out[i].URL = strings.TrimSpace(u)
		}
	}
	return out
}

var (
	reRegionCode            = lazyre.Regexp{Pattern: `(?i)(?:^|[\s|;])(?:loc=|region[=:]\s*|country[=:]\s*|unlocked[:\s]+)([A-Z]{2,4})\b`}
	reHTTPCode              = lazyre.Regexp{Pattern: `(?i)\bHTTP_CODE=(\d{3})\b`}
	reTraceLoc              = lazyre.Regexp{Pattern: `(?i)\bloc=([A-Z]{2})\b`}
	chatGPTBlockedCountries = map[string]bool{
		"CN": true, "HK": true, "MO": true, "RU": true, "BY": true,
		"IR": true, "KP": true, "SY": true, "CU": true, "VE": true, "AF": true,
	}
)

func parseUnlockLines(raw string, targets []unlockTarget) []UnlockStatus {
	byService := make(map[string]UnlockStatus, len(targets))
	for _, line := range strings.Split(strings.ReplaceAll(raw, "\r\n", "\n"), "\n") {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, "UNLOCK|") {
			continue
		}
		parts := strings.SplitN(line, "|", 3)
		if len(parts) < 3 {
			continue
		}
		svc, body := strings.TrimSpace(parts[1]), strings.TrimSpace(parts[2])
		st := UnlockStatus{Service: svc, Status: "Unknown", Detail: body}
		low := strings.ToLower(body)
		svcLow := strings.ToLower(svc)

		// 1. Structured fixture / explicit token format (e.g. "Unlocked:JP", "Unlocked:Full", "Unlocked:CDN", "Blocked")
		if strings.HasPrefix(low, "blocked") {
			st.Status = "Blocked"
			byService[svc] = st
			continue
		}
		if strings.HasPrefix(low, "unlocked") {
			st.Status = "Unlocked"
			if strings.HasPrefix(low, "unlocked:full") {
				st.Region = "Full"
			} else if strings.HasPrefix(low, "unlocked:cdn") {
				st.Region = "CDN"
			} else if m := reRegionCode.FindStringSubmatch(body); len(m) >= 2 {
				st.Region = strings.ToUpper(m[1])
			}
			byService[svc] = st
			continue
		}

		// 2. Real HTTP probe format: "HTTP_CODE=<3-digit> <body snippet>"
		httpCode := 0
		if m := reHTTPCode.FindStringSubmatch(body); len(m) >= 2 {
			httpCode, _ = strconv.Atoi(m[1])
		}
		if httpCode == 0 {
			// Connection failed / timeout / empty output -> Unknown
			byService[svc] = st
			continue
		}

		switch svcLow {
		case "chatgpt":
			loc := ""
			if m := reTraceLoc.FindStringSubmatch(body); len(m) >= 2 {
				loc = strings.ToUpper(m[1])
				st.Region = loc
			}
			if httpCode == 403 || httpCode == 451 ||
				strings.Contains(low, "unsupported_country") ||
				strings.Contains(low, "access denied") ||
				strings.Contains(low, "not available in your country") ||
				(loc != "" && chatGPTBlockedCountries[loc]) {
				st.Status = "Blocked"
			} else if httpCode >= 200 && httpCode < 400 && loc != "" {
				st.Status = "Unlocked"
			}
		case "netflix":
			// Non-original title (/title/80018499): 404/403/451 means blocked or originals-only -> Blocked.
			if httpCode == 404 || httpCode == 403 || httpCode == 451 ||
				strings.Contains(low, "not available") ||
				strings.Contains(low, "blocked") {
				st.Status = "Blocked"
			} else if httpCode >= 200 && httpCode < 300 {
				st.Status = "Unlocked"
				st.Region = "Full"
			}
		default:
			if httpCode == 403 || httpCode == 451 || httpCode == 404 ||
				strings.Contains(low, "unsupported_country") ||
				strings.Contains(low, "not available in your country") ||
				strings.Contains(low, "app unavailable") ||
				strings.Contains(low, "unsupported region") ||
				strings.Contains(low, "access denied") {
				st.Status = "Blocked"
			} else if httpCode >= 200 && httpCode < 400 {
				st.Status = "Unlocked"
				if m := reTraceLoc.FindStringSubmatch(body); len(m) >= 2 {
					st.Region = strings.ToUpper(m[1])
				}
			}
		}
		byService[svc] = st
	}

	out := make([]UnlockStatus, 0, len(targets))
	for _, t := range targets {
		if st, ok := byService[t.Service]; ok {
			out = append(out, st)
		} else {
			out = append(out, UnlockStatus{Service: t.Service, Status: "Unknown"})
		}
	}
	return out
}

var reFraudScore = lazyre.Regexp{Pattern: `(?i)Fraud\s*Score\s*[:=]\s*(\d{1,3})`}

// ProbeFraudScore queries Scamalytics (or ROUTEHELM_SCAMALYTICS_URL) for IP risk score.
func ProbeFraudScore(ctx context.Context, client *gossh.Client, publicIP string) FraudReport {
	cleanIP := CanonicalizeHost(publicIP)
	rep := FraudReport{
		Score:     -1,
		RiskLevel: "unknown",
		Provider:  "Scamalytics",
		PublicIP:  cleanIP,
	}

	baseURL := strings.TrimSpace(os.Getenv("ROUTEHELM_SCAMALYTICS_URL"))

	// Strictly validate IP before interpolating into any URL or remote command.
	if cleanIP != "" {
		parsedIP := net.ParseIP(cleanIP)
		if parsedIP == nil {
			rep.Error = "invalid public IP address"
			return rep
		}
		cleanIP = parsedIP.String()
		rep.PublicIP = cleanIP
		if baseURL == "" && IsNonPublicIP(parsedIP) {
			rep.Error = "non-public IP address cannot be queried on Scamalytics"
			return rep
		}
	}

	if baseURL != "" {
		targetURL := strings.ReplaceAll(baseURL, "{ip}", url.PathEscape(cleanIP))
		if !strings.Contains(baseURL, "{ip}") && cleanIP != "" {
			targetURL = strings.TrimRight(baseURL, "/") + "/ip/" + url.PathEscape(cleanIP)
		}
		if validURL, verr := validateProbeURL(targetURL); verr == nil {
			req, err := http.NewRequestWithContext(ctx, http.MethodGet, validURL, nil)
			if err == nil {
				httpClient := &http.Client{Timeout: 5 * time.Second}
				resp, derr := httpClient.Do(req)
				if derr == nil {
					defer resp.Body.Close()
					body, _ := io.ReadAll(io.LimitReader(resp.Body, 64*1024))
					if parsed, ok := parseFraudBody(string(body), rep.PublicIP); ok {
						return parsed
					}
				} else {
					rep.Error = derr.Error()
				}
			}
		} else {
			rep.Error = verr.Error()
		}
	}

	if client != nil {
		if cleanIP == "" && baseURL == "" {
			rep.Error = "no public IP available for Scamalytics"
			return rep
		}
		target := "https://scamalytics.com/ip/" + url.PathEscape(cleanIP)
		if baseURL != "" {
			target = strings.ReplaceAll(baseURL, "{ip}", url.PathEscape(cleanIP))
		}
		validTarget, verr := validateProbeURL(target)
		if verr != nil {
			if rep.Error == "" {
				rep.Error = verr.Error()
			}
			return rep
		}
		sess, err := client.NewSession()
		if err == nil {
			defer sess.Close()
			// Pass URL strictly as positional arg "$1" so untrusted strings never enter shell syntax,
			// and omit -4 so IPv6-only hosts can query dual-stack endpoints natively.
			cmd := `sh -c 'curl -sSL -m 5 "$1" 2>/dev/null || wget -qO- -T 5 "$1" 2>/dev/null || true' _ ` + ssh.ShellQuote(validTarget)
			type cmdRes struct {
				out []byte
				err error
			}
			ch := make(chan cmdRes, 1)
			go func() {
				out, cerr := sess.CombinedOutput(cmd)
				ch <- cmdRes{out: out, err: cerr}
			}()
			select {
			case <-ctx.Done():
				_ = sess.Close()
				if rep.Error == "" {
					rep.Error = ctx.Err().Error()
				}
				return rep
			case r := <-ch:
				if r.err == nil && len(r.out) > 0 {
					if parsed, ok := parseFraudBody(string(r.out), rep.PublicIP); ok {
						return parsed
					}
				}
			}
		}
	}

	return rep
}

func parseFraudBody(body, ip string) (FraudReport, bool) {
	rep := FraudReport{Provider: "Scamalytics", PublicIP: ip}
	var j struct {
		Score *int   `json:"score"`
		Risk  string `json:"risk"`
	}
	if err := json.Unmarshal([]byte(body), &j); err == nil && (j.Score != nil || strings.TrimSpace(j.Risk) != "") {
		if j.Score != nil {
			rep.Score = clampScore(*j.Score)
			rep.RiskLevel = normalizeRiskLevel(j.Risk, rep.Score)
		} else {
			rep.Score = -1
			rep.RiskLevel = normalizeRiskLevel(j.Risk, 0)
		}
		return rep, true
	}
	if m := reFraudScore.FindStringSubmatch(body); len(m) >= 2 {
		if sc, err := strconv.Atoi(m[1]); err == nil {
			rep.Score = clampScore(sc)
			rep.RiskLevel = normalizeRiskLevel("", rep.Score)
			return rep, true
		}
	}
	return FraudReport{}, false
}

func clampScore(s int) int {
	if s < 0 {
		return 0
	}
	if s > 100 {
		return 100
	}
	return s
}

func normalizeRiskLevel(raw string, score int) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "low", "medium", "high":
		return strings.ToLower(strings.TrimSpace(raw))
	}
	switch {
	case score < 30:
		return "low"
	case score <= 70:
		return "medium"
	default:
		return "high"
	}
}

// ProbeStageCallback receives progressive stage snapshots during multi-phase host probes
// (e.g. "direct_and_facts" -> "ip_quality") without waiting for slow unlock/IPQuality checks.
type ProbeStageCallback func(stage string, partial ProbeSnapshot)

// RunHostProbe performs a strictly zero-write probe of RTT, HostFacts, unlock matrix, and fraud score,
// preserving cached probe data with Stale=true if refresh fails.
func RunHostProbe(ctx context.Context, sshMgr *ssh.Manager, st *store.Store, hostID string) (ProbeSnapshot, error) {
	return RunHostProbeWithProgress(ctx, sshMgr, st, hostID, nil)
}

// RunHostProbeWithProgress performs RunHostProbe while incrementally persisting and reporting Stage 1
// (DirectProbe + HostFacts) immediately (~1-2s) before waiting on slower Unlock/Fraud checks.
func RunHostProbeWithProgress(ctx context.Context, sshMgr *ssh.Manager, st *store.Store, hostID string, onStage ProbeStageCallback) (ProbeSnapshot, error) {
	host, err := st.GetHost(ctx, hostID)
	if err != nil {
		return ProbeSnapshot{}, err
	}

	prev := ProbeSnapshot{
		Fraud: FraudReport{Score: -1, RiskLevel: "unknown"},
	}
	_ = json.Unmarshal([]byte(host.ProbeJSON), &prev)
	if prev.Fraud.Score == 0 && strings.TrimSpace(prev.Fraud.Provider) == "" && strings.TrimSpace(prev.Fraud.RiskLevel) == "" {
		prev.Fraud.Score = -1
		prev.Fraud.RiskLevel = "unknown"
	}
	var prevFacts HostFacts
	_ = json.Unmarshal([]byte(host.FactsJSON), &prevFacts)
	if prev.Facts.OS == "" {
		prev.Facts = prevFacts
	}
	prevFactsBytes, _ := json.Marshal(prev.Facts)
	prevFactsJSON := string(prevFactsBytes)
	if prevFactsJSON == "" {
		prevFactsJSON = "{}"
	}

	directRes := probePhysicalDirectTCP(ctx, host.Host, host.Port, host.SSHBindNIC, true)
	now := time.Now().UTC().Format(time.RFC3339)

	// Reuse the verified direct TCP RTT when physical direct probe succeeded (saving 4 redundant TCP dials);
	// only fall back to MeasureDirectRTT when direct NIC probe failed or could not bind.
	var netMetrics NetworkMetrics
	if directRes.PhysicalDirectReachable && directRes.PhysicalDirectRttMs > 0 {
		rtt := directRes.PhysicalDirectRttMs
		netMetrics = NetworkMetrics{
			AvgRTTMs:  rtt,
			MinRTTMs:  rtt,
			MaxRTTMs:  rtt,
			LossPct:   0,
			Samples:   1,
			Reachable: true,
		}
	} else {
		netMetrics = MeasureDirectRTT(ctx, host.Host, host.Port, 2)
	}
	if !netMetrics.Reachable && strings.ToLower(strings.TrimSpace(host.SSHRouteMode)) != "proxy" && strings.ToLower(strings.TrimSpace(host.SSHRouteMode)) != "jump" {
		prev.HostID = host.ID
		prev.Network = netMetrics
		prev.DirectProbe = &directRes
		prev.Stale = true
		prev.Error = netMetrics.Error
		if prev.Error == "" {
			prev.Error = "host unreachable"
		}
		_, _ = st.MergeHostProbeDimensions(ctx, nil, host.ID, "offline", -1, prevFactsJSON, map[string]any{
			"hostId":      host.ID,
			"network":     netMetrics,
			"directProbe": directRes,
			"fraud":       prev.Fraud,
			"probedAt":    now,
			"stale":       true,
			"error":       prev.Error,
		}, host.UsedBwGB)
		return prev, fmt.Errorf("probe %s unreachable: %s", host.Name, prev.Error)
	}

	var (
		facts    HostFacts
		unlock   []UnlockStatus
		fraud    = FraudReport{Score: -1, RiskLevel: "unknown"}
		factsErr error
		stale    bool
		errMsg   string
	)
	var v *vault.Vault
	if sshMgr != nil {
		v = sshMgr.Vault()
	}
	normalizeFacts := func(f *HostFacts) {
		if f.MonthlyBwGB == 0 {
			f.MonthlyBwGB = host.MonthlyBwGB
		}
		if f.UsedBwGB == 0 {
			f.UsedBwGB = host.UsedBwGB
		}
		if f.PortRange == "" && host.PortRange != "" {
			f.PortRange = host.PortRange
		}
		// Preserve explicit user-configured networkMode (e.g. "nat" or "ipv6_only") rather than
		// overwriting it with default "public_ip" when portRange is empty.
		if hostMode := strings.TrimSpace(host.NetworkMode); hostMode != "" && hostMode != "public_ip" {
			f.NetworkMode = hostMode
		} else if f.NetworkMode == "" {
			if hostMode != "" {
				f.NetworkMode = hostMode
			} else if f.PortRange != "" {
				f.NetworkMode = "nat"
			} else {
				f.NetworkMode = "public_ip"
			}
		}
	}

	if sshMgr != nil {
		sshStart := time.Now()
		client, _, derr := sshMgr.GetOrDialClient(ctx, host.ID)
		if derr != nil {
			prev.HostID = host.ID
			prev.Network = netMetrics
			prev.DirectProbe = &directRes
			prev.Stale = true
			prev.Error = derr.Error()
			status := "error"
			if strings.Contains(strings.ToLower(derr.Error()), "auth") {
				status = "auth_failed"
			}
			_, _ = st.MergeHostProbeDimensions(ctx, nil, host.ID, status, netMetrics.AvgRTTMs, prevFactsJSON, map[string]any{
				"hostId":      host.ID,
				"network":     netMetrics,
				"directProbe": directRes,
				"fraud":       prev.Fraud,
				"probedAt":    now,
				"stale":       true,
				"error":       prev.Error,
			}, host.UsedBwGB)
			return prev, derr
		}
		if !netMetrics.Reachable {
			// Proxy or Jump SSH succeeded even when direct TCP wasn't reachable — record SSH management RTT cleanly!
			ms := int(time.Since(sshStart).Milliseconds())
			if ms < 1 {
				ms = 1
			}
			netMetrics = NetworkMetrics{AvgRTTMs: ms, MinRTTMs: ms, MaxRTTMs: ms, LossPct: 0, Samples: 1, Reachable: true}
		}
		if f, ferr := CollectHostFacts(ctx, client); ferr == nil {
			facts = f
		} else {
			factsErr = ferr
			facts = prev.Facts
			stale = true
			errMsg = ferr.Error()
		}
		normalizeFacts(&facts)

		// Stage 1 progressive commit: persist & emit DirectProbe + HostFacts immediately (~1-2s)
		// so HostOverviewTab hydrates without waiting on slower Unlock/Fraud network checks.
		if onStage != nil && ctx.Err() == nil {
			stage1FactsCopy := facts
			stage1Snap := ProbeSnapshot{
				HostID:         host.ID,
				Facts:          facts,
				HostFacts:      &stage1FactsCopy,
				Network:        netMetrics,
				DirectProbe:    &directRes,
				IPQuality:      prev.IPQuality,
				ProtocolDeploy: prev.ProtocolDeploy,
				Speedtest:      prev.Speedtest,
				Unlock:         prev.Unlock,
				Fraud:          prev.Fraud,
				ProbedAt:       now,
				Stale:          stale,
				Error:          errMsg,
			}
			stage1FactsBytes, _ := json.Marshal(facts)
			_, _ = st.MergeHostProbeDimensions(ctx, v, host.ID, "online", netMetrics.AvgRTTMs, string(stage1FactsBytes), map[string]any{
				"hostId":      host.ID,
				"facts":       facts,
				"hostfacts":   facts,
				"network":     netMetrics,
				"directProbe": directRes,
				"probedAt":    now,
				"stale":       stale,
				"error":       errMsg,
			}, facts.UsedBwGB)
			onStage("direct_and_facts", stage1Snap)
			onStage("ip_quality", stage1Snap)
		}

		pubIP := resolvePublicIPForFraud(ctx, facts.PublicIP, host.Host)
		var wg sync.WaitGroup
		wg.Add(2)
		go func() {
			defer wg.Done()
			unlock = ProbeUnlockMatrix(ctx, client)
		}()
		go func() {
			defer wg.Done()
			fraud = ProbeFraudScore(ctx, client, pubIP)
		}()
		wg.Wait()
	} else {
		normalizeFacts(&facts)
	}

	factsCopy := facts
	snap := ProbeSnapshot{
		HostID:         host.ID,
		Facts:          facts,
		HostFacts:      &factsCopy,
		Network:        netMetrics,
		DirectProbe:    &directRes,
		IPQuality:      prev.IPQuality,
		ProtocolDeploy: prev.ProtocolDeploy,
		Speedtest:      prev.Speedtest,
		Unlock:         unlock,
		Fraud:          fraud,
		ProbedAt:       now,
		Stale:          stale,
		Error:          errMsg,
	}
	factsBytes, _ := json.Marshal(facts)
	_, _ = st.MergeHostProbeDimensions(ctx, v, host.ID, "online", netMetrics.AvgRTTMs, string(factsBytes), map[string]any{
		"hostId":      host.ID,
		"facts":       facts,
		"hostfacts":   facts,
		"network":     netMetrics,
		"directProbe": directRes,
		"unlock":      unlock,
		"fraud":       fraud,
		"probedAt":    now,
		"stale":       stale,
		"error":       errMsg,
	}, facts.UsedBwGB)
	return snap, factsErr
}

// RunReadOnlyAudit executes Wave 17 Steps ① (HostFacts + separated Physical NIC Direct Probe)
// and ② (xykt/IPQuality privacy-mode audit with graceful degradation) and incrementally merges
// ONLY the updated dimensions into hosts.probe_json without touching protocolDeploy or speedtest!
func RunReadOnlyAudit(ctx context.Context, sshMgr *ssh.Manager, st *store.Store, hostID string, preferredNIC string) (ProbeSnapshot, error) {
	return RunReadOnlyAuditWithProgress(ctx, sshMgr, st, hostID, preferredNIC, nil)
}

// RunReadOnlyAuditWithProgress runs RunReadOnlyAudit while committing and notifying Stage 1
// (DirectProbe + HostFacts) immediately before starting the slower privacy-mode IPQuality step.
func RunReadOnlyAuditWithProgress(ctx context.Context, sshMgr *ssh.Manager, st *store.Store, hostID string, preferredNIC string, onStage ProbeStageCallback) (ProbeSnapshot, error) {
	host, err := st.GetHost(ctx, hostID)
	if err != nil {
		return ProbeSnapshot{}, err
	}
	nicToUse := strings.TrimSpace(preferredNIC)
	if nicToUse == "" {
		nicToUse = strings.TrimSpace(host.SSHBindNIC)
	}

	var prev ProbeSnapshot
	_ = json.Unmarshal([]byte(host.ProbeJSON), &prev)

	now := time.Now().UTC().Format(time.RFC3339)
	directRes := ProbePhysicalDirectTCP(ctx, host.Host, host.Port, nicToUse)

	// Step ①b: Establish SSH management channel (honors system / proxy / jump / direct_nic!)
	sshStart := time.Now()
	client, _, derr := sshMgr.GetOrDialClient(ctx, host.ID)
	if derr != nil {
		prev.HostID = host.ID
		prev.DirectProbe = &directRes
		prev.Stale = true
		prev.ProbedAt = now
		prev.Error = derr.Error()
		status := "error"
		if strings.Contains(strings.ToLower(derr.Error()), "auth") {
			status = "auth_failed"
		}
		var v *vault.Vault
		if sshMgr != nil {
			v = sshMgr.Vault()
		}
		_, _ = st.MergeHostProbeDimensions(ctx, v, host.ID, status, -1, "", map[string]any{
			"hostId":      host.ID,
			"directProbe": directRes,
			"probedAt":    now,
			"stale":       true,
			"error":       prev.Error,
		}, 0)
		return prev, derr
	}
	sshRtt := int(time.Since(sshStart).Milliseconds())
	if sshRtt < 1 {
		sshRtt = 1
	}
	netMetrics := NetworkMetrics{
		AvgRTTMs:  sshRtt,
		MinRTTMs:  sshRtt,
		MaxRTTMs:  sshRtt,
		LossPct:   0,
		Samples:   1,
		Reachable: true,
	}

	// Step ①a: Collect zero-dependency POSIX HostFacts (Podman, serviceManager, egress IPv4/IPv6, DNS health, CPU/Swap/tools)
	facts, ferr := CollectHostFacts(ctx, client)
	stale := false
	errMsg := ""
	if ferr != nil {
		facts = prev.Facts
		stale = true
		errMsg = ferr.Error()
	}
	if facts.MonthlyBwGB == 0 {
		facts.MonthlyBwGB = host.MonthlyBwGB
	}
	if facts.UsedBwGB == 0 {
		facts.UsedBwGB = host.UsedBwGB
	}
	if facts.PortRange == "" && host.PortRange != "" {
		facts.PortRange = host.PortRange
	}
	if hostMode := strings.TrimSpace(host.NetworkMode); hostMode != "" && hostMode != "public_ip" {
		facts.NetworkMode = hostMode
	}

	var v *vault.Vault
	if sshMgr != nil {
		v = sshMgr.Vault()
	}
	if onStage != nil && ctx.Err() == nil {
		stage1FactsCopy := facts
		stage1Snap := ProbeSnapshot{
			HostID:         host.ID,
			Facts:          facts,
			HostFacts:      &stage1FactsCopy,
			Network:        netMetrics,
			DirectProbe:    &directRes,
			IPQuality:      prev.IPQuality,
			ProtocolDeploy: prev.ProtocolDeploy,
			Speedtest:      prev.Speedtest,
			Unlock:         prev.Unlock,
			Fraud:          prev.Fraud,
			ProbedAt:       now,
			Stale:          stale,
			Error:          errMsg,
		}
		stage1FactsBytes, _ := json.Marshal(facts)
		_, _ = st.MergeHostProbeDimensions(ctx, v, host.ID, "online", netMetrics.AvgRTTMs, string(stage1FactsBytes), map[string]any{
			"hostId":      host.ID,
			"facts":       facts,
			"hostfacts":   facts,
			"network":     netMetrics,
			"directProbe": directRes,
			"probedAt":    now,
			"stale":       stale,
			"error":       errMsg,
		}, facts.UsedBwGB)
		onStage("direct_and_facts", stage1Snap)
		onStage("ip_quality", stage1Snap)
	}

	// Step ②: Privacy-mode xykt/IPQuality with graceful degradation (NEVER aborts on single-source rate limits!)
	pubIPHint := facts.PublicIPv4
	if pubIPHint == "" {
		pubIPHint = facts.PublicIP
	}
	if pubIPHint == "" {
		pubIPHint = resolvePublicIPForFraud(ctx, facts.PublicIP, host.Host)
	}
	ipq, _ := RunIPQuality(ctx, client, IPQualityOptions{PublicIP: pubIPHint})

	// Derive backward-compatible FraudReport & Unlock slice from IPQuality
	unlock := ipq.Unlock
	if len(unlock) == 0 {
		unlock = prev.Unlock
	}
	fraud := prev.Fraud
	if fraud.Provider == "" {
		fraud = FraudReport{Score: -1, RiskLevel: "unknown", Provider: "IPPure", PublicIP: pubIPHint}
	}
	for _, src := range ipq.RiskSources {
		if !src.Degraded && src.Score >= 0 {
			fraud = FraudReport{
				Score:     src.Score,
				RiskLevel: src.RiskLevel,
				Provider:  src.Provider,
				PublicIP:  pubIPHint,
			}
			if strings.EqualFold(src.Provider, "IPPure") {
				break
			}
		}
	}

	factsCopy := facts
	snap := ProbeSnapshot{
		HostID:         host.ID,
		Facts:          facts,
		HostFacts:      &factsCopy,
		Network:        netMetrics,
		DirectProbe:    &directRes,
		IPQuality:      &ipq,
		ProtocolDeploy: prev.ProtocolDeploy,
		Speedtest:      prev.Speedtest,
		Unlock:         unlock,
		Fraud:          fraud,
		ProbedAt:       now,
		Stale:          stale,
		Error:          errMsg,
	}
	factsBytes, _ := json.Marshal(facts)
	_, _ = st.MergeHostProbeDimensions(ctx, v, host.ID, "online", netMetrics.AvgRTTMs, string(factsBytes), map[string]any{
		"hostId":      host.ID,
		"facts":       facts,
		"hostfacts":   facts,
		"network":     netMetrics,
		"directProbe": directRes,
		"ipQuality":   ipq,
		"unlock":      unlock,
		"fraud":       fraud,
		"probedAt":    now,
		"stale":       stale,
		"error":       errMsg,
	}, facts.UsedBwGB)
	return snap, nil
}

// resolvePublicIPForFraud chooses a publicly routable IP for Scamalytics:
// 1) facts.PublicIP if it parses as a public IP;
// 2) canonical host.Host if it parses as a public IP;
// 3) DNS lookup of host.Host if it is a domain name (picking the first public IP);
// 4) fallback to raw host.Host only when ROUTEHELM_SCAMALYTICS_URL is explicitly overridden (local tests).
func resolvePublicIPForFraud(ctx context.Context, factsIP, hostTarget string) string {
	if cand := CanonicalizeHost(factsIP); cand != "" {
		if ip := net.ParseIP(cand); ip != nil && !IsNonPublicIP(ip) {
			return ip.String()
		}
	}
	canonicalHost := CanonicalizeHost(hostTarget)
	if ip := net.ParseIP(canonicalHost); ip != nil {
		if !IsNonPublicIP(ip) || strings.TrimSpace(os.Getenv("ROUTEHELM_SCAMALYTICS_URL")) != "" {
			return ip.String()
		}
		return ""
	}
	if canonicalHost != "" {
		lookupCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
		defer cancel()
		if addrs, err := net.DefaultResolver.LookupIPAddr(lookupCtx, canonicalHost); err == nil {
			for _, a := range addrs {
				if a.IP != nil && !IsNonPublicIP(a.IP) {
					return a.IP.String()
				}
			}
		}
	}
	return ""
}
