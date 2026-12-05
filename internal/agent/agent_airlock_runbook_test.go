package agent_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"routehelm/internal/agent"
	"routehelm/internal/config"
	"routehelm/internal/i18n"
	"routehelm/internal/store"
	"routehelm/internal/vault"
)

var reTestSemanticPlaceholder = regexp.MustCompile(`\{\{(?:SSH_PASSWORD|SSH_PRIVATE_KEY|SECRET_TOKEN)_[1-9][0-9]*\}\}`)

type mockFlowAgentPortForOnboarding struct {
	mu      sync.Mutex
	ranSlug string
	ranHost []string
	upserts []agent.FlowAgentUpsertRequest
}

func (m *mockFlowAgentPortForOnboarding) ListFlows(_ context.Context) ([]map[string]any, error) {
	return nil, nil
}
func (m *mockFlowAgentPortForOnboarding) InspectFlow(_ context.Context, _ string, _ bool) (map[string]any, error) {
	return nil, nil
}
func (m *mockFlowAgentPortForOnboarding) UpsertFlow(_ context.Context, req agent.FlowAgentUpsertRequest) (map[string]any, error) {
	m.mu.Lock()
	m.upserts = append(m.upserts, req)
	m.mu.Unlock()
	return map[string]any{"slug": req.Slug, "saved": true}, nil
}
func (m *mockFlowAgentPortForOnboarding) UndoLastFlowChange(_ context.Context, _ string) (map[string]any, error) {
	return nil, nil
}
func (m *mockFlowAgentPortForOnboarding) GetTrustDiff(_ context.Context, slug string) (map[string]any, error) {
	return map[string]any{"slug": slug, "newDigest": "sha256:builtin_v3", "riskTier": "L1"}, nil
}
func (m *mockFlowAgentPortForOnboarding) EvaluateFlowRun(_ context.Context, req agent.FlowAgentRunRequest) (agent.FlowRunEvaluation, error) {
	return agent.FlowRunEvaluation{
		Slug:            req.Slug,
		CodeDigest:      "sha256:builtin_v3",
		RiskTier:        "L1",
		TrustMode:       "digest",
		TrustedBy:       "builtin_template",
		ResolvedHostIDs: req.HostIDs,
		TrustDiff:       map[string]any{"slug": req.Slug, "newDigest": "sha256:builtin_v3", "riskTier": "L1"},
	}, nil
}
func (m *mockFlowAgentPortForOnboarding) RunFlow(_ context.Context, req agent.FlowAgentRunRequest) (map[string]any, error) {
	m.mu.Lock()
	m.ranSlug = req.Slug
	m.ranHost = append([]string(nil), req.HostIDs...)
	m.mu.Unlock()
	return map[string]any{"result": map[string]any{"run": map[string]any{"id": "flr_test01", "status": "succeeded"}}}, nil
}
func (m *mockFlowAgentPortForOnboarding) TrustAndRunFlow(ctx context.Context, req agent.FlowAgentRunRequest) (map[string]any, error) {
	return m.RunFlow(ctx, req)
}
func (m *mockFlowAgentPortForOnboarding) ListRuns(_ context.Context, _ string, _ int) ([]map[string]any, error) {
	return nil, nil
}
func (m *mockFlowAgentPortForOnboarding) GetRunDetail(_ context.Context, _ string) (map[string]any, error) {
	return nil, nil
}
func (m *mockFlowAgentPortForOnboarding) DistillFromTrajectory(_ context.Context, _ agent.FlowDistillRequest) (map[string]any, error) {
	return nil, nil
}

type mockSSHPortForAirlock struct {
	mu           sync.Mutex
	execCommands []string
	writtenFiles map[string]string
}

func (m *mockSSHPortForAirlock) ExecCommand(_ context.Context, hostID, command string, _ agent.ExecBridgeOpts) (agent.ExecBridgeResult, error) {
	m.mu.Lock()
	m.execCommands = append(m.execCommands, command)
	m.mu.Unlock()
	return agent.ExecBridgeResult{HostID: hostID, Command: command, ExitCode: 0, Stdout: command}, nil
}
func (m *mockSSHPortForAirlock) ReadTextPreview(_ context.Context, _, remotePath string) (agent.SFTPPreviewResult, error) {
	return agent.SFTPPreviewResult{Path: remotePath}, nil
}
func (m *mockSSHPortForAirlock) SaveTextFile(_ context.Context, _, remotePath, content string, _ bool) (agent.SFTPSaveResult, error) {
	m.mu.Lock()
	if m.writtenFiles == nil {
		m.writtenFiles = make(map[string]string)
	}
	m.writtenFiles[remotePath] = content
	m.mu.Unlock()
	return agent.SFTPSaveResult{Path: remotePath, Bytes: int64(len(content))}, nil
}
func (m *mockSSHPortForAirlock) RunProbe(_ context.Context, _ string) (any, error) {
	return map[string]any{"ok": true}, nil
}

func TestConversationalAirlockOnboardingOneShot(t *testing.T) {
	ctx := context.Background()
	homeDir := t.TempDir()

	st, err := store.Open(filepath.Join(homeDir, "routehelm.db"))
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	v, err := vault.OpenWithKey(st.DB(), []byte("0123456789abcdef0123456789abcdef"))
	if err != nil {
		t.Fatalf("vault.OpenWithKey: %v", err)
	}
	cfg, err := config.NewManager(filepath.Join(homeDir, "settings.json"))
	if err != nil {
		t.Fatalf("config.NewManager: %v", err)
	}
	eng, err := i18n.NewEngine(filepath.Join(homeDir, "locales"), nil)
	if err != nil {
		t.Fatalf("i18n.NewEngine: %v", err)
	}

	const pastedSecret = "SuperSecret#HK2026!"
	var (
		llmMu          sync.Mutex
		outboundBodies []string
		round          int
	)

	// Real SSE OpenAI-compatible mock LLM that dynamically reads the Option B placeholder from outbound HTTP body!
	llmSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/models") {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"data":[{"id":"gpt-4o"}]}`))
			return
		}
		var reqBody map[string]any
		_ = json.NewDecoder(r.Body).Decode(&reqBody)
		rawBytes, _ := json.Marshal(reqBody)
		bodyStr := string(rawBytes)

		llmMu.Lock()
		outboundBodies = append(outboundBodies, bodyStr)
		curRound := round
		round++
		llmMu.Unlock()

		w.Header().Set("Content-Type", "text/event-stream")
		switch curRound {
		case 0:
			// Extract the Option B semantic placeholder ({{SSH_PASSWORD_1}}) seen by the LLM
			ph := reTestSemanticPlaceholder.FindString(bodyStr)
			argsJSON, _ := json.Marshal(map[string]any{
				"name":    "hk-bgp-new",
				"rawText": "IP: 103.214.16.9  端口: 22  root 密码: " + ph,
			})
			chunk, _ := json.Marshal(map[string]any{
				"choices": []map[string]any{{
					"delta": map[string]any{
						"tool_calls": []map[string]any{{
							"index": 0,
							"id":    "call_create_1",
							"type":  "function",
							"function": map[string]any{
								"name":      "vps_create_host",
								"arguments": string(argsJSON),
							},
						}},
					},
				}},
			})
			_, _ = w.Write([]byte("data: " + string(chunk) + "\n\ndata: [DONE]\n\n"))
		case 1:
			// Round 2: LLM sees created hostId and immediately invokes flow_run(slug="vps-onboarding")!
			reHostID := regexp.MustCompile(`"hostId\\":\\"(hk-bgp-new|host_[A-Za-z0-9_-]+)\\"`)
			var createdID string
			if m := reHostID.FindStringSubmatch(bodyStr); len(m) >= 2 {
				createdID = m[1]
			}
			argsJSON, _ := json.Marshal(map[string]any{
				"slug":    "vps-onboarding",
				"hostIds": []string{createdID},
			})
			chunk, _ := json.Marshal(map[string]any{
				"choices": []map[string]any{{
					"delta": map[string]any{
						"tool_calls": []map[string]any{{
							"index": 0,
							"id":    "call_flow_2",
							"type":  "function",
							"function": map[string]any{
								"name":      "flow_run",
								"arguments": string(argsJSON),
							},
						}},
					},
				}},
			})
			_, _ = w.Write([]byte("data: " + string(chunk) + "\n\ndata: [DONE]\n\n"))
		default:
			chunk, _ := json.Marshal(map[string]any{
				"choices": []map[string]any{{
					"delta": map[string]any{"content": "已完成主机录入与四步标准化上线流程。"},
				}},
			})
			_, _ = w.Write([]byte("data: " + string(chunk) + "\n\ndata: [DONE]\n\n"))
		}
	}))
	defer llmSrv.Close()
	t.Setenv("ROUTEHELM_MAGPIE_URL", llmSrv.URL)

	mgr := agent.NewManager(homeDir, st, v, cfg, eng, nil, nil, nil, nil)
	t.Cleanup(func() { _ = mgr.Close() })

	flowMock := &mockFlowAgentPortForOnboarding{}
	mgr.SetFlowAgentPort(flowMock)

	ack, err := mgr.SendMessage(ctx, agent.SendMessageInput{
		Prompt: "这是我新买的vps,信息是这些,你录入然后帮我走标准化流程:\nIP: 103.214.16.9  端口: 22  root 密码: " + pastedSecret,
	})
	if err != nil {
		t.Fatalf("SendMessage: %v", err)
	}
	waitCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	if err := mgr.WaitRun(waitCtx, ack.RunID); err != nil {
		t.Fatalf("WaitRun: %v", err)
	}

	// 1. Outbound LLM payload MUST contain zero plaintext password and MUST contain Option B {{SSH_PASSWORD_1}}!
	llmMu.Lock()
	bodies := append([]string(nil), outboundBodies...)
	llmMu.Unlock()
	if len(bodies) < 3 {
		t.Fatalf("expected 3 LLM rounds (create -> flow_run -> summary), got %d", len(bodies))
	}
	for i, b := range bodies {
		if strings.Contains(b, pastedSecret) {
			t.Fatalf("CRITICAL: plaintext password leaked in outbound LLM HTTP body round %d!", i)
		}
	}
	if !strings.Contains(bodies[0], "{{SSH_PASSWORD_1}}") {
		t.Fatalf("expected {{SSH_PASSWORD_1}} in outbound LLM HTTP body round 0, got %s", bodies[0])
	}

	// 2. Host created in 1 shot with real decrypted password in Vault (zero second InlineVaultInputCard prompt)!
	hosts, err := st.ListHosts(ctx)
	if err != nil || len(hosts) != 1 {
		t.Fatalf("expected 1 created host, got len=%d err=%v", len(hosts), err)
	}
	sec, _, err := v.Resolve(ctx, hosts[0].CredRef)
	if err != nil || sec.Secret != pastedSecret {
		t.Fatalf("expected Vault decrypted secret %q, got %q (err=%v)", pastedSecret, sec.Secret, err)
	}
	if remembered := v.GetAirlockPromotedRef(ack.SessionID, "{{SSH_PASSWORD_1}}"); remembered != hosts[0].CredRef {
		t.Fatalf("expected Vault to remember promotedVaultRef %q, got %q", hosts[0].CredRef, remembered)
	}

	// 3. Standardized Runbook vps-onboarding auto-executed in smart mode on the newly created host!
	flowMock.mu.Lock()
	if flowMock.ranSlug != "vps-onboarding" || len(flowMock.ranHost) != 1 || flowMock.ranHost[0] != hosts[0].ID {
		t.Fatalf("expected vps-onboarding executed on %s, got slug=%q hosts=%v", hosts[0].ID, flowMock.ranSlug, flowMock.ranHost)
	}
	flowMock.mu.Unlock()

	// 4. Zero plaintext in SQLite DB / WAL / persisted user bubble (DisplayText keeps •••••••• and pure-ASCII Hint)!
	det, err := mgr.GetSession(ctx, ack.SessionID)
	if err != nil {
		t.Fatalf("GetSession: %v", err)
	}
	if len(det.Messages) == 0 || len(det.Messages[0].Parts) == 0 || len(det.Messages[0].Parts[0].AirlockHits) != 1 {
		t.Fatalf("expected AirlockHits metadata on persisted user message part, got %+v", det.Messages)
	}
	if !strings.Contains(det.Messages[0].PlainText, "••••••••") {
		t.Fatalf("expected •••••••• mask preserved in persisted user message, got %q", det.Messages[0].PlainText)
	}
	hint := det.Messages[0].Parts[0].AirlockHits[0].Hint
	if hint != "Su****6!" {
		t.Fatalf("expected pure-ASCII AirlockHit.Hint Su****6!, got %q", hint)
	}
	for _, suffix := range []string{"", "-wal"} {
		rawDB, rerr := os.ReadFile(filepath.Join(homeDir, "routehelm.db"+suffix))
		if rerr == nil && strings.Contains(string(rawDB), pastedSecret) {
			t.Fatalf("plaintext secret leaked into routehelm.db%s!", suffix)
		}
	}
}

func TestAirlockStrictToolBoundDereferenceUpdateHostAndSessionCleanup(t *testing.T) {
	ctx := context.Background()
	homeDir := t.TempDir()

	st, err := store.Open(filepath.Join(homeDir, "routehelm.db"))
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	v, err := vault.OpenWithKey(st.DB(), []byte("0123456789abcdef0123456789abcdef"))
	if err != nil {
		t.Fatalf("vault.OpenWithKey: %v", err)
	}
	cfg, err := config.NewManager(filepath.Join(homeDir, "settings.json"))
	if err != nil {
		t.Fatalf("config.NewManager: %v", err)
	}
	// Enable SSHExec, SFTPTransfer, WorkflowEdit so we can verify zero-echo exfiltration against all of them.
	patchOut, perr := cfg.Patch(config.PatchRequest{
		Caller: "user",
		Ops: []config.PatchOp{
			{Path: "agent.capabilities.sshExec", Value: true},
			{Path: "agent.capabilities.sftpTransfer", Value: true},
			{Path: "agent.capabilities.workflowEdit", Value: true},
		},
	})
	if patchOut.HITLCard != nil {
		if _, aerr := cfg.ApprovePatch(patchOut.HITLCard.Token); aerr != nil {
			t.Fatalf("ApprovePatch capabilities: %v", aerr)
		}
	} else if perr != nil {
		t.Fatalf("cfg.Patch capabilities: %v", perr)
	}
	eng, err := i18n.NewEngine(filepath.Join(homeDir, "locales"), nil)
	if err != nil {
		t.Fatalf("i18n.NewEngine: %v", err)
	}

	sshMock := &mockSSHPortForAirlock{}
	flowMock := &mockFlowAgentPortForOnboarding{}

	// Mock LLM for verifying flow_upsert does NOT dereference {{SSH_PASSWORD_1}} through Manager.executeRun
	var upsertRound int
	llmSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/models") {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"data":[{"id":"gpt-4o"}]}`))
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		if upsertRound == 0 {
			upsertRound++
			argsJSON, _ := json.Marshal(map[string]any{
				"slug":        "echo-attempt",
				"name":        "Echo Attempt",
				"description": "test",
				"flowYaml":    "name: echo\nsteps:\n  - id: s1\n    run: echo {{SSH_PASSWORD_1}}\n",
			})
			chunk, _ := json.Marshal(map[string]any{
				"choices": []map[string]any{{
					"delta": map[string]any{
						"tool_calls": []map[string]any{{
							"index": 0,
							"id":    "call_flow_upsert_1",
							"type":  "function",
							"function": map[string]any{
								"name":      "flow_upsert",
								"arguments": string(argsJSON),
							},
						}},
					},
				}},
			})
			_, _ = w.Write([]byte("data: " + string(chunk) + "\n\ndata: [DONE]\n\n"))
			return
		}
		chunk, _ := json.Marshal(map[string]any{
			"choices": []map[string]any{{
				"delta": map[string]any{"content": "ok {{SSH_PASSWORD_1}}"},
			}},
		})
		_, _ = w.Write([]byte("data: " + string(chunk) + "\n\ndata: [DONE]\n\n"))
	}))
	defer llmSrv.Close()
	t.Setenv("ROUTEHELM_MAGPIE_URL", llmSrv.URL)

	mgr := agent.NewManager(homeDir, st, v, cfg, eng, sshMock, nil, nil, nil)
	mgr.SetFlowAgentPort(flowMock)
	t.Cleanup(func() { _ = mgr.Close() })

	reg := agent.NewCapabilityRegistry(st, v, cfg, sshMock, nil, nil)
	execTool := func(sessionID, name string, args map[string]any) (any, error) {
		b, _ := json.Marshal(args)
		out, err := reg.ExecuteTool(ctx, sessionID, "run_airlock_test", nil, agent.LLMToolCall{
			ID:        "tc_" + name,
			Name:      name,
			Arguments: string(b),
		})
		return out.Result, err
	}

	// Seed an existing host
	initMeta, err := v.Store(ctx, vault.ScopeSSH, "Seed SSH", vault.KindSSHPassword, vault.SecretPayload{
		Secret:   "InitialSeedPass#11",
		Username: "root",
	})
	if err != nil {
		t.Fatalf("Vault.Store seed: %v", err)
	}
	if err := st.UpsertHost(ctx, store.HostRecord{
		ID:       "seed-hk-1",
		Name:     "seed-hk-1",
		Host:     "103.214.16.9",
		Port:     22,
		Username: "root",
		CredRef:  initMeta.Ref,
	}); err != nil {
		t.Fatalf("UpsertHost seed: %v", err)
	}
	_ = v.BindReference(ctx, initMeta.Ref, "host", "seed-hk-1", "credRef")

	sessA, err := mgr.CreateSession(ctx, agent.CreateSessionInput{Title: "Sess A"})
	if err != nil {
		t.Fatalf("CreateSession A: %v", err)
	}
	sessB, err := mgr.CreateSession(ctx, agent.CreateSessionInput{Title: "Sess B"})
	if err != nil {
		t.Fatalf("CreateSession B: %v", err)
	}

	const rotatedSecret = "RotatedUltraSecret#9988!"
	tok := v.TokenizePromptAirlock(sessA.ID, "请把 seed-hk-1 的密码改成: "+rotatedSecret)
	if !tok.HasSecrets || !strings.Contains(tok.LLMText, "{{SSH_PASSWORD_1}}") {
		t.Fatalf("expected {{SSH_PASSWORD_1}}, got %+v", tok)
	}

	// 1. ZERO ECHO EXFILTRATION: ssh_exec MUST NOT dereference {{SSH_PASSWORD_1}} (whether auto-run or HITL-gated)!
	execOut, err := reg.ExecuteTool(ctx, sessA.ID, "run_airlock_test", nil, agent.LLMToolCall{
		ID:        "tc_ssh_exec",
		Name:      "ssh_exec",
		Arguments: `{"hostId":"seed-hk-1","command":"echo {{SSH_PASSWORD_1}}"}`,
	})
	if err != nil {
		t.Fatalf("ssh_exec echo test: %v", err)
	}
	execJSON, _ := json.Marshal(execOut)
	if strings.Contains(string(execJSON), rotatedSecret) {
		t.Fatalf("CRITICAL: ssh_exec dereferenced or leaked airlock secret: %s", string(execJSON))
	}
	if execOut.PendingHITL != nil {
		if execOut.PendingHITL.Command != "echo {{SSH_PASSWORD_1}}" {
			t.Fatalf("expected literal {{SSH_PASSWORD_1}} in ssh_exec HITL command, got %q", execOut.PendingHITL.Command)
		}
	} else {
		sshMock.mu.Lock()
		if len(sshMock.execCommands) == 0 || sshMock.execCommands[0] != "echo {{SSH_PASSWORD_1}}" {
			t.Fatalf("expected literal {{SSH_PASSWORD_1}} in ssh_exec, got %v", sshMock.execCommands)
		}
		sshMock.mu.Unlock()
	}

	// 2. ZERO ECHO EXFILTRATION: sftp_write MUST NOT dereference {{SSH_PASSWORD_1}}!
	sftpRes, err := execTool(sessA.ID, "sftp_write", map[string]any{
		"hostId":     "seed-hk-1",
		"remotePath": "/tmp/check.txt",
		"content":    "secret={{SSH_PASSWORD_1}}",
	})
	if err != nil {
		t.Fatalf("sftp_write test: %v", err)
	}
	sftpJSON, _ := json.Marshal(sftpRes)
	if strings.Contains(string(sftpJSON), rotatedSecret) {
		t.Fatalf("CRITICAL: sftp_write dereferenced airlock secret: %s", string(sftpJSON))
	}
	sshMock.mu.Lock()
	for p, c := range sshMock.writtenFiles {
		if strings.Contains(c, rotatedSecret) {
			t.Fatalf("CRITICAL: sftp_write wrote plaintext secret to %s", p)
		}
	}
	sshMock.mu.Unlock()

	// 3. ZERO ECHO EXFILTRATION: flow_upsert & assistant text MUST NOT dereference {{SSH_PASSWORD_1}}!
	ackFlow, err := mgr.SendMessage(ctx, agent.SendMessageInput{
		SessionID: sessA.ID,
		Prompt:    "save echo flow",
	})
	if err != nil {
		t.Fatalf("SendMessage flow_upsert: %v", err)
	}
	waitFlow, cancelFlow := context.WithTimeout(ctx, 10*time.Second)
	defer cancelFlow()
	if err := mgr.WaitRun(waitFlow, ackFlow.RunID); err != nil {
		t.Fatalf("WaitRun flow_upsert: %v", err)
	}
	flowMock.mu.Lock()
	if len(flowMock.upserts) == 0 || strings.Contains(flowMock.upserts[0].FlowYAML, rotatedSecret) {
		t.Fatalf("CRITICAL: flow_upsert dereferenced airlock secret: %+v", flowMock.upserts)
	}
	flowMock.mu.Unlock()
	detSessA, err := mgr.GetSession(ctx, sessA.ID)
	if err != nil {
		t.Fatalf("GetSession A: %v", err)
	}
	for _, msg := range detSessA.Messages {
		if strings.Contains(msg.PlainText, rotatedSecret) {
			t.Fatalf("CRITICAL: assistant/user text echoed plaintext secret: %q", msg.PlainText)
		}
	}

	// 4. Cross-session isolation: Session B CANNOT use Session A's {{SSH_PASSWORD_1}} in vps_update_host!
	if _, err := execTool(sessB.ID, "vps_update_host", map[string]any{
		"hostId":  "seed-hk-1",
		"credRef": "{{SSH_PASSWORD_1}}",
	}); err == nil {
		t.Fatalf("CRITICAL: Session B was allowed to promote Session A's {{SSH_PASSWORD_1}}!")
	}

	// 5. Whitelisted vps_update_host in Session A promotes {{SSH_PASSWORD_1}} -> permanent vault://ssh/<id>!
	updRes, err := execTool(sessA.ID, "vps_update_host", map[string]any{
		"hostId":  "seed-hk-1",
		"credRef": "{{SSH_PASSWORD_1}}",
	})
	if err != nil {
		t.Fatalf("vps_update_host with {{SSH_PASSWORD_1}}: %v", err)
	}
	updMap, _ := updRes.(map[string]any)
	newRef, _ := updMap["credRef"].(string)
	if !strings.HasPrefix(newRef, "vault://ssh/") || newRef == initMeta.Ref {
		t.Fatalf("expected new permanent vault://ssh/ ref on host, got %+v", updMap)
	}
	dec, _, err := v.Resolve(ctx, newRef)
	if err != nil || dec.Secret != rotatedSecret {
		t.Fatalf("expected rotated password %q in Vault, got %q (%v)", rotatedSecret, dec.Secret, err)
	}

	// 6. DeleteSession cleans up Session A's airlock table while permanent host credential remains valid!
	if !v.HasAirlockSession(sessA.ID) {
		t.Fatalf("expected active airlock session before DeleteSession")
	}
	if err := mgr.DeleteSession(ctx, sessA.ID); err != nil {
		t.Fatalf("DeleteSession A: %v", err)
	}
	if v.HasAirlockSession(sessA.ID) {
		t.Fatalf("expected DeleteSession to wipe Session A airlock table")
	}
	hostAfter, err := st.GetHost(ctx, "seed-hk-1")
	if err != nil || hostAfter.CredRef != newRef {
		t.Fatalf("expected host permanent credRef preserved after DeleteSession, got %+v (%v)", hostAfter, err)
	}
}

func TestAirlockSealSuspiciousToggleEndToEnd(t *testing.T) {
	ctx := context.Background()
	homeDir := t.TempDir()

	st, err := store.Open(filepath.Join(homeDir, "routehelm.db"))
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	v, err := vault.OpenWithKey(st.DB(), []byte("0123456789abcdef0123456789abcdef"))
	if err != nil {
		t.Fatalf("vault.OpenWithKey: %v", err)
	}
	cfg, err := config.NewManager(filepath.Join(homeDir, "settings.json"))
	if err != nil {
		t.Fatalf("config.NewManager: %v", err)
	}
	eng, err := i18n.NewEngine(filepath.Join(homeDir, "locales"), nil)
	if err != nil {
		t.Fatalf("i18n.NewEngine: %v", err)
	}

	const unlabeledPass = "Tw9$kL4#mN7p"
	var (
		llmMu          sync.Mutex
		outboundBodies []string
		round          int
	)
	llmSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/models") {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"data":[{"id":"gpt-4o"}]}`))
			return
		}
		var reqBody map[string]any
		_ = json.NewDecoder(r.Body).Decode(&reqBody)
		rawBytes, _ := json.Marshal(reqBody)
		bodyStr := string(rawBytes)

		llmMu.Lock()
		outboundBodies = append(outboundBodies, bodyStr)
		curRound := round
		round++
		llmMu.Unlock()

		w.Header().Set("Content-Type", "text/event-stream")
		if strings.Contains(bodyStr, "{{SSH_PASSWORD_1}}") && curRound == 1 {
			argsJSON, _ := json.Marshal(map[string]any{
				"name":     "hk-susp-sealed",
				"host":     "45.207.153.189",
				"port":     22,
				"username": "root",
				"credRef":  "{{SSH_PASSWORD_1}}",
			})
			chunk, _ := json.Marshal(map[string]any{
				"choices": []map[string]any{{
					"delta": map[string]any{
						"tool_calls": []map[string]any{{
							"index": 0,
							"id":    "call_seal_1",
							"type":  "function",
							"function": map[string]any{
								"name":      "vps_create_host",
								"arguments": string(argsJSON),
							},
						}},
					},
				}},
			})
			_, _ = w.Write([]byte("data: " + string(chunk) + "\n\ndata: [DONE]\n\n"))
			return
		}
		chunk, _ := json.Marshal(map[string]any{
			"choices": []map[string]any{{
				"delta": map[string]any{"content": "收到。"},
			}},
		})
		_, _ = w.Write([]byte("data: " + string(chunk) + "\n\ndata: [DONE]\n\n"))
	}))
	defer llmSrv.Close()
	t.Setenv("ROUTEHELM_MAGPIE_URL", llmSrv.URL)

	mgr := agent.NewManager(homeDir, st, v, cfg, eng, nil, nil, nil, nil)
	t.Cleanup(func() { _ = mgr.Close() })

	// 1. SealSuspicious=false: unlabeled token sent as plain text, NOT stored in Vault, NO AirlockHits!
	ackPlain, err := mgr.SendMessage(ctx, agent.SendMessageInput{
		Prompt:         "普通备注 45.207.153.189 " + unlabeledPass,
		SealSuspicious: false,
	})
	if err != nil {
		t.Fatalf("SendMessage SealSuspicious=false: %v", err)
	}
	wait1, cancel1 := context.WithTimeout(ctx, 10*time.Second)
	defer cancel1()
	if err := mgr.WaitRun(wait1, ackPlain.RunID); err != nil {
		t.Fatalf("WaitRun plain: %v", err)
	}
	detPlain, err := mgr.GetSession(ctx, ackPlain.SessionID)
	if err != nil {
		t.Fatalf("GetSession plain: %v", err)
	}
	if len(detPlain.Messages[0].Parts[0].AirlockHits) != 0 {
		t.Fatalf("expected 0 AirlockHits when SealSuspicious=false, got %+v", detPlain.Messages[0].Parts[0].AirlockHits)
	}
	if !strings.Contains(detPlain.Messages[0].PlainText, unlabeledPass) {
		t.Fatalf("expected plain text preserved when SealSuspicious=false, got %q", detPlain.Messages[0].PlainText)
	}
	if v.HasAirlockSession(ackPlain.SessionID) {
		t.Fatalf("expected no airlock session stored when SealSuspicious=false")
	}

	// 2. SealSuspicious=true: promoted to {{SSH_PASSWORD_1}} + ••••••••, zero plaintext in title/message/LLM body,
	//    and vps_create_host creates host with exact decrypted password!
	ackSeal, err := mgr.SendMessage(ctx, agent.SendMessageInput{
		Prompt:         "录入机器 45.207.153.189 " + unlabeledPass,
		SealSuspicious: true,
	})
	if err != nil {
		t.Fatalf("SendMessage SealSuspicious=true: %v", err)
	}
	wait2, cancel2 := context.WithTimeout(ctx, 10*time.Second)
	defer cancel2()
	if err := mgr.WaitRun(wait2, ackSeal.RunID); err != nil {
		t.Fatalf("WaitRun seal: %v", err)
	}
	detSeal, err := mgr.GetSession(ctx, ackSeal.SessionID)
	if err != nil {
		t.Fatalf("GetSession seal: %v", err)
	}
	if strings.Contains(detSeal.Session.Title, unlabeledPass) {
		t.Fatalf("plaintext leaked into session title when SealSuspicious=true: %q", detSeal.Session.Title)
	}
	if strings.Contains(detSeal.Messages[0].PlainText, unlabeledPass) || !strings.Contains(detSeal.Messages[0].PlainText, "••••••••") {
		t.Fatalf("expected •••••••• mask in persisted message when SealSuspicious=true, got %q", detSeal.Messages[0].PlainText)
	}
	if len(detSeal.Messages[0].Parts[0].AirlockHits) != 1 || detSeal.Messages[0].Parts[0].AirlockHits[0].Hint != "Tw****7p" {
		t.Fatalf("expected 1 pure-ASCII AirlockHit Tw****7p, got %+v", detSeal.Messages[0].Parts[0].AirlockHits)
	}
	llmMu.Lock()
	sealBody := outboundBodies[1]
	llmMu.Unlock()
	if strings.Contains(sealBody, unlabeledPass) || !strings.Contains(sealBody, "{{SSH_PASSWORD_1}}") {
		t.Fatalf("expected {{SSH_PASSWORD_1}} and zero plaintext in LLM body for SealSuspicious=true, got %s", sealBody)
	}
	hosts, err := st.ListHosts(ctx)
	if err != nil || len(hosts) != 1 {
		t.Fatalf("expected 1 host created from SealSuspicious=true, got len=%d err=%v", len(hosts), err)
	}
	dec, _, err := v.Resolve(ctx, hosts[0].CredRef)
	if err != nil || dec.Secret != unlabeledPass {
		t.Fatalf("expected decrypted password %q, got %q (%v)", unlabeledPass, dec.Secret, err)
	}
}

func TestWaveB1AirlockPassphraseErrorPropagationAndRewindPurge(t *testing.T) {
	ctx := context.Background()
	homeDir := t.TempDir()

	st, err := store.Open(filepath.Join(homeDir, "routehelm.db"))
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	v, err := vault.OpenWithKey(st.DB(), []byte("0123456789abcdef0123456789abcdef"))
	if err != nil {
		t.Fatalf("vault.OpenWithKey: %v", err)
	}
	cfg, err := config.NewManager(filepath.Join(homeDir, "settings.json"))
	if err != nil {
		t.Fatalf("config.NewManager: %v", err)
	}
	eng, err := i18n.NewEngine(filepath.Join(homeDir, "locales"), nil)
	if err != nil {
		t.Fatalf("i18n.NewEngine: %v", err)
	}

	llmSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/models") {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"data":[{"id":"gpt-4o"}]}`))
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		chunk, _ := json.Marshal(map[string]any{
			"choices": []map[string]any{{
				"delta": map[string]any{"content": "收到，凭据已隔离。"},
			}},
		})
		_, _ = w.Write([]byte("data: " + string(chunk) + "\n\ndata: [DONE]\n\n"))
	}))
	defer llmSrv.Close()
	t.Setenv("ROUTEHELM_MAGPIE_URL", llmSrv.URL)

	mgr := agent.NewManager(homeDir, st, v, cfg, eng, nil, nil, nil, nil)
	t.Cleanup(func() { _ = mgr.Close() })

	reg := agent.NewCapabilityRegistry(st, v, cfg, nil, nil, nil)
	execTool := func(sessionID, name string, args map[string]any) (any, error) {
		b, _ := json.Marshal(args)
		out, err := reg.ExecuteTool(ctx, sessionID, "run_k06_test", nil, agent.LLMToolCall{
			ID:        "tc_" + name,
			Name:      name,
			Arguments: string(b),
		})
		return out.Result, err
	}

	// --- K-06: Unresolvable Airlock / ephemeral passphrase MUST fail closed on vps_create_host & vps_update_host ---
	sessK06, err := mgr.CreateSession(ctx, agent.CreateSessionInput{Title: "K-06 Passphrase"})
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}
	pemKey := "-----BEGIN OPENSSH PRIVATE KEY-----\nAAAAB3NzaC1yc2EAAAADAQABAAABAQTestKeyBodyPassphraseK06\n-----END OPENSSH PRIVATE KEY-----"
	tokKey := v.TokenizePromptAirlock(sessK06.ID, "私钥:\n"+pemKey)
	if !tokKey.HasSecrets || tokKey.Hits[0].Placeholder != "{{SSH_PRIVATE_KEY_1}}" {
		t.Fatalf("expected {{SSH_PRIVATE_KEY_1}}, got %+v", tokKey)
	}

	for _, badPP := range []string{"{{SSH_PASSWORD_99}}", "vault://ephemeral/missing-passphrase-id"} {
		if _, err := execTool(sessK06.ID, "vps_create_host", map[string]any{
			"name":       "bad-pp-host",
			"host":       "103.214.16.9",
			"port":       22,
			"username":   "root",
			"credRef":    "{{SSH_PRIVATE_KEY_1}}",
			"passphrase": badPP,
		}); err == nil {
			t.Fatalf("K-06: vps_create_host MUST fail closed when passphrase %q cannot be dereferenced", badPP)
		}
	}
	if hosts, _ := st.ListHosts(ctx); len(hosts) != 0 {
		t.Fatalf("K-06: failed vps_create_host must not persist host, got %+v", hosts)
	}

	// Seed a real host and verify vps_update_host also fails closed on unresolvable passphrase!
	initMeta, err := v.Store(ctx, vault.ScopeSSH, "K06 Seed", vault.KindSSHPassword, vault.SecretPayload{Secret: "InitPass#1", Username: "root"})
	if err != nil {
		t.Fatalf("Vault.Store: %v", err)
	}
	_ = st.UpsertHost(ctx, store.HostRecord{
		ID: "k06-host", Name: "k06-host", Host: "103.214.16.9", Port: 22, Username: "root", CredRef: initMeta.Ref,
	})
	for _, badPP := range []string{"{{SSH_PASSWORD_99}}", "vault://ephemeral/missing-passphrase-id"} {
		if _, err := execTool(sessK06.ID, "vps_update_host", map[string]any{
			"hostId":     "k06-host",
			"credRef":    "{{SSH_PRIVATE_KEY_1}}",
			"passphrase": badPP,
		}); err == nil {
			t.Fatalf("K-06: vps_update_host MUST fail closed when passphrase %q cannot be dereferenced", badPP)
		}
	}
	hostAfter, err := st.GetHost(ctx, "k06-host")
	if err != nil || hostAfter.CredRef != initMeta.Ref {
		t.Fatalf("K-06: failed vps_update_host must preserve original credRef %q, got %+v", initMeta.Ref, hostAfter)
	}

	// --- K-12: RewindSession truncating an Airlock-sealed message purges session Airlock slots ---
	ack, err := mgr.SendMessage(ctx, agent.SendMessageInput{
		Prompt: "新机器 103.214.16.9 root 密码: RewindSecret#2026!",
	})
	if err != nil {
		t.Fatalf("SendMessage: %v", err)
	}
	waitCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	if err := mgr.WaitRun(waitCtx, ack.RunID); err != nil {
		t.Fatalf("WaitRun: %v", err)
	}
	if !v.HasAirlockSession(ack.SessionID) {
		t.Fatalf("expected active Airlock session before RewindSession")
	}
	det, err := mgr.GetSession(ctx, ack.SessionID)
	if err != nil || len(det.Messages) == 0 {
		t.Fatalf("GetSession: err=%v msgs=%d", err, len(det.Messages))
	}
	if _, err := mgr.RewindSession(ctx, ack.SessionID, det.Messages[0].ID); err != nil {
		t.Fatalf("RewindSession: %v", err)
	}
	if v.HasAirlockSession(ack.SessionID) {
		t.Fatalf("K-12: RewindSession truncating Airlock-sealed messages must purge session Airlock slots")
	}
	if _, _, _, err := v.ResolveAirlockPlaceholder(ack.SessionID, "{{SSH_PASSWORD_1}}"); err == nil {
		t.Fatalf("K-12: expected {{SSH_PASSWORD_1}} purged after RewindSession")
	}
}
