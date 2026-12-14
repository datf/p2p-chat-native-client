package ui

import (
	"bytes"
	"fmt"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/dialog"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"
	"github.com/datf/p2p-chat-native-client/internal/store"
	qrcode "github.com/skip2/go-qrcode"
)

// ShowInviteDialog displays a signed Cotilla invite link along with a scannable QR code.
func ShowInviteDialog(win fyne.Window, inviteLink string) {
	linkEntry := widget.NewMultiLineEntry()
	linkEntry.SetText(inviteLink)
	linkEntry.Wrapping = fyne.TextWrapBreak

	copyBtn := widget.NewButtonWithIcon("Copy Invite Link", theme.ContentCopyIcon(), func() {
		win.Clipboard().SetContent(inviteLink)
	})
	copyBtn.Importance = widget.HighImportance

	var items []fyne.CanvasObject
	if pngBytes, err := qrcode.Encode(inviteLink, qrcode.Medium, 220); err == nil {
		img := canvas.NewImageFromReader(bytes.NewReader(pngBytes), "invite-qr.png")
		img.FillMode = canvas.ImageFillContain
		img.SetMinSize(fyne.NewSize(220, 220))
		items = append(items, container.NewCenter(img))
	}
	items = append(items,
		widget.NewLabel("Share this signed, expiring invite link:"),
		linkEntry,
		copyBtn,
	)

	d := dialog.NewCustom("Invite Peers", "Close", container.NewVBox(items...), win)
	d.Resize(fyne.NewSize(460, 420))
	d.Show()
}

// ShowPeerDetailsDialog displays a peer's Ed25519 address and invite provenance.
func ShowPeerDetailsDialog(win fyne.Window, peer store.PeerInfo) {
	inviter := peer.InvitedBy
	if inviter == "" {
		inviter = "Unknown / Genesis"
	}
	copyBtn := widget.NewButtonWithIcon("Copy Public Key", theme.ContentCopyIcon(), func() {
		win.Clipboard().SetContent(peer.Address)
	})
	content := container.NewVBox(
		widget.NewLabelWithStyle("Peer Address (Ed25519)", fyne.TextAlignLeading, fyne.TextStyle{Bold: true}),
		widget.NewLabel(peer.Address),
		widget.NewLabelWithStyle("Invited By", fyne.TextAlignLeading, fyne.TextStyle{Bold: true}),
		widget.NewLabel(inviter),
		copyBtn,
	)
	peerTitle := peer.DisplayName
	if peerTitle == "" {
		peerTitle = peer.ShortAddr
	}
	dialog.NewCustom("Peer Details — "+peerTitle, "Close", content, win).Show()
}

// ShowEvictPeerDialog asks for confirmation and an optional reason before proposing an MLS eviction commit.
func ShowEvictPeerDialog(win fyne.Window, peer store.PeerInfo, onConfirm func(reason string)) {
	reasonEntry := widget.NewEntry()
	reasonEntry.SetPlaceHolder("Optional reason (e.g., spam)")
	peerLabel := peer.DisplayName
	if peerLabel == "" {
		peerLabel = peer.ShortAddr
	}
	form := []*widget.FormItem{
		widget.NewFormItem("Member", widget.NewLabel(peerLabel)),
		widget.NewFormItem("Reason", reasonEntry),
	}
	dialog.NewForm("Evict Member", "Evict & Rotate Key", "Cancel", form, func(ok bool) {
		if ok && onConfirm != nil {
			onConfirm(reasonEntry.Text)
		}
	}, win).Show()
}

// ShowDMInviteDialog prompts the user to accept or decline an incoming 1:1 DM invite.
func ShowDMInviteDialog(win fyne.Window, inv store.PendingDMInvite, onDecision func(accept bool)) {
	senderLabel := inv.Title
	if inv.Payload != nil && inv.Payload.SenderProfile != nil && inv.Payload.SenderProfile.DisplayName != "" {
		senderLabel = inv.Payload.SenderProfile.DisplayName
	}
	if senderLabel == "" || senderLabel == "Direct Message" {
		senderLabel = store.ShortAddr(inv.From)
	}
	msg := fmt.Sprintf("%s invited you to an isolated 1:1 encrypted DM.", senderLabel)
	dialog.NewConfirm("Direct Message Invitation", msg, func(accept bool) {
		if onDecision != nil {
			onDecision(accept)
		}
	}, win).Show()
}

// ShowEvictionNoticeDialog informs the user they were evicted from the group room
// while offering to stay connected for isolated 1:1 DMs or exit the room.
func ShowEvictionNoticeDialog(win fyne.Window, onExit func()) {
	d := dialog.NewConfirm(
		"Removed from Group Room",
		"You were evicted from the group channel. Your active 1:1 DMs remain cryptographically isolated and usable.\n\nExit the room now?",
		func(exit bool) {
			if exit && onExit != nil {
				onExit()
			}
		},
		win,
	)
	d.SetConfirmText("Exit Room")
	d.SetDismissText("Stay for DMs")
	d.Show()
}

// ShowLeaveConfirmDialog confirms before leaving the ephemeral burner room.
func ShowLeaveConfirmDialog(win fyne.Window, onLeave func()) {
	dialog.NewConfirm(
		"Leave Burner Room",
		"Leaving clears local in-memory room messages and disconnects from the mesh. Continue?",
		func(ok bool) {
			if ok && onLeave != nil {
				onLeave()
			}
		},
		win,
	).Show()
}

// ShowDeleteMessageDialog confirms before broadcasting a signed delete tombstone.
func ShowDeleteMessageDialog(win fyne.Window, onConfirm func()) {
	d := dialog.NewConfirm(
		"Delete Message?",
		"Delete this message for everyone in the conversation?",
		func(ok bool) {
			if ok && onConfirm != nil {
				onConfirm()
			}
		},
		win,
	)
	d.SetConfirmText("Delete")
	d.SetConfirmImportance(widget.DangerImportance)
	d.Show()
}
