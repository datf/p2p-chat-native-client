package ui

import (
	"image"
	"strings"
	"sync"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/data/binding"
	"fyne.io/fyne/v2/layout"
	evaui "github.com/datf/fyne-evaui"
	"github.com/datf/p2p-chat-native-client/internal/store"
)

// MediaStageCallbacks groups call control actions on the media stage.
type MediaStageCallbacks struct {
	OnToggleMic       func()
	OnToggleCam       func()
	OnToggleScreen    func()
	OnToggleSpeaker   func()
	OnDevicesMenu     func(anchor fyne.CanvasObject)
	OnToggleFullFocus func(full bool)
	OnSwitchToChat    func()
	OnLeaveCall       func()
	GetPeerGain       func(peerAddr string) float64
	OnSetPeerGain     func(peerAddr string, gain float64)
	OnToggleMute      func(peerAddr string) float64
	OnResetGain       func(peerAddr string)
	GetPeerInfo       func(peerAddr string) *store.PeerInfo
	OnStartDM         func(peerAddr string)
	OnPeerDetails     func(peer store.PeerInfo)
	OnEvictPeer       func(peer store.PeerInfo)
}

// MediaStageView renders the EVA-UI SFrame-encrypted A/V call stage with Presenter & Grid layouts,
// desktop Split/Full Call focus toggle, monolith evaui.Card tiles, and Pass 1 semantic call bar.
type MediaStageView struct {
	Root          fyne.CanvasObject
	Grid          *fyne.Container
	MicBtn        *evaui.Button
	CamBtn        *evaui.Button
	SpeakerBtn    *evaui.Button
	ScreenBtn     *evaui.Button
	DevicesBtn    *evaui.Button
	LeaveBtn      *evaui.Button
	SwitchChatBtn *evaui.Button
	LayoutSeg     *evaui.SegmentedControl
	FocusSeg      *evaui.SegmentedControl
	UnpinBtn      *evaui.Button
	ScopeLabel    *evaui.Badge
	DurationBadge *evaui.Badge

	win                  fyne.Window
	state                *store.AppState
	mobile               bool
	cb                   MediaStageCallbacks
	layoutMode           CallLayoutMode
	pinnedPeerAddr       string
	currentPrimaryTileID string
	callChannelTitle     string
	conversationLayouts  map[string]ConversationLayoutState
	tilesMu              sync.RWMutex
	tileFitModes         map[string]VideoFitMode
	tiles                map[string]*CallTile
	lastParticipants     []store.CallParticipant
	lastLayoutSig        string
	stageArea            *fyne.Container
	presenterContainer   *fyne.Container
	stripRow             *fyne.Container
	stripScroll          *container.Scroll
}

// NewMediaStageView builds the EVA-UI A/V stage bound to store.AppState call bindings.
func NewMediaStageView(win fyne.Window, state *store.AppState, mobile bool, cb MediaStageCallbacks) *MediaStageView {
	v := &MediaStageView{
		win:                 win,
		state:               state,
		mobile:              mobile,
		cb:                  cb,
		layoutMode:          CallLayoutPresenter,
		conversationLayouts: make(map[string]ConversationLayoutState),
		tileFitModes:        make(map[string]VideoFitMode),
		tiles:               make(map[string]*CallTile),
		Grid:                container.New(&responsiveGridLayout{gap: gridGap}),
	}

	v.stripRow = container.New(&centeredStripLayout{gap: gridGap})
	v.stripScroll = container.NewHScroll(v.stripRow)
	v.presenterContainer = container.New(&presenterStageLayout{gap: gridGap})
	v.stageArea = container.NewMax(v.presenterContainer)

	// --- Call Header Bar ---
	v.SwitchChatBtn = evaui.NewButton("← CHAT", evaui.RolePrimary, func() {
		if cb.OnSwitchToChat != nil {
			cb.OnSwitchToChat()
		}
	})
	v.SwitchChatBtn.Compact = true
	if !mobile {
		v.SwitchChatBtn.Hide()
	}

	v.ScopeLabel = evaui.NewBadge("CALL // # GROUP ROOM", evaui.BadgeMint)
	v.ScopeLabel.CutCorners = evaui.CornerTopRight

	v.DurationBadge = evaui.NewBadge("00:00", evaui.BadgeMonolith)
	v.DurationBadge.CutCorners = evaui.CornerTopLeft
	state.CallDuration.AddListener(binding.NewDataListener(func() {
		dur, _ := state.CallDuration.Get()
		fyne.Do(func() {
			if dur == "" {
				dur = "00:00"
			}
			v.DurationBadge.SetText(dur)
		})
	}))

	v.UnpinBtn = evaui.NewButton("UNPIN", evaui.RoleInformation, func() {
		v.SetPinnedPeer("")
	})
	v.UnpinBtn.Compact = true
	v.UnpinBtn.Hide()

	v.LayoutSeg = evaui.NewSegmentedControl([]string{"PRESENTER", "GRID"}, evaui.RoleInformation, func(val string) {
		if val == "GRID" {
			v.SetLayoutMode(CallLayoutGrid)
		} else {
			v.SetLayoutMode(CallLayoutPresenter)
		}
	})
	v.LayoutSeg.Selected = "PRESENTER"

	v.FocusSeg = evaui.NewSegmentedControl([]string{"SPLIT", "FULL CALL"}, evaui.RoleInformation, func(val string) {
		if cb.OnToggleFullFocus != nil {
			cb.OnToggleFullFocus(val == "FULL CALL")
		}
	})
	v.FocusSeg.Selected = "SPLIT"
	if mobile {
		v.FocusSeg.Hide()
	}

	// --- Call Control Bar (Pass 1 confirmed weights) ---
	// MicBtn: ALWAYS Solid Mint in both states.
	v.MicBtn = evaui.NewSolidButton("TURN MIC ON", evaui.RoleSecondary, cb.OnToggleMic)
	// Deafen / Cam / Screen: Tinted Mint when inactive, Solid Mint when active.
	v.SpeakerBtn = evaui.NewButton("DEAFEN", evaui.RoleSecondary, func() {
		if cb.OnToggleSpeaker != nil {
			cb.OnToggleSpeaker()
		}
	})
	v.CamBtn = evaui.NewButton("TURN CAM ON", evaui.RoleSecondary, cb.OnToggleCam)
	v.ScreenBtn = evaui.NewButton("SHARE SCREEN", evaui.RoleSecondary, cb.OnToggleScreen)
	if mobile {
		v.ScreenBtn.Hide()
	}
	v.DevicesBtn = evaui.NewButton("DEVICES ▾", evaui.RoleAlternative, nil)
	v.DevicesBtn.OnTapped = func() {
		if cb.OnDevicesMenu != nil {
			cb.OnDevicesMenu(v.DevicesBtn)
		}
	}
	v.LeaveBtn = evaui.NewSolidButton("HANG UP", evaui.RoleAlert, cb.OnLeaveCall)

	var header fyne.CanvasObject
	var controlDock fyne.CanvasObject
	if mobile {
		v.MicBtn.Compact = true
		v.SpeakerBtn.Compact = true
		v.CamBtn.Compact = true
		v.DevicesBtn.Compact = true
		v.LeaveBtn.Compact = true

		headerTop := container.NewBorder(
			nil, nil,
			container.NewHBox(v.SwitchChatBtn, v.ScopeLabel),
			v.DurationBadge,
		)
		headerSub := container.NewHBox(v.UnpinBtn, layout.NewSpacer(), v.LayoutSeg)
		header = container.NewVBox(headerTop, headerSub, NewRule())

		row1 := container.NewGridWithColumns(3, v.MicBtn, v.SpeakerBtn, v.CamBtn)
		row2 := container.NewGridWithColumns(2, v.DevicesBtn, v.LeaveBtn)
		controlDock = container.NewVBox(NewRule(), row1, row2)
	} else {
		headerLeft := container.NewHBox(v.ScopeLabel, v.DurationBadge)
		headerRight := container.NewHBox(v.UnpinBtn, v.LayoutSeg, v.FocusSeg)
		header = container.NewVBox(
			container.NewBorder(nil, nil, headerLeft, headerRight, layout.NewSpacer()),
			NewRule(),
		)

		controls := container.NewHBox(
			layout.NewSpacer(),
			v.MicBtn,
			v.SpeakerBtn,
			v.CamBtn,
			v.ScreenBtn,
			v.DevicesBtn,
			v.LeaveBtn,
			layout.NewSpacer(),
		)
		controlDock = container.NewVBox(NewRule(), controls)
	}

	v.Root = container.NewBorder(
		header,
		controlDock,
		nil, nil,
		v.stageArea,
	)
	return v
}

// SetCallChannelTitle updates the Mint CALL // <channel> badge text.
func (v *MediaStageView) SetCallChannelTitle(title string) {
	v.callChannelTitle = strings.TrimSpace(title)
	if v.callChannelTitle != "" {
		v.ScopeLabel.SetText("CALL // " + strings.ToUpper(v.callChannelTitle))
	}
}

// SetFullFocus synchronizes the desktop SPLIT | FULL CALL segmented control.
func (v *MediaStageView) SetFullFocus(full bool) {
	if v.FocusSeg == nil {
		return
	}
	target := "SPLIT"
	if full {
		target = "FULL CALL"
	}
	if v.FocusSeg.Selected != target {
		v.FocusSeg.Selected = target
		v.FocusSeg.Refresh()
	}
}

func (v *MediaStageView) activeScopeKey() string {
	if v.state != nil && v.state.CallScopeID != nil {
		if id, err := v.state.CallScopeID.Get(); err == nil && id != "" {
			return id
		}
	}
	return "__default__"
}

func (v *MediaStageView) activeCallIsDM() bool {
	if v.state != nil && v.state.CallIsDM != nil {
		if isDM, err := v.state.CallIsDM.Get(); err == nil {
			return isDM
		}
	}
	return false
}

// SetLayoutMode switches between Presenter (Stage) and Grid view modes for the active conversation.
func (v *MediaStageView) SetLayoutMode(mode CallLayoutMode) {
	scopeKey := v.activeScopeKey()
	cur := v.conversationLayouts[scopeKey]
	cur.HasManualOverride = true
	cur.ManualModeOverride = mode
	if mode == CallLayoutGrid {
		cur.PinnedViewID = ""
		v.pinnedPeerAddr = ""
	}
	v.conversationLayouts[scopeKey] = cur
	v.layoutMode = mode
	v.syncLayoutButtons()
	v.syncPinButton()
	v.lastLayoutSig = ""
	v.RefreshParticipants(v.lastParticipants)
}

// HandleTileClick toggles Grid <-> Presenter view when a tile is clicked.
func (v *MediaStageView) HandleTileClick(tileID string) {
	tileCount := len(BuildCallTileViews(v.lastParticipants))
	scopeKey := v.activeScopeKey()
	cur := v.conversationLayouts[scopeKey]
	next := HandleTileClick(cur, tileID, v.layoutMode, v.currentPrimaryTileID, tileCount)
	v.conversationLayouts[scopeKey] = next
	v.pinnedPeerAddr = next.PinnedViewID
	if next.HasManualOverride {
		v.layoutMode = next.ManualModeOverride
	}
	v.syncLayoutButtons()
	v.syncPinButton()
	v.lastLayoutSig = ""
	v.RefreshParticipants(v.lastParticipants)
}

// LayoutMode returns the active CallLayoutMode.
func (v *MediaStageView) LayoutMode() CallLayoutMode {
	return v.layoutMode
}

// TogglePin pins peerAddr on the Presenter stage, or unpins if already pinned.
// No-op in single-pane calls (<= 1 participant).
func (v *MediaStageView) TogglePin(peerAddr string) {
	tileCount := len(BuildCallTileViews(v.lastParticipants))
	if tileCount <= 1 {
		if v.pinnedPeerAddr != "" {
			v.SetPinnedPeer("")
		}
		return
	}
	if v.pinnedPeerAddr == peerAddr {
		v.SetPinnedPeer("")
		return
	}
	v.SetPinnedPeer(peerAddr)
}

// SetPinnedPeer pins peerAddr (or clears pinning when empty) and switches to Presenter mode if pinning.
func (v *MediaStageView) SetPinnedPeer(peerAddr string) {
	scopeKey := v.activeScopeKey()
	cur := v.conversationLayouts[scopeKey]
	cur.PinnedViewID = peerAddr
	if peerAddr != "" {
		cur.HasManualOverride = true
		cur.ManualModeOverride = CallLayoutPresenter
		v.layoutMode = CallLayoutPresenter
	}
	v.conversationLayouts[scopeKey] = cur
	v.pinnedPeerAddr = peerAddr
	v.syncLayoutButtons()
	v.syncPinButton()
	v.lastLayoutSig = ""
	v.RefreshParticipants(v.lastParticipants)
}

// SetTileFitMode updates a peer tile's Fit/Crop display mode (default: VideoFitContain).
func (v *MediaStageView) SetTileFitMode(peerAddr string, mode VideoFitMode) {
	v.tilesMu.Lock()
	v.tileFitModes[peerAddr] = mode
	tile, ok := v.tiles[peerAddr]
	v.tilesMu.Unlock()
	if ok && tile != nil {
		tile.SetFitMode(mode)
	}
}

// RefreshPeerGain updates the volume state on peerAddr's tile if present.
func (v *MediaStageView) RefreshPeerGain(peerAddr string, gain float64) {
	raw := stripTilePrefix(peerAddr)
	v.tilesMu.RLock()
	var matched []*CallTile
	if tile, ok := v.tiles[peerAddr]; ok && tile != nil {
		matched = append(matched, tile)
	}
	if camID := "cam:" + raw; camID != peerAddr {
		if tile, ok := v.tiles[camID]; ok && tile != nil {
			matched = append(matched, tile)
		}
	}
	v.tilesMu.RUnlock()
	for _, tile := range matched {
		tile.SetPeerGain(gain)
	}
}

// UpdateTileFrame pushes a decoded video frame directly to tileID's tile with coalescing,
// bypassing structural layout rebuilds. Accepts "cam:<peer>", "screen:<peer>", or bare "<peer>".
func (v *MediaStageView) UpdateTileFrame(tileID string, frame image.Image) {
	v.tilesMu.RLock()
	tile, ok := v.tiles[tileID]
	if !ok {
		tile, ok = v.tiles["cam:"+tileID]
	}
	v.tilesMu.RUnlock()
	if ok && tile != nil {
		tile.SetFrameAsync(frame)
	}
}

// ResetForLeave clears transient per-call UI state (pinning, seen screens, and Fit/Crop overrides).
func (v *MediaStageView) ResetForLeave() {
	scopeKey := v.activeScopeKey()
	if cur, ok := v.conversationLayouts[scopeKey]; ok {
		cur.PinnedViewID = ""
		cur.AutoFocusedScreenID = ""
		cur.SeenScreenIDs = nil
		v.conversationLayouts[scopeKey] = cur
	}
	v.pinnedPeerAddr = ""
	v.currentPrimaryTileID = ""
	v.tilesMu.Lock()
	clear(v.tileFitModes)
	v.tilesMu.Unlock()
	v.lastLayoutSig = ""
	v.syncPinButton()
	v.SetFullFocus(false)
}

func (v *MediaStageView) syncLayoutButtons() {
	if v.LayoutSeg == nil {
		return
	}
	want := "PRESENTER"
	if v.layoutMode == CallLayoutGrid {
		want = "GRID"
	}
	if v.LayoutSeg.Selected != want {
		v.LayoutSeg.Selected = want
		v.LayoutSeg.Refresh()
	}
}

func (v *MediaStageView) syncPinButton() {
	if v.pinnedPeerAddr != "" {
		v.UnpinBtn.Show()
	} else {
		v.UnpinBtn.Hide()
	}
}

// RefreshParticipants updates call stage tiles and only rebuilds container layouts
// when participant membership, layout mode, pinned peer, or primary selection changes.
func (v *MediaStageView) RefreshParticipants(participants []store.CallParticipant) {
	v.lastParticipants = append(v.lastParticipants[:0], participants...)
	tileViews := BuildCallTileViews(participants)
	scopeKey := v.activeScopeKey()
	lastSpeaker := ""
	if v.state != nil {
		lastSpeaker = v.state.LastSpeakerAddr()
	}
	res := ResolveCallLayoutPolicy(
		tileViews,
		len(participants),
		v.activeCallIsDM(),
		v.conversationLayouts[scopeKey],
		lastSpeaker,
	)
	v.conversationLayouts[scopeKey] = res.NextState
	modeChanged := v.layoutMode != res.EffectiveMode
	pinChanged := v.pinnedPeerAddr != res.NextState.PinnedViewID
	v.layoutMode = res.EffectiveMode
	v.pinnedPeerAddr = res.NextState.PinnedViewID
	if modeChanged {
		v.syncLayoutButtons()
	}
	if pinChanged {
		v.syncPinButton()
	}

	seen := make(map[string]bool, len(tileViews))
	for _, tv := range tileViews {
		seen[tv.PeerAddr] = true
		rawPeer := stripTilePrefix(tv.PeerAddr)
		v.tilesMu.RLock()
		tile, ok := v.tiles[tv.PeerAddr]
		v.tilesMu.RUnlock()
		if !ok {
			tile = v.newWiredTile(tv)
			v.tilesMu.Lock()
			v.tiles[tv.PeerAddr] = tile
			v.tilesMu.Unlock()
		} else {
			tile.SetParticipant(tv)
		}
		if v.cb.GetPeerGain != nil && !tv.IsLocal {
			tile.SetPeerGain(v.cb.GetPeerGain(rawPeer))
		}
		tile.SetPinned(v.pinnedPeerAddr != "" && (v.pinnedPeerAddr == tv.PeerAddr || v.pinnedPeerAddr == rawPeer))
	}
	v.tilesMu.Lock()
	for addr := range v.tiles {
		if !seen[addr] {
			delete(v.tiles, addr)
			delete(v.tileFitModes, addr)
		}
	}
	v.tilesMu.Unlock()

	if v.layoutMode == CallLayoutGrid {
		v.currentPrimaryTileID = ""
		v.applyGridLayout(tileViews)
		return
	}
	v.applyPresenterSelection(res.Selection)
}

func (v *MediaStageView) newWiredTile(p store.CallParticipant) *CallTile {
	tile := NewCallTile(p)
	if mode, ok := v.tileFitModes[p.PeerAddr]; ok {
		tile.SetFitMode(mode)
	}
	addr := p.PeerAddr
	tile.SetCallbacks(
		func() { v.HandleTileClick(addr) },
		func(pos fyne.Position) { v.openTileMenu(addr, pos) },
	)
	return tile
}

func (v *MediaStageView) applyGridLayout(participants []store.CallParticipant) {
	var sig strings.Builder
	sig.WriteString("grid:")
	objs := make([]fyne.CanvasObject, 0, len(participants))
	v.tilesMu.RLock()
	for _, p := range participants {
		sig.WriteString(p.PeerAddr)
		sig.WriteByte(',')
		if tile, ok := v.tiles[p.PeerAddr]; ok {
			objs = append(objs, tile)
		}
	}
	v.tilesMu.RUnlock()
	if sig.String() == v.lastLayoutSig {
		return
	}
	v.lastLayoutSig = sig.String()
	v.Grid.Objects = objs
	v.stageArea.Objects = []fyne.CanvasObject{v.Grid}
	v.Grid.Refresh()
	v.stageArea.Refresh()
}

func (v *MediaStageView) applyPresenterSelection(sel StageSelection) {
	if sel.Primary == nil {
		v.currentPrimaryTileID = ""
		if v.lastLayoutSig == "presenter:empty" {
			return
		}
		v.lastLayoutSig = "presenter:empty"
		v.presenterContainer.Objects = nil
		v.stripRow.Objects = nil
		v.stageArea.Objects = []fyne.CanvasObject{v.presenterContainer}
		v.presenterContainer.Refresh()
		v.stageArea.Refresh()
		return
	}
	v.currentPrimaryTileID = sel.Primary.PeerAddr

	var sig strings.Builder
	sig.WriteString("presenter:")
	sig.WriteString(sel.Primary.PeerAddr)
	sig.WriteByte('|')
	for _, sp := range sel.Strip {
		sig.WriteString(sp.PeerAddr)
		sig.WriteByte(',')
	}
	if sig.String() == v.lastLayoutSig {
		return
	}
	v.lastLayoutSig = sig.String()

	v.tilesMu.RLock()
	primaryTile := v.tiles[sel.Primary.PeerAddr]
	stripObjs := make([]fyne.CanvasObject, 0, len(sel.Strip))
	for _, sp := range sel.Strip {
		if st, ok := v.tiles[sp.PeerAddr]; ok {
			stripObjs = append(stripObjs, st)
		}
	}
	v.tilesMu.RUnlock()
	if sel.IsSinglePane || len(sel.Strip) == 0 {
		v.stripRow.Objects = nil
		v.stripScroll.Hide()
		v.presenterContainer.Objects = []fyne.CanvasObject{primaryTile}
	} else {
		v.stripRow.Objects = stripObjs
		v.stripScroll.Show()
		v.presenterContainer.Objects = []fyne.CanvasObject{primaryTile, v.stripScroll}
	}
	v.stageArea.Objects = []fyne.CanvasObject{v.presenterContainer}
	v.stripRow.Refresh()
	v.presenterContainer.Refresh()
	v.stageArea.Refresh()
}

func (v *MediaStageView) openTileMenu(tileID string, pos fyne.Position) {
	v.tilesMu.RLock()
	tile, ok := v.tiles[tileID]
	v.tilesMu.RUnlock()
	if !ok {
		return
	}
	p := tile.participant
	rawPeer := stripTilePrefix(p.PeerAddr)
	menuName := p.DisplayName
	if menuName == "" {
		menuName = p.ShortAddr
	}
	subtitle := ""
	var peerInfo *store.PeerInfo
	if p.IsLocal {
		subtitle = "You"
	} else if p.IsScreen {
		subtitle = "Shared Screen"
	} else if v.cb.GetPeerInfo != nil {
		if pi := v.cb.GetPeerInfo(rawPeer); pi != nil {
			peerInfo = pi
			if pi.IsDirect {
				subtitle = "Direct P2P"
			} else {
				subtitle = "Relayed Peer"
			}
		}
	}
	var onTogglePin func(string)
	if len(BuildCallTileViews(v.lastParticipants)) > 1 {
		onTogglePin = func(_ string) { v.TogglePin(tileID) }
	}
	ShowPeerContextPopUp(v.win, pos, PeerContextMenuTarget{
		PeerAddr:   rawPeer,
		ShortAddr:  menuName,
		Subtitle:   subtitle,
		IsLocal:    p.IsLocal,
		InCallTile: true,
		HasVideo:   p.HasVideo || p.IsScreen,
		IsPinned:   v.pinnedPeerAddr == tileID,
		FitMode:    tile.FitMode(),
		PeerInfo:   peerInfo,
	}, PeerContextMenuCallbacks{
		GetPeerGain: v.cb.GetPeerGain,
		OnSetPeerGain: func(addr string, gain float64) {
			if v.cb.OnSetPeerGain != nil {
				v.cb.OnSetPeerGain(addr, gain)
			}
			v.RefreshPeerGain("cam:"+addr, gain)
		},
		OnToggleMute: func(addr string) float64 {
			if v.cb.OnToggleMute != nil {
				g := v.cb.OnToggleMute(addr)
				v.RefreshPeerGain("cam:"+addr, g)
				return g
			}
			return 1.0
		},
		OnResetGain: func(addr string) {
			if v.cb.OnResetGain != nil {
				v.cb.OnResetGain(addr)
			}
			v.RefreshPeerGain("cam:"+addr, 1.0)
		},
		OnTogglePin:   onTogglePin,
		OnSetFitMode:  func(_ string, mode VideoFitMode) { v.SetTileFitMode(tileID, mode) },
		OnStartDM:     v.cb.OnStartDM,
		OnPeerDetails: v.cb.OnPeerDetails,
		OnEvictPeer:   v.cb.OnEvictPeer,
	})
}

// UpdateControls refreshes call control button labels and Pass 1 semantic solid/tinted states.
func (v *MediaStageView) UpdateControls(isDM bool, epoch int, mic, cam, screen, outputMuted bool) {
	_ = epoch
	if v.callChannelTitle == "" {
		if isDM {
			v.ScopeLabel.SetText("CALL // 1:1 DM")
		} else {
			v.ScopeLabel.SetText("CALL // # GROUP ROOM")
		}
	}

	// MicBtn: ALWAYS Solid Mint in both states.
	v.MicBtn.SetSolid(true)
	if mic {
		if v.mobile {
			v.MicBtn.SetText("MUTE MIC")
		} else {
			v.MicBtn.SetText("MUTE MIC")
		}
	} else {
		if v.mobile {
			v.MicBtn.SetText("MIC ON")
		} else {
			v.MicBtn.SetText("TURN MIC ON")
		}
	}

	// SpeakerBtn (Deafen): Tinted Mint when normal -> Solid Mint when deafened.
	v.SpeakerBtn.SetSolid(outputMuted)
	if outputMuted {
		v.SpeakerBtn.SetText("UNDEAFEN")
	} else {
		v.SpeakerBtn.SetText("DEAFEN")
	}

	// CamBtn: Tinted Mint when off -> Solid Mint when ON.
	v.CamBtn.SetSolid(cam)
	if cam {
		if v.mobile {
			v.CamBtn.SetText("CAM OFF")
		} else {
			v.CamBtn.SetText("TURN CAM OFF")
		}
	} else {
		if v.mobile {
			v.CamBtn.SetText("CAM ON")
		} else {
			v.CamBtn.SetText("TURN CAM ON")
		}
	}

	// ScreenBtn: Tinted Mint when off -> Solid Mint when ON.
	v.ScreenBtn.SetSolid(screen)
	if screen {
		v.ScreenBtn.SetText("STOP SHARING")
	} else {
		v.ScreenBtn.SetText("SHARE SCREEN")
	}
}
