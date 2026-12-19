package control

import (
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"

	"github.com/datf/p2p-chat-native-client/internal/session"
	"github.com/datf/p2p-chat-native-client/internal/store"
)

func (s *Server) handleReset(w http.ResponseWriter, r *http.Request) {
	var body struct {
		NewIdentity bool `json:"new_identity"`
	}
	_ = decodeOptionalJSON(r, &body)
	if acct := s.mgr.AccountManager(); acct != nil {
		acct.ClearPendingPairing()
		if acct.ActiveAccountID() != "" {
			_ = acct.SwitchAccount("")
		}
	}
	if err := s.mgr.Reset(body.NewIdentity); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	s.state.SetRecentRooms(nil)
	id := s.mgr.Identity()
	addr := ""
	if id != nil {
		addr = id.Address()
	}
	writeJSON(w, map[string]any{"status": "reset", "address": addr})
}

func (s *Server) handleRoomCreate(w http.ResponseWriter, r *http.Request) {
	if err := s.mgr.CreateRoom(); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	roomID, _ := s.state.RoomID.Get()
	roomHash, _ := s.state.RoomHash.Get()
	epoch, _ := s.state.ActiveEpoch.Get()
	writeJSON(w, map[string]any{
		"status":      "created",
		"room_id":     roomID,
		"room_hash":   roomHash,
		"invite_link": roomHash,
		"epoch":       epoch,
	})
}

func (s *Server) handleRoomJoin(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Link    string `json:"link"`
		RoomID  string `json:"room_id"`
		RoomKey string `json:"room_key"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	link := body.Link
	if link == "" && body.RoomID != "" && body.RoomKey != "" {
		link = session.BuildInviteHash(body.RoomID, body.RoomKey, nil)
	}
	if link == "" {
		http.Error(w, "link or room_id+room_key required", http.StatusBadRequest)
		return
	}
	if err := s.mgr.JoinRoomFromLink(link); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	roomID, _ := s.state.RoomID.Get()
	roomHash, _ := s.state.RoomHash.Get()
	writeJSON(w, map[string]any{
		"status":    "joined",
		"room_id":   roomID,
		"room_hash": roomHash,
	})
}

func (s *Server) handleRoomLeave(w http.ResponseWriter, r *http.Request) {
	if err := s.mgr.LeaveRoom(); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeJSON(w, map[string]string{"status": "left"})
}

func (s *Server) handleRoomRecent(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, s.state.RecentRoomsSnapshot())
}

func (s *Server) handleRoomJoinRecent(w http.ResponseWriter, r *http.Request) {
	var body struct {
		RoomID string `json:"room_id"`
	}
	_ = decodeOptionalJSON(r, &body)
	recents := s.state.RecentRoomsSnapshot()
	if len(recents) == 0 {
		http.Error(w, "no recent rooms available", http.StatusNotFound)
		return
	}
	chosen := recents[0]
	if body.RoomID != "" {
		found := false
		for _, rr := range recents {
			if rr.RoomID == body.RoomID {
				chosen = rr
				found = true
				break
			}
		}
		if !found {
			http.Error(w, "recent room not found", http.StatusNotFound)
			return
		}
	}
	if err := s.mgr.JoinRecentRoom(chosen); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	roomID, _ := s.state.RoomID.Get()
	roomHash, _ := s.state.RoomHash.Get()
	writeJSON(w, map[string]any{
		"status":    "joined_recent",
		"room_id":   roomID,
		"room_hash": roomHash,
	})
}

func (s *Server) handleInviteLink(w http.ResponseWriter, r *http.Request) {
	link, err := s.mgr.GetInviteLink()
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	writeJSON(w, map[string]string{"invite_link": link})
}

func (s *Server) handleRotateKey(w http.ResponseWriter, r *http.Request) {
	if err := s.mgr.RotateKey(); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	epoch, _ := s.state.ActiveEpoch.Get()
	writeJSON(w, map[string]any{"status": "rotated", "epoch": epoch})
}

func (s *Server) handleEvict(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Peer   string `json:"peer"`
		Reason string `json:"reason"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if err := s.mgr.EvictPeer(body.Peer, body.Reason); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	epoch, _ := s.state.ActiveEpoch.Get()
	writeJSON(w, map[string]any{"status": "evicted", "peer": body.Peer, "epoch": epoch})
}

func (s *Server) handleDisconnect(w http.ResponseWriter, r *http.Request) {
	s.mgr.Disconnect()
	writeJSON(w, map[string]string{"status": "disconnected"})
}

func (s *Server) handleReconnect(w http.ResponseWriter, r *http.Request) {
	if err := s.mgr.Reconnect(); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeJSON(w, map[string]string{"status": "reconnected"})
}

func (s *Server) handleBlock(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Peer string `json:"peer"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	s.mgr.BlockPeer(body.Peer)
	writeJSON(w, map[string]string{"status": "blocked", "peer": body.Peer})
}

func (s *Server) handleUnblock(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Peer string `json:"peer"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	s.mgr.UnblockPeer(body.Peer)
	writeJSON(w, map[string]string{"status": "unblocked", "peer": body.Peer})
}

func (s *Server) handleSend(w http.ResponseWriter, r *http.Request) {
	var body struct {
		ScopeID string `json:"scope_id"`
		Text    string `json:"text"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	scope := body.ScopeID
	if scope == "" {
		scope = "main"
	}
	if err := s.mgr.SendMessage(scope, body.Text); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	msgID := s.lastSelfMessageID(scope)
	writeJSON(w, map[string]string{"status": "sent", "scope_id": scope, "msg_id": msgID})
}

func (s *Server) lastSelfMessageID(scopeID string) string {
	msgs := s.state.MessagesSnapshot(scopeID)
	for i := len(msgs) - 1; i >= 0; i-- {
		if msgs[i].IsSelf && msgs[i].Kind == store.MessageText && msgs[i].ID != "" {
			return msgs[i].ID
		}
	}
	return ""
}

func (s *Server) handleMessages(w http.ResponseWriter, r *http.Request) {
	includeSystem := r.URL.Query().Get("include_system") == "true"
	out := make([]messageDTO, 0)
	for _, m := range s.state.MessagesSnapshot("main") {
		if m.Kind == store.MessageAttachment {
			continue
		}
		if m.Kind == store.MessageSystem && !includeSystem {
			continue
		}
		masterPub := m.AuthorMasterPub
		if m.IsSelf && masterPub == "" {
			if acct := s.mgr.AccountManager(); acct != nil {
				masterPub = acct.ActiveAccountID()
			}
		}
		pr, _ := s.state.PeerProfile(m.Author, masterPub)
		authorName := s.state.ResolveDisplayName(m.Author, masterPub)
		out = append(out, messageDTO{
			ID:               m.ID,
			Author:           m.Author,
			AuthorName:       authorName,
			AuthorMasterPub:  pr.MasterPub,
			AuthorAvatarHash: pr.AvatarHash,
			AuthorHasAvatar:  pr.AvatarHash != "" && s.hasAvatar(pr.AvatarHash),
			Text:             m.Text,
			Timestamp:        m.Timestamp.UnixMilli(),
			IsSelf:           m.IsSelf,
			Edited:           m.Edited,
			Deleted:          m.Deleted,
		})
	}
	writeJSON(w, out)
}

func (s *Server) handleMessageEdit(w http.ResponseWriter, r *http.Request) {
	var body struct {
		ScopeID string `json:"scope_id"`
		MsgID   string `json:"msg_id"`
		Text    string `json:"text"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	scope := body.ScopeID
	if scope == "" {
		scope = "main"
	}
	if err := s.mgr.EditMessage(scope, body.MsgID, body.Text); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeJSON(w, map[string]string{"status": "edited", "scope_id": scope, "msg_id": body.MsgID})
}

func (s *Server) handleMessageDelete(w http.ResponseWriter, r *http.Request) {
	var body struct {
		ScopeID string `json:"scope_id"`
		MsgID   string `json:"msg_id"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	scope := body.ScopeID
	if scope == "" {
		scope = "main"
	}
	if err := s.mgr.DeleteMessage(scope, body.MsgID); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeJSON(w, map[string]string{"status": "deleted", "scope_id": scope, "msg_id": body.MsgID})
}

func (s *Server) handleShareFile(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Name      string `json:"name"`
		MIME      string `json:"mime"`
		SizeBytes int    `json:"size_bytes"`
		DataB64   string `json:"data_b64"`
		SeedByte  *int   `json:"seed_byte"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	const maxSize = 128 * 1024 * 1024
	data, err := buildAttachmentPayload(body.DataB64, body.SizeBytes, body.SeedByte, maxSize)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if body.Name == "" {
		body.Name = "fyne-payload.bin"
	}
	if body.MIME == "" {
		body.MIME = "application/octet-stream"
	}
	meta, err := s.mgr.ShareAttachment(body.Name, body.MIME, data)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeJSON(w, meta)
}

func buildAttachmentPayload(dataB64 string, sizeBytes int, seedByte *int, maxSize int) ([]byte, error) {
	if dataB64 != "" {
		return base64.StdEncoding.DecodeString(dataB64)
	}
	if sizeBytes <= 0 {
		sizeBytes = 128 * 1024
	}
	if sizeBytes > maxSize {
		return nil, io.ErrShortBuffer
	}
	data := make([]byte, sizeBytes)
	if seedByte != nil {
		seed := byte(*seedByte)
		for i := range data {
			data[i] = byte(int(seed) + i*31 + (i >> 8))
		}
		return data, nil
	}
	_, err := io.ReadFull(rand.Reader, data)
	return data, err
}

func (s *Server) handleOffers(w http.ResponseWriter, r *http.Request) {
	out := make([]attachmentDTO, 0)
	for _, m := range s.state.MessagesSnapshot("main") {
		if m.Kind != store.MessageAttachment {
			continue
		}
		out = append(out, attachmentDTO{
			FileID:        m.FileID,
			Name:          m.FileName,
			Hash:          m.FileHash,
			Size:          m.FileSize,
			IsOffer:       m.IsOffer,
			IsDownloading: m.IsDownloading,
			Verified:      m.Verified,
		})
	}
	writeJSON(w, out)
}

func (s *Server) handleDownloadFile(w http.ResponseWriter, r *http.Request) {
	var body struct {
		FileID string `json:"file_id"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if err := s.mgr.DownloadAttachment(body.FileID); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeJSON(w, map[string]string{"status": "downloading", "file_id": body.FileID})
}

func (s *Server) handleAttachments(w http.ResponseWriter, r *http.Request) {
	out := make([]attachmentDTO, 0)
	for _, m := range s.state.MessagesSnapshot("main") {
		if m.Kind != store.MessageAttachment || !m.Verified {
			continue
		}
		out = append(out, attachmentDTO{
			FileID:        m.FileID,
			Name:          m.FileName,
			Hash:          m.FileHash,
			Size:          m.FileSize,
			IsOffer:       m.IsOffer,
			IsDownloading: m.IsDownloading,
			Verified:      m.Verified,
		})
	}
	writeJSON(w, out)
}
