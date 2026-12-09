//go:build darwin

package vault

import (
	"encoding/base64"
	"os/exec"
	"strings"
)

type darwinKeychain struct{}

func defaultPlatformKeyring() Keyring { return &darwinKeychain{} }

func (k *darwinKeychain) GetKey(service, account string) ([]byte, error) {
	out, err := exec.Command("/usr/bin/security", "find-generic-password", "-s", service, "-a", account, "-w").Output()
	if err != nil {
		return nil, ErrKeyNotFound
	}
	b64 := strings.TrimSpace(string(out))
	raw, decErr := base64.RawURLEncoding.DecodeString(b64)
	if decErr != nil {
		return nil, decErr
	}
	return raw, nil
}

func (k *darwinKeychain) SetKey(service, account string, key []byte) error {
	b64 := base64.RawURLEncoding.EncodeToString(key)
	return exec.Command("/usr/bin/security", "add-generic-password", "-U", "-s", service, "-a", account, "-w", b64).Run()
}

func (k *darwinKeychain) DeleteKey(service, account string) error {
	_ = exec.Command("/usr/bin/security", "delete-generic-password", "-s", service, "-a", account).Run()
	return nil
}
