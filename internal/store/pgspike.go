//go:build pgspike

// This file is the M9 item 1 spike (docs/PLAN.md, M9 section). It is a throw-away
// prototype of the Postgres side of three store functions, AllocateTaskID, Search
// and ListLearnings, kept out of the default build by the pgspike tag. Nothing here
// is reached from the shipped binary, and nothing in the SQLite path calls it.
//
// It exists to measure what a dialect layer (Option 1) costs in real code. The
// shared functions are called unchanged through pgQuerier where they can be; only
// Search has a Postgres version of its own.
package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	// Pure-Go Postgres driver, used through database/sql only. No ORM.
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"
)

// pgWriteLockKey is the key of the one transaction-level advisory lock that
// pgStore.WithTx takes. It stands in for SQLite's BEGIN IMMEDIATE: every write
// transaction serialises on it (PLAN M9 item 3).
const pgWriteLockKey = 0x43424b57 // "CBKW"

// rebind turns the "?" placeholders of a SQLite-style query into Postgres "$1",
// "$2", ... in order. A "?" inside a single-quoted literal is left alone. It does
// not read double-quoted identifiers or comments: no store query holds a "?" in
// either. The jsonb "?" operator is not used by the store and would be rebound
// wrongly, so a Postgres-only query must not use it.
func rebind(query string) string {
	var b strings.Builder
	b.Grow(len(query) + 8)
	n := 0
	inLiteral := false
	for i := 0; i < len(query); i++ {
		c := query[i]
		switch {
		case c == '\'':
			// A doubled quote inside a literal toggles twice, so it stays inside.
			inLiteral = !inLiteral
			b.WriteByte(c)
		case c == '?' && !inLiteral:
			n++
			b.WriteByte('$')
			b.WriteString(strconv.Itoa(n))
		default:
			b.WriteByte(c)
		}
	}
	return b.String()
}

// pgQuerier wraps a Querier over a Postgres connection or transaction and rebinds
// every query it runs. Passing it to the shared store functions is how Option 1
// keeps their SQL single-source.
type pgQuerier struct {
	q Querier
}

var _ Querier = pgQuerier{}

// ExecContext rebinds query and runs it on the wrapped Querier.
func (p pgQuerier) ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error) {
	return p.q.ExecContext(ctx, rebind(query), args...)
}

// QueryContext rebinds query and runs it on the wrapped Querier.
func (p pgQuerier) QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error) {
	return p.q.QueryContext(ctx, rebind(query), args...)
}

// QueryRowContext rebinds query and runs it on the wrapped Querier.
func (p pgQuerier) QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row {
	return p.q.QueryRowContext(ctx, rebind(query), args...)
}

// pgStore is the spike's Postgres counterpart of Store: a pool, plus the two
// transaction helpers with the locking Postgres needs.
type pgStore struct {
	db *sql.DB
}

// pgPingTimeout bounds the connection check that openPGPool makes.
const pgPingTimeout = 10 * time.Second

// openPGPool opens a pool on the Postgres database at rawURL and checks it can
// connect. rawURL may be a postgres:// URL or key=value pairs; pgx.ParseConfig reads
// both, so nothing here splits or rebuilds the string. Each entry of params is set as
// a runtime parameter (for example search_path) on every connection of the pool.
//
// Nothing in an error returned from here comes from the URL or from the driver's
// connection error: pgx's ConnectError can repeat the host and the redaction of a
// password in it is only best effort. So every failure is a fixed message, and the
// caller may print it as it is.
func openPGPool(rawURL string, params map[string]string) (*sql.DB, error) {
	cfg, err := pgx.ParseConfig(rawURL)
	if err != nil {
		return nil, errors.New("store: pg spike: bad database url (details withheld)")
	}
	if cfg.RuntimeParams == nil {
		cfg.RuntimeParams = map[string]string{}
	}
	for k, v := range params {
		cfg.RuntimeParams[k] = v
	}
	db := stdlib.OpenDB(*cfg)
	ctx, cancel := context.WithTimeout(context.Background(), pgPingTimeout)
	defer cancel()
	if err := db.PingContext(ctx); err != nil {
		db.Close()
		return nil, errors.New("store: pg spike: cannot connect to the database (details withheld)")
	}
	return db, nil
}

// openPGSpike opens a pool on the Postgres database at rawURL, with search_path set
// to schema so a test works in its own schema and leaves the database clean. It
// returns only the fixed messages of openPGPool: the URL, host, user, database and
// password are never put in an error.
func openPGSpike(rawURL, schema string) (*pgStore, error) {
	db, err := openPGPool(rawURL, map[string]string{"search_path": schema})
	if err != nil {
		return nil, err
	}
	return &pgStore{db: db}, nil
}

// WithTx runs fn in one write transaction that holds the global advisory write
// lock, so writers serialise as they do under SQLite's _txlock=immediate. The lock
// is released at commit or rollback. fn gets a rebinding Querier.
func (s *pgStore) WithTx(ctx context.Context, fn func(q Querier) error) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("store: begin transaction: %w", err)
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock($1)`, int64(pgWriteLockKey)); err != nil {
		return fmt.Errorf("store: take write lock: %w", err)
	}
	if err := fn(pgQuerier{tx}); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("store: commit transaction: %w", err)
	}
	return nil
}

// WithReadTx runs fn in one Repeatable Read, read-only transaction, the Postgres
// match for a SQLite WAL snapshot. It takes no lock.
func (s *pgStore) WithReadTx(ctx context.Context, fn func(q Querier) error) error {
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return fmt.Errorf("store: begin read transaction: %w", err)
	}
	defer tx.Rollback()
	return fn(pgQuerier{tx})
}

// pgTsQuery builds the tsquery expression for plain-text words: one
// plainto_tsquery per word, joined with && (all words) or || (any word). Each word
// is a bound parameter, so no word can be read as query syntax, as ftsQuery
// guarantees for FTS5. It returns the SQL and the words as arguments, or "" for a
// text with no words.
func pgTsQuery(text string, anyWord bool) (string, []any) {
	words := strings.Fields(text)
	if len(words) == 0 {
		return "", nil
	}
	op := " && "
	if anyWord {
		op = " || "
	}
	parts := make([]string, len(words))
	args := make([]any, len(words))
	for i, w := range words {
		parts[i] = `plainto_tsquery('simple', ?)`
		args[i] = w
	}
	return "(" + strings.Join(parts, op) + ")", args
}

// SearchPG is Search for Postgres. It matches the same rows as Search: every word
// (or any word), the optional kinds, the retired-directive drop and the project
// scope with its NULL-project rule. It ranks with ts_rank, so the order within the
// page can differ from FTS5's bm25; conformance checks which rows match, not their
// order (PLAN M9 item 4). ts_headline runs only on the page returned.
//
// Known conformance risk, not remedied here: the "simple" text search parser keeps a
// host, file name, email or URL (store.go) as one token where FTS5's unicode61
// splits it, and a word made only of punctuation gives an empty plainto_tsquery.
// See docs/PLAN.md, M9, "Spike result".
//
// Read function: call it with a pgQuerier, outside a transaction or in a read one.
func SearchPG(ctx context.Context, q Querier, f SearchFilter) ([]SearchRow, bool, error) {
	// The three checks below are copied from Search. In a real Option 1 they move
	// into one shared function that both versions call.
	if f.Limit < 1 {
		return nil, false, fmt.Errorf("store: search: limit %d is below 1", f.Limit)
	}
	if f.Offset < 0 {
		return nil, false, fmt.Errorf("store: search: offset %d is negative", f.Offset)
	}
	if !f.AllProjects && f.Project == "" {
		return nil, false, fmt.Errorf("store: search: project is empty; name a project or set AllProjects")
	}
	tsq, args := pgTsQuery(f.Query, f.Any)
	if tsq == "" {
		return nil, false, nil
	}
	where := `s.tsv @@ q.tsq`
	if len(f.Kinds) > 0 {
		where += ` AND s.kind IN (` + placeholders(len(f.Kinds)) + `)`
		for _, k := range f.Kinds {
			args = append(args, k)
		}
	}
	where += ` AND NOT (s.kind = 'directive' AND s.ref IN (SELECT CAST(id AS TEXT) FROM directives WHERE status = 'retired'))`
	if !f.AllProjects {
		where += ` AND (s.project = ? OR s.project IS NULL)`
		args = append(args, f.Project)
	}
	args = append(args, f.Limit+1, f.Offset)
	query := `WITH q AS (SELECT ` + tsq + ` AS tsq),
		hits AS (
			SELECT s.id, s.kind, s.ref, s.project, s.task_id, s.title, s.body, ts_rank(s.tsv, q.tsq) AS rnk
			FROM search_index s, q WHERE ` + where + `
			ORDER BY rnk DESC, s.id LIMIT ? OFFSET ?)
		SELECT h.kind, h.ref, h.project, h.task_id, h.title,
			ts_headline('simple', coalesce(h.title, '') || ' ' || h.body, q.tsq,
				'StartSel=[, StopSel=], MaxWords=12, MinWords=4, ShortWord=0')
		FROM hits h, q ORDER BY h.rnk DESC, h.id`

	rows, err := q.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, false, fmt.Errorf("store: search: %w", err)
	}
	defer rows.Close()
	var out []SearchRow
	for rows.Next() {
		var h SearchRow
		var project, taskID, title, snippet sql.NullString
		if err := rows.Scan(&h.Kind, &h.Ref, &project, &taskID, &title, &snippet); err != nil {
			return nil, false, fmt.Errorf("store: search: %w", err)
		}
		h.Project = nullString(project)
		h.TaskID = nullString(taskID)
		h.Title = nullString(title)
		h.Snippet = nullString(snippet)
		out = append(out, h)
	}
	if err := rows.Err(); err != nil {
		return nil, false, fmt.Errorf("store: search: %w", err)
	}
	more := len(out) > f.Limit
	if more {
		out = out[:f.Limit]
	}
	return out, more, nil
}

// pgSpikeSchema is the minimum Postgres schema the three functions need: the
// tables they read, with ISO timestamps kept as TEXT under COLLATE "C" so that
// the text comparisons behave as under SQLite, and a tsvector search_index kept in
// step with learnings by one PL/pgSQL trigger. A real baseline would carry all 36
// triggers; this one shows the shape of each.
//
// It is a list of statements, run one by one: the driver's extended protocol takes
// one statement per call.
var pgSpikeSchema = []string{`
CREATE TABLE projects (
    name TEXT PRIMARY KEY COLLATE "C",
    created_at TEXT NOT NULL COLLATE "C",
    last_seen_at TEXT NOT NULL COLLATE "C"
)`, `
CREATE TABLE tasks (
    id TEXT PRIMARY KEY COLLATE "C",
    project TEXT NOT NULL REFERENCES projects(name),
    title TEXT NOT NULL,
    goal TEXT NOT NULL,
    status TEXT NOT NULL
)`, `
CREATE TABLE learnings (
    id BIGSERIAL PRIMARY KEY,
    project TEXT NOT NULL REFERENCES projects(name),
    task_id TEXT REFERENCES tasks(id),
    agent TEXT NOT NULL,
    kind TEXT NOT NULL,
    title TEXT NOT NULL,
    body TEXT NOT NULL,
    target TEXT,
    rationale TEXT,
    example TEXT,
    status TEXT NOT NULL,
    superseded_by BIGINT REFERENCES learnings(id),
    decided_by TEXT,
    decided_at TEXT COLLATE "C",
    decision_note TEXT,
    created_at TEXT NOT NULL COLLATE "C",
    category TEXT,
    deferred_until TEXT COLLATE "C"
)`, `
CREATE TABLE directives (
    id BIGSERIAL PRIMARY KEY,
    status TEXT NOT NULL
)`, `
CREATE TABLE search_index (
    id BIGSERIAL PRIMARY KEY,
    kind TEXT NOT NULL,
    ref TEXT NOT NULL,
    project TEXT,
    task_id TEXT,
    title TEXT,
    body TEXT NOT NULL,
    tsv tsvector GENERATED ALWAYS AS
        (to_tsvector('simple', coalesce(title, '') || ' ' || body)) STORED
)`, `
CREATE INDEX search_index_tsv ON search_index USING GIN (tsv)`, `
CREATE FUNCTION search_learnings_ai() RETURNS trigger AS $f$
BEGIN
    INSERT INTO search_index (kind, ref, project, task_id, title, body)
    VALUES ('learning', NEW.id::text, NEW.project, NEW.task_id, NEW.title,
            NEW.body || ' ' || coalesce(NEW.rationale, ''));
    RETURN NEW;
END;
$f$ LANGUAGE plpgsql`, `
CREATE TRIGGER search_learnings_ai AFTER INSERT ON learnings
    FOR EACH ROW EXECUTE FUNCTION search_learnings_ai()`,
}
