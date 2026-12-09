package app

import (
	"context"
	"net"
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
