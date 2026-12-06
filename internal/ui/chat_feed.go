package ui

import (
	"fmt"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"os"
	"strings"
	"sync"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/layout"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"
	"github.com/datf/p2p-chat-native-client/internal/store"
)

const maxInlinePreviewBytes = 15 << 20 // 15 MiB

// ChatFeedCallbacks groups user actions triggered from the chat feed.
type ChatFeedCallbacks struct {
	OnSend           func(text string)
	OnAttach         func()
	OnDownload       func(fileID string)
	OnCancelDownload func(fileID string)
	OnOpenFile       func(item store.MessageItem)
	OnSaveFile       func(item store.MessageItem)
	OnInvite         func()
	OnRotateKey      func()
	OnCall           func()
	OnSettings       func()
	OnLeave          func()
}

// ChatFeedView renders the room header, eviction lockout banner, virtualized message list
// with on-demand attachment controls & image previews, and the multi-line message composer.
type ChatFeedView struct {
	Root        fyne.CanvasObject
	MessageList *widget.List
	Input       *ChatMultiLineEntry
	SendBtn     *widget.Button
	AttachBtn   *widget.Button
	InviteBtn   *widget.Button
	RotateBtn   *widget.Button
	CallBtn     *widget.Button
	SettingsBtn *widget.Button
	LeaveBtn    *widget.Button
	OverflowBtn *widget.Button
	EvictBanner *fyne.Container
	EpochBadge  *widget.Label
	PeerBadge   *widget.Label

	mobile     bool
	messages   []store.MessageItem
	cb         ChatFeedCallbacks
	thumbMu    sync.RWMutex
	thumbCache map[string]image.Image
}

// NewChatFeedView constructs the chat feed bound to state and callbacks.
func NewChatFeedView(win fyne.Window, state *store.AppState, mobile bool, cb ChatFeedCallbacks) *ChatFeedView {
	v := &ChatFeedView{
		mobile:     mobile,
		cb:         cb,
		thumbCache: make(map[string]image.Image),
	}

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

	v.OverflowBtn = widget.NewButtonWithIcon("", theme.MoreVerticalIcon(), nil)
	v.OverflowBtn.OnTapped = func() {
		if win == nil {
			return
		}
		menu := fyne.NewMenu("",
			fyne.NewMenuItem("Invite Link & QR", cb.OnInvite),
			fyne.NewMenuItem("Rotate Epoch Key", cb.OnRotateKey),
			fyne.NewMenuItem("Settings", cb.OnSettings),
			fyne.NewMenuItemSeparator(),
			fyne.NewMenuItem("Leave Room", cb.OnLeave),
		)
		pos := fyne.CurrentApp().Driver().AbsolutePositionForObject(v.OverflowBtn)
		pos.Y += v.OverflowBtn.Size().Height
		widget.ShowPopUpMenuAtPosition(menu, win.Canvas(), pos)
	}

	var headerLeft, headerRight fyne.CanvasObject
	if mobile {
		headerLeft = container.NewHBox(titleLbl)
		headerRight = container.NewHBox(v.CallBtn, v.OverflowBtn)
	} else {
		headerLeft = container.NewHBox(titleLbl, v.EpochBadge, v.PeerBadge)
		headerRight = container.NewHBox(v.InviteBtn, v.RotateBtn, v.CallBtn, v.SettingsBtn, v.LeaveBtn)
	}

	header := container.NewBorder(nil, widget.NewSeparator(), headerLeft, headerRight, layout.NewSpacer())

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
			secondBtn := widget.NewButton("Open", nil)
			secondBtn.Hide()
			preview := canvas.NewImageFromImage(nil)
			preview.FillMode = canvas.ImageFillContain
			preview.ScaleMode = canvas.ImageScaleSmooth
			preview.SetMinSize(fyne.NewSize(220, 140))
			preview.Hide()
			topRow := container.NewHBox(author, ts, layout.NewSpacer(), secondBtn, actionBtn)
			return container.NewVBox(topRow, body, prog, preview)
		},
		func(id widget.ListItemID, obj fyne.CanvasObject) {
			if id < 0 || id >= len(v.messages) {
				return
			}
			v.bindMessageRow(id, v.messages[id], obj.(*fyne.Container))
		},
	)

	send := func() {
		text := strings.TrimSpace(v.Input.Text)
		if text == "" {
			return
		}
		v.Input.SetText("")
		v.Input.Refresh()
		if v.cb.OnSend != nil {
			v.cb.OnSend(text)
		}
	}
	v.Input = NewChatMultiLineEntry(send)
	v.Input.SetPlaceHolder("Write an encrypted message... (Enter to send, Shift+Enter for new line)")
	v.Input.OnChanged = func(_ string) {
		v.Input.Refresh()
	}

	v.SendBtn = widget.NewButtonWithIcon("Send", theme.MailSendIcon(), send)
	v.SendBtn.Importance = widget.HighImportance
	v.AttachBtn = widget.NewButtonWithIcon("", theme.FileIcon(), cb.OnAttach)

	composer := container.NewBorder(widget.NewSeparator(), nil, v.AttachBtn, v.SendBtn, v.Input)
	topArea := container.NewVBox(header, v.EvictBanner)

	v.Root = container.NewBorder(topArea, composer, nil, nil, v.MessageList)
	return v
}

func (v *ChatFeedView) bindMessageRow(rowID widget.ListItemID, m store.MessageItem, box *fyne.Container) {
	topRow := box.Objects[0].(*fyne.Container)
	authorLbl := topRow.Objects[0].(*widget.Label)
	tsLbl := topRow.Objects[1].(*widget.Label)
	secondBtn := topRow.Objects[3].(*widget.Button)
	actionBtn := topRow.Objects[4].(*widget.Button)
	bodyLbl := box.Objects[1].(*widget.Label)
	prog := box.Objects[2].(*widget.ProgressBar)
	preview := box.Objects[3].(*canvas.Image)

	tsLbl.SetText(m.Timestamp.Format("15:04"))
	prog.Hide()
	actionBtn.Hide()
	secondBtn.Hide()
	preview.Hide()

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
		summary := fmt.Sprintf("[File] %s (%s)", m.FileName, formatByteSize(m.FileSize))
		if m.IsDownloading && m.TotalChunks > 0 {
			summary = fmt.Sprintf("[File] %s (%s) — %d/%d chunks", m.FileName, formatByteSize(m.FileSize), m.ReceivedChunks, m.TotalChunks)
		} else if m.DownloadError != "" {
			summary = fmt.Sprintf("[File] %s (%s) — %s", m.FileName, formatByteSize(m.FileSize), m.DownloadError)
		} else if m.Verified {
			summary += " ✓"
		}
		bodyLbl.SetText(summary)

		if m.IsDownloading {
			prog.SetValue(m.Progress)
			prog.Show()
			fileID := m.FileID
			actionBtn.SetText("Cancel")
			actionBtn.OnTapped = func() {
				if v.cb.OnCancelDownload != nil {
					v.cb.OnCancelDownload(fileID)
				}
			}
			actionBtn.Show()
		} else if m.IsOffer && !m.Verified {
			fileID := m.FileID
			if m.DownloadError != "" {
				actionBtn.SetText("Retry")
			} else {
				actionBtn.SetText("Download")
			}
			actionBtn.OnTapped = func() {
				if v.cb.OnDownload != nil {
					v.cb.OnDownload(fileID)
				}
			}
			actionBtn.Show()
		} else if m.Verified {
			itemCopy := m
			if m.LocalPath != "" {
				secondBtn.SetText("Open")
				secondBtn.OnTapped = func() {
					if v.cb.OnOpenFile != nil {
						v.cb.OnOpenFile(itemCopy)
					}
				}
				secondBtn.Show()
			}
			actionBtn.SetText("Save File")
			actionBtn.OnTapped = func() {
				if v.cb.OnSaveFile != nil {
					v.cb.OnSaveFile(itemCopy)
				}
			}
			actionBtn.Show()

			if img := v.loadInlinePreview(m); img != nil {
				preview.Image = img
				preview.Show()
				preview.Refresh()
				v.MessageList.SetItemHeight(rowID, 210)
			}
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

func (v *ChatFeedView) loadInlinePreview(m store.MessageItem) image.Image {
	if !strings.HasPrefix(strings.ToLower(m.FileMIME), "image/") || m.LocalPath == "" || m.FileSize > maxInlinePreviewBytes {
		return nil
	}
	v.thumbMu.RLock()
	img, ok := v.thumbCache[m.FileID]
	v.thumbMu.RUnlock()
	if ok {
		return img
	}
	f, err := os.Open(m.LocalPath)
	if err != nil {
		return nil
	}
	defer f.Close()
	decoded, _, err := image.Decode(f)
	if err != nil {
		return nil
	}
	v.thumbMu.Lock()
	v.thumbCache[m.FileID] = decoded
	v.thumbMu.Unlock()
	return decoded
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

// SetCallActive updates the header Call button text/style when a call is active (especially on mobile).
func (v *ChatFeedView) SetCallActive(active bool) {
	if active && v.mobile {
		v.CallBtn.SetText("Return to Call")
		v.CallBtn.Importance = widget.HighImportance
	} else if active {
		v.CallBtn.SetText("In Call")
		v.CallBtn.Importance = widget.HighImportance
	} else {
		v.CallBtn.SetText("Call")
		v.CallBtn.Importance = widget.MediumImportance
	}
}

func formatByteSize(b int64) string {
	switch {
	case b >= 1<<30:
		return fmt.Sprintf("%.2f GB", float64(b)/(1<<30))
	case b >= 1<<20:
		return fmt.Sprintf("%.1f MB", float64(b)/(1<<20))
	case b >= 1<<10:
		return fmt.Sprintf("%.1f KB", float64(b)/(1<<10))
	default:
		return fmt.Sprintf("%d B", b)
	}
}
