package cookies

import (
	"testing"

	"github.com/bsreeram08/apigent/internal/secrets"
)

func openEnvCookieDB(t *testing.T) *LMDBCookieDB {
	t.Helper()
	db, err := NewLMDBCookieDB()
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Open(); err != nil {
		t.Fatal(err)
	}
	return db
}

func TestCookieKeyDoesNotDependOnPathOverride(t *testing.T) {
	defer secrets.UseKeyring(&testKeyring{entries: make(map[string]string)})()
	t.Setenv("HOME", t.TempDir())
	t.Setenv("APIGENT_COOKIE_DB_PATH", "")

	db := openEnvCookieDB(t)
	if err := db.SetCookies([]*cookieJarEntry{{Name: "sid", Value: "sk-test-123", Domain: "example.com", Path: "/"}}); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	t.Setenv("APIGENT_COOKIE_DB_PATH", db.dbPath)
	db = openEnvCookieDB(t)
	defer db.Close()
	got, err := db.GetAllCookies()
	if err != nil {
		t.Fatalf("cookies unreadable through the override: %v", err)
	}
	if len(got) != 1 || got[0].Value != "sk-test-123" {
		t.Fatalf("unexpected cookies: %d", len(got))
	}
}
