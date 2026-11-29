package ui

import (
	"fmt"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"
	"github.com/datf/p2p-chat-native-client/internal/debuglog"
)

// NewDebugWindow creates a secondary diagnostic window inspecting live routed cotilla.Packet
// traffic, signaling, calls, and system log events via a virtualized widget.List.
func NewDebugWindow(app fyne.App, dbg *debuglog.Logger) fyne.Window {
	win := app.NewWindow("Cotilla Protocol Inspector (--debug)")
	win.Resize(fyne.NewSize(920, 560))

	var filtered []debuglog.Entry
	searchEntry := widget.NewEntry()
	searchEntry.SetPlaceHolder("Filter by protocol, port, peer, or summary...")

	protoSelect := widget.NewSelect([]string{"ALL", "SIGNALING", "PACKET", "CALL", "SYSTEM"}, nil)
	protoSelect.Selected = "ALL"

	dirSelect := widget.NewSelect([]string{"ALL", "IN", "OUT", "INTERNAL"}, nil)
	dirSelect.Selected = "ALL"

	autoScroll := widget.NewCheck("Auto-scroll", nil)
	autoScroll.SetChecked(true)

	details := widget.NewMultiLineEntry()
	details.Wrapping = fyne.TextWrapWord

	list := widget.NewList(
		func() int { return len(filtered) },
		func() fyne.CanvasObject {
			return widget.NewLabel("00:00:00 [PACKET/IN] (port) summary")
		},
		func(id widget.ListItemID, obj fyne.CanvasObject) {
			if id < 0 || id >= len(filtered) {
				return
			}
			e := filtered[id]
			obj.(*widget.Label).SetText(fmt.Sprintf("%s [%s/%s] (%s) %s",
				e.Timestamp.Format("15:04:05"), e.Protocol, e.Direction, e.Port, e.Summary))
		},
	)
	list.OnSelected = func(id widget.ListItemID) {
		if id >= 0 && id < len(filtered) {
			e := filtered[id]
			if e.Details != "" {
				details.SetText(e.Details)
			} else {
				details.SetText(fmt.Sprintf("%s -> %s: %s", e.Source, e.Destination, e.Summary))
			}
		}
	}

	reload := func() {
		filtered = dbg.Filter(searchEntry.Text, protoSelect.Selected, dirSelect.Selected)
		list.Refresh()
		if autoScroll.Checked && len(filtered) > 0 {
			list.ScrollToBottom()
		}
	}

	searchEntry.OnChanged = func(_ string) { reload() }
	protoSelect.OnChanged = func(_ string) { reload() }
	dirSelect.OnChanged = func(_ string) { reload() }

	clearBtn := widget.NewButtonWithIcon("Clear", theme.DeleteIcon(), func() {
		dbg.Clear()
		details.SetText("")
		reload()
	})
	copyBtn := widget.NewButtonWithIcon("Copy Details", theme.ContentCopyIcon(), func() {
		if details.Text != "" {
			win.Clipboard().SetContent(details.Text)
		}
	})

	dbg.AddListener(func(_ debuglog.Entry) {
		fyne.Do(func() { reload() })
	})

	top := container.NewBorder(
		nil, nil, nil,
		container.NewHBox(protoSelect, dirSelect, autoScroll, clearBtn),
		searchEntry,
	)
	detailsPane := container.NewBorder(
		container.NewBorder(nil, nil, widget.NewLabelWithStyle("Inspector Details", fyne.TextAlignLeading, fyne.TextStyle{Bold: true}), copyBtn),
		nil, nil, nil,
		details,
	)
	split := container.NewVSplit(list, detailsPane)
	split.Offset = 0.65
	win.SetContent(container.NewBorder(top, nil, nil, nil, split))
	win.SetCloseIntercept(func() {
		win.Hide()
	})
	reload()
	return win
}
