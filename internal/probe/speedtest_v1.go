package probe

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"strings"
	"sync"
	"time"

	"routehelm/internal/netsec"
	"routehelm/internal/ssh"
)

const (
	defaultSpeedtestV1URL        = "https://speed.cloudflare.com/__down?bytes=4194304"
	defaultSpeedtestV1MaxSingle  = 4 // MB (lightweight bounded pass)
	defaultSpeedtestV1Streams    = 3
	defaultSpeedtestV1TimeoutSec = 20
)

// SpeedtestProtocolTarget specifies one deployed protocol endpoint for Step ⑤ local physical-NIC isolated quick test.
type SpeedtestProtocolTarget struct {
	Protocol         string `json:"protocol"` // vless | anytls
	Host             string `json:"host"`
	Port             int    `json:"port"`
	ServerName       string `json:"serverName,omitempty"`
	RealityPublicKey string `json:"realityPublicKey,omitempty"`
	RealityShortID   string `json:"realityShortId,omitempty"`
	UUID             string `json:"uuid,omitempty"`
	Password         string `json:"password,omitempty"`
}

// SpeedtestV1Request configures the Step ⑤ v1 local physical-NIC isolated lightweight speedtest.
type SpeedtestV1Request struct {
	HostID            string                    `json:"hostId"`
	PreferredNIC      string                    `json:"preferredNic,omitempty"`
	Protocols         []SpeedtestProtocolTarget `json:"protocols"`
	ProbeURL          string                    `json:"probeUrl,omitempty"`
	MaxSingleMB       int                       `json:"maxSingleMb,omitempty"`
	ConcurrentStreams int                       `json:"concurrentStreams,omitempty"`
	TimeoutSec        int                       `json:"timeoutSec,omitempty"`
}

// SpeedtestProtocolResult captures 1 lightweight pass result for a single deployed protocol.
type SpeedtestProtocolResult struct {
	Protocol         string  `json:"protocol"`
	Host             string  `json:"host"`
	Port             int     `json:"port"`
	Reachable        bool    `json:"reachable"`
	TTFBMs           int     `json:"ttfbMs"`
	SingleStreamMbps float64 `json:"singleStreamMbps"`
	SingleMbps       float64 `json:"singleMbps"`
	ConcurrentMbps   float64 `json:"concurrentMbps"`
	MultiMbps        float64 `json:"multiMbps"`
	Recommended      bool    `json:"recommended"`
	Error            string  `json:"error,omitempty"`
}

// SpeedtestV1Report is returned by RunProtocolQuickSpeedtest and merged incrementally into hosts.probe_json.speedtest.
type SpeedtestV1Report struct {
	HostID            string                    `json:"hostId"`
	PhysicalNicName   string                    `json:"physicalNicName,omitempty"`
	PhysicalLocalIP   string                    `json:"physicalLocalIp,omitempty"`
	TunBypassVerified bool                      `json:"tunBypassVerified"`
	RunnerMode        string                    `json:"runnerMode"` // sing-box-isolated | tcp-direct-fallback | mock
	Results           []SpeedtestProtocolResult `json:"results"`
	Protocols         []SpeedtestProtocolResult `json:"protocols"`
	RecommendedProto  string                    `json:"recommendedProto,omitempty"`
	Degraded          bool                      `json:"degraded"`
	Note              string                    `json:"note,omitempty"`
	Summary           string                    `json:"summary"`
	TestedAt          string                    `json:"testedAt"`
	ProbedAt          string                    `json:"probedAt"`
	Error             string                    `json:"error,omitempty"`
}

// SpeedtestRunnerFunc allows deterministic unit tests without requiring a local sing-box binary or public internet.
type SpeedtestRunnerFunc func(ctx context.Context, nicName string, localIP net.IP, target SpeedtestProtocolTarget, probeURL string, maxBytes int64, streams int) SpeedtestProtocolResult

var (
	speedtestRunnerMu sync.RWMutex
	speedtestRunnerFn SpeedtestRunnerFunc
)

// SetSpeedtestRunnerForTest injects a deterministic mock runner for unit tests. Pass nil to restore production behavior.
func SetSpeedtestRunnerForTest(fn SpeedtestRunnerFunc) {
	speedtestRunnerMu.Lock()
	speedtestRunnerFn = fn
	speedtestRunnerMu.Unlock()
}

// RunProtocolQuickSpeedtest runs Step ⑤: binds explicitly to a local physical NIC (bypassing OS TUN),
// executes 1 lightweight pass per deployed protocol (VLESS / AnyTLS) via a temporary isolated sing-box sandbox
// (gracefully falling back to physical-NIC direct TCP handshake timing if local sing-box is absent),
// and produces structured metrics with NIC path self-proof!
func RunProtocolQuickSpeedtest(ctx context.Context, req SpeedtestV1Request) (SpeedtestV1Report, error) {
	now := time.Now().UTC().Format(time.RFC3339)
	report := SpeedtestV1Report{
		HostID:   strings.TrimSpace(req.HostID),
		Results:  make([]SpeedtestProtocolResult, 0, len(req.Protocols)),
		ProbedAt: now,
	}
	if len(req.Protocols) == 0 {
		report.Error = "no protocol targets supplied for speedtest"
		return report, fmt.Errorf("%s", report.Error)
	}

	probeURL := strings.TrimSpace(req.ProbeURL)
	if probeURL == "" {
		probeURL = defaultSpeedtestV1URL
	}
	if _, verr := validateProbeURL(probeURL); verr != nil {
		report.Error = verr.Error()
		return report, verr
	}
	if u, perr := url.Parse(probeURL); perr == nil {
		if ip := net.ParseIP(strings.Trim(u.Hostname(), "[]")); ip != nil {
			if !(allowLoopbackCFSMForTest.Load() && ip.IsLoopback()) && netsec.IsDisallowedIP(ip) {
				report.Error = fmt.Sprintf("SSRF guard blocked speedtest probeUrl IP %s", ip.String())
				return report, fmt.Errorf("%s", report.Error)
			}
		}
	}

	maxMB := req.MaxSingleMB
	if maxMB <= 0 || maxMB > 32 {
		maxMB = defaultSpeedtestV1MaxSingle
	}
	maxBytes := int64(maxMB) * 1024 * 1024
	streams := req.ConcurrentStreams
	if streams <= 0 || streams > 6 {
		streams = defaultSpeedtestV1Streams
	}
	timeoutSec := req.TimeoutSec
	if timeoutSec <= 0 || timeoutSec > 90 {
		timeoutSec = defaultSpeedtestV1TimeoutSec
	}

	runCtx, cancel := context.WithTimeout(ctx, time.Duration(timeoutSec)*time.Second)
	defer cancel()

	// Resolve local physical NIC (non-TUN) for explicit OS TUN bypass & self-proof
	firstTargetHost := CanonicalizeHost(req.Protocols[0].Host)
	nicName, localIP, nicErr := ssh.ResolvePhysicalNICIP(req.PreferredNIC, firstTargetHost)
	if nicErr == nil && localIP != nil {
		report.PhysicalNicName = nicName
		report.PhysicalLocalIP = localIP.String()
		report.TunBypassVerified = true
	} else {
		report.Error = fmt.Sprintf("physical NIC bind unavailable: %v", nicErr)
	}

	speedtestRunnerMu.RLock()
	customRunner := speedtestRunnerFn
	speedtestRunnerMu.RUnlock()

	singBoxBin := ""
	if customRunner != nil {
		report.RunnerMode = "mock"
	} else if bin := findLocalSingBoxBinary(); bin != "" {
		singBoxBin = bin
		report.RunnerMode = "sing-box-isolated"
	} else {
		report.RunnerMode = "tcp-direct-fallback"
	}

	bestProto := ""
	bestScore := -1.0
	for _, tgt := range req.Protocols {
		tgt.Protocol = strings.ToLower(strings.TrimSpace(tgt.Protocol))
		if tgt.Protocol == "" {
			tgt.Protocol = "vless"
		}
		tgt.Host = CanonicalizeHost(tgt.Host)

		var res SpeedtestProtocolResult
		switch {
		case customRunner != nil:
			res = customRunner(runCtx, nicName, localIP, tgt, probeURL, maxBytes, streams)
		case singBoxBin != "" && canBuildSingBoxOutbound(tgt):
			res = runIsolatedSingBoxPass(runCtx, singBoxBin, nicName, localIP, tgt, probeURL, maxBytes, streams)
		default:
			res = runDirectTCPFallbackPass(runCtx, localIP, tgt)
		}

		if res.Protocol == "" {
			res.Protocol = tgt.Protocol
		}
		if res.Host == "" {
			res.Host = tgt.Host
		}
		if res.Port == 0 {
			res.Port = tgt.Port
		}

		if res.Reachable {
			// Favor VLESS Vision slightly on tie to prevent evening single-stream jitter
			score := res.ConcurrentMbps + res.SingleStreamMbps*0.5
			if score == 0 && res.TTFBMs > 0 {
				score = 1000.0 / float64(res.TTFBMs)
			}
			if res.Protocol == "vless" {
				score += 0.5
			}
			if score > bestScore {
				bestScore = score
				bestProto = res.Protocol
			}
		}
		if res.SingleMbps == 0 && res.SingleStreamMbps > 0 {
			res.SingleMbps = res.SingleStreamMbps
		} else if res.SingleStreamMbps == 0 && res.SingleMbps > 0 {
			res.SingleStreamMbps = res.SingleMbps
		}
		if res.MultiMbps == 0 && res.ConcurrentMbps > 0 {
			res.MultiMbps = res.ConcurrentMbps
		} else if res.ConcurrentMbps == 0 && res.MultiMbps > 0 {
			res.ConcurrentMbps = res.MultiMbps
		}
		report.Results = append(report.Results, res)
	}

	if bestProto != "" {
		report.RecommendedProto = bestProto
		for i := range report.Results {
			if report.Results[i].Protocol == bestProto && report.Results[i].Reachable {
				report.Results[i].Recommended = true
				break
			}
		}
	}

	report.Protocols = append([]SpeedtestProtocolResult(nil), report.Results...)
	report.TestedAt = now
	report.Degraded = report.RunnerMode == "tcp-direct-fallback" || !report.TunBypassVerified
	if report.RunnerMode == "tcp-direct-fallback" {
		report.Note = "local sing-box binary not found; fell back to physical-NIC direct TCP timing"
	}
	report.Summary = buildSpeedtestV1Summary(report)
	return report, nil
}

func findLocalSingBoxBinary() string {
	if custom := strings.TrimSpace(os.Getenv("ROUTEHELM_SINGBOX_BIN")); custom != "" {
		if st, err := os.Stat(custom); err == nil && !st.IsDir() {
			return custom
		}
	}
	if p, err := exec.LookPath("sing-box"); err == nil && p != "" {
		return p
	}
	return ""
}

func canBuildSingBoxOutbound(t SpeedtestProtocolTarget) bool {
	if t.Host == "" || t.Port <= 0 || t.RealityPublicKey == "" || t.RealityShortID == "" {
		return false
	}
	if t.Protocol == "vless" {
		return strings.TrimSpace(t.UUID) != ""
	}
	if t.Protocol == "anytls" {
		return strings.TrimSpace(t.Password) != ""
	}
	return false
}

func runIsolatedSingBoxPass(
	ctx context.Context,
	binPath string,
	nicName string,
	localIP net.IP,
	tgt SpeedtestProtocolTarget,
	probeURL string,
	maxBytes int64,
	streams int,
) SpeedtestProtocolResult {
	res := SpeedtestProtocolResult{
		Protocol: tgt.Protocol,
		Host:     tgt.Host,
		Port:     tgt.Port,
		TTFBMs:   -1,
	}

	// Reserve an ephemeral localhost port for isolated SOCKS5 inbound
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		res.Error = fmt.Sprintf("allocate ephemeral socks port: %v", err)
		return res
	}
	socksPort := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()

	sni := strings.TrimSpace(tgt.ServerName)
	if sni == "" {
		sni = DefaultRealityServer
	}
	outbound := map[string]any{
		"type":        tgt.Protocol,
		"tag":         "probe-out",
		"server":      tgt.Host,
		"server_port": tgt.Port,
		"tls": map[string]any{
			"enabled":     true,
			"server_name": sni,
			"utls":        map[string]any{"enabled": true, "fingerprint": "chrome"},
			"reality": map[string]any{
				"enabled":    true,
				"public_key": tgt.RealityPublicKey,
				"short_id":   tgt.RealityShortID,
			},
		},
	}
	if tgt.Protocol == "vless" {
		outbound["uuid"] = tgt.UUID
		outbound["flow"] = "xtls-rprx-vision"
	} else {
		outbound["password"] = tgt.Password
	}
	// Explicitly bind outbound to physical NIC / local physical IP to bypass OS TUN!
	if localIP != nil {
		if localIP.To4() != nil {
			outbound["inet4_bind_address"] = localIP.To4().String()
		} else {
			outbound["inet6_bind_address"] = localIP.String()
		}
	}
	if nicName != "" {
		outbound["bind_interface"] = nicName
	}

	sbCfg := map[string]any{
		"log": map[string]any{"level": "error"},
		"inbounds": []map[string]any{
			{
				"type":        "socks",
				"tag":         "socks-in",
				"listen":      "127.0.0.1",
				"listen_port": socksPort,
			},
		},
		"outbounds": []map[string]any{outbound},
	}

	tmpFile, err := os.CreateTemp("", "rh-speedtest-sb-*.json")
	if err != nil {
		res.Error = fmt.Sprintf("create temp sing-box config: %v", err)
		return res
	}
	tmpPath := tmpFile.Name()
	defer func() { _ = os.Remove(tmpPath) }()
	_ = os.Chmod(tmpPath, 0o600)
	cfgBytes, _ := json.Marshal(sbCfg)
	if _, err := tmpFile.Write(cfgBytes); err != nil {
		_ = tmpFile.Close()
		res.Error = fmt.Sprintf("write temp sing-box config: %v", err)
		return res
	}
	_ = tmpFile.Close()

	procCtx, procCancel := context.WithCancel(ctx)
	defer procCancel()
	cmd := exec.CommandContext(procCtx, binPath, "run", "-c", tmpPath)
	if err := cmd.Start(); err != nil {
		res.Error = fmt.Sprintf("start isolated sing-box: %v", err)
		return res
	}
	defer func() {
		procCancel()
		if cmd.Process != nil {
			_ = cmd.Process.Kill()
		}
		_ = cmd.Wait()
	}()

	// Wait up to 2.5s for ephemeral SOCKS5 listener
	socksAddr := fmt.Sprintf("127.0.0.1:%d", socksPort)
	ready := false
	deadline := time.Now().Add(2500 * time.Millisecond)
	for time.Now().Before(deadline) {
		if c, derr := net.DialTimeout("tcp", socksAddr, 120*time.Millisecond); derr == nil {
			_ = c.Close()
			ready = true
			break
		}
		time.Sleep(80 * time.Millisecond)
	}
	if !ready {
		res.Error = "isolated sing-box socks inbound failed to start"
		return res
	}

	proxyURL, _ := url.Parse("socks5://" + socksAddr)
	tr := &http.Transport{
		Proxy:                 http.ProxyURL(proxyURL),
		DisableKeepAlives:     true,
		ResponseHeaderTimeout: 8 * time.Second,
	}
	defer tr.CloseIdleConnections()
	client := &http.Client{Transport: tr, Timeout: 12 * time.Second}

	// Single-stream bounded pass (TTFB + throughput)
	t0 := time.Now()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, probeURL, nil)
	if err != nil {
		res.Error = err.Error()
		return res
	}
	resp, err := client.Do(req)
	if err != nil {
		res.Error = err.Error()
		return res
	}
	ttfb := int(time.Since(t0).Milliseconds())
	if ttfb < 1 {
		ttfb = 1
	}
	nBytes, readErr := io.Copy(io.Discard, io.LimitReader(resp.Body, maxBytes))
	_ = resp.Body.Close()
	elapsed := time.Since(t0).Seconds()
	if readErr != nil && nBytes == 0 {
		res.Error = readErr.Error()
		return res
	}
	res.Reachable = true
	res.TTFBMs = ttfb
	if elapsed > 0 && nBytes > 0 {
		res.SingleStreamMbps = round1(float64(nBytes*8) / elapsed / 1_000_000.0)
	}

	// Lightweight concurrent pass (bounded per-stream slice)
	perStreamCap := maxBytes / int64(streams)
	if perStreamCap < 256*1024 {
		perStreamCap = 256 * 1024
	}
	cStart := time.Now()
	var wg sync.WaitGroup
	var mu sync.Mutex
	var totalBytes int64
	for i := 0; i < streams; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			creq, cerr := http.NewRequestWithContext(ctx, http.MethodGet, probeURL, nil)
			if cerr != nil {
				return
			}
			cresp, cerr := client.Do(creq)
			if cerr != nil {
				return
			}
			bn, _ := io.Copy(io.Discard, io.LimitReader(cresp.Body, perStreamCap))
			_ = cresp.Body.Close()
			mu.Lock()
			totalBytes += bn
			mu.Unlock()
		}()
	}
	wg.Wait()
	cElapsed := time.Since(cStart).Seconds()
	if cElapsed > 0 && totalBytes > 0 {
		res.ConcurrentMbps = round1(float64(totalBytes*8) / cElapsed / 1_000_000.0)
	}
	return res
}

func runDirectTCPFallbackPass(ctx context.Context, localIP net.IP, tgt SpeedtestProtocolTarget) SpeedtestProtocolResult {
	res := SpeedtestProtocolResult{
		Protocol: tgt.Protocol,
		Host:     tgt.Host,
		Port:     tgt.Port,
		TTFBMs:   -1,
	}
	if tgt.Host == "" || tgt.Port <= 0 {
		res.Error = "invalid protocol target host/port"
		return res
	}
	addr := net.JoinHostPort(tgt.Host, fmt.Sprintf("%d", tgt.Port))
	dialer := &net.Dialer{Timeout: 4 * time.Second}
	network := "tcp"
	if localIP != nil {
		// Only bind non-loopback localIP when dialing non-loopback targets
		tip := net.ParseIP(strings.Trim(tgt.Host, "[]"))
		if tip == nil || !tip.IsLoopback() {
			dialer.LocalAddr = &net.TCPAddr{IP: localIP}
			if localIP.To4() != nil {
				network = "tcp4"
			} else {
				network = "tcp6"
			}
		}
	}
	start := time.Now()
	conn, err := dialer.DialContext(ctx, network, addr)
	if err != nil {
		res.Error = err.Error()
		return res
	}
	_ = conn.Close()
	ms := int(time.Since(start).Milliseconds())
	if ms < 1 {
		ms = 1
	}
	res.Reachable = true
	res.TTFBMs = ms
	return res
}

func round1(v float64) float64 {
	return math.Round(v*10) / 10
}

func buildSpeedtestV1Summary(rep SpeedtestV1Report) string {
	nicTag := "direct"
	if rep.PhysicalNicName != "" {
		nicTag = fmt.Sprintf("%s/%s", rep.PhysicalNicName, rep.PhysicalLocalIP)
	}
	parts := make([]string, 0, len(rep.Results))
	for _, r := range rep.Results {
		if !r.Reachable {
			parts = append(parts, fmt.Sprintf("%s=unreachable", strings.ToUpper(r.Protocol)))
			continue
		}
		if r.ConcurrentMbps > 0 {
			parts = append(parts, fmt.Sprintf("%s=%dms/%.1fMbps", strings.ToUpper(r.Protocol), r.TTFBMs, r.ConcurrentMbps))
		} else {
			parts = append(parts, fmt.Sprintf("%s=%dms", strings.ToUpper(r.Protocol), r.TTFBMs))
		}
	}
	return fmt.Sprintf("[%s | %s] %s", rep.RunnerMode, nicTag, strings.Join(parts, ", "))
}

// SpeedtestRowsForArtifact converts SpeedtestV1Report into workflow metrics_table rows.
func SpeedtestRowsForArtifact(rep SpeedtestV1Report) []map[string]any {
	rows := make([]map[string]any, 0, len(rep.Results))
	for _, r := range rep.Results {
		rows = append(rows, map[string]any{
			"protocol":         strings.ToUpper(r.Protocol),
			"port":             r.Port,
			"reachable":        r.Reachable,
			"ttfbMs":           r.TTFBMs,
			"singleStreamMbps": r.SingleStreamMbps,
			"concurrentMbps":   r.ConcurrentMbps,
			"physicalNic":      rep.PhysicalNicName,
			"recommended":      r.Recommended,
			"error":            r.Error,
		})
	}
	return rows
}
