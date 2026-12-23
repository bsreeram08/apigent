package cookies

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/bsreeram08/apigent/internal/secrets"
	"github.com/syndtr/goleveldb/leveldb"
)

type testKeyring struct {
	entries map[string]string
}

func (k *testKeyring) Get(service, user string) (string, error) {
	v, ok := k.entries[service+":"+user]
	if !ok {
		return "", secrets.ErrKeyringNotFound
	}
	return v, nil
}

func (k *testKeyring) Set(service, user, password string) error {
	k.entries[service+":"+user] = password
	return nil
}

func (k *testKeyring) Delete(service, user string) error {
	delete(k.entries, service+":"+user)
	return nil
}

func TestLMDBCookieDBEncryptsValuesAtRest(t *testing.T) {
	kr := &testKeyring{entries: make(map[string]string)}
	defer secrets.UseKeyring(kr)()

	dbPath := filepath.Join(t.TempDir(), "cookies.db")
	t.Setenv("APIGENT_COOKIE_DB_PATH", dbPath)

	db, err := NewLMDBCookieDB()
	if err != nil {
		t.Fatalf("NewLMDBCookieDB failed: %v", err)
	}
	if err := db.Open(); err != nil {
		t.Fatalf("Open failed: %v", err)
	}

	const secretVal = "session-secret-token-xyz-987654"
	entry := &cookieJarEntry{
		Name:   "sid",
		Value:  secretVal,
		Domain: "api.example.com",
		Path:   "/",
	}
	if err := db.SetCookies([]*cookieJarEntry{entry}); err != nil {
		t.Fatalf("SetCookies failed: %v", err)
	}
	if entry.Value != secretVal {
		t.Fatalf("SetCookies mutated caller entry value to %q", entry.Value)
	}
	if err := db.Close(); err != nil {
		t.Fatalf("Close failed: %v", err)
	}

	// No disk key file should be created when the OS keychain works.
	if _, err := os.Stat(filepath.Join(filepath.Dir(dbPath), ".cookie-key")); !os.IsNotExist(err) {
		t.Fatalf("expected no disk .cookie-key with working keyring, got %v", err)
	}

	// Inspect raw LevelDB value to confirm ciphertext at rest.
	rawDB, err := leveldb.OpenFile(dbPath, nil)
	if err != nil {
		t.Fatalf("open raw db: %v", err)
	}
	rawVal, err := rawDB.Get([]byte("cookie:api.example.com:/:sid"), nil)
	rawDB.Close()
	if err != nil {
		t.Fatalf("read raw cookie: %v", err)
	}
	if strings.Contains(string(rawVal), secretVal) {
		t.Fatalf("cookie value stored in plaintext: %s", string(rawVal))
	}
	var stored cookieJarEntry
	if err := json.Unmarshal(rawVal, &stored); err != nil {
		t.Fatalf("unmarshal raw cookie: %v", err)
	}
	if !strings.HasPrefix(stored.Value, secrets.EncryptedPrefix) {
		t.Fatalf("expected encrypted prefix %q, got %q", secrets.EncryptedPrefix, stored.Value)
	}

	// Reopen and verify decryption + legacy plaintext base64 compatibility.
	rawDB, err = leveldb.OpenFile(dbPath, nil)
	if err != nil {
		t.Fatalf("reopen raw db: %v", err)
	}
	legacyBase64 := "YWJjZGVmZ2hpamtsbW5vcHFyc3R1dnd4eXoxMjM0NTY3ODkw" // > 28 bytes decoded
	legacyBytes, _ := json.Marshal(&cookieJarEntry{
		Name:   "legacy",
		Value:  legacyBase64,
		Domain: "api.example.com",
		Path:   "/",
	})
	if err := rawDB.Put([]byte("cookie:api.example.com:/:legacy"), legacyBytes, nil); err != nil {
		rawDB.Close()
		t.Fatalf("put legacy cookie: %v", err)
	}
	rawDB.Close()

	db2, err := NewLMDBCookieDB()
	if err != nil {
		t.Fatalf("recreate db: %v", err)
	}
	if err := db2.Open(); err != nil {
		t.Fatalf("reopen db: %v", err)
	}
	defer db2.Close()

	cookies, err := db2.GetAllCookies()
	if err != nil {
		t.Fatalf("GetAllCookies failed: %v", err)
	}
	got := make(map[string]string, len(cookies))
	for _, c := range cookies {
		got[c.Name] = c.Value
	}
	if got["sid"] != secretVal {
		t.Fatalf("expected decrypted sid %q, got %q", secretVal, got["sid"])
	}
	if got["legacy"] != legacyBase64 {
		t.Fatalf("expected legacy base64 cookie %q unchanged, got %q", legacyBase64, got["legacy"])
	}
}
