package ui

import (
	"bytes"
	"fmt"
	"image"
	_ "image/jpeg"
	"image/png"
	"strings"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/dialog"
	"fyne.io/fyne/v2/layout"
	"fyne.io/fyne/v2/storage"
	"fyne.io/fyne/v2/widget"
	evaui "github.com/datf/fyne-evaui"
	"github.com/datf/p2p-chat-native-client/internal/session"
	"github.com/datf/p2p-chat-native-client/internal/store"
	"github.com/datf/p2p-chat-native-client/internal/vault"
	qrcode "github.com/skip2/go-qrcode"
)

// BuildAccountsPanel renders the EVA-UI Profile & Session (Primary), Multi-Device Sync (Alternative),
// and Accounts & Vault Lock (Alternative) panels.
func BuildAccountsPanel(win fyne.Window, mgr *session.Manager, acctMgr *session.AccountManager) fyne.CanvasObject {
	if acctMgr == nil {
		return evaui.NewAlert(evaui.AlertInfo, "ACCOUNT VAULT UNAVAILABLE", "Running in pure ephemeral mode.")
	}

	activeID := acctMgr.ActiveAccountID()
	sessionBadge := evaui.NewBadge("EPHEMERAL SESSION", evaui.BadgeMonolith)
	sessionBadge.CutCorners = evaui.CornerTopRight
	if activeID != "" {
		shortID := activeID
		if len(shortID) > 16 {
			shortID = shortID[:16]
		}
		sessionBadge.SetVariant(evaui.BadgeMint)
		sessionBadge.SetText("CLAIMED // " + strings.ToUpper(shortID) + "…")
	}

	// --- Panel 1: PROFILE & SESSION (RolePrimary Amber) ---
	nameEntry := widget.NewEntry()
	nameEntry.SetPlaceHolder("Display name (max 64)")
	statusEntry := widget.NewEntry()
	statusEntry.SetPlaceHolder("Status message (claimed accounts only)")
	if activeID == "" {
		statusEntry.Disable()
	}

	avatarBtn := evaui.NewButton("SET AVATAR", evaui.RoleAlternative, func() {
		fd := dialog.NewFileOpen(func(r fyne.URIReadCloser, err error) {
			if err != nil || r == nil {
				return
			}
			defer r.Close()
			img, _, decErr := image.Decode(r)
			if decErr != nil {
				ShowErrorDialog(win, decErr)
				return
			}
			if err := acctMgr.UpdateAvatar(img); err != nil {
				ShowErrorDialog(win, err)
				return
			}
			ShowInfoDialog(win, "Avatar Updated", "Your avatar was resized to 256×256 and synced.")
		}, win)
		fd.SetFilter(storage.NewExtensionFileFilter([]string{".png", ".jpg", ".jpeg", ".webp"}))
		fd.Show()
	})
	if activeID == "" {
		avatarBtn.Disable()
	}

	saveProfileBtn := evaui.NewSolidButton("SAVE PROFILE", evaui.RolePrimary, func() {
		if err := acctMgr.UpdateProfile(nameEntry.Text, statusEntry.Text); err != nil {
			ShowErrorDialog(win, err)
			return
		}
		ShowInfoDialog(win, "Profile Updated", "Your profile has been broadcast to active rooms.")
	})

	claimBtn := evaui.NewSolidButton("CLAIM ACCOUNT", evaui.RoleAlternative, func() {
		mnemonic, err := acctMgr.ClaimCurrentSession("", nameEntry.Text)
		if err != nil {
			ShowErrorDialog(win, err)
			return
		}
		phraseLbl := widget.NewLabel(mnemonic)
		phraseLbl.Wrapping = fyne.TextWrapWord
		phrasePanel := evaui.NewPanel("24-WORD RECOVERY PHRASE", evaui.RolePrimary, phraseLbl)
		phrasePanel.Tight = true

		var recDlg *evaui.Dialog
		copyPhraseBtn := evaui.NewSolidButton("COPY 24-WORD PHRASE", evaui.RolePrimary, func() {
			win.Clipboard().SetContent(mnemonic)
		})
		doneBtn := evaui.NewButton("I SAVED IT", evaui.RoleSecondary, func() {
			if recDlg != nil {
				recDlg.Hide()
			}
		})
		recDlg = evaui.NewDialog(
			"SAVE YOUR RECOVERY PHRASE",
			evaui.RolePrimary,
			container.NewVBox(
				widget.NewLabel("Write down these 24 words to recover your Master Key:"),
				phrasePanel,
			),
			doneBtn,
			copyPhraseBtn,
		)
		recDlg.Eyebrow = "MASTER KEY BACKUP"
		recDlg.Dismissible = false
		recDlg.Show(win.Canvas())
	})

	profileSection := container.NewVBox(
		newSettingsSubHeading("PROFILE & SESSION"),
		container.NewHBox(sessionBadge, layout.NewSpacer()),
		newFieldLegend("DISPLAY NAME"),
		nameEntry,
		newFieldLegend("STATUS MESSAGE"),
		statusEntry,
		container.NewHBox(avatarBtn, claimBtn, layout.NewSpacer(), saveProfileBtn),
	)

	// --- Panel 2: MULTI-DEVICE SYNC (RoleAlternative Blue) ---
	pairQRBtn := evaui.NewButton("PAIR NEW DEVICE (QR)", evaui.RoleAlternative, func() {
		uri, err := acctMgr.CreatePairingInvite()
		if err != nil {
			ShowErrorDialog(win, err)
			return
		}
		ShowPairingQRDialog(win, uri)
	})

	joinPairEntry := widget.NewEntry()
	joinPairEntry.SetPlaceHolder("Paste cotilla-pair://v1/... pairing code")
	joinPairBtn := evaui.NewSolidButton("LINK DEVICE", evaui.RoleAlternative, func() {
		if strings.TrimSpace(joinPairEntry.Text) == "" {
			return
		}
		sas, err := acctMgr.JoinWithPairingInvite(strings.TrimSpace(joinPairEntry.Text), "")
		if err != nil {
			ShowErrorDialog(win, err)
			return
		}
		ShowInfoDialog(win, "Confirm SAS Code",
			fmt.Sprintf("Verify this 6-digit code matches on your existing device:\n\n%s", sas))
	})

	devicesBox := container.NewVBox()
	knownDevs := acctMgr.KnownDevices()
	if len(knownDevs) == 0 {
		devicesBox.Add(widget.NewLabel("No paired devices yet."))
	}
	for _, dev := range knownDevs {
		d := dev
		lblText := d.Label
		if lblText == "" && len(d.DeviceID) >= 8 {
			lblText = d.DeviceID[:8]
		}
		if d.IsCurrent {
			lblText += " (THIS DEVICE)"
			devicesBox.Add(widget.NewLabelWithStyle(lblText, fyne.TextAlignLeading, fyne.TextStyle{Bold: true}))
		} else {
			revokeBtn := evaui.NewButton("REVOKE", evaui.RoleAlert, func() {
				evaui.NewConfirmDialog(
					"REVOKE DEVICE",
					fmt.Sprintf("Revoke %s and rotate the account sync group?", lblText),
					"REVOKE",
					"CANCEL",
					evaui.RoleAlert,
					func(ok bool) {
						if !ok {
							return
						}
						if err := acctMgr.RevokeDevice(d.DeviceSignPub, "revoked by user"); err != nil {
							ShowErrorDialog(win, err)
						}
					},
				).Show(win.Canvas())
			})
			revokeBtn.Compact = true
			devicesBox.Add(container.NewBorder(nil, nil, nil, revokeBtn, widget.NewLabel(lblText)))
		}
	}

	syncSection := container.NewVBox(
		newSettingsSpacer(8),
		NewRule(),
		newSettingsSpacer(4),
		newSettingsSubHeading("MULTI-DEVICE SYNC"),
		container.NewHBox(pairQRBtn, layout.NewSpacer()),
		container.NewBorder(nil, nil, nil, joinPairBtn, joinPairEntry),
		newSettingsSpacer(2),
		newFieldLegend("PAIRED DEVICES"),
		devicesBox,
	)

	// --- Panel 3: ACCOUNTS & VAULT LOCK (RoleAlternative Blue) ---
	radioOpts := []evaui.RadioOption{
		{Label: "Ephemeral Session", Value: "__ephemeral__", SubLabel: "RAM ONLY"},
	}
	selectedVal := "__ephemeral__"
	for _, acct := range acctMgr.Accounts() {
		sub := acct.MasterPub
		if len(sub) > 10 {
			sub = sub[:10] + "…"
		}
		radioOpts = append(radioOpts, evaui.RadioOption{
			Label:    acct.DisplayName,
			Value:    acct.MasterPub,
			SubLabel: sub,
		})
		if acct.Active {
			selectedVal = acct.MasterPub
		}
	}
	acctRadio := evaui.NewRadioGroupWithOptions(radioOpts, func(val string) {
		target := val
		if val == "__ephemeral__" {
			target = ""
		}
		if err := acctMgr.SwitchAccount(target); err != nil {
			ShowErrorDialog(win, err)
		}
	})
	acctRadio.Role = evaui.RolePrimary
	acctRadio.Selected = selectedVal

	passEntry := widget.NewPasswordEntry()
	passEntry.SetPlaceHolder("Vault lock passphrase")
	lockBtn := evaui.NewButton("ENABLE LOCK", evaui.RoleSecondary, func() {
		if passEntry.Text == "" {
			return
		}
		if err := acctMgr.SetVaultLockMode(vault.LockPassphrase, passEntry.Text); err != nil {
			ShowErrorDialog(win, err)
			return
		}
		passEntry.SetText("")
		ShowInfoDialog(win, "Vault Locked", "Argon2id passphrase vault lock enabled.")
	})
	disableLockBtn := evaui.NewButton("DISABLE LOCK", evaui.RoleAlert, func() {
		if err := acctMgr.SetVaultLockMode(vault.LockNone, ""); err != nil {
			ShowErrorDialog(win, err)
			return
		}
		ShowInfoDialog(win, "Vault Unlocked", "Vault lock disabled (OS keyring mode).")
	})

	vaultSection := container.NewVBox(
		newSettingsSpacer(8),
		NewRule(),
		newSettingsSpacer(4),
		newSettingsSubHeading("ACCOUNTS & VAULT LOCK"),
		acctRadio,
		newSettingsSpacer(2),
		newFieldLegend("VAULT PASSPHRASE LOCK"),
		container.NewBorder(nil, nil, nil, container.NewHBox(lockBtn, disableLockBtn), passEntry),
	)

	return container.NewVBox(profileSection, syncSection, vaultSection)
}

// ShowPairingQRDialog renders a 5-minute single-use pairing QR code in an EVA-UI dialog.
func ShowPairingQRDialog(win fyne.Window, uri string) {
	if win == nil {
		return
	}
	pngBytes, err := qrcode.Encode(uri, qrcode.Medium, 256)
	if err != nil {
		ShowErrorDialog(win, err)
		return
	}
	img, err := png.Decode(bytes.NewReader(pngBytes))
	if err != nil {
		ShowErrorDialog(win, err)
		return
	}
	qrImg := canvas.NewImageFromImage(img)
	qrImg.FillMode = canvas.ImageFillContain
	qrImg.SetMinSize(fyne.NewSize(210, 210))

	qrPanel := evaui.NewPanel("", evaui.RoleAlternative, container.NewCenter(qrImg))
	qrPanel.Tight = true

	var dlg *evaui.Dialog
	closeBtn := evaui.NewButton("CLOSE", evaui.RoleInformation, func() {
		if dlg != nil {
			dlg.Hide()
		}
	})
	copyBtn := evaui.NewSolidButton("COPY PAIRING CODE", evaui.RoleAlternative, func() {
		win.Clipboard().SetContent(uri)
	})

	dlg = evaui.NewDialog("PAIR NEW DEVICE (5 MIN)", evaui.RoleAlternative, container.NewCenter(qrPanel), closeBtn, copyBtn)
	dlg.Eyebrow = "MULTI-DEVICE SYNC"
	dlg.Show(win.Canvas())
}

// ShowApprovePairingDialog prompts the user to verify the 6-digit SAS code before approving a new device.
func ShowApprovePairingDialog(win fyne.Window, deviceLabel, sasCode string, onApprove, onReject func()) {
	if win == nil {
		return
	}
	msg := fmt.Sprintf("Device %q wants to pair with your account.\n\nConfirm matching SAS code:\n%s", deviceLabel, sasCode)
	dlg := evaui.NewConfirmDialog(
		"APPROVE NEW DEVICE?",
		msg,
		"APPROVE",
		"REJECT",
		evaui.RoleAlternative,
		func(ok bool) {
			if ok {
				if onApprove != nil {
					onApprove()
				}
			} else if onReject != nil {
				onReject()
			}
		},
	)
	dlg.Eyebrow = "SAS VERIFICATION"
	dlg.Show(win.Canvas())
}

// ShowVaultUnlockDialog prompts for the Argon2id vault passphrase on startup.
func ShowVaultUnlockDialog(win fyne.Window, onUnlock func(passphrase string) error, onEphemeral func()) {
	if win == nil {
		return
	}
	pass := widget.NewPasswordEntry()
	pass.SetPlaceHolder("Vault passphrase")
	errAlert := evaui.NewAlert(evaui.AlertDanger, "UNLOCK FAILED", "")
	errAlert.Hide()

	var dlg *evaui.Dialog
	decided := false
	ephemeralBtn := evaui.NewButton("USE EPHEMERAL", evaui.RoleSecondary, func() {
		decided = true
		if dlg != nil {
			dlg.Hide()
		}
		if onEphemeral != nil {
			onEphemeral()
		}
	})
	unlockAction := func() {
		if onUnlock == nil {
			decided = true
			if dlg != nil {
				dlg.Hide()
			}
			return
		}
		if err := onUnlock(pass.Text); err != nil {
			errAlert.Message = err.Error()
			errAlert.Show()
			errAlert.Refresh()
			return
		}
		decided = true
		if dlg != nil {
			dlg.Hide()
		}
	}
	pass.OnSubmitted = func(_ string) { unlockAction() }
	unlockBtn := evaui.NewSolidButton("UNLOCK VAULT", evaui.RoleAlternative, unlockAction)

	dlg = evaui.NewDialog(
		"UNLOCK ACCOUNT VAULT",
		evaui.RoleAlternative,
		container.NewVBox(
			widget.NewLabel("Enter your Argon2id passphrase to unlock your claimed identity:"),
			pass,
			errAlert,
		),
		ephemeralBtn,
		unlockBtn,
	)
	dlg.Eyebrow = "VAULT // LOCKED"
	dlg.Dismissible = false
	dlg.OnDismiss = func() {
		if !decided && onEphemeral != nil {
			onEphemeral()
		}
	}
	dlg.Show(win.Canvas())
}

// ShowEditGroupDialog displays the creator-only group Name & Description edit dialog.
func ShowEditGroupDialog(win fyne.Window, curName, curDesc string, onSave func(name, desc string) error) {
	if win == nil {
		return
	}
	nameEntry := widget.NewEntry()
	nameEntry.SetText(curName)
	nameEntry.SetPlaceHolder("Room name (max 80)")
	descEntry := widget.NewMultiLineEntry()
	descEntry.SetText(curDesc)
	descEntry.SetPlaceHolder("Description (max 512)")
	descEntry.SetMinRowsVisible(3)

	var dlg *evaui.Dialog
	cancelBtn := evaui.NewButton("CANCEL", evaui.RoleAlert, func() {
		if dlg != nil {
			dlg.Hide()
		}
	})
	saveBtn := evaui.NewSolidButton("SAVE", evaui.RolePrimary, func() {
		if onSave != nil {
			if err := onSave(nameEntry.Text, descEntry.Text); err != nil {
				ShowErrorDialog(win, err)
				return
			}
		}
		if dlg != nil {
			dlg.Hide()
		}
	})

	body := container.NewVBox(
		widget.NewLabelWithStyle("ROOM NAME (MAX 80)", fyne.TextAlignLeading, fyne.TextStyle{Bold: true}),
		nameEntry,
		widget.NewLabelWithStyle("DESCRIPTION (MAX 512)", fyne.TextAlignLeading, fyne.TextStyle{Bold: true}),
		descEntry,
	)
	dlg = evaui.NewDialog("EDIT ROOM DETAILS", evaui.RolePrimary, body, cancelBtn, saveBtn)
	dlg.Eyebrow = "ROOM METADATA"
	dlg.Show(win.Canvas())
}

// ShowPeerFingerprintDialog displays a peer's Claimed vs. Ephemeral status and Master Key fingerprint.
func ShowPeerFingerprintDialog(win fyne.Window, p store.PeerInfo) {
	if win == nil {
		return
	}
	status := "EPHEMERAL (UNCLAIMED)"
	variant := evaui.BadgeMonolith
	fp := "None (ephemeral per-room session key)"
	if p.IsClaimed {
		status = fmt.Sprintf("CLAIMED ACCOUNT · %d DEVICE(S) ONLINE", max(1, p.DeviceCount))
		variant = evaui.BadgeMint
		fp = p.Fingerprint
		if fp == "" {
			fp = p.MasterPub
		}
	}

	badge := evaui.NewBadge(status, variant)
	badge.CutCorners = evaui.CornerTopRight
	fpLbl := widget.NewLabel(fp)
	fpLbl.Wrapping = fyne.TextWrapBreak

	items := []fyne.CanvasObject{
		container.NewHBox(badge, layout.NewSpacer()),
		widget.NewLabelWithStyle("MASTER KEY FINGERPRINT", fyne.TextAlignLeading, fyne.TextStyle{Bold: true}),
		fpLbl,
	}
	if p.Status != "" {
		items = append(items,
			NewRule(),
			widget.NewLabelWithStyle("USER STATUS", fyne.TextAlignLeading, fyne.TextStyle{Bold: true}),
			widget.NewLabel(p.Status),
		)
	}

	var dlg *evaui.Dialog
	copyBtn := evaui.NewButton("COPY FINGERPRINT", evaui.RoleInformation, func() {
		win.Clipboard().SetContent(fp)
	})
	closeBtn := evaui.NewButton("CLOSE", evaui.RoleInformation, func() {
		if dlg != nil {
			dlg.Hide()
		}
	})

	name := p.DisplayName
	if name == "" {
		name = p.ShortAddr
	}
	dlg = evaui.NewDialog("IDENTITY // "+strings.ToUpper(name), evaui.RoleInformation, container.NewVBox(items...), copyBtn, closeBtn)
	dlg.Eyebrow = "PEER IDENTITY"
	dlg.Show(win.Canvas())
}
