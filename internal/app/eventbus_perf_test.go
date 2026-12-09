package app

import (
	"context"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"routehelm/internal/proxy"
	"routehelm/internal/ssh"
	"routehelm/internal/store"
	"routehelm/internal/vault"
)

func TestEmitAtomicConcurrentAndDefenseInDepthScrub(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "emit.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer st.Close()
	v, err := vault.OpenWithKey(st.DB(), []byte("0123456789abcdef0123456789abcdef"))
	if err != nil {
		t.Fatalf("OpenWithKey: %v", err)
	}
	const secret = "TopSecretToken987654"
	if _, err := v.Store(context.Background(), vault.ScopeSSH, "pw", vault.KindSSHPassword, vault.SecretPayload{Secret: secret}); err != nil {
		t.Fatalf("Store: %v", err)
	}

	d := &Deps{
		Vault:   v,
		sseSubs: make(map[uint64]*sseSubscriber),
		sseDone: make(chan struct{}),
	}
	var got atomic.Int64
	d.AddEmitter(func(event string, data any) {
		got.Add(1)
		if chunk, ok := data.(ssh.StreamChunk); ok && strings.Contains(chunk.Data, secret) {
			t.Errorf("secret leaked on ssh:data: %q", chunk.Data)
		}
	})

	var wg sync.WaitGroup
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 200; j++ {
				d.Emit("ssh:data", ssh.StreamChunk{SessionID: "s1", Data: "line " + secret + "\n"})
				d.Emit(proxy.EventProxyTraffic, proxy.TrafficSample{UpRateBps: int64(j), DownRateBps: int64(j * 2)})
			}
		}()
	}
	wg.Add(1)
	go func() {
		defer wg.Done()
		for j := 0; j < 20; j++ {
			d.AddEmitter(func(string, any) {})
		}
	}()
	wg.Wait()
	if got.Load() != 4*200*2 {
		t.Fatalf("expected %d events, got %d", 4*200*2, got.Load())
	}
}

func BenchmarkEmit_SSHData(b *testing.B) {
	st, err := store.Open(filepath.Join(b.TempDir(), "bench.db"))
	if err != nil {
		b.Fatalf("Open: %v", err)
	}
	defer st.Close()
	v, err := vault.OpenWithKey(st.DB(), []byte("0123456789abcdef0123456789abcdef"))
	if err != nil {
		b.Fatalf("OpenWithKey: %v", err)
	}
	d := &Deps{
		Vault:   v,
		sseSubs: make(map[uint64]*sseSubscriber),
		sseDone: make(chan struct{}),
	}
	d.AddEmitter(func(string, any) {})
	chunk := ssh.StreamChunk{Type: "data", SessionID: "s1", HostID: "h1", Data: "root@vps:~# uptime\r\n 02:10:00 up 42 days\r\n", Seq: 1}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		d.Emit("ssh:data", chunk)
	}
}

func BenchmarkEmit_ProxyTraffic(b *testing.B) {
	st, err := store.Open(filepath.Join(b.TempDir(), "bench2.db"))
	if err != nil {
		b.Fatalf("Open: %v", err)
	}
	defer st.Close()
	v, err := vault.OpenWithKey(st.DB(), []byte("0123456789abcdef0123456789abcdef"))
	if err != nil {
		b.Fatalf("OpenWithKey: %v", err)
	}
	d := &Deps{
		Vault:   v,
		sseSubs: make(map[uint64]*sseSubscriber),
		sseDone: make(chan struct{}),
	}
	d.AddEmitter(func(string, any) {})
	sample := proxy.TrafficSample{UpRateBps: 102400, DownRateBps: 512000, UpTotalBytes: 9999999, DownTotalBytes: 88888888}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		d.Emit(proxy.EventProxyTraffic, sample)
	}
}
