//go:build unix

package secretbox

import (
	"io/fs"
	"os"
	"syscall"
)

// ownedByUserOrRoot reports whether the open file described by info is owned by the process's effective user
// or by root. A file whose owner cannot be read from info is not accepted.
//
// It backs the looser rule for a systemd credential: the group bits of that file are accepted only when the
// file is one the server's own user (or root, who made the copy) owns, so a group-readable file that someone
// else owns is never taken for systemd's copy.
func ownedByUserOrRoot(info fs.FileInfo) bool {
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return false
	}
	return int(st.Uid) == os.Geteuid() || st.Uid == 0
}
