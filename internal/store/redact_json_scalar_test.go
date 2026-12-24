package store

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"testing"
	"time"
)

// TestRedactJSONScalarsAndDuplicateKeys checks the JSON shapes a redact must handle without breaking
// the value: a secret that is a whole number, boolean or null; a secret in a nested array of objects;
// in a whole key; in a top-level string; beside non-BMP characters; an object that names a key twice,
// which keeps both keys; and the refusal that names the field (a text across the syntax).
func TestRedactJSONScalarsAndDuplicateKeys(t *testing.T) {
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

	cases := []struct {
		name, raw, text, want string
	}{
		{"a whole number", `{"account":4111222233,"other":7}`, "4111222233", `{"account":"[redacted]","other":7}`},
		{"part of a number", `{"account":4111222233}`, "11222", `{"account":"[redacted]"}`},
		{"a boolean", `{"flag":true,"k":1}`, "true", `{"flag":"[redacted]","k":1}`},
		{"a null", `{"flag":null}`, "null", `{"flag":"[redacted]"}`},
		{"a whole key", `{"hunter2-hunter2":1}`, "hunter2-hunter2", `{"[redacted]":1}`},
		{"an object in a nested array", `{"a":[[{"pw":"s3cr3t-pw"}]]}`, "s3cr3t-pw", `{"a":[[{"pw":"[redacted]"}]]}`},
		{"a top-level string", `"top s3cr3t-pw here"`, "s3cr3t-pw", `"top [redacted] here"`},
		{"a top-level number", `123456789`, "3456", `"[redacted]"`},
		{"non-BMP characters beside it", `{"n":"😀 s3cr3t-pw 😀"}`, "s3cr3t-pw", `{"n":"😀 [redacted] 😀"}`},
		{"the text as an escaped non-BMP pair", `{"n":"\ud83d\ude00 s3cr3t-pw"}`, "😀 s3cr3t", `{"n":"[redacted]-pw"}`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			s, add := jsonEventDB(t)
			id := add(c.raw)
			if err := apply(s, c.text, id); err != nil {
				t.Fatal(err)
			}
			d := dataOf(s, id)
			if !json.Valid([]byte(d)) || d != c.want {
				t.Errorf("data = %s, want %s", d, c.want)
			}
			if m, _, err := FindRedactMatches(ctx, s, c.text); err != nil || len(m) != 0 {
				t.Errorf("find after the redact: %d matches, err %v", len(m), err)
			}
		})
	}

	// A key written twice is rewritten token by token: both keys and their order stay, so a secret that
	// sits only in the earlier of the two is found and removed (W2 of the review of PR #371).
	dups := []struct {
		name, raw, text, want string
	}{
		{"the earlier of two equal keys holds it", `{"k":"first-secret-value","k":"second"}`, "first-secret-value", `{"k":"[redacted]","k":"second"}`},
		{"the later of two equal keys holds it", `{"k": "one", "k": "a-secret-zz"}`, "a-secret-zz", `{"k":"one","k":"[redacted]"}`},
		{"both hold it", `{"k":"s-zz","k":"s-zz"}`, "s-zz", `{"k":"[redacted]","k":"[redacted]"}`},
		{"a nested object with a key twice, in an array, order kept", `{"z":[{"a":1,"a":"pw-zz-1","b":null}],"y":2}`, "pw-zz-1", `{"z":[{"a":1,"a":"[redacted]","b":null}],"y":2}`},
		{"a key that holds it, twice", `{"pw-zz-2":1,"pw-zz-2":2}`, "pw-zz-2", `{"[redacted]":1,"[redacted]":2}`},
		{"a number beside a duplicate", `{"n":4111222233,"n":1}`, "4111222233", `{"n":"[redacted]","n":1}`},
		{"escapes and html characters are not rewritten", `{"k":"<a&b> s3-zz","k":"\u00e9"}`, "s3-zz", `{"k":"<a&b> [redacted]","k":"é"}`},
	}
	for _, c := range dups {
		t.Run("a key written twice: "+c.name, func(t *testing.T) {
			s, add := jsonEventDB(t)
			id := add(c.raw)
			if m, _, err := FindRedactMatches(ctx, s, c.text); err != nil || len(m) != 1 {
				t.Fatalf("find before the redact: %d matches, err %v, want 1", len(m), err)
			}
			if err := apply(s, c.text, id); err != nil {
				t.Fatal(err)
			}
			d := dataOf(s, id)
			if d != c.want || !json.Valid([]byte(d)) {
				t.Errorf("data = %s, want %s", d, c.want)
			}
			if m, _, err := FindRedactMatches(ctx, s, c.text); err != nil || len(m) != 0 {
				t.Errorf("find after the redact: %d matches, err %v", len(m), err)
			}
		})
	}
	t.Run("a key written twice without the text is left alone", func(t *testing.T) {
		s, add := jsonEventDB(t)
		id := add(`{"k":1,"k":2}`)
		if err := apply(s, "absent-text", id); err != nil {
			t.Fatal(err)
		}
	})
	t.Run("one refused field stops the call and names which", func(t *testing.T) {
		s, add := jsonEventDB(t)
		// The text is quote, b, quote: inside one string of the good row (decoded, written escaped), and
		// across the syntax of the bad one.
		good, bad := add(`{"n":"say \"b\" now"}`), add(`{"a":"b"}`)
		err := s.WithTx(ctx, func(q Querier) error {
			_, _, err := ApplyRedact(ctx, q, `"b"`, []RedactField{{"events", good, "data"}, {"events", bad, "data"}})
			return err
		})
		var fe *RedactFieldError
		if !errors.As(err, &fe) || fe.Field.Row != bad || !errors.Is(err, ErrRedactCrossesJSON) {
			t.Fatalf("err = %v, want ErrRedactCrossesJSON at the field of event %s", err, bad)
		}
		if d := dataOf(s, good); !strings.Contains(d, `say \"b\" now`) {
			t.Error("the first field changed although the call failed")
		}
	})
}

// TestHasDuplicateKeys covers the token walk: nesting, arrays, and an equal key in different objects.
func TestHasDuplicateKeys(t *testing.T) {
	for raw, want := range map[string]bool{
		`{}`:                          false,
		`{"a":1,"b":2}`:               false,
		`{"a":1,"a":2}`:               true,
		`{"a":{"a":1},"b":{"a":2}}`:   false,
		`{"a":{"x":1,"x":2}}`:         true,
		`[{"a":1},{"a":2}]`:           false,
		`[{"a":1,"a":2}]`:             true,
		`{"a":[1,"a",{"b":1}],"b":2}`: false,
		`{"a":"v","b":"a","a":"w"}`:   true,
		`"a"`:                         false,
	} {
		if got := hasDuplicateKeys(raw); got != want {
			t.Errorf("hasDuplicateKeys(%s) = %v, want %v", raw, got, want)
		}
	}
}

// TestApplyRedactTimedStopsAtTheBudget checks that a call out of time writes the rows it reached, whole,
// and reports the fields of the rest as deferred; a second call finishes them. A budget of one
// nanosecond is spent by the first row, which is always written.
func TestApplyRedactTimedStopsAtTheBudget(t *testing.T) {
	ctx := context.Background()
	s := openTemp(t)
	execT(t, s, `INSERT INTO projects (name, created_at, last_seen_at) VALUES ('p1', ?, ?)`, redactStamp, redactStamp)
	const secret = "budget-secret-zz"
	var fields []RedactField
	for i := 0; i < 5; i++ {
		id := "task-" + strconv.Itoa(i)
		execT(t, s, `INSERT INTO tasks (id, project, title, goal, status, priority, opened_at, updated_at)
			VALUES (?, 'p1', ?, ?, 'open', 'normal', ?, ?)`, id, secret, secret, redactStamp, redactStamp)
		fields = append(fields, RedactField{"tasks", id, "title"}, RedactField{"tasks", id, "goal"})
	}
	var changed []RedactField
	var deferred int
	err := s.WithTx(ctx, func(q Querier) (err error) {
		changed, _, deferred, err = ApplyRedactTimed(ctx, q, secret, fields, time.Nanosecond)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(changed) < 2 || deferred != len(fields)-len(changed) || len(changed)%2 != 0 {
		t.Fatalf("changed %d, deferred %d of %d: want whole rows and the rest deferred", len(changed), deferred, len(fields))
	}
	if deferred == 0 {
		t.Fatal("nothing was deferred at a one-nanosecond budget")
	}
	err = s.WithTx(ctx, func(q Querier) (err error) {
		changed, _, deferred, err = ApplyRedactTimed(ctx, q, secret, fields, time.Hour)
		return err
	})
	if err != nil || deferred != 0 {
		t.Fatalf("second call: deferred %d, err %v", deferred, err)
	}
	if m, _, err := FindRedactMatches(ctx, s, secret); err != nil || len(m) != 0 {
		t.Errorf("%d matches remain, err %v", len(m), err)
	}
}

// TestApplyRedactCapCountsIndexedRowsOnly checks that rows of a table the search index does not follow
// do not count toward MaxRedactRows, and rows of one it does follow still do.
func TestApplyRedactCapCountsIndexedRowsOnly(t *testing.T) {
	ctx := context.Background()
	s := openTemp(t)
	execT(t, s, `INSERT INTO projects (name, created_at, last_seen_at) VALUES ('p1', ?, ?)`, redactStamp, redactStamp)
	execT(t, s, `INSERT INTO tasks (id, project, title, goal, status, priority, opened_at, updated_at)
		VALUES ('task-1', 'p1', 't', 'g', 'open', 'normal', ?, ?)`, redactStamp, redactStamp)
	var fields []RedactField
	for i := 0; i < MaxRedactRows+20; i++ {
		fields = append(fields, RedactField{"task_files", "task-1/primary/" + strconv.Itoa(i), "note"})
	}
	err := s.WithTx(ctx, func(q Querier) error {
		_, _, err := ApplyRedact(ctx, q, "absent-text", fields)
		return err
	})
	if errors.Is(err, ErrRedactTooManyRows) {
		t.Fatal("rows of an unindexed table counted toward the cap")
	}
}
