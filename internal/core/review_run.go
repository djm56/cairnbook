package core

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"time"
	"unicode/utf8"

	"github.com/djm56/cairnbook/internal/addons"
	"github.com/djm56/cairnbook/internal/store"
)

// The calls the AI review's run makes into core (PLAN M6.8 item 6 cut (d), DESIGN §10.4). None is a Service
// call, none has a route, and none checks a caller: they are for the server's own run (internal/reviewrun),
// like ReviewInputs, which takes the project as an argument. What each may do is narrow on purpose:
//   - ReviewSettings and ReviewSchedule read the add-on's settings, never its key;
//   - ReviewProviderKey is the one door to the clear provider key, for the one add-on that holds it;
//   - ReviewRecommend writes a suggestion as the reserved agent ReviewAgent, through the checks of
//     LearningRecommend, and changes no status;
//   - ReviewDirectiveRecommend writes a suggestion on a directive the same way (review_directives.go), and
//     changes no directive; ReviewDecisionHistory reads the operator's recent rejections and overrides of the
//     review's suggestions (item 9);
//   - ReviewPropose writes a directive proposal as ReviewAgent through the checks of DirectivePropose, and
//     skips a group a waiting proposal already covers; it ratifies nothing;
//   - ReviewRecordFailures, ReviewSpendTotals, ReviewSpendReserve, ReviewSpendSettle and ReviewModelPrice read and write the run's own
//     state (migration 0019) and the price list. A failure record is removed by ReviewRecommend, in the
//     transaction that writes the suggestion.
// There is no call here that decides a learning or ratifies a directive (CONTRACT item 95).

// ReviewSettings is the AI review add-on's settings as the run reads them: the stored value of each, or the
// default until an admin has saved one. Every value passed its setting's own check when it was saved.
type ReviewSettings struct {
	// Provider is addons.ProviderAnthropic or addons.ProviderOpenAICompatible; BaseURL and Model are as typed.
	Provider, BaseURL, Model string
	// OpenCodeSession is the OpenCode session header setting: when true, an openai-compatible client sends
	// x-opencode-session (review.WithSession).
	OpenCodeSession bool
	// EveryHours is the stored Run every setting, in hours. It is read by the job only when the schedule is
	// every-hours: Every and Daily hold the schedule as the job reads it.
	EveryHours int
	// Every is the time between runs for an every-hours schedule, and 0 for a daily one. Daily is the daily
	// schedule, or nil for an every-hours one. Both come from addons.ScheduleFromValues over the stored values,
	// the one reader of the schedule.
	Every time.Duration
	Daily *addons.DailyAt
	// Projects are the projects an admin ticked, sorted: the only projects the review reads or sends.
	Projects []string
	// LearningsPerRun, ProposalsPerRun and TokensPerRun are the per-run limits.
	LearningsPerRun, ProposalsPerRun, TokensPerRun int
	// CostDayCents and CostMonthCents are the cost limits, in US cents, for a UTC day and a UTC month.
	CostDayCents, CostMonthCents int
	// AllowedRanges is the text of the allowed private ranges (addons.ParseAllowedRanges reads it).
	AllowedRanges string
}

// ReviewSettings returns the settings of the AI review add-on. It reads the addons row, so a change an admin has
// just saved is seen by the next call. It is not a call a caller makes and takes no session, and it does not
// say whether the add-on is on (AddonActive does). It returns not_found when this build does not register the
// add-on.
func (l *Local) ReviewSettings(ctx context.Context) (ReviewSettings, error) {
	a, ok := l.addons.Get(addons.AIReviewKey)
	if !ok {
		return ReviewSettings{}, NotFound("add-on %s is not built into this server", addons.AIReviewKey)
	}
	row, err := store.GetAddon(ctx, l.st, a.Key)
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		return ReviewSettings{}, err
	}
	saved, err := decodeAddonSettings(row.Settings)
	if err != nil {
		return ReviewSettings{}, fmt.Errorf("core: settings of add-on %s: %w", a.Key, err)
	}
	text := map[string]string{}
	for _, s := range a.Settings {
		text[s.Key] = s.DefaultText()
		if v, ok := saved[s.Key]; ok {
			text[s.Key] = addons.Format(v)
		}
	}
	out := ReviewSettings{
		Provider: text[addons.SettingProvider], BaseURL: text[addons.SettingBaseURL], Model: text[addons.SettingModel],
		Projects: addons.ProjectNames(text[addons.SettingProjectsOptedIn]), AllowedRanges: text[addons.SettingAllowedRanges],
		OpenCodeSession: text[addons.SettingOpenCodeSession] == "true",
	}
	for key, dst := range map[string]*int{
		addons.SettingEveryHours: &out.EveryHours, addons.SettingLearningsPerRun: &out.LearningsPerRun,
		addons.SettingProposalsPerRun: &out.ProposalsPerRun, addons.SettingTokensPerRun: &out.TokensPerRun,
		addons.SettingCostDayCents: &out.CostDayCents, addons.SettingCostMonthCents: &out.CostMonthCents,
	} {
		n, err := strconv.Atoi(text[key])
		if err != nil {
			return ReviewSettings{}, fmt.Errorf("core: setting %s of add-on %s is not a number", key, a.Key)
		}
		*dst = n
	}
	out.Every, out.Daily, err = addons.ScheduleFromValues(saved)
	if err != nil {
		return ReviewSettings{}, fmt.Errorf("core: schedule of add-on %s: %w", a.Key, err)
	}
	return out, nil
}

// BackoffBase is the time a learning's back-off is counted in: the interval of an every-hours schedule, and 24
// hours (addons.DefaultEvery) for a daily one, which has no interval of its own.
func (s ReviewSettings) BackoffBase() time.Duration {
	if s.Daily != nil || s.Every <= 0 {
		return addons.DefaultEvery
	}
	return s.Every
}

// ReviewSchedule returns the schedule of the AI review as the add-on's job reports it (addons.Job.Schedule, the
// one place the schedule is read): addons.ScheduleFromValues over the stored settings, so an interval for
// every-hours or a daily time for daily. An error makes the scheduler's reading of the job Cadence.Unread: the
// job is not started, claimed or deferred until a read works, and the scheduler logs it at Warn (at most once
// an hour). Only the admin's resume of a paused job falls back on the declared schedule.
func (l *Local) ReviewSchedule(ctx context.Context) (time.Duration, *addons.DailyAt, error) {
	s, err := l.ReviewSettings(ctx)
	if err != nil {
		return 0, nil, err
	}
	return s.Every, s.Daily, nil
}

// ReviewProviderKey is the one door to the clear provider key of the AI review, for the code that calls the
// provider. It returns the key and true when one is stored and opens, and "" and false when none is stored or
// the one stored cannot be opened (the add-on is then not active anyway: needs_key). A database error is
// returned. The caller puts the key in the provider's auth header and nowhere else: not in a log, an error, a
// run row or a field of a struct that prints.
func (l *Local) ReviewProviderKey(ctx context.Context) (string, bool, error) {
	key, err := l.providerKey(ctx, l.st, addons.AIReviewKey)
	if errors.Is(err, errKeyUnavailable) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	return key, true, nil
}

// ReviewRecommend writes the AI review's suggestion for one learning of project: a recommendation under the
// reserved agent name ReviewAgent, through every check of LearningRecommend (the verdict, the reason length, the
// cites, a proposed learning, a superseded-by learning of the same project). It never changes the learning's
// status. When inputHash is not empty, the hash of the input the suggestion was made from is stored in the same
// transaction, and any failure record of the learning is removed, so the next run skips the learning while its
// input is unchanged. It does not count as the project being seen. It checks no caller; the run is the only
// caller. entry must come from ValidateReviewOutput: this does not re-check that its cites are in the evidence.
// model is the model setting the call was made with, stored on the recommendation (migration 0020): "" stores none,
// and a name over maxModelRunes characters is invalid.
func (l *Local) ReviewRecommend(ctx context.Context, project string, entry ReviewEntry, inputHash, model string) error {
	if blank(project) || !ValidProjectName(project) {
		return Invalid("a project is required")
	}
	if inputHash != "" && !reviewHashPattern.MatchString(inputHash) {
		return Invalid("an input hash is 64 lower-case hex characters")
	}
	if err := checkReviewModel(model); err != nil {
		return err
	}
	c := Caller{Project: project, Agent: ReviewAgent}
	_, err := l.recommend(ctx, c, LearningRecommendRequest{
		ID: entry.LearningID, Verdict: entry.Verdict, SupersededBy: entry.SupersededBy, Reason: entry.Reason, Cites: entry.Cites,
	}, inputHash, model, false)
	return err
}

// maxModelRunes is the longest model name the review stores on a suggestion.
const maxModelRunes = 200

// checkReviewModel returns invalid for a model name over maxModelRunes characters, and nil for "" or any other.
func checkReviewModel(model string) error {
	if n := utf8.RuneCountInString(model); n > maxModelRunes {
		return Invalid("the model name is %d characters: keep it to %d", n, maxModelRunes)
	}
	return nil
}

// ReviewPropose writes the AI review's directive proposal for project as the reserved agent ReviewAgent, through
// every check of DirectivePropose (the scope, the title and rule, the evidence: at most 20 learnings and tasks of
// the project, the learnings not rejected, retired or superseded). It writes nothing and returns covered true
// when a proposal of the project that is still waiting (status proposed) already cites every learning and every
// task that p cites, from any agent: that group is covered, and a second proposal for it would only repeat the
// first (M6.8 item 6, cut (e); the plugin command's step 5 skips such a group the same way). A group that
// overlaps a waiting proposal in part is not covered. It does not count as the project being seen. It checks
// no caller; the run is the only caller. p must come from ValidateReviewOutput: this does not re-check that its
// evidence was in the input the model was given, only what DirectivePropose checks.
//
// The read of the waiting proposals and the write are two transactions, so a proposal made by another writer
// between them is not seen; the run is one job at a time, and the worst case is one repeated proposal that the
// operator declines.
func (l *Local) ReviewPropose(ctx context.Context, project string, p ReviewProposal) (covered bool, err error) {
	if blank(project) || !ValidProjectName(project) {
		return false, Invalid("a project is required")
	}
	var before *int64
	for {
		rows, more, err := store.ListProposals(ctx, l.st, store.ProposalFilter{
			Project: project, Statuses: []string{string(ProposalProposed)}, Before: before, Limit: 100,
		})
		if err != nil {
			return false, err
		}
		for _, r := range rows {
			var ev Evidence
			if err := json.Unmarshal([]byte(r.EvidenceLearnings), &ev.Learnings); err != nil {
				return false, fmt.Errorf("directive proposal %d: evidence learnings: %w", r.ID, err)
			}
			if err := json.Unmarshal([]byte(r.EvidenceTasks), &ev.Tasks); err != nil {
				return false, fmt.Errorf("directive proposal %d: evidence tasks: %w", r.ID, err)
			}
			if evidenceWithin(p.Evidence, ev) {
				return true, nil
			}
		}
		if !more || len(rows) == 0 {
			break
		}
		before = &rows[len(rows)-1].ID
	}
	_, err = l.propose(ctx, Caller{Project: project, Agent: ReviewAgent}, DirectiveProposeRequest{
		Scope: p.Scope, Role: p.Role, Title: p.Title, AppliesWhen: p.AppliesWhen, Rule: p.Rule,
		Rationale: p.Rationale, ReviewerCheck: p.ReviewerCheck, Evidence: p.Evidence,
	}, false)
	return false, err
}

// evidenceWithin reports whether every learning and task of a is also in b.
func evidenceWithin(a, b Evidence) bool {
	for _, id := range a.Learnings {
		if !slices.Contains(b.Learnings, id) {
			return false
		}
	}
	for _, t := range a.Tasks {
		if !slices.Contains(b.Tasks, t) {
			return false
		}
	}
	return true
}

// maxReviewBackoff is the longest a learning is held back after failures.
const maxReviewBackoff = 14 * 24 * time.Hour

// reviewBackoff returns how long a learning is left out of the review after its failures-th failure in a
// row: twice the base interval for the first, doubled for each next, at most maxReviewBackoff. So the first
// failure skips one run, the second three, and a learning that never answers is tried about every two weeks,
// whatever the interval, and never holds a slot in between. every is the base interval (ReviewSettings.BackoffBase:
// the schedule's interval, or 24 hours for a daily schedule, which runs once a day).
func reviewBackoff(failures int, every time.Duration) time.Duration {
	if every <= 0 {
		every = addons.DefaultEvery
	}
	d := 2 * every
	for i := 1; i < failures && d < maxReviewBackoff; i++ {
		d *= 2
	}
	return min(d, maxReviewBackoff)
}

// ReviewRecordFailures records that a run failed to answer each learning in ids (a reply that was refused, was
// cut off, or left the learning out): its failure count goes up by one and it is held back from the next
// runs for reviewBackoff. A transport failure is not recorded, since it says nothing of the learning. The
// learnings must exist.
//
// Write function: it opens its own transaction.
func (l *Local) ReviewRecordFailures(ctx context.Context, ids []int64) error {
	if len(ids) == 0 {
		return nil
	}
	s, err := l.ReviewSettings(ctx)
	if err != nil {
		return err
	}
	every := s.BackoffBase()
	return l.st.WithTx(ctx, func(q store.Querier) error {
		now := l.now()
		old, err := store.ReviewFailures(ctx, q, ids)
		if err != nil {
			return err
		}
		for _, id := range ids {
			n := old[id].Failures + 1
			if err := store.SetReviewFailure(ctx, q, store.ReviewFailureRow{
				LearningID: id, Failures: n, LastFailedAt: now, RetryAfter: now.Add(reviewBackoff(n, every)),
			}); err != nil {
				return err
			}
		}
		return nil
	})
}

// ReviewSpend is what the AI review has spent: the tokens the provider reported, the cost in nano-US dollars of
// the calls whose model had a price (the unit of model_prices), and the tokens of those that had none.
type ReviewSpend struct {
	InputTokens, OutputTokens, CostNano, UnpricedTokens int64
}

// ReviewSpendTotals returns the spend of the AI review so far on the current UTC day and in the current UTC
// month (migration 0019). It reads what earlier runs recorded, and writes nothing.
func (l *Local) ReviewSpendTotals(ctx context.Context) (day, month ReviewSpend, err error) {
	now := l.now()
	today := now.Format(reviewDayLayout)
	first := now.Format(reviewMonthLayout) + "-01"
	d, err := store.ReviewSpendBetween(ctx, l.st, today, today)
	if err != nil {
		return ReviewSpend{}, ReviewSpend{}, err
	}
	m, err := store.ReviewSpendBetween(ctx, l.st, first, today)
	if err != nil {
		return ReviewSpend{}, ReviewSpend{}, err
	}
	return ReviewSpend(d), ReviewSpend(m), nil
}

// The day and month forms of the spend rows.
const (
	reviewDayLayout   = "2006-01-02"
	reviewMonthLayout = "2006-01"
)

// ReviewSpendAdd adds s to the AI review's spend of the current UTC day. It is ReviewSpendReserve without the
// returned day: the run itself uses the reserve-then-settle pair (ReviewSpendReserve before a call,
// ReviewSpendSettle after it), and this is for a plain addition that is never settled.
//
// Write function: it opens its own transaction.
func (l *Local) ReviewSpendAdd(ctx context.Context, s ReviewSpend) error {
	_, err := l.ReviewSpendReserve(ctx, s)
	return err
}

// ReviewSpendReserve adds s, the worst case of a provider call about to be made, to the AI review's spend of the
// current UTC day, and returns that day (YYYY-MM-DD) so the call can be settled against the same row even if
// midnight passes under it. The run calls it before it sends a request, so what a call may have cost is
// counted whether or not a count ever comes back, and survives a crash of the process under the call.
//
// Write function: it opens its own transaction.
func (l *Local) ReviewSpendReserve(ctx context.Context, s ReviewSpend) (string, error) {
	if s.InputTokens < 0 || s.OutputTokens < 0 || s.CostNano < 0 || s.UnpricedTokens < 0 {
		return "", Invalid("a spend is never negative")
	}
	day := l.now().Format(reviewDayLayout)
	err := l.st.WithTx(ctx, func(q store.Querier) error { return store.AddReviewSpend(ctx, q, day, store.ReviewSpend(s)) })
	if err != nil {
		return "", err
	}
	return day, nil
}

// ReviewSpendSettle replaces a reservation made with ReviewSpendReserve by what the call really used: it adds
// actual minus reserved to the spend of day, the day the reservation returned. The run calls it only for a call
// whose provider reported its counts; any other call keeps its reservation. Both figures must be non-negative.
// The difference may be negative; the row never goes below zero, because the reservation is in it.
//
// Write function: it opens its own transaction.
func (l *Local) ReviewSpendSettle(ctx context.Context, day string, reserved, actual ReviewSpend) error {
	for _, s := range []ReviewSpend{reserved, actual} {
		if s.InputTokens < 0 || s.OutputTokens < 0 || s.CostNano < 0 || s.UnpricedTokens < 0 {
			return Invalid("a spend is never negative")
		}
	}
	delta := ReviewSpend{
		InputTokens:    actual.InputTokens - reserved.InputTokens,
		OutputTokens:   actual.OutputTokens - reserved.OutputTokens,
		CostNano:       actual.CostNano - reserved.CostNano,
		UnpricedTokens: actual.UnpricedTokens - reserved.UnpricedTokens,
	}
	return l.st.WithTx(ctx, func(q store.Querier) error { return store.AdjustReviewSpend(ctx, q, day, store.ReviewSpend(delta)) })
}

// ReviewPrice is the price of a model in nano-US dollars for one input token and one output token.
type ReviewPrice struct {
	InputNano, OutputNano int64
}

// ReviewModelPrice returns the price of model in force today (UTC) from the price list the operator keeps
// (model_prices), and false when the model has none. The cache prices are not read: a review call sends no
// cache control, so a provider's cache counts are not asked for.
func (l *Local) ReviewModelPrice(ctx context.Context, model string) (ReviewPrice, bool, error) {
	p, ok, err := store.ModelPriceInForce(ctx, l.st, model, l.now().Format(reviewDayLayout))
	if err != nil || !ok {
		return ReviewPrice{}, false, err
	}
	return ReviewPrice{InputNano: p.Input, OutputNano: p.Output}, true, nil
}
