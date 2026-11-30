package ssh

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/pkg/sftp"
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
	ErrInvalidInput    = errors.New("invalid ssh pty parameters")
	ErrConnectionLost  = errors.New("ssh connection lost")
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

func (m *Manager) Vault() *vault.Vault {
	if m == nil {
		return nil
	}
	return m.vault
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
	return m.getOrDialClientVisited(ctx, hostID, map[string]bool{})
}

func (m *Manager) getOrDialClientVisited(ctx context.Context, hostID string, visited map[string]bool) (*gossh.Client, store.HostRecord, error) {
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

	nextVisited := make(map[string]bool, len(visited)+1)
	for k, v := range visited {
		nextVisited[k] = v
	}
	nextVisited[hostID] = true

	return m.dialHost(ctx, host, nextVisited)
}

func (m *Manager) dialHost(ctx context.Context, host store.HostRecord, visited map[string]bool) (*gossh.Client, store.HostRecord, error) {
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

	dialHost := strings.TrimSpace(host.Host)
	if ip := net.ParseIP(strings.Trim(dialHost, "[]")); ip != nil {
		dialHost = ip.String()
	}
	addr := net.JoinHostPort(dialHost, strconv.Itoa(port))
	rawConn, err := m.dialRawTransport(ctx, host, addr, timeout, visited)
	if err != nil {
		msg := m.scrub(err.Error())
		m.logEvent(ctx, host.ID, "system", "error", "ssh.dialer", fmt.Sprintf("SSH TCP dial failed for %s (%s): %s", host.Name, addr, msg), nil)
		if errors.Is(err, ErrJumpCycle) || errors.Is(err, ErrInvalidRoute) {
			return nil, host, err
		}
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			return nil, host, fmt.Errorf("%w: dial ssh %s: %w", ErrConnectionLost, addr, err)
		}
		return nil, host, fmt.Errorf("%w: dial ssh %s: %s", ErrConnectionLost, addr, msg)
	}

	// Enforce hard handshake deadline + ctx.Done() closer so stalled sshd banners
	// cannot wedge gossh.NewClientConn or deadlock Deps.Close().
	handshakeDeadline := time.Now().Add(timeout)
	if dl, ok := ctx.Deadline(); ok && dl.Before(handshakeDeadline) {
		handshakeDeadline = dl
	}
	_ = rawConn.SetDeadline(handshakeDeadline)

	hsDone := make(chan struct{})
	go func() {
		select {
		case <-ctx.Done():
			_ = rawConn.Close()
		case <-hsDone:
		}
	}()
	c, chans, reqs, err := gossh.NewClientConn(rawConn, addr, cfg)
	close(hsDone)
	if err == nil {
		_ = rawConn.SetDeadline(time.Time{})
	}
	if err != nil {
		_ = rawConn.Close()
		if hostKeyErr != nil {
			m.logEvent(ctx, host.ID, "alert", "error", "ssh.dialer", hostKeyErr.Error(), nil)
			return nil, host, hostKeyErr
		}
		if ctx.Err() != nil {
			m.logEvent(ctx, host.ID, "alert", "error", "ssh.dialer", fmt.Sprintf("SSH handshake canceled for %s: %v", host.Name, ctx.Err()), nil)
			return nil, host, fmt.Errorf("%w: ssh handshake %s: %w", ErrConnectionLost, addr, ctx.Err())
		}
		errMsg := m.scrub(err.Error())
		if isAuthError(errMsg) {
			m.logEvent(ctx, host.ID, "alert", "error", "ssh.auth", fmt.Sprintf("SSH authentication failed for %s (%s)", host.Name, host.CredRef), nil)
			return nil, host, fmt.Errorf("%w: %s", ErrAuthFailed, errMsg)
		}
		m.logEvent(ctx, host.ID, "alert", "error", "ssh.dialer", fmt.Sprintf("SSH handshake failed for %s: %s", host.Name, errMsg), nil)
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			return nil, host, fmt.Errorf("%w: ssh handshake %s: %w", ErrConnectionLost, addr, err)
		}
		return nil, host, fmt.Errorf("%w: ssh handshake %s: %s", ErrConnectionLost, addr, errMsg)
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
			kaTimeout := 10 * time.Second
			if interval > 0 && interval < kaTimeout {
				kaTimeout = interval
			}
			if kaTimeout < 2*time.Second {
				kaTimeout = 2 * time.Second
			}
			kaCh := make(chan error, 1)
			go func() {
				_, _, err := pc.client.SendRequest("keepalive@openssh.com", true, nil)
				kaCh <- err
			}()
			timer := time.NewTimer(kaTimeout)
			select {
			case <-ctx.Done():
				timer.Stop()
				_ = pc.client.Close()
				return
			case err := <-kaCh:
				timer.Stop()
				if err != nil {
					_ = pc.client.Close()
					m.handleClientDrop(pc, err)
					return
				}
			case <-timer.C:
				_ = pc.client.Close()
				m.handleClientDrop(pc, fmt.Errorf("ssh keepalive timeout after %s", kaTimeout))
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

func isClosedTransportErr(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, io.EOF) ||
		errors.Is(err, io.ErrUnexpectedEOF) ||
		errors.Is(err, io.ErrClosedPipe) ||
		errors.Is(err, net.ErrClosed) ||
		errors.Is(err, sftp.ErrSSHFxConnectionLost) ||
		errors.Is(err, sftp.ErrSSHFxNoConnection) ||
		errors.Is(err, syscall.EPIPE) ||
		errors.Is(err, syscall.ECONNRESET) ||
		errors.Is(err, syscall.ECONNABORTED) ||
		errors.Is(err, syscall.ECONNREFUSED) ||
		errors.Is(err, syscall.ENOTCONN) ||
		errors.Is(err, syscall.ESHUTDOWN) ||
		errors.Is(err, syscall.Errno(10053)) || // WSAECONNABORTED
		errors.Is(err, syscall.Errno(10054)) || // WSAECONNRESET
		errors.Is(err, syscall.Errno(10057)) || // WSAENOTCONN
		errors.Is(err, syscall.Errno(10058)) || // WSAESHUTDOWN
		errors.Is(err, syscall.Errno(10060)) || // WSAETIMEDOUT
		errors.Is(err, syscall.Errno(10061)) || // WSAECONNREFUSED
		errors.Is(err, syscall.Errno(64)) || // ERROR_NETNAME_DELETED
		errors.Is(err, syscall.Errno(109)) || // ERROR_BROKEN_PIPE
		errors.Is(err, syscall.Errno(995)) || // ERROR_OPERATION_ABORTED
		errors.Is(err, syscall.Errno(1236)) { // ERROR_CONNECTION_ABORTED
		return true
	}
	var netOpErr *net.OpError
	if errors.As(err, &netOpErr) {
		return true
	}
	var exitMissing *gossh.ExitMissingError
	if errors.As(err, &exitMissing) {
		return true
	}
	low := strings.ToLower(err.Error())
	return strings.Contains(low, "eof") ||
		strings.Contains(low, "closed") ||
		strings.Contains(low, "broken pipe") ||
		strings.Contains(low, "connection reset") ||
		strings.Contains(low, "connection was aborted") ||
		strings.Contains(low, "connection aborted") ||
		strings.Contains(low, "connection lost") ||
		strings.Contains(low, "no connection") ||
		strings.Contains(low, "connection refused") ||
		strings.Contains(low, "wsasend") ||
		strings.Contains(low, "wsarecv") ||
		strings.Contains(low, "ssh: disconnect") ||
		strings.Contains(low, "network name is no longer available")
}

func (m *Manager) isClientClosedOrReplaced(hostID string, client *gossh.Client) bool {
	if client == nil {
		return true
	}
	m.mu.RLock()
	pc := m.clients[hostID]
	m.mu.RUnlock()
	return pc == nil || pc.client != client || pc.closed.Load()
}

func (m *Manager) evictStaleClient(hostID string, client *gossh.Client, reason string) {
	if client == nil {
		return
	}
	var evicted *pooledClient
	var toClose []*PTYSession

	m.mu.Lock()
	if cur, ok := m.clients[hostID]; ok && cur != nil && cur.client == client {
		delete(m.clients, hostID)
		evicted = cur
	}
	for sid, s := range m.sessions {
		if s.HostID == hostID && s.client == client {
			toClose = append(toClose, s)
			delete(m.sessions, sid)
			if curSID, ok := m.hostSessions[hostID]; ok && curSID == sid {
				delete(m.hostSessions, hostID)
			}
		}
	}
	m.mu.Unlock()

	if evicted != nil {
		evicted.closed.Store(true)
		evicted.cancelKA()
		_ = evicted.client.Close()
	}
	if reason == "" {
		reason = "connection closed"
	}
	for _, s := range toClose {
		s.closeNow(reason)
	}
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
