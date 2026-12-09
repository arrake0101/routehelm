package probe

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"

	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"routehelm/internal/lazyre"
	"routehelm/internal/netsec"
	"routehelm/internal/probe/cfsmassets"
	"routehelm/internal/store"
)

const (
	cfsmOfficialThemeStoreRawURL     = "https://raw.githubusercontent.com/huilang-me/CFSM-Theme-Store/refs/heads/main/themes.json"
	cfsmOfficialDefaultRemoteBaseURL = "https://huilang-me.github.io/CF-Server-Monitor"
	cfsmOfficialPublicRawBaseURL     = "https://raw.githubusercontent.com/huilang-me/CF-Server-Monitor/9e21fa8c9a804bb2332dcc8ef833cab4f23a2c6c/public"
	cfsmDefaultLocalThemeID          = "sao"
	cfsmOfficialDefaultThemeID       = "official-default"
	cfsmOfficialDefaultCacheKey      = "official-default-builtin"
	cfsmSharedPublicCacheKey         = "cfsm-shared-public"
	maxCFSMThemeCatalogBytes         = 2 << 20
	maxCFSMThemeFileBytes            = 16 << 20
	maxCFSMThemePrefetchFiles        = 24
	maxCFSMOfficialPrefetchFiles     = 40
	cfsmOfficialDefaultName          = "Official Default"
)

type CFSMThemeEntry struct {
	ID          string   `json:"id"`
	Name        string   `json:"name"`
	Author      string   `json:"author,omitempty"`
	Repo        string   `json:"repo,omitempty"`
	RepoURL     string   `json:"repoUrl,omitempty"`
	Branch      string   `json:"branch,omitempty"`
	Commit      string   `json:"commit,omitempty"`
	License     string   `json:"license,omitempty"`
	Bundled     bool     `json:"bundled,omitempty"`
	Cached      bool     `json:"cached,omitempty"`
	ThemeURL    string   `json:"themeUrl"`
	Description string   `json:"description,omitempty"`
	Tags        []string `json:"tags,omitempty"`
	Official    bool     `json:"official,omitempty"`
	Source      string   `json:"source"`
}

// CFSMThemeState aggregates the active CF-Server-Monitor Web template, site title, theme_options,
// and available template catalog.
type CFSMThemeState struct {
	PanelURL        string           `json:"panelUrl"`
	ActiveThemeURL  string           `json:"activeThemeUrl"`
	ActiveThemeName string           `json:"activeThemeName"`
	SiteTitle       string           `json:"siteTitle,omitempty"`
	ThemeOptions    map[string]any   `json:"themeOptions,omitempty"`
	Themes          []CFSMThemeEntry `json:"themes"`
	CatalogSource   string           `json:"catalogSource"` // "panel" | "github" | "builtin"
	DefaultThemeURL string           `json:"defaultThemeUrl,omitempty"`
	CanManage       bool             `json:"canManage"`
	Warning         string           `json:"warning,omitempty"`
}

// ApplyCFSMThemeRequest switches the connected CF-Server-Monitor panel Web template and optional
// site title / theme_options, and optionally saves the template as RouteHelm's default deploy theme.
type ApplyCFSMThemeRequest struct {
	ThemeURL      string         `json:"themeUrl"`
	SiteTitle     string         `json:"siteTitle,omitempty"`
	ThemeOptions  map[string]any `json:"themeOptions,omitempty"`
	SaveAsDefault bool           `json:"saveAsDefault,omitempty"`
}

// ApplyCFSMThemeResult reports the outcome of switching the CF-Server-Monitor Web template.
type ApplyCFSMThemeResult struct {
	OK              bool   `json:"ok"`
	ActiveThemeURL  string `json:"activeThemeUrl"`
	ActiveThemeName string `json:"activeThemeName"`
	DefaultSaved    bool   `json:"defaultSaved"`
	Message         string `json:"message"`
}

// PreviewCFSMThemeResult returns an external preview URL for a CF-Server-Monitor theme.
type PreviewCFSMThemeResult struct {
	OK         bool   `json:"ok"`
	PreviewURL string `json:"previewUrl"`
	ThemeURL   string `json:"themeUrl"`
	Message    string `json:"message"`
}

// AdoptPanelServerRequest links a CF-Server-Monitor device to an existing RouteHelm host (when HostID != "")
// or adopts it as a new lightweight monitored host (when HostID == "").
type AdoptPanelServerRequest struct {
	ServerID string `json:"serverId"`
	HostID   string `json:"hostId,omitempty"`
	Name     string `json:"name,omitempty"`
	IP       string `json:"ip,omitempty"`
	OS       string `json:"os,omitempty"`
}

// AdoptPanelServerResult summarizes linking or adopting a CF-Server-Monitor server in RouteHelm.
type AdoptPanelServerResult struct {
	OK       bool   `json:"ok"`
	Action   string `json:"action"` // "adopted" | "linked"
	HostID   string `json:"hostId"`
	HostName string `json:"hostName"`
	ServerID string `json:"serverId"`
	Message  string `json:"message"`
}

// --- HubManager Wrapper Methods ---

const cfsmThemeCacheTTL = 5 * time.Minute

var (
	cfsmCloudThemePollIntervalNanos atomic.Int64
	cfsmLocalPushGraceNanos         atomic.Int64
)

func init() {
	cfsmCloudThemePollIntervalNanos.Store(int64(30 * time.Second))
	cfsmLocalPushGraceNanos.Store(int64(3 * time.Second))
}

func getCFSMCloudThemePollInterval() time.Duration {
	d := time.Duration(cfsmCloudThemePollIntervalNanos.Load())
	if d <= 0 {
		return 30 * time.Second
	}
	return d
}

func setCFSMCloudThemePollIntervalForTest(d time.Duration) func() {
	prev := cfsmCloudThemePollIntervalNanos.Swap(int64(d))
	return func() { cfsmCloudThemePollIntervalNanos.Store(prev) }
}

func getCFSMLocalPushGrace() time.Duration {
	d := time.Duration(cfsmLocalPushGraceNanos.Load())
	if d < 0 {
		return 0
	}
	return d
}

func setCFSMLocalPushGraceForTest(d time.Duration) func() {
	prev := cfsmLocalPushGraceNanos.Swap(int64(d))
	return func() { cfsmLocalPushGraceNanos.Store(prev) }
}

// CloudThemeSnapshot represents an authoritative or observed cloud CF-Server-Monitor theme state
// propagated from HubManager to CFSMLocalServer for automatic Cloud -> Local synchronization.
type CloudThemeSnapshot struct {
	Endpoint              string
	ActiveThemeURL        string
	ActiveThemeName       string
	SiteTitle             string
	ThemeOptions          map[string]any
	HasAuthoritativeTheme bool
	Source                string // "poll" | "list" | "apply"
	Gen                   uint64
}

// canonicalCFSMThemeIdentity normalizes a (themeID, themeURL) pair into a canonical
// (id, url) pair so cloud theme_url values and local manifest theme IDs compare 1:1.
func canonicalCFSMThemeIdentity(themeID, themeURL string) (canonID, canonURL string) {
	cleanURL := strings.TrimRight(strings.TrimSpace(themeURL), "/")
	rawID := strings.TrimSpace(themeID)
	normID := ""
	if rawID != "" {
		normID = NormalizeCFSMThemeID(rawID)
	}
	if cleanURL != "" {
		if m, ok := findManifestThemeByIDOrURL("", cleanURL); ok {
			if m.Official || strings.EqualFold(m.ID, "official-default") {
				return "official-default", ""
			}
			mURL := strings.TrimRight(strings.TrimSpace(m.ThemeURL), "/")
			if mURL == "" {
				mURL = cleanURL
			}
			return m.ID, mURL
		}
		if normID == "" || normID == "sync" || normID == "official-default" || !reSafeLocalTheme.MatchString(normID) {
			return "custom", cleanURL
		}
		return normID, cleanURL
	}
	if normID == "" || normID == "official-default" {
		return "official-default", ""
	}
	if normID == "sync" {
		return "sync", ""
	}
	if m, ok := findManifestThemeByIDOrURL(normID, ""); ok {
		if m.Official || strings.EqualFold(m.ID, "official-default") {
			return "official-default", ""
		}
		return m.ID, strings.TrimRight(strings.TrimSpace(m.ThemeURL), "/")
	}
	return normID, ""
}

func sameCFSMTheme(idA, urlA, idB, urlB string) bool {
	cIDA, cURLA := canonicalCFSMThemeIdentity(idA, urlA)
	cIDB, cURLB := canonicalCFSMThemeIdentity(idB, urlB)
	if cIDA != cIDB {
		return false
	}
	return strings.EqualFold(cURLA, cURLB)
}

func equalJSONMaps(a, b map[string]any) bool {
	if len(a) == 0 && len(b) == 0 {
		return true
	}
	if len(a) != len(b) {
		return false
	}
	ab, errA := json.Marshal(a)
	bb, errB := json.Marshal(b)
	if errA != nil || errB != nil {
		return false
	}
	return bytes.Equal(ab, bb)
}

func (m *HubManager) SubscribeCloudTheme(fn func(CloudThemeSnapshot)) func() {
	if m == nil || fn == nil {
		return func() {}
	}
	m.mu.Lock()
	if m.cloudThemeSubs == nil {
		m.cloudThemeSubs = make(map[uint64]func(CloudThemeSnapshot))
	}
	m.nextCloudThemeSub++
	id := m.nextCloudThemeSub
	m.cloudThemeSubs[id] = fn
	m.mu.Unlock()
	return func() {
		m.mu.Lock()
		delete(m.cloudThemeSubs, id)
		m.mu.Unlock()
	}
}

func (m *HubManager) notifyCloudThemeListeners(snap CloudThemeSnapshot) {
	if m == nil {
		return
	}
	m.mu.RLock()
	if len(m.cloudThemeSubs) == 0 {
		m.mu.RUnlock()
		return
	}
	subs := make([]func(CloudThemeSnapshot), 0, len(m.cloudThemeSubs))
	for _, fn := range m.cloudThemeSubs {
		subs = append(subs, fn)
	}
	m.mu.RUnlock()
	for _, fn := range subs {
		fn(snap)
	}
}

func (m *HubManager) emitThemeSyncedEvent() {
	if m == nil {
		return
	}
	m.emit("probe:telemetry", ProbeTelemetryEvent{
		Status:    m.getHubStatus(true),
		Frames:    []HostTelemetryFrame{},
		EventType: "theme_synced",
		Seq:       m.telemetrySeq.Add(1),
	})
}

func (m *HubManager) canSyncThemeToCloud(ctx context.Context) (panelURL, cacheEP, apiSecret string, ok bool) {
	if m == nil || m.cfgMgr == nil {
		return "", "", "", false
	}
	cfg, backend, rawEndpoint, cep := m.activePanelCacheEndpoint()
	if backend == "none" || rawEndpoint == "" || !IsNativeCFSMHub(cfg) {
		return "", "", "", false
	}
	pURL := normalizeCFSMPanelBaseURL(rawEndpoint)
	if pURL == "" {
		return "", "", "", false
	}
	sec, _ := resolveTokenOrRef(ctx, m.vault, cfg.APISecretRef)
	if sec == "" {
		return pURL, cep, "", false
	}
	return pURL, cep, sec, true
}

func (m *HubManager) beginLocalThemePush(cacheEP, targetURL string) uint64 {
	if m == nil {
		return 0
	}
	gen := m.themeSyncGen.Add(1)
	m.mu.Lock()
	m.localPushActiveCount++
	m.activeLocalPushGen = gen
	m.lastLocalPushAt = time.Now()
	m.lastLocalPushEP = cacheEP
	m.lastLocalPushURL = strings.TrimRight(strings.TrimSpace(targetURL), "/")
	m.mu.Unlock()
	return gen
}

func (m *HubManager) clearLocalThemePushGrace() uint64 {
	if m == nil {
		return 0
	}
	gen := m.themeSyncGen.Add(1)
	m.mu.Lock()
	m.activeLocalPushGen = 0
	m.lastLocalPushAt = time.Time{}
	m.lastLocalPushEP = ""
	m.lastLocalPushURL = ""
	m.mu.Unlock()
	return gen
}

func (m *HubManager) endLocalThemePush(cacheEP, targetURL, siteTitle string, themeOptions map[string]any, pushedOK bool, gen uint64) {
	if m == nil {
		return
	}
	cleanURL := strings.TrimRight(strings.TrimSpace(targetURL), "/")
	m.mu.Lock()
	if m.localPushActiveCount > 0 {
		m.localPushActiveCount--
	}
	if m.activeLocalPushGen == gen {
		m.activeLocalPushGen = 0
	}
	if m.themeSyncGen.Load() == gen {
		m.lastLocalPushAt = time.Now()
		m.lastLocalPushEP = cacheEP
		m.lastLocalPushURL = cleanURL
		if pushedOK && cacheEP != "" {
			m.upsertCachedThemeMetaLocked(cacheEP, "", cleanURL, strings.TrimSpace(siteTitle), themeOptions, true, false, "")
		}
	}
	m.mu.Unlock()
}

func (m *HubManager) shouldSuppressCloudThemePollLocked(cacheEP, polledThemeURL string) bool {
	if m.activeLocalPushGen != 0 && m.activeLocalPushGen == m.themeSyncGen.Load() {
		return true
	}
	grace := getCFSMLocalPushGrace()
	if grace > 0 && m.lastLocalPushEP == cacheEP && !m.lastLocalPushAt.IsZero() && time.Since(m.lastLocalPushAt) < grace {
		if sameCFSMTheme("", polledThemeURL, "", m.lastLocalPushURL) {
			// Cloud has converged to the theme we pushed; clear grace immediately.
			m.lastLocalPushAt = time.Time{}
			return false
		}
		return true
	}
	return false
}

func (m *HubManager) upsertCachedThemeMetaLocked(
	cacheEP string,
	panelURL string,
	themeURL string,
	siteTitle string,
	themeOptions map[string]any,
	hasAuthoritativeTheme bool,
	saveDefault bool,
	defaultThemeURL string,
) {
	if cacheEP == "" {
		return
	}
	cleanURL := strings.TrimRight(strings.TrimSpace(themeURL), "/")
	var cur CFSMThemeState
	if m.cachedThemes != nil && m.cachedThemesEP == cacheEP {
		cur = cloneCFSMThemeState(*m.cachedThemes)
	} else {
		cur = CFSMThemeState{
			PanelURL:      panelURL,
			Themes:        curatedBuiltinCFSMThemes(),
			CatalogSource: "builtin",
			CanManage:     true,
		}
		if m.cfgMgr != nil {
			cur.DefaultThemeURL = strings.TrimSpace(m.cfgMgr.Get().ProbeHub.DefaultThemeURL)
		}
	}
	if panelURL != "" {
		cur.PanelURL = panelURL
	}
	if hasAuthoritativeTheme {
		cur.ActiveThemeURL = cleanURL
		cur.ActiveThemeName = resolveThemeNameByURL(cleanURL, cur.Themes)
	}
	if siteTitle != "" {
		cur.SiteTitle = siteTitle
	}
	if len(themeOptions) > 0 {
		cur.ThemeOptions = cloneAnyMap(themeOptions)
	}
	if saveDefault {
		cur.DefaultThemeURL = strings.TrimRight(strings.TrimSpace(defaultThemeURL), "/")
	}
	cp := cloneCFSMThemeState(cur)
	m.cachedThemes = &cp
	// Do NOT bump cachedThemesAt here: cachedThemesAt tracks full ListCFSMThemes catalog TTL so
	// ApplyCFSMTheme / background theme sync still lets the next ListCFSMThemes refresh the catalog
	// while GetMonitorSnapshot & GetThemeMetaSnapshot immediately see the updated active theme!
	m.cachedThemesEP = cacheEP
}

func (m *HubManager) pushLocalThemeToCloudPanel(
	ctx context.Context,
	panelURL string,
	cacheEP string,
	apiSecret string,
	themeURL string,
	siteTitle string,
	themeOptions map[string]any,
) error {
	cleanURL, err := validateCFSMThemeURL(themeURL)
	if err != nil {
		return err
	}
	_, cachedJWT := m.getCachedCFSMAuth(cacheEP)
	obtainedJWT, err := applyCFSMThemeOnPanelWithJWT(ctx, m.deployDeps().httpClient(), panelURL, apiSecret, cachedJWT, cleanURL, strings.TrimSpace(siteTitle), themeOptions)
	if err != nil {
		return fmt.Errorf("sync local theme to cloud: %s", scrubCFSMVerifyErr(m.vault, err.Error(), apiSecret))
	}
	if cacheEP != "" && obtainedJWT != "" {
		m.updateCachedCFSMAuth(cacheEP, "", obtainedJWT, false)
	}
	return nil
}

func (m *HubManager) pushLocalThemeOptionsToCloudPanel(
	ctx context.Context,
	panelURL string,
	cacheEP string,
	apiSecret string,
	themeOptions map[string]any,
) error {
	if len(themeOptions) == 0 {
		return nil
	}
	if _, err := netsec.ValidatePublicURL(panelURL+"/admin/api", allowLoopbackProbeHub()); err != nil {
		return err
	}
	hc := m.deployDeps().httpClient()
	_, jwtTok := m.getCachedCFSMAuth(cacheEP)
	jwtTok = strings.TrimSpace(jwtTok)
	var err error
	if jwtTok != "" {
		_, err = postCFSMAdminAction(ctx, hc, panelURL, jwtTok, map[string]any{
			"action":        "save_theme_options",
			"theme_options": themeOptions,
		})
		if err != nil {
			jwtTok = ""
		}
	}
	if jwtTok == "" {
		jwtTok, err = loginCFSMAdminJWT(ctx, hc, panelURL, apiSecret)
		if err != nil || jwtTok == "" {
			if err == nil {
				err = errors.New("empty admin token")
			}
			return fmt.Errorf("admin login failed: %s", scrubCFSMVerifyErr(m.vault, err.Error(), apiSecret))
		}
		if cacheEP != "" {
			m.updateCachedCFSMAuth(cacheEP, "", jwtTok, false)
		}
		if _, err = postCFSMAdminAction(ctx, hc, panelURL, jwtTok, map[string]any{
			"action":        "save_theme_options",
			"theme_options": themeOptions,
		}); err != nil {
			return fmt.Errorf("save_theme_options failed: %s", scrubCFSMVerifyErr(m.vault, err.Error(), apiSecret))
		}
	}
	m.mu.Lock()
	if m.cachedThemes != nil && m.cachedThemesEP == cacheEP {
		m.cachedThemes.ThemeOptions = cloneAnyMap(themeOptions)
	}
	m.mu.Unlock()
	return nil
}

func (m *HubManager) triggerCloudThemeSyncAsync(force bool) {
	if m == nil {
		return
	}
	cfg, backend, rawEndpoint, cacheEP := m.activePanelCacheEndpoint()
	if backend == "none" || rawEndpoint == "" || cacheEP == "" || !IsNativeCFSMHub(cfg) {
		return
	}
	m.mu.Lock()
	if m.closed || m.cloudThemePollFlight || (!force && m.activeLocalPushGen != 0 && m.activeLocalPushGen == m.themeSyncGen.Load()) {
		m.mu.Unlock()
		return
	}
	if !force && m.lastCloudThemePollEP == cacheEP && !m.lastCloudThemePollAt.IsZero() && time.Since(m.lastCloudThemePollAt) < getCFSMCloudThemePollInterval() {
		m.mu.Unlock()
		return
	}
	parentCtx := m.loopCtx
	if parentCtx == nil {
		parentCtx = context.Background()
	}
	if parentCtx.Err() != nil {
		m.mu.Unlock()
		return
	}
	m.cloudThemePollFlight = true
	m.wg.Add(1)
	m.mu.Unlock()

	go func() {
		defer m.wg.Done()
		defer func() {
			m.mu.Lock()
			m.cloudThemePollFlight = false
			m.mu.Unlock()
		}()
		reqCtx, cancel := context.WithTimeout(parentCtx, 10*time.Second)
		defer cancel()
		_, _ = m.syncCloudThemeFromPanel(reqCtx)
	}()
}

// syncCloudThemeFromPanel reads the active theme_url / site_title / theme_options from the
// connected CF-Server-Monitor panel, updates the in-memory theme cache, and notifies listeners
// (such as CFSMLocalServer) unless superseded by a newer local theme switch.
func (m *HubManager) syncCloudThemeFromPanel(ctx context.Context) (CloudThemeSnapshot, bool) {
	if m == nil || m.cfgMgr == nil {
		return CloudThemeSnapshot{}, false
	}
	startGen := m.themeSyncGen.Load()
	cfg, backend, rawEndpoint, cacheEP := m.activePanelCacheEndpoint()
	if backend == "none" || rawEndpoint == "" || cacheEP == "" || !IsNativeCFSMHub(cfg) {
		return CloudThemeSnapshot{}, false
	}
	panelURL := normalizeCFSMPanelBaseURL(rawEndpoint)
	if panelURL == "" {
		return CloudThemeSnapshot{}, false
	}
	if _, err := netsec.ValidatePublicURL(panelURL+"/api/config", allowLoopbackProbeHub()); err != nil {
		return CloudThemeSnapshot{}, false
	}

	apiSecret, _ := resolveTokenOrRef(ctx, m.vault, cfg.APISecretRef)
	defer func() { apiSecret = "" }()

	hc := m.deployDeps().httpClient()
	var (
		activeThemeURL        string
		siteTitle             string
		themeOpts             map[string]any
		hasAuthoritativeTheme bool
		readOK                bool
	)

	if apiSecret != "" {
		_, cachedJWT := m.getCachedCFSMAuth(cacheEP)
		jwtTok := strings.TrimSpace(cachedJWT)
		var adminSettings map[string]any
		var serr error
		if jwtTok != "" {
			adminSettings, serr = fetchCFSMAdminSettings(ctx, hc, panelURL, jwtTok)
			if serr != nil {
				jwtTok = ""
			}
		}
		if jwtTok == "" {
			if freshJWT, lerr := loginCFSMAdminJWT(ctx, hc, panelURL, apiSecret); lerr == nil && freshJWT != "" {
				m.updateCachedCFSMAuth(cacheEP, "", freshJWT, false)
				adminSettings, serr = fetchCFSMAdminSettings(ctx, hc, panelURL, freshJWT)
			}
		}
		if serr == nil && adminSettings != nil {
			readOK = true
			hasAuthoritativeTheme = true
			activeThemeURL = strings.TrimRight(strings.TrimSpace(firstCFSMString(adminSettings, "theme_url", "themeUrl")), "/")
			siteTitle = strings.TrimSpace(firstCFSMString(adminSettings, "site_title", "siteTitle"))
			if to := parseThemeOptionsValue(adminSettings["theme_options"]); len(to) > 0 {
				themeOpts = to
			}
		}
	}

	if !readOK {
		if cfgMap, err := fetchCFSMJSONGet(ctx, hc, panelURL+"/api/config", 4*time.Second); err == nil && cfgMap != nil {
			readOK = true
			siteTitle = strings.TrimSpace(firstCFSMString(cfgMap, "site_title", "siteTitle"))
			if to := parseThemeOptionsValue(cfgMap["theme_options"]); len(to) > 0 {
				themeOpts = to
			}
			if _, hasKey := cfgMap["theme_url"]; hasKey {
				hasAuthoritativeTheme = true
				activeThemeURL = strings.TrimRight(strings.TrimSpace(firstCFSMString(cfgMap, "theme_url")), "/")
			} else if _, hasKey := cfgMap["themeUrl"]; hasKey {
				hasAuthoritativeTheme = true
				activeThemeURL = strings.TrimRight(strings.TrimSpace(firstCFSMString(cfgMap, "themeUrl")), "/")
			}
		}
	}

	if !readOK {
		return CloudThemeSnapshot{}, false
	}

	m.mu.Lock()
	m.lastCloudThemePollAt = time.Now()
	m.lastCloudThemePollEP = cacheEP
	if m.themeSyncGen.Load() != startGen {
		m.mu.Unlock()
		return CloudThemeSnapshot{}, false
	}
	if hasAuthoritativeTheme && m.shouldSuppressCloudThemePollLocked(cacheEP, activeThemeURL) {
		m.mu.Unlock()
		return CloudThemeSnapshot{}, false
	}
	m.upsertCachedThemeMetaLocked(cacheEP, panelURL, activeThemeURL, siteTitle, themeOpts, hasAuthoritativeTheme, false, "")
	activeName := cfsmOfficialDefaultName
	if m.cachedThemes != nil && m.cachedThemesEP == cacheEP {
		activeName = m.cachedThemes.ActiveThemeName
	}
	m.mu.Unlock()

	snap := CloudThemeSnapshot{
		Endpoint:              cacheEP,
		ActiveThemeURL:        activeThemeURL,
		ActiveThemeName:       activeName,
		SiteTitle:             siteTitle,
		ThemeOptions:          cloneAnyMap(themeOpts),
		HasAuthoritativeTheme: hasAuthoritativeTheme,
		Source:                "poll",
		Gen:                   startGen,
	}
	m.notifyCloudThemeListeners(snap)
	return snap, true
}

func cloneCFSMThemeState(in CFSMThemeState) CFSMThemeState {
	out := in
	if len(in.Themes) > 0 {
		out.Themes = make([]CFSMThemeEntry, len(in.Themes))
		for i, t := range in.Themes {
			cp := t
			if len(t.Tags) > 0 {
				cp.Tags = append([]string(nil), t.Tags...)
			}
			out.Themes[i] = cp
		}
	} else {
		out.Themes = []CFSMThemeEntry{}
	}
	if len(in.ThemeOptions) > 0 {
		opts := make(map[string]any, len(in.ThemeOptions))
		for k, v := range in.ThemeOptions {
			opts[k] = v
		}
		out.ThemeOptions = opts
	}
	return out
}

// GetThemeMetaSnapshot returns the cached active cloud theme URL and site title in O(1) memory
// without cloning telemetry frames or querying SQLite.
func (m *HubManager) GetThemeMetaSnapshot() (activeThemeURL, siteTitle string) {
	u, title, _ := m.GetThemeMetaSnapshotWithPresence()
	return u, title
}

// GetThemeMetaSnapshotWithPresence returns the cached cloud theme URL, site title, and whether
// an authoritative cloud theme record is currently cached for the active endpoint (distinguishing
// an explicit Official Default "" reset from "no cloud theme fetched yet").
func (m *HubManager) GetThemeMetaSnapshotWithPresence() (activeThemeURL, siteTitle string, hasCachedTheme bool) {
	if m == nil {
		return "", "", false
	}
	cfg, _, _, cacheEP := m.activePanelCacheEndpoint()
	m.mu.RLock()
	if m.cachedThemes != nil && m.cachedThemesEP == cacheEP {
		hasCachedTheme = true
		activeThemeURL = strings.TrimSpace(m.cachedThemes.ActiveThemeURL)
		siteTitle = strings.TrimSpace(m.cachedThemes.SiteTitle)
	}
	m.mu.RUnlock()
	if !hasCachedTheme && strings.TrimSpace(cfg.DefaultThemeURL) != "" {
		activeThemeURL = strings.TrimSpace(cfg.DefaultThemeURL)
	}
	return activeThemeURL, siteTitle, hasCachedTheme
}

// GetLocalFusionSnapshot returns in-memory telemetry frames and cached panel servers without
// triggering redundant SQLite host/node enrichment queries (the local server enriches with its
// own single ListHosts call).
func (m *HubManager) GetLocalFusionSnapshot() ([]HostTelemetryFrame, []CFPanelServerDTO) {
	if m == nil {
		return nil, nil
	}
	_, _, _, cacheEP := m.activePanelCacheEndpoint()
	frames := m.GetAllTelemetry()
	m.mu.RLock()
	var cachedSrvs []CFPanelServerDTO
	if cacheEP != "" && m.panelServersEP == cacheEP && len(m.panelServers) > 0 {
		cachedSrvs = clonePanelServers(m.panelServers)
	}
	m.mu.RUnlock()
	return frames, cachedSrvs
}

func (m *HubManager) ListCFSMThemes(ctx context.Context) (CFSMThemeState, error) {
	if m == nil {
		return CFSMThemeState{}, errors.New("probe hub unavailable")
	}
	_, _, _, cacheEP := m.activePanelCacheEndpoint()
	m.mu.RLock()
	if m.cachedThemes != nil && m.cachedThemesEP == cacheEP && !m.cachedThemesAt.IsZero() && time.Since(m.cachedThemesAt) < cfsmThemeCacheTTL {
		cached := cloneCFSMThemeState(*m.cachedThemes)
		m.mu.RUnlock()
		return cached, nil
	}
	m.mu.RUnlock()

	startGen := m.themeSyncGen.Load()
	_, cachedJWT := m.getCachedCFSMAuth(cacheEP)
	state, obtainedJWT, err := listCFSMThemesWithJWTAndCache(ctx, m.deployDeps(), cachedJWT, m.getCacheDir())
	if err != nil {
		return CFSMThemeState{}, err
	}
	if cacheEP != "" && obtainedJWT != "" {
		m.updateCachedCFSMAuth(cacheEP, "", obtainedJWT, false)
	}

	hasAuthTheme := state.CanManage && !strings.Contains(state.Warning, "admin login unavailable") && !strings.Contains(state.Warning, "could not read admin settings")
	var (
		notifySnap   CloudThemeSnapshot
		shouldNotify bool
	)
	cp := cloneCFSMThemeState(state)
	m.mu.Lock()
	superseded := m.themeSyncGen.Load() != startGen || (hasAuthTheme && m.shouldSuppressCloudThemePollLocked(cacheEP, state.ActiveThemeURL))
	if superseded && m.cachedThemes != nil && m.cachedThemesEP == cacheEP {
		// Preserve the fresher local-pushed active theme metadata while refreshing the catalog list.
		cp.ActiveThemeURL = m.cachedThemes.ActiveThemeURL
		cp.ActiveThemeName = resolveThemeNameByURL(cp.ActiveThemeURL, cp.Themes)
		if m.cachedThemes.SiteTitle != "" {
			cp.SiteTitle = m.cachedThemes.SiteTitle
		}
		if len(m.cachedThemes.ThemeOptions) > 0 {
			cp.ThemeOptions = cloneAnyMap(m.cachedThemes.ThemeOptions)
		}
		state = cloneCFSMThemeState(cp)
	} else if !superseded {
		shouldNotify = cacheEP != "" && (hasAuthTheme || strings.TrimSpace(state.SiteTitle) != "" || len(state.ThemeOptions) > 0)
		notifySnap = CloudThemeSnapshot{
			Endpoint:              cacheEP,
			ActiveThemeURL:        strings.TrimRight(strings.TrimSpace(state.ActiveThemeURL), "/"),
			ActiveThemeName:       state.ActiveThemeName,
			SiteTitle:             strings.TrimSpace(state.SiteTitle),
			ThemeOptions:          cloneAnyMap(state.ThemeOptions),
			HasAuthoritativeTheme: hasAuthTheme,
			Source:                "list",
			Gen:                   startGen,
		}
	}
	m.cachedThemes = &cp
	m.cachedThemesAt = time.Now()
	m.cachedThemesEP = cacheEP
	m.mu.Unlock()

	if shouldNotify {
		m.notifyCloudThemeListeners(notifySnap)
	}
	return state, nil
}

func (m *HubManager) ApplyCFSMTheme(ctx context.Context, req ApplyCFSMThemeRequest) (ApplyCFSMThemeResult, error) {
	res, err := ApplyCFSMTheme(ctx, m.deployDeps(), req)
	if err != nil {
		return ApplyCFSMThemeResult{}, err
	}
	_, _, rawEndpoint, cacheEP := m.activePanelCacheEndpoint()
	panelURL := normalizeCFSMPanelBaseURL(rawEndpoint)
	newGen := m.themeSyncGen.Add(1)
	cleanURL := strings.TrimRight(strings.TrimSpace(res.ActiveThemeURL), "/")
	siteTitle := strings.TrimSpace(req.SiteTitle)

	m.mu.Lock()
	m.lastLocalPushAt = time.Time{}
	m.cachedThemesAt = time.Time{}
	if cacheEP != "" {
		m.upsertCachedThemeMetaLocked(cacheEP, panelURL, cleanURL, siteTitle, req.ThemeOptions, true, res.DefaultSaved, cleanURL)
		if siteTitle == "" && m.cachedThemes != nil && m.cachedThemesEP == cacheEP {
			siteTitle = m.cachedThemes.SiteTitle
		}
	} else {
		m.invalidateThemeCacheLocked()
	}
	m.mu.Unlock()

	if res.DefaultSaved && m.cfgMgr != nil {
		m.emit("settings:updated", m.cfgMgr.Get())
	}
	if panelURL != "" {
		m.notifyCloudThemeListeners(CloudThemeSnapshot{
			Endpoint:              cacheEP,
			ActiveThemeURL:        cleanURL,
			ActiveThemeName:       res.ActiveThemeName,
			SiteTitle:             siteTitle,
			ThemeOptions:          cloneAnyMap(req.ThemeOptions),
			HasAuthoritativeTheme: true,
			Source:                "apply",
			Gen:                   newGen,
		})
	}
	return res, nil
}

func (m *HubManager) PreviewCFSMTheme(ctx context.Context, themeURL string) (PreviewCFSMThemeResult, error) {
	return PreviewCFSMTheme(ctx, m.deployDeps(), themeURL)
}

func (m *HubManager) AdoptPanelServer(ctx context.Context, req AdoptPanelServerRequest) (AdoptPanelServerResult, error) {
	res, err := AdoptPanelServer(ctx, m.deployDeps(), req)
	if err != nil {
		return AdoptPanelServerResult{}, err
	}

	// Zero-reconnect atomic migration: rebind serverToHost, migrate live telemetry frame & SQLite cache
	// from unbound serverId -> adopted hostId, re-enrich panelServers, and push an atomic event!
	var migratedFrame HostTelemetryFrame
	hasMigrated := false
	var prunedIDs []string
	var cachedSrvs []CFPanelServerDTO
	var panelUpdatedAt string
	_, _, _, cacheEP := m.activePanelCacheEndpoint()

	m.mu.Lock()
	if m.serverToHost == nil {
		m.serverToHost = make(map[string]string)
	}
	if res.ServerID != "" && res.HostID != "" {
		m.serverToHost[strings.ToLower(res.ServerID)] = res.HostID
	}
	if res.ServerID != "" && res.HostID != "" && res.ServerID != res.HostID {
		if oldFrame, ok := m.frames[res.ServerID]; ok {
			delete(m.frames, res.ServerID)
			delete(m.dirtyCacheHosts, res.ServerID)
			oldFrame.HostID = res.HostID
			if targetPrev, hasTarget := m.frames[res.HostID]; hasTarget {
				mergedSpark := mergeSparklineChronological(oldFrame.Sparkline, targetPrev.Sparkline)
				if targetPrev.Online && oldFrame.Online && targetPrev.ReportedAt != "" && oldFrame.ReportedAt != "" && targetPrev.ReportedAt > oldFrame.ReportedAt {
					oldFrame = targetPrev
				}
				oldFrame.Sparkline = mergedSpark
			}
			if oldFrame.Sparkline == nil {
				oldFrame.Sparkline = []TelemetrySparkPoint{}
			}
			m.frames[res.HostID] = oldFrame
			delete(m.dirtyCacheHosts, res.HostID)
			migratedFrame = oldFrame
			if len(oldFrame.Sparkline) > 0 {
				migratedFrame.Sparkline = append([]TelemetrySparkPoint(nil), oldFrame.Sparkline...)
			}
			hasMigrated = true
			prunedIDs = []string{res.ServerID}
		} else if existingFrame, ok := m.frames[res.HostID]; ok {
			migratedFrame = existingFrame
			if len(existingFrame.Sparkline) > 0 {
				migratedFrame.Sparkline = append([]TelemetrySparkPoint(nil), existingFrame.Sparkline...)
			}
			hasMigrated = true
		}
	}
	if cacheEP != "" && m.panelServersEP == cacheEP && len(m.panelServers) > 0 {
		cachedSrvs = clonePanelServers(m.panelServers)
		if !m.panelServersAt.IsZero() {
			panelUpdatedAt = m.panelServersAt.UTC().Format(time.RFC3339)
		}
	}
	seq := m.telemetrySeq.Add(1)
	m.mu.Unlock()

	if hasMigrated && m.store != nil {
		if rec, ok := buildTelemetryCacheRecord(migratedFrame); ok {
			if res.ServerID != "" && res.ServerID != res.HostID {
				_ = m.store.MigrateHostTelemetryCacheID(ctx, m.vault, res.ServerID, rec)
			} else {
				_ = m.store.UpsertHostTelemetryCacheBatch(ctx, m.vault, []store.HostTelemetryCacheRecord{rec})
			}
		}
	}

	var enrichedSrvs []CFPanelServerDTO
	if len(cachedSrvs) > 0 {
		enrichedSrvs = enrichPanelServersWithLocalStore(ctx, m.store, cachedSrvs)
		if cacheEP != "" {
			m.persistPanelServersCache(ctx, cacheEP, cachedSrvs)
		}
	}

	emitFrames := []HostTelemetryFrame{}
	if hasMigrated {
		emitFrames = []HostTelemetryFrame{migratedFrame}
	}
	m.emit("probe:telemetry", ProbeTelemetryEvent{
		Status:                m.getHubStatus(false),
		Frames:                emitFrames,
		EventType:             "snapshot_init",
		Seq:                   seq,
		PanelServers:          enrichedSrvs,
		PanelServersUpdatedAt: panelUpdatedAt,
		PrunedHostIDs:         prunedIDs,
	})
	hostPayload := map[string]any{
		"hostId":   res.HostID,
		"action":   res.Action,
		"serverId": res.ServerID,
	}
	m.emit("vps:updated", hostPayload)
	m.emit("host:updated", hostPayload)
	return res, nil
}

// --- Curated Offline Catalog & URL Helpers ---

func NormalizeCFSMThemeID(raw string) string {
	id := strings.ToLower(strings.TrimSpace(raw))
	switch id {
	case "", "default", "routehelm":
		return cfsmDefaultLocalThemeID
	case "official":
		return cfsmOfficialDefaultThemeID
	case "lumina":
		return "luminaplus"
	case "atlas":
		return "emerald"
	default:
		return id
	}
}

func manifestEntryToCFSMTheme(t cfsmassets.ThemeManifestEntry) CFSMThemeEntry {
	repoURL := ""
	if strings.TrimSpace(t.Repo) != "" {
		repoURL = "https://github.com/" + strings.TrimPrefix(strings.TrimSpace(t.Repo), "/")
	}
	desc := ""
	if len(t.Description) > 0 {
		for _, k := range []string{"zh-CN", "zh", "en", "en-US"} {
			if s := strings.TrimSpace(t.Description[k]); s != "" {
				desc = s
				break
			}
		}
	}
	var tags []string
	if len(t.Tags) > 0 {
		tags = append([]string(nil), t.Tags...)
	}
	return CFSMThemeEntry{
		ID:          strings.TrimSpace(t.ID),
		Name:        strings.TrimSpace(t.Name),
		Author:      strings.TrimSpace(t.Author),
		Repo:        strings.TrimSpace(t.Repo),
		RepoURL:     repoURL,
		Branch:      strings.TrimSpace(t.Branch),
		Commit:      strings.TrimSpace(t.Commit),
		License:     strings.TrimSpace(t.License),
		Bundled:     t.Bundled,
		ThemeURL:    strings.TrimSpace(t.ThemeURL),
		Description: desc,
		Tags:        tags,
		Official:    t.Official,
		Source:      "builtin",
	}
}

func officialDefaultThemeEntry() CFSMThemeEntry {
	for _, t := range cfsmassets.ThemeList() {
		if strings.EqualFold(t.ID, cfsmOfficialDefaultThemeID) || t.Official {
			e := manifestEntryToCFSMTheme(t)
			e.Official = true
			e.Bundled = t.Bundled
			e.ThemeURL = ""
			return e
		}
	}
	return CFSMThemeEntry{
		ID:          cfsmOfficialDefaultThemeID,
		Name:        cfsmOfficialDefaultName,
		Author:      "huilang-me",
		Repo:        "huilang-me/CF-Server-Monitor",
		RepoURL:     "https://github.com/huilang-me/CF-Server-Monitor",
		Branch:      "main",
		License:     "MIT",
		Bundled:     false,
		ThemeURL:    "",
		Description: "Official CF-Server-Monitor Web UI (downloaded on demand).",
		Tags:        []string{"Official", "Builtin"},
		Official:    true,
		Source:      "builtin",
	}
}

func curatedBuiltinCFSMThemes() []CFSMThemeEntry {
	list := cfsmassets.ThemeList()
	if len(list) == 0 {
		return []CFSMThemeEntry{officialDefaultThemeEntry()}
	}
	out := make([]CFSMThemeEntry, 0, len(list))
	hasOfficial := false
	for _, t := range list {
		e := manifestEntryToCFSMTheme(t)
		if strings.EqualFold(e.ID, cfsmOfficialDefaultThemeID) || e.Official {
			e.Official = true
			e.Bundled = t.Bundled
			e.ThemeURL = ""
			hasOfficial = true
			out = append([]CFSMThemeEntry{e}, out...)
			continue
		}
		out = append(out, e)
	}
	if !hasOfficial {
		out = append([]CFSMThemeEntry{officialDefaultThemeEntry()}, out...)
	}
	return out
}

func findManifestThemeByIDOrURL(themeID, themeURL string) (cfsmassets.ThemeManifestEntry, bool) {
	normID := ""
	if strings.TrimSpace(themeID) != "" {
		normID = NormalizeCFSMThemeID(themeID)
	}
	cleanURL := strings.TrimRight(strings.TrimSpace(themeURL), "/")
	list := cfsmassets.ThemeList()
	if normID != "" && normID != "sync" && normID != "custom" {
		for _, t := range list {
			if strings.EqualFold(strings.TrimSpace(t.ID), normID) {
				return t, true
			}
		}
	}
	if cleanURL != "" {
		for _, t := range list {
			cand := strings.TrimRight(strings.TrimSpace(t.ThemeURL), "/")
			if cand != "" && strings.EqualFold(cand, cleanURL) {
				return t, true
			}
			if t.Repo != "" {
				prefix := "https://github.com/" + strings.ToLower(strings.TrimPrefix(strings.TrimSpace(t.Repo), "/")) + "/tree/"
				if strings.HasPrefix(strings.ToLower(cleanURL), prefix) {
					return t, true
				}
			}
		}
	}
	return cfsmassets.ThemeManifestEntry{}, false
}

func enrichCFSMThemesWithLocalStatus(entries []CFSMThemeEntry, cacheDir string) []CFSMThemeEntry {
	manifestList := cfsmassets.ThemeList()
	byID := make(map[string]cfsmassets.ThemeManifestEntry, len(manifestList))
	byURL := make(map[string]cfsmassets.ThemeManifestEntry, len(manifestList))
	for _, t := range manifestList {
		byID[strings.ToLower(strings.TrimSpace(t.ID))] = t
		if u := strings.ToLower(strings.TrimRight(strings.TrimSpace(t.ThemeURL), "/")); u != "" {
			byURL[u] = t
		}
	}
	out := make([]CFSMThemeEntry, len(entries))
	for i, e := range entries {
		cp := e
		if len(e.Tags) > 0 {
			cp.Tags = append([]string(nil), e.Tags...)
		}
		var m cfsmassets.ThemeManifestEntry
		matched := false
		if cand, ok := byID[strings.ToLower(strings.TrimSpace(cp.ID))]; ok {
			m = cand
			matched = true
		} else if u := strings.ToLower(strings.TrimRight(strings.TrimSpace(cp.ThemeURL), "/")); u != "" {
			if cand, ok := byURL[u]; ok {
				m = cand
				matched = true
			}
		}
		if matched {
			cp.Bundled = m.Bundled
			if cp.License == "" {
				cp.License = m.License
			}
			if cp.Commit == "" {
				cp.Commit = m.Commit
			}
			if cp.Repo == "" {
				cp.Repo = m.Repo
			}
			if cp.Branch == "" {
				cp.Branch = m.Branch
			}
			if cp.RepoURL == "" && m.Repo != "" {
				cp.RepoURL = "https://github.com/" + strings.TrimPrefix(m.Repo, "/")
			}
		}
		if !cp.Bundled && cacheDir != "" {
			if strings.TrimSpace(cp.ThemeURL) != "" {
				cp.Cached = isThemeCachedOnDisk(cacheDir, cp.ThemeURL)
			} else if cp.Official || strings.EqualFold(cp.ID, cfsmOfficialDefaultThemeID) {
				cp.Cached = isOfficialDefaultCachedOnDisk(cacheDir)
			}
		}
		out[i] = cp
	}
	return out
}

func validateCFSMThemeURL(raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", nil
	}
	if strings.ContainsAny(trimmed, " \t\r\n\x00{}|\"'<>`") {
		return "", fmt.Errorf("%w: themeUrl contains forbidden characters", ErrInvalidProbeInput)
	}
	u, err := url.Parse(trimmed)
	if err != nil {
		return "", fmt.Errorf("%w: invalid themeUrl: %v", ErrInvalidProbeInput, err)
	}
	if u.Scheme != "https" && !(u.Scheme == "http" && allowLoopbackProbeHub() && isAllowedLoopbackHost(u.Hostname())) {
		return "", fmt.Errorf("%w: themeUrl must use https", ErrInvalidProbeInput)
	}
	if u.User != nil {
		return "", fmt.Errorf("%w: themeUrl must not contain embedded credentials", ErrInvalidProbeInput)
	}
	if _, err := netsec.ValidatePublicURL(trimmed, allowLoopbackProbeHub()); err != nil {
		return "", fmt.Errorf("themeUrl blocked by SSRF policy: %w", err)
	}
	return strings.TrimRight(trimmed, "/"), nil
}

// normalizeCatalogThemeURL converts a CFSM-Theme-Store repo URL + branch into the exact
// `https://github.com/{owner}/{repo}/tree/{branch}` format accepted by upstream CF-Server-Monitor.
func normalizeCatalogThemeURL(rawThemeURL, repoURL, branch string) string {
	t := strings.TrimRight(strings.TrimSpace(rawThemeURL), "/")
	if t != "" {
		return t
	}
	r := strings.TrimRight(strings.TrimSpace(repoURL), "/")
	if r == "" {
		return ""
	}
	u, err := url.Parse(r)
	if err != nil {
		return r
	}
	if strings.EqualFold(u.Hostname(), "github.com") {
		parts := splitNonEmptyPath(u.Path)
		if len(parts) >= 4 && parts[2] == "tree" {
			return "https://github.com/" + strings.Join(parts, "/")
		}
		if len(parts) >= 2 {
			owner := parts[0]
			repo := strings.TrimSuffix(parts[1], ".git")
			br := strings.TrimSpace(branch)
			if br == "" {
				br = "main"
			}
			return fmt.Sprintf("https://github.com/%s/%s/tree/%s", owner, repo, br)
		}
	}
	return r
}

func splitNonEmptyPath(p string) []string {
	raw := strings.Split(p, "/")
	out := make([]string, 0, len(raw))
	for _, s := range raw {
		if s != "" {
			out = append(out, s)
		}
	}
	return out
}

func parseCFSMThemeCatalogJSON(raw []byte, source string) ([]CFSMThemeEntry, error) {
	var root struct {
		Themes []map[string]any `json:"themes"`
	}
	if err := json.Unmarshal(raw, &root); err != nil {
		// Also tolerate bare JSON array
		var arr []map[string]any
		if aerr := json.Unmarshal(raw, &arr); aerr != nil {
			return nil, err
		}
		root.Themes = arr
	}
	out := make([]CFSMThemeEntry, 0, len(root.Themes)+1)
	seen := map[string]struct{}{}
	for _, m := range root.Themes {
		id := strings.TrimSpace(firstCFSMString(m, "id", "slug"))
		name := strings.TrimSpace(firstCFSMString(m, "title", "name"))
		repoURL := strings.TrimSpace(firstCFSMString(m, "repoUrl", "url", "repo_url"))
		branch := strings.TrimSpace(firstCFSMString(m, "branch", "ref"))
		explicitThemeURL := strings.TrimSpace(firstCFSMString(m, "themeUrl", "theme_url"))
		themeURL := normalizeCatalogThemeURL(explicitThemeURL, repoURL, branch)
		if name == "" && id == "" {
			continue
		}
		if id == "" {
			id = slugifyMonitorID(name)
		}
		if name == "" {
			name = id
		}
		key := strings.ToLower(id)
		if _, dup := seen[key]; dup {
			continue
		}
		seen[key] = struct{}{}

		desc := extractLocalizedDescription(m["description"])
		var tags []string
		if rawTags, ok := m["tags"].([]any); ok {
			for _, t := range rawTags {
				if ts := strings.TrimSpace(fmt.Sprint(t)); ts != "" && ts != "<nil>" {
					tags = append(tags, ts)
				}
			}
		}
		official, _ := m["official"].(bool)
		out = append(out, CFSMThemeEntry{
			ID:          id,
			Name:        name,
			Author:      strings.TrimSpace(firstCFSMString(m, "author")),
			RepoURL:     repoURL,
			Branch:      branch,
			ThemeURL:    themeURL,
			Description: desc,
			Tags:        tags,
			Official:    official,
			Source:      source,
		})
	}
	return out, nil
}

func extractLocalizedDescription(raw any) string {
	switch v := raw.(type) {
	case string:
		return strings.TrimSpace(v)
	case map[string]any:
		for _, k := range []string{"zh-CN", "zh", "en", "en-US"} {
			if s, ok := v[k].(string); ok && strings.TrimSpace(s) != "" {
				return strings.TrimSpace(s)
			}
		}
		for _, val := range v {
			if s, ok := val.(string); ok && strings.TrimSpace(s) != "" {
				return strings.TrimSpace(s)
			}
		}
	}
	return ""
}

func prependOfficialDefaultTheme(entries []CFSMThemeEntry) []CFSMThemeEntry {
	out := make([]CFSMThemeEntry, 0, len(entries)+1)
	out = append(out, officialDefaultThemeEntry())
	for _, e := range entries {
		if strings.EqualFold(e.ID, "official-default") || (e.Official && strings.TrimSpace(e.ThemeURL) == "") {
			continue
		}
		out = append(out, e)
	}
	return out
}

func resolveThemeNameByURL(themeURL string, themes []CFSMThemeEntry) string {
	clean := strings.TrimRight(strings.TrimSpace(themeURL), "/")
	if clean == "" {
		return cfsmOfficialDefaultName
	}
	for _, t := range themes {
		cand := strings.TrimRight(strings.TrimSpace(t.ThemeURL), "/")
		if cand != "" && strings.EqualFold(cand, clean) {
			return t.Name
		}
		if t.RepoURL != "" && strings.HasPrefix(strings.ToLower(clean), strings.ToLower(strings.TrimRight(t.RepoURL, "/"))+"/tree/") {
			return t.Name
		}
	}
	return "Custom Theme"
}

func parseThemeOptionsValue(raw any) map[string]any {
	switch v := raw.(type) {
	case map[string]any:
		if len(v) == 0 {
			return nil
		}
		return v
	case string:
		trimmed := strings.TrimSpace(v)
		if trimmed == "" || trimmed == "{}" {
			return nil
		}
		var m map[string]any
		if json.Unmarshal([]byte(trimmed), &m) == nil && len(m) > 0 {
			return m
		}
	}
	return nil
}

// --- 1. ListCFSMThemes ---

func ListCFSMThemes(ctx context.Context, deps *HubDeployDeps) (CFSMThemeState, error) {
	state, _, err := listCFSMThemesWithJWT(ctx, deps, "")
	return state, err
}

func listCFSMThemesWithJWT(ctx context.Context, deps *HubDeployDeps, cachedJWT string) (CFSMThemeState, string, error) {
	return listCFSMThemesWithJWTAndCache(ctx, deps, cachedJWT, "")
}

func listCFSMThemesWithJWTAndCache(ctx context.Context, deps *HubDeployDeps, cachedJWT, cacheDir string) (CFSMThemeState, string, error) {
	if deps == nil || deps.Config == nil {
		return CFSMThemeState{}, "", errors.New("probe hub dependencies unavailable")
	}
	cfg := deps.Config.Get().ProbeHub
	_, rawEndpoint := ResolveActiveHub(cfg)
	panelURL := normalizeCFSMPanelBaseURL(rawEndpoint)
	apiSecret, _ := resolveTokenOrRef(ctx, deps.Vault, cfg.APISecretRef)
	defer func() { apiSecret = "" }()

	state := CFSMThemeState{
		PanelURL:        panelURL,
		ActiveThemeURL:  "",
		ActiveThemeName: cfsmOfficialDefaultName,
		Themes:          []CFSMThemeEntry{},
		CatalogSource:   "builtin",
		DefaultThemeURL: strings.TrimSpace(cfg.DefaultThemeURL),
		CanManage:       panelURL != "" && apiSecret != "",
	}

	hc := deps.httpClient()
	var (
		wg             sync.WaitGroup
		panelSiteTitle string
		panelThemeOpts map[string]any
		activeThemeURL string
		adminSiteTitle string
		adminThemeOpts map[string]any
		obtainedJWT    string
		adminWarn      string
		catalogThemes  []CFSMThemeEntry
		catalogSource  string
		catalogWarn    string
	)

	// Phase A (parallel): Inspect panel's /api/config + admin get_settings (reusing cached JWT if available)
	if panelURL != "" {
		if _, verr := netsec.ValidatePublicURL(panelURL+"/api/config", allowLoopbackProbeHub()); verr == nil {
			wg.Add(1)
			go func() {
				defer wg.Done()
				if cfgMap, err := fetchCFSMJSONGet(ctx, hc, panelURL+"/api/config", 4*time.Second); err == nil {
					if st := strings.TrimSpace(firstCFSMString(cfgMap, "site_title", "siteTitle")); st != "" {
						panelSiteTitle = st
					}
					if to := parseThemeOptionsValue(cfgMap["theme_options"]); len(to) > 0 {
						panelThemeOpts = to
					}
				}
			}()
			if apiSecret != "" {
				wg.Add(1)
				go func() {
					defer wg.Done()
					jwtTok := strings.TrimSpace(cachedJWT)
					var adminSettings map[string]any
					var serr error
					if jwtTok != "" {
						adminSettings, serr = fetchCFSMAdminSettings(ctx, hc, panelURL, jwtTok)
						if serr != nil {
							// Cached JWT may have expired/rotated; fall back to fresh login once.
							jwtTok = ""
						}
					}
					if jwtTok == "" {
						var lerr error
						jwtTok, lerr = loginCFSMAdminJWT(ctx, hc, panelURL, apiSecret)
						if lerr != nil {
							adminWarn = "admin login unavailable: " + scrubCFSMVerifyErr(deps.Vault, lerr.Error(), apiSecret)
							return
						}
						if jwtTok != "" {
							obtainedJWT = jwtTok
							adminSettings, serr = fetchCFSMAdminSettings(ctx, hc, panelURL, jwtTok)
						}
					}
					if serr != nil {
						adminWarn = "could not read admin settings: " + scrubCFSMVerifyErr(deps.Vault, serr.Error(), apiSecret)
						return
					}
					if adminSettings != nil {
						activeThemeURL = strings.TrimSpace(firstCFSMString(adminSettings, "theme_url", "themeUrl"))
						if st := strings.TrimSpace(firstCFSMString(adminSettings, "site_title", "siteTitle")); st != "" {
							adminSiteTitle = st
						}
						if to := parseThemeOptionsValue(adminSettings["theme_options"]); len(to) > 0 {
							adminThemeOpts = to
						}
					}
				}()
			}
		}
	}

	// Phase B (parallel): Fetch catalog: 1) panel /theme proxy (3s) -> 2) GitHub raw themes.json (3s) -> 3) curated offline builtin
	wg.Add(1)
	go func() {
		defer wg.Done()
		if panelURL != "" {
			if _, verr := netsec.ValidatePublicURL(panelURL+"/theme", allowLoopbackProbeHub()); verr == nil {
				if raw, ferr := fetchRawBytesGet(ctx, hc, panelURL+"/theme", 3*time.Second, maxCFSMThemeCatalogBytes); ferr == nil {
					if entries, perr := parseCFSMThemeCatalogJSON(raw, "panel"); perr == nil && len(entries) > 0 {
						catalogThemes = prependOfficialDefaultTheme(entries)
						catalogSource = "panel"
						return
					}
				}
			}
		}
		catalogURL := strings.TrimSpace(deps.ThemeCatalogURL)
		if catalogURL == "" {
			catalogURL = cfsmOfficialThemeStoreRawURL
		}
		if _, verr := netsec.ValidatePublicURL(catalogURL, allowLoopbackProbeHub()); verr == nil {
			if raw, ferr := fetchRawBytesGet(ctx, hc, catalogURL, 3*time.Second, maxCFSMThemeCatalogBytes); ferr == nil {
				if entries, perr := parseCFSMThemeCatalogJSON(raw, "github"); perr == nil && len(entries) > 0 {
					catalogThemes = prependOfficialDefaultTheme(entries)
					catalogSource = "github"
					return
				}
			}
		}
		catalogThemes = curatedBuiltinCFSMThemes()
		catalogSource = "builtin"
		catalogWarn = "theme catalog unreachable; showing curated offline templates"
	}()

	wg.Wait()

	state.SiteTitle = panelSiteTitle
	state.ThemeOptions = panelThemeOpts
	if activeThemeURL != "" {
		state.ActiveThemeURL = activeThemeURL
	}
	if adminSiteTitle != "" {
		state.SiteTitle = adminSiteTitle
	}
	if len(adminThemeOpts) > 0 {
		state.ThemeOptions = adminThemeOpts
	}
	state.Themes = enrichCFSMThemesWithLocalStatus(catalogThemes, cacheDir)
	state.CatalogSource = catalogSource
	state.ActiveThemeName = resolveThemeNameByURL(state.ActiveThemeURL, state.Themes)

	var warnings []string
	if adminWarn != "" {
		warnings = append(warnings, adminWarn)
	}
	if catalogWarn != "" {
		warnings = append(warnings, catalogWarn)
	}
	if len(warnings) > 0 {
		state.Warning = strings.Join(warnings, "; ")
	}
	return state, obtainedJWT, nil
}

// --- 2. ApplyCFSMTheme ---

func ApplyCFSMTheme(ctx context.Context, deps *HubDeployDeps, req ApplyCFSMThemeRequest) (ApplyCFSMThemeResult, error) {
	if deps == nil || deps.Config == nil {
		return ApplyCFSMThemeResult{}, errors.New("probe hub dependencies unavailable")
	}
	normalizedThemeURL, err := validateCFSMThemeURL(req.ThemeURL)
	if err != nil {
		return ApplyCFSMThemeResult{}, err
	}

	cfg := deps.Config.Get().ProbeHub
	_, rawEndpoint := ResolveActiveHub(cfg)
	panelURL := normalizeCFSMPanelBaseURL(rawEndpoint)
	apiSecret, _ := resolveTokenOrRef(ctx, deps.Vault, cfg.APISecretRef)
	defer func() { apiSecret = "" }()

	if panelURL == "" {
		if req.SaveAsDefault {
			nextCfg := cfg
			nextCfg.DefaultThemeURL = normalizedThemeURL
			if _, _, serr := deps.Config.UpdateProbeHubWithRev(nextCfg); serr != nil {
				return ApplyCFSMThemeResult{}, fmt.Errorf("save defaultThemeUrl: %w", serr)
			}
			name := resolveThemeNameByURL(normalizedThemeURL, curatedBuiltinCFSMThemes())
			return ApplyCFSMThemeResult{
				OK:              true,
				ActiveThemeURL:  normalizedThemeURL,
				ActiveThemeName: name,
				DefaultSaved:    true,
				Message:         fmt.Sprintf("Saved default deploy template (%s); connect or deploy a panel to apply live", name),
			}, nil
		}
		return ApplyCFSMThemeResult{}, ErrProbeHubDisabled
	}
	if apiSecret == "" {
		return ApplyCFSMThemeResult{}, fmt.Errorf("%w: CF-Server-Monitor API_SECRET is required to manage panel themes", ErrInvalidProbeInput)
	}

	if err := applyCFSMThemeOnPanel(ctx, deps.httpClient(), panelURL, apiSecret, normalizedThemeURL, strings.TrimSpace(req.SiteTitle), req.ThemeOptions); err != nil {
		return ApplyCFSMThemeResult{}, fmt.Errorf("apply CF-Server-Monitor theme: %s", scrubCFSMVerifyErr(deps.Vault, err.Error(), apiSecret))
	}

	defaultSaved := false
	if req.SaveAsDefault {
		nextCfg := cfg
		nextCfg.DefaultThemeURL = normalizedThemeURL
		if _, _, serr := deps.Config.UpdateProbeHubWithRev(nextCfg); serr != nil {
			return ApplyCFSMThemeResult{}, fmt.Errorf("theme applied on panel, but saving defaultThemeUrl failed: %w", serr)
		}
		defaultSaved = true
	}

	activeName := resolveThemeNameByURL(normalizedThemeURL, curatedBuiltinCFSMThemes())
	msg := fmt.Sprintf("Applied theme %q to %s", activeName, RedactEndpointForDisplay(panelURL))
	if normalizedThemeURL == "" {
		msg = fmt.Sprintf("Restored %s built-in theme on %s", cfsmOfficialDefaultName, RedactEndpointForDisplay(panelURL))
	}
	return ApplyCFSMThemeResult{
		OK:              true,
		ActiveThemeURL:  normalizedThemeURL,
		ActiveThemeName: activeName,
		DefaultSaved:    defaultSaved,
		Message:         msg,
	}, nil
}

// applyCFSMThemeOnPanel logs in as admin, reads existing settings to avoid wiping any fields
// (especially upstream appearance_options full-row overwrite when site_title is set), applies
// theme_url / optional site_title via save_settings, and optionally persists theme_options.
func applyCFSMThemeOnPanel(
	ctx context.Context,
	hc *http.Client,
	panelURL string,
	apiSecret string,
	themeURL string,
	siteTitle string,
	themeOptions map[string]any,
) error {
	_, err := applyCFSMThemeOnPanelWithJWT(ctx, hc, panelURL, apiSecret, "", themeURL, siteTitle, themeOptions)
	return err
}

func applyCFSMThemeOnPanelWithJWT(
	ctx context.Context,
	hc *http.Client,
	panelURL string,
	apiSecret string,
	cachedJWT string,
	themeURL string,
	siteTitle string,
	themeOptions map[string]any,
) (string, error) {
	if _, err := netsec.ValidatePublicURL(panelURL+"/admin/api", allowLoopbackProbeHub()); err != nil {
		return "", err
	}
	jwtTok := strings.TrimSpace(cachedJWT)
	var existing map[string]any
	var err error
	if jwtTok != "" {
		existing, err = fetchCFSMAdminSettings(ctx, hc, panelURL, jwtTok)
		if err != nil {
			jwtTok = ""
		}
	}
	if jwtTok == "" {
		jwtTok, err = loginCFSMAdminJWT(ctx, hc, panelURL, apiSecret)
		if err != nil || jwtTok == "" {
			if err == nil {
				err = errors.New("empty admin token")
			}
			return "", fmt.Errorf("admin login failed: %w", err)
		}
		existing, _ = fetchCFSMAdminSettings(ctx, hc, panelURL, jwtTok)
	}

	settingsPayload := map[string]any{
		"theme_url": themeURL,
	}
	// Preserve key site flags so upstream never flips them off
	if v, ok := existing["auto_discovery"]; ok {
		settingsPayload["auto_discovery"] = v
	}
	if v, ok := existing["is_public"]; ok {
		settingsPayload["is_public"] = v
	}
	// Fresh panel guard: upstream save_settings requires password when password_configured is false
	if pwdCfg, hasFlag := existing["password_configured"].(bool); hasFlag && !pwdCfg {
		settingsPayload["password"] = apiSecret
	}

	// Upstream admin.js overwrites the entire appearance_options JSON row whenever ANY
	// appearance field (such as site_title) is present in save_settings. Merge all existing
	// appearance fields first so nothing (custom_css, display_mode, theme_options, etc.) is wiped!
	if siteTitle != "" {
		appearanceKeys := []string{
			"site_title", "display_mode", "preferred_theme", "default_language",
			"custom_bg", "custom_bg_mobile", "favicon", "custom_head", "custom_script",
			"custom_css", "custom_footer", "csp_static", "csp_api",
		}
		for _, k := range appearanceKeys {
			if v, ok := existing[k]; ok && v != nil {
				settingsPayload[k] = v
			}
		}
		settingsPayload["site_title"] = siteTitle
		mergedOpts := parseThemeOptionsValue(existing["theme_options"])
		if len(themeOptions) > 0 {
			mergedOpts = themeOptions
		}
		if mergedOpts != nil {
			settingsPayload["appearance_options"] = map[string]any{
				"theme_options": mergedOpts,
			}
		}
	}

	if _, err := postCFSMAdminAction(ctx, hc, panelURL, jwtTok, map[string]any{
		"action":   "save_settings",
		"settings": settingsPayload,
	}); err != nil {
		return jwtTok, fmt.Errorf("save_settings failed: %w", err)
	}

	if len(themeOptions) > 0 {
		if _, err := postCFSMAdminAction(ctx, hc, panelURL, jwtTok, map[string]any{
			"action":        "save_theme_options",
			"theme_options": themeOptions,
		}); err != nil {
			return jwtTok, fmt.Errorf("save_theme_options failed: %w", err)
		}
	}
	return jwtTok, nil
}

// --- 3. PreviewCFSMTheme ---

func PreviewCFSMTheme(ctx context.Context, deps *HubDeployDeps, rawThemeURL string) (PreviewCFSMThemeResult, error) {
	if deps == nil || deps.Config == nil {
		return PreviewCFSMThemeResult{}, errors.New("probe hub dependencies unavailable")
	}
	cleanThemeURL, err := validateCFSMThemeURL(rawThemeURL)
	if err != nil {
		return PreviewCFSMThemeResult{}, err
	}

	cfg := deps.Config.Get().ProbeHub
	_, rawEndpoint := ResolveActiveHub(cfg)
	panelURL := normalizeCFSMPanelBaseURL(rawEndpoint)
	if panelURL == "" {
		return PreviewCFSMThemeResult{}, ErrProbeHubDisabled
	}
	if _, err := netsec.ValidatePublicURL(panelURL, allowLoopbackProbeHub()); err != nil {
		return PreviewCFSMThemeResult{}, err
	}

	if cleanThemeURL == "" {
		return PreviewCFSMThemeResult{
			OK:         true,
			PreviewURL: panelURL,
			ThemeURL:   "",
			Message:    "Previewing Official Default theme",
		}, nil
	}

	apiSecret, _ := resolveTokenOrRef(ctx, deps.Vault, cfg.APISecretRef)
	defer func() { apiSecret = "" }()

	if apiSecret != "" {
		hc := deps.httpClient()
		if jwtTok, lerr := loginCFSMAdminJWT(ctx, hc, panelURL, apiSecret); lerr == nil && jwtTok != "" {
			if respMap, perr := postCFSMAdminAction(ctx, hc, panelURL, jwtTok, map[string]any{
				"action":    "start_theme_preview",
				"theme_url": cleanThemeURL,
			}); perr == nil {
				if purl := strings.TrimSpace(firstCFSMString(respMap, "preview_url", "previewUrl")); purl != "" {
					if _, verr := netsec.ValidatePublicURL(purl, allowLoopbackProbeHub()); verr == nil {
						return PreviewCFSMThemeResult{
							OK:         true,
							PreviewURL: purl,
							ThemeURL:   cleanThemeURL,
							Message:    "Generated authenticated theme preview URL via panel admin API",
						}, nil
					}
				}
			}
		}
	}

	fallbackURL := fmt.Sprintf("%s/?theme_url=%s", panelURL, url.QueryEscape(cleanThemeURL))
	return PreviewCFSMThemeResult{
		OK:         true,
		PreviewURL: fallbackURL,
		ThemeURL:   cleanThemeURL,
		Message:    "Generated direct theme preview URL",
	}, nil
}

// --- 4. AdoptPanelServer ---

func AdoptPanelServer(ctx context.Context, deps *HubDeployDeps, req AdoptPanelServerRequest) (AdoptPanelServerResult, error) {
	if deps == nil || deps.Store == nil {
		return AdoptPanelServerResult{}, errors.New("host store unavailable")
	}
	serverID := strings.TrimSpace(req.ServerID)
	if serverID == "" {
		return AdoptPanelServerResult{}, fmt.Errorf("%w: serverId is required", ErrInvalidProbeInput)
	}
	bindTag := "cfsm:" + serverID

	// Case A: Link to an existing RouteHelm host
	if targetHostID := strings.TrimSpace(req.HostID); targetHostID != "" {
		hostRec, err := deps.Store.GetHost(ctx, targetHostID)
		if err != nil {
			return AdoptPanelServerResult{}, fmt.Errorf("host %q not found: %w", targetHostID, err)
		}
		tags := mergeHostTagsWithBinding(parseHostTagsJSON(hostRec.TagsJSON), bindTag)
		tagsBytes, _ := json.Marshal(tags)
		hostRec.TagsJSON = string(tagsBytes)
		if err := deps.Store.UpsertHost(ctx, hostRec); err != nil {
			return AdoptPanelServerResult{}, fmt.Errorf("link host %q: %w", targetHostID, err)
		}
		return AdoptPanelServerResult{
			OK:       true,
			Action:   "linked",
			HostID:   hostRec.ID,
			HostName: hostRec.Name,
			ServerID: serverID,
			Message:  fmt.Sprintf("Linked panel server %q to RouteHelm host %q", serverID, hostRec.Name),
		}, nil
	}

	// Case B: Adopt as a new lightweight monitored host (idempotent if already bound)
	existingHosts, err := deps.Store.ListHosts(ctx)
	if err != nil {
		return AdoptPanelServerResult{}, fmt.Errorf("list hosts: %w", err)
	}
	if already := matchRouteHelmHostForCFSM(existingHosts, serverID, "", ""); already != nil {
		tags := mergeHostTagsWithBinding(parseHostTagsJSON(already.TagsJSON), bindTag)
		tagsBytes, _ := json.Marshal(tags)
		already.TagsJSON = string(tagsBytes)
		_ = deps.Store.UpsertHost(ctx, *already)
		return AdoptPanelServerResult{
			OK:       true,
			Action:   "linked",
			HostID:   already.ID,
			HostName: already.Name,
			ServerID: serverID,
			Message:  fmt.Sprintf("Panel server %q is already bound to host %q", serverID, already.Name),
		}, nil
	}

	// Best-effort enrich missing Name / IP / OS / Region from live panel servers
	name := strings.TrimSpace(req.Name)
	ip := strings.TrimSpace(req.IP)
	osName := strings.TrimSpace(req.OS)
	region := ""
	if name == "" || ip == "" || osName == "" {
		if liveList, lerr := ListPanelServers(ctx, deps); lerr == nil {
			for _, s := range liveList {
				if strings.EqualFold(s.ServerID, serverID) {
					if name == "" {
						name = strings.TrimSpace(s.Name)
					}
					if ip == "" {
						ip = strings.TrimSpace(s.IP)
					}
					if osName == "" {
						osName = strings.TrimSpace(s.OS)
					}
					region = strings.TrimSpace(s.Region)
					break
				}
			}
		}
	}
	if name == "" {
		name = serverID
	}
	if ip == "" || ip == "0" || ip == "1" {
		ip = "cfsm-" + slugifyMonitorID(serverID)
	}

	hostID := generateUniqueMonitorHostID(existingHosts, name, serverID)
	tags := []string{"探针在线", "外部纳管", bindTag}
	tagsBytes, _ := json.Marshal(tags)
	note := "Adopted from CF-Server-Monitor (monitor-only; configure SSH credentials to enable terminal/flows)."
	if osName != "" {
		note = fmt.Sprintf("OS: %s — %s", osName, note)
	}

	newRec := store.HostRecord{
		ID:       hostID,
		Name:     name,
		Host:     ip,
		Port:     22,
		Username: "root",
		Role:     "monitor",
		Region:   region,
		Status:   "online",
		TagsJSON: string(tagsBytes),
		Notes:    note,
	}
	if err := deps.Store.UpsertHost(ctx, newRec); err != nil {
		return AdoptPanelServerResult{}, fmt.Errorf("create monitored host: %w", err)
	}
	return AdoptPanelServerResult{
		OK:       true,
		Action:   "adopted",
		HostID:   newRec.ID,
		HostName: newRec.Name,
		ServerID: serverID,
		Message:  fmt.Sprintf("Adopted panel server %q as monitored host %q", name, newRec.ID),
	}, nil
}

// --- Shared Internal HTTP & Tag Helpers ---

func fetchRawBytesGet(ctx context.Context, hc *http.Client, targetURL string, timeout time.Duration, maxBytes int64) ([]byte, error) {
	reqCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, targetURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "RouteHelm-CFSM-Client")
	resp, err := hc.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("GET %s returned HTTP %d", targetURL, resp.StatusCode)
	}
	return io.ReadAll(io.LimitReader(resp.Body, maxBytes))
}

func fetchCFSMJSONGet(ctx context.Context, hc *http.Client, targetURL string, timeout time.Duration) (map[string]any, error) {
	raw, err := fetchRawBytesGet(ctx, hc, targetURL, timeout, 512<<10)
	if err != nil {
		return nil, err
	}
	var out map[string]any
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, err
	}
	return out, nil
}

func postCFSMAdminAction(ctx context.Context, hc *http.Client, panelURL, jwtTok string, payload map[string]any) (map[string]any, error) {
	bodyBytes, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	reqCtx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodPost, panelURL+"/admin/api", bytes.NewReader(bodyBytes))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+jwtTok)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	resp, err := hc.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 512<<10))
	if err != nil {
		return nil, err
	}
	var parsed map[string]any
	_ = json.Unmarshal(raw, &parsed)
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		errMsg := firstCFSMString(parsed, "error", "message")
		if errMsg == "" {
			errMsg = fmt.Sprintf("HTTP %d", resp.StatusCode)
		}
		return parsed, fmt.Errorf("/admin/api returned HTTP %d: %s", resp.StatusCode, errMsg)
	}
	return parsed, nil
}

func fetchCFSMAdminSettings(ctx context.Context, hc *http.Client, panelURL, jwtTok string) (map[string]any, error) {
	parsed, err := postCFSMAdminAction(ctx, hc, panelURL, jwtTok, map[string]any{"action": "get_settings"})
	if err != nil {
		return nil, err
	}
	if s, ok := parsed["settings"].(map[string]any); ok {
		return s, nil
	}
	return parsed, nil
}

func parseHostTagsJSON(tagsJSON string) []string {
	trimmed := strings.TrimSpace(tagsJSON)
	if trimmed == "" || trimmed == "[]" {
		return nil
	}
	var out []string
	if err := json.Unmarshal([]byte(trimmed), &out); err != nil {
		return nil
	}
	return out
}

func mergeHostTagsWithBinding(existing []string, bindTag string) []string {
	out := make([]string, 0, len(existing)+1)
	hasBind := false
	for _, t := range existing {
		clean := strings.TrimSpace(t)
		if clean == "" {
			continue
		}
		if strings.EqualFold(clean, bindTag) {
			hasBind = true
		}
		out = append(out, clean)
	}
	if !hasBind {
		out = append(out, bindTag)
	}
	return out
}

// mergeCleanPanelTags merges panel tags and bound host tags while hiding internal `cfsm:<id>` binding markers.
func mergeCleanPanelTags(panelTags, hostTags []string) []string {
	seen := map[string]struct{}{}
	out := make([]string, 0, len(panelTags)+len(hostTags))
	add := func(list []string) {
		for _, t := range list {
			clean := strings.TrimSpace(t)
			if clean == "" || strings.HasPrefix(strings.ToLower(clean), "cfsm:") {
				continue
			}
			key := strings.ToLower(clean)
			if _, ok := seen[key]; ok {
				continue
			}
			seen[key] = struct{}{}
			out = append(out, clean)
		}
	}
	add(panelTags)
	add(hostTags)
	if len(out) == 0 {
		return nil
	}
	return out
}

var reMonitorSlugBad = lazyre.Regexp{Pattern: `[^a-z0-9-]+`}

func slugifyMonitorID(raw string) string {
	s := strings.ToLower(strings.TrimSpace(raw))
	s = reMonitorSlugBad.ReplaceAllString(s, "-")
	s = strings.Trim(s, "-")
	if len(s) > 32 {
		s = strings.TrimRight(s[:32], "-")
	}
	if s == "" {
		s = "node"
	}
	return s
}

func generateUniqueMonitorHostID(existing []store.HostRecord, name, serverID string) string {
	used := make(map[string]struct{}, len(existing))
	for _, h := range existing {
		used[strings.ToLower(strings.TrimSpace(h.ID))] = struct{}{}
	}
	base := "cfsm-" + slugifyMonitorID(name)
	if base == "cfsm-node" && serverID != "" {
		short := slugifyMonitorID(serverID)
		if len(short) > 12 {
			short = short[:12]
		}
		base = "cfsm-" + short
	}
	if _, exists := used[strings.ToLower(base)]; !exists {
		return base
	}
	shortSID := slugifyMonitorID(serverID)
	if len(shortSID) > 8 {
		shortSID = shortSID[:8]
	}
	if shortSID != "" {
		cand := base + "-" + shortSID
		if _, exists := used[strings.ToLower(cand)]; !exists {
			return cand
		}
	}
	for i := 2; i < 1000; i++ {
		cand := fmt.Sprintf("%s-%d", base, i)
		if _, exists := used[strings.ToLower(cand)]; !exists {
			return cand
		}
	}
	return fmt.Sprintf("cfsm-%d", time.Now().Unix())
}

var (
	reSafeGitHubSeg               = lazyre.Regexp{Pattern: `^[A-Za-z0-9._-]+$`}
	reHTMLAssetRef                = lazyre.Regexp{Pattern: `(?i)(?:src|href)\s*=\s*["']((?:\.?/)?(?:assets|static)/[^"'#?]+)`}
	reJSRelativeStaticChunk       = lazyre.Regexp{Pattern: `["']\.\/([A-Za-z0-9._-]+\.(?:js|mjs|css|jpg|jpeg|png|webp|svg|woff2?))["']`}
	reStripCFChallengeScript      = lazyre.Regexp{Pattern: `(?is)<script\b[^>]*>[^<]*(?:__CF\$cv\$params|/cdn-cgi/challenge-platform)[\s\S]*?</script>\s*`}
	reStripDemoBgStyle            = lazyre.Regexp{Pattern: `(?is)<style\b[^>]*>\s*body\s*\{[^<]*background-image\s*:[\s\S]*?</style>\s*`}
	reOfficialStaticAttr          = lazyre.Regexp{Pattern: `(?i)\b(src|href)=(["'])\.?/?static/`}
)

type cachedThemeMeta struct {
	ThemeID  string   `json:"themeId,omitempty"`
	ThemeURL string   `json:"themeUrl"`
	RawBase  string   `json:"rawBase"`
	CachedAt string   `json:"cachedAt"`
	Files    []string `json:"files,omitempty"`
}

func themeCacheRootDir(cacheDir string) string {
	clean := strings.TrimSpace(cacheDir)
	if clean == "" {
		return ""
	}
	return filepath.Join(clean, "cfsm-themes")
}

var cfsmThemeCacheMetaMu sync.Mutex

func sanitizeThemeAssetRelPath(relPath string) (string, bool) {
	trimmed := strings.Split(relPath, "?")[0]
	trimmed = strings.Split(trimmed, "#")[0]
	if strings.ContainsAny(trimmed, "%\\\x00") {
		return "", false
	}
	for _, r := range trimmed {
		if r < 0x20 || r == 0x7f {
			return "", false
		}
	}
	trimmed = strings.TrimPrefix(trimmed, "/")
	if trimmed == "" || trimmed == "." {
		return "index.html", true
	}
	for _, seg := range strings.Split(trimmed, "/") {
		if seg == ".." {
			return "", false
		}
	}
	clean := path.Clean(trimmed)
	if clean == "." || clean == ".." || strings.HasPrefix(clean, "../") || strings.HasPrefix(clean, "/") {
		return "", false
	}
	return clean, true
}

func parseRemoteCFSMThemeSource(rawThemeURL string) (cacheKey string, rawBase string, err error) {
	cleanURL, err := validateCFSMThemeURL(rawThemeURL)
	if err != nil {
		return "", "", err
	}
	if cleanURL == "" {
		return "", "", fmt.Errorf("%w: themeUrl is required", ErrInvalidProbeInput)
	}
	u, err := url.Parse(cleanURL)
	if err != nil {
		return "", "", fmt.Errorf("%w: invalid themeUrl", ErrInvalidProbeInput)
	}
	host := strings.ToLower(strings.TrimSpace(u.Hostname()))
	parts := splitNonEmptyPath(u.Path)
	for _, p := range parts {
		if p == "." || p == ".." || strings.ContainsAny(p, "%\\") {
			return "", "", fmt.Errorf("%w: themeUrl contains invalid path segment", ErrInvalidProbeInput)
		}
	}

	switch host {
	case "github.com":
		if u.Scheme != "https" || len(parts) < 4 || parts[2] != "tree" {
			return "", "", fmt.Errorf("%w: github themeUrl must match https://github.com/<owner>/<repo>/tree/<ref>", ErrInvalidProbeInput)
		}
		if !reSafeGitHubSeg.MatchString(parts[0]) || !reSafeGitHubSeg.MatchString(parts[1]) || !reSafeGitHubSeg.MatchString(parts[3]) {
			return "", "", fmt.Errorf("%w: invalid github owner/repo/ref in themeUrl", ErrInvalidProbeInput)
		}
		encoded := make([]string, 0, len(parts)-1)
		encoded = append(encoded, url.PathEscape(parts[0]), url.PathEscape(parts[1]), url.PathEscape(parts[3]))
		for _, sub := range parts[4:] {
			encoded = append(encoded, url.PathEscape(sub))
		}
		rawBase = "https://raw.githubusercontent.com/" + strings.Join(encoded, "/")
	case "raw.githubusercontent.com":
		if u.Scheme != "https" || len(parts) < 3 {
			return "", "", fmt.Errorf("%w: raw github themeUrl must include owner/repo/ref", ErrInvalidProbeInput)
		}
		if !reSafeGitHubSeg.MatchString(parts[0]) || !reSafeGitHubSeg.MatchString(parts[1]) || !reSafeGitHubSeg.MatchString(parts[2]) {
			return "", "", fmt.Errorf("%w: invalid raw github owner/repo/ref in themeUrl", ErrInvalidProbeInput)
		}
		encoded := make([]string, 0, len(parts))
		for _, seg := range parts {
			encoded = append(encoded, url.PathEscape(seg))
		}
		rawBase = "https://raw.githubusercontent.com/" + strings.Join(encoded, "/")
	default:
		if !allowLoopbackProbeHub() || !isAllowedLoopbackHost(host) {
			return "", "", fmt.Errorf("%w: remote themeUrl host must be github.com or raw.githubusercontent.com", ErrInvalidProbeInput)
		}
		rawBase = strings.TrimRight(cleanURL, "/")
	}

	sum := sha256.Sum256([]byte(rawBase))
	label := slugifyMonitorID(strings.Join(parts, "-"))
	if len(label) > 28 {
		label = strings.TrimRight(label[:28], "-")
	}
	if label == "" {
		label = "theme"
	}
	cacheKey = label + "-" + hex.EncodeToString(sum[:6])
	return cacheKey, rawBase, nil
}

func themeCacheDirForURL(cacheDir, themeURL string) (string, string, error) {
	root := themeCacheRootDir(cacheDir)
	if root == "" {
		return "", "", errors.New("cache directory unavailable")
	}
	cacheKey, rawBase, err := parseRemoteCFSMThemeSource(themeURL)
	if err != nil {
		return "", "", err
	}
	return filepath.Join(root, cacheKey), rawBase, nil
}

func resolveSafeCacheFilePath(themeDir, relPath string) (string, string, bool) {
	cleanRel, ok := sanitizeThemeAssetRelPath(relPath)
	if !ok {
		return "", "", false
	}
	filesRoot := filepath.Join(themeDir, "files")
	absRoot, err := filepath.Abs(filesRoot)
	if err != nil {
		return "", "", false
	}
	target := filepath.Join(absRoot, filepath.FromSlash(cleanRel))
	absTarget, err := filepath.Abs(target)
	if err != nil {
		return "", "", false
	}
	if !strings.HasPrefix(absTarget, absRoot+string(os.PathSeparator)) {
		return "", "", false
	}
	return absTarget, cleanRel, true
}

func isThemeCachedOnDisk(cacheDir, themeURL string) bool {
	if strings.TrimSpace(cacheDir) == "" || strings.TrimSpace(themeURL) == "" {
		return false
	}
	dir, _, err := themeCacheDirForURL(cacheDir, themeURL)
	if err != nil {
		return false
	}
	idxPath, _, ok := resolveSafeCacheFilePath(dir, "index.html")
	if !ok {
		return false
	}
	info, err := os.Stat(idxPath)
	return err == nil && !info.IsDir() && info.Size() > 0
}

func listCachedCFSMThemes(cacheDir string) []string {
	root := themeCacheRootDir(cacheDir)
	if root == "" {
		return []string{}
	}
	entries, err := os.ReadDir(root)
	if err != nil {
		return []string{}
	}
	seen := make(map[string]struct{})
	out := make([]string, 0, len(entries))
	for _, ent := range entries {
		if !ent.IsDir() {
			continue
		}
		dir := filepath.Join(root, ent.Name())
		idxPath := filepath.Join(dir, "files", "index.html")
		if st, serr := os.Stat(idxPath); serr != nil || st.IsDir() || st.Size() == 0 {
			continue
		}
		id := ent.Name()
		if raw, rerr := os.ReadFile(filepath.Join(dir, "meta.json")); rerr == nil {
			var meta cachedThemeMeta
			if json.Unmarshal(raw, &meta) == nil {
				if strings.TrimSpace(meta.ThemeID) != "" {
					id = strings.TrimSpace(meta.ThemeID)
				} else if strings.TrimSpace(meta.ThemeURL) != "" {
					id = strings.TrimSpace(meta.ThemeURL)
				}
			}
		}
		key := strings.ToLower(id)
		if _, dup := seen[key]; dup {
			continue
		}
		seen[key] = struct{}{}
		out = append(out, id)
	}
	sort.Strings(out)
	return out
}

func readCachedThemeFile(cacheDir, themeURL, relPath string) ([]byte, string, bool) {
	if strings.TrimSpace(cacheDir) == "" || strings.TrimSpace(themeURL) == "" {
		return nil, "", false
	}
	dir, _, err := themeCacheDirForURL(cacheDir, themeURL)
	if err != nil {
		return nil, "", false
	}
	absPath, cleanRel, ok := resolveSafeCacheFilePath(dir, relPath)
	if !ok {
		return nil, "", false
	}
	data, err := os.ReadFile(absPath)
	if err != nil {
		return nil, "", false
	}
	return data, cfsmassets.ContentTypeForPath(cleanRel), true
}

func writeAtomicCacheFile(dstPath string, data []byte) error {
	dir := filepath.Dir(dstPath)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".cfsm-tmp-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
		return err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	if err := os.Rename(tmpName, dstPath); err != nil {
		_ = os.Remove(dstPath)
		if err2 := os.Rename(tmpName, dstPath); err2 != nil {
			_ = os.Remove(tmpName)
			return err2
		}
	}
	return nil
}

func recordCachedThemeMetaFiles(cacheDir, themeID, themeURL, rawBase string, relPaths []string) {
	if strings.TrimSpace(cacheDir) == "" || len(relPaths) == 0 {
		return
	}
	dir, _, derr := themeCacheDirForURL(cacheDir, themeURL)
	if derr != nil {
		return
	}
	metaPath := filepath.Join(dir, "meta.json")
	cfsmThemeCacheMetaMu.Lock()
	defer cfsmThemeCacheMetaMu.Unlock()
	var meta cachedThemeMeta
	if rawMeta, rerr := os.ReadFile(metaPath); rerr == nil {
		_ = json.Unmarshal(rawMeta, &meta)
	}
	if strings.TrimSpace(themeID) != "" {
		meta.ThemeID = strings.TrimSpace(themeID)
	}
	meta.ThemeURL = strings.TrimRight(strings.TrimSpace(themeURL), "/")
	if rawBase != "" {
		meta.RawBase = rawBase
	}
	meta.CachedAt = time.Now().UTC().Format(time.RFC3339)
	existing := make(map[string]struct{}, len(meta.Files)+len(relPaths))
	for _, f := range meta.Files {
		existing[f] = struct{}{}
	}
	changed := false
	for _, rel := range relPaths {
		if rel == "" {
			continue
		}
		if _, ok := existing[rel]; !ok {
			existing[rel] = struct{}{}
			meta.Files = append(meta.Files, rel)
			changed = true
		}
	}
	if changed || len(meta.Files) > 0 {
		sort.Strings(meta.Files)
	}
	if metaBytes, merr := json.MarshalIndent(meta, "", "  "); merr == nil {
		_ = writeAtomicCacheFile(metaPath, metaBytes)
	}
}

func fetchAndCacheThemeFile(
	ctx context.Context,
	hc *http.Client,
	cacheDir string,
	themeID string,
	themeURL string,
	relPath string,
) ([]byte, string, bool, error) {
	return fetchAndCacheThemeFileInternal(ctx, hc, cacheDir, themeID, themeURL, relPath, true)
}

func fetchAndCacheThemeFileInternal(
	ctx context.Context,
	hc *http.Client,
	cacheDir string,
	themeID string,
	themeURL string,
	relPath string,
	updateMeta bool,
) ([]byte, string, bool, error) {
	cleanRel, ok := sanitizeThemeAssetRelPath(relPath)
	if !ok {
		return nil, "", false, fmt.Errorf("%w: invalid theme asset path", ErrInvalidProbeInput)
	}
	if data, ct, hit := readCachedThemeFile(cacheDir, themeURL, cleanRel); hit {
		return data, ct, false, nil
	}
	_, rawBase, err := parseRemoteCFSMThemeSource(themeURL)
	if err != nil {
		return nil, "", false, err
	}
	rawSegs := strings.Split(cleanRel, "/")
	escapedSegs := make([]string, len(rawSegs))
	for i, seg := range rawSegs {
		escapedSegs[i] = url.PathEscape(seg)
	}
	targetURL := rawBase + "/" + strings.Join(escapedSegs, "/")
	if _, verr := netsec.ValidatePublicURL(targetURL, allowLoopbackProbeHub()); verr != nil {
		return nil, "", false, verr
	}
	if hc == nil {
		hc = netsec.NewSafeHTTPClient(25*time.Second, allowLoopbackProbeHub(), nil, nil)
	}
	reqCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, targetURL, nil)
	if err != nil {
		return nil, "", false, err
	}
	req.Header.Set("User-Agent", "RouteHelm-CFSM-Theme-Cache")
	resp, err := hc.Do(req)
	if err != nil {
		return nil, "", false, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, "", false, fmt.Errorf("fetch theme asset %s returned HTTP %d", cleanRel, resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxCFSMThemeFileBytes+1))
	if err != nil {
		return nil, "", false, err
	}
	if len(body) > maxCFSMThemeFileBytes {
		return nil, "", false, fmt.Errorf("theme asset %s exceeds 16 MiB limit", cleanRel)
	}
	if strings.TrimSpace(cacheDir) != "" {
		if dir, _, derr := themeCacheDirForURL(cacheDir, themeURL); derr == nil {
			if absPath, _, pok := resolveSafeCacheFilePath(dir, cleanRel); pok {
				_ = writeAtomicCacheFile(absPath, body)
				if updateMeta {
					recordCachedThemeMetaFiles(cacheDir, themeID, themeURL, rawBase, []string{cleanRel})
				}
			}
		}
	}
	return body, cfsmassets.ContentTypeForPath(cleanRel), true, nil
}

func extractReferencedThemeAssets(html string) []string {
	matches := reHTMLAssetRef.FindAllStringSubmatch(html, -1)
	if len(matches) == 0 {
		return nil
	}
	seen := make(map[string]struct{}, len(matches))
	out := make([]string, 0, len(matches))
	for _, m := range matches {
		if len(m) < 2 {
			continue
		}
		raw := strings.TrimPrefix(strings.TrimPrefix(strings.TrimSpace(m[1]), "./"), "/")
		clean, ok := sanitizeThemeAssetRelPath(raw)
		if !ok || (!strings.HasPrefix(clean, "assets/") && !strings.HasPrefix(clean, "static/")) {
			continue
		}
		if _, dup := seen[clean]; dup {
			continue
		}
		seen[clean] = struct{}{}
		out = append(out, clean)
		if len(out) >= maxCFSMThemePrefetchFiles {
			break
		}
	}
	return out
}

func officialDefaultCacheDir(cacheDir string) (string, error) {
	root := themeCacheRootDir(cacheDir)
	if root == "" {
		return "", errors.New("cache directory unavailable")
	}
	return filepath.Join(root, cfsmOfficialDefaultCacheKey), nil
}

func sharedPublicCacheDir(cacheDir string) (string, error) {
	root := themeCacheRootDir(cacheDir)
	if root == "" {
		return "", errors.New("cache directory unavailable")
	}
	return filepath.Join(root, cfsmSharedPublicCacheKey), nil
}

func isOfficialDefaultCachedOnDisk(cacheDir string) bool {
	if strings.TrimSpace(cacheDir) == "" {
		return false
	}
	dir, err := officialDefaultCacheDir(cacheDir)
	if err != nil {
		return false
	}
	idxPath, _, ok := resolveSafeCacheFilePath(dir, "index.html")
	if !ok {
		return false
	}
	info, err := os.Stat(idxPath)
	return err == nil && !info.IsDir() && info.Size() > 0
}

func readCachedOfficialDefaultFile(cacheDir, relPath string) ([]byte, string, bool) {
	if strings.TrimSpace(cacheDir) == "" {
		return nil, "", false
	}
	dir, err := officialDefaultCacheDir(cacheDir)
	if err != nil {
		return nil, "", false
	}
	absPath, cleanRel, ok := resolveSafeCacheFilePath(dir, relPath)
	if !ok {
		return nil, "", false
	}
	data, err := os.ReadFile(absPath)
	if err != nil {
		return nil, "", false
	}
	return data, cfsmassets.ContentTypeForPath(cleanRel), true
}

func readCachedOfficialDefaultRawBase(cacheDir string) string {
	dir, err := officialDefaultCacheDir(cacheDir)
	if err != nil {
		return ""
	}
	raw, err := os.ReadFile(filepath.Join(dir, "meta.json"))
	if err != nil {
		return ""
	}
	var meta cachedThemeMeta
	if json.Unmarshal(raw, &meta) != nil {
		return ""
	}
	return strings.TrimRight(strings.TrimSpace(meta.RawBase), "/")
}

func recordOfficialDefaultMetaFiles(cacheDir, rawBase string, relPaths []string) {
	if strings.TrimSpace(cacheDir) == "" {
		return
	}
	dir, err := officialDefaultCacheDir(cacheDir)
	if err != nil {
		return
	}
	metaPath := filepath.Join(dir, "meta.json")
	cfsmThemeCacheMetaMu.Lock()
	defer cfsmThemeCacheMetaMu.Unlock()
	var meta cachedThemeMeta
	if rawMeta, rerr := os.ReadFile(metaPath); rerr == nil {
		_ = json.Unmarshal(rawMeta, &meta)
	}
	meta.ThemeID = cfsmOfficialDefaultThemeID
	meta.ThemeURL = ""
	if strings.TrimSpace(rawBase) != "" {
		meta.RawBase = strings.TrimRight(strings.TrimSpace(rawBase), "/")
	}
	meta.CachedAt = time.Now().UTC().Format(time.RFC3339)
	existing := make(map[string]struct{}, len(meta.Files)+len(relPaths))
	for _, f := range meta.Files {
		existing[f] = struct{}{}
	}
	for _, rel := range relPaths {
		if rel == "" {
			continue
		}
		if _, ok := existing[rel]; !ok {
			existing[rel] = struct{}{}
			meta.Files = append(meta.Files, rel)
		}
	}
	if len(meta.Files) > 0 {
		sort.Strings(meta.Files)
	}
	if metaBytes, merr := json.MarshalIndent(meta, "", "  "); merr == nil {
		_ = writeAtomicCacheFile(metaPath, metaBytes)
	}
}

func sanitizeOfficialDefaultRemoteHTML(rawHTML string) (string, error) {
	cleaned := reStripCFChallengeScript.ReplaceAllString(rawHTML, "")
	cleaned = reStripDemoBgStyle.ReplaceAllString(cleaned, "")
	cleaned = reOfficialStaticAttr.ReplaceAllString(cleaned, `$1=$2/static/`)

	lower := strings.ToLower(cleaned)
	if strings.Contains(lower, "/src/frontend/main.js") {
		return "", errors.New("official-default source returned unbuilt Vite dev HTML")
	}
	hasAppRoot := strings.Contains(lower, `id="app"`) || strings.Contains(lower, `id='app'`)
	hasBuiltAsset := strings.Contains(lower, "/static/")
	if !hasAppRoot || !hasBuiltAsset {
		return "", errors.New("official-default upstream did not return built dashboard HTML")
	}
	return cleaned, nil
}

func deriveBaseURLFromFetchedDoc(u *url.URL) string {
	if u == nil {
		return ""
	}
	cp := *u
	cp.RawQuery = ""
	cp.Fragment = ""
	p := cp.Path
	for _, suffix := range []string{"/dashboard.html", "/index.html"} {
		if strings.HasSuffix(strings.ToLower(p), suffix) {
			p = p[:len(p)-len(suffix)]
			break
		}
	}
	cp.Path = strings.TrimRight(p, "/")
	return strings.TrimRight(cp.String(), "/")
}

func fetchRawOfficialAsset(ctx context.Context, hc *http.Client, targetURL string) ([]byte, *url.URL, error) {
	if _, verr := netsec.ValidatePublicURL(targetURL, allowLoopbackProbeHub()); verr != nil {
		return nil, nil, verr
	}
	reqCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, targetURL, nil)
	if err != nil {
		return nil, nil, err
	}
	req.Header.Set("User-Agent", "RouteHelm-CFSM-Theme-Cache")
	resp, err := hc.Do(req)
	if err != nil {
		return nil, nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, resp.Request.URL, fmt.Errorf("GET %s returned HTTP %d", targetURL, resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxCFSMThemeFileBytes+1))
	if err != nil {
		return nil, resp.Request.URL, err
	}
	if len(body) > maxCFSMThemeFileBytes {
		return nil, resp.Request.URL, fmt.Errorf("asset %s exceeds 16 MiB limit", targetURL)
	}
	return body, resp.Request.URL, nil
}

func extractViteLazyStaticChunks(jsText string, limit int) []string {
	matches := reJSRelativeStaticChunk.FindAllStringSubmatch(jsText, -1)
	if len(matches) == 0 {
		return nil
	}
	seen := make(map[string]struct{}, len(matches))
	out := make([]string, 0, len(matches))
	for _, m := range matches {
		if len(m) < 2 {
			continue
		}
		rel := "static/" + strings.TrimPrefix(strings.TrimSpace(m[1]), "/")
		clean, ok := sanitizeThemeAssetRelPath(rel)
		if !ok || !strings.HasPrefix(clean, "static/") {
			continue
		}
		if _, dup := seen[clean]; dup {
			continue
		}
		seen[clean] = struct{}{}
		out = append(out, clean)
		if limit > 0 && len(out) >= limit {
			break
		}
	}
	return out
}

func fetchAndCacheOfficialDefaultFileInternal(
	ctx context.Context,
	hc *http.Client,
	cacheDir string,
	candidateBases []string,
	relPath string,
	updateMeta bool,
) ([]byte, string, bool, error) {
	cleanRel, ok := sanitizeThemeAssetRelPath(relPath)
	if !ok {
		return nil, "", false, fmt.Errorf("%w: invalid official-default asset path", ErrInvalidProbeInput)
	}
	if data, ct, hit := readCachedOfficialDefaultFile(cacheDir, cleanRel); hit {
		return data, ct, false, nil
	}
	if hc == nil {
		hc = netsec.NewSafeHTTPClient(25*time.Second, allowLoopbackProbeHub(), nil, nil)
	}

	seenBase := make(map[string]struct{}, len(candidateBases)+1)
	orderedBases := make([]string, 0, len(candidateBases)+1)
	if stored := readCachedOfficialDefaultRawBase(cacheDir); stored != "" {
		seenBase[stored] = struct{}{}
		orderedBases = append(orderedBases, stored)
	}
	for _, b := range candidateBases {
		cleanBase := strings.TrimRight(strings.TrimSpace(b), "/")
		if cleanBase == "" {
			continue
		}
		if _, dup := seenBase[cleanBase]; dup {
			continue
		}
		seenBase[cleanBase] = struct{}{}
		orderedBases = append(orderedBases, cleanBase)
	}
	if len(orderedBases) == 0 {
		orderedBases = append(orderedBases, cfsmOfficialDefaultRemoteBaseURL)
	}

	rawSegs := strings.Split(cleanRel, "/")
	escapedSegs := make([]string, len(rawSegs))
	for i, seg := range rawSegs {
		escapedSegs[i] = url.PathEscape(seg)
	}
	escapedPath := strings.Join(escapedSegs, "/")

	var lastErr error
	for _, base := range orderedBases {
		body, finalURL, err := fetchRawOfficialAsset(ctx, hc, base+"/"+escapedPath)
		if err != nil {
			lastErr = err
			continue
		}
		if strings.TrimSpace(cacheDir) != "" {
			if dir, derr := officialDefaultCacheDir(cacheDir); derr == nil {
				if absPath, _, pok := resolveSafeCacheFilePath(dir, cleanRel); pok {
					_ = writeAtomicCacheFile(absPath, body)
					if updateMeta {
						resolvedBase := base
						if finalURL != nil {
							if idx := strings.Index(finalURL.Path, "/"+cleanRel); idx >= 0 {
								cp := *finalURL
								cp.Path = strings.TrimRight(finalURL.Path[:idx], "/")
								cp.RawQuery = ""
								cp.Fragment = ""
								resolvedBase = strings.TrimRight(cp.String(), "/")
							}
						}
						recordOfficialDefaultMetaFiles(cacheDir, resolvedBase, []string{cleanRel})
					}
				}
			}
		}
		return body, cfsmassets.ContentTypeForPath(cleanRel), true, nil
	}
	if lastErr == nil {
		lastErr = os.ErrNotExist
	}
	return nil, "", false, lastErr
}

func fetchAndCacheOfficialDefaultFile(
	ctx context.Context,
	hc *http.Client,
	cacheDir string,
	candidateBases []string,
	relPath string,
) ([]byte, string, bool, error) {
	return fetchAndCacheOfficialDefaultFileInternal(ctx, hc, cacheDir, candidateBases, relPath, true)
}

func prefetchOfficialDefaultTheme(
	ctx context.Context,
	hc *http.Client,
	cacheDir string,
	candidateBases []string,
) (int, error) {
	if hc == nil {
		hc = netsec.NewPooledSafeHTTPClient(25*time.Second, allowLoopbackProbeHub(), nil, nil)
		defer hc.CloseIdleConnections()
	}

	var (
		htmlStr         string
		resolvedBase    string
		downloadedFiles = make([]string, 0, 20)
	)
	if cachedHTML, _, hit := readCachedOfficialDefaultFile(cacheDir, "index.html"); hit && len(cachedHTML) > 0 {
		htmlStr = string(cachedHTML)
		resolvedBase = readCachedOfficialDefaultRawBase(cacheDir)
	} else {
		bases := make([]string, 0, len(candidateBases)+1)
		for _, b := range candidateBases {
			if clean := strings.TrimRight(strings.TrimSpace(b), "/"); clean != "" {
				bases = append(bases, clean)
			}
		}
		if len(bases) == 0 {
			bases = append(bases, cfsmOfficialDefaultRemoteBaseURL)
		}

		var lastErr error
		for _, base := range bases {
			docCandidates := []string{base + "/dashboard.html", base + "/", base + "/index.html"}
			for _, docURL := range docCandidates {
				body, finalURL, err := fetchRawOfficialAsset(ctx, hc, docURL)
				if err != nil {
					lastErr = err
					continue
				}
				sanitized, serr := sanitizeOfficialDefaultRemoteHTML(string(body))
				if serr != nil {
					lastErr = serr
					continue
				}
				htmlStr = sanitized
				if derived := deriveBaseURLFromFetchedDoc(finalURL); derived != "" {
					resolvedBase = derived
				} else {
					resolvedBase = base
				}
				if strings.TrimSpace(cacheDir) != "" {
					if dir, derr := officialDefaultCacheDir(cacheDir); derr == nil {
						if absPath, _, pok := resolveSafeCacheFilePath(dir, "index.html"); pok {
							_ = writeAtomicCacheFile(absPath, []byte(sanitized))
						}
					}
				}
				downloadedFiles = append(downloadedFiles, "index.html")
				break
			}
			if htmlStr != "" {
				break
			}
		}
		if htmlStr == "" {
			if lastErr == nil {
				lastErr = errors.New("official-default upstream unavailable")
			}
			return 0, lastErr
		}
	}

	assetBases := candidateBases
	if resolvedBase != "" {
		assetBases = append([]string{resolvedBase}, candidateBases...)
	}

	refs := extractReferencedThemeAssets(htmlStr)
	lazyQueue := make([]string, 0, 16)
	seenLazy := make(map[string]struct{}, len(refs)+16)
	for _, r := range refs {
		seenLazy[r] = struct{}{}
	}

	if len(refs) > 0 {
		workers := cfsmThemePrefetchConcurrency
		if len(refs) < workers {
			workers = len(refs)
		}
		jobs := make(chan string, len(refs))
		for _, rel := range refs {
			jobs <- rel
		}
		close(jobs)

		var (
			mu sync.Mutex
			wg sync.WaitGroup
		)
		wg.Add(workers)
		for i := 0; i < workers; i++ {
			go func() {
				defer wg.Done()
				for rel := range jobs {
					if ctx.Err() != nil {
						return
					}
					data, _, downloaded, aerr := fetchAndCacheOfficialDefaultFileInternal(ctx, hc, cacheDir, assetBases, rel, false)
					if aerr != nil {
						continue
					}
					mu.Lock()
					if downloaded {
						downloadedFiles = append(downloadedFiles, rel)
					}
					if strings.HasPrefix(rel, "static/") && strings.HasSuffix(strings.ToLower(rel), ".js") && len(data) > 0 {
						for _, chunk := range extractViteLazyStaticChunks(string(data), maxCFSMOfficialPrefetchFiles) {
							if _, exists := seenLazy[chunk]; !exists {
								seenLazy[chunk] = struct{}{}
								lazyQueue = append(lazyQueue, chunk)
							}
						}
					}
					mu.Unlock()
				}
			}()
		}
		wg.Wait()
	}

	if len(lazyQueue) > maxCFSMOfficialPrefetchFiles {
		lazyQueue = lazyQueue[:maxCFSMOfficialPrefetchFiles]
	}
	if len(lazyQueue) > 0 {
		workers := cfsmThemePrefetchConcurrency
		if len(lazyQueue) < workers {
			workers = len(lazyQueue)
		}
		jobs := make(chan string, len(lazyQueue))
		for _, rel := range lazyQueue {
			jobs <- rel
		}
		close(jobs)

		var (
			mu sync.Mutex
			wg sync.WaitGroup
		)
		wg.Add(workers)
		for i := 0; i < workers; i++ {
			go func() {
				defer wg.Done()
				for rel := range jobs {
					if ctx.Err() != nil {
						return
					}
					if _, _, downloaded, aerr := fetchAndCacheOfficialDefaultFileInternal(ctx, hc, cacheDir, assetBases, rel, false); aerr == nil && downloaded {
						mu.Lock()
						downloadedFiles = append(downloadedFiles, rel)
						mu.Unlock()
					}
				}
			}()
		}
		wg.Wait()
	}

	if len(downloadedFiles) > 0 {
		recordOfficialDefaultMetaFiles(cacheDir, resolvedBase, downloadedFiles)
	}
	return len(downloadedFiles), nil
}

func fetchAndCacheUpstreamSharedFile(
	ctx context.Context,
	hc *http.Client,
	cacheDir string,
	candidateBases []string,
	relPath string,
) ([]byte, string, bool, error) {
	cleanRel, ok := sanitizeThemeAssetRelPath(relPath)
	if !ok || (!strings.HasPrefix(cleanRel, "files/") && !strings.HasPrefix(cleanRel, "mikus/")) {
		return nil, "", false, fmt.Errorf("%w: unsupported on-demand shared path", ErrInvalidProbeInput)
	}
	if strings.TrimSpace(cacheDir) != "" {
		if dir, derr := sharedPublicCacheDir(cacheDir); derr == nil {
			if absPath, _, pok := resolveSafeCacheFilePath(dir, cleanRel); pok {
				if data, rerr := os.ReadFile(absPath); rerr == nil {
					return data, cfsmassets.ContentTypeForPath(cleanRel), false, nil
				}
			}
		}
	}
	if hc == nil {
		hc = netsec.NewSafeHTTPClient(25*time.Second, allowLoopbackProbeHub(), nil, nil)
	}
	bases := make([]string, 0, len(candidateBases)+1)
	for _, b := range candidateBases {
		if clean := strings.TrimRight(strings.TrimSpace(b), "/"); clean != "" {
			bases = append(bases, clean)
		}
	}
	if len(bases) == 0 {
		bases = append(bases, cfsmOfficialPublicRawBaseURL)
	}

	rawSegs := strings.Split(cleanRel, "/")
	escapedSegs := make([]string, len(rawSegs))
	for i, seg := range rawSegs {
		escapedSegs[i] = url.PathEscape(seg)
	}
	escapedPath := strings.Join(escapedSegs, "/")

	var lastErr error
	for _, base := range bases {
		body, _, err := fetchRawOfficialAsset(ctx, hc, base+"/"+escapedPath)
		if err != nil {
			lastErr = err
			continue
		}
		if strings.TrimSpace(cacheDir) != "" {
			if dir, derr := sharedPublicCacheDir(cacheDir); derr == nil {
				if absPath, _, pok := resolveSafeCacheFilePath(dir, cleanRel); pok {
					_ = writeAtomicCacheFile(absPath, body)
				}
			}
		}
		return body, cfsmassets.ContentTypeForPath(cleanRel), true, nil
	}
	if lastErr == nil {
		lastErr = os.ErrNotExist
	}
	return nil, "", false, lastErr
}

const cfsmThemePrefetchConcurrency = 6

func prefetchRemoteTheme(
	ctx context.Context,
	hc *http.Client,
	cacheDir string,
	themeID string,
	themeURL string,
) (int, error) {
	if hc == nil {
		hc = netsec.NewPooledSafeHTTPClient(25*time.Second, allowLoopbackProbeHub(), nil, nil)
		defer hc.CloseIdleConnections()
	}
	_, rawBase, _ := parseRemoteCFSMThemeSource(themeURL)
	idxBytes, _, downloadedIdx, err := fetchAndCacheThemeFileInternal(ctx, hc, cacheDir, themeID, themeURL, "index.html", false)
	if err != nil {
		return 0, err
	}
	downloadedFiles := make([]string, 0, 16)
	if downloadedIdx {
		downloadedFiles = append(downloadedFiles, "index.html")
	}
	refs := extractReferencedThemeAssets(string(idxBytes))
	if len(refs) > 0 {
		workers := cfsmThemePrefetchConcurrency
		if len(refs) < workers {
			workers = len(refs)
		}
		jobs := make(chan string, len(refs))
		for _, rel := range refs {
			jobs <- rel
		}
		close(jobs)

		var (
			mu sync.Mutex
			wg sync.WaitGroup
		)
		wg.Add(workers)
		for i := 0; i < workers; i++ {
			go func() {
				defer wg.Done()
				for rel := range jobs {
					if ctx.Err() != nil {
						return
					}
					if _, _, downloaded, aerr := fetchAndCacheThemeFileInternal(ctx, hc, cacheDir, themeID, themeURL, rel, false); aerr == nil && downloaded {
						mu.Lock()
						downloadedFiles = append(downloadedFiles, rel)
						mu.Unlock()
					}
				}
			}()
		}
		wg.Wait()
	}
	if len(downloadedFiles) > 0 {
		recordCachedThemeMetaFiles(cacheDir, themeID, themeURL, rawBase, downloadedFiles)
	}
	return len(downloadedFiles), nil
}
