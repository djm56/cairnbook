//go:build !unix

package secretbox

import "io/fs"

// ownedByUserOrRoot is the build for a system with no Unix owner: there are no group or other mode bits to
// judge either (Load skips that check on Windows), so the owner rule has nothing to add and accepts the file.
func ownedByUserOrRoot(fs.FileInfo) bool {
	return true
}
