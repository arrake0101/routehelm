package app

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"routehelm/internal/config"
	"routehelm/internal/flow"
	"routehelm/internal/probe"
	"routehelm/internal/store"
	"routehelm/internal/vault"
)

func TestSpeedtestService_GlobalSingleFlightQuotaAndBareHostRouteTrace(t *testing.T) {
	paths, err := config.ResolveHomePathsAt(t.TempDir())
	if err != nil {
		t.Fatalf("ResolveHomePathsAt: %v", err)
	}
	deps, err := NewDeps(paths)
	if err != nil {
		t.Fatalf("NewDeps: %v", err)
	}
	defer deps.Close()

	ctx := context.Background()

	// 1. Seed three VPS hosts:
	// - host-hk-1: active host with VLESS & HY2 nodes (normal quota 30%)
	// - host-quota-hot: host with 93% bandwidth used (>= 85% circuit breaker!)
	// - host-bare-new: newly purchased BARE VPS host with zero_write=true and ZERO proxy nodes!
	pwMeta, err := deps.VaultSvc.StoreCredential(StoreCredentialInput{
		Scope:  vault.ScopeSSH,
		Label:  "VPS SSH Key",
		Kind:   vault.KindSSHPassword,
		Secret: "TestSSHPass123!",
	})
	if err != nil {
		t.Fatalf("StoreCredential SSH: %v", err)
	}
	nodeSec, err := deps.VaultSvc.StoreCredential(StoreCredentialInput{
		Scope:  vault.ScopeNode,
		Label:  "VLESS UUID",
		Kind:   vault.KindNodeSecret,
		Secret: `{"uuid":"6f8a0011-2233-4455-6677-8899aabbccdd","password":"hy2-secret-password"}`,
	})
	if err != nil {
		t.Fatalf("StoreCredential VLESS: %v", err)
	}

	if err := deps.Store.UpsertHost(ctx, store.HostRecord{
		ID:          "host-hk-1",
		Name:        "HK-CN2-Prod",
		Host:        "45.76.100.20",
		Port:        22,
		Username:    "root",
		CredRef:     pwMeta.Ref,
		MonthlyBwGB: 1000,
		UsedBwGB:    300, // 30%
		ZeroWrite:   false,
	}); err != nil {
		t.Fatalf("UpsertHost hk: %v", err)
	}
	if err := deps.Store.UpsertHost(ctx, store.HostRecord{
		ID:          "host-quota-hot",
		Name:        "JP-NearlyExhausted",
		Host:        "45.77.20.30",
		Port:        22,
		Username:    "root",
		CredRef:     pwMeta.Ref,
		MonthlyBwGB: 500,
		UsedBwGB:    465, // 93% >= 85% circuit breaker!
		ZeroWrite:   false,
	}); err != nil {
		t.Fatalf("UpsertHost quota-hot: %v", err)
	}
	if err := deps.Store.UpsertHost(ctx, store.HostRecord{
		ID:        "host-bare-new",
		Name:      "US-LAX-Bare-NewVPS",
		Host:      "198.51.100.88",
		Port:      22,
		Username:  "root",
		CredRef:   pwMeta.Ref,
		ZeroWrite: true, // MUST stay true after read-only route trace!
	}); err != nil {
		t.Fatalf("UpsertHost bare: %v", err)
	}

	for _, n := range []store.ProxyNodeRecord{
		{
			ID:         "node-hk-1",
			SourceType: "self_hosted",
			HostID:     "host-hk-1",
			Name:       "HK-CN2-VLESS",
			Protocol:   "vless",
			Server:     "45.76.100.20",
			Port:       443,
			Region:     "HK",
			Tier:       "proxy",
			IsPrimary:  true,
			Status:     "healthy",
			SecretRef:  nodeSec.Ref,
			ConfigJSON: `{"tls":{"enabled":true,"server_name":"hk.example.com"}}`,
		},
		{
			ID:         "node-hk-2",
			SourceType: "self_hosted",
			HostID:     "host-hk-1",
			Name:       "HK-CN2-HY2",
			Protocol:   "hysteria2",
			Server:     "45.76.100.20",
			Port:       8443,
			Region:     "HK",
			Tier:       "download",
			Status:     "healthy",
			SecretRef:  nodeSec.Ref,
			ConfigJSON: `{"tls":{"enabled":true,"server_name":"hk.example.com"}}`,
		},
		{
			ID:         "node-jp-quota",
			SourceType: "self_hosted",
			HostID:     "host-quota-hot",
			Name:       "JP-HotQuota-VLESS",
			Protocol:   "vless",
			Server:     "45.77.20.30",
			Port:       443,
			Region:     "JP",
			Tier:       "proxy",
			Status:     "healthy",
			SecretRef:  nodeSec.Ref,
			ConfigJSON: `{"tls":{"enabled":true,"server_name":"jp.example.com"}}`,
		},
	} {
		if _, err := deps.Store.UpsertProxyNode(ctx, deps.Vault, n); err != nil {
			t.Fatalf("UpsertProxyNode %s: %v", n.ID, err)
		}
	}

	// 2. Inject mock SpeedtestV2 runner that verifies strict global single-flight (maxConcurrent == 1)!
	var activeCount atomic.Int32
	var maxConcurrent atomic.Int32
	var totalCalls atomic.Int32

	probe.SetSpeedtestV2RunnerForTest(func(rctx context.Context, req probe.SpeedtestV2Request) (probe.SpeedtestV2Result, error) {
		cur := activeCount.Add(1)
		for {
			prev := maxConcurrent.Load()
			if cur <= prev || maxConcurrent.CompareAndSwap(prev, cur) {
				break
			}
		}
		defer activeCount.Add(-1)
		totalCalls.Add(1)

		time.Sleep(35 * time.Millisecond)
		if req.OnProgress != nil {
			req.OnProgress(probe.SpeedtestV2Progress{
				JobID:             req.JobID,
				ToolCallID:        req.ToolCallID,
				NodeID:            req.NodeID,
				NodeName:          req.NodeName,
				Mode:              req.Mode,
				Phase:             "download",
				ProgressPct:       65,
				IdleRTTMs:         34.2,
				JitterMs:          1.4,
				SustainedDownMbps: 312.5,
				LoadedDownRTTMs:   49.0,
			})
		}
		return probe.SpeedtestV2Result{
			Reachable:         true,
			PhysicalNIC:       "eth0",
			PhysicalIP:        "192.168.1.20",
			TunBypassVerified: true,
			Mode:              req.Mode,
			TargetGroup:       req.TargetGroup,
			UploadEnabled:     req.UploadEnabled,
			IdleRTTMs:         34.2,
			JitterMs:          1.4,
			ColdTTFBMs:        82,
			WarmTTFBMs:        36,
			SustainedDownMbps: 312.5,
			LoadedDownRTTMs:   49.0,
			BytesUsed:         18 * 1024 * 1024,
			DurationMs:        7200,
			Pings:             []float64{34.0, 34.4, 34.2},
			DownTrend:         []float64{280.0, 310.0, 315.0},
			EarlyStopped:      true,
		}, nil
	})
	defer probe.SetSpeedtestV2RunnerForTest(nil)

	// Fire 3 concurrent callers simultaneously: Manual UI, Flow step, and Agent speedtest_run!
	agentBridge := agentSpeedtestPortBridge{deps: deps}
	var wg sync.WaitGroup
	errs := make(chan error, 3)

	wg.Add(3)
	go func() {
		defer wg.Done()
		dto, rerr := deps.SpeedtestSvc.RunSpeedtest(RunSpeedtestRequest{
			NodeID:        "node-hk-1",
			TriggerSource: "manual",
		})
		if rerr != nil {
			errs <- rerr
			return
		}
		if dto.Mode != "single" || dto.UploadEnabled {
			errs <- context.Canceled
		}
	}()
	go func() {
		defer wg.Done()
		_, rerr := deps.SpeedtestSvc.RunSpeedtest(RunSpeedtestRequest{
			NodeID:        "node-hk-2",
			TriggerSource: "flow",
		})
		if rerr != nil {
			errs <- rerr
		}
	}()
	go func() {
		defer wg.Done()
		resMap, rerr := agentBridge.RunSpeedtest(ctx, "node-hk-1", "", "cloudflare", false, "call_speed_1")
		if rerr != nil {
			errs <- rerr
			return
		}
		if resMap["mode"] != "single" {
			t.Errorf("agent speedtest_run default mode = %v, want single", resMap["mode"])
		}
	}()
	wg.Wait()
	close(errs)
	for e := range errs {
		t.Fatalf("concurrent single-flight caller error: %v", e)
	}

	if maxConcurrent.Load() != 1 {
		t.Fatalf("SINGLE-FLIGHT VIOLATION: maxConcurrent = %d, want strictly 1", maxConcurrent.Load())
	}
	if totalCalls.Load() != 3 {
		t.Fatalf("expected all 3 queued jobs to complete sequentially, got %d", totalCalls.Load())
	}

	// 3. Verify >= 85% Host Monthly Bandwidth Quota Circuit-Breaker skips heavy download!
	beforeCalls := totalCalls.Load()
	quotaDTO, err := deps.SpeedtestSvc.RunSpeedtest(RunSpeedtestRequest{
		NodeID:        "node-jp-quota",
		TriggerSource: "cron",
		QuotaBreakPct: 85,
	})
	if err != nil {
		t.Fatalf("quota circuit-breaker RunSpeedtest error: %v", err)
	}
	if !quotaDTO.SkippedQuota || !strings.Contains(quotaDTO.Error, "quota circuit-breaker triggered") {
		t.Fatalf("expected SkippedQuota=true & circuit-breaker message, got %+v", quotaDTO)
	}
	if totalCalls.Load() != beforeCalls {
		t.Fatalf("expected heavy sing-box download NOT invoked when host quota >= 85%%")
	}

	// 4. Verify Unified Flow v2 Cron Schedule CRUD (reusing flow_schedules, default Single)
	sched, err := deps.SpeedtestSvc.SaveSpeedtestSchedule(SaveSpeedtestScheduleInput{
		Name:          "Evening Peak 21:00 Single Check",
		CronExpr:      "0 21 * * *",
		Enabled:       true,
		ScopeMode:     "all_self_hosted",
		QuotaBreakPct: 85,
	})
	if err != nil {
		t.Fatalf("SaveSpeedtestSchedule: %v", err)
	}
	if sched.Mode != "single" {
		t.Fatalf("expected schedule default mode 'single', got %q", sched.Mode)
	}
	listedScheds, err := deps.SpeedtestSvc.ListSpeedtestSchedules()
	if err != nil || len(listedScheds) != 1 {
		t.Fatalf("ListSpeedtestSchedules: err=%v len=%d", err, len(listedScheds))
	}
	if _, err := deps.SpeedtestSvc.ToggleSpeedtestSchedule(sched.ID, false); err != nil {
		t.Fatalf("ToggleSpeedtestSchedule: %v", err)
	}
	if err := deps.SpeedtestSvc.DeleteSpeedtestSchedule(sched.ID); err != nil {
		t.Fatalf("DeleteSpeedtestSchedule: %v", err)
	}

	// 5. Verify Bare VPS Host appears in ListRouteTargets with isBareHost=true & zero_write=true preserved!
	targets, err := deps.SpeedtestSvc.ListRouteTargets()
	if err != nil {
		t.Fatalf("ListRouteTargets: %v", err)
	}
	var foundBare bool
	for _, tgt := range targets {
		if tgt.TargetID == "host-bare-new" {
			foundBare = true
			if !tgt.IsBareHost || tgt.SourceCategory != "bare_host" || !tgt.CanReturn {
				t.Fatalf("unexpected bare host target metadata: %+v", tgt)
			}
		}
	}
	if !foundBare {
		t.Fatalf("bare VPS host 'host-bare-new' missing from ListRouteTargets")
	}

	probe.SetRouteTraceRunnerForTest(func(_ context.Context, req probe.RouteTraceRequest) (probe.RouteTraceResult, error) {
		outHops, outGrade, _ := probe.EnrichRouteHops([]probe.RouteHop{
			{Hop: 1, IP: "192.168.1.1", RTTMs: 0.8},
			{Hop: 2, IP: "116.228.10.1", RTTMs: 3.5},
			{Hop: 3, IP: "59.43.182.10", RTTMs: 138.0},
			{Hop: 4, IP: req.TargetHost, RTTMs: 141.0},
		}, false, "US")
		retHops, retGrade, _ := probe.EnrichRouteHops([]probe.RouteHop{
			{Hop: 1, IP: "198.51.100.1", RTTMs: 0.6},
			{Hop: 2, IP: "202.97.94.122", RTTMs: 162.0, LossPct: 50.0},
			{Hop: 3, IP: "116.228.88.45", RTTMs: 166.0, LossPct: 0.0},
		}, true, "US")
		return probe.RouteTraceResult{
			TargetType:    req.TargetType,
			TargetID:      req.TargetID,
			TargetName:    req.TargetName,
			TargetAddress: req.TargetHost,
			HostID:        req.HostID,
			PhysicalNIC:   "eth0",
			PhysicalIP:    "192.168.1.20",
			HomeEgressIP:  "116.228.88.45",
			CanReturn:     true,
			OutboundGrade: outGrade,
			ReturnGrade:   retGrade,
			OutboundHops:  outHops,
			ReturnHops:    retHops,
			Summary:       "Outbound CN2 GIA / Return CT 163",
			DirectRTTMs:   141,
		}, nil
	})
	defer probe.SetRouteTraceRunnerForTest(nil)

	agentTraceRes, err := agentBridge.RunRouteTrace(ctx, "host", "host-bare-new", true, "call_trace_1")
	if err != nil {
		t.Fatalf("agentBridge.RunRouteTrace on bare VPS failed: %v", err)
	}
	traceObj, _ := agentTraceRes["trace"].(map[string]any)
	outHopsAny, _ := traceObj["outboundHops"].([]any)
	if len(outHopsAny) != 4 {
		t.Fatalf("expected 4 outbound hops in AI trace evidence, got %d", len(outHopsAny))
	}
	hop1 := outHopsAny[0].(map[string]any)
	hop3 := outHopsAny[2].(map[string]any)
	if hop1["ip"] != "192.168.*.*" {
		t.Fatalf("expected subscriber LAN IP masked for LLM, got %v", hop1["ip"])
	}
	if hop3["ip"] != "59.43.182.10" {
		t.Fatalf("expected CN2 GIA backbone IP preserved for LLM, got %v", hop3["ip"])
	}

	// Verify bare host ZeroWrite was NOT mutated!
	bareAfter, err := deps.Store.GetHost(ctx, "host-bare-new")
	if err != nil || !bareAfter.ZeroWrite {
		t.Fatalf("expected bare host ZeroWrite=true preserved, got err=%v zeroWrite=%v", err, bareAfter.ZeroWrite)
	}
}

func TestFlowOnboardingStep4UsesSpeedtestServiceV2AndPersistsRuns(t *testing.T) {
	paths, err := config.ResolveHomePathsAt(t.TempDir())
	if err != nil {
		t.Fatalf("ResolveHomePathsAt: %v", err)
	}
	deps, err := NewDeps(paths)
	if err != nil {
		t.Fatalf("NewDeps: %v", err)
	}
	defer deps.Close()

	ctx := context.Background()
	if err := deps.Store.UpsertHost(ctx, store.HostRecord{
		ID:          "host-nat-sg",
		Name:        "SG-NAT",
		Host:        "154.49.152.2",
		Port:        20020,
		Username:    "root",
		Region:      "SG",
		NetworkMode: "nat",
		PortRange:   "22083→10443(AnyTLS)",
	}); err != nil {
		t.Fatalf("UpsertHost: %v", err)
	}
	anytlsCred, err := deps.VaultSvc.StoreCredential(StoreCredentialInput{
		Scope:  vault.ScopeNode,
		Label:  "host-nat-sg/03/anytls_password",
		Kind:   vault.KindNodeSecret,
		Secret: "super-secret-anytls-pass",
	})
	if err != nil {
		t.Fatalf("StoreCredential: %v", err)
	}
	anytlsSec := anytlsCred.Ref

	var v2Called atomic.Int32
	probe.SetSpeedtestV2RunnerForTest(func(rctx context.Context, req probe.SpeedtestV2Request) (probe.SpeedtestV2Result, error) {
		v2Called.Add(1)
		if req.TriggerSource != "flow_onboarding" || req.Mode != probe.SpeedtestModeSingle {
			t.Errorf("unexpected v2 req trigger=%q mode=%q", req.TriggerSource, req.Mode)
		}
		if req.CompileConfig == nil {
			t.Errorf("expected CompileConfig callback for isolated AnyTLS config")
		} else {
			cfgBytes, extraSecs, cerr := req.CompileConfig(rctx, 10808, "WLAN", net.ParseIP("192.168.31.18"))
			if cerr != nil {
				t.Errorf("CompileConfig failed: %v", cerr)
			}
			cfgStr := string(cfgBytes)
			if !strings.Contains(cfgStr, `"type":"anytls"`) || !strings.Contains(cfgStr, `"server":"154.49.152.2"`) || !strings.Contains(cfgStr, `"server_port":22083`) {
				t.Errorf("unexpected compiled isolated sing-box config: %s", cfgStr)
			}
			if len(extraSecs) == 0 || extraSecs[0] != "super-secret-anytls-pass" {
				t.Errorf("expected password tracked in extraSecrets for scrubbing, got %+v", extraSecs)
			}
		}
		return probe.SpeedtestV2Result{
			Reachable:         true,
			PhysicalNIC:       "WLAN",
			PhysicalIP:        "192.168.31.18",
			TunBypassVerified: true,
			Mode:              probe.SpeedtestModeSingle,
			TargetGroup:       probe.SpeedtestTargetCloudflare,
			IdleRTTMs:         41.2,
			JitterMs:          2.4,
			ColdTTFBMs:        58,
			SustainedDownMbps: 186.4,
			LoadedDownRTTMs:   52.0,
			Pings:             []float64{40.1, 41.2, 42.0},
			DownTrend:         []float64{170.0, 185.0, 188.0},
			BytesUsed:         48 * 1024 * 1024,
			DurationMs:        7400,
		}, nil
	})
	defer probe.SetSpeedtestV2RunnerForTest(nil)

	anytlsReality := true
	probeAdapter := flowProbeAdapter{deps: deps}
	res, err := probeAdapter.RunManagedSingBoxSpeedtest(ctx, flow.ManagedSpeedtestRequest{
		DataDir:                paths.DataDir,
		HostID:                 "host-nat-sg",
		HostName:               "SG-NAT",
		PublicHost:             "154.49.152.2",
		AnyTLSPort:             22083,
		AnyTLSSNI:              "www.apple.com",
		AnyTLSReality:          &anytlsReality,
		AnyTLSRealityPublicKey: "PUBKEY_DEMO",
		AnyTLSRealityShortID:   "a1b2c3d4",
		AnyTLSPassRef:          anytlsSec,
	})
	if err != nil {
		t.Fatalf("RunManagedSingBoxSpeedtest via SpeedtestService v2 failed: %v", err)
	}
	if v2Called.Load() != 1 {
		t.Fatalf("expected SpeedtestService v2 runner invoked once, got %d", v2Called.Load())
	}
	if !res.Reachable || res.RecommendedPrimary != "anytls" || res.DownloadMbps != 186.4 || res.PhysicalNIC != "WLAN" {
		t.Fatalf("unexpected v2 onboarding speedtest result: %+v", res)
	}
	if res.AnyTLSURI == "" || !strings.Contains(res.AnyTLSURI, "154.49.152.2:22083") {
		t.Fatalf("expected AnyTLS share URI pointing to 154.49.152.2:22083, got %q", res.AnyTLSURI)
	}

	subAdapter := flowSubscriptionAdapter{deps: deps}
	_, err = subAdapter.UpsertFlowNode(ctx, "host-nat-sg", map[string]any{
		"hostName":               "SG-NAT",
		"publicHost":             "154.49.152.2",
		"recommendedPrimary":     res.RecommendedPrimary,
		"anytlsPublicPort":       22083,
		"anytlsSni":              "www.apple.com",
		"anytlsReality":          true,
		"anytlsRealityPublicKey": "PUBKEY_DEMO",
		"anytlsRealityShortId":   "a1b2c3d4",
		"anytlsPassRef":          anytlsSec,
		"downloadMbps":           res.DownloadMbps,
		"latencyMs":              res.LatencyMs,
		"protocols":              res.Protocols,
		"v2Results":              res.Details["v2Results"],
	})
	if err != nil {
		t.Fatalf("UpsertFlowNode failed: %v", err)
	}
	runs, err := deps.SpeedtestSvc.ListSpeedtestRuns(store.SpeedtestRunFilter{HostID: "host-nat-sg", Limit: 10})
	if err != nil || len(runs) != 1 {
		t.Fatalf("expected 1 persisted onboarding speedtest_run, got err=%v len=%d", err, len(runs))
	}
	if runs[0].TriggerSource != "flow_onboarding" || runs[0].SustainedDownMbps != 186.4 || runs[0].IdleRTTMs != 41.2 {
		t.Fatalf("unexpected persisted onboarding speedtest_run: %+v", runs[0])
	}
}

func buildFakeSingBoxSOCKS5Binary(t *testing.T) []byte {
	t.Helper()
	srcDir := t.TempDir()
	binName := "sing-box"
	if runtime.GOOS == "windows" {
		binName = "sing-box.exe"
	}
	outBin := filepath.Join(srcDir, binName)
	src := `package main

import (
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"os"
	"strconv"
	"time"
)

func main() {
	if len(os.Args) > 1 && os.Args[1] == "version" {
		fmt.Println("sing-box version 1.14.3")
		return
	}
	var cfgPath string
	for i := 1; i < len(os.Args)-1; i++ {
		if os.Args[i] == "-c" {
			cfgPath = os.Args[i+1]
			break
		}
	}
	if cfgPath == "" {
		os.Exit(2)
	}
	raw, err := os.ReadFile(cfgPath)
	if err != nil {
		os.Exit(2)
	}
	var doc struct {
		Inbounds []struct {
			ListenPort int ` + "`json:\"listen_port\"`" + `
		} ` + "`json:\"inbounds\"`" + `
	}
	if err := json.Unmarshal(raw, &doc); err != nil || len(doc.Inbounds) == 0 || doc.Inbounds[0].ListenPort <= 0 {
		os.Exit(2)
	}
	ln, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", doc.Inbounds[0].ListenPort))
	if err != nil {
		os.Exit(2)
	}
	defer ln.Close()
	for {
		c, err := ln.Accept()
		if err != nil {
			return
		}
		go handleSOCKS5(c)
	}
}

func handleSOCKS5(c net.Conn) {
	defer c.Close()
	hdr := make([]byte, 2)
	if _, err := io.ReadFull(c, hdr); err != nil || hdr[0] != 5 {
		return
	}
	methods := make([]byte, int(hdr[1]))
	if _, err := io.ReadFull(c, methods); err != nil {
		return
	}
	if _, err := c.Write([]byte{5, 0}); err != nil {
		return
	}
	req := make([]byte, 4)
	if _, err := io.ReadFull(c, req); err != nil || req[0] != 5 || req[1] != 1 {
		return
	}
	var host string
	switch req[3] {
	case 1:
		ip := make([]byte, 4)
		if _, err := io.ReadFull(c, ip); err != nil {
			return
		}
		host = net.IP(ip).String()
	case 3:
		l := make([]byte, 1)
		if _, err := io.ReadFull(c, l); err != nil {
			return
		}
		dom := make([]byte, int(l[0]))
		if _, err := io.ReadFull(c, dom); err != nil {
			return
		}
		host = string(dom)
	case 4:
		ip := make([]byte, 16)
		if _, err := io.ReadFull(c, ip); err != nil {
			return
		}
		host = net.IP(ip).String()
	default:
		return
	}
	portBuf := make([]byte, 2)
	if _, err := io.ReadFull(c, portBuf); err != nil {
		return
	}
	port := int(binary.BigEndian.Uint16(portBuf))
	up, err := net.DialTimeout("tcp", net.JoinHostPort(host, strconv.Itoa(port)), 5*time.Second)
	if err != nil {
		_, _ = c.Write([]byte{5, 5, 0, 1, 0, 0, 0, 0, 0, 0})
		return
	}
	defer up.Close()
	if _, err := c.Write([]byte{5, 0, 0, 1, 0, 0, 0, 0, 0, 0}); err != nil {
		return
	}
	done := make(chan struct{}, 2)
	go func() { _, _ = io.Copy(up, c); done <- struct{}{} }()
	go func() { _, _ = io.Copy(c, up); done <- struct{}{} }()
	<-done
}
`
	srcFile := filepath.Join(srcDir, "main.go")
	if err := os.WriteFile(srcFile, []byte(src), 0o600); err != nil {
		t.Fatalf("write fake sing-box main.go: %v", err)
	}
	cmd := exec.Command("go", "build", "-o", outBin, srcFile)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("go build fake sing-box: %v (%s)", err, string(out))
	}
	binBytes, err := os.ReadFile(outBin)
	if err != nil {
		t.Fatalf("read fake sing-box binary: %v", err)
	}
	return binBytes
}

func packFakeSingBoxArchiveForHost(t *testing.T, version string, binBytes []byte) (assetName, checksumAsset string, archiveBytes []byte, archiveSHA string) {
	t.Helper()
	binName := "sing-box"
	ext := "tar.gz"
	if runtime.GOOS == "windows" {
		binName = "sing-box.exe"
		ext = "zip"
	}
	assetName = fmt.Sprintf("sing-box-%s-%s-%s.%s", version, runtime.GOOS, runtime.GOARCH, ext)
	checksumAsset = fmt.Sprintf("sing-box-%s-sha256sums.txt", version)
	var buf bytes.Buffer
	if ext == "zip" {
		zw := zip.NewWriter(&buf)
		w, err := zw.Create("sing-box-" + version + "/" + binName)
		if err != nil {
			t.Fatalf("zip create: %v", err)
		}
		if _, err := w.Write(binBytes); err != nil {
			t.Fatalf("zip write: %v", err)
		}
		if err := zw.Close(); err != nil {
			t.Fatalf("zip close: %v", err)
		}
	} else {
		gw := gzip.NewWriter(&buf)
		tw := tar.NewWriter(gw)
		if err := tw.WriteHeader(&tar.Header{
			Name: "sing-box-" + version + "/" + binName,
			Mode: 0o755,
			Size: int64(len(binBytes)),
		}); err != nil {
			t.Fatalf("tar header: %v", err)
		}
		if _, err := tw.Write(binBytes); err != nil {
			t.Fatalf("tar write: %v", err)
		}
		if err := tw.Close(); err != nil {
			t.Fatalf("tar close: %v", err)
		}
		if err := gw.Close(); err != nil {
			t.Fatalf("gzip close: %v", err)
		}
	}
	archiveBytes = buf.Bytes()
	sum := sha256.Sum256(archiveBytes)
	archiveSHA = hex.EncodeToString(sum[:])
	return assetName, checksumAsset, archiveBytes, archiveSHA
}

func TestSlimSpeedtestAutoDownloadsAndVerifiesOfficialSingBox(t *testing.T) {
	// Build the fake SOCKS5-relay sing-box binary BEFORE clearing PATH so `go build` resolves the Go toolchain.
	fakeBinBytes := buildFakeSingBoxSOCKS5Binary(t)
	ver := probe.DefaultSingBoxVersion
	assetName, checksumAsset, archiveBytes, validArchiveSHA := packFakeSingBoxArchiveForHost(t, ver, fakeBinBytes)
	checksumLine := fmt.Sprintf("%s  %s\n", validArchiveSHA, assetName)

	var serveTampered atomic.Bool
	var archiveHits atomic.Int32
	mirrorSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.Contains(r.RequestURI, checksumAsset):
			_, _ = w.Write([]byte(checksumLine))
		case strings.Contains(r.RequestURI, assetName):
			archiveHits.Add(1)
			payload := archiveBytes
			if serveTampered.Load() {
				payload = append(append([]byte(nil), archiveBytes...), byte('!'))
			}
			w.Header().Set("Content-Length", strconv.Itoa(len(payload)))
			_, _ = w.Write(payload)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer mirrorSrv.Close()

	probeSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodHead {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		w.Header().Set("Content-Type", "application/octet-stream")
		chunk := make([]byte, 32*1024)
		for i := 0; i < 32; i++ {
			if r.Context().Err() != nil {
				return
			}
			_, _ = w.Write(chunk)
			if f, ok := w.(http.Flusher); ok {
				f.Flush()
			}
			time.Sleep(2 * time.Millisecond)
		}
	}))
	defer probeSrv.Close()

	probe.SetSpeedtestV2RunnerForTest(nil)
	probe.SetAllowLoopbackCFSMForTest(true)
	t.Cleanup(func() {
		probe.SetAllowLoopbackCFSMForTest(false)
		probe.SetManagedSingBoxDownloadOverrideForTest("", nil)
	})
	t.Setenv("ROUTEHELM_SINGBOX_BIN", "")
	t.Setenv("PATH", t.TempDir())

	paths, err := config.ResolveHomePathsAt(t.TempDir())
	if err != nil {
		t.Fatalf("ResolveHomePathsAt: %v", err)
	}
	if p, src := probe.ResolveSingBoxBinary(paths.DataDir, ""); p != "" || src != "missing" {
		t.Skipf("host already provides bundled/system sing-box (%s=%s); skipping slim missing-kernel test", src, p)
	}
	deps, err := NewDeps(paths)
	if err != nil {
		t.Fatalf("NewDeps: %v", err)
	}
	defer deps.Close()

	// Configure LocalProxy.MirrorURL pointing to our local httptest mirror (zero live internet).
	lp := deps.Config.Get().LocalProxy
	lp.MirrorURL = mirrorSrv.URL + "/"
	if _, _, err := deps.Config.UpdateLocalProxyWithRev(lp); err != nil {
		t.Fatalf("UpdateLocalProxyWithRev: %v", err)
	}

	fastTimings := probe.SpeedtestEngineTimings{
		PingCount:           6,
		PingCadence:         5 * time.Millisecond,
		PingTimeout:         1 * time.Second,
		SampleInterval:      15 * time.Millisecond,
		WarmupSamples:       2,
		ReportWindowSamples: 8,
		StableWindowSamples: 5,
		StableHoldSamples:   4,
		StableBandRatio:     0.25,
		MinBandwidthSamples: 8,
		MaxBandwidthSamples: 14,
		LoadedPingCadence:   30 * time.Millisecond,
		MaxLoadedPings:      4,
	}

	compileStub := func(_ context.Context, socksPort int, _ string, _ net.IP) ([]byte, []string, error) {
		return []byte(fmt.Sprintf(`{"inbounds":[{"type":"socks","listen":"127.0.0.1","listen_port":%d}]}`, socksPort)), nil, nil
	}

	// 1. Tampered archive MUST fail closed on SHA-256 verification and leave no binary on disk.
	serveTampered.Store(true)
	_, err = deps.SpeedtestSvc.RunAdHocProtocolSpeedtest(context.Background(), probe.SpeedtestV2Request{
		NodeID:         "slim-node-1",
		NodeName:       "Slim-AdHoc-VLESS",
		Protocol:       "vless",
		EntryServer:    "127.0.0.1",
		TargetGroup:    probe.SpeedtestTargetCustom,
		CustomProbeURL: probeSrv.URL + "/probe",
		Timings:        &fastTimings,
		CompileConfig:  compileStub,
	})
	if err == nil || !errors.Is(err, probe.ErrManagedSingBoxMissing) {
		t.Fatalf("expected ErrManagedSingBoxMissing on tampered slim download, got %v", err)
	}
	if _, statErr := os.Stat(probe.ManagedSingBoxPath(paths.DataDir)); !os.IsNotExist(statErr) {
		t.Fatalf("tampered download must not leave sing-box binary on disk")
	}

	// 2. Valid archive triggers automatic download + SHA-256 verification into <DataDir>/workspace/bin/
	//    and executes the real isolated SOCKS5 speedtest end-to-end.
	serveTampered.Store(false)
	archiveHits.Store(0)
	res, err := deps.SpeedtestSvc.RunAdHocProtocolSpeedtest(context.Background(), probe.SpeedtestV2Request{
		NodeID:         "slim-node-1",
		NodeName:       "Slim-AdHoc-VLESS",
		Protocol:       "vless",
		EntryServer:    "127.0.0.1",
		TargetGroup:    probe.SpeedtestTargetCustom,
		CustomProbeURL: probeSrv.URL + "/probe",
		Timings:        &fastTimings,
		CompileConfig:  compileStub,
	})
	if err != nil {
		t.Fatalf("Slim RunAdHocProtocolSpeedtest failed: %v", err)
	}
	if !res.Reachable || res.SustainedDownMbps <= 0 {
		t.Fatalf("expected Reachable=true and SustainedDownMbps>0 after slim auto-download, got %+v", res)
	}
	if archiveHits.Load() != 1 {
		t.Fatalf("expected exactly 1 official sing-box archive download, got %d", archiveHits.Load())
	}
	if p, src := probe.ResolveSingBoxBinary(paths.DataDir, ""); src != "managed" || p != probe.ManagedSingBoxPath(paths.DataDir) {
		t.Fatalf("expected managed sing-box installed at %q, got (%q, %q)", probe.ManagedSingBoxPath(paths.DataDir), p, src)
	}
	if st, err := deps.ProxySvc.GetStatus(); err != nil || !st.KernelInstalled || st.KernelSource != "managed" {
		t.Fatalf("expected ProxySvc kernel status synced after speedtest auto-download, got st=%+v err=%v", st, err)
	}

	// 3. Subsequent speedtest reuses cached managed binary with ZERO extra archive downloads.
	res2, err := deps.SpeedtestSvc.RunAdHocProtocolSpeedtest(context.Background(), probe.SpeedtestV2Request{
		NodeID:         "slim-node-1",
		NodeName:       "Slim-AdHoc-VLESS",
		Protocol:       "vless",
		EntryServer:    "127.0.0.1",
		TargetGroup:    probe.SpeedtestTargetCustom,
		CustomProbeURL: probeSrv.URL + "/probe",
		Timings:        &fastTimings,
		CompileConfig:  compileStub,
	})
	if err != nil || !res2.Reachable {
		t.Fatalf("cached second slim speedtest failed: res=%+v err=%v", res2, err)
	}
	if archiveHits.Load() != 1 {
		t.Fatalf("expected 0 extra downloads on cached reuse, got total hits=%d", archiveHits.Load())
	}

	// 4. Persisted node SpeedtestService.RunSpeedtest on a fresh Slim install ALSO auto-downloads & verifies.
	paths2, err := config.ResolveHomePathsAt(t.TempDir())
	if err != nil {
		t.Fatalf("ResolveHomePathsAt paths2: %v", err)
	}
	deps2, err := NewDeps(paths2)
	if err != nil {
		t.Fatalf("NewDeps paths2: %v", err)
	}
	defer deps2.Close()

	lp2 := deps2.Config.Get().LocalProxy
	lp2.MirrorURL = mirrorSrv.URL + "/"
	if _, _, err := deps2.Config.UpdateLocalProxyWithRev(lp2); err != nil {
		t.Fatalf("UpdateLocalProxyWithRev paths2: %v", err)
	}
	nodeSec, err := deps2.VaultSvc.StoreCredential(StoreCredentialInput{
		Scope:  vault.ScopeNode,
		Label:  "Slim VLESS UUID",
		Kind:   vault.KindNodeSecret,
		Secret: `{"uuid":"6f8a0011-2233-4455-6677-8899aabbccdd"}`,
	})
	if err != nil {
		t.Fatalf("StoreCredential paths2: %v", err)
	}
	if _, err := deps2.Store.UpsertProxyNode(context.Background(), deps2.Vault, store.ProxyNodeRecord{
		ID:         "node-slim-1",
		SourceType: "manual",
		Name:       "Slim-Node-VLESS",
		Protocol:   "vless",
		Server:     "127.0.0.1",
		Port:       443,
		Region:     "HK",
		Tier:       "proxy",
		Status:     "healthy",
		SecretRef:  nodeSec.Ref,
		ConfigJSON: `{"tls":{"enabled":true,"server_name":"hk.example.com"}}`,
	}); err != nil {
		t.Fatalf("UpsertProxyNode paths2: %v", err)
	}

	// Tampered download fails closed in RunSpeedtest too.
	serveTampered.Store(true)
	tamperedDTO, err := deps2.SpeedtestSvc.RunSpeedtest(RunSpeedtestRequest{
		NodeID:         "node-slim-1",
		TargetGroup:    probe.SpeedtestTargetCustom,
		CustomProbeURL: probeSrv.URL + "/probe",
	})
	if err == nil || !errors.Is(err, probe.ErrManagedSingBoxMissing) || tamperedDTO.Reachable {
		t.Fatalf("expected RunSpeedtest to fail closed on tampered slim download, got dto=%+v err=%v", tamperedDTO, err)
	}
	if _, statErr := os.Stat(probe.ManagedSingBoxPath(paths2.DataDir)); !os.IsNotExist(statErr) {
		t.Fatalf("tampered RunSpeedtest download must not leave binary on disk")
	}

	// Valid download succeeds in RunSpeedtest and persists Reachable=true with positive throughput.
	serveTampered.Store(false)
	beforeHits := archiveHits.Load()
	runDTO, err := deps2.SpeedtestSvc.RunSpeedtest(RunSpeedtestRequest{
		NodeID:         "node-slim-1",
		TargetGroup:    probe.SpeedtestTargetCustom,
		CustomProbeURL: probeSrv.URL + "/probe",
	})
	if err != nil {
		t.Fatalf("Slim RunSpeedtest failed: %v", err)
	}
	if !runDTO.Reachable || runDTO.SustainedDownMbps <= 0 {
		t.Fatalf("expected Reachable=true and SustainedDownMbps>0 from Slim RunSpeedtest, got %+v", runDTO)
	}
	if archiveHits.Load() != beforeHits+1 {
		t.Fatalf("expected RunSpeedtest to trigger 1 official download, got delta=%d", archiveHits.Load()-beforeHits)
	}
	if p, src := probe.ResolveSingBoxBinary(paths2.DataDir, ""); src != "managed" || p != probe.ManagedSingBoxPath(paths2.DataDir) {
		t.Fatalf("expected managed sing-box in paths2, got (%q, %q)", p, src)
	}
}
