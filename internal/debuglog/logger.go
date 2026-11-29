package debuglog

import (
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	cot "github.com/datf/cotilla-protocol/pkg/cotilla"
)

const (
	DirIn       = "IN"
	DirOut      = "OUT"
	DirInternal = "INTERNAL"

	ProtoSignaling = "SIGNALING"
	ProtoPacket    = "PACKET"
	ProtoCall      = "CALL"
	ProtoSystem    = "SYSTEM"

	defaultMaxEntries = 5000
)

// Entry captures a single structured protocol or system diagnostic event.
type Entry struct {
	ID          int64
	Timestamp   time.Time
	Protocol    string
	Direction   string
	Source      string
	Destination string
	Port        string
	Summary     string
	Details     string
}

// Logger maintains a bounded in-memory ring of protocol events for the --debug window.
type Logger struct {
	mu        sync.RWMutex
	entries   []Entry
	max       int
	nextID    atomic.Int64
	listeners []func(Entry)
}

// New creates a bounded Logger.
func New() *Logger {
	return &Logger{
		entries: make([]Entry, 0, 256),
		max:     defaultMaxEntries,
	}
}

// Log records a structured event.
func (l *Logger) Log(proto, dir, src, dst, port, summary, details string) Entry {
	e := Entry{
		ID:          l.nextID.Add(1),
		Timestamp:   time.Now(),
		Protocol:    strings.ToUpper(proto),
		Direction:   strings.ToUpper(dir),
		Source:      src,
		Destination: dst,
		Port:        port,
		Summary:     summary,
		Details:     details,
	}
	l.mu.Lock()
	if len(l.entries) >= l.max {
		drop := l.max / 10
		l.entries = append(l.entries[:0], l.entries[drop:]...)
	}
	l.entries = append(l.entries, e)
	ls := make([]func(Entry), len(l.listeners))
	copy(ls, l.listeners)
	l.mu.Unlock()

	for _, fn := range ls {
		fn(e)
	}
	return e
}

// LogWirePacket inspects a serialized cotilla.Packet without breaking zero-knowledge encryption.
func (l *Logger) LogWirePacket(dir, from, to string, data []byte) {
	pkt, err := cot.UnmarshalPacket(data)
	if err != nil || pkt == nil {
		l.Log(ProtoPacket, dir, from, to, "raw", fmt.Sprintf("Raw frame (%d bytes)", len(data)), "")
		return
	}
	port := string(pkt.Port)
	if port == "" && pkt.Encrypted {
		if pkt.ChannelHash == 0 {
			port = "sealed:unicast"
		} else {
			port = fmt.Sprintf("sealed:ch=%d", pkt.ChannelHash)
		}
	}
	summary := fmt.Sprintf("id=%s hop=%d/%d ch=%d epoch=%d enc=%v (%dB)",
		shortID(pkt.ID), pkt.HopLimit, pkt.HopStart, pkt.ChannelHash, pkt.EpochID, pkt.Encrypted, len(pkt.Payload))
	pretty, _ := json.MarshalIndent(pkt, "", "  ")
	l.Log(ProtoPacket, dir, pkt.From, pkt.To, port, summary, string(pretty))
}

// AddListener registers a subscriber invoked on every new Entry.
func (l *Logger) AddListener(fn func(Entry)) {
	if fn == nil {
		return
	}
	l.mu.Lock()
	l.listeners = append(l.listeners, fn)
	l.mu.Unlock()
}

// Clear removes all logged entries.
func (l *Logger) Clear() {
	l.mu.Lock()
	l.entries = l.entries[:0]
	l.mu.Unlock()
}

// Count returns total stored entries.
func (l *Logger) Count() int {
	l.mu.RLock()
	defer l.mu.RUnlock()
	return len(l.entries)
}

// Filter returns entries matching query, protocol, and direction filters.
func (l *Logger) Filter(query, proto, dir string) []Entry {
	q := strings.ToLower(strings.TrimSpace(query))
	p := strings.ToUpper(strings.TrimSpace(proto))
	d := strings.ToUpper(strings.TrimSpace(dir))

	l.mu.RLock()
	defer l.mu.RUnlock()
	out := make([]Entry, 0, len(l.entries))
	for _, e := range l.entries {
		if p != "" && p != "ALL" && e.Protocol != p {
			continue
		}
		if d != "" && d != "ALL" && e.Direction != d {
			continue
		}
		if q != "" && !matches(e, q) {
			continue
		}
		out = append(out, e)
	}
	return out
}

func matches(e Entry, q string) bool {
	return strings.Contains(strings.ToLower(e.Port), q) ||
		strings.Contains(strings.ToLower(e.Summary), q) ||
		strings.Contains(strings.ToLower(e.Source), q) ||
		strings.Contains(strings.ToLower(e.Destination), q) ||
		strings.Contains(strings.ToLower(e.Details), q)
}

func shortID(s string) string {
	if len(s) > 8 {
		return s[:8]
	}
	return s
}

type logWriter struct {
	l *Logger
}

func (w logWriter) Write(p []byte) (int, error) {
	line := strings.TrimSpace(string(p))
	if line != "" {
		w.l.Log(ProtoSystem, DirInternal, "system", "local", "log", line, "")
	}
	return len(p), nil
}

// Writer returns an io.Writer that tees standard Go log output into the inspector as SYSTEM entries.
func (l *Logger) Writer() io.Writer {
	return logWriter{l: l}
}
