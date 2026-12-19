package ui

import (
	"fyne.io/fyne/v2"
	evaui "github.com/datf/fyne-evaui"
	"github.com/datf/p2p-chat-native-client/internal/store"
)

// MessageMenuCallbacks holds actions invoked from a message context menu.
type MessageMenuCallbacks struct {
	OnCopied func()
	OnEdit   func(item store.MessageItem)
	OnDelete func(item store.MessageItem)
}

// ShowMessageContextPopUp displays an EVA-UI Information-role context menu with Copy, Edit, and Delete.
func ShowMessageContextPopUp(win fyne.Window, item store.MessageItem, locked bool, pos fyne.Position, cb MessageMenuCallbacks) *evaui.ContextMenu {
	if win == nil || item.Kind == store.MessageSystem || item.Deleted {
		return nil
	}

	copyText := item.Text
	if item.Kind == store.MessageAttachment && item.FileName != "" {
		copyText = item.FileName
	}

	items := []*fyne.MenuItem{
		fyne.NewMenuItem("COPY", func() {
			if app := fyne.CurrentApp(); app != nil && app.Clipboard() != nil {
				app.Clipboard().SetContent(copyText)
			} else if win.Clipboard() != nil {
				win.Clipboard().SetContent(copyText)
			}
			if cb.OnCopied != nil {
				cb.OnCopied()
			}
		}),
	}

	canMutate := item.IsSelf && item.Kind == store.MessageText && !item.Deleted && !locked
	if canMutate && cb.OnEdit != nil {
		itemCopy := item
		items = append(items, fyne.NewMenuItem("EDIT", func() {
			cb.OnEdit(itemCopy)
		}))
	}
	if canMutate && cb.OnDelete != nil {
		itemCopy := item
		items = append(items,
			fyne.NewMenuItemSeparator(),
			fyne.NewMenuItem("DELETE", func() {
				ShowDeleteMessageDialog(win, func() {
					cb.OnDelete(itemCopy)
				})
			}),
		)
	}

	menu := fyne.NewMenu("MESSAGE", items...)
	return evaui.ShowContextMenuWithRole(menu, win.Canvas(), pos, evaui.RoleInformation)
}
