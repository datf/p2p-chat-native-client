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
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"
	"github.com/datf/p2p-chat-native-client/internal/media"
	"github.com/datf/p2p-chat-native-client/internal/store"
)

// VideoFitMode controls how video fills a CallTile without ever stretching.
type VideoFitMode int

const (
	VideoFitContain VideoFitMode = iota // Default: fit entire feed with black letterbox bands
	VideoFitCover                       // Crop to fill tile while preserving aspect ratio
)

// AvatarBadge renders a deterministic colored circle with 2-letter initials
// and an optional active-speaker halo ring.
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
		size = 32
	}
	a := &AvatarBadge{
		seed:  seed,
		label: initialsFromAddr(seed),
		size:  size,
	}
	a.ExtendBaseWidget(a)
	return a
}

// SetPeer updates the displayed peer identity and speaking halo state.
func (a *AvatarBadge) SetPeer(seed string, speaking bool) {
	a.seed = seed
	a.label = initialsFromAddr(seed)
	a.speaking = speaking
	a.Refresh()
}

func (a *AvatarBadge) CreateRenderer() fyne.WidgetRenderer {
	ring := canvas.NewCircle(color.Transparent)
	ring.StrokeWidth = 2.5
	bg := canvas.NewCircle(peerColor(a.seed))
	txt := canvas.NewText(a.label, color.White)
	txt.Alignment = fyne.TextAlignCenter
	txt.TextStyle = fyne.TextStyle{Bold: true}
	txt.TextSize = a.size * 0.38
	return &avatarRenderer{
		avatar: a,
		ring:   ring,
		bg:     bg,
		txt:    txt,
		objs:   []fyne.CanvasObject{ring, bg, txt},
	}
}

type avatarRenderer struct {
	avatar *AvatarBadge
	ring   *canvas.Circle
	bg     *canvas.Circle
	txt    *canvas.Text
	objs   []fyne.CanvasObject
}

func (r *avatarRenderer) Layout(sz fyne.Size) {
	d := fyne.Min(sz.Width, sz.Height)
	pos := fyne.NewPos((sz.Width-d)/2, (sz.Height-d)/2)
	r.ring.Move(pos)
	r.ring.Resize(fyne.NewSize(d, d))
	inset := float32(3)
	r.bg.Move(pos.Add(fyne.NewPos(inset, inset)))
	r.bg.Resize(fyne.NewSize(d-inset*2, d-inset*2))
	r.txt.Move(pos.Add(fyne.NewPos(0, (d-r.txt.MinSize().Height)/2)))
	r.txt.Resize(fyne.NewSize(d, r.txt.MinSize().Height))
}

func (r *avatarRenderer) MinSize() fyne.Size {
	return fyne.NewSize(r.avatar.size, r.avatar.size)
}

func (r *avatarRenderer) Refresh() {
	r.bg.FillColor = peerColor(r.avatar.seed)
	r.txt.Text = r.avatar.label
	if r.avatar.speaking {
		r.ring.StrokeColor = color.NRGBA{R: 0x22, G: 0xC5, B: 0x5E, A: 0xFF}
	} else {
		r.ring.StrokeColor = color.Transparent
	}
	r.ring.Refresh()
	r.bg.Refresh()
	r.txt.Refresh()
}

func (r *avatarRenderer) Objects() []fyne.CanvasObject { return r.objs }
func (r *avatarRenderer) Destroy()                     {}

// CallTile renders an active call participant's video frame or avatar fallback
// with speaking ring, Fit/Crop display mode, pinned/volume badges, and coalesced GPU frame updates.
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

// SetPinned toggles the PINNED overlay badge.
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

// SetPeerGain updates the tile's volume pill badge (shown when remote gain != 1.0).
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
	t.onTap = onTap
	t.onSecondaryTap = onSecondaryTap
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
			t.renderer.videoBg.Show()
			t.renderer.img.Show()
			t.renderer.avatar.Hide()
		}
		t.renderer.img.Refresh()
		t.mu.Unlock()
	})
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
	vidSz := fyne.NewSize(fyne.Max(0, sz.Width-8), fyne.Max(0, sz.Height-34))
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
	bg := canvas.NewRectangle(color.NRGBA{R: 0x1E, G: 0x29, B: 0x3B, A: 0xFF})
	bg.CornerRadius = 10
	bg.StrokeWidth = 2

	videoBg := canvas.NewRectangle(color.Black)
	videoBg.CornerRadius = 6

	img := canvas.NewImageFromImage(t.participant.Frame)
	if t.fitMode == VideoFitCover {
		img.FillMode = canvas.ImageFillCover
	} else {
		img.FillMode = canvas.ImageFillContain
	}
	img.ScaleMode = canvas.ImageScaleFastest // GPU GL_LINEAR; eliminates CPU Catmull-Rom scaling

	avatar := NewAvatarBadge(stripTilePrefix(t.participant.PeerAddr), 56)
	name := canvas.NewText("", color.White)
	name.TextStyle = fyne.TextStyle{Bold: true}
	name.TextSize = 13

	status := canvas.NewText("", color.NRGBA{R: 0xCB, G: 0xD5, B: 0xE1, A: 0xFF})
	status.TextSize = 11

	pinBg := canvas.NewRectangle(color.NRGBA{R: 0x4F, G: 0x46, B: 0xE5, A: 0xE0})
	pinBg.CornerRadius = 4
	pinTxt := canvas.NewText("PINNED", color.White)
	pinTxt.TextStyle = fyne.TextStyle{Bold: true}
	pinTxt.TextSize = 10

	volBg := canvas.NewRectangle(color.NRGBA{R: 0x0F, G: 0x17, B: 0x2A, A: 0xCC})
	volBg.CornerRadius = 4
	volTxt := canvas.NewText("", color.NRGBA{R: 0xF8, G: 0xFA, B: 0xFC, A: 0xFF})
	volTxt.TextStyle = fyne.TextStyle{Bold: true}
	volTxt.TextSize = 10

	var menuBtn *widget.Button
	menuBtn = widget.NewButtonWithIcon("", theme.MoreVerticalIcon(), func() {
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
	menuBtn.Importance = widget.LowImportance

	r := &callTileRenderer{
		tile:    t,
		bg:      bg,
		videoBg: videoBg,
		img:     img,
		avatar:  avatar,
		name:    name,
		status:  status,
		pinBg:   pinBg,
		pinTxt:  pinTxt,
		volBg:   volBg,
		volTxt:  volTxt,
		menuBtn: menuBtn,
		objs:    []fyne.CanvasObject{bg, videoBg, img, avatar, pinBg, pinTxt, volBg, volTxt, menuBtn, name, status},
	}
	t.mu.Lock()
	t.renderer = r
	t.mu.Unlock()
	r.Refresh()
	return r
}

type callTileRenderer struct {
	tile    *CallTile
	bg      *canvas.Rectangle
	videoBg *canvas.Rectangle
	img     *canvas.Image
	avatar  *AvatarBadge
	name    *canvas.Text
	status  *canvas.Text
	pinBg   *canvas.Rectangle
	pinTxt  *canvas.Text
	volBg   *canvas.Rectangle
	volTxt  *canvas.Text
	menuBtn *widget.Button
	objs    []fyne.CanvasObject
}

func (r *callTileRenderer) Layout(sz fyne.Size) {
	r.tile.mu.Lock()
	defer r.tile.mu.Unlock()
	r.layoutLocked(sz)
}

func (r *callTileRenderer) layoutLocked(sz fyne.Size) {
	r.tile.lastSize = sz
	r.bg.Move(fyne.NewPos(0, 0))
	r.bg.Resize(sz)

	vidPos := fyne.NewPos(4, 4)
	vidSz := fyne.NewSize(fyne.Max(0, sz.Width-8), fyne.Max(0, sz.Height-34))
	r.videoBg.Move(vidPos)
	r.videoBg.Resize(vidSz)
	r.img.Move(vidPos)
	r.img.Resize(vidSz)

	avSz := r.avatar.MinSize()
	r.avatar.Move(fyne.NewPos((sz.Width-avSz.Width)/2, (sz.Height-30-avSz.Height)/2))
	r.avatar.Resize(avSz)

	// Top-left badges: PINNED and volume override pill.
	bx := float32(10)
	by := float32(10)
	if r.tile.pinned {
		ts := r.pinTxt.MinSize()
		pw := ts.Width + 10
		ph := ts.Height + 4
		r.pinBg.Move(fyne.NewPos(bx, by))
		r.pinBg.Resize(fyne.NewSize(pw, ph))
		r.pinTxt.Move(fyne.NewPos(bx+5, by+2))
		bx += pw + 6
	}
	if !r.tile.participant.IsLocal && math.Abs(r.tile.peerGain-1.0) >= 0.005 {
		ts := r.volTxt.MinSize()
		vw := ts.Width + 10
		vh := ts.Height + 4
		r.volBg.Move(fyne.NewPos(bx, by))
		r.volBg.Resize(fyne.NewSize(vw, vh))
		r.volTxt.Move(fyne.NewPos(bx+5, by+2))
	}

	// Top-right discreet context menu button.
	btnSz := fyne.NewSize(26, 26)
	r.menuBtn.Move(fyne.NewPos(fyne.Max(4, sz.Width-btnSz.Width-8), 8))
	r.menuBtn.Resize(btnSz)

	r.name.Move(fyne.NewPos(10, sz.Height-26))
	r.status.Move(fyne.NewPos(sz.Width-r.status.MinSize().Width-10, sz.Height-24))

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
	if p.IsSpeaking {
		r.bg.StrokeColor = theme.Color(theme.ColorNameSuccess)
	} else {
		r.bg.StrokeColor = color.NRGBA{R: 0x33, G: 0x41, B: 0x55, A: 0xFF}
	}
	label := p.DisplayName
	if label == "" {
		label = p.ShortAddr
	}
	if p.IsLocal && !strings.HasSuffix(label, "'s Screen") {
		label += " (You)"
	}
	r.name.Text = label
	r.status.Text = formatCallMediaFlags(p)

	if r.tile.fitMode == VideoFitCover {
		r.img.FillMode = canvas.ImageFillCover
	} else {
		r.img.FillMode = canvas.ImageFillContain
	}
	r.img.ScaleMode = canvas.ImageScaleFastest

	if (p.HasVideo || p.IsScreen) && p.Frame != nil {
		r.tile.sourceFrame = p.Frame
		r.img.Image = r.tile.prepareDisplayFrame(p.Frame)
		r.videoBg.Show()
		r.img.Show()
		r.avatar.Hide()
		r.img.Refresh()
	} else {
		r.tile.sourceFrame = nil
		r.tile.lastDrawW, r.tile.lastDrawH = 0, 0
		r.img.Image = nil
		r.videoBg.Hide()
		r.img.Hide()
		r.avatar.SetPeer(stripTilePrefix(p.PeerAddr), p.IsSpeaking)
		r.avatar.Show()
	}

	if r.tile.pinned {
		r.pinBg.Show()
		r.pinTxt.Show()
	} else {
		r.pinBg.Hide()
		r.pinTxt.Hide()
	}

	if !p.IsLocal && math.Abs(r.tile.peerGain-1.0) >= 0.005 {
		if r.tile.peerGain <= 0 {
			r.volTxt.Text = "MUTED"
			r.volBg.FillColor = color.NRGBA{R: 0xDC, G: 0x26, B: 0x26, A: 0xE0}
		} else {
			r.volTxt.Text = fmt.Sprintf("%d%%", int(math.Round(r.tile.peerGain*100)))
			r.volBg.FillColor = color.NRGBA{R: 0x0F, G: 0x17, B: 0x2A, A: 0xCC}
		}
		r.volBg.Show()
		r.volTxt.Show()
		r.volBg.Refresh()
		r.volTxt.Refresh()
	} else {
		r.volBg.Hide()
		r.volTxt.Hide()
	}

	r.layoutLocked(r.tile.Size())
	r.bg.Refresh()
	r.name.Refresh()
	r.status.Refresh()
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

func formatCallMediaFlags(p store.CallParticipant) string {
	if p.IsScreen {
		return "SCR"
	}
	var flags []string
	if p.HasAudio {
		flags = append(flags, "MIC")
	} else {
		flags = append(flags, "MUTE")
	}
	if p.HasVideo {
		flags = append(flags, "CAM")
	}
	return strings.Join(flags, " · ")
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
	{R: 0x63, G: 0x66, B: 0xF1, A: 0xFF},
	{R: 0x0E, G: 0xA5, B: 0xE9, A: 0xFF},
	{R: 0x10, G: 0xB9, B: 0x81, A: 0xFF},
	{R: 0xF5, G: 0x9E, B: 0x0B, A: 0xFF},
	{R: 0xEC, G: 0x48, B: 0x99, A: 0xFF},
	{R: 0x8B, G: 0x5C, B: 0xF6, A: 0xFF},
}

func peerColor(seed string) color.Color {
	h := fnv.New32a()
	_, _ = h.Write([]byte(seed))
	return peerPalette[int(h.Sum32())%len(peerPalette)]
}
