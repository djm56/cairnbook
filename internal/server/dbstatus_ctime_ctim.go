//go:build unix && !darwin && !dragonfly && !freebsd && !netbsd && !ios

package server

import "syscall"

// statCtime is the change time of a file from its Stat_t, in seconds and nanoseconds. The field is
// named Ctim on these systems and Ctimespec on the BSDs and macOS (dbstatus_ctime_ctimespec.go).
func statCtime(st *syscall.Stat_t) (int64, int64) {
	return int64(st.Ctim.Sec), int64(st.Ctim.Nsec)
}
