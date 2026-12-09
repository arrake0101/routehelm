package app

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
	"unicode"

	"routehelm/internal/config"
	"routehelm/internal/proxy"

	"github.com/wailsapp/wails/v3/pkg/application"
)

func collectMenuItems(m *application.Menu) []*application.MenuItem {
	if m == nil {
		return nil
	}
	var out []*application.MenuItem
	for i := 0; ; i++ {
		item := m.ItemAt(i)
		if item == nil {
			break
		}
		out = append(out, item)
	}
	return out
}

func TestTrayPopoverWindowOptionsCrossPlatform(t *testing.T) {
	deps := newTestProxyDeps(t)

	lightOpts := trayPopoverWindowOptions(deps)
	if lightOpts.Name != "routehelm-tray" || lightOpts.URL != "/?view=tray" {
		t.Fatalf("unexpected tray popover identity/url: %+v", lightOpts)
	}
	if lightOpts.Width != 280 || lightOpts.Height != 316 {
		t.Fatalf("unexpected tray popover dimensions: %dx%d", lightOpts.Width, lightOpts.Height)
	}
	if !lightOpts.Frameless || !lightOpts.AlwaysOnTop || !lightOpts.DisableResize ||
		!lightOpts.Hidden || !lightOpts.HideOnFocusLost || !lightOpts.HideOnEscape ||
		!lightOpts.DefaultContextMenuDisabled {
		t.Fatalf("expected frameless transient popover flags to be enabled: %+v", lightOpts)
	}
	if !lightOpts.Windows.HiddenOnTaskbar {
		t.Fatalf("expected Windows HiddenOnTaskbar=true")
	}
	wantMacBehavior := application.MacWindowCollectionBehaviorCanJoinAllSpaces |
		application.MacWindowCollectionBehaviorTransient |
		application.MacWindowCollectionBehaviorIgnoresCycle |
		application.MacWindowCollectionBehaviorFullScreenAuxiliary
	if lightOpts.Mac.CollectionBehavior&wantMacBehavior != wantMacBehavior {
		t.Fatalf("missing required macOS CollectionBehavior bits: got=%d wantMask=%d", lightOpts.Mac.CollectionBehavior, wantMacBehavior)
	}
	if lightOpts.BackgroundColour != application.NewRGB(247, 248, 250) {
		t.Fatalf("unexpected light background colour: %+v", lightOpts.BackgroundColour)
	}

	if _, err := deps.Settings.Patch(config.PatchRequest{
		Caller: "user",
		Ops:    []config.PatchOp{{Path: "appearance.mode", Value: "dark"}},
	}); err != nil {
		t.Fatalf("Patch appearance.mode=dark: %v", err)
	}
	darkOpts := trayPopoverWindowOptions(deps)
	if darkOpts.BackgroundColour != application.NewRGB(20, 20, 19) {
		t.Fatalf("unexpected dark background colour: %+v", darkOpts.BackgroundColour)
	}
}

func TestPopulateTrayMenuNativeWidgetsAndLocale(t *testing.T) {
	deps := newTestProxyDeps(t)
	hasCJK := func(s string) bool {
		for _, r := range s {
			if unicode.Is(unicode.Han, r) {
				return true
			}
		}
		return false
	}

	_, zhLabels := resolveTrayMenuLabels(deps)
	if zhLabels.SystemProxy != "系统代理" || zhLabels.TunMode != "TUN 模式" ||
		zhLabels.RoutingMode != "路由模式" || zhLabels.OpenWindow != "打开主窗口" ||
		zhLabels.Quit != "退出 RouteHelm" {
		t.Fatalf("unexpected zh native tray labels: %+v", zhLabels)
	}

	stoppedSnap := trayProxySnapshot{
		Running:     false,
		TunMode:     proxy.TunModeEnabled,
		TunStack:    "mixed",
		Mode:        proxy.ModeRule,
		MixedListen: "127.0.0.1:7897",
	}
	zhMenu := application.NewMenu()
	populateTrayMenu(zhMenu, zhLabels, stoppedSnap, trayMenuActions{})

	zhItems := collectMenuItems(zhMenu)
	if len(zhItems) != 9 {
		t.Fatalf("expected 9 minimal tray menu items, got %d", len(zhItems))
	}

	var checkboxes []*application.MenuItem
	var submenus []*application.MenuItem
	var separators int
	for _, it := range zhItems {
		lbl := it.Label()
		if strings.Contains(lbl, "✓") {
			t.Fatalf("native tray menu should not use raw checkmark prefix: %q", lbl)
		}
		if strings.Contains(lbl, "快速跳转") || strings.Contains(lbl, "节点与订阅") || strings.Contains(lbl, "工作流") || strings.Contains(lbl, "运维流程") {
			t.Fatalf("removed quick-navigate item still present in zh tray menu: %q", lbl)
		}
		if it.IsSeparator() {
			separators++
		}
		if it.IsCheckbox() {
			checkboxes = append(checkboxes, it)
		}
		if it.IsSubmenu() {
			submenus = append(submenus, it)
		}
	}
	if separators != 2 {
		t.Fatalf("expected 2 separators in minimal tray menu, got %d", separators)
	}
	if len(checkboxes) != 2 {
		t.Fatalf("expected 2 native checkboxes (System Proxy + TUN), got %d", len(checkboxes))
	}
	if checkboxes[0].Label() != zhLabels.SystemProxy || checkboxes[0].Checked() {
		t.Fatalf("unexpected stopped System Proxy checkbox: label=%q checked=%v", checkboxes[0].Label(), checkboxes[0].Checked())
	}
	if checkboxes[1].Label() != zhLabels.TunPending || checkboxes[1].Checked() {
		t.Fatalf("unexpected stopped pending TUN checkbox: label=%q checked=%v", checkboxes[1].Label(), checkboxes[1].Checked())
	}
	if len(submenus) != 1 || submenus[0].Label() != zhLabels.RoutingMode {
		t.Fatalf("expected only 1 submenu (Routing Mode) with no Quick Navigate, got %d", len(submenus))
	}
	if zhItems[7].Label() != zhLabels.OpenWindow || zhItems[8].Label() != zhLabels.Quit {
		t.Fatalf("expected final items to be OpenWindow + Quit, got %q and %q", zhItems[7].Label(), zhItems[8].Label())
	}
	modeRadios := collectMenuItems(submenus[0].GetSubmenu())
	if len(modeRadios) != 3 {
		t.Fatalf("expected 3 default routing mode radios, got %d", len(modeRadios))
	}
	for i, r := range modeRadios {
		if !r.IsRadio() {
			t.Fatalf("routing mode submenu item %d is not a native radio", i)
		}
		if strings.Contains(r.Label(), "✓") {
			t.Fatalf("radio label should not include raw checkmark: %q", r.Label())
		}
		wantChecked := i == 0
		if r.Checked() != wantChecked {
			t.Fatalf("radio %q checked=%v want=%v", r.Label(), r.Checked(), wantChecked)
		}
	}

	if _, err := deps.I18nSvc.SetUILocale("en-US"); err != nil {
		t.Fatalf("SetUILocale(en-US): %v", err)
	}
	_, enLabels := resolveTrayMenuLabels(deps)
	for name, val := range map[string]string{
		"OpenWindow":  enLabels.OpenWindow,
		"SystemProxy": enLabels.SystemProxy,
		"TunMode":     enLabels.TunMode,
		"RoutingMode": enLabels.RoutingMode,
		"Quit":        enLabels.Quit,
	} {
		if strings.TrimSpace(val) == "" || hasCJK(val) {
			t.Fatalf("invalid en-US tray label %s=%q", name, val)
		}
	}
	if enLabels.OpenWindow != "Open RouteHelm" || enLabels.Quit != "Quit RouteHelm" {
		t.Fatalf("unexpected en-US open/quit labels: open=%q quit=%q", enLabels.OpenWindow, enLabels.Quit)
	}

	runningSnap := trayProxySnapshot{
		Running:            true,
		SystemProxyEnabled: true,
		TunEnabled:         true,
		TunMode:            proxy.TunModeEnabled,
		TunStack:           "mixed",
		RunningViaService:  true,
		Mode:               "global",
		MixedListen:        "127.0.0.1:7897",
		ModeList:           []string{"rule", "global", "direct", "custom"},
	}
	enMenu := application.NewMenu()
	populateTrayMenu(enMenu, enLabels, runningSnap, trayMenuActions{})

	enItems := collectMenuItems(enMenu)
	if len(enItems) != 9 {
		t.Fatalf("expected 9 minimal en-US tray menu items, got %d", len(enItems))
	}
	enCheckboxes := []*application.MenuItem{}
	enSubmenus := []*application.MenuItem{}
	var enModeSub *application.Menu
	for _, it := range enItems {
		lbl := it.Label()
		if hasCJK(lbl) {
			t.Fatalf("en-US tray menu item contains CJK: %q", lbl)
		}
		if strings.Contains(lbl, "Quick Navigate") || strings.Contains(lbl, "Subscriptions") || strings.Contains(lbl, "Workflows") || strings.Contains(lbl, "Runbooks") {
			t.Fatalf("removed quick-navigate item still present in en-US tray menu: %q", lbl)
		}
		if it.IsCheckbox() {
			enCheckboxes = append(enCheckboxes, it)
		}
		if it.IsSubmenu() {
			enSubmenus = append(enSubmenus, it)
			if lbl == enLabels.RoutingMode {
				enModeSub = it.GetSubmenu()
			}
		}
	}
	if len(enSubmenus) != 1 || enModeSub == nil {
		t.Fatalf("expected only Routing Mode submenu in en-US tray menu, got %d", len(enSubmenus))
	}
	if len(enCheckboxes) != 2 || !enCheckboxes[0].Checked() || !enCheckboxes[1].Checked() {
		t.Fatalf("expected both checkboxes checked when running with SysProxy+TUN")
	}
	if enCheckboxes[1].Label() != "TUN Mode (mixed)" {
		t.Fatalf("unexpected running TUN checkbox label: %q", enCheckboxes[1].Label())
	}
	enRadios := collectMenuItems(enModeSub)
	if len(enRadios) != 4 {
		t.Fatalf("expected 4 dynamic mode radios, got %d", len(enRadios))
	}
	if !enRadios[1].Checked() || enRadios[0].Checked() {
		t.Fatalf("expected global radio checked in dynamic mode list")
	}
}

func TestShellServiceTrayAndWindowRPCs(t *testing.T) {
	deps := newTestProxyDeps(t)

	var mu sync.Mutex
	var events []struct {
		name string
		data any
	}
	deps.AddEmitter(func(event string, data any) {
		mu.Lock()
		events = append(events, struct {
			name string
			data any
		}{name: event, data: data})
		mu.Unlock()
	})

	hideCalls := 0
	var openedRoutes []string
	quitCalls := 0
	deps.SetHideTrayPopover(func() error {
		hideCalls++
		return nil
	})
	deps.SetOpenMainWindow(func(route string) error {
		openedRoutes = append(openedRoutes, route)
		return nil
	})
	deps.SetQuitApp(func() error {
		quitCalls++
		return nil
	})

	if err := deps.Shell.HideTrayPopover(); err != nil {
		t.Fatalf("HideTrayPopover: %v", err)
	}
	if hideCalls != 1 {
		t.Fatalf("expected 1 hide call, got %d", hideCalls)
	}

	if err := deps.Shell.OpenMainWindow("subscriptions"); err != nil {
		t.Fatalf("OpenMainWindow: %v", err)
	}
	if hideCalls != 2 || len(openedRoutes) != 1 || openedRoutes[0] != "subscriptions" {
		t.Fatalf("unexpected open main window calls: hide=%d routes=%v", hideCalls, openedRoutes)
	}

	if err := deps.Shell.PromptTunPrivilege("tun_privilege_required", true); err != nil {
		t.Fatalf("PromptTunPrivilege: %v", err)
	}
	if hideCalls != 3 || len(openedRoutes) != 2 || openedRoutes[1] != "proxy" {
		t.Fatalf("unexpected tun privilege prompt calls: hide=%d routes=%v", hideCalls, openedRoutes)
	}

	if err := deps.Shell.QuitApp(); err != nil {
		t.Fatalf("QuitApp(allowed): %v", err)
	}
	if quitCalls != 1 || hideCalls != 4 {
		t.Fatalf("expected QuitApp to hide tray and invoke quitFn, got quit=%d hide=%d", quitCalls, hideCalls)
	}

	handler := NewHTTPHandler(deps, nil)
	token := BridgeTokenOf(handler)
	callRPC := func(method string, payload map[string]any) {
		t.Helper()
		raw, _ := json.Marshal(payload)
		req := httptest.NewRequest(http.MethodPost, "/api/rpc/"+method, bytes.NewReader(raw))
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("%s returned HTTP %d: %s", method, rec.Code, rec.Body.String())
		}
	}

	callRPC("ShellService.HideTrayPopover", map[string]any{})
	callRPC("ShellService.OpenMainWindow", map[string]any{"route": "workflows"})
	callRPC("ShellService.PromptTunPrivilege", map[string]any{"errMsg": "tun_privilege_required", "startProxy": false})
	callRPC("ShellService.QuitApp", map[string]any{})

	mu.Lock()
	defer mu.Unlock()
	var sawSubNav, sawFlowNav, sawTunPrompt bool
	for _, ev := range events {
		if ev.name == "agent:ui_nav" {
			if m, ok := ev.data.(map[string]any); ok {
				if m["route"] == "subscriptions" {
					sawSubNav = true
				}
				if m["route"] == "workflows" {
					sawFlowNav = true
				}
			}
		}
		if ev.name == "proxy:tun_privilege_required" {
			sawTunPrompt = true
		}
	}
	if !sawSubNav || !sawFlowNav || !sawTunPrompt {
		t.Fatalf("missing expected events: subNav=%v flowNav=%v tunPrompt=%v", sawSubNav, sawFlowNav, sawTunPrompt)
	}
	if quitCalls != 2 {
		t.Fatalf("expected HTTP QuitApp to invoke quitFn, got quitCalls=%d", quitCalls)
	}
}

func TestTrayPopoverToggleGuard(t *testing.T) {
	base := time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)

	t.Run("deduplicates rapid trigger pair", func(t *testing.T) {
		var guard trayPopoverToggleGuard
		if !guard.ShouldToggle(base) {
			t.Fatalf("expected initial trigger to succeed")
		}
		if guard.ShouldToggle(base.Add(5 * time.Millisecond)) {
			t.Fatalf("expected duplicate trigger within 120ms to be suppressed")
		}
		if guard.ShouldToggle(base.Add(119 * time.Millisecond)) {
			t.Fatalf("expected trigger at 119ms to be suppressed")
		}
		if !guard.ShouldToggle(base.Add(120 * time.Millisecond)) {
			t.Fatalf("expected trigger at 120ms boundary to succeed")
		}
	})

	t.Run("suppresses reopen during hide cooldown", func(t *testing.T) {
		var guard trayPopoverToggleGuard
		if !guard.ShouldToggle(base) {
			t.Fatalf("expected initial open trigger to succeed")
		}
		hideAt := base.Add(1 * time.Second)
		guard.MarkHidden(hideAt)
		if guard.ShouldToggle(hideAt.Add(40 * time.Millisecond)) {
			t.Fatalf("expected mouse-up reopen 40ms after hide to be suppressed")
		}
		if guard.ShouldToggle(hideAt.Add(219 * time.Millisecond)) {
			t.Fatalf("expected reopen 219ms after hide to be suppressed")
		}
		if !guard.ShouldToggle(hideAt.Add(220 * time.Millisecond)) {
			t.Fatalf("expected reopen 220ms after hide to succeed")
		}
		if guard.ShouldToggle(hideAt.Add(225 * time.Millisecond)) {
			t.Fatalf("expected duplicate right-click event 5ms after reopen to be suppressed")
		}
	})

	t.Run("allows sequential toggles spaced 250ms apart", func(t *testing.T) {
		var guard trayPopoverToggleGuard
		now := base
		for i := 0; i < 6; i++ {
			if !guard.ShouldToggle(now) {
				t.Fatalf("expected sequential toggle %d at %v to succeed", i, now)
			}
			if i%2 == 1 {
				guard.MarkHidden(now.Add(5 * time.Millisecond))
			}
			now = now.Add(250 * time.Millisecond)
		}
	})
}

func TestShouldUseNativeTrayMenuFallback(t *testing.T) {
	cases := []struct {
		goos string
		want bool
	}{
		{goos: "windows", want: false},
		{goos: "darwin", want: false},
		{goos: "linux", want: true},
	}
	for _, tc := range cases {
		if got := shouldUseNativeTrayMenuFallback(tc.goos); got != tc.want {
			t.Fatalf("shouldUseNativeTrayMenuFallback(%q) = %v, want %v", tc.goos, got, tc.want)
		}
	}
}

type fakeTrayPopoverWindow struct {
	mu      sync.Mutex
	hides   int
	colours []application.RGBA
}

func (f *fakeTrayPopoverWindow) Hide() application.Window {
	f.mu.Lock()
	f.hides++
	f.mu.Unlock()
	return nil
}

func (f *fakeTrayPopoverWindow) SetBackgroundColour(colour application.RGBA) application.Window {
	f.mu.Lock()
	f.colours = append(f.colours, colour)
	f.mu.Unlock()
	return nil
}

func (f *fakeTrayPopoverWindow) stats() (hides int, colours []application.RGBA) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.hides, append([]application.RGBA(nil), f.colours...)
}

func TestLazyTrayPopoverControllerLifecycle(t *testing.T) {
	t.Run("startup creates 0 windows and pre-creation calls are safe no-ops", func(t *testing.T) {
		var createCalls, attachCalls, toggleCalls, visCalls atomic.Int32
		var trayVisible atomic.Bool
		ctrl := newLazyTrayPopoverController(lazyTrayPopoverControllerConfig{
			TrayVisible: &trayVisible,
			CreateWindow: func() trayPopoverWindow {
				createCalls.Add(1)
				return &fakeTrayPopoverWindow{}
			},
			AttachAndShow: func(_ trayPopoverWindow) { attachCalls.Add(1) },
			ToggleShown:   func() { toggleCalls.Add(1) },
			OnVisibility:  func() { visCalls.Add(1) },
		})

		if ctrl.Created() || createCalls.Load() != 0 {
			t.Fatalf("expected 0 tray windows created on startup, got created=%v calls=%d", ctrl.Created(), createCalls.Load())
		}

		// Theme sync, hide, and shutdown before first right-click must be safe no-ops.
		ctrl.SyncBackgroundColour(application.NewRGB(20, 20, 19))
		ctrl.Hide()
		if ctrl.Created() || createCalls.Load() != 0 || attachCalls.Load() != 0 || toggleCalls.Load() != 0 {
			t.Fatalf("expected theme-sync and hide before first right-click not to create tray window")
		}
		if visCalls.Load() != 1 || trayVisible.Load() {
			t.Fatalf("expected hide to sync visibility=false cleanly, visCalls=%d visible=%v", visCalls.Load(), trayVisible.Load())
		}

		ctrl.Shutdown()
		ctrl.OnRightClick()
		if ctrl.Created() || createCalls.Load() != 0 {
			t.Fatalf("expected Shutdown before first right-click to remain a safe no-op and block late creation")
		}
	})

	t.Run("first right-click creates once and subsequent right-clicks reuse window", func(t *testing.T) {
		now := time.Date(2026, 12, 10, 8, 0, 0, 0, time.UTC)
		var nowMu sync.Mutex
		getNow := func() time.Time {
			nowMu.Lock()
			defer nowMu.Unlock()
			return now
		}
		advance := func(d time.Duration) {
			nowMu.Lock()
			now = now.Add(d)
			nowMu.Unlock()
		}

		var createdWin *fakeTrayPopoverWindow
		var createCalls, attachCalls, toggleCalls atomic.Int32
		ctrl := newLazyTrayPopoverController(lazyTrayPopoverControllerConfig{
			CreateWindow: func() trayPopoverWindow {
				createCalls.Add(1)
				createdWin = &fakeTrayPopoverWindow{}
				return createdWin
			},
			AttachAndShow: func(_ trayPopoverWindow) { attachCalls.Add(1) },
			ToggleShown:   func() { toggleCalls.Add(1) },
			NowFn:         getNow,
		})

		// First right-click lazily creates, attaches, and shows once.
		ctrl.OnRightClick()
		if !ctrl.Created() || createCalls.Load() != 1 || attachCalls.Load() != 1 || toggleCalls.Load() != 0 {
			t.Fatalf("unexpected state after first right-click: created=%v create=%d attach=%d toggle=%d",
				ctrl.Created(), createCalls.Load(), attachCalls.Load(), toggleCalls.Load())
		}

		// Duplicate click within dedup window (50ms < 120ms) is ignored.
		advance(50 * time.Millisecond)
		ctrl.OnRightClick()
		if createCalls.Load() != 1 || toggleCalls.Load() != 0 {
			t.Fatalf("expected duplicate click within dedup window to be ignored")
		}

		// Subsequent right-clicks reuse existing window via ToggleShown.
		advance(300 * time.Millisecond)
		ctrl.OnRightClick()
		advance(300 * time.Millisecond)
		ctrl.OnRightClick()
		if createCalls.Load() != 1 || attachCalls.Load() != 1 || toggleCalls.Load() != 2 {
			t.Fatalf("expected reuse on subsequent right-clicks: create=%d attach=%d toggle=%d",
				createCalls.Load(), attachCalls.Load(), toggleCalls.Load())
		}

		// Theme sync and hide after creation operate on the live window.
		dark := application.NewRGB(20, 20, 19)
		ctrl.SyncBackgroundColour(dark)
		ctrl.Hide()
		hides, colours := createdWin.stats()
		if hides != 1 || len(colours) != 1 || colours[0] != dark {
			t.Fatalf("unexpected post-creation window calls: hides=%d colours=%+v", hides, colours)
		}

		// Hide cooldown suppresses immediate reopen within 220ms.
		advance(100 * time.Millisecond)
		ctrl.OnRightClick()
		if toggleCalls.Load() != 2 {
			t.Fatalf("expected reopen within hide cooldown to be suppressed, got toggle=%d", toggleCalls.Load())
		}
	})

	t.Run("concurrent first right-clicks create strictly one window and apply pending theme", func(t *testing.T) {
		var createCalls, attachCalls atomic.Int32
		startedCreate := make(chan struct{})
		releaseCreate := make(chan struct{})
		var win *fakeTrayPopoverWindow

		// Advance clock per call so every concurrent caller passes toggleGuard and hits the mutex race path.
		var tick atomic.Int64
		base := time.Date(2026, 12, 10, 9, 0, 0, 0, time.UTC)

		ctrl := newLazyTrayPopoverController(lazyTrayPopoverControllerConfig{
			CreateWindow: func() trayPopoverWindow {
				if createCalls.Add(1) == 1 {
					close(startedCreate)
					<-releaseCreate
				}
				w := &fakeTrayPopoverWindow{}
				win = w
				return w
			},
			AttachAndShow: func(_ trayPopoverWindow) { attachCalls.Add(1) },
			NowFn: func() time.Time {
				n := tick.Add(1)
				return base.Add(time.Duration(n) * time.Second)
			},
		})

		var wg sync.WaitGroup
		wg.Add(1)
		go func() {
			defer wg.Done()
			ctrl.OnRightClick()
		}()

		<-startedCreate
		// Concurrent right-clicks and theme update while creation is in flight.
		dark := application.NewRGB(20, 20, 19)
		ctrl.SyncBackgroundColour(dark)
		for i := 0; i < 6; i++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				ctrl.OnRightClick()
			}()
		}
		time.Sleep(20 * time.Millisecond)
		close(releaseCreate)
		wg.Wait()

		if createCalls.Load() != 1 || attachCalls.Load() != 1 {
			t.Fatalf("expected strictly 1 lazy window creation under concurrency, got create=%d attach=%d",
				createCalls.Load(), attachCalls.Load())
		}
		_, colours := win.stats()
		if len(colours) != 1 || colours[0] != dark {
			t.Fatalf("expected pending theme colour applied after concurrent creation, got %+v", colours)
		}
	})

	t.Run("native linux menu fallback never creates tray webview window", func(t *testing.T) {
		var createCalls atomic.Int32
		ctrl := newLazyTrayPopoverController(lazyTrayPopoverControllerConfig{
			UseNativeMenu: true,
			CreateWindow: func() trayPopoverWindow {
				createCalls.Add(1)
				return &fakeTrayPopoverWindow{}
			},
		})
		ctrl.OnRightClick()
		if ctrl.Created() || createCalls.Load() != 0 {
			t.Fatalf("expected 0 webview windows on native menu fallback")
		}
	})
}
