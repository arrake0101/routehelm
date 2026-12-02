package ssh_test

import (
	"context"
	"sync"
	"testing"
	"time"

	gossh "golang.org/x/crypto/ssh"

	"routehelm/internal/ssh"
)

func TestWave27_SSHSingleFlight_IdleTTLEviction_And_PooledSFTP(t *testing.T) {
	_, st, v, mgr := setupSSHTestEnv(t)
	defer mgr.CloseAll()
	_ = st
	_ = v

	ctx := context.Background()

	// 1. Single-flight dial: 8 concurrent cold GetOrDialClient calls coalesce onto ONE *gossh.Client pointer!
	const callers = 8
	clients := make([]*gossh.Client, callers)
	errs := make([]error, callers)
	start := make(chan struct{})
	var wg sync.WaitGroup
	wg.Add(callers)
	for i := 0; i < callers; i++ {
		i := i
		go func() {
			defer wg.Done()
			<-start
			c, _, err := mgr.GetOrDialClient(ctx, "jp-tokyo-01")
			clients[i] = c
			errs[i] = err
		}()
	}
	close(start)
	wg.Wait()

	var first *gossh.Client
	for i := 0; i < callers; i++ {
		if errs[i] != nil || clients[i] == nil {
			t.Fatalf("caller %d failed: client=%v err=%v", i, clients[i], errs[i])
		}
		if first == nil {
			first = clients[i]
		} else if clients[i] != first {
			t.Fatalf("expected single-flight dial to return identical *gossh.Client pointer across all %d callers", callers)
		}
	}

	// 2. Pooled SFTP client works cleanly across consecutive ops (ListDir, UploadBytes, Stat, ReadTextPreview, Remove)
	if err := mgr.UploadBytes(ctx, "jp-tokyo-01", "/tmp/w27_pool_test.txt", []byte("hello pooled sftp")); err != nil {
		t.Fatalf("UploadBytes: %v", err)
	}
	entries, err := mgr.ListDir(ctx, "jp-tokyo-01", "/tmp")
	if err != nil || len(entries) == 0 {
		t.Fatalf("ListDir: entries=%d err=%v", len(entries), err)
	}
	prev, err := mgr.ReadTextPreview(ctx, "jp-tokyo-01", "/tmp/w27_pool_test.txt", 1024)
	if err != nil || prev.Content != "hello pooled sftp" {
		t.Fatalf("ReadTextPreview: %+v err=%v", prev, err)
	}
	if err := mgr.Remove(ctx, "jp-tokyo-01", "/tmp/w27_pool_test.txt"); err != nil {
		t.Fatalf("Remove: %v", err)
	}

	// 3. Idle TTL eviction closes idle non-PTY clients while keeping active PTY clients alive!
	mgr.CloseHostClient("jp-tokyo-01")
	mgr.SetKeepaliveInterval(40 * time.Millisecond)
	mgr.SetIdleTTL(90 * time.Millisecond)

	cIdle, _, err := mgr.GetOrDialClient(ctx, "jp-tokyo-01")
	if err != nil {
		t.Fatalf("dial idle host: %v", err)
	}
	// Open an active PTY on sg-bgp-02 -> must NOT be evicted while PTY is alive!
	snap, err := mgr.OpenOrAttachPTY(ctx, "sg-bgp-02", 80, 24)
	if err != nil {
		t.Fatalf("OpenOrAttachPTY sg-bgp-02: %v", err)
	}
	cPTYBefore, _, err := mgr.GetOrDialClient(ctx, "sg-bgp-02")
	if err != nil {
		t.Fatalf("GetOrDialClient sg-bgp-02: %v", err)
	}

	// Wait past 90ms idle TTL
	time.Sleep(260 * time.Millisecond)

	// Non-PTY idle client must have been evicted -> next GetOrDialClient establishes a fresh *gossh.Client
	cIdleAfter, _, err := mgr.GetOrDialClient(ctx, "jp-tokyo-01")
	if err != nil {
		t.Fatalf("redial after idle eviction: %v", err)
	}
	if cIdleAfter == cIdle {
		t.Fatalf("expected idle non-PTY SSH client to be evicted after 90ms TTL")
	}

	// Active PTY client must STILL be the exact same pooled *gossh.Client!
	cPTYAfter, _, err := mgr.GetOrDialClient(ctx, "sg-bgp-02")
	if err != nil {
		t.Fatalf("GetOrDialClient sg-bgp-02 after sleep: %v", err)
	}
	if cPTYAfter != cPTYBefore {
		t.Fatalf("expected active PTY SSH client to be protected from idle eviction")
	}
	_ = mgr.CloseSession(snap.SessionID)
	_ = ssh.ErrConnectionLost
}

func TestWave27_IdleTTLProtectsInFlightExecStream(t *testing.T) {
	_, _, _, mgr := setupSSHTestEnv(t)
	defer mgr.CloseAll()

	ctx := context.Background()
	// Configure an aggressive idle TTL shorter than the 150ms RH_STREAM_TEST command.
	mgr.SetKeepaliveInterval(20 * time.Millisecond)
	mgr.SetIdleTTL(45 * time.Millisecond)

	cBefore, _, err := mgr.GetOrDialClient(ctx, "jp-tokyo-01")
	if err != nil {
		t.Fatalf("initial dial: %v", err)
	}

	res, err := mgr.ExecCommand(ctx, "jp-tokyo-01", "RH_STREAM_TEST", ssh.ExecOptions{
		Timeout: 3 * time.Second,
	})
	if err != nil {
		t.Fatalf("in-flight ExecCommand must not be killed by idle TTL: %v", err)
	}
	if res.ExitCode != 0 {
		t.Fatalf("expected exit 0, got %d (stdout=%q stderr=%q)", res.ExitCode, res.Stdout, res.Stderr)
	}
	cAfter, _, err := mgr.GetOrDialClient(ctx, "jp-tokyo-01")
	if err != nil {
		t.Fatalf("post-exec dial: %v", err)
	}
	if cAfter != cBefore {
		t.Fatalf("expected pooled SSH client to survive in-flight ExecCommand past idle TTL")
	}
}
