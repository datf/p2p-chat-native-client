package ui

import (
	"fmt"
	"math"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/layout"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"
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
	GetPeerGain    func(peerAddr string) float64
	OnSetPeerGain  func(peerAddr string, gain float64)
	OnToggleMute   func(peerAddr string) float64
	OnResetGain    func(peerAddr string)
	OnTogglePin    func(peerAddr string)
	OnSetFitMode   func(peerAddr string, mode VideoFitMode)
	OnStartDM      func(peerAddr string)
	OnPeerDetails  func(peer store.PeerInfo)
	OnEvictPeer    func(peer store.PeerInfo)
}

// ShowPeerContextPopUp renders a rich interactive popup with per-peer 0–200% volume slider,
// Pin/Unpin, Fit/Crop video display toggle, and discreet room management actions.
func ShowPeerContextPopUp(win fyne.Window, pos fyne.Position, target PeerContextMenuTarget, cb PeerContextMenuCallbacks) *widget.PopUp {
	if win == nil || win.Canvas() == nil {
		return nil
	}
	title := target.ShortAddr
	if title == "" {
		title = store.ShortAddr(target.PeerAddr)
	}
	if target.IsLocal {
		title += " (You)"
	}

	items := []fyne.CanvasObject{
		widget.NewLabelWithStyle(title, fyne.TextAlignLeading, fyne.TextStyle{Bold: true}),
	}
	if target.Subtitle != "" {
		sub := widget.NewLabel(target.Subtitle)
		sub.TextStyle = fyne.TextStyle{Italic: true}
		items = append(items, sub)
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

		var muteBtn *widget.Button
		slider := widget.NewSlider(0, 200)
		slider.Step = 1
		slider.Value = pct

		syncVolUI := func(val float64) {
			pctLbl.SetText(formatVolumePercent(val))
			if muteBtn != nil {
				if val <= 0 {
					muteBtn.SetIcon(theme.VolumeMuteIcon())
				} else {
					muteBtn.SetIcon(theme.VolumeUpIcon())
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

		muteIcon := theme.VolumeUpIcon()
		if pct <= 0 {
			muteIcon = theme.VolumeMuteIcon()
		}
		muteBtn = widget.NewButtonWithIcon("", muteIcon, func() {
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
		muteBtn.Importance = widget.LowImportance

		resetBtn := widget.NewButton("100%", func() {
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
		resetBtn.Importance = widget.LowImportance

		items = append(items,
			widget.NewSeparator(),
			container.NewHBox(widget.NewLabel("Volume"), layout.NewSpacer(), pctLbl),
			container.NewBorder(nil, nil, muteBtn, resetBtn, slider),
		)
	}

	// Call tile actions: Pin/Unpin and Fit/Crop.
	if target.InCallTile {
		if cb.OnTogglePin != nil {
			pinLabel := "Pin to Stage"
			if target.IsPinned {
				pinLabel = "Unpin from Stage"
			}
			pinBtn := widget.NewButtonWithIcon(pinLabel, theme.ViewFullScreenIcon(), func() {
				cb.OnTogglePin(target.PeerAddr)
				dismiss()
			})
			pinBtn.Alignment = widget.ButtonAlignLeading
			items = append(items, widget.NewSeparator(), pinBtn)
		}

		if target.HasVideo && cb.OnSetFitMode != nil {
			fitBtn := widget.NewButton("Fit to Screen", nil)
			cropBtn := widget.NewButton("Crop to Fill", nil)
			updateFitButtons := func(mode VideoFitMode) {
				if mode == VideoFitCover {
					fitBtn.Importance = widget.LowImportance
					cropBtn.Importance = widget.HighImportance
				} else {
					fitBtn.Importance = widget.HighImportance
					cropBtn.Importance = widget.LowImportance
				}
				fitBtn.Refresh()
				cropBtn.Refresh()
			}
			fitBtn.OnTapped = func() {
				cb.OnSetFitMode(target.PeerAddr, VideoFitContain)
				updateFitButtons(VideoFitContain)
			}
			cropBtn.OnTapped = func() {
				cb.OnSetFitMode(target.PeerAddr, VideoFitCover)
				updateFitButtons(VideoFitCover)
			}
			updateFitButtons(target.FitMode)
			items = append(items,
				widget.NewSeparator(),
				widget.NewLabel("Video Display"),
				container.NewGridWithColumns(2, fitBtn, cropBtn),
			)
		}
	}

	// Room actions (remote peers in room roster).
	if !target.IsLocal && target.PeerInfo != nil {
		peerCopy := *target.PeerInfo
		hasRoomActions := cb.OnStartDM != nil || cb.OnPeerDetails != nil || cb.OnEvictPeer != nil
		if hasRoomActions {
			items = append(items, widget.NewSeparator())
		}
		if cb.OnStartDM != nil {
			dmBtn := widget.NewButtonWithIcon("Direct Message", theme.MailComposeIcon(), func() {
				dismiss()
				cb.OnStartDM(peerCopy.Address)
			})
			dmBtn.Alignment = widget.ButtonAlignLeading
			items = append(items, dmBtn)
		}
		if cb.OnPeerDetails != nil {
			detBtn := widget.NewButtonWithIcon("Peer Details", theme.InfoIcon(), func() {
				dismiss()
				cb.OnPeerDetails(peerCopy)
			})
			detBtn.Alignment = widget.ButtonAlignLeading
			items = append(items, detBtn)
		}
		if cb.OnEvictPeer != nil {
			evictBtn := widget.NewButtonWithIcon("Evict Member", theme.DeleteIcon(), func() {
				dismiss()
				cb.OnEvictPeer(peerCopy)
			})
			evictBtn.Alignment = widget.ButtonAlignLeading
			evictBtn.Importance = widget.DangerImportance
			items = append(items, widget.NewSeparator(), evictBtn)
		}
	}

	content := container.NewPadded(container.NewVBox(items...))
	pop = widget.NewPopUp(content, win.Canvas())
	popSz := pop.MinSize()
	if popSz.Width < 240 {
		popSz.Width = 240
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
		return "Muted"
	}
	return fmt.Sprintf("%d%%", p)
}
