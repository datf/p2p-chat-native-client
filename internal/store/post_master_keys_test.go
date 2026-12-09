package store

import (
	"image"
	"testing"
)

func TestUpsertPeer_NonDestructiveProfilePreservation(t *testing.T) {
	st := NewAppState()
	st.SetPeerProfile(UserProfileInfo{
		SessionPub:  "sess-alice",
		MasterPub:   "master-alice",
		DisplayName: "Alice",
		Status:      "Online",
		AvatarHash:  "abc123",
	}, "transport-alice")

	// Upsert with empty profile fields (simulating message/commit upsert).
	st.UpsertPeer(PeerInfo{
		Address:      "sess-alice",
		TransportPub: "transport-alice",
		IsDirect:     true,
	})

	peers := st.PeersSnapshot()
	if len(peers) != 1 {
		t.Fatalf("expected 1 peer, got %d", len(peers))
	}
	if peers[0].DisplayName != "Alice" || peers[0].MasterPub != "master-alice" || !peers[0].IsClaimed || peers[0].AvatarHash != "abc123" {
		t.Fatalf("profile fields were not preserved/hydrated: %+v", peers[0])
	}

	// Second UpsertPeer with empty fields must not wipe existing metadata.
	st.UpsertPeer(PeerInfo{
		Address:  "sess-alice",
		IsDirect: false,
	})
	peers = st.PeersSnapshot()
	if peers[0].DisplayName != "Alice" || peers[0].TransportPub != "transport-alice" {
		t.Fatalf("second UpsertPeer wiped profile/transport fields: %+v", peers[0])
	}
}

func TestMainRoomPropertiesAndRecentRoomsNamePersistence(t *testing.T) {
	st := NewAppState()
	st.StartRoom("room-1234567890", "key-abc", "#room=room-1234567890", true, 1)
	st.AddRecentRoom(RecentRoom{
		RoomID:       "room-1234567890",
		BootstrapKey: "key-abc",
		Name:         ShortAddr("room-1234567890"),
		Link:         "#room=room-1234567890&key=key-abc",
	})

	st.SetMainRoomProperties("room-1234567890", "Engineering Lounge", "Team sync")
	title, _ := st.ActiveSessionTitle.Get()
	if title != "# Engineering Lounge" {
		t.Fatalf("expected title '# Engineering Lounge', got %q", title)
	}

	// Switch to DM and back to main: room name must NOT reset to hex ShortAddr.
	st.EnsureDMSession("peer-bob", "dm-bob", "dm-key")
	st.SelectSession("peer-bob")
	st.SelectSession("main")
	title, _ = st.ActiveSessionTitle.Get()
	if title != "# Engineering Lounge" {
		t.Fatalf("SelectSession('main') reset room title to %q", title)
	}

	// Re-adding recent room with hex fallback must preserve custom name.
	recent := st.AddRecentRoom(RecentRoom{
		RoomID: "room-1234567890",
		Name:   ShortAddr("room-1234567890"),
	})
	if len(recent) != 1 || recent[0].Name != "Engineering Lounge" || recent[0].BootstrapKey != "key-abc" {
		t.Fatalf("AddRecentRoom clobbered custom name or key: %+v", recent)
	}
}

func TestCallParticipant_DualCamAndScreenFrames(t *testing.T) {
	st := NewAppState()
	camImg := image.NewRGBA(image.Rect(0, 0, 16, 16))
	scrImg := image.NewRGBA(image.Rect(0, 0, 32, 32))

	st.UpsertCallParticipant(CallParticipant{
		PeerAddr:    "peer-a",
		DisplayName: "Alice",
		HasVideo:    true,
		IsScreen:    true,
	})
	st.UpdateCallParticipantCamFrame("peer-a", camImg)
	st.UpdateCallParticipantScreenFrame("peer-a", scrImg)

	snaps := st.CallParticipantsSnapshot()
	if len(snaps) != 1 || snaps[0].CamFrame == nil || snaps[0].ScreenFrame == nil {
		t.Fatalf("expected both CamFrame and ScreenFrame populated: %+v", snaps)
	}

	// Turning off screen must clear ScreenFrame while preserving CamFrame.
	st.UpsertCallParticipant(CallParticipant{
		PeerAddr: "peer-a",
		HasVideo: true,
		IsScreen: false,
	})
	snaps = st.CallParticipantsSnapshot()
	if snaps[0].CamFrame == nil || snaps[0].ScreenFrame != nil {
		t.Fatalf("expected CamFrame preserved and ScreenFrame cleared: %+v", snaps[0])
	}
}
