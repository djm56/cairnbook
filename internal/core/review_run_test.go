package core_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/djm56/cairnbook/internal/addons"
	"github.com/djm56/cairnbook/internal/core"
	"github.com/djm56/cairnbook/internal/store"
)

// The calls the AI review's run makes into core (M6.8 item 6 cut (d); review_run.go): the suggestion written as
// the reserved agent, the batch size, the failure back-off, the spend, the price and the directive-cap count.

// reviewLocal is openLocal with the production add-on registry, which the failure back-off reads the interval
// from.
func reviewLocal(t *testing.T) (*core.Local, *store.Store) {
	t.Helper()
	s, st := openLocal(t)
	s.SetAddons(addons.Builtin(), false)
	return s, st
}

// reviewEntry is a valid accept entry for learning id with no cite.
func reviewEntry(id int64) core.ReviewEntry {
	return core.ReviewEntry{LearningID: id, Verdict: core.SuggestAccept, Reason: "one fact, still true"}
}

// learningNow reads learning id of projA back through the list, with its newest recommendation.
func learningNow(t *testing.T, s *core.Local, id int64) core.Learning {
	t.Helper()
	list := must(s.LearningList(mainCtx(), core.LearningListRequest{Limit: 100}))(t)
	for _, l := range list.Learnings {
		if l.ID == id {
			return l
		}
	}
	t.Fatalf("learning %d is not in the list", id)
	return core.Learning{}
}

// TestReviewRecommendWritesAsTheReviewAndChangesNoStatus: the suggestion is a recommendation of ai-review on a
// proposed learning, the learning stays proposed, the input hash is stored with it (so the learning is then
// Unchanged), a failure record is removed, and the project is not marked as seen.
func TestReviewRecommendWritesAsTheReviewAndChangesNoStatus(t *testing.T) {
	s, st := reviewLocal(t)
	seedProject(t, st, projA)
	l := addLearning(t, s, mainCtx(), "a learning", "body", "")
	if err := s.ReviewRecordFailures(context.Background(), []int64{l.ID}); err != nil {
		t.Fatal(err)
	}
	// The learning l is backed off, so it has no input now: the hash comes from a clean learning.
	fresh := addLearning(t, s, mainCtx(), "another learning", "body", "")
	freshIn := inputFor(t, must(s.ReviewInputsFor(context.Background(), projA, 5))(t), fresh.ID)

	before := must(store.GetProject(context.Background(), st, projA))(t)
	time.Sleep(2 * time.Millisecond) // so a moved last_seen_at would differ
	if err := s.ReviewRecommend(context.Background(), projA, reviewEntry(fresh.ID), freshIn.Hash, ""); err != nil {
		t.Fatalf("ReviewRecommend: %v", err)
	}
	got := learningNow(t, s, fresh.ID)
	if got.Status != core.LearningProposed || got.Recommendation == nil || got.Recommendation.Agent != core.ReviewAgent ||
		got.Recommendation.Verdict != core.SuggestAccept {
		t.Fatalf("learning after = %+v, want proposed with an accept recommendation of %s", got, core.ReviewAgent)
	}
	again := must(s.ReviewInputsFor(context.Background(), projA, 5))(t)
	if !containsID(again.Unchanged, fresh.ID) {
		t.Errorf("Unchanged = %v, want it to hold learning %d, whose hash was stored with the suggestion", again.Unchanged, fresh.ID)
	}
	after := must(store.GetProject(context.Background(), st, projA))(t)
	if !after.LastSeenAt.Equal(before.LastSeenAt) {
		t.Errorf("the project's last_seen_at moved from %v to %v: a review write is not an agent at work", before.LastSeenAt, after.LastSeenAt)
	}

	// A suggestion on the backed-off learning clears its failure row.
	if err := s.ReviewRecommend(context.Background(), projA, reviewEntry(l.ID), strings.Repeat("a", 64), ""); err != nil {
		t.Fatal(err)
	}
	if rows := must(store.ReviewFailures(context.Background(), st, []int64{l.ID}))(t); len(rows) != 0 {
		t.Errorf("failure rows after a suggestion = %v, want none", rows)
	}
}

// TestReviewRecommendHoldsTheSuggestionToTheSameRules: a learning that is not proposed, one of another project or
// that does not exist, a reason that is blank or too long, a verdict that is not one, a bad hash, a bad project
// and a supersede with no replacement are all refused, and nothing is written.
func TestReviewRecommendHoldsTheSuggestionToTheSameRules(t *testing.T) {
	s, st := reviewLocal(t)
	seedProject(t, st, projA)
	seedProject(t, st, projB)
	ctx := context.Background()
	proposed := addLearning(t, s, mainCtx(), "proposed", "b", "")
	accepted := addLearning(t, s, mainCtx(), "accepted", "b", "")
	decide(t, s, accepted.ID, core.LearningAccepted, "")
	other := addLearning(t, s, as(projB, "main"), "other", "b", "")

	long := reviewEntry(proposed.ID)
	long.Reason = strings.Repeat("x", core.MaxReasonRunes+1)
	blankReason := reviewEntry(proposed.ID)
	blankReason.Reason = " "
	badVerdict := reviewEntry(proposed.ID)
	badVerdict.Verdict = "approve"
	noReplacement := reviewEntry(proposed.ID)
	noReplacement.Verdict = core.SuggestSupersede
	cases := []struct {
		name    string
		project string
		entry   core.ReviewEntry
		hash    string
		kind    core.Kind
	}{
		{"a learning that is accepted", projA, reviewEntry(accepted.ID), "", core.KindRefused},
		{"a learning of another project", projA, reviewEntry(other.ID), "", core.KindNotFound},
		{"a learning that does not exist", projA, reviewEntry(99999), "", core.KindNotFound},
		{"a reason that is too long", projA, long, "", core.KindInvalid},
		{"a blank reason", projA, blankReason, "", core.KindInvalid},
		{"a verdict that is not one", projA, badVerdict, "", core.KindInvalid},
		{"a supersede with no replacement", projA, noReplacement, "", core.KindInvalid},
		{"a hash of the wrong form", projA, reviewEntry(proposed.ID), "ABC", core.KindInvalid},
		{"a project that is not a name", "Not A Name", reviewEntry(proposed.ID), "", core.KindInvalid},
	}
	for _, c := range cases {
		if err := s.ReviewRecommend(ctx, c.project, c.entry, c.hash, ""); core.KindOf(err) != c.kind {
			t.Errorf("%s: error %v, want kind %v", c.name, err, c.kind)
		}
	}
	for _, id := range []int64{proposed.ID, accepted.ID, other.ID} {
		var n int
		if err := st.QueryRowContext(ctx, `SELECT COUNT(*) FROM learning_recommendations WHERE learning_id = ?`, id).Scan(&n); err != nil || n != 0 {
			t.Errorf("learning %d has %d recommendations after the refused calls, %v; want none", id, n, err)
		}
	}
	// The agent path still refuses the reserved name.
	if _, err := s.LearningRecommend(as(projA, core.ReviewAgent), core.LearningRecommendRequest{ID: proposed.ID, Verdict: core.SuggestAccept, Reason: "r"}); core.KindOf(err) != core.KindInvalid {
		t.Errorf("LearningRecommend as %s: %v, want invalid", core.ReviewAgent, err)
	}
}

// containsID reports whether ids holds id.
func containsID(ids []int64, id int64) bool {
	for _, x := range ids {
		if x == id {
			return true
		}
	}
	return false
}

// TestReviewInputsForTakesTheBatchSizeFromTheCaller: the limit passed in decides how many inputs come back,
// newest first, and is not capped at the default of 20; a limit below 1 is invalid.
func TestReviewInputsForTakesTheBatchSizeFromTheCaller(t *testing.T) {
	s, st := reviewLocal(t)
	seedProject(t, st, projA)
	var ids []int64
	for i := 0; i < 25; i++ {
		ids = append(ids, addLearning(t, s, mainCtx(), "learning "+string(rune('a'+i)), "b", "").ID)
	}
	ctx := context.Background()
	for _, c := range []struct{ limit, want int }{{1, 1}, {3, 3}, {20, 20}, {25, 25}, {100, 25}} {
		got := must(s.ReviewInputsFor(ctx, projA, c.limit))(t)
		if len(got.Inputs) != c.want {
			t.Errorf("limit %d gave %d inputs, want %d", c.limit, len(got.Inputs), c.want)
		}
	}
	three := must(s.ReviewInputsFor(ctx, projA, 3))(t)
	for i, in := range three.Inputs {
		if want := ids[len(ids)-1-i]; in.Learning.ID != want {
			t.Errorf("input %d is learning %d, want %d: newest first", i, in.Learning.ID, want)
		}
	}
	if got := must(s.ReviewInputs(ctx, projA))(t); len(got.Inputs) != 20 {
		t.Errorf("ReviewInputs gave %d inputs, want the default of 20", len(got.Inputs))
	}
	for _, bad := range []int{0, -1} {
		if _, err := s.ReviewInputsFor(ctx, projA, bad); core.KindOf(err) != core.KindInvalid {
			t.Errorf("limit %d: error %v, want invalid", bad, err)
		}
	}
}

// TestAFailingLearningDoesNotTakeASlot: the newest learning has failed, so with a batch of two the run is given
// the two older ones, the failing one is listed as backed off, and it comes back once its back-off has passed.
func TestAFailingLearningDoesNotTakeASlot(t *testing.T) {
	s, st := reviewLocal(t)
	seedProject(t, st, projA)
	ctx := context.Background()
	oldest := addLearning(t, s, mainCtx(), "oldest", "b", "")
	middle := addLearning(t, s, mainCtx(), "middle", "b", "")
	newest := addLearning(t, s, mainCtx(), "newest", "b", "")

	if err := s.ReviewRecordFailures(ctx, []int64{newest.ID}); err != nil {
		t.Fatal(err)
	}
	got := must(s.ReviewInputsFor(ctx, projA, 2))(t)
	if len(got.Inputs) != 2 || got.Inputs[0].Learning.ID != middle.ID || got.Inputs[1].Learning.ID != oldest.ID {
		t.Fatalf("inputs = %+v, want the middle and the oldest learning, the newest being backed off", got.Inputs)
	}
	if len(got.BackedOff) != 1 || got.BackedOff[0] != newest.ID {
		t.Errorf("BackedOff = %v, want [%d]", got.BackedOff, newest.ID)
	}

	// Its back-off passes: the learning is put to the review again, first, being the newest.
	if _, err := st.ExecContext(ctx, `UPDATE review_failures SET retry_after = ? WHERE learning_id = ?`, "2000-01-01T00:00:00.000000000Z", newest.ID); err != nil {
		t.Fatal(err)
	}
	got = must(s.ReviewInputsFor(ctx, projA, 2))(t)
	if len(got.Inputs) != 2 || got.Inputs[0].Learning.ID != newest.ID || len(got.BackedOff) != 0 {
		t.Errorf("after the back-off: inputs %d (first %d), backed off %v; want the newest learning back, first", len(got.Inputs), got.Inputs[0].Learning.ID, got.BackedOff)
	}
}

// TestReviewFailureBackoffGrowsAndIsCapped: the wait is two intervals after the first failure, doubles for each
// next one and stops at 14 days, so a learning that never answers is tried about every two weeks.
func TestReviewFailureBackoffGrowsAndIsCapped(t *testing.T) {
	s, st := reviewLocal(t)
	seedProject(t, st, projA)
	now := time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)
	s.SetClock(func() time.Time { return now })
	l := addLearning(t, s, mainCtx(), "l", "b", "")
	ctx := context.Background()
	// The default interval is 24 hours: waits of 2, 4, 8 days, then the cap of 14.
	for i, wantDays := range []int{2, 4, 8, 14, 14} {
		if err := s.ReviewRecordFailures(ctx, []int64{l.ID}); err != nil {
			t.Fatal(err)
		}
		row := must(store.ReviewFailures(ctx, st, []int64{l.ID}))(t)[l.ID]
		if row.Failures != i+1 || !row.LastFailedAt.Equal(now) || !row.RetryAfter.Equal(now.Add(time.Duration(wantDays)*24*time.Hour)) {
			t.Errorf("after failure %d: %+v, want %d failures and a wait of %d days", i+1, row, i+1, wantDays)
		}
	}
}

// TestReviewSpendTotalsAreForTheUTCDayAndMonth: spend added on one day counts for that day and month, spend of an
// earlier day of the month for the month only, and spend of the month before for neither.
func TestReviewSpendTotalsAreForTheUTCDayAndMonth(t *testing.T) {
	s, _ := reviewLocal(t)
	ctx := context.Background()
	at := func(day int, hour int) {
		s.SetClock(func() time.Time { return time.Date(2026, 12, day, hour, 0, 0, 0, time.UTC) })
	}
	add := func(cost int64) {
		t.Helper()
		if err := s.ReviewSpendAdd(ctx, core.ReviewSpend{InputTokens: 10, OutputTokens: 1, CostNano: cost}); err != nil {
			t.Fatal(err)
		}
	}
	s.SetClock(func() time.Time { return time.Date(2026, 11, 30, 23, 0, 0, 0, time.UTC) })
	add(1000)
	at(2, 1)
	add(100)
	at(15, 23)
	add(10)
	add(1)

	day, month, err := s.ReviewSpendTotals(ctx)
	if err != nil || day.CostNano != 11 || day.InputTokens != 20 || month.CostNano != 111 || month.InputTokens != 30 {
		t.Errorf("totals on 15 December = day %+v, month %+v, %v; want a day of 11 nano and a month of 111", day, month, err)
	}
	// Just after midnight the day is new and the month is the same.
	s.SetClock(func() time.Time { return time.Date(2026, 12, 16, 0, 0, 1, 0, time.UTC) })
	if day, month, err = s.ReviewSpendTotals(ctx); err != nil || day.CostNano != 0 || month.CostNano != 111 {
		t.Errorf("totals on 16 December = day %+v, month %+v, %v; want 0 and 111", day, month, err)
	}
	if err := s.ReviewSpendAdd(ctx, core.ReviewSpend{CostNano: -1}); core.KindOf(err) != core.KindInvalid {
		t.Errorf("a negative spend: %v, want invalid", err)
	}
}

// TestReviewSpendReserveAndSettle: a reservation is in the day's total at once; settling it replaces it with
// the real figures (up or down) on the day it was made even when midnight has passed; a reservation that is not
// settled stays; negative figures are refused.
func TestReviewSpendReserveAndSettle(t *testing.T) {
	s, _ := reviewLocal(t)
	ctx := context.Background()
	s.SetClock(func() time.Time { return time.Date(2026, 12, 15, 23, 59, 0, 0, time.UTC) })
	worst := core.ReviewSpend{InputTokens: 1000, OutputTokens: 16000, CostNano: 5000}
	day, err := s.ReviewSpendReserve(ctx, worst)
	if err != nil || day != "2026-12-15" {
		t.Fatalf("reserve = %q, %v; want the day 2026-12-15", day, err)
	}
	if d, _, err := s.ReviewSpendTotals(ctx); err != nil || d != worst {
		t.Fatalf("after the reservation the day is %+v, %v; want the worst case", d, err)
	}
	// A second reservation that is never settled (a crash, a timeout) keeps its worst case.
	if _, err := s.ReviewSpendReserve(ctx, core.ReviewSpend{UnpricedTokens: 7}); err != nil {
		t.Fatal(err)
	}

	// Settled after midnight: the real figures replace the reservation on the 15th, not the 16th.
	s.SetClock(func() time.Time { return time.Date(2026, 12, 16, 0, 0, 30, 0, time.UTC) })
	if err := s.ReviewSpendSettle(ctx, day, worst, core.ReviewSpend{InputTokens: 900, OutputTokens: 100, CostNano: 700}); err != nil {
		t.Fatal(err)
	}
	if d, _, _ := s.ReviewSpendTotals(ctx); d != (core.ReviewSpend{}) {
		t.Errorf("the 16th = %+v, want nothing: the settle belongs to the 15th", d)
	}
	s.SetClock(func() time.Time { return time.Date(2026, 12, 15, 23, 59, 59, 0, time.UTC) })
	want := core.ReviewSpend{InputTokens: 900, OutputTokens: 100, CostNano: 700, UnpricedTokens: 7}
	if d, _, _ := s.ReviewSpendTotals(ctx); d != want {
		t.Errorf("the 15th = %+v, want %+v: the settled call at its real figures and the other reservation kept", d, want)
	}
	if err := s.ReviewSpendSettle(ctx, day, core.ReviewSpend{CostNano: -1}, core.ReviewSpend{}); core.KindOf(err) != core.KindInvalid {
		t.Errorf("a negative reservation: %v, want invalid", err)
	}
	if _, err := s.ReviewSpendReserve(ctx, core.ReviewSpend{InputTokens: -1}); core.KindOf(err) != core.KindInvalid {
		t.Errorf("a negative reserve: %v, want invalid", err)
	}
}

// TestReviewModelPriceReadsTheOperatorsPriceList: a model with a price on or before today has it, one with
// none, or whose first price is in the future, has none.
func TestReviewModelPriceReadsTheOperatorsPriceList(t *testing.T) {
	s, st := reviewLocal(t)
	ctx := context.Background()
	s.SetClock(func() time.Time { return time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC) })
	for _, p := range []struct {
		model, day string
		in, out    int64
	}{{"priced", "2026-12-01", 3000, 15000}, {"priced", "2026-12-20", 4000, 16000}, {"later", "2027-01-01", 1, 1}} {
		if _, err := st.ExecContext(ctx, `INSERT INTO model_prices (model, effective_from, input_price, output_price, cache_read_price,
			cache_write_5m_price, cache_write_1h_price, set_by, set_at) VALUES (?, ?, ?, ?, 0, 0, 0, 'op', '2026-12-01T00:00:00.000000000Z')`,
			p.model, p.day, p.in, p.out); err != nil {
			t.Fatal(err)
		}
	}
	if p, ok, err := s.ReviewModelPrice(ctx, "priced"); err != nil || !ok || p.InputNano != 4000 || p.OutputNano != 16000 {
		t.Errorf("price of a priced model = %+v, %v, %v; want 4000 and 16000", p, ok, err)
	}
	for _, m := range []string{"unpriced", "later"} {
		if _, ok, err := s.ReviewModelPrice(ctx, m); err != nil || ok {
			t.Errorf("price of %q: found %v, %v; want none", m, ok, err)
		}
	}
}

// TestReviewInputsCountsTheDirectivesTheCapLeavesOut: with 14 directives in force the cap leaves 2 out, and the
// count is on the result; with none in force it is 0. The cap does not cut the directives the input holds.
func TestReviewInputsCountsTheDirectivesTheCapLeavesOut(t *testing.T) {
	s, st := reviewLocal(t)
	seedProject(t, st, projA)
	l := addLearning(t, s, mainCtx(), "l", "b", "")
	ctx := context.Background()
	if got := must(s.ReviewInputsFor(ctx, projA, 5))(t); got.DirectiveCapOmitted != 0 {
		t.Errorf("DirectiveCapOmitted with no directive = %d, want 0", got.DirectiveCapOmitted)
	}
	for i := 0; i < core.DirectiveCap+2; i++ {
		ratifyGlobal(t, s, "rule "+string(rune('a'+i)))
	}
	got := must(s.ReviewInputsFor(ctx, projA, 5))(t)
	if got.DirectiveCapOmitted != 2 {
		t.Errorf("DirectiveCapOmitted = %d, want 2", got.DirectiveCapOmitted)
	}
	if n := len(inputFor(t, got, l.ID).Directives); n != core.DirectiveCap+2 {
		t.Errorf("the input holds %d directives, want all %d", n, core.DirectiveCap+2)
	}
}

// TestReviewEntryRoundTripsThroughValidation: a reply the validator accepts is written by ReviewRecommend with the
// reason and cites it had, so the two halves of the run agree on the types.
func TestReviewEntryRoundTripsThroughValidation(t *testing.T) {
	s, st := reviewLocal(t)
	seedProject(t, st, projA)
	ctx := context.Background()
	a := addLearning(t, s, mainCtx(), "a learning about retries", "b", "")
	in := inputFor(t, must(s.ReviewInputsFor(ctx, projA, 5))(t), a.ID)
	reply, _ := json.Marshal(map[string]any{"entries": []map[string]any{{
		"learning_id": a.ID, "verdict": "defer", "reason": "later work will show it",
		"cites": map[string]any{"directives": []string{}, "learnings": []int64{}, "tasks": []string{}},
	}}})
	res := core.ValidateReviewOutput([]core.ReviewTarget{{LearningID: a.ID, Evidence: in.Evidence}}, reply)
	if !res.OK() || len(res.Entries) != 1 {
		t.Fatalf("result = %+v, want one accepted entry", res)
	}
	if err := s.ReviewRecommend(ctx, projA, res.Entries[0], in.Hash, ""); err != nil {
		t.Fatal(err)
	}
	got := learningNow(t, s, a.ID)
	if got.Recommendation == nil || got.Recommendation.Verdict != core.SuggestDefer || got.Recommendation.Reason != "later work will show it" {
		t.Errorf("recommendation = %+v", got.Recommendation)
	}
}
