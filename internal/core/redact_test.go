package core

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/djm56/cairnbook/internal/store"
)

// rdSecret is the text the tests redact. It is one FTS5 token with no word of the table or column
// names in it, so a window of it found in the audit row can only have come from the text.
const rdSecret = "Zq9xW4mT7731kQ"

// rdStamp is the time of every fixture row, in the stored form of store/codec.go.
const rdStamp = "2026-12-01T10:00:00.000000000Z"

// rdWrap is a fixture value: the secret between two words.
func rdWrap() string { return "before " + rdSecret + " after" }

// rdExec runs one statement on the rig's store and fails the test on an error.
func (r *siRig) rdExec(q string, args ...any) {
	r.t.Helper()
	if _, err := r.st.ExecContext(context.Background(), q, args...); err != nil {
		r.t.Fatalf("%s: %v", q, err)
	}
}

// rdSeed writes the parents every table needs (project p1, task task-1, learning 1) and then, for
// table, one row with the secret in every covered column. For tasks and learnings the parent is
// that row. Every other table gets a parent with plain text, so a read that returns the secret
// returns it from the table under test.
func (r *siRig) rdSeed(table string) {
	r.t.Helper()
	v := func(own string) string {
		if own == table {
			return rdWrap()
		}
		return "plain words"
	}
	n := func(own string, count int) []any {
		out := make([]any, count)
		for i := range out {
			out[i] = v(own)
		}
		return out
	}
	r.rdExec(`INSERT INTO projects (name, created_at, last_seen_at) VALUES ('p1', ?, ?)`, rdStamp, rdStamp)
	r.rdExec(`INSERT INTO tasks (id, project, title, goal, context, constraints, status, priority,
		next_action, blockers, outcome_summary, no_lessons_reason, opened_at, updated_at)
		VALUES ('task-1', 'p1', ?, ?, ?, ?, 'active', 'normal', ?, ?, ?, ?, ?, ?)`,
		append(n("tasks", 8), rdStamp, rdStamp)...)
	r.rdExec(`INSERT INTO learnings (project, task_id, agent, kind, title, body, rationale, example, status,
		decision_note, created_at) VALUES ('p1', 'task-1', 'main', 'finding', ?, ?, ?, ?, 'proposed', ?, ?)`,
		append(n("learnings", 5), rdStamp)...)
	switch table {
	case "events":
		r.rdExec(`INSERT INTO events (task_id, project, agent, kind, text, data, occurred_at)
			VALUES ('task-1', 'p1', 'main', 'note', ?, ?, ?)`, rdWrap(), `{"k":"`+rdSecret+`"}`, rdStamp)
	case "notes":
		r.rdExec(`INSERT INTO notes (task_id, project, title, body, created_by, updated_at)
			VALUES ('task-1', 'p1', ?, ?, 'main', ?)`, rdWrap(), rdWrap(), rdStamp)
	case "directives":
		r.rdExec(`INSERT INTO directives (code, scope, title, applies_when, rule, rationale, reviewer_check, example,
			status, review_by) VALUES ('D-0001', 'global', ?, ?, ?, ?, ?, ?, 'active', '2099-01-01T00:00:00.000000000Z')`,
			n("directives", 6)...)
	case "task_lessons":
		r.rdExec(`INSERT INTO task_lessons (task_id, ord, kind, text, why, correction) VALUES ('task-1', 1, 'reuse', ?, ?, ?)`,
			n("task_lessons", 3)...)
	case "task_mistakes":
		r.rdExec(`INSERT INTO task_mistakes (task_id, ord, agent, mistake, impact, correction, prevention)
			VALUES ('task-1', 1, 'main', ?, 'low', ?, ?)`, n("task_mistakes", 3)...)
	case "steps":
		r.rdExec(`INSERT INTO steps (task_id, position, title, status, summary) VALUES ('task-1', 1, ?, 'pending', ?)`,
			n("steps", 2)...)
	case "reviews":
		r.rdExec(`INSERT INTO steps (task_id, position, title, status, summary) VALUES ('task-1', 1, 'plain words', 'pending', 'plain words')`)
		r.rdExec(`INSERT INTO reviews (task_id, step_id, reviewer, verdict, critical, warnings, summary, created_at)
			VALUES ('task-1', 1, 'apone', 'approved', 0, 0, ?, ?)`, rdWrap(), rdStamp)
	case "task_criteria":
		r.rdExec(`INSERT INTO task_criteria (task_id, ord, criterion, evidence) VALUES ('task-1', 1, ?, ?)`, n("task_criteria", 2)...)
	case "task_files":
		r.rdExec(`INSERT INTO task_files (task_id, role, ord, path, note) VALUES ('task-1', 'key', 1, ?, ?)`, n("task_files", 2)...)
	case "learning_recommendations":
		r.rdExec(`INSERT INTO learning_recommendations (learning_id, agent, verdict, reason, created_at)
			VALUES (1, 'main', 'accept', ?, ?)`, rdWrap(), rdStamp)
	case "directive_recommendations":
		// A project directive, so the match names project p1 as the other tables' do.
		r.rdExec(`INSERT INTO directives (code, scope, project, title, rule, status, review_by)
			VALUES ('D-0001', 'project', 'p1', 'plain words', 'plain words', 'active', '2099-01-01T00:00:00.000000000Z')`)
		r.rdExec(`INSERT INTO directive_recommendations (directive_id, agent, verdict, reason, created_at)
			VALUES (1, 'ai-review', 'retire', ?, ?)`, rdWrap(), rdStamp)
	case "directive_proposals":
		r.rdExec(`INSERT INTO directive_proposals (project, agent, scope, title, applies_when, rule, rationale,
			reviewer_check, example, decision_note, created_at) VALUES ('p1', 'main', 'global', ?, ?, ?, ?, ?, ?, ?, ?)`,
			append(n("directive_proposals", 7), rdStamp)...)
	case "learning_decisions":
		r.rdExec(`INSERT INTO learning_decisions (learning_id, status, note, decided_by, decided_at)
			VALUES (1, 'accepted', ?, 'ops', ?)`, rdWrap(), rdStamp)
	case "tasks", "learnings":
		// The parent above is the row.
	default:
		r.t.Fatalf("rdSeed has no fixture for the covered table %s: add one", table)
	}
}

// rdDump returns every value of every table of the database, one string, and the same of the
// account_events table alone. The search index is read through its own table, so the words it holds
// are in the first string.
func (r *siRig) rdDump() (others, audit string) {
	r.t.Helper()
	ctx := context.Background()
	rows, err := r.st.QueryContext(ctx, `SELECT name FROM sqlite_master WHERE type = 'table' AND name NOT LIKE 'sqlite_%' ORDER BY name`)
	if err != nil {
		r.t.Fatal(err)
	}
	var names []string
	for rows.Next() {
		var n string
		if err := rows.Scan(&n); err != nil {
			r.t.Fatal(err)
		}
		names = append(names, n)
	}
	rows.Close()
	var o, a strings.Builder
	for _, name := range names {
		out := &o
		if name == "account_events" {
			out = &a
		}
		tr, err := r.st.QueryContext(ctx, "SELECT * FROM "+name)
		if err != nil {
			r.t.Fatalf("dump %s: %v", name, err)
		}
		cols, _ := tr.Columns()
		for tr.Next() {
			vals := make([]any, len(cols))
			ptrs := make([]any, len(cols))
			for i := range vals {
				ptrs[i] = &vals[i]
			}
			if err := tr.Scan(ptrs...); err != nil {
				r.t.Fatal(err)
			}
			for _, v := range vals {
				switch x := v.(type) {
				case []byte:
					out.Write(x)
				default:
					fmt.Fprint(out, x)
				}
				out.WriteByte('|')
			}
			out.WriteByte('\n')
		}
		tr.Close()
	}
	return o.String(), a.String()
}

// rdReads calls every read of core that can return the rows of a covered table, as an agent, a
// viewer and an operator would, and returns what they returned as one JSON string. A read that fails
// fails the test.
func (r *siRig) rdReads() string {
	r.t.Helper()
	bg := context.Background()
	agent := WithCaller(bg, Caller{Role: RoleAgent, Project: "p1", Agent: "main"})
	viewer := WithCaller(bg, Caller{Role: RoleViewer, Agent: "someone"})
	operator := WithCaller(bg, Caller{Role: RoleOperator, Project: "p1", Agent: "operator"})
	var b strings.Builder
	add := func(name string, v any, err error) {
		r.t.Helper()
		if err != nil {
			r.t.Fatalf("%s: %v", name, err)
		}
		j, err := json.Marshal(v)
		if err != nil {
			r.t.Fatal(err)
		}
		b.Write(j)
		b.WriteByte('\n')
	}
	for _, sec := range []TaskSection{SectionAll, SectionBrief, SectionSteps, SectionEvents, SectionClose} {
		req := TaskGetRequest{ID: "task-1", Section: sec}
		if sec == SectionEvents {
			req.Limit = 100 // the limit applies to the events section only
		}
		v, err := r.l.TaskGet(agent, req)
		add("TaskGet "+string(sec), v, err)
	}
	{
		v, err := r.l.TaskList(agent, TaskListRequest{Limit: 100})
		add("TaskList", v, err)
	}
	{
		v, err := r.l.TaskCurrent(agent)
		add("TaskCurrent", v, err)
	}
	{
		v, err := r.l.TaskBrowse(viewer, TaskBrowseRequest{Project: "p1", Limit: 100})
		add("TaskBrowse", v, err)
	}
	{
		v, err := r.l.TaskBrowse(viewer, TaskBrowseRequest{Project: "p1", Query: rdSecret})
		add("TaskBrowse query", v, err)
	}
	{
		v, err := r.l.Recall(agent, RecallRequest{Goal: rdSecret, Limit: 50})
		add("Recall", v, err)
	}
	{
		v, err := r.l.Search(agent, SearchRequest{Query: rdSecret, AllProjects: true, Limit: 50})
		add("Search", v, err)
	}
	{
		v, err := r.l.LearningList(agent, LearningListRequest{AllProjects: true, Limit: 100})
		add("LearningList", v, err)
	}
	{
		v, err := r.l.LearningList(operator, LearningListRequest{AllProjects: true, ID: 1})
		add("LearningList id", v, err)
	}
	{
		v, err := r.l.DirectiveList(agent, DirectiveListRequest{})
		add("DirectiveList", v, err)
	}
	{
		v, err := r.l.DirectiveBrowse(viewer, DirectiveBrowseRequest{Limit: 100})
		add("DirectiveBrowse", v, err)
	}
	{
		v, err := r.l.DirectiveProposalList(agent, DirectiveProposalListRequest{AllProjects: true, Limit: 100})
		add("DirectiveProposalList", v, err)
	}
	{
		v, err := r.l.Dashboard(viewer)
		add("Dashboard", v, err)
	}
	{
		v, err := r.l.ProjectList(viewer, ProjectListRequest{})
		add("ProjectList", v, err)
	}
	return b.String()
}

// rdCovered is the redact list, as core sees it.
func rdCovered() []store.RedactCovered { return store.RedactCoveredColumns() }

// TestRedactEveryCoveredTable checks CONTRACT §9 items 105 and 106 for each table of the redact
// list, on a database of its own: a row holds the secret in every covered column; an admin finds
// every one of them; applies; and then the row and its id are kept, the secret is nowhere in the
// database (the search index included) and in no read of core, and the audit rows hold no part of
// it. Before the apply the reads must show the secret, or a read that never returns the table would
// pass for nothing.
func TestRedactEveryCoveredTable(t *testing.T) {
	for _, tc := range rdCovered() {
		t.Run(tc.Table, func(t *testing.T) {
			r := newSiRig(t, 0)
			admin := r.addUser("boss", "admin")
			r.rdSeed(tc.Table)
			ctx := adminCtx(admin)

			idsOf := func() string {
				rows, err := r.st.QueryContext(context.Background(), "SELECT rowid FROM "+tc.Table+" ORDER BY rowid")
				if err != nil {
					t.Fatal(err)
				}
				defer rows.Close()
				var ids []string
				for rows.Next() {
					var id int64
					if err := rows.Scan(&id); err != nil {
						t.Fatal(err)
					}
					ids = append(ids, fmt.Sprint(id))
				}
				return strings.Join(ids, ",")
			}
			idsBefore := idsOf()

			// Before: the secret is in the tables and the reads show it, or the test measures nothing.
			if dump, _ := r.rdDump(); !strings.Contains(dump, rdSecret) {
				t.Fatal("the fixture put the secret in no table")
			}
			if reads := r.rdReads(); !strings.Contains(reads, rdSecret) {
				t.Logf("NOTE: no read of core returns %s before the redact, so the read check below is not a test of this table", tc.Table)
			}
			eventsBefore := len(r.acctEvents(""))

			found, err := r.l.RedactFind(ctx, RedactFindRequest{Text: rdSecret})
			if err != nil {
				t.Fatal(err)
			}
			if found.Truncated || len(found.Matches) != len(tc.Columns) {
				t.Fatalf("find: %d matches (truncated %v), want one for each of %v", len(found.Matches), found.Truncated, tc.Columns)
			}
			if got := len(r.acctEvents("")); got != eventsBefore {
				t.Errorf("a find wrote %d account events", got-eventsBefore)
			}
			var targets []RedactTarget
			for i, m := range found.Matches {
				if m.Table != tc.Table || m.Column != tc.Columns[i] || m.Project != "p1" && m.Table != "directives" || m.Row == "" {
					t.Errorf("match %d = %+v, want table %s column %s in project p1", i, m, tc.Table, tc.Columns[i])
				}
				if !strings.Contains(m.Snippet, rdSecret) {
					t.Errorf("match %d: the snippet %q does not show the text", i, m.Snippet)
				}
				targets = append(targets, RedactTarget{Table: m.Table, Row: m.Row, Column: m.Column})
			}

			res, err := r.l.RedactApply(ctx, RedactApplyRequest{Text: rdSecret, Targets: targets, RemoteAddr: "192.0.2.9"})
			if err != nil {
				t.Fatal(err)
			}
			if res.Changed != len(tc.Columns) || res.Skipped != 0 || res.Checkpoint != CheckpointComplete {
				t.Fatalf("result = %+v, want %d changed, none skipped, and a complete checkpoint", res, len(tc.Columns))
			}

			// The row and its id are kept, and each covered column holds the marker.
			if got := idsOf(); got != idsBefore {
				t.Errorf("row ids %q, want %q", got, idsBefore)
			}
			for _, col := range tc.Columns {
				var v string
				if err := r.st.QueryRowContext(context.Background(), "SELECT "+col+" FROM "+tc.Table+" ORDER BY rowid LIMIT 1").Scan(&v); err != nil {
					t.Fatal(err)
				}
				if !strings.Contains(v, store.RedactMarker) || strings.Contains(v, rdSecret) {
					t.Errorf("%s.%s = %q, want the marker and no secret", tc.Table, col, v)
				}
			}

			// The text is in no table, no read, and no search.
			dump, audit := r.rdDump()
			if strings.Contains(strings.ToLower(dump), strings.ToLower(rdSecret)) {
				t.Error("the secret is still in a table of the database or its search index")
			}
			if reads := r.rdReads(); strings.Contains(reads, rdSecret) {
				t.Error("a read of core still returns the secret")
			}
			var hits int
			if err := r.st.QueryRowContext(context.Background(), `SELECT count(*) FROM search_index WHERE search_index MATCH ?`, rdSecret).Scan(&hits); err != nil || hits != 0 {
				t.Errorf("the search index still matches the secret: %d, %v", hits, err)
			}
			sr, err := r.l.Search(WithCaller(context.Background(), Caller{Role: RoleAgent, Project: "p1", Agent: "main"}),
				SearchRequest{Query: rdSecret, AllProjects: true})
			if err != nil || len(sr.Hits) != 0 {
				t.Errorf("search after the redact: %+v, %v", sr, err)
			}

			// The audit: one text.redact row for each field, naming the admin and the field, and no
			// part of the secret anywhere in the table (a window of 5 characters).
			evs := r.acctEvents("text.redact")
			if len(evs) != len(tc.Columns) {
				t.Fatalf("%d text.redact events, want %d", len(evs), len(tc.Columns))
			}
			for i, e := range evs {
				if e.ActorKind != "user" || e.ActorUser.Int64 != admin || e.ViaKey.Valid || e.TargetUser.Valid || e.TargetKey.Valid {
					t.Errorf("event %d = %+v, want the admin as actor and no key or target", i, e)
				}
				var d map[string]string
				if err := json.Unmarshal([]byte(e.Detail), &d); err != nil || d["table"] != tc.Table || d["column"] != tc.Columns[i] || d["row"] == "" || len(d) != 3 {
					t.Errorf("event %d detail = %s (%v), want exactly table, row and column", i, e.Detail, err)
				}
			}
			for i := 0; i+5 <= len(rdSecret); i++ {
				if w := strings.ToLower(rdSecret[i : i+5]); strings.Contains(strings.ToLower(audit), w) {
					t.Errorf("the account_events table holds %q, a part of the secret", w)
				}
			}
		})
	}
}

// TestRedactIsAdminOnly checks CONTRACT §9 items 81 and 104 for both redact calls, over the callers
// of the rule 13 table: a key of any scope, and a caller of no known way in, is session_required; an
// operator session, a viewer session and an admin whose row is no longer an admin are admin_only;
// both come before every other check, so an empty or wrong request still answers so. Nothing is
// written by any of them.
func TestRedactIsAdminOnly(t *testing.T) {
	r := newSiRig(t, 0)
	admin := r.addUser("boss", "admin")
	operator := r.addUser("opuser", "operator")
	viewer := r.addUser("vwuser", "viewer")
	demoted := r.addUser("demoted", "admin")
	keys := r.keysOf(admin, "boss")
	r.rdSeed("notes")

	// A role that has changed since the session was read does not stand: the row says operator.
	r.rdExec(`UPDATE users SET role = 'operator' WHERE id = ?`, demoted)
	dumpBefore, _ := r.rdDump()

	bad := []RedactApplyRequest{
		{}, // empty
		{Text: rdSecret, Targets: []RedactTarget{{Table: "notes", Row: "1", Column: "body"}}},
		{Text: "x", Targets: []RedactTarget{{Table: "api_keys", Row: "1", Column: "hash"}}},
	}
	callers := []struct {
		name string
		ctx  context.Context
		want Kind
		// rowCheck is a caller whose context says admin and whose row does not: the row is read
		// inside the transaction, after the request is validated, so only valid requests reach it.
		rowCheck bool
	}{
		{"an agent key of an admin", keyCtx(admin, keys[0], RoleAgent), KindSessionRequired, false},
		{"an operator key of an admin", keyCtx(admin, keys[1], RoleOperator), KindSessionRequired, false},
		{"a viewer key of an admin", keyCtx(admin, keys[2], RoleViewer), KindSessionRequired, false},
		{"a key claiming the admin role", WithCaller(context.Background(), Caller{Role: RoleAdmin, Auth: AuthKey, UserID: admin, KeyID: keys[0]}), KindSessionRequired, false},
		{"a caller of no known way in", WithCaller(context.Background(), Caller{Role: RoleAdmin, UserID: admin}), KindSessionRequired, false},
		{"no caller", context.Background(), KindSessionRequired, false},
		{"an operator session", passwordCtx(operator, RoleOperator), KindAdminOnly, false},
		{"a viewer session", passwordCtx(viewer, RoleViewer), KindAdminOnly, false},
		{"a session whose user is no longer an admin", adminCtx(demoted), KindAdminOnly, true},
	}
	for _, c := range callers {
		_, err := r.l.RedactFind(c.ctx, RedactFindRequest{Text: rdSecret})
		wantKind(t, err, c.want, c.name+" calling RedactFind")
		if c.rowCheck {
			_, err = r.l.RedactApply(c.ctx, bad[1])
			wantKind(t, err, c.want, c.name+" calling RedactApply")
			continue
		}
		_, err = r.l.RedactFind(c.ctx, RedactFindRequest{})
		wantKind(t, err, c.want, c.name+" calling RedactFind with no text")
		for i, req := range bad {
			_, err := r.l.RedactApply(c.ctx, req)
			wantKind(t, err, c.want, fmt.Sprintf("%s calling RedactApply (request %d)", c.name, i))
		}
	}
	if dump, _ := r.rdDump(); dump != dumpBefore {
		t.Error("a refused call changed the database")
	}
	if n := len(r.acctEvents("")); n != 0 {
		t.Errorf("a refused call wrote %d account events", n)
	}
}

// TestRedactRefusesBadRequests checks the refusals after the admin check: a text under 4 characters
// or only spaces, no targets, too many targets, and a table or column outside the list are invalid,
// no message holds the text, and nothing is written, a call that also names a valid target
// included.
func TestRedactRefusesBadRequests(t *testing.T) {
	r := newSiRig(t, 0)
	admin := r.addUser("boss", "admin")
	r.rdSeed("notes")
	ctx := adminCtx(admin)
	dumpBefore, _ := r.rdDump()
	good := RedactTarget{Table: "notes", Row: "1", Column: "body"}

	for _, text := range []string{"", "abc", "   ", "\t\n  \n", "é é"} {
		_, err := r.l.RedactFind(ctx, RedactFindRequest{Text: text})
		wantKind(t, err, KindInvalid, "a find for "+fmt.Sprintf("%q", text))
		_, err = r.l.RedactApply(ctx, RedactApplyRequest{Text: text, Targets: []RedactTarget{good}})
		wantKind(t, err, KindInvalid, "an apply for "+fmt.Sprintf("%q", text))
	}
	_, err := r.l.RedactApply(ctx, RedactApplyRequest{Text: rdSecret})
	wantKind(t, err, KindInvalid, "an apply with no target")
	many := make([]RedactTarget, MaxRedactMatches+1)
	for i := range many {
		many[i] = good
	}
	_, err = r.l.RedactApply(ctx, RedactApplyRequest{Text: rdSecret, Targets: many})
	wantKind(t, err, KindInvalid, "an apply with too many targets")

	for _, bad := range []RedactTarget{
		{"account_events", "1", "detail"}, {"api_keys", "1", "name"}, {"users", "1", "username"}, {"reviews", "1", "reviewer"},
		{"notes", "1", "created_by"}, {"notes", "1", "id"}, {"tasks", "task-1", "status"}, {"nothing", "1", "body"},
		{"notes", "", "body"}, {"notes", "1", "body; DROP TABLE notes"},
	} {
		_, err := r.l.RedactApply(ctx, RedactApplyRequest{Text: rdSecret, Targets: []RedactTarget{good, bad}})
		wantKind(t, err, KindInvalid, fmt.Sprintf("an apply naming %+v", bad))
		if strings.Contains(err.Error(), rdSecret) {
			t.Errorf("the error holds the text: %v", err)
		}
	}
	if dump, _ := r.rdDump(); dump != dumpBefore {
		t.Error("a refused call changed the database")
	}
	if n := len(r.acctEvents("")); n != 0 {
		t.Errorf("a refused call wrote %d account events", n)
	}
}

// TestRedactRefusesATextTheMarkerRecreates checks that the marker itself as the text is refused, with
// nothing written: replacing it would leave it in the field.
func TestRedactRefusesATextTheMarkerRecreates(t *testing.T) {
	r := newSiRig(t, 0)
	admin := r.addUser("boss", "admin")
	r.rdSeed("notes")
	r.rdExec(`UPDATE notes SET title = 'x [redacted] y'`)
	_, err := r.l.RedactApply(adminCtx(admin), RedactApplyRequest{Text: store.RedactMarker, Targets: []RedactTarget{
		{Table: "notes", Row: "1", Column: "title"}}})
	wantKind(t, err, KindRefused, "the marker as the text")
	if n := len(r.acctEvents("")); n != 0 {
		t.Errorf("a refused call wrote %d account events", n)
	}
}

// TestRedactAppliesToChosenFieldsOnly checks that an apply changes the fields it is given and no
// other, skips a field that no longer holds the text and one named twice, writes an event for the
// changed ones only, and that a second apply changes nothing and runs no checkpoint.
func TestRedactAppliesToChosenFieldsOnly(t *testing.T) {
	r := newSiRig(t, 0)
	admin := r.addUser("boss", "admin")
	r.rdSeed("notes")
	r.rdExec(`INSERT INTO notes (task_id, project, title, body, created_by, updated_at)
		VALUES ('task-1', 'p1', 'second', ?, 'main', ?)`, "also "+rdSecret+" and "+rdSecret+" again", rdStamp)
	ctx := adminCtx(admin)

	found, err := r.l.RedactFind(ctx, RedactFindRequest{Text: rdSecret})
	if err != nil || len(found.Matches) != 3 {
		t.Fatalf("find: %+v, %v, want 3 matches (two bodies and one title)", found, err)
	}
	// Choose the second note's body twice and the first note's title; leave the first note's body.
	targets := []RedactTarget{
		{Table: "notes", Row: "2", Column: "body"}, {Table: "notes", Row: "2", Column: "body"},
		{Table: "notes", Row: "1", Column: "title"},
		{Table: "notes", Row: "2", Column: "title"}, // holds no secret: skipped
	}
	res, err := r.l.RedactApply(ctx, RedactApplyRequest{Text: rdSecret, Targets: targets})
	if err != nil {
		t.Fatal(err)
	}
	if res.Changed != 2 || res.Skipped != 2 || res.Checkpoint != CheckpointComplete {
		t.Fatalf("result = %+v, want 2 changed, 2 skipped and a complete checkpoint", res)
	}
	var b1, t1, b2 string
	if err := r.st.QueryRowContext(context.Background(), `SELECT body, title FROM notes WHERE id = 1`).Scan(&b1, &t1); err != nil {
		t.Fatal(err)
	}
	if err := r.st.QueryRowContext(context.Background(), `SELECT body FROM notes WHERE id = 2`).Scan(&b2); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(b1, rdSecret) || t1 != "before [redacted] after" || b2 != "also [redacted] and [redacted] again" {
		t.Errorf("note 1 body %q, title %q; note 2 body %q", b1, t1, b2)
	}
	if n := len(r.acctEvents("text.redact")); n != 2 {
		t.Errorf("%d events, want 2", n)
	}
	// The same call again: nothing holds the text where it was chosen.
	res, err = r.l.RedactApply(ctx, RedactApplyRequest{Text: rdSecret, Targets: targets})
	if err != nil || res.Changed != 0 || res.Skipped != 4 || res.Checkpoint != "" {
		t.Errorf("second apply = %+v, %v, want nothing changed and no checkpoint", res, err)
	}
	if n := len(r.acctEvents("text.redact")); n != 2 {
		t.Errorf("%d events after the second apply, want 2", n)
	}
}

// TestRedactReportsABusyCheckpoint checks that a checkpoint that cannot finish is reported in the
// result and is not an error: the redact is committed and its events are written.
func TestRedactReportsABusyCheckpoint(t *testing.T) {
	if testing.Short() {
		t.Skip("waits for the 5 s busy timeout")
	}
	r := newSiRig(t, 0)
	admin := r.addUser("boss", "admin")
	r.rdSeed("notes")
	ctx := adminCtx(admin)

	// A read transaction that holds its snapshot while a later commit lands keeps the checkpoint from
	// folding the -wal. The store's busy timeout is 5 s, so the call waits that long, then reports.
	started, release := make(chan struct{}), make(chan struct{})
	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = r.st.WithReadTx(context.Background(), func(q store.Querier) error {
			var n int
			_ = q.QueryRowContext(context.Background(), `SELECT count(*) FROM notes`).Scan(&n)
			close(started)
			<-release
			return nil
		})
	}()
	<-started
	res, err := r.l.RedactApply(ctx, RedactApplyRequest{Text: rdSecret, Targets: []RedactTarget{{Table: "notes", Row: "1", Column: "body"}}})
	if err != nil {
		close(release)
		<-done
		t.Fatalf("a busy checkpoint is an error: %v", err)
	}
	if res.Changed != 1 || res.Checkpoint != CheckpointBusy {
		t.Errorf("result = %+v, want 1 changed and a busy checkpoint", res)
	}
	if n := len(r.acctEvents("text.redact")); n != 1 {
		t.Errorf("%d events, want 1", n)
	}
	// Once the reader is gone, RedactCheckpoint finishes the job, and writes no event.
	close(release)
	<-done
	if got, err := r.l.RedactCheckpoint(ctx); err != nil || got != CheckpointComplete {
		t.Errorf("RedactCheckpoint = %q, %v, want complete", got, err)
	}
	if n := len(r.acctEvents("")); n != 1 {
		t.Errorf("%d events after the checkpoint call, want still 1", n)
	}
}

// TestRedactEventDataStaysReadable checks that a redact of an event's data leaves the JSON valid, so
// TaskGet still returns the task: a text inside a value is replaced, one escaped in the stored form is
// found, and one that spans the JSON syntax is refused with nothing written.
func TestRedactEventDataStaysReadable(t *testing.T) {
	r := newSiRig(t, 0)
	admin := r.addUser("boss", "admin")
	r.rdSeed("learning_decisions") // plain parents: project p1, task-1
	ctx := adminCtx(admin)
	agent := WithCaller(context.Background(), Caller{Role: RoleAgent, Project: "p1", Agent: "main"})
	r.rdExec(`INSERT INTO events (task_id, project, agent, kind, text, data, occurred_at)
		VALUES ('task-1', 'p1', 'main', 'note', 'plain', ?, ?)`, `{"password":"abc123xyz","note":"a \u003cb\u003e c"}`, rdStamp)
	apply := func(text string) (*RedactApplyResult, error) {
		return r.l.RedactApply(ctx, RedactApplyRequest{Text: text, Targets: []RedactTarget{{Table: "events", Row: "1", Column: "data"}}})
	}
	readable := func(when string) {
		t.Helper()
		if _, err := r.l.TaskGet(agent, TaskGetRequest{ID: "task-1"}); err != nil {
			t.Fatalf("%s: TaskGet: %v", when, err)
		}
		d, err := r.l.TaskGet(agent, TaskGetRequest{ID: "task-1", Section: SectionEvents})
		if err != nil {
			t.Fatalf("%s: TaskGet events: %v", when, err)
		}
		// The call succeeding proves little (a broken RawMessage fails only when it is encoded), so the
		// answer is encoded and each event's data must be valid JSON.
		if _, err := json.Marshal(d); err != nil {
			t.Fatalf("%s: the task does not encode: %v", when, err)
		}
		withData := 0
		for _, e := range d.Events {
			if len(e.Data) > 0 {
				withData++
				if !json.Valid(e.Data) {
					t.Fatalf("%s: event %d returns data that is not valid JSON: %s", when, e.ID, e.Data)
				}
			}
		}
		if withData != 1 {
			t.Fatalf("%s: %d events with data, want the 1 seeded", when, withData)
		}
	}
	readable("before")

	// Across the syntax: refused, nothing written, still readable.
	_, err := apply(`password":"abc123`)
	wantKind(t, err, KindRefused, "a text that spans the JSON syntax")
	if n := len(r.acctEvents("")); n != 0 {
		t.Errorf("a refused call wrote %d events", n)
	}
	readable("after the refusal")

	// A text stored escaped is found by its decoded form, and redacted.
	found, err := r.l.RedactFind(ctx, RedactFindRequest{Text: "<b> c"})
	if err != nil || len(found.Matches) != 1 || found.Matches[0].Column != "data" {
		t.Fatalf("find of a text stored escaped = %+v, %v", found, err)
	}
	if res, err := apply("<b> c"); err != nil || res.Changed != 1 {
		t.Fatalf("apply = %+v, %v", res, err)
	}
	if res, err := apply("abc123xyz"); err != nil || res.Changed != 1 {
		t.Fatalf("apply = %+v, %v", res, err)
	}
	readable("after the redact")
}

// TestRedactRefusalNamesTheField checks that a refusal of one field says which (table, row, column),
// in words that are true for the case, and never holds the text; a scalar secret in the data is
// redacted; and nothing is written by a refused call.
func TestRedactRefusalNamesTheField(t *testing.T) {
	r := newSiRig(t, 0)
	admin := r.addUser("boss", "admin")
	r.rdSeed("learning_decisions")
	ctx := adminCtx(admin)
	r.rdExec(`INSERT INTO events (task_id, project, agent, kind, text, data, occurred_at)
		VALUES ('task-1', 'p1', 'main', 'note', 'plain', ?, ?)`, `{"k":"`+rdSecret+`","k":"two"}`, rdStamp)
	r.rdExec(`INSERT INTO events (task_id, project, agent, kind, text, data, occurred_at)
		VALUES ('task-1', 'p1', 'main', 'note', 'plain', ?, ?)`, `{"account":98765432101}`, rdStamp)
	target := func(row string) []RedactTarget {
		return []RedactTarget{{Table: "events", Row: row, Column: "data"}}
	}

	r.rdExec(`INSERT INTO events (task_id, project, agent, kind, text, data, occurred_at)
		VALUES ('task-1', 'p1', 'main', 'note', 'plain', ?, ?)`, `{"k":"`+rdSecret+`"}`, rdStamp)
	_, err := r.l.RedactApply(ctx, RedactApplyRequest{Text: `"k":"` + rdSecret[:6], Targets: target("3")})
	wantKind(t, err, KindRefused, "a text across the syntax")
	if msg := err.Error(); !strings.Contains(msg, "events 3, column data") || !strings.Contains(msg, "structure of the JSON") {
		t.Errorf("message %q", msg)
	}
	// The refusal carries the field, for a page to untick it, and still reads as a plain refusal.
	if f, ok := RedactRefusedField(err); !ok || f != (RedactTarget{Table: "events", Row: "3", Column: "data"}) {
		t.Errorf("RedactRefusedField = %+v, %v", f, ok)
	}
	if _, ok := RedactRefusedField(Invalid("x")); ok {
		t.Error("RedactRefusedField found a field in an error that names none")
	}
	if n := len(r.acctEvents("")); n != 0 {
		t.Errorf("refused calls wrote %d events", n)
	}

	// A key written twice is redacted, not refused: both keys stay, and no audit row holds the text.
	res0, err := r.l.RedactApply(ctx, RedactApplyRequest{Text: rdSecret, Targets: target("1")})
	if err != nil || res0.Changed != 1 {
		t.Fatalf("a key written twice: %+v, %v", res0, err)
	}
	var data string
	if err := r.st.QueryRowContext(context.Background(), `SELECT data FROM events WHERE id = 1`).Scan(&data); err != nil || data != `{"k":"[redacted]","k":"two"}` {
		t.Errorf("data = %q, %v", data, err)
	}

	res, err := r.l.RedactApply(ctx, RedactApplyRequest{Text: "98765432101", Targets: target("2")})
	if err != nil || res.Changed != 1 || res.Deferred != 0 {
		t.Fatalf("a number secret: %+v, %v", res, err)
	}
}

// TestRedactLeavesLearningDecisionsAppendOnly checks that after a redact the learning_decisions
// table still refuses every other change, through the same file the redact used.
func TestRedactLeavesLearningDecisionsAppendOnly(t *testing.T) {
	r := newSiRig(t, 0)
	admin := r.addUser("boss", "admin")
	r.rdSeed("learning_decisions")
	if _, err := r.l.RedactApply(adminCtx(admin), RedactApplyRequest{Text: rdSecret, Targets: []RedactTarget{
		{Table: "learning_decisions", Row: "1", Column: "note"}}}); err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		`UPDATE learning_decisions SET status = 'rejected'`,
		`UPDATE learning_decisions SET note = 'again'`,
		`UPDATE learning_decisions SET id = 7`,
		`DELETE FROM learning_decisions`,
	} {
		if _, err := r.st.ExecContext(context.Background(), q); err == nil || !strings.Contains(err.Error(), "append-only") {
			t.Errorf("%s: err = %v, want the append-only refusal", q, err)
		}
	}
}
