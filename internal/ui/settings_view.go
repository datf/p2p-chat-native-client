package ui

import (
	"fmt"
	"strings"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/dialog"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"
	"github.com/datf/p2p-chat-native-client/internal/media"
	"github.com/datf/p2p-chat-native-client/internal/session"
)

// SettingsCallbacks notifies AppShell when persistent settings change.
type SettingsCallbacks struct {
	OnSignalingChanged func(url string)
	OnThemeChanged     func(dark bool)
	OnIdentityChanged  func(seedHex string)
}

// ShowSettingsDialog displays network, media device, identity keypair, and theme preferences.
func ShowSettingsDialog(win fyne.Window, mgr *session.Manager, med *media.Manager, darkMode bool, cb SettingsCallbacks) {
	sigEntry := widget.NewEntry()
	sigEntry.SetText(mgr.SignalingURL())
	sigEntry.SetPlaceHolder("ws://localhost:8080/ws")

	themeSelect := widget.NewSelect([]string{"Dark", "Light"}, func(choice string) {
		if cb.OnThemeChanged != nil {
			cb.OnThemeChanged(choice == "Dark")
		}
	})
	if darkMode {
		themeSelect.Selected = "Dark"
	} else {
		themeSelect.Selected = "Light"
	}

	audioIns := deviceNames(med.AudioInputs())
	micSelect := widget.NewSelect(audioIns, nil)
	if len(audioIns) > 0 {
		micSelect.Selected = audioIns[0]
	}

	videoIns := deviceNames(med.VideoInputs())
	camSelect := widget.NewSelect(videoIns, nil)
	if len(videoIns) > 0 {
		camSelect.Selected = videoIns[0]
	}

	signPub := ""
	encPub := ""
	if id := mgr.Identity(); id != nil {
		signPub = id.Address()
		encPub = id.EncAddress()
	}
	signLbl := widget.NewLabel(signPub)
	signLbl.Truncation = fyne.TextTruncateEllipsis
	encLbl := widget.NewLabel(encPub)
	encLbl.Truncation = fyne.TextTruncateEllipsis

	seedEntry := widget.NewPasswordEntry()
	seedEntry.SetText(mgr.IdentitySeedHex())

	copySeedBtn := widget.NewButtonWithIcon("Copy Seed", theme.ContentCopyIcon(), func() {
		win.Clipboard().SetContent(mgr.IdentitySeedHex())
	})
	resetIDBtn := widget.NewButtonWithIcon("New Identity", theme.ViewRefreshIcon(), func() {
		seedHex, err := mgr.GenerateIdentity()
		if err != nil {
			dialog.ShowError(err, win)
			return
		}
		seedEntry.SetText(seedHex)
		if id := mgr.Identity(); id != nil {
			signLbl.SetText(id.Address())
			encLbl.SetText(id.EncAddress())
		}
		if cb.OnIdentityChanged != nil {
			cb.OnIdentityChanged(seedHex)
		}
	})

	aboutLbl := widget.NewLabel(formatAppAbout())

	form := widget.NewForm(
		widget.NewFormItem("Signaling Gateway", sigEntry),
		widget.NewFormItem("Theme", themeSelect),
		widget.NewFormItem("Microphone", micSelect),
		widget.NewFormItem("Camera", camSelect),
		widget.NewFormItem("Ed25519 Key", signLbl),
		widget.NewFormItem("X25519 Key", encLbl),
		widget.NewFormItem("Identity Seed", container.NewBorder(nil, nil, nil, container.NewHBox(copySeedBtn, resetIDBtn), seedEntry)),
		widget.NewFormItem("About", aboutLbl),
	)

	d := dialog.NewCustomConfirm("Settings", "Save", "Close", container.NewPadded(form), func(save bool) {
		if !save {
			return
		}
		if url := strings.TrimSpace(sigEntry.Text); url != "" && url != mgr.SignalingURL() {
			mgr.SetSignalingURL(url)
			if cb.OnSignalingChanged != nil {
				cb.OnSignalingChanged(url)
			}
		}
		if newSeed := strings.TrimSpace(seedEntry.Text); newSeed != "" && newSeed != mgr.IdentitySeedHex() {
			if err := mgr.SetIdentityFromSeedHex(newSeed); err != nil {
				dialog.ShowError(err, win)
				return
			}
			if cb.OnIdentityChanged != nil {
				cb.OnIdentityChanged(newSeed)
			}
		}
	}, win)
	d.Resize(fyne.NewSize(560, 420))
	d.Show()
}

func deviceNames(devs []media.DeviceInfo) []string {
	out := make([]string, 0, len(devs))
	for _, d := range devs {
		out = append(out, d.Name)
	}
	return out
}

func formatAppAbout() string {
	app := fyne.CurrentApp()
	if app == nil {
		return "Cotilla (net.datf.cotilla)"
	}
	m := app.Metadata()
	name := m.Name
	if name == "" {
		name = "Cotilla"
	}
	id := m.ID
	if id == "" {
		id = "net.datf.cotilla"
	}
	ver := m.Version
	if ver == "" {
		ver = "dev"
	}
	if m.Build > 0 {
		return fmt.Sprintf("%s v%s (build %d) • %s", name, ver, m.Build, id)
	}
	return fmt.Sprintf("%s v%s • %s", name, ver, id)
}
