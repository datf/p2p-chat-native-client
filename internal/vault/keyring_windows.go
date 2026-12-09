//go:build windows

package vault

import (
	"os"
	"path/filepath"
	"unsafe"

	"golang.org/x/sys/windows"
)

type windowsDPAPIKeyring struct{}

func defaultPlatformKeyring() Keyring { return &windowsDPAPIKeyring{} }

func dpapiKeyPath(service, account string) string {
	base, err := os.UserConfigDir()
	if err != nil {
		base = os.TempDir()
	}
	return filepath.Join(base, "cotilla", service+"_"+account+".dpapi")
}

func (k *windowsDPAPIKeyring) GetKey(service, account string) ([]byte, error) {
	enc, err := os.ReadFile(dpapiKeyPath(service, account))
	if err != nil {
		return nil, ErrKeyNotFound
	}
	var inBlob, outBlob windows.DataBlob
	inBlob.Size = uint32(len(enc))
	if len(enc) > 0 {
		inBlob.Data = &enc[0]
	}
	if err := windows.CryptUnprotectData(&inBlob, nil, nil, 0, nil, 0, &outBlob); err != nil {
		return nil, err
	}
	defer windows.LocalFree(windows.Handle(unsafe.Pointer(outBlob.Data)))
	res := make([]byte, outBlob.Size)
	copy(res, unsafe.Slice(outBlob.Data, outBlob.Size))
	return res, nil
}

func (k *windowsDPAPIKeyring) SetKey(service, account string, key []byte) error {
	var inBlob, outBlob windows.DataBlob
	inBlob.Size = uint32(len(key))
	if len(key) > 0 {
		inBlob.Data = &key[0]
	}
	if err := windows.CryptProtectData(&inBlob, nil, nil, 0, nil, 0, &outBlob); err != nil {
		return err
	}
	defer windows.LocalFree(windows.Handle(unsafe.Pointer(outBlob.Data)))
	enc := unsafe.Slice(outBlob.Data, outBlob.Size)
	p := dpapiKeyPath(service, account)
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		return err
	}
	return os.WriteFile(p, enc, 0o600)
}

func (k *windowsDPAPIKeyring) DeleteKey(service, account string) error {
	_ = os.Remove(dpapiKeyPath(service, account))
	return nil
}
