package app

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"routehelm/internal/config"
	"routehelm/internal/store"
	"routehelm/internal/testfixtures/agenthttp"
	"routehelm/internal/testfixtures/sshserver"
	"routehelm/internal/vault"
)

func TestWave29FlowV2RPCsTrustDiffDataDirAndD8Bridge(t *testing.T) {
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

	// Verify D8 default autonomy & NormalizeAutonomy backward compatibility
	if deps.Config.Get().Agent.Autonomy != "smart" {
		t.Fatalf("expected default autonomy 'smart', got %q", deps.Config.Get().Agent.Autonomy)
	}
	if config.NormalizeAutonomy("controlled") != "strict" ||
		config.NormalizeAutonomy("hot-preview") != "smart" ||
		config.NormalizeAutonomy("auto_ops") != "auto_ops" {
		t.Fatalf("NormalizeAutonomy mapping broken")
	}

	sshSrv, err := sshserver.NewServer(t.TempDir())
	if err != nil {
		t.Fatalf("sshserver.NewServer: %v", err)
	}
	defer sshSrv.Close()

	httpSrv, err := agenthttp.NewServer()
	if err != nil {
		t.Fatalf("agenthttp.NewServer: %v", err)
	}
	defer httpSrv.Close()
	_ = httpSrv.SetMagpieRunning(true)
	t.Setenv("ROUTEHELM_MAGPIE_URL", httpSrv.MagpieURL())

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
		Username: "root", CredRef: pwMeta.Ref, Region: "Tokyo", TagsJSON: `["prod","edge"]`, Status: "online",
	})
	_ = deps.Store.UpsertHost(ctx, store.HostRecord{
		ID: "sg-bgp-02", Name: "SG-BGP-02", Host: "127.0.0.1", Port: sshSrv.Port("sg-bgp-02"),
		Username: "root", CredRef: pwMeta.Ref, Region: "Singapore", TagsJSON: `["staging"]`, Status: "offline",
	})

	ts, _ := newTestBridgeServer(t, deps, nil)

	ch, unsub := deps.SubscribeEvents()
	defer unsub()

	// 1. FlowService.ListTemplates + CreateFlow + WriteFlowFile + UndoLastAIChange
	tplRes := callRPC(t, ts.URL, "FlowService.ListTemplates", map[string]any{}, http.StatusOK)
	tplArr, _ := tplRes["result"].([]any)
	if len(tplArr) < 2 {
		t.Fatalf("expected >=2 Flow v2 templates, got %+v", tplRes)
	}

	createRes := callRPC(t, ts.URL, "FlowService.CreateFlow", map[string]any{
		"slug": "bridge-mutating-flow",
		"name": "Bridge Mutating Flow",
		"rawYaml": `version: 2
name: "Bridge Mutating Flow"
steps:
  - id: 01-marker
    title: "Write Marker"
    kind: script
    entry: scripts/01-marker/run.sh
`,
		"files": map[string]string{
			"scripts/01-marker/run.sh": "#!/usr/bin/env sh\nset -eu\necho \"marker-ok\"\n",
		},
	}, http.StatusOK)
	createdMap, _ := createRes["result"].(map[string]any)
	diffBefore, _ := createdMap["trustDiff"].(map[string]any)
	if diffBefore["trusted"] != false {
		t.Fatalf("newly created mutating flow must start untrusted, got %+v", diffBefore)
	}
	origDigest, _ := diffBefore["newDigest"].(string)

	// 2. UpdateBinding strictly in SQLite MUST NOT alter codeDigest!
	_ = callRPC(t, ts.URL, "FlowService.UpdateBinding", map[string]any{
		"slug":    "bridge-mutating-flow",
		"mode":    "static",
		"hostIds": []string{"jp-tokyo-01"},
	}, http.StatusOK)

	diffAfterBinding := callRPC(t, ts.URL, "FlowService.GetTrustDiff", map[string]any{
		"slug": "bridge-mutating-flow",
	}, http.StatusOK)
	dabMap, _ := diffAfterBinding["result"].(map[string]any)
	if dabMap["newDigest"] != origDigest {
		t.Fatalf("UpdateBinding must NEVER alter codeDigest! before=%q after=%q", origDigest, dabMap["newDigest"])
	}

	// 3. Untrusted RunFlow returns needsTrust=true + TrustDiff
	untrustedRun := callRPC(t, ts.URL, "FlowService.RunFlow", map[string]any{
		"slug": "bridge-mutating-flow",
	}, http.StatusOK)
	uRunMap, _ := untrustedRun["result"].(map[string]any)
	if uRunMap["needsTrust"] != true || uRunMap["trustDiff"] == nil {
		t.Fatalf("expected needsTrust=true for untrusted mutating flow, got %+v", uRunMap)
	}

	// 4. TrustFlow + 0-popup RunFlow -> succeeded + ListHostRuns + GetRunDetail
	_ = callRPC(t, ts.URL, "FlowService.TrustFlow", map[string]any{
		"slug":           "bridge-mutating-flow",
		"expectedDigest": origDigest,
	}, http.StatusOK)

	trustedRun := callRPC(t, ts.URL, "FlowService.RunFlow", map[string]any{
		"slug": "bridge-mutating-flow",
	}, http.StatusOK)
	tWrap, _ := trustedRun["result"].(map[string]any)
	tRes, _ := tWrap["result"].(map[string]any)
	tRec, _ := tRes["run"].(map[string]any)
	if tRec["status"] != "succeeded" {
		t.Fatalf("expected 0-popup succeeded run on trusted flow, got %+v", tWrap)
	}
	runID, _ := tRec["id"].(string)
	detRes := callRPC(t, ts.URL, "FlowService.GetRunDetail", map[string]any{"runId": runID}, http.StatusOK)
	detMap, _ := detRes["result"].(map[string]any)
	stepsArr, _ := detMap["steps"].([]any)
	if len(stepsArr) == 0 {
		t.Fatalf("expected persisted flow_run_steps in GetRunDetail, got %+v", detMap)
	}
	hostRunsRes := callRPC(t, ts.URL, "FlowService.ListHostRuns", map[string]any{"hostId": "jp-tokyo-01", "limit": 10}, http.StatusOK)
	hostRunsArr, _ := hostRunsRes["result"].([]any)
	if len(hostRunsArr) == 0 {
		t.Fatalf("expected ListHostRuns to return run for jp-tokyo-01, got %+v", hostRunsRes)
	}

	// 5. WriteFlowFile records Undo + changes digest -> UndoLastAIChange restores exact original digest!
	_ = callRPC(t, ts.URL, "FlowService.WriteFlowFile", map[string]any{
		"slug":       "bridge-mutating-flow",
		"relPath":    "scripts/01-marker/run.sh",
		"content":    "#!/usr/bin/env sh\nset -eu\necho \"modified-v2\"\n",
		"recordUndo": true,
	}, http.StatusOK)
	undoneRes := callRPC(t, ts.URL, "FlowService.UndoLastAIChange", map[string]any{
		"slug": "bridge-mutating-flow",
	}, http.StatusOK)
	undoneDiff, _ := undoneRes["result"].(map[string]any)["trustDiff"].(map[string]any)
	if undoneDiff["newDigest"] != origDigest {
		t.Fatalf("UndoLastAIChange should restore original codeDigest %q, got %+v", origDigest, undoneDiff)
	}

	// 6. ExportFlowZip + ImportFlowZip (origin=imported, untrusted)
	expRes := callRPC(t, ts.URL, "FlowService.ExportFlowZip", map[string]any{"slug": "bridge-mutating-flow"}, http.StatusOK)
	zipB64, _ := expRes["result"].(map[string]any)["zipBase64"].(string)
	if zipB64 == "" {
		t.Fatalf("expected non-empty zipBase64 from ExportFlowZip, got %+v", expRes)
	}
	impRes := callRPC(t, ts.URL, "FlowService.ImportFlowZip", map[string]any{
		"zipBase64":  zipB64,
		"targetSlug": "imported-copy",
	}, http.StatusOK)
	impFlow, _ := impRes["result"].(map[string]any)["flow"].(map[string]any)
	impDiff, _ := impFlow["trustDiff"].(map[string]any)
	if impDiff["trusted"] != false {
		t.Fatalf("imported flow must NEVER be auto-trusted, got %+v", impDiff)
	}

	// 7. DataDirInfo + ManagedSingBoxStatus RPCs
	ddRes := callRPC(t, ts.URL, "SettingsService.GetDataDirInfo", map[string]any{}, http.StatusOK)
	ddMap, _ := ddRes["result"].(map[string]any)
	if ddMap["dataDir"] == "" || ddMap["flowsDir"] == "" {
		t.Fatalf("unexpected GetDataDirInfo: %+v", ddMap)
	}
	sbRes := callRPC(t, ts.URL, "SettingsService.GetManagedSingBoxStatus", map[string]any{}, http.StatusOK)
	if sbRes["result"] == nil {
		t.Fatalf("expected ManagedSingBoxStatus result, got %+v", sbRes)
	}

	// Verify flow:updated events were broadcast
	sawFlowUpdated := false
	for len(ch) > 0 {
		ev := <-ch
		if ev.Event == "flow:updated" {
			sawFlowUpdated = true
			break
		}
	}
	if !sawFlowUpdated {
		t.Fatalf("expected flow:updated event emitted on Create/Trust/Write/Undo/Import")
	}

	// 8. D8 AgentService batch/scoped HITL HTTP Bridge endpoints validate inputs & map errors cleanly
	_ = callRPC(t, ts.URL, "AgentService.ApproveHITLBatch", map[string]any{
		"approvalIds":      []string{},
		"grantSessionHost": false,
	}, http.StatusBadRequest)
	_ = callRPC(t, ts.URL, "AgentService.RejectHITLBatch", map[string]any{
		"approvalIds": []string{},
		"reason":      "cancelled",
	}, http.StatusBadRequest)
	_ = callRPC(t, ts.URL, "AgentService.ApproveHITLWithScope", map[string]any{
		"approvalId":       "missing_approval_id",
		"editedCommand":    "",
		"grantSessionHost": true,
	}, http.StatusNotFound)
}

func TestWave26HostAutoTagsValidationAndUpdateHostIsolation(t *testing.T) {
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
	pwMeta, err := deps.Vault.Store(ctx, vault.ScopeSSH, "SSH PW", vault.KindSSHPassword, vault.SecretPayload{
		Secret:   "wave26-test-pw",
		Username: "root",
	})
	if err != nil {
		t.Fatalf("Vault.Store: %v", err)
	}
	if err := deps.Store.UpsertHost(ctx, store.HostRecord{
		ID:       "h-w26-iso",
		Name:     "Tokyo-W26",
		Host:     "203.0.113.55",
		Port:     22,
		Username: "root",
		CredRef:  pwMeta.Ref,
		Role:     "direct",
		TagsJSON: `["manual-keep"]`,
		Status:   "online",
	}); err != nil {
		t.Fatalf("UpsertHost: %v", err)
	}
	if _, err := deps.Store.UpsertHostAutoTags(ctx, "h-w26-iso", map[string]store.AutoTagEntry{
		store.AutoTagDimProbe:  {Value: "online", LabelZh: "探针在线", LabelEn: "Probe Online", Tone: "success", Source: "probe.hub"},
		store.AutoTagDimIPType: {Value: "native", LabelZh: "原生IP", LabelEn: "Native IP", Tone: "success", Source: "official.ip.quality"},
	}, nil); err != nil {
		t.Fatalf("UpsertHostAutoTags: %v", err)
	}

	ts, _ := newTestBridgeServer(t, deps, nil)

	// 1. Invalid auto-tag dimension on HostService.SetHostMutedAutoTags MUST return HTTP 400!
	_ = callRPC(t, ts.URL, "HostService.SetHostMutedAutoTags", map[string]any{
		"hostId":    "h-w26-iso",
		"mutedDims": []string{"not_a_real_dim"},
	}, http.StatusBadRequest)

	// 2. Valid mute + restore preserve manual tags_json 100%!
	mutedRes := callRPC(t, ts.URL, "HostService.SetHostMutedAutoTags", map[string]any{
		"hostId":    "h-w26-iso",
		"mutedDims": []string{"probe"},
	}, http.StatusOK)
	mutedBytes, _ := json.Marshal(mutedRes["result"])
	var mutedHost store.HostRecord
	if err := json.Unmarshal(mutedBytes, &mutedHost); err != nil {
		t.Fatalf("unmarshal mutedHost: %v", err)
	}
	if mutedHost.TagsJSON != `["manual-keep"]` || !strings.Contains(mutedHost.AutoTagsJSON, `"muted":["probe"]`) {
		t.Fatalf("unexpected mutedHost: tags=%s autoTags=%s", mutedHost.TagsJSON, mutedHost.AutoTagsJSON)
	}

	// 3. HostService.UpdateHost modifying manual tags & notes MUST preserve auto_tags_json (including muted)!
	updated, err := deps.HostSvc.UpdateHost(UpdateHostInput{
		ID:       "h-w26-iso",
		Name:     "Tokyo-W26-Edited",
		Host:     "203.0.113.55",
		Port:     22,
		Username: "root",
		CredMode: "keep",
		Role:     "direct",
		Tags:     []string{"manual-keep", "manual-added"},
		Notes:    "updated notes",
	})
	if err != nil {
		t.Fatalf("UpdateHost: %v", err)
	}
	if updated.TagsJSON != `["manual-keep","manual-added"]` {
		t.Fatalf("expected updated manual tags, got %s", updated.TagsJSON)
	}
	at := store.ParseHostAutoTags(updated.AutoTagsJSON)
	if at.Dims[store.AutoTagDimIPType].Value != "native" || len(at.Muted) != 1 || at.Muted[0] != "probe" {
		t.Fatalf("UpdateHost clobbered auto_tags_json! got %+v", at)
	}
}


func TestWave29ReadFlowFileAndInspectFlowRoundTripNoCorruption(t *testing.T) {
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
	const storedSecret = "VaultLiveSecret_Wave29_987654!"
	if _, err := deps.Vault.Store(ctx, vault.ScopeFlow, "Wave29 Test Secret", vault.KindFlowSecret, vault.SecretPayload{
		Secret: storedSecret,
	}); err != nil {
		t.Fatalf("Vault.Store: %v", err)
	}

	// 1. Materialize official vps-5step-onboarding template
	full, err := deps.FlowSvc.CreateFlow(CreateFlowRequest{
		TemplateID: "vps-5step-onboarding",
		Slug:       "vps-5step-onboarding",
	})
	if err != nil {
		t.Fatalf("CreateFlow vps-5step-onboarding: %v", err)
	}

	// 2. Every materialized template file MUST read back byte-identically with 0 [REDACTED_SECRET]
	for _, f := range full.Detail.Files {
		rawDisk, rerr := os.ReadFile(filepath.Join(full.Detail.Summary.DirPath, filepath.FromSlash(f.Path)))
		if rerr != nil {
			t.Fatalf("read disk %s: %v", f.Path, rerr)
		}
		got, err := deps.FlowSvc.ReadFlowFile("vps-5step-onboarding", f.Path)
		if err != nil {
			t.Fatalf("ReadFlowFile(%s): %v", f.Path, err)
		}
		if got != string(rawDisk) {
			t.Fatalf("ReadFlowFile(%s) mangled source content! contains REDACTED=%v", f.Path, strings.Contains(got, vault.RedactedPlaceholder))
		}
		if strings.Contains(got, vault.RedactedPlaceholder) {
			t.Fatalf("ReadFlowFile(%s) injected %s into clean template source", f.Path, vault.RedactedPlaceholder)
		}
	}

	// 3. Exact repro from live E2E #644: append harmless comment to scripts/03-deploy-singbox/run.sh and save -> round-trip must be byte-identical!
	targetRel := "scripts/03-deploy-singbox/run.sh"
	origScript, err := deps.FlowSvc.ReadFlowFile("vps-5step-onboarding", targetRel)
	if err != nil {
		t.Fatalf("ReadFlowFile %s: %v", targetRel, err)
	}
	if !strings.Contains(origScript, "${REALITY_PRIVATE_KEY:-}") || !strings.Contains(origScript, "awk '/PrivateKey:/{print $2}'") {
		t.Fatalf("expected shell variable & awk PrivateKey syntax in %s", targetRel)
	}
	edited := origScript + "\n# wave29-live-qa-diff-marker\n"
	if _, err := deps.FlowSvc.WriteFlowFile(WriteFlowFileRequest{
		Slug:       "vps-5step-onboarding",
		RelPath:    targetRel,
		Content:    edited,
		RecordUndo: true,
	}); err != nil {
		t.Fatalf("WriteFlowFile(%s) rejected clean shell edit: %v", targetRel, err)
	}
	roundTrip, err := deps.FlowSvc.ReadFlowFile("vps-5step-onboarding", targetRel)
	if err != nil {
		t.Fatalf("ReadFlowFile after save: %v", err)
	}
	if roundTrip != edited || strings.Contains(roundTrip, vault.RedactedPlaceholder) {
		t.Fatalf("round-trip mismatch after WriteFlowFile! corrupted=%v", strings.Contains(roundTrip, vault.RedactedPlaceholder))
	}

	// 4. Agent InspectFlow MUST also return uncorrupted scripts/03-deploy-singbox/run.sh
	insp, err := (flowAgentPortAdapter{deps: deps}).InspectFlow(ctx, "vps-5step-onboarding", true)
	if err != nil {
		t.Fatalf("InspectFlow: %v", err)
	}
	fc, _ := insp["fileContents"].(map[string]string)
	if fc == nil {
		// Handle map[string]any if converted via JSON
		if fca, ok := insp["fileContents"].(map[string]any); ok {
			gotInspect, _ := fca[targetRel].(string)
			if gotInspect != edited {
				t.Fatalf("InspectFlow mangled %s: contains REDACTED=%v", targetRel, strings.Contains(gotInspect, vault.RedactedPlaceholder))
			}
		} else {
			t.Fatalf("InspectFlow missing fileContents: %+v", insp)
		}
	} else if fc[targetRel] != edited {
		t.Fatalf("InspectFlow mangled %s: contains REDACTED=%v", targetRel, strings.Contains(fc[targetRel], vault.RedactedPlaceholder))
	}

	// 5. Real secrets MUST STILL be blocked on WriteFlowFile AND scrubbed on ReadFlowFile/InspectFlow!
	if _, err := deps.FlowSvc.WriteFlowFile(WriteFlowFileRequest{
		Slug:    "vps-5step-onboarding",
		RelPath: "scripts/03-deploy-singbox/leak.sh",
		Content: "echo " + storedSecret + "\n",
	}); err == nil {
		t.Fatalf("expected WriteFlowFile to reject registered Vault secret value")
	}
	if _, err := deps.FlowSvc.WriteFlowFile(WriteFlowFileRequest{
		Slug:    "vps-5step-onboarding",
		RelPath: "scripts/03-deploy-singbox/leak2.sh",
		Content: "API_KEY=sk-live1234567890abcdefghij\n",
	}); err == nil {
		t.Fatalf("expected WriteFlowFile to reject hardcoded sk- API token")
	}
	// If an external editor wrote a registered Vault secret directly onto disk, ReadFlowFile MUST still scrub it!
	extPath := filepath.Join(full.Detail.Summary.DirPath, "scripts", "03-deploy-singbox", "ext_secret.sh")
	if err := os.WriteFile(extPath, []byte("echo "+storedSecret+"\necho ${REALITY_PRIVATE_KEY:-}\n"), 0o600); err != nil {
		t.Fatalf("write ext_secret.sh: %v", err)
	}
	extRead, err := deps.FlowSvc.ReadFlowFile("vps-5step-onboarding", "scripts/03-deploy-singbox/ext_secret.sh")
	if err != nil {
		t.Fatalf("ReadFlowFile ext_secret.sh: %v", err)
	}
	if strings.Contains(extRead, storedSecret) || !strings.Contains(extRead, vault.RedactedPlaceholder) {
		t.Fatalf("ReadFlowFile failed to scrub registered Vault secret: %q", extRead)
	}
	if !strings.Contains(extRead, "${REALITY_PRIVATE_KEY:-}") {
		t.Fatalf("ReadFlowFile corrupted shell variable syntax alongside scrubbed secret: %q", extRead)
	}
}
