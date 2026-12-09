package proxyservice

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

const minTokenHexLen = 32

// EnsureToken reads an existing valid IPC authentication token or generates and persists a new one.
func EnsureToken(tokenPath string) (string, error) {
	clean := strings.TrimSpace(tokenPath)
	if clean == "" {
		clean = DefaultTokenPath()
	}
	if tok, err := ReadToken(clean); err == nil && len(tok) >= minTokenHexLen {
		return tok, nil
	}

	var buf [32]byte
	if _, err := io.ReadFull(rand.Reader, buf[:]); err != nil {
		return "", fmt.Errorf("generate service token: %w", err)
	}
	tok := hex.EncodeToString(buf[:])
	if err := writeFileAtomic(clean, []byte(tok+"\n"), 0o755, 0o644); err != nil {
		return "", fmt.Errorf("persist service token: %w", err)
	}
	return tok, nil
}

// ReadToken loads the IPC authentication token from tokenPath.
func ReadToken(tokenPath string) (string, error) {
	clean := strings.TrimSpace(tokenPath)
	if clean == "" {
		clean = DefaultTokenPath()
	}
	raw, err := os.ReadFile(clean)
	if err != nil {
		return "", err
	}
	tok := strings.TrimSpace(string(raw))
	if len(tok) < minTokenHexLen {
		return "", fmt.Errorf("invalid service token length")
	}
	return tok, nil
}

func constantTimeTokenMatch(got, want string) bool {
	if got == "" || want == "" || len(got) != len(want) {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(got), []byte(want)) == 1
}

func writeFileAtomic(dstPath string, data []byte, dirPerm, filePerm os.FileMode) error {
	dir := filepath.Dir(dstPath)
	if err := os.MkdirAll(dir, dirPerm); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, filepath.Base(dstPath)+".*.tmp")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	cleanup := func() {
		_ = tmp.Close()
		_ = os.Remove(tmpPath)
	}
	if _, err := tmp.Write(data); err != nil {
		cleanup()
		return err
	}
	if err := tmp.Sync(); err != nil {
		cleanup()
		return err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	if err := os.Chmod(tmpPath, filePerm); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	if err := os.Rename(tmpPath, dstPath); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	return nil
}

func copyBinaryAtomic(srcPath, dstPath string) error {
	data, err := os.ReadFile(srcPath)
	if err != nil {
		return fmt.Errorf("read source binary: %w", err)
	}
	if len(data) == 0 {
		return fmt.Errorf("source binary is empty")
	}
	return writeFileAtomic(dstPath, data, 0o755, 0o755)
}
