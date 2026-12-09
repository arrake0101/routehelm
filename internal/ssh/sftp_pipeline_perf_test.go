package ssh_test

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"net"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"routehelm/internal/config"
	"routehelm/internal/ssh"
	"routehelm/internal/store"
	"routehelm/internal/testfixtures/sshserver"
	"routehelm/internal/vault"
)

func TestSFTPPipelineUploadDownloadProgressAndCancel(t *testing.T) {
	srv, st, v, _ := setupSSHTestEnv(t)
	cfgMgr, err := config.NewManager(filepath.Join(t.TempDir(), "settings.json"))
	if err != nil {
		t.Fatalf("config.NewManager: %v", err)
	}

	var mu sync.Mutex
	var events []ssh.SFTPProgress
	mgr := ssh.NewManager(st, v, cfgMgr, func(event string, data any) {
		if event == "sftp:progress" {
			if p, ok := data.(ssh.SFTPProgress); ok {
				mu.Lock()
				events = append(events, p)
				mu.Unlock()
			}
		}
	}, nil)
	t.Cleanup(func() { _ = mgr.CloseAll() })
	_ = srv

	payload := make([]byte, 1<<20) // 1 MiB
	if _, err := rand.Read(payload); err != nil {
		t.Fatalf("rand.Read: %v", err)
	}
	wantSum := sha256.Sum256(payload)

	// 1. Pipelined Upload with monotonic progress and final Done=true Percent=100 event.
	var lastUp int64
	upCalls := 0
	ctx := context.Background()
	if err := mgr.Upload(ctx, "jp-tokyo-01", "/tmp/pipeline-test.bin", bytes.NewReader(payload), int64(len(payload)), func(sent, total int64) {
		if sent < lastUp {
			t.Errorf("upload progress regressed: %d < %d", sent, lastUp)
		}
		lastUp = sent
		upCalls++
	}); err != nil {
		t.Fatalf("Upload: %v", err)
	}
	if upCalls == 0 || lastUp != int64(len(payload)) {
		t.Fatalf("upload progress calls=%d last=%d want=%d", upCalls, lastUp, len(payload))
	}

	// 2. Pipelined Download with byte-identical SHA-256 and monotonic progress.
	destPath := filepath.Join(t.TempDir(), "downloaded.bin")
	var lastDown int64
	downCalls := 0
	if err := mgr.DownloadToFile(ctx, "jp-tokyo-01", "/tmp/pipeline-test.bin", destPath, func(got, total int64) {
		if got < lastDown {
			t.Errorf("download progress regressed: %d < %d", got, lastDown)
		}
		lastDown = got
		downCalls++
	}); err != nil {
		t.Fatalf("DownloadToFile: %v", err)
	}
	if downCalls == 0 || lastDown != int64(len(payload)) {
		t.Fatalf("download progress calls=%d last=%d want=%d", downCalls, lastDown, len(payload))
	}
	gotBytes, err := os.ReadFile(destPath)
	if err != nil {
		t.Fatalf("ReadFile: %v", err)
	}
	if gotSum := sha256.Sum256(gotBytes); gotSum != wantSum {
		t.Fatalf("SHA256 mismatch after upload+download roundtrip")
	}

	mu.Lock()
	var sawUpDone, sawDownDone bool
	for _, ev := range events {
		if ev.Direction == "upload" && ev.Done && ev.Percent == 100 && ev.Error == "" {
			sawUpDone = true
		}
		if ev.Direction == "download" && ev.Done && ev.Percent == 100 && ev.Error == "" {
			sawDownDone = true
		}
	}
	mu.Unlock()
	if !sawUpDone || !sawDownDone {
		t.Fatalf("missing completion events: upDone=%v downDone=%v", sawUpDone, sawDownDone)
	}

	// 3. Mid-transfer Upload cancellation must stop promptly and emit Done=true with Error.
	cancelCtx, cancel := context.WithCancel(context.Background())
	err = mgr.Upload(cancelCtx, "jp-tokyo-01", "/tmp/pipeline-cancel.bin", bytes.NewReader(payload), int64(len(payload)), func(sent, _ int64) {
		if sent >= 64*1024 {
			cancel()
		}
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("expected context.Canceled on upload cancel, got %v", err)
	}

	// 4. Mid-transfer Download cancellation must clean up .part and return context.Canceled.
	dlCancelCtx, dlCancel := context.WithCancel(context.Background())
	dlCancelPath := filepath.Join(t.TempDir(), "canceled.bin")
	err = mgr.DownloadToFile(dlCancelCtx, "jp-tokyo-01", "/tmp/pipeline-test.bin", dlCancelPath, func(got, _ int64) {
		if got >= 64*1024 {
			dlCancel()
		}
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("expected context.Canceled on download cancel, got %v", err)
	}
	if _, statErr := os.Stat(dlCancelPath + ".part"); !os.IsNotExist(statErr) {
		t.Fatalf("expected .part file cleaned up after cancel")
	}
}

type delayedChunk struct {
	ready time.Time
	data  []byte
}

func startRTTProxy(tb testing.TB, targetAddr string, oneWay time.Duration) (int, func()) {
	tb.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		tb.Fatalf("listen rtt proxy: %v", err)
	}
	stopCh := make(chan struct{})
	var wg sync.WaitGroup
	pipe := func(dst, src net.Conn) {
		defer wg.Done()
		ch := make(chan delayedChunk, 512)
		var sendWG sync.WaitGroup
		sendWG.Add(1)
		go func() {
			defer sendWG.Done()
			for item := range ch {
				if d := time.Until(item.ready); d > 0 {
					time.Sleep(d)
				}
				if _, werr := dst.Write(item.data); werr != nil {
					return
				}
			}
		}()
		buf := make([]byte, 64*1024)
		for {
			n, rerr := src.Read(buf)
			if n > 0 {
				cp := make([]byte, n)
				copy(cp, buf[:n])
				ch <- delayedChunk{ready: time.Now().Add(oneWay), data: cp}
			}
			if rerr != nil {
				break
			}
		}
		close(ch)
		sendWG.Wait()
		_ = dst.Close()
	}

	wg.Add(1)
	go func() {
		defer wg.Done()
		for {
			clientConn, err := ln.Accept()
			if err != nil {
				select {
				case <-stopCh:
					return
				default:
					return
				}
			}
			upstream, err := net.Dial("tcp", targetAddr)
			if err != nil {
				_ = clientConn.Close()
				continue
			}
			wg.Add(2)
			go pipe(upstream, clientConn)
			go pipe(clientConn, upstream)
		}
	}()

	port := ln.Addr().(*net.TCPAddr).Port
	return port, func() {
		close(stopCh)
		_ = ln.Close()
	}
}

func setupRTTBenchmarkSSH(b *testing.B, oneWay time.Duration) (*ssh.Manager, string) {
	b.Helper()
	ctx := context.Background()
	srv, err := sshserver.NewServer(b.TempDir())
	if err != nil {
		b.Fatalf("NewServer: %v", err)
	}
	b.Cleanup(func() { _ = srv.Close() })

	target := net.JoinHostPort("127.0.0.1", itoa(srv.Port("jp-tokyo-01")))
	proxyPort, stopProxy := startRTTProxy(b, target, oneWay)
	b.Cleanup(stopProxy)

	dir := b.TempDir()
	st, err := store.Open(filepath.Join(dir, "routehelm.db"))
	if err != nil {
		b.Fatalf("store.Open: %v", err)
	}
	b.Cleanup(func() { _ = st.Close() })
	v, err := vault.OpenWithKey(st.DB(), []byte("0123456789abcdef0123456789abcdef"))
	if err != nil {
		b.Fatalf("OpenWithKey: %v", err)
	}
	cfgMgr, err := config.NewManager(filepath.Join(dir, "settings.json"))
	if err != nil {
		b.Fatalf("config.NewManager: %v", err)
	}
	pwMeta, err := v.Store(ctx, vault.ScopeSSH, "RTT Password", vault.KindSSHPassword, vault.SecretPayload{
		Secret:   sshserver.DefaultTestPassword,
		Username: "root",
	})
	if err != nil {
		b.Fatalf("Store pw: %v", err)
	}
	if err := st.UpsertHost(ctx, store.HostRecord{
		ID:       "rtt-host",
		Name:     "RTT-Host",
		Host:     "127.0.0.1",
		Port:     proxyPort,
		Username: "root",
		CredRef:  pwMeta.Ref,
	}); err != nil {
		b.Fatalf("UpsertHost: %v", err)
	}
	mgr := ssh.NewManager(st, v, cfgMgr, nil, nil)
	b.Cleanup(func() { _ = mgr.CloseAll() })
	// Warm up SSH + SFTP session before benchmark timing starts.
	if err := mgr.UploadBytes(ctx, "rtt-host", "/tmp/warmup.bin", []byte("ok")); err != nil {
		b.Fatalf("warmup upload: %v", err)
	}
	return mgr, dir
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var b [20]byte
	i := len(b)
	for n > 0 {
		i--
		b[i] = byte('0' + n%10)
		n /= 10
	}
	return string(b[i:])
}

func BenchmarkSFTPUpload_1MiB_40msRTT(b *testing.B) {
	mgr, _ := setupRTTBenchmarkSSH(b, 20*time.Millisecond)
	data := bytes.Repeat([]byte("routehelm-sftp-pipeline-bench-0123456789"), (1<<20)/40+1)[:1<<20]
	ctx := context.Background()
	b.SetBytes(int64(len(data)))
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if err := mgr.Upload(ctx, "rtt-host", "/tmp/bench-up.bin", bytes.NewReader(data), int64(len(data)), nil); err != nil {
			b.Fatalf("Upload: %v", err)
		}
	}
}

func BenchmarkSFTPDownload_1MiB_40msRTT(b *testing.B) {
	mgr, dir := setupRTTBenchmarkSSH(b, 20*time.Millisecond)
	data := bytes.Repeat([]byte("routehelm-sftp-pipeline-bench-0123456789"), (1<<20)/40+1)[:1<<20]
	ctx := context.Background()
	if err := mgr.Upload(ctx, "rtt-host", "/tmp/bench-down.bin", bytes.NewReader(data), int64(len(data)), nil); err != nil {
		b.Fatalf("seed Upload: %v", err)
	}
	dest := filepath.Join(dir, "bench-down.bin")
	b.SetBytes(int64(len(data)))
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if err := mgr.DownloadToFile(ctx, "rtt-host", "/tmp/bench-down.bin", dest, nil); err != nil {
			b.Fatalf("DownloadToFile: %v", err)
		}
	}
}
