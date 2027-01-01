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

// TestOwnedByUserOrRoot: a file owned by the effective user or by root passes, one owned by anyone else does not,
// and an info with no Stat_t does not. A file the test makes is owned by the test user, so it passes.
func TestOwnedByUserOrRoot(t *testing.T) {
	p := filepath.Join(t.TempDir(), "f")
	if err := os.WriteFile(p, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(p)
	if err != nil {
		t.Fatal(err)
	}
	if !ownedByUserOrRoot(info) {
		t.Error("a file made by the test user was not accepted as owned by them")
	}
	euid := uint32(os.Geteuid())
	if !ownedByUserOrRoot(statInfo{info, &syscall.Stat_t{Uid: euid}}) || !ownedByUserOrRoot(statInfo{info, &syscall.Stat_t{Uid: 0}}) {
		t.Error("the effective user or root was not accepted as the owner")
	}
	// euid+1 is neither the effective user nor root, whoever runs the test.
	if ownedByUserOrRoot(statInfo{info, &syscall.Stat_t{Uid: euid + 1}}) {
		t.Error("a file owned by another user was accepted")
	}
	if ownedByUserOrRoot(statInfo{info, nil}) {
		t.Error("an info with no Stat_t was accepted")
	}
}
