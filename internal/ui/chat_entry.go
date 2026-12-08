package ui

import (
	"strings"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/driver/desktop"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"
)

// ChatMultiLineEntry is a multi-line message composer that auto-expands from 1 to 4 visual lines,
// sends on Enter, and inserts a newline on Shift+Enter.
type ChatMultiLineEntry struct {
	widget.Entry
	OnSend    func()
	OnCancel  func()
	maxLines  int
	shiftHeld bool
}

// NewChatMultiLineEntry creates a multi-line auto-expanding chat entry.
func NewChatMultiLineEntry(onSend func()) *ChatMultiLineEntry {
	e := &ChatMultiLineEntry{
		OnSend:   onSend,
		maxLines: 4,
	}
	e.MultiLine = true
	e.Wrapping = fyne.TextWrapWord
	e.ExtendBaseWidget(e)
	return e
}

// KeyDown tracks Shift modifier press state for Shift+Enter newline insertion.
func (e *ChatMultiLineEntry) KeyDown(ev *fyne.KeyEvent) {
	if ev != nil && (ev.Name == desktop.KeyShiftLeft || ev.Name == desktop.KeyShiftRight) {
		e.shiftHeld = true
	}
	e.Entry.KeyDown(ev)
}

// KeyUp tracks Shift modifier release state.
func (e *ChatMultiLineEntry) KeyUp(ev *fyne.KeyEvent) {
	if ev != nil && (ev.Name == desktop.KeyShiftLeft || ev.Name == desktop.KeyShiftRight) {
		e.shiftHeld = false
	}
	e.Entry.KeyUp(ev)
}

// FocusLost resets tracked modifier state when the composer loses focus.
func (e *ChatMultiLineEntry) FocusLost() {
	e.shiftHeld = false
	e.Entry.FocusLost()
}

func (e *ChatMultiLineEntry) isShiftActive() bool {
	if e.shiftHeld {
		return true
	}
	if app := fyne.CurrentApp(); app != nil {
		if drv, ok := app.Driver().(desktop.Driver); ok {
			return drv.CurrentKeyModifiers()&fyne.KeyModifierShift != 0
		}
	}
	return false
}

// TypedKey submits on plain Enter/Return, inserts a newline on Shift+Enter,
// and cancels inline editing on Escape.
func (e *ChatMultiLineEntry) TypedKey(ev *fyne.KeyEvent) {
	if ev != nil && ev.Name == fyne.KeyEscape {
		if e.OnCancel != nil {
			e.OnCancel()
		}
		return
	}
	if ev != nil && (ev.Name == fyne.KeyReturn || ev.Name == fyne.KeyEnter) {
		if e.isShiftActive() {
			e.Entry.TypedKey(ev)
			return
		}
		if e.OnSend != nil {
			e.OnSend()
		}
		return
	}
	e.Entry.TypedKey(ev)
}

// TypedShortcut ignores Ctrl+Enter / Cmd+Enter so only plain Enter submits.
func (e *ChatMultiLineEntry) TypedShortcut(shortcut fyne.Shortcut) {
	if cs, ok := shortcut.(*desktop.CustomShortcut); ok {
		if (cs.KeyName == fyne.KeyReturn || cs.KeyName == fyne.KeyEnter) &&
			(cs.Modifier == fyne.KeyModifierControl || cs.Modifier == fyne.KeyModifierSuper) {
			return
		}
	}
	e.Entry.TypedShortcut(shortcut)
}

// MinSize grows dynamically between 1 and 4 visual lines before scrolling.
func (e *ChatMultiLineEntry) MinSize() fyne.Size {
	base := e.Entry.MinSize()
	lines := countVisualLines(e.Text, e.Size().Width, e.maxLines)
	if lines < 1 {
		lines = 1
	}
	if lines > e.maxLines {
		lines = e.maxLines
	}
	lineH := theme.TextSize() * 1.45
	pad := theme.InnerPadding() * 2
	targetH := float32(lines)*lineH + pad
	if targetH < 36 {
		targetH = 36
	}
	return fyne.NewSize(base.Width, targetH)
}

func countVisualLines(text string, width float32, maxLines int) int {
	if text == "" {
		return 1
	}
	paragraphs := strings.Split(text, "\n")
	total := 0
	avail := width - theme.InnerPadding()*2 - 8
	for _, p := range paragraphs {
		if p == "" || avail <= 40 {
			total++
		} else {
			sz := fyne.MeasureText(p, theme.TextSize(), fyne.TextStyle{})
			wrapped := int(sz.Width/avail) + 1
			if wrapped < 1 {
				wrapped = 1
			}
			total += wrapped
		}
		if total >= maxLines {
			return maxLines
		}
	}
	return total
}
