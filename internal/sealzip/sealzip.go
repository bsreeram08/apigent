// Package sealzip writes and reads a one-file zip archive encrypted with
// AES-256 in the WinZip AE-2 format, which 7-Zip, WinZip, bsdtar and most
// archive managers open. The standard library has no encrypted zip support;
// the format needs only primitives it does have.
//
// The format derives its keys with 1000 rounds of PBKDF2-HMAC-SHA1, too few
// to protect a weak password: always use NewPassword.
package sealzip

import (
	"archive/zip"
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha1"
	"crypto/subtle"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"time"
)

const (
	methodAES   = 99 // zip method number of an AES-encrypted file
	keyLen      = 32 // AES-256
	saltLen     = 16
	verifierLen = 2
	macLen      = 10
	iterations  = 1000
)

// ErrPassword is returned by Open when the password is wrong or the data
// was changed.
var ErrPassword = errors.New("wrong password or damaged archive")

// aesExtra is the AES extra field (id 0x9901): AE-2, vendor "AE", AES-256, content
// stored without compression.
var aesExtra = []byte{0x01, 0x99, 7, 0, 2, 0, 'A', 'E', 3, 0, 0}

// NewPassword returns a random password with at least 128 bits of entropy.
func NewPassword() string {
	return rand.Text()
}

// Seal returns a zip archive holding data as the file name, encrypted with
// password. The file name and size are not encrypted.
func Seal(name string, data []byte, password string) ([]byte, error) {
	salt := make([]byte, saltLen)
	if _, err := rand.Read(salt); err != nil {
		return nil, err
	}
	block, macKey, verifier, err := deriveKeys(password, salt)
	if err != nil {
		return nil, err
	}
	ciphertext := bytes.Clone(data)
	xorCTR(block, ciphertext)

	content := append(salt, verifier...)
	content = append(content, ciphertext...)
	content = append(content, sum(macKey, ciphertext)...)

	header := &zip.FileHeader{
		Name:               name,
		Method:             methodAES,
		Flags:              0x1, // encrypted
		ReaderVersion:      51,  // the version that added AES
		Extra:              aesExtra,
		CompressedSize64:   uint64(len(content)),
		UncompressedSize64: uint64(len(data)),
		// AE-2 leaves CRC32 zero: a checksum of the plaintext would leak.
	}
	header.SetMode(0o600)
	//nolint:staticcheck // CreateRaw ignores Modified and writes these fields.
	header.SetModTime(time.Now())

	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	w, err := zw.CreateRaw(header)
	if err != nil {
		return nil, err
	}
	if _, err := w.Write(content); err != nil {
		return nil, err
	}
	if err := zw.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// Open returns the content of the file name in an archive made by Seal.
func Open(archive []byte, name, password string) ([]byte, error) {
	zr, err := zip.NewReader(bytes.NewReader(archive), int64(len(archive)))
	if err != nil {
		return nil, err
	}
	for _, f := range zr.File {
		if f.Name != name {
			continue
		}
		if f.Method != methodAES || !bytes.Contains(f.Extra, aesExtra) {
			return nil, fmt.Errorf("%s is not encrypted with AES-256", name)
		}
		r, err := f.OpenRaw()
		if err != nil {
			return nil, err
		}
		content, err := io.ReadAll(r)
		if err != nil {
			return nil, err
		}
		return decrypt(content, password)
	}
	return nil, fmt.Errorf("%s not found in archive", name)
}

func decrypt(content []byte, password string) ([]byte, error) {
	if len(content) < saltLen+verifierLen+macLen {
		return nil, ErrPassword
	}
	salt, rest := content[:saltLen], content[saltLen:]
	storedVerifier, rest := rest[:verifierLen], rest[verifierLen:]
	data, mac := bytes.Clone(rest[:len(rest)-macLen]), rest[len(rest)-macLen:]

	block, macKey, verifier, err := deriveKeys(password, salt)
	if err != nil {
		return nil, err
	}
	// The two-byte verifier alone accepts 1 in 65536 wrong passwords.
	if subtle.ConstantTimeCompare(verifier, storedVerifier) != 1 || !hmac.Equal(mac, sum(macKey, data)) {
		return nil, ErrPassword
	}
	xorCTR(block, data)
	return data, nil
}

func deriveKeys(password string, salt []byte) (block cipher.Block, macKey, verifier []byte, err error) {
	keys, err := pbkdf2.Key(sha1.New, password, salt, iterations, 2*keyLen+verifierLen)
	if err != nil {
		return nil, nil, nil, err
	}
	block, err = aes.NewCipher(keys[:keyLen])
	if err != nil {
		return nil, nil, nil, err
	}
	return block, keys[keyLen : 2*keyLen], keys[2*keyLen:], nil
}

func sum(key, data []byte) []byte {
	h := hmac.New(sha1.New, key)
	h.Write(data)
	return h.Sum(nil)[:macLen]
}

// xorCTR encrypts or decrypts data in place. The format counts blocks from
// 1 in little-endian order, so cipher.NewCTR (big-endian) does not fit.
func xorCTR(block cipher.Block, data []byte) {
	var counter, stream [aes.BlockSize]byte
	for n := uint64(1); len(data) > 0; n++ {
		binary.LittleEndian.PutUint64(counter[:], n)
		block.Encrypt(stream[:], counter[:])
		data = data[subtle.XORBytes(data, data, stream[:]):]
	}
}
