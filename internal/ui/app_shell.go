package ui

import (
	"encoding/json"
	"io"
	"mime"
	"path/filepath"
	"sync"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/data/binding"
	"fyne.io/fyne/v2/dialog"
	"fyne.io/fyne/v2/theme"
	cot "github.com/datf/cotilla-protocol/pkg/cotilla"
	"github.com/datf/p2p-chat-native-client/internal/media"
	"github.com/datf/p2p-chat-native-client/internal/session"
	"github.com/datf/p2p-chat-native-client/internal/store"
)

const (
	prefSeedKey      = "cotilla.identity.seed"
	prefSignalingKey = "cotilla.signaling.url"
	prefDarkThemeKey = "cotilla.theme.dark"
	prefRecentKey    = "cotilla.recent.rooms"
)

// AppShell is the top-level Fyne v2.8 UI controller wiring store.AppState and session.Manager
// to the Welcome screen, Workspace (Sidebar + ChatFeed + MediaStage), and dialogs.
type AppShell struct {
	App     fyne.App
	Win     fyne.Window
	State   *store.AppState
	Manager *session.Manager
	Media   *media.Manager

	Welcome    *WelcomeView
	Sidebar    *SidebarView
	ChatFeed   *ChatFeedView
	MediaStage *MediaStageView

	uiMu                 sync.Mutex
	rootStack            *fyne.Container
	workspaceBox         *fyne.Container
	mainArea             *fyne.Container
	darkMode             bool
	lastToastID          int64
	suppressModalDialogs bool
}

// UISnapshot captures observable Fyne widget state for headless E2E assertions.
type UISnapshot struct {
	WelcomeVisible     bool   `json:"welcome_visible"`
	WorkspaceVisible   bool   `json:"workspace_visible"`
	EvictBannerVisible bool   `json:"evict_banner_visible"`
	EpochBadge         string `json:"epoch_badge"`
	PeerBadge          string `json:"peer_badge"`
	ActiveSessionTitle string `json:"active_session_title"`
}

// SetSuppressModalDialogs disables blocking confirmation popups (used in headless HTTP-controlled mode).
func (s *AppShell) SetSuppressModalDialogs(suppress bool) {
	s.suppressModalDialogs = suppress
}

// UISnapshot returns a consistent snapshot of the live Fyne UI widgets.
func (s *AppShell) UISnapshot() UISnapshot {
	title, _ := s.State.ActiveSessionTitle.Get()
	snap := UISnapshot{ActiveSessionTitle: title}
	done := make(chan struct{})
	fyne.Do(func() {
		s.uiMu.Lock()
		defer s.uiMu.Unlock()
		if s.Welcome != nil && s.Welcome.Root != nil {
			snap.WelcomeVisible = s.Welcome.Root.Visible()
		}
		if s.workspaceBox != nil {
			snap.WorkspaceVisible = s.workspaceBox.Visible()
		}
		if s.ChatFeed != nil {
			if s.ChatFeed.EvictBanner != nil {
				snap.EvictBannerVisible = s.ChatFeed.EvictBanner.Visible()
			}
			if s.ChatFeed.EpochBadge != nil {
				snap.EpochBadge = s.ChatFeed.EpochBadge.Text
			}
			if s.ChatFeed.PeerBadge != nil {
				snap.PeerBadge = s.ChatFeed.PeerBadge.Text
			}
		}
		close(done)
	})
	<-done
	return snap
}

// NewAppShell initializes preferences, identity, views, and reactive state listeners.
func NewAppShell(app fyne.App, win fyne.Window, state *store.AppState, mgr *session.Manager, med *media.Manager) *AppShell {
	sh := &AppShell{
		App:      app,
		Win:      win,
		State:    state,
		Manager:  mgr,
		Media:    med,
		darkMode: true,
	}
	sh.loadPreferences()
	sh.applyTheme()
	sh.buildViews()
	sh.bindState()
	win.SetContent(sh.rootStack)
	return sh
}

func (s *AppShell) loadPreferences() {
	prefs := s.App.Preferences()
	s.darkMode = prefs.BoolWithFallback(prefDarkThemeKey, true)

	if savedSig := prefs.StringWithFallback(prefSignalingKey, ""); savedSig != "" && s.Manager.SignalingURL() == session.DefaultSignalingURL {
		s.Manager.SetSignalingURL(savedSig)
	}
	if seedHex := prefs.StringWithFallback(prefSeedKey, ""); seedHex != "" {
		if err := s.Manager.SetIdentityFromSeedHex(seedHex); err != nil {
			if fresh, err := s.Manager.GenerateIdentity(); err == nil {
				prefs.SetString(prefSeedKey, fresh)
			}
		}
	} else if s.Manager.Identity() == nil {
		if fresh, err := s.Manager.GenerateIdentity(); err == nil {
			prefs.SetString(prefSeedKey, fresh)
		}
	}

	if raw := prefs.StringWithFallback(prefRecentKey, ""); raw != "" {
		var rooms []store.RecentRoom
		if err := json.Unmarshal([]byte(raw), &rooms); err == nil {
			s.State.SetRecentRooms(rooms)
		}
	}
}

func (s *AppShell) saveRecentRooms() {
	if raw, err := json.Marshal(s.State.RecentRoomsSnapshot()); err == nil {
		s.App.Preferences().SetString(prefRecentKey, string(raw))
	}
}

func (s *AppShell) applyTheme() {
	if s.darkMode {
		s.App.Settings().SetTheme(NewCotillaTheme(theme.VariantDark))
	} else {
		s.App.Settings().SetTheme(NewCotillaTheme(theme.VariantLight))
	}
}

func (s *AppShell) buildViews() {
	s.Welcome = NewWelcomeView(
		s.State,
		func() {
			if err := s.Manager.CreateRoom(); err != nil {
				dialog.ShowError(err, s.Win)
			}
		},
		func(link string) {
			if err := s.Manager.JoinRoomFromLink(link); err != nil {
				dialog.ShowError(err, s.Win)
			}
		},
		s.openSettings,
	)

	s.Sidebar = NewSidebarView(s.Win, s.State, SidebarCallbacks{
		OnSelectSession: func(id string) { s.State.SelectSession(id) },
		OnCloseDM:       func(peer string) { s.Manager.CloseDM(peer) },
		OnToggleCall:    s.toggleActiveScopeCall,
		OnStartDM: func(peer string) {
			if err := s.Manager.StartDM(peer); err != nil {
				dialog.ShowError(err, s.Win)
			}
		},
		OnPeerDetails: func(peer store.PeerInfo) {
			peer.InvitedBy = s.Manager.InvitedBy(peer.Address)
			ShowPeerDetailsDialog(s.Win, peer)
		},
		OnEvictPeer: func(peer store.PeerInfo) {
			ShowEvictPeerDialog(s.Win, peer, func(reason string) {
				if err := s.Manager.EvictPeer(peer.Address, reason); err != nil {
					dialog.ShowError(err, s.Win)
				}
			})
		},
	})

	s.ChatFeed = NewChatFeedView(s.State, ChatFeedCallbacks{
		OnSend: func(text string) {
			scope, _ := s.State.ActiveSessionID.Get()
			if err := s.Manager.SendMessage(scope, text); err != nil {
				dialog.ShowError(err, s.Win)
			}
		},
		OnAttach: s.pickAndShareAttachment,
		OnDownload: func(fileID string) {
			if err := s.Manager.DownloadAttachment(fileID); err != nil {
				dialog.ShowError(err, s.Win)
			}
		},
		OnSaveFile: s.saveAttachmentFile,
		OnInvite: func() {
			link, err := s.Manager.GetInviteLink()
			if err != nil {
				dialog.ShowError(err, s.Win)
				return
			}
			ShowInviteDialog(s.Win, link)
		},
		OnRotateKey: func() {
			if err := s.Manager.RotateKey(); err != nil {
				dialog.ShowError(err, s.Win)
			}
		},
		OnCall:     s.toggleActiveScopeCall,
		OnSettings: s.openSettings,
		OnLeave: func() {
			ShowLeaveConfirmDialog(s.Win, func() { _ = s.Manager.LeaveRoom() })
		},
	})

	s.MediaStage = NewMediaStageView(s.State, MediaStageCallbacks{
		OnToggleMic:    func() { _ = s.Manager.ToggleMic() },
		OnToggleCam:    func() { _ = s.Manager.ToggleCam() },
		OnToggleScreen: func() { _ = s.Manager.ToggleScreen() },
		OnLeaveCall:    func() { _ = s.Manager.LeaveCall() },
	})

	s.mainArea = container.NewMax(s.ChatFeed.Root)
	if fyne.CurrentDevice().IsMobile() {
		tabs := container.NewAppTabs(
			container.NewTabItemWithIcon("Chat", theme.MailComposeIcon(), s.mainArea),
			container.NewTabItemWithIcon("Room", theme.AccountIcon(), s.Sidebar.Root),
		)
		s.workspaceBox = container.NewMax(tabs)
	} else {
		split := container.NewHSplit(s.Sidebar.Root, s.mainArea)
		split.Offset = 0.24
		s.workspaceBox = container.NewMax(split)
	}
	s.workspaceBox.Hide()

	s.rootStack = container.NewStack(s.Welcome.Root, s.workspaceBox)
}

func (s *AppShell) bindState() {
	s.State.InRoom.AddListener(binding.NewDataListener(func() {
		inRoom, _ := s.State.InRoom.Get()
		fyne.Do(func() {
			if inRoom {
				s.Welcome.Root.Hide()
				s.workspaceBox.Show()
			} else {
				s.workspaceBox.Hide()
				s.Welcome.Root.Show()
			}
		})
	}))

	refreshBadges := binding.NewDataListener(func() {
		ep, _ := s.State.ActiveEpoch.Get()
		pc, _ := s.State.PeerCount.Get()
		fyne.Do(func() { s.ChatFeed.UpdateBadges(ep, pc) })
	})
	s.State.ActiveEpoch.AddListener(refreshBadges)
	s.State.PeerCount.AddListener(refreshBadges)

	refreshLockout := binding.NewDataListener(func() {
		evicted, _ := s.State.IsEvicted.Get()
		active, _ := s.State.ActiveSessionID.Get()
		fyne.Do(func() {
			// Lock out ONLY the group room ("main"); isolated 1:1 DMs remain unlocked.
			s.ChatFeed.SetEvictedLockout(evicted && active == "main")
		})
	})
	s.State.IsEvicted.AddListener(refreshLockout)
	s.State.ActiveSessionID.AddListener(refreshLockout)

	refreshCall := binding.NewDataListener(func() {
		joined, _ := s.State.CallJoined.Get()
		isDM, _ := s.State.CallIsDM.Get()
		ep, _ := s.State.CallEpoch.Get()
		mic, _ := s.State.MicEnabled.Get()
		cam, _ := s.State.CamEnabled.Get()
		scr, _ := s.State.ScreenEnabled.Get()
		fyne.Do(func() {
			s.Sidebar.SetCallActive(joined)
			s.MediaStage.UpdateControls(isDM, ep, mic, cam, scr)
			if joined {
				split := container.NewVSplit(s.MediaStage.Root, s.ChatFeed.Root)
				split.Offset = 0.45
				s.mainArea.Objects = []fyne.CanvasObject{split}
			} else {
				s.mainArea.Objects = []fyne.CanvasObject{s.ChatFeed.Root}
			}
			s.mainArea.Refresh()
		})
	})
	s.State.CallJoined.AddListener(refreshCall)
	s.State.CallEpoch.AddListener(refreshCall)
	s.State.MicEnabled.AddListener(refreshCall)
	s.State.CamEnabled.AddListener(refreshCall)
	s.State.ScreenEnabled.AddListener(refreshCall)

	s.State.Subscribe(func(topic store.ChangeTopic) {
		fyne.Do(func() {
			s.uiMu.Lock()
			defer s.uiMu.Unlock()
			s.handleTopic(topic)
		})
	})
}

func (s *AppShell) handleTopic(topic store.ChangeTopic) {
	switch topic {
	case store.TopicSessions:
		s.Sidebar.RefreshSessions(s.State.SessionsSnapshot())
	case store.TopicMessages:
		scope, _ := s.State.ActiveSessionID.Get()
		s.ChatFeed.RefreshMessages(s.State.MessagesSnapshot(scope))
	case store.TopicPeers:
		s.Sidebar.RefreshPeers(s.State.PeersSnapshot())
	case store.TopicCallPeers:
		s.MediaStage.RefreshParticipants(s.State.CallParticipantsSnapshot())
	case store.TopicRecentRooms:
		s.Welcome.RefreshRecent(s.State.RecentRoomsSnapshot())
		s.saveRecentRooms()
	case store.TopicDMInvite:
		if s.suppressModalDialogs {
			return
		}
		if inv := s.State.PendingDMInviteSnapshot(); inv != nil && inv.Invite != nil {
			invID := inv.Invite.InviteID
			ShowDMInviteDialog(s.Win, *inv, func(accept bool) {
				_ = s.Manager.RespondDM(invID, accept)
			})
		}
	case store.TopicEviction:
		if s.suppressModalDialogs {
			return
		}
		ShowEvictionNoticeDialog(s.Win, func() { _ = s.Manager.LeaveRoom() })
	case store.TopicToast:
		if t := s.State.LastToast(); t != nil && t.ID > s.lastToastID {
			s.lastToastID = t.ID
			_ = s.State.StatusText.Set(t.Message)
		}
	}
}

func (s *AppShell) toggleActiveScopeCall() {
	joined, _ := s.State.CallJoined.Get()
	if joined {
		_ = s.Manager.LeaveCall()
		return
	}
	scope, _ := s.State.ActiveSessionID.Get()
	isDM := scope != "" && scope != "main"
	if err := s.Manager.JoinCall(scope, isDM, cot.CallOptions{Audio: true}); err != nil {
		dialog.ShowError(err, s.Win)
	}
}

func (s *AppShell) openSettings() {
	ShowSettingsDialog(s.Win, s.Manager, s.Media, s.darkMode, SettingsCallbacks{
		OnSignalingChanged: func(url string) {
			s.App.Preferences().SetString(prefSignalingKey, url)
		},
		OnThemeChanged: func(dark bool) {
			s.darkMode = dark
			s.App.Preferences().SetBool(prefDarkThemeKey, dark)
			s.applyTheme()
		},
		OnIdentityChanged: func(seedHex string) {
			s.App.Preferences().SetString(prefSeedKey, seedHex)
		},
	})
}

func (s *AppShell) pickAndShareAttachment() {
	dialog.ShowFileOpen(func(r fyne.URIReadCloser, err error) {
		if err != nil {
			dialog.ShowError(err, s.Win)
			return
		}
		if r == nil {
			return
		}
		defer r.Close()
		data, err := io.ReadAll(r)
		if err != nil {
			dialog.ShowError(err, s.Win)
			return
		}
		name := r.URI().Name()
		mt := mime.TypeByExtension(filepath.Ext(name))
		if mt == "" {
			mt = "application/octet-stream"
		}
		if _, err := s.Manager.ShareAttachment(name, mt, data); err != nil {
			dialog.ShowError(err, s.Win)
		}
	}, s.Win)
}

func (s *AppShell) saveAttachmentFile(item store.MessageItem) {
	data, ok := s.Manager.GetAttachmentData(item.FileID)
	if !ok {
		data = item.Data
	}
	if len(data) == 0 {
		return
	}
	d := dialog.NewFileSave(func(w fyne.URIWriteCloser, err error) {
		if err != nil {
			dialog.ShowError(err, s.Win)
			return
		}
		if w == nil {
			return
		}
		defer w.Close()
		if _, err := w.Write(data); err != nil {
			dialog.ShowError(err, s.Win)
		}
	}, s.Win)
	d.SetFileName(item.FileName)
	d.Show()
}
