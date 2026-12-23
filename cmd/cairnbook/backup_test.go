package main

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/djm56/cairnbook/internal/store"
)

// makeServerDB makes a database at path with one key, as cairnbook key add would, and closes it.
func makeServerDB(t *testing.T, path string) {
	t.Helper()
	st, err := store.Open(path)
	if err != nil {
		t.Fatalf("open %s: %v", path, err)
	}
	defer st.Close()
	err = st.WithTx(context.Background(), func(q store.Querier) error {
		_, err := store.AddAPIKey(context.Background(), q, store.APIKeyNew{
			Name: "ops", Hash: "hash-ops", Scope: "operator", CreatedAt: time.Now().UTC(),
		})
		return err
	})
	if err != nil {
		t.Fatalf("add a key: %v", err)
	}
}

// TestBackupCommandWritesACopyAndReportsIt checks the success line: the database, the copy and its
// size, on stdout, with the copy at the mode it was made with.
func TestBackupCommandWritesACopyAndReportsIt(t *testing.T) {
	dir := t.TempDir()
	db := filepath.Join(dir, "cairnbook.db")
	makeServerDB(t, db)
	out := filepath.Join(dir, "backup.db")
	code, stdout, stderr := runCmd(t, "backup", "--db", db, out)
	if code != 0 {
		t.Fatalf("backup exit %d, stderr %q", code, stderr)
	}
	info, err := os.Stat(out)
	if err != nil {
		t.Fatal(err)
	}
	want := "backed up " + db + " to " + out + " ("
	if !strings.HasPrefix(stdout, want) || !strings.Contains(stdout, " bytes)") {
		t.Errorf("stdout = %q, want the database, the copy and the size", stdout)
	}
	if info.Size() == 0 {
		t.Errorf("the copy is empty")
	}
	if info.Mode().Perm() != 0o600 {
		t.Errorf("the copy's mode = %04o, want 0600", info.Mode().Perm())
	}
}

// TestBackupCommandUsageAndRefusals checks the usage errors (exit 2) and the refusals of the
// server package (exit 1), with the message on stderr.
func TestBackupCommandUsageAndRefusals(t *testing.T) {
	dir := t.TempDir()
	db := filepath.Join(dir, "cairnbook.db")
	makeServerDB(t, db)
	existing := filepath.Join(dir, "exists.db")
	if err := os.WriteFile(existing, []byte("taken"), 0o600); err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name     string
		args     []string
		wantCode int
		wantErr  string
	}{
		{"no --db", []string{"backup", filepath.Join(dir, "a.db")}, 2, "needs --db"},
		{"no output file", []string{"backup", "--db", db}, 2, "needs one output file"},
		{"two output files", []string{"backup", "--db", db, "a.db", "b.db"}, 2, "needs one output file"},
		{"an existing output", []string{"backup", "--db", db, existing}, 1, "already exists"},
		{"a memory output", []string{"backup", "--db", db, ":memory:"}, 1, "memory database"},
		{"a missing database", []string{"backup", "--db", filepath.Join(dir, "none.db"), filepath.Join(dir, "x.db")}, 1, "no database at"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			code, _, stderr := runCmd(t, c.args...)
			if code != c.wantCode || !strings.Contains(stderr, c.wantErr) {
				t.Errorf("exit %d, stderr %q; want exit %d and %q", code, stderr, c.wantCode, c.wantErr)
			}
		})
	}
	if b, _ := os.ReadFile(existing); string(b) != "taken" {
		t.Errorf("a refused backup changed the existing file")
	}
}

// pruneFolder makes an owner-only folder of backup copies for a prune test: the newest, made by the
// backup command from a real database, and one empty file for each older name. It returns the
// folder and the names, newest first.
func pruneFolder(t *testing.T, older ...string) (string, []string) {
	t.Helper()
	dir := t.TempDir()
	if err := os.Chmod(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	db := filepath.Join(t.TempDir(), "cairnbook.db")
	makeServerDB(t, db)
	newest := "cairnbook-20261223T023000Z.db"
	if code, _, stderr := runCmd(t, "backup", "--db", db, filepath.Join(dir, newest)); code != 0 {
		t.Fatalf("make the newest copy: exit %d, %s", code, stderr)
	}
	for _, name := range older {
		if err := os.WriteFile(filepath.Join(dir, name), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return dir, append([]string{newest}, older...)
}

// TestBackupPruneDryRunDeletesNothing checks the default: the plan is printed with a reason for
// each line, and the summary says nothing was deleted and what --apply would delete.
func TestBackupPruneDryRunDeletesNothing(t *testing.T) {
	dir, names := pruneFolder(t, "cairnbook-20261222T023000Z.db", "cairnbook-20261120T023000Z.db")
	code, stdout, stderr := runCmd(t, "backup", "prune", "--keep-daily", "1", "--keep-weekly", "0", "--keep-monthly", "0", dir)
	if code != 0 || stderr != "" {
		t.Fatalf("exit %d, stderr %q", code, stderr)
	}
	for _, want := range []string{
		"KEEP    " + names[0] + "  newest, daily",
		"DELETE  " + names[1] + "  no rule keeps it",
		"DELETE  " + names[2] + "  no rule keeps it",
		"dry run: nothing was deleted; --apply would delete 2 files",
	} {
		if !strings.Contains(stdout, want) {
			t.Errorf("stdout lacks %q:\n%s", want, stdout)
		}
	}
	for _, n := range names {
		if _, err := os.Stat(filepath.Join(dir, n)); err != nil {
			t.Errorf("a dry run removed %s", n)
		}
	}
}

// TestBackupPruneApplyUsesTheDefaults checks that --apply deletes, and that with no keep flags
// the defaults are used: of eight days in a row, the eighth day back is the only copy that no daily,
// weekly (Dec 20 and Dec 23) or monthly (Dec 23) rule keeps.
func TestBackupPruneApplyUsesTheDefaults(t *testing.T) {
	dir, names := pruneFolder(t,
		"cairnbook-20261222T023000Z.db", "cairnbook-20261221T023000Z.db", "cairnbook-20261220T023000Z.db",
		"cairnbook-20261219T023000Z.db", "cairnbook-20261218T023000Z.db", "cairnbook-20261217T023000Z.db",
		"cairnbook-20261216T023000Z.db")
	code, stdout, stderr := runCmd(t, "backup", "prune", "--apply", dir)
	if code != 0 || stderr != "" {
		t.Fatalf("exit %d, stderr %q", code, stderr)
	}
	if !strings.Contains(stdout, "deleted 1 files") {
		t.Errorf("stdout = %s", stdout)
	}
	for i, n := range names {
		_, err := os.Stat(filepath.Join(dir, n))
		if gone := err != nil; gone != (i == len(names)-1) {
			t.Errorf("%s: gone = %v", n, gone)
		}
	}
}

// TestBackupPruneLeavesOtherEntries checks that a name that is not a copy, a link, a folder and a
// staging folder are left, and are counted in the summary.
func TestBackupPruneLeavesOtherEntries(t *testing.T) {
	dir, _ := pruneFolder(t, "cairnbook-20261201T023000Z.db")
	if err := os.WriteFile(filepath.Join(dir, "pre-upgrade-20261201T023000Z.db"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(dir, ".cairnbook-backup-x"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(dir, "pre-upgrade-20261201T023000Z.db"), filepath.Join(dir, "cairnbook-20240101T000000Z.db")); err != nil {
		t.Skipf("no symbolic links here: %v", err)
	}
	code, stdout, stderr := runCmd(t, "backup", "prune", "--apply", "--keep-daily", "1", "--keep-weekly", "0", "--keep-monthly", "0", dir)
	if code != 0 {
		t.Fatalf("exit %d, stderr %q", code, stderr)
	}
	if !strings.Contains(stdout, "3 other entries") {
		t.Errorf("stdout = %s", stdout)
	}
	for _, n := range []string{"pre-upgrade-20261201T023000Z.db", ".cairnbook-backup-x", "cairnbook-20240101T000000Z.db"} {
		if _, err := os.Lstat(filepath.Join(dir, n)); err != nil {
			t.Errorf("%s was touched: %v", n, err)
		}
	}
	if _, err := os.Stat(filepath.Join(dir, "cairnbook-20261201T023000Z.db")); err == nil {
		t.Errorf("the old copy was not deleted")
	}
}

// TestBackupPruneRefusals checks the exit codes: 2 for usage errors, 1 for a refusal, and that a
// refusal deletes nothing.
func TestBackupPruneRefusals(t *testing.T) {
	dir, names := pruneFolder(t, "cairnbook-20261222T023000Z.db")
	corrupt := t.TempDir()
	if err := os.Chmod(corrupt, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, n := range []string{"cairnbook-20261223T023000Z.db", "cairnbook-20261222T023000Z.db"} {
		if err := os.WriteFile(filepath.Join(corrupt, n), []byte("not a database, "+strings.Repeat("x", 200)), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	cases := []struct {
		name     string
		args     []string
		wantCode int
		wantErr  string
	}{
		{"no folder", []string{"backup", "prune"}, 2, "needs one folder"},
		{"two folders", []string{"backup", "prune", dir, dir}, 2, "needs one folder"},
		{"all three at 0", []string{"backup", "prune", "--keep-daily", "0", "--keep-weekly", "0", "--keep-monthly", "0", dir}, 2, "would delete every copy"},
		{"a negative count", []string{"backup", "prune", "--keep-daily", "-1", dir}, 2, "0 or more"},
		{"not a number", []string{"backup", "prune", "--keep-daily", "x", dir}, 2, "backup prune --help"},
		{"an unknown flag", []string{"backup", "prune", "--force", dir}, 2, "backup prune --help"},
		{"a missing folder", []string{"backup", "prune", filepath.Join(dir, "none")}, 1, "no such file"},
		{"a corrupt newest copy", []string{"backup", "prune", "--apply", corrupt}, 1, "cairnbook-20261223T023000Z.db"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			code, _, stderr := runCmd(t, c.args...)
			if code != c.wantCode || !strings.Contains(stderr, c.wantErr) {
				t.Errorf("exit %d, stderr %q; want exit %d and %q", code, stderr, c.wantCode, c.wantErr)
			}
		})
	}
	if got, _ := os.ReadDir(corrupt); len(got) != 2 {
		t.Errorf("the corrupt folder holds %d entries, want 2", len(got))
	}
	for _, n := range names {
		if _, err := os.Stat(filepath.Join(dir, n)); err != nil {
			t.Errorf("a refusal removed %s", n)
		}
	}
}

// TestBackupPruneRefusesAGroupWritableFolder checks the folder rule from the command: exit 1 and
// nothing deleted.
func TestBackupPruneRefusesAGroupWritableFolder(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("no group-write bit to check")
	}
	dir, names := pruneFolder(t, "cairnbook-20261222T023000Z.db")
	if err := os.Chmod(dir, 0o770); err != nil {
		t.Fatal(err)
	}
	code, _, stderr := runCmd(t, "backup", "prune", "--apply", "--keep-daily", "1", "--keep-weekly", "0", "--keep-monthly", "0", dir)
	if code != 1 || !strings.Contains(stderr, "writable by its group or by others") {
		t.Errorf("exit %d, stderr %q", code, stderr)
	}
	for _, n := range names {
		if _, err := os.Stat(filepath.Join(dir, n)); err != nil {
			t.Errorf("a refusal removed %s", n)
		}
	}
}

// TestBackupPruneHelpGoesToStdout checks that --help is a success on stdout.
func TestBackupPruneHelpGoesToStdout(t *testing.T) {
	code, stdout, stderr := runCmd(t, "backup", "prune", "--help")
	if code != 0 || !strings.Contains(stdout, "Usage: cairnbook backup prune") || stderr != "" {
		t.Errorf("exit %d, stdout %q, stderr %q", code, stdout, stderr)
	}
}

// TestBackupDbBeforePruneIsStillABackup checks the dispatch: prune is the sub-command only as the
// first word, so `backup --db x prune` writes a copy to a file named prune.
func TestBackupDbBeforePruneIsStillABackup(t *testing.T) {
	dir := t.TempDir()
	db := filepath.Join(dir, "cairnbook.db")
	makeServerDB(t, db)
	t.Chdir(dir)
	code, stdout, stderr := runCmd(t, "backup", "--db", db, "prune")
	if code != 0 {
		t.Fatalf("exit %d, stderr %q", code, stderr)
	}
	if !strings.Contains(stdout, "backed up") {
		t.Errorf("stdout = %q", stdout)
	}
	if fi, err := os.Stat(filepath.Join(dir, "prune")); err != nil || !fi.Mode().IsRegular() || fi.Size() == 0 {
		t.Errorf("no copy named prune: %v", err)
	}
}

// TestBackupCommandHelpGoesToStdout checks that --help is a success on stdout, as the other
// commands are.
func TestBackupCommandHelpGoesToStdout(t *testing.T) {
	code, stdout, stderr := runCmd(t, "backup", "--help")
	if code != 0 || !strings.Contains(stdout, "Usage: cairnbook backup") || stderr != "" {
		t.Errorf("backup --help: exit %d, stdout %q, stderr %q", code, stdout, stderr)
	}
}
