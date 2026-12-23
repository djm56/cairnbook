//go:build unix && !darwin && !freebsd && !netbsd && !ios

package server

import "syscall"

// statCtime is the change time of a file from its Stat_t, in seconds and nanoseconds. The field is
// named Ctim on linux, dragonfly, openbsd, solaris, illumos and aix, and Ctimespec on darwin, ios,
// freebsd and netbsd (dbstatus_ctime_ctimespec.go). Each name was checked against the syscall
// package's ztypes file for the system.
func statCtime(st *syscall.Stat_t) (int64, int64) {
	return int64(st.Ctim.Sec), int64(st.Ctim.Nsec)
}
