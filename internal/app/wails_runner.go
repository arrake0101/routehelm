package app

import (
	"embed"
	"sync"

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

	deps.AddEmitter(func(event string, data any) {
		wailsApp.Event.Emit(event, data)
	})

	var winMu sync.Mutex
	var mainWin *application.WebviewWindow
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
	openMainWindow := func() {
		winMu.Lock()
		defer winMu.Unlock()
		if mainWin != nil {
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
	systray.SetTooltip("RouteHelm v1")
	menu := wailsApp.NewMenu()
	menu.Add("Open RouteHelm").OnClick(func(_ *application.Context) {
		openMainWindow()
	})
	menu.AddSeparator()
	menu.Add("Quit RouteHelm").OnClick(func(_ *application.Context) {
		st := deps.Shell.CanQuit()
		if st.Allowed {
			wailsApp.Quit()
			return
		}
		openMainWindow()
		deps.Emit("shell:quit_blocked", st)
	})
	systray.SetMenu(menu)
	systray.OnClick(func() { openMainWindow() })

	return wailsApp.Run()
}
