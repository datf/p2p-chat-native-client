package vault

import (
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"sync"

	"golang.org/x/crypto/argon2"
	"golang.org/x/crypto/chacha20poly1305"
)

var (
	// ErrKeyringUnavailable indicates no OS secret service is available (e.g., headless Linux/CI).
	ErrKeyringUnavailable = errors.New("vault: OS keyring unavailable")
	// ErrKeyNotFound indicates no wrapping key is stored yet in the OS keyring.
	ErrKeyNotFound = errors.New("vault: keyring entry not found")
	// ErrVaultLocked indicates the vault requires passphrase unlock before reading.
	ErrVaultLocked = errors.New("vault: passphrase required to unlock")
)

// LockMode matches cotilla.VaultLockMode.
type LockMode string

const (
	LockNone       LockMode = "none"
	LockPassphrase LockMode = "passphrase"

	vaultServiceName = "cotilla-vault"
	vaultKeyAccount  = "master-wrap-key"
	vaultFileName    = "vault.enc"
	vaultVersion     = 1
	argonTime        = 3
	argonMemKiB      = 64 * 1024
	argonThreads     = 2
)

// Keyring abstracts platform-native secret storage for the 32-byte vault wrapping key.
type Keyring interface {
	GetKey(service, account string) ([]byte, error)
	SetKey(service, account string, key []byte) error
	DeleteKey(service, account string) error
}

// Envelope is wire-compatible with cotilla.VaultEnvelope.
type Envelope struct {
	Version      int      `json:"v"`
	LockMode     LockMode `json:"lock_mode"`
	KDF          string   `json:"kdf,omitempty"`
	SaltB64      string   `json:"salt_b64,omitempty"`
	CredentialID string   `json:"credential_id,omitempty"`
	NonceB64     string   `json:"nonce_b64"`
	Ciphertext   []byte   `json:"ciphertext"`
}

// Payload holds multi-account JSON blobs and active account selection.
type Payload struct {
	ActiveAccountID string                     `json:"active_account_id,omitempty"`
	Accounts        map[string]json.RawMessage `json:"accounts,omitempty"`
}

func zeroize(b []byte) {
	for i := range b {
		b[i] = 0
	}
}

func envelopeAAD(env *Envelope) []byte {
	return []byte(fmt.Sprintf("cotilla-vault-v1|%d|%s|%s|%s|%s",
		env.Version, env.LockMode, env.KDF, env.SaltB64, env.CredentialID))
}

// DeriveKeyArgon2id derives a 32-byte key from passphrase and salt using Argon2id.
func DeriveKeyArgon2id(passphrase string, salt []byte) [32]byte {
	var out [32]byte
	dk := argon2.IDKey([]byte(passphrase), salt, argonTime, argonMemKiB, argonThreads, 32)
	copy(out[:], dk)
	zeroize(dk)
	return out
}

// Store manages encrypted multi-account persistence on disk with platform keystore or passphrase locking.
type Store struct {
	mu      sync.Mutex
	dir     string
	keyring Keyring
	key     [32]byte
	hasKey  bool
	mode    LockMode
	saltB64 string
	payload *Payload
}

// NewStore creates a vault Store at dir (defaulting to os.UserConfigDir()/cotilla) using keyring (defaulting to platform).
func NewStore(dir string, kr Keyring) (*Store, error) {
	if dir == "" {
		base, err := os.UserConfigDir()
		if err != nil {
			base = os.TempDir()
		}
		dir = filepath.Join(base, "cotilla")
	}
	if kr == nil {
		kr = defaultPlatformKeyring()
	}
	return &Store{
		dir:     dir,
		keyring: kr,
		mode:    LockNone,
		payload: &Payload{Accounts: make(map[string]json.RawMessage)},
	}, nil
}

func (s *Store) filePath() string { return filepath.Join(s.dir, vaultFileName) }

// Exists reports whether vault.enc exists on disk.
func (s *Store) Exists() bool {
	_, err := os.Stat(s.filePath())
	return err == nil
}

// LockMode returns the current vault lock mode.
func (s *Store) LockMode() LockMode {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.mode
}

// ReadLockMode inspects the unencrypted header of vault.enc without unlocking.
func (s *Store) ReadLockMode() (exists bool, mode LockMode, err error) {
	raw, err := os.ReadFile(s.filePath())
	if errors.Is(err, os.ErrNotExist) {
		return false, LockNone, nil
	}
	if err != nil {
		return false, LockNone, err
	}
	var env Envelope
	if err := json.Unmarshal(raw, &env); err != nil {
		return true, LockNone, err
	}
	return true, env.LockMode, nil
}

// Open loads and decrypts vault.enc. For LockPassphrase, passphrase must be provided;
// for LockNone, the wrapping key is fetched from the platform keyring.
func (s *Store) Open(passphrase string) (*Payload, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	raw, err := os.ReadFile(s.filePath())
	if errors.Is(err, os.ErrNotExist) {
		s.payload = &Payload{Accounts: make(map[string]json.RawMessage)}
		return s.clonePayloadLocked(), nil
	}
	if err != nil {
		return nil, err
	}
	var env Envelope
	if err := json.Unmarshal(raw, &env); err != nil {
		return nil, err
	}
	if env.Version != vaultVersion {
		return nil, fmt.Errorf("vault: unsupported version %s", strconv.Itoa(env.Version))
	}

	var key [32]byte
	defer zeroize(key[:])

	switch env.LockMode {
	case LockPassphrase:
		if passphrase == "" {
			s.mode = LockPassphrase
			s.saltB64 = env.SaltB64
			return nil, ErrVaultLocked
		}
		salt, decErr := base64.RawURLEncoding.DecodeString(env.SaltB64)
		if decErr != nil {
			return nil, errors.New("vault: invalid salt")
		}
		key = DeriveKeyArgon2id(passphrase, salt)
	default:
		kBytes, krErr := s.keyring.GetKey(vaultServiceName, vaultKeyAccount)
		if krErr != nil {
			return nil, krErr
		}
		if len(kBytes) != 32 {
			zeroize(kBytes)
			return nil, errors.New("vault: invalid keyring key length")
		}
		copy(key[:], kBytes)
		zeroize(kBytes)
	}

	p, err := decryptEnvelope(key, &env)
	if err != nil {
		return nil, err
	}
	s.key = key
	s.hasKey = true
	s.mode = env.LockMode
	s.saltB64 = env.SaltB64
	s.payload = p
	return s.clonePayloadLocked(), nil
}

// Save encrypts and atomically writes payload to vault.enc (mode 0600).
func (s *Store) Save(payload *Payload, mode LockMode, passphrase string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if payload == nil {
		payload = &Payload{Accounts: make(map[string]json.RawMessage)}
	}
	if mode == "" {
		mode = s.mode
	}
	if mode == "" {
		mode = LockNone
	}

	var key [32]byte
	var saltB64, kdf string

	if mode == LockPassphrase {
		if passphrase != "" {
			var salt [16]byte
			if _, err := io.ReadFull(rand.Reader, salt[:]); err != nil {
				return err
			}
			saltB64 = base64.RawURLEncoding.EncodeToString(salt[:])
			key = DeriveKeyArgon2id(passphrase, salt[:])
		} else if s.hasKey && s.mode == LockPassphrase && s.saltB64 != "" {
			key = s.key
			saltB64 = s.saltB64
		} else {
			return ErrVaultLocked
		}
		kdf = "argon2id"
	} else {
		kBytes, err := s.keyring.GetKey(vaultServiceName, vaultKeyAccount)
		if err != nil {
			if errors.Is(err, ErrKeyNotFound) {
				var fresh [32]byte
				if _, rErr := io.ReadFull(rand.Reader, fresh[:]); rErr != nil {
					return rErr
				}
				if sErr := s.keyring.SetKey(vaultServiceName, vaultKeyAccount, fresh[:]); sErr != nil {
					zeroize(fresh[:])
					return sErr
				}
				key = fresh
			} else {
				return err
			}
		} else {
			if len(kBytes) != 32 {
				zeroize(kBytes)
				return errors.New("vault: invalid keyring key length")
			}
			copy(key[:], kBytes)
			zeroize(kBytes)
		}
	}

	env, err := encryptEnvelope(key, Envelope{
		Version:  vaultVersion,
		LockMode: mode,
		KDF:      kdf,
		SaltB64:  saltB64,
	}, payload)
	if err != nil {
		zeroize(key[:])
		return err
	}

	if err := os.MkdirAll(s.dir, 0o700); err != nil {
		zeroize(key[:])
		return err
	}
	raw, err := json.Marshal(env)
	if err != nil {
		zeroize(key[:])
		return err
	}
	tmp := s.filePath() + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o600); err != nil {
		zeroize(key[:])
		return err
	}
	if err := os.Rename(tmp, s.filePath()); err != nil {
		_ = os.Remove(tmp)
		zeroize(key[:])
		return err
	}

	s.key = key
	s.hasKey = true
	s.mode = mode
	s.saltB64 = saltB64
	s.payload = clonePayload(payload)
	return nil
}

// Lock zeroizes the in-memory wrapping key and clears cached plaintext accounts.
func (s *Store) Lock() {
	s.mu.Lock()
	defer s.mu.Unlock()
	zeroize(s.key[:])
	s.hasKey = false
	s.payload = &Payload{Accounts: make(map[string]json.RawMessage)}
}

func (s *Store) clonePayloadLocked() *Payload { return clonePayload(s.payload) }

func clonePayload(p *Payload) *Payload {
	if p == nil {
		return &Payload{Accounts: make(map[string]json.RawMessage)}
	}
	cp := &Payload{
		ActiveAccountID: p.ActiveAccountID,
		Accounts:        make(map[string]json.RawMessage, len(p.Accounts)),
	}
	for k, v := range p.Accounts {
		b := make([]byte, len(v))
		copy(b, v)
		cp.Accounts[k] = b
	}
	return cp
}

func encryptEnvelope(key [32]byte, meta Envelope, payload *Payload) (*Envelope, error) {
	raw, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	defer zeroize(raw)

	aead, err := chacha20poly1305.NewX(key[:])
	if err != nil {
		return nil, err
	}
	nonce := make([]byte, aead.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return nil, err
	}
	env := meta
	env.NonceB64 = base64.RawURLEncoding.EncodeToString(nonce)
	env.Ciphertext = aead.Seal(nil, nonce, raw, envelopeAAD(&env))
	return &env, nil
}

func decryptEnvelope(key [32]byte, env *Envelope) (*Payload, error) {
	nonce, err := base64.RawURLEncoding.DecodeString(env.NonceB64)
	if err != nil {
		return nil, errors.New("vault: invalid nonce encoding")
	}
	aead, err := chacha20poly1305.NewX(key[:])
	if err != nil {
		return nil, err
	}
	if len(nonce) != aead.NonceSize() {
		return nil, errors.New("vault: invalid nonce length")
	}
	plain, err := aead.Open(nil, nonce, env.Ciphertext, envelopeAAD(env))
	if err != nil {
		return nil, errors.New("vault: decryption failed (wrong key or tampered vault)")
	}
	defer zeroize(plain)
	var p Payload
	if err := json.Unmarshal(plain, &p); err != nil {
		return nil, err
	}
	if p.Accounts == nil {
		p.Accounts = make(map[string]json.RawMessage)
	}
	return &p, nil
}
