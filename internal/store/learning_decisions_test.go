package store

import (
	"context"
	"database/sql"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

// TestMigration0010BackfillsDecisionHistory upgrades a database at version 9 that holds learnings
// in each state, and checks the history that schema v10 writes (#320). Every learning with a
// decision on record gets one backfilled row taken from its columns, a proposed one that carries a
// decision is a deferral, and a learning never decided gets none. A learning ratified with
// from_learning gets two rows, accepted then applied, since its columns still describe the
// acceptance. So does an accepted learning that a directive proposal applied later, whose first row
// is marked inferred; one decided again after that ratification, or applied after the ratification of
// a directive it was the source of, keeps its one row.
func TestMigration0010BackfillsDecisionHistory(t *testing.T) {
	ctx := context.Background()
	list, err := loadMigrations(migrationFiles)
	if err != nil {
		t.Fatalf("loadMigrations: %v", err)
	}
	if len(list) != 10 {
		t.Fatalf("migrations = %d, want 10: this test upgrades from version 9", len(list))
	}
	db, err := sql.Open("sqlite", filepath.Join(t.TempDir(), "cairnbook.db")+"?"+dsnOptions)
	if err != nil {
		t.Fatalf("sql.Open: %v", err)
	}
	defer db.Close()

	if err := migrate(db, list[:9]); err != nil {
		t.Fatalf("migrate to v9: %v", err)
	}
	const stamp = "2026-12-01T10:00:00.000000000Z"
	for _, q := range []string{
		`INSERT INTO projects (name, created_at, last_seen_at) VALUES ('acme-api', '` + stamp + `', '` + stamp + `')`,
		// 1: never decided.
		`INSERT INTO learnings (project, agent, kind, title, body, status, created_at)
			VALUES ('acme-api', 'main', 'finding', 'never', 'b', 'proposed', '` + stamp + `')`,
		// 2: accepted with a note.
		`INSERT INTO learnings (project, agent, kind, title, body, status, decided_by, decided_at, decision_note, created_at)
			VALUES ('acme-api', 'main', 'finding', 'accepted', 'b', 'accepted', 'ops', '2026-12-03T10:00:00.000000000Z', 'good', '` + stamp + `')`,
		// 3: superseded by 2.
		`INSERT INTO learnings (project, agent, kind, title, body, status, superseded_by, decided_by, decided_at, created_at)
			VALUES ('acme-api', 'main', 'finding', 'superseded', 'b', 'superseded', 2, 'ops', '2026-12-02T10:00:00.000000000Z', '` + stamp + `')`,
		// 4: proposed and deferred.
		`INSERT INTO learnings (project, agent, kind, title, body, status, decided_by, decided_at, decision_note, deferred_until, created_at)
			VALUES ('acme-api', 'main', 'finding', 'deferred', 'b', 'proposed', 'ops', '2026-12-04T10:00:00.000000000Z', 'later', '2027-01-01T00:00:00.000000000Z', '` + stamp + `')`,
		// 5: decided, with no name on record.
		`INSERT INTO learnings (project, agent, kind, title, body, status, decided_at, created_at)
			VALUES ('acme-api', 'main', 'finding', 'nameless', 'b', 'retired', '2026-12-05T10:00:00.000000000Z', '` + stamp + `')`,
		// 6: accepted, then ratified with from_learning: status applied, the columns still the
		// acceptance, and a directive that names it as source_learning.
		`INSERT INTO learnings (project, agent, kind, title, body, status, decided_by, decided_at, decision_note, created_at)
			VALUES ('acme-api', 'main', 'finding', 'from learning', 'b', 'applied', 'acceptor', '2026-12-06T10:00:00.000000000Z', 'worth keeping', '` + stamp + `')`,
		// 7: applied directly by learning_decide: no directive has it as source.
		`INSERT INTO learnings (project, agent, kind, title, body, status, decided_by, decided_at, decision_note, created_at)
			VALUES ('acme-api', 'main', 'finding', 'applied directly', 'b', 'applied', 'ops', '2026-12-08T10:00:00.000000000Z', 'done by hand', '` + stamp + `')`,
		// 8: proposed, then applied by ratifying a directive proposal, which rewrote its columns.
		`INSERT INTO learnings (project, agent, kind, title, body, status, decided_by, decided_at, decision_note, created_at)
			VALUES ('acme-api', 'main', 'finding', 'from proposal', 'b', 'applied', 'ratifier', '2026-12-09T10:00:00.000000000Z', 'Applied in D-0002, ratified from directive proposal 1.', '` + stamp + `')`,
		`INSERT INTO directive_proposals (project, agent, scope, title, rule, evidence_learnings, status, created_at)
			VALUES ('acme-api', 'main', 'global', 'p', 'r', '[8]', 'ratified', '` + stamp + `')`,
		`INSERT INTO directives (code, scope, title, rule, status, source_learning, ratified_by, ratified_at, review_by)
			VALUES ('D-0001', 'global', 'a', 'r', 'active', 6, 'ratifier', '2026-12-07T10:00:00.000000000Z', '2027-03-01T00:00:00.000000000Z')`,
		`INSERT INTO directives (code, scope, title, rule, status, source_proposal, ratified_by, ratified_at, review_by)
			VALUES ('D-0002', 'global', 'b', 'r', 'active', 1, 'ratifier', '2026-12-09T10:00:00.000000000Z', '2027-03-01T00:00:00.000000000Z')`,
		// 9: accepted on 12-10, then applied by ratifying proposal 2 on 12-11, which left the
		// columns as the acceptance (the earlier decided_at is how the two are told apart).
		`INSERT INTO learnings (project, agent, kind, title, body, status, decided_by, decided_at, decision_note, created_at)
			VALUES ('acme-api', 'main', 'finding', 'accepted then proposal', 'b', 'applied', 'acceptor2', '2026-12-10T10:00:00.000000000Z', 'keep it', '` + stamp + `')`,
		// 10: applied by ratifying proposal 3 on 12-12, then decided again on 12-14: one row.
		`INSERT INTO learnings (project, agent, kind, title, body, status, decided_by, decided_at, decision_note, created_at)
			VALUES ('acme-api', 'main', 'finding', 'decided after proposal', 'b', 'applied', 'ops', '2026-12-14T10:00:00.000000000Z', 'applied again', '` + stamp + `')`,
		// 11: the source_learning of a directive ratified on 12-12, before this learning's current
		// decision on 12-13 (it was applied again later): the guard keeps it to one row.
		`INSERT INTO learnings (project, agent, kind, title, body, status, decided_by, decided_at, decision_note, created_at)
			VALUES ('acme-api', 'main', 'finding', 'source then applied again', 'b', 'applied', 'ops', '2026-12-13T10:00:00.000000000Z', 'applied later', '` + stamp + `')`,
		`INSERT INTO directive_proposals (project, agent, scope, title, rule, evidence_learnings, status, created_at)
			VALUES ('acme-api', 'main', 'global', 'p2', 'r', '[9]', 'ratified', '` + stamp + `')`,
		`INSERT INTO directive_proposals (project, agent, scope, title, rule, evidence_learnings, status, created_at)
			VALUES ('acme-api', 'main', 'global', 'p3', 'r', '[10]', 'ratified', '` + stamp + `')`,
		`INSERT INTO directives (code, scope, title, rule, status, source_proposal, ratified_by, ratified_at, review_by)
			VALUES ('D-0003', 'global', 'c', 'r', 'active', 2, 'ratifier2', '2026-12-11T10:00:00.000000000Z', '2027-03-01T00:00:00.000000000Z')`,
		`INSERT INTO directives (code, scope, title, rule, status, source_proposal, ratified_by, ratified_at, review_by)
			VALUES ('D-0004', 'global', 'd', 'r', 'active', 3, 'ratifier3', '2026-12-12T10:00:00.000000000Z', '2027-03-01T00:00:00.000000000Z')`,
		`INSERT INTO directives (code, scope, title, rule, status, source_learning, ratified_by, ratified_at, review_by)
			VALUES ('D-0005', 'global', 'e', 'r', 'active', 11, 'ratifier5', '2026-12-12T10:00:00.000000000Z', '2027-03-01T00:00:00.000000000Z')`,
	} {
		if _, err := db.ExecContext(ctx, q); err != nil {
			t.Fatalf("seed v9: %v\n%s", err, q)
		}
	}

	if err := migrate(db, list); err != nil {
		t.Fatalf("migrate to v10: %v", err)
	}
	st := &Store{db: db}
	decisions := func(id int64) []LearningDecisionRow {
		t.Helper()
		got, err := ListLearningDecisions(ctx, st, id)
		if err != nil {
			t.Fatalf("ListLearningDecisions %d: %v", id, err)
		}
		return got
	}

	if got := decisions(1); len(got) != 0 {
		t.Errorf("a learning never decided has history %+v, want none", got)
	}
	acc := decisions(2)
	if len(acc) != 1 || acc[0].Status != "accepted" || acc[0].Note != "good" || acc[0].DecidedBy != "ops" ||
		!acc[0].Backfilled || acc[0].DecidedAt.Format(time.RFC3339) != "2026-12-03T10:00:00Z" {
		t.Errorf("accepted learning's history = %+v, want one backfilled accepted row from its columns", acc)
	}
	sup := decisions(3)
	if len(sup) != 1 || sup[0].Status != "superseded" || sup[0].SupersededBy == nil || *sup[0].SupersededBy != 2 || !sup[0].Backfilled {
		t.Errorf("superseded learning's history = %+v, want one backfilled row superseded by 2", sup)
	}
	def := decisions(4)
	if len(def) != 1 || def[0].Status != "deferred" || def[0].DeferredUntil == nil ||
		def[0].DeferredUntil.Format("2006-01-02") != "2027-01-01" || def[0].Note != "later" || !def[0].Backfilled {
		t.Errorf("deferred learning's history = %+v, want one backfilled deferred row with its day", def)
	}
	nameless := decisions(5)
	if len(nameless) != 1 || nameless[0].Status != "retired" || nameless[0].DecidedBy != "" || !nameless[0].Backfilled {
		t.Errorf("nameless decision's history = %+v, want one backfilled retired row with no name", nameless)
	}
	// Ratified with from_learning: the columns are the acceptance, so the history is the
	// acceptance and then the application, taken from the directive.
	fromLearning := decisions(6)
	if len(fromLearning) != 2 {
		t.Fatalf("from_learning learning's history = %+v, want two rows", fromLearning)
	}
	if a := fromLearning[0]; a.Status != "accepted" || a.DecidedBy != "acceptor" || a.Note != "worth keeping" ||
		!a.Backfilled || a.DecidedAt.Format(time.RFC3339) != "2026-12-06T10:00:00Z" {
		t.Errorf("from_learning first row = %+v, want the backfilled acceptance from its columns", a)
	}
	if a := fromLearning[1]; a.Status != "applied" || a.DecidedBy != "ratifier" || a.Note != "Applied in D-0001" ||
		!a.Backfilled || a.DecidedAt.Format(time.RFC3339) != "2026-12-07T10:00:00Z" {
		t.Errorf("from_learning second row = %+v, want the backfilled application from the directive", a)
	}
	// Applied directly: no directive names it, so its one row stays applied.
	direct := decisions(7)
	if len(direct) != 1 || direct[0].Status != "applied" || direct[0].DecidedBy != "ops" ||
		direct[0].Note != "done by hand" || !direct[0].Backfilled {
		t.Errorf("directly applied learning's history = %+v, want one backfilled applied row from its columns", direct)
	}
	// Ratified from a proposal: that rewrote the columns, so its one row from them is true.
	fromProposal := decisions(8)
	if len(fromProposal) != 1 || fromProposal[0].Status != "applied" || fromProposal[0].DecidedBy != "ratifier" ||
		fromProposal[0].Note != "Applied in D-0002, ratified from directive proposal 1." || !fromProposal[0].Backfilled {
		t.Errorf("proposal-ratified learning's history = %+v, want one backfilled applied row from its columns", fromProposal)
	}
	if fromProposal[0].Inferred {
		t.Errorf("proposal-ratified learning's row is marked inferred; decided_at equals the ratification, so it is a record")
	}
	// Accepted, then applied by a proposal's ratification that left the columns alone: two rows,
	// the accepted one marked inferred.
	acceptedFirst := decisions(9)
	if len(acceptedFirst) != 2 {
		t.Fatalf("accepted-then-proposal learning's history = %+v, want two rows", acceptedFirst)
	}
	if a := acceptedFirst[0]; a.Status != "accepted" || a.DecidedBy != "acceptor2" || a.Note != "keep it" ||
		!a.Backfilled || !a.Inferred || a.DecidedAt.Format(time.RFC3339) != "2026-12-10T10:00:00Z" {
		t.Errorf("accepted-then-proposal first row = %+v, want the backfilled, inferred acceptance from its columns", a)
	}
	if a := acceptedFirst[1]; a.Status != "applied" || a.DecidedBy != "ratifier2" ||
		a.Note != "Applied in D-0003, ratified from directive proposal 2." ||
		!a.Backfilled || a.Inferred || a.DecidedAt.Format(time.RFC3339) != "2026-12-11T10:00:00Z" {
		t.Errorf("accepted-then-proposal second row = %+v, want the backfilled application from the directive, not inferred", a)
	}
	// Decided again after the proposal's ratification: its one row from the columns stays.
	after := decisions(10)
	if len(after) != 1 || after[0].Status != "applied" || after[0].DecidedBy != "ops" || after[0].Note != "applied again" ||
		!after[0].Backfilled || after[0].Inferred {
		t.Errorf("decided-after-proposal learning's history = %+v, want one backfilled applied row from its columns", after)
	}
	// A source_learning directive ratified before the learning's current decision: the guard of the
	// from_learning set keeps the one row, not an accepted and an applied one.
	guard := decisions(11)
	if len(guard) != 1 || guard[0].Status != "applied" || guard[0].DecidedBy != "ops" || guard[0].Note != "applied later" ||
		!guard[0].Backfilled || guard[0].Inferred {
		t.Errorf("source-then-applied-again learning's history = %+v, want one backfilled applied row from its columns", guard)
	}
	var total int
	if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM learning_decisions`).Scan(&total); err != nil {
		t.Fatalf("count: %v", err)
	}
	if total != 12 {
		t.Errorf("learning_decisions holds %d rows, want 12 (one per decided learning, two each for the from_learning one and the accepted-then-proposal one)", total)
	}
	// The ids follow the time of the decisions, so oldest first is also id order across learnings.
	var order []int64
	rows, err := db.QueryContext(ctx, `SELECT learning_id FROM learning_decisions ORDER BY id`)
	if err != nil {
		t.Fatalf("order: %v", err)
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			t.Fatal(err)
		}
		order = append(order, id)
	}
	if want := []int64{3, 2, 4, 5, 6, 6, 7, 8, 9, 9, 11, 10}; !slices.Equal(order, want) {
		t.Errorf("backfill order of learnings = %v, want %v, by decided_at", order, want)
	}
}

// TestLearningDecisionsAreAppendOnly checks that a row of the history is never changed or removed:
// the database refuses both, by the triggers of migration 0010, and a later row leaves an earlier
// one as it was (#320).
func TestLearningDecisionsAreAppendOnly(t *testing.T) {
	s := openTemp(t)
	ctx := context.Background()
	seedProjects(t, s, "acme-api")
	var id int64
	if err := s.WithTx(ctx, func(q Querier) error {
		var err error
		id, err = InsertLearning(ctx, q, LearningRow{Project: "acme-api", Agent: "main", Kind: "finding",
			Title: "t", Body: "b", Status: "proposed", CreatedAt: t0})
		return err
	}); err != nil {
		t.Fatalf("InsertLearning: %v", err)
	}
	add := func(status, note string, at time.Time) {
		t.Helper()
		if err := s.WithTx(ctx, func(q Querier) error {
			_, err := InsertLearningDecision(ctx, q, LearningDecisionRow{
				LearningID: id, Status: status, Note: note, DecidedBy: "ops", DecidedAt: at,
			})
			return err
		}); err != nil {
			t.Fatalf("InsertLearningDecision: %v", err)
		}
	}
	add("accepted", "first", t0)
	add("rejected", "second", t0.Add(time.Hour))

	got, err := ListLearningDecisions(ctx, s, id)
	if err != nil || len(got) != 2 || got[0].Note != "first" || got[1].Note != "second" || got[0].Backfilled {
		t.Fatalf("history = %+v, err %v; want first then second, not backfilled", got, err)
	}

	for name, stmt := range map[string]string{
		"update": `UPDATE learning_decisions SET note = 'changed' WHERE learning_id = ?`,
		"delete": `DELETE FROM learning_decisions WHERE learning_id = ?`,
	} {
		_, err := s.db.ExecContext(ctx, stmt, id)
		if err == nil || !strings.Contains(err.Error(), "append-only") {
			t.Errorf("%s of a history row: err = %v, want the append-only refusal", name, err)
		}
	}
	again, _ := ListLearningDecisions(ctx, s, id)
	if len(again) != 2 || again[0].Note != "first" || again[1].Note != "second" {
		t.Errorf("history after the refused update and delete = %+v, want it unchanged", again)
	}

	// A status that is not a decision is refused by the table's own check.
	err = s.WithTx(ctx, func(q Querier) error {
		_, err := InsertLearningDecision(ctx, q, LearningDecisionRow{LearningID: id, Status: "proposed", DecidedBy: "ops", DecidedAt: t0})
		return err
	})
	if err == nil {
		t.Error("a history row with the status proposed was stored; a decision never returns a learning to proposed")
	}
}

// TestListLearningsOffsetTotalAndFilters checks the numbered page of #320: Offset skips matches,
// CountLearnings counts the whole filtered set whatever the page, the id and project filters
// narrow both the same way, and a negative offset is refused.
func TestListLearningsOffsetTotalAndFilters(t *testing.T) {
	s := openTemp(t)
	ctx := context.Background()
	seedProjects(t, s, "acme-api", "other")
	var ids []int64 // oldest first
	for i, c := range []struct{ project, kind, status, category string }{
		{"acme-api", "finding", "proposed", ""},
		{"other", "pattern", "accepted", "ui-tables"},
		{"acme-api", "finding", "accepted", "ui-tables"},
		{"other", "agent-note", "proposed", ""},
		{"acme-api", "pattern", "proposed", "ui-tables"},
	} {
		if err := s.WithTx(ctx, func(q Querier) error {
			id, err := InsertLearning(ctx, q, LearningRow{Project: c.project, Agent: "main", Kind: c.kind,
				Title: "t", Body: "b", Status: c.status, Category: c.category, CreatedAt: t0.Add(time.Duration(i) * time.Second)})
			ids = append(ids, id)
			return err
		}); err != nil {
			t.Fatalf("InsertLearning: %v", err)
		}
	}
	newest := func(rows []LearningRow) []int64 {
		var out []int64
		for _, r := range rows {
			out = append(out, r.ID)
		}
		return out
	}
	rev := slices.Clone(ids)
	slices.Reverse(rev) // newest first

	cases := []struct {
		name  string
		f     LearningFilter
		want  []int64 // the page, newest first
		total int
		more  bool
	}{
		{"all, first page", LearningFilter{AllProjects: true, Limit: 2}, rev[:2], 5, true},
		{"all, offset 2", LearningFilter{AllProjects: true, Limit: 2, Offset: 2}, rev[2:4], 5, true},
		{"all, last page", LearningFilter{AllProjects: true, Limit: 2, Offset: 4}, rev[4:], 5, false},
		{"all, past the end", LearningFilter{AllProjects: true, Limit: 2, Offset: 50}, nil, 5, false},
		{"one project", LearningFilter{Project: "acme-api", Limit: 20}, []int64{ids[4], ids[2], ids[0]}, 3, false},
		{"project and offset", LearningFilter{Project: "acme-api", Limit: 1, Offset: 1}, []int64{ids[2]}, 3, true},
		{"status", LearningFilter{AllProjects: true, Statuses: []string{"accepted"}, Limit: 20}, []int64{ids[2], ids[1]}, 2, false},
		{"kind", LearningFilter{AllProjects: true, Kinds: []string{"pattern"}, Limit: 20}, []int64{ids[4], ids[1]}, 2, false},
		{"category", LearningFilter{AllProjects: true, Category: "ui-tables", Limit: 20}, []int64{ids[4], ids[2], ids[1]}, 3, false},
		{"every filter", LearningFilter{Project: "acme-api", Statuses: []string{"proposed"}, Kinds: []string{"pattern"}, Category: "ui-tables", Limit: 20}, []int64{ids[4]}, 1, false},
		{"id", LearningFilter{AllProjects: true, ID: ids[3], Limit: 20}, []int64{ids[3]}, 1, false},
		{"id in another project", LearningFilter{Project: "acme-api", ID: ids[3], Limit: 20}, nil, 0, false},
	}
	for _, c := range cases {
		got, more, err := ListLearnings(ctx, s, c.f)
		if err != nil {
			t.Errorf("%s: ListLearnings: %v", c.name, err)
			continue
		}
		if !slices.Equal(newest(got), c.want) || more != c.more {
			t.Errorf("%s: page = %v, more %v; want %v, %v", c.name, newest(got), more, c.want, c.more)
		}
		total, err := CountLearnings(ctx, s, c.f)
		if err != nil || total != c.total {
			t.Errorf("%s: CountLearnings = %d, err %v; want %d", c.name, total, err, c.total)
		}
	}
	if _, _, err := ListLearnings(ctx, s, LearningFilter{AllProjects: true, Limit: 2, Offset: -1}); err == nil {
		t.Error("a negative offset was accepted")
	}
}

// TestSourceDirectiveCodes checks which directives a learning is a source of (#320): a directive
// that records it as its source_learning, and a directive ratified from a proposal whose evidence
// names it, retired ones included. A learning that is neither has none.
func TestSourceDirectiveCodes(t *testing.T) {
	s := openTemp(t)
	ctx := context.Background()
	seedProjects(t, s, "acme-api")
	insertLearning := func() int64 {
		t.Helper()
		var id int64
		if err := s.WithTx(ctx, func(q Querier) error {
			var err error
			id, err = InsertLearning(ctx, q, LearningRow{Project: "acme-api", Agent: "main", Kind: "finding",
				Title: "t", Body: "b", Status: "accepted", CreatedAt: t0})
			return err
		}); err != nil {
			t.Fatalf("InsertLearning: %v", err)
		}
		return id
	}
	direct, viaProposal, neither := insertLearning(), insertLearning(), insertLearning()
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := s.db.ExecContext(ctx, q, args...); err != nil {
			t.Fatalf("%v\n%s", err, q)
		}
	}
	exec(`INSERT INTO directive_proposals (project, agent, scope, title, rule, evidence_learnings, status, created_at)
		VALUES ('acme-api', 'main', 'global', 'p', 'r', ?, 'ratified', ?)`, "["+strconv.FormatInt(viaProposal, 10)+","+strconv.FormatInt(neither+100, 10)+"]", formatTime(t0))
	exec(`INSERT INTO directives (code, scope, title, rule, status, source_learning, ratified_by, ratified_at, review_by)
		VALUES ('D-0001', 'global', 'a', 'r', 'active', ?, 'ops', ?, ?)`, direct, formatTime(t0), formatTime(t0))
	exec(`INSERT INTO directives (code, scope, title, rule, status, source_proposal, ratified_by, ratified_at, review_by)
		VALUES ('D-0002', 'global', 'b', 'r', 'retired', 1, 'ops', ?, ?)`, formatTime(t0), formatTime(t0))
	// D-0003 carries both a source_learning and a source_proposal, which DirectiveRatify refuses; it
	// is seeded directly so one learning can be shown to have two directives of the second kind.
	exec(`INSERT INTO directives (code, scope, title, rule, status, source_learning, source_proposal, ratified_by, ratified_at, review_by)
		VALUES ('D-0003', 'global', 'c', 'r', 'active', ?, 1, 'ops', ?, ?)`, viaProposal, formatTime(t0), formatTime(t0))

	for name, c := range map[string]struct {
		id   int64
		want []string
	}{
		"as source_learning":    {direct, []string{"D-0001"}},
		"as proposal evidence":  {viaProposal, []string{"D-0002", "D-0003"}},
		"neither (a near miss)": {neither, nil},
	} {
		got, err := SourceDirectiveCodes(ctx, s, c.id)
		if err != nil || !slices.Equal(got, c.want) {
			t.Errorf("%s: codes = %v, err %v; want %v", name, got, err, c.want)
		}
	}
}
