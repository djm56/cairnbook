package server

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/djm56/cairnbook/internal/store"
)

// setStatusHook replaces afterStatusRead for one test and puts it back when the test ends. A test that
// uses it must not run in parallel with another test that calls DBStatus.
func setStatusHook(t *testing.T, f func(path string)) {
	t.Helper()
	old := afterStatusRead
	t.Cleanup(func() { afterStatusRead = old })
	afterStatusRead = f
}

// TestDBStatusRefusesLinks checks that a symbolic link at --db, at its -wal or at its -shm is refused
// with exit 1 and the advice to point at the file itself, whether or not a server has a -wal beside the
// link's target, and that nothing is created. SQLite resolves a link in the last element of the path
// before it names the -wal and -shm, so a server's files are beside the target: reading the link as
// a database with no -wal would choose the immutable open on a live database.
func TestDBStatusRefusesLinks(t *testing.T) {
	const advice = "point --db at the database file itself"
	t.Run("a link to a live database", func(t *testing.T) {
		dir, path := newStatusDB(t, "cairnbook.db")
		holdWAL(t, path, 3)
		link := filepath.Join(t.TempDir(), "link.db")
		if err := os.Symlink(path, link); err != nil {
			t.Fatal(err)
		}
		before := dirState(t, dir)
		rep, err := DBStatus(context.Background(), link)
		if err == nil || !strings.Contains(err.Error(), "is a symbolic link") || !strings.Contains(err.Error(), advice) {
			t.Fatalf("err = %v, want the link refused", err)
		}
		if len(rep.Tables) != 0 {
			t.Errorf("a refused run returned tables")
		}
		after := dirState(t, dir)
		requireSameNames(t, before, after)
		for name := range before {
			if name != "cairnbook.db-shm" && before[name] != after[name] {
				t.Errorf("%s changed", name)
			}
		}
	})
	t.Run("a link to a database with no -wal", func(t *testing.T) {
		dir, path := newStatusDB(t, "cairnbook.db")
		link := filepath.Join(t.TempDir(), "link.db")
		if err := os.Symlink(path, link); err != nil {
			t.Fatal(err)
		}
		before := dirState(t, dir)
		if _, err := DBStatus(context.Background(), link); err == nil || !strings.Contains(err.Error(), advice) {
			t.Fatalf("err = %v, want the link refused", err)
		}
		requireSameNames(t, before, dirState(t, dir))
	})
	for _, suffix := range []string{"-wal", "-shm"} {
		t.Run("a "+suffix+" that is a link", func(t *testing.T) {
			_, path := newStatusDB(t, "cairnbook.db")
			target := filepath.Join(t.TempDir(), "elsewhere")
			if err := os.WriteFile(target, nil, 0o600); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(target, path+suffix); err != nil {
				t.Fatal(err)
			}
			_, err := DBStatus(context.Background(), path)
			if err == nil || !strings.Contains(err.Error(), suffix+" is a symbolic link") {
				t.Fatalf("err = %v, want the %s link refused", err, suffix)
			}
		})
	}
}

// TestDBStatusThroughALinkedFolder checks that a link in a parent folder is harmless: SQLite names the
// -wal and -shm from the resolved path, which is the same folder Lstat reaches through the link. With
// a -wal held by another connection the run takes the WAL path and counts its rows; with none it reads
// the file alone and leaves the folder as it was. (The tests above already run through a linked parent
// on macOS, where the temporary folder is under a link.)
func TestDBStatusThroughALinkedFolder(t *testing.T) {
	dir, path := newStatusDB(t, "cairnbook.db")
	linkDir := filepath.Join(t.TempDir(), "linked")
	if err := os.Symlink(dir, linkDir); err != nil {
		t.Fatal(err)
	}
	viaLink := filepath.Join(linkDir, "cairnbook.db")

	before := dirState(t, dir)
	rep, err := DBStatus(context.Background(), viaLink)
	if err != nil {
		t.Fatal(err)
	}
	if rep.Mode != statusModeFile {
		t.Errorf("mode %q, want the file alone", rep.Mode)
	}
	requireSameNames(t, before, dirState(t, dir))

	holdWAL(t, path, 3)
	rep, err = DBStatus(context.Background(), viaLink)
	if err != nil {
		t.Fatal(err)
	}
	if rep.Mode != statusModeWAL || projectRows(t, rep) != 3 {
		t.Errorf("mode %q, projects %d: want the WAL path and its 3 rows", rep.Mode, projectRows(t, rep))
	}
}

// TestDBStatusRefusesAWriterThatCameAndWent is the gap the -wal and -shm check cannot see: a command
// opens the database during an immutable read, writes, and on closing as the last connection
// checkpoints into the .db and removes the -wal and -shm. Neither name is there to find afterwards,
// but the file was written, so the run is refused.
func TestDBStatusRefusesAWriterThatCameAndWent(t *testing.T) {
	dir, path := newStatusDB(t, "cairnbook.db")
	setStatusHook(t, func(p string) {
		// Past the coarse modification time of some file systems.
		time.Sleep(50 * time.Millisecond)
		st, err := store.Open(p)
		if err != nil {
			t.Error(err)
			return
		}
		_, err = st.ExecContext(context.Background(),
			`INSERT INTO projects (name, created_at, last_seen_at) VALUES ('late', ?, ?)`, statusNow, statusNow)
		if err != nil {
			t.Error(err)
		}
		if err := st.Close(); err != nil {
			t.Error(err)
		}
	})
	rep, err := DBStatus(context.Background(), path)
	if err == nil || !strings.Contains(err.Error(), "changed during the run") || !strings.Contains(err.Error(), "run it again") {
		t.Fatalf("err = %v, want the run refused as changed during the run", err)
	}
	if len(rep.Tables) != 0 {
		t.Errorf("the refused run returned tables")
	}
	// The setup of the case: nothing was left to find, so the -wal and -shm check alone passes.
	if st := dirState(t, dir); len(st) != 1 {
		t.Errorf("the writer left %v, want the database alone", names(st))
	}
}

// TestDBStatusRefusesASwappedFile checks that a database replaced by another file after it was checked
// is refused, on the immutable path and on the WAL path.
func TestDBStatusRefusesASwappedFile(t *testing.T) {
	swap := func(p string) {
		b, err := os.ReadFile(p)
		if err != nil {
			t.Error(err)
			return
		}
		if err := os.Rename(p, p+".old"); err != nil {
			t.Error(err)
			return
		}
		if err := os.WriteFile(p, b, 0o600); err != nil {
			t.Error(err)
		}
	}
	for _, c := range []struct {
		name string
		wal  bool
	}{{"the file alone", false}, {"through the WAL", true}} {
		t.Run(c.name, func(t *testing.T) {
			_, path := newStatusDB(t, "cairnbook.db")
			if c.wal {
				holdWAL(t, path, 2)
			}
			setStatusHook(t, swap)
			rep, err := DBStatus(context.Background(), path)
			if err == nil || !strings.Contains(err.Error(), "was replaced during the run") {
				t.Fatalf("err = %v, want the run refused as replaced", err)
			}
			if len(rep.Tables) != 0 {
				t.Errorf("the refused run returned tables")
			}
		})
	}
}

// TestDBStatusReportsAChangeWhenTheReadFailed checks that a failed read does not hide a change. A
// real torn read cannot be produced on demand, so the test makes the read fail another way, with a file
// that is not a database, and writes to it from the hook: the post-read checks still run, and the
// answer is "changed during the run, run it again", with the read error kept as detail. Without the
// write the read error is returned as it is (TestDBStatusRefusals, "a text file").
func TestDBStatusReportsAChangeWhenTheReadFailed(t *testing.T) {
	path := filepath.Join(t.TempDir(), "text.db")
	if err := os.WriteFile(path, []byte(strings.Repeat("not a database\n", 400)), 0o600); err != nil {
		t.Fatal(err)
	}
	setStatusHook(t, func(p string) {
		f, err := os.OpenFile(p, os.O_APPEND|os.O_WRONLY, 0)
		if err != nil {
			t.Error(err)
			return
		}
		if _, err := f.WriteString("more\n"); err != nil {
			t.Error(err)
		}
		f.Close()
	})
	_, err := DBStatus(context.Background(), path)
	if err == nil || !strings.Contains(err.Error(), "changed during the run") || !strings.Contains(err.Error(), "run it again") {
		t.Fatalf("err = %v, want the change reported", err)
	}
	if !strings.Contains(err.Error(), "the read had failed first, with:") {
		t.Errorf("err = %v, want the read error kept as detail", err)
	}
}

// TestDBStatusWALPathAllowsAGrowingFile checks that on the WAL path a changed size or time is not
// refused: a live server checkpoints into the file while it is read.
func TestDBStatusWALPathAllowsAGrowingFile(t *testing.T) {
	_, path := newStatusDB(t, "cairnbook.db")
	holdWAL(t, path, 2)
	setStatusHook(t, func(p string) {
		time.Sleep(20 * time.Millisecond)
		now := time.Now()
		if err := os.Chtimes(p, now, now); err != nil {
			t.Error(err)
		}
	})
	if _, err := DBStatus(context.Background(), path); err != nil {
		t.Fatalf("a changed modification time on the WAL path was refused: %v", err)
	}
}
