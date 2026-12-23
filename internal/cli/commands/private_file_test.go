package commands

import (
	"os"
	"path/filepath"
	"testing"
)

func TestWritePrivateFileTightensExistingFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "out.json")
	if err := os.WriteFile(path, []byte("a longer old export"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := writePrivateFile(path, []byte("new")); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0600 || info.Size() != 3 {
		t.Fatalf("got mode %o, size %d", info.Mode().Perm(), info.Size())
	}
}
