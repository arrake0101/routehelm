package proxyservice

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"routehelm/internal/lazyre"
)

const (
	defaultLogRingCap       = 500
	defaultWatchdogInterval = 2 * time.Second
	defaultGraceMs          = 2000
	maxGraceMs              = 10000
)

var (
	ansiEscapeRe     = lazyre.Regexp{Pattern: `\x1b\[[0-9;?]*[ -/]*[@-~]`}
	bearerSecretRe   = lazyre.Regexp{Pattern: `(?i)(authorization\s*:\s*bearer\s+|bearer\s+)([a-z0-9._~+/=-]{8,})`}
	kvSecretRe       = lazyre.Regexp{Pattern: `(?i)\b(password|secret|token|uuid|private_key|auth_str|pre_shared_key)\s*([=:])\s*([^\s"',;}\]]+)`}
	urlCredsSecretRe = lazyre.Regexp{Pattern: `([a-zA-Z][a-zA-Z0-9+.-]*://[^/\s:@]+):([^/\s@]+)@`}
)

// ServerConfig configures the local IPC core service daemon.
type ServerConfig struct {
	IPCAddr          string
	TokenPath        string
	Token            string
	WatchdogInterval time.Duration
	VerifyBinaryFn   func(ctx context.Context, path string) error
	IsOwnerAliveFn   func(pid int) bool
}

type managedChild struct {
	cmd       *exec.Cmd
	pid       int
	ownerPID  int
	startedAt time.Time
	doneCh    chan struct{}
	stopWatch context.CancelFunc
	waitErr   error
	waitOnce  sync.Once
	ioWG      sync.WaitGroup
}

// logRing is a fixed-capacity circular buffer of the most recent log entries.
// entries grows by append until it reaches cap, then head marks the oldest slot.
type logRing struct {
	mu      sync.Mutex
	entries []LogEntry
	head    int
	cap     int
	nextSeq uint64
}

func newLogRing(capacity int) *logRing {
	if capacity <= 0 {
		capacity = defaultLogRingCap
	}
	return &logRing{cap: capacity}
}

func (r *logRing) Append(level, payload string) LogEntry {
	clean := scrubLogLine(payload)
	r.mu.Lock()
	defer r.mu.Unlock()
	r.nextSeq++
	entry := LogEntry{
		Seq:       r.nextSeq,
		Timestamp: time.Now().UTC().Format(time.RFC3339),
		Level:     normalizeLogLevel(level),
		Payload:   clean,
	}
	if len(r.entries) < r.cap {
		r.entries = append(r.entries, entry)
	} else {
		r.entries[r.head] = entry
		r.head = (r.head + 1) % r.cap
	}
	return entry
}

func (r *logRing) Since(since uint64) ([]LogEntry, uint64) {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]LogEntry, 0, len(r.entries))
	for i := range r.entries {
		e := r.entries[(r.head+i)%len(r.entries)]
		if e.Seq > since {
			out = append(out, e)
		}
	}
	return out, r.nextSeq
}

// Server hosts the HTTP-over-IPC daemon managing a single validated sing-box process.
type Server struct {
	ipcAddr          string
	tokenPath        string
	token            string
	watchdogInterval time.Duration
	verifyBinaryFn   func(ctx context.Context, path string) error
	isOwnerAliveFn   func(pid int) bool

	srvMu       sync.Mutex
	ln          net.Listener
	conns       map[net.Conn]struct{}
	connWG      sync.WaitGroup
	closing     bool
	shutdownCtx context.Context
	shutdownFn  context.CancelFunc

	logs *logRing

	opMu          sync.Mutex
	mu            sync.RWMutex
	child         *managedChild
	lastExitError string
	lastExitAt    string
}

// NewServer initializes a new core service Server with ensured IPC token.
func NewServer(cfg ServerConfig) (*Server, error) {
	ipcAddr := strings.TrimSpace(cfg.IPCAddr)
	if ipcAddr == "" {
		ipcAddr = DefaultIPCAddr()
	}
	tokenPath := strings.TrimSpace(cfg.TokenPath)
	if tokenPath == "" {
		tokenPath = DefaultTokenPath()
	}
	tok := strings.TrimSpace(cfg.Token)
	if tok == "" {
		var err error
		tok, err = EnsureToken(tokenPath)
		if err != nil {
			return nil, err
		}
	}
	interval := cfg.WatchdogInterval
	if interval <= 0 {
		interval = defaultWatchdogInterval
	}
	aliveFn := cfg.IsOwnerAliveFn
	if aliveFn == nil {
		aliveFn = isProcessAlive
	}

	shutdownCtx, shutdownFn := context.WithCancel(context.Background())
	s := &Server{
		ipcAddr:          ipcAddr,
		tokenPath:        tokenPath,
		token:            tok,
		watchdogInterval: interval,
		verifyBinaryFn:   cfg.VerifyBinaryFn,
		isOwnerAliveFn:   aliveFn,
		conns:            make(map[net.Conn]struct{}),
		shutdownCtx:      shutdownCtx,
		shutdownFn:       shutdownFn,
		logs:             newLogRing(defaultLogRingCap),
	}
	return s, nil
}

// Token returns the active IPC authentication token.
func (s *Server) Token() string {
	return s.token
}

// Start binds the IPC listener and begins serving until Shutdown is called.
func (s *Server) Start() error {
	ln, err := ListenIPC(s.ipcAddr)
	if err != nil {
		return err
	}
	s.srvMu.Lock()
	s.ln = ln
	s.closing = false
	s.srvMu.Unlock()

	return s.serve(ln)
}

// StartAsync binds the IPC listener and serves in a background goroutine.
func (s *Server) StartAsync() error {
	ln, err := ListenIPC(s.ipcAddr)
	if err != nil {
		return err
	}
	s.srvMu.Lock()
	s.ln = ln
	s.closing = false
	s.srvMu.Unlock()

	go func() {
		_ = s.serve(ln)
	}()
	return nil
}

func (s *Server) serve(ln net.Listener) error {
	for {
		conn, err := ln.Accept()
		if err != nil {
			s.srvMu.Lock()
			closing := s.closing
			s.srvMu.Unlock()
			if closing || errors.Is(err, net.ErrClosed) {
				return nil
			}
			return err
		}

		s.srvMu.Lock()
		if s.closing {
			s.srvMu.Unlock()
			_ = conn.Close()
			return nil
		}
		s.conns[conn] = struct{}{}
		s.connWG.Add(1)
		s.srvMu.Unlock()

		go func(c net.Conn) {
			defer s.connWG.Done()
			defer s.untrackAndCloseConn(c)
			defer func() {
				if r := recover(); r != nil {
					if s.logs != nil {
						s.logs.Append("ERROR", fmt.Sprintf("ipc connection handler panic recovered: %v", r))
					}
				}
			}()
			s.serveConn(c)
		}(conn)
	}
}

func (s *Server) untrackAndCloseConn(conn net.Conn) {
	s.srvMu.Lock()
	delete(s.conns, conn)
	s.srvMu.Unlock()
	_ = conn.Close()
}

func (s *Server) closeActiveConns() {
	s.srvMu.Lock()
	active := make([]net.Conn, 0, len(s.conns))
	for c := range s.conns {
		active = append(active, c)
	}
	s.srvMu.Unlock()
	for _, c := range active {
		_ = c.Close()
	}
}

// Shutdown gracefully stops any running sing-box child and closes the IPC HTTP server.
func (s *Server) Shutdown(ctx context.Context) error {
	if ctx == nil {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
	}
	s.shutdownFn()
	s.stopCurrentChild(defaultGraceMs)

	s.srvMu.Lock()
	s.closing = true
	ln := s.ln
	s.ln = nil
	s.srvMu.Unlock()

	if ln != nil {
		_ = ln.Close()
	}

	done := make(chan struct{})
	go func() {
		s.connWG.Wait()
		close(done)
	}()

	select {
	case <-done:
		return nil
	case <-ctx.Done():
		s.closeActiveConns()
		return ctx.Err()
	}
}

func (s *Server) serveConn(conn net.Conn) {
	br := bufio.NewReaderSize(conn, 4096)
	req, err := readIPCRequest(conn, br, ipcMaxRequestBody)
	if err != nil {
		if errors.Is(err, io.EOF) || errors.Is(err, net.ErrClosed) {
			return
		}
		if errors.Is(err, errBodyTooLarge) {
			writeIPCJSONError(conn, statusPayloadTooLarge, "payload_too_large", err.Error())
			return
		}
		writeIPCJSONError(conn, statusBadRequest, "bad_request", err.Error())
		return
	}

	var handler func(net.Conn, *ipcHTTPRequest)
	switch req.Path {
	case "/v1/health":
		handler = s.handleHealth
	case "/v1/start":
		handler = s.handleStart
	case "/v1/stop":
		handler = s.handleStop
	case "/v1/logs":
		handler = s.handleLogs
	default:
		writeIPCJSONError(conn, statusNotFound, "not_found", "not found")
		return
	}

	got := strings.TrimSpace(req.Header(HeaderToken))
	if !constantTimeTokenMatch(got, s.token) {
		writeIPCJSONError(conn, statusUnauthorized, "unauthorized", "invalid or missing service token")
		return
	}
	handler(conn, req)
}

func (s *Server) handleHealth(conn net.Conn, r *ipcHTTPRequest) {
	if r.Method != httpMethodGet {
		writeIPCJSONError(conn, statusMethodNotAllowed, "method_not_allowed", "use GET")
		return
	}
	s.mu.RLock()
	ch := s.child
	lastErr := s.lastExitError
	lastAt := s.lastExitAt
	s.mu.RUnlock()

	resp := HealthResponse{
		OK:            true,
		Version:       ServiceVersion,
		PID:           os.Getpid(),
		LastExitError: lastErr,
		LastExitAt:    lastAt,
	}
	if ch != nil {
		resp.Running = true
		resp.ChildPID = ch.pid
		resp.OwnerPID = ch.ownerPID
		resp.StartedAt = ch.startedAt.Format(time.RFC3339)
	}
	writeIPCJSON(conn, statusOK, resp)
}

func (s *Server) handleStart(conn net.Conn, r *ipcHTTPRequest) {
	if r.Method != httpMethodPost {
		writeIPCJSONError(conn, statusMethodNotAllowed, "method_not_allowed", "use POST")
		return
	}
	var req StartRequest
	if err := json.Unmarshal(r.Body, &req); err != nil {
		writeIPCJSONError(conn, statusBadRequest, "bad_json", err.Error())
		return
	}

	resolvedBin, err := ValidateSingBoxBinary(s.shutdownCtx, req.BinaryPath, s.verifyBinaryFn)
	if err != nil {
		writeIPCJSONError(conn, statusBadRequest, "invalid_binary", err.Error())
		return
	}
	resolvedCfg, err := ValidateRuntimeConfig(req.ConfigPath)
	if err != nil {
		writeIPCJSONError(conn, statusBadRequest, "invalid_config", err.Error())
		return
	}

	s.opMu.Lock()
	defer s.opMu.Unlock()

	s.stopCurrentChildLocked(clampGraceMs(req.GraceMs))

	cmd := exec.Command(resolvedBin, "run", "-c", resolvedCfg)
	cmd.Dir = filepath.Dir(resolvedBin)
	configureChildCmd(cmd)

	stdout, err := cmd.StdoutPipe()
	if err != nil {
		writeIPCJSONError(conn, statusInternalServerError, "pipe_error", err.Error())
		return
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		writeIPCJSONError(conn, statusInternalServerError, "pipe_error", err.Error())
		return
	}
	if err := cmd.Start(); err != nil {
		writeIPCJSONError(conn, statusInternalServerError, "start_failed", err.Error())
		return
	}

	watchCtx, stopWatch := context.WithCancel(context.Background())
	ch := &managedChild{
		cmd:       cmd,
		pid:       cmd.Process.Pid,
		ownerPID:  req.OwnerPID,
		startedAt: time.Now().UTC(),
		doneCh:    make(chan struct{}),
		stopWatch: stopWatch,
	}

	ch.ioWG.Add(2)
	go func() {
		defer ch.ioWG.Done()
		s.capturePipe(stdout, "INFO")
	}()
	go func() {
		defer ch.ioWG.Done()
		s.capturePipe(stderr, "WARN")
	}()

	s.mu.Lock()
	s.child = ch
	s.lastExitError = ""
	s.lastExitAt = ""
	s.mu.Unlock()

	go func() {
		werr := cmd.Wait()
		ch.ioWG.Wait()
		ch.waitOnce.Do(func() {
			ch.waitErr = werr
			close(ch.doneCh)
		})
		stopWatch()

		s.mu.Lock()
		if s.child == ch {
			s.child = nil
			s.lastExitAt = time.Now().UTC().Format(time.RFC3339)
			if werr != nil {
				s.lastExitError = scrubLogLine(werr.Error())
			} else {
				s.lastExitError = ""
			}
		}
		s.mu.Unlock()
	}()

	if req.OwnerPID > 0 {
		go s.runOwnerWatchdog(watchCtx, ch)
	}

	writeIPCJSON(conn, statusOK, StartResponse{
		OK:       true,
		ChildPID: ch.pid,
	})
}

func (s *Server) handleStop(conn net.Conn, r *ipcHTTPRequest) {
	if r.Method != httpMethodPost {
		writeIPCJSONError(conn, statusMethodNotAllowed, "method_not_allowed", "use POST")
		return
	}
	if len(r.Body) > ipcMaxStopBody {
		writeIPCJSONError(conn, statusPayloadTooLarge, "payload_too_large", "stop request body exceeds limit")
		return
	}
	var req StopRequest
	if len(strings.TrimSpace(string(r.Body))) > 0 {
		_ = json.Unmarshal(r.Body, &req)
	}
	s.stopCurrentChild(clampGraceMs(req.GraceMs))
	writeIPCJSON(conn, statusOK, StopResponse{OK: true})
}

func (s *Server) handleLogs(conn net.Conn, r *ipcHTTPRequest) {
	if r.Method != httpMethodGet {
		writeIPCJSONError(conn, statusMethodNotAllowed, "method_not_allowed", "use GET")
		return
	}
	var since uint64
	if raw := strings.TrimSpace(r.QueryParam("since")); raw != "" {
		if parsed, err := strconv.ParseUint(raw, 10, 64); err == nil {
			since = parsed
		}
	}
	entries, lastSeq := s.logs.Since(since)
	writeIPCJSON(conn, statusOK, LogsResponse{
		Entries: entries,
		LastSeq: lastSeq,
	})
}

func (s *Server) stopCurrentChild(graceMs int) {
	s.opMu.Lock()
	defer s.opMu.Unlock()
	s.stopCurrentChildLocked(graceMs)
}

func (s *Server) stopCurrentChildLocked(graceMs int) {
	s.mu.Lock()
	ch := s.child
	s.child = nil
	s.mu.Unlock()
	if ch == nil {
		return
	}
	ch.stopWatch()
	gracefulStopProcess(ch.cmd, ch.doneCh, time.Duration(clampGraceMs(graceMs))*time.Millisecond)
	<-ch.doneCh
}

func (s *Server) runOwnerWatchdog(ctx context.Context, ch *managedChild) {
	ticker := time.NewTicker(s.watchdogInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ch.doneCh:
			return
		case <-ticker.C:
			if !s.isOwnerAliveFn(ch.ownerPID) {
				s.logs.Append("WARN", fmt.Sprintf("owner pid %d exited unexpectedly; gracefully stopping sing-box", ch.ownerPID))
				s.opMu.Lock()
				s.mu.RLock()
				stillActive := s.child == ch
				s.mu.RUnlock()
				if stillActive {
					s.stopCurrentChildLocked(defaultGraceMs)
				}
				s.opMu.Unlock()
				return
			}
		}
	}
}

func (s *Server) capturePipe(r io.Reader, defaultLevel string) {
	scanner := bufio.NewScanner(r)
	scanner.Buffer(make([]byte, 4096), 256*1024)
	for scanner.Scan() {
		line := strings.TrimSpace(ansiEscapeRe.ReplaceAllString(scanner.Text(), ""))
		if line == "" {
			continue
		}
		level := detectLogLevel(line, defaultLevel)
		s.logs.Append(level, line)
	}
}

func clampGraceMs(ms int) int {
	if ms <= 0 {
		return defaultGraceMs
	}
	if ms > maxGraceMs {
		return maxGraceMs
	}
	return ms
}

func scrubLogLine(line string) string {
	out := ansiEscapeRe.ReplaceAllString(line, "")
	out = bearerSecretRe.ReplaceAllString(out, "${1}[REDACTED]")
	out = kvSecretRe.ReplaceAllString(out, "${1}${2}[REDACTED]")
	out = urlCredsSecretRe.ReplaceAllString(out, "${1}:[REDACTED]@")
	return out
}

func normalizeLogLevel(lv string) string {
	switch strings.ToUpper(strings.TrimSpace(lv)) {
	case "TRACE":
		return "TRACE"
	case "DEBUG":
		return "DEBUG"
	case "WARN", "WARNING":
		return "WARN"
	case "ERROR", "FATAL", "PANIC":
		return "ERROR"
	default:
		return "INFO"
	}
}

func detectLogLevel(line, fallback string) string {
	upper := strings.ToUpper(strings.TrimSpace(line))
	for _, tok := range []struct {
		prefix string
		level  string
	}{
		{"TRACE", "TRACE"},
		{"DEBUG", "DEBUG"},
		{"INFO", "INFO"},
		{"WARNING", "WARN"},
		{"WARN", "WARN"},
		{"ERROR", "ERROR"},
		{"FATAL", "ERROR"},
		{"PANIC", "ERROR"},
	} {
		if strings.HasPrefix(upper, tok.prefix) {
			rest := upper[len(tok.prefix):]
			if rest == "" || rest[0] == '[' || rest[0] == ' ' || rest[0] == ':' || rest[0] == '\t' {
				return tok.level
			}
		}
	}
	return normalizeLogLevel(fallback)
}
