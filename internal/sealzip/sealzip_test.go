package sealzip

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestSealOpen(t *testing.T) {
	for _, size := range []int{0, 1, 15, 16, 17, 5000} {
		data := bytes.Repeat([]byte("s"), size)
		password := NewPassword()
		archive, err := Seal("credentials.json", data, password)
		if err != nil {
			t.Fatal(err)
		}
		got, err := Open(archive, "credentials.json", password)
		if err != nil || !bytes.Equal(got, data) {
			t.Fatalf("size %d: got %d bytes, %v", size, len(got), err)
		}
		if _, err := Open(archive, "credentials.json", password+"x"); !errors.Is(err, ErrPassword) {
			t.Fatalf("size %d: wrong password: want ErrPassword, got %v", size, err)
		}
	}
}

func TestOpenRefusesChangedData(t *testing.T) {
	archive, err := Seal("credentials.json", []byte("sk-test-123"), "pw")
	if err != nil {
		t.Fatal(err)
	}
	i := bytes.Index(archive, aesExtra) + len(aesExtra) + saltLen + verifierLen
	archive[i] ^= 1
	if _, err := Open(archive, "credentials.json", "pw"); !errors.Is(err, ErrPassword) {
		t.Fatalf("want ErrPassword, got %v", err)
	}
}

// Seal and Open could share a mistake, so other tools must read the archive
// too. Each is skipped when it is not installed.
func TestOtherToolsOpenArchive(t *testing.T) {
	const password = "TESTPASSWORD123"
	// Longer than one AES block, to check the counter as well.
	data := []byte(strings.Repeat(`{"token":"sk-test-123"}`, 20))
	archive, err := Seal("credentials.json", data, password)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "x.zip")
	if err := os.WriteFile(path, archive, 0o600); err != nil {
		t.Fatal(err)
	}
	tools := map[string]func(pw string) []string{
		"7zz":    func(pw string) []string { return []string{"x", "-so", "-p" + pw, path} },
		"7z":     func(pw string) []string { return []string{"x", "-so", "-p" + pw, path} },
		"bsdtar": func(pw string) []string { return []string{"-xOf", path, "--passphrase", pw} },
	}
	for tool, args := range tools {
		t.Run(tool, func(t *testing.T) {
			bin, err := exec.LookPath(tool)
			if err != nil {
				t.Skip("not installed")
			}
			out, err := exec.Command(bin, args(password)...).Output()
			if err != nil || !bytes.Equal(out, data) {
				t.Fatalf("got %q, %v", out, err)
			}
			out, err = exec.Command(bin, args("wrong")...).Output()
			if err == nil || bytes.Contains(out, []byte("sk-test-123")) {
				t.Fatalf("wrong password must fail, got %q", out)
			}
		})
	}
}
