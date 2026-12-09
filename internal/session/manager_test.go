package session

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"image"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"fyne.io/fyne/v2/test"
	"github.com/coder/websocket"
	cot "github.com/datf/cotilla-protocol/pkg/cotilla"
	"github.com/datf/cotilla-protocol/pkg/cotillartc"
	"github.com/datf/p2p-chat-native-client/internal/debuglog"
	"github.com/datf/p2p-chat-native-client/internal/media"
	"github.com/datf/p2p-chat-native-client/internal/store"
)

func TestMain(m *testing.M) {
	app := test.NewApp()
	code := m.Run()
	app.Quit()
	os.Exit(code)
}

func TestInviteLinkRoundTripPreservesPlusAndParent(t *testing.T) {
	// Key containing '+' and '/' to ensure base64 characters are not mangled.
	keyBytes := make([]byte, 32)
	for i := range keyBytes {
		keyBytes[i] = byte(0xFB - i)
	}
	var rk cot.RoomKey
	copy(rk[:], keyBytes)
	keyStr := rk.String()

	parent := &cot.ChannelInvite{
		RoomID:     "room-parent",
		InviterPub: "aaaa1111",
		EpochID:    1,
		ExpiresAt:  time.Now().Add(time.Hour).UnixMilli(),
		Signature:  "sig-parent",
	}
	child := &cot.ChannelInvite{
		RoomID:       "room-parent",
		InviterPub:   "bbbb2222",
		RoomKey:      keyStr,
		EpochID:      2,
		ExpiresAt:    time.Now().Add(time.Hour).UnixMilli(),
		Signature:    "sig-child",
		ParentInvite: parent,
	}

	hash := BuildInviteHash("room-parent", keyStr, child)
	fullURL := "https://cotilla.example/" + hash

	gotRoom, gotKey, gotInv, err := ParseInviteLink(fullURL)
	if err != nil {
		t.Fatalf("ParseInviteLink: %v", err)
	}
	if gotRoom != "room-parent" {
		t.Fatalf("roomID = %q, want room-parent", gotRoom)
	}
	if gotKey != keyStr {
		t.Fatalf("roomKey = %q, want %q", gotKey, keyStr)
	}
	if gotInv == nil || gotInv.InviterPub != "bbbb2222" || gotInv.EpochID != 2 {
		t.Fatalf("unexpected child invite: %+v", gotInv)
	}
	if gotInv.ParentInvite == nil || gotInv.ParentInvite.InviterPub != "aaaa1111" {
		t.Fatalf("parent invite chain lost: %+v", gotInv.ParentInvite)
	}
}

// testGatewayHub runs a minimal 1:1 /ws signaling gateway + cotilla.Node overlay hub
// matching cmd/server's exact handshake (register -> offer -> answer -> ok).
type testGatewayHub struct {
	server *httptest.Server
	wsURL  string
	id     *cot.Identity
	pion   *cotillartc.PionTransport
	node   *cot.Node
}

func startTestGatewayHub(t *testing.T) *testGatewayHub {
	t.Helper()
	id, err := cot.NewIdentityFromSeed(bytes.Repeat([]byte{0x99}, 32))
	if err != nil {
		t.Fatalf("gateway identity: %v", err)
	}
	var node *cot.Node
	pion := cotillartc.New(id.Address(), nil, func(from string, data []byte) {
		if node != nil {
			node.HandleWire(from, data)
		}
	})
	cfg := cot.DefaultConfig()
	node = cot.NewNode(id, "", cot.RoomKey{}, cfg, pion, cot.Hooks{})
	pion.OnOpen(func(addr string) { node.AddPeer(addr) })
	pion.OnClose(func(addr string) { node.RemovePeer(addr) })

	type wsMsg struct {
		Type      string `json:"type"`
		Peer      string `json:"peer"`
		Target    string `json:"target,omitempty"`
		SDP       string `json:"sdp,omitempty"`
		Timestamp int64  `json:"timestamp,omitempty"`
		Signature string `json:"signature,omitempty"`
	}

	mux := http.NewServeMux()
	mux.HandleFunc("/ws", func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
		if err != nil {
			return
		}
		defer conn.Close(websocket.StatusNormalClosure, "")
		ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
		defer cancel()

		_, raw, err := conn.Read(ctx)
		if err != nil {
			return
		}
		var reg wsMsg
		if err := json.Unmarshal(raw, &reg); err != nil || reg.Type != "register" || reg.Peer == "" {
			return
		}
		if !cot.Verify(reg.Peer, cot.CanonicalSignalingMsg("register", reg.Peer, "", "", reg.Timestamp), reg.Signature) {
			return
		}
		handshakeOK := false
		defer func() {
			if !handshakeOK {
				pion.ClosePeer(reg.Peer)
			}
		}()
		if pion.HasActiveOrPending(reg.Peer) {
			pion.ClosePeer(reg.Peer)
		}
		offerSDP, err := pion.CreateOffer(reg.Peer)
		if err != nil {
			return
		}
		now := time.Now().UnixMilli()
		sig := hex.EncodeToString(id.Sign(cot.CanonicalSignalingMsg("offer", id.Address(), reg.Peer, offerSDP, now)))
		offerBytes, _ := json.Marshal(wsMsg{
			Type: "offer", Peer: id.Address(), Target: reg.Peer, SDP: offerSDP, Timestamp: now, Signature: sig,
		})
		if err := conn.Write(ctx, websocket.MessageText, offerBytes); err != nil {
			return
		}
		_, ansRaw, err := conn.Read(ctx)
		if err != nil {
			return
		}
		var ans wsMsg
		if err := json.Unmarshal(ansRaw, &ans); err != nil || ans.Type != "answer" || ans.Peer != reg.Peer || ans.Target != id.Address() {
			return
		}
		if !cot.Verify(ans.Peer, cot.CanonicalSignalingMsg("answer", ans.Peer, ans.Target, ans.SDP, ans.Timestamp), ans.Signature) {
			return
		}
		if err := pion.AcceptAnswer(reg.Peer, ans.SDP); err != nil {
			return
		}
		handshakeOK = true
		okBytes, _ := json.Marshal(wsMsg{Type: "ok", Peer: id.Address()})
		_ = conn.Write(ctx, websocket.MessageText, okBytes)
	})

	srv := httptest.NewServer(mux)
	wsURL := "ws" + strings.TrimPrefix(srv.URL, "http") + "/ws"
	hub := &testGatewayHub{server: srv, wsURL: wsURL, id: id, pion: pion, node: node}
	t.Cleanup(func() {
		node.StopMeshSupervisor()
		pion.Close()
		srv.Close()
	})
	return hub
}

func newTestPeer(t *testing.T, seedByte byte, wsURL string) (*store.AppState, *Manager) {
	t.Helper()
	st := store.NewAppState()
	mgr := NewManager(st, debuglog.New(), media.NewManager(true))
	mgr.SetSignalingURL(wsURL)
	mgr.SetSTUNURLs(nil)
	seedHex := hex.EncodeToString(bytes.Repeat([]byte{seedByte}, 32))
	if err := mgr.SetIdentityFromSeedHex(seedHex); err != nil {
		t.Fatalf("SetIdentityFromSeedHex: %v", err)
	}
	t.Cleanup(func() { mgr.Close() })
	return st, mgr
}

func waitFor(t *testing.T, timeout time.Duration, desc string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(25 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for: %s", desc)
}

func TestThreePeerMeshChatAttachmentFailoverEvictionAndDM(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping 3-peer WebRTC E2E test in -short mode")
	}

	hub := startTestGatewayHub(t)

	aliceState, alice := newTestPeer(t, 0x11, hub.wsURL)
	bobState, bob := newTestPeer(t, 0x22, hub.wsURL)
	charlieState, charlie := newTestPeer(t, 0x33, hub.wsURL)

	// 1. Alice creates MLS burner room (Epoch 1) and generates a signed invite link.
	if err := alice.CreateRoom(); err != nil {
		t.Fatalf("alice.CreateRoom: %v", err)
	}
	inviteLink, err := alice.GetInviteLink()
	if err != nil {
		t.Fatalf("alice.GetInviteLink: %v", err)
	}

	// 2. Bob and Charlie join via Alice's signed invite link.
	if err := bob.JoinRoomFromLink(inviteLink); err != nil {
		t.Fatalf("bob.JoinRoomFromLink: %v", err)
	}
	if err := charlie.JoinRoomFromLink(inviteLink); err != nil {
		t.Fatalf("charlie.JoinRoomFromLink: %v", err)
	}

	// Wait for all 3 peers to be admitted into the MLS group (epoch >= 3).
	waitFor(t, 15*time.Second, "all 3 peers admitted to MLS room", func() bool {
		aEp, _ := aliceState.ActiveEpoch.Get()
		bEp, _ := bobState.ActiveEpoch.Get()
		cEp, _ := charlieState.ActiveEpoch.Get()
		return aEp >= 3 && bEp >= 3 && cEp >= 3 &&
			len(aliceState.PeersSnapshot()) >= 2 &&
			len(bobState.PeersSnapshot()) >= 2 &&
			len(charlieState.PeersSnapshot()) >= 2
	})

	// 3. Group chat propagates across all 3 peers.
	if err := alice.SendMessage("main", "hello 3-peer mesh"); err != nil {
		t.Fatalf("alice.SendMessage: %v", err)
	}
	hasText := func(st *store.AppState, scope, want string) bool {
		for _, m := range st.MessagesSnapshot(scope) {
			if m.Text == want {
				return true
			}
		}
		return false
	}
	waitFor(t, 8*time.Second, "bob & charlie receive group message", func() bool {
		return hasText(bobState, "main", "hello 3-peer mesh") &&
			hasText(charlieState, "main", "hello 3-peer mesh")
	})

	// 4. On-demand attachment + swarm failover when uploader (Alice) departs.
	// Use unique per-client deterministic bytes (never shared across tests).
	payload := bytes.Repeat([]byte("alice-unique-fyne-fixture-0123456789"), 2400) // ~86 KB (2 chunks)
	meta, err := alice.ShareAttachment("report.bin", "application/octet-stream", payload)
	if err != nil {
		t.Fatalf("alice.ShareAttachment: %v", err)
	}

	hasOffer := func(st *store.AppState, fileID string) bool {
		for _, m := range st.MessagesSnapshot("main") {
			if m.FileID == fileID && m.IsOffer && !m.Verified && !m.IsDownloading {
				return true
			}
		}
		return false
	}
	waitFor(t, 8*time.Second, "bob & charlie receive metadata-only offer (no auto-download)", func() bool {
		return hasOffer(bobState, meta.FileID) && hasOffer(charlieState, meta.FileID)
	})

	// Bob downloads on-demand from Alice.
	if err := bob.DownloadAttachment(meta.FileID); err != nil {
		t.Fatalf("bob.DownloadAttachment: %v", err)
	}
	waitFor(t, 10*time.Second, "bob completes attachment download", func() bool {
		got, ok := bob.GetAttachmentData(meta.FileID)
		return ok && bytes.Equal(got, payload)
	})

	// Alice disconnects completely — Bob must now act as swarm seeder for Charlie!
	_ = alice.LeaveRoom()
	time.Sleep(250 * time.Millisecond)

	if err := charlie.DownloadAttachment(meta.FileID); err != nil {
		t.Fatalf("charlie.DownloadAttachment: %v", err)
	}
	waitFor(t, 12*time.Second, "charlie downloads attachment from bob after alice left", func() bool {
		got, ok := charlie.GetAttachmentData(meta.FileID)
		return ok && bytes.Equal(got, payload)
	})

	// 5. Bob and Charlie establish an isolated 1:1 DM, then Bob evicts Charlie from the group room.
	if err := bob.StartDM(charlie.Identity().Address()); err != nil {
		t.Fatalf("bob.StartDM: %v", err)
	}
	waitFor(t, 8*time.Second, "charlie receives pending DM invite", func() bool {
		return charlieState.PendingDMInviteSnapshot() != nil
	})
	invID := charlieState.PendingDMInviteSnapshot().Invite.InviteID
	if err := charlie.RespondDM(invID, true); err != nil {
		t.Fatalf("charlie.RespondDM: %v", err)
	}

	if err := bob.EvictPeer(charlie.Identity().Address(), "policy"); err != nil {
		t.Fatalf("bob.EvictPeer: %v", err)
	}
	waitFor(t, 8*time.Second, "charlie marked evicted from group room", func() bool {
		ev, _ := charlieState.IsEvicted.Get()
		return ev
	})

	// Evicted Charlie must NOT be able to send group messages.
	if err := charlie.SendMessage("main", "should fail"); err == nil {
		t.Fatal("expected evicted peer group send to fail")
	}

	// Yet Bob <-> Charlie isolated 1:1 DM MUST continue working after group eviction!
	if err := bob.SendMessage(charlie.Identity().Address(), "dm still alive after eviction"); err != nil {
		t.Fatalf("bob DM send: %v", err)
	}
	waitFor(t, 8*time.Second, "charlie receives isolated DM after group eviction", func() bool {
		return hasText(charlieState, bob.Identity().Address(), "dm still alive after eviction")
	})
}

func TestThreePeerSFrameCallAndEvictionRevocation(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping 3-peer SFrame A/V call test in -short mode")
	}

	hub := startTestGatewayHub(t)

	aliceState, alice := newTestPeer(t, 0x41, hub.wsURL)
	bobState, bob := newTestPeer(t, 0x42, hub.wsURL)
	charlieState, charlie := newTestPeer(t, 0x43, hub.wsURL)

	if err := alice.CreateRoom(); err != nil {
		t.Fatalf("alice.CreateRoom: %v", err)
	}
	inviteLink, err := alice.GetInviteLink()
	if err != nil {
		t.Fatalf("alice.GetInviteLink: %v", err)
	}
	if err := bob.JoinRoomFromLink(inviteLink); err != nil {
		t.Fatalf("bob.JoinRoomFromLink: %v", err)
	}
	if err := charlie.JoinRoomFromLink(inviteLink); err != nil {
		t.Fatalf("charlie.JoinRoomFromLink: %v", err)
	}

	waitFor(t, 15*time.Second, "all 3 peers admitted to MLS room", func() bool {
		aEp, _ := aliceState.ActiveEpoch.Get()
		bEp, _ := bobState.ActiveEpoch.Get()
		cEp, _ := charlieState.ActiveEpoch.Get()
		return aEp >= 3 && bEp >= 3 && cEp >= 3
	})

	// All 3 peers join the MLS-scoped group SFrame call.
	opts := cot.CallOptions{Audio: true}
	if err := alice.JoinCall("main", false, opts); err != nil {
		t.Fatalf("alice.JoinCall: %v", err)
	}
	if err := bob.JoinCall("main", false, opts); err != nil {
		t.Fatalf("bob.JoinCall: %v", err)
	}
	if err := charlie.JoinCall("main", false, opts); err != nil {
		t.Fatalf("charlie.JoinCall: %v", err)
	}

	roomID, _ := aliceState.RoomID.Get()
	bobCallAddr := bob.Node().ChannelSessionAddress(roomID)
	charlieCallAddr := charlie.Node().ChannelSessionAddress(roomID)

	// Wait for SFrame-encrypted Opus frames to be decrypted across all 3 peers and both secondary PCs on Alice.
	waitFor(t, 15*time.Second, "SFrame audio decrypted across 3-peer call", func() bool {
		return alice.MediaTransport().Stats().DecryptedAudio > 0 &&
			bob.MediaTransport().Stats().DecryptedAudio > 0 &&
			charlie.MediaTransport().Stats().DecryptedAudio > 0 &&
			alice.MediaTransport().HasPeer(roomID, bobCallAddr) &&
			alice.MediaTransport().HasPeer(roomID, charlieCallAddr)
	})

	// Alice evicts Charlie -> Charlie's SFrame key must be revoked and secondary PC closed.
	if err := alice.EvictPeer(charlie.Identity().Address(), "call-kick"); err != nil {
		t.Fatalf("alice.EvictPeer: %v", err)
	}
	waitFor(t, 8*time.Second, "alice closes charlie secondary call PC after eviction", func() bool {
		return !alice.MediaTransport().HasPeer(roomID, charlieCallAddr)
	})
	if !alice.MediaTransport().HasPeer(roomID, bobCallAddr) {
		t.Fatal("expected alice <-> bob secondary call PC to remain connected after charlie eviction")
	}
}

func TestHandlePeerJoinedDoesNotLeakOverlayPeersIntoRoomRoster(t *testing.T) {
	st, mgr := newTestPeer(t, 0x41, "")
	if err := mgr.CreateRoom(); err != nil {
		t.Fatalf("CreateRoom: %v", err)
	}
	roomID, _ := st.RoomID.Get()

	// Overlay peer from an unrelated room connects via HyParView / gateway mesh.
	stranger := "stranger-peer-other-room-0001"
	memberB := "room-member-peer-b-0002"
	memberC := "room-member-peer-c-0003"

	mgr.handlePeerJoined(stranger)
	mgr.handlePeerJoined(memberB)
	mgr.handlePeerJoined(memberC)
	if peers := st.PeersSnapshot(); len(peers) != 0 {
		t.Fatalf("handlePeerJoined leaked overlay peers into room roster: %+v", peers)
	}

	// Only peers discovered in the active roomID are added to the room roster.
	mgr.handleChannelDiscovered("unrelated-room-999", stranger)
	if peers := st.PeersSnapshot(); len(peers) != 0 {
		t.Fatalf("handleChannelDiscovered for unrelated room leaked peer: %+v", peers)
	}

	mgr.handleChannelDiscovered(roomID, memberB)
	mgr.handleChannelDiscovered(roomID, memberC)
	peers := st.PeersSnapshot()
	if len(peers) != 2 {
		t.Fatalf("expected 2 room peers, got %d (%+v)", len(peers), peers)
	}
	for _, p := range peers {
		if p.Address == stranger {
			t.Fatalf("stranger leaked into room roster: %+v", peers)
		}
	}
}

func TestToggleScreenCancelPreservesState(t *testing.T) {
	st, mgr := newTestPeer(t, 0x51, "")
	if err := mgr.CreateRoom(); err != nil {
		t.Fatalf("CreateRoom: %v", err)
	}
	if err := mgr.JoinCall("main", false, cot.CallOptions{Audio: false}); err != nil {
		t.Fatalf("JoinCall: %v", err)
	}

	// 1. User cancels the OS screen picker -> ScreenEnabled and IsScreen must remain false.
	mgr.med.ScreenStartHook = func(_ <-chan struct{}, _ func(image.Image, []byte)) error {
		return media.ErrScreenShareCancelled
	}
	if err := mgr.ToggleScreen(); !errors.Is(err, media.ErrScreenShareCancelled) {
		t.Fatalf("expected ErrScreenShareCancelled, got %v", err)
	}
	if enabled, _ := st.ScreenEnabled.Get(); enabled {
		t.Fatal("expected ScreenEnabled to remain false after picker cancellation")
	}
	for _, p := range st.CallParticipantsSnapshot() {
		if p.IsLocal && p.IsScreen {
			t.Fatal("expected local participant IsScreen to remain false after cancellation")
		}
	}

	// 2. Next click succeeds immediately without requiring an extra toggle-off click.
	mgr.med.ScreenStartHook = func(_ <-chan struct{}, _ func(image.Image, []byte)) error {
		return nil
	}
	if err := mgr.ToggleScreen(); err != nil {
		t.Fatalf("expected second ToggleScreen to succeed, got %v", err)
	}
	if enabled, _ := st.ScreenEnabled.Get(); !enabled {
		t.Fatal("expected ScreenEnabled to be true after user selects a screen")
	}
	foundLocalScreen := false
	for _, p := range st.CallParticipantsSnapshot() {
		if p.IsLocal && p.IsScreen {
			foundLocalScreen = true
		}
	}
	if !foundLocalScreen {
		t.Fatal("expected local participant IsScreen to be true after screen share starts")
	}
}
