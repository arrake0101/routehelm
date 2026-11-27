package ssh

import (
	"context"
	"errors"
	"fmt"
	"net"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	gossh "golang.org/x/crypto/ssh"

	"routehelm/internal/config"
	"routehelm/internal/store"
	"routehelm/internal/vault"
)

var (
	ErrAuthFailed      = errors.New("ssh authentication failed")
	ErrHostKeyMismatch = errors.New("ssh host key fingerprint mismatch")
	ErrSessionNotFound = errors.New("ssh session not found")
	ErrInvalidPath     = errors.New("invalid remote sftp path")
)

type EmitFunc func(event string, data any)
type LogFunc func(category, level, source, message string, meta map[string]any)

type pooledClient struct {
	hostID   string
	client   *gossh.Client
	cancelKA context.CancelFunc
	closed   atomic.Bool
}

type Manager struct {
	store  *store.Store
	vault  *vault.Vault
	cfg    *config.Manager
	emitFn EmitFunc
	logFn  LogFunc

	mu                sync.RWMutex
	clients           map[string]*pooledClient
	sessions          map[string]*PTYSession
	hostSessions      map[string]string
	keepaliveOverride time.Duration

	activeTransfers atomic.Int64
}

func NewManager(st *store.Store, v *vault.Vault, cfg *config.Manager, emitFn EmitFunc, logFn LogFunc) *Manager {
	return &Manager{
		store:        st,
		vault:        v,
		cfg:          cfg,
		emitFn:       emitFn,
		logFn:        logFn,
		clients:      make(map[string]*pooledClient),
		sessions:     make(map[string]*PTYSession),
		hostSessions: make(map[string]string),
	}
}

// SetKeepaliveInterval overrides the default terminal heartbeat interval (useful in tests).
func (m *Manager) SetKeepaliveInterval(d time.Duration) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.keepaliveOverride = d
}

func (m *Manager) keepaliveInterval() time.Duration {
	m.mu.RLock()
	ov := m.keepaliveOverride
	m.mu.RUnlock()
	if ov > 0 {
		return ov
	}
	if m.cfg != nil {
		sec := m.cfg.Get().Terminal.HeartbeatSec
		if sec > 0 {
			return time.Duration(sec) * time.Second
		}
	}
	return 30 * time.Second
}

func (m *Manager) scrollbackBytesLimit() int {
	if m.cfg != nil {
		lines := m.cfg.Get().Terminal.Scrollback
		if lines > 0 {
			limit := lines * 128
			if limit < 64*1024 {
				limit = 64 * 1024
			}
			if limit > 1024*1024 {
				limit = 1024 * 1024
			}
			return limit
		}
	}
	return 256 * 1024
}

func (m *Manager) scrub(s string) string {
	if m.vault != nil {
		return m.vault.ScrubText(s)
	}
	return s
}

func (m *Manager) emit(event string, data any) {
	if m.emitFn == nil {
		return
	}
	if m.vault != nil {
		data = m.vault.ScrubAny(data)
	}
	m.emitFn(event, data)
}

func (m *Manager) logEvent(ctx context.Context, hostID, category, level, source, message string, meta map[string]any) {
	cleanMsg := m.scrub(message)
	if m.logFn != nil {
		m.logFn(category, level, source, cleanMsg, meta)
	}
	if m.store != nil && strings.TrimSpace(hostID) != "" {
		_, _ = m.store.AppendHostLog(ctx, m.vault, store.HostLogRecord{
			HostID:   hostID,
			Category: category,
			Level:    level,
			Source:   source,
			Message:  cleanMsg,
			MetaJSON: "{}",
		})
	}
}

// GetOrDialClient returns a pooled live SSH client for hostID or establishes a new Vault-authenticated connection.
func (m *Manager) GetOrDialClient(ctx context.Context, hostID string) (*gossh.Client, store.HostRecord, error) {
	host, err := m.store.GetHost(ctx, hostID)
	if err != nil {
		return nil, store.HostRecord{}, err
	}

	m.mu.RLock()
	existing := m.clients[hostID]
	m.mu.RUnlock()
	if existing != nil && !existing.closed.Load() {
		return existing.client, host, nil
	}

	return m.dialHost(ctx, host)
}

func (m *Manager) dialHost(ctx context.Context, host store.HostRecord) (*gossh.Client, store.HostRecord, error) {
	if m.vault == nil {
		return nil, host, errors.New("vault is not initialized")
	}
	if strings.TrimSpace(host.CredRef) == "" {
		return nil, host, fmt.Errorf("%w: host %s has no vault credential reference", ErrAuthFailed, host.ID)
	}

	payload, meta, err := m.vault.Resolve(ctx, host.CredRef)
	if err != nil {
		return nil, host, fmt.Errorf("%w: resolve vault credential: %s", ErrAuthFailed, m.scrub(err.Error()))
	}

	authMethods, err := buildAuthMethods(meta.Kind, payload)
	if err != nil {
		return nil, host, fmt.Errorf("%w: %s", ErrAuthFailed, m.scrub(err.Error()))
	}

	username := strings.TrimSpace(host.Username)
	if username == "" {
		username = strings.TrimSpace(payload.Username)
	}
	if username == "" {
		username = "root"
	}
	port := host.Port
	if port <= 0 {
		port = 22
	}

	timeout := 10 * time.Second
	if dl, ok := ctx.Deadline(); ok {
		if rem := time.Until(dl); rem > 0 && rem < timeout {
			timeout = rem
		}
	}

	var hostKeyErr error
	cfg := &gossh.ClientConfig{
		User:    username,
		Auth:    authMethods,
		Timeout: timeout,
		HostKeyCallback: func(_ string, _ net.Addr, key gossh.PublicKey) error {
			fp := gossh.FingerprintSHA256(key)
			if strings.TrimSpace(host.HostKeyFP) != "" {
				if fp != strings.TrimSpace(host.HostKeyFP) {
					hostKeyErr = fmt.Errorf("%w: expected %s, got %s", ErrHostKeyMismatch, host.HostKeyFP, fp)
					return hostKeyErr
				}
				return nil
			}
			// TOFU on first successful handshake
			host.HostKeyFP = fp
			if m.store != nil {
				_ = m.store.UpdateHostKeyFP(context.Background(), host.ID, fp)
			}
			return nil
		},
	}

	addr := net.JoinHostPort(strings.TrimSpace(host.Host), strconv.Itoa(port))
	dialer := &net.Dialer{Timeout: timeout}
	rawConn, err := dialer.DialContext(ctx, "tcp", addr)
	if err != nil {
		msg := m.scrub(err.Error())
		m.logEvent(ctx, host.ID, "system", "error", "ssh.dialer", fmt.Sprintf("SSH TCP dial failed for %s (%s): %s", host.Name, addr, msg), nil)
		return nil, host, fmt.Errorf("dial ssh %s: %s", addr, msg)
	}

	c, chans, reqs, err := gossh.NewClientConn(rawConn, addr, cfg)
	if err != nil {
		_ = rawConn.Close()
		if hostKeyErr != nil {
			m.logEvent(ctx, host.ID, "alert", "error", "ssh.dialer", hostKeyErr.Error(), nil)
			return nil, host, hostKeyErr
		}
		errMsg := m.scrub(err.Error())
		if isAuthError(errMsg) {
			m.logEvent(ctx, host.ID, "alert", "error", "ssh.auth", fmt.Sprintf("SSH authentication failed for %s (%s)", host.Name, host.CredRef), nil)
			return nil, host, fmt.Errorf("%w: %s", ErrAuthFailed, errMsg)
		}
		m.logEvent(ctx, host.ID, "alert", "error", "ssh.dialer", fmt.Sprintf("SSH handshake failed for %s: %s", host.Name, errMsg), nil)
		return nil, host, fmt.Errorf("ssh handshake %s: %s", addr, errMsg)
	}

	client := gossh.NewClient(c, chans, reqs)
	kaCtx, cancelKA := context.WithCancel(context.Background())
	pc := &pooledClient{
		hostID:   host.ID,
		client:   client,
		cancelKA: cancelKA,
	}

	m.mu.Lock()
	if old, ok := m.clients[host.ID]; ok && old != nil && !old.closed.Load() {
		m.mu.Unlock()
		cancelKA()
		_ = client.Close()
		return old.client, host, nil
	}
	m.clients[host.ID] = pc
	m.mu.Unlock()

	go m.watchClient(kaCtx, pc)
	return client, host, nil
}

func (m *Manager) watchClient(ctx context.Context, pc *pooledClient) {
	interval := m.keepaliveInterval()
	ticker := time.NewTicker(interval)
	defer ticker.Stop()

	waitCh := make(chan error, 1)
	go func() {
		waitCh <- pc.client.Wait()
	}()

	for {
		select {
		case <-ctx.Done():
			return
		case err := <-waitCh:
			m.handleClientDrop(pc, err)
			return
		case <-ticker.C:
			if pc.closed.Load() {
				return
			}
			_, _, err := pc.client.SendRequest("keepalive@openssh.com", true, nil)
			if err != nil {
				_ = pc.client.Close()
				m.handleClientDrop(pc, err)
				return
			}
		}
	}
}

func (m *Manager) handleClientDrop(pc *pooledClient, cause error) {
	if !pc.closed.CompareAndSwap(false, true) {
		return
	}
	pc.cancelKA()

	m.mu.Lock()
	if cur, ok := m.clients[pc.hostID]; ok && cur == pc {
		delete(m.clients, pc.hostID)
	}
	var droppedSess *PTYSession
	if sid, ok := m.hostSessions[pc.hostID]; ok {
		if s, ok := m.sessions[sid]; ok && s.client == pc.client {
			droppedSess = s
			delete(m.hostSessions, pc.hostID)
			delete(m.sessions, sid)
		}
	}
	m.mu.Unlock()

	if droppedSess != nil {
		reason := "connection closed"
		if cause != nil {
			reason = m.scrub(cause.Error())
		}
		droppedSess.markDisconnected(reason)
	}
}

func buildAuthMethods(kind string, payload vault.SecretPayload) ([]gossh.AuthMethod, error) {
	secret := payload.Secret
	isKey := kind == vault.KindSSHPrivateKey || strings.Contains(secret, "-----BEGIN ")
	if isKey {
		var (
			signer gossh.Signer
			err    error
		)
		if strings.TrimSpace(payload.Passphrase) != "" {
			signer, err = gossh.ParsePrivateKeyWithPassphrase([]byte(secret), []byte(payload.Passphrase))
		} else {
			signer, err = gossh.ParsePrivateKey([]byte(secret))
		}
		if err != nil {
			return nil, fmt.Errorf("parse private key: %w", err)
		}
		return []gossh.AuthMethod{gossh.PublicKeys(signer)}, nil
	}
	if secret == "" {
		return nil, errors.New("empty ssh password secret")
	}
	return []gossh.AuthMethod{
		gossh.Password(secret),
		gossh.KeyboardInteractive(func(_, _ string, questions []string, _ []bool) ([]string, error) {
			ans := make([]string, len(questions))
			for i := range questions {
				ans[i] = secret
			}
			return ans, nil
		}),
	}, nil
}

func isAuthError(msg string) bool {
	low := strings.ToLower(msg)
	return strings.Contains(low, "unable to authenticate") ||
		strings.Contains(low, "no supported methods remain") ||
		strings.Contains(low, "permission denied")
}

// CloseHostClient closes the pooled SSH client for a host (and any attached PTY sessions).
func (m *Manager) CloseHostClient(hostID string) {
	m.mu.Lock()
	pc := m.clients[hostID]
	delete(m.clients, hostID)
	m.mu.Unlock()
	if pc != nil {
		pc.closed.Store(true)
		pc.cancelKA()
		_ = pc.client.Close()
	}
	_ = m.CloseHostSessions(hostID)
}

// CloseAll tears down all active PTY sessions and SSH client connections cleanly.
func (m *Manager) CloseAll() error {
	m.mu.Lock()
	sessions := make([]*PTYSession, 0, len(m.sessions))
	for _, s := range m.sessions {
		sessions = append(sessions, s)
	}
	clients := make([]*pooledClient, 0, len(m.clients))
	for _, c := range m.clients {
		clients = append(clients, c)
	}
	m.sessions = make(map[string]*PTYSession)
	m.hostSessions = make(map[string]string)
	m.clients = make(map[string]*pooledClient)
	m.mu.Unlock()

	for _, s := range sessions {
		s.closeNow("manager shutdown")
	}
	for _, c := range clients {
		c.closed.Store(true)
		c.cancelKA()
		_ = c.client.Close()
	}
	return nil
}
