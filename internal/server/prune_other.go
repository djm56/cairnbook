//go:build !unix

package server

import "os"

// checkPruneDirSafe does nothing on a platform with no owner or group-write bits to read. The
// server and its backups are supported on Unix; this keeps the package building elsewhere.
func checkPruneDirSafe(dir string, fi os.FileInfo) error {
	return nil
}
