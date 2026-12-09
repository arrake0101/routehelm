package proxyservice

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"

	"routehelm/internal/lazyre"
	"strconv"
	"strings"
	"sync"
	"time"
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

	httpSrv *http.Server
	ln      net.Listener
	logs    *logRing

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

	s := &Server{
		ipcAddr:          ipcAddr,
		tokenPath:        tokenPath,
		token:            tok,
		watchdogInterval: interval,
		verifyBinaryFn:   cfg.VerifyBinaryFn,
		isOwnerAliveFn:   aliveFn,
		logs:             newLogRing(defaultLogRingCap),
	}

	mux := http.NewServeMux()
	mux.HandleFunc("/v1/health", s.withAuth(s.handleHealth))
	mux.HandleFunc("/v1/start", s.withAuth(s.handleStart))
	mux.HandleFunc("/v1/stop", s.withAuth(s.handleStop))
	mux.HandleFunc("/v1/logs", s.withAuth(s.handleLogs))

	s.httpSrv = &http.Server{
		Handler:           mux,
		ReadHeaderTimeout: 5 * time.Second,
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
	s.mu.Lock()
	s.ln = ln
	s.mu.Unlock()

	err = s.httpSrv.Serve(ln)
	if errors.Is(err, http.ErrServerClosed) || errors.Is(err, net.ErrClosed) {
		return nil
	}
	return err
}

// StartAsync binds the IPC listener and serves in a background goroutine.
func (s *Server) StartAsync() error {
	ln, err := ListenIPC(s.ipcAddr)
	if err != nil {
		return err
	}
	s.mu.Lock()
	s.ln = ln
	s.mu.Unlock()

	go func() {
		_ = s.httpSrv.Serve(ln)
	}()
	return nil
}

// Shutdown gracefully stops any running sing-box child and closes the IPC HTTP server.
func (s *Server) Shutdown(ctx context.Context) error {
	if ctx == nil {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
	}
	s.stopCurrentChild(defaultGraceMs)
	s.mu.RLock()
	ln := s.ln
	s.mu.RUnlock()
	if ln != nil {
		_ = ln.Close()
	}
	return s.httpSrv.Shutdown(ctx)
}

func (s *Server) withAuth(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		got := strings.TrimSpace(r.Header.Get(HeaderToken))
		if !constantTimeTokenMatch(got, s.token) {
			writeJSONError(w, http.StatusUnauthorized, "unauthorized", "invalid or missing service token")
			return
		}
		next(w, r)
	}
}

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeJSONError(w, http.StatusMethodNotAllowed, "method_not_allowed", "use GET")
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
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleStart(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSONError(w, http.StatusMethodNotAllowed, "method_not_allowed", "use POST")
		return
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, 64*1024))
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	var req StartRequest
	if err := json.Unmarshal(body, &req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "bad_json", err.Error())
		return
	}

	resolvedBin, err := ValidateSingBoxBinary(r.Context(), req.BinaryPath, s.verifyBinaryFn)
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid_binary", err.Error())
		return
	}
	resolvedCfg, err := ValidateRuntimeConfig(req.ConfigPath)
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid_config", err.Error())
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
		writeJSONError(w, http.StatusInternalServerError, "pipe_error", err.Error())
		return
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, "pipe_error", err.Error())
		return
	}
	if err := cmd.Start(); err != nil {
		writeJSONError(w, http.StatusInternalServerError, "start_failed", err.Error())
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

	writeJSON(w, http.StatusOK, StartResponse{
		OK:       true,
		ChildPID: ch.pid,
	})
}

func (s *Server) handleStop(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSONError(w, http.StatusMethodNotAllowed, "method_not_allowed", "use POST")
		return
	}
	var req StopRequest
	if body, err := io.ReadAll(io.LimitReader(r.Body, 16*1024)); err == nil && len(strings.TrimSpace(string(body))) > 0 {
		_ = json.Unmarshal(body, &req)
	}
	s.stopCurrentChild(clampGraceMs(req.GraceMs))
	writeJSON(w, http.StatusOK, StopResponse{OK: true})
}

func (s *Server) handleLogs(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeJSONError(w, http.StatusMethodNotAllowed, "method_not_allowed", "use GET")
		return
	}
	var since uint64
	if raw := strings.TrimSpace(r.URL.Query().Get("since")); raw != "" {
		if parsed, err := strconv.ParseUint(raw, 10, 64); err == nil {
			since = parsed
		}
	}
	entries, lastSeq := s.logs.Since(since)
	writeJSON(w, http.StatusOK, LogsResponse{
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

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeJSONError(w http.ResponseWriter, status int, code, msg string) {
	writeJSON(w, status, map[string]any{
		"ok":    false,
		"code":  code,
		"error": msg,
	})
}
