package core

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/djm56/cairnbook/internal/addons"
	"github.com/djm56/cairnbook/internal/store"
)

// The AI review's run history call (PLAN M6.8 item 6 cut (f)), on the real core and store. The refusal of every
// caller but an admin's password session is in TestAPIKeyIsRefusedOnEveryAdminAndOwnAccountAction.

// recordRun writes one finished run row of the job key, as the scheduler does: a claim and a finish, an hour
// after the one before. result and runError are the scheduler's; detail is the JSON the run reported ("" for
// none). It returns the run's id.
func (r *addonRig) recordRun(key, result, runError, detail string) int64 {
	r.t.Helper()
	r.clk.advance(time.Hour)
	now := r.clk.now()
	var id int64
	r.tx(func(q store.Querier) error {
		claim, ok, err := store.ClaimJob(context.Background(), q, key, "test-owner", now, now, now.Add(time.Hour))
		if err != nil || !ok {
			r.t.Fatalf("claim: ok=%v err=%v", ok, err)
		}
		id = claim.RunID
		return store.FinishJob(context.Background(), q, key, claim.RunID, "test-owner", now.Add(30*time.Second), store.JobOutcome{
			Result: result, Error: runError, NextRunAt: now.Add(time.Hour), Duration: 30 * time.Second, Detail: detail,
		})
	})
	return id
}

// TestReviewRunListReadsCountsAndNoText: the history lists the AI review's runs newest first with the counts of
// each run's detail, and carries no error text, no unknown field of the detail and no stop word of its own
// making. A detail that is not the run's shape gives zero counts, a run of another job is not listed, and a model
// with no price has no cost.
func TestReviewRunListReadsCountsAndNoText(t *testing.T) {
	r := newAddonRig(t, false)
	if p, err := r.l.ReviewRunList(r.ctx, ReviewRunListRequest{}); err != nil || p.Total != 0 || len(p.Runs) != 0 || p.Page != 1 || p.PerPage != ReviewRunsPerPage {
		t.Fatalf("history with no run = %+v, %v; want an empty first page", p, err)
	}
	const secret = "sk-ant-api03-not-a-real-key"
	first := r.recordRun(addons.AIReviewKey, store.JobOK, "",
		`{"stopped":"token_limit","projects":2,"calls":3,"learnings":9,"suggestions":7,"refused_replies":1,"missing":1,"write_errors":2,"read_errors":3,`+
			`"input_tokens":1200,"output_tokens":340,"cost_nano_usd":2500000,"cost_limits":"priced","note":"`+secret+`"}`)
	second := r.recordRun(addons.AIReviewKey, store.JobError, "the AI provider answered HTTP 401 "+secret,
		`{"stopped":"<b>made up</b>","learnings":4,"input_tokens":50,"cost_nano_usd":99,"cost_limits":"token_limit_only"}`)
	third := r.recordRun(addons.AIReviewKey, store.JobOK, "", `{"learnings":"many"}`)
	r.recordRun("demo-addon", store.JobOK, "", `{"learnings":100}`)

	p, err := r.l.ReviewRunList(r.ctx, ReviewRunListRequest{Page: 1})
	if err != nil || p.Total != 3 || len(p.Runs) != 3 {
		t.Fatalf("history = %+v, %v; want the three runs of the AI review", p, err)
	}
	if p.Runs[0].ID != third || p.Runs[1].ID != second || p.Runs[2].ID != first {
		t.Fatalf("order = %d, %d, %d; want newest first (%d, %d, %d)", p.Runs[0].ID, p.Runs[1].ID, p.Runs[2].ID, third, second, first)
	}
	a := p.Runs[2]
	if a.Result != store.JobOK || a.FinishedAt == nil || a.Duration == nil || *a.Duration != 30*time.Second || a.Stopped != "token_limit" ||
		a.Projects != 2 || a.Calls != 3 || a.Learnings != 9 || a.Suggestions != 7 || a.RefusedReplies != 1 || a.Missing != 1 ||
		a.WriteErrors != 2 || a.ReadErrors != 3 || a.InputTokens != 1200 || a.OutputTokens != 340 || !a.Priced || a.CostNano != 2500000 {
		t.Errorf("first run = %+v", a)
	}
	b := p.Runs[1]
	if b.Result != store.JobError || b.Stopped != "" || b.Learnings != 4 || b.InputTokens != 50 || b.Priced || b.CostNano != 0 {
		t.Errorf("second run = %+v, want a dropped stop word and no cost for a model with no price", b)
	}
	if c := p.Runs[0]; c.Learnings != 0 || c.Result != store.JobOK || c.Priced {
		t.Errorf("third run = %+v, want zero counts for a detail of another shape", c)
	}
	if got := fmt.Sprintf("%+v", p); strings.Contains(got, secret) || strings.Contains(got, "made up") || strings.Contains(got, "HTTP 401") {
		t.Errorf("the history carries text it should not: %s", got)
	}
}

// TestReviewRunListPagesAndRefusesABadPage: 25 runs are two pages of 20 and 5, a page past the end is empty with
// the total still given, and a negative page is invalid.
func TestReviewRunListPagesAndRefusesABadPage(t *testing.T) {
	r := newAddonRig(t, false)
	for range 25 {
		r.recordRun(addons.AIReviewKey, store.JobOK, "", `{}`)
	}
	for _, c := range []struct{ page, want int }{{0, 20}, {1, 20}, {2, 5}, {3, 0}, {100000, 0}} {
		p, err := r.l.ReviewRunList(r.ctx, ReviewRunListRequest{Page: c.page})
		if err != nil || len(p.Runs) != c.want || p.Total != 25 {
			t.Errorf("page %d: %d runs of %d, %v; want %d of 25", c.page, len(p.Runs), p.Total, err, c.want)
		}
	}
	_, err := r.l.ReviewRunList(r.ctx, ReviewRunListRequest{Page: -1})
	wantKind(t, err, KindInvalid, "a negative page")
}
