package app

import (
	"context"
	"fmt"
	"io/fs"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"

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
	application.RegisterEvent[any]("speedtest:progress")
	application.RegisterEvent[any]("speedtest:queue")
	application.RegisterEvent[any]("routetrace:progress")
}

type trayMenuLabels struct {
	OpenWindow     string
	LocalProxy     string
	ProxyRunning   string
	ProxyStopped   string
	SystemProxyOn  string
	SystemProxyOff string
	ModeRule       string
	ModeGlobal     string
	ModeDirect     string
	Subscriptions  string
	Workflows      string
	Quit           string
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
		SystemProxyOn:  "System Proxy: ON",
		SystemProxyOff: "System Proxy: OFF",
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
			SystemProxyOn:  "系统代理：已开启",
			SystemProxyOff: "系统代理：已关闭",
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
		if v := strings.TrimSpace(cat["core.tray.systemProxyOn"]); v != "" {
			labels.SystemProxyOn = v
		}
		if v := strings.TrimSpace(cat["core.tray.systemProxyOff"]); v != "" {
			labels.SystemProxyOff = v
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

func buildTrayTooltip(deps *Deps) string {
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
	if deps != nil && deps.Proxy != nil {
		ps := deps.Proxy.Status()
		if ps.Running {
			if isZh {
				proxyTag = fmt.Sprintf(" · 代理 %s", strings.ToUpper(ps.Mode))
			} else {
				proxyTag = fmt.Sprintf(" · Proxy %s", strings.ToUpper(ps.Mode))
			}
		}
	}
	if isZh {
		return fmt.Sprintf("RouteHelm · 在线主机 %d/%d · 探针 %s%s", onlineHosts, totalHosts, hubLabel, proxyTag)
	}
	return fmt.Sprintf("RouteHelm · Hosts %d/%d online · Probe %s%s", onlineHosts, totalHosts, hubLabel, proxyTag)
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
	rebuildTrayMenu := func(force bool) {
		locale, labels := resolveTrayMenuLabels(deps)
		proxyRunning := false
		sysProxyOn := false
		proxyMode := "rule"
		proxyListen := "127.0.0.1:7897"
		var modeList []string
		if deps != nil && deps.Proxy != nil {
			ps := deps.Proxy.Status()
			proxyRunning = ps.Running
			sysProxyOn = ps.SystemProxyEnabled
			if ps.Mode != "" {
				proxyMode = ps.Mode
			}
			if ps.MixedListen != "" {
				proxyListen = ps.MixedListen
			}
			if ps.Running && len(ps.ModeList) > 1 {
				modeList = append([]string(nil), ps.ModeList...)
			}
		} else if deps != nil && deps.Config != nil {
			lp := deps.Config.Get().LocalProxy
			if lp.LastMode != "" {
				proxyMode = lp.LastMode
			}
		}

		sig := fmt.Sprintf("%s|%s|%s|%s|%s|%s|%s|%s|%s|%s|%v|%v|%s|%s|%s",
			locale,
			labels.OpenWindow, labels.LocalProxy, labels.ProxyRunning, labels.ProxyStopped,
			labels.SystemProxyOn, labels.SystemProxyOff,
			labels.ModeRule, labels.ModeGlobal, labels.ModeDirect,
			proxyRunning, sysProxyOn, proxyMode, proxyListen, strings.Join(modeList, ","),
		)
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

		statusLabel := labels.ProxyStopped
		if proxyRunning {
			statusLabel = fmt.Sprintf("● %s (%s)", labels.ProxyRunning, proxyListen)
		}
		menu.Add(statusLabel).OnClick(func(_ *application.Context) {
			openMainWindow()
			deps.Emit("agent:ui_nav", map[string]any{"route": "proxy"})
		})

		sysProxyLabel := labels.SystemProxyOff
		if sysProxyOn {
			sysProxyLabel = "✓ " + labels.SystemProxyOn
		}
		menu.Add(sysProxyLabel).OnClick(func(_ *application.Context) {
			if deps == nil || deps.ProxySvc == nil {
				return
			}
			go func(currentlyRunning, currentlyEnabled bool) {
				if !currentlyRunning && !currentlyEnabled {
					enable := true
					_, _ = deps.ProxySvc.Start(ProxyStartRequest{SystemProxy: &enable})
					return
				}
				_, _ = deps.ProxySvc.SetSystemProxy(!currentlyEnabled)
			}(proxyRunning, sysProxyOn)
		})

		if proxyRunning && len(modeList) > 1 {
			for _, mVal := range modeList {
				target := mVal
				text := trayModeLabel(target, labels)
				if strings.EqualFold(proxyMode, target) {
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
