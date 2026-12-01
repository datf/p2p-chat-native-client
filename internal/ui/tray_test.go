package ui

import (
	"testing"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/test"
	"fyne.io/fyne/v2/widget"
	"github.com/datf/p2p-chat-native-client/internal/debuglog"
	"github.com/datf/p2p-chat-native-client/internal/media"
	"github.com/datf/p2p-chat-native-client/internal/session"
	"github.com/datf/p2p-chat-native-client/internal/store"
)

type spyTrayController struct {
	visible     bool
	menu        *fyne.Menu
	showCalls   int
	removeCalls int
}

func (s *spyTrayController) Show(menu *fyne.Menu) {
	s.visible = true
	s.menu = menu
	s.showCalls++
}

func (s *spyTrayController) Remove() {
	s.visible = false
	s.menu = nil
	s.removeCalls++
}

func (s *spyTrayController) clickMenuItem(t *testing.T, label string) {
	t.Helper()
	if !s.visible || s.menu == nil {
		t.Fatalf("tray icon is not visible when attempting to click %q", label)
	}
	for _, item := range s.menu.Items {
		if item.Label == label {
			if item.Action == nil {
				t.Fatalf("tray menu item %q has nil Action", label)
			}
			item.Action()
			return
		}
	}
	t.Fatalf("tray menu item %q not found", label)
}

// spyWindow wraps a Fyne test window to faithfully simulate desktop OS window-close behavior:
// when a close intercept is installed, closing invokes the intercept; otherwise it closes the window.
type spyWindow struct {
	fyne.Window
	closeIntercept func()
	onClosed       func()
	hidden         bool
	closed         bool
}

func newSpyWindow() *spyWindow {
	w := test.NewWindow(nil)
	w.Resize(fyne.NewSize(1024, 680))
	return &spyWindow{Window: w}
}

func (w *spyWindow) SetCloseIntercept(cb func()) {
	w.closeIntercept = cb
	w.Window.SetCloseIntercept(cb)
}

func (w *spyWindow) SetOnClosed(cb func()) {
	w.onClosed = cb
	w.Window.SetOnClosed(cb)
}

func (w *spyWindow) Hide() {
	w.hidden = true
	w.Window.Hide()
}

func (w *spyWindow) Show() {
	w.hidden = false
	w.Window.Show()
}

func (w *spyWindow) Close() {
	w.closed = true
	w.Window.Close()
}

// simulateUserClose mimics clicking the OS window close button (X).
func (w *spyWindow) simulateUserClose() {
	if w.closeIntercept != nil {
		w.closeIntercept()
		return
	}
	w.Close()
}

type trayTestEnv struct {
	app   fyne.App
	win   *spyWindow
	tray  *spyTrayController
	shell *AppShell
	quit  bool
}

func newTrayTestEnv(t *testing.T, enableTrayFlag bool, preseedPref *bool) *trayTestEnv {
	t.Helper()
	app := test.NewApp()
	if preseedPref != nil {
		app.Preferences().SetBool(prefTrayEnabledKey, *preseedPref)
	}
	win := newSpyWindow()
	st := store.NewAppState()
	dbg := debuglog.New()
	med := media.NewManager(true)
	mgr := session.NewManager(st, dbg, med)
	mgr.SetSignalingURL("")

	tray := &spyTrayController{}
	env := &trayTestEnv{
		app:  app,
		win:  win,
		tray: tray,
	}
	env.shell = NewAppShellWithOptions(app, win, st, mgr, med, AppShellOptions{
		EnableTray: enableTrayFlag,
		Tray:       tray,
		OnQuit: func() {
			env.quit = true
		},
	})
	t.Cleanup(func() {
		mgr.Close()
		app.Quit()
	})
	return env
}

// toggleTrayInSettings opens the Settings dialog, navigates to Network & Appearance,
// finds the System Tray checkbox, and sets it to wantChecked.
func toggleTrayInSettings(t *testing.T, env *trayTestEnv, wantChecked bool) {
	t.Helper()
	test.Tap(env.shell.Welcome.SettingsBtn)

	overlays := env.win.Canvas().Overlays().List()
	if len(overlays) == 0 {
		t.Fatal("expected Settings dialog overlay to be open")
	}
	dlgRoot := overlays[len(overlays)-1]

	// Select "Network & Appearance" (index 3) in the Settings category list.
	var catList *widget.List
	walkCanvasObjects(t, dlgRoot, func(o fyne.CanvasObject) {
		if l, ok := o.(*widget.List); ok && catList == nil {
			catList = l
		}
	})
	if catList == nil {
		t.Fatal("expected category widget.List in Settings dialog")
	}
	catList.Select(3)

	// Find the System Tray checkbox and toggle it via test.Tap if needed.
	var trayCheck *widget.Check
	walkCanvasObjects(t, dlgRoot, func(o fyne.CanvasObject) {
		if chk, ok := o.(*widget.Check); ok && chk.Text == "Keep running in system tray when closing window" {
			trayCheck = chk
		}
	})
	if trayCheck == nil {
		t.Fatal("expected System Tray checkbox in Network & Appearance settings")
	}
	if trayCheck.Checked != wantChecked {
		test.Tap(trayCheck)
	}
	if trayCheck.Checked != wantChecked {
		t.Fatalf("trayCheck.Checked = %v, want %v", trayCheck.Checked, wantChecked)
	}
}

func walkCanvasObjects(t *testing.T, root fyne.CanvasObject, visit func(fyne.CanvasObject)) {
	if root == nil {
		return
	}
	visit(root)
	switch v := root.(type) {
	case *fyne.Container:
		for _, child := range v.Objects {
			walkCanvasObjects(t, child, visit)
		}
	case fyne.Widget:
		if r := test.TempWidgetRenderer(t, v); r != nil {
			for _, child := range r.Objects() {
				walkCanvasObjects(t, child, visit)
			}
		}
	}
}

func TestTrayDisabled_NoIconAndClosingWindowQuitsApp(t *testing.T) {
	env := newTrayTestEnv(t, false, nil)

	if env.tray.visible {
		t.Fatal("expected no tray icon when tray is disabled")
	}
	env.win.simulateUserClose()

	if !env.win.closed {
		t.Fatal("expected window to close when tray is disabled")
	}
	if !env.quit {
		t.Fatal("expected app to quit when closing window with tray disabled")
	}
}

func TestTrayEnabled_ShowsIconKeepsAppAliveOnCloseAndQuitsFromTray(t *testing.T) {
	env := newTrayTestEnv(t, true, nil)

	if !env.tray.visible {
		t.Fatal("expected tray icon to be added when opening app with tray enabled")
	}

	// Closing window hides it instead of quitting.
	env.win.simulateUserClose()
	if !env.win.hidden {
		t.Fatal("expected window to be hidden when closed with tray enabled")
	}
	if env.quit {
		t.Fatal("expected app to stay running when closing window with tray enabled")
	}

	// Clicking "Show Cotilla" in tray restores the window.
	env.tray.clickMenuItem(t, "Show Cotilla")
	if env.win.hidden {
		t.Fatal("expected window to be restored after clicking Show Cotilla in tray")
	}

	// Clicking "Quit" in tray quits the app and removes the tray icon.
	env.tray.clickMenuItem(t, "Quit")
	if !env.quit {
		t.Fatal("expected app to quit after clicking Quit in tray menu")
	}
	if env.tray.visible {
		t.Fatal("expected tray icon to be removed on Quit")
	}
}

func TestTrayDisabledThenEnabledInSettings_AddsIconKeepsAliveAndQuitsFromTray(t *testing.T) {
	env := newTrayTestEnv(t, false, nil)

	if env.tray.visible {
		t.Fatal("expected no tray icon initially when tray is disabled")
	}

	// Enable tray in Settings UI.
	toggleTrayInSettings(t, env, true)

	if !env.tray.visible {
		t.Fatal("expected tray icon to be added immediately after enabling in Settings")
	}
	if !env.app.Preferences().BoolWithFallback(prefTrayEnabledKey, false) {
		t.Fatal("expected cotilla.tray.enabled preference to be persisted as true")
	}

	// Closing the window now hides instead of quitting.
	env.win.simulateUserClose()
	if !env.win.hidden {
		t.Fatal("expected window to hide on close after enabling tray in Settings")
	}
	if env.quit {
		t.Fatal("expected app NOT to quit on window close after enabling tray in Settings")
	}

	// Quitting from the tray icon works.
	env.tray.clickMenuItem(t, "Quit")
	if !env.quit {
		t.Fatal("expected app to quit when clicking Quit in tray menu")
	}
}

func TestTrayEnabledThenDisabledInSettings_RemovesIconAndClosingWindowQuitsApp(t *testing.T) {
	env := newTrayTestEnv(t, true, nil)

	if !env.tray.visible {
		t.Fatal("expected tray icon to be present initially when tray is enabled")
	}

	// Disable tray in Settings UI.
	toggleTrayInSettings(t, env, false)

	if env.tray.visible {
		t.Fatal("expected tray icon to be removed after disabling in Settings")
	}
	if env.tray.removeCalls == 0 {
		t.Fatal("expected tray.Remove() to be called when disabling tray")
	}
	if env.app.Preferences().BoolWithFallback(prefTrayEnabledKey, true) {
		t.Fatal("expected cotilla.tray.enabled preference to be persisted as false")
	}

	// Closing the window now closes and quits the app.
	env.win.simulateUserClose()
	if !env.win.closed {
		t.Fatal("expected window to close after disabling tray in Settings")
	}
	if !env.quit {
		t.Fatal("expected app to quit when closing window after disabling tray")
	}
}

func TestTrayPreferenceRestoredOnStartup(t *testing.T) {
	enabled := true
	env := newTrayTestEnv(t, false, &enabled)

	if !env.tray.visible {
		t.Fatal("expected tray icon to be added on startup when persisted preference is true")
	}
	env.win.simulateUserClose()
	if env.quit {
		t.Fatal("expected app to stay running on window close when persisted tray preference is true")
	}
	env.tray.clickMenuItem(t, "Quit")
	if !env.quit {
		t.Fatal("expected app to quit from tray menu")
	}
}
