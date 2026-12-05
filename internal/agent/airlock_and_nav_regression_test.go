package agent

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"routehelm/internal/config"
	"routehelm/internal/i18n"
	"routehelm/internal/store"
	"routehelm/internal/vault"
)

func TestAirlockPreValidationNoLeakAndMultiTurnRetryHint(t *testing.T) {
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
	t.Cleanup(func() { _ = v.Close() })

	cfg, err := config.NewManager(filepath.Join(homeDir, "settings.json"))
	if err != nil {
		t.Fatalf("config.NewManager: %v", err)
	}
	eng, err := i18n.NewEngine(filepath.Join(homeDir, "locales"), nil)
	if err != nil {
		t.Fatalf("i18n.NewEngine: %v", err)
	}

	const rawPass = "MultiTurn#Secret99"
	var (
		mu     sync.Mutex
		bodies []string
		turn   int
	)
	llmSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/models") {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"data":[{"id":"gpt-4o"}]}`))
			return
		}
		var reqBody map[string]any
		_ = json.NewDecoder(r.Body).Decode(&reqBody)
		b, _ := json.Marshal(reqBody)

		mu.Lock()
		bodies = append(bodies, string(b))
		cur := turn
		turn++
		mu.Unlock()

		w.Header().Set("Content-Type", "text/event-stream")
		reply := "请问 SSH 端口是多少？"
		if cur > 0 {
			reply = "收到，我将使用已封存的凭据占位符完成建档。"
		}
		chunk, _ := json.Marshal(map[string]any{
			"choices": []map[string]any{{
				"delta": map[string]any{"content": reply},
			}},
		})
		_, _ = w.Write([]byte("data: " + string(chunk) + "\n\ndata: [DONE]\n\n"))
	}))
	defer llmSrv.Close()
	t.Setenv("ROUTEHELM_MAGPIE_URL", llmSrv.URL)

	mgr := NewManager(homeDir, st, v, cfg, eng, nil, nil, nil, nil)
	t.Cleanup(func() { _ = mgr.Close() })

	if _, err := mgr.SendMessage(ctx, SendMessageInput{
		SessionID: "sess-missing-404",
		Prompt:    "103.214.16.9 root 密码: " + rawPass,
	}); !errors.Is(err, ErrSessionNotFound) {
		t.Fatalf("expected ErrSessionNotFound for missing session, got %v", err)
	}
	if v.HasAirlockSession("sess-missing-404") {
		t.Fatalf("rejected SendMessage must not leak Airlock slot into RAM")
	}

	ack1, err := mgr.SendMessage(ctx, SendMessageInput{
		Prompt: "帮我录入 103.214.16.9 root 密码: " + rawPass,
	})
	if err != nil {
		t.Fatalf("SendMessage turn 1: %v", err)
	}
	waitCtx1, cancel1 := context.WithTimeout(ctx, 8*time.Second)
	defer cancel1()
	if err := mgr.WaitRun(waitCtx1, ack1.RunID); err != nil {
		t.Fatalf("WaitRun turn 1: %v", err)
	}

	activePH := v.ListActiveAirlockPlaceholders(ack1.SessionID)
	if len(activePH) != 1 || activePH[0].Placeholder != "{{SSH_PASSWORD_1}}" || activePH[0].HostHint != "103.214.16.9" || activePH[0].Hint == "" {
		t.Fatalf("unexpected ListActiveAirlockPlaceholders: %+v", activePH)
	}

	ack2, err := mgr.SendMessage(ctx, SendMessageInput{
		SessionID: ack1.SessionID,
		Prompt:    "端口是 2222",
	})
	if err != nil {
		t.Fatalf("SendMessage turn 2: %v", err)
	}
	waitCtx2, cancel2 := context.WithTimeout(ctx, 8*time.Second)
	defer cancel2()
	if err := mgr.WaitRun(waitCtx2, ack2.RunID); err != nil {
		t.Fatalf("WaitRun turn 2: %v", err)
	}

	msgs, err := st.ListChatMessages(ctx, ack1.SessionID, true)
	if err != nil {
		t.Fatalf("ListChatMessages: %v", err)
	}
	var firstUserText string
	var firstAssistantID string
	for _, msg := range msgs {
		if msg.Role == "user" && firstUserText == "" {
			firstUserText = msg.PlainText
		}
		if msg.Role == "assistant" {
			firstAssistantID = msg.ID
			break
		}
	}
	if firstAssistantID == "" || !strings.Contains(firstUserText, "••••••••") {
		t.Fatalf("expected masked user message and assistant message to retry, user=%q asst=%q", firstUserText, firstAssistantID)
	}

	ackRetry, err := mgr.SendMessage(ctx, SendMessageInput{
		SessionID:          ack1.SessionID,
		Prompt:             firstUserText,
		RetryFromMessageID: firstAssistantID,
	})
	if err != nil {
		t.Fatalf("SendMessage retry: %v", err)
	}
	waitCtx3, cancel3 := context.WithTimeout(ctx, 8*time.Second)
	defer cancel3()
	if err := mgr.WaitRun(waitCtx3, ackRetry.RunID); err != nil {
		t.Fatalf("WaitRun retry: %v", err)
	}

	mu.Lock()
	captured := append([]string(nil), bodies...)
	mu.Unlock()
	if len(captured) != 3 {
		t.Fatalf("expected 3 LLM requests (turn1, turn2, retry), got %d", len(captured))
	}
	for i, body := range captured {
		if strings.Contains(body, rawPass) {
			t.Fatalf("plaintext password leaked in LLM body %d", i)
		}
		if !strings.Contains(body, "{{SSH_PASSWORD_1}}") {
			t.Fatalf("expected {{SSH_PASSWORD_1}} visible in LLM body %d for multi-turn/retry", i)
		}
	}

	if _, err := v.PromoteAirlockPlaceholderToSSH(ctx, ack1.SessionID, "{{SSH_PASSWORD_1}}", "promoted", "root"); err != nil {
		t.Fatalf("PromoteAirlockPlaceholderToSSH: %v", err)
	}
	if rem := v.ListActiveAirlockPlaceholders(ack1.SessionID); len(rem) != 0 {
		t.Fatalf("expected promoted placeholder excluded from active hint list, got %+v", rem)
	}
}

func TestValidateAndNormalizeUINavExtendedRoutes(t *testing.T) {
	gotAgent, err := validateAndNormalizeUINav(map[string]any{"route": "agent"})
	if err != nil || gotAgent["route"] != "agent" {
		t.Fatalf("expected agent route accepted, got %+v err=%v", gotAgent, err)
	}

	gotMonitor, err := validateAndNormalizeUINav(map[string]any{"route": "monitor"})
	if err != nil || gotMonitor["route"] != "monitor" {
		t.Fatalf("expected monitor route accepted, got %+v err=%v", gotMonitor, err)
	}

	gotFlows, err := validateAndNormalizeUINav(map[string]any{
		"route":     "flows",
		"tab":       "runbook",
		"flow_slug": "vps-onboarding",
		"step_id":   "03-reconcile-singbox",
	})
	if err != nil {
		t.Fatalf("validateAndNormalizeUINav(flows): %v", err)
	}
	if gotFlows["route"] != "flows" || gotFlows["tab"] != "runbook" ||
		gotFlows["flowSlug"] != "vps-onboarding" || gotFlows["stepId"] != "03-reconcile-singbox" {
		t.Fatalf("unexpected normalized flows nav: %+v", gotFlows)
	}

	if _, err := validateAndNormalizeUINav(map[string]any{"route": "unknown_route"}); err == nil {
		t.Fatalf("expected invalid route rejected")
	}
}

type captureHostCreatorPort struct {
	mu       sync.Mutex
	lastCreate CreateHostInput
}

func (c *captureHostCreatorPort) CreateHost(_ context.Context, in CreateHostInput) (CreateHostOutput, error) {
	c.mu.Lock()
	c.lastCreate = in
	c.mu.Unlock()
	return CreateHostOutput{
		HostID:   "host-cap-1",
		Name:     in.Name,
		Host:     in.Host,
		Port:     in.Port,
		Username: in.Username,
		CredRef:  in.CredRef,
	}, nil
}

func (c *captureHostCreatorPort) UpdateHost(_ context.Context, in UpdateHostPortInput) (CreateHostOutput, error) {
	return CreateHostOutput{HostID: in.ID, Name: in.Name}, nil
}

func TestVPSCreateHostSkipProbeDefaultAndMutedAutoTagsEmitsFullRecord(t *testing.T) {
	ctx := context.Background()
	homeDir := t.TempDir()
	st, err := store.Open(filepath.Join(homeDir, "cap.db"))
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	v, err := vault.OpenWithKey(st.DB(), []byte("0123456789abcdef0123456789abcdef"))
	if err != nil {
		t.Fatalf("vault.OpenWithKey: %v", err)
	}
	t.Cleanup(func() { _ = v.Close() })

	var emittedEvent string
	var emittedPayload any
	reg := NewCapabilityRegistry(st, v, nil, nil, nil, func(event string, data any) {
		emittedEvent = event
		emittedPayload = data
	})
	creator := &captureHostCreatorPort{}
	reg.hostCreator = creator

	sshMeta, err := v.Store(ctx, vault.ScopeSSH, "cap-ssh", vault.KindSSHPassword, vault.SecretPayload{Secret: "Pass#12345"})
	if err != nil {
		t.Fatalf("vault.Store: %v", err)
	}
	caps := config.AgentCapabilities{VPSManage: true}
	if _, err := reg.execVPSCreateHost(ctx, "sess-1", "run-1", "tc-1", "vps_create_host", caps, map[string]any{
		"name":     "CapHost",
		"host":     "203.0.113.77",
		"port":     22,
		"username": "root",
		"credRef":  sshMeta.Ref,
	}, time.Now()); err != nil {
		t.Fatalf("execVPSCreateHost: %v", err)
	}
	if !creator.lastCreate.SkipProbe {
		t.Fatalf("expected execVPSCreateHost to default SkipProbe=true")
	}

	if err := st.UpsertHost(ctx, store.HostRecord{
		ID:       "h-mute-1",
		Name:     "Mute-Host",
		Host:     "203.0.113.78",
		Port:     22,
		Username: "root",
		CredRef:  sshMeta.Ref,
	}); err != nil {
		t.Fatalf("UpsertHost: %v", err)
	}
	if _, err := reg.execVPSUpdateHost(ctx, "sess-1", "run-1", "tc-2", "vps_update_host", nil, caps, map[string]any{
		"hostId":        "h-mute-1",
		"mutedAutoTags": []any{"speed"},
	}, time.Now()); err != nil {
		t.Fatalf("execVPSUpdateHost mutedAutoTags: %v", err)
	}
	if emittedEvent != "vps:updated" {
		t.Fatalf("expected vps:updated event, got %q", emittedEvent)
	}
	rec, ok := emittedPayload.(store.HostRecord)
	if !ok || rec.ID != "h-mute-1" || rec.Name != "Mute-Host" {
		t.Fatalf("expected full store.HostRecord on vps:updated, got %T (%+v)", emittedPayload, emittedPayload)
	}
}
