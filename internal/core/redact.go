package core

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/djm56/cairnbook/internal/store"
)

// The redact calls (PLAN D53; CONTRACT §9 items 104 to 106): an admin finds the places that hold a
// text that should not have been written, and replaces it with a marker. Both calls are admin
// calls in the sense of item 81: a key of any scope is session_required and another role is
// admin_only, both before any other check. Like the other account calls they join core.Service with
// the UI that uses them.
//
// The text the admin types is a secret by assumption. It arrives in a request body, is passed to
// SQLite as a bound parameter, and is never logged, stored or put in an error or an audit row.

// RedactMinRunes is the least length of a text to find or redact, in characters. A shorter text
// matches too much to be a choice the admin means.
const RedactMinRunes = 4

// The values of RedactApplyResult.Checkpoint.
const (
	// CheckpointComplete: the -wal was written into the database file and emptied.
	CheckpointComplete = "complete"
	// CheckpointBusy: another connection held the -wal, so the old frames may still be in it until
	// the next checkpoint. The redact itself is done.
	CheckpointBusy = "busy"
	// CheckpointFailed: the checkpoint returned an error. It is best effort, so the redact stands.
	CheckpointFailed = "failed"
)

// RedactFindRequest asks where Text is. Text is matched as a literal, case-sensitive substring.
type RedactFindRequest struct {
	Text string
}

// RedactMatch is one field that holds the text: the table, the row's reference (the id, or the
// parts of a composite key joined with "/"), the column and the row's project ("" for a global
// directive). Snippet is the text with a little of its field around it. It holds the matched text,
// so a caller shows it to the admin who asked and keeps it out of logs.
type RedactMatch struct {
	Table   string
	Row     string
	Column  string
	Project string
	Snippet string
}

// RedactFindResult is the matches of a find. Truncated is true when there were more than
// MaxRedactMatches and only the first are listed: the admin narrows the text.
type RedactFindResult struct {
	Matches   []RedactMatch
	Truncated bool
}

// MaxRedactMatches is the most matches a find returns and the most fields an apply takes.
const MaxRedactMatches = store.MaxRedactMatches

// MaxRedactRows is the most rows of the searched tables one apply may change (store.MaxRedactRows).
const MaxRedactRows = store.MaxRedactRows

// RedactTarget names one field to redact, as a RedactMatch does.
type RedactTarget struct {
	Table  string
	Row    string
	Column string
}

// RedactApplyRequest asks to replace Text in each of Targets with the marker. RemoteAddr is the
// client address for the audit rows.
type RedactApplyRequest struct {
	Text       string
	Targets    []RedactTarget
	RemoteAddr string
}

// RedactApplyResult says what an apply did. Changed counts the fields it changed and Skipped those
// it left alone because they no longer held the text (changed since the find, or named twice).
// Checkpoint is one of the Checkpoint values, or "" when nothing changed so no checkpoint ran.
//
// Deferred counts the chosen fields that the call did not reach because it ran out of its time budget
// (large files): they are untouched and the admin applies again for them.
type RedactApplyResult struct {
	Changed    int
	Skipped    int
	Deferred   int
	Checkpoint string
}

// checkRedactText returns invalid unless text is at least RedactMinRunes characters and is not
// only white space. The message never holds the text.
func checkRedactText(text string) error {
	if utf8.RuneCountInString(text) < RedactMinRunes || strings.TrimSpace(text) == "" {
		return Invalid("the text to redact must be at least %d characters and not only spaces", RedactMinRunes)
	}
	return nil
}

// RedactFind lists every covered field that holds the text (admin call, rule 13). The search is a
// literal, case-sensitive substring over the columns of the redact list (store.FindRedactMatches),
// in one read transaction. It writes nothing and keeps nothing of the text. Errors: session_required,
// admin_only, invalid for a text under 4 characters or only spaces.
func (l *Local) RedactFind(ctx context.Context, req RedactFindRequest) (*RedactFindResult, error) {
	c, err := adminFor(ctx)
	if err != nil {
		return nil, err
	}
	if err := checkRedactText(req.Text); err != nil {
		return nil, err
	}
	out := &RedactFindResult{}
	err = l.st.WithReadTx(ctx, func(q store.Querier) error {
		if _, err := requireActor(ctx, q, c, true); err != nil {
			return err
		}
		matches, truncated, err := store.FindRedactMatches(ctx, q, req.Text)
		if err != nil {
			return err
		}
		out.Truncated = truncated
		out.Matches = make([]RedactMatch, 0, len(matches))
		for _, m := range matches {
			out.Matches = append(out.Matches, RedactMatch{
				Table: m.Table, Row: m.Row, Column: m.Column, Project: m.Project, Snippet: m.Snippet,
			})
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// RedactApply replaces the text with the marker "[redacted]" in each chosen field (admin call, rule
// 13), keeping every row and its id. In one transaction: the admin is read again; the targets are
// checked against the redact list (invalid for a table or column outside it, before anything is
// written); the text is replaced in each field (store.ApplyRedact), which brings the search index
// along through its triggers; and one text.redact event is written for each field changed, naming
// the table, the row and the column, with the admin as the actor, and never the text (CONTRACT §9
// item 105). A learning_decisions note becomes the marker whole.
//
// The fields of one call may lie in at most store.MaxRedactRows rows (invalid beyond that, nothing
// written): each row re-indexes through a trigger that scans the search index, and the write lock is held
// meanwhile. The fields of one row are changed by one UPDATE.
//
// After the commit, as best effort, it runs PRAGMA wal_checkpoint(TRUNCATE) so the -wal no longer
// holds the old text, and reports the outcome in Checkpoint. A busy checkpoint is not an error. Errors:
// session_required, admin_only, invalid for a short text, no targets, too many, or a target outside the
// list, refused for a text that the marker can recreate.
func (l *Local) RedactApply(ctx context.Context, req RedactApplyRequest) (*RedactApplyResult, error) {
	c, err := adminFor(ctx)
	if err != nil {
		return nil, err
	}
	if err := checkRedactText(req.Text); err != nil {
		return nil, err
	}
	if len(req.Targets) == 0 {
		return nil, Invalid("choose at least one field to redact")
	}
	if len(req.Targets) > MaxRedactMatches {
		return nil, Invalid("choose at most %d fields at a time", MaxRedactMatches)
	}
	fields := make([]store.RedactField, 0, len(req.Targets))
	for _, t := range req.Targets {
		f := store.RedactField{Table: t.Table, Row: t.Row, Column: t.Column}
		if store.CheckRedactField(f) != nil {
			return nil, Invalid("a chosen field is not one that can be redacted")
		}
		fields = append(fields, f)
	}
	out := &RedactApplyResult{}
	err = l.st.WithTx(ctx, func(q store.Querier) error {
		now := l.now()
		if _, err := requireActor(ctx, q, c, true); err != nil {
			return err
		}
		changed, skipped, deferred, err := store.ApplyRedactTimed(ctx, q, req.Text, fields, redactBudget)
		if err != nil {
			return redactRefusal(err)
		}
		out.Deferred = deferred
		a := actorOf(c, req.RemoteAddr)
		for _, f := range changed {
			// The detail names where, never what: no part of the text is in it (item 105).
			if err := a.emit(ctx, q, now, "text.redact", 0, 0, map[string]any{
				"table": f.Table, "row": f.Row, "column": f.Column,
			}); err != nil {
				return err
			}
		}
		out.Changed, out.Skipped = len(changed), skipped
		return nil
	})
	if err != nil {
		return nil, err
	}
	if out.Changed > 0 {
		// Best effort: the redact is committed, and what the checkpoint does not reach is reported.
		out.Checkpoint = l.checkpointTruncate(ctx)
	}
	return out, nil
}

// redactBudget is the time one RedactApply spends writing rows before it stops and leaves the rest
// for another call (store.ApplyRedactTimed). It is under the 5 s busy timeout of the other writers.
const redactBudget = 3 * time.Second

// redactRefusal turns a store.ApplyRedact failure into the error core returns. A refusal of one
// field names it by table, row and column, which are identifiers and never the text, so the admin
// can leave that field out. Any other error is returned as it is.
func redactRefusal(err error) error {
	where := ""
	var fe *store.RedactFieldError
	field := errors.As(err, &fe)
	if field {
		where = fmt.Sprintf(" (%s %s, column %s)", fe.Field.Table, fe.Field.Row, fe.Field.Column)
	}
	var refused *Error
	switch { // a JSON field that names a key twice is rewritten (both keys stay), so it has no case here
	case errors.Is(err, store.ErrRedactLeftText):
		refused = Refused("that text cannot be redacted%s: the marker would leave it in place", where)
	case errors.Is(err, store.ErrRedactTooManyRows):
		return Invalid("choose fields of at most %d rows of the searched tables at a time, and apply again for the rest", store.MaxRedactRows)
	case errors.Is(err, store.ErrRedactCrossesJSON):
		refused = Refused("that text cannot be redacted%s: it runs across the structure of the JSON (a quote, a bracket or a colon), so replacing it would break the record. Redact a part that sits inside one value, or leave this field out", where)
	default:
		return err
	}
	if !field {
		return refused
	}
	return &RedactFieldRefusal{Refusal: refused, Field: RedactTarget{Table: fe.Field.Table, Row: fe.Field.Row, Column: fe.Field.Column}}
}

// RedactFieldRefusal is a refusal that stopped at one field. It is a *Error to every caller (KindOf and
// errors.As see Refusal), and RedactRefusedField reads the field, so a page can untick it. RedactApply
// returns it; it is exported so that a test of a caller can build one.
type RedactFieldRefusal struct {
	Refusal *Error
	Field   RedactTarget
}

// Error is the message of the refusal, which names the field and never the text.
func (e *RedactFieldRefusal) Error() string { return e.Refusal.Error() }

// Unwrap returns the *Error, so KindOf sees its kind.
func (e *RedactFieldRefusal) Unwrap() error { return e.Refusal }

// RedactRefusedField returns the field a RedactApply refusal stopped at: the one the admin has to leave
// out. ok is false for any other error, and for a refusal that names no field.
func RedactRefusedField(err error) (f RedactTarget, ok bool) {
	var r *RedactFieldRefusal
	if errors.As(err, &r) {
		return r.Field, true
	}
	return RedactTarget{}, false
}

// checkpointTruncate runs the TRUNCATE checkpoint and returns one of the Checkpoint values.
func (l *Local) checkpointTruncate(ctx context.Context) string {
	switch cp, err := l.st.CheckpointTruncate(ctx); {
	case err != nil:
		return CheckpointFailed
	case cp.Complete:
		return CheckpointComplete
	default:
		return CheckpointBusy
	}
}

// RedactCheckpoint runs the TRUNCATE checkpoint again (admin call, rule 13) and returns one of the
// Checkpoint values. An apply that reported busy leaves the old frames in the -wal, and a later
// ordinary (passive) checkpoint does not truncate it, so this is how the admin finishes the job once the
// reader that held it is gone. It changes no row and writes no event. Errors: session_required,
// admin_only.
func (l *Local) RedactCheckpoint(ctx context.Context) (string, error) {
	c, err := adminFor(ctx)
	if err != nil {
		return "", err
	}
	if err := l.st.WithReadTx(ctx, func(q store.Querier) error {
		_, err := requireActor(ctx, q, c, true)
		return err
	}); err != nil {
		return "", err
	}
	return l.checkpointTruncate(ctx), nil
}
