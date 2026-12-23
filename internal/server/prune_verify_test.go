package server

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/djm56/cairnbook/internal/store"
)

// walCopy makes the newest copy of a prune test as a database whose header says WAL, the journal
// mode the store gives every file it opens, with no -wal or -shm beside it. It also makes an older
// empty copy. It returns the newest copy's path.
func walCopy(t *testing.T, dir string) string {
	t.Helper()
	newest := filepath.Join(dir, copyFile(time.Date(2026, 12, 23, 2, 30, 0, 0, time.UTC)))
	// The database is made in a plain folder and its bytes copied in: the store's own Open reads a
	// plain DSN up to the first "?", so it cannot make a file in a folder named with one.
	made := filepath.Join(t.TempDir(), "made.db")
	seedDB(t, made, "alpha")
	hdr, err := os.ReadFile(made)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(newest, hdr, 0o600); err != nil {
		t.Fatal(err)
	}
	// Bytes 18 and 19 of the header are the file-format versions; 2 means WAL.
	if hdr[18] != 2 || hdr[19] != 2 {
		t.Fatalf("the test copy is not in WAL mode: header bytes 18-19 = %d %d", hdr[18], hdr[19])
	}
	old := filepath.Join(dir, copyFile(time.Date(2026, 12, 1, 2, 30, 0, 0, time.UTC)))
	if err := os.WriteFile(old, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	return newest
}

// TestPruneCheckLeavesNoSideFilesOnAWALCopy checks that the integrity check of a WAL-mode newest
// copy creates no -wal, -shm or -journal file and does not change the copy, in a dry run and with
// --apply. The folder listing is compared before and after, and so are the copy's bytes and mtime.
func TestPruneCheckLeavesNoSideFilesOnAWALCopy(t *testing.T) {
	dir := pruneDir(t)
	newest := walCopy(t, dir)
	before := listNames(t, dir)
	bytesBefore, err := os.ReadFile(newest)
	if err != nil {
		t.Fatal(err)
	}
	fiBefore, err := os.Stat(newest)
	if err != nil {
		t.Fatal(err)
	}
	for _, apply := range []bool{false, true} {
		if _, err := Prune(context.Background(), PruneOptions{Dir: dir, KeepDaily: 1, Apply: apply}); err != nil {
			t.Fatalf("apply=%v: %v", apply, err)
		}
		want := before
		if apply {
			want = []string{filepath.Base(newest)}
		}
		if got := listNames(t, dir); !slices.Equal(got, want) {
			t.Fatalf("apply=%v: the folder holds %v, want %v", apply, got, want)
		}
		bytesAfter, err := os.ReadFile(newest)
		if err != nil || !bytes.Equal(bytesBefore, bytesAfter) {
			t.Fatalf("apply=%v: the newest copy's bytes changed (%v)", apply, err)
		}
		fiAfter, err := os.Stat(newest)
		if err != nil || !fiAfter.ModTime().Equal(fiBefore.ModTime()) {
			t.Fatalf("apply=%v: the newest copy's mtime changed (%v)", apply, err)
		}
	}
}

// TestPruneCheckDoesNotCheckpointAWalBesideTheCopy checks that a -wal that already sits beside the
// newest copy, with real frames in it, is neither replayed nor checkpointed into the copy: the copy
// and the -wal keep their bytes, the copy keeps its mtime, and no -shm appears.
func TestPruneCheckDoesNotCheckpointAWalBesideTheCopy(t *testing.T) {
	dir := pruneDir(t)
	newest := walCopy(t, dir)

	// Make a -wal with frames in it: hold a store open on a snapshot of the copy, add a key, and read
	// the -wal before the close folds it away. The frames are not the copy's, which is the point: if
	// anything replayed them, the copy would change.
	src := filepath.Join(t.TempDir(), "src.db")
	snapshot, err := os.ReadFile(newest)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(src, snapshot, 0o600); err != nil {
		t.Fatal(err)
	}
	st, err := store.Open(src)
	if err != nil {
		t.Fatal(err)
	}
	addKeyNamed(t, st, "beta")
	wal, err := os.ReadFile(src + "-wal")
	if err != nil || len(wal) <= 32 {
		t.Fatalf("no frames in the source -wal: %d bytes, %v", len(wal), err)
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(newest+"-wal", wal, 0o600); err != nil {
		t.Fatal(err)
	}

	copyBefore, _ := os.ReadFile(newest)
	fiBefore, _ := os.Stat(newest)
	namesBefore := listNames(t, dir)
	if _, err := Prune(context.Background(), PruneOptions{Dir: dir, KeepDaily: 1, Apply: true}); err != nil {
		t.Fatal(err)
	}
	copyAfter, _ := os.ReadFile(newest)
	fiAfter, _ := os.Stat(newest)
	walAfter, err := os.ReadFile(newest + "-wal")
	if err != nil || !bytes.Equal(wal, walAfter) {
		t.Errorf("the -wal beside the copy was changed or removed (%v)", err)
	}
	if !bytes.Equal(copyBefore, copyAfter) || !fiAfter.ModTime().Equal(fiBefore.ModTime()) {
		t.Errorf("the newest copy was changed by the check: a -wal beside it was checkpointed")
	}
	// Only the older copy went; the -wal is not a copy by name and stays.
	want := slices.DeleteFunc(slices.Clone(namesBefore), func(n string) bool { return n != filepath.Base(newest) && n != filepath.Base(newest)+"-wal" })
	if got := listNames(t, dir); !slices.Equal(got, want) {
		t.Errorf("the folder holds %v, want %v", got, want)
	}
}

// TestPruneFolderNamesWithURICharacters checks that a folder whose name holds a "?", a "#" or a "%"
// is checked at its own path: the driver reads a plain DSN up to the first "?", so the path is
// escaped. A decoy file named for the cut-off path holds a corrupt database, so a check that opened
// the wrong file would refuse.
func TestPruneFolderNamesWithURICharacters(t *testing.T) {
	for _, name := range []string{"a?x", "b#y", "c%20d", "e?f#g%h"} {
		t.Run(name, func(t *testing.T) {
			parent := pruneDir(t)
			dir := filepath.Join(parent, name)
			if err := os.Mkdir(dir, 0o700); err != nil {
				t.Fatal(err)
			}
			for _, decoy := range []string{"a", "b", "c", "c 20d", "e"} {
				if err := os.WriteFile(filepath.Join(parent, decoy), []byte("not a database, "+strings.Repeat("x", 200)), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			newest := walCopy(t, dir)
			rep, err := Prune(context.Background(), PruneOptions{Dir: dir, KeepDaily: 1, Apply: true})
			if err != nil {
				t.Fatalf("prune in %s: %v", dir, err)
			}
			if rep.Deleted != 1 {
				t.Errorf("Deleted = %d, want 1", rep.Deleted)
			}
			if got := listNames(t, dir); !slices.Equal(got, []string{filepath.Base(newest)}) {
				t.Errorf("the folder holds %v", got)
			}
		})
	}
}

// TestPruneRefusesAFolderSwappedBeforeTheCheck checks that the newest copy that is verified is the
// one in the folder that is pruned: if the folder is replaced by another with a good copy of the
// same name after Prune opened it, the check refuses and nothing is deleted in either folder.
func TestPruneRefusesAFolderSwappedBeforeTheCheck(t *testing.T) {
	dir := pruneDir(t)
	newest := walCopy(t, dir)
	good, err := os.ReadFile(newest)
	if err != nil {
		t.Fatal(err)
	}
	moved := dir + ".moved"
	prev := beforePruneVerify
	beforePruneVerify = func(path string) {
		if err := os.Rename(dir, moved); err != nil {
			t.Errorf("swap: %v", err)
			return
		}
		if err := os.Mkdir(dir, 0o700); err != nil {
			t.Errorf("swap: %v", err)
			return
		}
		if err := os.WriteFile(path, good, 0o600); err != nil {
			t.Errorf("swap: %v", err)
		}
	}
	t.Cleanup(func() { beforePruneVerify = prev })
	_, err = Prune(context.Background(), PruneOptions{Dir: dir, KeepDaily: 1, Apply: true})
	if err == nil || !strings.Contains(err.Error(), "changed while") || !strings.Contains(err.Error(), "nothing was deleted") {
		t.Fatalf("err = %v, want a refusal that the folder changed", err)
	}
	if got := len(listNames(t, moved)); got != 2 {
		t.Errorf("the opened folder holds %d files, want 2: something was deleted", got)
	}
	if got := len(listNames(t, dir)); got != 1 {
		t.Errorf("the swapped-in folder holds %d files, want 1", got)
	}
}
