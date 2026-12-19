package session

import (
	"encoding/json"
	"errors"
	"image"
	"os"
	"sync"

	cot "github.com/datf/cotilla-protocol/pkg/cotilla"
	"github.com/datf/p2p-chat-native-client/internal/store"
	"github.com/datf/p2p-chat-native-client/internal/vault"
)

// AccountSummary is a UI-friendly projection of a stored multi-account vault entry.
type AccountSummary struct {
	MasterPub   string `json:"master_pub"`
	DisplayName string `json:"display_name"`
	DeviceLabel string `json:"device_label"`
	Active      bool   `json:"active"`
}

// KnownDeviceSummary describes a paired device stored in the active account.
type KnownDeviceSummary struct {
	DeviceID      string
	DeviceSignPub string
	Label         string
	IsCurrent     bool
}

// PendingPairingInfo holds an incoming pairing approval request for the UI.
type PendingPairingInfo struct {
	Token       string
	DeviceLabel string
	SASCode     string
}

// AccountManager manages the local encrypted multi-account vault and coordinates account switching.
type AccountManager struct {
	mu             sync.RWMutex
	mgr            *Manager
	vault          *vault.Store
	payload        *vault.Payload
	locked         bool
	pendingPairing *PendingPairingInfo
	onPairingReq   func(PendingPairingInfo)
}

// NewAccountManager initializes an AccountManager backed by vaultStore (or default OS keyring store).
func NewAccountManager(mgr *Manager, vaultStore *vault.Store) (*AccountManager, error) {
	if vaultStore == nil {
		var err error
		vaultStore, err = vault.NewStore("", nil)
		if err != nil {
			return nil, err
		}
	}
	return &AccountManager{
		mgr:     mgr,
		vault:   vaultStore,
		payload: &vault.Payload{Accounts: make(map[string]json.RawMessage)},
	}, nil
}

// LoadStartupIdentity checks the vault on launch; empty vault starts Ephemeral, locked vault signals unlock.
func (a *AccountManager) LoadStartupIdentity() (locked bool, err error) {
	exists, mode, err := a.vault.ReadLockMode()
	if err != nil {
		return false, err
	}
	if !exists {
		return false, nil
	}
	if mode == vault.LockPassphrase {
		a.mu.Lock()
		a.locked = true
		a.mu.Unlock()
		return true, nil
	}
	p, err := a.vault.Open("")
	if err != nil {
		if errors.Is(err, vault.ErrVaultLocked) || errors.Is(err, vault.ErrKeyringUnavailable) {
			a.mu.Lock()
			a.locked = true
			a.mu.Unlock()
			return true, nil
		}
		return false, err
	}
	a.mu.Lock()
	a.payload = p
	a.locked = false
	a.mu.Unlock()
	a.ApplyActiveAccountToNode()
	return false, nil
}

// UnlockVault decrypts a passphrase-locked vault.
func (a *AccountManager) UnlockVault(passphrase string) error {
	p, err := a.vault.Open(passphrase)
	if err != nil {
		return err
	}
	a.mu.Lock()
	a.payload = p
	a.locked = false
	a.mu.Unlock()
	a.ApplyActiveAccountToNode()
	return nil
}

// ApplyActiveAccountToNode loads the active claimed account (if any) into the live cot.Node,
// sets the local display name in AppState, and hydrates all non-tombstoned SavedDMs.
func (a *AccountManager) ApplyActiveAccountToNode() {
	if a.mgr == nil {
		return
	}
	a.mu.RLock()
	var activeID string
	var raw json.RawMessage
	if a.payload != nil && a.payload.ActiveAccountID != "" {
		activeID = a.payload.ActiveAccountID
		raw = a.payload.Accounts[activeID]
	}
	a.mu.RUnlock()

	if activeID == "" || len(raw) == 0 {
		a.mgr.state.ClearSelfProfile()
		return
	}
	var acct cot.StoredAccount
	if err := json.Unmarshal(raw, &acct); err != nil {
		return
	}
	a.mgr.LoadStoredAccount(&acct)
}

// hydrateActiveDMsAndProfile refreshes local display name and SavedDMs from the active vault entry
// without reloading the full account on an already-synced node.
func (a *AccountManager) hydrateActiveDMsAndProfile() {
	if a.mgr == nil {
		return
	}
	a.mu.RLock()
	var raw json.RawMessage
	if a.payload != nil && a.payload.ActiveAccountID != "" {
		raw = a.payload.Accounts[a.payload.ActiveAccountID]
	}
	a.mu.RUnlock()
	if len(raw) == 0 {
		return
	}
	var acct cot.StoredAccount
	if err := json.Unmarshal(raw, &acct); err != nil {
		return
	}
	if acct.Profile != nil {
		if acct.Profile.DisplayName != "" {
			a.mgr.state.SetSelfProfile(acct.Profile.DisplayName, "")
		}
		if acct.MasterPub != "" {
			a.mgr.state.SetPeerProfile(store.UserProfileInfo{
				MasterPub:   acct.MasterPub,
				DisplayName: acct.Profile.DisplayName,
				Status:      acct.Profile.Status,
				AvatarHash:  acct.Profile.AvatarHash,
			}, "")
		}
		if acct.Profile.AvatarHash != "" && len(acct.AvatarBytes) > 0 {
			a.mgr.state.SetAvatarBytes(acct.Profile.AvatarHash, acct.AvatarBytes)
		}
	}
	a.mgr.hydrateSavedDMs(&acct)
	for _, r := range acct.SavedRooms {
		if r.RoomID == "" || r.BootstrapKey == "" {
			continue
		}
		if r.RemovedAt > 0 && r.RemovedAt >= r.JoinedAt {
			continue
		}
		name := ""
		if r.GroupProps != nil {
			name = r.GroupProps.Name
		}
		a.mgr.state.AddRecentRoom(store.RecentRoom{
			RoomID:       r.RoomID,
			BootstrapKey: r.BootstrapKey,
			Name:         name,
			JoinedAt:     r.JoinedAt,
		})
	}
}

// IsLocked reports whether the vault requires passphrase unlock.
func (a *AccountManager) IsLocked() bool {
	a.mu.RLock()
	defer a.mu.RUnlock()
	return a.locked
}

// LockMode returns the current vault lock mode.
func (a *AccountManager) LockMode() vault.LockMode {
	return a.vault.LockMode()
}

// SetVaultLockMode re-encrypts the vault under mode ("none" or "passphrase").
func (a *AccountManager) SetVaultLockMode(mode vault.LockMode, passphrase string) error {
	a.mu.Lock()
	p := a.payload
	a.mu.Unlock()
	return a.vault.Save(p, mode, passphrase)
}

// ActiveAccountID returns the active MasterPub, or "" if Ephemeral.
func (a *AccountManager) ActiveAccountID() string {
	a.mu.RLock()
	defer a.mu.RUnlock()
	if a.payload == nil {
		return ""
	}
	return a.payload.ActiveAccountID
}

// Accounts lists all stored claimed accounts in the vault.
func (a *AccountManager) Accounts() []AccountSummary {
	a.mu.RLock()
	defer a.mu.RUnlock()
	if a.payload == nil {
		return nil
	}
	out := make([]AccountSummary, 0, len(a.payload.Accounts))
	for masterPub, raw := range a.payload.Accounts {
		var meta struct {
			DeviceLabel string `json:"device_label"`
			Profile     struct {
				DisplayName string `json:"display_name"`
			} `json:"profile"`
		}
		_ = json.Unmarshal(raw, &meta)
		name := meta.Profile.DisplayName
		if name == "" {
			name = meta.DeviceLabel
		}
		if name == "" && len(masterPub) >= 10 {
			name = masterPub[:10]
		}
		out = append(out, AccountSummary{
			MasterPub:   masterPub,
			DisplayName: name,
			DeviceLabel: meta.DeviceLabel,
			Active:      masterPub == a.payload.ActiveAccountID,
		})
	}
	return out
}

// SetOnPairingRequest registers a UI callback fired when a new device requests pairing.
func (a *AccountManager) SetOnPairingRequest(fn func(PendingPairingInfo)) {
	a.mu.Lock()
	a.onPairingReq = fn
	a.mu.Unlock()
}

// SetPendingPairing records an incoming pairing request and notifies the registered UI callback.
func (a *AccountManager) SetPendingPairing(token, deviceLabel, sas string) {
	info := PendingPairingInfo{Token: token, DeviceLabel: deviceLabel, SASCode: sas}
	a.mu.Lock()
	a.pendingPairing = &info
	cb := a.onPairingReq
	a.mu.Unlock()
	if cb != nil {
		cb(info)
	}
}

// ClearPendingPairing clears the pending pairing request.
func (a *AccountManager) ClearPendingPairing() {
	a.mu.Lock()
	a.pendingPairing = nil
	a.mu.Unlock()
}

// PendingPairing returns a copy of the current incoming pairing request, if any.
func (a *AccountManager) PendingPairing() *PendingPairingInfo {
	a.mu.RLock()
	defer a.mu.RUnlock()
	if a.pendingPairing == nil {
		return nil
	}
	cp := *a.pendingPairing
	return &cp
}

// UpsertAccountJSON stores or updates a serialized StoredAccount in the encrypted vault.
func (a *AccountManager) UpsertAccountJSON(raw json.RawMessage, makeActive bool) error {
	var meta struct {
		MasterPub string `json:"master_pub"`
	}
	if err := json.Unmarshal(raw, &meta); err != nil || meta.MasterPub == "" {
		return errors.New("invalid StoredAccount JSON")
	}
	a.mu.Lock()
	if a.payload == nil {
		a.payload = &vault.Payload{Accounts: make(map[string]json.RawMessage)}
	}
	if a.payload.Accounts == nil {
		a.payload.Accounts = make(map[string]json.RawMessage)
	}
	a.payload.Accounts[meta.MasterPub] = append(json.RawMessage(nil), raw...)
	if makeActive {
		a.payload.ActiveAccountID = meta.MasterPub
	}
	p := a.payload
	a.mu.Unlock()
	return a.vault.Save(p, a.vault.LockMode(), "")
}

// KnownDevices returns the paired devices recorded on the currently active claimed account.
func (a *AccountManager) KnownDevices() []KnownDeviceSummary {
	a.mu.RLock()
	defer a.mu.RUnlock()
	if a.payload == nil || a.payload.ActiveAccountID == "" {
		return nil
	}
	raw, ok := a.payload.Accounts[a.payload.ActiveAccountID]
	if !ok {
		return nil
	}
	var doc struct {
		DeviceCert struct {
			DeviceSignPub string `json:"device_sign_pub"`
		} `json:"device_cert"`
		KnownDevices map[string]struct {
			DeviceID      string `json:"device_id"`
			DeviceSignPub string `json:"device_sign_pub"`
			Label         string `json:"label"`
		} `json:"known_devices"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		return nil
	}
	out := make([]KnownDeviceSummary, 0, len(doc.KnownDevices))
	for pub, kd := range doc.KnownDevices {
		out = append(out, KnownDeviceSummary{
			DeviceID:      kd.DeviceID,
			DeviceSignPub: pub,
			Label:         kd.Label,
			IsCurrent:     pub == doc.DeviceCert.DeviceSignPub,
		})
	}
	return out
}

// RevokeDevice revokes a paired device and rotates the account's binary sync group.
func (a *AccountManager) RevokeDevice(deviceSignPub, reason string) error {
	if a.mgr == nil || a.mgr.Node() == nil {
		return errors.New("no active session node")
	}
	_, err := invokeNodeMethodJSON(a.mgr.Node(), "RevokeDevice", deviceSignPub, reason)
	return err
}

// ApprovePairing approves a pending pairing request by token.
func (a *AccountManager) ApprovePairing(token string) error {
	if a.mgr == nil || a.mgr.Node() == nil {
		return errors.New("no active session node")
	}
	if mc, ok := any(a.mgr.Node()).(masterNodeCompat); ok {
		return mc.ApprovePairingRequest(token)
	}
	return ErrProtocolUpgradeRequired
}

// RejectPairing rejects a pending pairing request by token.
func (a *AccountManager) RejectPairing(token string) error {
	if a.mgr == nil || a.mgr.Node() == nil {
		return errors.New("no active session node")
	}
	if mc, ok := any(a.mgr.Node()).(masterNodeCompat); ok {
		return mc.RejectPairingRequest(token)
	}
	return ErrProtocolUpgradeRequired
}

// SwitchAccount cleanly tears down the active session, zeroizes secrets, generates a fresh overlay identity,
// and activates masterPubOrEmpty ("" = Ephemeral).
func (a *AccountManager) SwitchAccount(masterPubOrEmpty string) error {
	if a.mgr != nil {
		if n := a.mgr.Node(); n != nil {
			if mc, ok := any(n).(masterNodeCompat); ok {
				mc.UnloadAccount()
			}
		}
		_ = a.mgr.LeaveRoom()
		_, _ = a.mgr.GenerateIdentity()
	}

	a.mu.Lock()
	if a.payload == nil {
		a.payload = &vault.Payload{Accounts: make(map[string]json.RawMessage)}
	}
	if masterPubOrEmpty != "" {
		if _, ok := a.payload.Accounts[masterPubOrEmpty]; !ok {
			a.mu.Unlock()
			return errors.New("account not found in vault")
		}
	}
	a.payload.ActiveAccountID = masterPubOrEmpty
	p := a.payload
	a.mu.Unlock()

	if err := a.vault.Save(p, a.vault.LockMode(), ""); err != nil {
		return err
	}
	a.ApplyActiveAccountToNode()
	return nil
}

// ClaimCurrentSession upgrades the active ephemeral session to a persistent claimed Master account.
func (a *AccountManager) ClaimCurrentSession(deviceLabel, displayName string) (mnemonic string, err error) {
	if deviceLabel == "" {
		if host, hErr := os.Hostname(); hErr == nil && host != "" {
			deviceLabel = host
		} else {
			deviceLabel = "Native Desktop"
		}
	}
	if a.mgr == nil || a.mgr.Node() == nil {
		return "", errors.New("no active session node")
	}
	outs, err := invokeNodeMethodJSON(a.mgr.Node(), "ClaimCurrentSession", deviceLabel, displayName)
	if err != nil {
		return "", err
	}
	if len(outs) < 2 {
		return "", errors.New("unexpected ClaimCurrentSession return values")
	}
	_ = json.Unmarshal(outs[0], &mnemonic)
	var acctMeta struct {
		MasterPub string `json:"master_pub"`
	}
	if err := json.Unmarshal(outs[1], &acctMeta); err != nil || acctMeta.MasterPub == "" {
		return "", errors.New("invalid StoredAccount returned from ClaimCurrentSession")
	}

	a.mu.Lock()
	if a.payload == nil {
		a.payload = &vault.Payload{Accounts: make(map[string]json.RawMessage)}
	}
	a.payload.Accounts[acctMeta.MasterPub] = outs[1]
	a.payload.ActiveAccountID = acctMeta.MasterPub
	p := a.payload
	a.mu.Unlock()

	if err := a.vault.Save(p, a.vault.LockMode(), ""); err != nil {
		return "", err
	}
	if displayName != "" {
		a.mgr.state.SetSelfProfile(displayName, "")
	}
	return mnemonic, nil
}

// CreatePairingInvite generates a 5-minute single-use pairing URI for QR display.
func (a *AccountManager) CreatePairingInvite() (uri string, err error) {
	if a.mgr == nil || a.mgr.Node() == nil {
		return "", errors.New("no active session node")
	}
	outs, err := invokeNodeMethodJSON(a.mgr.Node(), "CreatePairingInvite")
	if err != nil {
		return "", err
	}
	if len(outs) < 2 {
		return "", errors.New("unexpected CreatePairingInvite return values")
	}
	_ = json.Unmarshal(outs[1], &uri)
	return uri, nil
}

// JoinWithPairingInvite joins an existing account's binary sync group via a scanned/pasted pairing URI.
func (a *AccountManager) JoinWithPairingInvite(uriOrJSON, deviceLabel string) (sasCode string, err error) {
	if a.mgr == nil {
		return "", errors.New("no active session manager")
	}
	if a.mgr.Node() == nil {
		if err := a.mgr.EnsureOverlayNode(); err != nil {
			return "", err
		}
	}
	outs, err := invokeNodeMethodJSON(a.mgr.Node(), "JoinWithPairingInvite", uriOrJSON, deviceLabel)
	if err != nil {
		return "", err
	}
	if len(outs) < 1 {
		return "", errors.New("unexpected JoinWithPairingInvite return values")
	}
	_ = json.Unmarshal(outs[0], &sasCode)
	return sasCode, nil
}

// UpdateProfile updates display name and status (status requires claimed account).
func (a *AccountManager) UpdateProfile(displayName, status string) error {
	if a.mgr == nil || a.mgr.Node() == nil {
		return errors.New("no active session node")
	}
	_, err := invokeNodeMethodJSON(a.mgr.Node(), "SetUserProfile", displayName, status)
	if err == nil && displayName != "" {
		a.mgr.state.SetSelfProfile(displayName, "")
	}
	return err
}

// UpdateAvatar resizes img to <=64KB and broadcasts it to active rooms and sync group.
func (a *AccountManager) UpdateAvatar(img image.Image) error {
	if a.mgr == nil || a.mgr.Node() == nil {
		return errors.New("no active session node")
	}
	mime, data, err := ResizeAvatarForProtocol(img)
	if err != nil {
		return err
	}
	outs, err := invokeNodeMethodJSON(a.mgr.Node(), "SetUserAvatar", mime, data)
	if err == nil && len(outs) > 0 {
		var prof struct {
			SessionPub  string `json:"session_pub"`
			MasterPub   string `json:"master_pub"`
			DisplayName string `json:"display_name"`
			AvatarHash  string `json:"avatar_hash"`
		}
		if json.Unmarshal(outs[0], &prof) == nil && prof.AvatarHash != "" {
			a.mgr.state.SetAvatarBytes(prof.AvatarHash, data)
			a.mgr.state.SetPeerProfile(store.UserProfileInfo{
				SessionPub:  prof.SessionPub,
				MasterPub:   prof.MasterPub,
				DisplayName: prof.DisplayName,
				AvatarHash:  prof.AvatarHash,
			}, "")
		}
	}
	return err
}

// UpdateGroupProperties publishes a creator-only Name/Description update for roomID.
func (a *AccountManager) UpdateGroupProperties(roomID, name, description string) error {
	if a.mgr == nil || a.mgr.Node() == nil {
		return errors.New("no active session node")
	}
	_, err := invokeNodeMethodJSON(a.mgr.Node(), "UpdateGroupProperties", roomID, name, description)
	return err
}

// DeduplicatePeersByMaster collapses multi-device MLS leaves sharing a MasterPub into a single PeerInfo.
func DeduplicatePeersByMaster(raw []store.PeerInfo) []store.PeerInfo {
	byKey := make(map[string]int, len(raw))
	out := make([]store.PeerInfo, 0, len(raw))
	for _, p := range raw {
		key := p.MasterPub
		if key == "" {
			key = p.Address
		}
		if idx, exists := byKey[key]; exists {
			cur := &out[idx]
			cur.DeviceCount++
			cur.SessionAddrs = append(cur.SessionAddrs, p.Address)
			cur.IsDirect = cur.IsDirect || p.IsDirect
			cur.InCall = cur.InCall || p.InCall
			cur.HasAudio = cur.HasAudio || p.HasAudio
			cur.HasVideo = cur.HasVideo || p.HasVideo
			cur.IsScreen = cur.IsScreen || p.IsScreen
			cur.IsSpeaking = cur.IsSpeaking || p.IsSpeaking
		} else {
			cp := p
			cp.DeviceCount = 1
			cp.SessionAddrs = []string{p.Address}
			byKey[key] = len(out)
			out = append(out, cp)
		}
	}
	return out
}
