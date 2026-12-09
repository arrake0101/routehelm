package ssh

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	gossh "golang.org/x/crypto/ssh"
)

type SessionSnapshot struct {
	SessionID  string `json:"sessionId"`
	HostID     string `json:"hostId"`
	HostName   string `json:"hostName"`
	State      string `json:"state"`
	Reused     bool   `json:"reused"`
	Scrollback string `json:"scrollback"`
	Seq        uint64 `json:"seq"`
	Cols       int    `json:"cols"`
	Rows       int    `json:"rows"`
	Error      string `json:"error,omitempty"`
}

type ActiveSessionInfo struct {
	SessionID string `json:"sessionId"`
	HostID    string `json:"hostId"`
	HostName  string `json:"hostName"`
	Kind      string `json:"kind"`
	State     string `json:"state"`
	CreatedAt string `json:"createdAt"`
	Cols      int    `json:"cols"`
	Rows      int    `json:"rows"`
}

type StreamChunk struct {
	Type      string `json:"type"` // "data" | "state"
	SessionID string `json:"sessionId"`
	HostID    string `json:"hostId"`
	Data      string `json:"data,omitempty"`
	State     string `json:"state,omitempty"`
	Error     string `json:"error,omitempty"`
	Seq       uint64 `json:"seq,omitempty"`
}

// utf8RingBuffer keeps the most recent max bytes of PTY output.
// Until it first fills, buf grows by append; afterwards it is a fixed-size
// circular buffer (start marks the oldest byte), so steady-state writes do not
// allocate. String() trims a leading partial rune once data has been dropped.
type utf8RingBuffer struct {
	mu      sync.Mutex
	buf     []byte
	max     int
	start   int
	wrapped bool
}

func newUTF8RingBuffer(max int) *utf8RingBuffer {
	if max <= 0 {
		max = 256 * 1024
	}
	return &utf8RingBuffer{max: max}
}

func (r *utf8RingBuffer) Write(p []byte) {
	if len(p) == 0 {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()

	if len(p) >= r.max {
		if cap(r.buf) < r.max {
			r.buf = make([]byte, r.max)
		}
		r.buf = r.buf[:r.max]
		copy(r.buf, p[len(p)-r.max:])
		r.start = 0
		r.wrapped = true
		return
	}
	if !r.wrapped {
		if len(r.buf)+len(p) <= r.max {
			r.buf = append(r.buf, p...)
			return
		}
		// First overflow: switch to a fixed max-sized circular buffer.
		full := make([]byte, r.max)
		excess := len(r.buf) + len(p) - r.max
		n := copy(full, r.buf[excess:])
		copy(full[n:], p)
		r.buf = full
		r.start = 0
		r.wrapped = true
		return
	}
	// Circular overwrite of the oldest len(p) bytes.
	n := copy(r.buf[r.start:], p)
	if n < len(p) {
		copy(r.buf, p[n:])
	}
	r.start = (r.start + len(p)) % r.max
}

func (r *utf8RingBuffer) String() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	if !r.wrapped {
		return strings.ToValidUTF8(string(r.buf), "")
	}
	ordered := string(r.buf[r.start:]) + string(r.buf[:r.start])
	for len(ordered) > 0 && !utf8.RuneStart(ordered[0]) {
		ordered = ordered[1:]
	}
	return strings.ToValidUTF8(ordered, "")
}

type PTYSession struct {
	ID        string
	HostID    string
	HostName  string
	CreatedAt string

	mgr     *Manager
	client  *gossh.Client
	sshSess *gossh.Session
	stdin   io.WriteCloser
	scroll  *utf8RingBuffer

	mu      sync.Mutex
	writeMu sync.Mutex
	state   string
	cols   int
	rows   int
	seq    uint64
	subs   map[uint64]chan StreamChunk
	nextID uint64
	closed bool
}

func (s *PTYSession) appendOutput(chunk []byte) {
	if len(chunk) == 0 {
		return
	}
	s.scroll.Write(chunk)
	text := strings.ToValidUTF8(string(chunk), "\ufffd")

	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return
	}
	s.seq++
	msg := StreamChunk{
		Type:      "data",
		SessionID: s.ID,
		HostID:    s.HostID,
		Data:      text,
		Seq:       s.seq,
	}
	for _, ch := range s.subs {
		select {
		case ch <- msg:
		default:
		}
	}
	s.mu.Unlock()

	s.mgr.emit("ssh:data", msg)
}

func (s *PTYSession) markDisconnected(reason string) {
	scrubbedErr := s.mgr.scrub(reason)
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return
	}
	s.closed = true
	s.state = "disconnected"
	msg := StreamChunk{
		Type:      "state",
		SessionID: s.ID,
		HostID:    s.HostID,
		State:     "disconnected",
		Error:     scrubbedErr,
	}
	for id, ch := range s.subs {
		select {
		case ch <- msg:
		default:
		}
		delete(s.subs, id)
		close(ch)
	}
	s.mu.Unlock()

	s.mgr.emit("ssh:state", msg)
	s.mgr.emit("ssh:data", msg)
}

func (s *PTYSession) closeNow(reason string) {
	s.markDisconnected(reason)
	s.writeMu.Lock()
	if s.stdin != nil {
		_ = s.stdin.Close()
	}
	s.writeMu.Unlock()
	if s.sshSess != nil {
		_ = s.sshSess.Close()
	}
}

func (m *Manager) OpenOrAttachPTY(ctx context.Context, hostID string, cols, rows int) (SessionSnapshot, error) {
	if cols <= 0 {
		cols = 100
	}
	if rows <= 0 {
		rows = 30
	}

	m.mu.RLock()
	if sid, ok := m.hostSessions[hostID]; ok {
		if existing, ok := m.sessions[sid]; ok {
			existing.mu.Lock()
			st := existing.state
			seq := existing.seq
			c, r := existing.cols, existing.rows
			closed := existing.closed
			existing.mu.Unlock()
			if !closed && st == "connected" {
				m.mu.RUnlock()
				return SessionSnapshot{
					SessionID:  existing.ID,
					HostID:     existing.HostID,
					HostName:   existing.HostName,
					State:      st,
					Reused:     true,
					Scrollback: existing.scroll.String(),
					Seq:        seq,
					Cols:       c,
					Rows:       r,
				}, nil
			}
		}
	}
	m.mu.RUnlock()

	client, host, err := m.GetOrDialClient(ctx, hostID)
	if err != nil {
		state := "disconnected"
		if errors.Is(err, ErrAuthFailed) {
			state = "auth_failed"
		}
		m.emit("ssh:state", StreamChunk{
			Type:   "state",
			HostID: hostID,
			State:  state,
			Error:  m.scrub(err.Error()),
		})
		return SessionSnapshot{
			HostID: hostID,
			State:  state,
			Error:  m.scrub(err.Error()),
		}, err
	}

	sshSess, err := client.NewSession()
	if err != nil {
		// Pooled client might have gone stale; evict only this stale client and retry once with a fresh dial
		m.evictStaleClient(hostID, client, "ssh session init failed")
		client, host, err = m.GetOrDialClient(ctx, hostID)
		if err != nil {
			state := "disconnected"
			if errors.Is(err, ErrAuthFailed) {
				state = "auth_failed"
			}
			return SessionSnapshot{HostID: hostID, State: state, Error: m.scrub(err.Error())}, err
		}
		sshSess, err = client.NewSession()
		if err != nil {
			if isClosedTransportErr(err) {
				m.evictStaleClient(hostID, client, "ssh session retry init failed: "+err.Error())
				err = fmt.Errorf("%w: %s", ErrConnectionLost, m.scrub(err.Error()))
			}
			return SessionSnapshot{HostID: hostID, State: "disconnected", Error: m.scrub(err.Error())}, err
		}
	}

	wrapPTYSetupErr := func(op string, err error) error {
		_ = sshSess.Close()
		if isClosedTransportErr(err) {
			m.evictStaleClient(hostID, client, op+": "+err.Error())
			return fmt.Errorf("%w: %s: %s", ErrConnectionLost, op, m.scrub(err.Error()))
		}
		return fmt.Errorf("%s: %s", op, m.scrub(err.Error()))
	}

	modes := gossh.TerminalModes{
		gossh.ECHO:          1,
		gossh.TTY_OP_ISPEED: 14400,
		gossh.TTY_OP_OSPEED: 14400,
	}
	if err := sshSess.RequestPty("xterm-256color", rows, cols, modes); err != nil {
		return SessionSnapshot{}, wrapPTYSetupErr("request pty", err)
	}
	stdin, err := sshSess.StdinPipe()
	if err != nil {
		return SessionSnapshot{}, wrapPTYSetupErr("stdin pipe", err)
	}
	stdout, err := sshSess.StdoutPipe()
	if err != nil {
		return SessionSnapshot{}, wrapPTYSetupErr("stdout pipe", err)
	}
	stderr, err := sshSess.StderrPipe()
	if err != nil {
		return SessionSnapshot{}, wrapPTYSetupErr("stderr pipe", err)
	}
	if err := sshSess.Shell(); err != nil {
		return SessionSnapshot{}, wrapPTYSetupErr("start shell", err)
	}

	ptySess := &PTYSession{
		ID:        "pty_" + uuid.NewString()[:12],
		HostID:    host.ID,
		HostName:  host.Name,
		CreatedAt: time.Now().UTC().Format(time.RFC3339),
		mgr:       m,
		client:    client,
		sshSess:   sshSess,
		stdin:     stdin,
		scroll:    newUTF8RingBuffer(m.scrollbackBytesLimit()),
		state:     "connected",
		cols:      cols,
		rows:      rows,
		subs:      make(map[uint64]chan StreamChunk),
	}

	m.mu.Lock()
	if sid, ok := m.hostSessions[host.ID]; ok {
		if existing, ok2 := m.sessions[sid]; ok2 && existing != nil {
			existing.mu.Lock()
			st := existing.state
			seq := existing.seq
			c, r := existing.cols, existing.rows
			closed := existing.closed
			existing.mu.Unlock()
			if !closed && st == "connected" {
				m.mu.Unlock()
				_ = stdin.Close()
				_ = sshSess.Close()
				return SessionSnapshot{
					SessionID:  existing.ID,
					HostID:     existing.HostID,
					HostName:   existing.HostName,
					State:      st,
					Reused:     true,
					Scrollback: existing.scroll.String(),
					Seq:        seq,
					Cols:       c,
					Rows:       r,
				}, nil
			}
		}
	}
	m.sessions[ptySess.ID] = ptySess
	m.hostSessions[host.ID] = ptySess.ID
	m.mu.Unlock()

	m.emit("ssh:state", StreamChunk{
		Type:      "state",
		SessionID: ptySess.ID,
		HostID:    host.ID,
		State:     "connected",
	})
	m.logEvent(ctx, host.ID, "system", "info", "ssh.pty", fmt.Sprintf("Opened SSH PTY session %s for %s", ptySess.ID, host.Name), nil)

	var wg sync.WaitGroup
	wg.Add(2)
	readLoop := func(r io.Reader) {
		defer wg.Done()
		buf := make([]byte, 8192)
		for {
			n, rerr := r.Read(buf)
			if n > 0 {
				ptySess.appendOutput(buf[:n])
			}
			if rerr != nil {
				return
			}
		}
	}
	go readLoop(stdout)
	go readLoop(stderr)

	go func() {
		werr := sshSess.Wait()
		wg.Wait()
		m.touchPooledClient(host.ID, client)
		m.mu.Lock()
		if cur, ok := m.hostSessions[host.ID]; ok && cur == ptySess.ID {
			delete(m.hostSessions, host.ID)
		}
		delete(m.sessions, ptySess.ID)
		m.mu.Unlock()
		reason := "shell exited"
		if werr != nil {
			reason = m.scrub(werr.Error())
		}
		ptySess.markDisconnected(reason)
	}()

	return SessionSnapshot{
		SessionID:  ptySess.ID,
		HostID:     ptySess.HostID,
		HostName:   ptySess.HostName,
		State:      "connected",
		Reused:     false,
		Scrollback: "",
		Seq:        0,
		Cols:       cols,
		Rows:       rows,
	}, nil
}

func (m *Manager) getSession(sessionID string) (*PTYSession, error) {
	m.mu.RLock()
	s, ok := m.sessions[sessionID]
	m.mu.RUnlock()
	if !ok || s == nil {
		return nil, fmt.Errorf("%w: %s", ErrSessionNotFound, sessionID)
	}
	return s, nil
}

func isClosedSessionErr(s *PTYSession, err error) bool {
	if s != nil {
		s.mu.Lock()
		closed := s.closed
		mgr := s.mgr
		hostID := s.HostID
		client := s.client
		s.mu.Unlock()
		if closed {
			return true
		}
		if mgr != nil && mgr.isClientClosedOrReplaced(hostID, client) {
			return true
		}
	}
	return isClosedTransportErr(err)
}

func (m *Manager) evictDeadSession(s *PTYSession, reason string) {
	if s == nil {
		return
	}
	m.mu.Lock()
	if cur, ok := m.sessions[s.ID]; ok && cur == s {
		delete(m.sessions, s.ID)
	}
	if curSID, ok := m.hostSessions[s.HostID]; ok && curSID == s.ID {
		delete(m.hostSessions, s.HostID)
	}
	m.mu.Unlock()
	s.closeNow(reason)
}

func (m *Manager) SendInput(sessionID, data string) error {
	s, err := m.getSession(sessionID)
	if err != nil {
		return err
	}
	s.mu.Lock()
	closed := s.closed
	stdin := s.stdin
	s.mu.Unlock()
	if closed || stdin == nil {
		return fmt.Errorf("%w: session %s is disconnected", ErrSessionNotFound, sessionID)
	}
	s.writeMu.Lock()
	_, err = io.WriteString(stdin, data)
	s.writeMu.Unlock()
	if err != nil && isClosedSessionErr(s, err) {
		reason := m.scrub(err.Error())
		if isClosedTransportErr(err) {
			m.evictStaleClient(s.HostID, s.client, reason)
		} else {
			m.evictDeadSession(s, reason)
		}
		return fmt.Errorf("%w: session %s closed: %s", ErrSessionNotFound, sessionID, reason)
	}
	return err
}

func (m *Manager) ResizePTY(sessionID string, cols, rows int) error {
	if cols <= 0 || rows <= 0 {
		return fmt.Errorf("%w: cols and rows must be positive", ErrInvalidInput)
	}
	s, err := m.getSession(sessionID)
	if err != nil {
		return err
	}
	s.mu.Lock()
	closed := s.closed
	s.cols = cols
	s.rows = rows
	s.mu.Unlock()
	if closed {
		return fmt.Errorf("%w: session %s is disconnected", ErrSessionNotFound, sessionID)
	}
	if err := s.sshSess.WindowChange(rows, cols); err != nil {
		if isClosedSessionErr(s, err) {
			reason := m.scrub(err.Error())
			if isClosedTransportErr(err) {
				m.evictStaleClient(s.HostID, s.client, reason)
			} else {
				m.evictDeadSession(s, reason)
			}
			return fmt.Errorf("%w: session %s closed: %s", ErrSessionNotFound, sessionID, reason)
		}
		return err
	}
	return nil
}

func (m *Manager) GetScrollback(sessionID string) (string, error) {
	s, err := m.getSession(sessionID)
	if err != nil {
		return "", err
	}
	return s.scroll.String(), nil
}

func (m *Manager) GetScrollbackWithSeq(sessionID string) (scrollback, hostID string, seq uint64, err error) {
	s, err := m.getSession(sessionID)
	if err != nil {
		return "", "", 0, err
	}
	s.mu.Lock()
	seq = s.seq
	hostID = s.HostID
	s.mu.Unlock()
	return s.scroll.String(), hostID, seq, nil
}

func (m *Manager) SubscribeSession(sessionID string) (<-chan StreamChunk, func(), error) {
	s, err := m.getSession(sessionID)
	if err != nil {
		return nil, nil, err
	}
	ch := make(chan StreamChunk, 128)
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return nil, nil, fmt.Errorf("%w: session %s is disconnected", ErrSessionNotFound, sessionID)
	}
	id := s.nextID
	s.nextID++
	s.subs[id] = ch
	s.mu.Unlock()
	var unsubOnce sync.Once
	return ch, func() {
		unsubOnce.Do(func() {
			s.mu.Lock()
			if existing, ok := s.subs[id]; ok {
				delete(s.subs, id)
				close(existing)
			}
			s.mu.Unlock()
		})
	}, nil
}

func (m *Manager) CloseSession(sessionID string) error {
	m.mu.Lock()
	s, ok := m.sessions[sessionID]
	if ok {
		delete(m.sessions, sessionID)
		if cur, ok2 := m.hostSessions[s.HostID]; ok2 && cur == sessionID {
			delete(m.hostSessions, s.HostID)
		}
	}
	m.mu.Unlock()
	if !ok || s == nil {
		return nil
	}
	s.closeNow("closed by user")
	m.logEvent(context.Background(), s.HostID, "system", "info", "ssh.pty", fmt.Sprintf("Closed SSH PTY session %s", s.ID), nil)
	return nil
}

func (m *Manager) CloseHostSessions(hostID string) error {
	m.mu.Lock()
	var toClose []*PTYSession
	for sid, s := range m.sessions {
		if s.HostID == hostID {
			toClose = append(toClose, s)
			delete(m.sessions, sid)
		}
	}
	delete(m.hostSessions, hostID)
	m.mu.Unlock()

	for _, s := range toClose {
		s.closeNow("host disconnected")
	}
	return nil
}

func (m *Manager) ListActiveSessions() []ActiveSessionInfo {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]ActiveSessionInfo, 0, len(m.sessions))
	for _, s := range m.sessions {
		s.mu.Lock()
		if !s.closed && s.state == "connected" {
			out = append(out, ActiveSessionInfo{
				SessionID: s.ID,
				HostID:    s.HostID,
				HostName:  s.HostName,
				Kind:      "SSH",
				State:     s.state,
				CreatedAt: s.CreatedAt,
				Cols:      s.cols,
				Rows:      s.rows,
			})
		}
		s.mu.Unlock()
	}
	return out
}

func (m *Manager) ActiveSSHSessions() int {
	return len(m.ListActiveSessions())
}

// ScrubForAgent redacts any registered Vault secrets or token patterns from terminal excerpts before Agent handoff.
func (m *Manager) ScrubForAgent(text string) string {
	return m.scrub(text)
}
