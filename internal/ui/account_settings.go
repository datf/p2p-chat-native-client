package ui

import (
	"bytes"
	"fmt"
	"image"
	_ "image/jpeg"
	"image/png"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/dialog"
	"fyne.io/fyne/v2/storage"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"
	"github.com/datf/p2p-chat-native-client/internal/session"
	"github.com/datf/p2p-chat-native-client/internal/store"
	"github.com/datf/p2p-chat-native-client/internal/vault"
	qrcode "github.com/skip2/go-qrcode"
)

// BuildAccountsPanel renders the multi-account vault, profile, and QR pairing controls.
func BuildAccountsPanel(win fyne.Window, mgr *session.Manager, acctMgr *session.AccountManager) fyne.CanvasObject {
	if acctMgr == nil {
		return widget.NewLabel("Account vault unavailable")
	}

	activeID := acctMgr.ActiveAccountID()
	statusLbl := widget.NewLabel("Session: Ephemeral (unclaimed)")
	if activeID != "" {
		shortID := activeID
		if len(shortID) > 16 {
			shortID = shortID[:16]
		}
		statusLbl.SetText(fmt.Sprintf("Session: Claimed (%s…)", shortID))
	}

	nameEntry := widget.NewEntry()
	nameEntry.SetPlaceHolder("Display name (max 64)")
	statusEntry := widget.NewEntry()
	statusEntry.SetPlaceHolder("Status message (claimed accounts only)")
	if activeID == "" {
		statusEntry.Disable()
	}

	saveProfileBtn := widget.NewButtonWithIcon("Save Profile", theme.ConfirmIcon(), func() {
		if err := acctMgr.UpdateProfile(nameEntry.Text, statusEntry.Text); err != nil {
			dialog.ShowError(err, win)
			return
		}
		dialog.ShowInformation("Profile Updated", "Your profile has been broadcast to active rooms.", win)
	})

	claimBtn := widget.NewButtonWithIcon("Claim Account", theme.AccountIcon(), func() {
		mnemonic, err := acctMgr.ClaimCurrentSession("", nameEntry.Text)
		if err != nil {
			dialog.ShowError(err, win)
			return
		}
		phraseLbl := widget.NewLabel(mnemonic)
		phraseLbl.Wrapping = fyne.TextWrapWord
		copyBtn := widget.NewButtonWithIcon("Copy 24-Word Phrase", theme.ContentCopyIcon(), func() {
			win.Clipboard().SetContent(mnemonic)
		})
		dialog.ShowCustom("Save Your 24-Word Recovery Phrase", "I Saved It",
			container.NewVBox(
				widget.NewLabel("Write down these 24 words to recover your Master Key:"),
				phraseLbl,
				copyBtn,
			), win)
	})

	pairQRBtn := widget.NewButtonWithIcon("Pair New Device (QR)", theme.ViewFullScreenIcon(), func() {
		uri, err := acctMgr.CreatePairingInvite()
		if err != nil {
			dialog.ShowError(err, win)
			return
		}
		ShowPairingQRDialog(win, uri)
	})

	joinPairEntry := widget.NewEntry()
	joinPairEntry.SetPlaceHolder("Paste cotilla-pair://v1/... pairing code")
	joinPairBtn := widget.NewButton("Link Device", func() {
		if joinPairEntry.Text == "" {
			return
		}
		sas, err := acctMgr.JoinWithPairingInvite(joinPairEntry.Text, "")
		if err != nil {
			dialog.ShowError(err, win)
			return
		}
		dialog.ShowInformation("Confirm SAS Code",
			fmt.Sprintf("Verify this 6-digit code matches on your existing device:\n\n%s", sas), win)
	})

	// Account switcher buttons
	switcherBox := container.NewVBox(
		widget.NewButton("Switch to Ephemeral Session", func() {
			if err := acctMgr.SwitchAccount(""); err != nil {
				dialog.ShowError(err, win)
			}
		}),
	)
	for _, acct := range acctMgr.Accounts() {
		a := acct
		label := a.DisplayName
		if a.Active {
			label += " (Active)"
		}
		switcherBox.Add(widget.NewButton(label, func() {
			if err := acctMgr.SwitchAccount(a.MasterPub); err != nil {
				dialog.ShowError(err, win)
			}
		}))
	}

	avatarBtn := widget.NewButtonWithIcon("Set Avatar", theme.FileImageIcon(), func() {
		fd := dialog.NewFileOpen(func(r fyne.URIReadCloser, err error) {
			if err != nil || r == nil {
				return
			}
			defer r.Close()
			img, _, decErr := image.Decode(r)
			if decErr != nil {
				dialog.ShowError(decErr, win)
				return
			}
			if err := acctMgr.UpdateAvatar(img); err != nil {
				dialog.ShowError(err, win)
				return
			}
			dialog.ShowInformation("Avatar Updated", "Your avatar was resized to 256×256 and synced.", win)
		}, win)
		fd.SetFilter(storage.NewExtensionFileFilter([]string{".png", ".jpg", ".jpeg", ".webp"}))
		fd.Show()
	})
	if activeID == "" {
		avatarBtn.Disable()
	}

	// Paired devices list with discreet ⋮ revoke confirmation
	devicesBox := container.NewVBox()
	for _, dev := range acctMgr.KnownDevices() {
		d := dev
		lblText := d.Label
		if lblText == "" && len(d.DeviceID) >= 8 {
			lblText = d.DeviceID[:8]
		}
		if d.IsCurrent {
			lblText += " (This device)"
			devicesBox.Add(widget.NewLabel(lblText))
		} else {
			menuBtn := widget.NewButtonWithIcon("", theme.MoreVerticalIcon(), func() {
				dialog.ShowConfirm("Revoke Device", fmt.Sprintf("Revoke %s and rotate the account sync group?", lblText), func(ok bool) {
					if !ok {
						return
					}
					if err := acctMgr.RevokeDevice(d.DeviceSignPub, "revoked by user"); err != nil {
						dialog.ShowError(err, win)
					}
				}, win)
			})
			menuBtn.Importance = widget.LowImportance
			devicesBox.Add(container.NewBorder(nil, nil, nil, menuBtn, widget.NewLabel(lblText)))
		}
	}

	passEntry := widget.NewPasswordEntry()
	passEntry.SetPlaceHolder("Vault lock passphrase")
	lockBtn := widget.NewButton("Enable Passphrase Lock", func() {
		if passEntry.Text == "" {
			return
		}
		if err := acctMgr.SetVaultLockMode(vault.LockPassphrase, passEntry.Text); err != nil {
			dialog.ShowError(err, win)
			return
		}
		passEntry.SetText("")
		dialog.ShowInformation("Vault Locked", "Argon2id passphrase vault lock enabled.", win)
	})
	disableLockBtn := widget.NewButton("Disable Lock", func() {
		if err := acctMgr.SetVaultLockMode(vault.LockNone, ""); err != nil {
			dialog.ShowError(err, win)
			return
		}
		dialog.ShowInformation("Vault Unlocked", "Vault lock disabled (OS keyring mode).", win)
	})

	return container.NewVBox(
		statusLbl,
		widget.NewSeparator(),
		widget.NewLabel("Profile"),
		nameEntry,
		statusEntry,
		container.NewHBox(saveProfileBtn, avatarBtn, claimBtn, pairQRBtn),
		widget.NewSeparator(),
		widget.NewLabel("Paired Devices"),
		devicesBox,
		widget.NewSeparator(),
		widget.NewLabel("Link to Existing Account"),
		container.NewBorder(nil, nil, nil, joinPairBtn, joinPairEntry),
		widget.NewSeparator(),
		widget.NewLabel("Switch Account"),
		switcherBox,
		widget.NewSeparator(),
		widget.NewLabel("Vault Lock"),
		container.NewBorder(nil, nil, nil, container.NewHBox(lockBtn, disableLockBtn), passEntry),
	)
}

// ShowPairingQRDialog renders a 5-minute single-use pairing QR code using skip2/go-qrcode.
func ShowPairingQRDialog(win fyne.Window, uri string) {
	pngBytes, err := qrcode.Encode(uri, qrcode.Medium, 256)
	if err != nil {
		dialog.ShowError(err, win)
		return
	}
	img, err := png.Decode(bytes.NewReader(pngBytes))
	if err != nil {
		dialog.ShowError(err, win)
		return
	}
	qrImg := canvas.NewImageFromImage(img)
	qrImg.FillMode = canvas.ImageFillContain
	qrImg.SetMinSize(fyne.NewSize(220, 220))

	copyBtn := widget.NewButtonWithIcon("Copy Pairing Code", theme.ContentCopyIcon(), func() {
		win.Clipboard().SetContent(uri)
	})
	dialog.ShowCustom("Pair New Device (5 min)", "Close", container.NewVBox(qrImg, copyBtn), win)
}

// ShowApprovePairingDialog prompts the user to verify the 6-digit SAS code before approving a new device.
func ShowApprovePairingDialog(win fyne.Window, deviceLabel, sasCode string, onApprove, onReject func()) {
	msg := fmt.Sprintf("Device %q wants to pair with your account.\n\nConfirm matching SAS code:\n%s", deviceLabel, sasCode)
	dialog.ShowConfirm("Approve New Device?", msg, func(ok bool) {
		if ok {
			if onApprove != nil {
				onApprove()
			}
		} else if onReject != nil {
			onReject()
		}
	}, win)
}

// ShowVaultUnlockDialog prompts for the Argon2id vault passphrase on startup.
func ShowVaultUnlockDialog(win fyne.Window, onUnlock func(passphrase string) error, onEphemeral func()) {
	pass := widget.NewPasswordEntry()
	pass.SetPlaceHolder("Vault passphrase")
	dialog.ShowForm("Unlock Account Vault", "Unlock", "Use Ephemeral", []*widget.FormItem{
		widget.NewFormItem("Passphrase", pass),
	}, func(confirmed bool) {
		if !confirmed {
			if onEphemeral != nil {
				onEphemeral()
			}
			return
		}
		if onUnlock != nil {
			if err := onUnlock(pass.Text); err != nil {
				dialog.ShowError(err, win)
			}
		}
	}, win)
}

// ShowEditGroupDialog displays the creator-only group Name & Description edit dialog.
func ShowEditGroupDialog(win fyne.Window, curName, curDesc string, onSave func(name, desc string) error) {
	nameEntry := widget.NewEntry()
	nameEntry.SetText(curName)
	descEntry := widget.NewMultiLineEntry()
	descEntry.SetText(curDesc)
	dialog.ShowForm("Edit Room Details", "Save", "Cancel", []*widget.FormItem{
		widget.NewFormItem("Name (max 80)", nameEntry),
		widget.NewFormItem("Description (max 512)", descEntry),
	}, func(confirmed bool) {
		if !confirmed || onSave == nil {
			return
		}
		if err := onSave(nameEntry.Text, descEntry.Text); err != nil {
			dialog.ShowError(err, win)
		}
	}, win)
}

// ShowPeerFingerprintDialog displays a peer's Claimed vs. Ephemeral status and Master Key fingerprint.
func ShowPeerFingerprintDialog(win fyne.Window, p store.PeerInfo) {
	status := "Ephemeral (Unclaimed)"
	fp := "None (ephemeral per-room session key)"
	if p.IsClaimed {
		status = fmt.Sprintf("Claimed Account (%d device(s) online)", max(1, p.DeviceCount))
		fp = p.Fingerprint
		if fp == "" {
			fp = p.MasterPub
		}
	}
	body := fmt.Sprintf("Identity: %s\nStatus: %s\nMaster Fingerprint:\n%s", p.DisplayName, status, fp)
	if p.Status != "" {
		body += "\n\nUser Status: " + p.Status
	}
	dialog.ShowInformation("Peer Identity Info", body, win)
}
