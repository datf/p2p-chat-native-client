package ui

import (
	"testing"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/test"
	evaui "github.com/datf/fyne-evaui"
	"github.com/datf/p2p-chat-native-client/internal/debuglog"
	"github.com/datf/p2p-chat-native-client/internal/media"
	"github.com/datf/p2p-chat-native-client/internal/session"
	"github.com/datf/p2p-chat-native-client/internal/store"
)

func TestLandingJoinBtnDisabledWhenEmpty(t *testing.T) {
	app := test.NewApp()
	defer app.Quit()
	win := test.NewWindow(nil)
	defer win.Close()

	st := store.NewAppState()
	wv := NewWelcomeViewWithOptions(win, st, false, "ws://localhost:8080/ws", nil, nil, nil, nil)
	if !wv.JoinBtn.Disabled() {
		t.Fatal("expected JoinBtn to be disabled when JoinEntry is empty")
	}
	wv.JoinEntry.SetText("https://cotilla.app/#room=abc&key=def")
	if wv.JoinBtn.Disabled() {
		t.Fatal("expected JoinBtn to be enabled when JoinEntry has text")
	}
	wv.JoinEntry.SetText("   ")
	if !wv.JoinBtn.Disabled() {
		t.Fatal("expected JoinBtn to be disabled when JoinEntry is whitespace-only")
	}
}

func TestChatComposerSendRecordMorphAndDMFallback(t *testing.T) {
	app := test.NewApp()
	defer app.Quit()
	win := test.NewWindow(nil)
	defer win.Close()

	st := store.NewAppState()
	med := media.NewManager(true)

	recStarted := false
	recStopped := false
	cf := NewChatFeedView(win, st, false, ChatFeedCallbacks{
		OnStartVoiceRecord: func(onLevel func(float64)) error {
			recStarted = true
			return med.StartVoiceRecording(onLevel)
		},
		OnStopVoiceRecord: func() {
			recStopped = true
			_, _, _ = med.StopVoiceRecording()
		},
		OnCancelVoiceRecord: func() {
			med.CancelVoiceRecording()
		},
	})

	// Empty input in group room -> Solid Mint RECORD button.
	if cf.SendBtn.Label != "RECORD" || cf.SendBtn.Role != evaui.RoleSecondary || !cf.SendBtn.Solid || cf.SendBtn.Disabled() {
		t.Fatalf("expected enabled Solid Mint RECORD when empty in group room, got label=%q role=%v solid=%v disabled=%v",
			cf.SendBtn.Label, cf.SendBtn.Role, cf.SendBtn.Solid, cf.SendBtn.Disabled())
	}

	// Non-empty text -> Solid Amber SEND button.
	cf.Input.SetText("hello world")
	if cf.SendBtn.Label != "SEND" || cf.SendBtn.Role != evaui.RolePrimary || !cf.SendBtn.Solid || cf.SendBtn.Disabled() {
		t.Fatalf("expected enabled Solid Amber SEND when text present, got label=%q role=%v solid=%v disabled=%v",
			cf.SendBtn.Label, cf.SendBtn.Role, cf.SendBtn.Solid, cf.SendBtn.Disabled())
	}

	// Clear text -> back to RECORD; tap triggers voice recording bar.
	cf.Input.SetText("")
	test.Tap(cf.SendBtn)
	if !recStarted || !cf.recording.Load() || !cf.recordBar.Visible() {
		t.Fatalf("expected tapping RECORD to start voice recording bar (started=%v recording=%v visible=%v)",
			recStarted, cf.recording.Load(), cf.recordBar.Visible())
	}
	time.Sleep(40 * time.Millisecond)
	cf.finishVoiceRecording()
	if !recStopped || cf.recording.Load() || cf.recordBar.Visible() {
		t.Fatalf("expected finishVoiceRecording to stop recording cleanly (stopped=%v recording=%v)", recStopped, cf.recording.Load())
	}

	// 1:1 DM (attachAllowed = false) with empty input -> disabled Tinted Amber SEND fallback.
	cf.SetAttachEnabled(false)
	if cf.SendBtn.Label != "SEND" || cf.SendBtn.Role != evaui.RolePrimary || cf.SendBtn.Solid || !cf.SendBtn.Disabled() {
		t.Fatalf("expected disabled Tinted Amber SEND in 1:1 DM when empty, got label=%q role=%v solid=%v disabled=%v",
			cf.SendBtn.Label, cf.SendBtn.Role, cf.SendBtn.Solid, cf.SendBtn.Disabled())
	}
}

func TestCallStageCardTonesAndControlWeights(t *testing.T) {
	app := test.NewApp()
	defer app.Quit()
	win := test.NewWindow(nil)
	defer win.Close()

	// 1. CallTile evaui.Card tones & labels
	tile := NewCallTile(store.CallParticipant{PeerAddr: "p1", DisplayName: "Alice", HasAudio: true})
	if tile.CardTone() != evaui.CardToneDefault || tile.CardBottomLabel() != "SOUND ON" {
		t.Fatalf("default tile: tone=%v label=%q", tile.CardTone(), tile.CardBottomLabel())
	}

	tile.SetParticipant(store.CallParticipant{PeerAddr: "p1", DisplayName: "Alice", HasAudio: true, IsSpeaking: true})
	if tile.CardTone() != evaui.CardToneSpeaking || tile.CardBottomLabel() != "SPEAKING" {
		t.Fatalf("speaking tile: tone=%v label=%q", tile.CardTone(), tile.CardBottomLabel())
	}

	tile.SetParticipant(store.CallParticipant{PeerAddr: "p1", DisplayName: "Alice", HasAudio: false})
	if tile.CardTone() != evaui.CardToneMuted || tile.CardBottomLabel() != "MUTED" {
		t.Fatalf("muted tile: tone=%v label=%q", tile.CardTone(), tile.CardBottomLabel())
	}

	tile.SetParticipant(store.CallParticipant{PeerAddr: "p1", DisplayName: "Alice", HasAudio: true})
	tile.SetPinned(true)
	if tile.CardTone() != evaui.CardToneAmber || tile.CardBottomLabel() != "PINNED · SOUND ON" {
		t.Fatalf("pinned tile: tone=%v label=%q", tile.CardTone(), tile.CardBottomLabel())
	}

	// 2. Pass 1 confirmed call bar weights + SPLIT | FULL CALL toggle
	st := store.NewAppState()
	fullFocus := false
	stage := NewMediaStageView(win, st, false, MediaStageCallbacks{
		OnToggleFullFocus: func(full bool) { fullFocus = full },
	})

	// All off: MicBtn still Solid Mint; Deafen/Cam/Screen Tinted Mint.
	stage.UpdateControls(false, 1, false, false, false, false)
	if !stage.MicBtn.Solid || stage.MicBtn.Label != "TURN MIC ON" {
		t.Fatalf("expected MicBtn solid 'TURN MIC ON', got solid=%v label=%q", stage.MicBtn.Solid, stage.MicBtn.Label)
	}
	if stage.SpeakerBtn.Solid || stage.CamBtn.Solid || stage.ScreenBtn.Solid {
		t.Fatalf("expected Deafen/Cam/Screen tinted when inactive")
	}

	// All on: MicBtn stays Solid Mint ("MUTE MIC"); Deafen/Cam/Screen flip Solid Mint.
	stage.UpdateControls(false, 1, true, true, true, true)
	if !stage.MicBtn.Solid || stage.MicBtn.Label != "MUTE MIC" {
		t.Fatalf("expected MicBtn solid 'MUTE MIC', got solid=%v label=%q", stage.MicBtn.Solid, stage.MicBtn.Label)
	}
	if !stage.SpeakerBtn.Solid || stage.SpeakerBtn.Label != "UNDEAFEN" {
		t.Fatalf("expected SpeakerBtn solid 'UNDEAFEN', got solid=%v label=%q", stage.SpeakerBtn.Solid, stage.SpeakerBtn.Label)
	}
	if !stage.CamBtn.Solid || stage.CamBtn.Label != "TURN CAM OFF" {
		t.Fatalf("expected CamBtn solid 'TURN CAM OFF', got solid=%v label=%q", stage.CamBtn.Solid, stage.CamBtn.Label)
	}
	if !stage.ScreenBtn.Solid || stage.ScreenBtn.Label != "STOP SHARING" {
		t.Fatalf("expected ScreenBtn solid 'STOP SHARING', got solid=%v label=%q", stage.ScreenBtn.Solid, stage.ScreenBtn.Label)
	}

	stage.FocusSeg.SetSelected("FULL CALL")
	if !fullFocus {
		t.Fatal("expected FocusSeg 'FULL CALL' to fire OnToggleFullFocus(true)")
	}
}

func TestSettingsDirtyApplyAndCancelThemeRollback(t *testing.T) {
	app := test.NewApp()
	defer app.Quit()
	app.Settings().SetTheme(NewAppTheme(ThemeEVAOriginal))

	win := test.NewWindow(nil)
	defer win.Close()
	win.Resize(fyne.NewSize(1000, 700))

	st := store.NewAppState()
	dbg := debuglog.New()
	med := media.NewManager(true)
	mgr := session.NewManager(st, dbg, med)
	defer mgr.Close()

	committedTheme := ThemeEVAOriginal
	h := OpenSettingsDialog(win, mgr, med, SettingsOptions{
		ThemeName: ThemeEVAOriginal,
		STUNURLs:  session.DefaultSTUNURLs,
	}, SettingsCallbacks{
		OnThemeChanged: func(name string) {
			committedTheme = name
		},
	})
	if h == nil {
		t.Fatal("expected non-nil SettingsHandle")
	}

	// Initially: APPLY disabled, SAVE enabled.
	if !h.ApplyBtn.Disabled() {
		t.Fatal("expected APPLY button to be disabled initially")
	}
	if h.SaveBtn.Disabled() {
		t.Fatal("expected SAVE button to be always enabled")
	}

	// Preview MODERN theme -> APPLY becomes enabled, live theme changes.
	h.ThemeSeg.SetSelected("MODERN")
	if h.ApplyBtn.Disabled() {
		t.Fatal("expected APPLY button to be enabled after changing palette")
	}
	if committedTheme != ThemeEVAOriginal {
		t.Fatalf("expected theme not yet committed before APPLY/SAVE, got %q", committedTheme)
	}

	// Cancel -> dialog closes, theme rolls back to ORIGINAL, committedTheme unchanged.
	test.Tap(h.CancelBtn)
	if h.Dialog.Visible() {
		t.Fatal("expected Settings dialog to close on CANCEL")
	}
	if committedTheme != ThemeEVAOriginal {
		t.Fatalf("expected committedTheme to remain %q after CANCEL, got %q", ThemeEVAOriginal, committedTheme)
	}

	// Re-open, change theme, tap APPLY -> commits without closing and disables APPLY again.
	h2 := OpenSettingsDialog(win, mgr, med, SettingsOptions{
		ThemeName:  ThemeEVAOriginal,
		STUNURLs:   session.DefaultSTUNURLs,
		InitialTab: "appearance",
	}, SettingsCallbacks{
		OnThemeChanged: func(name string) {
			committedTheme = name
		},
	})
	if h2.Tabs.SelectedIndex() != 4 {
		t.Fatalf("expected InitialTab 'appearance' to select tab index 4, got %d", h2.Tabs.SelectedIndex())
	}
	h2.ThemeSeg.SetSelected("MONO")
	if h2.ApplyBtn.Disabled() {
		t.Fatal("expected APPLY enabled after dirtying appearance")
	}
	test.Tap(h2.ApplyBtn)
	if !h2.Dialog.Visible() {
		t.Fatal("expected APPLY to keep Settings dialog open")
	}
	if !h2.ApplyBtn.Disabled() {
		t.Fatal("expected APPLY to disable itself after committing")
	}
	if committedTheme != ThemeEVAMono {
		t.Fatalf("expected committedTheme %q after APPLY, got %q", ThemeEVAMono, committedTheme)
	}
	test.Tap(h2.SaveBtn)
	if h2.Dialog.Visible() {
		t.Fatal("expected SAVE to close Settings dialog")
	}
}
