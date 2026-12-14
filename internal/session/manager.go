package session

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	cot "github.com/datf/cotilla-protocol/pkg/cotilla"
	"github.com/datf/cotilla-protocol/pkg/cotillartc"
	"github.com/datf/p2p-chat-native-client/internal/debuglog"
	"github.com/datf/p2p-chat-native-client/internal/media"
	"github.com/datf/p2p-chat-native-client/internal/store"
	"github.com/pion/webrtc/v4"
)

const DefaultSignalingURL = "ws://localhost:8080/ws"

// DefaultSTUNURLs are the public STUN servers enabled out-of-the-box for WAN/NAT traversal.
var DefaultSTUNURLs = []string{
	"stun:stun.l.google.com:19302",
	"stun:stun.cloudflare.com:3478",
}

type dmMsgRecord struct {
	Author  string
	Deleted bool
}

type dmEntry struct {
	PeerAddr string
	RoomID   string
	RoomKey  cot.RoomKey
	Msgs     map[string]dmMsgRecord
}

type pendingInviteEntry struct {
	Invite  *cot.DirectInvite
	Payload *cot.InvitePayload
}

const maxBufferedCallFrames = 64

// Manager orchestrates the Cotilla P2P node, overlay transport, secondary SFrame A/V calls,
// and state updates into store.AppState.
type Manager struct {
	state *store.AppState
	dbg   *debuglog.Logger
	med   *media.Manager
	acct  *AccountManager

	mu            sync.RWMutex
	id            *cot.Identity
	seedHex       string
	signalingURL  string
	stunURLs      []string
	cfg           cot.Config
	roomID        string
	roomKey       cot.RoomKey
	channelInvite *cot.ChannelInvite
	isCreator     bool
	disconnected  bool
	pion          *cotillartc.PionTransport
	transport     *loggingTransport
	mediaTr       *cotillartc.CallMediaTransport
	node          *cot.Node
	roomCtx       context.Context
	roomCancel    context.CancelFunc
	reconnecting  bool
	lastReconnect time.Time

	dmByPeer        map[string]dmEntry
	dmPeerByRoom    map[string]string
	pendingInvites  map[string]pendingInviteEntry
	receivedInvites []store.PendingDMInvite
	attachments     map[string][]byte
	attachmentPaths map[string]string
	callFrames      map[string][]store.ReceivedCallFrame

	callStopCh       chan struct{}
	callStarted      time.Time
	activeCallID     string
	activeCallDM     bool
	userAgent        string
	recordCallFrames atomic.Bool
}

// SetRecordCallFrames enables or disables recording base64-encoded inbound SFrame payloads
// for the HTTP control/test API (disabled by default to avoid allocation overhead).
func (m *Manager) SetRecordCallFrames(enabled bool) {
	m.recordCallFrames.Store(enabled)
}

// AppVersion is the client version used in the outbound User-Agent header.
// Set automatically by Makefile (-ldflags) or fyne package metadata.
var AppVersion = "dev"

// FormatUserAgent builds the Cotilla client User-Agent string (e.g. "cotilla-client-go/0.1.0").
func FormatUserAgent(version string) string {
	v := strings.TrimSpace(strings.TrimPrefix(version, "v"))
	if v == "" {
		v = strings.TrimSpace(strings.TrimPrefix(AppVersion, "v"))
	}
	if v == "" {
		v = "dev"
	}
	return "cotilla-client-go/" + v
}

// NewManager creates a protocol session manager bound to state, debug logger, and media manager.
func NewManager(state *store.AppState, dbg *debuglog.Logger, med *media.Manager) *Manager {
	if dbg == nil {
		dbg = debuglog.New()
	}
	if med == nil {
		med = media.NewManager(true)
	}
	m := &Manager{
		state:           state,
		dbg:             dbg,
		med:             med,
		signalingURL:    DefaultSignalingURL,
		stunURLs:        append([]string(nil), DefaultSTUNURLs...),
		userAgent:       FormatUserAgent(AppVersion),
		cfg:             cot.DefaultConfig(),
		dmByPeer:        make(map[string]dmEntry),
		dmPeerByRoom:    make(map[string]string),
		pendingInvites:  make(map[string]pendingInviteEntry),
		attachments:     make(map[string][]byte),
		attachmentPaths: make(map[string]string),
		callFrames:      make(map[string][]store.ReceivedCallFrame),
	}
	m.acct, _ = NewAccountManager(m, nil)
	return m
}

// AccountManager returns the singleton AccountManager owned by this Manager.
func (m *Manager) AccountManager() *AccountManager {
	return m.acct
}

// SetAccountManager replaces the AccountManager (e.g., headless in-memory keyring vault).
func (m *Manager) SetAccountManager(am *AccountManager) {
	m.mu.Lock()
	m.acct = am
	m.mu.Unlock()
}

// EnsureOverlayNode starts a lightweight overlay-only cot.Node connected to signaling
// when not yet in a room (e.g., for device pairing before joining a room).
func (m *Manager) EnsureOverlayNode() error {
	if m.Node() != nil {
		return nil
	}
	if err := m.ensureIdentity(); err != nil {
		return err
	}
	rk, err := cot.GenerateRoomKey()
	if err != nil {
		return err
	}
	m.mu.Lock()
	id := m.id
	cfg := m.cfg
	stunURLs := append([]string(nil), m.stunURLs...)
	ctx, cancel := context.WithCancel(context.Background())
	m.roomCtx = ctx
	m.roomCancel = cancel
	m.disconnected = false
	m.mu.Unlock()

	var node *cot.Node
	pion := cotillartc.New(id.Address(), stunURLs, func(from string, data []byte) {
		if node != nil {
			node.HandleWire(from, data)
		}
	})
	tr := &loggingTransport{inner: pion, dbg: m.dbg}
	hooks := m.buildHooks()
	node = cot.NewNode(id, "", rk, cfg, tr, hooks)
	pion.OnOpen(func(addr string) {
		node.AddPeer(addr)
		if node.IsGatewayPeer(addr) {
			node.QueryPeers()
		}
	})
	pion.OnClose(func(addr string) {
		node.RemovePeer(addr)
	})

	m.mu.Lock()
	m.pion = pion
	m.transport = tr
	m.node = node
	m.mu.Unlock()

	node.StartMeshSupervisor(ctx, 2*time.Second)
	go func() {
		_ = m.connectSignaling(ctx)
	}()
	return nil
}

// SetUserAgent overrides the User-Agent header sent on outbound signaling handshakes.
func (m *Manager) SetUserAgent(ua string) {
	ua = strings.TrimSpace(ua)
	if ua == "" {
		return
	}
	m.mu.Lock()
	m.userAgent = ua
	m.mu.Unlock()
}

// UserAgent returns the configured User-Agent string.
func (m *Manager) UserAgent() string {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if m.userAgent == "" {
		return FormatUserAgent(AppVersion)
	}
	return m.userAgent
}

// SetSignalingURL configures the 1:1 /ws signaling gateway URL.
func (m *Manager) SetSignalingURL(url string) {
	m.mu.Lock()
	m.signalingURL = url
	m.mu.Unlock()
}

// SignalingURL returns the configured signaling gateway URL.
func (m *Manager) SignalingURL() string {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.signalingURL
}

// SetSTUNURLs configures ICE STUN servers for overlay and secondary call transports.
func (m *Manager) SetSTUNURLs(urls []string) {
	m.mu.Lock()
	m.stunURLs = append([]string(nil), urls...)
	m.mu.Unlock()
}

// SetConfig overrides the default Cotilla protocol configuration (useful for tests).
func (m *Manager) SetConfig(cfg cot.Config) {
	m.mu.Lock()
	m.cfg = cfg
	m.mu.Unlock()
}

// SetIdentityFromSeedHex restores a deterministic Ed25519 + X25519 identity from a hex seed.
func (m *Manager) SetIdentityFromSeedHex(seedHex string) error {
	seed, err := hex.DecodeString(seedHex)
	if err != nil {
		return fmt.Errorf("invalid hex seed: %w", err)
	}
	id, err := cot.NewIdentityFromSeed(seed)
	if err != nil {
		return err
	}
	m.mu.Lock()
	m.id = id
	m.seedHex = seedHex
	m.mu.Unlock()
	m.state.SetIdentity(id.Address())
	return nil
}

// GenerateIdentity creates a fresh 32-byte random seed and derives a new Cotilla identity.
func (m *Manager) GenerateIdentity() (string, error) {
	var seed [32]byte
	if _, err := rand.Read(seed[:]); err != nil {
		return "", err
	}
	seedHex := hex.EncodeToString(seed[:])
	if err := m.SetIdentityFromSeedHex(seedHex); err != nil {
		return "", err
	}
	return seedHex, nil
}

// IdentitySeedHex returns the current hex-encoded identity seed.
func (m *Manager) IdentitySeedHex() string {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.seedHex
}

// Identity returns the current cryptographic identity.
func (m *Manager) Identity() *cot.Identity {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.id
}

// Node returns the active cotilla.Node, or nil when not in a room.
func (m *Manager) Node() *cot.Node {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.node
}

// MediaTransport returns the active CallMediaTransport, or nil when not in a room.
func (m *Manager) MediaTransport() *cotillartc.CallMediaTransport {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.mediaTr
}

// Close tears down any active call, room, and media capture resources.
func (m *Manager) Close() {
	_ = m.LeaveRoom()
}

func (m *Manager) ensureIdentity() error {
	m.mu.RLock()
	hasID := m.id != nil
	m.mu.RUnlock()
	if hasID {
		return nil
	}
	_, err := m.GenerateIdentity()
	return err
}

func (m *Manager) initNode(roomID string, roomKey cot.RoomKey, invite *cot.ChannelInvite, isCreator bool) error {
	m.teardownRoomLocked()

	m.mu.Lock()
	id := m.id
	cfg := m.cfg
	stunURLs := append([]string(nil), m.stunURLs...)
	ctx, cancel := context.WithCancel(context.Background())
	m.roomCtx = ctx
	m.roomCancel = cancel
	m.roomID = roomID
	m.roomKey = roomKey
	m.channelInvite = invite
	m.isCreator = isCreator
	m.disconnected = false
	m.dmByPeer = make(map[string]dmEntry)
	m.dmPeerByRoom = make(map[string]string)
	m.pendingInvites = make(map[string]pendingInviteEntry)
	m.receivedInvites = nil
	m.attachments = make(map[string][]byte)
	m.cleanupAttachmentFilesLocked()
	m.attachmentPaths = make(map[string]string)
	m.callFrames = make(map[string][]store.ReceivedCallFrame)
	m.mu.Unlock()

	var node *cot.Node
	pion := cotillartc.New(id.Address(), stunURLs, func(from string, data []byte) {
		m.dbg.LogWirePacket(debuglog.DirIn, from, "self", data)
		if node != nil {
			node.HandleWire(from, data)
		}
	})
	tr := &loggingTransport{inner: pion, dbg: m.dbg}

	mediaTr := cotillartc.NewCallMediaTransport(id.Address(), stunURLs, func(scopeID, target, kind, payload string) error {
		if node == nil {
			return nil
		}
		return node.SendCallSignal(scopeID, target, kind, payload)
	})
	mediaTr.OnMediaFrame(m.handleInboundMediaFrame)
	if kfk, ok := any(mediaTr).(interface{ OnKeyFrameRequestKind(func(string, string)) }); ok {
		kfk.OnKeyFrameRequestKind(func(_, mediaKind string) {
			m.med.RequestKeyFrameForKind(mediaKind)
		})
	} else if kf, ok := any(mediaTr).(interface{ OnKeyFrameRequest(func(string)) }); ok {
		kf.OnKeyFrameRequest(func(_ string) {
			m.med.RequestKeyFrame()
		})
	}
	mediaTr.OnPeerState(func(scopeID, peerAddr string, st webrtc.PeerConnectionState) {
		m.dbg.Log(debuglog.ProtoCall, debuglog.DirInternal, peerAddr, "self", "pc", fmt.Sprintf("call PC %s state=%s", scopeID, st.String()), "")
	})
	mediaTr.OnError(func(scopeID, peerAddr, op string, err error) {
		m.dbg.Log(debuglog.ProtoCall, debuglog.DirInternal, peerAddr, "self", "error", fmt.Sprintf("call %s (%s): %v", op, scopeID, err), "")
	})

	hooks := mediaTr.AttachNode(nil, m.buildHooks())
	node = cot.NewNode(id, roomID, roomKey, cfg, tr, hooks)
	if sr, ok := any(mediaTr).(interface{ SetSelfResolver(func(string) string) }); ok {
		if sc, ok := any(node).(interface{ ChannelSessionAddress(string) string }); ok {
			sr.SetSelfResolver(sc.ChannelSessionAddress)
		}
	}
	if invite != nil {
		node.SetChannelInvite(invite)
	}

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
	m.transport = tr
	m.mediaTr = mediaTr
	m.node = node
	m.mu.Unlock()

	if isCreator {
		if err := node.InitGenesisEpoch(); err != nil {
			return fmt.Errorf("init genesis epoch: %w", err)
		}
	}
	node.StartMeshSupervisor(ctx, 3*time.Second)

	hash := BuildInviteHash(roomID, roomKey.String(), nil)
	if isCreator {
		if inv, err := node.CreateChannelInvite(cfg.InviteTTL); err == nil {
			hash = BuildInviteHash(roomID, roomKey.String(), inv)
		}
	} else if invite != nil {
		hash = BuildInviteHash(roomID, roomKey.String(), invite)
	}
	if sc, ok := any(node).(interface{ ChannelSessionAddress(string) string }); ok {
		m.state.SetSelfProfile("", sc.ChannelSessionAddress(roomID))
	}
	m.state.StartRoom(roomID, roomKey.String(), hash, isCreator, int(node.CurrentEpoch()))
	m.state.AddRecentRoom(store.RecentRoom{
		RoomID:       roomID,
		BootstrapKey: roomKey.String(),
		Name:         store.ShortAddr(roomID),
		Link:         hash,
		JoinedAt:     time.Now().UnixMilli(),
	})
	if m.acct != nil {
		m.acct.ApplyActiveAccountToNode()
	}

	go func() {
		_ = m.connectSignaling(ctx)
	}()
	return nil
}

func (m *Manager) teardownRoomLocked() {
	m.stopCallTicker()
	m.med.CloseAll()

	m.mu.Lock()
	cancel := m.roomCancel
	node := m.node
	mediaTr := m.mediaTr
	pion := m.pion
	m.roomCancel = nil
	m.roomCtx = nil
	m.node = nil
	m.mediaTr = nil
	m.pion = nil
	m.transport = nil
	m.activeCallID = ""
	m.activeCallDM = false
	m.cleanupAttachmentFilesLocked()
	m.attachments = make(map[string][]byte)
	m.attachmentPaths = make(map[string]string)
	m.mu.Unlock()

	if cancel != nil {
		cancel()
	}
	if node != nil {
		_ = node.Leave()
	}
	if mediaTr != nil {
		mediaTr.Close()
	}
	if pion != nil {
		pion.Close()
	}
}

func (m *Manager) buildHooks() cot.Hooks {
	hooks := cot.Hooks{
		OnMessage:            m.handleRoomMessage,
		OnAttachmentOffer:    m.handleAttachmentOffer,
		OnAttachmentProgress: m.handleAttachmentProgress,
		OnAttachment:         m.handleAttachmentComplete,
		OnPeerJoined:         m.handlePeerJoined,
		OnPeerLeft:           m.handlePeerLeft,
		OnChannelDiscovered:  m.handleChannelDiscovered,
		OnDirectInvite:       m.handleDirectInvite,
		OnInviteResponse:     m.handleInviteResponse,
		OnRelayPayload:       m.handleRelayPayload,
		OnEpochCommit:        m.handleEpochCommit,
		OnMemberEvicted:      m.handleMemberEvicted,
		OnAnchorDeficit:      m.handleAnchorDeficit,
		OnAnchorSolicit:      m.handleAnchorSolicit,
		OnCallPresence:       m.handleCallPresence,
		OnSFrameKeysUpdated:  m.handleSFrameKeysUpdated,
		OnCallPeerClosed:     m.handleCallPeerClosed,
		Log: func(msg string) {
			m.dbg.Log(debuglog.ProtoSystem, debuglog.DirInternal, "node", "self", "log", msg, "")
		},
	}
	setOptionalHook(&hooks, "OnMessageEdit", m.handleRoomMessageEdit)
	setOptionalHook(&hooks, "OnMessageDelete", m.handleRoomMessageDelete)
	setOptionalHook(&hooks, "OnChannelMembersChanged", m.handleChannelMembersChanged)
	attachAccountHooks(&hooks, m.state, m.acct)
	return hooks
}

// setOptionalHook wires cot.Hooks callbacks added after cotilla-protocol v0.0.8
// so standalone builds against v0.0.8 continue to compile until a new tag is published.
func setOptionalHook(hooks *cot.Hooks, field string, fn any) {
	v := reflect.ValueOf(hooks).Elem().FieldByName(field)
	if v.IsValid() && v.CanSet() && reflect.TypeOf(fn).AssignableTo(v.Type()) {
		v.Set(reflect.ValueOf(fn))
	}
}

func (m *Manager) handleRoomMessageEdit(env *cot.Envelope, targetMsgID, newText string) {
	if env == nil || targetMsgID == "" {
		return
	}
	m.state.EditMessage("main", targetMsgID, newText, time.UnixMilli(env.Timestamp))
}

func (m *Manager) handleRoomMessageDelete(env *cot.Envelope, targetMsgID string) {
	if env == nil || targetMsgID == "" {
		return
	}
	m.state.DeleteMessage("main", targetMsgID)
}

func (m *Manager) handleRoomMessage(env *cot.Envelope, plaintext []byte) {
	if env == nil {
		return
	}
	var payload cot.ChatPayload
	text := string(plaintext)
	if err := json.Unmarshal(plaintext, &payload); err == nil && payload.Text != "" {
		text = payload.Text
	}
	selfAddr := ""
	if id := m.Identity(); id != nil {
		selfAddr = id.Address()
	}
	selfSess := m.selfSessionAddress()
	isSelf := env.AuthorPubKey == selfAddr || (selfSess != "" && env.AuthorPubKey == selfSess)
	if env.AuthorPubKey != "" && !isSelf {
		m.mu.RLock()
		node := m.node
		m.mu.RUnlock()
		if node != nil && !node.IsGatewayPeer(env.AuthorPubKey) {
			if !m.syncRoomRoster("") {
				m.state.UpsertPeer(store.PeerInfo{
					Address:   env.AuthorPubKey,
					ShortAddr: store.ShortAddr(env.AuthorPubKey),
					IsDirect:  m.hasDirectOverlayPeer(env.AuthorPubKey),
					InvitedBy: node.InvitedBy(env.AuthorPubKey),
				})
			}
		}
	}
	m.state.AppendMessage(store.MessageItem{
		ID:          env.ID(),
		ScopeID:     "main",
		Kind:        store.MessageText,
		Author:      env.AuthorPubKey,
		ShortAuthor: m.state.ResolveDisplayName(env.AuthorPubKey, ""),
		Text:        text,
		Timestamp:   time.UnixMilli(env.Timestamp),
		IsSelf:      isSelf,
	})
}

func (m *Manager) hasDirectOverlayPeer(addr string) bool {
	if addr == "" {
		return false
	}
	m.mu.RLock()
	node := m.node
	m.mu.RUnlock()
	if node == nil {
		return false
	}
	for _, p := range node.Peers() {
		if p == addr {
			return true
		}
	}
	return false
}

func (m *Manager) selfSessionAddress() string {
	m.mu.RLock()
	node := m.node
	roomID := m.roomID
	m.mu.RUnlock()
	if node == nil || roomID == "" {
		return ""
	}
	if sc, ok := any(node).(interface{ ChannelSessionAddress(string) string }); ok {
		return sc.ChannelSessionAddress(roomID)
	}
	return ""
}

func (m *Manager) syncRoomRoster(roomID string) bool {
	m.mu.RLock()
	node := m.node
	activeRoom := m.roomID
	id := m.id
	m.mu.RUnlock()
	if node == nil || activeRoom == "" {
		return false
	}
	if roomID != "" && roomID != activeRoom {
		return true
	}
	raw, err := callNodeJSONMethod(node, "ChannelMembers", activeRoom)
	if err != nil {
		return false
	}
	var members []struct {
		SessionPub   string `json:"session_pub"`
		MasterPub    string `json:"master_pub"`
		TransportPub string `json:"transport_pub"`
		Fingerprint  string `json:"fingerprint"`
		IsClaimed    bool   `json:"is_claimed"`
		IsDirect     bool   `json:"is_direct"`
	}
	if err := json.Unmarshal(raw, &members); err != nil {
		return false
	}
	selfOverlay := ""
	if id != nil {
		selfOverlay = id.Address()
	}
	selfSess := m.selfSessionAddress()
	peers := make([]store.PeerInfo, 0, len(members))
	for _, mem := range members {
		if mem.SessionPub == "" || mem.SessionPub == selfOverlay || (selfSess != "" && mem.SessionPub == selfSess) {
			continue
		}
		if node.IsGatewayPeer(mem.SessionPub) || (mem.TransportPub != "" && node.IsGatewayPeer(mem.TransportPub)) {
			continue
		}
		peers = append(peers, store.PeerInfo{
			Address:      mem.SessionPub,
			TransportPub: mem.TransportPub,
			ShortAddr:    store.ShortAddr(mem.SessionPub),
			MasterPub:    mem.MasterPub,
			Fingerprint:  mem.Fingerprint,
			IsClaimed:    mem.IsClaimed,
			IsDirect:     mem.IsDirect || m.hasDirectOverlayPeer(mem.TransportPub) || m.hasDirectOverlayPeer(mem.SessionPub),
			InvitedBy:    node.InvitedBy(mem.SessionPub),
		})
	}
	m.state.SyncPeers(peers)
	return true
}

func (m *Manager) handleChannelMembersChanged(roomID string) {
	m.syncRoomRoster(roomID)
}

func (m *Manager) handlePeerJoined(addr string) {
	m.mu.RLock()
	node := m.node
	m.mu.RUnlock()
	if node == nil || node.IsGatewayPeer(addr) {
		return
	}
	if !m.syncRoomRoster("") {
		m.state.MarkPeerDirect(addr, true)
	}
}

func (m *Manager) handlePeerLeft(addr string) {
	if !m.syncRoomRoster("") {
		m.state.RemovePeer(addr)
	}
}

func (m *Manager) handleChannelDiscovered(channelID, peer string) {
	m.mu.RLock()
	node := m.node
	roomID := m.roomID
	id := m.id
	m.mu.RUnlock()
	if node == nil || channelID != roomID || node.IsGatewayPeer(peer) {
		return
	}
	if m.syncRoomRoster(channelID) {
		return
	}
	selfOverlay := ""
	if id != nil {
		selfOverlay = id.Address()
	}
	selfSess := m.selfSessionAddress()
	if peer == "" || peer == selfOverlay || (selfSess != "" && peer == selfSess) {
		return
	}
	m.state.UpsertPeer(store.PeerInfo{
		Address:   peer,
		ShortAddr: store.ShortAddr(peer),
		IsDirect:  m.hasDirectOverlayPeer(peer),
		InvitedBy: node.InvitedBy(peer),
	})
}

func (m *Manager) handleEpochCommit(commit *cot.EpochCommit) {
	if commit == nil {
		return
	}
	m.mu.RLock()
	roomID := m.roomID
	m.mu.RUnlock()
	if commit.RoomID != "" && roomID != "" && commit.RoomID != roomID {
		return
	}
	_ = m.state.ActiveEpoch.Set(int(commit.EpochID))
	selfAddr := ""
	if id := m.Identity(); id != nil {
		selfAddr = id.Address()
	}
	selfSess := m.selfSessionAddress()
	m.syncRoomRoster(roomID)
	if commit.AddedPeer != "" && commit.AddedPeer != selfAddr && (selfSess == "" || commit.AddedPeer != selfSess) {
		if !m.syncRoomRoster(roomID) {
			m.state.UpsertPeer(store.PeerInfo{
				Address:   commit.AddedPeer,
				ShortAddr: store.ShortAddr(commit.AddedPeer),
				IsDirect:  m.hasDirectOverlayPeer(commit.AddedPeer),
				InvitedBy: m.InvitedBy(commit.AddedPeer),
			})
		}
		m.state.AppendSystemMessage("main", fmt.Sprintf("Admitted %s (Epoch %d).", m.state.ResolveDisplayName(commit.AddedPeer, ""), commit.EpochID))
	} else if commit.AddedPeer == "" && commit.EvictedPeer == "" {
		m.state.AppendSystemMessage("main", fmt.Sprintf("Room encryption key rotated to Epoch %d.", commit.EpochID))
	}
}

func (m *Manager) handleMemberEvicted(evictedPeer, evictor, reason string, epochID int64) {
	_ = m.state.ActiveEpoch.Set(int(epochID))
	selfAddr := ""
	if id := m.Identity(); id != nil {
		selfAddr = id.Address()
	}
	selfSess, selfMaster := "", ""
	if n := m.Node(); n != nil {
		if sc, ok := any(n).(interface{ ChannelSessionAddress(string) string }); ok {
			m.mu.RLock()
			rid := m.roomID
			m.mu.RUnlock()
			selfSess = sc.ChannelSessionAddress(rid)
		}
		if mc, ok := any(n).(masterNodeCompat); ok {
			selfMaster = mc.MasterAddress()
		}
	}
	if evictedPeer == selfAddr || (selfSess != "" && evictedPeer == selfSess) || (selfMaster != "" && evictedPeer == selfMaster) {
		_ = m.state.IsEvicted.Set(true)
		msg := fmt.Sprintf("You were removed from the group room by %s.", m.state.ResolveDisplayName(evictor, ""))
		if reason != "" {
			msg += " Reason: " + reason
		}
		m.state.AppendSystemMessage("main", msg)
		m.state.PushToast("Removed from group room (DMs remain isolated)", true)
		m.state.NotifyEviction()
		return
	}
	evictedName := m.state.ResolveDisplayName(evictedPeer, "")
	evictorName := m.state.ResolveDisplayName(evictor, "")
	m.state.RemovePeer(evictedPeer)
	m.state.RemoveCallParticipant(evictedPeer)
	msg := fmt.Sprintf("%s was evicted by %s (Epoch %d).", evictedName, evictorName, epochID)
	if reason != "" {
		msg += " Reason: " + reason
	}
	m.state.AppendSystemMessage("main", msg)
}
