//go:build openbsd

package server

import "syscall"

// diskFree returns the bytes a non-root process can still use on the file system that holds path.
// OpenBSD names the statfs fields F_bavail and F_bsize, which is why it has a file of its own. known
// is always true here. A negative count (the reserve is overspent) reads as no space.
func diskFree(path string) (free uint64, known bool, err error) {
	var st syscall.Statfs_t
	if err := syscall.Statfs(path, &st); err != nil {
		return 0, true, err
	}
	avail := int64(st.F_bavail)
	if avail < 0 {
		return 0, true, nil
	}
	return uint64(avail) * uint64(st.F_bsize), true, nil
}
