package ui

import (
	"math"
	"sort"
	"strings"

	"fyne.io/fyne/v2"
	"github.com/datf/p2p-chat-native-client/internal/store"
)

func stripTilePrefix(addr string) string {
	addr = strings.TrimPrefix(addr, "cam:")
	addr = strings.TrimPrefix(addr, "screen:")
	return addr
}

// CallLayoutMode selects between Presenter (Stage) view and proportional Grid view.
type CallLayoutMode int

const (
	CallLayoutPresenter CallLayoutMode = iota // Large stage tile on top, compact strip at bottom
	CallLayoutGrid                            // Balanced proportional grid of all participants
)

const (
	gridGap        float32 = 8
	targetAspect   float32 = 16.0 / 9.0
	minGridTileW   float32 = 150
	minGridTileH   float32 = 110
	stripRatio     float32 = 0.24
	minStripHeight float32 = 86
	maxStripHeight float32 = 136
	minStripTileW  float32 = 128
	maxStripTileW  float32 = 220
)

// CallTileView projects a CallParticipant into one or two visual stage tiles:
// always "cam:<peer>" (webcam or avatar fallback) plus a separate "screen:<peer>" tile when IsScreen is true.
type CallTileView struct {
	ID          string // "cam:<peer>" or "screen:<peer>"
	Participant store.CallParticipant
}

// BuildCallTileViews expands participants into separate cam and screen tile views.
func BuildCallTileViews(participants []store.CallParticipant) []store.CallParticipant {
	out := make([]store.CallParticipant, 0, len(participants)*2)
	for _, p := range participants {
		name := p.DisplayName
		if name == "" {
			name = p.ShortAddr
		}
		camFrame := p.CamFrame
		if camFrame == nil && !p.IsScreen {
			camFrame = p.Frame
		}
		camTile := p
		camTile.PeerAddr = "cam:" + p.PeerAddr
		camTile.DisplayName = name
		camTile.IsScreen = false
		camTile.ScreenStartedAt = 0
		camTile.Frame = camFrame
		camTile.CamFrame = camFrame
		camTile.ScreenFrame = nil
		out = append(out, camTile)

		if p.IsScreen {
			scrTile := p
			scrTile.PeerAddr = "screen:" + p.PeerAddr
			scrTile.DisplayName = name + "'s Screen"
			scrTile.HasAudio = false
			scrTile.IsSpeaking = false
			scrTile.HasVideo = false
			scrTile.IsScreen = true
			scrTile.Frame = p.ScreenFrame
			scrTile.CamFrame = nil
			scrTile.ScreenFrame = p.ScreenFrame
			out = append(out, scrTile)
		}
	}
	return out
}

// StageSelection describes the ordered participants for Presenter mode.
type StageSelection struct {
	Primary      *store.CallParticipant
	Strip        []store.CallParticipant
	ValidPinned  string // empty if requested pinned peer is no longer present
	IsSinglePane bool
}

// ComputeStageSelection selects the primary stage tile and bottom strip order:
// Priority: (1) Pinned peer -> (2) Active screen sharer (FIFO) ->
// (3) Currently speaking remote peer -> (4) Last-talking remote peer ->
// (5) First remote peer -> (6) Local peer.
func ComputeStageSelection(participants []store.CallParticipant, pinnedAddr, lastSpeakerAddr string) StageSelection {
	if len(participants) == 0 {
		return StageSelection{}
	}
	sorted := sortParticipantsForStage(participants)
	if len(sorted) == 1 {
		p := sorted[0]
		return StageSelection{Primary: &p, IsSinglePane: true}
	}

	// 1. Pinned participant (if still present; supports exact tile ID or bare peerAddr)
	if pinnedAddr != "" {
		pinnedIdx := -1
		for i := range sorted {
			if sorted[i].PeerAddr == pinnedAddr {
				pinnedIdx = i
				break
			}
		}
		if pinnedIdx < 0 {
			barePinned := stripTilePrefix(pinnedAddr)
			for i := range sorted {
				if stripTilePrefix(sorted[i].PeerAddr) == barePinned {
					pinnedIdx = i
					if !sorted[i].IsScreen {
						break // prefer cam tile when pinning by bare peerAddr
					}
				}
			}
		}
		if pinnedIdx >= 0 {
			p := sorted[pinnedIdx]
			strip := make([]store.CallParticipant, 0, len(sorted)-1)
			for j := range sorted {
				if j != pinnedIdx {
					strip = append(strip, sorted[j])
				}
			}
			return StageSelection{Primary: &p, Strip: strip, ValidPinned: pinnedAddr}
		}
	}

	// 2..6. Unpinned automatic selection
	primaryIdx := pickAutoPrimaryIndex(sorted, lastSpeakerAddr)
	primary := sorted[primaryIdx]
	strip := make([]store.CallParticipant, 0, len(sorted)-1)
	for i := range sorted {
		if i != primaryIdx {
			strip = append(strip, sorted[i])
		}
	}
	return StageSelection{Primary: &primary, Strip: strip}
}

func sortParticipantsForStage(in []store.CallParticipant) []store.CallParticipant {
	out := append([]store.CallParticipant(nil), in...)
	sort.Slice(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if a.IsScreen != b.IsScreen {
			return a.IsScreen
		}
		if a.IsScreen && b.IsScreen && a.ScreenStartedAt != b.ScreenStartedAt {
			return a.ScreenStartedAt < b.ScreenStartedAt
		}
		if a.IsSpeaking != b.IsSpeaking {
			return a.IsSpeaking
		}
		if a.IsLocal != b.IsLocal {
			return !a.IsLocal // remotes before local in presenter ordering
		}
		return a.PeerAddr < b.PeerAddr
	})
	return out
}

func pickAutoPrimaryIndex(sorted []store.CallParticipant, lastSpeakerAddr string) int {
	if sorted[0].IsScreen {
		return 0
	}
	for i, p := range sorted {
		if !p.IsLocal && p.IsSpeaking {
			return i
		}
	}
	if lastSpeakerAddr != "" {
		bareSpeaker := stripTilePrefix(lastSpeakerAddr)
		for i, p := range sorted {
			if !p.IsLocal && !p.IsScreen && (p.PeerAddr == lastSpeakerAddr || stripTilePrefix(p.PeerAddr) == bareSpeaker) {
				return i
			}
		}
	}
	for i, p := range sorted {
		if !p.IsLocal {
			return i
		}
	}
	return 0
}

// responsiveGridLayout expands tiles proportionally to fill the container pane,
// keeps rows & columns aligned, and centers incomplete last rows horizontally.
type responsiveGridLayout struct {
	gap float32
}

func computeBestGridDims(n int, availW, availH, gap float32) (cols, rows int, cellW, cellH float32) {
	if n <= 0 || availW <= 0 || availH <= 0 {
		return 1, 1, availW, availH
	}
	bestScore := float32(-1)
	for c := 1; c <= n; c++ {
		r := (n + c - 1) / c
		cw := (availW - gap*float32(c-1)) / float32(c)
		ch := (availH - gap*float32(r-1)) / float32(r)
		if cw <= 0 || ch <= 0 {
			continue
		}
		// Compute usable 16:9 area inside (cw, ch) so landscape panes prefer
		// side-by-side (2x1) and portrait panes prefer stacked (1x2).
		vidW := cw
		vidH := cw / targetAspect
		if vidH > ch {
			vidH = ch
			vidW = ch * targetAspect
		}
		area := vidW * vidH
		emptySlots := float32(c*r - n)
		score := area * (1.0 - 0.02*emptySlots)
		if score > bestScore {
			bestScore = score
			cols, rows, cellW, cellH = c, r, cw, ch
		}
	}
	if cols == 0 {
		return 1, n, availW, availH / float32(n)
	}
	return cols, rows, cellW, cellH
}

func (l *responsiveGridLayout) Layout(objects []fyne.CanvasObject, size fyne.Size) {
	visible := make([]fyne.CanvasObject, 0, len(objects))
	for _, o := range objects {
		if o.Visible() {
			visible = append(visible, o)
		}
	}
	n := len(visible)
	if n == 0 {
		return
	}
	cols, rows, cellW, cellH := computeBestGridDims(n, size.Width, size.Height, l.gap)
	cellW = float32(math.Floor(float64(cellW)))
	cellH = float32(math.Floor(float64(cellH)))

	totalH := float32(rows)*cellH + float32(rows-1)*l.gap
	offsetY := float32(math.Max(0, float64((size.Height-totalH)/2)))

	for idx, obj := range visible {
		row := idx / cols
		col := idx % cols
		itemsInRow := cols
		if row == rows-1 {
			if rem := n % cols; rem != 0 {
				itemsInRow = rem
			}
		}
		rowW := float32(itemsInRow)*cellW + float32(itemsInRow-1)*l.gap
		offsetX := float32(math.Max(0, float64((size.Width-rowW)/2)))

		x := offsetX + float32(col)*(cellW+l.gap)
		y := offsetY + float32(row)*(cellH+l.gap)
		obj.Move(fyne.NewPos(x, y))
		obj.Resize(fyne.NewSize(cellW, cellH))
	}
}

func (l *responsiveGridLayout) MinSize(_ []fyne.CanvasObject) fyne.Size {
	return fyne.NewSize(minGridTileW, minGridTileH)
}

// presenterStageLayout arranges child 0 (primary stage) above child 1 (optional bottom strip).
type presenterStageLayout struct {
	gap float32
}

func clampF32(v, lo, hi float32) float32 {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

func (l *presenterStageLayout) Layout(objects []fyne.CanvasObject, size fyne.Size) {
	if len(objects) == 0 {
		return
	}
	primary := objects[0]
	var strip fyne.CanvasObject
	if len(objects) > 1 && objects[1].Visible() {
		strip = objects[1]
	}
	if strip == nil {
		primary.Move(fyne.NewPos(0, 0))
		primary.Resize(size)
		return
	}

	stripH := clampF32(size.Height*stripRatio, minStripHeight, maxStripHeight)
	primaryH := size.Height - stripH - l.gap
	if primaryH < minGridTileH {
		primaryH = fyne.Max(0, size.Height-stripH-l.gap)
	}
	primary.Move(fyne.NewPos(0, 0))
	primary.Resize(fyne.NewSize(size.Width, primaryH))

	strip.Move(fyne.NewPos(0, size.Height-stripH))
	strip.Resize(fyne.NewSize(size.Width, stripH))
}

func (l *presenterStageLayout) MinSize(_ []fyne.CanvasObject) fyne.Size {
	return fyne.NewSize(minGridTileW, minGridTileH+minStripHeight+l.gap)
}

// centeredStripLayout lays out compact horizontal tiles, centering them when narrower than viewport.
type centeredStripLayout struct {
	gap float32
}

func (l *centeredStripLayout) tileSize(stripH float32) (float32, float32) {
	h := fyne.Max(minStripHeight-4, stripH-4)
	w := clampF32(h*targetAspect, minStripTileW, maxStripTileW)
	return w, h
}

func (l *centeredStripLayout) Layout(objects []fyne.CanvasObject, size fyne.Size) {
	visible := make([]fyne.CanvasObject, 0, len(objects))
	for _, o := range objects {
		if o.Visible() {
			visible = append(visible, o)
		}
	}
	n := len(visible)
	if n == 0 {
		return
	}
	tw, th := l.tileSize(size.Height)
	totalW := float32(n)*tw + float32(n-1)*l.gap
	offsetX := float32(0)
	if totalW < size.Width {
		offsetX = (size.Width - totalW) / 2
	}
	offsetY := fyne.Max(0, (size.Height-th)/2)
	for i, obj := range visible {
		x := offsetX + float32(i)*(tw+l.gap)
		obj.Move(fyne.NewPos(x, offsetY))
		obj.Resize(fyne.NewSize(tw, th))
	}
}

func (l *centeredStripLayout) MinSize(objects []fyne.CanvasObject) fyne.Size {
	n := 0
	for _, o := range objects {
		if o.Visible() {
			n++
		}
	}
	if n == 0 {
		return fyne.NewSize(0, minStripHeight)
	}
	tw, th := l.tileSize(minStripHeight)
	return fyne.NewSize(float32(n)*tw+float32(n-1)*l.gap, th+4)
}
