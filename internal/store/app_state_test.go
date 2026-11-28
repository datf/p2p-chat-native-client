package store

import (
	"fmt"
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
