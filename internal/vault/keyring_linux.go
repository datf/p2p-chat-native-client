//go:build linux && !android

package vault

import (
	"encoding/base64"

	"github.com/godbus/dbus/v5"
)

type linuxSecretServiceKeyring struct{}

func defaultPlatformKeyring() Keyring { return &linuxSecretServiceKeyring{} }

type dbusSecret struct {
	Session     dbus.ObjectPath
	Parameters  []byte
	Value       []byte
	ContentType string
}

func (k *linuxSecretServiceKeyring) openSession() (*dbus.Conn, dbus.BusObject, dbus.ObjectPath, error) {
	conn, err := dbus.SessionBus()
	if err != nil {
		return nil, nil, "", ErrKeyringUnavailable
	}
	svc := conn.Object("org.freedesktop.secrets", "/org/freedesktop/secrets")
	var out dbus.Variant
	var sess dbus.ObjectPath
	if err := svc.Call("org.freedesktop.Secret.Service.OpenSession", 0, "plain", dbus.MakeVariant("")).Store(&out, &sess); err != nil {
		_ = conn.Close()
		return nil, nil, "", ErrKeyringUnavailable
	}
	return conn, svc, sess, nil
}

func (k *linuxSecretServiceKeyring) GetKey(service, account string) ([]byte, error) {
	conn, svc, sess, err := k.openSession()
	if err != nil {
		return nil, err
	}
	defer func() {
		_ = conn.Object("org.freedesktop.secrets", sess).Call("org.freedesktop.Secret.Session.Close", 0).Err
		_ = conn.Close()
	}()

	attrs := map[string]string{"service": service, "account": account}
	var unlocked, locked []dbus.ObjectPath
	if err := svc.Call("org.freedesktop.Secret.Service.SearchItems", 0, attrs).Store(&unlocked, &locked); err != nil {
		return nil, ErrKeyringUnavailable
	}
	all := append(unlocked, locked...)
	if len(all) == 0 {
		return nil, ErrKeyNotFound
	}
	if len(unlocked) == 0 && len(locked) > 0 {
		var u []dbus.ObjectPath
		var prompt dbus.ObjectPath
		_ = svc.Call("org.freedesktop.Secret.Service.Unlock", 0, locked[:1]).Store(&u, &prompt)
		if len(u) == 0 {
			return nil, ErrKeyringUnavailable
		}
		all = u
	}

	var sec dbusSecret
	if err := conn.Object("org.freedesktop.secrets", all[0]).Call("org.freedesktop.Secret.Item.GetSecret", 0, sess).Store(&sec); err != nil {
		return nil, ErrKeyringUnavailable
	}
	raw, decErr := base64.RawURLEncoding.DecodeString(string(sec.Value))
	if decErr != nil {
		return sec.Value, nil
	}
	return raw, nil
}

func (k *linuxSecretServiceKeyring) SetKey(service, account string, key []byte) error {
	conn, svc, sess, err := k.openSession()
	if err != nil {
		return err
	}
	defer func() {
		_ = conn.Object("org.freedesktop.secrets", sess).Call("org.freedesktop.Secret.Session.Close", 0).Err
		_ = conn.Close()
	}()

	coll := conn.Object("org.freedesktop.secrets", "/org/freedesktop/secrets/aliases/default")
	props := map[string]dbus.Variant{
		"org.freedesktop.Secret.Item.Label": dbus.MakeVariant("Cotilla Vault Key"),
		"org.freedesktop.Secret.Item.Attributes": dbus.MakeVariant(map[string]string{
			"service": service,
			"account": account,
		}),
	}
	sec := dbusSecret{
		Session:     sess,
		Parameters:  []byte{},
		Value:       []byte(base64.RawURLEncoding.EncodeToString(key)),
		ContentType: "text/plain",
	}
	var item, prompt dbus.ObjectPath
	if err := coll.Call("org.freedesktop.Secret.Collection.CreateItem", 0, props, sec, true).Store(&item, &prompt); err != nil {
		return ErrKeyringUnavailable
	}
	_ = svc
	return nil
}

func (k *linuxSecretServiceKeyring) DeleteKey(service, account string) error {
	conn, svc, sess, err := k.openSession()
	if err != nil {
		return err
	}
	defer func() {
		_ = conn.Object("org.freedesktop.secrets", sess).Call("org.freedesktop.Secret.Session.Close", 0).Err
		_ = conn.Close()
	}()

	attrs := map[string]string{"service": service, "account": account}
	var unlocked, locked []dbus.ObjectPath
	if err := svc.Call("org.freedesktop.Secret.Service.SearchItems", 0, attrs).Store(&unlocked, &locked); err != nil {
		return ErrKeyringUnavailable
	}
	for _, p := range append(unlocked, locked...) {
		var prompt dbus.ObjectPath
		_ = conn.Object("org.freedesktop.secrets", p).Call("org.freedesktop.Secret.Item.Delete", 0).Store(&prompt)
	}
	return nil
}
