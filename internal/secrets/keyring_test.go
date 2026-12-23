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

func (f failingKeyring) Get(service, user string) (string, error) { return "", f.err }
func (f failingKeyring) Set(service, user, password string) error { return f.err }
func (f failingKeyring) Delete(service, user string) error        { return f.err }

// readFailingKeyring can be written but not read, like a denied prompt.
type readFailingKeyring struct{ *memoryKeyring }

func (readFailingKeyring) Get(service, user string) (string, error) {
	return "", errors.New("denied")
}

func mustKey(t *testing.T, path string) []byte {
	t.Helper()
	key, err := GetOrCreateKey("test", path)
	if err != nil {
		t.Fatalf("GetOrCreateKey: %v", err)
	}
	return key
}

func TestKeyGoesToKeyringWithoutKeyFile(t *testing.T) {
	defer UseKeyring(newMemoryKeyring())()
	path := filepath.Join(t.TempDir(), "k")
	key := mustKey(t, path)
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("expected no key file, got err=%v", err)
	}
	ref, err := os.ReadFile(path + keyRefSuffix)
	if err != nil || bytes.Contains(ref, key) {
		t.Fatalf("bad reference file: err=%v", err)
	}
	if !bytes.Equal(key, mustKey(t, path)) {
		t.Fatal("second call returned another key")
	}
}

func TestKeyFallsBackToFileAndStaysThere(t *testing.T) {
	restore := UseKeyring(failingKeyring{err: errors.New("no secret service")})
	path := filepath.Join(t.TempDir(), "k")
	key := mustKey(t, path)
	restore()
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("expected a key file: %v", err)
	}
	if info.Mode().Perm() != 0600 {
		t.Fatalf("expected mode 0600, got %o", info.Mode().Perm())
	}

	// The keychain becoming available later must not change or move the key.
	kr := newMemoryKeyring()
	defer UseKeyring(kr)()
	if !bytes.Equal(key, mustKey(t, path)) || len(kr.entries) != 0 {
		t.Fatal("existing key file was not kept in use")
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("key file was removed: %v", err)
	}
}

func TestUnreadableKeyringNeverReplacesKey(t *testing.T) {
	kr := newMemoryKeyring()
	path := filepath.Join(t.TempDir(), "k")
	restore := UseKeyring(kr)
	key := mustKey(t, path)
	restore()

	for name, broken := range map[string]Keyring{
		"locked":      failingKeyring{err: errors.New("locked")},
		"read denied": readFailingKeyring{kr},
		"entry gone":  newMemoryKeyring(),
	} {
		restore := UseKeyring(broken)
		_, err := GetOrCreateKey("test", path)
		restore()
		if err == nil {
			t.Fatalf("%s: expected an error instead of a new key", name)
		}
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Fatalf("%s: a competing key file was written", name)
		}
	}

	defer UseKeyring(kr)()
	if !bytes.Equal(key, mustKey(t, path)) {
		t.Fatal("original key was lost")
	}
}

func TestInvalidKeyFileIsNotOverwritten(t *testing.T) {
	defer UseKeyring(newMemoryKeyring())()
	path := filepath.Join(t.TempDir(), "k")
	if err := os.WriteFile(path, []byte("short"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := GetOrCreateKey("test", path); err == nil {
		t.Fatal("expected an error for a damaged key file")
	}
	if data, err := os.ReadFile(path); err != nil || string(data) != "short" {
		t.Fatalf("damaged key file was changed: %v", err)
	}
}

func TestConcurrentCreateAgreesOnOneKey(t *testing.T) {
	kr := newMemoryKeyring()
	defer UseKeyring(kr)()
	path := filepath.Join(t.TempDir(), "k")
	keys := make([][]byte, 16)
	var wg sync.WaitGroup
	for i := range keys {
		wg.Add(1)
		go func() {
			defer wg.Done()
			keys[i], _ = GetOrCreateKey("test", path)
		}()
	}
	wg.Wait()
	want := mustKey(t, path)
	for i, key := range keys {
		if !bytes.Equal(key, want) {
			t.Fatalf("caller %d got another key", i)
		}
	}
	if len(kr.entries) != 1 {
		t.Fatalf("expected one keychain entry, got %d", len(kr.entries))
	}
}

func TestReadKeyReturnsErrNotExistWhenMissing(t *testing.T) {
	defer UseKeyring(newMemoryKeyring())()
	if _, err := ReadKey(filepath.Join(t.TempDir(), "k")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected os.ErrNotExist, got %v", err)
	}
}

func TestDeleteKeyRemovesKeyringEntryAndFiles(t *testing.T) {
	kr := newMemoryKeyring()
	defer UseKeyring(kr)()
	path := filepath.Join(t.TempDir(), "k")
	mustKey(t, path)
	if err := DeleteKey(path); err != nil {
		t.Fatalf("DeleteKey: %v", err)
	}
	if len(kr.entries) != 0 {
		t.Fatal("keychain entry was kept")
	}
	if _, err := ReadKey(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected no key left, got %v", err)
	}
}

func TestRealKeychainIsDisabledInTests(t *testing.T) {
	if _, err := KeyringGet("anything"); !errors.Is(err, errTestKeyring) {
		t.Fatalf("test reached the real keychain: %v", err)
	}
}
