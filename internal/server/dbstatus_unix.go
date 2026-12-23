//go:build unix

package server

import (
	"fmt"
	"os"
	"syscall"
)

// checkStatusOwner refuses a database file that the user running the command does not own. A run as
// another user, root above all, could create a -shm or -wal beside the live file that is owned by that
// user, and the server, running as the service user, could then fail to open it. fi is the file's
// FileInfo from os.Stat.
func checkStatusOwner(db string, fi os.FileInfo) error {
	return checkStatusOwnerAs(db, fi, os.Geteuid())
}

// checkStatusOwnerAs is checkStatusOwner for the effective user id euid, so a test can name a user
// other than itself.
func checkStatusOwnerAs(db string, fi os.FileInfo, euid int) error {
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok {
		return fmt.Errorf("cannot read the owner of %s: db status was not run", db)
	}
	if int(st.Uid) != euid {
		return fmt.Errorf("%s is owned by uid %d, not by the user running this command (uid %d): run db status as the user that owns the database, the service user, for example sudo -u cairnbook cairnbook db status --db %s", db, st.Uid, euid, db)
	}
	return nil
}
