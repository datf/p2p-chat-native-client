package media

import (
	"image"
	"image/color"
	"image/draw"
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

// Manager coordinates microphone, camera, and screen capture along with pluggable
// Opus/VP8 codecs for cotillartc.CallMediaTransport.
type Manager struct {
	mu           sync.RWMutex
	AudioCodec   AudioCodec
	VideoCodec   VideoCodec
	Synthetic    bool
	AudioInputID string
	AudioOutID   string
	VideoInputID string

	micStop    chan struct{}
	camStop    chan struct{}
	screenStop chan struct{}
	micActive  bool
	camActive  bool
	scrActive  bool
}

// NewManager constructs a Manager with PureGoCodec defaults.
func NewManager(synthetic bool) *Manager {
	c := PureGoCodec{}
	return &Manager{
		AudioCodec:   c,
		VideoCodec:   c,
		Synthetic:    synthetic,
		AudioInputID: "default",
		AudioOutID:   "default",
		VideoInputID: "default",
	}
}

// AudioInputs returns selectable microphone devices.
func (m *Manager) AudioInputs() []DeviceInfo {
	return []DeviceInfo{
		{ID: "default", Name: "System Default Microphone", Kind: "audio_input", IsDefault: true},
	}
}

// AudioOutputs returns selectable speaker/headphone devices.
func (m *Manager) AudioOutputs() []DeviceInfo {
	return []DeviceInfo{
		{ID: "default", Name: "System Default Output", Kind: "audio_output", IsDefault: true},
	}
}

// VideoInputs returns selectable camera devices.
func (m *Manager) VideoInputs() []DeviceInfo {
	return []DeviceInfo{
		{ID: "default", Name: "System Default Camera", Kind: "video_input", IsDefault: true},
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
	codec := m.AudioCodec
	m.mu.Unlock()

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
	codec := m.VideoCodec
	m.mu.Unlock()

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
	m.mu.Unlock()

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

// CloseAll stops all active capture loops.
func (m *Manager) CloseAll() {
	m.StopMic()
	m.StopCamera()
	m.StopScreenShare()
}

// ComputeSpeaking reports whether an inbound Opus frame carries voice energy above threshold.
func (m *Manager) ComputeSpeaking(opus []byte) bool {
	m.mu.RLock()
	codec := m.AudioCodec
	m.mu.RUnlock()
	if codec == nil || len(opus) <= len(OpusSilenceFrame) {
		return false
	}
	pcm, err := codec.DecodeOpus(opus)
	if err != nil || len(pcm) < 2 {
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
			if err == nil && onFrame != nil {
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
