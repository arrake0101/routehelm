package probe

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"net"
	"net/http"
	"os/exec"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	gossh "golang.org/x/crypto/ssh"

	"routehelm/internal/ssh"
)

// RouteHop represents one enriched router hop in an outbound or return trajectory.
type RouteHop struct {
	Hop             int     `json:"hop"`
	IP              string  `json:"ip"`
	MaskedIP        string  `json:"maskedIp"`
	RTTMs           float64 `json:"rttMs"`
	MinRTTMs        float64 `json:"minRttMs,omitempty"`
	MaxRTTMs        float64 `json:"maxRttMs,omitempty"`
	LossPct         float64 `json:"lossPct"`
	ASN             string  `json:"asn,omitempty"`
	Backbone        string  `json:"backbone"`      // CN2_GIA | CU_9929 | CMIN2 | CT_163 | CU_4837 | CMI | IIJ | SOFTBANK | NTT | PCCW | COGENT | HE | BGP_IEPL | LAN_GW | ISP_EDGE | TRANSIT | TIMEOUT
	BackboneLabel   string  `json:"backboneLabel"` // concise badge label
	Tier            string  `json:"tier"`          // premium | standard | congested | local | timeout
	ICMPRateLimited bool    `json:"icmpRateLimited"`
	RealBottleneck  bool    `json:"realBottleneck"`
}

// RouteTraceProgress streams live hop-by-hop progress to the UI panel and Agent chat card.
type RouteTraceProgress struct {
	RunID         string     `json:"runId"`
	ToolCallID    string     `json:"toolCallId,omitempty"`
	TargetType    string     `json:"targetType"` // host | node
	TargetID      string     `json:"targetId"`
	TargetName    string     `json:"targetName"`
	TargetAddress string     `json:"targetAddress"`
	HostID        string     `json:"hostId,omitempty"`
	Phase         string     `json:"phase"` // starting | outbound | return | done | error
	ProgressPct   int        `json:"progressPct"`
	CanReturn     bool       `json:"canReturn"`
	OutboundGrade string     `json:"outboundGrade,omitempty"`
	ReturnGrade   string     `json:"returnGrade,omitempty"`
	OutboundHops  []RouteHop `json:"outboundHops,omitempty"`
	ReturnHops    []RouteHop `json:"returnHops,omitempty"`
	DetourAnomaly string     `json:"detourAnomaly,omitempty"`
	Summary       string     `json:"summary,omitempty"`
	DirectRTTMs   int        `json:"directRttMs"`
	Error         string     `json:"error,omitempty"`
}

// RouteTraceResult holds the full bidirectional (or outbound-only) route trace verdict evidence.
type RouteTraceResult struct {
	TargetType    string     `json:"targetType"`
	TargetID      string     `json:"targetId"`
	TargetName    string     `json:"targetName"`
	TargetAddress string     `json:"targetAddress"`
	ResolvedIP    string     `json:"resolvedIp,omitempty"`
	HostID        string     `json:"hostId,omitempty"`
	PhysicalNIC   string     `json:"physicalNic,omitempty"`
	PhysicalIP    string     `json:"physicalIp,omitempty"`
	HomeEgressIP  string     `json:"homeEgressIp,omitempty"` // masked in JSON/UI when MaskHomeIP is requested
	CanReturn     bool       `json:"canReturn"`
	OutboundTool  string     `json:"outboundTool,omitempty"`
	ReturnTool    string     `json:"returnTool,omitempty"`
	OutboundGrade string     `json:"outboundGrade"`
	ReturnGrade   string     `json:"returnGrade"`
	OutboundHops  []RouteHop `json:"outboundHops"`
	ReturnHops    []RouteHop `json:"returnHops"`
	DetourAnomaly string     `json:"detourAnomaly,omitempty"`
	Summary       string     `json:"summary"`
	DirectRTTMs   int        `json:"directRttMs"`
	Error         string     `json:"error,omitempty"`
}

// RouteTraceRequest configures a dual outbound + optional SSH return route trace.
type RouteTraceRequest struct {
	RunID         string
	ToolCallID    string
	TargetType    string // "host" | "node"
	TargetID      string
	TargetName    string
	TargetHost    string
	TargetPort    int
	TargetRegion  string
	HostID        string
	PreferredNIC  string
	MaxHops       int
	OutboundOnly  bool
	ReturnOnly    bool
	SSHClient     *gossh.Client // when non-nil and !OutboundOnly, executes zero-install return trace
	RemoteExec    func(ctx context.Context, script string) (string, error)
	OnProgress    func(ev RouteTraceProgress)
}

// RouteTraceRunnerFunc allows deterministic unit tests without spawning OS tracert/SSH.
type RouteTraceRunnerFunc func(ctx context.Context, req RouteTraceRequest) (RouteTraceResult, error)

var (
	routeTraceRunnerMu sync.RWMutex
	routeTraceRunnerFn RouteTraceRunnerFunc
)

// SetRouteTraceRunnerForTest injects a deterministic mock route-trace runner for unit tests.
func SetRouteTraceRunnerForTest(fn RouteTraceRunnerFunc) {
	routeTraceRunnerMu.Lock()
	routeTraceRunnerFn = fn
	routeTraceRunnerMu.Unlock()
}

// RunRouteTrace executes physical-NIC outbound hop tracing and (when SSHClient is provided)
// zero-install remote VPS return hop tracing back to the user's real broadband egress IP.
func RunRouteTrace(ctx context.Context, req RouteTraceRequest) (RouteTraceResult, error) {
	routeTraceRunnerMu.RLock()
	mockFn := routeTraceRunnerFn
	routeTraceRunnerMu.RUnlock()
	if mockFn != nil {
		return mockFn(ctx, req)
	}

	maxHops := req.MaxHops
	if maxHops <= 0 || maxHops > 30 {
		maxHops = 22
	}
	port := req.TargetPort
	if port <= 0 {
		port = 22
	}
	cleanHost := CanonicalizeHost(req.TargetHost)
	out := RouteTraceResult{
		TargetType:    req.TargetType,
		TargetID:      req.TargetID,
		TargetName:    req.TargetName,
		TargetAddress: cleanHost,
		HostID:        req.HostID,
		CanReturn:     (req.SSHClient != nil || req.RemoteExec != nil) && !req.OutboundOnly,
		OutboundHops:  []RouteHop{},
		ReturnHops:    []RouteHop{},
		DirectRTTMs:   -1,
	}
	if cleanHost == "" {
		out.Error = "target host address is empty"
		return out, errors.New(out.Error)
	}

	emit := func(phase string, pct int) {
		if req.OnProgress == nil {
			return
		}
		req.OnProgress(RouteTraceProgress{
			RunID:         req.RunID,
			ToolCallID:    req.ToolCallID,
			TargetType:    out.TargetType,
			TargetID:      out.TargetID,
			TargetName:    out.TargetName,
			TargetAddress: out.TargetAddress,
			HostID:        out.HostID,
			Phase:         phase,
			ProgressPct:   pct,
			CanReturn:     out.CanReturn,
			OutboundGrade: out.OutboundGrade,
			ReturnGrade:   out.ReturnGrade,
			OutboundHops:  append([]RouteHop(nil), out.OutboundHops...),
			ReturnHops:    append([]RouteHop(nil), out.ReturnHops...),
			DetourAnomaly: out.DetourAnomaly,
			Summary:       out.Summary,
			DirectRTTMs:   out.DirectRTTMs,
			Error:         out.Error,
		})
	}

	emit("starting", 5)

	nicName, localIP, nicErr := ssh.ResolvePhysicalNICIP(req.PreferredNIC, cleanHost)
	if nicErr == nil && localIP != nil {
		out.PhysicalNIC = nicName
		out.PhysicalIP = localIP.String()
	}

	// Quick physical direct TCP RTT baseline
	directProbe := ProbePhysicalDirectTCP(ctx, cleanHost, port, req.PreferredNIC)
	if directProbe.PhysicalDirectReachable && directProbe.PhysicalDirectRttMs > 0 {
		out.DirectRTTMs = directProbe.PhysicalDirectRttMs
	}

	resolvedIP := resolveDirectTargetHostIP(ctx, cleanHost, localIP)
	if resolvedIP == "" {
		resolvedIP = cleanHost
	}
	out.ResolvedIP = resolvedIP

	// 1. Outbound Trace (Local Physical NIC -> Target)
	if !req.ReturnOnly {
		emit("outbound", 15)
		outHops, toolUsed, oerr := runLocalOutboundTraceroute(ctx, resolvedIP, localIP, maxHops, func(partial []RouteHop) {
			enriched, grade, _ := EnrichRouteHops(partial, false, req.TargetRegion)
			out.OutboundHops = enriched
			out.OutboundGrade = grade
			pct := 15 + int(math.Min(40, float64(len(enriched))*2.0))
			emit("outbound", pct)
		})
		out.OutboundTool = toolUsed
		if len(outHops) > 0 {
			enriched, grade, anomaly := EnrichRouteHops(outHops, false, req.TargetRegion)
			out.OutboundHops = enriched
			out.OutboundGrade = grade
			if anomaly != "" {
				out.DetourAnomaly = anomaly
			}
		} else if oerr != nil {
			out.Error = fmt.Sprintf("outbound trace failed: %v", oerr)
		}
	}

	// 2. Return Trace (Remote VPS via SSH -> Local Real Broadband Public IP)
	if (req.SSHClient != nil || req.RemoteExec != nil) && !req.OutboundOnly {
		emit("return", 60)
		homeIP := detectLocalBroadbandPublicIP(ctx, localIP, req.SSHClient, req.RemoteExec)
		if homeIP != "" {
			out.HomeEgressIP = MaskEndpointIP(homeIP)
			retHops, retTool, rerr := runRemoteSSHReturnTraceroute(ctx, req.SSHClient, req.RemoteExec, homeIP, maxHops)
			out.ReturnTool = retTool
			if len(retHops) > 0 {
				enriched, grade, anomaly := EnrichRouteHops(retHops, true, req.TargetRegion)
				out.ReturnHops = enriched
				out.ReturnGrade = grade
				if anomaly != "" {
					if out.DetourAnomaly != "" {
						out.DetourAnomaly += "; " + anomaly
					} else {
						out.DetourAnomaly = anomaly
					}
				}
			} else if rerr != nil && out.Error == "" {
				out.Error = fmt.Sprintf("return trace failed: %v", rerr)
			}
		} else {
			out.ReturnGrade = "UNAVAILABLE"
		}
	} else if !req.ReturnOnly {
		out.ReturnGrade = "NO_SSH"
	}

	out.Summary = buildRouteTraceSummary(out)
	emit("done", 100)
	return out, nil
}

func buildRouteTraceSummary(r RouteTraceResult) string {
	var parts []string
	if r.OutboundGrade != "" {
		parts = append(parts, fmt.Sprintf("Outbound=%s (%d hops)", r.OutboundGrade, len(r.OutboundHops)))
	}
	if r.CanReturn && len(r.ReturnHops) > 0 {
		parts = append(parts, fmt.Sprintf("Return=%s (%d hops)", r.ReturnGrade, len(r.ReturnHops)))
	} else if !r.CanReturn {
		parts = append(parts, "Return=outbound-only (no SSH)")
	}
	if r.DirectRTTMs > 0 {
		parts = append(parts, fmt.Sprintf("DirectRTT=%dms", r.DirectRTTMs))
	}
	if r.DetourAnomaly != "" {
		parts = append(parts, "Anomaly="+r.DetourAnomaly)
	}
	return strings.Join(parts, " | ")
}

// MaskRouteTraceForAI returns a privacy-masked copy of RouteTraceResult where local LAN and
// home broadband subscriber octets (first 2 outbound access hops, final return subscriber hop,
// and any LAN_GW / ISP_EDGE hop) are masked while 100% of carrier backbone hops, ASNs, and RTTs
// remain intact for LLM route diagnosis.
func MaskRouteTraceForAI(in RouteTraceResult) RouteTraceResult {
	cp := in
	cp.PhysicalIP = MaskEndpointIP(in.PhysicalIP)
	cp.HomeEgressIP = MaskEndpointIP(in.HomeEgressIP)
	cp.OutboundHops = make([]RouteHop, len(in.OutboundHops))
	for i, h := range in.OutboundHops {
		if i <= 1 || h.Tier == "local" || h.Backbone == "LAN_GW" || h.Backbone == "ISP_EDGE" {
			h.IP = h.MaskedIP
		}
		cp.OutboundHops[i] = h
	}
	cp.ReturnHops = make([]RouteHop, len(in.ReturnHops))
	nRet := len(in.ReturnHops)
	for i, h := range in.ReturnHops {
		if i == nRet-1 || h.Tier == "local" || h.Backbone == "LAN_GW" || h.Backbone == "ISP_EDGE" {
			h.IP = h.MaskedIP
		}
		cp.ReturnHops[i] = h
	}
	return cp
}

// MaskEndpointIP masks the last two octets of an IPv4 address (e.g. 116.230.45.88 -> 116.230.*.*)
// or the trailing segments of an IPv6 address (240e:3a1:1234:5678::1 -> 240e:3a1:*:*::*).
func MaskEndpointIP(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" || s == "*" || strings.Contains(s, "*") {
		return s
	}
	ip := net.ParseIP(s)
	if ip == nil {
		return s
	}
	if v4 := ip.To4(); v4 != nil {
		return fmt.Sprintf("%d.%d.*.*", v4[0], v4[1])
	}
	parts := strings.Split(ip.String(), ":")
	if len(parts) >= 2 {
		p0, p1 := parts[0], parts[1]
		if p0 == "" {
			p0 = "0"
		}
		if p1 == "" {
			p1 = "0"
		}
		return fmt.Sprintf("%s:%s:*:*::*", p0, p1)
	}
	return "*:*"
}

// detectLocalBroadbandPublicIP discovers the user's real ISP broadband public IP (bypassing system TUN)
// so the remote VPS can trace the true return route back to the user's city/ISP edge.
func detectLocalBroadbandPublicIP(ctx context.Context, localPhysicalIP net.IP, sshClient *gossh.Client, remoteExec func(context.Context, string) (string, error)) string {
	// Method A: Direct physical-NIC HTTP echo against Cloudflare cdn-cgi/trace or checkip.amazonaws.com
	if localPhysicalIP != nil && !localPhysicalIP.IsLoopback() {
		dialer := &net.Dialer{
			Timeout:   2500 * time.Millisecond,
			LocalAddr: &net.TCPAddr{IP: localPhysicalIP},
		}
		network := "tcp4"
		if localPhysicalIP.To4() == nil {
			network = "tcp6"
		}
		tr := &http.Transport{
			DisableKeepAlives: true,
			DialContext: func(dctx context.Context, _, addr string) (net.Conn, error) {
				return dialer.DialContext(dctx, network, addr)
			},
		}
		client := &http.Client{Transport: tr, Timeout: 3 * time.Second}
		defer tr.CloseIdleConnections()

		for _, echoURL := range []string{
			"https://1.1.1.1/cdn-cgi/trace",
			"https://checkip.amazonaws.com",
		} {
			qctx, cancel := context.WithTimeout(ctx, 2800*time.Millisecond)
			req, err := http.NewRequestWithContext(qctx, http.MethodGet, echoURL, nil)
			if err != nil {
				cancel()
				continue
			}
			resp, err := client.Do(req)
			if err != nil {
				cancel()
				continue
			}
			body, _ := io.ReadAll(io.LimitReader(resp.Body, 2048))
			_ = resp.Body.Close()
			cancel()
			text := strings.TrimSpace(string(body))
			if strings.Contains(text, "ip=") {
				for _, line := range strings.Split(text, "\n") {
					if strings.HasPrefix(line, "ip=") {
						cand := strings.TrimSpace(strings.TrimPrefix(line, "ip="))
						if parsed := net.ParseIP(cand); parsed != nil && !IsNonPublicIP(parsed) {
							return parsed.String()
						}
					}
				}
			} else if parsed := net.ParseIP(text); parsed != nil && !IsNonPublicIP(parsed) {
				return parsed.String()
			}
		}
	}

	// Method B: Fallback to remote SSH_CLIENT peer IP if publicly routable
	if remoteExec != nil {
		if raw, err := remoteExec(ctx, `printf '%s' "${SSH_CLIENT%% *}"`); err == nil {
			cand := strings.TrimSpace(raw)
			if parsed := net.ParseIP(cand); parsed != nil && !IsNonPublicIP(parsed) {
				return parsed.String()
			}
		}
	}
	if sshClient != nil {
		sess, err := sshClient.NewSession()
		if err == nil {
			defer sess.Close()
			var buf bytes.Buffer
			sess.Stdout = &buf
			if serr := sess.Run(`printf '%s' "${SSH_CLIENT%% *}"`); serr == nil {
				cand := strings.TrimSpace(buf.String())
				if parsed := net.ParseIP(cand); parsed != nil && !IsNonPublicIP(parsed) {
					return parsed.String()
				}
			}
		}
	}
	return ""
}

// ============================================================
// Local Physical-NIC Outbound Traceroute & Parsers
// ============================================================

func runLocalOutboundTraceroute(
	ctx context.Context,
	targetIP string,
	localIP net.IP,
	maxHops int,
	onPartial func([]RouteHop),
) ([]RouteHop, string, error) {
	if parsed := net.ParseIP(strings.Trim(targetIP, "[]")); parsed == nil {
		return nil, "", fmt.Errorf("target %q must resolve to a valid IP literal", targetIP)
	}
	tctx, cancel := context.WithTimeout(ctx, 22*time.Second)
	defer cancel()

	if runtime.GOOS == "windows" {
		args := []string{"-d", "-w", "650", "-h", strconv.Itoa(maxHops), targetIP}
		cmd := exec.CommandContext(tctx, "tracert", args...)
		cmd.WaitDelay = 2 * time.Second
		applyHideWindow(cmd)
		stdout, err := cmd.StdoutPipe()
		if err != nil {
			return nil, "tracert", err
		}
		if err := cmd.Start(); err != nil {
			return nil, "tracert", err
		}
		var hops []RouteHop
		sc := bufio.NewScanner(stdout)
		for sc.Scan() {
			if h, ok := parseWindowsTracertLine(sc.Text()); ok {
				hops = append(hops, h)
				if onPartial != nil {
					onPartial(hops)
				}
				if h.IP == targetIP {
					break
				}
			}
		}
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		return trimTrailingTimeoutHops(hops), "tracert", nil
	}

	// Unix (macOS / Linux): prefer mtr -> traceroute -> tracepath
	if mtrBin, err := exec.LookPath("mtr"); err == nil && mtrBin != "" {
		args := []string{"-n", "-c", "3", "--report-wide", "-m", strconv.Itoa(maxHops)}
		if localIP != nil && !localIP.IsLoopback() {
			args = append(args, "-a", localIP.String())
		}
		args = append(args, targetIP)
		cmd := exec.CommandContext(tctx, mtrBin, args...)
		applyHideWindow(cmd)
		raw, cerr := cmd.CombinedOutput()
		if hops := ParseMTRReport(string(raw)); len(hops) > 0 {
			if onPartial != nil {
				onPartial(hops)
			}
			return trimTrailingTimeoutHops(hops), "mtr", nil
		} else if cerr == nil {
			return nil, "mtr", nil
		}
	}

	if trBin, err := exec.LookPath("traceroute"); err == nil && trBin != "" {
		args := []string{"-n", "-q", "3", "-w", "1", "-m", strconv.Itoa(maxHops)}
		if localIP != nil && !localIP.IsLoopback() {
			args = append(args, "-s", localIP.String())
		}
		args = append(args, targetIP)
		cmd := exec.CommandContext(tctx, trBin, args...)
		applyHideWindow(cmd)
		stdout, err := cmd.StdoutPipe()
		if err == nil && cmd.Start() == nil {
			var hops []RouteHop
			sc := bufio.NewScanner(stdout)
			for sc.Scan() {
				if h, ok := parseUnixTracerouteLine(sc.Text()); ok {
					hops = append(hops, h)
					if onPartial != nil {
						onPartial(hops)
					}
				}
			}
			_ = cmd.Wait()
			if len(hops) > 0 {
				return trimTrailingTimeoutHops(hops), "traceroute", nil
			}
		}
	}

	if tpBin, err := exec.LookPath("tracepath"); err == nil && tpBin != "" {
		cmd := exec.CommandContext(tctx, tpBin, "-n", "-m", strconv.Itoa(maxHops), targetIP)
		applyHideWindow(cmd)
		raw, err := cmd.CombinedOutput()
		if hops := ParseTracepathOutput(string(raw)); len(hops) > 0 {
			if onPartial != nil {
				onPartial(hops)
			}
			return trimTrailingTimeoutHops(hops), "tracepath", nil
		} else if err != nil {
			return nil, "tracepath", err
		}
	}

	return nil, "", errors.New("no local traceroute utility available")
}

// runRemoteSSHReturnTraceroute runs a zero-install, read-only return route trace on the remote VPS
// using nexttrace -> mtr -> traceroute -> tracepath -> POSIX ping TTL sweep fallback.
func runRemoteSSHReturnTraceroute(ctx context.Context, client *gossh.Client, remoteExec func(context.Context, string) (string, error), homeIP string, maxHops int) ([]RouteHop, string, error) {
	if client == nil && remoteExec == nil {
		return nil, "", errors.New("ssh client is nil")
	}
	parsed := net.ParseIP(strings.TrimSpace(homeIP))
	if parsed == nil || IsNonPublicIP(parsed) {
		return nil, "", fmt.Errorf("invalid return target public IP %q", homeIP)
	}
	quotedIP := ssh.ShellQuote(parsed.String())
	if maxHops <= 0 || maxHops > 28 {
		maxHops = 22
	}

	script := fmt.Sprintf(
		`TGT=%s; MAX=%d; `+
			`if command -v mtr >/dev/null 2>&1; then printf '__TOOL__=mtr\n'; mtr -n -z -c 3 --report-wide -m "$MAX" "$TGT" 2>/dev/null || mtr -n -c 3 --report-wide -m "$MAX" "$TGT" 2>/dev/null; `+
			`elif command -v traceroute >/dev/null 2>&1; then printf '__TOOL__=traceroute\n'; traceroute -n -q 3 -w 1 -m "$MAX" "$TGT" 2>/dev/null; `+
			`elif command -v nexttrace >/dev/null 2>&1; then printf '__TOOL__=nexttrace\n'; nexttrace -n -q 3 -m "$MAX" --raw "$TGT" 2>/dev/null; `+
			`elif command -v tracepath >/dev/null 2>&1; then printf '__TOOL__=tracepath\n'; tracepath -n -m "$MAX" "$TGT" 2>/dev/null; `+
			`elif command -v ping >/dev/null 2>&1; then printf '__TOOL__=ping-ttl\n'; `+
			`ttl=1; while [ "$ttl" -le "$MAX" ]; do `+
			`out=$(ping -n -c 1 -W 1 -t "$ttl" "$TGT" 2>&1); `+
			`printf 'TTL=%%d|%%s\n' "$ttl" "$(printf '%%s' "$out" | tr '\r\n' '  ')"; `+
			`case "$out" in *"bytes from $TGT"*|*"0%% packet loss"*) break ;; esac; `+
			`ttl=$((ttl+1)); done; `+
			`else printf '__TOOL__=none\n'; fi`,
		quotedIP, maxHops,
	)

	rctx, cancel := context.WithTimeout(ctx, 24*time.Second)
	defer cancel()

	if remoteExec != nil {
		raw, err := remoteExec(rctx, script)
		if strings.TrimSpace(raw) == "" && err != nil {
			return nil, "", err
		}
		return ParseRemoteReturnOutput(raw)
	}

	sess, err := client.NewSession()
	if err != nil {
		return nil, "", err
	}
	defer sess.Close()

	var stdout bytes.Buffer
	sess.Stdout = &stdout
	done := make(chan error, 1)
	go func() {
		done <- sess.Run(script)
	}()

	select {
	case <-rctx.Done():
		_ = sess.Close()
		return nil, "", rctx.Err()
	case <-done:
	}

	raw := stdout.String()
	return ParseRemoteReturnOutput(raw)
}

// ParseRemoteReturnOutput parses output tagged with __TOOL__=mtr|traceroute|nexttrace|tracepath|ping-ttl.
func ParseRemoteReturnOutput(raw string) ([]RouteHop, string, error) {
	lines := strings.Split(strings.ReplaceAll(raw, "\r\n", "\n"), "\n")
	tool := ""
	var bodyLines []string
	for _, line := range lines {
		if strings.HasPrefix(line, "__TOOL__=") {
			tool = strings.TrimSpace(strings.TrimPrefix(line, "__TOOL__="))
			continue
		}
		bodyLines = append(bodyLines, line)
	}
	body := strings.Join(bodyLines, "\n")
	switch tool {
	case "mtr":
		return trimTrailingTimeoutHops(ParseMTRReport(body)), "mtr", nil
	case "traceroute":
		var hops []RouteHop
		for _, l := range bodyLines {
			if h, ok := parseUnixTracerouteLine(l); ok {
				hops = append(hops, h)
			}
		}
		return trimTrailingTimeoutHops(hops), "traceroute", nil
	case "nexttrace":
		return trimTrailingTimeoutHops(ParseNextTraceRaw(body)), "nexttrace", nil
	case "tracepath":
		return trimTrailingTimeoutHops(ParseTracepathOutput(body)), "tracepath", nil
	case "ping-ttl":
		return trimTrailingTimeoutHops(ParsePingTTLSweep(body)), "ping-ttl", nil
	default:
		return nil, tool, errors.New("no traceroute or ping tool available on remote host")
	}
}

var (
	reWinTracertRTT = regexp.MustCompile(`(<\s*1|\d+)\s*ms`)
	reIPv4OrV6Token = regexp.MustCompile(`([0-9]{1,3}(?:\.[0-9]{1,3}){3}|[0-9a-fA-F:]{3,})`)
	reMTRLine       = regexp.MustCompile(`^\s*(\d+)\.\|--\s+(\S+)(?:\s+(AS\d+|\?\?\?))?\s+([0-9.]+)%?\s+\d+\s+([0-9.]+)\s+([0-9.]+)\s+([0-9.]+)\s+([0-9.]+)`)
	reFloatMs       = regexp.MustCompile(`([0-9]+(?:\.[0-9]+)?)\s*ms`)
	reASNToken      = regexp.MustCompile(`\bAS(\d{2,10})\b`)
)

// ParseWindowsTracertOutput parses full Windows `tracert -d` output.
func ParseWindowsTracertOutput(raw string) []RouteHop {
	var out []RouteHop
	for _, line := range strings.Split(strings.ReplaceAll(raw, "\r\n", "\n"), "\n") {
		if h, ok := parseWindowsTracertLine(line); ok {
			out = append(out, h)
		}
	}
	return trimTrailingTimeoutHops(out)
}

func parseWindowsTracertLine(line string) (RouteHop, bool) {
	trimmed := strings.TrimSpace(line)
	if trimmed == "" {
		return RouteHop{}, false
	}
	fields := strings.Fields(trimmed)
	if len(fields) < 4 {
		return RouteHop{}, false
	}
	hopNum, err := strconv.Atoi(fields[0])
	if err != nil || hopNum < 1 || hopNum > 64 {
		return RouteHop{}, false
	}

	starCount := strings.Count(trimmed, "*")
	matches := reWinTracertRTT.FindAllStringSubmatch(trimmed, -1)
	var rtts []float64
	for _, m := range matches {
		valStr := strings.ReplaceAll(m[1], " ", "")
		if valStr == "<1" {
			rtts = append(rtts, 0.5)
		} else if v, perr := strconv.ParseFloat(valStr, 64); perr == nil {
			rtts = append(rtts, v)
		}
	}

	lastTok := strings.Trim(fields[len(fields)-1], "[]")
	hopIP := "*"
	if parsed := net.ParseIP(lastTok); parsed != nil {
		hopIP = parsed.String()
	}

	if hopIP == "*" && len(rtts) == 0 {
		if starCount == 0 {
			return RouteHop{}, false
		}
		return RouteHop{
			Hop:      hopNum,
			IP:       "*",
			MaskedIP: "*",
			RTTMs:    -1,
			LossPct:  100,
		}, true
	}

	totalProbes := len(rtts) + starCount
	if totalProbes <= 0 {
		totalProbes = 3
	}
	loss := round1(float64(starCount) * 100.0 / float64(totalProbes))
	med := round1(CalcMedian(rtts))
	minV, maxV := med, med
	for _, v := range rtts {
		if v < minV {
			minV = v
		}
		if v > maxV {
			maxV = v
		}
	}
	return RouteHop{
		Hop:      hopNum,
		IP:       hopIP,
		MaskedIP: MaskEndpointIP(hopIP),
		RTTMs:    med,
		MinRTTMs: round1(minV),
		MaxRTTMs: round1(maxV),
		LossPct:  loss,
	}, true
}

func parseUnixTracerouteLine(line string) (RouteHop, bool) {
	trimmed := strings.TrimSpace(line)
	if trimmed == "" || strings.HasPrefix(strings.ToLower(trimmed), "traceroute") {
		return RouteHop{}, false
	}
	fields := strings.Fields(trimmed)
	if len(fields) < 2 {
		return RouteHop{}, false
	}
	hopNum, err := strconv.Atoi(fields[0])
	if err != nil || hopNum < 1 || hopNum > 64 {
		return RouteHop{}, false
	}
	rest := strings.TrimSpace(trimmed[len(fields[0]):])
	starCount := strings.Count(rest, "*")

	hopIP := "*"
	for _, f := range fields[1:] {
		clean := strings.Trim(f, "()[]")
		if parsed := net.ParseIP(clean); parsed != nil {
			hopIP = parsed.String()
			break
		}
	}
	msMatches := reFloatMs.FindAllStringSubmatch(rest, -1)
	var rtts []float64
	for _, m := range msMatches {
		if v, perr := strconv.ParseFloat(m[1], 64); perr == nil {
			rtts = append(rtts, v)
		}
	}
	if hopIP == "*" && len(rtts) == 0 {
		if starCount == 0 {
			return RouteHop{}, false
		}
		return RouteHop{Hop: hopNum, IP: "*", MaskedIP: "*", RTTMs: -1, LossPct: 100}, true
	}
	totalProbes := len(rtts) + starCount
	if totalProbes <= 0 {
		totalProbes = 3
	}
	med := round1(CalcMedian(rtts))
	minV, maxV := med, med
	for _, v := range rtts {
		if v < minV {
			minV = v
		}
		if v > maxV {
			maxV = v
		}
	}
	asn := ""
	if am := reASNToken.FindStringSubmatch(rest); len(am) == 2 {
		asn = "AS" + am[1]
	}
	return RouteHop{
		Hop:      hopNum,
		IP:       hopIP,
		MaskedIP: MaskEndpointIP(hopIP),
		RTTMs:    med,
		MinRTTMs: round1(minV),
		MaxRTTMs: round1(maxV),
		LossPct:  round1(float64(starCount) * 100.0 / float64(totalProbes)),
		ASN:      asn,
	}, true
}

// ParseMTRReport parses `mtr -n [-z] -c 3 --report-wide` output.
func ParseMTRReport(raw string) []RouteHop {
	var out []RouteHop
	for _, line := range strings.Split(strings.ReplaceAll(raw, "\r\n", "\n"), "\n") {
		var hopNum int
		var asnTok, hostTok string
		var lossPct, avgMs, bestMs, wrstMs float64

		// Format with -z: "  1.|-- AS4809 59.43.182.1   0.0%     3   32.1  32.3  32.1  32.6   0.2"
		// Format without -z: "  1.|-- 59.43.182.1       0.0%     3   32.1  32.3  32.1  32.6   0.2"
		trimmed := strings.TrimSpace(line)
		if !strings.Contains(trimmed, ".|--") {
			continue
		}
		parts := strings.SplitN(trimmed, ".|--", 2)
		hIdx, err := strconv.Atoi(strings.TrimSpace(parts[0]))
		if err != nil || hIdx < 1 {
			continue
		}
		hopNum = hIdx
		cols := strings.Fields(parts[1])
		if len(cols) < 6 {
			continue
		}
		idx := 0
		if strings.HasPrefix(cols[0], "AS") && len(cols[0]) > 2 {
			asnTok = cols[0]
			idx++
		} else if cols[0] == "AS???" {
			idx++
		}
		if idx >= len(cols) {
			continue
		}
		hostTok = cols[idx]
		idx++
		if idx < len(cols) && (strings.HasPrefix(cols[idx], "AS") || cols[idx] == "???") && !strings.HasSuffix(cols[idx], "%") {
			if strings.HasPrefix(cols[idx], "AS") && cols[idx] != "AS???" {
				asnTok = cols[idx]
			}
			idx++
		}
		if idx+5 >= len(cols) {
			continue
		}
		lossPct, _ = strconv.ParseFloat(strings.TrimSuffix(cols[idx], "%"), 64)
		// cols[idx+1] = Snt, cols[idx+2] = Last, cols[idx+3] = Avg, cols[idx+4] = Best, cols[idx+5] = Wrst
		avgMs, _ = strconv.ParseFloat(cols[idx+3], 64)
		bestMs, _ = strconv.ParseFloat(cols[idx+4], 64)
		wrstMs, _ = strconv.ParseFloat(cols[idx+5], 64)

		hopIP := "*"
		cleanHost := strings.Trim(hostTok, "()[]")
		if parsed := net.ParseIP(cleanHost); parsed != nil {
			hopIP = parsed.String()
		}
		if hopIP == "*" || strings.Contains(hostTok, "???") {
			out = append(out, RouteHop{
				Hop:      hopNum,
				IP:       "*",
				MaskedIP: "*",
				RTTMs:    -1,
				LossPct:  100,
			})
			continue
		}
		out = append(out, RouteHop{
			Hop:      hopNum,
			IP:       hopIP,
			MaskedIP: MaskEndpointIP(hopIP),
			RTTMs:    round1(avgMs),
			MinRTTMs: round1(bestMs),
			MaxRTTMs: round1(wrstMs),
			LossPct:  round1(lossPct),
			ASN:      asnTok,
		})
		_ = reMTRLine
	}
	return out
}

// ParseNextTraceRaw parses `nexttrace -n --raw` pipe/space delimited output.
func ParseNextTraceRaw(raw string) []RouteHop {
	byHop := make(map[int][]float64)
	ipByHop := make(map[int]string)
	asnByHop := make(map[int]string)
	maxHop := 0
	for _, line := range strings.Split(strings.ReplaceAll(raw, "\r\n", "\n"), "\n") {
		parts := strings.Split(strings.TrimSpace(line), "|")
		if len(parts) < 3 {
			continue
		}
		h, err := strconv.Atoi(strings.TrimSpace(parts[0]))
		if err != nil || h < 1 || h > 64 {
			continue
		}
		if h > maxHop {
			maxHop = h
		}
		ip := strings.TrimSpace(parts[1])
		if parsed := net.ParseIP(ip); parsed != nil && ipByHop[h] == "" {
			ipByHop[h] = parsed.String()
		}
		if rtt, perr := strconv.ParseFloat(strings.TrimSpace(parts[2]), 64); perr == nil && rtt > 0 {
			byHop[h] = append(byHop[h], rtt)
		}
		if len(parts) >= 5 {
			asn := strings.TrimSpace(parts[4])
			if asn != "" && asn != "*" {
				if !strings.HasPrefix(strings.ToUpper(asn), "AS") {
					asn = "AS" + asn
				}
				asnByHop[h] = strings.ToUpper(asn)
			}
		}
	}
	var out []RouteHop
	for h := 1; h <= maxHop; h++ {
		ip := ipByHop[h]
		rtts := byHop[h]
		if ip == "" {
			out = append(out, RouteHop{Hop: h, IP: "*", MaskedIP: "*", RTTMs: -1, LossPct: 100})
			continue
		}
		med := round1(CalcMedian(rtts))
		out = append(out, RouteHop{
			Hop:      h,
			IP:       ip,
			MaskedIP: MaskEndpointIP(ip),
			RTTMs:    med,
			ASN:      asnByHop[h],
			LossPct:  0,
		})
	}
	return out
}

// ParseTracepathOutput parses Linux `tracepath -n` lines.
func ParseTracepathOutput(raw string) []RouteHop {
	byHop := make(map[int]RouteHop)
	maxHop := 0
	for _, line := range strings.Split(strings.ReplaceAll(raw, "\r\n", "\n"), "\n") {
		trimmed := strings.TrimSpace(line)
		colonIdx := strings.IndexByte(trimmed, ':')
		if colonIdx <= 0 || colonIdx > 4 {
			continue
		}
		h, err := strconv.Atoi(strings.TrimSpace(trimmed[:colonIdx]))
		if err != nil || h < 1 || h > 64 {
			continue
		}
		if h > maxHop {
			maxHop = h
		}
		if existing, ok := byHop[h]; ok && existing.IP != "*" {
			continue
		}
		rest := strings.TrimSpace(trimmed[colonIdx+1:])
		if strings.Contains(rest, "no reply") {
			byHop[h] = RouteHop{Hop: h, IP: "*", MaskedIP: "*", RTTMs: -1, LossPct: 100}
			continue
		}
		fields := strings.Fields(rest)
		if len(fields) == 0 {
			continue
		}
		if parsed := net.ParseIP(fields[0]); parsed != nil {
			rtt := 0.0
			if m := reFloatMs.FindStringSubmatch(rest); len(m) == 2 {
				rtt, _ = strconv.ParseFloat(m[1], 64)
			}
			byHop[h] = RouteHop{
				Hop:      h,
				IP:       parsed.String(),
				MaskedIP: MaskEndpointIP(parsed.String()),
				RTTMs:    round1(rtt),
			}
		}
	}
	var out []RouteHop
	for h := 1; h <= maxHop; h++ {
		if item, ok := byHop[h]; ok {
			out = append(out, item)
		}
	}
	return out
}

// ParsePingTTLSweep parses our zero-install POSIX `TTL=<n>|<ping output>` fallback lines.
func ParsePingTTLSweep(raw string) []RouteHop {
	var out []RouteHop
	for _, line := range strings.Split(strings.ReplaceAll(raw, "\r\n", "\n"), "\n") {
		if !strings.HasPrefix(line, "TTL=") {
			continue
		}
		parts := strings.SplitN(strings.TrimPrefix(line, "TTL="), "|", 2)
		if len(parts) != 2 {
			continue
		}
		ttl, err := strconv.Atoi(strings.TrimSpace(parts[0]))
		if err != nil || ttl < 1 {
			continue
		}
		body := parts[1]
		hopIP := "*"
		if idx := strings.Index(strings.ToLower(body), "from "); idx >= 0 {
			after := body[idx+5:]
			if m := reIPv4OrV6Token.FindString(after); m != "" {
				clean := strings.Trim(m, ":(),")
				if parsed := net.ParseIP(clean); parsed != nil {
					hopIP = parsed.String()
				}
			}
		}
		if hopIP == "*" {
			out = append(out, RouteHop{Hop: ttl, IP: "*", MaskedIP: "*", RTTMs: -1, LossPct: 100})
			continue
		}
		rtt := 1.0
		if tm := regexp.MustCompile(`time[=<]([0-9.]+)\s*ms`).FindStringSubmatch(body); len(tm) == 2 {
			if v, perr := strconv.ParseFloat(tm[1], 64); perr == nil {
				rtt = round1(v)
			}
		}
		out = append(out, RouteHop{
			Hop:      ttl,
			IP:       hopIP,
			MaskedIP: MaskEndpointIP(hopIP),
			RTTMs:    rtt,
			LossPct:  0,
		})
	}
	return out
}

func trimTrailingTimeoutHops(hops []RouteHop) []RouteHop {
	lastValid := -1
	for i := len(hops) - 1; i >= 0; i-- {
		if hops[i].IP != "*" && hops[i].IP != "" {
			lastValid = i
			break
		}
	}
	if lastValid < 0 {
		if len(hops) > 6 {
			return hops[:6]
		}
		return hops
	}
	if lastValid+2 < len(hops) {
		return hops[:lastValid+2]
	}
	return hops
}

// ============================================================
// Deterministic Backbone / ASN Classifier & CoPP De-noising
// ============================================================

// EnrichRouteHops classifies each hop's carrier backbone/ASN, marks CoPP router ICMP rate-limits
// vs genuine downstream packet-loss bottlenecks, summarizes the overall route grade, and flags trans-oceanic detours.
func EnrichRouteHops(rawHops []RouteHop, isReturn bool, targetRegion string) (enriched []RouteHop, grade string, detourAnomaly string) {
	if len(rawHops) == 0 {
		return []RouteHop{}, "UNKNOWN", ""
	}
	enriched = make([]RouteHop, len(rawHops))
	copy(enriched, rawHops)

	// Find last responding hop to distinguish CoPP fake loss from genuine end-to-end packet loss
	lastRespIdx := -1
	for i := len(enriched) - 1; i >= 0; i-- {
		if enriched[i].IP != "*" && enriched[i].IP != "" {
			lastRespIdx = i
			break
		}
	}
	destClean := lastRespIdx >= 0 && enriched[lastRespIdx].LossPct == 0

	var (
		hasCN2GIA   bool
		hasCU9929   bool
		hasCMIN2    bool
		hasCT163    bool
		hasCU4837   bool
		hasCMI      bool
		hasIIJ      bool
		hasSoftBank bool
		hasNTT      bool
		hasPCCW     bool
		hasCogent   bool
		hasHE       bool
		hasIEPL     bool
	)

	nHops := len(enriched)
	for i := range enriched {
		h := &enriched[i]
		if h.MaskedIP == "" {
			h.MaskedIP = MaskEndpointIP(h.IP)
		}
		if h.IP == "*" || h.IP == "" {
			h.Backbone = "TIMEOUT"
			h.BackboneLabel = "ICMP 不响应"
			h.Tier = "timeout"
			if destClean && i < lastRespIdx {
				h.ICMPRateLimited = true
			}
			continue
		}

		asn, bb, label, tier := classifyHopIPAndASN(h.IP, h.ASN, i, nHops, isReturn, enriched)
		h.ASN = asn
		h.Backbone = bb
		h.BackboneLabel = label
		h.Tier = tier

		switch bb {
		case "CN2_GIA":
			hasCN2GIA = true
		case "CU_9929":
			hasCU9929 = true
		case "CMIN2":
			hasCMIN2 = true
		case "CT_163":
			hasCT163 = true
		case "CU_4837":
			hasCU4837 = true
		case "CMI":
			hasCMI = true
		case "IIJ":
			hasIIJ = true
		case "SOFTBANK":
			hasSoftBank = true
		case "NTT":
			hasNTT = true
		case "PCCW":
			hasPCCW = true
		case "COGENT":
			hasCogent = true
		case "HE":
			hasHE = true
		case "BGP_IEPL":
			hasIEPL = true
		}

		if h.LossPct > 0 {
			if destClean && i < lastRespIdx {
				h.ICMPRateLimited = true
			} else if lastRespIdx >= 0 && enriched[lastRespIdx].LossPct > 0 {
				// Loss persists to final responding hop -> genuine bottleneck!
				allDownstreamLossy := true
				for k := i; k <= lastRespIdx; k++ {
					if enriched[k].IP != "*" && enriched[k].LossPct == 0 {
						allDownstreamLossy = false
						break
					}
				}
				if allDownstreamLossy {
					h.RealBottleneck = true
				}
			}
		}
	}

	// Detect abnormal trans-oceanic RTT spike / boomerang routing (e.g. HK/JP/SG target jumping > +115ms to US/EU)
	regUpper := strings.ToUpper(strings.TrimSpace(targetRegion))
	isAsiaTarget := regUpper == "HK" || regUpper == "JP" || regUpper == "SG" || regUpper == "TW" || regUpper == "KR"
	prevRTT := 0.0
	for i := range enriched {
		h := &enriched[i]
		if h.RTTMs <= 0 {
			continue
		}
		delta := h.RTTMs - prevRTT
		if prevRTT > 0 && delta >= 110 {
			if isAsiaTarget || h.Backbone == "COGENT" || h.Backbone == "HE" || (h.Backbone == "NTT" && h.RTTMs > 170) {
				dirLabel := "Outbound"
				if isReturn {
					dirLabel = "Return"
				}
				detourAnomaly = fmt.Sprintf("%s hop #%d (%s %s) spiked +%.0fms (%.0fms total) — suspected trans-oceanic detour",
					dirLabel, h.Hop, h.MaskedIP, h.BackboneLabel, delta, h.RTTMs)
				h.RealBottleneck = true
			}
		}
		prevRTT = h.RTTMs
	}

	// Derive overall route grade
	switch {
	case hasIEPL && !hasCT163 && !hasCU4837:
		grade = "IEPL/IPLC Tunnel"
	case hasCN2GIA:
		grade = "CN2 GIA (AS4809)"
	case hasCU9929:
		grade = "CUII 9929 (AS9929)"
	case hasCMIN2:
		grade = "CMIN2 (AS58807)"
	case hasCT163 && hasNTT:
		grade = "163 + NTT"
	case hasCT163 && (hasCogent || hasHE):
		grade = "163 + Cogent/HE"
	case hasCT163 && hasIIJ:
		grade = "163 + IIJ"
	case hasCT163 && hasPCCW:
		grade = "163 + PCCW"
	case hasCU4837 && hasSoftBank:
		grade = "4837 + SoftBank"
	case hasCU4837 && hasIIJ:
		grade = "4837 + IIJ"
	case hasCMI && hasPCCW:
		grade = "CMI + PCCW"
	case hasCMI:
		grade = "CMI (AS58453)"
	case hasCU4837:
		grade = "CU 4837 (AS4837)"
	case hasCT163:
		grade = "CT 163 (AS4134)"
	case hasPCCW:
		grade = "PCCW Direct (AS3491)"
	case hasSoftBank:
		grade = "SoftBank (AS17676)"
	case hasIIJ:
		grade = "IIJ (AS2497)"
	case hasNTT && (hasCogent || hasHE):
		grade = "NTT + Cogent/HE"
	case hasNTT:
		grade = "NTT (AS2914)"
	case hasCogent:
		grade = "Cogent (AS174)"
	case hasHE:
		grade = "HE.net (AS6939)"
	default:
		grade = "BGP Direct"
	}

	return enriched, grade, detourAnomaly
}

func classifyHopIPAndASN(ipStr, rawASN string, idx, total int, isReturn bool, all []RouteHop) (asn, backbone, label, tier string) {
	asn = strings.ToUpper(strings.TrimSpace(rawASN))
	ip := net.ParseIP(ipStr)
	if ip == nil {
		return asn, "TRANSIT", "骨干路由", "standard"
	}

	// Private / CGNAT hops: distinguish LAN gateway vs IEPL/BGP private tunnel
	if IsNonPublicIP(ip) {
		isLocalEdge := (!isReturn && idx <= 1) || (isReturn && idx >= total-2)
		if isLocalEdge {
			return "RFC1918", "LAN_GW", "本地网关", "local"
		}
		// Mid-route private IP with low latency jump and no 163/4837 carrier hop -> likely BGP/IEPL inner tunnel
		if idx >= 2 && idx < total-1 {
			return "PRIVATE", "BGP_IEPL", "内网/专线跳", "premium"
		}
		return "RFC1918", "LAN_GW", "内网网关", "local"
	}

	// Check explicit ASN first if mtr -z or nexttrace supplied it
	switch asn {
	case "AS4809":
		return "AS4809", "CN2_GIA", "CN2 GIA", "premium"
	case "AS9929":
		return "AS9929", "CU_9929", "CUII 9929", "premium"
	case "AS58807":
		return "AS58807", "CMIN2", "移动 CMIN2", "premium"
	case "AS4134":
		return "AS4134", "CT_163", "电信 163", "congested"
	case "AS4837":
		return "AS4837", "CU_4837", "联通 4837", "standard"
	case "AS58453", "AS9808":
		return asn, "CMI", "移动 CMI", "standard"
	case "AS2497":
		return "AS2497", "IIJ", "IIJ 日本", "standard"
	case "AS17676":
		return "AS17676", "SOFTBANK", "SoftBank", "standard"
	case "AS2914":
		return "AS2914", "NTT", "NTT 国际", "congested"
	case "AS3491":
		return "AS3491", "PCCW", "PCCW Global", "premium"
	case "AS174":
		return "AS174", "COGENT", "Cogent", "congested"
	case "AS6939":
		return "AS6939", "HE", "HE.net", "congested"
	case "AS13335":
		return "AS13335", "CF_EDGE", "Cloudflare", "standard"
	}

	v4 := ip.To4()
	if v4 != nil {
		b0, b1, b2 := v4[0], v4[1], v4[2]
		switch {
		// China Telecom CN2 GIA / GT (59.43.0.0/16)
		case b0 == 59 && b1 == 43:
			return "AS4809", "CN2_GIA", "CN2 GIA", "premium"

		// China Telecom 163 Backbone (202.97.0.0/16)
		case b0 == 202 && b1 == 97:
			return "AS4134", "CT_163", "电信 163", "congested"

		// China Unicom CUII 9929 (218.105.0.0/16, 210.51.0.0/16, 210.14.128.0/17)
		case (b0 == 218 && b1 == 105) || (b0 == 210 && b1 == 51):
			return "AS9929", "CU_9929", "CUII 9929", "premium"

		// China Unicom 4837 Backbone (219.158.0.0/16)
		case b0 == 219 && b1 == 158:
			return "AS4837", "CU_4837", "联通 4837", "standard"

		// China Mobile CMIN2 (223.120.192.0/18, 223.118.0.0/18) vs CMI (223.118-121.*)
		case b0 == 223 && (b1 >= 118 && b1 <= 121):
			if (b1 == 120 && b2 >= 192) || (b1 == 118 && b2 < 32) {
				return "AS58807", "CMIN2", "移动 CMIN2", "premium"
			}
			return "AS58453", "CMI", "移动 CMI", "standard"

		// China Mobile domestic core 221.183.0.0/16 / 221.176.0.0/16
		case b0 == 221 && (b1 == 183 || b1 == 176):
			return "AS9808", "CMI", "移动骨干", "standard"

		// NTT Global (129.250.0.0/16)
		case b0 == 129 && b1 == 250:
			return "AS2914", "NTT", "NTT 国际", "congested"

		// IIJ Japan (210.130.0.0/16, 210.138.0.0/16, 202.232.0.0/16)
		case (b0 == 210 && (b1 == 130 || b1 == 138)) || (b0 == 202 && b1 == 232):
			return "AS2497", "IIJ", "IIJ 日本", "standard"

		// SoftBank BB (221.111.0.0/16, 61.208.0.0/16, 210.228.0.0/16, 126.0.0.0/8)
		case b0 == 126 || (b0 == 221 && b1 == 111) || (b0 == 61 && b1 == 208) || (b0 == 210 && b1 == 228):
			return "AS17676", "SOFTBANK", "SoftBank", "standard"

		// PCCW Global (63.218.0.0/16, 63.223.0.0/16)
		case b0 == 63 && (b1 == 218 || b1 == 223):
			return "AS3491", "PCCW", "PCCW Global", "premium"

		// Cogent (38.0.0.0/8, 154.54.0.0/16)
		case b0 == 38 || (b0 == 154 && b1 == 54):
			return "AS174", "COGENT", "Cogent", "congested"

		// Hurricane Electric HE.net (72.52.0.0/16, 216.218.0.0/16, 184.105.0.0/16, 64.62.0.0/16)
		case (b0 == 72 && b1 == 52) || (b0 == 216 && b1 == 218) || (b0 == 184 && b1 == 105) || (b0 == 64 && b1 == 62):
			return "AS6939", "HE", "HE.net", "congested"

		// Telia / Arelion (62.115.0.0/16)
		case b0 == 62 && b1 == 115:
			return "AS1299", "TRANSIT", "Arelion", "standard"

		// Cloudflare Edge
		case (b0 == 104 && b1 >= 16 && b1 <= 31) || (b0 == 172 && b1 >= 64 && b1 <= 71) || (b0 == 1 && b1 == 1 && b2 == 1):
			return "AS13335", "CF_EDGE", "Cloudflare", "standard"
		}
	} else {
		low := strings.ToLower(ip.String())
		switch {
		case strings.HasPrefix(low, "240e:"):
			return "AS4134", "CT_163", "电信 IPv6", "standard"
		case strings.HasPrefix(low, "2408:"):
			return "AS4837", "CU_4837", "联通 IPv6", "standard"
		case strings.HasPrefix(low, "2409:"):
			return "AS9808", "CMI", "移动 IPv6", "standard"
		case strings.HasPrefix(low, "2001:470:"):
			return "AS6939", "HE", "HE.net v6", "congested"
		}
	}

	// Domestic metro access hop heuristic (early outbound hops or late return hops with < 18ms RTT)
	if (!isReturn && idx <= 2) || (isReturn && idx >= total-2) {
		_ = all
		return firstASN(asn, "ISP"), "ISP_EDGE", "城域宽带", "local"
	}
	if idx == total-1 && !isReturn {
		return firstASN(asn, "DEST"), "TRANSIT", "目标落地机房", "standard"
	}
	if idx == 0 && isReturn {
		return firstASN(asn, "ORIGIN"), "TRANSIT", "VPS 机房网关", "standard"
	}
	return firstASN(asn, ""), "TRANSIT", "国际骨干", "standard"
}

func firstASN(a, fallback string) string {
	if a != "" && a != "AS???" && a != "???" {
		return a
	}
	return fallback
}
