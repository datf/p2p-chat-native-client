package ui

import (
	"fmt"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/layout"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"
	"github.com/datf/p2p-chat-native-client/internal/store"
)

// MediaStageCallbacks groups call control actions on the media stage.
type MediaStageCallbacks struct {
	OnToggleMic    func()
	OnToggleCam    func()
	OnToggleScreen func()
	OnLeaveCall    func()
}

// MediaStageView renders the SFrame-encrypted A/V call participant grid and media controls.
type MediaStageView struct {
	Root       fyne.CanvasObject
	Grid       *fyne.Container
	MicBtn     *widget.Button
	CamBtn     *widget.Button
	ScreenBtn  *widget.Button
	LeaveBtn   *widget.Button
	EpochLabel *widget.Label
	ScopeLabel *widget.Label
	tiles      map[string]*CallTile
}

// NewMediaStageView builds the A/V stage bound to store.AppState call bindings.
func NewMediaStageView(state *store.AppState, cb MediaStageCallbacks) *MediaStageView {
	v := &MediaStageView{
		Grid:  container.NewGridWrap(fyne.NewSize(210, 155)),
		tiles: make(map[string]*CallTile),
	}

	v.ScopeLabel = widget.NewLabelWithStyle("SFrame E2EE Call", fyne.TextAlignLeading, fyne.TextStyle{Bold: true})
	v.EpochLabel = widget.NewLabel("Epoch 0")
	durLabel := widget.NewLabelWithData(state.CallDuration)

	v.MicBtn = widget.NewButtonWithIcon("Mic", theme.VolumeUpIcon(), cb.OnToggleMic)
	v.CamBtn = widget.NewButtonWithIcon("Cam", theme.MediaVideoIcon(), cb.OnToggleCam)
	v.ScreenBtn = widget.NewButtonWithIcon("Screen", theme.ComputerIcon(), cb.OnToggleScreen)
	v.LeaveBtn = widget.NewButtonWithIcon("Hang Up", theme.MediaStopIcon(), cb.OnLeaveCall)
	v.LeaveBtn.Importance = widget.DangerImportance

	header := container.NewHBox(v.ScopeLabel, v.EpochLabel, layout.NewSpacer(), durLabel)
	controls := container.NewHBox(layout.NewSpacer(), v.MicBtn, v.CamBtn, v.ScreenBtn, v.LeaveBtn, layout.NewSpacer())

	v.Root = container.NewBorder(
		container.NewVBox(header, widget.NewSeparator()),
		container.NewVBox(widget.NewSeparator(), controls),
		nil, nil,
		container.NewScroll(v.Grid),
	)
	return v
}

// RefreshParticipants updates the call stage tiles without recreating unchanged tiles.
func (v *MediaStageView) RefreshParticipants(participants []store.CallParticipant) {
	seen := make(map[string]bool, len(participants))
	objs := make([]fyne.CanvasObject, 0, len(participants))
	for _, p := range participants {
		seen[p.PeerAddr] = true
		tile, ok := v.tiles[p.PeerAddr]
		if !ok {
			tile = NewCallTile(p)
			v.tiles[p.PeerAddr] = tile
		} else {
			tile.SetParticipant(p)
		}
		objs = append(objs, tile)
	}
	for addr := range v.tiles {
		if !seen[addr] {
			delete(v.tiles, addr)
		}
	}
	v.Grid.Objects = objs
	v.Grid.Refresh()
}

// UpdateControls refreshes button importance and call scope badges.
func (v *MediaStageView) UpdateControls(isDM bool, epoch int, mic, cam, screen bool) {
	if isDM {
		v.ScopeLabel.SetText("1:1 DM SFrame Call")
	} else {
		v.ScopeLabel.SetText("Group SFrame Call")
	}
	v.EpochLabel.SetText(fmt.Sprintf("SFrame Epoch %d", epoch))
	setToggleStyle(v.MicBtn, mic, "Mic On", "Mic Muted")
	setToggleStyle(v.CamBtn, cam, "Cam On", "Cam Off")
	setToggleStyle(v.ScreenBtn, screen, "Sharing", "Screen")
}

func setToggleStyle(btn *widget.Button, active bool, onText, offText string) {
	if active {
		btn.SetText(onText)
		btn.Importance = widget.HighImportance
	} else {
		btn.SetText(offText)
		btn.Importance = widget.MediumImportance
	}
}
