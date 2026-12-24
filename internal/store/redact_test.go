package store

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
)

// redactStamp is the time every fixture row carries, in the stored form of codec.go.
const redactStamp = "2026-12-01T10:00:00.000000000Z"

// execT runs one statement on q and fails the test on an error.
func execT(t *testing.T, q Querier, query string, args ...any) {
	t.Helper()
	if _, err := q.ExecContext(context.Background(), query, args...); err != nil {
		t.Fatalf("%s: %v", query, err)
	}
}

// seedRedactFixtures writes one row into each of several covered tables, every covered column of
// which holds the secret between two words. It covers indexed tables (tasks, events, learnings,
// notes), an unindexed one (steps), a composite-key one (task_files) and learning_decisions.
func seedRedactFixtures(t *testing.T, q Querier, secret string) {
	t.Helper()
	v := "before " + secret + " after"
	execT(t, q, `INSERT INTO projects (name, created_at, last_seen_at) VALUES ('p1', ?, ?)`, redactStamp, redactStamp)
	execT(t, q, `INSERT INTO tasks (id, project, title, goal, context, constraints, status, priority,
		next_action, blockers, outcome_summary, no_lessons_reason, opened_at, updated_at)
		VALUES ('task-1', 'p1', ?, ?, ?, ?, 'open', 'normal', ?, ?, ?, ?, ?, ?)`,
		v, v, v, v, v, v, v, v, redactStamp, redactStamp)
	execT(t, q, `INSERT INTO events (task_id, project, agent, kind, text, data, occurred_at)
		VALUES ('task-1', 'p1', 'main', 'note', ?, ?, ?)`, v, `{"k":"`+secret+`"}`, redactStamp)
	execT(t, q, `INSERT INTO learnings (project, agent, kind, title, body, rationale, example, status,
		decision_note, created_at) VALUES ('p1', 'main', 'finding', ?, ?, ?, ?, 'proposed', ?, ?)`,
		v, v, v, v, v, redactStamp)
	execT(t, q, `INSERT INTO notes (task_id, project, title, body, created_by, updated_at)
		VALUES ('task-1', 'p1', ?, ?, 'main', ?)`, v, v, redactStamp)
	execT(t, q, `INSERT INTO steps (task_id, position, title, status, summary) VALUES ('task-1', 1, ?, 'pending', ?)`, v, v)
	execT(t, q, `INSERT INTO task_files (task_id, role, ord, path, note) VALUES ('task-1', 'key', 1, ?, ?)`, v, v)
	execT(t, q, `INSERT INTO learning_decisions (learning_id, status, note, decided_by, decided_at)
		VALUES (1, 'accepted', ?, 'ops', ?)`, v, redactStamp)
}

// TestSQLiteSupportsFTS5SecureDelete records the SQLite version modernc.org/sqlite bundles and fails
// when it is older than 3.42, the first with the FTS5 'secure-delete' option (PLAN §10, question 13).
func TestSQLiteSupportsFTS5SecureDelete(t *testing.T) {
	s := openTemp(t)
	var v string
	if err := s.db.QueryRow(`SELECT sqlite_version()`).Scan(&v); err != nil {
		t.Fatal(err)
	}
	t.Logf("select sqlite_version() = %s", v)
	parts := strings.Split(v, ".")
	major, _ := strconv.Atoi(parts[0])
	minor, _ := strconv.Atoi(parts[1])
	if major < 3 || (major == 3 && minor < 42) {
		t.Fatalf("SQLite %s is older than 3.42: no FTS5 secure-delete", v)
	}
}

// TestSecureDeleteIsOnForEveryConnection checks that each connection of the pool, and each open of
// OpenExisting and OpenExistingReadOnly, has PRAGMA secure_delete on, and that a read-only open of a
// backup copy still works with it.
func TestSecureDeleteIsOnForEveryConnection(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	path := filepath.Join(dir, "cairnbook.db")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	// Hold several connections at once, so the pool opens more than one.
	var conns []*sql.Conn
	for i := 0; i < 4; i++ {
		c, err := s.db.Conn(ctx)
		if err != nil {
			t.Fatal(err)
		}
		conns = append(conns, c)
	}
	for i, c := range conns {
		var on int
		if err := c.QueryRowContext(ctx, `PRAGMA secure_delete`).Scan(&on); err != nil {
			t.Fatal(err)
		}
		if on != 1 {
			t.Errorf("connection %d: secure_delete = %d, want 1", i, on)
		}
		c.Close()
	}

	copyPath := filepath.Join(dir, "copy.db")
	if err := s.Backup(ctx, copyPath); err != nil {
		t.Fatal(err)
	}
	for name, open := range map[string]func(string) (*Store, error){
		"OpenExisting": OpenExisting, "OpenExistingReadOnly": OpenExistingReadOnly,
	} {
		c, err := open(copyPath)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		var on, n int
		if err := c.db.QueryRowContext(ctx, `PRAGMA secure_delete`).Scan(&on); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if err := c.db.QueryRowContext(ctx, `SELECT count(*) FROM sqlite_master`).Scan(&n); err != nil || n == 0 {
			t.Fatalf("%s: read failed: n = %d, err = %v", name, n, err)
		}
		if on != 1 {
			t.Errorf("%s: secure_delete = %d, want 1", name, on)
		}
		c.Close()
	}
}

// TestFTS5SecureDeleteIsSetAndPersists checks that migration 0013 stored the FTS5 secure-delete
// option in the index's configuration, and that a reopen still has it.
func TestFTS5SecureDeleteIsSetAndPersists(t *testing.T) {
	path := filepath.Join(t.TempDir(), "cairnbook.db")
	for i := 0; i < 2; i++ {
		s, err := Open(path)
		if err != nil {
			t.Fatal(err)
		}
		var v string
		if err := s.db.QueryRow(`SELECT v FROM search_index_config WHERE k = 'secure-delete'`).Scan(&v); err != nil {
			t.Fatalf("open %d: %v", i+1, err)
		}
		if v != "1" {
			t.Errorf("open %d: secure-delete = %q, want 1", i+1, v)
		}
		s.Close()
	}
}

// TestRedactMarkerMatchesTheTrigger holds RedactMarker and the marker written into the
// learning_decisions trigger of migration 0013 together: change one and this fails.
func TestRedactMarkerMatchesTheTrigger(t *testing.T) {
	s := openTemp(t)
	var sqlText string
	if err := s.db.QueryRow(`SELECT sql FROM sqlite_master WHERE type = 'trigger' AND name = 'learning_decisions_no_update'`).Scan(&sqlText); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(sqlText, "'"+RedactMarker+"'") {
		t.Errorf("the trigger does not name the marker %q:\n%s", RedactMarker, sqlText)
	}
}

// TestLearningDecisionsAllowsOnlyTheRedactUpdate checks migration 0013's trigger: the one UPDATE that
// sets a note that holds text to the marker, with every other column unchanged, goes through, and every
// other UPDATE and every DELETE is refused with the append-only message.
func TestLearningDecisionsAllowsOnlyTheRedactUpdate(t *testing.T) {
	ctx := context.Background()
	s := openTemp(t)
	seedRedactFixtures(t, s, "hunter2hunter2")
	execT(t, s, `INSERT INTO learnings (project, agent, kind, title, body, status, created_at)
		VALUES ('p1', 'main', 'finding', 't', 'b', 'proposed', ?)`, redactStamp)
	// Row 1 has a note; row 2 has none and holds every nullable column set, to test the IS comparisons.
	execT(t, s, `INSERT INTO learning_decisions (learning_id, status, note, superseded_by, deferred_until, decided_by, decided_at)
		VALUES (2, 'deferred', NULL, 1, ?, 'ops', ?)`, redactStamp, redactStamp)

	refused := []string{
		`UPDATE learning_decisions SET note = 'something else' WHERE id = 1`,
		`UPDATE learning_decisions SET note = NULL WHERE id = 1`,
		`UPDATE learning_decisions SET note = '[redacted] ' WHERE id = 1`,
		`UPDATE learning_decisions SET note = '[redacted]', status = 'rejected' WHERE id = 1`,
		`UPDATE learning_decisions SET status = 'rejected' WHERE id = 1`,
		`UPDATE learning_decisions SET id = 99 WHERE id = 1`,
		`UPDATE learning_decisions SET learning_id = 2 WHERE id = 1`,
		`UPDATE learning_decisions SET decided_by = 'x' WHERE id = 1`,
		`UPDATE learning_decisions SET decided_at = '2027-01-01T00:00:00.000000000Z' WHERE id = 1`,
		`UPDATE learning_decisions SET superseded_by = 2 WHERE id = 1`,
		`UPDATE learning_decisions SET deferred_until = '2027-01-01T00:00:00.000000000Z' WHERE id = 1`,
		`UPDATE learning_decisions SET backfilled = 1 WHERE id = 1`,
		`UPDATE learning_decisions SET inferred = 1 WHERE id = 1`,
		// A note that is NULL is not text to redact: the marker may not be written into it.
		`UPDATE learning_decisions SET note = '[redacted]' WHERE id = 2`,
		// Changing another column of a row that has a nullable column set.
		`UPDATE learning_decisions SET superseded_by = NULL WHERE id = 2`,
		`DELETE FROM learning_decisions WHERE id = 1`,
		`DELETE FROM learning_decisions`,
	}
	for _, q := range refused {
		_, err := s.ExecContext(ctx, q)
		if err == nil || !strings.Contains(err.Error(), "learning_decisions is append-only") {
			t.Errorf("%s: err = %v, want the append-only refusal", q, err)
		}
	}
	var note string
	if err := s.QueryRowContext(ctx, `SELECT note FROM learning_decisions WHERE id = 1`).Scan(&note); err != nil || note == RedactMarker {
		t.Fatalf("a refused update changed the row: note = %q, err = %v", note, err)
	}
	var n int
	if err := s.QueryRowContext(ctx, `SELECT count(*) FROM learning_decisions`).Scan(&n); err != nil || n != 2 {
		t.Fatalf("rows = %d, err = %v, want 2", n, err)
	}

	execT(t, s, `UPDATE learning_decisions SET note = '[redacted]' WHERE id = 1`)
	if err := s.QueryRowContext(ctx, `SELECT note FROM learning_decisions WHERE id = 1`).Scan(&note); err != nil || note != RedactMarker {
		t.Fatalf("the redact update: note = %q, err = %v", note, err)
	}
	// A second pass of the same shape (the note is already the marker) changes nothing and is allowed.
	execT(t, s, `UPDATE learning_decisions SET note = '[redacted]' WHERE id = 1`)
}

// TestRedactColumnsCoverEveryTextColumn fails when a migration adds a table that is neither in the
// redact list nor named as left out, or a TEXT column to a covered table that is neither covered nor
// named as skipped with a reason. Add the decision to redactTables or redactUncoveredTables.
func TestRedactColumnsCoverEveryTextColumn(t *testing.T) {
	s := openTemp(t)
	rows, err := s.db.Query(`SELECT name FROM sqlite_master WHERE type = 'table'
		AND name NOT LIKE 'sqlite_%' AND name NOT LIKE 'search_index%' ORDER BY name`)
	if err != nil {
		t.Fatal(err)
	}
	var tables []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			t.Fatal(err)
		}
		tables = append(tables, name)
	}
	rows.Close()

	seen := map[string]bool{}
	for _, name := range tables {
		seen[name] = true
		entry, covered := lookupRedactTable(name)
		reason, uncovered := redactUncoveredTables[name]
		switch {
		case covered && uncovered:
			t.Errorf("table %s is both in redactTables and in redactUncoveredTables", name)
		case !covered && !uncovered:
			t.Errorf("table %s is in neither redactTables nor redactUncoveredTables: decide whether a redact reaches it", name)
		case uncovered && reason == "":
			t.Errorf("table %s is left out of a redact with no reason", name)
		}
		if !covered {
			continue
		}
		cols := map[string]string{} // name -> declared type
		info, err := s.db.Query(`SELECT name, type FROM pragma_table_info(?)`, name)
		if err != nil {
			t.Fatal(err)
		}
		for info.Next() {
			var cn, ct string
			if err := info.Scan(&cn, &ct); err != nil {
				t.Fatal(err)
			}
			cols[cn] = strings.ToUpper(ct)
		}
		info.Close()
		for _, c := range entry.Columns {
			if cols[c] != "TEXT" {
				t.Errorf("%s.%s is in the redact list but is not a TEXT column (type %q)", name, c, cols[c])
			}
			if _, both := entry.Skipped[c]; both {
				t.Errorf("%s.%s is both covered and skipped", name, c)
			}
		}
		for c, reason := range entry.Skipped {
			if cols[c] != "TEXT" {
				t.Errorf("%s.%s is skipped but is not a TEXT column (type %q): remove it from Skipped", name, c, cols[c])
			}
			if reason == "" {
				t.Errorf("%s.%s is skipped with no reason", name, c)
			}
		}
		for c, ct := range cols {
			isCovered := false
			for _, cc := range entry.Columns {
				if cc == c {
					isCovered = true
				}
			}
			_, isSkipped := entry.Skipped[c]
			if ct == "TEXT" && !isCovered && !isSkipped {
				t.Errorf("%s.%s is a TEXT column that a redact neither reaches nor skips: add it to Columns or to Skipped with a reason", name, c)
			}
		}
	}
	for _, e := range redactTables {
		if !seen[e.Table] {
			t.Errorf("redactTables names %s, which is not an ordinary table of the schema", e.Table)
		}
	}
	for name := range redactUncoveredTables {
		if !seen[name] {
			t.Errorf("redactUncoveredTables names %s, which is not an ordinary table of the schema", name)
		}
	}
}

// TestRedactFindAndApply checks the mechanics of a find and an apply over the fixtures: a literal,
// case-sensitive match, a composite row reference, a snippet that holds the context, the row and its
// id kept, the neighbouring text kept, a second apply skipped, and a field outside the list refused.
func TestRedactFindAndApply(t *testing.T) {
	ctx := context.Background()
	s := openTemp(t)
	const secret = "Quartz_7731%plum"
	seedRedactFixtures(t, s, secret)

	// Not a match: another case, and two LIKE patterns that would match the secret.
	for _, miss := range []string{"quartz_7731%plum", "Quartz_7731%pl_m", "Q%z_7731"} {
		got, _, err := FindRedactMatches(ctx, s, miss)
		if err != nil || len(got) != 0 {
			t.Errorf("find %q: %d matches, err = %v, want none", miss, len(got), err)
		}
	}
	got, truncated, err := FindRedactMatches(ctx, s, secret)
	if err != nil || truncated {
		t.Fatalf("find: truncated = %v, err = %v", truncated, err)
	}
	want := map[RedactField]bool{}
	for _, c := range []string{"title", "goal", "context", "constraints", "next_action", "blockers", "outcome_summary", "no_lessons_reason"} {
		want[RedactField{"tasks", "task-1", c}] = true
	}
	for _, f := range []RedactField{
		{"events", "1", "text"}, {"events", "1", "data"},
		{"learnings", "1", "title"}, {"learnings", "1", "body"}, {"learnings", "1", "rationale"},
		{"learnings", "1", "example"}, {"learnings", "1", "decision_note"},
		{"notes", "1", "title"}, {"notes", "1", "body"},
		{"steps", "1", "title"}, {"steps", "1", "summary"},
		{"task_files", "task-1/key/1", "path"}, {"task_files", "task-1/key/1", "note"},
		{"learning_decisions", "1", "note"},
	} {
		want[f] = true
	}
	if len(got) != len(want) {
		t.Fatalf("%d matches, want %d: %+v", len(got), len(want), got)
	}
	for _, m := range got {
		if !want[m.RedactField] {
			t.Errorf("unexpected match %+v", m.RedactField)
		}
		if m.Project != "p1" {
			t.Errorf("%+v: project = %q, want p1", m.RedactField, m.Project)
		}
		if !strings.Contains(m.Snippet, "before "+secret+" after") && m.Table != "events" {
			t.Errorf("%+v: snippet = %q, want the context", m.RedactField, m.Snippet)
		}
	}

	// Choose all but the task goal: that field must be left alone.
	var fields []RedactField
	for _, m := range got {
		if m.Table == "tasks" && m.Column == "goal" {
			continue
		}
		fields = append(fields, m.RedactField)
	}
	// A duplicate counts as skipped, not as a second change.
	fields = append(fields, fields[0])
	changed, skipped, err := ApplyRedact(ctx, s, secret, fields)
	if err != nil {
		t.Fatal(err)
	}
	if len(changed) != len(want)-1 || skipped != 1 {
		t.Fatalf("changed %d, skipped %d, want %d and 1", len(changed), skipped, len(want)-1)
	}
	var goal, title, body string
	if err := s.QueryRowContext(ctx, `SELECT goal, title FROM tasks WHERE id = 'task-1'`).Scan(&goal, &title); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(goal, secret) || title != "before "+RedactMarker+" after" {
		t.Errorf("goal = %q, title = %q: the goal must be untouched and the title redacted", goal, title)
	}
	if err := s.QueryRowContext(ctx, `SELECT body FROM learnings WHERE id = 1`).Scan(&body); err != nil || body != "before "+RedactMarker+" after" {
		t.Errorf("learning body = %q, err = %v", body, err)
	}
	// The learning_decisions row keeps its id, and its whole note is the marker: the trigger allows
	// no other change.
	var note, by string
	if err := s.QueryRowContext(ctx, `SELECT note, decided_by FROM learning_decisions WHERE id = 1`).Scan(&note, &by); err != nil ||
		note != RedactMarker || by != "ops" {
		t.Errorf("decision note = %q, decided_by = %q, err = %v", note, by, err)
	}

	// Applying again changes nothing: every field is skipped.
	changed, skipped, err = ApplyRedact(ctx, s, secret, fields[:3])
	if err != nil || len(changed) != 0 || skipped != 3 {
		t.Errorf("second apply: changed %d, skipped %d, err = %v", len(changed), skipped, err)
	}

	// A field outside the list is refused before anything is written, and the error names nothing.
	for _, f := range []RedactField{
		{"tasks", "task-1", "status"}, {"tasks", "task-1", "id"}, {"api_keys", "1", "name"},
		{"account_events", "1", "detail"}, {"nothing", "1", "x"}, {"tasks", "", "title"},
		{"tasks", "task-1", "title; DROP TABLE tasks"},
	} {
		_, _, err := ApplyRedact(ctx, s, secret, []RedactField{{"tasks", "task-1", "goal"}, f})
		if err == nil {
			t.Errorf("%+v: no error", f)
			continue
		}
		if strings.Contains(err.Error(), secret) {
			t.Errorf("%+v: the error holds the text: %v", f, err)
		}
		var g string
		if err := s.QueryRowContext(ctx, `SELECT goal FROM tasks WHERE id = 'task-1'`).Scan(&g); err != nil || !strings.Contains(g, secret) {
			t.Errorf("%+v: the goal was written before the refusal: %q", f, g)
		}
	}

	// A text the marker can make again would leave text in place: refused, and rolled back by the caller.
	err = s.WithTx(ctx, func(q Querier) error {
		_, _, err := ApplyRedact(ctx, q, RedactMarker, []RedactField{{"tasks", "task-1", "title"}})
		return err
	})
	if !errors.Is(err, ErrRedactLeftText) {
		t.Errorf("a text equal to the marker: err = %v, want ErrRedactLeftText", err)
	}
}

// TestRedactFindTruncates checks that a find stops at MaxRedactMatches and says so.
func TestRedactFindTruncates(t *testing.T) {
	ctx := context.Background()
	s := openTemp(t)
	execT(t, s, `INSERT INTO projects (name, created_at, last_seen_at) VALUES ('p1', ?, ?)`, redactStamp, redactStamp)
	err := s.WithTx(ctx, func(q Querier) error {
		for i := 0; i < MaxRedactMatches+5; i++ {
			execT(t, q, `INSERT INTO tasks (id, project, title, goal, status, priority, opened_at, updated_at)
				VALUES (?, 'p1', 'common words', 'g', 'open', 'normal', ?, ?)`, "task-"+strconv.Itoa(i), redactStamp, redactStamp)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	got, truncated, err := FindRedactMatches(ctx, s, "common words")
	if err != nil || !truncated || len(got) != MaxRedactMatches {
		t.Fatalf("%d matches, truncated = %v, err = %v", len(got), truncated, err)
	}
}

// TestRedactErrorsHoldNoText checks that a failing find and a failing apply return no error that holds
// the text: the context is cancelled, so SQLite is never reached.
func TestRedactErrorsHoldNoText(t *testing.T) {
	s := openTemp(t)
	seedRedactFixtures(t, s, "zq-secret-zq")
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, _, err := FindRedactMatches(ctx, s, "zq-secret-zq")
	if err == nil || strings.Contains(err.Error(), "zq-secret-zq") {
		t.Errorf("find: err = %v", err)
	}
	_, _, err = ApplyRedact(ctx, s, "zq-secret-zq", []RedactField{{"tasks", "task-1", "goal"}})
	if err == nil || strings.Contains(err.Error(), "zq-secret-zq") {
		t.Errorf("apply: err = %v", err)
	}
}

// TestSnippet checks the cut of a snippet: the context either side, an ellipsis where it is cut, one
// line, and a multi-byte character kept whole.
func TestSnippet(t *testing.T) {
	long := strings.Repeat("é", 50)
	for _, tc := range []struct{ value, text, want string }{
		{"abc SECRET def", "SECRET", "abc SECRET def"},
		{long + "SECRET" + long, "SECRET", "…" + strings.Repeat("é", 30) + "SECRET" + strings.Repeat("é", 30) + "…"},
		{"a\nSECRET\r\nb\tc", "SECRET", "a SECRET b c"},
		{"SECRET", "SECRET", "SECRET"},
	} {
		if got := snippet(tc.value, tc.text); got != tc.want {
			t.Errorf("snippet(%q, %q) = %q, want %q", tc.value, tc.text, got, tc.want)
		}
	}
	long2 := strings.Repeat("x", 300)
	if got := snippet(long2, long2); got != strings.Repeat("x", maxSnippetMatchRunes)+"…" {
		t.Errorf("a long match is not cut: %d bytes", len(got))
	}
}

// rawLeaks returns the names of the places, among the database file, its -wal and a backup copy
// made after the redact, that hold any of needles. needles are tried as raw bytes.
func rawLeaks(t *testing.T, places map[string]string, needles ...string) []string {
	t.Helper()
	var leaks []string
	for name, path := range places {
		b, err := os.ReadFile(path)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			t.Fatal(err)
		}
		for _, n := range needles {
			if strings.Contains(string(b), n) {
				leaks = append(leaks, name+" holds "+strconv.Quote(n))
			}
		}
	}
	return leaks
}

// redactRawBytesFlow runs the flow of PLAN §10 question 13 on a file database in WAL mode: it seeds the
// secret into indexed and unindexed covered tables and learning_decisions, checkpoints, redacts every
// match, lets the checkpoint run, and returns what the raw bytes of the .db, the -wal and a VACUUM INTO
// copy still hold (the whole secret, and the one word of it that the search index stores as a term).
// pragma and fts switch the two settings: PRAGMA secure_delete on every connection, and the FTS5
// secure-delete option of the index. Both false is the control that shows the check can fail.
func redactRawBytesFlow(t *testing.T, pragma, fts bool) (leaks []string, before []string, checkpoint CheckpointResult) {
	t.Helper()
	ctx := context.Background()
	dir := t.TempDir()
	path := filepath.Join(dir, "cairnbook.db")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if !pragma || !fts {
		// Reopen with the settings as asked: the pragma only through the DSN, the option in the index.
		if err := s.Close(); err != nil {
			t.Fatal(err)
		}
		dsn := path + "?_busy_timeout=5000&_foreign_keys=1&_journal_mode=WAL&_txlock=immediate"
		if pragma {
			dsn += "&_pragma=secure_delete(1)"
		}
		db, err := sql.Open("sqlite", dsn)
		if err != nil {
			t.Fatal(err)
		}
		s = &Store{db: db}
		execT(t, s, `INSERT INTO search_index (search_index, rank) VALUES ('secure-delete', ?)`, map[bool]int{true: 1, false: 0}[fts])
		var on int
		if err := s.db.QueryRow(`PRAGMA secure_delete`).Scan(&on); err != nil || (on == 1) != pragma {
			t.Fatalf("secure_delete = %d, want %v, err = %v", on, pragma, err)
		}
	}
	defer s.Close()

	const word = "zebrafishquartz"
	secret := "key " + word + "-7731-plum"
	err = s.WithTx(ctx, func(q Querier) error {
		seedRedactFixtures(t, q, secret)
		// More rows around it, so the index and the tables hold more than one page of other text.
		for i := 0; i < 300; i++ {
			n := strconv.Itoa(i)
			execT(t, q, `INSERT INTO notes (task_id, project, title, body, created_by, updated_at)
				VALUES ('task-1', 'p1', ?, ?, 'main', ?)`, "filler title "+n, "filler body about nothing "+n+" "+strings.Repeat("lorem ipsum ", 20), redactStamp)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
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
	if err != nil || len(matches) == 0 {
		t.Fatalf("find: %d matches, err = %v", len(matches), err)
	}
	var fields []RedactField
	for _, m := range matches {
		fields = append(fields, m.RedactField)
	}
	if err := s.WithTx(ctx, func(q Querier) error {
		_, _, err := ApplyRedact(ctx, q, secret, fields)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	checkpoint, err = s.CheckpointTruncate(ctx)
	if err != nil {
		t.Fatal(err)
	}
	copyPath := filepath.Join(dir, "after.db")
	if err := s.Backup(ctx, copyPath); err != nil {
		t.Fatal(err)
	}
	places["backup after redact"] = copyPath
	leaks = rawLeaks(t, places, secret, word, word[4:])
	// Closed, the last connection folds the -wal into the file and removes it: read the file once more.
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	leaks = append(leaks, rawLeaks(t, map[string]string{"db after close": path, "wal after close": path + "-wal"}, secret, word, word[4:])...)
	return leaks, before, checkpoint
}

// TestRedactLeavesNoSecretInTheFile measures PLAN §10 question 13: after a redact and its checkpoint,
// the secret is in neither the .db, nor the -wal, nor a backup made after (the secret as written, and
// the word that the search index stores).
func TestRedactLeavesNoSecretInTheFile(t *testing.T) {
	leaks, before, cp := redactRawBytesFlow(t, true, true)
	t.Logf("secure-delete ON: before the redact: %v", before)
	t.Logf("secure-delete ON: checkpoint after the redact: busy=%v complete=%v", cp.Busy, cp.Complete)
	t.Logf("secure-delete ON: after the redact and the checkpoint, leaks: %v", leaks)
	if !cp.Complete {
		t.Errorf("the checkpoint did not complete: %+v", cp)
	}
	if len(leaks) != 0 {
		t.Errorf("the secret is still in the file: %v", leaks)
	}
}

// TestRedactWithSecureDeleteOffStillLeaks is the control of the test above: the same flow with
// PRAGMA secure_delete and the FTS5 option off. It must leave the secret in a file, or the test above
// would pass whatever the settings.
func TestRedactWithSecureDeleteOffStillLeaks(t *testing.T) {
	leaks, before, cp := redactRawBytesFlow(t, false, false)
	t.Logf("secure-delete OFF: before the redact: %v", before)
	t.Logf("secure-delete OFF: checkpoint after the redact: busy=%v complete=%v", cp.Busy, cp.Complete)
	t.Logf("secure-delete OFF: after the redact and the checkpoint, leaks: %v", leaks)
	if len(leaks) == 0 {
		t.Error("with secure-delete off the secret is in no file: the raw-bytes check cannot fail")
	}
}

// TestRedactEachSecureDeleteSettingMatters logs what each setting does alone: only the pragma, and
// only the FTS5 option. It asserts that neither alone is enough, so a later change that drops one of
// the two is caught: the pragma alone leaves the index's copy, and the option alone leaves the page's.
func TestRedactEachSecureDeleteSettingMatters(t *testing.T) {
	for _, tc := range []struct {
		name        string
		pragma, fts bool
	}{{"pragma only", true, false}, {"fts5 option only", false, true}} {
		leaks, _, _ := redactRawBytesFlow(t, tc.pragma, tc.fts)
		t.Logf("%s: leaks after the redact and the checkpoint: %v", tc.name, leaks)
		if len(leaks) == 0 {
			t.Errorf("%s: no leak, so the other setting is not needed: say so and drop it, or fix the fixture", tc.name)
		}
	}
}

// TestCheckpointTruncateReportsBusy checks that a reader that holds a snapshot makes the checkpoint
// report busy, and that it is a result, not an error.
func TestCheckpointTruncateReportsBusy(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "cairnbook.db")
	first, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	first.Close()
	// A short busy timeout, so the checkpoint gives up on the reader at once and the test stays quick.
	db, err := sql.Open("sqlite", path+"?_busy_timeout=50&_foreign_keys=1&_journal_mode=WAL&_txlock=immediate")
	if err != nil {
		t.Fatal(err)
	}
	s := &Store{db: db}
	defer s.Close()
	seedRedactFixtures(t, s, "abcdefgh")
	var wg sync.WaitGroup
	started, release := make(chan struct{}), make(chan struct{})
	wg.Add(1)
	go func() {
		defer wg.Done()
		_ = s.WithReadTx(ctx, func(q Querier) error {
			var n int
			_ = q.QueryRowContext(ctx, `SELECT count(*) FROM tasks`).Scan(&n)
			close(started)
			<-release
			return nil
		})
	}()
	<-started
	// A commit after the reader's snapshot puts a frame in the -wal that the reader blocks from folding.
	execT(t, s, `UPDATE tasks SET title = 'x' WHERE id = 'task-1'`)
	cp, err := s.CheckpointTruncate(ctx)
	close(release)
	wg.Wait()
	if err != nil {
		t.Fatalf("a busy checkpoint is an error: %v", err)
	}
	if !cp.Busy || cp.Complete {
		t.Errorf("checkpoint = %+v, want busy and not complete", cp)
	}
	cp, err = s.CheckpointTruncate(ctx)
	if err != nil || cp.Busy || !cp.Complete {
		t.Errorf("after the reader ended: %+v, err = %v", cp, err)
	}
}
