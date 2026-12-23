package storage

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/bsreeram08/apigent/internal/project"
	"github.com/bsreeram08/apigent/internal/secrets"
	"github.com/bsreeram08/apigent/pkg/types"
)

func sharedCollection() *types.Collection {
	c := types.NewCollection("shared")
	c.ID = "c1"
	c.SetSecretVariable("TOKEN", "sk-test-123")
	return c
}

func requireToken(t *testing.T, get func(string) (*types.Collection, error)) {
	t.Helper()
	c, err := get("c1")
	if err != nil {
		t.Fatalf("collection became unreadable: %v", err)
	}
	if c.Variables["TOKEN"] != "sk-test-123" {
		t.Fatal("collection secret did not survive")
	}
}

func newTestFileStore(t *testing.T) *FileStore {
	t.Helper()
	proj, err := project.Init(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return NewFileStore(proj)
}

func TestCollectionCopiesDoNotShareKeys(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	withMemorySecretsKeyring(t)
	db := NewLMDBWithPath(filepath.Join(t.TempDir(), "c.db"))
	if err := db.Open(); err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := db.SaveCollection(sharedCollection()); err != nil {
		t.Fatal(err)
	}
	a, b := newTestFileStore(t), newTestFileStore(t)
	for _, s := range []*FileStore{a, b} {
		if err := s.SaveCollection(sharedCollection()); err != nil {
			t.Fatal(err)
		}
	}

	if err := a.SaveCollectionPassphrase(sharedCollection(), "pw"); err != nil {
		t.Fatal(err)
	}
	requireToken(t, db.GetCollection)
	requireToken(t, b.GetCollection)

	if err := db.DeleteCollection("c1"); err != nil {
		t.Fatal(err)
	}
	requireToken(t, b.GetCollection)
}

func TestDeletingCopiedCheckoutKeepsTheOther(t *testing.T) {
	withMemorySecretsKeyring(t)
	a, b := newTestFileStore(t), newTestFileStore(t)
	if err := a.SaveCollection(sharedCollection()); err != nil {
		t.Fatal(err)
	}
	from := filepath.Join(a.project.CollectionsDir(), "shared")
	to := filepath.Join(b.project.CollectionsDir(), "shared")
	if err := os.CopyFS(to, os.DirFS(from)); err != nil {
		t.Fatal(err)
	}
	if err := a.DeleteCollection("c1"); err != nil {
		t.Fatal(err)
	}
	requireToken(t, b.GetCollection)
}

func TestUnreadableKeychainLocksCollection(t *testing.T) {
	kr := withMemorySecretsKeyring(t)
	s := newTestFileStore(t)
	if err := s.SaveCollection(sharedCollection()); err != nil {
		t.Fatal(err)
	}

	restore := secrets.UseKeyring(failingSetCollectionKeyring{err: errors.New("keychain locked")})
	_, getErr := s.GetCollection("c1")
	saveErr := s.SaveCollection(sharedCollection())
	restore()
	if !IsCollectionLocked(getErr) {
		t.Fatalf("expected a locked collection, got %v", getErr)
	}
	if saveErr == nil {
		t.Fatal("saving with an unreadable key should fail")
	}

	defer secrets.UseKeyring(kr)()
	requireToken(t, s.GetCollection)
}
