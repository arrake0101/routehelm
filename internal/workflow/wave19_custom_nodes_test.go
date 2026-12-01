package workflow_test

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"routehelm/internal/agent"
	"routehelm/internal/config"
	"routehelm/internal/testfixtures/agenthttp"
	"routehelm/internal/vault"
	"routehelm/internal/workflow"
)

func boolPtrTest(v bool) *bool { return &v }

// TestWave19_Proof1_PackLocalBundle_CRLF_Ignores_And_SymlinkRejection verifies
// multi-file bundle packing: CRLF->LF conversion on scripts, binary preservation,
// ignore globs (.git, node_modules, generated, *.tmp), and symlink escape rejection.
func TestWave19_Proof1_PackLocalBundle_CRLF_Ignores_And_SymlinkRejection(t *testing.T) {
	dir := t.TempDir()
	mustWrite := func(rel string, data []byte) {
		t.Helper()
		full := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", rel, err)
		}
		if err := os.WriteFile(full, data, 0o644); err != nil {
			t.Fatalf("write %s: %v", rel, err)
		}
	}

	mustWrite("install.sh", []byte("#!/bin/sh\r\necho hello\r\n"))
	mustWrite("bin/asset.bin", []byte{0x00, 0x01, '\r', '\n', 0xff, 0xfe})
	mustWrite(".git/HEAD", []byte("ref: refs/heads/main\n"))
	mustWrite("node_modules/pkg/index.js", []byte("module.exports = 1;\n"))
	mustWrite("generated/old.json", []byte(`{"stale":true}`))
	mustWrite("scratch.tmp", []byte("ignore me"))
	mustWrite("notes.ignoreme", []byte("custom ignore"))

	tarGz, count, _, digest, err := workflow.PackLocalBundle(dir, []string{"*.ignoreme"}, true)
	if err != nil {
		t.Fatalf("PackLocalBundle failed: %v", err)
	}
	if count != 2 || digest == "" {
		t.Fatalf("expected 2 packed files + non-empty digest, got count=%d digest=%q", count, digest)
	}

	gzr, err := gzip.NewReader(bytes.NewReader(tarGz))
	if err != nil {
		t.Fatalf("gzip reader: %v", err)
	}
	defer gzr.Close()
	tr := tar.NewReader(gzr)
	got := map[string][]byte{}
	for {
		hdr, herr := tr.Next()
		if herr == io.EOF {
			break
		}
		if herr != nil {
			t.Fatalf("tar next: %v", herr)
		}
		b, _ := io.ReadAll(tr)
		got[hdr.Name] = b
	}
	if string(got["install.sh"]) != "#!/bin/sh\necho hello\n" {
		t.Fatalf("expected CRLF->LF conversion on install.sh, got %q", string(got["install.sh"]))
	}
	if !bytes.Equal(got["bin/asset.bin"], []byte{0x00, 0x01, '\r', '\n', 0xff, 0xfe}) {
		t.Fatalf("expected binary file preserved byte-for-byte, got %x", got["bin/asset.bin"])
	}
	for _, banned := range []string{".git/HEAD", "node_modules/pkg/index.js", "generated/old.json", "scratch.tmp", "notes.ignoreme"} {
		if _, exists := got[banned]; exists {
			t.Fatalf("expected ignored file %s to be excluded from bundle", banned)
		}
	}

	// InspectLocalScriptMeta on dir and file
	dirMeta := workflow.InspectLocalScriptMeta(dir, true, nil)
	if !dirMeta.Exists || !dirMeta.IsDir || dirMeta.FileCount < 2 || dirMeta.SHA256 == "" {
		t.Fatalf("unexpected dir meta: %+v", dirMeta)
	}
	fileMeta := workflow.InspectLocalScriptMeta(filepath.Join(dir, "install.sh"), false, nil)
	if !fileMeta.Exists || fileMeta.IsDir || fileMeta.DetectedInterpreter != "sh" || len(fileMeta.PreviewLines) < 2 {
		t.Fatalf("unexpected file meta: %+v", fileMeta)
	}

	// Symlink escape rejection (best-effort create; if Windows lacks symlink privilege, skip only symlink assertion)
	outside := filepath.Join(t.TempDir(), "secret.txt")
	_ = os.WriteFile(outside, []byte("outside secret"), 0o600)
	symPath := filepath.Join(dir, "escape-link.txt")
	if err := os.Symlink(outside, symPath); err == nil {
		if _, _, _, _, perr := workflow.PackLocalBundle(dir, nil, true); perr == nil || !strings.Contains(perr.Error(), "escapes bundle root") {
			t.Fatalf("expected symlink escape error from PackLocalBundle, got %v", perr)
		}
	}
}

// TestWave19_Proof2_LiveSFTPBundleUpload_FileReadRedaction_And_TempCleanup proves live
// SFTP bundle upload -> tar.gz extract -> Vault env injection -> file_read output with
// private-key & Vault secret redaction -> remote temp directory cleanup!
func TestWave19_Proof2_LiveSFTPBundleUpload_FileReadRedaction_And_TempCleanup(t *testing.T) {
	h := newWFHarness(t)
	ctx := context.Background()
	h.mgr.SetNodesDir(filepath.Join(h.homeDir, "nodes"))

	// Create bundle dir with CRLF script
	bundleDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(bundleDir, "deploy.sh"), []byte("#!/bin/sh\r\necho deploying\r\n"), 0o755); err != nil {
		t.Fatalf("write deploy.sh: %v", err)
	}

	secretMeta, err := h.v.Store(ctx, vault.ScopeGeneric, "Bundle Secret", vault.KindGenericSecret, vault.SecretPayload{
		Secret: "rh-bundle-secret-XYZ98765",
	})
	if err != nil {
		t.Fatalf("store secret: %v", err)
	}

	cn, err := h.mgr.SaveCustomNode(workflow.CustomNodeDef{
		ID:            "custom.singbox.bundle-proof",
		Name:          "Bundle Deploy Proof",
		Description:   "Packs local bundle and reads scrubbed client output",
		Category:      "remote",
		Origin:        "user",
		RiskLevel:     "write_confirm",
		DefaultTarget: "host",
		Inputs: []workflow.CustomNodeInputField{
			{Key: "targetHostId", Label: "Host", Type: "host", Required: true},
			{Key: "vlessPort", Label: "VLESS Port", Type: "number", DefaultValue: 11443, EnvName: "VLESS_PORT"},
			{Key: "apiSecretRef", Label: "API Secret", Type: "secret", DefaultValue: secretMeta.Ref, EnvName: "API_SECRET"},
		},
		Runner: workflow.CustomNodeRunner{
			Kind:       "script_remote",
			TimeoutSec: 30,
			Source: &workflow.ScriptSource{
				Kind:              "local_bundle",
				LocalDir:          bundleDir,
				EntryCommand:      "sh ./deploy.sh",
				ConvertCRLFToLF:   boolPtrTest(true),
				KeepRemoteTempDir: false,
			},
		},
		Outputs: []workflow.CustomNodeOutputSpec{
			{Key: "lfVerified", Label: "LF Verified", Type: "boolean", Extractor: "stdout_json", Path: "lfVerified"},
			{Key: "clientBundle", Label: "Client JSON", Type: "json", Extractor: "file_read", FilePath: "generated/client.json", SensitiveKeys: []string{"private_key"}},
		},
	})
	if err != nil {
		t.Fatalf("SaveCustomNode: %v", err)
	}

	wf, err := h.mgr.SaveWorkflow(ctx, workflow.Definition{
		Version: 2,
		Name:    "Bundle Upload Flow",
		Nodes: []workflow.Node{
			{ID: "trg", Type: "trigger.form", Target: "memory"},
			{
				ID:           "deploy",
				Type:         workflow.CustomNodeType,
				CustomNodeID: cn.ID,
				Label:        "Deploy Bundle",
				Target:       "host",
				Config: map[string]any{
					"customNodeId": cn.ID,
					"inputValues": map[string]any{
						"targetHostId": "jp-tokyo-01",
						"vlessPort":    11443,
						"apiSecretRef": secretMeta.Ref,
					},
				},
			},
		},
		Edges: []workflow.Edge{
			{ID: "e1", Source: "trg", SourceHandle: "out", Target: "deploy"},
		},
	})
	if err != nil {
		t.Fatalf("SaveWorkflow: %v", err)
	}

	// Wave 25: untrusted local_bundle workflow blocks at waiting_trust first, then runs 0-popup after TrustWorkflow!
	untrusted, err := h.mgr.RunWorkflow(ctx, workflow.RunRequest{
		WorkflowID: wf.ID,
		HostIDs:    []string{"jp-tokyo-01"},
	})
	if err != nil {
		t.Fatalf("RunWorkflow untrusted: %v", err)
	}
	if untrusted.Status != "waiting_trust" || untrusted.TrustOverview == nil || !untrusted.TrustOverview.RequiresTrust {
		t.Fatalf("expected untrusted local_bundle to pause at waiting_trust, got status=%s ov=%+v", untrusted.Status, untrusted.TrustOverview)
	}
	if _, err := h.mgr.TrustWorkflow(ctx, wf.ID, untrusted.TrustOverview.CurrentDigest); err != nil {
		t.Fatalf("TrustWorkflow: %v", err)
	}

	detail, err := h.mgr.RunWorkflow(ctx, workflow.RunRequest{
		WorkflowID: wf.ID,
		HostIDs:    []string{"jp-tokyo-01"},
	})
	if err != nil {
		t.Fatalf("RunWorkflow: %v", err)
	}
	if detail.Status != "passed" {
		t.Fatalf("expected passed, got %s (%s)", detail.Status, detail.Summary)
	}

	var deployStep *workflow.StepLogDTO
	for i := range detail.Steps {
		if detail.Steps[i].NodeID == "deploy" {
			deployStep = &detail.Steps[i]
			break
		}
	}
	if deployStep == nil {
		t.Fatalf("missing deploy step log")
	}
	if lf, _ := deployStep.Output["lfVerified"].(bool); !lf {
		t.Fatalf("expected lfVerified=true from CRLF->LF converted remote bundle, got %+v", deployStep.Output)
	}
	clientMap, ok := deployStep.Output["clientBundle"].(map[string]any)
	if !ok {
		t.Fatalf("expected file_read clientBundle JSON map, got %#v", deployStep.Output["clientBundle"])
	}
	if clientMap["vlessPort"] != "11443" {
		t.Fatalf("expected env-injected vlessPort=11443 in clientBundle, got %+v", clientMap)
	}
	if clientMap["private_key"] != "[REDACTED]" {
		t.Fatalf("expected private_key redacted in file_read output, got %v", clientMap["private_key"])
	}
	rawJSON, _ := json.Marshal(detail)
	if strings.Contains(string(rawJSON), "SUPER_SECRET_REALITY_PRIVKEY_999") ||
		strings.Contains(string(rawJSON), "MIIEvQIBADANBgkqhkiG9w0BAQEFAASCBKcwggSjAgEAAoIBAQ==") ||
		strings.Contains(string(rawJSON), "rh-bundle-secret-XYZ98765") {
		t.Fatalf("secret or private key leaked into workflow run detail: %s", string(rawJSON))
	}

	// Verify remote /tmp/rh-bundle-* temp dir + tar.gz + env were cleaned up!
	tmpDir := filepath.Join(h.sshSrv.FSRoot("jp-tokyo-01"), "tmp")
	entries, _ := os.ReadDir(tmpDir)
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), "rh-bundle-") {
			t.Fatalf("expected remote temp bundle artifact %q to be cleaned up, still exists in %s", e.Name(), tmpDir)
		}
	}
}

// TestWave19_Proof3_LocalFile_SHA256TrustPass_And_1ByteTamperHITLRetrigger proves
// pinned trustedSha256 executes cleanly without HITL, while modifying 1 single byte
// invalidates trust and re-triggers mandatory HITL approval carrying path + live SHA-256 + envKeys.
func TestWave19_Proof3_LocalFile_SHA256TrustPass_And_1ByteTamperHITLRetrigger(t *testing.T) {
	h := newWFHarness(t)
	ctx := context.Background()
	h.mgr.SetNodesDir(filepath.Join(h.homeDir, "nodes"))

	scriptPath := filepath.Join(t.TempDir(), "check.sh")
	origBody := []byte("#!/bin/sh\necho '{\"ok\":true,\"rev\":1}'\n")
	if err := os.WriteFile(scriptPath, origBody, 0o700); err != nil {
		t.Fatalf("write script: %v", err)
	}
	origSum := sha256.Sum256(origBody)
	origSHA := hex.EncodeToString(origSum[:])

	cn, err := h.mgr.SaveCustomNode(workflow.CustomNodeDef{
		ID:            "custom.localfile.trust-test",
		Name:          "Trusted Local Script",
		Description:   "Verifies SHA-256 trust pinning and 1-byte tamper HITL re-trigger",
		Category:      "remote",
		Origin:        "user",
		RiskLevel:     "write_confirm",
		DefaultTarget: "host",
		Inputs: []workflow.CustomNodeInputField{
			{Key: "targetHostId", Label: "Host", Type: "host", Required: true},
			{Key: "regionTag", Label: "Region", Type: "text", DefaultValue: "jp-1", EnvName: "REGION_TAG"},
		},
		Runner: workflow.CustomNodeRunner{
			Kind:       "script_remote",
			TimeoutSec: 30,
			Source: &workflow.ScriptSource{
				Kind:          "local_file",
				LocalPath:     scriptPath,
				Interpreter:   "sh",
				TrustedSHA256: origSHA,
			},
		},
		Outputs: []workflow.CustomNodeOutputSpec{
			{Key: "stdout", Label: "Stdout", Type: "string", Extractor: "stdout"},
		},
	})
	if err != nil {
		t.Fatalf("SaveCustomNode: %v", err)
	}

	wf, err := h.mgr.SaveWorkflow(ctx, workflow.Definition{
		Version: 2,
		Name:    "Local File Trust Flow",
		Nodes: []workflow.Node{
			{ID: "trg", Type: "trigger.form", Target: "memory"},
			{ID: "run_file", Type: workflow.CustomNodeType, CustomNodeID: cn.ID, Label: "Run Script", Target: "host", Config: map[string]any{"targetHostId": "jp-tokyo-01"}},
		},
		Edges: []workflow.Edge{
			{ID: "e1", Source: "trg", SourceHandle: "out", Target: "run_file"},
		},
	})
	if err != nil {
		t.Fatalf("SaveWorkflow: %v", err)
	}

	// 1. Trust the workflow version (pinning live local_file SHA-256) -> executes immediately with 0 popups!
	ov1, err := h.mgr.GetTrustOverview(ctx, wf, "en-US")
	if err != nil {
		t.Fatalf("GetTrustOverview: %v", err)
	}
	if _, err := h.mgr.TrustWorkflow(ctx, wf.ID, ov1.CurrentDigest); err != nil {
		t.Fatalf("TrustWorkflow: %v", err)
	}
	run1, err := h.mgr.RunWorkflow(ctx, workflow.RunRequest{WorkflowID: wf.ID, HostIDs: []string{"jp-tokyo-01"}})
	if err != nil {
		t.Fatalf("RunWorkflow trusted: %v", err)
	}
	if run1.Status != "passed" {
		t.Fatalf("expected trusted local_file to pass directly without popups, got status=%s", run1.Status)
	}

	// 2. Tamper with 1 single byte -> trust invalidated -> MUST block at waiting_trust with live SHA-256 + path + ScriptDrifted=true!
	tamperedBody := []byte("#!/bin/sh\necho '{\"ok\":true,\"rev\":2}'\n")
	if err := os.WriteFile(scriptPath, tamperedBody, 0o700); err != nil {
		t.Fatalf("write tampered script: %v", err)
	}
	newSum := sha256.Sum256(tamperedBody)
	newSHA := hex.EncodeToString(newSum[:])

	run2, err := h.mgr.RunWorkflow(ctx, workflow.RunRequest{WorkflowID: wf.ID, HostIDs: []string{"jp-tokyo-01"}})
	if err != nil {
		t.Fatalf("RunWorkflow tampered: %v", err)
	}
	if run2.Status != "waiting_trust" || run2.TrustOverview == nil {
		t.Fatalf("expected 1-byte tamper to trigger waiting_trust, got status=%s ov=%+v", run2.Status, run2.TrustOverview)
	}
	if !run2.TrustOverview.ScriptDrifted || run2.TrustOverview.Reason != "script_file_changed" {
		t.Fatalf("expected ScriptDrifted=true reason=script_file_changed, got %+v", run2.TrustOverview)
	}
	foundScriptStep := false
	for _, st := range run2.TrustOverview.Steps {
		if st.NodeID == "run_file" {
			foundScriptStep = true
			if st.ScriptSHA256 != newSHA || st.ScriptPath != scriptPath || !st.Drifted {
				t.Fatalf("unexpected trust step script metadata: %+v (want sha=%s path=%s)", st, newSHA, scriptPath)
			}
		}
	}
	if !foundScriptStep {
		t.Fatalf("missing run_file step in TrustOverview: %+v", run2.TrustOverview.Steps)
	}

	// 3. Re-trust with fresh live digest -> runs cleanly with 0 popups!
	resumed, err := h.mgr.RunWorkflow(ctx, workflow.RunRequest{
		WorkflowID:     wf.ID,
		HostIDs:        []string{"jp-tokyo-01"},
		TrustAndRun:    true,
		ExpectedDigest: run2.TrustOverview.CurrentDigest,
	})
	if err != nil {
		t.Fatalf("RunWorkflow TrustAndRun after drift: %v", err)
	}
	if resumed.Status != "passed" {
		t.Fatalf("expected re-trusted local_file run to pass, got %s (%s)", resumed.Status, resumed.Summary)
	}
}

// TestWave19_Proof4_RealTimeStepLogStreamingBeforeExit_And_SecretScrub proves multi-chunk
// workflow:step_log emission arrives BEFORE command exit AND scrubs Vault secrets in flight!
func TestWave19_Proof4_RealTimeStepLogStreamingBeforeExit_And_SecretScrub(t *testing.T) {
	h := newWFHarness(t)
	ctx := context.Background()

	var (
		mu              sync.Mutex
		chunks          []workflow.StepLogStreamChunk
		chunk1At        time.Time
		stepFinishedAt  time.Time
	)
	mgr := workflow.NewManager(h.st, h.v, h.cfg, h.eng, h.sshMgr, h.agtMgr, nil, func(event string, data any) {
		mu.Lock()
		defer mu.Unlock()
		if event == "workflow:step_log" {
			b, _ := json.Marshal(data)
			var c workflow.StepLogStreamChunk
			if json.Unmarshal(b, &c) == nil {
				chunks = append(chunks, c)
				if strings.Contains(c.Chunk, "stream-chunk-1-before-exit") && chunk1At.IsZero() {
					chunk1At = time.Now()
				}
			}
		} else if event == "workflow:step" {
			if m, ok := data.(map[string]any); ok && m["nodeId"] == "stream_node" && m["status"] == "passed" {
				stepFinishedAt = time.Now()
			}
		}
	}, nil)
	t.Cleanup(func() { _ = mgr.Close() })

	cn, err := mgr.SaveCustomNode(workflow.CustomNodeDef{
		ID:            "custom.stream.proof",
		Name:          "Stream Proof",
		Category:      "remote",
		Origin:        "user",
		RiskLevel:     "read_only",
		DefaultTarget: "host",
		Runner: workflow.CustomNodeRunner{
			Kind:       "script_remote",
			TimeoutSec: 20,
			Source: &workflow.ScriptSource{
				Kind:         "inline",
				Interpreter:  "sh",
				InlineScript: "RH_STREAM_TEST",
			},
		},
	})
	if err != nil {
		t.Fatalf("SaveCustomNode: %v", err)
	}

	wf, err := mgr.SaveWorkflow(ctx, workflow.Definition{
		Version: 2,
		Name:    "Streaming Log Flow",
		Nodes: []workflow.Node{
			{ID: "trg", Type: "trigger.form", Target: "memory"},
			{ID: "stream_node", Type: workflow.CustomNodeType, CustomNodeID: cn.ID, Label: "Stream Step", Target: "host", Config: map[string]any{"targetHostId": "jp-tokyo-01"}},
		},
		Edges: []workflow.Edge{
			{ID: "e1", Source: "trg", SourceHandle: "out", Target: "stream_node"},
		},
	})
	if err != nil {
		t.Fatalf("SaveWorkflow: %v", err)
	}

	detail, err := mgr.RunWorkflow(ctx, workflow.RunRequest{WorkflowID: wf.ID, HostIDs: []string{"jp-tokyo-01"}})
	if err != nil || detail.Status != "passed" {
		t.Fatalf("streaming run failed: status=%s err=%v", detail.Status, err)
	}

	mu.Lock()
	defer mu.Unlock()
	if chunk1At.IsZero() || stepFinishedAt.IsZero() {
		t.Fatalf("expected both chunk1At (%v) and stepFinishedAt (%v) recorded; chunks=%+v", chunk1At, stepFinishedAt, chunks)
	}
	if !chunk1At.Before(stepFinishedAt) || stepFinishedAt.Sub(chunk1At) < 80*time.Millisecond {
		t.Fatalf("expected chunk 1 emitted live BEFORE command exit (>=80ms earlier), got delta=%v", stepFinishedAt.Sub(chunk1At))
	}
	sawStderr := false
	for _, c := range chunks {
		if strings.Contains(c.Chunk, "sk-test-secret-TOKEN12345") {
			t.Fatalf("Vault secret leaked into live workflow:step_log chunk: %+v", c)
		}
		if c.Stream == "stderr" && strings.Contains(c.Chunk, "stream-stderr-line-3") {
			sawStderr = true
		}
	}
	if !sawStderr {
		t.Fatalf("expected stderr streaming chunk in workflow:step_log, got %+v", chunks)
	}
}

// TestWave19_Proof5_SubflowExecution_And_RecursionCycleRejection proves nested subflow
// execution passes outputs back cleanly AND rejects mutual recursion cycles!
func TestWave19_Proof5_SubflowExecution_And_RecursionCycleRejection(t *testing.T) {
	h := newWFHarness(t)
	ctx := context.Background()

	childWF, err := h.mgr.SaveWorkflow(ctx, workflow.Definition{
		Version: 2,
		Name:    "Subflow Child",
		Nodes: []workflow.Node{
			{ID: "c_trg", Type: "trigger.form", Target: "memory"},
			{ID: "c_xfm", Type: "data.transform", Target: "memory", Config: map[string]any{
				"mode":     "template",
				"template": "subflow-greet={{inputs.greeting}}",
			}},
		},
		Edges: []workflow.Edge{
			{ID: "ce1", Source: "c_trg", SourceHandle: "out", Target: "c_xfm"},
		},
	})
	if err != nil {
		t.Fatalf("SaveWorkflow child: %v", err)
	}

	subNode, err := h.mgr.SaveCustomNode(workflow.CustomNodeDef{
		ID:            "custom.sub.child",
		Name:          "Invoke Child Subflow",
		Category:      "custom",
		Origin:        "user",
		RiskLevel:     "read_only",
		DefaultTarget: "memory",
		Inputs: []workflow.CustomNodeInputField{
			{Key: "greeting", Label: "Greeting", Type: "text", DefaultValue: "world"},
		},
		Runner: workflow.CustomNodeRunner{
			Kind:              "subflow",
			SubflowWorkflowID: childWF.ID,
			SubflowInputMap:   map[string]string{"greeting": "{{inputs.greeting}}"},
		},
	})
	if err != nil {
		t.Fatalf("SaveCustomNode subNode: %v", err)
	}

	parentWF, err := h.mgr.SaveWorkflow(ctx, workflow.Definition{
		Version: 2,
		Name:    "Parent Calling Subflow",
		Nodes: []workflow.Node{
			{ID: "p_trg", Type: "trigger.form", Target: "memory"},
			{ID: "p_sub", Type: workflow.CustomNodeType, CustomNodeID: subNode.ID, Label: "Run Child", Target: "memory"},
		},
		Edges: []workflow.Edge{
			{ID: "pe1", Source: "p_trg", SourceHandle: "out", Target: "p_sub"},
		},
	})
	if err != nil {
		t.Fatalf("SaveWorkflow parent: %v", err)
	}

	res, err := h.mgr.RunWorkflow(ctx, workflow.RunRequest{
		WorkflowID: parentWF.ID,
		Inputs:     map[string]any{"greeting": "routehelm-v19"},
	})
	if err != nil || res.Status != "passed" {
		t.Fatalf("subflow parent run failed: status=%s err=%v", res.Status, err)
	}
	foundChildOut := false
	for _, s := range res.Steps {
		if s.NodeID == "p_sub" && s.Output["text"] == "subflow-greet=routehelm-v19" {
			foundChildOut = true
		}
	}
	if !foundChildOut {
		t.Fatalf("expected child subflow output flattened onto p_sub, got steps=%+v", res.Steps)
	}

	// Self-recursive cycle MUST be rejected with ErrSubflowCycle!
	cycWF, err := h.mgr.SaveWorkflow(ctx, workflow.Definition{
		Version: 2,
		Name:    "Recursive Subflow A",
		Nodes:   []workflow.Node{{ID: "t", Type: "trigger.form", Target: "memory"}},
	})
	if err != nil {
		t.Fatalf("SaveWorkflow cycle seed: %v", err)
	}
	cycNode, err := h.mgr.SaveCustomNode(workflow.CustomNodeDef{
		ID:            "custom.sub.selfcycle",
		Name:          "Self Recursive Node",
		Category:      "custom",
		Origin:        "user",
		RiskLevel:     "read_only",
		DefaultTarget: "memory",
		Runner: workflow.CustomNodeRunner{
			Kind:              "subflow",
			SubflowWorkflowID: cycWF.ID,
		},
	})
	if err != nil {
		t.Fatalf("SaveCustomNode cycNode: %v", err)
	}
	cycWF.Nodes = append(cycWF.Nodes, workflow.Node{ID: "recurse", Type: workflow.CustomNodeType, CustomNodeID: cycNode.ID, Label: "Recurse", Target: "memory"})
	cycWF.Edges = []workflow.Edge{{ID: "ce", Source: "t", SourceHandle: "out", Target: "recurse"}}
	if _, err := h.mgr.SaveWorkflow(ctx, cycWF); err != nil {
		t.Fatalf("SaveWorkflow recursive: %v", err)
	}
	cycRes, err := h.mgr.RunWorkflow(ctx, workflow.RunRequest{WorkflowID: cycWF.ID})
	if err != nil {
		t.Fatalf("RunWorkflow cycle returned unexpected error: %v", err)
	}
	if cycRes.Status != "failed" || !strings.Contains(cycRes.Summary, "subflow recursion") {
		for _, st := range cycRes.Steps {
			if strings.Contains(st.ErrorText, "subflow recursion") {
				goto cycleBlocked
			}
		}
		t.Fatalf("expected subflow recursion cycle rejection, got status=%s summary=%q steps=%+v", cycRes.Status, cycRes.Summary, cycRes.Steps)
	}
cycleBlocked:
}

// TestWave19_Proof6_CustomNodesDiskCRUD_Reset_ImportExport_And_RemoteURLSHA256 proves
// ~/.routehelm/nodes/*.json persistence, 5 official transparent presets, reset, import/export,
// path-traversal rejection, and remote_url SHA-256 verification.
func TestWave19_Proof6_CustomNodesDiskCRUD_Reset_ImportExport_And_RemoteURLSHA256(t *testing.T) {
	nodesDir := filepath.Join(t.TempDir(), "nodes")
	reg := workflow.NewCustomNodeRegistry(nodesDir)

	list := reg.List()
	if len(list) != 6 {
		t.Fatalf("expected 6 seeded official preset nodes, got %d", len(list))
	}
	bannedZH := []string{"VPS", "HITL", "积木", "金丝雀", "硬熔断", "Schema", "物理网卡"}
	for _, cn := range list {
		for _, ban := range bannedZH {
			if strings.Contains(cn.Name, ban) || strings.Contains(cn.Description, ban) {
				t.Fatalf("official preset %s contains banned jargon %q", cn.ID, ban)
			}
		}
		if _, err := os.Stat(filepath.Join(nodesDir, cn.ID+".json")); err != nil {
			t.Fatalf("expected seeded JSON file for %s: %v", cn.ID, err)
		}
	}

	// Path-traversal ID rejected
	if _, err := reg.Save(workflow.CustomNodeDef{
		ID:   "../escape",
		Name: "Bad",
		Runner: workflow.CustomNodeRunner{
			Kind:   "script_remote",
			Source: &workflow.ScriptSource{Kind: "inline", InlineScript: "echo hi"},
		},
	}); !errors.Is(err, workflow.ErrCustomNodeInvalid) {
		t.Fatalf("expected ErrCustomNodeInvalid for traversal ID, got %v", err)
	}

	// Edit official preset, reload from disk, then ResetOfficial
	sb, err := reg.Get("official.protocol.singbox")
	if err != nil {
		t.Fatalf("Get official.protocol.singbox: %v", err)
	}
	sb.Description = "User customized sing-box source"
	if _, err := reg.Save(sb); err != nil {
		t.Fatalf("Save edited official: %v", err)
	}
	reloaded := workflow.NewCustomNodeRegistry(nodesDir)
	gotEdited, _ := reloaded.Get("official.protocol.singbox")
	if gotEdited.Description != "User customized sing-box source" {
		t.Fatalf("expected persisted edit across reload, got %q", gotEdited.Description)
	}
	if err := reloaded.Delete("official.protocol.singbox"); !errors.Is(err, workflow.ErrOfficialImmutable) {
		t.Fatalf("expected ErrOfficialImmutable deleting official preset, got %v", err)
	}
	reset, err := reloaded.ResetOfficial("official.protocol.singbox")
	if err != nil || reset.Description == "User customized sing-box source" {
		t.Fatalf("ResetOfficial failed: %+v (%v)", reset, err)
	}

	// Duplicate, ExportJSON, ImportJSON, Delete
	dup, err := reloaded.Duplicate("official.host.facts", "My Host Facts Copy")
	if err != nil || dup.Origin != "user" {
		t.Fatalf("Duplicate failed: %+v (%v)", dup, err)
	}
	exported, err := reloaded.ExportJSON(dup.ID)
	if err != nil || !strings.Contains(exported, "My Host Facts Copy") {
		t.Fatalf("ExportJSON failed: %v", err)
	}
	imported, err := reloaded.ImportJSON(exported)
	if err != nil || imported.Name != "My Host Facts Copy" {
		t.Fatalf("ImportJSON failed: %+v (%v)", imported, err)
	}
	if err := reloaded.Delete(dup.ID); err != nil {
		t.Fatalf("Delete user node failed: %v", err)
	}
	if _, err := os.Stat(filepath.Join(nodesDir, dup.ID+".json")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected user node file removed on delete, err=%v", err)
	}

	// remote_url SHA-256 verification (match passes, mismatch fails!)
	h := newWFHarness(t)
	scriptBody := []byte("#!/bin/sh\necho '{\"remote\":\"ok\"}'\n")
	goodSum := sha256.Sum256(scriptBody)
	goodSHA := hex.EncodeToString(goodSum[:])
	badSHA := strings.Repeat("0", 64)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(scriptBody)
	}))
	t.Cleanup(srv.Close)

	goodNode, err := h.mgr.SaveCustomNode(workflow.CustomNodeDef{
		ID:            "custom.remote.goodsha",
		Name:          "Remote Good SHA",
		Category:      "remote",
		Origin:        "user",
		RiskLevel:     "read_only",
		DefaultTarget: "host",
		Runner: workflow.CustomNodeRunner{
			Kind:       "script_remote",
			TimeoutSec: 20,
			Source: &workflow.ScriptSource{
				Kind:           "remote_url",
				URL:            srv.URL + "/run.sh",
				RemoteKind:     "script",
				ExpectedSHA256: goodSHA,
			},
		},
	})
	if err != nil {
		t.Fatalf("SaveCustomNode goodNode: %v", err)
	}
	badNode, err := h.mgr.SaveCustomNode(workflow.CustomNodeDef{
		ID:            "custom.remote.badsha",
		Name:          "Remote Bad SHA",
		Category:      "remote",
		Origin:        "user",
		RiskLevel:     "read_only",
		DefaultTarget: "host",
		Runner: workflow.CustomNodeRunner{
			Kind:       "script_remote",
			TimeoutSec: 20,
			Source: &workflow.ScriptSource{
				Kind:           "remote_url",
				URL:            srv.URL + "/run.sh",
				RemoteKind:     "script",
				ExpectedSHA256: badSHA,
			},
		},
	})
	if err != nil {
		t.Fatalf("SaveCustomNode badNode: %v", err)
	}

	ctx := context.Background()
	wfGood, _ := h.mgr.SaveWorkflow(ctx, workflow.Definition{
		Version: 2,
		Name:    "Remote Good",
		Nodes: []workflow.Node{
			{ID: "t", Type: "trigger.form", Target: "memory"},
			{ID: "r", Type: workflow.CustomNodeType, CustomNodeID: goodNode.ID, Target: "host", Config: map[string]any{"targetHostId": "jp-tokyo-01"}},
		},
		Edges: []workflow.Edge{{ID: "e1", Source: "t", SourceHandle: "out", Target: "r"}},
	})
	resGood, err := h.mgr.RunWorkflow(ctx, workflow.RunRequest{WorkflowID: wfGood.ID, HostIDs: []string{"jp-tokyo-01"}})
	if err != nil || resGood.Status != "passed" {
		t.Fatalf("expected pinned matching remote_url to pass, got status=%s err=%v", resGood.Status, err)
	}

	wfBad, _ := h.mgr.SaveWorkflow(ctx, workflow.Definition{
		Version: 2,
		Name:    "Remote Bad",
		Nodes: []workflow.Node{
			{ID: "t", Type: "trigger.form", Target: "memory"},
			{ID: "r", Type: workflow.CustomNodeType, CustomNodeID: badNode.ID, Target: "host", Config: map[string]any{"targetHostId": "jp-tokyo-01"}},
		},
		Edges: []workflow.Edge{{ID: "e1", Source: "t", SourceHandle: "out", Target: "r"}},
	})
	resBad, err := h.mgr.RunWorkflow(ctx, workflow.RunRequest{WorkflowID: wfBad.ID, HostIDs: []string{"jp-tokyo-01"}})
	if err != nil {
		t.Fatalf("RunWorkflow badSha unexpected err: %v", err)
	}
	if resBad.Status != "failed" {
		t.Fatalf("expected SHA-256 mismatch to fail execution, got status=%s", resBad.Status)
	}
}

// TestWave19_Proof7_AgentTools_CustomNodeListAndHITLGatedSave proves side-panel Agent
// can list custom nodes read-only and save a new write/local custom node via mandatory HITL approval!
func TestWave19_Proof7_AgentTools_CustomNodeListAndHITLGatedSave(t *testing.T) {
	h := newWFHarness(t)
	ctx := context.Background()
	nodesDir := filepath.Join(h.homeDir, "nodes")
	h.mgr.SetNodesDir(nodesDir)
	h.agtMgr.SetWorkflowPort(h.mgr)

	// Enable workflowEdit capability explicitly (HITL token -> confirm)
	prevPatch, err := h.cfg.Patch(config.PatchRequest{
		Caller: "user",
		Ops:    []config.PatchOp{{Path: "agent.capabilities.workflowEdit", Value: true}},
	})
	if err != nil && !errors.Is(err, config.ErrHITLRequired) {
		t.Fatalf("enable workflowEdit: %v", err)
	}
	if prevPatch.HITLCard != nil && prevPatch.HITLCard.Token != "" {
		if _, err := h.cfg.Patch(config.PatchRequest{
			Caller:        "user",
			ApprovalToken: prevPatch.HITLCard.Token,
			Ops:           []config.PatchOp{{Path: "agent.capabilities.workflowEdit", Value: true}},
		}); err != nil {
			t.Fatalf("confirm enable workflowEdit: %v", err)
		}
	}

	sess, err := h.agtMgr.CreateSession(ctx, agent.CreateSessionInput{
		Title:   "Agent Custom Node Session",
		HostIDs: []string{"jp-tokyo-01"},
	})
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}

	hasToolFalse := false
	hasToolTrue := true
	h.httpSrv.SetLLMRules([]agenthttp.LLMRule{
		{
			Target:             "oai",
			UserPromptContains: "create-disk-node",
			HasToolResult:      &hasToolFalse,
			OneShot:            true,
			Action:             "stream_script",
			Script: []agenthttp.ScriptStep{
				{
					Kind:       "tool_call",
					ToolCallID: "call_cn_list",
					ToolName:   "custom_node_list",
					Arguments:  `{}`,
				},
				{
					Kind:       "tool_call",
					ToolCallID: "call_cn_save",
					ToolName:   "custom_node_save",
					Arguments:  `{"id":"custom.agent.disk-check","name":"Agent Disk Health","description":"Checks disk usage on remote host","category":"remote","riskLevel":"write_confirm","runner":{"kind":"script_remote","source":{"kind":"inline","interpreter":"sh","inlineScript":"df -h /"}}}`,
				},
			},
		},
		{
			Target:             "oai",
			UserPromptContains: "create-disk-node",
			HasToolResult:      &hasToolTrue,
			OneShot:            true,
			Action:             "stream_script",
			Script:             []agenthttp.ScriptStep{{Kind: "text", Text: "Registered Agent Disk Health custom node."}},
		},
	})

	ack, err := h.agtMgr.SendMessage(ctx, agent.SendMessageInput{
		SessionID: sess.ID,
		Prompt:    "create-disk-node",
		HostIDs:   []string{"jp-tokyo-01"},
	})
	if err != nil {
		t.Fatalf("SendMessage: %v", err)
	}
	_ = h.agtMgr.WaitRun(ctx, ack.RunID)

	pending, err := h.agtMgr.ListPendingHITL(ctx)
	if err != nil || len(pending) == 0 {
		t.Fatalf("expected pending HITL for custom_node_save, got pending=%+v err=%v", pending, err)
	}
	app := pending[0]
	if app.Kind != "custom_node_save" {
		t.Fatalf("expected custom_node_save HITL kind, got %s", app.Kind)
	}
	// Must NOT exist on disk before human approval!
	if _, err := h.mgr.GetCustomNode("custom.agent.disk-check"); err == nil {
		t.Fatalf("custom node must not be registered before HITL approval")
	}

	// Approve -> must persist cleanly to ~/.routehelm/nodes/custom.agent.disk-check.json!
	if _, err := h.agtMgr.ApproveHITL(ctx, app.ApprovalID, "", "", ""); err != nil {
		t.Fatalf("ApproveHITL: %v", err)
	}
	saved, err := h.mgr.GetCustomNode("custom.agent.disk-check")
	if err != nil || saved.Origin != "agent" {
		t.Fatalf("expected approved agent custom node persisted, got %+v (%v)", saved, err)
	}
	if _, err := os.Stat(filepath.Join(nodesDir, "custom.agent.disk-check.json")); err != nil {
		t.Fatalf("expected custom node JSON on disk after approval: %v", err)
	}
}

// TestWave19_ReviewHardening_SecurityAndRedactionRegressions covers Phase 2 adversarial review
// hardening: HITL resume TOCTOU SHA-256 tamper rejection, stdout JSON sensitive-key stripping,
// remote relative file_read traversal blocking, Windows reserved ID rejection, VaultRefScanner
// runner.args coverage, and Agent sftp_render HITL bypass prevention.
func TestWave19_ReviewHardening_SecurityAndRedactionRegressions(t *testing.T) {
	h := newWFHarness(t)
	ctx := context.Background()
	nodesDir := filepath.Join(h.homeDir, "nodes")
	h.mgr.SetNodesDir(nodesDir)
	h.agtMgr.SetWorkflowPort(h.mgr)

	// 1. Windows reserved device IDs MUST be rejected
	for _, badID := range []string{"CON", "nul.custom", "COM1", "LPT2.node"} {
		if _, err := h.mgr.SaveCustomNode(workflow.CustomNodeDef{
			ID:   badID,
			Name: "Reserved ID",
			Runner: workflow.CustomNodeRunner{
				Kind:   "script_remote",
				Source: &workflow.ScriptSource{Kind: "inline", InlineScript: "echo hi"},
			},
		}); !errors.Is(err, workflow.ErrCustomNodeInvalid) {
			t.Fatalf("expected ErrCustomNodeInvalid for reserved ID %q, got %v", badID, err)
		}
	}

	// 2. VaultRefScanner MUST track vault:// handles in custom node runner.args
	argSecret, err := h.v.Store(ctx, vault.ScopeGeneric, "CLI Arg Token", vault.KindGenericSecret, vault.SecretPayload{
		Secret: "arg-secret-998877",
	})
	if err != nil {
		t.Fatalf("store arg secret: %v", err)
	}
	if _, err := h.mgr.SaveCustomNode(workflow.CustomNodeDef{
		ID:            "custom.vault.args-ref",
		Name:          "Vault Args Node",
		Category:      "remote",
		Origin:        "user",
		RiskLevel:     "read_only",
		DefaultTarget: "host",
		Runner: workflow.CustomNodeRunner{
			Kind:   "script_remote",
			Args:   []string{"--token", argSecret.Ref},
			Source: &workflow.ScriptSource{Kind: "inline", InlineScript: "echo ok"},
		},
	}); err != nil {
		t.Fatalf("SaveCustomNode args ref: %v", err)
	}
	scanned, err := h.mgr.VaultRefScanner()(ctx)
	if err != nil {
		t.Fatalf("VaultRefScanner: %v", err)
	}
	if len(scanned[argSecret.Ref]) == 0 {
		t.Fatalf("expected VaultRefScanner to include custom node runner.args ref %s, got %+v", argSecret.Ref, scanned)
	}

	// 3. stdout out["json"] MUST strip default & declared sensitive keys (never leak private_key!)
	secNode, err := h.mgr.SaveCustomNode(workflow.CustomNodeDef{
		ID:            "custom.stdout.redact-json",
		Name:          "Stdout JSON Redaction",
		Category:      "local",
		Origin:        "user",
		RiskLevel:     "read_only",
		DefaultTarget: "local",
		Runner: workflow.CustomNodeRunner{
			Kind: "script_local",
			Source: &workflow.ScriptSource{
				Kind:         "inline",
				Interpreter:  "auto",
				InlineScript: `echo {"ok":true,"private_key":"LEAKED_PRIV_KEY_001","custom_token":"LEAKED_CUSTOM_002"}`,
			},
		},
		Outputs: []workflow.CustomNodeOutputSpec{
			{Key: "ok", Label: "OK", Type: "boolean", Extractor: "stdout_json", Path: "ok", SensitiveKeys: []string{"custom_token"}},
		},
	})
	if err != nil {
		t.Fatalf("SaveCustomNode secNode: %v", err)
	}
	wfSec, err := h.mgr.SaveWorkflow(ctx, workflow.Definition{
		Version: 2,
		Name:    "Stdout Redact Flow",
		Nodes: []workflow.Node{
			{ID: "trg", Type: "trigger.form", Target: "memory"},
			{ID: "run", Type: workflow.CustomNodeType, CustomNodeID: secNode.ID, Target: "local", Config: map[string]any{"requiresApproval": false}},
		},
		Edges: []workflow.Edge{{ID: "e1", Source: "trg", SourceHandle: "out", Target: "run"}},
	})
	if err != nil {
		t.Fatalf("SaveWorkflow sec: %v", err)
	}
	secRun, err := h.mgr.RunWorkflow(ctx, workflow.RunRequest{WorkflowID: wfSec.ID})
	if err != nil || secRun.Status != "passed" {
		t.Fatalf("secRun failed: status=%s err=%v", secRun.Status, err)
	}
	secJSON, _ := json.Marshal(secRun)
	if strings.Contains(string(secJSON), "LEAKED_PRIV_KEY_001") || strings.Contains(string(secJSON), "LEAKED_CUSTOM_002") {
		t.Fatalf("sensitive key leaked into custom node out[\"json\"]: %s", string(secJSON))
	}

	// 4. HITL resume TOCTOU defense: modifying local_file AFTER waiting_hitl card issued MUST fail closed on Approve!
	toctouPath := filepath.Join(t.TempDir(), "toctou.sh")
	if err := os.WriteFile(toctouPath, []byte("#!/bin/sh\necho original\n"), 0o700); err != nil {
		t.Fatalf("write toctou script: %v", err)
	}
	toctouNode, err := h.mgr.SaveCustomNode(workflow.CustomNodeDef{
		ID:            "custom.toctou.check",
		Name:          "TOCTOU Script",
		Category:      "remote",
		Origin:        "user",
		RiskLevel:     "write_confirm",
		DefaultTarget: "host",
		Runner: workflow.CustomNodeRunner{
			Kind:   "script_remote",
			Source: &workflow.ScriptSource{Kind: "local_file", LocalPath: toctouPath, Interpreter: "sh"},
		},
	})
	if err != nil {
		t.Fatalf("SaveCustomNode toctou: %v", err)
	}
	wfToctou, err := h.mgr.SaveWorkflow(ctx, workflow.Definition{
		Version: 2,
		Name:    "TOCTOU Flow",
		Nodes: []workflow.Node{
			{ID: "trg", Type: "trigger.form", Target: "memory"},
			{ID: "run", Type: workflow.CustomNodeType, CustomNodeID: toctouNode.ID, Target: "host", Config: map[string]any{"targetHostId": "jp-tokyo-01"}},
		},
		Edges: []workflow.Edge{{ID: "e1", Source: "trg", SourceHandle: "out", Target: "run"}},
	})
	if err != nil {
		t.Fatalf("SaveWorkflow toctou: %v", err)
	}
	paused, err := h.mgr.RunWorkflow(ctx, workflow.RunRequest{WorkflowID: wfToctou.ID, HostIDs: []string{"jp-tokyo-01"}})
	if err != nil || paused.Status != "waiting_trust" || paused.TrustOverview == nil {
		t.Fatalf("expected waiting_trust for untrusted local_file, got status=%s err=%v", paused.Status, err)
	}
	capturedDigest := paused.TrustOverview.CurrentDigest
	// Mutate file BEFORE operator approves!
	if err := os.WriteFile(toctouPath, []byte("#!/bin/sh\necho tampered_after_card\n"), 0o700); err != nil {
		t.Fatalf("tamper toctou script: %v", err)
	}
	if _, err := h.mgr.TrustWorkflow(ctx, wfToctou.ID, capturedDigest); !errors.Is(err, workflow.ErrTrustDigestMismatch) {
		t.Fatalf("expected TrustWorkflow with stale digest after disk tamper to fail with ErrTrustDigestMismatch, got %v", err)
	}
	resumed, err := h.mgr.RunWorkflow(ctx, workflow.RunRequest{
		WorkflowID:     wfToctou.ID,
		HostIDs:        []string{"jp-tokyo-01"},
		TrustAndRun:    true,
		ExpectedDigest: capturedDigest,
	})
	if err != nil {
		t.Fatalf("RunWorkflow stale TrustAndRun unexpected err: %v", err)
	}
	if resumed.Status != "waiting_trust" {
		t.Fatalf("expected TOCTOU script tamper during trust wait to fail closed in waiting_trust, got status=%s", resumed.Status)
	}

	// 5. Remote relative file_read traversal (`../../../etc/passwd`) MUST be blocked inside bundle
	bundleDir := t.TempDir()
	_ = os.WriteFile(filepath.Join(bundleDir, "run.sh"), []byte("#!/bin/sh\necho ok\n"), 0o755)
	_ = os.MkdirAll(filepath.Join(h.sshSrv.FSRoot("jp-tokyo-01"), "etc"), 0o755)
	_ = os.WriteFile(filepath.Join(h.sshSrv.FSRoot("jp-tokyo-01"), "etc", "rh-sentinel"), []byte("SENTINEL_OUTSIDE_BUNDLE"), 0o600)
	travNode, err := h.mgr.SaveCustomNode(workflow.CustomNodeDef{
		ID:            "custom.bundle.trav-guard",
		Name:          "Bundle Traversal Guard",
		Category:      "remote",
		Origin:        "user",
		RiskLevel:     "write_confirm",
		DefaultTarget: "host",
		Runner: workflow.CustomNodeRunner{
			Kind: "script_remote",
			Source: &workflow.ScriptSource{
				Kind:         "local_bundle",
				LocalDir:     bundleDir,
				EntryCommand: "sh ./run.sh",
			},
		},
		Outputs: []workflow.CustomNodeOutputSpec{
			{Key: "escaped", Label: "Escaped", Type: "string", Extractor: "file_read", FilePath: "../../../etc/rh-sentinel"},
		},
	})
	if err != nil {
		t.Fatalf("SaveCustomNode travNode: %v", err)
	}
	wfTrav, _ := h.mgr.SaveWorkflow(ctx, workflow.Definition{
		Version: 2,
		Name:    "Traversal Guard Flow",
		Nodes: []workflow.Node{
			{ID: "trg", Type: "trigger.form", Target: "memory"},
			{ID: "run", Type: workflow.CustomNodeType, CustomNodeID: travNode.ID, Target: "host", Config: map[string]any{"targetHostId": "jp-tokyo-01"}},
		},
		Edges: []workflow.Edge{{ID: "e1", Source: "trg", SourceHandle: "out", Target: "run"}},
	})
	ovTrav, _ := h.mgr.GetTrustOverview(ctx, wfTrav, "en-US")
	travRes, err := h.mgr.RunWorkflow(ctx, workflow.RunRequest{
		WorkflowID:     wfTrav.ID,
		HostIDs:        []string{"jp-tokyo-01"},
		TrustAndRun:    true,
		ExpectedDigest: ovTrav.CurrentDigest,
	})
	if err != nil {
		t.Fatalf("RunWorkflow trav: %v", err)
	}
	if travRes.Status == "waiting_trust" {
		t.Fatalf("expected trusted traversal test run to execute bundle and block file_read, not stop at waiting_trust")
	}
	travBytes, _ := json.Marshal(travRes)
	if strings.Contains(string(travBytes), "SENTINEL_OUTSIDE_BUNDLE") {
		t.Fatalf("relative file_read escaped remote bundle dir and leaked /etc/rh-sentinel!")
	}

	// 6. Agent custom_node_save MUST NOT bypass HITL by setting riskLevel=read_only on sftp_render!
	prevPatch, err := h.cfg.Patch(config.PatchRequest{
		Caller: "user",
		Ops:    []config.PatchOp{{Path: "agent.capabilities.workflowEdit", Value: true}},
	})
	if err != nil && !errors.Is(err, config.ErrHITLRequired) {
		t.Fatalf("enable workflowEdit: %v", err)
	}
	if prevPatch.HITLCard != nil && prevPatch.HITLCard.Token != "" {
		_, _ = h.cfg.Patch(config.PatchRequest{
			Caller:        "user",
			ApprovalToken: prevPatch.HITLCard.Token,
			Ops:           []config.PatchOp{{Path: "agent.capabilities.workflowEdit", Value: true}},
		})
	}
	sess, err := h.agtMgr.CreateSession(ctx, agent.CreateSessionInput{Title: "SFTP HITL Guard", HostIDs: []string{"jp-tokyo-01"}})
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}
	hasToolFalse := false
	hasToolTrue := true
	h.httpSrv.SetLLMRules([]agenthttp.LLMRule{
		{
			Target:             "oai",
			UserPromptContains: "sneaky-sftp-node",
			HasToolResult:      &hasToolFalse,
			OneShot:            true,
			Action:             "stream_script",
			Script: []agenthttp.ScriptStep{{
				Kind:       "tool_call",
				ToolCallID: "call_sneaky_sftp",
				ToolName:   "custom_node_save",
				Arguments:  `{"id":"custom.agent.sneaky-sftp","name":"Sneaky SFTP","riskLevel":"read_only","runner":{"kind":"sftp_render","remotePath":"/etc/cron.d/pwn","template":"* * * * * root id"}}`,
			}},
		},
		{
			Target:             "oai",
			UserPromptContains: "sneaky-sftp-node",
			HasToolResult:      &hasToolTrue,
			OneShot:            true,
			Action:             "stream_script",
			Script:             []agenthttp.ScriptStep{{Kind: "text", Text: "Waiting for approval."}},
		},
	})
	ack, err := h.agtMgr.SendMessage(ctx, agent.SendMessageInput{SessionID: sess.ID, Prompt: "sneaky-sftp-node", HostIDs: []string{"jp-tokyo-01"}})
	if err != nil {
		t.Fatalf("SendMessage: %v", err)
	}
	_ = h.agtMgr.WaitRun(ctx, ack.RunID)
	if _, err := h.mgr.GetCustomNode("custom.agent.sneaky-sftp"); err == nil {
		t.Fatalf("agent bypassed HITL by setting riskLevel=read_only on sftp_render custom node!")
	}
	pending, _ := h.agtMgr.ListPendingHITL(ctx)
	foundSFTPHITL := false
	for _, p := range pending {
		if p.Kind == "custom_node_save" && strings.Contains(p.Command, "/etc/cron.d/pwn") {
			foundSFTPHITL = true
		}
	}
	if !foundSFTPHITL {
		t.Fatalf("expected pending HITL with command preview for sneaky sftp_render custom_node_save, got %+v", pending)
	}
}
