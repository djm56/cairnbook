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

// redactUpgradeFlow is the raw-bytes flow of a database that exists before 0013: it builds a v9
// database with a decided learning, migrates it to v12 (so 0010 backfills a learning_decisions row),
// writes the secret into a task, a note, an event and the learning, and updates those rows several times
// (each update of an indexed row leaves, before 0013, the delete markers and the old words of the
// previous index entry behind), all with neither setting on. It then upgrades through migration 0013
// (without its rebuild statement when rebuild is false), runs a VACUUM, which stands for the compaction
// that the operator is to run for the free space of before the upgrade and which copies the index's
// segments as they are, redacts every match, lets the checkpoint run, and returns what the raw bytes of
// the .db, the -wal and a backup made afterwards still hold.
func redactUpgradeFlow(t *testing.T, rebuild bool) (leaks, before []string) {
	t.Helper()
	ctx := context.Background()
	dir := t.TempDir()
	path := filepath.Join(dir, "cairnbook.db")
	list, err := loadMigrations(migrationFiles)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 13 {
		t.Fatalf("%d migrations: this test upgrades from v12 to v13 and must be revisited", len(list))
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
	defer s.Close()
	if !rebuild {
		if !strings.Contains(list[12].sql, rebuildStatement) {
			t.Fatal("migration 0013 has no rebuild statement to take out")
		}
		list[12].sql = strings.Replace(list[12].sql, rebuildStatement, "", 1)
	}
	if err := migrate(db, list); err != nil {
		t.Fatal(err)
	}
	execT(t, s, `VACUUM`)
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
	leaks, before := redactUpgradeFlow(t, true)
	t.Logf("upgrade with the rebuild: before the redact: %v", before)
	t.Logf("upgrade with the rebuild: after the redact and the checkpoint, leaks: %v", leaks)
	if len(leaks) != 0 {
		t.Errorf("the secret is still in the file: %v", leaks)
	}
}

// TestRedactAfterUpgradeWithoutRebuildStillLeaks is the control: the same upgrade with the rebuild
// statement taken out of migration 0013 leaves the stale index entries, so the secret's words are
// still in the .db, or the test above does not need the rebuild.
func TestRedactAfterUpgradeWithoutRebuildStillLeaks(t *testing.T) {
	leaks, _ := redactUpgradeFlow(t, false)
	t.Logf("upgrade without the rebuild: after the redact and the checkpoint, leaks: %v", leaks)
	if len(leaks) == 0 {
		t.Error("without the rebuild nothing leaks: the stale entries are not made, or the rebuild is not needed")
	}
}
