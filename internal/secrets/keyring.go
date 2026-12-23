package secrets

import (
	"bytes"
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"

	"github.com/zalando/go-keyring"
)

// KeyringService predates the apigent rename and is frozen, so keys cached
// under gurl are still found.
const KeyringService = "gurl"

// ErrKeyringNotFound indicates the requested entry is not present in the keyring.
var ErrKeyringNotFound = errors.New("keyring entry not found")

// Keyring is the OS keychain seam used for storing encryption keys.
type Keyring interface {
	Get(service, user string) (string, error)
	Set(service, user, password string) error
	Delete(service, user string) error
}

type osKeyring struct{}

func (osKeyring) Get(service, user string) (string, error) {
	value, err := keyring.Get(service, user)
	if errors.Is(err, keyring.ErrNotFound) {
		return "", ErrKeyringNotFound
	}
	return value, err
}

func (osKeyring) Set(service, user, password string) error {
	return keyring.Set(service, user, password)
}

func (osKeyring) Delete(service, user string) error {
	err := keyring.Delete(service, user)
	if errors.Is(err, keyring.ErrNotFound) {
		return nil
	}
	return err
}

var (
	keyringMu     sync.RWMutex
	activeKeyring Keyring = osKeyring{}
)

func currentKeyring() Keyring {
	keyringMu.RLock()
	defer keyringMu.RUnlock()
	return activeKeyring
}

// UseKeyring replaces the process keyring (e.g. in tests) and returns a
// function that restores the previous keyring.
func UseKeyring(kr Keyring) func() {
	keyringMu.Lock()
	prev := activeKeyring
	activeKeyring = kr
	keyringMu.Unlock()
	return func() {
		keyringMu.Lock()
		activeKeyring = prev
		keyringMu.Unlock()
	}
}

// KeyringGet reads password for user under KeyringService.
func KeyringGet(user string) (string, error) {
	return currentKeyring().Get(KeyringService, user)
}

// KeyringSet stores password for user under KeyringService.
func KeyringSet(user, password string) error {
	return currentKeyring().Set(KeyringService, user, password)
}

// KeyringDelete deletes user under KeyringService.
func KeyringDelete(user string) error {
	return currentKeyring().Delete(KeyringService, user)
}

// GetOrCreateKey prefers the OS keychain (under KeyringService and account)
// and falls back to the 0600 key file at keyPath when the keychain is
// unavailable (e.g. headless Linux or CI).
//
// If a valid key already exists at keyPath and not in the keychain, it is
// migrated into the keychain (verified before removing the disk copy) so
// existing encrypted data stays readable.
func GetOrCreateKey(account, keyPath string) ([]byte, error) {
	if account != "" {
		if key, err := readKeyringKey(account); err == nil {
			return key, nil
		}
	}

	if keyPath != "" {
		data, err := os.ReadFile(keyPath)
		if err == nil && len(data) == KeySize {
			_ = os.Chmod(keyPath, 0600)
			if account != "" {
				if tryMigrateKeyToKeyring(account, data) {
					_ = os.Remove(keyPath)
				}
			}
			return data, nil
		}
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return nil, err
		}
	}

	key, err := GenerateKey()
	if err != nil {
		return nil, err
	}

	if account != "" {
		if err := KeyringSet(account, base64.StdEncoding.EncodeToString(key)); err == nil {
			return key, nil
		} else if keyPath == "" {
			return nil, fmt.Errorf("OS keychain unavailable: %w", err)
		}
	}

	if keyPath == "" {
		return nil, fmt.Errorf("key path is required")
	}
	return writeKeyFile(keyPath, key)
}

// ReadKey reads an existing encryption key from the OS keychain first, falling
// back to keyPath. It never generates a new key.
func ReadKey(account, keyPath string) ([]byte, error) {
	if account != "" {
		if key, err := readKeyringKey(account); err == nil {
			return key, nil
		}
	}
	if keyPath == "" {
		return nil, os.ErrNotExist
	}
	data, err := os.ReadFile(keyPath)
	if err != nil {
		return nil, err
	}
	if len(data) != KeySize {
		return nil, fmt.Errorf("invalid key size")
	}
	return data, nil
}

// DeleteKey removes a key from the OS keychain (best effort) and from keyPath.
func DeleteKey(account, keyPath string) error {
	if account != "" {
		_ = KeyringDelete(account)
	}
	if keyPath == "" {
		return nil
	}
	if err := os.Remove(keyPath); err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}

func readKeyringKey(account string) ([]byte, error) {
	value, err := KeyringGet(account)
	if err != nil {
		return nil, err
	}
	key, err := base64.StdEncoding.DecodeString(value)
	if err != nil {
		return nil, fmt.Errorf("invalid keyring key encoding: %w", err)
	}
	if len(key) != KeySize {
		return nil, fmt.Errorf("invalid keyring key size")
	}
	return key, nil
}

func tryMigrateKeyToKeyring(account string, key []byte) bool {
	encoded := base64.StdEncoding.EncodeToString(key)
	if err := KeyringSet(account, encoded); err != nil {
		return false
	}
	roundTrip, err := readKeyringKey(account)
	return err == nil && bytes.Equal(roundTrip, key)
}

func writeKeyFile(keyPath string, key []byte) ([]byte, error) {
	dir := filepath.Dir(keyPath)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, err
	}
	if err := os.WriteFile(keyPath, key, 0600); err != nil {
		return nil, err
	}
	return key, nil
}
