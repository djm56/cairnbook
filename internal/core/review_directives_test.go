package core_test

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/djm56/cairnbook/internal/core"
	"github.com/djm56/cairnbook/internal/store"
)

// The directive review and the operator's decisions as the review reads them (M6.8 items 7 and 9;
// review_directives.go), and the two writes that the review's own run adds on the learning side: the model of a
// suggestion and the suggestion a decision answered.

// reviewSuggests writes a suggestion of the AI review through ReviewRecommend, and returns the id of the
// learning's newest recommendation.
func reviewSuggests(t *testing.T, s *core.Local, st *store.Store, project string, id int64, verdict core.Suggestion) int64 {
	t.Helper()
	entry := core.ReviewEntry{LearningID: id, Verdict: verdict, Reason: "a reason"}
	if err := s.ReviewRecommend(context.Background(), project, entry, "", "a-model"); err != nil {
		t.Fatalf("ReviewRecommend: %v", err)
	}
	return newestRecommendation(t, st, id)
}

// newestRecommendation returns the id of the newest recommendation of learning id.
func newestRecommendation(t *testing.T, st *store.Store, id int64) int64 {
	t.Helper()
	recs := must(store.LatestRecommendations(context.Background(), st, []int64{id}))(t)
	r, ok := recs[id]
	if !ok {
		t.Fatalf("learning %d has no recommendation", id)
	}
	return r.ID
}

// decisionRows reads the decision history of learning id.
func decisionRows(t *testing.T, st *store.Store, id int64) []store.LearningDecisionRow {
	t.Helper()
	return must(store.ListLearningDecisions(context.Background(), st, id))(t)
}

// TestReviewRecommendStoresTheModel: the model the run passes is stored on the suggestion, an agent's suggestion
// carries none, and a model name over 200 characters is refused with nothing written.
func TestReviewRecommendStoresTheModel(t *testing.T) {
	s, st := reviewLocal(t)
	seedProject(t, st, projA)
	ai := addLearning(t, s, mainCtx(), "ai", "b", "")
	agentOne := addLearning(t, s, mainCtx(), "agent", "b", "")
	long := addLearning(t, s, mainCtx(), "long", "b", "")

	reviewSuggests(t, s, st, projA, ai.ID, core.SuggestAccept)
	must(s.LearningRecommend(mainCtx(), core.LearningRecommendRequest{ID: agentOne.ID, Verdict: core.SuggestReject, Reason: "r"}))(t)
	recs := must(store.LatestRecommendations(context.Background(), st, []int64{ai.ID, agentOne.ID}))(t)
	if recs[ai.ID].Model != "a-model" || recs[ai.ID].Agent != core.ReviewAgent {
		t.Errorf("the review's suggestion = %+v, want agent %s and model a-model", recs[ai.ID], core.ReviewAgent)
	}
	if recs[agentOne.ID].Model != "" {
		t.Errorf("an agent's suggestion has the model %q, want none", recs[agentOne.ID].Model)
	}
	err := s.ReviewRecommend(context.Background(), projA, reviewEntry(long.ID), "", strings.Repeat("m", 201))
	if core.KindOf(err) != core.KindInvalid {
		t.Errorf("a model of 201 characters: %v, want invalid", err)
	}
	if recs := must(store.LatestRecommendations(context.Background(), st, []int64{long.ID}))(t); len(recs) != 0 {
		t.Errorf("a refused call wrote %+v", recs)
	}
	if err := s.ReviewRecommend(context.Background(), projA, reviewEntry(long.ID), "", strings.Repeat("m", 200)); err != nil {
		t.Errorf("a model of 200 characters: %v, want it stored", err)
	}
}

// TestLearningDecideRecordsTheSuggestionItAnswered: the first decision of a proposed learning stores the id of its
// newest suggestion, whoever made it, and none when there is none; a deferral and the decision after it store the
// suggestion too; a re-decision of a decided learning stores none, and so does the applied row of from_learning.
func TestLearningDecideRecordsTheSuggestionItAnswered(t *testing.T) {
	s, st := reviewLocal(t)
	seedProject(t, st, projA)

	// The newest suggestion is the one answered, whichever agent wrote it.
	l1 := addLearning(t, s, mainCtx(), "one", "b", "")
	reviewSuggests(t, s, st, projA, l1.ID, core.SuggestReject)
	must(s.LearningRecommend(as(projA, "reviewer"), core.LearningRecommendRequest{ID: l1.ID, Verdict: core.SuggestAccept, Reason: "r"}))(t)
	newest := newestRecommendation(t, st, l1.ID)
	decide(t, s, l1.ID, core.LearningAccepted, "")
	rows := decisionRows(t, st, l1.ID)
	if len(rows) != 1 || rows[0].RecommendationID == nil || *rows[0].RecommendationID != newest {
		t.Fatalf("decision of learning 1 = %+v, want the newest suggestion %d", rows, newest)
	}

	// No suggestion: none stored.
	l2 := addLearning(t, s, mainCtx(), "two", "b", "")
	decide(t, s, l2.ID, core.LearningRejected, "")
	if rows := decisionRows(t, st, l2.ID); len(rows) != 1 || rows[0].RecommendationID != nil {
		t.Errorf("decision with no suggestion = %+v, want no suggestion id", rows)
	}

	// A deferral answers the suggestion, and so does the decision after it (the learning was proposed throughout).
	l3 := addLearning(t, s, mainCtx(), "three", "b", "")
	rec3 := reviewSuggests(t, s, st, projA, l3.ID, core.SuggestDefer)
	decide(t, s, l3.ID, core.LearningDeferred, "later")
	decide(t, s, l3.ID, core.LearningRejected, "")
	rows = decisionRows(t, st, l3.ID)
	if len(rows) != 2 || rows[0].RecommendationID == nil || *rows[0].RecommendationID != rec3 ||
		rows[1].RecommendationID == nil || *rows[1].RecommendationID != rec3 {
		t.Errorf("decisions of learning 3 = %+v, want both to answer suggestion %d", rows, rec3)
	}

	// A re-decision answers none: the first decision did. The applied row of from_learning answers none either (a ratified proposal is tested below).
	decide(t, s, l1.ID, core.LearningRetired, "no longer true")
	rows = decisionRows(t, st, l1.ID)
	if len(rows) != 2 || rows[1].Status != "retired" || rows[1].RecommendationID != nil {
		t.Errorf("re-decision of learning 1 = %+v, want a second row with no suggestion id", rows)
	}
	l4 := addLearning(t, s, mainCtx(), "four", "b", "")
	rec4 := reviewSuggests(t, s, st, projA, l4.ID, core.SuggestAccept)
	decide(t, s, l4.ID, core.LearningAccepted, "")
	must(s.DirectiveRatify(opCtx(), core.DirectiveRatifyRequest{FromLearning: &l4.ID, Scope: core.ScopeGlobal, Title: "t", Rule: "r"}))(t)
	rows = decisionRows(t, st, l4.ID)
	if len(rows) != 2 || rows[0].Status != "accepted" || rows[0].RecommendationID == nil || *rows[0].RecommendationID != rec4 ||
		rows[1].Status != "applied" || rows[1].RecommendationID != nil {
		t.Errorf("decisions of learning 4 = %+v, want accepted answering %d, then applied answering none", rows, rec4)
	}
}

// TestRatifyProposalRecordsTheSuggestionItAnswered: ratifying a directive proposal that cites a proposed learning
// applies it as that learning's first decision, so the applied row stores the learning's newest suggestion; one
// that cites an already accepted learning appends an applied row with none, since the acceptance answered it.
func TestRatifyProposalRecordsTheSuggestionItAnswered(t *testing.T) {
	s, st := reviewLocal(t)
	seedProject(t, st, projA)

	proposed := addLearning(t, s, mainCtx(), "proposed", "b", "")
	recProposed := reviewSuggests(t, s, st, projA, proposed.ID, core.SuggestReject)
	accepted := addLearning(t, s, mainCtx(), "accepted", "b", "")
	reviewSuggests(t, s, st, projA, accepted.ID, core.SuggestAccept)
	decide(t, s, accepted.ID, core.LearningAccepted, "")

	prop := must(s.DirectivePropose(mainCtx(), core.DirectiveProposeRequest{
		Scope: core.ScopeGlobal, Title: "p", Rule: "r", Evidence: core.Evidence{Learnings: []int64{proposed.ID, accepted.ID}},
	}))(t)
	must(s.DirectiveRatify(opCtx(), core.DirectiveRatifyRequest{FromProposal: &prop.ID, Scope: core.ScopeGlobal, Title: "p", Rule: "r"}))(t)

	rows := decisionRows(t, st, proposed.ID)
	if len(rows) != 1 || rows[0].Status != "applied" || rows[0].RecommendationID == nil || *rows[0].RecommendationID != recProposed {
		t.Errorf("decisions of the proposed learning = %+v, want one applied row answering suggestion %d", rows, recProposed)
	}
	rows = decisionRows(t, st, accepted.ID)
	if len(rows) != 2 || rows[0].Status != "accepted" || rows[0].RecommendationID == nil ||
		rows[1].Status != "applied" || rows[1].RecommendationID != nil {
		t.Errorf("decisions of the accepted learning = %+v, want accepted answering a suggestion, then applied answering none", rows)
	}
}

// TestReviewDecisionHistory: the history holds the final decisions of the project's learnings that overrode a
// suggestion of the AI review, newest first, with the suggestion id and verdict and the note; it leaves out an
// agreement (a rejection of a suggestion to reject too), a suggestion only deferred, a decision on another
// agent's suggestion or none, another project's, one past 90 days; a deferral followed by a decision is one entry;
// a note that was redacted or matches a secret pattern comes back empty with the decision kept; it holds at most
// 20; a bad project is refused.
func TestReviewDecisionHistory(t *testing.T) {
	ctx := context.Background()
	s, st := reviewLocal(t)
	seedProject(t, st, projA)
	seedProject(t, st, projB)

	suggestAndDecide := func(project, title string, verdict core.Suggestion, status core.LearningStatus, note string) (core.Learning, int64) {
		t.Helper()
		l := addLearning(t, s, as(project, "main"), title, "b", "")
		rec := reviewSuggests(t, s, st, project, l.ID, verdict)
		decide(t, s, l.ID, status, note)
		return *l, rec
	}
	suggestAndDecide(projA, "refusal", core.SuggestReject, core.LearningRejected, "already covered")
	override, overrideRec := suggestAndDecide(projA, "override", core.SuggestAccept, core.LearningRetired, "too narrow")
	suggestAndDecide(projA, "agreement", core.SuggestAccept, core.LearningAccepted, "")
	suggestAndDecide(projB, "elsewhere", core.SuggestAccept, core.LearningRejected, "")
	byAgent := addLearning(t, s, mainCtx(), "by an agent", "b", "")
	must(s.LearningRecommend(as(projA, "reviewer"), core.LearningRecommendRequest{ID: byAgent.ID, Verdict: core.SuggestAccept, Reason: "r"}))(t)
	decide(t, s, byAgent.ID, core.LearningRejected, "")
	none := addLearning(t, s, mainCtx(), "unsuggested", "b", "")
	decide(t, s, none.ID, core.LearningRejected, "")
	redacted, redactedRec := suggestAndDecide(projA, "redacted", core.SuggestAccept, core.LearningRejected, "a secret")
	if _, err := st.ExecContext(ctx, `UPDATE learning_decisions SET note = ? WHERE learning_id = ?`, store.RedactMarker, redacted.ID); err != nil {
		t.Fatal(err)
	}
	// A note that matches a secret pattern is dropped like a redacted one, and the decision stays.
	leaky, _ := suggestAndDecide(projA, "leaky note", core.SuggestAccept, core.LearningRejected, "the key is "+fakeToken("d"))
	// A deferral is no decision: a suggestion only deferred is out, and one deferred and then rejected is in once.
	suggestAndDecide(projA, "deferred only", core.SuggestAccept, core.LearningDeferred, "later")
	deferred := addLearning(t, s, as(projA, "main"), "deferred then rejected", "b", "")
	deferredRec := reviewSuggests(t, s, st, projA, deferred.ID, core.SuggestAccept)
	decide(t, s, deferred.ID, core.LearningDeferred, "later")
	decide(t, s, deferred.ID, core.LearningRejected, "not now")
	// A decision from 100 days ago, written straight to the store since core stamps decisions with its own clock.
	old := addLearning(t, s, mainCtx(), "old", "b", "")
	oldRec := reviewSuggests(t, s, st, projA, old.ID, core.SuggestAccept)
	if err := st.WithTx(ctx, func(q store.Querier) error {
		_, err := store.InsertLearningDecision(ctx, q, store.LearningDecisionRow{
			LearningID: old.ID, Status: "rejected", Note: "long ago", DecidedBy: "ops",
			DecidedAt: time.Now().UTC().AddDate(0, 0, -100), RecommendationID: &oldRec,
		})
		return err
	}); err != nil {
		t.Fatal(err)
	}

	got, err := s.ReviewDecisionHistory(ctx, projA)
	if err != nil {
		t.Fatal(err)
	}
	// Left out: the refusal agreed with a suggestion to reject (it corrects nothing), and the suggestion that was
	// only deferred.
	if len(got) != 4 {
		t.Fatalf("history = %+v, want the deferred-then-rejected, the leaky-note, the redacted and the override decisions", got)
	}
	// Newest first.
	if g := got[0]; g.LearningID != deferred.ID || g.RecommendationID != deferredRec || g.Decision != core.LearningRejected || g.Note != "not now" {
		t.Errorf("first = %+v, want the rejection that followed the deferral, not the deferral", g)
	}
	if g := got[1]; g.LearningID != leaky.ID || g.Note != "" || !g.Rejected || !g.Overridden {
		t.Errorf("second = %+v, want the decision whose note matched a secret pattern, with no note", g)
	}
	if got[2].LearningID != redacted.ID || got[2].Note != "" || got[2].RecommendationID != redactedRec || !got[2].Rejected || !got[2].Overridden {
		t.Errorf("third = %+v, want the redacted decision with no note, its suggestion and both flags", got[2])
	}
	if g := got[3]; g.LearningID != override.ID || g.RecommendationID != overrideRec || g.Decision != core.LearningRetired ||
		g.Verdict != core.SuggestAccept || g.Rejected || !g.Overridden || g.Note != "too narrow" || g.DecisionID == 0 || g.At.IsZero() {
		t.Errorf("fourth = %+v, want the override of an accept by a retire, with its note", g)
	}

	// The limit: more than 20 rejections give 20, the newest.
	for i := 0; i < 22; i++ {
		suggestAndDecide(projA, fmt.Sprintf("bulk %d", i), core.SuggestAccept, core.LearningRejected, "n")
	}
	got, err = s.ReviewDecisionHistory(ctx, projA)
	if err != nil || len(got) != core.ReviewDecisionLimit {
		t.Fatalf("history of a busy project = %d, %v; want %d", len(got), err, core.ReviewDecisionLimit)
	}
	for _, g := range got {
		if g.LearningID == override.ID {
			t.Error("the oldest decision is still in a full page: the newest should be kept")
		}
	}

	for _, bad := range []string{"", "Not A Name"} {
		if _, err := s.ReviewDecisionHistory(ctx, bad); core.KindOf(err) != core.KindInvalid {
			t.Errorf("history of project %q: %v, want invalid", bad, err)
		}
	}
	if got, err := s.ReviewDecisionHistory(ctx, "no-such-project"); err != nil || len(got) != 0 {
		t.Errorf("history of a project with nothing = %v, %v; want empty", got, err)
	}
}

// TestReviewDecisionHistoryCountsTheLearningsFinalDecision: every decision is made through LearningDecide, as in
// production, where a re-decision of a decided learning stores no suggestion id. The learning's latest decision
// that is not a deferral is the one that counts, judged against the suggestion its first decision (or a deferral)
// answered: a rejection that was re-decided into the accept the review suggested is out, an agreement that was
// re-decided into a rejection is in (as a rejection of an accept), a deferral and then a rejection is in, a
// deferral only is out, a rejection of a suggestion to reject is out, and a learning is one entry whatever its
// number of decisions.
func TestReviewDecisionHistoryCountsTheLearningsFinalDecision(t *testing.T) {
	ctx := context.Background()
	s, st := reviewLocal(t)
	seedProject(t, st, projA)

	type step struct {
		status core.LearningStatus
		note   string
	}
	cases := []struct {
		name    string
		verdict core.Suggestion
		steps   []step
		wantIn  bool
		want    core.LearningStatus // the status of the entry, when it is in
	}{
		{"reject then re-accept", core.SuggestAccept, []step{{core.LearningRejected, "no"}, {core.LearningAccepted, "I was wrong"}}, false, ""},
		{"accept agreed then re-reject", core.SuggestAccept, []step{{core.LearningAccepted, ""}, {core.LearningRejected, "it no longer holds"}}, true, core.LearningRejected},
		{"defer then reject", core.SuggestAccept, []step{{core.LearningDeferred, "later"}, {core.LearningRejected, "not now"}}, true, core.LearningRejected},
		{"defer only", core.SuggestAccept, []step{{core.LearningDeferred, "later"}}, false, ""},
		{"reject of reject", core.SuggestReject, []step{{core.LearningRejected, "not useful"}}, false, ""},
		{"override then a different override", core.SuggestAccept, []step{{core.LearningRejected, "no"}, {core.LearningRetired, "gone"}}, true, core.LearningRetired},
		{"reject of reject, re-accepted", core.SuggestReject, []step{{core.LearningRejected, "no"}, {core.LearningAccepted, "changed my mind"}}, true, core.LearningAccepted},
		{"override re-decided into the agreement", core.SuggestReject, []step{{core.LearningAccepted, ""}, {core.LearningRejected, "after all"}}, false, ""},
		{"defer, accept agreed, then re-reject", core.SuggestAccept, []step{{core.LearningDeferred, "later"}, {core.LearningAccepted, ""}, {core.LearningRejected, "undone"}}, true, core.LearningRejected},
	}
	type made struct{ learning, rec int64 }
	ids := map[string]made{}
	for _, c := range cases {
		l := addLearning(t, s, as(projA, "main"), c.name, "b", "")
		rec := reviewSuggests(t, s, st, projA, l.ID, c.verdict)
		for _, stp := range c.steps {
			decide(t, s, l.ID, stp.status, stp.note)
		}
		ids[c.name] = made{l.ID, rec}
	}

	got, err := s.ReviewDecisionHistory(ctx, projA)
	if err != nil {
		t.Fatal(err)
	}
	byLearning := map[int64]core.ReviewDecision{}
	for _, g := range got {
		if _, dup := byLearning[g.LearningID]; dup {
			t.Errorf("learning %d is in the history twice: %+v", g.LearningID, got)
		}
		byLearning[g.LearningID] = g
	}
	in := 0
	for _, c := range cases {
		m := ids[c.name]
		g, ok := byLearning[m.learning]
		if ok != c.wantIn {
			t.Errorf("%s: in the history = %v, want %v (%+v)", c.name, ok, c.wantIn, g)
			continue
		}
		if !ok {
			continue
		}
		in++
		last := c.steps[len(c.steps)-1]
		if g.Decision != c.want || g.Note != last.note || g.RecommendationID != m.rec || g.Verdict != c.verdict || !g.Overridden || g.Rejected != (c.want == core.LearningRejected) {
			t.Errorf("%s: entry = %+v, want %s with the note %q, the suggestion %d and verdict %s", c.name, g, c.want, last.note, m.rec, c.verdict)
		}
	}
	if len(got) != in {
		t.Errorf("history has %d entries, want the %d that are in: %+v", len(got), in, got)
	}
}

// TestDecisionHistoryIsInNoLearningsInputHash: a new decision that enters the history changes the history and
// changes no other learning's input hash, so an unchanged learning is not sent to the model again because of it
// (item 9: the history is a document of the run, not part of a learning's input).
func TestDecisionHistoryIsInNoLearningsInputHash(t *testing.T) {
	ctx := context.Background()
	s, st := reviewLocal(t)
	seedProject(t, st, projA)
	watched := addLearning(t, s, as(projA, "main"), "retry with exponential back-off", "a body", "")
	other := addLearning(t, s, as(projA, "main"), "pin the container base image", "another body", "")

	before := inputFor(t, must(s.ReviewInputs(ctx, projA))(t), watched.ID).Hash
	historyBefore := must(s.ReviewDecisionHistory(ctx, projA))(t)

	reviewSuggests(t, s, st, projA, other.ID, core.SuggestAccept)
	decide(t, s, other.ID, core.LearningRejected, "not for us")

	if history := must(s.ReviewDecisionHistory(ctx, projA))(t); len(history) != len(historyBefore)+1 {
		t.Fatalf("history = %+v, want the new decision in it", history)
	}
	if after := inputFor(t, must(s.ReviewInputs(ctx, projA))(t), watched.ID).Hash; after != before {
		t.Errorf("a learning's input hash changed from %s to %s when a decision entered the history", before, after)
	}
}

// directiveFixture is a database with two projects and directives: global D-0001, project directives of projA
// (D-0002) and projB (D-0003), an agent directive (D-0004) and a retired global one (D-0005).
func directiveFixture(t *testing.T) (*core.Local, *store.Store) {
	t.Helper()
	s, st := reviewLocal(t)
	seedProject(t, st, projA)
	seedProject(t, st, projB)
	ratify := func(req core.DirectiveRatifyRequest) {
		t.Helper()
		req.Title, req.Rule = "t", "r"
		must(s.DirectiveRatify(opCtx(), req))(t)
	}
	ratify(core.DirectiveRatifyRequest{Scope: core.ScopeGlobal})
	ratify(core.DirectiveRatifyRequest{Scope: core.ScopeProject, Project: projA})
	ratify(core.DirectiveRatifyRequest{Scope: core.ScopeProject, Project: projB})
	ratify(core.DirectiveRatifyRequest{Scope: core.ScopeAgent, Agent: "developer"})
	ratify(core.DirectiveRatifyRequest{Scope: core.ScopeGlobal})
	must(s.DirectiveRetire(opCtx(), core.DirectiveRetireRequest{Code: "D-0005"}))(t)
	return s, st
}

// directiveRecs returns every row of directive_recommendations as the store lists it for directive code.
func directiveRecs(t *testing.T, s *core.Local, st *store.Store, code string) []store.DirectiveRecommendationRow {
	t.Helper()
	d := must(store.GetDirectiveByCode(context.Background(), st, code))(t)
	return must(store.ListDirectiveRecommendations(context.Background(), st, d.ID, 50))(t)
}

// TestReviewDirectiveRecommendWritesAsTheReviewAndChangesNoDirective: each reach writes its suggestion as the
// reserved agent with the verdict, reason, cites, merge target, model and hash, and the directive is as it was.
func TestReviewDirectiveRecommendWritesAsTheReviewAndChangesNoDirective(t *testing.T) {
	ctx := context.Background()
	s, st := directiveFixture(t)
	hash := strings.Repeat("d", 64)
	cites := core.Cites{Learnings: []int64{3}, Tasks: []string{"task-20261207-06"}, Directives: []string{"D-0001"}}

	// A project's directive, a global one, an agent one and a merge of a project directive into a global one.
	for _, c := range []struct {
		project string
		entry   core.ReviewDirectiveEntry
	}{
		{projA, core.ReviewDirectiveEntry{Code: "D-0002", Verdict: core.SuggestRetire, Reason: "contradicted", Cites: cites}},
		{"", core.ReviewDirectiveEntry{Code: "D-0001", Verdict: core.SuggestReaffirm, Reason: "still holds"}},
		{"", core.ReviewDirectiveEntry{Code: "D-0004", Verdict: core.SuggestReword, Reason: "too vague"}},
		{projA, core.ReviewDirectiveEntry{Code: "D-0002", Verdict: core.SuggestMerge, MergeInto: "D-0001", Reason: "says the same"}},
	} {
		if err := s.ReviewDirectiveRecommend(ctx, c.project, c.entry, hash, "a-model"); err != nil {
			t.Fatalf("%+v: %v", c.entry, err)
		}
	}
	d1 := must(store.GetDirectiveByCode(ctx, st, "D-0001"))(t)
	recs := directiveRecs(t, s, st, "D-0002")
	if len(recs) != 2 {
		t.Fatalf("D-0002 has %d suggestions, want 2 (the newer replaces the older and the older is kept)", len(recs))
	}
	merge := recs[0]
	if merge.Verdict != "merge" || merge.MergeInto == nil || *merge.MergeInto != d1.ID || merge.Agent != core.ReviewAgent ||
		merge.Model != "a-model" || merge.InputHash != hash || merge.Reason != "says the same" || merge.Cites != "{}" {
		t.Errorf("the merge suggestion = %+v, want agent %s, merge into D-0001, the model, the hash and no cites", merge, core.ReviewAgent)
	}
	if older := recs[1]; older.Verdict != "retire" || older.MergeInto != nil || !strings.Contains(older.Cites, `"task-20261207-06"`) || !strings.Contains(older.Cites, `"D-0001"`) {
		t.Errorf("the retire suggestion = %+v, want no merge target and its cites", older)
	}
	if n := len(directiveRecs(t, s, st, "D-0001")); n != 1 {
		t.Errorf("D-0001 has %d suggestions, want 1", n)
	}
	// Nothing about a directive changed.
	for _, code := range []string{"D-0001", "D-0002", "D-0004"} {
		if d := must(store.GetDirectiveByCode(ctx, st, code))(t); d.Status != "active" || d.RetiredAt != nil {
			t.Errorf("directive %s = %+v after a suggestion, want it active", code, d)
		}
	}
}

// TestReviewDirectiveRecommendHoldsTheSuggestionToRules: a directive outside the reach of the call, one that does not
// exist or is retired, a bad code, verdict, merge target, reason, cites, hash, model and project name are all
// refused and nothing is written.
func TestReviewDirectiveRecommendHoldsTheSuggestionToRules(t *testing.T) {
	ctx := context.Background()
	s, st := directiveFixture(t)
	retire := func(code string) core.ReviewDirectiveEntry {
		return core.ReviewDirectiveEntry{Code: code, Verdict: core.SuggestRetire, Reason: "r"}
	}
	with := func(e core.ReviewDirectiveEntry, f func(*core.ReviewDirectiveEntry)) core.ReviewDirectiveEntry {
		f(&e)
		return e
	}
	cases := []struct {
		name    string
		project string
		entry   core.ReviewDirectiveEntry
		hash    string
		model   string
		kind    core.Kind
	}{
		{"a global directive in a project call", projA, retire("D-0001"), "", "", core.KindNotFound},
		{"a project directive in the run-wide call", "", retire("D-0002"), "", "", core.KindNotFound},
		{"another project's directive", projA, retire("D-0003"), "", "", core.KindNotFound},
		{"an agent directive in a project call", projA, retire("D-0004"), "", "", core.KindNotFound},
		{"a directive that does not exist", "", retire("D-9999"), "", "", core.KindNotFound},
		{"a retired directive", "", retire("D-0005"), "", "", core.KindRefused},
		{"a code that is not one", "", retire("X-1"), "", "", core.KindInvalid},
		{"a verdict that is not one", "", with(retire("D-0001"), func(e *core.ReviewDirectiveEntry) { e.Verdict = "delete" }), "", "", core.KindInvalid},
		{"a learning verdict", "", with(retire("D-0001"), func(e *core.ReviewDirectiveEntry) { e.Verdict = "accept" }), "", "", core.KindInvalid},
		{"a merge with no target", "", with(retire("D-0001"), func(e *core.ReviewDirectiveEntry) { e.Verdict = core.SuggestMerge }), "", "", core.KindInvalid},
		{"a target on another verdict", "", with(retire("D-0001"), func(e *core.ReviewDirectiveEntry) { e.MergeInto = "D-0004" }), "", "", core.KindInvalid},
		{"a merge into itself", "", with(retire("D-0001"), func(e *core.ReviewDirectiveEntry) { e.Verdict, e.MergeInto = core.SuggestMerge, "D-0001" }), "", "", core.KindInvalid},
		{"a merge target that is not a code", "", with(retire("D-0001"), func(e *core.ReviewDirectiveEntry) { e.Verdict, e.MergeInto = core.SuggestMerge, "one" }), "", "", core.KindInvalid},
		{"a merge target that does not exist", "", with(retire("D-0001"), func(e *core.ReviewDirectiveEntry) { e.Verdict, e.MergeInto = core.SuggestMerge, "D-9999" }), "", "", core.KindNotFound},
		{"a merge target that is retired", "", with(retire("D-0001"), func(e *core.ReviewDirectiveEntry) { e.Verdict, e.MergeInto = core.SuggestMerge, "D-0005" }), "", "", core.KindRefused},
		{"a merge target of another project", projA, with(retire("D-0002"), func(e *core.ReviewDirectiveEntry) { e.Verdict, e.MergeInto = core.SuggestMerge, "D-0003" }), "", "", core.KindNotFound},
		{"a project target in the run-wide call", "", with(retire("D-0001"), func(e *core.ReviewDirectiveEntry) { e.Verdict, e.MergeInto = core.SuggestMerge, "D-0002" }), "", "", core.KindNotFound},
		{"a blank reason", "", with(retire("D-0001"), func(e *core.ReviewDirectiveEntry) { e.Reason = " " }), "", "", core.KindInvalid},
		{"a reason that is too long", "", with(retire("D-0001"), func(e *core.ReviewDirectiveEntry) { e.Reason = strings.Repeat("x", core.MaxReasonRunes+1) }), "", "", core.KindInvalid},
		{"a bad cite", "", with(retire("D-0001"), func(e *core.ReviewDirectiveEntry) { e.Cites = core.Cites{Tasks: []string{"t1"}} }), "", "", core.KindInvalid},
		{"a hash of the wrong form", "", retire("D-0001"), "ABC", "", core.KindInvalid},
		{"a model that is too long", "", retire("D-0001"), "", strings.Repeat("m", 201), core.KindInvalid},
		{"a project that is not a name", "Not A Name", retire("D-0002"), "", "", core.KindInvalid},
	}
	for _, c := range cases {
		if err := s.ReviewDirectiveRecommend(ctx, c.project, c.entry, c.hash, c.model); core.KindOf(err) != c.kind {
			t.Errorf("%s: error %v, want kind %v", c.name, err, c.kind)
		}
	}
	var n int
	if err := st.QueryRowContext(ctx, `SELECT COUNT(*) FROM directive_recommendations`).Scan(&n); err != nil || n != 0 {
		t.Errorf("directive_recommendations holds %d rows after the refused calls, %v; want none", n, err)
	}
	// A project directive may merge into a global one, which the run-wide call may merge into another global one.
	okMerge := core.ReviewDirectiveEntry{Code: "D-0002", Verdict: core.SuggestMerge, MergeInto: "D-0001", Reason: "r"}
	if err := s.ReviewDirectiveRecommend(ctx, projA, okMerge, "", ""); err != nil {
		t.Errorf("a project directive merged into a global one: %v", err)
	}
}
