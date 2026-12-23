//go:build darwin || dragonfly || freebsd || netbsd || ios

package server

import "syscall"

// statCtime is the change time of a file from its Stat_t, in seconds and nanoseconds. The field is
// named Ctimespec on these systems and Ctim on the others (dbstatus_ctime_ctim.go).
func statCtime(st *syscall.Stat_t) (int64, int64) {
	return int64(st.Ctimespec.Sec), int64(st.Ctimespec.Nsec)
}
