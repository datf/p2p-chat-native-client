package media

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"log"
	"math"
	"time"
)

const (
	voiceSampleRate    = 48000
	voiceChannels      = 1
	voiceBitsPerSample = 16
	// 5 minutes of 48kHz mono S16LE PCM (~28.8 MB).
	maxVoiceNoteBytes = voiceSampleRate * (voiceBitsPerSample / 8) * voiceChannels * 5 * 60
)

// EncodeWAV wraps mono S16LE PCM samples in a standard 44-byte RIFF/WAVE header.
func EncodeWAV(pcm []byte, sampleRate int) []byte {
	if sampleRate <= 0 {
		sampleRate = voiceSampleRate
	}
	dataSize := uint32(len(pcm))
	byteRate := uint32(sampleRate * voiceChannels * (voiceBitsPerSample / 8))
	blockAlign := uint16(voiceChannels * (voiceBitsPerSample / 8))

	buf := make([]byte, 44+len(pcm))
	copy(buf[0:4], "RIFF")
	binary.LittleEndian.PutUint32(buf[4:8], 36+dataSize)
	copy(buf[8:12], "WAVE")
	copy(buf[12:16], "fmt ")
	binary.LittleEndian.PutUint32(buf[16:20], 16) // PCM fmt chunk size
	binary.LittleEndian.PutUint16(buf[20:22], 1)  // AudioFormat = PCM
	binary.LittleEndian.PutUint16(buf[22:24], voiceChannels)
	binary.LittleEndian.PutUint32(buf[24:28], uint32(sampleRate))
	binary.LittleEndian.PutUint32(buf[28:32], byteRate)
	binary.LittleEndian.PutUint16(buf[32:34], blockAlign)
	binary.LittleEndian.PutUint16(buf[34:36], voiceBitsPerSample)
	copy(buf[36:40], "data")
	binary.LittleEndian.PutUint32(buf[40:44], dataSize)
	copy(buf[44:], pcm)
	return buf
}

// DecodeWAV parses a RIFF/WAVE PCM buffer and returns raw PCM bytes, sample rate, and duration.
func DecodeWAV(wav []byte) (pcm []byte, sampleRate int, duration time.Duration, err error) {
	if len(wav) < 44 || !bytes.Equal(wav[0:4], []byte("RIFF")) || !bytes.Equal(wav[8:12], []byte("WAVE")) {
		return nil, 0, 0, errors.New("invalid WAV header")
	}

	var channels, bitsPerSample uint16
	var fmtFound, dataFound bool
	offset := 12
	for offset+8 <= len(wav) {
		chunkID := string(wav[offset : offset+4])
		chunkSize := int(binary.LittleEndian.Uint32(wav[offset+4 : offset+8]))
		offset += 8
		if chunkSize < 0 || offset+chunkSize > len(wav) {
			chunkSize = len(wav) - offset
		}
		switch chunkID {
		case "fmt ":
			if chunkSize < 16 {
				return nil, 0, 0, errors.New("truncated WAV fmt chunk")
			}
			audioFmt := binary.LittleEndian.Uint16(wav[offset : offset+2])
			if audioFmt != 1 {
				return nil, 0, 0, fmt.Errorf("unsupported WAV audio format %d (expected PCM)", audioFmt)
			}
			channels = binary.LittleEndian.Uint16(wav[offset+2 : offset+4])
			sampleRate = int(binary.LittleEndian.Uint32(wav[offset+4 : offset+8]))
			bitsPerSample = binary.LittleEndian.Uint16(wav[offset+14 : offset+16])
			fmtFound = true
		case "data":
			pcm = append([]byte(nil), wav[offset:offset+chunkSize]...)
			dataFound = true
		}
		offset += chunkSize
		if chunkSize%2 == 1 {
			offset++ // RIFF word alignment pad byte
		}
	}

	if !fmtFound || !dataFound {
		return nil, 0, 0, errors.New("WAV missing fmt or data chunk")
	}
	if sampleRate <= 0 || channels == 0 || bitsPerSample == 0 {
		return nil, 0, 0, errors.New("invalid WAV audio parameters")
	}
	bytesPerSec := sampleRate * int(channels) * int(bitsPerSample/8)
	if bytesPerSec > 0 {
		duration = time.Duration(int64(len(pcm)) * int64(time.Second) / int64(bytesPerSec))
	}
	return pcm, sampleRate, duration, nil
}

// StartVoiceRecording captures 48kHz mono S16LE PCM into an in-memory buffer and streams
// normalized RMS levels [0..1] to onLevel for live meter feedback.
func (m *Manager) StartVoiceRecording(onLevel func(level float64)) error {
	m.CancelVoiceRecording()

	stopCh := make(chan struct{})
	m.mu.Lock()
	m.voiceRecActive = true
	m.voiceRecStop = stopCh
	m.voiceRecStart = time.Now()
	m.voiceRecBuf = make([]byte, 0, voiceSampleRate*2*4)
	syn := m.Synthetic
	inID := m.AudioInputID
	m.mu.Unlock()

	appendPCM := func(pcm []byte) {
		m.mu.Lock()
		if m.voiceRecActive && len(m.voiceRecBuf) < maxVoiceNoteBytes {
			rem := maxVoiceNoteBytes - len(m.voiceRecBuf)
			if len(pcm) > rem {
				pcm = pcm[:rem]
			}
			m.voiceRecBuf = append(m.voiceRecBuf, pcm...)
		}
		m.mu.Unlock()
	}

	if !syn {
		err := hwStartMic(inID, stopCh, func(pcm []byte, rms float64) {
			appendPCM(pcm)
			if onLevel != nil {
				onLevel(math.Min(1.0, rms/8000.0))
			}
		})
		if err == nil {
			return nil
		}
		log.Printf("[media] voice recording hardware mic unavailable (%v), using synthetic fallback", err)
	}

	go func() {
		ticker := time.NewTicker(20 * time.Millisecond)
		defer ticker.Stop()
		const samplesPerTick = voiceSampleRate / 50 // 960 samples = 20ms
		phase := 0.0
		step := 2 * math.Pi * 440.0 / float64(voiceSampleRate)
		tick := 0
		for {
			select {
			case <-stopCh:
				return
			case <-ticker.C:
				tick++
				pcm := make([]byte, samplesPerTick*2)
				var sumSq float64
				amp := 1200.0 + 900.0*math.Abs(math.Sin(float64(tick)*0.18))
				for i := 0; i < samplesPerTick; i++ {
					val := int16(amp * math.Sin(phase))
					phase += step
					pcm[i*2] = byte(val)
					pcm[i*2+1] = byte(val >> 8)
					fv := float64(val)
					sumSq += fv * fv
				}
				appendPCM(pcm)
				if onLevel != nil {
					rms := math.Sqrt(sumSq / float64(samplesPerTick))
					onLevel(math.Min(1.0, rms/4000.0))
				}
			}
		}
	}()
	return nil
}

// StopVoiceRecording stops active recording and returns RIFF/WAVE encoded audio and duration.
func (m *Manager) StopVoiceRecording() (wavData []byte, duration time.Duration, err error) {
	m.mu.Lock()
	if !m.voiceRecActive {
		m.mu.Unlock()
		return nil, 0, errors.New("voice recording is not active")
	}
	m.voiceRecActive = false
	close(m.voiceRecStop)
	m.voiceRecStop = nil
	pcm := m.voiceRecBuf
	m.voiceRecBuf = nil
	started := m.voiceRecStart
	m.mu.Unlock()

	if len(pcm) > 0 {
		duration = time.Duration(int64(len(pcm)/2) * int64(time.Second) / int64(voiceSampleRate))
	} else {
		duration = time.Since(started)
	}
	return EncodeWAV(pcm, voiceSampleRate), duration, nil
}

// CancelVoiceRecording aborts an in-progress voice recording and discards buffered audio.
func (m *Manager) CancelVoiceRecording() {
	m.mu.Lock()
	if !m.voiceRecActive {
		m.mu.Unlock()
		return
	}
	m.voiceRecActive = false
	close(m.voiceRecStop)
	m.voiceRecStop = nil
	m.voiceRecBuf = nil
	m.mu.Unlock()
}

// IsVoiceRecording reports whether a voice note is currently being recorded.
func (m *Manager) IsVoiceRecording() bool {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.voiceRecActive
}

// PlayAudioClip decodes a WAV buffer and plays it through the configured output device.
// onDone is invoked when playback completes or is stopped.
func (m *Manager) PlayAudioClip(wavData []byte, onDone func()) error {
	pcm, sampleRate, _, err := DecodeWAV(wavData)
	if err != nil {
		return err
	}
	m.StopAudioClip()

	stopCh := make(chan struct{})
	m.mu.Lock()
	syn := m.Synthetic
	outID := m.AudioOutID
	m.clipPlayStop = stopCh
	m.mu.Unlock()

	var player audioPlayer
	if !syn {
		if p, pErr := newAudioPlayer(outID); pErr == nil {
			m.mu.Lock()
			if m.clipPlayStop == stopCh {
				m.clipPlayer = p
				player = p
			} else {
				_ = p.Close()
			}
			m.mu.Unlock()
		}
	}

	chunkBytes := (sampleRate / 50) * 2 // 20ms of S16LE mono
	if chunkBytes < 2 {
		chunkBytes = 1920
	}

	go func() {
		defer func() {
			m.mu.Lock()
			if m.clipPlayStop == stopCh {
				m.clipPlayStop = nil
			}
			if m.clipPlayer == player && player != nil {
				m.clipPlayer = nil
			}
			m.mu.Unlock()
			if player != nil {
				_ = player.Close()
			}
			if onDone != nil {
				onDone()
			}
		}()

		ticker := time.NewTicker(20 * time.Millisecond)
		defer ticker.Stop()

		for off := 0; off < len(pcm); off += chunkBytes {
			select {
			case <-stopCh:
				return
			default:
			}
			end := off + chunkBytes
			if end > len(pcm) {
				end = len(pcm)
			}
			if player != nil {
				_, _ = player.Write(pcm[off:end])
			}
			select {
			case <-stopCh:
				return
			case <-ticker.C:
			}
		}
	}()
	return nil
}

// StopAudioClip immediately halts any inline voice-note clip playback.
func (m *Manager) StopAudioClip() {
	m.mu.Lock()
	stopCh := m.clipPlayStop
	m.clipPlayStop = nil
	player := m.clipPlayer
	m.clipPlayer = nil
	m.mu.Unlock()

	if stopCh != nil {
		close(stopCh)
	}
	if player != nil {
		_ = player.Close()
	}
}
