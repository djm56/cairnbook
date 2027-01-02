package core

import (
	"context"
	"encoding/json"
	"time"

	"github.com/djm56/cairnbook/internal/addons"
	"github.com/djm56/cairnbook/internal/store"
)

// The AI review's run history (PLAN M6.8 item 6 cut (f), DESIGN §10.4). The scheduler writes one job_runs row for
// each run, and the run reports its counts into the row's detail (internal/reviewrun). ReviewRunList reads those
// rows back for the admin page. It is an admin call, as AddonList is (rule 13: a key of any scope is
// session_required, a password session that is not an admin's is admin_only).
//
// What it returns is counts and fixed words only. A run row also holds an error text and a free-form detail
// object; neither is passed on, so no text a provider, a reply or a setting could have put there reaches the
// page: the detail is decoded into the fixed fields of ReviewRunInfo and anything else in it is dropped.

// ReviewRunsPerPage is how many runs one page of the history holds.
const ReviewRunsPerPage = 20

// reviewStopWords are the fixed words a run reports in Detail.Stopped (internal/reviewrun) for a run that ended
// before it had gone through every project, or did nothing. ReviewRunInfo.Stopped holds one of them or "": a
// word not in this set is dropped, so a stored value that is not one of ours is never shown. A test in
// internal/reviewrun reads that package's stop constants from its source and holds this set equal to them; a test
// in internal/ui holds every word here to a sentence.
var reviewStopWords = map[string]bool{
	"add_on_off": true, "no_projects_ticked": true, "token_limit": true, "cost_limit_day": true, "cost_limit_month": true,
}

// ReviewStopWords returns the fixed words ReviewRunInfo.Stopped can hold, in no particular order. It is for the
// tests that keep this list, the run's own constants and the page's sentences the same.
func ReviewStopWords() []string {
	out := make([]string, 0, len(reviewStopWords))
	for w := range reviewStopWords {
		out = append(out, w)
	}
	return out
}

// ReviewRunListRequest asks for page Page (1 or more; 0 is page 1) of the AI review's runs.
type ReviewRunListRequest struct {
	Page int
}

// ReviewRunInfo is one run of the AI review as the history shows it. Result is the scheduler's word for how
// the run ended: "running", "ok", "error", "canceled" or "abandoned". FinishedAt and Duration are nil while the
// run is under way. Stopped is one of the fixed stop words or "". The counts are those of the run's detail
// (zero for a run that reported none, such as one still running or one that died); Priced is set when the
// run's model had a price, and CostNano is then its cost in nano-US dollars (CostNano is 0 and Priced false for
// a model with no price, which the run was held to its token limit alone for).
type ReviewRunInfo struct {
	ID         int64
	StartedAt  time.Time
	FinishedAt *time.Time
	Duration   *time.Duration
	Result     string
	Stopped    string

	Projects, Calls, Learnings, Suggestions int
	RefusedReplies, Missing, WriteErrors    int
	ReadErrors                              int
	// ProposalsWritten is how many directive proposals the run wrote, and ProposalErrors how many core refused to
	// write. The proposals the run dropped at its limit or skipped as already covered are left out: neither is a
	// failure, and the page has no column for them.
	ProposalsWritten, ProposalErrors int
	// The directive review's own counts (M6.8 item 7), so the totals above can be read as what they are: Calls and
	// RefusedReplies include the directive calls, while Learnings, Suggestions and Missing are learning counts
	// only. DirectiveCalls is how many of Calls reviewed directives, DirectivesSent the directives they sent,
	// DirectiveSuggestions the suggestions written on directives, DirectiveWriteErrors those core refused and
	// DirectivesMissing the directives sent that a valid reply left out (the directive counterpart of Missing).
	DirectiveCalls, DirectivesSent, DirectiveSuggestions, DirectiveWriteErrors, DirectivesMissing int
	// DirectiveCallsNotReached is 1 when a limit stopped the run in the learning calls, so that no directive call
	// was made (the directive review was starved, not switched off), and 0 otherwise.
	DirectiveCallsNotReached  int
	InputTokens, OutputTokens int64
	Priced                    bool
	CostNano                  int64
}

// ReviewRunPage is one page of the history, newest first. Page is the page that was read (1 or more), PerPage is
// ReviewRunsPerPage and Total is how many runs the scheduler still holds, so a caller can work out the last page.
// A page past the end has no Runs.
type ReviewRunPage struct {
	Runs    []ReviewRunInfo
	Page    int
	PerPage int
	Total   int
}

// reviewRunDetail is the part of a run's detail object that is read: the fixed fields of reviewrun.Detail that
// the history shows. Fields it does not name are ignored by the decoder.
type reviewRunDetail struct {
	Stopped        string `json:"stopped"`
	Projects       int    `json:"projects"`
	Calls          int    `json:"calls"`
	Learnings      int    `json:"learnings"`
	Suggestions    int    `json:"suggestions"`
	RefusedReplies int    `json:"refused_replies"`
	Missing        int    `json:"missing"`
	WriteErrors    int    `json:"write_errors"`
	ReadErrors     int    `json:"read_errors"`
	// ProposalsWritten and ProposalErrors are the directive proposal counts (cut (e)); a run recorded before
	// that cut has neither, and they read as zero.
	ProposalsWritten int `json:"proposals_written"`
	ProposalErrors   int `json:"proposal_errors"`
	// The directive review's counts (M6.8 item 7); a run recorded before it has none, and they read as zero.
	DirectiveCalls       int    `json:"directive_calls"`
	DirectivesSent       int    `json:"directives_sent"`
	DirectiveSuggestions int    `json:"directive_suggestions"`
	DirectiveWriteErrors int    `json:"directive_write_errors"`
	DirectivesMissing    int    `json:"directives_missing"`
	InputTokens          int64  `json:"input_tokens"`
	OutputTokens         int64  `json:"output_tokens"`
	CostNano             int64  `json:"cost_nano_usd"`
	CostLimits           string `json:"cost_limits"`
	// DirectiveCallsNotReached is read as zero for a run recorded before it existed.
	DirectiveCallsNotReached int `json:"directive_calls_not_reached"`
}

// ReviewRunList returns one page of the AI review's runs, newest first, ReviewRunsPerPage to a page (admin call,
// rule 13). The page and the total come from one read transaction, and nothing is written. It does not depend on
// the add-on being built in or switched on: runs that were recorded stay readable. Errors: session_required,
// admin_only, invalid for a negative page.
func (l *Local) ReviewRunList(ctx context.Context, req ReviewRunListRequest) (*ReviewRunPage, error) {
	c, err := adminFor(ctx)
	if err != nil {
		return nil, err
	}
	if req.Page < 0 {
		return nil, Invalid("the page must be 1 or more")
	}
	page := max(req.Page, 1)
	out := &ReviewRunPage{Page: page, PerPage: ReviewRunsPerPage}
	var rows []store.JobRunRow
	err = l.st.WithReadTx(ctx, func(q store.Querier) error {
		if _, err := requireActor(ctx, q, c, true); err != nil {
			return err
		}
		if out.Total, err = store.CountJobRuns(ctx, q, addons.AIReviewKey); err != nil {
			return err
		}
		// A page whose first row lies past the last is empty; the guard also keeps the offset from overflowing
		// for a hostile page number.
		if (page - 1) > out.Total/ReviewRunsPerPage {
			return nil
		}
		rows, err = store.ListJobRunsPage(ctx, q, addons.AIReviewKey, ReviewRunsPerPage, (page-1)*ReviewRunsPerPage)
		return err
	})
	if err != nil {
		return nil, err
	}
	out.Runs = make([]ReviewRunInfo, 0, len(rows))
	for _, r := range rows {
		out.Runs = append(out.Runs, reviewRunInfoOf(r))
	}
	return out, nil
}

// reviewRunInfoOf turns a stored run row into ReviewRunInfo. The error text of the row is not read. A detail
// that is not the object the run writes gives zero counts rather than an error: the history still lists the
// run, with its times and result.
func reviewRunInfoOf(r store.JobRunRow) ReviewRunInfo {
	info := DecodeReviewRunDetail(r.Detail)
	info.ID, info.StartedAt, info.FinishedAt, info.Result = r.ID, r.StartedAt, r.FinishedAt, r.Result
	if r.DurationMS != nil {
		d := time.Duration(*r.DurationMS) * time.Millisecond
		info.Duration = &d
	}
	return info
}

// DecodeReviewRunDetail reads a run's detail object (reviewrun.Detail as JSON) into the count fields of a
// ReviewRunInfo and leaves its row fields (ID, times, Result) empty. It is the one decoder the history uses, and
// is exported so that a test in internal/reviewrun can hold it to that package's Detail. A detail that is not
// the object the run writes gives zero counts; a stop word that is not one of ReviewStopWords is dropped.
func DecodeReviewRunDetail(detail string) ReviewRunInfo {
	var info ReviewRunInfo
	var d reviewRunDetail
	if json.Unmarshal([]byte(detail), &d) != nil {
		return info
	}
	if reviewStopWords[d.Stopped] {
		info.Stopped = d.Stopped
	}
	info.Projects, info.Calls, info.Learnings, info.Suggestions = max(d.Projects, 0), max(d.Calls, 0), max(d.Learnings, 0), max(d.Suggestions, 0)
	info.RefusedReplies, info.Missing, info.WriteErrors, info.ReadErrors = max(d.RefusedReplies, 0), max(d.Missing, 0), max(d.WriteErrors, 0), max(d.ReadErrors, 0)
	info.ProposalsWritten, info.ProposalErrors = max(d.ProposalsWritten, 0), max(d.ProposalErrors, 0)
	info.DirectiveCalls, info.DirectivesSent = max(d.DirectiveCalls, 0), max(d.DirectivesSent, 0)
	info.DirectiveSuggestions, info.DirectiveWriteErrors = max(d.DirectiveSuggestions, 0), max(d.DirectiveWriteErrors, 0)
	info.DirectivesMissing = max(d.DirectivesMissing, 0)
	info.DirectiveCallsNotReached = min(max(d.DirectiveCallsNotReached, 0), 1)
	info.InputTokens, info.OutputTokens = max(d.InputTokens, 0), max(d.OutputTokens, 0)
	if d.CostLimits == "priced" {
		info.Priced, info.CostNano = true, max(d.CostNano, 0)
	}
	return info
}
