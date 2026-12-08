package store

import (
	"fmt"
	"image"
	"sort"
	"sync"
	"sync/atomic"
	"time"

	"fyne.io/fyne/v2/data/binding"
)

// AppState holds thread-safe Fyne data bindings and observable collections
// separating protocol state from UI widgets.
type AppState struct {
	// Bound scalars (safe to mutate from any goroutine).
	InRoom             binding.Bool
	Connected          binding.Bool
	StatusText         binding.String
	RoomID             binding.String
	RoomHash           binding.String
	ActiveEpoch        binding.Int
	IsEvicted          binding.Bool
	IsCreator          binding.Bool
	SelfAddress        binding.String
	SelfShort          binding.String
	PeerCount          binding.Int
	ActiveSessionID    binding.String
	ActiveSessionTitle binding.String
	CallJoined         binding.Bool
	CallIsDM           binding.Bool
	CallScopeID        binding.String
	CallEpoch          binding.Int
	CallDuration       binding.String
	MicEnabled         binding.Bool
	CamEnabled         binding.Bool
	ScreenEnabled      binding.Bool

	mu                  sync.RWMutex
	sessions            []ChatSession
	messages            map[string][]MessageItem
	peers               map[string]PeerInfo
	callParticipants    map[string]CallParticipant
	lastSpeakerAddr     string
	recentRooms         []RecentRoom
	pendingDM           *PendingDMInvite
	lastIncomingMsg     *MessageItem
	lastToast           *ToastNotice
	toastSeq            atomic.Int64
	listeners           []func(ChangeTopic)
	videoFrameListeners []func(peerAddr string, frame image.Image)
}

// NewAppState initializes all bindings and backing collections.
func NewAppState() *AppState {
	s := &AppState{
		InRoom:             binding.NewBool(),
		Connected:          binding.NewBool(),
		StatusText:         binding.NewString(),
		RoomID:             binding.NewString(),
		RoomHash:           binding.NewString(),
		ActiveEpoch:        binding.NewInt(),
		IsEvicted:          binding.NewBool(),
		IsCreator:          binding.NewBool(),
		SelfAddress:        binding.NewString(),
		SelfShort:          binding.NewString(),
		PeerCount:          binding.NewInt(),
		ActiveSessionID:    binding.NewString(),
		ActiveSessionTitle: binding.NewString(),
		CallJoined:         binding.NewBool(),
		CallIsDM:           binding.NewBool(),
		CallScopeID:        binding.NewString(),
		CallEpoch:          binding.NewInt(),
		CallDuration:       binding.NewString(),
		MicEnabled:         binding.NewBool(),
		CamEnabled:         binding.NewBool(),
		ScreenEnabled:      binding.NewBool(),
		messages:           make(map[string][]MessageItem),
		peers:              make(map[string]PeerInfo),
		callParticipants:   make(map[string]CallParticipant),
	}
	_ = s.StatusText.Set("Disconnected")
	_ = s.ActiveSessionID.Set("main")
	_ = s.ActiveSessionTitle.Set("# Group Room")
	_ = s.CallDuration.Set("00:00")
	return s
}

// Subscribe registers a callback notified when a collection topic changes.
func (s *AppState) Subscribe(fn func(ChangeTopic)) {
	if fn == nil {
		return
	}
	s.mu.Lock()
	s.listeners = append(s.listeners, fn)
	s.mu.Unlock()
}

// SubscribeVideoFrames registers a lightweight callback invoked when a peer's video frame updates,
// bypassing structural TopicCallPeers notifications.
func (s *AppState) SubscribeVideoFrames(fn func(peerAddr string, frame image.Image)) {
	if fn == nil {
		return
	}
	s.mu.Lock()
	s.videoFrameListeners = append(s.videoFrameListeners, fn)
	s.mu.Unlock()
}

func (s *AppState) notifyVideoFrame(peerAddr string, frame image.Image) {
	s.mu.RLock()
	ls := make([]func(string, image.Image), len(s.videoFrameListeners))
	copy(ls, s.videoFrameListeners)
	s.mu.RUnlock()
	for _, fn := range ls {
		fn(peerAddr, frame)
	}
}

func (s *AppState) notify(topic ChangeTopic) {
	s.mu.RLock()
	ls := make([]func(ChangeTopic), len(s.listeners))
	copy(ls, s.listeners)
	s.mu.RUnlock()
	for _, fn := range ls {
		fn(topic)
	}
}

// SetIdentity updates self address bindings.
func (s *AppState) SetIdentity(addr string) {
	_ = s.SelfAddress.Set(addr)
	_ = s.SelfShort.Set(ShortAddr(addr))
}

// StartRoom resets room-scoped collections and enters the active room state.
func (s *AppState) StartRoom(roomID, roomKey, roomHash string, isCreator bool, epoch int) {
	s.mu.Lock()
	s.sessions = []ChatSession{
		{ID: "main", Name: "Group Room", IsDM: false, RoomID: roomID, RoomKey: roomKey},
	}
	s.messages = map[string][]MessageItem{
		"main": {
			{
				ID:          fmt.Sprintf("sys-e2ee-%d", time.Now().UnixNano()),
				ScopeID:     "main",
				Kind:        MessageSystem,
				Author:      "System",
				ShortAuthor: "System",
				Text:        "End-to-end encrypted burner room. Messages live only in peer RAM.",
				Timestamp:   time.Now(),
			},
		},
	}
	s.peers = make(map[string]PeerInfo)
	s.callParticipants = make(map[string]CallParticipant)
	s.lastSpeakerAddr = ""
	s.pendingDM = nil
	s.lastIncomingMsg = nil
	s.mu.Unlock()

	_ = s.RoomID.Set(roomID)
	_ = s.RoomHash.Set(roomHash)
	_ = s.IsCreator.Set(isCreator)
	_ = s.IsEvicted.Set(false)
	_ = s.ActiveEpoch.Set(epoch)
	_ = s.PeerCount.Set(0)
	_ = s.ActiveSessionID.Set("main")
	_ = s.ActiveSessionTitle.Set("# " + ShortAddr(roomID))
	_ = s.InRoom.Set(true)

	s.notify(TopicSessions)
	s.notify(TopicMessages)
	s.notify(TopicPeers)
}

// ResetForLeave clears room state and returns to the Welcome screen.
func (s *AppState) ResetForLeave() {
	s.mu.Lock()
	s.sessions = nil
	s.messages = make(map[string][]MessageItem)
	s.peers = make(map[string]PeerInfo)
	s.callParticipants = make(map[string]CallParticipant)
	s.lastSpeakerAddr = ""
	s.lastSpeakerAddr = ""
	s.pendingDM = nil
	s.lastIncomingMsg = nil
	s.mu.Unlock()

	_ = s.InRoom.Set(false)
	_ = s.Connected.Set(false)
	_ = s.StatusText.Set("Disconnected")
	_ = s.RoomID.Set("")
	_ = s.RoomHash.Set("")
	_ = s.ActiveEpoch.Set(0)
	_ = s.IsEvicted.Set(false)
	_ = s.IsCreator.Set(false)
	_ = s.PeerCount.Set(0)
	_ = s.ActiveSessionID.Set("main")
	_ = s.ActiveSessionTitle.Set("# Group Room")
	_ = s.CallJoined.Set(false)
	_ = s.CallIsDM.Set(false)
	_ = s.CallScopeID.Set("")
	_ = s.CallEpoch.Set(0)
	_ = s.MicEnabled.Set(false)
	_ = s.CamEnabled.Set(false)
	_ = s.ScreenEnabled.Set(false)

	s.notify(TopicSessions)
	s.notify(TopicMessages)
	s.notify(TopicPeers)
	s.notify(TopicCallPeers)
}

// EnsureDMSession creates or updates an isolated 1:1 DM session entry.
func (s *AppState) EnsureDMSession(peerAddr, roomID, roomKey string) ChatSession {
	s.mu.Lock()
	for i := range s.sessions {
		if s.sessions[i].ID == peerAddr || (roomID != "" && s.sessions[i].RoomID == roomID) {
			if roomID != "" {
				s.sessions[i].RoomID = roomID
			}
			if roomKey != "" {
				s.sessions[i].RoomKey = roomKey
			}
			sess := s.sessions[i]
			s.mu.Unlock()
			s.notify(TopicSessions)
			return sess
		}
	}
	sess := ChatSession{
		ID:       peerAddr,
		Name:     "DM: " + ShortAddr(peerAddr),
		IsDM:     true,
		RoomID:   roomID,
		RoomKey:  roomKey,
		PeerAddr: peerAddr,
	}
	s.sessions = append(s.sessions, sess)
	if _, ok := s.messages[sess.ID]; !ok {
		s.messages[sess.ID] = []MessageItem{
			{
				ID:          fmt.Sprintf("sys-dm-%d", time.Now().UnixNano()),
				ScopeID:     sess.ID,
				Kind:        MessageSystem,
				Author:      "System",
				ShortAuthor: "System",
				Text:        "Isolated 1:1 forward-secret DM with " + ShortAddr(peerAddr) + ".",
				Timestamp:   time.Now(),
			},
		}
	}
	s.mu.Unlock()
	s.notify(TopicSessions)
	return sess
}

// CloseDMSession removes a 1:1 DM tab without affecting the group room.
func (s *AppState) CloseDMSession(sessionID string) {
	if sessionID == "" || sessionID == "main" {
		return
	}
	s.mu.Lock()
	filtered := s.sessions[:0]
	for _, sess := range s.sessions {
		if sess.ID != sessionID {
			filtered = append(filtered, sess)
		}
	}
	s.sessions = filtered
	delete(s.messages, sessionID)
	s.mu.Unlock()

	cur, _ := s.ActiveSessionID.Get()
	if cur == sessionID {
		s.SelectSession("main")
	}
	s.notify(TopicSessions)
	s.notify(TopicMessages)
}

// SelectSession switches the active chat feed and clears its unread badge.
func (s *AppState) SelectSession(sessionID string) {
	title := "# Group Room"
	s.mu.Lock()
	for i := range s.sessions {
		if s.sessions[i].ID == sessionID {
			s.sessions[i].UnreadCount = 0
			if s.sessions[i].IsDM {
				title = "@ " + ShortAddr(s.sessions[i].PeerAddr)
			} else if s.sessions[i].RoomID != "" {
				title = "# " + ShortAddr(s.sessions[i].RoomID)
			}
			break
		}
	}
	s.mu.Unlock()
	_ = s.ActiveSessionID.Set(sessionID)
	_ = s.ActiveSessionTitle.Set(title)
	s.notify(TopicSessions)
	s.notify(TopicMessages)
}

// SessionsSnapshot returns a copy of current sessions.
func (s *AppState) SessionsSnapshot() []ChatSession {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]ChatSession, len(s.sessions))
	copy(out, s.sessions)
	return out
}

// SessionByID returns a session by ID ("main" or DM peer address).
func (s *AppState) SessionByID(id string) (ChatSession, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, sess := range s.sessions {
		if sess.ID == id {
			return sess, true
		}
	}
	return ChatSession{}, false
}

// SessionByRoomID finds a session matching a room ID.
func (s *AppState) SessionByRoomID(roomID string) (ChatSession, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, sess := range s.sessions {
		if sess.RoomID == roomID {
			return sess, true
		}
	}
	return ChatSession{}, false
}

// AppendMessage adds a message (deduplicating by ID) and increments unread if inactive.
func (s *AppState) AppendMessage(item MessageItem) {
	if item.ScopeID == "" {
		item.ScopeID = "main"
	}
	activeID, _ := s.ActiveSessionID.Get()

	s.mu.Lock()
	list := s.messages[item.ScopeID]
	for _, existing := range list {
		if item.ID != "" && existing.ID == item.ID {
			s.mu.Unlock()
			return
		}
	}
	s.messages[item.ScopeID] = append(list, item)
	if !item.IsSelf && item.Kind != MessageSystem {
		cp := item
		s.lastIncomingMsg = &cp
	}
	unreadChanged := false
	if item.ScopeID != activeID && item.Kind != MessageSystem && !item.IsSelf {
		for i := range s.sessions {
			if s.sessions[i].ID == item.ScopeID {
				s.sessions[i].UnreadCount++
				unreadChanged = true
				break
			}
		}
	}
	s.mu.Unlock()

	s.notify(TopicMessages)
	if unreadChanged {
		s.notify(TopicSessions)
	}
}

// AppendSystemMessage adds a system notice to scopeID.
func (s *AppState) AppendSystemMessage(scopeID, text string) {
	s.AppendMessage(MessageItem{
		ID:          fmt.Sprintf("sys-%d", time.Now().UnixNano()),
		ScopeID:     scopeID,
		Kind:        MessageSystem,
		Author:      "System",
		ShortAuthor: "System",
		Text:        text,
		Timestamp:   time.Now(),
	})
}

// EditMessage updates an existing text message in scopeID in place without bumping
// unread counts or triggering incoming-message OS notifications.
func (s *AppState) EditMessage(scopeID, msgID, newText string, editedAt time.Time) bool {
	if msgID == "" {
		return false
	}
	if scopeID == "" {
		scopeID = "main"
	}
	if editedAt.IsZero() {
		editedAt = time.Now()
	}
	s.mu.Lock()
	list := s.messages[scopeID]
	updated := false
	for i := range list {
		if list[i].ID == msgID {
			if list[i].Deleted || list[i].Kind != MessageText {
				break
			}
			list[i].Text = newText
			list[i].Edited = true
			list[i].EditedAt = editedAt
			s.messages[scopeID] = list
			updated = true
			break
		}
	}
	s.mu.Unlock()
	if updated {
		s.notify(TopicMessages)
	}
	return updated
}

// DeleteMessage replaces an existing message in scopeID with a deleted tombstone
// without bumping unread counts or triggering incoming-message OS notifications.
func (s *AppState) DeleteMessage(scopeID, msgID string) bool {
	if msgID == "" {
		return false
	}
	if scopeID == "" {
		scopeID = "main"
	}
	s.mu.Lock()
	list := s.messages[scopeID]
	updated := false
	for i := range list {
		if list[i].ID == msgID {
			if list[i].Deleted {
				break
			}
			list[i].Text = ""
			list[i].Edited = false
			list[i].EditedAt = time.Time{}
			list[i].Deleted = true
			s.messages[scopeID] = list
			updated = true
			break
		}
	}
	s.mu.Unlock()
	if updated {
		s.notify(TopicMessages)
	}
	return updated
}

// UpdateAttachment updates progress or completion state for fileID across scopes.
func (s *AppState) UpdateAttachment(fileID string, mutate func(m *MessageItem)) bool {
	s.mu.Lock()
	found := false
	for scopeID, list := range s.messages {
		for i := range list {
			if list[i].FileID == fileID || list[i].ID == fileID {
				mutate(&list[i])
				s.messages[scopeID] = list
				found = true
				break
			}
		}
		if found {
			break
		}
	}
	s.mu.Unlock()
	if found {
		s.notify(TopicMessages)
	}
	return found
}

// MessagesSnapshot returns a copy of messages for scopeID.
func (s *AppState) MessagesSnapshot(scopeID string) []MessageItem {
	s.mu.RLock()
	defer s.mu.RUnlock()
	src := s.messages[scopeID]
	out := make([]MessageItem, len(src))
	copy(out, src)
	return out
}

// LastIncomingMessage returns a copy of the most recently appended non-self,
// non-system message across all scopes (group and DMs), or nil if none.
func (s *AppState) LastIncomingMessage() *MessageItem {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.lastIncomingMsg == nil {
		return nil
	}
	cp := *s.lastIncomingMsg
	return &cp
}

// UpsertPeer inserts or updates a peer in the room roster.
func (s *AppState) UpsertPeer(p PeerInfo) {
	if p.Address == "" {
		return
	}
	if p.ShortAddr == "" {
		p.ShortAddr = ShortAddr(p.Address)
	}
	s.mu.Lock()
	existing, ok := s.peers[p.Address]
	if ok {
		if p.InvitedBy == "" {
			p.InvitedBy = existing.InvitedBy
		}
		p.InCall = existing.InCall || p.InCall
		p.HasAudio = existing.HasAudio
		p.HasVideo = existing.HasVideo
		p.IsScreen = existing.IsScreen
		p.IsSpeaking = existing.IsSpeaking
	}
	s.peers[p.Address] = p
	count := len(s.peers)
	s.mu.Unlock()

	_ = s.PeerCount.Set(count)
	s.notify(TopicPeers)
}

// RemovePeer removes a peer from the room roster.
func (s *AppState) RemovePeer(addr string) {
	s.mu.Lock()
	_, existed := s.peers[addr]
	delete(s.peers, addr)
	count := len(s.peers)
	s.mu.Unlock()

	if existed {
		_ = s.PeerCount.Set(count)
		s.notify(TopicPeers)
	}
}

// MarkPeerDirect updates the direct overlay status of an existing room peer
// without adding non-room overlay peers to the room roster.
func (s *AppState) MarkPeerDirect(addr string, direct bool) {
	if addr == "" {
		return
	}
	s.mu.Lock()
	existing, ok := s.peers[addr]
	if !ok || existing.IsDirect == direct {
		s.mu.Unlock()
		return
	}
	existing.IsDirect = direct
	s.peers[addr] = existing
	s.mu.Unlock()
	s.notify(TopicPeers)
}

// PeersSnapshot returns room peers sorted deterministically by address.
func (s *AppState) PeersSnapshot() []PeerInfo {
	s.mu.RLock()
	out := make([]PeerInfo, 0, len(s.peers))
	for _, p := range s.peers {
		out = append(out, p)
	}
	s.mu.RUnlock()
	sort.Slice(out, func(i, j int) bool { return out[i].Address < out[j].Address })
	return out
}

// LastSpeakerAddr returns the address of the most recent remote peer who spoke in the call.
func (s *AppState) LastSpeakerAddr() string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.lastSpeakerAddr
}

// UpsertCallParticipant updates a call tile's media state.
func (s *AppState) UpsertCallParticipant(p CallParticipant) {
	if p.PeerAddr == "" {
		return
	}
	if p.ShortAddr == "" {
		p.ShortAddr = ShortAddr(p.PeerAddr)
	}
	s.mu.Lock()
	existing, ok := s.callParticipants[p.PeerAddr]
	if !p.HasVideo && !p.IsScreen {
		p.Frame = nil
	} else if ok && p.Frame == nil {
		p.Frame = existing.Frame
	}
	if p.IsScreen {
		if ok && existing.IsScreen && existing.ScreenStartedAt > 0 {
			p.ScreenStartedAt = existing.ScreenStartedAt
		} else if p.ScreenStartedAt == 0 {
			p.ScreenStartedAt = time.Now().UnixMilli()
		}
	} else {
		p.ScreenStartedAt = 0
	}
	s.callParticipants[p.PeerAddr] = p
	s.mu.Unlock()
	s.notify(TopicCallPeers)
}

// UpdateCallParticipantFrame sets the latest decoded video frame for a call peer.
// Subsequent frames for an already-visible video participant bypass TopicCallPeers
// and dispatch directly to lightweight video frame subscribers.
func (s *AppState) UpdateCallParticipantFrame(peerAddr string, frame image.Image) {
	s.mu.Lock()
	p, ok := s.callParticipants[peerAddr]
	structural := false
	if !ok {
		p = CallParticipant{PeerAddr: peerAddr, ShortAddr: ShortAddr(peerAddr)}
		structural = true
	} else if !p.HasVideo && !p.IsScreen {
		// Drop late-arriving video frames after the peer signaled camera/screen off.
		s.mu.Unlock()
		return
	}
	p.Frame = frame
	if frame != nil && !p.IsScreen && !p.HasVideo {
		p.HasVideo = true
		structural = true
	}
	s.callParticipants[peerAddr] = p
	s.mu.Unlock()
	if structural {
		s.notify(TopicCallPeers)
		return
	}
	s.notifyVideoFrame(peerAddr, frame)
}

// SetCallParticipantSpeaking toggles the speaking ring for a peer.
func (s *AppState) SetCallParticipantSpeaking(peerAddr string, speaking bool) {
	s.mu.Lock()
	p, ok := s.callParticipants[peerAddr]
	if !ok {
		s.mu.Unlock()
		return
	}
	if speaking && !p.IsLocal {
		s.lastSpeakerAddr = peerAddr
	}
	if p.IsSpeaking == speaking {
		s.mu.Unlock()
		return
	}
	p.IsSpeaking = speaking
	s.callParticipants[peerAddr] = p
	s.mu.Unlock()
	s.notify(TopicCallPeers)
}

// RemoveCallParticipant deletes a peer from the call stage.
func (s *AppState) RemoveCallParticipant(peerAddr string) {
	s.mu.Lock()
	delete(s.callParticipants, peerAddr)
	if s.lastSpeakerAddr == peerAddr {
		s.lastSpeakerAddr = ""
	}
	s.mu.Unlock()
	s.notify(TopicCallPeers)
}

// ClearCallParticipants removes all call tiles.
func (s *AppState) ClearCallParticipants() {
	s.mu.Lock()
	s.callParticipants = make(map[string]CallParticipant)
	s.lastSpeakerAddr = ""
	s.mu.Unlock()
	s.notify(TopicCallPeers)
}

// CallParticipantsSnapshot returns call participants with local first, then sorted by address.
func (s *AppState) CallParticipantsSnapshot() []CallParticipant {
	s.mu.RLock()
	out := make([]CallParticipant, 0, len(s.callParticipants))
	for _, p := range s.callParticipants {
		out = append(out, p)
	}
	s.mu.RUnlock()
	sort.Slice(out, func(i, j int) bool {
		if out[i].IsLocal != out[j].IsLocal {
			return out[i].IsLocal
		}
		return out[i].PeerAddr < out[j].PeerAddr
	})
	return out
}

// SetPendingDMInvite sets or clears the pending 1:1 DM invite modal state.
func (s *AppState) SetPendingDMInvite(inv *PendingDMInvite) {
	s.mu.Lock()
	s.pendingDM = inv
	s.mu.Unlock()
	s.notify(TopicDMInvite)
}

// PendingDMInviteSnapshot returns the pending DM invite, if any.
func (s *AppState) PendingDMInviteSnapshot() *PendingDMInvite {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.pendingDM == nil {
		return nil
	}
	cp := *s.pendingDM
	return &cp
}

// SetRecentRooms replaces the recent rooms list.
func (s *AppState) SetRecentRooms(rooms []RecentRoom) {
	s.mu.Lock()
	s.recentRooms = append([]RecentRoom(nil), rooms...)
	s.mu.Unlock()
	s.notify(TopicRecentRooms)
}

// AddRecentRoom prepends a room to the capped recent-rooms history (max 8).
func (s *AppState) AddRecentRoom(r RecentRoom) []RecentRoom {
	s.mu.Lock()
	out := make([]RecentRoom, 0, 8)
	out = append(out, r)
	for _, existing := range s.recentRooms {
		if existing.RoomID != r.RoomID && len(out) < 8 {
			out = append(out, existing)
		}
	}
	s.recentRooms = out
	cp := append([]RecentRoom(nil), out...)
	s.mu.Unlock()
	s.notify(TopicRecentRooms)
	return cp
}

// RecentRoomsSnapshot returns a copy of recent rooms.
func (s *AppState) RecentRoomsSnapshot() []RecentRoom {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return append([]RecentRoom(nil), s.recentRooms...)
}

// PushToast records a toast message and notifies UI subscribers.
func (s *AppState) PushToast(msg string, isError bool) {
	t := &ToastNotice{
		ID:      s.toastSeq.Add(1),
		Message: msg,
		IsError: isError,
	}
	s.mu.Lock()
	s.lastToast = t
	s.mu.Unlock()
	s.notify(TopicToast)
}

// LastToast returns the latest toast notification.
func (s *AppState) LastToast() *ToastNotice {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.lastToast == nil {
		return nil
	}
	cp := *s.lastToast
	return &cp
}

// NotifyEviction triggers eviction-notice subscribers.
func (s *AppState) NotifyEviction() {
	s.notify(TopicEviction)
}
