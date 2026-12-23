package store

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"testing"
)

// TestRedactKeysMatchRefs checks that every covered table has a key in redactKeys whose columns exist
// in the table, and that every table of redactKeys is covered.
func TestRedactKeysMatchRefs(t *testing.T) {
	s := openTemp(t)
	for _, tb := range redactTables {
		key := redactKeys[tb.Table]
		if len(key) == 0 {
			t.Errorf("%s has no entry in redactKeys", tb.Table)
		}
		for _, k := range key {
			var n int
			if err := s.db.QueryRow(`SELECT count(*) FROM pragma_table_info(?) WHERE name = ?`, tb.Table, k).Scan(&n); err != nil || n != 1 {
				t.Errorf("%s: key column %s is not a column", tb.Table, k)
			}
		}
	}
	for name := range redactKeys {
		if _, ok := lookupRedactTable(name); !ok {
			t.Errorf("redactKeys names %s, which is not covered", name)
		}
	}
}

// TestLearningDecisionsTriggerNamesEveryColumn ties the trigger of migration 0013 to the table: it
// must compare every column but the note, so a column added later makes this fail until a migration
// replaces the trigger. Without it an update of only the new column would pass once the note is the
// marker.
func TestLearningDecisionsTriggerNamesEveryColumn(t *testing.T) {
	s := openTemp(t)
	var trig string
	if err := s.db.QueryRow(`SELECT sql FROM sqlite_master WHERE type = 'trigger' AND name = 'learning_decisions_no_update'`).Scan(&trig); err != nil {
		t.Fatal(err)
	}
	rows, err := s.db.Query(`SELECT name FROM pragma_table_info('learning_decisions')`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	n := 0
	for rows.Next() {
		var c string
		if err := rows.Scan(&c); err != nil {
			t.Fatal(err)
		}
		n++
		want := "NEW." + c + " IS OLD." + c
		if c == "note" {
			want = "NEW.note IS '" + RedactMarker + "'"
		}
		if !strings.Contains(trig, want) {
			t.Errorf("the trigger does not compare column %s (%q): a migration must replace it", c, want)
		}
	}
	if n == 0 {
		t.Error("learning_decisions has no columns")
	}
}

// jsonEventDB opens a store with one task and returns it with a function that adds an event with the
// given raw data and returns its id.
func jsonEventDB(t *testing.T) (*Store, func(data string) string) {
	t.Helper()
	s := openTemp(t)
	execT(t, s, `INSERT INTO projects (name, created_at, last_seen_at) VALUES ('p1', ?, ?)`, redactStamp, redactStamp)
	execT(t, s, `INSERT INTO tasks (id, project, title, goal, status, priority, opened_at, updated_at)
		VALUES ('task-1', 'p1', 't', 'g', 'open', 'normal', ?, ?)`, redactStamp, redactStamp)
	return s, func(data string) string {
		res, err := s.ExecContext(context.Background(), `INSERT INTO events (task_id, project, agent, kind, text, data, occurred_at)
			VALUES ('task-1', 'p1', 'main', 'note', 'plain', ?, ?)`, data, redactStamp)
		if err != nil {
			t.Fatal(err)
		}
		id, _ := res.LastInsertId()
		return strconv.FormatInt(id, 10)
	}
}

// TestRedactKeepsEventDataValidJSON checks the redact of events.data (a JSON column): a text inside
// a string or a key is replaced and the value stays valid JSON, with numbers and unescaped characters as
// written; a text escaped in the stored form is found by its decoded form; a text that spans the JSON
// syntax is refused and nothing is written; an invalid value is replaced as plain text.
func TestRedactKeepsEventDataValidJSON(t *testing.T) {
	ctx := context.Background()
	apply := func(s *Store, text, id string) error {
		return s.WithTx(ctx, func(q Querier) error {
			_, _, err := ApplyRedact(ctx, q, text, []RedactField{{"events", id, "data"}})
			return err
		})
	}
	dataOf := func(s *Store, id string) string {
		var d string
		if err := s.QueryRowContext(ctx, `SELECT data FROM events WHERE id = ?`, id).Scan(&d); err != nil {
			t.Fatal(err)
		}
		return d
	}
	found := func(s *Store, text string) int {
		m, _, err := FindRedactMatches(ctx, s, text)
		if err != nil {
			t.Fatal(err)
		}
		n := 0
		for _, x := range m {
			if x.Table == "events" && x.Column == "data" {
				n++
			}
		}
		return n
	}

	t.Run("inside a string and a key", func(t *testing.T) {
		s, add := jsonEventDB(t)
		id := add(`{"password":"abc123xyz","list":["abc123xyz",1.50],"abc123xyz-key":true,"n":{"x":"<&>"}}`)
		if found(s, "abc123xyz") != 1 {
			t.Fatal("find missed the data")
		}
		if err := apply(s, "abc123xyz", id); err != nil {
			t.Fatal(err)
		}
		d := dataOf(s, id)
		var v map[string]any
		if err := json.Unmarshal([]byte(d), &v); err != nil || strings.Contains(d, "abc123xyz") {
			t.Fatalf("data = %s, err = %v", d, err)
		}
		if !strings.Contains(d, `1.50`) || !strings.Contains(d, `"<&>"`) || !strings.Contains(d, `"[redacted]-key":true`) {
			t.Errorf("data = %s: a number or a character changed", d)
		}
		if found(s, "abc123xyz") != 0 {
			t.Error("find still finds the text")
		}
	})
	t.Run("escaped in the stored form", func(t *testing.T) {
		s, add := jsonEventDB(t)
		// Go's encoder writes < > & as \u003c \u003e \u0026, so the raw value never holds "x<y&z".
		id := add(`{"note":"p x\u003cy\u0026z q"}`)
		if found(s, "x<y&z") != 1 {
			t.Fatal("find missed a text that is stored escaped")
		}
		if err := apply(s, "x<y&z", id); err != nil {
			t.Fatal(err)
		}
		if d := dataOf(s, id); !json.Valid([]byte(d)) || strings.Contains(d, `\u003c`) || !strings.Contains(d, "p [redacted] q") {
			t.Errorf("data = %s", d)
		}
	})
	t.Run("across the syntax", func(t *testing.T) {
		s, add := jsonEventDB(t)
		raw := `{"password":"abc123xyz"}`
		id := add(raw)
		text := `password":"abc123`
		if found(s, text) != 1 {
			t.Fatal("find should show the field so the admin sees it")
		}
		if err := apply(s, text, id); !errors.Is(err, ErrRedactCrossesJSON) {
			t.Fatalf("err = %v, want ErrRedactCrossesJSON", err)
		}
		if d := dataOf(s, id); d != raw {
			t.Errorf("data = %s, want it unchanged", d)
		}
	})
	t.Run("two keys that would become one", func(t *testing.T) {
		s, add := jsonEventDB(t)
		raw := `{"SECRETx":1,"[redacted]x":2}`
		id := add(raw)
		if err := apply(s, "SECRET", id); !errors.Is(err, ErrRedactCrossesJSON) {
			t.Fatalf("err = %v", err)
		}
		if d := dataOf(s, id); d != raw {
			t.Errorf("data = %s, want it unchanged", d)
		}
	})
	t.Run("not JSON", func(t *testing.T) {
		s, add := jsonEventDB(t)
		id := add(`not json abc123xyz {`)
		if err := apply(s, "abc123xyz", id); err != nil {
			t.Fatal(err)
		}
		if d := dataOf(s, id); d != "not json [redacted] {" {
			t.Errorf("data = %q", d)
		}
	})
}
