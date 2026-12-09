package flow

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/crypto/curve25519"
)

func TestDeriveRealityPublicKeyAndJSONCParse(t *testing.T) {
	var priv [32]byte
	if _, err := rand.Read(priv[:]); err != nil {
		t.Fatalf("rand.Read: %v", err)
	}
	wantPub, err := curve25519.X25519(priv[:], curve25519.Basepoint)
	if err != nil {
		t.Fatalf("curve25519.X25519: %v", err)
	}
	privB64 := base64.RawURLEncoding.EncodeToString(priv[:])
	wantPubB64 := base64.RawURLEncoding.EncodeToString(wantPub)

	gotPubB64, err := DeriveRealityPublicKey(privB64)
	if err != nil {
		t.Fatalf("DeriveRealityPublicKey: %v", err)
	}
	if gotPubB64 != wantPubB64 {
		t.Fatalf("expected public key %q, got %q", wantPubB64, gotPubB64)
	}

	rawJSONC := []byte(`{
	  // Hand-edited secondhand VPS sing-box config with JSONC comments
	  "inbounds": [
	    {
	      "type": "vless",
	      "tag": "vless-in",
	      "listen_port": 443,
	      "users": [{ "uuid": "8d1f77a0-1234-4abc-9def-001122334455", "flow": "xtls-rprx-vision" }],
	      "tls": {
	        "enabled": true,
	        "server_name": "www.microsoft.com",
	        /* server stores private_key ONLY */
	        "reality": {
	          "enabled": true,
	          "private_key": "` + privB64 + `",
	          "short_id": ["6a9f00bc"]
	        }
	      }
	    }
	  ]
	}`)

	parsed, err := ParseExistingSingBoxConfig(rawJSONC)
	if err != nil {
		t.Fatalf("ParseExistingSingBoxConfig: %v", err)
	}
	if !parsed.HasReusableEndpoint() {
		t.Fatalf("expected HasReusableEndpoint()=true, got %+v", parsed)
	}
	if parsed.VLESSPort != 443 || parsed.RealityServer != "www.microsoft.com" || parsed.RealityShortID != "6a9f00bc" || parsed.RealityPublicKey != wantPubB64 {
		t.Fatalf("unexpected parsed config: %+v", parsed)
	}
	if !strings.Contains(parsed.ProtocolSummary, "VLESS + Reality :443 (sni: www.microsoft.com)") {
		t.Fatalf("unexpected protocolSummary %q", parsed.ProtocolSummary)
	}

	// Ensure JSON serialization NEVER leaks UUID or private_key!
	marshaled, _ := json.Marshal(parsed)
	if strings.Contains(string(marshaled), "8d1f77a0-1234") || strings.Contains(string(marshaled), privB64) {
		t.Fatalf("secret leaked in JSON serialization: %s", string(marshaled))
	}
}

func TestAllocateNATSafePorts(t *testing.T) {
	vp, ap, err := AllocateNATSafePorts("30100-30120", 0, 0)
	if err != nil {
		t.Fatalf("AllocateNATSafePorts auto: %v", err)
	}
	if vp < 30100 || vp > 30120 || ap < 30100 || ap > 30120 || vp == ap {
		t.Fatalf("expected distinct ports inside 30100-30120, got vless=%d anytls=%d", vp, ap)
	}

	if _, _, err := AllocateNATSafePorts("30100-30120", 11443, 0); err == nil {
		t.Fatalf("expected error when explicit port 11443 is outside NAT range 30100-30120")
	}
}

type mockRunbookProbes struct {
	activeConc atomic.Int32
	maxConc    atomic.Int32
}

func (p *mockRunbookProbes) RunManagedSingBoxSpeedtest(_ context.Context, req ManagedSpeedtestRequest) (ManagedSpeedtestResult, error) {
	cur := p.activeConc.Add(1)
	for {
		old := p.maxConc.Load()
		if cur <= old || p.maxConc.CompareAndSwap(old, cur) {
			break
		}
	}
	time.Sleep(35 * time.Millisecond)
	p.activeConc.Add(-1)

	return ManagedSpeedtestResult{
		Reachable:          true,
		RecommendedPrimary: "vless",
		PhysicalNIC:        "Intel I225-V",
		TunBypassVerified:  true,
		DownloadMbps:       612.4,
		LatencyMs:          34,
		SpeedTag:           "高速",
		VLESSURI:           "vless://redacted@" + req.PublicHost,
		Summary:            "本机物理网卡直连测速完成: 612.4 Mbps / 34 ms",
	}, nil
}

func (p *mockRunbookProbes) VerifyCFSMMonitorHeartbeat(_ context.Context, _ CFSMVerifyRequest) (CFSMVerifyResult, error) {
	return CFSMVerifyResult{Online: true}, nil
}

func TestVPSOnboardingStateReconcileReuseRollbackAndMutex(t *testing.T) {
	ctx := context.Background()
	repo, err := NewRepo(t.TempDir())
	if err != nil {
		t.Fatalf("NewRepo: %v", err)
	}
	det, err := repo.MaterializeTemplate(TemplateVPSOnboarding, "vps-onboarding", "", true)
	if err != nil {
		t.Fatalf("MaterializeTemplate(vps-onboarding): %v", err)
	}

	var priv [32]byte
	_, _ = rand.Read(priv[:])
	privB64 := base64.RawURLEncoding.EncodeToString(priv[:])

	existingConfig := []byte(`{
	  "inbounds": [{
	    "type": "vless",
	    "listen_port": 443,
	    "users": [{"uuid": "11111111-2222-3333-4444-555555555555"}],
	    "tls": {
	      "enabled": true,
	      "server_name": "www.microsoft.com",
	      "reality": {"enabled": true, "private_key": "` + privB64 + `", "short_id": ["abcd1234"]}
	    }
	  }]
	}`)

	var rolledBack atomic.Bool
	sshMock := newMemSSHPort(func(_ context.Context, hostID, cmd string, files map[string][]byte, _ func(string, string)) (SSHExecResult, error) {
		switch {
		case strings.Contains(cmd, "INSTALLED="):
			files[hostID+":/etc/sing-box/config.json"] = existingConfig
			return SSHExecResult{
				Stdout:   "INSTALLED=true\nRUNNING=true\nVERSION=1.10.1\nBIN=/usr/local/bin/sing-box\nCFG=/etc/sing-box/config.json\n",
				ExitCode: 0,
			}, nil
		case strings.Contains(cmd, "cp -f /etc/sing-box/config.snapshot.json /etc/sing-box/config.json"):
			rolledBack.Store(true)
			return SSHExecResult{ExitCode: 0}, nil
		case strings.Contains(cmd, "01-inspect"):
			outPath := extractExportVar(cmd, "RH_OUTPUT_FILE")
			if outPath != "" {
				files[hostID+":"+outPath] = []byte(`{"summary":"Debian 12 · 2C/2GB · systemd · BBR","data":{"os":"Debian 12","serviceManager":"systemd","publicIpv4":"103.214.16.9"}}`)
			}
			return SSHExecResult{Stdout: "[01-inspect] ok\n", ExitCode: 0}, nil
		case strings.Contains(cmd, "02-ip-quality"):
			outPath := extractExportVar(cmd, "RH_OUTPUT_FILE")
			if outPath != "" {
				files[hostID+":"+outPath] = []byte(`{"summary":"HK · 原生IP · 风险=4","data":{"country":"HK","fraudScore":4}}`)
			}
			return SSHExecResult{Stdout: "[02-ip-quality] ok\n", ExitCode: 0}, nil
		case strings.Contains(cmd, "./run.sh"):
			// Provisioning run inside 03-reconcile-singbox reinstall
			secPath := extractExportVar(cmd, "RH_SECRETS_FILE")
			outPath := extractExportVar(cmd, "RH_OUTPUT_FILE")
			if secPath != "" {
				files[hostID+":"+secPath] = []byte(`{"vless_uuid":"99999999-8888-7777-6666-555555555555","anytls_password":"reinstalled_pass_secret"}`)
			}
			if outPath != "" {
				files[hostID+":"+outPath] = []byte(`{"summary":"sing-box v1.14.3 已启动","data":{"publicHost":"103.214.16.9","vlessPort":11443,"vlessPublicPort":11443,"anytlsPort":10443,"anytlsPublicPort":10443,"realityServer":"www.apple.com","realityPublicKey":"pub_new","shortId":"01020304"}}`)
			}
			return SSHExecResult{Stdout: "[03-reconcile-singbox] deployed\n", ExitCode: 0}, nil
		default:
			return SSHExecResult{ExitCode: 0}, nil
		}
	})

	storeMock := newMemFlowStore()
	vaultMock := newMemVault()
	hostsMock := newMemHostPort(
		HostInfo{ID: "hk-01", Name: "hk-bgp-01", Host: "103.214.16.9", Port: 22, Username: "root"},
		HostInfo{ID: "hk-02", Name: "hk-bgp-02", Host: "103.214.16.10", Port: 22, Username: "root"},
	)
	probesMock := &mockRunbookProbes{}

	var preflightOK atomic.Bool
	preflightOK.Store(true)

	runner := NewRunner(RunnerDeps{
		Repo:   repo,
		Store:  storeMock,
		SSH:    sshMock,
		Vault:  vaultMock,
		Hosts:  hostsMock,
		Probes: probesMock,
		ExternalPreflightFn: func(_ context.Context, _ string, _ int) bool {
			return preflightOK.Load()
		},
	})
	_, _ = runner.TrustFlowWithMeta(ctx, "vps-onboarding", det.Summary.CodeDigest, TrustedByBuiltinTemplate, TrustModeDigest, AppActorTemplate)

	// 1. Auto mode on secondhand HK VPS -> pauses cleanly at Step 3 with waiting_choice!
	res1, err := runner.Execute(ctx, RunOptions{
		Slug:                      "vps-onboarding",
		HostIDs:                   []string{"hk-01"},
		AllowBuiltinTemplateTrust: true,
	})
	if err != nil {
		t.Fatalf("Execute auto failed: %v", err)
	}
	if res1.Run.Status != RunStatusWaitingChoice || res1.Hosts["hk-01"].Status != RunStatusWaitingChoice {
		t.Fatalf("expected waiting_choice on existing sing-box, got run=%s host=%+v", res1.Run.Status, res1.Hosts["hk-01"])
	}
	if len(res1.Hosts["hk-01"].Steps) != 3 || res1.Hosts["hk-01"].Steps[2].Status != StepStatusWaitingChoice {
		t.Fatalf("expected 3 steps ending in waiting_choice, got %+v", res1.Hosts["hk-01"].Steps)
	}

	// 2. Resume from Step 3 with choice="reuse" -> reuses Steps 1 & 2 checkpoints and completes Step 4 speedtest!
	resReuse, err := runner.Execute(ctx, RunOptions{
		Slug:                      "vps-onboarding",
		RetryRunID:                res1.Run.ID,
		StartFromStepID:           "03-reconcile-singbox",
		Params:                    map[string]any{"reconcile_action": "reuse"},
		AllowBuiltinTemplateTrust: true,
	})
	if err != nil {
		t.Fatalf("Execute reuse failed: %v", err)
	}
	if resReuse.Run.Status != RunStatusSucceeded || !resReuse.ReusedPrior {
		t.Fatalf("expected succeeded + ReusedPrior=true on reuse, got %+v", resReuse)
	}
	if len(resReuse.Hosts["hk-01"].PriorSteps) != 2 {
		t.Fatalf("expected 2 PriorSteps (01-inspect & 02-ip-quality) preserved, got %d", len(resReuse.Hosts["hk-01"].PriorSteps))
	}

	// 3. Reinstall when external port pre-flight fails -> automatically rolls back config.snapshot.json!
	preflightOK.Store(false)
	resRollback, err := runner.Execute(ctx, RunOptions{
		Slug:                      "vps-onboarding",
		HostIDs:                   []string{"hk-01"},
		StartFromStepID:           "03-reconcile-singbox",
		Params:                    map[string]any{"reconcile_action": "reinstall"},
		AllowBuiltinTemplateTrust: true,
	})
	if err != nil {
		t.Fatalf("Execute reinstall rollback returned unexpected err: %v", err)
	}
	if resRollback.Run.Status != RunStatusFailed || !rolledBack.Load() {
		t.Fatalf("expected automatic snapshot rollback on failed external preflight, got rolledBack=%v res=%+v", rolledBack.Load(), resRollback)
	}

	// 4. Parallel 2-host unattended run -> localNICMu strictly serializes Step 4 speedtests (maxConc == 1)!
	preflightOK.Store(true)
	resPar, err := runner.Execute(ctx, RunOptions{
		Slug:                      "vps-onboarding",
		HostIDs:                   []string{"hk-01", "hk-02"},
		Params:                    map[string]any{"reconcile_action": "unattended"},
		AllowBuiltinTemplateTrust: true,
	})
	if err != nil || resPar.Run.Status != RunStatusSucceeded {
		t.Fatalf("parallel unattended run failed: err=%v res=%+v", err, resPar)
	}
	if gotMax := probesMock.maxConc.Load(); gotMax != 1 {
		t.Fatalf("expected localNICMu to serialize concurrent Step 4 speedtests (maxConc=1), got maxConc=%d", gotMax)
	}
}

func extractExportVar(script, key string) string {
	prefix := "export " + key + "="
	for _, line := range strings.Split(script, "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, prefix) {
			val := strings.TrimPrefix(line, prefix)
			return strings.Trim(val, "'\"")
		}
	}
	return ""
}

func TestRunbookKernelDirectExecHostFactsSingleStepAndDiagnostics(t *testing.T) {
	ctx := context.Background()
	repo, err := NewRepo(t.TempDir())
	if err != nil {
		t.Fatalf("NewRepo: %v", err)
	}

	// 1. Template metadata & default vps-onboarding title hygiene (zero banned jargon).
	banned := []string{"VPS", "物理网卡", "HostFacts", "HITL", "n8n", "验货", "金丝雀", "硬熔断", "积木", "落盘"}
	for _, tpl := range ListTemplates() {
		for _, bad := range banned {
			if strings.Contains(tpl.Name, bad) || strings.Contains(tpl.Description, bad) {
				t.Fatalf("template %s leaked banned jargon %q: name=%q desc=%q", tpl.ID, bad, tpl.Name, tpl.Description)
			}
		}
	}
	det, err := repo.MaterializeTemplate(TemplateVPSOnboarding, "vps-onboarding", "", true)
	if err != nil {
		t.Fatalf("MaterializeTemplate(vps-onboarding): %v", err)
	}
	if det.Summary.Name != "节点上线与测速" {
		t.Fatalf("expected clean default vps-onboarding title '节点上线与测速', got %q", det.Summary.Name)
	}

	// Capture env vars injected into every remote step across single-step execution (01 -> 02 -> 03 -> 04)
	// WITHOUT EVER calling TrustFlow (zero code-review / UntrustedFlowError gate!).
	capturedEnv := make(map[string]map[string]string)
	var failStep3Systemctl atomic.Bool
	sshMock := newMemSSHPort(func(_ context.Context, hostID, cmd string, files map[string][]byte, _ func(string, string)) (SSHExecResult, error) {
		stepID := extractExportVar(cmd, "RH_STEP_ID")
		if stepID != "" {
			capturedEnv[stepID] = map[string]string{
				"RH_FACTS_OS":           extractExportVar(cmd, "RH_FACTS_OS"),
				"RH_FACTS_ARCH":         extractExportVar(cmd, "RH_FACTS_ARCH"),
				"RH_FACTS_INIT":         extractExportVar(cmd, "RH_FACTS_INIT"),
				"RH_FACTS_BBR":          extractExportVar(cmd, "RH_FACTS_BBR"),
				"RH_FACTS_NETWORK_MODE": extractExportVar(cmd, "RH_FACTS_NETWORK_MODE"),
				"RH_FACTS_PORT_RANGE":   extractExportVar(cmd, "RH_FACTS_PORT_RANGE"),
				"RH_FACTS_PUBLIC_IP":    extractExportVar(cmd, "RH_FACTS_PUBLIC_IP"),
			}
		}
		switch {
		case strings.Contains(cmd, "INSTALLED="):
			// Clean Alpine host: no existing sing-box
			return SSHExecResult{Stdout: "INSTALLED=false\nRUNNING=false\n", ExitCode: 0}, nil
		case stepID == "01-inspect":
			outPath := extractExportVar(cmd, "RH_OUTPUT_FILE")
			if outPath != "" {
				files[hostID+":"+outPath] = []byte(`{
					"summary": "Alpine Linux 3.21 · 1C/512MB · openrc · NAT 30100-30120",
					"data": {
						"os": "Alpine Linux 3.21",
						"arch": "x86_64",
						"serviceManager": "openrc",
						"initSystem": "openrc",
						"bbrStatus": "bbr",
						"networkMode": "nat",
						"portRange": "30100-30120",
						"publicIpv4": "198.51.100.42",
						"publicIp": "198.51.100.42",
						"isNatEgress": true
					}
				}`)
			}
			return SSHExecResult{Stdout: "[01-inspect] ok\n", ExitCode: 0}, nil
		case stepID == "02-ip-quality":
			outPath := extractExportVar(cmd, "RH_OUTPUT_FILE")
			if outPath != "" {
				files[hostID+":"+outPath] = []byte(`{
					"summary": "SG · 原生IP · 风险=3",
					"data": {
						"country": "SG",
						"org": "Singtel",
						"isp": "Singtel",
						"lineType": "原生IP",
						"fraudScore": 3,
						"riskLevel": "低风险"
					}
				}`)
			}
			return SSHExecResult{Stdout: "[02-ip-quality] ok\n", ExitCode: 0}, nil
		case strings.Contains(cmd, "./run.sh"):
			if failStep3Systemctl.Load() {
				return SSHExecResult{
					Stderr:   "sh: systemctl: not found\nfailed to enable sing-box.service",
					ExitCode: 127,
				}, nil
			}
			secPath := extractExportVar(cmd, "RH_SECRETS_FILE")
			outPath := extractExportVar(cmd, "RH_OUTPUT_FILE")
			if secPath != "" {
				files[hostID+":"+secPath] = []byte(`{"vless_uuid":"aaaaaaaa-bbbb-4ccc-8ddd-eeeeeeeeeeee","anytls_password":"alpine_nat_secret_pass"}`)
			}
			if outPath != "" {
				files[hostID+":"+outPath] = []byte(`{"summary":"sing-box v1.14.3 已启动","data":{"publicHost":"198.51.100.42","vlessPort":30100,"vlessPublicPort":30100,"anytlsPort":30101,"anytlsPublicPort":30101,"realityServer":"www.apple.com","realityPublicKey":"PUB_ALPINE","shortId":"11223344"}}`)
			}
			return SSHExecResult{Stdout: "[03-reconcile-singbox] deployed on openrc\n", ExitCode: 0}, nil
		default:
			return SSHExecResult{ExitCode: 0}, nil
		}
	})

	storeMock := newMemFlowStore()
	vaultMock := newMemVault()
	hostsMock := newMemHostPort(
		HostInfo{
			ID:          "sg-nat-01",
			Name:        "SG-NAT-01",
			Host:        "198.51.100.42",
			Port:        2222,
			Username:    "root",
			NetworkMode: "nat",
			PortRange:   "30100-30120",
		},
	)
	probesMock := &mockRunbookProbes{}
	runner := NewRunner(RunnerDeps{
		Repo:   repo,
		Store:  storeMock,
		SSH:    sshMock,
		Vault:  vaultMock,
		Hosts:  hostsMock,
		Probes: probesMock,
	})

	// Step 01 single-step (WITHOUT trusting flow first!) -> succeeds directly & seeds HostFacts!
	r1, err := runner.Execute(ctx, RunOptions{
		Slug:       "vps-onboarding",
		HostIDs:    []string{"sg-nat-01"},
		OnlyStepID: "01-inspect",
	})
	if err != nil || r1.Run.Status != RunStatusSucceeded {
		t.Fatalf("single-step 01-inspect failed: err=%v res=%+v", err, r1)
	}
	if gotInit := toStringValue(r1.Hosts["sg-nat-01"].HostFacts["serviceManager"]); gotInit != "openrc" {
		t.Fatalf("expected HostFacts.serviceManager=openrc after 01-inspect, got %+v", r1.Hosts["sg-nat-01"].HostFacts)
	}

	// Step 02 single-step -> MUST preserve PriorSteps=[01-inspect] AND inject RH_FACTS_* from 01-inspect!
	r2, err := runner.Execute(ctx, RunOptions{
		Slug:       "vps-onboarding",
		HostIDs:    []string{"sg-nat-01"},
		OnlyStepID: "02-ip-quality",
	})
	if err != nil || r2.Run.Status != RunStatusSucceeded {
		t.Fatalf("single-step 02-ip-quality failed: err=%v res=%+v", err, r2)
	}
	if len(r2.Hosts["sg-nat-01"].PriorSteps) != 1 || r2.Hosts["sg-nat-01"].PriorSteps[0].StepID != "01-inspect" {
		t.Fatalf("expected PriorSteps=[01-inspect] on single-step 02, got %+v", r2.Hosts["sg-nat-01"].PriorSteps)
	}
	env2 := capturedEnv["02-ip-quality"]
	if env2["RH_FACTS_OS"] != "Alpine Linux 3.21" || env2["RH_FACTS_ARCH"] != "x86_64" || env2["RH_FACTS_INIT"] != "openrc" ||
		env2["RH_FACTS_BBR"] != "bbr" || env2["RH_FACTS_NETWORK_MODE"] != "nat" || env2["RH_FACTS_PORT_RANGE"] != "30100-30120" || env2["RH_FACTS_PUBLIC_IP"] != "198.51.100.42" {
		t.Fatalf("step 02 missing shared RH_FACTS_* env vars from 01-inspect blackboard: %+v", env2)
	}

	// Step 03 failure on Alpine/OpenRC systemctl -> MUST attach context-aware diagnostics (fixNote + pure 7-bit ASCII suggestedDiff + hostFacts)!
	failStep3Systemctl.Store(true)
	r3Fail, err := runner.Execute(ctx, RunOptions{
		Slug:       "vps-onboarding",
		HostIDs:    []string{"sg-nat-01"},
		OnlyStepID: "03-reconcile-singbox",
	})
	if err != nil {
		t.Fatalf("single-step 03 failure returned unexpected top-level err: %v", err)
	}
	if r3Fail.Run.Status != RunStatusFailed {
		t.Fatalf("expected failed run status on systemctl error, got %+v", r3Fail.Run)
	}
	diag := r3Fail.Hosts["sg-nat-01"].Diagnostics
	if diag == nil {
		t.Fatalf("expected HostRunResult.Diagnostics populated on failed step 03")
	}
	fixNote := toStringValue(diag["fixNote"])
	suggestedDiff := toStringValue(diag["suggestedDiff"])
	if !strings.Contains(fixNote, "Alpine") || !strings.Contains(fixNote, "openrc") || !strings.Contains(fixNote, "30100-30120") {
		t.Fatalf("expected context-aware fixNote grounded in Alpine/openrc/NAT range, got %q", fixNote)
	}
	if !strings.Contains(suggestedDiff, "rc-service") || !strings.Contains(suggestedDiff, "30100") {
		t.Fatalf("expected OpenRC + NAT suggestedDiff, got %q", suggestedDiff)
	}
	for _, r := range suggestedDiff {
		if r != '\t' && r != '\n' && r != '\r' && (r < 0x20 || r > 0x7e) {
			t.Fatalf("suggestedDiff MUST be strict 7-bit ASCII, found rune %U in %q", r, suggestedDiff)
		}
	}
	if diagFacts, ok := diag["hostFacts"].(map[string]any); !ok || toStringValue(diagFacts["serviceManager"]) != "openrc" {
		t.Fatalf("expected diagnostics.hostFacts populated from HostFacts blackboard, got %+v", diag["hostFacts"])
	}

	// Step 03 single-step retry succeeds -> injects RH_FACTS_* into inline provisioning bundle & emits structured inbounds!
	failStep3Systemctl.Store(false)
	r3OK, err := runner.Execute(ctx, RunOptions{
		Slug:       "vps-onboarding",
		HostIDs:    []string{"sg-nat-01"},
		OnlyStepID: "03-reconcile-singbox",
	})
	if err != nil || r3OK.Run.Status != RunStatusSucceeded {
		t.Fatalf("single-step 03-reconcile-singbox failed: err=%v res=%+v", err, r3OK)
	}
	if len(r3OK.Hosts["sg-nat-01"].PriorSteps) != 2 {
		t.Fatalf("expected 2 PriorSteps (01 & 02) on single-step 03, got %d", len(r3OK.Hosts["sg-nat-01"].PriorSteps))
	}
	if env3 := capturedEnv["03-reconcile-singbox"]; env3["RH_FACTS_INIT"] != "openrc" || env3["RH_FACTS_PORT_RANGE"] != "30100-30120" {
		t.Fatalf("step 03 inline bundle missing RH_FACTS_* env vars: %+v", env3)
	}
	step3Out := r3OK.Hosts["sg-nat-01"].Steps[0].Output
	if toStringValue(step3Out["reconcileState"]) != "provisioned" || step3Out["inbounds"] == nil {
		t.Fatalf("expected structured reconcileState=provisioned & inbounds from step 03, got %+v", step3Out)
	}

	// Step 04 single-step -> MUST preserve ALL 3 PriorSteps (01, 02, 03), pass step 03 endpoints + vault refs,
	// AND emit structured output["speedtest"] with protocols list!
	r4, err := runner.Execute(ctx, RunOptions{
		Slug:       "vps-onboarding",
		HostIDs:    []string{"sg-nat-01"},
		OnlyStepID: "04-speedtest",
	})
	if err != nil || r4.Run.Status != RunStatusSucceeded {
		t.Fatalf("single-step 04-speedtest failed: err=%v res=%+v", err, r4)
	}
	if len(r4.Hosts["sg-nat-01"].PriorSteps) != 3 {
		t.Fatalf("expected 3 PriorSteps checkpoints (01, 02, 03) preserved on single-step 04, got %d", len(r4.Hosts["sg-nat-01"].PriorSteps))
	}
	step4Out := r4.Hosts["sg-nat-01"].Steps[0].Output
	spObj, ok := step4Out["speedtest"].(map[string]any)
	if !ok || spObj["protocols"] == nil || toStringValue(spObj["recommendedProto"]) != "vless" {
		t.Fatalf("expected clean structured speedtest output on step 04, got %+v", step4Out)
	}

	// 2. Verify additional diagnostic patterns (port conflict, curl/DNS error, permission denied) emit grounded ASCII diffs.
	state := newHostExecState(HostInfo{ID: "h1", Host: "203.0.113.5", NetworkMode: "nat", PortRange: "20000-20020"})
	state.mergeHostFacts(map[string]any{"os": "Debian 12", "serviceManager": "systemd"})
	for _, tc := range []struct {
		name     string
		stderr   string
		wantNote string
		wantDiff string
	}{
		{"port-conflict", "listen tcp :11443: bind: address already in use", "20000-20020", "vless_port: 20000"},
		{"network-curl", "curl: (6) Could not resolve host: github.com", "203.0.113.5", "curl -4 -fsSL"},
		{"perm-denied", "mkdir: cannot create directory '/etc/sing-box': Permission denied", "权限", "sudo mkdir -p /etc/sing-box"},
	} {
		d := runner.buildStepDiagnostics("03-step", 1, tc.stderr, state)
		fn := toStringValue(d["fixNote"])
		sd := toStringValue(d["suggestedDiff"])
		if !strings.Contains(fn, tc.wantNote) || !strings.Contains(sd, tc.wantDiff) {
			t.Fatalf("[%s] unexpected diagnostics: fixNote=%q suggestedDiff=%q", tc.name, fn, sd)
		}
		for _, r := range sd {
			if r != '\t' && r != '\n' && r != '\r' && (r < 0x20 || r > 0x7e) {
				t.Fatalf("[%s] suggestedDiff contains non-ASCII rune %U: %q", tc.name, r, sd)
			}
		}
	}
}

func assertNoCJK(t *testing.T, label, s string) {
	t.Helper()
	for _, r := range s {
		if r >= 0x4E00 && r <= 0x9FFF {
			t.Fatalf("%s must not contain CJK rune %U: %q", label, r, s)
		}
	}
}

func TestWaveB1RunbookReconcileHardening(t *testing.T) {
	ctx := context.Background()

	// --- K-04 / K-09 / K-10 / K-11 / K-18: Template shell script invariants ---
	t.Run("TemplateScriptsHardening", func(t *testing.T) {
		if strings.Contains(script03DeployRun, `. "$CRED_FILE"`) {
			t.Fatalf("K-04: script03DeployRun must NOT source credentials.env directly (clobbers explicit RH_PARAM_* ports/SNI)")
		}
		for _, want := range []string{
			"read_cred_key()",
			`SB_CONFIG_PATH="${RH_PARAM_SINGBOX_CONFIG_PATH:-/etc/sing-box/config.json}"`,
			`PUBLIC_HOST="${RH_FACTS_PUBLIC_IP:-${RH_HOST_ADDR:-}}"`,
			"sed_escape()",
			"json_escape()",
			`if [ -z "$ANYTLS_PORT" ] || [ "$ANYTLS_PORT" = "0" ]; then`,
		} {
			if !strings.Contains(script03DeployRun, want) {
				t.Fatalf("script03DeployRun missing expected hardened snippet %q", want)
			}
		}
		if !strings.Contains(script02IPQuality, `curl -fsS`) || !strings.Contains(script02IPQuality, `wget -qO-`) {
			t.Fatalf("K-18: script02IPQuality must fall back off -4 for IPv6-only hosts")
		}
	})

	// --- K-03: Non-reusable existing config protection (Hysteria2-only) ---
	t.Run("K03_NonReusableExistingConfigProtection", func(t *testing.T) {
		repo, err := NewRepo(t.TempDir())
		if err != nil {
			t.Fatalf("NewRepo: %v", err)
		}
		det, err := repo.MaterializeTemplate(TemplateVPSOnboarding, "vps-onboarding", "", true)
		if err != nil {
			t.Fatalf("MaterializeTemplate: %v", err)
		}

		hy2Config := []byte(`{
		  "inbounds": [{
		    "type": "hysteria2",
		    "tag": "hy2-in",
		    "listen_port": 8443,
		    "users": [{"password": "hy2-existing-password"}]
		  }]
		}`)
		var wroteOrDeployed atomic.Bool
		var rolledBack atomic.Bool
		sshMock := newMemSSHPort(func(_ context.Context, hostID, cmd string, files map[string][]byte, _ func(string, string)) (SSHExecResult, error) {
			switch {
			case strings.Contains(cmd, "INSTALLED="):
				files[hostID+":/etc/sing-box/config.json"] = hy2Config
				return SSHExecResult{
					Stdout:   "INSTALLED=true\nRUNNING=true\nVERSION=1.10.2\nBIN=/usr/local/bin/sing-box\nCFG=/etc/sing-box/config.json\n",
					ExitCode: 0,
				}, nil
			case strings.Contains(cmd, "cp -f /etc/sing-box/config.snapshot.json /etc/sing-box/config.json"):
				rolledBack.Store(true)
				return SSHExecResult{ExitCode: 0}, nil
			case strings.Contains(cmd, "./run.sh"):
				wroteOrDeployed.Store(true)
				secPath := extractExportVar(cmd, "RH_SECRETS_FILE")
				outPath := extractExportVar(cmd, "RH_OUTPUT_FILE")
				if secPath != "" {
					files[hostID+":"+secPath] = []byte(`{"vless_uuid":"11111111-2222-3333-4444-555555555555","anytls_password":"pass"}`)
				}
				if outPath != "" {
					files[hostID+":"+outPath] = []byte(`{"summary":"ok","data":{"publicHost":"103.214.16.9","vlessPort":11443,"vlessPublicPort":11443,"anytlsPort":10443,"anytlsPublicPort":10443}}`)
				}
				return SSHExecResult{ExitCode: 0}, nil
			default:
				return SSHExecResult{ExitCode: 0}, nil
			}
		})

		runner := NewRunner(RunnerDeps{
			Repo:                repo,
			Store:               newMemFlowStore(),
			SSH:                 sshMock,
			Vault:               newMemVault(),
			Hosts:               newMemHostPort(HostInfo{ID: "hy2-01", Name: "HY2-01", Host: "103.214.16.9", Port: 22, Username: "root"}),
			Probes:              &mockRunbookProbes{},
			ExternalPreflightFn: func(_ context.Context, _ string, _ int) bool { return false },
		})
		_, _ = runner.TrustFlowWithMeta(ctx, "vps-onboarding", det.Summary.CodeDigest, TrustedByBuiltinTemplate, TrustModeDigest, AppActorTemplate)

		// 1. action=reuse MUST be rejected with explicit diagnostics and NEVER deploy/overwrite!
		resReuse, err := runner.Execute(ctx, RunOptions{
			Slug:       "vps-onboarding",
			HostIDs:    []string{"hy2-01"},
			OnlyStepID: "03-reconcile-singbox",
			Params:     map[string]any{"reconcile_action": "reuse"},
		})
		if err != nil {
			t.Fatalf("unexpected top-level error on reuse rejection: %v", err)
		}
		if resReuse.Run.Status != RunStatusFailed || wroteOrDeployed.Load() {
			t.Fatalf("K-03: reuse on non-reusable config must fail without overwriting, got status=%s deployed=%v", resReuse.Run.Status, wroteOrDeployed.Load())
		}
		stepOut := resReuse.Hosts["hy2-01"].Steps[0].Output
		if toStringValue(stepOut["reconcileState"]) != "non_reusable" || stepOut["canReuseDirectly"] != false {
			t.Fatalf("K-03: expected reconcileState=non_reusable & canReuseDirectly=false, got %+v", stepOut)
		}
		diag, _ := stepOut["diagnostics"].(map[string]any)
		if toStringValue(diag["fixCode"]) != "non_reusable_existing_config" {
			t.Fatalf("K-03/P1-9: expected fixCode=non_reusable_existing_config, got %+v", diag)
		}
		assertNoCJK(t, "diagnostics.fixNoteEn", toStringValue(diag["fixNoteEn"]))

		// 2. action=unattended MUST pause safely at waiting_choice (canReuseDirectly=false) and NEVER overwrite!
		resUnatt, err := runner.Execute(ctx, RunOptions{
			Slug:       "vps-onboarding",
			HostIDs:    []string{"hy2-01"},
			OnlyStepID: "03-reconcile-singbox",
			Params:     map[string]any{"reconcile_action": "unattended"},
		})
		if err != nil {
			t.Fatalf("unexpected error on unattended pause: %v", err)
		}
		if resUnatt.Run.Status != RunStatusWaitingChoice || wroteOrDeployed.Load() {
			t.Fatalf("K-03: unattended on non-reusable config must pause at waiting_choice without overwriting, got status=%s deployed=%v", resUnatt.Run.Status, wroteOrDeployed.Load())
		}
		if resUnatt.Hosts["hy2-01"].Steps[0].Output["canReuseDirectly"] != false {
			t.Fatalf("K-03: expected canReuseDirectly=false on unattended waiting_choice, got %+v", resUnatt.Hosts["hy2-01"].Steps[0].Output)
		}

		// 3. action=reinstall snapshots the Hysteria2 config and rolls it back when external preflight fails!
		resReinstall, err := runner.Execute(ctx, RunOptions{
			Slug:       "vps-onboarding",
			HostIDs:    []string{"hy2-01"},
			OnlyStepID: "03-reconcile-singbox",
			Params:     map[string]any{"reconcile_action": "reinstall"},
		})
		if err != nil {
			t.Fatalf("unexpected top-level error on reinstall rollback: %v", err)
		}
		if resReinstall.Run.Status != RunStatusFailed || !rolledBack.Load() {
			t.Fatalf("K-03: reinstall must snapshot & rollback non-reusable active config, got status=%s rolledBack=%v", resReinstall.Run.Status, rolledBack.Load())
		}
	})

	// --- K-09: Custom config path + nohup rollback + WithoutCancel + rollback error + cleared SecretsRefs ---
	t.Run("K09_CustomConfigPathWithoutCancelRollbackErrorAndSecretsClear", func(t *testing.T) {
		repo, err := NewRepo(t.TempDir())
		if err != nil {
			t.Fatalf("NewRepo: %v", err)
		}
		_, err = repo.MaterializeTemplate(TemplateVPSOnboarding, "vps-onboarding", "", true)
		if err != nil {
			t.Fatalf("MaterializeTemplate: %v", err)
		}

		var priv [32]byte
		_, _ = rand.Read(priv[:])
		privB64 := base64.RawURLEncoding.EncodeToString(priv[:])
		customCfg := []byte(`{"inbounds":[{"type":"vless","listen_port":443,"users":[{"uuid":"11111111-2222-3333-4444-555555555555"}],"tls":{"enabled":true,"server_name":"www.microsoft.com","reality":{"enabled":true,"private_key":"` + privB64 + `","short_id":["aabbccdd"]}}}]}`)

		var sawCustomSnapshot atomic.Bool
		// Verify buildReconcileProvisionBundle injects custom-path config & credentials snapshot hooks
		bundle := buildReconcileProvisionBundle(true, "", "/usr/local/etc/sing-box/config.json")
		bundleRun := string(bundle["run.sh"])
		if !strings.Contains(bundleRun, "cp -f /usr/local/etc/sing-box/config.json /usr/local/etc/sing-box/config.snapshot.json") ||
			!strings.Contains(bundleRun, "cp -f /etc/sing-box/credentials.env /usr/local/etc/sing-box/credentials.snapshot.env") {
			t.Fatalf("K-09: provision bundle missing custom-path config/credentials snapshot hook")
		}
		sawCustomSnapshot.Store(true)

		var sawCustomRollback atomic.Bool
		var sawNohupRestart atomic.Bool
		var sawRollbackCtxAlive atomic.Bool
		var failRollback atomic.Bool

		parentCtx, cancelParent := context.WithCancel(ctx)
		defer cancelParent()

		sshMock := newMemSSHPort(func(callCtx context.Context, hostID, cmd string, files map[string][]byte, _ func(string, string)) (SSHExecResult, error) {
			switch {
			case strings.Contains(cmd, "INSTALLED="):
				files[hostID+":/usr/local/etc/sing-box/config.json"] = customCfg
				return SSHExecResult{
					Stdout:   "INSTALLED=true\nRUNNING=true\nVERSION=1.10.0\nBIN=/usr/local/bin/sing-box\nCFG=/usr/local/etc/sing-box/config.json\n",
					ExitCode: 0,
				}, nil
			case strings.Contains(cmd, "cp -f /usr/local/etc/sing-box/config.json /usr/local/etc/sing-box/config.snapshot.json"):
				sawCustomSnapshot.Store(true)
				return SSHExecResult{ExitCode: 0}, nil
			case strings.Contains(cmd, "cp -f /usr/local/etc/sing-box/config.snapshot.json /usr/local/etc/sing-box/config.json"):
				sawCustomRollback.Store(true)
				if strings.Contains(cmd, "nohup") && strings.Contains(cmd, "/usr/local/etc/sing-box/config.json") {
					sawNohupRestart.Store(true)
				}
				if callCtx.Err() == nil {
					sawRollbackCtxAlive.Store(true)
				}
				if failRollback.Load() {
					return SSHExecResult{Stderr: "disk full", ExitCode: 1}, errors.New("rollback ssh failure")
				}
				return SSHExecResult{ExitCode: 0}, nil
			case strings.Contains(cmd, "./run.sh"):
				if extractExportVar(cmd, "RH_PARAM_SINGBOX_CONFIG_PATH") != "/usr/local/etc/sing-box/config.json" {
					t.Errorf("K-09: expected RH_PARAM_SINGBOX_CONFIG_PATH=/usr/local/etc/sing-box/config.json, got %q", extractExportVar(cmd, "RH_PARAM_SINGBOX_CONFIG_PATH"))
				}
				secPath := extractExportVar(cmd, "RH_SECRETS_FILE")
				outPath := extractExportVar(cmd, "RH_OUTPUT_FILE")
				if secPath != "" {
					files[hostID+":"+secPath] = []byte(`{"vless_uuid":"99999999-8888-7777-6666-555555555555","anytls_password":"should_be_cleared"}`)
				}
				if outPath != "" {
					files[hostID+":"+outPath] = []byte(`{"summary":"ok","data":{"publicHost":"103.214.16.9","vlessPort":11443,"vlessPublicPort":11443,"anytlsPort":10443,"anytlsPublicPort":10443}}`)
				}
				return SSHExecResult{ExitCode: 0}, nil
			default:
				return SSHExecResult{ExitCode: 0}, nil
			}
		})

		runner := NewRunner(RunnerDeps{
			Repo:   repo,
			Store:  newMemFlowStore(),
			SSH:    sshMock,
			Vault:  newMemVault(),
			Hosts:  newMemHostPort(HostInfo{ID: "cust-01", Name: "Cust-01", Host: "103.214.16.9", Port: 22, Username: "root"}),
			Probes: &mockRunbookProbes{},
			ExternalPreflightFn: func(_ context.Context, _ string, _ int) bool {
				// Simulate parent ctx cancellation right as preflight fails -> WithoutCancel must still run rollback!
				cancelParent()
				return false
			},
		})

		res1, err := runner.Execute(parentCtx, RunOptions{
			Slug:       "vps-onboarding",
			HostIDs:    []string{"cust-01"},
			OnlyStepID: "03-reconcile-singbox",
			Params:     map[string]any{"reconcile_action": "reinstall"},
		})
		if err != nil {
			t.Fatalf("Execute custom rollback err: %v", err)
		}
		if !sawCustomSnapshot.Load() || !sawCustomRollback.Load() || !sawNohupRestart.Load() || !sawRollbackCtxAlive.Load() {
			t.Fatalf("K-09: expected custom snapshot/rollback/nohup/WithoutCancel, got snap=%v rb=%v nohup=%v ctxAlive=%v",
				sawCustomSnapshot.Load(), sawCustomRollback.Load(), sawNohupRestart.Load(), sawRollbackCtxAlive.Load())
		}
		stepRec := res1.Hosts["cust-01"].Steps[0]
		if len(stepRec.SecretsRefs) != 0 {
			t.Fatalf("K-09: failed/rolled-back reinstall must clear SecretsRefs, got %+v", stepRec.SecretsRefs)
		}
		if stepRec.Output["rolledBack"] != true {
			t.Fatalf("K-09: expected rolledBack=true when rollback succeeds, got %+v", stepRec.Output)
		}

		// Now verify rollback failure reports rolledBack=false + rollbackError!
		failRollback.Store(true)
		runner2 := NewRunner(RunnerDeps{
			Repo:                repo,
			Store:               newMemFlowStore(),
			SSH:                 sshMock,
			Vault:               newMemVault(),
			Hosts:               newMemHostPort(HostInfo{ID: "cust-01", Name: "Cust-01", Host: "103.214.16.9", Port: 22, Username: "root"}),
			Probes:              &mockRunbookProbes{},
			ExternalPreflightFn: func(_ context.Context, _ string, _ int) bool { return false },
		})
		res2, err := runner2.Execute(ctx, RunOptions{
			Slug:       "vps-onboarding",
			HostIDs:    []string{"cust-01"},
			OnlyStepID: "03-reconcile-singbox",
			Params:     map[string]any{"reconcile_action": "reinstall"},
		})
		if err != nil {
			t.Fatalf("Execute rollback-failure err: %v", err)
		}
		out2 := res2.Hosts["cust-01"].Steps[0].Output
		if out2["rolledBack"] != false || !strings.Contains(toStringValue(out2["rollbackError"]), "rollback ssh failure") {
			t.Fatalf("K-09: rollback failure must set rolledBack=false and populate rollbackError, got %+v", out2)
		}
	})

	// --- K-10: 1-port NAT VLESS-only deployment ---
	t.Run("K10_SinglePortNATVLESSOnly", func(t *testing.T) {
		vp, ap, err := AllocateNATSafePorts("30100-30100", 0, 0)
		if err != nil || vp != 30100 || ap != 0 {
			t.Fatalf("K-10: expected AllocateNATSafePorts('30100-30100')=(30100, 0, nil), got (%d, %d, %v)", vp, ap, err)
		}

		repo, err := NewRepo(t.TempDir())
		if err != nil {
			t.Fatalf("NewRepo: %v", err)
		}
		_, _ = repo.MaterializeTemplate(TemplateVPSOnboarding, "vps-onboarding", "", true)

		var gotVlessParam, gotAnytlsParam string
		sshMock := newMemSSHPort(func(_ context.Context, hostID, cmd string, files map[string][]byte, _ func(string, string)) (SSHExecResult, error) {
			switch {
			case strings.Contains(cmd, "INSTALLED="):
				return SSHExecResult{Stdout: "INSTALLED=false\nRUNNING=false\n", ExitCode: 0}, nil
			case strings.Contains(cmd, "./run.sh"):
				gotVlessParam = extractExportVar(cmd, "RH_PARAM_VLESS_PORT")
				gotAnytlsParam = extractExportVar(cmd, "RH_PARAM_ANYTLS_PORT")
				secPath := extractExportVar(cmd, "RH_SECRETS_FILE")
				outPath := extractExportVar(cmd, "RH_OUTPUT_FILE")
				if secPath != "" {
					files[hostID+":"+secPath] = []byte(`{"vless_uuid":"aaaaaaaa-bbbb-4ccc-8ddd-eeeeeeeeeeee"}`)
				}
				if outPath != "" {
					files[hostID+":"+outPath] = []byte(`{"summary":"VLESS-only ready","data":{"publicHost":"198.51.100.7","vlessPort":30100,"vlessPublicPort":30100,"anytlsPort":0,"anytlsPublicPort":0,"realityServer":"www.apple.com","realityPublicKey":"PUB1","shortId":"01020304"}}`)
				}
				return SSHExecResult{ExitCode: 0}, nil
			default:
				return SSHExecResult{ExitCode: 0}, nil
			}
		})

		runner := NewRunner(RunnerDeps{
			Repo:   repo,
			Store:  newMemFlowStore(),
			SSH:    sshMock,
			Vault:  newMemVault(),
			Hosts:  newMemHostPort(HostInfo{ID: "nat1", Name: "NAT-1Port", Host: "198.51.100.7", Port: 2222, Username: "root", NetworkMode: "nat", PortRange: "30100-30100"}),
			Probes: &mockRunbookProbes{},
		})
		// Default fresh deploy (protocols=anytls) on 1-port NAT assigns 30100 to AnyTLS-Reality!
		resAny, err := runner.Execute(ctx, RunOptions{
			Slug:       "vps-onboarding",
			HostIDs:    []string{"nat1"},
			OnlyStepID: "03-reconcile-singbox",
		})
		if err != nil || resAny.Run.Status != RunStatusSucceeded {
			t.Fatalf("default anytls 1-port NAT step failed: err=%v res=%+v", err, resAny)
		}
		if gotAnytlsParam != "30100" || gotVlessParam != "0" {
			t.Fatalf("expected default protocols=anytls on 1-port NAT to pass ANYTLS=30100 & VLESS=0, got anytls=%q vless=%q", gotAnytlsParam, gotVlessParam)
		}

		// When dual TCP protocols (anytls,vless) are requested on 1-port NAT, gracefully degrades to 1 protocol on port 30100!
		res, err := runner.Execute(ctx, RunOptions{
			Slug:       "vps-onboarding",
			HostIDs:    []string{"nat1"},
			OnlyStepID: "03-reconcile-singbox",
			Params:     map[string]any{"protocols": "anytls,vless"},
		})
		if err != nil || res.Run.Status != RunStatusSucceeded {
			t.Fatalf("K-10: 1-port NAT VLESS-only step failed: err=%v res=%+v", err, res)
		}
		if gotVlessParam != "30100" || gotAnytlsParam != "0" {
			t.Fatalf("K-10: expected RH_PARAM_VLESS_PORT=30100 & RH_PARAM_ANYTLS_PORT=0, got vless=%q anytls=%q", gotVlessParam, gotAnytlsParam)
		}
		stepOut := res.Hosts["nat1"].Steps[0].Output
		inbs, ok := stepOut["inbounds"].([]SingBoxInboundSummary)
		if !ok || len(inbs) != 1 || inbs[0].Type != "vless" || inbs[0].ListenPort != 30100 {
			t.Fatalf("K-10: expected single VLESS inbound on port 30100, got %+v", stepOut["inbounds"])
		}
	})

	// --- K-15: Stale prior-step guard when a newer run failed or paused at prerequisite step ---
	t.Run("K15_StalePriorStepBackfillGuard", func(t *testing.T) {
		repo, err := NewRepo(t.TempDir())
		if err != nil {
			t.Fatalf("NewRepo: %v", err)
		}
		_, _ = repo.MaterializeTemplate(TemplateVPSOnboarding, "vps-onboarding", "", true)
		storeMock := newMemFlowStore()

		// Seed older succeeded run A (steps 01..03 succeeded) and newer failed run B (step 03 failed).
		_ = storeMock.CreateRun(ctx, FlowRunRecord{ID: "run-old", Slug: "vps-onboarding", Status: RunStatusSucceeded, CreatedAt: "2026-12-01T00:00:00Z"})
		_ = storeMock.RecordRunStep(ctx, FlowRunStepRecord{
			RunID: "run-old", Slug: "vps-onboarding", HostID: "hk-1", StepID: "01-inspect", StepIndex: 0, Status: StepStatusSucceeded,
			Output: map[string]any{"data": map[string]any{"os": "Debian 12"}},
		})
		_ = storeMock.RecordRunStep(ctx, FlowRunStepRecord{
			RunID: "run-old", Slug: "vps-onboarding", HostID: "hk-1", StepID: "02-ip-quality", StepIndex: 1, Status: StepStatusSucceeded,
			Output: map[string]any{"data": map[string]any{"country": "HK"}},
		})
		_ = storeMock.RecordRunStep(ctx, FlowRunStepRecord{
			RunID: "run-old", Slug: "vps-onboarding", HostID: "hk-1", StepID: "03-reconcile-singbox", StepIndex: 2, Status: StepStatusSucceeded,
			Output:      map[string]any{"data": map[string]any{"publicHost": "103.214.16.9", "vlessPort": 11443}},
			SecretsRefs: map[string]string{"vless_uuid": "vault://flow/stale"},
		})

		// Newer run B failed at 03-reconcile-singbox
		_ = storeMock.CreateRun(ctx, FlowRunRecord{ID: "run-new-fail", Slug: "vps-onboarding", Status: RunStatusFailed, CreatedAt: "2026-12-02T00:00:00Z"})
		_ = storeMock.RecordRunStep(ctx, FlowRunStepRecord{
			RunID: "run-new-fail", Slug: "vps-onboarding", HostID: "hk-1", StepID: "03-reconcile-singbox", StepIndex: 2, Status: StepStatusFailed,
			Summary: "reinstall failed",
		})

		runner := NewRunner(RunnerDeps{
			Repo:   repo,
			Store:  storeMock,
			SSH:    newMemSSHPort(nil),
			Vault:  newMemVault(),
			Hosts:  newMemHostPort(HostInfo{ID: "hk-1", Name: "HK-1", Host: "103.214.16.9", Port: 22, Username: "root"}),
			Probes: &mockRunbookProbes{},
		})

		if _, err := runner.Execute(ctx, RunOptions{
			Slug:       "vps-onboarding",
			HostIDs:    []string{"hk-1"},
			OnlyStepID: "04-speedtest",
		}); err == nil || !strings.Contains(err.Error(), "03-reconcile-singbox") {
			t.Fatalf("K-15: expected prerequisite error blocking stale backfill after newer failed step 03, got %v", err)
		}

		// Also verify newer waiting_choice at step 03 blocks stale backfill!
		_ = storeMock.CreateRun(ctx, FlowRunRecord{ID: "run-new-wait", Slug: "vps-onboarding", Status: RunStatusWaitingChoice, CreatedAt: "2026-12-03T00:00:00Z"})
		_ = storeMock.RecordRunStep(ctx, FlowRunStepRecord{
			RunID: "run-new-wait", Slug: "vps-onboarding", HostID: "hk-1", StepID: "03-reconcile-singbox", StepIndex: 2, Status: StepStatusWaitingChoice,
			Summary: "waiting choice",
		})
		if _, err := runner.Execute(ctx, RunOptions{
			Slug:       "vps-onboarding",
			HostIDs:    []string{"hk-1"},
			OnlyStepID: "04-speedtest",
		}); err == nil || !strings.Contains(err.Error(), "waiting_choice") {
			t.Fatalf("K-15: expected prerequisite error blocking stale backfill after newer waiting_choice step 03, got %v", err)
		}
	})

	// --- K-16: Cancellable lockHostCtx + acquireLocalNICCtx + ref-counted hostLocks cleanup ---
	t.Run("K16_CancellableLocksAndMapCleanup", func(t *testing.T) {
		runner := NewRunner(RunnerDeps{})

		unlockHost, err := runner.lockHostCtx(ctx, "h-busy")
		if err != nil {
			t.Fatalf("lockHostCtx initial: %v", err)
		}
		cCtx, cancel := context.WithCancel(ctx)
		cancel()
		if _, err := runner.lockHostCtx(cCtx, "h-busy"); !errors.Is(err, context.Canceled) {
			t.Fatalf("K-16: expected context.Canceled on contended lockHostCtx, got %v", err)
		}
		unlockHost()

		runner.mu.Lock()
		remLocks := len(runner.hostLocks)
		runner.mu.Unlock()
		if remLocks != 0 {
			t.Fatalf("K-16: expected hostLocks map cleaned up after unlock, got %d entries", remLocks)
		}

		unlockNIC, err := runner.acquireLocalNICCtx(ctx, nil)
		if err != nil {
			t.Fatalf("acquireLocalNICCtx initial: %v", err)
		}
		if _, err := runner.acquireLocalNICCtx(cCtx, nil); !errors.Is(err, context.Canceled) {
			t.Fatalf("K-16: expected context.Canceled on contended acquireLocalNICCtx, got %v", err)
		}
		unlockNIC()
	})

	// --- K-17 / K-19 / P1-9: Speedtest schema parity, HostFacts Vault scrubbing, English diagnostics ---
	t.Run("K17_K19_P1_9_SpeedtestFactsScrubAndEnglishDiagnostics", func(t *testing.T) {
		sp := buildStructuredSpeedtestOutput(ManagedSpeedtestResult{
			Reachable:          true,
			RecommendedPrimary: "vless",
			DownloadMbps:       540.5,
			LatencyMs:          32,
			Protocols: []map[string]any{
				{"name": "vless", "reachable": true, "singleStreamMbps": 210.2, "concurrentMbps": 540.5, "ttfbMs": 32},
				{"name": "anytls", "reachable": true, "singleMbps": 195.0, "multiMbps": 498.4, "latencyMs": 36},
			},
		}, 443, 8443)
		rows, ok := sp["protocols"].([]map[string]any)
		if !ok || len(rows) != 2 {
			t.Fatalf("K-17: expected 2 normalized protocol rows, got %+v", sp["protocols"])
		}
		for i, row := range rows {
			for _, key := range []string{"singleMbps", "singleStreamMbps", "multiMbps", "concurrentMbps", "ttfbMs", "latencyMs"} {
				if row[key] == nil {
					t.Fatalf("K-17: protocol row %d missing dual-alias key %q: %+v", i, key, row)
				}
			}
		}

		// K-19: Vault secret in host.update_facts MUST be scrubbed before entering HostFacts blackboard!
		vMock := newMemVault()
		const secretToken = "SUPER_SECRET_HOSTFACT_TOKEN_99"
		_, _ = vMock.StoreFlowSecret(ctx, "flow", "k19-secret", secretToken)
		st := newHostExecState(HostInfo{ID: "h1", Host: "203.0.113.5"})
		st.mergeHostFactsFromEffects([]StepEffect{{
			Type: EffectHostUpdateFacts,
			Payload: map[string]any{
				"os":    "Debian 12",
				"notes": "leak=" + secretToken,
			},
		}}, nil, vMock)
		if strings.Contains(toStringValue(st.hostFacts["notes"]), secretToken) {
			t.Fatalf("K-19: host.update_facts leaked secret into HostFacts blackboard: %+v", st.hostFacts)
		}

		// P1-9: Every diagnostic branch emits structured fixCode + pure-English fixNoteEn (0 CJK).
		runner := NewRunner(RunnerDeps{})
		st.mergeHostFacts(map[string]any{"os": "Alpine Linux 3.21", "serviceManager": "openrc", "portRange": "20000-20020"})
		for _, tc := range []struct {
			stderr   string
			wantCode string
		}{
			{"sh: systemctl: not found", "missing_systemctl_non_systemd"},
			{"listen tcp :11443: bind: address already in use", "port_conflict_or_nat_range"},
			{"curl: (6) Could not resolve host: github.com", "network_or_dns_failure"},
			{"mkdir: cannot create directory '/etc/sing-box': Permission denied", "permission_denied"},
			{"existing sing-box config has no reusable VLESS/AnyTLS credentials", "non_reusable_existing_config"},
			{"unexpected boom", "step_failed_generic"},
		} {
			d := runner.buildStepDiagnostics("03-reconcile-singbox", 1, tc.stderr, st)
			if gotCode := toStringValue(d["fixCode"]); gotCode != tc.wantCode {
				t.Fatalf("P1-9: stderr=%q expected fixCode=%q, got %q", tc.stderr, tc.wantCode, gotCode)
			}
			en := toStringValue(d["fixNoteEn"])
			if strings.TrimSpace(en) == "" {
				t.Fatalf("P1-9: stderr=%q produced empty fixNoteEn", tc.stderr)
			}
			assertNoCJK(t, "fixNoteEn("+tc.wantCode+")", en)
		}
	})
}

func TestNATPublicHostExplicitPortMappingAndStep4Diagnostics(t *testing.T) {
	// 1. NAT container host with SNAT egress IP != inbound SSH/NAT host MUST dial state.host.Host.
	natState := newHostExecState(HostInfo{
		ID:          "vps_nat_1",
		Name:        "SG-NAT-Container",
		Host:        "154.49.152.2",
		Port:        20020,
		NetworkMode: "",
	})
	natState.mergeHostFacts(map[string]any{
		"isNatEgress": true,
		"networkMode": "nat",
		"publicIpv4":  "64.120.92.167",
		"publicIp":    "64.120.92.167",
	})
	if got := resolveEndpointPublicHost(nil, natState); got != "154.49.152.2" {
		t.Fatalf("NAT host should dial inbound host 154.49.152.2 (not SNAT egress 64.120.92.167), got %q", got)
	}
	if got := resolveEndpointPublicHost(map[string]any{"public_host": "custom.nat.example"}, natState); got != "custom.nat.example" {
		t.Fatalf("explicit public_host override failed, got %q", got)
	}

	// 2. Dedicated IP host prefers detected publicIpv4.
	dedState := newHostExecState(HostInfo{
		ID:          "vps_ded_1",
		Name:        "HK-Dedicated",
		Host:        "hk.example.com",
		Port:        22,
		NetworkMode: "dedicated",
	})
	dedState.mergeHostFacts(map[string]any{
		"isNatEgress": false,
		"publicIpv4":  "203.0.113.10",
	})
	if got := resolveEndpointPublicHost(nil, dedState); got != "203.0.113.10" {
		t.Fatalf("dedicated host should prefer detected publicIpv4 203.0.113.10, got %q", got)
	}

	// 3. Explicit EXT→INT / EXT->INT port mapping parser.
	portSpec := "22083→10443(AnyTLS) / 28431→11443(VLESS) / 44939->22(SSH)"
	if got := parseExplicitMappedPublicPort(portSpec, 10443); got != 22083 {
		t.Fatalf("expected AnyTLS mapped port 22083, got %d", got)
	}
	if got := parseExplicitMappedPublicPort(portSpec, 11443); got != 28431 {
		t.Fatalf("expected VLESS mapped port 28431, got %d", got)
	}
	if got := parseExplicitMappedPublicPort(portSpec, 12443); got != 0 {
		t.Fatalf("expected unmapped port 0, got %d", got)
	}

	// 4. Step 4 local speedtest failure diagnostics (NAT, dedicated, missing binary) + pure-English fixNoteEn.
	runner := NewRunner(RunnerDeps{})
	natDiag := runner.buildStepDiagnostics("04-speedtest", 1, "[speedtest] ANYTLS 154.49.152.2:10443 -> FAIL | general SOCKS server failure", natState)
	if got := toStringValue(natDiag["fixCode"]); got != "speedtest_nat_port_unreachable" {
		t.Fatalf("expected speedtest_nat_port_unreachable, got %q (%+v)", got, natDiag)
	}
	if toStringValue(natDiag["suggestedDiff"]) != "" {
		t.Fatalf("expected empty suggestedDiff for local speedtest NAT failure, got %q", natDiag["suggestedDiff"])
	}
	assertNoCJK(t, "fixNoteEn(speedtest_nat_port_unreachable)", toStringValue(natDiag["fixNoteEn"]))

	dedDiag := runner.buildStepDiagnostics("04-speedtest", 1, "[speedtest] ANYTLS 203.0.113.10:10443 -> FAIL | connection refused", dedState)
	if got := toStringValue(dedDiag["fixCode"]); got != "speedtest_unreachable" {
		t.Fatalf("expected speedtest_unreachable, got %q (%+v)", got, dedDiag)
	}
	assertNoCJK(t, "fixNoteEn(speedtest_unreachable)", toStringValue(dedDiag["fixNoteEn"]))

	missDiag := runner.buildStepDiagnostics("04-speedtest", 1, "managed sing-box binary missing: expected at /tmp/sing-box", dedState)
	if got := toStringValue(missDiag["fixCode"]); got != "speedtest_singbox_missing" {
		t.Fatalf("expected speedtest_singbox_missing, got %q (%+v)", got, missDiag)
	}
	assertNoCJK(t, "fixNoteEn(speedtest_singbox_missing)", toStringValue(missDiag["fixNoteEn"]))
}
