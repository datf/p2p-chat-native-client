package debuglog

import (
	"testing"

	cot "github.com/datf/cotilla-protocol/pkg/cotilla"
)

func TestLoggerWirePacketAndClear(t *testing.T) {
	l := New()
	var notified int
	l.AddListener(func(Entry) { notified++ })

	id, err := cot.NewIdentity()
	if err != nil {
		t.Fatalf("NewIdentity: %v", err)
	}
	pkt, err := cot.NewPlainPacket(id, cot.BroadcastAddr, cot.PortPeerRequest, 3, &cot.PeerRequestPayload{WantCount: 4})
	if err != nil {
		t.Fatalf("NewPlainPacket: %v", err)
	}
	raw, err := cot.MarshalPacket(pkt)
	if err != nil {
		t.Fatalf("MarshalPacket: %v", err)
	}

	l.LogWirePacket(DirOut, id.Address(), "broadcast", raw)
	l.LogWirePacket(DirIn, "peer-a", "self", []byte("not-json"))

	snap := l.Filter("", "", "")
	if len(snap) != 2 {
		t.Fatalf("Filter len = %d, want 2", len(snap))
	}
	if snap[0].Port != string(cot.PortPeerRequest) {
		t.Fatalf("Port = %q, want %q", snap[0].Port, cot.PortPeerRequest)
	}
	if snap[1].Port != "raw" {
		t.Fatalf("fallback Port = %q, want raw", snap[1].Port)
	}
	if notified != 2 {
		t.Fatalf("notified = %d, want 2", notified)
	}

	l.Clear()
	if l.Count() != 0 {
		t.Fatal("expected empty count after Clear")
	}

	if _, err := l.Writer().Write([]byte("hello system log\n")); err != nil {
		t.Fatalf("Writer().Write: %v", err)
	}
	sys := l.Filter("hello", ProtoSystem, DirInternal)
	if len(sys) != 1 || sys[0].Summary != "hello system log" {
		t.Fatalf("expected 1 SYSTEM log entry, got %+v", sys)
	}
}
