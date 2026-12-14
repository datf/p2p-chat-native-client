package ui

import (
	"image"
	"sync"
	"testing"

	fyneTest "fyne.io/fyne/v2/test"
	"github.com/datf/p2p-chat-native-client/internal/store"
)

func TestBuildCallTileViews_SplitsCamAndScreen(t *testing.T) {
	camImg := image.NewRGBA(image.Rect(0, 0, 16, 16))
	scrImg := image.NewRGBA(image.Rect(0, 0, 32, 32))

	views := BuildCallTileViews([]store.CallParticipant{
		{
			PeerAddr:    "peer-alice",
			ShortAddr:   "peer-ali",
			DisplayName: "Alice",
			HasAudio:    true,
			HasVideo:    true,
			IsSpeaking:  true,
			IsScreen:    true,
			CamFrame:    camImg,
			ScreenFrame: scrImg,
		},
		{
			PeerAddr:    "peer-bob",
			ShortAddr:   "peer-bob",
			DisplayName: "Bob",
			HasAudio:    true,
			HasVideo:    false,
			IsScreen:    false,
		},
	})

	if len(views) != 3 {
		t.Fatalf("expected 3 tiles (Alice cam, Alice screen, Bob cam), got %d", len(views))
	}
	if views[0].PeerAddr != "cam:peer-alice" || views[0].IsScreen || views[0].Frame != camImg {
		t.Fatalf("unexpected cam tile for Alice: %+v", views[0])
	}
	if views[1].PeerAddr != "screen:peer-alice" || !views[1].IsScreen || views[1].DisplayName != "Alice's Screen" || views[1].Frame != scrImg {
		t.Fatalf("unexpected screen tile for Alice: %+v", views[1])
	}
	if views[1].HasAudio || views[1].IsSpeaking || formatCallMediaFlags(views[1]) != "SCR" {
		t.Fatalf("screen tile must not inherit audio/speaking and must format as SCR, got %+v flags=%q", views[1], formatCallMediaFlags(views[1]))
	}
	if views[2].PeerAddr != "cam:peer-bob" || views[2].IsScreen {
		t.Fatalf("unexpected cam tile for Bob: %+v", views[2])
	}
}

func TestCallLayout_PrefixStrippingPinSpeakerAndAvatars(t *testing.T) {
	views := BuildCallTileViews([]store.CallParticipant{
		{PeerAddr: "a1b2c3d4", ShortAddr: "a1b2c3d4", DisplayName: "Alice", HasAudio: true},
		{PeerAddr: "f9e8d7c6", ShortAddr: "f9e8d7c6", DisplayName: "Bob", HasAudio: true},
		{PeerAddr: "self0000", ShortAddr: "self0000", DisplayName: "Me", IsLocal: true, HasAudio: true},
	})

	// Avatar initials must use bare peer address, never "CA" from "cam:".
	if got := initialsFromAddr(stripTilePrefix(views[0].PeerAddr)); got != "A1" {
		t.Fatalf("expected initials A1 for a1b2c3d4, got %q", got)
	}
	if got := initialsFromAddr(stripTilePrefix(views[1].PeerAddr)); got != "F9" {
		t.Fatalf("expected initials F9 for f9e8d7c6, got %q", got)
	}

	// Sticky last-speaker Presenter selection must match bare peerAddr.
	sel := ComputeStageSelection(views, "", "f9e8d7c6")
	if sel.Primary == nil || sel.Primary.PeerAddr != "cam:f9e8d7c6" {
		t.Fatalf("expected lastSpeaker f9e8d7c6 to be Primary, got %+v", sel.Primary)
	}

	// Pinning by bare peerAddr must promote that peer's cam tile to Primary.
	pinned := ComputeStageSelection(views, "a1b2c3d4", "f9e8d7c6")
	if pinned.Primary == nil || pinned.Primary.PeerAddr != "cam:a1b2c3d4" {
		t.Fatalf("expected bare-pinned a1b2c3d4 to be Primary, got %+v", pinned.Primary)
	}
}

func TestMediaStageView_ConcurrentUpdateTileFrameAndRefreshParticipants(t *testing.T) {
	app := fyneTest.NewApp()
	defer app.Quit()
	win := app.NewWindow("race-test")
	defer win.Close()

	st := store.NewAppState()
	stage := NewMediaStageView(win, st, false, MediaStageCallbacks{})

	frame := image.NewRGBA(image.Rect(0, 0, 16, 16))
	withScreen := []store.CallParticipant{
		{PeerAddr: "peer-1", ShortAddr: "peer-1", DisplayName: "Alice", HasVideo: true, IsScreen: true},
		{PeerAddr: "peer-2", ShortAddr: "peer-2", DisplayName: "Bob", HasVideo: true},
	}
	withoutScreen := []store.CallParticipant{
		{PeerAddr: "peer-1", ShortAddr: "peer-1", DisplayName: "Alice", HasVideo: true, IsScreen: false},
		{PeerAddr: "peer-2", ShortAddr: "peer-2", DisplayName: "Bob", HasVideo: true},
	}

	stage.RefreshParticipants(withScreen)
	stage.RefreshPeerGain("peer-1", 0.5)

	var wg sync.WaitGroup
	stop := make(chan struct{})
	wg.Add(1)
	go func() {
		defer wg.Done()
		for {
			select {
			case <-stop:
				return
			default:
				stage.UpdateTileFrame("cam:peer-1", frame)
				stage.UpdateTileFrame("screen:peer-1", frame)
				stage.UpdateTileFrame("peer-2", frame)
			}
		}
	}()

	for i := 0; i < 60; i++ {
		if i%2 == 0 {
			stage.RefreshParticipants(withoutScreen)
		} else {
			stage.RefreshParticipants(withScreen)
		}
		stage.RefreshPeerGain("peer-1", 0.5+float64(i%3)*0.25)
	}
	close(stop)
	wg.Wait()
}
