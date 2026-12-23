package store

import (
	"context"
	"fmt"
	"strings"
)

// RedactMarker is the text that replaces redacted text (PLAN D53). Migration 0013 writes the same
// string into the learning_decisions trigger; TestRedactMarkerMatchesTheTrigger holds the two together.
const RedactMarker = "[redacted]"

// MaxRedactMatches is the most matches FindRedactMatches returns in one call, and the most targets
// ApplyRedact takes. A find that hits more says so (truncated) and the admin narrows the text.
const MaxRedactMatches = 500

// snippetContext is how many characters of a field FindRedactMatches shows on each side of the text.
const snippetContext = 30

// maxSnippetMatchRunes cuts a very long match in a snippet, so a find for a long text does not
// return the whole field.
const maxSnippetMatchRunes = 200

// redactTable is one table of the redact list (CONTRACT §9 item 106, and learning_decisions by
// PLAN §10 question 12): the table, how a row of it is named, and which of its columns hold text
// that an agent or an operator wrote.
//
// Ref is an SQL expression over the table's alias t that gives a row's reference as text: the id, or
// the parts of a composite key joined with "/" as search_index.ref does. It never holds text that
// an agent wrote, so the audit row may carry it. Project is an SQL expression for the row's project
// (the empty string for none), over t and the alias p of Join. Join is empty, or an inner join that
// brings in p.
//
// Columns are the columns a redact may change. Skipped names every other TEXT column of the table
// with the reason it is left out: TestRedactColumnsCoverEveryTextColumn fails when a migration adds
// a TEXT column that is in neither list, so a new column is a decision and not an accident.
//
// WholeValue is true when a redact replaces a field's whole value with the marker, not only the
// text inside it. It is true for learning_decisions alone: the trigger of migration 0013 allows one
// update, a note that becomes the marker, and a trigger cannot know which part of a note to keep.
type redactTable struct {
	Table      string
	Ref        string
	Project    string
	Join       string
	Columns    []string
	Skipped    map[string]string
	WholeValue bool
}

// Reasons shared by many skipped columns.
const (
	skipIdentifier = "an identifier or a fixed word, not free text; replacing it would break the row"
	skipTime       = "a stored time"
	skipJSONIDs    = "ids or codes in JSON, not free text"
)

// redactTables is the one list of what a redact reaches. Add a table or column here to make it
// reachable, and nowhere else: FindRedactMatches and ApplyRedact read only this list, and ApplyRedact
// refuses any table or column outside it.
var redactTables = []redactTable{
	{
		Table: "tasks", Ref: "t.id", Project: "t.project",
		Columns: []string{"title", "goal", "context", "constraints", "next_action", "blockers", "outcome_summary", "no_lessons_reason"},
		Skipped: map[string]string{
			"id": skipIdentifier, "project": skipIdentifier, "status": skipIdentifier, "priority": skipIdentifier,
			"owner": skipIdentifier + " (an agent name)", "opened_at": skipTime, "started_at": skipTime,
			"closed_at": skipTime, "updated_at": skipTime,
		},
	},
	{
		Table: "events", Ref: "CAST(t.id AS TEXT)", Project: "t.project",
		Columns: []string{"text", "data"},
		Skipped: map[string]string{
			"task_id": skipIdentifier, "project": skipIdentifier, "agent": skipIdentifier + " (an agent name)",
			"session_id": skipIdentifier, "kind": skipIdentifier, "occurred_at": skipTime,
		},
	},
	{
		Table: "learnings", Ref: "CAST(t.id AS TEXT)", Project: "t.project",
		Columns: []string{"title", "body", "rationale", "example", "decision_note"},
		Skipped: map[string]string{
			"project": skipIdentifier, "task_id": skipIdentifier, "agent": skipIdentifier + " (an agent name)",
			"kind": skipIdentifier, "target": skipIdentifier + " (the role a note is for)",
			"status": skipIdentifier, "decided_by": skipIdentifier, "decided_at": skipTime,
			"category": skipIdentifier + " (a lower case slug that core validates)", "deferred_until": skipTime,
			"created_at": skipTime,
		},
	},
	{
		Table: "notes", Ref: "CAST(t.id AS TEXT)", Project: "t.project",
		Columns: []string{"title", "body"},
		Skipped: map[string]string{
			"task_id": skipIdentifier, "project": skipIdentifier, "created_by": skipIdentifier, "updated_at": skipTime,
		},
	},
	{
		Table: "directives", Ref: "CAST(t.id AS TEXT)", Project: "COALESCE(t.project, '')",
		Columns: []string{"title", "applies_when", "rule", "rationale", "reviewer_check", "example"},
		Skipped: map[string]string{
			"code": skipIdentifier + " (the unique code)", "scope": skipIdentifier, "project": skipIdentifier,
			"agent": skipIdentifier, "status": skipIdentifier, "ratified_by": skipIdentifier,
			"ratified_at": skipTime, "retired_at": skipTime, "review_by": skipTime,
		},
	},
	{
		Table: "task_lessons", Ref: "t.task_id || '/' || t.ord", Project: "p.project",
		Join:    "JOIN tasks p ON p.id = t.task_id",
		Columns: []string{"text", "why", "correction"},
		Skipped: map[string]string{"task_id": skipIdentifier, "kind": skipIdentifier},
	},
	{
		Table: "task_mistakes", Ref: "t.task_id || '/' || t.ord", Project: "p.project",
		Join:    "JOIN tasks p ON p.id = t.task_id",
		Columns: []string{"mistake", "correction", "prevention"},
		Skipped: map[string]string{
			"task_id": skipIdentifier, "agent": skipIdentifier + " (an agent name)", "impact": skipIdentifier,
		},
	},
	{
		Table: "steps", Ref: "CAST(t.id AS TEXT)", Project: "p.project",
		Join:    "JOIN tasks p ON p.id = t.task_id",
		Columns: []string{"title", "summary"},
		Skipped: map[string]string{
			"task_id": skipIdentifier, "agent": skipIdentifier + " (an agent name)", "status": skipIdentifier,
			"started_at": skipTime, "ended_at": skipTime,
		},
	},
	{
		Table: "task_criteria", Ref: "t.task_id || '/' || t.ord", Project: "p.project",
		Join:    "JOIN tasks p ON p.id = t.task_id",
		Columns: []string{"criterion", "evidence"},
		Skipped: map[string]string{"task_id": skipIdentifier, "result": skipIdentifier},
	},
	{
		Table: "task_files", Ref: "t.task_id || '/' || t.role || '/' || t.ord", Project: "p.project",
		Join:    "JOIN tasks p ON p.id = t.task_id",
		Columns: []string{"path", "note"},
		Skipped: map[string]string{"task_id": skipIdentifier, "role": skipIdentifier},
	},
	{
		Table: "learning_recommendations", Ref: "CAST(t.id AS TEXT)", Project: "p.project",
		Join:    "JOIN learnings p ON p.id = t.learning_id",
		Columns: []string{"reason"},
		Skipped: map[string]string{
			"agent": skipIdentifier + " (an agent name)", "verdict": skipIdentifier, "cites": skipJSONIDs,
			"created_at": skipTime,
		},
	},
	{
		Table: "directive_proposals", Ref: "CAST(t.id AS TEXT)", Project: "t.project",
		Columns: []string{"title", "applies_when", "rule", "rationale", "reviewer_check", "example", "decision_note"},
		Skipped: map[string]string{
			"project": skipIdentifier, "agent": skipIdentifier + " (an agent name)", "scope": skipIdentifier,
			"role": skipIdentifier + " (an agent role)", "evidence_learnings": skipJSONIDs, "evidence_tasks": skipJSONIDs,
			"status": skipIdentifier, "decided_by": skipIdentifier, "decided_at": skipTime, "created_at": skipTime,
		},
	},
	{
		// The one table with a trigger that refuses every other change (migration 0013): the note may
		// become the marker and nothing else may change, so the whole note is replaced.
		Table: "learning_decisions", Ref: "CAST(t.id AS TEXT)", Project: "p.project",
		Join:       "JOIN learnings p ON p.id = t.learning_id",
		WholeValue: true,
		Columns:    []string{"note"},
		Skipped: map[string]string{
			"status": skipIdentifier, "deferred_until": skipTime, "decided_by": skipIdentifier, "decided_at": skipTime,
		},
	},
}

// redactUncoveredTables names every ordinary table that a redact does not reach, with the reason.
// TestRedactColumnsCoverEveryTextColumn fails when a table is in neither this map nor redactTables.
// reviews is here because CONTRACT §9 item 106 does not list it, although its summary is text an
// agent wrote: that is an open question for the operator, not a decision made here.
var redactUncoveredTables = map[string]string{
	"projects":                 "not in CONTRACT item 106; display_name and settings are operator choices",
	"sessions":                 "client and agent are identifiers",
	"reviews":                  "not in CONTRACT item 106; summary is agent-written text, so this is open for the operator",
	"api_keys":                 "a key's name, hash and scopes; no free text of an agent",
	"ui_sessions":              "token hashes and times",
	"directive_reaffirmations": "agent names and times",
	"model_prices":             "model names and prices",
	"task_price_locks":         "prices",
	"token_usage":              "model names and counts",
	"users":                    "account data, not agent text",
	"account_events":           "the audit trail: append-only, and it never holds the redacted text (item 105)",
	"schema_migrations":        "the schema version",
}

// RedactField names one text field of one row: a table of redactTables, the row's reference as
// that table's Ref gives it, and one of the table's columns.
type RedactField struct {
	Table  string
	Row    string
	Column string
}

// RedactMatch is one field that holds the text asked for. Project is the project of the row ("" for
// a global directive). Snippet is the text with up to 30 characters of its field on each side, newlines
// shown as spaces; it holds the matched text, so the caller must never log or store it.
type RedactMatch struct {
	RedactField
	Project string
	Snippet string
}

// lookupRedactTable returns the redact entry of table, and whether there is one.
func lookupRedactTable(table string) (redactTable, bool) {
	for _, t := range redactTables {
		if t.Table == table {
			return t, true
		}
	}
	return redactTable{}, false
}

// hasColumn reports whether column is one the table's redact entry may change.
func (t redactTable) hasColumn(column string) bool {
	for _, c := range t.Columns {
		if c == column {
			return true
		}
	}
	return false
}

// CheckRedactField returns an error unless f names a table and column of the redact list. It does not
// look at the row. The error never names the field, so it is safe to show.
func CheckRedactField(f RedactField) error {
	t, ok := lookupRedactTable(f.Table)
	if !ok || !t.hasColumn(f.Column) || f.Row == "" {
		return fmt.Errorf("store: not a field that a redact reaches")
	}
	return nil
}

// FindRedactMatches returns the fields of the redact list that hold text, compared as a literal,
// case-sensitive substring (instr, never LIKE, so % and _ are plain characters). It returns at most
// MaxRedactMatches, in table-list order, then column order, then row order, and truncated is true when
// there were more. text must not be empty; the caller decides the least length.
//
// The text is passed to SQLite as a bound parameter and appears in no error. The matches hold it
// (their snippets), so the result is for the admin who asked and for no log.
//
// Read function: call it on s, or on q in a read transaction.
func FindRedactMatches(ctx context.Context, q Querier, text string) (matches []RedactMatch, truncated bool, err error) {
	if text == "" {
		return nil, false, fmt.Errorf("store: find redact matches: the text is empty")
	}
	for _, t := range redactTables {
		for _, col := range t.Columns {
			// One more than the room left, so a full result tells a cut from an exact fit.
			room := MaxRedactMatches - len(matches)
			rows, qerr := q.QueryContext(ctx, fmt.Sprintf(
				`SELECT %s, %s, t.%s FROM %s t %s WHERE instr(t.%s, ?) > 0 ORDER BY t.rowid LIMIT ?`,
				t.Ref, t.Project, col, t.Table, t.Join, col), text, room+1)
			if qerr != nil {
				return nil, false, fmt.Errorf("store: find redact matches in %s: %w", t.Table, qerr)
			}
			for rows.Next() {
				var ref, project, value string
				if err := rows.Scan(&ref, &project, &value); err != nil {
					rows.Close()
					return nil, false, fmt.Errorf("store: find redact matches in %s: %w", t.Table, err)
				}
				if len(matches) >= MaxRedactMatches {
					truncated = true
					break
				}
				matches = append(matches, RedactMatch{
					RedactField: RedactField{Table: t.Table, Row: ref, Column: col},
					Project:     project, Snippet: snippet(value, text),
				})
			}
			err := rows.Err()
			rows.Close()
			if err != nil {
				return nil, false, fmt.Errorf("store: find redact matches in %s: %w", t.Table, err)
			}
			if truncated {
				return matches, true, nil
			}
		}
	}
	return matches, false, nil
}

// snippet cuts value to the first place it holds text, with snippetContext characters on each side.
// A cut end is marked with an ellipsis. Newlines and tabs become spaces so the snippet is one line.
func snippet(value, text string) string {
	i := strings.Index(value, text)
	if i < 0 {
		i = 0
	}
	before := []rune(value[:i])
	match := []rune(text)
	after := []rune(value[min(i+len(text), len(value)):])
	var b strings.Builder
	if len(before) > snippetContext {
		b.WriteString("…")
		before = before[len(before)-snippetContext:]
	}
	b.WriteString(string(before))
	if len(match) > maxSnippetMatchRunes {
		b.WriteString(string(match[:maxSnippetMatchRunes]))
		b.WriteString("…")
	} else {
		b.WriteString(string(match))
	}
	if len(after) > snippetContext {
		b.WriteString(string(after[:snippetContext]))
		b.WriteString("…")
	} else {
		b.WriteString(string(after))
	}
	return strings.NewReplacer("\r\n", " ", "\n", " ", "\r", " ", "\t", " ").Replace(b.String())
}

// ApplyRedact replaces every occurrence of text with RedactMarker in each of the fields, in the
// transaction of q, and returns the fields it changed. In a learning_decisions note the whole note
// becomes the marker (see redactTable.WholeValue). A field that no longer holds text (changed
// since the find, or named twice) is left alone and counted in skipped. The row and its id are kept;
// no other column is written. The search index follows through the update triggers of migration
// 0001, and a learning_decisions note through the trigger of migration 0013.
//
// A field outside the redact list is an error before anything is written. After the replacement a field
// must no longer hold text: a text that the marker can recreate (such as the marker itself) is an error
// and rolls the whole call back. No error holds the text.
//
// Write function: call it through WithTx, in the transaction that also writes the audit rows.
func ApplyRedact(ctx context.Context, q Querier, text string, fields []RedactField) (changed []RedactField, skipped int, err error) {
	if text == "" {
		return nil, 0, fmt.Errorf("store: apply redact: the text is empty")
	}
	if len(fields) > MaxRedactMatches {
		return nil, 0, fmt.Errorf("store: apply redact: more than %d fields", MaxRedactMatches)
	}
	for _, f := range fields {
		if err := CheckRedactField(f); err != nil {
			return nil, 0, err
		}
	}
	seen := map[RedactField]bool{}
	for _, f := range fields {
		if seen[f] {
			skipped++
			continue
		}
		seen[f] = true
		t, _ := lookupRedactTable(f.Table)
		// The new value: the field with the text replaced, or, for a table the trigger of
		// migration 0013 guards, the marker alone.
		value := "replace(t." + f.Column + ", ?, ?)"
		args := []any{text, RedactMarker}
		if t.WholeValue {
			value, args = "?", []any{RedactMarker}
		}
		res, err := q.ExecContext(ctx, fmt.Sprintf(
			`UPDATE %s AS t SET %s = %s WHERE %s = ? AND instr(t.%s, ?) > 0`,
			t.Table, f.Column, value, t.Ref, f.Column), append(args, f.Row, text)...)
		if err != nil {
			return nil, 0, fmt.Errorf("store: apply redact in %s: %w", t.Table, err)
		}
		n, err := res.RowsAffected()
		if err != nil {
			return nil, 0, fmt.Errorf("store: apply redact in %s: %w", t.Table, err)
		}
		if n == 0 {
			skipped++
			continue
		}
		var left int
		if err := q.QueryRowContext(ctx, fmt.Sprintf(
			`SELECT count(*) FROM %s t WHERE %s = ? AND instr(t.%s, ?) > 0`, t.Table, t.Ref, f.Column),
			f.Row, text).Scan(&left); err != nil {
			return nil, 0, fmt.Errorf("store: apply redact in %s: %w", t.Table, err)
		}
		if left != 0 {
			return nil, 0, ErrRedactLeftText
		}
		changed = append(changed, f)
	}
	return changed, skipped, nil
}

// ErrRedactLeftText is returned by ApplyRedact when a field still holds the text after the
// replacement, which happens only for a text that the marker itself can make again. The call has
// changed nothing once the caller rolls back.
var ErrRedactLeftText = fmt.Errorf("store: the redact left the text in a field")

// CheckpointResult is what PRAGMA wal_checkpoint(TRUNCATE) reported: Busy is true when another
// connection kept it from finishing, and Complete is true when every frame of the -wal was written
// to the database file and the -wal was emptied. A database that is not in WAL mode is Complete.
type CheckpointResult struct {
	Busy     bool
	Complete bool
}

// CheckpointTruncate runs PRAGMA wal_checkpoint(TRUNCATE) on the pool, outside any transaction:
// it writes the -wal into the database file and empties it, so frames that held old text are gone.
// A busy result is not an error. It writes the file, so it is not a read function.
func (s *Store) CheckpointTruncate(ctx context.Context) (CheckpointResult, error) {
	var busy, logged, done int
	if err := s.db.QueryRowContext(ctx, "PRAGMA wal_checkpoint(TRUNCATE)").Scan(&busy, &logged, &done); err != nil {
		return CheckpointResult{}, fmt.Errorf("store: checkpoint: %w", err)
	}
	// A database that is not in WAL mode reports -1 for both counts: there is nothing to fold.
	return CheckpointResult{Busy: busy != 0, Complete: busy == 0 && logged == done}, nil
}

// RedactCovered is one table of the redact list with the columns a redact may change.
type RedactCovered struct {
	Table   string
	Columns []string
}

// RedactCoveredColumns returns the redact list, in list order: the tables and columns that
// FindRedactMatches searches and ApplyRedact may change. The slices are copies.
func RedactCoveredColumns() []RedactCovered {
	out := make([]RedactCovered, 0, len(redactTables))
	for _, t := range redactTables {
		out = append(out, RedactCovered{Table: t.Table, Columns: append([]string(nil), t.Columns...)})
	}
	return out
}
