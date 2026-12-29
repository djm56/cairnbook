//go:build pgspike

package store

import (
	"context"
	"errors"
	"fmt"
	"os"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
)

// pgURLEnv names the environment variable that holds a Postgres test database URL.
// The Postgres tests skip when it is unset. Each test works in its own schema and
// drops it afterwards.
const pgURLEnv = "CAIRNBOOK_TEST_PG_URL"

// newPGSpike returns a pgStore on a fresh schema with the spike tables and one
// project, "p1". It skips the test when pgURLEnv is not set.
func newPGSpike(t *testing.T) *pgStore {
	t.Helper()
	raw := os.Getenv(pgURLEnv)
	if raw == "" {
		t.Skipf("%s is not set; the Postgres spike tests need a test database", pgURLEnv)
	}
	ctx := context.Background()
	// Every message below is fixed text. A connection error is never printed, since
	// it can repeat the host and, in some forms, the password; see openPGPool.
	admin, err := openPGPool(raw, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { admin.Close() }) // registered first, so it runs last
	schema := fmt.Sprintf("spike_%d", time.Now().UnixNano())
	if _, err := admin.ExecContext(ctx, `CREATE SCHEMA `+schema); err != nil {
		t.Fatalf("create schema failed: %s", pgErrText(err))
	}
	// Registered straight after the schema exists, so it also runs when the open or
	// a later step below fails.
	t.Cleanup(func() {
		if _, err := admin.ExecContext(ctx, `DROP SCHEMA `+schema+` CASCADE`); err != nil {
			t.Errorf("drop of test schema %s failed (%s); drop it by hand", schema, pgErrText(err))
		}
	})
	s, err := openPGSpike(raw, schema)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.db.Close() }) // runs before the drop above
	// The URL could set the search path another way (options=-c search_path=...).
	// Refuse to create tables anywhere but the test schema.
	var got string
	if err := s.db.QueryRowContext(ctx, `SELECT current_schema()`).Scan(&got); err != nil {
		t.Fatalf("read current schema failed: %s", pgErrText(err))
	}
	if got != schema {
		t.Fatalf("test connection resolves to schema %q, not %q; no tables created (check the search_path in %s)", got, schema, pgURLEnv)
	}
	for _, stmt := range pgSpikeSchema {
		if _, err := s.db.ExecContext(ctx, stmt); err != nil {
			t.Fatalf("create spike schema failed: %s", pgErrText(err))
		}
	}
	ts := formatTime(time.Now())
	if _, err := s.db.ExecContext(ctx, `INSERT INTO projects (name, created_at, last_seen_at) VALUES ('p1', $1, $1), ('p2', $1, $1)`, ts); err != nil {
		t.Fatalf("seed projects failed: %s", pgErrText(err))
	}
	return s
}

// pgErrText returns fixed text for err: the SQLSTATE code when the server refused a
// statement, and "details withheld" for anything else, such as a connection error that
// could repeat the host or the password. The server's own message is never passed on,
// since it can name the user, the database or an object.
func pgErrText(err error) string {
	var pe *pgconn.PgError
	if errors.As(err, &pe) {
		return "the server refused the statement, SQLSTATE " + pe.Code
	}
	return "details withheld"
}

// TestPGErrTextIsFixedText needs no server. A server error that names a user and a database gives only its
// SQLSTATE code, and an error of any other kind gives the withheld text.
func TestPGErrTextIsFixedText(t *testing.T) {
	pe := &pgconn.PgError{Code: "28000", Message: `role "fakeuser" does not exist in database "fakedb"`}
	got := pgErrText(fmt.Errorf("wrapped: %w", pe))
	if !strings.Contains(got, "28000") {
		t.Errorf("the SQLSTATE code is missing: %q", got)
	}
	for _, leak := range []string{"fakeuser", "fakedb", "does not exist"} {
		if strings.Contains(got, leak) {
			t.Errorf("the text holds the server's message (%q found)", leak)
		}
	}
	if got := pgErrText(errors.New("dial tcp 127.0.0.1:1: password fake-password")); got != "details withheld" {
		t.Errorf("a non-server error: %q", got)
	}
}

// TestPGOpenWithholdsConnectionDetails needs no server. It opens a pool on a closed
// local port, with the settings as key=value pairs (the form url.Parse used to turn
// into a mangled host) and as a URL with a bad port, and checks that no error
// holds the fake password, host, user or database name.
func TestPGOpenWithholdsConnectionDetails(t *testing.T) {
	const secret = "fake-password-9f3a"
	cases := map[string]string{
		"key=value, closed port": "host=127.0.0.1 port=1 user=fakeuser password=" + secret + " dbname=fakedb connect_timeout=2 sslmode=disable",
		"url, closed port":       "postgres://fakeuser:" + secret + "@127.0.0.1:1/fakedb?sslmode=disable&connect_timeout=2",
		"url, bad port":          "postgres://fakeuser:" + secret + "@127.0.0.1:notaport/fakedb",
	}
	for name, raw := range cases {
		_, err := openPGSpike(raw, "spike_x")
		if err == nil {
			t.Errorf("%s: open succeeded", name)
			continue
		}
		for _, leak := range []string{secret, "127.0.0.1", "fakeuser", "fakedb"} {
			if strings.Contains(err.Error(), leak) {
				t.Errorf("%s: the error holds a connection detail (%d bytes of text, leak at offset %d)", name, len(err.Error()), strings.Index(err.Error(), leak))
			}
		}
	}
}

// insertPGTask inserts a task row with id, in project p1, on q.
func insertPGTask(ctx context.Context, q Querier, id string) error {
	_, err := q.ExecContext(ctx, `INSERT INTO tasks (id, project, title, goal, status) VALUES (?, 'p1', 't', 'g', 'open')`, id)
	return err
}

// insertPGLearning inserts a learning on q with RETURNING id in place of
// LastInsertId, and returns its id.
func insertPGLearning(ctx context.Context, q Querier, project, status, title, body string, at time.Time) (int64, error) {
	var id int64
	err := q.QueryRowContext(ctx, `INSERT INTO learnings
		(project, agent, kind, title, body, status, created_at)
		VALUES (?, 'a', 'finding', ?, ?, ?, ?) RETURNING id`,
		project, title, body, status, formatTime(at)).Scan(&id)
	return id, err
}

// TestRebind checks the placeholder rewrite. It needs no database, so it runs
// whenever the pgspike tag is set.
func TestRebind(t *testing.T) {
	cases := map[string]string{
		`SELECT 1`:                           `SELECT 1`,
		`WHERE a = ? AND b IN (?,?)`:         `WHERE a = $1 AND b IN ($2,$3)`,
		`WHERE a = '?' AND b = ?`:            `WHERE a = '?' AND b = $1`,
		`WHERE a = 'it''s ?' AND b = ?`:      `WHERE a = 'it''s ?' AND b = $1`,
		`snippet(x, -1, '[', ']', '…', 12)?`: `snippet(x, -1, '[', ']', '…', 12)$1`,
	}
	for in, want := range cases {
		if got := rebind(in); got != want {
			t.Errorf("rebind(%q) = %q, want %q", in, got, want)
		}
	}
}

// TestPGAllocateTaskIDConcurrent runs the shared AllocateTaskID, unchanged,
// through the rebinding Querier and the advisory lock. Many writers allocate and
// insert at once; every id must be distinct and no insert may fail.
func TestPGAllocateTaskIDConcurrent(t *testing.T) {
	s := newPGSpike(t)
	ctx := context.Background()
	day := time.Date(2026, 12, 28, 10, 0, 0, 0, time.UTC)
	const writers = 20
	ids := make([]string, writers)
	errs := make([]error, writers)
	var wg sync.WaitGroup
	for i := 0; i < writers; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			errs[i] = s.WithTx(ctx, func(q Querier) error {
				id, err := AllocateTaskID(ctx, q, day)
				if err != nil {
					return err
				}
				ids[i] = id
				return insertPGTask(ctx, q, id)
			})
		}(i)
	}
	wg.Wait()
	seen := map[string]bool{}
	for i := range ids {
		if errs[i] != nil {
			t.Fatalf("writer %d: %v", i, errs[i])
		}
		if seen[ids[i]] {
			t.Fatalf("id %s allocated twice", ids[i])
		}
		seen[ids[i]] = true
	}
	if !seen["task-20261228-01"] || !seen["task-20261228-20"] {
		t.Fatalf("ids are not 01..20: %v", ids)
	}
}

// TestPGAllocateTaskIDNeedsLock shows why WithTx takes the lock. Two plain
// Read Committed transactions both read the same maximum, and the second insert
// fails on the primary key. This is the PLAN's claim, run for real.
func TestPGAllocateTaskIDNeedsLock(t *testing.T) {
	s := newPGSpike(t)
	ctx := context.Background()
	day := time.Date(2026, 12, 28, 10, 0, 0, 0, time.UTC)
	tx1, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx1.Rollback()
	tx2, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx2.Rollback()
	id1, err := AllocateTaskID(ctx, pgQuerier{tx1}, day)
	if err != nil {
		t.Fatal(err)
	}
	id2, err := AllocateTaskID(ctx, pgQuerier{tx2}, day)
	if err != nil {
		t.Fatal(err)
	}
	if id1 != id2 {
		t.Fatalf("expected both to read the same maximum, got %s and %s", id1, id2)
	}
	if err := insertPGTask(ctx, pgQuerier{tx1}, id1); err != nil {
		t.Fatal(err)
	}
	if err := tx1.Commit(); err != nil {
		t.Fatal(err)
	}
	if err := insertPGTask(ctx, pgQuerier{tx2}, id2); err == nil {
		t.Fatal("second insert of the same id succeeded")
	}
}

// TestPGSearch checks SearchPG against the behaviours Search guarantees: all
// words versus any word, the kind filter, the retired-directive drop, the project
// scope with global (NULL project) rows, paging and the snippet markers.
func TestPGSearch(t *testing.T) {
	s := newPGSpike(t)
	ctx := context.Background()
	now := time.Now()
	if _, err := insertPGLearning(ctx, pgQuerier{s.db}, "p1", "proposed", "Placeholder rebinding", "rebind the question marks in the querier", now); err != nil {
		t.Fatal(err)
	}
	if _, err := insertPGLearning(ctx, pgQuerier{s.db}, "p2", "proposed", "Other project", "rebind lives elsewhere", now); err != nil {
		t.Fatal(err)
	}
	var retired, active int64
	if err := s.db.QueryRowContext(ctx, `INSERT INTO directives (status) VALUES ('retired') RETURNING id`).Scan(&retired); err != nil {
		t.Fatal(err)
	}
	if err := s.db.QueryRowContext(ctx, `INSERT INTO directives (status) VALUES ('active') RETURNING id`).Scan(&active); err != nil {
		t.Fatal(err)
	}
	for _, d := range []struct {
		id      int64
		project any
	}{{retired, nil}, {active, nil}} {
		if _, err := s.db.ExecContext(ctx, `INSERT INTO search_index (kind, ref, project, title, body)
			VALUES ('directive', $1, $2, 'Rule', 'always rebind placeholders')`, fmt.Sprint(d.id), d.project); err != nil {
			t.Fatal(err)
		}
	}
	q := pgQuerier{s.db}

	refs := func(f SearchFilter) []string {
		t.Helper()
		hits, _, err := SearchPG(ctx, q, f)
		if err != nil {
			t.Fatalf("search %+v: %v", f, err)
		}
		var out []string
		for _, h := range hits {
			out = append(out, h.Kind+":"+h.Ref)
		}
		sort.Strings(out)
		return out
	}
	// All words: only the p1 learning holds "rebind" and "querier"; the active
	// global directive does not hold "querier".
	if got := refs(SearchFilter{Query: "rebind querier", Project: "p1", Limit: 10}); len(got) != 1 || !strings.HasPrefix(got[0], "learning:") {
		t.Errorf("all-words hits = %v", got)
	}
	// Any word, project p1: the p1 learning and the active global directive; not
	// the p2 learning and not the retired directive.
	got := refs(SearchFilter{Query: "rebind querier", Any: true, Project: "p1", Limit: 10})
	want := []string{fmt.Sprintf("directive:%d", active), "learning:1"}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Errorf("any-word hits = %v, want %v", got, want)
	}
	// AllProjects adds the p2 learning.
	if got := refs(SearchFilter{Query: "rebind", Any: true, AllProjects: true, Limit: 10}); len(got) != 3 {
		t.Errorf("all-projects hits = %v", got)
	}
	// Kinds.
	if got := refs(SearchFilter{Query: "rebind", Kinds: []string{"directive"}, Project: "p1", Limit: 10}); len(got) != 1 {
		t.Errorf("kind filter hits = %v", got)
	}
	// Paging and the more flag.
	hits, more, err := SearchPG(ctx, q, SearchFilter{Query: "rebind", Project: "p1", Limit: 1})
	if err != nil || !more || len(hits) != 1 {
		t.Errorf("page 1: hits=%d more=%v err=%v", len(hits), more, err)
	}
	// Snippet markers, and an operator-looking word is only a word.
	hits, _, err = SearchPG(ctx, q, SearchFilter{Query: "querier", Project: "p1", Limit: 5})
	if err != nil || len(hits) != 1 || !strings.Contains(hits[0].Snippet, "[querier]") {
		t.Errorf("snippet = %+v err=%v", hits, err)
	}
	if _, _, err := SearchPG(ctx, q, SearchFilter{Query: `a & b | !c ) (`, Project: "p1", Limit: 5}); err != nil {
		t.Errorf("query syntax was read as syntax: %v", err)
	}
	// Empty query, and the refused inputs.
	if hits, _, err := SearchPG(ctx, q, SearchFilter{Query: "  ", Project: "p1", Limit: 5}); err != nil || hits != nil {
		t.Errorf("empty query: %v %v", hits, err)
	}
	if _, _, err := SearchPG(ctx, q, SearchFilter{Query: "x", Limit: 5}); err == nil {
		t.Error("empty project was accepted")
	}
}

// TestPGListLearnings runs the shared ListLearnings, unchanged, through the
// rebinding Querier on Postgres: filters, newest first, keyset and offset paging.
func TestPGListLearnings(t *testing.T) {
	s := newPGSpike(t)
	ctx := context.Background()
	base := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	for i := 0; i < 5; i++ {
		status := "proposed"
		if i%2 == 1 {
			status = "accepted"
		}
		if _, err := insertPGLearning(ctx, pgQuerier{s.db}, "p1", status, fmt.Sprintf("l%d", i), "body", base.Add(time.Duration(i)*time.Hour)); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := insertPGLearning(ctx, pgQuerier{s.db}, "p2", "proposed", "other", "body", base); err != nil {
		t.Fatal(err)
	}
	// A deferred learning, to cover the formatTime text comparison under COLLATE "C".
	future := formatTime(base.Add(48 * time.Hour))
	if _, err := s.db.ExecContext(ctx, `UPDATE learnings SET deferred_until = $1 WHERE title = 'l0'`, future); err != nil {
		t.Fatal(err)
	}
	q := pgQuerier{s.db}

	rows, more, err := ListLearnings(ctx, q, LearningFilter{Project: "p1", Limit: 3})
	if err != nil || !more || len(rows) != 3 || rows[0].Title != "l4" || rows[2].Title != "l2" {
		t.Fatalf("page 1: %v more=%v err=%v", titles(rows), more, err)
	}
	before := rows[2].ID
	rows, more, err = ListLearnings(ctx, q, LearningFilter{Project: "p1", Limit: 3, Before: &before})
	if err != nil || more || len(rows) != 2 || rows[0].Title != "l1" {
		t.Fatalf("keyset page 2: %v more=%v err=%v", titles(rows), more, err)
	}
	rows, _, err = ListLearnings(ctx, q, LearningFilter{Project: "p1", Limit: 2, Offset: 2})
	if err != nil || len(rows) != 2 || rows[0].Title != "l2" {
		t.Fatalf("offset page: %v err=%v", titles(rows), err)
	}
	rows, _, err = ListLearnings(ctx, q, LearningFilter{Project: "p1", Limit: 10, Statuses: []string{"accepted"}})
	if err != nil || len(rows) != 2 {
		t.Fatalf("status filter: %v err=%v", titles(rows), err)
	}
	deferred := true
	now := base.Add(time.Hour)
	rows, _, err = ListLearnings(ctx, q, LearningFilter{Project: "p1", Limit: 10, Deferred: &deferred, Now: now})
	if err != nil || len(rows) != 1 || rows[0].Title != "l0" || rows[0].DeferredUntil == nil {
		t.Fatalf("deferred filter: %v err=%v", titles(rows), err)
	}
	rows, _, err = ListLearnings(ctx, q, LearningFilter{AllProjects: true, Limit: 10})
	if err != nil || len(rows) != 6 {
		t.Fatalf("all projects: %v err=%v", titles(rows), err)
	}
}

// TestPGReadTx checks that WithReadTx refuses a write, as a read-only transaction.
func TestPGReadTx(t *testing.T) {
	s := newPGSpike(t)
	ctx := context.Background()
	err := s.WithReadTx(ctx, func(q Querier) error {
		_, err := q.ExecContext(ctx, `INSERT INTO directives (status) VALUES ('active')`)
		return err
	})
	if err == nil {
		t.Fatal("a write inside WithReadTx succeeded")
	}
}

// titles lists the titles of rows, for failure messages.
func titles(rows []LearningRow) []string {
	out := make([]string, len(rows))
	for i, r := range rows {
		out[i] = r.Title
	}
	return out
}
