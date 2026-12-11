package ssh

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"

	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/pkg/sftp"
	gossh "golang.org/x/crypto/ssh"
	"routehelm/internal/lazyre"
)

const DefaultTextPreviewMaxBytes int64 = 512 * 1024

type RemoteFileEntry struct {
	Name    string `json:"name"`
	Path    string `json:"path"`
	IsDir   bool   `json:"isDir"`
	Size    int64  `json:"size"`
	Mode    string `json:"mode"`
	ModTime string `json:"modTime"`
}

type TextPreview struct {
	Path     string `json:"path"`
	Size     int64  `json:"size"`
	Content  string `json:"content"`
	IsBinary bool   `json:"isBinary"`
	TooLarge bool   `json:"tooLarge"`
}

type SaveFileResult struct {
	Path       string `json:"path"`
	BackupPath string `json:"backupPath,omitempty"`
	Bytes      int64  `json:"bytes"`
}

type SFTPProgress struct {
	TransferID string `json:"transferId"`
	HostID     string `json:"hostId"`
	Direction  string `json:"direction"` // upload | download
	RemotePath string `json:"remotePath"`
	FileName   string `json:"fileName"`
	BytesSent  int64  `json:"bytesSent"`
	TotalBytes int64  `json:"totalBytes"`
	Percent    int    `json:"percent"`
	Done       bool   `json:"done"`
	Error      string `json:"error,omitempty"`
}

var (
	sftpTransferSeq atomic.Uint64
	reChmodOctal    = lazyre.Regexp{Pattern: `^0?[0-7]{3}$`}
)

func nextSFTPTransferID(direction string) string {
	seq := sftpTransferSeq.Add(1)
	return fmt.Sprintf("sftp-%s-%d-%d", direction, time.Now().UnixMilli(), seq)
}

func sftpProgressPercent(sent, total int64, done bool) int {
	if done {
		return 100
	}
	if total <= 0 {
		return 0
	}
	pct := int((sent * 100) / total)
	if pct < 0 {
		return 0
	}
	if pct > 100 {
		return 100
	}
	return pct
}

// ValidateChmodMode strictly validates a 3-digit (optional leading '0') POSIX permission string
// matching ^0?[0-7]{3}$, forbidding SUID/SGID/sticky special bits (4xxx/2xxx/1xxx).
func ValidateChmodMode(modeOctal string) (fs.FileMode, string, error) {
	clean := strings.TrimSpace(modeOctal)
	if !reChmodOctal.MatchString(clean) {
		return 0, "", fmt.Errorf("%w: modeOctal %q must match ^0?[0-7]{3}$ (special bits SUID/SGID/sticky are forbidden)", ErrInvalidInput, modeOctal)
	}
	parsed, err := strconv.ParseUint(clean, 8, 32)
	if err != nil {
		return 0, "", fmt.Errorf("%w: invalid octal mode %q", ErrInvalidInput, modeOctal)
	}
	perm := fs.FileMode(parsed & 0o777)
	return perm, fmt.Sprintf("%04o", perm), nil
}

// CleanRemotePath strictly validates and normalizes a POSIX remote path,
// rejecting NUL bytes, Windows backslashes, and ".." traversal segments.
func CleanRemotePath(p string) (string, error) {
	if strings.TrimSpace(p) == "" {
		return "", fmt.Errorf("%w: empty path", ErrInvalidPath)
	}
	if strings.ContainsRune(p, 0) || strings.Contains(p, "\\") {
		return "", fmt.Errorf("%w: illegal backslash or NUL byte in %q", ErrInvalidPath, p)
	}
	if !strings.HasPrefix(p, "/") {
		return "", fmt.Errorf("%w: remote path must be absolute POSIX (%q)", ErrInvalidPath, p)
	}
	for _, seg := range strings.Split(p, "/") {
		if seg == ".." {
			return "", fmt.Errorf("%w: path traversal segment '..' rejected in %q", ErrInvalidPath, p)
		}
	}
	cleaned := path.Clean(p)
	if !strings.HasPrefix(cleaned, "/") {
		return "", fmt.Errorf("%w: cleaned path not absolute (%q)", ErrInvalidPath, cleaned)
	}
	return cleaned, nil
}

func noopReleaseOp() {}

func (m *Manager) openSFTP(ctx context.Context, hostID string) (*sftp.Client, *gossh.Client, func(), error) {
	client, _, err := m.GetOrDialClient(ctx, hostID)
	if err != nil {
		return nil, nil, noopReleaseOp, err
	}
	releaseOp := m.acquirePooledOp(hostID, client)
	sc, err := m.getOrOpenPooledSFTP(hostID, client)
	if err != nil {
		releaseOp()
		m.evictStaleClient(hostID, client, "stale sftp client")
		client, _, err = m.GetOrDialClient(ctx, hostID)
		if err != nil {
			return nil, nil, noopReleaseOp, err
		}
		releaseOp = m.acquirePooledOp(hostID, client)
		sc, err = m.getOrOpenPooledSFTP(hostID, client)
		if err != nil {
			releaseOp()
			return nil, nil, noopReleaseOp, m.wrapSFTPError(hostID, client, "open sftp subsystem", "", err)
		}
	}
	return sc, client, releaseOp, nil
}

func (m *Manager) ActiveSFTPTransfers() int {
	return int(m.activeTransfers.Load())
}

func (m *Manager) ListDir(ctx context.Context, hostID, remoteDir string) ([]RemoteFileEntry, error) {
	clean, err := CleanRemotePath(remoteDir)
	if err != nil {
		return nil, err
	}
	sc, client, releaseOp, err := m.openSFTP(ctx, hostID)
	defer releaseOp()
	if err != nil {
		return nil, err
	}

	infos, err := sc.ReadDir(clean)
	if err != nil {
		return nil, m.wrapSFTPError(hostID, client, "sftp readdir", clean, err)
	}

	out := make([]RemoteFileEntry, 0, len(infos))
	for _, info := range infos {
		if info.Name() == "." || info.Name() == ".." {
			continue
		}
		entryPath := path.Join(clean, info.Name())
		out = append(out, RemoteFileEntry{
			Name:    info.Name(),
			Path:    entryPath,
			IsDir:   info.IsDir(),
			Size:    info.Size(),
			Mode:    fmt.Sprintf("%04o", info.Mode().Perm()),
			ModTime: info.ModTime().UTC().Format(time.RFC3339),
		})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].IsDir != out[j].IsDir {
			return out[i].IsDir
		}
		return strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name)
	})
	return out, nil
}

func (m *Manager) Stat(ctx context.Context, hostID, remotePath string) (RemoteFileEntry, error) {
	clean, err := CleanRemotePath(remotePath)
	if err != nil {
		return RemoteFileEntry{}, err
	}
	sc, client, releaseOp, err := m.openSFTP(ctx, hostID)
	defer releaseOp()
	if err != nil {
		return RemoteFileEntry{}, err
	}

	info, err := sc.Stat(clean)
	if err != nil {
		return RemoteFileEntry{}, m.wrapSFTPError(hostID, client, "sftp stat", clean, err)
	}
	return RemoteFileEntry{
		Name:    info.Name(),
		Path:    clean,
		IsDir:   info.IsDir(),
		Size:    info.Size(),
		Mode:    fmt.Sprintf("%04o", info.Mode().Perm()),
		ModTime: info.ModTime().UTC().Format(time.RFC3339),
	}, nil
}

func (m *Manager) ReadTextPreview(ctx context.Context, hostID, remotePath string, maxBytes int64) (TextPreview, error) {
	if maxBytes <= 0 {
		maxBytes = DefaultTextPreviewMaxBytes
	}
	clean, err := CleanRemotePath(remotePath)
	if err != nil {
		return TextPreview{}, err
	}
	sc, client, releaseOp, err := m.openSFTP(ctx, hostID)
	defer releaseOp()
	if err != nil {
		return TextPreview{}, err
	}

	info, err := sc.Stat(clean)
	if err != nil {
		return TextPreview{}, m.wrapSFTPError(hostID, client, "sftp stat", clean, err)
	}
	if info.IsDir() {
		return TextPreview{}, fmt.Errorf("%w: %s is a directory", ErrInvalidPath, clean)
	}
	if info.Size() > maxBytes {
		return TextPreview{
			Path:     clean,
			Size:     info.Size(),
			TooLarge: true,
		}, nil
	}

	f, err := sc.Open(clean)
	if err != nil {
		return TextPreview{}, m.wrapSFTPError(hostID, client, "sftp open", clean, err)
	}
	defer f.Close()

	data, err := io.ReadAll(io.LimitReader(f, maxBytes+1))
	if err != nil {
		return TextPreview{}, m.wrapSFTPError(hostID, client, "sftp read", clean, err)
	}
	if int64(len(data)) > maxBytes {
		return TextPreview{
			Path:     clean,
			Size:     int64(len(data)),
			TooLarge: true,
		}, nil
	}
	if bytes.IndexByte(data, 0) >= 0 || !utf8.Valid(data) {
		return TextPreview{
			Path:     clean,
			Size:     int64(len(data)),
			IsBinary: true,
		}, nil
	}
	return TextPreview{
		Path:    clean,
		Size:    int64(len(data)),
		Content: string(data),
	}, nil
}

func (m *Manager) SaveTextFile(ctx context.Context, hostID, remotePath, content string, createBackup bool) (SaveFileResult, error) {
	clean, err := CleanRemotePath(remotePath)
	if err != nil {
		return SaveFileResult{}, err
	}
	m.activeTransfers.Add(1)
	defer m.activeTransfers.Add(-1)

	sc, client, releaseOp, err := m.openSFTP(ctx, hostID)
	defer releaseOp()
	if err != nil {
		return SaveFileResult{}, err
	}

	var (
		backupPath    string
		createdNewBak bool
	)
	if createBackup {
		const maxBackupBytes int64 = 16 << 20 // 16 MiB cap on text backup copy
		if origInfo, statErr := sc.Stat(clean); statErr == nil && !origInfo.IsDir() {
			if origInfo.Size() > maxBackupBytes {
				return SaveFileResult{}, fmt.Errorf("%w: remote file %s (%d bytes) exceeds backup limit (%d bytes)", ErrInvalidInput, clean, origInfo.Size(), maxBackupBytes)
			}
			origFile, err := sc.Open(clean)
			if err != nil {
				return SaveFileResult{}, m.wrapSFTPError(hostID, client, "sftp read before backup", clean, err)
			}
			origBytes, rerr := io.ReadAll(io.LimitReader(origFile, maxBackupBytes+1))
			_ = origFile.Close()
			if rerr != nil {
				return SaveFileResult{}, m.wrapSFTPError(hostID, client, "sftp read before backup", clean, rerr)
			}
			if int64(len(origBytes)) > maxBackupBytes {
				return SaveFileResult{}, fmt.Errorf("%w: remote file %s exceeds backup limit (%d bytes)", ErrInvalidInput, clean, maxBackupBytes)
			}

			backupPath = clean + ".bak"
			if _, bakExistErr := sc.Stat(backupPath); errors.Is(bakExistErr, os.ErrNotExist) {
				createdNewBak = true
			}
			bakFile, berr := sc.OpenFile(backupPath, os.O_WRONLY|os.O_CREATE|os.O_TRUNC)
			if berr != nil {
				return SaveFileResult{}, m.wrapSFTPError(hostID, client, "sftp write backup", backupPath, berr)
			}
			if _, werr := bakFile.Write(origBytes); werr != nil {
				_ = bakFile.Close()
				if createdNewBak {
					_ = sc.Remove(backupPath)
				}
				return SaveFileResult{}, m.wrapSFTPError(hostID, client, "sftp write backup", backupPath, werr)
			}
			if cerr := bakFile.Close(); cerr != nil {
				if createdNewBak {
					_ = sc.Remove(backupPath)
				}
				return SaveFileResult{}, m.wrapSFTPError(hostID, client, "sftp close backup", backupPath, cerr)
			}
		}
	}

	target, err := sc.OpenFile(clean, os.O_WRONLY|os.O_CREATE|os.O_TRUNC)
	if err != nil {
		if createdNewBak && backupPath != "" {
			_ = sc.Remove(backupPath)
		}
		return SaveFileResult{}, m.wrapSFTPError(hostID, client, "sftp open for write", clean, err)
	}
	payload := []byte(content)
	n, werr := target.Write(payload)
	cerr := target.Close()
	if werr != nil {
		return SaveFileResult{}, m.wrapSFTPError(hostID, client, "sftp write", clean, werr)
	}
	if cerr != nil {
		return SaveFileResult{}, m.wrapSFTPError(hostID, client, "sftp close", clean, cerr)
	}

	if m.store != nil {
		_ = m.store.MarkHostMutated(ctx, hostID)
	}
	m.logEvent(ctx, hostID, "system", "info", "sftp.save", fmt.Sprintf("Saved remote file %s (%d bytes, bak=%v)", clean, n, backupPath != ""), nil)
	m.emit("vps:updated", map[string]string{"hostId": hostID})

	return SaveFileResult{
		Path:       clean,
		BackupPath: backupPath,
		Bytes:      int64(n),
	}, nil
}

type sftpCtxErr struct{ err error }

func (e sftpCtxErr) Error() string { return e.err.Error() }
func (e sftpCtxErr) Unwrap() error { return e.err }

type sftpReadErr struct{ err error }

func (e sftpReadErr) Error() string { return e.err.Error() }
func (e sftpReadErr) Unwrap() error { return e.err }

type sftpLocalWriteErr struct{ err error }

func (e sftpLocalWriteErr) Error() string { return e.err.Error() }
func (e sftpLocalWriteErr) Unwrap() error { return e.err }

type ctxProgressReader struct {
	ctx      context.Context
	r        io.Reader
	total    int64
	written  atomic.Int64
	mu       sync.Mutex
	lastEmit time.Time
	onChunk  func(sent, total int64, shouldEmit bool)
}

func (pr *ctxProgressReader) Size() int64 {
	if pr.total > 0 {
		return pr.total
	}
	switch r := pr.r.(type) {
	case interface{ Len() int }:
		return int64(r.Len())
	case interface{ Size() int64 }:
		return r.Size()
	}
	if pr.total < 0 {
		return -1
	}
	return -1
}

func (pr *ctxProgressReader) Read(p []byte) (int, error) {
	if err := pr.ctx.Err(); err != nil {
		return 0, sftpCtxErr{err: err}
	}
	n, err := pr.r.Read(p)
	if n > 0 {
		sent := pr.written.Add(int64(n))
		pr.mu.Lock()
		shouldEmit := pr.lastEmit.IsZero() || time.Since(pr.lastEmit) >= 100*time.Millisecond
		if shouldEmit {
			pr.lastEmit = time.Now()
		}
		pr.mu.Unlock()
		if pr.onChunk != nil {
			pr.onChunk(sent, pr.total, shouldEmit)
		}
	}
	if err != nil && err != io.EOF {
		return n, sftpReadErr{err: err}
	}
	return n, err
}

type ctxProgressWriter struct {
	ctx      context.Context
	w        io.Writer
	total    int64
	copied   atomic.Int64
	mu       sync.Mutex
	lastEmit time.Time
	onChunk  func(copied, total int64, shouldEmit bool)
}

func (pw *ctxProgressWriter) Write(p []byte) (int, error) {
	if err := pw.ctx.Err(); err != nil {
		return 0, sftpCtxErr{err: err}
	}
	wn, werr := pw.w.Write(p)
	if wn > 0 {
		copied := pw.copied.Add(int64(wn))
		if werr == nil && pw.onChunk != nil {
			pw.mu.Lock()
			shouldEmit := pw.lastEmit.IsZero() || time.Since(pw.lastEmit) >= 100*time.Millisecond
			if shouldEmit {
				pw.lastEmit = time.Now()
			}
			pw.mu.Unlock()
			pw.onChunk(copied, pw.total, shouldEmit)
		}
	}
	if werr != nil {
		return wn, sftpLocalWriteErr{err: werr}
	}
	return wn, nil
}

func (m *Manager) Upload(ctx context.Context, hostID, remotePath string, r io.Reader, total int64, onProgress func(int64, int64)) error {
	clean, err := CleanRemotePath(remotePath)
	if err != nil {
		return err
	}
	m.activeTransfers.Add(1)
	defer m.activeTransfers.Add(-1)

	sc, client, releaseOp, err := m.openSFTP(ctx, hostID)
	defer releaseOp()
	if err != nil {
		return err
	}

	if err := ensureRemoteParentDir(sc, clean, false); err != nil {
		return m.wrapSFTPError(hostID, client, "sftp upload mkdir", path.Dir(clean), err)
	}

	dst, err := sc.OpenFile(clean, os.O_WRONLY|os.O_CREATE|os.O_TRUNC)
	if err != nil {
		return m.wrapSFTPError(hostID, client, "sftp upload open", clean, err)
	}

	transferID := nextSFTPTransferID("upload")
	fileName := path.Base(clean)
	var written int64
	emitErr := func(e error) {
		m.emit("sftp:progress", SFTPProgress{
			TransferID: transferID,
			HostID:     hostID,
			Direction:  "upload",
			RemotePath: clean,
			FileName:   fileName,
			BytesSent:  written,
			TotalBytes: total,
			Percent:    sftpProgressPercent(written, total, false),
			Done:       true,
			Error:      m.scrub(e.Error()),
		})
	}
	if err := ctx.Err(); err != nil {
		_ = dst.Close()
		wrapped := m.wrapSFTPError(hostID, client, "sftp upload", clean, err)
		emitErr(wrapped)
		return wrapped
	}

	pr := &ctxProgressReader{
		ctx:   ctx,
		r:     r,
		total: total,
		onChunk: func(sent, tot int64, shouldEmit bool) {
			if onProgress != nil {
				onProgress(sent, tot)
			}
			if shouldEmit {
				effTotal := tot
				if effTotal < sent {
					effTotal = sent
				}
				m.emit("sftp:progress", SFTPProgress{
					TransferID: transferID,
					HostID:     hostID,
					Direction:  "upload",
					RemotePath: clean,
					FileName:   fileName,
					BytesSent:  sent,
					TotalBytes: effTotal,
					Percent:    sftpProgressPercent(sent, effTotal, false),
					Done:       false,
				})
			}
		},
	}

	n, copyErr := dst.ReadFrom(pr)
	written = n
	if copyErr != nil {
		_ = dst.Close()
		var ce sftpCtxErr
		var re sftpReadErr
		switch {
		case errors.As(copyErr, &ce):
			wrapped := m.wrapSFTPError(hostID, client, "sftp upload", clean, ce.err)
			emitErr(wrapped)
			return wrapped
		case errors.As(copyErr, &re):
			wrapped := m.wrapSFTPError(hostID, client, "sftp upload read", clean, re.err)
			emitErr(wrapped)
			return wrapped
		default:
			wrapped := m.wrapSFTPError(hostID, client, "sftp upload write", clean, copyErr)
			emitErr(wrapped)
			return wrapped
		}
	}
	if err := dst.Close(); err != nil {
		wrapped := m.wrapSFTPError(hostID, client, "sftp upload close", clean, err)
		m.emit("sftp:progress", SFTPProgress{
			TransferID: transferID,
			HostID:     hostID,
			Direction:  "upload",
			RemotePath: clean,
			FileName:   fileName,
			BytesSent:  written,
			TotalBytes: total,
			Percent:    sftpProgressPercent(written, total, false),
			Done:       true,
			Error:      m.scrub(wrapped.Error()),
		})
		return wrapped
	}

	finalTotal := total
	if finalTotal <= 0 || finalTotal < written {
		finalTotal = written
	}
	m.emit("sftp:progress", SFTPProgress{
		TransferID: transferID,
		HostID:     hostID,
		Direction:  "upload",
		RemotePath: clean,
		FileName:   fileName,
		BytesSent:  written,
		TotalBytes: finalTotal,
		Percent:    100,
		Done:       true,
	})
	if m.store != nil {
		_ = m.store.MarkHostMutated(ctx, hostID)
	}
	m.logEvent(ctx, hostID, "system", "info", "sftp.upload", fmt.Sprintf("Uploaded %s (%d bytes)", clean, written), nil)
	m.emit("vps:updated", map[string]string{"hostId": hostID})
	return nil
}

func (m *Manager) UploadBytes(ctx context.Context, hostID, remotePath string, data []byte) error {
	return m.Upload(ctx, hostID, remotePath, bytes.NewReader(data), int64(len(data)), nil)
}

func ensureRemoteParentDir(sc *sftp.Client, remotePath string, private bool) error {
	parent := path.Dir(remotePath)
	if parent == "" || parent == "/" || parent == "." {
		return nil
	}
	if _, err := sc.Stat(parent); err == nil {
		return nil
	}
	if err := sc.MkdirAll(parent); err != nil {
		return err
	}
	if private {
		_ = sc.Chmod(parent, 0o700)
	}
	return nil
}

// UploadSecretBytes uploads sensitive temporary bytes (such as a Vault-injected .env file)
// enforcing 0600 permissions BEFORE any secret bytes are written to disk on the remote host.
func (m *Manager) UploadSecretBytes(ctx context.Context, hostID, remotePath string, data []byte) error {
	return m.UploadSecretBytesMode(ctx, hostID, remotePath, data, 0o600)
}

// UploadSecretBytesMode uploads private/temporary bytes creating missing parent directories
// (0700), enforcing 0600 BEFORE writing any bytes, and optionally applying owner-only finalMode
// (e.g. 0700 for executable scripts) inside the same SFTP session.
func (m *Manager) UploadSecretBytesMode(ctx context.Context, hostID, remotePath string, data []byte, finalMode fs.FileMode) error {
	clean, err := CleanRemotePath(remotePath)
	if err != nil {
		return err
	}
	sc, client, releaseOp, err := m.openSFTP(ctx, hostID)
	defer releaseOp()
	if err != nil {
		return err
	}

	if err := ensureRemoteParentDir(sc, clean, true); err != nil {
		return m.wrapSFTPError(hostID, client, "sftp secret upload mkdir", path.Dir(clean), err)
	}

	dst, err := sc.OpenFile(clean, os.O_WRONLY|os.O_CREATE|os.O_TRUNC)
	if err != nil {
		return m.wrapSFTPError(hostID, client, "sftp secret upload open", clean, err)
	}
	// Restrict permissions to owner read/write BEFORE writing any secret bytes.
	if cerr := sc.Chmod(clean, 0o600); cerr != nil {
		_ = dst.Close()
		_ = sc.Remove(clean)
		return m.wrapSFTPError(hostID, client, "sftp secret chmod 0600", clean, cerr)
	}
	if len(data) > 0 {
		if _, werr := dst.Write(data); werr != nil {
			_ = dst.Close()
			_ = sc.Remove(clean)
			return m.wrapSFTPError(hostID, client, "sftp secret upload write", clean, werr)
		}
	}
	if err := dst.Close(); err != nil {
		_ = sc.Remove(clean)
		return m.wrapSFTPError(hostID, client, "sftp secret upload close", clean, err)
	}
	perm := finalMode & 0o700
	if perm != 0 && perm != 0o600 {
		if cerr := sc.Chmod(clean, perm); cerr != nil {
			return m.wrapSFTPError(hostID, client, "sftp secret chmod final", clean, cerr)
		}
	}
	return nil
}

// ReadBytes reads a remote file over SFTP up to maxBytes (defaults to 1 MiB, hard cap 16 MiB).
func (m *Manager) ReadBytes(ctx context.Context, hostID, remotePath string, maxBytes int64) ([]byte, error) {
	if maxBytes <= 0 {
		maxBytes = 1 << 20
	}
	const hardCap int64 = 16 << 20
	if maxBytes > hardCap {
		maxBytes = hardCap
	}
	clean, err := CleanRemotePath(remotePath)
	if err != nil {
		return nil, err
	}
	sc, client, releaseOp, err := m.openSFTP(ctx, hostID)
	defer releaseOp()
	if err != nil {
		return nil, err
	}

	info, err := sc.Stat(clean)
	if err != nil {
		return nil, m.wrapSFTPError(hostID, client, "sftp stat", clean, err)
	}
	if info.IsDir() {
		return nil, fmt.Errorf("%w: %s is a directory", ErrInvalidPath, clean)
	}
	if info.Size() > maxBytes {
		return nil, fmt.Errorf("%w: remote file %s (%d bytes) exceeds read limit (%d bytes)", ErrInvalidInput, clean, info.Size(), maxBytes)
	}
	f, err := sc.Open(clean)
	if err != nil {
		return nil, m.wrapSFTPError(hostID, client, "sftp open", clean, err)
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, maxBytes+1))
	if err != nil {
		return nil, m.wrapSFTPError(hostID, client, "sftp read", clean, err)
	}
	if int64(len(data)) > maxBytes {
		return nil, fmt.Errorf("%w: remote file %s exceeds read limit (%d bytes)", ErrInvalidInput, clean, maxBytes)
	}
	return data, nil
}

func (m *Manager) DownloadToFile(ctx context.Context, hostID, remotePath, localDestPath string, onProgress func(int64, int64)) error {
	clean, err := CleanRemotePath(remotePath)
	if err != nil {
		return err
	}
	m.activeTransfers.Add(1)
	defer m.activeTransfers.Add(-1)

	sc, client, releaseOp, err := m.openSFTP(ctx, hostID)
	defer releaseOp()
	if err != nil {
		return err
	}

	info, err := sc.Stat(clean)
	if err != nil {
		return m.wrapSFTPError(hostID, client, "sftp download stat", clean, err)
	}
	if info.IsDir() {
		return fmt.Errorf("%w: %s is a directory", ErrInvalidPath, clean)
	}
	total := info.Size()

	src, err := sc.Open(clean)
	if err != nil {
		return m.wrapSFTPError(hostID, client, "sftp download open", clean, err)
	}
	defer src.Close()

	partPath := localDestPath + ".part"
	dst, err := os.OpenFile(partPath, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}

	completed := false
	defer func() {
		if !completed {
			_ = dst.Close()
			_ = os.Remove(partPath)
		}
	}()

	transferID := nextSFTPTransferID("download")
	fileName := path.Base(clean)
	var copied int64
	emitDownloadErr := func(e error) {
		m.emit("sftp:progress", SFTPProgress{
			TransferID: transferID,
			HostID:     hostID,
			Direction:  "download",
			RemotePath: clean,
			FileName:   fileName,
			BytesSent:  copied,
			TotalBytes: total,
			Percent:    sftpProgressPercent(copied, total, false),
			Done:       true,
			Error:      m.scrub(e.Error()),
		})
	}
	if err := ctx.Err(); err != nil {
		wrapped := m.wrapSFTPError(hostID, client, "sftp download", clean, err)
		emitDownloadErr(wrapped)
		return wrapped
	}

	pw := &ctxProgressWriter{
		ctx:   ctx,
		w:     dst,
		total: total,
		onChunk: func(doneBytes, tot int64, shouldEmit bool) {
			if onProgress != nil {
				onProgress(doneBytes, tot)
			}
			if shouldEmit {
				m.emit("sftp:progress", SFTPProgress{
					TransferID: transferID,
					HostID:     hostID,
					Direction:  "download",
					RemotePath: clean,
					FileName:   fileName,
					BytesSent:  doneBytes,
					TotalBytes: tot,
					Percent:    sftpProgressPercent(doneBytes, tot, false),
					Done:       false,
				})
			}
		},
	}

	n, copyErr := src.WriteTo(pw)
	copied = n
	if copyErr != nil {
		if c := pw.copied.Load(); c > copied {
			copied = c
		}
		var ce sftpCtxErr
		var we sftpLocalWriteErr
		switch {
		case errors.As(copyErr, &ce):
			wrapped := m.wrapSFTPError(hostID, client, "sftp download", clean, ce.err)
			emitDownloadErr(wrapped)
			return wrapped
		case errors.As(copyErr, &we):
			emitDownloadErr(we.err)
			return we.err
		default:
			wrapped := m.wrapSFTPError(hostID, client, "sftp download read", clean, copyErr)
			emitDownloadErr(wrapped)
			return wrapped
		}
	}
	if copied != total {
		m.evictStaleClient(hostID, client, "sftp incomplete download")
		err := fmt.Errorf("%w: incomplete download for %s: got %d of %d bytes", ErrConnectionLost, clean, copied, total)
		emitDownloadErr(err)
		return err
	}
	if err := dst.Close(); err != nil {
		emitDownloadErr(err)
		return err
	}
	if err := os.Rename(partPath, localDestPath); err != nil {
		emitDownloadErr(err)
		return err
	}
	completed = true

	m.emit("sftp:progress", SFTPProgress{
		TransferID: transferID,
		HostID:     hostID,
		Direction:  "download",
		RemotePath: clean,
		FileName:   fileName,
		BytesSent:  copied,
		TotalBytes: total,
		Percent:    100,
		Done:       true,
	})
	return nil
}

func (m *Manager) DownloadBytes(ctx context.Context, hostID, remotePath string) ([]byte, error) {
	clean, err := CleanRemotePath(remotePath)
	if err != nil {
		return nil, err
	}
	m.activeTransfers.Add(1)
	defer m.activeTransfers.Add(-1)

	sc, client, releaseOp, err := m.openSFTP(ctx, hostID)
	defer releaseOp()
	if err != nil {
		return nil, err
	}

	info, err := sc.Stat(clean)
	if err != nil {
		return nil, m.wrapSFTPError(hostID, client, "sftp download stat", clean, err)
	}
	if info.IsDir() {
		return nil, fmt.Errorf("%w: %s is a directory", ErrInvalidPath, clean)
	}

	const maxDownloadBytes int64 = 128 << 20 // 128 MiB cap on in-memory SFTP downloads
	if info.Size() > maxDownloadBytes {
		return nil, fmt.Errorf("%w: remote file %s (%d bytes) exceeds download limit (%d bytes)", ErrInvalidInput, clean, info.Size(), maxDownloadBytes)
	}

	src, err := sc.Open(clean)
	if err != nil {
		return nil, m.wrapSFTPError(hostID, client, "sftp download open", clean, err)
	}
	defer src.Close()

	total := info.Size()
	transferID := nextSFTPTransferID("download")
	fileName := path.Base(clean)
	var out bytes.Buffer
	if total > 0 && total <= 4<<20 {
		out.Grow(int(total))
	}
	buf := make([]byte, 32*1024)
	var copied int64
	var lastEmit time.Time
	emitErr := func(e error) {
		m.emit("sftp:progress", SFTPProgress{
			TransferID: transferID,
			HostID:     hostID,
			Direction:  "download",
			RemotePath: clean,
			FileName:   fileName,
			BytesSent:  copied,
			TotalBytes: total,
			Percent:    sftpProgressPercent(copied, total, false),
			Done:       true,
			Error:      m.scrub(e.Error()),
		})
	}
	for {
		if err := ctx.Err(); err != nil {
			wrapped := m.wrapSFTPError(hostID, client, "sftp download", clean, err)
			emitErr(wrapped)
			return nil, wrapped
		}
		n, rerr := src.Read(buf)
		if n > 0 {
			copied += int64(n)
			if copied > maxDownloadBytes {
				limErr := fmt.Errorf("%w: remote file %s exceeds download limit (%d bytes)", ErrInvalidInput, clean, maxDownloadBytes)
				emitErr(limErr)
				return nil, limErr
			}
			_, _ = out.Write(buf[:n])
			if lastEmit.IsZero() || time.Since(lastEmit) >= 100*time.Millisecond {
				lastEmit = time.Now()
				effTotal := total
				if effTotal < copied {
					effTotal = copied
				}
				m.emit("sftp:progress", SFTPProgress{
					TransferID: transferID,
					HostID:     hostID,
					Direction:  "download",
					RemotePath: clean,
					FileName:   fileName,
					BytesSent:  copied,
					TotalBytes: effTotal,
					Percent:    sftpProgressPercent(copied, effTotal, false),
					Done:       false,
				})
			}
		}
		if rerr == io.EOF {
			break
		}
		if rerr != nil {
			wrapped := m.wrapSFTPError(hostID, client, "sftp read", clean, rerr)
			emitErr(wrapped)
			return nil, wrapped
		}
	}
	if copied < total {
		m.evictStaleClient(hostID, client, "sftp incomplete download")
		incErr := fmt.Errorf("%w: incomplete download for %s: got %d of %d bytes", ErrConnectionLost, clean, copied, total)
		emitErr(incErr)
		return nil, incErr
	}
	finalTotal := total
	if finalTotal < copied {
		finalTotal = copied
	}
	m.emit("sftp:progress", SFTPProgress{
		TransferID: transferID,
		HostID:     hostID,
		Direction:  "download",
		RemotePath: clean,
		FileName:   fileName,
		BytesSent:  copied,
		TotalBytes: finalTotal,
		Percent:    100,
		Done:       true,
	})
	return out.Bytes(), nil
}

// Chmod updates POSIX permissions on a remote file or directory via SFTP after strictly
// validating the octal mode (^0?[0-7]{3}$, forbidding SUID/SGID/sticky) and rejecting '/' or '..'.
func (m *Manager) Chmod(ctx context.Context, hostID, remotePath, modeOctal string) (RemoteFileEntry, error) {
	clean, err := CleanRemotePath(remotePath)
	if err != nil {
		return RemoteFileEntry{}, err
	}
	if clean == "/" {
		return RemoteFileEntry{}, fmt.Errorf("%w: refusing to chmod root directory '/'", ErrInvalidPath)
	}
	perm, formattedMode, err := ValidateChmodMode(modeOctal)
	if err != nil {
		return RemoteFileEntry{}, err
	}
	sc, client, releaseOp, err := m.openSFTP(ctx, hostID)
	defer releaseOp()
	if err != nil {
		return RemoteFileEntry{}, err
	}

	if err := sc.Chmod(clean, perm); err != nil {
		return RemoteFileEntry{}, m.wrapSFTPError(hostID, client, "sftp chmod", clean, err)
	}
	info, err := sc.Stat(clean)
	if err != nil {
		return RemoteFileEntry{}, m.wrapSFTPError(hostID, client, "sftp stat after chmod", clean, err)
	}
	entry := RemoteFileEntry{
		Name:    info.Name(),
		Path:    clean,
		IsDir:   info.IsDir(),
		Size:    info.Size(),
		Mode:    fmt.Sprintf("%04o", info.Mode().Perm()),
		ModTime: info.ModTime().UTC().Format(time.RFC3339),
	}
	if m.store != nil {
		_ = m.store.MarkHostMutated(ctx, hostID)
	}
	m.logEvent(ctx, hostID, "system", "info", "sftp.chmod", fmt.Sprintf("Changed remote permissions on %s to %s", clean, formattedMode), nil)
	m.emit("vps:updated", map[string]string{"hostId": hostID})
	return entry, nil
}

func (m *Manager) Mkdir(ctx context.Context, hostID, remoteDir string) error {
	clean, err := CleanRemotePath(remoteDir)
	if err != nil {
		return err
	}
	sc, client, releaseOp, err := m.openSFTP(ctx, hostID)
	defer releaseOp()
	if err != nil {
		return err
	}
	if err := sc.MkdirAll(clean); err != nil {
		return m.wrapSFTPError(hostID, client, "sftp mkdir", clean, err)
	}
	if m.store != nil {
		_ = m.store.MarkHostMutated(ctx, hostID)
	}
	m.emit("vps:updated", map[string]string{"hostId": hostID})
	return nil
}

func (m *Manager) Remove(ctx context.Context, hostID, remotePath string) error {
	clean, err := CleanRemotePath(remotePath)
	if err != nil {
		return err
	}
	sc, client, releaseOp, err := m.openSFTP(ctx, hostID)
	defer releaseOp()
	if err != nil {
		return err
	}
	if err := sc.Remove(clean); err != nil {
		return m.wrapSFTPError(hostID, client, "sftp remove", clean, err)
	}
	if m.store != nil {
		_ = m.store.MarkHostMutated(ctx, hostID)
	}
	m.emit("vps:updated", map[string]string{"hostId": hostID})
	return nil
}

// RemoveTempPath recursively deletes an internal temporary RouteHelm path under /tmp/rh-
// without marking the host mutated or emitting vps:updated (safe for read-only Flow cleanup).
func (m *Manager) RemoveTempPath(ctx context.Context, hostID, remotePath string) error {
	clean, err := CleanRemotePath(remotePath)
	if err != nil {
		return err
	}
	if !strings.HasPrefix(clean, "/tmp/rh-") || clean == "/tmp/rh-" {
		return fmt.Errorf("%w: refusing non-temp recursive cleanup outside /tmp/rh-: %s", ErrInvalidPath, clean)
	}
	cmd := "rm -rf -- " + ShellQuote(clean)
	if parent := path.Dir(clean); strings.HasPrefix(parent, "/tmp/rh-run-") && parent != "/tmp/rh-run-" {
		cmd += "; rmdir -- " + ShellQuote(parent) + " 2>/dev/null || true"
	}
	_, err = m.ExecCommand(ctx, hostID, cmd, ExecOptions{
		Timeout:  5 * time.Second,
		Mutating: false,
	})
	return err
}

func (m *Manager) Rename(ctx context.Context, hostID, oldPath, newPath string) error {
	oldClean, err := CleanRemotePath(oldPath)
	if err != nil {
		return err
	}
	newClean, err := CleanRemotePath(newPath)
	if err != nil {
		return err
	}
	sc, client, releaseOp, err := m.openSFTP(ctx, hostID)
	defer releaseOp()
	if err != nil {
		return err
	}
	if err := sc.Rename(oldClean, newClean); err != nil {
		return m.wrapSFTPError(hostID, client, "sftp rename", oldClean, err)
	}
	if m.store != nil {
		_ = m.store.MarkHostMutated(ctx, hostID)
	}
	m.emit("vps:updated", map[string]string{"hostId": hostID})
	return nil
}

func (m *Manager) wrapSFTPError(hostID string, client *gossh.Client, op, remotePath string, err error) error {
	msg := m.scrub(err.Error())
	target := op
	if remotePath != "" {
		target = op + " " + remotePath
	}
	if errors.Is(err, os.ErrPermission) {
		return fmt.Errorf("%w: %s: %s", os.ErrPermission, target, msg)
	}
	if errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("%w: %s: %s", os.ErrNotExist, target, msg)
	}
	if errors.Is(err, context.Canceled) {
		return fmt.Errorf("%w: %s: %s", context.Canceled, target, msg)
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return fmt.Errorf("%w: %s: %s", context.DeadlineExceeded, target, msg)
	}
	if isClosedTransportErr(err) {
		m.evictStaleClient(hostID, client, "sftp connection lost")
		return fmt.Errorf("%w: %s: %s", ErrConnectionLost, target, msg)
	}
	var statusErr *sftp.StatusError
	if errors.As(err, &statusErr) {
		return fmt.Errorf("%w: %s: %s", ErrInvalidInput, target, msg)
	}
	return fmt.Errorf("%s: %s", target, msg)
}
