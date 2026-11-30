package ssh

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/pkg/sftp"
	gossh "golang.org/x/crypto/ssh"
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
	HostID     string `json:"hostId"`
	Direction  string `json:"direction"` // upload | download
	RemotePath string `json:"remotePath"`
	Done       int64  `json:"done"`
	Total      int64  `json:"total"`
	DoneFlag   bool   `json:"doneFlag"`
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

func (m *Manager) openSFTP(ctx context.Context, hostID string) (*sftp.Client, *gossh.Client, error) {
	client, _, err := m.GetOrDialClient(ctx, hostID)
	if err != nil {
		return nil, nil, err
	}
	sc, err := sftp.NewClient(client, sftp.MaxConcurrentRequestsPerFile(64))
	if err != nil {
		m.evictStaleClient(hostID, client, "stale sftp client")
		client, _, err = m.GetOrDialClient(ctx, hostID)
		if err != nil {
			return nil, nil, err
		}
		sc, err = sftp.NewClient(client, sftp.MaxConcurrentRequestsPerFile(64))
		if err != nil {
			return nil, nil, m.wrapSFTPError(hostID, client, "open sftp subsystem", "", err)
		}
	}
	return sc, client, nil
}

func (m *Manager) ActiveSFTPTransfers() int {
	return int(m.activeTransfers.Load())
}

func (m *Manager) ListDir(ctx context.Context, hostID, remoteDir string) ([]RemoteFileEntry, error) {
	clean, err := CleanRemotePath(remoteDir)
	if err != nil {
		return nil, err
	}
	sc, client, err := m.openSFTP(ctx, hostID)
	if err != nil {
		return nil, err
	}
	defer sc.Close()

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
	sc, client, err := m.openSFTP(ctx, hostID)
	if err != nil {
		return RemoteFileEntry{}, err
	}
	defer sc.Close()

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
	sc, client, err := m.openSFTP(ctx, hostID)
	if err != nil {
		return TextPreview{}, err
	}
	defer sc.Close()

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

	sc, client, err := m.openSFTP(ctx, hostID)
	if err != nil {
		return SaveFileResult{}, err
	}
	defer sc.Close()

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

func (m *Manager) Upload(ctx context.Context, hostID, remotePath string, r io.Reader, total int64, onProgress func(int64, int64)) error {
	clean, err := CleanRemotePath(remotePath)
	if err != nil {
		return err
	}
	m.activeTransfers.Add(1)
	defer m.activeTransfers.Add(-1)

	sc, client, err := m.openSFTP(ctx, hostID)
	if err != nil {
		return err
	}
	defer sc.Close()

	dst, err := sc.OpenFile(clean, os.O_WRONLY|os.O_CREATE|os.O_TRUNC)
	if err != nil {
		return m.wrapSFTPError(hostID, client, "sftp upload open", clean, err)
	}

	buf := make([]byte, 32*1024)
	var written int64
	var lastEmit time.Time
	for {
		if err := ctx.Err(); err != nil {
			_ = dst.Close()
			return m.wrapSFTPError(hostID, client, "sftp upload", clean, err)
		}
		n, rerr := r.Read(buf)
		if n > 0 {
			wn, werr := dst.Write(buf[:n])
			written += int64(wn)
			if werr != nil {
				_ = dst.Close()
				return m.wrapSFTPError(hostID, client, "sftp upload write", clean, werr)
			}
			if onProgress != nil {
				onProgress(written, total)
			}
			if lastEmit.IsZero() || time.Since(lastEmit) >= 100*time.Millisecond {
				lastEmit = time.Now()
				m.emit("sftp:progress", SFTPProgress{
					HostID:     hostID,
					Direction:  "upload",
					RemotePath: clean,
					Done:       written,
					Total:      total,
				})
			}
		}
		if rerr == io.EOF {
			break
		}
		if rerr != nil {
			_ = dst.Close()
			return m.wrapSFTPError(hostID, client, "sftp upload read", clean, rerr)
		}
	}
	if err := dst.Close(); err != nil {
		return m.wrapSFTPError(hostID, client, "sftp upload close", clean, err)
	}

	m.emit("sftp:progress", SFTPProgress{
		HostID:     hostID,
		Direction:  "upload",
		RemotePath: clean,
		Done:       written,
		Total:      total,
		DoneFlag:   true,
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

// UploadSecretBytes uploads sensitive temporary bytes (such as a Vault-injected .env file)
// enforcing 0600 permissions BEFORE any secret bytes are written to disk on the remote host.
func (m *Manager) UploadSecretBytes(ctx context.Context, hostID, remotePath string, data []byte) error {
	clean, err := CleanRemotePath(remotePath)
	if err != nil {
		return err
	}
	sc, client, err := m.openSFTP(ctx, hostID)
	if err != nil {
		return err
	}
	defer sc.Close()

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
	sc, client, err := m.openSFTP(ctx, hostID)
	if err != nil {
		return nil, err
	}
	defer sc.Close()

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

	sc, client, err := m.openSFTP(ctx, hostID)
	if err != nil {
		return err
	}
	defer sc.Close()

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

	buf := make([]byte, 32*1024)
	var copied int64
	var lastEmit time.Time
	for {
		if err := ctx.Err(); err != nil {
			return m.wrapSFTPError(hostID, client, "sftp download", clean, err)
		}
		n, rerr := src.Read(buf)
		if n > 0 {
			wn, werr := dst.Write(buf[:n])
			copied += int64(wn)
			if werr != nil {
				return werr
			}
			if onProgress != nil {
				onProgress(copied, total)
			}
			if lastEmit.IsZero() || time.Since(lastEmit) >= 100*time.Millisecond {
				lastEmit = time.Now()
				m.emit("sftp:progress", SFTPProgress{
					HostID:     hostID,
					Direction:  "download",
					RemotePath: clean,
					Done:       copied,
					Total:      total,
				})
			}
		}
		if rerr == io.EOF {
			break
		}
		if rerr != nil {
			return m.wrapSFTPError(hostID, client, "sftp download read", clean, rerr)
		}
	}
	if copied != total {
		m.evictStaleClient(hostID, client, "sftp incomplete download")
		return fmt.Errorf("%w: incomplete download for %s: got %d of %d bytes", ErrConnectionLost, clean, copied, total)
	}
	if err := dst.Close(); err != nil {
		return err
	}
	if err := os.Rename(partPath, localDestPath); err != nil {
		return err
	}
	completed = true

	m.emit("sftp:progress", SFTPProgress{
		HostID:     hostID,
		Direction:  "download",
		RemotePath: clean,
		Done:       copied,
		Total:      total,
		DoneFlag:   true,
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

	sc, client, err := m.openSFTP(ctx, hostID)
	if err != nil {
		return nil, err
	}
	defer sc.Close()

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
	data, err := io.ReadAll(io.LimitReader(src, maxDownloadBytes+1))
	if err != nil {
		return nil, m.wrapSFTPError(hostID, client, "sftp read", clean, err)
	}
	if int64(len(data)) > maxDownloadBytes {
		return nil, fmt.Errorf("%w: remote file %s exceeds download limit (%d bytes)", ErrInvalidInput, clean, maxDownloadBytes)
	}
	if int64(len(data)) < info.Size() {
		m.evictStaleClient(hostID, client, "sftp incomplete download")
		return nil, fmt.Errorf("%w: incomplete download for %s: got %d of %d bytes", ErrConnectionLost, clean, len(data), info.Size())
	}
	return data, nil
}

func (m *Manager) Mkdir(ctx context.Context, hostID, remoteDir string) error {
	clean, err := CleanRemotePath(remoteDir)
	if err != nil {
		return err
	}
	sc, client, err := m.openSFTP(ctx, hostID)
	if err != nil {
		return err
	}
	defer sc.Close()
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
	sc, client, err := m.openSFTP(ctx, hostID)
	if err != nil {
		return err
	}
	defer sc.Close()
	if err := sc.Remove(clean); err != nil {
		return m.wrapSFTPError(hostID, client, "sftp remove", clean, err)
	}
	if m.store != nil {
		_ = m.store.MarkHostMutated(ctx, hostID)
	}
	m.emit("vps:updated", map[string]string{"hostId": hostID})
	return nil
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
	sc, client, err := m.openSFTP(ctx, hostID)
	if err != nil {
		return err
	}
	defer sc.Close()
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
