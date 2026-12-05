package probe_test

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"routehelm/internal/config"
	"routehelm/internal/probe"
	"routehelm/internal/ssh"
	"routehelm/internal/store"
	"routehelm/internal/testfixtures/sshserver"
	"routehelm/internal/vault"
)

func TestWave17Step1_EnhancedHostFactsPodmanDNSAndNatEgress(t *testing.T) {
	raw := strings.Join([]string{
		"UNAME=Linux 6.1.0-26-amd64 x86_64",
		"OS=Alpine Linux v3.20",
		"VIRT=podman",
		"SVC_MGR=openrc",
		"PRIV=root",
		"CPU=2",
		"CPU_MODEL=AMD EPYC 7763 64-Core Processor",
		"CPU_PCT=8.5",
		"MEM=64/256",
		"SWAP=12/512",
		"DISK=1048576/10485760",
		"CC=unavailable",
		"QDISC=unavailable",
		"LOCAL_IP4=10.88.0.14",
		"IP=",
		"EGRESS_V4=203.0.113.88",
		"EGRESS_V6=2001:db8::88",
		"DNS=fd91:1234:5678::1,1.1.1.1",
		"TOOLS=curl:1,wget:1,tar:1,ss:0",
		"NETDEV=1.25",
		"NAT=20000-20050",
	}, "\n")

	f := probe.ParseHostFactsOutput(raw)
	if f.Virt != "podman" || f.ServiceManager != "openrc" {
		t.Fatalf("expected podman + openrc, got virt=%q svc=%q", f.Virt, f.ServiceManager)
	}
	if f.PublicIPv4 != "203.0.113.88" || f.PublicIPv6 != "2001:db8::88" || !f.IsNatEgress || f.NetworkMode != "nat" {
		t.Fatalf("expected dual-stack NAT egress detection, got %+v", f)
	}
	if f.CPUModel != "AMD EPYC 7763 64-Core Processor" || f.SwapUsedMB != 12 || f.SwapTotalMB != 512 {
		t.Fatalf("expected CPU model & swap parsed, got %+v", f)
	}
	if len(f.DNSServers) != 2 || !strings.Contains(f.DNSWarning, "fd91:1234:5678::1") {
		t.Fatalf("expected broken ULA IPv6 DNS warning for fd91::, got servers=%v warning=%q", f.DNSServers, f.DNSWarning)
	}
	if !f.Tools["curl"] || !f.Tools["tar"] || f.Tools["ss"] {
		t.Fatalf("unexpected tools map: %+v", f.Tools)
	}
	if f.BBRStatus != "N/A (PODMAN)" {
		t.Fatalf("expected BBR N/A (PODMAN), got %q", f.BBRStatus)
	}
}

func TestWave17Step2_IPQualityPrivacyModeAndGracefulDegradation(t *testing.T) {
	cmd := probe.BuildIPQualityCommand(probe.IPQualityOptions{IPVersion: "4"})
	if !strings.Contains(cmd, " -p ") || !strings.Contains(cmd, " -4 ") || !strings.Contains(cmd, "trap ") || !strings.Contains(cmd, "rm -f") {
		t.Fatalf("expected privacy mode -p, -4 flag, and temp file cleanup trap, got %q", cmd)
	}

	// Single rate-limited risk source (Scamalytics = -1) + missing IPv6 MUST degrade cleanly without aborting!
	sampleJSON := `{
		"Head": { "IPv4": "198.51.100.42", "IPv6": "" },
		"Info": { "ASN": "AS24940", "Org": "Example ISP Ltd", "Country": "JP", "Region": "Tokyo", "City": "Tokyo" },
		"Type": { "IPType": "Native", "Usage": "Residential" },
		"Score": {
			"IPPure": 12,
			"Scamalytics": -1,
			"ipapi.is": { "score": 8, "risk": "low" }
		},
		"Blacklist": { "total": 40, "clean": 40, "listed": 0 },
		"Media": {
			"ChatGPT": { "status": "Unlocked", "region": "JP" },
			"Netflix": { "status": "Unlocked", "region": "JP" },
			"Disney+": { "status": "Blocked" }
		}
	}`
	rep, err := probe.ParseIPQualityJSON(sampleJSON)
	if err != nil {
		t.Fatalf("ParseIPQualityJSON failed: %v", err)
	}
	if !rep.PrivacyMode || rep.IPv4 != "198.51.100.42" || rep.IPType != "native" || rep.UsageType != "residential" {
		t.Fatalf("unexpected parsed IPQuality header/type: %+v", rep)
	}
	if rep.IsNative == nil || !*rep.IsNative || rep.NativeLabel != "Native" || !rep.BlacklistClean || rep.BlacklistChecked != 40 {
		t.Fatalf("unexpected UI-aligned IPQuality fields: %+v", rep)
	}
	var sawIPPureOK, sawScamDegraded bool
	for _, src := range rep.RiskSources {
		if src.Provider == "IPPure" && src.Score == 12 && !src.Degraded {
			sawIPPureOK = true
		}
		if src.Provider == "Scamalytics" && src.Degraded && src.Score == -1 {
			sawScamDegraded = true
		}
	}
	if !sawIPPureOK || !sawScamDegraded {
		t.Fatalf("expected IPPure=12 OK and Scamalytics degraded without abort, got %+v", rep.RiskSources)
	}
	if len(rep.DegradedFields) < 2 || len(rep.DegradedSources) < 2 {
		t.Fatalf("expected degradedFields/degradedSources populated for ipv6 & scamalytics, got %+v", rep.DegradedFields)
	}
	if len(rep.Unlock) != 3 {
		t.Fatalf("expected 3 unlock entries, got %+v", rep.Unlock)
	}
}

func TestWave17Step3_CFSMInstallerVaultScrubAndSSRFHeartbeat(t *testing.T) {
	const rawSecret = "cfsm-super-secret-99887766"
	script, preview, err := probe.BuildCFSMInstallScript(probe.CFSMInstallConfig{
		WorkerURL:      "https://probe.example.com",
		SecretRef:      "vault://probe/cfsm-main",
		HostLabel:      "Tokyo-NAT-01",
		Version:        "v1.1.2",
		TCPPingTargets: []string{"ct.example.com:443", "cu.example.com:443", "cm.example.com:443"},
	}, rawSecret)
	if err != nil {
		t.Fatalf("BuildCFSMInstallScript: %v", err)
	}
	if !strings.Contains(script, "cf-probe.sh") || !strings.Contains(script, "Nice=19") ||
		!strings.Contains(script, "openrc-run") || !strings.Contains(script, "CFSM_UNIDIRECTIONAL=1") ||
		!strings.Contains(script, "chmod 0600 /etc/cf-probe/env") {
		t.Fatalf("install script missing required idempotent/Nice=19/OpenRC/chmod 600 guards")
	}
	// Secret MUST NOT appear in CLI args or scrubbed preview!
	if strings.Contains(preview, rawSecret) || !strings.Contains(preview, "[VAULT_SECRET]") {
		t.Fatalf("scrubbed preview leaked raw secret or missed placeholder")
	}
	if strings.Contains(script, "-secret=") || strings.Contains(script, "--secret") {
		t.Fatalf("secret must be passed via chmod 600 env file, never CLI args")
	}

	// Reject control characters / shell injection in secret or targets
	if _, _, err := probe.BuildCFSMInstallScript(probe.CFSMInstallConfig{WorkerURL: "https://probe.example.com"}, "bad\nsecret"); err == nil {
		t.Fatalf("expected newline in secret rejected")
	}
	if _, _, err := probe.BuildCFSMInstallScript(probe.CFSMInstallConfig{WorkerURL: "https://probe.example.com", TCPPingTargets: []string{"1.1.1.1:443;id"}}, rawSecret); err == nil {
		t.Fatalf("expected shell metachar in tcpPingTargets rejected")
	}

	// SSRF-safe heartbeat verification against local httptest panel
	probe.SetAllowLoopbackCFSMForTest(false)
	panelSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"nodes":[{"id":"jp-tokyo-01","name":"Tokyo-NAT-01","lastHeartbeat":"` + time.Now().UTC().Format(time.RFC3339) + `","tcpping":{"ct":42,"cu":55,"cm":61}}]}`))
	}))
	defer panelSrv.Close()

	// Production SSRF guard MUST block loopback panel URL when allowLoopback=false!
	if _, err := probe.VerifyCFSMHeartbeat(context.Background(), nil, nil, panelSrv.URL, "jp-tokyo-01"); err == nil {
		t.Fatalf("expected SSRF guard to block loopback panel URL by default")
	}

	probe.SetAllowLoopbackCFSMForTest(true)
	t.Cleanup(func() { probe.SetAllowLoopbackCFSMForTest(false) })
	verRes, err := probe.VerifyCFSMHeartbeat(context.Background(), nil, nil, panelSrv.URL, "jp-tokyo-01")
	if err != nil || !verRes.PanelChecked || !verRes.HeartbeatFresh || verRes.CarrierLatenciesMs["CT"] != 42 || verRes.CarrierLatenciesMs["CM"] != 61 {
		t.Fatalf("VerifyCFSMHeartbeat failed: %+v (err=%v)", verRes, err)
	}
}

func TestWave17Step4_PureSingBoxDeployAndStrictMobile112Compliance(t *testing.T) {
	// 1. Server config: single-process AnyTLS+REALITY (10443) & VLESS+REALITY+Vision (11443), ipv4_only, zero s-ui
	srvJSON, err := probe.BuildSingBoxServerConfig(probe.SingBoxServerParams{
		AnyTLSPort:        10443,
		VLESSPort:         11443,
		AnyTLSPassword:    "anytls-pass-1234",
		VLESSUUID:         "11111111-2222-3333-4444-555555555555",
		RealityServer:     "www.apple.com",
		RealityPrivateKey: "PRIV_KEY_NEVER_LOGGED",
		RealityShortID:    "a1b2c3d4e5f60708",
	})
	if err != nil {
		t.Fatalf("BuildSingBoxServerConfig: %v", err)
	}
	if !strings.Contains(srvJSON, `"anytls"`) || !strings.Contains(srvJSON, `"vless"`) ||
		!strings.Contains(srvJSON, `"xtls-rprx-vision"`) || !strings.Contains(srvJSON, `"ipv4_only"`) ||
		strings.Contains(strings.ToLower(srvJSON), "s-ui") {
		t.Fatalf("unexpected pure sing-box server config: %s", srvJSON)
	}

	// 2. Idempotent installer script: preserves existing credentials.env (chmod 600), cleans fd91:: DNS, NEVER prints private_key
	instScript, err := probe.BuildSingBoxInstallScript(probe.SingBoxDeployOptions{
		AnyTLSPort:        10443,
		VLESSPort:         11443,
		RealityServer:     "www.apple.com",
		CleanBrokenULADNS: true,
	})
	if err != nil {
		t.Fatalf("BuildSingBoxInstallScript: %v", err)
	}
	if !strings.Contains(instScript, `if [ -f "$CRED_FILE" ]; then . "$CRED_FILE"; fi`) ||
		!strings.Contains(instScript, `chmod 0600 "$CRED_FILE"`) ||
		!strings.Contains(instScript, `sing-box check -c /etc/sing-box/config.json`) ||
		!strings.Contains(instScript, `openrc-run`) ||
		!strings.Contains(instScript, `resolv.conf`) {
		t.Fatalf("install script missing idempotent credential reuse, chmod 600, check, OpenRC, or DNS cleanup")
	}
	// Summary printf line must NOT emit REALITY_PRIVATE_KEY
	lastLine := instScript[strings.LastIndex(strings.TrimSpace(instScript), "\n")+1:]
	if strings.Contains(lastLine, "REALITY_PRIVATE_KEY") || strings.Contains(lastLine, "ANYTLS_PASSWORD") {
		t.Fatalf("summary output line leaked private key or password: %s", lastLine)
	}

	// 3. Strict sing-box 1.12+ Mobile & Desktop Client Bundle!
	bundle, err := probe.BuildSingBoxClientBundle(probe.SingBoxClientBundleRequest{
		NodeName:         "Tokyo-Edge",
		PublicHost:       "203.0.113.88",
		VLESSPort:        21443,
		AnyTLSPort:       20443,
		VLESSUUID:        "11111111-2222-3333-4444-555555555555",
		AnyTLSPassword:   "anytls-pass-1234",
		RealityServer:    "www.apple.com",
		RealityPublicKey: "PUBKEY_X25519_TEST",
		RealityShortID:   "a1b2c3d4e5f60708",
	})
	if err != nil {
		t.Fatalf("BuildSingBoxClientBundle: %v", err)
	}
	if bundle.RecommendedPrimary != "vless" || bundle.MobileMTU != 1400 {
		t.Fatalf("expected primary=vless & mobileMtu=1400, got %+v", bundle)
	}
	if !strings.HasPrefix(bundle.VLESSURI, "vless://") || !strings.Contains(bundle.VLESSURI, "flow=xtls-rprx-vision") || !strings.Contains(bundle.VLESSURI, "pbk=PUBKEY_X25519_TEST") {
		t.Fatalf("unexpected VLESS URI: %s", bundle.VLESSURI)
	}
	if !strings.HasPrefix(bundle.AnyTLSURI, "anytls://") || !strings.Contains(bundle.AnyTLSURI, "sni=www.apple.com") {
		t.Fatalf("unexpected AnyTLS URI: %s", bundle.AnyTLSURI)
	}
	// CRITICAL sing-box 1.12+ invariant: NEVER emit "detour": "direct" in mobile or desktop config!
	if strings.Contains(bundle.MobileConfigJSON, `"detour": "direct"`) || strings.Contains(bundle.DesktopConfigJSON, `"detour": "direct"`) {
		t.Fatalf("FORBIDDEN sing-box 1.12+ violation: emitted detour:direct!\n%s", bundle.MobileConfigJSON)
	}
	// CRITICAL mobile invariant: tun-in MUST lock mtu: 1400 and default proxy outbound MUST be vless-vision!
	var mobParsed map[string]any
	if err := json.Unmarshal([]byte(bundle.MobileConfigJSON), &mobParsed); err != nil {
		t.Fatalf("invalid mobile JSON: %v", err)
	}
	inbounds := mobParsed["inbounds"].([]any)
	tunIn := inbounds[0].(map[string]any)
	if tunIn["type"] != "tun" || int(tunIn["mtu"].(float64)) != 1400 {
		t.Fatalf("expected mobile tun-in mtu=1400, got %+v", tunIn)
	}
	outbounds := mobParsed["outbounds"].([]any)
	sel := outbounds[0].(map[string]any)
	if sel["default"] != "vless-vision" {
		t.Fatalf("expected default primary outbound vless-vision, got %+v", sel)
	}
}

func TestWave17Step5_IsolatedSpeedtestAndIncrementalProbeMerge(t *testing.T) {
	// 1. Step ⑤ Mock Runner proving NIC path self-proof & VLESS recommendation + artifact rows
	probe.SetSpeedtestRunnerForTest(func(_ context.Context, nicName string, localIP net.IP, tgt probe.SpeedtestProtocolTarget, _ string, _ int64, _ int) probe.SpeedtestProtocolResult {
		if tgt.Protocol == "vless" {
			return probe.SpeedtestProtocolResult{Protocol: "vless", Host: tgt.Host, Port: tgt.Port, Reachable: true, TTFBMs: 38, SingleStreamMbps: 185.4, ConcurrentMbps: 412.6}
		}
		return probe.SpeedtestProtocolResult{Protocol: "anytls", Host: tgt.Host, Port: tgt.Port, Reachable: true, TTFBMs: 41, SingleStreamMbps: 140.2, ConcurrentMbps: 360.0}
	})
	t.Cleanup(func() { probe.SetSpeedtestRunnerForTest(nil) })

	rep, err := probe.RunProtocolQuickSpeedtest(context.Background(), probe.SpeedtestV1Request{
		HostID: "jp-tokyo-01",
		Protocols: []probe.SpeedtestProtocolTarget{
			{Protocol: "vless", Host: "203.0.113.88", Port: 11443},
			{Protocol: "anytls", Host: "203.0.113.88", Port: 10443},
		},
	})
	if err != nil {
		t.Fatalf("RunProtocolQuickSpeedtest mock: %v", err)
	}
	if rep.RunnerMode != "mock" || rep.RecommendedProto != "vless" || len(rep.Results) != 2 || len(rep.Protocols) != 2 {
		t.Fatalf("unexpected speedtest report: %+v", rep)
	}
	if rows := probe.SpeedtestRowsForArtifact(rep); len(rows) != 2 || rows[0]["recommended"] != true {
		t.Fatalf("unexpected speedtest artifact rows: %+v", rows)
	}

	// 2. Graceful TCP fallback when local sing-box binary is absent (against local TCP listener)
	probe.SetSpeedtestRunnerForTest(nil)
	t.Setenv("ROUTEHELM_SINGBOX_BIN", filepath.Join(t.TempDir(), "nonexistent-sing-box"))
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	defer ln.Close()
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			_ = c.Close()
		}
	}()
	tcpPort := ln.Addr().(*net.TCPAddr).Port
	fbRep, err := probe.RunProtocolQuickSpeedtest(context.Background(), probe.SpeedtestV1Request{
		HostID:    "jp-tokyo-01",
		Protocols: []probe.SpeedtestProtocolTarget{{Protocol: "vless", Host: "127.0.0.1", Port: tcpPort}},
	})
	if err != nil || len(fbRep.Results) != 1 || !fbRep.Results[0].Reachable || fbRep.Results[0].TTFBMs < 1 {
		t.Fatalf("expected graceful TCP fallback reachable, got %+v (err=%v)", fbRep, err)
	}

	// 3. Incremental hosts.probe_json merge across Step ①② RunReadOnlyAudit + Step ④ protocolDeploy + Step ⑤ speedtest!
	home := t.TempDir()
	st, err := store.Open(filepath.Join(home, "routehelm.db"))
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	defer st.Close()
	key := make([]byte, 32)
	for i := range key {
		key[i] = byte(i + 55)
	}
	v, err := vault.OpenWithKey(st.DB(), key)
	if err != nil {
		t.Fatalf("vault.OpenWithKey: %v", err)
	}
	cfg, _ := config.NewManager(filepath.Join(home, "settings.json"))
	sshSrv, err := sshserver.NewServer(t.TempDir())
	if err != nil {
		t.Fatalf("sshserver.NewServer: %v", err)
	}
	defer sshSrv.Close()
	pwMeta, _ := v.Store(context.Background(), vault.ScopeSSH, "JP PW", vault.KindSSHPassword, vault.SecretPayload{Secret: sshserver.DefaultTestPassword, Username: "root"})
	ctx := context.Background()
	if err := st.UpsertHost(ctx, store.HostRecord{
		ID:       "jp-tokyo-01",
		Name:     "JP-Tokyo-01",
		Host:     "127.0.0.1",
		Port:     sshSrv.Port("jp-tokyo-01"),
		Username: "root",
		CredRef:  pwMeta.Ref,
	}); err != nil {
		t.Fatalf("UpsertHost: %v", err)
	}
	sshMgr := ssh.NewManager(st, v, cfg, nil, nil)
	defer sshMgr.CloseAll()

	// Seed existing protocolDeploy & speedtest dimensions FIRST
	if _, err := st.MergeHostProbeDimensions(ctx, v, "jp-tokyo-01", "", -1, "", map[string]any{
		"protocolDeploy": map[string]any{"version": "1.14.3", "recommendedPrimary": "vless"},
		"speedtest":      map[string]any{"recommendedProto": "vless", "summary": "seeded-speedtest"},
	}, 0); err != nil {
		t.Fatalf("seed dimensions: %v", err)
	}

	// Run Step ①+② RunReadOnlyAudit (must NOT overwrite protocolDeploy or speedtest!)
	t.Setenv("ROUTEHELM_IPQUALITY_CMD", `echo '__RH_IPQ_START__{"Head":{"IPv4":"198.51.100.77"},"Info":{"ASN":"AS24940","Org":"DemoNet"},"Type":{"IPType":"Native","Usage":"ISP"},"Score":{"IPPure":10,"Scamalytics":-1},"Blacklist":{"total":20,"clean":20,"listed":0}}__RH_IPQ_END__'`)
	snap, err := probe.RunReadOnlyAudit(ctx, sshMgr, st, "jp-tokyo-01", "")
	if err != nil || snap.IPQuality == nil || snap.DirectProbe == nil {
		t.Fatalf("RunReadOnlyAudit failed: snap=%+v err=%v", snap, err)
	}
	if snap.ProtocolDeploy == nil || snap.ProtocolDeploy.Version != "1.14.3" {
		t.Fatalf("RunReadOnlyAudit clobbered pre-existing protocolDeploy! snap=%+v", snap)
	}
	if snap.Speedtest == nil || snap.Speedtest.Summary != "seeded-speedtest" {
		t.Fatalf("RunReadOnlyAudit clobbered pre-existing speedtest! snap=%+v", snap)
	}

	// Verify persisted hosts.probe_json contains ALL 5 dimensions simultaneously!
	savedHost, _ := st.GetHost(ctx, "jp-tokyo-01")
	var persisted map[string]any
	if err := json.Unmarshal([]byte(savedHost.ProbeJSON), &persisted); err != nil {
		t.Fatalf("unmarshal persisted probe_json: %v", err)
	}
	for _, dim := range []string{"hostfacts", "directProbe", "ipQuality", "protocolDeploy", "speedtest"} {
		if _, exists := persisted[dim]; !exists {
			t.Fatalf("expected dimension %q preserved in hosts.probe_json, got keys=%v", dim, persisted)
		}
	}

	// 4. Review Hardening: CFSM OpenRC/fallback must NOT shell-source /etc/cf-probe/env (safe with spaces & $(id)),
	// and RunProtocolQuickSpeedtest must block SSRF metadata probeUrl!
	cfScript, _, err := probe.BuildCFSMInstallScript(probe.CFSMInstallConfig{
		WorkerURL: "https://monitor.example.com/ingest",
		HostLabel: "Tokyo Node $(id)",
	}, "cfsm-secret-val")
	if err != nil {
		t.Fatalf("BuildCFSMInstallScript: %v", err)
	}
	if strings.Contains(cfScript, ". /etc/cf-probe/env") {
		t.Fatalf("CFSM script must not shell-source /etc/cf-probe/env (command injection via HostLabel/secret)")
	}
	if !strings.Contains(cfScript, "while IFS='=' read -r k v") {
		t.Fatalf("expected non-evaluating IFS='=' read loop in CFSM OpenRC/fallback script")
	}
	if _, serr := probe.RunProtocolQuickSpeedtest(ctx, probe.SpeedtestV1Request{
		HostID:    "jp-tokyo-01",
		ProbeURL:  "http://169.254.169.254/latest/meta-data/",
		Protocols: []probe.SpeedtestProtocolTarget{{Protocol: "vless", Host: "203.0.113.10", Port: 11443}},
	}); serr == nil {
		t.Fatalf("expected SSRF metadata probeUrl blocked by RunProtocolQuickSpeedtest")
	}

	// 5. Wave 2B Host Preview Hardening: parallel zero-write POSIX egress check & progressive stage callbacks
	factsScript := probe.HostFactsProbeScript()
	if !strings.Contains(factsScript, "printf 'EGRESS_V4=%s\\n'") ||
		!strings.Contains(factsScript, "printf 'EGRESS_V6=%s\\n'") ||
		!strings.Contains(factsScript, "wait") ||
		strings.Contains(factsScript, "/tmp/") {
		t.Fatalf("expected parallel zero-write POSIX EGRESS_V4/EGRESS_V6 subshells with wait and zero /tmp writes, got:\n%s", factsScript)
	}
	var seenStages []string
	progSnap, progErr := probe.RunReadOnlyAuditWithProgress(ctx, sshMgr, st, "jp-tokyo-01", "", func(stage string, partial probe.ProbeSnapshot) {
		seenStages = append(seenStages, stage)
		if stage == "direct_and_facts" && partial.Facts.OS == "" {
			t.Errorf("expected Stage 1 direct_and_facts snapshot to carry HostFacts.OS")
		}
	})
	if progErr != nil || progSnap.IPQuality == nil {
		t.Fatalf("RunReadOnlyAuditWithProgress failed: snap=%+v err=%v", progSnap, progErr)
	}
	if len(seenStages) < 2 || seenStages[0] != "direct_and_facts" || seenStages[1] != "ip_quality" {
		t.Fatalf("expected progressive stages [direct_and_facts, ip_quality], got %v", seenStages)
	}
	if progSnap.Speedtest == nil || progSnap.Speedtest.Summary != "seeded-speedtest" {
		t.Fatalf("RunReadOnlyAuditWithProgress clobbered pre-existing speedtest: %+v", progSnap.Speedtest)
	}
}
