package ui

import (
	"fmt"
	"strings"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/layout"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"
	"github.com/datf/p2p-chat-native-client/internal/store"
)

// ChatFeedCallbacks groups user actions triggered from the chat feed.
type ChatFeedCallbacks struct {
	OnSend      func(text string)
	OnAttach    func()
	OnDownload  func(fileID string)
	OnSaveFile  func(item store.MessageItem)
	OnInvite    func()
	OnRotateKey func()
	OnCall      func()
	OnSettings  func()
	OnLeave     func()
}

// ChatFeedView renders the room header, eviction lockout banner, virtualized message list
// with on-demand attachment controls, and the message composer.
type ChatFeedView struct {
	Root        fyne.CanvasObject
	MessageList *widget.List
	Input       *widget.Entry
	SendBtn     *widget.Button
	AttachBtn   *widget.Button
	InviteBtn   *widget.Button
	RotateBtn   *widget.Button
	CallBtn     *widget.Button
	SettingsBtn *widget.Button
	LeaveBtn    *widget.Button
	EvictBanner *fyne.Container
	EpochBadge  *widget.Label
	PeerBadge   *widget.Label

	messages []store.MessageItem
	cb       ChatFeedCallbacks
}

// NewChatFeedView constructs the chat feed bound to state and callbacks.
func NewChatFeedView(state *store.AppState, cb ChatFeedCallbacks) *ChatFeedView {
	v := &ChatFeedView{cb: cb}

	titleLbl := widget.NewLabelWithData(state.ActiveSessionTitle)
	titleLbl.TextStyle = fyne.TextStyle{Bold: true}
	v.EpochBadge = widget.NewLabel("Epoch 0")
	v.PeerBadge = widget.NewLabel("0 peers")

	v.InviteBtn = widget.NewButtonWithIcon("Invite", theme.ContentCopyIcon(), cb.OnInvite)
	v.RotateBtn = widget.NewButtonWithIcon("Rotate", theme.ViewRefreshIcon(), cb.OnRotateKey)
	v.CallBtn = widget.NewButtonWithIcon("Call", theme.MediaVideoIcon(), cb.OnCall)
	v.SettingsBtn = widget.NewButtonWithIcon("", theme.SettingsIcon(), cb.OnSettings)
	v.LeaveBtn = widget.NewButtonWithIcon("Leave", theme.LogoutIcon(), cb.OnLeave)
	v.LeaveBtn.Importance = widget.DangerImportance

	header := container.NewBorder(nil, widget.NewSeparator(),
		container.NewHBox(titleLbl, v.EpochBadge, v.PeerBadge),
		container.NewHBox(v.InviteBtn, v.RotateBtn, v.CallBtn, v.SettingsBtn, v.LeaveBtn),
		layout.NewSpacer(),
	)

	evictLbl := widget.NewLabelWithStyle(
		"You were evicted from this group room. Sending is disabled here, but isolated 1:1 DMs remain active.",
		fyne.TextAlignCenter,
		fyne.TextStyle{Bold: true},
	)
	evictLbl.Wrapping = fyne.TextWrapWord
	v.EvictBanner = container.NewPadded(evictLbl)
	v.EvictBanner.Hide()

	v.MessageList = widget.NewList(
		func() int { return len(v.messages) },
		func() fyne.CanvasObject {
			author := widget.NewLabelWithStyle("author", fyne.TextAlignLeading, fyne.TextStyle{Bold: true})
			ts := widget.NewLabel("00:00")
			body := widget.NewLabel("message")
			body.Wrapping = fyne.TextWrapWord
			prog := widget.NewProgressBar()
			prog.Hide()
			actionBtn := widget.NewButton("Download", nil)
			actionBtn.Hide()
			topRow := container.NewHBox(author, ts, layout.NewSpacer(), actionBtn)
			return container.NewVBox(topRow, body, prog)
		},
		func(id widget.ListItemID, obj fyne.CanvasObject) {
			if id < 0 || id >= len(v.messages) {
				return
			}
			v.bindMessageRow(v.messages[id], obj.(*fyne.Container))
		},
	)

	v.Input = widget.NewEntry()
	v.Input.SetPlaceHolder("Write an encrypted message...")
	send := func() {
		text := strings.TrimSpace(v.Input.Text)
		if text == "" {
			return
		}
		v.Input.SetText("")
		if v.cb.OnSend != nil {
			v.cb.OnSend(text)
		}
	}
	v.Input.OnSubmitted = func(_ string) { send() }
	v.SendBtn = widget.NewButtonWithIcon("Send", theme.MailSendIcon(), send)
	v.SendBtn.Importance = widget.HighImportance
	v.AttachBtn = widget.NewButtonWithIcon("", theme.FileIcon(), cb.OnAttach)

	composer := container.NewBorder(widget.NewSeparator(), nil, v.AttachBtn, v.SendBtn, v.Input)
	topArea := container.NewVBox(header, v.EvictBanner)

	v.Root = container.NewBorder(topArea, composer, nil, nil, v.MessageList)
	return v
}

func (v *ChatFeedView) bindMessageRow(m store.MessageItem, box *fyne.Container) {
	topRow := box.Objects[0].(*fyne.Container)
	authorLbl := topRow.Objects[0].(*widget.Label)
	tsLbl := topRow.Objects[1].(*widget.Label)
	actionBtn := topRow.Objects[3].(*widget.Button)
	bodyLbl := box.Objects[1].(*widget.Label)
	prog := box.Objects[2].(*widget.ProgressBar)

	tsLbl.SetText(m.Timestamp.Format("15:04"))
	prog.Hide()
	actionBtn.Hide()

	switch m.Kind {
	case store.MessageSystem:
		authorLbl.SetText("System")
		bodyLbl.SetText(m.Text)
	case store.MessageAttachment:
		author := m.ShortAuthor
		if m.IsSelf {
			author += " (You)"
		}
		authorLbl.SetText(author)
		bodyLbl.SetText(fmt.Sprintf("[File] %s (%s)", m.FileName, formatByteSize(m.FileSize)))
		if m.IsDownloading {
			prog.SetValue(m.Progress)
			prog.Show()
		} else if m.IsOffer && !m.Verified {
			fileID := m.FileID
			actionBtn.SetText("Download")
			actionBtn.OnTapped = func() {
				if v.cb.OnDownload != nil {
					v.cb.OnDownload(fileID)
				}
			}
			actionBtn.Show()
		} else if m.Verified {
			itemCopy := m
			actionBtn.SetText("Save File")
			actionBtn.OnTapped = func() {
				if v.cb.OnSaveFile != nil {
					v.cb.OnSaveFile(itemCopy)
				}
			}
			actionBtn.Show()
		}
	default:
		author := m.ShortAuthor
		if m.IsSelf {
			author += " (You)"
		}
		authorLbl.SetText(author)
		bodyLbl.SetText(m.Text)
	}
}

// RefreshMessages updates the virtualized message feed and scrolls to bottom.
func (v *ChatFeedView) RefreshMessages(items []store.MessageItem) {
	v.messages = append([]store.MessageItem(nil), items...)
	v.MessageList.Refresh()
	if len(v.messages) > 0 {
		v.MessageList.ScrollToBottom()
	}
}

// SetEvictedLockout toggles the eviction banner and composer disablement for the group room.
func (v *ChatFeedView) SetEvictedLockout(locked bool) {
	if locked {
		v.EvictBanner.Show()
		v.Input.Disable()
		v.SendBtn.Disable()
		v.AttachBtn.Disable()
	} else {
		v.EvictBanner.Hide()
		v.Input.Enable()
		v.SendBtn.Enable()
		v.AttachBtn.Enable()
	}
}

// UpdateBadges refreshes the epoch and peer count labels.
func (v *ChatFeedView) UpdateBadges(epoch, peers int) {
	v.EpochBadge.SetText(fmt.Sprintf("Epoch %d", epoch))
	v.PeerBadge.SetText(fmt.Sprintf("%d peers", peers))
}

func formatByteSize(b int64) string {
	switch {
	case b >= 1<<20:
		return fmt.Sprintf("%.1f MB", float64(b)/(1<<20))
	case b >= 1<<10:
		return fmt.Sprintf("%.1f KB", float64(b)/(1<<10))
	default:
		return fmt.Sprintf("%d B", b)
	}
}
