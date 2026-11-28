package ssh_test

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	gossh "golang.org/x/crypto/ssh"

	"routehelm/internal/config"
	"routehelm/internal/ssh"
	"routehelm/internal/store"
	"routehelm/internal/testfixtures/sshserver"
	"routehelm/internal/vault"
)

func setupSSHTestEnv(t *testing.T) (*sshserver.Server, *store.Store, *vault.Vault, *ssh.Manager) {
	t.Helper()
	ctx := context.Background()
	srv, err := sshserver.NewServer(t.TempDir())
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}
	t.Cleanup(func() { _ = srv.Close() })

	dir := t.TempDir()
	st, err := store.Open(filepath.Join(dir, "routehelm.db"))
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	v, err := vault.OpenWithKey(st.DB(), []byte("0123456789abcdef0123456789abcdef"))
	if err != nil {
		t.Fatalf("OpenWithKey: %v", err)
	}
	cfgMgr, err := config.NewManager(filepath.Join(dir, "settings.json"))
	if err != nil {
		t.Fatalf("config.NewManager: %v", err)
	}

	pwMeta, err := v.Store(ctx, vault.ScopeSSH, "JP Password", vault.KindSSHPassword, vault.SecretPayload{
		Secret:   sshserver.DefaultTestPassword,
		Username: "root",
	})
	if err != nil {
		t.Fatalf("Store pw: %v", err)
	}
	edMeta, err := v.Store(ctx, vault.ScopeSSH, "SG Ed25519", vault.KindSSHPrivateKey, vault.SecretPayload{
		Secret:   srv.ClientEd25519PrivateKeyPEM(),
		Username: "ubuntu",
	})
	if err != nil {
		t.Fatalf("Store ed25519: %v", err)
	}

	for _, rec := range []store.HostRecord{
		{ID: "jp-tokyo-01", Name: "JP-Tokyo-01", Host: "127.0.0.1", Port: srv.Port("jp-tokyo-01"), Username: "root", CredRef: pwMeta.Ref},
		{ID: "sg-bgp-02", Name: "SG-BGP-02", Host: "127.0.0.1", Port: srv.Port("sg-bgp-02"), Username: "ubuntu", CredRef: edMeta.Ref},
		{ID: "bad-vps-04", Name: "Bad-VPS-04", Host: "127.0.0.1", Port: srv.Port("bad-vps-04"), Username: "root", CredRef: pwMeta.Ref},
	} {
		if err := st.UpsertHost(ctx, rec); err != nil {
			t.Fatalf("UpsertHost %s: %v", rec.ID, err)
		}
		_ = v.BindReference(ctx, rec.CredRef, "host", rec.ID, "credRef")
	}

	mgr := ssh.NewManager(st, v, cfgMgr, nil, nil)
	t.Cleanup(func() { _ = mgr.CloseAll() })
	return srv, st, v, mgr
}

func waitForScrollback(t *testing.T, mgr *ssh.Manager, sessID, substr string) string {
	t.Helper()
	deadline := time.Now().Add(4 * time.Second)
	for time.Now().Before(deadline) {
		sb, err := mgr.GetScrollback(sessID)
		if err == nil && strings.Contains(sb, substr) {
			return sb
		}
		time.Sleep(25 * time.Millisecond)
	}
	sb, _ := mgr.GetScrollback(sessID)
	t.Fatalf("timed out waiting for %q in scrollback:\n%s", substr, sb)
	return ""
}

func TestPTYKeepAliveSwitchResizeCtrlCAndScrub(t *testing.T) {
	ctx := context.Background()
	srv, _, _, mgr := setupSSHTestEnv(t)

	// 1. Open PTY on jp-tokyo-01, change dir & export env var
	s1, err := mgr.OpenOrAttachPTY(ctx, "jp-tokyo-01", 100, 30)
	if err != nil {
		t.Fatalf("OpenOrAttachPTY jp: %v", err)
	}
	if s1.Reused {
		t.Fatalf("expected initial session Reused=false")
	}
	if err := mgr.SendInput(s1.SessionID, "cd /etc/sing-box && export RH_KEEP=alive_123\n"); err != nil {
		t.Fatalf("SendInput: %v", err)
	}
	waitForScrollback(t, mgr, s1.SessionID, "/etc/sing-box#")

	// 2. Open SG PTY via Ed25519 key (simulating switching host)
	s2, err := mgr.OpenOrAttachPTY(ctx, "sg-bgp-02", 90, 24)
	if err != nil {
		t.Fatalf("OpenOrAttachPTY sg: %v", err)
	}
	if mgr.ActiveSSHSessions() != 2 {
		t.Fatalf("expected 2 active SSH sessions, got %d", mgr.ActiveSSHSessions())
	}

	// 3. Re-attach to jp-tokyo-01 -> reused=true, CWD & env intact!
	reattached, err := mgr.OpenOrAttachPTY(ctx, "jp-tokyo-01", 100, 30)
	if err != nil {
		t.Fatalf("re-attach jp: %v", err)
	}
	if !reattached.Reused || reattached.SessionID != s1.SessionID {
		t.Fatalf("expected reused session %s, got %+v", s1.SessionID, reattached)
	}
	_ = mgr.SendInput(s1.SessionID, "pwd && echo $RH_KEEP\n")
	sb := waitForScrollback(t, mgr, s1.SessionID, "alive_123")
	if !strings.Contains(sb, "/etc/sing-box") {
		t.Fatalf("expected preserved CWD /etc/sing-box, got:\n%s", sb)
	}

	// 4. ResizePTY reflected in stty size (poll since SSH window-change is async wantReply=false)
	if err := mgr.ResizePTY(s1.SessionID, 72, 22); err != nil {
		t.Fatalf("ResizePTY: %v", err)
	}
	resizeDeadline := time.Now().Add(4 * time.Second)
	resized := false
	for time.Now().Before(resizeDeadline) {
		_ = mgr.SendInput(s1.SessionID, "stty size\n")
		time.Sleep(40 * time.Millisecond)
		if sb, gerr := mgr.GetScrollback(s1.SessionID); gerr == nil && strings.Contains(sb, "22 72") {
			resized = true
			break
		}
	}
	if !resized {
		sb, _ := mgr.GetScrollback(s1.SessionID)
		t.Fatalf("timed out waiting for \"22 72\" in scrollback after ResizePTY:\n%s", sb)
	}

	// 5. Streaming command interrupted by Ctrl+C (\x03)
	_ = mgr.SendInput(s1.SessionID, "stream\n")
	waitForScrollback(t, mgr, s1.SessionID, "streaming tick")
	_ = mgr.SendInput(s1.SessionID, "\x03")
	waitForScrollback(t, mgr, s1.SessionID, "^C")

	// 6. Secret scrubbing for Agent excerpt
	srv.SetJournalErrors("jp-tokyo-01", true)
	_ = mgr.SendInput(s1.SessionID, "journalctl -u sing-box -n 30\n")
	raw := waitForScrollback(t, mgr, s1.SessionID, "TLS handshake timeout")
	scrubbed := mgr.ScrubForAgent(raw)
	if strings.Contains(scrubbed, "sk-test-secret-TOKEN12345") || strings.Contains(scrubbed, sshserver.DefaultTestPassword) {
		t.Fatalf("ScrubForAgent leaked secret:\n%s", scrubbed)
	}

	// 7. ForceAuthFail isolates bad-vps-04 without affecting jp-tokyo-01
	srv.ForceAuthFail("bad-vps-04", true)
	if _, err := mgr.OpenOrAttachPTY(ctx, "bad-vps-04", 80, 24); !errors.Is(err, ssh.ErrAuthFailed) {
		t.Fatalf("expected ErrAuthFailed on bad-vps-04, got %v", err)
	}
	if err := mgr.CloseSession(s2.SessionID); err != nil {
		t.Fatalf("CloseSession: %v", err)
	}
	if mgr.ActiveSSHSessions() != 1 {
		t.Fatalf("expected 1 active session left, got %d", mgr.ActiveSSHSessions())
	}
}

func TestSFTPBakRollbackTraversalBinaryLargeAndDropCleanup(t *testing.T) {
	ctx := context.Background()
	srv, st, _, mgr := setupSSHTestEnv(t)

	// 1. Path traversal & backslash rejected
	for _, bad := range []string{"../../../../etc/shadow", `..\..\win.ini`, "relative/path", "/etc/\x00bad"} {
		if _, err := ssh.CleanRemotePath(bad); !errors.Is(err, ssh.ErrInvalidPath) {
			t.Fatalf("expected ErrInvalidPath for %q, got %v", bad, err)
		}
	}

	// 2. ListDir & ReadTextPreview (text vs binary)
	entries, err := mgr.ListDir(ctx, "jp-tokyo-01", "/etc/sing-box")
	if err != nil || len(entries) < 2 {
		t.Fatalf("ListDir failed: len=%d err=%v", len(entries), err)
	}
	binPrev, err := mgr.ReadTextPreview(ctx, "jp-tokyo-01", "/etc/sing-box/ruleset-cn.srs", 0)
	if err != nil || !binPrev.IsBinary {
		t.Fatalf("expected IsBinary=true for .srs, got %+v err=%v", binPrev, err)
	}

	// 3. SaveTextFile with .bak backup creates exact V1 .bak
	origPrev, err := mgr.ReadTextPreview(ctx, "jp-tokyo-01", "/etc/sing-box/config.json", 0)
	if err != nil || origPrev.IsBinary {
		t.Fatalf("ReadTextPreview config.json: %+v %v", origPrev, err)
	}
	updated := strings.ReplaceAll(origPrev.Content, `"info"`, `"debug"`)
	res, err := mgr.SaveTextFile(ctx, "jp-tokyo-01", "/etc/sing-box/config.json", updated, true)
	if err != nil || res.BackupPath != "/etc/sing-box/config.json.bak" {
		t.Fatalf("SaveTextFile failed: %+v err=%v", res, err)
	}
	bakBytes, _ := os.ReadFile(filepath.Join(srv.FSRoot("jp-tokyo-01"), "etc", "sing-box", "config.json.bak"))
	if string(bakBytes) != origPrev.Content {
		t.Fatalf(".bak content mismatch: got %q want %q", string(bakBytes), origPrev.Content)
	}
	mutated, _ := st.HasHostMutated(ctx, "jp-tokyo-01")
	if !mutated {
		t.Fatalf("expected host marked mutated after SFTP save")
	}

	// 4. Permission denied on /readonly/locked.conf leaves ZERO .bak
	if _, err := mgr.SaveTextFile(ctx, "jp-tokyo-01", "/readonly/locked.conf", "hacked", true); !errors.Is(err, os.ErrPermission) {
		t.Fatalf("expected os.ErrPermission on /readonly/locked.conf, got %v", err)
	}
	if _, err := os.Stat(filepath.Join(srv.FSRoot("jp-tokyo-01"), "readonly", "locked.conf.bak")); !os.IsNotExist(err) {
		t.Fatalf("corrupt .bak left in /readonly/!")
	}

	// 5. 0-byte & 5MB Upload + DownloadToFile SHA-256 verification
	if err := mgr.UploadBytes(ctx, "jp-tokyo-01", "/tmp/empty.txt", nil); err != nil {
		t.Fatalf("0-byte upload failed: %v", err)
	}
	bigBlob := bytes.Repeat([]byte("ROUTEHELM-5MB-DATA-"), 270000) // ~5.1MB
	sumWant := sha256.Sum256(bigBlob)
	if err := mgr.UploadBytes(ctx, "jp-tokyo-01", "/tmp/blob.bin", bigBlob); err != nil {
		t.Fatalf("5MB upload failed: %v", err)
	}
	dest := filepath.Join(t.TempDir(), "downloaded.bin")
	if err := mgr.DownloadToFile(ctx, "jp-tokyo-01", "/tmp/blob.bin", dest, nil); err != nil {
		t.Fatalf("DownloadToFile failed: %v", err)
	}
	gotBlob, _ := os.ReadFile(dest)
	if sha256.Sum256(gotBlob) != sumWant {
		t.Fatalf("downloaded SHA-256 mismatch")
	}

	// 6. Canceled download cleans up .part file
	dropDest := filepath.Join(t.TempDir(), "aborted.bin")
	cctx, cancel := context.WithCancel(ctx)
	cancel()
	_ = mgr.DownloadToFile(cctx, "jp-tokyo-01", "/tmp/blob.bin", dropDest, nil)
	if _, err := os.Stat(dropDest + ".part"); !os.IsNotExist(err) {
		t.Fatalf(".part file was not cleaned up on canceled download")
	}

	// 7. Active mid-transfer stream drop cleans up .part file after bytes were written
	midDest := filepath.Join(t.TempDir(), "mid-drop.bin")
	midCtx, midCancel := context.WithCancel(ctx)
	sawPartOnDisk := false
	err = mgr.DownloadToFile(midCtx, "jp-tokyo-01", "/tmp/blob.bin", midDest, func(done, _ int64) {
		if done > 0 && !sawPartOnDisk {
			if _, serr := os.Stat(midDest + ".part"); serr == nil {
				sawPartOnDisk = true
			}
			midCancel()
		}
	})
	if err == nil {
		t.Fatalf("expected mid-transfer cancel to return error")
	}
	if !sawPartOnDisk {
		t.Fatalf("expected .part file to exist mid-transfer before cancel")
	}
	if _, err := os.Stat(midDest + ".part"); !os.IsNotExist(err) {
		t.Fatalf(".part file was not cleaned up after mid-transfer abort")
	}
	if _, err := os.Stat(midDest); !os.IsNotExist(err) {
		t.Fatalf("final dest file should not exist after mid-transfer abort")
	}
}

func TestConcurrentOpenOrAttachPTYDeduplicatesSession(t *testing.T) {
	ctx := context.Background()
	_, _, _, mgr := setupSSHTestEnv(t)

	var wg sync.WaitGroup
	snaps := make([]ssh.SessionSnapshot, 4)
	errs := make([]error, 4)
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			snaps[idx], errs[idx] = mgr.OpenOrAttachPTY(ctx, "jp-tokyo-01", 100, 30)
		}(i)
	}
	wg.Wait()

	for i, err := range errs {
		if err != nil {
			t.Fatalf("goroutine %d OpenOrAttachPTY failed: %v", i, err)
		}
	}
	wantID := snaps[0].SessionID
	for i, s := range snaps {
		if s.SessionID != wantID {
			t.Fatalf("expected single deduplicated session ID %s, goroutine %d got %s", wantID, i, s.SessionID)
		}
	}
	if got := mgr.ActiveSSHSessions(); got != 1 {
		t.Fatalf("expected exactly 1 active SSH session after concurrent attach, got %d", got)
	}
}

func TestSubscribeSessionConcurrentOutputUnsubscribeAndCloseNoRace(t *testing.T) {
	ctx := context.Background()
	_, _, _, mgr := setupSSHTestEnv(t)

	snap, err := mgr.OpenOrAttachPTY(ctx, "jp-tokyo-01", 100, 30)
	if err != nil {
		t.Fatalf("OpenOrAttachPTY: %v", err)
	}

	var wg sync.WaitGroup
	// Continuous PTY output stream
	wg.Add(1)
	go func() {
		defer wg.Done()
		for i := 0; i < 20; i++ {
			_ = mgr.SendInput(snap.SessionID, "uname -r\n")
			time.Sleep(5 * time.Millisecond)
		}
	}()

	// Concurrent subscribe + unsubscribe churn while output is actively streaming
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 5; j++ {
				ch, unsub, serr := mgr.SubscribeSession(snap.SessionID)
				if serr != nil {
					return
				}
				select {
				case <-ch:
				case <-time.After(10 * time.Millisecond):
				}
				unsub()
				unsub() // idempotent double-unsub must not panic
			}
		}()
	}

	// Keep one subscriber until CloseSession closes the channel via markDisconnected
	tailCh, tailUnsub, err := mgr.SubscribeSession(snap.SessionID)
	if err != nil {
		t.Fatalf("SubscribeSession tail: %v", err)
	}
	defer tailUnsub()

	wg.Wait()
	if err := mgr.CloseSession(snap.SessionID); err != nil {
		t.Fatalf("CloseSession: %v", err)
	}

	closed := false
	deadline := time.After(2 * time.Second)
	for !closed {
		select {
		case _, ok := <-tailCh:
			if !ok {
				closed = true
			}
		case <-deadline:
			t.Fatalf("timed out waiting for tail subscriber channel close after CloseSession")
		}
	}
}

func TestPTYResizeAndInputClosedSessionAndInvalidDims(t *testing.T) {
	ctx := context.Background()
	srv, _, _, mgr := setupSSHTestEnv(t)

	snap, err := mgr.OpenOrAttachPTY(ctx, "jp-tokyo-01", 100, 30)
	if err != nil {
		t.Fatalf("OpenOrAttachPTY: %v", err)
	}

	// Non-positive dimensions must wrap ssh.ErrInvalidInput
	if err := mgr.ResizePTY(snap.SessionID, 0, 24); !errors.Is(err, ssh.ErrInvalidInput) {
		t.Fatalf("expected ErrInvalidInput for cols=0, got %v", err)
	}
	if err := mgr.ResizePTY(snap.SessionID, 80, -1); !errors.Is(err, ssh.ErrInvalidInput) {
		t.Fatalf("expected ErrInvalidInput for rows=-1, got %v", err)
	}

	// Drop underlying SSH connection and immediately invoke ResizePTY & SendInput
	srv.DropActiveConnections("jp-tokyo-01")
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		rerr := mgr.ResizePTY(snap.SessionID, 90, 28)
		serr := mgr.SendInput(snap.SessionID, "echo dropped\n")
		if rerr != nil {
			if !errors.Is(rerr, ssh.ErrSessionNotFound) {
				t.Fatalf("ResizePTY after drop returned unwrapped error (expected ErrSessionNotFound): %v", rerr)
			}
			if serr != nil && !errors.Is(serr, ssh.ErrSessionNotFound) {
				t.Fatalf("SendInput after drop returned unwrapped error (expected ErrSessionNotFound): %v", serr)
			}
			return
		}
		time.Sleep(15 * time.Millisecond)
	}
	t.Fatalf("expected ResizePTY to eventually observe closed session after DropActiveConnections")
}

func TestPTYConcurrentDropZeroSleepNoUnwrappedError(t *testing.T) {
	ctx := context.Background()
	srv, _, _, mgr := setupSSHTestEnv(t)

	for round := 0; round < 3; round++ {
		snap, err := mgr.OpenOrAttachPTY(ctx, "jp-tokyo-01", 100, 30)
		if err != nil {
			t.Fatalf("round %d OpenOrAttachPTY: %v", round, err)
		}

		var wg sync.WaitGroup
		errCh := make(chan error, 128)
		for g := 0; g < 6; g++ {
			wg.Add(1)
			go func(gid int) {
				defer wg.Done()
				for i := 0; i < 12; i++ {
					if gid%2 == 0 {
						if rerr := mgr.ResizePTY(snap.SessionID, 80+i, 24+gid); rerr != nil {
							errCh <- rerr
						}
					} else {
						if serr := mgr.SendInput(snap.SessionID, "echo race\n"); serr != nil {
							errCh <- serr
						}
					}
					time.Sleep(time.Millisecond)
				}
			}(g)
		}

		time.Sleep(5 * time.Millisecond)
		srv.DropActiveConnections("jp-tokyo-01")
		wg.Wait()
		close(errCh)

		for gotErr := range errCh {
			if !errors.Is(gotErr, ssh.ErrSessionNotFound) {
				t.Fatalf("round %d: concurrent ResizePTY/SendInput returned non-ErrSessionNotFound error: %v", round, gotErr)
			}
		}
	}

	// Clean recovery after drops
	recovered, err := mgr.OpenOrAttachPTY(ctx, "jp-tokyo-01", 100, 30)
	if err != nil {
		t.Fatalf("recovery OpenOrAttachPTY failed: %v", err)
	}
	if recovered.SessionID == "" {
		t.Fatalf("expected non-empty recovered sessionId")
	}
}

type slowChunkReader struct {
	remaining int
	delay     time.Duration
}

func (r *slowChunkReader) Read(p []byte) (int, error) {
	if r.remaining <= 0 {
		return 0, io.EOF
	}
	if r.delay > 0 {
		time.Sleep(r.delay)
	}
	n := len(p)
	if n > 16*1024 {
		n = 16 * 1024
	}
	if n > r.remaining {
		n = r.remaining
	}
	for i := 0; i < n; i++ {
		p[i] = 'Z'
	}
	r.remaining -= n
	return n, nil
}

func TestSFTPDropMidOperationEvictsClientAndRecovers(t *testing.T) {
	ctx := context.Background()
	srv, _, _, mgr := setupSSHTestEnv(t)

	// Seed a 1MB file for DownloadBytes race testing
	seedPayload := bytes.Repeat([]byte("A"), 1024*1024)
	if err := mgr.UploadBytes(ctx, "jp-tokyo-01", "/tmp/sftp-drop-seed.bin", seedPayload); err != nil {
		t.Fatalf("seed UploadBytes: %v", err)
	}

	var wg sync.WaitGroup
	errCh := make(chan error, 64)

	for g := 0; g < 4; g++ {
		wg.Add(1)
		go func(gid int) {
			defer wg.Done()
			for i := 0; i < 4; i++ {
				switch (gid + i) % 3 {
				case 0:
					r := &slowChunkReader{remaining: 512 * 1024, delay: 2 * time.Millisecond}
					if uerr := mgr.Upload(ctx, "jp-tokyo-01", "/tmp/sftp-drop-up.bin", r, 512*1024, nil); uerr != nil {
						errCh <- uerr
					}
				case 1:
					if _, derr := mgr.DownloadBytes(ctx, "jp-tokyo-01", "/tmp/sftp-drop-seed.bin"); derr != nil {
						errCh <- derr
					}
				default:
					if _, lerr := mgr.ListDir(ctx, "jp-tokyo-01", "/tmp"); lerr != nil {
						errCh <- lerr
					}
				}
			}
		}(g)
	}

	time.Sleep(15 * time.Millisecond)
	srv.DropActiveConnections("jp-tokyo-01")
	time.Sleep(15 * time.Millisecond)
	srv.DropActiveConnections("jp-tokyo-01")

	wg.Wait()
	close(errCh)

	for gotErr := range errCh {
		if !errors.Is(gotErr, ssh.ErrConnectionLost) &&
			!errors.Is(gotErr, context.Canceled) &&
			!errors.Is(gotErr, os.ErrNotExist) {
			t.Fatalf("SFTP drop returned unexpected unwrapped error: %v", gotErr)
		}
	}

	if active := mgr.ActiveSFTPTransfers(); active != 0 {
		t.Fatalf("expected ActiveSFTPTransfers() == 0 after drops, got %d", active)
	}

	// Subsequent SFTP operations must re-dial cleanly and succeed
	entries, err := mgr.ListDir(ctx, "jp-tokyo-01", "/tmp")
	if err != nil {
		t.Fatalf("recovery ListDir failed: %v", err)
	}
	if len(entries) == 0 {
		t.Fatalf("expected non-empty /tmp entries on recovery")
	}
	gotSeed, err := mgr.DownloadBytes(ctx, "jp-tokyo-01", "/tmp/sftp-drop-seed.bin")
	if err != nil || !bytes.Equal(gotSeed, seedPayload) {
		t.Fatalf("recovery DownloadBytes mismatch: err=%v len=%d", err, len(gotSeed))
	}
}

func startMockDropSSHServer(t *testing.T, dropMode *atomic.Value) (port int, closeFn func()) {
	t.Helper()
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("GenerateKey: %v", err)
	}
	signer, err := gossh.NewSignerFromKey(priv)
	if err != nil {
		t.Fatalf("NewSignerFromKey: %v", err)
	}
	srvCfg := &gossh.ServerConfig{
		PasswordCallback: func(_ gossh.ConnMetadata, pass []byte) (*gossh.Permissions, error) {
			if string(pass) == "drop-test-pass" {
				return nil, nil
			}
			return nil, errors.New("bad pass")
		},
	}
	srvCfg.AddHostKey(signer)

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("Listen: %v", err)
	}
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		for {
			rawConn, err := ln.Accept()
			if err != nil {
				return
			}
			wg.Add(1)
			go func(nc net.Conn) {
				defer wg.Done()
				defer nc.Close()
				sc, chans, reqs, err := gossh.NewServerConn(nc, srvCfg)
				if err != nil {
					return
				}
				defer sc.Close()
				go gossh.DiscardRequests(reqs)
				for newCh := range chans {
					if newCh.ChannelType() != "session" {
						_ = newCh.Reject(gossh.UnknownChannelType, "unsupported")
						continue
					}
					ch, chReqs, err := newCh.Accept()
					if err != nil {
						continue
					}
					go func(channel gossh.Channel, reqCh <-chan *gossh.Request) {
						defer channel.Close()
						for req := range reqCh {
							mode, _ := dropMode.Load().(string)
							if mode == req.Type {
								if tc, ok := nc.(*net.TCPConn); ok {
									_ = tc.SetLinger(0)
								}
								_ = nc.Close()
								return
							}
							if mode == "exec-wait" && req.Type == "exec" {
								if req.WantReply {
									_ = req.Reply(true, nil)
								}
								if tc, ok := nc.(*net.TCPConn); ok {
									_ = tc.SetLinger(0)
								}
								_ = nc.Close()
								return
							}
							if req.WantReply {
								_ = req.Reply(true, nil)
							}
							if req.Type == "exec" {
								_, _ = io.WriteString(channel, "ok\n")
								_, _ = channel.SendRequest("exit-status", false, gossh.Marshal(struct{ Status uint32 }{0}))
								return
							}
							if req.Type == "shell" {
								_, _ = io.WriteString(channel, "shell-ready\n")
							}
						}
					}(ch, chReqs)
				}
			}(rawConn)
		}
	}()
	_, portStr, _ := net.SplitHostPort(ln.Addr().String())
	p, _ := strconv.Atoi(portStr)
	return p, func() {
		_ = ln.Close()
		wg.Wait()
	}
}

func TestOpenOrAttachPTY_AndExec_MidHandshakeDropEvictsAndReturnsConnectionLost(t *testing.T) {
	ctx := context.Background()
	var dropMode atomic.Value
	dropMode.Store("")
	port, closeSrv := startMockDropSSHServer(t, &dropMode)
	defer closeSrv()

	dir := t.TempDir()
	st, err := store.Open(filepath.Join(dir, "routehelm.db"))
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	defer st.Close()
	v, err := vault.OpenWithKey(st.DB(), []byte("0123456789abcdef0123456789abcdef"))
	if err != nil {
		t.Fatalf("OpenWithKey: %v", err)
	}
	cfgMgr, err := config.NewManager(filepath.Join(dir, "settings.json"))
	if err != nil {
		t.Fatalf("config.NewManager: %v", err)
	}
	pwMeta, err := v.Store(ctx, vault.ScopeSSH, "Drop PW", vault.KindSSHPassword, vault.SecretPayload{
		Secret:   "drop-test-pass",
		Username: "root",
	})
	if err != nil {
		t.Fatalf("Store: %v", err)
	}
	if err := st.UpsertHost(ctx, store.HostRecord{
		ID:       "drop-host",
		Name:     "Drop-Host",
		Host:     "127.0.0.1",
		Port:     port,
		Username: "root",
		CredRef:  pwMeta.Ref,
	}); err != nil {
		t.Fatalf("UpsertHost: %v", err)
	}

	mgr := ssh.NewManager(st, v, cfgMgr, nil, nil)
	defer mgr.CloseAll()

	// 1. Drop on pty-req -> returns ErrConnectionLost and evicts stale client so clean retry succeeds
	dropMode.Store("pty-req")
	if _, err := mgr.OpenOrAttachPTY(ctx, "drop-host", 80, 24); !errors.Is(err, ssh.ErrConnectionLost) {
		t.Fatalf("expected ErrConnectionLost on pty-req drop, got %v", err)
	}
	dropMode.Store("")
	snap, err := mgr.OpenOrAttachPTY(ctx, "drop-host", 80, 24)
	if err != nil || snap.SessionID == "" {
		t.Fatalf("expected clean PTY recovery after pty-req drop, got err=%v snap=%+v", err, snap)
	}
	_ = mgr.CloseSession(snap.SessionID)

	// 2. Drop on shell -> returns ErrConnectionLost and evicts
	dropMode.Store("shell")
	if _, err := mgr.OpenOrAttachPTY(ctx, "drop-host", 80, 24); !errors.Is(err, ssh.ErrConnectionLost) {
		t.Fatalf("expected ErrConnectionLost on shell drop, got %v", err)
	}
	dropMode.Store("")

	// 3. Exec drop on Start ("exec") and Wait ("exec-wait") -> returns ErrConnectionLost and recovers
	dropMode.Store("exec")
	if _, err := mgr.ExecCommand(ctx, "drop-host", "echo hi", ssh.ExecOptions{}); !errors.Is(err, ssh.ErrConnectionLost) {
		t.Fatalf("expected ErrConnectionLost on exec Start drop, got %v", err)
	}
	dropMode.Store("exec-wait")
	if _, err := mgr.ExecCommand(ctx, "drop-host", "echo hi", ssh.ExecOptions{}); !errors.Is(err, ssh.ErrConnectionLost) {
		t.Fatalf("expected ErrConnectionLost on exec Wait drop, got %v", err)
	}
	dropMode.Store("")
	res, err := mgr.ExecCommand(ctx, "drop-host", "echo hi", ssh.ExecOptions{})
	if err != nil || !strings.Contains(res.Stdout, "ok") {
		t.Fatalf("expected clean exec recovery after drops, got err=%v res=%+v", err, res)
	}
}
