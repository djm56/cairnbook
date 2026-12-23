package server

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// copyFile is the name of the backup copy made at t, as the DEPLOY cron line names it.
func copyFile(t time.Time) string {
	return copyNamePrefix + t.UTC().Format(backupStamp) + copyNameSuffix
}

// pruneDir makes an owner-only folder for a prune test, whatever the umask of the machine is.
func pruneDir(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.Chmod(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	return dir
}

// fillCopies makes one copy per time in stamps, in dir. The newest is a real, valid copy of a
// database that holds one key; every other copy is an empty file, since prune reads only the
// newest. It returns the newest copy's path.
func fillCopies(t *testing.T, dir string, stamps []time.Time) string {
	t.Helper()
	newest := stamps[0]
	for _, s := range stamps {
		if s.After(newest) {
			newest = s
		}
	}
	src := filepath.Join(t.TempDir(), "source.db")
	seedDB(t, src, "alpha")
	for _, s := range stamps {
		path := filepath.Join(dir, copyFile(s))
		if s.Equal(newest) {
			if _, err := Backup(context.Background(), src, path); err != nil {
				t.Fatalf("make the newest copy: %v", err)
			}
			continue
		}
		if err := os.WriteFile(path, nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return filepath.Join(dir, copyFile(newest))
}

// listNames returns the sorted names in dir.
func listNames(t *testing.T, dir string) []string {
	t.Helper()
	ents, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, e := range ents {
		out = append(out, e.Name())
	}
	slices.Sort(out)
	return out
}

// spread400 is one copy at 02:30 UTC on each of the 400 days up to and including 2026-12-23, and a
// second copy on 2026-12-22 at 11:00, which is that day's newest.
func spread400() []time.Time {
	end := time.Date(2026, 12, 23, 2, 30, 0, 0, time.UTC)
	var out []time.Time
	for i := 0; i < 400; i++ {
		out = append(out, end.AddDate(0, 0, -i))
	}
	return append(out, time.Date(2026, 12, 22, 11, 0, 0, 0, time.UTC))
}

// expected400 is the set the default policy (7 daily, 4 weekly, 6 monthly) keeps in spread400,
// worked out by hand from the calendar (2026-12-23 is a Wednesday):
//
//	daily:   Dec 17 to Dec 23 (Dec 22 is its 11:00 copy)
//	weekly:  the Sundays Dec 20 (in daily), Dec 13 and Dec 6, and Dec 23 for the current week
//	monthly: Dec 23, Nov 30, Oct 31, Sep 30, Aug 31, Jul 31
func expected400() []string {
	stamps := []time.Time{
		time.Date(2026, 12, 23, 2, 30, 0, 0, time.UTC),
		time.Date(2026, 12, 22, 11, 0, 0, 0, time.UTC),
		time.Date(2026, 12, 21, 2, 30, 0, 0, time.UTC),
		time.Date(2026, 12, 20, 2, 30, 0, 0, time.UTC),
		time.Date(2026, 12, 19, 2, 30, 0, 0, time.UTC),
		time.Date(2026, 12, 18, 2, 30, 0, 0, time.UTC),
		time.Date(2026, 12, 17, 2, 30, 0, 0, time.UTC),
		time.Date(2026, 12, 13, 2, 30, 0, 0, time.UTC),
		time.Date(2026, 12, 6, 2, 30, 0, 0, time.UTC),
		time.Date(2026, 11, 30, 2, 30, 0, 0, time.UTC),
		time.Date(2026, 10, 31, 2, 30, 0, 0, time.UTC),
		time.Date(2026, 9, 30, 2, 30, 0, 0, time.UTC),
		time.Date(2026, 8, 31, 2, 30, 0, 0, time.UTC),
		time.Date(2026, 7, 31, 2, 30, 0, 0, time.UTC),
	}
	var out []string
	for _, s := range stamps {
		out = append(out, copyFile(s))
	}
	slices.Sort(out)
	return out
}

// TestPruneKeepsExactlyTheExpectedSet checks the default policy on a 400-day spread: a dry run
// deletes nothing and plans the expected set, and --apply leaves exactly that set.
func TestPruneKeepsExactlyTheExpectedSet(t *testing.T) {
	dir := pruneDir(t)
	fillCopies(t, dir, spread400())
	opts := PruneOptions{Dir: dir, KeepDaily: 7, KeepWeekly: 4, KeepMonthly: 6}

	rep, err := Prune(context.Background(), opts)
	if err != nil {
		t.Fatalf("dry run: %v", err)
	}
	if got := len(listNames(t, dir)); got != 401 {
		t.Fatalf("a dry run left %d files, want 401: it deleted something", got)
	}
	var planned []string
	for _, e := range rep.Entries {
		if e.Keep {
			planned = append(planned, e.Name)
		}
	}
	slices.Sort(planned)
	if !slices.Equal(planned, expected400()) {
		t.Fatalf("the dry run keeps %v, want %v", planned, expected400())
	}
	if rep.Entries[0].Reason != "newest, daily, weekly, monthly" {
		t.Errorf("the newest copy's reason = %q", rep.Entries[0].Reason)
	}

	opts.Apply = true
	rep, err = Prune(context.Background(), opts)
	if err != nil {
		t.Fatalf("apply: %v", err)
	}
	if got := listNames(t, dir); !slices.Equal(got, expected400()) {
		t.Fatalf("after apply the folder holds %v, want %v", got, expected400())
	}
	if rep.Deleted != 401-len(expected400()) {
		t.Errorf("Deleted = %d, want %d", rep.Deleted, 401-len(expected400()))
	}
}

// TestPruneCustomPolicy checks that the flags change the set: two daily copies and nothing else
// keeps the newest copy of the last two days only.
func TestPruneCustomPolicy(t *testing.T) {
	dir := pruneDir(t)
	fillCopies(t, dir, spread400())
	_, err := Prune(context.Background(), PruneOptions{Dir: dir, KeepDaily: 2, Apply: true})
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		copyFile(time.Date(2026, 12, 22, 11, 0, 0, 0, time.UTC)),
		copyFile(time.Date(2026, 12, 23, 2, 30, 0, 0, time.UTC)),
	}
	if got := listNames(t, dir); !slices.Equal(got, want) {
		t.Fatalf("the folder holds %v, want %v", got, want)
	}
}

// TestPruneNeverTouchesWhatIsNotACopy checks the pattern: a copy is a regular file named exactly
// as the cron line names it. Links, folders, pre-upgrade copies, -wal files, a bad date and other
// names are counted and left, and a link's target is not followed.
func TestPruneNeverTouchesWhatIsNotACopy(t *testing.T) {
	dir := pruneDir(t)
	fillCopies(t, dir, []time.Time{
		time.Date(2026, 12, 23, 2, 30, 0, 0, time.UTC),
		time.Date(2026, 12, 1, 2, 30, 0, 0, time.UTC),
	})
	outside := filepath.Join(t.TempDir(), "target.db")
	if err := os.WriteFile(outside, []byte("keep me"), 0o600); err != nil {
		t.Fatal(err)
	}
	others := map[string]string{
		"pre-upgrade-20250101T000000Z.db":         "file",
		"cairnbook-20261201T000000Z.db-wal":       "file",
		"cairnbook-20261201T000000Z.db-shm":       "file",
		"notes.txt":                               "file",
		"cairnbook-20261340T000000Z.db":           "file", // month 13 is not a date
		"cairnbook-20250102T000000Z.db":           "dir",  // a folder with a copy's name
		".cairnbook-backup-x":                     "dir",
		"cairnbook-20250101T000000Z.db":           "link",
		"cairnbook-2025010T000000Z.db":            "file",
		"Cairnbook-20250103T000000Z.db":           "file",
		"cairnbook-20250104T000000Z.db.pre-moved": "file",
	}
	for name, kind := range others {
		p := filepath.Join(dir, name)
		var err error
		switch kind {
		case "file":
			err = os.WriteFile(p, []byte("x"), 0o600)
		case "dir":
			err = os.Mkdir(p, 0o700)
			if err == nil {
				err = os.WriteFile(filepath.Join(p, "inside"), []byte("x"), 0o600)
			}
		case "link":
			err = os.Symlink(outside, p)
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	rep, err := Prune(context.Background(), PruneOptions{Dir: dir, KeepDaily: 1, Apply: true})
	if err != nil {
		t.Fatal(err)
	}
	if rep.Skipped != len(others) {
		t.Errorf("Skipped = %d, want %d", rep.Skipped, len(others))
	}
	if rep.Deleted != 1 {
		t.Errorf("Deleted = %d, want only the older copy", rep.Deleted)
	}
	for name, kind := range others {
		fi, err := os.Lstat(filepath.Join(dir, name))
		if err != nil {
			t.Errorf("%s (%s) is gone: %v", name, kind, err)
			continue
		}
		if kind == "link" && fi.Mode()&os.ModeSymlink == 0 {
			t.Errorf("%s is no longer a link", name)
		}
	}
	if _, err := os.Stat(filepath.Join(dir, ".cairnbook-backup-x", "inside")); err != nil {
		t.Errorf("a file inside the staging folder was touched: %v", err)
	}
	if b, _ := os.ReadFile(outside); string(b) != "keep me" {
		t.Errorf("the link's target was changed: %q", b)
	}
}

// TestPruneRefusesWhenTheNewestCopyIsCorrupt checks the verify step: nothing is deleted, in a dry
// run or with --apply, and the error names the file.
func TestPruneRefusesWhenTheNewestCopyIsCorrupt(t *testing.T) {
	dir := pruneDir(t)
	newest := time.Date(2026, 12, 23, 2, 30, 0, 0, time.UTC)
	for i := 0; i < 5; i++ {
		if err := os.WriteFile(filepath.Join(dir, copyFile(newest.AddDate(0, 0, -i))), []byte("not a database, "+strings.Repeat("x", 200)), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for _, apply := range []bool{false, true} {
		_, err := Prune(context.Background(), PruneOptions{Dir: dir, KeepDaily: 1, Apply: apply})
		if err == nil || !strings.Contains(err.Error(), copyFile(newest)) || !strings.Contains(err.Error(), "nothing was deleted") {
			t.Fatalf("apply=%v: err = %v, want a refusal that names %s", apply, err, copyFile(newest))
		}
		if got := len(listNames(t, dir)); got != 5 {
			t.Fatalf("apply=%v: %d files left, want 5", apply, got)
		}
	}
}

// TestPruneRefusesBadOptionsAndFolders checks the refusals that come before any read of a copy.
func TestPruneRefusesBadOptionsAndFolders(t *testing.T) {
	dir := pruneDir(t)
	file := filepath.Join(dir, "afile")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name string
		o    PruneOptions
		want string
	}{
		{"all zero", PruneOptions{Dir: dir}, "all three keep counts are 0"},
		{"negative", PruneOptions{Dir: dir, KeepDaily: -1, KeepWeekly: 1}, "0 or more"},
		{"no folder", PruneOptions{KeepDaily: 1}, "needs a backup folder"},
		{"missing folder", PruneOptions{Dir: filepath.Join(dir, "none"), KeepDaily: 1}, "no such file"},
		{"a file", PruneOptions{Dir: file, KeepDaily: 1}, "not a folder"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, err := Prune(context.Background(), c.o)
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Errorf("err = %v, want %q", err, c.want)
			}
		})
	}
}

// TestPruneEmptyFolderIsNotAnError checks that a folder with no copies reports none and succeeds.
func TestPruneEmptyFolderIsNotAnError(t *testing.T) {
	rep, err := Prune(context.Background(), PruneOptions{Dir: pruneDir(t), KeepDaily: 1, Apply: true})
	if err != nil || len(rep.Entries) != 0 {
		t.Fatalf("rep = %+v, err = %v", rep, err)
	}
}

// TestPruneLeavesACopyThatChangedAfterItWasListed checks the fresh Lstat before each delete: a copy
// swapped for a link at the last moment is left alone, and so is the link's target.
func TestPruneLeavesACopyThatChangedAfterItWasListed(t *testing.T) {
	dir := pruneDir(t)
	fillCopies(t, dir, []time.Time{
		time.Date(2026, 12, 23, 2, 30, 0, 0, time.UTC),
		time.Date(2026, 12, 1, 2, 30, 0, 0, time.UTC),
	})
	outside := filepath.Join(t.TempDir(), "target.db")
	if err := os.WriteFile(outside, []byte("keep me"), 0o600); err != nil {
		t.Fatal(err)
	}
	prev := beforePruneDelete
	beforePruneDelete = func(path string) {
		if err := os.Remove(path); err != nil {
			t.Errorf("swap: %v", err)
		}
		if err := os.Symlink(outside, path); err != nil {
			t.Errorf("swap: %v", err)
		}
	}
	t.Cleanup(func() { beforePruneDelete = prev })
	rep, err := Prune(context.Background(), PruneOptions{Dir: dir, KeepDaily: 1, Apply: true})
	if err != nil {
		t.Fatal(err)
	}
	if rep.Deleted != 0 || !strings.HasPrefix(rep.Entries[1].Outcome, "left alone") {
		t.Errorf("Deleted = %d, outcome = %q, want the swapped copy left alone", rep.Deleted, rep.Entries[1].Outcome)
	}
	if fi, err := os.Lstat(filepath.Join(dir, copyFile(time.Date(2026, 12, 1, 2, 30, 0, 0, time.UTC)))); err != nil || fi.Mode()&os.ModeSymlink == 0 {
		t.Errorf("the swapped-in link was removed or changed: %v", err)
	}
	if b, _ := os.ReadFile(outside); string(b) != "keep me" {
		t.Errorf("the link's target was changed")
	}
}

// TestPruneKeepsANewestCopyThatRestores checks the exit-check claim: after a prune, the newest
// copy is still there and restores into a path with no database.
func TestPruneKeepsANewestCopyThatRestores(t *testing.T) {
	dir := pruneDir(t)
	newest := fillCopies(t, dir, spread400())
	if _, err := Prune(context.Background(), PruneOptions{Dir: dir, KeepDaily: 7, KeepWeekly: 4, KeepMonthly: 6, Apply: true}); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(t.TempDir(), "cairnbook.db")
	opts, _ := restoreRun(target, newest, target+"\n", true)
	if err := Restore(context.Background(), opts); err != nil {
		t.Fatalf("restore of the newest copy after a prune: %v", err)
	}
	assertKeys(t, target, "alpha")
}

// TestParseCopyName checks the pattern: exactly cairnbook-<stamp>.db with a real date.
func TestParseCopyName(t *testing.T) {
	good := time.Date(2026, 10, 31, 2, 30, 0, 0, time.UTC)
	if got, ok := ParseCopyName("cairnbook-20261031T023000Z.db"); !ok || !got.Equal(good) {
		t.Errorf("a valid name: %v %v", got, ok)
	}
	for _, name := range []string{
		"", "cairnbook-20261031T023000Z", "cairnbook-20261031T023000Z.db-wal", "pre-upgrade-20261031T023000Z.db",
		"cairnbook-20261340T023000Z.db", "cairnbook-20261031T253000Z.db", "cairnbook-20261031T023000.db",
		"cairnbook-2026-10-31.db", "xcairnbook-20261031T023000Z.db", "cairnbook-20260230T023000Z.db",
	} {
		if _, ok := ParseCopyName(name); ok {
			t.Errorf("%q was read as a copy", name)
		}
	}
}
