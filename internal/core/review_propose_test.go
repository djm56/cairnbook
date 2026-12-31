package core_test

import (
	"context"
	"testing"
	"time"

	"github.com/djm56/cairnbook/internal/core"
	"github.com/djm56/cairnbook/internal/store"
)

// reviewProposal is a valid proposal citing learnings ids.
func reviewProposal(ids ...int64) core.ReviewProposal {
	return core.ReviewProposal{
		Scope: core.ScopeProject, Title: "Run the race detector", AppliesWhen: "Before merging", Rule: "Run go test -race.",
		Rationale: "Two learnings found a race late.", ReviewerCheck: "The PR says the race run passed.",
		Evidence: core.Evidence{Learnings: ids},
	}
}

// proposalsOf lists every directive proposal of projA.
func proposalsOf(t *testing.T, s *core.Local) []core.DirectiveProposal {
	t.Helper()
	return must(s.DirectiveProposalList(mainCtx(), core.DirectiveProposalListRequest{Limit: 100}))(t).Proposals
}

// TestReviewProposeWritesAsTheReviewAndSkipsACoveredGroup: a proposal is written as the reserved agent with the
// fields given, waiting for the operator, and the project is not marked as seen. A second call for the same group,
// or for a part of it, is covered by the waiting proposal and writes nothing; a group that only overlaps it is
// new. Once the waiting proposal is declined its group is no longer covered.
func TestReviewProposeWritesAsTheReviewAndSkipsACoveredGroup(t *testing.T) {
	s, st := reviewLocal(t)
	seedProject(t, st, projA)
	ctx := context.Background()
	a := addLearning(t, s, mainCtx(), "one", "b", "")
	b := addLearning(t, s, mainCtx(), "two", "b", "")
	c := addLearning(t, s, mainCtx(), "three", "b", "")

	before := must(store.GetProject(ctx, st, projA))(t)
	time.Sleep(2 * time.Millisecond) // so a moved last_seen_at would differ
	covered, err := s.ReviewPropose(ctx, projA, reviewProposal(a.ID, b.ID))
	if err != nil || covered {
		t.Fatalf("ReviewPropose = covered %v, error %v; want a write", covered, err)
	}
	got := proposalsOf(t, s)
	if len(got) != 1 || got[0].Agent != core.ReviewAgent || got[0].Status != core.ProposalProposed || got[0].Scope != core.ScopeProject ||
		got[0].Title != "Run the race detector" || len(got[0].Evidence.Learnings) != 2 {
		t.Fatalf("proposals = %+v, want one waiting proposal of %s", got, core.ReviewAgent)
	}
	if after := must(store.GetProject(ctx, st, projA))(t); !after.LastSeenAt.Equal(before.LastSeenAt) {
		t.Errorf("the project's last_seen_at moved from %v to %v: a review write is not an agent at work", before.LastSeenAt, after.LastSeenAt)
	}

	for name, ids := range map[string][]int64{"the same group": {a.ID, b.ID}, "a part of it": {b.ID}} {
		if covered, err := s.ReviewPropose(ctx, projA, reviewProposal(ids...)); err != nil || !covered {
			t.Errorf("%s: covered %v, error %v; want covered", name, covered, err)
		}
	}
	if n := len(proposalsOf(t, s)); n != 1 {
		t.Fatalf("%d proposals after the covered calls, want 1", n)
	}
	if covered, err := s.ReviewPropose(ctx, projA, reviewProposal(b.ID, c.ID)); err != nil || covered {
		t.Errorf("a group that overlaps in part: covered %v, error %v; want a write", covered, err)
	}
	if n := len(proposalsOf(t, s)); n != 2 {
		t.Fatalf("%d proposals, want 2", n)
	}

	// A declined proposal no longer covers its group.
	must(s.DirectiveProposalDecline(opCtx(), core.DirectiveProposalDeclineRequest{ID: got[0].ID, Note: "no"}))(t)
	if covered, err := s.ReviewPropose(ctx, projA, reviewProposal(a.ID, b.ID)); err != nil || covered {
		t.Errorf("after the decline: covered %v, error %v; want a write", covered, err)
	}
}

// TestReviewProposeHoldsTheProposalToTheSameRules: evidence of another project or that does not exist, a learning
// that was rejected, no evidence, more than 20 items, a bad scope, a blank title or rule and a bad project name
// are refused as DirectivePropose refuses them, and nothing is written. The reserved name stays refused on the
// agent path.
func TestReviewProposeHoldsTheProposalToTheSameRules(t *testing.T) {
	s, st := reviewLocal(t)
	seedProject(t, st, projA)
	seedProject(t, st, projB)
	ctx := context.Background()
	good := addLearning(t, s, mainCtx(), "good", "b", "")
	other := addLearning(t, s, as(projB, "main"), "other", "b", "")
	rejected := addLearning(t, s, mainCtx(), "rejected", "b", "")
	decide(t, s, rejected.ID, core.LearningRejected, "no")

	many := make([]int64, 0, 21)
	for i := int64(1); i <= 21; i++ {
		many = append(many, i)
	}
	badScope := reviewProposal(good.ID)
	badScope.Scope = "everywhere"
	noTitle := reviewProposal(good.ID)
	noTitle.Title = " "
	noRule := reviewProposal(good.ID)
	noRule.Rule = ""
	cases := []struct {
		name    string
		project string
		p       core.ReviewProposal
		kind    core.Kind
	}{
		{"a learning of another project", projA, reviewProposal(good.ID, other.ID), core.KindNotFound},
		{"a learning that does not exist", projA, reviewProposal(good.ID, 99999), core.KindNotFound},
		{"a learning that was rejected", projA, reviewProposal(good.ID, rejected.ID), core.KindRefused},
		{"no evidence", projA, reviewProposal(), core.KindInvalid},
		{"evidence over 20", projA, reviewProposal(many...), core.KindInvalid},
		{"a scope that is not one", projA, badScope, core.KindInvalid},
		{"a blank title", projA, noTitle, core.KindInvalid},
		{"a blank rule", projA, noRule, core.KindInvalid},
		{"a project that is not a name", "Not A Name", reviewProposal(good.ID), core.KindInvalid},
	}
	for _, c := range cases {
		if _, err := s.ReviewPropose(ctx, c.project, c.p); core.KindOf(err) != c.kind {
			t.Errorf("%s: error %v, want kind %v", c.name, err, c.kind)
		}
	}
	if n := len(proposalsOf(t, s)); n != 0 {
		t.Errorf("%d proposals after the refused calls, want none", n)
	}
	// The agent path still refuses the reserved name.
	if _, err := s.DirectivePropose(as(projA, core.ReviewAgent), core.DirectiveProposeRequest{
		Scope: core.ScopeProject, Title: "t", Rule: "r", Evidence: core.Evidence{Learnings: []int64{good.ID}},
	}); core.KindOf(err) != core.KindInvalid {
		t.Errorf("DirectivePropose as %s: %v, want invalid", core.ReviewAgent, err)
	}
}
