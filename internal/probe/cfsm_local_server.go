package probe

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"math"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/coder/websocket"

	"routehelm/internal/config"
	"routehelm/internal/lazyre"
	"routehelm/internal/probe/cfsmassets"
	"routehelm/internal/store"
)

const (
	cfsmTokenHeaderName = "X-RH-CFSM-Token"
	cfsmTokenQueryName  = "rh_tok"
	cfsmDefaultTitle    = "Cloudflare Server Monitor"
	cfsmOnlineWindowMs  = 5 * 60 * 1000
	cfsmMaxWSClients            = 32
	cfsmMaxSubscribeIDs         = 500
	maxSanitizedCSSCacheEntries = 64
)

var (
	reStripCSPMeta               = lazyre.Regexp{Pattern: `(?is)<meta\b[^>]*http-equiv\s*=\s*["']Content-Security-Policy["'][^>]*>\s*`}
	reStripExternalFontLinks     = lazyre.Regexp{Pattern: `(?is)<link\b[^>]*href\s*=\s*["']https?://(?:fonts\.googleapis\.com|fonts\.gstatic\.com)[^"']*["'][^>]*>\s*`}
	reStripExternalCSSFontImport = lazyre.Regexp{Pattern: `(?is)@import\s*(?:url\(\s*(?:"https?://(?:fonts\.googleapis\.com|fonts\.gstatic\.com)[^"]*"|'https?://(?:fonts\.googleapis\.com|fonts\.gstatic\.com)[^']*'|https?://(?:fonts\.googleapis\.com|fonts\.gstatic\.com)[^)\s]+)\s*\)|"https?://(?:fonts\.googleapis\.com|fonts\.gstatic\.com)[^"]*"|'https?://(?:fonts\.googleapis\.com|fonts\.gstatic\.com)[^']*')\s*;?`}
	reHashedAssetName            = lazyre.Regexp{Pattern: `(?i)-[a-z0-9_-]{8,}\.(?:js|mjs|css|woff2?|ttf|otf|svg|png|webp|jpg|jpeg)$`}
	reTitleTag                   = lazyre.Regexp{Pattern: `(?is)<title>.*?</title>`}
	reApiBaseMetaTag             = lazyre.Regexp{Pattern: `(?is)<meta\b[^>]*\bname\s*=\s*["']apiBase["'][^>]*>`}
	reThemeAssetAttr             = lazyre.Regexp{Pattern: `(?i)\b(src|href)=(["'])\.?/?(assets|static)/`}
	reHeadOpenTag                = lazyre.Regexp{Pattern: `(?i)<head\b[^>]*>`}
	reHeadCloseTag               = lazyre.Regexp{Pattern: `(?i)</head>`}
	reSafeLocalTheme             = lazyre.Regexp{Pattern: `^[a-z0-9][a-z0-9_-]{0,63}$`}
	sanitizedCSSCacheMu          sync.RWMutex
	sanitizedCSSCache            = make(map[string][]byte)
	sanitizedCSSCacheOrder       []string
	cfsmLocalPushDebounceNanos   atomic.Int64
	cfsmAllowedHours             = []float64{0.167, 0.5, 1, 6, 12, 24, 48, 96, 168}
	regionNameToISO2  = map[string]string{
		"japan": "JP", "tokyo": "JP", "osaka": "JP", "jp": "JP",
		"singapore": "SG", "sg": "SG",
		"united states": "US", "usa": "US", "us": "US", "los angeles": "US", "san jose": "US", "seattle": "US", "dallas": "US", "new york": "US", "miami": "US", "ashburn": "US",
		"hong kong": "HK", "hk": "HK",
		"taiwan": "TW", "taipei": "TW", "tw": "TW",
		"china": "CN", "beijing": "CN", "shanghai": "CN", "guangzhou": "CN", "shenzhen": "CN", "cn": "CN",
		"germany": "DE", "frankfurt": "DE", "de": "DE",
		"united kingdom": "GB", "uk": "GB", "london": "GB", "gb": "GB",
		"france": "FR", "paris": "FR", "fr": "FR",
		"netherlands": "NL", "amsterdam": "NL", "nl": "NL",
		"south korea": "KR", "korea": "KR", "seoul": "KR", "kr": "KR",
		"canada": "CA", "toronto": "CA", "vancouver": "CA", "ca": "CA",
		"australia": "AU", "sydney": "AU", "au": "AU",
		"russia": "RU", "moscow": "RU", "ru": "RU",
		"india": "IN", "mumbai": "IN", "in": "IN",
		"brazil": "BR", "sao paulo": "BR", "br": "BR",
		"switzerland": "CH", "zurich": "CH", "ch": "CH",
		"sweden": "SE", "stockholm": "SE", "se": "SE",
		"finland": "FI", "helsinki": "FI", "fi": "FI",
		"poland": "PL", "warsaw": "PL", "pl": "PL",
		"turkey": "TR", "istanbul": "TR", "tr": "TR",
		"vietnam": "VN", "vn": "VN",
		"thailand": "TH", "th": "TH",
		"malaysia": "MY", "my": "MY",
		"indonesia": "ID", "id": "ID",
		"philippines": "PH", "ph": "PH",
	}
)

type LocalPanelInfoDTO struct {
	BaseURL         string   `json:"baseUrl"`
	Token           string   `json:"token"`
	IframeURL       string   `json:"iframeUrl"`
	ActiveThemeID   string   `json:"activeThemeId"`
	ActiveThemeURL  string   `json:"activeThemeUrl"`
	ConfiguredTheme string   `json:"configuredTheme"`
	SiteTitle       string   `json:"siteTitle"`
	ThemeSource     string   `json:"themeSource"`
	BundledThemes   []string `json:"bundledThemes"`
	CachedThemes    []string `json:"cachedThemes"`
	Revision        uint64   `json:"revision"`
}

type SetLocalCFSMThemeRequest struct {
	ThemeID      string         `json:"themeId,omitempty"`
	ThemeURL     string         `json:"themeUrl,omitempty"`
	SiteTitle    string         `json:"siteTitle,omitempty"`
	ThemeOptions map[string]any `json:"themeOptions,omitempty"`
	Persist      *bool          `json:"persist,omitempty"`
}

type SetLocalCFSMThemeResult struct {
	Applied         bool              `json:"applied"`
	Info            LocalPanelInfoDTO `json:"info"`
	DownloadedFiles int               `json:"downloadedFiles,omitempty"`
	Message         string            `json:"message,omitempty"`
}

type CFSMLocalServerConfig struct {
	Hub                    *HubManager
	Config                 *config.Manager
	Store                  *store.Store
	HomeDir                string
	CacheDir               string
	HTTPClient             *http.Client
	OfficialDefaultBaseURL string
	UpstreamPublicBaseURL  string
}

type cfsmLocalWSClient struct {
	mu          sync.RWMutex
	scope       string
	subscribed  bool
	ids         map[string]struct{}
	sendCh      chan []byte
	closed      bool
}

type cfsmThemeOptionsFile struct {
	Themes map[string]map[string]any `json:"themes"`
}

type CFSMLocalServer struct {
	hub                    *HubManager
	cfgMgr                 *config.Manager
	store                  *store.Store
	homeDir                string
	cacheDir               string
	httpClient             *http.Client
	officialDefaultBaseURL string
	upstreamPublicBaseURL  string

	sessionToken   string
	revision       atomic.Uint64
	themeSwitchSeq atomic.Uint64
	themeCommitMu  sync.Mutex

	mu             sync.RWMutex
	started        bool
	closed         bool
	baseURL        string
	ln             net.Listener
	srv            *http.Server
	unsubTelemetry   func()
	unsubCloudTheme  func()
	cloudPushCtx     context.Context
	cloudPushCancel  context.CancelFunc
	cloudPushWg      sync.WaitGroup
	cloudPushExecMu  sync.Mutex
	activePushCancel context.CancelFunc

	overrideThemeID    string
	overrideThemeURL   string
	overrideSiteTitle  string
	lastServedThemeID  string
	lastServedThemeURL string
	lastServedTitle    string
	themeOptions       map[string]map[string]any

	wsMu      sync.RWMutex
	wsClosed  bool
	wsClients map[*cfsmLocalWSClient]struct{}
}

func init() {
	cfsmLocalPushDebounceNanos.Store(int64(120 * time.Millisecond))
}

func getCFSMLocalPushDebounce() time.Duration {
	d := time.Duration(cfsmLocalPushDebounceNanos.Load())
	if d < 0 {
		return 0
	}
	return d
}

func setCFSMLocalPushDebounceForTest(d time.Duration) func() {
	prev := cfsmLocalPushDebounceNanos.Swap(int64(d))
	return func() { cfsmLocalPushDebounceNanos.Store(prev) }
}

func NewCFSMLocalServer(cfg CFSMLocalServerConfig) *CFSMLocalServer {
	tok := generateCFSMSessionToken()
	pushCtx, pushCancel := context.WithCancel(context.Background())
	s := &CFSMLocalServer{
		hub:                    cfg.Hub,
		cfgMgr:                 cfg.Config,
		store:                  cfg.Store,
		homeDir:                strings.TrimSpace(cfg.HomeDir),
		cacheDir:               strings.TrimSpace(cfg.CacheDir),
		httpClient:             cfg.HTTPClient,
		officialDefaultBaseURL: strings.TrimRight(strings.TrimSpace(cfg.OfficialDefaultBaseURL), "/"),
		upstreamPublicBaseURL:  strings.TrimRight(strings.TrimSpace(cfg.UpstreamPublicBaseURL), "/"),
		sessionToken:           tok,
		cloudPushCtx:           pushCtx,
		cloudPushCancel:        pushCancel,
		themeOptions:           make(map[string]map[string]any),
		wsClients:              make(map[*cfsmLocalWSClient]struct{}),
	}
	s.revision.Store(1)
	s.loadThemeOptionsFromDisk()
	initial := s.resolveActiveTheme("")
	s.lastServedThemeID = initial.activeID
	s.lastServedThemeURL = initial.activeURL
	s.lastServedTitle = initial.siteTitle
	if s.hub != nil {
		s.unsubCloudTheme = s.hub.SubscribeCloudTheme(s.onCloudThemeChanged)
	}
	return s
}

func generateCFSMSessionToken() string {
	var raw [32]byte
	if _, err := io.ReadFull(rand.Reader, raw[:]); err != nil {
		panic("generate cfsm local session token: " + err.Error())
	}
	return hex.EncodeToString(raw[:])
}

func (s *CFSMLocalServer) EnsureStarted() error {
	if s == nil {
		return errors.New("cfsm local server unavailable")
	}
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return errors.New("cfsm local server is closed")
	}
	if s.started {
		s.mu.Unlock()
		return nil
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		s.mu.Unlock()
		return fmt.Errorf("listen cfsm local server: %w", err)
	}
	srv := &http.Server{
		Handler:           s.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
	}
	s.ln = ln
	s.srv = srv
	s.baseURL = "http://" + ln.Addr().String()
	s.started = true
	if s.hub != nil {
		s.unsubTelemetry = s.hub.SubscribeTelemetry(s.onTelemetryEvent)
	}
	s.mu.Unlock()

	go func() {
		_ = srv.Serve(ln)
	}()
	return nil
}

func (s *CFSMLocalServer) Close() error {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return nil
	}
	s.closed = true
	srv := s.srv
	ln := s.ln
	unsub := s.unsubTelemetry
	unsubTheme := s.unsubCloudTheme
	pushCancel := s.cloudPushCancel
	activePushCancel := s.activePushCancel
	s.unsubTelemetry = nil
	s.unsubCloudTheme = nil
	s.cloudPushCancel = nil
	s.activePushCancel = nil
	s.srv = nil
	s.ln = nil
	s.started = false
	s.mu.Unlock()

	if unsubTheme != nil {
		unsubTheme()
	}
	if unsub != nil {
		unsub()
	}
	if activePushCancel != nil {
		activePushCancel()
	}
	if pushCancel != nil {
		pushCancel()
	}
	s.cloudPushWg.Wait()

	s.wsMu.Lock()
	s.wsClosed = true
	for client := range s.wsClients {
		client.close()
		delete(s.wsClients, client)
	}
	s.wsMu.Unlock()

	if srv != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		return srv.Shutdown(ctx)
	}
	if ln != nil {
		return ln.Close()
	}
	return nil
}

func (s *CFSMLocalServer) SessionToken() string {
	if s == nil {
		return ""
	}
	return s.sessionToken
}

func (s *CFSMLocalServer) BaseURL() string {
	if s == nil {
		return ""
	}
	s.mu.RLock()
	u := s.baseURL
	s.mu.RUnlock()
	return u
}

func (s *CFSMLocalServer) effectiveCacheDir() string {
	if s.cacheDir != "" {
		return s.cacheDir
	}
	if s.hub != nil {
		return s.hub.getCacheDir()
	}
	return ""
}

func (s *CFSMLocalServer) effectiveHTTPClient() *http.Client {
	if s.httpClient != nil {
		return s.httpClient
	}
	if s.hub != nil {
		return s.hub.deployDeps().httpClient()
	}
	return nil
}

func (s *CFSMLocalServer) themeOptionsFilePath() string {
	if s.homeDir == "" {
		return ""
	}
	return filepath.Join(s.homeDir, "cfsm-theme-options.json")
}

func (s *CFSMLocalServer) loadThemeOptionsFromDisk() {
	p := s.themeOptionsFilePath()
	if p == "" {
		return
	}
	raw, err := os.ReadFile(p)
	if err != nil {
		return
	}
	var doc cfsmThemeOptionsFile
	if err := json.Unmarshal(raw, &doc); err != nil || doc.Themes == nil {
		return
	}
	s.mu.Lock()
	s.themeOptions = doc.Themes
	s.mu.Unlock()
}

func (s *CFSMLocalServer) persistThemeOptionsLocked() error {
	p := s.themeOptionsFilePath()
	if p == "" {
		return nil
	}
	doc := cfsmThemeOptionsFile{Themes: s.themeOptions}
	raw, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return err
	}
	return writeAtomicCacheFile(p, raw)
}

func (s *CFSMLocalServer) getThemeOptionsFor(key string) map[string]any {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if m, ok := s.themeOptions[strings.ToLower(strings.TrimSpace(key))]; ok && len(m) > 0 {
		return cloneAnyMap(m)
	}
	return map[string]any{}
}

func (s *CFSMLocalServer) setThemeOptionsFor(key string, opts map[string]any) error {
	cleanKey := strings.ToLower(strings.TrimSpace(key))
	if cleanKey == "" {
		cleanKey = cfsmDefaultLocalThemeID
	}
	s.mu.Lock()
	if s.themeOptions == nil {
		s.themeOptions = make(map[string]map[string]any)
	}
	s.themeOptions[cleanKey] = cloneAnyMap(opts)
	err := s.persistThemeOptionsLocked()
	s.mu.Unlock()
	return err
}

func (s *CFSMLocalServer) defaultBundledTheme(configured, siteTitle string) resolvedLocalTheme {
	m, _ := findManifestThemeByIDOrURL(cfsmDefaultLocalThemeID, "")
	return resolvedLocalTheme{
		activeID:        cfsmDefaultLocalThemeID,
		activeURL:       strings.TrimRight(strings.TrimSpace(m.ThemeURL), "/"),
		configuredTheme: configured,
		siteTitle:       siteTitle,
		source:          "bundled",
	}
}

func (s *CFSMLocalServer) resolveOfficialDefaultTheme(configured, siteTitle, cacheDir string) resolvedLocalTheme {
	if cfsmassets.HasTheme(cfsmOfficialDefaultThemeID) {
		return resolvedLocalTheme{
			activeID:        cfsmOfficialDefaultThemeID,
			activeURL:       "",
			configuredTheme: configured,
			siteTitle:       siteTitle,
			source:          "official",
		}
	}
	src := "remote"
	if isOfficialDefaultCachedOnDisk(cacheDir) {
		src = "cached"
	}
	return resolvedLocalTheme{
		activeID:        cfsmOfficialDefaultThemeID,
		activeURL:       "",
		configuredTheme: configured,
		siteTitle:       siteTitle,
		source:          src,
	}
}

func (s *CFSMLocalServer) connectedPanelBaseURL() string {
	if s.cfgMgr == nil {
		return ""
	}
	cfg := s.cfgMgr.Get().ProbeHub
	_, rawEndpoint := ResolveActiveHub(cfg)
	if rawEndpoint == "" || !IsNativeCFSMHub(cfg) {
		return ""
	}
	return strings.TrimRight(normalizeCFSMPanelBaseURL(rawEndpoint), "/")
}

func (s *CFSMLocalServer) officialDefaultCandidateBases() []string {
	if s.officialDefaultBaseURL != "" {
		return []string{s.officialDefaultBaseURL}
	}
	bases := make([]string, 0, 2)
	if panelURL := s.connectedPanelBaseURL(); panelURL != "" {
		bases = append(bases, panelURL)
	}
	bases = append(bases, cfsmOfficialDefaultRemoteBaseURL)
	return bases
}

func (s *CFSMLocalServer) upstreamPublicCandidateBases() []string {
	if s.upstreamPublicBaseURL != "" {
		return []string{s.upstreamPublicBaseURL}
	}
	bases := make([]string, 0, 3)
	if s.officialDefaultBaseURL != "" {
		bases = append(bases, s.officialDefaultBaseURL)
	}
	if panelURL := s.connectedPanelBaseURL(); panelURL != "" {
		bases = append(bases, panelURL)
	}
	bases = append(bases, cfsmOfficialPublicRawBaseURL)
	return bases
}

func (s *CFSMLocalServer) isResolvedThemeCachedOnDisk(resolved resolvedLocalTheme) bool {
	cacheDir := s.effectiveCacheDir()
	if resolved.activeID == cfsmOfficialDefaultThemeID {
		return isOfficialDefaultCachedOnDisk(cacheDir)
	}
	if resolved.activeURL != "" {
		return isThemeCachedOnDisk(cacheDir, resolved.activeURL)
	}
	return false
}

type resolvedLocalTheme struct {
	activeID        string
	activeURL       string
	configuredTheme string
	siteTitle       string
	source          string
}

func (s *CFSMLocalServer) resolveActiveTheme(queryThemeOverride string) resolvedLocalTheme {
	var cfgTheme, cfgLocalURL, cfgDefaultURL string
	if s.cfgMgr != nil {
		ph := s.cfgMgr.Get().ProbeHub
		cfgTheme = strings.TrimSpace(ph.DashboardTheme)
		cfgLocalURL = strings.TrimRight(strings.TrimSpace(ph.LocalThemeURL), "/")
		cfgDefaultURL = strings.TrimRight(strings.TrimSpace(ph.DefaultThemeURL), "/")
	}

	s.mu.RLock()
	ovID := strings.TrimSpace(s.overrideThemeID)
	ovURL := strings.TrimRight(strings.TrimSpace(s.overrideThemeURL), "/")
	ovTitle := strings.TrimSpace(s.overrideSiteTitle)
	s.mu.RUnlock()

	configured := cfgTheme
	if configured == "" {
		configured = "sync"
	}
	wantID := strings.TrimSpace(queryThemeOverride)
	wantURL := ""
	if wantID == "" {
		if ovID != "" || ovURL != "" {
			wantID = ovID
			wantURL = ovURL
		} else {
			wantID = configured
			wantURL = cfgLocalURL
		}
	} else {
		if strings.EqualFold(wantID, "custom") ||
			(ovID != "" && strings.EqualFold(wantID, ovID)) ||
			(configured != "" && strings.EqualFold(wantID, configured)) {
			if ovURL != "" {
				wantURL = ovURL
			} else if cfgLocalURL != "" {
				wantURL = cfgLocalURL
			}
		}
	}

	siteTitle := ovTitle
	var hubActiveURL, hubSiteTitle string
	var hasHubCachedTheme bool
	if s.hub != nil {
		rawActiveURL, rawSiteTitle, hasCached := s.hub.GetThemeMetaSnapshotWithPresence()
		hubActiveURL = strings.TrimRight(strings.TrimSpace(rawActiveURL), "/")
		hubSiteTitle = strings.TrimSpace(rawSiteTitle)
		hasHubCachedTheme = hasCached
	}
	if strings.EqualFold(wantID, "custom") && wantURL == "" {
		if hubActiveURL != "" {
			wantURL = hubActiveURL
		} else if !hasHubCachedTheme && cfgDefaultURL != "" {
			wantURL = cfgDefaultURL
		}
	}
	if siteTitle == "" {
		siteTitle = hubSiteTitle
	}
	if siteTitle == "" {
		siteTitle = "RouteHelm Status"
	}

	cacheDir := s.effectiveCacheDir()
	normID := NormalizeCFSMThemeID(wantID)

	if normID == "sync" {
		targetURL := hubActiveURL
		if targetURL == "" && !hasHubCachedTheme {
			targetURL = cfgDefaultURL
		}
		if targetURL == "" {
			if hasHubCachedTheme {
				return s.resolveOfficialDefaultTheme(configured, siteTitle, cacheDir)
			}
			return s.defaultBundledTheme(configured, siteTitle)
		}
		if m, ok := findManifestThemeByIDOrURL("", targetURL); ok {
			if m.Official || strings.EqualFold(m.ID, cfsmOfficialDefaultThemeID) {
				return s.resolveOfficialDefaultTheme(configured, siteTitle, cacheDir)
			}
			if m.Bundled && cfsmassets.HasTheme(m.ID) {
				return resolvedLocalTheme{
					activeID:        m.ID,
					activeURL:       m.ThemeURL,
					configuredTheme: configured,
					siteTitle:       siteTitle,
					source:          "bundled",
				}
			}
			src := "remote"
			if isThemeCachedOnDisk(cacheDir, targetURL) {
				src = "cached"
			}
			return resolvedLocalTheme{
				activeID:        m.ID,
				activeURL:       targetURL,
				configuredTheme: configured,
				siteTitle:       siteTitle,
				source:          src,
			}
		}
		src := "remote"
		if isThemeCachedOnDisk(cacheDir, targetURL) {
			src = "cached"
		}
		return resolvedLocalTheme{
			activeID:        "custom",
			activeURL:       targetURL,
			configuredTheme: configured,
			siteTitle:       siteTitle,
			source:          src,
		}
	}

	if normID == cfsmOfficialDefaultThemeID && wantURL == "" {
		return s.resolveOfficialDefaultTheme(configured, siteTitle, cacheDir)
	}

	if normID != "custom" && cfsmassets.HasTheme(normID) {
		m, _ := findManifestThemeByIDOrURL(normID, "")
		src := "bundled"
		if m.Official || normID == cfsmOfficialDefaultThemeID {
			src = "official"
		}
		return resolvedLocalTheme{
			activeID:        normID,
			activeURL:       m.ThemeURL,
			configuredTheme: configured,
			siteTitle:       siteTitle,
			source:          src,
		}
	}

	if m, ok := findManifestThemeByIDOrURL(normID, wantURL); ok {
		if m.Official || strings.EqualFold(m.ID, cfsmOfficialDefaultThemeID) {
			return s.resolveOfficialDefaultTheme(configured, siteTitle, cacheDir)
		}
		if m.Bundled && cfsmassets.HasTheme(m.ID) {
			return resolvedLocalTheme{
				activeID:        m.ID,
				activeURL:       m.ThemeURL,
				configuredTheme: configured,
				siteTitle:       siteTitle,
				source:          "bundled",
			}
		}
		effectiveURL := wantURL
		if effectiveURL == "" {
			effectiveURL = m.ThemeURL
		}
		src := "remote"
		if isThemeCachedOnDisk(cacheDir, effectiveURL) {
			src = "cached"
		}
		return resolvedLocalTheme{
			activeID:        m.ID,
			activeURL:       effectiveURL,
			configuredTheme: configured,
			siteTitle:       siteTitle,
			source:          src,
		}
	}

	if wantURL != "" {
		activeID := "custom"
		if normID != "" && reSafeLocalTheme.MatchString(normID) {
			activeID = normID
		}
		src := "remote"
		if isThemeCachedOnDisk(cacheDir, wantURL) {
			src = "cached"
		}
		return resolvedLocalTheme{
			activeID:        activeID,
			activeURL:       wantURL,
			configuredTheme: configured,
			siteTitle:       siteTitle,
			source:          src,
		}
	}

	return s.defaultBundledTheme(configured, siteTitle)
}

func (s *CFSMLocalServer) GetLocalPanelInfo() (LocalPanelInfoDTO, error) {
	if err := s.EnsureStarted(); err != nil {
		return LocalPanelInfoDTO{}, err
	}
	res := s.resolveActiveTheme("")
	s.mu.Lock()
	s.lastServedThemeID = res.activeID
	s.lastServedThemeURL = res.activeURL
	s.lastServedTitle = res.siteTitle
	s.mu.Unlock()
	rev := s.revision.Load()
	baseURL := s.BaseURL()

	bundled := make([]string, 0, 16)
	for _, t := range cfsmassets.ThemeList() {
		if t.Bundled {
			bundled = append(bundled, t.ID)
		}
	}
	cached := listCachedCFSMThemes(s.effectiveCacheDir())
	iframeURL := fmt.Sprintf("%s/?%s=%s&theme=%s&v=%d#/",
		baseURL,
		cfsmTokenQueryName,
		url.QueryEscape(s.sessionToken),
		url.QueryEscape(res.activeID),
		rev,
	)

	return LocalPanelInfoDTO{
		BaseURL:         baseURL,
		Token:           s.sessionToken,
		IframeURL:       iframeURL,
		ActiveThemeID:   res.activeID,
		ActiveThemeURL:  res.activeURL,
		ConfiguredTheme: res.configuredTheme,
		SiteTitle:       res.siteTitle,
		ThemeSource:     res.source,
		BundledThemes:   bundled,
		CachedThemes:    cached,
		Revision:        rev,
	}, nil
}

func (s *CFSMLocalServer) SetLocalCFSMTheme(ctx context.Context, req SetLocalCFSMThemeRequest) (SetLocalCFSMThemeResult, uint64, error) {
	if err := s.EnsureStarted(); err != nil {
		return SetLocalCFSMThemeResult{}, 0, err
	}
	rawID := strings.TrimSpace(req.ThemeID)
	rawURL := strings.TrimRight(strings.TrimSpace(req.ThemeURL), "/")

	if rawURL != "" {
		cleanURL, err := validateCFSMThemeURL(rawURL)
		if err != nil {
			return SetLocalCFSMThemeResult{}, 0, err
		}
		rawURL = cleanURL
	}

	var targetID, targetURL string
	normID := ""
	if rawID != "" {
		normID = NormalizeCFSMThemeID(rawID)
	}
	switch {
	case strings.EqualFold(rawID, "sync"):
		targetID = "sync"
		targetURL = ""
	case rawID == "" && rawURL == "":
		targetID = cfsmDefaultLocalThemeID
		if m, ok := findManifestThemeByIDOrURL(cfsmDefaultLocalThemeID, ""); ok {
			targetURL = strings.TrimRight(strings.TrimSpace(m.ThemeURL), "/")
		}
	case rawID != "" && rawURL == "":
		if normID != "sync" && normID != "custom" && !reSafeLocalTheme.MatchString(normID) {
			return SetLocalCFSMThemeResult{}, 0, fmt.Errorf("%w: invalid themeId %q", ErrInvalidProbeInput, rawID)
		}
		targetID = normID
		if m, ok := findManifestThemeByIDOrURL(normID, ""); ok {
			targetID = m.ID
			if !m.Bundled && !m.Official {
				targetURL = m.ThemeURL
			} else if m.Bundled {
				targetURL = strings.TrimRight(strings.TrimSpace(m.ThemeURL), "/")
			}
		} else if !cfsmassets.HasTheme(normID) && normID != cfsmOfficialDefaultThemeID {
			return SetLocalCFSMThemeResult{}, 0, fmt.Errorf("%w: unknown local themeId %q (provide themeUrl for custom themes)", ErrInvalidProbeInput, rawID)
		}
	default:
		if m, ok := findManifestThemeByIDOrURL("", rawURL); ok {
			targetID = m.ID
			if m.Bundled && cfsmassets.HasTheme(m.ID) {
				targetURL = m.ThemeURL
			} else {
				targetURL = rawURL
				if targetURL == "" {
					targetURL = m.ThemeURL
				}
			}
		} else if normID != "" && normID != "custom" && normID != "sync" && normID != cfsmOfficialDefaultThemeID && cfsmassets.HasTheme(normID) {
			targetID = normID
			targetURL = rawURL
		} else {
			if normID != "" && normID != "sync" && normID != cfsmOfficialDefaultThemeID && reSafeLocalTheme.MatchString(normID) {
				targetID = normID
			} else {
				targetID = "custom"
			}
			targetURL = rawURL
		}
	}

	mySeq := s.themeSwitchSeq.Add(1)

	downloaded := 0
	if targetID == cfsmOfficialDefaultThemeID && !cfsmassets.HasTheme(targetID) {
		n, err := prefetchOfficialDefaultTheme(ctx, s.effectiveHTTPClient(), s.effectiveCacheDir(), s.officialDefaultCandidateBases())
		if err != nil {
			return SetLocalCFSMThemeResult{}, 0, fmt.Errorf("fetch remote theme %q: %w", targetID, err)
		}
		downloaded = n
	} else if targetID != "sync" && targetID != cfsmOfficialDefaultThemeID && !cfsmassets.HasTheme(targetID) && targetURL != "" {
		n, err := prefetchRemoteTheme(ctx, s.effectiveHTTPClient(), s.effectiveCacheDir(), targetID, targetURL)
		if err != nil {
			return SetLocalCFSMThemeResult{}, 0, fmt.Errorf("fetch remote theme %q: %w", targetID, err)
		}
		downloaded = n
	}

	persist := true
	if req.Persist != nil {
		persist = *req.Persist
	}

	s.themeCommitMu.Lock()
	if s.themeSwitchSeq.Load() != mySeq {
		s.themeCommitMu.Unlock()
		info, err := s.GetLocalPanelInfo()
		if err != nil {
			return SetLocalCFSMThemeResult{}, 0, err
		}
		return SetLocalCFSMThemeResult{
			Applied:         false,
			Info:            info,
			DownloadedFiles: downloaded,
			Message:         fmt.Sprintf("Superseded by a newer theme switch (active: %s)", info.ActiveThemeID),
		}, 0, nil
	}

	var settingsRev uint64
	persistedToConfig := false
	if persist && s.cfgMgr != nil {
		ops := []config.PatchOp{
			{Path: "probeHub.dashboardTheme", Value: targetID},
			{Path: "probeHub.localThemeUrl", Value: targetURL},
		}
		if _, rev, err := s.cfgMgr.PatchWithRev(config.PatchRequest{
			Caller: "user",
			Ops:    ops,
		}); err != nil {
			s.themeCommitMu.Unlock()
			return SetLocalCFSMThemeResult{}, 0, fmt.Errorf("persist local probe theme: %w", err)
		} else {
			settingsRev = rev
			persistedToConfig = true
		}
	}

	s.mu.Lock()
	if persistedToConfig {
		s.overrideThemeID = ""
		s.overrideThemeURL = ""
	} else {
		s.overrideThemeID = targetID
		s.overrideThemeURL = targetURL
	}
	if strings.TrimSpace(req.SiteTitle) != "" {
		s.overrideSiteTitle = strings.TrimSpace(req.SiteTitle)
	}
	s.mu.Unlock()

	if len(req.ThemeOptions) > 0 {
		optKey := targetID
		if optKey == "sync" || optKey == "" {
			optKey = s.resolveActiveTheme("").activeID
		}
		_ = s.setThemeOptionsFor(optKey, req.ThemeOptions)
	}

	s.revision.Add(1)

	_, canonURL := canonicalCFSMThemeIdentity(targetID, targetURL)
	var (
		triggerCloudPull bool
		pushPanelURL     string
		pushCacheEP      string
		pushGen          uint64
		shouldPushCloud  bool
	)
	if targetID == "sync" {
		s.cancelActiveLocalPush()
		if s.hub != nil {
			s.hub.clearLocalThemePushGrace()
			triggerCloudPull = true
		}
	} else if s.hub != nil {
		if persist {
			if pURL, cEP, _, ok := s.hub.canSyncThemeToCloud(ctx); ok {
				pushPanelURL = pURL
				pushCacheEP = cEP
				pushGen = s.hub.beginLocalThemePush(cEP, canonURL)
				shouldPushCloud = true
			} else {
				s.cancelActiveLocalPush()
				s.hub.themeSyncGen.Add(1)
			}
		} else {
			s.cancelActiveLocalPush()
			s.hub.themeSyncGen.Add(1)
		}
	}

	info, err := s.GetLocalPanelInfo()
	if err == nil {
		s.mu.Lock()
		s.lastServedThemeID = info.ActiveThemeID
		s.lastServedThemeURL = info.ActiveThemeURL
		s.lastServedTitle = info.SiteTitle
		s.mu.Unlock()
	}
	s.themeCommitMu.Unlock()
	if err != nil {
		if shouldPushCloud && s.hub != nil {
			s.hub.endLocalThemePush(pushCacheEP, canonURL, "", nil, false, pushGen)
		}
		return SetLocalCFSMThemeResult{}, settingsRev, err
	}

	if triggerCloudPull && s.hub != nil {
		s.hub.triggerCloudThemeSyncAsync(true)
	}
	if shouldPushCloud {
		s.launchLocalToCloudThemePush(mySeq, pushGen, pushPanelURL, pushCacheEP, canonURL, strings.TrimSpace(req.SiteTitle), cloneAnyMap(req.ThemeOptions))
	}

	msg := fmt.Sprintf("Switched local probe panel theme to %s (%s)", info.ActiveThemeID, info.ThemeSource)
	return SetLocalCFSMThemeResult{
		Applied:         true,
		Info:            info,
		DownloadedFiles: downloaded,
		Message:         msg,
	}, settingsRev, nil
}

func (s *CFSMLocalServer) onCloudThemeChanged(snap CloudThemeSnapshot) {
	if s == nil {
		return
	}
	s.mu.RLock()
	closed := s.closed
	ctx := s.cloudPushCtx
	s.mu.RUnlock()
	if closed || ctx == nil || ctx.Err() != nil {
		return
	}
	_ = s.syncLocalFromCloudTheme(ctx, snap)
}

// syncLocalFromCloudTheme pulls an authoritative cloud CFSM theme change into the local embedded
// server (prefetching remote assets if needed, persisting synchronized theme config, bumping
// revision, and notifying the UI via theme_synced) without echoing back to cloud.
func (s *CFSMLocalServer) syncLocalFromCloudTheme(ctx context.Context, snap CloudThemeSnapshot) bool {
	if s == nil {
		return false
	}
	cleanSiteTitle := strings.TrimSpace(snap.SiteTitle)
	if !snap.HasAuthoritativeTheme && cleanSiteTitle == "" && len(snap.ThemeOptions) == 0 {
		return false
	}

	targetID, targetURL := canonicalCFSMThemeIdentity("", snap.ActiveThemeURL)

	var cfgTheme, cfgLocalURL string
	if s.cfgMgr != nil {
		ph := s.cfgMgr.Get().ProbeHub
		cfgTheme = strings.TrimSpace(ph.DashboardTheme)
		cfgLocalURL = strings.TrimRight(strings.TrimSpace(ph.LocalThemeURL), "/")
	}
	s.mu.RLock()
	lastID := s.lastServedThemeID
	lastURL := s.lastServedThemeURL
	lastTitle := s.lastServedTitle
	closed := s.closed
	s.mu.RUnlock()
	if closed {
		return false
	}

	themeChanged := false
	if snap.HasAuthoritativeTheme {
		if !sameCFSMTheme(lastID, lastURL, targetID, targetURL) {
			themeChanged = true
		} else if cfgTheme != "" && !strings.EqualFold(cfgTheme, "sync") && !sameCFSMTheme(cfgTheme, cfgLocalURL, targetID, targetURL) {
			themeChanged = true
		}
	}
	titleChanged := cleanSiteTitle != "" && cleanSiteTitle != strings.TrimSpace(lastTitle)
	optTargetID := targetID
	if !snap.HasAuthoritativeTheme {
		optTargetID = lastID
		if optTargetID == "" {
			optTargetID = s.resolveActiveTheme("").activeID
		}
	}
	optsChanged := len(snap.ThemeOptions) > 0 && !equalJSONMaps(s.getThemeOptionsFor(optTargetID), snap.ThemeOptions)

	if !themeChanged && !titleChanged && !optsChanged {
		return false
	}

	if themeChanged && targetID == cfsmOfficialDefaultThemeID && !cfsmassets.HasTheme(targetID) {
		cacheDir := s.effectiveCacheDir()
		if !isOfficialDefaultCachedOnDisk(cacheDir) {
			prefetchCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
			_, _ = prefetchOfficialDefaultTheme(prefetchCtx, s.effectiveHTTPClient(), cacheDir, s.officialDefaultCandidateBases())
			cancel()
		}
	} else if themeChanged && targetID != cfsmOfficialDefaultThemeID && !cfsmassets.HasTheme(targetID) && targetURL != "" {
		cacheDir := s.effectiveCacheDir()
		if !isThemeCachedOnDisk(cacheDir, targetURL) {
			prefetchCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
			_, _ = prefetchRemoteTheme(prefetchCtx, s.effectiveHTTPClient(), cacheDir, targetID, targetURL)
			cancel()
		}
	}

	s.themeCommitMu.Lock()
	s.mu.RLock()
	if s.closed {
		s.mu.RUnlock()
		s.themeCommitMu.Unlock()
		return false
	}
	s.mu.RUnlock()

	if s.hub != nil && snap.Source != "apply" && s.hub.themeSyncGen.Load() != snap.Gen {
		// Superseded by a newer local theme switch while prefetching; never revert local state.
		s.themeCommitMu.Unlock()
		return false
	}

	if snap.Source == "apply" {
		s.cancelActiveLocalPush()
	}

	settingsUpdated := false
	if snap.HasAuthoritativeTheme && s.cfgMgr != nil {
		curCfgTheme := strings.TrimSpace(s.cfgMgr.Get().ProbeHub.DashboardTheme)
		if curCfgTheme != "" && !strings.EqualFold(curCfgTheme, "sync") {
			if _, _, err := s.cfgMgr.PatchWithRev(config.PatchRequest{
				Caller: "user",
				Ops: []config.PatchOp{
					{Path: "probeHub.dashboardTheme", Value: targetID},
					{Path: "probeHub.localThemeUrl", Value: targetURL},
				},
			}); err == nil {
				settingsUpdated = true
			}
		}
	}

	s.mu.Lock()
	if snap.HasAuthoritativeTheme {
		s.overrideThemeID = ""
		s.overrideThemeURL = ""
	}
	if cleanSiteTitle != "" {
		s.overrideSiteTitle = ""
	}
	s.mu.Unlock()

	if optsChanged {
		_ = s.setThemeOptionsFor(optTargetID, snap.ThemeOptions)
	}

	resolvedNow := s.resolveActiveTheme("")
	s.mu.Lock()
	s.lastServedThemeID = resolvedNow.activeID
	s.lastServedThemeURL = resolvedNow.activeURL
	s.lastServedTitle = resolvedNow.siteTitle
	s.mu.Unlock()

	s.revision.Add(1)
	s.themeCommitMu.Unlock()

	if settingsUpdated && s.hub != nil && s.cfgMgr != nil {
		s.hub.emit("settings:updated", s.cfgMgr.Get())
	}
	if s.hub != nil {
		s.hub.emitThemeSyncedEvent()
	}
	return true
}

func (s *CFSMLocalServer) cancelActiveLocalPush() {
	if s == nil {
		return
	}
	s.mu.Lock()
	cancel := s.activePushCancel
	s.activePushCancel = nil
	s.mu.Unlock()
	if cancel != nil {
		cancel()
	}
}

func (s *CFSMLocalServer) launchLocalToCloudThemePush(
	mySeq uint64,
	pushGen uint64,
	panelURL string,
	cacheEP string,
	themeURL string,
	siteTitle string,
	themeOptions map[string]any,
) {
	if s == nil || s.hub == nil {
		return
	}
	s.mu.RLock()
	if s.closed || s.cloudPushCtx == nil || s.cloudPushCtx.Err() != nil {
		s.mu.RUnlock()
		s.hub.endLocalThemePush(cacheEP, themeURL, siteTitle, themeOptions, false, pushGen)
		return
	}
	baseCtx := s.cloudPushCtx
	s.cloudPushWg.Add(1)
	s.mu.RUnlock()

	go func() {
		defer s.cloudPushWg.Done()
		ended := false
		finishPush := func(ok bool) {
			if ended {
				return
			}
			ended = true
			s.hub.endLocalThemePush(cacheEP, themeURL, siteTitle, themeOptions, ok, pushGen)
		}
		defer func() { finishPush(false) }()

		if debounce := getCFSMLocalPushDebounce(); debounce > 0 {
			timer := time.NewTimer(debounce)
			select {
			case <-baseCtx.Done():
				timer.Stop()
				return
			case <-timer.C:
			}
		}

		// Rapid manual switching: only the latest local theme switch pushes to cloud.
		if s.themeSwitchSeq.Load() != mySeq || s.hub.themeSyncGen.Load() != pushGen {
			return
		}

		// Serialize remote cloud writes so an earlier slow HTTP request can never land after
		// and overwrite a newer theme switch on the remote CFSM panel.
		s.cloudPushExecMu.Lock()
		defer s.cloudPushExecMu.Unlock()

		if s.themeSwitchSeq.Load() != mySeq || s.hub.themeSyncGen.Load() != pushGen {
			return
		}

		pushCtx, cancel := context.WithTimeout(baseCtx, 12*time.Second)
		s.mu.Lock()
		if s.closed {
			s.mu.Unlock()
			cancel()
			return
		}
		s.activePushCancel = cancel
		s.mu.Unlock()
		defer func() {
			s.mu.Lock()
			s.activePushCancel = nil
			s.mu.Unlock()
			cancel()
		}()

		curPanelURL, curCacheEP, apiSecret, ok := s.hub.canSyncThemeToCloud(pushCtx)
		defer func() { apiSecret = "" }()
		if !ok || curPanelURL == "" || curCacheEP != cacheEP {
			return
		}

		if err := s.hub.pushLocalThemeToCloudPanel(pushCtx, curPanelURL, curCacheEP, apiSecret, themeURL, siteTitle, themeOptions); err != nil {
			s.hub.logMsg("warn", "probe.theme_sync", fmt.Sprintf("auto-sync local theme to cloud skipped: %v", err), nil)
			return
		}
		if s.themeSwitchSeq.Load() != mySeq || s.hub.themeSyncGen.Load() != pushGen {
			return
		}
		finishPush(true)
		s.hub.emitThemeSyncedEvent()
	}()
}

func (s *CFSMLocalServer) launchLocalToCloudOptionsPush(themeOptions map[string]any) {
	if s == nil || s.hub == nil || len(themeOptions) == 0 {
		return
	}
	s.mu.RLock()
	if s.closed || s.cloudPushCtx == nil || s.cloudPushCtx.Err() != nil {
		s.mu.RUnlock()
		return
	}
	baseCtx := s.cloudPushCtx
	s.cloudPushWg.Add(1)
	s.mu.RUnlock()

	go func() {
		defer s.cloudPushWg.Done()
		pushCtx, cancel := context.WithTimeout(baseCtx, 10*time.Second)
		defer cancel()
		panelURL, cacheEP, apiSecret, ok := s.hub.canSyncThemeToCloud(pushCtx)
		defer func() { apiSecret = "" }()
		if !ok || panelURL == "" {
			return
		}
		if err := s.hub.pushLocalThemeOptionsToCloudPanel(pushCtx, panelURL, cacheEP, apiSecret, themeOptions); err != nil {
			s.hub.logMsg("warn", "probe.theme_sync", fmt.Sprintf("auto-sync local theme options to cloud skipped: %v", err), nil)
		}
	}()
}

func isAllowedLoopbackHost(rawHost string) bool {
	h := strings.TrimSpace(rawHost)
	if h == "" {
		return false
	}
	if host, _, err := net.SplitHostPort(h); err == nil {
		h = host
	}
	h = strings.ToLower(strings.Trim(h, "[]"))
	return h == "127.0.0.1" || h == "localhost" || h == "::1"
}

func (s *CFSMLocalServer) verifyRequestToken(r *http.Request) bool {
	if r == nil {
		return false
	}
	cand := strings.TrimSpace(r.Header.Get(cfsmTokenHeaderName))
	if cand == "" {
		cand = strings.TrimSpace(r.URL.Query().Get(cfsmTokenQueryName))
	}
	if cand == "" || len(cand) != len(s.sessionToken) {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(cand), []byte(s.sessionToken)) == 1
}

func hasUnsafeCFSMPath(paths ...string) bool {
	for _, cand := range paths {
		if cand == "" {
			continue
		}
		if strings.Contains(cand, "..") || strings.ContainsAny(cand, "\\\x00") {
			return true
		}
		lower := strings.ToLower(cand)
		if strings.Contains(lower, "%2e") || strings.Contains(lower, "%2f") || strings.Contains(lower, "%5c") || strings.Contains(lower, "%00") {
			return true
		}
		for _, r := range cand {
			if r < 0x20 || r == 0x7f {
				return true
			}
		}
	}
	return false
}

func (s *CFSMLocalServer) Handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !isAllowedLoopbackHost(r.Host) {
			writeCFSMError(w, http.StatusForbidden, "forbidden host")
			return
		}
		rawReqPath := strings.SplitN(r.RequestURI, "?", 2)[0]
		if hasUnsafeCFSMPath(r.URL.Path, r.URL.RawPath, rawReqPath) {
			writeCFSMError(w, http.StatusBadRequest, "invalid path")
			return
		}
		w.Header().Set("X-Content-Type-Options", "nosniff")

		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}

		p := r.URL.Path
		switch {
		case p == "/api/config":
			s.handleAPIConfig(w, r)
		case p == "/api/theme_options":
			s.handleAPIThemeOptions(w, r)
		case p == "/api/servers":
			s.handleAPIServers(w, r)
		case p == "/api/server":
			s.handleAPIServer(w, r)
		case p == "/api/history/all":
			s.handleAPIHistoryAll(w, r)
		case p == "/api/ws":
			s.handleAPIWS(w, r)
		case p == "/theme":
			s.handleThemeCatalog(w, r)
		case p == "/admin" || strings.HasPrefix(p, "/admin/"):
			s.handleAdminRedirect(w, r)
		case strings.HasPrefix(p, "/assets/"):
			s.handleThemeAsset(w, r, strings.TrimPrefix(p, "/"))
		case strings.HasPrefix(p, "/static/") || strings.HasPrefix(p, "/files/") || strings.HasPrefix(p, "/mikus/"):
			s.handleSharedOrThemeAsset(w, r, strings.TrimPrefix(p, "/"))
		case strings.HasPrefix(p, "/flags/"):
			s.handleFlagAsset(w, r, strings.TrimPrefix(p, "/"))
		case strings.HasPrefix(p, "/os-icons/"):
			s.handleOSIconAsset(w, r, strings.TrimPrefix(p, "/"))
		case p == "/favicon.ico" || p == "/favicon.png" || p == "/manifest.json":
			s.handleThemeOrSharedAsset(w, r, strings.TrimPrefix(p, "/"))
		case p == "/" || p == "/index.html":
			s.handleIndex(w, r)
		default:
			if strings.HasPrefix(p, "/api/") {
				writeCFSMError(w, http.StatusNotFound, "Not Found")
				return
			}
			rel := strings.TrimPrefix(p, "/")
			if strings.Contains(filepath.Base(rel), ".") {
				s.handleThemeOrSharedAsset(w, r, rel)
				return
			}
			s.handleIndex(w, r)
		}
	})
}

func (s *CFSMLocalServer) handleIndex(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		writeCFSMError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	if !s.verifyRequestToken(r) {
		writeCFSMError(w, http.StatusUnauthorized, "unauthorized")
		return
	}
	themeOverride := strings.TrimSpace(r.URL.Query().Get("theme"))
	resolved := s.resolveActiveTheme(themeOverride)

	fallbackFrom := ""
	rawHTML, err := s.loadThemeIndexHTML(r.Context(), resolved)
	if err != nil {
		fallback := s.defaultBundledTheme(resolved.configuredTheme, resolved.siteTitle)
		rawHTML, err = s.loadThemeIndexHTML(r.Context(), fallback)
		if err != nil {
			writeCFSMError(w, http.StatusBadGateway, "theme index.html unavailable")
			return
		}
		fallbackFrom = resolved.activeID
		w.Header().Set("X-RH-CFSM-Theme-Fallback", fallback.activeID)
		w.Header().Set("X-RH-CFSM-Requested-Theme", resolved.activeID)
	}

	rendered := injectLocalCFSMHTMLWithFallback(rawHTML, resolved.siteTitle, s.sessionToken, fallbackFrom, cfsmDefaultLocalThemeID)
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	if r.Method != http.MethodHead {
		_, _ = w.Write([]byte(rendered))
	}
}

func (s *CFSMLocalServer) loadThemeIndexHTML(ctx context.Context, resolved resolvedLocalTheme) (string, error) {
	if cfsmassets.HasTheme(resolved.activeID) {
		data, _, ok := cfsmassets.OpenThemeFile(resolved.activeID, "index.html")
		if ok {
			return string(data), nil
		}
	}
	if resolved.activeID == cfsmOfficialDefaultThemeID {
		cacheDir := s.effectiveCacheDir()
		if data, _, ok := readCachedOfficialDefaultFile(cacheDir, "index.html"); ok && len(data) > 0 {
			return string(data), nil
		}
		if _, err := prefetchOfficialDefaultTheme(ctx, s.effectiveHTTPClient(), cacheDir, s.officialDefaultCandidateBases()); err == nil {
			if data, _, ok := readCachedOfficialDefaultFile(cacheDir, "index.html"); ok && len(data) > 0 {
				return string(data), nil
			}
		}
		return "", os.ErrNotExist
	}
	if resolved.activeURL != "" {
		data, _, _, err := fetchAndCacheThemeFile(ctx, s.effectiveHTTPClient(), s.effectiveCacheDir(), resolved.activeID, resolved.activeURL, "index.html")
		if err == nil && len(data) > 0 {
			return string(data), nil
		}
	}
	return "", os.ErrNotExist
}

func (s *CFSMLocalServer) handleAdminRedirect(w http.ResponseWriter, r *http.Request) {
	page := `<!doctype html><html><head><meta charset="utf-8"><title>RouteHelm</title></head><body><script>(function(){var ok=false;try{var ts=Number(sessionStorage.getItem('__rh_cfsm_user_gesture_at')||'0');if(ts>0&&Date.now()-ts<4000){ok=true;sessionStorage.removeItem('__rh_cfsm_user_gesture_at');}}catch(_){}if(ok){try{window.parent.postMessage({type:'rh-cfsm-open-settings',userInitiated:true,source:'admin_redirect'},'*');}catch(_){}if(window.history.length>1){window.history.back();}}else{try{window.parent.postMessage({type:'rh-cfsm-admin-redirect-blocked',source:'admin_redirect'},'*');}catch(_){}}})();</script></body></html>`
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte(page))
}

func extractCFSMRequestThemeOverride(r *http.Request) string {
	if r == nil {
		return ""
	}
	if q := strings.TrimSpace(r.URL.Query().Get("theme")); q != "" {
		return q
	}
	if ref := strings.TrimSpace(r.Referer()); ref != "" {
		if u, err := url.Parse(ref); err == nil {
			if q := strings.TrimSpace(u.Query().Get("theme")); q != "" {
				return q
			}
		}
	}
	return ""
}

func (s *CFSMLocalServer) resolveAssetThemeForRequest(r *http.Request) (resolvedLocalTheme, bool) {
	override := extractCFSMRequestThemeOverride(r)
	active := s.resolveActiveTheme("")
	if override == "" || strings.EqualFold(NormalizeCFSMThemeID(override), active.activeID) {
		return active, true
	}
	resolved := s.resolveActiveTheme(override)
	allowRemoteFetch := strings.EqualFold(resolved.activeID, active.activeID) && strings.EqualFold(resolved.activeURL, active.activeURL)
	return resolved, allowRemoteFetch
}

func themeAssetCacheControl(relPath string) string {
	if reHashedAssetName.MatchString(relPath) {
		return "public, max-age=3600"
	}
	// Unhashed theme filenames (e.g. app.js, theme.css, main.js) can differ across themes on
	// the same loopback origin; force ETag revalidation so manual theme switches never serve
	// stale assets from browser HTTP cache.
	return "no-cache"
}

func sanitizeLocalCSSBytes(cacheKey string, data []byte, contentType string) []byte {
	if len(data) == 0 || !strings.HasPrefix(strings.ToLower(contentType), "text/css") {
		return data
	}
	if !bytes.Contains(data, []byte("fonts.g")) {
		return data
	}
	if cacheKey != "" {
		sanitizedCSSCacheMu.RLock()
		cached, ok := sanitizedCSSCache[cacheKey]
		sanitizedCSSCacheMu.RUnlock()
		if ok {
			return cached
		}
	}
	cleaned := reStripExternalCSSFontImport.ReplaceAll(data, nil)
	if cacheKey != "" {
		sanitizedCSSCacheMu.Lock()
		if _, exists := sanitizedCSSCache[cacheKey]; !exists {
			for len(sanitizedCSSCache) >= maxSanitizedCSSCacheEntries && len(sanitizedCSSCacheOrder) > 0 {
				oldest := sanitizedCSSCacheOrder[0]
				sanitizedCSSCacheOrder = sanitizedCSSCacheOrder[1:]
				delete(sanitizedCSSCache, oldest)
			}
			sanitizedCSSCacheOrder = append(sanitizedCSSCacheOrder, cacheKey)
		}
		sanitizedCSSCache[cacheKey] = cleaned
		sanitizedCSSCacheMu.Unlock()
	}
	return cleaned
}

func sanitizeRemoteLocalCSSBytes(scope, relPath string, data []byte, contentType string) []byte {
	if len(data) == 0 || !strings.HasPrefix(strings.ToLower(contentType), "text/css") {
		return data
	}
	if !bytes.Contains(data, []byte("fonts.g")) {
		return data
	}
	sum := sha256.Sum256(data)
	key := "remote:" + scope + ":" + relPath + ":" + hex.EncodeToString(sum[:8])
	return sanitizeLocalCSSBytes(key, data, contentType)
}

func readCachedUpstreamSharedFile(cacheDir, relPath string) ([]byte, string, bool) {
	cleanRel, ok := sanitizeThemeAssetRelPath(relPath)
	if !ok || (!strings.HasPrefix(cleanRel, "files/") && !strings.HasPrefix(cleanRel, "mikus/")) {
		return nil, "", false
	}
	if strings.TrimSpace(cacheDir) == "" {
		return nil, "", false
	}
	dir, err := sharedPublicCacheDir(cacheDir)
	if err != nil {
		return nil, "", false
	}
	absPath, _, pok := resolveSafeCacheFilePath(dir, cleanRel)
	if !pok {
		return nil, "", false
	}
	data, err := os.ReadFile(absPath)
	if err != nil {
		return nil, "", false
	}
	return data, cfsmassets.ContentTypeForPath(cleanRel), true
}

func (s *CFSMLocalServer) handleThemeAsset(w http.ResponseWriter, r *http.Request, relPath string) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		writeCFSMError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	resolved, allowRemoteFetch := s.resolveAssetThemeForRequest(r)
	cc := themeAssetCacheControl(relPath)
	if cfsmassets.HasTheme(resolved.activeID) {
		if data, ct, ok := cfsmassets.OpenThemeFile(resolved.activeID, relPath); ok {
			data = sanitizeLocalCSSBytes("theme:"+resolved.activeID+":"+relPath, data, ct)
			writeStaticAsset(w, r, data, ct, cc)
			return
		}
	}
	if resolved.activeID == cfsmOfficialDefaultThemeID {
		if data, ct, ok := readCachedOfficialDefaultFile(s.effectiveCacheDir(), relPath); ok {
			data = sanitizeRemoteLocalCSSBytes(cfsmOfficialDefaultThemeID, relPath, data, ct)
			writeStaticAsset(w, r, data, ct, cc)
			return
		}
		if allowRemoteFetch {
			if data, ct, _, err := fetchAndCacheOfficialDefaultFile(r.Context(), s.effectiveHTTPClient(), s.effectiveCacheDir(), s.officialDefaultCandidateBases(), relPath); err == nil {
				data = sanitizeRemoteLocalCSSBytes(cfsmOfficialDefaultThemeID, relPath, data, ct)
				writeStaticAsset(w, r, data, ct, cc)
				return
			}
		}
	}
	if resolved.activeURL != "" {
		if data, ct, ok := readCachedThemeFile(s.effectiveCacheDir(), resolved.activeURL, relPath); ok {
			data = sanitizeRemoteLocalCSSBytes(resolved.activeID, relPath, data, ct)
			writeStaticAsset(w, r, data, ct, cc)
			return
		}
		if allowRemoteFetch {
			if data, ct, _, err := fetchAndCacheThemeFile(r.Context(), s.effectiveHTTPClient(), s.effectiveCacheDir(), resolved.activeID, resolved.activeURL, relPath); err == nil {
				data = sanitizeRemoteLocalCSSBytes(resolved.activeID, relPath, data, ct)
				writeStaticAsset(w, r, data, ct, cc)
				return
			}
		}
	}
	if data, ct, ok := cfsmassets.OpenSharedFile(relPath); ok {
		data = sanitizeLocalCSSBytes("shared:"+relPath, data, ct)
		writeStaticAsset(w, r, data, ct, "public, max-age=3600")
		return
	}
	// If the requested non-bundled theme is not cached on disk (e.g. offline fallback in handleIndex),
	// serve bundled default (sao) theme assets so the fallback UI renders cleanly without a blank screen.
	if !cfsmassets.HasTheme(resolved.activeID) && !s.isResolvedThemeCachedOnDisk(resolved) {
		if data, ct, ok := cfsmassets.OpenThemeFile(cfsmDefaultLocalThemeID, relPath); ok {
			data = sanitizeLocalCSSBytes("theme:"+cfsmDefaultLocalThemeID+":"+relPath, data, ct)
			writeStaticAsset(w, r, data, ct, cc)
			return
		}
	}
	http.NotFound(w, r)
}

func (s *CFSMLocalServer) handleSharedOrThemeAsset(w http.ResponseWriter, r *http.Request, relPath string) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		writeCFSMError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	if data, ct, ok := cfsmassets.OpenSharedFile(relPath); ok {
		data = sanitizeLocalCSSBytes("shared:"+relPath, data, ct)
		writeStaticAsset(w, r, data, ct, "public, max-age=3600")
		return
	}
	_, allowRemoteFetch := s.resolveAssetThemeForRequest(r)
	if strings.HasPrefix(relPath, "static/") {
		if data, ct, ok := readCachedOfficialDefaultFile(s.effectiveCacheDir(), relPath); ok {
			data = sanitizeRemoteLocalCSSBytes(cfsmOfficialDefaultThemeID, relPath, data, ct)
			writeStaticAsset(w, r, data, ct, themeAssetCacheControl(relPath))
			return
		}
		if allowRemoteFetch {
			if data, ct, _, err := fetchAndCacheOfficialDefaultFile(r.Context(), s.effectiveHTTPClient(), s.effectiveCacheDir(), s.officialDefaultCandidateBases(), relPath); err == nil {
				data = sanitizeRemoteLocalCSSBytes(cfsmOfficialDefaultThemeID, relPath, data, ct)
				writeStaticAsset(w, r, data, ct, themeAssetCacheControl(relPath))
				return
			}
		}
	}
	if strings.HasPrefix(relPath, "files/") || strings.HasPrefix(relPath, "mikus/") {
		if data, ct, ok := readCachedUpstreamSharedFile(s.effectiveCacheDir(), relPath); ok {
			data = sanitizeRemoteLocalCSSBytes("upstream-shared", relPath, data, ct)
			writeStaticAsset(w, r, data, ct, "public, max-age=3600")
			return
		}
		if allowRemoteFetch {
			if data, ct, _, err := fetchAndCacheUpstreamSharedFile(r.Context(), s.effectiveHTTPClient(), s.effectiveCacheDir(), s.upstreamPublicCandidateBases(), relPath); err == nil {
				data = sanitizeRemoteLocalCSSBytes("upstream-shared", relPath, data, ct)
				writeStaticAsset(w, r, data, ct, "public, max-age=3600")
				return
			}
		}
	}
	s.handleThemeAsset(w, r, relPath)
}

func (s *CFSMLocalServer) handleThemeOrSharedAsset(w http.ResponseWriter, r *http.Request, relPath string) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		writeCFSMError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	resolved, allowRemoteFetch := s.resolveAssetThemeForRequest(r)
	cc := themeAssetCacheControl(relPath)
	if cfsmassets.HasTheme(resolved.activeID) {
		if data, ct, ok := cfsmassets.OpenThemeFile(resolved.activeID, relPath); ok {
			data = sanitizeLocalCSSBytes("theme:"+resolved.activeID+":"+relPath, data, ct)
			writeStaticAsset(w, r, data, ct, cc)
			return
		}
	}
	if resolved.activeID == cfsmOfficialDefaultThemeID {
		if data, ct, ok := readCachedOfficialDefaultFile(s.effectiveCacheDir(), relPath); ok {
			data = sanitizeRemoteLocalCSSBytes(cfsmOfficialDefaultThemeID, relPath, data, ct)
			writeStaticAsset(w, r, data, ct, cc)
			return
		}
		if allowRemoteFetch && relPath != "favicon.ico" && relPath != "manifest.json" {
			if data, ct, _, err := fetchAndCacheOfficialDefaultFile(r.Context(), s.effectiveHTTPClient(), s.effectiveCacheDir(), s.officialDefaultCandidateBases(), relPath); err == nil {
				data = sanitizeRemoteLocalCSSBytes(cfsmOfficialDefaultThemeID, relPath, data, ct)
				writeStaticAsset(w, r, data, ct, cc)
				return
			}
		}
	}
	if resolved.activeURL != "" {
		if data, ct, ok := readCachedThemeFile(s.effectiveCacheDir(), resolved.activeURL, relPath); ok {
			data = sanitizeRemoteLocalCSSBytes(resolved.activeID, relPath, data, ct)
			writeStaticAsset(w, r, data, ct, cc)
			return
		}
		if allowRemoteFetch && relPath != "favicon.ico" && relPath != "manifest.json" {
			if data, ct, _, err := fetchAndCacheThemeFile(r.Context(), s.effectiveHTTPClient(), s.effectiveCacheDir(), resolved.activeID, resolved.activeURL, relPath); err == nil {
				data = sanitizeRemoteLocalCSSBytes(resolved.activeID, relPath, data, ct)
				writeStaticAsset(w, r, data, ct, cc)
				return
			}
		}
	}
	if data, ct, ok := cfsmassets.OpenSharedFile(relPath); ok {
		data = sanitizeLocalCSSBytes("shared:"+relPath, data, ct)
		writeStaticAsset(w, r, data, ct, "public, max-age=3600")
		return
	}
	if !cfsmassets.HasTheme(resolved.activeID) && !s.isResolvedThemeCachedOnDisk(resolved) {
		if data, ct, ok := cfsmassets.OpenThemeFile(cfsmDefaultLocalThemeID, relPath); ok {
			data = sanitizeLocalCSSBytes("theme:"+cfsmDefaultLocalThemeID+":"+relPath, data, ct)
			writeStaticAsset(w, r, data, ct, cc)
			return
		}
	}
	http.NotFound(w, r)
}

func (s *CFSMLocalServer) handleFlagAsset(w http.ResponseWriter, r *http.Request, relPath string) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		writeCFSMError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	clean := strings.ToLower(strings.TrimPrefix(relPath, "/"))
	if data, ct, ok := cfsmassets.OpenSharedFile(clean); ok {
		writeStaticAsset(w, r, data, ct, "public, max-age=86400")
		return
	}
	if clean == "flags/tw.svg" {
		if data, ct, ok := cfsmassets.OpenSharedFile("flags/cn.svg"); ok {
			writeStaticAsset(w, r, data, ct, "public, max-age=86400")
			return
		}
	}
	if data, ct, ok := cfsmassets.OpenSharedFile("flags/xx.svg"); ok {
		writeStaticAsset(w, r, data, ct, "public, max-age=86400")
		return
	}
	http.NotFound(w, r)
}

func (s *CFSMLocalServer) handleOSIconAsset(w http.ResponseWriter, r *http.Request, relPath string) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		writeCFSMError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	rawClean := strings.TrimPrefix(relPath, "/")
	if data, ct, ok := cfsmassets.OpenSharedFile(rawClean); ok {
		writeStaticAsset(w, r, data, ct, "public, max-age=86400")
		return
	}
	rawName := strings.TrimPrefix(rawClean, "os-icons/")
	if rawName != "" && !strings.HasPrefix(strings.ToLower(rawName), "os-") {
		if data, ct, ok := cfsmassets.OpenSharedFile("os-icons/os-" + rawName); ok {
			writeStaticAsset(w, r, data, ct, "public, max-age=86400")
			return
		}
	}
	clean := strings.ToLower(rawClean)
	if clean == "os-icons/opensuse.svg" || clean == "os-icons/os-opensuse.svg" {
		if data, ct, ok := cfsmassets.OpenSharedFile("os-icons/os-openSUSE.svg"); ok {
			writeStaticAsset(w, r, data, ct, "public, max-age=86400")
			return
		}
	}
	if data, ct, ok := cfsmassets.OpenSharedFile(clean); ok {
		writeStaticAsset(w, r, data, ct, "public, max-age=86400")
		return
	}
	name := strings.TrimPrefix(clean, "os-icons/")
	if name != "" && !strings.HasPrefix(name, "os-") {
		if data, ct, ok := cfsmassets.OpenSharedFile("os-icons/os-" + name); ok {
			writeStaticAsset(w, r, data, ct, "public, max-age=86400")
			return
		}
	}
	if data, ct, ok := cfsmassets.OpenSharedFile("os-icons/os-unknown.svg"); ok {
		writeStaticAsset(w, r, data, ct, "public, max-age=86400")
		return
	}
	http.NotFound(w, r)
}

func (s *CFSMLocalServer) handleThemeCatalog(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeCFSMError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	cacheDir := s.effectiveCacheDir()
	manifestThemes := cfsmassets.ThemeList()
	items := make([]map[string]any, 0, len(manifestThemes))
	for _, t := range manifestThemes {
		if t.Official || strings.EqualFold(t.ID, "official-default") {
			continue
		}
		cached := false
		if !t.Bundled && cacheDir != "" && t.ThemeURL != "" {
			cached = isThemeCachedOnDisk(cacheDir, t.ThemeURL)
		}
		repoURL := ""
		if t.Repo != "" {
			repoURL = "https://github.com/" + strings.TrimPrefix(t.Repo, "/")
		}
		items = append(items, map[string]any{
			"id":          t.ID,
			"title":       t.Name,
			"cover":       t.PreviewURL,
			"tags":        t.Tags,
			"description": t.Description,
			"url":         repoURL,
			"branch":      t.Branch,
			"author":      t.Author,
			"license":     t.License,
			"bundled":     t.Bundled,
			"cached":      cached,
		})
	}
	writeCFSMJSON(w, http.StatusOK, map[string]any{
		"schema": 1,
		"themes": items,
	})
}

func (s *CFSMLocalServer) handleAPIConfig(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeCFSMError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	if !s.verifyRequestToken(r) {
		writeCFSMError(w, http.StatusUnauthorized, "unauthorized")
		return
	}

	resolved := s.resolveActiveTheme(extractCFSMRequestThemeOverride(r))
	opts := s.getThemeOptionsFor(resolved.activeID)
	manifest := cfsmassets.Manifest()
	version := strings.TrimSpace(manifest.UpstreamPanel.Version)
	if version == "" {
		version = "2.8.8 Beta3"
	}

	var rawSysCfg map[string]any
	if s.hub != nil {
		_, rawSysCfg, _, _ = s.hub.GetRawCFSMState()
	}
	sysStr := func(key, fallback string) string {
		if rawSysCfg != nil {
			if v, ok := rawSysCfg[key].(string); ok && strings.TrimSpace(v) != "" {
				return strings.TrimSpace(v)
			}
		}
		return fallback
	}

	writeCFSMJSON(w, http.StatusOK, map[string]any{
		"version":                     version,
		"is_public":                   true,
		"authorization":               true,
		"turnstile_enabled":           false,
		"turnstile_login_enabled":     false,
		"turnstile_site_key":          "",
		"custom_ct_name":              sysStr("custom_ct_name", "电信"),
		"custom_cu_name":              sysStr("custom_cu_name", "联通"),
		"custom_cm_name":              sysStr("custom_cm_name", "移动"),
		"custom_bd_name":              sysStr("custom_bd_name", "BGP"),
		"node_1_name":                 sysStr("node_1_name", "Node 1"),
		"node_2_name":                 sysStr("node_2_name", "Node 2"),
		"node_3_name":                 sysStr("node_3_name", "Node 3"),
		"node_4_name":                 sysStr("node_4_name", "Node 4"),
		"site_title":                  resolved.siteTitle,
		"display_mode":                sysStr("display_mode", "bar"),
		"preferred_theme":             "auto",
		"default_language":            "auto",
		"theme_options":               opts,
		"verified":                    true,
		"turnstile_verified":          nil,
		"frontend_ws_timeout_minutes": 0,
		"long_history_points":         120,
		"latency_window": map[string]any{
			"points": 20,
			"hours":  2,
		},
	})
}

func (s *CFSMLocalServer) handleAPIThemeOptions(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeCFSMError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	if !s.verifyRequestToken(r) {
		writeCFSMError(w, http.StatusUnauthorized, "unauthorized")
		return
	}
	rawBody, err := io.ReadAll(io.LimitReader(r.Body, 512<<10))
	if err != nil {
		writeCFSMError(w, http.StatusBadRequest, "invalidJson")
		return
	}
	var payload map[string]any
	if err := json.Unmarshal(rawBody, &payload); err != nil {
		writeCFSMError(w, http.StatusBadRequest, "invalidJson")
		return
	}
	rawOpts, exists := payload["theme_options"]
	if !exists || rawOpts == nil {
		writeCFSMError(w, http.StatusBadRequest, "invalidThemeOptionsFormat")
		return
	}
	optsMap, ok := rawOpts.(map[string]any)
	if !ok {
		writeCFSMError(w, http.StatusBadRequest, "invalidThemeOptionsFormat")
		return
	}

	resolved := s.resolveActiveTheme(extractCFSMRequestThemeOverride(r))
	if err := s.setThemeOptionsFor(resolved.activeID, optsMap); err != nil {
		writeCFSMError(w, http.StatusInternalServerError, "saveThemeOptionsFailed")
		return
	}
	if s.hub != nil {
		s.launchLocalToCloudOptionsPush(cloneAnyMap(optsMap))
	}

	writeCFSMJSON(w, http.StatusOK, map[string]any{
		"success":       true,
		"theme_options": optsMap,
		"message":       "updateSuccess",
	})
}

func (s *CFSMLocalServer) handleAPIServers(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeCFSMError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	if !s.verifyRequestToken(r) {
		writeCFSMError(w, http.StatusUnauthorized, "unauthorized")
		return
	}
	resp := s.buildServersPayload(r.Context())
	writeCFSMJSON(w, http.StatusOK, resp)
}

func (s *CFSMLocalServer) handleAPIServer(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeCFSMError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	if !s.verifyRequestToken(r) {
		writeCFSMError(w, http.StatusUnauthorized, "unauthorized")
		return
	}
	id := strings.TrimSpace(r.URL.Query().Get("id"))
	if id == "" {
		writeCFSMError(w, http.StatusBadRequest, "Missing ID")
		return
	}
	srv, ok := s.buildSingleServerPayload(r.Context(), id)
	if !ok {
		writeCFSMError(w, http.StatusNotFound, "Server not found")
		return
	}
	writeCFSMJSON(w, http.StatusOK, srv)
}

func (s *CFSMLocalServer) handleAPIHistoryAll(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeCFSMError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	if !s.verifyRequestToken(r) {
		writeCFSMError(w, http.StatusUnauthorized, "unauthorized")
		return
	}
	id := strings.TrimSpace(r.URL.Query().Get("id"))
	if id == "" {
		writeCFSMError(w, http.StatusBadRequest, "Missing ID")
		return
	}
	hours := 24.0
	if hStr := strings.TrimSpace(r.URL.Query().Get("hours")); hStr != "" {
		parsed, err := strconv.ParseFloat(hStr, 64)
		if err != nil || math.IsNaN(parsed) || math.IsInf(parsed, 0) || parsed <= 0 || parsed > 168 {
			writeCFSMError(w, http.StatusBadRequest, "Invalid hours parameter")
			return
		}
		hours = snapClosestAllowedHours(parsed)
	}

	if s.hub != nil {
		if rows, ok := s.hub.FetchCFSMHistoryRaw(r.Context(), id, hours); ok {
			writeCFSMJSON(w, http.StatusOK, rows)
			return
		}
	}
	rows := s.buildLocalHistoryRows(r.Context(), id, hours)
	writeCFSMJSON(w, http.StatusOK, rows)
}

func snapClosestAllowedHours(v float64) float64 {
	best := cfsmAllowedHours[0]
	bestDiff := math.Abs(v - best)
	for _, cand := range cfsmAllowedHours[1:] {
		if d := math.Abs(v - cand); d < bestDiff {
			best = cand
			bestDiff = d
		}
	}
	return best
}

func (s *CFSMLocalServer) handleAPIWS(w http.ResponseWriter, r *http.Request) {
	if !s.verifyRequestToken(r) {
		writeCFSMError(w, http.StatusUnauthorized, "unauthorized")
		return
	}
	scope := strings.TrimSpace(r.URL.Query().Get("subscribe"))
	if scope == "" {
		scope = "all"
	}

	conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{
		OriginPatterns: []string{
			"127.0.0.1", "127.0.0.1:*",
			"localhost", "localhost:*",
			"[::1]", "[::1]:*",
			"wails.localhost", "wails.localhost:*",
		},
	})
	if err != nil {
		return
	}
	conn.SetReadLimit(64 << 10)
	defer conn.CloseNow()

	client := &cfsmLocalWSClient{
		scope:      scope,
		subscribed: true,
		ids:        make(map[string]struct{}),
		sendCh:     make(chan []byte, 32),
	}
	if !strings.EqualFold(scope, "all") {
		client.ids[strings.ToLower(scope)] = struct{}{}
	}
	if !s.registerWSClient(client) {
		_ = conn.Close(websocket.StatusTryAgainLater, "too many clients")
		return
	}
	defer s.unregisterWSClient(client)

	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()

	helloRaw, _ := json.Marshal(map[string]any{
		"type":       "hello",
		"ts":         time.Now().UTC().UnixMilli(),
		"subscribed": scope,
	})
	if err := conn.Write(ctx, websocket.MessageText, helloRaw); err != nil {
		return
	}

	readDone := make(chan struct{})
	go func() {
		defer close(readDone)
		defer cancel()
		for {
			_, data, rerr := conn.Read(ctx)
			if rerr != nil {
				return
			}
			var msg struct {
				Type  string   `json:"type"`
				Scope string   `json:"scope"`
				IDs   []string `json:"ids"`
			}
			if json.Unmarshal(data, &msg) != nil {
				continue
			}
			switch strings.ToLower(strings.TrimSpace(msg.Type)) {
			case "ping":
				pongRaw, _ := json.Marshal(map[string]any{
					"type": "pong",
					"ts":   time.Now().UTC().UnixMilli(),
				})
				client.trySend(pongRaw)
			case "subscribe":
				nextScope := strings.TrimSpace(msg.Scope)
				if nextScope == "" {
					nextScope = scope
				}
				ids := msg.IDs
				if len(ids) > cfsmMaxSubscribeIDs {
					ids = ids[:cfsmMaxSubscribeIDs]
				}
				nextIDs := make(map[string]struct{}, len(ids))
				for _, id := range ids {
					clean := strings.ToLower(strings.TrimSpace(id))
					if clean != "" && len(clean) <= 64 {
						nextIDs[clean] = struct{}{}
					}
				}
				client.mu.Lock()
				client.scope = nextScope
				client.ids = nextIDs
				client.subscribed = true
				client.mu.Unlock()
				ackRaw, _ := json.Marshal(map[string]any{
					"type":       "subscribed",
					"ts":         time.Now().UTC().UnixMilli(),
					"subscribed": nextScope,
					"count":      len(nextIDs),
				})
				client.trySend(ackRaw)
			}
		}
	}()

	for {
		select {
		case <-ctx.Done():
			return
		case <-readDone:
			return
		case raw, ok := <-client.sendCh:
			if !ok {
				return
			}
			wctx, wcancel := context.WithTimeout(ctx, 5*time.Second)
			werr := conn.Write(wctx, websocket.MessageText, raw)
			wcancel()
			if werr != nil {
				return
			}
		}
	}
}

func (c *cfsmLocalWSClient) trySend(raw []byte) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	if c.closed {
		return
	}
	select {
	case c.sendCh <- raw:
	default:
	}
}

func (c *cfsmLocalWSClient) close() {
	c.mu.Lock()
	if !c.closed {
		c.closed = true
		close(c.sendCh)
	}
	c.mu.Unlock()
}

func (c *cfsmLocalWSClient) accepts(serverID string) bool {
	key := strings.ToLower(strings.TrimSpace(serverID))
	if key == "" {
		return false
	}
	c.mu.RLock()
	defer c.mu.RUnlock()
	if !c.subscribed {
		return false
	}
	if !strings.EqualFold(c.scope, "all") {
		return strings.EqualFold(c.scope, serverID)
	}
	if len(c.ids) == 0 {
		return true
	}
	_, ok := c.ids[key]
	return ok
}

func (s *CFSMLocalServer) registerWSClient(c *cfsmLocalWSClient) bool {
	s.wsMu.Lock()
	defer s.wsMu.Unlock()
	if s.wsClosed || len(s.wsClients) >= cfsmMaxWSClients {
		return false
	}
	s.wsClients[c] = struct{}{}
	return true
}

func (s *CFSMLocalServer) unregisterWSClient(c *cfsmLocalWSClient) {
	s.wsMu.Lock()
	delete(s.wsClients, c)
	s.wsMu.Unlock()
	c.close()
}

func (s *CFSMLocalServer) onTelemetryEvent(ev ProbeTelemetryEvent) {
	if len(ev.Frames) == 0 {
		return
	}
	s.wsMu.RLock()
	if len(s.wsClients) == 0 {
		s.wsMu.RUnlock()
		return
	}
	clients := make([]*cfsmLocalWSClient, 0, len(s.wsClients))
	for c := range s.wsClients {
		clients = append(clients, c)
	}
	s.wsMu.RUnlock()

	nowMs := time.Now().UTC().UnixMilli()
	var (
		rawServers   map[string]map[string]any
		serverToHost map[string]string
	)
	if s.hub != nil {
		rawServers, _, serverToHost, _ = s.hub.GetRawCFSMState()
	}
	hostToServerID := make(map[string]string, len(serverToHost))
	for sidLower, hid := range serverToHost {
		hostToServerID[strings.ToLower(hid)] = sidLower
	}

	type frameUpdate struct {
		serverID string
		sample   map[string]any
		tsMs     int64
	}
	updatesByFrame := make([]frameUpdate, 0, len(ev.Frames))
	for _, f := range ev.Frames {
		if strings.TrimSpace(f.HostID) == "" {
			continue
		}
		tsMs := nowMs
		if parsed := parseTelemetryReportedAt(f.ReportedAt); !parsed.IsZero() {
			tsMs = parsed.UnixMilli()
		}
		data := map[string]any{
			"cpu":            f.CPUPct,
			"ram_used":       f.MemUsedMB,
			"ram_total":      f.MemTotalMB,
			"swap_used":      f.SwapUsedMB,
			"net_in_speed":   f.NetRxBps,
			"net_out_speed":  f.NetTxBps,
			"net_rx_monthly": f.MonthRxBytes,
			"net_tx_monthly": f.MonthTxBytes,
			"last_updated":   tsMs,
			"timestamp":      tsMs,
		}
		if f.CarrierRTTMs.CT > 0 {
			data["ping_ct"] = f.CarrierRTTMs.CT
			data["loss_ct"] = f.LossPct
		}
		if f.CarrierRTTMs.CU > 0 {
			data["ping_cu"] = f.CarrierRTTMs.CU
			data["loss_cu"] = f.LossPct
		}
		if f.CarrierRTTMs.CM > 0 {
			data["ping_cm"] = f.CarrierRTTMs.CM
			data["loss_cm"] = f.LossPct
		}
		if sidLower, ok := hostToServerID[strings.ToLower(f.HostID)]; ok {
			if raw, ok2 := rawServers[sidLower]; ok2 {
				if dt, okDT := cfsmFloat(raw["disk_total"]); okDT && dt > 0 {
					data["disk_total"] = dt
					if f.DiskUsedPct > 0 {
						data["disk_used"] = math.Round(dt * f.DiskUsedPct / 100.0)
					}
				}
				if st, okST := cfsmFloat(raw["swap_total"]); okST && st > 0 {
					data["swap_total"] = st
				}
				if d, okD := raw["disk"].(map[string]any); okD && len(d) > 0 {
					data["disk"] = cloneAnyMap(d)
				}
			}
		}
		updatesByFrame = append(updatesByFrame, frameUpdate{
			serverID: f.HostID,
			sample:   data,
			tsMs:     tsMs,
		})
	}
	if len(updatesByFrame) == 0 {
		return
	}

	for _, client := range clients {
		matched := make([]map[string]any, 0, len(updatesByFrame))
		for _, fu := range updatesByFrame {
			if !client.accepts(fu.serverID) {
				continue
			}
			matched = append(matched, map[string]any{
				"serverId": fu.serverID,
				"samples": []map[string]any{
					{
						"ts":   fu.tsMs,
						"data": fu.sample,
					},
				},
			})
		}
		if len(matched) == 0 {
			continue
		}
		raw, err := json.Marshal(map[string]any{
			"type":    "batchUpdate",
			"ts":      nowMs,
			"updates": matched,
		})
		if err == nil {
			client.trySend(raw)
		}
	}
}

func (s *CFSMLocalServer) buildServersPayload(ctx context.Context) map[string]any {
	servers, latestUpdates, sysConfig := s.assembleFusedServers(ctx, true)
	nowMs := time.Now().UTC().UnixMilli()

	var (
		globalOnline   int
		globalSpeedIn  float64
		globalSpeedOut float64
		globalNetRx    float64
		globalNetTx    float64
	)
	regionStats := make(map[string]int)
	for _, srv := range servers {
		lastUpd, _ := cfsmFloat(srv["last_updated"])
		online := lastUpd > 0 && (nowMs-int64(lastUpd)) < cfsmOnlineWindowMs
		if b, ok := srv["is_online"].(bool); ok {
			online = b
		}
		if online {
			globalOnline++
			if v, ok := cfsmFloat(srv["net_in_speed"]); ok {
				globalSpeedIn += v
			}
			if v, ok := cfsmFloat(srv["net_out_speed"]); ok {
				globalSpeedOut += v
			}
		}
		if v, ok := cfsmFloat(srv["net_rx"]); ok {
			globalNetRx += v
		}
		if v, ok := cfsmFloat(srv["net_tx"]); ok {
			globalNetTx += v
		}
		if reg := strings.ToUpper(strings.TrimSpace(firstCFSMString(srv, "region"))); reg != "" {
			regionStats[reg]++
		}
	}

	return map[string]any{
		"servers":             servers,
		"latestReportUpdates": latestUpdates,
		"stats": map[string]any{
			"total":          len(servers),
			"online":         globalOnline,
			"offline":        len(servers) - globalOnline,
			"globalSpeedIn":  globalSpeedIn,
			"globalSpeedOut": globalSpeedOut,
			"globalNetTx":    globalNetTx,
			"globalNetRx":    globalNetRx,
		},
		"regionStats": regionStats,
		"sysConfig":   sysConfig,
	}
}

func (s *CFSMLocalServer) buildSingleServerPayload(ctx context.Context, targetID string) (map[string]any, bool) {
	servers, latestUpdates, _ := s.assembleFusedServers(ctx, false)
	var serverToHost map[string]string
	if s.hub != nil {
		_, _, serverToHost, _ = s.hub.GetRawCFSMState()
	}

	wantHostID := targetID
	if mapped, ok := serverToHost[strings.ToLower(targetID)]; ok && mapped != "" {
		wantHostID = mapped
	}

	for _, srv := range servers {
		sid := firstCFSMString(srv, "id")
		if strings.EqualFold(sid, targetID) || strings.EqualFold(sid, wantHostID) {
			delete(srv, "ping")
			delete(srv, "loss")
			var matchedUpdates []map[string]any
			for _, u := range latestUpdates {
				if strings.EqualFold(firstCFSMString(u, "serverId"), sid) {
					matchedUpdates = append(matchedUpdates, u)
				}
			}
			if matchedUpdates == nil {
				matchedUpdates = []map[string]any{}
			}
			srv["latestReportUpdates"] = matchedUpdates
			srv["sysConfig"] = map[string]any{
				"long_history_points": 120,
			}
			return srv, true
		}
	}
	return nil, false
}

func (s *CFSMLocalServer) assembleFusedServers(ctx context.Context, includeLatencyWindow bool) ([]map[string]any, []map[string]any, map[string]any) {
	var (
		rawServers    map[string]map[string]any
		rawSysConfig  map[string]any
		serverToHost  map[string]string
		framesByHost  = make(map[string]HostTelemetryFrame)
		panelByServer = make(map[string]CFPanelServerDTO)
		hosts         []store.HostRecord
	)
	if s.hub != nil {
		rawServers, rawSysConfig, serverToHost, _ = s.hub.GetRawCFSMState()
		frames, panelSrvs := s.hub.GetLocalFusionSnapshot()
		for _, f := range frames {
			if fid := strings.TrimSpace(f.HostID); fid != "" && !isBogusCFSMCacheKey(fid) {
				framesByHost[strings.ToLower(fid)] = f
			}
		}
		for _, ps := range panelSrvs {
			if sid := strings.TrimSpace(ps.ServerID); sid != "" && !isBogusCFSMCacheKey(sid) {
				panelByServer[strings.ToLower(sid)] = ps
			}
		}
	}
	if s.store != nil {
		hosts, _ = s.store.ListHosts(ctx)
	}

	usedRawKeys := make(map[string]bool)
	usedPanelKeys := make(map[string]bool)
	usedFrameKeys := make(map[string]bool)

	hostToRawKey := make(map[string]string)
	for sidLower, hid := range serverToHost {
		hostToRawKey[strings.ToLower(hid)] = sidLower
	}

	nowMs := time.Now().UTC().UnixMilli()
	servers := make([]map[string]any, 0, len(hosts)+len(rawServers))
	latestUpdates := make([]map[string]any, 0, len(hosts)+len(rawServers))

	sortOrder := 0
	for _, h := range hosts {
		var matchedRaw map[string]any
		var matchedDTO *CFPanelServerDTO
		if rk, ok := hostToRawKey[strings.ToLower(h.ID)]; ok {
			if r, ok2 := rawServers[rk]; ok2 {
				matchedRaw = r
				usedRawKeys[rk] = true
			}
			if dto, ok2 := panelByServer[rk]; ok2 {
				cp := dto
				matchedDTO = &cp
				usedPanelKeys[rk] = true
			}
		}
		if matchedRaw == nil {
			for rk, r := range rawServers {
				if usedRawKeys[rk] {
					continue
				}
				if matched := matchRouteHelmHostForCFSM([]store.HostRecord{h}, firstCFSMString(r, "id", "server_id"), firstCFSMString(r, "name"), firstCFSMString(r, "ip")); matched != nil {
					matchedRaw = r
					usedRawKeys[rk] = true
					if dto, ok2 := panelByServer[rk]; ok2 {
						cp := dto
						matchedDTO = &cp
						usedPanelKeys[rk] = true
					}
					break
				}
			}
		}
		if matchedDTO == nil {
			for pk, dto := range panelByServer {
				if usedPanelKeys[pk] {
					continue
				}
				if strings.EqualFold(dto.BoundHostID, h.ID) ||
					matchRouteHelmHostForCFSM([]store.HostRecord{h}, dto.ServerID, dto.Name, dto.IP) != nil {
					cp := dto
					matchedDTO = &cp
					usedPanelKeys[pk] = true
					break
				}
			}
		}

		var framePtr *HostTelemetryFrame
		if f, ok := framesByHost[strings.ToLower(h.ID)]; ok {
			cp := f
			framePtr = &cp
			usedFrameKeys[strings.ToLower(h.ID)] = true
		} else if matchedDTO != nil {
			if sidLower := strings.ToLower(strings.TrimSpace(matchedDTO.ServerID)); sidLower != "" {
				if f, ok := framesByHost[sidLower]; ok {
					cp := f
					framePtr = &cp
					usedFrameKeys[sidLower] = true
				}
			}
		} else if matchedRaw != nil {
			if sidLower := strings.ToLower(strings.TrimSpace(firstCFSMString(matchedRaw, "id", "server_id", "serverId"))); sidLower != "" {
				if f, ok := framesByHost[sidLower]; ok {
					cp := f
					framePtr = &cp
					usedFrameKeys[sidLower] = true
				}
			}
		}

		// Hosts without a probe installed (no live/cached telemetry frame and no matched CFSM server)
		// must not be synthesized into Monitoring Dashboard server entries.
		if matchedRaw == nil && matchedDTO == nil && framePtr == nil {
			continue
		}

		srv := synthesizeCFSMServer(&h, matchedRaw, matchedDTO, framePtr, sortOrder, nowMs, includeLatencyWindow)
		sortOrder++
		servers = append(servers, srv)
		if upd := buildLatestReportUpdateForServer(srv, nowMs); upd != nil {
			latestUpdates = append(latestUpdates, upd)
		}
	}

	remainingRawKeys := make([]string, 0, len(rawServers))
	for rk := range rawServers {
		if !usedRawKeys[rk] && !isBogusCFSMCacheKey(rk) {
			remainingRawKeys = append(remainingRawKeys, rk)
		}
	}
	sort.Strings(remainingRawKeys)
	for _, rk := range remainingRawKeys {
		raw := rawServers[rk]
		sid := firstCFSMString(raw, "id", "server_id", "serverId")
		if sid == "" {
			sid = rk
		}
		var dtoPtr *CFPanelServerDTO
		if dto, ok := panelByServer[rk]; ok {
			cp := dto
			dtoPtr = &cp
			usedPanelKeys[rk] = true
		}
		var framePtr *HostTelemetryFrame
		if f, ok := framesByHost[strings.ToLower(sid)]; ok {
			cp := f
			framePtr = &cp
			usedFrameKeys[strings.ToLower(sid)] = true
		}
		srv := synthesizeCFSMServer(nil, raw, dtoPtr, framePtr, sortOrder, nowMs, includeLatencyWindow)
		sortOrder++
		servers = append(servers, srv)
		if upd := buildLatestReportUpdateForServer(srv, nowMs); upd != nil {
			latestUpdates = append(latestUpdates, upd)
		}
	}

	remainingPanelKeys := make([]string, 0, len(panelByServer))
	for pk := range panelByServer {
		if !usedPanelKeys[pk] {
			remainingPanelKeys = append(remainingPanelKeys, pk)
		}
	}
	sort.Strings(remainingPanelKeys)
	for _, pk := range remainingPanelKeys {
		dto := panelByServer[pk]
		var framePtr *HostTelemetryFrame
		if f, ok := framesByHost[strings.ToLower(dto.ServerID)]; ok {
			cp := f
			framePtr = &cp
			usedFrameKeys[strings.ToLower(dto.ServerID)] = true
		}
		srv := synthesizeCFSMServer(nil, nil, &dto, framePtr, sortOrder, nowMs, includeLatencyWindow)
		sortOrder++
		servers = append(servers, srv)
		if upd := buildLatestReportUpdateForServer(srv, nowMs); upd != nil {
			latestUpdates = append(latestUpdates, upd)
		}
	}

	remainingFrames := make([]string, 0, len(framesByHost))
	for fk := range framesByHost {
		if !usedFrameKeys[fk] {
			remainingFrames = append(remainingFrames, fk)
		}
	}
	sort.Strings(remainingFrames)
	for _, fk := range remainingFrames {
		f := framesByHost[fk]
		srv := synthesizeCFSMServer(nil, nil, nil, &f, sortOrder, nowMs, includeLatencyWindow)
		sortOrder++
		servers = append(servers, srv)
		if upd := buildLatestReportUpdateForServer(srv, nowMs); upd != nil {
			latestUpdates = append(latestUpdates, upd)
		}
	}

	sysConfig := map[string]any{
		"show_price":             true,
		"show_expire":            true,
		"show_tf":                true,
		"show_three_net_details": true,
		"custom_ct_name":         "电信",
		"custom_cu_name":         "联通",
		"custom_cm_name":         "移动",
		"custom_bd_name":         "BGP",
		"node_1_name":            "Node 1",
		"node_2_name":            "Node 2",
		"node_3_name":            "Node 3",
		"node_4_name":            "Node 4",
		"display_mode":           "bar",
		"latency_window": map[string]any{
			"points": 20,
			"hours":  2,
		},
	}
	for k, v := range rawSysConfig {
		sysConfig[k] = cloneAnyValue(v)
	}
	return servers, latestUpdates, sysConfig
}

func synthesizeCFSMServer(
	host *store.HostRecord,
	raw map[string]any,
	dto *CFPanelServerDTO,
	frame *HostTelemetryFrame,
	sortOrder int,
	nowMs int64,
	includeLatencyWindow bool,
) map[string]any {
	srv := make(map[string]any, 48)
	if raw != nil {
		for k, v := range raw {
			srv[k] = cloneAnyValue(v)
		}
	}
	delete(srv, "note")
	delete(srv, "bandwidth")
	delete(srv, "auto_update")

	setDefault := func(k string, v any) {
		if cur, exists := srv[k]; !exists || cur == nil || cur == "" {
			srv[k] = v
		}
	}

	var id, name, region, group, expireDate, trafficLimit, osName, arch, kernel, cpuInfo string
	var cpuCores int
	var ramTotalMB, diskTotalMB, diskUsedMB float64
	var tags []string

	if host != nil {
		id = host.ID
		name = host.Name
		region = normalizeRegionToISO2(host.Region)
		group = strings.TrimSpace(host.Provider)
		if group == "" {
			group = strings.TrimSpace(host.Role)
		}
		expireDate = strings.TrimSpace(host.ExpireDate)
		if host.MonthlyBwGB > 0 {
			trafficLimit = strconv.FormatFloat(host.MonthlyBwGB, 'f', -1, 64)
		}
		tags = mergeCleanPanelTags(nil, parseHostTagsJSON(host.TagsJSON))
		if strings.TrimSpace(host.FactsJSON) != "" {
			var facts map[string]any
			if json.Unmarshal([]byte(host.FactsJSON), &facts) == nil {
				osName = firstCFSMString(facts, "os")
				arch = firstCFSMString(facts, "arch")
				kernel = firstCFSMString(facts, "kernel", "kernelVersion")
				cpuInfo = firstCFSMString(facts, "cpuModel", "cpuInfo")
				if c, ok := cfsmFloat(facts["cpuCores"]); ok && c > 0 {
					cpuCores = int(math.Round(c))
				}
				if r, ok := cfsmFloat(facts["ramTotalMb"]); ok && r > 0 {
					ramTotalMB = r
				}
				if d, ok := cfsmFloat(facts["diskTotalGb"]); ok && d > 0 {
					diskTotalMB = math.Round(d * 1024)
				}
				if du, ok := cfsmFloat(facts["diskUsedGb"]); ok && du > 0 {
					diskUsedMB = math.Round(du * 1024)
				}
			}
		}
	}
	if dto != nil {
		if id == "" {
			id = dto.ServerID
		}
		if name == "" {
			name = dto.Name
		}
		if region == "" {
			region = normalizeRegionToISO2(dto.Region)
		}
		if group == "" {
			group = strings.TrimSpace(dto.Provider)
		}
		if osName == "" {
			osName = dto.OS
		}
		if arch == "" {
			arch = dto.Arch
		}
		if cpuCores == 0 && dto.CPUCores > 0 {
			cpuCores = dto.CPUCores
		}
		if ramTotalMB == 0 && dto.MemTotalMB > 0 {
			ramTotalMB = float64(dto.MemTotalMB)
		}
		if diskTotalMB == 0 && dto.DiskTotalGB > 0 {
			diskTotalMB = math.Round(dto.DiskTotalGB * 1024)
		}
		if diskUsedMB == 0 && dto.DiskUsedGB > 0 {
			diskUsedMB = math.Round(dto.DiskUsedGB * 1024)
		}
		tags = mergeCleanPanelTags(tags, dto.Tags)
	}
	if frame != nil && id == "" {
		id = frame.HostID
	}
	if name == "" {
		name = firstCFSMString(srv, "name", "hostname", "id")
	}
	if name == "" {
		name = id
	}

	srv["id"] = id
	setDefault("name", name)
	if host != nil && host.Name != "" {
		srv["name"] = host.Name
	}
	if region != "" {
		setDefault("region", region)
	} else {
		setDefault("region", normalizeRegionToISO2(firstCFSMString(srv, "region")))
	}
	if group == "" {
		group = "Default"
	}
	setDefault("server_group", group)
	if len(tags) > 0 {
		setDefault("tags", strings.Join(tags, ","))
	} else {
		setDefault("tags", "")
	}
	setDefault("price", "")
	setDefault("billing_cycle", "month")
	setDefault("auto_renewal", "0")
	setDefault("currency", "¥")
	setDefault("expire_date", expireDate)
	setDefault("traffic_limit", trafficLimit)
	setDefault("traffic_calc_type", "total")
	setDefault("reset_day", 1)
	setDefault("report_interval", 60)
	setDefault("wss_report_interval", 2)
	setDefault("is_hidden", "0")
	setDefault("sort_order", sortOrder)
	setDefault("load_avg", "0.00 0.00 0.00")
	setDefault("processes", 0)
	setDefault("tcp_conn", 0)
	setDefault("udp_conn", 0)
	setDefault("cpu_cores", cpuCores)
	setDefault("cpu_info", cpuInfo)
	setDefault("gpu_info", "")
	setDefault("os", osName)
	setDefault("arch", arch)
	setDefault("kernel_version", kernel)
	setDefault("ip_v4", "1")
	setDefault("ip_v6", "0")

	if ramTotalMB > 0 {
		setDefault("ram_total", ramTotalMB)
	} else {
		setDefault("ram_total", 0)
	}
	setDefault("ram_used", 0)
	setDefault("swap_total", 0)
	setDefault("swap_used", 0)
	if diskTotalMB > 0 {
		setDefault("disk_total", diskTotalMB)
	} else {
		setDefault("disk_total", 0)
	}
	if diskUsedMB > 0 {
		setDefault("disk_used", diskUsedMB)
	} else {
		setDefault("disk_used", 0)
	}
	setDefault("cpu", 0.0)
	setDefault("net_in_speed", 0)
	setDefault("net_out_speed", 0)
	setDefault("net_rx", 0)
	setDefault("net_tx", 0)
	setDefault("net_rx_monthly", 0)
	setDefault("net_tx_monthly", 0)
	setDefault("boot_time", "")

	hasRawField := func(k string) bool {
		if raw == nil {
			return false
		}
		v, ok := raw[k]
		if !ok || v == nil {
			return false
		}
		if sVal, okStr := v.(string); okStr {
			return strings.TrimSpace(sVal) != ""
		}
		return true
	}
	rawLastUpdMs := int64(0)
	if raw != nil {
		if lu, ok := cfsmFloat(raw["last_updated"]); ok && lu > 0 {
			rawLastUpdMs = int64(lu)
		}
	}

	online := false
	if dto != nil && frame == nil {
		online = dto.Online
		if raw == nil {
			srv["cpu"] = dto.CPUPct
			if dto.MemTotalMB > 0 {
				srv["ram_total"] = dto.MemTotalMB
			}
			srv["ram_used"] = dto.MemUsedMB
			if dt, ok := cfsmFloat(srv["disk_total"]); ok && dt > 0 && dto.DiskUsedPct > 0 {
				srv["disk_used"] = math.Round(dt * dto.DiskUsedPct / 100.0)
			}
			srv["net_in_speed"] = dto.NetInSpeed
			srv["net_out_speed"] = dto.NetOutSpeed
			if dto.MonthRxBytes > 0 {
				srv["net_rx_monthly"] = dto.MonthRxBytes
				setDefault("net_rx", dto.MonthRxBytes)
			}
			if dto.MonthTxBytes > 0 {
				srv["net_tx_monthly"] = dto.MonthTxBytes
				setDefault("net_tx", dto.MonthTxBytes)
			}
			if dto.CarrierRTTMs != nil {
				if dto.CarrierRTTMs.CT > 0 {
					srv["ping_ct"] = dto.CarrierRTTMs.CT
					srv["loss_ct"] = dto.LossPct
				}
				if dto.CarrierRTTMs.CU > 0 {
					srv["ping_cu"] = dto.CarrierRTTMs.CU
					srv["loss_cu"] = dto.LossPct
				}
				if dto.CarrierRTTMs.CM > 0 {
					srv["ping_cm"] = dto.CarrierRTTMs.CM
					srv["loss_cm"] = dto.LossPct
				}
			}
			if dto.UptimeSec > 0 {
				srv["boot_time"] = strconv.FormatInt((time.Now().Unix()-dto.UptimeSec)*1000, 10)
			}
			if dto.AgentVersion != "" {
				srv["agent_version"] = dto.AgentVersion
			}
			if t := parseTelemetryReportedAt(dto.LastUpdated); !t.IsZero() {
				ts := t.UnixMilli()
				if !online && nowMs-ts < cfsmOnlineWindowMs {
					ts = nowMs - cfsmOnlineWindowMs - 60_000
				}
				srv["last_updated"] = ts
				srv["timestamp"] = ts
			}
		} else {
			if !hasRawField("cpu") {
				srv["cpu"] = dto.CPUPct
			}
			if !hasRawField("ram_total") && dto.MemTotalMB > 0 {
				srv["ram_total"] = dto.MemTotalMB
			}
			if !hasRawField("ram_used") {
				srv["ram_used"] = dto.MemUsedMB
			}
			if !hasRawField("boot_time") && dto.UptimeSec > 0 {
				srv["boot_time"] = strconv.FormatInt((time.Now().Unix()-dto.UptimeSec)*1000, 10)
			}
			if !hasRawField("agent_version") && dto.AgentVersion != "" {
				srv["agent_version"] = dto.AgentVersion
			}
			if !hasRawField("last_updated") {
				if t := parseTelemetryReportedAt(dto.LastUpdated); !t.IsZero() {
					ts := t.UnixMilli()
					srv["last_updated"] = ts
					srv["timestamp"] = ts
				}
			}
		}
	}

	if frame != nil {
		online = frame.Online
		ts := nowMs
		if parsed := parseTelemetryReportedAt(frame.ReportedAt); !parsed.IsZero() {
			ts = parsed.UnixMilli()
		}
		frameNewerThanRaw := raw == nil || ts > rawLastUpdMs

		if frameNewerThanRaw || !hasRawField("cpu") {
			srv["cpu"] = frame.CPUPct
		}
		if frame.MemTotalMB > 0 && (frameNewerThanRaw || !hasRawField("ram_total")) {
			srv["ram_total"] = frame.MemTotalMB
		}
		if frameNewerThanRaw || !hasRawField("ram_used") {
			srv["ram_used"] = frame.MemUsedMB
		}
		if frameNewerThanRaw || !hasRawField("swap_used") {
			srv["swap_used"] = frame.SwapUsedMB
		}
		if !hasRawField("disk_used") {
			if dt, ok := cfsmFloat(srv["disk_total"]); ok && dt > 0 && frame.DiskUsedPct > 0 {
				srv["disk_used"] = math.Round(dt * frame.DiskUsedPct / 100.0)
			} else if frame.DiskUsedPct > 0 {
				if curDT, ok := cfsmFloat(srv["disk_total"]); !ok || curDT <= 0 {
					srv["disk_total"] = 102400.0
					srv["disk_used"] = math.Round(102400.0 * frame.DiskUsedPct / 100.0)
				}
			}
		}
		if frameNewerThanRaw || !hasRawField("net_in_speed") {
			srv["net_in_speed"] = frame.NetRxBps
		}
		if frameNewerThanRaw || !hasRawField("net_out_speed") {
			srv["net_out_speed"] = frame.NetTxBps
		}
		if frame.MonthRxBytes > 0 && (frameNewerThanRaw || !hasRawField("net_rx_monthly")) {
			srv["net_rx_monthly"] = frame.MonthRxBytes
			if v, ok := cfsmFloat(srv["net_rx"]); !ok || v <= 0 {
				srv["net_rx"] = frame.MonthRxBytes
			}
		}
		if frame.MonthTxBytes > 0 && (frameNewerThanRaw || !hasRawField("net_tx_monthly")) {
			srv["net_tx_monthly"] = frame.MonthTxBytes
			if v, ok := cfsmFloat(srv["net_tx"]); !ok || v <= 0 {
				srv["net_tx"] = frame.MonthTxBytes
			}
		}
		if frame.CarrierRTTMs.CT > 0 && !hasRawField("ping_ct") {
			srv["ping_ct"] = frame.CarrierRTTMs.CT
		}
		if frame.CarrierRTTMs.CT > 0 && !hasRawField("loss_ct") {
			srv["loss_ct"] = frame.LossPct
		}
		if frame.CarrierRTTMs.CU > 0 && !hasRawField("ping_cu") {
			srv["ping_cu"] = frame.CarrierRTTMs.CU
		}
		if frame.CarrierRTTMs.CU > 0 && !hasRawField("loss_cu") {
			srv["loss_cu"] = frame.LossPct
		}
		if frame.CarrierRTTMs.CM > 0 && !hasRawField("ping_cm") {
			srv["ping_cm"] = frame.CarrierRTTMs.CM
		}
		if frame.CarrierRTTMs.CM > 0 && !hasRawField("loss_cm") {
			srv["loss_cm"] = frame.LossPct
		}
		if frame.UptimeSec > 0 && !hasRawField("boot_time") {
			srv["boot_time"] = strconv.FormatInt((time.Now().Unix()-frame.UptimeSec)*1000, 10)
		}
		if frame.AgentVersion != "" && !hasRawField("agent_version") {
			srv["agent_version"] = frame.AgentVersion
		}
		if frameNewerThanRaw || !hasRawField("last_updated") {
			if !online && nowMs-ts < cfsmOnlineWindowMs {
				ts = nowMs - cfsmOnlineWindowMs - 60_000
			}
			srv["last_updated"] = ts
			srv["timestamp"] = ts
		}
	}

	if frame == nil && dto == nil && raw == nil {
		srv["last_updated"] = int64(0)
		srv["timestamp"] = int64(0)
	} else if frame == nil && dto == nil && raw != nil {
		lu, _ := cfsmFloat(srv["last_updated"])
		online = lu > 0 && (nowMs-int64(lu)) < cfsmOnlineWindowMs
		if b, ok := raw["is_online"].(bool); ok && !b {
			online = false
		}
	}

	if !online {
		if lu, ok := cfsmFloat(srv["last_updated"]); ok && lu > 0 && nowMs-int64(lu) < cfsmOnlineWindowMs {
			staleTS := nowMs - cfsmOnlineWindowMs - 60_000
			srv["last_updated"] = staleTS
			srv["timestamp"] = staleTS
		}
	}
	srv["is_online"] = online
	srv["ip_v4"] = toPublicIPReachability(srv["ip_v4"])
	srv["ip_v6"] = toPublicIPReachability(srv["ip_v6"])

	if includeLatencyWindow {
		hasRawPing := false
		if arr, ok := srv["ping"].([]any); ok && len(arr) > 0 {
			hasRawPing = true
		}
		if !hasRawPing {
			pingPts, lossPts := synthesizeLatencyWindow(frame)
			srv["ping"] = pingPts
			srv["loss"] = lossPts
		} else if _, ok := srv["loss"]; !ok {
			srv["loss"] = []map[string]any{}
		}
	}

	return srv
}

func toPublicIPReachability(v any) string {
	s := strings.ToLower(strings.TrimSpace(fmt.Sprint(v)))
	if s == "" || s == "<nil>" || s == "0" || s == "false" {
		return "0"
	}
	return "1"
}

func synthesizeLatencyWindow(frame *HostTelemetryFrame) ([]map[string]any, []map[string]any) {
	if frame == nil || len(frame.Sparkline) == 0 {
		return []map[string]any{}, []map[string]any{}
	}
	pts := frame.Sparkline
	if len(pts) > 20 {
		pts = pts[len(pts)-20:]
	}
	pingOut := make([]map[string]any, 0, len(pts))
	lossOut := make([]map[string]any, 0, len(pts))
	for _, p := range pts {
		t := parseTelemetryReportedAt(p.TS)
		if t.IsZero() {
			continue
		}
		if p.CT <= 0 && p.CU <= 0 && p.CM <= 0 {
			continue
		}
		tsMs := t.UnixMilli()
		pm := map[string]any{"ts": tsMs}
		lm := map[string]any{"ts": tsMs}
		if p.CT > 0 {
			pm["ct"] = p.CT
			lm["ct"] = frame.LossPct
		}
		if p.CU > 0 {
			pm["cu"] = p.CU
			lm["cu"] = frame.LossPct
		}
		if p.CM > 0 {
			pm["cm"] = p.CM
			lm["cm"] = frame.LossPct
		}
		pingOut = append(pingOut, pm)
		lossOut = append(lossOut, lm)
	}
	return pingOut, lossOut
}

func buildLatestReportUpdateForServer(srv map[string]any, nowMs int64) map[string]any {
	online, _ := srv["is_online"].(bool)
	if !online {
		return nil
	}
	sid := firstCFSMString(srv, "id")
	if sid == "" {
		return nil
	}
	tsMs := nowMs
	if lu, ok := cfsmFloat(srv["last_updated"]); ok && lu > 0 {
		tsMs = int64(lu)
	}
	age := nowMs - tsMs
	if age < 0 {
		age = 0
	}
	sampleData := map[string]any{
		"cpu":           srv["cpu"],
		"ram_total":     srv["ram_total"],
		"ram_used":      srv["ram_used"],
		"swap_total":    srv["swap_total"],
		"swap_used":     srv["swap_used"],
		"net_in_speed":  srv["net_in_speed"],
		"net_out_speed": srv["net_out_speed"],
	}
	return map[string]any{
		"serverId":    sid,
		"reportTs":    tsMs,
		"reportAgeMs": age,
		"samples": []map[string]any{
			{
				"ts":   tsMs,
				"data": sampleData,
			},
		},
	}
}

func (s *CFSMLocalServer) buildLocalHistoryRows(ctx context.Context, targetID string, hours float64) []map[string]any {
	var frame *HostTelemetryFrame
	if s.hub != nil {
		frame = s.hub.GetHostTelemetry(targetID)
		if frame == nil {
			_, _, srvMap, _ := s.hub.GetRawCFSMState()
			if mapped := srvMap[strings.ToLower(targetID)]; mapped != "" {
				frame = s.hub.GetHostTelemetry(mapped)
			}
		}
	}
	if frame == nil {
		return []map[string]any{}
	}

	var region, kernel string
	var diskTotalMB float64
	if s.store != nil {
		if h, err := s.store.GetHost(ctx, frame.HostID); err == nil {
			region = normalizeRegionToISO2(h.Region)
			var facts map[string]any
			if json.Unmarshal([]byte(h.FactsJSON), &facts) == nil {
				kernel = firstCFSMString(facts, "kernel", "kernelVersion")
				if d, ok := cfsmFloat(facts["diskTotalGb"]); ok && d > 0 {
					diskTotalMB = math.Round(d * 1024)
				}
			}
		}
	}

	cutoff := time.Now().UTC().Add(-time.Duration(hours * float64(time.Hour)))
	buildRow := func(pt TelemetrySparkPoint) (map[string]any, bool) {
		t := parseTelemetryReportedAt(pt.TS)
		if t.IsZero() {
			return nil, false
		}
		cpuVal := frame.CPUPct
		if pt.CPUPct != nil {
			cpuVal = *pt.CPUPct
		}
		rxVal := frame.NetRxBps
		if pt.RxBps != nil {
			rxVal = *pt.RxBps
		}
		txVal := frame.NetTxBps
		if pt.TxBps != nil {
			txVal = *pt.TxBps
		}
		row := map[string]any{
			"timestamp":      t.UnixMilli(),
			"cpu":            cpuVal,
			"ram_total":      frame.MemTotalMB,
			"ram_used":       frame.MemUsedMB,
			"swap_total":     0,
			"swap_used":      frame.SwapUsedMB,
			"net_in_speed":   rxVal,
			"net_out_speed":  txVal,
			"load_avg":       "0.00 0.00 0.00",
			"region":         region,
			"kernel_version": kernel,
		}
		if diskTotalMB > 0 {
			row["disk_total"] = diskTotalMB
			row["disk_used"] = math.Round(diskTotalMB * frame.DiskUsedPct / 100.0)
		}
		if pt.CT > 0 {
			row["ping_ct"] = pt.CT
			row["loss_ct"] = frame.LossPct
		}
		if pt.CU > 0 {
			row["ping_cu"] = pt.CU
			row["loss_cu"] = frame.LossPct
		}
		if pt.CM > 0 {
			row["ping_cm"] = pt.CM
			row["loss_cm"] = frame.LossPct
		}
		return row, true
	}

	rows := make([]map[string]any, 0, len(frame.Sparkline))
	allRows := make([]map[string]any, 0, len(frame.Sparkline))
	for _, pt := range frame.Sparkline {
		row, ok := buildRow(pt)
		if !ok {
			continue
		}
		allRows = append(allRows, row)
		if t := parseTelemetryReportedAt(pt.TS); !t.Before(cutoff) {
			rows = append(rows, row)
		}
	}
	if len(rows) == 0 && len(allRows) > 0 {
		rows = allRows
	}
	if len(rows) == 0 {
		ts := time.Now().UTC().UnixMilli()
		if t := parseTelemetryReportedAt(frame.ReportedAt); !t.IsZero() {
			ts = t.UnixMilli()
		}
		row := map[string]any{
			"timestamp":      ts,
			"cpu":            frame.CPUPct,
			"ram_total":      frame.MemTotalMB,
			"ram_used":       frame.MemUsedMB,
			"swap_used":      frame.SwapUsedMB,
			"net_in_speed":   frame.NetRxBps,
			"net_out_speed":  frame.NetTxBps,
			"region":         region,
			"kernel_version": kernel,
		}
		if frame.CarrierRTTMs.CT > 0 {
			row["ping_ct"] = frame.CarrierRTTMs.CT
			row["loss_ct"] = frame.LossPct
		}
		if frame.CarrierRTTMs.CU > 0 {
			row["ping_cu"] = frame.CarrierRTTMs.CU
			row["loss_cu"] = frame.LossPct
		}
		if frame.CarrierRTTMs.CM > 0 {
			row["ping_cm"] = frame.CarrierRTTMs.CM
			row["loss_cm"] = frame.LossPct
		}
		rows = append(rows, row)
	}
	return rows
}

func normalizeRegionToISO2(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	low := strings.ToLower(s)
	if code, ok := regionNameToISO2[low]; ok {
		return code
	}
	if len(s) == 2 && isASCIIAlpha(s[0]) && isASCIIAlpha(s[1]) {
		return strings.ToUpper(s)
	}
	for k, code := range regionNameToISO2 {
		if len(k) >= 4 && strings.Contains(low, k) {
			return code
		}
	}
	if idx := strings.IndexAny(s, "-_ "); idx == 2 && isASCIIAlpha(s[0]) && isASCIIAlpha(s[1]) {
		return strings.ToUpper(s[:2])
	}
	return ""
}

func isASCIIAlpha(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z')
}

func injectLocalCFSMHTML(rawHTML, siteTitle, sessionToken string) string {
	return injectLocalCFSMHTMLWithFallback(rawHTML, siteTitle, sessionToken, "", "")
}

func injectLocalCFSMHTMLWithFallback(rawHTML, siteTitle, sessionToken, requestedTheme, fallbackTheme string) string {
	out := reStripCSPMeta.ReplaceAllString(rawHTML, "")
	out = reStripExternalFontLinks.ReplaceAllString(out, "")
	out = reThemeAssetAttr.ReplaceAllString(out, `$1=$2/$3/`)

	title := strings.TrimSpace(siteTitle)
	if title == "" {
		title = cfsmDefaultTitle
	}
	safeTitle := html.EscapeString(title)
	if reTitleTag.MatchString(out) {
		out = reTitleTag.ReplaceAllString(out, "<title>"+safeTitle+"</title>")
	} else if reHeadCloseTag.MatchString(out) {
		out = reHeadCloseTag.ReplaceAllString(out, "<title>"+safeTitle+"</title>\n</head>")
	} else {
		out = "<title>" + safeTitle + "</title>\n" + out
	}

	apiBaseMeta := `<meta name="apiBase" content="">`
	if reApiBaseMetaTag.MatchString(out) {
		out = reApiBaseMetaTag.ReplaceAllString(out, apiBaseMeta)
	} else if reHeadCloseTag.MatchString(out) {
		out = reHeadCloseTag.ReplaceAllString(out, apiBaseMeta+"\n</head>")
	}

	shim := buildLocalCFSMHeadShim(sessionToken)
	if strings.TrimSpace(requestedTheme) != "" && strings.TrimSpace(fallbackTheme) != "" {
		reqJSON, _ := json.Marshal(strings.TrimSpace(requestedTheme))
		fbJSON, _ := json.Marshal(strings.TrimSpace(fallbackTheme))
		shim += fmt.Sprintf(`<script>(function(){try{window.parent.postMessage({type:'rh-cfsm-theme-fallback',requestedTheme:%s,fallbackTheme:%s},'*');}catch(_){}})();</script>`, string(reqJSON), string(fbJSON))
	}
	if loc := reHeadOpenTag.FindStringIndex(out); loc != nil {
		out = out[:loc[1]] + "\n" + shim + out[loc[1]:]
	} else {
		out = shim + "\n" + out
	}
	return out
}

func buildLocalCFSMHeadShim(sessionToken string) string {
	tokJSON, _ := json.Marshal(sessionToken)
	return fmt.Sprintf(`<script>(function(){var T=%s,H=%q,Q=%q,O=window.location.origin;function ensureStorage(name){try{var st=window[name];var k='__rh_st_probe__';st.setItem(k,'1');st.removeItem(k);}catch(_){var m={};var poly={get length(){return Object.keys(m).length;},key:function(i){return Object.keys(m)[i]||null;},getItem:function(k){return Object.prototype.hasOwnProperty.call(m,String(k))?m[String(k)]:null;},setItem:function(k,v){m[String(k)]=String(v);},removeItem:function(k){delete m[String(k)];},clear:function(){m={};}};try{Object.defineProperty(window,name,{configurable:true,value:poly});}catch(__){}}}ensureStorage('localStorage');ensureStorage('sessionStorage');var GKEY='__rh_cfsm_user_gesture_at',lastGestureAt=0;function markGesture(e){if(e&&e.isTrusted===false)return;lastGestureAt=Date.now();try{sessionStorage.setItem(GKEY,String(lastGestureAt));}catch(_){}}function hasRecentGesture(){return lastGestureAt>0&&Date.now()-lastGestureAt<4000;}['pointerdown','mousedown','click','keydown'].forEach(function(ev){document.addEventListener(ev,markGesture,true);});var origFetch=window.fetch;if(typeof origFetch==='function'){function doAuthFetch(input,init){if(input instanceof Request){var rh=new Headers(input.headers);if(!rh.has(H))rh.set(H,T);if(init&&init.headers){new Headers(init.headers).forEach(function(v,k){rh.set(k,v);});}return origFetch.call(window,new Request(input,Object.assign({},init,{headers:rh})));}var nextInit=Object.assign({},init);var h=new Headers(nextInit.headers||{});if(!h.has(H))h.set(H,T);nextInit.headers=h;return origFetch.call(window,input,nextInit);}var pf={},pfAt=Date.now();try{var pfHdr={};pfHdr[H]=T;['/api/config','/api/servers'].forEach(function(ep){var p=origFetch.call(window,ep,{headers:pfHdr});p.then(function(){},function(){});pf[ep]=p;});}catch(_){pf={};}window.fetch=function(input,init){try{var rawUrl=typeof input==='string'?input:(input instanceof URL?input.href:(input&&typeof input.url==='string'?input.url:''));var u=new URL(rawUrl,O);if(u.origin===O&&u.pathname.indexOf('/api/')===0){var method=(init&&init.method)||(input instanceof Request?input.method:'GET')||'GET';if(String(method).toUpperCase()==='GET'&&!u.search&&!(init&&init.signal&&init.signal.aborted)&&pf[u.pathname]&&Date.now()-pfAt<15000){var hit=pf[u.pathname];delete pf[u.pathname];return hit.then(function(r){if(r&&r.ok)return r;return doAuthFetch(input,init);},function(){return doAuthFetch(input,init);});}return doAuthFetch(input,init);}}catch(_){}return origFetch.call(window,input,init);};}var OrigXHR=window.XMLHttpRequest;if(OrigXHR&&OrigXHR.prototype){var origXhrOpen=OrigXHR.prototype.open;var origXhrSend=OrigXHR.prototype.send;OrigXHR.prototype.open=function(method,url){try{var u=new URL(String(url),O);this.__rhNeedsTok=(u.origin===O&&u.pathname.indexOf('/api/')===0);}catch(_){this.__rhNeedsTok=false;}return origXhrOpen.apply(this,arguments);};OrigXHR.prototype.send=function(){if(this.__rhNeedsTok){try{this.setRequestHeader(H,T);}catch(_){}}return origXhrSend.apply(this,arguments);};}var OrigWS=window.WebSocket;if(typeof OrigWS==='function'){function PatchedWS(url,protocols){try{var u=new URL(String(url),O);if((u.host===window.location.host)&&u.pathname.indexOf('/api/ws')===0){if(!u.searchParams.has(Q))u.searchParams.set(Q,T);url=u.toString();}}catch(_){}return protocols!==undefined?new OrigWS(url,protocols):new OrigWS(url);}PatchedWS.prototype=OrigWS.prototype;PatchedWS.CONNECTING=OrigWS.CONNECTING;PatchedWS.OPEN=OrigWS.OPEN;PatchedWS.CLOSING=OrigWS.CLOSING;PatchedWS.CLOSED=OrigWS.CLOSED;window.WebSocket=PatchedWS;}document.addEventListener('click',function(e){var a=e.target&&e.target.closest?e.target.closest('a[href]'):null;if(!a)return;var href=a.getAttribute('href')||'';if(href==='/admin'||href.indexOf('/admin#')===0||href.indexOf('/admin/')===0||href==='#/admin'||href==='#admin'){e.preventDefault();if(e.isTrusted!==false||hasRecentGesture()){try{window.parent.postMessage({type:'rh-cfsm-open-settings',userInitiated:true,source:'admin_link'},'*');}catch(_){}}return;}try{var u=new URL(a.href,O);if((u.protocol==='http:'||u.protocol==='https:')&&u.origin!==O){e.preventDefault();window.parent.postMessage({type:'rh-cfsm-open-external',url:u.href},'*');}}catch(_){}},true);var origOpen=window.open;window.open=function(url){try{var s=String(url||'');if(s==='/admin'||s.indexOf('/admin#')===0||s.indexOf('/admin/')===0){if(hasRecentGesture()){window.parent.postMessage({type:'rh-cfsm-open-settings',userInitiated:true,source:'window_open'},'*');}return null;}var u=new URL(s,O);if((u.protocol==='http:'||u.protocol==='https:')&&u.origin!==O){window.parent.postMessage({type:'rh-cfsm-open-external',url:u.href},'*');return null;}}catch(_){}return origOpen?origOpen.apply(this,arguments):null;};})();</script>`,
		string(tokJSON), cfsmTokenHeaderName, cfsmTokenQueryName)
}

func writeStaticAsset(w http.ResponseWriter, r *http.Request, data []byte, contentType, cacheControl string) {
	if contentType == "" {
		contentType = "application/octet-stream"
	}
	w.Header().Set("Content-Type", contentType)
	if cacheControl != "" {
		w.Header().Set("Cache-Control", cacheControl)
	}
	if cacheControl == "no-cache" {
		sum := sha256.Sum256(data)
		etag := `"` + hex.EncodeToString(sum[:8]) + `"`
		w.Header().Set("ETag", etag)
		if match := strings.TrimSpace(r.Header.Get("If-None-Match")); match == etag {
			w.WriteHeader(http.StatusNotModified)
			return
		}
	}
	w.WriteHeader(http.StatusOK)
	if r.Method != http.MethodHead {
		_, _ = w.Write(data)
	}
}

func writeCFSMJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeCFSMError(w http.ResponseWriter, status int, msg string) {
	writeCFSMJSON(w, status, map[string]any{
		"error": msg,
		"code":  status,
	})
}
