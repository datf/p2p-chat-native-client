package session

import (
	"context"
	"fmt"
	"sync"
	"time"

	cot "github.com/datf/cotilla-protocol/pkg/cotilla"
	"github.com/datf/cotilla-protocol/pkg/cotillartc"
	"github.com/datf/p2p-chat-native-client/internal/debuglog"
)

// loggingTransport wraps PionTransport while preserving all optional interfaces
// type-asserted by cotilla.Node (WebRTCTransport and HasActiveOrPending).
type loggingTransport struct {
	mu      sync.RWMutex
	inner   *cotillartc.PionTransport
	dbg     *debuglog.Logger
	blocked map[string]bool
}

var (
	_ cot.Transport       = (*loggingTransport)(nil)
	_ cot.WebRTCTransport = (*loggingTransport)(nil)
)

func (t *loggingTransport) setInner(p *cotillartc.PionTransport) {
	t.mu.Lock()
	t.inner = p
	t.mu.Unlock()
}

func (t *loggingTransport) getInner() *cotillartc.PionTransport {
	t.mu.RLock()
	p := t.inner
	t.mu.RUnlock()
	return p
}

func (t *loggingTransport) Block(peer string) {
	t.mu.Lock()
	if t.blocked == nil {
		t.blocked = make(map[string]bool)
	}
	t.blocked[peer] = true
	t.mu.Unlock()
}

func (t *loggingTransport) Unblock(peer string) {
	t.mu.Lock()
	delete(t.blocked, peer)
	t.mu.Unlock()
}

func (t *loggingTransport) isBlocked(peer string) bool {
	t.mu.RLock()
	b := t.blocked[peer]
	t.mu.RUnlock()
	return b
}

func (t *loggingTransport) Send(addr string, data []byte) error {
	if t.isBlocked(addr) {
		return fmt.Errorf("transport: direct connection to %s is blocked", addr)
	}
	inner := t.getInner()
	if inner == nil {
		return fmt.Errorf("transport: disconnected")
	}
	if t.dbg != nil {
		t.dbg.LogWirePacket(debuglog.DirOut, "self", addr, data)
	}
	return inner.Send(addr, data)
}

func (t *loggingTransport) Broadcast(data []byte) {
	inner := t.getInner()
	if inner == nil {
		return
	}
	if t.dbg != nil {
		t.dbg.LogWirePacket(debuglog.DirOut, "self", "broadcast", data)
	}
	t.mu.RLock()
	hasBlocked := len(t.blocked) > 0
	t.mu.RUnlock()
	if !hasBlocked {
		inner.Broadcast(data)
		return
	}
	for _, p := range t.Peers() {
		_ = t.Send(p, data)
	}
}

func (t *loggingTransport) Peers() []string {
	inner := t.getInner()
	if inner == nil {
		return nil
	}
	all := inner.Peers()
	t.mu.RLock()
	defer t.mu.RUnlock()
	if len(t.blocked) == 0 {
		return all
	}
	out := make([]string, 0, len(all))
	for _, p := range all {
		if !t.blocked[p] {
			out = append(out, p)
		}
	}
	return out
}

func (t *loggingTransport) ClosePeer(addr string) {
	if inner := t.getInner(); inner != nil {
		inner.ClosePeer(addr)
	}
}

func (t *loggingTransport) CreateOffer(peerAddr string) (string, error) {
	inner := t.getInner()
	if inner == nil {
		return "", fmt.Errorf("transport: disconnected")
	}
	return inner.CreateOffer(peerAddr)
}

func (t *loggingTransport) AcceptOffer(peerAddr, offerSDP string) (string, error) {
	inner := t.getInner()
	if inner == nil {
		return "", fmt.Errorf("transport: disconnected")
	}
	return inner.AcceptOffer(peerAddr, offerSDP)
}

func (t *loggingTransport) AcceptAnswer(peerAddr, answerSDP string) error {
	inner := t.getInner()
	if inner == nil {
		return fmt.Errorf("transport: disconnected")
	}
	return inner.AcceptAnswer(peerAddr, answerSDP)
}

func (t *loggingTransport) HasActiveOrPending(addr string) bool {
	inner := t.getInner()
	if inner == nil {
		return false
	}
	return inner.HasActiveOrPending(addr)
}

func (m *Manager) hasGatewayConn() bool {
	m.mu.RLock()
	node := m.node
	tr := m.pion
	m.mu.RUnlock()
	if node == nil || tr == nil {
		return false
	}
	for _, p := range tr.Peers() {
		if node.IsGatewayPeer(p) {
			return true
		}
	}
	return false
}

func (m *Manager) connectSignaling(ctx context.Context) error {
	m.mu.RLock()
	wsURL := m.signalingURL
	id := m.id
	tr := m.pion
	node := m.node
	m.mu.RUnlock()

	if wsURL == "" || id == nil || tr == nil || node == nil {
		return nil
	}
	_ = m.state.StatusText.Set("Connecting to signaling gateway...")
	m.dbg.Log(debuglog.ProtoSignaling, debuglog.DirOut, "self", "gateway", "ws", "dialing "+wsURL, "")

	dialCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()

	serverAddr, err := cotillartc.DialSignalingWS(dialCtx, wsURL, id, tr, node)
	if err != nil {
		m.dbg.Log(debuglog.ProtoSignaling, debuglog.DirInternal, "self", "gateway", "error", fmt.Sprintf("signaling handshake failed: %v", err), "")
		_ = m.state.StatusText.Set("Signaling offline — retrying...")
		return err
	}

	m.dbg.Log(debuglog.ProtoSignaling, debuglog.DirIn, serverAddr, "self", "dc", "1:1 gateway DataChannel established", "")
	_ = m.state.Connected.Set(true)
	_ = m.state.StatusText.Set("Connected to mesh")
	node.QueryPeers()
	return nil
}

func (m *Manager) requestGatewayReconnect() {
	m.mu.Lock()
	if m.reconnecting || m.disconnected || m.roomCtx == nil || m.roomCtx.Err() != nil {
		m.mu.Unlock()
		return
	}
	if time.Since(m.lastReconnect) < 1500*time.Millisecond {
		m.mu.Unlock()
		return
	}
	m.reconnecting = true
	m.lastReconnect = time.Now()
	ctx := m.roomCtx
	m.mu.Unlock()

	go func() {
		defer func() {
			m.mu.Lock()
			m.reconnecting = false
			m.mu.Unlock()
		}()
		if m.hasGatewayConn() {
			m.mu.RLock()
			node := m.node
			m.mu.RUnlock()
			if node != nil {
				node.QueryPeers()
			}
			return
		}
		_ = m.connectSignaling(ctx)
	}()
}

func (m *Manager) handleAnchorDeficit(currentAnchors, activePeers int) {
	m.dbg.Log(debuglog.ProtoSystem, debuglog.DirInternal, "self", "mesh", "anchor", fmt.Sprintf("anchor deficit: anchors=%d active=%d", currentAnchors, activePeers), "")
	if m.hasGatewayConn() {
		m.mu.RLock()
		node := m.node
		m.mu.RUnlock()
		if node != nil {
			node.QueryPeers()
		}
		return
	}
	m.requestGatewayReconnect()
}

func (m *Manager) handleAnchorSolicit(needed int) {
	m.dbg.Log(debuglog.ProtoSystem, debuglog.DirInternal, "self", "mesh", "anchor", fmt.Sprintf("anchor solicit: needed=%d", needed), "")
	if m.hasGatewayConn() {
		return
	}
	m.requestGatewayReconnect()
}
