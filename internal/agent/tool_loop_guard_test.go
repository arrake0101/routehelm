package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"routehelm/internal/config"
)

func TestToolLoopGuardIdenticalRepeatConsecutiveAndJSONCanonicalization(t *testing.T) {
	guard := NewToolLoopGuard()

	argVariants := []string{
		`{"hostId":"jp-01","command":"ss -tulnp","timeoutSec":10}`,
		`{ "timeoutSec": 10, "command": "ss -tulnp", "hostId": "jp-01" }`,
		`{"command":"ss -tulnp","hostId":"jp-01","timeoutSec":10}`,
		`{"timeoutSec":10,"hostId":"jp-01","command":"ss -tulnp"}`,
		`{"hostId":"jp-01","timeoutSec":10,"command":"ss -tulnp"}`,
	}
	resVariants := []string{
		`{"exitCode":0,"stdout":"LISTEN 443"}`,
		`{"stdout":"LISTEN 443","exitCode":0}`,
		`{"exitCode":0, "stdout": "LISTEN 443"}`,
		`{"stdout":"LISTEN 443", "exitCode":0}`,
		`{"exitCode":0,"stdout":"LISTEN 443"}`,
	}

	wantActions := []LoopGuardAction{
		LoopGuardContinue,
		LoopGuardContinue,
		LoopGuardSoftNudge,
		LoopGuardSoftNudge,
		LoopGuardHardBreak,
	}

	for i, want := range wantActions {
		dec := guard.RecordRound([]ToolRoundRecord{{
			ToolName:   "ssh_exec",
			ArgsJSON:   argVariants[i],
			ResultText: resVariants[i],
			IsError:    false,
		}})
		if dec.Action != want {
			t.Fatalf("round %d: expected action %v, got %v (reason=%q)", i+1, want, dec.Action, dec.Reason)
		}
		if want == LoopGuardSoftNudge && !strings.Contains(dec.Hint, "<system_hint>") {
			t.Fatalf("round %d: expected <system_hint> in soft nudge, got %q", i+1, dec.Hint)
		}
	}
}

func TestToolLoopGuardSlidingWindowOscillation(t *testing.T) {
	guard := NewToolLoopGuard()
	callA := []ToolRoundRecord{{ToolName: "logs_search", ArgsJSON: `{"query":"a"}`, ResultText: `{"items":[]}`}}
	callB := []ToolRoundRecord{{ToolName: "logs_search", ArgsJSON: `{"query":"b"}`, ResultText: `{"items":[]}`}}

	var softRound, hardRound int
	for round := 1; round <= 12; round++ {
		rec := callA
		if round%2 == 0 {
			rec = callB
		}
		dec := guard.RecordRound(rec)
		if dec.Action == LoopGuardSoftNudge && softRound == 0 {
			softRound = round
		}
		if dec.Action == LoopGuardHardBreak {
			hardRound = round
			break
		}
	}
	// Round 7 is 4th occurrence of A within last 10 -> SoftNudge; Round 11 is 6th occurrence of A within last 12 -> HardBreak.
	if softRound != 7 {
		t.Fatalf("expected oscillating soft nudge at round 7, got %d", softRound)
	}
	if hardRound != 11 {
		t.Fatalf("expected oscillating hard break at round 11, got %d", hardRound)
	}
}

func TestToolLoopGuardConsecutiveErrorsAndImmediateReset(t *testing.T) {
	guard := NewToolLoopGuard()

	// 4 consecutive distinct failing rounds -> Continue
	for i := 1; i <= 4; i++ {
		dec := guard.RecordRound([]ToolRoundRecord{{
			ToolName:   "ssh_exec",
			ArgsJSON:   fmt.Sprintf(`{"command":"fail-%d"}`, i),
			ResultText: fmt.Sprintf(`{"error":"err-%d"}`, i),
			IsError:    true,
		}})
		if dec.Action != LoopGuardContinue {
			t.Fatalf("error round %d: expected Continue, got %v", i, dec.Action)
		}
	}

	// 5th consecutive failing round -> SoftNudge
	dec5 := guard.RecordRound([]ToolRoundRecord{{
		ToolName:   "ssh_exec",
		ArgsJSON:   `{"command":"fail-5"}`,
		ResultText: `{"error":"err-5"}`,
		IsError:    true,
	}})
	if dec5.Action != LoopGuardSoftNudge || dec5.Reason != "consecutive_errors" {
		t.Fatalf("expected SoftNudge(consecutive_errors) on round 5, got %+v", dec5)
	}

	// Mixed round (1 error + 1 success) MUST immediately reset consecutive error counter
	decReset := guard.RecordRound([]ToolRoundRecord{
		{ToolName: "ssh_exec", ArgsJSON: `{"command":"fail-6"}`, ResultText: `{"error":"err-6"}`, IsError: true},
		{ToolName: "logs_search", ArgsJSON: `{"query":"ok"}`, ResultText: `{"ok":true}`, IsError: false},
	})
	if decReset.Action != LoopGuardContinue {
		t.Fatalf("expected Continue after partial success reset, got %+v", decReset)
	}

	// Now 7 consecutive failing rounds -> SoftNudge on 5..7, HardBreak on 8
	for i := 1; i <= 8; i++ {
		dec := guard.RecordRound([]ToolRoundRecord{{
			ToolName:   "ssh_exec",
			ArgsJSON:   fmt.Sprintf(`{"command":"post-reset-fail-%d"}`, i),
			ResultText: fmt.Sprintf(`{"error":"post-reset-err-%d"}`, i),
			IsError:    true,
		}})
		switch {
		case i <= 4 && dec.Action != LoopGuardContinue:
			t.Fatalf("post-reset error round %d: expected Continue, got %+v", i, dec)
		case i >= 5 && i <= 7 && dec.Action != LoopGuardSoftNudge:
			t.Fatalf("post-reset error round %d: expected SoftNudge, got %+v", i, dec)
		case i == 8 && (dec.Action != LoopGuardHardBreak || dec.Reason != "consecutive_errors"):
			t.Fatalf("post-reset error round 8: expected HardBreak(consecutive_errors), got %+v", dec)
		}
	}
}

func TestToolLoopGuardProgressing100RoundsNeverTrip(t *testing.T) {
	guard := NewToolLoopGuard()
	for i := 1; i <= 100; i++ {
		dec := guard.RecordRound([]ToolRoundRecord{{
			ToolName:   "ssh_exec",
			ArgsJSON:   fmt.Sprintf(`{"hostId":"h-%d","command":"check-%d"}`, i%5, i),
			ResultText: fmt.Sprintf(`{"exitCode":0,"stdout":"progress-%d"}`, i),
			IsError:    false,
		}})
		if dec.Action != LoopGuardContinue {
			t.Fatalf("progressing round %d unexpectedly tripped guard: %+v", i, dec)
		}
	}
}

func TestCompactOlderInTurnToolOutputsPreservesRecentFourRoundsAndVaultRefs(t *testing.T) {
	msgs := []LLMMessage{{Role: "system", Content: "sys"}, {Role: "user", Content: "deploy"}}
	var indices [][]int

	// Create 16 rounds with ~8 KB tool output each (> 48 KB in older 12 rounds).
	for r := 0; r < 16; r++ {
		payload := fmt.Sprintf(`{"ok":true,"hostId":"h-%02d","credRef":"vault://ssh/key_%02d","stdout":"%s"}`,
			r, r, strings.Repeat(fmt.Sprintf("line-%02d-", r), 950))
		msgs = append(msgs,
			LLMMessage{Role: "assistant", ToolCalls: []LLMToolCall{{ID: fmt.Sprintf("c%d", r), Name: "ssh_exec", Arguments: "{}"}}},
			LLMMessage{Role: "tool", ToolCallID: fmt.Sprintf("c%d", r), Content: payload},
		)
		indices = append(indices, []int{len(msgs) - 1})
	}

	// Below minRound should not compact.
	if n := compactOlderInTurnToolOutputs(msgs, indices[:11], longTurnCompactMinRound, longTurnKeepRecentRounds, longTurnOlderToolBudgetBytes); n != 0 {
		t.Fatalf("expected 0 compactions below minRound, got %d", n)
	}

	recentOriginals := make([]string, longTurnKeepRecentRounds)
	for i := 0; i < longTurnKeepRecentRounds; i++ {
		idx := indices[len(indices)-longTurnKeepRecentRounds+i][0]
		recentOriginals[i] = msgs[idx].Content
	}

	compacted := compactOlderInTurnToolOutputs(msgs, indices, longTurnCompactMinRound, longTurnKeepRecentRounds, longTurnOlderToolBudgetBytes)
	if compacted == 0 {
		t.Fatalf("expected older bulky tool outputs to be compacted")
	}

	olderBytes := 0
	for r := 0; r < len(indices)-longTurnKeepRecentRounds; r++ {
		c := msgs[indices[r][0]].Content
		olderBytes += len(c)
		wantRef := fmt.Sprintf("vault://ssh/key_%02d", r)
		if !strings.Contains(c, wantRef) {
			t.Fatalf("round %d lost vault ref %s after compaction: %s", r, wantRef, c)
		}
	}
	if olderBytes > longTurnOlderToolBudgetBytes {
		t.Fatalf("expected older bytes <= %d after compaction, got %d", longTurnOlderToolBudgetBytes, olderBytes)
	}

	for i := 0; i < longTurnKeepRecentRounds; i++ {
		idx := indices[len(indices)-longTurnKeepRecentRounds+i][0]
		if msgs[idx].Content != recentOriginals[i] {
			t.Fatalf("recent round %d was unexpectedly modified during compaction", len(indices)-longTurnKeepRecentRounds+i)
		}
	}
}

func TestManagerRunEndToEndToolLoopHardBreakAndSettingsCap(t *testing.T) {
	t.Run("IdenticalRepeatInjectsSoftNudgeThenBreaksWithToolLoopStopReason", func(t *testing.T) {
		mgr, st, _, cfg, _, _, _, _, emitted, evMu := newWave21TestHarness(t)
		seedWave26AutoTagHosts(t, st)
		ctx := context.Background()

		var reqMu sync.Mutex
		var toolCounts []int
		var sawSoftNudgeOnRound4 bool
		var sawWrapUpPromptOnFinal bool

		oaiSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			raw, _ := io.ReadAll(r.Body)
			var parsed struct {
				Tools    []any `json:"tools"`
				Messages []struct {
					Role    string `json:"role"`
					Content string `json:"content"`
				} `json:"messages"`
			}
			_ = json.Unmarshal(raw, &parsed)

			reqMu.Lock()
			toolCounts = append(toolCounts, len(parsed.Tools))
			idx := len(toolCounts)
			if idx == 4 {
				for _, m := range parsed.Messages {
					if m.Role == "tool" && strings.Contains(m.Content, "<system_hint>") {
						sawSoftNudgeOnRound4 = true
					}
				}
			}
			if idx == 6 && len(parsed.Messages) > 0 {
				lastMsg := parsed.Messages[len(parsed.Messages)-1]
				if lastMsg.Role == "user" && strings.Contains(lastMsg.Content, "Automatic loop protection") {
					sawWrapUpPromptOnFinal = true
				}
			}
			reqMu.Unlock()

			w.Header().Set("Content-Type", "text/event-stream")
			if idx <= 5 {
				fmt.Fprintf(w, "data: {\"model\":\"gpt-4o\",\"choices\":[{\"delta\":{\"tool_calls\":[{\"index\":0,\"id\":\"call_dup_%d\",\"function\":{\"name\":\"vps_facts_read\",\"arguments\":\"{\\\"hostId\\\":\\\"jp-01\\\"}\"}}]},\"finish_reason\":\"tool_calls\"}]}\n\n", idx)
				_, _ = w.Write([]byte("data: [DONE]\n\n"))
				return
			}
			_, _ = w.Write([]byte("data: {\"model\":\"gpt-4o\",\"choices\":[{\"delta\":{\"content\":\"Paused because identical checks repeated without new signal.\"},\"finish_reason\":\"stop\"}]}\n\n"))
			_, _ = w.Write([]byte("data: [DONE]\n\n"))
		}))
		defer oaiSrv.Close()

		patchTestProvider(t, cfg, "oai-loop-dup", config.ProviderConfig{
			Kind: "openai-compat", Endpoint: oaiSrv.URL + "/v1", Enabled: true, Priority: 1, Models: []string{"gpt-4o"},
		})

		ack, err := mgr.SendMessage(ctx, SendMessageInput{Prompt: "Check jp-01 repeatedly"})
		if err != nil {
			t.Fatalf("SendMessage: %v", err)
		}
		if err := mgr.WaitRun(ctx, ack.RunID); err != nil {
			t.Fatalf("WaitRun: %v", err)
		}

		reqMu.Lock()
		gotCounts := append([]int(nil), toolCounts...)
		gotNudge := sawSoftNudgeOnRound4
		gotWrapPrompt := sawWrapUpPromptOnFinal
		reqMu.Unlock()

		if len(gotCounts) != 6 {
			t.Fatalf("expected 6 LLM calls (5 identical rounds + 1 tool-less wrap-up), got %d (%v)", len(gotCounts), gotCounts)
		}
		if gotCounts[5] != 0 {
			t.Fatalf("expected wrap-up call to receive 0 tools, got %d", gotCounts[5])
		}
		if !gotNudge {
			t.Fatalf("expected round 4 request to include <system_hint> soft nudge from round 3")
		}
		if !gotWrapPrompt {
			t.Fatalf("expected final wrap-up call to include toolLoopWrapUpPrompt")
		}

		var finishEv *StreamEvent
		for _, se := range collectStreamEvents(emitted, evMu) {
			if se.RunID == ack.RunID && se.EventType == "finish" {
				cp := se
				finishEv = &cp
			}
		}
		if finishEv == nil || finishEv.StopReason != StopReasonToolLoop || !finishEv.Truncated {
			t.Fatalf("expected finish StopReason=tool_loop Truncated=true, got %+v", finishEv)
		}
	})

	t.Run("ConsecutiveToolErrorsBreakAtRound8WithToolLoopStopReason", func(t *testing.T) {
		mgr, _, _, cfg, _, _, _, _, emitted, evMu := newWave21TestHarness(t)
		ctx := context.Background()

		var reqCount atomic.Int32
		oaiSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			n := reqCount.Add(1)
			w.Header().Set("Content-Type", "text/event-stream")
			if n <= 8 {
				fmt.Fprintf(w, "data: {\"model\":\"gpt-4o\",\"choices\":[{\"delta\":{\"tool_calls\":[{\"index\":0,\"id\":\"call_err_%d\",\"function\":{\"name\":\"missing_tool_%d\",\"arguments\":\"{}\"}}]},\"finish_reason\":\"tool_calls\"}]}\n\n", n, n)
				_, _ = w.Write([]byte("data: [DONE]\n\n"))
				return
			}
			_, _ = w.Write([]byte("data: {\"model\":\"gpt-4o\",\"choices\":[{\"delta\":{\"content\":\"Paused after consecutive tool errors.\"},\"finish_reason\":\"stop\"}]}\n\n"))
			_, _ = w.Write([]byte("data: [DONE]\n\n"))
		}))
		defer oaiSrv.Close()

		patchTestProvider(t, cfg, "oai-loop-err", config.ProviderConfig{
			Kind: "openai-compat", Endpoint: oaiSrv.URL + "/v1", Enabled: true, Priority: 1, Models: []string{"gpt-4o"},
		})

		ack, err := mgr.SendMessage(ctx, SendMessageInput{Prompt: "Trigger failing tools"})
		if err != nil {
			t.Fatalf("SendMessage: %v", err)
		}
		if err := mgr.WaitRun(ctx, ack.RunID); err != nil {
			t.Fatalf("WaitRun: %v", err)
		}

		if got := reqCount.Load(); got != 9 {
			t.Fatalf("expected 9 LLM calls (8 failing rounds + 1 wrap-up), got %d", got)
		}
		var finishEv *StreamEvent
		for _, se := range collectStreamEvents(emitted, evMu) {
			if se.RunID == ack.RunID && se.EventType == "finish" {
				cp := se
				finishEv = &cp
			}
		}
		if finishEv == nil || finishEv.StopReason != StopReasonToolLoop || !finishEv.Truncated {
			t.Fatalf("expected finish StopReason=tool_loop Truncated=true after 8 consecutive errors, got %+v", finishEv)
		}
	})

	t.Run("SettingsMaxToolRoundsCapsRunWhenPositiveAndNoHITLRequired", func(t *testing.T) {
		mgr, _, _, cfg, _, _, _, _, emitted, evMu := newWave21TestHarness(t)
		ctx := context.Background()

		// Patch agent.maxToolRounds = 4 via RiskLow (must apply without HITL card).
		patchOut, err := cfg.Patch(config.PatchRequest{
			Caller: "user",
			Ops:    []config.PatchOp{{Path: "agent.maxToolRounds", Value: 4}},
		})
		if err != nil || !patchOut.Applied || patchOut.HITLCard != nil {
			t.Fatalf("expected RiskLow patch for agent.maxToolRounds=4 to apply directly, got out=%+v err=%v", patchOut, err)
		}

		var reqCount atomic.Int32
		oaiSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			n := reqCount.Add(1)
			w.Header().Set("Content-Type", "text/event-stream")
			if n <= 4 {
				fmt.Fprintf(w, "data: {\"model\":\"gpt-4o\",\"choices\":[{\"delta\":{\"tool_calls\":[{\"index\":0,\"id\":\"call_cfg_%d\",\"function\":{\"name\":\"logs_search\",\"arguments\":\"{\\\"query\\\":\\\"q-%d\\\"}\"}}]},\"finish_reason\":\"tool_calls\"}]}\n\n", n, n)
				_, _ = w.Write([]byte("data: [DONE]\n\n"))
				return
			}
			_, _ = w.Write([]byte("data: {\"model\":\"gpt-4o\",\"choices\":[{\"delta\":{\"content\":\"Reached explicit 4-round settings cap.\"},\"finish_reason\":\"stop\"}]}\n\n"))
			_, _ = w.Write([]byte("data: [DONE]\n\n"))
		}))
		defer oaiSrv.Close()

		patchTestProvider(t, cfg, "oai-cfg-cap", config.ProviderConfig{
			Kind: "openai-compat", Endpoint: oaiSrv.URL + "/v1", Enabled: true, Priority: 1, Models: []string{"gpt-4o"},
		})

		ack, err := mgr.SendMessage(ctx, SendMessageInput{Prompt: "Inspect with settings cap"})
		if err != nil {
			t.Fatalf("SendMessage: %v", err)
		}
		if err := mgr.WaitRun(ctx, ack.RunID); err != nil {
			t.Fatalf("WaitRun: %v", err)
		}

		if got := reqCount.Load(); got != 5 {
			t.Fatalf("expected 5 LLM calls (4 capped rounds + 1 wrap-up), got %d", got)
		}
		var finishEv *StreamEvent
		for _, se := range collectStreamEvents(emitted, evMu) {
			if se.RunID == ack.RunID && se.EventType == "finish" {
				cp := se
				finishEv = &cp
			}
		}
		if finishEv == nil || finishEv.StopReason != StopReasonMaxToolRounds || !finishEv.Truncated {
			t.Fatalf("expected finish StopReason=max_tool_rounds Truncated=true, got %+v", finishEv)
		}
	})

	t.Run("ContinuationLoopTripsToolLoopGuardOnRepeatedCalls", func(t *testing.T) {
		mgr, st, _, cfg, _, _, _, _, emitted, evMu := newWave21TestHarness(t)
		setCapTest(t, cfg, config.PatchOp{Path: "agent.autonomy", Value: "strict"})
		attachWave28StubSSH(mgr)
		seedWave26AutoTagHosts(t, st)
		ctx := context.Background()

		var reqCount atomic.Int32
		oaiSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			n := reqCount.Add(1)
			w.Header().Set("Content-Type", "text/event-stream")
			switch {
			case n == 1:
				_, _ = w.Write([]byte("data: {\"model\":\"gpt-4o\",\"choices\":[{\"delta\":{\"tool_calls\":[{\"index\":0,\"id\":\"call_h_loop\",\"function\":{\"name\":\"ssh_exec\",\"arguments\":\"{\\\"hostId\\\":\\\"jp-01\\\",\\\"command\\\":\\\"systemctl restart nginx\\\"}\"}}]},\"finish_reason\":\"tool_calls\"}]}\n\n"))
				_, _ = w.Write([]byte("data: [DONE]\n\n"))
			case n >= 2 && n <= 6:
				fmt.Fprintf(w, "data: {\"model\":\"gpt-4o\",\"choices\":[{\"delta\":{\"tool_calls\":[{\"index\":0,\"id\":\"call_cont_dup_%d\",\"function\":{\"name\":\"vps_facts_read\",\"arguments\":\"{\\\"hostId\\\":\\\"jp-01\\\"}\"}}]},\"finish_reason\":\"tool_calls\"}]}\n\n", n)
				_, _ = w.Write([]byte("data: [DONE]\n\n"))
			default:
				_, _ = w.Write([]byte("data: {\"model\":\"gpt-4o\",\"choices\":[{\"delta\":{\"content\":\"Continuation paused by loop guard.\"},\"finish_reason\":\"stop\"}]}\n\n"))
				_, _ = w.Write([]byte("data: [DONE]\n\n"))
			}
		}))
		defer oaiSrv.Close()

		patchTestProvider(t, cfg, "oai-cont-loop", config.ProviderConfig{
			Kind: "openai-compat", Endpoint: oaiSrv.URL + "/v1", Enabled: true, Priority: 1, Models: []string{"gpt-4o"},
		})

		ack, err := mgr.SendMessage(ctx, SendMessageInput{Prompt: "Restart nginx", HostIDs: []string{"jp-01"}})
		if err != nil {
			t.Fatalf("SendMessage: %v", err)
		}
		if err := mgr.WaitRun(ctx, ack.RunID); err != nil {
			t.Fatalf("WaitRun: %v", err)
		}
		pending, err := mgr.ListPendingHITL(ctx)
		if err != nil || len(pending) == 0 {
			t.Fatalf("ListPendingHITL: %+v (%v)", pending, err)
		}
		if _, err := mgr.ApproveHITL(ctx, pending[0].ApprovalID, "", "", ""); err != nil {
			t.Fatalf("ApproveHITL: %v", err)
		}
		waitCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		if err := mgr.WaitAllContinuations(waitCtx); err != nil {
			t.Fatalf("WaitAllContinuations: %v", err)
		}

		var contFinish *StreamEvent
		for _, se := range collectStreamEvents(emitted, evMu) {
			if strings.HasPrefix(se.RunID, "cont_") && se.EventType == "finish" {
				cp := se
				contFinish = &cp
			}
		}
		if contFinish == nil || contFinish.StopReason != StopReasonToolLoop || !contFinish.Truncated {
			t.Fatalf("expected continuation finish StopReason=tool_loop Truncated=true, got %+v", contFinish)
		}
	})
}
