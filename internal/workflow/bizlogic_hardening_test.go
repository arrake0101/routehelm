package workflow_test

import (
	"context"
	"errors"
	"testing"

	"routehelm/internal/vault"
	"routehelm/internal/workflow"
)

func TestBizLogicWorkflowCircuitBreakerFailClosedHostFilterCronAndVaultRef(t *testing.T) {
	h := newWFHarness(t)
	ctx := context.Background()

	// 1. gate.circuit_breaker MUST fail CLOSED when metrics are missing / unprobed (including strict maxFraudScore=0)
	cbUnprobedDef := workflow.Definition{
		ID:   "wf_cb_fail_closed",
		Name: "Fail-Closed CB Test",
		Nodes: []workflow.Node{
			{ID: "t1", BlockType: "trigger.manual"},
			{ID: "g2", BlockType: "gate.circuit_breaker", Params: map[string]any{"maxFraudScore": 0, "maxRttMs": 100, "maxLossPct": 1.0}},
			{ID: "a1", BlockType: "action.ssh_exec", Params: map[string]any{"command": "mkdir -p /tmp/should_not_run_cb", "mutating": true}},
		},
		Edges: []workflow.Edge{
			{ID: "e1", FromNodeID: "t1", FromPort: "pass", ToNodeID: "g2"},
			{ID: "e2", FromNodeID: "g2", FromPort: "pass", ToNodeID: "a1"},
		},
	}
	mutBeforeCB := h.sshSrv.MutatingCount("jp-tokyo-01")
	runUnprobed, err := h.mgr.RunWorkflow(ctx, workflow.RunRequest{
		Definition: &cbUnprobedDef,
		HostIDs:    []string{"jp-tokyo-01"},
	})
	if err != nil {
		t.Fatalf("RunWorkflow cbUnprobedDef: %v", err)
	}
	if runUnprobed.Status != "circuit_broken" || runUnprobed.HostStates["jp-tokyo-01"].Status != "circuit_broken" {
		t.Fatalf("expected gate.circuit_breaker to fail CLOSED on unprobed host, got %+v", runUnprobed)
	}
	if h.sshSrv.MutatingCount("jp-tokyo-01") != mutBeforeCB {
		t.Fatalf("fail-closed gate.circuit_breaker allowed downstream mutating op!")
	}

	// 2. target.host_filter MUST exclude non-matching hosts even when req.HostIDs is explicitly provided!
	mutBefore := h.sshSrv.MutatingCount("sg-bgp-02")
	filterStrictDef := workflow.Definition{
		ID:   "wf_filter_strict",
		Name: "Strict Filter Test",
		Nodes: []workflow.Node{
			{ID: "t1", BlockType: "trigger.manual"},
			{ID: "s1", BlockType: "target.host_filter", Params: map[string]any{"role": "direct"}},
			{ID: "a1", BlockType: "action.ssh_exec", Params: map[string]any{"command": "mkdir -p /tmp/filtered_ok", "mutating": true}},
		},
		Edges: []workflow.Edge{
			{ID: "e1", FromNodeID: "t1", FromPort: "pass", ToNodeID: "s1"},
			{ID: "e2", FromNodeID: "s1", FromPort: "pass", ToNodeID: "a1"},
		},
	}
	runStrict, err := h.mgr.RunWorkflow(ctx, workflow.RunRequest{
		Definition: &filterStrictDef,
		HostIDs:    []string{"jp-tokyo-01", "sg-bgp-02"}, // jp-tokyo-01 is direct; sg-bgp-02 is relay!
		Mode:       "parallel",
	})
	if err != nil {
		t.Fatalf("RunWorkflow strict filter: %v", err)
	}
	if runStrict.HostStates["jp-tokyo-01"].Status != "pass" || runStrict.HostStates["sg-bgp-02"].Status != "skipped" {
		t.Fatalf("expected jp-tokyo-01 pass and sg-bgp-02 skipped by target.host_filter, got %+v", runStrict.HostStates)
	}
	if runStrict.Status != "partial" {
		t.Fatalf("expected run status 'partial' when 1 host passed and 1 skipped, got %q", runStrict.Status)
	}
	if h.sshSrv.MutatingCount("sg-bgp-02") != mutBefore {
		t.Fatalf("excluded host sg-bgp-02 had mutating ops executed!")
	}

	// 3. Disabled trigger.manual MUST short-circuit the DAG instead of firing downstream actions!
	mutBeforeJP := h.sshSrv.MutatingCount("jp-tokyo-01")
	disabledTrigDef := workflow.Definition{
		ID:   "wf_disabled_trigger",
		Name: "Disabled Trigger Test",
		Nodes: []workflow.Node{
			{ID: "t1", BlockType: "trigger.manual", Policy: workflow.ExecPolicy{Disabled: true}},
			{ID: "a1", BlockType: "action.ssh_exec", Params: map[string]any{"command": "mkdir -p /tmp/should_never_run", "mutating": true}},
		},
		Edges: []workflow.Edge{
			{ID: "e1", FromNodeID: "t1", FromPort: "pass", ToNodeID: "a1"},
		},
	}
	runDisTrig, err := h.mgr.RunWorkflow(ctx, workflow.RunRequest{
		Definition: &disabledTrigDef,
		HostIDs:    []string{"jp-tokyo-01"},
	})
	if err != nil {
		t.Fatalf("RunWorkflow disabled trigger: %v", err)
	}
	if runDisTrig.HostStates["jp-tokyo-01"].Status != "skipped" || h.sshSrv.MutatingCount("jp-tokyo-01") != mutBeforeJP {
		t.Fatalf("disabled trigger executed downstream mutating action! state=%+v", runDisTrig.HostStates["jp-tokyo-01"])
	}

	// 4. RetryRunHost MUST reject hostID not belonging to the run
	if _, err := h.mgr.RetryRunHost(ctx, runStrict.ID, "us-lax-03"); !errors.Is(err, workflow.ErrMissingHost) {
		t.Fatalf("expected ErrMissingHost for host outside run, got %v", err)
	}

	// 5. trigger.cron params.cronExpr syncs to def.CronExpr AND Workflow Vault refs block Delete/CleanupOrphans!
	probeMeta, err := h.v.Store(ctx, vault.ScopeProbe, "WF Probe Token", vault.KindProbeSecret, vault.SecretPayload{
		Secret: "probe-tok-protected-12345",
	})
	if err != nil {
		t.Fatalf("vault.Store probe: %v", err)
	}
	savedWF, err := h.mgr.SaveWorkflow(ctx, workflow.Definition{
		Name:        "Cron + Probe Vault Ref WF",
		CronEnabled: true,
		Nodes: []workflow.Node{
			{ID: "t_cron", BlockType: "trigger.cron", Params: map[string]any{"cronExpr": "15 4 * * *"}},
			{ID: "a_probe", BlockType: "action.probe_deploy", Params: map[string]any{"driver": "komari", "endpoint": "https://probe.example.com", "secretRef": probeMeta.Ref}},
		},
		Edges: []workflow.Edge{
			{ID: "e1", FromNodeID: "t_cron", FromPort: "pass", ToNodeID: "a_probe"},
		},
	})
	if err != nil {
		t.Fatalf("SaveWorkflow: %v", err)
	}
	if savedWF.CronExpr != "15 4 * * *" {
		t.Fatalf("expected trigger.cron params.cronExpr synced to def.CronExpr, got %q", savedWF.CronExpr)
	}
	if err := h.v.Delete(ctx, probeMeta.Ref); !errors.Is(err, vault.ErrCredentialInUse) {
		t.Fatalf("expected Vault.Delete blocked by active workflow reference, got %v", err)
	}
	cleaned, err := h.v.CleanupOrphans(ctx)
	if err != nil {
		t.Fatalf("CleanupOrphans: %v", err)
	}
	for _, delRef := range cleaned {
		if delRef == probeMeta.Ref {
			t.Fatalf("CleanupOrphans destroyed active workflow credential %s!", probeMeta.Ref)
		}
	}
	if err := h.mgr.DeleteWorkflow(ctx, savedWF.ID); err != nil {
		t.Fatalf("DeleteWorkflow: %v", err)
	}
	if err := h.v.Delete(ctx, probeMeta.Ref); err != nil {
		t.Fatalf("expected Vault.Delete to succeed after deleting workflow, got %v", err)
	}
}

func TestWorkflowNoDoubleInterpolationOrTemplateInjection(t *testing.T) {
	h := newWFHarness(t)
	ctx := context.Background()

	// Dynamic TriggerPayload carries untrusted text containing {{.Literal}} and {{ host.id }}.
	// workflow.Manager centrally interpolates {{ trigger.msg }} ONCE;
	// a second interpolation pass inside action.ssh_exec would either crash with ErrExpressionInvalid
	// or evaluate {{ host.id }} into "jp-tokyo-01" (template injection)!
	def := workflow.Definition{
		ID:   "wf_no_double_interp",
		Name: "No Double Interpolation Test",
		Nodes: []workflow.Node{
			{ID: "t1", BlockType: "trigger.manual"},
			{ID: "a1", BlockType: "action.ssh_exec", Params: map[string]any{
				"command":  `echo "{{ trigger.msg }}"`,
				"mutating": false,
			}},
		},
		Edges: []workflow.Edge{
			{ID: "e1", FromNodeID: "t1", FromPort: "pass", ToNodeID: "a1"},
		},
	}

	run, err := h.mgr.RunWorkflow(ctx, workflow.RunRequest{
		Definition:     &def,
		HostIDs:        []string{"jp-tokyo-01"},
		TriggerPayload: map[string]any{"msg": "{{.Literal}} {{ host.id }}"},
	})
	if err != nil {
		t.Fatalf("RunWorkflow: %v", err)
	}
	if run.Status != "passed" {
		t.Fatalf("expected workflow to pass without double-interpolation error, got status=%q steps=%+v", run.Status, run.Steps)
	}
	var outStdout string
	for _, st := range run.Steps {
		if st.NodeID == "a1" {
			outStdout, _ = st.Output["stdout"].(string)
		}
	}
	if outStdout == "" {
		t.Fatalf("expected a1 step stdout, got steps=%+v", run.Steps)
	}
	if !containsSubstr(outStdout, "{{.Literal}} {{ host.id }}") || containsSubstr(outStdout, "jp-tokyo-01") {
		t.Fatalf("expected literal untrusted braces preserved without double interpolation or injection, got %q", outStdout)
	}
}

func containsSubstr(s, sub string) bool {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return true
		}
	}
	return false
}
