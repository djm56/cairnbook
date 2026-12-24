package store

import (
	"context"
	"database/sql"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// rebuildStatement is the line of migration 0013 that rebuilds the search index.
const rebuildStatement = "INSERT INTO search_index (search_index) VALUES ('rebuild');"

// The compactions redactUpgradeFlow can run between the upgrade and the redact.
const (
	// compactNone leaves the file as the upgrade made it: free pages that held text from before the
	// upgrade are still in the live .db.
	compactNone = "none"
	// compactVacuum runs VACUUM in place.
	compactVacuum = "vacuum"
	// compactBackupRestore is the compaction the docs give: a backup, restored as the live file.
	compactBackupRestore = "backup-restore"
)

// redactUpgradeFlow is the raw-bytes flow of a database that exists before 0013: it builds a v9
// database with a decided learning, migrates it to v12 (so 0010 backfills a learning_decisions row),
// writes the secret into a task, a note, an event and the learning, and updates those rows several times
// (each update of an indexed row leaves, before 0013, the delete markers and the old words of the
// previous index entry behind), all with neither setting on. It then upgrades through migration 0013
// (without its rebuild statement when rebuild is false), runs the compaction named by compact (the
// free pages of before the upgrade are only dropped by one), redacts every match, lets the checkpoint
// run, and returns what the raw bytes of the .db, the -wal and a backup made afterwards still hold,
// each as "<place> holds <needle>".
func redactUpgradeFlow(t *testing.T, rebuild bool, compact string) (leaks, before []string) {
	t.Helper()
	ctx := context.Background()
	dir := t.TempDir()
	path := filepath.Join(dir, "cairnbook.db")
	list, err := loadMigrations(migrationFiles)
	if err != nil {
		t.Fatal(err)
	}
	// 0014 and 0015 sit after 0013 and the test only reads and edits list[12], so a later migration is
	// applied on top and changes none of its steps: it asks for at least 14 and for 0013 at index 12.
	if len(list) < 14 || list[12].name != "redact" {
		t.Fatalf("%d migrations: this test upgrades from v12 through 0013 and must be revisited", len(list))
	}
	// The v12 database, written by a build with neither setting: no secure_delete in the DSN, and an
	// index whose option is not set.
	old, err := sql.Open("sqlite", path+"?_busy_timeout=5000&_foreign_keys=1&_journal_mode=WAL&_txlock=immediate")
	if err != nil {
		t.Fatal(err)
	}
	oldS := &Store{db: old}
	if err := migrate(old, list[:9]); err != nil {
		t.Fatal(err)
	}
	const word = "zebrafishquartz"
	secret := "key " + word + "-7731-plum"
	v := "before " + secret + " after"
	execT(t, oldS, `INSERT INTO projects (name, created_at, last_seen_at) VALUES ('p1', ?, ?)`, redactStamp, redactStamp)
	execT(t, oldS, `INSERT INTO learnings (project, agent, kind, title, body, status, decided_by, decided_at,
		decision_note, created_at) VALUES ('p1', 'main', 'finding', 'l', 'b', 'accepted', 'ops', ?, ?, ?)`, redactStamp, v, redactStamp)
	if err := migrate(old, list[:12]); err != nil {
		t.Fatal(err)
	}
	var backfilled int
	if err := old.QueryRow(`SELECT count(*) FROM learning_decisions WHERE backfilled = 1 AND note = ?`, v).Scan(&backfilled); err != nil || backfilled != 1 {
		t.Fatalf("backfilled decisions holding the secret = %d, err = %v", backfilled, err)
	}
	// One transaction writes the rows and a filler of other notes, so the index gets one segment. Then
	// two more commits update a task and a note: each deletes the row's index entry and inserts a new
	// one, which adds a segment of delete markers and new words and leaves the first segment's words
	// in place. Few commits keep the segments from being merged, which would drop the stale words:
	// FTS5 merges when four segments of a level pile up, so the state a busy server leaves is likelier
	// the more it is left unmerged, and this is the one a small test can make for certain.
	if err := oldS.WithTx(ctx, func(q Querier) error {
		execT(t, q, `INSERT INTO tasks (id, project, title, goal, status, priority, opened_at, updated_at)
			VALUES ('task-1', 'p1', 't0', ?, 'open', 'normal', ?, ?)`, v, redactStamp, redactStamp)
		execT(t, q, `INSERT INTO notes (task_id, project, title, body, created_by, updated_at) VALUES ('task-1', 'p1', 'n0', ?, 'main', ?)`, v, redactStamp)
		execT(t, q, `INSERT INTO events (task_id, project, agent, kind, text, occurred_at) VALUES ('task-1', 'p1', 'main', 'note', ?, ?)`, v, redactStamp)
		for i := 0; i < 300; i++ { // filler, so the index holds more than one page of other words
			execT(t, q, `INSERT INTO notes (task_id, project, title, body, created_by, updated_at) VALUES ('task-1', 'p1', ?, ?, 'main', ?)`,
				"filler "+strconv.Itoa(i), "filler body about nothing "+strings.Repeat("lorem ipsum ", 20), redactStamp)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	execT(t, oldS, `UPDATE tasks SET title = 't1' WHERE id = 'task-1'`)
	execT(t, oldS, `UPDATE notes SET title = 'n1' WHERE id = 1`)
	if _, err := oldS.CheckpointTruncate(ctx); err != nil {
		t.Fatal(err)
	}
	if err := old.Close(); err != nil {
		t.Fatal(err)
	}

	// The upgrade: the current DSN (secure_delete on), migration 0013.
	db, err := sql.Open("sqlite", path+"?"+dsnOptions)
	if err != nil {
		t.Fatal(err)
	}
	s := &Store{db: db}
	defer func() { s.Close() }() // s may be replaced by a restored copy below
	if !rebuild {
		if !strings.Contains(list[12].sql, rebuildStatement) {
			t.Fatal("migration 0013 has no rebuild statement to take out")
		}
		list[12].sql = strings.Replace(list[12].sql, rebuildStatement, "", 1)
	}
	if err := migrate(db, list); err != nil {
		t.Fatal(err)
	}
	switch compact {
	case compactVacuum:
		execT(t, s, `VACUUM`)
	case compactBackupRestore:
		// The documented path: stop the server, make a backup (VACUUM INTO writes a file without the free
		// pages of the old one), and restore that copy as the live database. The restore is a file
		// copy, so opening the copy stands for it.
		restored := filepath.Join(dir, "restored.db")
		if err := s.Backup(ctx, restored); err != nil {
			t.Fatal(err)
		}
		if err := s.Close(); err != nil {
			t.Fatal(err)
		}
		db2, err := sql.Open("sqlite", restored+"?"+dsnOptions)
		if err != nil {
			t.Fatal(err)
		}
		s, path = &Store{db: db2}, restored
	case compactNone:
	}
	if _, err := s.CheckpointTruncate(ctx); err != nil {
		t.Fatal(err)
	}
	places := map[string]string{"db": path, "wal": path + "-wal"}
	before = rawLeaks(t, places, secret, word, word[4:])
	if len(before) == 0 {
		t.Fatal("the secret is in no file before the redact: the test measures nothing")
	}

	matches, _, err := FindRedactMatches(ctx, s, secret)
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	var fields []RedactField
	for _, m := range matches {
		seen[m.Table+"."+m.Column] = true
		fields = append(fields, m.RedactField)
	}
	for _, want := range []string{"tasks.goal", "notes.body", "events.text", "learnings.decision_note", "learning_decisions.note"} {
		if !seen[want] {
			t.Errorf("find missed %s", want)
		}
	}
	if err := s.WithTx(ctx, func(q Querier) error {
		_, _, err := ApplyRedact(ctx, q, secret, fields)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if cp, err := s.CheckpointTruncate(ctx); err != nil || !cp.Complete {
		t.Fatalf("checkpoint = %+v, err = %v", cp, err)
	}
	copyPath := filepath.Join(dir, "after.db")
	if err := s.Backup(ctx, copyPath); err != nil {
		t.Fatal(err)
	}
	places["backup after redact"] = copyPath
	leaks = rawLeaks(t, places, secret, word, word[4:])
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	leaks = append(leaks, rawLeaks(t, map[string]string{"db after close": path, "wal after close": path + "-wal"}, secret, word, word[4:])...)
	return leaks, before
}

// TestRedactAfterUpgradeFromV12LeavesNoSecret is the measurement for a database that is already in use:
// a v12 file whose index holds stale copies from updates made before the option existed. With the rebuild
// of migration 0013, the redact leaves the secret in neither the .db, the -wal nor a backup made after.
// It also covers a backfilled learning_decisions row (migration 0010) holding the secret.
func TestRedactAfterUpgradeFromV12LeavesNoSecret(t *testing.T) {
	for _, compact := range []string{compactVacuum, compactBackupRestore} {
		t.Run(compact, func(t *testing.T) {
			leaks, before := redactUpgradeFlow(t, true, compact)
			t.Logf("upgrade with the rebuild and %s: before the redact: %v", compact, before)
			t.Logf("upgrade with the rebuild and %s: after the redact and the checkpoint, leaks: %v", compact, leaks)
			if len(leaks) != 0 {
				t.Errorf("the secret is still in the file: %v", leaks)
			}
		})
	}
}

// TestRedactAfterUpgradeWithoutCompactionKnownLeak is the honest statement of what the upgrade alone
// does. With the rebuild but no compaction, the backup made after the redact is clean (VACUUM INTO
// copies no free page), while the live .db may still hold words of the secret in free pages that the
// upgrade did not touch: that is the known leak the documented compaction (a backup, restored) removes,
// and TestRedactAfterUpgradeFromV12LeavesNoSecret shows it does. The test fails if the backup is not
// clean, and that the live file does still hold stale text (the fixture is deterministic: the text is in
// free pages from before the upgrade). If SQLite ever stops leaving it, the test says to revisit the docs.
func TestRedactAfterUpgradeWithoutCompactionKnownLeak(t *testing.T) {
	leaks, _ := redactUpgradeFlow(t, true, compactNone)
	var live []string
	for _, l := range leaks {
		if strings.HasPrefix(l, "backup after redact") {
			t.Errorf("the backup made after the redact is not clean: %s", l)
			continue
		}
		live = append(live, l)
	}
	t.Logf("upgrade with the rebuild and no compaction: the live file's known leaks: %v", live)
	if len(live) == 0 {
		t.Error("the live file holds no stale text without a compaction: the documented compaction step may no longer be needed, so revisit the docs")
	}
}

// TestRedactAfterUpgradeWithoutRebuildStillLeaks is the control: the same upgrade with the rebuild
// statement taken out of migration 0013 leaves the stale index entries, so the secret's words are
// still in the .db, or the test above does not need the rebuild.
func TestRedactAfterUpgradeWithoutRebuildStillLeaks(t *testing.T) {
	leaks, _ := redactUpgradeFlow(t, false, compactVacuum)
	t.Logf("upgrade without the rebuild: after the redact and the checkpoint, leaks: %v", leaks)
	if len(leaks) == 0 {
		t.Error("without the rebuild nothing leaks: the stale entries are not made, or the rebuild is not needed")
	}
}
