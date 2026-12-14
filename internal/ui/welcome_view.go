package ui

import (
	"fmt"
	"strings"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/layout"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"
	"github.com/datf/p2p-chat-native-client/internal/store"
)

// WelcomeView renders the onboarding screen: Create Burner Room, Join via Invite Link/Hash,
// Recent Spaces list, and Settings trigger.
type WelcomeView struct {
	Root              fyne.CanvasObject
	RoomNameEntry     *widget.Entry
	RoomDescEntry     *widget.Entry
	CreateBtn         *widget.Button
	JoinEntry         *widget.Entry
	JoinBtn           *widget.Button
	ImportBtn         *widget.Button
	SettingsBtn       *widget.Button
	RecentList        *widget.List
	recent            []store.RecentRoom
	onJoinRecent      func(link string)
	onJoinRecentRoom  func(r store.RecentRoom)
	onCreateWithProps func(name, desc string)
}

// SetOnJoinRecentRoom registers a handler invoked when the user clicks a Recent Space entry.
func (v *WelcomeView) SetOnJoinRecentRoom(fn func(r store.RecentRoom)) {
	v.onJoinRecentRoom = fn
}

// SetOnCreateWithProps registers a handler invoked with optional room name & description.
func (v *WelcomeView) SetOnCreateWithProps(fn func(name, desc string)) {
	v.onCreateWithProps = fn
}

// NewWelcomeView builds the Welcome screen bound to state and callbacks.
func NewWelcomeView(
	state *store.AppState,
	onCreate func(),
	onJoin func(link string),
	onImportSeed func(),
	onSettings func(),
) *WelcomeView {
	v := &WelcomeView{
		onJoinRecent: onJoin,
	}

	title := widget.NewLabelWithStyle("Cotilla", fyne.TextAlignCenter, fyne.TextStyle{Bold: true})
	subtitle := widget.NewLabelWithStyle(
		"Ephemeral, zero-knowledge P2P burner rooms with MLS & SFrame A/V.",
		fyne.TextAlignCenter,
		fyne.TextStyle{Italic: true},
	)
	subtitle.Wrapping = fyne.TextWrapWord

	idLabel := widget.NewLabelWithData(state.SelfShort)
	idRow := container.NewHBox(
		layout.NewSpacer(),
		widget.NewLabel("Identity:"),
		idLabel,
		layout.NewSpacer(),
	)

	v.RoomNameEntry = widget.NewEntry()
	v.RoomNameEntry.SetPlaceHolder("Optional space name (e.g., Design Sync)")
	v.RoomDescEntry = widget.NewEntry()
	v.RoomDescEntry.SetPlaceHolder("Optional description")
	v.CreateBtn = widget.NewButtonWithIcon("Create Burner Room", theme.ContentAddIcon(), func() {
		name := strings.TrimSpace(v.RoomNameEntry.Text)
		desc := strings.TrimSpace(v.RoomDescEntry.Text)
		if v.onCreateWithProps != nil {
			v.onCreateWithProps(name, desc)
		} else if onCreate != nil {
			onCreate()
		}
	})
	v.CreateBtn.Importance = widget.HighImportance

	v.JoinEntry = widget.NewEntry()
	v.JoinEntry.SetPlaceHolder("Paste invite URL or #room=...&key=...&sig=...")
	v.JoinBtn = widget.NewButtonWithIcon("Join Room", theme.LoginIcon(), func() {
		link := strings.TrimSpace(v.JoinEntry.Text)
		if link != "" && onJoin != nil {
			onJoin(link)
		}
	})
	v.JoinEntry.OnSubmitted = func(text string) {
		if strings.TrimSpace(text) != "" && onJoin != nil {
			onJoin(strings.TrimSpace(text))
		}
	}

	v.ImportBtn = widget.NewButtonWithIcon("Import Seed", theme.FolderOpenIcon(), onImportSeed)
	v.SettingsBtn = widget.NewButtonWithIcon("Settings", theme.SettingsIcon(), onSettings)

	v.RecentList = widget.NewList(
		func() int { return len(v.recent) },
		func() fyne.CanvasObject {
			return container.NewBorder(nil, nil,
				widget.NewIcon(theme.HistoryIcon()),
				widget.NewLabel(""),
				widget.NewLabel("Room"),
			)
		},
		func(id widget.ListItemID, obj fyne.CanvasObject) {
			if id < 0 || id >= len(v.recent) {
				return
			}
			r := v.recent[id]
			c := obj.(*fyne.Container)
			titleLbl := c.Objects[0].(*widget.Label)
			timeLbl := c.Objects[2].(*widget.Label)
			titleLbl.SetText("# " + r.Name)
			timeLbl.SetText(formatRelativeTime(r.JoinedAt))
		},
	)
	v.RecentList.OnSelected = func(id widget.ListItemID) {
		v.RecentList.UnselectAll()
		if id >= 0 && id < len(v.recent) {
			if v.onJoinRecentRoom != nil {
				v.onJoinRecentRoom(v.recent[id])
			} else if v.onJoinRecent != nil {
				v.onJoinRecent(v.recent[id].Link)
			}
		}
	}

	recentCard := container.NewBorder(
		widget.NewLabelWithStyle("Recent Spaces", fyne.TextAlignLeading, fyne.TextStyle{Bold: true}),
		nil, nil, nil,
		container.NewGridWrap(fyne.NewSize(420, 150), v.RecentList),
	)

	joinBox := container.NewBorder(nil, nil, nil, v.JoinBtn, v.JoinEntry)
	card := container.NewVBox(
		title,
		subtitle,
		idRow,
		widget.NewSeparator(),
		v.RoomNameEntry,
		v.RoomDescEntry,
		v.CreateBtn,
		widget.NewLabelWithStyle("Join via Invite Link", fyne.TextAlignLeading, fyne.TextStyle{Bold: true}),
		joinBox,
		widget.NewSeparator(),
		recentCard,
		container.NewHBox(v.ImportBtn, layout.NewSpacer(), v.SettingsBtn),
	)

	v.Root = container.NewCenter(container.NewPadded(card))
	v.RefreshRecent(state.RecentRoomsSnapshot())
	return v
}

// RefreshRecent updates the recent spaces list data.
func (v *WelcomeView) RefreshRecent(rooms []store.RecentRoom) {
	v.recent = append([]store.RecentRoom(nil), rooms...)
	v.RecentList.Refresh()
}

func formatRelativeTime(unixMs int64) string {
	if unixMs <= 0 {
		return ""
	}
	d := time.Since(time.UnixMilli(unixMs))
	switch {
	case d < time.Minute:
		return "just now"
	case d < time.Hour:
		return fmt.Sprintf("%dm ago", int(d.Minutes()))
	case d < 24*time.Hour:
		return fmt.Sprintf("%dh ago", int(d.Hours()))
	default:
		return fmt.Sprintf("%dd ago", int(d.Hours()/24))
	}
}
