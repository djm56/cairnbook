//go:build unix

package server

import (
	"fmt"
	"os"
	"syscall"
)

// checkPruneDirSafe refuses a backup folder that another user could use to redirect a delete by
// name: one the running user does not own, or one writable by its group or by others. fi is the
// folder's FileInfo from os.Stat.
func checkPruneDirSafe(dir string, fi os.FileInfo) error {
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok {
		return fmt.Errorf("cannot read the owner of %s: nothing was deleted", dir)
	}
	if int(st.Uid) != os.Geteuid() {
		return fmt.Errorf("%s is not owned by the user running this command (uid %d): run prune as the user that owns the backup folder; nothing was deleted", dir, os.Geteuid())
	}
	if fi.Mode().Perm()&0o022 != 0 {
		return fmt.Errorf("%s is writable by its group or by others (mode %04o): a delete by name there can be redirected, so run chmod 0700 on it first; nothing was deleted", dir, fi.Mode().Perm())
	}
	return nil
}
