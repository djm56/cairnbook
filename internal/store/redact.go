package store

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"
)

// RedactMarker is the text that replaces redacted text (PLAN D53). Migration 0013 writes the same
// string into the learning_decisions trigger; TestRedactMarkerMatchesTheTrigger holds the two together.
const RedactMarker = "[redacted]"

// MaxRedactMatches is the most matches FindRedactMatches returns in one call, and the most targets
// ApplyRedact takes. A find that hits more says so (truncated) and the admin narrows the text.
const MaxRedactMatches = 500

// MaxRedactRows is the most rows one ApplyRedact may change. Each changed row of an indexed table
// fires an update trigger that deletes the row's index entry by (kind, ref), a scan of the whole index
// that FTS5 cannot avoid, and the write lock is held for all of them: measured on 44,000 rows in
// 35 MB, about 17 to 20 ms a row, so 500 rows hold the lock for about 8.5 s and make other writers
// fail at the 5 s busy timeout, and 100 rows for under 2 s. Only rows of an indexed table count (see
// searchIndexedTables): the others are plain updates. The cost per row grows with the index (about
// three times at 111 MB), so the cap alone does not bound the time on a large file: ApplyRedactTimed's
// budget does, and the rest of a large redact is applied in further calls.
const MaxRedactRows = 100

// ErrRedactTooManyRows is returned by ApplyRedact for fields in more than MaxRedactRows rows.
var ErrRedactTooManyRows = fmt.Errorf("store: a redact may change at most %d rows at a time", MaxRedactRows)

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
//
// JSONColumns are the covered columns that hold JSON. A redact there changes the strings inside the
// JSON (and the keys), never its syntax, so the value stays valid JSON: the reads that return it
// as json.RawMessage would fail on a broken one, and an event cannot be edited again.
type redactTable struct {
	Table       string
	Ref         string
	Project     string
	Join        string
	Columns     []string
	JSONColumns []string
	Skipped     map[string]string
	WholeValue  bool
}

// redactKeys are the columns that make a row's reference, in the order Ref joins them with "/".
// ApplyRedact splits a row reference on "/" into these and looks the row up by them, which is a primary
// key lookup; the Ref expression is for display and for the find only. TestRedactKeysMatchRefs holds the
// two together.
var redactKeys = map[string][]string{
	"tasks": {"id"}, "events": {"id"}, "learnings": {"id"}, "notes": {"id"}, "directives": {"id"},
	"task_lessons": {"task_id", "ord"}, "task_mistakes": {"task_id", "ord"}, "steps": {"id"},
	"task_criteria": {"task_id", "ord"}, "task_files": {"task_id", "role", "ord"},
	"learning_recommendations": {"id"}, "directive_proposals": {"id"}, "learning_decisions": {"id"},
	"reviews": {"id"}, "directive_recommendations": {"id"},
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
		Columns: []string{"text", "data"}, JSONColumns: []string{"data"},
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
			"model": skipIdentifier + " (the model's name, from an add-on setting)", "created_at": skipTime,
		},
	},
	{
		// The AI review's suggestion on a directive (migration 0020), classified as learning_recommendations
		// is: the reason is the model's own text about the directive and may quote it, so it is covered; the
		// other text columns are names, ids and a digest. A global or agent directive has no project, so the
		// project is the empty string there, as in the directives entry.
		Table: "directive_recommendations", Ref: "CAST(t.id AS TEXT)", Project: "COALESCE(p.project, '')",
		Join:    "JOIN directives p ON p.id = t.directive_id",
		Columns: []string{"reason"},
		Skipped: map[string]string{
			"agent": skipIdentifier + " (an agent name)", "verdict": skipIdentifier, "cites": skipJSONIDs,
			"model":      skipIdentifier + " (the model's name, from an add-on setting)",
			"input_hash": "a SHA-256 digest of the review's input: the text cannot be read back from it", "created_at": skipTime,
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
		// No search trigger and no refusing trigger: a review's summary is a plain column, so the update
		// is a plain update (the operator decided on 2026-12-24 that a redact covers it).
		Table: "reviews", Ref: "CAST(t.id AS TEXT)", Project: "p.project",
		Join:    "JOIN tasks p ON p.id = t.task_id",
		Columns: []string{"summary"},
		Skipped: map[string]string{
			"task_id": skipIdentifier, "reviewer": skipIdentifier + " (an agent name)", "verdict": skipIdentifier,
			"created_at": skipTime,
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
var redactUncoveredTables = map[string]string{
	"projects":                  "not in CONTRACT item 106; display_name and settings are operator choices",
	"sessions":                  "client and agent are identifiers",
	"api_keys":                  "a key's name, hash and scopes; no free text of an agent",
	"ui_sessions":               "token hashes and times",
	"directive_reaffirmations":  "agent names and times",
	"model_prices":              "model names and prices",
	"task_price_locks":          "prices",
	"token_usage":               "model names and counts",
	"users":                     "account data, not agent text",
	"account_events":            "the audit trail: append-only, and it never holds the redacted text (item 105)",
	"addons":                    "an add-on's switch and its non-secret settings, chosen by an admin; no free text of an agent, and no secret is kept in it (M6.8 item 3)",
	"addon_secrets":             "an add-on's provider key, sealed with a key held outside the database, and the last four characters of it in clear; no text of an agent, and a redact could not find the key in it (M6.8 item 3)",
	"jobs":                      "a job's schedule, lock and the outcome of its last run; the error text is the scheduler's own, with Cairnbook keys and Bearer tokens removed and cut to 500 bytes, and holds no agent text by the rule on addons.Job.Run (the scheduler cannot check it)",
	"job_runs":                  "one row for each run of a job: times, result and the scheduler's error text, as for jobs; the detail object of an AI review run holds only counts and the fixed stop words and cost-limit words (reviewrun.Detail, M6.8 item 6), and every error text that run returns is a fixed sentence or a context error (jobError and the err variables of reviewrun), so neither holds agent text; a job that reports more must be classified again here",
	"review_inputs":             "one SHA-256 digest of the AI review's input for each learning, and ids and a time; no text of an agent, and the text cannot be read back from a digest (M6.8 item 6, cut (b))",
	"review_failures":           "a learning id, a failure count and two times, for each learning the AI review failed to answer; no text of an agent, a prompt or a reply (M6.8 item 6, cut (d))",
	"directive_review_failures": "a directive id, a failure count and two times, for each directive the AI review failed to answer; no text of an agent, a prompt or a reply (M6.8 item 7)",
	"review_spend":              "the AI review's tokens and cost for each UTC day: counts and a day, no text, no key and no model name (M6.8 item 6, cut (d))",
	"schema_migrations":         "the schema version",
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

// isJSON reports whether column of the table holds JSON.
func (t redactTable) isJSON(column string) bool {
	for _, c := range t.JSONColumns {
		if c == column {
			return true
		}
	}
	return false
}

// CheckRedactField returns an error unless f names a table and column of the redact list and a row
// reference with the right number of parts for the table's key. It does not look at the row. The
// error never names the field, so it is safe to show.
func CheckRedactField(f RedactField) error {
	t, ok := lookupRedactTable(f.Table)
	if !ok || !t.hasColumn(f.Column) {
		return fmt.Errorf("store: not a field that a redact reaches")
	}
	parts := strings.Split(f.Row, "/")
	if len(parts) != len(redactKeys[f.Table]) || slices.Contains(parts, "") {
		return fmt.Errorf("store: not a field that a redact reaches")
	}
	return nil
}

// jsonStrings calls fn with every string value and every object key of the JSON in value, decoded,
// and with the written form of every number, boolean and null ("12", "true", "null"), and reports
// whether value is valid JSON. fn returning true stops the walk, and the result is whether it did.
// The scalars are walked too, since a secret may be a number (an account number in an event's data):
// replaceInJSON turns such a scalar into the marker string.
func jsonStrings(value string, fn func(string) bool) (found, valid bool) {
	if !json.Valid([]byte(value)) {
		return false, false
	}
	// A token walk, not a decode into a map: an object that names a key twice keeps both values here,
	// so a secret held only by the earlier one is still seen.
	dec := json.NewDecoder(strings.NewReader(value))
	dec.UseNumber()
	for {
		tok, err := dec.Token()
		if err != nil {
			return false, true // io.EOF: the whole value was walked
		}
		hit := false
		switch x := tok.(type) {
		case string:
			hit = fn(x)
		case json.Number:
			hit = fn(x.String())
		case bool:
			hit = fn(strconv.FormatBool(x))
		case nil:
			hit = fn("null")
		}
		if hit {
			return true, true
		}
	}
}

// decodeJSON decodes value as exactly one JSON value, keeping numbers as written. ok is false for
// anything that is not valid JSON.
func decodeJSON(value string) (v any, ok bool) {
	if !json.Valid([]byte(value)) {
		return nil, false
	}
	dec := json.NewDecoder(strings.NewReader(value))
	dec.UseNumber()
	if err := dec.Decode(&v); err != nil {
		return nil, false
	}
	return v, true
}

// decodedHolds reports whether a string or a key inside the JSON value holds text. It is false for a
// value that is not valid JSON.
func decodedHolds(value, text string) bool {
	found, _ := jsonStrings(value, func(s string) bool { return strings.Contains(s, text) })
	return found
}

// replaceInJSON returns the JSON of value with every one of forms replaced by the marker in every string
// and key (one pass per string, see redactReplacer), encoded again without HTML escaping (so a "<" is not
// turned into \u003c). Object keys come out in sorted order, as Go encodes a map; nothing else about the
// value changes. ok is false when two keys of an object would become one.
func replaceInJSON(value string, forms []string) (out string, ok bool) {
	v, valid := decodeJSON(value)
	if !valid {
		return "", false
	}
	repl := redactReplacer(forms)
	collision := false
	var walk func(any) any
	walk = func(v any) any {
		switch x := v.(type) {
		case string:
			return repl.Replace(x)
		case json.Number:
			// A number that holds the text becomes the marker, a string: the type of that one value
			// changes, which the CONTRACT says (item 106).
			if holdsAny(x.String(), forms) {
				return RedactMarker
			}
			return x
		case bool:
			if holdsAny(strconv.FormatBool(x), forms) {
				return RedactMarker
			}
			return x
		case nil:
			if holdsAny("null", forms) {
				return RedactMarker
			}
			return nil
		case []any:
			for i, e := range x {
				x[i] = walk(e)
			}
			return x
		case map[string]any:
			m := make(map[string]any, len(x))
			for k, e := range x {
				nk := repl.Replace(k)
				if _, dup := m[nk]; dup {
					collision = true
				}
				m[nk] = walk(e)
			}
			return m
		}
		return v
	}
	nv := walk(v)
	if collision {
		return "", false
	}
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(nv); err != nil {
		return "", false
	}
	return strings.TrimRight(b.String(), "\n"), true
}

// replaceInJSONTokens is replaceInJSON for a value whose objects may name a key twice. It writes the
// token stream out again, so every key and value stays, in the order written, with the text replaced by
// the marker in each string and key (every one of forms, in one pass, see redactReplacer) and a scalar
// that holds one turned into the marker string. Only the spacing between tokens, and the escapes of the
// strings (written as Go writes them, without HTML escaping), change. ok is false when value is not
// valid JSON.
func replaceInJSONTokens(value string, forms []string) (out string, ok bool) {
	if !json.Valid([]byte(value)) {
		return "", false
	}
	repl := redactReplacer(forms)
	dec := json.NewDecoder(strings.NewReader(value))
	dec.UseNumber()
	var b bytes.Buffer
	str := func(s string) {
		enc := json.NewEncoder(&b)
		enc.SetEscapeHTML(false)
		_ = enc.Encode(repl.Replace(s)) // a string always encodes
		b.Truncate(b.Len() - 1)         // the encoder's newline
	}
	var walk func() bool
	walk = func() bool {
		tok, err := dec.Token()
		if err != nil {
			return false
		}
		switch x := tok.(type) {
		case json.Delim:
			closer := byte('}')
			if x == '[' {
				closer = ']'
			}
			b.WriteByte(byte(x))
			for first := true; dec.More(); first = false {
				if !first {
					b.WriteByte(',')
				}
				if x == '{' {
					k, err := dec.Token()
					ks, isStr := k.(string)
					if err != nil || !isStr {
						return false
					}
					str(ks)
					b.WriteByte(':')
				}
				if !walk() {
					return false
				}
			}
			if _, err := dec.Token(); err != nil {
				return false
			}
			b.WriteByte(closer)
		case string:
			str(x)
		case json.Number:
			if holdsAny(x.String(), forms) {
				str(RedactMarker)
			} else {
				b.WriteString(x.String())
			}
		case bool:
			if holdsAny(strconv.FormatBool(x), forms) {
				str(RedactMarker)
			} else {
				b.WriteString(strconv.FormatBool(x))
			}
		case nil:
			if holdsAny("null", forms) {
				str(RedactMarker)
			} else {
				b.WriteString("null")
			}
		}
		return true
	}
	if !walk() {
		return "", false
	}
	return b.String(), true
}

// hasDuplicateKeys reports whether any object in the valid JSON of value names a key twice. Decoding
// into a map keeps only the last of two equal keys, so replaceInJSON would silently drop the earlier
// one: redactedValue uses replaceInJSONTokens for such a value, which keeps both.
func hasDuplicateKeys(value string) bool {
	dec := json.NewDecoder(strings.NewReader(value))
	// stack holds, per open container, the keys seen so far of an object, or nil for an array.
	var stack []map[string]bool
	// expectKey is true when the next string token of the innermost object is a key.
	expectKey := false
	for {
		tok, err := dec.Token()
		if err != nil {
			return false
		}
		switch x := tok.(type) {
		case json.Delim:
			switch x {
			case '{':
				stack = append(stack, map[string]bool{})
				expectKey = true
			case '[':
				stack = append(stack, nil)
				expectKey = false
			default: // '}' or ']'
				stack = stack[:len(stack)-1]
				// After a closed value the innermost object, if any, expects its next key.
				expectKey = len(stack) > 0 && stack[len(stack)-1] != nil
			}
		case string:
			if expectKey {
				top := stack[len(stack)-1]
				if top[x] {
					return true
				}
				top[x] = true
				expectKey = false
				continue
			}
			expectKey = len(stack) > 0 && stack[len(stack)-1] != nil
		default: // a number, boolean or null value
			expectKey = len(stack) > 0 && stack[len(stack)-1] != nil
		}
	}
}

// redactForms returns the forms of text that a find searches for and an apply replaces: text with every
// line break (CRLF, LF or a lone CR) as CRLF, as LF and as CR, in that order, when it holds a line break.
// A browser sends the breaks of a textarea as CRLF while an agent's stored text may hold any of the
// three, so a multi-line secret must be found in whichever form was stored. The longest form comes
// first, so that where an apply replaces all the forms in one pass (redactReplacer) the LF form never
// leaves a stray CR behind inside a CRLF value. A text with no line break has one form.
//
// Not matched: a stored value that mixes line-break styles within the one run (some breaks LF, some
// CRLF, some CR) matches none of the forms, because the find is a plain instr per form. For such a
// secret the page can say "No field holds that text" while it is stored; the admin searches for a part
// of the text that sits on one line, which the page's help says.
func redactForms(text string) []string {
	lf := strings.ReplaceAll(strings.ReplaceAll(text, "\r\n", "\n"), "\r", "\n")
	if !strings.Contains(lf, "\n") {
		return []string{text}
	}
	return []string{strings.ReplaceAll(lf, "\n", "\r\n"), lf, strings.ReplaceAll(lf, "\n", "\r")}
}

// redactReplacer returns a replacer that turns each of the forms into RedactMarker in one left-to-right
// pass over its input. A strings.Replacer does not look at what it has already written, so a form that
// the end of the marker plus the following text could make (text "d]" then a line break, say) is never
// matched inside the marker; and at one position it tries the forms in the order given.
func redactReplacer(forms []string) *strings.Replacer {
	pairs := make([]string, 0, 2*len(forms))
	for _, f := range forms {
		pairs = append(pairs, f, RedactMarker)
	}
	return strings.NewReplacer(pairs...)
}

// holdsAny reports whether value holds any of the forms.
func holdsAny(value string, forms []string) bool {
	for _, f := range forms {
		if strings.Contains(value, f) {
			return true
		}
	}
	return false
}

// decodedHoldsAny is decodedHolds for any of the forms.
func decodedHoldsAny(value string, forms []string) bool {
	for _, f := range forms {
		if decodedHolds(value, f) {
			return true
		}
	}
	return false
}

// matchSnippet is the snippet of value around the first of the forms that it holds (for a JSON column,
// in its raw text or in a decoded string or key).
func matchSnippet(value string, forms []string, isJSON bool) string {
	for _, f := range forms {
		switch {
		case isJSON && (strings.Contains(value, f) || decodedHolds(value, f)):
			return jsonSnippet(value, f)
		case !isJSON && strings.Contains(value, f):
			return snippet(value, f)
		}
	}
	return snippet(value, forms[0])
}

// jsonSnippet is snippet for a JSON column: around the text in the raw value when it is there, and
// else around it in the first string or key that holds it, since the raw value writes some characters
// escaped.
func jsonSnippet(value, text string) string {
	if strings.Contains(value, text) {
		return snippet(value, text)
	}
	out := ""
	jsonStrings(value, func(s string) bool {
		if strings.Contains(s, text) {
			out = snippet(s, text)
			return true
		}
		return false
	})
	return out
}

// FindRedactMatches returns the fields of the redact list that hold text, compared as a literal,
// case-sensitive substring (instr, never LIKE, so % and _ are plain characters). It returns at most
// MaxRedactMatches, in table-list order, then column order, then row order, and truncated is true when
// there were more. text must not be empty; the caller decides the least length. A text with a line
// break is searched in its CRLF, LF and CR forms (redactForms); a field holding any is one match.
//
// The text is passed to SQLite as a bound parameter and appears in no error. The matches hold it
// (their snippets), so the result is for the admin who asked and for no log.
//
// Read function: call it on s, or on q in a read transaction.
func FindRedactMatches(ctx context.Context, q Querier, text string) (matches []RedactMatch, truncated bool, err error) {
	if text == "" {
		return nil, false, fmt.Errorf("store: find redact matches: the text is empty")
	}
	forms := redactForms(text)
	for _, t := range redactTables {
		for _, col := range t.Columns {
			// One more than the room left, so a full result tells a cut from an exact fit.
			room := MaxRedactMatches - len(matches)
			// A JSON column matches in its raw text, or in a decoded string or key: the raw text
			// writes some characters escaped, so the text may sit in it in another form.
			// One condition per form of the text (CRLF, LF and CR for a multi-line text, so three
			// instr tests per column instead of two), ORed in one query,
			// so a field holding both is still one match and the caps count fields, not forms.
			var wheres []string
			var args []any
			isJSON := t.isJSON(col)
			for _, f := range forms {
				if isJSON {
					wheres = append(wheres, fmt.Sprintf(`(instr(t.%[1]s, ?) > 0 OR CASE WHEN json_valid(t.%[1]s) THEN EXISTS (
					SELECT 1 FROM json_tree(t.%[1]s) j WHERE (j.type = 'text' AND instr(j.atom, ?) > 0)
					OR (typeof(j.key) = 'text' AND instr(j.key, ?) > 0)) ELSE 0 END)`, col))
					args = append(args, f, f, f)
				} else {
					wheres = append(wheres, fmt.Sprintf(`instr(t.%s, ?) > 0`, col))
					args = append(args, f)
				}
			}
			where := "(" + strings.Join(wheres, " OR ") + ")"
			rows, qerr := q.QueryContext(ctx, fmt.Sprintf(
				`SELECT %s, %s, t.%s FROM %s t %s WHERE %s ORDER BY t.rowid LIMIT ?`,
				t.Ref, t.Project, col, t.Table, t.Join, where), append(args, room+1)...)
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
				snip := matchSnippet(value, forms, isJSON)
				matches = append(matches, RedactMatch{
					RedactField: RedactField{Table: t.Table, Row: ref, Column: col},
					Project:     project, Snippet: snip,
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
// since the find, or named twice) is left alone and counted in skipped. A text with a line break is
// replaced in its CRLF, LF and CR forms, in one pass (redactForms). The row and its id are kept;
// no other column is written. The search index follows through the update triggers of migration
// 0001, and a learning_decisions note through the trigger of migration 0013.
//
// A field outside the redact list is an error before anything is written. After the replacement a field
// must no longer hold text: a text that the marker can recreate (such as the marker itself) is an error
// and rolls the whole call back. No error holds the text.
//
// Write function: call it through WithTx, in the transaction that also writes the audit rows.
func ApplyRedact(ctx context.Context, q Querier, text string, fields []RedactField) (changed []RedactField, skipped int, err error) {
	changed, skipped, _, err = ApplyRedactTimed(ctx, q, text, fields, 0)
	return changed, skipped, err
}

// searchIndexedTables are the redact tables whose rows the search index follows through update
// triggers (migration 0001). A changed row of one of these costs a scan of the whole index; a row of
// any other table is a plain update, so only indexed rows count toward MaxRedactRows.
var searchIndexedTables = map[string]bool{
	"tasks": true, "events": true, "learnings": true, "directives": true,
	"notes": true, "task_lessons": true, "task_mistakes": true,
}

// ApplyRedactTimed is ApplyRedact with a time budget. Once budget has passed, it writes no further row
// and returns the number of fields it did not reach in deferred, so the caller can tell the admin to
// apply again for the rest. Every row it did write is complete (all its chosen columns), and a row's
// cost grows with the size of the search index, so the budget keeps the write lock short on a large
// file where the row cap alone would not. A budget of zero or less means no limit. The first row is
// always written, so a call makes progress whatever the budget.
func ApplyRedactTimed(ctx context.Context, q Querier, text string, fields []RedactField, budget time.Duration) (changed []RedactField, skipped, deferred int, err error) {
	start := time.Now()
	if text == "" {
		return nil, 0, 0, fmt.Errorf("store: apply redact: the text is empty")
	}
	if len(fields) > MaxRedactMatches {
		return nil, 0, 0, fmt.Errorf("store: apply redact: more than %d fields", MaxRedactMatches)
	}
	for _, f := range fields {
		if err := CheckRedactField(f); err != nil {
			return nil, 0, 0, err
		}
	}
	// Group the fields by row, in the order each row first appears, so a row is read and written once
	// whatever the number of its columns chosen: one UPDATE fires the search triggers once.
	type group struct {
		table redactTable
		row   string
		cols  []string
	}
	var groups []*group
	index := map[[2]string]*group{}
	seen := map[RedactField]bool{}
	for _, f := range fields {
		if seen[f] {
			skipped++
			continue
		}
		seen[f] = true
		k := [2]string{f.Table, f.Row}
		g := index[k]
		if g == nil {
			t, _ := lookupRedactTable(f.Table)
			g = &group{table: t, row: f.Row}
			index[k] = g
			groups = append(groups, g)
		}
		g.cols = append(g.cols, f.Column)
	}
	indexedRows := 0
	for _, g := range groups {
		if searchIndexedTables[g.table.Table] {
			indexedRows++
		}
	}
	if indexedRows > MaxRedactRows {
		return nil, 0, 0, ErrRedactTooManyRows
	}
	for gi, g := range groups {
		if budget > 0 && gi > 0 && time.Since(start) > budget {
			// Out of time: the rest is left whole for another call.
			for _, rest := range groups[gi:] {
				deferred += len(rest.cols)
			}
			break
		}
		t := g.table
		keys := redactKeys[t.Table]
		parts := strings.Split(g.row, "/")
		var where []string
		keyArgs := make([]any, len(keys))
		for i, k := range keys {
			where = append(where, "t."+k+" = ?")
			keyArgs[i] = parts[i] // a text parameter is compared as the column's number when it has one
		}
		whereSQL := strings.Join(where, " AND ")

		// Read the chosen columns of the row, decide each new value in Go, then write the changed ones.
		sel := make([]string, len(g.cols))
		vals := make([]sql.NullString, len(g.cols))
		scan := make([]any, len(g.cols))
		for i, c := range g.cols {
			sel[i] = "t." + c
			scan[i] = &vals[i]
		}
		err := q.QueryRowContext(ctx, fmt.Sprintf(`SELECT %s FROM %s t WHERE %s`,
			strings.Join(sel, ", "), t.Table, whereSQL), keyArgs...).Scan(scan...)
		if errors.Is(err, sql.ErrNoRows) {
			skipped += len(g.cols)
			continue
		}
		if err != nil {
			return nil, 0, 0, fmt.Errorf("store: apply redact in %s: %w", t.Table, err)
		}
		var sets []string
		var setArgs []any
		var done []RedactField
		for i, c := range g.cols {
			nv, hit, err := redactedValue(t, c, vals[i], text)
			if err != nil {
				return nil, 0, 0, &RedactFieldError{Field: RedactField{Table: t.Table, Row: g.row, Column: c}, Err: err}
			}
			if !hit {
				skipped++
				continue
			}
			sets = append(sets, c+" = ?")
			setArgs = append(setArgs, nv)
			done = append(done, RedactField{Table: t.Table, Row: g.row, Column: c})
		}
		if len(sets) == 0 {
			continue
		}
		if _, err := q.ExecContext(ctx, fmt.Sprintf(`UPDATE %s AS t SET %s WHERE %s`,
			t.Table, strings.Join(sets, ", "), whereSQL), append(setArgs, keyArgs...)...); err != nil {
			return nil, 0, 0, fmt.Errorf("store: apply redact in %s: %w", t.Table, err)
		}
		changed = append(changed, done...)
	}
	return changed, skipped, deferred, nil
}

// redactedValue decides the new value of one field. hit is false when the field does not hold the
// text (it is left alone). For a plain column the new value is the old with the text replaced; for a
// WholeValue table it is the marker; for a JSON column holding valid JSON it is the JSON with the text
// replaced inside its strings and keys. It returns ErrRedactLeftText when the new value still holds
// the text, and ErrRedactCrossesJSON when the text sits in the syntax of a JSON value, where
// replacing it would break the value. No error holds the text.
func redactedValue(t redactTable, column string, old sql.NullString, text string) (nv string, hit bool, err error) {
	if !old.Valid {
		return "", false, nil
	}
	// Every form of the text is replaced (see redactForms), so a value stored with CRLF breaks, LF breaks
	// or lone CR breaks is redacted whichever the admin typed.
	forms := redactForms(text)
	if t.isJSON(column) {
		if _, valid := decodeJSON(old.String); valid {
			raw, decoded := holdsAny(old.String, forms), decodedHoldsAny(old.String, forms)
			switch {
			case !raw && !decoded:
				return "", false, nil
			case !decoded:
				return "", false, ErrRedactCrossesJSON
			}
			// One rewrite for all the forms: each string or key is replaced in a single pass over its
			// original text, so no form is matched inside a marker another form wrote.
			rewrite := replaceInJSON
			if hasDuplicateKeys(old.String) {
				rewrite = replaceInJSONTokens // keeps both of a key written twice, in order
			}
			nv, ok := rewrite(old.String, forms)
			if !ok {
				return "", false, ErrRedactCrossesJSON
			}
			if decodedHoldsAny(nv, forms) {
				return "", false, ErrRedactLeftText
			}
			if holdsAny(nv, forms) {
				return "", false, ErrRedactCrossesJSON
			}
			return nv, true, nil
		}
	}
	if !holdsAny(old.String, forms) {
		return "", false, nil
	}
	// One pass over the original value (see redactReplacer), not one pass per form.
	nv = redactReplacer(forms).Replace(old.String)
	if t.WholeValue {
		nv = RedactMarker
	}
	if holdsAny(nv, forms) {
		return "", false, ErrRedactLeftText
	}
	return nv, true, nil
}

// ErrRedactCrossesJSON is returned by ApplyRedact when the text, in a JSON column, is not inside one
// string, key or scalar of the JSON: it spans the structure (a quote, a colon, a brace), so replacing
// it would leave invalid JSON, which the reads of the column cannot return. Nothing is written; the
// admin redacts the part of the text that sits inside one value.
var ErrRedactCrossesJSON = fmt.Errorf("store: the text sits in the structure of a JSON value")

// RedactFieldError is an ApplyRedact refusal that names the field it stopped at: Field is the table,
// the row reference and the column (never the text, and never a value), and Err is one of
// ErrRedactLeftText or ErrRedactCrossesJSON. errors.Is sees Err.
type RedactFieldError struct {
	Field RedactField
	Err   error
}

// Error gives Err's message: the field is for the caller to show, so the message stays free of it.
func (e *RedactFieldError) Error() string { return e.Err.Error() }

// Unwrap returns Err.
func (e *RedactFieldError) Unwrap() error { return e.Err }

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
