//go:build android || ios || wasm

package ui

import "fyne.io/fyne/v2"

type noopTrayController struct{}

func newDefaultTrayController(_ fyne.App) TrayController { return noopTrayController{} }

func (noopTrayController) Show(_ *fyne.Menu) {}
func (noopTrayController) Remove()           {}
