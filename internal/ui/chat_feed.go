package ui

import (
	"bytes"
	"fmt"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"os"
	"strings"
	"sync"

	"fyne.io/fyne/v2"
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
	OnEdit           func(msgID, newText string)
	OnDelete         func(msgID string)
	OnCopied         func()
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

	win              fyne.Window
	state            *store.AppState
	mobile           bool
	locked           bool
	attachAllowed    bool
	lastScopeID      string
	lastTailID       string
	editingMsgID     string
	editingOriginal  string
	editingDraft     string
	editFocusPending bool
	messages         []store.MessageItem
	cb               ChatFeedCallbacks
	thumbMu          sync.RWMutex
	thumbCache       map[string]image.Image
}

// NewChatFeedView constructs the chat feed bound to state and callbacks.
func NewChatFeedView(win fyne.Window, state *store.AppState, mobile bool, cb ChatFeedCallbacks) *ChatFeedView {
	v := &ChatFeedView{
		win:           win,
		state:         state,
		mobile:        mobile,
		attachAllowed: true,
		cb:            cb,
		thumbCache:    make(map[string]image.Image),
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
			return NewMessageRowWidget(v.mobile, v.openMessageMenu)
		},
		func(id widget.ListItemID, obj fyne.CanvasObject) {
			if id < 0 || id >= len(v.messages) {
				return
			}
			v.bindMessageRow(id, v.messages[id], obj.(*MessageRowWidget))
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

func (v *ChatFeedView) openMessageMenu(item store.MessageItem, pos fyne.Position) {
	ShowMessageContextPopUp(v.win, item, v.locked, pos, MessageMenuCallbacks{
		OnCopied: v.cb.OnCopied,
		OnEdit: func(it store.MessageItem) {
			v.StartEdit(it)
		},
		OnDelete: func(it store.MessageItem) {
			if v.cb.OnDelete != nil {
				v.cb.OnDelete(it.ID)
			}
		},
	})
}

// StartEdit enters inline edit mode for item.
func (v *ChatFeedView) StartEdit(item store.MessageItem) {
	if item.ID == "" || !item.IsSelf || item.Kind != store.MessageText || item.Deleted || v.locked {
		return
	}
	v.editingMsgID = item.ID
	v.editingOriginal = item.Text
	v.editingDraft = item.Text
	v.editFocusPending = true
	v.MessageList.Refresh()
}

// CancelEdit exits inline edit mode without broadcasting any changes.
func (v *ChatFeedView) CancelEdit() {
	if v.editingMsgID == "" {
		return
	}
	v.editingMsgID = ""
	v.editingOriginal = ""
	v.editingDraft = ""
	v.editFocusPending = false
	v.MessageList.Refresh()
}

func (v *ChatFeedView) commitEdit() {
	msgID := v.editingMsgID
	if msgID == "" {
		return
	}
	trimmed := strings.TrimSpace(v.editingDraft)
	if trimmed == "" || trimmed == strings.TrimSpace(v.editingOriginal) {
		v.CancelEdit()
		return
	}
	v.editingMsgID = ""
	v.editingOriginal = ""
	v.editingDraft = ""
	v.editFocusPending = false
	v.MessageList.Refresh()
	if v.cb.OnEdit != nil {
		v.cb.OnEdit(msgID, trimmed)
	}
}

func (v *ChatFeedView) bindMessageRow(rowID widget.ListItemID, m store.MessageItem, row *MessageRowWidget) {
	if row.boundMsgID != m.ID {
		row.ResetHover()
	}
	row.boundMsgID = m.ID
	row.boundItem = m
	row.menuAllowed = m.Kind != store.MessageSystem && !m.Deleted

	tsText := m.Timestamp.Format("15:04")
	if m.Edited && !m.Deleted {
		tsText += " (edited)"
	}
	row.tsLbl.SetText(tsText)
	row.prog.Hide()
	row.actionBtn.Hide()
	row.secondBtn.Hide()
	row.preview.Hide()
	row.cardBg.Hide()
	row.sysIcon.Hide()
	row.avatarImg.Hide()
	row.claimedLbl.Hide()

	isEditing := m.ID != "" && m.ID == v.editingMsgID && m.Kind == store.MessageText && !m.Deleted && !v.locked
	row.editing = isEditing

	var customHeight float32

	switch m.Kind {
	case store.MessageSystem:
		author := m.ShortAuthor
		if author == "" {
			author = "System"
		}
		row.sysIcon.Show()
		row.cardBg.Show()
		row.authorLbl.Importance = widget.HighImportance
		row.authorLbl.SetText(author)
		row.bodyLbl.TextStyle = fyne.TextStyle{}
		row.bodyLbl.Importance = widget.MediumImportance
		row.bodyLbl.SetText(m.Text)
		row.editBox.Hide()
		row.bodyLbl.Show()
		row.boundEditMsgID = ""
	case store.MessageAttachment:
		author := m.ShortAuthor
		if v.state != nil && m.Author != "" {
			author = v.state.ResolveDisplayName(m.Author, m.AuthorMasterPub)
		}
		if m.IsSelf {
			author += " (You)"
		}
		row.authorLbl.Importance = widget.MediumImportance
		row.authorLbl.SetText(author)
		v.bindAuthorIdentity(m, row)
		row.bodyLbl.TextStyle = fyne.TextStyle{}
		row.bodyLbl.Importance = widget.MediumImportance
		row.editBox.Hide()
		row.bodyLbl.Show()
		row.boundEditMsgID = ""

		summary := fmt.Sprintf("[File] %s (%s)", m.FileName, formatByteSize(m.FileSize))
		if m.IsDownloading && m.TotalChunks > 0 {
			summary = fmt.Sprintf("[File] %s (%s) — %d/%d chunks", m.FileName, formatByteSize(m.FileSize), m.ReceivedChunks, m.TotalChunks)
		} else if m.DownloadError != "" {
			summary = fmt.Sprintf("[File] %s (%s) — %s", m.FileName, formatByteSize(m.FileSize), m.DownloadError)
		} else if m.Verified {
			summary += " ✓"
		}
		row.bodyLbl.SetText(summary)

		if m.IsDownloading {
			row.prog.SetValue(m.Progress)
			row.prog.Show()
			fileID := m.FileID
			row.actionBtn.SetText("Cancel")
			row.actionBtn.OnTapped = func() {
				if v.cb.OnCancelDownload != nil {
					v.cb.OnCancelDownload(fileID)
				}
			}
			row.actionBtn.Show()
		} else if m.IsOffer && !m.Verified {
			fileID := m.FileID
			if m.DownloadError != "" {
				row.actionBtn.SetText("Retry")
			} else {
				row.actionBtn.SetText("Download")
			}
			row.actionBtn.OnTapped = func() {
				if v.cb.OnDownload != nil {
					v.cb.OnDownload(fileID)
				}
			}
			row.actionBtn.Show()
		} else if m.Verified {
			itemCopy := m
			if m.LocalPath != "" {
				row.secondBtn.SetText("Open")
				row.secondBtn.OnTapped = func() {
					if v.cb.OnOpenFile != nil {
						v.cb.OnOpenFile(itemCopy)
					}
				}
				row.secondBtn.Show()
			}
			row.actionBtn.SetText("Save File")
			row.actionBtn.OnTapped = func() {
				if v.cb.OnSaveFile != nil {
					v.cb.OnSaveFile(itemCopy)
				}
			}
			row.actionBtn.Show()

			if img := v.loadInlinePreview(m); img != nil {
				row.preview.Image = img
				row.preview.Show()
				row.preview.Refresh()
				customHeight = 210
			}
		}
	default:
		author := m.ShortAuthor
		if v.state != nil && m.Author != "" {
			author = v.state.ResolveDisplayName(m.Author, m.AuthorMasterPub)
		}
		if m.IsSelf {
			author += " (You)"
		}
		row.authorLbl.Importance = widget.MediumImportance
		row.authorLbl.SetText(author)
		v.bindAuthorIdentity(m, row)

		if isEditing {
			row.bodyLbl.Hide()
			row.editBox.Show()
			if row.boundEditMsgID != m.ID {
				row.boundEditMsgID = m.ID
				row.suppressEditChange = true
				row.editEntry.SetText(v.editingDraft)
				row.suppressEditChange = false
			}
			row.editEntry.OnSend = v.commitEdit
			row.editEntry.OnCancel = v.CancelEdit
			row.saveBtn.OnTapped = v.commitEdit
			row.cancelBtn.OnTapped = v.CancelEdit
			idCopy := rowID
			row.editEntry.OnChanged = func(s string) {
				if row.suppressEditChange {
					return
				}
				v.editingDraft = s
				row.editEntry.Refresh()
				v.MessageList.SetItemHeight(idCopy, row.MinSize().Height)
			}
			if v.editFocusPending && v.win != nil && v.win.Canvas() != nil {
				v.editFocusPending = false
				v.win.Canvas().Focus(row.editEntry)
			}
		} else {
			row.boundEditMsgID = ""
			row.editBox.Hide()
			row.bodyLbl.Show()
			if m.Deleted {
				row.bodyLbl.TextStyle = fyne.TextStyle{Italic: true}
				row.bodyLbl.Importance = widget.LowImportance
				row.bodyLbl.SetText("Message deleted")
			} else {
				row.bodyLbl.TextStyle = fyne.TextStyle{}
				row.bodyLbl.Importance = widget.MediumImportance
				row.bodyLbl.SetText(m.Text)
			}
		}
	}

	row.syncMenuBtnVisibility()
	row.topRow.Refresh()
	row.content.Refresh()
	row.root.Refresh()
	if customHeight > 0 {
		v.MessageList.SetItemHeight(rowID, customHeight)
	} else {
		v.MessageList.SetItemHeight(rowID, row.MinSize().Height)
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

func (v *ChatFeedView) bindAuthorIdentity(m store.MessageItem, row *MessageRowWidget) {
	if v.state == nil {
		return
	}
	var prof store.UserProfileInfo
	var ok bool
	if m.Author != "" || m.AuthorMasterPub != "" {
		prof, ok = v.state.PeerProfile(m.Author, m.AuthorMasterPub)
	}
	isClaimed := m.AuthorMasterPub != "" || (ok && prof.MasterPub != "")
	if isClaimed {
		row.claimedLbl.Show()
	}
	if ok && prof.AvatarHash != "" {
		if img := v.loadAvatarImage(prof.AvatarHash); img != nil {
			row.avatarImg.Image = img
			row.avatarImg.Show()
			row.avatarImg.Refresh()
		}
	}
}

func (v *ChatFeedView) loadAvatarImage(hash string) image.Image {
	if hash == "" || v.state == nil {
		return nil
	}
	key := "avatar:" + hash
	v.thumbMu.RLock()
	img, ok := v.thumbCache[key]
	v.thumbMu.RUnlock()
	if ok {
		return img
	}
	raw := v.state.AvatarBytes(hash)
	if len(raw) == 0 {
		return nil
	}
	decoded, _, err := image.Decode(bytes.NewReader(raw))
	if err != nil {
		return nil
	}
	v.thumbMu.Lock()
	v.thumbCache[key] = decoded
	v.thumbMu.Unlock()
	return decoded
}

// RefreshMessages updates the virtualized message feed and scrolls to bottom
// only when switching scopes or when a new message is appended at the tail.
func (v *ChatFeedView) RefreshMessages(scopeID string, items []store.MessageItem) {
	scopeChanged := scopeID != v.lastScopeID
	prevLen := len(v.messages)
	prevTailID := v.lastTailID

	newTailID := ""
	if len(items) > 0 {
		newTailID = items[len(items)-1].ID
	}

	if scopeChanged && v.editingMsgID != "" {
		v.editingMsgID = ""
		v.editingOriginal = ""
		v.editingDraft = ""
		v.editFocusPending = false
	} else if v.editingMsgID != "" {
		found := false
		for _, it := range items {
			if it.ID == v.editingMsgID && !it.Deleted {
				found = true
				break
			}
		}
		if !found {
			v.editingMsgID = ""
			v.editingOriginal = ""
			v.editingDraft = ""
			v.editFocusPending = false
		}
	}

	v.lastScopeID = scopeID
	v.lastTailID = newTailID
	v.messages = append([]store.MessageItem(nil), items...)
	v.MessageList.Refresh()

	shouldScroll := len(v.messages) > 0 && (scopeChanged || (len(v.messages) > prevLen && newTailID != "" && newTailID != prevTailID))
	if shouldScroll {
		v.MessageList.ScrollToBottom()
	}
}

// SetAttachEnabled toggles the Attach button (enabled only in unlocked group rooms, disabled in 1:1 DMs).
func (v *ChatFeedView) SetAttachEnabled(enabled bool) {
	v.attachAllowed = enabled
	if enabled && !v.locked {
		v.AttachBtn.Enable()
	} else {
		v.AttachBtn.Disable()
	}
}

// SetEvictedLockout toggles the eviction banner and composer disablement for the group room.
func (v *ChatFeedView) SetEvictedLockout(locked bool) {
	v.locked = locked
	if locked {
		v.CancelEdit()
		v.EvictBanner.Show()
		v.Input.Disable()
		v.SendBtn.Disable()
		v.AttachBtn.Disable()
	} else {
		v.EvictBanner.Hide()
		v.Input.Enable()
		v.SendBtn.Enable()
		if v.attachAllowed {
			v.AttachBtn.Enable()
		} else {
			v.AttachBtn.Disable()
		}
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
