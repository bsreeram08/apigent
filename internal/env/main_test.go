package env

import (
	"os"
	"testing"
)

// TestMain points HOME at a temporary directory so no test reads or writes
// the developer's own data and keys.
func TestMain(m *testing.M) {
	home, err := os.MkdirTemp("", "apigent-env-test-*")
	if err != nil {
		panic(err)
	}
	os.Setenv("HOME", home)
	code := m.Run()
	os.RemoveAll(home)
	os.Exit(code)
}
