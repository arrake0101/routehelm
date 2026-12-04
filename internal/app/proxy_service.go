package app

import (
	"context"
	"errors"
	"fmt"
	"math"
	"net"
	"net/netip"
	"net/url"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"routehelm/internal/config"
	"routehelm/internal/probe"
	"routehelm/internal/proxy"
	"routehelm/internal/store"
	"routehelm/internal/subscription"
)

const (
	EventProxyKernelProgress = "proxy:kernel_progress"

	antiLoopReloadDebounce = 1500 * time.Millisecond
)

// ProxyRuntimeStatusDTO embeds proxy.ProxyRuntimeStatus and adds kernelSha256
// for 1:1 parity with frontend/src/lib/proxy-types.ts.
type ProxyRuntimeStatusDTO struct {
	proxy.ProxyRuntimeStatus
	KernelSHA256 string `json:"kernelSha256,omitempty"`
}

// KernelDownloadProgressDTO matches KernelDownloadProgress in proxy-types.ts.
type KernelDownloadProgressDTO struct {
	Active          bool   `json:"active"`
	DownloadedBytes int64  `json:"downloadedBytes"`
	TotalBytes      int64  `json:"totalBytes"`
	Percent         int    `json:"percent"`
	Stage           string `json:"stage,omitempty"` // "downloading" | "verifying" | "extracting" | "done" | "cancelled" | "error"
	Version         string `json:"version,omitempty"`
	Error           string `json:"error,omitempty"`
}

// ProxyStartRequest matches ProxyStartInput in proxy-types.ts.
type ProxyStartRequest struct {
	SourceKind  string `json:"sourceKind,omitempty"`
	ProfileID   string `json:"profileId,omitempty"`
	Mode        string `json:"mode,omitempty"`
	SystemProxy *bool  `json:"systemProxy,omitempty"`
}

// ProxyImportExternalRequest matches ProxyImportExternalInput in proxy-types.ts.
type ProxyImportExternalRequest struct {
	Name string `json:"name,omitempty"`
	Path string `json:"path"`
}

// ProxyService exposes the Local Proxy Client & Managed sing-box Kernel module
// over both Wails v3 bindings and headless HTTP JSON-RPC.
type ProxyService struct {
	deps *Deps

	dlMu     sync.Mutex
	dlCancel context.CancelFunc
	dlSeq    uint64

	reloadMu    sync.Mutex
	reloadTimer *time.Timer
	reloadGen   uint64
}

func NewProxyService(deps *Deps) *ProxyService {
	return &ProxyService{deps: deps}
}

func newAppProxyManager(d *Deps) *proxy.Manager {
	dataDir := strings.TrimSpace(d.Paths.DataDir)
	if dataDir == "" {
		dataDir = d.Paths.HomeDir
	}
	cacheDir := strings.TrimSpace(d.Paths.CacheDir)
	if cacheDir == "" {
		cacheDir = filepath.Join(d.Paths.HomeDir, "cache")
	}

	return proxy.NewManager(proxy.ManagerConfig{
		DataDir:  dataDir,
		CacheDir: cacheDir,
		ResolveKernelFunc: func(customPath string) proxy.KernelInfo {
			cp := strings.TrimSpace(customPath)
			if cp == "" && d.Config != nil {
				cp = strings.TrimSpace(d.Config.Get().LocalProxy.CustomBinPath)
			}
			info := probe.ManagedSingBoxStatusWithCustom(dataDir, cp)
			return proxy.KernelInfo{
				Installed: info.Installed,
				Path:      info.Path,
				Source:    info.Source,
				Version:   info.Version,
			}
		},
		CompileFunc: func(ctx context.Context, req proxy.CompileRequest) (proxy.CompileResult, error) {
			if d.Subscription == nil {
				return proxy.CompileResult{}, errors.New("subscription manager unavailable")
			}
			anti := collectAntiLoopTargets(ctx, d)
			customBin := ""
			if d.Config != nil {
				customBin = strings.TrimSpace(d.Config.Get().LocalProxy.CustomBinPath)
			}
			cacheFilePath := strings.TrimSpace(req.CacheFilePath)
			if cacheFilePath == "" && cacheDir != "" {
				cacheFilePath = filepath.Join(cacheDir, "singbox", "cache.db")
			}

			compiled, err := d.Subscription.CompileForSidecar(ctx, subscription.SidecarCompileOptions{
				SourceKind:          req.SourceKind,
				ProfileID:           req.ProfileID,
				ExternalFilePath:    req.ExternalFilePath,
				MixedListenHost:     req.MixedListenHost,
				MixedPort:           req.MixedPort,
				AllowLAN:            req.AllowLAN,
				ClashAPIAddr:        req.ClashAPIAddr,
				ClashAPISecret:      req.ClashAPISecret,
				DefaultMode:         req.DefaultMode,
				CacheFilePath:       cacheFilePath,
				DirectBypassIPs:     anti.RawIPs,
				DirectBypassDomains: anti.RawDomains,
				CustomSingBoxPath:   customBin,
			})
			if err != nil {
				return proxy.CompileResult{}, err
			}
			return proxy.CompileResult{
				ConfigJSON:          compiled.ConfigJSON,
				ExtraSecrets:        compiled.ExtraSecrets,
				AntiLoopHostCount:   anti.HostCount,
				AntiLoopProbeDomain: anti.ProbeDomain,
				AntiLoopCIDRs:       anti.CIDRs,
				AntiLoopDomains:     anti.Domains,
				ProfileName:         compiled.ProfileName,
			}, nil
		},
		ScrubFunc: func(s string) string {
			if d.Vault != nil {
				return d.Vault.ScrubText(s)
			}
			return s
		},
		EmitFunc: func(event string, data any) {
			if event == proxy.EventProxyStatus {
				if st, ok := data.(proxy.ProxyRuntimeStatus); ok && d.ProxySvc != nil {
					d.Emit(event, d.ProxySvc.enrichStatus(context.Background(), st))
					return
				}
			}
			d.Emit(event, data)
		},
		EnrichNodesFunc: func(groups []proxy.ProxyGroupDTO) []proxy.ProxyGroupDTO {
			return enrichProxyGroupsWithTelemetry(context.Background(), d, groups)
		},
	})
}

type antiLoopSnapshot struct {
	RawIPs      []string
	RawDomains  []string
	CIDRs       []string
	Domains     []string
	HostCount   int
	ProbeDomain string
}

func collectAntiLoopTargets(ctx context.Context, d *Deps) antiLoopSnapshot {
	if ctx == nil {
		ctx = context.Background()
	}
	var out antiLoopSnapshot
	if d == nil {
		return out
	}

	cidrSet := make(map[string]struct{})
	domainSet := make(map[string]struct{})

	addTarget := func(raw string) bool {
		host := extractAntiLoopHost(raw)
		if host == "" {
			return false
		}
		if p, err := netip.ParsePrefix(host); err == nil {
			m := p.Masked().String()
			cidrSet[m] = struct{}{}
			out.RawIPs = append(out.RawIPs, m)
			return true
		}
		if addr, err := netip.ParseAddr(host); err == nil {
			addr = addr.Unmap()
			if addr.IsLoopback() {
				return false
			}
			var cidr string
			if addr.Is4() {
				cidr = addr.String() + "/32"
			} else {
				cidr = addr.String() + "/128"
			}
			cidrSet[cidr] = struct{}{}
			out.RawIPs = append(out.RawIPs, addr.String())
			return true
		}
		if host == "localhost" {
			return false
		}
		domainSet[host] = struct{}{}
		out.RawDomains = append(out.RawDomains, host)
		return true
	}

	// 1. All managed VPS SSH IPs / domains from SQLite Store
	if d.Store != nil {
		if hosts, err := d.Store.ListHosts(ctx); err == nil {
			counted := make(map[string]struct{}, len(hosts))
			for _, h := range hosts {
				target := extractAntiLoopHost(h.Host)
				if target == "" {
					continue
				}
				if addTarget(target) {
					counted[target] = struct{}{}
				}
			}
			out.HostCount = len(counted)
		}
	}

	// 2. Active & configured Probe Hub domains (CFSM Panel / Worker URL / CustomDomain / Host Hub)
	probeCandidates := make([]string, 0, 6)
	if d.ProbeHub != nil {
		hs := d.ProbeHub.GetHubStatus()
		probeCandidates = append(probeCandidates, hs.ActiveEndpoint, hs.PanelURL)
	}
	if d.Config != nil {
		ph := d.Config.Get().ProbeHub
		probeCandidates = append(probeCandidates,
			ph.CFCustomDomain,
			ph.CFWorkerURL,
			ph.Endpoint,
			ph.FallbackPublicBaseURL,
		)
	}
	for _, cand := range probeCandidates {
		host := extractAntiLoopHost(cand)
		if host == "" || host == "localhost" {
			continue
		}
		if addr, err := netip.ParseAddr(host); err == nil && addr.IsLoopback() {
			continue
		}
		if out.ProbeDomain == "" {
			out.ProbeDomain = host
		}
		addTarget(host)
	}

	if len(cidrSet) > 0 {
		out.CIDRs = make([]string, 0, len(cidrSet))
		for c := range cidrSet {
			out.CIDRs = append(out.CIDRs, c)
		}
		sort.Strings(out.CIDRs)
	}
	if len(domainSet) > 0 {
		out.Domains = make([]string, 0, len(domainSet))
		for dm := range domainSet {
			out.Domains = append(out.Domains, dm)
		}
		sort.Strings(out.Domains)
	}
	return out
}

func extractAntiLoopHost(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	if strings.Contains(s, "://") {
		if u, err := url.Parse(s); err == nil && strings.TrimSpace(u.Hostname()) != "" {
			s = u.Hostname()
		}
	} else if h, _, err := net.SplitHostPort(s); err == nil && strings.TrimSpace(h) != "" {
		s = h
	}
	s = strings.ToLower(strings.TrimSuffix(strings.Trim(strings.TrimSpace(s), "[]"), "."))
	if s == "" || strings.ContainsAny(s, " \t\r\n/\\?#") {
		return ""
	}
	return s
}

func enrichProxyGroupsWithTelemetry(ctx context.Context, d *Deps, groups []proxy.ProxyGroupDTO) []proxy.ProxyGroupDTO {
	if d == nil || len(groups) == 0 {
		return groups
	}

	type selfNodeMeta struct {
		HostID string
	}
	byName := make(map[string]selfNodeMeta)
	if d.Store != nil {
		if nodes, err := d.Store.ListProxyNodes(ctx); err == nil {
			for _, n := range nodes {
				if n.SourceType != "self_hosted" && strings.TrimSpace(n.HostID) == "" {
					continue
				}
				key := strings.ToLower(strings.TrimSpace(n.Name))
				if key != "" {
					byName[key] = selfNodeMeta{HostID: strings.TrimSpace(n.HostID)}
				}
			}
		}
	}
	if len(byName) == 0 {
		return groups
	}

	hostsByID := make(map[string]store.HostRecord)
	if d.Store != nil {
		if hosts, err := d.Store.ListHosts(ctx); err == nil {
			for _, h := range hosts {
				hostsByID[h.ID] = h
			}
		}
	}

	telemetryByHost := make(map[string]probe.HostTelemetryFrame)
	if d.ProbeHub != nil {
		for _, f := range d.ProbeHub.GetAllTelemetry() {
			telemetryByHost[strings.TrimSpace(f.HostID)] = f
		}
	}

	for gi := range groups {
		for ni := range groups[gi].Nodes {
			node := &groups[gi].Nodes[ni]
			meta, ok := byName[strings.ToLower(strings.TrimSpace(node.Name))]
			if !ok {
				continue
			}
			node.SelfHosted = true
			node.HostID = meta.HostID
			if meta.HostID == "" {
				continue
			}
			if frame, hasFrame := telemetryByHost[meta.HostID]; hasFrame {
				online := frame.Online
				node.ProbeOnline = &online
				if hostRec, hasHost := hostsByID[meta.HostID]; hasHost && hostRec.MonthlyBwGB > 0 {
					usedBytes := float64(frame.MonthRxBytes + frame.MonthTxBytes)
					quotaBytes := hostRec.MonthlyBwGB * 1024 * 1024 * 1024
					pct := math.Round(math.Min(100, math.Max(0, (usedBytes/quotaBytes)*100))*10) / 10
					node.QuotaPct = &pct
				}
			}
		}
	}
	return groups
}

func (s *ProxyService) localProxySettings() config.LocalProxySettings {
	if s == nil || s.deps == nil || s.deps.Config == nil {
		return config.DefaultLocalProxySettings()
	}
	return s.deps.Config.Get().LocalProxy
}

func (s *ProxyService) effectiveDataDir() string {
	if s == nil || s.deps == nil {
		return ""
	}
	if d := strings.TrimSpace(s.deps.Paths.DataDir); d != "" {
		return d
	}
	return strings.TrimSpace(s.deps.Paths.HomeDir)
}

func (s *ProxyService) enrichStatus(ctx context.Context, base proxy.ProxyRuntimeStatus) ProxyRuntimeStatusDTO {
	lp := s.localProxySettings()
	kInfo := probe.ManagedSingBoxStatusWithCustom(s.effectiveDataDir(), lp.CustomBinPath)

	// Always enrich kernel metadata (including SHA-256) even when stopped.
	if !base.Running || base.KernelPath == "" {
		base.KernelInstalled = kInfo.Installed
		base.KernelPath = kInfo.Path
		base.KernelSource = kInfo.Source
		base.KernelVersion = kInfo.Version
	} else if base.KernelVersion == "" {
		base.KernelVersion = kInfo.Version
	}

	// Always populate Anti-Loop host count & Probe Hub domain even when stopped.
	anti := collectAntiLoopTargets(ctx, s.deps)
	if !base.Running || base.AntiLoopHostCount == 0 {
		base.AntiLoopHostCount = anti.HostCount
	}
	if !base.Running || base.AntiLoopProbeDomain == "" {
		base.AntiLoopProbeDomain = anti.ProbeDomain
	}

	if !base.Running {
		host := strings.TrimSpace(lp.MixedHost)
		if lp.AllowLAN && (host == "" || host == "127.0.0.1") {
			host = "0.0.0.0"
		} else if host == "" {
			host = proxy.DefaultMixedHost
		}
		port := lp.MixedPort
		if port <= 0 {
			port = proxy.DefaultMixedPort
		}
		base.MixedListen = net.JoinHostPort(host, strconv.Itoa(port))
		base.MixedPort = port
		base.AllowLAN = lp.AllowLAN
		if lp.LastMode != "" {
			base.Mode = lp.LastMode
		}
		if lp.TunMode != "" {
			base.TunMode = lp.TunMode
		}
		if lp.ActiveSourceKind != "" {
			base.ActiveSourceKind = lp.ActiveSourceKind
		}
		base.ActiveProfileID = lp.ActiveProfileID
		base.ActiveProfileName = s.resolveProfileDisplayName(ctx, lp.ActiveSourceKind, lp.ActiveProfileID)
	}

	sha := kInfo.SHA256
	if base.Running && base.KernelPath != "" && !strings.EqualFold(filepath.Clean(base.KernelPath), filepath.Clean(kInfo.Path)) {
		// Recompute via status if running binary differs from current custom/managed resolution.
		alt := probe.ManagedSingBoxStatusWithCustom(s.effectiveDataDir(), base.KernelPath)
		if alt.SHA256 != "" {
			sha = alt.SHA256
		}
	}

	return ProxyRuntimeStatusDTO{
		ProxyRuntimeStatus: base,
		KernelSHA256:       sha,
	}
}

func (s *ProxyService) resolveProfileDisplayName(ctx context.Context, sourceKind, profileID string) string {
	pid := strings.TrimSpace(profileID)
	if pid == "" || s == nil || s.deps == nil {
		return ""
	}
	switch strings.ToLower(strings.TrimSpace(sourceKind)) {
	case proxy.SourceExternalFile:
		if s.deps.Proxy != nil {
			if list, err := s.deps.Proxy.ListExternalProfiles(); err == nil {
				for _, p := range list {
					if p.ID == pid {
						return p.Name
					}
				}
			}
		}
	default:
		if s.deps.Store != nil {
			if rec, err := s.deps.Store.GetSubscriptionProfile(ctx, pid); err == nil {
				return rec.Name
			}
		}
	}
	return ""
}

func (s *ProxyService) resolveStartTarget(ctx context.Context, req ProxyStartRequest, lp config.LocalProxySettings) (sourceKind, profileID, externalPath string, err error) {
	sourceKind = strings.ToLower(strings.TrimSpace(req.SourceKind))
	if sourceKind == "" {
		sourceKind = strings.ToLower(strings.TrimSpace(lp.ActiveSourceKind))
	}
	if sourceKind == "" {
		sourceKind = proxy.SourceSubscriptionProfile
	}
	profileID = strings.TrimSpace(req.ProfileID)
	if profileID == "" {
		profileID = strings.TrimSpace(lp.ActiveProfileID)
	}

	switch sourceKind {
	case proxy.SourceSubscriptionProfile:
		if profileID != "" && s.deps.Store != nil {
			if _, gerr := s.deps.Store.GetSubscriptionProfile(ctx, profileID); gerr == nil {
				return sourceKind, profileID, "", nil
			} else if strings.TrimSpace(req.ProfileID) != "" {
				return "", "", "", gerr
			}
			// Stale saved profileId (or uninstalled default) -> fall through to auto-pick.
			profileID = ""
		}
		if profileID == "" && s.deps.Subscription != nil {
			profiles, lerr := s.deps.Subscription.ListSubscriptionProfiles(ctx)
			if lerr == nil && len(profiles) > 0 {
				// Prefer singbox_desktop, then any singbox*, then first available profile.
				for _, p := range profiles {
					if strings.EqualFold(strings.TrimSpace(p.TargetFormat), "singbox_desktop") {
						return sourceKind, p.ID, "", nil
					}
				}
				for _, p := range profiles {
					if strings.HasPrefix(strings.ToLower(strings.TrimSpace(p.TargetFormat)), "singbox") {
						return sourceKind, p.ID, "", nil
					}
				}
				return sourceKind, profiles[0].ID, "", nil
			}
		}
		if profileID == "" {
			return "", "", "", fmt.Errorf("%w: no subscription profile available; create a subscription profile or import an external sing-box config first", ErrInvalidInput)
		}
		return sourceKind, profileID, "", nil

	case proxy.SourceExternalFile:
		if s.deps.Proxy == nil {
			return "", "", "", errors.New("proxy runtime unavailable")
		}
		profiles, lerr := s.deps.Proxy.ListExternalProfiles()
		if lerr != nil {
			return "", "", "", lerr
		}
		if profileID == "" && len(profiles) > 0 {
			return sourceKind, profiles[0].ID, profiles[0].Path, nil
		}
		for _, p := range profiles {
			if p.ID == profileID {
				return sourceKind, p.ID, p.Path, nil
			}
		}
		return "", "", "", fmt.Errorf("%w: external profile %q not found", proxy.ErrInvalidProfilePath, profileID)

	default:
		return "", "", "", fmt.Errorf("%w: unsupported sourceKind %q", ErrInvalidInput, sourceKind)
	}
}

func (s *ProxyService) persistLocalProxy(lp config.LocalProxySettings) (config.LocalProxySettings, error) {
	if s == nil || s.deps == nil || s.deps.Config == nil {
		return lp, nil
	}
	nextSettings, rev, err := s.deps.Config.UpdateLocalProxyWithRev(lp)
	if err != nil {
		return s.localProxySettings(), err
	}
	s.deps.emitSettingsUpdated(rev, nextSettings)
	return nextSettings.LocalProxy, nil
}

func (s *ProxyService) buildStartOptions(ctx context.Context, req ProxyStartRequest) (proxy.StartOptions, config.LocalProxySettings, error) {
	lp := s.localProxySettings()
	sourceKind, profileID, extPath, err := s.resolveStartTarget(ctx, req, lp)
	if err != nil {
		return proxy.StartOptions{}, lp, err
	}
	mode := strings.TrimSpace(req.Mode)
	if mode == "" {
		mode = strings.TrimSpace(lp.LastMode)
	}
	normMode, err := proxy.NormalizeMode(mode)
	if err != nil {
		return proxy.StartOptions{}, lp, err
	}
	enableSysProxy := lp.LastSystemProxy
	if req.SystemProxy != nil {
		enableSysProxy = *req.SystemProxy
	}
	mixedHost := strings.TrimSpace(lp.MixedHost)
	if lp.AllowLAN && (mixedHost == "" || mixedHost == "127.0.0.1") {
		mixedHost = "0.0.0.0"
	}
	if mixedHost == "" {
		mixedHost = proxy.DefaultMixedHost
	}
	mixedPort := lp.MixedPort
	if mixedPort <= 0 {
		mixedPort = proxy.DefaultMixedPort
	}
	return proxy.StartOptions{
		SourceKind:        sourceKind,
		ProfileID:         profileID,
		ExternalFilePath:  extPath,
		MixedListenHost:   mixedHost,
		MixedPort:         mixedPort,
		AllowLAN:          lp.AllowLAN,
		Mode:              normMode,
		EnableSystemProxy: enableSysProxy,
		SystemProxyBypass: lp.BypassList,
		CustomBinPath:     lp.CustomBinPath,
	}, lp, nil
}

// GetStatus returns the enriched runtime & managed kernel status even when stopped.
func (s *ProxyService) GetStatus() (ProxyRuntimeStatusDTO, error) {
	if s == nil || s.deps == nil || s.deps.Proxy == nil {
		return ProxyRuntimeStatusDTO{}, errors.New("proxy runtime unavailable")
	}
	return s.enrichStatus(context.Background(), s.deps.Proxy.Status()), nil
}

// Start compiles the active profile with Anti-Loop rules and launches the sing-box Sidecar.
func (s *ProxyService) Start(req ProxyStartRequest) (ProxyRuntimeStatusDTO, error) {
	if s == nil || s.deps == nil || s.deps.Proxy == nil {
		return ProxyRuntimeStatusDTO{}, errors.New("proxy runtime unavailable")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	opts, lp, err := s.buildStartOptions(ctx, req)
	if err != nil {
		return s.enrichStatus(ctx, s.deps.Proxy.Status()), s.deps.scrubErr(err)
	}

	st, err := s.deps.Proxy.Start(ctx, opts)
	if err != nil {
		return s.enrichStatus(ctx, st), s.deps.scrubErr(err)
	}

	lp.ActiveSourceKind = opts.SourceKind
	lp.ActiveProfileID = opts.ProfileID
	lp.LastRunning = true
	lp.LastMode = st.Mode
	lp.LastSystemProxy = st.SystemProxyEnabled
	_, _ = s.persistLocalProxy(lp)

	enriched := s.enrichStatus(ctx, st)
	if s.deps.Logs != nil {
		s.deps.Logs.Publish(CategorySystem, "info", "proxy.start", fmt.Sprintf("Started local proxy sidecar on %s (mode=%s, antiLoopHosts=%d)", enriched.MixedListen, enriched.Mode, enriched.AntiLoopHostCount), map[string]any{
			"mode":              enriched.Mode,
			"mixedListen":       enriched.MixedListen,
			"antiLoopHostCount": enriched.AntiLoopHostCount,
		})
	}
	return enriched, nil
}

// Stop stops the Sidecar, restores System Proxy, and marks lastRunning=false.
func (s *ProxyService) Stop() (ProxyRuntimeStatusDTO, error) {
	if s == nil || s.deps == nil || s.deps.Proxy == nil {
		return ProxyRuntimeStatusDTO{}, errors.New("proxy runtime unavailable")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	st, err := s.deps.Proxy.Stop(ctx)
	lp := s.localProxySettings()
	lp.LastRunning = false
	lp.LastSystemProxy = false
	_, _ = s.persistLocalProxy(lp)

	enriched := s.enrichStatus(ctx, st)
	if s.deps.Logs != nil {
		s.deps.Logs.Publish(CategorySystem, "info", "proxy.stop", "Stopped local proxy sidecar and restored system proxy", nil)
	}
	return enriched, s.deps.scrubErr(err)
}

// Reload recompiles the active profile with fresh Anti-Loop rules and restarts the Sidecar.
func (s *ProxyService) Reload() (ProxyRuntimeStatusDTO, error) {
	if s == nil || s.deps == nil || s.deps.Proxy == nil {
		return ProxyRuntimeStatusDTO{}, errors.New("proxy runtime unavailable")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	cur := s.deps.Proxy.Status()
	sysProxy := cur.SystemProxyEnabled
	opts, lp, err := s.buildStartOptions(ctx, ProxyStartRequest{
		Mode:        cur.Mode,
		SystemProxy: &sysProxy,
	})
	if err != nil {
		return s.enrichStatus(ctx, cur), s.deps.scrubErr(err)
	}

	st, err := s.deps.Proxy.Reload(ctx, opts)
	if err != nil {
		return s.enrichStatus(ctx, st), s.deps.scrubErr(err)
	}

	lp.ActiveSourceKind = opts.SourceKind
	lp.ActiveProfileID = opts.ProfileID
	lp.LastRunning = st.Running
	lp.LastMode = st.Mode
	lp.LastSystemProxy = st.SystemProxyEnabled
	_, _ = s.persistLocalProxy(lp)

	return s.enrichStatus(ctx, st), nil
}

// SetMode switches routing mode ("rule" | "global" | "direct").
func (s *ProxyService) SetMode(mode string) (ProxyRuntimeStatusDTO, error) {
	if s == nil || s.deps == nil || s.deps.Proxy == nil {
		return ProxyRuntimeStatusDTO{}, errors.New("proxy runtime unavailable")
	}
	norm, err := proxy.NormalizeMode(mode)
	if err != nil {
		return s.enrichStatus(context.Background(), s.deps.Proxy.Status()), s.deps.scrubErr(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	if s.deps.Proxy.Status().Running {
		if err := s.deps.Proxy.SetMode(ctx, norm); err != nil {
			return s.enrichStatus(ctx, s.deps.Proxy.Status()), s.deps.scrubErr(err)
		}
	}

	lp := s.localProxySettings()
	lp.LastMode = norm
	_, _ = s.persistLocalProxy(lp)

	enriched := s.enrichStatus(ctx, s.deps.Proxy.Status())
	if !enriched.Running {
		s.deps.Emit(proxy.EventProxyStatus, enriched)
	}
	return enriched, nil
}

// SetSystemProxy toggles OS system proxy pointing to the active Sidecar inbound.
func (s *ProxyService) SetSystemProxy(enabled bool) (ProxyRuntimeStatusDTO, error) {
	if s == nil || s.deps == nil || s.deps.Proxy == nil {
		return ProxyRuntimeStatusDTO{}, errors.New("proxy runtime unavailable")
	}
	lp := s.localProxySettings()
	if err := s.deps.Proxy.SetSystemProxy(enabled, lp.BypassList); err != nil {
		return s.enrichStatus(context.Background(), s.deps.Proxy.Status()), s.deps.scrubErr(err)
	}
	lp.LastSystemProxy = enabled
	_, _ = s.persistLocalProxy(lp)
	return s.enrichStatus(context.Background(), s.deps.Proxy.Status()), nil
}

// SelectProfile persists the chosen configuration source/profile and hot-reloads if running.
func (s *ProxyService) SelectProfile(sourceKind, profileID string) (ProxyRuntimeStatusDTO, error) {
	if s == nil || s.deps == nil || s.deps.Proxy == nil {
		return ProxyRuntimeStatusDTO{}, errors.New("proxy runtime unavailable")
	}
	kind := strings.ToLower(strings.TrimSpace(sourceKind))
	if kind != proxy.SourceSubscriptionProfile && kind != proxy.SourceExternalFile {
		return s.enrichStatus(context.Background(), s.deps.Proxy.Status()), fmt.Errorf("%w: unsupported sourceKind %q", ErrInvalidInput, sourceKind)
	}
	pid := strings.TrimSpace(profileID)

	lp := s.localProxySettings()
	lp.ActiveSourceKind = kind
	lp.ActiveProfileID = pid
	if _, err := s.persistLocalProxy(lp); err != nil {
		return s.enrichStatus(context.Background(), s.deps.Proxy.Status()), s.deps.scrubErr(err)
	}

	if s.deps.Proxy.Status().Running {
		return s.Reload()
	}
	enriched := s.enrichStatus(context.Background(), s.deps.Proxy.Status())
	s.deps.Emit(proxy.EventProxyStatus, enriched)
	return enriched, nil
}

// GetGroups returns outbound proxy groups enriched with self-hosted VPS probe & quota metadata.
func (s *ProxyService) GetGroups() ([]proxy.ProxyGroupDTO, error) {
	if s == nil || s.deps == nil || s.deps.Proxy == nil {
		return []proxy.ProxyGroupDTO{}, errors.New("proxy runtime unavailable")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	groups, err := s.deps.Proxy.GetGroups(ctx)
	if errors.Is(err, proxy.ErrNotRunning) {
		return []proxy.ProxyGroupDTO{}, nil
	}
	if err != nil {
		return nil, s.deps.scrubErr(err)
	}
	if groups == nil {
		groups = []proxy.ProxyGroupDTO{}
	}
	return groups, nil
}

// SelectGroupNode switches the selected outbound node inside a selector group and returns refreshed groups.
func (s *ProxyService) SelectGroupNode(group, node string) ([]proxy.ProxyGroupDTO, error) {
	if s == nil || s.deps == nil || s.deps.Proxy == nil {
		return nil, errors.New("proxy runtime unavailable")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := s.deps.Proxy.SelectOutbound(ctx, strings.TrimSpace(group), strings.TrimSpace(node)); err != nil {
		return nil, s.deps.scrubErr(err)
	}
	return s.GetGroups()
}

// TestNodeDelay tests RTT for a single node through Clash API.
func (s *ProxyService) TestNodeDelay(node, testURL string, timeoutMs int) (int, error) {
	if s == nil || s.deps == nil || s.deps.Proxy == nil {
		return 0, errors.New("proxy runtime unavailable")
	}
	if timeoutMs <= 0 {
		timeoutMs = 5000
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Duration(timeoutMs+3000)*time.Millisecond)
	defer cancel()
	delay, err := s.deps.Proxy.TestNodeDelay(ctx, strings.TrimSpace(node), strings.TrimSpace(testURL), timeoutMs)
	return delay, s.deps.scrubErr(err)
}

// TestGroupDelay tests RTT for all members of a proxy group through Clash API.
func (s *ProxyService) TestGroupDelay(group, testURL string, timeoutMs int) (map[string]int, error) {
	if s == nil || s.deps == nil || s.deps.Proxy == nil {
		return nil, errors.New("proxy runtime unavailable")
	}
	if timeoutMs <= 0 {
		timeoutMs = 5000
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Duration(timeoutMs+10000)*time.Millisecond)
	defer cancel()
	res, err := s.deps.Proxy.TestGroupDelay(ctx, strings.TrimSpace(group), strings.TrimSpace(testURL), timeoutMs)
	if err != nil {
		return nil, s.deps.scrubErr(err)
	}
	if res == nil {
		res = map[string]int{}
	}
	return res, nil
}

// GetConnections returns active and recently closed proxied connections.
func (s *ProxyService) GetConnections() (proxy.ConnectionsSnapshotDTO, error) {
	empty := proxy.ConnectionsSnapshotDTO{
		Active: []proxy.ProxyConnectionDTO{},
		Closed: []proxy.ProxyConnectionDTO{},
	}
	if s == nil || s.deps == nil || s.deps.Proxy == nil {
		return empty, errors.New("proxy runtime unavailable")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	snap, err := s.deps.Proxy.GetConnections(ctx)
	if errors.Is(err, proxy.ErrNotRunning) {
		return empty, nil
	}
	if err != nil {
		return empty, s.deps.scrubErr(err)
	}
	if snap.Active == nil {
		snap.Active = []proxy.ProxyConnectionDTO{}
	}
	if snap.Closed == nil {
		snap.Closed = []proxy.ProxyConnectionDTO{}
	}
	return snap, nil
}

// CloseConnection closes a single active connection by ID.
func (s *ProxyService) CloseConnection(id string) error {
	if s == nil || s.deps == nil || s.deps.Proxy == nil {
		return errors.New("proxy runtime unavailable")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	return s.deps.scrubErr(s.deps.Proxy.CloseConnection(ctx, strings.TrimSpace(id)))
}

// CloseAllConnections closes all active connections.
func (s *ProxyService) CloseAllConnections() error {
	if s == nil || s.deps == nil || s.deps.Proxy == nil {
		return errors.New("proxy runtime unavailable")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	return s.deps.scrubErr(s.deps.Proxy.CloseAllConnections(ctx))
}

// GetRules returns active routing rules with RouteHelm Anti-Loop rules annotated.
func (s *ProxyService) GetRules() ([]proxy.ProxyRuleDTO, error) {
	if s == nil || s.deps == nil || s.deps.Proxy == nil {
		return []proxy.ProxyRuleDTO{}, errors.New("proxy runtime unavailable")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	rules, err := s.deps.Proxy.GetRules(ctx)
	if errors.Is(err, proxy.ErrNotRunning) {
		return []proxy.ProxyRuleDTO{}, nil
	}
	if err != nil {
		return nil, s.deps.scrubErr(err)
	}
	if rules == nil {
		rules = []proxy.ProxyRuleDTO{}
	}
	return rules, nil
}

func proxyLogSeverity(level string) int {
	switch strings.ToLower(strings.TrimSpace(level)) {
	case "debug", "trace":
		return 10
	case "info", "":
		return 20
	case "warn", "warning":
		return 30
	case "error", "fatal", "panic":
		return 40
	default:
		return 20
	}
}

// GetLogs returns scrubbed Sidecar/Clash logs filtered by minimum severity level.
func (s *ProxyService) GetLogs(level string) ([]proxy.ProxyLogEntry, error) {
	if s == nil || s.deps == nil || s.deps.Proxy == nil {
		return []proxy.ProxyLogEntry{}, errors.New("proxy runtime unavailable")
	}
	all := s.deps.Proxy.GetLogs(0)
	if len(all) == 0 {
		return []proxy.ProxyLogEntry{}, nil
	}
	lv := strings.ToLower(strings.TrimSpace(level))
	if lv == "" || lv == "all" || lv == "debug" {
		return all, nil
	}
	minSev := proxyLogSeverity(lv)
	out := make([]proxy.ProxyLogEntry, 0, len(all))
	for _, entry := range all {
		if proxyLogSeverity(entry.Level) >= minSev {
			out = append(out, entry)
		}
	}
	return out, nil
}

// ClearLogs clears the Sidecar log ring buffer.
func (s *ProxyService) ClearLogs() error {
	if s == nil || s.deps == nil || s.deps.Proxy == nil {
		return errors.New("proxy runtime unavailable")
	}
	s.deps.Proxy.ClearLogs()
	return nil
}

// RunConnectivityChecks dials connectivity targets through the local proxy inbound.
func (s *ProxyService) RunConnectivityChecks(targets []proxy.ConnectivityTarget) ([]proxy.ConnectivityCheckResult, error) {
	if s == nil || s.deps == nil || s.deps.Proxy == nil {
		return []proxy.ConnectivityCheckResult{}, errors.New("proxy runtime unavailable")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	res := s.deps.Proxy.RunConnectivityChecks(ctx, targets)
	if res == nil {
		res = []proxy.ConnectivityCheckResult{}
	}
	return res, nil
}

// ListExternalProfiles returns registered external sing-box .json/.jsonc profiles.
func (s *ProxyService) ListExternalProfiles() ([]proxy.ExternalProxyProfile, error) {
	if s == nil || s.deps == nil || s.deps.Proxy == nil {
		return []proxy.ExternalProxyProfile{}, errors.New("proxy runtime unavailable")
	}
	list, err := s.deps.Proxy.ListExternalProfiles()
	if err != nil {
		return nil, s.deps.scrubErr(err)
	}
	if list == nil {
		list = []proxy.ExternalProxyProfile{}
	}
	return list, nil
}

// ImportExternalProfile validates and registers an external local sing-box .json/.jsonc file.
func (s *ProxyService) ImportExternalProfile(req ProxyImportExternalRequest) (proxy.ExternalProxyProfile, error) {
	if s == nil || s.deps == nil || s.deps.Proxy == nil {
		return proxy.ExternalProxyProfile{}, errors.New("proxy runtime unavailable")
	}
	prof, err := s.deps.Proxy.RegisterExternalProfile(req.Name, req.Path)
	return prof, s.deps.scrubErr(err)
}

// DeleteExternalProfile removes a registered external profile from the index.
func (s *ProxyService) DeleteExternalProfile(id string) error {
	if s == nil || s.deps == nil || s.deps.Proxy == nil {
		return errors.New("proxy runtime unavailable")
	}
	cleanID := strings.TrimSpace(id)
	if err := s.deps.Proxy.DeleteExternalProfile(cleanID); err != nil {
		return s.deps.scrubErr(err)
	}
	lp := s.localProxySettings()
	if lp.ActiveSourceKind == proxy.SourceExternalFile && lp.ActiveProfileID == cleanID {
		lp.ActiveProfileID = ""
		_, _ = s.persistLocalProxy(lp)
	}
	return nil
}

// GetSettings returns the current LocalProxySettings from settings.json.
func (s *ProxyService) GetSettings() (config.LocalProxySettings, error) {
	if s == nil || s.deps == nil || s.deps.Config == nil {
		return config.DefaultLocalProxySettings(), errors.New("config manager unavailable")
	}
	return s.deps.Config.Get().LocalProxy, nil
}

// SaveSettings persists LocalProxySettings, updates system proxy bypass if enabled,
// and reloads the Sidecar if inbound or binary settings changed while running.
func (s *ProxyService) SaveSettings(in config.LocalProxySettings) (config.LocalProxySettings, error) {
	if s == nil || s.deps == nil || s.deps.Config == nil {
		return config.DefaultLocalProxySettings(), errors.New("config manager unavailable")
	}
	prev := s.deps.Config.Get().LocalProxy

	// Preserve runtime state flags not exposed in the LocalProxySettings UI form.
	in.LastRunning = prev.LastRunning
	in.LastSystemProxy = prev.LastSystemProxy
	if strings.TrimSpace(in.LastMode) == "" {
		in.LastMode = prev.LastMode
	}
	if strings.TrimSpace(in.TunMode) == "" {
		in.TunMode = prev.TunMode
	}
	if strings.TrimSpace(in.ActiveSourceKind) == "" {
		in.ActiveSourceKind = prev.ActiveSourceKind
	}

	saved, err := s.persistLocalProxy(in)
	if err != nil {
		return prev, s.deps.scrubErr(err)
	}

	if s.deps.Proxy != nil {
		st := s.deps.Proxy.Status()
		inboundChanged := prev.MixedHost != saved.MixedHost ||
			prev.MixedPort != saved.MixedPort ||
			prev.AllowLAN != saved.AllowLAN ||
			prev.CustomBinPath != saved.CustomBinPath ||
			prev.ActiveSourceKind != saved.ActiveSourceKind ||
			prev.ActiveProfileID != saved.ActiveProfileID

		if st.Running {
			if inboundChanged {
				if _, rerr := s.Reload(); rerr != nil {
					return saved, s.deps.scrubErr(rerr)
				}
			} else if prev.BypassList != saved.BypassList && st.SystemProxyEnabled {
				if serr := s.deps.Proxy.SetSystemProxy(true, saved.BypassList); serr != nil {
					return saved, s.deps.scrubErr(serr)
				}
			}
		} else {
			s.deps.Emit(proxy.EventProxyStatus, s.enrichStatus(context.Background(), st))
		}
	}
	return saved, nil
}

// DownloadKernel downloads and SHA-256 verifies the official sing-box binary with cancelable progress events.
func (s *ProxyService) DownloadKernel(version, mirrorURL string) (ProxyRuntimeStatusDTO, error) {
	if s == nil || s.deps == nil || s.deps.Proxy == nil {
		return ProxyRuntimeStatusDTO{}, errors.New("proxy runtime unavailable")
	}
	ver := strings.TrimSpace(version)
	mirror := strings.TrimSpace(mirrorURL)
	if mirror == "" {
		mirror = strings.TrimSpace(s.localProxySettings().MirrorURL)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	s.dlMu.Lock()
	if s.dlCancel != nil {
		s.dlCancel()
	}
	s.dlSeq++
	mySeq := s.dlSeq
	s.dlCancel = cancel
	s.dlMu.Unlock()
	defer func() {
		cancel()
		s.dlMu.Lock()
		if s.dlSeq == mySeq {
			s.dlCancel = nil
		}
		s.dlMu.Unlock()
	}()

	emitProgress := func(p KernelDownloadProgressDTO) {
		if s.deps != nil {
			s.deps.Emit(EventProxyKernelProgress, p)
		}
	}

	emitProgress(KernelDownloadProgressDTO{
		Active:  true,
		Percent: 0,
		Stage:   "downloading",
		Version: ver,
	})

	// If Sidecar is currently running using the managed binary path, stop before replacing on Windows.
	wasRunning := false
	wasSysProxy := false
	curSt := s.deps.Proxy.Status()
	managedPath := probe.ManagedSingBoxPath(s.effectiveDataDir())
	if curSt.Running && strings.EqualFold(filepath.Clean(curSt.KernelPath), filepath.Clean(managedPath)) {
		wasRunning = true
		wasSysProxy = curSt.SystemProxyEnabled
		_, _ = s.deps.Proxy.Stop(context.Background())
	}

	var lastEmit time.Time
	info, err := probe.DownloadManagedSingBoxWithOptions(ctx, probe.DownloadManagedSingBoxOptions{
		DataDir:   s.effectiveDataDir(),
		Version:   ver,
		MirrorURL: mirror,
		ProgressFn: func(downloaded, total int64) {
			now := time.Now()
			pct := 0
			if total > 0 {
				pct = int((downloaded * 100) / total)
				if pct > 99 {
					pct = 99
				}
			}
			if !lastEmit.IsZero() && now.Sub(lastEmit) < 120*time.Millisecond && downloaded != total {
				return
			}
			lastEmit = now
			emitProgress(KernelDownloadProgressDTO{
				Active:          true,
				DownloadedBytes: downloaded,
				TotalBytes:      total,
				Percent:         pct,
				Stage:           "downloading",
				Version:         ver,
			})
		},
	})
	if err != nil {
		stage := "error"
		if errors.Is(err, context.Canceled) {
			stage = "cancelled"
		}
		scrubbedErr := s.deps.scrubErr(err)
		emitProgress(KernelDownloadProgressDTO{
			Active:  false,
			Stage:   stage,
			Version: ver,
			Error:   scrubbedErr.Error(),
		})
		if wasRunning {
			_, _ = s.Start(ProxyStartRequest{SystemProxy: &wasSysProxy})
		}
		return s.enrichStatus(context.Background(), s.deps.Proxy.Status()), scrubbedErr
	}

	emitProgress(KernelDownloadProgressDTO{
		Active:  false,
		Percent: 100,
		Stage:   "done",
		Version: info.Version,
	})
	if s.deps.Logs != nil {
		s.deps.Logs.Publish(CategorySystem, "info", "proxy.kernel", fmt.Sprintf("Installed managed sing-box kernel v%s (%s)", info.Version, info.Path), map[string]any{
			"version": info.Version,
			"path":    info.Path,
			"sha256":  info.SHA256,
		})
	}

	if wasRunning {
		return s.Start(ProxyStartRequest{SystemProxy: &wasSysProxy})
	}
	enriched := s.enrichStatus(context.Background(), s.deps.Proxy.Status())
	s.deps.Emit(proxy.EventProxyStatus, enriched)
	return enriched, nil
}

// CancelKernelDownload cancels any in-flight managed sing-box download.
func (s *ProxyService) CancelKernelDownload() error {
	if s == nil {
		return nil
	}
	s.dlMu.Lock()
	cancel := s.dlCancel
	s.dlMu.Unlock()
	if cancel != nil {
		cancel()
	}
	return nil
}

// ImportLocalKernel verifies and imports a local sing-box binary into the managed bin directory.
func (s *ProxyService) ImportLocalKernel(srcPath string) (ProxyRuntimeStatusDTO, error) {
	if s == nil || s.deps == nil || s.deps.Proxy == nil {
		return ProxyRuntimeStatusDTO{}, errors.New("proxy runtime unavailable")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	curSt := s.deps.Proxy.Status()
	wasRunning := curSt.Running
	wasSysProxy := curSt.SystemProxyEnabled
	if wasRunning {
		_, _ = s.deps.Proxy.Stop(context.Background())
	}

	info, err := probe.ImportLocalSingBoxBinary(ctx, s.effectiveDataDir(), strings.TrimSpace(srcPath))
	if err != nil {
		if wasRunning {
			_, _ = s.Start(ProxyStartRequest{SystemProxy: &wasSysProxy})
		}
		return s.enrichStatus(ctx, s.deps.Proxy.Status()), s.deps.scrubErr(err)
	}

	if s.deps.Logs != nil {
		s.deps.Logs.Publish(CategorySystem, "info", "proxy.kernel", fmt.Sprintf("Imported local sing-box kernel v%s", info.Version), map[string]any{
			"version": info.Version,
			"path":    info.Path,
			"sha256":  info.SHA256,
		})
	}

	if wasRunning {
		return s.Start(ProxyStartRequest{SystemProxy: &wasSysProxy})
	}
	enriched := s.enrichStatus(ctx, s.deps.Proxy.Status())
	s.deps.Emit(proxy.EventProxyStatus, enriched)
	return enriched, nil
}

// ClearKernelCache removes sing-box cache.db and cached .srs rule-sets while keeping crash backups.
func (s *ProxyService) ClearKernelCache() error {
	if s == nil || s.deps == nil {
		return errors.New("proxy service unavailable")
	}
	cacheDir := strings.TrimSpace(s.deps.Paths.CacheDir)
	if cacheDir == "" {
		cacheDir = filepath.Join(s.deps.Paths.HomeDir, "cache")
	}
	return s.deps.scrubErr(probe.ClearSingBoxCache(cacheDir))
}

// PickLocalFile opens the desktop file picker (or returns "" in headless HTTP mode).
func (s *ProxyService) PickLocalFile(_ string) (string, error) {
	if s == nil || s.deps == nil {
		return "", nil
	}
	p, err := s.deps.PickLocalPath("file")
	return p, s.deps.scrubErr(err)
}

// ScheduleAntiLoopReload debounces Sidecar reloads when VPS hosts or Probe Hub domains change.
func (s *ProxyService) ScheduleAntiLoopReload() {
	if s == nil || s.deps == nil || s.deps.Proxy == nil {
		return
	}
	if !s.deps.Proxy.Status().Running {
		return
	}

	s.reloadMu.Lock()
	defer s.reloadMu.Unlock()
	if s.reloadTimer != nil {
		s.reloadTimer.Stop()
	}
	s.reloadGen++
	gen := s.reloadGen
	s.reloadTimer = time.AfterFunc(antiLoopReloadDebounce, func() {
		s.reloadMu.Lock()
		if s.reloadGen != gen {
			s.reloadMu.Unlock()
			return
		}
		s.reloadTimer = nil
		s.reloadMu.Unlock()

		if s.deps == nil || s.deps.Proxy == nil || !s.deps.Proxy.Status().Running {
			return
		}
		if s.deps.bgCtx != nil && s.deps.bgCtx.Err() != nil {
			return
		}
		if _, err := s.Reload(); err != nil && s.deps.Logs != nil {
			s.deps.Logs.Publish(CategorySystem, "warn", "proxy.antiloop", "Debounced Anti-Loop reload failed: "+s.deps.scrubErr(err).Error(), nil)
		}
	})
}

func (s *ProxyService) cancelBackgroundTimers() {
	if s == nil {
		return
	}
	_ = s.CancelKernelDownload()
	s.reloadMu.Lock()
	if s.reloadTimer != nil {
		s.reloadTimer.Stop()
		s.reloadTimer = nil
	}
	s.reloadGen++
	s.reloadMu.Unlock()
}

// startAutoRestoreIfConfigured restores the Sidecar asynchronously on app startup
// when both localProxy.autoRestore and localProxy.lastRunning are true.
func (s *ProxyService) startAutoRestoreIfConfigured() {
	if s == nil || s.deps == nil || s.deps.Config == nil || s.deps.Proxy == nil {
		return
	}
	lp := s.deps.Config.Get().LocalProxy
	if !lp.AutoRestore || !lp.LastRunning {
		return
	}
	s.deps.goBackground(func(bgCtx context.Context) {
		if bgCtx.Err() != nil {
			return
		}
		sysProxy := lp.LastSystemProxy
		if _, err := s.Start(ProxyStartRequest{
			SourceKind:  lp.ActiveSourceKind,
			ProfileID:   lp.ActiveProfileID,
			Mode:        lp.LastMode,
			SystemProxy: &sysProxy,
		}); err != nil && s.deps.Logs != nil {
			s.deps.Logs.Publish(CategorySystem, "warn", "proxy.autorestore", "Auto-restore local proxy skipped: "+s.deps.scrubErr(err).Error(), nil)
		}
	})
}
