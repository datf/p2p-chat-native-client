package media

import (
	"math"
	"sync"
	"time"
)

const (
	// Max ~300ms of buffered 48kHz mono S16LE audio per peer (48000 * 2 * 0.30 = 28800 bytes).
	maxPeerAudioBufferBytes = 28800
	peerTrackIdleTTL        = 5 * time.Second
)

func clampGain(gain float64) float64 {
	if math.IsNaN(gain) || math.IsInf(gain, 0) {
		return 1.0
	}
	if gain < 0 {
		gain = 0
	}
	if gain > 2.0 {
		gain = 2.0
	}
	return math.Round(gain*100) / 100
}

type peerAudioTrack struct {
	buf      []byte
	lastPush time.Time
}

// PCMMixer mixes independent 48kHz mono S16LE peer streams with per-peer gain [0.0..2.0].
type PCMMixer struct {
	mu     sync.Mutex
	tracks map[string]*peerAudioTrack
	gains  map[string]float64
	muted  bool
}

// NewPCMMixer constructs an empty multi-peer audio mixer.
func NewPCMMixer() *PCMMixer {
	return &PCMMixer{
		tracks: make(map[string]*peerAudioTrack),
		gains:  make(map[string]float64),
	}
}

// SetGain sets a peer's playback gain clamped to [0.0..2.0].
func (m *PCMMixer) SetGain(peerID string, gain float64) {
	m.mu.Lock()
	m.gains[peerID] = clampGain(gain)
	m.mu.Unlock()
}

// SetOutputMuted mutes or unmutes the mixed output.
func (m *PCMMixer) SetOutputMuted(muted bool) {
	m.mu.Lock()
	m.muted = muted
	m.mu.Unlock()
}

// RemovePeer deletes any buffered audio track for peerID.
func (m *PCMMixer) RemovePeer(peerID string) {
	m.mu.Lock()
	delete(m.tracks, peerID)
	m.mu.Unlock()
}

// WritePeer appends S16LE PCM samples for peerID, trimming oldest samples if over maxPeerAudioBufferBytes.
func (m *PCMMixer) WritePeer(peerID string, pcm []byte) {
	if len(pcm) < 2 {
		return
	}
	pcm = pcm[:len(pcm)&^1]

	m.mu.Lock()
	defer m.mu.Unlock()
	tr := m.tracks[peerID]
	if tr == nil {
		tr = &peerAudioTrack{}
		m.tracks[peerID] = tr
	}
	if len(tr.buf)+len(pcm) > maxPeerAudioBufferBytes {
		drop := (len(tr.buf) + len(pcm)) - maxPeerAudioBufferBytes
		drop = (drop + 1) &^ 1 // keep 2-byte sample alignment
		if drop >= len(tr.buf) {
			tr.buf = tr.buf[:0]
		} else {
			copy(tr.buf, tr.buf[drop:])
			tr.buf = tr.buf[:len(tr.buf)-drop]
		}
	}
	tr.buf = append(tr.buf, pcm...)
	tr.lastPush = time.Now()
}

// ReadMixed fills dst with mixed S16LE samples from all active peer tracks.
// Designed for zero heap allocations inside the real-time miniaudio callback.
func (m *PCMMixer) ReadMixed(dst []byte) {
	clear(dst)
	samples := len(dst) / 2
	if samples == 0 {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.muted || len(m.tracks) == 0 {
		return
	}

	now := time.Now()
	var stackAccum [2048]int32
	var accum []int32
	if samples <= len(stackAccum) {
		accum = stackAccum[:samples]
	} else {
		accum = make([]int32, samples)
	}

	anyActive := false
	for peerID, tr := range m.tracks {
		if len(tr.buf) < 2 {
			if now.Sub(tr.lastPush) > peerTrackIdleTTL {
				delete(m.tracks, peerID)
			}
			continue
		}
		gain, ok := m.gains[peerID]
		if !ok {
			gain = 1.0
		}
		availSamples := len(tr.buf) / 2
		take := min(samples, availSamples)
		if gain > 0 {
			anyActive = true
			// Fixed-point Q12 gain avoids float ops per sample inside RT audio callback.
			gainQ12 := int32(math.Round(gain * 4096.0))
			for i := 0; i < take; i++ {
				s := int32(int16(tr.buf[2*i]) | int16(tr.buf[2*i+1])<<8)
				accum[i] += (s * gainQ12) >> 12
			}
		}
		consumed := take * 2
		rem := len(tr.buf) - consumed
		if rem > 0 {
			copy(tr.buf, tr.buf[consumed:])
		}
		tr.buf = tr.buf[:rem]
	}

	if !anyActive {
		return
	}
	for i := 0; i < samples; i++ {
		v := accum[i]
		if v > 32767 {
			v = 32767
		} else if v < -32768 {
			v = -32768
		}
		u := uint16(int16(v))
		dst[2*i] = byte(u)
		dst[2*i+1] = byte(u >> 8)
	}
}
