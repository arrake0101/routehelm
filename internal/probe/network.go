package probe

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	gossh "golang.org/x/crypto/ssh"

	"routehelm/internal/ssh"
	"routehelm/internal/store"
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

type ProbeSnapshot struct {
	HostID   string         `json:"hostId"`
	Facts    HostFacts      `json:"facts"`
	Network  NetworkMetrics `json:"network"`
	Unlock   []UnlockStatus `json:"unlock"`
	Fraud    FraudReport    `json:"fraud"`
	ProbedAt string         `json:"probedAt"`
	Stale    bool           `json:"stale"`
	Error    string         `json:"error,omitempty"`
}

// MeasureDirectRTT performs N parallel TCP + SSH-2.0 banner probes against host:port
// to measure genuine RTT and connection/banner drop loss without shelling out.
func MeasureDirectRTT(ctx context.Context, host string, port int, samples int) NetworkMetrics {
	if samples <= 0 {
		samples = 8
	}
	if port <= 0 {
		port = 22
	}
	addr := net.JoinHostPort(strings.TrimSpace(host), strconv.Itoa(port))

	type sampleRes struct {
		rttMs int
		ok    bool
		err   string
	}
	results := make([]sampleRes, samples)
	var wg sync.WaitGroup
	for i := 0; i < samples; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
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
				results[idx] = sampleRes{ok: false, err: err.Error()}
				return
			}
			defer conn.Close()
			_ = conn.SetReadDeadline(time.Now().Add(timeout))
			line, rerr := bufio.NewReader(conn).ReadString('\n')
			if rerr != nil || !strings.HasPrefix(line, "SSH-") {
				errStr := "banner timeout"
				if rerr != nil {
					errStr = rerr.Error()
				}
				results[idx] = sampleRes{ok: false, err: errStr}
				return
			}
			ms := int(time.Since(start).Milliseconds())
			if ms < 1 {
				ms = 1
			}
			results[idx] = sampleRes{rttMs: ms, ok: true}
		}(i)
	}
	wg.Wait()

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

// ProbeUnlockMatrix runs real read-only HTTP checks from inside the remote VPS via curl/wget -4.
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
		safeURL := strings.ReplaceAll(t.URL, `'`, "")
		scriptLines = append(scriptLines, fmt.Sprintf(
			`RES=$(curl -4 -sSL -m 5 -w "\nHTTP_CODE=%%{http_code}" '%s' 2>/dev/null || wget -4 -qO- -T 5 '%s' 2>/dev/null || true); echo "UNLOCK|%s|$(echo "$RES" | tr '\n' ' ' | head -c 240)"`,
			safeURL, safeURL, t.Service,
		))
	}
	cmd := "sh -c '" + strings.Join(scriptLines, "; ") + "'"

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

var reRegionCode = regexp.MustCompile(`(?i)(?:loc=|region[=:]\s*|country[=:]\s*|UNLOCKED[:\s]+)([A-Z]{2,4})\b`)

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
		switch {
		case strings.Contains(low, "blocked") || strings.Contains(low, "unsupported") || strings.Contains(low, "http_code=403") || strings.Contains(low, "http_code=451"):
			st.Status = "Blocked"
		case strings.Contains(low, "full") || strings.Contains(low, "unlocked") || strings.Contains(low, "http_code=200") || strings.Contains(low, "loc="):
			st.Status = "Unlocked"
			if strings.Contains(low, "full") {
				st.Region = "Full"
			} else if strings.Contains(low, "cdn") {
				st.Region = "CDN"
			} else if m := reRegionCode.FindStringSubmatch(body); len(m) >= 2 {
				st.Region = strings.ToUpper(m[1])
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

var reFraudScore = regexp.MustCompile(`(?i)Fraud\s*Score\s*[:=]\s*(\d{1,3})`)

// ProbeFraudScore queries Scamalytics (or ROUTEHELM_SCAMALYTICS_URL) for IP risk score.
func ProbeFraudScore(ctx context.Context, client *gossh.Client, publicIP string) FraudReport {
	rep := FraudReport{
		Score:     -1,
		RiskLevel: "unknown",
		Provider:  "Scamalytics",
		PublicIP:  strings.TrimSpace(publicIP),
	}

	baseURL := strings.TrimSpace(os.Getenv("ROUTEHELM_SCAMALYTICS_URL"))
	if baseURL != "" {
		targetURL := strings.ReplaceAll(baseURL, "{ip}", rep.PublicIP)
		if !strings.Contains(baseURL, "{ip}") && rep.PublicIP != "" {
			targetURL = strings.TrimRight(baseURL, "/") + "/ip/" + rep.PublicIP
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, targetURL, nil)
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
	}

	if client != nil {
		target := "https://scamalytics.com/ip/" + rep.PublicIP
		if baseURL != "" {
			target = strings.ReplaceAll(baseURL, "{ip}", rep.PublicIP)
		}
		sess, err := client.NewSession()
		if err == nil {
			defer sess.Close()
			cmd := fmt.Sprintf(`sh -c "curl -4 -sSL -m 5 '%s' 2>/dev/null || wget -4 -qO- -T 5 '%s' 2>/dev/null || true"`, target, target)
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

// RunHostProbe performs a strictly zero-write probe of RTT, HostFacts, unlock matrix, and fraud score,
// preserving cached probe data with Stale=true if refresh fails.
func RunHostProbe(ctx context.Context, sshMgr *ssh.Manager, st *store.Store, hostID string) (ProbeSnapshot, error) {
	host, err := st.GetHost(ctx, hostID)
	if err != nil {
		return ProbeSnapshot{}, err
	}

	var prev ProbeSnapshot
	_ = json.Unmarshal([]byte(host.ProbeJSON), &prev)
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

	netMetrics := MeasureDirectRTT(ctx, host.Host, host.Port, 8)
	if !netMetrics.Reachable {
		prev.HostID = host.ID
		prev.Network = netMetrics
		prev.Stale = true
		prev.Error = netMetrics.Error
		if prev.Error == "" {
			prev.Error = "host unreachable"
		}
		probeBytes, _ := json.Marshal(prev)
		_ = st.UpdateHostProbe(ctx, host.ID, "offline", -1, prevFactsJSON, string(probeBytes), host.UsedBwGB)
		return prev, fmt.Errorf("probe %s unreachable: %s", host.Name, prev.Error)
	}

	var (
		facts    HostFacts
		unlock   []UnlockStatus
		fraud    FraudReport
		factsErr error
		stale    bool
		errMsg   string
	)
	if sshMgr != nil {
		client, _, derr := sshMgr.GetOrDialClient(ctx, host.ID)
		if derr != nil {
			prev.HostID = host.ID
			prev.Network = netMetrics
			prev.Stale = true
			prev.Error = derr.Error()
			status := "error"
			if strings.Contains(strings.ToLower(derr.Error()), "auth") {
				status = "auth_failed"
			}
			probeBytes, _ := json.Marshal(prev)
			_ = st.UpdateHostProbe(ctx, host.ID, status, netMetrics.AvgRTTMs, prevFactsJSON, string(probeBytes), host.UsedBwGB)
			return prev, derr
		}
		if f, ferr := CollectHostFacts(ctx, client); ferr == nil {
			facts = f
		} else {
			factsErr = ferr
			facts = prev.Facts
			stale = true
			errMsg = ferr.Error()
		}
		unlock = ProbeUnlockMatrix(ctx, client)
		pubIP := facts.PublicIP
		if pubIP == "" {
			pubIP = host.Host
		}
		fraud = ProbeFraudScore(ctx, client, pubIP)
	}

	if facts.MonthlyBwGB == 0 {
		facts.MonthlyBwGB = host.MonthlyBwGB
	}
	if facts.UsedBwGB == 0 {
		facts.UsedBwGB = host.UsedBwGB
	}
	if facts.PortRange == "" && host.PortRange != "" {
		facts.PortRange = host.PortRange
		facts.NetworkMode = host.NetworkMode
	}

	snap := ProbeSnapshot{
		HostID:   host.ID,
		Facts:    facts,
		Network:  netMetrics,
		Unlock:   unlock,
		Fraud:    fraud,
		ProbedAt: time.Now().UTC().Format(time.RFC3339),
		Stale:    stale,
		Error:    errMsg,
	}
	factsBytes, _ := json.Marshal(facts)
	probeBytes, _ := json.Marshal(snap)

	_ = st.UpdateHostProbe(ctx, host.ID, "online", netMetrics.AvgRTTMs, string(factsBytes), string(probeBytes), facts.UsedBwGB)
	return snap, factsErr
}
