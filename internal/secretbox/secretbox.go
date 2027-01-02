// Package secretbox encrypts the secrets the server stores, such as an add-on's provider API key (docs/PLAN.md
// M6.8 item 3, DESIGN §8.1). A backup holds the whole database, so a secret kept in it in clear text would be
// in every backup. The secret is sealed with AES-256-GCM under a key that is held outside the database, in a
// file only the service user can read, or in a systemd credential.
//
// The package imports no store and opens no listener. It holds no secret of its own to log: a Box prints as a
// fixed word whatever verb is used, and no error carries the text of a key file or of a sealed value.
package secretbox

import (
	"bytes"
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
	"syscall"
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
// can read or write (any of the 0077 bits; the check is skipped on Windows, which has no such bits; for the
// systemd credential only the 0037 bits count, so the 0440 that stat shows for systemd's copy, which is mode
// 0400 plus an ACL for the unit's user, is accepted, but only when root owns the file: group read on a file
// that anyone else owns is refused, as is group write or group execute on any), one that cannot be read, and
// one that is not 64 hex characters. The error names the source, never a path, and never repeats anything read
// from the file.
//
// A pre-check refuses a non-regular path before any open, so a device, a socket or a FIFO is never opened. The
// open's own fstat is what counts: the file is opened with O_NONBLOCK, which keeps a FIFO swapped in after the
// pre-check from blocking the open, and its kind and mode are read from the open file, not from the path. So the
// file whose kind and mode were checked is the file that is read, and a FIFO that got there after the pre-check
// is refused and not read. The bytes read from the file are cleared once the key is parsed.
func Load(keyFile, credentialsDir string) (*Box, error) {
	var path, source string
	// forbidden is the set of mode bits that make a key file unacceptable. The default refuses every bit for group
	// and others (0077): for a file named by --secret-key-file, nothing else vouches for who can reach it.
	forbidden := fs.FileMode(0o077)
	switch {
	case keyFile != "":
		path, source = keyFile, "the encryption key file"
	case credentialsDir != "":
		path, source = filepath.Join(credentialsDir, CredentialName), "the "+CredentialName+" credential"
		// A credential in $CREDENTIALS_DIRECTORY is the copy systemd makes for the unit (LoadCredential=). Per
		// systemd's source (src/core/exec-credential.c, write_credential), the copy is set to mode 0400 first, and
		// then the unit's user is given read access through an ACL entry (fd_add_uid_acl_permission); only when
		// the file system has no ACLs does systemd chown the copy to that user instead, and that copy stays 0400.
		// So only a root-owned copy with an ACL shows group bits, and they are the ACL mask (r--), not the
		// owning group's own rights, which stay none: a mode of 0440 on a root-owned credential is 0400 plus an
		// ACL for the service user, and no group member can read it. That is why group read is accepted here,
		// for a root-owned file only (see below). Group write, group execute and every bit for others are
		// refused (mask 0037).
		forbidden = 0o037
	default:
		return nil, ErrNotConfigured
	}
	f, info, err := openKeyFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, fmt.Errorf("%s: %w", source, ErrKeyFileMissing)
	}
	if errors.Is(err, errNotRegular) {
		return nil, fmt.Errorf("%s is not a regular file", source)
	}
	if err != nil {
		return nil, fmt.Errorf("%s cannot be opened: %s", source, reason(err))
	}
	defer f.Close()
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("%s is not a regular file", source)
	}
	if runtime.GOOS != "windows" && info.Mode().Perm()&forbidden != 0 {
		if keyFile == "" {
			return nil, fmt.Errorf("%s is writable or executable by group, or readable, writable or executable by others (mode %04o): "+
				"a credential may show group read only (systemd's own copy is mode 0400 plus an ACL for the unit's user, "+
				"and the group bits show the ACL mask); any other group bit, and every bit for others, is refused",
				source, info.Mode().Perm())
		}
		return nil, fmt.Errorf("%s is readable or writable by group or others (mode %04o): "+
			"set it to 0600 or 0400 and make the service user its owner", source, info.Mode().Perm())
	}
	// Group read on the credential is accepted only for a file root owns: systemd sets mode 0400 before it adds
	// the ACL or falls back to chown, so the only copy that shows group bits is root's, with an ACL. The copy
	// chowned to the unit's user, and the copy of a `systemd --user` manager, are 0400. Without this rule, any
	// start with CREDENTIALS_DIRECTORY set (by hand, in a container, under another supervisor) would take a
	// group-readable file that someone else owns. Two limits remain, and the check does not close them: a
	// root-owned file with real group read and no ACL is still accepted (the ACL is not read: there is no
	// portable way to do it without cgo), and the rule adds nothing when the server itself runs as root.
	if keyFile == "" && runtime.GOOS != "windows" && info.Mode().Perm()&0o070 != 0 && !ownedByRoot(info) {
		return nil, fmt.Errorf("%s is readable by group and is not owned by root: "+
			"a group-readable credential is accepted only when root owns it, as systemd's copy with an ACL is", source)
	}
	raw, err := io.ReadAll(io.LimitReader(f, maxKeyFileLen+1))
	// The bytes of the file are the key in text form: clear them as soon as the key is parsed (or the read
	// failed part way), so they do not stay in memory longer than needed.
	defer clear(raw)
	if err != nil {
		return nil, fmt.Errorf("%s cannot be read: %s", source, reason(err))
	}
	key, ok := parseKey(raw)
	defer clear(key) // New copies the key into the cipher, so this slice is not needed after it
	if !ok {
		return nil, fmt.Errorf("%s does not hold a key: it must be %d hex characters, as \"openssl rand -hex %d\" prints them",
			source, 2*keyLen, keyLen)
	}
	return New(key)
}

// errNotRegular is what openKeyFile returns for a path that holds something other than a regular file, found
// before any open. Load turns it into the "is not a regular file" message.
var errNotRegular = errors.New("not a regular file")

// openKeyFile opens path for reading without waiting and returns the open file with its mode, read from the
// open file and not from the path. It first stats the path and, when something exists there that is not a
// regular file (a device, a socket, a directory, a FIFO), returns errNotRegular before any open, so opening
// such a file cannot have side effects. That pre-check is a fast refusal only: the fstat of the open file is
// what counts, and it still catches a file swapped in after the pre-check. O_NONBLOCK is what keeps a FIFO
// swapped in after the pre-check from hanging the open: opening a FIFO for reading otherwise blocks until a
// writer appears. The caller refuses any open file that is not regular, so such a FIFO is never read. On a
// regular file O_NONBLOCK changes nothing. A stat error, including a missing path, is left for the open to
// report. The caller closes the file. The errors are those of the open and the fstat, and carry the path.
func openKeyFile(path string) (*os.File, fs.FileInfo, error) {
	if pre, err := os.Stat(path); err == nil && !pre.Mode().IsRegular() {
		return nil, nil, errNotRegular
	}
	return openNonBlocking(path)
}

// openNonBlocking is the open and fstat half of openKeyFile, with no check of the path before it. It is a
// separate function so a test can reach the case the pre-check cannot: a FIFO swapped in after it.
func openNonBlocking(path string) (*os.File, fs.FileInfo, error) {
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, nil, err
	}
	info, err := f.Stat()
	if err != nil {
		f.Close()
		return nil, nil, err
	}
	return f, info, nil
}

// reason gives the cause of a file error without the path that *fs.PathError carries.
func reason(err error) string {
	var pe *fs.PathError
	if errors.As(err, &pe) {
		return pe.Err.Error()
	}
	return "an error occurred"
}

// parseKey decodes the text of a key file: 64 hex characters, with whitespace around them ignored. It works on
// the bytes and makes no string of the text, so the caller can clear raw and the returned key and no copy of the
// key is left behind.
func parseKey(raw []byte) ([]byte, bool) {
	if len(raw) > maxKeyFileLen {
		return nil, false
	}
	text := bytes.TrimSpace(raw)
	if len(text) != 2*keyLen {
		return nil, false
	}
	key := make([]byte, keyLen)
	if _, err := hex.Decode(key, text); err != nil {
		clear(key) // a part decoded before the bad character
		return nil, false
	}
	return key, true
}
