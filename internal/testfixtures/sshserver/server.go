package sshserver

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	gossh "golang.org/x/crypto/ssh"
)

type AuditEntry struct {
	HostID    string `json:"hostId"`
	Op        string `json:"op"`
	Detail    string `json:"detail"`
	Mutating  bool   `json:"mutating"`
	Timestamp string `json:"timestamp"`
}

type AssignedProfile struct {
	HostID string `json:"hostId"`
	Host   string `json:"host"`
	Port   int    `json:"port"`
}

type profileRuntime struct {
	profile            Profile
	port               int
	listener           net.Listener
	fsRoot             string
	forceAuthFail      atomic.Bool
	journalErrors      atomic.Bool
	dropAllBanner      atomic.Bool
	serviceFault       atomic.Bool
	failE2EVerify      atomic.Bool
	speedtestFaultExit atomic.Int32
	speedtestFaultMsg  atomic.Value
	speedtestMalformed atomic.Bool
	returnRouteFault   atomic.Bool
	bannerSeq          atomic.Int64

	auditMu       sync.Mutex
	auditLog      []AuditEntry
	mutatingCount int

	connMu      sync.Mutex
	activeConns map[net.Conn]struct{}

	modeMu    sync.RWMutex
	fileModes map[string]os.FileMode
}

func (rt *profileRuntime) setFileMode(cleanPath string, perm os.FileMode) {
	rt.modeMu.Lock()
	defer rt.modeMu.Unlock()
	if rt.fileModes == nil {
		rt.fileModes = make(map[string]os.FileMode)
	}
	rt.fileModes[cleanPath] = perm.Perm()
}

func (rt *profileRuntime) getFileMode(cleanPath string) (os.FileMode, bool) {
	rt.modeMu.RLock()
	defer rt.modeMu.RUnlock()
	if rt.fileModes == nil {
		return 0, false
	}
	m, ok := rt.fileModes[cleanPath]
	return m, ok
}

func (rt *profileRuntime) recordAudit(op, detail string, mutating bool) {
	rt.auditMu.Lock()
	defer rt.auditMu.Unlock()
	rt.auditLog = append(rt.auditLog, AuditEntry{
		HostID:    rt.profile.HostID,
		Op:        op,
		Detail:    detail,
		Mutating:  mutating,
		Timestamp: time.Now().UTC().Format(time.RFC3339Nano),
	})
	if mutating {
		rt.mutatingCount++
	}
}

type Server struct {
	rootDir   string
	hostKey   gossh.Signer
	edPub     gossh.PublicKey
	edPrivPEM string
	rsaPub    gossh.PublicKey
	rsaPrivPEM string

	mu       sync.RWMutex
	profiles map[string]*profileRuntime
	closed   atomic.Bool
}

func NewServer(rootDir string) (*Server, error) {
	if strings.TrimSpace(rootDir) == "" {
		dir, err := os.MkdirTemp("", "rh-sshserver-*")
		if err != nil {
			return nil, err
		}
		rootDir = dir
	}

	_, hostPriv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return nil, err
	}
	hostSigner, err := gossh.NewSignerFromKey(hostPriv)
	if err != nil {
		return nil, err
	}

	edPubRaw, edPriv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return nil, err
	}
	edSSHPub, err := gossh.NewPublicKey(edPubRaw)
	if err != nil {
		return nil, err
	}
	edPEMBlock, err := gossh.MarshalPrivateKey(edPriv, "routehelm-test-ed25519")
	if err != nil {
		return nil, err
	}
	edPEM := string(pem.EncodeToMemory(edPEMBlock))

	rsaPriv, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		return nil, err
	}
	rsaSSHPub, err := gossh.NewPublicKey(&rsaPriv.PublicKey)
	if err != nil {
		return nil, err
	}
	rsaPEM := string(pem.EncodeToMemory(&pem.Block{
		Type:  "RSA PRIVATE KEY",
		Bytes: x509.MarshalPKCS1PrivateKey(rsaPriv),
	}))

	s := &Server{
		rootDir:    rootDir,
		hostKey:    hostSigner,
		edPub:      edSSHPub,
		edPrivPEM:  edPEM,
		rsaPub:     rsaSSHPub,
		rsaPrivPEM: rsaPEM,
		profiles:   make(map[string]*profileRuntime),
	}

	for _, p := range DefaultProfiles() {
		if _, err := s.RegisterProfile(p); err != nil {
			_ = s.Close()
			return nil, err
		}
	}
	return s, nil
}

func (s *Server) ClientEd25519PrivateKeyPEM() string { return s.edPrivPEM }
func (s *Server) ClientRSAPrivateKeyPEM() string     { return s.rsaPrivPEM }
func (s *Server) HostKeyFingerprint() string         { return gossh.FingerprintSHA256(s.hostKey.PublicKey()) }

func (s *Server) RegisterProfile(p Profile) (AssignedProfile, error) {
	if strings.TrimSpace(p.HostID) == "" {
		return AssignedProfile{}, fmt.Errorf("profile hostId is required")
	}
	if p.Username == "" {
		p.Username = "root"
	}
	if p.Password == "" {
		p.Password = DefaultTestPassword
	}
	if !p.AllowPassword && !p.AllowPubKey {
		p.AllowPassword = true
	}

	fsRoot := filepath.Join(s.rootDir, p.HostID, "fs")
	if err := seedProfileFS(fsRoot, p); err != nil {
		return AssignedProfile{}, err
	}

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return AssignedProfile{}, err
	}
	port := ln.Addr().(*net.TCPAddr).Port

	rt := &profileRuntime{
		profile:     p,
		port:        port,
		listener:    ln,
		fsRoot:      fsRoot,
		activeConns: make(map[net.Conn]struct{}),
	}

	s.mu.Lock()
	if prev, ok := s.profiles[p.HostID]; ok && prev != nil {
		_ = prev.listener.Close()
	}
	s.profiles[p.HostID] = rt
	s.mu.Unlock()

	go s.acceptLoop(rt)

	return AssignedProfile{
		HostID: p.HostID,
		Host:   "127.0.0.1",
		Port:   port,
	}, nil
}

func seedProfileFS(fsRoot string, p Profile) error {
	dirs := []string{
		filepath.Join(fsRoot, "etc", "sing-box"),
		filepath.Join(fsRoot, "etc", "caddy"),
		filepath.Join(fsRoot, "srv", "routehelm-sub", "s"),
		filepath.Join(fsRoot, "readonly"),
		filepath.Join(fsRoot, "root"),
		filepath.Join(fsRoot, "home", "ubuntu"),
		filepath.Join(fsRoot, "tmp"),
	}
	for _, d := range dirs {
		if err := os.MkdirAll(d, 0o755); err != nil {
			return err
		}
	}
	cfg := filepath.Join(fsRoot, "etc", "sing-box", "config.json")
	if _, err := os.Stat(cfg); os.IsNotExist(err) {
		if err := os.WriteFile(cfg, []byte("{\n  \"log\": {\n    \"level\": \"info\"\n  },\n  \"inbounds\": []\n}\n"), 0o644); err != nil {
			return err
		}
	}
	srs := filepath.Join(fsRoot, "etc", "sing-box", "ruleset-cn.srs")
	if _, err := os.Stat(srs); os.IsNotExist(err) {
		bin := []byte{'S', 'R', 'S', 0x00, 0x01, 0xff, 0xfe, 0x10, 0x20, 0x30}
		if err := os.WriteFile(srs, bin, 0o644); err != nil {
			return err
		}
	}
	locked := filepath.Join(fsRoot, "readonly", "locked.conf")
	if _, err := os.Stat(locked); os.IsNotExist(err) {
		if err := os.WriteFile(locked, []byte("# readonly system config\nlock=true\n"), 0o444); err != nil {
			return err
		}
	}
	utf8File := filepath.Join(fsRoot, "etc", "sing-box", "café-naïve.conf")
	if _, err := os.Stat(utf8File); os.IsNotExist(err) {
		_ = os.WriteFile(utf8File, []byte("# non-cjk utf-8 config\n"), 0o644)
	}
	_ = p
	return nil
}

func (s *Server) getRT(hostID string) (*profileRuntime, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	rt, ok := s.profiles[hostID]
	return rt, ok
}

func (s *Server) Port(hostID string) int {
	if rt, ok := s.getRT(hostID); ok {
		return rt.port
	}
	return 0
}

func (s *Server) FSRoot(hostID string) string {
	if rt, ok := s.getRT(hostID); ok {
		return rt.fsRoot
	}
	return ""
}

func (s *Server) ForceAuthFail(hostID string, fail bool) {
	if rt, ok := s.getRT(hostID); ok {
		rt.forceAuthFail.Store(fail)
	}
}

func (s *Server) SetJournalErrors(hostID string, enabled bool) {
	if rt, ok := s.getRT(hostID); ok {
		rt.journalErrors.Store(enabled)
	}
}

func (s *Server) SetBannerDropAll(hostID string, drop bool) {
	if rt, ok := s.getRT(hostID); ok {
		rt.dropAllBanner.Store(drop)
	}
}

func (s *Server) UpdateProfile(hostID string, fn func(*Profile)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if rt, ok := s.profiles[hostID]; ok {
		fn(&rt.profile)
	}
}

func (s *Server) SetServiceActionFault(hostID string, serviceFault, failE2E bool) {
	if rt, ok := s.getRT(hostID); ok {
		rt.serviceFault.Store(serviceFault)
		rt.failE2EVerify.Store(failE2E)
	}
}

func (s *Server) SetSpeedtestFault(hostID string, exitCode int, errMsg string) {
	if rt, ok := s.getRT(hostID); ok {
		rt.speedtestFaultMsg.Store(errMsg)
		rt.speedtestFaultExit.Store(int32(exitCode))
	}
}

func (s *Server) SetSpeedtestMalformed(hostID string, malformed bool) {
	if rt, ok := s.getRT(hostID); ok {
		rt.speedtestMalformed.Store(malformed)
	}
}

func (s *Server) SetReturnRouteFault(hostID string, fail bool) {
	if rt, ok := s.getRT(hostID); ok {
		rt.returnRouteFault.Store(fail)
	}
}

func (s *Server) DropActiveConnections(hostID string) {
	rt, ok := s.getRT(hostID)
	if !ok {
		return
	}
	rt.connMu.Lock()
	conns := make([]net.Conn, 0, len(rt.activeConns))
	for c := range rt.activeConns {
		conns = append(conns, c)
	}
	rt.activeConns = make(map[net.Conn]struct{})
	rt.connMu.Unlock()

	for _, c := range conns {
		_ = c.Close()
	}
}

func (s *Server) AuditLog(hostID string) []AuditEntry {
	rt, ok := s.getRT(hostID)
	if !ok {
		return nil
	}
	rt.auditMu.Lock()
	defer rt.auditMu.Unlock()
	return append([]AuditEntry(nil), rt.auditLog...)
}

func (s *Server) MutatingCount(hostID string) int {
	rt, ok := s.getRT(hostID)
	if !ok {
		return 0
	}
	rt.auditMu.Lock()
	defer rt.auditMu.Unlock()
	return rt.mutatingCount
}

func (s *Server) Close() error {
	if !s.closed.CompareAndSwap(false, true) {
		return nil
	}
	s.mu.RLock()
	rts := make([]*profileRuntime, 0, len(s.profiles))
	for _, rt := range s.profiles {
		rts = append(rts, rt)
	}
	s.mu.RUnlock()

	for _, rt := range rts {
		_ = rt.listener.Close()
		s.DropActiveConnections(rt.profile.HostID)
	}
	return nil
}

func (s *Server) acceptLoop(rt *profileRuntime) {
	for {
		conn, err := rt.listener.Accept()
		if err != nil {
			return
		}
		go s.handleConn(rt, conn)
	}
}

func (s *Server) handleConn(rt *profileRuntime, rawConn net.Conn) {
	rt.connMu.Lock()
	rt.activeConns[rawConn] = struct{}{}
	rt.connMu.Unlock()
	defer func() {
		rt.connMu.Lock()
		delete(rt.activeConns, rawConn)
		rt.connMu.Unlock()
		_ = rawConn.Close()
	}()

	seq := rt.bannerSeq.Add(1)
	if rt.dropAllBanner.Load() || (rt.profile.BannerDropEveryN > 0 && int(seq)%rt.profile.BannerDropEveryN == 0) {
		return
	}
	if rt.profile.BannerDelay > 0 {
		time.Sleep(rt.profile.BannerDelay)
	}

	sshCfg := &gossh.ServerConfig{
		PasswordCallback: func(c gossh.ConnMetadata, pass []byte) (*gossh.Permissions, error) {
			if rt.forceAuthFail.Load() || !rt.profile.AllowPassword {
				return nil, fmt.Errorf("auth rejected")
			}
			if c.User() != rt.profile.Username || string(pass) != rt.profile.Password {
				return nil, fmt.Errorf("invalid credentials")
			}
			return nil, nil
		},
		PublicKeyCallback: func(c gossh.ConnMetadata, key gossh.PublicKey) (*gossh.Permissions, error) {
			if rt.forceAuthFail.Load() || !rt.profile.AllowPubKey {
				return nil, fmt.Errorf("pubkey auth rejected")
			}
			if c.User() != rt.profile.Username {
				return nil, fmt.Errorf("invalid user")
			}
			kb := key.Marshal()
			if bytes.Equal(kb, s.edPub.Marshal()) || bytes.Equal(kb, s.rsaPub.Marshal()) {
				return nil, nil
			}
			return nil, fmt.Errorf("unknown public key")
		},
	}
	sshCfg.AddHostKey(s.hostKey)

	serverConn, chans, reqs, err := gossh.NewServerConn(rawConn, sshCfg)
	if err != nil {
		return
	}
	defer serverConn.Close()

	go func() {
		for req := range reqs {
			if req.WantReply {
				_ = req.Reply(req.Type == "keepalive@openssh.com", nil)
			}
		}
	}()

	for newCh := range chans {
		if newCh.ChannelType() != "session" {
			_ = newCh.Reject(gossh.UnknownChannelType, "unsupported channel")
			continue
		}
		ch, chReqs, err := newCh.Accept()
		if err != nil {
			continue
		}
		go s.handleSessionChannel(rt, ch, chReqs)
	}
}

// ProbeHTTPHandler serves Scamalytics (/ip/{ip}), speedtest stream (/speedtest/stream),
// E2E verify (/e2e-check), and published subscription readback (/sub/) test responses.
func (s *Server) ProbeHTTPHandler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/ip/", func(w http.ResponseWriter, r *http.Request) {
		ip := strings.TrimPrefix(r.URL.Path, "/ip/")
		s.mu.RLock()
		var matched *Profile
		for _, rt := range s.profiles {
			if rt.profile.PublicIP == ip || rt.profile.HostID == ip {
				cp := rt.profile
				matched = &cp
				break
			}
		}
		s.mu.RUnlock()
		score := 15
		if matched != nil {
			score = matched.FraudScore
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"ip": ip, "score": score})
	})

	mux.HandleFunc("/speedtest/stream", func(w http.ResponseWriter, r *http.Request) {
		mb := 64
		if rawMB := strings.TrimSpace(r.URL.Query().Get("mb")); rawMB != "" {
			if parsed, err := strconv.Atoi(rawMB); err == nil && parsed > 0 && parsed <= 256 {
				mb = parsed
			}
		}
		totalBytes := int64(mb) * 1024 * 1024
		w.Header().Set("Content-Type", "application/octet-stream")
		w.Header().Set("Content-Length", strconv.FormatInt(totalBytes, 10))
		w.WriteHeader(http.StatusOK)

		chunk := bytes.Repeat([]byte("R"), 64*1024)
		var written int64
		for written < totalBytes {
			select {
			case <-r.Context().Done():
				return
			default:
			}
			rem := totalBytes - written
			toWrite := chunk
			if rem < int64(len(chunk)) {
				toWrite = chunk[:rem]
			}
			n, err := w.Write(toWrite)
			if err != nil {
				return
			}
			written += int64(n)
		}
	})

	mux.HandleFunc("/e2e-check", func(w http.ResponseWriter, r *http.Request) {
		hostID := strings.TrimSpace(r.URL.Query().Get("hostId"))
		if hostID == "" {
			hostID = "jp-tokyo-01"
		}
		if rt, ok := s.getRT(hostID); ok && rt.failE2EVerify.Load() {
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = io.WriteString(w, `{"ok":false,"error":"e2e verify fault injected"}`)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"ok":true}`)
	})

	mux.HandleFunc("/sub/", func(w http.ResponseWriter, r *http.Request) {
		rel := strings.TrimPrefix(r.URL.Path, "/sub/")
		hostID := strings.TrimSpace(r.URL.Query().Get("hostId"))
		s.mu.RLock()
		var rts []*profileRuntime
		if hostID != "" {
			if rt, ok := s.profiles[hostID]; ok {
				rts = []*profileRuntime{rt}
			}
		} else {
			for _, rt := range s.profiles {
				rts = append(rts, rt)
			}
		}
		s.mu.RUnlock()
		for _, rt := range rts {
			if rt.failE2EVerify.Load() {
				w.WriteHeader(http.StatusServiceUnavailable)
				return
			}
			for _, prefix := range []string{"/var/www/sub", "/srv/sub", "/sub"} {
				p := filepath.Join(rt.fsRoot, filepath.FromSlash(strings.TrimPrefix(prefix+"/"+rel, "/")))
				if raw, err := os.ReadFile(p); err == nil {
					w.Header().Set("Content-Type", "text/plain; charset=utf-8")
					_, _ = w.Write(raw)
					return
				}
			}
		}
		w.WriteHeader(http.StatusNotFound)
	})
	return mux
}
