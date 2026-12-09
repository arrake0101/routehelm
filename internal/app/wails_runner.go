package app

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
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
	LocalProxy     string
	ProxyRunning   string
	ProxyStopped   string
	ProxyStart     string
	ProxyStop      string
	SystemProxyOn  string
	SystemProxyOff string
	TunOn          string
	TunOff         string
	TunPending     string
	ServiceReady   string
	ServiceTag     string
	ModeRule       string
	ModeGlobal     string
	ModeDirect     string
	Subscriptions  string
	Workflows      string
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
		LocalProxy:     "Local Proxy",
		ProxyRunning:   "Proxy Running",
		ProxyStopped:   "Proxy Stopped",
		ProxyStart:     "Start Local Proxy",
		ProxyStop:      "Stop Local Proxy",
		SystemProxyOn:  "System Proxy: ON",
		SystemProxyOff: "System Proxy: OFF",
		TunOn:          "TUN Mode: ON",
		TunOff:         "TUN Mode: OFF",
		TunPending:     "TUN Mode: Pending",
		ServiceReady:   "Core Service Ready",
		ServiceTag:     "Service",
		ModeRule:       "Mode: Rule",
		ModeGlobal:     "Mode: Global",
		ModeDirect:     "Mode: Direct",
		Subscriptions:  "Nodes & Subscriptions",
		Workflows:      "Flow Runbooks",
		Quit:           "Quit RouteHelm",
	}
	if isZh {
		labels = trayMenuLabels{
			OpenWindow:     "打开主窗口",
			LocalProxy:     "本机代理",
			ProxyRunning:   "代理运行中",
			ProxyStopped:   "代理已停止",
			ProxyStart:     "启动本机代理",
			ProxyStop:      "停止本机代理",
			SystemProxyOn:  "系统代理：已开启",
			SystemProxyOff: "系统代理：已关闭",
			TunOn:          "TUN 模式：已开启",
			TunOff:         "TUN 模式：已关闭",
			TunPending:     "TUN 模式：待启动",
			ServiceReady:   "核心服务已就绪",
			ServiceTag:     "服务",
			ModeRule:       "规则模式 (Rule)",
			ModeGlobal:     "全局模式 (Global)",
			ModeDirect:     "直连模式 (Direct)",
			Subscriptions:  "节点与订阅",
			Workflows:      "运维流程",
			Quit:           "退出 RouteHelm",
		}
	}
	if deps != nil && deps.I18n != nil {
		cat := deps.I18n.Catalog(locale)
		if v := strings.TrimSpace(cat["core.tray.openWindow"]); v != "" {
			labels.OpenWindow = v
		}
		if v := strings.TrimSpace(cat["core.tray.localProxy"]); v != "" {
			labels.LocalProxy = v
		}
		if v := strings.TrimSpace(cat["core.tray.proxyRunning"]); v != "" {
			labels.ProxyRunning = v
		}
		if v := strings.TrimSpace(cat["core.tray.proxyStopped"]); v != "" {
			labels.ProxyStopped = v
		}
		if v := strings.TrimSpace(cat["core.tray.proxyStart"]); v != "" {
			labels.ProxyStart = v
		}
		if v := strings.TrimSpace(cat["core.tray.proxyStop"]); v != "" {
			labels.ProxyStop = v
		}
		if v := strings.TrimSpace(cat["core.tray.systemProxyOn"]); v != "" {
			labels.SystemProxyOn = v
		}
		if v := strings.TrimSpace(cat["core.tray.systemProxyOff"]); v != "" {
			labels.SystemProxyOff = v
		}
		if v := strings.TrimSpace(cat["core.tray.tunOn"]); v != "" {
			labels.TunOn = v
		}
		if v := strings.TrimSpace(cat["core.tray.tunOff"]); v != "" {
			labels.TunOff = v
		}
		if v := strings.TrimSpace(cat["core.tray.tunPending"]); v != "" {
			labels.TunPending = v
		}
		if v := strings.TrimSpace(cat["core.tray.serviceReady"]); v != "" {
			labels.ServiceReady = v
		}
		if v := strings.TrimSpace(cat["core.tray.serviceTag"]); v != "" {
			labels.ServiceTag = v
		}
		if v := strings.TrimSpace(cat["core.tray.modeRule"]); v != "" {
			labels.ModeRule = v
		}
		if v := strings.TrimSpace(cat["core.tray.modeGlobal"]); v != "" {
			labels.ModeGlobal = v
		}
		if v := strings.TrimSpace(cat["core.tray.modeDirect"]); v != "" {
			labels.ModeDirect = v
		}
		if v := strings.TrimSpace(cat["core.tray.subscriptions"]); v != "" {
			labels.Subscriptions = v
		}
		if v := strings.TrimSpace(cat["core.tray.workflows"]); v != "" {
			labels.Workflows = v
		}
		if v := strings.TrimSpace(cat["core.tray.quit"]); v != "" {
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

func buildTrayMenuSignature(locale string, labels trayMenuLabels, snap trayProxySnapshot) string {
	return fmt.Sprintf(
		"%s|%s|%s|%s|%s|%s|%s|%s|%s|%s|%s|%s|%s|%s|%s|%s|%s|%s|%s|%s|%v|%v|%v|%s|%s|%s|%v|%v|%v|%s|%s|%s|%s",
		locale,
		labels.OpenWindow, labels.LocalProxy, labels.ProxyRunning, labels.ProxyStopped,
		labels.ProxyStart, labels.ProxyStop,
		labels.SystemProxyOn, labels.SystemProxyOff,
		labels.TunOn, labels.TunOff, labels.TunPending,
		labels.ServiceReady, labels.ServiceTag,
		labels.ModeRule, labels.ModeGlobal, labels.ModeDirect,
		labels.Subscriptions, labels.Workflows, labels.Quit,
		snap.Running, snap.SystemProxyEnabled, snap.TunEnabled,
		snap.TunMode, snap.TunStack, snap.TunInterface,
		snap.RunningViaService, snap.ServiceInstalled, snap.ServiceRunning,
		snap.Mode, snap.MixedListen, snap.ActiveProfileName, strings.Join(snap.ModeList, ","),
	)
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

func RunWails(deps *Deps, assets fs.FS, trayIcon []byte) error {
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
			Handler: application.AssetFileServerFS(assets),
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
	var quitting atomic.Bool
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
		if deps != nil && deps.Proxy != nil {
			deps.Proxy.SetWindowHidden(true)
		}
		return nil
	})
	openMainWindow := func() {
		winMu.Lock()
		defer winMu.Unlock()
		if deps != nil && deps.Proxy != nil {
			deps.Proxy.SetWindowHidden(false)
		}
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
			BackgroundColour: application.NewRGB(247, 248, 250),
			URL:              "/",
		})
		// In Wails v3, RegisterHook executes synchronously BEFORE built-in destroy listeners,
		// so ev.Cancel() genuinely intercepts CloseToTray without destroying mainWin.
		win.RegisterHook(events.Common.WindowClosing, func(ev *application.WindowEvent) {
			if !quitting.Load() && deps != nil && deps.Config != nil && deps.Config.Get().UI.CloseToTray {
				if ev != nil {
					ev.Cancel()
				}
				win.Hide()
				if deps.Proxy != nil {
					deps.Proxy.SetWindowHidden(true)
				}
				deps.Emit("shell:minimized_to_tray", map[string]bool{"ok": true})
			}
		})
		win.OnWindowEvent(events.Common.WindowMinimise, func(_ *application.WindowEvent) {
			if deps != nil && deps.Proxy != nil {
				deps.Proxy.SetWindowHidden(true)
			}
		})
		win.OnWindowEvent(events.Common.WindowRestore, func(_ *application.WindowEvent) {
			if deps != nil && deps.Proxy != nil {
				deps.Proxy.SetWindowHidden(false)
			}
		})
		win.OnWindowEvent(events.Common.WindowUnMinimise, func(_ *application.WindowEvent) {
			if deps != nil && deps.Proxy != nil {
				deps.Proxy.SetWindowHidden(false)
			}
		})
		win.OnWindowEvent(events.Common.WindowClosing, func(_ *application.WindowEvent) {
			winMu.Lock()
			if mainWin == win {
				mainWin = nil
			}
			winMu.Unlock()
		})
		mainWin = win
	}
	openMainWindow()

	systray := wailsApp.SystemTray.New()
	if len(trayIcon) > 0 {
		systray.SetIcon(trayIcon)
	}

	var trayMu sync.Mutex
	var lastMenuSig string
	var lastTooltip string
	triggerTunPrivilegePrompt := func(err error, startProxy bool) {
		openMainWindow()
		if deps == nil {
			return
		}
		deps.Emit("agent:ui_nav", map[string]any{"route": "proxy", "tab": "overview"})
		msg := ""
		if err != nil {
			msg = err.Error()
		}
		deps.Emit("proxy:tun_privilege_required", map[string]any{
			"source":     "tray",
			"startProxy": startProxy,
			"error":      msg,
		})
	}
	rebuildTrayMenu := func(force bool) {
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
		menu.Add(labels.OpenWindow).OnClick(func(_ *application.Context) {
			openMainWindow()
		})
		menu.Add(labels.LocalProxy).OnClick(func(_ *application.Context) {
			openMainWindow()
			deps.Emit("agent:ui_nav", map[string]any{"route": "proxy"})
		})
		menu.Add(labels.Subscriptions).OnClick(func(_ *application.Context) {
			openMainWindow()
			deps.Emit("agent:ui_nav", map[string]any{"route": "subscriptions"})
		})
		menu.Add(labels.Workflows).OnClick(func(_ *application.Context) {
			openMainWindow()
			deps.Emit("agent:ui_nav", map[string]any{"route": "workflows"})
		})
		menu.AddSeparator()

		menu.Add(buildTrayProxyStatusLabel(snap, labels)).OnClick(func(_ *application.Context) {
			openMainWindow()
			deps.Emit("agent:ui_nav", map[string]any{"route": "proxy"})
		})

		startStopLabel := labels.ProxyStart
		if snap.Running {
			startStopLabel = labels.ProxyStop
		}
		menu.Add(startStopLabel).OnClick(func(_ *application.Context) {
			if deps == nil || deps.ProxySvc == nil {
				return
			}
			go func(currentlyRunning bool) {
				if currentlyRunning {
					_, _ = deps.ProxySvc.Stop()
					return
				}
				if _, err := deps.ProxySvc.Start(ProxyStartRequest{}); err != nil && isTunPrivilegeRequiredErr(err) {
					triggerTunPrivilegePrompt(err, true)
				}
			}(snap.Running)
		})

		sysProxyLabel := labels.SystemProxyOff
		if snap.SystemProxyEnabled {
			sysProxyLabel = "✓ " + labels.SystemProxyOn
		}
		menu.Add(sysProxyLabel).OnClick(func(_ *application.Context) {
			if deps == nil || deps.ProxySvc == nil {
				return
			}
			go func(currentlyRunning, currentlyEnabled bool) {
				if !currentlyRunning && !currentlyEnabled {
					enable := true
					if _, err := deps.ProxySvc.Start(ProxyStartRequest{SystemProxy: &enable}); err != nil && isTunPrivilegeRequiredErr(err) {
						triggerTunPrivilegePrompt(err, true)
					}
					return
				}
				_, _ = deps.ProxySvc.SetSystemProxy(!currentlyEnabled)
			}(snap.Running, snap.SystemProxyEnabled)
		})

		menu.Add(buildTrayTunLabel(snap, labels)).OnClick(func(_ *application.Context) {
			if deps == nil || deps.ProxySvc == nil {
				return
			}
			go func(currentlyRunning, currentlyTunEnabled bool) {
				if currentlyRunning {
					nextEnabled := !currentlyTunEnabled
					if _, err := deps.ProxySvc.SetTunMode(nextEnabled); err != nil && nextEnabled && isTunPrivilegeRequiredErr(err) {
						triggerTunPrivilegePrompt(err, false)
					}
					return
				}
				enable := true
				if _, err := deps.ProxySvc.Start(ProxyStartRequest{TunEnabled: &enable}); err != nil && isTunPrivilegeRequiredErr(err) {
					triggerTunPrivilegePrompt(err, true)
				}
			}(snap.Running, snap.TunEnabled)
		})

		if snap.Running && len(snap.ModeList) > 1 {
			for _, mVal := range snap.ModeList {
				target := mVal
				text := trayModeLabel(target, labels)
				if strings.EqualFold(snap.Mode, target) {
					text = "✓ " + text
				}
				menu.Add(text).OnClick(func(_ *application.Context) {
					if deps == nil || deps.ProxySvc == nil {
						return
					}
					go func(targetMode string) {
						_, _ = deps.ProxySvc.SetMode(targetMode)
					}(target)
				})
			}
		}

		menu.AddSeparator()
		menu.Add(labels.Quit).OnClick(func(_ *application.Context) {
			st := deps.Shell.CanQuit()
			if st.Allowed {
				quitting.Store(true)
				wailsApp.Quit()
				return
			}
			openMainWindow()
			deps.Emit("shell:quit_blocked", st)
		})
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
	systray.OnClick(func() { openMainWindow() })

	if deps != nil && deps.ProxySvc != nil {
		deps.ProxySvc.setOnCoreServiceStatusChange(func() {
			rebuildTrayMenu(false)
			refreshTrayTooltip(false)
		})
	}

	deps.AddEmitter(func(event string, data any) {
		wailsApp.Event.Emit(event, data)
		switch event {
		case "i18n:updated", "settings:updated", "proxy:status":
			rebuildTrayMenu(false)
			refreshTrayTooltip(false)
		case "probe:telemetry", "vps:updated":
			refreshTrayTooltip(false)
		}
	})

	return wailsApp.Run()
}
