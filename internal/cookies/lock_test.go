package cookies

import (
	"net/http"
	"net/url"
	"path/filepath"
	"testing"

	"github.com/bsreeram08/apigent/internal/storage/leveldbx"
)

// A jar lives as long as its process, so it must not keep the store locked.
func TestIdleCookieJarDoesNotLockStore(t *testing.T) {
	path := filepath.Join(t.TempDir(), "c.db")
	first, err := NewCookieJar(&LMDBCookieDB{dbPath: path})
	if err != nil {
		t.Fatal(err)
	}
	u := &url.URL{Scheme: "https", Host: "example.com", Path: "/"}
	first.SetCookies(u, []*http.Cookie{{Name: "sid", Value: "sk-test-123"}})

	store, err := leveldbx.Open(path, nil)
	if err != nil {
		t.Fatalf("idle jar holds the store: %v", err)
	}
	store.Close()

	second, err := NewCookieJar(&LMDBCookieDB{dbPath: path})
	if err != nil {
		t.Fatal(err)
	}
	if got := second.Cookies(u); len(got) != 1 || got[0].Value != "sk-test-123" {
		t.Fatalf("cookie was not saved: %d", len(got))
	}
}
