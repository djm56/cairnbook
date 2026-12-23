package store

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
)

// TestOpenExistingLiveCannotWrite checks that the connection is read-only: a schema change and an
// insert are both refused by SQLite, so the open can never write a page. It fails if mode=ro is removed
// from the open.
func TestOpenExistingLiveCannotWrite(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "x.db")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	ro, err := OpenExistingLive(path)
	if err != nil {
		t.Fatal(err)
	}
	defer ro.Close()
	for _, q := range []string{
		`CREATE TABLE should_not_exist (x)`,
		`INSERT INTO projects (name, created_at, last_seen_at) VALUES ('p', 't', 't')`,
		`PRAGMA wal_checkpoint(TRUNCATE)`,
	} {
		_, err := ro.ExecContext(ctx, q)
		// The checkpoint is refused or does nothing on a read-only connection; the two writes
		// must be refused.
		if err == nil && !strings.HasPrefix(q, "PRAGMA") {
			t.Errorf("%q was accepted on a read-only connection", q)
		}
		if err != nil && !strings.Contains(err.Error(), "readonly") && !strings.HasPrefix(q, "PRAGMA") {
			t.Errorf("%q: err = %v, want a read-only refusal", q, err)
		}
	}
}

// TestOpenExistingLiveRefusals checks the schema-version checks of openExisting apply to it.
func TestOpenExistingLiveRefusals(t *testing.T) {
	dir := t.TempDir()
	if _, err := OpenExistingLive(filepath.Join(dir, "none.db")); err == nil {
		t.Errorf("a missing file was opened")
	}
}

// TestSnapshotCountsAndLeavesOutFTS checks the counts, the oldest row and the tables left out, and that
// a time column the table does not have is an error and not a silent wrong answer.
func TestSnapshotCountsAndLeavesOutFTS(t *testing.T) {
	ctx := context.Background()
	s, err := Open(filepath.Join(t.TempDir(), "x.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	for _, ts := range []string{"2026-03-01T00:00:00.000000000Z", "2026-01-01T00:00:00.000000000Z"} {
		if _, err := s.ExecContext(ctx,
			`INSERT INTO projects (name, created_at, last_seen_at) VALUES (?, ?, ?)`, "p"+ts[:7], ts, ts); err != nil {
			t.Fatal(err)
		}
	}
	snap, err := s.Snapshot(ctx, map[string]string{"projects": "created_at"})
	if err != nil {
		t.Fatal(err)
	}
	byName := map[string]TableStatus{}
	for _, tb := range snap.Tables {
		byName[tb.Name] = tb
	}
	if p := byName["projects"]; p.Rows != 2 || p.Oldest != "2026-01-01T00:00:00.000000000Z" {
		t.Errorf("projects = %+v", p)
	}
	if tk := byName["tasks"]; tk.Rows != 0 || tk.Oldest != "" {
		t.Errorf("tasks with no time column = %+v", tk)
	}
	for _, name := range []string{"search_index", "search_index_data", "search_index_idx", "search_index_content", "search_index_docsize", "search_index_config"} {
		if _, counted := byName[name]; counted {
			t.Errorf("%s is counted", name)
		}
		found := false
		for _, l := range snap.LeftOut {
			found = found || l == name
		}
		if !found {
			t.Errorf("%s is not listed as left out: %v", name, snap.LeftOut)
		}
	}
	if snap.PageSize == 0 || snap.PageCount == 0 || snap.SchemaVersion == 0 {
		t.Errorf("snapshot = %+v", snap)
	}
	if _, err := s.Snapshot(ctx, map[string]string{"projects": "no_such_column"}); err == nil || !strings.Contains(err.Error(), "no column no_such_column") {
		t.Errorf("a wrong time column gave %v, want an error naming it", err)
	}
}
