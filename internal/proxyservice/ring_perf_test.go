package proxyservice

import (
	"fmt"
	"testing"
)

func TestLogRingWrapAndSince(t *testing.T) {
	r := newLogRing(4)
	if entries, seq := r.Since(0); len(entries) != 0 || seq != 0 {
		t.Fatalf("empty ring: entries=%d seq=%d", len(entries), seq)
	}
	for i := 1; i <= 10; i++ {
		e := r.Append("info", fmt.Sprintf("line-%d", i))
		if e.Seq != uint64(i) {
			t.Fatalf("append %d: got seq %d", i, e.Seq)
		}
	}
	entries, headSeq := r.Since(0)
	if headSeq != 10 || len(entries) != 4 {
		t.Fatalf("Since(0): len=%d headSeq=%d", len(entries), headSeq)
	}
	for i, want := range []uint64{7, 8, 9, 10} {
		if entries[i].Seq != want || entries[i].Payload != fmt.Sprintf("line-%d", want) {
			t.Fatalf("idx %d: got (%d, %q), want (%d, line-%d)", i, entries[i].Seq, entries[i].Payload, want, want)
		}
	}
	tail, headSeq := r.Since(8)
	if headSeq != 10 || len(tail) != 2 || tail[0].Seq != 9 || tail[1].Seq != 10 {
		t.Fatalf("Since(8): got %+v headSeq=%d", tail, headSeq)
	}
	empty, headSeq := r.Since(10)
	if headSeq != 10 || len(empty) != 0 {
		t.Fatalf("Since(10): got %+v headSeq=%d", empty, headSeq)
	}
}

func BenchmarkLogRing_AppendSteady(b *testing.B) {
	r := newLogRing(defaultLogRingCap)
	for i := 0; i < defaultLogRingCap+10; i++ {
		r.Append("info", "connection established to 1.1.1.1:443 via proxy")
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		r.Append("info", "connection established to 1.1.1.1:443 via proxy")
	}
}
