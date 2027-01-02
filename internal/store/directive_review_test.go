package store

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// seedV19 builds a database at version 19 in dir, calls fill on it when it is not nil, closes it and returns its
// path. The file is the fixture of the migration 0020 tests: it is copied before the current store opens it.
func seedV19(t *testing.T, dir string, fill func(s *Store)) string {
	t.Helper()
	path := filepath.Join(dir, "fixture.db")
	db, err := sql.Open("sqlite", path+"?"+dsnOptions)
	if err != nil {
		t.Fatal(err)
	}
	s := &Store{db: db}
	list, err := loadMigrations(migrationFiles)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) < 20 || list[19].name != "directive_review" {
		t.Fatalf("%d migrations: 0020 must be directive_review; this test describes the step to v20", len(list))
	}
	if err := migrate(db, list[:19]); err != nil {
		t.Fatal(err)
	}
	if tableExists(t, db, "directive_recommendations") {
		t.Fatal("a directive_recommendations table exists before 0020")
	}
	if fill != nil {
		fill(s)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	return path
}

// TestMigration0020UpgradesACopyOfAV19Database: a v19 fixture file is copied and the copy opened by the current
// store, which runs 0020, once for an empty database and once for one with a project, a learning with a
// recommendation, a decision on it and a directive. Each copy ends at the newest version with an empty
// directive_recommendations and directive_review_failures tables, every row it had, the new columns NULL on those rows, and the original file
// still at 19. The upgrade is one way, so this is what it is checked for.
func TestMigration0020UpgradesACopyOfAV19Database(t *testing.T) {
	ctx := context.Background()
	populate := func(s *Store) {
		execT(t, s, `INSERT INTO projects (name, created_at, last_seen_at) VALUES ('p1', ?, ?)`, formatTime(acct0), formatTime(acct0))
		execT(t, s, `INSERT INTO learnings (project, agent, kind, title, body, status, created_at)
			VALUES ('p1', 'main', 'finding', 't', 'b', 'rejected', ?)`, formatTime(acct0))
		execT(t, s, `INSERT INTO learning_recommendations (learning_id, agent, verdict, reason, cites, created_at)
			VALUES (1, 'ai-review', 'accept', 'r', '{}', ?)`, formatTime(acct0))
		execT(t, s, `INSERT INTO learning_decisions (learning_id, status, note, decided_by, decided_at)
			VALUES (1, 'rejected', 'a note', 'ops', ?)`, formatTime(acct0))
		execT(t, s, `INSERT INTO directives (code, scope, title, rule, status, review_by)
			VALUES ('D-0001', 'global', 't', 'r', 'active', ?)`, formatTime(acct0))
	}
	for name, fill := range map[string]func(*Store){"an empty database": nil, "a populated database": populate} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			fixture := seedV19(t, dir, fill)
			copyPath := filepath.Join(dir, "copy.db")
			raw, err := os.ReadFile(fixture)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(copyPath, raw, 0o600); err != nil {
				t.Fatal(err)
			}
			up, err := Open(copyPath)
			if err != nil {
				t.Fatal(err)
			}
			defer up.Close()
			list, _ := loadMigrations(migrationFiles)
			if v, err := currentVersion(ctx, up.db); err != nil || v != len(list) {
				t.Fatalf("version of the copy = %d, %v; want %d", v, err, len(list))
			}
			var n int
			for _, table := range []string{"directive_recommendations", "directive_review_failures"} {
				if !tableExists(t, up.db, table) {
					t.Fatalf("the %s table is missing after 0020", table)
				}
				if err := up.db.QueryRow(`SELECT COUNT(*) FROM ` + table).Scan(&n); err != nil || n != 0 {
					t.Errorf("%s after the upgrade holds %d rows, %v; want none", table, n, err)
				}
			}
			for _, col := range [][2]string{{"learning_recommendations", "model"}, {"learning_decisions", "recommendation_id"}} {
				if err := up.db.QueryRow(`SELECT COUNT(*) FROM pragma_table_info(?) WHERE name = ?`, col[0], col[1]).Scan(&n); err != nil || n != 1 {
					t.Errorf("%s.%s is missing after 0020 (%d, %v)", col[0], col[1], n, err)
				}
			}
			if fill != nil {
				want := map[string]int{"learnings": 1, "learning_recommendations": 1, "learning_decisions": 1, "directives": 1}
				for table, rows := range want {
					if err := up.db.QueryRow(`SELECT COUNT(*) FROM ` + table).Scan(&n); err != nil || n != rows {
						t.Errorf("%s after the upgrade holds %d rows, %v; want the %d it had", table, n, err, rows)
					}
				}
				if err := up.db.QueryRow(`SELECT COUNT(*) FROM learning_decisions WHERE recommendation_id IS NULL`).Scan(&n); err != nil || n != 1 {
					t.Errorf("%d decisions with no recommendation id, %v; want the one that existed", n, err)
				}
				if err := up.db.QueryRow(`SELECT COUNT(*) FROM learning_recommendations WHERE model IS NULL`).Scan(&n); err != nil || n != 1 {
					t.Errorf("%d recommendations with no model, %v; want the one that existed", n, err)
				}
				// The trigger was replaced: a redact of the old row still works, and nothing else does.
				if _, err := up.db.ExecContext(ctx, `UPDATE learning_decisions SET note = '[redacted]' WHERE id = 1`); err != nil {
					t.Errorf("the redact of a decision note after the upgrade: %v", err)
				}
			}

			old, err := sql.Open("sqlite", fixture+"?"+dsnOptions)
			if err != nil {
				t.Fatal(err)
			}
			defer old.Close()
			if v, err := currentVersion(ctx, old); err != nil || v != 19 {
				t.Errorf("the fixture file is at version %d, %v; the upgrade ran on the copy, so it must stay at 19", v, err)
			}
		})
	}
}

// TestDirectiveReviewFailuresTable: a failure row is stored and read back by directive id, a second write replaces
// it, a directive with none is absent, a clear removes the rows asked for and no other, and the table refuses a
// zero count and a directive that does not exist.
func TestDirectiveReviewFailuresTable(t *testing.T) {
	s := openTemp(t)
	ctx := context.Background()
	ids := seedDirectives(t, s, 2)
	d1, d2 := ids[0], ids[1]
	set := func(id int64, n int) error {
		return s.WithTx(ctx, func(q Querier) error {
			return SetDirectiveReviewFailure(ctx, q, DirectiveFailureRow{DirectiveID: id, Failures: n, LastFailedAt: t0, RetryAfter: t0.Add(time.Duration(n) * time.Hour)})
		})
	}
	for _, c := range []struct {
		id int64
		n  int
	}{{d1, 1}, {d1, 2}, {d2, 1}} {
		if err := set(c.id, c.n); err != nil {
			t.Fatal(err)
		}
	}
	got, err := DirectiveReviewFailures(ctx, s, []int64{d1, d2, 9999})
	if err != nil || len(got) != 2 || got[d1].Failures != 2 || !got[d1].RetryAfter.Equal(t0.Add(2*time.Hour)) || !got[d1].LastFailedAt.Equal(t0) {
		t.Fatalf("DirectiveReviewFailures = %+v, %v; want two rows, directive %d at 2 failures retrying after two hours", got, err, d1)
	}
	if err := s.WithTx(ctx, func(q Querier) error { return ClearDirectiveReviewFailures(ctx, q, []int64{d1}) }); err != nil {
		t.Fatal(err)
	}
	got, err = DirectiveReviewFailures(ctx, s, []int64{d1, d2})
	if err != nil || len(got) != 1 || got[d2].Failures != 1 {
		t.Errorf("after a clear of directive %d, DirectiveReviewFailures = %+v, %v; want only directive %d", d1, got, err, d2)
	}
	if got, err := DirectiveReviewFailures(ctx, s, nil); err != nil || len(got) != 0 {
		t.Errorf("DirectiveReviewFailures(nil) = %v, %v; want an empty map", got, err)
	}
	if err := s.WithTx(ctx, func(q Querier) error { return ClearDirectiveReviewFailures(ctx, q, nil) }); err != nil {
		t.Errorf("a clear of no ids: %v", err)
	}
	if err := set(d2, 0); err == nil {
		t.Error("a failure count of 0 was accepted")
	}
	if err := set(9999, 1); err == nil {
		t.Error("a failure row for a directive that does not exist was accepted")
	}
}

// TestLatestDirectiveReaffirmations: the newest reaffirmation time of each directive asked for is returned, a
// directive never reaffirmed is absent, and an empty list of ids gives an empty map.
func TestLatestDirectiveReaffirmations(t *testing.T) {
	s := openTemp(t)
	ctx := context.Background()
	ids := seedDirectives(t, s, 3)
	for _, at := range []time.Time{t0.Add(48 * time.Hour), t0.Add(24 * time.Hour)} {
		if err := s.WithTx(ctx, func(q Querier) error {
			return InsertDirectiveReaffirmation(ctx, q, ReaffirmationRow{
				DirectiveID: ids[0], PreviousReviewBy: t0, ReviewBy: t0.AddDate(0, 3, 0), ReaffirmedBy: "ops", ReaffirmedAt: at,
			})
		}); err != nil {
			t.Fatal(err)
		}
	}
	got, err := LatestDirectiveReaffirmations(ctx, s, ids)
	if err != nil || len(got) != 1 || !got[ids[0]].Equal(t0.Add(48*time.Hour)) {
		t.Errorf("LatestDirectiveReaffirmations = %v, %v; want only directive %d at the later of its two times", got, err, ids[0])
	}
	if got, err := LatestDirectiveReaffirmations(ctx, s, nil); err != nil || len(got) != 0 {
		t.Errorf("LatestDirectiveReaffirmations(nil) = %v, %v; want an empty map", got, err)
	}
}

// seedDirectives inserts count active global directives, D-0001 and on, and returns their ids.
func seedDirectives(t *testing.T, s *Store, count int) []int64 {
	t.Helper()
	var ids []int64
	review := t0.AddDate(0, 3, 0)
	if err := s.WithTx(context.Background(), func(q Querier) error {
		for i := 0; i < count; i++ {
			code, err := NextDirectiveCode(context.Background(), q)
			if err != nil {
				return err
			}
			id, err := InsertDirective(context.Background(), q, DirectiveRow{
				Code: code, Scope: "global", Title: "t", Rule: "r", Status: "active", ReviewBy: &review,
			})
			if err != nil {
				return err
			}
			ids = append(ids, id)
		}
		return nil
	}); err != nil {
		t.Fatalf("seed directives: %v", err)
	}
	return ids
}

// TestDirectiveRecommendationsTable: a suggestion is stored and read back with its merge target, model and hash,
// the newest of a directive is the latest and the list is newest first and bounded, and the database refuses a
// merge with no target, a target on another verdict, a merge into itself, an unknown verdict, a short hash and a
// directive that does not exist.
func TestDirectiveRecommendationsTable(t *testing.T) {
	s := openTemp(t)
	ctx := context.Background()
	dirs := seedDirectives(t, s, 2)
	hash := strings.Repeat("c", 64)
	insert := func(r DirectiveRecommendationRow) (int64, error) {
		var id int64
		err := s.WithTx(ctx, func(q Querier) error {
			var err error
			id, err = InsertDirectiveRecommendation(ctx, q, r)
			return err
		})
		return id, err
	}
	base := DirectiveRecommendationRow{DirectiveID: dirs[0], Agent: "ai-review", Verdict: "retire", Reason: "out of date", Cites: `{"tasks":["task-20261207-06"]}`, CreatedAt: t0}

	first, err := insert(base)
	if err != nil {
		t.Fatalf("InsertDirectiveRecommendation: %v", err)
	}
	merge := base
	merge.Verdict, merge.MergeInto, merge.Model, merge.InputHash, merge.CreatedAt = "merge", &dirs[1], "a-model", hash, t0.Add(time.Hour)
	second, err := insert(merge)
	if err != nil {
		t.Fatalf("a merge suggestion: %v", err)
	}

	latest, err := LatestDirectiveRecommendations(ctx, s, []int64{dirs[0], dirs[1]})
	if err != nil || len(latest) != 1 {
		t.Fatalf("latest = %v, %v; want only directive %d", latest, err, dirs[0])
	}
	got := latest[dirs[0]]
	if got.ID != second || got.Verdict != "merge" || got.MergeInto == nil || *got.MergeInto != dirs[1] ||
		got.Model != "a-model" || got.InputHash != hash || got.Agent != "ai-review" || !got.CreatedAt.Equal(t0.Add(time.Hour)) {
		t.Errorf("latest = %+v, want the merge suggestion with its target, model and hash", got)
	}
	if m, err := LatestDirectiveRecommendations(ctx, s, nil); err != nil || len(m) != 0 {
		t.Errorf("latest of no ids = %v, %v; want an empty map", m, err)
	}

	list, err := ListDirectiveRecommendations(ctx, s, dirs[0], 10)
	if err != nil || len(list) != 2 || list[0].ID != second || list[1].ID != first || list[1].MergeInto != nil || list[1].Model != "" || list[1].InputHash != "" {
		t.Errorf("list = %+v, %v; want the merge suggestion then the first, whose merge target, model and hash are empty", list, err)
	}
	if list, err := ListDirectiveRecommendations(ctx, s, dirs[0], 1); err != nil || len(list) != 1 || list[0].ID != second {
		t.Errorf("list with limit 1 = %+v, %v; want only the newest", list, err)
	}
	if _, err := ListDirectiveRecommendations(ctx, s, dirs[0], 0); err == nil {
		t.Error("a limit of 0 was accepted")
	}
	if list, err := ListDirectiveRecommendations(ctx, s, dirs[1], 10); err != nil || len(list) != 0 {
		t.Errorf("list of a directive with none = %+v, %v; want empty", list, err)
	}

	refused := map[string]func(r *DirectiveRecommendationRow){
		"a merge with no target":         func(r *DirectiveRecommendationRow) { r.Verdict = "merge" },
		"a target on another verdict":    func(r *DirectiveRecommendationRow) { r.MergeInto = &dirs[1] },
		"a merge into itself":            func(r *DirectiveRecommendationRow) { r.Verdict, r.MergeInto = "merge", &dirs[0] },
		"a verdict that is not one":      func(r *DirectiveRecommendationRow) { r.Verdict = "delete" },
		"a short hash":                   func(r *DirectiveRecommendationRow) { r.InputHash = "abc" },
		"a directive that does not":      func(r *DirectiveRecommendationRow) { r.DirectiveID = 9999 },
		"a merge target that does not":   func(r *DirectiveRecommendationRow) { r.Verdict, r.MergeInto = "merge", ptr(int64(9999)) },
		"a learning verdict (accept)":    func(r *DirectiveRecommendationRow) { r.Verdict = "accept" },
		"a learning verdict (supersede)": func(r *DirectiveRecommendationRow) { r.Verdict = "supersede" },
	}
	for name, mutate := range refused {
		r := base
		mutate(&r)
		if _, err := insert(r); err == nil {
			t.Errorf("%s was accepted", name)
		}
	}
	if list, _ := ListDirectiveRecommendations(ctx, s, dirs[0], 10); len(list) != 2 {
		t.Errorf("%d suggestions after the refused inserts, want the 2 written", len(list))
	}
}

// ptr returns a pointer to v.
func ptr[T any](v T) *T { return &v }

// TestRecommendationModel: the model of an AI review suggestion is stored and read back with the latest
// recommendation, and a suggestion with none reads as empty.
func TestRecommendationModel(t *testing.T) {
	s := openTemp(t)
	ctx := context.Background()
	seedProjects(t, s, "acme-api")
	var a, b int64
	if err := s.WithTx(ctx, func(q Querier) error {
		var err error
		row := LearningRow{Project: "acme-api", Agent: "main", Kind: "finding", Title: "t", Body: "b", Status: "proposed", CreatedAt: t0}
		if a, err = InsertLearning(ctx, q, row); err != nil {
			return err
		}
		if b, err = InsertLearning(ctx, q, row); err != nil {
			return err
		}
		if _, err = InsertRecommendation(ctx, q, RecommendationRow{LearningID: a, Agent: "ai-review", Verdict: "accept", Reason: "r", Cites: "{}", Model: "a-model", CreatedAt: t0}); err != nil {
			return err
		}
		_, err = InsertRecommendation(ctx, q, RecommendationRow{LearningID: b, Agent: "main", Verdict: "reject", Reason: "r", Cites: "{}", CreatedAt: t0})
		return err
	}); err != nil {
		t.Fatal(err)
	}
	got, err := LatestRecommendations(ctx, s, []int64{a, b})
	if err != nil || got[a].Model != "a-model" || got[b].Model != "" {
		t.Errorf("models = %q and %q, %v; want a-model and empty", got[a].Model, got[b].Model, err)
	}
	var n int
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM learning_recommendations WHERE model IS NULL`).Scan(&n); err != nil || n != 1 {
		t.Errorf("%d rows with a NULL model, %v; want the one with none (an empty model is stored as NULL)", n, err)
	}
}

// answeredFixture is a project's learnings, each decided once on an optional suggestion, for the tests of
// ListAnsweredDecisions.
type answeredFixture struct {
	s       *Store
	rec     map[string]int64  // suggestion ids by name
	learn   map[string]int64  // learning ids by name
	decided map[string]int64  // decision ids by learning name
	last    map[string]string // the status of each learning's latest decision so far
}

// newAnsweredFixture returns an empty fixture on s.
func newAnsweredFixture(s *Store) *answeredFixture {
	return &answeredFixture{s: s, rec: map[string]int64{}, learn: map[string]int64{}, decided: map[string]int64{}, last: map[string]string{}}
}

// decideOn inserts a learning of project, an optional suggestion on it (agent, verdict; "" agent for none) and a decision
// of status made at at with note, and records the ids under name.
func (f *answeredFixture) decideOn(t *testing.T, name, project, agent, verdict, status, note string, at time.Time) {
	t.Helper()
	ctx := context.Background()
	if err := f.s.WithTx(ctx, func(q Querier) error {
		l, err := InsertLearning(ctx, q, LearningRow{Project: project, Agent: "main", Kind: "finding", Title: name, Body: "b", Status: "proposed", CreatedAt: at})
		if err != nil {
			return err
		}
		f.learn[name] = l
		d := LearningDecisionRow{LearningID: l, Status: status, Note: note, DecidedBy: "ops", DecidedAt: at}
		if agent != "" {
			r, err := InsertRecommendation(ctx, q, RecommendationRow{LearningID: l, Agent: agent, Verdict: verdict, Reason: "r", Cites: "{}", CreatedAt: at.Add(-time.Minute)})
			if err != nil {
				return err
			}
			f.rec[name] = r
			d.RecommendationID = &r
		}
		f.decided[name], err = InsertLearningDecision(ctx, q, d)
		return err
	}); err != nil {
		t.Fatalf("seed %s: %v", name, err)
	}
	f.last[name] = status
}

// decideAgain inserts a further decision on the learning that decideOn recorded under name, as core's
// LearningDecide writes it: the decision after a deferral answers the suggestion again (the learning was still
// proposed), and a re-decision of a decided learning carries no suggestion id. The fuller cases, through
// LearningDecide itself, are in core's TestReviewDecisionHistoryCountsTheLearningsFinalDecision.
func (f *answeredFixture) decideAgain(t *testing.T, name, status, note string, at time.Time) {
	t.Helper()
	ctx := context.Background()
	d := LearningDecisionRow{LearningID: f.learn[name], Status: status, Note: note, DecidedBy: "ops", DecidedAt: at}
	if f.last[name] == "deferred" {
		rec := f.rec[name]
		d.RecommendationID = &rec
	}
	if err := f.s.WithTx(ctx, func(q Querier) error {
		var err error
		f.decided[name], err = InsertLearningDecision(ctx, q, d)
		return err
	}); err != nil {
		t.Fatalf("seed again %s: %v", name, err)
	}
	f.last[name] = status
}

// TestListAnsweredDecisionsCountsOnlyTheFinalDecision: a deferral is not a decision, a learning's later decision
// replaces its earlier one whether or not the later one carries a suggestion id (a re-decision carries none, as
// LearningDecide writes it), and a learning only deferred is not in the list; so a learning is at most one row and
// uses one place of the limit, and the window is on the final decision.
func TestListAnsweredDecisionsCountsOnlyTheFinalDecision(t *testing.T) {
	s := openTemp(t)
	ctx := context.Background()
	seedProjects(t, s, "acme-api")
	f := newAnsweredFixture(s)
	now := t0.AddDate(0, 6, 0)
	day := func(n int) time.Time { return now.AddDate(0, 0, -n) }

	// A deferral and then a rejection of an accept: one row, the rejection.
	f.decideOn(t, "defer-then-reject", "acme-api", "ai-review", "accept", "deferred", "later", day(5))
	f.decideAgain(t, "defer-then-reject", "rejected", "no", day(4))
	// A deferral of an accept and nothing after: not in the list, though it is not what the verdict names.
	f.decideOn(t, "defer-only", "acme-api", "ai-review", "accept", "deferred", "later", day(3))
	// A deferral and then the decision the verdict names: an agreement, so out.
	f.decideOn(t, "defer-then-agree", "acme-api", "ai-review", "accept", "deferred", "later", day(3))
	f.decideAgain(t, "defer-then-agree", "accepted", "", day(2))
	// An override and then a later decision that agrees: the later one is final, so out.
	f.decideOn(t, "override-then-agree", "acme-api", "ai-review", "accept", "retired", "", day(3))
	f.decideAgain(t, "override-then-agree", "accepted", "", day(2))
	// An agreement and then a later override: the later one is final, so in.
	f.decideOn(t, "agree-then-override", "acme-api", "ai-review", "accept", "accepted", "", day(3))
	f.decideAgain(t, "agree-then-override", "retired", "changed", day(1))
	// A rejection and then the accept the verdict names, as a re-decision: out (the accept is final).
	f.decideOn(t, "reject-then-reaccept", "acme-api", "ai-review", "accept", "rejected", "no", day(3))
	f.decideAgain(t, "reject-then-reaccept", "accepted", "I was wrong", day(2))
	// An agreement and then a rejection of the accept, as a re-decision: in, as a rejection of an accept.
	f.decideOn(t, "agree-then-reject", "acme-api", "ai-review", "accept", "accepted", "", day(4))
	f.decideAgain(t, "agree-then-reject", "rejected", "no longer holds", day(1).Add(-time.Hour))
	// An agreement long before the window and an override inside it: the window is on the final decision, so in.
	f.decideOn(t, "old-agree-new-override", "acme-api", "ai-review", "accept", "accepted", "", day(120))
	f.decideAgain(t, "old-agree-new-override", "retired", "gone", day(10))
	// A learning whose final decision is past the window is out (its earlier decision is older still: a later
	// decision cannot come before an earlier one, so no earlier decision can be inside the window while the final
	// one is outside it).
	f.decideOn(t, "override-then-old-override", "acme-api", "ai-review", "accept", "rejected", "no", day(95))
	f.decideAgain(t, "override-then-old-override", "retired", "later", day(91))

	got, err := ListAnsweredDecisions(ctx, s, "acme-api", "ai-review", now.AddDate(0, 0, -90), 20)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"agree-then-override", "agree-then-reject", "defer-then-reject", "old-agree-new-override"}
	if len(got) != len(want) {
		t.Fatalf("list = %+v, want %v", got, want)
	}
	for i, name := range want {
		if got[i].DecisionID != f.decided[name] || got[i].LearningID != f.learn[name] || got[i].RecommendationID != f.rec[name] {
			t.Errorf("row %d = %+v, want the final decision of %s and its suggestion %d", i, got[i], name, f.rec[name])
		}
	}
	if g := got[2]; g.Status != "rejected" || g.Note != "no" {
		t.Errorf("the deferred-then-rejected row = %+v, want the rejection and its note, not the deferral", g)
	}
	if g := got[1]; g.Status != "rejected" || g.Verdict != "accept" || !g.Rejected || !g.Overridden || g.Note != "no longer holds" {
		t.Errorf("the agreement re-decided into a rejection = %+v, want a rejection of an accept with the later note", g)
	}
}

// TestListAnsweredDecisionsLeavesOutALearningWhoseNewestSuggestionIsAnotherAgents: a learning is judged against the
// suggestion named by its newest decision that carries one. When that suggestion is another agent's, the learning is
// left out, although an earlier decision of it answered the review's suggestion; with the review's suggestion newest,
// the same learning is in. It pins the choice of reading the newest id-bearing row, not any row.
func TestListAnsweredDecisionsLeavesOutALearningWhoseNewestSuggestionIsAnotherAgents(t *testing.T) {
	s := openTemp(t)
	ctx := context.Background()
	seedProjects(t, s, "acme-api")
	now := t0.AddDate(0, 6, 0)
	day := func(n int) time.Time { return now.AddDate(0, 0, -n) }

	// seed makes a learning with a deferral that answered the review's suggestion (accept), then a rejection that
	// answered the suggestion of newestAgent, made after it.
	seed := func(title, newestAgent string) int64 {
		t.Helper()
		var learning int64
		if err := s.WithTx(ctx, func(q Querier) error {
			l, err := InsertLearning(ctx, q, LearningRow{Project: "acme-api", Agent: "main", Kind: "finding", Title: title, Body: "b", Status: "proposed", CreatedAt: day(9)})
			if err != nil {
				return err
			}
			learning = l
			first, err := InsertRecommendation(ctx, q, RecommendationRow{LearningID: l, Agent: "ai-review", Verdict: "accept", Reason: "r", Cites: "{}", CreatedAt: day(8)})
			if err != nil {
				return err
			}
			if _, err = InsertLearningDecision(ctx, q, LearningDecisionRow{LearningID: l, Status: "deferred", DecidedBy: "ops", DecidedAt: day(6), RecommendationID: &first}); err != nil {
				return err
			}
			newest, err := InsertRecommendation(ctx, q, RecommendationRow{LearningID: l, Agent: newestAgent, Verdict: "accept", Reason: "r", Cites: "{}", CreatedAt: day(5)})
			if err != nil {
				return err
			}
			_, err = InsertLearningDecision(ctx, q, LearningDecisionRow{LearningID: l, Status: "rejected", Note: "no", DecidedBy: "ops", DecidedAt: day(4), RecommendationID: &newest})
			return err
		}); err != nil {
			t.Fatalf("seed %s: %v", title, err)
		}
		return learning
	}
	other := seed("newest-is-main", "main")
	mine := seed("newest-is-review", "ai-review")

	got, err := ListAnsweredDecisions(ctx, s, "acme-api", "ai-review", now.AddDate(0, 0, -90), 20)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].LearningID != mine {
		t.Errorf("list = %+v, want only the learning (%d) whose newest suggestion is the review's, not %d", got, mine, other)
	}
}

// TestListAnsweredDecisions: only decisions of the project's learnings that answered a suggestion of the agent asked
// for, within the window, that overrode it come back, newest first, up to the limit, with the ids and verdicts; an
// agreement (a rejection of a suggestion to reject included), a decision with no suggestion, another agent's,
// another project's and an older one are left out; a redacted note comes back empty and the decision stays.
func TestListAnsweredDecisions(t *testing.T) {
	s := openTemp(t)
	ctx := context.Background()
	seedProjects(t, s, "acme-api", "other")
	f := newAnsweredFixture(s)
	now := t0.AddDate(0, 6, 0)
	day := func(n int) time.Time { return now.AddDate(0, 0, -n) }

	// In: a rejection that overrides an accept, an override of a reject, an override of a defer, an accept
	// answered by a retire, and one with a note that was redacted.
	f.decideOn(t, "accept-rejected", "acme-api", "ai-review", "accept", "rejected", "wrong", day(2))
	f.decideOn(t, "reject-accepted", "acme-api", "ai-review", "reject", "accepted", "", day(3))
	f.decideOn(t, "defer-applied", "acme-api", "ai-review", "defer", "applied", "", day(4))
	f.decideOn(t, "accept-retired", "acme-api", "ai-review", "accept", "retired", "gone", day(5))
	f.decideOn(t, "redacted", "acme-api", "ai-review", "accept", "rejected", "a secret", day(6))
	// Out: agreements (the rejection of a reject too), no suggestion, another agent's suggestion, another project, too old.
	f.decideOn(t, "reject-agreed", "acme-api", "ai-review", "reject", "rejected", "not useful", day(1))
	f.decideOn(t, "accept-accepted", "acme-api", "ai-review", "accept", "accepted", "yes", day(1))
	f.decideOn(t, "accept-applied", "acme-api", "ai-review", "accept", "applied", "yes", day(1))
	f.decideOn(t, "defer-deferred", "acme-api", "ai-review", "defer", "deferred", "later", day(1))
	f.decideOn(t, "supersede-superseded", "acme-api", "ai-review", "supersede", "superseded", "replaced", day(1))
	f.decideOn(t, "no-suggestion", "acme-api", "", "", "rejected", "no", day(1))
	f.decideOn(t, "agent-suggestion", "acme-api", "main", "accept", "rejected", "no", day(1))
	f.decideOn(t, "other-project", "other", "ai-review", "accept", "rejected", "no", day(1))
	f.decideOn(t, "too-old", "acme-api", "ai-review", "accept", "rejected", "no", day(91))
	// The redact of migration 0013 is the one update the table allows.
	execT(t, s, `UPDATE learning_decisions SET note = ? WHERE id = ?`, RedactMarker, f.decided["redacted"])

	got, err := ListAnsweredDecisions(ctx, s, "acme-api", "ai-review", now.AddDate(0, 0, -90), 20)
	if err != nil {
		t.Fatal(err)
	}
	wantOrder := []string{"accept-rejected", "reject-accepted", "defer-applied", "accept-retired", "redacted"}
	if len(got) != len(wantOrder) {
		t.Fatalf("%d decisions, want %d: %+v", len(got), len(wantOrder), got)
	}
	type flags struct{ rejected, overridden bool }
	wantFlags := map[string]flags{
		"accept-rejected": {true, true}, "reject-accepted": {false, true},
		"defer-applied": {false, true}, "accept-retired": {false, true}, "redacted": {true, true},
	}
	for i, name := range wantOrder {
		g := got[i]
		if g.DecisionID != f.decided[name] || g.LearningID != f.learn[name] || g.RecommendationID != f.rec[name] {
			t.Errorf("row %d = decision %d learning %d suggestion %d, want those of %s", i, g.DecisionID, g.LearningID, g.RecommendationID, name)
		}
		if w := wantFlags[name]; g.Rejected != w.rejected || g.Overridden != w.overridden {
			t.Errorf("%s: rejected %v overridden %v, want %v", name, g.Rejected, g.Overridden, w)
		}
	}
	if got[0].Verdict != "accept" || got[0].Status != "rejected" || got[0].Note != "wrong" || !got[0].DecidedAt.Equal(day(2)) {
		t.Errorf("first row = %+v, want verdict accept, status rejected, its note and time", got[0])
	}
	if got[4].Note != "" || got[4].DecisionID != f.decided["redacted"] {
		t.Errorf("the redacted decision = %+v, want its note empty and the decision kept", got[4])
	}

	// The limit keeps the newest.
	if two, err := ListAnsweredDecisions(ctx, s, "acme-api", "ai-review", now.AddDate(0, 0, -90), 2); err != nil || len(two) != 2 ||
		two[0].DecisionID != f.decided["accept-rejected"] || two[1].DecisionID != f.decided["reject-accepted"] {
		t.Errorf("with a limit of 2: %+v, %v; want the two newest", two, err)
	}
	// A shorter window leaves the older ones out; a longer one brings in nothing that is not there (the 91-day row is
	// reached only by a window past it).
	if short, _ := ListAnsweredDecisions(ctx, s, "acme-api", "ai-review", day(3).Add(-time.Second), 20); len(short) != 2 {
		t.Errorf("a window of 3 days gives %d decisions, want 2", len(short))
	}
	if long, _ := ListAnsweredDecisions(ctx, s, "acme-api", "ai-review", now.AddDate(0, 0, -100), 20); len(long) != 6 {
		t.Errorf("a window of 100 days gives %d decisions, want 6 (the 91-day one is back)", len(long))
	}
	// The other agent's suggestion is read when that agent is asked for, and the other project's by its name.
	if m, _ := ListAnsweredDecisions(ctx, s, "acme-api", "main", now.AddDate(0, 0, -90), 20); len(m) != 1 || m[0].DecisionID != f.decided["agent-suggestion"] {
		t.Errorf("decisions on main's suggestions = %+v, want the one", m)
	}
	if o, _ := ListAnsweredDecisions(ctx, s, "other", "ai-review", now.AddDate(0, 0, -90), 20); len(o) != 1 || o[0].DecisionID != f.decided["other-project"] {
		t.Errorf("decisions of project other = %+v, want the one", o)
	}
	if _, err := ListAnsweredDecisions(ctx, s, "acme-api", "ai-review", now, 0); err == nil {
		t.Error("a limit of 0 was accepted")
	}
}

// TestLearningDecisionRecommendationID: a decision stores the suggestion it answered and the history reads it
// back; one with none reads as nil; the database refuses a suggestion that does not exist, and the append-only
// trigger refuses to change the id even in the update that redacts the note.
func TestLearningDecisionRecommendationID(t *testing.T) {
	s := openTemp(t)
	ctx := context.Background()
	f := newAnsweredFixture(s)
	seedProjects(t, s, "acme-api")
	f.decideOn(t, "answered", "acme-api", "ai-review", "accept", "accepted", "n", t0)
	f.decideOn(t, "plain", "acme-api", "", "", "accepted", "n", t0)

	h, err := ListLearningDecisions(ctx, s, f.learn["answered"])
	if err != nil || len(h) != 1 || h[0].RecommendationID == nil || *h[0].RecommendationID != f.rec["answered"] {
		t.Fatalf("history of the answered learning = %+v, %v; want the suggestion id %d", h, err, f.rec["answered"])
	}
	if h, err := ListLearningDecisions(ctx, s, f.learn["plain"]); err != nil || len(h) != 1 || h[0].RecommendationID != nil {
		t.Errorf("history of the plain learning = %+v, %v; want no suggestion id", h, err)
	}
	err = s.WithTx(ctx, func(q Querier) error {
		_, err := InsertLearningDecision(ctx, q, LearningDecisionRow{LearningID: f.learn["plain"], Status: "retired", DecidedBy: "ops", DecidedAt: t0, RecommendationID: ptr(int64(9999))})
		return err
	})
	if err == nil {
		t.Error("a decision that answered a suggestion that does not exist was stored")
	}
	for name, stmt := range map[string]string{
		"the id alone":            `UPDATE learning_decisions SET recommendation_id = NULL WHERE id = ?`,
		"the id with the marker":  `UPDATE learning_decisions SET note = '[redacted]', recommendation_id = NULL WHERE id = ?`,
		"the id to another value": `UPDATE learning_decisions SET note = '[redacted]', recommendation_id = ? WHERE id = ?`,
	} {
		args := []any{f.decided["answered"]}
		if strings.Contains(stmt, "= ? WHERE") {
			args = []any{f.rec["plain"], f.decided["answered"]}
		}
		if _, err := s.db.ExecContext(ctx, stmt, args...); err == nil || !strings.Contains(err.Error(), "append-only") {
			t.Errorf("update of %s: err = %v, want the append-only refusal", name, err)
		}
	}
	if _, err := s.db.ExecContext(ctx, `UPDATE learning_decisions SET note = '[redacted]' WHERE id = ?`, f.decided["answered"]); err != nil {
		t.Errorf("the redact of the note alone: %v", err)
	}
}
