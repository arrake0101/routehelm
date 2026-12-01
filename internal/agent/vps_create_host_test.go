package agent_test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"routehelm/internal/agent"
	"routehelm/internal/config"
	"routehelm/internal/i18n"
	"routehelm/internal/store"
	"routehelm/internal/testfixtures/agenthttp"
	"routehelm/internal/vault"
)

type capturedEvent struct {
	Name    string
	Payload any
}

func TestVPSCreateHostPathAAndPathBZeroTrust(t *testing.T) {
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
	v.SetSettingsRefScanner(cfg.VaultRefScanner())

	eng, err := i18n.NewEngine(filepath.Join(homeDir, "locales"), nil)
	if err != nil {
		t.Fatalf("i18n.NewEngine: %v", err)
	}

	httpSrv, err := agenthttp.NewServer()
	if err != nil {
		t.Fatalf("agenthttp.NewServer: %v", err)
	}
	t.Cleanup(func() { _ = httpSrv.Close() })
	if err := httpSrv.SetMagpieRunning(true); err != nil {
		t.Fatalf("SetMagpieRunning: %v", err)
	}
	t.Setenv("ROUTEHELM_MAGPIE_URL", httpSrv.MagpieURL())
	t.Setenv("ROUTEHELM_MODELSDEV_URL", httpSrv.ModelsDevURL())

	var evMu sync.Mutex
	var events []capturedEvent
	var logLines []string

	mgr := agent.NewManager(
		homeDir,
		st,
		v,
		cfg,
		eng,
		nil,
		nil,
		func(ev string, payload any) {
			evMu.Lock()
			events = append(events, capturedEvent{Name: ev, Payload: payload})
			evMu.Unlock()
		},
		func(_, _, _, msg string, meta map[string]any) {
			b, _ := json.Marshal(meta)
			evMu.Lock()
			logLines = append(logLines, msg+" "+string(b))
			evMu.Unlock()
		},
	)
	t.Cleanup(func() { _ = mgr.Close() })

	// Verify exact 13 capability switches: vps_create_host/vps_update_host/vps_rotate_credential under vpsManage,
	// vault_request_secret under vaultInput, 4 connector primitives under apiConnectors (default OFF),
	// subscriptionRead/subscriptionManage (Wave 21), and NOT under vpsRead.
	caps := mgr.ListCapabilities()
	if len(caps) != 13 {
		t.Fatalf("expected exact 13 capability switches, got %d", len(caps))
	}
	var foundVPSManageCreate, foundVPSManageUpdate, foundVPSManageRotate, foundVaultInputReq, foundCreateInRead, foundAPIConnectors bool
	for _, c := range caps {
		switch c.Key {
		case "vpsRead":
			for _, tn := range c.ToolNames {
				if tn == "vps_create_host" {
					foundCreateInRead = true
				}
			}
		case "vpsManage":
			if !c.Enabled {
				t.Fatalf("expected vpsManage enabled by default")
			}
			for _, tn := range c.ToolNames {
				if tn == "vps_create_host" {
					foundVPSManageCreate = true
				}
				if tn == "vps_update_host" {
					foundVPSManageUpdate = true
				}
				if tn == "vps_rotate_credential" {
					foundVPSManageRotate = true
				}
			}
		case "vaultInput":
			if !c.Enabled {
				t.Fatalf("expected vaultInput enabled by default")
			}
			for _, tn := range c.ToolNames {
				if tn == "vault_request_secret" {
					foundVaultInputReq = true
				}
			}
		case "apiConnectors":
			if c.Enabled || !c.ManualOnly {
				t.Fatalf("expected apiConnectors disabled by default and manualOnly=true, got %+v", c)
			}
			foundAPIConnectors = true
		}
	}
	if foundCreateInRead {
		t.Fatalf("expected vps_create_host removed from vpsRead capability, got %+v", caps)
	}
	if !foundVPSManageCreate || !foundVPSManageUpdate || !foundVPSManageRotate || !foundVaultInputReq || !foundAPIConnectors {
		t.Fatalf("missing expected Batch 7/8 tools in capabilities: %+v", caps)
	}

	const rawPassword = "U465465476_UltraSecret!"
	rawPanelSnippet := strings.Join([]string{
		"带宽",
		"1000 Mbps",
		"流量",
		"9999 GB /月",
		"到期时间",
		"2026-12-10 13:49:51",
		"用户名",
		"root",
		"",
		"密码",
		rawPassword,
		"",
		"SSH",
		"ssh root@45.207.153.189 -p 51350",
	}, "\n")

	// --- Path A: Credential provided via rawText -> Vault encrypted + host created + ZERO plaintext anywhere ---
	hasToolFalse := false
	hasToolTrue := true
	toolArgsA, _ := json.Marshal(map[string]any{
		"name":    "HK-Panel-01",
		"rawText": rawPanelSnippet,
		"secret":  rawPassword,
	})
	httpSrv.SetLLMRules([]agenthttp.LLMRule{
		{
			Target:             "magpie",
			UserPromptContains: "create-path-a",
			HasToolResult:      &hasToolFalse,
			OneShot:            true,
			Action:             "stream_script",
			Script: []agenthttp.ScriptStep{
				{Kind: "tool_call", ToolCallID: "tc_create_a", ToolName: "vps_create_host", Arguments: string(toolArgsA)},
			},
		},
		{
			Target:             "magpie",
			UserPromptContains: "create-path-a",
			HasToolResult:      &hasToolTrue,
			OneShot:            true,
			Action:             "stream_script",
			Script: []agenthttp.ScriptStep{
				{Kind: "text", Text: "Host HK-Panel-01 created and credential encrypted in Vault."},
			},
		},
	})

	ackA, err := mgr.SendMessage(ctx, agent.SendMessageInput{
		Prompt: "create-path-a 请帮我新建主机：\n" + rawPanelSnippet,
	})
	if err != nil {
		t.Fatalf("SendMessage Path A: %v", err)
	}
	waitCtxA, cancelA := context.WithTimeout(ctx, 10*time.Second)
	defer cancelA()
	if err := mgr.WaitRun(waitCtxA, ackA.RunID); err != nil {
		t.Fatalf("WaitRun Path A: %v", err)
	}

	// Verify host created in SQLite with Vault handle and parsed metadata.
	hosts, err := st.ListHosts(ctx)
	if err != nil {
		t.Fatalf("ListHosts: %v", err)
	}
	if len(hosts) != 1 {
		t.Fatalf("expected 1 host created by Path A, got %d", len(hosts))
	}
	hRec := hosts[0]
	if hRec.Name != "HK-Panel-01" ||
		hRec.Host != "45.207.153.189" ||
		hRec.Port != 51350 ||
		hRec.Username != "root" ||
		hRec.ExpireDate != "2026-12-10" ||
		hRec.MonthlyBwGB != 9999 ||
		!strings.HasPrefix(hRec.CredRef, "vault://ssh/") {
		t.Fatalf("unexpected created host record: %+v", hRec)
	}

	// Verify Vault actually stores & decrypts the real secret.
	resolved, _, err := v.Resolve(ctx, hRec.CredRef)
	if err != nil {
		t.Fatalf("vault.Resolve(%s): %v", hRec.CredRef, err)
	}
	if resolved.Secret != rawPassword {
		t.Fatalf("expected Vault decrypted secret %q, got %q", rawPassword, resolved.Secret)
	}

	// Verify tool-result DTO & zero-trust scrubbing in persisted messages, events, logs, and SQLite DB!
	sessDetailA, err := mgr.GetSession(ctx, ackA.SessionID)
	if err != nil {
		t.Fatalf("GetSession Path A: %v", err)
	}
	if strings.Contains(sessDetailA.Session.Title, rawPassword) {
		t.Fatalf("plaintext secret leaked into session title: %q", sessDetailA.Session.Title)
	}
	foundCreatedResult := false
	for _, msg := range sessDetailA.Messages {
		msgBytes, _ := json.Marshal(msg)
		if strings.Contains(string(msgBytes), rawPassword) {
			t.Fatalf("plaintext secret leaked in persisted message %s: %s", msg.ID, string(msgBytes))
		}
		for _, p := range msg.Parts {
			if p.Type == "tool-call" && p.ToolName == "vps_create_host" {
				if p.Args["secret"] != "[REDACTED_SECRET]" {
					t.Fatalf("expected tool-call args.secret=[REDACTED_SECRET], got %+v", p.Args)
				}
			}
			if p.Type == "tool-result" && p.ToolName == "vps_create_host" {
				resMap, _ := p.Result.(map[string]any)
				if resMap["status"] == "created" && resMap["credRef"] == hRec.CredRef && resMap["vaultStored"] == true {
					foundCreatedResult = true
				}
			}
		}
	}
	if !foundCreatedResult {
		t.Fatalf("expected created tool-result with credRef and vaultStored=true in %+v", sessDetailA.Messages)
	}

	// Verify vps:updated emitted and ZERO plaintext secret in any emitted event or log.
	evMu.Lock()
	sawVPSUpdated := false
	for _, ev := range events {
		if ev.Name == "vps:updated" {
			sawVPSUpdated = true
		}
		b, _ := json.Marshal(ev.Payload)
		if strings.Contains(string(b), rawPassword) {
			t.Fatalf("plaintext secret leaked in emitted event %s: %s", ev.Name, string(b))
		}
	}
	for _, line := range logLines {
		if strings.Contains(line, rawPassword) {
			t.Fatalf("plaintext secret leaked in runtime log: %s", line)
		}
	}
	evMu.Unlock()
	if !sawVPSUpdated {
		t.Fatalf("expected vps:updated event emitted on Path A host creation")
	}

	// Scan raw SQLite DB file & WAL bytes to guarantee zero plaintext password persisted anywhere on disk.
	for _, suffix := range []string{"", "-wal"} {
		rawDB, rerr := os.ReadFile(filepath.Join(homeDir, "routehelm.db"+suffix))
		if rerr == nil && strings.Contains(string(rawDB), rawPassword) {
			t.Fatalf("plaintext password found in routehelm.db%s!", suffix)
		}
	}

	// --- Path B: No credential provided -> pauses with inline secret-input-request + agent:secret_prompt,
	// does NOT create host until ResolveSecretInput(submit), then creates host + resumes continuation ---
	const pathBSecret = "PathB_InlineVaultSecret#2026"
	toolArgsB, _ := json.Marshal(map[string]any{
		"name":        "SG-NoCred-02",
		"host":        "203.0.113.55",
		"port":        2222,
		"username":    "ubuntu",
		"role":        "landing",
		"tags":        []string{"landing", "sg"},
		"provider":    "Bandwagon",
		"region":      "SG",
		"expireDate":  "2026/12/31",
		"monthlyBwGb": 2000,
		"notes":       "needs password via inline vault card",
	})
	httpSrv.ClearRequests()
	httpSrv.SetLLMRules([]agenthttp.LLMRule{
		{
			Target:             "magpie",
			UserPromptContains: "create-path-b",
			HasToolResult:      &hasToolFalse,
			OneShot:            true,
			Action:             "stream_script",
			Script: []agenthttp.ScriptStep{
				{Kind: "tool_call", ToolCallID: "tc_create_b", ToolName: "vps_create_host", Arguments: string(toolArgsB)},
			},
		},
		{
			Target:             "magpie",
			UserPromptContains: "create-path-b",
			HasToolResult:      &hasToolTrue,
			OneShot:            true,
			Action:             "stream_script",
			Script: []agenthttp.ScriptStep{
				{Kind: "text", Text: "SG-NoCred-02 has been created using your encrypted Vault credential."},
			},
		},
	})

	ackB, err := mgr.SendMessage(ctx, agent.SendMessageInput{
		Prompt: "create-path-b Add SG-NoCred-02 at 203.0.113.55 port 2222 user ubuntu",
	})
	if err != nil {
		t.Fatalf("SendMessage Path B: %v", err)
	}
	waitCtxB, cancelB := context.WithTimeout(ctx, 10*time.Second)
	defer cancelB()
	if err := mgr.WaitRun(waitCtxB, ackB.RunID); err != nil {
		t.Fatalf("WaitRun Path B: %v", err)
	}

	// Host count must remain 1 while awaiting inline Vault input, and LLM must only have been called once (paused!).
	hostsAfterB, err := st.ListHosts(ctx)
	if err != nil {
		t.Fatalf("ListHosts after Path B: %v", err)
	}
	if len(hostsAfterB) != 1 {
		t.Fatalf("expected Path B NOT to create unauthenticated host before ResolveSecretInput, got %d hosts", len(hostsAfterB))
	}
	if reqs := httpSrv.Requests(); len(reqs) != 1 {
		t.Fatalf("expected agent turn to pause after 1 LLM request while awaiting secret input, got %d requests", len(reqs))
	}

	// Verify agent:secret_prompt emitted with exact prefilled hostDraft and awaiting_secret_input status.
	evMu.Lock()
	var promptState *agent.SecretPromptState
	for _, ev := range events {
		if ev.Name == "agent:secret_prompt" {
			if p, ok := ev.Payload.(agent.SecretPromptState); ok && p.Status == "awaiting_secret_input" {
				cp := p
				promptState = &cp
			}
		}
	}
	evMu.Unlock()
	if promptState == nil {
		t.Fatalf("expected agent:secret_prompt event emitted on Path B")
	}
	if promptState.RequestID == "" ||
		promptState.Kind != "host_create" ||
		promptState.VaultPrefix != "vault://ssh/" ||
		!promptState.AllowExisting ||
		promptState.HostDraft == nil ||
		promptState.HostDraft.Name != "SG-NoCred-02" ||
		promptState.HostDraft.Host != "203.0.113.55" ||
		promptState.HostDraft.Port != 2222 ||
		promptState.HostDraft.Username != "ubuntu" ||
		promptState.HostDraft.Role != "landing" ||
		promptState.HostDraft.Provider != "Bandwagon" ||
		promptState.HostDraft.Region != "SG" ||
		promptState.HostDraft.ExpireDate != "2026-12-31" ||
		promptState.HostDraft.MonthlyBwGB != 2000 {
		t.Fatalf("unexpected agent:secret_prompt state: %+v", promptState)
	}

	// Verify ListPendingSecretPrompts returns the paused prompt.
	pendingPrompts, err := mgr.ListPendingSecretPrompts(ctx)
	if err != nil || len(pendingPrompts) != 1 || pendingPrompts[0].RequestID != promptState.RequestID {
		t.Fatalf("expected 1 pending secret prompt, got %+v (%v)", pendingPrompts, err)
	}

	// Verify Path B session message contains inline secret-input-request part AND awaiting_secret_input tool-result.
	sessDetailB, err := mgr.GetSession(ctx, ackB.SessionID)
	if err != nil {
		t.Fatalf("GetSession Path B: %v", err)
	}
	foundAwaitingResult := false
	foundSecretPart := false
	for _, msg := range sessDetailB.Messages {
		for _, p := range msg.Parts {
			if p.Type == "tool-result" && p.ToolName == "vps_create_host" {
				resMap, _ := p.Result.(map[string]any)
				draftMap, _ := resMap["hostDraft"].(map[string]any)
				if resMap["status"] == "awaiting_secret_input" &&
					resMap["requestId"] == promptState.RequestID &&
					draftMap["host"] == "203.0.113.55" {
					foundAwaitingResult = true
				}
			}
			if p.Type == "secret-input-request" && p.SecretPrompt != nil &&
				p.SecretPrompt.RequestID == promptState.RequestID &&
				p.SecretPrompt.Status == "awaiting_secret_input" {
				foundSecretPart = true
			}
		}
	}
	if !foundAwaitingResult || !foundSecretPart {
		t.Fatalf("expected awaiting_secret_input tool-result and inline secret-input-request part in %+v", sessDetailB.Messages)
	}

	// Submit inline secret -> encrypts to Vault, creates SG-NoCred-02, updates inline part, resumes continuation!
	resolvedState, err := mgr.ResolveSecretInput(ctx, ackB.SessionID, promptState.RequestID, agent.ResolveSecretInputPayload{
		Action:   "submit",
		CredMode: vault.KindSSHPassword,
		Secret:   pathBSecret,
	})
	if err != nil {
		t.Fatalf("ResolveSecretInput Path B: %v", err)
	}
	if resolvedState.Status != "completed" || !strings.HasPrefix(resolvedState.VaultRef, "vault://ssh/") || resolvedState.HostID == "" {
		t.Fatalf("unexpected resolved SecretPromptState: %+v", resolvedState)
	}

	// Wait for post-secret continuation reply to finish streaming & persist.
	contDeadline := time.Now().Add(8 * time.Second)
	var resumedReplyFound bool
	for time.Now().Before(contDeadline) {
		detail, gerr := mgr.GetSession(ctx, ackB.SessionID)
		if gerr == nil {
			for _, m := range detail.Messages {
				if m.Role == "assistant" && strings.Contains(m.PlainText, "SG-NoCred-02 has been created") {
					resumedReplyFound = true
					break
				}
			}
		}
		if resumedReplyFound && mgr.ActiveRunsCount() == 0 {
			break
		}
		time.Sleep(40 * time.Millisecond)
	}
	if !resumedReplyFound {
		detail, _ := mgr.GetSession(ctx, ackB.SessionID)
		t.Fatalf("expected resumed assistant reply after ResolveSecretInput, got messages: %+v", detail.Messages)
	}

	// Verify SG-NoCred-02 exists in SQLite and Vault decrypts pathBSecret cleanly.
	hostsFinal, err := st.ListHosts(ctx)
	if err != nil || len(hostsFinal) != 2 {
		t.Fatalf("expected 2 hosts after Path B submit, got %d (%v)", len(hostsFinal), err)
	}
	sgHost, err := st.GetHost(ctx, resolvedState.HostID)
	if err != nil || sgHost.Name != "SG-NoCred-02" || sgHost.CredRef != resolvedState.VaultRef {
		t.Fatalf("unexpected created SG host: %+v (%v)", sgHost, err)
	}
	decB, _, err := v.Resolve(ctx, sgHost.CredRef)
	if err != nil || decB.Secret != pathBSecret {
		t.Fatalf("expected Vault decrypted Path B secret %q, got %q (%v)", pathBSecret, decB.Secret, err)
	}

	// Verify inline part in session updated to completed with vaultRef & zero plaintext anywhere!
	sessDetailFinal, _ := mgr.GetSession(ctx, ackB.SessionID)
	foundCompletedPart := false
	for _, msg := range sessDetailFinal.Messages {
		b, _ := json.Marshal(msg)
		if strings.Contains(string(b), pathBSecret) {
			t.Fatalf("Path B plaintext secret leaked in persisted message: %s", string(b))
		}
		for _, p := range msg.Parts {
			if p.Type == "secret-input-request" && p.SecretPrompt != nil &&
				p.SecretPrompt.RequestID == promptState.RequestID &&
				p.SecretPrompt.Status == "completed" &&
				p.SecretPrompt.VaultRef == resolvedState.VaultRef &&
				p.SecretPrompt.HostID == resolvedState.HostID {
				foundCompletedPart = true
			}
		}
	}
	if !foundCompletedPart {
		t.Fatalf("expected inline secret-input-request part updated to completed in %+v", sessDetailFinal.Messages)
	}

	// Zero plaintext in events, logs, LLM HTTP request bodies, and SQLite DB + WAL!
	evMu.Lock()
	for _, ev := range events {
		b, _ := json.Marshal(ev.Payload)
		if strings.Contains(string(b), pathBSecret) {
			t.Fatalf("Path B plaintext secret leaked in event %s: %s", ev.Name, string(b))
		}
	}
	for _, line := range logLines {
		if strings.Contains(line, pathBSecret) {
			t.Fatalf("Path B plaintext secret leaked in log: %s", line)
		}
	}
	evMu.Unlock()
	for _, req := range httpSrv.Requests() {
		if strings.Contains(req.BodyRaw, pathBSecret) {
			t.Fatalf("Path B plaintext secret leaked in LLM HTTP request body: %s", req.BodyRaw)
		}
	}
	for _, suffix := range []string{"", "-wal"} {
		rawDB, rerr := os.ReadFile(filepath.Join(homeDir, "routehelm.db"+suffix))
		if rerr == nil && strings.Contains(string(rawDB), pathBSecret) {
			t.Fatalf("Path B plaintext secret found in routehelm.db%s!", suffix)
		}
	}
}

func TestSecretInputRotateHostGenericVaultCancelAndCapabilityGating(t *testing.T) {
	ctx := context.Background()
	homeDir := t.TempDir()

	st, err := store.Open(filepath.Join(homeDir, "routehelm.db"))
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	v, err := vault.OpenWithKey(st.DB(), []byte("abcdef0123456789abcdef0123456789"))
	if err != nil {
		t.Fatalf("vault.OpenWithKey: %v", err)
	}
	cfg, err := config.NewManager(filepath.Join(homeDir, "settings.json"))
	if err != nil {
		t.Fatalf("config.NewManager: %v", err)
	}
	v.SetSettingsRefScanner(cfg.VaultRefScanner())
	eng, err := i18n.NewEngine(filepath.Join(homeDir, "locales"), nil)
	if err != nil {
		t.Fatalf("i18n.NewEngine: %v", err)
	}

	httpSrv, err := agenthttp.NewServer()
	if err != nil {
		t.Fatalf("agenthttp.NewServer: %v", err)
	}
	t.Cleanup(func() { _ = httpSrv.Close() })
	_ = httpSrv.SetMagpieRunning(true)
	t.Setenv("ROUTEHELM_MAGPIE_URL", httpSrv.MagpieURL())
	t.Setenv("ROUTEHELM_MODELSDEV_URL", httpSrv.ModelsDevURL())

	var evMu sync.Mutex
	var events []capturedEvent
	mgr := agent.NewManager(homeDir, st, v, cfg, eng, nil, nil,
		func(ev string, payload any) {
			evMu.Lock()
			events = append(events, capturedEvent{Name: ev, Payload: payload})
			evMu.Unlock()
		},
		nil,
	)
	t.Cleanup(func() { _ = mgr.Close() })

	// Seed an initial host with an old password in Vault.
	oldMeta, err := v.Store(ctx, vault.ScopeSSH, "Seed Host SSH", vault.KindSSHPassword, vault.SecretPayload{
		Secret:   "OldPass_0001",
		Username: "root",
	})
	if err != nil {
		t.Fatalf("vault.Store seed: %v", err)
	}
	if err := st.UpsertHost(ctx, store.HostRecord{
		ID:       "seed-host-1",
		Name:     "Seed-Host-1",
		Host:     "198.51.100.10",
		Port:     22,
		Username: "root",
		CredRef:  oldMeta.Ref,
		Role:     "direct",
		TagsJSON: `["seed"]`,
		Status:   "unknown",
		Notes:    "original note",
	}); err != nil {
		t.Fatalf("UpsertHost seed: %v", err)
	}
	_ = v.BindReference(ctx, oldMeta.Ref, "host", "seed-host-1", "credRef")

	hasToolFalse := false
	hasToolTrue := true

	// 1. vps_update_host updates metadata (expireDate) while preserving notes when omitted.
	httpSrv.SetLLMRules([]agenthttp.LLMRule{
		{
			Target:             "magpie",
			UserPromptContains: "update-meta",
			HasToolResult:      &hasToolFalse,
			OneShot:            true,
			Action:             "stream_script",
			Script: []agenthttp.ScriptStep{
				{Kind: "tool_call", ToolCallID: "tc_upd_1", ToolName: "vps_update_host", Arguments: `{"hostId":"seed-host-1","expireDate":"2027-06-30","region":"JP"}`},
			},
		},
		{
			Target:             "magpie",
			UserPromptContains: "update-meta",
			HasToolResult:      &hasToolTrue,
			OneShot:            true,
			Action:             "stream_script",
			Script:             []agenthttp.ScriptStep{{Kind: "text", Text: "Updated Seed-Host-1 metadata."}},
		},
	})
	ackUpd, err := mgr.SendMessage(ctx, agent.SendMessageInput{Prompt: "update-meta Set expire date"})
	if err != nil {
		t.Fatalf("SendMessage update-meta: %v", err)
	}
	_ = mgr.WaitRun(ctx, ackUpd.RunID)
	gotHost, _ := st.GetHost(ctx, "seed-host-1")
	if gotHost.ExpireDate != "2027-06-30" || gotHost.Region != "JP" || gotHost.Notes != "original note" || gotHost.CredRef != oldMeta.Ref {
		t.Fatalf("unexpected host after vps_update_host: %+v", gotHost)
	}

	// 2. vps_rotate_credential pauses -> ResolveSecretInput(submit) rotates Vault ref & resumes!
	const rotatedPass = "RotatedSSH_Secret#7788"
	httpSrv.SetLLMRules([]agenthttp.LLMRule{
		{
			Target:             "magpie",
			UserPromptContains: "rotate-cred",
			HasToolResult:      &hasToolFalse,
			OneShot:            true,
			Action:             "stream_script",
			Script: []agenthttp.ScriptStep{
				{Kind: "tool_call", ToolCallID: "tc_rot_1", ToolName: "vps_rotate_credential", Arguments: `{"hostId":"seed-host-1","description":"Rotate root password"}`},
			},
		},
		{
			Target:             "magpie",
			UserPromptContains: "rotate-cred",
			HasToolResult:      &hasToolTrue,
			OneShot:            true,
			Action:             "stream_script",
			Script:             []agenthttp.ScriptStep{{Kind: "text", Text: "SSH credential rotated cleanly."}},
		},
	})
	ackRot, err := mgr.SendMessage(ctx, agent.SendMessageInput{Prompt: "rotate-cred Rotate Seed-Host-1 SSH password"})
	if err != nil {
		t.Fatalf("SendMessage rotate-cred: %v", err)
	}
	_ = mgr.WaitRun(ctx, ackRot.RunID)

	pendRot, _ := mgr.ListPendingSecretPrompts(ctx)
	if len(pendRot) != 1 || pendRot[0].Kind != "host_credential_update" || pendRot[0].HostDraft == nil || pendRot[0].HostDraft.HostID != "seed-host-1" {
		t.Fatalf("expected 1 host_credential_update prompt, got %+v", pendRot)
	}
	rotRes, err := mgr.ResolveSecretInput(ctx, ackRot.SessionID, pendRot[0].RequestID, agent.ResolveSecretInputPayload{
		Action:   "submit",
		CredMode: vault.KindSSHPassword,
		Secret:   rotatedPass,
	})
	if err != nil || rotRes.Status != "completed" || !strings.HasPrefix(rotRes.VaultRef, "vault://ssh/") || rotRes.VaultRef == oldMeta.Ref {
		t.Fatalf("unexpected rotate ResolveSecretInput result: %+v (%v)", rotRes, err)
	}
	gotAfterRot, _ := st.GetHost(ctx, "seed-host-1")
	if gotAfterRot.CredRef != rotRes.VaultRef {
		t.Fatalf("expected host credRef rotated to %s, got %s", rotRes.VaultRef, gotAfterRot.CredRef)
	}
	decRot, _, err := v.Resolve(ctx, gotAfterRot.CredRef)
	if err != nil || decRot.Secret != rotatedPass {
		t.Fatalf("expected Vault decrypted rotated password %q, got %q (%v)", rotatedPass, decRot.Secret, err)
	}
	waitUntilNoActiveRuns(t, mgr, 6*time.Second)

	// 3. Generic vault_request_secret (api_key -> vault://api/) + submit!
	const apiKeySecret = "cf_live_token_9988776655"
	httpSrv.SetLLMRules([]agenthttp.LLMRule{
		{
			Target:             "magpie",
			UserPromptContains: "store-api-key",
			HasToolResult:      &hasToolFalse,
			OneShot:            true,
			Action:             "stream_script",
			Script: []agenthttp.ScriptStep{
				{Kind: "tool_call", ToolCallID: "tc_api_1", ToolName: "vault_request_secret", Arguments: `{"kind":"api_key","label":"Cloudflare DNS Token","description":"Used for DNS challenge"}`},
			},
		},
		{
			Target:             "magpie",
			UserPromptContains: "store-api-key",
			HasToolResult:      &hasToolTrue,
			OneShot:            true,
			Action:             "stream_script",
			Script:             []agenthttp.ScriptStep{{Kind: "text", Text: "Saved Cloudflare API token reference."}},
		},
	})
	ackAPI, err := mgr.SendMessage(ctx, agent.SendMessageInput{Prompt: "store-api-key Store Cloudflare token"})
	if err != nil {
		t.Fatalf("SendMessage store-api-key: %v", err)
	}
	_ = mgr.WaitRun(ctx, ackAPI.RunID)
	pendAPI, _ := mgr.ListPendingSecretPrompts(ctx)
	if len(pendAPI) != 1 || pendAPI[0].Kind != "api_key" || pendAPI[0].VaultPrefix != "vault://api/" {
		t.Fatalf("expected api_key secret prompt with vault://api/, got %+v", pendAPI)
	}
	apiRes, err := mgr.ResolveSecretInput(ctx, ackAPI.SessionID, pendAPI[0].RequestID, agent.ResolveSecretInputPayload{
		Action: "submit",
		Secret: apiKeySecret,
	})
	if err != nil || apiRes.Status != "completed" || !strings.HasPrefix(apiRes.VaultRef, "vault://api/") {
		t.Fatalf("unexpected api_key ResolveSecretInput: %+v (%v)", apiRes, err)
	}
	decAPI, _, err := v.Resolve(ctx, apiRes.VaultRef)
	if err != nil || decAPI.Secret != apiKeySecret {
		t.Fatalf("expected Vault decrypted API key %q, got %q (%v)", apiKeySecret, decAPI.Secret, err)
	}
	waitUntilNoActiveRuns(t, mgr, 6*time.Second)

	// 4. Generic vault_request_secret (proxy_secret -> vault://proxy/) + CANCEL -> resumes cleanly without storing!
	credsBeforeCancel, _ := v.ListMeta(ctx, "")
	httpSrv.SetLLMRules([]agenthttp.LLMRule{
		{
			Target:             "magpie",
			UserPromptContains: "cancel-proxy-secret",
			HasToolResult:      &hasToolFalse,
			OneShot:            true,
			Action:             "stream_script",
			Script: []agenthttp.ScriptStep{
				{Kind: "tool_call", ToolCallID: "tc_prx_1", ToolName: "vault_request_secret", Arguments: `{"kind":"proxy_secret","label":"Outbound Proxy Secret"}`},
			},
		},
		{
			Target:             "magpie",
			UserPromptContains: "cancel-proxy-secret",
			HasToolResult:      &hasToolTrue,
			OneShot:            true,
			Action:             "stream_script",
			Script:             []agenthttp.ScriptStep{{Kind: "text", Text: "Understood, cancelled proxy secret input."}},
		},
	})
	ackCan, err := mgr.SendMessage(ctx, agent.SendMessageInput{Prompt: "cancel-proxy-secret Need proxy secret"})
	if err != nil {
		t.Fatalf("SendMessage cancel-proxy-secret: %v", err)
	}
	_ = mgr.WaitRun(ctx, ackCan.RunID)
	pendCan, _ := mgr.ListPendingSecretPrompts(ctx)
	if len(pendCan) != 1 || pendCan[0].Kind != "proxy_secret" || pendCan[0].VaultPrefix != "vault://proxy/" {
		t.Fatalf("expected proxy_secret prompt with vault://proxy/, got %+v", pendCan)
	}
	canRes, err := mgr.ResolveSecretInput(ctx, ackCan.SessionID, pendCan[0].RequestID, agent.ResolveSecretInputPayload{
		Action: "cancel",
	})
	if err != nil || canRes.Status != "cancelled" || canRes.VaultRef != "" {
		t.Fatalf("unexpected cancel ResolveSecretInput: %+v (%v)", canRes, err)
	}
	credsAfterCancel, _ := v.ListMeta(ctx, "")
	if len(credsAfterCancel) != len(credsBeforeCancel) {
		t.Fatalf("cancelled secret prompt should not add Vault credentials: before=%d after=%d", len(credsBeforeCancel), len(credsAfterCancel))
	}
	waitUntilNoActiveRuns(t, mgr, 6*time.Second)

	// Zero plaintext anywhere on disk or in events!
	for _, secret := range []string{rotatedPass, apiKeySecret} {
		evMu.Lock()
		for _, ev := range events {
			b, _ := json.Marshal(ev.Payload)
			if strings.Contains(string(b), secret) {
				t.Fatalf("secret %q leaked in event %s", secret, ev.Name)
			}
		}
		evMu.Unlock()
		for _, suffix := range []string{"", "-wal"} {
			rawDB, rerr := os.ReadFile(filepath.Join(homeDir, "routehelm.db"+suffix))
			if rerr == nil && strings.Contains(string(rawDB), secret) {
				t.Fatalf("secret %q found in routehelm.db%s!", secret, suffix)
			}
		}
	}

	// 5. Capability gating: disable vpsManage & vaultInput via HITL patch and verify tool calls are rejected!
	outcome, err := cfg.Patch(config.PatchRequest{
		Caller: "user",
		Ops: []config.PatchOp{
			{Path: "agent.capabilities.vpsManage", Value: false},
			{Path: "agent.capabilities.vaultInput", Value: false},
		},
	})
	if err == nil || outcome.HITLCard == nil {
		t.Fatalf("expected HITL required when toggling capabilities")
	}
	if _, err := cfg.ApprovePatch(outcome.HITLCard.Token); err != nil {
		t.Fatalf("ApprovePatch disable caps: %v", err)
	}
	httpSrv.SetLLMRules([]agenthttp.LLMRule{
		{
			Target:             "magpie",
			UserPromptContains: "blocked-caps",
			HasToolResult:      &hasToolFalse,
			OneShot:            true,
			Action:             "stream_script",
			Script: []agenthttp.ScriptStep{
				{Kind: "tool_call", ToolCallID: "tc_blk_1", ToolName: "vps_create_host", Arguments: `{"name":"Blocked","host":"198.51.100.99","port":22}`},
				{Kind: "tool_call", ToolCallID: "tc_blk_2", ToolName: "vault_request_secret", Arguments: `{"kind":"generic_secret","label":"Blocked"}`},
			},
		},
		{
			Target:             "magpie",
			UserPromptContains: "blocked-caps",
			HasToolResult:      &hasToolTrue,
			OneShot:            true,
			Action:             "stream_script",
			Script:             []agenthttp.ScriptStep{{Kind: "text", Text: "Both tools were disabled."}},
		},
	})
	ackBlk, err := mgr.SendMessage(ctx, agent.SendMessageInput{Prompt: "blocked-caps Try creating host and requesting secret"})
	if err != nil {
		t.Fatalf("SendMessage blocked-caps: %v", err)
	}
	_ = mgr.WaitRun(ctx, ackBlk.RunID)
	pendBlk, _ := mgr.ListPendingSecretPrompts(ctx)
	if len(pendBlk) != 0 {
		t.Fatalf("expected 0 pending secret prompts when capabilities disabled, got %+v", pendBlk)
	}
	detailBlk, _ := mgr.GetSession(ctx, ackBlk.SessionID)
	errParts := 0
	for _, msg := range detailBlk.Messages {
		for _, p := range msg.Parts {
			if p.Type == "tool-result" && (p.ToolName == "vps_create_host" || p.ToolName == "vault_request_secret") {
				if resMap, ok := p.Result.(map[string]any); ok {
					if errMsg, _ := resMap["error"].(string); strings.Contains(errMsg, "CAPABILITY_DISABLED") {
						errParts++
					}
				}
			}
		}
	}
	if errParts != 2 {
		t.Fatalf("expected 2 disabled tool-result errors, got %d in %+v", errParts, detailBlk.Messages)
	}
}

func waitUntilNoActiveRuns(t *testing.T, mgr *agent.Manager, timeout time.Duration) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if mgr.ActiveRunsCount() == 0 {
			return
		}
		time.Sleep(30 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for active continuation runs to finish (remaining=%d)", mgr.ActiveRunsCount())
}
