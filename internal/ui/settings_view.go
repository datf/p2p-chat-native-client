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
	"image/color"
	evaui "github.com/datf/fyne-evaui"
	"github.com/datf/p2p-chat-native-client/internal/media"
	"github.com/datf/p2p-chat-native-client/internal/session"
)

func activeThemeSize(name fyne.ThemeSizeName, fallback float32) float32 {
	if a := fyne.CurrentApp(); a != nil && a.Settings().Theme() != nil {
		if s := a.Settings().Theme().Size(name); s > 0 {
			return s
		}
	}
	return fallback
}

func newSettingsHeading(title, subtitle string) fyne.CanvasObject {
	h := canvas.NewText(strings.ToUpper(title), color.White)
	h.TextStyle = fyne.TextStyle{Bold: true}
	h.TextSize = activeThemeSize(theme.SizeNameHeadingText, 24) * 1.15
	items := []fyne.CanvasObject{h}
	if strings.TrimSpace(subtitle) != "" {
		sub := canvas.NewText(subtitle, evaui.Color(nil, evaui.ColorNameMuted))
		sub.TextSize = activeThemeSize(theme.SizeNameText, 14)
		items = append(items, sub)
	}
	items = append(items, newSettingsSpacer(4), NewRule())
	return container.NewVBox(items...)
}

func newSettingsSubHeading(title string, role ...evaui.Role) fyne.CanvasObject {
	col := color.Color(color.White)
	if len(role) > 0 {
		col = evaui.RoleColor(nil, role[0])
	}
	t := canvas.NewText(strings.ToUpper(title), col)
	t.TextStyle = fyne.TextStyle{Bold: true}
	t.TextSize = activeThemeSize(theme.SizeNameSubHeadingText, 18)
	return t
}

func newFieldLegend(text string) fyne.CanvasObject {
	t := canvas.NewText(strings.ToUpper(text), color.White)
	t.TextStyle = fyne.TextStyle{Bold: true}
	t.TextSize = activeThemeSize(theme.SizeNameText, 14)
	return t
}

func newSettingsSpacer(h float32) fyne.CanvasObject {
	r := canvas.NewRectangle(color.Transparent)
	r.SetMinSize(fyne.NewSize(1, h))
	return r
}

func newTwoColFields(mobile bool, left, right fyne.CanvasObject) fyne.CanvasObject {
	if mobile {
		return container.NewVBox(left, right)
	}
	return container.NewGridWithColumns(2, left, right)
}

// SettingsCallbacks notifies AppShell when persistent settings change.
type SettingsCallbacks struct {
	OnSignalingChanged     func(url string)
	OnSTUNChanged          func(urls []string)
	OnThemeChanged         func(themeName string)
	OnIdentityChanged      func(seedHex string)
	OnAudioInputChanged    func(deviceID string)
	OnAudioOutputChanged   func(deviceID string)
	OnVideoInputChanged    func(deviceID string)
	OnVideoConfigChanged   func(cfg media.VideoCaptureConfig)
	OnNotificationsChanged func(enabled bool)
	OnTrayChanged          func(enabled bool)
}

// SettingsOptions passes current persisted UI flags into the Settings dialog.
type SettingsOptions struct {
	ThemeName            string
	NotificationsEnabled bool
	TrayEnabled          bool
	Mobile               bool
	STUNURLs             []string
	InitialTab           string // "network", "audio", "video", "account", "appearance", "about"
}

// SettingsHandle exposes live EVA-UI Settings dialog widgets for tests and automation.
type SettingsHandle struct {
	Dialog    *evaui.Dialog
	Tabs      *evaui.Tabs
	CancelBtn *evaui.Button
	ApplyBtn  *evaui.Button
	SaveBtn   *evaui.Button
	ThemeSeg  *evaui.SegmentedControl
	SigEntry  *widget.Entry
	STUNEntry *widget.Entry
}

// ShowSettingsDialog displays the EVA-UI Settings modal with 6 semantic-role tabs
// and staged CANCEL / APPLY (dirty-gated) / SAVE (always enabled) footer actions.
func ShowSettingsDialog(win fyne.Window, mgr *session.Manager, med *media.Manager, opts SettingsOptions, cb SettingsCallbacks) {
	OpenSettingsDialog(win, mgr, med, opts, cb)
}

// OpenSettingsDialog opens the EVA-UI Settings modal and returns a handle to its controls.
func OpenSettingsDialog(win fyne.Window, mgr *session.Manager, med *media.Manager, opts SettingsOptions, cb SettingsCallbacks) *SettingsHandle {
	if win == nil {
		return nil
	}

	// Staged state committed on APPLY or SAVE, rolled back on CANCEL/Dismiss.
	committedTheme := NormalizeThemeName(opts.ThemeName)
	pending := struct {
		signalingURL string
		stunRaw      string
		notifEnabled bool
		trayEnabled  bool
		audioInID    string
		audioOutID   string
		videoInID    string
		videoCfg     media.VideoCaptureConfig
		themeName    string
		seedHex      string
	}{
		signalingURL: mgr.SignalingURL(),
		stunRaw:      strings.Join(opts.STUNURLs, ", "),
		notifEnabled: opts.NotificationsEnabled,
		trayEnabled:  opts.TrayEnabled,
		audioInID:    med.AudioInputID,
		audioOutID:   med.AudioOutID,
		videoInID:    med.VideoInputID,
		videoCfg:     med.VideoCaptureConfig(),
		themeName:    committedTheme,
		seedHex:      mgr.IdentitySeedHex(),
	}

	dirty := false
	var applyBtn *evaui.Button
	var saveBtn *evaui.Button
	var cancelBtn *evaui.Button
	var dlg *evaui.Dialog

	markDirty := func() {
		dirty = true
		if applyBtn != nil && applyBtn.Disabled() {
			applyBtn.Enable()
		}
	}

	// Inline validation alert inside NETWORK tab.
	netErrAlert := evaui.NewAlert(evaui.AlertDanger, "VALIDATION ERROR", "")
	netErrAlert.Hide()

	// --- TAB 1: NETWORK ---
	sigEntry := widget.NewEntry()
	sigEntry.SetText(pending.signalingURL)
	sigEntry.SetPlaceHolder("ws://localhost:8080/ws")
	sigEntry.OnChanged = func(s string) {
		pending.signalingURL = s
		netErrAlert.Hide()
		markDirty()
	}

	stunEntry := widget.NewEntry()
	stunEntry.SetText(pending.stunRaw)
	stunEntry.SetPlaceHolder("stun:stun.l.google.com:19302, stun:stun.cloudflare.com:3478")
	stunEntry.OnChanged = func(s string) {
		pending.stunRaw = s
		netErrAlert.Hide()
		markDirty()
	}

	notifSwitch := evaui.NewSwitch("ENABLE DESKTOP NOTIFICATIONS", func(on bool) {
		pending.notifEnabled = on
		markDirty()
	})
	notifSwitch.Role = evaui.RoleSecondary
	notifSwitch.Checked = pending.notifEnabled

	sysItems := []fyne.CanvasObject{notifSwitch}
	if !opts.Mobile {
		traySwitch := evaui.NewSwitch("KEEP RUNNING IN SYSTEM TRAY ON CLOSE", func(on bool) {
			pending.trayEnabled = on
			markDirty()
		})
		traySwitch.Role = evaui.RoleSecondary
		traySwitch.Checked = pending.trayEnabled
		sysItems = append(sysItems, traySwitch)
	}

	networkTabContent := container.NewVScroll(container.NewVBox(
		newSettingsHeading("NETWORK & ICE", "Configure signaling gateway endpoints, ICE servers, and desktop integration."),
		newSettingsSpacer(4),
		newFieldLegend("SIGNALING GATEWAY URL"),
		sigEntry,
		newSettingsSpacer(4),
		newFieldLegend("STUN / ICE SERVERS (COMMA-SEPARATED)"),
		stunEntry,
		netErrAlert,
		newSettingsSpacer(8),
		NewRule(),
		newSettingsSpacer(4),
		newSettingsSubHeading("SYSTEM INTEGRATION"),
		container.NewVBox(sysItems...),
	))

	// --- TAB 2: AUDIO ---
	inDevs := med.AudioInputs()
	outDevs := med.AudioOutputs()
	inNames, inNameToID := deviceNameMap(inDevs)
	outNames, outNameToID := deviceNameMap(outDevs)

	micSelect := evaui.NewSelect(inNames, func(choice string) {
		if id, ok := inNameToID[choice]; ok {
			pending.audioInID = id
			markDirty()
		}
	})
	micSelect.Role = evaui.RoleInformation
	micSelect.Selected = deviceNameByID(inDevs, med.AudioInputID)

	outSelect := evaui.NewSelect(outNames, func(choice string) {
		if id, ok := outNameToID[choice]; ok {
			pending.audioOutID = id
			markDirty()
		}
	})
	outSelect.Role = evaui.RoleInformation
	outSelect.Selected = deviceNameByID(outDevs, med.AudioOutID)

	levelMeter := evaui.NewMeter(0)
	levelMeter.Min = 0
	levelMeter.Max = 1
	levelMeter.Thickness = evaui.MeterMedium
	levelMeter.Segments = 20
	levelMeter.Ticks = 10
	levelMeter.ShowValue = true
	levelMeter.SetThresholds(0.15, 0.85, 0.50)

	testRunning := false
	var testBtn *evaui.Button
	testBtn = evaui.NewSolidButton("START LOOPBACK TEST", evaui.RoleSecondary, func() {
		if testRunning {
			med.StopAudioTest()
			testRunning = false
			levelMeter.SetValue(0)
			testBtn.SetText("START LOOPBACK TEST")
			testBtn.SetRole(evaui.RoleSecondary)
			return
		}
		testRunning = true
		testBtn.SetText("STOP LOOPBACK TEST")
		testBtn.SetRole(evaui.RoleAlert)
		_ = med.StartAudioTest(time.Second, func(level float64) {
			fyne.Do(func() {
				levelMeter.SetValue(level)
			})
		})
	})

	audioTabContent := container.NewVScroll(container.NewVBox(
		newSettingsHeading("AUDIO & DEVICES", "Select microphone and output devices, then run a quick loopback check."),
		newSettingsSpacer(4),
		newTwoColFields(
			opts.Mobile,
			container.NewVBox(newFieldLegend("MICROPHONE"), micSelect),
			container.NewVBox(newFieldLegend("SPEAKER / OUTPUT"), outSelect),
		),
		newSettingsSpacer(8),
		NewRule(),
		newSettingsSpacer(4),
		newSettingsSubHeading("1-SECOND LOOPBACK TEST", evaui.RoleSecondary),
		levelMeter,
		container.NewHBox(testBtn, layout.NewSpacer()),
	))

	// --- TAB 3: VIDEO ---
	camDevs := med.VideoInputs()
	camNames, camNameToID := deviceNameMap(camDevs)

	camSelect := evaui.NewSelect(camNames, func(choice string) {
		if id, ok := camNameToID[choice]; ok {
			pending.videoInID = id
			markDirty()
		}
	})
	camSelect.Role = evaui.RoleInformation
	camSelect.Selected = deviceNameByID(camDevs, med.VideoInputID)

	curCfg := pending.videoCfg
	camResLabels := make([]string, 0, len(media.WebcamResolutionPresets))
	camResByLabel := make(map[string]media.VideoResolutionPreset, len(media.WebcamResolutionPresets))
	selectedCamRes := media.WebcamResolutionPresets[1].Label
	for _, p := range media.WebcamResolutionPresets {
		camResLabels = append(camResLabels, p.Label)
		camResByLabel[p.Label] = p
		if p.Width == curCfg.CamWidth && p.Height == curCfg.CamHeight {
			selectedCamRes = p.Label
		}
	}
	camResSelect := evaui.NewSelect(camResLabels, func(choice string) {
		if p, ok := camResByLabel[choice]; ok {
			pending.videoCfg.CamWidth = p.Width
			pending.videoCfg.CamHeight = p.Height
			markDirty()
		}
	})
	camResSelect.Role = evaui.RoleInformation
	camResSelect.Selected = selectedCamRes

	camFPSLabels := make([]string, 0, len(media.WebcamFPSPresets))
	camFPSByLabel := make(map[string]int, len(media.WebcamFPSPresets))
	selectedCamFPS := fmt.Sprintf("%d", curCfg.CamFPS)
	for _, f := range media.WebcamFPSPresets {
		lbl := fmt.Sprintf("%d", f)
		camFPSLabels = append(camFPSLabels, lbl)
		camFPSByLabel[lbl] = f
	}
	if _, ok := camFPSByLabel[selectedCamFPS]; !ok {
		selectedCamFPS = "24"
	}
	camFPSSeg := evaui.NewSegmentedControl(camFPSLabels, evaui.RolePrimary, func(choice string) {
		if f, ok := camFPSByLabel[choice]; ok {
			pending.videoCfg.CamFPS = f
			markDirty()
		}
	})
	camFPSSeg.EqualWidth = true
	camFPSSeg.Selected = selectedCamFPS

	videoItems := []fyne.CanvasObject{
		newSettingsHeading("VIDEO & CAMERA", "Configure local camera capture and screen-share bandwidth caps for group calls."),
		newSettingsSpacer(4),
		newFieldLegend("CAMERA INPUT DEVICE"),
		camSelect,
		newSettingsSpacer(4),
		newTwoColFields(
			opts.Mobile,
			container.NewVBox(newFieldLegend("WEBCAM RESOLUTION"), camResSelect),
			container.NewVBox(newFieldLegend("WEBCAM FPS"), camFPSSeg),
		),
	}

	if !opts.Mobile {
		scrResLabels := make([]string, 0, len(media.ScreenResolutionPresets))
		scrResByLabel := make(map[string]media.VideoResolutionPreset, len(media.ScreenResolutionPresets))
		selectedScrRes := media.ScreenResolutionPresets[0].Label
		for _, p := range media.ScreenResolutionPresets {
			scrResLabels = append(scrResLabels, p.Label)
			scrResByLabel[p.Label] = p
			if p.Width == curCfg.ScreenMaxWidth && p.Height == curCfg.ScreenMaxHeight {
				selectedScrRes = p.Label
			}
		}
		scrResSelect := evaui.NewSelect(scrResLabels, func(choice string) {
			if p, ok := scrResByLabel[choice]; ok {
				pending.videoCfg.ScreenMaxWidth = p.Width
				pending.videoCfg.ScreenMaxHeight = p.Height
				markDirty()
			}
		})
		scrResSelect.Role = evaui.RoleInformation
		scrResSelect.Selected = selectedScrRes

		scrFPSLabels := make([]string, 0, len(media.ScreenFPSPresets))
		scrFPSByLabel := make(map[string]int, len(media.ScreenFPSPresets))
		selectedScrFPS := fmt.Sprintf("%d", curCfg.ScreenMaxFPS)
		for _, f := range media.ScreenFPSPresets {
			lbl := fmt.Sprintf("%d", f)
			scrFPSLabels = append(scrFPSLabels, lbl)
			scrFPSByLabel[lbl] = f
		}
		if _, ok := scrFPSByLabel[selectedScrFPS]; !ok {
			selectedScrFPS = "15"
		}
		scrFPSSeg := evaui.NewSegmentedControl(scrFPSLabels, evaui.RolePrimary, func(choice string) {
			if f, ok := scrFPSByLabel[choice]; ok {
				pending.videoCfg.ScreenMaxFPS = f
				markDirty()
			}
		})
		scrFPSSeg.EqualWidth = true
		scrFPSSeg.Selected = selectedScrFPS

		videoItems = append(videoItems,
			newSettingsSpacer(8),
			NewRule(),
			newSettingsSpacer(4),
			newSettingsSubHeading("SCREEN SHARE LIMITS", evaui.RoleSecondary),
			newTwoColFields(
				opts.Mobile,
				container.NewVBox(newFieldLegend("MAX SCREEN RESOLUTION"), scrResSelect),
				container.NewVBox(newFieldLegend("SHARE FRAME RATE (FPS)"), scrFPSSeg),
			),
		)
	}

	previewImg := canvas.NewImageFromImage(image.NewRGBA(image.Rect(0, 0, 320, 180)))
	previewImg.FillMode = canvas.ImageFillContain
	previewImg.ScaleMode = canvas.ImageScaleFastest
	previewImg.SetMinSize(fyne.NewSize(300, 170))

	previewRunning := false
	var previewBtn *evaui.Button
	previewBtn = evaui.NewSolidButton("START PREVIEW", evaui.RoleSecondary, func() {
		if previewRunning {
			med.StopVideoTest()
			previewRunning = false
			previewBtn.SetText("START PREVIEW")
			previewBtn.SetRole(evaui.RoleSecondary)
			return
		}
		previewRunning = true
		previewBtn.SetText("STOP PREVIEW")
		previewBtn.SetRole(evaui.RoleAlert)
		_ = med.StartVideoTest(func(img image.Image) {
			fyne.Do(func() {
				previewImg.Image = img
				previewImg.Refresh()
			})
		})
	})

	previewFrame := evaui.NewPanel("", evaui.RoleInformation, container.NewCenter(previewImg))
	previewFrame.NoPadding = true
	videoItems = append(videoItems,
		newSettingsSpacer(8),
		NewRule(),
		newSettingsSpacer(4),
		newSettingsSubHeading("LIVE CAMERA PREVIEW"),
		previewFrame,
		container.NewHBox(previewBtn, layout.NewSpacer()),
	)

	videoTabContent := container.NewVScroll(container.NewVBox(videoItems...))

	// --- TAB 4: ACCOUNT (RoleAlternative Blue + Danger Keys Panel) ---
	signPub, encPub := "", ""
	if id := mgr.Identity(); id != nil {
		signPub = id.Address()
		encPub = id.EncAddress()
	}
	signLbl := widget.NewLabel(signPub)
	signLbl.Truncation = fyne.TextTruncateEllipsis
	encLbl := widget.NewLabel(encPub)
	encLbl.Truncation = fyne.TextTruncateEllipsis

	seedEntry := widget.NewPasswordEntry()
	seedEntry.SetText(pending.seedHex)
	seedEntry.OnChanged = func(s string) {
		pending.seedHex = s
		markDirty()
	}

	copySeedBtn := evaui.NewButton("COPY SEED", evaui.RoleInformation, func() {
		win.Clipboard().SetContent(mgr.IdentitySeedHex())
	})
	importSeedBtn := evaui.NewSolidButton("IMPORT SEED FILE", evaui.RoleAlternative, func() {
		ShowSeedImportFilePicker(win, opts.Mobile, func(importedHex string) {
			if err := mgr.SetIdentityFromSeedHex(importedHex); err != nil {
				ShowErrorDialog(win, err)
				return
			}
			pending.seedHex = importedHex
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
	resetIDBtn := evaui.NewSolidButton("RESET IDENTITY", evaui.RoleAlert, func() {
		evaui.NewConfirmDialog(
			"RESET IDENTITY",
			"Generate a new cryptographic identity? Your previous seed will be replaced.",
			"RESET",
			"CANCEL",
			evaui.RoleAlert,
			func(ok bool) {
				if !ok {
					return
				}
				seedHex, err := mgr.GenerateIdentity()
				if err != nil {
					ShowErrorDialog(win, err)
					return
				}
				pending.seedHex = seedHex
				seedEntry.SetText(seedHex)
				if id := mgr.Identity(); id != nil {
					signLbl.SetText(id.Address())
					encLbl.SetText(id.EncAddress())
				}
				if cb.OnIdentityChanged != nil {
					cb.OnIdentityChanged(seedHex)
				}
			},
		).Show(win.Canvas())
	})

	keysSection := container.NewVBox(
		newSettingsSpacer(8),
		NewRule(),
		newSettingsSpacer(4),
		newSettingsSubHeading("CRYPTOGRAPHIC KEYS & RESET", evaui.RoleAlert),
		newTwoColFields(
			opts.Mobile,
			container.NewVBox(newFieldLegend("ED25519 KEY"), signLbl),
			container.NewVBox(newFieldLegend("X25519 KEY"), encLbl),
		),
		newSettingsSpacer(4),
		newFieldLegend("IDENTITY SEED"),
		seedEntry,
		container.NewHBox(copySeedBtn, importSeedBtn, layout.NewSpacer(), resetIDBtn),
	)

	accountTabContent := container.NewVScroll(container.NewVBox(
		newSettingsHeading("ACCOUNT & IDENTITY", "Manage your profile, linked devices, vault lock, and cryptographic keys."),
		newSettingsSpacer(4),
		BuildAccountsPanel(win, mgr, mgr.AccountManager()),
		keysSection,
	))

	// --- TAB 5: APPEARANCE ---
	paletteLabelToTheme := map[string]string{
		"ORIGINAL": ThemeEVAOriginal,
		"MODERN":   ThemeEVAModern,
		"MONO":     ThemeEVAMono,
	}
	themeToPaletteLabel := map[string]string{
		ThemeEVAOriginal: "ORIGINAL",
		ThemeEVAModern:   "MODERN",
		ThemeEVAMono:     "MONO",
	}

	previewTheme := func(name string) {
		if a := fyne.CurrentApp(); a != nil {
			a.Settings().SetTheme(NewAppTheme(name))
		}
	}

	themeSeg := evaui.NewSegmentedControl([]string{"ORIGINAL", "MODERN", "MONO"}, evaui.RolePrimary, func(choice string) {
		if name, ok := paletteLabelToTheme[choice]; ok {
			pending.themeName = name
			previewTheme(name)
			markDirty()
		}
	})
	themeSeg.EqualWidth = true
	if lbl, ok := themeToPaletteLabel[committedTheme]; ok {
		themeSeg.Selected = lbl
	} else {
		themeSeg.Selected = "ORIGINAL"
	}

	appearanceTabContent := container.NewVScroll(container.NewVBox(
		newSettingsHeading("APPEARANCE", "Select an EVA-UI visual palette. Previews live and reverts on Cancel."),
		newSettingsSpacer(4),
		newFieldLegend("COLOR PALETTE"),
		themeSeg,
	))

	// --- TAB 6: ABOUT ---
	aboutText := formatAppAbout() + "\nZero-knowledge E2EE P2P burner rooms (MLS + SFrame + WebRTC)."
	aboutAlert := evaui.NewAlert(evaui.AlertInfo, "COTILLA NATIVE CLIENT", aboutText)
	copyDiagBtn := evaui.NewButton("COPY DIAGNOSTICS", evaui.RoleInformation, func() {
		diag := fmt.Sprintf("%s\nSignaling: %s\nPalette: %s\n", formatAppAbout(), mgr.SignalingURL(), pending.themeName)
		win.Clipboard().SetContent(diag)
	})
	aboutTabContent := container.NewVScroll(container.NewVBox(
		newSettingsHeading("ABOUT", "Client build information and diagnostic snapshot."),
		newSettingsSpacer(4),
		aboutAlert,
		container.NewHBox(copyDiagBtn, layout.NewSpacer()),
	))

	// --- 6 Uniform Amber Tabs ---
	tabs := evaui.NewTabs(
		evaui.NewTabItem("01 // NETWORK", networkTabContent),
		evaui.NewTabItem("02 // AUDIO", audioTabContent),
		evaui.NewTabItem("03 // VIDEO", videoTabContent),
		evaui.NewTabItem("04 // ACCOUNT", accountTabContent),
		evaui.NewTabItem("05 // APPEARANCE", appearanceTabContent),
		evaui.NewTabItem("06 // ABOUT", aboutTabContent),
	)
	tabs.SetRole(evaui.RolePrimary)
	tabs.Borderless = true
	tabs.StripSurface = true
	if opts.Mobile {
		tabs.SetTabLocation(evaui.TabLocationTop)
	} else {
		tabs.SetTabLocation(evaui.TabLocationLeading)
		tabs.BarWidth = 200
		tabs.BarPadding = evaui.TabPadding{Top: 14, Left: 14, Bottom: 14}
	}
	tabs.OnSelected = func(_ *evaui.TabItem) {
		med.StopTests()
		if testRunning {
			testRunning = false
			levelMeter.SetValue(0)
			testBtn.SetText("START LOOPBACK TEST")
			testBtn.SetRole(evaui.RoleSecondary)
		}
		if previewRunning {
			previewRunning = false
			previewBtn.SetText("START PREVIEW")
			previewBtn.SetRole(evaui.RoleSecondary)
		}
	}

	tabIndex := map[string]int{
		"network":    0,
		"audio":      1,
		"video":      2,
		"account":    3,
		"appearance": 4,
		"about":      5,
	}
	if idx, ok := tabIndex[strings.ToLower(strings.TrimSpace(opts.InitialTab))]; ok {
		tabs.SelectIndex(idx)
	}

	// --- Commit & Rollback Logic ---
	commitPending := func() bool {
		parsedSTUN, err := ParseAndValidateSTUNURLs(pending.stunRaw)
		if err != nil {
			netErrAlert.Message = err.Error()
			netErrAlert.Show()
			netErrAlert.Refresh()
			tabs.SelectIndex(0)
			return false
		}
		netErrAlert.Hide()

		if newSeed := strings.TrimSpace(pending.seedHex); newSeed != "" && newSeed != mgr.IdentitySeedHex() {
			if err := mgr.SetIdentityFromSeedHex(newSeed); err != nil {
				ShowErrorDialog(win, err)
				return false
			}
			if cb.OnIdentityChanged != nil {
				cb.OnIdentityChanged(newSeed)
			}
		}

		if url := strings.TrimSpace(pending.signalingURL); url != "" && url != mgr.SignalingURL() {
			mgr.SetSignalingURL(url)
			if cb.OnSignalingChanged != nil {
				cb.OnSignalingChanged(url)
			}
		}

		mgr.SetSTUNURLs(parsedSTUN)
		if cb.OnSTUNChanged != nil {
			cb.OnSTUNChanged(parsedSTUN)
		}

		if pending.audioInID != med.AudioInputID {
			_ = med.SetAudioInputDevice(pending.audioInID)
			if cb.OnAudioInputChanged != nil {
				cb.OnAudioInputChanged(pending.audioInID)
			}
		}
		if pending.audioOutID != med.AudioOutID {
			_ = med.SetAudioOutputDevice(pending.audioOutID)
			if cb.OnAudioOutputChanged != nil {
				cb.OnAudioOutputChanged(pending.audioOutID)
			}
		}
		if pending.videoInID != med.VideoInputID {
			_ = med.SetVideoInputDevice(pending.videoInID)
			if cb.OnVideoInputChanged != nil {
				cb.OnVideoInputChanged(pending.videoInID)
			}
		}
		if pending.videoCfg != med.VideoCaptureConfig() {
			_ = med.SetVideoCaptureConfig(pending.videoCfg)
			if cb.OnVideoConfigChanged != nil {
				cb.OnVideoConfigChanged(med.VideoCaptureConfig())
			}
		}

		if pending.notifEnabled != opts.NotificationsEnabled {
			opts.NotificationsEnabled = pending.notifEnabled
			if cb.OnNotificationsChanged != nil {
				cb.OnNotificationsChanged(pending.notifEnabled)
			}
		}
		if !opts.Mobile && pending.trayEnabled != opts.TrayEnabled {
			opts.TrayEnabled = pending.trayEnabled
			if cb.OnTrayChanged != nil {
				cb.OnTrayChanged(pending.trayEnabled)
			}
		}

		if pending.themeName != committedTheme {
			committedTheme = pending.themeName
			if cb.OnThemeChanged != nil {
				cb.OnThemeChanged(committedTheme)
			}
		}

		dirty = false
		applyBtn.Disable()
		return true
	}

	cleanupAndRevert := func() {
		med.StopTests()
		if pending.themeName != committedTheme {
			previewTheme(committedTheme)
		}
	}

	// --- Footer Actions (DESIGN.md §4.4 + Pass 1 confirmed) ---
	cancelBtn = evaui.NewButton("CANCEL", evaui.RoleAlert, func() {
		if dlg != nil {
			dlg.Hide()
		}
	})

	applyBtn = evaui.NewButton("APPLY", evaui.RolePrimary, func() {
		if !dirty {
			return
		}
		commitPending()
	})
	applyBtn.Disable()

	saveBtn = evaui.NewSolidButton("SAVE", evaui.RolePrimary, func() {
		if dirty {
			if !commitPending() {
				return
			}
		}
		if dlg != nil {
			dlg.Hide()
		}
	})

	dlg = evaui.NewDialog("SETTINGS", evaui.RolePrimary, tabs, cancelBtn, applyBtn, saveBtn)
	dlg.Eyebrow = "SYSTEM CONFIGURATION"
	dlg.FlushContent = true
	dlg.FullScreen = opts.Mobile
	if !opts.Mobile {
		dlg.MinWidth = 800
		dlg.MinHeight = 620
	}
	dlg.OnDismiss = cleanupAndRevert
	dlg.Show(win.Canvas())

	return &SettingsHandle{
		Dialog:    dlg,
		Tabs:      tabs,
		CancelBtn: cancelBtn,
		ApplyBtn:  applyBtn,
		SaveBtn:   saveBtn,
		ThemeSeg:  themeSeg,
		SigEntry:  sigEntry,
		STUNEntry: stunEntry,
	}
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
			ShowErrorDialog(win, err)
			return
		}
		if r == nil {
			return
		}
		defer r.Close()
		raw, err := io.ReadAll(io.LimitReader(r, 4096))
		if err != nil {
			ShowErrorDialog(win, err)
			return
		}
		seedHex, err := ParseSeedBytes(raw)
		if err != nil {
			ShowErrorDialog(win, err)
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
	for _, d := range devs {
		if d.ID == "default" {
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
