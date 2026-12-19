package ui

import (
	"fyne.io/fyne/v2"
	evaui "github.com/datf/fyne-evaui"
	"github.com/datf/p2p-chat-native-client/internal/media"
)

// ShowCallDevicesMenu opens a unified EVA-UI Alternative-role (Blue) context menu
// combining Input Device, Output Device, Camera, and (desktop only) Switch Shared Screen.
func ShowCallDevicesMenu(
	win fyne.Window,
	anchor fyne.CanvasObject,
	med *media.Manager,
	screenActive bool,
	isMobile bool,
	onAudioInput func(id string),
	onAudioOutput func(id string),
	onVideoInput func(id string),
	onSwitchScreen func(),
) *evaui.ContextMenu {
	if win == nil || med == nil {
		return nil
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

	camDevs := med.VideoInputs()
	camItems := make([]*fyne.MenuItem, 0, len(camDevs))
	for _, d := range camDevs {
		dev := d
		item := fyne.NewMenuItem(dev.Name, func() {
			_ = med.SetVideoInputDevice(dev.ID)
			if onVideoInput != nil {
				onVideoInput(dev.ID)
			}
		})
		item.Checked = (med.VideoInputID == dev.ID)
		camItems = append(camItems, item)
	}

	inParent := fyne.NewMenuItem("INPUT DEVICE", nil)
	inParent.ChildMenu = fyne.NewMenu("MICROPHONES", inItems...)

	outParent := fyne.NewMenuItem("OUTPUT DEVICE", nil)
	outParent.ChildMenu = fyne.NewMenu("SPEAKERS", outItems...)

	camParent := fyne.NewMenuItem("CAMERA", nil)
	camParent.ChildMenu = fyne.NewMenu("CAMERAS", camItems...)

	menuItems := []*fyne.MenuItem{inParent, outParent, camParent}
	if !isMobile {
		switchItem := fyne.NewMenuItem("SWITCH SHARED SCREEN", func() {
			if onSwitchScreen != nil {
				onSwitchScreen()
			}
		})
		switchItem.Disabled = !screenActive
		menuItems = append(menuItems, fyne.NewMenuItemSeparator(), switchItem)
	}

	menu := fyne.NewMenu("DEVICES", menuItems...)
	pos := fyne.NewPos(100, 100)
	if anchor != nil {
		pos = fyne.CurrentApp().Driver().AbsolutePositionForObject(anchor)
		pos.Y += anchor.Size().Height
	}
	return evaui.ShowContextMenuWithRole(menu, win.Canvas(), pos, evaui.RoleAlternative)
}

// ShowAudioDeviceMenu opens a Blue EVA-UI context menu with Microphone and Speaker submenus.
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

	inParent := fyne.NewMenuItem("INPUT DEVICE", nil)
	inParent.ChildMenu = fyne.NewMenu("MICROPHONES", inItems...)
	outParent := fyne.NewMenuItem("OUTPUT DEVICE", nil)
	outParent.ChildMenu = fyne.NewMenu("SPEAKERS", outItems...)

	menu := fyne.NewMenu("AUDIO DEVICES", inParent, outParent)
	pos := fyne.NewPos(100, 100)
	if anchor != nil {
		pos = fyne.CurrentApp().Driver().AbsolutePositionForObject(anchor)
		pos.Y += anchor.Size().Height
	}
	evaui.ShowContextMenuWithRole(menu, win.Canvas(), pos, evaui.RoleAlternative)
}

// ShowCameraDeviceMenu opens a Blue EVA-UI context menu listing selectable camera devices.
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
	menu := fyne.NewMenu("CAMERAS", items...)
	pos := fyne.NewPos(100, 100)
	if anchor != nil {
		pos = fyne.CurrentApp().Driver().AbsolutePositionForObject(anchor)
		pos.Y += anchor.Size().Height
	}
	evaui.ShowContextMenuWithRole(menu, win.Canvas(), pos, evaui.RoleAlternative)
}
