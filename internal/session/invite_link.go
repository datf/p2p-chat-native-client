package session

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"strings"

	cot "github.com/datf/cotilla-protocol/pkg/cotilla"
)

// BuildInviteHash encodes room coordinates and an optional signed ChannelInvite
// into the canonical Cotilla URL hash format used across web, Svelte, and native clients.
func BuildInviteHash(roomID, roomKey string, inv *cot.ChannelInvite) string {
	var b strings.Builder
	b.WriteString("#room=")
	b.WriteString(encodeHashParam(roomID))
	if roomKey != "" {
		b.WriteString("&key=")
		b.WriteString(encodeHashParam(roomKey))
	}
	if inv != nil {
		if inv.InviterPub != "" {
			b.WriteString("&inviter=")
			b.WriteString(encodeHashParam(inv.InviterPub))
		}
		if inv.EpochID > 0 {
			b.WriteString("&epoch=")
			b.WriteString(strconv.FormatInt(inv.EpochID, 10))
		}
		if inv.ExpiresAt > 0 {
			b.WriteString("&exp=")
			b.WriteString(strconv.FormatInt(inv.ExpiresAt, 10))
		}
		if inv.Signature != "" {
			b.WriteString("&sig=")
			b.WriteString(encodeHashParam(inv.Signature))
		}
		if inv.ParentInvite != nil {
			if raw, err := json.Marshal(inv.ParentInvite); err == nil {
				b.WriteString("&parent=")
				b.WriteString(encodeHashParam(base64.StdEncoding.EncodeToString(raw)))
			}
		}
	}
	return b.String()
}

// ParseInviteLink parses a full Cotilla URL, a #room=... hash fragment, or raw key=value pairs.
// Unlike url.ParseQuery, it preserves literal '+' characters inside base64 room keys and parent chains.
func ParseInviteLink(input string) (roomID, roomKey string, inv *cot.ChannelInvite, err error) {
	trimmed := strings.TrimSpace(input)
	if trimmed == "" {
		return "", "", nil, errors.New("empty invite link")
	}
	if idx := strings.IndexByte(trimmed, '#'); idx >= 0 {
		trimmed = trimmed[idx+1:]
	}
	params := parseHashParams(trimmed)
	roomID = strings.TrimSpace(params["room"])
	roomKey = strings.TrimSpace(params["key"])
	if roomID == "" || roomKey == "" {
		return "", "", nil, errors.New("invite link must include room and key parameters")
	}
	if _, err := cot.ParseRoomKey(roomKey); err != nil {
		return "", "", nil, fmt.Errorf("invalid room key in invite: %w", err)
	}

	inviter := strings.TrimSpace(params["inviter"])
	sig := strings.TrimSpace(params["sig"])
	if inviter != "" && sig != "" {
		inv = &cot.ChannelInvite{
			RoomID:     roomID,
			InviterPub: inviter,
			RoomKey:    roomKey,
			Signature:  sig,
		}
		if ep, err := strconv.ParseInt(params["epoch"], 10, 64); err == nil {
			inv.EpochID = ep
		}
		if exp, err := strconv.ParseInt(params["exp"], 10, 64); err == nil {
			inv.ExpiresAt = exp
		}
		if parentB64 := strings.TrimSpace(params["parent"]); parentB64 != "" {
			parent, err := decodeParentInvite(parentB64)
			if err != nil {
				return "", "", nil, fmt.Errorf("invalid parent invite chain: %w", err)
			}
			inv.ParentInvite = parent
		}
	}
	return roomID, roomKey, inv, nil
}

func encodeHashParam(v string) string {
	// PathEscape preserves base64 '+' safely when decoded with PathUnescape,
	// and avoids turning spaces/pluses into form-encoded '+'.
	escaped := url.PathEscape(v)
	return strings.ReplaceAll(escaped, "&", "%26")
}

func parseHashParams(raw string) map[string]string {
	out := make(map[string]string)
	for _, part := range strings.Split(raw, "&") {
		if part == "" {
			continue
		}
		k, v, ok := strings.Cut(part, "=")
		if !ok {
			continue
		}
		if dec, err := url.PathUnescape(v); err == nil {
			v = dec
		}
		out[strings.TrimSpace(k)] = v
	}
	return out
}

func decodeParentInvite(b64 string) (*cot.ChannelInvite, error) {
	raw, err := base64.StdEncoding.DecodeString(b64)
	if err != nil {
		raw, err = base64.URLEncoding.DecodeString(b64)
	}
	if err != nil {
		raw, err = base64.RawURLEncoding.DecodeString(b64)
	}
	if err != nil {
		return nil, err
	}
	var parent cot.ChannelInvite
	if err := json.Unmarshal(raw, &parent); err != nil {
		return nil, err
	}
	return &parent, nil
}
