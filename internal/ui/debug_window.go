package ui

import (
	"fmt"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/layout"
	"fyne.io/fyne/v2/widget"
	evaui "github.com/datf/fyne-evaui"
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

	protoSelect := evaui.NewSelect([]string{"ALL", "SIGNALING", "PACKET", "CALL", "SYSTEM"}, nil)
	protoSelect.Role = evaui.RoleInformation
	protoSelect.Selected = "ALL"

	dirSelect := evaui.NewSelect([]string{"ALL", "IN", "OUT", "INTERNAL"}, nil)
	dirSelect.Role = evaui.RoleInformation
	dirSelect.Selected = "ALL"

	autoScroll := evaui.NewCheckbox("AUTO-SCROLL", nil)
	autoScroll.Role = evaui.RoleInformation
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

	clearBtn := evaui.NewButton("CLEAR", evaui.RoleAlert, func() {
		dbg.Clear()
		details.SetText("")
		reload()
	})
	copyBtn := evaui.NewButton("COPY DETAILS", evaui.RoleInformation, func() {
		if details.Text != "" {
			win.Clipboard().SetContent(details.Text)
		}
	})
	copyBtn.Compact = true

	dbg.AddListener(func(_ debuglog.Entry) {
		fyne.Do(func() { reload() })
	})

	top := container.NewBorder(
		nil, NewRule(), nil,
		container.NewHBox(protoSelect, dirSelect, autoScroll, clearBtn),
		searchEntry,
	)
	detailsBody := container.NewBorder(
		container.NewHBox(layout.NewSpacer(), copyBtn),
		nil, nil, nil,
		details,
	)
	detailsPanel := evaui.NewPanel("INSPECTOR DETAILS", evaui.RoleInformation, detailsBody)
	detailsPanel.Tight = true

	split := container.NewVSplit(list, detailsPanel)
	split.Offset = 0.65
	win.SetContent(container.NewBorder(top, nil, nil, nil, split))
	win.SetCloseIntercept(func() {
		win.Hide()
	})
	reload()
	return win
}
