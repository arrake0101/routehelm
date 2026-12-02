package app

import (
	"encoding/json"
	"net/http"
	"sync"
	"testing"

	"routehelm/internal/agent"
	"routehelm/internal/config"
)

func TestWave28_SSEBuffer512_And_TerminalAgentStreamNeverDropped(t *testing.T) {
	paths, err := config.ResolveHomePathsAt(t.TempDir())
	if err != nil {
		t.Fatalf("ResolveHomePathsAt: %v", err)
	}
	deps, err := NewDeps(paths)
	if err != nil {
		t.Fatalf("NewDeps: %v", err)
	}
	defer deps.Close()

	ch, unsub := deps.SubscribeEvents()
	defer unsub()

	if cap(ch) != 512 {
		t.Fatalf("expected SSE subscriber channel capacity 512, got %d", cap(ch))
	}

	// Fill all 512 buffer slots with non-terminal streaming deltas.
	for i := 0; i < 512; i++ {
		deps.Emit("agent:stream", agent.StreamEvent{
			SessionID: "sess-1",
			RunID:     "run-1",
			EventType: "part",
		})
	}
	if len(ch) != 512 {
		t.Fatalf("expected buffer completely full (512), got %d", len(ch))
	}

	// Emit all 3 terminal event types on a full buffer: each MUST be delivered (never silently dropped).
	terminals := []agent.StreamEvent{
		{SessionID: "sess-1", RunID: "run-1", EventType: "finish", StopReason: "length", Truncated: true},
		{SessionID: "sess-1", RunID: "run-2", EventType: "aborted", StopReason: "aborted"},
		{SessionID: "sess-1", RunID: "run-3", EventType: "error", StopReason: "error", Error: "upstream timeout"},
	}
	for _, ev := range terminals {
		deps.Emit("agent:stream", ev)
	}

	// Drain channel and confirm every terminal event is present.
	seen := map[string]agent.StreamEvent{}
	for len(ch) > 0 {
		ev := <-ch
		if ev.Event == "agent:stream" {
			if se, ok := ev.Data.(agent.StreamEvent); ok && se.EventType != "part" {
				seen[se.RunID] = se
			}
		}
	}
	for _, want := range terminals {
		got, ok := seen[want.RunID]
		if !ok {
			t.Fatalf("terminal event %q (%s) was dropped during 512-slot burst!", want.EventType, want.RunID)
		}
		if got.EventType != want.EventType || got.StopReason != want.StopReason || got.Truncated != want.Truncated {
			t.Fatalf("terminal event %s mismatch: got %+v want %+v", want.RunID, got, want)
		}
	}
}

func TestWave28_SSEConcurrentFlood_Unsub_And_Close_NoRace(t *testing.T) {
	paths, err := config.ResolveHomePathsAt(t.TempDir())
	if err != nil {
		t.Fatalf("ResolveHomePathsAt: %v", err)
	}
	deps, err := NewDeps(paths)
	if err != nil {
		t.Fatalf("NewDeps: %v", err)
	}

	var wg sync.WaitGroup
	for s := 0; s < 4; s++ {
		ch, unsub := deps.SubscribeEvents()
		wg.Add(1)
		go func(c <-chan SSEEvent, cancel func()) {
			defer wg.Done()
			for i := 0; i < 60; i++ {
				select {
				case _, ok := <-c:
					if !ok {
						return
					}
				default:
				}
			}
			cancel()
		}(ch, unsub)
	}
	wg.Add(1)
	go func() {
		defer wg.Done()
		for i := 0; i < 700; i++ {
			if i%50 == 0 {
				deps.Emit("agent:stream", agent.StreamEvent{
					SessionID:  "s1",
					RunID:      "r1",
					EventType:  "finish",
					StopReason: "stop",
				})
			} else {
				deps.Emit("agent:stream", agent.StreamEvent{
					SessionID: "s1",
					RunID:     "r1",
					EventType: "part",
				})
			}
		}
	}()
	wg.Wait()
	if err := deps.Close(); err != nil {
		t.Fatalf("deps.Close: %v", err)
	}
}

func TestWave28_HTTPBridge_SendMessage_ParsesInterruptField(t *testing.T) {
	paths, err := config.ResolveHomePathsAt(t.TempDir())
	if err != nil {
		t.Fatalf("ResolveHomePathsAt: %v", err)
	}
	deps, err := NewDeps(paths)
	if err != nil {
		t.Fatalf("NewDeps: %v", err)
	}
	defer deps.Close()

	// Verify SendMessageInput JSON unmarshaling in HTTP bridge accepts interrupt:true cleanly
	// and reaches AgentService.SendMessage (which creates/uses session cleanly).
	sess, err := deps.AgentSvc.CreateSession(agent.CreateSessionInput{Title: "Wave28 HTTP Interrupt"})
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}

	raw := map[string]any{
		"sessionId": sess.ID,
		"text":      "interrupt check",
		"interrupt": true,
	}
	body, _ := json.Marshal(raw)
	var decoded agent.SendMessageInput
	if err := json.Unmarshal(body, &decoded); err != nil {
		t.Fatalf("json.Unmarshal SendMessageInput: %v", err)
	}
	if !decoded.Interrupt || decoded.SessionID != sess.ID {
		t.Fatalf("expected Interrupt=true and SessionID=%s, got %+v", sess.ID, decoded)
	}

	res, code, _, rErr := dispatchRPCWithRev(deps, "AgentService.GetSession", []byte(`{"sessionId":"`+sess.ID+`"}`))
	if code != http.StatusOK || rErr != nil {
		t.Fatalf("dispatchRPCWithRev GetSession failed: code=%d err=%+v", code, rErr)
	}
	if detail, ok := res.(agent.SessionDetail); !ok || detail.Session.ID != sess.ID {
		t.Fatalf("unexpected GetSession result: %#v", res)
	}

	// Verify dispatchRPCWithRev forwards interrupt:true cleanly to AgentService.SendMessage
	// (no bad_json error; returns expected provider-not-configured or ack cleanly).
	_, sendCode, _, sendErr := dispatchRPCWithRev(deps, "AgentService.SendMessage", body)
	if sendCode == http.StatusBadRequest && sendErr != nil && sendErr.Code == "bad_json" {
		t.Fatalf("SendMessage rejected interrupt JSON field: %+v", sendErr)
	}
}

func TestWave28_SSESlowSubscriberDoesNotBlockSubscribeUnsubAndConcurrentSlotTheft(t *testing.T) {
	paths, err := config.ResolveHomePathsAt(t.TempDir())
	if err != nil {
		t.Fatalf("ResolveHomePathsAt: %v", err)
	}
	deps, err := NewDeps(paths)
	if err != nil {
		t.Fatalf("NewDeps: %v", err)
	}
	defer deps.Close()

	// 1. Fill slow subscriber completely with 512 terminal events so deliverSSEEvent enters 50ms grace wait
	slowCh, slowUnsub := deps.SubscribeEvents()
	defer slowUnsub()
	for i := 0; i < sseSubscriberBufferSize; i++ {
		deps.Emit("agent:stream", agent.StreamEvent{
			SessionID:  "s-slow",
			RunID:      "r-term",
			EventType:  "finish",
			StopReason: "stop",
		})
	}

	// Emit another terminal event in background (triggers 50ms grace wait on slowCh)
	emitDone := make(chan struct{})
	go func() {
		defer close(emitDone)
		deps.Emit("agent:stream", agent.StreamEvent{
			SessionID:  "s-slow",
			RunID:      "r-term-513",
			EventType:  "finish",
			StopReason: "stop",
		})
	}()

	// SubscribeEvents + unsub MUST complete without waiting for slow subscriber's 50ms grace wait (d.mu NOT held!)
	subDone := make(chan struct{})
	go func() {
		defer close(subDone)
		_, fastUnsub := deps.SubscribeEvents()
		fastUnsub()
	}()
	<-subDone
	<-emitDone
	// Drain slowCh
	for len(slowCh) > 0 {
		<-slowCh
	}

	// 2. Concurrent non-terminal flood MUST NOT steal evicted slots from terminal events!
	floodCh, floodUnsub := deps.SubscribeEvents()
	defer floodUnsub()
	for i := 0; i < sseSubscriberBufferSize; i++ {
		deps.Emit("agent:stream", agent.StreamEvent{SessionID: "s-flood", RunID: "r-flood", EventType: "part"})
	}
	var wg sync.WaitGroup
	stopFlood := make(chan struct{})
	for g := 0; g < 4; g++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				select {
				case <-stopFlood:
					return
				default:
					deps.Emit("agent:stream", agent.StreamEvent{SessionID: "s-flood", RunID: "r-flood", EventType: "part"})
				}
			}
		}()
	}
	deps.Emit("agent:stream", agent.StreamEvent{
		SessionID:  "s-flood",
		RunID:      "r-must-deliver",
		EventType:  "finish",
		StopReason: "stop",
	})
	close(stopFlood)
	wg.Wait()

	found := false
	for len(floodCh) > 0 {
		ev := <-floodCh
		if se, ok := ev.Data.(agent.StreamEvent); ok && se.RunID == "r-must-deliver" && se.EventType == "finish" {
			found = true
		}
	}
	if !found {
		t.Fatalf("terminal finish event lost during concurrent non-terminal SSE flood!")
	}
}
