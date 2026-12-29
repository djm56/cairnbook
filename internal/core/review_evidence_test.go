package core_test

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/djm56/cairnbook/internal/core"
	"github.com/djm56/cairnbook/internal/store"
)

// addLearning writes a proposed learning of ctx's project and returns it.
func addLearning(t *testing.T, s *core.Local, ctx context.Context, title, body, taskID string) *core.Learning {
	t.Helper()
	return must(s.LearningAdd(ctx, core.LearningAddRequest{Kind: core.LearningFinding, Title: title, Body: body, TaskID: taskID}))(t)
}

// decide sets the status of learning id as the operator.
func decide(t *testing.T, s *core.Local, id int64, status core.LearningStatus, note string) {
	t.Helper()
	must(s.LearningDecide(opCtx(), core.LearningDecideRequest{ID: id, Status: status, Note: note}))(t)
}

// closeTask starts a task with one criterion and closes it with the request that mk builds from its id.
func closeTask(t *testing.T, s *core.Local, ctx context.Context, mk func(id string) core.TaskCloseRequest) string {
	t.Helper()
	res := must(s.TaskStart(ctx, core.TaskStartRequest{Title: "t", Goal: "g", Criteria: []string{"it works"}}))(t)
	must(s.TaskClose(ctx, mk(res.ID)))(t)
	return res.ID
}

// inputFor returns the input for learning id among in.Inputs, failing the test when there is none.
func inputFor(t *testing.T, in *core.ReviewInputs, id int64) core.ReviewInput {
	t.Helper()
	for _, i := range in.Inputs {
		if i.Learning.ID == id {
			return i
		}
	}
	t.Fatalf("no input for learning %d: inputs %d, held back %v, unchanged %v", id, len(in.Inputs), in.HeldBack, in.Unchanged)
	return core.ReviewInput{}
}

// aiReviewSuggests writes a suggestion of the AI review on learning id straight through the store:
// core refuses the reserved name on every write, and the cut that writes suggestions is not built here.
func aiReviewSuggests(t *testing.T, st *store.Store, id int64) {
	t.Helper()
	err := st.WithTx(context.Background(), func(q store.Querier) error {
		_, err := store.InsertRecommendation(context.Background(), q, store.RecommendationRow{
			LearningID: id, Agent: core.ReviewAgent, Verdict: "accept", Reason: "fits", Cites: "{}",
			CreatedAt: time.Date(2026, 12, 29, 9, 0, 0, 0, time.UTC),
		})
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
}

// TestReviewInputsListsProposedNonDeferredLearnings checks which learnings are put to the review: those
// of the project that are proposed and not deferred, and not a learning that is accepted, deferred, held
// back for a secret, or of another project.
func TestReviewInputsListsProposedNonDeferredLearnings(t *testing.T) {
	s, _ := openLocal(t)
	ctx := mainCtx()
	waiting := addLearning(t, s, ctx, "waiting learning", "b", "")
	deferred := addLearning(t, s, ctx, "deferred learning", "b", "")
	decide(t, s, deferred.ID, core.LearningDeferred, "later")
	accepted := addLearning(t, s, ctx, "accepted learning", "b", "")
	decide(t, s, accepted.ID, core.LearningAccepted, "")
	leaky := addLearning(t, s, ctx, "leaky learning", "token "+fakeToken("a"), "")
	addLearning(t, s, as(projB, "main"), "other project learning", "b", "")

	got := must(s.ReviewInputs(context.Background(), projA))(t)
	if len(got.Inputs) != 1 || got.Inputs[0].Learning.ID != waiting.ID {
		t.Errorf("inputs = %+v, want only learning %d", got.Inputs, waiting.ID)
	}
	if !slices.Equal(got.HeldBack, []int64{leaky.ID}) {
		t.Errorf("held back = %v, want [%d]", got.HeldBack, leaky.ID)
	}
	if len(got.Unchanged) != 0 {
		t.Errorf("unchanged = %v, want none", got.Unchanged)
	}
	// A held-back learning is not a target, and nothing of it is in any input.
	if b, _ := json.Marshal(got.Inputs); strings.Contains(string(b), fakeToken("a")[:12]) {
		t.Errorf("a held-back learning's text is in the input: %s", b)
	}
	if _, err := s.ReviewInputs(context.Background(), " "); core.KindOf(err) != core.KindInvalid {
		t.Errorf("a blank project: error %v, want invalid", err)
	}
	if empty := must(s.ReviewInputs(context.Background(), "no-such-project"))(t); len(empty.Inputs) != 0 {
		t.Errorf("an unknown project has inputs: %+v", empty.Inputs)
	}
}

// TestReviewInputsGathersEvidence checks the three kinds of evidence the server gathers for a learning:
// the directives in force for the project, similar accepted or applied learnings of the project, and the
// source task's close record. It also checks the ids the evidence lets a reply cite.
func TestReviewInputsGathersEvidence(t *testing.T) {
	s, _ := openLocal(t)
	ctx := mainCtx()
	taskID := closeTask(t, s, ctx, func(id string) core.TaskCloseRequest {
		return core.TaskCloseRequest{
			ID: id, Outcome: core.TaskDone, Summary: "Shipped the retry.",
			Criteria: []core.CriterionOutcome{{Ord: 1, Result: core.CriterionMet, Evidence: "tested"}},
			Lessons:  []core.Lesson{{Kind: core.LessonReuse, Text: "Back off between tries", Why: "load"}},
			Mistakes: []core.Mistake{{Agent: "main", Mistake: "forgot jitter", Impact: core.ImpactLow, Correction: "added it"}},
		}
	})
	target := addLearning(t, s, ctx, "retry with exponential back-off", "Wait longer each time.", taskID)

	similar := addLearning(t, s, ctx, "exponential back-off for retries", "Double the wait.", "")
	decide(t, s, similar.ID, core.LearningAccepted, "good")
	stillProposed := addLearning(t, s, ctx, "exponential growth of waits", "b", "")
	otherProject := addLearning(t, s, as(projB, "main"), "exponential back-off elsewhere", "b", "")
	decide(t, s, otherProject.ID, core.LearningAccepted, "")

	global := must(s.DirectiveRatify(opCtx(), core.DirectiveRatifyRequest{Scope: core.ScopeGlobal, Title: "global rule", Rule: "r"}))(t)
	mine := must(s.DirectiveRatify(opCtx(), core.DirectiveRatifyRequest{Scope: core.ScopeProject, Project: projA, Title: "project rule", Rule: "r"}))(t)
	must(s.DirectiveRatify(opCtx(), core.DirectiveRatifyRequest{Scope: core.ScopeProject, Project: projB, Title: "other project rule", Rule: "r"}))(t)
	role := must(s.DirectiveRatify(opCtx(), core.DirectiveRatifyRequest{Scope: core.ScopeAgent, Agent: "reviewer", Title: "role rule", Rule: "r"}))(t)

	got := must(s.ReviewInputs(context.Background(), projA))(t)
	in := inputFor(t, got, target.ID)

	codes := []string{global.Code, mine.Code, role.Code}
	slices.Sort(codes)
	var gotCodes []string
	for _, d := range in.Directives {
		gotCodes = append(gotCodes, d.Code)
	}
	if !slices.Equal(gotCodes, codes) {
		t.Errorf("directives = %v, want %v (global, this project's and every role's; not another project's)", gotCodes, codes)
	}
	if len(in.Similar) != 1 || in.Similar[0].ID != similar.ID || in.Similar[0].DecisionNote != "good" {
		t.Errorf("similar = %+v, want only the accepted learning %d of this project (not %d or %d)", in.Similar, similar.ID, stillProposed.ID, otherProject.ID)
	}
	c := in.Close
	if c == nil || c.TaskID != taskID || c.Outcome != core.TaskDone || c.Summary != "Shipped the retry." {
		t.Fatalf("close record = %+v", c)
	}
	if len(c.Criteria) != 1 || c.Criteria[0].Criterion != "it works" || c.Criteria[0].Evidence != "tested" ||
		len(c.Lessons) != 1 || c.Lessons[0].Text != "Back off between tries" ||
		len(c.Mistakes) != 1 || c.Mistakes[0].Mistake != "forgot jitter" {
		t.Errorf("close record is missing a part of what the task closed with: %+v", c)
	}
	if in.Omitted != 0 {
		t.Errorf("omitted = %d, want 0 for clean text", in.Omitted)
	}

	// The ids a reply may cite are those of the evidence, no more.
	if !slices.Equal(in.Evidence.Directives, codes) || !slices.Equal(in.Evidence.Learnings, []int64{similar.ID}) ||
		!slices.Equal(in.Evidence.Tasks, []string{taskID}) {
		t.Errorf("evidence ids = %+v", in.Evidence)
	}
	if targets := got.Targets(); len(targets) != len(got.Inputs) {
		t.Fatalf("targets = %d, inputs = %d", len(targets), len(got.Inputs))
	}
	// A learning with no source task has no close record and cites no task.
	if bare := inputFor(t, got, stillProposed.ID); bare.Close != nil || len(bare.Evidence.Tasks) != 0 {
		t.Errorf("a learning with no source task has close evidence: %+v", bare)
	}
}

// TestReviewInputsLeavesOutTextThatMatchesASecretPattern puts a fake token in every kind of agent text
// the server gathers as evidence, and checks that none of it reaches the input, that what is clean beside
// it stays, and that the number left out is counted.
func TestReviewInputsLeavesOutTextThatMatchesASecretPattern(t *testing.T) {
	s, _ := openLocal(t)
	ctx := mainCtx()
	tok := fakeToken("c")
	taskID := closeTask(t, s, ctx, func(id string) core.TaskCloseRequest {
		return core.TaskCloseRequest{
			ID: id, Outcome: core.TaskDone, Summary: "summary " + tok,
			NoLessonsReason: "no lessons " + tok,
			Criteria:        []core.CriterionOutcome{{Ord: 1, Result: core.CriterionMet, Evidence: "evidence " + tok}},
			Lessons: []core.Lesson{
				{Kind: core.LessonReuse, Text: "a clean lesson"},
				{Kind: core.LessonReuse, Text: "t", Why: "why " + tok},
			},
			Mistakes: []core.Mistake{
				{Agent: "main", Mistake: "a clean mistake", Impact: core.ImpactLow},
				{Agent: "main", Mistake: "m", Impact: core.ImpactLow, Prevention: tok},
			},
		}
	})
	target := addLearning(t, s, ctx, "retry with exponential back-off", "b", taskID)
	leakySimilar := addLearning(t, s, ctx, "exponential back-off with a key", "body "+tok, "")
	decide(t, s, leakySimilar.ID, core.LearningAccepted, "")
	noted := addLearning(t, s, ctx, "exponential back-off, noted", "clean body", "")
	decide(t, s, noted.ID, core.LearningAccepted, "note "+tok)
	must(s.DirectiveRatify(opCtx(), core.DirectiveRatifyRequest{Scope: core.ScopeGlobal, Title: "clean directive", Rule: "r"}))(t)
	must(s.DirectiveRatify(opCtx(), core.DirectiveRatifyRequest{Scope: core.ScopeGlobal, Title: "leaky directive", Rule: "use " + tok}))(t)

	got := must(s.ReviewInputs(context.Background(), projA))(t)
	in := inputFor(t, got, target.ID)
	b, err := json.Marshal(in)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(b), tok[:12]) {
		t.Fatalf("text that matches a secret pattern is in the input: %s", b)
	}

	// What was clean stays.
	if len(in.Directives) != 1 || in.Directives[0].Title != "clean directive" {
		t.Errorf("directives = %+v, want only the clean one", in.Directives)
	}
	if len(in.Similar) != 1 || in.Similar[0].ID != noted.ID || in.Similar[0].DecisionNote != "" {
		t.Errorf("similar = %+v, want only learning %d, with its note blanked", in.Similar, noted.ID)
	}
	c := in.Close
	if c == nil || c.Summary != "" || c.NoLessonsReason != "" || len(c.Criteria) != 0 ||
		len(c.Lessons) != 1 || c.Lessons[0].Text != "a clean lesson" ||
		len(c.Mistakes) != 1 || c.Mistakes[0].Mistake != "a clean mistake" {
		t.Errorf("close record = %+v, want the clean lesson and mistake only", c)
	}
	// Left out: the directive, the similar learning, the note, the summary, the reason, the criterion, a
	// lesson and a mistake.
	if in.Omitted != 8 {
		t.Errorf("omitted = %d, want 8", in.Omitted)
	}
	// The evidence names no id of what was left out.
	if slices.Contains(in.Evidence.Learnings, leakySimilar.ID) {
		t.Errorf("evidence names learning %d, which was left out: %+v", leakySimilar.ID, in.Evidence)
	}
}

// TestReviewInputHashSkipsAnUnchangedLearning checks the hash: it is the same on every run for the same
// input, a learning is skipped once a suggestion is recorded for it and only while the input is the same,
// and a change to any evidence puts it back.
func TestReviewInputHashSkipsAnUnchangedLearning(t *testing.T) {
	s, st := openLocal(t)
	ctx := mainCtx()
	l := addLearning(t, s, ctx, "retry with exponential back-off", "b", "")
	other := addLearning(t, s, ctx, "something else entirely", "b", "")

	first := inputFor(t, must(s.ReviewInputs(context.Background(), projA))(t), l.ID)
	again := must(s.ReviewInputs(context.Background(), projA))(t)
	h1 := first.Hash
	if len(h1) != 64 || inputFor(t, again, l.ID).Hash != h1 {
		t.Fatalf("hash %q is not 64 hex characters, or differs between two runs over the same data (%q)", h1, inputFor(t, again, l.ID).Hash)
	}
	if inputFor(t, again, other.ID).Hash == h1 {
		t.Error("two different learnings have the same hash")
	}

	// A hash cannot be kept for a learning the review made no suggestion for.
	if err := s.RecordReviewInput(context.Background(), projA, l.ID, h1); core.KindOf(err) != core.KindRefused {
		t.Fatalf("record with no AI review suggestion: error %v, want refused", err)
	}
	aiReviewSuggests(t, st, l.ID)
	if err := s.RecordReviewInput(context.Background(), projA, l.ID, "not-a-hash"); core.KindOf(err) != core.KindInvalid {
		t.Errorf("record a malformed hash: error %v, want invalid", err)
	}
	if err := s.RecordReviewInput(context.Background(), projB, l.ID, h1); core.KindOf(err) != core.KindNotFound {
		t.Errorf("record from another project: error %v, want not_found", err)
	}
	if err := s.RecordReviewInput(context.Background(), projA, l.ID, h1); err != nil {
		t.Fatalf("record: %v", err)
	}
	stored, err := store.ReviewInputHashes(context.Background(), st, []int64{l.ID, other.ID})
	if err != nil || len(stored) != 1 || stored[l.ID] != h1 {
		t.Fatalf("stored hashes = %v, %v; want only learning %d with %s", stored, err, l.ID, h1)
	}

	// Skipped while nothing it was made from has changed; the other learning is still put.
	got := must(s.ReviewInputs(context.Background(), projA))(t)
	if !slices.Equal(got.Unchanged, []int64{l.ID}) || len(got.Inputs) != 1 || got.Inputs[0].Learning.ID != other.ID {
		t.Fatalf("after a suggestion: unchanged %v, inputs %d; want learning %d skipped and %d put", got.Unchanged, len(got.Inputs), l.ID, other.ID)
	}

	// New evidence (a directive in force) puts it back, with a different hash.
	must(s.DirectiveRatify(opCtx(), core.DirectiveRatifyRequest{Scope: core.ScopeProject, Project: projA, Title: "new rule", Rule: "r"}))(t)
	got = must(s.ReviewInputs(context.Background(), projA))(t)
	if len(got.Unchanged) != 0 || inputFor(t, got, l.ID).Hash == h1 {
		t.Errorf("after new evidence: unchanged %v, hash equal %v; want the learning put again with a new hash", got.Unchanged, inputFor(t, got, l.ID).Hash == h1)
	}

	// A suggestion of another agent, newer than the review's, leaves no AI review suggestion to keep a
	// hash for.
	must(s.LearningRecommend(ctx, core.LearningRecommendRequest{ID: l.ID, Verdict: core.SuggestReject, Reason: "no"}))(t)
	if err := s.RecordReviewInput(context.Background(), projA, l.ID, inputFor(t, got, l.ID).Hash); core.KindOf(err) != core.KindRefused {
		t.Errorf("record under another agent's newer suggestion: error %v, want refused", err)
	}
	// A learning that is no longer proposed keeps none either.
	decide(t, s, l.ID, core.LearningAccepted, "")
	if err := s.RecordReviewInput(context.Background(), projA, l.ID, h1); core.KindOf(err) != core.KindRefused {
		t.Errorf("record on an accepted learning: error %v, want refused", err)
	}
}

// TestReviewInputHashFollowsTheEvidence checks that a change to a similar learning, to one the search now
// finds, or to the operator's note on it changes the hash: the hash is of the input as the model gets it.
func TestReviewInputHashFollowsTheEvidence(t *testing.T) {
	s, _ := openLocal(t)
	ctx := mainCtx()
	taskID := closeTask(t, s, ctx, func(id string) core.TaskCloseRequest {
		return core.TaskCloseRequest{ID: id, Outcome: core.TaskDone, Summary: "s",
			Criteria: []core.CriterionOutcome{{Ord: 1, Result: core.CriterionMet}},
			Lessons:  []core.Lesson{{Kind: core.LessonReuse, Text: "x"}}, Mistakes: []core.Mistake{}}
	})
	l := addLearning(t, s, ctx, "retry with exponential back-off", "b", taskID)
	h1 := inputFor(t, must(s.ReviewInputs(context.Background(), projA))(t), l.ID).Hash

	sim := addLearning(t, s, ctx, "exponential back-off for retries", "b", "")
	decide(t, s, sim.ID, core.LearningAccepted, "")
	h2 := inputFor(t, must(s.ReviewInputs(context.Background(), projA))(t), l.ID).Hash
	if h2 == h1 {
		t.Error("a new similar accepted learning did not change the hash")
	}
	decide(t, s, sim.ID, core.LearningApplied, "now in use")
	h3 := inputFor(t, must(s.ReviewInputs(context.Background(), projA))(t), l.ID).Hash
	if h3 == h2 {
		t.Error("a changed similar learning did not change the hash")
	}
}
