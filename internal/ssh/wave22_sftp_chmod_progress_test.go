package ssh

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"routehelm/internal/config"
	"routehelm/internal/store"
	"routehelm/internal/testfixtures/sshserver"
	"routehelm/internal/vault"
)

func TestSFTPChmodAndChunkedProgress(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()

	srv, err := sshserver.NewServer(filepath.Join(tmp, "ssh-fixtures"))
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}
	defer srv.Close()

	st, err := store.Open(filepath.Join(tmp, "test.db"))
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	defer st.Close()

	v, err := vault.Open(st.DB(), filepath.Join(tmp, "vault.key"))
	if err != nil {
		t.Fatalf("vault.Open: %v", err)
	}
	cfgMgr, err := config.NewManager(filepath.Join(tmp, "settings.json"))
	if err != nil {
		t.Fatalf("config.NewManager: %v", err)
	}

	var evMu sync.Mutex
	var progressEvents []SFTPProgress
	emitFn := func(event string, data any) {
		if event == "sftp:progress" {
			if p, ok := data.(SFTPProgress); ok {
				evMu.Lock()
				progressEvents = append(progressEvents, p)
				evMu.Unlock()
			}
		}
	}

	mgr := NewManager(st, v, cfgMgr, emitFn, nil)
	defer mgr.CloseAll()

	prof := sshserver.DefaultProfiles()[0]
	port := srv.Port(prof.HostID)
	credMeta, err := v.Store(ctx, vault.ScopeSSH, "chmod-host", vault.KindSSHPassword, vault.SecretPayload{
		Secret:   prof.Password,
		Username: prof.Username,
	})
	if err != nil {
		t.Fatalf("vault.Store: %v", err)
	}
	if err := st.UpsertHost(ctx, store.HostRecord{
		ID: prof.HostID, Name: "ChmodHost", Host: "127.0.0.1", Port: port,
		Username: prof.Username, CredRef: credMeta.Ref, Status: "online",
	}); err != nil {
		t.Fatalf("UpsertHost: %v", err)
	}

	// 1. Upload ~160 KiB file and verify chunked upload progress events
	payload := bytes.Repeat([]byte("ROUTEHELM-SFTP-CHUNK-DATA-0123456789\n"), 4500) // ~166 KiB
	remotePath := "/tmp/wave22-chunk-test.bin"
	if err := mgr.UploadBytes(ctx, prof.HostID, remotePath, payload); err != nil {
		t.Fatalf("UploadBytes: %v", err)
	}

	evMu.Lock()
	var upEvents []SFTPProgress
	for _, ev := range progressEvents {
		if ev.Direction == "upload" && ev.RemotePath == remotePath {
			upEvents = append(upEvents, ev)
		}
	}
	evMu.Unlock()
	if len(upEvents) == 0 {
		t.Fatalf("expected upload sftp:progress events, got 0")
	}
	lastUp := upEvents[len(upEvents)-1]
	if !lastUp.Done || lastUp.Percent != 100 || lastUp.BytesSent != int64(len(payload)) || lastUp.TotalBytes != int64(len(payload)) || lastUp.TransferID == "" || lastUp.FileName != "wave22-chunk-test.bin" {
		t.Fatalf("unexpected final upload progress event: %+v", lastUp)
	}

	// 2. DownloadBytes and verify chunked download progress events
	gotBytes, err := mgr.DownloadBytes(ctx, prof.HostID, remotePath)
	if err != nil {
		t.Fatalf("DownloadBytes: %v", err)
	}
	if !bytes.Equal(gotBytes, payload) {
		t.Fatalf("downloaded bytes mismatch: got %d, want %d", len(gotBytes), len(payload))
	}
	evMu.Lock()
	var dlEvents []SFTPProgress
	for _, ev := range progressEvents {
		if ev.Direction == "download" && ev.RemotePath == remotePath {
			dlEvents = append(dlEvents, ev)
		}
	}
	evMu.Unlock()
	if len(dlEvents) == 0 {
		t.Fatalf("expected download sftp:progress events, got 0")
	}
	lastDl := dlEvents[len(dlEvents)-1]
	if !lastDl.Done || lastDl.Percent != 100 || lastDl.BytesSent != int64(len(payload)) || lastDl.TotalBytes != int64(len(payload)) || lastDl.TransferID == "" {
		t.Fatalf("unexpected final download progress event: %+v", lastDl)
	}

	// 3. SFTP Chmod valid 4-digit ("0755") and 3-digit ("600") modes
	entry755, err := mgr.Chmod(ctx, prof.HostID, remotePath, "0755")
	if err != nil {
		t.Fatalf("Chmod 0755: %v", err)
	}
	if entry755.Mode != "0755" || entry755.Path != remotePath {
		t.Fatalf("expected mode 0755 after chmod, got %+v", entry755)
	}
	stat755, err := mgr.Stat(ctx, prof.HostID, remotePath)
	if err != nil || stat755.Mode != "0755" {
		t.Fatalf("Stat after chmod 0755 failed: entry=%+v err=%v", stat755, err)
	}

	entry600, err := mgr.Chmod(ctx, prof.HostID, remotePath, "600")
	if err != nil {
		t.Fatalf("Chmod 600: %v", err)
	}
	if entry600.Mode != "0600" {
		t.Fatalf("expected mode 0600 after chmod, got %+v", entry600)
	}

	// 4. Security negative tests: SUID/SGID/sticky, invalid octal, root '/', traversal '..'
	for _, badMode := range []string{"4755", "2755", "1777", "07777", "0888", "rwx", "", "-0644"} {
		if _, err := mgr.Chmod(ctx, prof.HostID, remotePath, badMode); !errors.Is(err, ErrInvalidInput) {
			t.Fatalf("expected ErrInvalidInput for bad mode %q, got %v", badMode, err)
		}
	}
	for _, badPath := range []string{"/", "/tmp/../etc/passwd", "relative/path", ""} {
		if _, err := mgr.Chmod(ctx, prof.HostID, badPath, "0644"); !errors.Is(err, ErrInvalidPath) {
			t.Fatalf("expected ErrInvalidPath for bad path %q, got %v", badPath, err)
		}
	}

	// Read-only path denied by remote SFTP server
	if _, err := mgr.Chmod(ctx, prof.HostID, "/readonly/locked.conf", "0644"); !errors.Is(err, os.ErrPermission) {
		t.Fatalf("expected os.ErrPermission on /readonly path, got %v", err)
	}

	// 5. UploadSecretBytesMode & UploadBytes automatically create missing nested parent dirs (e.g. /tmp/rh-run-.../01-inspect/run.sh)
	nestedScript := "/tmp/rh-run-nested-test/01-inspect/run.sh"
	scriptBody := []byte("#!/usr/bin/env sh\necho ok\n")
	if err := mgr.UploadSecretBytesMode(ctx, prof.HostID, nestedScript, scriptBody, 0o700); err != nil {
		t.Fatalf("UploadSecretBytesMode nested path failed: %v", err)
	}
	readBack, err := mgr.ReadBytes(ctx, prof.HostID, nestedScript, 1024)
	if err != nil || !bytes.Equal(readBack, scriptBody) {
		t.Fatalf("ReadBytes nested script mismatch: err=%v body=%q", err, string(readBack))
	}
	nestedBundle := "/tmp/rh-run-nested-test/03-deploy/bundle.tar.gz"
	if err := mgr.UploadBytes(ctx, prof.HostID, nestedBundle, []byte("tar-bytes")); err != nil {
		t.Fatalf("UploadBytes nested path failed: %v", err)
	}
}
