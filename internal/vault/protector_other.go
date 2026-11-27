//go:build !windows

package vault

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

func IsDPAPISupported() bool { return false }

func protectMasterKey(plain []byte, masterKeyPath string) ([]byte, error) {
	passphrase, err := resolveOrCreateKDFSecret(masterKeyPath)
	if err != nil {
		return nil, err
	}
	return SealWithPassphrase(plain, passphrase)
}

func unprotectMasterKey(blob []byte, masterKeyPath string) ([]byte, error) {
	passphrase, err := resolveOrCreateKDFSecret(masterKeyPath)
	if err != nil {
		return nil, err
	}
	return OpenWithPassphrase(blob, passphrase)
}

func UnwrapLegacyDPAPI(_ []byte) ([]byte, error) {
	return nil, errors.New("windows DPAPI unwrap is unsupported on non-Windows platforms")
}

func resolveOrCreateKDFSecret(masterKeyPath string) (string, error) {
	if env := strings.TrimSpace(os.Getenv("ROUTEHELM_MASTER_SECRET")); env != "" {
		return env, nil
	}
	seedPath := filepath.Join(filepath.Dir(masterKeyPath), "vault.kdf.seed")
	if raw, err := os.ReadFile(seedPath); err == nil {
		s := strings.TrimSpace(string(raw))
		if s != "" {
			return s, nil
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return "", fmt.Errorf("read kdf seed: %w", err)
	}

	if err := os.MkdirAll(filepath.Dir(seedPath), 0o700); err != nil {
		return "", fmt.Errorf("mkdir kdf seed dir: %w", err)
	}
	buf := make([]byte, 32)
	if _, err := io.ReadFull(rand.Reader, buf); err != nil {
		return "", fmt.Errorf("generate kdf seed: %w", err)
	}
	seed := hex.EncodeToString(buf)
	if err := os.WriteFile(seedPath, []byte(seed), 0o600); err != nil {
		return "", fmt.Errorf("write kdf seed: %w", err)
	}
	return seed, nil
}
