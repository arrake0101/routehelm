package proxy

import (
	"encoding/json"
	"fmt"
	"net"
	"net/netip"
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
	Service          string   `json:"service"`
	HTTPEnabled      bool     `json:"httpEnabled"`
	HTTPServer       string   `json:"httpServer,omitempty"`
	HTTPPort         int      `json:"httpPort,omitempty"`
	HTTPSEnabled     bool     `json:"httpsEnabled"`
	HTTPSServer      string   `json:"httpsServer,omitempty"`
	HTTPSPort        int      `json:"httpsPort,omitempty"`
	SOCKSEnabled     bool     `json:"socksEnabled"`
	SOCKSServer      string   `json:"socksServer,omitempty"`
	SOCKSPort        int      `json:"socksPort,omitempty"`
	AutoProxyEnabled bool     `json:"autoProxyEnabled,omitempty"`
	AutoProxyURL     string   `json:"autoProxyUrl,omitempty"`
	BypassDomains    []string `json:"bypassDomains,omitempty"`
}

// SysProxyState captures a platform-neutral + platform-detail snapshot of OS system proxy settings.
type SysProxyState struct {
	Enabled          bool                      `json:"enabled"`
	Server           string                    `json:"server,omitempty"`
	Bypass           string                    `json:"bypass,omitempty"`
	HasServer        bool                      `json:"hasServer,omitempty"`
	HasBypass        bool                      `json:"hasBypass,omitempty"`
	AutoConfigURL    string                    `json:"autoConfigUrl,omitempty"`
	HasAutoConfigURL bool                      `json:"hasAutoConfigUrl,omitempty"`
	IsRestore        bool                      `json:"isRestore,omitempty"`
	OwnerPID         int                       `json:"ownerPid,omitempty"`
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

type guardExitWaiter interface {
	Done() <-chan struct{}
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
// rewriting wildcard/unspecified bind addresses (0.0.0.0 / :: / ::0 / empty) to 127.0.0.1.
func NormalizeSysProxyServer(host string, port int) (string, string, int, error) {
	if port <= 0 || port > 65535 {
		return "", "", 0, fmt.Errorf("invalid system proxy port: %d", port)
	}
	h := strings.TrimSpace(host)
	unbracketed := strings.Trim(h, "[]")
	if unbracketed == "" {
		h = DefaultMixedHost
	} else if addr, err := netip.ParseAddr(unbracketed); err == nil {
		if addr.IsUnspecified() {
			h = DefaultMixedHost
		} else {
			h = addr.Unmap().String()
		}
	} else {
		h = unbracketed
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
	activeServer string
	activeBypass string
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

func (c *SysProxyController) refreshGuardStateLocked() bool {
	if c.guardProc == nil {
		c.guardActive = false
		return false
	}
	if waiter, ok := c.guardProc.(guardExitWaiter); ok && waiter.Done() != nil {
		select {
		case <-waiter.Done():
			c.guardProc = nil
			c.guardActive = false
			return false
		default:
		}
	}
	return c.guardActive
}

func (c *SysProxyController) ensureGuardLocked(backupPath string) {
	if c.refreshGuardStateLocked() {
		return
	}
	if c.guardSpawner == nil {
		return
	}
	gp, gerr := c.guardSpawner.Spawn(backupPath, os.Getpid())
	if gerr != nil || gp == nil {
		return
	}
	c.guardProc = gp
	c.guardActive = true
	if waiter, ok := gp.(guardExitWaiter); ok && waiter.Done() != nil {
		doneCh := waiter.Done()
		go func(proc GuardProcess, ch <-chan struct{}) {
			<-ch
			c.mu.Lock()
			if c.guardProc == proc {
				c.guardProc = nil
				c.guardActive = false
			}
			c.mu.Unlock()
		}(gp, doneCh)
	}
}

// GuardActive reports whether the detached crash-recovery guard process is currently active.
func (c *SysProxyController) GuardActive() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.refreshGuardStateLocked()
}

// Enable backs up the current OS proxy state to <CacheDir>/singbox/sysproxy-backup.json (0600)
// if not already backed up, merges mandatory loopback bypasses, applies the new proxy,
// and launches the detached sysproxy-guard watcher (respawning it if killed).
func (c *SysProxyController) Enable(host string, port int, userBypass string) error {
	return c.enableInternal(host, port, userBypass, false)
}

// SyncEnabled keeps the active OS system proxy & guard intact without rewriting HKCU/OS settings
// when already enabled with the exact same normalized server and bypass list (used during Reload).
func (c *SysProxyController) SyncEnabled(host string, port int, userBypass string) error {
	return c.enableInternal(host, port, userBypass, true)
}

func (c *SysProxyController) enableInternal(host string, port int, userBypass string, skipIfUnchanged bool) error {
	c.mu.Lock()
	defer c.mu.Unlock()

	server, _, _, err := NormalizeSysProxyServer(host, port)
	if err != nil {
		return err
	}
	mergedBypass := MergeBypassList(userBypass, runtime.GOOS)
	backupPath := SysProxyBackupPath(c.cacheDir)

	if skipIfUnchanged && c.enabled && c.activeServer == server && c.activeBypass == mergedBypass {
		if _, statErr := os.Stat(backupPath); statErr == nil {
			c.ensureGuardLocked(backupPath)
			return nil
		}
	}

	createdBackup := false
	if _, statErr := os.Stat(backupPath); os.IsNotExist(statErr) {
		orig, readErr := c.backend.Read()
		if readErr != nil {
			return fmt.Errorf("read current system proxy: %w", readErr)
		}
		if orig.Platform == "" {
			orig.Platform = runtime.GOOS
		}
		orig.OwnerPID = os.Getpid()
		orig.CapturedAt = time.Now().UTC().Format(time.RFC3339)
		if err := writeSysProxyBackup(backupPath, orig); err != nil {
			return fmt.Errorf("write system proxy backup: %w", err)
		}
		createdBackup = true
	}

	target := SysProxyState{
		Enabled:   true,
		Server:    server,
		Bypass:    mergedBypass,
		HasServer: true,
		HasBypass: true,
		Platform:  runtime.GOOS,
	}
	if err := c.backend.Apply(target); err != nil {
		if createdBackup {
			_ = os.Remove(backupPath)
		}
		return fmt.Errorf("apply system proxy: %w", err)
	}
	c.enabled = true
	c.activeServer = server
	c.activeBypass = mergedBypass

	// Spawn detached guard if not already running (or if previous guard exited).
	c.ensureGuardLocked(backupPath)
	return nil
}

// Restore restores the backed-up OS proxy state verbatim, deletes sysproxy-backup.json,
// and stops the detached sysproxy-guard helper if running.
func (c *SysProxyController) Restore() error {
	c.mu.Lock()
	defer c.mu.Unlock()

	backupPath := SysProxyBackupPath(c.cacheDir)
	var restoreErr error
	if backup, ok, err := readSysProxyBackup(backupPath); err != nil {
		restoreErr = err
	} else if ok {
		backup.IsRestore = true
		if err := c.backend.Apply(backup); err != nil {
			restoreErr = fmt.Errorf("restore system proxy from backup: %w", err)
		} else {
			_ = os.Remove(backupPath)
		}
	} else if c.enabled {
		if err := c.backend.Apply(SysProxyState{Enabled: false, IsRestore: true, Platform: runtime.GOOS}); err != nil {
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
		c.activeServer = ""
		c.activeBypass = ""
	}
	return restoreErr
}

// RecoverStaleRuntime performs multi-instance-safe startup recovery:
// restores stale system proxy, cleans up stale sing-box PID, and securely deletes
// runtime-config.json ONLY when OwnerPID <= 0 or the owning RouteHelm process is no longer alive.
func RecoverStaleRuntime(cacheDir string) (bool, error) {
	return RecoverStaleRuntimeWithBackend(cacheDir, DefaultSysProxyBackend())
}

// RecoverStaleRuntimeWithBackend performs multi-instance-safe startup recovery with an injected backend.
func RecoverStaleRuntimeWithBackend(cacheDir string, backend SysProxyBackend) (bool, error) {
	if strings.TrimSpace(cacheDir) == "" {
		return false, nil
	}
	if hasLiveRuntimeOwner(cacheDir) {
		return false, nil
	}
	recovered, err := RecoverStaleSystemProxyWithBackend(cacheDir, backend)
	_ = CleanupStaleSidecarPID(cacheDir)
	if !hasLiveRuntimeOwner(cacheDir) {
		secureDeleteFile(RuntimeConfigPath(cacheDir))
	}
	return recovered, err
}

func hasLiveRuntimeOwner(cacheDir string) bool {
	if strings.TrimSpace(cacheDir) == "" {
		return false
	}
	if backup, ok, err := readSysProxyBackup(SysProxyBackupPath(cacheDir)); err == nil && ok {
		if backup.OwnerPID > 0 && isProcessAlive(backup.OwnerPID) {
			return true
		}
	}
	if rec, err := readSidecarPIDRecord(SidecarPIDPath(cacheDir)); err == nil {
		if rec.OwnerPID > 0 && isProcessAlive(rec.OwnerPID) {
			return true
		}
	}
	return false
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
	if backup.OwnerPID > 0 && isProcessAlive(backup.OwnerPID) {
		return false, nil
	}
	backup.IsRestore = true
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
