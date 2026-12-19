package ui

import (
	"image/color"
	"net/url"
	"strings"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/data/binding"
	"fyne.io/fyne/v2/layout"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"
	evaui "github.com/datf/fyne-evaui"
	"github.com/datf/p2p-chat-native-client/internal/store"
)

// WelcomeView renders the EVA-UI Landing screen: Create Ephemeral Room, Join Existing Room,
// Signaling & Settings, and Import Profile.
type WelcomeView struct {
	Root              fyne.CanvasObject
	RoomNameEntry     *widget.Entry
	RoomDescEntry     *widget.Entry
	CreateBtn         *evaui.Button
	JoinEntry         *widget.Entry
	JoinBtn           *evaui.Button
	ImportBtn         *evaui.Button
	SettingsBtn       *evaui.Button
	IdentityBadge     *evaui.Badge
	SignalingBadge    *evaui.Badge
	onCreateWithProps func(name, desc string)
}

// SetOnJoinRecentRoom is kept for compatibility; recent rooms now live in the sidebar.
func (v *WelcomeView) SetOnJoinRecentRoom(_ func(r store.RecentRoom)) {}

// SetOnCreateWithProps registers a handler invoked with optional room name & description.
func (v *WelcomeView) SetOnCreateWithProps(fn func(name, desc string)) {
	v.onCreateWithProps = fn
}

// SetSignalingURL updates the top-strip signaling status badge.
func (v *WelcomeView) SetSignalingURL(rawURL string) {
	if v.SignalingBadge == nil {
		return
	}
	trimmed := strings.TrimSpace(rawURL)
	if trimmed == "" {
		v.SignalingBadge.SetVariant(evaui.BadgeEmergency)
		v.SignalingBadge.SetText("NO SIGNALING")
		return
	}
	label := trimmed
	if u, err := url.Parse(trimmed); err == nil && u.Host != "" {
		label = "SIG // " + strings.ToUpper(u.Host)
	}
	v.SignalingBadge.SetVariant(evaui.BadgeMint)
	v.SignalingBadge.SetText(label)
}

// NewWelcomeView builds the desktop Welcome screen bound to state and callbacks.
func NewWelcomeView(
	state *store.AppState,
	onCreate func(),
	onJoin func(link string),
	onImportSeed func(),
	onSettings func(),
) *WelcomeView {
	return NewWelcomeViewWithOptions(nil, state, false, "", onCreate, onJoin, onImportSeed, onSettings)
}

// NewWelcomeViewWithOptions builds the responsive EVA-UI Landing screen for desktop or mobile.
func NewWelcomeViewWithOptions(
	win fyne.Window,
	state *store.AppState,
	mobile bool,
	signalingURL string,
	onCreate func(),
	onJoin func(link string),
	onImport func(),
	onSettings func(),
) *WelcomeView {
	v := &WelcomeView{}

	// --- Top Brand Header (box-free with horizontal separator) ---
	titleTxt := canvas.NewText("COTILLA", evaui.RoleColor(nil, evaui.RolePrimary))
	titleTxt.TextStyle = fyne.TextStyle{Bold: true}
	titleTxt.TextSize = activeThemeSize(theme.SizeNameHeadingText, 24) * 1.4

	tagline := canvas.NewText("ZERO-KNOWLEDGE P2P BURNER ROOMS · MLS + SFRAME", evaui.Color(nil, evaui.ColorNameMuted))
	tagline.TextSize = activeThemeSize(theme.SizeNameText, 14)

	v.IdentityBadge = evaui.NewBadge("ID // --------", evaui.BadgeMonolith)
	v.IdentityBadge.CutCorners = evaui.CornerTopRight
	v.IdentityBadge.OnTapped = func() {
		if win != nil {
			if addr, err := state.SelfAddress.Get(); err == nil && addr != "" {
				win.Clipboard().SetContent(addr)
				state.PushToast("Copied identity key", false)
			}
		}
	}
	syncID := func() {
		short, _ := state.SelfShort.Get()
		if short == "" {
			short = "--------"
		}
		v.IdentityBadge.SetText("ID // " + strings.ToUpper(short))
	}
	syncID()
	state.SelfShort.AddListener(binding.NewDataListener(func() {
		fyne.Do(syncID)
	}))

	v.SignalingBadge = evaui.NewBadge("NO SIGNALING", evaui.BadgeEmergency)
	v.SignalingBadge.CutCorners = evaui.CornerTopLeft
	v.SetSignalingURL(signalingURL)

	var topStrip fyne.CanvasObject
	if mobile {
		topStrip = container.NewVBox(
			container.NewBorder(nil, nil, titleTxt, v.IdentityBadge),
			container.NewHBox(v.SignalingBadge),
			tagline,
		)
	} else {
		leftBrand := container.NewVBox(titleTxt, tagline)
		rightBadges := container.NewHBox(v.IdentityBadge, v.SignalingBadge)
		topStrip = container.NewBorder(nil, nil, leftBrand, container.NewCenter(rightBadges))
	}
	header := newOpaqueChrome(container.NewVBox(
		container.NewPadded(topStrip),
		NewRule(),
	))

	// --- Section 1: Create Ephemeral Room ---
	createHeading := canvas.NewText("CREATE EPHEMERAL ROOM", color.White)
	createHeading.TextStyle = fyne.TextStyle{Bold: true}
	createHeading.TextSize = activeThemeSize(theme.SizeNameHeadingText, 24) * 1.1

	ephemeralHint := canvas.NewText("No account needed — keys live in RAM.", evaui.Color(nil, evaui.ColorNameMuted))
	ephemeralHint.TextSize = activeThemeSize(theme.SizeNameText, 14)

	v.RoomNameEntry = widget.NewEntry()
	v.RoomNameEntry.SetPlaceHolder("Room name (optional)")
	v.RoomDescEntry = widget.NewEntry()
	v.RoomDescEntry.SetPlaceHolder("Description (optional)")

	v.CreateBtn = evaui.NewSolidButton("CREATE ROOM", evaui.RolePrimary, func() {
		name := strings.TrimSpace(v.RoomNameEntry.Text)
		desc := strings.TrimSpace(v.RoomDescEntry.Text)
		if v.onCreateWithProps != nil {
			v.onCreateWithProps(name, desc)
		} else if onCreate != nil {
			onCreate()
		}
	})

	createFields := newTwoColFields(
		mobile,
		container.NewVBox(newFieldLegend("ROOM NAME (OPTIONAL)"), v.RoomNameEntry),
		container.NewVBox(newFieldLegend("DESCRIPTION (OPTIONAL)"), v.RoomDescEntry),
	)
	var createActionRow fyne.CanvasObject
	if mobile {
		createActionRow = v.CreateBtn
	} else {
		createActionRow = container.NewHBox(v.CreateBtn, layout.NewSpacer())
	}
	createSection := container.NewVBox(
		createHeading,
		ephemeralHint,
		newSettingsSpacer(8),
		createFields,
		newSettingsSpacer(6),
		createActionRow,
	)

	// --- Section 2: Join Existing Room ---
	joinHeading := canvas.NewText("JOIN EXISTING ROOM", color.White)
	joinHeading.TextStyle = fyne.TextStyle{Bold: true}
	joinHeading.TextSize = activeThemeSize(theme.SizeNameHeadingText, 24) * 1.1

	joinHint := canvas.NewText("Enter a signed #room=... link or cotilla:// invite URI.", evaui.Color(nil, evaui.ColorNameMuted))
	joinHint.TextSize = activeThemeSize(theme.SizeNameText, 14)

	v.JoinEntry = widget.NewEntry()
	v.JoinEntry.SetPlaceHolder("Paste invite URL or #room=...&key=...&sig=...")
	v.JoinBtn = evaui.NewSolidButton("JOIN ROOM", evaui.RolePrimary, func() {
		link := strings.TrimSpace(v.JoinEntry.Text)
		if link != "" && onJoin != nil {
			onJoin(link)
		}
	})
	v.JoinBtn.Disable()

	syncJoinBtn := func(s string) {
		if strings.TrimSpace(s) == "" {
			v.JoinBtn.Disable()
		} else {
			v.JoinBtn.Enable()
		}
	}
	v.JoinEntry.OnChanged = syncJoinBtn
	v.JoinEntry.OnSubmitted = func(text string) {
		if strings.TrimSpace(text) != "" && onJoin != nil {
			onJoin(strings.TrimSpace(text))
		}
	}

	var joinInputRow fyne.CanvasObject
	if mobile {
		joinInputRow = container.NewVBox(v.JoinEntry, v.JoinBtn)
	} else {
		joinInputRow = container.NewBorder(nil, nil, nil, v.JoinBtn, v.JoinEntry)
	}
	joinSection := container.NewVBox(
		joinHeading,
		joinHint,
		newSettingsSpacer(8),
		newFieldLegend("INVITE LINK OR ROOM URI"),
		joinInputRow,
	)

	// --- Bottom Footer Bar ---
	settingsLabel := "SIGNALING & SETTINGS"
	importLabel := "IMPORT PROFILE"
	if mobile {
		settingsLabel = "SETTINGS"
		importLabel = "IMPORT"
	}
	v.SettingsBtn = evaui.NewButton(settingsLabel, evaui.RoleSecondary, onSettings)
	v.ImportBtn = evaui.NewButton(importLabel, evaui.RoleAlternative, onImport)

	var footerBar fyne.CanvasObject
	if mobile {
		footerBar = container.NewVBox(
			NewRule(),
			container.NewPadded(container.NewGridWithColumns(2, v.SettingsBtn, v.ImportBtn)),
		)
	} else {
		footerBar = container.NewVBox(
			NewRule(),
			container.NewPadded(container.NewBorder(nil, nil, v.SettingsBtn, v.ImportBtn)),
		)
	}

	footerBar = newOpaqueChrome(footerBar)

	// --- Main Content ---
	body := container.NewPadded(container.NewVBox(
		newSettingsSpacer(8),
		createSection,
		newSettingsSpacer(16),
		NewRule(),
		newSettingsSpacer(16),
		joinSection,
	))
	center := container.NewVScroll(body)

	// Paint center scroll area before opaque header/footer chrome so nested
	// scrollables (such as widget.Entry) cannot bleed over header/footer controls.
	v.Root = container.New(
		layout.NewBorderLayout(header, footerBar, nil, nil),
		center,
		header,
		footerBar,
	)
	return v
}

// RefreshRecent is kept for compatibility; recent rooms are now shown as tabs in SidebarView.
func (v *WelcomeView) RefreshRecent(_ []store.RecentRoom) {}
