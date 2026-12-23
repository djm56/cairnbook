//go:build unix

package server

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"
)

// TestPruneRefusesAFolderOthersCanWrite checks that a folder writable by its group or by others
// is refused before anything is read or deleted, in a dry run and with --apply.
func TestPruneRefusesAFolderOthersCanWrite(t *testing.T) {
	for _, mode := range []os.FileMode{0o770, 0o707, 0o720} {
		dir := pruneDir(t)
		fillCopies(t, dir, []time.Time{
			time.Date(2026, 12, 23, 2, 30, 0, 0, time.UTC),
			time.Date(2026, 12, 1, 2, 30, 0, 0, time.UTC),
		})
		if err := os.Chmod(dir, mode); err != nil {
			t.Fatal(err)
		}
		for _, apply := range []bool{false, true} {
			_, err := Prune(context.Background(), PruneOptions{Dir: dir, KeepDaily: 1, Apply: apply})
			if err == nil || !strings.Contains(err.Error(), "writable by its group or by others") {
				t.Errorf("mode %04o apply=%v: err = %v, want the writable-folder refusal", mode, apply, err)
			}
		}
		if got := len(listNames(t, dir)); got != 2 {
			t.Errorf("mode %04o: %d files left, want 2", mode, got)
		}
		_ = os.Chmod(dir, 0o700)
	}
}
