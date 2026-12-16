package ui

import (
	"fmt"
	"math"
	"testing"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/test"
	"github.com/datf/p2p-chat-native-client/internal/store"
)

func TestResponsiveGridLayoutLandscapeAndPortrait(t *testing.T) {
	app := test.NewApp()
	defer app.Quit()

	panes := []fyne.Size{
		fyne.NewSize(1200, 700), // landscape
		fyne.NewSize(400, 800),  // portrait
	}
	layout := &responsiveGridLayout{gap: gridGap}

	for _, pane := range panes {
		for n := 1; n <= 6; n++ {
			objs := make([]fyne.CanvasObject, n)
			for i := 0; i < n; i++ {
				objs[i] = canvas.NewRectangle(nil)
			}
			layout.Layout(objs, pane)

			// Verify all tiles are inside pane, have positive dimensions, and never overlap.
			for i := 0; i < n; i++ {
				p1 := objs[i].Position()
				s1 := objs[i].Size()
				if s1.Width <= 0 || s1.Height <= 0 {
					t.Fatalf("pane=%v n=%d tile %d invalid size %v", pane, n, i, s1)
				}
				if p1.X < -0.5 || p1.Y < -0.5 || p1.X+s1.Width > pane.Width+1 || p1.Y+s1.Height > pane.Height+1 {
					t.Fatalf("pane=%v n=%d tile %d out of bounds: pos=%v sz=%v", pane, n, i, p1, s1)
				}
				for j := i + 1; j < n; j++ {
					p2 := objs[j].Position()
					s2 := objs[j].Size()
					overlapX := p1.X < p2.X+s2.Width && p1.X+s1.Width > p2.X
					overlapY := p1.Y < p2.Y+s2.Height && p1.Y+s1.Height > p2.Y
					if overlapX && overlapY {
						t.Fatalf("pane=%v n=%d tiles %d and %d overlap: (%v,%v) vs (%v,%v)", pane, n, i, j, p1, s1, p2, s2)
					}
				}
			}

			// Verify incomplete final row is horizontally centered for N=3 on landscape (2+1).
			if pane.Width == 1200 && n == 3 {
				cols, _, _, _ := computeBestGridDims(n, pane.Width, pane.Height, gridGap)
				if cols == 2 {
					last := objs[2]
					centerX := last.Position().X + last.Size().Width/2
					if math.Abs(float64(centerX-pane.Width/2)) > 2 {
						t.Fatalf("expected centered last row tile at x=%v, got center=%v", pane.Width/2, centerX)
					}
				}
			}
		}
	}

	// Verify tiles expand proportionally when container grows.
	smallObjs := []fyne.CanvasObject{canvas.NewRectangle(nil), canvas.NewRectangle(nil), canvas.NewRectangle(nil)}
	largeObjs := []fyne.CanvasObject{canvas.NewRectangle(nil), canvas.NewRectangle(nil), canvas.NewRectangle(nil)}
	layout.Layout(smallObjs, fyne.NewSize(600, 400))
	layout.Layout(largeObjs, fyne.NewSize(1200, 800))
	if largeObjs[0].Size().Width <= smallObjs[0].Size().Width || largeObjs[0].Size().Height <= smallObjs[0].Size().Height {
		t.Fatalf("expected tiles to expand proportionally: small=%v large=%v", smallObjs[0].Size(), largeObjs[0].Size())
	}
}

func TestComputeStageSelectionFourPeers(t *testing.T) {
	base := []store.CallParticipant{
		{PeerAddr: "local-self", ShortAddr: "local", IsLocal: true, HasAudio: true},
		{PeerAddr: "peer-a", ShortAddr: "peer-a", HasAudio: true},
		{PeerAddr: "peer-b", ShortAddr: "peer-b", HasAudio: true},
		{PeerAddr: "peer-c", ShortAddr: "peer-c", HasAudio: true},
	}

	// Default with no screen/speaker: first remote peer on stage, 3 in strip.
	sel := ComputeStageSelection(base, "", "")
	if sel.Primary == nil || sel.Primary.PeerAddr != "peer-a" || len(sel.Strip) != 3 {
		t.Fatalf("unexpected default selection: primary=%v strip=%d", sel.Primary, len(sel.Strip))
	}

	// Last-talking remote peer sticks on stage even when silent.
	sel = ComputeStageSelection(base, "", "peer-c")
	if sel.Primary.PeerAddr != "peer-c" {
		t.Fatalf("expected last speaker peer-c on stage, got %s", sel.Primary.PeerAddr)
	}

	// Active speaking remote peer beats last-talking peer.
	speaking := append([]store.CallParticipant(nil), base...)
	speaking[2].IsSpeaking = true // peer-b
	sel = ComputeStageSelection(speaking, "", "peer-c")
	if sel.Primary.PeerAddr != "peer-b" {
		t.Fatalf("expected active speaker peer-b on stage, got %s", sel.Primary.PeerAddr)
	}

	// Screen share beats speaking; two screen shares use FIFO ScreenStartedAt.
	screens := append([]store.CallParticipant(nil), speaking...)
	screens[1].IsScreen = true
	screens[1].ScreenStartedAt = 2000 // peer-a (later)
	screens[3].IsScreen = true
	screens[3].ScreenStartedAt = 1000 // peer-c (earlier)
	sel = ComputeStageSelection(screens, "", "peer-b")
	if sel.Primary.PeerAddr != "peer-c" {
		t.Fatalf("expected earliest screen sharer peer-c on stage, got %s", sel.Primary.PeerAddr)
	}

	// Pinned peer beats everything (even screen share).
	sel = ComputeStageSelection(screens, "local-self", "peer-b")
	if sel.Primary.PeerAddr != "local-self" || sel.ValidPinned != "local-self" {
		t.Fatalf("expected pinned local-self on stage, got %+v", sel)
	}

	// When pinned peer leaves, ValidPinned clears and automatic fallback selects screen sharer.
	sel = ComputeStageSelection(screens, "departed-peer", "peer-b")
	if sel.ValidPinned != "" || sel.Primary.PeerAddr != "peer-c" {
		t.Fatalf("expected fallback to peer-c after pinned peer left, got primary=%s validPinned=%q", sel.Primary.PeerAddr, sel.ValidPinned)
	}

	// Single participant -> single pane mode.
	single := ComputeStageSelection(base[:1], "", "")
	if !single.IsSinglePane || single.Primary == nil || single.Primary.PeerAddr != "local-self" || len(single.Strip) != 0 {
		t.Fatalf("expected single pane for 1 participant: %+v", single)
	}
	_ = fmt.Sprintf("verified %d peers", len(base))
}

func TestBuildCallTileViewsDeterministicIDASCAndSpeakingInvariance(t *testing.T) {
	makePeers := func(danSpeaking bool, danName string) []store.CallParticipant {
		return []store.CallParticipant{
			{PeerAddr: "addr_dan", ShortAddr: danName, DisplayName: danName, HasAudio: true, IsSpeaking: danSpeaking},
			{PeerAddr: "addr_alice", ShortAddr: "Alice", DisplayName: "Alice", IsLocal: true, HasAudio: true},
			{PeerAddr: "addr_charlie", ShortAddr: "Charlie", DisplayName: "Charlie", HasAudio: true, IsScreen: true, ScreenStartedAt: 1000},
			{PeerAddr: "addr_bob", ShortAddr: "Bob", DisplayName: "Bob", HasAudio: true, HasVideo: true, IsScreen: true, ScreenStartedAt: 2000},
		}
	}
	want := []string{"cam:addr_alice", "cam:addr_bob", "screen:addr_bob", "cam:addr_charlie", "screen:addr_charlie", "cam:addr_dan"}
	for _, tc := range []struct {
		speaking bool
		name     string
	}{
		{false, "Dan"},
		{true, "Dan"},
		{true, "Aaron"},
	} {
		tiles := BuildCallTileViews(makePeers(tc.speaking, tc.name))
		if len(tiles) != len(want) {
			t.Fatalf("got %d tiles, want %d", len(tiles), len(want))
		}
		for i, w := range want {
			if tiles[i].PeerAddr != w {
				t.Fatalf("speaking=%v name=%s tile[%d]=%s, want %s", tc.speaking, tc.name, i, tiles[i].PeerAddr, w)
			}
		}
	}
}

func TestResolveCallLayoutPolicyAndHandleTileClick(t *testing.T) {
	// 1:1 DM defaults to Presenter (remote cam -> remote screen -> remote cam)
	dmPeers := []store.CallParticipant{
		{PeerAddr: "alice", IsLocal: true},
		{PeerAddr: "bob", IsLocal: false},
	}
	dmTiles := BuildCallTileViews(dmPeers)
	res := ResolveCallLayoutPolicy(dmTiles, 2, true, ConversationLayoutState{}, "")
	if res.EffectiveMode != CallLayoutPresenter || res.Selection.Primary == nil || res.Selection.Primary.PeerAddr != "cam:bob" {
		t.Fatalf("1:1 DM default mismatch: mode=%v primary=%v", res.EffectiveMode, res.Selection.Primary)
	}

	dmPeers[1].IsScreen = true
	dmPeers[1].ScreenStartedAt = 1000
	res = ResolveCallLayoutPolicy(BuildCallTileViews(dmPeers), 2, true, res.NextState, "")
	if res.EffectiveMode != CallLayoutPresenter || res.Selection.Primary.PeerAddr != "screen:bob" {
		t.Fatalf("1:1 DM remote screen should take stage, got %v", res.Selection.Primary)
	}

	// 3-peer Group Call defaults to Grid
	group3 := []store.CallParticipant{
		{PeerAddr: "alice", IsLocal: true},
		{PeerAddr: "bob", IsLocal: false},
		{PeerAddr: "charlie", IsLocal: false},
	}
	g3Tiles := BuildCallTileViews(group3)
	res = ResolveCallLayoutPolicy(g3Tiles, 3, false, ConversationLayoutState{}, "")
	if res.EffectiveMode != CallLayoutGrid {
		t.Fatalf("3-peer call should default to Grid, got %v", res.EffectiveMode)
	}

	// Click Bob in Grid -> Presenter with cam:bob pinned
	st := HandleTileClick(res.NextState, "cam:bob", res.EffectiveMode, "", len(g3Tiles))
	res = ResolveCallLayoutPolicy(g3Tiles, 3, false, st, "")
	if res.EffectiveMode != CallLayoutPresenter || res.Selection.Primary.PeerAddr != "cam:bob" {
		t.Fatalf("click in Grid should switch to Presenter on cam:bob, got mode=%v primary=%v", res.EffectiveMode, res.Selection.Primary)
	}

	// Click Charlie in strip -> switches Presenter to cam:charlie
	st = HandleTileClick(res.NextState, "cam:charlie", res.EffectiveMode, res.Selection.Primary.PeerAddr, len(g3Tiles))
	res = ResolveCallLayoutPolicy(g3Tiles, 3, false, st, "")
	if res.EffectiveMode != CallLayoutPresenter || res.Selection.Primary.PeerAddr != "cam:charlie" {
		t.Fatalf("click in strip should switch Presenter to cam:charlie, got %v", res.Selection.Primary)
	}

	// Click main stage tile cam:charlie -> returns to Grid & clears pin
	st = HandleTileClick(res.NextState, "cam:charlie", res.EffectiveMode, res.Selection.Primary.PeerAddr, len(g3Tiles))
	res = ResolveCallLayoutPolicy(g3Tiles, 3, false, st, "")
	if res.EffectiveMode != CallLayoutGrid || res.NextState.PinnedViewID != "" {
		t.Fatalf("click on main stage should return to Grid and clear pin, got mode=%v pin=%q", res.EffectiveMode, res.NextState.PinnedViewID)
	}

	// Bob starts screen share -> auto-switches to Presenter on screen:bob
	group3[1].IsScreen = true
	group3[1].ScreenStartedAt = 2000
	g3ScreenTiles := BuildCallTileViews(group3)
	res = ResolveCallLayoutPolicy(g3ScreenTiles, 3, false, res.NextState, "")
	if res.EffectiveMode != CallLayoutPresenter || res.Selection.Primary.PeerAddr != "screen:bob" {
		t.Fatalf("new screen share should auto-present screen:bob, got mode=%v primary=%v", res.EffectiveMode, res.Selection.Primary)
	}

	// User clicks stage to override back to Grid while screen share continues -> stays Grid
	st = HandleTileClick(res.NextState, "screen:bob", res.EffectiveMode, res.Selection.Primary.PeerAddr, len(g3ScreenTiles))
	res = ResolveCallLayoutPolicy(g3ScreenTiles, 3, false, st, "")
	if res.EffectiveMode != CallLayoutGrid {
		t.Fatalf("user Grid override during ongoing screen share must be respected, got %v", res.EffectiveMode)
	}
}
