package app

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"net/http"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf16"

	"routehelm/internal/proxy"

	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"
)

func init() {
	application.RegisterEvent[any]("logs:entry")
	application.RegisterEvent[any]("settings:updated")
	application.RegisterEvent[any]("settings:preview")
	application.RegisterEvent[any]("settings:hitl_required")
	application.RegisterEvent[any]("setup:updated")
	application.RegisterEvent[any]("vault:updated")
	application.RegisterEvent[any]("i18n:updated")
	application.RegisterEvent[any]("shell:updated")
	application.RegisterEvent[any]("shell:minimized_to_tray")
	application.RegisterEvent[any]("vps:updated")
	application.RegisterEvent[any]("agent:secret_prompt")
	application.RegisterEvent[any]("agent:ui_nav")
	application.RegisterEvent[any]("ssh:data")
	application.RegisterEvent[any]("ssh:state")
	application.RegisterEvent[any]("sftp:progress")
	application.RegisterEvent[any]("probe:updated")
	application.RegisterEvent[any]("probe:telemetry")
	application.RegisterEvent[any]("agent:stream")
	application.RegisterEvent[any]("agent:session")
	application.RegisterEvent[any]("agent:session_updated")
	application.RegisterEvent[any]("agent:hitl")
	application.RegisterEvent[any]("agent:providers")
	application.RegisterEvent[any]("subscription:updated")
	application.RegisterEvent[any]("subscription:published")
	application.RegisterEvent[any]("updater:event")
	application.RegisterEvent[any]("shell:quit_blocked")
	application.RegisterEvent[any]("flow:updated")
	application.RegisterEvent[any]("flow:run")
	application.RegisterEvent[any]("flow:step")
	application.RegisterEvent[any]("flow:step_log")
	application.RegisterEvent[any]("flow:artifact")
	application.RegisterEvent[any]("flow:cron_skipped")
	application.RegisterEvent[any]("proxy:status")
	application.RegisterEvent[any]("proxy:traffic")
	application.RegisterEvent[any]("proxy:memory")
	application.RegisterEvent[any]("proxy:log")
	application.RegisterEvent[any]("proxy:connections")
	application.RegisterEvent[any]("proxy:kernel_progress")
	application.RegisterEvent[any]("proxy:tun_privilege_required")
	application.RegisterEvent[any]("speedtest:progress")
	application.RegisterEvent[any]("speedtest:queue")
	application.RegisterEvent[any]("routetrace:progress")
}

type trayMenuLabels struct {
	OpenWindow     string
	ProxyRunning   string
	ProxyStopped   string
	ProxyStart     string
	ProxyStop      string
	SystemProxy    string
	SystemProxyOn  string
	SystemProxyOff string
	TunMode        string
	TunOn          string
	TunOff         string
	TunPending     string
	ServiceReady   string
	ServiceTag     string
	RoutingMode    string
	ModeRule       string
	ModeGlobal     string
	ModeDirect     string
	Quit           string
}

type trayProxySnapshot struct {
	Running            bool
	SystemProxyEnabled bool
	TunEnabled         bool
	TunMode            string
	TunStack           string
	TunInterface       string
	RunningViaService  bool
	ServiceInstalled   bool
	ServiceRunning     bool
	Mode               string
	MixedListen        string
	ActiveProfileName  string
	ModeList           []string
}

func trayModeLabel(mode string, labels trayMenuLabels) string {
	switch strings.ToLower(strings.TrimSpace(mode)) {
	case "rule":
		return labels.ModeRule
	case "global":
		return labels.ModeGlobal
	case "direct":
		return labels.ModeDirect
	default:
		return strings.TrimSpace(mode)
	}
}

func resolveTrayMenuLabels(deps *Deps) (string, trayMenuLabels) {
	locale := "zh-CN"
	if deps != nil && deps.Config != nil {
		if loc := strings.TrimSpace(deps.Config.Get().UI.Locale); loc != "" {
			locale = loc
		}
	}
	isZh := strings.HasPrefix(strings.ToLower(locale), "zh")
	labels := trayMenuLabels{
		OpenWindow:     "Open RouteHelm",
		ProxyRunning:   "Proxy Running",
		ProxyStopped:   "Proxy Stopped",
		ProxyStart:     "Start Local Proxy",
		ProxyStop:      "Stop Local Proxy",
		SystemProxy:    "System Proxy",
		SystemProxyOn:  "System Proxy: ON",
		SystemProxyOff: "System Proxy: OFF",
		TunMode:        "TUN Mode",
		TunOn:          "TUN Mode: ON",
		TunOff:         "TUN Mode: OFF",
		TunPending:     "TUN Mode: Pending",
		ServiceReady:   "Core Service Ready",
		ServiceTag:     "Service",
		RoutingMode:    "Routing Mode",
		ModeRule:       "Mode: Rule",
		ModeGlobal:     "Mode: Global",
		ModeDirect:     "Mode: Direct",
		Quit:           "Quit RouteHelm",
	}
	if isZh {
		labels = trayMenuLabels{
			OpenWindow:     "打开主窗口",
			ProxyRunning:   "代理运行中",
			ProxyStopped:   "代理已停止",
			ProxyStart:     "启动本机代理",
			ProxyStop:      "停止本机代理",
			SystemProxy:    "系统代理",
			SystemProxyOn:  "系统代理：已开启",
			SystemProxyOff: "系统代理：已关闭",
			TunMode:        "TUN 模式",
			TunOn:          "TUN 模式：已开启",
			TunOff:         "TUN 模式：已关闭",
			TunPending:     "TUN 模式：待启动",
			ServiceReady:   "核心服务已就绪",
			ServiceTag:     "服务",
			RoutingMode:    "路由模式",
			ModeRule:       "规则模式 (Rule)",
			ModeGlobal:     "全局模式 (Global)",
			ModeDirect:     "直连模式 (Direct)",
			Quit:           "退出 RouteHelm",
		}
	}
	if deps != nil && deps.I18n != nil {
		lookup := func(key string) string {
			if v, ok := deps.I18n.Lookup(locale, key); ok {
				return strings.TrimSpace(v)
			}
			return ""
		}
		if v := lookup("core.tray.openWindow"); v != "" {
			labels.OpenWindow = v
		}
		if v := lookup("core.tray.proxyRunning"); v != "" {
			labels.ProxyRunning = v
		}
		if v := lookup("core.tray.proxyStopped"); v != "" {
			labels.ProxyStopped = v
		}
		if v := lookup("core.tray.proxyStart"); v != "" {
			labels.ProxyStart = v
		}
		if v := lookup("core.tray.proxyStop"); v != "" {
			labels.ProxyStop = v
		}
		if v := lookup("core.tray.systemProxy"); v != "" {
			labels.SystemProxy = v
		}
		if v := lookup("core.tray.systemProxyOn"); v != "" {
			labels.SystemProxyOn = v
		}
		if v := lookup("core.tray.systemProxyOff"); v != "" {
			labels.SystemProxyOff = v
		}
		if v := lookup("core.tray.tunMode"); v != "" {
			labels.TunMode = v
		}
		if v := lookup("core.tray.tunOn"); v != "" {
			labels.TunOn = v
		}
		if v := lookup("core.tray.tunOff"); v != "" {
			labels.TunOff = v
		}
		if v := lookup("core.tray.tunPending"); v != "" {
			labels.TunPending = v
		}
		if v := lookup("core.tray.serviceReady"); v != "" {
			labels.ServiceReady = v
		}
		if v := lookup("core.tray.serviceTag"); v != "" {
			labels.ServiceTag = v
		}
		if v := lookup("core.tray.routingMode"); v != "" {
			labels.RoutingMode = v
		}
		if v := lookup("core.tray.modeRule"); v != "" {
			labels.ModeRule = v
		}
		if v := lookup("core.tray.modeGlobal"); v != "" {
			labels.ModeGlobal = v
		}
		if v := lookup("core.tray.modeDirect"); v != "" {
			labels.ModeDirect = v
		}
		if v := lookup("core.tray.quit"); v != "" {
			labels.Quit = v
		}
	}
	return locale, labels
}

func resolveTrayProxySnapshot(deps *Deps) trayProxySnapshot {
	snap := trayProxySnapshot{
		TunMode:     proxy.TunModeDisabled,
		Mode:        proxy.ModeRule,
		MixedListen: net.JoinHostPort(proxy.DefaultMixedHost, strconv.Itoa(proxy.DefaultMixedPort)),
	}
	if deps != nil && deps.Config != nil {
		lp := deps.Config.Get().LocalProxy
		host := enforceLocalProxyMixedHost(lp.MixedHost, lp.AllowLAN)
		port := lp.MixedPort
		if port <= 0 {
			port = proxy.DefaultMixedPort
		}
		snap.MixedListen = net.JoinHostPort(host, strconv.Itoa(port))
		if strings.TrimSpace(lp.LastMode) != "" {
			snap.Mode = strings.TrimSpace(lp.LastMode)
		}
		if tm := strings.TrimSpace(lp.TunMode); tm != "" {
			if strings.EqualFold(tm, proxy.TunModeReserved) {
				snap.TunMode = proxy.TunModeDisabled
			} else {
				snap.TunMode = tm
			}
		}
		snap.TunStack = strings.TrimSpace(lp.TunStack)
		snap.TunInterface = strings.TrimSpace(lp.TunInterfaceName)
	}
	if deps != nil && deps.Proxy != nil {
		ps := deps.Proxy.Status()
		snap.Running = ps.Running
		snap.SystemProxyEnabled = ps.SystemProxyEnabled
		if strings.TrimSpace(ps.Mode) != "" {
			snap.Mode = strings.TrimSpace(ps.Mode)
		}
		if strings.TrimSpace(ps.MixedListen) != "" {
			snap.MixedListen = strings.TrimSpace(ps.MixedListen)
		}
		if strings.TrimSpace(ps.ActiveProfileName) != "" {
			snap.ActiveProfileName = strings.TrimSpace(ps.ActiveProfileName)
		}
		if ps.Running {
			snap.TunEnabled = ps.TunEnabled
			if strings.TrimSpace(ps.TunMode) != "" {
				snap.TunMode = strings.TrimSpace(ps.TunMode)
			}
			if strings.TrimSpace(ps.TunStack) != "" {
				snap.TunStack = strings.TrimSpace(ps.TunStack)
			}
			if strings.TrimSpace(ps.TunInterface) != "" {
				snap.TunInterface = strings.TrimSpace(ps.TunInterface)
			}
			snap.RunningViaService = ps.RunningViaService
			if len(ps.ModeList) > 1 {
				snap.ModeList = append([]string(nil), ps.ModeList...)
			}
		} else {
			snap.TunEnabled = false
			snap.RunningViaService = false
		}
		if ps.ServiceInstalled || ps.ServiceRunning {
			snap.ServiceInstalled = ps.ServiceInstalled
			snap.ServiceRunning = ps.ServiceRunning
		}
	}
	if deps != nil && deps.ProxySvc != nil {
		if svc, valid := deps.ProxySvc.peekCachedCoreServiceStatus(); valid {
			snap.ServiceInstalled = svc.Installed
			snap.ServiceRunning = svc.Running
		}
	}
	if snap.RunningViaService {
		snap.ServiceInstalled = true
		snap.ServiceRunning = true
	}
	return snap
}

func truncateRunes(s string, maxRunes int) string {
	s = strings.TrimSpace(s)
	if maxRunes <= 0 {
		return ""
	}
	runes := []rune(s)
	if len(runes) <= maxRunes {
		return s
	}
	if maxRunes == 1 {
		return "…"
	}
	return string(runes[:maxRunes-1]) + "…"
}

func clampTrayTooltip(s string, maxUTF16 int) string {
	if maxUTF16 <= 0 || len(utf16.Encode([]rune(s))) <= maxUTF16 {
		return s
	}
	runes := []rune(s)
	for len(runes) > 0 && len(utf16.Encode(runes))+1 > maxUTF16 {
		runes = runes[:len(runes)-1]
	}
	return string(runes) + "…"
}

func buildTrayProxyStatusLabel(snap trayProxySnapshot, labels trayMenuLabels) string {
	if snap.Running {
		parts := []string{snap.MixedListen}
		if snap.TunEnabled {
			if snap.RunningViaService && strings.TrimSpace(labels.ServiceTag) != "" {
				parts = append(parts, fmt.Sprintf("TUN·%s", labels.ServiceTag))
			} else {
				parts = append(parts, "TUN")
			}
		}
		label := fmt.Sprintf("● %s (%s)", labels.ProxyRunning, strings.Join(parts, " · "))
		if profile := truncateRunes(snap.ActiveProfileName, 20); profile != "" {
			label += " · " + profile
		}
		return label
	}
	label := fmt.Sprintf("○ %s", labels.ProxyStopped)
	if snap.ServiceRunning && strings.TrimSpace(labels.ServiceReady) != "" {
		label += " · " + labels.ServiceReady
	}
	return label
}

func buildTrayTunLabel(snap trayProxySnapshot, labels trayMenuLabels) string {
	if snap.Running && snap.TunEnabled {
		if stack := strings.TrimSpace(snap.TunStack); stack != "" {
			return fmt.Sprintf("✓ %s (%s)", labels.TunOn, stack)
		}
		return "✓ " + labels.TunOn
	}
	if !snap.Running && strings.EqualFold(strings.TrimSpace(snap.TunMode), proxy.TunModeEnabled) {
		return labels.TunPending
	}
	return labels.TunOff
}

func buildTrayTunCheckboxLabel(snap trayProxySnapshot, labels trayMenuLabels) (string, bool) {
	if snap.Running && snap.TunEnabled {
		if stack := strings.TrimSpace(snap.TunStack); stack != "" {
			return fmt.Sprintf("%s (%s)", labels.TunMode, stack), true
		}
		return labels.TunMode, true
	}
	if !snap.Running && strings.EqualFold(strings.TrimSpace(snap.TunMode), proxy.TunModeEnabled) {
		return labels.TunPending, false
	}
	return labels.TunMode, false
}

func trayMenuModes(snap trayProxySnapshot) []string {
	if len(snap.ModeList) > 1 {
		return snap.ModeList
	}
	return []string{proxy.ModeRule, proxy.ModeGlobal, proxy.ModeDirect}
}

func buildTrayMenuSignature(locale string, labels trayMenuLabels, snap trayProxySnapshot) string {
	return fmt.Sprintf(
		"%s|%s|%s|%s|%s|%s|%s|%s|%s|%s|%s|%s|%s|%s|%s|%s|%s|%s|%s|%s|%v|%v|%v|%s|%s|%s|%v|%v|%v|%s|%s|%s|%s",
		locale,
		labels.OpenWindow, labels.ProxyRunning, labels.ProxyStopped,
		labels.ProxyStart, labels.ProxyStop,
		labels.SystemProxy, labels.SystemProxyOn, labels.SystemProxyOff,
		labels.TunMode, labels.TunOn, labels.TunOff, labels.TunPending,
		labels.ServiceReady, labels.ServiceTag,
		labels.RoutingMode,
		labels.ModeRule, labels.ModeGlobal, labels.ModeDirect,
		labels.Quit,
		snap.Running, snap.SystemProxyEnabled, snap.TunEnabled,
		snap.TunMode, snap.TunStack, snap.TunInterface,
		snap.RunningViaService, snap.ServiceInstalled, snap.ServiceRunning,
		snap.Mode, snap.MixedListen, snap.ActiveProfileName, strings.Join(snap.ModeList, ","),
	)
}

type trayMenuActions struct {
	OpenRoute         func(route string)
	ToggleProxy       func(currentlyRunning bool)
	ToggleSystemProxy func(currentlyRunning, currentlyEnabled bool)
	ToggleTun         func(currentlyRunning, currentlyTunEnabled bool)
	SelectMode        func(mode string)
	Quit              func()
}

func populateTrayMenu(menu *application.Menu, labels trayMenuLabels, snap trayProxySnapshot, actions trayMenuActions) {
	if menu == nil {
		return
	}
	menu.Add(buildTrayProxyStatusLabel(snap, labels)).OnClick(func(_ *application.Context) {
		if actions.OpenRoute != nil {
			actions.OpenRoute("proxy")
		}
	})

	startStopLabel := labels.ProxyStart
	if snap.Running {
		startStopLabel = labels.ProxyStop
	}
	menu.Add(startStopLabel).OnClick(func(_ *application.Context) {
		if actions.ToggleProxy != nil {
			actions.ToggleProxy(snap.Running)
		}
	})

	menu.AddSeparator()

	menu.AddCheckbox(labels.SystemProxy, snap.SystemProxyEnabled).OnClick(func(_ *application.Context) {
		if actions.ToggleSystemProxy != nil {
			actions.ToggleSystemProxy(snap.Running, snap.SystemProxyEnabled)
		}
	})

	tunLabel, tunChecked := buildTrayTunCheckboxLabel(snap, labels)
	menu.AddCheckbox(tunLabel, tunChecked).OnClick(func(_ *application.Context) {
		if actions.ToggleTun != nil {
			actions.ToggleTun(snap.Running, snap.TunEnabled)
		}
	})

	modeSub := menu.AddSubmenu(labels.RoutingMode)
	for _, mVal := range trayMenuModes(snap) {
		target := mVal
		modeSub.AddRadio(trayModeLabel(target, labels), strings.EqualFold(snap.Mode, target)).OnClick(func(_ *application.Context) {
			if actions.SelectMode != nil {
				actions.SelectMode(target)
			}
		})
	}

	menu.AddSeparator()

	menu.Add(labels.OpenWindow).OnClick(func(_ *application.Context) {
		if actions.OpenRoute != nil {
			actions.OpenRoute("")
		}
	})

	menu.Add(labels.Quit).OnClick(func(_ *application.Context) {
		if actions.Quit != nil {
			actions.Quit()
		}
	})
}

func trayWindowBackgroundColour(deps *Deps) application.RGBA {
	if deps != nil && deps.Config != nil {
		if strings.EqualFold(strings.TrimSpace(deps.Config.Get().Appearance.Mode), "dark") {
			return application.NewRGB(20, 20, 19)
		}
	}
	return application.NewRGB(247, 248, 250)
}

const (
	trayToggleDedupWindow  = 120 * time.Millisecond
	trayHideReopenCooldown = 220 * time.Millisecond
)

type trayPopoverToggleGuard struct {
	lastTriggerMs atomic.Int64
	lastHideMs    atomic.Int64
}

func (g *trayPopoverToggleGuard) MarkHidden(now time.Time) {
	if g == nil {
		return
	}
	g.lastHideMs.Store(now.UnixMilli())
}

func (g *trayPopoverToggleGuard) ShouldToggle(now time.Time) bool {
	if g == nil {
		return true
	}
	nowMs := now.UnixMilli()
	if lastHide := g.lastHideMs.Load(); lastHide != 0 {
		if delta := nowMs - lastHide; delta >= 0 && delta < trayHideReopenCooldown.Milliseconds() {
			return false
		}
	}
	for {
		lastTrigger := g.lastTriggerMs.Load()
		if lastTrigger != 0 {
			if delta := nowMs - lastTrigger; delta >= 0 && delta < trayToggleDedupWindow.Milliseconds() {
				return false
			}
		}
		if g.lastTriggerMs.CompareAndSwap(lastTrigger, nowMs) {
			return true
		}
	}
}

func shouldUseNativeTrayMenuFallback(goos string) bool {
	return goos == "linux"
}

type trayPopoverWindow interface {
	Hide() application.Window
	SetBackgroundColour(colour application.RGBA) application.Window
}

type lazyTrayPopoverControllerConfig struct {
	Quitting      *atomic.Bool
	TrayVisible   *atomic.Bool
	ToggleGuard   *trayPopoverToggleGuard
	UseNativeMenu bool
	CreateWindow  func() trayPopoverWindow
	AttachAndShow func(w trayPopoverWindow)
	ToggleShown   func()
	OnVisibility  func()
	NowFn         func() time.Time
}

// lazyTrayPopoverController defers creating the hidden WebView2 tray popover window
// until the first right-click so idle startups avoid paying ~25-45 MB WebView2 RSS.
type lazyTrayPopoverController struct {
	mu            sync.Mutex
	win           trayPopoverWindow
	creating      bool
	pendingBg     *application.RGBA
	quitting      *atomic.Bool
	trayVisible   *atomic.Bool
	toggleGuard   *trayPopoverToggleGuard
	useNativeMenu bool
	createWindow  func() trayPopoverWindow
	attachAndShow func(w trayPopoverWindow)
	toggleShown   func()
	onVisibility  func()
	nowFn         func() time.Time
}

func newLazyTrayPopoverController(cfg lazyTrayPopoverControllerConfig) *lazyTrayPopoverController {
	quitting := cfg.Quitting
	if quitting == nil {
		quitting = &atomic.Bool{}
	}
	trayVisible := cfg.TrayVisible
	if trayVisible == nil {
		trayVisible = &atomic.Bool{}
	}
	toggleGuard := cfg.ToggleGuard
	if toggleGuard == nil {
		toggleGuard = &trayPopoverToggleGuard{}
	}
	nowFn := cfg.NowFn
	if nowFn == nil {
		nowFn = time.Now
	}
	return &lazyTrayPopoverController{
		quitting:      quitting,
		trayVisible:   trayVisible,
		toggleGuard:   toggleGuard,
		useNativeMenu: cfg.UseNativeMenu,
		createWindow:  cfg.CreateWindow,
		attachAndShow: cfg.AttachAndShow,
		toggleShown:   cfg.ToggleShown,
		onVisibility:  cfg.OnVisibility,
		nowFn:         nowFn,
	}
}

func (c *lazyTrayPopoverController) Created() bool {
	if c == nil {
		return false
	}
	c.mu.Lock()
	created := c.win != nil
	c.mu.Unlock()
	return created
}

func (c *lazyTrayPopoverController) OnRightClick() {
	if c == nil || c.useNativeMenu || c.quitting.Load() {
		return
	}
	if !c.toggleGuard.ShouldToggle(c.nowFn()) {
		return
	}

	c.mu.Lock()
	if c.quitting.Load() {
		c.mu.Unlock()
		return
	}
	if c.win != nil {
		c.mu.Unlock()
		if c.toggleShown != nil {
			c.toggleShown()
		}
		return
	}
	if c.creating || c.createWindow == nil {
		c.mu.Unlock()
		return
	}
	c.creating = true
	c.mu.Unlock()

	w := c.createWindow()

	c.mu.Lock()
	c.creating = false
	bg := c.pendingBg
	c.pendingBg = nil
	if w == nil || c.quitting.Load() {
		c.mu.Unlock()
		if w != nil {
			w.Hide()
		}
		return
	}
	c.win = w
	c.mu.Unlock()

	if bg != nil {
		w.SetBackgroundColour(*bg)
	}
	if c.attachAndShow != nil {
		c.attachAndShow(w)
	}
}

func (c *lazyTrayPopoverController) Hide() {
	if c == nil {
		return
	}
	c.mu.Lock()
	w := c.win
	c.mu.Unlock()
	if w != nil {
		c.toggleGuard.MarkHidden(c.nowFn())
		w.Hide()
	}
	c.trayVisible.Store(false)
	if c.onVisibility != nil {
		c.onVisibility()
	}
}

func (c *lazyTrayPopoverController) SyncBackgroundColour(colour application.RGBA) {
	if c == nil {
		return
	}
	c.mu.Lock()
	w := c.win
	if w == nil && c.creating {
		cp := colour
		c.pendingBg = &cp
	}
	c.mu.Unlock()
	if w != nil {
		w.SetBackgroundColour(colour)
	}
}

func (c *lazyTrayPopoverController) Shutdown() {
	if c == nil {
		return
	}
	c.quitting.Store(true)
	c.Hide()
}

func trayPopoverWindowOptions(deps *Deps) application.WebviewWindowOptions {
	return application.WebviewWindowOptions{
		Name:                       "routehelm-tray",
		Title:                      "RouteHelm Tray",
		URL:                        "/?view=tray",
		Width:                      280,
		Height:                     316,
		Frameless:                  true,
		AlwaysOnTop:                true,
		DisableResize:              true,
		Hidden:                     true,
		HideOnFocusLost:            true,
		HideOnEscape:               true,
		DefaultContextMenuDisabled: true,
		BackgroundColour:           trayWindowBackgroundColour(deps),
		Windows: application.WindowsWindow{
			HiddenOnTaskbar: true,
		},
		Mac: application.MacWindow{
			WindowLevel: application.MacWindowLevelPopUpMenu,
			CollectionBehavior: application.MacWindowCollectionBehaviorCanJoinAllSpaces |
				application.MacWindowCollectionBehaviorTransient |
				application.MacWindowCollectionBehaviorIgnoresCycle |
				application.MacWindowCollectionBehaviorFullScreenAuxiliary,
		},
	}
}

func isTunPrivilegeRequiredErr(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, proxy.ErrTunPrivilegeRequired) {
		return true
	}
	lower := strings.ToLower(err.Error())
	return strings.Contains(lower, "tun_privilege_required") ||
		strings.Contains(lower, "administrator privileges") ||
		strings.Contains(lower, "core service required") ||
		(strings.Contains(lower, "privilege") && strings.Contains(lower, "tun"))
}

func buildTrayTooltip(deps *Deps) string {
	return buildTrayTooltipWithSnapshot(deps, resolveTrayProxySnapshot(deps))
}

func buildTrayTooltipWithSnapshot(deps *Deps, snap trayProxySnapshot) string {
	locale := "zh-CN"
	if deps != nil && deps.Config != nil {
		if loc := strings.TrimSpace(deps.Config.Get().UI.Locale); loc != "" {
			locale = loc
		}
	}
	isZh := strings.HasPrefix(strings.ToLower(locale), "zh")

	totalHosts := 0
	if deps != nil {
		totalHosts = deps.cachedHostCount(context.Background())
	}
	onlineHosts := 0
	hubLabel := "Off"
	if isZh {
		hubLabel = "未启用"
	}
	if deps != nil && deps.ProbeHub != nil {
		st := deps.ProbeHub.GetHubStatus()
		onlineHosts = st.OnlineHosts
		switch {
		case st.ConnectionState == "connected" || st.ConnectionState == "fallback_http":
			if st.ActiveBackend == "cloudflare" {
				hubLabel = "Cloudflare"
			} else if st.ActiveBackend == "host" {
				if isZh {
					hubLabel = "主机中枢"
				} else {
					hubLabel = "Host Hub"
				}
			} else {
				if isZh {
					hubLabel = "已连接"
				} else {
					hubLabel = "Connected"
				}
			}
		case strings.EqualFold(st.ConfiguredMode, "disabled") || st.ConnectionState == "disabled":
			if isZh {
				hubLabel = "已关闭"
			} else {
				hubLabel = "Disabled"
			}
		default:
			if isZh {
				hubLabel = "待命"
			} else {
				hubLabel = "Standby"
			}
		}
	}
	proxyTag := ""
	if snap.Running {
		modeText := strings.ToUpper(strings.TrimSpace(snap.Mode))
		if modeText == "" {
			modeText = "RULE"
		}
		modeText = truncateRunes(modeText, 16)
		transport := ""
		switch {
		case snap.TunEnabled && snap.SystemProxyEnabled:
			if isZh {
				transport = " (TUN·系统代理)"
			} else {
				transport = " (TUN·SysProxy)"
			}
		case snap.TunEnabled:
			transport = " (TUN)"
		case snap.SystemProxyEnabled:
			if isZh {
				transport = " (系统代理)"
			} else {
				transport = " (SysProxy)"
			}
		}
		if isZh {
			proxyTag = fmt.Sprintf(" · 代理 %s%s", modeText, transport)
		} else {
			proxyTag = fmt.Sprintf(" · Proxy %s%s", modeText, transport)
		}
	}
	var tip string
	if isZh {
		tip = fmt.Sprintf("RouteHelm · 在线主机 %d/%d · 探针 %s%s", onlineHosts, totalHosts, hubLabel, proxyTag)
	} else {
		tip = fmt.Sprintf("RouteHelm · Hosts %d/%d online · Probe %s%s", onlineHosts, totalHosts, hubLabel, proxyTag)
	}
	return clampTrayTooltip(tip, 120)
}

func withImmutableAssetCache(next http.Handler) http.Handler {
	if next == nil {
		return nil
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/assets/") {
			w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		}
		next.ServeHTTP(w, r)
	})
}

// prewarmFrontendAssets triggers lazy packed-asset decompression asynchronously
// so LZMA1 unpack overlaps WebView2 COM initialization or HTTP server startup.
// Never call from --smoke-exit.
func prewarmFrontendAssets(assets fs.FS) {
	if assets == nil {
		return
	}
	go func() {
		_, _ = fs.Stat(assets, "index.html")
	}()
}

func RunWails(deps *Deps, assets fs.FS, trayIcon []byte) error {
	prewarmFrontendAssets(assets)
	webView2Path := strings.TrimSpace(deps.Paths.WebView2Dir)
	if webView2Path == "" && strings.TrimSpace(deps.Paths.CacheDir) != "" {
		webView2Path = filepath.Join(deps.Paths.CacheDir, "webview2")
	}
	wailsApp := application.New(application.Options{
		Name:        "RouteHelm",
		Description: "RouteHelm Desktop Host Operations Workbench & Flow Runbook Orchestrator",
		Services: []application.Service{
			application.NewService(deps.Shell),
			application.NewService(deps.Settings),
			application.NewService(deps.VaultSvc),
			application.NewService(deps.I18nSvc),
			application.NewService(deps.LogSvc),
			application.NewService(deps.HostSvc),
			application.NewService(deps.SSHSvc),
			application.NewService(deps.SFTPSvc),
			application.NewService(deps.AgentSvc),
			application.NewService(deps.FlowSvc),
			application.NewService(deps.SubscriptionSvc),
			application.NewService(deps.ProxySvc),
			application.NewService(deps.ProbeSvc),
			application.NewService(deps.SpeedtestSvc),
			application.NewService(deps.UpdaterSvc),
		},
		Assets: application.AssetOptions{
			Handler: withImmutableAssetCache(application.AssetFileServerFS(assets)),
		},
		Windows: application.WindowsOptions{
			DisableQuitOnLastWindowClosed: true,
			WebviewUserDataPath:           webView2Path,
		},
		Server: application.ServerOptions{
			Host: "127.0.0.1",
			Port: 8080,
		},
	})

	var winMu sync.Mutex
	var mainWin *application.WebviewWindow
	var mainVisible atomic.Bool
	var trayVisible atomic.Bool
	var quitting atomic.Bool
	var toggleGuard trayPopoverToggleGuard

	syncProxyWindowVisibility := func() {
		if deps != nil && deps.Proxy != nil {
			deps.Proxy.SetWindowHidden(!(mainVisible.Load() || trayVisible.Load()))
		}
	}

	systray := wailsApp.SystemTray.New()
	if len(trayIcon) > 0 {
		systray.SetIcon(trayIcon)
	}
	systray.WindowOffset(8).WindowDebounce(200 * time.Millisecond)

	trayPopover := newLazyTrayPopoverController(lazyTrayPopoverControllerConfig{
		Quitting:      &quitting,
		TrayVisible:   &trayVisible,
		ToggleGuard:   &toggleGuard,
		UseNativeMenu: shouldUseNativeTrayMenuFallback(runtime.GOOS),
		CreateWindow: func() trayPopoverWindow {
			tw := wailsApp.Window.NewWithOptions(trayPopoverWindowOptions(deps))
			tw.RegisterHook(events.Common.WindowClosing, func(ev *application.WindowEvent) {
				if !quitting.Load() {
					if ev != nil {
						ev.Cancel()
					}
					toggleGuard.MarkHidden(time.Now())
					tw.Hide()
					trayVisible.Store(false)
					syncProxyWindowVisibility()
				}
			})
			tw.OnWindowEvent(events.Common.WindowShow, func(_ *application.WindowEvent) {
				trayVisible.Store(true)
				syncProxyWindowVisibility()
			})
			tw.OnWindowEvent(events.Common.WindowFocus, func(_ *application.WindowEvent) {
				trayVisible.Store(true)
				syncProxyWindowVisibility()
			})
			tw.OnWindowEvent(events.Common.WindowHide, func(_ *application.WindowEvent) {
				toggleGuard.MarkHidden(time.Now())
				trayVisible.Store(false)
				syncProxyWindowVisibility()
			})
			tw.OnWindowEvent(events.Common.WindowLostFocus, func(_ *application.WindowEvent) {
				toggleGuard.MarkHidden(time.Now())
				if !tw.IsVisible() {
					trayVisible.Store(false)
					syncProxyWindowVisibility()
				}
			})
			return tw
		},
		AttachAndShow: func(w trayPopoverWindow) {
			if appWin, ok := w.(application.Window); ok {
				systray.AttachWindow(appWin).WindowOffset(8).WindowDebounce(200 * time.Millisecond)
				systray.ToggleWindow()
			}
		},
		ToggleShown: func() {
			systray.ToggleWindow()
		},
		OnVisibility: syncProxyWindowVisibility,
	})

	hideTrayPopover := func() {
		trayPopover.Hide()
	}

	deps.SetLocalPathPickerWithTitle(func(mode, title string) (string, error) {
		dlg := wailsApp.Dialog.OpenFile()
		cleanTitle := strings.TrimSpace(title)
		if mode == "dir" {
			if cleanTitle == "" {
				cleanTitle = "Select Local Script Directory / Bundle"
			}
			dlg.SetTitle(cleanTitle)
			dlg.CanChooseFiles(false)
			dlg.CanChooseDirectories(true)
		} else {
			if cleanTitle == "" {
				cleanTitle = "Select Local Script File"
			}
			dlg.SetTitle(cleanTitle)
			dlg.CanChooseFiles(true)
			dlg.CanChooseDirectories(false)
		}
		winMu.Lock()
		win := mainWin
		winMu.Unlock()
		if win != nil {
			dlg.AttachToWindow(win)
		}
		return dlg.PromptForSingleSelection()
	})
	deps.SetMinimizeToTray(func() error {
		winMu.Lock()
		win := mainWin
		winMu.Unlock()
		if win != nil {
			win.Hide()
		}
		mainVisible.Store(false)
		syncProxyWindowVisibility()
		return nil
	})
	openMainWindow := func() {
		winMu.Lock()
		defer winMu.Unlock()
		mainVisible.Store(true)
		syncProxyWindowVisibility()
		if mainWin != nil {
			mainWin.UnMinimise()
			mainWin.Show()
			mainWin.Focus()
			return
		}
		win := wailsApp.Window.NewWithOptions(application.WebviewWindowOptions{
			Title:            "RouteHelm",
			Width:            1280,
			Height:           800,
			MinWidth:         720,
			MinHeight:        600,
			Frameless:        true,
			BackgroundColour: trayWindowBackgroundColour(deps),
			URL:              "/",
		})
		win.RegisterHook(events.Common.WindowClosing, func(ev *application.WindowEvent) {
			if !quitting.Load() && deps != nil && deps.Config != nil && deps.Config.Get().UI.CloseToTray {
				if ev != nil {
					ev.Cancel()
				}
				win.Hide()
				mainVisible.Store(false)
				syncProxyWindowVisibility()
				deps.Emit("shell:minimized_to_tray", map[string]bool{"ok": true})
			}
		})
		win.OnWindowEvent(events.Common.WindowMinimise, func(_ *application.WindowEvent) {
			mainVisible.Store(false)
			syncProxyWindowVisibility()
		})
		win.OnWindowEvent(events.Common.WindowHide, func(_ *application.WindowEvent) {
			mainVisible.Store(false)
			syncProxyWindowVisibility()
		})
		win.OnWindowEvent(events.Common.WindowShow, func(_ *application.WindowEvent) {
			mainVisible.Store(true)
			syncProxyWindowVisibility()
		})
		win.OnWindowEvent(events.Common.WindowRestore, func(_ *application.WindowEvent) {
			mainVisible.Store(true)
			syncProxyWindowVisibility()
		})
		win.OnWindowEvent(events.Common.WindowUnMinimise, func(_ *application.WindowEvent) {
			mainVisible.Store(true)
			syncProxyWindowVisibility()
		})
		win.OnWindowEvent(events.Common.WindowClosing, func(_ *application.WindowEvent) {
			winMu.Lock()
			if mainWin == win {
				mainWin = nil
			}
			winMu.Unlock()
			mainVisible.Store(false)
			syncProxyWindowVisibility()
		})
		mainWin = win
	}
	deps.SetHideTrayPopover(func() error {
		hideTrayPopover()
		return nil
	})
	deps.SetOpenMainWindow(func(_ string) error {
		openMainWindow()
		return nil
	})
	deps.SetQuitApp(func() error {
		trayPopover.Shutdown()
		wailsApp.Quit()
		return nil
	})

	openMainWindow()

	var trayMu sync.Mutex
	var lastMenuSig string
	var lastTooltip string
	triggerTunPrivilegePrompt := func(err error, startProxy bool) {
		msg := ""
		if err != nil {
			msg = err.Error()
		}
		if deps != nil {
			_ = deps.PromptTunPrivilege(msg, startProxy)
		}
	}
	menuActions := trayMenuActions{
		OpenRoute: func(route string) {
			if deps != nil {
				_ = deps.OpenMainWindow(route)
				return
			}
			hideTrayPopover()
			openMainWindow()
		},
		ToggleProxy: func(currentlyRunning bool) {
			if deps == nil || deps.ProxySvc == nil {
				return
			}
			go func() {
				if currentlyRunning {
					_, _ = deps.ProxySvc.Stop()
					return
				}
				if _, err := deps.ProxySvc.Start(ProxyStartRequest{}); err != nil {
					if isTunPrivilegeRequiredErr(err) {
						triggerTunPrivilegePrompt(err, true)
					} else if errors.Is(err, proxy.ErrKernelMissing) {
						_ = deps.OpenMainWindow("proxy")
					}
				}
			}()
		},
		ToggleSystemProxy: func(currentlyRunning, currentlyEnabled bool) {
			if deps == nil || deps.ProxySvc == nil {
				return
			}
			go func() {
				if !currentlyRunning && !currentlyEnabled {
					enable := true
					if _, err := deps.ProxySvc.Start(ProxyStartRequest{SystemProxy: &enable}); err != nil {
						if isTunPrivilegeRequiredErr(err) {
							triggerTunPrivilegePrompt(err, true)
						} else if errors.Is(err, proxy.ErrKernelMissing) {
							_ = deps.OpenMainWindow("proxy")
						}
					}
					return
				}
				_, _ = deps.ProxySvc.SetSystemProxy(!currentlyEnabled)
			}()
		},
		ToggleTun: func(currentlyRunning, currentlyTunEnabled bool) {
			if deps == nil || deps.ProxySvc == nil {
				return
			}
			go func() {
				if currentlyRunning {
					nextEnabled := !currentlyTunEnabled
					if _, err := deps.ProxySvc.SetTunMode(nextEnabled); err != nil && nextEnabled && isTunPrivilegeRequiredErr(err) {
						triggerTunPrivilegePrompt(err, false)
					}
					return
				}
				enable := true
				if _, err := deps.ProxySvc.Start(ProxyStartRequest{TunEnabled: &enable}); err != nil {
					if isTunPrivilegeRequiredErr(err) {
						triggerTunPrivilegePrompt(err, true)
					} else if errors.Is(err, proxy.ErrKernelMissing) {
						_ = deps.OpenMainWindow("proxy")
					}
				}
			}()
		},
		SelectMode: func(targetMode string) {
			if deps == nil || deps.ProxySvc == nil {
				return
			}
			go func() {
				_, _ = deps.ProxySvc.SetMode(targetMode)
			}()
		},
		Quit: func() {
			if deps != nil {
				_ = deps.QuitApp()
				return
			}
			trayPopover.Shutdown()
			wailsApp.Quit()
		},
	}
	rebuildTrayMenu := func(force bool) {
		if !shouldUseNativeTrayMenuFallback(runtime.GOOS) {
			return
		}
		locale, labels := resolveTrayMenuLabels(deps)
		snap := resolveTrayProxySnapshot(deps)
		sig := buildTrayMenuSignature(locale, labels, snap)
		trayMu.Lock()
		if !force && sig == lastMenuSig {
			trayMu.Unlock()
			return
		}
		lastMenuSig = sig
		trayMu.Unlock()

		menu := wailsApp.NewMenu()
		populateTrayMenu(menu, labels, snap, menuActions)
		systray.SetMenu(menu)
	}
	refreshTrayTooltip := func(force bool) {
		tip := buildTrayTooltip(deps)
		trayMu.Lock()
		if !force && tip == lastTooltip {
			trayMu.Unlock()
			return
		}
		lastTooltip = tip
		trayMu.Unlock()
		systray.SetTooltip(tip)
	}

	rebuildTrayMenu(true)
	refreshTrayTooltip(true)
	systray.OnClick(func() {
		hideTrayPopover()
		openMainWindow()
	})
	systray.OnDoubleClick(func() {
		hideTrayPopover()
		openMainWindow()
	})
	systray.OnRightClick(func() {
		trayPopover.OnRightClick()
	})

	if deps != nil && deps.ProxySvc != nil {
		deps.ProxySvc.setOnCoreServiceStatusChange(func() {
			rebuildTrayMenu(false)
			refreshTrayTooltip(false)
		})
	}

	deps.AddEmitter(func(event string, data any) {
		wailsApp.Event.Emit(event, data)
		switch event {
		case "settings:updated":
			trayPopover.SyncBackgroundColour(trayWindowBackgroundColour(deps))
			rebuildTrayMenu(false)
			refreshTrayTooltip(false)
		case "i18n:updated", "proxy:status":
			rebuildTrayMenu(false)
			refreshTrayTooltip(false)
		case "probe:telemetry", "vps:updated":
			refreshTrayTooltip(false)
		}
	})

	return wailsApp.Run()
}
