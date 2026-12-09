//go:build android

package vault

// androidKeystoreKeyring wraps the Android Keystore hardware-backed key storage.
// When JNI / KeyGenParameterSpec wrapping is not bridged in the host APK, it returns
// ErrKeyringUnavailable so the vault cleanly prompts for Argon2id passphrase lock.
type androidKeystoreKeyring struct{}

func defaultPlatformKeyring() Keyring { return &androidKeystoreKeyring{} }

func (k *androidKeystoreKeyring) GetKey(service, account string) ([]byte, error) {
	return nil, ErrKeyringUnavailable
}

func (k *androidKeystoreKeyring) SetKey(service, account string, key []byte) error {
	return ErrKeyringUnavailable
}

func (k *androidKeystoreKeyring) DeleteKey(service, account string) error {
	return nil
}
