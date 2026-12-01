package workflow_test

import (
	"context"
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"routehelm/internal/config"
	"routehelm/internal/probe"
	"routehelm/internal/store"
	"routehelm/internal/testfixtures/sshserver"
	"routehelm/internal/vault"
	"routehelm/internal/workflow"
)

type stubProbeHubPort struct {
	endpoint string
	token    string
	ok       bool
}

func (s stubProbeHubPort) ResolveHostProbeInjection(_ context.Context, _ string) (string, string, bool) {
	return s.endpoint, s.token, s.ok
}

type stubSubscriptionPort struct {
	calledProfile string
	calledSyncExt bool
	result        map[string]any
	err           error
}

func (s *stubSubscriptionPort) SyncAndPublishForWorkflow(_ context.Context, profileID string, syncExternalSources bool) (map[string]any, error) {
	s.calledProfile = profileID
	s.calledSyncExt = syncExternalSources
	return s.result, s.err
}

func TestWave24ZeroFakeOfficialScriptsAndRealEngineExecution(t *testing.T) {
	ctx := context.Background()
	mgr, st, v, srv, hostID, logChunks, logMu := setupWave23WorkflowHarness(t)

	// 1. Assert ALL 6 official capabilities contain ZERO fake echo/printf placeholders and ZERO banned jargon.
	bannedFakeTokens := []string{
		`"rttMs":42`,
		`e3b0c44298fc1c149afbf4c8996fb924`,
		`echo '{"installed":true`,
		`printf '{"version":"1.14.3","anytlsPort":%s`,
	}
	bannedJargon := []string{"VPS", "HITL", "Schema", "物理网卡", "积木", "金丝雀", "HostFacts", "落盘", "验货", "PRD", "n8n"}
	officials := workflow.OfficialCustomNodes()
	if len(officials) != 6 {
		t.Fatalf("expected 6 official custom nodes, got %d", len(officials))
	}
	for _, cn := range officials {
		if cn.Runner.Source == nil {
			t.Fatalf("official node %s missing runner source", cn.ID)
		}
		for _, tok := range bannedFakeTokens {
			if strings.Contains(cn.Runner.Source.InlineScript, tok) {
				t.Fatalf("official node %s still contains fake placeholder %q", cn.ID, tok)
			}
		}
		for _, ban := range bannedJargon {
			if strings.Contains(cn.Name, ban) || strings.Contains(cn.Description, ban) {
				t.Fatalf("official node %s contains banned jargon %q", cn.ID, ban)
			}
		}
	}

	// 2. official.host.facts uses exact probe.HostFactsProbeScript() and parses real HostFacts via TestStep.
	factsDef, _ := workflow.OfficialCustomNodeDefault("official.host.facts")
	if factsDef.Runner.Source.InlineScript != probe.HostFactsProbeScript() {
		t.Fatalf("official.host.facts InlineScript must equal probe.HostFactsProbeScript()")
	}
	factsRes, err := mgr.TestStep(ctx, workflow.TestStepRequest{
		Node: workflow.Node{
			ID:           "s_facts",
			Type:         workflow.CustomNodeType,
			CustomNodeID: "official.host.facts",
			HostID:       hostID,
			Label:        "Collect Host Profile",
		},
	})
	if err != nil || factsRes.Status != "completed" {
		t.Fatalf("official.host.facts TestStep failed: %+v (%v)", factsRes, err)
	}
	if factsRes.Output["os"] == "" || factsRes.Output["zeroWrite"] != true {
		t.Fatalf("expected real parsed HostFacts output, got %+v", factsRes.Output)
	}

	// 3. official.ip.quality executes real probe.RunIPQuality in privacy mode (-p) with graceful fallback.
	ipqRes, err := mgr.TestStep(ctx, workflow.TestStepRequest{
		Node: workflow.Node{
			ID:           "s_ipq",
			Type:         workflow.CustomNodeType,
			CustomNodeID: "official.ip.quality",
			HostID:       hostID,
			Label:        "Check IP Quality",
			Config:       map[string]any{"ipVersion": "4"},
		},
	})
	if err != nil || ipqRes.Status != "completed" {
		t.Fatalf("official.ip.quality TestStep failed: %+v (%v)", ipqRes, err)
	}
	if ipqRes.Output["privacyMode"] != true {
		t.Fatalf("expected privacyMode=true from real probe.RunIPQuality, got %+v", ipqRes.Output)
	}

	// 4. Wave 26: official.probe.cfsm with unconfigured ProbeHub MUST block explicitly unless skipProbeIfUnready=true,
	//    with skipProbeIfUnready=true skips & tags 待装探针, and with configured ProbeHub executes real script with zero secret leak!
	cfsmNode := workflow.Node{
		ID:           "s_cfsm",
		Type:         workflow.CustomNodeType,
		CustomNodeID: "official.probe.cfsm",
		HostID:       hostID,
		Label:        "Deploy CFSM",
	}
	cfsmGate, err := mgr.TestStep(ctx, workflow.TestStepRequest{Node: cfsmNode})
	if err != nil || cfsmGate.Status != "waiting_approval" || cfsmGate.Approval == nil {
		t.Fatalf("expected waiting_approval for write_confirm official.probe.cfsm, got %+v (%v)", cfsmGate, err)
	}
	cfsmBlocked, err := mgr.TestStep(ctx, workflow.TestStepRequest{
		Node:       cfsmNode,
		Confirmed:  true,
		ApprovalID: cfsmGate.Approval.ApprovalID,
	})
	if err != nil || cfsmBlocked.Status != "failed" || cfsmBlocked.Output["probeHubUnready"] != true {
		t.Fatalf("expected unconfigured cfsm without skipProbeIfUnready to block explicitly, got %+v (%v)", cfsmBlocked, err)
	}
	cfsmSkipNode := cfsmNode
	cfsmSkipNode.Config = map[string]any{"skipProbeIfUnready": true}
	cfsmSkipGate, _ := mgr.TestStep(ctx, workflow.TestStepRequest{Node: cfsmSkipNode})
	cfsmSkipped, err := mgr.TestStep(ctx, workflow.TestStepRequest{
		Node:       cfsmSkipNode,
		Confirmed:  true,
		ApprovalID: cfsmSkipGate.Approval.ApprovalID,
	})
	if err != nil || cfsmSkipped.Status != "completed" {
		t.Fatalf("cfsm explicit skipProbeIfUnready failed: %+v (%v)", cfsmSkipped, err)
	}
	if cfsmSkipped.Output["installed"] != false || cfsmSkipped.Output["skipped"] != true || cfsmSkipped.Output["probeStatus"] != "skipped_pending_probe" {
		t.Fatalf("expected explicit skip cfsm to report installed=false, skipped=true, probeStatus=skipped_pending_probe, got %+v", cfsmSkipped.Output)
	}

	const rawHubSecret = "rh-cfsm-super-secret-write-token-8888"
	mgr.SetProbeHubPort(stubProbeHubPort{
		endpoint: "https://hub.routehelm.example/api/report",
		token:    rawHubSecret,
		ok:       true,
	})
	cfsmGate2, _ := mgr.TestStep(ctx, workflow.TestStepRequest{Node: cfsmNode})
	cfsmRun, err := mgr.TestStep(ctx, workflow.TestStepRequest{
		Node:       cfsmNode,
		Confirmed:  true,
		ApprovalID: cfsmGate2.Approval.ApprovalID,
	})
	if err != nil || cfsmRun.Status != "completed" {
		t.Fatalf("cfsm real deploy failed: %+v (%v)", cfsmRun, err)
	}
	if cfsmRun.Output["installed"] != true || cfsmRun.Output["skipped"] != false {
		t.Fatalf("expected cfsm installed=true, got %+v", cfsmRun.Output)
	}
	outBlob, _ := json.Marshal(cfsmRun)
	if strings.Contains(string(outBlob), rawHubSecret) {
		t.Fatalf("plaintext probe hub secret leaked in TestStep result!")
	}
	logMu.Lock()
	for _, c := range *logChunks {
		if strings.Contains(c.Chunk, rawHubSecret) {
			logMu.Unlock()
			t.Fatalf("plaintext probe hub secret leaked in workflow:step_log chunk!")
		}
	}
	logMu.Unlock()

	// 5. official.protocol.singbox runs real BuildSingBoxInstallScript & ParseSingBoxDeploySummary!
	sbNode := workflow.Node{
		ID:           "s_singbox",
		Type:         workflow.CustomNodeType,
		CustomNodeID: "official.protocol.singbox",
		HostID:       hostID,
		Label:        "Deploy sing-box",
		Config: map[string]any{
			"anytlsPort":    20443,
			"vlessPort":     21443,
			"realityServer": "www.microsoft.com",
		},
	}
	sbGate, err := mgr.TestStep(ctx, workflow.TestStepRequest{Node: sbNode})
	if err != nil || sbGate.Status != "waiting_approval" || sbGate.Approval == nil {
		t.Fatalf("expected waiting_approval for official.protocol.singbox, got %+v (%v)", sbGate, err)
	}
	sbRun, err := mgr.TestStep(ctx, workflow.TestStepRequest{
		Node:       sbNode,
		Confirmed:  true,
		ApprovalID: sbGate.Approval.ApprovalID,
	})
	if err != nil || sbRun.Status != "completed" {
		t.Fatalf("official.protocol.singbox real deploy failed: %+v (%v)", sbRun, err)
	}
	if sbRun.Output["realityServer"] != "www.microsoft.com" || sbRun.Output["configVerified"] != true || sbRun.Output["serviceActive"] != true {
		t.Fatalf("unexpected sing-box real deploy output: %+v", sbRun.Output)
	}
	if gotAny, _ := sbRun.Output["anytlsPort"].(int); gotAny != 20443 {
		if f, ok := sbRun.Output["anytlsPort"].(float64); !ok || int(f) != 20443 {
			t.Fatalf("expected anytlsPort=20443, got %v", sbRun.Output["anytlsPort"])
		}
	}

	// 6. official.speedtest.nic executes real probe.RunProtocolQuickSpeedtest (never fake rttMs:42)!
	probe.SetSpeedtestRunnerForTest(func(_ context.Context, _ string, _ net.IP, target probe.SpeedtestProtocolTarget, _ string, _ int64, _ int) probe.SpeedtestProtocolResult {
		if target.Protocol == "vless" {
			return probe.SpeedtestProtocolResult{
				Protocol:         "vless",
				Host:             target.Host,
				Port:             target.Port,
				Reachable:        true,
				TTFBMs:           27,
				SingleStreamMbps: 188.5,
				ConcurrentMbps:   412.0,
			}
		}
		return probe.SpeedtestProtocolResult{
			Protocol:         "anytls",
			Host:             target.Host,
			Port:             target.Port,
			Reachable:        true,
			TTFBMs:           33,
			SingleStreamMbps: 152.0,
			ConcurrentMbps:   340.0,
		}
	})
	t.Cleanup(func() { probe.SetSpeedtestRunnerForTest(nil) })

	spdNode := workflow.Node{
		ID:           "s_speed",
		Type:         workflow.CustomNodeType,
		CustomNodeID: "official.speedtest.nic",
		HostID:       hostID,
		Label:        "NIC Quick Speedtest",
		Config: map[string]any{
			"vlessPort":  21443,
			"anytlsPort": 20443,
		},
	}
	spdGate, err := mgr.TestStep(ctx, workflow.TestStepRequest{Node: spdNode})
	if err != nil || spdGate.Status != "waiting_approval" || spdGate.Approval == nil {
		t.Fatalf("expected waiting_approval for local_confirm official.speedtest.nic, got %+v (%v)", spdGate, err)
	}
	spdRun, err := mgr.TestStep(ctx, workflow.TestStepRequest{
		Node:       spdNode,
		Confirmed:  true,
		ApprovalID: spdGate.Approval.ApprovalID,
	})
	if err != nil || spdRun.Status != "completed" {
		t.Fatalf("official.speedtest.nic failed: %+v (%v)", spdRun, err)
	}
	if spdRun.Output["recommendedPrimary"] != "vless" || spdRun.Output["ok"] != true {
		t.Fatalf("unexpected speedtest output: %+v", spdRun.Output)
	}
	spdBlob, _ := json.Marshal(spdRun.Output)
	if !strings.Contains(string(spdBlob), `"rttMs":27`) || strings.Contains(string(spdBlob), `"rttMs":42`) {
		t.Fatalf("expected real runner measurement (rttMs=27) instead of fake rttMs=42: %s", string(spdBlob))
	}

	// 7. official.sub.sync_and_publish fails cleanly when SubscriptionPort is nil, and delegates when wired.
	subNode := workflow.Node{
		ID:           "s_sub",
		Type:         workflow.CustomNodeType,
		CustomNodeID: "official.sub.sync_and_publish",
		Label:        "Publish Subscription",
		Config: map[string]any{
			"subscriptionProfileId": "sp_mobile_main",
			"syncExternalSources":   true,
		},
	}
	subGate1, _ := mgr.TestStep(ctx, workflow.TestStepRequest{Node: subNode})
	subFail, err := mgr.TestStep(ctx, workflow.TestStepRequest{
		Node:       subNode,
		Confirmed:  true,
		ApprovalID: subGate1.Approval.ApprovalID,
	})
	if err != nil || subFail.Status != "failed" || !strings.Contains(subFail.Error, "subscription engine") {
		t.Fatalf("expected real error when SubscriptionPort nil (no fake echo), got %+v (%v)", subFail, err)
	}
	subStub := &stubSubscriptionPort{
		result: map[string]any{"published": true, "profileId": "sp_mobile_main", "nodeCount": 2, "verifyStatus": "verified"},
	}
	mgr.SetSubscriptionPort(subStub)
	subGate2, _ := mgr.TestStep(ctx, workflow.TestStepRequest{Node: subNode})
	subPass, err := mgr.TestStep(ctx, workflow.TestStepRequest{
		Node:       subNode,
		Confirmed:  true,
		ApprovalID: subGate2.Approval.ApprovalID,
	})
	if err != nil || subPass.Status != "completed" || subStub.calledProfile != "sp_mobile_main" || !subStub.calledSyncExt {
		t.Fatalf("expected real SubscriptionPort call, got res=%+v stub=%+v err=%v", subPass, subStub, err)
	}

	// 8. User script override switches official node cleanly from native_probe to custom_script!
	customSB, _ := workflow.OfficialCustomNodeDefault("official.protocol.singbox")
	customSB.Runner.Source.InlineScript = "echo CUSTOM_USER_SINGBOX_OVERRIDE"
	if workflow.IsUsingOfficialNativeEngine(customSB, "") {
		t.Fatalf("expected edited inline script to opt out of native official engine")
	}
	overrideNode := workflow.Node{
		ID:           "s_sb_override",
		Type:         workflow.CustomNodeType,
		CustomNodeID: "official.protocol.singbox",
		InlineDef:    &customSB,
		HostID:       hostID,
		Label:        "Custom Singbox Override",
	}
	overridePlan, err := mgr.PreviewStepPlan(ctx, workflow.PreviewStepPlanRequest{
		Workflow: workflow.Definition{ID: "wf_ov", Nodes: []workflow.Node{overrideNode}},
		NodeID:   "s_sb_override",
		Locale:   "en-US",
	})
	if err != nil || overridePlan.EngineMode != "custom_script" || !strings.Contains(overridePlan.ExactContent, "CUSTOM_USER_SINGBOX_OVERRIDE") {
		t.Fatalf("expected custom_script override preview, got %+v (%v)", overridePlan, err)
	}
	ovGate, _ := mgr.TestStep(ctx, workflow.TestStepRequest{Node: overrideNode})
	ovRun, err := mgr.TestStep(ctx, workflow.TestStepRequest{
		Node:       overrideNode,
		Confirmed:  true,
		ApprovalID: ovGate.Approval.ApprovalID,
	})
	if err != nil || ovRun.Status != "completed" || !strings.Contains(ovRun.LogsExcerpt, "CUSTOM_USER_SINGBOX_OVERRIDE") {
		t.Fatalf("expected custom script override execution, got %+v (%v)", ovRun, err)
	}

	_ = st
	_ = v
	_ = srv
}

func TestWave24PreviewStepAndWorkflowPlanZeroTrustAndHostInheritance(t *testing.T) {
	ctx := context.Background()
	mgr, st, v, srv, host1ID, _, _ := setupWave23WorkflowHarness(t)

	// Add a second host so we can verify per-step Node.HostID override vs workflow TargetHostIDs inheritance.
	prof2 := sshserver.DefaultProfiles()[1]
	cred2, err := v.Store(ctx, vault.ScopeSSH, "w24-ssh-2", vault.KindSSHPassword, vault.SecretPayload{
		Secret:   prof2.Password,
		Username: prof2.Username,
	})
	if err != nil {
		t.Fatalf("vault.Store ssh2: %v", err)
	}
	host2ID := prof2.HostID
	if err := st.UpsertHost(ctx, store.HostRecord{
		ID: host2ID, Name: "SG-BGP-02", Host: "198.51.100.22", Port: srv.Port(host2ID),
		Username: prof2.Username, CredRef: cred2.Ref, SSHRouteMode: "direct_nic", Status: "online",
	}); err != nil {
		t.Fatalf("UpsertHost 2: %v", err)
	}

	// Store a real Vault secret AND a Probe Hub token to verify 100% zero-trust scrubbing in plans.
	const rawVaultSecret = "rh-w24-top-secret-9999-DO-NOT-LEAK"
	const rawHubSecret = "rh-w24-probe-hub-secret-7777"
	secMeta, err := v.Store(ctx, vault.ScopeScripts, "w24-secret", vault.KindGenericSecret, vault.SecretPayload{
		Secret: rawVaultSecret,
	})
	if err != nil {
		t.Fatalf("v.Store secret: %v", err)
	}
	mgr.SetProbeHubPort(stubProbeHubPort{
		endpoint: "https://probe.routehelm.example/api/report",
		token:    rawHubSecret,
		ok:       true,
	})

	// Seed a real SubscriptionProfile bound to host1ID for official.sub.sync_and_publish preview.
	if _, err := st.UpsertSubscriptionProfile(ctx, v, store.SubscriptionProfileRecord{
		ID:            "sp_mobile_main",
		Name:          "Mobile Main Profile",
		TargetFormat:  "singbox",
		PublishMode:   "remote_host",
		PublishHostID: host1ID,
		RemoteDir:     "/srv/sub",
		FileSlug:      "mobile-main",
	}); err != nil {
		t.Fatalf("UpsertSubscriptionProfile: %v", err)
	}

	// 1. CloneTemplate strips {{inputs.targetHostId}} boilerplate and sets concrete defaults!
	cloned, err := mgr.CloneTemplate(ctx, "tpl-01-deploy-speedtest", "Wave 24 Tokyo Playbook", []string{host1ID})
	if err != nil {
		t.Fatalf("CloneTemplate: %v", err)
	}
	if len(cloned.TargetHostIDs) != 1 || cloned.TargetHostIDs[0] != host1ID {
		t.Fatalf("expected cloned TargetHostIDs=[%s], got %+v", host1ID, cloned.TargetHostIDs)
	}
	for _, n := range cloned.Nodes {
		if n.Config != nil {
			if rawT, ok := n.Config["targetHostId"].(string); ok && strings.Contains(rawT, "{{inputs.targetHostId}}") {
				t.Fatalf("cloned node %s still has {{inputs.targetHostId}} boilerplate", n.ID)
			}
			if rawH, ok := n.Config["hostRef"].(string); ok && strings.Contains(rawH, "{{inputs.targetHostId}}") {
				t.Fatalf("cloned node %s still has {{inputs.targetHostId}} hostRef boilerplate", n.ID)
			}
		}
		if n.ID == "step3_singbox" {
			if n.Config["realityServer"] != "www.apple.com" {
				t.Fatalf("expected concrete realityServer on cloned step3_singbox, got %v", n.Config["realityServer"])
			}
		}
	}

	// 2. PreviewWorkflowPlan on cloned tpl-01 (batch single call) — both zh-CN and en-US
	plansZH, err := mgr.PreviewWorkflowPlan(ctx, workflow.PreviewWorkflowPlanRequest{
		Workflow: cloned,
		Locale:   "zh-CN",
	})
	if err != nil {
		t.Fatalf("PreviewWorkflowPlan zh-CN: %v", err)
	}
	if len(plansZH) != len(cloned.Nodes) {
		t.Fatalf("expected %d plans, got %d", len(cloned.Nodes), len(plansZH))
	}

	// Verify step1_facts exact preview matches probe.HostFactsProbeScript() & inherits host1ID
	pFacts := plansZH["step1_facts"]
	if pFacts.TargetKind != "host" || pFacts.EngineMode != "native_probe" || pFacts.ExactContent != probe.HostFactsProbeScript() {
		t.Fatalf("unexpected step1_facts plan: %+v", pFacts)
	}
	if len(pFacts.ResolvedHosts) != 1 || pFacts.ResolvedHosts[0].ID != host1ID || !pFacts.ResolvedHosts[0].Inherited || pFacts.ResolvedHosts[0].Missing {
		t.Fatalf("expected inherited host %s on step1_facts, got %+v", host1ID, pFacts.ResolvedHosts)
	}

	// Verify step5_cfsm uses real Probe Hub endpoint & scrubs token to [VAULT_SECRET]
	pCFSM := plansZH["step5_cfsm"]
	if !strings.Contains(pCFSM.ExactContent, "https://probe.routehelm.example/api/report") ||
		!strings.Contains(pCFSM.ExactContent, "CFSM_SECRET=[VAULT_SECRET]") ||
		strings.Contains(pCFSM.ExactContent, rawHubSecret) {
		t.Fatalf("unexpected step5_cfsm plan scrubbing: %s", pCFSM.ExactContent)
	}

	// Verify step3_singbox uses real BuildSingBoxInstallScript with concrete ports
	pSB := plansZH["step3_singbox"]
	if !strings.Contains(pSB.ExactContent, "ANYTLS_PORT=10443") ||
		!strings.Contains(pSB.ExactContent, "VLESS_PORT=11443") ||
		!strings.Contains(pSB.ExactContent, "REALITY_SERVER='www.apple.com'") {
		t.Fatalf("unexpected step3_singbox exact script preview: %s", pSB.ExactContent)
	}

	// Verify step4_speed shows real host address & ports (zero fake rttMs:42)
	pSpd := plansZH["step4_speed"]
	if pSpd.TargetKind != "local" || pSpd.ExactContentKind != "local_action" ||
		!strings.Contains(pSpd.ExactContent, "127.0.0.1:11443") || strings.Contains(pSpd.ExactContent, "42") {
		t.Fatalf("unexpected step4_speed preview: %+v", pSpd)
	}

	// Verify ZERO banned jargon, ZERO CJK in en-US across ALL 4 official templates & non-nil ResolvedHosts
	bannedJargon := []string{"VPS", "HITL", "Schema", "物理网卡", "积木", "金丝雀", "HostFacts", "落盘", "验货", "PRD", "n8n"}
	hasCJK := func(s string) bool {
		for _, r := range s {
			if (r >= 0x4E00 && r <= 0x9FFF) || (r >= 0x3400 && r <= 0x4DBF) || (r >= 0x3000 && r <= 0x303F) || (r >= 0xFF00 && r <= 0xFFEF) {
				return true
			}
		}
		return false
	}
	for _, tpl := range workflow.OfficialTemplates() {
		enPlans, perr := mgr.PreviewWorkflowPlan(ctx, workflow.PreviewWorkflowPlanRequest{
			Workflow: workflow.Definition{ID: tpl.ID, TargetHostIDs: []string{host1ID}},
			Locale:   "en-US",
		})
		if perr != nil {
			t.Fatalf("PreviewWorkflowPlan(en-US) on %s failed: %v", tpl.ID, perr)
		}
		for nid, pl := range enPlans {
			if hasCJK(pl.ActionSummary) || hasCJK(pl.ExactContent) {
				t.Fatalf("template %s node %s leaked CJK in en-US plan: summary=%q content=%q", tpl.ID, nid, pl.ActionSummary, pl.ExactContent)
			}
			for _, w := range pl.Warnings {
				if hasCJK(w) {
					t.Fatalf("template %s node %s leaked CJK in en-US warning: %q", tpl.ID, nid, w)
				}
			}
		}
	}
	for _, locale := range []string{"zh-CN", "en-US"} {
		pm, perr := mgr.PreviewWorkflowPlan(ctx, workflow.PreviewWorkflowPlanRequest{
			Workflow: workflow.Definition{ID: cloned.ID}, // also tests partial workflowId lookup!
			Locale:   locale,
		})
		if perr != nil {
			t.Fatalf("PreviewWorkflowPlan(%s) by ID failed: %v", locale, perr)
		}
		for nid, pl := range pm {
			if pl.ResolvedHosts == nil {
				t.Fatalf("node %s (%s) returned nil ResolvedHosts slice", nid, locale)
			}
			for _, ban := range bannedJargon {
				if strings.Contains(pl.ActionSummary, ban) {
					t.Fatalf("node %s (%s) actionSummary contains banned jargon %q: %s", nid, locale, ban, pl.ActionSummary)
				}
				for _, w := range pl.Warnings {
					if strings.Contains(w, ban) {
						t.Fatalf("node %s (%s) warning contains banned jargon %q: %s", nid, locale, ban, w)
					}
				}
			}
		}
	}

	// 3. Per-step Node.HostID override vs missing host vs atomic blocks + Vault scrubbing
	tmpScript := filepath.Join(t.TempDir(), "custom_check.sh")
	_ = os.WriteFile(tmpScript, []byte("#!/bin/sh\necho check_ok\n"), 0o600)

	mixedDef := workflow.Definition{
		ID:            "wf_w24_mixed",
		Name:          "Mixed Preview Test",
		TargetHostIDs: []string{host1ID},
		Nodes: []workflow.Node{
			{
				ID:     "n_override",
				Type:   "ssh.exec",
				HostID: host2ID,
				Label:  "Override Host ReadOnly",
				Config: map[string]any{"script": "uptime && uname -a"},
			},
			{
				ID:     "n_missing",
				Type:   "ssh.exec",
				HostID: "ghost-host-99",
				Label:  "Missing Host",
				Config: map[string]any{"script": "systemctl restart nginx"},
			},
			{
				ID:    "n_sftp",
				Type:  "sftp.render",
				Label: "Render Config",
				Config: map[string]any{
					"remotePath": "/etc/app/config.json",
					"template":   `{"secret":"` + secMeta.Ref + `","leaked":"` + rawVaultSecret + `"}`,
				},
			},
			{
				ID:    "n_http",
				Type:  "connector.http",
				Label: "API Call",
				Config: map[string]any{
					"connectorId": "cf-missing",
					"method":      "POST",
					"path":        "/zones",
					"headers":     map[string]any{"Authorization": "Bearer " + rawVaultSecret, "X-Trace": "ok"},
				},
			},
			{
				ID:           "n_sub",
				Type:         workflow.CustomNodeType,
				CustomNodeID: "official.sub.sync_and_publish",
				Label:        "Publish Sub",
				Config:       map[string]any{"subscriptionProfileId": "sp_mobile_main", "syncExternalSources": true},
			},
			{
				ID:    "n_local",
				Type:  "local.exec",
				Label: "Local Ping",
				Config: map[string]any{
					"command": "ping -c 1 1.1.1.1",
				},
			},
			{
				ID:   "n_local_file",
				Type: workflow.CustomNodeType,
				InlineDef: &workflow.CustomNodeDef{
					ID:            "user.local_file_preview",
					Name:          "Local Script",
					RiskLevel:     "write_confirm",
					DefaultTarget: "host",
					Runner: workflow.CustomNodeRunner{
						Kind:   "script_remote",
						EnvMap: map[string]string{"API_TOKEN": secMeta.Ref},
						Source: &workflow.ScriptSource{
							Kind:      "local_file",
							LocalPath: tmpScript,
						},
					},
				},
				Label: "Local Script Step",
			},
		},
	}

	mixedPlans, err := mgr.PreviewWorkflowPlan(ctx, workflow.PreviewWorkflowPlanRequest{
		Workflow: mixedDef,
		Locale:   "en-US",
	})
	if err != nil {
		t.Fatalf("PreviewWorkflowPlan mixed: %v", err)
	}

	// Override host check
	pOv := mixedPlans["n_override"]
	if len(pOv.ResolvedHosts) != 1 || pOv.ResolvedHosts[0].ID != host2ID || pOv.ResolvedHosts[0].Inherited || pOv.ResolvedHosts[0].SSHRouteMode != "direct_nic" {
		t.Fatalf("expected explicit override host2 (%s) with Inherited=false, got %+v", host2ID, pOv.ResolvedHosts)
	}
	if pOv.RequiresApproval || pOv.RiskLevel != "read_only" {
		t.Fatalf("expected read-only ssh.exec plan, got %+v", pOv)
	}

	// Missing host check
	pMiss := mixedPlans["n_missing"]
	if len(pMiss.ResolvedHosts) != 1 || !pMiss.ResolvedHosts[0].Missing || len(pMiss.Warnings) == 0 || !pMiss.RequiresApproval {
		t.Fatalf("expected Missing=true + warning + requiresApproval for ghost host, got %+v", pMiss)
	}

	// SFTP render check (inherits host1, json lang, targetPath, zero secret & zero vault:// ref!)
	pSFTP := mixedPlans["n_sftp"]
	if pSFTP.ExactContentKind != "file_write" || pSFTP.ContentLang != "json" || pSFTP.TargetPath != "/etc/app/config.json" {
		t.Fatalf("unexpected sftp plan: %+v", pSFTP)
	}
	if strings.Contains(pSFTP.ExactContent, rawVaultSecret) || strings.Contains(pSFTP.ExactContent, "vault://") {
		t.Fatalf("secret or raw vault ref leaked in sftp plan: %s", pSFTP.ExactContent)
	}

	// Subscription publish preview check (resolves real profile & publish host!)
	pSub := mixedPlans["n_sub"]
	if pSub.EngineMode != "native_subscription" || pSub.ExactContentKind != "subscription_publish" ||
		pSub.TargetPath != "/srv/sub/mobile-main.json" || len(pSub.ResolvedHosts) != 1 || pSub.ResolvedHosts[0].ID != host1ID {
		t.Fatalf("unexpected subscription publish plan: %+v", pSub)
	}

	// Global zero-leak sweep across entire mixedPlans JSON!
	allJSON, _ := json.Marshal(mixedPlans)
	if strings.Contains(string(allJSON), rawVaultSecret) || strings.Contains(string(allJSON), rawHubSecret) || strings.Contains(string(allJSON), "vault://") {
		t.Fatalf("secret or raw vault:// leaked in PreviewWorkflowPlan output: %s", string(allJSON))
	}

	_ = config.DefaultSettings
}

func TestWave24NodeHostIDPriorityAndTestStepAntiHostSwap(t *testing.T) {
	ctx := context.Background()
	mgr, st, v, srv, host1ID, _, _ := setupWave23WorkflowHarness(t)

	prof2 := sshserver.DefaultProfiles()[1]
	cred2, _ := v.Store(ctx, vault.ScopeSSH, "w24-swap-2", vault.KindSSHPassword, vault.SecretPayload{
		Secret:   prof2.Password,
		Username: prof2.Username,
	})
	host2ID := prof2.HostID
	_ = st.UpsertHost(ctx, store.HostRecord{
		ID: host2ID, Name: "SG-Swap", Host: "127.0.0.1", Port: srv.Port(host2ID),
		Username: prof2.Username, CredRef: cred2.Ref, Status: "online",
	})

	// 1. Request approval for mutating ssh.exec targeting host1 via Node.HostID
	node := workflow.Node{
		ID:     "n_mut",
		Type:   "ssh.exec",
		HostID: host1ID,
		Label:  "Restart Service",
		Config: map[string]any{"script": "systemctl restart sing-box"},
	}
	gate, err := mgr.TestStep(ctx, workflow.TestStepRequest{
		Node:         node,
		TargetHostID: host2ID, // Node.HostID must take Priority 1!
	})
	if err != nil || gate.Status != "waiting_approval" || gate.Approval == nil {
		t.Fatalf("expected waiting_approval, got %+v (%v)", gate, err)
	}

	// 2. Attempting to swap Node.HostID from host1 -> host2 while reusing approvalId MUST be rejected!
	swappedNode := node
	swappedNode.HostID = host2ID
	rejected, err := mgr.TestStep(ctx, workflow.TestStepRequest{
		Node:         swappedNode,
		TargetHostID: host2ID,
		Confirmed:    true,
		ApprovalID:   gate.Approval.ApprovalID,
	})
	if err != nil || rejected.Status != "failed" || !strings.Contains(rejected.Error, "changed after approval") {
		t.Fatalf("expected anti-host-swap rejection when Node.HostID mutated after approval, got %+v (%v)", rejected, err)
	}
}

func TestWave24ReviewSecurityAndConsistencyRegressions(t *testing.T) {
	ctx := context.Background()
	mgr, st, v, srv, host1ID, _, _ := setupWave23WorkflowHarness(t)

	prof2 := sshserver.DefaultProfiles()[1]
	cred2, _ := v.Store(ctx, vault.ScopeSSH, "w24-rev-2", vault.KindSSHPassword, vault.SecretPayload{
		Secret:   prof2.Password,
		Username: prof2.Username,
	})
	host2ID := prof2.HostID
	_ = st.UpsertHost(ctx, store.HostRecord{
		ID: host2ID, Name: "Rev-Host-2", Host: "198.51.100.88", Port: srv.Port(host2ID),
		Username: prof2.Username, CredRef: cred2.Ref, Status: "online",
	})

	// 1. P0: PreviewStepPlan MUST omit raw disk contents of sensitive files (vault.key, id_rsa, .env) & binary files!
	tmpDir := t.TempDir()
	vaultKeyFile := filepath.Join(tmpDir, "vault.key")
	_ = os.WriteFile(vaultKeyFile, []byte("RAW_MASTER_KEY_BYTES_DO_NOT_LEAK"), 0o600)
	dotEnvFile := filepath.Join(tmpDir, ".env")
	_ = os.WriteFile(dotEnvFile, []byte("STRIPE_SECRET=sk_live_do_not_leak_999"), 0o600)

	for _, sensitivePath := range []string{vaultKeyFile, dotEnvFile} {
		sensDef := workflow.Definition{
			ID:            "wf_sens_preview",
			TargetHostIDs: []string{host1ID},
			Nodes: []workflow.Node{
				{
					ID:   "n_sens",
					Type: workflow.CustomNodeType,
					InlineDef: &workflow.CustomNodeDef{
						ID:        "user.sens",
						Name:      "Sensitive File",
						RiskLevel: "write_confirm",
						Runner: workflow.CustomNodeRunner{
							Kind:   "script_remote",
							Source: &workflow.ScriptSource{Kind: "local_file", LocalPath: sensitivePath},
						},
					},
				},
			},
		}
		plan, err := mgr.PreviewStepPlan(ctx, workflow.PreviewStepPlanRequest{
			Workflow: sensDef,
			NodeID:   "n_sens",
			Locale:   "en-US",
		})
		if err != nil {
			t.Fatalf("PreviewStepPlan(%s): %v", sensitivePath, err)
		}
		if strings.Contains(plan.ExactContent, "DO_NOT_LEAK") || strings.Contains(plan.ExactContent, "sk_live_do_not_leak") {
			t.Fatalf("P0 REGRESSION: PreviewStepPlan leaked sensitive local file %s content: %s", sensitivePath, plan.ExactContent)
		}
		if !strings.Contains(plan.ExactContent, "sensitive local file content omitted") {
			t.Fatalf("expected omission marker for %s, got: %s", sensitivePath, plan.ExactContent)
		}
	}

	// 2. P1 Consistency: PreviewStepPlan MUST resolve config.inputValues.targetHostId matching prepareCustomNode!
	ivHostDef := workflow.Definition{
		ID:            "wf_iv_host",
		TargetHostIDs: []string{host1ID},
		Nodes: []workflow.Node{
			{
				ID:           "n_iv_host",
				Type:         workflow.CustomNodeType,
				CustomNodeID: "official.host.facts",
				Config: map[string]any{
					"inputValues": map[string]any{"targetHostId": host2ID},
				},
			},
		},
	}
	ivPlan, err := mgr.PreviewStepPlan(ctx, workflow.PreviewStepPlanRequest{
		Workflow: ivHostDef,
		NodeID:   "n_iv_host",
		Locale:   "en-US",
	})
	if err != nil {
		t.Fatalf("PreviewStepPlan inputValues.targetHostId: %v", err)
	}
	if len(ivPlan.ResolvedHosts) != 1 || ivPlan.ResolvedHosts[0].ID != host2ID {
		t.Fatalf("P1 REGRESSION: PreviewStepPlan ignored config.inputValues.targetHostId=%s, got %+v", host2ID, ivPlan.ResolvedHosts)
	}

	// 3. P1 Consistency: TestStep approval card for official.protocol.singbox MUST display real configured ports (NOT stale default 10443/11443)!
	sbNode := workflow.Node{
		ID:           "n_sb_ports",
		Type:         workflow.CustomNodeType,
		CustomNodeID: "official.protocol.singbox",
		HostID:       host1ID,
		Label:        "Custom Port Singbox",
		Config: map[string]any{
			"anytlsPort":    23443,
			"vlessPort":     24443,
			"realityServer": "www.cloudflare.com",
		},
	}
	sbGate, err := mgr.TestStep(ctx, workflow.TestStepRequest{Node: sbNode})
	if err != nil || sbGate.Status != "waiting_approval" || sbGate.Approval == nil {
		t.Fatalf("expected waiting_approval for sing-box, got %+v (%v)", sbGate, err)
	}
	if !strings.Contains(sbGate.Approval.Command, "ANYTLS_PORT=23443") || !strings.Contains(sbGate.Approval.Command, "VLESS_PORT=24443") {
		t.Fatalf("P1 REGRESSION: TestStep approval card showed stale default script instead of configured ports: %s", sbGate.Approval.Command)
	}
}
