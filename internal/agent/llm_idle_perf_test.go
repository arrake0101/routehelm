package agent

import (
	"context"
	"errors"
	"io"
	"testing"
	"time"
)

type repeatReadCloser struct {
	chunk []byte
}

func (r *repeatReadCloser) Read(p []byte) (int, error) {
	return copy(p, r.chunk), nil
}

func (r *repeatReadCloser) Close() error { return nil }

type blockingReadCloser struct {
	ch chan struct{}
}

func (b *blockingReadCloser) Read(p []byte) (int, error) {
	<-b.ch
	return 0, io.ErrClosedPipe
}

func (b *blockingReadCloser) Close() error {
	select {
	case <-b.ch:
	default:
		close(b.ch)
	}
	return nil
}

func TestIdleTimeoutReadCloserFiresAndResets(t *testing.T) {
	// 1. Multiple chunks complete cleanly without firing timeout.
	rc := newIdleTimeoutReadCloser(&repeatReadCloser{chunk: []byte("data: ok\n")}, 50*time.Millisecond)
	buf := make([]byte, 32)
	for i := 0; i < 10; i++ {
		n, err := rc.Read(buf)
		if err != nil || n == 0 {
			t.Fatalf("read %d: n=%d err=%v", i, n, err)
		}
	}
	_ = rc.Close()

	// 2. Stalled reader triggers context.DeadlineExceeded.
	stalled := newIdleTimeoutReadCloser(&blockingReadCloser{ch: make(chan struct{})}, 25*time.Millisecond)
	_, err := stalled.Read(buf)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("expected DeadlineExceeded, got %v", err)
	}
	_ = stalled.Close()
}

func BenchmarkIdleTimeoutReadCloser_ReadChunk(b *testing.B) {
	rc := newIdleTimeoutReadCloser(&repeatReadCloser{chunk: []byte("data: {\"delta\":\"hello\"}\n\n")}, llmStreamIdleTimeout)
	defer rc.Close()
	buf := make([]byte, 64)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := rc.Read(buf); err != nil {
			b.Fatalf("Read: %v", err)
		}
	}
}
