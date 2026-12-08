package conformance

import (
	"time"

	"github.com/djm56/cairnbook/internal/core"
)

// reviewCases cover reviewing learnings (#305, CONTRACT §5, §8): an agent's recommendation,
// the operator's deferral, and a learning's category.
var reviewCases = []Case{
	{"review/recommend_keeps_status_and_newest_wins", func(t T, s core.Service) {
		// A recommendation never changes the status, and a newer one replaces the older one as
		// the learning's, on the result and on learning_list.
		l := must(s.LearningAdd(mainCtx(), core.LearningAddRequest{Kind: core.LearningFinding, Title: "t", Body: "b"}))(t)
		first := must(s.LearningRecommend(as(projA, "reviewer"), core.LearningRecommendRequest{
			ID: l.ID, Verdict: core.SuggestReject, Reason: "D-0001 already says it",
			Cites: core.Cites{Directives: []string{"D-0001"}},
		}))(t)
		if first.Status != core.LearningProposed || first.Recommendation == nil ||
			first.Recommendation.Verdict != core.SuggestReject || first.Recommendation.Agent != "reviewer" ||
			len(first.Recommendation.Cites.Directives) != 1 {
			t.Errorf("recommend result = %+v, want proposed with a reject by reviewer citing D-0001", first)
		}
		must(s.LearningRecommend(as(projA, "reviewer"), core.LearningRecommendRequest{
			ID: l.ID, Verdict: core.SuggestAccept, Reason: "on a second look it is new",
		}))(t)
		list := must(s.LearningList(mainCtx(), core.LearningListRequest{}))(t)
		if len(list.Learnings) != 1 || list.Learnings[0].Status != core.LearningProposed ||
			list.Learnings[0].Recommendation == nil || list.Learnings[0].Recommendation.Verdict != core.SuggestAccept {
			t.Errorf("learning_list = %+v, want the learning, proposed, with the newer accept", list.Learnings)
		}
	}},
	{"review/recommend_rules", func(t T, s core.Service) {
		// The verdict, superseded_by, the reason and the cites are checked; only a proposed
		// learning of the caller's project takes one.
		a := must(s.LearningAdd(mainCtx(), core.LearningAddRequest{Kind: core.LearningFinding, Title: "a", Body: "b"}))(t)
		b := must(s.LearningAdd(mainCtx(), core.LearningAddRequest{Kind: core.LearningFinding, Title: "b", Body: "b"}))(t)
		other := must(s.LearningAdd(as(projB, "main"), core.LearningAddRequest{Kind: core.LearningFinding, Title: "o", Body: "b"}))(t)
		rec := func(req core.LearningRecommendRequest) error {
			_, err := s.LearningRecommend(mainCtx(), req)
			return err
		}
		wantKind(t, rec(core.LearningRecommendRequest{ID: a.ID, Verdict: "maybe", Reason: "r"}), core.KindInvalid, "unknown verdict")
		wantKind(t, rec(core.LearningRecommendRequest{ID: a.ID, Verdict: core.SuggestSupersede, Reason: "r"}), core.KindInvalid, "supersede without superseded_by")
		wantKind(t, rec(core.LearningRecommendRequest{ID: a.ID, Verdict: core.SuggestAccept, SupersededBy: &b.ID, Reason: "r"}), core.KindInvalid, "superseded_by without supersede")
		wantKind(t, rec(core.LearningRecommendRequest{ID: a.ID, Verdict: core.SuggestSupersede, SupersededBy: &a.ID, Reason: "r"}), core.KindInvalid, "superseded by itself")
		wantKind(t, rec(core.LearningRecommendRequest{ID: a.ID, Verdict: core.SuggestAccept, Reason: " "}), core.KindInvalid, "blank reason")
		wantKind(t, rec(core.LearningRecommendRequest{ID: a.ID, Verdict: core.SuggestAccept, Reason: "r", Cites: core.Cites{Directives: []string{"DIR-5"}}}), core.KindInvalid, "a bad directive code")
		wantKind(t, rec(core.LearningRecommendRequest{ID: a.ID, Verdict: core.SuggestAccept, Reason: "r", Cites: core.Cites{Tasks: []string{"t1"}}}), core.KindInvalid, "a bad task id")
		wantKind(t, rec(core.LearningRecommendRequest{ID: other.ID, Verdict: core.SuggestAccept, Reason: "r"}), core.KindNotFound, "another project's learning")
		wantKind(t, rec(core.LearningRecommendRequest{ID: a.ID, Verdict: core.SuggestSupersede, SupersededBy: &other.ID, Reason: "r"}), core.KindNotFound, "superseded by another project's learning")
		must(s.LearningRecommend(mainCtx(), core.LearningRecommendRequest{ID: a.ID, Verdict: core.SuggestSupersede, SupersededBy: &b.ID, Reason: "b says it better"}))(t)
		must(s.LearningDecide(op(), core.LearningDecideRequest{ID: b.ID, Status: core.LearningAccepted}))(t)
		wantKind(t, rec(core.LearningRecommendRequest{ID: b.ID, Verdict: core.SuggestAccept, Reason: "r"}), core.KindRefused, "a decided learning")
	}},
	{"review/defer_keeps_proposed_until_the_day", func(t T, s core.Service) {
		// A deferred learning stays proposed, carries deferred_until, leaves the dashboard's
		// waiting count and the list's deferred=false, and comes back with deferred=true. A
		// later decision clears the deferral.
		a := must(s.LearningAdd(mainCtx(), core.LearningAddRequest{Kind: core.LearningFinding, Title: "a", Body: "b"}))(t)
		must(s.LearningAdd(mainCtx(), core.LearningAddRequest{Kind: core.LearningFinding, Title: "b", Body: "b"}))(t)
		day := time.Now().UTC().AddDate(0, 0, 10).Format("2006-01-02")
		got := must(s.LearningDecide(op(), core.LearningDecideRequest{ID: a.ID, Status: core.LearningDeferred, Until: day, Note: "after the release"}))(t)
		if got.Status != core.LearningProposed || got.DeferredUntil == nil || got.DeferredUntil.UTC().Format("2006-01-02") != day ||
			got.DecidedBy != operator || got.DecisionNote != "after the release" {
			t.Errorf("deferred = %+v, want proposed until %s, by %s, with the note", got, day, operator)
		}
		if d := must(s.Dashboard(op()))(t); d.Waiting.ProposedLearnings != 1 {
			t.Errorf("waiting proposed_learnings = %d, want 1: the deferred one is not waiting", d.Waiting.ProposedLearnings)
		}
		waiting := must(s.LearningList(mainCtx(), core.LearningListRequest{Status: []core.LearningStatus{core.LearningProposed}, Deferred: ptr(false)}))(t)
		deferred := must(s.LearningList(mainCtx(), core.LearningListRequest{Deferred: ptr(true)}))(t)
		if len(waiting.Learnings) != 1 || waiting.Learnings[0].ID == a.ID || len(deferred.Learnings) != 1 || deferred.Learnings[0].ID != a.ID {
			t.Errorf("deferred=false lists %d, deferred=true lists %d; want the other one and the deferred one", len(waiting.Learnings), len(deferred.Learnings))
		}
		accepted := must(s.LearningDecide(op(), core.LearningDecideRequest{ID: a.ID, Status: core.LearningAccepted, Note: "now"}))(t)
		if accepted.DeferredUntil != nil {
			t.Errorf("an accepted learning keeps deferred_until %v", accepted.DeferredUntil)
		}
	}},
	{"review/defer_rules", func(t T, s core.Service) {
		// Only a proposed learning is deferred; until is a day after today; until and
		// superseded_by go only where they belong. With no until, the deferral is DeferDays.
		a := must(s.LearningAdd(mainCtx(), core.LearningAddRequest{Kind: core.LearningFinding, Title: "a", Body: "b"}))(t)
		dec := func(req core.LearningDecideRequest) error {
			_, err := s.LearningDecide(op(), req)
			return err
		}
		wantKind(t, dec(core.LearningDecideRequest{ID: a.ID, Status: core.LearningDeferred, Until: "soon"}), core.KindInvalid, "until not a date")
		wantKind(t, dec(core.LearningDecideRequest{ID: a.ID, Status: core.LearningDeferred, Until: "2020-01-01"}), core.KindInvalid, "until in the past")
		wantKind(t, dec(core.LearningDecideRequest{ID: a.ID, Status: core.LearningAccepted, Until: "2099-01-01"}), core.KindInvalid, "until on an accept")
		wantKind(t, dec(core.LearningDecideRequest{ID: a.ID, Status: core.LearningDeferred, SupersededBy: &a.ID}), core.KindInvalid, "superseded_by on a defer")
		_, err := s.LearningDecide(mainCtx(), core.LearningDecideRequest{ID: a.ID, Status: core.LearningDeferred})
		wantKind(t, err, core.KindOperatorOnly, "an agent defers")
		got := must(s.LearningDecide(op(), core.LearningDecideRequest{ID: a.ID, Status: core.LearningDeferred}))(t)
		want := time.Now().UTC().AddDate(0, 0, core.DeferDays)
		if got.DeferredUntil == nil || got.DeferredUntil.Sub(want).Abs() > time.Hour {
			t.Errorf("deferred_until = %v, want about %v", got.DeferredUntil, want)
		}
		must(s.LearningDecide(op(), core.LearningDecideRequest{ID: a.ID, Status: core.LearningRejected}))(t)
		wantKind(t, dec(core.LearningDecideRequest{ID: a.ID, Status: core.LearningDeferred}), core.KindRefused, "a rejected learning")
		wantKind(t, dec(core.LearningDecideRequest{ID: 999, Status: core.LearningDeferred}), core.KindNotFound, "an unknown learning")
	}},
	{"review/category", func(t T, s core.Service) {
		// A category is lower case words joined by hyphens; learning_list filters on it.
		_, err := s.LearningAdd(mainCtx(), core.LearningAddRequest{Kind: core.LearningFinding, Title: "t", Body: "b", Category: "Brief Writing"})
		wantKind(t, err, core.KindInvalid, "a category with capitals and a space")
		a := must(s.LearningAdd(mainCtx(), core.LearningAddRequest{Kind: core.LearningFinding, Title: "a", Body: "b", Category: "brief-writing"}))(t)
		must(s.LearningAdd(mainCtx(), core.LearningAddRequest{Kind: core.LearningFinding, Title: "b", Body: "b", Category: "check-design"}))(t)
		if a.Category != "brief-writing" {
			t.Errorf("category = %q, want brief-writing", a.Category)
		}
		got := must(s.LearningList(mainCtx(), core.LearningListRequest{Category: "brief-writing"}))(t)
		if len(got.Learnings) != 1 || got.Learnings[0].ID != a.ID {
			t.Errorf("category brief-writing lists %+v, want only learning %d", got.Learnings, a.ID)
		}
	}},
}
