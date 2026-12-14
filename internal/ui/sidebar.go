package ui

import (
	"fmt"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"
	"github.com/datf/p2p-chat-native-client/internal/session"
	"github.com/datf/p2p-chat-native-client/internal/store"
)

// SidebarCallbacks groups actions triggered from the room sidebar.
type SidebarCallbacks struct {
	OnSelectSession func(sessionID string)
	OnCloseDM       func(peerAddr string)
	OnToggleCall    func()
	OnStartDM       func(peerAddr string)
	OnPeerDetails   func(peer store.PeerInfo)
	GetPeerGain     func(peerAddr string) float64
	OnSetPeerGain   func(peerAddr string, gain float64)
	OnToggleMute    func(peerAddr string) float64
	OnResetGain     func(peerAddr string)
	OnEvictPeer     func(peer store.PeerInfo)
}

// SidebarView renders the group room channel, call toggle, 1:1 DM list, and peer roster
// with discreet ⋮ context menus for member management.
type SidebarView struct {
	Root         fyne.CanvasObject
	MainRoomBtn  *widget.Button
	GroupCallBtn *widget.Button
	DMList       *widget.List
	PeerList     *widget.List

	win   fyne.Window
	dms   []store.ChatSession
	peers []store.PeerInfo
	cb    SidebarCallbacks
}

// NewSidebarView constructs the sidebar bound to state and callbacks.
func NewSidebarView(win fyne.Window, state *store.AppState, cb SidebarCallbacks) *SidebarView {
	s := &SidebarView{win: win, cb: cb}

	s.MainRoomBtn = widget.NewButtonWithIcon("# Group Room", theme.HomeIcon(), func() {
		if cb.OnSelectSession != nil {
			cb.OnSelectSession("main")
		}
	})
	s.MainRoomBtn.Alignment = widget.ButtonAlignLeading

	s.GroupCallBtn = widget.NewButtonWithIcon("Join Group Call", theme.MediaVideoIcon(), func() {
		if cb.OnToggleCall != nil {
			cb.OnToggleCall()
		}
	})
	s.GroupCallBtn.Alignment = widget.ButtonAlignLeading

	s.DMList = widget.NewList(
		func() int { return len(s.dms) },
		func() fyne.CanvasObject {
			closeBtn := widget.NewButtonWithIcon("", theme.CancelIcon(), nil)
			closeBtn.Importance = widget.LowImportance
			return container.NewBorder(nil, nil, widget.NewIcon(theme.MailComposeIcon()), closeBtn, widget.NewLabel("DM"))
		},
		func(id widget.ListItemID, obj fyne.CanvasObject) {
			if id < 0 || id >= len(s.dms) {
				return
			}
			dm := s.dms[id]
			c := obj.(*fyne.Container)
			lbl := c.Objects[0].(*widget.Label)
			closeBtn := c.Objects[2].(*widget.Button)
			name := dm.Name
			if dm.UnreadCount > 0 {
				name = fmt.Sprintf("%s (%d)", name, dm.UnreadCount)
			}
			lbl.SetText(name)
			peerAddr := dm.PeerAddr
			closeBtn.OnTapped = func() {
				if s.cb.OnCloseDM != nil {
					s.cb.OnCloseDM(peerAddr)
				}
			}
		},
	)
	s.DMList.OnSelected = func(id widget.ListItemID) {
		s.DMList.UnselectAll()
		if id >= 0 && id < len(s.dms) && s.cb.OnSelectSession != nil {
			s.cb.OnSelectSession(s.dms[id].ID)
		}
	}

	s.PeerList = widget.NewList(
		func() int { return len(s.peers) },
		func() fyne.CanvasObject {
			avatar := NewAvatarBadge("", 24)
			lbl := widget.NewLabel("peer")
			menuBtn := widget.NewButtonWithIcon("", theme.MoreVerticalIcon(), nil)
			menuBtn.Importance = widget.LowImportance
			return container.NewBorder(nil, nil, avatar, menuBtn, lbl)
		},
		func(id widget.ListItemID, obj fyne.CanvasObject) {
			if id < 0 || id >= len(s.peers) {
				return
			}
			p := s.peers[id]
			c := obj.(*fyne.Container)
			lbl := c.Objects[0].(*widget.Label)
			avatar := c.Objects[1].(*AvatarBadge)
			menuBtn := c.Objects[2].(*widget.Button)

			avatar.SetPeer(p.Address, p.IsSpeaking)
			name := p.ShortAddr
			if p.DisplayName != "" {
				name = p.DisplayName
			}
			if p.IsClaimed {
				if p.DeviceCount > 1 {
					name = fmt.Sprintf("%s ✓ (%d)", name, p.DeviceCount)
				} else {
					name = name + " ✓"
				}
			}
			lbl.SetText(name)
			peerCopy := p
			menuBtn.OnTapped = func() {
				s.showPeerContextMenu(menuBtn, peerCopy)
			}
		},
	)

	top := container.NewVBox(
		widget.NewLabelWithStyle("CHANNELS", fyne.TextAlignLeading, fyne.TextStyle{Bold: true}),
		s.MainRoomBtn,
		s.GroupCallBtn,
		widget.NewSeparator(),
	)

	dmSection := container.NewBorder(
		widget.NewLabelWithStyle("1:1 DIRECT MESSAGES", fyne.TextAlignLeading, fyne.TextStyle{Bold: true}),
		nil, nil, nil,
		s.DMList,
	)
	peerSection := container.NewBorder(
		widget.NewLabelWithStyle("ROOM PEERS", fyne.TextAlignLeading, fyne.TextStyle{Bold: true}),
		nil, nil, nil,
		s.PeerList,
	)

	split := container.NewVSplit(dmSection, peerSection)
	split.Offset = 0.4

	statusLbl := widget.NewLabelWithData(state.StatusText)
	statusLbl.Truncation = fyne.TextTruncateEllipsis

	s.Root = container.NewBorder(top, container.NewVBox(widget.NewSeparator(), statusLbl), nil, nil, split)
	return s
}

func (s *SidebarView) showPeerContextMenu(anchor fyne.CanvasObject, peer store.PeerInfo) {
	if s.win == nil {
		return
	}
	subtitle := "Relayed Peer"
	if peer.IsDirect {
		subtitle = "Direct P2P"
	}
	peerCopy := peer
	pos := fyne.CurrentApp().Driver().AbsolutePositionForObject(anchor)
	pos.Y += anchor.Size().Height
	ShowPeerContextPopUp(s.win, pos, PeerContextMenuTarget{
		PeerAddr:  peer.Address,
		ShortAddr: peer.ShortAddr,
		Subtitle:  subtitle,
		PeerInfo:  &peerCopy,
	}, PeerContextMenuCallbacks{
		GetPeerGain:   s.cb.GetPeerGain,
		OnSetPeerGain: s.cb.OnSetPeerGain,
		OnToggleMute:  s.cb.OnToggleMute,
		OnResetGain:   s.cb.OnResetGain,
		OnStartDM:     s.cb.OnStartDM,
		OnPeerDetails: s.cb.OnPeerDetails,
		OnEvictPeer:   s.cb.OnEvictPeer,
	})
}

// RefreshSessions updates the group room unread badge and 1:1 DM list from the sessions snapshot.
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
	if mainUnread > 0 {
		s.MainRoomBtn.SetText(fmt.Sprintf("# %s (%d)", mainName, mainUnread))
	} else {
		s.MainRoomBtn.SetText("# " + mainName)
	}
	s.dms = dms
	s.DMList.Refresh()
}

// RefreshPeers updates the room peer roster, deduplicating multi-device claimed accounts.
func (s *SidebarView) RefreshPeers(peers []store.PeerInfo) {
	s.peers = session.DeduplicatePeersByMaster(peers)
	s.PeerList.Refresh()
}

// SetCallActive updates the Group Call button label.
func (s *SidebarView) SetCallActive(joined bool) {
	if joined {
		s.GroupCallBtn.SetText("Leave Active Call")
		s.GroupCallBtn.Importance = widget.DangerImportance
	} else {
		s.GroupCallBtn.SetText("Join Group Call")
		s.GroupCallBtn.Importance = widget.MediumImportance
	}
}
