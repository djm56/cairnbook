package server

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/djm56/cairnbook/internal/store"
)

// statusNow is a stored-form timestamp for the rows these tests write.
const statusNow = "2026-01-02T03:04:05.000000000Z"

// newStatusDB makes a migrated database named name in a new folder, closes it, and returns the folder
// and the path. A closed WAL database leaves no -wal or -shm, so the folder holds the one file.
func newStatusDB(t *testing.T, name string) (string, string) {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, name)
	st, err := store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}
	return dir, path
}

// holdWAL opens a second connection to path with the automatic checkpoint off, adds n projects through
// it, and leaves it open until the test ends. Those commits are held only in the -wal, as a running
// server's recent commits are.
func holdWAL(t *testing.T, path string, n int) {
	t.Helper()
	w, err := sql.Open("sqlite", path+"?_journal_mode=WAL&_busy_timeout=5000")
	if err != nil {
		t.Fatal(err)
	}
	// One connection, so the PRAGMA below applies to every statement.
	w.SetMaxOpenConns(1)
	t.Cleanup(func() { w.Close() })
	if _, err := w.Exec("PRAGMA wal_autocheckpoint=0"); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < n; i++ {
		name := "p" + string(rune('a'+i))
		ts := "2026-01-0" + string(rune('1'+i)) + "T00:00:00.000000000Z"
		if _, err := w.Exec(`INSERT INTO projects (name, created_at, last_seen_at) VALUES (?, ?, ?)`, name, ts, ts); err != nil {
			t.Fatal(err)
		}
	}
}

// fileHash is the hex SHA-256 of the file at path.
func fileHash(t *testing.T, path string) string {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		t.Fatal(err)
	}
	return hex.EncodeToString(h.Sum(nil))
}

// dirState maps each entry of dir to its size and SHA-256, so two states can be compared name by name
// and byte by byte. A name that is absent is absent from the map: that is how "exists" is recorded.
func dirState(t *testing.T, dir string) map[string]string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]string{}
	for _, e := range entries {
		out[e.Name()] = fileHash(t, filepath.Join(dir, e.Name()))
	}
	return out
}

// names returns the sorted keys of a dirState.
func names(m map[string]string) []string {
	var out []string
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// requireSameNames fails unless the two states hold the same names.
func requireSameNames(t *testing.T, before, after map[string]string) {
	t.Helper()
	if strings.Join(names(before), ",") != strings.Join(names(after), ",") {
		t.Fatalf("the folder changed: before %v, after %v", names(before), names(after))
	}
}

// projectRows returns the row count of the projects table in rep.
func projectRows(t *testing.T, rep DBStatusReport) int64 {
	t.Helper()
	for _, tb := range rep.Tables {
		if tb.Name == "projects" {
			return tb.Rows
		}
	}
	t.Fatalf("no projects table in %v", rep.Tables)
	return 0
}

// TestDBStatusServerStoppedReadsTheFileAndLeavesNothing is case (a): no -wal and no -shm beside the
// database. The run reads the file alone, and the folder and every byte are the same after it.
func TestDBStatusServerStoppedReadsTheFileAndLeavesNothing(t *testing.T) {
	dir, path := newStatusDB(t, "cairnbook.db")
	before := dirState(t, dir)
	if len(before) != 1 {
		t.Fatalf("setup left %v, want the database alone", names(before))
	}
	rep, err := DBStatus(context.Background(), path)
	if err != nil {
		t.Fatal(err)
	}
	after := dirState(t, dir)
	requireSameNames(t, before, after)
	if before["cairnbook.db"] != after["cairnbook.db"] {
		t.Errorf("the database changed")
	}
	if rep.Mode != statusModeFile || rep.HasWAL {
		t.Errorf("mode %q, HasWAL %v: want the file alone and no WAL", rep.Mode, rep.HasWAL)
	}
	if rep.SchemaVersion < 12 || rep.PageSize == 0 || rep.PageCount == 0 || rep.FileSize == 0 {
		t.Errorf("report is missing facts: %+v", rep)
	}
}

// TestDBStatusServerRunningSeesWALRows is case (b): another connection holds commits only in the
// -wal. The run counts them, creates no file, and leaves the .db and the -wal byte for byte as they
// were. The -shm holds the readers' marks, so whether its bytes change is logged as a fact, not checked.
func TestDBStatusServerRunningSeesWALRows(t *testing.T) {
	dir, path := newStatusDB(t, "cairnbook.db")
	holdWAL(t, path, 3)
	before := dirState(t, dir)
	for _, want := range []string{"cairnbook.db", "cairnbook.db-wal", "cairnbook.db-shm"} {
		if _, ok := before[want]; !ok {
			t.Fatalf("setup: %s is missing from %v", want, names(before))
		}
	}
	// The same rows are not in the file: an immutable read, which ignores the -wal, finds none.
	im, err := store.OpenExistingReadOnly(path)
	if err != nil {
		t.Fatal(err)
	}
	snap, err := im.Snapshot(context.Background(), statusTimeColumns)
	im.Close()
	if err != nil {
		t.Fatal(err)
	}
	if got := projectRows(t, DBStatusReport{DBSnapshot: snap}); got != 0 {
		t.Fatalf("setup: the file alone holds %d projects, want 0, so the rows are only in the -wal", got)
	}
	before = dirState(t, dir)

	rep, err := DBStatus(context.Background(), path)
	if err != nil {
		t.Fatal(err)
	}
	after := dirState(t, dir)
	requireSameNames(t, before, after)
	for _, name := range []string{"cairnbook.db", "cairnbook.db-wal"} {
		if before[name] != after[name] {
			t.Errorf("%s changed", name)
		}
	}
	t.Logf("-shm bytes changed by the run: %v", before["cairnbook.db-shm"] != after["cairnbook.db-shm"])
	if got := projectRows(t, rep); got != 3 {
		t.Errorf("projects = %d, want the 3 rows held only in the -wal", got)
	}
	var oldest string
	for _, tb := range rep.Tables {
		if tb.Name == "projects" {
			oldest = tb.Oldest
		}
	}
	if oldest != "2026-01-01T00:00:00.000000000Z" {
		t.Errorf("oldest project = %q", oldest)
	}
	if rep.Mode != statusModeWAL || !rep.HasWAL || rep.WALSize == 0 {
		t.Errorf("mode %q, HasWAL %v, WALSize %d: want the WAL path and its size", rep.Mode, rep.HasWAL, rep.WALSize)
	}
}

// TestDBStatusHalfLeftWALStates checks the two states a crashed server can leave: a -wal with no -shm,
// and a -shm with no -wal. Either way the WAL path is used (never immutable), the .db is unchanged, and
// the run creates the one of the two that was missing and leaves it behind. That is the behaviour of
// SQLite's read-only open and it is allowed here, since a -wal or -shm already existed. The test asserts
// exactly which file is created, and that the file that was there is not changed.
func TestDBStatusHalfLeftWALStates(t *testing.T) {
	src, srcPath := newStatusDB(t, "cairnbook.db")
	holdWAL(t, srcPath, 3)
	cases := []struct {
		name     string
		copy     []string
		wantRows int64
		// created is the file the run leaves that was not there before; kept is the one that was, and
		// whose bytes must not change ("" for none: a -shm holds the readers' marks and may).
		created, kept string
	}{
		// The -wal's commits are read, so the 3 rows are counted.
		{"a -wal with no -shm", []string{"cairnbook.db", "cairnbook.db-wal"}, 3, "cairnbook.db-shm", "cairnbook.db-wal"},
		// No -wal, so there is nothing to read but the file.
		{"a -shm with no -wal", []string{"cairnbook.db", "cairnbook.db-shm"}, 0, "cairnbook.db-wal", ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			dir := t.TempDir()
			for _, name := range c.copy {
				b, err := os.ReadFile(filepath.Join(src, name))
				if err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(dir, name), b, 0o600); err != nil {
					t.Fatal(err)
				}
			}
			before := dirState(t, dir)
			rep, err := DBStatus(context.Background(), filepath.Join(dir, "cairnbook.db"))
			if err != nil {
				t.Fatal(err)
			}
			after := dirState(t, dir)
			if before["cairnbook.db"] != after["cairnbook.db"] {
				t.Errorf("the database changed")
			}
			if c.kept != "" && before[c.kept] != after[c.kept] {
				t.Errorf("%s changed", c.kept)
			}
			// Exactly the missing one of the two is created, and nothing else.
			var created []string
			for _, name := range names(after) {
				if _, was := before[name]; !was {
					created = append(created, name)
				}
			}
			if len(created) != 1 || created[0] != c.created {
				t.Errorf("the run created %v, want only %s", created, c.created)
			}
			if rep.Mode != statusModeWAL {
				t.Errorf("mode %q, want the WAL path, never the immutable one", rep.Mode)
			}
			if got := projectRows(t, rep); got != c.wantRows {
				t.Errorf("projects = %d, want %d", got, c.wantRows)
			}
			t.Logf("before %v, after %v", names(before), names(after))
		})
	}
}

// TestDBStatusRefusesARunThatSawAServerStart is the race guard: a -wal that appears after an
// immutable read means a server started during it, so the read cannot be trusted. The results are
// discarded and the run fails, and nothing about the tables is returned.
func TestDBStatusRefusesARunThatSawAServerStart(t *testing.T) {
	_, path := newStatusDB(t, "cairnbook.db")
	old := afterStatusRead
	t.Cleanup(func() { afterStatusRead = old })
	afterStatusRead = func(p string) {
		if err := os.WriteFile(p+"-wal", nil, 0o600); err != nil {
			t.Error(err)
		}
	}
	rep, err := DBStatus(context.Background(), path)
	if err == nil || !strings.Contains(err.Error(), "changed during the run") || !strings.Contains(err.Error(), "run it again") {
		t.Fatalf("err = %v, want the run refused as changed during the run", err)
	}
	if len(rep.Tables) != 0 || rep.PageCount != 0 {
		t.Errorf("the refused run returned results: %+v", rep)
	}
	// The same, for a -shm.
	if err := os.Remove(path + "-wal"); err != nil {
		t.Fatal(err)
	}
	afterStatusRead = func(p string) {
		if err := os.WriteFile(p+"-shm", nil, 0o600); err != nil {
			t.Error(err)
		}
	}
	if _, err := DBStatus(context.Background(), path); err == nil || !strings.Contains(err.Error(), "-shm appeared") {
		t.Fatalf("err = %v, want the run refused for a -shm", err)
	}
}

// TestDBStatusRefusals checks the errors: a missing file, something that is not a database, an empty
// file, a Cairnbook schema newer than this build, a folder, and a name with '?'.
func TestDBStatusRefusals(t *testing.T) {
	dir := t.TempDir()
	notDB := filepath.Join(dir, "text.db")
	if err := os.WriteFile(notDB, []byte(strings.Repeat("this is not a database file\n", 200)), 0o600); err != nil {
		t.Fatal(err)
	}
	empty := filepath.Join(dir, "empty.db")
	if err := os.WriteFile(empty, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	_, newer := newStatusDB(t, "newer.db")
	raw, err := sql.Open("sqlite", "file:"+newer)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := raw.Exec(`INSERT INTO schema_migrations (version, name, applied_at) VALUES (9999, 'future', ?)`, statusNow); err != nil {
		t.Fatal(err)
	}
	raw.Close()
	// A SQLite file that is not a Cairnbook database.
	other := filepath.Join(dir, "other.db")
	rawOther, err := sql.Open("sqlite", "file:"+other)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := rawOther.Exec(`CREATE TABLE t (x)`); err != nil {
		t.Fatal(err)
	}
	rawOther.Close()
	cases := []struct {
		name string
		path string
		want string
	}{
		{"a missing file", filepath.Join(dir, "none.db"), "no database at"},
		{"a text file", notDB, notDB},
		{"an empty file", empty, "not a Cairnbook database"},
		{"another SQLite database", other, "not a Cairnbook database"},
		{"a newer schema", newer, "newer than this build"},
		{"a folder", dir, "not a regular file"},
		{"a '?' in the name", filepath.Join(dir, "a?b.db"), "must not contain '?'"},
		{"no path", "", "--db is required"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			before := dirState(t, dir)
			rep, err := DBStatus(context.Background(), c.path)
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("err = %v, want one containing %q", err, c.want)
			}
			if len(rep.Tables) != 0 {
				t.Errorf("a refused run returned tables")
			}
			requireSameNames(t, before, dirState(t, dir))
		})
	}
}

// TestDBStatusPathWithSpecialCharacters checks that '#' and '%' in the path are read as part of the
// name, in the folder and in the file, with and without a -wal beside the file. A '?' is refused
// (TestDBStatusRefusals), as it is for backup.
func TestDBStatusPathWithSpecialCharacters(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "a#b%25c d")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "x#1%2f.db")
	st, err := store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	st.Close()
	rep, err := DBStatus(context.Background(), path)
	if err != nil || rep.SchemaVersion == 0 {
		t.Fatalf("err = %v, report %+v", err, rep)
	}
	holdWAL(t, path, 2)
	rep, err = DBStatus(context.Background(), path)
	if err != nil || projectRows(t, rep) != 2 {
		t.Fatalf("with a -wal: err = %v, projects %d, want the 2 rows held in the -wal", err, projectRows(t, rep))
	}
}

// TestStatusTimeColumnsCoverEveryTable fails when an ordinary table of a migrated database has no entry
// in statusTimeColumns, or an entry names a table that no migration makes. That is what keeps a new
// table from showing "—" for want of a decision. A column named for a table that does not have it fails
// the report itself (store.Snapshot).
func TestStatusTimeColumnsCoverEveryTable(t *testing.T) {
	_, path := newStatusDB(t, "cairnbook.db")
	rep, err := DBStatus(context.Background(), path)
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	for _, tb := range rep.Tables {
		seen[tb.Name] = true
		if _, ok := statusTimeColumns[tb.Name]; !ok {
			t.Errorf("table %s has no entry in statusTimeColumns: name its creation-time column, or \"\"", tb.Name)
		}
	}
	for name := range statusTimeColumns {
		if !seen[name] {
			t.Errorf("statusTimeColumns names %s, which is not an ordinary table of the schema", name)
		}
	}
}

// TestDBStatusOldestRowAndText checks the oldest row of tables with and without a time column, and
// the text: the aligned facts, "—" for a table with no creation time, and the line naming what is left out.
func TestDBStatusOldestRowAndText(t *testing.T) {
	_, path := newStatusDB(t, "cairnbook.db")
	holdWAL(t, path, 3)
	rep, err := DBStatus(context.Background(), path)
	if err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	if err := rep.WriteText(&buf); err != nil {
		t.Fatal(err)
	}
	out := buf.String()
	for _, want := range []string{
		"Database:", path, "File size:", "WAL size:", "Page size:", "Page count:", "Free pages:", "Schema version:",
		"Table", "Rows", "Oldest row",
		"Not counted: FTS5 virtual tables, their shadow tables and sqlite_ tables (search_index,",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("the text lacks %q:\n%s", want, out)
		}
	}
	// A table row is the name, the count and the oldest row, whatever the padding between them.
	lines := map[string]string{}
	for _, l := range strings.Split(out, "\n") {
		if f := strings.Fields(l); len(f) == 3 {
			lines[f[0]] = strings.Join(f[1:], " ")
		}
	}
	if got := lines["projects"]; got != "3 2026-01-01T00:00:00.000000000Z" {
		t.Errorf("projects line = %q", got)
	}
	if got := lines["task_criteria"]; got != "0 —" {
		t.Errorf("task_criteria line = %q, want a count and a dash for the missing time column", got)
	}
	// The left-out tables are not counted as rows.
	for _, tb := range rep.Tables {
		if strings.HasPrefix(tb.Name, "search_index") || strings.HasPrefix(tb.Name, "sqlite_") {
			t.Errorf("%s is counted", tb.Name)
		}
	}
}
