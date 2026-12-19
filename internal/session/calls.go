package session

import (
	"encoding/base64"
	"errors"
	"fmt"
	"image"
	"time"

	cot "github.com/datf/cotilla-protocol/pkg/cotilla"
	"github.com/datf/cotilla-protocol/pkg/cotillartc"
	"github.com/datf/p2p-chat-native-client/internal/media"
	"github.com/datf/p2p-chat-native-client/internal/store"
)

// JoinCall activates a scoped secondary WebRTC A/V call with RFC 9605 SFrame encryption.
// For group calls pass scopeID="" or the group roomID with isDM=false.
// For 1:1 DM calls pass the DM peer address or DM roomID with isDM=true.
func (m *Manager) JoinCall(scopeOrPeer string, isDM bool, opts cot.CallOptions) error {
	return m.JoinCallWithOptions(scopeOrPeer, isDM, opts, true)
}

func (m *Manager) selfCallAddr(scopeID string, isDM bool) string {
	m.mu.RLock()
	node := m.node
	id := m.id
	m.mu.RUnlock()
	if !isDM && node != nil && scopeID != "" {
		if sc, ok := any(node).(interface{ ChannelSessionAddress(string) string }); ok {
			if sess := sc.ChannelSessionAddress(scopeID); sess != "" {
				return sess
			}
		}
	}
	if id != nil {
		return id.Address()
	}
	return ""
}

// JoinCallWithOptions activates a scoped secondary WebRTC A/V call with optional local capture.
func (m *Manager) JoinCallWithOptions(scopeOrPeer string, isDM bool, opts cot.CallOptions, autoCapture bool) error {
	m.mu.RLock()
	node := m.node
	mediaTr := m.mediaTr
	roomID := m.roomID
	id := m.id
	dm, hasDM := m.dmByPeer[scopeOrPeer]
	m.mu.RUnlock()

	if node == nil || mediaTr == nil || id == nil {
		return errors.New("not connected to a room")
	}

	scopeID := scopeOrPeer
	if isDM {
		if hasDM {
			scopeID = dm.RoomID
		}
	} else if scopeID == "" || scopeID == "main" {
		scopeID = roomID
	}

	bundle, err := node.JoinCall(scopeID, isDM, opts)
	if err != nil {
		return err
	}

	m.mu.Lock()
	m.activeCallID = scopeID
	m.activeCallDM = isDM
	m.mu.Unlock()

	_ = m.state.CallJoined.Set(true)
	_ = m.state.CallIsDM.Set(isDM)
	_ = m.state.CallScopeID.Set(scopeID)
	_ = m.state.CallEpoch.Set(int(bundle.Epoch))
	_ = m.state.MicEnabled.Set(opts.Audio)
	_ = m.state.CamEnabled.Set(opts.Video)
	_ = m.state.ScreenEnabled.Set(opts.Screen)

	selfCall := m.selfCallAddr(scopeID, isDM)
	m.state.ClearCallParticipants()
	m.state.UpsertCallParticipant(store.CallParticipant{
		PeerAddr:    selfCall,
		ShortAddr:   store.ShortAddr(selfCall),
		DisplayName: m.state.ResolveDisplayName(selfCall, ""),
		IsLocal:     true,
		HasAudio:    opts.Audio,
		HasVideo:    opts.Video,
		IsScreen:    opts.Screen,
	})
	for _, p := range node.ActiveCallPeers(scopeID) {
		if p.Address == selfCall || p.Address == id.Address() {
			continue
		}
		m.state.UpsertCallParticipant(store.CallParticipant{
			PeerAddr:    p.Address,
			ShortAddr:   store.ShortAddr(p.Address),
			DisplayName: m.state.ResolveDisplayName(p.Address, ""),
			HasAudio:    p.Audio,
			HasVideo:    p.Video,
			IsScreen:    p.Screen,
		})
	}

	mediaTr.InitiateCallPeers(scopeID, node.ActiveCallPeers(scopeID))
	if autoCapture {
		m.syncLocalCapture(scopeID, opts)
	}
	m.startCallTicker()
	return nil
}

// LeaveCall ends the active secondary WebRTC call and releases media capture loops.
func (m *Manager) LeaveCall() error {
	m.stopCallTicker()
	m.med.CloseAll()

	m.mu.Lock()
	scopeID := m.activeCallID
	node := m.node
	mediaTr := m.mediaTr
	m.activeCallID = ""
	m.activeCallDM = false
	m.mu.Unlock()

	if scopeID != "" && node != nil {
		_ = node.LeaveCall(scopeID)
	}
	if scopeID != "" && mediaTr != nil {
		mediaTr.CloseScope(scopeID)
	}

	_ = m.state.CallJoined.Set(false)
	_ = m.state.CallIsDM.Set(false)
	_ = m.state.CallScopeID.Set("")
	_ = m.state.MicEnabled.Set(false)
	_ = m.state.CamEnabled.Set(false)
	_ = m.state.ScreenEnabled.Set(false)
	_ = m.state.CallDuration.Set("00:00")
	m.state.ClearCallParticipants()
	return nil
}

// ToggleMic toggles local microphone capture and broadcasts updated call options.
func (m *Manager) ToggleMic() error {
	mic, _ := m.state.MicEnabled.Get()
	cam, _ := m.state.CamEnabled.Get()
	scr, _ := m.state.ScreenEnabled.Get()
	return m.updateCallMedia(cot.CallOptions{Audio: !mic, Video: cam, Screen: scr})
}

// ToggleCam toggles local camera capture and broadcasts updated call options.
func (m *Manager) ToggleCam() error {
	mic, _ := m.state.MicEnabled.Get()
	cam, _ := m.state.CamEnabled.Get()
	scr, _ := m.state.ScreenEnabled.Get()
	return m.updateCallMedia(cot.CallOptions{Audio: mic, Video: !cam, Screen: scr})
}

// ToggleScreen toggles local screen capture and broadcasts updated call options.
func (m *Manager) ToggleScreen() error {
	mic, _ := m.state.MicEnabled.Get()
	cam, _ := m.state.CamEnabled.Get()
	scr, _ := m.state.ScreenEnabled.Get()
	return m.updateCallMedia(cot.CallOptions{Audio: mic, Video: cam, Screen: !scr})
}

// SwitchScreen stops the active screen share and re-opens the OS screen/window picker
// without leaving the call or interrupting audio/camera streams.
func (m *Manager) SwitchScreen() error {
	m.mu.RLock()
	scopeID := m.activeCallID
	isDM := m.activeCallDM
	node := m.node
	mediaTr := m.mediaTr
	id := m.id
	m.mu.RUnlock()
	if scopeID == "" || node == nil || id == nil {
		return errors.New("not in an active call")
	}
	scr, _ := m.state.ScreenEnabled.Get()
	if !scr {
		return m.ToggleScreen()
	}

	mic, _ := m.state.MicEnabled.Get()
	cam, _ := m.state.CamEnabled.Get()
	selfCall := m.selfCallAddr(scopeID, isDM)

	m.med.StopScreenShare()
	if err := m.startLocalScreenCapture(scopeID, mediaTr, selfCall); err != nil {
		_ = m.state.ScreenEnabled.Set(false)
		m.state.UpsertCallParticipant(store.CallParticipant{
			PeerAddr:    selfCall,
			ShortAddr:   store.ShortAddr(selfCall),
			DisplayName: m.state.ResolveDisplayName(selfCall, ""),
			IsLocal:     true,
			HasAudio:    mic,
			HasVideo:    cam,
			IsScreen:    false,
		})
		_ = node.UpdateCallOptions(scopeID, cot.CallOptions{Audio: mic, Video: cam, Screen: false})
		return err
	}
	return nil
}

// SetCallOptions updates active call mic/cam/screen states atomically.
func (m *Manager) SetCallOptions(opts cot.CallOptions) error {
	return m.updateCallMedia(opts)
}

func (m *Manager) updateCallMedia(opts cot.CallOptions) error {
	m.mu.RLock()
	scopeID := m.activeCallID
	isDM := m.activeCallDM
	node := m.node
	mediaTr := m.mediaTr
	id := m.id
	m.mu.RUnlock()
	if scopeID == "" || node == nil || id == nil {
		return errors.New("not in an active call")
	}
	selfCall := m.selfCallAddr(scopeID, isDM)

	// Mark local participant IsScreen=true right before starting capture so the very first
	// captured frame (e.g. static PipeWire window) is not dropped by UpdateCallParticipantScreenFrame;
	// roll back cleanly if the user cancels the OS screen picker.
	prevScreen, _ := m.state.ScreenEnabled.Get()
	prevAudio, _ := m.state.MicEnabled.Get()
	prevVideo, _ := m.state.CamEnabled.Get()
	if opts.Screen && !prevScreen {
		m.state.UpsertCallParticipant(store.CallParticipant{
			PeerAddr:    selfCall,
			ShortAddr:   store.ShortAddr(selfCall),
			DisplayName: m.state.ResolveDisplayName(selfCall, ""),
			IsLocal:     true,
			HasAudio:    prevAudio,
			HasVideo:    prevVideo,
			IsScreen:    true,
		})
		if err := m.startLocalScreenCapture(scopeID, mediaTr, selfCall); err != nil {
			m.state.UpsertCallParticipant(store.CallParticipant{
				PeerAddr:    selfCall,
				ShortAddr:   store.ShortAddr(selfCall),
				DisplayName: m.state.ResolveDisplayName(selfCall, ""),
				IsLocal:     true,
				HasAudio:    prevAudio,
				HasVideo:    prevVideo,
				IsScreen:    false,
			})
			return err
		}
		// Guard against the user leaving the call while the OS picker was open.
		m.mu.RLock()
		stillActive := m.activeCallID == scopeID && m.node == node
		m.mu.RUnlock()
		if !stillActive {
			m.med.StopScreenShare()
			return errors.New("call ended while selecting screen")
		}
	}

	if err := node.UpdateCallOptions(scopeID, opts); err != nil {
		if opts.Screen && !prevScreen {
			m.med.StopScreenShare()
			m.state.UpsertCallParticipant(store.CallParticipant{
				PeerAddr:    selfCall,
				ShortAddr:   store.ShortAddr(selfCall),
				DisplayName: m.state.ResolveDisplayName(selfCall, ""),
				IsLocal:     true,
				HasAudio:    prevAudio,
				HasVideo:    prevVideo,
				IsScreen:    false,
			})
		}
		return err
	}
	_ = m.state.MicEnabled.Set(opts.Audio)
	_ = m.state.CamEnabled.Set(opts.Video)
	_ = m.state.ScreenEnabled.Set(opts.Screen)
	m.state.UpsertCallParticipant(store.CallParticipant{
		PeerAddr:    selfCall,
		ShortAddr:   store.ShortAddr(selfCall),
		DisplayName: m.state.ResolveDisplayName(selfCall, ""),
		IsLocal:     true,
		HasAudio:    opts.Audio,
		HasVideo:    opts.Video,
		IsScreen:    opts.Screen,
	})
	m.syncLocalCapture(scopeID, opts)
	return nil
}

func (m *Manager) startLocalScreenCapture(scopeID string, mediaTr *cotillartc.CallMediaTransport, selfAddr string) error {
	if mediaTr == nil {
		return nil
	}
	var lastFrameAt time.Time
	return m.med.StartScreenShare(func(img image.Image, encoded []byte) {
		dur := nextVideoFrameDuration(&lastFrameAt)
		if sw, ok := any(mediaTr).(interface {
			WriteScreenFrame(string, []byte, time.Duration) error
		}); ok {
			_ = sw.WriteScreenFrame(scopeID, encoded, dur)
		} else {
			_ = mediaTr.WriteVideoFrame(scopeID, encoded, dur)
		}
		if selfAddr != "" && img != nil {
			m.state.UpdateCallParticipantScreenFrame(selfAddr, img)
		}
	})
}

func (m *Manager) syncLocalCapture(scopeID string, opts cot.CallOptions) {
	m.mu.RLock()
	mediaTr := m.mediaTr
	isDM := m.activeCallDM
	m.mu.RUnlock()
	if mediaTr == nil {
		return
	}
	selfAddr := m.selfCallAddr(scopeID, isDM)
	if opts.Audio {
		_ = m.med.StartMic(func(opus []byte, speaking bool) {
			_ = mediaTr.WriteAudioFrame(scopeID, opus, 20*time.Millisecond)
			if selfAddr != "" {
				m.state.SetCallParticipantSpeaking(selfAddr, speaking)
			}
		})
	} else {
		m.med.StopMic()
	}
	if opts.Video {
		var lastFrameAt time.Time
		_ = m.med.StartCamera(func(img image.Image, encoded []byte) {
			dur := nextVideoFrameDuration(&lastFrameAt)
			_ = mediaTr.WriteVideoFrame(scopeID, encoded, dur)
			if selfAddr != "" && img != nil {
				m.state.UpdateCallParticipantCamFrame(selfAddr, img)
			}
		})
	} else {
		m.med.StopCamera()
	}
	if opts.Screen {
		_ = m.startLocalScreenCapture(scopeID, mediaTr, selfAddr)
	} else {
		m.med.StopScreenShare()
	}
}

func nextVideoFrameDuration(last *time.Time) time.Duration {
	now := time.Now()
	if last.IsZero() {
		*last = now
		return 66 * time.Millisecond
	}
	dur := now.Sub(*last)
	*last = now
	if dur < 16*time.Millisecond {
		return 16 * time.Millisecond
	}
	if dur > 200*time.Millisecond {
		return 200 * time.Millisecond
	}
	return dur
}

func (m *Manager) handleCallPresence(scopeID string, isDM bool, from string, payload *cot.CallPresencePayload) {
	if payload == nil {
		return
	}
	m.mu.RLock()
	activeScope := m.activeCallID
	id := m.id
	m.mu.RUnlock()
	if activeScope != scopeID {
		return
	}
	selfCall := m.selfCallAddr(scopeID, isDM)
	if from == "" || from == selfCall || (id != nil && from == id.Address()) {
		return
	}
	if payload.Action == "leave" {
		m.state.RemoveCallParticipant(from)
		m.med.RemovePeerMedia(from)
		m.med.RemovePeerMedia("screen:" + from)
		return
	}
	m.state.UpsertCallParticipant(store.CallParticipant{
		PeerAddr:    from,
		ShortAddr:   store.ShortAddr(from),
		DisplayName: m.state.ResolveDisplayName(from, ""),
		HasAudio:    payload.Audio,
		HasVideo:    payload.Video,
		IsScreen:    payload.Screen,
	})
}

func (m *Manager) handleSFrameKeysUpdated(scopeID string, isDM bool, bundle *cot.SFrameKeyBundle) {
	if bundle == nil {
		return
	}
	m.mu.RLock()
	activeScope := m.activeCallID
	m.mu.RUnlock()
	if activeScope == scopeID {
		_ = m.state.CallEpoch.Set(int(bundle.Epoch))
	}
}

func (m *Manager) handleCallPeerClosed(scopeID, peerAddr string) {
	m.mu.RLock()
	activeScope := m.activeCallID
	m.mu.RUnlock()
	if activeScope != scopeID {
		return
	}
	if peerAddr == "" {
		m.state.ClearCallParticipants()
		return
	}
	m.state.RemoveCallParticipant(peerAddr)
	m.med.RemovePeerMedia(peerAddr)
	m.med.RemovePeerMedia("screen:" + peerAddr)
}

func (m *Manager) handleInboundMediaFrame(scopeID, fromPeer, mediaKind string, kid uint64, plaintext []byte) {
	var activeScope string
	if m.recordCallFrames.Load() {
		rec := store.ReceivedCallFrame{
			ScopeID:    scopeID,
			From:       fromPeer,
			MediaKind:  mediaKind,
			KID:        kid,
			PayloadB64: base64.StdEncoding.EncodeToString(plaintext),
			Size:       len(plaintext),
			Timestamp:  time.Now().UnixMilli(),
		}
		m.mu.Lock()
		if m.callFrames == nil {
			m.callFrames = make(map[string][]store.ReceivedCallFrame)
		}
		buf := append(m.callFrames[scopeID], rec)
		if len(buf) > maxBufferedCallFrames {
			buf = buf[len(buf)-maxBufferedCallFrames:]
		}
		m.callFrames[scopeID] = buf
		activeScope = m.activeCallID
		m.mu.Unlock()
	} else {
		m.mu.RLock()
		activeScope = m.activeCallID
		m.mu.RUnlock()
	}
	if activeScope != scopeID {
		return
	}
	switch mediaKind {
	case cotillartc.MediaKindAudio:
		pcm, err := m.med.DecodeAudioForPeer(fromPeer, plaintext)
		speaking := false
		if err == nil && len(pcm) > 0 {
			speaking = media.ComputePCMSpeaking(pcm)
			m.med.PlayAudio(fromPeer, pcm)
		} else {
			speaking = m.med.ComputeSpeaking(plaintext)
		}
		m.state.SetCallParticipantSpeaking(fromPeer, speaking)
	case cotillartc.MediaKindVideo:
		if img, err := m.med.DecodeVP8ForPeer(fromPeer, plaintext); err == nil && img != nil {
			m.state.UpdateCallParticipantCamFrame(fromPeer, img)
		}
	case "screen":
		if img, err := m.med.DecodeVP8ForPeer("screen:"+fromPeer, plaintext); err == nil && img != nil {
			m.state.UpdateCallParticipantScreenFrame(fromPeer, img)
		}
	}
}

func (m *Manager) startCallTicker() {
	m.stopCallTicker()
	stopCh := make(chan struct{})
	started := time.Now()
	m.mu.Lock()
	m.callStopCh = stopCh
	m.callStarted = started
	m.mu.Unlock()

	go func() {
		ticker := time.NewTicker(time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-stopCh:
				return
			case <-ticker.C:
				elapsed := time.Since(started)
				mins := int(elapsed.Minutes())
				secs := int(elapsed.Seconds()) % 60
				_ = m.state.CallDuration.Set(fmt.Sprintf("%02d:%02d", mins, secs))
			}
		}
	}()
}

func (m *Manager) stopCallTicker() {
	m.mu.Lock()
	ch := m.callStopCh
	m.callStopCh = nil
	m.mu.Unlock()
	if ch != nil {
		close(ch)
	}
}

// WriteTestAudioFrame writes an explicit Opus frame to the active call scope (useful in tests).
func (m *Manager) WriteTestAudioFrame(frame []byte) error {
	return m.WriteTestFrameForScope("", cotillartc.MediaKindAudio, frame)
}

// WriteTestVideoFrame writes an explicit VP8 frame to the active call scope (useful in tests).
func (m *Manager) WriteTestVideoFrame(frame []byte) error {
	return m.WriteTestFrameForScope("", cotillartc.MediaKindVideo, frame)
}

// WriteTestFrameForScope writes an explicit SFrame-encrypted media frame to scopeID (or activeCallID if empty).
func (m *Manager) WriteTestFrameForScope(scopeID, kind string, frame []byte) error {
	m.mu.RLock()
	if scopeID == "" {
		scopeID = m.activeCallID
	}
	mediaTr := m.mediaTr
	m.mu.RUnlock()
	if scopeID == "" || mediaTr == nil {
		return errors.New("not in an active call")
	}
	if kind == cotillartc.MediaKindVideo {
		return mediaTr.WriteVideoFrame(scopeID, frame, 33*time.Millisecond)
	}
	if len(frame) == 0 {
		frame = media.OpusSilenceFrame
	}
	return mediaTr.WriteAudioFrame(scopeID, frame, 20*time.Millisecond)
}

// LeaveCallScope leaves a specific call scope (group or DM) without touching unrelated scopes.
func (m *Manager) LeaveCallScope(scopeID string) error {
	m.mu.RLock()
	activeID := m.activeCallID
	node := m.node
	mediaTr := m.mediaTr
	m.mu.RUnlock()
	if scopeID == "" || scopeID == activeID {
		return m.LeaveCall()
	}
	if node != nil {
		_ = node.LeaveCall(scopeID)
	}
	if mediaTr != nil {
		mediaTr.CloseScope(scopeID)
	}
	return nil
}
