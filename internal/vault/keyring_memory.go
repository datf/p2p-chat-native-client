package vault

import "sync"

// MemoryKeyring is an in-memory Keyring for hermetic unit tests and headless containers.
type MemoryKeyring struct {
	mu   sync.Mutex
	keys map[string][]byte
}

// NewMemoryKeyring constructs an empty MemoryKeyring.
func NewMemoryKeyring() *MemoryKeyring {
	return &MemoryKeyring{keys: make(map[string][]byte)}
}

func (m *MemoryKeyring) GetKey(service, account string) ([]byte, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	k, ok := m.keys[service+"\x00"+account]
	if !ok {
		return nil, ErrKeyNotFound
	}
	cp := make([]byte, len(k))
	copy(cp, k)
	return cp, nil
}

func (m *MemoryKeyring) SetKey(service, account string, key []byte) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	cp := make([]byte, len(key))
	copy(cp, key)
	m.keys[service+"\x00"+account] = cp
	return nil
}

func (m *MemoryKeyring) DeleteKey(service, account string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if k, ok := m.keys[service+"\x00"+account]; ok {
		zeroize(k)
		delete(m.keys, service+"\x00"+account)
	}
	return nil
}
