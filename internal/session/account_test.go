package session

import (
	"encoding/json"
	"image"
	"image/color"
	"testing"

	"github.com/datf/p2p-chat-native-client/internal/store"
	"github.com/datf/p2p-chat-native-client/internal/vault"
)

func TestResizeAvatarForProtocol_Enforces64KBCap(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 512, 384))
	for y := 0; y < 384; y++ {
		for x := 0; x < 512; x++ {
			img.Set(x, y, color.RGBA{R: uint8(x % 256), G: uint8(y % 256), B: 120, A: 255})
		}
	}
	mime, data, err := ResizeAvatarForProtocol(img)
	if err != nil {
		t.Fatalf("ResizeAvatarForProtocol: %v", err)
	}
	if mime != "image/png" && mime != "image/jpeg" {
		t.Fatalf("unexpected mime: %s", mime)
	}
	if len(data) == 0 || len(data) > MaxAvatarBytes {
		t.Fatalf("expected 1..%d bytes, got %d", MaxAvatarBytes, len(data))
	}
}

func TestDeduplicatePeersByMaster_CollapsesMultiDeviceLeaves(t *testing.T) {
	peers := []store.PeerInfo{
		{Address: "sess-a1", MasterPub: "master-a", IsClaimed: true, IsDirect: true, HasAudio: true},
		{Address: "sess-a2", MasterPub: "master-a", IsClaimed: true, HasVideo: true},
		{Address: "sess-b1", IsClaimed: false},
	}
	unified := DeduplicatePeersByMaster(peers)
	if len(unified) != 2 {
		t.Fatalf("expected 2 unified peers, got %d", len(unified))
	}
	if unified[0].DeviceCount != 2 || len(unified[0].SessionAddrs) != 2 || !unified[0].HasAudio || !unified[0].HasVideo {
		t.Fatalf("expected merged multi-device peer A, got %+v", unified[0])
	}
	if unified[1].Address != "sess-b1" || unified[1].DeviceCount != 1 {
		t.Fatalf("expected ephemeral peer B unchanged, got %+v", unified[1])
	}
}

func TestAccountManager_MultiAccountSwitchAndVaultLock(t *testing.T) {
	vs, err := vault.NewStore(t.TempDir(), vault.NewMemoryKeyring())
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	if err := vs.Save(&vault.Payload{
		ActiveAccountID: "master-1",
		Accounts: map[string]json.RawMessage{
			"master-1": json.RawMessage(`{"master_pub":"master-1","device_label":"Workstation"}`),
			"master-2": json.RawMessage(`{"master_pub":"master-2","device_label":"Laptop"}`),
		},
	}, vault.LockNone, ""); err != nil {
		t.Fatalf("Save: %v", err)
	}

	am, err := NewAccountManager(nil, vs)
	if err != nil {
		t.Fatalf("NewAccountManager: %v", err)
	}
	locked, err := am.LoadStartupIdentity()
	if err != nil || locked {
		t.Fatalf("LoadStartupIdentity: locked=%v err=%v", locked, err)
	}
	if am.ActiveAccountID() != "master-1" || len(am.Accounts()) != 2 {
		t.Fatalf("unexpected startup accounts: active=%s count=%d", am.ActiveAccountID(), len(am.Accounts()))
	}

	if err := am.SwitchAccount("master-2"); err != nil {
		t.Fatalf("SwitchAccount master-2: %v", err)
	}
	if am.ActiveAccountID() != "master-2" {
		t.Fatalf("expected active master-2, got %s", am.ActiveAccountID())
	}

	// Switch back to Ephemeral
	if err := am.SwitchAccount(""); err != nil {
		t.Fatalf("SwitchAccount ephemeral: %v", err)
	}
	if am.ActiveAccountID() != "" {
		t.Fatalf("expected empty active account for Ephemeral, got %s", am.ActiveAccountID())
	}
}
