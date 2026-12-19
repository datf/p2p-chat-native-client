package media

import (
	"sync/atomic"
	"testing"
	"time"
)

func TestEncodeDecodeWAVRoundTrip(t *testing.T) {
	// 100ms of 48kHz mono S16LE PCM = 4800 samples = 9600 bytes.
	pcm := make([]byte, 4800*2)
	for i := 0; i < len(pcm); i += 2 {
		v := int16((i * 13) % 30000)
		pcm[i] = byte(v)
		pcm[i+1] = byte(v >> 8)
	}

	wav := EncodeWAV(pcm, 48000)
	if len(wav) != 44+len(pcm) {
		t.Fatalf("expected WAV len %d, got %d", 44+len(pcm), len(wav))
	}

	decoded, sr, dur, err := DecodeWAV(wav)
	if err != nil {
		t.Fatalf("DecodeWAV failed: %v", err)
	}
	if sr != 48000 {
		t.Fatalf("expected sampleRate 48000, got %d", sr)
	}
	if dur != 100*time.Millisecond {
		t.Fatalf("expected duration 100ms, got %v", dur)
	}
	if len(decoded) != len(pcm) {
		t.Fatalf("expected decoded PCM len %d, got %d", len(pcm), len(decoded))
	}
	for i := range pcm {
		if decoded[i] != pcm[i] {
			t.Fatalf("PCM mismatch at byte %d: got %d want %d", i, decoded[i], pcm[i])
		}
	}
}

func TestVoiceRecordingLifecycleAndCancel(t *testing.T) {
	m := NewManager(true)

	var levels atomic.Int32
	if err := m.StartVoiceRecording(func(level float64) {
		if level > 0 {
			levels.Add(1)
		}
	}); err != nil {
		t.Fatalf("StartVoiceRecording: %v", err)
	}
	if !m.IsVoiceRecording() {
		t.Fatal("expected IsVoiceRecording() == true")
	}

	time.Sleep(85 * time.Millisecond)

	wav, dur, err := m.StopVoiceRecording()
	if err != nil {
		t.Fatalf("StopVoiceRecording: %v", err)
	}
	if m.IsVoiceRecording() {
		t.Fatal("expected IsVoiceRecording() == false after stop")
	}
	if len(wav) <= 44 {
		t.Fatalf("expected non-empty WAV payload, got %d bytes", len(wav))
	}
	if dur <= 0 {
		t.Fatalf("expected positive duration, got %v", dur)
	}
	if levels.Load() == 0 {
		t.Fatal("expected onLevel callback to receive RMS updates")
	}

	// Play back the recorded WAV clip in synthetic mode and ensure onDone fires.
	done := make(chan struct{})
	if err := m.PlayAudioClip(wav, func() { close(done) }); err != nil {
		t.Fatalf("PlayAudioClip: %v", err)
	}
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for PlayAudioClip onDone")
	}

	// Verify CancelVoiceRecording discards cleanly.
	if err := m.StartVoiceRecording(nil); err != nil {
		t.Fatalf("StartVoiceRecording (2): %v", err)
	}
	time.Sleep(30 * time.Millisecond)
	m.CancelVoiceRecording()
	if m.IsVoiceRecording() {
		t.Fatal("expected IsVoiceRecording() == false after cancel")
	}
	if _, _, err := m.StopVoiceRecording(); err == nil {
		t.Fatal("expected error stopping inactive recording")
	}
}
