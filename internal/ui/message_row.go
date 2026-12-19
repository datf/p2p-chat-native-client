package ui

import (
	"image"
	"image/color"
	"strings"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/driver/desktop"
	"fyne.io/fyne/v2/layout"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"
	evaui "github.com/datf/fyne-evaui"
	"github.com/datf/p2p-chat-native-client/internal/store"
)

const (
	msgAvatarSize float32 = 34
	msgGutterGap  float32 = 10
	msgRowSidePad float32 = 6
)

// hoverMenuButton keeps hover state synchronized with its parent MessageRowWidget
// so moving the cursor from the message row onto the ⋮ button never flickers,
// and uses a fixed compact size matching the author header height so showing it
// never shifts or expands the row.
type hoverMenuButton struct {
	evaui.Button
	onHover func(hovered bool)
}

func newHoverMenuButton(onTap func(), onHover func(bool)) *hoverMenuButton {
	b := &hoverMenuButton{onHover: onHover}
	b.Label = "⋮"
	b.Role = evaui.RoleInformation
	b.Compact = true
	b.OnTapped = onTap
	b.ExtendBaseWidget(b)
	return b
}

func (b *hoverMenuButton) MinSize() fyne.Size {
	return fyne.NewSize(24, 20)
}

func (b *hoverMenuButton) MouseIn(ev *desktop.MouseEvent) {
	b.Button.MouseIn(ev)
	if b.onHover != nil {
		b.onHover(true)
	}
}

func (b *hoverMenuButton) MouseOut() {
	b.Button.MouseOut()
	if b.onHover != nil {
		b.onHover(false)
	}
}

// msgAvatarFrame renders a crisp 34x34 square avatar with a 1px role-colored border.
type msgAvatarFrame struct {
	widget.BaseWidget
	img   *canvas.Image
	frame *canvas.Rectangle
}

func newMsgAvatarFrame() *msgAvatarFrame {
	a := &msgAvatarFrame{
		img:   canvas.NewImageFromImage(nil),
		frame: canvas.NewRectangle(color.Transparent),
	}
	a.img.FillMode = canvas.ImageFillContain
	a.img.ScaleMode = canvas.ImageScaleSmooth
	a.frame.StrokeWidth = 1
	a.frame.StrokeColor = evaui.RoleColor(nil, evaui.RoleSecondary)
	a.ExtendBaseWidget(a)
	return a
}

func (a *msgAvatarFrame) SetAvatar(img image.Image, role evaui.Role) {
	a.img.Image = img
	a.frame.StrokeColor = evaui.RoleColor(nil, role)
	a.img.Refresh()
	a.frame.Refresh()
}

func (a *msgAvatarFrame) CreateRenderer() fyne.WidgetRenderer {
	return &msgAvatarRenderer{a: a, objs: []fyne.CanvasObject{a.img, a.frame}}
}

type msgAvatarRenderer struct {
	a    *msgAvatarFrame
	objs []fyne.CanvasObject
}

func (r *msgAvatarRenderer) MinSize() fyne.Size {
	return fyne.NewSize(msgAvatarSize, msgAvatarSize)
}

func (r *msgAvatarRenderer) Layout(size fyne.Size) {
	r.a.img.Move(fyne.NewPos(1, 1))
	r.a.img.Resize(fyne.NewSize(max(size.Width-2, 0), max(size.Height-2, 0)))
	r.a.frame.Move(fyne.NewPos(0, 0))
	r.a.frame.Resize(size)
}

func (r *msgAvatarRenderer) Refresh() {
	r.a.img.Refresh()
	r.a.frame.Refresh()
}

func (r *msgAvatarRenderer) Objects() []fyne.CanvasObject { return r.objs }
func (r *msgAvatarRenderer) Destroy()                     {}

// chatBodyText renders word-wrapped message lines with zero extra vertical padding
// and deterministic width-based MinSize calculation so widget.List heights never
// bloat or jump on hover.
type chatBodyText struct {
	widget.BaseWidget
	text      string
	italic    bool
	muted     bool
	wrapWidth float32
}

func newChatBodyText(text string) *chatBodyText {
	t := &chatBodyText{text: text}
	t.ExtendBaseWidget(t)
	return t
}

func (t *chatBodyText) SetContent(text string, italic, muted bool, wrapWidth float32) {
	t.text = text
	t.italic = italic
	t.muted = muted
	if wrapWidth > 0 {
		t.wrapWidth = wrapWidth
	}
	t.Refresh()
}

func (t *chatBodyText) CreateRenderer() fyne.WidgetRenderer {
	r := &chatBodyTextRenderer{t: t}
	r.Refresh()
	return r
}

type chatBodyTextRenderer struct {
	t       *chatBodyText
	lines   []*canvas.Text
	objects []fyne.CanvasObject
}

const chatBodyLineGap float32 = 3

func (r *chatBodyTextRenderer) effectiveWidth() float32 {
	if w := r.t.Size().Width; w > 40 {
		return w
	}
	if r.t.wrapWidth > 40 {
		return r.t.wrapWidth
	}
	return 360
}

func (r *chatBodyTextRenderer) textStyle() fyne.TextStyle {
	return fyne.TextStyle{Italic: r.t.italic}
}

func (r *chatBodyTextRenderer) textSize() float32 {
	return r.t.Theme().Size(theme.SizeNameText)
}

func (r *chatBodyTextRenderer) textColor() color.Color {
	if r.t.muted {
		return evaui.Color(r.t.Theme(), evaui.ColorNameMuted)
	}
	return evaui.Color(r.t.Theme(), theme.ColorNameForeground)
}

func (r *chatBodyTextRenderer) MinSize() fyne.Size {
	ts := r.textSize()
	style := r.textStyle()
	wrapped := wrapChatLines(r.t.text, r.effectiveWidth(), ts, style)
	lineH := fyne.MeasureText("Mg", ts, style).Height
	h := float32(len(wrapped))*lineH + float32(max(len(wrapped)-1, 0))*chatBodyLineGap
	return fyne.NewSize(40, max(h, lineH))
}

func (r *chatBodyTextRenderer) syncLines(width float32) {
	ts := r.textSize()
	style := r.textStyle()
	col := r.textColor()
	wrapped := wrapChatLines(r.t.text, width, ts, style)

	if len(r.lines) != len(wrapped) {
		r.lines = make([]*canvas.Text, len(wrapped))
		r.objects = make([]fyne.CanvasObject, len(wrapped))
		for i := range wrapped {
			ct := canvas.NewText("", col)
			r.lines[i] = ct
			r.objects[i] = ct
		}
	}
	for i, line := range wrapped {
		ct := r.lines[i]
		ct.Text = line
		ct.TextSize = ts
		ct.TextStyle = style
		ct.Color = col
		ct.Refresh()
	}
}

func (r *chatBodyTextRenderer) Layout(size fyne.Size) {
	w := size.Width
	if w <= 0 {
		w = r.effectiveWidth()
	}
	r.syncLines(w)
	lineH := fyne.MeasureText("Mg", r.textSize(), r.textStyle()).Height
	y := float32(0)
	for i, ct := range r.lines {
		ct.Move(fyne.NewPos(0, y))
		ct.Resize(fyne.NewSize(w, lineH))
		y += lineH
		if i < len(r.lines)-1 {
			y += chatBodyLineGap
		}
	}
}

func (r *chatBodyTextRenderer) Refresh() {
	r.syncLines(r.effectiveWidth())
	if sz := r.t.Size(); sz.Width > 0 && sz.Height > 0 {
		r.Layout(sz)
	}
}

func (r *chatBodyTextRenderer) Objects() []fyne.CanvasObject { return r.objects }
func (r *chatBodyTextRenderer) Destroy()                     {}

func wrapChatLines(text string, maxW, textSize float32, style fyne.TextStyle) []string {
	if text == "" {
		return []string{""}
	}
	if maxW <= 20 {
		return strings.Split(text, "\n")
	}
	var out []string
	for _, para := range strings.Split(text, "\n") {
		if para == "" {
			out = append(out, "")
			continue
		}
		words := strings.Fields(para)
		if len(words) == 0 {
			out = append(out, "")
			continue
		}
		cur := words[0]
		for _, w := range words[1:] {
			cand := cur + " " + w
			if fyne.MeasureText(cand, textSize, style).Width <= maxW {
				cur = cand
			} else {
				out = append(out, cur)
				cur = w
			}
		}
		out = append(out, cur)
	}
	if len(out) == 0 {
		return []string{""}
	}
	return out
}

// msgUserRowLayout places leftCol on the left, panelInner in the flexible middle
// (reserving right space for menuBtn), and floats menuBtn at the top-right corner
// without ever contributing to row height so hover never shifts or expands lines.
type msgUserRowLayout struct{}

const msgMenuSlotW float32 = 26

func (l *msgUserRowLayout) MinSize(objs []fyne.CanvasObject) fyne.Size {
	if len(objs) < 2 {
		return fyne.NewSize(0, 0)
	}
	leftMin := objs[0].MinSize()
	bodyMin := objs[1].MinSize()
	return fyne.NewSize(leftMin.Width+bodyMin.Width+msgMenuSlotW, max(leftMin.Height, bodyMin.Height))
}

func (l *msgUserRowLayout) Layout(objs []fyne.CanvasObject, size fyne.Size) {
	if len(objs) < 2 {
		return
	}
	leftW := objs[0].MinSize().Width
	objs[0].Move(fyne.NewPos(0, 0))
	objs[0].Resize(fyne.NewSize(leftW, size.Height))

	bodyW := max(size.Width-leftW-msgMenuSlotW, 0)
	objs[1].Move(fyne.NewPos(leftW, 0))
	objs[1].Resize(fyne.NewSize(bodyW, size.Height))

	if len(objs) >= 3 {
		btnH := min(float32(20), size.Height)
		objs[2].Move(fyne.NewPos(max(size.Width-24, leftW), 0))
		objs[2].Resize(fyne.NewSize(24, btnH))
	}
}

// msgRowPadLayout adds clean vertical spacing (larger before a new sender group,
// tight for continuation lines from the same sender).
type msgRowPadLayout struct {
	topPad    float32
	bottomPad float32
	sidePad   float32
}

func (l *msgRowPadLayout) MinSize(objs []fyne.CanvasObject) fyne.Size {
	var w, h float32
	for _, o := range objs {
		if !o.Visible() {
			continue
		}
		m := o.MinSize()
		w = max(w, m.Width)
		h = max(h, m.Height)
	}
	return fyne.NewSize(w+l.sidePad*2, h+l.topPad+l.bottomPad)
}

func (l *msgRowPadLayout) Layout(objs []fyne.CanvasObject, size fyne.Size) {
	innerW := max(size.Width-l.sidePad*2, 0)
	innerH := max(size.Height-l.topPad-l.bottomPad, 0)
	for _, o := range objs {
		o.Move(fyne.NewPos(l.sidePad, l.topPad))
		o.Resize(fyne.NewSize(innerW, innerH))
	}
}

// MessageRowWidget renders a borderless EVA-UI chat row:
//   - System notices render as a compact inline evaui.Alert (AlertInfo).
//   - User/peer messages render a 34x34 left avatar, bold author name + muted inline
//     timestamp above the borderless message body. Consecutive messages from the same
//     author omit the avatar and header row so lines flow tightly beneath each other.
type MessageRowWidget struct {
	widget.BaseWidget

	// System message mode
	sysAlert *evaui.Alert

	// User/peer message mode
	userBox      *fyne.Container
	avatar       *msgAvatarFrame
	avatarGutter *fyne.Container
	authorTxt    *canvas.Text
	timeTxt      *canvas.Text
	menuBtn      *hoverMenuButton
	headerRow    *fyne.Container

	bodyTxt    *chatBodyText
	editEntry  *ChatMultiLineEntry
	saveBtn    *evaui.Button
	cancelBtn  *evaui.Button
	editBox    *fyne.Container
	prog       *evaui.Meter
	secondBtn  *evaui.Button
	actionBtn  *evaui.Button
	attachBtns *fyne.Container
	preview    *canvas.Image
	panelInner *fyne.Container
	padLayout  *msgRowPadLayout
	root       *fyne.Container

	mobile             bool
	boundMsgID         string
	boundItem          store.MessageItem
	boundEditMsgID     string
	suppressEditChange bool
	rowHovered         bool
	btnHovered         bool
	menuAllowed        bool
	editing            bool
	grouped            bool

	onOpenMenu func(item store.MessageItem, pos fyne.Position)
}

var (
	_ fyne.SecondaryTappable = (*MessageRowWidget)(nil)
	_ desktop.Hoverable      = (*MessageRowWidget)(nil)
)

// NewMessageRowWidget builds a reusable list template row for ChatFeedView.
func NewMessageRowWidget(mobile bool, onOpenMenu func(item store.MessageItem, pos fyne.Position)) *MessageRowWidget {
	w := &MessageRowWidget{
		mobile:     mobile,
		onOpenMenu: onOpenMenu,
	}

	w.sysAlert = evaui.NewAlert(evaui.AlertInfo, "SYSTEM // E2EE", "")
	w.sysAlert.Compact = true
	w.sysAlert.Hide()

	w.avatar = newMsgAvatarFrame()
	avatarSpacer := canvas.NewRectangle(color.Transparent)
	avatarSpacer.SetMinSize(fyne.NewSize(msgAvatarSize, 1))
	w.avatarGutter = container.NewVBox(container.NewStack(avatarSpacer, w.avatar))

	w.authorTxt = canvas.NewText("AUTHOR", evaui.Color(nil, theme.ColorNameForeground))
	w.authorTxt.TextStyle = fyne.TextStyle{Bold: true}
	w.authorTxt.TextSize = 15

	w.timeTxt = canvas.NewText("00:00", evaui.Color(nil, evaui.ColorNameMuted))
	w.timeTxt.TextStyle = fyne.TextStyle{Monospace: true}
	w.timeTxt.TextSize = 11

	w.menuBtn = newHoverMenuButton(func() {
		if !w.menuAllowed || w.onOpenMenu == nil {
			return
		}
		var pos fyne.Position
		if app := fyne.CurrentApp(); app != nil && app.Driver() != nil {
			pos = app.Driver().AbsolutePositionForObject(w.menuBtn)
			pos.Y += w.menuBtn.Size().Height
		}
		w.onOpenMenu(w.boundItem, pos)
	}, func(hovered bool) {
		w.btnHovered = hovered
		w.syncMenuBtnVisibility()
	})
	w.menuBtn.Hide()

	nameAndTime := container.NewHBox(w.authorTxt, container.NewCenter(w.timeTxt))
	w.headerRow = nameAndTime

	w.bodyTxt = newChatBodyText("message")

	w.prog = evaui.NewMeter(0)
	w.prog.Min = 0
	w.prog.Max = 1
	w.prog.Thickness = evaui.MeterSmall
	w.prog.Segments = 16
	w.prog.Tone = evaui.MeterToneMint
	w.prog.Hide()

	w.secondBtn = evaui.NewSolidButton("OPEN", evaui.RoleSecondary, nil)
	w.secondBtn.Compact = true
	w.secondBtn.Hide()

	w.actionBtn = evaui.NewSolidButton("DOWNLOAD", evaui.RoleSecondary, nil)
	w.actionBtn.Compact = true
	w.actionBtn.Hide()

	w.attachBtns = container.NewHBox(w.secondBtn, w.actionBtn)
	w.attachBtns.Hide()

	w.editEntry = NewChatMultiLineEntry(nil)
	w.editEntry.SetPlaceHolder("Edit message... (Enter to save, Shift+Enter for new line, Esc to cancel)")
	w.saveBtn = evaui.NewSolidButton("SAVE", evaui.RolePrimary, nil)
	w.saveBtn.Compact = true
	w.cancelBtn = evaui.NewButton("CANCEL", evaui.RoleAlert, nil)
	w.cancelBtn.Compact = true
	editActions := container.NewHBox(layout.NewSpacer(), w.cancelBtn, w.saveBtn)
	w.editBox = container.NewVBox(w.editEntry, editActions)
	w.editBox.Hide()

	w.preview = canvas.NewImageFromImage(nil)
	w.preview.FillMode = canvas.ImageFillContain
	w.preview.ScaleMode = canvas.ImageScaleSmooth
	w.preview.SetMinSize(fyne.NewSize(220, 140))
	w.preview.Hide()

	w.panelInner = container.New(&zeroGapVBoxLayout{}, w.headerRow, w.bodyTxt, w.editBox, w.prog, w.attachBtns, w.preview)

	gutterSpacer := canvas.NewRectangle(color.Transparent)
	gutterSpacer.SetMinSize(fyne.NewSize(msgGutterGap, 1))
	leftCol := container.NewHBox(w.avatarGutter, gutterSpacer)

	w.userBox = container.New(&msgUserRowLayout{}, leftCol, w.panelInner, w.menuBtn)
	w.padLayout = &msgRowPadLayout{topPad: 10, bottomPad: 2, sidePad: msgRowSidePad}
	w.root = container.New(w.padLayout, container.NewStack(w.sysAlert, w.userBox))
	w.ExtendBaseWidget(w)
	return w
}

// SetGrouped toggles continuation-line mode (hiding the avatar & author/time header
// and tightening top spacing when consecutive messages share the same author).
func (w *MessageRowWidget) SetGrouped(grouped bool) {
	w.grouped = grouped
	if grouped {
		w.avatar.Hide()
		w.headerRow.Hide()
		w.padLayout.topPad = 0
		w.padLayout.bottomPad = 1
	} else {
		w.avatar.Show()
		w.headerRow.Show()
		w.padLayout.topPad = 10
		w.padLayout.bottomPad = 1
	}
}

// CreateRenderer implements fyne.Widget.
func (w *MessageRowWidget) CreateRenderer() fyne.WidgetRenderer {
	return widget.NewSimpleRenderer(w.root)
}

// ResetHover clears hover state when widget.List recycles this row for a different message.
func (w *MessageRowWidget) ResetHover() {
	w.rowHovered = false
	w.btnHovered = false
	w.syncMenuBtnVisibility()
}

func (w *MessageRowWidget) syncMenuBtnVisibility() {
	if w.mobile || !w.menuAllowed || w.editing {
		w.menuBtn.Hide()
		return
	}
	if w.rowHovered || w.btnHovered {
		w.menuBtn.Show()
	} else {
		w.menuBtn.Hide()
	}
}

// MouseIn implements desktop.Hoverable.
func (w *MessageRowWidget) MouseIn(_ *desktop.MouseEvent) {
	w.rowHovered = true
	w.syncMenuBtnVisibility()
}

// MouseMoved implements desktop.Hoverable.
func (w *MessageRowWidget) MouseMoved(_ *desktop.MouseEvent) {}

// MouseOut implements desktop.Hoverable.
func (w *MessageRowWidget) MouseOut() {
	w.rowHovered = false
	w.syncMenuBtnVisibility()
}

// TappedSecondary implements fyne.SecondaryTappable (desktop right-click & mobile long-press).
func (w *MessageRowWidget) TappedSecondary(ev *fyne.PointEvent) {
	if !w.menuAllowed || w.editing || w.onOpenMenu == nil {
		return
	}
	var pos fyne.Position
	if ev != nil {
		pos = ev.AbsolutePosition
	}
	w.onOpenMenu(w.boundItem, pos)
}
