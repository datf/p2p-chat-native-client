package ui

import (
	"fmt"
	"image/color"
	"strings"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/data/binding"
	"fyne.io/fyne/v2/layout"
	evaui "github.com/datf/fyne-evaui"
	"github.com/datf/p2p-chat-native-client/internal/store"
)

// SidebarCallbacks groups actions triggered from the room sidebar.
type SidebarCallbacks struct {
	OnSelectSession  func(sessionID string)
	OnCloseDM        func(peerAddr string)
	OnToggleCall     func()
	OnFocusCall      func()
	OnSettings       func()
	OnCreateOrJoin   func()
	OnJoinRecentRoom func(room store.RecentRoom)
	OnStartDM        func(peerAddr string)
	OnPeerDetails    func(peer store.PeerInfo)
	GetPeerGain      func(peerAddr string) float64
	OnSetPeerGain    func(peerAddr string, gain float64)
	OnToggleMute     func(peerAddr string) float64
	OnResetGain      func(peerAddr string)
	OnEvictPeer      func(peer store.PeerInfo)
}

// SidebarView renders the EVA-UI workspace channel tabs (with Group Chats and Direct 1:1
// section headings), Active Call Strip (Secondary Mint, visible only when in call),
// and Footer status + Settings trigger (Alternative Blue).
// On desktop, SetSharedContent attaches the main chat area directly as the shared content
// pane of ChannelTabs so active tabs cut seamlessly into the vertical seam divider.
type SidebarView struct {
	Root        fyne.CanvasObject
	ChannelTabs *evaui.Tabs
	SettingsBtn *evaui.Button

	win             fyne.Window
	dms             []store.ChatSession
	recentRooms     []store.RecentRoom
	activeRoomID    string
	cb              SidebarCallbacks
	activeSessionID string
	inGroupRoom     bool
	mainName        string
	mainUnread      int
	callJoined      bool
	callScopeID     string
	callScopeTitle  string

	sharedContent  fyne.CanvasObject
	syncingTabs    bool
	tabSessionIDs  map[*evaui.TabItem]string
	tabRecentRooms map[*evaui.TabItem]store.RecentRoom
}

// NewSidebarView constructs the EVA-UI sidebar bound to state and callbacks.
func NewSidebarView(win fyne.Window, state *store.AppState, cb SidebarCallbacks) *SidebarView {
	s := &SidebarView{
		win:             win,
		cb:              cb,
		activeSessionID: "main",
		inGroupRoom:     true,
		mainName:        "Group Room",
		tabSessionIDs:   make(map[*evaui.TabItem]string),
		tabRecentRooms:  make(map[*evaui.TabItem]store.RecentRoom),
	}

	// --- Leading Sidebar Tabs (Group Chats + Direct 1:1 with section headings) ---
	s.ChannelTabs = evaui.NewTabs()
	s.ChannelTabs.Location = evaui.TabLocationLeading
	s.ChannelTabs.Borderless = true
	s.ChannelTabs.BarWidth = 240
	s.ChannelTabs.BarPadding = evaui.TabPadding{Top: 14, Left: 14, Bottom: 14}
	s.ChannelTabs.OnSelected = func(item *evaui.TabItem) {
		if s.syncingTabs || item == nil {
			return
		}
		if recent, ok := s.tabRecentRooms[item]; ok {
			if s.cb.OnJoinRecentRoom != nil {
				s.cb.OnJoinRecentRoom(recent)
			}
			return
		}
		sessID, ok := s.tabSessionIDs[item]
		if !ok {
			return
		}
		if sessID == "__create_or_join__" {
			if s.cb.OnCreateOrJoin != nil {
				s.cb.OnCreateOrJoin()
			}
			return
		}
		if s.cb.OnSelectSession != nil {
			s.cb.OnSelectSession(sessID)
		}
	}
	s.rebuildChannelTabs()

	// --- Footer: Profile / Status Box + Settings (RoleAlternative Blue) ---
	avatarBadge := evaui.NewBadge("ME", evaui.BadgeAmber)
	avatarBadge.CutCorners = evaui.CornerTopRight

	nameTxt := canvas.NewText("LOCAL PEER", color.White)
	nameTxt.TextStyle = fyne.TextStyle{Bold: true}
	nameTxt.TextSize = 13

	statusTxt := canvas.NewText("DISCONNECTED", evaui.Color(nil, evaui.ColorNameMint))
	statusTxt.TextSize = 11

	syncProfile := func() {
		selfAddr, _ := state.SelfAddress.Get()
		selfShort, _ := state.SelfShort.Get()
		name := selfShort
		if selfAddr != "" {
			if resolved := state.ResolveDisplayName(selfAddr, ""); resolved != "" {
				name = resolved
			}
		}
		if strings.TrimSpace(name) == "" {
			name = "LOCAL PEER"
		}
		name = strings.ToUpper(name)
		nameTxt.Text = name
		nameTxt.Refresh()

		initials := profileInitials(name)
		avatarBadge.SetText(initials)
	}
	syncStatus := func() {
		st, _ := state.StatusText.Get()
		if strings.TrimSpace(st) == "" {
			st = "OFFLINE"
		}
		statusTxt.Text = strings.ToUpper(st)
		if strings.Contains(statusTxt.Text, "ONLINE") || strings.Contains(statusTxt.Text, "CONNECTED") {
			statusTxt.Color = evaui.Color(nil, evaui.ColorNameMint)
		} else {
			statusTxt.Color = evaui.Color(nil, evaui.ColorNameMuted)
		}
		statusTxt.Refresh()
	}
	syncProfile()
	syncStatus()
	state.SelfAddress.AddListener(binding.NewDataListener(func() { fyne.Do(syncProfile) }))
	state.SelfShort.AddListener(binding.NewDataListener(func() { fyne.Do(syncProfile) }))
	state.StatusText.AddListener(binding.NewDataListener(func() { fyne.Do(syncStatus) }))

	s.SettingsBtn = evaui.NewButton("≡", evaui.RoleAlternative, cb.OnSettings)
	s.SettingsBtn.Compact = true

	profileBox := evaui.NewPanel("", evaui.RoleInformation, container.NewBorder(
		nil, nil,
		container.NewCenter(avatarBadge),
		container.NewCenter(s.SettingsBtn),
		container.NewVBox(layout.NewSpacer(), nameTxt, statusTxt, layout.NewSpacer()),
	))
	profileBox.Tight = true

	footer := container.NewVBox(
		NewRule(),
		container.NewPadded(profileBox),
	)
	s.ChannelTabs.BarFooter = footer

	s.Root = container.NewMax(s.ChannelTabs)
	return s
}

func profileInitials(name string) string {
	parts := strings.Fields(strings.TrimSpace(name))
	if len(parts) >= 2 {
		r1 := []rune(parts[0])
		r2 := []rune(parts[1])
		if len(r1) > 0 && len(r2) > 0 {
			return strings.ToUpper(string([]rune{r1[0], r2[0]}))
		}
	}
	runes := []rune(strings.TrimSpace(name))
	if len(runes) >= 2 {
		return strings.ToUpper(string(runes[:2]))
	}
	if len(runes) == 1 {
		return strings.ToUpper(string(runes))
	}
	return "ME"
}

// SetSharedContent attaches the main workspace pane (ChatFeed / MediaStage) as the
// shared content of every selectable channel tab so the sidebar and chat pane render
// as one unified evaui.Tabs container with seamless active-tab cutouts.
func (s *SidebarView) SetSharedContent(content fyne.CanvasObject) {
	s.sharedContent = content
	if content == nil {
		s.ChannelTabs.BarPadding = evaui.TabPadding{Top: 10, Left: 10, Right: 10, Bottom: 10}
	} else {
		// Leave Right = 0 so the active tab connects directly into the vertical seam.
		s.ChannelTabs.BarPadding = evaui.TabPadding{Top: 14, Left: 14, Bottom: 14}
	}
	s.rebuildChannelTabs()
}

func (s *SidebarView) isMainRoomCall() bool {
	if !s.callJoined || !s.inGroupRoom {
		return false
	}
	for _, dm := range s.dms {
		if s.callScopeID != "" && (s.callScopeID == dm.ID || s.callScopeID == dm.PeerAddr) {
			return false
		}
	}
	return true
}

func (s *SidebarView) rebuildChannelTabs() {
	if s.ChannelTabs == nil {
		return
	}

	items := make([]*evaui.TabItem, 0, len(s.dms)+len(s.recentRooms)+3)
	idMap := make(map[*evaui.TabItem]string, len(s.dms)+1)
	recentMap := make(map[*evaui.TabItem]store.RecentRoom, len(s.recentRooms))
	activeIdx := -1

	// --- 01 // Group Chats Section ---
	items = append(items, evaui.NewTabHeading("01 // GROUP CHATS"))
	if s.inGroupRoom {
		mainName := strings.TrimSpace(s.mainName)
		if mainName == "" {
			mainName = "Group Room"
		}
		mainTab := evaui.NewTabItem("# "+mainName, s.sharedContent)
		mainTab.Highlight = s.mainUnread > 0

		var trailingObjs []fyne.CanvasObject
		if s.mainUnread > 0 {
			unreadBadge := evaui.NewBadge(fmt.Sprintf("%d", s.mainUnread), evaui.BadgeAmber)
			unreadBadge.CutCorners = evaui.CornerNone
			unreadBadge.OnTapped = func() { s.ChannelTabs.Select(mainTab) }
			trailingObjs = append(trailingObjs, unreadBadge)
		}
		if s.isMainRoomCall() {
			callBadge := evaui.NewBadge("● CALL", evaui.BadgeMint)
			callBadge.CutCorners = evaui.CornerBottomRight
			callBadge.OnTapped = func() { s.ChannelTabs.Select(mainTab) }
			trailingObjs = append(trailingObjs, callBadge)
		}
		if len(trailingObjs) == 1 {
			mainTab.Trailing = trailingObjs[0]
		} else if len(trailingObjs) > 1 {
			mainTab.Trailing = container.NewHBox(trailingObjs...)
		}

		if s.activeSessionID == "main" {
			activeIdx = len(items)
		}
		items = append(items, mainTab)
		idMap[mainTab] = "main"
	}

	// Recent group rooms shown as switchable tabs under Group Chats.
	for _, r := range s.recentRooms {
		if s.inGroupRoom && s.activeRoomID != "" && r.RoomID == s.activeRoomID {
			continue
		}
		rCopy := r
		name := strings.TrimSpace(rCopy.Name)
		if name == "" {
			name = "Burner Room"
		}
		tab := evaui.NewTabItem("# "+name, s.sharedContent)
		items = append(items, tab)
		recentMap[tab] = rCopy
	}

	if !s.inGroupRoom {
		createTab := evaui.NewTabItem("+ CREATE / JOIN ROOM", s.sharedContent)
		if s.activeSessionID == "main" {
			activeIdx = len(items)
		}
		items = append(items, createTab)
		idMap[createTab] = "__create_or_join__"
	}

	// --- 02 // Direct 1:1 Section ---
	if len(s.dms) > 0 {
		items = append(items, evaui.NewTabHeading("02 // DIRECT 1:1", evaui.RoleSecondary))

		for _, dm := range s.dms {
			dmCopy := dm
			dmTab := evaui.NewTabItem("@ "+dmCopy.Name, s.sharedContent)
			dmTab.Highlight = dmCopy.UnreadCount > 0

			var trailingObjs []fyne.CanvasObject
			if dmCopy.UnreadCount > 0 {
				unreadBadge := evaui.NewBadge(fmt.Sprintf("%d", dmCopy.UnreadCount), evaui.BadgeAmber)
				unreadBadge.CutCorners = evaui.CornerNone
				unreadBadge.OnTapped = func() { s.ChannelTabs.Select(dmTab) }
				trailingObjs = append(trailingObjs, unreadBadge)
			}
			if s.callJoined && s.callScopeID != "" && (s.callScopeID == dmCopy.ID || s.callScopeID == dmCopy.PeerAddr) {
				callBadge := evaui.NewBadge("CALL", evaui.BadgeMint)
				callBadge.CutCorners = evaui.CornerBottomRight
				callBadge.OnTapped = func() { s.ChannelTabs.Select(dmTab) }
				trailingObjs = append(trailingObjs, callBadge)
			}
			peerAddr := dmCopy.PeerAddr
			closeBtn := evaui.NewButton("×", evaui.RoleAlert, func() {
				if s.cb.OnCloseDM != nil {
					s.cb.OnCloseDM(peerAddr)
				}
			})
			closeBtn.Compact = true
			trailingObjs = append(trailingObjs, closeBtn)

			if len(trailingObjs) == 1 {
				dmTab.Trailing = trailingObjs[0]
			} else {
				dmTab.Trailing = container.NewHBox(trailingObjs...)
			}

			if s.activeSessionID == dmCopy.ID {
				activeIdx = len(items)
			}
			items = append(items, dmTab)
			idMap[dmTab] = dmCopy.ID
		}
	}

	s.syncingTabs = true
	s.tabSessionIDs = idMap
	s.tabRecentRooms = recentMap
	s.ChannelTabs.Items = items
	if activeIdx >= 0 {
		s.ChannelTabs.SelectIndex(activeIdx)
	}
	s.ChannelTabs.Refresh()
	s.syncingTabs = false
}

// RefreshRecentRooms updates the list of recent group rooms displayed under Group Chats.
func (s *SidebarView) RefreshRecentRooms(rooms []store.RecentRoom, activeRoomID string) {
	s.recentRooms = append([]store.RecentRoom(nil), rooms...)
	s.activeRoomID = activeRoomID
	s.rebuildChannelTabs()
}

// SetInGroupRoom toggles whether the main channel tab represents an active group room
// or a quick-action Create/Join Room trigger for claimed accounts launched with no active room.
func (s *SidebarView) SetInGroupRoom(inGroup bool) {
	s.inGroupRoom = inGroup
	s.rebuildChannelTabs()
}

// SetActiveSession updates which channel tab is selected in the sidebar.
func (s *SidebarView) SetActiveSession(sessionID string) {
	if sessionID == "" {
		sessionID = "main"
	}
	s.activeSessionID = sessionID
	s.rebuildChannelTabs()
}

// RefreshSessions updates the group room unread badge and 1:1 DM tabs from the sessions snapshot.
func (s *SidebarView) RefreshSessions(sessions []store.ChatSession) {
	dms := make([]store.ChatSession, 0, len(sessions))
	mainName := "Group Room"
	mainUnread := 0
	for _, sess := range sessions {
		if sess.IsDM {
			dms = append(dms, sess)
		} else if sess.ID == "main" {
			if sess.Name != "" {
				mainName = sess.Name
			}
			mainUnread = sess.UnreadCount
		}
	}
	s.mainName = mainName
	s.mainUnread = mainUnread
	s.dms = dms
	s.rebuildChannelTabs()
}

// RefreshPeers is kept for compatibility while Online Peers moves to its own panel.
func (s *SidebarView) RefreshPeers(_ []store.PeerInfo) {}

// SetCallActive updates the Active Call strip visibility.
func (s *SidebarView) SetCallActive(joined bool) {
	s.SetCallStatus(joined, s.callScopeID, s.callScopeTitle)
}

// SetCallStatus synchronizes per-channel ● CALL badges in the sidebar tabs.
func (s *SidebarView) SetCallStatus(joined bool, scopeID, scopeTitle string) {
	s.callJoined = joined
	s.callScopeID = scopeID
	s.callScopeTitle = scopeTitle
	s.rebuildChannelTabs()
}
