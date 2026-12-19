package ui

import (
	"fmt"
	"hash/fnv"
	"image"
	"image/color"
	"math"
	"strings"
	"sync"
	"sync/atomic"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/widget"
	evaui "github.com/datf/fyne-evaui"
	"github.com/datf/p2p-chat-native-client/internal/media"
	"github.com/datf/p2p-chat-native-client/internal/store"
)

// VideoFitMode controls how video fills a CallTile without ever stretching.
type VideoFitMode int

const (
	VideoFitContain VideoFitMode = iota // Default: fit entire feed with black letterbox bands
	VideoFitCover                       // Crop to fill tile while preserving aspect ratio
)

// AvatarBadge renders a sharp 0px-radius EVA-UI square monogram tile
// with a crisp Mint speaking border when active.
type AvatarBadge struct {
	widget.BaseWidget
	label    string
	seed     string
	speaking bool
	size     float32
}

// NewAvatarBadge creates a properly extended Fyne custom widget.
func NewAvatarBadge(seed string, size float32) *AvatarBadge {
	if size <= 0 {
		size = 24
	}
	a := &AvatarBadge{
		seed:  seed,
		label: initialsFromAddr(seed),
		size:  size,
	}
	a.ExtendBaseWidget(a)
	return a
}

// SetPeer updates the displayed peer identity and speaking border state.
func (a *AvatarBadge) SetPeer(seed string, speaking bool) {
	a.seed = seed
	a.label = initialsFromAddr(seed)
	a.speaking = speaking
	a.Refresh()
}

func (a *AvatarBadge) CreateRenderer() fyne.WidgetRenderer {
	bg := canvas.NewRectangle(evaui.Color(nil, evaui.ColorNamePanel))
	bg.CornerRadius = 0
	bg.StrokeWidth = 1

	txt := canvas.NewText(a.label, evaui.RoleColor(nil, evaui.RolePrimary))
	txt.Alignment = fyne.TextAlignCenter
	txt.TextStyle = fyne.TextStyle{Bold: true}
	txt.TextSize = max(a.size*0.44, 10)

	r := &avatarRenderer{
		avatar: a,
		bg:     bg,
		txt:    txt,
		objs:   []fyne.CanvasObject{bg, txt},
	}
	r.Refresh()
	return r
}

type avatarRenderer struct {
	avatar *AvatarBadge
	bg     *canvas.Rectangle
	txt    *canvas.Text
	objs   []fyne.CanvasObject
}

func (r *avatarRenderer) Layout(sz fyne.Size) {
	d := fyne.Min(sz.Width, sz.Height)
	pos := fyne.NewPos((sz.Width-d)/2, (sz.Height-d)/2)
	r.bg.Move(pos)
	r.bg.Resize(fyne.NewSize(d, d))
	tm := r.txt.MinSize()
	r.txt.Move(pos.Add(fyne.NewPos(0, (d-tm.Height)/2)))
	r.txt.Resize(fyne.NewSize(d, tm.Height))
}

func (r *avatarRenderer) MinSize() fyne.Size {
	return fyne.NewSize(r.avatar.size, r.avatar.size)
}

func (r *avatarRenderer) Refresh() {
	r.bg.FillColor = evaui.Color(nil, evaui.ColorNamePanel)
	r.txt.Text = r.avatar.label
	if r.avatar.speaking {
		mint := evaui.RoleColor(nil, evaui.RoleSecondary)
		r.bg.StrokeColor = mint
		r.bg.StrokeWidth = 2
		r.txt.Color = mint
	} else {
		r.bg.StrokeColor = evaui.Color(nil, evaui.ColorNameBorderSoft)
		r.bg.StrokeWidth = 1
		r.txt.Color = peerColor(r.avatar.seed)
	}
	r.bg.Refresh()
	r.txt.Refresh()
}

func (r *avatarRenderer) Objects() []fyne.CanvasObject { return r.objs }
func (r *avatarRenderer) Destroy()                     {}

// CallTile renders an active call participant:
//   - Camera-off / voice-only mode uses a full-bleed evaui.Card monolith tile (Speaking=Mint,
//     Muted=Muted, Pinned=Amber, Default=Neutral) with zero redundant bottom overlay.
//   - Video / screen-share mode renders a sharp 0px-radius frame with GPU-scaled canvas.Image
//     and a minimal bottom-left evaui.Badge.
//
// Both modes include a top-right compact ⋮ context menu button.
type CallTile struct {
	widget.BaseWidget
	mu             sync.Mutex
	participant    store.CallParticipant
	fitMode        VideoFitMode
	pinned         bool
	peerGain       float64
	onTap          func()
	onSecondaryTap func(pos fyne.Position)

	renderer       *callTileRenderer
	pendingFrame   atomic.Pointer[image.Image]
	frameScheduled atomic.Bool

	sourceFrame image.Image
	displayBufs [2]*image.RGBA
	displayIdx  int
	lastSize    fyne.Size
	lastDrawW   int
	lastDrawH   int
}

var (
	_ fyne.Tappable          = (*CallTile)(nil)
	_ fyne.SecondaryTappable = (*CallTile)(nil)
)

// NewCallTile constructs a CallTile widget defaulting to Fit (ImageFillContain) and GPU scaling.
func NewCallTile(p store.CallParticipant) *CallTile {
	t := &CallTile{
		participant: p,
		fitMode:     VideoFitContain,
		peerGain:    1.0,
	}
	t.ExtendBaseWidget(t)
	return t
}

// SetParticipant updates the tile's participant metadata and video frame.
func (t *CallTile) SetParticipant(p store.CallParticipant) {
	t.mu.Lock()
	t.participant = p
	t.mu.Unlock()
	t.Refresh()
}

// SetFitMode updates whether video fits with black letterbox bands or crops to fill (never stretches).
func (t *CallTile) SetFitMode(mode VideoFitMode) {
	t.mu.Lock()
	t.fitMode = mode
	r := t.renderer
	if r != nil {
		if mode == VideoFitCover {
			r.img.FillMode = canvas.ImageFillCover
		} else {
			r.img.FillMode = canvas.ImageFillContain
		}
		if t.sourceFrame != nil && (t.participant.HasVideo || t.participant.IsScreen) {
			r.img.Image = t.prepareDisplayFrame(t.sourceFrame)
		}
		r.img.Refresh()
	}
	t.mu.Unlock()
}

// FitMode returns the tile's active VideoFitMode.
func (t *CallTile) FitMode() VideoFitMode {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.fitMode
}

// SetPinned toggles the pinned highlight state.
func (t *CallTile) SetPinned(pinned bool) {
	t.mu.Lock()
	if t.pinned == pinned {
		t.mu.Unlock()
		return
	}
	t.pinned = pinned
	t.mu.Unlock()
	t.Refresh()
}

// SetPeerGain updates the remote peer gain indicator.
func (t *CallTile) SetPeerGain(gain float64) {
	t.mu.Lock()
	if math.Abs(t.peerGain-gain) < 0.005 {
		t.mu.Unlock()
		return
	}
	t.peerGain = gain
	t.mu.Unlock()
	t.Refresh()
}

// SetCallbacks wires primary tap (pin/unpin) and secondary tap / ⋮ menu handlers.
func (t *CallTile) SetCallbacks(onTap func(), onSecondaryTap func(pos fyne.Position)) {
	t.mu.Lock()
	t.onTap = onTap
	t.onSecondaryTap = onSecondaryTap
	if t.renderer != nil && t.renderer.card != nil {
		t.renderer.card.OnTapped = onTap
		t.renderer.card.OnSecondaryTapped = func(ev *fyne.PointEvent) {
			if onSecondaryTap != nil && ev != nil {
				onSecondaryTap(ev.AbsolutePosition)
			}
		}
	}
	t.mu.Unlock()
}

// CardTone returns the current evaui.CardTone for test inspection.
func (t *CallTile) CardTone() evaui.CardTone {
	t.mu.Lock()
	defer t.mu.Unlock()
	_, _, _, tone := t.computeCardStateLocked()
	return tone
}

// CardBottomLabel returns the current evaui.Card BottomLabel for test inspection.
func (t *CallTile) CardBottomLabel() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	_, _, bottom, _ := t.computeCardStateLocked()
	return bottom
}

// Tapped implements fyne.Tappable.
func (t *CallTile) Tapped(_ *fyne.PointEvent) {
	if t.onTap != nil {
		t.onTap()
	}
}

// TappedSecondary implements fyne.SecondaryTappable (right-click context menu).
func (t *CallTile) TappedSecondary(ev *fyne.PointEvent) {
	if t.onSecondaryTap != nil && ev != nil {
		t.onSecondaryTap(ev.AbsolutePosition)
	}
}

// SetFrameAsync schedules a coalesced, image-only texture refresh on the Fyne UI thread.
func (t *CallTile) SetFrameAsync(frame image.Image) {
	if frame == nil || !t.Visible() {
		return
	}
	t.pendingFrame.Store(&frame)
	if !t.frameScheduled.CompareAndSwap(false, true) {
		return
	}
	fyne.Do(func() {
		t.frameScheduled.Store(false)
		fp := t.pendingFrame.Swap(nil)
		if fp == nil || *fp == nil {
			return
		}
		t.mu.Lock()
		if t.renderer == nil || (!t.participant.HasVideo && !t.participant.IsScreen) {
			t.mu.Unlock()
			return
		}
		t.sourceFrame = *fp
		t.participant.Frame = *fp
		t.renderer.img.Image = t.prepareDisplayFrame(*fp)
		if !t.renderer.img.Visible() {
			t.renderer.videoFrame.Show()
			t.renderer.videoBg.Show()
			t.renderer.img.Show()
			t.renderer.videoBadge.Show()
			t.renderer.card.Hide()
		}
		t.renderer.img.Refresh()
		t.mu.Unlock()
	})
}

func (t *CallTile) computeCardStateLocked() (topLabel, centerText, bottomLabel string, tone evaui.CardTone) {
	p := t.participant
	name := p.DisplayName
	if name == "" {
		name = p.ShortAddr
	}
	if p.IsLocal && !strings.HasSuffix(name, "'s Screen") {
		name += " (YOU)"
	}
	topLabel = strings.ToUpper(name)
	if t.pinned {
		topLabel = "PINNED · " + topLabel
	}
	if !p.IsLocal && t.peerGain > 0 && math.Abs(t.peerGain-1.0) >= 0.005 {
		topLabel += fmt.Sprintf(" · %d%%", int(math.Round(t.peerGain*100)))
	}

	centerText = initialsFromNameOrAddr(p)

	switch {
	case p.IsSpeaking:
		tone = evaui.CardToneSpeaking
		if t.pinned {
			bottomLabel = "PINNED · SPEAKING"
		} else {
			bottomLabel = "SPEAKING"
		}
	case !p.IsLocal && t.peerGain <= 0:
		tone = evaui.CardToneMuted
		bottomLabel = "LOCALLY MUTED"
	case !p.HasAudio:
		tone = evaui.CardToneMuted
		bottomLabel = "MUTED"
	case t.pinned:
		tone = evaui.CardToneAmber
		bottomLabel = "PINNED · SOUND ON"
	default:
		tone = evaui.CardToneDefault
		bottomLabel = "SOUND ON"
	}
	return topLabel, centerText, bottomLabel, tone
}

// computeDrawnVideoPixels computes the physical pixel dimensions the image occupies
// inside a viewport (vpW x vpH) for Fit (Contain) vs Crop (Cover), never upscaling.
func computeDrawnVideoPixels(srcW, srcH, vpW, vpH int, fitMode VideoFitMode) (int, int) {
	if srcW <= 0 || srcH <= 0 || vpW <= 0 || vpH <= 0 {
		return srcW, srcH
	}
	srcAspect := float64(srcW) / float64(srcH)
	vpAspect := float64(vpW) / float64(vpH)
	var drawW, drawH int
	if fitMode == VideoFitCover {
		if vpAspect > srcAspect {
			drawW = vpW
			drawH = int(math.Round(float64(vpW) / srcAspect))
		} else {
			drawH = vpH
			drawW = int(math.Round(float64(vpH) * srcAspect))
		}
	} else {
		if vpAspect > srcAspect {
			drawH = vpH
			drawW = int(math.Round(float64(vpH) * srcAspect))
		} else {
			drawW = vpW
			drawH = int(math.Round(float64(vpW) / srcAspect))
		}
	}
	if drawW > srcW || drawH > srcH {
		return srcW, srcH
	}
	return max(2, drawW), max(2, drawH)
}

func (t *CallTile) currentViewportPixels(sz fyne.Size) (int, int) {
	vidSz := fyne.NewSize(fyne.Max(0, sz.Width-4), fyne.Max(0, sz.Height-4))
	if vidSz.Width < 16 || vidSz.Height < 16 {
		return 0, 0
	}
	pixScale := float32(1.0)
	if app := fyne.CurrentApp(); app != nil && app.Driver() != nil {
		if c := app.Driver().CanvasForObject(t); c != nil && c.Scale() > 0 {
			pixScale = c.Scale()
		}
	}
	return int(math.Round(float64(vidSz.Width * pixScale))), int(math.Round(float64(vidSz.Height * pixScale)))
}

func (t *CallTile) prepareDisplayFrame(src image.Image) image.Image {
	rgba, ok := src.(*image.RGBA)
	if !ok || rgba == nil {
		return src
	}
	sb := rgba.Bounds()
	srcW, srcH := sb.Dx(), sb.Dy()
	if srcW < 16 || srcH < 16 {
		return src
	}
	vpW, vpH := t.currentViewportPixels(t.lastSize)
	if vpW < 16 || vpH < 16 {
		return src
	}
	drawW, drawH := computeDrawnVideoPixels(srcW, srcH, vpW, vpH, t.fitMode)

	// Only area-box downscale when minification exceeds 1.25x (where un-mipmapped GL_LINEAR drops lines).
	if srcW*4 <= drawW*5 && srcH*4 <= drawH*5 {
		t.lastDrawW, t.lastDrawH = srcW, srcH
		return src
	}
	buf := t.displayBufs[t.displayIdx]
	if buf == nil || buf.Bounds().Dx() != drawW || buf.Bounds().Dy() != drawH {
		buf = image.NewRGBA(image.Rect(0, 0, drawW, drawH))
		t.displayBufs[t.displayIdx] = buf
	}
	media.ScaleRGBAToRGBA(rgba, buf)
	t.displayIdx ^= 1
	t.lastDrawW, t.lastDrawH = drawW, drawH
	return buf
}

func (t *CallTile) CreateRenderer() fyne.WidgetRenderer {
	videoFrame := canvas.NewRectangle(color.Black)
	videoFrame.CornerRadius = 0
	videoFrame.StrokeWidth = 1

	videoBg := canvas.NewRectangle(color.Black)
	videoBg.CornerRadius = 0

	img := canvas.NewImageFromImage(t.participant.Frame)
	if t.fitMode == VideoFitCover {
		img.FillMode = canvas.ImageFillCover
	} else {
		img.FillMode = canvas.ImageFillContain
	}
	img.ScaleMode = canvas.ImageScaleFastest // GPU GL_LINEAR

	videoBadge := evaui.NewBadge("", evaui.BadgeMonolith)
	videoBadge.CutCorners = evaui.CornerTopRight

	card := evaui.NewCard("", "", "SOUND ON")
	card.OnTapped = t.onTap
	card.OnSecondaryTapped = func(ev *fyne.PointEvent) {
		if t.onSecondaryTap != nil && ev != nil {
			t.onSecondaryTap(ev.AbsolutePosition)
		}
	}

	var menuBtn *evaui.Button
	menuBtn = evaui.NewButton("⋮", evaui.RoleInformation, func() {
		if t.onSecondaryTap == nil {
			return
		}
		var pos fyne.Position
		if app := fyne.CurrentApp(); app != nil && app.Driver() != nil {
			pos = app.Driver().AbsolutePositionForObject(menuBtn)
			pos.Y += menuBtn.Size().Height
		}
		t.onSecondaryTap(pos)
	})
	menuBtn.Compact = true

	r := &callTileRenderer{
		tile:       t,
		videoFrame: videoFrame,
		videoBg:    videoBg,
		img:        img,
		videoBadge: videoBadge,
		card:       card,
		menuBtn:    menuBtn,
		objs:       []fyne.CanvasObject{card, videoFrame, videoBg, img, videoBadge, menuBtn},
	}
	t.mu.Lock()
	t.renderer = r
	t.mu.Unlock()
	r.Refresh()
	return r
}

type callTileRenderer struct {
	tile       *CallTile
	videoFrame *canvas.Rectangle
	videoBg    *canvas.Rectangle
	img        *canvas.Image
	videoBadge *evaui.Badge
	card       *evaui.Card
	menuBtn    *evaui.Button
	objs       []fyne.CanvasObject
}

func (r *callTileRenderer) Layout(sz fyne.Size) {
	r.tile.mu.Lock()
	defer r.tile.mu.Unlock()
	r.layoutLocked(sz)
}

func (r *callTileRenderer) layoutLocked(sz fyne.Size) {
	r.tile.lastSize = sz

	r.card.Move(fyne.NewPos(0, 0))
	r.card.Resize(sz)

	r.videoFrame.Move(fyne.NewPos(0, 0))
	r.videoFrame.Resize(sz)

	inset := float32(2)
	vidPos := fyne.NewPos(inset, inset)
	vidSz := fyne.NewSize(fyne.Max(0, sz.Width-inset*2), fyne.Max(0, sz.Height-inset*2))
	r.videoBg.Move(vidPos)
	r.videoBg.Resize(vidSz)
	r.img.Move(vidPos)
	r.img.Resize(vidSz)

	// Minimal bottom-left badge on live video/screen feeds.
	bm := r.videoBadge.MinSize()
	r.videoBadge.Move(fyne.NewPos(6, fyne.Max(6, sz.Height-bm.Height-6)))
	r.videoBadge.Resize(bm)

	// Top-right compact ⋮ options button in both monolith and video modes.
	btnSz := fyne.NewSize(28, 28)
	r.menuBtn.Move(fyne.NewPos(fyne.Max(4, sz.Width-btnSz.Width-6), 6))
	r.menuBtn.Resize(btnSz)

	// Re-sharpen paused/static video when pane size changes significantly.
	if r.tile.sourceFrame != nil && (r.tile.participant.HasVideo || r.tile.participant.IsScreen) {
		if rgba, ok := r.tile.sourceFrame.(*image.RGBA); ok && rgba != nil {
			vpW, vpH := r.tile.currentViewportPixels(sz)
			if vpW >= 16 && vpH >= 16 {
				sb := rgba.Bounds()
				drawW, drawH := computeDrawnVideoPixels(sb.Dx(), sb.Dy(), vpW, vpH, r.tile.fitMode)
				targetW, targetH := drawW, drawH
				if sb.Dx()*4 <= drawW*5 && sb.Dy()*4 <= drawH*5 {
					targetW, targetH = sb.Dx(), sb.Dy()
				}
				if absInt(targetW-r.tile.lastDrawW) > 8 || absInt(targetH-r.tile.lastDrawH) > 8 {
					r.img.Image = r.tile.prepareDisplayFrame(r.tile.sourceFrame)
					r.img.Refresh()
				}
			}
		}
	}
}

func absInt(v int) int {
	if v < 0 {
		return -v
	}
	return v
}

func (r *callTileRenderer) MinSize() fyne.Size {
	return fyne.NewSize(minGridTileW, minGridTileH)
}

func (r *callTileRenderer) Refresh() {
	r.tile.mu.Lock()
	defer r.tile.mu.Unlock()
	p := r.tile.participant

	if r.tile.fitMode == VideoFitCover {
		r.img.FillMode = canvas.ImageFillCover
	} else {
		r.img.FillMode = canvas.ImageFillContain
	}
	r.img.ScaleMode = canvas.ImageScaleFastest

	hasLiveFrame := (p.HasVideo || p.IsScreen) && p.Frame != nil
	if hasLiveFrame {
		r.tile.sourceFrame = p.Frame
		r.img.Image = r.tile.prepareDisplayFrame(p.Frame)
		r.card.Hide()
		r.videoFrame.Show()
		r.videoBg.Show()
		r.img.Show()
		r.videoBadge.Show()

		// Frame border: 2px Amber when pinned, 1px neutral default (speaking is indicated on the badge/card text).
		if r.tile.pinned {
			r.videoFrame.StrokeColor = evaui.RoleColor(nil, evaui.RolePrimary)
			r.videoFrame.StrokeWidth = 2
		} else {
			r.videoFrame.StrokeColor = evaui.Color(nil, evaui.ColorNameBorderSoft)
			r.videoFrame.StrokeWidth = 1
		}
		switch {
		case p.IsSpeaking:
			r.videoBadge.SetVariant(evaui.BadgeMint)
		case r.tile.pinned:
			r.videoBadge.SetVariant(evaui.BadgeAmber)
		default:
			r.videoBadge.SetVariant(evaui.BadgeMonolith)
		}

		label := p.DisplayName
		if label == "" {
			label = p.ShortAddr
		}
		if p.IsLocal && !strings.HasSuffix(label, "'s Screen") {
			label += " (YOU)"
		}
		tag := "CAM"
		if p.IsScreen {
			tag = "SCR"
		}
		badgeText := fmt.Sprintf("%s · %s", strings.ToUpper(label), tag)
		if r.tile.pinned {
			badgeText = "PIN · " + badgeText
		}
		r.videoBadge.SetText(badgeText)
		r.videoFrame.Refresh()
		r.img.Refresh()
	} else {
		r.tile.sourceFrame = nil
		r.tile.lastDrawW, r.tile.lastDrawH = 0, 0
		r.img.Image = nil
		r.videoFrame.Hide()
		r.videoBg.Hide()
		r.img.Hide()
		r.videoBadge.Hide()

		topLabel, centerText, bottomLabel, tone := r.tile.computeCardStateLocked()
		r.card.SetTone(tone)
		r.card.SetLabels(topLabel, centerText, bottomLabel)
		r.card.Show()
	}

	r.layoutLocked(r.tile.Size())
}

func (r *callTileRenderer) Objects() []fyne.CanvasObject { return r.objs }
func (r *callTileRenderer) Destroy() {
	if r.tile != nil {
		r.tile.mu.Lock()
		if r.tile.renderer == r {
			r.tile.renderer = nil
		}
		r.tile.mu.Unlock()
	}
}

func initialsFromNameOrAddr(p store.CallParticipant) string {
	name := strings.TrimSpace(p.DisplayName)
	name = strings.TrimSuffix(name, "'s Screen")
	if name != "" {
		parts := strings.Fields(name)
		if len(parts) >= 2 {
			r1 := []rune(parts[0])
			r2 := []rune(parts[1])
			if len(r1) > 0 && len(r2) > 0 {
				return strings.ToUpper(string(r1[0]) + string(r2[0]))
			}
		}
		runes := []rune(name)
		if len(runes) >= 2 {
			return strings.ToUpper(string(runes[:2]))
		}
		if len(runes) == 1 {
			return strings.ToUpper(string(runes[0]))
		}
	}
	return initialsFromAddr(stripTilePrefix(p.PeerAddr))
}

func initialsFromAddr(addr string) string {
	if len(addr) >= 2 {
		return strings.ToUpper(addr[:2])
	}
	if len(addr) == 1 {
		return strings.ToUpper(addr)
	}
	return "?"
}

var peerPalette = []color.NRGBA{
	{R: 0xf0, G: 0x87, B: 0x24, A: 0xff}, // Amber
	{R: 0x5e, G: 0xe3, B: 0x9b, A: 0xff}, // Mint
	{R: 0x4c, G: 0x96, B: 0xff, A: 0xff}, // Blue
	{R: 0xd5, G: 0xb4, B: 0x65, A: 0xff}, // Gold
	{R: 0xf4, G: 0xe8, B: 0xdc, A: 0xff}, // Cream
}

func peerColor(seed string) color.Color {
	h := fnv.New32a()
	_, _ = h.Write([]byte(seed))
	return peerPalette[int(h.Sum32())%len(peerPalette)]
}
