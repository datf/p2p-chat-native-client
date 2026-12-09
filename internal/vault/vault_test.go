package vault

import (
	"encoding/json"
	"errors"
	"os"
	"testing"
)

func TestVaultStore_KeyringAndPassphraseModes(t *testing.T) {
	dir := t.TempDir()
	kr := NewMemoryKeyring()
	st, err := NewStore(dir, kr)
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}

	p := &Payload{
		ActiveAccountID: "master-1",
		Accounts: map[string]json.RawMessage{
			"master-1": json.RawMessage(`{"master_pub":"master-1","device_label":"Linux"}`),
		},
	}
	if err := st.Save(p, LockNone, ""); err != nil {
		t.Fatalf("Save LockNone: %v", err)
	}

	st2, err := NewStore(dir, kr)
	if err != nil {
		t.Fatalf("NewStore 2: %v", err)
	}
	loaded, err := st2.Open("")
	if err != nil {
		t.Fatalf("Open LockNone: %v", err)
	}
	if loaded.ActiveAccountID != "master-1" {
		t.Fatalf("expected master-1, got %q", loaded.ActiveAccountID)
	}

	// Switch to Argon2id passphrase lock
	if err := st2.Save(loaded, LockPassphrase, "ultra-secret-pass"); err != nil {
		t.Fatalf("Save LockPassphrase: %v", err)
	}
	st2.Lock()

	// Opening without passphrase must return ErrVaultLocked
	if _, err := st2.Open(""); !errors.Is(err, ErrVaultLocked) {
		t.Fatalf("expected ErrVaultLocked, got %v", err)
	}
	// Wrong passphrase must fail
	if _, err := st2.Open("wrong-pass"); err == nil {
		t.Fatal("expected wrong passphrase to fail")
	}
	// Correct passphrase succeeds
	dec, err := st2.Open("ultra-secret-pass")
	if err != nil {
		t.Fatalf("Open LockPassphrase: %v", err)
	}
	if dec.ActiveAccountID != "master-1" {
		t.Fatalf("expected master-1 after unlock, got %q", dec.ActiveAccountID)
	}

	// AAD tamper test: flip lock_mode in vault.enc on disk
	raw, err := os.ReadFile(st2.filePath())
	if err != nil {
		t.Fatalf("ReadFile: %v", err)
	}
	var env Envelope
	_ = json.Unmarshal(raw, &env)
	env.LockMode = LockNone
	tampered, _ := json.Marshal(&env)
	_ = os.WriteFile(st2.filePath(), tampered, 0o600)
	if _, err := decryptEnvelope(st2.key, &env); err == nil {
		t.Fatal("expected AAD tamper to fail decryption")
	}
}
