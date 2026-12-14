package session

import (
	"testing"
	"time"

	cot "github.com/datf/cotilla-protocol/pkg/cotilla"
	"github.com/datf/p2p-chat-native-client/internal/debuglog"
	"github.com/datf/p2p-chat-native-client/internal/media"
	"github.com/datf/p2p-chat-native-client/internal/store"
)

func newTestManager(t *testing.T) *Manager {
	t.Helper()
	st := store.NewAppState()
	med := media.NewManager(true)
	t.Cleanup(med.CloseAll)
	dbg := debuglog.New()
	return NewManager(st, dbg, med)
}

func TestSyncRoomRoster_ClearsLastDepartedPeer(t *testing.T) {
	mgr := newTestManager(t)
	if err := mgr.CreateRoom(); err != nil {
		t.Fatalf("CreateRoom: %v", err)
	}
	defer func() { _ = mgr.LeaveRoom() }()

	// Seed a remote peer in state, then sync against the live 1-member (self-only) MLS room.
	mgr.state.UpsertPeer(store.PeerInfo{Address: "remote-session-1", ShortAddr: "remote-s"})
	if len(mgr.state.PeersSnapshot()) != 1 {
		t.Fatalf("expected 1 seeded peer")
	}

	if ok := mgr.syncRoomRoster(""); !ok {
		t.Fatal("expected syncRoomRoster to return true even when only self remains")
	}
	if got := mgr.state.PeersSnapshot(); len(got) != 0 {
		t.Fatalf("expected last departed peer to be cleared, got %+v", got)
	}
}

func TestLoadStoredAccount_HydratesSavedDMsAndSelfProfile(t *testing.T) {
	mgr := newTestManager(t)
	if err := mgr.CreateRoom(); err != nil {
		t.Fatalf("CreateRoom: %v", err)
	}
	defer func() { _ = mgr.LeaveRoom() }()

	_, acct, err := cot.GenerateStoredAccount("TestDesktop")
	if err != nil {
		t.Fatalf("GenerateStoredAccount: %v", err)
	}
	acct.Profile = &cot.UserProfile{DisplayName: "AliceNative", UpdatedAt: time.Now().UnixMilli()}
	dmKey, _ := cot.GenerateRoomKey()
	acct.SavedDMs = map[string]cot.SavedDMRecord{
		"dm-room-1": {
			ScopeID:       "dm-room-1",
			RoomKey:       dmKey.String(),
			PeerAddr:      "peer-tp-1",
			PeerMasterPub: "peer-master-1",
			Title:         "BobSaved",
			JoinedAt:      time.Now().UnixMilli(),
		},
		"dm-room-removed": {
			ScopeID:       "dm-room-removed",
			RoomKey:       dmKey.String(),
			PeerAddr:      "peer-tp-2",
			PeerMasterPub: "peer-master-2",
			Title:         "RemovedPeer",
			RemovedAt:     time.Now().UnixMilli(),
		},
	}

	mgr.LoadStoredAccount(acct)

	// Self display name must resolve for both overlay and session addresses.
	selfSess := mgr.selfSessionAddress()
	if got := mgr.state.ResolveDisplayName(selfSess, ""); got != "AliceNative" {
		t.Fatalf("expected self session display name AliceNative, got %q", got)
	}

	// Non-tombstoned SavedDM must be hydrated in manager and store; tombstoned must be skipped.
	if got := mgr.DMRoomID("peer-tp-1"); got != "dm-room-1" {
		t.Fatalf("expected hydrated DM room dm-room-1, got %q", got)
	}
	if got := mgr.DMRoomID("peer-tp-2"); got != "" {
		t.Fatalf("expected tombstoned DM to be skipped, got %q", got)
	}
	foundBob := false
	for _, sess := range mgr.state.SessionsSnapshot() {
		if sess.IsDM && sess.RoomID == "dm-room-1" && sess.Name == "DM: BobSaved" {
			foundBob = true
		}
	}
	if !foundBob {
		t.Fatalf("expected DM session 'DM: BobSaved' in store, got %+v", mgr.state.SessionsSnapshot())
	}
}

func TestSetPeerProfile_CrossMergesCachedMasterPubIntoDMTitle(t *testing.T) {
	st := store.NewAppState()
	st.SetPeerProfile(store.UserProfileInfo{
		MasterPub:   "master-bob",
		DisplayName: "BobMaster",
	}, "")
	st.EnsureDMSession("tp-bob", "dm-bob", "0001")
	st.SetPeerProfile(store.UserProfileInfo{
		SessionPub: "tp-bob",
		MasterPub:  "master-bob",
	}, "tp-bob")

	var dmTitle string
	for _, sess := range st.SessionsSnapshot() {
		if sess.IsDM && sess.PeerAddr == "tp-bob" {
			dmTitle = sess.Name
		}
	}
	if dmTitle != "DM: BobMaster" {
		t.Fatalf("expected DM title 'DM: BobMaster' from cross-merged MasterPub profile, got %q", dmTitle)
	}
}

func TestStartRoom_HydratesRecentRoomName(t *testing.T) {
	st := store.NewAppState()
	st.AddRecentRoom(store.RecentRoom{
		RoomID:       "room-1234567890",
		BootstrapKey: "0001",
		Name:         "Design Sync",
		JoinedAt:     time.Now().UnixMilli(),
	})
	st.StartRoom("room-1234567890", "0001", "#room=room-1234567890&key=0001", false, 1)

	title, _ := st.ActiveSessionTitle.Get()
	if title != "# Design Sync" {
		t.Fatalf("expected ActiveSessionTitle '# Design Sync', got %q", title)
	}
	sessions := st.SessionsSnapshot()
	if len(sessions) == 0 || sessions[0].Name != "Design Sync" {
		t.Fatalf("expected main session Name 'Design Sync', got %+v", sessions)
	}
}
