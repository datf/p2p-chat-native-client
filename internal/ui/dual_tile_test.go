package ui

import (
	"image"
	"testing"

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
			HasVideo:    true,
			IsScreen:    true,
			CamFrame:    camImg,
			ScreenFrame: scrImg,
		},
		{
			PeerAddr:    "peer-bob",
			ShortAddr:   "peer-bob",
			DisplayName: "Bob",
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
	if views[2].PeerAddr != "cam:peer-bob" || views[2].IsScreen {
		t.Fatalf("unexpected cam tile for Bob: %+v", views[2])
	}
}
