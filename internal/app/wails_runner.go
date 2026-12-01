package app

import (
	"context"
	"embed"
	"fmt"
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
	application.RegisterEvent[any]("workflow:event")
	application.RegisterEvent[any]("workflow:updated")
	application.RegisterEvent[any]("workflow:run")
	application.RegisterEvent[any]("workflow:step")
	application.RegisterEvent[any]("workflow:step_log")
	application.RegisterEvent[any]("workflow:custom_node")
	application.RegisterEvent[any]("workflow:approval")
	application.RegisterEvent[any]("workflow:artifact")
	application.RegisterEvent[any]("workflow:run_updated")
	application.RegisterEvent[any]("workflow:draft_preview")
	application.RegisterEvent[any]("workflow:notification")
	application.RegisterEvent[any]("subscription:updated")
	application.RegisterEvent[any]("subscription:published")
	application.RegisterEvent[any]("updater:event")
	application.RegisterEvent[any]("shell:quit_blocked")
}

type trayMenuLabels struct {
	OpenWindow    string
	Subscriptions string
	Workflows     string
	Quit          string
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
		OpenWindow:    "Open RouteHelm",
		Subscriptions: "Nodes & Subscriptions",
		Workflows:     "Workflow Center",
		Quit:          "Quit RouteHelm",
	}
	if isZh {
		labels = trayMenuLabels{
			OpenWindow:    "打开主窗口",
			Subscriptions: "节点与订阅",
			Workflows:     "流程中心",
			Quit:          "退出 RouteHelm",
		}
	}
	if deps != nil && deps.I18n != nil {
		cat := deps.I18n.Catalog(locale)
		if v := strings.TrimSpace(cat["core.tray.openWindow"]); v != "" {
			labels.OpenWindow = v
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
	if deps != nil && deps.Store != nil {
		if hosts, err := deps.Store.ListHosts(context.Background()); err == nil {
			totalHosts = len(hosts)
		}
	}
	onlineHosts := 0
	hubLabel := "Off"
	if isZh {
		hubLabel = "未启用"
	}
	if deps != nil && deps.ProbeHub != nil {
		frames := deps.ProbeHub.GetAllTelemetry()
		for _, f := range frames {
			if f.Online {
				onlineHosts++
			}
		}
		st := deps.ProbeHub.GetHubStatus()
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
	if isZh {
		return fmt.Sprintf("RouteHelm · 在线主机 %d/%d · 探针 %s", onlineHosts, totalHosts, hubLabel)
	}
	return fmt.Sprintf("RouteHelm · Hosts %d/%d online · Probe %s", onlineHosts, totalHosts, hubLabel)
}

func RunWails(deps *Deps, assets embed.FS, trayIcon []byte) error {
	wailsApp := application.New(application.Options{
		Name:        "RouteHelm",
		Description: "RouteHelm Desktop Host Operations Workbench & Visual Workflow Orchestrator",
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
			application.NewService(deps.WorkflowSvc),
			application.NewService(deps.SubscriptionSvc),
			application.NewService(deps.ProbeSvc),
			application.NewService(deps.UpdaterSvc),
		},
		Assets: application.AssetOptions{
			Handler: application.AssetFileServerFS(assets),
		},
		Windows: application.WindowsOptions{
			DisableQuitOnLastWindowClosed: true,
			WebviewUserDataPath:           deps.Paths.WebView2Dir,
		},
		Server: application.ServerOptions{
			Host: "127.0.0.1",
			Port: 8080,
		},
	})

	var winMu sync.Mutex
	var mainWin *application.WebviewWindow
	var quitting atomic.Bool
	deps.SetLocalPathPicker(func(mode string) (string, error) {
		dlg := wailsApp.Dialog.OpenFile()
		if mode == "dir" {
			dlg.SetTitle("Select Local Script Directory / Bundle")
			dlg.CanChooseFiles(false)
			dlg.CanChooseDirectories(true)
		} else {
			dlg.SetTitle("Select Local Script File")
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
		return nil
	})
	openMainWindow := func() {
		winMu.Lock()
		defer winMu.Unlock()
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
				deps.Emit("shell:minimized_to_tray", map[string]bool{"ok": true})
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
		sig := locale + "|" + labels.OpenWindow + "|" + labels.Subscriptions + "|" + labels.Workflows + "|" + labels.Quit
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
		menu.Add(labels.Subscriptions).OnClick(func(_ *application.Context) {
			openMainWindow()
			deps.Emit("agent:ui_nav", map[string]any{"route": "subscriptions"})
		})
		menu.Add(labels.Workflows).OnClick(func(_ *application.Context) {
			openMainWindow()
			deps.Emit("agent:ui_nav", map[string]any{"route": "workflows"})
		})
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
		case "i18n:updated", "settings:updated":
			rebuildTrayMenu(false)
			refreshTrayTooltip(false)
		case "probe:telemetry", "vps:updated":
			refreshTrayTooltip(false)
		}
	})

	return wailsApp.Run()
}
