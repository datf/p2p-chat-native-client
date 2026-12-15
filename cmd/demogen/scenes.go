package main

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/test"
	"fyne.io/fyne/v2/theme"
	cot "github.com/datf/cotilla-protocol/pkg/cotilla"
	"github.com/datf/p2p-chat-native-client/internal/debuglog"
	"github.com/datf/p2p-chat-native-client/internal/media"
	"github.com/datf/p2p-chat-native-client/internal/session"
	"github.com/datf/p2p-chat-native-client/internal/store"
	"github.com/datf/p2p-chat-native-client/internal/ui"
	"github.com/datf/p2p-chat-native-client/internal/vault"
)

const (
	viewportW = 1200
	viewportH = 620
)

// Rect represents a widget bounding box in viewport coordinates (0..1200, 0..620).
type Rect struct {
	X, Y, W, H float64
}

// CapturedFrame holds a captured screenshot and its storyboard metadata.
type CapturedFrame struct {
	ID       string
	ActIndex int // 1..5 for step pill highlighting
	StartSec float64
	EndSec   float64
	Title    string
	Subtitle string
	PNGPath  string
	Image    image.Image
	Callout  *Rect
}

func captureDemoScenes(shotsDir string) ([]CapturedFrame, error) {
	app := test.NewApp()
	defer app.Quit()
	app.Settings().SetTheme(ui.NewCotillaTheme(theme.VariantDark))

	tmpVaultDir, err := os.MkdirTemp("", "cotilla-demogen-vault-*")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(tmpVaultDir)

	win := test.NewWindow(nil)
	defer win.Close()
	win.Resize(fyne.NewSize(viewportW, viewportH))

	st := store.NewAppState()
	dbg := debuglog.New()
	med := media.NewManager(true)
	mgr := session.NewManager(st, dbg, med)
	mgr.SetSignalingURL("")
	mgr.SetSTUNURLs(nil)
	defer mgr.Close()

	vs, err := vault.NewStore(tmpVaultDir, vault.NewMemoryKeyring())
	if err != nil {
		return nil, fmt.Errorf("create memory vault: %w", err)
	}
	acctMgr, err := session.NewAccountManager(mgr, vs)
	if err != nil {
		return nil, fmt.Errorf("create account manager: %w", err)
	}
	mgr.SetAccountManager(acctMgr)

	shell := ui.NewAppShell(app, win, st, mgr, med)
	app.Settings().SetTheme(ui.NewCotillaTheme(theme.VariantDark))
	win.Resize(fyne.NewSize(viewportW, viewportH))
	settleUI()

	// Pre-generate real Cotilla peer identities for Bob and Charlie (3-peer mesh topology).
	bobID, err := cot.NewIdentity()
	if err != nil {
		return nil, fmt.Errorf("generate bob identity: %w", err)
	}
	charlieID, err := cot.NewIdentity()
	if err != nil {
		return nil, fmt.Errorf("generate charlie identity: %w", err)
	}

	var frames []CapturedFrame

	// -------------------------------------------------------------------------
	// Frame 1 (Act 1): Welcome screen with room name "Weekend Plan" filled in
	// -------------------------------------------------------------------------
	fyne.DoAndWait(func() {
		shell.Welcome.RoomNameEntry.SetText("Weekend Plan")
		shell.Welcome.RoomDescEntry.SetText("Trip notes & encrypted weekend hangout")
	})
	settleUI()
	f1Callout := measureObj(app, shell.Welcome.CreateBtn, 6)
	f1Img := win.Canvas().Capture()
	f1Path, err := savePNG(shotsDir, "01-welcome-create.png", f1Img)
	if err != nil {
		return nil, err
	}
	frames = append(frames, CapturedFrame{
		ID:       "01-welcome-create",
		ActIndex: 1,
		StartSec: 0.0,
		EndSec:   4.5,
		Title:    "1. Create a burner room",
		Subtitle: "No signup. No server database.",
		PNGPath:  f1Path,
		Image:    f1Img,
		Callout:  f1Callout,
	})

	// -------------------------------------------------------------------------
	// Frame 2 (Act 2a): Inside newly created #Weekend Plan with E2EE banner
	// -------------------------------------------------------------------------
	test.Tap(shell.Welcome.CreateBtn)
	settleUI()
	if inRoom, _ := st.InRoom.Get(); !inRoom {
		return nil, fmt.Errorf("failed to enter room after tapping Create Burner Room")
	}
	// Highlight the E2EE card at the top of the message list.
	listBox := measureObj(app, shell.ChatFeed.MessageList, 0)
	var f2Callout *Rect
	if listBox != nil {
		f2Callout = &Rect{X: listBox.X + 6, Y: listBox.Y + 4, W: listBox.W - 12, H: 84}
	}
	f2Img := win.Canvas().Capture()
	f2Path, err := savePNG(shotsDir, "02-chat-e2ee.png", f2Img)
	if err != nil {
		return nil, err
	}
	frames = append(frames, CapturedFrame{
		ID:       "02-chat-e2ee",
		ActIndex: 2,
		StartSec: 4.5,
		EndSec:   7.0,
		Title:    "2. Encrypted & ephemeral",
		Subtitle: "Forward-secret MLS keys live only in RAM.",
		PNGPath:  f2Path,
		Image:    f2Img,
		Callout:  f2Callout,
	})

	// -------------------------------------------------------------------------
	// Frame 3 (Act 2b): Invite dialog with real scannable QR code & signed link
	// -------------------------------------------------------------------------
	inviteLink, err := mgr.GetInviteLink()
	if err != nil {
		return nil, fmt.Errorf("get invite link: %w", err)
	}
	fyne.DoAndWait(func() {
		ui.ShowInviteDialog(win, inviteLink)
	})
	settleUI()
	// Center dialog bounding box (460x420 centered in 1200x620).
	f3Callout := &Rect{
		X: (viewportW - 472) / 2,
		Y: (viewportH - 432) / 2,
		W: 472,
		H: 432,
	}
	f3Img := win.Canvas().Capture()
	f3Path, err := savePNG(shotsDir, "03-share-invite.png", f3Img)
	if err != nil {
		return nil, err
	}
	frames = append(frames, CapturedFrame{
		ID:       "03-share-invite",
		ActIndex: 2,
		StartSec: 7.0,
		EndSec:   9.5,
		Title:    "2. Share a signed invite",
		Subtitle: "Keys stay in the URL fragment, never sent to servers.",
		PNGPath:  f3Path,
		Image:    f3Img,
		Callout:  f3Callout,
	})

	// Dismiss the invite dialog overlay on Peer A's window.
	fyne.DoAndWait(func() {
		for _, ov := range win.Canvas().Overlays().List() {
			win.Canvas().Overlays().Remove(ov)
		}
	})
	settleUI()

	// -------------------------------------------------------------------------
	// Frame 4 (Act 3): Second peer (Bob) pasting signed invite link on WelcomeView
	// -------------------------------------------------------------------------
	winB := test.NewWindow(nil)
	defer winB.Close()
	winB.Resize(fyne.NewSize(viewportW, viewportH))
	stB := store.NewAppState()
	stB.SetIdentity(bobID.Address())
	dbgB := debuglog.New()
	medB := media.NewManager(true)
	mgrB := session.NewManager(stB, dbgB, medB)
	mgrB.SetSignalingURL("")
	mgrB.SetSTUNURLs(nil)
	defer mgrB.Close()

	shellB := ui.NewAppShell(app, winB, stB, mgrB, medB)
	app.Settings().SetTheme(ui.NewCotillaTheme(theme.VariantDark))
	winB.Resize(fyne.NewSize(viewportW, viewportH))
	fyne.DoAndWait(func() {
		shellB.Welcome.JoinEntry.SetText(inviteLink)
		winB.Canvas().Focus(shellB.Welcome.JoinEntry)
	})
	settleUI()
	f4Callout := measureObj(app, shellB.Welcome.JoinBtn, 6)
	f4Img := winB.Canvas().Capture()
	f4Path, err := savePNG(shotsDir, "04-join-invite.png", f4Img)
	if err != nil {
		return nil, err
	}
	frames = append(frames, CapturedFrame{
		ID:       "04-join-invite",
		ActIndex: 3,
		StartSec: 9.5,
		EndSec:   14.0,
		Title:    "3. Join with one link",
		Subtitle: "Direct WebRTC mesh connects peer-to-peer.",
		PNGPath:  f4Path,
		Image:    f4Img,
		Callout:  f4Callout,
	})

	// -------------------------------------------------------------------------
	// Frame 5 (Act 4): Active 3-peer room with on-demand attachment & SFrame A/V Call
	// -------------------------------------------------------------------------
	aliceAddr := mgr.Identity().Address()
	bobAddr := bobID.Address()
	charlieAddr := charlieID.Address()
	now := time.Now()

	st.UpsertPeer(store.PeerInfo{
		Address:   bobAddr,
		ShortAddr: store.ShortAddr(bobAddr),
		IsDirect:  true,
		InCall:    true,
		HasAudio:  true,
		HasVideo:  true,
	})
	st.UpsertPeer(store.PeerInfo{
		Address:    charlieAddr,
		ShortAddr:  store.ShortAddr(charlieAddr),
		IsDirect:   true,
		InCall:     true,
		HasAudio:   true,
		HasVideo:   true,
		IsSpeaking: true,
	})
	_ = st.ActiveEpoch.Set(3)
	_ = st.PeerCount.Set(3)

	// Populate realistic 3-peer chat + on-demand attachment card.
	st.AppendMessage(store.MessageItem{
		ID:          "demo-msg-1",
		ScopeID:     "main",
		Kind:        store.MessageText,
		Author:      aliceAddr,
		ShortAuthor: store.ShortAddr(aliceAddr),
		Text:        "Hey everyone — room is live!",
		Timestamp:   now.Add(-2 * time.Minute),
		IsSelf:      true,
	})
	st.AppendMessage(store.MessageItem{
		ID:          "demo-msg-2",
		ScopeID:     "main",
		Kind:        store.MessageText,
		Author:      bobAddr,
		ShortAuthor: store.ShortAddr(bobAddr),
		Text:        "downloads come straight from my machine without intermediary servers",
		Timestamp:   now.Add(-90 * time.Second),
	})
	fileSum := sha256.Sum256([]byte("demo-bob-trip-notes-v1"))
	st.AppendMessage(store.MessageItem{
		ID:          "demo-attach-1",
		ScopeID:     "main",
		Kind:        store.MessageAttachment,
		Author:      bobAddr,
		ShortAuthor: store.ShortAddr(bobAddr),
		Timestamp:   now.Add(-75 * time.Second),
		FileID:      hex.EncodeToString(fileSum[:16]),
		FileName:    "trip-notes.pdf",
		FileSize:    248 * 1024,
		FileMIME:    "application/pdf",
		IsOffer:     true,
		TotalChunks: 4,
	})
	st.AppendMessage(store.MessageItem{
		ID:          "demo-msg-3",
		ScopeID:     "main",
		Kind:        store.MessageText,
		Author:      charlieAddr,
		ShortAuthor: store.ShortAddr(charlieAddr),
		Text:        "Got the link — hopping into the encrypted call now!",
		Timestamp:   now.Add(-30 * time.Second),
	})

	// Activate SFrame E2EE call stage with 3 synthetic portrait video tiles.
	_ = st.CallJoined.Set(true)
	_ = st.CallEpoch.Set(3)
	_ = st.CallDuration.Set("01:42")
	_ = st.MicEnabled.Set(true)
	_ = st.CamEnabled.Set(true)
	st.UpsertCallParticipant(store.CallParticipant{
		PeerAddr:  aliceAddr,
		ShortAddr: store.ShortAddr(aliceAddr),
		IsLocal:   true,
		HasAudio:  true,
		HasVideo:  true,
		Frame:     renderSyntheticCameraFrame(store.ShortAddr(aliceAddr), color.NRGBA{R: 0x16, G: 0x2C, B: 0x46, A: 0xFF}, color.NRGBA{R: 0x4E, G: 0xDE, B: 0xA3, A: 0xFF}, false),
	})
	st.UpsertCallParticipant(store.CallParticipant{
		PeerAddr:   bobAddr,
		ShortAddr:  store.ShortAddr(bobAddr),
		HasAudio:   true,
		HasVideo:   true,
		IsSpeaking: true,
		Frame:      renderSyntheticCameraFrame(store.ShortAddr(bobAddr), color.NRGBA{R: 0x1E, G: 0x1B, B: 0x4B, A: 0xFF}, color.NRGBA{R: 0x81, G: 0x8C, B: 0xF8, A: 0xFF}, true),
	})
	st.UpsertCallParticipant(store.CallParticipant{
		PeerAddr:  charlieAddr,
		ShortAddr: store.ShortAddr(charlieAddr),
		HasAudio:  true,
		HasVideo:  true,
		Frame:     renderSyntheticCameraFrame(store.ShortAddr(charlieAddr), color.NRGBA{R: 0x2B, G: 0x1E, B: 0x3A, A: 0xFF}, color.NRGBA{R: 0xF4, G: 0x72, B: 0xB6, A: 0xFF}, false),
	})
	fyne.DoAndWait(func() {
		shell.MediaStage.SetLayoutMode(ui.CallLayoutGrid)
		shell.ChatFeed.MessageList.Refresh()
		shell.ChatFeed.MessageList.ScrollToBottom()
	})
	settleUI()

	f5Callout := measureObj(app, shell.MediaStage.ScopeLabel, 8)
	f5Img := win.Canvas().Capture()
	f5Path, err := savePNG(shotsDir, "05-attachments-call.png", f5Img)
	if err != nil {
		return nil, err
	}
	frames = append(frames, CapturedFrame{
		ID:       "05-attachments-call",
		ActIndex: 4,
		StartSec: 14.0,
		EndSec:   21.0,
		Title:    "4. Direct files & E2EE calls",
		Subtitle: "On-demand P2P downloads and SFrame-encrypted A/V.",
		PNGPath:  f5Path,
		Image:    f5Img,
		Callout:  f5Callout,
	})

	// -------------------------------------------------------------------------
	// Frame 6 (Act 5a): Leave call so chat shows ephemeral hex handles clearly
	// -------------------------------------------------------------------------
	_ = st.CallJoined.Set(false)
	st.ClearCallParticipants()
	settleUI()

	listBox6 := measureObj(app, shell.ChatFeed.MessageList, 0)
	var f6Callout *Rect
	if listBox6 != nil {
		f6Callout = &Rect{X: listBox6.X + 8, Y: listBox6.Y + 96, W: 260, H: 46}
	}
	f6Img := win.Canvas().Capture()
	f6Path, err := savePNG(shotsDir, "06-temp-names.png", f6Img)
	if err != nil {
		return nil, err
	}
	frames = append(frames, CapturedFrame{
		ID:       "06-temp-names",
		ActIndex: 5,
		StartSec: 21.0,
		EndSec:   23.5,
		Title:    "5. Stay anonymous — or claim an identity",
		Subtitle: "Start with temp keys; upgrade anytime.",
		PNGPath:  f6Path,
		Image:    f6Img,
		Callout:  f6Callout,
	})

	// -------------------------------------------------------------------------
	// Frame 7 (Act 5b): Claim account -> set name "Maya" + geometric avatar
	// -------------------------------------------------------------------------
	if _, err := acctMgr.ClaimCurrentSession("Linux Desktop", "Maya"); err != nil {
		return nil, fmt.Errorf("claim account: %w", err)
	}
	avatarImg := renderGeometricAvatar(256)
	if err := acctMgr.UpdateAvatar(avatarImg); err != nil {
		return nil, fmt.Errorf("update avatar: %w", err)
	}
	// Ensure self profile in AppState carries the claimed MasterPub and AvatarHash
	// so existing & new messages immediately render Maya + ✓ Claimed + avatar.
	var avatarHash string
	for _, pr := range st.ProfilesSnapshot() {
		if pr.AvatarHash != "" {
			avatarHash = pr.AvatarHash
			break
		}
	}
	st.SetPeerProfile(store.UserProfileInfo{
		SessionPub:  aliceAddr,
		MasterPub:   acctMgr.ActiveAccountID(),
		DisplayName: "Maya",
		AvatarHash:  avatarHash,
	}, aliceAddr)

	st.AppendMessage(store.MessageItem{
		ID:              "demo-msg-4",
		ScopeID:         "main",
		Kind:            store.MessageText,
		Author:          aliceAddr,
		AuthorMasterPub: acctMgr.ActiveAccountID(),
		ShortAuthor:     "Maya",
		Text:            "Just claimed my account — name & avatar updated live across the room!",
		Timestamp:       now,
		IsSelf:          true,
	})
	settleUI()

	listBox7 := measureObj(app, shell.ChatFeed.MessageList, 0)
	var f7Callout *Rect
	if listBox7 != nil {
		f7Callout = &Rect{X: listBox7.X + 8, Y: listBox7.Y + 96, W: 300, H: 46}
	}
	f7Img := win.Canvas().Capture()
	f7Path, err := savePNG(shotsDir, "07-claimed-updated.png", f7Img)
	if err != nil {
		return nil, err
	}
	frames = append(frames, CapturedFrame{
		ID:       "07-claimed-updated",
		ActIndex: 5,
		StartSec: 23.5,
		EndSec:   27.0,
		Title:    "5. Instant identity upgrade",
		Subtitle: "Name and avatar update live across the room.",
		PNGPath:  f7Path,
		Image:    f7Img,
		Callout:  f7Callout,
	})

	return frames, nil
}

func settleUI() {
	time.Sleep(60 * time.Millisecond)
	fyne.DoAndWait(func() {})
	time.Sleep(30 * time.Millisecond)
}

func measureObj(app fyne.App, obj fyne.CanvasObject, pad float64) *Rect {
	if app == nil || obj == nil {
		return nil
	}
	var pos fyne.Position
	var sz fyne.Size
	fyne.DoAndWait(func() {
		pos = app.Driver().AbsolutePositionForObject(obj)
		sz = obj.Size()
	})
	if sz.Width <= 0 || sz.Height <= 0 {
		return nil
	}
	x := math.Max(0, float64(pos.X)-pad)
	y := math.Max(0, float64(pos.Y)-pad)
	w := math.Min(viewportW-x, float64(sz.Width)+pad*2)
	h := math.Min(viewportH-y, float64(sz.Height)+pad*2)
	return &Rect{X: x, Y: y, W: w, H: h}
}

func savePNG(dir, name string, img image.Image) (string, error) {
	p := filepath.Join(dir, name)
	f, err := os.Create(p)
	if err != nil {
		return "", err
	}
	defer f.Close()
	enc := png.Encoder{CompressionLevel: png.BestCompression}
	if err := enc.Encode(f, img); err != nil {
		return "", err
	}
	return p, nil
}

// renderSyntheticCameraFrame generates a clean modern dark-gradient portrait card
// with subtle concentric waveform rings so A/V call tiles look polished in demos.
func renderSyntheticCameraFrame(_ string, bg, accent color.NRGBA, speaking bool) image.Image {
	const w, h = 480, 270
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	cx, cy := float64(w)/2, float64(h)/2
	for y := 0; y < h; y++ {
		t := float64(y) / float64(h)
		for x := 0; x < w; x++ {
			dx := float64(x) - cx
			dy := float64(y) - cy
			dist := math.Hypot(dx, dy)

			// Smooth dark vertical gradient
			r := float64(bg.R)*(1-t*0.35) + float64(accent.R)*0.08
			g := float64(bg.G)*(1-t*0.35) + float64(accent.G)*0.08
			b := float64(bg.B)*(1-t*0.35) + float64(accent.B)*0.08

			// Soft radial ambient glow behind silhouette
			glow := math.Exp(-(dist * dist) / (2 * 95 * 95))
			r += float64(accent.R) * glow * 0.28
			g += float64(accent.G) * glow * 0.28
			b += float64(accent.B) * glow * 0.28

			// Concentric subtle rings (brighter when speaking)
			for _, radius := range []float64{62, 86, 112} {
				if math.Abs(dist-radius) < 1.5 {
					alpha := 0.22
					if speaking {
						alpha = 0.55
					}
					r = r*(1-alpha) + float64(accent.R)*alpha
					g = g*(1-alpha) + float64(accent.G)*alpha
					b = b*(1-alpha) + float64(accent.B)*alpha
				}
			}

			// Minimal geometric avatar silhouette (head + shoulders)
			headDist := math.Hypot(float64(x)-cx, float64(y)-(cy-16))
			bodyDist := math.Hypot((float64(x)-cx)*0.68, float64(y)-(cy+58))
			if headDist < 26 || (bodyDist < 38 && float64(y) > cy+14 && float64(y) < cy+68) {
				r = float64(accent.R)*0.85 + 28
				g = float64(accent.G)*0.85 + 28
				b = float64(accent.B)*0.85 + 28
			}

			img.SetRGBA(x, y, color.RGBA{
				R: clampByte(r),
				G: clampByte(g),
				B: clampByte(b),
				A: 0xFF,
			})
		}
	}
	return img
}

// renderGeometricAvatar draws a crisp deterministic 256x256 geometric emblem for Maya.
func renderGeometricAvatar(size int) image.Image {
	img := image.NewRGBA(image.Rect(0, 0, size, size))
	c := float64(size) / 2
	for y := 0; y < size; y++ {
		for x := 0; x < size; x++ {
			dx := (float64(x) - c) / c
			dy := (float64(y) - c) / c
			d := math.Hypot(dx, dy)
			if d > 0.98 {
				img.SetRGBA(x, y, color.RGBA{R: 0x0F, G: 0x17, B: 0x2A, A: 0xFF})
				continue
			}
			// Emerald-to-indigo diagonal gradient
			t := clamp01((dx + dy + 2) / 4)
			r := 0x10 + t*(0x63-0x10)
			g := 0xB9 + t*(0x66-0xB9)
			b := 0x81 + t*(0xF1-0x81)

			// Crisp white geometric diamond + inner circle
			manhattan := math.Abs(dx) + math.Abs(dy)
			if (manhattan < 0.56 && manhattan > 0.44) || d < 0.18 {
				r, g, b = 0xF8, 0xFA, 0xFC
			}
			img.SetRGBA(x, y, color.RGBA{R: clampByte(r), G: clampByte(g), B: clampByte(b), A: 0xFF})
		}
	}
	return img
}

func clamp01(v float64) float64 {
	if v < 0 {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}

func clampByte(v float64) uint8 {
	if v < 0 {
		return 0
	}
	if v > 255 {
		return 255
	}
	return uint8(v)
}
