package probe

import (
	"bufio"
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net"
	"net/http"
	"net/url"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	gossh "golang.org/x/crypto/ssh"

	"routehelm/internal/lazyre"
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
	RunID        string
	ToolCallID   string
	TargetType   string // "host" | "node"
	TargetID     string
	TargetName   string
	TargetHost   string
	TargetPort   int
	TargetRegion string
	HostID       string
	PreferredNIC string
	ProbeSource  string // "auto_public" (default, like itdog/ping.pe) | "cm_public" | "ct_public" | "cu_public" | "local_nic"
	MaxHops      int
	OutboundOnly bool
	ReturnOnly   bool
	SSHClient    *gossh.Client // when non-nil and !OutboundOnly, executes zero-install return trace
	RemoteExec   func(ctx context.Context, script string) (string, error)
	OnProgress   func(ev RouteTraceProgress)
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

	// Quick physical direct TCP RTT baseline (also resolves DDNS/domains via physical-NIC DoH bypassing TUN any:53 hijack)
	directProbe := ProbePhysicalDirectTCP(ctx, cleanHost, port, req.PreferredNIC)
	if directProbe.PhysicalDirectReachable && directProbe.PhysicalDirectRttMs > 0 {
		out.DirectRTTMs = directProbe.PhysicalDirectRttMs
	}
	if out.PhysicalNIC == "" && directProbe.PhysicalNicName != "" {
		out.PhysicalNIC = directProbe.PhysicalNicName
	}
	if localIP == nil && directProbe.PhysicalLocalIP != "" {
		if pip := net.ParseIP(directProbe.PhysicalLocalIP); pip != nil {
			localIP = pip
			out.PhysicalIP = pip.String()
		}
	}

	resolvedIP := ""
	if dip := net.ParseIP(strings.TrimSpace(directProbe.ResolvedIP)); dip != nil && !IsFakeIP(dip) {
		resolvedIP = dip.String()
	}
	if resolvedIP == "" {
		resolvedIP = resolveDirectTargetHostIP(ctx, cleanHost, localIP)
	}
	if resolvedIP == "" {
		resolvedIP = cleanHost
	}
	out.ResolvedIP = resolvedIP

	// Discover real local broadband public IP & carrier upfront
	var rawHomeIP string
	var homeMeta ipMetaInfo
	if localIP != nil && !localIP.IsLoopback() {
		rawHomeIP, _ = detectLocalBroadbandPublicIP(ctx, localIP, req.SSHClient, req.RemoteExec)
		if rawHomeIP != "" {
			out.HomeEgressIP = MaskEndpointIP(rawHomeIP)
			hm := lookupBatchIPMetaBounded(ctx, localIP, []string{rawHomeIP})
			homeMeta = hm[rawHomeIP]
		}
	}

	probeSrc := strings.ToLower(strings.TrimSpace(req.ProbeSource))
	if probeSrc == "" {
		probeSrc = "auto_public"
	}

	// 1. Outbound Trace:
	// Default ("auto_public" / "cm_public" / "ct_public" / "cu_public") dispatches directly from clean nationwide
	// public monitoring servers (just like itdog.cn / ipip.net / ping.pe — completely bypassing local campus/dorm NAT & local TUN drivers!),
	// falling back to local physical-NIC traceroute only when `probeSrc == "local_nic"` or target is private/offline.
	var outboundRelayLabel string
	directOK := out.DirectRTTMs > 0
	if !req.ReturnOnly {
		emit("outbound", 15)
		var (
			outHops  []RouteHop
			toolUsed string
			oerr     error
		)
		if probeSrc != "local_nic" {
			if pubHops, relayLabel := runDirectPublicProbeTraceroute(ctx, localIP, resolvedIP, probeSrc, homeMeta); len(pubHops) > 0 {
				outHops = pubHops
				outboundRelayLabel = relayLabel
				toolUsed = "public-probe:" + probeSrc
			}
		}
		if len(outHops) == 0 {
			outHops, toolUsed, oerr = runLocalOutboundTraceroute(ctx, resolvedIP, localIP, maxHops, func(partial []RouteHop) {
				enriched, grade, _ := EnrichRouteHops(partial, false, req.TargetRegion)
				out.OutboundHops = enriched
				out.OutboundGrade = grade
				pct := 15 + int(math.Min(35, float64(len(enriched))*2.0))
				emit("outbound", pct)
			})
		}
		out.OutboundTool = toolUsed

		if len(outHops) > 0 {
			enriched, grade, anomaly := EnrichRouteHopsWithTarget(ctx, outHops, false, req.TargetRegion, resolvedIP, directOK)
			if len(enriched) == 1 && enriched[0].IP == resolvedIP && enriched[0].RTTMs >= 0 && enriched[0].RTTMs < 3.5 && out.DirectRTTMs >= 15 {
				enriched[0].Backbone = "TUN_HIJACK"
				enriched[0].BackboneLabel = "本机 TUN 拦截"
				enriched[0].Tier = "warning"
				grade = "TUN Hijacked (1-Hop)"
				anomaly = fmt.Sprintf(
					"本机外部代理 TUN 虚拟网卡拦截了去程 ICMP 探测（物理直连延迟 %dms，但第 1 跳 <3ms 直接伪造目标回包）；请切换为公网监测点模式",
					out.DirectRTTMs,
				)
			}
			out.OutboundHops = enriched
			out.OutboundGrade = grade
			if anomaly != "" {
				out.DetourAnomaly = anomaly
			}
		} else if oerr != nil {
			out.Error = fmt.Sprintf("outbound trace failed: %v", oerr)
		}
	}

	// 2. Return Trace (Remote VPS via SSH -> Selected Carrier Public Anchor or Local Broadband Public IP)
	returnTargetIP := selectReturnTargetIP(probeSrc, rawHomeIP, homeMeta)
	if (req.SSHClient != nil || req.RemoteExec != nil) && !req.OutboundOnly {
		emit("return", 60)
		var homeErr error
		if returnTargetIP == "" {
			detected, derr := detectLocalBroadbandPublicIP(ctx, localIP, req.SSHClient, req.RemoteExec)
			homeErr = derr
			if detected != "" {
				rawHomeIP = detected
				hm := lookupBatchIPMetaBounded(ctx, localIP, []string{rawHomeIP})
				homeMeta = hm[rawHomeIP]
				returnTargetIP = selectReturnTargetIP(probeSrc, rawHomeIP, homeMeta)
			}
		}
		if returnTargetIP != "" {
			out.HomeEgressIP = MaskEndpointIP(returnTargetIP)
			retHops, retTool, rerr := runRemoteSSHReturnTraceroute(ctx, req.SSHClient, req.RemoteExec, returnTargetIP, maxHops)
			out.ReturnTool = retTool
			if len(retHops) > 0 {
				enriched, grade, anomaly := EnrichRouteHopsWithTarget(ctx, retHops, true, req.TargetRegion, returnTargetIP, directOK)
				out.ReturnHops = enriched
				out.ReturnGrade = grade
				if anomaly != "" {
					if out.DetourAnomaly != "" {
						out.DetourAnomaly += "; " + anomaly
					} else {
						out.DetourAnomaly = anomaly
					}
				}
			} else if rerr != nil {
				out.ReturnGrade = "SSH_ERROR"
				if out.Error == "" {
					out.Error = fmt.Sprintf("回程 SSH 探测失败: %v", rerr)
				}
			}
		} else {
			out.ReturnGrade = "UNAVAILABLE"
			if homeErr != nil && out.Error == "" {
				out.Error = fmt.Sprintf("未能识别本机宽带公网 IP 或回程 SSH 不可达: %v", homeErr)
			}
		}
	} else if !req.ReturnOnly {
		if returnTargetIP != "" {
			out.HomeEgressIP = MaskEndpointIP(returnTargetIP)
		}
		out.ReturnGrade = "NO_SSH"
	}

	// 3. Batch Physical-NIC BGP ASN & Carrier/City Enrichment across Outbound + Return + Origin + Destination
	effectiveOriginIP := returnTargetIP
	if effectiveOriginIP == "" {
		effectiveOriginIP = rawHomeIP
	}
	ipMetaMap := lookupBatchIPMetaBounded(ctx, localIP, collectTracePublicIPs(out.OutboundHops, out.ReturnHops, effectiveOriginIP, resolvedIP))
	if len(ipMetaMap) > 0 {
		if len(out.OutboundHops) > 0 {
			applyBatchIPMetaToHops(out.OutboundHops, ipMetaMap)
			enriched, grade, anomaly := EnrichRouteHopsWithTarget(ctx, out.OutboundHops, false, req.TargetRegion, resolvedIP, directOK)
			mergeBatchLabelsIntoEnriched(enriched, ipMetaMap, false)
			out.OutboundHops = enriched
			if out.OutboundGrade != "TUN Hijacked (1-Hop)" {
				out.OutboundGrade = grade
			}
			if out.DetourAnomaly == "" && anomaly != "" {
				out.DetourAnomaly = anomaly
			}
		}
		if len(out.ReturnHops) > 0 {
			applyBatchIPMetaToHops(out.ReturnHops, ipMetaMap)
			enriched, grade, anomaly := EnrichRouteHopsWithTarget(ctx, out.ReturnHops, true, req.TargetRegion, effectiveOriginIP, directOK)
			mergeBatchLabelsIntoEnriched(enriched, ipMetaMap, true)
			out.ReturnHops = enriched
			out.ReturnGrade = grade
			if out.DetourAnomaly == "" && anomaly != "" {
				out.DetourAnomaly = anomaly
			}
		}
	}

	out.Summary = buildRouteTraceSummaryWithMeta(out, effectiveOriginIP, resolvedIP, ipMetaMap, outboundRelayLabel)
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

func extractPublicIPFromText(text string) string {
	trimmed := strings.TrimSpace(text)
	if trimmed == "" {
		return ""
	}
	if strings.Contains(trimmed, "ip=") {
		for _, line := range strings.Split(trimmed, "\n") {
			if strings.HasPrefix(strings.TrimSpace(line), "ip=") {
				cand := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(line), "ip="))
				if parsed := net.ParseIP(cand); parsed != nil && !IsNonPublicIP(parsed) {
					return parsed.String()
				}
			}
		}
	}
	if parsed := net.ParseIP(trimmed); parsed != nil && !IsNonPublicIP(parsed) {
		return parsed.String()
	}
	for _, tok := range reIPv4OrV6Token.FindAllString(trimmed, -1) {
		clean := strings.Trim(tok, ":(),[]")
		if parsed := net.ParseIP(clean); parsed != nil && !IsNonPublicIP(parsed) {
			return parsed.String()
		}
	}
	return ""
}

// detectLocalBroadbandPublicIP discovers the user's real ISP broadband public IP (bypassing system TUN & Fake-IP DNS)
// so the remote VPS can trace the true return route back to the user's city/ISP edge.
func detectLocalBroadbandPublicIP(ctx context.Context, localPhysicalIP net.IP, sshClient *gossh.Client, remoteExec func(context.Context, string) (string, error)) (string, error) {
	var lastErr error

	// Method A: Direct physical-NIC DNS (223.5.5.5 / 119.29.29.29) + physical-NIC HTTP/HTTPS echo
	// against fast Mainland China & global IP echo services (immune to Fake-IP 198.18.0.x & 1.1.1.1 GFW blocks).
	if localPhysicalIP != nil && !localPhysicalIP.IsLoopback() {
		network := "tcp4"
		echoURLs := []string{
			"http://4.ipw.cn",
			"https://4.ipw.cn",
			"http://myip.ipip.net",
			"http://ddns.oray.com/checkip",
			"https://speed.cloudflare.com/cdn-cgi/trace",
		}
		if localPhysicalIP.To4() == nil {
			network = "tcp6"
			echoURLs = []string{
				"http://6.ipw.cn",
				"https://6.ipw.cn",
				"https://speed.cloudflare.com/cdn-cgi/trace",
			}
		}

		for _, rawURL := range echoURLs {
			u, err := url.Parse(rawURL)
			if err != nil {
				continue
			}
			hostName := u.Hostname()
			port := u.Port()
			if port == "" {
				if u.Scheme == "https" {
					port = "443"
				} else {
					port = "80"
				}
			}
			resolvedHost := resolveDirectTargetHostIP(ctx, hostName, localPhysicalIP)
			if resolvedHost == "" {
				continue
			}
			dialAddr := net.JoinHostPort(resolvedHost, port)
			dialer := &net.Dialer{
				Timeout:   2000 * time.Millisecond,
				LocalAddr: &net.TCPAddr{IP: localPhysicalIP},
			}
			tr := &http.Transport{
				DisableKeepAlives: true,
				TLSClientConfig:   &tls.Config{ServerName: hostName},
				DialContext: func(dctx context.Context, _, _ string) (net.Conn, error) {
					return dialer.DialContext(dctx, network, dialAddr)
				},
			}
			client := &http.Client{Transport: tr, Timeout: 2300 * time.Millisecond}
			qctx, cancel := context.WithTimeout(ctx, 2300*time.Millisecond)
			req, err := http.NewRequestWithContext(qctx, http.MethodGet, rawURL, nil)
			if err != nil {
				cancel()
				tr.CloseIdleConnections()
				continue
			}
			req.Host = hostName
			req.Header.Set("User-Agent", "curl/8.7.1")
			resp, err := client.Do(req)
			if err != nil {
				lastErr = err
				cancel()
				tr.CloseIdleConnections()
				continue
			}
			body, _ := io.ReadAll(io.LimitReader(resp.Body, 2048))
			_ = resp.Body.Close()
			cancel()
			tr.CloseIdleConnections()

			if ipStr := extractPublicIPFromText(string(body)); ipStr != "" {
				return ipStr, nil
			}
		}
	}

	// Method B: Fallback to remote SSH_CLIENT / SSH_CONNECTION peer IP if publicly routable
	sshProbeCmd := `printf '%s' "${SSH_CLIENT%% *}"; if [ -z "$SSH_CLIENT" ] && [ -n "$SSH_CONNECTION" ]; then printf '%s' "${SSH_CONNECTION%% *}"; fi`
	if remoteExec != nil {
		raw, err := remoteExec(ctx, sshProbeCmd)
		if err == nil {
			if ipStr := extractPublicIPFromText(raw); ipStr != "" {
				return ipStr, nil
			}
		} else {
			lastErr = err
		}
	}
	if sshClient != nil {
		sess, err := sshClient.NewSession()
		if err == nil {
			defer sess.Close()
			var buf bytes.Buffer
			sess.Stdout = &buf
			if serr := sess.Run(sshProbeCmd); serr == nil {
				if ipStr := extractPublicIPFromText(buf.String()); ipStr != "" {
					return ipStr, nil
				}
			} else {
				lastErr = serr
			}
		} else {
			lastErr = err
		}
	}
	return "", lastErr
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
		// Prefer Win32 IcmpSendEcho2Ex bound directly to physical NIC IPv4 (bypasses TUN without Admin rights & immune to GBK locale).
		if parsed := net.ParseIP(targetIP); parsed != nil && parsed.To4() != nil {
			if hops, tool, err := runPlatformPhysicalTraceroute(tctx, targetIP, localIP, maxHops, onPartial); err == nil && len(hops) > 0 {
				return hops, tool, nil
			}
		}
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

	// Zero-install remote return trace priority:
	// 1. nexttrace (rich ASN + ICMP)
	// 2. mtr -i 0.2 (fast 1.5s ICMP report + ASN)
	// 3. traceroute -I (ICMP mode; if UDP fallback yields <= 2 hops due to firewall, auto-fallback to parallel ping-ttl!)
	// 4. parallel ping-ttl (launches all 1..MAX ICMP TTL probes concurrently using /proc/uptime timing -> finishes 22 hops in ~2.1s,
	//    placed BEFORE UDP `tracepath` because minimal Ubuntu/Debian images ship `tracepath` whose UDP high ports get dropped at Hop 1!)
	// 5. tracepath (last-resort UDP fallback)
	runParallelPingSh :=
		`printf '__TOOL__=ping-ttl\n'; ` +
			`TD="/tmp/rhtrace_$$"; mkdir -p "$TD" 2>/dev/null; ` +
			`ttl=1; while [ "$ttl" -le "$MAX" ]; do ` +
			`( t0=$(cut -d' ' -f1 /proc/uptime 2>/dev/null || echo 0); ` +
			`out=$(ping -n -c 1 -W 1 -t "$ttl" "$TGT" 2>&1); ` +
			`t1=$(cut -d' ' -f1 /proc/uptime 2>/dev/null || echo 0); ` +
			`rping=""; ` +
			`case "$out" in *time=*) ;; *[Ff]rom\ *) ` +
			`hip=$(printf '%%s' "$out" | sed -n 's/.*[Ff]rom \([0-9a-fA-F.:]*\).*/\1/p' | head -n 1); ` +
			`if [ -n "$hip" ]; then rping=$(ping -n -c 1 -W 1 "$hip" 2>&1); fi ;; esac; ` +
			`printf 'TTL=%%d|T0=%%s|T1=%%s|%%s|RPING=%%s\n' "$ttl" "$t0" "$t1" "$(printf '%%s' "$out" | tr '\r\n' '  ')" "$(printf '%%s' "$rping" | tr '\r\n' '  ')" > "$TD/$ttl" ) & ` +
			`ttl=$((ttl+1)); done; wait; ` +
			`ttl=1; while [ "$ttl" -le "$MAX" ]; do [ -f "$TD/$ttl" ] && cat "$TD/$ttl"; ttl=$((ttl+1)); done; ` +
			`rm -rf "$TD" 2>/dev/null`

	script := fmt.Sprintf(
		`TGT=%s; MAX=%d; `+
			`if command -v nexttrace >/dev/null 2>&1; then printf '__TOOL__=nexttrace\n'; nexttrace -n -q 2 -m "$MAX" --raw "$TGT" 2>/dev/null; `+
			`elif command -v mtr >/dev/null 2>&1; then printf '__TOOL__=mtr\n'; mtr -n -z -c 3 -i 0.2 --report-wide -m "$MAX" "$TGT" 2>/dev/null || mtr -n -c 3 -i 0.2 --report-wide -m "$MAX" "$TGT" 2>/dev/null; `+
			`elif command -v traceroute >/dev/null 2>&1; then `+
			`trout=$(traceroute -I -n -q 2 -w 1 -m "$MAX" "$TGT" 2>/dev/null || traceroute -n -q 2 -w 1 -m "$MAX" "$TGT" 2>/dev/null); `+
			`resp_cnt=$(printf '%%s\n' "$trout" | grep -E 'ms' | wc -l); `+
			`if [ "$resp_cnt" -ge 3 ] || ! command -v ping >/dev/null 2>&1; then printf '__TOOL__=traceroute\n%%s\n' "$trout"; `+
			`else `+runParallelPingSh+`; fi; `+
			`elif command -v ping >/dev/null 2>&1; then `+runParallelPingSh+`; `+
			`elif command -v tracepath >/dev/null 2>&1; then printf '__TOOL__=tracepath\n'; tracepath -n -m "$MAX" "$TGT" 2>/dev/null; `+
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
	reWinTracertRTT = lazyre.Regexp{Pattern: `(<\s*1|\d+)\s*(?:ms|毫秒|\xba\xc1\xc3\xeb)`}
	reIPv4OrV6Token = lazyre.Regexp{Pattern: `([0-9]{1,3}(?:\.[0-9]{1,3}){3}|[0-9a-fA-F:]{3,})`}
	reMTRLine       = lazyre.Regexp{Pattern: `^\s*(\d+)\.\|--\s+(\S+)(?:\s+(AS\d+|\?\?\?))?\s+([0-9.]+)%?\s+\d+\s+([0-9.]+)\s+([0-9.]+)\s+([0-9.]+)\s+([0-9.]+)`}
	reFloatMs       = lazyre.Regexp{Pattern: `([0-9]+(?:\.[0-9]+)?)\s*ms`}
	reASNToken      = lazyre.Regexp{Pattern: `\bAS(\d{2,10})\b`}
	rePingTimeMs    = lazyre.Regexp{Pattern: `time[=<]([0-9.]+)\s*ms`}
	reBytesFrom     = lazyre.Regexp{Pattern: `(?i)bytes\s+from\s+([0-9a-fA-F.:]+)`}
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
		_ = &reMTRLine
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

// ParsePingTTLSweep parses our zero-install POSIX `TTL=<n>|[T0=..|T1=..|]<ping output>` fallback lines.
func ParsePingTTLSweep(raw string) []RouteHop {
	var out []RouteHop
	var targetReachedIP string

	for _, line := range strings.Split(strings.ReplaceAll(raw, "\r\n", "\n"), "\n") {
		if !strings.HasPrefix(line, "TTL=") {
			continue
		}
		rest := strings.TrimPrefix(line, "TTL=")
		parts := strings.SplitN(rest, "|", 2)
		if len(parts) != 2 {
			continue
		}
		ttl, err := strconv.Atoi(strings.TrimSpace(parts[0]))
		if err != nil || ttl < 1 {
			continue
		}
		body := parts[1]
		var uptimeDeltaMs float64
		if strings.HasPrefix(body, "T0=") {
			segs := strings.SplitN(body, "|", 3)
			if len(segs) == 3 && strings.HasPrefix(segs[1], "T1=") {
				t0, e0 := strconv.ParseFloat(strings.TrimSpace(strings.TrimPrefix(segs[0], "T0=")), 64)
				t1, e1 := strconv.ParseFloat(strings.TrimSpace(strings.TrimPrefix(segs[1], "T1=")), 64)
				if e0 == nil && e1 == nil && t1 >= t0 && t0 > 0 {
					uptimeDeltaMs = (t1 - t0) * 1000.0
				}
				body = segs[2]
			}
		}

		mainBody := body
		rpingBody := ""
		if rIdx := strings.Index(body, "|RPING="); rIdx >= 0 {
			mainBody = body[:rIdx]
			rpingBody = body[rIdx+len("|RPING="):]
		}

		hopIP := "*"
		if idx := strings.Index(strings.ToLower(mainBody), "from "); idx >= 0 {
			after := mainBody[idx+5:]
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

		rtt := 0.0
		if tm := rePingTimeMs.FindStringSubmatch(mainBody); len(tm) == 2 {
			if v, perr := strconv.ParseFloat(tm[1], 64); perr == nil {
				rtt = round1(v)
			}
		}
		if rtt <= 0 && rpingBody != "" {
			if tm := rePingTimeMs.FindStringSubmatch(rpingBody); len(tm) == 2 {
				if v, perr := strconv.ParseFloat(tm[1], 64); perr == nil {
					rtt = round1(v)
				}
			}
		}
		// Subtract ~45ms parallel subshell fork+exec overhead when falling back to /proc/uptime on ICMP-silent transit hops
		if rtt <= 0 && uptimeDeltaMs > 0 && uptimeDeltaMs < 2500 {
			adj := uptimeDeltaMs - 45.0
			if adj < 1.0 {
				adj = 1.0
			}
			rtt = round1(adj)
		}
		if rtt <= 0 {
			rtt = 1.0
		}

		out = append(out, RouteHop{
			Hop:      ttl,
			IP:       hopIP,
			MaskedIP: MaskEndpointIP(hopIP),
			RTTMs:    rtt,
			LossPct:  0,
		})

		// Parallel ping-ttl probes all 1..MAX simultaneously; stop once destination replies "bytes from <dst>" in mainBody!
		if bm := reBytesFrom.FindStringSubmatch(mainBody); len(bm) == 2 {
			clean := strings.Trim(bm[1], ":(),")
			if clean == hopIP {
				targetReachedIP = hopIP
				break
			}
		}
		if targetReachedIP != "" && hopIP == targetReachedIP {
			break
		}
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
	return EnrichRouteHopsWithTarget(nil, rawHops, isReturn, targetRegion, "", false)
}

// EnrichRouteHopsWithTarget enriches hops with optional bounded PTR hostname carrier lookup (`ctx != nil`),
// destination-reach awareness (`expectedDestIP`), and `directTCPReachable` so campus/ISP ICMP firewalls
// never cause false IEPL grades or false 67% bottleneck alarms.
func EnrichRouteHopsWithTarget(
	ctx context.Context,
	rawHops []RouteHop,
	isReturn bool,
	targetRegion string,
	expectedDestIP string,
	directTCPReachable bool,
) (enriched []RouteHop, grade string, detourAnomaly string) {
	if len(rawHops) == 0 {
		return []RouteHop{}, "UNKNOWN", ""
	}
	enriched = make([]RouteHop, len(rawHops))
	copy(enriched, rawHops)

	// Optional bounded parallel PTR hostname lookup for public hops (<= 850ms total)
	ptrByIP := lookupHopPTRsBounded(ctx, enriched)

	lastRespIdx := -1
	publicHopCount := 0
	firstPublicIdx := -1
	lastPublicIdx := -1
	for i, h := range enriched {
		if h.IP != "*" && h.IP != "" {
			lastRespIdx = i
			if parsed := net.ParseIP(h.IP); parsed != nil && !IsNonPublicIP(parsed) {
				publicHopCount++
				if firstPublicIdx < 0 {
					firstPublicIdx = i
				}
				lastPublicIdx = i
			}
		}
	}

	destReached := false
	if expectedDestIP != "" && lastRespIdx >= 0 {
		destReached = enriched[lastRespIdx].IP == expectedDestIP
	} else if lastRespIdx >= 0 && publicHopCount > 0 {
		destReached = true
	}
	destClean := (destReached && lastRespIdx >= 0 && (enriched[lastRespIdx].LossPct == 0 || (directTCPReachable && enriched[lastRespIdx].LossPct <= 35))) ||
		(!destReached && directTCPReachable)

	var (
		hasCN2GIA   bool
		hasCU9929   bool
		hasCMIN2    bool
		hasCT163    bool
		hasCU4837   bool
		hasCMI      bool
		hasCERNET   bool
		hasHKT      bool
		hasIIJ      bool
		hasSoftBank bool
		hasKDDI     bool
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
			if i < lastRespIdx {
				h.BackboneLabel = "隐藏路由跳"
			} else {
				h.BackboneLabel = "ICMP 不响应"
			}
			h.Tier = "timeout"
			if destClean && i < lastRespIdx {
				h.ICMPRateLimited = true
			}
			continue
		}

		asn, bb, label, tier := classifyHopIPAndASN(
			h.IP,
			h.ASN,
			ptrByIP[h.IP],
			i,
			nHops,
			isReturn,
			firstPublicIdx,
			lastPublicIdx,
			destReached,
		)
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
		case "CERNET":
			hasCERNET = true
		case "HKT":
			hasHKT = true
		case "IIJ":
			hasIIJ = true
		case "SOFTBANK":
			hasSoftBank = true
		case "KDDI":
			hasKDDI = true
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
			if destClean && (i < lastRespIdx || !destReached) {
				h.ICMPRateLimited = true
				h.RealBottleneck = false
			} else if destClean && i == lastRespIdx && directTCPReachable && h.LossPct <= 35 {
				// Single-probe Wi-Fi ICMP jitter when physical TCP handshake succeeded cleanly is NOT a real link bottleneck
				h.RealBottleneck = false
			} else if destReached && lastRespIdx >= 0 && enriched[lastRespIdx].LossPct > 0 && !destClean {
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

	// Detect abnormal trans-oceanic RTT spike / boomerang routing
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

	// Honest grade when local campus/corporate NAT or remote datacenter firewall blocked ICMP before any public hop responded
	if publicHopCount == 0 {
		if !isReturn {
			if directTCPReachable {
				grade = "内网屏蔽 ICMP (请看回程)"
				if detourAnomaly == "" {
					detourAnomaly = "本机所在多层内网/校园企业网关屏蔽了出站 ICMP 路由回包（仅显示内网网关跳点，TCP 直连正常）；跨海骨干线路请以下方「远端只读 SSH 回程跳点」为准"
				}
			} else {
				grade = "出站 ICMP 被屏蔽"
			}
		} else {
			grade = "机房回程 ICMP 受限"
		}
		return enriched, grade, detourAnomaly
	}

	// When ONLY the final destination IP itself replied (Echo Reply Type 0 allowed) while ALL intermediate public routers
	// timed out (upstream campus/corporate NAT gateway dropped inbound ICMP Time Exceeded Type 11), report honestly instead of guessing BGP Direct.
	timeoutBetween := 0
	for i := 0; i < lastRespIdx; i++ {
		if enriched[i].IP == "*" || enriched[i].IP == "" {
			timeoutBetween++
		}
	}
	if !isReturn && destReached && publicHopCount == 1 && timeoutBetween >= 3 {
		return enriched, "直连可达 (内网拦截中间跳)", detourAnomaly
	}

	// Derive overall route grade from verified carrier hops
	switch {
	case hasIEPL && !hasCT163 && !hasCU4837:
		grade = "IEPL/IPLC Tunnel"
	case hasCN2GIA && hasSoftBank:
		grade = "CN2 GIA + SoftBank"
	case hasCN2GIA && hasHKT:
		grade = "CN2 GIA + HKT"
	case hasCN2GIA:
		grade = "CN2 GIA (AS4809)"
	case hasCU9929 && hasSoftBank:
		grade = "CUII 9929 + SoftBank"
	case hasCU9929:
		grade = "CUII 9929 (AS9929)"
	case hasCMIN2:
		grade = "CMIN2 (AS58807)"
	case hasCT163 && hasSoftBank:
		grade = "163 + SoftBank"
	case hasCT163 && hasIIJ:
		grade = "163 + IIJ"
	case hasCT163 && hasHKT:
		grade = "163 + HKT"
	case hasCT163 && hasPCCW:
		grade = "163 + PCCW"
	case hasCT163 && hasNTT:
		grade = "163 + NTT"
	case hasCT163 && (hasCogent || hasHE):
		grade = "163 + Cogent/HE"
	case hasCU4837 && hasSoftBank:
		grade = "4837 + SoftBank"
	case hasCU4837 && hasIIJ:
		grade = "4837 + IIJ"
	case hasCU4837 && hasNTT:
		grade = "4837 + NTT"
	case hasCMI && hasSoftBank:
		grade = "CMI + SoftBank"
	case hasCMI && hasHKT:
		grade = "CMI + HKT"
	case hasCMI && hasPCCW:
		grade = "CMI + PCCW"
	case hasCERNET && hasSoftBank:
		grade = "CERNET + SoftBank"
	case hasCERNET:
		grade = "教育网 CERNET (AS4538)"
	case hasHKT:
		grade = "HKT 商宽 (AS4760)"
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
	case hasKDDI:
		grade = "KDDI (AS2516)"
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

func lookupHopPTRsBounded(ctx context.Context, hops []RouteHop) map[string]string {
	out := make(map[string]string)
	if ctx == nil {
		return out
	}
	var uniqueIPs []string
	seen := make(map[string]bool)
	for _, h := range hops {
		if h.IP == "" || h.IP == "*" || seen[h.IP] {
			continue
		}
		parsed := net.ParseIP(h.IP)
		if parsed == nil || IsNonPublicIP(parsed) {
			continue
		}
		seen[h.IP] = true
		uniqueIPs = append(uniqueIPs, h.IP)
		if len(uniqueIPs) >= 20 {
			break
		}
	}
	if len(uniqueIPs) == 0 {
		return out
	}

	lctx, cancel := context.WithTimeout(ctx, 850*time.Millisecond)
	defer cancel()

	var mu sync.Mutex
	var wg sync.WaitGroup
	for _, ipStr := range uniqueIPs {
		wg.Add(1)
		go func(target string) {
			defer wg.Done()
			names, err := net.DefaultResolver.LookupAddr(lctx, target)
			if err == nil && len(names) > 0 {
				ptr := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(names[0]), "."))
				if ptr != "" {
					mu.Lock()
					out[target] = ptr
					mu.Unlock()
				}
			}
		}(ipStr)
	}
	wg.Wait()
	return out
}

func classifyHopIPAndASN(
	ipStr, rawASN, ptrHost string,
	idx, total int,
	isReturn bool,
	firstPublicIdx, lastPublicIdx int,
	destReached bool,
) (asn, backbone, label, tier string) {
	asn = strings.ToUpper(strings.TrimSpace(rawASN))
	ip := net.ParseIP(ipStr)
	if ip == nil {
		return asn, "TRANSIT", "骨干路由", "standard"
	}

	// Private / CGNAT hops:
	// - Any private hop BEFORE the first public IP (e.g. 192.168.31.1 -> 10.60.0.1 -> 192.168.41.1 multi-layer campus/LAN,
	//   or VPS datacenter internal bridge 10.91.0.1 on return Hop 1) is strictly a local/origin gateway — NEVER IEPL!
	// - IEPL/BGP private tunnel hop ONLY applies when sandwiched strictly BETWEEN a seen public ingress IP and a seen public egress IP
	//   on a completed route!
	if IsNonPublicIP(ip) {
		v4 := ip.To4()
		isCGNAT := v4 != nil && v4[0] == 100 && v4[1] >= 64 && v4[1] <= 127
		if !isReturn {
			if firstPublicIdx < 0 || idx < firstPublicIdx {
				if isCGNAT {
					return "CGNAT", "LAN_GW", "运营商内网 CGNAT", "local"
				}
				if idx == 0 {
					return "RFC1918", "LAN_GW", "本地路由器", "local"
				}
				return "RFC1918", "LAN_GW", "上级内网网关", "local"
			}
			if destReached && lastPublicIdx > firstPublicIdx && idx > firstPublicIdx && idx < lastPublicIdx {
				return "PRIVATE", "BGP_IEPL", "内网/专线跳", "premium"
			}
			return "RFC1918", "LAN_GW", "机房内网跳", "local"
		}
		// Return direction (VPS -> Home):
		if firstPublicIdx < 0 || idx < firstPublicIdx {
			return "RFC1918", "LAN_GW", "机房内网网关", "local"
		}
		if idx > lastPublicIdx {
			return "RFC1918", "LAN_GW", "本地内网网关", "local"
		}
		if destReached && lastPublicIdx > firstPublicIdx && idx > firstPublicIdx && idx < lastPublicIdx {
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
	case "AS4538":
		return "AS4538", "CERNET", "教育网 CERNET", "standard"
	case "AS4760", "AS4515":
		return "AS4760", "HKT", "HKT 香港商宽", "premium"
	case "AS2497":
		return "AS2497", "IIJ", "IIJ 日本", "premium"
	case "AS17676":
		return "AS17676", "SOFTBANK", "SoftBank 软银", "premium"
	case "AS2516":
		return "AS2516", "KDDI", "KDDI 日本", "standard"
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

	// Check Reverse-DNS PTR hostname keywords (catches 99% of SoftBank bbtec.net, IIJ, NTT, HKT, PCCW, Cogent, HE, CERNET routers!)
	if ptrHost != "" {
		switch {
		case strings.Contains(ptrHost, "bbtec.net") || strings.Contains(ptrHost, "softbank") || strings.Contains(ptrHost, "idc.jp"):
			return "AS17676", "SOFTBANK", "SoftBank 软银", "premium"
		case strings.Contains(ptrHost, "iij.ad.jp"):
			return "AS2497", "IIJ", "IIJ 日本", "premium"
		case strings.Contains(ptrHost, "ntt.net") || strings.Contains(ptrHost, "verio.net"):
			return "AS2914", "NTT", "NTT 国际", "congested"
		case strings.Contains(ptrHost, "kddi.net") || strings.Contains(ptrHost, "dion.ne.jp"):
			return "AS2516", "KDDI", "KDDI 日本", "standard"
		case strings.Contains(ptrHost, "netvigator") || strings.Contains(ptrHost, "imsbiz") || strings.Contains(ptrHost, "hkt.com"):
			return "AS4760", "HKT", "HKT 香港商宽", "premium"
		case strings.Contains(ptrHost, "pccwbtn") || strings.Contains(ptrHost, "pccwglobal"):
			return "AS3491", "PCCW", "PCCW Global", "premium"
		case strings.Contains(ptrHost, "cn2"):
			return "AS4809", "CN2_GIA", "CN2 GIA", "premium"
		case strings.Contains(ptrHost, "chinanet") || strings.Contains(ptrHost, "chinatelecom") || strings.Contains(ptrHost, "163data"):
			return "AS4134", "CT_163", "电信 163", "congested"
		case strings.Contains(ptrHost, "china169") || strings.Contains(ptrHost, "chinaunicom") || strings.Contains(ptrHost, "cncgroup"):
			return "AS4837", "CU_4837", "联通 4837", "standard"
		case strings.Contains(ptrHost, "cmi.chinamobile") || strings.Contains(ptrHost, "chinamobile"):
			return "AS58453", "CMI", "移动 CMI", "standard"
		case strings.Contains(ptrHost, "cernet") || strings.HasSuffix(ptrHost, ".edu.cn"):
			return "AS4538", "CERNET", "教育网 CERNET", "standard"
		case strings.Contains(ptrHost, "cogentco.com"):
			return "AS174", "COGENT", "Cogent", "congested"
		case strings.Contains(ptrHost, "he.net"):
			return "AS6939", "HE", "HE.net", "congested"
		case strings.Contains(ptrHost, "telia.net") || strings.Contains(ptrHost, "arelion") || strings.Contains(ptrHost, "twelve99"):
			return "AS1299", "TRANSIT", "Arelion (Telia)", "standard"
		case strings.Contains(ptrHost, "gtt.net"):
			return "AS3257", "TRANSIT", "GTT 国际", "standard"
		case strings.Contains(ptrHost, "level3.net") || strings.Contains(ptrHost, "lumen"):
			return "AS3356", "TRANSIT", "Lumen (Level3)", "standard"
		case strings.Contains(ptrHost, "tatacommunications") || strings.Contains(ptrHost, "teleglobe"):
			return "AS6453", "TRANSIT", "Tata 国际", "standard"
		}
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

		// China Unicom CUII 9929 (218.105.0.0/16, 210.51.0.0/16)
		case (b0 == 218 && b1 == 105) || (b0 == 210 && b1 == 51):
			return "AS9929", "CU_9929", "CUII 9929", "premium"

		// China Unicom 4837 Backbone (219.158.0.0/16)
		case b0 == 219 && b1 == 158:
			return "AS4837", "CU_4837", "联通 4837", "standard"

		// China Mobile CMIN2 vs CMI
		case b0 == 223 && (b1 >= 118 && b1 <= 121):
			if (b1 == 120 && b2 >= 192) || (b1 == 118 && b2 < 32) {
				return "AS58807", "CMIN2", "移动 CMIN2", "premium"
			}
			return "AS58453", "CMI", "移动 CMI", "standard"

		case b0 == 221 && (b1 == 183 || b1 == 176):
			return "AS9808", "CMI", "移动骨干", "standard"

		// CERNET Education Network (101.4.0.0/16, 202.112.0.0/14, 210.25.0.0/16)
		case (b0 == 101 && b1 == 4) || (b0 == 202 && b1 >= 112 && b1 <= 115) || (b0 == 210 && b1 == 25):
			return "AS4538", "CERNET", "教育网 CERNET", "standard"

		// HKT Hong Kong Broadband / Business (218.102-103.*, 219.76-79.*, 14.136.*, 14.198.*, 42.2-3.*, 203.198.*, 210.0.*)
		case (b0 == 218 && (b1 == 102 || b1 == 103)) ||
			(b0 == 219 && b1 >= 76 && b1 <= 79) ||
			(b0 == 14 && (b1 == 136 || b1 == 198)) ||
			(b0 == 42 && (b1 == 2 || b1 == 3)) ||
			(b0 == 203 && b1 == 198) ||
			(b0 == 210 && b1 == 0):
			return "AS4760", "HKT", "HKT 香港商宽", "premium"

		// NTT Global (129.250.0.0/16)
		case b0 == 129 && b1 == 250:
			return "AS2914", "NTT", "NTT 国际", "congested"

		// IIJ Japan (210.130.0.0/16, 210.138.0.0/16, 202.232.0.0/16)
		case (b0 == 210 && (b1 == 130 || b1 == 138)) || (b0 == 202 && b1 == 232):
			return "AS2497", "IIJ", "IIJ 日本", "premium"

		// SoftBank BB (126.0.0.0/8, 221.111.0.0/16, 61.192-215.*, 210.228.*, 103.214.168.0/22)
		case b0 == 126 || (b0 == 221 && b1 == 111) || (b0 == 61 && b1 >= 192 && b1 <= 215) || (b0 == 210 && b1 == 228) || (b0 == 103 && b1 == 214):
			return "AS17676", "SOFTBANK", "SoftBank 软银", "premium"

		// PCCW Global (63.218.0.0/16, 63.223.0.0/16)
		case b0 == 63 && (b1 == 218 || b1 == 223):
			return "AS3491", "PCCW", "PCCW Global", "premium"

		// Cogent (38.0.0.0/8, 154.54.0.0/16)
		case b0 == 38 || (b0 == 154 && b1 == 54):
			return "AS174", "COGENT", "Cogent", "congested"

		// Hurricane Electric HE.net
		case (b0 == 72 && b1 == 52) || (b0 == 216 && b1 == 218) || (b0 == 184 && b1 == 105) || (b0 == 64 && b1 == 62):
			return "AS6939", "HE", "HE.net", "congested"

		// Telia / Arelion
		case b0 == 62 && b1 == 115:
			return "AS1299", "TRANSIT", "Arelion (Telia)", "standard"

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

	if (!isReturn && idx <= 2) || (isReturn && idx >= total-2) {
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

// ============================================================
// Physical-NIC Batch BGP ASN / Carrier Enrichment & Actual Line Verdict
// ============================================================

type ipMetaInfo struct {
	Status      string `json:"status"`
	Query       string `json:"query"`
	CountryCode string `json:"countryCode"`
	City        string `json:"city"`
	ISP         string `json:"isp"`
	Org         string `json:"org"`
	AS          string `json:"as"`
}

var ipMetaCache sync.Map // map[string]ipMetaInfo

var reLeadingASN = lazyre.Regexp{Pattern: `(?i)\b(AS\d+)\b`}

func (m ipMetaInfo) ASNCode() string {
	if match := reLeadingASN.FindStringSubmatch(m.AS); len(match) == 2 {
		return strings.ToUpper(match[1])
	}
	return ""
}

func (m ipMetaInfo) ShortCarrierZh() string {
	asn := m.ASNCode()
	combined := strings.ToLower(m.AS + " " + m.ISP + " " + m.Org)
	switch {
	case asn == "AS4809" || strings.Contains(combined, "cn2"):
		return "电信 CN2 GIA"
	case asn == "AS9929" || strings.Contains(combined, "9929"):
		return "联通 9929"
	case asn == "AS58807" || strings.Contains(combined, "cmin2"):
		return "移动 CMIN2"
	case asn == "AS58453" || strings.Contains(combined, "china mobile international"):
		return "移动 CMI"
	case asn == "AS9808" || asn == "AS56040" || asn == "AS56041" || asn == "AS56046" || asn == "AS56047" || asn == "AS56048" || strings.Contains(combined, "china mobile"):
		return "中国移动"
	case asn == "AS4134" || asn == "AS4812" || strings.Contains(combined, "chinatelecom") || strings.Contains(combined, "china telecom"):
		return "中国电信 163"
	case asn == "AS4837" || asn == "AS4808" || strings.Contains(combined, "china unicom") || strings.Contains(combined, "unicom"):
		return "中国联通 4837"
	case asn == "AS4538" || strings.Contains(combined, "cernet"):
		return "教育网 CERNET"
	case asn == "AS4760" || asn == "AS4515" || strings.Contains(combined, "hong kong telecommunications") || strings.Contains(combined, "hkt "):
		return "HKT 香港商宽"
	case asn == "AS17676" || strings.Contains(combined, "softbank") || strings.Contains(combined, "bbtec"):
		return "SoftBank 软银"
	case asn == "AS2497" || strings.Contains(combined, "internet initiative japan"):
		return "IIJ 日本"
	case asn == "AS2516" || strings.Contains(combined, "kddi"):
		return "KDDI 日本"
	case asn == "AS2914" || strings.Contains(combined, "ntt "):
		return "NTT 国际"
	case asn == "AS3491" || strings.Contains(combined, "pccw"):
		return "PCCW Global"
	case asn == "AS174" || strings.Contains(combined, "cogent"):
		return "Cogent"
	case asn == "AS6939" || strings.Contains(combined, "hurricane electric"):
		return "HE.net"
	case asn == "AS13335" || strings.Contains(combined, "cloudflare"):
		return "Cloudflare"
	case strings.Contains(combined, "ctgnet") || asn == "AS23764":
		return "电信 CTGNet GIA"
	case strings.Contains(combined, "greencloud") || strings.Contains(combined, "xtom"):
		if m.CountryCode != "" {
			return fmt.Sprintf("GreenCloud/xTom (%s)", m.CountryCode)
		}
		return "GreenCloud/xTom"
	case strings.Contains(combined, "dmit"):
		return "DMIT 机房"
	}

	name := strings.TrimSpace(m.Org)
	if name == "" || len(name) > 26 {
		name = strings.TrimSpace(m.ISP)
	}
	if name == "" && m.AS != "" {
		name = strings.TrimSpace(reLeadingASN.ReplaceAllString(m.AS, ""))
	}
	for _, suffix := range []string{" Corporation", " Co., Ltd.", " Co., Ltd", " Limited", " LLC", " Inc.", " Inc", " Corp."} {
		name = strings.TrimSuffix(name, suffix)
	}
	name = strings.TrimSpace(name)
	if len(name) > 22 {
		name = name[:22]
	}
	if name != "" && m.CountryCode != "" {
		return fmt.Sprintf("%s (%s)", name, m.CountryCode)
	}
	if name != "" {
		return name
	}
	if m.CountryCode != "" {
		return fmt.Sprintf("国际路由 (%s)", m.CountryCode)
	}
	return ""
}

func collectTracePublicIPs(outHops, retHops []RouteHop, homeIP, destIP string) []string {
	seen := make(map[string]bool)
	var list []string
	add := func(raw string) {
		s := strings.TrimSpace(raw)
		if s == "" || s == "*" || seen[s] {
			return
		}
		parsed := net.ParseIP(s)
		if parsed == nil || IsNonPublicIP(parsed) {
			return
		}
		seen[s] = true
		list = append(list, parsed.String())
	}
	add(homeIP)
	add(destIP)
	for _, h := range outHops {
		add(h.IP)
	}
	for _, h := range retHops {
		add(h.IP)
	}
	if len(list) > 35 {
		list = list[:35]
	}
	return list
}

func lookupBatchIPMetaBounded(ctx context.Context, localIP net.IP, ips []string) map[string]ipMetaInfo {
	out := make(map[string]ipMetaInfo, len(ips))
	if len(ips) == 0 {
		return out
	}
	var uncached []string
	for _, ip := range ips {
		if v, ok := ipMetaCache.Load(ip); ok {
			out[ip] = v.(ipMetaInfo)
		} else {
			uncached = append(uncached, ip)
		}
	}
	if len(uncached) == 0 || ctx == nil || localIP == nil || localIP.IsLoopback() {
		return out
	}

	bctx, cancel := context.WithTimeout(ctx, 2200*time.Millisecond)
	defer cancel()

	apiIP := resolveDirectTargetHostIP(bctx, "ip-api.com", localIP)
	if apiIP == "" {
		return out
	}

	payload, err := json.Marshal(uncached)
	if err != nil {
		return out
	}

	network := "tcp4"
	if localIP.To4() == nil {
		network = "tcp6"
	}
	dialAddr := net.JoinHostPort(apiIP, "80")
	dialer := &net.Dialer{
		Timeout:   1500 * time.Millisecond,
		LocalAddr: &net.TCPAddr{IP: localIP},
	}
	tr := &http.Transport{
		DisableKeepAlives: true,
		DialContext: func(dctx context.Context, _, _ string) (net.Conn, error) {
			return dialer.DialContext(dctx, network, dialAddr)
		},
	}
	defer tr.CloseIdleConnections()

	client := &http.Client{Transport: tr, Timeout: 1900 * time.Millisecond}
	req, err := http.NewRequestWithContext(
		bctx,
		http.MethodPost,
		"http://ip-api.com/batch?fields=status,query,countryCode,city,isp,org,as",
		bytes.NewReader(payload),
	)
	if err != nil {
		return out
	}
	req.Host = "ip-api.com"
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "RouteHelm-Probe/1.1")

	resp, err := client.Do(req)
	if err != nil {
		return out
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return out
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 64*1024))
	if err != nil {
		return out
	}
	var parsed []ipMetaInfo
	if err := json.Unmarshal(body, &parsed); err != nil {
		return out
	}
	for _, item := range parsed {
		if item.Status == "success" && item.Query != "" {
			ipMetaCache.Store(item.Query, item)
			out[item.Query] = item
		}
	}
	return out
}

func applyBatchIPMetaToHops(hops []RouteHop, metaMap map[string]ipMetaInfo) {
	for i := range hops {
		h := &hops[i]
		m, ok := metaMap[h.IP]
		if !ok {
			continue
		}
		code := m.ASNCode()
		combined := strings.ToLower(m.AS + " " + m.ISP + " " + m.Org)
		// Normalize carrier subtype ASNs when ISP/Org unambiguously identifies premium vs standard plane
		switch {
		case strings.Contains(combined, "cn2") || strings.Contains(combined, "ctgnet") || code == "AS23764":
			code = "AS4809"
		case strings.Contains(combined, "cmin2"):
			code = "AS58807"
		case code == "AS56040" || code == "AS56041" || code == "AS56046" || code == "AS56047" || code == "AS56048":
			code = "AS9808"
		case code == "AS4812":
			code = "AS4134"
		}
		if code != "" && (h.ASN == "" || h.ASN == "ISP" || h.ASN == "DEST" || h.ASN == "ORIGIN") {
			h.ASN = code
		}
	}
}

func mergeBatchLabelsIntoEnriched(hops []RouteHop, metaMap map[string]ipMetaInfo, isReturn bool) {
	for i := range hops {
		h := &hops[i]
		m, ok := metaMap[h.IP]
		if !ok {
			continue
		}
		if code := m.ASNCode(); code != "" && (h.ASN == "" || h.ASN == "ISP" || h.ASN == "DEST" || h.ASN == "ORIGIN") {
			h.ASN = code
		}
		// Upgrade generic fallback labels ("国际骨干" / "目标落地机房" / "VPS 机房网关" / "城域宽带") to real ISP/Org + Country!
		if h.Backbone == "TRANSIT" || h.Backbone == "ISP_EDGE" {
			if rich := m.ShortCarrierZh(); rich != "" {
				h.BackboneLabel = rich
				if !isReturn && i == len(hops)-1 && h.Backbone == "TRANSIT" {
					h.BackboneLabel = rich
				}
			}
		}
	}
}

func buildRouteTraceSummaryWithMeta(r RouteTraceResult, rawHomeIP, resolvedIP string, metaMap map[string]ipMetaInfo, outboundRelayLabel string) string {
	base := buildRouteTraceSummary(r)
	verdict := synthesizeActualLineVerdict(r, rawHomeIP, resolvedIP, metaMap)
	var prefixParts []string
	if verdict != "" {
		prefixParts = append(prefixParts, "ActualLine="+verdict)
	}
	if outboundRelayLabel != "" {
		prefixParts = append(prefixParts, "OutboundRelay="+outboundRelayLabel)
	}
	if len(prefixParts) == 0 {
		return base
	}
	prefix := strings.Join(prefixParts, " | ")
	if base == "" {
		return prefix
	}
	return prefix + " | " + base
}

func synthesizeActualLineVerdict(r RouteTraceResult, rawHomeIP, resolvedIP string, metaMap map[string]ipMetaInfo) string {
	var originPart string
	if hm, ok := metaMap[rawHomeIP]; ok {
		carrier := hm.ShortCarrierZh()
		asn := hm.ASNCode()
		if carrier != "" && asn != "" {
			originPart = fmt.Sprintf("%s (%s)", carrier, asn)
		} else if carrier != "" {
			originPart = carrier
		}
	}
	if originPart == "" {
		originPart = "本机直连宽带"
	}

	var backbonePart string
	isCleanGrade := func(g string) bool {
		return g != "" &&
			g != "UNKNOWN" &&
			g != "UNAVAILABLE" &&
			g != "NO_SSH" &&
			g != "SSH_ERROR" &&
			g != "BGP Direct" &&
			!strings.Contains(g, "内网") &&
			!strings.Contains(g, "屏蔽") &&
			!strings.Contains(g, "受限") &&
			!strings.Contains(g, "TUN")
	}
	if isCleanGrade(r.ReturnGrade) && isCleanGrade(r.OutboundGrade) && r.ReturnGrade != r.OutboundGrade {
		backbonePart = fmt.Sprintf("去程 %s / 回程 %s", r.OutboundGrade, r.ReturnGrade)
	} else if isCleanGrade(r.ReturnGrade) {
		backbonePart = r.ReturnGrade
	} else if isCleanGrade(r.OutboundGrade) {
		backbonePart = r.OutboundGrade
	}

	var destPart string
	var destCC string
	if dm, ok := metaMap[resolvedIP]; ok {
		destCC = strings.ToUpper(strings.TrimSpace(dm.CountryCode))
		carrier := dm.ShortCarrierZh()
		asn := dm.ASNCode()
		if carrier != "" && asn != "" && !strings.Contains(backbonePart, asn) {
			destPart = fmt.Sprintf("落地 %s (%s)", carrier, asn)
		} else if carrier != "" && !strings.Contains(backbonePart, carrier) {
			destPart = fmt.Sprintf("落地 %s", carrier)
		}
	}

	var rttVerdict string
	if r.DirectRTTMs > 0 {
		switch destCC {
		case "HK", "MO", "TW":
			if r.DirectRTTMs <= 65 {
				rttVerdict = fmt.Sprintf("近岸直连 %dms（无绕路）", r.DirectRTTMs)
			} else if r.DirectRTTMs >= 150 {
				rttVerdict = fmt.Sprintf("直连 %dms（时延偏高，疑似跨洋绕路）", r.DirectRTTMs)
			} else {
				rttVerdict = fmt.Sprintf("直连 %dms", r.DirectRTTMs)
			}
		case "JP", "KR", "SG":
			if r.DirectRTTMs <= 115 {
				rttVerdict = fmt.Sprintf("亚太直连 %dms（无跨洋绕美）", r.DirectRTTMs)
			} else if r.DirectRTTMs >= 165 {
				rttVerdict = fmt.Sprintf("直连 %dms（疑似绕美）", r.DirectRTTMs)
			} else {
				rttVerdict = fmt.Sprintf("直连 %dms", r.DirectRTTMs)
			}
		case "US", "CA":
			rttVerdict = fmt.Sprintf("美洲跨洋直连 %dms", r.DirectRTTMs)
		case "DE", "NL", "GB", "FR":
			rttVerdict = fmt.Sprintf("欧洲跨洲直连 %dms", r.DirectRTTMs)
		default:
			rttVerdict = fmt.Sprintf("直连 %dms", r.DirectRTTMs)
		}
	}

	var segs []string
	if backbonePart != "" {
		segs = append(segs, fmt.Sprintf("%s ⇄ %s", originPart, backbonePart))
	} else {
		segs = append(segs, originPart)
	}
	if destPart != "" {
		segs = append(segs, destPart)
	}
	if rttVerdict != "" {
		segs = append(segs, rttVerdict)
	}
	if len(segs) <= 1 && backbonePart == "" && destPart == "" {
		return ""
	}
	return strings.Join(segs, " · ")
}

// ============================================================
// Direct Nationwide Public Monitoring Probe Engine (itdog / ping.pe style)
// ============================================================

const (
	// Standard Guangdong provincial public carrier DNS/router anchors for 3-carrier return traces (same as backtrace / nexttrace)
	publicAnchorChinaMobile  = "211.136.192.6" // 广东广州移动 (AS9808/AS56040)
	publicAnchorChinaTelecom = "202.96.128.86" // 广东广州电信 (AS4134)
	publicAnchorChinaUnicom  = "210.21.196.6"  // 广东广州联通 (AS4837)
)

func selectReturnTargetIP(probeSrc, rawHomeIP string, homeMeta ipMetaInfo) string {
	combined := strings.ToLower(homeMeta.AS + " " + homeMeta.ISP + " " + homeMeta.Org)
	asn := homeMeta.ASNCode()
	switch probeSrc {
	case "cm_public":
		if rawHomeIP != "" && (asn == "AS9808" || asn == "AS56040" || strings.Contains(combined, "mobile")) {
			return rawHomeIP
		}
		return publicAnchorChinaMobile
	case "ct_public":
		if rawHomeIP != "" && (asn == "AS4134" || asn == "AS4809" || strings.Contains(combined, "telecom") || strings.Contains(combined, "chinanet")) {
			return rawHomeIP
		}
		return publicAnchorChinaTelecom
	case "cu_public":
		if rawHomeIP != "" && (asn == "AS4837" || asn == "AS9929" || strings.Contains(combined, "unicom")) {
			return rawHomeIP
		}
		return publicAnchorChinaUnicom
	default:
		return rawHomeIP
	}
}

type gpLocationSpec struct {
	Country string `json:"country,omitempty"`
	City    string `json:"city,omitempty"`
	ASN     int    `json:"asn,omitempty"`
	Network string `json:"network,omitempty"`
	Limit   int    `json:"limit,omitempty"`
}

type gpCreateReq struct {
	Type               string           `json:"type"`
	Target             string           `json:"target"`
	Locations          []gpLocationSpec `json:"locations"`
	Limit              int              `json:"limit,omitempty"`
	MeasurementOptions map[string]any   `json:"measurementOptions,omitempty"`
}

type gpCreateResp struct {
	ID string `json:"id"`
}

type gpPollResp struct {
	Status  string `json:"status"`
	Results []struct {
		Probe struct {
			Country string `json:"country"`
			City    string `json:"city"`
			ASN     int    `json:"asn"`
			Network string `json:"network"`
		} `json:"probe"`
		Result struct {
			Status    string `json:"status"`
			RawOutput string `json:"rawOutput"`
		} `json:"result"`
	} `json:"results"`
}

func buildPublicProbeLocationCandidates(probeSrc string, homeMeta ipMetaInfo) [][]gpLocationSpec {
	switch probeSrc {
	case "cm_public":
		return [][]gpLocationSpec{
			{{Country: "CN", City: "Guangzhou", ASN: 56040}, {Country: "CN", ASN: 9808}},
			{{Country: "CN", Network: "China Mobile"}},
			{{Country: "CN"}},
		}
	case "ct_public":
		return [][]gpLocationSpec{
			{{Country: "CN", City: "Dongguan", ASN: 4134}, {Country: "CN", ASN: 4134}},
			{{Country: "CN", ASN: 4134}},
			{{Country: "CN"}},
		}
	case "cu_public":
		return [][]gpLocationSpec{
			{{Country: "CN", ASN: 4837}, {Country: "CN", ASN: 9929}},
			{{Country: "CN", ASN: 4837}},
			{{Country: "CN"}},
		}
	}

	// auto_public: match user's detected broadband carrier
	cc := strings.ToUpper(strings.TrimSpace(homeMeta.CountryCode))
	combined := strings.ToLower(homeMeta.AS + " " + homeMeta.ISP + " " + homeMeta.Org)
	asn := homeMeta.ASNCode()

	if cc == "" || cc == "CN" {
		switch {
		case asn == "AS9808" || asn == "AS56040" || strings.Contains(combined, "mobile"):
			return [][]gpLocationSpec{
				{{Country: "CN", City: "Guangzhou", ASN: 56040}, {Country: "CN", ASN: 9808}},
				{{Country: "CN", Network: "China Mobile"}},
				{{Country: "CN"}},
			}
		case asn == "AS4134" || asn == "AS4809" || strings.Contains(combined, "telecom") || strings.Contains(combined, "chinanet"):
			return [][]gpLocationSpec{
				{{Country: "CN", City: "Dongguan", ASN: 4134}, {Country: "CN", ASN: 4134}},
				{{Country: "CN", ASN: 4134}},
				{{Country: "CN"}},
			}
		case asn == "AS4837" || asn == "AS9929" || strings.Contains(combined, "unicom"):
			return [][]gpLocationSpec{
				{{Country: "CN", ASN: 4837}, {Country: "CN", ASN: 9929}},
				{{Country: "CN", ASN: 4837}},
				{{Country: "CN"}},
			}
		default:
			return [][]gpLocationSpec{{{Country: "CN"}}}
		}
	}
	return [][]gpLocationSpec{{{Country: cc}}}
}

// runDirectPublicProbeTraceroute dispatches a real public monitoring probe (like itdog.cn / ping.pe)
// directly to targetIP (strictly public IPv4/IPv6 literal, zero private domain or user IP sent),
// picks the probe result with the richest public carrier hops, and strips the probe's internal LAN hops
// so Hop #1 starts cleanly on the public carrier network.
func runDirectPublicProbeTraceroute(
	ctx context.Context,
	localIP net.IP,
	targetIP string,
	probeSrc string,
	homeMeta ipMetaInfo,
) ([]RouteHop, string) {
	if ctx == nil || localIP == nil || localIP.IsLoopback() {
		return nil, ""
	}
	dst := net.ParseIP(strings.TrimSpace(targetIP))
	if dst == nil || IsNonPublicIP(dst) {
		return nil, ""
	}

	pctx, cancel := context.WithTimeout(ctx, 11*time.Second)
	defer cancel()

	gpIP := resolveDirectTargetHostIP(pctx, "api.globalping.io", localIP)
	if gpIP == "" {
		return nil, ""
	}

	network := "tcp4"
	if localIP.To4() == nil {
		network = "tcp6"
	}
	dialAddr := net.JoinHostPort(gpIP, "443")
	dialer := &net.Dialer{
		Timeout:   2500 * time.Millisecond,
		LocalAddr: &net.TCPAddr{IP: localIP},
	}
	tr := &http.Transport{
		TLSClientConfig: &tls.Config{ServerName: "api.globalping.io"},
		DialContext: func(dctx context.Context, _, _ string) (net.Conn, error) {
			return dialer.DialContext(dctx, network, dialAddr)
		},
	}
	defer tr.CloseIdleConnections()
	client := &http.Client{Transport: tr, Timeout: 3500 * time.Millisecond}

	var measID string
	for _, locs := range buildPublicProbeLocationCandidates(probeSrc, homeMeta) {
		if pctx.Err() != nil {
			return nil, ""
		}
		reqBody, _ := json.Marshal(gpCreateReq{
			Type:               "traceroute",
			Target:             dst.String(), // Strictly public IP literal only!
			Locations:          locs,
			MeasurementOptions: map[string]any{"protocol": "ICMP"},
		})
		creq, err := http.NewRequestWithContext(pctx, http.MethodPost, "https://api.globalping.io/v1/measurements", bytes.NewReader(reqBody))
		if err != nil {
			continue
		}
		creq.Host = "api.globalping.io"
		creq.Header.Set("Content-Type", "application/json")
		creq.Header.Set("User-Agent", "RouteHelm-Probe/1.1")
		resp, err := client.Do(creq)
		if err != nil {
			continue
		}
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 8192))
		_ = resp.Body.Close()
		if resp.StatusCode >= 200 && resp.StatusCode < 300 {
			var cr gpCreateResp
			if json.Unmarshal(body, &cr) == nil && cr.ID != "" {
				measID = cr.ID
				break
			}
		}
	}
	if measID == "" {
		return nil, ""
	}

	var poll gpPollResp
	for attempt := 0; attempt < 6; attempt++ {
		waitDur := 1800 * time.Millisecond
		if attempt > 0 {
			waitDur = 1400 * time.Millisecond
		}
		select {
		case <-pctx.Done():
			break
		case <-time.After(waitDur):
		}
		greq, err := http.NewRequestWithContext(pctx, http.MethodGet, "https://api.globalping.io/v1/measurements/"+measID, nil)
		if err != nil {
			break
		}
		greq.Host = "api.globalping.io"
		greq.Header.Set("User-Agent", "RouteHelm-Probe/1.1")
		resp, err := client.Do(greq)
		if err != nil {
			continue
		}
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 96*1024))
		_ = resp.Body.Close()
		if json.Unmarshal(body, &poll) == nil && len(poll.Results) > 0 {
			if poll.Status != "in-progress" {
				break
			}
			// If at least one probe already finished with >= 3 public hops after 4.5s, use it without waiting for slower sibling
			if attempt >= 2 {
				ready := false
				for _, r := range poll.Results {
					if r.Result.Status == "finished" && strings.TrimSpace(r.Result.RawOutput) != "" {
						ready = true
						break
					}
				}
				if ready {
					break
				}
			}
		}
	}

	if len(poll.Results) == 0 {
		return nil, ""
	}

	// Pick the probe result with the richest count of distinct public hop IPs
	bestScore := -1
	var bestHops []RouteHop
	var bestLabel string

	for _, resItem := range poll.Results {
		rawOut := strings.TrimSpace(resItem.Result.RawOutput)
		if rawOut == "" {
			continue
		}
		var parsed []RouteHop
		for _, line := range strings.Split(strings.ReplaceAll(rawOut, "\r\n", "\n"), "\n") {
			if h, ok := parseUnixTracerouteLine(line); ok {
				parsed = append(parsed, h)
			}
		}
		parsed = trimTrailingTimeoutHops(parsed)
		firstPub := -1
		pubCount := 0
		for i, h := range parsed {
			if h.IP != "" && h.IP != "*" {
				if p := net.ParseIP(h.IP); p != nil && !IsNonPublicIP(p) {
					pubCount++
					if firstPub < 0 {
						firstPub = i
					}
				}
			}
		}
		if firstPub < 0 || pubCount == 0 {
			continue
		}
		// Strip probe machine's own private LAN/CGNAT gateway hops so Hop #1 begins cleanly on the public carrier network!
		cleanTail := make([]RouteHop, len(parsed[firstPub:]))
		copy(cleanTail, parsed[firstPub:])
		for i := range cleanTail {
			cleanTail[i].Hop = i + 1
		}
		if pubCount > bestScore {
			bestScore = pubCount
			bestHops = cleanTail
			pr := resItem.Probe
			city := strings.TrimSpace(pr.City)
			netLow := strings.ToLower(pr.Network)
			switch {
			case strings.Contains(netLow, "mobile"):
				bestLabel = fmt.Sprintf("%s移动 (AS%d)", city, pr.ASN)
			case strings.Contains(netLow, "telecom") || strings.Contains(netLow, "chinanet"):
				bestLabel = fmt.Sprintf("%s电信 (AS%d)", city, pr.ASN)
			case strings.Contains(netLow, "unicom"):
				bestLabel = fmt.Sprintf("%s联通 (AS%d)", city, pr.ASN)
			default:
				bestLabel = fmt.Sprintf("%s (AS%d)", city, pr.ASN)
			}
		}
	}

	return bestHops, strings.TrimSpace(bestLabel)
}
