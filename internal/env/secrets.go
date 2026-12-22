package env

import (
	"github.com/bsreeram08/apigent/internal/brand"

	"os"
	"path/filepath"
	"sync"

	"github.com/bsreeram08/apigent/internal/secrets"
)

const (
	keyPathDefault    = "~/.local/share/apigent/.secret-key"
	machineKeyAccount = "env-machine-key"
)

var (
	globalKeyMu sync.Mutex
	globalKey   []byte
)

func GetOrCreateMachineKey() ([]byte, error) {
	globalKeyMu.Lock()
	defer globalKeyMu.Unlock()
	if len(globalKey) == secrets.KeySize {
		return globalKey, nil
	}
	key, err := secrets.GetOrCreateKey(machineKeyAccount, getDefaultKeyPath())
	if err != nil {
		return nil, err
	}
	globalKey = key
	return globalKey, nil
}

func getDefaultKeyPath() string {
	home, err := os.UserHomeDir()
	if err != nil {
		return keyPathDefault
	}
	return filepath.Join(brand.DataDir(home), ".secret-key")
}

func getOrCreateMachineKeyAt(keyPath string) ([]byte, error) {
	if keyPath == "" {
		keyPath = getDefaultKeyPath()
	}
	return secrets.GetOrCreateKeyAt(keyPath)
}
