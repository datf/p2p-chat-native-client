package ui

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/data/binding"
	"fyne.io/fyne/v2/layout"
	"fyne.io/fyne/v2/widget"
	evaui "github.com/datf/fyne-evaui"
	"github.com/datf/p2p-chat-native-client/internal/store"
)

const maxInlinePreviewBytes = 15 << 20 // 15 MiB

// ChatFeedCallbacks groups user actions triggered from the chat feed.
type ChatFeedCallbacks struct {
	OnSend              func(text string)
	OnEdit              func(msgID, newText string)
	OnDelete            func(msgID string)
	OnCopied            func()
	OnAttach            func()
	OnDownload          func(fileID string)
	OnCancelDownload    func(fileID string)
	OnOpenFile          func(item store.MessageItem)
	OnSaveFile          func(item store.MessageItem)
	OnPlayAudio         func(item store.MessageItem)
	OnStopAudio         func()
	OnStartVoiceRecord  func(onLevel func(float64)) error
	OnStopVoiceRecord   func()
	OnCancelVoiceRecord func()
	OnInvite            func()
	OnEditGroup         func()
	OnRotateKey         func()
	OnCall              func()
	OnFocusCall         func()
	OnSettings          func()
	OnLeave             func()
}

// ChatFeedView renders the EVA-UI room header, eviction lockout alert, virtualized
// badge-over-panel message list, inline audio playback, and dynamic Send/Record composer.
type ChatFeedView struct {
	Root             fyne.CanvasObject
	MessageList      *widget.List
	Input            *evaui.TextArea
	SendBtn          *evaui.Button
	AttachBtn        *evaui.Button
	InviteBtn        *evaui.Button
	CallBtn          *evaui.Button
	OverflowBtn      *evaui.Button
	EvictBanner      *evaui.Alert
	ActiveCallAlert  *evaui.Alert
	PeerBadge        *evaui.Badge
	CallChannelBadge *evaui.Badge

	win              fyne.Window
	state            *store.AppState
	mobile           bool
	locked           bool
	attachAllowed    bool
	inGroupRoom      bool
	isCreator        bool
	epochVal         int
	peerCountVal     int
	epochText        string
	callActive       bool
	callChannel      string
	callDuration     string
	lastScopeID      string
	lastTailID       string
	editingMsgID     string
	editingOriginal  string
	editingDraft     string
	editFocusPending bool
	playingFileID    string
	recording        atomic.Bool
	recStopTicker    chan struct{}
	messages         []store.MessageItem
	cb               ChatFeedCallbacks
	thumbMu          sync.RWMutex
	thumbCache       map[string]image.Image

	titleTxt     *canvas.Text
	composerArea *fyne.Container
	normalBar    *evaui.InputGroup
	recordBar    *fyne.Container
	recBadge     *evaui.Badge
	recMeter     *evaui.Meter
}

// NewChatFeedView constructs the EVA-UI chat feed bound to state and callbacks.
func NewChatFeedView(win fyne.Window, state *store.AppState, mobile bool, cb ChatFeedCallbacks) *ChatFeedView {
	v := &ChatFeedView{
		win:           win,
		state:         state,
		mobile:        mobile,
		attachAllowed: true,
		inGroupRoom:   true,
		epochText:     "Epoch 0",
		cb:            cb,
		thumbCache:    make(map[string]image.Image),
	}

	// --- Header Bar ---
	v.titleTxt = canvas.NewText("# GROUP ROOM", color.NRGBA{R: 0xff, G: 0xff, B: 0xff, A: 0xff})
	v.titleTxt.TextStyle = fyne.TextStyle{Bold: true}
	if mobile {
		v.titleTxt.TextSize = 24
	} else {
		v.titleTxt.TextSize = 30
	}
	syncTitle := func() {
		t, _ := state.ActiveSessionTitle.Get()
		if t == "" {
			t = "# Group Room"
		}
		v.titleTxt.Text = strings.ToUpper(t)
		v.titleTxt.Refresh()
	}
	syncTitle()
	state.ActiveSessionTitle.AddListener(binding.NewDataListener(func() {
		fyne.Do(syncTitle)
	}))

	v.CallChannelBadge = evaui.NewBadge("", evaui.BadgeMint)
	v.CallChannelBadge.CutCorners = evaui.CornerTopRight
	v.CallChannelBadge.Hide()

	v.PeerBadge = evaui.NewBadge("0 ONLINE", evaui.BadgeMint)
	v.PeerBadge.CutCorners = evaui.CornerTopRight
	v.PeerBadge.Compact = true

	callLabel := "JOIN CALL"
	if mobile {
		callLabel = "CALL"
	}
	v.CallBtn = evaui.NewSolidButton(callLabel, evaui.RoleSecondary, cb.OnCall)
	v.InviteBtn = evaui.NewButton("INVITE", evaui.RolePrimary, cb.OnInvite)

	v.OverflowBtn = evaui.NewButton("⋮", evaui.RoleInformation, nil)
	v.OverflowBtn.Compact = true
	v.OverflowBtn.OnTapped = func() {
		v.openOverflowMenu()
	}

	var headerLeft, headerRight fyne.CanvasObject
	if mobile {
		v.CallBtn.Compact = true
		headerLeft = container.NewHBox(v.titleTxt)
		headerRight = container.NewCenter(container.NewHBox(v.CallBtn, v.OverflowBtn))
	} else {
		headerLeft = container.NewHBox(v.titleTxt, container.NewCenter(v.PeerBadge))
		headerRight = container.NewCenter(container.NewHBox(v.CallBtn, v.InviteBtn, v.OverflowBtn))
	}

	header := container.NewBorder(nil, NewRule(), headerLeft, headerRight, layout.NewSpacer())

	// --- Active Call Compact Alert (AlertNominal Mint, shown in chat when a call is active) ---
	v.ActiveCallAlert = evaui.NewAlert(evaui.AlertNominal, "ACTIVE CALL", "")
	v.ActiveCallAlert.Compact = true
	v.ActiveCallAlert.OnTapped = func() {
		if cb.OnFocusCall != nil {
			cb.OnFocusCall()
		} else if cb.OnCall != nil {
			cb.OnCall()
		}
	}
	v.ActiveCallAlert.Hide()
	state.CallDuration.AddListener(binding.NewDataListener(func() {
		dur, _ := state.CallDuration.Get()
		fyne.Do(func() {
			v.callDuration = dur
			v.syncActiveCallAlert()
		})
	}))

	// --- Eviction Lockout Alert (Compact AlertDanger) ---
	v.EvictBanner = evaui.NewAlert(
		evaui.AlertDanger,
		"EVICTED FROM GROUP ROOM",
		"Sending is disabled here, but isolated 1:1 DMs remain active.",
	)
	v.EvictBanner.Compact = true
	v.EvictBanner.Hide()

	// --- Virtualized Message List ---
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
	v.MessageList.HideSeparators = true
	v.MessageList.OnSelected = func(_ widget.ListItemID) {
		v.MessageList.UnselectAll()
	}

	// --- Dynamic Composer Bar (SEND / RECORD morphing) ---
	sendOrRecord := func() {
		if v.locked {
			return
		}
		text := strings.TrimSpace(v.Input.Text)
		if text != "" {
			v.Input.SetText("")
			v.Input.Refresh()
			v.syncComposerAction()
			if v.cb.OnSend != nil {
				v.cb.OnSend(text)
			}
			return
		}
		if v.attachAllowed && v.cb.OnStartVoiceRecord != nil {
			v.beginVoiceRecording()
		}
	}

	v.Input = evaui.NewTextArea("Write an encrypted message... (Enter to send, Shift+Enter for new line)")
	v.Input.MaxRows = 4
	v.Input.OnSubmit = func(_ string) {
		if strings.TrimSpace(v.Input.Text) != "" {
			sendOrRecord()
		}
	}
	v.Input.OnChanged = func(_ string) {
		v.syncComposerAction()
	}

	attachLabel := "ATTACH"
	if mobile {
		attachLabel = "FILE"
	}
	v.AttachBtn = evaui.NewButton(attachLabel, evaui.RoleAlternative, cb.OnAttach)
	if mobile {
		v.AttachBtn.Compact = true
	}

	v.SendBtn = evaui.NewSolidButton("RECORD", evaui.RoleSecondary, sendOrRecord)
	if mobile {
		v.SendBtn.Compact = true
	}

	v.normalBar = evaui.NewInputGroup(v.AttachBtn, v.Input, v.SendBtn)
	if mobile {
		v.normalBar.TrailingWidth = 64
		v.normalBar.MinHeight = 36
	} else {
		v.normalBar.TrailingWidth = 88
		v.normalBar.MinHeight = 42
	}

	// --- Active Voice Recording Overlay Bar ---
	v.recBadge = evaui.NewBadge("● REC 00:00", evaui.BadgeRedPlate)
	v.recBadge.CutCorners = evaui.CornerTopRight
	v.recMeter = evaui.NewMeter(0)
	v.recMeter.Min = 0
	v.recMeter.Max = 1
	v.recMeter.Thickness = evaui.MeterSmall
	v.recMeter.Segments = 16
	v.recMeter.Tone = evaui.MeterToneMint

	recCancelBtn := evaui.NewButton("CANCEL", evaui.RoleAlert, func() {
		v.cancelVoiceRecording()
	})
	recSendBtn := evaui.NewSolidButton("SEND VOICE", evaui.RolePrimary, func() {
		v.finishVoiceRecording()
	})
	if mobile {
		recCancelBtn.Compact = true
		recSendBtn.Compact = true
		recSendBtn.SetText("SEND")
	}
	v.recordBar = container.NewBorder(
		nil, nil,
		v.recBadge,
		container.NewHBox(recCancelBtn, recSendBtn),
		v.recMeter,
	)
	v.recordBar.Hide()

	v.composerArea = container.NewBorder(NewRule(), nil, nil, nil, container.NewStack(v.normalBar, v.recordBar))
	topArea := container.NewVBox(header, v.ActiveCallAlert, v.EvictBanner)

	v.Root = container.NewBorder(topArea, v.composerArea, nil, nil, v.MessageList)
	v.syncComposerAction()
	return v
}

func (v *ChatFeedView) openOverflowMenu() {
	if v.win == nil {
		return
	}
	infoItem := fyne.NewMenuItem(fmt.Sprintf("MLS EPOCH: %d · %d PEERS", v.epochVal, v.peerCountVal), nil)
	infoItem.Disabled = true

	items := []*fyne.MenuItem{
		infoItem,
		fyne.NewMenuItemSeparator(),
	}
	if v.mobile && v.inGroupRoom && v.cb.OnInvite != nil {
		items = append(items, fyne.NewMenuItem("INVITE LINK & QR", v.cb.OnInvite))
	}
	if v.isCreator && v.inGroupRoom && v.cb.OnEditGroup != nil {
		items = append(items, fyne.NewMenuItem("EDIT ROOM DETAILS", v.cb.OnEditGroup))
	}
	if v.inGroupRoom && v.cb.OnRotateKey != nil {
		items = append(items, fyne.NewMenuItem("ROTATE EPOCH KEY", v.cb.OnRotateKey))
	}
	if v.mobile && v.cb.OnSettings != nil {
		items = append(items, fyne.NewMenuItem("SETTINGS", v.cb.OnSettings))
	}
	if v.inGroupRoom && v.cb.OnLeave != nil {
		items = append(items,
			fyne.NewMenuItemSeparator(),
			fyne.NewMenuItem("LEAVE ROOM", v.cb.OnLeave),
		)
	}

	menu := fyne.NewMenu("CHANNEL OPTIONS", items...)
	pos := fyne.CurrentApp().Driver().AbsolutePositionForObject(v.OverflowBtn)
	pos.Y += v.OverflowBtn.Size().Height
	evaui.ShowContextMenuWithRole(menu, v.win.Canvas(), pos, evaui.RoleInformation)
}

func (v *ChatFeedView) beginVoiceRecording() {
	if v.recording.Load() || v.cb.OnStartVoiceRecord == nil {
		return
	}
	v.recBadge.SetText("● REC 00:00")
	v.recMeter.SetValue(0)
	v.normalBar.Hide()
	v.recordBar.Show()
	v.recording.Store(true)

	err := v.cb.OnStartVoiceRecord(func(level float64) {
		fyne.Do(func() {
			if v.recording.Load() && v.recMeter != nil {
				v.recMeter.SetValue(level)
			}
		})
	})
	if err != nil {
		v.recording.Store(false)
		v.recordBar.Hide()
		v.normalBar.Show()
		ShowErrorDialog(v.win, err)
		return
	}

	stopCh := make(chan struct{})
	v.recStopTicker = stopCh
	started := time.Now()
	go func() {
		ticker := time.NewTicker(500 * time.Millisecond)
		defer ticker.Stop()
		for {
			select {
			case <-stopCh:
				return
			case <-ticker.C:
				elapsed := time.Since(started)
				label := fmt.Sprintf("● REC %02d:%02d", int(elapsed.Minutes()), int(elapsed.Seconds())%60)
				fyne.Do(func() {
					if v.recording.Load() {
						v.recBadge.SetText(label)
					}
				})
			}
		}
	}()
}

func (v *ChatFeedView) stopRecordingUI() {
	v.recording.Store(false)
	if v.recStopTicker != nil {
		close(v.recStopTicker)
		v.recStopTicker = nil
	}
	v.recordBar.Hide()
	v.normalBar.Show()
	v.syncComposerAction()
}

func (v *ChatFeedView) finishVoiceRecording() {
	if !v.recording.Load() {
		return
	}
	v.stopRecordingUI()
	if v.cb.OnStopVoiceRecord != nil {
		v.cb.OnStopVoiceRecord()
	}
}

func (v *ChatFeedView) cancelVoiceRecording() {
	if !v.recording.Load() {
		return
	}
	v.stopRecordingUI()
	if v.cb.OnCancelVoiceRecord != nil {
		v.cb.OnCancelVoiceRecord()
	}
}

// syncComposerAction morphs SendBtn between Solid Amber SEND, Solid Mint RECORD,
// and disabled Tinted Amber SEND (when in 1:1 DM or evicted).
func (v *ChatFeedView) syncComposerAction() {
	if v.SendBtn == nil {
		return
	}
	hasText := strings.TrimSpace(v.Input.Text) != ""
	switch {
	case hasText && !v.locked:
		v.SendBtn.SetText("SEND")
		v.SendBtn.SetRole(evaui.RolePrimary)
		v.SendBtn.SetSolid(true)
		v.SendBtn.Enable()
	case !hasText && !v.locked && v.attachAllowed:
		if v.mobile {
			v.SendBtn.SetText("REC")
		} else {
			v.SendBtn.SetText("RECORD")
		}
		v.SendBtn.SetRole(evaui.RoleSecondary)
		v.SendBtn.SetSolid(true)
		v.SendBtn.Enable()
	default:
		v.SendBtn.SetText("SEND")
		v.SendBtn.SetRole(evaui.RolePrimary)
		v.SendBtn.SetSolid(false)
		v.SendBtn.Disable()
	}
}

// SetPlayingAudioFile updates which voice-note attachment shows a Solid Red STOP button.
func (v *ChatFeedView) SetPlayingAudioFile(fileID string) {
	if v.playingFileID == fileID {
		return
	}
	v.playingFileID = fileID
	v.MessageList.Refresh()
}

// SetRoomFlags updates creator and group-room flags used to gate Invite and Edit Room menu items.
func (v *ChatFeedView) SetRoomFlags(inGroupRoom, isCreator bool) {
	v.inGroupRoom = inGroupRoom
	v.isCreator = isCreator
	if !v.mobile && v.InviteBtn != nil {
		if inGroupRoom {
			v.InviteBtn.Show()
		} else {
			v.InviteBtn.Hide()
		}
	}
}

// EpochText returns the formatted epoch label for UISnapshot().
func (v *ChatFeedView) EpochText() string {
	return v.epochText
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

	if m.Kind == store.MessageSystem {
		author := m.ShortAuthor
		if author == "" {
			author = "SYSTEM // E2EE"
		}
		row.userBox.Hide()
		row.padLayout.topPad = 6
		row.padLayout.bottomPad = 6
		row.sysAlert.Title = strings.ToUpper(author)
		row.sysAlert.Message = m.Text
		row.sysAlert.Show()
		row.sysAlert.Refresh()
		row.root.Refresh()
		v.MessageList.SetItemHeight(rowID, row.MinSize().Height)
		return
	}

	row.sysAlert.Hide()
	row.userBox.Show()

	grouped := false
	if rowID > 0 && rowID < len(v.messages) {
		prev := v.messages[rowID-1]
		grouped = prev.Kind != store.MessageSystem && sameMessageAuthor(prev, m)
	}
	row.SetGrouped(grouped)

	if !grouped {
		tsText := m.Timestamp.Format("15:04")
		if m.Edited && !m.Deleted {
			tsText += " · EDITED"
		}
		row.timeTxt.Text = tsText
		row.timeTxt.Color = evaui.Color(nil, evaui.ColorNameMuted)
		row.timeTxt.Refresh()

		author := m.ShortAuthor
		if v.state != nil && m.Author != "" {
			author = v.state.ResolveDisplayName(m.Author, m.AuthorMasterPub)
		}
		isClaimed := v.bindAuthorAvatar(m, row)
		if isClaimed {
			author += " ✓"
		}
		if m.IsSelf {
			if author == "" {
				author = "YOU"
			} else {
				author += " (YOU)"
			}
			row.authorTxt.Color = evaui.RoleColor(nil, evaui.RolePrimary)
		} else {
			row.authorTxt.Color = color.NRGBA{R: 0xff, G: 0xff, B: 0xff, A: 0xff}
		}
		row.authorTxt.Text = strings.ToUpper(author)
		row.authorTxt.Refresh()
	}

	row.prog.Hide()
	row.secondBtn.Hide()
	row.actionBtn.Hide()
	row.attachBtns.Hide()
	row.preview.Hide()

	isEditing := m.ID != "" && m.ID == v.editingMsgID && m.Kind == store.MessageText && !m.Deleted && !v.locked
	row.editing = isEditing

	var customHeight float32
	bodyWrapW := max(v.MessageList.Size().Width-msgAvatarSize-msgGutterGap-msgRowSidePad*2-msgMenuSlotW-12, 160)

	switch m.Kind {
	case store.MessageAttachment:
		row.editBox.Hide()
		row.bodyTxt.Show()
		row.boundEditMsgID = ""

		isAudio := strings.HasPrefix(strings.ToLower(m.FileMIME), "audio/")
		prefix := "[FILE]"
		if isAudio {
			prefix = "[VOICE NOTE]"
		}
		summary := fmt.Sprintf("%s %s (%s)", prefix, m.FileName, formatByteSize(m.FileSize))
		if m.IsDownloading && m.TotalChunks > 0 {
			summary = fmt.Sprintf("%s %s (%s) — %d/%d chunks", prefix, m.FileName, formatByteSize(m.FileSize), m.ReceivedChunks, m.TotalChunks)
		} else if m.DownloadError != "" {
			summary = fmt.Sprintf("%s %s (%s) — %s", prefix, m.FileName, formatByteSize(m.FileSize), m.DownloadError)
		} else if m.Verified {
			summary += " ✓"
		}
		row.bodyTxt.SetContent(summary, false, false, bodyWrapW)

		if m.IsDownloading {
			row.prog.SetValue(m.Progress)
			row.prog.Show()
			fileID := m.FileID
			row.actionBtn.SetText("CANCEL")
			row.actionBtn.SetRole(evaui.RoleAlert)
			row.actionBtn.SetSolid(false)
			row.actionBtn.OnTapped = func() {
				if v.cb.OnCancelDownload != nil {
					v.cb.OnCancelDownload(fileID)
				}
			}
			row.actionBtn.Show()
			row.attachBtns.Show()
		} else if m.IsOffer && !m.Verified {
			fileID := m.FileID
			if m.DownloadError != "" {
				row.actionBtn.SetText("RETRY")
			} else {
				row.actionBtn.SetText("DOWNLOAD")
			}
			row.actionBtn.SetRole(evaui.RoleSecondary)
			row.actionBtn.SetSolid(true)
			row.actionBtn.OnTapped = func() {
				if v.cb.OnDownload != nil {
					v.cb.OnDownload(fileID)
				}
			}
			row.actionBtn.Show()
			row.attachBtns.Show()
		} else if m.Verified {
			itemCopy := m
			if isAudio && (v.cb.OnPlayAudio != nil || v.cb.OnStopAudio != nil) {
				if v.playingFileID == m.FileID {
					row.secondBtn.SetText("STOP")
					row.secondBtn.SetRole(evaui.RoleAlert)
					row.secondBtn.SetSolid(true)
					row.secondBtn.OnTapped = func() {
						if v.cb.OnStopAudio != nil {
							v.cb.OnStopAudio()
						}
					}
				} else {
					row.secondBtn.SetText("PLAY")
					row.secondBtn.SetRole(evaui.RoleSecondary)
					row.secondBtn.SetSolid(true)
					row.secondBtn.OnTapped = func() {
						if v.cb.OnPlayAudio != nil {
							v.cb.OnPlayAudio(itemCopy)
						}
					}
				}
				row.secondBtn.Show()
			} else if m.LocalPath != "" {
				row.secondBtn.SetText("OPEN")
				row.secondBtn.SetRole(evaui.RoleSecondary)
				row.secondBtn.SetSolid(true)
				row.secondBtn.OnTapped = func() {
					if v.cb.OnOpenFile != nil {
						v.cb.OnOpenFile(itemCopy)
					}
				}
				row.secondBtn.Show()
			}
			row.actionBtn.SetText("SAVE AS")
			row.actionBtn.SetRole(evaui.RoleAlternative)
			row.actionBtn.SetSolid(false)
			row.actionBtn.OnTapped = func() {
				if v.cb.OnSaveFile != nil {
					v.cb.OnSaveFile(itemCopy)
				}
			}
			row.actionBtn.Show()
			row.attachBtns.Show()

			if img := v.loadInlinePreview(m); img != nil {
				row.preview.Image = img
				row.preview.Show()
				row.preview.Refresh()
				customHeight = 250
			}
		}
	default:
		if isEditing {
			row.bodyTxt.Hide()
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
			row.bodyTxt.Show()
			if m.Deleted {
				row.bodyTxt.SetContent("Message deleted", true, true, bodyWrapW)
			} else {
				row.bodyTxt.SetContent(m.Text, false, false, bodyWrapW)
			}
		}
	}

	row.syncMenuBtnVisibility()
	row.headerRow.Refresh()
	row.panelInner.Refresh()
	row.root.Refresh()
	if customHeight > 0 {
		v.MessageList.SetItemHeight(rowID, customHeight)
	} else {
		v.MessageList.SetItemHeight(rowID, row.MinSize().Height)
	}
}

func sameMessageAuthor(a, b store.MessageItem) bool {
	if a.IsSelf != b.IsSelf {
		return false
	}
	if a.AuthorMasterPub != "" && b.AuthorMasterPub != "" {
		return a.AuthorMasterPub == b.AuthorMasterPub
	}
	if a.Author != "" && b.Author != "" {
		return a.Author == b.Author
	}
	return a.ShortAuthor != "" && a.ShortAuthor == b.ShortAuthor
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

func (v *ChatFeedView) bindAuthorAvatar(m store.MessageItem, row *MessageRowWidget) bool {
	var prof store.UserProfileInfo
	var ok bool
	if v.state != nil && (m.Author != "" || m.AuthorMasterPub != "") {
		prof, ok = v.state.PeerProfile(m.Author, m.AuthorMasterPub)
	}
	isClaimed := m.AuthorMasterPub != "" || (ok && prof.MasterPub != "")

	var avatar image.Image
	if ok && prof.AvatarHash != "" {
		avatar = v.loadAvatarImage(prof.AvatarHash)
	}
	if avatar == nil {
		seed := m.Author
		if seed == "" {
			seed = m.ShortAuthor
		}
		avatar = v.loadIdenticon(seed)
	}
	role := evaui.RoleSecondary
	if m.IsSelf {
		role = evaui.RolePrimary
	}
	row.avatar.SetAvatar(avatar, role)
	return isClaimed
}

func (v *ChatFeedView) loadIdenticon(seed string) image.Image {
	key := "identicon:" + seed
	v.thumbMu.RLock()
	img, ok := v.thumbCache[key]
	v.thumbMu.RUnlock()
	if ok {
		return img
	}
	gen := NewAvatarImage(seed, 32)
	v.thumbMu.Lock()
	v.thumbCache[key] = gen
	v.thumbMu.Unlock()
	return gen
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
	v.syncComposerAction()
}

// SetEvictedLockout toggles the eviction banner and composer disablement for the group room.
func (v *ChatFeedView) SetEvictedLockout(locked bool) {
	v.locked = locked
	if locked {
		v.CancelEdit()
		if v.recording.Load() {
			v.cancelVoiceRecording()
		}
		v.EvictBanner.Show()
		v.Input.Disable()
		v.AttachBtn.Disable()
	} else {
		v.EvictBanner.Hide()
		v.Input.Enable()
		if v.attachAllowed {
			v.AttachBtn.Enable()
		} else {
			v.AttachBtn.Disable()
		}
	}
	v.syncComposerAction()
}

// UpdateBadges refreshes the stored epoch label and header online count badge.
func (v *ChatFeedView) UpdateBadges(epoch, peers int) {
	v.epochVal = epoch
	v.peerCountVal = peers
	v.epochText = fmt.Sprintf("Epoch %d", epoch)
	if v.PeerBadge != nil {
		v.PeerBadge.SetText(fmt.Sprintf("%d ONLINE", peers))
	}
}

// SetCallActive updates the header Call button and active-call channel badge.
func (v *ChatFeedView) SetCallActive(active bool) {
	v.SetCallStatus(active, "")
}

// SetCallStatus updates the header Call button and the inline active-call alert in chat.
func (v *ChatFeedView) SetCallStatus(active bool, callChannel string) {
	v.callActive = active
	v.callChannel = callChannel
	v.syncActiveCallAlert()
	if active {
		if v.mobile {
			v.CallBtn.SetText("RETURN TO CALL")
			v.CallBtn.SetSolid(true)
		} else {
			v.CallBtn.SetText("IN CALL")
			v.CallBtn.SetSolid(false)
		}
	} else {
		if v.mobile {
			v.CallBtn.SetText("CALL")
		} else {
			v.CallBtn.SetText("JOIN CALL")
		}
		v.CallBtn.SetSolid(true)
	}
}

func (v *ChatFeedView) syncActiveCallAlert() {
	if v.ActiveCallAlert == nil {
		return
	}
	if !v.callActive {
		v.ActiveCallAlert.Hide()
		return
	}
	channel := strings.TrimSpace(v.callChannel)
	if channel == "" {
		channel = "# GROUP ROOM"
	}
	dur := strings.TrimSpace(v.callDuration)
	msg := "· " + strings.ToUpper(channel)
	if dur != "" {
		msg += " · " + dur
	}
	v.ActiveCallAlert.SetContent("ACTIVE CALL", msg)
	v.ActiveCallAlert.Show()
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
