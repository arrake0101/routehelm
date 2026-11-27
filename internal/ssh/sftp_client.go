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

func (m *Manager) openSFTP(ctx context.Context, hostID string) (*sftp.Client, error) {
	client, _, err := m.GetOrDialClient(ctx, hostID)
	if err != nil {
		return nil, err
	}
	sc, err := sftp.NewClient(client, sftp.MaxConcurrentRequestsPerFile(64))
	if err != nil {
		m.CloseHostClient(hostID)
		client, _, err = m.GetOrDialClient(ctx, hostID)
		if err != nil {
			return nil, err
		}
		sc, err = sftp.NewClient(client, sftp.MaxConcurrentRequestsPerFile(64))
		if err != nil {
			return nil, fmt.Errorf("open sftp subsystem: %s", m.scrub(err.Error()))
		}
	}
	return sc, nil
}

func (m *Manager) ActiveSFTPTransfers() int {
	return int(m.activeTransfers.Load())
}

func (m *Manager) ListDir(ctx context.Context, hostID, remoteDir string) ([]RemoteFileEntry, error) {
	clean, err := CleanRemotePath(remoteDir)
	if err != nil {
		return nil, err
	}
	sc, err := m.openSFTP(ctx, hostID)
	if err != nil {
		return nil, err
	}
	defer sc.Close()

	infos, err := sc.ReadDir(clean)
	if err != nil {
		return nil, fmt.Errorf("sftp readdir %s: %s", clean, m.scrub(err.Error()))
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
	sc, err := m.openSFTP(ctx, hostID)
	if err != nil {
		return RemoteFileEntry{}, err
	}
	defer sc.Close()

	info, err := sc.Stat(clean)
	if err != nil {
		return RemoteFileEntry{}, fmt.Errorf("sftp stat %s: %s", clean, m.scrub(err.Error()))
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
	sc, err := m.openSFTP(ctx, hostID)
	if err != nil {
		return TextPreview{}, err
	}
	defer sc.Close()

	info, err := sc.Stat(clean)
	if err != nil {
		return TextPreview{}, fmt.Errorf("sftp stat %s: %s", clean, m.scrub(err.Error()))
	}
	if info.IsDir() {
		return TextPreview{}, fmt.Errorf("%s is a directory", clean)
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
		return TextPreview{}, fmt.Errorf("sftp open %s: %s", clean, m.scrub(err.Error()))
	}
	defer f.Close()

	data, err := io.ReadAll(io.LimitReader(f, maxBytes+1))
	if err != nil {
		return TextPreview{}, fmt.Errorf("sftp read %s: %s", clean, m.scrub(err.Error()))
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

	sc, err := m.openSFTP(ctx, hostID)
	if err != nil {
		return SaveFileResult{}, err
	}
	defer sc.Close()

	var (
		backupPath     string
		createdNewBak  bool
	)
	if createBackup {
		if origInfo, statErr := sc.Stat(clean); statErr == nil && !origInfo.IsDir() {
			origFile, err := sc.Open(clean)
			if err != nil {
				return SaveFileResult{}, wrapSFTPPermError("sftp read before backup", clean, err, m.scrub)
			}
			origBytes, rerr := io.ReadAll(origFile)
			_ = origFile.Close()
			if rerr != nil {
				return SaveFileResult{}, wrapSFTPPermError("sftp read before backup", clean, rerr, m.scrub)
			}

			backupPath = clean + ".bak"
			if _, bakExistErr := sc.Stat(backupPath); errors.Is(bakExistErr, os.ErrNotExist) {
				createdNewBak = true
			}
			bakFile, berr := sc.OpenFile(backupPath, os.O_WRONLY|os.O_CREATE|os.O_TRUNC)
			if berr != nil {
				return SaveFileResult{}, wrapSFTPPermError("sftp write backup", backupPath, berr, m.scrub)
			}
			if _, werr := bakFile.Write(origBytes); werr != nil {
				_ = bakFile.Close()
				if createdNewBak {
					_ = sc.Remove(backupPath)
				}
				return SaveFileResult{}, wrapSFTPPermError("sftp write backup", backupPath, werr, m.scrub)
			}
			if cerr := bakFile.Close(); cerr != nil {
				if createdNewBak {
					_ = sc.Remove(backupPath)
				}
				return SaveFileResult{}, wrapSFTPPermError("sftp close backup", backupPath, cerr, m.scrub)
			}
		}
	}

	target, err := sc.OpenFile(clean, os.O_WRONLY|os.O_CREATE|os.O_TRUNC)
	if err != nil {
		if createdNewBak && backupPath != "" {
			_ = sc.Remove(backupPath)
		}
		return SaveFileResult{}, wrapSFTPPermError("sftp open for write", clean, err, m.scrub)
	}
	payload := []byte(content)
	n, werr := target.Write(payload)
	cerr := target.Close()
	if werr != nil {
		return SaveFileResult{}, wrapSFTPPermError("sftp write", clean, werr, m.scrub)
	}
	if cerr != nil {
		return SaveFileResult{}, wrapSFTPPermError("sftp close", clean, cerr, m.scrub)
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

	sc, err := m.openSFTP(ctx, hostID)
	if err != nil {
		return err
	}
	defer sc.Close()

	dst, err := sc.OpenFile(clean, os.O_WRONLY|os.O_CREATE|os.O_TRUNC)
	if err != nil {
		return wrapSFTPPermError("sftp upload open", clean, err, m.scrub)
	}

	buf := make([]byte, 32*1024)
	var written int64
	for {
		if err := ctx.Err(); err != nil {
			_ = dst.Close()
			return err
		}
		n, rerr := r.Read(buf)
		if n > 0 {
			wn, werr := dst.Write(buf[:n])
			written += int64(wn)
			if werr != nil {
				_ = dst.Close()
				return wrapSFTPPermError("sftp upload write", clean, werr, m.scrub)
			}
			if onProgress != nil {
				onProgress(written, total)
			}
			m.emit("sftp:progress", SFTPProgress{
				HostID:     hostID,
				Direction:  "upload",
				RemotePath: clean,
				Done:       written,
				Total:      total,
			})
		}
		if rerr == io.EOF {
			break
		}
		if rerr != nil {
			_ = dst.Close()
			return rerr
		}
	}
	if err := dst.Close(); err != nil {
		return wrapSFTPPermError("sftp upload close", clean, err, m.scrub)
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

func (m *Manager) DownloadToFile(ctx context.Context, hostID, remotePath, localDestPath string, onProgress func(int64, int64)) error {
	clean, err := CleanRemotePath(remotePath)
	if err != nil {
		return err
	}
	m.activeTransfers.Add(1)
	defer m.activeTransfers.Add(-1)

	sc, err := m.openSFTP(ctx, hostID)
	if err != nil {
		return err
	}
	defer sc.Close()

	info, err := sc.Stat(clean)
	if err != nil {
		return wrapSFTPPermError("sftp download stat", clean, err, m.scrub)
	}
	if info.IsDir() {
		return fmt.Errorf("%s is a directory", clean)
	}
	total := info.Size()

	src, err := sc.Open(clean)
	if err != nil {
		return wrapSFTPPermError("sftp download open", clean, err, m.scrub)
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
	for {
		if err := ctx.Err(); err != nil {
			return err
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
			m.emit("sftp:progress", SFTPProgress{
				HostID:     hostID,
				Direction:  "download",
				RemotePath: clean,
				Done:       copied,
				Total:      total,
			})
		}
		if rerr == io.EOF {
			break
		}
		if rerr != nil {
			return fmt.Errorf("sftp download read %s: %s", clean, m.scrub(rerr.Error()))
		}
	}
	if copied != total {
		return fmt.Errorf("incomplete download for %s: got %d of %d bytes", clean, copied, total)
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

	sc, err := m.openSFTP(ctx, hostID)
	if err != nil {
		return nil, err
	}
	defer sc.Close()

	src, err := sc.Open(clean)
	if err != nil {
		return nil, wrapSFTPPermError("sftp download open", clean, err, m.scrub)
	}
	defer src.Close()
	data, err := io.ReadAll(src)
	if err != nil {
		return nil, fmt.Errorf("sftp read %s: %s", clean, m.scrub(err.Error()))
	}
	return data, nil
}

func (m *Manager) Mkdir(ctx context.Context, hostID, remoteDir string) error {
	clean, err := CleanRemotePath(remoteDir)
	if err != nil {
		return err
	}
	sc, err := m.openSFTP(ctx, hostID)
	if err != nil {
		return err
	}
	defer sc.Close()
	if err := sc.MkdirAll(clean); err != nil {
		return wrapSFTPPermError("sftp mkdir", clean, err, m.scrub)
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
	sc, err := m.openSFTP(ctx, hostID)
	if err != nil {
		return err
	}
	defer sc.Close()
	if err := sc.Remove(clean); err != nil {
		return wrapSFTPPermError("sftp remove", clean, err, m.scrub)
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
	sc, err := m.openSFTP(ctx, hostID)
	if err != nil {
		return err
	}
	defer sc.Close()
	if err := sc.Rename(oldClean, newClean); err != nil {
		return wrapSFTPPermError("sftp rename", oldClean, err, m.scrub)
	}
	if m.store != nil {
		_ = m.store.MarkHostMutated(ctx, hostID)
	}
	m.emit("vps:updated", map[string]string{"hostId": hostID})
	return nil
}

func wrapSFTPPermError(op, remotePath string, err error, scrub func(string) string) error {
	if errors.Is(err, os.ErrPermission) {
		return fmt.Errorf("%w: %s %s: %s", os.ErrPermission, op, remotePath, scrub(err.Error()))
	}
	return fmt.Errorf("%s %s: %s", op, remotePath, scrub(err.Error()))
}
