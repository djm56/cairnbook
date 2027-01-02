//go:build !unix

package secretbox

import (
	"io/fs"
	"runtime"
)

// ownedByRoot is the build for a system with no Unix owner. On Windows there are no group or other mode bits to
// judge either (Load skips that check there), so the owner rule has nothing to add and accepts the file. Any
// other system without a Unix owner (plan9, js/wasm, wasip1) cannot show that root owns the file, so it answers
// false and Load refuses group bits on the credential, as it does for the flag path.
func ownedByRoot(fs.FileInfo) bool {
	return runtime.GOOS == "windows"
}
