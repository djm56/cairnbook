// Package secretbox encrypts the secrets the server stores, such as an add-on's provider API key (docs/PLAN.md
// M6.8 item 3, DESIGN §8.1). A backup holds the whole database, so a secret kept in it in clear text would be
// in every backup. The secret is sealed with AES-256-GCM under a key that is held outside the database, in a
// file only the service user can read, or in a systemd credential.
//
// The package imports no store and opens no listener. It holds no secret of its own to log: a Box prints as a
// fixed word whatever verb is used, and no error carries the text of a key file or of a sealed value.
package secretbox

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

// CredentialName is the name of the systemd credential that holds the encryption key: the file
// $CREDENTIALS_DIRECTORY/cairnbook-secret-key.
const CredentialName = "cairnbook-secret-key"

// keyLen is the length of the encryption key in bytes (AES-256). The file holds it as 2*keyLen hex characters.
const keyLen = 32

// maxKeyFileLen is the most Load reads of a key file: the 64 hex characters, and room for the newline an
// editor adds. A larger file is not a key file.
const maxKeyFileLen = 256

// formatVersion is the first byte of every sealed value, so a later change of format can be told apart.
const formatVersion byte = 1

// Errors of Load and Open. Their text names no path and holds nothing read from a file.
var (
	// ErrNotConfigured: neither a key file nor a credentials directory was given, so the server has no
	// encryption key. It is not fatal: a secret cannot be stored or read until one is given.
	ErrNotConfigured = errors.New("no encryption key is configured")
	// ErrKeyFileMissing: a key file or credential was named and does not exist. It is not fatal either: this
	// is what a restore onto a host without the key looks like.
	ErrKeyFileMissing = errors.New("the encryption key file does not exist")
	// ErrNoKey is returned by a nil Box.
	ErrNoKey = errors.New("no encryption key is loaded")
	// ErrCannotOpen: a sealed value was not opened. The key is not the one it was sealed with, or the value
	// was changed, or it was sealed for another purpose. The three cannot be told apart, and the text says
	// nothing of the value.
	ErrCannotOpen = errors.New("the sealed value cannot be opened with this key")
)

// Box seals and opens secrets under one encryption key. The zero value, and a nil *Box, hold no key: Seal and
// Open on them return ErrNoKey. A Box is safe for concurrent use.
type Box struct {
	aead cipher.AEAD
}

// New returns a Box that uses key, which must be exactly 32 bytes. The error never repeats the key.
func New(key []byte) (*Box, error) {
	if len(key) != keyLen {
		return nil, fmt.Errorf("secretbox: an encryption key is %d bytes", keyLen)
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, errors.New("secretbox: the encryption key was refused")
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, errors.New("secretbox: the cipher was not made")
	}
	return &Box{aead: aead}, nil
}

// Format makes a Box print as "secretbox.Box" under every fmt verb, so a log line or an error that is given
// one by mistake shows none of the cipher's state.
func (b *Box) Format(f fmt.State, _ rune) { _, _ = io.WriteString(f, "secretbox.Box") }

// Seal encrypts plaintext and returns version byte, a fresh random 12-byte nonce, then the ciphertext with its
// authentication tag. A new nonce is drawn for every call, so the same secret sealed twice differs. purpose is
// authenticated but not stored: Open must be given the same, so a value copied from one row to another, or
// from one add-on to another, does not open. It returns ErrNoKey on a nil Box.
func (b *Box) Seal(plaintext, purpose []byte) ([]byte, error) {
	if b == nil || b.aead == nil {
		return nil, ErrNoKey
	}
	nonce := make([]byte, b.aead.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return nil, errors.New("secretbox: no random nonce was made")
	}
	out := make([]byte, 0, 1+len(nonce)+len(plaintext)+b.aead.Overhead())
	out = append(out, formatVersion)
	out = append(out, nonce...)
	return b.aead.Seal(out, nonce, plaintext, purpose), nil
}

// Open decrypts a value made by Seal with the same purpose. It returns ErrNoKey on a nil Box and
// ErrCannotOpen for a wrong key, a changed value, a wrong purpose or a value of an unknown format.
func (b *Box) Open(sealed, purpose []byte) ([]byte, error) {
	if b == nil || b.aead == nil {
		return nil, ErrNoKey
	}
	ns := b.aead.NonceSize()
	if len(sealed) < 1+ns+b.aead.Overhead() || sealed[0] != formatVersion {
		return nil, ErrCannotOpen
	}
	plain, err := b.aead.Open(nil, sealed[1:1+ns], sealed[1+ns:], purpose)
	if err != nil {
		return nil, ErrCannotOpen
	}
	return plain, nil
}

// Load reads the encryption key from the file keyFile, or, when that is empty, from the credential
// CredentialName in credentialsDir (the value of CREDENTIALS_DIRECTORY, which systemd sets for a unit with
// LoadCredential= or LoadCredentialEncrypted=). The file holds the key as 64 hex characters, as
// "openssl rand -hex 32" prints them, with whitespace around them ignored.
//
// It returns ErrNotConfigured when neither is given and ErrKeyFileMissing when the file does not exist; both
// are wrapped errors the caller may treat as "no key yet". Anything else is a mistake in the setup and is
// returned for the server to refuse to start on: a file that is not a regular file, one that group or others
// can read or write (any of the 0077 bits; the check is skipped on Windows, which has no such bits), one that
// cannot be read, and one that is not 64 hex characters. The error names the source, never a path, and never
// repeats anything read from the file.
//
// The path is checked for being a regular file before it is opened, so a FIFO is refused and does not block
// the open. The mode is read from the open file, not from the path, so a file swapped between the check and
// the read is not the one that was checked.
func Load(keyFile, credentialsDir string) (*Box, error) {
	var path, source string
	switch {
	case keyFile != "":
		path, source = keyFile, "the encryption key file"
	case credentialsDir != "":
		path, source = filepath.Join(credentialsDir, CredentialName), "the "+CredentialName+" credential"
	default:
		return nil, ErrNotConfigured
	}
	// The path is checked before it is opened: opening a FIFO for reading blocks until a writer appears, so a
	// FIFO given as the key file would hang the server at start instead of being refused. The check on the open
	// file below stays, and is the one that holds if the path is swapped between the two.
	pre, err := os.Stat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, fmt.Errorf("%s: %w", source, ErrKeyFileMissing)
	}
	if err != nil {
		return nil, fmt.Errorf("%s cannot be opened: %s", source, reason(err))
	}
	if !pre.Mode().IsRegular() {
		return nil, fmt.Errorf("%s is not a regular file", source)
	}
	f, err := os.Open(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, fmt.Errorf("%s: %w", source, ErrKeyFileMissing)
	}
	if err != nil {
		return nil, fmt.Errorf("%s cannot be opened: %s", source, reason(err))
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return nil, fmt.Errorf("%s cannot be read: %s", source, reason(err))
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("%s is not a regular file", source)
	}
	if runtime.GOOS != "windows" && info.Mode().Perm()&0o077 != 0 {
		return nil, fmt.Errorf("%s is readable or writable by group or others (mode %04o): "+
			"set it to 0600 or 0400 and make the service user its owner", source, info.Mode().Perm())
	}
	raw, err := io.ReadAll(io.LimitReader(f, maxKeyFileLen+1))
	if err != nil {
		return nil, fmt.Errorf("%s cannot be read: %s", source, reason(err))
	}
	key, ok := parseKey(raw)
	if !ok {
		return nil, fmt.Errorf("%s does not hold a key: it must be %d hex characters, as \"openssl rand -hex %d\" prints them",
			source, 2*keyLen, keyLen)
	}
	return New(key)
}

// reason gives the cause of a file error without the path that *fs.PathError carries.
func reason(err error) string {
	var pe *fs.PathError
	if errors.As(err, &pe) {
		return pe.Err.Error()
	}
	return "an error occurred"
}

// parseKey decodes the text of a key file: 64 hex characters, with whitespace around them ignored.
func parseKey(raw []byte) ([]byte, bool) {
	if len(raw) > maxKeyFileLen {
		return nil, false
	}
	text := strings.TrimSpace(string(raw))
	if len(text) != 2*keyLen {
		return nil, false
	}
	key, err := hex.DecodeString(text)
	if err != nil {
		return nil, false
	}
	return key, true
}
