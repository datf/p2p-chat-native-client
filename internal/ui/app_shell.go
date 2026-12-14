package ui

import (
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"io"
	"mime"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/data/binding"
	"fyne.io/fyne/v2/dialog"
	"fyne.io/fyne/v2/storage"
	"fyne.io/fyne/v2/theme"
	cot "github.com/datf/cotilla-protocol/pkg/cotilla"
	"github.com/datf/p2p-chat-native-client/internal/media"
	"github.com/datf/p2p-chat-native-client/internal/platform"
	"github.com/datf/p2p-chat-native-client/internal/session"
	"github.com/datf/p2p-chat-native-client/internal/store"
)

const (
	prefSeedKey          = "cotilla.identity.seed"
	prefSignalingKey     = "cotilla.signaling.url"
	prefDarkThemeKey     = "cotilla.theme.dark"
	prefRecentKey        = "cotilla.recent.rooms"
	prefAudioInputKey    = "cotilla.audio.input"
	prefAudioOutputKey   = "cotilla.audio.output"
	prefVideoInputKey    = "cotilla.video.input"
	prefSTUNURLsKey      = "cotilla.ice.stun_urls"
	prefNotificationsKey = "cotilla.notifications.enabled"
	prefTrayEnabledKey   = "cotilla.tray.enabled"
	prefCamResKey        = "cotilla.video.cam_res"
	prefCamFPSKey        = "cotilla.video.cam_fps"
	prefScreenMaxResKey  = "cotilla.video.screen_max_res"
	prefScreenMaxFPSKey  = "cotilla.video.screen_max_fps"
)

// AppShellOptions configures optional runtime UI modes.
type AppShellOptions struct {
	ForceMobile bool
	EnableTray  bool
	Tray        TrayController
	OnQuit      func()
}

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
	isMobile             bool
	enableTray           bool
	trayActive           bool
	tray                 TrayController
	onQuit               func()
	quitOnce             sync.Once
	mobileCallFocused    bool
	darkMode             bool
	notificationsEnabled bool
	stunURLs             []string
	lastToastID          int64
	lastNotifiedMsgID    string
	suppressModalDialogs bool
	windowFocused        atomic.Bool
	screenToggling       atomic.Bool
	notifyFn             func(title, body string)
}

// SetWindowFocused records whether the application window is currently in the foreground.
func (s *AppShell) SetWindowFocused(focused bool) {
	s.windowFocused.Store(focused)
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
	return NewAppShellWithOptions(app, win, state, mgr, med, AppShellOptions{})
}

// NewAppShellWithOptions initializes the UI shell with explicit layout/runtime options.
func NewAppShellWithOptions(app fyne.App, win fyne.Window, state *store.AppState, mgr *session.Manager, med *media.Manager, opts AppShellOptions) *AppShell {
	mobile := opts.ForceMobile || fyne.CurrentDevice().IsMobile()
	trayCtrl := opts.Tray
	if trayCtrl == nil {
		trayCtrl = newDefaultTrayController(app)
	}
	sh := &AppShell{
		App:                  app,
		Win:                  win,
		State:                state,
		Manager:              mgr,
		Media:                med,
		isMobile:             mobile,
		enableTray:           opts.EnableTray,
		tray:                 trayCtrl,
		onQuit:               opts.OnQuit,
		darkMode:             true,
		notificationsEnabled: true,
	}
	sh.windowFocused.Store(true)
	if app != nil && app.Lifecycle() != nil {
		app.Lifecycle().SetOnEnteredForeground(func() {
			sh.windowFocused.Store(true)
		})
		app.Lifecycle().SetOnExitedForeground(func() {
			sh.windowFocused.Store(false)
		})
	}
	sh.loadPreferences()
	sh.initAccountStartup()
	sh.applyTheme()
	sh.buildViews()
	sh.bindState()
	win.SetOnDropped(sh.handleDroppedFiles)
	win.SetOnClosed(func() {
		sh.quitApp()
	})
	sh.applyTrayBehavior()
	sh.setupBackNavigation()
	win.SetContent(sh.rootStack)
	return sh
}

func (s *AppShell) initAccountStartup() {
	acctMgr := s.Manager.AccountManager()
	if acctMgr == nil {
		return
	}
	acctMgr.SetOnPairingRequest(func(info session.PendingPairingInfo) {
		fyne.Do(func() {
			if s.suppressModalDialogs {
				return
			}
			ShowApprovePairingDialog(s.Win, info.DeviceLabel, info.SASCode, func() {
				if err := acctMgr.ApprovePairing(info.Token); err != nil {
					dialog.ShowError(err, s.Win)
				}
				acctMgr.ClearPendingPairing()
			}, func() {
				_ = acctMgr.RejectPairing(info.Token)
				acctMgr.ClearPendingPairing()
			})
		})
	})
	locked, err := acctMgr.LoadStartupIdentity()
	if err == nil && locked && !s.suppressModalDialogs {
		fyne.Do(func() {
			ShowVaultUnlockDialog(s.Win, func(passphrase string) error {
				if err := acctMgr.UnlockVault(passphrase); err != nil {
					return err
				}
				s.State.PushToast("Account vault unlocked", false)
				return nil
			}, func() {
				_ = acctMgr.SwitchAccount("")
			})
		})
	}
}

func (s *AppShell) loadPreferences() {
	prefs := s.App.Preferences()
	s.darkMode = prefs.BoolWithFallback(prefDarkThemeKey, true)
	s.notificationsEnabled = prefs.BoolWithFallback(prefNotificationsKey, true)
	if !s.enableTray {
		s.enableTray = prefs.BoolWithFallback(prefTrayEnabledKey, false)
	}

	if savedSig := prefs.StringWithFallback(prefSignalingKey, ""); savedSig != "" && s.Manager.SignalingURL() == session.DefaultSignalingURL {
		s.Manager.SetSignalingURL(savedSig)
	}
	if savedSTUN := prefs.StringWithFallback(prefSTUNURLsKey, ""); savedSTUN != "" {
		if parsed, err := ParseAndValidateSTUNURLs(savedSTUN); err == nil && len(parsed) > 0 {
			s.stunURLs = parsed
			s.Manager.SetSTUNURLs(parsed)
		}
	} else {
		s.stunURLs = append([]string(nil), session.DefaultSTUNURLs...)
	}
	if s.Media != nil {
		if inID := prefs.StringWithFallback(prefAudioInputKey, "default"); inID != "" {
			_ = s.Media.SetAudioInputDevice(inID)
		}
		if outID := prefs.StringWithFallback(prefAudioOutputKey, "default"); outID != "" {
			_ = s.Media.SetAudioOutputDevice(outID)
		}
		if camID := prefs.StringWithFallback(prefVideoInputKey, "default"); camID != "" {
			_ = s.Media.SetVideoInputDevice(camID)
		}
		vcfg := media.DefaultVideoCaptureConfig()
		if camResID := prefs.StringWithFallback(prefCamResKey, ""); camResID != "" {
			if p, ok := media.FindPresetByID(media.WebcamResolutionPresets, camResID); ok {
				vcfg.CamWidth, vcfg.CamHeight = p.Width, p.Height
			}
		}
		if camFPS := prefs.IntWithFallback(prefCamFPSKey, 0); camFPS > 0 {
			vcfg.CamFPS = camFPS
		}
		if scrResID := prefs.StringWithFallback(prefScreenMaxResKey, ""); scrResID != "" {
			if p, ok := media.FindPresetByID(media.ScreenResolutionPresets, scrResID); ok {
				vcfg.ScreenMaxWidth, vcfg.ScreenMaxHeight = p.Width, p.Height
			}
		}
		if scrFPS := prefs.IntWithFallback(prefScreenMaxFPSKey, 0); scrFPS > 0 {
			vcfg.ScreenMaxFPS = scrFPS
		}
		_ = s.Media.SetVideoCaptureConfig(vcfg)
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

func (s *AppShell) quitApp() {
	s.quitOnce.Do(func() {
		if s.trayActive && s.tray != nil {
			s.tray.Remove()
			s.trayActive = false
		}
		if s.Manager != nil {
			s.Manager.Close()
		}
		if s.onQuit != nil {
			s.onQuit()
			return
		}
		if s.App != nil {
			s.App.Quit()
		}
	})
}

func (s *AppShell) applyTrayBehavior() {
	if s.isMobile || s.Win == nil {
		return
	}
	if !s.enableTray {
		s.Win.SetCloseIntercept(nil)
		if s.trayActive && s.tray != nil {
			s.tray.Remove()
			s.trayActive = false
		}
		return
	}
	if s.tray == nil {
		return
	}
	menu := fyne.NewMenu("Cotilla",
		fyne.NewMenuItem("Show Cotilla", func() {
			s.windowFocused.Store(true)
			s.Win.Show()
			s.Win.RequestFocus()
		}),
		fyne.NewMenuItem("Toggle Mic", func() {
			_ = s.Manager.ToggleMic()
		}),
		fyne.NewMenuItemSeparator(),
		fyne.NewMenuItem("Quit", func() {
			s.quitApp()
		}),
	)
	s.tray.Show(menu)
	s.trayActive = true
	s.Win.SetCloseIntercept(func() {
		s.windowFocused.Store(false)
		s.Win.Hide()
	})
}

func (s *AppShell) setupBackNavigation() {
	if s.Win == nil || s.Win.Canvas() == nil {
		return
	}
	s.Win.Canvas().SetOnTypedKey(func(ev *fyne.KeyEvent) {
		if ev == nil || ev.Name != fyne.KeyEscape {
			return
		}
		if s.isMobile && s.mobileCallFocused {
			s.mobileCallFocused = false
			s.refreshMainAreaLayout()
			return
		}
		if active, _ := s.State.ActiveSessionID.Get(); active != "" && active != "main" {
			s.State.SelectSession("main")
		}
	})
}

func (s *AppShell) notify(title, body string) {
	if !s.notificationsEnabled || s.suppressModalDialogs || s.windowFocused.Load() {
		return
	}
	if s.notifyFn != nil {
		s.notifyFn(title, body)
		return
	}
	if s.App == nil {
		return
	}
	s.App.SendNotification(fyne.NewNotification(title, body))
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
		func() {
			ShowSeedImportFilePicker(s.Win, s.isMobile, func(seedHex string) {
				if err := s.Manager.SetIdentityFromSeedHex(seedHex); err != nil {
					dialog.ShowError(err, s.Win)
					return
				}
				s.App.Preferences().SetString(prefSeedKey, seedHex)
				s.State.PushToast("Imported identity seed", false)
			})
		},
		s.openSettings,
	)
	s.Welcome.SetOnCreateWithProps(func(name, desc string) {
		if err := s.Manager.CreateRoomWithProps(name, desc); err != nil {
			dialog.ShowError(err, s.Win)
		}
	})
	s.Welcome.SetOnJoinRecentRoom(func(r store.RecentRoom) {
		if err := s.Manager.JoinRecentRoom(r); err != nil {
			dialog.ShowError(err, s.Win)
		}
	})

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
			if peer.IsClaimed && peer.Fingerprint != "" {
				ShowPeerFingerprintDialog(s.Win, peer)
				return
			}
			ShowPeerDetailsDialog(s.Win, peer)
		},
		GetPeerGain: func(peerAddr string) float64 {
			return s.Media.GetPeerGain(peerAddr)
		},
		OnSetPeerGain: func(peerAddr string, gain float64) {
			s.Media.SetPeerGain(peerAddr, gain)
			if s.MediaStage != nil {
				s.MediaStage.RefreshPeerGain(peerAddr, s.Media.GetPeerGain(peerAddr))
			}
		},
		OnToggleMute: func(peerAddr string) float64 {
			next := s.Media.TogglePeerMute(peerAddr)
			if s.MediaStage != nil {
				s.MediaStage.RefreshPeerGain(peerAddr, next)
			}
			peerLabel := s.State.ResolveDisplayName(peerAddr, "")
			if next == 0 {
				s.State.PushToast("Muted "+peerLabel, false)
			} else {
				s.State.PushToast("Unmuted "+peerLabel, false)
			}
			return next
		},
		OnResetGain: func(peerAddr string) {
			s.Media.ResetPeerGain(peerAddr)
			if s.MediaStage != nil {
				s.MediaStage.RefreshPeerGain(peerAddr, 1.0)
			}
		},
		OnEvictPeer: func(peer store.PeerInfo) {
			ShowEvictPeerDialog(s.Win, peer, func(reason string) {
				target := peer.Address
				if peer.MasterPub != "" {
					target = peer.MasterPub
				}
				if err := s.Manager.EvictPeer(target, reason); err != nil {
					dialog.ShowError(err, s.Win)
				}
			})
		},
	})

	s.ChatFeed = NewChatFeedView(s.Win, s.State, s.isMobile, ChatFeedCallbacks{
		OnSend: func(text string) {
			scope, _ := s.State.ActiveSessionID.Get()
			if err := s.Manager.SendMessage(scope, text); err != nil {
				dialog.ShowError(err, s.Win)
			}
		},
		OnEdit: func(msgID, newText string) {
			scope, _ := s.State.ActiveSessionID.Get()
			if err := s.Manager.EditMessage(scope, msgID, newText); err != nil {
				dialog.ShowError(err, s.Win)
			}
		},
		OnDelete: func(msgID string) {
			scope, _ := s.State.ActiveSessionID.Get()
			if err := s.Manager.DeleteMessage(scope, msgID); err != nil {
				dialog.ShowError(err, s.Win)
			}
		},
		OnCopied: func() {
			s.State.PushToast("Copied to clipboard", false)
		},
		OnAttach: s.pickAndShareAttachment,
		OnDownload: func(fileID string) {
			if err := s.Manager.DownloadAttachment(fileID); err != nil {
				dialog.ShowError(err, s.Win)
			}
		},
		OnCancelDownload: func(fileID string) {
			s.Manager.CancelAttachmentDownload(fileID)
		},
		OnOpenFile: s.openAttachmentFile,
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
		OnCall:     s.onHeaderCallTapped,
		OnSettings: s.openSettings,
		OnLeave: func() {
			ShowLeaveConfirmDialog(s.Win, func() { _ = s.Manager.LeaveRoom() })
		},
	})

	s.MediaStage = NewMediaStageView(s.Win, s.State, s.isMobile, MediaStageCallbacks{
		OnToggleMic: func() {
			mic, _ := s.State.MicEnabled.Get()
			if !mic && !platform.EnsureAudioPermission() {
				dialog.ShowInformation("Microphone Permission", "Please grant microphone permission in Android settings to enable audio.", s.Win)
				return
			}
			_ = s.Manager.ToggleMic()
		},
		OnToggleCam: func() {
			cam, _ := s.State.CamEnabled.Get()
			if !cam && !platform.EnsureCameraPermission() {
				dialog.ShowInformation("Camera Permission", "Please grant camera permission in Android settings to enable video.", s.Win)
				return
			}
			_ = s.Manager.ToggleCam()
		},
		OnToggleScreen: func() {
			if !s.screenToggling.CompareAndSwap(false, true) {
				return
			}
			go func() {
				defer s.screenToggling.Store(false)
				if err := s.Manager.ToggleScreen(); err != nil && !errors.Is(err, media.ErrScreenShareCancelled) {
					fyne.Do(func() {
						dialog.ShowError(err, s.Win)
					})
				}
			}()
		},
		OnToggleSpeaker: func() {
			s.Media.SetOutputMuted(!s.Media.IsOutputMuted())
			s.refreshCallControls()
		},
		OnAudioMenu: func(anchor fyne.CanvasObject) {
			ShowAudioDeviceMenu(s.Win, anchor, s.Media,
				func(id string) { s.App.Preferences().SetString(prefAudioInputKey, id) },
				func(id string) { s.App.Preferences().SetString(prefAudioOutputKey, id) },
			)
		},
		OnCameraMenu: func(anchor fyne.CanvasObject) {
			ShowCameraDeviceMenu(s.Win, anchor, s.Media,
				func(id string) { s.App.Preferences().SetString(prefVideoInputKey, id) },
			)
		},
		OnSwitchToChat: func() {
			s.mobileCallFocused = false
			s.refreshMainAreaLayout()
		},
		OnLeaveCall: func() { _ = s.Manager.LeaveCall() },
		GetPeerGain: func(peerAddr string) float64 {
			return s.Media.GetPeerGain(peerAddr)
		},
		OnSetPeerGain: func(peerAddr string, gain float64) {
			s.Media.SetPeerGain(peerAddr, gain)
		},
		OnToggleMute: func(peerAddr string) float64 {
			return s.Media.TogglePeerMute(peerAddr)
		},
		OnResetGain: func(peerAddr string) {
			s.Media.ResetPeerGain(peerAddr)
		},
		GetPeerInfo: func(peerAddr string) *store.PeerInfo {
			for _, p := range s.State.PeersSnapshot() {
				if p.Address == peerAddr || (p.TransportPub != "" && p.TransportPub == peerAddr) {
					cp := p
					return &cp
				}
			}
			return nil
		},
		OnStartDM: func(peer string) {
			if err := s.Manager.StartDM(peer); err != nil {
				dialog.ShowError(err, s.Win)
			}
		},
		OnPeerDetails: func(peer store.PeerInfo) {
			peer.InvitedBy = s.Manager.InvitedBy(peer.Address)
			if peer.IsClaimed && peer.Fingerprint != "" {
				ShowPeerFingerprintDialog(s.Win, peer)
				return
			}
			ShowPeerDetailsDialog(s.Win, peer)
		},
		OnEvictPeer: func(peer store.PeerInfo) {
			ShowEvictPeerDialog(s.Win, peer, func(reason string) {
				target := peer.Address
				if peer.MasterPub != "" {
					target = peer.MasterPub
				}
				if err := s.Manager.EvictPeer(target, reason); err != nil {
					dialog.ShowError(err, s.Win)
				}
			})
		},
	})

	s.mainArea = container.NewMax(s.ChatFeed.Root)
	if s.isMobile {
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
				s.mobileCallFocused = false
				if s.MediaStage != nil {
					s.MediaStage.ResetForLeave()
				}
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
			s.ChatFeed.SetAttachEnabled(active == "main" && !evicted)
		})
	})
	s.State.IsEvicted.AddListener(refreshLockout)
	s.State.ActiveSessionID.AddListener(refreshLockout)

	refreshCall := binding.NewDataListener(func() {
		fyne.Do(func() {
			joined, _ := s.State.CallJoined.Get()
			if !joined {
				s.mobileCallFocused = false
			}
			s.refreshCallControls()
			s.refreshMainAreaLayout()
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

	s.State.SubscribeVideoFrames(func(peerAddr string, frame image.Image) {
		if s.MediaStage != nil {
			s.MediaStage.UpdateTileFrame(peerAddr, frame)
		}
	})
}

func (s *AppShell) refreshCallControls() {
	joined, _ := s.State.CallJoined.Get()
	isDM, _ := s.State.CallIsDM.Get()
	ep, _ := s.State.CallEpoch.Get()
	mic, _ := s.State.MicEnabled.Get()
	cam, _ := s.State.CamEnabled.Get()
	scr, _ := s.State.ScreenEnabled.Get()
	s.Sidebar.SetCallActive(joined)
	s.ChatFeed.SetCallActive(joined)
	s.MediaStage.UpdateControls(isDM, ep, mic, cam, scr, s.Media.IsOutputMuted())
}

func (s *AppShell) refreshMainAreaLayout() {
	joined, _ := s.State.CallJoined.Get()
	if s.isMobile {
		if joined && s.mobileCallFocused {
			s.mainArea.Objects = []fyne.CanvasObject{s.MediaStage.Root}
		} else {
			s.mainArea.Objects = []fyne.CanvasObject{s.ChatFeed.Root}
		}
	} else {
		if joined {
			split := container.NewVSplit(s.MediaStage.Root, s.ChatFeed.Root)
			split.Offset = 0.45
			s.mainArea.Objects = []fyne.CanvasObject{split}
		} else {
			s.mainArea.Objects = []fyne.CanvasObject{s.ChatFeed.Root}
		}
	}
	s.mainArea.Refresh()
}

func (s *AppShell) handleTopic(topic store.ChangeTopic) {
	switch topic {
	case store.TopicSessions:
		s.Sidebar.RefreshSessions(s.State.SessionsSnapshot())
	case store.TopicMessages:
		scope, _ := s.State.ActiveSessionID.Get()
		msgs := s.State.MessagesSnapshot(scope)
		s.ChatFeed.RefreshMessages(scope, msgs)
		if last := s.State.LastIncomingMessage(); last != nil && last.ID != "" && last.ID != s.lastNotifiedMsgID {
			s.lastNotifiedMsgID = last.ID
			body := last.Text
			if last.Kind == store.MessageAttachment {
				body = "Shared file: " + last.FileName
			}
			s.notify("Message from "+s.State.ResolveDisplayName(last.Author, last.AuthorMasterPub), body)
		}
	case store.TopicPeers:
		s.Sidebar.RefreshPeers(s.State.PeersSnapshot())
	case store.TopicCallPeers:
		s.MediaStage.RefreshParticipants(s.State.CallParticipantsSnapshot())
	case store.TopicRecentRooms:
		s.Welcome.RefreshRecent(s.State.RecentRoomsSnapshot())
		s.saveRecentRooms()
	case store.TopicDMInvite:
		if inv := s.State.PendingDMInviteSnapshot(); inv != nil && inv.Invite != nil {
			senderMaster := ""
			if inv.Payload != nil {
				senderMaster = inv.Payload.SenderMasterPub
			}
			senderName := s.State.ResolveDisplayName(inv.From, senderMaster)
			s.notify("1:1 DM Invite", "Direct message invite from "+senderName)
			if s.suppressModalDialogs {
				return
			}
			invID := inv.Invite.InviteID
			invCopy := *inv
			if invCopy.Title == "" || invCopy.Title == "Direct Message" {
				invCopy.Title = senderName
			}
			ShowDMInviteDialog(s.Win, invCopy, func(accept bool) {
				_ = s.Manager.RespondDM(invID, accept)
			})
		}
	case store.TopicEviction:
		s.notify("Evicted", "You were removed from the group room.")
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

func (s *AppShell) onHeaderCallTapped() {
	joined, _ := s.State.CallJoined.Get()
	if joined && s.isMobile {
		s.mobileCallFocused = true
		s.refreshMainAreaLayout()
		return
	}
	s.toggleActiveScopeCall()
}

func (s *AppShell) toggleActiveScopeCall() {
	joined, _ := s.State.CallJoined.Get()
	if joined {
		_ = s.Manager.LeaveCall()
		return
	}
	if !platform.EnsureAudioPermission() {
		dialog.ShowInformation("Microphone Permission", "Please grant microphone permission in Android settings to join calls.", s.Win)
		return
	}
	scope, _ := s.State.ActiveSessionID.Get()
	isDM := scope != "" && scope != "main"
	if s.isMobile {
		s.mobileCallFocused = true
	}
	if err := s.Manager.JoinCall(scope, isDM, cot.CallOptions{Audio: true}); err != nil {
		s.mobileCallFocused = false
		dialog.ShowError(err, s.Win)
	}
}

func (s *AppShell) openSettings() {
	ShowSettingsDialog(s.Win, s.Manager, s.Media, SettingsOptions{
		DarkMode:             s.darkMode,
		NotificationsEnabled: s.notificationsEnabled,
		TrayEnabled:          s.enableTray,
		Mobile:               s.isMobile,
		STUNURLs:             s.stunURLs,
	}, SettingsCallbacks{
		OnSignalingChanged: func(url string) {
			s.App.Preferences().SetString(prefSignalingKey, url)
			if inRoom, _ := s.State.InRoom.Get(); inRoom && !s.suppressModalDialogs {
				dialog.ShowConfirm("Signaling Gateway Updated", "Reconnect the active room to the new signaling gateway now?", func(ok bool) {
					if ok {
						go func() {
							_ = s.Manager.Reconnect()
						}()
					}
				}, s.Win)
			}
		},
		OnSTUNChanged: func(urls []string) {
			s.stunURLs = append([]string(nil), urls...)
			s.App.Preferences().SetString(prefSTUNURLsKey, strings.Join(urls, ","))
		},
		OnThemeChanged: func(dark bool) {
			s.darkMode = dark
			s.App.Preferences().SetBool(prefDarkThemeKey, dark)
			s.applyTheme()
		},
		OnIdentityChanged: func(seedHex string) {
			s.App.Preferences().SetString(prefSeedKey, seedHex)
		},
		OnAudioInputChanged: func(id string) {
			s.App.Preferences().SetString(prefAudioInputKey, id)
		},
		OnAudioOutputChanged: func(id string) {
			s.App.Preferences().SetString(prefAudioOutputKey, id)
		},
		OnVideoInputChanged: func(id string) {
			s.App.Preferences().SetString(prefVideoInputKey, id)
		},
		OnVideoConfigChanged: func(cfg media.VideoCaptureConfig) {
			prefs := s.App.Preferences()
			if p, ok := media.FindPresetByDims(media.WebcamResolutionPresets, cfg.CamWidth, cfg.CamHeight); ok {
				prefs.SetString(prefCamResKey, p.ID)
			}
			prefs.SetInt(prefCamFPSKey, cfg.CamFPS)
			if p, ok := media.FindPresetByDims(media.ScreenResolutionPresets, cfg.ScreenMaxWidth, cfg.ScreenMaxHeight); ok {
				prefs.SetString(prefScreenMaxResKey, p.ID)
			}
			prefs.SetInt(prefScreenMaxFPSKey, cfg.ScreenMaxFPS)
		},
		OnNotificationsChanged: func(enabled bool) {
			s.notificationsEnabled = enabled
			s.App.Preferences().SetBool(prefNotificationsKey, enabled)
		},
		OnTrayChanged: func(enabled bool) {
			s.enableTray = enabled
			s.App.Preferences().SetBool(prefTrayEnabledKey, enabled)
			s.applyTrayBehavior()
		},
	})
}

const maxAttachmentShareBytes = 1 << 30 // 1 GiB

func (s *AppShell) shareAttachmentReader(name string, r fyne.URIReadCloser) {
	if r == nil {
		return
	}
	mt := mime.TypeByExtension(filepath.Ext(name))
	if mt == "" {
		mt = "application/octet-stream"
	}
	s.State.PushToast("Preparing "+name+"...", false)
	go func() {
		defer r.Close()
		limited := io.LimitReader(r, maxAttachmentShareBytes+1)
		data, readErr := io.ReadAll(limited)
		if readErr != nil {
			fyne.Do(func() { dialog.ShowError(readErr, s.Win) })
			return
		}
		if int64(len(data)) > maxAttachmentShareBytes {
			s.State.PushToast(fmt.Sprintf("%s exceeds the 1 GiB attachment limit.", name), true)
			return
		}
		if _, shareErr := s.Manager.ShareAttachment(name, mt, data); shareErr != nil {
			fyne.Do(func() { dialog.ShowError(shareErr, s.Win) })
			return
		}
		s.State.PushToast(fmt.Sprintf("Shared %s (%s)", name, formatByteSize(int64(len(data)))), false)
	}()
}

func (s *AppShell) handleDroppedFiles(_ fyne.Position, uris []fyne.URI) {
	if len(uris) == 0 {
		return
	}
	inRoom, _ := s.State.InRoom.Get()
	if !inRoom {
		return
	}
	active, _ := s.State.ActiveSessionID.Get()
	if active != "main" {
		s.State.PushToast("File attachments are only supported in the Group Room.", true)
		return
	}
	evicted, _ := s.State.IsEvicted.Get()
	if evicted {
		s.State.PushToast("You have been evicted from this burner room.", true)
		return
	}
	s.shareDroppedURIs(uris)
}

func (s *AppShell) shareDroppedURIs(uris []fyne.URI) {
	skippedDirs := 0
	sharedCount := 0
	for _, uri := range uris {
		if uri == nil {
			continue
		}
		if canList, err := storage.CanList(uri); err == nil && canList {
			skippedDirs++
			continue
		}
		r, err := storage.Reader(uri)
		if err != nil {
			s.State.PushToast(fmt.Sprintf("Could not read %s: %v", uri.Name(), err), true)
			continue
		}
		sharedCount++
		s.shareAttachmentReader(uri.Name(), r)
	}
	if skippedDirs > 0 {
		if sharedCount == 0 {
			s.State.PushToast("Folders cannot be shared directly. Drop individual files instead.", true)
		} else {
			s.State.PushToast(fmt.Sprintf("Skipped %d folder(s); sharing %d file(s).", skippedDirs, sharedCount), false)
		}
	}
}

func (s *AppShell) pickAndShareAttachment() {
	handleChosen := func(r fyne.URIReadCloser, err error) {
		if err != nil {
			dialog.ShowError(err, s.Win)
			return
		}
		if r == nil {
			return
		}
		s.shareAttachmentReader(r.URI().Name(), r)
	}

	if !s.isMobile {
		ShowDesktopModalFilePicker(s.Win, "Attach File", handleChosen)
		return
	}
	dialog.ShowFileOpen(handleChosen, s.Win)
}

func (s *AppShell) openAttachmentFile(item store.MessageItem) {
	p := item.LocalPath
	if p == "" {
		p, _ = s.Manager.GetAttachmentPath(item.FileID)
	}
	if p == "" {
		return
	}
	u := storage.NewFileURI(p)
	if urlObj, err := url.Parse(u.String()); err == nil {
		_ = s.App.OpenURL(urlObj)
	}
}

func (s *AppShell) saveAttachmentFile(item store.MessageItem) {
	localPath := item.LocalPath
	if localPath == "" {
		localPath, _ = s.Manager.GetAttachmentPath(item.FileID)
	}
	var fallbackData []byte
	if localPath == "" {
		data, ok := s.Manager.GetAttachmentData(item.FileID)
		if !ok {
			data = item.Data
		}
		if len(data) == 0 {
			return
		}
		fallbackData = data
	}

	d := dialog.NewFileSave(func(w fyne.URIWriteCloser, err error) {
		if err != nil {
			dialog.ShowError(err, s.Win)
			return
		}
		if w == nil {
			return
		}
		go func() {
			defer w.Close()
			if localPath != "" {
				src, openErr := os.Open(localPath)
				if openErr == nil {
					defer src.Close()
					if _, copyErr := io.Copy(w, src); copyErr != nil {
						fyne.Do(func() { dialog.ShowError(copyErr, s.Win) })
					}
					return
				}
			}
			if len(fallbackData) > 0 {
				if _, writeErr := w.Write(fallbackData); writeErr != nil {
					fyne.Do(func() { dialog.ShowError(writeErr, s.Win) })
				}
			}
		}()
	}, s.Win)
	d.SetFileName(item.FileName)
	d.Show()
}
