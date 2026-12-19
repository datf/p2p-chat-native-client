package control

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	_ "image/jpeg"
	_ "image/png"
	"net/http"

	cot "github.com/datf/cotilla-protocol/pkg/cotilla"
)

func (s *Server) handleCallOptions(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Audio  *bool `json:"audio"`
		Video  *bool `json:"video"`
		Screen *bool `json:"screen"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	curAudio, _ := s.state.MicEnabled.Get()
	curVideo, _ := s.state.CamEnabled.Get()
	curScreen, _ := s.state.ScreenEnabled.Get()
	opts := cot.CallOptions{
		Audio:  curAudio,
		Video:  curVideo,
		Screen: curScreen,
	}
	if body.Audio != nil {
		opts.Audio = *body.Audio
	}
	if body.Video != nil {
		opts.Video = *body.Video
	}
	if body.Screen != nil {
		opts.Screen = *body.Screen
	}
	if err := s.mgr.SetCallOptions(opts); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeJSON(w, map[string]any{
		"status": "updated",
		"audio":  opts.Audio,
		"video":  opts.Video,
		"screen": opts.Screen,
	})
}

func (s *Server) handleAccountClaim(w http.ResponseWriter, r *http.Request) {
	acct := s.mgr.AccountManager()
	if acct == nil {
		http.Error(w, "account manager unavailable", http.StatusInternalServerError)
		return
	}
	var body struct {
		DeviceLabel string `json:"device_label"`
		DisplayName string `json:"display_name"`
	}
	_ = decodeOptionalJSON(r, &body)
	if body.DeviceLabel == "" {
		body.DeviceLabel = s.name
	}
	mnemonic, err := acct.ClaimCurrentSession(body.DeviceLabel, body.DisplayName)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeJSON(w, map[string]any{
		"status":     "claimed",
		"master_pub": acct.ActiveAccountID(),
		"mnemonic":   mnemonic,
	})
}

func (s *Server) handleAccountProfile(w http.ResponseWriter, r *http.Request) {
	acct := s.mgr.AccountManager()
	if acct == nil {
		http.Error(w, "account manager unavailable", http.StatusInternalServerError)
		return
	}
	var body struct {
		DisplayName string `json:"display_name"`
		Status      string `json:"status"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if err := acct.UpdateProfile(body.DisplayName, body.Status); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeJSON(w, map[string]any{
		"status":       "updated",
		"display_name": body.DisplayName,
	})
}

func (s *Server) handleAccountAvatar(w http.ResponseWriter, r *http.Request) {
	acct := s.mgr.AccountManager()
	if acct == nil {
		http.Error(w, "account manager unavailable", http.StatusInternalServerError)
		return
	}
	var body struct {
		PNGBase64 string `json:"png_base64"`
		Color     string `json:"color"`
	}
	_ = decodeOptionalJSON(r, &body)

	var img image.Image
	if body.PNGBase64 != "" {
		raw, err := base64.StdEncoding.DecodeString(body.PNGBase64)
		if err != nil {
			http.Error(w, "invalid png_base64: "+err.Error(), http.StatusBadRequest)
			return
		}
		decoded, _, err := image.Decode(bytes.NewReader(raw))
		if err != nil {
			http.Error(w, "decode image: "+err.Error(), http.StatusBadRequest)
			return
		}
		img = decoded
	} else {
		rgba := image.NewRGBA(image.Rect(0, 0, 64, 64))
		c := parseHexColor(body.Color)
		draw.Draw(rgba, rgba.Bounds(), &image.Uniform{C: c}, image.Point{}, draw.Src)
		img = rgba
	}
	if err := acct.UpdateAvatar(img); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	avatarHash := ""
	if node := s.mgr.Node(); node != nil {
		if profs := node.ChannelProfiles(s.mgr.RoomID()); len(profs) > 0 {
			master := acct.ActiveAccountID()
			selfSess := node.ChannelSessionAddress(s.mgr.RoomID())
			for _, p := range profs {
				if (master != "" && p.MasterPub == master) || p.SessionPub == selfSess {
					avatarHash = p.AvatarHash
					break
				}
			}
		}
	}
	writeJSON(w, map[string]any{
		"status":      "updated",
		"avatar_hash": avatarHash,
	})
}

func parseHexColor(s string) color.RGBA {
	var r, g, b uint8 = 0x4f, 0x46, 0xe5
	if len(s) == 7 && s[0] == '#' {
		_, _ = fmt.Sscanf(s, "#%02x%02x%02x", &r, &g, &b)
	}
	return color.RGBA{R: r, G: g, B: b, A: 0xff}
}

func (s *Server) handleAccountPairCreate(w http.ResponseWriter, r *http.Request) {
	acct := s.mgr.AccountManager()
	if acct == nil {
		http.Error(w, "account manager unavailable", http.StatusInternalServerError)
		return
	}
	uri, err := acct.CreatePairingInvite()
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeJSON(w, map[string]any{
		"status": "pairing_created",
		"uri":    uri,
	})
}

func (s *Server) handleAccountPairJoin(w http.ResponseWriter, r *http.Request) {
	acct := s.mgr.AccountManager()
	if acct == nil {
		http.Error(w, "account manager unavailable", http.StatusInternalServerError)
		return
	}
	var body struct {
		URI         string `json:"uri"`
		DeviceLabel string `json:"device_label"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if body.DeviceLabel == "" {
		body.DeviceLabel = s.name
	}
	sas, err := acct.JoinWithPairingInvite(body.URI, body.DeviceLabel)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeJSON(w, map[string]any{
		"status":   "pairing_requested",
		"sas_code": sas,
	})
}

func (s *Server) handleAccountPairApprove(w http.ResponseWriter, r *http.Request) {
	acct := s.mgr.AccountManager()
	if acct == nil {
		http.Error(w, "account manager unavailable", http.StatusInternalServerError)
		return
	}
	var body struct {
		Token string `json:"token"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if err := acct.ApprovePairing(body.Token); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeJSON(w, map[string]string{"status": "approved"})
}

func (s *Server) handleAccountStatus(w http.ResponseWriter, r *http.Request) {
	acct := s.mgr.AccountManager()
	activeID := ""
	var devices any
	var pendingPairing map[string]string
	if acct != nil {
		activeID = acct.ActiveAccountID()
		devices = acct.KnownDevices()
		if p := acct.PendingPairing(); p != nil {
			pendingPairing = map[string]string{
				"token":        p.Token,
				"device_label": p.DeviceLabel,
				"sas_code":     p.SASCode,
			}
		}
	}
	displayName := ""
	avatarHash := ""
	if activeID != "" {
		if pr, ok := s.state.PeerProfile("", activeID); ok {
			displayName = pr.DisplayName
			avatarHash = pr.AvatarHash
		}
	}
	writeJSON(w, map[string]any{
		"active_account_id": activeID,
		"display_name":      displayName,
		"avatar_hash":       avatarHash,
		"has_avatar":        avatarHash != "" && s.hasAvatar(avatarHash),
		"known_devices":     devices,
		"pending_pairing":   pendingPairing,
	})
}

func (s *Server) handleProfiles(w http.ResponseWriter, r *http.Request) {
	snap := s.state.ProfilesSnapshot()
	type profileDTO struct {
		Key         string `json:"key"`
		SessionPub  string `json:"session_pub,omitempty"`
		MasterPub   string `json:"master_pub,omitempty"`
		DisplayName string `json:"display_name,omitempty"`
		Status      string `json:"status,omitempty"`
		AvatarHash  string `json:"avatar_hash,omitempty"`
		HasAvatar   bool   `json:"has_avatar"`
	}
	out := make([]profileDTO, 0, len(snap))
	for k, p := range snap {
		out = append(out, profileDTO{
			Key:         k,
			SessionPub:  p.SessionPub,
			MasterPub:   p.MasterPub,
			DisplayName: p.DisplayName,
			Status:      p.Status,
			AvatarHash:  p.AvatarHash,
			HasAvatar:   p.AvatarHash != "" && s.hasAvatar(p.AvatarHash),
		})
	}
	writeJSON(w, out)
}

func (s *Server) hasAvatar(hash string) bool {
	if hash == "" {
		return false
	}
	if s.state.HasAvatarBytes(hash) {
		return true
	}
	if node := s.mgr.Node(); node != nil {
		if _, data, ok := node.GetAvatar(hash); ok && len(data) > 0 {
			s.state.SetAvatarBytes(hash, data)
			return true
		}
	}
	return false
}
