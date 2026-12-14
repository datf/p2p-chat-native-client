package control

import (
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"time"

	cot "github.com/datf/cotilla-protocol/pkg/cotilla"
	"github.com/datf/p2p-chat-native-client/internal/store"
	"github.com/datf/p2p-chat-native-client/internal/ui"
)

func (s *Server) handleInvites(w http.ResponseWriter, r *http.Request) {
	invites := s.mgr.ReceivedInvites()
	out := make([]inviteDTO, 0, len(invites))
	for _, rec := range invites {
		if rec.Invite == nil || rec.Payload == nil {
			continue
		}
		out = append(out, inviteDTO{
			InviteID:  rec.Invite.InviteID,
			From:      rec.From,
			RoomID:    rec.Payload.RoomID,
			RoomKey:   rec.Payload.RoomKey,
			Title:     rec.Title,
			Timestamp: rec.Invite.Timestamp,
		})
	}
	writeJSON(w, out)
}

func (s *Server) handleDMInvite(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Target string `json:"target"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	inv, payload, err := s.mgr.StartDMWithDetails(body.Target)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeJSON(w, map[string]any{
		"status":    "invited",
		"invite_id": inv.InviteID,
		"room_id":   payload.RoomID,
		"room_key":  payload.RoomKey,
		"target":    body.Target,
	})
}

func (s *Server) handleDMAccept(w http.ResponseWriter, r *http.Request) {
	var body struct {
		InviteID string `json:"invite_id"`
		Accept   *bool  `json:"accept"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	accept := true
	if body.Accept != nil {
		accept = *body.Accept
	}
	if err := s.mgr.RespondDM(body.InviteID, accept); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	status := "accepted"
	if !accept {
		status = "declined"
	}
	writeJSON(w, map[string]string{"status": status, "invite_id": body.InviteID})
}

func (s *Server) resolveDMPeer(requested string) string {
	if requested != "" {
		return requested
	}
	dms := s.mgr.DMSessions()
	if len(dms) == 1 {
		for peer := range dms {
			return peer
		}
	}
	active, _ := s.state.ActiveSessionID.Get()
	if active != "" && active != "main" {
		return active
	}
	return ""
}

func (s *Server) handleDMSend(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Target string `json:"target"`
		Text   string `json:"text"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	peer := s.resolveDMPeer(body.Target)
	if peer == "" {
		http.Error(w, "no active DM session or target specified", http.StatusBadRequest)
		return
	}
	if err := s.mgr.SendDMMessage(peer, body.Text); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	msgID := s.lastSelfMessageID(peer)
	writeJSON(w, map[string]string{"status": "sent", "target": peer, "msg_id": msgID})
}

func (s *Server) handleDMMessages(w http.ResponseWriter, r *http.Request) {
	peer := s.resolveDMPeer(r.URL.Query().Get("peer"))
	out := make([]messageDTO, 0)
	if peer != "" {
		for _, m := range s.state.MessagesSnapshot(peer) {
			if m.Kind != store.MessageText {
				continue
			}
			out = append(out, messageDTO{
				ID:        m.ID,
				Author:    m.Author,
				Text:      m.Text,
				Timestamp: m.Timestamp.UnixMilli(),
				IsSelf:    m.IsSelf,
				Edited:    m.Edited,
				Deleted:   m.Deleted,
			})
		}
	}
	writeJSON(w, out)
}

func (s *Server) handleDMClose(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Target string `json:"target"`
	}
	_ = decodeOptionalJSON(r, &body)
	peer := s.resolveDMPeer(body.Target)
	if peer != "" {
		s.mgr.CloseDM(peer)
	}
	writeJSON(w, map[string]string{"status": "closed", "target": peer})
}

func (s *Server) resolveCallScope(reqScope, reqPeer string, isDM bool) string {
	if reqScope != "" {
		return reqScope
	}
	if isDM {
		peer := s.resolveDMPeer(reqPeer)
		if peer != "" {
			if dmRoom := s.mgr.DMRoomID(peer); dmRoom != "" {
				return dmRoom
			}
			return peer
		}
		return ""
	}
	return s.mgr.RoomID()
}

func (s *Server) makeCallJoinHandler(defaultDM bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			ScopeID     string `json:"scope_id"`
			Peer        string `json:"peer"`
			IsDM        bool   `json:"is_dm"`
			Audio       bool   `json:"audio"`
			Video       bool   `json:"video"`
			Screen      bool   `json:"screen"`
			ListenOnly  bool   `json:"listen_only"`
			AutoCapture *bool  `json:"auto_capture"`
		}
		if err := decodeOptionalJSON(r, &body); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		isDM := defaultDM || body.IsDM
		scopeOrPeer := s.resolveCallScope(body.ScopeID, body.Peer, isDM)
		if scopeOrPeer == "" {
			http.Error(w, "missing call scope", http.StatusBadRequest)
			return
		}
		opts := cot.CallOptions{
			Audio:      !body.ListenOnly && body.Audio,
			Video:      !body.ListenOnly && body.Video,
			Screen:     !body.ListenOnly && body.Screen,
			ListenOnly: body.ListenOnly,
		}
		autoCapture := true
		if body.AutoCapture != nil {
			autoCapture = *body.AutoCapture
		}
		if err := s.mgr.JoinCallWithOptions(scopeOrPeer, isDM, opts, autoCapture); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		scopeID, _ := s.mgr.ActiveCallScope()
		epoch, _ := s.state.CallEpoch.Get()
		writeJSON(w, map[string]any{
			"status":   "joined",
			"scope_id": scopeID,
			"is_dm":    isDM,
			"epoch":    epoch,
		})
	}
}

func (s *Server) makeCallLeaveHandler(defaultDM bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			ScopeID     string `json:"scope_id"`
			Peer        string `json:"peer"`
			ClearFrames bool   `json:"clear_frames"`
		}
		if err := decodeOptionalJSON(r, &body); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		scopeID := s.resolveCallScope(body.ScopeID, body.Peer, defaultDM)
		if err := s.mgr.LeaveCallScope(scopeID); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		if body.ClearFrames {
			s.mgr.ClearCallFrames(scopeID)
		}
		writeJSON(w, map[string]string{"status": "left", "scope_id": scopeID})
	}
}

func (s *Server) makeCallSendMediaHandler(defaultDM bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			ScopeID string `json:"scope_id"`
			Peer    string `json:"peer"`
			Kind    string `json:"kind"`
			Payload string `json:"payload"`
			Count   int    `json:"count"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		if body.Kind == "" {
			body.Kind = "audio"
		}
		if body.Count <= 0 {
			body.Count = 1
		}
		var data []byte
		if body.Payload != "" {
			var err error
			data, err = base64.StdEncoding.DecodeString(body.Payload)
			if err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
		} else {
			data = make([]byte, 32)
			_, _ = rand.Read(data)
		}
		scopeID := s.resolveCallScope(body.ScopeID, body.Peer, defaultDM)
		for i := 0; i < body.Count; i++ {
			if err := s.mgr.WriteTestFrameForScope(scopeID, body.Kind, data); err != nil {
				http.Error(w, err.Error(), http.StatusInternalServerError)
				return
			}
			if i+1 < body.Count {
				time.Sleep(20 * time.Millisecond)
			}
		}
		writeJSON(w, map[string]any{
			"status":   "sent",
			"scope_id": scopeID,
			"kind":     body.Kind,
			"count":    body.Count,
		})
	}
}

func (s *Server) makeCallFramesHandler(defaultDM bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		scopeID := s.resolveCallScope(r.URL.Query().Get("scope_id"), r.URL.Query().Get("peer"), defaultDM)
		frames := s.mgr.CallFrames(scopeID)
		if frames == nil {
			frames = []store.ReceivedCallFrame{}
		}
		writeJSON(w, frames)
	}
}

func (s *Server) handleCallStats(w http.ResponseWriter, r *http.Request) {
	roomID := s.mgr.RoomID()
	dmPeer := s.resolveDMPeer(r.URL.Query().Get("peer"))
	dmRoomID := ""
	if dmPeer != "" {
		dmRoomID = s.mgr.DMRoomID(dmPeer)
	}
	resp := map[string]any{
		"channel_call_peers": []string{},
		"dm_call_peers":      []string{},
		"active_call_peers":  []any{},
	}
	if mediaTr := s.mgr.MediaTransport(); mediaTr != nil {
		resp["stats"] = mediaTr.Stats()
		if roomID != "" {
			resp["channel_call_peers"] = nonNilStrings(mediaTr.ConnectedPeers(roomID))
		}
		if dmRoomID != "" {
			resp["dm_call_peers"] = nonNilStrings(mediaTr.ConnectedPeers(dmRoomID))
		}
	}
	if node := s.mgr.Node(); node != nil && roomID != "" {
		resp["active_call_peers"] = node.ActiveCallPeers(roomID)
	}
	writeJSON(w, resp)
}

func (s *Server) handleCallParticipants(w http.ResponseWriter, r *http.Request) {
	type participantDTO struct {
		PeerAddr       string   `json:"peer_addr"`
		DisplayName    string   `json:"display_name"`
		HasAudio       bool     `json:"has_audio"`
		HasVideo       bool     `json:"has_video"`
		IsScreen       bool     `json:"is_screen"`
		HasFrame       bool     `json:"has_frame"`
		HasCamFrame    bool     `json:"has_cam_frame"`
		HasScreenFrame bool     `json:"has_screen_frame"`
		AvatarHash     string   `json:"avatar_hash,omitempty"`
		HasAvatar      bool     `json:"has_avatar"`
		TileIDs        []string `json:"tile_ids,omitempty"`
	}
	snap := s.state.CallParticipantsSnapshot()
	views := ui.BuildCallTileViews(snap)
	tilesByPeer := make(map[string][]string)
	for _, tv := range views {
		raw := tv.PeerAddr
		if len(raw) > 4 && raw[:4] == "cam:" {
			raw = raw[4:]
		} else if len(raw) > 7 && raw[:7] == "screen:" {
			raw = raw[7:]
		}
		tilesByPeer[raw] = append(tilesByPeer[raw], tv.PeerAddr)
	}
	out := make([]participantDTO, 0, len(snap))
	for _, p := range snap {
		pr, _ := s.state.PeerProfile(p.PeerAddr, "")
		name := p.DisplayName
		if pr.DisplayName != "" {
			name = pr.DisplayName
		}
		out = append(out, participantDTO{
			PeerAddr:       p.PeerAddr,
			DisplayName:    name,
			HasAudio:       p.HasAudio,
			HasVideo:       p.HasVideo,
			IsScreen:       p.IsScreen,
			HasFrame:       p.Frame != nil || p.CamFrame != nil || p.ScreenFrame != nil,
			HasCamFrame:    p.CamFrame != nil || (!p.IsScreen && p.Frame != nil),
			HasScreenFrame: p.ScreenFrame != nil,
			AvatarHash:     pr.AvatarHash,
			HasAvatar:      pr.AvatarHash != "" && s.hasAvatar(pr.AvatarHash),
			TileIDs:        tilesByPeer[p.PeerAddr],
		})
	}
	writeJSON(w, out)
}
