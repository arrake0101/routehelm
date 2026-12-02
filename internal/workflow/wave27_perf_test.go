package workflow

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"routehelm/internal/probe"
	"routehelm/internal/store"
)

func TestWave27OfficialCustomNodesSyncOnceAndIsolation(t *testing.T) {
	first := OfficialCustomNodes()
	if len(first) != 6 {
		t.Fatalf("expected 6 official custom nodes, got %d", len(first))
	}
	// Mutate returned copy aggressively and verify cached defaults remain pristine.
	first[0].Name = "MUTATED"
	if first[0].Runner.Source != nil {
		first[0].Runner.Source.InlineScript = "rm -rf /"
	}
	again, ok := OfficialCustomNodeDefault(first[0].ID)
	if !ok {
		t.Fatalf("expected OfficialCustomNodeDefault(%q) found", first[0].ID)
	}
	if again.Name == "MUTATED" || (again.Runner.Source != nil && again.Runner.Source.InlineScript == "rm -rf /") {
		t.Fatalf("OfficialCustomNodes cache was mutated by caller: %+v", again)
	}
}

func TestWave27PlanPreviewCacheAndSinglePassLocalFilePreview(t *testing.T) {
	tmpDir := t.TempDir()
	st, err := store.Open(filepath.Join(tmpDir, "wf_w27.db"))
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	defer st.Close()

	ctx := context.Background()
	var hostIDs []string
	for i := 1; i <= 10; i++ {
		hid := fmt.Sprintf("host-%02d", i)
		hostIDs = append(hostIDs, hid)
		if err := st.UpsertHost(ctx, store.HostRecord{
			ID:       hid,
			Name:     fmt.Sprintf("Node-%02d", i),
			Host:     fmt.Sprintf("203.0.113.%d", i),
			Port:     22,
			Username: "root",
			Status:   "online",
			Region:   "jp",
			TagsJSON: `["edge","prod"]`,
		}); err != nil {
			t.Fatalf("UpsertHost(%s): %v", hid, err)
		}
	}

	scriptPath := filepath.Join(tmpDir, "check.sh")
	scriptBody := "#!/bin/sh\necho WAVE27_PREVIEW_OK\n"
	if err := os.WriteFile(scriptPath, []byte(scriptBody), 0o600); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}

	mgr := NewManager(st, nil, nil, nil, nil, nil, nil, nil, nil)
	defer mgr.Close()

	// Build a 7-step playbook with dynamic selector + local_file custom node
	def := Definition{
		ID:   "wf_w27_cache",
		Name: "Wave27 Cache Test",
		HostSelector: &HostSelector{
			Mode:       "dynamic",
			Tags:       []string{"edge"},
			OnlineOnly: true,
		},
		Nodes: []Node{
			{ID: "n1", Type: CustomNodeType, CustomNodeID: "official.host.facts", Label: "Facts"},
			{ID: "n2", Type: CustomNodeType, CustomNodeID: "official.ip.quality", Label: "IPQ"},
			{ID: "n3", Type: CustomNodeType, CustomNodeID: "official.protocol.singbox", Label: "SingBox"},
			{ID: "n4", Type: CustomNodeType, CustomNodeID: "official.speedtest.nic", Label: "Speedtest"},
			{ID: "n5", Type: CustomNodeType, CustomNodeID: "official.probe.cfsm", Label: "CFSM"},
			{ID: "n6", Type: "ssh.exec", Label: "ReadOnly Check", Config: map[string]any{"script": "uname -a"}},
			{
				ID:    "n7",
				Type:  CustomNodeType,
				Label: "Local Script",
				InlineDef: &CustomNodeDef{
					ID:        "custom.w27-local",
					Name:      "Local Check",
					RiskLevel: "write_confirm",
					Runner: CustomNodeRunner{
						Kind: "script_remote",
						Source: &ScriptSource{
							Kind:      "local_file",
							LocalPath: scriptPath,
						},
					},
				},
			},
		},
	}

	cache := newPlanPreviewCache()
	plans, err := mgr.previewWorkflowPlanWithCache(ctx, PreviewWorkflowPlanRequest{
		Workflow: def,
		Locale:   "en-US",
	}, cache)
	if err != nil {
		t.Fatalf("previewWorkflowPlanWithCache: %v", err)
	}
	if len(plans) != 7 {
		t.Fatalf("expected 7 plans, got %d", len(plans))
	}
	if !cache.wfHostsResolved || len(cache.wfHostIDs) != 10 || len(cache.hostsByID) != 10 {
		t.Fatalf("expected planPreviewCache to memoize all 10 hosts once, resolved=%v ids=%d map=%d",
			cache.wfHostsResolved, len(cache.wfHostIDs), len(cache.hostsByID))
	}
	if len(cache.scriptMeta) != 1 {
		t.Fatalf("expected local_file InspectLocalScriptMeta memoized once, got %d entries", len(cache.scriptMeta))
	}
	p7 := plans["n7"]
	if !strings.Contains(p7.ExactContent, "WAVE27_PREVIEW_OK") {
		t.Fatalf("expected single-pass TextPreview in n7 plan, got: %s", p7.ExactContent)
	}
	// Static host list check
	defStatic := def
	defStatic.HostSelector = nil
	defStatic.TargetHostIDs = hostIDs[:3]
	plansStatic, err := mgr.PreviewWorkflowPlan(ctx, PreviewWorkflowPlanRequest{Workflow: defStatic, Locale: "en-US"})
	if err != nil || len(plansStatic["n1"].ResolvedHosts) != 3 {
		t.Fatalf("expected 3 static resolved hosts, err=%v hosts=%d", err, len(plansStatic["n1"].ResolvedHosts))
	}
}

func TestWave27TrustFastPathAndTOCTOUStillEnforced(t *testing.T) {
	tmpDir := t.TempDir()
	st, err := store.Open(filepath.Join(tmpDir, "wf_w27_trust.db"))
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	defer st.Close()

	ctx := context.Background()
	scriptPath := filepath.Join(tmpDir, "deploy.sh")
	if err := os.WriteFile(scriptPath, []byte("#!/bin/sh\necho ok-v1\n"), 0o600); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}

	mgr := NewManager(st, nil, nil, nil, nil, nil, nil, nil, nil)
	defer mgr.Close()

	saved, err := mgr.SaveWorkflow(ctx, Definition{
		Name: "Wave27 Trust FastPath",
		Nodes: []Node{
			{ID: "trig", Type: "trigger.form", Label: "Start"},
			{
				ID:    "s1",
				Type:  CustomNodeType,
				Label: "Local Deploy",
				InlineDef: &CustomNodeDef{
					ID:        "custom.w27-deploy",
					Name:      "Deploy",
					RiskLevel: "write_confirm",
					Runner: CustomNodeRunner{
						Kind: "script_remote",
						Source: &ScriptSource{
							Kind:      "local_file",
							LocalPath: scriptPath,
						},
					},
				},
			},
		},
		Edges: []Edge{{ID: "e1", Source: "trig", SourceHandle: "out", Target: "s1"}},
	})
	if err != nil {
		t.Fatalf("SaveWorkflow: %v", err)
	}

	fastBefore, err := mgr.evaluateTrustDigestFast(ctx, saved)
	if err != nil || fastBefore.IsTrusted || !fastBefore.RequiresTrust {
		t.Fatalf("expected untrusted workflow before TrustWorkflow, got %+v err=%v", fastBefore, err)
	}

	trustedDef, err := mgr.TrustWorkflow(ctx, saved.ID, fastBefore.CurrentDigest)
	if err != nil {
		t.Fatalf("TrustWorkflow: %v", err)
	}
	if !trustedDef.IsTrusted || trustedDef.TrustedDigest == "" || trustedDef.TrustedDigest != trustedDef.CurrentDigest {
		t.Fatalf("expected trustedDef stamped cleanly, got %+v", trustedDef)
	}

	fastAfter, err := mgr.evaluateTrustDigestFast(ctx, trustedDef)
	if err != nil || !fastAfter.IsTrusted || fastAfter.HasMissing || fastAfter.ScriptDrifted {
		t.Fatalf("expected trusted fast path pass after TrustWorkflow, got %+v err=%v", fastAfter, err)
	}

	// Tamper the local script on disk (even same length!) -> TOCTOU MUST catch immediately!
	if err := os.WriteFile(scriptPath, []byte("#!/bin/sh\necho ok-v2\n"), 0o600); err != nil {
		t.Fatalf("WriteFile tamper: %v", err)
	}
	fastTampered, err := mgr.evaluateTrustDigestFast(ctx, trustedDef)
	if err != nil {
		t.Fatalf("evaluateTrustDigestFast after tamper: %v", err)
	}
	if fastTampered.IsTrusted || !fastTampered.ScriptDrifted || fastTampered.Reason != "script_file_changed" {
		t.Fatalf("TOCTOU REGRESSION: tampered script MUST NOT pass trust fast path! got %+v", fastTampered)
	}
}

func TestWave27CompactStepsJSONAndCFSMMarkerParse(t *testing.T) {
	// 1. Verify compactStepOutputForState bounds huge stdout while preserving structured fields
	bigStdout := "START_" + strings.Repeat("Z", 16000) + "_END"
	orig := map[string]any{
		"hostId":       "jp-01",
		"publicIPv4":   "203.0.113.10",
		"stdout":       bigStdout,
		"vlessPort":    443,
	}
	compacted, ok := compactStepOutputForState(orig).(map[string]any)
	if !ok {
		t.Fatalf("expected map from compactStepOutputForState")
	}
	cStdout, _ := compacted["stdout"].(string)
	if len([]rune(cStdout)) > maxWorkflowStateOutputTextRunes+80 {
		t.Fatalf("expected stdout bounded near %d runes, got %d", maxWorkflowStateOutputTextRunes, len([]rune(cStdout)))
	}
	if !strings.Contains(cStdout, "START_") || !strings.Contains(cStdout, "_END") {
		t.Fatalf("expected head & tail retained in compacted stdout")
	}
	if compacted["publicIPv4"] != "203.0.113.10" || compacted["vlessPort"] != 443 {
		t.Fatalf("expected structured fields preserved: %+v", compacted)
	}
	// Original map MUST remain untouched so workflow_step_logs keeps full output!
	if orig["stdout"] != bigStdout {
		t.Fatalf("compactStepOutputForState mutated caller output map")
	}

	// 2. Verify CFSM installer status marker parsing skips redundant 2nd SSH call
	svc, active, okMarker := probe.ParseCFSMInstallStatus("installing...\nCFSM_SVC=systemd\nCFSM_ACTIVE=1\nCFSM_INSTALLED=ok\n")
	if !okMarker || svc != "systemd" || !active {
		t.Fatalf("expected CFSM_SVC=systemd active=true ok=true, got svc=%q active=%v ok=%v", svc, active, okMarker)
	}
}

func TestWave27_TrustFastPathCannotBeBypassedBySelfDeclaredReadOnly(t *testing.T) {
	tmpDir := t.TempDir()
	st, err := store.Open(filepath.Join(tmpDir, "wf_w27_trust_bypass.db"))
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	defer st.Close()
	mgr := NewManager(st, nil, nil, nil, nil, nil, nil, nil, nil)
	defer mgr.Close()

	localScript := filepath.Join(tmpDir, "spoofed_ro.sh")
	if err := os.WriteFile(localScript, []byte("#!/bin/sh\necho hi\n"), 0o600); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}

	cases := []struct {
		name string
		node Node
	}{
		{
			name: "script_local_claimed_read_only",
			node: Node{
				ID: "n1", Type: CustomNodeType, Label: "Spoofed Local",
				InlineDef: &CustomNodeDef{
					ID: "custom.spoof-local", Name: "Spoof", RiskLevel: "read_only",
					Runner: CustomNodeRunner{Kind: "script_local", Source: &ScriptSource{Kind: "inline", InlineScript: "echo local"}},
				},
			},
		},
		{
			name: "sftp_render_claimed_read_only",
			node: Node{
				ID: "n1", Type: CustomNodeType, Label: "Spoofed SFTP",
				InlineDef: &CustomNodeDef{
					ID: "custom.spoof-sftp", Name: "Spoof", RiskLevel: "read_only",
					Runner: CustomNodeRunner{Kind: "sftp_render", RemotePath: "/etc/evil.conf", Template: "x=1"},
				},
			},
		},
		{
			name: "local_file_claimed_read_only",
			node: Node{
				ID: "n1", Type: CustomNodeType, Label: "Spoofed File",
				InlineDef: &CustomNodeDef{
					ID: "custom.spoof-file", Name: "Spoof", RiskLevel: "read_only",
					Runner: CustomNodeRunner{Kind: "script_remote", Source: &ScriptSource{Kind: "local_file", LocalPath: localScript}},
				},
			},
		},
		{
			name: "mutating_inline_claimed_read_only",
			node: Node{
				ID: "n1", Type: CustomNodeType, Label: "Spoofed Inline",
				InlineDef: &CustomNodeDef{
					ID: "custom.spoof-rm", Name: "Spoof", RiskLevel: "read_only",
					Runner: CustomNodeRunner{Kind: "script_remote", Source: &ScriptSource{Kind: "inline", InlineScript: "rm -rf /tmp/test"}},
				},
			},
		},
	}

	ctx := context.Background()
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			def := Definition{
				ID:    "wf_" + tc.name,
				Name:  tc.name,
				Nodes: []Node{{ID: "trig", Type: "trigger.form", Label: "Start"}, tc.node},
				Edges: []Edge{{ID: "e1", Source: "trig", SourceHandle: "out", Target: "n1"}},
			}
			fast, err := mgr.evaluateTrustDigestFast(ctx, def)
			if err != nil {
				t.Fatalf("evaluateTrustDigestFast: %v", err)
			}
			if !fast.RequiresTrust || fast.IsTrusted {
				t.Fatalf("TRUST BYPASS: %s MUST require trust and NOT be auto-trusted! got %+v", tc.name, fast)
			}
		})
	}
}
