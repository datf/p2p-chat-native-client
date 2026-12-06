package ui

import (
	"hash/fnv"
	"image/color"
	"strings"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"
	"github.com/datf/p2p-chat-native-client/internal/store"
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
// along with speaking indicator and media status badges.
type CallTile struct {
	widget.BaseWidget
	participant store.CallParticipant
}

// NewCallTile constructs a CallTile widget.
func NewCallTile(p store.CallParticipant) *CallTile {
	t := &CallTile{participant: p}
	t.ExtendBaseWidget(t)
	return t
}

// SetParticipant updates the tile's participant metadata and video frame.
func (t *CallTile) SetParticipant(p store.CallParticipant) {
	t.participant = p
	t.Refresh()
}

func (t *CallTile) CreateRenderer() fyne.WidgetRenderer {
	bg := canvas.NewRectangle(color.NRGBA{R: 0x1E, G: 0x29, B: 0x3B, A: 0xFF})
	bg.CornerRadius = 10
	bg.StrokeWidth = 2

	img := canvas.NewImageFromImage(t.participant.Frame)
	img.FillMode = canvas.ImageFillContain

	avatar := NewAvatarBadge(t.participant.PeerAddr, 56)
	name := canvas.NewText("", color.White)
	name.TextStyle = fyne.TextStyle{Bold: true}
	name.TextSize = 13

	status := canvas.NewText("", color.NRGBA{R: 0xCB, G: 0xD5, B: 0xE1, A: 0xFF})
	status.TextSize = 11

	r := &callTileRenderer{
		tile:   t,
		bg:     bg,
		img:    img,
		avatar: avatar,
		name:   name,
		status: status,
		objs:   []fyne.CanvasObject{bg, img, avatar, name, status},
	}
	r.Refresh()
	return r
}

type callTileRenderer struct {
	tile   *CallTile
	bg     *canvas.Rectangle
	img    *canvas.Image
	avatar *AvatarBadge
	name   *canvas.Text
	status *canvas.Text
	objs   []fyne.CanvasObject
}

func (r *callTileRenderer) Layout(sz fyne.Size) {
	r.bg.Move(fyne.NewPos(0, 0))
	r.bg.Resize(sz)

	r.img.Move(fyne.NewPos(4, 4))
	r.img.Resize(fyne.NewSize(sz.Width-8, sz.Height-34))

	avSz := r.avatar.MinSize()
	r.avatar.Move(fyne.NewPos((sz.Width-avSz.Width)/2, (sz.Height-30-avSz.Height)/2))
	r.avatar.Resize(avSz)

	r.name.Move(fyne.NewPos(10, sz.Height-26))
	r.status.Move(fyne.NewPos(sz.Width-r.status.MinSize().Width-10, sz.Height-24))
}

func (r *callTileRenderer) MinSize() fyne.Size {
	return fyne.NewSize(180, 140)
}

func (r *callTileRenderer) Refresh() {
	p := r.tile.participant
	if p.IsSpeaking {
		r.bg.StrokeColor = theme.Color(theme.ColorNameSuccess)
	} else {
		r.bg.StrokeColor = color.NRGBA{R: 0x33, G: 0x41, B: 0x55, A: 0xFF}
	}
	label := p.ShortAddr
	if p.IsLocal {
		label += " (You)"
	}
	r.name.Text = label
	r.status.Text = formatCallMediaFlags(p)

	if (p.HasVideo || p.IsScreen) && p.Frame != nil {
		r.img.Image = p.Frame
		r.img.Show()
		r.avatar.Hide()
		r.img.Refresh()
	} else {
		r.img.Image = nil
		r.img.Hide()
		r.avatar.SetPeer(p.PeerAddr, p.IsSpeaking)
		r.avatar.Show()
	}
	r.bg.Refresh()
	r.name.Refresh()
	r.status.Refresh()
}

func (r *callTileRenderer) Objects() []fyne.CanvasObject { return r.objs }
func (r *callTileRenderer) Destroy()                     {}

func formatCallMediaFlags(p store.CallParticipant) string {
	var flags []string
	if p.HasAudio {
		flags = append(flags, "MIC")
	} else {
		flags = append(flags, "MUTE")
	}
	if p.HasVideo {
		flags = append(flags, "CAM")
	}
	if p.IsScreen {
		flags = append(flags, "SCR")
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
