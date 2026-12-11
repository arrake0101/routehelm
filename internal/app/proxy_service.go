package app

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"net"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"routehelm/internal/config"
	"routehelm/internal/probe"
	"routehelm/internal/proxy"
	"routehelm/internal/proxyservice"
	"routehelm/internal/store"
	"routehelm/internal/subscription"
	"routehelm/internal/vault"

	"github.com/google/uuid"
)

const (
	EventProxyKernelProgress = "proxy:kernel_progress"

	antiLoopReloadDebounce = 1500 * time.Millisecond
	antiLoopCacheTTL       = 2 * time.Second
	coreServiceStatusTTL   = 3 * time.Second
	proxyStartRPCTimeout   = 35 * time.Second
	remoteProfileTimeout   = 35 * time.Second
)

var remoteProfileAutoUpdateTick = 1 * time.Minute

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
	TunEnabled  *bool  `json:"tunEnabled,omitempty"`
}

// ProxyImportExternalRequest matches ProxyImportExternalInput in proxy-types.ts.
type ProxyImportExternalRequest struct {
	Name string `json:"name,omitempty"`
	Path string `json:"path"`
}

// CreateManagedProfileRequest matches CreateManagedProfileInput in proxy-types.ts.
type CreateManagedProfileRequest struct {
	Name                      string `json:"name,omitempty"`
	Type                      string `json:"type"` // "local" | "remote"
	Content                   string `json:"content,omitempty"`
	SourcePath                string `json:"sourcePath,omitempty"`
	RemoteURL                 string `json:"remoteUrl,omitempty"`
	AutoUpdate                bool   `json:"autoUpdate"`
	AutoUpdateIntervalMinutes int    `json:"autoUpdateIntervalMinutes,omitempty"`
}

// UpdateManagedProfileRequest matches UpdateManagedProfileInput in proxy-types.ts.
type UpdateManagedProfileRequest struct {
	ID                        string  `json:"id"`
	Name                      string  `json:"name"`
	RemoteURL                 string  `json:"remoteUrl,omitempty"`
	AutoUpdate                bool    `json:"autoUpdate"`
	AutoUpdateIntervalMinutes int     `json:"autoUpdateIntervalMinutes,omitempty"`
	Content                   *string `json:"content,omitempty"`
}

// ProxyService exposes the Local Proxy Client & Managed sing-box Kernel module
// over both Wails v3 bindings and headless HTTP JSON-RPC.
type ProxyService struct {
	deps *Deps

	lpMu     sync.Mutex
	kernelMu sync.Mutex

	dlMu     sync.Mutex
	dlCancel context.CancelFunc
	dlDone   chan struct{}
	dlSeq    uint64

	reloadMu    sync.Mutex
	reloadTimer *time.Timer
	reloadGen   uint64

	autoRestoreMu        sync.Mutex
	autoRestoreCancel    context.CancelFunc
	autoRestoreCancelled bool

	customModeMu sync.Mutex
	customMode   string

	autoUpdateMu       sync.Mutex
	remoteLastAttempts map[string]time.Time

	antiLoopMu          sync.Mutex
	appliedCIDRs        []string
	appliedDomains      []string
	hasAppliedAntiLoop  bool
	cachedAntiLoop      antiLoopSnapshot
	cachedAntiLoopAt    time.Time
	cachedAntiLoopValid bool

	svcStatusMu          sync.Mutex
	cachedSvcStatus      proxyservice.ServiceStatus
	cachedSvcStatusAt    time.Time
	cachedSvcStatusValid bool
	onSvcStatusChange    func()
}

func NewProxyService(deps *Deps) *ProxyService {
	return &ProxyService{
		deps:               deps,
		remoteLastAttempts: make(map[string]time.Time),
	}
}

func (s *ProxyService) invalidateAntiLoopCache() {
	if s == nil {
		return
	}
	s.antiLoopMu.Lock()
	s.cachedAntiLoopValid = false
	s.antiLoopMu.Unlock()
}

func (s *ProxyService) recordAppliedAntiLoop(snap antiLoopSnapshot) {
	if s == nil {
		return
	}
	s.antiLoopMu.Lock()
	s.appliedCIDRs = append([]string(nil), snap.CIDRs...)
	s.appliedDomains = append([]string(nil), snap.Domains...)
	s.hasAppliedAntiLoop = true
	s.cachedAntiLoop = snap
	s.cachedAntiLoopAt = time.Now()
	s.cachedAntiLoopValid = true
	s.antiLoopMu.Unlock()
}

func (s *ProxyService) antiLoopTargetsChanged(snap antiLoopSnapshot) bool {
	if s == nil {
		return true
	}
	s.antiLoopMu.Lock()
	defer s.antiLoopMu.Unlock()
	if !s.hasAppliedAntiLoop {
		return true
	}
	return !slices.Equal(s.appliedCIDRs, snap.CIDRs) || !slices.Equal(s.appliedDomains, snap.Domains)
}

func (s *ProxyService) getCachedAntiLoopSummary(ctx context.Context) antiLoopSnapshot {
	if s == nil || s.deps == nil {
		return antiLoopSnapshot{}
	}
	s.antiLoopMu.Lock()
	if s.cachedAntiLoopValid && time.Since(s.cachedAntiLoopAt) < antiLoopCacheTTL {
		snap := s.cachedAntiLoop
		s.antiLoopMu.Unlock()
		return snap
	}
	s.antiLoopMu.Unlock()

	snap := collectAntiLoopTargets(ctx, s.deps)
	s.antiLoopMu.Lock()
	s.cachedAntiLoop = snap
	s.cachedAntiLoopAt = time.Now()
	s.cachedAntiLoopValid = true
	s.antiLoopMu.Unlock()
	return snap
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
		DataDir:           dataDir,
		CacheDir:          cacheDir,
		CoreServiceClient: d.CoreService,
		EnsureWintunFunc:  probe.EnsureWintunDLL,
		FastResolveKernelFunc: func(customPath string) proxy.KernelInfo {
			cp := strings.TrimSpace(customPath)
			if cp == "" && d.Config != nil {
				cp = strings.TrimSpace(d.Config.Get().LocalProxy.CustomBinPath)
			}
			info := probe.ManagedSingBoxFastStatusWithCustom(dataDir, cp)
			return proxy.KernelInfo{
				Installed: info.Installed,
				Path:      info.Path,
				Source:    info.Source,
				Version:   info.Version,
			}
		},
		ResolveKernelFunc: func(customPath string) proxy.KernelInfo {
			cp := strings.TrimSpace(customPath)
			if cp == "" && d.Config != nil {
				cp = strings.TrimSpace(d.Config.Get().LocalProxy.CustomBinPath)
			}
			info := probe.ManagedSingBoxVersionStatusWithCustom(dataDir, cp)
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
			mirrorURL := ""
			if d.Config != nil {
				lp := d.Config.Get().LocalProxy
				customBin = strings.TrimSpace(lp.CustomBinPath)
				mirrorURL = strings.TrimSpace(lp.MirrorURL)
			}
			cacheFilePath := strings.TrimSpace(req.CacheFilePath)
			if cacheFilePath == "" && cacheDir != "" {
				cacheFilePath = filepath.Join(cacheDir, "singbox", "cache.db")
			}

			snapshotPath := ""
			profileNameOverride := ""
			if strings.EqualFold(strings.TrimSpace(req.SourceKind), proxy.SourceSubscriptionProfile) && strings.TrimSpace(req.ProfileID) != "" && d.Proxy != nil {
				if meta, found, merr := d.Proxy.GetBuiltinProfileMeta(req.ProfileID); merr == nil && found && strings.TrimSpace(meta.SnapshotPath) != "" {
					if st, serr := os.Stat(meta.SnapshotPath); serr == nil && !st.IsDir() && st.Size() > 0 {
						snapshotPath = meta.SnapshotPath
					}
				}
				if snapshotPath == "" {
					snapArt, serr := d.Subscription.CompileBuiltinProfileSnapshot(ctx, req.ProfileID, customBin)
					if serr != nil {
						return proxy.CompileResult{}, serr
					}
					profileNameOverride = snapArt.ProfileName
					writtenMeta, werr := d.Proxy.WriteBuiltinProfileSnapshot(req.ProfileID, snapArt.ConfigJSON, snapArt.PublishVersion)
					clear(snapArt.ConfigJSON)
					for i := range snapArt.ExtraSecrets {
						snapArt.ExtraSecrets[i] = ""
					}
					if werr != nil {
						return proxy.CompileResult{}, werr
					}
					snapshotPath = writtenMeta.SnapshotPath
				}
			}

			ruleSetCacheDir := strings.TrimSpace(req.RuleSetCacheDir)
			if ruleSetCacheDir == "" {
				ruleSetCacheDir = cacheDir
			}

			compiled, err := d.Subscription.CompileForSidecar(ctx, subscription.SidecarCompileOptions{
				SourceKind:          req.SourceKind,
				ProfileID:           req.ProfileID,
				ExternalFilePath:    req.ExternalFilePath,
				SnapshotFilePath:    snapshotPath,
				ProfileNameOverride: profileNameOverride,
				MixedListenHost:     req.MixedListenHost,
				MixedPort:           req.MixedPort,
				AllowLAN:            req.AllowLAN,
				ClashAPIAddr:        req.ClashAPIAddr,
				ClashAPISecret:      req.ClashAPISecret,
				DefaultMode:         req.DefaultMode,
				CacheFilePath:       cacheFilePath,
				RuleSetCacheDir:     ruleSetCacheDir,
				MirrorURL:           mirrorURL,
				DirectBypassIPs:     anti.RawIPs,
				DirectBypassDomains: anti.RawDomains,
				CustomSingBoxPath:   customBin,
				TunEnabled:          req.TunEnabled,
				TunStack:            req.TunStack,
				TunMTU:              req.TunMTU,
				TunStrictRoute:      req.TunStrictRoute,
				TunAutoRoute:        req.TunAutoRoute,
				TunInterfaceName:    req.TunInterfaceName,
				TunAddress:          req.TunAddress,
				TunEnableIPv6:       req.TunEnableIPv6,
				TunExcludeProcesses: req.TunExcludeProcesses,
			})
			if err != nil {
				return proxy.CompileResult{}, err
			}
			if d.ProxySvc != nil {
				d.ProxySvc.recordAppliedAntiLoop(anti)
			}
			return proxy.CompileResult{
				ConfigJSON:          compiled.ConfigJSON,
				ExtraSecrets:        compiled.ExtraSecrets,
				AntiLoopHostCount:   anti.HostCount,
				AntiLoopProbeDomain: anti.ProbeDomain,
				AntiLoopCIDRs:       anti.CIDRs,
				AntiLoopDomains:     anti.Domains,
				DirectTag:           compiled.DirectTag,
				ProfileName:         compiled.ProfileName,
				RemoteRuleSetURLs:   compiled.RemoteRuleSetURLs,
				TunInterface:        compiled.TunInterface,
				TunStack:            compiled.TunStack,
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

func (s *ProxyService) effectiveCacheDir() string {
	if s == nil || s.deps == nil {
		return ""
	}
	if c := strings.TrimSpace(s.deps.Paths.CacheDir); c != "" {
		return c
	}
	if h := strings.TrimSpace(s.deps.Paths.HomeDir); h != "" {
		return filepath.Join(h, "cache")
	}
	return ""
}

func (s *ProxyService) coreServiceClient() *proxyservice.Client {
	if s != nil && s.deps != nil && s.deps.CoreService != nil {
		return s.deps.CoreService
	}
	return proxyservice.NewClient(s.effectiveDataDir())
}

func (s *ProxyService) invalidateCoreServiceStatusCache() {
	if s == nil {
		return
	}
	s.svcStatusMu.Lock()
	s.cachedSvcStatusValid = false
	s.svcStatusMu.Unlock()
}

func (s *ProxyService) setOnCoreServiceStatusChange(fn func()) {
	if s == nil {
		return
	}
	s.svcStatusMu.Lock()
	s.onSvcStatusChange = fn
	s.svcStatusMu.Unlock()
}

func (s *ProxyService) peekCachedCoreServiceStatus() (proxyservice.ServiceStatus, bool) {
	if s == nil {
		return proxyservice.ServiceStatus{}, false
	}
	s.svcStatusMu.Lock()
	st := s.cachedSvcStatus
	valid := s.cachedSvcStatusValid
	s.svcStatusMu.Unlock()
	return st, valid
}

func (s *ProxyService) updateCachedCoreServiceStatus(st proxyservice.ServiceStatus) {
	if s == nil {
		return
	}
	s.svcStatusMu.Lock()
	prev := s.cachedSvcStatus
	wasValid := s.cachedSvcStatusValid
	s.cachedSvcStatus = st
	s.cachedSvcStatusAt = time.Now()
	s.cachedSvcStatusValid = true
	changed := (!wasValid && (st.Installed || st.Running)) ||
		(wasValid && (prev.Installed != st.Installed || prev.Running != st.Running))
	cb := s.onSvcStatusChange
	s.svcStatusMu.Unlock()
	if changed && cb != nil {
		cb()
	}
}

func (s *ProxyService) getCachedCoreServiceStatus(ctx context.Context) proxyservice.ServiceStatus {
	if s == nil {
		return proxyservice.ServiceStatus{}
	}
	s.svcStatusMu.Lock()
	if s.cachedSvcStatusValid && time.Since(s.cachedSvcStatusAt) < coreServiceStatusTTL {
		st := s.cachedSvcStatus
		s.svcStatusMu.Unlock()
		return st
	}
	s.svcStatusMu.Unlock()

	st := s.coreServiceClient().Status(ctx)
	s.updateCachedCoreServiceStatus(st)
	return st
}

func enforceLocalProxyMixedHost(mixedHost string, allowLAN bool) string {
	host := strings.TrimSpace(mixedHost)
	if !allowLAN {
		trimmed := strings.Trim(host, "[]")
		if addr, err := netip.ParseAddr(trimmed); err == nil {
			if addr.IsLoopback() {
				return addr.Unmap().String()
			}
			return proxy.DefaultMixedHost
		}
		if strings.EqualFold(trimmed, "localhost") {
			return "localhost"
		}
		return proxy.DefaultMixedHost
	}
	if host == "" || host == "127.0.0.1" {
		return "0.0.0.0"
	}
	return host
}

func (s *ProxyService) opContext(timeout time.Duration) (context.Context, context.CancelFunc) {
	base := context.Background()
	if s != nil && s.deps != nil && s.deps.bgCtx != nil {
		base = s.deps.bgCtx
	}
	return context.WithTimeout(base, timeout)
}

func (s *ProxyService) syncManagerKernelInfo(customBinPath string) {
	if s == nil || s.deps == nil || s.deps.Proxy == nil {
		return
	}
	cp := strings.TrimSpace(customBinPath)
	kInfo := probe.ManagedSingBoxVersionStatusWithCustom(s.effectiveDataDir(), cp)
	s.deps.Proxy.SetKernelInfo(proxy.KernelInfo{
		Installed: kInfo.Installed,
		Path:      kInfo.Path,
		Source:    kInfo.Source,
		Version:   kInfo.Version,
	}, cp)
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

	// Always populate Anti-Loop host count & Probe Hub domain using short-TTL cache (invalidated on host/probe mutations).
	if !base.Running || base.AntiLoopHostCount == 0 || base.AntiLoopProbeDomain == "" {
		anti := s.getCachedAntiLoopSummary(ctx)
		if !base.Running || base.AntiLoopHostCount == 0 {
			base.AntiLoopHostCount = anti.HostCount
		}
		if !base.Running || base.AntiLoopProbeDomain == "" {
			base.AntiLoopProbeDomain = anti.ProbeDomain
		}
	}

	if !base.Running {
		host := enforceLocalProxyMixedHost(lp.MixedHost, lp.AllowLAN)
		port := lp.MixedPort
		if port <= 0 {
			port = proxy.DefaultMixedPort
		}
		base.MixedListen = net.JoinHostPort(host, strconv.Itoa(port))
		base.MixedPort = port
		base.AllowLAN = lp.AllowLAN
		if cm := s.getCustomMode(); cm != "" {
			base.Mode = cm
		} else if lp.LastMode != "" {
			base.Mode = lp.LastMode
		}
		if lp.TunMode != "" {
			if strings.EqualFold(lp.TunMode, proxy.TunModeReserved) {
				base.TunMode = proxy.TunModeDisabled
			} else {
				base.TunMode = lp.TunMode
			}
		}
		base.TunEnabled = false
		base.TunStack = lp.TunStack
		base.TunInterface = lp.TunInterfaceName
		if lp.ActiveSourceKind != "" {
			base.ActiveSourceKind = lp.ActiveSourceKind
		}
		base.ActiveProfileID = lp.ActiveProfileID
		base.ActiveProfileName = s.resolveProfileDisplayName(ctx, lp.ActiveSourceKind, lp.ActiveProfileID)
	}

	base.CachedRuleSets = proxy.CountCachedRuleSets(s.effectiveCacheDir())
	svcSt := s.getCachedCoreServiceStatus(ctx)
	base.ServiceInstalled = svcSt.Installed
	base.ServiceRunning = svcSt.Running
	base.ServiceVersion = svcSt.Version

	// Enrich built-in SubscriptionProfile snapshot version & auto-update metadata (SFW-style decoupled status).
	effSourceKind := strings.ToLower(strings.TrimSpace(base.ActiveSourceKind))
	effProfileID := strings.TrimSpace(base.ActiveProfileID)
	if effSourceKind == proxy.SourceSubscriptionProfile && effProfileID != "" && s.deps != nil {
		if s.deps.Proxy != nil {
			if meta, found, merr := s.deps.Proxy.GetBuiltinProfileMeta(effProfileID); merr == nil && found {
				base.ActiveProfileVersion = meta.LoadedVersion
				base.ActiveProfileLastUpdated = meta.LastUpdated
				base.ActiveProfileAutoUpdate = meta.AutoUpdate
				base.ActiveProfileAutoUpdateInterval = proxy.NormalizeAutoUpdateIntervalMinutes(meta.AutoUpdateIntervalMinutes)
			} else {
				base.ActiveProfileAutoUpdateInterval = proxy.DefaultAutoUpdateIntervalMinutes
			}
		}
		if s.deps.Store != nil {
			if rec, gerr := s.deps.Store.GetSubscriptionProfile(ctx, effProfileID); gerr == nil {
				base.LatestPublishedVersion = rec.PublishVersion
				if base.ActiveProfileName == "" {
					base.ActiveProfileName = rec.Name
				}
			}
		}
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

func (s *ProxyService) patchLocalProxyLocked(mutate func(lp *config.LocalProxySettings)) (config.LocalProxySettings, uint64, error) {
	if s == nil || s.deps == nil || s.deps.Config == nil {
		lp := config.DefaultLocalProxySettings()
		if mutate != nil {
			mutate(&lp)
		}
		return lp, 0, nil
	}
	s.lpMu.Lock()
	defer s.lpMu.Unlock()

	lp := s.deps.Config.Get().LocalProxy
	if mutate != nil {
		mutate(&lp)
	}
	nextSettings, rev, err := s.deps.Config.UpdateLocalProxyWithRev(lp)
	if err != nil {
		return s.deps.Config.Get().LocalProxy, s.deps.Config.Revision(), err
	}
	s.deps.emitSettingsUpdated(rev, nextSettings)
	return nextSettings.LocalProxy, rev, nil
}

func (s *ProxyService) buildStartOptions(ctx context.Context, req ProxyStartRequest) (proxy.StartOptions, config.LocalProxySettings, error) {
	lp := s.localProxySettings()
	sourceKind, profileID, extPath, err := s.resolveStartTarget(ctx, req, lp)
	if err != nil {
		return proxy.StartOptions{}, lp, err
	}
	mode := strings.TrimSpace(req.Mode)
	if mode == "" {
		if sourceKind != proxy.SourceSubscriptionProfile {
			if cm := s.getCustomMode(); cm != "" {
				mode = cm
			}
		}
		if mode == "" {
			mode = strings.TrimSpace(lp.LastMode)
		}
	}
	if sourceKind == proxy.SourceSubscriptionProfile {
		if _, ok := isStandardConfigMode(mode); !ok {
			mode = persistableConfigMode(lp.LastMode, proxy.ModeRule)
		}
	}
	normMode, err := proxy.NormalizeMode(mode)
	if err != nil {
		return proxy.StartOptions{}, lp, err
	}
	enableSysProxy := lp.LastSystemProxy
	if req.SystemProxy != nil {
		enableSysProxy = *req.SystemProxy
	}
	mixedHost := enforceLocalProxyMixedHost(lp.MixedHost, lp.AllowLAN)
	mixedPort := lp.MixedPort
	if mixedPort <= 0 {
		mixedPort = proxy.DefaultMixedPort
	}
	tunEnabled := strings.EqualFold(strings.TrimSpace(lp.TunMode), proxy.TunModeEnabled)
	if req.TunEnabled != nil {
		tunEnabled = *req.TunEnabled
	}
	return proxy.StartOptions{
		SourceKind:          sourceKind,
		ProfileID:           profileID,
		ExternalFilePath:    extPath,
		MixedListenHost:     mixedHost,
		MixedPort:           mixedPort,
		AllowLAN:            lp.AllowLAN,
		Mode:                normMode,
		EnableSystemProxy:   enableSysProxy,
		SystemProxyBypass:   lp.BypassList,
		CustomBinPath:       lp.CustomBinPath,
		MirrorURL:           lp.MirrorURL,
		TunEnabled:          tunEnabled,
		TunStack:            lp.TunStack,
		TunMTU:              lp.TunMTU,
		TunStrictRoute:      lp.TunStrictRoute,
		TunAutoRoute:        lp.TunAutoRoute,
		TunInterfaceName:    lp.TunInterfaceName,
		TunAddress:          lp.TunAddress,
		TunEnableIPv6:       lp.TunEnableIPv6,
		TunServiceMode:      lp.TunServiceMode,
		TunExcludeProcesses: append([]string(nil), lp.TunExcludeProcesses...),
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
	st, _, err := s.startWithRev(req)
	return st, err
}

func (s *ProxyService) startWithRev(req ProxyStartRequest) (ProxyRuntimeStatusDTO, uint64, error) {
	s.cancelPendingAutoRestore()
	baseCtx := context.Background()
	if s != nil && s.deps != nil && s.deps.bgCtx != nil {
		baseCtx = s.deps.bgCtx
	}
	return s.startWithContext(baseCtx, req)
}

func (s *ProxyService) startWithContext(ctx context.Context, req ProxyStartRequest) (ProxyRuntimeStatusDTO, uint64, error) {
	if s == nil || s.deps == nil || s.deps.Proxy == nil {
		return ProxyRuntimeStatusDTO{}, 0, errors.New("proxy runtime unavailable")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if s.deps.isClosing() || ctx.Err() != nil {
		return s.enrichStatus(context.Background(), s.deps.Proxy.Status()), 0, context.Canceled
	}

	prepCtx, prepCancel := context.WithTimeout(ctx, proxyStartRPCTimeout)
	opts, _, err := s.buildStartOptions(prepCtx, req)
	prepCancel()
	if err != nil {
		return s.enrichStatus(ctx, s.deps.Proxy.Status()), 0, s.deps.scrubErr(err)
	}

	// Slim installs do not bundle sing-box: seamlessly download and SHA-256 verify
	// the official managed binary on demand before starting Local Proxy.
	if s.deps.Proxy.NeedsKernelDownload(opts.CustomBinPath) {
		if s.deps.Logs != nil {
			s.deps.Logs.Publish(CategorySystem, "info", "proxy.kernel", "Managed sing-box binary not found; downloading official SHA-256 verified release on demand", nil)
		}
		dlCtx, dlCancel := context.WithTimeout(ctx, 5*time.Minute)
		_, dlErr := s.downloadKernelInternal(dlCtx, "", opts.MirrorURL, false)
		dlCancel()
		if dlErr != nil {
			return s.enrichStatus(context.Background(), s.deps.Proxy.Status()), 0, s.deps.scrubErr(
				fmt.Errorf("%w: automatic official sing-box download failed (%v); download or import a local binary in Local Proxy settings", proxy.ErrKernelMissing, dlErr),
			)
		}
	}

	startCtx, startCancel := context.WithTimeout(ctx, proxyStartRPCTimeout)
	defer startCancel()

	st, err := s.deps.Proxy.Start(startCtx, opts)
	if err != nil {
		return s.enrichStatus(startCtx, st), 0, s.deps.scrubErr(err)
	}

	// Re-read fresh settings under lpMu and patch ONLY runtime fields so concurrent SaveSettings edits are never clobbered.
	s.syncCustomModeFromActive(st.Mode)
	_, rev, _ := s.patchLocalProxyLocked(func(lp *config.LocalProxySettings) {
		lp.ActiveSourceKind = opts.SourceKind
		lp.ActiveProfileID = opts.ProfileID
		lp.LastRunning = true
		lp.LastMode = persistableConfigMode(st.Mode, lp.LastMode)
		lp.LastSystemProxy = st.SystemProxyEnabled
		if req.TunEnabled != nil {
			if *req.TunEnabled {
				lp.TunMode = proxy.TunModeEnabled
			} else {
				lp.TunMode = proxy.TunModeDisabled
			}
		}
	})

	enriched := s.enrichStatus(ctx, st)
	if s.deps.Logs != nil {
		s.deps.Logs.Publish(CategorySystem, "info", "proxy.start", fmt.Sprintf("Started local proxy sidecar on %s (mode=%s, antiLoopHosts=%d)", enriched.MixedListen, enriched.Mode, enriched.AntiLoopHostCount), map[string]any{
			"mode":              enriched.Mode,
			"mixedListen":       enriched.MixedListen,
			"antiLoopHostCount": enriched.AntiLoopHostCount,
		})
	}
	return enriched, rev, nil
}

// Stop stops the Sidecar, restores System Proxy, and marks lastRunning=false.
func (s *ProxyService) Stop() (ProxyRuntimeStatusDTO, error) {
	st, _, err := s.stopWithRev()
	return st, err
}

func (s *ProxyService) stopWithRev() (ProxyRuntimeStatusDTO, uint64, error) {
	if s == nil || s.deps == nil || s.deps.Proxy == nil {
		return ProxyRuntimeStatusDTO{}, 0, errors.New("proxy runtime unavailable")
	}
	s.cancelPendingAutoRestore()
	s.cancelReloadTimer()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	st, err := s.deps.Proxy.Stop(ctx)
	_, rev, _ := s.patchLocalProxyLocked(func(lp *config.LocalProxySettings) {
		lp.LastRunning = false
		lp.LastSystemProxy = false
	})

	enriched := s.enrichStatus(ctx, st)
	if s.deps.Logs != nil {
		s.deps.Logs.Publish(CategorySystem, "info", "proxy.stop", "Stopped local proxy sidecar and restored system proxy", nil)
	}
	return enriched, rev, s.deps.scrubErr(err)
}

// Reload recompiles the active profile with fresh Anti-Loop rules and restarts the Sidecar.
func (s *ProxyService) Reload() (ProxyRuntimeStatusDTO, error) {
	st, _, err := s.reloadWithRev()
	return st, err
}

func (s *ProxyService) reloadWithRev() (ProxyRuntimeStatusDTO, uint64, error) {
	ctx, cancel := s.opContext(proxyStartRPCTimeout)
	defer cancel()
	return s.reloadWithRequest(ctx, ProxyStartRequest{}, false)
}

func (s *ProxyService) reloadIfRunning(ctx context.Context) (ProxyRuntimeStatusDTO, bool, error) {
	if s == nil || s.deps == nil || s.deps.Proxy == nil {
		return ProxyRuntimeStatusDTO{}, false, errors.New("proxy runtime unavailable")
	}
	if s.deps.isClosing() || (ctx != nil && ctx.Err() != nil) {
		return s.enrichStatus(context.Background(), s.deps.Proxy.Status()), false, context.Canceled
	}
	if !s.deps.Proxy.IsRunning() {
		return s.enrichStatus(ctx, s.deps.Proxy.Status()), false, nil
	}
	st, _, err := s.reloadWithRequest(ctx, ProxyStartRequest{}, true)
	if err != nil {
		return st, false, err
	}
	return st, st.Running, nil
}

func (s *ProxyService) reloadWithRequest(ctx context.Context, overrideReq ProxyStartRequest, onlyIfRunning bool) (ProxyRuntimeStatusDTO, uint64, error) {
	if s == nil || s.deps == nil || s.deps.Proxy == nil {
		return ProxyRuntimeStatusDTO{}, 0, errors.New("proxy runtime unavailable")
	}
	if s.deps.isClosing() || (ctx != nil && ctx.Err() != nil) {
		return s.enrichStatus(context.Background(), s.deps.Proxy.Status()), 0, context.Canceled
	}
	if ctx == nil {
		var cancel context.CancelFunc
		ctx, cancel = s.opContext(proxyStartRPCTimeout)
		defer cancel()
	}

	cur := s.deps.Proxy.Status()
	sysProxy := cur.SystemProxyEnabled
	req := overrideReq
	if strings.TrimSpace(req.Mode) == "" {
		req.Mode = cur.Mode
	}
	if req.SystemProxy == nil {
		req.SystemProxy = &sysProxy
	}

	opts, _, err := s.buildStartOptions(ctx, req)
	if err != nil {
		return s.enrichStatus(ctx, cur), 0, s.deps.scrubErr(err)
	}

	var st proxy.ProxyRuntimeStatus
	if onlyIfRunning {
		var reloaded bool
		st, reloaded, err = s.deps.Proxy.ReloadIfRunning(ctx, opts)
		if err != nil {
			return s.enrichStatus(ctx, st), 0, s.deps.scrubErr(err)
		}
		if !reloaded {
			return s.enrichStatus(ctx, st), 0, nil
		}
	} else {
		st, err = s.deps.Proxy.Reload(ctx, opts)
		if err != nil {
			return s.enrichStatus(ctx, st), 0, s.deps.scrubErr(err)
		}
	}

	// Re-read fresh settings under lpMu and patch ONLY runtime fields.
	s.syncCustomModeFromActive(st.Mode)
	_, rev, _ := s.patchLocalProxyLocked(func(lp *config.LocalProxySettings) {
		lp.ActiveSourceKind = opts.SourceKind
		lp.ActiveProfileID = opts.ProfileID
		lp.LastRunning = st.Running
		lp.LastMode = persistableConfigMode(st.Mode, lp.LastMode)
		lp.LastSystemProxy = st.SystemProxyEnabled
		if overrideReq.TunEnabled != nil {
			if *overrideReq.TunEnabled {
				lp.TunMode = proxy.TunModeEnabled
			} else {
				lp.TunMode = proxy.TunModeDisabled
			}
		}
	})

	return s.enrichStatus(ctx, st), rev, nil
}

func isStandardConfigMode(mode string) (string, bool) {
	switch strings.ToLower(strings.TrimSpace(mode)) {
	case proxy.ModeRule:
		return proxy.ModeRule, true
	case proxy.ModeGlobal:
		return proxy.ModeGlobal, true
	case proxy.ModeDirect:
		return proxy.ModeDirect, true
	default:
		return "", false
	}
}

func persistableConfigMode(mode, fallback string) string {
	if std, ok := isStandardConfigMode(mode); ok {
		return std
	}
	if std, ok := isStandardConfigMode(fallback); ok {
		return std
	}
	return proxy.ModeRule
}

func (s *ProxyService) getCustomMode() string {
	if s == nil {
		return ""
	}
	s.customModeMu.Lock()
	cm := s.customMode
	s.customModeMu.Unlock()
	return cm
}

func (s *ProxyService) setCustomMode(mode string) {
	if s == nil {
		return
	}
	s.customModeMu.Lock()
	s.customMode = strings.TrimSpace(mode)
	s.customModeMu.Unlock()
}

func (s *ProxyService) syncCustomModeFromActive(mode string) {
	if _, ok := isStandardConfigMode(mode); ok {
		s.setCustomMode("")
		return
	}
	if trimmed := strings.TrimSpace(mode); trimmed != "" {
		s.setCustomMode(trimmed)
	}
}

// SetMode switches routing mode (built-in or custom mode from active ModeList).
func (s *ProxyService) SetMode(mode string) (ProxyRuntimeStatusDTO, error) {
	st, _, err := s.setModeWithRev(mode)
	return st, err
}

func (s *ProxyService) setModeWithRev(mode string) (ProxyRuntimeStatusDTO, uint64, error) {
	if s == nil || s.deps == nil || s.deps.Proxy == nil {
		return ProxyRuntimeStatusDTO{}, 0, errors.New("proxy runtime unavailable")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	var effectiveMode string
	if s.deps.Proxy.IsRunning() {
		if err := s.deps.Proxy.SetMode(ctx, mode); err != nil {
			return s.enrichStatus(ctx, s.deps.Proxy.Status()), 0, s.deps.scrubErr(err)
		}
		effectiveMode = s.deps.Proxy.Status().Mode
	} else {
		validMode, err := s.deps.Proxy.SetSavedMode(mode)
		if err != nil {
			return s.enrichStatus(ctx, s.deps.Proxy.Status()), 0, s.deps.scrubErr(err)
		}
		effectiveMode = validMode
	}

	var rev uint64
	if std, ok := isStandardConfigMode(effectiveMode); ok {
		s.setCustomMode("")
		_, rev, _ = s.patchLocalProxyLocked(func(lp *config.LocalProxySettings) {
			lp.LastMode = std
		})
	} else {
		s.setCustomMode(effectiveMode)
	}

	enriched := s.enrichStatus(ctx, s.deps.Proxy.Status())
	if !enriched.Running {
		s.deps.Emit(proxy.EventProxyStatus, enriched)
	}
	return enriched, rev, nil
}

// SetSystemProxy toggles OS system proxy pointing to the active Sidecar inbound.
func (s *ProxyService) SetSystemProxy(enabled bool) (ProxyRuntimeStatusDTO, error) {
	st, _, err := s.setSystemProxyWithRev(enabled)
	return st, err
}

func (s *ProxyService) setSystemProxyWithRev(enabled bool) (ProxyRuntimeStatusDTO, uint64, error) {
	if s == nil || s.deps == nil || s.deps.Proxy == nil {
		return ProxyRuntimeStatusDTO{}, 0, errors.New("proxy runtime unavailable")
	}
	lp := s.localProxySettings()
	if err := s.deps.Proxy.SetSystemProxy(enabled, lp.BypassList); err != nil {
		return s.enrichStatus(context.Background(), s.deps.Proxy.Status()), 0, s.deps.scrubErr(err)
	}
	_, rev, _ := s.patchLocalProxyLocked(func(cur *config.LocalProxySettings) {
		cur.LastSystemProxy = enabled
	})
	return s.enrichStatus(context.Background(), s.deps.Proxy.Status()), rev, nil
}

// SetTunMode enables or disables TUN mode, hot-reloading the active sidecar when running.
func (s *ProxyService) SetTunMode(enabled bool) (ProxyRuntimeStatusDTO, error) {
	st, _, err := s.setTunModeWithRev(enabled)
	return st, err
}

func (s *ProxyService) setTunModeWithRev(enabled bool) (ProxyRuntimeStatusDTO, uint64, error) {
	if s == nil || s.deps == nil || s.deps.Proxy == nil {
		return ProxyRuntimeStatusDTO{}, 0, errors.New("proxy runtime unavailable")
	}
	targetMode := proxy.TunModeDisabled
	if enabled {
		targetMode = proxy.TunModeEnabled
	}

	if s.deps.Proxy.IsRunning() {
		ctx, cancel := s.opContext(proxyStartRPCTimeout)
		defer cancel()
		return s.reloadWithRequest(ctx, ProxyStartRequest{TunEnabled: &enabled}, false)
	}

	_, rev, err := s.patchLocalProxyLocked(func(cur *config.LocalProxySettings) {
		cur.TunMode = targetMode
	})
	if err != nil {
		return s.enrichStatus(context.Background(), s.deps.Proxy.Status()), rev, s.deps.scrubErr(err)
	}
	enriched := s.enrichStatus(context.Background(), s.deps.Proxy.Status())
	s.deps.Emit(proxy.EventProxyStatus, enriched)
	return enriched, rev, nil
}

// GetCoreServiceStatus inspects OS registration and IPC health of routehelm-service.
func (s *ProxyService) GetCoreServiceStatus() (proxyservice.ServiceStatus, error) {
	ctx, cancel := s.opContext(5 * time.Second)
	defer cancel()
	st := s.coreServiceClient().Status(ctx)
	s.updateCachedCoreServiceStatus(st)
	return st, nil
}

// InstallCoreService installs and starts routehelm-service using OS privilege elevation.
func (s *ProxyService) InstallCoreService() (proxyservice.ServiceStatus, error) {
	ctx, cancel := s.opContext(60 * time.Second)
	defer cancel()
	st, err := s.coreServiceClient().Install(ctx)
	s.invalidateCoreServiceStatusCache()
	if s.deps != nil && s.deps.Proxy != nil {
		s.deps.Emit(proxy.EventProxyStatus, s.enrichStatus(ctx, s.deps.Proxy.Status()))
	}
	if err == nil && s.deps != nil && s.deps.Logs != nil {
		s.deps.Logs.Publish(CategorySystem, "info", "proxy.service", "Installed and started RouteHelm Core Service", map[string]any{
			"version": st.Version,
		})
	}
	return st, s.deps.scrubErr(err)
}

// UninstallCoreService stops any service-managed proxy and uninstalls routehelm-service.
func (s *ProxyService) UninstallCoreService() (proxyservice.ServiceStatus, error) {
	ctx, cancel := s.opContext(60 * time.Second)
	defer cancel()
	if s.deps != nil && s.deps.Proxy != nil && s.deps.Proxy.Status().RunningViaService {
		_, _ = s.deps.Proxy.Stop(ctx)
	}
	st, err := s.coreServiceClient().Uninstall(ctx)
	s.invalidateCoreServiceStatusCache()
	if s.deps != nil && s.deps.Proxy != nil {
		s.deps.Emit(proxy.EventProxyStatus, s.enrichStatus(ctx, s.deps.Proxy.Status()))
	}
	if err == nil && s.deps != nil && s.deps.Logs != nil {
		s.deps.Logs.Publish(CategorySystem, "info", "proxy.service", "Uninstalled RouteHelm Core Service", nil)
	}
	return st, s.deps.scrubErr(err)
}

// RestartCoreService restarts the installed routehelm-service daemon.
func (s *ProxyService) RestartCoreService() (proxyservice.ServiceStatus, error) {
	ctx, cancel := s.opContext(60 * time.Second)
	defer cancel()
	st, err := s.coreServiceClient().Restart(ctx)
	s.invalidateCoreServiceStatusCache()
	if s.deps != nil && s.deps.Proxy != nil {
		s.deps.Emit(proxy.EventProxyStatus, s.enrichStatus(ctx, s.deps.Proxy.Status()))
	}
	return st, s.deps.scrubErr(err)
}

// WarmupRuleSetCache pre-fetches uncached or stale remote .srs rule-sets for the active profile.
func (s *ProxyService) WarmupRuleSetCache() (int, error) {
	if s == nil || s.deps == nil || s.deps.Proxy == nil {
		return 0, errors.New("proxy runtime unavailable")
	}
	ctx, cancel := s.opContext(60 * time.Second)
	defer cancel()

	lp := s.localProxySettings()
	urls := s.deps.Proxy.LastRemoteRuleSetURLs()
	if len(urls) == 0 && s.deps.Subscription != nil {
		if opts, _, err := s.buildStartOptions(ctx, ProxyStartRequest{}); err == nil {
			if compiled, cerr := s.deps.Subscription.CompileForSidecar(ctx, subscription.SidecarCompileOptions{
				SourceKind:        opts.SourceKind,
				ProfileID:         opts.ProfileID,
				ExternalFilePath:  opts.ExternalFilePath,
				MixedListenHost:   opts.MixedListenHost,
				MixedPort:         opts.MixedPort,
				AllowLAN:          opts.AllowLAN,
				MirrorURL:         lp.MirrorURL,
				CustomSingBoxPath: lp.CustomBinPath,
			}); cerr == nil {
				urls = compiled.RemoteRuleSetURLs
			}
		}
	}
	if len(urls) == 0 {
		return 0, nil
	}

	proxyAddr := ""
	st := s.deps.Proxy.Status()
	if st.Running && st.MixedPort > 0 {
		host := proxy.DefaultMixedHost
		if h, _, err := net.SplitHostPort(st.MixedListen); err == nil && strings.TrimSpace(h) != "" {
			host = h
		}
		if dialServer, _, _, err := proxy.NormalizeSysProxyServer(host, st.MixedPort); err == nil {
			proxyAddr = dialServer
		}
	}

	updated, errs := proxy.WarmupRuleSetCache(ctx, s.effectiveCacheDir(), urls, lp.MirrorURL, proxyAddr)
	s.deps.Emit(proxy.EventProxyStatus, s.enrichStatus(ctx, s.deps.Proxy.Status()))
	if len(errs) > 0 && updated == 0 {
		return 0, s.deps.scrubErr(errs[0])
	}
	return updated, nil
}

func (s *ProxyService) validateProfileExists(ctx context.Context, kind, pid string) error {
	switch kind {
	case proxy.SourceSubscriptionProfile:
		if pid == "" {
			return nil
		}
		if s.deps.Store == nil {
			return errors.New("subscription store unavailable")
		}
		if _, err := s.deps.Store.GetSubscriptionProfile(ctx, pid); err != nil {
			return fmt.Errorf("%w: subscription profile %q not found", ErrInvalidInput, pid)
		}
		return nil
	case proxy.SourceExternalFile:
		if pid == "" {
			return fmt.Errorf("%w: external profile id is required", proxy.ErrInvalidProfilePath)
		}
		profiles, err := s.deps.Proxy.ListExternalProfiles()
		if err != nil {
			return err
		}
		for _, p := range profiles {
			if p.ID == pid {
				if st, serr := os.Stat(p.Path); serr != nil || st.IsDir() {
					return fmt.Errorf("%w: external profile file %q not accessible", proxy.ErrInvalidProfilePath, p.Path)
				}
				return nil
			}
		}
		return fmt.Errorf("%w: external profile %q not found", proxy.ErrInvalidProfilePath, pid)
	default:
		return fmt.Errorf("%w: unsupported sourceKind %q", ErrInvalidInput, kind)
	}
}

// SelectProfile validates the chosen configuration source/profile before persisting and hot-reloads if running.
func (s *ProxyService) SelectProfile(sourceKind, profileID string) (ProxyRuntimeStatusDTO, error) {
	st, _, err := s.selectProfileWithRev(sourceKind, profileID)
	return st, err
}

func (s *ProxyService) selectProfileWithRev(sourceKind, profileID string) (ProxyRuntimeStatusDTO, uint64, error) {
	if s == nil || s.deps == nil || s.deps.Proxy == nil {
		return ProxyRuntimeStatusDTO{}, 0, errors.New("proxy runtime unavailable")
	}
	kind := strings.ToLower(strings.TrimSpace(sourceKind))
	if kind != proxy.SourceSubscriptionProfile && kind != proxy.SourceExternalFile {
		return s.enrichStatus(context.Background(), s.deps.Proxy.Status()), 0, fmt.Errorf("%w: unsupported sourceKind %q", ErrInvalidInput, sourceKind)
	}
	pid := strings.TrimSpace(profileID)
	ctx, cancel := s.opContext(proxyStartRPCTimeout)
	defer cancel()

	// Validate profile existence BEFORE mutating settings.json!
	if err := s.validateProfileExists(ctx, kind, pid); err != nil {
		return s.enrichStatus(ctx, s.deps.Proxy.Status()), 0, s.deps.scrubErr(err)
	}

	if s.deps.Proxy.IsRunning() {
		// Reload with the target profile first; Proxy.Reload compiles BEFORE stopping the running Sidecar,
		// so a bad config leaves both the running Sidecar and settings.json untouched!
		return s.reloadWithRequest(ctx, ProxyStartRequest{
			SourceKind: kind,
			ProfileID:  pid,
		}, false)
	}

	_, rev, err := s.patchLocalProxyLocked(func(lp *config.LocalProxySettings) {
		lp.ActiveSourceKind = kind
		lp.ActiveProfileID = pid
	})
	if err != nil {
		return s.enrichStatus(ctx, s.deps.Proxy.Status()), 0, s.deps.scrubErr(err)
	}

	enriched := s.enrichStatus(ctx, s.deps.Proxy.Status())
	s.deps.Emit(proxy.EventProxyStatus, enriched)
	return enriched, rev, nil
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
	case "trace":
		return 5
	case "debug":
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
	if lv == "" || lv == "all" || lv == "trace" {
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

// RunSTUNTest performs a pure-Go RFC 5389 UDP STUN Binding Request against server
// (defaulting to stun.cloudflare.com:3478 with a 4s timeout).
func (s *ProxyService) RunSTUNTest(server string) (proxy.STUNCheckResult, error) {
	if s == nil || s.deps == nil {
		return proxy.STUNCheckResult{}, errors.New("proxy service unavailable")
	}
	ctx, cancel := s.opContext(6 * time.Second)
	defer cancel()

	res, err := proxy.RunSTUNTest(ctx, server)
	if err != nil {
		if errors.Is(err, proxy.ErrInvalidSTUNServer) {
			return res, s.deps.scrubErr(err)
		}
		if res.Error != "" {
			res.Error = s.deps.scrubErr(errors.New(res.Error)).Error()
		}
		return res, nil
	}
	return res, nil
}

func (s *ProxyService) vaultRefScanner() vault.SettingsRefScanner {
	return func(_ context.Context) (map[string][]vault.CredentialRefUsage, error) {
		out := make(map[string][]vault.CredentialRefUsage)
		if s == nil || s.deps == nil || s.deps.Proxy == nil {
			return out, nil
		}
		refs, err := s.deps.Proxy.ListAuthSecretRefs()
		if err != nil {
			return out, err
		}
		for profileID, ref := range refs {
			if ref == "" {
				continue
			}
			out[ref] = append(out[ref], vault.CredentialRefUsage{
				CredRef:   ref,
				OwnerType: "proxy_profile",
				OwnerID:   profileID,
				Field:     "authSecretRef",
			})
		}
		return out, nil
	}
}

func (s *ProxyService) storeRemoteProfileAuth(ctx context.Context, profileID, username, password string) (string, error) {
	if s == nil || s.deps == nil || s.deps.Vault == nil {
		return "", nil
	}
	if username == "" && password == "" {
		return "", nil
	}
	meta, err := s.deps.Vault.Store(ctx, vault.ScopeProxy, "proxy-profile:"+profileID, vault.KindProxySecret, vault.SecretPayload{
		Username: username,
		Secret:   password,
	})
	if err != nil {
		return "", err
	}
	return meta.Ref, nil
}

func (s *ProxyService) resolveRemoteProfileAuth(ctx context.Context, authSecretRef string) (string, string, error) {
	ref := strings.TrimSpace(authSecretRef)
	if ref == "" || s == nil || s.deps == nil || s.deps.Vault == nil {
		return "", "", nil
	}
	payload, _, err := s.deps.Vault.Resolve(ctx, ref)
	if err != nil {
		return "", "", err
	}
	return payload.Username, payload.Secret, nil
}

func (s *ProxyService) deleteRemoteProfileAuth(ctx context.Context, authSecretRef string) {
	ref := strings.TrimSpace(authSecretRef)
	if ref == "" || s == nil || s.deps == nil || s.deps.Vault == nil {
		return
	}
	_ = s.deps.Vault.Delete(ctx, ref)
}

func (s *ProxyService) validateExternalConfigContent(ctx context.Context, content []byte) error {
	if s == nil || s.deps == nil || s.deps.Subscription == nil {
		return errors.New("subscription validator unavailable")
	}
	if len(content) == 0 {
		return fmt.Errorf("%w: profile content is empty", ErrInvalidInput)
	}
	if len(content) > 4*1024*1024 {
		return fmt.Errorf("%w: profile content exceeds 4 MiB limit", proxy.ErrInvalidProfilePath)
	}
	profilesDir := proxy.ExternalProfilesDir(s.effectiveDataDir())
	if err := os.MkdirAll(profilesDir, 0o700); err != nil {
		return fmt.Errorf("create proxy profiles directory: %w", err)
	}
	stagePath := filepath.Join(profilesDir, ".stage-"+uuid.NewString()+".json")
	if err := os.WriteFile(stagePath, content, 0o600); err != nil {
		return fmt.Errorf("stage profile for validation: %w", err)
	}
	defer func() { _ = os.Remove(stagePath) }()

	lp := s.localProxySettings()
	_, err := s.deps.Subscription.CompileForSidecar(ctx, subscription.SidecarCompileOptions{
		SourceKind:        proxy.SourceExternalFile,
		ExternalFilePath:  stagePath,
		CustomSingBoxPath: strings.TrimSpace(lp.CustomBinPath),
		MirrorURL:         strings.TrimSpace(lp.MirrorURL),
	})
	return err
}

// CreateManagedProfile creates a validated local (pasted JSON/JSONC or file import) or
// remote URL profile, persisting an offline cache under <DataDir>/proxy_profiles/<id>.json.
func (s *ProxyService) CreateManagedProfile(req CreateManagedProfileRequest) (proxy.ExternalProxyProfile, error) {
	if s == nil || s.deps == nil || s.deps.Proxy == nil {
		return proxy.ExternalProxyProfile{}, errors.New("proxy runtime unavailable")
	}
	ctx, cancel := s.opContext(remoteProfileTimeout)
	defer cancel()

	pType := strings.ToLower(strings.TrimSpace(req.Type))
	if pType == "" {
		if strings.TrimSpace(req.RemoteURL) != "" {
			pType = proxy.ProfileTypeRemote
		} else {
			pType = proxy.ProfileTypeLocal
		}
	}
	if pType != proxy.ProfileTypeLocal && pType != proxy.ProfileTypeRemote {
		return proxy.ExternalProxyProfile{}, fmt.Errorf("%w: unsupported profile type %q", ErrInvalidInput, req.Type)
	}

	profileID := uuid.NewString()
	now := time.Now().UTC().Format(time.RFC3339)

	var (
		contentBytes  []byte
		displayName   = strings.TrimSpace(req.Name)
		scrubbedURL   string
		authSecretRef string
		autoUpdate    bool
		intervalMin   int
		lastUpdated   string
	)

	switch pType {
	case proxy.ProfileTypeLocal:
		if strings.TrimSpace(req.Content) != "" {
			contentBytes = []byte(req.Content)
			if displayName == "" {
				displayName = "Local Profile"
			}
		} else if strings.TrimSpace(req.SourcePath) != "" {
			absPath, err := proxy.ValidateExternalProfilePath(req.SourcePath)
			if err != nil {
				return proxy.ExternalProxyProfile{}, s.deps.scrubErr(err)
			}
			raw, err := os.ReadFile(absPath)
			if err != nil {
				return proxy.ExternalProxyProfile{}, s.deps.scrubErr(fmt.Errorf("%w: %v", proxy.ErrInvalidProfilePath, err))
			}
			contentBytes = raw
			if displayName == "" {
				displayName = strings.TrimSuffix(filepath.Base(absPath), filepath.Ext(absPath))
			}
		} else {
			return proxy.ExternalProxyProfile{}, fmt.Errorf("%w: local profile requires content or sourcePath", ErrInvalidInput)
		}

		if err := s.validateExternalConfigContent(ctx, contentBytes); err != nil {
			return proxy.ExternalProxyProfile{}, s.deps.scrubErr(err)
		}

	case proxy.ProfileTypeRemote:
		body, parsed, err := proxy.FetchRemoteProfile(ctx, req.RemoteURL, "", "")
		if err != nil {
			return proxy.ExternalProxyProfile{}, s.deps.scrubErr(err)
		}
		if err := s.validateExternalConfigContent(ctx, body); err != nil {
			return proxy.ExternalProxyProfile{}, s.deps.scrubErr(err)
		}
		contentBytes = body
		scrubbedURL = parsed.ScrubbedURL
		autoUpdate = req.AutoUpdate
		intervalMin = proxy.NormalizeAutoUpdateIntervalMinutes(req.AutoUpdateIntervalMinutes)
		lastUpdated = now
		if displayName == "" {
			displayName = proxy.DeriveRemoteProfileName(scrubbedURL)
		}
		if parsed.HasAuth {
			ref, serr := s.storeRemoteProfileAuth(ctx, profileID, parsed.Username, parsed.Password)
			if serr != nil {
				return proxy.ExternalProxyProfile{}, s.deps.scrubErr(serr)
			}
			authSecretRef = ref
		}
	}

	managedPath, err := s.deps.Proxy.WriteManagedProfileContent(profileID, contentBytes)
	if err != nil {
		s.deleteRemoteProfileAuth(ctx, authSecretRef)
		return proxy.ExternalProxyProfile{}, s.deps.scrubErr(err)
	}

	prof := proxy.ExternalProxyProfile{
		ID:                        profileID,
		Name:                      displayName,
		Type:                      pType,
		Path:                      managedPath,
		RemoteURL:                 scrubbedURL,
		AutoUpdate:                autoUpdate,
		AutoUpdateIntervalMinutes: intervalMin,
		LastUpdated:               lastUpdated,
		UpdatedAt:                 now,
	}
	saved, err := s.deps.Proxy.UpsertManagedProfile(prof, authSecretRef, true)
	if err != nil {
		_ = os.Remove(managedPath)
		s.deleteRemoteProfileAuth(ctx, authSecretRef)
		return proxy.ExternalProxyProfile{}, s.deps.scrubErr(err)
	}
	return saved, nil
}

// UpdateManagedProfile updates metadata and/or content/remoteUrl of an existing managed profile,
// validating before saving and hot-reloading the Sidecar if this profile is active and running.
func (s *ProxyService) UpdateManagedProfile(req UpdateManagedProfileRequest) (proxy.ExternalProxyProfile, error) {
	if s == nil || s.deps == nil || s.deps.Proxy == nil {
		return proxy.ExternalProxyProfile{}, errors.New("proxy runtime unavailable")
	}
	cleanID := strings.TrimSpace(req.ID)
	if cleanID == "" {
		return proxy.ExternalProxyProfile{}, fmt.Errorf("%w: profile id is required", ErrInvalidInput)
	}

	ctx, cancel := s.opContext(remoteProfileTimeout)
	defer cancel()

	existing, existingAuthRef, found, err := s.deps.Proxy.GetExternalProfileRecord(cleanID)
	if err != nil {
		return proxy.ExternalProxyProfile{}, s.deps.scrubErr(err)
	}
	if !found {
		return proxy.ExternalProxyProfile{}, fmt.Errorf("%w: external profile %q not found", proxy.ErrInvalidProfilePath, cleanID)
	}

	now := time.Now().UTC().Format(time.RFC3339)
	updated := existing
	newAuthRef := existingAuthRef
	oldAuthRefToDelete := ""
	contentChanged := false

	if name := strings.TrimSpace(req.Name); name != "" {
		updated.Name = name
	}

	if updated.Type == proxy.ProfileTypeRemote {
		updated.AutoUpdate = req.AutoUpdate
		updated.AutoUpdateIntervalMinutes = proxy.NormalizeAutoUpdateIntervalMinutes(req.AutoUpdateIntervalMinutes)

		if rawURL := strings.TrimSpace(req.RemoteURL); rawURL != "" {
			parsed, perr := proxy.ParseAndScrubRemoteURL(rawURL)
			if perr != nil {
				return proxy.ExternalProxyProfile{}, s.deps.scrubErr(perr)
			}
			if parsed.ScrubbedURL != existing.RemoteURL || parsed.HasAuth {
				body, _, ferr := proxy.FetchRemoteProfile(ctx, rawURL, "", "")
				if ferr != nil {
					return proxy.ExternalProxyProfile{}, s.deps.scrubErr(ferr)
				}
				if verr := s.validateExternalConfigContent(ctx, body); verr != nil {
					return proxy.ExternalProxyProfile{}, s.deps.scrubErr(verr)
				}
				oldHash, _ := proxy.FileSHA256(existing.Path)
				newHash := proxy.ContentSHA256(body)

				managedPath, werr := s.deps.Proxy.WriteManagedProfileContent(cleanID, body)
				if werr != nil {
					return proxy.ExternalProxyProfile{}, s.deps.scrubErr(werr)
				}
				updated.Path = managedPath
				updated.RemoteURL = parsed.ScrubbedURL
				updated.LastUpdated = now
				contentChanged = oldHash != newHash

				if parsed.HasAuth {
					ref, serr := s.storeRemoteProfileAuth(ctx, cleanID, parsed.Username, parsed.Password)
					if serr != nil {
						return proxy.ExternalProxyProfile{}, s.deps.scrubErr(serr)
					}
					if existingAuthRef != "" && existingAuthRef != ref {
						oldAuthRefToDelete = existingAuthRef
					}
					newAuthRef = ref
				} else if parsed.ScrubbedURL != existing.RemoteURL && existingAuthRef != "" {
					oldAuthRefToDelete = existingAuthRef
					newAuthRef = ""
				}
			}
		}
	} else {
		if req.Content != nil {
			contentBytes := []byte(*req.Content)
			if verr := s.validateExternalConfigContent(ctx, contentBytes); verr != nil {
				return proxy.ExternalProxyProfile{}, s.deps.scrubErr(verr)
			}
			oldHash, _ := proxy.FileSHA256(existing.Path)
			newHash := proxy.ContentSHA256(contentBytes)
			managedPath, werr := s.deps.Proxy.WriteManagedProfileContent(cleanID, contentBytes)
			if werr != nil {
				return proxy.ExternalProxyProfile{}, s.deps.scrubErr(werr)
			}
			updated.Path = managedPath
			contentChanged = oldHash != newHash
		}
	}

	updated.UpdatedAt = now
	saved, err := s.deps.Proxy.UpsertManagedProfile(updated, newAuthRef, true)
	if err != nil {
		if newAuthRef != "" && newAuthRef != existingAuthRef {
			s.deleteRemoteProfileAuth(ctx, newAuthRef)
		}
		return proxy.ExternalProxyProfile{}, s.deps.scrubErr(err)
	}
	if oldAuthRefToDelete != "" {
		s.deleteRemoteProfileAuth(ctx, oldAuthRefToDelete)
	}

	if contentChanged {
		s.reloadIfExternalProfileActive(ctx, cleanID)
	}
	return saved, nil
}

// RefreshBuiltinProfile explicitly recompiles the built-in SubscriptionProfile into its pinned
// snapshot (<dataDir>/proxy_profiles/builtin_<profileId>.json), updates loadedVersion & lastUpdated,
// and smoothly hot-reloads Local Proxy if this built-in profile is currently running.
func (s *ProxyService) RefreshBuiltinProfile(profileId string) (ProxyRuntimeStatusDTO, error) {
	ctx, cancel := s.opContext(proxyStartRPCTimeout)
	defer cancel()
	return s.refreshBuiltinProfileWithContext(ctx, profileId)
}

func (s *ProxyService) refreshBuiltinProfileWithContext(ctx context.Context, profileId string) (ProxyRuntimeStatusDTO, error) {
	if s == nil || s.deps == nil || s.deps.Proxy == nil || s.deps.Subscription == nil {
		return ProxyRuntimeStatusDTO{}, errors.New("proxy runtime unavailable")
	}
	cleanID := strings.TrimSpace(profileId)
	if cleanID == "" {
		lp := s.localProxySettings()
		if strings.EqualFold(strings.TrimSpace(lp.ActiveSourceKind), proxy.SourceSubscriptionProfile) {
			cleanID = strings.TrimSpace(lp.ActiveProfileID)
		}
	}
	if cleanID == "" {
		return ProxyRuntimeStatusDTO{}, fmt.Errorf("%w: profileId is required", ErrInvalidInput)
	}

	customBin := strings.TrimSpace(s.localProxySettings().CustomBinPath)
	snapArt, err := s.deps.Subscription.CompileBuiltinProfileSnapshot(ctx, cleanID, customBin)
	if err != nil {
		return s.enrichStatus(ctx, s.deps.Proxy.Status()), s.deps.scrubErr(err)
	}
	defer func() {
		clear(snapArt.ConfigJSON)
		for i := range snapArt.ExtraSecrets {
			snapArt.ExtraSecrets[i] = ""
		}
	}()

	meta, err := s.deps.Proxy.WriteBuiltinProfileSnapshot(cleanID, snapArt.ConfigJSON, snapArt.PublishVersion)
	if err != nil {
		return s.enrichStatus(ctx, s.deps.Proxy.Status()), s.deps.scrubErr(err)
	}

	if s.deps.Proxy.IsRunning() {
		cur := s.deps.Proxy.Status()
		if strings.EqualFold(strings.TrimSpace(cur.ActiveSourceKind), proxy.SourceSubscriptionProfile) && strings.TrimSpace(cur.ActiveProfileID) == cleanID {
			if _, _, rerr := s.reloadWithRequest(ctx, ProxyStartRequest{
				SourceKind: proxy.SourceSubscriptionProfile,
				ProfileID:  cleanID,
			}, true); rerr != nil {
				return s.enrichStatus(ctx, s.deps.Proxy.Status()), s.deps.scrubErr(rerr)
			}
		}
	}

	enriched := s.enrichStatus(ctx, s.deps.Proxy.Status())
	s.deps.Emit(proxy.EventProxyStatus, enriched)
	if s.deps.Logs != nil {
		s.deps.Logs.Publish(CategorySystem, "info", "proxy.builtin_refresh", fmt.Sprintf("Refreshed built-in proxy snapshot %q (v%d)", snapArt.ProfileName, meta.LoadedVersion), map[string]any{
			"profileId":     cleanID,
			"loadedVersion": meta.LoadedVersion,
		})
	}
	return enriched, nil
}

// UpdateBuiltinProfileSettings persists autoUpdate and intervalMinutes for a built-in SubscriptionProfile snapshot.
func (s *ProxyService) UpdateBuiltinProfileSettings(profileId string, autoUpdate bool, intervalMinutes int) (ProxyRuntimeStatusDTO, error) {
	if s == nil || s.deps == nil || s.deps.Proxy == nil {
		return ProxyRuntimeStatusDTO{}, errors.New("proxy runtime unavailable")
	}
	ctx, cancel := s.opContext(10 * time.Second)
	defer cancel()

	cleanID := strings.TrimSpace(profileId)
	if cleanID == "" {
		lp := s.localProxySettings()
		if strings.EqualFold(strings.TrimSpace(lp.ActiveSourceKind), proxy.SourceSubscriptionProfile) {
			cleanID = strings.TrimSpace(lp.ActiveProfileID)
		}
	}
	if cleanID == "" {
		return ProxyRuntimeStatusDTO{}, fmt.Errorf("%w: profileId is required", ErrInvalidInput)
	}
	if s.deps.Store != nil {
		if _, err := s.deps.Store.GetSubscriptionProfile(ctx, cleanID); err != nil {
			return s.enrichStatus(ctx, s.deps.Proxy.Status()), s.deps.scrubErr(err)
		}
	}
	if _, err := s.deps.Proxy.UpdateBuiltinProfileSettings(cleanID, autoUpdate, intervalMinutes); err != nil {
		return s.enrichStatus(ctx, s.deps.Proxy.Status()), s.deps.scrubErr(err)
	}
	enriched := s.enrichStatus(ctx, s.deps.Proxy.Status())
	s.deps.Emit(proxy.EventProxyStatus, enriched)
	return enriched, nil
}

// RefreshRemoteProfile re-downloads and validates a remote profile, updates LastUpdated,
// and hot-reloads Sidecar ONLY if the downloaded content changed and this profile is active and running.
func (s *ProxyService) RefreshRemoteProfile(id string) (proxy.ExternalProxyProfile, error) {
	ctx, cancel := s.opContext(remoteProfileTimeout)
	defer cancel()
	return s.refreshRemoteProfileWithContext(ctx, id)
}

func (s *ProxyService) refreshRemoteProfileWithContext(ctx context.Context, id string) (proxy.ExternalProxyProfile, error) {
	if s == nil || s.deps == nil || s.deps.Proxy == nil {
		return proxy.ExternalProxyProfile{}, errors.New("proxy runtime unavailable")
	}
	cleanID := strings.TrimSpace(id)
	if cleanID == "" {
		return proxy.ExternalProxyProfile{}, fmt.Errorf("%w: profile id is required", ErrInvalidInput)
	}
	existing, authRef, found, err := s.deps.Proxy.GetExternalProfileRecord(cleanID)
	if err != nil {
		return proxy.ExternalProxyProfile{}, s.deps.scrubErr(err)
	}
	if !found {
		return proxy.ExternalProxyProfile{}, fmt.Errorf("%w: external profile %q not found", proxy.ErrInvalidProfilePath, cleanID)
	}
	if existing.Type != proxy.ProfileTypeRemote || strings.TrimSpace(existing.RemoteURL) == "" {
		return proxy.ExternalProxyProfile{}, fmt.Errorf("%w: profile %q is not a remote profile", ErrInvalidInput, cleanID)
	}

	authUser, authPass, rerr := s.resolveRemoteProfileAuth(ctx, authRef)
	if rerr != nil {
		return proxy.ExternalProxyProfile{}, s.deps.scrubErr(rerr)
	}

	body, parsed, err := proxy.FetchRemoteProfile(ctx, existing.RemoteURL, authUser, authPass)
	if err != nil {
		return proxy.ExternalProxyProfile{}, s.deps.scrubErr(err)
	}
	if err := s.validateExternalConfigContent(ctx, body); err != nil {
		return proxy.ExternalProxyProfile{}, s.deps.scrubErr(err)
	}

	oldHash, oldErr := proxy.FileSHA256(existing.Path)
	newHash := proxy.ContentSHA256(body)
	changed := oldErr != nil || oldHash != newHash

	updated := existing
	updated.RemoteURL = parsed.ScrubbedURL
	if changed {
		managedPath, werr := s.deps.Proxy.WriteManagedProfileContent(cleanID, body)
		if werr != nil {
			return proxy.ExternalProxyProfile{}, s.deps.scrubErr(werr)
		}
		updated.Path = managedPath
	}
	now := time.Now().UTC().Format(time.RFC3339)
	updated.LastUpdated = now
	updated.UpdatedAt = now

	saved, err := s.deps.Proxy.UpsertManagedProfile(updated, authRef, false)
	if err != nil {
		return proxy.ExternalProxyProfile{}, s.deps.scrubErr(err)
	}
	if changed {
		s.reloadIfExternalProfileActive(ctx, cleanID)
	}
	return saved, nil
}

func (s *ProxyService) reloadIfExternalProfileActive(ctx context.Context, profileID string) {
	if s == nil || s.deps == nil || s.deps.Proxy == nil || !s.deps.Proxy.IsRunning() {
		return
	}
	st := s.deps.Proxy.Status()
	lp := s.localProxySettings()
	isActive := (st.ActiveSourceKind == proxy.SourceExternalFile && st.ActiveProfileID == profileID) ||
		(lp.ActiveSourceKind == proxy.SourceExternalFile && lp.ActiveProfileID == profileID)
	if !isActive {
		return
	}
	if _, _, err := s.reloadIfRunning(ctx); err != nil && s.deps.Logs != nil {
		s.deps.Logs.Publish(CategorySystem, "warn", "proxy.profile", "Hot-reload after profile update failed: "+s.deps.scrubErr(err).Error(), nil)
	}
}

// GetProfileContent returns the raw JSON/JSONC content (<= 4 MiB) of a registered external profile.
func (s *ProxyService) GetProfileContent(id string) (string, error) {
	if s == nil || s.deps == nil || s.deps.Proxy == nil {
		return "", errors.New("proxy runtime unavailable")
	}
	content, err := s.deps.Proxy.ReadExternalProfileContent(strings.TrimSpace(id))
	return content, s.deps.scrubErr(err)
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
	_, err := s.deleteExternalProfileWithRev(id)
	return err
}

func (s *ProxyService) deleteExternalProfileWithRev(id string) (uint64, error) {
	if s == nil || s.deps == nil || s.deps.Proxy == nil {
		return 0, errors.New("proxy runtime unavailable")
	}
	cleanID := strings.TrimSpace(id)
	_, authRef, _, err := s.deps.Proxy.DeleteExternalProfileWithMeta(cleanID)
	if err != nil {
		return 0, s.deps.scrubErr(err)
	}
	if authRef != "" {
		s.deleteRemoteProfileAuth(context.Background(), authRef)
	}
	s.autoUpdateMu.Lock()
	delete(s.remoteLastAttempts, cleanID)
	s.autoUpdateMu.Unlock()

	var rev uint64
	if lp := s.localProxySettings(); lp.ActiveSourceKind == proxy.SourceExternalFile && lp.ActiveProfileID == cleanID {
		fallbackID := ""
		if remaining, lerr := s.deps.Proxy.ListExternalProfiles(); lerr == nil && len(remaining) > 0 {
			fallbackID = remaining[0].ID
		}
		_, rev, _ = s.patchLocalProxyLocked(func(cur *config.LocalProxySettings) {
			if cur.ActiveSourceKind == proxy.SourceExternalFile && cur.ActiveProfileID == cleanID {
				cur.ActiveProfileID = fallbackID
			}
		})
		s.deps.Emit(proxy.EventProxyStatus, s.enrichStatus(context.Background(), s.deps.Proxy.Status()))
	}
	return rev, nil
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
	saved, _, err := s.saveSettingsWithRev(in)
	return saved, err
}

func (s *ProxyService) saveSettingsWithRev(in config.LocalProxySettings) (config.LocalProxySettings, uint64, error) {
	if s == nil || s.deps == nil || s.deps.Config == nil {
		return config.DefaultLocalProxySettings(), 0, errors.New("config manager unavailable")
	}

	var prev config.LocalProxySettings
	saved, rev, err := s.patchLocalProxyLocked(func(cur *config.LocalProxySettings) {
		prev = *cur
		next := in
		// Preserve runtime state flags not exposed in the LocalProxySettings UI form.
		next.LastRunning = cur.LastRunning
		next.LastSystemProxy = cur.LastSystemProxy
		if strings.TrimSpace(next.LastMode) == "" {
			next.LastMode = cur.LastMode
		}
		if strings.TrimSpace(next.TunMode) == "" {
			next.TunMode = cur.TunMode
		}
		if strings.TrimSpace(next.TunStack) == "" {
			next.TunStack = cur.TunStack
		}
		if strings.TrimSpace(next.TunAddress) == "" {
			next.TunAddress = cur.TunAddress
		}
		if strings.TrimSpace(next.ActiveSourceKind) == "" {
			next.ActiveSourceKind = cur.ActiveSourceKind
		}
		if strings.TrimSpace(next.ActiveProfileID) == "" && strings.EqualFold(strings.TrimSpace(next.ActiveSourceKind), strings.TrimSpace(cur.ActiveSourceKind)) {
			next.ActiveProfileID = cur.ActiveProfileID
		}
		if !next.AllowLAN {
			next.MixedHost = enforceLocalProxyMixedHost(next.MixedHost, false)
		}
		*cur = next
	})
	if err != nil {
		return prev, rev, s.deps.scrubErr(err)
	}

	if s.deps.Proxy != nil {
		if prev.CustomBinPath != saved.CustomBinPath {
			s.syncManagerKernelInfo(saved.CustomBinPath)
		}
		inboundChanged := prev.MixedHost != saved.MixedHost ||
			prev.MixedPort != saved.MixedPort ||
			prev.AllowLAN != saved.AllowLAN ||
			prev.CustomBinPath != saved.CustomBinPath ||
			prev.ActiveSourceKind != saved.ActiveSourceKind ||
			prev.ActiveProfileID != saved.ActiveProfileID ||
			prev.MirrorURL != saved.MirrorURL ||
			prev.TunMode != saved.TunMode ||
			prev.TunStack != saved.TunStack ||
			prev.TunMTU != saved.TunMTU ||
			prev.TunStrictRoute != saved.TunStrictRoute ||
			prev.TunAutoRoute != saved.TunAutoRoute ||
			prev.TunInterfaceName != saved.TunInterfaceName ||
			prev.TunAddress != saved.TunAddress ||
			prev.TunEnableIPv6 != saved.TunEnableIPv6 ||
			prev.TunServiceMode != saved.TunServiceMode ||
			!slices.Equal(prev.TunExcludeProcesses, saved.TunExcludeProcesses)

		if s.deps.Proxy.IsRunning() {
			if inboundChanged {
				if _, rrev, rerr := s.reloadWithRev(); rerr != nil {
					return saved, rev, s.deps.scrubErr(rerr)
				} else if rrev > rev {
					rev = rrev
				}
			} else if prev.BypassList != saved.BypassList && s.deps.Proxy.Status().SystemProxyEnabled {
				if serr := s.deps.Proxy.SetSystemProxy(true, saved.BypassList); serr != nil {
					return saved, rev, s.deps.scrubErr(serr)
				}
			}
		} else {
			s.deps.Emit(proxy.EventProxyStatus, s.enrichStatus(context.Background(), s.deps.Proxy.Status()))
		}
	}
	return saved, rev, nil
}

// OnSettingsUpdated reconciles Local Proxy runtime & Anti-Loop rules when settings.json is modified
// via SettingsService (Patch / SaveRawJSON / ApprovePatch / UndoLast).
func (s *ProxyService) OnSettingsUpdated(prev, next config.Settings) {
	if s == nil || s.deps == nil {
		return
	}
	if prev.ProbeHub != next.ProbeHub {
		s.invalidateAntiLoopCache()
		s.scheduleAntiLoopReload()
	}
	if reflect.DeepEqual(prev.LocalProxy, next.LocalProxy) || s.deps.Proxy == nil {
		return
	}
	if prev.LocalProxy.CustomBinPath != next.LocalProxy.CustomBinPath {
		s.syncManagerKernelInfo(next.LocalProxy.CustomBinPath)
	}
	if !s.deps.Proxy.IsRunning() {
		s.deps.Emit(proxy.EventProxyStatus, s.enrichStatus(context.Background(), s.deps.Proxy.Status()))
		return
	}
	inboundChanged := prev.LocalProxy.MixedHost != next.LocalProxy.MixedHost ||
		prev.LocalProxy.MixedPort != next.LocalProxy.MixedPort ||
		prev.LocalProxy.AllowLAN != next.LocalProxy.AllowLAN ||
		prev.LocalProxy.CustomBinPath != next.LocalProxy.CustomBinPath ||
		prev.LocalProxy.ActiveSourceKind != next.LocalProxy.ActiveSourceKind ||
		prev.LocalProxy.ActiveProfileID != next.LocalProxy.ActiveProfileID ||
		prev.LocalProxy.MirrorURL != next.LocalProxy.MirrorURL ||
		prev.LocalProxy.TunMode != next.LocalProxy.TunMode ||
		prev.LocalProxy.TunStack != next.LocalProxy.TunStack ||
		prev.LocalProxy.TunMTU != next.LocalProxy.TunMTU ||
		prev.LocalProxy.TunStrictRoute != next.LocalProxy.TunStrictRoute ||
		prev.LocalProxy.TunAutoRoute != next.LocalProxy.TunAutoRoute ||
		prev.LocalProxy.TunInterfaceName != next.LocalProxy.TunInterfaceName ||
		prev.LocalProxy.TunAddress != next.LocalProxy.TunAddress ||
		prev.LocalProxy.TunEnableIPv6 != next.LocalProxy.TunEnableIPv6 ||
		prev.LocalProxy.TunServiceMode != next.LocalProxy.TunServiceMode ||
		!slices.Equal(prev.LocalProxy.TunExcludeProcesses, next.LocalProxy.TunExcludeProcesses)

	if inboundChanged {
		s.deps.goBackground(func(bgCtx context.Context) {
			if _, _, err := s.reloadIfRunning(bgCtx); err != nil && s.deps.Logs != nil {
				s.deps.Logs.Publish(CategorySystem, "warn", "proxy.settings", "Reload after settings update failed: "+s.deps.scrubErr(err).Error(), nil)
			}
		})
		return
	}
	if prev.LocalProxy.BypassList != next.LocalProxy.BypassList && s.deps.Proxy.Status().SystemProxyEnabled {
		_ = s.deps.Proxy.SetSystemProxy(true, next.LocalProxy.BypassList)
	}
	if prev.LocalProxy.LastMode != next.LocalProxy.LastMode && strings.TrimSpace(next.LocalProxy.LastMode) != "" {
		ctx, cancel := s.opContext(5 * time.Second)
		defer cancel()
		_ = s.deps.Proxy.SetMode(ctx, next.LocalProxy.LastMode)
	}
}

func (s *ProxyService) isDownloadSuperseded(mySeq uint64) bool {
	s.dlMu.Lock()
	superseded := s.dlSeq != mySeq
	s.dlMu.Unlock()
	return superseded
}

func replaceManagedBinaryFile(srcPath, dstPath string) error {
	if err := os.MkdirAll(filepath.Dir(dstPath), 0o700); err != nil {
		return err
	}
	if err := os.Rename(srcPath, dstPath); err == nil {
		return nil
	}
	// Windows rename-aside fallback when destination is transiently held or rename over existing fails.
	oldPath := dstPath + ".old"
	_ = os.Remove(oldPath)
	movedOld := false
	if _, statErr := os.Stat(dstPath); statErr == nil {
		if rerr := os.Rename(dstPath, oldPath); rerr == nil {
			movedOld = true
		}
	}
	if err := os.Rename(srcPath, dstPath); err == nil {
		if movedOld {
			_ = os.Remove(oldPath)
		}
		return nil
	}
	// Cross-device fallback: copy to sibling temp file and rename.
	in, err := os.Open(srcPath)
	if err != nil {
		if movedOld {
			_ = os.Rename(oldPath, dstPath)
		}
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(dstPath), "sing-box-swap-*.tmp")
	if err != nil {
		_ = in.Close()
		if movedOld {
			_ = os.Rename(oldPath, dstPath)
		}
		return err
	}
	tmpPath := tmp.Name()
	_, copyErr := io.Copy(tmp, in)
	_ = in.Close()
	syncErr := tmp.Sync()
	closeErr := tmp.Close()
	if copyErr != nil || syncErr != nil || closeErr != nil {
		_ = os.Remove(tmpPath)
		if movedOld {
			_ = os.Rename(oldPath, dstPath)
		}
		if copyErr != nil {
			return copyErr
		}
		if syncErr != nil {
			return syncErr
		}
		return closeErr
	}
	_ = os.Chmod(tmpPath, 0o755)
	if err := os.Rename(tmpPath, dstPath); err != nil {
		_ = os.Remove(tmpPath)
		if movedOld {
			_ = os.Rename(oldPath, dstPath)
		}
		return err
	}
	if movedOld {
		_ = os.Remove(oldPath)
	}
	_ = os.Remove(srcPath)
	return nil
}

// DownloadKernel downloads and SHA-256 verifies the official sing-box binary with cancelable progress events.
// Downloads and verifies into a staging directory BEFORE stopping the running Sidecar, and serializes
// kernel installation under kernelMu so concurrent downloads never race on Windows binary swap.
func (s *ProxyService) DownloadKernel(version, mirrorURL string) (ProxyRuntimeStatusDTO, error) {
	ctx, cancel := s.opContext(5 * time.Minute)
	defer cancel()
	return s.downloadKernelInternal(ctx, version, mirrorURL, true)
}

func (s *ProxyService) downloadKernelInternal(parentCtx context.Context, version, mirrorURL string, restartIfRunning bool) (ProxyRuntimeStatusDTO, error) {
	if s == nil || s.deps == nil || s.deps.Proxy == nil {
		return ProxyRuntimeStatusDTO{}, errors.New("proxy runtime unavailable")
	}
	if parentCtx == nil {
		parentCtx = context.Background()
	}
	ver := strings.TrimSpace(version)
	savedMirror := strings.TrimSpace(s.localProxySettings().MirrorURL)
	mirror := strings.TrimSpace(mirrorURL)
	var fallbackMirrors []string
	if mirror == "" {
		mirror = savedMirror
	} else if savedMirror != "" && !strings.EqualFold(savedMirror, mirror) {
		fallbackMirrors = []string{savedMirror}
	}

	ctx, cancel := context.WithCancel(parentCtx)
	myDone := make(chan struct{})

	s.dlMu.Lock()
	prevCancel := s.dlCancel
	prevDone := s.dlDone
	s.dlSeq++
	mySeq := s.dlSeq
	s.dlCancel = cancel
	s.dlDone = myDone
	s.dlMu.Unlock()

	if prevCancel != nil {
		prevCancel()
	}
	if prevDone != nil {
		<-prevDone
	}

	defer func() {
		cancel()
		s.dlMu.Lock()
		if s.dlSeq == mySeq {
			s.dlCancel = nil
			s.dlDone = nil
		}
		s.dlMu.Unlock()
		close(myDone)
	}()

	s.kernelMu.Lock()
	defer s.kernelMu.Unlock()

	if s.isDownloadSuperseded(mySeq) || ctx.Err() != nil {
		return s.enrichStatus(context.Background(), s.deps.Proxy.Status()), context.Canceled
	}

	emitProgress := func(p KernelDownloadProgressDTO) {
		if s.deps != nil && !s.isDownloadSuperseded(mySeq) {
			s.deps.Emit(EventProxyKernelProgress, p)
		}
	}

	emitProgress(KernelDownloadProgressDTO{
		Active:  true,
		Percent: 0,
		Stage:   "downloading",
		Version: ver,
	})

	// Stage download + SHA-256 verification + extraction BEFORE stopping the running Sidecar!
	managedPath := probe.ManagedSingBoxPath(s.effectiveDataDir())
	if err := os.MkdirAll(filepath.Dir(managedPath), 0o700); err != nil {
		scrubbedErr := s.deps.scrubErr(err)
		emitProgress(KernelDownloadProgressDTO{
			Active:  false,
			Stage:   "error",
			Version: ver,
			Error:   scrubbedErr.Error(),
		})
		return s.enrichStatus(context.Background(), s.deps.Proxy.Status()), scrubbedErr
	}
	stageDir, err := os.MkdirTemp(filepath.Dir(managedPath), ".rh-singbox-stage-*")
	if err != nil {
		scrubbedErr := s.deps.scrubErr(err)
		emitProgress(KernelDownloadProgressDTO{
			Active:  false,
			Stage:   "error",
			Version: ver,
			Error:   scrubbedErr.Error(),
		})
		return s.enrichStatus(context.Background(), s.deps.Proxy.Status()), scrubbedErr
	}
	defer func() { _ = os.RemoveAll(stageDir) }()

	var lastEmit time.Time
	info, err := probe.DownloadManagedSingBoxWithOptions(ctx, probe.DownloadManagedSingBoxOptions{
		DataDir:            stageDir,
		Version:            ver,
		MirrorURL:          mirror,
		FallbackMirrorURLs: fallbackMirrors,
		ProgressFn: func(downloaded, total int64) {
			now := time.Now()
			pct := 0
			if total > 0 {
				pct = int((downloaded * 97) / total)
				if pct > 97 {
					pct = 97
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
		if s.isDownloadSuperseded(mySeq) {
			// Superseded by a newer DownloadKernel call: suppress "cancelled" emit & stale restart.
			return s.enrichStatus(context.Background(), s.deps.Proxy.Status()), context.Canceled
		}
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
		return s.enrichStatus(context.Background(), s.deps.Proxy.Status()), scrubbedErr
	}

	if s.isDownloadSuperseded(mySeq) || ctx.Err() != nil {
		return s.enrichStatus(context.Background(), s.deps.Proxy.Status()), context.Canceled
	}

	emitProgress(KernelDownloadProgressDTO{
		Active:  true,
		Percent: 98,
		Stage:   "verifying",
		Version: info.Version,
	})
	emitProgress(KernelDownloadProgressDTO{
		Active:  true,
		Percent: 99,
		Stage:   "extracting",
		Version: info.Version,
	})

	// Stop Sidecar only right before swapping the binary on disk, preserving Mode & SystemProxyEnabled.
	wasRunning := false
	wasSysProxy := false
	wasMode := ""
	if s.deps.Proxy.IsRunningOrStarting() {
		curSt := s.deps.Proxy.Status()
		wasRunning = true
		wasSysProxy = curSt.SystemProxyEnabled
		wasMode = curSt.Mode
		_, _ = s.deps.Proxy.Stop(context.Background())
	}

	if err := replaceManagedBinaryFile(info.Path, managedPath); err != nil {
		scrubbedErr := s.deps.scrubErr(fmt.Errorf("install managed sing-box: %w", err))
		emitProgress(KernelDownloadProgressDTO{
			Active:  false,
			Stage:   "error",
			Version: info.Version,
			Error:   scrubbedErr.Error(),
		})
		if restartIfRunning && wasRunning && !s.isDownloadSuperseded(mySeq) {
			_, _ = s.Start(ProxyStartRequest{Mode: wasMode, SystemProxy: &wasSysProxy})
		}
		return s.enrichStatus(context.Background(), s.deps.Proxy.Status()), scrubbedErr
	}

	// Preserve staged wintun.dll (downloaded alongside sing-box on Windows Slim installs)
	// before stageDir is cleaned up.
	stagedWintun := filepath.Join(filepath.Dir(info.Path), "wintun.dll")
	if st, serr := os.Stat(stagedWintun); serr == nil && !st.IsDir() && st.Size() > 0 {
		dstWintun := filepath.Join(filepath.Dir(managedPath), "wintun.dll")
		_ = replaceManagedBinaryFile(stagedWintun, dstWintun)
	}

	s.syncManagerKernelInfo(s.localProxySettings().CustomBinPath)

	emitProgress(KernelDownloadProgressDTO{
		Active:  false,
		Percent: 100,
		Stage:   "done",
		Version: info.Version,
	})
	if s.deps.Logs != nil {
		s.deps.Logs.Publish(CategorySystem, "info", "proxy.kernel", fmt.Sprintf("Installed managed sing-box kernel v%s (%s)", info.Version, managedPath), map[string]any{
			"version": info.Version,
			"path":    managedPath,
			"sha256":  info.SHA256,
		})
	}

	if restartIfRunning && wasRunning && !s.isDownloadSuperseded(mySeq) {
		return s.Start(ProxyStartRequest{Mode: wasMode, SystemProxy: &wasSysProxy})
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
	s.kernelMu.Lock()
	defer s.kernelMu.Unlock()

	ctx, cancel := s.opContext(30 * time.Second)
	defer cancel()

	wasRunning := false
	wasSysProxy := false
	wasMode := ""
	if s.deps.Proxy.IsRunningOrStarting() {
		curSt := s.deps.Proxy.Status()
		wasRunning = true
		wasSysProxy = curSt.SystemProxyEnabled
		wasMode = curSt.Mode
		_, _ = s.deps.Proxy.Stop(context.Background())
	}

	info, err := probe.ImportLocalSingBoxBinary(ctx, s.effectiveDataDir(), strings.TrimSpace(srcPath))
	if err != nil {
		if wasRunning {
			_, _ = s.Start(ProxyStartRequest{Mode: wasMode, SystemProxy: &wasSysProxy})
		}
		return s.enrichStatus(ctx, s.deps.Proxy.Status()), s.deps.scrubErr(err)
	}

	s.syncManagerKernelInfo(s.localProxySettings().CustomBinPath)

	if s.deps.Logs != nil {
		s.deps.Logs.Publish(CategorySystem, "info", "proxy.kernel", fmt.Sprintf("Imported local sing-box kernel v%s", info.Version), map[string]any{
			"version": info.Version,
			"path":    info.Path,
			"sha256":  info.SHA256,
		})
	}

	if wasRunning {
		return s.Start(ProxyStartRequest{Mode: wasMode, SystemProxy: &wasSysProxy})
	}
	enriched := s.enrichStatus(ctx, s.deps.Proxy.Status())
	s.deps.Emit(proxy.EventProxyStatus, enriched)
	return enriched, nil
}

// ClearKernelCache removes sing-box cache.db and cached .srs rule-sets while keeping crash backups.
// If Sidecar is running or starting, stops it first so Windows releases cache.db locks, then restarts
// with preserved Mode and SystemProxyEnabled.
func (s *ProxyService) ClearKernelCache() error {
	if s == nil || s.deps == nil {
		return errors.New("proxy service unavailable")
	}
	s.kernelMu.Lock()
	defer s.kernelMu.Unlock()

	cacheDir := strings.TrimSpace(s.deps.Paths.CacheDir)
	if cacheDir == "" {
		cacheDir = filepath.Join(s.deps.Paths.HomeDir, "cache")
	}

	wasRunning := false
	wasSysProxy := false
	wasMode := ""
	if s.deps.Proxy != nil && s.deps.Proxy.IsRunningOrStarting() {
		curSt := s.deps.Proxy.Status()
		wasRunning = true
		wasSysProxy = curSt.SystemProxyEnabled
		wasMode = curSt.Mode
		_, _ = s.deps.Proxy.Stop(context.Background())
	}

	clearErr := probe.ClearSingBoxCache(cacheDir)

	if wasRunning {
		if _, rerr := s.Start(ProxyStartRequest{Mode: wasMode, SystemProxy: &wasSysProxy}); rerr != nil && clearErr == nil {
			clearErr = rerr
		}
	}
	return s.deps.scrubErr(clearErr)
}

// PickLocalFile opens the desktop file picker with an optional title (or returns "" in headless HTTP mode).
func (s *ProxyService) PickLocalFile(title string) (string, error) {
	if s == nil || s.deps == nil {
		return "", nil
	}
	p, err := s.deps.PickLocalPathWithTitle("file", title)
	return p, s.deps.scrubErr(err)
}

// scheduleAntiLoopReload debounces Sidecar reloads when VPS hosts or Probe Hub domains change,
// diffing fresh Anti-Loop targets against last applied targets so unchanged host events never restart Sidecar.
func (s *ProxyService) scheduleAntiLoopReload() {
	if s == nil || s.deps == nil || s.deps.Proxy == nil {
		return
	}
	s.invalidateAntiLoopCache()
	if !s.deps.Proxy.IsRunning() || s.deps.isClosing() {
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

		if s.deps == nil || s.deps.Proxy == nil || s.deps.isClosing() || !s.deps.Proxy.IsRunning() {
			return
		}
		if s.deps.FlowSvc != nil && s.deps.FlowSvc.ActiveCount() > 0 {
			s.scheduleAntiLoopReload()
			return
		}
		s.deps.goBackground(func(bgCtx context.Context) {
			if bgCtx.Err() != nil || !s.deps.Proxy.IsRunning() {
				return
			}
			if s.deps.FlowSvc != nil && s.deps.FlowSvc.ActiveCount() > 0 {
				s.scheduleAntiLoopReload()
				return
			}
			// Diff fresh Anti-Loop CIDRs & Domains against last applied set before reloading!
			fresh := collectAntiLoopTargets(bgCtx, s.deps)
			if !s.antiLoopTargetsChanged(fresh) {
				return
			}
			if _, _, err := s.reloadIfRunning(bgCtx); err != nil && s.deps.Logs != nil {
				s.deps.Logs.Publish(CategorySystem, "warn", "proxy.antiloop", "Debounced Anti-Loop reload failed: "+s.deps.scrubErr(err).Error(), nil)
			}
		})
	})
}

func (s *ProxyService) cancelReloadTimer() {
	if s == nil {
		return
	}
	s.reloadMu.Lock()
	if s.reloadTimer != nil {
		s.reloadTimer.Stop()
		s.reloadTimer = nil
	}
	s.reloadGen++
	s.reloadMu.Unlock()
}

func (s *ProxyService) cancelPendingAutoRestore() {
	if s == nil {
		return
	}
	s.autoRestoreMu.Lock()
	s.autoRestoreCancelled = true
	cancel := s.autoRestoreCancel
	s.autoRestoreCancel = nil
	s.autoRestoreMu.Unlock()
	if cancel != nil {
		cancel()
	}
}

func (s *ProxyService) cancelBackgroundTimers() {
	if s == nil {
		return
	}
	_ = s.CancelKernelDownload()
	s.cancelPendingAutoRestore()
	s.cancelReloadTimer()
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
		arCtx, arCancel := context.WithCancel(bgCtx)
		s.autoRestoreMu.Lock()
		if s.autoRestoreCancelled || bgCtx.Err() != nil {
			s.autoRestoreMu.Unlock()
			arCancel()
			return
		}
		s.autoRestoreCancel = arCancel
		s.autoRestoreMu.Unlock()
		defer func() {
			arCancel()
			s.autoRestoreMu.Lock()
			s.autoRestoreCancel = nil
			s.autoRestoreMu.Unlock()
		}()

		curLP := s.localProxySettings()
		if !curLP.AutoRestore || !curLP.LastRunning || arCtx.Err() != nil {
			return
		}
		sysProxy := curLP.LastSystemProxy
		if _, _, err := s.startWithContext(arCtx, ProxyStartRequest{
			SourceKind:  curLP.ActiveSourceKind,
			ProfileID:   curLP.ActiveProfileID,
			Mode:        curLP.LastMode,
			SystemProxy: &sysProxy,
		}); err != nil && !errors.Is(err, context.Canceled) && s.deps.Logs != nil {
			s.deps.Logs.Publish(CategorySystem, "warn", "proxy.autorestore", "Auto-restore local proxy skipped: "+s.deps.scrubErr(err).Error(), nil)
		}
	})
}

// startRemoteProfileAutoUpdater launches a background loop tracked in deps.bgWG that periodically
// checks remote profiles with AutoUpdate enabled and refreshes any profile whose interval has elapsed.
func (s *ProxyService) startRemoteProfileAutoUpdater() {
	if s == nil || s.deps == nil || s.deps.Proxy == nil {
		return
	}
	s.deps.goBackground(func(bgCtx context.Context) {
		tickInterval := remoteProfileAutoUpdateTick
		if tickInterval <= 0 {
			tickInterval = time.Minute
		}
		ticker := time.NewTicker(tickInterval)
		defer ticker.Stop()
		for {
			select {
			case <-bgCtx.Done():
				return
			case <-ticker.C:
				s.runDueRemoteProfileUpdates(bgCtx)
				s.runDueBuiltinProfileUpdates(bgCtx)
			}
		}
	})
}

func (s *ProxyService) runDueRemoteProfileUpdates(ctx context.Context) int {
	if s == nil || s.deps == nil || s.deps.Proxy == nil || s.deps.isClosing() {
		return 0
	}
	if ctx != nil && ctx.Err() != nil {
		return 0
	}
	profiles, err := s.deps.Proxy.ListExternalProfiles()
	if err != nil || len(profiles) == 0 {
		return 0
	}

	now := time.Now().UTC()
	updatedCount := 0
	for _, p := range profiles {
		if ctx != nil && ctx.Err() != nil {
			break
		}
		if p.Type != proxy.ProfileTypeRemote || !p.AutoUpdate || strings.TrimSpace(p.RemoteURL) == "" {
			continue
		}
		interval := time.Duration(proxy.NormalizeAutoUpdateIntervalMinutes(p.AutoUpdateIntervalMinutes)) * time.Minute

		var baseline time.Time
		if ts := strings.TrimSpace(p.LastUpdated); ts != "" {
			if parsed, perr := time.Parse(time.RFC3339, ts); perr == nil {
				baseline = parsed
			}
		}
		s.autoUpdateMu.Lock()
		if lastAttempt, ok := s.remoteLastAttempts[p.ID]; ok && lastAttempt.After(baseline) {
			baseline = lastAttempt
		}
		if !baseline.IsZero() && now.Sub(baseline) < interval {
			s.autoUpdateMu.Unlock()
			continue
		}
		s.remoteLastAttempts[p.ID] = now
		s.autoUpdateMu.Unlock()

		refCtx, cancel := context.WithTimeout(ctx, remoteProfileTimeout)
		_, rerr := s.refreshRemoteProfileWithContext(refCtx, p.ID)
		cancel()
		if rerr != nil {
			if !errors.Is(rerr, context.Canceled) && s.deps.Logs != nil {
				s.deps.Logs.Publish(CategorySystem, "warn", "proxy.autoupdate", fmt.Sprintf("Auto-update remote profile %q failed: %s", p.Name, s.deps.scrubErr(rerr).Error()), nil)
			}
			continue
		}
		updatedCount++
	}
	return updatedCount
}

func (s *ProxyService) runDueBuiltinProfileUpdates(ctx context.Context) int {
	if s == nil || s.deps == nil || s.deps.Proxy == nil || s.deps.Store == nil || s.deps.Subscription == nil || s.deps.isClosing() {
		return 0
	}
	if ctx != nil && ctx.Err() != nil {
		return 0
	}
	metas, err := s.deps.Proxy.ListBuiltinProfileMetas()
	if err != nil || len(metas) == 0 {
		return 0
	}

	now := time.Now().UTC()
	updatedCount := 0
	for _, meta := range metas {
		if ctx != nil && ctx.Err() != nil {
			break
		}
		if !meta.AutoUpdate || strings.TrimSpace(meta.ProfileID) == "" {
			continue
		}
		rec, gerr := s.deps.Store.GetSubscriptionProfile(ctx, meta.ProfileID)
		if gerr != nil {
			continue
		}
		// Only auto-refresh when a newer published version exists; draft edits never trigger auto-refresh.
		if rec.PublishVersion <= meta.LoadedVersion {
			continue
		}
		interval := time.Duration(proxy.NormalizeAutoUpdateIntervalMinutes(meta.AutoUpdateIntervalMinutes)) * time.Minute
		var baseline time.Time
		if ts := strings.TrimSpace(meta.LastUpdated); ts != "" {
			if parsed, perr := time.Parse(time.RFC3339, ts); perr == nil {
				baseline = parsed
			}
		}
		attemptKey := "builtin:" + meta.ProfileID
		s.autoUpdateMu.Lock()
		if lastAttempt, ok := s.remoteLastAttempts[attemptKey]; ok && lastAttempt.After(baseline) {
			baseline = lastAttempt
		}
		if !baseline.IsZero() && now.Sub(baseline) < interval {
			s.autoUpdateMu.Unlock()
			continue
		}
		s.remoteLastAttempts[attemptKey] = now
		s.autoUpdateMu.Unlock()

		refCtx, cancel := context.WithTimeout(ctx, proxyStartRPCTimeout)
		_, rerr := s.refreshBuiltinProfileWithContext(refCtx, meta.ProfileID)
		cancel()
		if rerr != nil {
			if !errors.Is(rerr, context.Canceled) && s.deps.Logs != nil {
				s.deps.Logs.Publish(CategorySystem, "warn", "proxy.builtin_autoupdate", fmt.Sprintf("Auto-update built-in profile %q failed: %s", rec.Name, s.deps.scrubErr(rerr).Error()), nil)
			}
			continue
		}
		updatedCount++
	}
	return updatedCount
}
