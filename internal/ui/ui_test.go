package ui

import (
	"testing"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/test"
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

	// 6. MediaStage renders participants.
	st.UpsertCallParticipant(store.CallParticipant{
		PeerAddr:   "peer-bob-abcdef12",
		ShortAddr:  "peer-bob",
		HasAudio:   true,
		IsSpeaking: true,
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
