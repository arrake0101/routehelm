package releaseserver

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"net"
	"net/http"
	"sync"
	"sync/atomic"
	"time"
)

const (
	ModeNormal             = "normal"
	ModeTamperedSHA256     = "tampered_sha256"
	ModeTamperedEd25519Sig = "tampered_ed25519_sig"
	ModeMalformedManifest  = "malformed_manifest"
	ModeMissingSig         = "missing_sig"
	ModeNetworkTimeout     = "network_timeout"
	ModeMidStreamAbort     = "mid_stream_abort"
	ModeHTTP503            = "http_503"
	ModeDowngradeVersion   = "downgrade_version"
)

// RequestRecord captures an observed HTTP or proxy request in Fixture #3.
type RequestRecord struct {
	ID          int64             `json:"id"`
	Method      string            `json:"method"`
	Path        string            `json:"path"`
	Headers     map[string]string `json:"headers,omitempty"`
	RangeHeader string            `json:"rangeHeader,omitempty"`
	ViaProxy    bool              `json:"viaProxy"`
	StatusCode  int               `json:"statusCode"`
	Timestamp   string            `json:"timestamp"`
}

type ManifestAsset struct {
	URL        string `json:"url"`
	Size       int64  `json:"size"`
	SHA256     string `json:"sha256"`
	Ed25519Sig string `json:"ed25519Sig"`
}

type Manifest struct {
	Version     string                   `json:"version"`
	Channel     string                   `json:"channel"`
	PublishedAt string                   `json:"publishedAt"`
	Changelog   string                   `json:"changelog"`
	Assets      map[string]ManifestAsset `json:"assets"`
}

type cachedAsset struct {
	data   []byte
	sha256 string
	sig    string
}

// Server hosts Test Fixture #3: a local signed release manifest + asset server
// paired with a simulated HTTP forward/CONNECT proxy on separate 127.0.0.1:0 listeners.
type Server struct {
	pubKey  ed25519.PublicKey
	privKey ed25519.PrivateKey

	relLn   net.Listener
	relSrv  *http.Server
	relPort int

	proxyLn   net.Listener
	proxySrv  *http.Server
	proxyPort int

	mu             sync.RWMutex
	mode           string
	versions       map[string]string
	throttle       time.Duration
	requests       []RequestRecord
	assetMu        sync.RWMutex
	assetCache     map[string]cachedAsset
	nextReqID      atomic.Int64
	midStreamCount atomic.Int64
	closed         atomic.Bool
}

func NewServer() (*Server, error) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return nil, fmt.Errorf("generate ed25519 keypair: %w", err)
	}
	s := &Server{
		pubKey:     pub,
		privKey:    priv,
		mode:       ModeNormal,
		assetCache: make(map[string]cachedAsset),
		versions: map[string]string{
			"stable": "v2.1.0",
			"beta":   "v2.2.0-beta.1",
		},
	}

	relLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, fmt.Errorf("listen release server: %w", err)
	}
	s.relLn = relLn
	s.relPort = relLn.Addr().(*net.TCPAddr).Port
	s.relSrv = &http.Server{
		Handler:           s.releaseHandler(),
		ReadHeaderTimeout: 10 * time.Second,
	}
	go func() {
		_ = s.relSrv.Serve(relLn)
	}()

	proxyLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		_ = s.Close()
		return nil, fmt.Errorf("listen proxy server: %w", err)
	}
	s.proxyLn = proxyLn
	s.proxyPort = proxyLn.Addr().(*net.TCPAddr).Port
	s.proxySrv = &http.Server{
		Handler:           s.proxyHandler(),
		ReadHeaderTimeout: 10 * time.Second,
	}
	go func() {
		_ = s.proxySrv.Serve(proxyLn)
	}()

	return s, nil
}

func (s *Server) BaseURL() string {
	return fmt.Sprintf("http://127.0.0.1:%d", s.relPort)
}

func (s *Server) ReleasesURL() string {
	return fmt.Sprintf("http://127.0.0.1:%d/releases", s.relPort)
}

func (s *Server) MirrorURL() string {
	return fmt.Sprintf("http://127.0.0.1:%d/mirror", s.relPort)
}

func (s *Server) ProxyURL() string {
	return fmt.Sprintf("http://127.0.0.1:%d", s.proxyPort)
}

func (s *Server) PubKeyHex() string {
	return hex.EncodeToString(s.pubKey)
}

func (s *Server) PubKeyBase64() string {
	return base64.StdEncoding.EncodeToString(s.pubKey)
}

func (s *Server) SetMode(mode string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if mode == "" {
		mode = ModeNormal
	}
	s.mode = mode
	s.midStreamCount.Store(0)
}

func (s *Server) Mode() string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.mode
}

func (s *Server) SetChannelVersion(channel, version string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if channel == "" {
		channel = "stable"
	}
	s.versions[channel] = version
}

func (s *Server) ChannelVersion(channel string) string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if v, ok := s.versions[channel]; ok && v != "" {
		return v
	}
	if channel == "beta" {
		return "v2.2.0-beta.1"
	}
	return "v2.1.0"
}

func (s *Server) SetThrottle(d time.Duration) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.throttle = d
}

func (s *Server) Throttle() time.Duration {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.throttle
}

func (s *Server) Requests() []RequestRecord {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]RequestRecord, len(s.requests))
	copy(out, s.requests)
	return out
}

func (s *Server) ClearRequests() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.requests = nil
}

func (s *Server) recordRequest(r *http.Request, path string, viaProxy bool, statusCode int) {
	headers := make(map[string]string)
	for _, k := range []string{"User-Agent", "Range", "Accept", "Host"} {
		if v := r.Header.Get(k); v != "" {
			headers[k] = v
		}
	}
	rec := RequestRecord{
		ID:          s.nextReqID.Add(1),
		Method:      r.Method,
		Path:        path,
		Headers:     headers,
		RangeHeader: r.Header.Get("Range"),
		ViaProxy:    viaProxy,
		StatusCode:  statusCode,
		Timestamp:   time.Now().UTC().Format(time.RFC3339Nano),
	}
	s.mu.Lock()
	s.requests = append(s.requests, rec)
	s.mu.Unlock()
}

func (s *Server) Close() error {
	if !s.closed.CompareAndSwap(false, true) {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if s.proxySrv != nil {
		_ = s.proxySrv.Shutdown(ctx)
	}
	if s.relSrv != nil {
		_ = s.relSrv.Shutdown(ctx)
	}
	if s.proxyLn != nil {
		_ = s.proxyLn.Close()
	}
	if s.relLn != nil {
		_ = s.relLn.Close()
	}
	return nil
}

// CanonicalAssetMessage builds the exact canonical message signed by Ed25519.
func CanonicalAssetMessage(channel, version, platform string, size int64, sha256Hex string) []byte {
	return []byte(fmt.Sprintf("routehelm-release-v1\n%s\n%s\n%s\n%d\n%s", channel, version, platform, size, sha256Hex))
}

func deterministicAssetBytes(channel, version, platform string) []byte {
	const totalSize = 256 * 1024 // 256 KiB deterministic payload
	buf := make([]byte, totalSize)
	header := fmt.Sprintf("ROUTEHELM-RELEASE-BIN|%s|%s|%s\n", channel, version, platform)
	copy(buf, header)
	pattern := []byte(fmt.Sprintf("[%s:%s:%s:0123456789abcdef]", channel, version, platform))
	for i := len(header); i < totalSize; i += len(pattern) {
		copy(buf[i:], pattern)
	}
	return buf
}

func hashAndSignAsset(priv ed25519.PrivateKey, channel, version, platform string, data []byte) (string, string) {
	sum := sha256.Sum256(data)
	sumHex := hex.EncodeToString(sum[:])
	msg := CanonicalAssetMessage(channel, version, platform, int64(len(data)), sumHex)
	sig := ed25519.Sign(priv, msg)
	return sumHex, hex.EncodeToString(sig)
}

func (s *Server) getOrBuildAsset(channel, version, platform string) cachedAsset {
	key := channel + "|" + version + "|" + platform
	s.assetMu.RLock()
	if entry, ok := s.assetCache[key]; ok {
		s.assetMu.RUnlock()
		return entry
	}
	s.assetMu.RUnlock()

	data := deterministicAssetBytes(channel, version, platform)
	sumHex, sigHex := hashAndSignAsset(s.privKey, channel, version, platform, data)
	entry := cachedAsset{
		data:   data,
		sha256: sumHex,
		sig:    sigHex,
	}

	s.assetMu.Lock()
	if existing, ok := s.assetCache[key]; ok {
		s.assetMu.Unlock()
		return existing
	}
	if s.assetCache == nil {
		s.assetCache = make(map[string]cachedAsset)
	}
	s.assetCache[key] = entry
	s.assetMu.Unlock()
	return entry
}
