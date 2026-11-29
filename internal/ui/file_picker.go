package ui

import (
	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/dialog"
)

type modalWindowLayout struct{}

func (l *modalWindowLayout) MinSize(_ []fyne.CanvasObject) fyne.Size {
	return fyne.NewSize(720, 520)
}

func (l *modalWindowLayout) Layout(objects []fyne.CanvasObject, size fyne.Size) {
	for _, o := range objects {
		o.Resize(size)
		o.Move(fyne.NewPos(0, 0))
	}
}

// ShowDesktopModalFilePicker opens a dedicated 720x520 modal window hosting Fyne's file open dialog.
func ShowDesktopModalFilePicker(parent fyne.Window, title string, onChosen func(fyne.URIReadCloser, error)) {
	app := fyne.CurrentApp()
	if app == nil {
		dialog.ShowFileOpen(onChosen, parent)
		return
	}
	if title == "" {
		title = "Select File"
	}
	modalWin := app.NewWindow(title)
	modalWin.Resize(fyne.NewSize(720, 520))
	modalWin.CenterOnScreen()

	fd := dialog.NewFileOpen(func(r fyne.URIReadCloser, err error) {
		modalWin.Close()
		if onChosen != nil {
			onChosen(r, err)
		}
	}, modalWin)
	fd.Resize(fyne.NewSize(720, 520))
	modalWin.Show()
	fd.Show()
}
