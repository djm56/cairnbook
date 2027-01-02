//go:build unix

package secretbox

import (
	"io/fs"
	"syscall"
)

// ownedByRoot reports whether the open file described by info is owned by root (uid 0). A file whose owner
// cannot be read from info is not accepted.
//
// It backs the looser rule for a systemd credential: the group bits of that file are accepted only when root
// owns it. systemd's write_credential sets mode 0400 before it adds the unit user's ACL or falls back to chown,
// so the only copy that shows group bits (the ACL mask) is root's; a copy chowned to the unit's user, and a copy
// made by a `systemd --user` manager, are 0400. It does not read the ACL, so a root-owned file with real group
// read and no ACL passes, and when the server runs as root it adds nothing.
func ownedByRoot(info fs.FileInfo) bool {
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return false
	}
	return st.Uid == 0
}
