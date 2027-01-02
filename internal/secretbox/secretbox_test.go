package secretbox

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// The encryption keys below are obviously fake: a repeated digit, never a key anyone uses.
const (
	fakeKeyHex  = "1111111111111111111111111111111111111111111111111111111111111111"
	otherKeyHex = "2222222222222222222222222222222222222222222222222222222222222222"
)

// writeKeyFile writes text to a new file with exactly the given mode (chmod, so the umask does not decide)
// and returns its path.
func writeKeyFile(t *testing.T, text string, mode os.FileMode) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "key")
	if err := os.WriteFile(p, []byte(text), mode); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(p, mode); err != nil {
		t.Fatal(err)
	}
	return p
}

// boxOf loads a Box from a 0600 file that holds keyHex.
func boxOf(t *testing.T, keyHex string) *Box {
	t.Helper()
	b, err := Load(writeKeyFile(t, keyHex+"\n", 0o600), "")
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// TestSealOpenRoundTrip: a value opens to what was sealed, a fresh nonce makes two seals of the same value
// differ, and the sealed bytes do not contain the plaintext.
func TestSealOpenRoundTrip(t *testing.T) {
	b := boxOf(t, fakeKeyHex)
	plain := []byte("fake-provider-key-0000")
	purpose := []byte("addon/demo")
	one, err := b.Seal(plain, purpose)
	if err != nil {
		t.Fatal(err)
	}
	two, err := b.Seal(plain, purpose)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Equal(one, two) {
		t.Error("two seals of the same value are equal: the nonce is not fresh")
	}
	if bytes.Contains(one, plain) || bytes.Contains(one, []byte("0000")) {
		t.Error("the sealed value holds the plaintext")
	}
	got, err := b.Open(one, purpose)
	if err != nil || !bytes.Equal(got, plain) {
		t.Fatalf("Open = %q, %v; want the plaintext", got, err)
	}
}

// TestOpenRefusesWhatIsNotTheSameKeyValueAndPurpose: a wrong key, a changed byte, a different purpose, a
// value cut short and a value of an unknown format all fail with ErrCannotOpen, which says nothing of the value.
func TestOpenRefusesWhatIsNotTheSameKeyValueAndPurpose(t *testing.T) {
	b := boxOf(t, fakeKeyHex)
	sealed, err := b.Seal([]byte("fake-provider-key-0000"), []byte("addon/a"))
	if err != nil {
		t.Fatal(err)
	}
	flipped := append([]byte(nil), sealed...)
	flipped[len(flipped)-1] ^= 1
	otherVersion := append([]byte(nil), sealed...)
	otherVersion[0] = 9
	for name, c := range map[string]struct {
		box     *Box
		sealed  []byte
		purpose string
	}{
		"a wrong key":         {boxOf(t, otherKeyHex), sealed, "addon/a"},
		"a changed byte":      {b, flipped, "addon/a"},
		"another purpose":     {b, sealed, "addon/b"},
		"a truncated value":   {b, sealed[:10], "addon/a"},
		"an empty value":      {b, nil, "addon/a"},
		"an unknown format":   {b, otherVersion, "addon/a"},
		"the right one works": {b, sealed, "addon/a"},
	} {
		_, err := c.box.Open(c.sealed, []byte(c.purpose))
		if name == "the right one works" {
			if err != nil {
				t.Errorf("%s: %v", name, err)
			}
			continue
		}
		if !errors.Is(err, ErrCannotOpen) {
			t.Errorf("%s: err = %v, want ErrCannotOpen", name, err)
		}
	}
}

// TestNoBoxHoldsNoKey: a nil Box seals and opens nothing, and says so.
func TestNoBoxHoldsNoKey(t *testing.T) {
	var b *Box
	if _, err := b.Seal([]byte("x"), nil); !errors.Is(err, ErrNoKey) {
		t.Errorf("Seal on nil: %v", err)
	}
	if _, err := b.Open([]byte("x"), nil); !errors.Is(err, ErrNoKey) {
		t.Errorf("Open on nil: %v", err)
	}
}

// TestNewTakesOnlyA32ByteKey: any other length is refused.
func TestNewTakesOnlyA32ByteKey(t *testing.T) {
	for _, n := range []int{0, 16, 31, 33, 64} {
		if _, err := New(make([]byte, n)); err == nil {
			t.Errorf("a %d-byte key was accepted", n)
		}
	}
	if _, err := New(make([]byte, 32)); err != nil {
		t.Errorf("a 32-byte key: %v", err)
	}
}

// TestABoxPrintsAsAWord: under every verb a Box prints the same fixed word, so a Box handed to a logger by
// mistake shows no state of the cipher.
func TestABoxPrintsAsAWord(t *testing.T) {
	b := boxOf(t, fakeKeyHex)
	for _, verb := range []string{"%v", "%+v", "%#v", "%s", "%d", "%x"} {
		if got := fmt.Sprintf(verb, b); got != "secretbox.Box" {
			t.Errorf("%s printed %q", verb, got)
		}
	}
}

// TestLoadReadsAKeyFile: a file of 64 hex characters at 0600 or 0400 loads, with or without a newline or
// surrounding space, and the key it holds is the one that seals and opens.
func TestLoadReadsAKeyFile(t *testing.T) {
	for name, c := range map[string]struct {
		text string
		mode os.FileMode
	}{
		"0600":               {fakeKeyHex, 0o600},
		"0400":               {fakeKeyHex, 0o400},
		"a trailing newline": {fakeKeyHex + "\n", 0o600},
		"space around":       {"  " + fakeKeyHex + " \r\n", 0o600},
	} {
		b, err := Load(writeKeyFile(t, c.text, c.mode), "")
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		s, err := b.Seal([]byte("v"), nil)
		if err != nil {
			t.Fatal(err)
		}
		if got, err := boxOf(t, fakeKeyHex).Open(s, nil); err != nil || string(got) != "v" {
			t.Errorf("%s: the loaded key is not the one in the file: %q, %v", name, got, err)
		}
	}
}

// TestLoadRefusesALooseFile: a key file that group or others can read or write is refused, whichever bit it
// is, and the message gives the mode and the fix and no key text.
func TestLoadRefusesALooseFile(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows has no group and other mode bits")
	}
	for _, mode := range []os.FileMode{0o644, 0o640, 0o604, 0o620, 0o602, 0o660, 0o666, 0o440, 0o404} {
		_, err := Load(writeKeyFile(t, fakeKeyHex, mode), "")
		if err == nil {
			t.Errorf("mode %04o was accepted", mode)
			continue
		}
		if errors.Is(err, ErrKeyFileMissing) || errors.Is(err, ErrNotConfigured) {
			t.Errorf("mode %04o is a soft error: %v; the server must refuse to start on it", mode, err)
		}
		if !strings.Contains(err.Error(), "group or others") || !strings.Contains(err.Error(), "0600") || strings.Contains(err.Error(), "1111") {
			t.Errorf("mode %04o: message = %q", mode, err)
		}
	}
}

// TestLoadCredentialModes: a systemd credential owned by the test user is accepted at 0400 and 0600 (systemd's copy
// chowned to the unit's user is 0400), and refused when it has any group bit (a group-readable credential is
// accepted only when root owns it: systemd's copy with an ACL, mode 0400 plus an ACL whose mask is in the group
// bits), when group can write or execute it, or when others have any access. The group-read refusal names the
// owner rule. The accepted case of a root-owned 0440 file cannot be made without root; the owner check itself is
// TestOwnedByRoot's (owner_unix_test.go). The same 0440 file is refused as a --secret-key-file, which keeps the
// strict rule.
func TestLoadCredentialModes(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows has no group and other mode bits")
	}
	// A file made by root is root's, and group read is accepted for it, so only the owner-dependent group-read
	// cases below are left out under root; the bit cases and the flag path still run.
	isRoot := os.Geteuid() == 0
	credAt := func(mode os.FileMode) string {
		dir := t.TempDir()
		p := filepath.Join(dir, CredentialName)
		if err := os.WriteFile(p, []byte(fakeKeyHex), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(p, mode); err != nil {
			t.Fatal(err)
		}
		return dir
	}
	for _, mode := range []os.FileMode{0o400, 0o600} {
		if _, err := Load("", credAt(mode)); err != nil {
			t.Errorf("credential mode %04o was refused: %v", mode, err)
		}
	}
	// Group read on a file the test user owns: refused for its owner, not for its bits.
	for _, mode := range []os.FileMode{0o440, 0o640} {
		if isRoot {
			break
		}
		_, err := Load("", credAt(mode))
		if err == nil || !strings.Contains(err.Error(), "not owned by root") || strings.Contains(err.Error(), "1111") {
			t.Errorf("credential mode %04o owned by the test user: err = %v, want the refusal that names root as the owner", mode, err)
		}
	}
	// Group execute is refused by its bits, with or without group read, whoever owns the file.
	for _, mode := range []os.FileMode{0o410, 0o450, 0o510} {
		_, err := Load("", credAt(mode))
		if err == nil || !strings.Contains(err.Error(), "executable by group") {
			t.Errorf("credential mode %04o: err = %v, want a refusal for group execute", mode, err)
		}
	}
	for _, mode := range []os.FileMode{0o460, 0o420, 0o444, 0o404, 0o644, 0o602, 0o666} {
		_, err := Load("", credAt(mode))
		if err == nil || errors.Is(err, ErrKeyFileMissing) || errors.Is(err, ErrNotConfigured) {
			t.Errorf("credential mode %04o: err = %v, want a hard refusal", mode, err)
			continue
		}
		if strings.Contains(err.Error(), "1111") {
			t.Errorf("credential mode %04o: the message repeats the key: %v", mode, err)
		}
	}
	// The flag path stays strict: the mode that is fine for the credential is not fine for a named file.
	if _, err := Load(writeKeyFile(t, fakeKeyHex, 0o440), ""); err == nil {
		t.Error("a key file at 0440 was accepted: only the systemd credential may be group-readable")
	}
}

// TestLoadRefusesACharacterDeviceBeforeOpeningIt: a path that holds a character device (/dev/null) is refused
// as "not a regular file", by the pre-check, and is not a soft "no key yet" error.
func TestLoadRefusesACharacterDeviceBeforeOpeningIt(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows has no /dev/null")
	}
	_, err := Load("/dev/null", "")
	if err == nil || !strings.Contains(err.Error(), "not a regular file") {
		t.Fatalf("a character device: err = %v, want \"not a regular file\"", err)
	}
	if errors.Is(err, ErrKeyFileMissing) || errors.Is(err, ErrNotConfigured) {
		t.Errorf("a character device is a soft error: %v", err)
	}
	if strings.Contains(err.Error(), "/dev/null") {
		t.Errorf("the message names the path: %v", err)
	}
}

// TestLoadSoftAndHardFailures: nothing configured and a file that does not exist are the two "no key yet"
// answers; a directory, a file with the wrong content and an oversized file are mistakes. None of the messages
// holds the path or any text of the file.
func TestLoadSoftAndHardFailures(t *testing.T) {
	if _, err := Load("", ""); !errors.Is(err, ErrNotConfigured) {
		t.Errorf("nothing given: %v", err)
	}
	dir := t.TempDir()
	if _, err := Load(filepath.Join(dir, "absent-file"), ""); !errors.Is(err, ErrKeyFileMissing) {
		t.Errorf("a missing file: %v", err)
	} else if strings.Contains(err.Error(), "absent-file") {
		t.Errorf("the message names the path: %v", err)
	}
	if _, err := Load("", dir); !errors.Is(err, ErrKeyFileMissing) {
		t.Errorf("a credentials directory with no credential: %v", err)
	}
	if err := os.Chmod(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(dir, ""); err == nil || errors.Is(err, ErrKeyFileMissing) {
		t.Errorf("a directory as the key file: %v", err)
	}
	secretish := "FAKE-NOT-A-KEY-but-sensitive-looking-text"
	for name, text := range map[string]string{
		"too short":    fakeKeyHex[:62],
		"too long":     fakeKeyHex + "11",
		"not hex":      strings.Repeat("g", 64),
		"words":        secretish,
		"empty":        "",
		"two keys":     fakeKeyHex + "\n" + otherKeyHex,
		"a big file":   strings.Repeat("1", 5000),
		"binary bytes": strings.Repeat("\x00", 32),
	} {
		_, err := Load(writeKeyFile(t, text, 0o600), "")
		if err == nil || errors.Is(err, ErrKeyFileMissing) || errors.Is(err, ErrNotConfigured) {
			t.Errorf("%s: err = %v, want a hard error", name, err)
			continue
		}
		if strings.Contains(err.Error(), "FAKE") || strings.Contains(err.Error(), "1111") || strings.Contains(err.Error(), "gggg") {
			t.Errorf("%s: the message repeats the file: %v", name, err)
		}
	}
}

// TestLoadReadsTheSystemdCredential: with no key file named, the credential cairnbook-secret-key in the
// credentials directory is read, under the same rules; a named key file wins over the directory.
func TestLoadReadsTheSystemdCredential(t *testing.T) {
	dir := t.TempDir()
	cred := filepath.Join(dir, CredentialName)
	if err := os.WriteFile(cred, []byte(fakeKeyHex), 0o400); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(cred, 0o400); err != nil {
		t.Fatal(err)
	}
	b, err := Load("", dir)
	if err != nil {
		t.Fatal(err)
	}
	sealed, _ := b.Seal([]byte("v"), nil)
	if _, err := boxOf(t, fakeKeyHex).Open(sealed, nil); err != nil {
		t.Errorf("the credential is not the key in the file: %v", err)
	}

	// The key file is used when both are given: it holds another key, so a value sealed by the credential's
	// key does not open.
	other := writeKeyFile(t, otherKeyHex, 0o600)
	b2, err := Load(other, dir)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := b2.Open(sealed, nil); !errors.Is(err, ErrCannotOpen) {
		t.Errorf("the credentials directory won over the key file: %v", err)
	}
	if runtime.GOOS != "windows" {
		if err := os.Chmod(cred, 0o644); err != nil {
			t.Fatal(err)
		}
		if _, err := Load("", dir); err == nil || errors.Is(err, ErrKeyFileMissing) {
			t.Errorf("a loose credential file was accepted: %v", err)
		}
	}
}
