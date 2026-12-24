package store

import (
	"context"
	"errors"
	"strings"
	"testing"
)

// formsTask writes the project and task that the line-break and review tests hang their rows on.
func formsTask(t *testing.T, q Querier) {
	t.Helper()
	execT(t, q, `INSERT INTO projects (name, created_at, last_seen_at) VALUES ('p1', ?, ?)`, redactStamp, redactStamp)
	execT(t, q, `INSERT INTO tasks (id, project, title, goal, status, priority, opened_at, updated_at)
		VALUES ('task-1', 'p1', 't', 'g', 'open', 'normal', ?, ?)`, redactStamp, redactStamp)
}

// formsNote writes a note of task-1 with body and returns its id as text.
func formsNote(t *testing.T, q Querier, body string) string {
	t.Helper()
	execT(t, q, `INSERT INTO notes (task_id, project, title, body, created_by, updated_at)
		VALUES ('task-1', 'p1', 'n', ?, 'main', ?)`, body, redactStamp)
	var id string
	if err := q.QueryRowContext(context.Background(), `SELECT CAST(max(id) AS TEXT) FROM notes`).Scan(&id); err != nil {
		t.Fatal(err)
	}
	return id
}

// formsBody returns the body of note id.
func formsBody(t *testing.T, q Querier, id string) string {
	t.Helper()
	var body string
	if err := q.QueryRowContext(context.Background(), `SELECT body FROM notes WHERE id = ?`, id).Scan(&body); err != nil {
		t.Fatal(err)
	}
	return body
}

// TestRedactFindsAMultiLineTextWhicheverBreaksWereStored checks that a text with a line break is found
// and redacted whether it was typed with LF or CRLF and whether the value was stored with LF or CRLF.
func TestRedactFindsAMultiLineTextWhicheverBreaksWereStored(t *testing.T) {
	ctx := context.Background()
	const lines = "-----BEGIN KEY-----\nabc123\n-----END KEY-----"
	for _, stored := range []string{"\n", "\r\n"} {
		for _, typed := range []string{"\n", "\r\n"} {
			name := "stored " + strings.NewReplacer("\r", "CR", "\n", "LF").Replace(stored) +
				", typed " + strings.NewReplacer("\r", "CR", "\n", "LF").Replace(typed)
			t.Run(name, func(t *testing.T) {
				s := openTemp(t)
				formsTask(t, s)
				id := formsNote(t, s, "before "+strings.ReplaceAll(lines, "\n", stored)+" after")
				text := strings.ReplaceAll(lines, "\n", typed)

				got, _, err := FindRedactMatches(ctx, s, text)
				if err != nil || len(got) != 1 || got[0].Table != "notes" || got[0].Row != id || got[0].Column != "body" {
					t.Fatalf("find: %+v, err = %v, want the one note body", got, err)
				}
				if !strings.Contains(got[0].Snippet, "BEGIN KEY") {
					t.Errorf("snippet = %q, want the context", got[0].Snippet)
				}
				changed, _, err := ApplyRedact(ctx, s, text, []RedactField{got[0].RedactField})
				if err != nil || len(changed) != 1 {
					t.Fatalf("apply: changed %d, err = %v", len(changed), err)
				}
				if body := formsBody(t, s, id); body != "before [redacted] after" {
					t.Errorf("body = %q, want the text replaced whole", body)
				}
			})
		}
	}
}

// TestRedactMultiLineTextInRowsOfBothForms checks that rows that hold the text with LF and with CRLF
// are all found, each as one field, and fully redacted by one apply, and so is one value that holds both.
func TestRedactMultiLineTextInRowsOfBothForms(t *testing.T) {
	ctx := context.Background()
	s := openTemp(t)
	formsTask(t, s)
	lf := formsNote(t, s, "a one\ntwo a")
	crlf := formsNote(t, s, "b one\r\ntwo b")
	both := formsNote(t, s, "c one\ntwo c one\r\ntwo c")

	got, truncated, err := FindRedactMatches(ctx, s, "one\r\ntwo")
	if err != nil || truncated || len(got) != 3 {
		t.Fatalf("find: %d matches, truncated = %v, err = %v, want 3", len(got), truncated, err)
	}
	var fields []RedactField
	for _, m := range got {
		fields = append(fields, m.RedactField)
	}
	changed, skipped, err := ApplyRedact(ctx, s, "one\ntwo", fields)
	if err != nil || len(changed) != 3 || skipped != 0 {
		t.Fatalf("apply: changed %d, skipped %d, err = %v", len(changed), skipped, err)
	}
	for id, want := range map[string]string{lf: "a [redacted] a", crlf: "b [redacted] b", both: "c [redacted] c [redacted] c"} {
		if body := formsBody(t, s, id); body != want {
			t.Errorf("note %s body = %q, want %q", id, body, want)
		}
	}
	if again, _, err := FindRedactMatches(ctx, s, "one\ntwo"); err != nil || len(again) != 0 {
		t.Errorf("find after: %d matches, err = %v, want none", len(again), err)
	}
}

// TestRedactMultiLineTextInJSON checks that a multi-line string in a JSON column is found and redacted
// from either form of the text.
func TestRedactMultiLineTextInJSON(t *testing.T) {
	ctx := context.Background()
	for _, typed := range []string{"one\ntwo", "one\r\ntwo"} {
		s := openTemp(t)
		formsTask(t, s)
		execT(t, s, `INSERT INTO events (task_id, project, agent, kind, text, data, occurred_at)
			VALUES ('task-1', 'p1', 'main', 'note', 'x', ?, ?)`, `{"k":"a one\r\ntwo b"}`, redactStamp)
		got, _, err := FindRedactMatches(ctx, s, typed)
		if err != nil || len(got) != 1 || got[0].Column != "data" {
			t.Fatalf("typed %q: find %+v, err = %v, want the one data field", typed, got, err)
		}
		if _, _, err := ApplyRedact(ctx, s, typed, []RedactField{got[0].RedactField}); err != nil {
			t.Fatalf("typed %q: apply: %v", typed, err)
		}
		var data string
		if err := s.QueryRowContext(ctx, `SELECT data FROM events`).Scan(&data); err != nil {
			t.Fatal(err)
		}
		if data != `{"k":"a [redacted] b"}` {
			t.Errorf("typed %q: data = %s", typed, data)
		}
	}
}

// TestRedactFindsALoneCRBreak checks that a value stored with a lone CR as its line break is found and
// redacted from a text typed with LF, CRLF or CR.
func TestRedactFindsALoneCRBreak(t *testing.T) {
	ctx := context.Background()
	for _, typed := range []string{"a\nb", "a\r\nb", "a\rb"} {
		s := openTemp(t)
		formsTask(t, s)
		id := formsNote(t, s, "before a\rb after")
		got, _, err := FindRedactMatches(ctx, s, typed)
		if err != nil || len(got) != 1 || got[0].Row != id {
			t.Fatalf("typed %q: find %+v, err = %v, want the one note", typed, got, err)
		}
		if _, _, err := ApplyRedact(ctx, s, typed, []RedactField{got[0].RedactField}); err != nil {
			t.Fatalf("typed %q: apply: %v", typed, err)
		}
		if body := formsBody(t, s, id); body != "before [redacted] after" {
			t.Errorf("typed %q: body = %q", typed, body)
		}
	}
}

// TestRedactMixedBreaksAreNotMatched pins the documented miss: a value that mixes LF and CRLF within
// the one run matches no form of the text, so the find returns nothing for it.
func TestRedactMixedBreaksAreNotMatched(t *testing.T) {
	s := openTemp(t)
	formsTask(t, s)
	formsNote(t, s, "x a\nb\r\nc y")
	got, _, err := FindRedactMatches(context.Background(), s, "a\nb\nc")
	if err != nil || len(got) != 0 {
		t.Errorf("find: %+v, err = %v, want no match (documented in redactForms)", got, err)
	}
}

// TestRedactOnePassNeverMatchesInsideTheMarker checks that the forms are replaced in one pass over the
// original value. Text "d]" LF "q" stored as "d]" CRLF "q" LF "q": a pass per form made the marker's
// end plus the following LF "q" a new match, ate the "q" and broke the marker. One pass leaves a value
// that still holds the text, which the apply refuses with ErrRedactLeftText, and writes nothing.
func TestRedactOnePassNeverMatchesInsideTheMarker(t *testing.T) {
	ctx := context.Background()
	const text, stored = "d]\nq", "d]\r\nq\nq"

	t.Run("plain column", func(t *testing.T) {
		s := openTemp(t)
		formsTask(t, s)
		id := formsNote(t, s, stored)
		_, _, err := ApplyRedact(ctx, s, text, []RedactField{{Table: "notes", Row: id, Column: "body"}})
		if !errors.Is(err, ErrRedactLeftText) {
			t.Fatalf("apply err = %v, want ErrRedactLeftText", err)
		}
		if body := formsBody(t, s, id); body != stored {
			t.Errorf("body = %q, want it untouched", body)
		}
	})

	t.Run("JSON string", func(t *testing.T) {
		s := openTemp(t)
		formsTask(t, s)
		data := `{"k":"d]\r\nq\nq"}`
		execT(t, s, `INSERT INTO events (task_id, project, agent, kind, text, data, occurred_at)
			VALUES ('task-1', 'p1', 'main', 'note', 'x', ?, ?)`, data, redactStamp)
		got, _, err := FindRedactMatches(ctx, s, text)
		if err != nil || len(got) != 1 {
			t.Fatalf("find: %+v, err = %v", got, err)
		}
		if _, _, err := ApplyRedact(ctx, s, text, []RedactField{got[0].RedactField}); !errors.Is(err, ErrRedactLeftText) {
			t.Fatalf("apply err = %v, want ErrRedactLeftText", err)
		}
		var now string
		if err := s.QueryRowContext(ctx, `SELECT data FROM events`).Scan(&now); err != nil {
			t.Fatal(err)
		}
		if now != data {
			t.Errorf("data = %s, want it untouched", now)
		}
	})

	t.Run("each form still redacted alone", func(t *testing.T) {
		s := openTemp(t)
		formsTask(t, s)
		id := formsNote(t, s, "p d]\r\nq z")
		if _, _, err := ApplyRedact(ctx, s, text, []RedactField{{Table: "notes", Row: id, Column: "body"}}); err != nil {
			t.Fatal(err)
		}
		if body := formsBody(t, s, id); body != "p [redacted] z" {
			t.Errorf("body = %q", body)
		}
	})
}

// TestRedactCoversReviewSummary checks that a secret in a review's summary is found and redacted, that
// the review keeps its other columns, and that the other reviews of the task are left alone.
func TestRedactCoversReviewSummary(t *testing.T) {
	ctx := context.Background()
	s := openTemp(t)
	formsTask(t, s)
	execT(t, s, `INSERT INTO steps (task_id, position, title, status) VALUES ('task-1', 1, 's', 'pending')`)
	for _, summary := range []string{"found zq-secret-zq in the log", "all fine"} {
		execT(t, s, `INSERT INTO reviews (task_id, step_id, reviewer, verdict, critical, warnings, summary, created_at)
			VALUES ('task-1', 1, 'apone', 'approved', 0, 1, ?, ?)`, summary, redactStamp)
	}
	got, _, err := FindRedactMatches(ctx, s, "zq-secret-zq")
	if err != nil || len(got) != 1 || got[0].Table != "reviews" || got[0].Column != "summary" || got[0].Project != "p1" {
		t.Fatalf("find: %+v, err = %v, want the one review summary of p1", got, err)
	}
	changed, _, err := ApplyRedact(ctx, s, "zq-secret-zq", []RedactField{got[0].RedactField})
	if err != nil || len(changed) != 1 {
		t.Fatalf("apply: changed %d, err = %v", len(changed), err)
	}
	var first, second, reviewer string
	var warnings int
	if err := s.QueryRowContext(ctx, `SELECT summary, reviewer, warnings FROM reviews WHERE id = ?`, got[0].Row).Scan(&first, &reviewer, &warnings); err != nil {
		t.Fatal(err)
	}
	if err := s.QueryRowContext(ctx, `SELECT summary FROM reviews WHERE id != ?`, got[0].Row).Scan(&second); err != nil {
		t.Fatal(err)
	}
	if first != "found [redacted] in the log" || reviewer != "apone" || warnings != 1 || second != "all fine" {
		t.Errorf("summary = %q, reviewer = %q, warnings = %d, other = %q", first, reviewer, warnings, second)
	}
}
