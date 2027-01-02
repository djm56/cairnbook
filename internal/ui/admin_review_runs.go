package ui

import (
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"github.com/djm56/cairnbook/internal/core"
)

// The AI review's run history page, GET /ui/admin/ai-review/runs (PLAN M6.8 item 6 cut (f), DESIGN §10.4). It lists
// the runs the scheduler recorded for the add-on, newest first, 20 to a page, with the counts each run reported:
// learnings sent, suggestions written (with the directive proposals, when there are any), the directives sent and the
// suggestions written on them, replies refused, other failures, tokens and, for a model with a price, the cost. It shows counts and fixed words only. The error text of a run row and any text a run's detail could hold
// are not read by core (core.ReviewRunList), so nothing an agent, a provider or a setting wrote reaches the page.
// Like the other /ui/admin pages it is for an admin's password session only (adminPage: a key of any scope is 403
// session_required, another role 403 admin_only), and core checks the caller again.

// reviewStopText says in words why a run ended early or did nothing, for each fixed stop word of
// core.ReviewRunInfo.Stopped. A word not in the map is not shown.
var reviewStopText = map[string]string{
	"add_on_off":         "the add-on was off",
	"no_projects_ticked": "no project is ticked",
	"token_limit":        "stopped at the tokens-per-run limit",
	"cost_limit_day":     "stopped at the cost limit for the day",
	"cost_limit_month":   "stopped at the cost limit for the month",
}

// reviewResultText is the page's word for each result the scheduler records, with the pill class that draws it.
var reviewResultText = map[string]struct{ Word, Class string }{
	"running":   {"running", "pill-off"},
	"ok":        {"completed", "pill-on"},
	"error":     {"failed", "pill-blocked"},
	"canceled":  {"canceled", "pill-off"},
	"abandoned": {"abandoned", "pill-blocked"},
}

// reviewRunRow is one run as the page shows it. Every field is text or a number: Ended and Took are "" for a run
// still under way. Stopped is a sentence or "". Learnings and Suggestions are the learnings sent and the suggestions
// written on them; Directives and DirectiveSuggestions are the same for the directive review, and each is shown
// after its learning figure, so no total mixes the two. Proposals is the directive proposals the run wrote, shown in
// the Written cell after the suggestions. Refused counts the replies turned down, learning and directive calls
// together. Failures is the sum of the missing learnings and directives (a valid reply left them out), the suggestions
// and the proposals core refused to write and the reads that failed. Cost is "none" for a model with no price.
type reviewRunRow struct {
	ID                     int64
	Started, Ended, Took   string
	Result, ResultClass    string
	Stopped                string
	Learnings, Suggestions int
	Directives             int
	DirectiveSuggestions   int
	DirectivesNotReached   bool // a limit stopped the learning calls, so no directive call was made
	Proposals              int
	Refused, Failures      int
	Tokens, Cost           string
}

// adminReviewRunsPage is the data of GET /ui/admin/ai-review/runs. Pager is nil when there is no run. PastEnd is
// set when the page asked for is past the last one, and Requested is that number.
type adminReviewRunsPage struct {
	Runs      []reviewRunRow
	Pager     *pager
	PastEnd   bool
	Requested int
}

// adminReviewRuns is GET /ui/admin/ai-review/runs: the AI review's runs, newest first, paged by number. A page
// parameter that is not a whole number from 1 up is 400.
func (u *ui) adminReviewRuns(w http.ResponseWriter, r *http.Request, s signedIn) {
	ctx := readerCtx(r, s, "")
	page, ok := pageNumber(r.URL.Query().Get("page"))
	if !ok {
		u.pageFail(ctx, w, s, http.StatusBadRequest, msgBadPage)
		return
	}
	res, err := u.cfg.Admin.ReviewRunList(ctx, core.ReviewRunListRequest{Page: page})
	if err != nil {
		u.adminFail(w, r, s, err)
		return
	}
	out := adminReviewRunsPage{
		Runs:      make([]reviewRunRow, 0, len(res.Runs)),
		Pager:     newPager(page, res.Total, res.PerPage, "run", "runs", pageHrefFunc(pathAdminReviewRuns, url.Values{})),
		Requested: page,
	}
	out.PastEnd = out.Pager != nil && page > out.Pager.Pages
	for _, run := range res.Runs {
		out.Runs = append(out.Runs, reviewRunRowOf(run))
	}
	u.render(w, http.StatusOK, "admin_review_runs", view{Title: "AI review runs", Nav: u.navFor(ctx, s), Page: out})
}

// reviewRunRowOf turns core's run into the page's row.
func reviewRunRowOf(r core.ReviewRunInfo) reviewRunRow {
	res := reviewResultText[r.Result]
	if res.Word == "" { // a result this build does not know is shown as the neutral word, never as the stored text
		res.Word, res.Class = "unknown", "pill-off"
	}
	row := reviewRunRow{
		ID: r.ID, Started: stampSeconds(r.StartedAt), Result: res.Word, ResultClass: res.Class,
		Stopped: reviewStopText[r.Stopped], Learnings: r.Learnings, Suggestions: r.Suggestions,
		Directives: r.DirectivesSent, DirectiveSuggestions: r.DirectiveSuggestions, DirectivesNotReached: r.DirectiveCallsNotReached > 0,
		Proposals: r.ProposalsWritten, Refused: r.RefusedReplies,
		Failures: r.Missing + r.WriteErrors + r.ReadErrors + r.ProposalErrors + r.DirectiveWriteErrors + r.DirectivesMissing,
		Tokens:   strconv.FormatInt(r.InputTokens, 10) + " in, " + strconv.FormatInt(r.OutputTokens, 10) + " out", Cost: "none",
	}
	if r.FinishedAt != nil {
		row.Ended = stampSeconds(*r.FinishedAt)
	}
	if r.Duration != nil {
		row.Took = r.Duration.Round(time.Second).String()
	}
	if r.Priced {
		// The cost is in nano-US dollars; four decimals show a run that cost a fraction of a cent.
		row.Cost = fmt.Sprintf("$%.4f", float64(r.CostNano)/1e9)
	}
	return row
}
