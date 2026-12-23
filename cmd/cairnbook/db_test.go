package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestDBStatusCommandReports checks the success path through the command: the report on stdout,
// nothing on stderr, exit 0, and the database folder unchanged.
func TestDBStatusCommandReports(t *testing.T) {
	dir := t.TempDir()
	db := filepath.Join(dir, "cairnbook.db")
	makeServerDB(t, db)
	before, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	code, stdout, stderr := runCmd(t, "db", "status", "--db", db)
	if code != 0 || stderr != "" {
		t.Fatalf("exit %d, stderr %q", code, stderr)
	}
	for _, want := range []string{"Database:", "File size:", "WAL size:", "Free pages:", "Schema version:", "api_keys", "Not counted:"} {
		if !strings.Contains(stdout, want) {
			t.Errorf("stdout lacks %q:\n%s", want, stdout)
		}
	}
	after, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(before) != len(after) {
		t.Errorf("the folder held %d entries before and %d after", len(before), len(after))
	}
}

// TestDBStatusCommandUsageAndRefusals checks exit 2 for a usage error and exit 1 for a refusal, each
// with the message on stderr and nothing on stdout.
func TestDBStatusCommandUsageAndRefusals(t *testing.T) {
	dir := t.TempDir()
	db := filepath.Join(dir, "cairnbook.db")
	makeServerDB(t, db)
	notDB := writeFile(t, dir, "text.db", strings.Repeat("not a database\n", 400))
	cases := []struct {
		name     string
		args     []string
		wantCode int
		wantErr  string
	}{
		{"no sub-command", []string{"db"}, 2, "Usage: cairnbook db status"},
		{"an unknown sub-command", []string{"db", "vacuum"}, 2, "unknown sub-command"},
		{"no --db", []string{"db", "status"}, 2, "needs --db"},
		{"an extra argument", []string{"db", "status", "--db", db, "extra"}, 2, "takes no arguments"},
		{"an unknown flag", []string{"db", "status", "--db", db, "--json"}, 2, "not defined"},
		{"a missing file", []string{"db", "status", "--db", filepath.Join(dir, "none.db")}, 1, "no database at"},
		{"a file that is not a database", []string{"db", "status", "--db", notDB}, 1, notDB},
		{"a name with '?'", []string{"db", "status", "--db", filepath.Join(dir, "a?b.db")}, 1, "must not contain '?'"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			code, stdout, stderr := runCmd(t, c.args...)
			if code != c.wantCode || !strings.Contains(stderr, c.wantErr) {
				t.Errorf("exit %d, stderr %q; want exit %d and %q", code, stderr, c.wantCode, c.wantErr)
			}
			if stdout != "" {
				t.Errorf("stdout = %q, want nothing", stdout)
			}
		})
	}
}

// TestDBHelpGoesToStdout checks that --help is not an error.
func TestDBHelpGoesToStdout(t *testing.T) {
	for _, args := range [][]string{{"db", "--help"}, {"db", "status", "--help"}} {
		code, stdout, stderr := runCmd(t, args...)
		if code != 0 || !strings.Contains(stdout, "Usage: cairnbook db status --db <file>") || stderr != "" {
			t.Errorf("%v: exit %d, stdout %q, stderr %q", args, code, stdout, stderr)
		}
	}
}
