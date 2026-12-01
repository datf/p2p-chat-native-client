package ui

import "fyne.io/fyne/v2"

// TrayController abstracts the OS system tray icon lifecycle so desktop builds
// can show/remove the tray icon dynamically and UI tests can verify every transition.
type TrayController interface {
	Show(menu *fyne.Menu)
	Remove()
}
