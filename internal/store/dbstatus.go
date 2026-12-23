package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"sort"
	"strings"
)

// OpenExistingLive is OpenExistingReadOnly for the database a running server keeps its data in, as
// cairnbook db status reads it. It opens a file: URI with mode=ro and without immutable.
//
// It differs from OpenExistingReadOnly on purpose. immutable=1 tells SQLite the file cannot change
// and makes it ignore the -wal and -shm beside it, so a commit that sits only in the -wal is not
// seen, and a file that is written while it is read can give a wrong or corrupt read. That is right
// for a backup copy and wrong for a live database in WAL mode, where most recent commits are in the
// -wal until a checkpoint. Without immutable, the connection takes the shared locks and reads the
// -wal through the -shm, as any reader does, and sees every commit that finished before its read
// began.
//
// mode=ro opens the database file read-only, so this connection cannot write a page, checkpoint,
// vacuum or change the journal mode. The connection sets no journal mode and no other PRAGMA that
// writes. The schema-version checks of OpenExisting apply: a file with no schema version, or one
// newer than this build, is refused.
//
// What it does leave beside the file is the caller's to know: see the tests of internal/server's
// DBStatus for what SQLite creates and removes in a mode=ro open of a WAL database.
//
// The path is escaped with uriPath, as in OpenExistingReadOnly.
//
// Read function: call it on the returned Store, outside a transaction.
func OpenExistingLive(path string) (*Store, error) {
	return openExisting(path, "file:"+uriPath(path)+"?mode=ro&"+readDSNOptions)
}

// TableStatus is one ordinary table as DBSnapshot reports it. Oldest is the earliest value of the
// table's time column, or "" when the table has no time column or no row holds a value in it.
type TableStatus struct {
	Name   string
	Rows   int64
	Oldest string
}

// DBSnapshot is what Store.Snapshot reads of the database: its schema version, its page
// counts and, for every ordinary table, the row count and the oldest row. LeftOut names the tables
// that are not in Tables: FTS5 virtual tables, their shadow tables, and sqlite_ tables.
type DBSnapshot struct {
	SchemaVersion int
	PageSize      int64
	PageCount     int64
	FreePages     int64
	Tables        []TableStatus
	LeftOut       []string
}

// ftsShadowSuffixes are the suffixes of the shadow tables an FTS5 table keeps: <name>_data,
// <name>_idx, <name>_content, <name>_docsize and <name>_config.
var ftsShadowSuffixes = []string{"_data", "_idx", "_content", "_docsize", "_config"}

// Snapshot reads the schema version, the page counts, and every ordinary table's row count and oldest
// row, all inside one read transaction, so the numbers describe one moment of the database.
//
// timeColumns names, for a table, the column whose earliest value is its oldest row. A table
// that is missing from the map, or maps to "", has no time column and reports no oldest row. A column
// that is named for a table but does not exist in it is an error, so a renamed column is found by
// the first run and not shown as "—".
//
// It runs only SELECTs and the read-only PRAGMAs page_size, page_count and freelist_count. It writes
// nothing and takes no write lock. Table and column names go into the SQL quoted, from
// sqlite_master and pragma_table_info, never from the caller's text.
//
// Read function: call it on s, outside a transaction.
func (s *Store) Snapshot(ctx context.Context, timeColumns map[string]string) (DBSnapshot, error) {
	var snap DBSnapshot
	err := s.WithReadTx(ctx, func(q Querier) error {
		if err := q.QueryRowContext(ctx,
			`SELECT COALESCE(MAX(version), 0) FROM schema_migrations`).Scan(&snap.SchemaVersion); err != nil {
			return fmt.Errorf("store: read schema version: %w", err)
		}
		for _, p := range []struct {
			pragma string
			dst    *int64
		}{
			{"page_size", &snap.PageSize},
			{"page_count", &snap.PageCount},
			{"freelist_count", &snap.FreePages},
		} {
			if err := q.QueryRowContext(ctx, "PRAGMA "+p.pragma).Scan(p.dst); err != nil {
				return fmt.Errorf("store: read %s: %w", p.pragma, err)
			}
		}
		names, virtual, err := tableNames(ctx, q)
		if err != nil {
			return err
		}
		for _, name := range names {
			if leftOut(name, virtual) {
				snap.LeftOut = append(snap.LeftOut, name)
				continue
			}
			ts, err := tableStatus(ctx, q, name, timeColumns[name])
			if err != nil {
				return err
			}
			snap.Tables = append(snap.Tables, ts)
		}
		return nil
	})
	return snap, err
}

// tableNames returns the name of every table in the schema, in name order, and the set of names that
// are virtual tables.
func tableNames(ctx context.Context, q Querier) ([]string, map[string]bool, error) {
	rows, err := q.QueryContext(ctx, `SELECT name, sql FROM sqlite_master WHERE type = 'table' ORDER BY name`)
	if err != nil {
		return nil, nil, fmt.Errorf("store: list tables: %w", err)
	}
	defer rows.Close()
	var names []string
	virtual := map[string]bool{}
	for rows.Next() {
		var name string
		var def sql.NullString
		if err := rows.Scan(&name, &def); err != nil {
			return nil, nil, fmt.Errorf("store: list tables: %w", err)
		}
		names = append(names, name)
		if strings.HasPrefix(strings.ToUpper(def.String), "CREATE VIRTUAL TABLE") {
			virtual[name] = true
		}
	}
	if err := rows.Err(); err != nil {
		return nil, nil, fmt.Errorf("store: list tables: %w", err)
	}
	sort.Strings(names)
	return names, virtual, nil
}

// leftOut reports whether name is not an ordinary table: a sqlite_ table, a virtual table, or a
// shadow table of one.
func leftOut(name string, virtual map[string]bool) bool {
	if strings.HasPrefix(name, "sqlite_") || virtual[name] {
		return true
	}
	for vt := range virtual {
		for _, suffix := range ftsShadowSuffixes {
			if name == vt+suffix {
				return true
			}
		}
	}
	return false
}

// quoteIdent quotes an SQL identifier, doubling any double quote in it.
func quoteIdent(name string) string {
	return `"` + strings.ReplaceAll(name, `"`, `""`) + `"`
}

// tableStatus counts the rows of table and, when timeColumn is not "", reads the earliest value in that
// column. It refuses a time column the table does not have, since a quoted name that matches no
// column would be read by SQLite as a string and give a wrong answer.
func tableStatus(ctx context.Context, q Querier, table, timeColumn string) (TableStatus, error) {
	ts := TableStatus{Name: table}
	if timeColumn == "" {
		err := q.QueryRowContext(ctx, "SELECT count(*) FROM "+quoteIdent(table)).Scan(&ts.Rows)
		if err != nil {
			return ts, fmt.Errorf("store: count %s: %w", table, err)
		}
		return ts, nil
	}
	var has int
	if err := q.QueryRowContext(ctx,
		`SELECT count(*) FROM pragma_table_info(?) WHERE name = ?`, table, timeColumn).Scan(&has); err != nil {
		return ts, fmt.Errorf("store: read the columns of %s: %w", table, err)
	}
	if has == 0 {
		return ts, errors.New("store: table " + table + " has no column " + timeColumn + ": the time column named for it is wrong")
	}
	var oldest sql.NullString
	col := quoteIdent(timeColumn)
	err := q.QueryRowContext(ctx, "SELECT count(*), min("+col+") FROM "+quoteIdent(table)).Scan(&ts.Rows, &oldest)
	if err != nil {
		return ts, fmt.Errorf("store: read %s: %w", table, err)
	}
	ts.Oldest = oldest.String
	return ts, nil
}
