package ui

import (
	"encoding/hex"
	"fmt"
	"image"
	"io"
	"strings"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/dialog"
	"fyne.io/fyne/v2/layout"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"
	"github.com/datf/p2p-chat-native-client/internal/media"
	"github.com/datf/p2p-chat-native-client/internal/session"
)

// SettingsCallbacks notifies AppShell when persistent settings change.
type SettingsCallbacks struct {
	OnSignalingChanged     func(url string)
	OnSTUNChanged          func(urls []string)
	OnThemeChanged         func(dark bool)
	OnIdentityChanged      func(seedHex string)
	OnAudioInputChanged    func(deviceID string)
	OnAudioOutputChanged   func(deviceID string)
	OnVideoInputChanged    func(deviceID string)
	OnNotificationsChanged func(enabled bool)
	OnTrayChanged          func(enabled bool)
}

// SettingsOptions passes current persisted UI flags into the Settings dialog.
type SettingsOptions struct {
	DarkMode             bool
	NotificationsEnabled bool
	TrayEnabled          bool
	Mobile               bool
	STUNURLs             []string
}

type settingsCategory struct {
	ID    string
	Title string
	Icon  fyne.Resource
}

// ShowSettingsDialog displays categorized network, media device (with self-tests), identity, and appearance preferences.
func ShowSettingsDialog(win fyne.Window, mgr *session.Manager, med *media.Manager, opts SettingsOptions, cb SettingsCallbacks) {
	categories := []settingsCategory{
		{ID: "account", Title: "Account & Identity", Icon: theme.AccountIcon()},
		{ID: "audio", Title: "Audio", Icon: theme.VolumeUpIcon()},
		{ID: "video", Title: "Video", Icon: theme.MediaVideoIcon()},
		{ID: "network", Title: "Network & Appearance", Icon: theme.SettingsIcon()},
		{ID: "about", Title: "About", Icon: theme.InfoIcon()},
	}

	// Shared form fields read on Save.
	sigEntry := widget.NewEntry()
	sigEntry.SetText(mgr.SignalingURL())
	sigEntry.SetPlaceHolder("ws://localhost:8080/ws")

	stunEntry := widget.NewEntry()
	stunEntry.SetText(strings.Join(opts.STUNURLs, ", "))
	stunEntry.SetPlaceHolder("stun:stun.l.google.com:19302, stun:stun.cloudflare.com:3478")

	seedEntry := widget.NewPasswordEntry()
	seedEntry.SetText(mgr.IdentitySeedHex())

	buildAccountView := func() fyne.CanvasObject {
		signPub, encPub := "", ""
		if id := mgr.Identity(); id != nil {
			signPub = id.Address()
			encPub = id.EncAddress()
		}
		signLbl := widget.NewLabel(signPub)
		signLbl.Truncation = fyne.TextTruncateEllipsis
		encLbl := widget.NewLabel(encPub)
		encLbl.Truncation = fyne.TextTruncateEllipsis

		copySeedBtn := widget.NewButtonWithIcon("Copy Seed", theme.ContentCopyIcon(), func() {
			win.Clipboard().SetContent(mgr.IdentitySeedHex())
		})
		importSeedBtn := widget.NewButtonWithIcon("Import File", theme.FolderOpenIcon(), func() {
			ShowSeedImportFilePicker(win, opts.Mobile, func(importedHex string) {
				if err := mgr.SetIdentityFromSeedHex(importedHex); err != nil {
					dialog.ShowError(err, win)
					return
				}
				seedEntry.SetText(importedHex)
				if id := mgr.Identity(); id != nil {
					signLbl.SetText(id.Address())
					encLbl.SetText(id.EncAddress())
				}
				if cb.OnIdentityChanged != nil {
					cb.OnIdentityChanged(importedHex)
				}
			})
		})
		resetIDBtn := widget.NewButtonWithIcon("New Identity", theme.ViewRefreshIcon(), func() {
			dialog.ShowConfirm("Reset Identity", "Generate a new cryptographic identity? Your previous seed will be replaced.", func(ok bool) {
				if !ok {
					return
				}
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
			}, win)
		})
		resetIDBtn.Importance = widget.DangerImportance

		return container.NewVScroll(widget.NewForm(
			widget.NewFormItem("Ed25519 Key", signLbl),
			widget.NewFormItem("X25519 Key", encLbl),
			widget.NewFormItem("Identity Seed", seedEntry),
			widget.NewFormItem("Actions", container.NewHBox(copySeedBtn, importSeedBtn, resetIDBtn)),
		))
	}

	buildAudioView := func() fyne.CanvasObject {
		inDevs := med.AudioInputs()
		outDevs := med.AudioOutputs()
		inNames, inNameToID := deviceNameMap(inDevs)
		outNames, outNameToID := deviceNameMap(outDevs)

		micSelect := widget.NewSelect(inNames, func(choice string) {
			if id, ok := inNameToID[choice]; ok {
				_ = med.SetAudioInputDevice(id)
				if cb.OnAudioInputChanged != nil {
					cb.OnAudioInputChanged(id)
				}
			}
		})
		micSelect.Selected = deviceNameByID(inDevs, med.AudioInputID)

		outSelect := widget.NewSelect(outNames, func(choice string) {
			if id, ok := outNameToID[choice]; ok {
				_ = med.SetAudioOutputDevice(id)
				if cb.OnAudioOutputChanged != nil {
					cb.OnAudioOutputChanged(id)
				}
			}
		})
		outSelect.Selected = deviceNameByID(outDevs, med.AudioOutID)

		levelBar := widget.NewProgressBar()
		levelBar.Min = 0
		levelBar.Max = 1
		testRunning := false
		var testBtn *widget.Button
		testBtn = widget.NewButtonWithIcon("Start 1s Loopback Test", theme.MediaPlayIcon(), func() {
			if testRunning {
				med.StopAudioTest()
				testRunning = false
				levelBar.SetValue(0)
				testBtn.SetText("Start 1s Loopback Test")
				testBtn.SetIcon(theme.MediaPlayIcon())
				return
			}
			testRunning = true
			testBtn.SetText("Stop Loopback Test")
			testBtn.SetIcon(theme.MediaStopIcon())
			_ = med.StartAudioTest(time.Second, func(level float64) {
				fyne.Do(func() {
					levelBar.SetValue(level)
				})
			})
		})

		return container.NewVScroll(container.NewVBox(
			widget.NewForm(
				widget.NewFormItem("Microphone", micSelect),
				widget.NewFormItem("Speaker / Output", outSelect),
			),
			widget.NewSeparator(),
			widget.NewLabelWithStyle("Microphone & Speaker Test (1-second delay loopback)", fyne.TextAlignLeading, fyne.TextStyle{Bold: true}),
			levelBar,
			container.NewHBox(testBtn),
		))
	}

	buildVideoView := func() fyne.CanvasObject {
		camDevs := med.VideoInputs()
		camNames, camNameToID := deviceNameMap(camDevs)

		camSelect := widget.NewSelect(camNames, func(choice string) {
			if id, ok := camNameToID[choice]; ok {
				_ = med.SetVideoInputDevice(id)
				if cb.OnVideoInputChanged != nil {
					cb.OnVideoInputChanged(id)
				}
			}
		})
		camSelect.Selected = deviceNameByID(camDevs, med.VideoInputID)

		previewImg := canvas.NewImageFromImage(image.NewRGBA(image.Rect(0, 0, 320, 200)))
		previewImg.FillMode = canvas.ImageFillContain
		previewImg.SetMinSize(fyne.NewSize(320, 200))

		previewRunning := false
		var previewBtn *widget.Button
		previewBtn = widget.NewButtonWithIcon("Start Camera Preview", theme.MediaVideoIcon(), func() {
			if previewRunning {
				med.StopVideoTest()
				previewRunning = false
				previewBtn.SetText("Start Camera Preview")
				return
			}
			previewRunning = true
			previewBtn.SetText("Stop Camera Preview")
			_ = med.StartVideoTest(func(img image.Image) {
				fyne.Do(func() {
					previewImg.Image = img
					previewImg.Refresh()
				})
			})
		})

		return container.NewVScroll(container.NewVBox(
			widget.NewForm(widget.NewFormItem("Camera", camSelect)),
			widget.NewSeparator(),
			container.NewCenter(previewImg),
			container.NewHBox(layout.NewSpacer(), previewBtn, layout.NewSpacer()),
		))
	}

	buildNetworkView := func() fyne.CanvasObject {
		themeSelect := widget.NewSelect([]string{"Dark", "Light"}, func(choice string) {
			if cb.OnThemeChanged != nil {
				cb.OnThemeChanged(choice == "Dark")
			}
		})
		if opts.DarkMode {
			themeSelect.Selected = "Dark"
		} else {
			themeSelect.Selected = "Light"
		}

		notifCheck := widget.NewCheck("Enable desktop notifications", func(checked bool) {
			if cb.OnNotificationsChanged != nil {
				cb.OnNotificationsChanged(checked)
			}
		})
		notifCheck.SetChecked(opts.NotificationsEnabled)

		items := []*widget.FormItem{
			widget.NewFormItem("Signaling Gateway", sigEntry),
			widget.NewFormItem("STUN / ICE Servers", stunEntry),
			widget.NewFormItem("Theme", themeSelect),
			widget.NewFormItem("Notifications", notifCheck),
		}
		if !opts.Mobile {
			trayCheck := widget.NewCheck("Keep running in system tray when closing window", func(checked bool) {
				if cb.OnTrayChanged != nil {
					cb.OnTrayChanged(checked)
				}
			})
			trayCheck.SetChecked(opts.TrayEnabled)
			items = append(items, widget.NewFormItem("System Tray", trayCheck))
		}
		return container.NewVScroll(widget.NewForm(items...))
	}

	buildAboutView := func() fyne.CanvasObject {
		return container.NewVBox(
			widget.NewLabelWithStyle("Cotilla Native Client", fyne.TextAlignLeading, fyne.TextStyle{Bold: true}),
			widget.NewLabel(formatAppAbout()),
			widget.NewLabel("Zero-knowledge E2EE P2P burner rooms (MLS + SFrame + WebRTC)."),
		)
	}

	buildPanel := func(catID string) fyne.CanvasObject {
		med.StopTests()
		switch catID {
		case "account":
			return buildAccountView()
		case "audio":
			return buildAudioView()
		case "video":
			return buildVideoView()
		case "network":
			return buildNetworkView()
		case "about":
			return buildAboutView()
		default:
			return buildAccountView()
		}
	}

	var content fyne.CanvasObject
	if opts.Mobile {
		body := container.NewStack()
		var showList func()
		showDetail := func(cat settingsCategory) {
			backBtn := widget.NewButtonWithIcon("Settings", theme.NavigateBackIcon(), func() {
				med.StopTests()
				showList()
			})
			hdr := container.NewHBox(backBtn, widget.NewLabelWithStyle(cat.Title, fyne.TextAlignLeading, fyne.TextStyle{Bold: true}))
			body.Objects = []fyne.CanvasObject{container.NewBorder(container.NewVBox(hdr, widget.NewSeparator()), nil, nil, nil, buildPanel(cat.ID))}
			body.Refresh()
		}
		showList = func() {
			btns := make([]fyne.CanvasObject, 0, len(categories))
			for _, c := range categories {
				cat := c
				b := widget.NewButtonWithIcon(cat.Title, cat.Icon, func() { showDetail(cat) })
				b.Alignment = widget.ButtonAlignLeading
				btns = append(btns, b)
			}
			body.Objects = []fyne.CanvasObject{container.NewVScroll(container.NewVBox(btns...))}
			body.Refresh()
		}
		showList()
		content = body
	} else {
		detailHolder := container.NewStack(buildPanel("account"))
		catList := widget.NewList(
			func() int { return len(categories) },
			func() fyne.CanvasObject {
				return container.NewHBox(widget.NewIcon(theme.SettingsIcon()), widget.NewLabel("Category"))
			},
			func(id widget.ListItemID, obj fyne.CanvasObject) {
				if id < 0 || id >= len(categories) {
					return
				}
				box := obj.(*fyne.Container)
				box.Objects[0].(*widget.Icon).SetResource(categories[id].Icon)
				box.Objects[1].(*widget.Label).SetText(categories[id].Title)
			},
		)
		catList.OnSelected = func(id widget.ListItemID) {
			if id >= 0 && id < len(categories) {
				detailHolder.Objects = []fyne.CanvasObject{buildPanel(categories[id].ID)}
				detailHolder.Refresh()
			}
		}
		catList.Select(0)
		split := container.NewHSplit(catList, container.NewPadded(detailHolder))
		split.Offset = 0.28
		content = split
	}

	d := dialog.NewCustomConfirm("Settings", "Save", "Close", content, func(save bool) {
		med.StopTests()
		if !save {
			return
		}
		if url := strings.TrimSpace(sigEntry.Text); url != "" && url != mgr.SignalingURL() {
			mgr.SetSignalingURL(url)
			if cb.OnSignalingChanged != nil {
				cb.OnSignalingChanged(url)
			}
		}
		parsedSTUN, err := ParseAndValidateSTUNURLs(stunEntry.Text)
		if err != nil {
			dialog.ShowError(err, win)
			return
		}
		mgr.SetSTUNURLs(parsedSTUN)
		if cb.OnSTUNChanged != nil {
			cb.OnSTUNChanged(parsedSTUN)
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
	if opts.Mobile {
		d.Resize(fyne.NewSize(380, 560))
	} else {
		d.Resize(fyne.NewSize(720, 480))
	}
	d.Show()
}

// ParseAndValidateSTUNURLs splits a comma-separated STUN/TURN URL string and validates schemes.
func ParseAndValidateSTUNURLs(raw string) ([]string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, nil
	}
	parts := strings.Split(raw, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		u := strings.TrimSpace(p)
		if u == "" {
			continue
		}
		lower := strings.ToLower(u)
		if !strings.HasPrefix(lower, "stun:") && !strings.HasPrefix(lower, "stuns:") &&
			!strings.HasPrefix(lower, "turn:") && !strings.HasPrefix(lower, "turns:") {
			return nil, fmt.Errorf("invalid ICE/STUN URL %q (must start with stun:, stuns:, turn:, or turns:)", u)
		}
		out = append(out, u)
	}
	return out, nil
}

// ParseSeedBytes extracts a valid 32-byte hex seed from raw key file bytes (64 hex chars or 32 raw bytes).
func ParseSeedBytes(raw []byte) (string, error) {
	trimmed := strings.TrimSpace(string(raw))
	if len(trimmed) == 64 {
		if _, err := hex.DecodeString(trimmed); err == nil {
			return strings.ToLower(trimmed), nil
		}
	}
	if len(raw) == 32 {
		return hex.EncodeToString(raw), nil
	}
	return "", fmt.Errorf("invalid identity seed file: expected 64 hex characters or 32 raw bytes")
}

// ShowSeedImportFilePicker opens a file picker and validates the imported cryptographic seed.
func ShowSeedImportFilePicker(win fyne.Window, mobile bool, onImported func(seedHex string)) {
	handleRead := func(r fyne.URIReadCloser, err error) {
		if err != nil {
			dialog.ShowError(err, win)
			return
		}
		if r == nil {
			return
		}
		defer r.Close()
		raw, err := io.ReadAll(io.LimitReader(r, 4096))
		if err != nil {
			dialog.ShowError(err, win)
			return
		}
		seedHex, err := ParseSeedBytes(raw)
		if err != nil {
			dialog.ShowError(err, win)
			return
		}
		if onImported != nil {
			onImported(seedHex)
		}
	}
	if !mobile {
		ShowDesktopModalFilePicker(win, "Import Identity Seed", handleRead)
		return
	}
	dialog.ShowFileOpen(handleRead, win)
}

func deviceNameMap(devs []media.DeviceInfo) ([]string, map[string]string) {
	names := make([]string, 0, len(devs))
	lookup := make(map[string]string, len(devs))
	for _, d := range devs {
		names = append(names, d.Name)
		lookup[d.Name] = d.ID
	}
	return names, lookup
}

func deviceNameByID(devs []media.DeviceInfo, id string) string {
	for _, d := range devs {
		if d.ID == id {
			return d.Name
		}
	}
	if len(devs) > 0 {
		return devs[0].Name
	}
	return ""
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
	if ver == "" || ver == "0.0.1" {
		ver = session.AppVersion
	}
	if ver == "" {
		ver = "dev"
	}
	if m.Build > 0 {
		return fmt.Sprintf("%s v%s (build %d) • %s", name, ver, m.Build, id)
	}
	return fmt.Sprintf("%s v%s • %s", name, ver, id)
}
