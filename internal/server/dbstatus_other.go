//go:build !unix

package server

import "os"

// checkStatusOwner does nothing on a platform with no file owner to read. The server and its
// database are supported on Unix; this keeps the package building elsewhere.
func checkStatusOwner(db string, fi os.FileInfo) error {
	return nil
}
