package session

import (
	"encoding/json"
	"errors"
	"fmt"
	"time"

	cot "github.com/datf/cotilla-protocol/pkg/cotilla"
	"github.com/datf/p2p-chat-native-client/internal/debuglog"
	"github.com/datf/p2p-chat-native-client/internal/store"
)

// StartDM initiates a Noise_IK encrypted 1:1 Direct Message invite to peerAddr.
func (m *Manager) StartDM(peerAddr string) error {
	_, _, err := m.StartDMWithDetails(peerAddr)
	return err
}

// StartDMWithDetails initiates a 1:1 DM invite and returns the wire invite and decrypted payload.
func (m *Manager) StartDMWithDetails(peerAddr string) (*cot.DirectInvite, *cot.InvitePayload, error) {
	m.mu.RLock()
	node := m.node
	roomID := m.roomID
	m.mu.RUnlock()
	if node == nil {
		return nil, nil, errors.New("not connected to a room")
	}
	targetTransport := peerAddr
	peerMasterPub := ""
	for _, p := range m.state.PeersSnapshot() {
		if p.Address == peerAddr || p.TransportPub == peerAddr || (p.MasterPub != "" && p.MasterPub == peerAddr) {
			if p.TransportPub != "" {
				targetTransport = p.TransportPub
			}
			if p.MasterPub != "" {
				peerMasterPub = p.MasterPub
			}
			break
		}
	}
	if rt, ok := any(node).(interface{ ResolvePeerTransport(string, string) string }); ok {
		if resolved := rt.ResolvePeerTransport(roomID, targetTransport); resolved != "" {
			targetTransport = resolved
		}
	}
	inv, payload, err := node.SendDirectInvite(targetTransport, "dm", "Direct Message")
	if err != nil {
		return nil, nil, err
	}
	if err := m.registerDMWithMaster(targetTransport, peerMasterPub, payload.RoomID, payload.RoomKey); err != nil {
		return nil, nil, err
	}
	if as := node.AccountSync(); as != nil {
		_ = as.BroadcastDMUpsert(cot.SavedDMRecord{
			ScopeID:       payload.RoomID,
			RoomKey:       payload.RoomKey,
			PeerAddr:      targetTransport,
			PeerMasterPub: peerMasterPub,
			Title:         m.state.ResolveDisplayName(targetTransport, peerMasterPub),
			JoinedAt:      time.Now().UnixMilli(),
		})
	}
	m.state.SelectSession(targetTransport)
	m.state.PushToast("DM invitation sent to "+m.state.ResolveDisplayName(targetTransport, peerMasterPub), false)
	return inv, payload, nil
}

// RespondDM accepts or declines a pending 1:1 DM invite by inviteID.
func (m *Manager) RespondDM(inviteID string, accept bool) error {
	m.mu.Lock()
	entry, ok := m.pendingInvites[inviteID]
	delete(m.pendingInvites, inviteID)
	node := m.node
	m.mu.Unlock()

	if pending := m.state.PendingDMInviteSnapshot(); pending != nil && pending.Invite != nil && pending.Invite.InviteID == inviteID {
		m.state.SetPendingDMInvite(nil)
	}

	if !ok || entry.Invite == nil || node == nil {
		return errors.New("pending DM invite not found")
	}
	if err := node.RespondDirectInvite(entry.Invite, accept); err != nil {
		return err
	}
	if accept && entry.Payload != nil {
		peerMasterPub := extractInviteSenderMaster(entry.Payload)
		if err := m.registerDMWithMaster(entry.Invite.FromSignPub, peerMasterPub, entry.Payload.RoomID, entry.Payload.RoomKey); err != nil {
			return err
		}
		if as := node.AccountSync(); as != nil {
			_ = as.BroadcastDMUpsert(cot.SavedDMRecord{
				ScopeID:       entry.Payload.RoomID,
				RoomKey:       entry.Payload.RoomKey,
				PeerAddr:      entry.Invite.FromSignPub,
				PeerMasterPub: peerMasterPub,
				Title:         m.state.ResolveDisplayName(entry.Invite.FromSignPub, peerMasterPub),
				JoinedAt:      time.Now().UnixMilli(),
			})
		}
		m.state.SelectSession(entry.Invite.FromSignPub)
	}
	return nil
}

// ReceivedInvites returns all direct DM invites received during the current room session.
func (m *Manager) ReceivedInvites() []store.PendingDMInvite {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]store.PendingDMInvite, len(m.receivedInvites))
	copy(out, m.receivedInvites)
	return out
}

// DMRoomID returns the isolated DM room ID for peerAddr, or empty string if none.
func (m *Manager) DMRoomID(peerAddr string) string {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.dmByPeer[peerAddr].RoomID
}

// DMSessions returns a map of peerAddr -> dmRoomID for all active 1:1 DM sessions.
func (m *Manager) DMSessions() map[string]string {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make(map[string]string, len(m.dmByPeer))
	for peer, entry := range m.dmByPeer {
		out[peer] = entry.RoomID
	}
	return out
}

type dmChatPayload struct {
	Type        string `json:"type"`
	Text        string `json:"text,omitempty"`
	TargetMsgID string `json:"target_msg_id,omitempty"`
}

type dmMessageSender interface {
	SendDMMessage(peer, roomID, text string) (*cot.Envelope, error)
}

type dmMessageEditor interface {
	EditDMMessage(peer, roomID, targetMsgID, newText string) (*cot.Envelope, error)
}

type dmMessageDeleter interface {
	DeleteDMMessage(peer, roomID, targetMsgID string) (*cot.Envelope, error)
}

// SendDMMessage encrypts and sends a 1:1 DM envelope over the isolated DM scope.
func (m *Manager) SendDMMessage(peerAddr, text string) error {
	m.mu.RLock()
	node := m.node
	id := m.id
	entry, ok := m.dmByPeer[peerAddr]
	m.mu.RUnlock()
	if node == nil || id == nil {
		return errors.New("not connected to a room")
	}
	if !ok {
		return fmt.Errorf("no active DM session with %s", store.ShortAddr(peerAddr))
	}
	var env *cot.Envelope
	if sender, has := any(node).(dmMessageSender); has {
		var err error
		env, err = sender.SendDMMessage(peerAddr, entry.RoomID, text)
		if err != nil {
			return err
		}
	} else {
		plain, err := json.Marshal(dmChatPayload{Type: "chat", Text: text})
		if err != nil {
			return err
		}
		env, err = cot.NewEnvelope(id, entry.RoomID, entry.RoomKey, plain)
		if err != nil {
			return err
		}
		raw, err := json.Marshal(env)
		if err != nil {
			return err
		}
		if err := node.SendViaRelay(peerAddr, "dm", raw); err != nil {
			return err
		}
	}
	m.recordDMMessageAuthor(peerAddr, env.ID(), id.Address())
	m.state.AppendMessage(store.MessageItem{
		ID:          env.ID(),
		ScopeID:     peerAddr,
		Kind:        store.MessageText,
		Author:      id.Address(),
		ShortAuthor: store.ShortAddr(id.Address()),
		Text:        text,
		Timestamp:   time.UnixMilli(env.Timestamp),
		IsSelf:      true,
	})
	return nil
}

// EditDMMessage sends a signed edit mutation for a 1:1 DM message.
func (m *Manager) EditDMMessage(peerAddr, msgID, newText string) error {
	m.mu.RLock()
	node := m.node
	id := m.id
	entry, ok := m.dmByPeer[peerAddr]
	m.mu.RUnlock()
	if node == nil || id == nil {
		return errors.New("not connected to a room")
	}
	if !ok {
		return fmt.Errorf("no active DM session with %s", store.ShortAddr(peerAddr))
	}
	var env *cot.Envelope
	if editor, has := any(node).(dmMessageEditor); has {
		var err error
		env, err = editor.EditDMMessage(peerAddr, entry.RoomID, msgID, newText)
		if err != nil {
			return err
		}
	} else {
		plain, err := json.Marshal(dmChatPayload{Type: "edit", TargetMsgID: msgID, Text: newText})
		if err != nil {
			return err
		}
		env, err = cot.NewEnvelope(id, entry.RoomID, entry.RoomKey, plain)
		if err != nil {
			return err
		}
		raw, err := json.Marshal(env)
		if err != nil {
			return err
		}
		if err := node.SendViaRelay(peerAddr, "dm", raw); err != nil {
			return err
		}
	}
	m.state.EditMessage(peerAddr, msgID, newText, time.UnixMilli(env.Timestamp))
	return nil
}

// DeleteDMMessage sends a signed delete tombstone for a 1:1 DM message.
func (m *Manager) DeleteDMMessage(peerAddr, msgID string) error {
	m.mu.RLock()
	node := m.node
	id := m.id
	entry, ok := m.dmByPeer[peerAddr]
	m.mu.RUnlock()
	if node == nil || id == nil {
		return errors.New("not connected to a room")
	}
	if !ok {
		return fmt.Errorf("no active DM session with %s", store.ShortAddr(peerAddr))
	}
	if deleter, has := any(node).(dmMessageDeleter); has {
		if _, err := deleter.DeleteDMMessage(peerAddr, entry.RoomID, msgID); err != nil {
			return err
		}
	} else {
		plain, err := json.Marshal(dmChatPayload{Type: "delete", TargetMsgID: msgID})
		if err != nil {
			return err
		}
		env, err := cot.NewEnvelope(id, entry.RoomID, entry.RoomKey, plain)
		if err != nil {
			return err
		}
		raw, err := json.Marshal(env)
		if err != nil {
			return err
		}
		if err := node.SendViaRelay(peerAddr, "dm", raw); err != nil {
			return err
		}
	}
	m.markDMMessageDeleted(peerAddr, msgID)
	m.state.DeleteMessage(peerAddr, msgID)
	return nil
}

func (m *Manager) recordDMMessageAuthor(peerAddr, msgID, author string) {
	if peerAddr == "" || msgID == "" {
		return
	}
	m.mu.Lock()
	if entry, ok := m.dmByPeer[peerAddr]; ok {
		if entry.Msgs == nil {
			entry.Msgs = make(map[string]dmMsgRecord)
		}
		entry.Msgs[msgID] = dmMsgRecord{Author: author}
		m.dmByPeer[peerAddr] = entry
	}
	m.mu.Unlock()
}

func (m *Manager) markDMMessageDeleted(peerAddr, msgID string) {
	m.mu.Lock()
	if entry, ok := m.dmByPeer[peerAddr]; ok && entry.Msgs != nil {
		if rec, exists := entry.Msgs[msgID]; exists {
			rec.Deleted = true
			entry.Msgs[msgID] = rec
			m.dmByPeer[peerAddr] = entry
		}
	}
	m.mu.Unlock()
}

// CloseDM closes an isolated 1:1 DM tab and unregisters its DM call scope.
func (m *Manager) CloseDM(peerAddr string) {
	m.mu.Lock()
	entry, ok := m.dmByPeer[peerAddr]
	if ok {
		delete(m.dmByPeer, peerAddr)
		delete(m.dmPeerByRoom, entry.RoomID)
	}
	node := m.node
	m.mu.Unlock()

	if ok && node != nil {
		node.UnregisterDMScope(entry.RoomID)
		if as := node.AccountSync(); as != nil {
			_ = as.BroadcastDMRemove(entry.RoomID)
		}
	}
	m.state.CloseDMSession(peerAddr)
}

// LoadStoredAccount loads acct into the active cot.Node (if present), sets the local display name,
// and hydrates all non-tombstoned SavedDMs into the session manager and AppState.
func (m *Manager) LoadStoredAccount(acct *cot.StoredAccount) {
	if acct == nil {
		return
	}
	if acct.Profile != nil && acct.Profile.DisplayName != "" {
		m.state.SetSelfProfile(acct.Profile.DisplayName, "")
	}
	if node := m.Node(); node != nil {
		_ = node.LoadAccount(acct)
	}
	m.hydrateSavedDMs(acct)
}

func (m *Manager) hydrateSavedDMs(acct *cot.StoredAccount) {
	if acct == nil || len(acct.SavedDMs) == 0 {
		return
	}
	for scopeID, rec := range acct.SavedDMs {
		if rec.RemovedAt != 0 || rec.RoomKey == "" {
			continue
		}
		rid := rec.ScopeID
		if rid == "" {
			rid = scopeID
		}
		if rid == "" {
			continue
		}
		peerAddr := rec.PeerAddr
		if peerAddr == "" {
			peerAddr = rec.PeerMasterPub
		}
		if peerAddr == "" {
			continue
		}
		if rec.Title != "" {
			m.state.SetPeerProfile(store.UserProfileInfo{
				SessionPub:  peerAddr,
				MasterPub:   rec.PeerMasterPub,
				DisplayName: rec.Title,
			}, peerAddr)
		}
		_ = m.registerDMWithMaster(peerAddr, rec.PeerMasterPub, rid, rec.RoomKey)
	}
}

func extractInviteSenderMaster(payload *cot.InvitePayload) string {
	if payload == nil {
		return ""
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return ""
	}
	var meta struct {
		SenderMasterPub string `json:"sender_master_pub"`
	}
	_ = json.Unmarshal(raw, &meta)
	return meta.SenderMasterPub
}

func (m *Manager) registerDM(peerAddr, roomID, roomKeyStr string) error {
	return m.registerDMWithMaster(peerAddr, "", roomID, roomKeyStr)
}

func (m *Manager) registerDMWithMaster(peerAddr, peerMasterPub, roomID, roomKeyStr string) error {
	rk, err := cot.ParseRoomKey(roomKeyStr)
	if err != nil {
		return err
	}
	m.mu.Lock()
	m.dmByPeer[peerAddr] = dmEntry{
		PeerAddr: peerAddr,
		RoomID:   roomID,
		RoomKey:  rk,
		Msgs:     make(map[string]dmMsgRecord),
	}
	m.dmPeerByRoom[roomID] = peerAddr
	node := m.node
	m.mu.Unlock()

	if node != nil {
		if peerMasterPub != "" {
			if rm, ok := any(node).(interface {
				RegisterDMScopeWithMaster(string, string, string, cot.RoomKey) error
			}); ok {
				if err := rm.RegisterDMScopeWithMaster(roomID, peerAddr, peerMasterPub, rk); err != nil {
					return err
				}
			} else if err := node.RegisterDMScope(roomID, peerAddr, rk); err != nil {
				return err
			}
		} else if err := node.RegisterDMScope(roomID, peerAddr, rk); err != nil {
			return err
		}
	}
	m.state.EnsureDMSession(peerAddr, roomID, roomKeyStr)
	if peerMasterPub != "" {
		m.state.SetPeerProfile(store.UserProfileInfo{
			SessionPub: peerAddr,
			MasterPub:  peerMasterPub,
		}, peerAddr)
	}
	return nil
}

func (m *Manager) handleDirectInvite(inv *cot.DirectInvite, payload *cot.InvitePayload) {
	if inv == nil || payload == nil {
		return
	}
	rec := store.PendingDMInvite{
		From:    inv.FromSignPub,
		Title:   payload.Title,
		Invite:  inv,
		Payload: payload,
	}
	m.mu.Lock()
	m.pendingInvites[inv.InviteID] = pendingInviteEntry{Invite: inv, Payload: payload}
	m.receivedInvites = append(m.receivedInvites, rec)
	m.mu.Unlock()

	m.state.SetPendingDMInvite(&rec)
}

func (m *Manager) handleInviteResponse(res *cot.InviteResponse) {
	if res == nil {
		return
	}
	if res.Accepted {
		name := m.state.ResolveDisplayName(res.FromSignPub, "")
		m.state.AppendSystemMessage(res.FromSignPub, name+" accepted your DM invitation.")
		m.state.PushToast(name+" accepted DM", false)
	} else {
		name := m.state.ResolveDisplayName(res.FromSignPub, "")
		m.state.AppendSystemMessage(res.FromSignPub, name+" declined your DM invitation.")
		m.state.PushToast(name+" declined DM", true)
	}
}

func (m *Manager) handleRelayPayload(from, relayType string, payload []byte) {
	if relayType != "dm" && relayType != "" {
		return
	}
	m.mu.RLock()
	entry, ok := m.dmByPeer[from]
	replayWin := m.cfg.ReplayWindow
	m.mu.RUnlock()
	if !ok {
		return
	}

	env, ok := decodeDMEnvelope(payload, entry.RoomKey)
	if !ok || env == nil {
		return
	}
	if err := env.Verify(entry.RoomID, replayWin); err != nil {
		m.dbg.Log(debuglog.ProtoSystem, debuglog.DirIn, from, "self", "dm", fmt.Sprintf("DM verify failed: %v", err), "")
		return
	}
	if env.AuthorPubKey != from {
		m.dbg.Log(debuglog.ProtoSystem, debuglog.DirIn, from, "self", "dm", "DM author mismatch", "")
		return
	}
	plain, err := env.Decrypt(entry.RoomKey)
	if err != nil {
		m.dbg.Log(debuglog.ProtoSystem, debuglog.DirIn, from, "self", "dm", fmt.Sprintf("DM decrypt failed: %v", err), "")
		return
	}
	var chat dmChatPayload
	text := string(plain)
	kind := "chat"
	if err := json.Unmarshal(plain, &chat); err == nil {
		if chat.Type != "" {
			kind = chat.Type
		}
		if chat.Text != "" || kind == "edit" || kind == "delete" {
			text = chat.Text
		}
	}
	switch kind {
	case "edit":
		if chat.TargetMsgID == "" || !m.verifyDMAuthor(from, chat.TargetMsgID, env.AuthorPubKey, false) {
			return
		}
		m.state.EditMessage(from, chat.TargetMsgID, text, time.UnixMilli(env.Timestamp))
	case "delete":
		if chat.TargetMsgID == "" || !m.verifyDMAuthor(from, chat.TargetMsgID, env.AuthorPubKey, true) {
			return
		}
		m.state.DeleteMessage(from, chat.TargetMsgID)
	default:
		m.recordDMMessageAuthor(from, env.ID(), env.AuthorPubKey)
		m.state.AppendMessage(store.MessageItem{
			ID:          env.ID(),
			ScopeID:     from,
			Kind:        store.MessageText,
			Author:      env.AuthorPubKey,
			ShortAuthor: store.ShortAddr(env.AuthorPubKey),
			Text:        text,
			Timestamp:   time.UnixMilli(env.Timestamp),
			IsSelf:      false,
		})
	}
}

func (m *Manager) verifyDMAuthor(peerAddr, msgID, author string, markDeleted bool) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	entry, ok := m.dmByPeer[peerAddr]
	if !ok || entry.Msgs == nil {
		return false
	}
	rec, exists := entry.Msgs[msgID]
	if !exists || rec.Author != author {
		return false
	}
	if !markDeleted && rec.Deleted {
		return false
	}
	if markDeleted {
		rec.Deleted = true
		entry.Msgs[msgID] = rec
		m.dmByPeer[peerAddr] = entry
	}
	return true
}

// decodeDMEnvelope supports both raw cotilla.Envelope payloads (Svelte/WASM parity)
// and routed cotilla.Packet (PortChat) payloads (testbench/client parity).
func decodeDMEnvelope(payload []byte, roomKey cot.RoomKey) (*cot.Envelope, bool) {
	var env cot.Envelope
	if err := json.Unmarshal(payload, &env); err == nil && env.RoomID != "" && env.Ciphertext != "" {
		return &env, true
	}
	pkt, err := cot.UnmarshalPacket(payload)
	if err != nil || pkt == nil {
		return nil, false
	}
	sd, err := cot.OpenGroupPacket(roomKey, pkt)
	if err != nil || sd == nil || sd.Port != cot.PortChat {
		return nil, false
	}
	if err := json.Unmarshal(sd.Body, &env); err != nil || env.RoomID == "" {
		return nil, false
	}
	return &env, true
}
