package ui

import (
	"bytes"
	"fmt"
	"strings"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/widget"
	evaui "github.com/datf/fyne-evaui"
	"github.com/datf/p2p-chat-native-client/internal/store"
	qrcode "github.com/skip2/go-qrcode"
)

// ShowInviteDialog displays a signed Cotilla invite link along with a scannable QR code.
func ShowInviteDialog(win fyne.Window, inviteLink string) {
	if win == nil {
		return
	}
	linkEntry := widget.NewMultiLineEntry()
	linkEntry.SetText(inviteLink)
	linkEntry.Wrapping = fyne.TextWrapBreak
	linkEntry.SetMinRowsVisible(3)

	var items []fyne.CanvasObject
	if pngBytes, err := qrcode.Encode(inviteLink, qrcode.Medium, 220); err == nil {
		img := canvas.NewImageFromReader(bytes.NewReader(pngBytes), "invite-qr.png")
		img.FillMode = canvas.ImageFillContain
		img.SetMinSize(fyne.NewSize(200, 200))
		qrPanel := evaui.NewPanel("", evaui.RoleSecondary, container.NewCenter(img))
		qrPanel.Tight = true
		items = append(items, container.NewCenter(qrPanel))
	}
	items = append(items,
		widget.NewLabel("Share this signed, expiring invite link:"),
		linkEntry,
	)

	var dlg *evaui.Dialog
	closeBtn := evaui.NewButton("CLOSE", evaui.RoleInformation, func() {
		if dlg != nil {
			dlg.Hide()
		}
	})
	copyBtn := evaui.NewSolidButton("COPY INVITE LINK", evaui.RolePrimary, func() {
		win.Clipboard().SetContent(inviteLink)
	})

	dlg = evaui.NewDialog("INVITE PEERS", evaui.RoleSecondary, container.NewVBox(items...), closeBtn, copyBtn)
	dlg.Eyebrow = "ROOM INVITE"
	dlg.MinWidth = 460
	dlg.Show(win.Canvas())
}

// ShowPeerDetailsDialog displays a peer's Ed25519 address and invite provenance.
func ShowPeerDetailsDialog(win fyne.Window, peer store.PeerInfo) {
	if win == nil {
		return
	}
	inviter := peer.InvitedBy
	if inviter == "" {
		inviter = "Unknown / Genesis"
	}
	addrLbl := widget.NewLabel(peer.Address)
	addrLbl.Wrapping = fyne.TextWrapBreak
	invLbl := widget.NewLabel(inviter)
	invLbl.Wrapping = fyne.TextWrapBreak

	content := container.NewVBox(
		widget.NewLabelWithStyle("PEER ADDRESS (ED25519)", fyne.TextAlignLeading, fyne.TextStyle{Bold: true}),
		addrLbl,
		NewRule(),
		widget.NewLabelWithStyle("INVITED BY", fyne.TextAlignLeading, fyne.TextStyle{Bold: true}),
		invLbl,
	)
	peerTitle := peer.DisplayName
	if peerTitle == "" {
		peerTitle = peer.ShortAddr
	}

	var dlg *evaui.Dialog
	copyBtn := evaui.NewButton("COPY KEY", evaui.RoleInformation, func() {
		win.Clipboard().SetContent(peer.Address)
	})
	closeBtn := evaui.NewButton("CLOSE", evaui.RoleInformation, func() {
		if dlg != nil {
			dlg.Hide()
		}
	})

	dlg = evaui.NewDialog("PEER // "+strings.ToUpper(peerTitle), evaui.RoleInformation, content, copyBtn, closeBtn)
	dlg.Eyebrow = "CRYPTOGRAPHIC IDENTITY"
	dlg.Show(win.Canvas())
}

// ShowEvictPeerDialog asks for confirmation and an optional reason before proposing an MLS eviction commit.
func ShowEvictPeerDialog(win fyne.Window, peer store.PeerInfo, onConfirm func(reason string)) {
	if win == nil {
		return
	}
	reasonEntry := widget.NewEntry()
	reasonEntry.SetPlaceHolder("Optional reason (e.g., spam)")
	peerLabel := peer.DisplayName
	if peerLabel == "" {
		peerLabel = peer.ShortAddr
	}

	body := container.NewVBox(
		evaui.NewAlert(evaui.AlertDanger, "EVICT "+strings.ToUpper(peerLabel), "Proposes an MLS removal commit and rotates the group epoch key."),
		widget.NewLabelWithStyle("REASON (OPTIONAL)", fyne.TextAlignLeading, fyne.TextStyle{Bold: true}),
		reasonEntry,
	)

	var dlg *evaui.Dialog
	standDownBtn := evaui.NewButton("STAND DOWN", evaui.RoleAlert, func() {
		if dlg != nil {
			dlg.Hide()
		}
	})
	evictBtn := evaui.NewSolidButton("EVICT & ROTATE KEY", evaui.RoleAlert, func() {
		reason := reasonEntry.Text
		if dlg != nil {
			dlg.Hide()
		}
		if onConfirm != nil {
			onConfirm(reason)
		}
	})

	dlg = evaui.NewDialog("EVICT MEMBER", evaui.RoleAlert, body, standDownBtn, evictBtn)
	dlg.Eyebrow = "MLS REMOVAL // ALERT"
	dlg.Dismissible = false
	dlg.Show(win.Canvas())
}

// ShowDMInviteDialog prompts the user to accept or decline an incoming 1:1 DM invite.
func ShowDMInviteDialog(win fyne.Window, inv store.PendingDMInvite, onDecision func(accept bool)) {
	if win == nil {
		return
	}
	senderLabel := inv.Title
	if inv.Payload != nil && inv.Payload.SenderProfile != nil && inv.Payload.SenderProfile.DisplayName != "" {
		senderLabel = inv.Payload.SenderProfile.DisplayName
	}
	if senderLabel == "" || senderLabel == "Direct Message" {
		senderLabel = store.ShortAddr(inv.From)
	}
	msg := fmt.Sprintf("%s invited you to an isolated 1:1 encrypted DM.", senderLabel)

	var dlg *evaui.Dialog
	decided := false
	finish := func(accept bool) {
		if decided {
			return
		}
		decided = true
		if dlg != nil {
			dlg.Hide()
		}
		if onDecision != nil {
			onDecision(accept)
		}
	}

	declineBtn := evaui.NewButton("DECLINE", evaui.RoleAlert, func() { finish(false) })
	acceptBtn := evaui.NewSolidButton("ACCEPT DM", evaui.RolePrimary, func() { finish(true) })

	dlg = evaui.NewDialog("DIRECT MESSAGE INVITATION", evaui.RolePrimary, nil, declineBtn, acceptBtn)
	dlg.Eyebrow = "ISOLATED 1:1 CHANNEL"
	dlg.Subtitle = msg
	dlg.OnDismiss = func() {
		if !decided {
			decided = true
			if onDecision != nil {
				onDecision(false)
			}
		}
	}
	dlg.Show(win.Canvas())
}

// ShowEvictionNoticeDialog informs the user they were evicted from the group room
// while offering to stay connected for isolated 1:1 DMs or exit the room.
func ShowEvictionNoticeDialog(win fyne.Window, onExit func()) {
	if win == nil {
		return
	}
	var dlg *evaui.Dialog
	stayBtn := evaui.NewButton("STAY FOR DMs", evaui.RoleSecondary, func() {
		if dlg != nil {
			dlg.Hide()
		}
	})
	exitBtn := evaui.NewSolidButton("EXIT ROOM", evaui.RoleAlert, func() {
		if dlg != nil {
			dlg.Hide()
		}
		if onExit != nil {
			onExit()
		}
	})

	body := evaui.NewAlert(
		evaui.AlertDanger,
		"EVICTED FROM GROUP ROOM",
		"You were evicted from the group channel. Your active 1:1 DMs remain cryptographically isolated and usable.",
	)
	dlg = evaui.NewDialog("REMOVED FROM GROUP ROOM", evaui.RoleAlert, body, stayBtn, exitBtn)
	dlg.Eyebrow = "SECURITY // NOTICE"
	dlg.Dismissible = false
	dlg.Show(win.Canvas())
}

// ShowLeaveConfirmDialog confirms before leaving the ephemeral burner room.
func ShowLeaveConfirmDialog(win fyne.Window, onLeave func()) {
	if win == nil {
		return
	}
	dlg := evaui.NewConfirmDialog(
		"LEAVE BURNER ROOM",
		"Leaving clears local in-memory room messages and disconnects from the mesh. Continue?",
		"LEAVE ROOM",
		"STAY",
		evaui.RoleAlert,
		func(ok bool) {
			if ok && onLeave != nil {
				onLeave()
			}
		},
	)
	dlg.Eyebrow = "DISCONNECT // CONFIRM"
	dlg.Show(win.Canvas())
}

// ShowDeleteMessageDialog confirms before broadcasting a signed delete tombstone.
func ShowDeleteMessageDialog(win fyne.Window, onConfirm func()) {
	if win == nil {
		return
	}
	dlg := evaui.NewConfirmDialog(
		"DELETE MESSAGE?",
		"Delete this message for everyone in the conversation?",
		"DELETE",
		"CANCEL",
		evaui.RoleAlert,
		func(ok bool) {
			if ok && onConfirm != nil {
				onConfirm()
			}
		},
	)
	dlg.Eyebrow = "TOMBSTONE // CONFIRM"
	dlg.Show(win.Canvas())
}

// ShowImportProfileDialog opens an EVA-UI Alternative-role modal from the Landing screen
// offering returning users both Seed File import and Link Existing Device pairing.
func ShowImportProfileDialog(
	win fyne.Window,
	mobile bool,
	onImportSeedFile func(),
	onLinkDevice func(uri string) (string, error),
) {
	if win == nil {
		return
	}
	var dlg *evaui.Dialog

	importBtn := evaui.NewSolidButton("IMPORT SEED FILE", evaui.RoleAlternative, func() {
		if dlg != nil {
			dlg.Hide()
		}
		if onImportSeedFile != nil {
			onImportSeedFile()
		}
	})
	seedPanel := evaui.NewPanel("SEED BACKUP FILE", evaui.RoleAlternative, container.NewVBox(
		widget.NewLabel("Restore a previously exported Cotilla identity seed (.json or .txt)."),
		importBtn,
	))
	seedPanel.Tight = true

	uriEntry := widget.NewEntry()
	uriEntry.SetPlaceHolder("Paste cotilla-pair:// URI from existing device...")
	statusLbl := widget.NewLabel("")
	statusLbl.Wrapping = fyne.TextWrapWord

	linkBtn := evaui.NewSolidButton("LINK DEVICE", evaui.RoleAlternative, func() {
		uri := strings.TrimSpace(uriEntry.Text)
		if uri == "" || onLinkDevice == nil {
			return
		}
		statusLbl.SetText("Linking device...")
		go func() {
			msg, err := onLinkDevice(uri)
			fyne.Do(func() {
				if err != nil {
					statusLbl.SetText("Error: " + err.Error())
					return
				}
				if dlg != nil {
					dlg.Hide()
				}
				if msg != "" {
					ShowInfoDialog(win, "Device Linked", msg)
				}
			})
		}()
	})
	linkBtn.Disable()
	uriEntry.OnChanged = func(s string) {
		if strings.TrimSpace(s) == "" {
			linkBtn.Disable()
		} else {
			linkBtn.Enable()
		}
	}

	linkPanel := evaui.NewPanel("LINK EXISTING DEVICE", evaui.RoleAlternative, container.NewVBox(
		widget.NewLabel("Pair with an already claimed Cotilla device over an encrypted session."),
		uriEntry,
		statusLbl,
		linkBtn,
	))
	linkPanel.Tight = true

	closeBtn := evaui.NewButton("CLOSE", evaui.RoleInformation, func() {
		if dlg != nil {
			dlg.Hide()
		}
	})

	body := container.NewVBox(seedPanel, linkPanel)
	dlg = evaui.NewDialog("IMPORT PROFILE", evaui.RoleAlternative, body, closeBtn)
	dlg.Eyebrow = "RETURNING IDENTITY"
	dlg.FullScreen = mobile
	if !mobile {
		dlg.MinWidth = 480
	}
	dlg.Show(win.Canvas())
}
