package media

import (
	"sync"
	"testing"
)

func makeConstPCM(val int16, samples int) []byte {
	out := make([]byte, samples*2)
	u := uint16(val)
	for i := 0; i < samples; i++ {
		out[2*i] = byte(u)
		out[2*i+1] = byte(u >> 8)
	}
	return out
}

func readSample(buf []byte, idx int) int16 {
	return int16(buf[2*idx]) | int16(buf[2*idx+1])<<8
}

func TestPCMMixerMultiPeerGainAndSaturation(t *testing.T) {
	m := NewPCMMixer()
	m.SetGain("peer-a", 0.0) // muted
	m.SetGain("peer-b", 0.5) // half
	m.SetGain("peer-c", 1.5) // boosted

	// 3 concurrent remote peers writing simultaneously.
	m.WritePeer("peer-a", makeConstPCM(10000, 64))
	m.WritePeer("peer-b", makeConstPCM(4000, 64)) // 4000 * 0.5 = 2000
	m.WritePeer("peer-c", makeConstPCM(2000, 64)) // 2000 * 1.5 = 3000

	dst := make([]byte, 64*2)
	m.ReadMixed(dst)
	for i := 0; i < 64; i++ {
		got := readSample(dst, i)
		if got != 5000 {
			t.Fatalf("sample[%d] = %d, want 5000", i, got)
		}
	}

	// Saturation clamp at +32767 and -32768 with 2.0x gain.
	m.SetGain("peer-b", 2.0)
	m.SetGain("peer-c", 2.0)
	m.WritePeer("peer-b", makeConstPCM(20000, 16))
	m.WritePeer("peer-c", makeConstPCM(20000, 16))
	outPos := make([]byte, 16*2)
	m.ReadMixed(outPos)
	if got := readSample(outPos, 0); got != 32767 {
		t.Fatalf("positive saturation = %d, want 32767", got)
	}

	m.WritePeer("peer-b", makeConstPCM(-20000, 16))
	m.WritePeer("peer-c", makeConstPCM(-20000, 16))
	outNeg := make([]byte, 16*2)
	m.ReadMixed(outNeg)
	if got := readSample(outNeg, 0); got != -32768 {
		t.Fatalf("negative saturation = %d, want -32768", got)
	}

	// Zero heap allocations in ReadMixed for typical callback sizes.
	m.WritePeer("peer-b", makeConstPCM(1000, 960))
	m.WritePeer("peer-c", makeConstPCM(1000, 960))
	rtBuf := make([]byte, 960*2)
	allocs := testing.AllocsPerRun(50, func() {
		m.ReadMixed(rtBuf)
	})
	if allocs > 0 {
		t.Fatalf("ReadMixed allocated %.2f times/call, want 0", allocs)
	}
}

func TestPCMMixerConcurrentRaceSafety(t *testing.T) {
	m := NewPCMMixer()
	pcm := makeConstPCM(1200, 160)
	var wg sync.WaitGroup
	peers := []string{"peer-1", "peer-2", "peer-3"}

	for _, p := range peers {
		peerID := p
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < 100; i++ {
				m.SetGain(peerID, float64(i%200)/100.0)
				m.WritePeer(peerID, pcm)
			}
		}()
	}
	wg.Add(1)
	go func() {
		defer wg.Done()
		dst := make([]byte, 160*2)
		for i := 0; i < 150; i++ {
			m.ReadMixed(dst)
		}
	}()
	wg.Wait()
}

func TestManagerPeerGainAndToggleMute(t *testing.T) {
	mgr := NewManager(true)
	defer mgr.CloseAll()

	if got := mgr.GetPeerGain("peer-a"); got != 1.0 {
		t.Fatalf("default peer gain = %v, want 1.0", got)
	}
	mgr.SetPeerGain("peer-a", 1.5)
	if got := mgr.GetPeerGain("peer-a"); got != 1.5 {
		t.Fatalf("set gain = %v, want 1.5", got)
	}

	// Toggle mute: 1.5 -> 0.0 -> 1.5.
	if next := mgr.TogglePeerMute("peer-a"); next != 0.0 || !mgr.IsPeerMuted("peer-a") {
		t.Fatalf("expected muted (0.0), got %v", next)
	}
	if next := mgr.TogglePeerMute("peer-a"); next != 1.5 || mgr.IsPeerMuted("peer-a") {
		t.Fatalf("expected restored gain 1.5, got %v", next)
	}

	// Clamping [0.0..2.0] and reset.
	mgr.SetPeerGain("peer-a", 5.0)
	if got := mgr.GetPeerGain("peer-a"); got != 2.0 {
		t.Fatalf("clamped high gain = %v, want 2.0", got)
	}
	mgr.ResetPeerGain("peer-a")
	if got := mgr.GetPeerGain("peer-a"); got != 1.0 {
		t.Fatalf("reset gain = %v, want 1.0", got)
	}
}

func TestManagerCanonicalVolumeKeyAndClaimMigration(t *testing.T) {
	mgr := NewManager(true)
	defer mgr.CloseAll()

	knownMaster := ""
	mgr.SetPeerKeyResolver(func(peerID string) string {
		if knownMaster != "" && (peerID == "sess-1" || peerID == "sess-2" || peerID == "transport-1") {
			return ResolveCanonicalVolumeKey(peerID, knownMaster)
		}
		return peerID
	})

	// Ephemeral session before claim
	mgr.SetPeerGain("sess-1", 0.45)
	if got := mgr.GetPeerGain("sess-1"); got != 0.45 {
		t.Fatalf("ephemeral gain = %v, want 0.45", got)
	}

	// Mid-call claim binds sess-1 -> master-pub-bob
	knownMaster = "master-pub-bob"
	mgr.MigratePeerGainToMaster([]string{"sess-1", "transport-1"}, knownMaster)

	// New session/device or DM transport for the same masterPub resolves to 0.45
	if got := mgr.GetPeerGain("sess-2"); got != 0.45 {
		t.Fatalf("post-claim gain via sess-2 = %v, want 0.45", got)
	}
	if got := mgr.GetPeerGain("transport-1"); got != 0.45 {
		t.Fatalf("post-claim gain via transport-1 = %v, want 0.45", got)
	}
}
