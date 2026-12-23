package secrets

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"testing"
)

type memoryKeyring struct {
	mu      sync.Mutex
	entries map[string]string
}

func newMemoryKeyring() *memoryKeyring {
	return &memoryKeyring{entries: make(map[string]string)}
}

func (m *memoryKeyring) Get(service, user string) (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	v, ok := m.entries[service+":"+user]
	if !ok {
		return "", ErrKeyringNotFound
	}
	return v, nil
}

func (m *memoryKeyring) Set(service, user, password string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.entries[service+":"+user] = password
	return nil
}

func (m *memoryKeyring) Delete(service, user string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.entries, service+":"+user)
	return nil
}

type failingKeyring struct{ err error }

func (f failingKeyring) Get(service, user string) (string, error)      { return "", f.err }
func (f failingKeyring) Set(service, user, password string) error      { return f.err }
func (f failingKeyring) Delete(service, user string) error             { return f.err }

func TestGetOrCreateKeyPrefersKeyringWithoutWritingFile(t *testing.T) {
	kr := newMemoryKeyring()
	defer UseKeyring(kr)()

	keyPath := filepath.Join(t.TempDir(), ".secret-key")
	key1, err := GetOrCreateKey("test-account", keyPath)
	if err != nil {
		t.Fatalf("GetOrCreateKey failed: %v", err)
	}
	if len(key1) != KeySize {
		t.Fatalf("expected %d-byte key, got %d", KeySize, len(key1))
	}
	if _, err := os.Stat(keyPath); !os.IsNotExist(err) {
		t.Fatalf("expected no disk key file when keyring works, got err=%v", err)
	}

	key2, err := ReadKey("test-account", keyPath)
	if err != nil {
		t.Fatalf("ReadKey failed: %v", err)
	}
	if !bytes.Equal(key1, key2) {
		t.Fatal("ReadKey did not return the same key from keyring")
	}
}

func TestGetOrCreateKeyFallsBackToFileWhenKeyringUnavailable(t *testing.T) {
	defer UseKeyring(failingKeyring{err: errors.New("no secret service")})()

	keyPath := filepath.Join(t.TempDir(), ".secret-key")
	key1, err := GetOrCreateKey("test-account", keyPath)
	if err != nil {
		t.Fatalf("GetOrCreateKey failed: %v", err)
	}
	info, err := os.Stat(keyPath)
	if err != nil {
		t.Fatalf("expected fallback key file to exist: %v", err)
	}
	if info.Mode().Perm() != 0600 {
		t.Fatalf("expected key file mode 0600, got %o", info.Mode().Perm())
	}

	key2, err := ReadKey("test-account", keyPath)
	if err != nil {
		t.Fatalf("ReadKey fallback failed: %v", err)
	}
	if !bytes.Equal(key1, key2) {
		t.Fatal("ReadKey did not return the same fallback key")
	}
}

func TestGetOrCreateKeyMigratesExistingFileToKeyring(t *testing.T) {
	kr := newMemoryKeyring()
	defer UseKeyring(kr)()

	keyPath := filepath.Join(t.TempDir(), ".secret-key")
	existing, err := GetOrCreateKeyAt(keyPath)
	if err != nil {
		t.Fatalf("GetOrCreateKeyAt failed: %v", err)
	}

	migrated, err := GetOrCreateKey("migrate-account", keyPath)
	if err != nil {
		t.Fatalf("GetOrCreateKey migration failed: %v", err)
	}
	if !bytes.Equal(existing, migrated) {
		t.Fatal("migration changed the key")
	}
	if _, err := os.Stat(keyPath); !os.IsNotExist(err) {
		t.Fatalf("expected legacy disk key to be removed after verified migration, got err=%v", err)
	}

	fromKeyring, err := ReadKey("migrate-account", keyPath)
	if err != nil {
		t.Fatalf("ReadKey after migration failed: %v", err)
	}
	if !bytes.Equal(existing, fromKeyring) {
		t.Fatal("keyring key does not match migrated key")
	}
}

func TestReadKeyReturnsErrNotExistWhenMissing(t *testing.T) {
	defer UseKeyring(newMemoryKeyring())()

	_, err := ReadKey("missing", filepath.Join(t.TempDir(), "nope.key"))
	if !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected os.ErrNotExist, got %v", err)
	}
}

func TestDeleteKeyRemovesBothKeyringAndFile(t *testing.T) {
	kr := newMemoryKeyring()
	defer UseKeyring(kr)()

	keyPath := filepath.Join(t.TempDir(), "del.key")
	if _, err := GetOrCreateKeyAt(keyPath); err != nil {
		t.Fatalf("GetOrCreateKeyAt failed: %v", err)
	}
	if err := KeyringSet("del-account", "c29tZXZhbHVl"); err != nil {
		t.Fatalf("KeyringSet failed: %v", err)
	}
	if err := DeleteKey("del-account", keyPath); err != nil {
		t.Fatalf("DeleteKey failed: %v", err)
	}
	if _, err := os.Stat(keyPath); !os.IsNotExist(err) {
		t.Fatalf("expected key file removed, got %v", err)
	}
	if _, err := KeyringGet("del-account"); !errors.Is(err, ErrKeyringNotFound) {
		t.Fatalf("expected keyring entry removed, got %v", err)
	}
}
