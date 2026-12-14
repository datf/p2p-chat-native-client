package session

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/jpeg"
	"image/png"
	"reflect"

	cot "github.com/datf/cotilla-protocol/pkg/cotilla"
	"github.com/datf/p2p-chat-native-client/internal/store"
	"github.com/nfnt/resize"
)

const (
	MaxAvatarBytes  = 65536
	AvatarDimension = 256
)

// ErrProtocolUpgradeRequired is returned when running standalone against cotilla-protocol v0.0.9
// without the v0.0.10 master-key methods active (GOWORK=tools/fyne.work activates full methods).
var ErrProtocolUpgradeRequired = errors.New("cotilla-protocol v0.0.10+ required for master account operations")

type masterNodeCompat interface {
	MasterAddress() string
	UnloadAccount()
	RejectPairingRequest(token string) error
	ApprovePairingRequest(token string) error
	RotateChannelSessionKey(channelID string) error
}

// ResizeAvatarForProtocol center-crops and resizes img to 256x256 and encodes it <= 64 KB.
func ResizeAvatarForProtocol(img image.Image) (mime string, data []byte, err error) {
	if img == nil {
		return "", nil, errors.New("nil avatar image")
	}
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	side := w
	if h < side {
		side = h
	}
	if side <= 0 {
		return "", nil, errors.New("empty avatar image")
	}
	type subImager interface {
		SubImage(r image.Rectangle) image.Image
	}
	cropped := img
	if si, ok := img.(subImager); ok {
		x0 := b.Min.X + (w-side)/2
		y0 := b.Min.Y + (h-side)/2
		cropped = si.SubImage(image.Rect(x0, y0, x0+side, y0+side))
	}
	scaled := resize.Resize(AvatarDimension, AvatarDimension, cropped, resize.Lanczos3)

	// Try PNG first if compact, then JPEG step-down qualities
	var buf bytes.Buffer
	if err := png.Encode(&buf, scaled); err == nil && buf.Len() > 0 && buf.Len() <= MaxAvatarBytes {
		return "image/png", append([]byte(nil), buf.Bytes()...), nil
	}
	for _, q := range []int{85, 72, 58, 45} {
		buf.Reset()
		if err := jpeg.Encode(&buf, scaled, &jpeg.Options{Quality: q}); err == nil && buf.Len() > 0 && buf.Len() <= MaxAvatarBytes {
			return "image/jpeg", append([]byte(nil), buf.Bytes()...), nil
		}
	}
	return "", nil, fmt.Errorf("could not compress avatar under %d bytes", MaxAvatarBytes)
}

// callNodeJSONMethod invokes a v0.0.10+ method on node returning either (T), (T, error), or (error),
// returning the JSON-marshaled primary result (or nil if none).
func callNodeJSONMethod(node any, method string, args ...any) (json.RawMessage, error) {
	if node == nil {
		return nil, errors.New("no active node")
	}
	mv := reflect.ValueOf(node).MethodByName(method)
	if !mv.IsValid() {
		return nil, ErrProtocolUpgradeRequired
	}
	in := make([]reflect.Value, len(args))
	for i, a := range args {
		in[i] = reflect.ValueOf(a)
	}
	out := mv.Call(in)
	if len(out) == 0 {
		return nil, nil
	}
	errType := reflect.TypeOf((*error)(nil)).Elem()
	last := out[len(out)-1]
	if last.Type().Implements(errType) {
		if !last.IsNil() {
			return nil, last.Interface().(error)
		}
		out = out[:len(out)-1]
	}
	if len(out) == 0 {
		return nil, nil
	}
	return json.Marshal(out[0].Interface())
}

// invokeNodeMethodJSON calls an optional v0.0.10+ method on node via reflection so standalone builds
// pinned to v0.0.9 compile cleanly while GOWORK builds execute the real protocol method.
func invokeNodeMethodJSON(node any, method string, args ...any) ([]json.RawMessage, error) {
	if node == nil {
		return nil, errors.New("no active node")
	}
	mv := reflect.ValueOf(node).MethodByName(method)
	if !mv.IsValid() {
		return nil, ErrProtocolUpgradeRequired
	}
	in := make([]reflect.Value, len(args))
	for i, a := range args {
		in[i] = reflect.ValueOf(a)
	}
	out := mv.Call(in)
	if len(out) > 0 {
		last := out[len(out)-1]
		if !last.IsNil() {
			if err, ok := last.Interface().(error); ok && err != nil {
				return nil, err
			}
		}
		out = out[:len(out)-1]
	}
	res := make([]json.RawMessage, len(out))
	for i, v := range out {
		raw, err := json.Marshal(v.Interface())
		if err != nil {
			return nil, err
		}
		res[i] = raw
	}
	return res, nil
}

// attachAccountHooks dynamically binds v0.0.10+ master-key/profile/pairing callbacks on cot.Hooks
// via reflect.MakeFunc so standalone builds against v0.0.9 compile cleanly while GOWORK builds
// execute all live protocol hooks.
func attachAccountHooks(hooks *cot.Hooks, state *store.AppState, acct *AccountManager) {
	if hooks == nil {
		return
	}
	hv := reflect.ValueOf(hooks).Elem()
	bind := func(field string, handler func(args []reflect.Value)) {
		f := hv.FieldByName(field)
		if !f.IsValid() || !f.CanSet() || f.Kind() != reflect.Func {
			return
		}
		fn := reflect.MakeFunc(f.Type(), func(in []reflect.Value) []reflect.Value {
			handler(in)
			return nil
		})
		f.Set(fn)
	}

	bind("OnGroupProperties", func(in []reflect.Value) {
		if len(in) < 2 || state == nil {
			return
		}
		roomID, _ := in[0].Interface().(string)
		raw, err := json.Marshal(in[1].Interface())
		if err != nil {
			return
		}
		var gp struct {
			Name        string `json:"name"`
			Description string `json:"description"`
		}
		_ = json.Unmarshal(raw, &gp)
		state.SetMainRoomProperties(roomID, gp.Name, gp.Description)
		state.PushToast("Updated room properties", false)
	})

	bind("OnUserProfile", func(in []reflect.Value) {
		if len(in) < 2 || state == nil {
			return
		}
		roomID, _ := in[0].Interface().(string)
		raw, err := json.Marshal(in[1].Interface())
		if err != nil {
			return
		}
		var prof struct {
			MasterPub   string `json:"master_pub"`
			SessionPub  string `json:"session_pub"`
			DisplayName string `json:"display_name"`
			Status      string `json:"status"`
			AvatarHash  string `json:"avatar_hash"`
		}
		if err := json.Unmarshal(raw, &prof); err != nil {
			return
		}
		transportPub := ""
		if acct != nil && acct.mgr != nil {
			if n := acct.mgr.Node(); n != nil {
				if rt, ok := any(n).(interface{ ResolvePeerTransport(string, string) string }); ok {
					transportPub = rt.ResolvePeerTransport(roomID, prof.SessionPub)
					if transportPub == "" && prof.MasterPub != "" {
						transportPub = rt.ResolvePeerTransport(roomID, prof.MasterPub)
					}
				}
			}
		}
		state.SetPeerProfile(store.UserProfileInfo{
			SessionPub:  prof.SessionPub,
			MasterPub:   prof.MasterPub,
			DisplayName: prof.DisplayName,
			Status:      prof.Status,
			AvatarHash:  prof.AvatarHash,
		}, transportPub)
		if prof.AvatarHash != "" && !state.HasAvatarBytes(prof.AvatarHash) && acct != nil && acct.mgr != nil {
			if n := acct.mgr.Node(); n != nil {
				if _, data, ok := n.GetAvatar(prof.AvatarHash); ok && len(data) > 0 {
					state.SetAvatarBytes(prof.AvatarHash, data)
				} else {
					rid := roomID
					h := prof.AvatarHash
					go func() { _ = n.RequestAvatar(rid, h) }()
				}
			}
		}
	})

	bind("OnAvatarReady", func(in []reflect.Value) {
		if len(in) < 3 || state == nil {
			return
		}
		hash, _ := in[0].Interface().(string)
		data, _ := in[2].Interface().([]byte)
		if hash != "" && len(data) > 0 {
			state.SetAvatarBytes(hash, data)
		}
	})

	bind("OnPairingRequest", func(in []reflect.Value) {
		if len(in) < 2 || acct == nil {
			return
		}
		raw, err := json.Marshal(in[0].Interface())
		if err != nil {
			return
		}
		var req struct {
			Token          string `json:"token"`
			NewDeviceLabel string `json:"new_device_label"`
		}
		if err := json.Unmarshal(raw, &req); err != nil || req.Token == "" {
			return
		}
		sas, _ := in[1].Interface().(string)
		acct.SetPendingPairing(req.Token, req.NewDeviceLabel, sas)
		if state != nil {
			state.PushToast("Incoming device pairing request: SAS "+sas, false)
		}
	})

	bind("OnPairingComplete", func(in []reflect.Value) {
		if len(in) < 1 || acct == nil {
			return
		}
		raw, err := json.Marshal(in[0].Interface())
		if err != nil {
			return
		}
		_ = acct.UpsertAccountJSON(raw, true)
		acct.hydrateActiveDMsAndProfile()
		if state != nil {
			state.PushToast("Device paired and account synced!", false)
		}
	})

	bind("OnAccountSyncUpdate", func(in []reflect.Value) {
		if len(in) < 1 || acct == nil {
			return
		}
		raw, err := json.Marshal(in[0].Interface())
		if err != nil {
			return
		}
		_ = acct.UpsertAccountJSON(raw, false)
		acct.hydrateActiveDMsAndProfile()
	})

	bind("OnDeviceRevoked", func(in []reflect.Value) {
		if state != nil {
			state.PushToast("A paired device was revoked", false)
		}
	})
}
