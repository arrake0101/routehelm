package config

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

type HomePaths struct {
	HomeDir      string `json:"homeDir"`
	SettingsPath string `json:"settingsPath"`
	DBPath       string `json:"dbPath"`
	VaultKeyPath string `json:"vaultKeyPath"`
	LocalesDir   string `json:"localesDir"`
	BackupsDir   string `json:"backupsDir"`
	LogsDir      string `json:"logsDir"`
	NodesDir     string `json:"nodesDir"`
	WebView2Dir  string `json:"webView2Dir"`
}

// ResolveHomePaths resolves the isolated runtime home directory (~/.routehelm or ROUTEHELM_HOME).
// It never defaults to the workspace data/ directory.
func ResolveHomePaths() (HomePaths, error) {
	if env := strings.TrimSpace(os.Getenv("ROUTEHELM_HOME")); env != "" {
		return ResolveHomePathsAt(env)
	}
	home, err := os.UserHomeDir()
	if err != nil || strings.TrimSpace(home) == "" {
		return HomePaths{}, fmt.Errorf("resolve user home dir: %w", err)
	}
	return ResolveHomePathsAt(filepath.Join(home, ".routehelm"))
}

// ResolveHomePathsAt builds deterministic HomePaths rooted at the given directory.
func ResolveHomePathsAt(root string) (HomePaths, error) {
	trimmed := strings.TrimSpace(root)
	if trimmed == "" {
		return HomePaths{}, errors.New("home root cannot be empty")
	}
	absRoot, err := filepath.Abs(trimmed)
	if err != nil {
		return HomePaths{}, fmt.Errorf("resolve abs home path: %w", err)
	}

	vaultKeyName := "vault.key.kdf"
	if runtime.GOOS == "windows" {
		vaultKeyName = "vault.key.dpapi"
	}

	return HomePaths{
		HomeDir:      absRoot,
		SettingsPath: filepath.Join(absRoot, "settings.json"),
		DBPath:       filepath.Join(absRoot, "routehelm.db"),
		VaultKeyPath: filepath.Join(absRoot, vaultKeyName),
		LocalesDir:   filepath.Join(absRoot, "locales"),
		BackupsDir:   filepath.Join(absRoot, "backups"),
		LogsDir:      filepath.Join(absRoot, "logs"),
		NodesDir:     filepath.Join(absRoot, "nodes"),
		WebView2Dir:  filepath.Join(absRoot, "webview2"),
	}, nil
}

func (p HomePaths) EnsureDirs() error {
	for _, dir := range []string{p.HomeDir, p.LocalesDir, p.BackupsDir, p.LogsDir, p.NodesDir, p.WebView2Dir} {
		if strings.TrimSpace(dir) == "" {
			continue
		}
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return fmt.Errorf("ensure dir %s: %w", dir, err)
		}
	}
	return nil
}
