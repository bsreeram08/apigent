package cookies

import (
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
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

func TestSetCookiesWarnsWhenKeyIsUnavailable(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	t.Setenv("APIGENT_COOKIE_DB_PATH", filepath.Join(dir, "c.db"))
	db, err := NewLMDBCookieDB()
	if err != nil {
		t.Fatal(err)
	}
	// A damaged key file: the key exists but can't be used.
	if err := os.WriteFile(db.keyPath(), []byte("short"), 0600); err != nil {
		t.Fatal(err)
	}
	jar, err := NewCookieJar(db)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	stderr := os.Stderr
	os.Stderr = w
	jar.SetCookies(&url.URL{Scheme: "https", Host: "example.com", Path: "/"}, []*http.Cookie{{Name: "sid", Value: "sk-test-123"}})
	os.Stderr = stderr
	w.Close()
	out, err := io.ReadAll(r)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(out), "cookies were not saved") || strings.Contains(string(out), "sk-test-123") {
		t.Fatalf("unexpected warning: %q", out)
	}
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
