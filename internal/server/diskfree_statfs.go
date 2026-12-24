//go:build linux || darwin || freebsd

package server

import "syscall"

// diskFree returns the bytes a non-root process can still use on the file system that holds path
// (statfs: available blocks times the block size, so the root-only reserve is not counted). known
// is always true here. The fields differ in type between these systems (Bsize is int64, uint32 or
// uint64; Bavail is uint64 or, on FreeBSD, int64 and negative when the reserve is overspent), so
// both are converted, and a negative count reads as no space.
func diskFree(path string) (free uint64, known bool, err error) {
	var st syscall.Statfs_t
	if err := syscall.Statfs(path, &st); err != nil {
		return 0, true, err
	}
	avail := int64(st.Bavail)
	if avail < 0 {
		return 0, true, nil
	}
	return uint64(avail) * uint64(st.Bsize), true, nil
}
