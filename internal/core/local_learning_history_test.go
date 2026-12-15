package core_test

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/djm56/cairnbook/internal/core"
	"github.com/djm56/cairnbook/internal/store"
)

// historyOf reads learning id with its history, as the learning page does.
func historyOf(t *testing.T, s *core.Local, id int64) core.Learning {
	t.Helper()
	list := must(s.LearningList(viewerCtx(), core.LearningListRequest{AllProjects: true, ID: id}))(t)
	if len(list.Learnings) != 1 {
		t.Fatalf("learning_list of id %d = %d learnings, want 1", id, len(list.Learnings))
	}
	return list.Learnings[0]
}

// TestReDecisionNeedsANote checks the rule of #320: the first decision of a proposed learning needs
// no note, as before, and a decision on a learning that is not proposed is invalid without one.
func TestReDecisionNeedsANote(t *testing.T) {
	s, _ := openLocal(t)
	l := mustLearning(mainCtx(), t, s, core.LearningAddRequest{Kind: core.LearningFinding, Title: "t", Body: "b"})

	// First decisions, unchanged: no note needed for any of them.
	for _, st := range []core.LearningStatus{core.LearningAccepted, core.LearningRejected, core.LearningDeferred} {
		fresh := mustLearning(mainCtx(), t, s, core.LearningAddRequest{Kind: core.LearningFinding, Title: string(st), Body: "b"})
		must(s.LearningDecide(opCtx(), core.LearningDecideRequest{ID: fresh.ID, Status: st}))(t)
	}

	must(s.LearningDecide(opCtx(), core.LearningDecideRequest{ID: l.ID, Status: core.LearningAccepted}))(t)
	for _, status := range []core.LearningStatus{core.LearningRejected, core.LearningAccepted, core.LearningRetired, core.LearningApplied} {
		for _, note := range []string{"", " \t\n"} {
			_, err := s.LearningDecide(opCtx(), core.LearningDecideRequest{ID: l.ID, Status: status, Note: note})
			wantKindLocal(t, err, core.KindInvalid, "a re-decision to "+string(status)+" with note "+note)
			if err != nil && !strings.Contains(err.Error(), "needs a note") {
				t.Errorf("the message %q does not say a note is needed", err)
			}
		}
	}
	// A re-decision to superseded with no note is refused before its other checks matter.
	other := mustLearning(mainCtx(), t, s, core.LearningAddRequest{Kind: core.LearningFinding, Title: "o", Body: "b"})
	_, err := s.LearningDecide(opCtx(), core.LearningDecideRequest{ID: l.ID, Status: core.LearningSuperseded, SupersededBy: &other.ID})
	wantKindLocal(t, err, core.KindInvalid, "a re-decision to superseded with no note")

	// Nothing was written by the refusals: one history row, and the learning as it was.
	got := historyOf(t, s, l.ID)
	if got.Status != core.LearningAccepted || len(got.History) != 1 {
		t.Errorf("after the refusals: status %s, %d history rows; want accepted and 1", got.Status, len(got.History))
	}
	if _, err := s.LearningDecide(opCtx(), core.LearningDecideRequest{ID: l.ID, Status: core.LearningRetired, Note: "no longer true"}); err != nil {
		t.Errorf("a re-decision with a note: %v", err)
	}
}

// TestDecisionHistoryIsOldestFirstAndComplete checks that each decision, a deferral included, appends
// one row in the same call, that the rows come back oldest first with who and when, and that the
// read of the learning and the result of the decision carry the same history.
func TestDecisionHistoryIsOldestFirstAndComplete(t *testing.T) {
	s, _ := openLocal(t)
	l := mustLearning(mainCtx(), t, s, core.LearningAddRequest{Kind: core.LearningFinding, Title: "t", Body: "b"})
	later := mustLearning(mainCtx(), t, s, core.LearningAddRequest{Kind: core.LearningFinding, Title: "later", Body: "b"})

	// proposed: deferred (a first decision, so no note), accepted, rejected, superseded, accepted.
	steps := []core.LearningDecideRequest{
		{ID: l.ID, Status: core.LearningDeferred, Until: time.Now().UTC().AddDate(0, 0, 5).Format("2006-01-02")},
		{ID: l.ID, Status: core.LearningAccepted},
		{ID: l.ID, Status: core.LearningRejected, Note: "second thoughts"},
		{ID: l.ID, Status: core.LearningSuperseded, SupersededBy: &later.ID, Note: "replaced"},
		{ID: l.ID, Status: core.LearningAccepted, Note: "after all"},
	}
	var last *core.Learning
	for i, req := range steps {
		last = must(s.LearningDecide(opCtx(), req))(t)
		if len(last.History) != i+1 {
			t.Fatalf("after decision %d the result has %d history rows, want %d", i+1, len(last.History), i+1)
		}
	}
	read := historyOf(t, s, l.ID)
	if !slices.EqualFunc(read.History, last.History, func(a, b core.LearningDecision) bool {
		return a.Status == b.Status && a.Note == b.Note && a.DecidedAt.Equal(b.DecidedAt) && a.DecidedBy == b.DecidedBy
	}) {
		t.Errorf("the read's history %+v differs from the decision's result %+v", read.History, last.History)
	}

	var got []core.LearningStatus
	for _, h := range read.History {
		got = append(got, h.Status)
		if h.DecidedBy != "operator" || h.DecidedAt.IsZero() || h.Backfilled {
			t.Errorf("history row %+v lacks who or when, or is marked backfilled", h)
		}
	}
	want := []core.LearningStatus{core.LearningDeferred, core.LearningAccepted, core.LearningRejected, core.LearningSuperseded, core.LearningAccepted}
	if !slices.Equal(got, want) {
		t.Errorf("history statuses = %v, want %v, oldest first", got, want)
	}
	if read.History[0].DeferredUntil == nil || read.History[1].DeferredUntil != nil {
		t.Errorf("deferred_until = %v then %v, want a day on the deferral only", read.History[0].DeferredUntil, read.History[1].DeferredUntil)
	}
	if read.History[3].SupersededBy == nil || *read.History[3].SupersededBy != later.ID || read.History[4].SupersededBy != nil {
		t.Errorf("superseded_by = %v then %v, want %d on the supersede only", read.History[3].SupersededBy, read.History[4].SupersededBy, later.ID)
	}
	for i := 1; i < len(read.History); i++ {
		if read.History[i].DecidedAt.Before(read.History[i-1].DecidedAt) {
			t.Errorf("history row %d is older than row %d", i, i-1)
		}
	}
	// The learning's own columns hold the newest decision only.
	if read.Status != core.LearningAccepted || read.DecisionNote != "after all" || read.SupersededBy != nil {
		t.Errorf("the learning = %+v, want the newest decision only", read)
	}
	// A list with no id carries no history, and an agent's read is as it was.
	for _, x := range must(s.LearningList(viewerCtx(), core.LearningListRequest{AllProjects: true}))(t).Learnings {
		if x.History != nil || x.SourceOf != nil {
			t.Errorf("learning %d in a list with no id carries history or source_of", x.ID)
		}
	}
	for _, x := range must(s.LearningList(mainCtx(), core.LearningListRequest{}))(t).Learnings {
		if x.History != nil {
			t.Errorf("an agent's list carries history on learning %d", x.ID)
		}
	}
}

// TestBackfilledRowIsShown checks that a row recorded before history was kept comes back marked as
// such, in its place in the order, beside the rows that were appended after it (#320).
func TestBackfilledRowIsShown(t *testing.T) {
	s, st := openLocal(t)
	l := mustLearning(mainCtx(), t, s, core.LearningAddRequest{Kind: core.LearningFinding, Title: "t", Body: "b"})
	// A row as migration 0010 writes it, put in before any decision is made through core.
	at := time.Date(2026, 11, 1, 9, 0, 0, 0, time.UTC)
	if err := st.WithTx(context.Background(), func(q store.Querier) error {
		_, err := store.InsertLearningDecision(context.Background(), q, store.LearningDecisionRow{
			LearningID: l.ID, Status: "accepted", Note: "from before", DecidedBy: "old-key", DecidedAt: at, Backfilled: true,
		})
		return err
	}); err != nil {
		t.Fatalf("seed a backfilled row: %v", err)
	}
	must(s.LearningDecide(opCtx(), core.LearningDecideRequest{ID: l.ID, Status: core.LearningRejected, Note: "now"}))(t)

	got := historyOf(t, s, l.ID).History
	if len(got) != 2 || !got[0].Backfilled || got[0].Note != "from before" || got[0].DecidedBy != "old-key" || !got[0].DecidedAt.Equal(at) {
		t.Fatalf("history = %+v, want the backfilled row first", got)
	}
	if got[1].Backfilled || got[1].Status != core.LearningRejected {
		t.Errorf("the appended row = %+v, want rejected and not backfilled", got[1])
	}
}

// TestLearningSourceOfDirectives checks the codes a learning is a source of (#320): through
// from_learning, and through a ratified proposal that cites it. The directive itself is not changed
// by a later decision on the learning.
func TestLearningSourceOfDirectives(t *testing.T) {
	s, _ := openLocal(t)
	direct := mustLearning(mainCtx(), t, s, core.LearningAddRequest{Kind: core.LearningFinding, Title: "a", Body: "b"})
	cited := mustLearning(mainCtx(), t, s, core.LearningAddRequest{Kind: core.LearningFinding, Title: "b", Body: "b"})
	plain := mustLearning(mainCtx(), t, s, core.LearningAddRequest{Kind: core.LearningFinding, Title: "c", Body: "b"})
	must(s.LearningDecide(opCtx(), core.LearningDecideRequest{ID: direct.ID, Status: core.LearningAccepted}))(t)
	d1 := must(s.DirectiveRatify(opCtx(), core.DirectiveRatifyRequest{FromLearning: &direct.ID, Scope: core.ScopeGlobal, Title: "t", Rule: "r"}))(t)
	prop := must(s.DirectivePropose(mainCtx(), core.DirectiveProposeRequest{
		Scope: core.ScopeGlobal, Title: "p", Rule: "r", Evidence: core.Evidence{Learnings: []int64{cited.ID}},
	}))(t)
	d2 := must(s.DirectiveRatify(opCtx(), core.DirectiveRatifyRequest{FromProposal: &prop.ID, Scope: core.ScopeGlobal, Title: "p", Rule: "r"}))(t)

	for name, c := range map[string]struct {
		id   int64
		want []string
	}{"from_learning": {direct.ID, []string{d1.Code}}, "proposal evidence": {cited.ID, []string{d2.Code}}, "neither": {plain.ID, nil}} {
		if got := historyOf(t, s, c.id).SourceOf; !slices.Equal(got, c.want) {
			t.Errorf("%s: source_of = %v, want %v", name, got, c.want)
		}
	}

	// Deciding the source again changes the learning and its history, and not the directive.
	must(s.LearningDecide(opCtx(), core.LearningDecideRequest{ID: direct.ID, Status: core.LearningRetired, Note: "rule moved"}))(t)
	active := must(s.DirectiveList(mainCtx(), core.DirectiveListRequest{}))(t)
	var codes []string
	for _, d := range active.Directives {
		codes = append(codes, d.Code)
	}
	slices.Sort(codes)
	if !slices.Equal(codes, []string{d1.Code, d2.Code}) {
		t.Errorf("active directives after the re-decision = %v, want both unchanged", codes)
	}
}

// TestRatifyAppendsAppliedToHistory checks that both ratify paths record the application in the
// learning's history, in the same call (#320): from_learning after the acceptance, and from a
// proposal for a proposed learning and for an accepted one. A learning the proposal leaves alone
// gets no row.
func TestRatifyAppendsAppliedToHistory(t *testing.T) {
	s, _ := openLocal(t)
	add := func(title string) int64 {
		return mustLearning(mainCtx(), t, s, core.LearningAddRequest{Kind: core.LearningFinding, Title: title, Body: "b"}).ID
	}
	fromLearning, accepted, proposed, rejected := add("a"), add("b"), add("c"), add("d")
	must(s.LearningDecide(opCtx(), core.LearningDecideRequest{ID: fromLearning, Status: core.LearningAccepted, Note: "keep"}))(t)
	must(s.LearningDecide(opCtx(), core.LearningDecideRequest{ID: accepted, Status: core.LearningAccepted}))(t)

	d1 := must(s.DirectiveRatify(opCtx(), core.DirectiveRatifyRequest{FromLearning: &fromLearning, Scope: core.ScopeGlobal, Title: "t", Rule: "r"}))(t)
	prop := must(s.DirectivePropose(mainCtx(), core.DirectiveProposeRequest{
		Scope: core.ScopeGlobal, Title: "p", Rule: "r", Evidence: core.Evidence{Learnings: []int64{accepted, proposed, rejected}},
	}))(t)
	// Rejected after it was cited, so the proposal's ratification finds it decided otherwise.
	must(s.LearningDecide(opCtx(), core.LearningDecideRequest{ID: rejected, Status: core.LearningRejected}))(t)
	d2 := must(s.DirectiveRatify(opCtx(), core.DirectiveRatifyRequest{FromProposal: &prop.ID, Scope: core.ScopeGlobal, Title: "p", Rule: "r"}))(t)

	statuses := func(h []core.LearningDecision) []core.LearningStatus {
		var out []core.LearningStatus
		for _, x := range h {
			out = append(out, x.Status)
		}
		return out
	}
	for name, c := range map[string]struct {
		id   int64
		want []core.LearningStatus
		note string
	}{
		"from_learning":        {fromLearning, []core.LearningStatus{core.LearningAccepted, core.LearningApplied}, "Applied in " + d1.Code},
		"proposal, accepted":   {accepted, []core.LearningStatus{core.LearningAccepted, core.LearningApplied}, "Applied in " + d2.Code + ", ratified from directive proposal"},
		"proposal, proposed":   {proposed, []core.LearningStatus{core.LearningApplied}, "Applied in " + d2.Code + ", ratified from directive proposal"},
		"proposal, left alone": {rejected, []core.LearningStatus{core.LearningRejected}, ""},
	} {
		got := historyOf(t, s, c.id)
		if !slices.Equal(statuses(got.History), c.want) {
			t.Errorf("%s: history = %v, want %v", name, statuses(got.History), c.want)
			continue
		}
		last := got.History[len(got.History)-1]
		if c.note != "" && (!strings.HasPrefix(last.Note, c.note) || last.DecidedBy != "operator" || last.DecidedAt.IsZero() || last.Backfilled) {
			t.Errorf("%s: last row = %+v, want the operator's application with note %q", name, last, c.note)
		}
	}
}

// TestLearningListOffsetTotalAndID checks the optional fields of #320 on the core read: offset pages
// by position and sets total from the same snapshot, offset with a cursor is invalid and names
// both, a negative offset or id is invalid, and a request without them is answered as before.
func TestLearningListOffsetTotalAndID(t *testing.T) {
	s, _ := openLocal(t)
	var ids []int64
	for i := 0; i < 5; i++ {
		ids = append(ids, mustLearning(mainCtx(), t, s, core.LearningAddRequest{Kind: core.LearningFinding, Title: "t", Body: "b"}).ID)
	}
	slices.Reverse(ids)
	two, zero, far, neg := 2, 0, 50, -1

	page := must(s.LearningList(viewerCtx(), core.LearningListRequest{AllProjects: true, Offset: &two, Limit: 2}))(t)
	var got []int64
	for _, l := range page.Learnings {
		got = append(got, l.ID)
	}
	if !slices.Equal(got, ids[2:4]) || page.Total == nil || *page.Total != 5 {
		t.Errorf("offset 2, limit 2 = %v, total %v; want %v and 5", got, page.Total, ids[2:4])
	}
	if past := must(s.LearningList(viewerCtx(), core.LearningListRequest{AllProjects: true, Offset: &far}))(t); len(past.Learnings) != 0 || past.Total == nil || *past.Total != 5 {
		t.Errorf("offset past the end = %d learnings, total %v; want 0 and 5", len(past.Learnings), past.Total)
	}
	if plain := must(s.LearningList(viewerCtx(), core.LearningListRequest{AllProjects: true}))(t); plain.Total != nil {
		t.Errorf("total = %d on a request with no offset, want none", *plain.Total)
	}
	_, err := s.LearningList(viewerCtx(), core.LearningListRequest{AllProjects: true, Offset: &zero, Cursor: page.Next})
	wantKindLocal(t, err, core.KindInvalid, "offset with a cursor")
	if err != nil && (!strings.Contains(err.Error(), "offset") || !strings.Contains(err.Error(), "cursor")) {
		t.Errorf("the message %q does not name offset and cursor", err)
	}
	_, err = s.LearningList(viewerCtx(), core.LearningListRequest{AllProjects: true, Offset: &neg})
	wantKindLocal(t, err, core.KindInvalid, "a negative offset")
	_, err = s.LearningList(viewerCtx(), core.LearningListRequest{AllProjects: true, ID: -3})
	wantKindLocal(t, err, core.KindInvalid, "a negative id")
}
