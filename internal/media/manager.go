package media

import (
	"errors"
	"image"
	"image/color"
	"image/draw"
	"log"
	"math"
	"sync"
	"time"
)

// DeviceInfo describes an audio or video hardware endpoint.
type DeviceInfo struct {
	ID        string
	Name      string
	Kind      string // "audio_input", "audio_output", "video_input"
	IsDefault bool
}

// Manager coordinates microphone, camera, screen capture, audio playback, hardware tests,
// and pluggable Opus/VP8 codecs for cotillartc.CallMediaTransport.
type Manager struct {
	mu           sync.RWMutex
	AudioCodec   AudioCodec
	VideoCodec   VideoCodec
	Synthetic    bool
	AudioInputID string
	AudioOutID   string
	VideoInputID string

	outputMuted bool
	mutedPeers  map[string]bool

	micStop    chan struct{}
	camStop    chan struct{}
	screenStop chan struct{}
	micActive  bool
	camActive  bool
	scrActive  bool

	micCallback func(opusFrame []byte, isSpeaking bool)
	camCallback func(img image.Image, encoded []byte)

	callPlayer audioPlayer

	audioTestActive bool
	audioTestStop   chan struct{}
	testPlayer      audioPlayer

	videoTestActive bool
	videoTestStop   chan struct{}
}

// ErrScreenShareCancelled is returned when the user dismisses the OS screen picker.
var ErrScreenShareCancelled = errors.New("screen capture request was cancelled")

// NewManager constructs a Manager. When synthetic is true, PureGoCodec and synthetic generators
// are used (safe for headless/CI). When false, native Opus/VP8 codecs and OS hardware are used.
func NewManager(synthetic bool) *Manager {
	return NewManagerWithCodecs(synthetic, !synthetic)
}

// NewManagerWithCodecs constructs a Manager allowing independent selection of synthetic
// capture generators vs. native libopus/libvpx codecs (useful for containerized E2E tests).
func NewManagerWithCodecs(syntheticCapture, nativeCodecs bool) *Manager {
	var ac AudioCodec
	var vc VideoCodec
	if nativeCodecs {
		ac, vc = newNativeCodecs()
	} else {
		c := PureGoCodec{}
		ac, vc = c, c
	}
	return &Manager{
		AudioCodec:   ac,
		VideoCodec:   vc,
		Synthetic:    syntheticCapture,
		AudioInputID: "default",
		AudioOutID:   "default",
		VideoInputID: "default",
		mutedPeers:   make(map[string]bool),
	}
}

// RequestKeyFrame instructs the active video encoder (if supported) to emit an
// intra-coded keyframe on the next encoded frame.
func (m *Manager) RequestKeyFrame() {
	m.mu.RLock()
	vc := m.VideoCodec
	m.mu.RUnlock()
	if kf, ok := vc.(interface{ RequestKeyFrame() }); ok {
		kf.RequestKeyFrame()
	}
}

// AudioInputs returns selectable microphone devices.
func (m *Manager) AudioInputs() []DeviceInfo {
	m.mu.RLock()
	syn := m.Synthetic
	m.mu.RUnlock()
	if syn {
		return []DeviceInfo{
			{ID: "default", Name: "System Default Microphone", Kind: "audio_input", IsDefault: true},
		}
	}
	return hwAudioInputs()
}

// AudioOutputs returns selectable speaker/headphone devices.
func (m *Manager) AudioOutputs() []DeviceInfo {
	m.mu.RLock()
	syn := m.Synthetic
	m.mu.RUnlock()
	if syn {
		return []DeviceInfo{
			{ID: "default", Name: "System Default Output", Kind: "audio_output", IsDefault: true},
		}
	}
	return hwAudioOutputs()
}

// VideoInputs returns selectable camera devices.
func (m *Manager) VideoInputs() []DeviceInfo {
	m.mu.RLock()
	syn := m.Synthetic
	m.mu.RUnlock()
	if syn {
		return []DeviceInfo{
			{ID: "default", Name: "System Default Camera", Kind: "video_input", IsDefault: true},
		}
	}
	return hwVideoInputs()
}

// SetAudioInputDevice updates the active microphone ID and hot-swaps capture if running.
func (m *Manager) SetAudioInputDevice(id string) error {
	if id == "" {
		id = "default"
	}
	m.mu.Lock()
	changed := m.AudioInputID != id
	m.AudioInputID = id
	active := m.micActive
	cb := m.micCallback
	m.mu.Unlock()

	if changed && active {
		m.StopMic()
		return m.StartMic(cb)
	}
	return nil
}

// SetAudioOutputDevice updates the active speaker ID and hot-swaps playback if running.
func (m *Manager) SetAudioOutputDevice(id string) error {
	if id == "" {
		id = "default"
	}
	m.mu.Lock()
	changed := m.AudioOutID != id
	m.AudioOutID = id
	oldCall := m.callPlayer
	oldTest := m.testPlayer
	syn := m.Synthetic
	if changed {
		m.callPlayer = nil
		m.testPlayer = nil
	}
	m.mu.Unlock()

	if !changed {
		return nil
	}
	if oldCall != nil {
		_ = oldCall.Close()
		if !syn {
			if np, err := newAudioPlayer(id); err == nil {
				m.mu.Lock()
				m.callPlayer = np
				m.mu.Unlock()
			}
		}
	}
	if oldTest != nil {
		_ = oldTest.Close()
		if !syn {
			if np, err := newAudioPlayer(id); err == nil {
				m.mu.Lock()
				m.testPlayer = np
				m.mu.Unlock()
			}
		}
	}
	return nil
}

// SetVideoInputDevice updates the active camera ID and hot-swaps capture if running.
func (m *Manager) SetVideoInputDevice(id string) error {
	if id == "" {
		id = "default"
	}
	m.mu.Lock()
	changed := m.VideoInputID != id
	m.VideoInputID = id
	active := m.camActive
	cb := m.camCallback
	m.mu.Unlock()

	if changed && active {
		m.StopCamera()
		return m.StartCamera(cb)
	}
	return nil
}

// SetOutputMuted mutes or unmutes all inbound call audio playback.
func (m *Manager) SetOutputMuted(muted bool) {
	m.mu.Lock()
	m.outputMuted = muted
	m.mu.Unlock()
}

// IsOutputMuted reports whether call speaker output is muted.
func (m *Manager) IsOutputMuted() bool {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.outputMuted
}

// SetPeerMuted mutes or unmutes audio playback for a specific peer address.
func (m *Manager) SetPeerMuted(peerID string, muted bool) {
	m.mu.Lock()
	if m.mutedPeers == nil {
		m.mutedPeers = make(map[string]bool)
	}
	if muted {
		m.mutedPeers[peerID] = true
	} else {
		delete(m.mutedPeers, peerID)
	}
	m.mu.Unlock()
}

// IsPeerMuted reports whether audio from peerID is locally muted.
func (m *Manager) IsPeerMuted(peerID string) bool {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.mutedPeers[peerID]
}

// PlayAudio writes decoded 48kHz mono S16LE PCM to the active audio output device.
func (m *Manager) PlayAudio(peerID string, pcm []byte) {
	if len(pcm) == 0 {
		return
	}
	m.mu.Lock()
	if m.Synthetic || m.outputMuted || m.mutedPeers[peerID] {
		m.mu.Unlock()
		return
	}
	player := m.callPlayer
	outID := m.AudioOutID
	if player == nil {
		p, err := newAudioPlayer(outID)
		if err != nil {
			m.mu.Unlock()
			return
		}
		m.callPlayer = p
		player = p
	}
	m.mu.Unlock()
	_, _ = player.Write(pcm)
}

// StopPlayback closes the active call audio output device.
func (m *Manager) StopPlayback() {
	m.mu.Lock()
	p := m.callPlayer
	m.callPlayer = nil
	m.mu.Unlock()
	if p != nil {
		_ = p.Close()
	}
}

// StartMic begins capturing 20ms audio frames, encoding via AudioCodec, and invoking onPacket.
func (m *Manager) StartMic(onPacket func(opusFrame []byte, isSpeaking bool)) error {
	m.mu.Lock()
	if m.micActive {
		m.mu.Unlock()
		return nil
	}
	stopCh := make(chan struct{})
	m.micStop = stopCh
	m.micActive = true
	m.micCallback = onPacket
	codec := m.AudioCodec
	syn := m.Synthetic
	devID := m.AudioInputID
	m.mu.Unlock()

	if !syn {
		err := hwStartMic(devID, stopCh, func(pcm []byte, rms float64) {
			speaking := rms > 500.0
			pkt, encErr := codec.EncodePCM(pcm)
			if encErr == nil && onPacket != nil {
				onPacket(pkt, speaking)
			}
		})
		if err == nil {
			return nil
		}
		log.Printf("[media] hardware mic unavailable (%v), using synthetic fallback", err)
	}

	go func() {
		ticker := time.NewTicker(20 * time.Millisecond)
		defer ticker.Stop()
		tick := 0
		for {
			select {
			case <-stopCh:
				return
			case <-ticker.C:
				tick++
				speaking := tick%100 < 30
				pcm := make([]byte, 160)
				if speaking {
					for i := 0; i < len(pcm)-1; i += 2 {
						v := int16(1800 * math.Sin(float64(tick+i)*0.2))
						pcm[i] = byte(v)
						pcm[i+1] = byte(v >> 8)
					}
				}
				pkt, err := codec.EncodePCM(pcm)
				if err == nil && onPacket != nil {
					onPacket(pkt, speaking)
				}
			}
		}
	}()
	return nil
}

// StopMic halts microphone capture.
func (m *Manager) StopMic() {
	m.mu.Lock()
	if !m.micActive {
		m.mu.Unlock()
		return
	}
	m.micActive = false
	close(m.micStop)
	m.micStop = nil
	m.mu.Unlock()
}

// StartCamera begins capturing video frames, encoding via VideoCodec, and invoking onFrame.
func (m *Manager) StartCamera(onFrame func(img image.Image, encoded []byte)) error {
	m.mu.Lock()
	if m.camActive {
		m.mu.Unlock()
		return nil
	}
	stopCh := make(chan struct{})
	m.camStop = stopCh
	m.camActive = true
	m.camCallback = onFrame
	codec := m.VideoCodec
	syn := m.Synthetic
	devID := m.VideoInputID
	m.mu.Unlock()
	m.RequestKeyFrame()

	if !syn {
		err := hwStartCamera(devID, stopCh, func(img image.Image) {
			enc, encErr := codec.EncodeImage(img)
			if encErr == nil && len(enc) > 0 && onFrame != nil {
				onFrame(img, enc)
			}
		})
		if err == nil {
			return nil
		}
		log.Printf("[media] hardware camera unavailable (%v), using synthetic fallback", err)
	}

	go m.runSyntheticVideo(stopCh, 100*time.Millisecond, color.RGBA{R: 0x3b, G: 0x82, B: 0xf6, A: 0xff}, codec, onFrame)
	return nil
}

// StopCamera halts camera capture.
func (m *Manager) StopCamera() {
	m.mu.Lock()
	if !m.camActive {
		m.mu.Unlock()
		return
	}
	m.camActive = false
	close(m.camStop)
	m.camStop = nil
	m.mu.Unlock()
}

// StartScreenShare begins capturing screen frames.
func (m *Manager) StartScreenShare(onFrame func(img image.Image, encoded []byte)) error {
	m.mu.Lock()
	if m.scrActive {
		m.mu.Unlock()
		return nil
	}
	stopCh := make(chan struct{})
	m.screenStop = stopCh
	m.scrActive = true
	codec := m.VideoCodec
	syn := m.Synthetic
	m.mu.Unlock()
	m.RequestKeyFrame()

	if !syn {
		err := hwStartScreen(stopCh, func(img image.Image) {
			enc, encErr := codec.EncodeImage(img)
			if encErr == nil && len(enc) > 0 && onFrame != nil {
				onFrame(img, enc)
			}
		})
		if err == nil {
			return nil
		}
		if errors.Is(err, ErrScreenShareCancelled) {
			m.StopScreenShare()
			return err
		}
		log.Printf("[media] hardware screen share unavailable (%v), using synthetic fallback", err)
	}

	go m.runSyntheticVideo(stopCh, 120*time.Millisecond, color.RGBA{R: 0x22, G: 0xc5, B: 0x5e, A: 0xff}, codec, onFrame)
	return nil
}

// StopScreenShare halts screen capture.
func (m *Manager) StopScreenShare() {
	m.mu.Lock()
	if !m.scrActive {
		m.mu.Unlock()
		return
	}
	m.scrActive = false
	close(m.screenStop)
	m.screenStop = nil
	m.mu.Unlock()
}

// StartAudioTest runs a delayed microphone-to-speaker loopback test and reports normalized RMS [0..1].
func (m *Manager) StartAudioTest(delay time.Duration, onLevel func(level float64)) error {
	m.StopAudioTest()
	if delay <= 0 {
		delay = time.Second
	}

	m.mu.Lock()
	stopCh := make(chan struct{})
	m.audioTestStop = stopCh
	m.audioTestActive = true
	syn := m.Synthetic
	inID := m.AudioInputID
	outID := m.AudioOutID
	m.mu.Unlock()

	var player audioPlayer
	if !syn {
		if p, err := newAudioPlayer(outID); err == nil {
			m.mu.Lock()
			m.testPlayer = p
			m.mu.Unlock()
			player = p
		}
	}

	type delayedChunk struct {
		playAt time.Time
		pcm    []byte
	}
	queue := make(chan delayedChunk, 256)

	go func() {
		for {
			select {
			case <-stopCh:
				return
			case item := <-queue:
				wait := time.Until(item.playAt)
				if wait > 0 {
					select {
					case <-stopCh:
						return
					case <-time.After(wait):
					}
				}
				m.mu.RLock()
				tp := m.testPlayer
				m.mu.RUnlock()
				if tp == nil {
					tp = player
				}
				if tp != nil {
					_, _ = tp.Write(item.pcm)
				}
			}
		}
	}()

	if !syn {
		err := hwStartMic(inID, stopCh, func(pcm []byte, rms float64) {
			if onLevel != nil {
				level := math.Min(1.0, rms/8000.0)
				onLevel(level)
			}
			cp := append([]byte(nil), pcm...)
			select {
			case queue <- delayedChunk{playAt: time.Now().Add(delay), pcm: cp}:
			default:
			}
		})
		if err == nil {
			return nil
		}
		log.Printf("[media] audio test mic fallback: %v", err)
	}

	go func() {
		ticker := time.NewTicker(40 * time.Millisecond)
		defer ticker.Stop()
		tick := 0
		for {
			select {
			case <-stopCh:
				return
			case <-ticker.C:
				tick++
				if onLevel != nil {
					onLevel(0.2 + 0.5*math.Abs(math.Sin(float64(tick)*0.25)))
				}
			}
		}
	}()
	return nil
}

// StopAudioTest halts the Settings audio loopback test.
func (m *Manager) StopAudioTest() {
	m.mu.Lock()
	if !m.audioTestActive {
		m.mu.Unlock()
		return
	}
	m.audioTestActive = false
	close(m.audioTestStop)
	m.audioTestStop = nil
	tp := m.testPlayer
	m.testPlayer = nil
	m.mu.Unlock()
	if tp != nil {
		_ = tp.Close()
	}
}

// StartVideoTest starts a live camera preview loop for Settings without transmitting over WebRTC.
func (m *Manager) StartVideoTest(onFrame func(image.Image)) error {
	m.StopVideoTest()

	m.mu.Lock()
	stopCh := make(chan struct{})
	m.videoTestStop = stopCh
	m.videoTestActive = true
	syn := m.Synthetic
	devID := m.VideoInputID
	m.mu.Unlock()

	if !syn {
		if err := hwStartCamera(devID, stopCh, onFrame); err == nil {
			return nil
		}
	}

	go func() {
		ticker := time.NewTicker(100 * time.Millisecond)
		defer ticker.Stop()
		tick := 0
		for {
			select {
			case <-stopCh:
				return
			case <-ticker.C:
				tick++
				if onFrame != nil {
					onFrame(generateTestPattern(320, 200, tick, color.RGBA{R: 0x63, G: 0x66, B: 0xf1, A: 0xff}))
				}
			}
		}
	}()
	return nil
}

// StopVideoTest halts the Settings live camera preview.
func (m *Manager) StopVideoTest() {
	m.mu.Lock()
	if !m.videoTestActive {
		m.mu.Unlock()
		return
	}
	m.videoTestActive = false
	close(m.videoTestStop)
	m.videoTestStop = nil
	m.mu.Unlock()
}

// StopTests halts any active audio or video Settings self-tests.
func (m *Manager) StopTests() {
	m.StopAudioTest()
	m.StopVideoTest()
}

// CloseAll stops all active capture loops, self-tests, and audio playback.
func (m *Manager) CloseAll() {
	m.StopTests()
	m.StopMic()
	m.StopCamera()
	m.StopScreenShare()
	m.StopPlayback()
}

// DecodeAudio decodes an inbound Opus frame to 48kHz mono S16LE PCM.
func (m *Manager) DecodeAudio(opus []byte) ([]byte, error) {
	m.mu.RLock()
	codec := m.AudioCodec
	m.mu.RUnlock()
	if codec == nil || len(opus) <= len(OpusSilenceFrame) {
		return nil, nil
	}
	return codec.DecodeOpus(opus)
}

// ComputeSpeaking reports whether an inbound Opus frame carries voice energy above threshold.
func (m *Manager) ComputeSpeaking(opus []byte) bool {
	pcm, err := m.DecodeAudio(opus)
	if err != nil || len(pcm) < 2 {
		return false
	}
	return computePCMSpeaking(pcm)
}

// ComputePCMSpeaking reports whether decoded S16LE PCM carries voice energy above threshold.
func ComputePCMSpeaking(pcm []byte) bool {
	return computePCMSpeaking(pcm)
}

func computePCMSpeaking(pcm []byte) bool {
	if len(pcm) < 2 {
		return false
	}
	var sumSq float64
	samples := len(pcm) / 2
	for i := 0; i < len(pcm)-1; i += 2 {
		v := float64(int16(pcm[i]) | int16(pcm[i+1])<<8)
		sumSq += v * v
	}
	return math.Sqrt(sumSq/float64(samples)) > 400.0
}

func (m *Manager) runSyntheticVideo(stopCh <-chan struct{}, interval time.Duration, accent color.RGBA, codec VideoCodec, onFrame func(image.Image, []byte)) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	tick := 0
	for {
		select {
		case <-stopCh:
			return
		case <-ticker.C:
			tick++
			img := generateTestPattern(320, 200, tick, accent)
			enc, err := codec.EncodeImage(img)
			if err == nil && len(enc) > 0 && onFrame != nil {
				onFrame(img, enc)
			}
		}
	}
}

func generateTestPattern(w, h, tick int, accent color.RGBA) image.Image {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	bg := color.RGBA{R: 0x16, G: 0x18, B: 0x20, A: 0xff}
	draw.Draw(img, img.Bounds(), &image.Uniform{C: bg}, image.Point{}, draw.Src)
	barX := (tick * 10) % (w - 50)
	bar := image.Rect(barX, h-18, barX+50, h-10)
	draw.Draw(img, bar, &image.Uniform{C: accent}, image.Point{}, draw.Src)
	return img
}
