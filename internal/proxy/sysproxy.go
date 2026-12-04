package proxy

import (
	"encoding/json"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"
)

const sysProxyBackupFileName = "sysproxy-backup.json"

// WindowsLoopbackBypassEntries are always merged into Windows ProxyOverride so
// Wails WebView2 (127.0.0.1) and local loopback services never route into the proxy.
var WindowsLoopbackBypassEntries = []string{
	"localhost",
	"127.*",
	"10.*",
	"172.16.*",
	"192.168.*",
	"[::1]",
	"<local>",
}

// UnixLoopbackBypassEntries are always merged into macOS/Linux bypass lists.
var UnixLoopbackBypassEntries = []string{
	"localhost",
	"127.0.0.1",
	"127.0.0.0/8",
	"10.0.0.0/8",
	"172.16.0.0/12",
	"192.168.0.0/16",
	"::1",
	"*.local",
}

// DarwinServiceProxyState captures per-service macOS networksetup proxy configuration.
type DarwinServiceProxyState struct {
	Service       string   `json:"service"`
	HTTPEnabled   bool     `json:"httpEnabled"`
	HTTPServer    string   `json:"httpServer,omitempty"`
	HTTPPort      int      `json:"httpPort,omitempty"`
	HTTPSEnabled  bool     `json:"httpsEnabled"`
	HTTPSServer   string   `json:"httpsServer,omitempty"`
	HTTPSPort     int      `json:"httpsPort,omitempty"`
	SOCKSEnabled  bool     `json:"socksEnabled"`
	SOCKSServer   string   `json:"socksServer,omitempty"`
	SOCKSPort     int      `json:"socksPort,omitempty"`
	BypassDomains []string `json:"bypassDomains,omitempty"`
}

// SysProxyState captures a platform-neutral + platform-detail snapshot of OS system proxy settings.
type SysProxyState struct {
	Enabled          bool                      `json:"enabled"`
	Server           string                    `json:"server,omitempty"`
	Bypass           string                    `json:"bypass,omitempty"`
	HasServer        bool                      `json:"hasServer,omitempty"`
	HasBypass        bool                      `json:"hasBypass,omitempty"`
	Platform         string                    `json:"platform,omitempty"`
	Services         []DarwinServiceProxyState `json:"services,omitempty"`
	LinuxMode        string                    `json:"linuxMode,omitempty"`
	LinuxHTTPHost    string                    `json:"linuxHttpHost,omitempty"`
	LinuxHTTPPort    int                       `json:"linuxHttpPort,omitempty"`
	LinuxHTTPSHost   string                    `json:"linuxHttpsHost,omitempty"`
	LinuxHTTPSPort   int                       `json:"linuxHttpsPort,omitempty"`
	LinuxSOCKSHost   string                    `json:"linuxSocksHost,omitempty"`
	LinuxSOCKSPort   int                       `json:"linuxSocksPort,omitempty"`
	LinuxIgnoreHosts string                    `json:"linuxIgnoreHosts,omitempty"`
	CapturedAt       string                    `json:"capturedAt,omitempty"`
}

// SysProxyBackend abstracts OS system proxy reads/writes so tests remain 100% hermetic.
type SysProxyBackend interface {
	Read() (SysProxyState, error)
	Apply(state SysProxyState) error
}

// GuardProcess represents a running detached sysproxy-guard helper process.
type GuardProcess interface {
	Stop() error
}

// GuardSpawner launches the detached sysproxy-guard child process.
type GuardSpawner interface {
	Spawn(backupPath string, parentPID int) (GuardProcess, error)
}

// SysProxyBackupPath returns <CacheDir>/singbox/sysproxy-backup.json.
func SysProxyBackupPath(cacheDir string) string {
	return filepath.Join(cacheDir, sidecarSubdirName, sysProxyBackupFileName)
}

// MergeBypassList merges mandatory loopback bypass entries into userBypass,
// preserving user entries while deduplicating case-insensitively.
func MergeBypassList(userBypass string, goos string) string {
	if goos == "" {
		goos = runtime.GOOS
	}
	var required []string
	sep := ";"
	if goos == "windows" {
		required = WindowsLoopbackBypassEntries
		sep = ";"
	} else {
		required = UnixLoopbackBypassEntries
		sep = ","
	}

	seen := make(map[string]struct{}, len(required)+8)
	out := make([]string, 0, len(required)+8)
	add := func(entry string) {
		trimmed := strings.TrimSpace(entry)
		if trimmed == "" {
			return
		}
		key := strings.ToLower(trimmed)
		if _, ok := seen[key]; ok {
			return
		}
		seen[key] = struct{}{}
		out = append(out, trimmed)
	}

	for _, req := range required {
		add(req)
	}
	// Split user bypass on semicolons, commas, or whitespace/newlines.
	fields := strings.FieldsFunc(userBypass, func(r rune) bool {
		return r == ';' || r == ',' || r == '\n' || r == '\r'
	})
	for _, f := range fields {
		add(f)
	}
	return strings.Join(out, sep)
}

// ParseBypassEntries splits a bypass string into normalized non-empty tokens.
func ParseBypassEntries(bypass string) []string {
	fields := strings.FieldsFunc(bypass, func(r rune) bool {
		return r == ';' || r == ',' || r == '\n' || r == '\r'
	})
	out := make([]string, 0, len(fields))
	seen := make(map[string]struct{}, len(fields))
	for _, f := range fields {
		trimmed := strings.TrimSpace(f)
		if trimmed == "" {
			continue
		}
		key := strings.ToLower(trimmed)
		if _, ok := seen[key]; ok {
			continue
		}
		seen[key] = struct{}{}
		out = append(out, trimmed)
	}
	return out
}

// NormalizeSysProxyServer formats host:port for local system proxy configuration,
// rewriting wildcard bind addresses (0.0.0.0 / :: / empty) to 127.0.0.1.
func NormalizeSysProxyServer(host string, port int) (string, string, int, error) {
	if port <= 0 || port > 65535 {
		return "", "", 0, fmt.Errorf("invalid system proxy port: %d", port)
	}
	h := strings.TrimSpace(host)
	if h == "" || h == "0.0.0.0" || h == "::" || h == "[::]" {
		h = DefaultMixedHost
	}
	return net.JoinHostPort(h, strconv.Itoa(port)), h, port, nil
}

// SysProxyController coordinates atomic backup, apply, guard process, and restore.
type SysProxyController struct {
	mu           sync.Mutex
	cacheDir     string
	backend      SysProxyBackend
	guardSpawner GuardSpawner
	guardProc    GuardProcess
	enabled      bool
	guardActive  bool
}

// NewSysProxyController constructs a SysProxyController using the provided backend and guard spawner
// (falling back to platform defaults when nil).
func NewSysProxyController(cacheDir string, backend SysProxyBackend, spawner GuardSpawner) *SysProxyController {
	if backend == nil {
		backend = DefaultSysProxyBackend()
	}
	if spawner == nil {
		spawner = DefaultGuardSpawner()
	}
	return &SysProxyController{
		cacheDir:     cacheDir,
		backend:      backend,
		guardSpawner: spawner,
	}
}

// Enabled reports whether this controller currently holds an active system proxy override.
func (c *SysProxyController) Enabled() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.enabled
}

// GuardActive reports whether the detached crash-recovery guard process is currently active.
func (c *SysProxyController) GuardActive() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.guardActive
}

// Enable backs up the current OS proxy state to <CacheDir>/singbox/sysproxy-backup.json (0600)
// if not already backed up, merges mandatory loopback bypasses, applies the new proxy,
// and launches the detached sysproxy-guard watcher.
func (c *SysProxyController) Enable(host string, port int, userBypass string) error {
	c.mu.Lock()
	defer c.mu.Unlock()

	server, _, _, err := NormalizeSysProxyServer(host, port)
	if err != nil {
		return err
	}

	backupPath := SysProxyBackupPath(c.cacheDir)
	if _, statErr := os.Stat(backupPath); os.IsNotExist(statErr) {
		orig, readErr := c.backend.Read()
		if readErr != nil {
			return fmt.Errorf("read current system proxy: %w", readErr)
		}
		if orig.Platform == "" {
			orig.Platform = runtime.GOOS
		}
		orig.CapturedAt = time.Now().UTC().Format(time.RFC3339)
		if err := writeSysProxyBackup(backupPath, orig); err != nil {
			return fmt.Errorf("write system proxy backup: %w", err)
		}
	}

	mergedBypass := MergeBypassList(userBypass, runtime.GOOS)
	target := SysProxyState{
		Enabled:   true,
		Server:    server,
		Bypass:    mergedBypass,
		HasServer: true,
		HasBypass: true,
		Platform:  runtime.GOOS,
	}
	if err := c.backend.Apply(target); err != nil {
		return fmt.Errorf("apply system proxy: %w", err)
	}
	c.enabled = true

	// Spawn detached guard if not already running.
	if c.guardProc == nil && c.guardSpawner != nil {
		if gp, gerr := c.guardSpawner.Spawn(backupPath, os.Getpid()); gerr == nil && gp != nil {
			c.guardProc = gp
			c.guardActive = true
		}
	}
	return nil
}

// Restore restores the backed-up OS proxy state, deletes sysproxy-backup.json,
// and stops the detached sysproxy-guard helper if running.
func (c *SysProxyController) Restore() error {
	c.mu.Lock()
	defer c.mu.Unlock()

	backupPath := SysProxyBackupPath(c.cacheDir)
	var restoreErr error
	if backup, ok, err := readSysProxyBackup(backupPath); err != nil {
		restoreErr = err
	} else if ok {
		if err := c.backend.Apply(backup); err != nil {
			restoreErr = fmt.Errorf("restore system proxy from backup: %w", err)
		} else {
			_ = os.Remove(backupPath)
		}
	} else if c.enabled {
		if err := c.backend.Apply(SysProxyState{Enabled: false, Platform: runtime.GOOS}); err != nil {
			restoreErr = fmt.Errorf("disable system proxy: %w", err)
		}
	}

	if c.guardProc != nil {
		_ = c.guardProc.Stop()
		c.guardProc = nil
	}
	c.guardActive = false
	if restoreErr == nil {
		c.enabled = false
	}
	return restoreErr
}

// RecoverStaleSystemProxy restores OS proxy settings if a stale sysproxy-backup.json
// exists from a previous abnormal termination (Layer 1 recovery).
func RecoverStaleSystemProxy(cacheDir string) (bool, error) {
	return RecoverStaleSystemProxyWithBackend(cacheDir, DefaultSysProxyBackend())
}

// RecoverStaleSystemProxyWithBackend performs Layer 1 recovery with an injected SysProxyBackend.
func RecoverStaleSystemProxyWithBackend(cacheDir string, backend SysProxyBackend) (bool, error) {
	if strings.TrimSpace(cacheDir) == "" {
		return false, nil
	}
	if backend == nil {
		backend = DefaultSysProxyBackend()
	}
	backupPath := SysProxyBackupPath(cacheDir)
	return restoreBackupFileWithBackend(backupPath, backend)
}

func restoreBackupFileWithBackend(backupPath string, backend SysProxyBackend) (bool, error) {
	backup, ok, err := readSysProxyBackup(backupPath)
	if err != nil {
		return false, err
	}
	if !ok {
		return false, nil
	}
	if err := backend.Apply(backup); err != nil {
		return false, fmt.Errorf("apply backup system proxy: %w", err)
	}
	_ = os.Remove(backupPath)
	return true, nil
}

func writeSysProxyBackup(backupPath string, state SysProxyState) error {
	raw, err := json.MarshalIndent(state, "", "  ")
	if err != nil {
		return err
	}
	raw = append(raw, '\n')
	return writeFileAtomic(backupPath, raw, 0o600)
}

func readSysProxyBackup(backupPath string) (SysProxyState, bool, error) {
	raw, err := os.ReadFile(backupPath)
	if err != nil {
		if os.IsNotExist(err) {
			return SysProxyState{}, false, nil
		}
		return SysProxyState{}, false, err
	}
	var state SysProxyState
	if err := json.Unmarshal(raw, &state); err != nil {
		return SysProxyState{}, false, fmt.Errorf("parse sysproxy backup: %w", err)
	}
	return state, true, nil
}
