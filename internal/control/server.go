package control

import (
	"encoding/json"
	"io"
	"net/http"
	"strconv"

	"github.com/datf/cotilla-protocol/pkg/cotillartc"
	"github.com/datf/p2p-chat-native-client/internal/debuglog"
	"github.com/datf/p2p-chat-native-client/internal/session"
	"github.com/datf/p2p-chat-native-client/internal/store"
	"github.com/datf/p2p-chat-native-client/internal/ui"
)

// Server exposes a JSON HTTP control API for driving and inspecting a live
// Fyne native client (headless container or desktop window) during E2E tests.
type Server struct {
	name  string
	mode  string
	state *store.AppState
	mgr   *session.Manager
	dbg   *debuglog.Logger
	shell *ui.AppShell
}

type messageDTO struct {
	ID               string `json:"id"`
	Author           string `json:"author"`
	AuthorName       string `json:"author_name,omitempty"`
	AuthorMasterPub  string `json:"author_master_pub,omitempty"`
	AuthorAvatarHash string `json:"author_avatar_hash,omitempty"`
	AuthorHasAvatar  bool   `json:"author_has_avatar,omitempty"`
	Text             string `json:"text"`
	Timestamp        int64  `json:"timestamp"`
	IsSelf           bool   `json:"is_self"`
	Edited           bool   `json:"edited,omitempty"`
	Deleted          bool   `json:"deleted,omitempty"`
}

type attachmentDTO struct {
	FileID        string `json:"file_id"`
	Name          string `json:"name"`
	Hash          string `json:"hash"`
	Size          int64  `json:"size"`
	IsOffer       bool   `json:"is_offer"`
	IsDownloading bool   `json:"is_downloading"`
	Verified      bool   `json:"verified"`
}

type inviteDTO struct {
	InviteID  string `json:"invite_id"`
	From      string `json:"from"`
	RoomID    string `json:"room_id"`
	RoomKey   string `json:"room_key"`
	Title     string `json:"title,omitempty"`
	Timestamp int64  `json:"timestamp"`
}

// NewServer constructs an HTTP control server wired to the native client's state,
// session manager, debug logger, and optional AppShell UI controller.
func NewServer(name, mode string, state *store.AppState, mgr *session.Manager, dbg *debuglog.Logger, shell *ui.AppShell) *Server {
	if name == "" {
		name = "fyne-client"
	}
	if mode == "" {
		mode = "headless"
	}
	if mgr != nil {
		mgr.SetRecordCallFrames(true)
	}
	return &Server{
		name:  name,
		mode:  mode,
		state: state,
		mgr:   mgr,
		dbg:   dbg,
		shell: shell,
	}
}

// Handler returns the HTTP handler registering all control API routes.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/health", s.handleHealth)
	mux.HandleFunc("/status", s.handleStatus)
	mux.HandleFunc("/reset", s.handleReset)

	// Room, MLS membership & network fault injection
	mux.HandleFunc("/room/create", s.handleRoomCreate)
	mux.HandleFunc("/room/join", s.handleRoomJoin)
	mux.HandleFunc("/room/recent", s.handleRoomRecent)
	mux.HandleFunc("/room/join-recent", s.handleRoomJoinRecent)
	mux.HandleFunc("/room/leave", s.handleRoomLeave)
	mux.HandleFunc("/invite-link", s.handleInviteLink)
	mux.HandleFunc("/rotate-key", s.handleRotateKey)
	mux.HandleFunc("/evict", s.handleEvict)
	mux.HandleFunc("/disconnect", s.handleDisconnect)
	mux.HandleFunc("/reconnect", s.handleReconnect)
	mux.HandleFunc("/block", s.handleBlock)
	mux.HandleFunc("/unblock", s.handleUnblock)

	// Group chat & on-demand attachments
	mux.HandleFunc("/send", s.handleSend)
	mux.HandleFunc("/messages", s.handleMessages)
	mux.HandleFunc("/message/edit", s.handleMessageEdit)
	mux.HandleFunc("/message/delete", s.handleMessageDelete)
	mux.HandleFunc("/share-file", s.handleShareFile)
	mux.HandleFunc("/offers", s.handleOffers)
	mux.HandleFunc("/download-file", s.handleDownloadFile)
	mux.HandleFunc("/attachments", s.handleAttachments)

	// Isolated 1:1 DMs
	mux.HandleFunc("/invites", s.handleInvites)
	mux.HandleFunc("/dm/invite", s.handleDMInvite)
	mux.HandleFunc("/dm/accept", s.handleDMAccept)
	mux.HandleFunc("/dm/send", s.handleDMSend)
	mux.HandleFunc("/dm/messages", s.handleDMMessages)
	mux.HandleFunc("/dm/close", s.handleDMClose)

	// Secondary WebRTC + SFrame A/V calls (group & DM)
	mux.HandleFunc("/call/join", s.makeCallJoinHandler(false))
	mux.HandleFunc("/call/options", s.handleCallOptions)
	mux.HandleFunc("/call/leave", s.makeCallLeaveHandler(false))
	mux.HandleFunc("/call/send-media", s.makeCallSendMediaHandler(false))
	mux.HandleFunc("/call/frames", s.makeCallFramesHandler(false))
	mux.HandleFunc("/call/stats", s.handleCallStats)
	mux.HandleFunc("/call/participants", s.handleCallParticipants)
	mux.HandleFunc("/dm/call/join", s.makeCallJoinHandler(true))
	mux.HandleFunc("/dm/call/leave", s.makeCallLeaveHandler(true))
	mux.HandleFunc("/dm/call/send-media", s.makeCallSendMediaHandler(true))
	mux.HandleFunc("/dm/call/frames", s.makeCallFramesHandler(true))

	// Claimed accounts, profiles, avatars & pairing
	mux.HandleFunc("/account/claim", s.handleAccountClaim)
	mux.HandleFunc("/account/profile", s.handleAccountProfile)
	mux.HandleFunc("/account/avatar", s.handleAccountAvatar)
	mux.HandleFunc("/account/pair-create", s.handleAccountPairCreate)
	mux.HandleFunc("/account/pair-join", s.handleAccountPairJoin)
	mux.HandleFunc("/account/pair-approve", s.handleAccountPairApprove)
	mux.HandleFunc("/account/status", s.handleAccountStatus)
	mux.HandleFunc("/profiles", s.handleProfiles)

	// Debug log inspection
	mux.HandleFunc("/debug/events", s.handleDebugEvents)
	return mux
}

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	addr, encAddr := s.identityAddrs()
	writeJSON(w, map[string]string{
		"status":      "ok",
		"name":        s.name,
		"mode":        s.mode,
		"address":     addr,
		"enc_address": encAddr,
	})
}

func (s *Server) handleStatus(w http.ResponseWriter, r *http.Request) {
	addr, encAddr := s.identityAddrs()
	inRoom, _ := s.state.InRoom.Get()
	connected, _ := s.state.Connected.Get()
	roomID, _ := s.state.RoomID.Get()
	roomHash, _ := s.state.RoomHash.Get()
	activeEpoch, _ := s.state.ActiveEpoch.Get()
	isEvicted, _ := s.state.IsEvicted.Get()
	isCreator, _ := s.state.IsCreator.Get()
	peerCount, _ := s.state.PeerCount.Get()
	activeSessionID, _ := s.state.ActiveSessionID.Get()
	callJoined, _ := s.state.CallJoined.Get()
	callIsDM, _ := s.state.CallIsDM.Get()
	callScopeID, _ := s.state.CallScopeID.Get()

	var nodePeers []string
	if node := s.mgr.Node(); node != nil {
		nodePeers = node.Peers()
	}

	var callStats cotillartc.CallMediaStats
	var chanCallPeers, dmCallPeers []string
	dmPeer := s.resolveDMPeer("")
	dmRoomID := ""
	if dmPeer != "" {
		dmRoomID = s.mgr.DMRoomID(dmPeer)
	}
	if mediaTr := s.mgr.MediaTransport(); mediaTr != nil {
		callStats = mediaTr.Stats()
		if roomID != "" {
			chanCallPeers = mediaTr.ConnectedPeers(roomID)
		}
		if dmRoomID != "" {
			dmCallPeers = mediaTr.ConnectedPeers(dmRoomID)
		}
	}

	roomPeers := make([]string, 0)
	for _, p := range s.state.PeersSnapshot() {
		roomPeers = append(roomPeers, p.Address)
	}
	msgCount, attCount := s.countMainItems()
	status := map[string]any{
		"name":                s.name,
		"mode":                s.mode,
		"address":             addr,
		"enc_address":         encAddr,
		"in_room":             inRoom,
		"connected":           connected,
		"room_id":             roomID,
		"room_hash":           roomHash,
		"active_epoch":        activeEpoch,
		"is_evicted":          isEvicted,
		"is_creator":          isCreator,
		"peers":               nonNilStrings(nodePeers),
		"room_peers":          roomPeers,
		"direct_peers":        nonNilStrings(s.mgr.DirectPeers()),
		"peer_count":          peerCount,
		"messages_count":      msgCount,
		"attach_count":        attCount,
		"invites_count":       len(s.mgr.ReceivedInvites()),
		"active_session_id":   activeSessionID,
		"dm_room_id":          dmRoomID,
		"dm_peer":             dmPeer,
		"dm_sessions":         s.mgr.DMSessions(),
		"call_joined":         callJoined,
		"call_is_dm":          callIsDM,
		"call_scope_id":       callScopeID,
		"channel_call_peers":  nonNilStrings(chanCallPeers),
		"channel_call_frames": len(s.mgr.CallFrames(roomID)),
		"dm_call_peers":       nonNilStrings(dmCallPeers),
		"dm_call_frames":      len(s.mgr.CallFrames(dmRoomID)),
		"call_stats":          callStats,
	}
	if s.shell != nil {
		status["ui"] = s.shell.UISnapshot()
	}
	writeJSON(w, status)
}

func (s *Server) handleDebugEvents(w http.ResponseWriter, r *http.Request) {
	if s.dbg == nil {
		writeJSON(w, []debuglog.Entry{})
		return
	}
	entries := s.dbg.Filter(
		r.URL.Query().Get("q"),
		r.URL.Query().Get("proto"),
		r.URL.Query().Get("dir"),
	)
	limit := 100
	if raw := r.URL.Query().Get("limit"); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil && n > 0 {
			limit = n
		}
	}
	if len(entries) > limit {
		entries = entries[len(entries)-limit:]
	}
	writeJSON(w, entries)
}

func (s *Server) identityAddrs() (string, string) {
	if id := s.mgr.Identity(); id != nil {
		return id.Address(), id.EncAddress()
	}
	return "", ""
}

func (s *Server) countMainItems() (int, int) {
	msgs, atts := 0, 0
	for _, m := range s.state.MessagesSnapshot("main") {
		switch m.Kind {
		case store.MessageText:
			msgs++
		case store.MessageAttachment:
			if m.Verified {
				atts++
			}
		}
	}
	return msgs, atts
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}

func decodeOptionalJSON(r *http.Request, dst any) error {
	if r.Body == nil {
		return nil
	}
	err := json.NewDecoder(r.Body).Decode(dst)
	if err == io.EOF {
		return nil
	}
	return err
}

func nonNilStrings(in []string) []string {
	if in == nil {
		return []string{}
	}
	return in
}
