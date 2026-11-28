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
	m.mu.RLock()
	node := m.node
	m.mu.RUnlock()
	if node == nil {
		return errors.New("not connected to a room")
	}
	_, payload, err := node.SendDirectInvite(peerAddr, "dm", "Direct Message")
	if err != nil {
		return err
	}
	if err := m.registerDM(peerAddr, payload.RoomID, payload.RoomKey); err != nil {
		return err
	}
	m.state.SelectSession(peerAddr)
	m.state.PushToast("DM invitation sent to "+store.ShortAddr(peerAddr), false)
	return nil
}

// RespondDM accepts or declines a pending 1:1 DM invite by inviteID.
func (m *Manager) RespondDM(inviteID string, accept bool) error {
	m.mu.Lock()
	inv := m.pendingInvites[inviteID]
	delete(m.pendingInvites, inviteID)
	node := m.node
	m.mu.Unlock()

	pending := m.state.PendingDMInviteSnapshot()
	m.state.SetPendingDMInvite(nil)

	if inv == nil || node == nil {
		return errors.New("pending DM invite not found")
	}
	if err := node.RespondDirectInvite(inv, accept); err != nil {
		return err
	}
	if accept && pending != nil && pending.Payload != nil {
		if err := m.registerDM(inv.FromSignPub, pending.Payload.RoomID, pending.Payload.RoomKey); err != nil {
			return err
		}
		m.state.SelectSession(inv.FromSignPub)
	}
	return nil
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
	plain, err := json.Marshal(cot.ChatPayload{Type: "chat", Text: text})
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
	}
	m.state.CloseDMSession(peerAddr)
}

func (m *Manager) registerDM(peerAddr, roomID, roomKeyStr string) error {
	rk, err := cot.ParseRoomKey(roomKeyStr)
	if err != nil {
		return err
	}
	m.mu.Lock()
	m.dmByPeer[peerAddr] = dmEntry{PeerAddr: peerAddr, RoomID: roomID, RoomKey: rk}
	m.dmPeerByRoom[roomID] = peerAddr
	node := m.node
	m.mu.Unlock()

	if node != nil {
		if err := node.RegisterDMScope(roomID, peerAddr, rk); err != nil {
			return err
		}
	}
	m.state.EnsureDMSession(peerAddr, roomID, roomKeyStr)
	return nil
}

func (m *Manager) handleDirectInvite(inv *cot.DirectInvite, payload *cot.InvitePayload) {
	if inv == nil || payload == nil {
		return
	}
	m.mu.Lock()
	m.pendingInvites[inv.InviteID] = inv
	m.mu.Unlock()

	m.state.SetPendingDMInvite(&store.PendingDMInvite{
		From:    inv.FromSignPub,
		Title:   payload.Title,
		Invite:  inv,
		Payload: payload,
	})
}

func (m *Manager) handleInviteResponse(res *cot.InviteResponse) {
	if res == nil {
		return
	}
	if res.Accepted {
		m.state.AppendSystemMessage(res.FromSignPub, store.ShortAddr(res.FromSignPub)+" accepted your DM invitation.")
		m.state.PushToast(store.ShortAddr(res.FromSignPub)+" accepted DM", false)
	} else {
		m.state.AppendSystemMessage(res.FromSignPub, store.ShortAddr(res.FromSignPub)+" declined your DM invitation.")
		m.state.PushToast(store.ShortAddr(res.FromSignPub)+" declined DM", true)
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
	plain, err := env.Decrypt(entry.RoomKey)
	if err != nil {
		m.dbg.Log(debuglog.ProtoSystem, debuglog.DirIn, from, "self", "dm", fmt.Sprintf("DM decrypt failed: %v", err), "")
		return
	}
	var chat cot.ChatPayload
	text := string(plain)
	if err := json.Unmarshal(plain, &chat); err == nil && chat.Text != "" {
		text = chat.Text
	}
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
