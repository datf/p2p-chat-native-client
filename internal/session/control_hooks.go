package session

import (
	"errors"

	"github.com/datf/cotilla-protocol/pkg/cotillartc"
	"github.com/datf/p2p-chat-native-client/internal/debuglog"
	"github.com/datf/p2p-chat-native-client/internal/store"
)

// BlockPeer simulates a direct firewall drop to peerAddr (forcing peer-assisted relay).
func (m *Manager) BlockPeer(peerAddr string) {
	m.mu.RLock()
	tr := m.transport
	m.mu.RUnlock()
	if tr != nil {
		tr.Block(peerAddr)
	}
}

// UnblockPeer removes a simulated direct firewall drop for peerAddr.
func (m *Manager) UnblockPeer(peerAddr string) {
	m.mu.RLock()
	tr := m.transport
	m.mu.RUnlock()
	if tr != nil {
		tr.Unblock(peerAddr)
	}
}

// Disconnect simulates an abrupt transient network drop by closing the underlying
// WebRTC transport while preserving the in-memory MLS node and epoch keys for catch-up.
func (m *Manager) Disconnect() {
	m.mu.Lock()
	m.disconnected = true
	pion := m.pion
	tr := m.transport
	node := m.node
	m.pion = nil
	if tr != nil {
		tr.setInner(nil)
	}
	m.mu.Unlock()

	if pion != nil {
		if node != nil {
			for _, p := range pion.Peers() {
				node.RemovePeer(p)
			}
		}
		pion.Close()
	}
	_ = m.state.Connected.Set(false)
	_ = m.state.StatusText.Set("Disconnected")
}

// Reconnect recreates the underlying WebRTC transport for the preserved MLS node,
// redials the signaling gateway, and catches up missed messages from peers' ring buffers.
func (m *Manager) Reconnect() error {
	m.mu.Lock()
	id := m.id
	node := m.node
	tr := m.transport
	roomID := m.roomID
	ctx := m.roomCtx
	stunURLs := append([]string(nil), m.stunURLs...)
	m.disconnected = false
	m.mu.Unlock()

	if id == nil || node == nil || tr == nil || roomID == "" || ctx == nil {
		return errors.New("no active room session to reconnect")
	}

	pion := cotillartc.New(id.Address(), stunURLs, func(from string, data []byte) {
		m.dbg.LogWirePacket(debuglog.DirIn, from, "self", data)
		node.HandleWire(from, data)
	})
	pion.OnOpen(func(addr string) {
		node.AddPeer(addr)
		m.dbg.Log(debuglog.ProtoSystem, debuglog.DirIn, addr, "self", "dc", "overlay DataChannel opened", "")
		if node.IsGatewayPeer(addr) {
			node.QueryPeers()
		} else {
			go node.BroadcastPeerInfo()
			go func() {
				_ = node.JoinChannel(roomID)
				_ = node.RequestCatchUp()
			}()
		}
	})
	pion.OnClose(func(addr string) {
		node.RemovePeer(addr)
		m.dbg.Log(debuglog.ProtoSystem, debuglog.DirInternal, addr, "self", "dc", "overlay DataChannel closed", "")
	})

	m.mu.Lock()
	m.pion = pion
	tr.setInner(pion)
	m.mu.Unlock()

	return m.connectSignaling(ctx)
}

// Reset leaves any active room, clears state, and optionally generates a fresh identity.
func (m *Manager) Reset(newIdentity bool) error {
	_ = m.LeaveRoom()
	m.mu.Lock()
	m.roomID = ""
	m.channelInvite = nil
	m.isCreator = false
	m.disconnected = false
	m.mu.Unlock()
	if newIdentity {
		_, err := m.GenerateIdentity()
		return err
	}
	return nil
}

// DirectPeers returns non-gateway overlay peers currently connected via WebRTC DataChannels.
func (m *Manager) DirectPeers() []string {
	m.mu.RLock()
	tr := m.transport
	node := m.node
	m.mu.RUnlock()
	if tr == nil || node == nil {
		return []string{}
	}
	raw := tr.Peers()
	out := make([]string, 0, len(raw))
	for _, p := range raw {
		if node.IsGatewayPeer(p) {
			continue
		}
		out = append(out, p)
	}
	return out
}

// CallFrames returns buffered decrypted SFrame media frames for scopeID.
func (m *Manager) CallFrames(scopeID string) []store.ReceivedCallFrame {
	m.mu.RLock()
	defer m.mu.RUnlock()
	src := m.callFrames[scopeID]
	out := make([]store.ReceivedCallFrame, len(src))
	copy(out, src)
	return out
}

// ClearCallFrames clears buffered decrypted SFrame frames for scopeID (or all scopes if empty).
func (m *Manager) ClearCallFrames(scopeID string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if scopeID == "" {
		m.callFrames = make(map[string][]store.ReceivedCallFrame)
		return
	}
	delete(m.callFrames, scopeID)
}

// RoomID returns the current group room ID, or empty string if not in a room.
func (m *Manager) RoomID() string {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.roomID
}

// ActiveCallScope returns the currently active call scopeID and whether it is a DM call.
func (m *Manager) ActiveCallScope() (string, bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.activeCallID, m.activeCallDM
}
