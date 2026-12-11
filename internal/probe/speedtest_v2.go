package probe

import (
	"bytes"
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"math"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"routehelm/internal/ssh"
	"routehelm/internal/vault"
)

const (
	SpeedtestModeSingle = "single"
	SpeedtestModeMulti  = "multi"

	SpeedtestTargetCloudflare = "cloudflare"
	SpeedtestTargetCacheFly   = "cachefly"
	SpeedtestTargetCustom     = "custom"
)

// SpeedtestTargetEndpoints defines ping, download, and upload probe URLs for a target group.
type SpeedtestTargetEndpoints struct {
	Group       string
	PingURL     string
	DownloadURL func(chunkBytes int64) string
	UploadURL   string
}

// ResolveSpeedtestEndpoints returns validated HTTP(S) probe endpoints for cloudflare, cachefly, or custom URL.
func ResolveSpeedtestEndpoints(group, customURL string) (SpeedtestTargetEndpoints, error) {
	g := strings.ToLower(strings.TrimSpace(group))
	if g == "" {
		g = SpeedtestTargetCloudflare
	}
	switch g {
	case SpeedtestTargetCloudflare:
		return SpeedtestTargetEndpoints{
			Group:   SpeedtestTargetCloudflare,
			PingURL: "https://speed.cloudflare.com/__down?bytes=0",
			DownloadURL: func(chunkBytes int64) string {
				if chunkBytes <= 0 {
					chunkBytes = 16 * 1024 * 1024
				}
				return fmt.Sprintf("https://speed.cloudflare.com/__down?bytes=%d", chunkBytes)
			},
			UploadURL: "https://speed.cloudflare.com/__up",
		}, nil
	case SpeedtestTargetCacheFly:
		return SpeedtestTargetEndpoints{
			Group:   SpeedtestTargetCacheFly,
			PingURL: "https://cachefly.cachefly.net/100kb.test",
			DownloadURL: func(chunkBytes int64) string {
				if chunkBytes <= 10*1024*1024 {
					return "https://cachefly.cachefly.net/10mb.test"
				}
				return "https://cachefly.cachefly.net/100mb.test"
			},
			UploadURL: "https://speed.cloudflare.com/__up",
		}, nil
	case SpeedtestTargetCustom:
		validURL, err := validateProbeURL(customURL)
		if err != nil {
			return SpeedtestTargetEndpoints{}, fmt.Errorf("invalid custom speedtest URL: %w", err)
		}
		return SpeedtestTargetEndpoints{
			Group:   SpeedtestTargetCustom,
			PingURL: validURL,
			DownloadURL: func(_ int64) string {
				return validURL
			},
			UploadURL: validURL,
		}, nil
	default:
		return SpeedtestTargetEndpoints{}, fmt.Errorf("unsupported speedtest targetGroup %q", group)
	}
}

// SpeedtestEngineTimings parameterizes clock intervals (production defaults match SukkaW/speed.skk.moe 1:1;
// unit tests can scale intervals down for sub-second deterministic verification).
type SpeedtestEngineTimings struct {
	PingCount           int
	PingCadence         time.Duration
	PingTimeout         time.Duration
	SampleInterval      time.Duration
	WarmupSamples       int
	ReportWindowSamples int
	StableWindowSamples int
	StableHoldSamples   int
	StableBandRatio     float64
	MinBandwidthSamples int
	MaxBandwidthSamples int
	LoadedPingCadence   time.Duration
	MaxLoadedPings      int
}

// DefaultSpeedtestTimings returns the exact 1:1 SukkaW/speed.skk.moe timing parameters.
func DefaultSpeedtestTimings() SpeedtestEngineTimings {
	return SpeedtestEngineTimings{
		PingCount:           40,
		PingCadence:         50 * time.Millisecond,
		PingTimeout:         1500 * time.Millisecond,
		SampleInterval:      100 * time.Millisecond,
		WarmupSamples:       15,  // 1.5s TCP/QUIC slow-start warmup discarded
		ReportWindowSamples: 50,  // trailing 5.0s window
		StableWindowSamples: 30,  // trailing 3.0s symmetric trimmed estimate
		StableHoldSamples:   20,  // 2.0s consecutive < ±4% hold
		StableBandRatio:     0.04,
		MinBandwidthSamples: 70,  // 7.0s minimum run
		MaxBandwidthSamples: 150, // 15.0s maximum run
		LoadedPingCadence:   200 * time.Millisecond,
		MaxLoadedPings:      40,
	}
}

// SpeedtestV2Progress carries live streaming metrics emitted during a speedtest run.
type SpeedtestV2Progress struct {
	JobID             string    `json:"jobId"`
	ToolCallID        string    `json:"toolCallId,omitempty"`
	NodeID            string    `json:"nodeId"`
	NodeName          string    `json:"nodeName"`
	HostID            string    `json:"hostId,omitempty"`
	Protocol          string    `json:"protocol"`
	ChainSummary      string    `json:"chainSummary,omitempty"`
	TriggerSource     string    `json:"triggerSource"`
	Mode              string    `json:"mode"`
	TargetGroup       string    `json:"targetGroup"`
	UploadEnabled     bool      `json:"uploadEnabled"`
	Phase             string    `json:"phase"` // starting | ping | download | upload | done | error | cancelled
	ProgressPct       int       `json:"progressPct"`
	PhysicalNIC       string    `json:"physicalNic,omitempty"`
	PhysicalIP        string    `json:"physicalIp,omitempty"`
	IdleRTTMs         float64   `json:"idleRttMs"`
	JitterMs          float64   `json:"jitterMs"`
	LossPct           float64   `json:"lossPct"`
	ColdTTFBMs        int       `json:"coldTtfbMs"`
	WarmTTFBMs        int       `json:"warmTtfbMs"`
	SustainedDownMbps float64   `json:"sustainedDownMbps"`
	LoadedDownRTTMs   float64   `json:"loadedDownRttMs"`
	SustainedUpMbps   float64   `json:"sustainedUpMbps"`
	LoadedUpRTTMs     float64   `json:"loadedUpRttMs"`
	BytesUsed         int64     `json:"bytesUsed"`
	DurationMs        int64     `json:"durationMs"`
	Pings             []float64 `json:"pings,omitempty"`
	DownTrend         []float64 `json:"downTrend,omitempty"`
	UpTrend           []float64 `json:"upTrend,omitempty"`
	EarlyStopped      bool      `json:"earlyStopped,omitempty"`
	Error             string    `json:"error,omitempty"`
}

// SpeedtestV2Result holds the final speed.skk.moe 1:1 result for one ProxyNode run.
type SpeedtestV2Result struct {
	Reachable         bool      `json:"reachable"`
	PhysicalNIC       string    `json:"physicalNic,omitempty"`
	PhysicalIP        string    `json:"physicalIp,omitempty"`
	TunBypassVerified bool      `json:"tunBypassVerified"`
	Mode              string    `json:"mode"`
	TargetGroup       string    `json:"targetGroup"`
	UploadEnabled     bool      `json:"uploadEnabled"`
	IdleRTTMs         float64   `json:"idleRttMs"`
	JitterMs          float64   `json:"jitterMs"`
	LossPct           float64   `json:"lossPct"`
	ColdTTFBMs        int       `json:"coldTtfbMs"`
	WarmTTFBMs        int       `json:"warmTtfbMs"`
	SustainedDownMbps float64   `json:"sustainedDownMbps"`
	LoadedDownRTTMs   float64   `json:"loadedDownRttMs"`
	SustainedUpMbps   float64   `json:"sustainedUpMbps"`
	LoadedUpRTTMs     float64   `json:"loadedUpRttMs"`
	BytesUsed         int64     `json:"bytesUsed"`
	DurationMs        int64     `json:"durationMs"`
	Pings             []float64 `json:"pings"`
	DownTrend         []float64 `json:"downTrend"`
	UpTrend           []float64 `json:"upTrend"`
	EarlyStopped      bool      `json:"earlyStopped"`
	Error             string    `json:"error,omitempty"`
}

// SpeedtestV2Request configures one isolated sing-box node speedtest execution.
type SpeedtestV2Request struct {
	JobID             string
	ToolCallID        string
	NodeID            string
	NodeName          string
	HostID            string
	Protocol          string
	EntryServer       string
	ChainSummary      string
	TriggerSource     string
	Mode              string // default "single"
	TargetGroup       string // default "cloudflare"
	CustomProbeURL    string
	UploadEnabled     bool // default false
	DataDir           string
	CustomSingBoxPath string
	PreferredNIC      string
	ExtraSecrets      []string
	// CompileConfig receives the allocated localhost socksPort plus resolved physical NIC & localIP,
	// returning the in-memory sing-box config JSON (zeroed immediately after staging).
	CompileConfig func(ctx context.Context, socksPort int, nicName string, localIP net.IP) ([]byte, []string, error)
	OnProgress    func(ev SpeedtestV2Progress)
	Timings       *SpeedtestEngineTimings
}

// SpeedtestV2RunnerFunc allows deterministic unit tests of the coordinator, Flow step, and Agent tools.
type SpeedtestV2RunnerFunc func(ctx context.Context, req SpeedtestV2Request) (SpeedtestV2Result, error)

var (
	speedtestV2RunnerMu sync.RWMutex
	speedtestV2RunnerFn SpeedtestV2RunnerFunc
)

// SetSpeedtestV2RunnerForTest injects a mock v2 speedtest runner for unit tests. Pass nil to restore production behavior.
func SetSpeedtestV2RunnerForTest(fn SpeedtestV2RunnerFunc) {
	speedtestV2RunnerMu.Lock()
	speedtestV2RunnerFn = fn
	speedtestV2RunnerMu.Unlock()
}

// HasSpeedtestV2RunnerForTest reports whether a mock v2 speedtest runner is installed.
func HasSpeedtestV2RunnerForTest() bool {
	speedtestV2RunnerMu.RLock()
	ok := speedtestV2RunnerFn != nil
	speedtestV2RunnerMu.RUnlock()
	return ok
}

// ============================================================
// 1:1 SukkaW/speed.skk.moe Statistical Functions
// ============================================================

// CalcMedian returns the statistical median of non-negative samples (0 if empty).
func CalcMedian(samples []float64) float64 {
	valid := make([]float64, 0, len(samples))
	for _, s := range samples {
		if s >= 0 && !math.IsNaN(s) && !math.IsInf(s, 0) {
			valid = append(valid, s)
		}
	}
	n := len(valid)
	if n == 0 {
		return 0
	}
	sort.Float64s(valid)
	mid := n / 2
	if n%2 == 1 {
		return valid[mid]
	}
	return (valid[mid-1] + valid[mid]) / 2.0
}

// CalcMeanAbsDelta returns the mean consecutive absolute difference: 1/(N-1) * sum(|p[i] - p[i-1]|).
func CalcMeanAbsDelta(samples []float64) float64 {
	valid := make([]float64, 0, len(samples))
	for _, s := range samples {
		if s >= 0 && !math.IsNaN(s) && !math.IsInf(s, 0) {
			valid = append(valid, s)
		}
	}
	if len(valid) < 2 {
		return 0
	}
	var sum float64
	for i := 1; i < len(valid); i++ {
		sum += math.Abs(valid[i] - valid[i-1])
	}
	return sum / float64(len(valid)-1)
}

// CalcTrimmedMean sorts samples ascending, drops floor(N*dropLowPct) lowest and floor(N*dropHighPct) highest values,
// and averages the remaining middle body.
func CalcTrimmedMean(samples []float64, dropLowPct, dropHighPct float64) float64 {
	valid := make([]float64, 0, len(samples))
	for _, s := range samples {
		if s >= 0 && !math.IsNaN(s) && !math.IsInf(s, 0) {
			valid = append(valid, s)
		}
	}
	n := len(valid)
	if n == 0 {
		return 0
	}
	sort.Float64s(valid)
	low := int(math.Floor(float64(n) * dropLowPct))
	high := n - int(math.Floor(float64(n)*dropHighPct))
	if low < 0 {
		low = 0
	}
	if high > n {
		high = n
	}
	if low >= high {
		return CalcMedian(valid)
	}
	var sum float64
	for i := low; i < high; i++ {
		sum += valid[i]
	}
	return sum / float64(high-low)
}

// CalcSustainedThroughputMbps implements speed.skk.moe's sustained bandwidth formula:
// 1. Discard the first warmupSamples (15 samples = 1.5s) slow-start burst/ramp;
// 2. Take up to trailing reportWindowSamples (50 samples = 5.0s);
// 3. Apply asymmetric trimmed mean dropping slowest 20% and fastest 10%.
func CalcSustainedThroughputMbps(allSamples []float64, warmupSamples, reportWindowSamples int) float64 {
	if len(allSamples) == 0 {
		return 0
	}
	var postWarmup []float64
	if len(allSamples) > warmupSamples {
		postWarmup = allSamples[warmupSamples:]
	} else {
		// While still in warmup (< 1.5s), provide a provisional live gauge without polluting final result.
		postWarmup = allSamples
	}
	if reportWindowSamples > 0 && len(postWarmup) > reportWindowSamples {
		postWarmup = postWarmup[len(postWarmup)-reportWindowSamples:]
	}
	return CalcTrimmedMean(postWarmup, 0.20, 0.10)
}

// ShouldEarlyStopBandwidth checks speed.skk.moe's adaptive early-stop criterion:
// - Total samples >= minSamples (70 = 7.0s)
// - Trailing holdSamples (20 = 2.0s) consecutive 3s symmetric-trimmed (10%/10%) estimates stay within ±bandRatio (±4%).
func ShouldEarlyStopBandwidth(totalSamples int, sym3sHistory []float64, minSamples, holdSamples int, bandRatio float64) bool {
	if totalSamples < minSamples || holdSamples <= 1 || len(sym3sHistory) < holdSamples {
		return false
	}
	recent := sym3sHistory[len(sym3sHistory)-holdSamples:]
	latest := recent[len(recent)-1]
	if latest <= 0 {
		return false
	}
	for _, v := range recent {
		if v <= 0 {
			return false
		}
		if math.Abs(v-latest)/latest > bandRatio {
			return false
		}
	}
	return true
}

// ============================================================
// Isolated sing-box Execution & SOCKS5 Engine
// ============================================================

// RunIsolatedNodeSpeedtestV2 boots a physical-NIC-bound isolated sing-box process for a ProxyNode
// and runs the 1:1 speed.skk.moe latency, jitter, sustained throughput, and bufferbloat benchmark.
func RunIsolatedNodeSpeedtestV2(ctx context.Context, v *vault.Vault, req SpeedtestV2Request) (SpeedtestV2Result, error) {
	mode := strings.ToLower(strings.TrimSpace(req.Mode))
	if mode != SpeedtestModeMulti {
		mode = SpeedtestModeSingle
	}
	req.Mode = mode
	if strings.TrimSpace(req.TargetGroup) == "" {
		req.TargetGroup = SpeedtestTargetCloudflare
	}

	speedtestV2RunnerMu.RLock()
	mockFn := speedtestV2RunnerFn
	speedtestV2RunnerMu.RUnlock()
	if mockFn != nil {
		return mockFn(ctx, req)
	}

	endpoints, err := ResolveSpeedtestEndpoints(req.TargetGroup, req.CustomProbeURL)
	if err != nil {
		return SpeedtestV2Result{Mode: mode, TargetGroup: req.TargetGroup, UploadEnabled: req.UploadEnabled, Error: err.Error()}, err
	}

	singBoxBin, _ := ResolveSingBoxBinary(req.DataDir, req.CustomSingBoxPath)
	if singBoxBin == "" {
		expected := ManagedSingBoxPath(req.DataDir)
		msg := fmt.Sprintf("%s: expected at %s", ErrManagedSingBoxMissing.Error(), expected)
		return SpeedtestV2Result{Mode: mode, TargetGroup: endpoints.Group, UploadEnabled: req.UploadEnabled, Error: msg},
			fmt.Errorf("%w: expected at %s", ErrManagedSingBoxMissing, expected)
	}

	var out SpeedtestV2Result
	out.Mode = mode
	out.TargetGroup = endpoints.Group
	out.UploadEnabled = req.UploadEnabled

	entryHost := CanonicalizeHost(req.EntryServer)
	nicName, localIP, nicErr := ssh.ResolvePhysicalNICIP(req.PreferredNIC, entryHost)
	if nicErr == nil && localIP != nil {
		out.PhysicalNIC = nicName
		out.PhysicalIP = localIP.String()
		out.TunBypassVerified = true
	}

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		out.Error = fmt.Sprintf("allocate ephemeral socks port: %v", err)
		return out, err
	}
	socksPort := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()

	if req.CompileConfig == nil {
		out.Error = "missing isolated sing-box config compiler"
		return out, errors.New(out.Error)
	}
	cfgBytes, extraSecrets, cerr := req.CompileConfig(ctx, socksPort, nicName, localIP)
	allSecrets := append([]string(nil), req.ExtraSecrets...)
	allSecrets = append(allSecrets, extraSecrets...)
	defer func() {
		clear(cfgBytes)
		for i := range allSecrets {
			allSecrets[i] = ""
		}
	}()
	if cerr != nil {
		out.Error = scrubWithVaultAndSecrets(v, cerr.Error(), allSecrets)
		return out, errors.New(out.Error)
	}

	tmpFile, err := os.CreateTemp("", "rh-speedtest-v2-*.json")
	if err != nil {
		out.Error = fmt.Sprintf("create temp sing-box config: %v", err)
		return out, err
	}
	tmpPath := tmpFile.Name()
	defer func() { _ = os.Remove(tmpPath) }()
	_ = os.Chmod(tmpPath, 0o600)
	if _, err := tmpFile.Write(cfgBytes); err != nil {
		_ = tmpFile.Close()
		out.Error = fmt.Sprintf("write temp sing-box config: %v", err)
		return out, err
	}
	_ = tmpFile.Close()
	clear(cfgBytes)

	procCtx, procCancel := context.WithCancel(ctx)
	defer procCancel()
	cmd := exec.CommandContext(procCtx, singBoxBin, "run", "-c", tmpPath)
	cmd.WaitDelay = 3 * time.Second
	applyHideWindow(cmd)
	var stderrBuf lockedBuffer
	cmd.Stderr = &stderrBuf
	if err := cmd.Start(); err != nil {
		out.Error = scrubWithVaultAndSecrets(v, fmt.Sprintf("start isolated sing-box: %v", err), allSecrets)
		return out, errors.New(out.Error)
	}
	procDone := make(chan error, 1)
	go func() {
		procDone <- cmd.Wait()
	}()
	defer func() {
		procCancel()
		if cmd.Process != nil {
			_ = cmd.Process.Kill()
		}
		select {
		case <-procDone:
		case <-time.After(1500 * time.Millisecond):
		}
	}()

	socksAddr := fmt.Sprintf("127.0.0.1:%d", socksPort)
	ready := false
	// Allow up to 8.5s on cold start (Windows Defender / SmartScreen first-run scan can take 3.5-5s),
	// while failing immediately (<50ms) if sing-box exits early due to config error.
	deadline := time.Now().Add(8500 * time.Millisecond)
	for time.Now().Before(deadline) {
		if ctx.Err() != nil {
			out.Error = ctx.Err().Error()
			return out, ctx.Err()
		}
		select {
		case perr := <-procDone:
			detail := strings.TrimSpace(stderrBuf.String())
			if len(detail) > 240 {
				detail = detail[:240]
			}
			msg := fmt.Sprintf("isolated sing-box exited early (%v)", perr)
			if detail != "" {
				msg += ": " + detail
			}
			out.Error = scrubWithVaultAndSecrets(v, msg, allSecrets)
			return out, errors.New(out.Error)
		default:
		}
		if c, derr := net.DialTimeout("tcp", socksAddr, 120*time.Millisecond); derr == nil {
			_ = c.Close()
			ready = true
			break
		}
		time.Sleep(70 * time.Millisecond)
	}
	if !ready {
		detail := strings.TrimSpace(stderrBuf.String())
		if len(detail) > 240 {
			detail = detail[:240]
		}
		msg := "isolated sing-box socks listener failed to start"
		if detail != "" {
			msg += ": " + detail
		}
		out.Error = scrubWithVaultAndSecrets(v, msg, allSecrets)
		return out, errors.New(out.Error)
	}

	proxyURL, _ := url.Parse("socks5://" + socksAddr)
	engineRes, runErr := RunSpeedtestHTTPBenchmark(ctx, proxyURL, endpoints, req, out.PhysicalNIC, out.PhysicalIP)
	engineRes.PhysicalNIC = out.PhysicalNIC
	engineRes.PhysicalIP = out.PhysicalIP
	engineRes.TunBypassVerified = out.TunBypassVerified
	if engineRes.Error != "" {
		engineRes.Error = scrubWithVaultAndSecrets(v, engineRes.Error, allSecrets)
	}
	if runErr != nil {
		return engineRes, errors.New(scrubWithVaultAndSecrets(v, runErr.Error(), allSecrets))
	}
	return engineRes, nil
}

func scrubWithVaultAndSecrets(v *vault.Vault, msg string, secrets []string) string {
	if msg == "" {
		return ""
	}
	out := msg
	if v != nil {
		out = v.ScrubText(out, secrets...)
	} else {
		for _, s := range secrets {
			if len(s) >= 4 {
				out = strings.ReplaceAll(out, s, "[REDACTED]")
			}
		}
	}
	return out
}

// RunSpeedtestHTTPBenchmark runs the pure HTTP/SOCKS5 speed.skk.moe 1:1 engine against proxyURL
// (if proxyURL is nil, dials directly — useful for fast deterministic unit tests against httptest.Server).
func RunSpeedtestHTTPBenchmark(
	ctx context.Context,
	proxyURL *url.URL,
	endpoints SpeedtestTargetEndpoints,
	req SpeedtestV2Request,
	physNIC, physIP string,
) (SpeedtestV2Result, error) {
	t0 := time.Now()
	timings := DefaultSpeedtestTimings()
	if req.Timings != nil {
		timings = *req.Timings
	}
	mode := strings.ToLower(strings.TrimSpace(req.Mode))
	if mode != SpeedtestModeMulti {
		mode = SpeedtestModeSingle
	}

	res := SpeedtestV2Result{
		Mode:          mode,
		TargetGroup:   endpoints.Group,
		UploadEnabled: req.UploadEnabled,
		PhysicalNIC:   physNIC,
		PhysicalIP:    physIP,
		Pings:         []float64{},
		DownTrend:     []float64{},
		UpTrend:       []float64{},
	}

	var totalBytes atomic.Int64

	emit := func(phase string, pct int, early bool, errMsg string) {
		if req.OnProgress == nil {
			return
		}
		req.OnProgress(SpeedtestV2Progress{
			JobID:             req.JobID,
			ToolCallID:        req.ToolCallID,
			NodeID:            req.NodeID,
			NodeName:          req.NodeName,
			HostID:            req.HostID,
			Protocol:          req.Protocol,
			ChainSummary:      req.ChainSummary,
			TriggerSource:     req.TriggerSource,
			Mode:              mode,
			TargetGroup:       endpoints.Group,
			UploadEnabled:     req.UploadEnabled,
			Phase:             phase,
			ProgressPct:       pct,
			PhysicalNIC:       physNIC,
			PhysicalIP:        physIP,
			IdleRTTMs:         res.IdleRTTMs,
			JitterMs:          res.JitterMs,
			LossPct:           res.LossPct,
			ColdTTFBMs:        res.ColdTTFBMs,
			WarmTTFBMs:        res.WarmTTFBMs,
			SustainedDownMbps: res.SustainedDownMbps,
			LoadedDownRTTMs:   res.LoadedDownRTTMs,
			SustainedUpMbps:   res.SustainedUpMbps,
			LoadedUpRTTMs:     res.LoadedUpRTTMs,
			BytesUsed:         totalBytes.Load(),
			DurationMs:        time.Since(t0).Milliseconds(),
			Pings:             append([]float64(nil), res.Pings...),
			DownTrend:         append([]float64(nil), res.DownTrend...),
			UpTrend:           append([]float64(nil), res.UpTrend...),
			EarlyStopped:      early,
			Error:             errMsg,
		})
	}

	makeTransport := func(maxConns int) *http.Transport {
		tr := &http.Transport{
			ForceAttemptHTTP2:     true,
			MaxIdleConns:          maxConns + 2,
			MaxIdleConnsPerHost:   maxConns,
			MaxConnsPerHost:       maxConns,
			ResponseHeaderTimeout: 10 * time.Second,
			IdleConnTimeout:       30 * time.Second,
		}
		if proxyURL != nil {
			tr.Proxy = http.ProxyURL(proxyURL)
		}
		return tr
	}

	// ------------------------------------------------------------
	// Phase 1: Warmup HEAD (discarded from stats) + 40x 50ms HEAD Pings
	// ------------------------------------------------------------
	pingTr := makeTransport(1)
	defer pingTr.CloseIdleConnections()
	pingClient := &http.Client{Transport: pingTr}

	emit("ping", 4, false, "")

	doHeadOnce := func(timeout time.Duration) (float64, error) {
		pctx, cancel := context.WithTimeout(ctx, timeout)
		defer cancel()
		hreq, err := http.NewRequestWithContext(pctx, http.MethodHead, endpoints.PingURL, nil)
		if err != nil {
			return -1, err
		}
		hreq.Header.Set("Cache-Control", "no-store")
		hs := time.Now()
		resp, err := pingClient.Do(hreq)
		if err != nil {
			return -1, err
		}
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1024))
		_ = resp.Body.Close()
		if resp.StatusCode >= 500 {
			return -1, fmt.Errorf("ping HTTP %d", resp.StatusCode)
		}
		ms := float64(time.Since(hs).Microseconds()) / 1000.0
		if ms < 0.1 {
			ms = 0.1
		}
		return round1(ms), nil
	}

	// Warmup request #0: establishes TCP + TLS/REALITY + HTTP session; records ColdTTFBMs, discarded from 40-ping stats!
	coldMs, coldErr := doHeadOnce(6 * time.Second)
	if ctx.Err() != nil {
		res.DurationMs = time.Since(t0).Milliseconds()
		res.Error = ctx.Err().Error()
		emit("cancelled", 0, false, res.Error)
		return res, ctx.Err()
	}
	if coldErr != nil {
		res.DurationMs = time.Since(t0).Milliseconds()
		res.Error = fmt.Sprintf("node unreachable during warmup probe: %v", coldErr)
		emit("error", 0, false, res.Error)
		return res, errors.New(res.Error)
	}
	res.ColdTTFBMs = int(math.Round(coldMs))
	if res.ColdTTFBMs < 1 {
		res.ColdTTFBMs = 1
	}

	pings := make([]float64, 0, timings.PingCount)
	var validPings []float64
	lostCount := 0
	pingEpoch := time.Now()

	for i := 0; i < timings.PingCount; i++ {
		if i > 0 && timings.PingCadence > 0 {
			targetAt := pingEpoch.Add(time.Duration(i) * timings.PingCadence)
			if wait := time.Until(targetAt); wait > 0 {
				timer := time.NewTimer(wait)
				select {
				case <-ctx.Done():
					timer.Stop()
					res.DurationMs = time.Since(t0).Milliseconds()
					res.Error = ctx.Err().Error()
					emit("cancelled", 0, false, res.Error)
					return res, ctx.Err()
				case <-timer.C:
				}
			}
		}
		ms, perr := doHeadOnce(timings.PingTimeout)
		if ctx.Err() != nil {
			res.DurationMs = time.Since(t0).Milliseconds()
			res.Error = ctx.Err().Error()
			emit("cancelled", 0, false, res.Error)
			return res, ctx.Err()
		}
		if perr != nil || ms < 0 {
			lostCount++
			pings = append(pings, -1)
		} else {
			if len(validPings) == 0 {
				res.WarmTTFBMs = int(math.Round(ms))
				if res.WarmTTFBMs < 1 {
					res.WarmTTFBMs = 1
				}
			}
			validPings = append(validPings, ms)
			pings = append(pings, ms)
		}
		res.Pings = pings
		res.IdleRTTMs = round1(CalcMedian(validPings))
		res.JitterMs = round1(CalcMeanAbsDelta(validPings))
		res.LossPct = round1(float64(lostCount) * 100.0 / float64(len(pings)))

		if (i+1)%5 == 0 || i == timings.PingCount-1 {
			pct := 5 + int(float64(i+1)/float64(timings.PingCount)*20.0)
			emit("ping", pct, false, "")
		}
	}

	if len(validPings) == 0 {
		res.DurationMs = time.Since(t0).Milliseconds()
		res.Error = "100% packet loss during 40x HEAD latency benchmark"
		emit("error", 25, false, res.Error)
		return res, errors.New(res.Error)
	}
	res.Reachable = true

	// Helper to run concurrent 200ms loaded-latency HEAD probes during Download or Upload
	startLoadedLatencySampler := func(phaseCtx context.Context) func() float64 {
		var mu sync.Mutex
		var samples []float64
		var wg sync.WaitGroup
		loadedTr := makeTransport(1)
		loadedClient := &http.Client{Transport: loadedTr}
		wg.Add(1)
		go func() {
			defer wg.Done()
			defer loadedTr.CloseIdleConnections()
			ticker := time.NewTicker(timings.LoadedPingCadence)
			defer ticker.Stop()
			for {
				select {
				case <-phaseCtx.Done():
					return
				case <-ticker.C:
					mu.Lock()
					doneCap := len(samples) >= timings.MaxLoadedPings
					mu.Unlock()
					if doneCap {
						return
					}
					pctx, cancel := context.WithTimeout(phaseCtx, timings.PingTimeout)
					hreq, err := http.NewRequestWithContext(pctx, http.MethodHead, endpoints.PingURL, nil)
					if err != nil {
						cancel()
						continue
					}
					hs := time.Now()
					resp, err := loadedClient.Do(hreq)
					if err == nil && resp != nil {
						_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 512))
						_ = resp.Body.Close()
						if resp.StatusCode < 500 {
							ms := float64(time.Since(hs).Microseconds()) / 1000.0
							mu.Lock()
							samples = append(samples, ms)
							mu.Unlock()
						}
					}
					cancel()
				}
			}
		}()
		return func() float64 {
			wg.Wait()
			mu.Lock()
			defer mu.Unlock()
			if len(samples) == 0 {
				return res.IdleRTTMs
			}
			return round1(CalcMedian(samples))
		}
	}

	// ------------------------------------------------------------
	// Phase 2: Sustained Download Pump (Single MaxConnsPerHost=1 + 50% Prefetch, or Multi=4)
	// ------------------------------------------------------------
	maxConns := 1
	workerSlots := 2 // 1 active + 1 prefetched at 50% over the SAME single connection (MaxConnsPerHost=1)
	chunkSize := int64(8 * 1024 * 1024)
	if mode == SpeedtestModeMulti {
		maxConns = 6
		workerSlots = 4
		chunkSize = int64(16 * 1024 * 1024)
	}
	dlTr := makeTransport(maxConns)
	defer dlTr.CloseIdleConnections()
	dlClient := &http.Client{Transport: dlTr}

	dlCtx, dlCancel := context.WithCancel(ctx)
	stopLoadedDown := startLoadedLatencySampler(dlCtx)

	var dlBytes atomic.Int64
	var dlErrMu sync.Mutex
	var firstDlErr error
	prefetchCh := make(chan struct{}, workerSlots)
	prefetchCh <- struct{}{}
	if mode == SpeedtestModeMulti {
		for k := 1; k < workerSlots; k++ {
			prefetchCh <- struct{}{}
		}
	}

	var dlWG sync.WaitGroup
	dlWG.Add(1)
	go func() {
		defer dlWG.Done()
		var streamWG sync.WaitGroup
		sem := make(chan struct{}, workerSlots)
		for {
			select {
			case <-dlCtx.Done():
				streamWG.Wait()
				return
			case <-prefetchCh:
			}
			select {
			case <-dlCtx.Done():
				streamWG.Wait()
				return
			case sem <- struct{}{}:
			}
			streamWG.Add(1)
			go func(reqBytes int64) {
				defer streamWG.Done()
				defer func() { <-sem }()
				triggerNext := sync.OnceFunc(func() {
					select {
					case prefetchCh <- struct{}{}:
					default:
					}
				})
				defer triggerNext()

				dreq, err := http.NewRequestWithContext(dlCtx, http.MethodGet, endpoints.DownloadURL(reqBytes), nil)
				if err != nil {
					return
				}
				dreq.Header.Set("Cache-Control", "no-store")
				resp, err := dlClient.Do(dreq)
				if err != nil {
					if dlCtx.Err() == nil {
						dlErrMu.Lock()
						if firstDlErr == nil {
							firstDlErr = err
						}
						dlErrMu.Unlock()
					}
					time.Sleep(40 * time.Millisecond)
					return
				}
				defer resp.Body.Close()
				if resp.StatusCode < 200 || resp.StatusCode >= 300 {
					dlErrMu.Lock()
					if firstDlErr == nil {
						firstDlErr = fmt.Errorf("download probe HTTP %d", resp.StatusCode)
					}
					dlErrMu.Unlock()
					return
				}

				halfThreshold := reqBytes / 2
				if resp.ContentLength > 0 {
					halfThreshold = resp.ContentLength / 2
				}
				if halfThreshold <= 0 {
					halfThreshold = 2 * 1024 * 1024
				}

				buf := make([]byte, 32*1024)
				var streamRead int64
				for {
					n, rerr := resp.Body.Read(buf)
					if n > 0 {
						streamRead += int64(n)
						dlBytes.Add(int64(n))
						totalBytes.Add(int64(n))
						// 50% download prefetch so connection pipe stays continuously full
						if mode == SpeedtestModeSingle && streamRead >= halfThreshold {
							triggerNext()
						}
					}
					if rerr != nil {
						return
					}
				}
			}(chunkSize)
		}
	}()

	var dlSamples []float64
	var dlChartSeries []float64
	var dlChartLine float64
	var dlSym3s []float64
	lastBytes := int64(0)
	lastTick := time.Now()
	dlTicker := time.NewTicker(timings.SampleInterval)
	earlyStopped := false

dlLoop:
	for len(dlSamples) < timings.MaxBandwidthSamples {
		select {
		case <-ctx.Done():
			dlTicker.Stop()
			dlCancel()
			dlWG.Wait()
			_ = stopLoadedDown()
			res.DurationMs = time.Since(t0).Milliseconds()
			res.BytesUsed = totalBytes.Load()
			res.Error = ctx.Err().Error()
			emit("cancelled", 50, false, res.Error)
			return res, ctx.Err()
		case now := <-dlTicker.C:
			curBytes := dlBytes.Load()
			dt := now.Sub(lastTick).Seconds()
			if dt <= 0 {
				dt = timings.SampleInterval.Seconds()
			}
			delta := curBytes - lastBytes
			lastBytes = curBytes
			lastTick = now

			instMbps := float64(delta*8) / dt / 1_000_000.0
			dlSamples = append(dlSamples, instMbps)
			dlChartLine += (calcSkkChartSmoothed(dlSamples, timings.WarmupSamples) - dlChartLine) * skkChartPolishAlpha
			dlChartSeries = append(dlChartSeries, dlChartLine)

			sustained := round1(CalcSustainedThroughputMbps(dlSamples, timings.WarmupSamples, timings.ReportWindowSamples))
			res.SustainedDownMbps = sustained
			res.DownTrend = downsampleTrend(dlChartSeries, 75)

			if len(dlSamples) > timings.WarmupSamples {
				post := dlSamples[timings.WarmupSamples:]
				win := post
				if len(win) > timings.StableWindowSamples {
					win = win[len(win)-timings.StableWindowSamples:]
				}
				dlSym3s = append(dlSym3s, CalcTrimmedMean(win, 0.10, 0.10))
			}

			if len(dlSamples)%2 == 0 {
				dlBase := 25
				dlSpan := 70
				if req.UploadEnabled {
					dlSpan = 40
				}
				pct := dlBase + int(float64(len(dlSamples))/float64(timings.MaxBandwidthSamples)*float64(dlSpan))
				emit("download", pct, false, "")
			}

			if ShouldEarlyStopBandwidth(len(dlSamples), dlSym3s, timings.MinBandwidthSamples, timings.StableHoldSamples, timings.StableBandRatio) {
				earlyStopped = true
				break dlLoop
			}
		}
	}
	dlTicker.Stop()
	dlCancel()
	dlWG.Wait()
	res.LoadedDownRTTMs = stopLoadedDown()
	res.EarlyStopped = earlyStopped

	if dlBytes.Load() == 0 {
		dlErrMu.Lock()
		derr := firstDlErr
		dlErrMu.Unlock()
		if derr != nil {
			res.Error = fmt.Sprintf("download benchmark received 0 bytes: %v", derr)
		} else {
			res.Error = "download benchmark received 0 bytes"
		}
		res.BytesUsed = totalBytes.Load()
		res.DurationMs = time.Since(t0).Milliseconds()
		emit("error", 65, false, res.Error)
		return res, errors.New(res.Error)
	}

	// ------------------------------------------------------------
	// Phase 3: Optional ACK-Timed Upload Benchmark (default OFF to save quota)
	// ------------------------------------------------------------
	if req.UploadEnabled && endpoints.UploadURL != "" {
		upMaxConns := 1
		upWorkers := 1
		if mode == SpeedtestModeMulti {
			upMaxConns = 4
			upWorkers = 3
		}
		upTr := makeTransport(upMaxConns)
		defer upTr.CloseIdleConnections()
		upClient := &http.Client{Transport: upTr}

		upCtx, upCancel := context.WithCancel(ctx)
		stopLoadedUp := startLoadedLatencySampler(upCtx)

		// Pre-fill a 1 MiB random incompressible block reused across chunks
		seedBlock := make([]byte, 1024*1024)
		_, _ = rand.Read(seedBlock)

		var ackedUpBytes atomic.Int64
		var inflightUpBytes atomic.Int64
		var upWG sync.WaitGroup

		for w := 0; w < upWorkers; w++ {
			upWG.Add(1)
			go func() {
				defer upWG.Done()
				// Start at 256 KiB and adaptively scale up to 32 MiB targeting ~1.0s per ACKed POST
				postBytes := int64(256 * 1024)
				const minPost = int64(256 * 1024)
				const maxPost = int64(32 * 1024 * 1024)

				for upCtx.Err() == nil {
					var sentThisPost atomic.Int64
					bodyReader := &uploadChunkReader{
						ctx:       upCtx,
						seed:      seedBlock,
						remaining: postBytes,
						onChunk: func(n int64) {
							sentThisPost.Add(n)
							inflightUpBytes.Add(n)
							totalBytes.Add(n)
						},
					}
					ureq, err := http.NewRequestWithContext(upCtx, http.MethodPost, endpoints.UploadURL, bodyReader)
					if err != nil {
						return
					}
					ureq.ContentLength = postBytes
					ureq.Header.Set("Content-Type", "application/octet-stream")
					postStart := time.Now()
					resp, err := upClient.Do(ureq)
					sent := sentThisPost.Load()
					// Reconcile inflight -> strictly ACKed only when HTTP response header arrives!
					inflightUpBytes.Add(-sent)
					if err != nil {
						if upCtx.Err() != nil {
							return
						}
						time.Sleep(40 * time.Millisecond)
						continue
					}
					_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
					_ = resp.Body.Close()
					ackDur := time.Since(postStart).Seconds()
					if resp.StatusCode >= 200 && resp.StatusCode < 400 {
						ackedUpBytes.Add(sent)
						// Scale next POST size to target ~1.0s ACK turnaround
						if ackDur > 0.05 {
							scaled := int64(float64(postBytes) * (1.0 / ackDur))
							if scaled > postBytes*2 {
								scaled = postBytes * 2
							}
							if scaled < minPost {
								scaled = minPost
							}
							if scaled > maxPost {
								scaled = maxPost
							}
							postBytes = scaled
						} else if postBytes < maxPost {
							postBytes *= 2
							if postBytes > maxPost {
								postBytes = maxPost
							}
						}
					}
				}
			}()
		}

		var upSamples []float64
		var upChartSeries []float64
		var upChartLine float64
		var upSym3s []float64
		lastUpEffective := int64(0)
		lastUpTick := time.Now()
		upTicker := time.NewTicker(timings.SampleInterval)

	upLoop:
		for len(upSamples) < timings.MaxBandwidthSamples {
			select {
			case <-ctx.Done():
				upTicker.Stop()
				upCancel()
				upWG.Wait()
				_ = stopLoadedUp()
				res.DurationMs = time.Since(t0).Milliseconds()
				res.BytesUsed = totalBytes.Load()
				res.Error = ctx.Err().Error()
				emit("cancelled", 80, false, res.Error)
				return res, ctx.Err()
			case now := <-upTicker.C:
				// Blend strictly ACKed bytes + conservative 35% credit for in-flight bytes capped to prevent socket buffer spikes,
				// then finalize strictly on ACKed rate when POSTs complete.
				acked := ackedUpBytes.Load()
				inflight := inflightUpBytes.Load()
				effective := acked + inflight/3
				if effective < lastUpEffective {
					effective = lastUpEffective
				}
				dt := now.Sub(lastUpTick).Seconds()
				if dt <= 0 {
					dt = timings.SampleInterval.Seconds()
				}
				delta := effective - lastUpEffective
				lastUpEffective = effective
				lastUpTick = now

				instMbps := float64(delta*8) / dt / 1_000_000.0
				upSamples = append(upSamples, instMbps)
				upChartLine += (calcSkkChartSmoothed(upSamples, timings.WarmupSamples) - upChartLine) * skkChartPolishAlpha
				upChartSeries = append(upChartSeries, upChartLine)
				res.SustainedUpMbps = round1(CalcSustainedThroughputMbps(upSamples, timings.WarmupSamples, timings.ReportWindowSamples))
				res.UpTrend = downsampleTrend(upChartSeries, 75)

				if len(upSamples) > timings.WarmupSamples {
					post := upSamples[timings.WarmupSamples:]
					win := post
					if len(win) > timings.StableWindowSamples {
						win = win[len(win)-timings.StableWindowSamples:]
					}
					upSym3s = append(upSym3s, CalcTrimmedMean(win, 0.10, 0.10))
				}

				if len(upSamples)%2 == 0 {
					pct := 65 + int(float64(len(upSamples))/float64(timings.MaxBandwidthSamples)*32.0)
					emit("upload", pct, false, "")
				}

				if ShouldEarlyStopBandwidth(len(upSamples), upSym3s, timings.MinBandwidthSamples, timings.StableHoldSamples, timings.StableBandRatio) {
					break upLoop
				}
			}
		}
		upTicker.Stop()
		upCancel()
		upWG.Wait()
		res.LoadedUpRTTMs = stopLoadedUp()
	}

	res.BytesUsed = totalBytes.Load()
	res.DurationMs = time.Since(t0).Milliseconds()
	emit("done", 100, res.EarlyStopped, "")
	return res, nil
}

type uploadChunkReader struct {
	ctx       context.Context
	seed      []byte
	offset    int
	remaining int64
	onChunk   func(n int64)
}

func (r *uploadChunkReader) Read(p []byte) (int, error) {
	if r.ctx.Err() != nil {
		return 0, r.ctx.Err()
	}
	if r.remaining <= 0 {
		return 0, io.EOF
	}
	toCopy := int64(len(p))
	if toCopy > 32*1024 {
		toCopy = 32 * 1024
	}
	if toCopy > r.remaining {
		toCopy = r.remaining
	}
	written := 0
	for written < int(toCopy) {
		if r.offset >= len(r.seed) {
			r.offset = 0
		}
		n := copy(p[written:int(toCopy)], r.seed[r.offset:])
		r.offset += n
		written += n
	}
	r.remaining -= int64(written)
	if r.onChunk != nil && written > 0 {
		r.onChunk(int64(written))
	}
	return written, nil
}

// skkChartPolishAlpha matches speed.skk.moe's `1 - Math.exp(-0.1 / 0.3)` exponential display easing.
var skkChartPolishAlpha = 1.0 - math.Exp(-0.1/0.3)

// calcSkkChartSmoothed matches speed.skk.moe's `smoothed(samples)` display filter:
// asymmetric trimmed mean (20% slow / 10% fast) over trailing 1.5s window (15 samples),
// stripping bimodal 100ms TCP socket burst stalls while keeping genuine slowdowns visible.
func calcSkkChartSmoothed(samples []float64, chartWindow int) float64 {
	if len(samples) == 0 {
		return 0
	}
	if chartWindow <= 0 {
		chartWindow = 15
	}
	win := samples
	if len(win) > chartWindow {
		win = win[len(win)-chartWindow:]
	}
	return CalcTrimmedMean(win, 0.20, 0.10)
}

// downsampleTrend compacts 100ms chart samples into at most maxPoints smooth points for UI SVG curves & SQLite JSON.
func downsampleTrend(samples []float64, maxPoints int) []float64 {
	if len(samples) == 0 || maxPoints <= 0 {
		return []float64{}
	}
	if len(samples) <= maxPoints {
		out := make([]float64, len(samples))
		for i, v := range samples {
			out[i] = round1(v)
		}
		return out
	}
	out := make([]float64, 0, maxPoints)
	step := float64(len(samples)) / float64(maxPoints)
	for i := 0; i < maxPoints; i++ {
		start := int(math.Floor(float64(i) * step))
		end := int(math.Floor(float64(i+1) * step))
		if end <= start {
			end = start + 1
		}
		if end > len(samples) {
			end = len(samples)
		}
		var sum float64
		for j := start; j < end; j++ {
			sum += samples[j]
		}
		out = append(out, round1(sum/float64(end-start)))
	}
	return out
}

// Ensure bytes import is referenced if needed in future packet buffers.
var _ = bytes.MinRead
