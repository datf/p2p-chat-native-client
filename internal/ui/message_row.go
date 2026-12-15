package ui

import (
	"image/color"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/driver/desktop"
	"fyne.io/fyne/v2/layout"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"
	"github.com/datf/p2p-chat-native-client/internal/store"
)

var e2eeLockResource = theme.NewPrimaryThemedResource(fyne.NewStaticResource("e2ee-lock.svg", []byte(
	`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="currentColor">`+
		`<path d="M18 8h-1V6c0-2.76-2.24-5-5-5S7 3.24 7 6v2H6c-1.1 0-2 .9-2 2v10c0 1.1.9 2 2 2h12c1.1 0 2-.9 2-2V10c0-1.1-.9-2-2-2zm-6 9c-1.1 0-2-.9-2-2s.9-2 2-2 2 .9 2 2-.9 2-2 2zm3.1-9H8.9V6c0-1.71 1.39-3.1 3.1-3.1 1.71 0 3.1 1.39 3.1 3.1v2z"/>`+
		`</svg>`,
)))

// hoverMenuButton keeps hover state synchronized with its parent MessageRowWidget
// so moving the cursor from the message row onto the ⋮ button never flickers.
type hoverMenuButton struct {
	widget.Button
	onHover func(hovered bool)
}

func newHoverMenuButton(onTap func(), onHover func(bool)) *hoverMenuButton {
	b := &hoverMenuButton{onHover: onHover}
	b.Icon = theme.MoreVerticalIcon()
	b.Importance = widget.LowImportance
	b.OnTapped = onTap
	b.ExtendBaseWidget(b)
	return b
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

// MessageRowWidget renders a single chat message row with desktop hover ⋮ menu,
// right-click & mobile tap-and-hold (SecondaryTappable), and inline edit replacement.
type MessageRowWidget struct {
	widget.BaseWidget

	cardBg     *canvas.Rectangle
	sysIcon    *widget.Icon
	avatarImg  *canvas.Image
	authorLbl  *widget.Label
	claimedLbl *widget.Label
	tsLbl      *widget.Label
	secondBtn  *widget.Button
	actionBtn  *widget.Button
	menuBtn    *hoverMenuButton
	bodyLbl    *widget.Label
	editEntry  *ChatMultiLineEntry
	saveBtn    *widget.Button
	cancelBtn  *widget.Button
	editBox    *fyne.Container
	prog       *widget.ProgressBar
	preview    *canvas.Image
	topRow     *fyne.Container
	content    *fyne.Container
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

	w.cardBg = canvas.NewRectangle(color.NRGBA{R: 0x1E, G: 0x29, B: 0x3B, A: 0xC8})
	w.cardBg.CornerRadius = 8
	w.cardBg.StrokeColor = color.NRGBA{R: 0x4E, G: 0xDE, B: 0xA3, A: 0x66}
	w.cardBg.StrokeWidth = 1.2
	w.cardBg.Hide()

	w.sysIcon = widget.NewIcon(e2eeLockResource)
	w.sysIcon.Hide()

	w.avatarImg = canvas.NewImageFromImage(nil)
	w.avatarImg.FillMode = canvas.ImageFillContain
	w.avatarImg.ScaleMode = canvas.ImageScaleSmooth
	w.avatarImg.SetMinSize(fyne.NewSize(20, 20))
	w.avatarImg.Hide()

	w.authorLbl = widget.NewLabelWithStyle("author", fyne.TextAlignLeading, fyne.TextStyle{Bold: true})
	w.claimedLbl = widget.NewLabelWithStyle("✓ Claimed", fyne.TextAlignLeading, fyne.TextStyle{Bold: true})
	w.claimedLbl.Importance = widget.SuccessImportance
	w.claimedLbl.Hide()
	w.tsLbl = widget.NewLabel("00:00")
	w.bodyLbl = widget.NewLabel("message")
	w.bodyLbl.Wrapping = fyne.TextWrapWord

	w.prog = widget.NewProgressBar()
	w.prog.Hide()

	w.actionBtn = widget.NewButton("Download", nil)
	w.actionBtn.Hide()
	w.secondBtn = widget.NewButton("Open", nil)
	w.secondBtn.Hide()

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

	w.editEntry = NewChatMultiLineEntry(nil)
	w.editEntry.SetPlaceHolder("Edit message... (Enter to save, Shift+Enter for new line, Esc to cancel)")
	w.saveBtn = widget.NewButton("Save", nil)
	w.saveBtn.Importance = widget.HighImportance
	w.cancelBtn = widget.NewButton("Cancel", nil)
	editActions := container.NewHBox(layout.NewSpacer(), w.cancelBtn, w.saveBtn)
	w.editBox = container.NewVBox(w.editEntry, editActions)
	w.editBox.Hide()

	w.preview = canvas.NewImageFromImage(nil)
	w.preview.FillMode = canvas.ImageFillContain
	w.preview.ScaleMode = canvas.ImageScaleSmooth
	w.preview.SetMinSize(fyne.NewSize(220, 140))
	w.preview.Hide()

	w.topRow = container.NewHBox(w.sysIcon, w.avatarImg, w.authorLbl, w.claimedLbl, w.tsLbl, layout.NewSpacer(), w.secondBtn, w.actionBtn, w.menuBtn)
	w.content = container.NewVBox(w.topRow, w.bodyLbl, w.editBox, w.prog, w.preview)
	w.root = container.NewStack(w.cardBg, container.NewPadded(w.content))
	w.ExtendBaseWidget(w)
	return w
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
