package ui

import (
	"crypto/sha256"
	"image"
	"image/color"
	"strings"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"
	evaui "github.com/datf/fyne-evaui"
)

type themeBgRect struct {
	widget.BaseWidget
}

func newThemeBgRect() *themeBgRect {
	b := &themeBgRect{}
	b.ExtendBaseWidget(b)
	return b
}

func (b *themeBgRect) CreateRenderer() fyne.WidgetRenderer {
	rect := canvas.NewRectangle(evaui.Color(b.Theme(), theme.ColorNameBackground))
	return &themeBgRenderer{bg: b, rect: rect, objs: []fyne.CanvasObject{rect}}
}

type themeBgRenderer struct {
	bg   *themeBgRect
	rect *canvas.Rectangle
	objs []fyne.CanvasObject
}

func (r *themeBgRenderer) Layout(sz fyne.Size) {
	r.rect.Move(fyne.NewPos(0, 0))
	r.rect.Resize(sz)
}

func (r *themeBgRenderer) MinSize() fyne.Size           { return fyne.NewSize(0, 0) }
func (r *themeBgRenderer) Objects() []fyne.CanvasObject { return r.objs }
func (r *themeBgRenderer) Destroy()                     {}

func (r *themeBgRenderer) Refresh() {
	r.rect.FillColor = evaui.Color(r.bg.Theme(), theme.ColorNameBackground)
	r.rect.Refresh()
}

// newOpaqueChrome wraps a header/footer bar with an opaque theme background so
// scrolled center content painted underneath cannot bleed through it.
func newOpaqueChrome(content fyne.CanvasObject) fyne.CanvasObject {
	return container.NewStack(newThemeBgRect(), content)
}

// zeroGapVBoxLayout stacks visible children vertically with 0px gap,
// allowing chamfered evaui.Badges to sit pixel-flush atop evaui.Panels.
type zeroGapVBoxLayout struct{}

func (l *zeroGapVBoxLayout) MinSize(objs []fyne.CanvasObject) fyne.Size {
	var w, h float32
	for _, o := range objs {
		if !o.Visible() {
			continue
		}
		m := o.MinSize()
		if m.Width > w {
			w = m.Width
		}
		h += m.Height
	}
	return fyne.NewSize(w, h)
}

func (l *zeroGapVBoxLayout) Layout(objs []fyne.CanvasObject, size fyne.Size) {
	var y float32
	for _, o := range objs {
		if !o.Visible() {
			continue
		}
		h := o.MinSize().Height
		o.Move(fyne.NewPos(0, y))
		o.Resize(fyne.NewSize(size.Width, h))
		y += h
	}
}

// ShowErrorDialog displays an EVA-UI Alert-role modal dialog for an error.
func ShowErrorDialog(win fyne.Window, err error) {
	if win == nil || err == nil {
		return
	}
	var dlg *evaui.Dialog
	closeBtn := evaui.NewButton("CLOSE", evaui.RoleInformation, func() {
		if dlg != nil {
			dlg.Hide()
		}
	})
	body := evaui.NewAlert(evaui.AlertDanger, "OPERATION FAILED", err.Error())
	dlg = evaui.NewDialog("ERROR", evaui.RoleAlert, body, closeBtn)
	dlg.Eyebrow = "SYSTEM // ALERT"
	dlg.Show(win.Canvas())
}

// ShowInfoDialog displays an EVA-UI Information-role modal dialog.
func ShowInfoDialog(win fyne.Window, title, message string) {
	if win == nil {
		return
	}
	var dlg *evaui.Dialog
	closeBtn := evaui.NewButton("CLOSE", evaui.RoleInformation, func() {
		if dlg != nil {
			dlg.Hide()
		}
	})
	body := evaui.NewAlert(evaui.AlertInfo, strings.ToUpper(title), message)
	dlg = evaui.NewDialog(strings.ToUpper(title), evaui.RoleInformation, body, closeBtn)
	dlg.Eyebrow = "SYSTEM // NOTICE"
	dlg.Show(win.Canvas())
}

// NewRule returns a crisp 1px horizontal divider colored with evaui.ColorNameBorderSoft.
func NewRule() fyne.CanvasObject {
	r := canvas.NewRectangle(evaui.Color(nil, evaui.ColorNameBorderSoft))
	r.SetMinSize(fyne.NewSize(1, 1))
	return r
}

// NewRoleRule returns a crisp 1px horizontal divider colored with the given EVA-UI semantic role.
func NewRoleRule(role evaui.Role) fyne.CanvasObject {
	r := canvas.NewRectangle(evaui.RoleColor(nil, role))
	r.SetMinSize(fyne.NewSize(1, 1))
	return r
}

// NewAvatarImage generates a deterministic, sharp-edged geometric 5x5 symmetric
// identicon tile for peers without a custom avatar image.
func NewAvatarImage(seed string, size int) image.Image {
	if size <= 0 {
		size = 32
	}
	sum := sha256.Sum256([]byte(seed))

	// High-contrast EVA-inspired accent palette on dark obsidian plate.
	palette := []color.NRGBA{
		{R: 0xf0, G: 0x87, B: 0x24, A: 0xff}, // Amber
		{R: 0x5e, G: 0xe3, B: 0x9b, A: 0xff}, // Mint
		{R: 0x4c, G: 0x96, B: 0xff, A: 0xff}, // Blue
		{R: 0xd5, G: 0xb4, B: 0x65, A: 0xff}, // Gold
		{R: 0xf4, G: 0xe8, B: 0xdc, A: 0xff}, // Cream
	}
	fg := palette[int(sum[0])%len(palette)]
	bg := color.NRGBA{R: 0x12, G: 0x0b, B: 0x0d, A: 0xff}
	mid := color.NRGBA{
		R: uint8((int(fg.R) + int(bg.R)*2) / 3),
		G: uint8((int(fg.G) + int(bg.G)*2) / 3),
		B: uint8((int(fg.B) + int(bg.B)*2) / 3),
		A: 0xff,
	}

	img := image.NewNRGBA(image.Rect(0, 0, size, size))
	for y := 0; y < size; y++ {
		for x := 0; x < size; x++ {
			img.SetNRGBA(x, y, bg)
		}
	}

	const grid = 5
	pad := max(size/10, 2)
	cell := max((size-pad*2)/grid, 1)
	startX := (size - cell*grid) / 2
	startY := (size - cell*grid) / 2

	bitIdx := 0
	for gy := 0; gy < grid; gy++ {
		for gx := 0; gx < 3; gx++ {
			b := sum[1+(bitIdx/8)]
			on := (b>>(bitIdx%8))&1 == 1
			bitIdx++
			col := bg
			if on {
				col = fg
			} else if (gy+gx)%2 == 0 && (sum[6]>>(bitIdx%8))&1 == 1 {
				col = mid
			}
			if col == bg {
				continue
			}
			fillCell := func(cx, cy int) {
				x0 := startX + cx*cell
				y0 := startY + cy*cell
				for py := y0; py < y0+cell && py < size; py++ {
					for px := x0; px < x0+cell && px < size; px++ {
						img.SetNRGBA(px, py, col)
					}
				}
			}
			fillCell(gx, gy)
			if mirror := grid - 1 - gx; mirror != gx {
				fillCell(mirror, gy)
			}
		}
	}
	return img
}
