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
	profiles            map[string]UserProfileInfo
	avatars             map[string][]byte
	selfDisplayName     string
	selfSessionAddr     string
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
		profiles:           make(map[string]UserProfileInfo),
		avatars:            make(map[string][]byte),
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

// SetSelfProfile updates the local user's display name and optional per-room session address.
func (s *AppState) SetSelfProfile(displayName, sessionAddr string) {
	s.mu.Lock()
	if displayName != "" {
		s.selfDisplayName = displayName
	}
	if sessionAddr != "" {
		s.selfSessionAddr = sessionAddr
	}
	if s.selfDisplayName != "" {
		if s.selfSessionAddr != "" {
			s.profiles[s.selfSessionAddr] = UserProfileInfo{SessionPub: s.selfSessionAddr, DisplayName: s.selfDisplayName}
		}
		if selfAddr, _ := s.SelfAddress.Get(); selfAddr != "" {
			s.profiles[selfAddr] = UserProfileInfo{SessionPub: selfAddr, DisplayName: s.selfDisplayName}
		}
	}
	for k, cp := range s.callParticipants {
		if cp.IsLocal && s.selfDisplayName != "" {
			cp.DisplayName = s.selfDisplayName
			s.callParticipants[k] = cp
		}
	}
	s.mu.Unlock()
	s.notify(TopicMessages)
	s.notify(TopicCallPeers)
}

// ClearSelfProfile resets the local display name (e.g., when switching to an Ephemeral session).
func (s *AppState) ClearSelfProfile() {
	s.mu.Lock()
	s.selfDisplayName = ""
	if s.selfSessionAddr != "" {
		delete(s.profiles, s.selfSessionAddr)
	}
	if selfAddr, _ := s.SelfAddress.Get(); selfAddr != "" {
		delete(s.profiles, selfAddr)
	}
	s.mu.Unlock()
	s.notify(TopicMessages)
	s.notify(TopicCallPeers)
}

// SetAvatarBytes caches verified avatar image bytes by SHA-256 hash.
func (s *AppState) SetAvatarBytes(hash string, data []byte) {
	if hash == "" || len(data) == 0 {
		return
	}
	cp := make([]byte, len(data))
	copy(cp, data)
	s.mu.Lock()
	if s.avatars == nil {
		s.avatars = make(map[string][]byte)
	}
	s.avatars[hash] = cp
	s.mu.Unlock()
	s.notify(TopicPeers)
	s.notify(TopicMessages)
	s.notify(TopicCallPeers)
}

// HasAvatarBytes reports whether verified avatar bytes for hash are cached locally.
func (s *AppState) HasAvatarBytes(hash string) bool {
	if hash == "" {
		return false
	}
	s.mu.RLock()
	_, ok := s.avatars[hash]
	s.mu.RUnlock()
	return ok
}

// AvatarBytes returns a copy of cached verified avatar bytes for hash, if present.
func (s *AppState) AvatarBytes(hash string) []byte {
	if hash == "" {
		return nil
	}
	s.mu.RLock()
	raw := s.avatars[hash]
	s.mu.RUnlock()
	if len(raw) == 0 {
		return nil
	}
	cp := make([]byte, len(raw))
	copy(cp, raw)
	return cp
}

// PeerProfile returns the cached UserProfileInfo for addr or masterPub, if any.
func (s *AppState) PeerProfile(addr, masterPub string) (UserProfileInfo, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if masterPub != "" {
		if pr, ok := s.profiles[masterPub]; ok {
			return pr, true
		}
	}
	if addr != "" {
		if pr, ok := s.profiles[addr]; ok {
			return pr, true
		}
	}
	return UserProfileInfo{}, false
}

// ProfilesSnapshot returns a copy of all cached peer profiles.
func (s *AppState) ProfilesSnapshot() map[string]UserProfileInfo {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make(map[string]UserProfileInfo, len(s.profiles))
	for k, v := range s.profiles {
		out[k] = v
	}
	return out
}

// SetPeerProfile records a verified peer profile in the centralized cache and backfills peers, calls, and DM titles.
func (s *AppState) SetPeerProfile(prof UserProfileInfo, transportPub string) {
	if prof.SessionPub == "" && prof.MasterPub == "" && transportPub == "" {
		return
	}
	s.mu.Lock()
	if s.profiles == nil {
		s.profiles = make(map[string]UserProfileInfo)
	}
	indexKeys := []string{prof.SessionPub, prof.MasterPub, transportPub}
	// Cross-merge any cached fields across all indexKeys before writing back so
	// e.g. a cached MasterPub DisplayName propagates into SessionPub/transportPub and DM titles.
	for _, k := range indexKeys {
		if k == "" {
			continue
		}
		if existing, ok := s.profiles[k]; ok {
			if prof.SessionPub == "" && existing.SessionPub != "" {
				prof.SessionPub = existing.SessionPub
			}
			if prof.MasterPub == "" && existing.MasterPub != "" {
				prof.MasterPub = existing.MasterPub
			}
			if prof.DisplayName == "" && existing.DisplayName != "" {
				prof.DisplayName = existing.DisplayName
			}
			if prof.Status == "" && existing.Status != "" {
				prof.Status = existing.Status
			}
			if prof.AvatarHash == "" && existing.AvatarHash != "" {
				prof.AvatarHash = existing.AvatarHash
			}
			if prof.Fingerprint == "" && existing.Fingerprint != "" {
				prof.Fingerprint = existing.Fingerprint
			}
		}
	}
	for _, k := range indexKeys {
		if k == "" {
			continue
		}
		existing := s.profiles[k]
		merged := existing
		if prof.SessionPub != "" {
			merged.SessionPub = prof.SessionPub
		}
		if prof.MasterPub != "" {
			merged.MasterPub = prof.MasterPub
		}
		if prof.DisplayName != "" {
			merged.DisplayName = prof.DisplayName
		}
		if prof.Status != "" {
			merged.Status = prof.Status
		}
		if prof.AvatarHash != "" {
			merged.AvatarHash = prof.AvatarHash
		}
		if prof.Fingerprint != "" {
			merged.Fingerprint = prof.Fingerprint
		}
		s.profiles[k] = merged
	}
	// Backfill room peers.
	for addr, p := range s.peers {
		if addr == prof.SessionPub || (transportPub != "" && (addr == transportPub || p.TransportPub == transportPub)) ||
			(prof.MasterPub != "" && p.MasterPub == prof.MasterPub) {
			if prof.DisplayName != "" {
				p.DisplayName = prof.DisplayName
			}
			if prof.MasterPub != "" {
				p.MasterPub = prof.MasterPub
				p.IsClaimed = true
			}
			if prof.Status != "" {
				p.Status = prof.Status
			}
			if prof.AvatarHash != "" {
				p.AvatarHash = prof.AvatarHash
			}
			if prof.Fingerprint != "" {
				p.Fingerprint = prof.Fingerprint
			}
			s.peers[addr] = p
		}
	}
	// Backfill call participants.
	for addr, cp := range s.callParticipants {
		if addr == prof.SessionPub || (transportPub != "" && addr == transportPub) || (prof.MasterPub != "" && addr == prof.MasterPub) {
			if prof.DisplayName != "" {
				cp.DisplayName = prof.DisplayName
				s.callParticipants[addr] = cp
			}
		}
	}
	// Backfill DM session names.
	activeID, _ := s.ActiveSessionID.Get()
	var updatedActiveTitle string
	for i := range s.sessions {
		if !s.sessions[i].IsDM {
			continue
		}
		dm := &s.sessions[i]
		if dm.PeerAddr == prof.SessionPub || (transportPub != "" && dm.PeerAddr == transportPub) ||
			(prof.MasterPub != "" && (dm.PeerMasterPub == prof.MasterPub || dm.PeerAddr == prof.MasterPub)) {
			if prof.MasterPub != "" && dm.PeerMasterPub == "" {
				dm.PeerMasterPub = prof.MasterPub
			}
			if prof.DisplayName != "" {
				dm.Name = "DM: " + prof.DisplayName
				if dm.ID == activeID {
					updatedActiveTitle = "@ " + prof.DisplayName
				}
			}
		}
	}
	s.mu.Unlock()
	if updatedActiveTitle != "" {
		_ = s.ActiveSessionTitle.Set(updatedActiveTitle)
	}
	s.notify(TopicPeers)
	s.notify(TopicMessages)
	s.notify(TopicCallPeers)
	s.notify(TopicSessions)
}

func (s *AppState) resolveDisplayNameLocked(addr, masterPub string) string {
	if masterPub != "" {
		if pr, ok := s.profiles[masterPub]; ok && pr.DisplayName != "" {
			return pr.DisplayName
		}
	}
	if addr != "" {
		if pr, ok := s.profiles[addr]; ok && pr.DisplayName != "" {
			return pr.DisplayName
		}
		if p, ok := s.peers[addr]; ok && p.DisplayName != "" {
			return p.DisplayName
		}
		if s.selfDisplayName != "" {
			selfAddr, _ := s.SelfAddress.Get()
			if addr == selfAddr || (s.selfSessionAddr != "" && addr == s.selfSessionAddr) {
				return s.selfDisplayName
			}
		}
	}
	return ShortAddr(addr)
}

// ResolveDisplayName returns the human-readable profile name for addr/masterPub, falling back to ShortAddr.
func (s *AppState) ResolveDisplayName(addr, masterPub string) string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.resolveDisplayNameLocked(addr, masterPub)
}

// SetMainRoomProperties updates the primary room's display name and description across sessions, header, and recent rooms.
func (s *AppState) SetMainRoomProperties(roomID, name, description string) {
	s.mu.Lock()
	displayName := name
	if displayName == "" && roomID != "" {
		displayName = ShortAddr(roomID)
	}
	if len(s.sessions) > 0 && !s.sessions[0].IsDM {
		if roomID == "" || s.sessions[0].RoomID == roomID {
			if displayName != "" {
				s.sessions[0].Name = displayName
			}
			s.sessions[0].Description = description
		}
	}
	updatedRecent := false
	if roomID != "" && name != "" {
		for i := range s.recentRooms {
			if s.recentRooms[i].RoomID == roomID {
				s.recentRooms[i].Name = name
				updatedRecent = true
				break
			}
		}
	}
	activeID, _ := s.ActiveSessionID.Get()
	s.mu.Unlock()

	if activeID == "main" && displayName != "" {
		_ = s.ActiveSessionTitle.Set("# " + displayName)
	}
	s.notify(TopicSessions)
	if updatedRecent {
		s.notify(TopicRecentRooms)
	}
}

// StartRoom resets room-scoped collections and enters the active room state.
func (s *AppState) StartRoom(roomID, roomKey, roomHash string, isCreator bool, epoch int) {
	s.mu.Lock()
	roomName := "Group Room"
	headerTitle := "# " + ShortAddr(roomID)
	for _, rr := range s.recentRooms {
		if rr.RoomID == roomID && rr.Name != "" && rr.Name != ShortAddr(roomID) {
			roomName = rr.Name
			headerTitle = "# " + rr.Name
			break
		}
	}
	s.sessions = []ChatSession{
		{ID: "main", Name: roomName, IsDM: false, RoomID: roomID, RoomKey: roomKey},
	}
	s.messages = map[string][]MessageItem{
		"main": {
			{
				ID:          "system-e2ee-" + roomID,
				ScopeID:     "main",
				Kind:        MessageSystem,
				Author:      "system",
				ShortAuthor: "System · E2EE",
				Text:        "Ephemeral End-to-End Encryption — Messages and media are end-to-end encrypted with ephemeral forward-secret keys. Zero persistence, zero server logs.",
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
	_ = s.ActiveSessionTitle.Set(headerTitle)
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
		Name:     "DM: " + s.resolveDisplayNameLocked(peerAddr, ""),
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
				Text:        "Isolated 1:1 forward-secret DM with " + s.resolveDisplayNameLocked(peerAddr, "") + ".",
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
				title = "@ " + s.resolveDisplayNameLocked(s.sessions[i].PeerAddr, s.sessions[i].PeerMasterPub)
			} else if s.sessions[i].Name != "" && s.sessions[i].Name != "Group Room" {
				title = "# " + s.sessions[i].Name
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

// UpsertPeer inserts or updates a peer in the room roster without clobbering known profile fields.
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
		if p.TransportPub == "" {
			p.TransportPub = existing.TransportPub
		}
		if p.DisplayName == "" {
			p.DisplayName = existing.DisplayName
		}
		if p.MasterPub == "" {
			p.MasterPub = existing.MasterPub
		}
		if !p.IsClaimed {
			p.IsClaimed = existing.IsClaimed
		}
		if p.Status == "" {
			p.Status = existing.Status
		}
		if p.AvatarHash == "" {
			p.AvatarHash = existing.AvatarHash
		}
		if p.Fingerprint == "" {
			p.Fingerprint = existing.Fingerprint
		}
		p.InCall = existing.InCall || p.InCall
		p.HasAudio = existing.HasAudio
		p.HasVideo = existing.HasVideo
		p.IsScreen = existing.IsScreen
		p.IsSpeaking = existing.IsSpeaking
	}
	s.hydratePeerFromProfilesLocked(&p)
	s.peers[p.Address] = p
	count := len(s.peers)
	s.mu.Unlock()

	_ = s.PeerCount.Set(count)
	s.notify(TopicPeers)
}

func (s *AppState) hydratePeerFromProfilesLocked(p *PeerInfo) {
	if p == nil || s.profiles == nil {
		return
	}
	for _, key := range []string{p.MasterPub, p.Address, p.TransportPub} {
		if key == "" {
			continue
		}
		if pr, ok := s.profiles[key]; ok {
			if p.DisplayName == "" && pr.DisplayName != "" {
				p.DisplayName = pr.DisplayName
			}
			if p.MasterPub == "" && pr.MasterPub != "" {
				p.MasterPub = pr.MasterPub
				p.IsClaimed = true
			}
			if p.Status == "" && pr.Status != "" {
				p.Status = pr.Status
			}
			if p.AvatarHash == "" && pr.AvatarHash != "" {
				p.AvatarHash = pr.AvatarHash
			}
			if p.Fingerprint == "" && pr.Fingerprint != "" {
				p.Fingerprint = pr.Fingerprint
			}
		}
	}
}

// SyncPeers atomically replaces the room roster from the canonical channel member list,
// preserving existing call/profile metadata and pruning departed or rotated peers.
func (s *AppState) SyncPeers(members []PeerInfo) {
	s.mu.Lock()
	next := make(map[string]PeerInfo, len(members))
	for _, p := range members {
		if p.Address == "" {
			continue
		}
		if p.ShortAddr == "" {
			p.ShortAddr = ShortAddr(p.Address)
		}
		if existing, ok := s.peers[p.Address]; ok {
			if p.InvitedBy == "" {
				p.InvitedBy = existing.InvitedBy
			}
			if p.TransportPub == "" {
				p.TransportPub = existing.TransportPub
			}
			if p.DisplayName == "" {
				p.DisplayName = existing.DisplayName
			}
			if p.MasterPub == "" {
				p.MasterPub = existing.MasterPub
			}
			if !p.IsClaimed {
				p.IsClaimed = existing.IsClaimed
			}
			if p.Status == "" {
				p.Status = existing.Status
			}
			if p.AvatarHash == "" {
				p.AvatarHash = existing.AvatarHash
			}
			if p.Fingerprint == "" {
				p.Fingerprint = existing.Fingerprint
			}
			p.InCall = existing.InCall || p.InCall
			p.HasAudio = existing.HasAudio
			p.HasVideo = existing.HasVideo
			p.IsScreen = existing.IsScreen
			p.IsSpeaking = existing.IsSpeaking
		}
		s.hydratePeerFromProfilesLocked(&p)
		next[p.Address] = p
	}
	s.peers = next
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
	if p.DisplayName == "" {
		if ok && existing.DisplayName != "" {
			p.DisplayName = existing.DisplayName
		} else {
			name := s.resolveDisplayNameLocked(p.PeerAddr, "")
			if name != ShortAddr(p.PeerAddr) {
				p.DisplayName = name
			}
		}
	}
	if !p.HasVideo {
		p.CamFrame = nil
		p.Frame = nil
	} else if ok {
		if p.CamFrame == nil {
			p.CamFrame = existing.CamFrame
		}
		if p.CamFrame == nil && existing.Frame != nil {
			p.CamFrame = existing.Frame
		}
		p.Frame = p.CamFrame
	}
	if !p.IsScreen {
		p.ScreenFrame = nil
		p.ScreenStartedAt = 0
	} else {
		if ok && p.ScreenFrame == nil {
			p.ScreenFrame = existing.ScreenFrame
		}
		if ok && existing.IsScreen && existing.ScreenStartedAt > 0 {
			p.ScreenStartedAt = existing.ScreenStartedAt
		} else if p.ScreenStartedAt == 0 {
			p.ScreenStartedAt = time.Now().UnixMilli()
		}
	}
	s.callParticipants[p.PeerAddr] = p
	s.mu.Unlock()
	s.notify(TopicCallPeers)
}

// UpdateCallParticipantFrame updates the webcam frame for a call peer (alias for UpdateCallParticipantCamFrame).
func (s *AppState) UpdateCallParticipantFrame(peerAddr string, frame image.Image) {
	s.UpdateCallParticipantCamFrame(peerAddr, frame)
}

// UpdateCallParticipantCamFrame sets the latest decoded webcam frame for peerAddr.
func (s *AppState) UpdateCallParticipantCamFrame(peerAddr string, frame image.Image) {
	s.mu.Lock()
	p, ok := s.callParticipants[peerAddr]
	structural := false
	if !ok {
		p = CallParticipant{PeerAddr: peerAddr, ShortAddr: ShortAddr(peerAddr)}
		structural = true
	} else if !p.HasVideo {
		s.mu.Unlock()
		return
	}
	p.CamFrame = frame
	p.Frame = frame
	if frame != nil && !p.HasVideo {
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

// UpdateCallParticipantScreenFrame sets the latest decoded screen-share frame for peerAddr.
func (s *AppState) UpdateCallParticipantScreenFrame(peerAddr string, frame image.Image) {
	s.mu.Lock()
	p, ok := s.callParticipants[peerAddr]
	structural := false
	if !ok {
		p = CallParticipant{PeerAddr: peerAddr, ShortAddr: ShortAddr(peerAddr)}
		structural = true
	} else if !p.IsScreen {
		s.mu.Unlock()
		return
	}
	p.ScreenFrame = frame
	if frame != nil && !p.IsScreen {
		p.IsScreen = true
		if p.ScreenStartedAt == 0 {
			p.ScreenStartedAt = time.Now().UnixMilli()
		}
		structural = true
	}
	s.callParticipants[peerAddr] = p
	s.mu.Unlock()
	if structural {
		s.notify(TopicCallPeers)
		return
	}
	s.notifyVideoFrame("screen:"+peerAddr, frame)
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

// AddRecentRoom prepends a room to the capped recent-rooms history (max 8),
// preserving any previously known human-readable room name or bootstrap key.
func (s *AppState) AddRecentRoom(r RecentRoom) []RecentRoom {
	s.mu.Lock()
	shortID := ShortAddr(r.RoomID)
	for _, existing := range s.recentRooms {
		if existing.RoomID == r.RoomID {
			if (r.Name == "" || r.Name == shortID) && existing.Name != "" && existing.Name != shortID {
				r.Name = existing.Name
			}
			if r.BootstrapKey == "" && existing.BootstrapKey != "" {
				r.BootstrapKey = existing.BootstrapKey
			}
			break
		}
	}
	if r.Name == "" {
		r.Name = shortID
	}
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
