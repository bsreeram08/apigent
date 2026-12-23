package secrets

import (
	"bytes"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/zalando/go-keyring"
)

// KeyringService predates the apigent rename and is frozen, so keys cached
// under gurl are still found.
const KeyringService = "gurl"

// ErrKeyringNotFound indicates the requested entry is not present in the keyring.
var ErrKeyringNotFound = errors.New("keyring entry not found")

// errTestKeyring keeps test binaries out of the developer's real keychain.
// Tests that need a keychain install a fake with UseKeyring.
var errTestKeyring = errors.New("OS keychain is disabled in tests")

// Keyring is the OS keychain seam used for storing encryption keys.
type Keyring interface {
	Get(service, user string) (string, error)
	Set(service, user, password string) error
	Delete(service, user string) error
}

type osKeyring struct{}

func (osKeyring) Get(service, user string) (string, error) {
	if testing.Testing() {
		return "", errTestKeyring
	}
	value, err := keyring.Get(service, user)
	if errors.Is(err, keyring.ErrNotFound) {
		return "", ErrKeyringNotFound
	}
	return value, err
}

func (osKeyring) Set(service, user, password string) error {
	if testing.Testing() {
		return errTestKeyring
	}
	return keyring.Set(service, user, password)
}

func (osKeyring) Delete(service, user string) error {
	if testing.Testing() {
		return errTestKeyring
	}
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

// keyRefSuffix names the file next to a key path that records which keychain
// entry holds the key. The reference is not secret. It tells "no key yet"
// apart from "the key exists but the keychain can't be read".
const keyRefSuffix = ".ref"

// GetOrCreateKey returns the encryption key that belongs to keyPath.
//
// A key file already at keyPath stays in use, so installs that share it with
// an older binary keep one key. Otherwise a new key goes to the OS keychain,
// or to a 0600 file at keyPath when the keychain can't store it. Each new
// keychain entry gets its own random account under accountPrefix, recorded
// next to keyPath, so separate stores never share an entry.
//
// It never replaces a key it can't read: that would orphan everything
// encrypted with it.
func GetOrCreateKey(accountPrefix, keyPath string) ([]byte, error) {
	key, err := ReadKey(keyPath)
	if err == nil {
		return key, nil
	}
	if !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	refPath := keyPath + keyRefSuffix
	if _, statErr := os.Lstat(refPath); statErr == nil {
		// Read again: another process may have just created the key.
		if key, err = ReadKey(keyPath); err == nil {
			return key, nil
		}
		return nil, fmt.Errorf("refusing to replace a missing encryption key (delete %s to start over; values encrypted with it stay unreadable): %w", refPath, err)
	}

	if err := os.MkdirAll(filepath.Dir(keyPath), 0700); err != nil {
		return nil, err
	}
	key, err = GenerateKey()
	if err != nil {
		return nil, err
	}
	id, err := RandomBytes(16)
	if err != nil {
		return nil, err
	}
	account := accountPrefix + ":" + hex.EncodeToString(id)

	path, contents := keyPath, key
	inKeychain := storeKeyringKey(account, key)
	if inKeychain {
		path, contents = refPath, []byte(account+"\n")
	}
	if err := writeNewFile(path, contents); err != nil {
		if inKeychain {
			_ = KeyringDelete(account)
		}
		if errors.Is(err, os.ErrExist) {
			// Another process created the key first; use that one.
			return ReadKey(keyPath)
		}
		return nil, err
	}
	return key, nil
}

// ReadKey returns the existing key for keyPath and never creates one. The
// error matches os.ErrNotExist when there is no key, including when the
// reference names an entry this keychain doesn't have.
func ReadKey(keyPath string) ([]byte, error) {
	if keyPath == "" {
		return nil, errors.New("key path is required")
	}
	refPath := keyPath + keyRefSuffix
	ref, err := os.ReadFile(refPath)
	if err == nil {
		key, err := readKeyringKey(strings.TrimSpace(string(ref)))
		if errors.Is(err, ErrKeyringNotFound) {
			return nil, fmt.Errorf("the OS keychain has no entry for the key named in %s: %w", refPath, os.ErrNotExist)
		}
		if err != nil {
			return nil, fmt.Errorf("the encryption key is in the OS keychain, which can't be read (is it locked?): %w", err)
		}
		return key, nil
	}
	if !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}

	key, err := os.ReadFile(keyPath)
	if err != nil {
		return nil, err
	}
	if len(key) != KeySize {
		return nil, fmt.Errorf("invalid key size in %s", keyPath)
	}
	_ = os.Chmod(keyPath, 0600)
	return key, nil
}

// DeleteKey removes the key for keyPath, including its keychain entry.
func DeleteKey(keyPath string) error {
	if ref, err := os.ReadFile(keyPath + keyRefSuffix); err == nil {
		_ = KeyringDelete(strings.TrimSpace(string(ref)))
	}
	return ForgetKey(keyPath)
}

// ForgetKey removes the key file and keychain reference at keyPath but leaves
// the keychain entry, for directories that may have been copied together with
// their reference.
func ForgetKey(keyPath string) error {
	for _, path := range []string{keyPath, keyPath + keyRefSuffix} {
		if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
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

// storeKeyringKey reports whether the keychain stored key and gives it back.
func storeKeyringKey(account string, key []byte) bool {
	if err := KeyringSet(account, base64.StdEncoding.EncodeToString(key)); err != nil {
		return false
	}
	stored, err := readKeyringKey(account)
	return err == nil && bytes.Equal(stored, key)
}

// writeNewFile writes a 0600 file in one step and fails if path exists, so a
// concurrent reader never sees a partial file.
func writeNewFile(path string, data []byte) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), ".key-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	_, err = tmp.Write(data)
	if closeErr := tmp.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	return os.Link(tmp.Name(), path)
}
