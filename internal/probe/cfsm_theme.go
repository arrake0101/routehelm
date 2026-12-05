package probe

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"time"

	"routehelm/internal/netsec"
	"routehelm/internal/store"
)

const (
	cfsmOfficialThemeStoreRawURL = "https://raw.githubusercontent.com/huilang-me/CFSM-Theme-Store/refs/heads/main/themes.json"
	maxCFSMThemeCatalogBytes     = 2 << 20 // 2 MiB safety cap
	cfsmOfficialDefaultName      = "Official Default"
)

// CFSMThemeEntry represents a single CF-Server-Monitor Web UI template from the panel proxy,
// upstream huilang-me/CFSM-Theme-Store catalog, or curated offline fallback.
type CFSMThemeEntry struct {
	ID          string   `json:"id"`
	Name        string   `json:"name"`
	Author      string   `json:"author,omitempty"`
	RepoURL     string   `json:"repoUrl,omitempty"`
	Branch      string   `json:"branch,omitempty"`
	ThemeURL    string   `json:"themeUrl"`
	Description string   `json:"description,omitempty"`
	Tags        []string `json:"tags,omitempty"`
	Official    bool     `json:"official,omitempty"`
	Source      string   `json:"source"` // "panel" | "github" | "builtin"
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

func (m *HubManager) ListCFSMThemes(ctx context.Context) (CFSMThemeState, error) {
	if m == nil {
		return CFSMThemeState{}, errors.New("probe hub unavailable")
	}
	_, _, _, cacheEP := m.activePanelCacheEndpoint()
	m.mu.RLock()
	if m.cachedThemes != nil && m.cachedThemesEP == cacheEP && time.Since(m.cachedThemesAt) < cfsmThemeCacheTTL {
		cached := cloneCFSMThemeState(*m.cachedThemes)
		m.mu.RUnlock()
		return cached, nil
	}
	m.mu.RUnlock()

	_, cachedJWT := m.getCachedCFSMAuth(cacheEP)
	state, obtainedJWT, err := listCFSMThemesWithJWT(ctx, m.deployDeps(), cachedJWT)
	if err != nil {
		return CFSMThemeState{}, err
	}
	if cacheEP != "" && obtainedJWT != "" {
		m.updateCachedCFSMAuth(cacheEP, "", obtainedJWT, false)
	}
	cp := cloneCFSMThemeState(state)
	m.mu.Lock()
	m.cachedThemes = &cp
	m.cachedThemesAt = time.Now()
	m.cachedThemesEP = cacheEP
	m.mu.Unlock()
	return state, nil
}

func (m *HubManager) ApplyCFSMTheme(ctx context.Context, req ApplyCFSMThemeRequest) (ApplyCFSMThemeResult, error) {
	res, err := ApplyCFSMTheme(ctx, m.deployDeps(), req)
	if err != nil {
		return ApplyCFSMThemeResult{}, err
	}
	m.mu.Lock()
	m.invalidateThemeCacheLocked()
	m.mu.Unlock()
	if res.DefaultSaved && m.cfgMgr != nil {
		m.emit("settings:updated", m.cfgMgr.Get())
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

func officialDefaultThemeEntry() CFSMThemeEntry {
	return CFSMThemeEntry{
		ID:          "official-default",
		Name:        cfsmOfficialDefaultName,
		Author:      "huilang-me",
		RepoURL:     "https://github.com/huilang-me/CF-Server-Monitor",
		Branch:      "main",
		ThemeURL:    "",
		Description: "Built-in official CF-Server-Monitor Web UI (zero external theme assets).",
		Tags:        []string{"Official", "Builtin"},
		Official:    true,
		Source:      "builtin",
	}
}

func curatedBuiltinCFSMThemes() []CFSMThemeEntry {
	return []CFSMThemeEntry{
		officialDefaultThemeEntry(),
		{
			ID:          "luminaplus",
			Name:        "LuminaPlus",
			Author:      "volcano-1025",
			RepoURL:     "https://github.com/volcano-1025/CFSM-Theme-LuminaPlus",
			Branch:      "dist",
			ThemeURL:    "https://github.com/volcano-1025/CFSM-Theme-LuminaPlus/tree/dist",
			Description: "Clean card-based layout with large/compact/mini/list modes, carrier latency and traffic stats.",
			Tags:        []string{"Cards", "Realtime"},
			Source:      "builtin",
		},
		{
			ID:          "atlas",
			Name:        "Atlas",
			Author:      "huilang-me",
			RepoURL:     "https://github.com/Tokinx/cf-server-monitor-theme-emerald",
			Branch:      "build",
			ThemeURL:    "https://github.com/Tokinx/cf-server-monitor-theme-emerald/tree/build",
			Description: "Structured fleet atlas dashboard with clean regional grouping and status overview.",
			Tags:        []string{"Atlas", "Cards", "Realtime"},
			Source:      "builtin",
		},
		{
			ID:          "crt",
			Name:        "CRT",
			Author:      "huilang-me",
			RepoURL:     "https://github.com/huilang-me/CFSM-CRT",
			Branch:      "dist",
			ThemeURL:    "https://github.com/huilang-me/CFSM-CRT/tree/dist",
			Description: "Terminal-style monochrome monitor inspired by tmux, htop and top with 6 color schemes.",
			Tags:        []string{"Terminal", "Monospace", "Realtime"},
			Source:      "builtin",
		},
		{
			ID:          "horizon",
			Name:        "Horizon",
			Author:      "akasls",
			RepoURL:     "https://github.com/akasls/Horizon-CF-Server-Monitor",
			Branch:      "build",
			ThemeURL:    "https://github.com/akasls/Horizon-CF-Server-Monitor/tree/build",
			Description: "Flat, modern precision dashboard theme for CF-Server-Monitor.",
			Tags:        []string{"Flat", "Clean"},
			Source:      "builtin",
		},
	}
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
	if u.Scheme != "http" && u.Scheme != "https" {
		return "", fmt.Errorf("%w: themeUrl must use http or https", ErrInvalidProbeInput)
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
	state.Themes = catalogThemes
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
	if _, err := netsec.ValidatePublicURL(panelURL+"/admin/api", allowLoopbackProbeHub()); err != nil {
		return err
	}
	jwtTok, err := loginCFSMAdminJWT(ctx, hc, panelURL, apiSecret)
	if err != nil || jwtTok == "" {
		if err == nil {
			err = errors.New("empty admin token")
		}
		return fmt.Errorf("admin login failed: %w", err)
	}

	existing, _ := fetchCFSMAdminSettings(ctx, hc, panelURL, jwtTok)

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
		return fmt.Errorf("save_settings failed: %w", err)
	}

	if len(themeOptions) > 0 {
		if _, err := postCFSMAdminAction(ctx, hc, panelURL, jwtTok, map[string]any{
			"action":        "save_theme_options",
			"theme_options": themeOptions,
		}); err != nil {
			return fmt.Errorf("save_theme_options failed: %w", err)
		}
	}
	return nil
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

var reMonitorSlugBad = regexp.MustCompile(`[^a-z0-9-]+`)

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
