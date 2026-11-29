package media

import (
	"image"
	"sync/atomic"
	"testing"
	"time"
)

func TestPureGoCodecAndManagerLoops(t *testing.T) {
	m := NewManager(true)
	defer m.CloseAll()

	// Verify AudioCodec roundtrip & speaking detection.
	if m.ComputeSpeaking(OpusSilenceFrame) {
		t.Fatal("expected OpusSilenceFrame to be non-speaking")
	}
	loud := make([]byte, 32)
	for i := range loud {
		loud[i] = 0x7F
	}
	if !m.ComputeSpeaking(loud) {
		t.Fatal("expected non-zero frame to trigger speaking detection")
	}

	// Verify VideoCodec encode/decode roundtrip.
	src := image.NewRGBA(image.Rect(0, 0, 32, 24))
	enc, err := m.VideoCodec.EncodeImage(src)
	if err != nil || len(enc) == 0 {
		t.Fatalf("EncodeImage failed: %v", err)
	}
	dec, err := m.VideoCodec.DecodeVP8(enc)
	if err != nil || dec == nil {
		t.Fatalf("DecodeVP8 failed: %v", err)
	}
	if dec.Bounds().Dx() != 32 || dec.Bounds().Dy() != 24 {
		t.Fatalf("decoded bounds = %v, want 32x24", dec.Bounds())
	}

	// Verify capture loops produce frames and stop cleanly.
	var audioFrames, videoFrames atomic.Int32
	if err := m.StartMic(func(opus []byte, _ bool) {
		if len(opus) > 0 {
			audioFrames.Add(1)
		}
	}); err != nil {
		t.Fatalf("StartMic: %v", err)
	}
	if err := m.StartCamera(func(img image.Image, enc []byte) {
		if img != nil && len(enc) > 0 {
			videoFrames.Add(1)
		}
	}); err != nil {
		t.Fatalf("StartCamera: %v", err)
	}

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if audioFrames.Load() >= 2 && videoFrames.Load() >= 1 {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	m.CloseAll()

	if audioFrames.Load() < 2 {
		t.Fatalf("expected >=2 audio frames, got %d", audioFrames.Load())
	}
	if videoFrames.Load() < 1 {
		t.Fatalf("expected >=1 video frame, got %d", videoFrames.Load())
	}
}

func TestDeviceSelectionMuteAndSelfTests(t *testing.T) {
	m := NewManager(true)
	defer m.CloseAll()

	if err := m.SetAudioInputDevice("mic-1"); err != nil {
		t.Fatalf("SetAudioInputDevice: %v", err)
	}
	if err := m.SetAudioOutputDevice("spk-1"); err != nil {
		t.Fatalf("SetAudioOutputDevice: %v", err)
	}
	if err := m.SetVideoInputDevice("cam-1"); err != nil {
		t.Fatalf("SetVideoInputDevice: %v", err)
	}
	if m.AudioInputID != "mic-1" || m.AudioOutID != "spk-1" || m.VideoInputID != "cam-1" {
		t.Fatalf("device IDs not updated: %q %q %q", m.AudioInputID, m.AudioOutID, m.VideoInputID)
	}

	m.SetOutputMuted(true)
	if !m.IsOutputMuted() {
		t.Fatal("expected output muted")
	}
	m.SetPeerMuted("peerA", true)
	if !m.IsPeerMuted("peerA") {
		t.Fatal("expected peerA muted")
	}
	m.SetPeerMuted("peerA", false)
	if m.IsPeerMuted("peerA") {
		t.Fatal("expected peerA unmuted")
	}

	var levels, frames atomic.Int32
	if err := m.StartAudioTest(100*time.Millisecond, func(_ float64) { levels.Add(1) }); err != nil {
		t.Fatalf("StartAudioTest: %v", err)
	}
	if err := m.StartVideoTest(func(img image.Image) {
		if img != nil {
			frames.Add(1)
		}
	}); err != nil {
		t.Fatalf("StartVideoTest: %v", err)
	}
	deadline := time.Now().Add(1500 * time.Millisecond)
	for time.Now().Before(deadline) {
		if levels.Load() >= 1 && frames.Load() >= 1 {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	m.StopTests()
	if levels.Load() < 1 || frames.Load() < 1 {
		t.Fatalf("expected self-test callbacks, got levels=%d frames=%d", levels.Load(), frames.Load())
	}
}
