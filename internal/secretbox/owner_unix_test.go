//go:build unix

package secretbox

import (
	"io/fs"
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

// statInfo is a fs.FileInfo whose Sys is a chosen Stat_t, so a test can give a file an owner it could not
// make with chown without being root.
type statInfo struct {
	fs.FileInfo
	st *syscall.Stat_t
}

// Sys returns the chosen Stat_t, or nil when none was chosen (not a typed nil pointer).
func (s statInfo) Sys() any {
	if s.st == nil {
		return nil
	}
	return s.st
}

// TestOwnedByRoot: a file owned by root passes, one owned by anyone else does not (the effective user included:
// systemd's copy that the unit's user owns is mode 0400 and has no group bits to accept), and an info with no
// Stat_t does not. A file the test makes is owned by the test user, so it passes only when the test runs as root.
func TestOwnedByRoot(t *testing.T) {
	p := filepath.Join(t.TempDir(), "f")
	if err := os.WriteFile(p, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(p)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := ownedByRoot(info), os.Geteuid() == 0; got != want {
		t.Errorf("a file made by the test user (euid %d): ownedByRoot = %v, want %v", os.Geteuid(), got, want)
	}
	if !ownedByRoot(statInfo{info, &syscall.Stat_t{Uid: 0}}) {
		t.Error("root was not accepted as the owner")
	}
	// The effective user is not accepted unless it is root, whoever runs the test; and uid 1 is never root.
	if euid := uint32(os.Geteuid()); euid != 0 && ownedByRoot(statInfo{info, &syscall.Stat_t{Uid: euid}}) {
		t.Error("a file owned by the effective user was accepted as root's")
	}
	if ownedByRoot(statInfo{info, &syscall.Stat_t{Uid: 1}}) {
		t.Error("a file owned by another user was accepted")
	}
	if ownedByRoot(statInfo{info, nil}) {
		t.Error("an info with no Stat_t was accepted")
	}
}
