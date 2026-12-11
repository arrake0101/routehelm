package ssh

import (
	"math/rand"
	"strings"
	"sync"
	"testing"
	"unicode/utf8"
)

// legacyUTF8RingBuffer is the pre-O(1) implementation, kept as a parity oracle.
type legacyUTF8RingBuffer struct {
	mu  sync.Mutex
	buf []byte
	max int
}

func (r *legacyUTF8RingBuffer) Write(p []byte) {
	if len(p) == 0 {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(p) >= r.max {
		slice := p[len(p)-r.max:]
		r.buf = append([]byte(nil), legacyTrimIncompleteLeadingUTF8(slice)...)
		return
	}
	r.buf = append(r.buf, p...)
	if len(r.buf) > r.max {
		excess := len(r.buf) - r.max
		trimmed := legacyTrimIncompleteLeadingUTF8(r.buf[excess:])
		r.buf = append([]byte(nil), trimmed...)
	}
}

func (r *legacyUTF8RingBuffer) String() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return strings.ToValidUTF8(string(r.buf), "")
}

func legacyTrimIncompleteLeadingUTF8(b []byte) []byte {
	for len(b) > 0 && !utf8.RuneStart(b[0]) {
		b = b[1:]
	}
	return b
}

func TestUTF8RingBufferParityWithLegacy(t *testing.T) {
	alphabet := [][]byte{
		[]byte("a"), []byte("Z"), []byte("\n"), []byte("é"), []byte("中"), []byte("😀"),
		{0x80}, {0xBF}, {0xE4, 0xB8}, {0xF0, 0x9F}, {0xFF},
	}
	for _, max := range []int{1, 2, 3, 4, 5, 7, 16, 64, 257} {
		for seed := int64(0); seed < 60; seed++ {
			rng := rand.New(rand.NewSource(seed*1000 + int64(max)))
			got := newUTF8RingBuffer(max)
			want := &legacyUTF8RingBuffer{max: max}
			for step := 0; step < 200; step++ {
				n := rng.Intn(max*2 + 3)
				var chunk []byte
				for len(chunk) < n {
					chunk = append(chunk, alphabet[rng.Intn(len(alphabet))]...)
				}
				got.Write(chunk)
				want.Write(chunk)
				if g, w := got.String(), want.String(); g != w {
					t.Fatalf("max=%d seed=%d step=%d: got %q want %q", max, seed, step, g, w)
				}
			}
		}
	}
}

func TestUTF8RingBufferDefaultsAndEmpty(t *testing.T) {
	r := newUTF8RingBuffer(0)
	if r.max != 256*1024 {
		t.Fatalf("default max = %d", r.max)
	}
	r.Write(nil)
	if r.String() != "" {
		t.Fatalf("expected empty")
	}
}

func BenchmarkUTF8RingBuffer_WriteSteady(b *testing.B) {
	r := newUTF8RingBuffer(256 * 1024)
	chunk := []byte(strings.Repeat("line of terminal output 中文 😀\r\n", 128))
	for i := 0; i < (256*1024)/len(chunk)+2; i++ {
		r.Write(chunk)
	}
	b.SetBytes(int64(len(chunk)))
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		r.Write(chunk)
	}
}
