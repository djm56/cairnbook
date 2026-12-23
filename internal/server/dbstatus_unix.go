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

// checkStatusLinks refuses a database file with more than one hard link. SQLite names the -wal and
// -shm from the name it is given, so a second name for a live database has none beside it: the run
// would take the immutable open, miss the commits held in the WAL, and report a read of the file alone.
// SQLite itself only logs a warning for such a file. fi is the file's FileInfo from os.Lstat.
func checkStatusLinks(db string, fi os.FileInfo) error {
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok {
		return nil
	}
	if n := uint64(st.Nlink); n > 1 {
		// The count belongs to the file, not to a name, so every name for it is refused, the server's own
		// included. What fixes it is removing the other names. The message says which name to keep, since
		// the run may have been given an alias, and removing the server's own path would take the live
		// database away from the running server.
		return fmt.Errorf("%s has %d hard links and is refused at every name: keep the path the server is started with (its --db) and remove the other names; never remove the server's own path. find <folder> -samefile %s lists them", db, n, db)
	}
	return nil
}

// fileWritten reports whether the file looks written between two looks at it: its size, its
// modification time or, which a write always moves and utimes cannot set back, its change time differ.
// Its limit is the resolution of the file system's timestamps: a write in the same tick as the last
// earlier one (about 1 to 10 ms on Linux, 1 s on some file systems), or a stale attribute cache on a
// network file system, can leave all three as they were.
func fileWritten(before, after os.FileInfo) bool {
	if before.Size() != after.Size() || !before.ModTime().Equal(after.ModTime()) {
		return true
	}
	b, bok := before.Sys().(*syscall.Stat_t)
	a, aok := after.Sys().(*syscall.Stat_t)
	if !bok || !aok {
		return false
	}
	bs, bn := statCtime(b)
	as, an := statCtime(a)
	return bs != as || bn != an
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
