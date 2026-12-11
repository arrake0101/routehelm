package app

import (
	"fmt"
	"testing"
)

func TestLogBusCircularWrapOrderAndClear(t *testing.T) {
	bus := NewLogBus(nil, nil)
	bus.capacity = 5

	for i := 1; i <= 12; i++ {
		bus.Publish(CategorySystem, "info", "src", fmt.Sprintf("msg-%d", i), nil)
	}
	entries := bus.List("", "", 0)
	if len(entries) != 5 {
		t.Fatalf("len=%d want 5", len(entries))
	}
	for i, want := range []int{8, 9, 10, 11, 12} {
		if entries[i].Message != fmt.Sprintf("msg-%d", want) {
			t.Fatalf("idx %d: got %q want msg-%d", i, entries[i].Message, want)
		}
	}
	limited := bus.List("", "", 2)
	if len(limited) != 2 || limited[0].Message != "msg-11" || limited[1].Message != "msg-12" {
		t.Fatalf("limited(2): %+v", limited)
	}
	bus.Clear()
	if got := bus.List("", "", 0); len(got) != 0 {
		t.Fatalf("after Clear: len=%d", len(got))
	}
	bus.Publish(CategoryAlert, "warn", "s", "after-clear", nil)
	after := bus.List("alert", "after", 0)
	if len(after) != 1 || after[0].Message != "after-clear" {
		t.Fatalf("after re-publish: %+v", after)
	}
}

func BenchmarkLogBus_PublishSteady(b *testing.B) {
	bus := NewLogBus(nil, nil)
	for i := 0; i < defaultLogCapacity+10; i++ {
		bus.Publish(CategorySystem, "info", "bench.src", "steady state log entry", nil)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		bus.Publish(CategorySystem, "info", "bench.src", "steady state log entry", nil)
	}
}
