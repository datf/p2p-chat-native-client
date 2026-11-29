package ui

import (
	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/widget"
	"github.com/datf/p2p-chat-native-client/internal/media"
)

// ShowAudioDeviceMenu opens a popup menu with Microphone and Speaker submenus.
func ShowAudioDeviceMenu(win fyne.Window, anchor fyne.CanvasObject, med *media.Manager, onAudioInput func(id string), onAudioOutput func(id string)) {
	if win == nil || med == nil {
		return
	}
	inDevs := med.AudioInputs()
	inItems := make([]*fyne.MenuItem, 0, len(inDevs))
	for _, d := range inDevs {
		dev := d
		item := fyne.NewMenuItem(dev.Name, func() {
			_ = med.SetAudioInputDevice(dev.ID)
			if onAudioInput != nil {
				onAudioInput(dev.ID)
			}
		})
		item.Checked = (med.AudioInputID == dev.ID)
		inItems = append(inItems, item)
	}

	outDevs := med.AudioOutputs()
	outItems := make([]*fyne.MenuItem, 0, len(outDevs))
	for _, d := range outDevs {
		dev := d
		item := fyne.NewMenuItem(dev.Name, func() {
			_ = med.SetAudioOutputDevice(dev.ID)
			if onAudioOutput != nil {
				onAudioOutput(dev.ID)
			}
		})
		item.Checked = (med.AudioOutID == dev.ID)
		outItems = append(outItems, item)
	}

	inParent := fyne.NewMenuItem("Input Device", nil)
	inParent.ChildMenu = fyne.NewMenu("", inItems...)
	outParent := fyne.NewMenuItem("Output Device", nil)
	outParent.ChildMenu = fyne.NewMenu("", outItems...)

	menu := fyne.NewMenu("", inParent, outParent)
	pos := fyne.NewPos(100, 100)
	if anchor != nil {
		pos = fyne.CurrentApp().Driver().AbsolutePositionForObject(anchor)
		pos.Y += anchor.Size().Height
	}
	widget.ShowPopUpMenuAtPosition(menu, win.Canvas(), pos)
}

// ShowCameraDeviceMenu opens a popup menu listing selectable camera devices.
func ShowCameraDeviceMenu(win fyne.Window, anchor fyne.CanvasObject, med *media.Manager, onVideoInput func(id string)) {
	if win == nil || med == nil {
		return
	}
	devs := med.VideoInputs()
	items := make([]*fyne.MenuItem, 0, len(devs))
	for _, d := range devs {
		dev := d
		item := fyne.NewMenuItem(dev.Name, func() {
			_ = med.SetVideoInputDevice(dev.ID)
			if onVideoInput != nil {
				onVideoInput(dev.ID)
			}
		})
		item.Checked = (med.VideoInputID == dev.ID)
		items = append(items, item)
	}
	menu := fyne.NewMenu("", items...)
	pos := fyne.NewPos(100, 100)
	if anchor != nil {
		pos = fyne.CurrentApp().Driver().AbsolutePositionForObject(anchor)
		pos.Y += anchor.Size().Height
	}
	widget.ShowPopUpMenuAtPosition(menu, win.Canvas(), pos)
}
