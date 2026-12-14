package leveldbx

import (
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestOpenWaitsForLockHolder(t *testing.T) {
	path := filepath.Join(t.TempDir(), "db")
	holder, err := Open(path, nil)
	if err != nil {
		t.Fatal(err)
	}
	go func() {
		time.Sleep(150 * time.Millisecond)
		holder.Close()
	}()

	start := time.Now()
	db, err := Open(path, nil)
	if err != nil {
		t.Fatalf("expected Open to wait for the lock, got %v", err)
	}
	defer db.Close()
	if waited := time.Since(start); waited < 100*time.Millisecond {
		t.Fatalf("Open returned after %s; expected it to wait for the holder", waited)
	}
}

func TestOpenGivesUpAfterLockWait(t *testing.T) {
	old := LockWait
	LockWait = 100 * time.Millisecond
	defer func() { LockWait = old }()

	path := filepath.Join(t.TempDir(), "db")
	holder, err := Open(path, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer holder.Close()

	_, err = Open(path, nil)
	if err == nil || !strings.Contains(err.Error(), "in use by another apigent process") {
		t.Fatalf("expected an in-use error, got %v", err)
	}
}
