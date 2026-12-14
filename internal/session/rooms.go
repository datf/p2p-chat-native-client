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
	return m.CreateRoomWithProps("", "")
}

// CreateRoomWithProps creates a new burner room with optional room Name and Description.
func (m *Manager) CreateRoomWithProps(name, description string) error {
	if err := m.ensureIdentity(); err != nil {
		return err
	}
	roomKey, err := cot.GenerateRoomKey()
	if err != nil {
		return err
	}
	roomID := "room-" + cot.RandomID()[:16]
	if err := m.initNode(roomID, roomKey, nil, true); err != nil {
		return err
	}
	name = strings.TrimSpace(name)
	description = strings.TrimSpace(description)
	if name != "" || description != "" {
		m.state.SetMainRoomProperties(roomID, name, description)
		if m.acct != nil {
			_ = m.acct.UpdateGroupProperties(roomID, name, description)
		} else if node := m.Node(); node != nil {
			_, _ = invokeNodeMethodJSON(node, "UpdateGroupProperties", roomID, name, description)
		}
	}
	return nil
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

// JoinRoomByCredentials joins a room directly using roomID and bootstrapKey (e.g., claimed member rejoin without an expired invite).
func (m *Manager) JoinRoomByCredentials(roomID, roomKeyStr string) error {
	if err := m.ensureIdentity(); err != nil {
		return err
	}
	roomKey, err := cot.ParseRoomKey(roomKeyStr)
	if err != nil {
		return err
	}
	return m.initNode(roomID, roomKey, nil, false)
}

// JoinRecentRoom rejoins a RecentRoom, preferring credential rejoin without an expired invite when claimed.
func (m *Manager) JoinRecentRoom(r store.RecentRoom) error {
	if m.acct != nil && m.acct.ActiveAccountID() != "" {
		roomID, keyStr := r.RoomID, r.BootstrapKey
		if (roomID == "" || keyStr == "") && r.Link != "" {
			if parsedID, parsedKey, _, err := ParseInviteLink(r.Link); err == nil {
				if roomID == "" {
					roomID = parsedID
				}
				if keyStr == "" {
					keyStr = parsedKey
				}
			}
		}
		if roomID != "" && keyStr != "" {
			return m.JoinRoomByCredentials(roomID, keyStr)
		}
	}
	if r.Link != "" {
		return m.JoinRoomFromLink(r.Link)
	}
	if r.RoomID != "" && r.BootstrapKey != "" {
		return m.JoinRoomByCredentials(r.RoomID, r.BootstrapKey)
	}
	return errors.New("recent room has no valid link or credentials")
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

type messageEditor interface {
	EditMessage(targetMsgID, newText string) (*cot.Envelope, error)
}

type messageDeleter interface {
	DeleteMessage(targetMsgID string) (*cot.Envelope, error)
}

// EditMessage broadcasts a signed edit mutation for msgID in scopeID ("main" or DM peer).
func (m *Manager) EditMessage(scopeID, msgID, newText string) error {
	newText = strings.TrimSpace(newText)
	if msgID == "" || newText == "" {
		return errors.New("message ID and text are required")
	}
	if scopeID != "" && scopeID != "main" {
		return m.EditDMMessage(scopeID, msgID, newText)
	}
	m.mu.RLock()
	node := m.node
	m.mu.RUnlock()
	if node == nil {
		return errors.New("not connected to a room")
	}
	editor, ok := any(node).(messageEditor)
	if !ok {
		return errors.New("message editing requires an updated cotilla-protocol version")
	}
	env, err := editor.EditMessage(msgID, newText)
	if err != nil {
		return err
	}
	m.state.EditMessage("main", msgID, newText, time.UnixMilli(env.Timestamp))
	return nil
}

// DeleteMessage broadcasts a signed delete tombstone for msgID in scopeID ("main" or DM peer).
func (m *Manager) DeleteMessage(scopeID, msgID string) error {
	if msgID == "" {
		return errors.New("message ID is required")
	}
	if scopeID != "" && scopeID != "main" {
		return m.DeleteDMMessage(scopeID, msgID)
	}
	m.mu.RLock()
	node := m.node
	m.mu.RUnlock()
	if node == nil {
		return errors.New("not connected to a room")
	}
	deleter, ok := any(node).(messageDeleter)
	if !ok {
		return errors.New("message deletion requires an updated cotilla-protocol version")
	}
	if _, err := deleter.DeleteMessage(msgID); err != nil {
		return err
	}
	m.state.DeleteMessage("main", msgID)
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
	targetName := m.state.ResolveDisplayName(targetAddr, "")
	m.state.RemovePeer(targetAddr)
	m.state.RemoveCallParticipant(targetAddr)
	m.med.RemovePeerMedia(targetAddr)
	m.state.AppendSystemMessage("main", fmt.Sprintf("You evicted %s (Epoch %d).", targetName, commit.EpochID))
	m.state.PushToast("Evicted "+targetName, false)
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
