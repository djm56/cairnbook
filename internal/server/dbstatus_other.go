//go:build !unix

package server

import "os"

// checkStatusOwner does nothing on a platform with no file owner to read. The server and its
// database are supported on Unix; this keeps the package building elsewhere.
func checkStatusOwner(db string, fi os.FileInfo) error {
	return nil
}

// checkStatusLinks does nothing on a platform with no link count to read.
func checkStatusLinks(db string, fi os.FileInfo) error {
	return nil
}

// fileWritten reports whether the file's size or modification time differs between two looks. There is
// no change time to read here, so the check is weaker than on Unix, and limited by the resolution of
// the file system's timestamps.
func fileWritten(before, after os.FileInfo) bool {
	return before.Size() != after.Size() || !before.ModTime().Equal(after.ModTime())
}
