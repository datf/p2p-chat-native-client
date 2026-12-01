//go:build !android && !ios && !wasm

package ui

import (
	"sync"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/driver/desktop"
	"fyne.io/systray"
)

type desktopTrayController struct {
	mu      sync.Mutex
	app     fyne.App
	showing bool
}

func newDefaultTrayController(app fyne.App) TrayController {
	return &desktopTrayController{app: app}
}

func (t *desktopTrayController) Show(menu *fyne.Menu) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if deskApp, ok := t.app.(desktop.App); ok {
		deskApp.SetSystemTrayMenu(menu)
		t.showing = true
	}
}

func (t *desktopTrayController) Remove() {
	t.mu.Lock()
	defer t.mu.Unlock()
	if !t.showing {
		return
	}
	t.showing = false
	systray.ResetMenu()
	systray.Quit()
}
