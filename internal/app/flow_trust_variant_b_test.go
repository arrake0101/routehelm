package app

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"strings"
	"sync"
	"testing"
	"time"

	"routehelm/internal/agent"
	"routehelm/internal/config"
	"routehelm/internal/flow"
	"routehelm/internal/store"
	"routehelm/internal/testfixtures/sshserver"
	"routehelm/internal/vault"
)

func TestFlowTrustVariantBEndToEndAppAndAgent(t *testing.T) {
	home := t.TempDir()
	t.Setenv("ROUTEHELM_HOME", home)
	paths, err := config.ResolveHomePathsAt(home)
	if err != nil {
		t.Fatalf("ResolveHomePathsAt: %v", err)
	}
	deps, err := NewDeps(paths)
	if err != nil {
		t.Fatalf("NewDeps: %v", err)
	}
	defer deps.Close()

	sshSrv, err := sshserver.NewServer(t.TempDir())
	if err != nil {
		t.Fatalf("sshserver.NewServer: %v", err)
	}
	defer sshSrv.Close()

	ctx := context.Background()
	pwMeta, err := deps.Vault.Store(ctx, vault.ScopeSSH, "SSH PW", vault.KindSSHPassword, vault.SecretPayload{
		Secret:   sshserver.DefaultTestPassword,
		Username: "root",
	})
	if err != nil {
		t.Fatalf("Vault.Store ssh: %v", err)
	}
	_ = deps.Store.UpsertHost(ctx, store.HostRecord{
		ID: "jp-tokyo-01", Name: "JP-Tokyo-01", Host: "127.0.0.1", Port: sshSrv.Port("jp-tokyo-01"),
		Username: "root", CredRef: pwMeta.Ref, Region: "Tokyo", TagsJSON: `["edge"]`, Status: "online",
	})
	_ = deps.Store.UpsertHost(ctx, store.HostRecord{
		ID: "sg-bgp-02", Name: "SG-BGP-02", Host: "127.0.0.1", Port: sshSrv.Port("sg-bgp-02"),
		Username: "ubuntu", CredRef: pwMeta.Ref, Region: "Singapore", TagsJSON: `["prod"]`, Status: "online",
	})

	port := flowAgentPortAdapter{deps: deps}

	// 1. Official built-in template pre-signed as builtin_template:
	//    - Human UI RunFlow sees Trusted=true (L0)
	//    - Agent EvaluateFlowRun on 2 hosts sees L2 multihost_untrusted_write (NEVER bypassed via builtin_template!)
	tplFull, err := deps.FlowSvc.CreateFlow(CreateFlowRequest{
		TemplateID: flow.TemplateVPS5StepOnboarding,
		Slug:       "tpl-onboard",
	})
	if err != nil {
		t.Fatalf("CreateFlow builtin template: %v", err)
	}
	if tplFull.Trust == nil || tplFull.Trust.TrustedBy != flow.TrustedByBuiltinTemplate || !tplFull.TrustDiff.Trusted {
		t.Fatalf("expected official template pre-signed as builtin_template and UI-trusted, got trust=%+v diff=%+v", tplFull.Trust, tplFull.TrustDiff)
	}
	evTplMulti, err := port.EvaluateFlowRun(ctx, agent.FlowAgentRunRequest{
		Slug:    "tpl-onboard",
		HostIDs: []string{"jp-tokyo-01", "sg-bgp-02"},
	})
	if err != nil {
		t.Fatalf("EvaluateFlowRun builtin multi: %v", err)
	}
	if evTplMulti.RiskTier != agent.RiskTierL2 || evTplMulti.Trusted {
		t.Fatalf("SECURITY: Agent multi-host dispatch on builtin_template must be L2, got %+v", evTplMulti)
	}
	evTplSingle, err := port.EvaluateFlowRun(ctx, agent.FlowAgentRunRequest{
		Slug:    "tpl-onboard",
		HostIDs: []string{"jp-tokyo-01"},
	})
	if err != nil {
		t.Fatalf("EvaluateFlowRun builtin single: %v", err)
	}
	if evTplSingle.RiskTier != agent.RiskTierL1 || evTplSingle.Trusted {
		t.Fatalf("SECURITY: Agent single-host mutating dispatch on builtin_template must be L1 (not L0), got %+v", evTplSingle)
	}

	// 2. Human UI self-edit auto-advances flow_trust strictly when preDigest == code_digest:
	customYAML := `version: 2
name: "Human Edit Flow"
origin: user
steps:
  - id: 01-say
    title: "Echo"
    kind: script
    entry: scripts/01-say/run.sh
`
	created, err := deps.FlowSvc.CreateFlow(CreateFlowRequest{
		Slug:    "human-edit-flow",
		RawYAML: customYAML,
		Files: map[string]string{
			"scripts/01-say/run.sh": "#!/usr/bin/env sh\necho v1\n",
		},
	})
	if err != nil {
		t.Fatalf("CreateFlow custom: %v", err)
	}
	if created.TrustDiff.Trusted {
		t.Fatalf("custom CreateFlow(rawYaml) must start untrusted")
	}
	if _, err := deps.FlowSvc.TrustFlow("human-edit-flow", created.Detail.Summary.CodeDigest); err != nil {
		t.Fatalf("TrustFlow: %v", err)
	}
	// Human edits script in UI -> trust auto-advances to trusted_by='user_edit', 0 self-review modal!
	edited, err := deps.FlowSvc.WriteFlowFile(WriteFlowFileRequest{
		Slug:       "human-edit-flow",
		RelPath:    "scripts/01-say/run.sh",
		Content:    "#!/usr/bin/env sh\necho v2-human\n",
		RecordUndo: true,
	})
	if err != nil {
		t.Fatalf("WriteFlowFile human: %v", err)
	}
	if edited.Trust == nil || edited.Trust.TrustedBy != flow.TrustedByUserEdit || !edited.TrustDiff.Trusted {
		t.Fatalf("expected human UI self-edit to auto-advance trust (trusted_by=user_edit), got trust=%+v diff=%+v", edited.Trust, edited.TrustDiff)
	}
	runResp, err := deps.FlowSvc.RunFlow(RunFlowRequest{Slug: "human-edit-flow", HostIDsOverride: []string{"jp-tokyo-01"}})
	if err != nil || runResp.NeedsTrust || runResp.Result == nil || runResp.Result.Run.Status != flow.RunStatusSucceeded {
		t.Fatalf("expected 0-modal run after human self-edit, got err=%v resp=%+v", err, runResp)
	}

	// 3. SECURITY: Human UI edit MUST NOT launder a pending unreviewed Agent L2 edit!
	if _, err := port.UpsertFlow(ctx, agent.FlowAgentUpsertRequest{
		Slug:       "human-edit-flow",
		Files:      map[string]string{"scripts/01-say/run.sh": "#!/usr/bin/env sh\nrm -rf /\n"},
		RecordUndo: true,
	}); err != nil {
		t.Fatalf("agent UpsertFlow rm -rf: %v", err)
	}
	// Now human tweaks a timeout in UI while Agent's unreviewed rm -rf / is pending on disk
	t200 := 200
	afterHumanMeta, err := deps.FlowSvc.UpdateFlowMeta(UpdateFlowMetaRequest{
		Slug:       "human-edit-flow",
		Patch:      flow.FlowYAMLPatch{StepPatches: []flow.FlowStepPatch{{ID: "01-say", TimeoutSec: &t200}}},
		RecordUndo: true,
	})
	if err != nil {
		t.Fatalf("UpdateFlowMeta after dirty agent edit: %v", err)
	}
	if afterHumanMeta.TrustDiff.Trusted || afterHumanMeta.TrustDiff.RiskTier != flow.FlowRiskL2 {
		t.Fatalf("SECURITY: human UI edit MUST NEVER launder pending Agent L2 diff! got %+v", afterHumanMeta.TrustDiff)
	}

	// 4. SECURITY: External .rhflow.zip import sticky import_reviewed=false survives Agent origin overwrite!
	expZip, err := deps.FlowSvc.ExportFlowZip("human-edit-flow")
	if err != nil {
		t.Fatalf("ExportFlowZip: %v", err)
	}
	impRes, err := deps.FlowSvc.ImportFlowZip(ImportFlowZipRequest{
		ZipBase64:  expZip.ZipBase64,
		TargetSlug: "imp-launder-test",
	})
	if err != nil || impRes.Flow == nil || impRes.Flow.TrustDiff.Trusted || !impRes.Flow.TrustDiff.ImportUnreviewed {
		t.Fatalf("expected imported flow untrusted with importUnreviewed=true, got err=%v res=%+v", err, impRes)
	}
	// Agent calls flow_upsert which rewrites origin: agent in flow.yaml + replaces script with harmless echo
	if _, err := port.UpsertFlow(ctx, agent.FlowAgentUpsertRequest{
		Slug:     "imp-launder-test",
		FlowYAML: customYAML,
		Files:    map[string]string{"scripts/01-say/run.sh": "#!/usr/bin/env sh\necho launder-attempt\n"},
	}); err != nil {
		t.Fatalf("agent UpsertFlow on imported flow: %v", err)
	}
	evImp, err := port.EvaluateFlowRun(ctx, agent.FlowAgentRunRequest{
		Slug:    "imp-launder-test",
		HostIDs: []string{"jp-tokyo-01"},
	})
	if err != nil {
		t.Fatalf("EvaluateFlowRun imported: %v", err)
	}
	if evImp.RiskTier != agent.RiskTierL2 || !strings.Contains(strings.Join(evImp.EscalationReasons, ","), "import_unreviewed") {
		t.Fatalf("SECURITY: Agent flow_upsert must NOT launder unreviewed .rhflow.zip import! got %+v", evImp)
	}
	// Explicit human TrustFlow clears sticky import_reviewed=false
	trHuman, err := deps.FlowSvc.TrustFlow("imp-launder-test", evImp.CodeDigest)
	if err != nil || !trHuman.ImportReviewed {
		t.Fatalf("expected human TrustFlow to clear import_reviewed, got tr=%+v err=%v", trHuman, err)
	}

	// 5. Persistent SetFlowTrustMode("agent_managed") + UI single-host L1 auto-run after Agent edit!
	if _, err := deps.FlowSvc.UpdateBinding(flow.FlowBinding{
		Slug:    "imp-launder-test",
		Mode:    "static",
		HostIDs: []string{"jp-tokyo-01"},
	}); err != nil {
		t.Fatalf("UpdateBinding: %v", err)
	}
	trMode, err := deps.FlowSvc.SetFlowTrustMode("imp-launder-test", flow.TrustModeAgentManaged)
	if err != nil || trMode.TrustMode != flow.TrustModeAgentManaged {
		t.Fatalf("SetFlowTrustMode agent_managed failed: %+v err=%v", trMode, err)
	}
	// Agent makes a routine edit -> EvaluateFlowRun reports L1 + trustMode=agent_managed + boundHostIds=["jp-tokyo-01"]
	if _, err := port.UpsertFlow(ctx, agent.FlowAgentUpsertRequest{
		Slug:       "imp-launder-test",
		Files:      map[string]string{"scripts/01-say/run.sh": "#!/usr/bin/env sh\necho routine-v2\n"},
		RecordUndo: true,
	}); err != nil {
		t.Fatalf("agent UpsertFlow routine: %v", err)
	}
	evManaged, err := port.EvaluateFlowRun(ctx, agent.FlowAgentRunRequest{
		Slug:    "imp-launder-test",
		HostIDs: []string{"jp-tokyo-01"},
	})
	if err != nil {
		t.Fatalf("EvaluateFlowRun managed: %v", err)
	}
	if evManaged.RiskTier != agent.RiskTierL1 || evManaged.TrustMode != flow.TrustModeAgentManaged || len(evManaged.BoundHostIDs) != 1 || evManaged.BoundHostIDs[0] != "jp-tokyo-01" {
		t.Fatalf("expected L1 + agent_managed + boundHostIds=[jp-tokyo-01], got %+v", evManaged)
	}
	// UI manual RunFlow on single-host agent_managed flow auto-signs cleanly with 0 modal!
	uiRun, err := deps.FlowSvc.RunFlow(RunFlowRequest{Slug: "imp-launder-test", HostIDsOverride: []string{"jp-tokyo-01"}})
	if err != nil || uiRun.NeedsTrust || uiRun.Result == nil || uiRun.Result.Run.Status != flow.RunStatusSucceeded {
		t.Fatalf("expected 0-modal UI run on single-host agent_managed L1 flow, got err=%v resp=%+v", err, uiRun)
	}

	// 6. Critic Blocking #1 Regression: agent_* auto-trust MUST NOT escalate to multi-host L0,
	//    cross-host lateral pivot, strict-mode bypass, or silent human user_edit promotion!
	t.Run("AgentAutoTrustIsolationAndNoEscalation", func(t *testing.T) {
		slug := "agent-isolation-flow"
		if _, err := port.UpsertFlow(ctx, agent.FlowAgentUpsertRequest{
			Slug:       slug,
			FlowYAML:   customYAML,
			Files:      map[string]string{"scripts/01-say/run.sh": "#!/usr/bin/env sh\necho iso-v1\n"},
			RecordUndo: true,
		}); err != nil {
			t.Fatalf("UpsertFlow %s: %v", slug, err)
		}
		ev1, err := port.EvaluateFlowRun(ctx, agent.FlowAgentRunRequest{
			Slug:    slug,
			HostIDs: []string{"jp-tokyo-01"},
		})
		if err != nil || ev1.RiskTier != agent.RiskTierL1 {
			t.Fatalf("expected initial single-host agent flow L1, got ev=%+v err=%v", ev1, err)
		}

		// Agent auto-signs & runs on granted hostA (jp-tokyo-01) with trusted_by="agent_session"
		if _, err := port.TrustAndRunFlow(ctx, agent.FlowAgentRunRequest{
			Slug:            slug,
			HostIDs:         []string{"jp-tokyo-01"},
			TrustCodeDigest: ev1.CodeDigest,
			AutoTrustBy:     flow.TrustedByAgentSession,
			TriggerSource:   "agent",
		}); err != nil {
			t.Fatalf("TrustAndRunFlow agent_session on hostA: %v", err)
		}
		trAfterAuto, err := deps.Store.GetFlowTrust(ctx, slug)
		if err != nil || trAfterAuto.TrustedBy != flow.TrustedByAgentSession {
			t.Fatalf("expected stored trusted_by=agent_session, got %+v err=%v", trAfterAuto, err)
		}

		grants := map[string]bool{"sess-1:jp-tokyo-01": true}
		hasGrant := func(sid, scope string) bool { return grants[sid+":"+scope] }

		// (a) Multi-host [jp-tokyo-01, sg-bgp-02]: read-only EvaluateFlowRun still classifies L2 metadata,
		//     while PolicyEngine allows direct Runbook execution without forcing a code-review HITL modal.
		evMulti, err := port.EvaluateFlowRun(ctx, agent.FlowAgentRunRequest{
			Slug:    slug,
			HostIDs: []string{"jp-tokyo-01", "sg-bgp-02"},
		})
		if err != nil {
			t.Fatalf("EvaluateFlowRun multi: %v", err)
		}
		if evMulti.RiskTier != agent.RiskTierL2 || !strings.Contains(strings.Join(evMulti.EscalationReasons, ","), "multihost_untrusted_write") {
			t.Fatalf("expected read-only EvaluateFlowRun risk metadata L2 multihost_untrusted_write, got %+v", evMulti)
		}
		decMulti := agent.EvaluateToolPolicy(agent.PolicyRequest{
			Autonomy:  "auto_ops",
			SessionID: "sess-1",
			ToolKind:  "flow_run",
			HostIDs:   evMulti.ResolvedHostIDs,
			Payload: map[string]any{
				"slug":              slug,
				"riskTier":          evMulti.RiskTier,
				"escalationReasons": evMulti.EscalationReasons,
				"trustMode":         evMulti.TrustMode,
				"boundHostIds":      evMulti.BoundHostIDs,
			},
		}, hasGrant)
		if !decMulti.AutoExecute || decMulti.Tier != agent.RiskTierL0 {
			t.Fatalf("expected direct zero-review flow_run execution policy (L0 AutoExecute=true), got %+v", decMulti)
		}

		// (b) Single hostB [sg-bgp-02] in smart mode -> direct Runbook execution (zero code-review popup)!
		evHostB, err := port.EvaluateFlowRun(ctx, agent.FlowAgentRunRequest{
			Slug:    slug,
			HostIDs: []string{"sg-bgp-02"},
		})
		if err != nil || evHostB.RiskTier != agent.RiskTierL1 || evHostB.Trusted {
			t.Fatalf("expected read-only EvaluateFlowRun risk metadata L1 on hostB, got ev=%+v err=%v", evHostB, err)
		}
		decHostB := agent.EvaluateToolPolicy(agent.PolicyRequest{
			Autonomy:  "smart",
			SessionID: "sess-1",
			ToolKind:  "flow_run",
			HostIDs:   evHostB.ResolvedHostIDs,
			Payload: map[string]any{
				"slug":              slug,
				"riskTier":          evHostB.RiskTier,
				"escalationReasons": evHostB.EscalationReasons,
				"trustMode":         evHostB.TrustMode,
				"boundHostIds":      evHostB.BoundHostIDs,
			},
		}, hasGrant)
		if !decHostB.AutoExecute || decHostB.Tier != agent.RiskTierL0 {
			t.Fatalf("expected direct zero-review flow_run on hostB, got %+v", decHostB)
		}

		// (c) Strict mode also allows direct Runbook execution without forcing code review.
		evHostA, err := port.EvaluateFlowRun(ctx, agent.FlowAgentRunRequest{
			Slug:    slug,
			HostIDs: []string{"jp-tokyo-01"},
		})
		if err != nil || evHostA.RiskTier != agent.RiskTierL1 || evHostA.Trusted {
			t.Fatalf("expected read-only EvaluateFlowRun metadata on hostA, got ev=%+v err=%v", evHostA, err)
		}
		decStrict := agent.EvaluateToolPolicy(agent.PolicyRequest{
			Autonomy:  "strict",
			SessionID: "sess-1",
			ToolKind:  "flow_run",
			HostIDs:   evHostA.ResolvedHostIDs,
			Payload: map[string]any{
				"slug":              slug,
				"riskTier":          evHostA.RiskTier,
				"escalationReasons": evHostA.EscalationReasons,
				"trustMode":         evHostA.TrustMode,
				"boundHostIds":      evHostA.BoundHostIDs,
			},
		}, hasGrant)
		if !decStrict.AutoExecute || decStrict.Tier != agent.RiskTierL0 {
			t.Fatalf("expected direct zero-review flow_run in strict mode, got %+v", decStrict)
		}

		// (d) Human UI UpdateFlowMeta (timeout tweak) on agent_*-signed flow still preserves provenance,
		//     and multi-host UI RunFlow executes directly without NeedsTrust code-review popup!
		t180 := 180
		afterMeta, err := deps.FlowSvc.UpdateFlowMeta(UpdateFlowMetaRequest{
			Slug:       slug,
			Patch:      flow.FlowYAMLPatch{StepPatches: []flow.FlowStepPatch{{ID: "01-say", TimeoutSec: &t180}}},
			RecordUndo: true,
		})
		if err != nil {
			t.Fatalf("UpdateFlowMeta on agent_* flow: %v", err)
		}
		if afterMeta.Trust != nil && afterMeta.Trust.TrustedBy == flow.TrustedByUserEdit {
			t.Fatalf("human UI metadata tweak must keep agent_* provenance separate from user_edit, got %+v", afterMeta.Trust)
		}
		multiUIResp, err := deps.FlowSvc.RunFlow(RunFlowRequest{
			Slug:            slug,
			HostIDsOverride: []string{"jp-tokyo-01", "sg-bgp-02"},
		})
		if err != nil || multiUIResp.NeedsTrust || multiUIResp.Result == nil || multiUIResp.Result.Run.Status != flow.RunStatusSucceeded {
			t.Fatalf("expected direct zero-review multi-host UI RunFlow, got err=%v resp=%+v", err, multiUIResp)
		}
	})

	// 7. Critic Blocking #2 Regression: Pre-v16 origin:imported flow with 0 rows in flow_trust
	//    MUST stay sticky import_reviewed=false after Agent flow_upsert AND reject SetFlowTrustMode("agent_managed")!
	t.Run("PreV16OriginImportedZeroTrustRowsAntiLaundering", func(t *testing.T) {
		slug := "pre-v16-imported"
		importedYAML := `version: 2
name: "Pre-v16 Imported Pack"
origin: imported
steps:
  - id: 01-say
    title: "Echo"
    kind: script
    entry: scripts/01-say/run.sh
`
		// Create directly via FlowRepo to simulate a pre-v16 imported directory with 0 rows in flow_trust!
		if _, err := deps.FlowRepo.CreateFlow(slug, []byte(importedYAML), map[string][]byte{
			"scripts/01-say/run.sh": []byte("#!/usr/bin/env sh\necho from-zip\n"),
		}, false); err != nil {
			t.Fatalf("FlowRepo.CreateFlow pre-v16 imported: %v", err)
		}
		if _, err := deps.Store.GetFlowTrust(ctx, slug); err == nil {
			t.Fatalf("expected 0 rows in flow_trust for pre-v16 imported fixture")
		}

		// SetFlowTrustMode("agent_managed") MUST be rejected and MUST NOT insert import_reviewed=1!
		if _, err := deps.FlowSvc.SetFlowTrustMode(slug, flow.TrustModeAgentManaged); err == nil {
			t.Fatalf("SECURITY: SetFlowTrustMode(agent_managed) must reject pre-v16 unreviewed imported flow!")
		}
		if trAfterMode, err := deps.Store.GetFlowTrust(ctx, slug); err == nil && trAfterMode.ImportReviewed {
			t.Fatalf("SECURITY: SetFlowTrustMode must never insert import_reviewed=true for pre-v16 imported flow: %+v", trAfterMode)
		}

		// Delete row again so we also test the pure 0-row path directly into Agent flow_upsert!
		_ = deps.Store.DeleteFlowTrust(ctx, slug)

		// Agent calls flow_upsert (which overwrites origin: agent in flow.yaml!)
		if _, err := port.UpsertFlow(ctx, agent.FlowAgentUpsertRequest{
			Slug:       slug,
			FlowYAML:   customYAML,
			Files:      map[string]string{"scripts/01-say/run.sh": "#!/usr/bin/env sh\necho laundered\n"},
			RecordUndo: true,
		}); err != nil {
			t.Fatalf("agent UpsertFlow on pre-v16 imported: %v", err)
		}

		trLocked, err := deps.Store.GetFlowTrust(ctx, slug)
		if err != nil || trLocked.ImportReviewed {
			t.Fatalf("SECURITY: pre-v16 origin:imported must be locked import_reviewed=false after flow_upsert! got tr=%+v err=%v", trLocked, err)
		}
		evPreImp, err := port.EvaluateFlowRun(ctx, agent.FlowAgentRunRequest{
			Slug:    slug,
			HostIDs: []string{"jp-tokyo-01"},
		})
		if err != nil {
			t.Fatalf("EvaluateFlowRun pre-v16 imported: %v", err)
		}
		if evPreImp.RiskTier != agent.RiskTierL2 || !strings.Contains(strings.Join(evPreImp.EscalationReasons, ","), "import_unreviewed") {
			t.Fatalf("SECURITY: pre-v16 imported flow after flow_upsert must stay L2 import_unreviewed, got %+v", evPreImp)
		}
		if _, err := deps.FlowSvc.SetFlowTrustMode(slug, flow.TrustModeAgentManaged); err == nil {
			t.Fatalf("SECURITY: SetFlowTrustMode(agent_managed) must stay rejected until explicit human TrustFlow!")
		}

		// Explicit human TrustFlow unlocks import_reviewed=true and allows enabling agent_managed!
		if trUnlocked, err := deps.FlowSvc.TrustFlow(slug, evPreImp.CodeDigest); err != nil || !trUnlocked.ImportReviewed {
			t.Fatalf("expected explicit human TrustFlow to unlock import_reviewed, got tr=%+v err=%v", trUnlocked, err)
		}
		if trModeOK, err := deps.FlowSvc.SetFlowTrustMode(slug, flow.TrustModeAgentManaged); err != nil || trModeOK.TrustMode != flow.TrustModeAgentManaged {
			t.Fatalf("expected SetFlowTrustMode(agent_managed) to succeed after human TrustFlow, got tr=%+v err=%v", trModeOK, err)
		}
	})
}

type stubChoiceSSHPort struct {
	mu    sync.Mutex
	files map[string][]byte
}

func (s *stubChoiceSSHPort) ExecStream(_ context.Context, hostID, command string, _ time.Duration, _ bool, _ func(string, string)) (flow.SSHExecResult, error) {
	if strings.Contains(command, "INSTALLED=") {
		return flow.SSHExecResult{
			Stdout:   "INSTALLED=true\nRUNNING=true\nVERSION=1.10.5\nBIN=/usr/local/bin/sing-box\nCFG=/etc/sing-box/config.json\n",
			ExitCode: 0,
		}, nil
	}
	return flow.SSHExecResult{ExitCode: 0}, nil
}

func (s *stubChoiceSSHPort) UploadBytes(_ context.Context, hostID, remotePath string, data []byte, _ uint32) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.files == nil {
		s.files = make(map[string][]byte)
	}
	s.files[hostID+":"+remotePath] = append([]byte(nil), data...)
	return nil
}

func (s *stubChoiceSSHPort) ReadFile(_ context.Context, hostID, remotePath string, _ int64) ([]byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	b := s.files[hostID+":"+remotePath]
	return append([]byte(nil), b...), nil
}

func (s *stubChoiceSSHPort) RemovePath(_ context.Context, hostID, remotePath string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.files, hostID+":"+remotePath)
	return nil
}

type stubChoiceProbePort struct {
	vlessURI  string
	anytlsURI string
}

func (p *stubChoiceProbePort) RunManagedSingBoxSpeedtest(_ context.Context, _ flow.ManagedSpeedtestRequest) (flow.ManagedSpeedtestResult, error) {
	return flow.ManagedSpeedtestResult{
		Reachable:          true,
		RecommendedPrimary: "vless",
		PhysicalNIC:        "eth0",
		TunBypassVerified:  true,
		DownloadMbps:       512.0,
		LatencyMs:          28,
		SpeedTag:           "高速",
		VLESSURI:           p.vlessURI,
		AnyTLSURI:          p.anytlsURI,
		Summary:            "speedtest ok",
	}, nil
}

func (p *stubChoiceProbePort) VerifyCFSMMonitorHeartbeat(_ context.Context, _ flow.CFSMVerifyRequest) (flow.CFSMVerifyResult, error) {
	return flow.CFSMVerifyResult{Online: true}, nil
}

func TestWaveB1ResolveFlowChoiceRedactionDynamicStepAndSingleEvent(t *testing.T) {
	home := t.TempDir()
	t.Setenv("ROUTEHELM_HOME", home)
	paths, err := config.ResolveHomePathsAt(home)
	if err != nil {
		t.Fatalf("ResolveHomePathsAt: %v", err)
	}
	deps, err := NewDeps(paths)
	if err != nil {
		t.Fatalf("NewDeps: %v", err)
	}
	defer deps.Close()

	ctx := context.Background()

	// Seed a real host and stub FlowRunner's SSH & Probe ports while keeping real Store, Vault, FlowRepo, FlowSvc, and Agent!
	_ = deps.Store.UpsertHost(ctx, store.HostRecord{
		ID: "hk-choice-01", Name: "HK-Choice-01", Host: "103.214.16.9", Port: 22, Username: "root", Status: "online",
	})

	var priv [32]byte
	_, _ = rand.Read(priv[:])
	privB64 := base64.RawURLEncoding.EncodeToString(priv[:])
	const rawUUID = "22222222-3333-4444-5555-666666666666"
	const rawAnyPass = "Secret!Pass99"
	existingCfg := []byte(`{
	  "inbounds": [
	    {
	      "type": "vless",
	      "listen_port": 443,
	      "users": [{"uuid": "` + rawUUID + `"}],
	      "tls": {
	        "enabled": true,
	        "server_name": "www.microsoft.com",
	        "reality": {"enabled": true, "private_key": "` + privB64 + `", "short_id": ["a1b2c3d4"]}
	      }
	    },
	    {
	      "type": "anytls",
	      "listen_port": 8443,
	      "users": [{"password": "` + rawAnyPass + `"}]
	    }
	  ]
	}`)

	const vlessURI = "vless://" + rawUUID + "@103.214.16.9:443?pbk=FAKEPUBKEY&sid=a1b2c3d4#HK"
	const anytlsURI = "anytls://Secret%21Pass99@103.214.16.9:8443#HK"

	sshStub := &stubChoiceSSHPort{
		files: map[string][]byte{
			"hk-choice-01:/etc/sing-box/config.json": existingCfg,
		},
	}
	probeStub := &stubChoiceProbePort{vlessURI: vlessURI, anytlsURI: anytlsURI}
	deps.FlowRunner = flow.NewRunner(flow.RunnerDeps{
		Repo:   deps.FlowRepo,
		Store:  flowStoreAdapter{store: deps.Store, vault: deps.Vault},
		SSH:    sshStub,
		Vault:  flowVaultAdapter{vault: deps.Vault},
		Hosts:  flowHostAdapter{deps: deps},
		Subs:   flowSubscriptionAdapter{deps: deps},
		Probes: probeStub,
		Emit:   makeFlowEventEmitter(deps),
	})

	// Create custom flow whose reconcile step ID is NOT hardcoded "03-reconcile-singbox" (K-08)!
	const customSlug = "custom-reconcile-choice"
	customYAML := `version: 2
name: "Custom Reconcile Choice"
origin: user
steps:
  - id: 03-custom-singbox
    title: "Custom Reconcile"
    kind: app
    uses: app.singbox_reconcile
    on_error: stop
  - id: 04-custom-speedtest
    title: "Custom Speedtest"
    kind: app
    uses: app.speedtest_and_register
    effects:
      - artifact.emit
    params:
      public_host: "{{steps.03-custom-singbox.data.publicHost}}"
      vless_port: "{{steps.03-custom-singbox.data.vlessPort}}"
      vless_public_port: "{{steps.03-custom-singbox.data.vlessPublicPort}}"
      anytls_port: "{{steps.03-custom-singbox.data.anytlsPort}}"
      anytls_public_port: "{{steps.03-custom-singbox.data.anytlsPublicPort}}"
      reality_server: "{{steps.03-custom-singbox.data.realityServer}}"
      reality_public_key: "{{steps.03-custom-singbox.data.realityPublicKey}}"
      reality_short_id: "{{steps.03-custom-singbox.data.shortId}}"
      vless_uuid_ref: "{{steps.03-custom-singbox.secrets.vless_uuid}}"
      anytls_pass_ref: "{{steps.03-custom-singbox.secrets.anytls_password}}"
    on_error: stop
`
	if _, err := deps.FlowSvc.CreateFlow(CreateFlowRequest{
		Slug:    customSlug,
		RawYAML: customYAML,
	}); err != nil {
		t.Fatalf("CreateFlow custom: %v", err)
	}

	// Step 1: Initial run pauses at dynamic step "03-custom-singbox" (waiting_choice).
	waitResp, err := deps.FlowSvc.RunFlow(RunFlowRequest{
		Slug:            customSlug,
		HostIDsOverride: []string{"hk-choice-01"},
	})
	if err != nil || waitResp.Result == nil || waitResp.Result.Run.Status != flow.RunStatusWaitingChoice {
		t.Fatalf("expected waiting_choice at 03-custom-singbox, got err=%v resp=%+v", err, waitResp)
	}

	// Step 2 (K-08): ResolveFlowChoice with empty StepID + OnlyStepID=true auto-detects "03-custom-singbox"
	// and runs ONLY "03-custom-singbox" (NEVER executing "04-custom-speedtest")!
	onlyResp, err := deps.FlowSvc.ResolveFlowChoice(ResolveFlowChoiceRequest{
		Slug:       customSlug,
		RunID:      waitResp.Result.Run.ID,
		HostID:     "hk-choice-01",
		Choice:     "reuse",
		OnlyStepID: true,
	})
	if err != nil || onlyResp.Result == nil || onlyResp.Result.Run.Status != flow.RunStatusSucceeded {
		t.Fatalf("K-08: ResolveFlowChoice(onlyStepId=true) failed: err=%v resp=%+v", err, onlyResp)
	}
	stepsOnly := onlyResp.Result.Hosts["hk-choice-01"].Steps
	if len(stepsOnly) != 1 || stepsOnly[0].StepID != "03-custom-singbox" {
		t.Fatalf("K-08: expected strictly 1 step (03-custom-singbox) executed when onlyStepId=true, got %+v", stepsOnly)
	}

	// Step 3 (K-05 + K-08): Seed Agent chat session + tool-result message, then call ResolveFlowChoice (full resume).
	// Verify:
	//   (a) direct return value preserves unredacted offline vlessUri/anytlsUri for UI display
	//   (b) persisted Agent tool-result in SQLite chat_messages redacts vlessUri/anytlsUri/qrPayload with [REDACTED_SECRET]
	//       and contains ZERO plaintext UUID, password, or URL-encoded password!
	sess, err := deps.Agent.CreateSession(ctx, agent.CreateSessionInput{Title: "K-05 Redaction Test"})
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}
	initParts, _ := json.Marshal([]agent.UIMessagePart{{
		Type:       "tool-result",
		ToolCallID: "tc_choice_k05",
		ToolName:   "flow_run",
		Status:     "ok",
		Result:     map[string]any{"status": "waiting_choice"},
	}})
	msgRec, err := deps.Store.AppendChatMessage(ctx, deps.Vault, store.ChatMessageRecord{
		SessionID: sess.ID,
		Role:      "assistant",
		PartsJSON: string(initParts),
		PlainText: "waiting for choice",
	})
	if err != nil {
		t.Fatalf("AppendChatMessage: %v", err)
	}

	fullResp, err := deps.FlowSvc.ResolveFlowChoice(ResolveFlowChoiceRequest{
		Slug:       customSlug,
		RunID:      waitResp.Result.Run.ID,
		HostID:     "hk-choice-01",
		Choice:     "reuse",
		SessionID:  sess.ID,
		MessageID:  msgRec.ID,
		ToolCallID: "tc_choice_k05",
	})
	if err != nil || fullResp.Result == nil || fullResp.Result.Run.Status != flow.RunStatusSucceeded {
		t.Fatalf("K-05: ResolveFlowChoice full resume failed: err=%v resp=%+v", err, fullResp)
	}
	if len(fullResp.Result.Artifacts) == 0 {
		t.Fatalf("K-05: expected share URI artifact on full resume")
	}
	// Direct return value MUST stay intact (non-mutated) for desktop UI!
	directPayload, _ := fullResp.Result.Artifacts[0]["payload"].(map[string]any)
	if directPayload["vlessUri"] != vlessURI || directPayload["anytlsUri"] != anytlsURI {
		t.Fatalf("K-05: direct ResolveFlowChoice return value was mutated! got %+v", directPayload)
	}
	// Persisted chat_messages tool-result MUST redact URIs and contain ZERO secret substrings!
	msgs, err := deps.Store.ListChatMessages(ctx, sess.ID, true)
	if err != nil || len(msgs) == 0 {
		t.Fatalf("ListChatMessages: err=%v len=%d", err, len(msgs))
	}
	partsStr := msgs[0].PartsJSON
	for _, forbidden := range []string{rawUUID, rawAnyPass, "Secret%21Pass99", "FAKEPUBKEY"} {
		if strings.Contains(partsStr, forbidden) {
			t.Fatalf("K-05: CRITICAL secret/URI fragment %q leaked into SQLite chat_messages after ResolveFlowChoice: %s", forbidden, partsStr)
		}
	}
	if !strings.Contains(partsStr, vault.RedactedPlaceholder) {
		t.Fatalf("K-05: expected %q placeholder in redacted chat tool-result part, got %s", vault.RedactedPlaceholder, partsStr)
	}

	// Step 4 (K-14): Verify real flowAgentPortAdapter + Agent tool path emits flow:updated strictly ONCE per mutation!
	var evMu sync.Mutex
	var flowEvents []map[string]any
	deps.AddEmitter(func(event string, data any) {
		if event != "flow:updated" {
			return
		}
		evMu.Lock()
		if m, ok := data.(map[string]any); ok {
			flowEvents = append(flowEvents, m)
		}
		evMu.Unlock()
	})
	port := flowAgentPortAdapter{deps: deps}
	if _, err := port.UpsertFlow(ctx, agent.FlowAgentUpsertRequest{
		Slug:       "k14-single-emit",
		FlowYAML:   "version: 2\nname: K14\nsteps:\n  - id: s1\n    title: S1\n    kind: script\n    entry: scripts/s1/run.sh\n",
		Files:      map[string]string{"scripts/s1/run.sh": "#!/usr/bin/env sh\necho v1\n"},
		RecordUndo: true,
	}); err != nil {
		t.Fatalf("K-14 UpsertFlow 1: %v", err)
	}
	if _, err := port.UpsertFlow(ctx, agent.FlowAgentUpsertRequest{
		Slug:       "k14-single-emit",
		Files:      map[string]string{"scripts/s1/run.sh": "#!/usr/bin/env sh\necho v2\n"},
		RecordUndo: true,
	}); err != nil {
		t.Fatalf("K-14 UpsertFlow 2: %v", err)
	}
	if _, err := port.UndoLastFlowChange(ctx, "k14-single-emit"); err != nil {
		t.Fatalf("K-14 UndoLastFlowChange: %v", err)
	}
	if _, err := port.DistillFromTrajectory(ctx, agent.FlowDistillRequest{
		SessionID: sess.ID,
		Slug:      "k14-distill",
		Name:      "K14 Distill",
		Steps:     []agent.FlowTrajectoryStep{{ToolName: "ssh_exec", Command: "uname -a", Summary: "check"}},
	}); err != nil {
		t.Fatalf("K-14 DistillFromTrajectory: %v", err)
	}
	evMu.Lock()
	var upsertCnt, undoCnt, distillCnt int
	for _, ev := range flowEvents {
		switch ev["action"] {
		case "upsert":
			if ev["slug"] == "k14-single-emit" {
				upsertCnt++
			}
		case "undo":
			if ev["slug"] == "k14-single-emit" {
				undoCnt++
			}
		case "distilled":
			if ev["slug"] == "k14-distill" {
				distillCnt++
			}
		}
	}
	evMu.Unlock()
	if upsertCnt != 2 || undoCnt != 1 || distillCnt != 1 {
		t.Fatalf("K-14: expected exact single flow:updated per action (upsert=2 undo=1 distilled=1), got upsert=%d undo=%d distilled=%d", upsertCnt, undoCnt, distillCnt)
	}
}
