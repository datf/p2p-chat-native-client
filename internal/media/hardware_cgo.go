//go:build cgo && !nocgo

package media

import (
	"encoding/hex"
	"fmt"
	"image"
	"io"
	"log"
	"math"
	"strings"
	"sync"

	"github.com/gen2brain/malgo"
	"github.com/pion/mediadevices"
	"github.com/pion/mediadevices/pkg/driver"
	"github.com/pion/mediadevices/pkg/prop"

	_ "github.com/pion/mediadevices/pkg/driver/camera"
	_ "github.com/pion/mediadevices/pkg/driver/microphone"
)

type audioPlayer interface {
	Write(pcm []byte) (int, error)
	WritePeer(peerID string, pcm []byte) error
	SetPeerGain(peerID string, gain float64)
	SetOutputMuted(muted bool)
	RemovePeer(peerID string)
	Close() error
}

func hwAudioInputs() []DeviceInfo {
	out := []DeviceInfo{
		{ID: "default", Name: "System Default Microphone", Kind: "audio_input", IsDefault: true},
	}
	devs := mediadevices.EnumerateDevices()
	seen := map[string]bool{"default": true}
	idx := 1
	for _, d := range devs {
		if d.Kind != mediadevices.AudioInput || d.DeviceID == "" || seen[d.DeviceID] {
			continue
		}
		if isAudioOutputEndpoint(d.Label, d.DeviceID) {
			continue
		}
		seen[d.DeviceID] = true
		name := cleanDeviceLabel(d.Label, d.DeviceID)
		if name == "" {
			name = fmt.Sprintf("Microphone %d", idx)
		}
		idx++
		out = append(out, DeviceInfo{ID: d.DeviceID, Name: name, Kind: "audio_input"})
	}
	return out
}

func hwAudioOutputs() []DeviceInfo {
	out := []DeviceInfo{
		{ID: "default", Name: "System Default Output", Kind: "audio_output", IsDefault: true},
	}
	ctx, err := malgo.InitContext(nil, malgo.ContextConfig{}, nil)
	if err != nil {
		return out
	}
	defer ctx.Free()

	devs, err := ctx.Devices(malgo.Playback)
	if err != nil {
		return out
	}
	seen := map[string]bool{"default": true}
	idx := 1
	for _, d := range devs {
		id := d.ID.String()
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		name := ""
		if info, err := ctx.DeviceInfo(malgo.Playback, d.ID, malgo.Shared); err == nil {
			name = strings.TrimSpace(info.Name())
		}
		if name == "" {
			name = cleanDeviceLabel(d.Name(), id)
		}
		if name == "" {
			name = fmt.Sprintf("Speaker %d", idx)
		}
		idx++
		out = append(out, DeviceInfo{ID: id, Name: name, Kind: "audio_output"})
	}
	return out
}

func hwVideoInputs() []DeviceInfo {
	out := []DeviceInfo{
		{ID: "default", Name: "System Default Camera", Kind: "video_input", IsDefault: true},
	}
	devs := mediadevices.EnumerateDevices()
	seen := map[string]bool{"default": true}
	idx := 1
	for _, d := range devs {
		if d.Kind != mediadevices.VideoInput || d.DeviceID == "" || seen[d.DeviceID] {
			continue
		}
		seen[d.DeviceID] = true
		name := cleanDeviceLabel(d.Label, d.DeviceID)
		if name == "" {
			name = fmt.Sprintf("Camera %d", idx)
		}
		idx++
		out = append(out, DeviceInfo{ID: d.DeviceID, Name: name, Kind: "video_input"})
	}
	return out
}

func hwStartMic(deviceID string, stopCh <-chan struct{}, onPCM func(pcm []byte, rms float64)) error {
	stream, err := mediadevices.GetUserMedia(mediadevices.MediaStreamConstraints{
		Audio: func(c *mediadevices.MediaTrackConstraints) {
			if deviceID != "" && deviceID != "default" {
				c.DeviceID = prop.String(deviceID)
			}
		},
	})
	if err != nil {
		return err
	}
	tracks := stream.GetAudioTracks()
	if len(tracks) == 0 {
		return fmt.Errorf("no audio tracks returned")
	}
	track := tracks[0]
	reader := track.(*mediadevices.AudioTrack).NewReader(false)

	go func() {
		defer func() {
			for _, t := range stream.GetTracks() {
				_ = t.Close()
			}
		}()
		for {
			select {
			case <-stopCh:
				return
			default:
			}
			chunk, release, err := reader.Read()
			if err != nil {
				if err != io.EOF {
					log.Printf("[media] mic read error: %v", err)
				}
				return
			}
			info := chunk.ChunkInfo()
			pcm := make([]byte, 0, info.Len*2)
			var sumSq float64
			for s := 0; s < info.Len; s++ {
				val := int16(chunk.At(s, 0).Int() >> 16)
				pcm = append(pcm, byte(val), byte(val>>8))
				fv := float64(val)
				sumSq += fv * fv
			}
			release()
			rms := 0.0
			if info.Len > 0 {
				rms = math.Sqrt(sumSq / float64(info.Len))
			}
			if onPCM != nil && len(pcm) > 0 {
				onPCM(pcm, rms)
			}
		}
	}()
	return nil
}

func hwStartCamera(deviceID string, cfg VideoCaptureConfig, stopCh <-chan struct{}, onImg func(image.Image)) error {
	cfg = cfg.Sanitize()
	stream, err := mediadevices.GetUserMedia(mediadevices.MediaStreamConstraints{
		Video: func(c *mediadevices.MediaTrackConstraints) {
			if deviceID != "" && deviceID != "default" {
				c.DeviceID = prop.String(deviceID)
			}
			c.Width = prop.Int(cfg.CamWidth)
			c.Height = prop.Int(cfg.CamHeight)
			c.FrameRate = prop.Float(float64(cfg.CamFPS))
		},
	})
	if err != nil {
		// Some V4L2/MediaFoundation cameras reject non-native modes; retry unconstrained
		// and let the encoder cap resolution and frame rate cleanly.
		stream, err = mediadevices.GetUserMedia(mediadevices.MediaStreamConstraints{
			Video: func(c *mediadevices.MediaTrackConstraints) {
				if deviceID != "" && deviceID != "default" {
					c.DeviceID = prop.String(deviceID)
				}
			},
		})
		if err != nil {
			return err
		}
	}
	return runVideoStreamLoop(stream, stopCh, onImg)
}

func runVideoStreamLoop(stream mediadevices.MediaStream, stopCh <-chan struct{}, onImg func(image.Image)) error {
	tracks := stream.GetVideoTracks()
	if len(tracks) == 0 {
		return fmt.Errorf("no video tracks returned")
	}
	reader := tracks[0].(*mediadevices.VideoTrack).NewReader(false)
	go func() {
		defer func() {
			for _, t := range stream.GetTracks() {
				_ = t.Close()
			}
		}()
		for {
			select {
			case <-stopCh:
				return
			default:
			}
			img, release, err := reader.Read()
			if err != nil {
				if err != io.EOF {
					log.Printf("[media] video read error: %v", err)
				}
				return
			}
			if onImg != nil && img != nil {
				onImg(img)
			}
			release()
		}
	}()
	return nil
}

func isAudioOutputEndpoint(label, id string) bool {
	lower := strings.ToLower(label + " " + id)
	if strings.Contains(lower, "monitor") || strings.Contains(lower, ".monitor") {
		return true
	}
	return false
}

func cleanDeviceLabel(label, id string) string {
	s := strings.TrimSpace(label)
	if s == "" {
		s = strings.TrimSpace(id)
	}
	// Decode hex-encoded ALSA/Pulse names if applicable.
	if len(s) >= 8 && len(s)%2 == 0 {
		if raw, err := hex.DecodeString(s); err == nil {
			trimmed := strings.TrimRight(string(raw), "\x00")
			if len(trimmed) > 0 && isPrintableASCII(trimmed) {
				s = trimmed
			}
		}
	}
	if len(s) > 48 {
		s = s[:45] + "..."
	}
	return s
}

func isPrintableASCII(s string) bool {
	for _, r := range s {
		if r < 32 || r > 126 {
			return false
		}
	}
	return true
}

// Keep unused import check satisfied when driver package is referenced.
var _ = driver.StateClosed

// malgoPlayer provides thread-safe cross-platform S16LE 48kHz mono multi-peer audio playback via miniaudio.
type malgoPlayer struct {
	ctx    *malgo.AllocatedContext
	device *malgo.Device
	mixer  *PCMMixer
	mu     sync.Mutex
	closed bool
}

func newAudioPlayer(targetDeviceID string) (audioPlayer, error) {
	ctx, err := malgo.InitContext(nil, malgo.ContextConfig{}, nil)
	if err != nil {
		return nil, fmt.Errorf("malgo init context: %w", err)
	}
	deviceConfig := malgo.DefaultDeviceConfig(malgo.Playback)
	deviceConfig.Playback.Format = malgo.FormatS16
	deviceConfig.Playback.Channels = 1
	deviceConfig.SampleRate = 48000
	deviceConfig.Alsa.NoMMap = 1

	if targetDeviceID != "" && targetDeviceID != "default" {
		if devs, err := ctx.Devices(malgo.Playback); err == nil {
			for _, d := range devs {
				if d.ID.String() == targetDeviceID {
					devID := d.ID
					deviceConfig.Playback.DeviceID = devID.Pointer()
					break
				}
				if info, err := ctx.DeviceInfo(malgo.Playback, d.ID, malgo.Shared); err == nil && info.Name() != "" && strings.Contains(targetDeviceID, info.Name()) {
					devID := d.ID
					deviceConfig.Playback.DeviceID = devID.Pointer()
					break
				}
			}
		}
	}

	p := &malgoPlayer{
		ctx:   ctx,
		mixer: NewPCMMixer(),
	}
	callbacks := malgo.DeviceCallbacks{
		Data: func(pOutputSample, _ []byte, _ uint32) {
			p.mixer.ReadMixed(pOutputSample)
		},
	}

	dev, err := malgo.InitDevice(ctx.Context, deviceConfig, callbacks)
	if err != nil {
		ctx.Free()
		return nil, fmt.Errorf("malgo init device: %w", err)
	}
	p.device = dev
	if err := dev.Start(); err != nil {
		dev.Uninit()
		ctx.Free()
		return nil, fmt.Errorf("malgo start device: %w", err)
	}
	return p, nil
}

func (p *malgoPlayer) Write(pcm []byte) (int, error) {
	if len(pcm) == 0 {
		return 0, nil
	}
	if err := p.WritePeer("__default__", pcm); err != nil {
		return 0, err
	}
	return len(pcm), nil
}

func (p *malgoPlayer) WritePeer(peerID string, pcm []byte) error {
	p.mu.Lock()
	closed := p.closed
	p.mu.Unlock()
	if closed {
		return io.ErrClosedPipe
	}
	p.mixer.WritePeer(peerID, pcm)
	return nil
}

func (p *malgoPlayer) SetPeerGain(peerID string, gain float64) {
	p.mixer.SetGain(peerID, gain)
}

func (p *malgoPlayer) SetOutputMuted(muted bool) {
	p.mixer.SetOutputMuted(muted)
}

func (p *malgoPlayer) RemovePeer(peerID string) {
	p.mixer.RemovePeer(peerID)
}

func (p *malgoPlayer) Close() error {
	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		return nil
	}
	p.closed = true
	dev := p.device
	ctx := p.ctx
	p.device = nil
	p.ctx = nil
	p.mu.Unlock()

	if dev != nil {
		_ = dev.Stop()
		dev.Uninit()
	}
	if ctx != nil {
		ctx.Free()
	}
	return nil
}
