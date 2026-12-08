package store

import (
	"fmt"
	"image"
	"testing"
	"time"

	"fyne.io/fyne/v2/test"
)

func TestAppStateRoomAndDMSessions(t *testing.T) {
	app := test.NewApp()
	defer app.Quit()

	s := NewAppState()
	s.SetIdentity("abcdef1234567890")
	if got, _ := s.SelfShort.Get(); got != "abcdef12" {
		t.Fatalf("SelfShort = %q, want abcdef12", got)
	}

	s.StartRoom("room-1", "key-1", "#room=room-1&key=key-1", true, 1)
	if inRoom, _ := s.InRoom.Get(); !inRoom {
		t.Fatal("expected InRoom=true after StartRoom")
	}
	if ep, _ := s.ActiveEpoch.Get(); ep != 1 {
		t.Fatalf("ActiveEpoch = %d, want 1", ep)
	}

	dm := s.EnsureDMSession("peer-bob-1234", "dm-1", "dm-key-1")
	if !dm.IsDM || dm.ID != "peer-bob-1234" {
		t.Fatalf("unexpected DM session: %+v", dm)
	}

	// Message arriving in inactive DM increments unread badge.
	s.AppendMessage(MessageItem{
		ID:        "msg-1",
		ScopeID:   "peer-bob-1234",
		Kind:      MessageText,
		Author:    "peer-bob-1234",
		Text:      "secret hello",
		Timestamp: time.Now(),
	})
	// Duplicate ID must be ignored.
	s.AppendMessage(MessageItem{
		ID:        "msg-1",
		ScopeID:   "peer-bob-1234",
		Kind:      MessageText,
		Author:    "peer-bob-1234",
		Text:      "secret hello",
		Timestamp: time.Now(),
	})

	sess, ok := s.SessionByID("peer-bob-1234")
	if !ok || sess.UnreadCount != 1 {
		t.Fatalf("expected UnreadCount=1, got %+v (ok=%v)", sess, ok)
	}

	// Selecting the DM clears unread count.
	s.SelectSession("peer-bob-1234")
	sess, _ = s.SessionByID("peer-bob-1234")
	if sess.UnreadCount != 0 {
		t.Fatalf("expected UnreadCount=0 after select, got %d", sess.UnreadCount)
	}

	// Closing DM switches active session back to main.
	s.CloseDMSession("peer-bob-1234")
	if active, _ := s.ActiveSessionID.Get(); active != "main" {
		t.Fatalf("ActiveSessionID = %q, want main", active)
	}

	// Recent rooms capped at 8.
	for i := 0; i < 12; i++ {
		s.AddRecentRoom(RecentRoom{RoomID: fmt.Sprintf("r-%d", i), Name: fmt.Sprintf("r-%d", i)})
	}
	if got := len(s.RecentRoomsSnapshot()); got != 8 {
		t.Fatalf("RecentRoomsSnapshot len = %d, want 8", got)
	}

	s.ResetForLeave()
	if inRoom, _ := s.InRoom.Get(); inRoom {
		t.Fatal("expected InRoom=false after ResetForLeave")
	}
}

func TestAppStateCallCameraOffPeerDirectAndLastIncomingMessage(t *testing.T) {
	app := test.NewApp()
	defer app.Quit()

	s := NewAppState()
	s.StartRoom("room-1", "key-1", "#room=room-1&key=key-1", true, 1)

	// 1. Camera-off clears stale Frame and drops late-arriving frames.
	frame := image.NewRGBA(image.Rect(0, 0, 16, 16))
	s.UpsertCallParticipant(CallParticipant{
		PeerAddr: "peer-a",
		HasAudio: true,
		HasVideo: true,
	})
	s.UpdateCallParticipantFrame("peer-a", frame)
	if snap := s.CallParticipantsSnapshot(); len(snap) != 1 || snap[0].Frame == nil {
		t.Fatalf("expected Frame to be set while HasVideo=true, got %+v", snap)
	}

	s.UpsertCallParticipant(CallParticipant{
		PeerAddr: "peer-a",
		HasAudio: true,
		HasVideo: false,
		IsScreen: false,
	})
	if snap := s.CallParticipantsSnapshot(); len(snap) != 1 || snap[0].Frame != nil {
		t.Fatalf("expected Frame to be cleared when HasVideo=false && IsScreen=false, got %+v", snap)
	}

	// Late frame after camera-off must be dropped and not re-enable HasVideo.
	s.UpdateCallParticipantFrame("peer-a", frame)
	if snap := s.CallParticipantsSnapshot(); len(snap) != 1 || snap[0].Frame != nil || snap[0].HasVideo {
		t.Fatalf("expected late frame after camera-off to be dropped, got %+v", snap)
	}

	// 2. MarkPeerDirect must NOT insert unknown overlay peers into room roster.
	s.MarkPeerDirect("stranger-other-room", true)
	if len(s.PeersSnapshot()) != 0 {
		t.Fatalf("MarkPeerDirect inserted unknown peer: %+v", s.PeersSnapshot())
	}
	s.UpsertPeer(PeerInfo{Address: "room-member-1", IsDirect: false})
	s.MarkPeerDirect("room-member-1", true)
	if peers := s.PeersSnapshot(); len(peers) != 1 || !peers[0].IsDirect {
		t.Fatalf("expected room-member-1 IsDirect=true, got %+v", peers)
	}

	// 3. LastIncomingMessage ignores self/system and survives tab switches.
	if s.LastIncomingMessage() != nil {
		t.Fatalf("expected nil LastIncomingMessage initially, got %+v", s.LastIncomingMessage())
	}
	s.AppendSystemMessage("main", "system notice")
	s.AppendMessage(MessageItem{ID: "self-1", ScopeID: "main", Kind: MessageText, Author: "me", IsSelf: true, Text: "hi"})
	if s.LastIncomingMessage() != nil {
		t.Fatalf("expected nil LastIncomingMessage after self/system messages, got %+v", s.LastIncomingMessage())
	}
	s.EnsureDMSession("peer-b", "dm-b", "key-b")
	s.AppendMessage(MessageItem{ID: "dm-in-1", ScopeID: "peer-b", Kind: MessageText, Author: "peer-b", ShortAuthor: "peer-b", Text: "hello dm"})
	last := s.LastIncomingMessage()
	if last == nil || last.ID != "dm-in-1" {
		t.Fatalf("expected LastIncomingMessage dm-in-1, got %+v", last)
	}
	s.SelectSession("peer-b")
	if after := s.LastIncomingMessage(); after == nil || after.ID != "dm-in-1" {
		t.Fatalf("expected LastIncomingMessage to remain dm-in-1 across SelectSession, got %+v", after)
	}
}

func TestAppStateEditAndDeleteMessage(t *testing.T) {
	app := test.NewApp()
	defer app.Quit()

	s := NewAppState()
	s.StartRoom("room-1", "key-1", "#room=room-1&key=key-1", true, 1)
	s.EnsureDMSession("peer-b", "dm-b", "key-b")

	s.AppendMessage(MessageItem{
		ID:        "m1",
		ScopeID:   "peer-b",
		Kind:      MessageText,
		Author:    "peer-b",
		Text:      "initial",
		Timestamp: time.UnixMilli(1000),
	})
	sess, _ := s.SessionByID("peer-b")
	if sess.UnreadCount != 1 {
		t.Fatalf("expected UnreadCount=1, got %d", sess.UnreadCount)
	}

	// Editing must update text/flags without bumping unread or changing LastIncomingMessage.
	editedAt := time.UnixMilli(2000)
	if !s.EditMessage("peer-b", "m1", "updated", editedAt) {
		t.Fatal("expected EditMessage to return true")
	}
	sess, _ = s.SessionByID("peer-b")
	if sess.UnreadCount != 1 {
		t.Fatalf("EditMessage must not bump UnreadCount, got %d", sess.UnreadCount)
	}
	msgs := s.MessagesSnapshot("peer-b")
	var got MessageItem
	for _, m := range msgs {
		if m.ID == "m1" {
			got = m
		}
	}
	if got.Text != "updated" || !got.Edited || !got.EditedAt.Equal(editedAt) || got.Deleted {
		t.Fatalf("unexpected message after edit: %+v", got)
	}

	// Deleting clears text/edited and sets Deleted=true; subsequent edits are rejected.
	if !s.DeleteMessage("peer-b", "m1") {
		t.Fatal("expected DeleteMessage to return true")
	}
	if s.EditMessage("peer-b", "m1", "after delete", time.UnixMilli(3000)) {
		t.Fatal("expected EditMessage on deleted message to return false")
	}
	if s.DeleteMessage("peer-b", "m1") {
		t.Fatal("expected duplicate DeleteMessage to return false")
	}
	msgs = s.MessagesSnapshot("peer-b")
	for _, m := range msgs {
		if m.ID == "m1" {
			got = m
		}
	}
	if got.Text != "" || got.Edited || !got.Deleted {
		t.Fatalf("unexpected message after delete: %+v", got)
	}
}
