package ui

import (
	"image"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/driver/desktop"
	"fyne.io/fyne/v2/test"
	evaui "github.com/datf/fyne-evaui"
	"github.com/datf/p2p-chat-native-client/internal/debuglog"
	"github.com/datf/p2p-chat-native-client/internal/media"
	"github.com/datf/p2p-chat-native-client/internal/session"
	"github.com/datf/p2p-chat-native-client/internal/store"
)

func TestHeadlessUIWelcomeWorkspaceChatEvictionAndDebug(t *testing.T) {
	app := test.NewApp()
	defer app.Quit()

	win := test.NewWindow(nil)
	defer win.Close()
	win.Resize(fyne.NewSize(1024, 680))

	st := store.NewAppState()
	dbg := debuglog.New()
	med := media.NewManager(true)
	mgr := session.NewManager(st, dbg, med)
	// Disable signaling dial in pure UI test so it stays instant & offline.
	mgr.SetSignalingURL("")
	defer mgr.Close()

	shell := NewAppShell(app, win, st, mgr, med)

	// 1. Starts on Welcome screen.
	if shell.Welcome.Root.Visible() == false {
		t.Fatal("expected Welcome screen to be visible initially")
	}

	// 2. Tap Create Burner Room -> transitions into Workspace.
	test.Tap(shell.Welcome.CreateBtn)
	if inRoom, _ := st.InRoom.Get(); !inRoom {
		t.Fatal("expected InRoom=true after tapping Create Burner Room")
	}
	if !shell.ChatFeed.Root.Visible() || shell.ChatFeed.Root.Size().Width < 400 || shell.ChatFeed.Root.Size().Height < 300 {
		t.Fatalf("expected ChatFeed pane to be visible and sized inside desktop workspace Tabs, visible=%v size=%v",
			shell.ChatFeed.Root.Visible(), shell.ChatFeed.Root.Size())
	}

	// 3. Type and send a chat message.
	test.Type(shell.ChatFeed.Input, "hello from headless fyne test")
	test.Tap(shell.ChatFeed.SendBtn)

	found := false
	for _, m := range st.MessagesSnapshot("main") {
		if m.Text == "hello from headless fyne test" {
			found = true
			break
		}
	}
	if !found {
		t.Fatal("sent message not found in main room messages")
	}

	// 4. On-demand attachment offer renders without auto-downloading.
	st.AppendMessage(store.MessageItem{
		ID:          "file-offer-1",
		ScopeID:     "main",
		Kind:        store.MessageAttachment,
		Author:      "peer-alice-1234",
		ShortAuthor: "peer-ali",
		Timestamp:   time.Now(),
		FileID:      "file-offer-1",
		FileName:    "design.pdf",
		FileSize:    128 * 1024,
		IsOffer:     true,
		TotalChunks: 2,
	})
	if shell.ChatFeed.MessageList.Length() < 2 {
		t.Fatalf("expected >=2 rows in MessageList, got %d", shell.ChatFeed.MessageList.Length())
	}

	// 5. Peer roster updates & eviction locks out group room while keeping DM tab unlocked.
	st.UpsertPeer(store.PeerInfo{Address: "peer-bob-abcdef12", ShortAddr: "peer-bob"})
	st.EnsureDMSession("peer-bob-abcdef12", "dm-room-1", "dm-key")
	_ = st.IsEvicted.Set(true)
	// Give fyne.Do listener a moment to settle in headless driver.
	time.Sleep(30 * time.Millisecond)

	if !shell.ChatFeed.Input.Disabled() {
		t.Fatal("expected group chat composer to be disabled when evicted on main")
	}

	// Switch to isolated 1:1 DM tab -> composer must re-enable!
	st.SelectSession("peer-bob-abcdef12")
	time.Sleep(30 * time.Millisecond)
	if shell.ChatFeed.Input.Disabled() {
		t.Fatal("expected 1:1 DM composer to remain enabled after group eviction")
	}

	// 6. MediaStage renders participants in Presenter mode (default) and Grid mode.
	st.UpsertCallParticipant(store.CallParticipant{
		PeerAddr:   "peer-bob-abcdef12",
		ShortAddr:  "peer-bob",
		HasAudio:   true,
		IsSpeaking: true,
	})
	time.Sleep(30 * time.Millisecond)
	if len(shell.MediaStage.presenterContainer.Objects) == 0 {
		t.Fatal("expected MediaStage Presenter stage to render participant tile")
	}
	fyne.Do(func() {
		shell.MediaStage.SetLayoutMode(CallLayoutGrid)
	})
	time.Sleep(30 * time.Millisecond)
	if len(shell.MediaStage.Grid.Objects) == 0 {
		t.Fatal("expected MediaStage Grid to render participant tile")
	}

	// 7. Debug window renders and filters entries.
	dbg.Log(debuglog.ProtoPacket, debuglog.DirIn, "peer-bob", "self", "chat", "test packet", "{}")
	dbgWin := NewDebugWindow(app, dbg)
	defer dbgWin.Close()
	if dbgWin.Content() == nil {
		t.Fatal("expected DebugWindow to have content")
	}
}

func TestSTUNValidationSeedParsingComposerAndMobileLayout(t *testing.T) {
	// 1. STUN URL validation.
	urls, err := ParseAndValidateSTUNURLs("stun:stun.l.google.com:19302, turns:turn.example.com:5349")
	if err != nil || len(urls) != 2 {
		t.Fatalf("ParseAndValidateSTUNURLs valid failed: urls=%v err=%v", urls, err)
	}
	if _, err := ParseAndValidateSTUNURLs("http://not-stun.example.com"); err == nil {
		t.Fatal("expected error for invalid STUN scheme")
	}

	// 2. Seed file parsing (hex, raw, invalid).
	hexSeed := strings.Repeat("ab", 32)
	if got, err := ParseSeedBytes([]byte(hexSeed + "\n")); err != nil || got != hexSeed {
		t.Fatalf("ParseSeedBytes hex failed: got=%q err=%v", got, err)
	}
	rawSeed := make([]byte, 32)
	if got, err := ParseSeedBytes(rawSeed); err != nil || len(got) != 64 {
		t.Fatalf("ParseSeedBytes raw failed: got=%q err=%v", got, err)
	}
	if _, err := ParseSeedBytes([]byte("bad-seed")); err == nil {
		t.Fatal("expected error for invalid seed file")
	}

	// 3. Multi-line composer expands, sends on Enter, inserts newline on Shift+Enter,
	//    and ignores Ctrl+Enter / Cmd+Enter.
	app := test.NewApp()
	defer app.Quit()
	win := test.NewWindow(nil)
	defer win.Close()
	win.Resize(fyne.NewSize(420, 780))

	sentCount := 0
	entry := NewChatMultiLineEntry(func() { sentCount++ })
	h1 := entry.MinSize().Height
	entry.SetText("line1\nline2\nline3")
	h3 := entry.MinSize().Height
	if h3 <= h1 {
		t.Fatalf("expected multi-line composer height to grow: h1=%v h3=%v", h1, h3)
	}
	entry.TypedShortcut(&desktop.CustomShortcut{KeyName: fyne.KeyReturn, Modifier: fyne.KeyModifierControl})
	entry.TypedShortcut(&desktop.CustomShortcut{KeyName: fyne.KeyReturn, Modifier: fyne.KeyModifierSuper})
	if sentCount != 0 {
		t.Fatalf("expected Ctrl+Enter and Cmd+Enter not to send, got sentCount=%d", sentCount)
	}

	// Shift+Enter inserts a newline without invoking OnSend.
	entry.SetText("hello")
	entry.CursorColumn = len("hello")
	entry.KeyDown(&fyne.KeyEvent{Name: desktop.KeyShiftLeft})
	entry.TypedKey(&fyne.KeyEvent{Name: fyne.KeyReturn})
	entry.KeyUp(&fyne.KeyEvent{Name: desktop.KeyShiftLeft})
	if sentCount != 0 {
		t.Fatalf("expected Shift+Enter not to send, got sentCount=%d", sentCount)
	}
	if !strings.Contains(entry.Text, "\n") {
		t.Fatalf("expected Shift+Enter to insert newline, got %q", entry.Text)
	}

	// Plain Enter invokes OnSend.
	entry.TypedKey(&fyne.KeyEvent{Name: fyne.KeyReturn})
	if sentCount != 1 {
		t.Fatalf("expected plain Enter to invoke OnSend once, got %d", sentCount)
	}

	// 4. Mobile responsive shell: full-screen call view + Chat toggle + group unread badge.
	st := store.NewAppState()
	dbg := debuglog.New()
	med := media.NewManager(true)
	mgr := session.NewManager(st, dbg, med)
	mgr.SetSignalingURL("")
	defer mgr.Close()

	shell := NewAppShellWithOptions(app, win, st, mgr, med, AppShellOptions{ForceMobile: true})
	shell.SetSuppressModalDialogs(true)
	test.Tap(shell.Welcome.CreateBtn)

	// Switch to DM and receive a group room message -> group room tab shows unread badge & highlight.
	st.EnsureDMSession("peer-alice-1234", "dm-1", "k")
	st.SelectSession("peer-alice-1234")
	st.AppendMessage(store.MessageItem{ID: "m1", ScopeID: "main", Kind: store.MessageText, Author: "peer-alice-1234", ShortAuthor: "peer-ali", Text: "hi"})
	time.Sleep(30 * time.Millisecond)
	var mainTab *evaui.TabItem
	for _, it := range shell.Sidebar.ChannelTabs.Items {
		if it != nil && !it.IsHeading && strings.HasPrefix(it.Text, "# ") {
			mainTab = it
			break
		}
	}
	if mainTab == nil || !mainTab.Highlight {
		t.Fatalf("expected group room tab to be highlighted with unread count, got %+v", mainTab)
	}
	unreadBadge, ok := mainTab.Trailing.(*evaui.Badge)
	if !ok || unreadBadge.Text != "1" {
		t.Fatalf("expected group room unread badge '1', got %T (%+v)", mainTab.Trailing, mainTab.Trailing)
	}

	// Simulate call active on mobile: switching to chat updates CallBtn to "RETURN TO CALL".
	_ = st.CallJoined.Set(true)
	time.Sleep(30 * time.Millisecond)
	if shell.ChatFeed.CallBtn.Label != "RETURN TO CALL" {
		t.Fatalf("expected mobile CallBtn to say 'RETURN TO CALL', got %q", shell.ChatFeed.CallBtn.Label)
	}
}

func TestCallTileHidesImageAndShowsAvatarOnCameraOff(t *testing.T) {
	app := test.NewApp()
	defer app.Quit()

	frame := image.NewRGBA(image.Rect(0, 0, 16, 16))
	tile := NewCallTile(store.CallParticipant{
		PeerAddr: "peer-video-1",
		HasAudio: true,
		HasVideo: true,
		Frame:    frame,
	})
	renderer := tile.CreateRenderer().(*callTileRenderer)
	if !renderer.img.Visible() || renderer.card.Visible() {
		t.Fatal("expected video image visible and monolith card hidden when HasVideo=true && Frame!=nil")
	}

	// Even if a stale Frame reference were passed with HasVideo=false, renderer must hide img and show monolith card.
	tile.SetParticipant(store.CallParticipant{
		PeerAddr: "peer-video-1",
		HasAudio: true,
		HasVideo: false,
		IsScreen: false,
		Frame:    frame,
	})
	renderer.Refresh()
	if renderer.img.Visible() || renderer.img.Image != nil || !renderer.card.Visible() {
		t.Fatal("expected video image hidden/cleared and monolith card visible when camera is off")
	}
}

func TestNotificationsGatedOnWindowFocusAndCrossScope(t *testing.T) {
	app := test.NewApp()
	defer app.Quit()
	win := test.NewWindow(nil)
	defer win.Close()

	st := store.NewAppState()
	dbg := debuglog.New()
	med := media.NewManager(true)
	mgr := session.NewManager(st, dbg, med)
	mgr.SetSignalingURL("")
	defer mgr.Close()

	shell := NewAppShell(app, win, st, mgr, med)
	var mu sync.Mutex
	var notifs []string
	shell.notifyFn = func(title, body string) {
		mu.Lock()
		notifs = append(notifs, title+": "+body)
		mu.Unlock()
	}
	getNotifs := func() []string {
		mu.Lock()
		defer mu.Unlock()
		return append([]string(nil), notifs...)
	}

	test.Tap(shell.Welcome.CreateBtn)
	st.EnsureDMSession("peer-alice-1234", "dm-1", "k")

	// 1. Focused window -> incoming messages must NOT fire OS notifications.
	shell.SetWindowFocused(true)
	st.AppendMessage(store.MessageItem{ID: "m-focused", ScopeID: "main", Kind: store.MessageText, Author: "peer-alice-1234", ShortAuthor: "peer-ali", Text: "focused msg"})
	time.Sleep(40 * time.Millisecond)
	if got := getNotifs(); len(got) != 0 {
		t.Fatalf("expected 0 notifications when window focused, got %v", got)
	}

	// 2. Unfocused window -> incoming message in active scope fires 1 notification.
	shell.SetWindowFocused(false)
	st.AppendMessage(store.MessageItem{ID: "m-bg-main", ScopeID: "main", Kind: store.MessageText, Author: "peer-alice-1234", ShortAuthor: "peer-ali", Text: "bg main"})
	time.Sleep(40 * time.Millisecond)
	if got := getNotifs(); len(got) != 1 {
		t.Fatalf("expected 1 notification for bg main msg, got %v", got)
	}

	// 3. Unfocused window -> incoming message in INACTIVE DM tab also fires 1 notification.
	st.AppendMessage(store.MessageItem{ID: "m-bg-dm", ScopeID: "peer-alice-1234", Kind: store.MessageText, Author: "peer-alice-1234", ShortAuthor: "peer-ali", Text: "bg dm"})
	time.Sleep(40 * time.Millisecond)
	if got := getNotifs(); len(got) != 2 {
		t.Fatalf("expected 2 notifications after inactive DM msg, got %v", got)
	}

	// 4. Switching tabs while unfocused must NOT re-notify the already-notified message.
	st.SelectSession("peer-alice-1234")
	time.Sleep(40 * time.Millisecond)
	if got := getNotifs(); len(got) != 2 {
		t.Fatalf("expected SelectSession not to re-notify, got %v", got)
	}
}

func TestCallTileFitCropAndFrameCoalescing(t *testing.T) {
	app := test.NewApp()
	defer app.Quit()

	frame1 := image.NewRGBA(image.Rect(0, 0, 160, 90))
	frame2 := image.NewRGBA(image.Rect(0, 0, 160, 90))
	tile := NewCallTile(store.CallParticipant{
		PeerAddr:  "peer-video-1",
		ShortAddr: "peer-vid",
		HasVideo:  true,
		Frame:     frame1,
	})
	r := tile.CreateRenderer().(*callTileRenderer)
	defer r.Destroy()

	// Default must be Fit (ImageFillContain) + GPU ImageScaleFastest, never ImageFillStretch.
	if r.img.FillMode != canvas.ImageFillContain {
		t.Fatalf("default FillMode = %v, want ImageFillContain", r.img.FillMode)
	}
	if r.img.ScaleMode != canvas.ImageScaleFastest {
		t.Fatalf("default ScaleMode = %v, want ImageScaleFastest", r.img.ScaleMode)
	}

	// Simulate secondary tap -> toggle Fit <-> Crop.
	secondaryTapped := false
	tile.SetCallbacks(nil, func(pos fyne.Position) {
		secondaryTapped = true
		if tile.FitMode() == VideoFitContain {
			tile.SetFitMode(VideoFitCover)
		} else {
			tile.SetFitMode(VideoFitContain)
		}
	})
	tile.TappedSecondary(&fyne.PointEvent{AbsolutePosition: fyne.NewPos(50, 50)})
	if !secondaryTapped || r.img.FillMode != canvas.ImageFillCover {
		t.Fatalf("expected secondary tap to switch to ImageFillCover, got tapped=%v fill=%v", secondaryTapped, r.img.FillMode)
	}
	tile.TappedSecondary(&fyne.PointEvent{AbsolutePosition: fyne.NewPos(50, 50)})
	if r.img.FillMode != canvas.ImageFillContain {
		t.Fatalf("expected second secondary tap to restore ImageFillContain, got %v", r.img.FillMode)
	}

	// Verify UpdateCallParticipantFrame delivers subsequent frames via SubscribeVideoFrames
	// without firing TopicCallPeers, and still drops late frames after camera off.
	st := store.NewAppState()
	var topicCount atomic.Int32
	var frameCount atomic.Int32
	st.Subscribe(func(topic store.ChangeTopic) {
		if topic == store.TopicCallPeers {
			topicCount.Add(1)
		}
	})
	st.SubscribeVideoFrames(func(peerAddr string, f image.Image) {
		if peerAddr == "peer-video-1" && f != nil {
			frameCount.Add(1)
		}
	})

	st.UpsertCallParticipant(store.CallParticipant{PeerAddr: "peer-video-1", HasVideo: true})
	afterUpsertTopics := topicCount.Load()

	st.UpdateCallParticipantFrame("peer-video-1", frame1)
	st.UpdateCallParticipantFrame("peer-video-1", frame2)
	if topicCount.Load() != afterUpsertTopics {
		t.Fatalf("expected subsequent frames not to fire TopicCallPeers: got %d, want %d", topicCount.Load(), afterUpsertTopics)
	}
	if frameCount.Load() != 2 {
		t.Fatalf("expected 2 video frame notifications, got %d", frameCount.Load())
	}

	// Turn camera off -> late frame must be dropped!
	st.UpsertCallParticipant(store.CallParticipant{PeerAddr: "peer-video-1", HasVideo: false, IsScreen: false})
	st.UpdateCallParticipantFrame("peer-video-1", frame1)
	if frameCount.Load() != 2 {
		t.Fatalf("expected late frame after camera off to be dropped, got frameCount=%d", frameCount.Load())
	}
}

func TestComputeDrawnVideoPixelsAndSinglePanePinGuard(t *testing.T) {
	// 1. Wide viewport (1300x360) with 1920x1080 source:
	// Fit (Contain) fits height 360 -> 640x360; Crop (Cover) fills width 1300 -> 1300x731.
	fitW, fitH := computeDrawnVideoPixels(1920, 1080, 1300, 360, VideoFitContain)
	if fitW != 640 || fitH != 360 {
		t.Fatalf("wide Fit = (%d,%d), want (640,360)", fitW, fitH)
	}
	cropW, cropH := computeDrawnVideoPixels(1920, 1080, 1300, 360, VideoFitCover)
	if cropW != 1300 || cropH != 731 {
		t.Fatalf("wide Crop = (%d,%d), want (1300,731)", cropW, cropH)
	}
	if cropW <= fitW || cropH <= fitH {
		t.Fatalf("expected Crop (%d,%d) > Fit (%d,%d) so Crop stays sharp", cropW, cropH, fitW, fitH)
	}

	// 2. Tall viewport (400x800) with 1920x1080 source:
	// Fit fits width 400 -> 400x225; Crop fills height 800 -> 1422x800.
	tFitW, tFitH := computeDrawnVideoPixels(1920, 1080, 400, 800, VideoFitContain)
	if tFitW != 400 || tFitH != 225 {
		t.Fatalf("tall Fit = (%d,%d), want (400,225)", tFitW, tFitH)
	}
	tCropW, tCropH := computeDrawnVideoPixels(1920, 1080, 400, 800, VideoFitCover)
	if tCropW != 1422 || tCropH != 800 {
		t.Fatalf("tall Crop = (%d,%d), want (1422,800)", tCropW, tCropH)
	}

	// 3. Never upscales beyond source dimensions.
	noUpW, noUpH := computeDrawnVideoPixels(640, 360, 1920, 1080, VideoFitContain)
	if noUpW != 640 || noUpH != 360 {
		t.Fatalf("expected no upscale, got (%d,%d)", noUpW, noUpH)
	}

	// 4. Single-pane pinning guard: TogglePin is a no-op with 1 participant,
	// and stale pin clears when remote peer leaves leaving 1 participant.
	app := test.NewApp()
	defer app.Quit()
	win := test.NewWindow(nil)
	defer win.Close()
	st := store.NewAppState()
	stage := NewMediaStageView(win, st, false, MediaStageCallbacks{})

	solo := []store.CallParticipant{
		{PeerAddr: "local-self", ShortAddr: "local", IsLocal: true, HasVideo: true},
	}
	stage.RefreshParticipants(solo)
	stage.TogglePin("local-self")
	if stage.pinnedPeerAddr != "" || stage.UnpinBtn.Visible() {
		t.Fatalf("expected TogglePin to be a no-op with 1 participant, got pinned=%q", stage.pinnedPeerAddr)
	}

	// With 2 participants, pinning works; when peer leaves back to 1, pin clears automatically.
	two := append(append([]store.CallParticipant(nil), solo...), store.CallParticipant{
		PeerAddr: "remote-1", ShortAddr: "rem1", HasAudio: true,
	})
	stage.RefreshParticipants(two)
	stage.TogglePin("local-self")
	if stage.pinnedPeerAddr != "local-self" || !stage.UnpinBtn.Visible() {
		t.Fatalf("expected pin to succeed with 2 participants, got pinned=%q", stage.pinnedPeerAddr)
	}
	stage.RefreshParticipants(solo)
	if stage.pinnedPeerAddr != "" || stage.UnpinBtn.Visible() {
		t.Fatalf("expected stale pin to clear when down to 1 participant, got pinned=%q", stage.pinnedPeerAddr)
	}
}

func TestMessageRowMenuInlineEditAndAttachParity(t *testing.T) {
	app := test.NewApp()
	defer app.Quit()
	win := test.NewWindow(nil)
	defer win.Close()
	win.Resize(fyne.NewSize(800, 600))

	// 1. ChatMultiLineEntry Escape triggers OnCancel.
	cancelled := false
	entry := NewChatMultiLineEntry(nil)
	entry.OnCancel = func() { cancelled = true }
	entry.TypedKey(&fyne.KeyEvent{Name: fyne.KeyEscape})
	if !cancelled {
		t.Fatal("expected Escape to trigger OnCancel")
	}

	// 2. MessageRowWidget hover ⋮ (desktop vs mobile) & SecondaryTappable.
	var menuOpenedID string
	deskRow := NewMessageRowWidget(false, func(item store.MessageItem, _ fyne.Position) {
		menuOpenedID = item.ID
	})
	deskRow.boundItem = store.MessageItem{ID: "m1", Kind: store.MessageText, Text: "hi", IsSelf: true}
	deskRow.menuAllowed = true
	deskRow.MouseIn(&desktop.MouseEvent{})
	if !deskRow.menuBtn.Visible() {
		t.Fatal("expected desktop hover to show ⋮ menu button")
	}
	deskRow.ResetHover()
	if deskRow.menuBtn.Visible() {
		t.Fatal("expected ResetHover to hide ⋮ menu button")
	}
	deskRow.TappedSecondary(&fyne.PointEvent{AbsolutePosition: fyne.NewPos(40, 40)})
	if menuOpenedID != "m1" {
		t.Fatalf("expected TappedSecondary to open menu for m1, got %q", menuOpenedID)
	}

	mobRow := NewMessageRowWidget(true, nil)
	mobRow.menuAllowed = true
	mobRow.MouseIn(&desktop.MouseEvent{})
	if mobRow.menuBtn.Visible() {
		t.Fatal("expected mobile row to keep ⋮ button hidden")
	}

	// 3. ShowMessageContextPopUp ignores system and deleted messages, opens for text.
	if pop := ShowMessageContextPopUp(win, store.MessageItem{Kind: store.MessageSystem}, false, fyne.NewPos(10, 10), MessageMenuCallbacks{}); pop != nil {
		t.Fatal("expected nil popup for system message")
	}
	if pop := ShowMessageContextPopUp(win, store.MessageItem{Kind: store.MessageText, Deleted: true}, false, fyne.NewPos(10, 10), MessageMenuCallbacks{}); pop != nil {
		t.Fatal("expected nil popup for deleted message")
	}
	pop := ShowMessageContextPopUp(win, store.MessageItem{ID: "m1", Kind: store.MessageText, Text: "hello", IsSelf: true}, false, fyne.NewPos(10, 10), MessageMenuCallbacks{})
	if pop == nil {
		t.Fatal("expected non-nil popup for self text message")
	}
	pop.Hide()

	// 4. ChatFeedView SetAttachEnabled DM parity & inline edit draft preservation.
	st := store.NewAppState()
	var editedID, editedText string
	feed := NewChatFeedView(win, st, false, ChatFeedCallbacks{
		OnEdit: func(msgID, newText string) {
			editedID, editedText = msgID, newText
		},
	})
	feed.SetAttachEnabled(false)
	if !feed.AttachBtn.Disabled() {
		t.Fatal("expected AttachBtn disabled when SetAttachEnabled(false)")
	}
	feed.SetEvictedLockout(false)
	if !feed.AttachBtn.Disabled() {
		t.Fatal("expected AttachBtn to stay disabled in DM after SetEvictedLockout(false)")
	}
	feed.SetAttachEnabled(true)
	if feed.AttachBtn.Disabled() {
		t.Fatal("expected AttachBtn enabled in unlocked group room")
	}

	msg1 := store.MessageItem{ID: "m1", ScopeID: "main", Kind: store.MessageText, Text: "original", IsSelf: true}
	feed.RefreshMessages("main", []store.MessageItem{msg1})
	feed.StartEdit(msg1)
	feed.editingDraft = "updated text"
	// Incoming message from another peer must not clear or overwrite active draft.
	msg2 := store.MessageItem{ID: "m2", ScopeID: "main", Kind: store.MessageText, Text: "peer msg", IsSelf: false}
	feed.RefreshMessages("main", []store.MessageItem{msg1, msg2})
	if feed.editingMsgID != "m1" || feed.editingDraft != "updated text" {
		t.Fatalf("expected edit draft preserved across RefreshMessages, got id=%q draft=%q", feed.editingMsgID, feed.editingDraft)
	}
	feed.commitEdit()
	if editedID != "m1" || editedText != "updated text" {
		t.Fatalf("expected OnEdit(m1, updated text), got (%q, %q)", editedID, editedText)
	}
}

func TestInitialE2EENoticeOnRoomCreate(t *testing.T) {
	app := test.NewApp()
	defer app.Quit()

	win := test.NewWindow(nil)
	defer win.Close()
	win.Resize(fyne.NewSize(1024, 680))

	st := store.NewAppState()
	dbg := debuglog.New()
	med := media.NewManager(true)
	mgr := session.NewManager(st, dbg, med)
	mgr.SetSignalingURL("")
	defer mgr.Close()

	shell := NewAppShell(app, win, st, mgr, med)
	test.Tap(shell.Welcome.CreateBtn)

	msgs := st.MessagesSnapshot("main")
	if len(msgs) == 0 {
		t.Fatal("expected initial E2EE system notice message in main room")
	}
	first := msgs[0]
	if first.Kind != store.MessageSystem {
		t.Fatalf("expected first message kind=MessageSystem, got %v", first.Kind)
	}
	if !strings.Contains(first.Text, "Ephemeral End-to-End Encryption") {
		t.Fatalf("expected E2EE notice text, got %q", first.Text)
	}
	if first.ShortAuthor != "System · E2EE" {
		t.Fatalf("expected ShortAuthor 'System · E2EE', got %q", first.ShortAuthor)
	}

	row := NewMessageRowWidget(false, nil)
	shell.ChatFeed.bindMessageRow(0, first, row)
	if !row.sysAlert.Visible() || row.userBox.Visible() {
		t.Fatal("expected E2EE system message row to display evaui.AlertInfo and hide user bubble chrome")
	}
	if row.menuAllowed {
		t.Fatal("expected E2EE system message row to disallow context menu")
	}
}
