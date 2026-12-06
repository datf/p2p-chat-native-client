package session

import (
	"errors"
	"fmt"
	"strings"
	"time"

	cot "github.com/datf/cotilla-protocol/pkg/cotilla"
	"github.com/datf/p2p-chat-native-client/internal/store"
)

// CreateRoom generates a new burner room ID and RoomKey, establishes MLS Epoch 1,
// and connects to the signaling gateway.
func (m *Manager) CreateRoom() error {
	if err := m.ensureIdentity(); err != nil {
		return err
	}
	roomKey, err := cot.GenerateRoomKey()
	if err != nil {
		return err
	}
	roomID := "room-" + cot.RandomID()[:16]
	return m.initNode(roomID, roomKey, nil, true)
}

// JoinRoomFromLink parses a Cotilla invite URL/hash and joins the room.
func (m *Manager) JoinRoomFromLink(raw string) error {
	if err := m.ensureIdentity(); err != nil {
		return err
	}
	roomID, roomKeyStr, inv, err := ParseInviteLink(raw)
	if err != nil {
		return err
	}
	roomKey, err := cot.ParseRoomKey(roomKeyStr)
	if err != nil {
		return err
	}
	return m.initNode(roomID, roomKey, inv, false)
}

// LeaveRoom broadcasts a signed LeaveFrame, tears down overlay and call connections,
// and resets store state back to the Welcome screen.
func (m *Manager) LeaveRoom() error {
	m.teardownRoomLocked()
	m.med.ClearPeerGains()
	m.state.ResetForLeave()
	return nil
}

// GetInviteLink generates a fresh signed ChannelInvite hash for sharing with new peers.
func (m *Manager) GetInviteLink() (string, error) {
	m.mu.RLock()
	node := m.node
	roomID := m.roomID
	roomKey := m.roomKey
	ttl := m.cfg.InviteTTL
	m.mu.RUnlock()
	if node == nil || roomID == "" {
		return "", errors.New("not in an active room")
	}
	inv, err := node.CreateChannelInvite(ttl)
	if err != nil {
		return BuildInviteHash(roomID, roomKey.String(), node.ChannelInvite()), nil
	}
	hash := BuildInviteHash(roomID, roomKey.String(), inv)
	_ = m.state.RoomHash.Set(hash)
	return hash, nil
}

// SendMessage sends an encrypted chat message to either the group room ("main") or a 1:1 DM peer.
func (m *Manager) SendMessage(scopeID, text string) error {
	text = strings.TrimSpace(text)
	if text == "" {
		return nil
	}
	if scopeID != "" && scopeID != "main" {
		return m.SendDMMessage(scopeID, text)
	}
	m.mu.RLock()
	node := m.node
	id := m.id
	m.mu.RUnlock()
	if node == nil || id == nil {
		return errors.New("not connected to a room")
	}
	env, err := node.SendMessage(text)
	if err != nil {
		return err
	}
	m.state.AppendMessage(store.MessageItem{
		ID:          env.ID(),
		ScopeID:     "main",
		Kind:        store.MessageText,
		Author:      id.Address(),
		ShortAuthor: store.ShortAddr(id.Address()),
		Text:        text,
		Timestamp:   time.UnixMilli(env.Timestamp),
		IsSelf:      true,
	})
	return nil
}

// RotateKey advances the room's MLS TreeKEM epoch key for forward secrecy.
func (m *Manager) RotateKey() error {
	m.mu.RLock()
	node := m.node
	m.mu.RUnlock()
	if node == nil {
		return errors.New("not connected to a room")
	}
	commit, err := node.RotateEpochKey()
	if err != nil {
		return err
	}
	_ = m.state.ActiveEpoch.Set(int(commit.EpochID))
	m.state.AppendSystemMessage("main", fmt.Sprintf("You rotated the group key to Epoch %d.", commit.EpochID))
	m.state.PushToast(fmt.Sprintf("Key rotated to Epoch %d", commit.EpochID), false)
	return nil
}

// EvictPeer proposes an MLS eviction commit removing targetAddr and ratcheting the group key.
func (m *Manager) EvictPeer(targetAddr, reason string) error {
	m.mu.RLock()
	node := m.node
	m.mu.RUnlock()
	if node == nil {
		return errors.New("not connected to a room")
	}
	commit, err := node.EvictPeer(targetAddr, reason)
	if err != nil {
		return err
	}
	_ = m.state.ActiveEpoch.Set(int(commit.EpochID))
	m.state.RemovePeer(targetAddr)
	m.state.RemoveCallParticipant(targetAddr)
	m.med.RemovePeerMedia(targetAddr)
	m.state.AppendSystemMessage("main", fmt.Sprintf("You evicted %s (Epoch %d).", store.ShortAddr(targetAddr), commit.EpochID))
	m.state.PushToast("Evicted "+store.ShortAddr(targetAddr), false)
	return nil
}

// InvitedBy returns the inviter's address for peerAddr, if known.
func (m *Manager) InvitedBy(peerAddr string) string {
	m.mu.RLock()
	node := m.node
	m.mu.RUnlock()
	if node == nil {
		return ""
	}
	return node.InvitedBy(peerAddr)
}
