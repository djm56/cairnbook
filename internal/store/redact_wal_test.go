package store

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// buildV12 writes a closed, checkpointed v12 database at path with a few thousand notes, and returns
// the migration list.
func buildV12(t *testing.T, path string) []migration {
	t.Helper()
	ctx := context.Background()
	list, err := loadMigrations(migrationFiles)
	if err != nil {
		t.Fatal(err)
	}
	// A migration after 0013 is applied on top and changes none of this test's steps.
	if len(list) < 14 || list[12].name != "redact" {
		t.Fatalf("%d migrations: this test upgrades from v12 through 0013 and must be revisited", len(list))
	}
	old, err := sql.Open("sqlite", path+"?_busy_timeout=5000&_foreign_keys=1&_journal_mode=WAL&_txlock=immediate")
	if err != nil {
		t.Fatal(err)
	}
	oldS := &Store{db: old}
	if err := migrate(old, list[:12]); err != nil {
		t.Fatal(err)
	}
	execT(t, oldS, `INSERT INTO projects (name, created_at, last_seen_at) VALUES ('p1', ?, ?)`, redactStamp, redactStamp)
	execT(t, oldS, `INSERT INTO tasks (id, project, title, goal, status, priority, opened_at, updated_at)
		VALUES ('task-1', 'p1', 't', 'g', 'open', 'normal', ?, ?)`, redactStamp, redactStamp)
	if err := oldS.WithTx(ctx, func(q Querier) error {
		for i := 0; i < 4000; i++ {
			execT(t, q, `INSERT INTO notes (task_id, project, title, body, created_by, updated_at) VALUES ('task-1', 'p1', ?, ?, 'main', ?)`,
				"note "+strconv.Itoa(i), "body "+strconv.Itoa(i)+" "+strings.Repeat("lorem ipsum dolor ", 30), redactStamp)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := oldS.CheckpointTruncate(ctx); err != nil {
		t.Fatal(err)
	}
	if err := old.Close(); err != nil {
		t.Fatal(err)
	}
	return list
}

// fileSize returns the size of path, or 0 when it does not exist.
func fileSize(path string) int64 {
	fi, err := os.Stat(path)
	if err != nil {
		return 0
	}
	return fi.Size()
}

// TestOpenAfterUpgradeEmptiesTheWAL measures what migration 0013's index rebuild leaves in the -wal and
// checks that Open folds it into the file. Two copies of one v12 file: one is migrated on a plain
// connection (nothing folds the -wal away, so its size is the cost of the rebuild), the other through
// Open, which must leave the -wal empty.
func TestOpenAfterUpgradeEmptiesTheWAL(t *testing.T) {
	dir := t.TempDir()
	base := filepath.Join(dir, "v12.db")
	list := buildV12(t, base)
	raw, err := os.ReadFile(base)
	if err != nil {
		t.Fatal(err)
	}
	plain, viaOpen := filepath.Join(dir, "plain.db"), filepath.Join(dir, "open.db")
	for _, p := range []string{plain, viaOpen} {
		if err := os.WriteFile(p, raw, 0o600); err != nil {
			t.Fatal(err)
		}
	}

	db, err := sql.Open("sqlite", plain+"?"+dsnOptions)
	if err != nil {
		t.Fatal(err)
	}
	if err := migrate(db, list); err != nil {
		t.Fatal(err)
	}
	walPlain := fileSize(plain + "-wal")
	t.Logf("v12 file %d bytes; after migration 0013 on a plain connection the -wal is %d bytes and the file %d bytes", len(raw), walPlain, fileSize(plain))
	if walPlain == 0 {
		t.Error("the -wal is empty after a plain migration: the measurement shows nothing, or the rebuild no longer writes to it")
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	s, err := Open(viaOpen)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if n := fileSize(viaOpen + "-wal"); n != 0 {
		t.Errorf("after Open upgraded the file the -wal is %d bytes, want 0", n)
	}
}

// TestSearchIndexedTablesMatchTheTriggers ties searchIndexedTables, which decides what counts toward the
// row cap, to the schema: a redact table is in the map exactly when an update trigger of the search
// index (search_<name>_au) follows it. A migration that indexes another table, or drops a trigger, fails
// here until the map is changed.
func TestSearchIndexedTablesMatchTheTriggers(t *testing.T) {
	s := openTemp(t)
	rows, err := s.QueryContext(context.Background(), `SELECT tbl_name FROM sqlite_master WHERE type = 'trigger' AND name LIKE 'search%_au'`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	followed := map[string]bool{}
	for rows.Next() {
		var table string
		if err := rows.Scan(&table); err != nil {
			t.Fatal(err)
		}
		if _, covered := lookupRedactTable(table); covered {
			followed[table] = true
		}
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	for table := range followed {
		if !searchIndexedTables[table] {
			t.Errorf("%s has a search update trigger but is not in searchIndexedTables", table)
		}
	}
	for table := range searchIndexedTables {
		if !followed[table] {
			t.Errorf("%s is in searchIndexedTables but no search update trigger follows it", table)
		}
	}
}
