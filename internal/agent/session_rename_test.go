package agent_test

import (
	"context"
	"encoding/json"
	"errors"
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

func TestRenameSessionValidationPersistenceAndEvent(t *testing.T) {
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

	var evMu sync.Mutex
	var updates []agent.SessionUpdatedEvent

	mgr := agent.NewManager(
		homeDir,
		st,
		v,
		cfg,
		eng,
		nil,
		nil,
		func(ev string, payload any) {
			if ev == "agent:session_updated" {
				if su, ok := payload.(agent.SessionUpdatedEvent); ok {
					evMu.Lock()
					updates = append(updates, su)
					evMu.Unlock()
				}
			}
		},
		nil,
	)
	t.Cleanup(func() { _ = mgr.Close() })

	sess, err := mgr.CreateSession(ctx, agent.CreateSessionInput{Title: "hi"})
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}

	// 1. Validation: empty sessionId, empty/control-only title, missing session
	if _, err := mgr.RenameSession(ctx, "", "Valid"); !errors.Is(err, agent.ErrInvalidInput) {
		t.Fatalf("expected ErrInvalidInput for empty sessionId, got %v", err)
	}
	if _, err := mgr.RenameSession(ctx, sess.ID, " \n\t\r "); !errors.Is(err, agent.ErrInvalidInput) {
		t.Fatalf("expected ErrInvalidInput for whitespace/control title, got %v", err)
	}
	if _, err := mgr.RenameSession(ctx, "sess_missing_404", "Valid"); !errors.Is(err, agent.ErrSessionNotFound) {
		t.Fatalf("expected ErrSessionNotFound for unknown session, got %v", err)
	}

	// 2. Collapse newlines/tabs/control chars & persist to SQLite + emit agent:session_updated
	renamed, err := mgr.RenameSession(ctx, sess.ID, "  Tokyo\n\tVPS\r\nLatency   Audit  ")
	if err != nil {
		t.Fatalf("RenameSession: %v", err)
	}
	if renamed.Title != "Tokyo VPS Latency Audit" {
		t.Fatalf("expected collapsed title 'Tokyo VPS Latency Audit', got %q", renamed.Title)
	}

	loaded, err := mgr.GetSession(ctx, sess.ID)
	if err != nil || loaded.Session.Title != "Tokyo VPS Latency Audit" {
		t.Fatalf("expected persisted renamed title in SQLite, got %+v (%v)", loaded.Session, err)
	}

	// 3. Clamp safely to max 80 UTF-8 runes
	longCJK := strings.Repeat("航舵运维诊断", 20) // 120 runes
	clamped, err := mgr.RenameSession(ctx, sess.ID, longCJK)
	if err != nil {
		t.Fatalf("RenameSession long title: %v", err)
	}
	if runeLen := len([]rune(clamped.Title)); runeLen != 80 {
		t.Fatalf("expected title clamped to 80 runes, got %d (%q)", runeLen, clamped.Title)
	}

	// 4. Vault secret scrubbing in title
	const secretVal = "sk-rename-secret-leak-12345"
	_, _ = v.Store(ctx, vault.ScopeProviders, "test-key", vault.KindLLMAPIKey, vault.SecretPayload{Secret: secretVal})
	scrubbed, err := mgr.RenameSession(ctx, sess.ID, "Debug "+secretVal)
	if err != nil {
		t.Fatalf("RenameSession secret scrub: %v", err)
	}
	if strings.Contains(scrubbed.Title, secretVal) {
		t.Fatalf("plaintext Vault secret leaked into session title: %q", scrubbed.Title)
	}

	evMu.Lock()
	defer evMu.Unlock()
	if len(updates) < 3 {
		t.Fatalf("expected >= 3 agent:session_updated events, got %d", len(updates))
	}
	if updates[0].SessionID != sess.ID || updates[0].Title != "Tokyo VPS Latency Audit" || updates[0].Source != "user" || updates[0].UpdatedAt == "" {
		t.Fatalf("unexpected first agent:session_updated payload: %+v", updates[0])
	}
}

func TestSessionRenameToolAlwaysAvailableAndLiveTurn(t *testing.T) {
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

	// Verify exact 13 capability switches and session_rename ALWAYS advertised even when all 13 switches are off.
	allOff := config.DefaultSettings()
	allOff.Agent.Capabilities = config.AgentCapabilities{}
	reg := agent.NewCapabilityRegistry(st, v, cfg, nil, nil, nil)
	if len(reg.ListCapabilities(allOff)) != 13 {
		t.Fatalf("expected exact 13 capability switches, got %d", len(reg.ListCapabilities(allOff)))
	}
	foundTool := false
	for _, td := range reg.ToolDefinitions(allOff) {
		if td.Name == "session_rename" {
			foundTool = true
		}
	}
	if !foundTool {
		t.Fatalf("expected session_rename always enabled in ToolDefinitions even when all 11 capabilities are off")
	}

	var evMu sync.Mutex
	var agentUpdates []agent.SessionUpdatedEvent

	mgr := agent.NewManager(
		homeDir,
		st,
		v,
		cfg,
		eng,
		nil,
		nil,
		func(ev string, payload any) {
			if ev == "agent:session_updated" {
				if su, ok := payload.(agent.SessionUpdatedEvent); ok {
					evMu.Lock()
					agentUpdates = append(agentUpdates, su)
					evMu.Unlock()
				}
			}
		},
		nil,
	)
	t.Cleanup(func() { _ = mgr.Close() })

	hasToolFalse := false
	hasToolTrue := true
	httpSrv.SetLLMRules([]agenthttp.LLMRule{
		{
			Target:             "magpie",
			UserPromptContains: "rename-turn",
			HasToolResult:      &hasToolFalse,
			OneShot:            true,
			Action:             "stream_script",
			Script: []agenthttp.ScriptStep{
				{
					Kind:       "tool_call",
					ToolCallID: "tc_rename_1",
					ToolName:   "session_rename",
					Arguments:  `{"title":"Tokyo VPS RTT 排查\n记录"}`,
				},
			},
		},
		{
			Target:             "magpie",
			UserPromptContains: "rename-turn",
			HasToolResult:      &hasToolTrue,
			OneShot:            true,
			Action:             "stream_script",
			Script: []agenthttp.ScriptStep{
				{Kind: "text", Text: "已将当前对话重命名为 Tokyo VPS RTT 排查 记录。"},
			},
		},
	})

	ack, err := mgr.SendMessage(ctx, agent.SendMessageInput{
		Prompt: "rename-turn 你好，请帮我排查东京机延迟并重命名对话",
	})
	if err != nil {
		t.Fatalf("SendMessage: %v", err)
	}
	waitCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	if err := mgr.WaitRun(waitCtx, ack.RunID); err != nil {
		t.Fatalf("WaitRun: %v", err)
	}

	detail, err := mgr.GetSession(ctx, ack.SessionID)
	if err != nil {
		t.Fatalf("GetSession: %v", err)
	}
	if detail.Session.Title != "Tokyo VPS RTT 排查 记录" {
		t.Fatalf("expected persisted session title updated by tool, got %q", detail.Session.Title)
	}

	foundToolRes := false
	for _, msg := range detail.Messages {
		for _, p := range msg.Parts {
			if p.Type == "tool-result" && p.ToolName == "session_rename" {
				resMap, _ := p.Result.(map[string]any)
				if resMap["status"] == "renamed" && resMap["sessionId"] == ack.SessionID && resMap["title"] == "Tokyo VPS RTT 排查 记录" {
					foundToolRes = true
				}
			}
		}
	}
	if !foundToolRes {
		b, _ := json.Marshal(detail.Messages)
		t.Fatalf("expected session_rename tool-result with status=renamed, got %s", string(b))
	}

	evMu.Lock()
	defer evMu.Unlock()
	if len(agentUpdates) != 1 || agentUpdates[0].SessionID != ack.SessionID || agentUpdates[0].Title != "Tokyo VPS RTT 排查 记录" || agentUpdates[0].Source != "agent" {
		t.Fatalf("expected 1 agent:session_updated event with source=agent, got %+v", agentUpdates)
	}
}

func TestListSessionsPopulatesActiveRunID(t *testing.T) {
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

	httpSrv.SetLLMRules([]agenthttp.LLMRule{
		{
			Target:             "magpie",
			UserPromptContains: "slow-active-run-check",
			TokenDelayMs:       600,
			Action:             "stream_script",
			Script: []agenthttp.ScriptStep{
				{Kind: "text", Text: "streaming chunk 1 "},
				{Kind: "text", Text: "streaming chunk 2"},
			},
		},
	})

	mgr := agent.NewManager(homeDir, st, v, cfg, eng, nil, nil, nil, nil)
	t.Cleanup(func() { _ = mgr.Close() })

	idleSess, err := mgr.CreateSession(ctx, agent.CreateSessionInput{Title: "Idle Session"})
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}

	ack, err := mgr.SendMessage(ctx, agent.SendMessageInput{
		Prompt: "slow-active-run-check",
	})
	if err != nil {
		t.Fatalf("SendMessage: %v", err)
	}

	sessions, err := mgr.ListSessions(ctx, agent.SessionFilter{})
	if err != nil {
		t.Fatalf("ListSessions: %v", err)
	}
	var foundRunning, foundIdle bool
	for _, s := range sessions {
		if s.ID == ack.SessionID {
			foundRunning = true
			if s.ActiveRunID != ack.RunID {
				t.Fatalf("expected active session %s to expose activeRunId=%q, got %q", s.ID, ack.RunID, s.ActiveRunID)
			}
		}
		if s.ID == idleSess.ID {
			foundIdle = true
			if s.ActiveRunID != "" {
				t.Fatalf("expected idle session %s to have empty activeRunId, got %q", s.ID, s.ActiveRunID)
			}
		}
	}
	if !foundRunning || !foundIdle {
		t.Fatalf("expected both running and idle sessions in list, foundRunning=%v foundIdle=%v", foundRunning, foundIdle)
	}

	_ = mgr.StopRun(ack.RunID)
	waitCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	_ = mgr.WaitRun(waitCtx, ack.RunID)

	after, err := mgr.ListSessions(ctx, agent.SessionFilter{})
	if err != nil {
		t.Fatalf("ListSessions after abort: %v", err)
	}
	for _, s := range after {
		if s.ID == ack.SessionID && s.ActiveRunID != "" {
			t.Fatalf("expected cleared activeRunId after run ends, got %q", s.ActiveRunID)
		}
	}
}
