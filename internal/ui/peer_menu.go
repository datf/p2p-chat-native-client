package ui

import (
	"fmt"
	"math"
	"strings"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/layout"
	"fyne.io/fyne/v2/widget"
	evaui "github.com/datf/fyne-evaui"
	"github.com/datf/p2p-chat-native-client/internal/store"
)

// PeerContextMenuTarget describes the peer or call tile for which the context popup is opened.
type PeerContextMenuTarget struct {
	PeerAddr   string
	ShortAddr  string
	Subtitle   string // e.g. "You", "Shared Screen", "Direct P2P", "Relayed Peer"
	IsLocal    bool
	InCallTile bool
	HasVideo   bool
	IsPinned   bool
	FitMode    VideoFitMode
	PeerInfo   *store.PeerInfo // non-nil when room actions (DM, Details, Evict) apply
}

// PeerContextMenuCallbacks handles interactive actions inside ShowPeerContextPopUp.
type PeerContextMenuCallbacks struct {
	GetPeerGain   func(peerAddr string) float64
	OnSetPeerGain func(peerAddr string, gain float64)
	OnToggleMute  func(peerAddr string) float64
	OnResetGain   func(peerAddr string)
	OnTogglePin   func(peerAddr string)
	OnSetFitMode  func(peerAddr string, mode VideoFitMode)
	OnStartDM     func(peerAddr string)
	OnPeerDetails func(peer store.PeerInfo)
	OnEvictPeer   func(peer store.PeerInfo)
}

// ShowPeerContextPopUp renders a sharp EVA-UI interactive popup with per-peer 0–200% volume slider,
// Pin/Unpin, Fit/Crop segmented video display toggle, and discreet room management actions.
func ShowPeerContextPopUp(win fyne.Window, pos fyne.Position, target PeerContextMenuTarget, cb PeerContextMenuCallbacks) *widget.PopUp {
	if win == nil || win.Canvas() == nil {
		return nil
	}
	title := target.ShortAddr
	if title == "" {
		title = store.ShortAddr(target.PeerAddr)
	}
	if target.IsLocal {
		title += " (YOU)"
	}

	var items []fyne.CanvasObject
	if target.Subtitle != "" {
		sub := evaui.NewBadge(strings.ToUpper(target.Subtitle), evaui.BadgeMonolith)
		sub.CutCorners = evaui.CornerTopRight
		items = append(items, container.NewHBox(sub, layout.NewSpacer()))
	}

	var pop *widget.PopUp
	dismiss := func() {
		if pop != nil {
			pop.Hide()
		}
	}

	// Per-peer volume control (remote peers only).
	if !target.IsLocal && cb.OnSetPeerGain != nil {
		gain := 1.0
		if cb.GetPeerGain != nil {
			gain = cb.GetPeerGain(target.PeerAddr)
		}
		pct := math.Round(gain * 100)
		pctLbl := widget.NewLabel(formatVolumePercent(pct))
		pctLbl.TextStyle = fyne.TextStyle{Bold: true}

		var muteBtn *evaui.Button
		slider := widget.NewSlider(0, 200)
		slider.Step = 1
		slider.Value = pct

		syncVolUI := func(val float64) {
			pctLbl.SetText(formatVolumePercent(val))
			if muteBtn != nil {
				if val <= 0 {
					muteBtn.SetText("UNMUTE")
					muteBtn.SetRole(evaui.RoleAlert)
					muteBtn.SetSolid(true)
				} else {
					muteBtn.SetText("MUTE")
					muteBtn.SetRole(evaui.RoleSecondary)
					muteBtn.SetSolid(false)
				}
			}
		}

		updating := false
		slider.OnChanged = func(val float64) {
			if updating {
				return
			}
			syncVolUI(val)
			cb.OnSetPeerGain(target.PeerAddr, val/100.0)
		}

		muteBtn = evaui.NewButton("MUTE", evaui.RoleSecondary, func() {
			var nextGain float64
			if cb.OnToggleMute != nil {
				nextGain = cb.OnToggleMute(target.PeerAddr)
			} else if slider.Value > 0 {
				nextGain = 0
				cb.OnSetPeerGain(target.PeerAddr, 0)
			} else {
				nextGain = 1.0
				cb.OnSetPeerGain(target.PeerAddr, 1.0)
			}
			nextPct := math.Round(nextGain * 100)
			updating = true
			slider.SetValue(nextPct)
			updating = false
			syncVolUI(nextPct)
		})
		muteBtn.Compact = true
		syncVolUI(pct)

		resetBtn := evaui.NewButton("100%", evaui.RoleInformation, func() {
			if cb.OnResetGain != nil {
				cb.OnResetGain(target.PeerAddr)
			} else {
				cb.OnSetPeerGain(target.PeerAddr, 1.0)
			}
			updating = true
			slider.SetValue(100)
			updating = false
			syncVolUI(100)
		})
		resetBtn.Compact = true

		if len(items) > 0 {
			items = append(items, NewRule())
		}
		items = append(items,
			container.NewHBox(widget.NewLabelWithStyle("VOLUME", fyne.TextAlignLeading, fyne.TextStyle{Bold: true}), layout.NewSpacer(), pctLbl),
			container.NewBorder(nil, nil, muteBtn, resetBtn, slider),
		)
	}

	// Call tile actions: Pin/Unpin and Fit/Crop.
	if target.InCallTile {
		if cb.OnTogglePin != nil {
			pinLabel := "PIN TO STAGE"
			if target.IsPinned {
				pinLabel = "UNPIN"
			}
			pinBtn := evaui.NewButton(pinLabel, evaui.RolePrimary, func() {
				cb.OnTogglePin(target.PeerAddr)
				dismiss()
			})
			if len(items) > 0 {
				items = append(items, NewRule())
			}
			items = append(items, pinBtn)
		}

		if target.HasVideo && cb.OnSetFitMode != nil {
			fitSeg := evaui.NewSegmentedControl([]string{"FIT", "CROP"}, evaui.RoleInformation, func(val string) {
				if val == "CROP" {
					cb.OnSetFitMode(target.PeerAddr, VideoFitCover)
				} else {
					cb.OnSetFitMode(target.PeerAddr, VideoFitContain)
				}
			})
			fitSeg.EqualWidth = true
			if target.FitMode == VideoFitCover {
				fitSeg.Selected = "CROP"
			} else {
				fitSeg.Selected = "FIT"
			}
			items = append(items,
				NewRule(),
				widget.NewLabelWithStyle("VIDEO DISPLAY", fyne.TextAlignLeading, fyne.TextStyle{Bold: true}),
				fitSeg,
			)
		}
	}

	// Room actions (remote peers in room roster).
	if !target.IsLocal && target.PeerInfo != nil {
		peerCopy := *target.PeerInfo
		hasRoomActions := cb.OnStartDM != nil || cb.OnPeerDetails != nil || cb.OnEvictPeer != nil
		if hasRoomActions && len(items) > 0 {
			items = append(items, NewRule())
		}
		if cb.OnStartDM != nil {
			items = append(items, evaui.NewButton("DIRECT MESSAGE", evaui.RolePrimary, func() {
				dismiss()
				cb.OnStartDM(peerCopy.Address)
			}))
		}
		if cb.OnPeerDetails != nil {
			items = append(items, evaui.NewButton("PEER DETAILS", evaui.RoleInformation, func() {
				dismiss()
				cb.OnPeerDetails(peerCopy)
			}))
		}
		if cb.OnEvictPeer != nil {
			items = append(items, NewRule(), evaui.NewSolidButton("EVICT MEMBER", evaui.RoleAlert, func() {
				dismiss()
				cb.OnEvictPeer(peerCopy)
			}))
		}
	}

	panelRole := evaui.RoleInformation
	if target.InCallTile {
		panelRole = evaui.RoleSecondary
	}
	panel := evaui.NewPanel(strings.ToUpper(title), panelRole, container.NewVBox(items...))
	panel.Tight = true

	pop = widget.NewPopUp(panel, win.Canvas())
	popSz := pop.MinSize()
	if popSz.Width < 252 {
		popSz.Width = 252
	}
	pop.Resize(popSz)

	// Clamp popup inside window canvas bounds so it never clips off bottom/right edges.
	canvasSz := win.Canvas().Size()
	clamped := pos
	if canvasSz.Width > 0 && clamped.X+popSz.Width > canvasSz.Width-8 {
		clamped.X = fyne.Max(8, canvasSz.Width-popSz.Width-8)
	}
	if canvasSz.Height > 0 && clamped.Y+popSz.Height > canvasSz.Height-8 {
		clamped.Y = fyne.Max(8, canvasSz.Height-popSz.Height-8)
	}
	if clamped.X < 8 {
		clamped.X = 8
	}
	if clamped.Y < 8 {
		clamped.Y = 8
	}
	pop.ShowAtPosition(clamped)
	return pop
}

func formatVolumePercent(pct float64) string {
	p := int(math.Round(pct))
	if p <= 0 {
		return "MUTED"
	}
	return fmt.Sprintf("%d%%", p)
}
