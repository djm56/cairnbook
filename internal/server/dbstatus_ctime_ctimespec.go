//go:build darwin || freebsd || netbsd || ios

package server

import "syscall"

// statCtime is the change time of a file from its Stat_t, in seconds and nanoseconds. The field is
// named Ctimespec on darwin, ios, freebsd and netbsd, and Ctim on every other Unix, dragonfly and
// openbsd included (dbstatus_ctime_ctim.go). Each name was checked against the syscall package's
// ztypes file for the system.
func statCtime(st *syscall.Stat_t) (int64, int64) {
	return int64(st.Ctimespec.Sec), int64(st.Ctimespec.Nsec)
}
