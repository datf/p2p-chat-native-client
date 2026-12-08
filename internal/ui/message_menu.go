package ui

import (
	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"
	"github.com/datf/p2p-chat-native-client/internal/store"
)

// MessageMenuCallbacks holds actions invoked from a message context menu.
type MessageMenuCallbacks struct {
	OnCopied func()
	OnEdit   func(item store.MessageItem)
	OnDelete func(item store.MessageItem)
}

// ShowMessageContextPopUp displays Copy, Edit, and Delete actions for a chat message.
func ShowMessageContextPopUp(win fyne.Window, item store.MessageItem, locked bool, pos fyne.Position, cb MessageMenuCallbacks) *widget.PopUp {
	if win == nil || item.Kind == store.MessageSystem || item.Deleted {
		return nil
	}

	var pop *widget.PopUp
	dismiss := func() {
		if pop != nil {
			pop.Hide()
		}
	}

	copyText := item.Text
	if item.Kind == store.MessageAttachment && item.FileName != "" {
		copyText = item.FileName
	}

	var items []fyne.CanvasObject
	copyBtn := widget.NewButtonWithIcon("Copy", theme.ContentCopyIcon(), func() {
		dismiss()
		if app := fyne.CurrentApp(); app != nil && app.Clipboard() != nil {
			app.Clipboard().SetContent(copyText)
		} else if win.Clipboard() != nil {
			win.Clipboard().SetContent(copyText)
		}
		if cb.OnCopied != nil {
			cb.OnCopied()
		}
	})
	copyBtn.Alignment = widget.ButtonAlignLeading
	items = append(items, copyBtn)

	canMutate := item.IsSelf && item.Kind == store.MessageText && !item.Deleted && !locked
	if canMutate && cb.OnEdit != nil {
		itemCopy := item
		editBtn := widget.NewButtonWithIcon("Edit", theme.DocumentCreateIcon(), func() {
			dismiss()
			cb.OnEdit(itemCopy)
		})
		editBtn.Alignment = widget.ButtonAlignLeading
		items = append(items, editBtn)
	}
	if canMutate && cb.OnDelete != nil {
		itemCopy := item
		delBtn := widget.NewButtonWithIcon("Delete", theme.DeleteIcon(), func() {
			dismiss()
			ShowDeleteMessageDialog(win, func() {
				cb.OnDelete(itemCopy)
			})
		})
		delBtn.Alignment = widget.ButtonAlignLeading
		delBtn.Importance = widget.DangerImportance
		items = append(items, widget.NewSeparator(), delBtn)
	}

	content := container.NewPadded(container.NewVBox(items...))
	pop = widget.NewPopUp(content, win.Canvas())
	popSz := pop.MinSize()
	if popSz.Width < 180 {
		popSz.Width = 180
	}
	pop.Resize(popSz)

	canvasSz := win.Canvas().Size()
	clamped := pos
	if canvasSz.Width > 0 && clamped.X+popSz.Width > canvasSz.Width-8 {
		clamped.X = fyne.Max(8, canvasSz.Width-popSz.Width-8)
	}
	if canvasSz.Height > 0 && clamped.Y+popSz.Height > canvasSz.Height-8 {
		clamped.Y = fyne.Max(8, canvasSz.Height-popSz.Height-8)
	}
	if clamped.X < 8 {
		clamped.X = 8
	}
	if clamped.Y < 8 {
		clamped.Y = 8
	}
	pop.ShowAtPosition(clamped)
	return pop
}
