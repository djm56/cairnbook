//go:build !(linux || darwin || freebsd || openbsd)

package server

// diskFree reports that free space cannot be read here: Windows and NetBSD (whose syscall package
// has no Statfs) are built, not supported servers, so the disk check is "unknown" and never fails
// readiness. The server and its database are supported on Linux and macOS.
func diskFree(path string) (free uint64, known bool, err error) {
	return 0, false, nil
}
