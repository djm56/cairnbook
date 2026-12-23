//go:build unix

package server

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestDBStatusRefusesAHardLinkedDatabase checks that a database with a second hard link is refused,
// before the open and, for a link made during the run, after the read. A second name for a live
// database has no -wal beside it, so reading it would take the immutable open and miss the WAL.
func TestDBStatusRefusesAHardLinkedDatabase(t *testing.T) {
	t.Run("before the open, with a live -wal", func(t *testing.T) {
		dir, path := newStatusDB(t, "cairnbook.db")
		holdWAL(t, path, 3)
		other := filepath.Join(t.TempDir(), "other.db")
		if err := os.Link(path, other); err != nil {
			t.Skipf("no hard links here: %v", err)
		}
		before := dirState(t, dir)
		for _, name := range []string{other, path} {
			rep, err := DBStatus(context.Background(), name)
			if err == nil || !strings.Contains(err.Error(), "2 hard links") || !strings.Contains(err.Error(), "refused at every name") || !strings.Contains(err.Error(), "keep the path the server is started with") || !strings.Contains(err.Error(), "never remove the server's own path") || !strings.Contains(err.Error(), "-samefile") {
				t.Fatalf("%s: err = %v, want the hard link refused", name, err)
			}
			if len(rep.Tables) != 0 {
				t.Errorf("a refused run returned tables")
			}
		}
		requireSameNames(t, before, dirState(t, dir))
	})
	t.Run("a link made during the run", func(t *testing.T) {
		_, path := newStatusDB(t, "cairnbook.db")
		setStatusHook(t, func(p string) {
			if err := os.Link(p, p+".again"); err != nil {
				t.Error(err)
			}
		})
		_, err := DBStatus(context.Background(), path)
		if err == nil || !strings.Contains(err.Error(), "hard links") || !strings.Contains(err.Error(), "changed during the run") {
			t.Fatalf("err = %v, want the link made during the run refused", err)
		}
	})
}

// TestDBStatusSeesAWriteThatKeptSizeAndMtime is the case the change time is for: a write of the same
// bytes, with the modification time put back by Chtimes, leaves the size and mtime as they were. The
// change time still moves, so the run is refused. (On a file system whose clock is coarse the write
// could still share a tick with the one before it; the test sleeps past that.)
func TestDBStatusSeesAWriteThatKeptSizeAndMtime(t *testing.T) {
	_, path := newStatusDB(t, "cairnbook.db")
	before, err := os.Lstat(path)
	if err != nil {
		t.Fatal(err)
	}
	setStatusHook(t, func(p string) {
		time.Sleep(50 * time.Millisecond)
		f, err := os.OpenFile(p, os.O_RDWR, 0)
		if err != nil {
			t.Error(err)
			return
		}
		buf := make([]byte, 16)
		if _, err := f.ReadAt(buf, 0); err != nil {
			t.Error(err)
		}
		if _, err := f.WriteAt(buf, 0); err != nil { // the same bytes
			t.Error(err)
		}
		f.Close()
		if err := os.Chtimes(p, before.ModTime(), before.ModTime()); err != nil {
			t.Error(err)
		}
	})
	_, err = DBStatus(context.Background(), path)
	if err == nil || !strings.Contains(err.Error(), "changed during the run") {
		t.Fatalf("err = %v, want the write seen through the change time", err)
	}
	// The premise: size and mtime really were put back.
	after, _ := os.Lstat(path)
	if after.Size() != before.Size() || !after.ModTime().Equal(before.ModTime()) {
		t.Errorf("setup: size or mtime moved, so the test proves nothing about ctime")
	}
}

// TestStatusOwnerCheck checks the refusal for a database the running user does not own, with a user
// id other than the real one (a test cannot chown a file), and passes for the real owner.
func TestStatusOwnerCheck(t *testing.T) {
	_, path := newStatusDB(t, "cairnbook.db")
	fi, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := checkStatusOwnerAs(path, fi, os.Geteuid()); err != nil {
		t.Errorf("the owner was refused: %v", err)
	}
	err = checkStatusOwnerAs(path, fi, os.Geteuid()+1)
	if err == nil || !strings.Contains(err.Error(), "run db status as the user that owns the database") {
		t.Errorf("err = %v, want a refusal that says to run it as the service user", err)
	}
}

// TestDBStatusRefusesAFileAnotherUserOwns runs DBStatus on a file that really is owned by root (the
// hosts file), as a user who is not root. The run stops at the owner check, before anything is opened.
// It skips where there is no such file, or where the tests run as root.
func TestDBStatusRefusesAFileAnotherUserOwns(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("running as root: the hosts file is owned by the running user")
	}
	if _, err := os.Stat("/etc/hosts"); err != nil {
		t.Skip("no /etc/hosts")
	}
	_, err := DBStatus(context.Background(), "/etc/hosts")
	if err == nil || !strings.Contains(err.Error(), "not by the user running this command") {
		t.Fatalf("err = %v, want the owner refusal", err)
	}
}
