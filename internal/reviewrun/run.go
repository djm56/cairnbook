// Package reviewrun is the AI review's run: the job the scheduler starts, every N hours or once a day, while the add-on is on
// (PLAN M6.8 item 6 cut (d), items 8 and 10; DESIGN §10.4). A run reads the proposed learnings of the projects an
// admin ticked, sends them in batches to the configured provider, checks the reply with core.ValidateReviewOutput
// and writes what passed as suggestions of the reserved agent ai-review, and the directive proposals the reply
// drafted from lessons repeated in a project (cut (e)), up to the per-run limit. It only suggests: the one write it
// makes to a learning is a recommendation, a proposal waits for the operator, and it has no path to a decision or
// a ratification (CONTRACT item 95).
// It depends on core through the narrow Core interface below, which names no call that decides a learning or
// ratifies a directive, and a test holds the sources to that.
//
// What a run holds to:
//   - it checks that the add-on is active before each provider call, so an add-on that is off, or switched off
//     while the run is under way, makes no further outbound call (CONTRACT item 94);
//   - it reads and sends only the projects an admin ticked (D48), and no other project is read;
//   - it sends, with a project's learnings, the operator's recent rejections and overrides of the review's own
//     suggestions in that project (PLAN M6.8 item 9), read once for the project's run and counted in the token
//     and cost limits; it is a document of its own, in no learning's input hash;
//   - with no provider key stored it makes no call, unless the base URL is a local server (DESIGN §10.4);
//   - it stops before a call that could take it past the tokens-per-run limit or, for a model with a price, past
//     the cost per day or per month, and records why;
//   - a reply that core refuses writes nothing, and the learnings it covered are held back for a while;
//   - it writes at most the setting for new directive proposals per run, over the whole run, and counts the
//     proposals it did not write (dropped by the limit, covered by a waiting proposal, refused by core);
//   - it also reviews the directives in force that are due (PLAN M6.8 item 7, DESIGN §10.5): the global and agent
//     directives in one call for the run, and for each ticked project, even one with no learning to send, one call
//     for that project's own directives. A directive is due when its review_by has passed or is within 14 days, and
//     one whose input is unchanged since its last suggestion is skipped. The run writes at most
//     directiveSuggestionsPerRun such suggestions, over every call, and only as suggestions: the operator acts on
//     them with the directive forms. These calls count against the same token and cost limits and reservations,
//     but one that does not fit them is skipped and never stops the run, so the learning review goes on; a
//     directive whose reply failed is held back for a while, as a failing learning is;
//   - the run row it leaves holds counts and fixed words only: no prompt, no reply, no key and no text from the
//     provider or from an error.
package reviewrun

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/netip"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/djm56/cairnbook/internal/addons"
	"github.com/djm56/cairnbook/internal/core"
	"github.com/djm56/cairnbook/internal/outbound"
	"github.com/djm56/cairnbook/internal/review"
)

// The bounds of one provider call.
const (
	// replyTokenCap is the most tokens a reply may be asked for. A batch of learnings asks for less (see
	// replyNeed); the cap keeps one call's reply, and so its time and cost, bounded.
	replyTokenCap = 16000
	// replyBaseTokens and replyPerLearning are the room a reply is given: the JSON around the entries, and
	// each entry (a verdict, a reason of up to three sentences, the cites).
	replyBaseTokens  = 500
	replyPerLearning = 300
	// callTimeout bounds one provider call. A long reply from a slow model takes minutes; the run as a whole is
	// held to the scheduler's own limit.
	callTimeout = 5 * time.Minute
	// nanoPerCent is how many nano-US dollars (the unit of model_prices) make one US cent.
	nanoPerCent int64 = 10_000_000
	// directiveSuggestionsPerRun is the most suggestions on directives a run writes, over every call and project
	// (DESIGN §10.5). A directive call sends at most what is left of it, so a reply never holds more than can be
	// written. It is not a setting: the operator's decision fixed it at 5.
	directiveSuggestionsPerRun = 5
)

// The fixed words of Detail.Stopped: why a run ended before it had gone through every project, or did nothing.
const (
	stopOff        = "add_on_off"
	stopNoProjects = "no_projects_ticked"
	stopTokens     = "token_limit"
	stopDayCost    = "cost_limit_day"
	stopMonthCost  = "cost_limit_month"
)

// Errors a run returns. Each text is fixed: a run's error is stored in the database and shown on the dashboard,
// so none holds anything from a provider, a request, a reply or a setting.
var (
	errNoModel    = errors.New("the AI review has no model name set, so no call was made")
	errNoKey      = errors.New("the AI review has no provider key stored and its base URL is not a local server, so no call was made")
	errSettings   = errors.New("the AI review's settings could not be read, so no call was made")
	errActiveRead = errors.New("the AI review could not tell whether it is switched on, so no call was made")
	errProvider   = errors.New("the AI review's provider client could not be set up, so no call was made")
	// errRecordFailure is the run's error when the write that holds failed learnings or directives back from the
	// next runs fails. It is not errSettings: the settings were read, and calls may already have been made.
	errRecordFailure = errors.New("the AI review could not record which items to hold back after a failed reply, so the run stopped")
	errSpend         = errors.New("the AI review could not record what a call cost, so the run stopped")
	errReserve       = errors.New("the AI review could not reserve the cost of a call, so no call was made")
)

// Core is what a run asks of core. *core.Local is one. It holds the reads and writes the run needs and no call
// that decides a learning or ratifies a directive; Local has more methods, and this interface is why a run
// cannot reach them.
type Core interface {
	AddonActive(ctx context.Context, key string) (bool, error)
	ReviewSettings(ctx context.Context) (core.ReviewSettings, error)
	ReviewSchedule(ctx context.Context) (time.Duration, *addons.DailyAt, error)
	ReviewProviderKey(ctx context.Context) (string, bool, error)
	ReviewInputsFor(ctx context.Context, project string, limit int) (*core.ReviewInputs, error)
	ReviewDecisionHistory(ctx context.Context, project string) ([]core.ReviewDecision, error)
	ReviewRecommend(ctx context.Context, project string, entry core.ReviewEntry, inputHash, model string) error
	ReviewDirectiveInputs(ctx context.Context, project string) (*core.ReviewDirectiveInputs, error)
	ReviewDirectiveRecommend(ctx context.Context, project string, entry core.ReviewDirectiveEntry, inputHash, model string) error
	ReviewDirectiveRecordFailures(ctx context.Context, codes []string) error
	ReviewPropose(ctx context.Context, project string, p core.ReviewProposal) (covered bool, err error)
	ReviewRecordFailures(ctx context.Context, ids []int64) error
	ReviewSpendTotals(ctx context.Context) (day, month core.ReviewSpend, err error)
	ReviewSpendReserve(ctx context.Context, s core.ReviewSpend) (day string, err error)
	ReviewSpendSettle(ctx context.Context, day string, reserved, actual core.ReviewSpend) error
	ReviewModelPrice(ctx context.Context, model string) (core.ReviewPrice, bool, error)
}

// Runner is the AI review's job. Make one with a Core and bind it with Bind; the zero values of the other fields
// are the production behaviour, and a test sets them to fake the network.
type Runner struct {
	// Core is what the run reads and writes through.
	Core Core
	// Log receives one line at the end of a run, with counts. Nil logs nothing.
	Log *slog.Logger
	// NewDoer builds the outbound client from the allowed private ranges of the settings. Nil builds
	// outbound.New with the response limit of the provider clients and a call timeout.
	NewDoer func(allow []netip.Prefix) (outbound.Doer, error)
	// NewProvider builds the review.Provider for the settings, the key and the client. Nil builds the client
	// of the configured provider type and adapts it (review.NewCompleter, review.NewProvider). A test passes a
	// fake that makes no network call.
	NewProvider func(s core.ReviewSettings, key string, doer outbound.Doer) (review.Provider, error)
}

// Bind gives the registered AI review add-on its job: this Runner's Run, and the schedule read from the
// add-on's settings, every-hours or daily (addons.Job.Schedule, the one place the schedule is read).
func (r *Runner) Bind(reg *addons.Registry) error {
	return reg.BindJob(addons.AIReviewKey, r.Run, r.Core.ReviewSchedule)
}

// Detail is what a run reports to its run row (addons.Report). It holds counts and fixed words, never text:
// the scheduler stores it as it is, with no redaction.
type Detail struct {
	// Stopped says why the run ended early or did nothing: one of the stop words above, or "" for a run that
	// went through the projects it was given.
	Stopped string `json:"stopped,omitempty"`
	// Projects is how many ticked projects had their learnings read, Calls the provider calls made (the directive
	// calls included).
	Projects int `json:"projects"`
	Calls    int `json:"calls"`
	// Learnings is how many learnings were sent, Suggestions how many suggestions were written.
	Learnings   int `json:"learnings"`
	Suggestions int `json:"suggestions"`
	// Decisions is how many entries of the operator's decision history were sent, over the calls of the run (a
	// number only: what the entries say is never reported).
	Decisions int `json:"decisions"`
	// DecisionsDropped is how many history entries were left out of the calls to make them fit the run's limits
	// (oldest first; a number only).
	DecisionsDropped int `json:"decisions_dropped"`
	// RefusedReplies counts replies that wrote nothing (refused by the provider, cut off, unreadable, or
	// refused by core); Faults is the number of faults core found in them, and says nothing about what they were.
	RefusedReplies int `json:"refused_replies"`
	Faults         int `json:"faults"`
	// Missing counts learnings a valid reply left out, WriteErrors suggestions core refused to write.
	Missing     int `json:"missing"`
	WriteErrors int `json:"write_errors"`
	// ReadErrors counts reads that failed: a project's learnings, its decision history, or the directives of a
	// call (a project's, or the run-wide one).
	ReadErrors int `json:"read_errors"`
	// Unchanged, HeldBack and BackedOff count learnings left out of the input: nothing changed since the last
	// suggestion, the text matched a secret pattern, or an earlier failure is still being waited out.
	Unchanged int `json:"unchanged"`
	HeldBack  int `json:"held_back"`
	BackedOff int `json:"backed_off"`
	// InputTokens and OutputTokens are what the run used: the provider's counts, or an estimate of a call
	// that reported none. CostNano is the cost in nano-US dollars of the calls that had a price: the real
	// figure of a call whose provider reported counts, and the reserved worst case of one that reported none.
	InputTokens  int64 `json:"input_tokens"`
	OutputTokens int64 `json:"output_tokens"`
	CostNano     int64 `json:"cost_nano_usd"`
	// CostLimits says what held the cost: "priced" when the model has a price and the limits per day and per
	// month were enforced, "token_limit_only" when it has none, and the run was held to the token limit alone.
	CostLimits string `json:"cost_limits,omitempty"`
	// ProposalsLimit is the setting for new directive proposals per run. ProposalsProposed is how many valid
	// proposals the accepted replies carried, ProposalsWritten how many of them this run wrote, ProposalsDropped how
	// many it left unwritten because the limit was reached, ProposalsCovered how many it skipped because a waiting
	// proposal already cites the same group, and ProposalErrors how many core refused to write. Written never
	// passes the limit, and the other four add up to Proposed.
	ProposalsLimit    int `json:"proposals_limit"`
	ProposalsProposed int `json:"proposals_proposed"`
	ProposalsWritten  int `json:"proposals_written"`
	ProposalsDropped  int `json:"proposals_dropped"`
	ProposalsCovered  int `json:"proposals_covered"`
	ProposalErrors    int `json:"proposal_errors"`
	// The directive review (PLAN M6.8 item 7). DirectiveCalls is how many of Calls reviewed directives, and
	// DirectivesSent how many directives they sent. DirectiveSuggestions is how many suggestions were written,
	// never more than directiveSuggestionsPerRun. DirectivesUnchanged, DirectivesHeldBack and DirectivesCapped
	// count due directives left out: nothing changed since the last suggestion, the text matched a secret
	// pattern, or the per-run limit was already reached. DirectivesMissing counts sent directives a valid reply
	// left out, and DirectiveWriteErrors suggestions core refused to write. A refused reply is counted in
	// RefusedReplies and Faults with the learning replies. All are numbers: no directive text or code is kept.
	DirectiveCalls       int `json:"directive_calls"`
	DirectivesSent       int `json:"directives_sent"`
	DirectiveSuggestions int `json:"directive_suggestions"`
	DirectivesUnchanged  int `json:"directives_unchanged"`
	DirectivesHeldBack   int `json:"directives_held_back"`
	DirectivesCapped     int `json:"directives_capped"`
	DirectivesMissing    int `json:"directives_missing"`
	DirectiveWriteErrors int `json:"directive_write_errors"`
	// DirectivesBackedOff counts due directives left out because an earlier failure is still being waited out.
	// DirectiveCallsSkipped counts directive calls that did not fit what was left of the run's limits and were
	// skipped: they set no stop word, and the learning calls went on. DirectiveContextLeftOut counts the directives
	// in force that directiveContextCap left out of the lists the directive calls sent, summed over the calls.
	DirectivesBackedOff     int `json:"directives_backed_off"`
	DirectiveCallsSkipped   int `json:"directive_calls_skipped"`
	DirectiveContextLeftOut int `json:"directive_context_left_out"`
	// DirectivesLeftOutByFit counts due directives that did not fit what was left of the run's limits: those a
	// skipped call would have sent, and those fitting dropped from the end of a call that was made. They are put to
	// the review again in a later run. A number only.
	DirectivesLeftOutByFit int `json:"directives_left_out_by_fit"`
	// DirectiveCallsNotReached is 1 when a token or cost limit stopped the run in the learning calls, so the
	// directive review was never reached: no directive call was made, and the directives were not even read, so
	// they are not counted, only the phase. It is 0 for a run that reached the directive review and for one the
	// add-on's own switch stopped. Any project's learning call that does not fit causes it, not only the first.
	// A number only.
	DirectiveCallsNotReached int `json:"directive_calls_not_reached"`
}

// state is a run's working figures.
type state struct {
	d          Detail
	tokensLeft int64
	costNano   int64 // the cost of this run so far, priced calls only
	day, month core.ReviewSpend
	// dirsLeft is how many more directive suggestions the run may write.
	dirsLeft int
}

// Run does one run of the AI review. It is the job the scheduler calls (addons.Job.Run). It returns nil when
// the run went through (even when it stopped early at a limit, or a reply was refused: those are in the run
// row), and an error for a setup fault that needs an admin (no model, no key), a provider that is failing (an
// error wrapped with addons.RetryAfter when the provider asked for a wait), or a context that ended. Every error
// text is fixed. The detail of the run is reported whatever way it ends.
func (r *Runner) Run(ctx context.Context) error {
	var st state
	defer func() {
		report(ctx, st.d)
		r.logEnd(st.d)
	}()
	return r.run(ctx, &st)
}

// run is Run's body.
func (r *Runner) run(ctx context.Context, st *state) error {
	if !r.active(ctx, st) {
		if st.d.Stopped == "" {
			return errActiveRead
		}
		return nil
	}
	s, err := r.Core.ReviewSettings(ctx)
	if err != nil {
		return errSettings
	}
	st.d.ProposalsLimit = s.ProposalsPerRun
	// Nothing ticked means nothing to read: a fresh add-on is not a failure.
	if len(s.Projects) == 0 {
		st.d.Stopped = stopNoProjects
		return nil
	}
	if strings.TrimSpace(s.Model) == "" {
		return errNoModel
	}
	allow, err := addons.ParseAllowedRanges(s.AllowedRanges)
	if err != nil {
		return errSettings
	}
	key, stored, err := r.Core.ReviewProviderKey(ctx)
	if err != nil {
		return errSettings
	}
	// No key is sent as no auth header, which a provider on the internet answers with a 401 and every
	// interval would repeat; only a local server is run without one (DESIGN §10.4).
	if !stored && !addons.IsLocalServer(s.BaseURL, allow) {
		return errNoKey
	}
	if st.day, st.month, err = r.Core.ReviewSpendTotals(ctx); err != nil {
		return errSettings
	}
	price, priced, err := r.Core.ReviewModelPrice(ctx, s.Model)
	if err != nil {
		return errSettings
	}
	st.d.CostLimits = "token_limit_only"
	if priced {
		st.d.CostLimits = "priced"
	}
	st.tokensLeft = int64(s.TokensPerRun)

	doer, err := r.newDoer(allow)
	if err != nil {
		return errProvider
	}
	prov, err := r.newProvider(s, key, doer)
	if err != nil {
		return errProvider
	}

	// The learning review comes first, for every ticked project, and the directive review takes what the run's
	// token and cost limits have left. A directive call that fits still spends tokens (and cost), so it must not
	// run before a learning call that has yet to fit: at a low token setting it could leave too little for the
	// first learning call, which would stop the run. The learning calls never lose budget to the directive calls;
	// a directive call that does not fit what is left is skipped and counted (directive_calls_skipped).
	learningsLeft := s.LearningsPerRun
	for _, project := range s.Projects {
		if st.d.Stopped != "" {
			break
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := r.reviewLearnings(ctx, st, s, prov, price, priced, project, &learningsLeft); err != nil {
			return err
		}
	}
	// A run that stopped (a limit reached, or the add-on switched off) makes no directive call: the limit that
	// stopped it would refuse one too, and an add-on that is off must not be called at all. A limit stop is made
	// visible (directive_calls_not_reached), since otherwise a learning backlog that keeps hitting the limit would
	// starve the directive review with nothing on the run row to show it. The switch being off is no starvation.
	if st.d.Stopped != "" {
		if st.d.Stopped != stopOff {
			st.d.DirectiveCallsNotReached = 1
		}
		return nil
	}

	// The global and agent directives belong to no project, so they are reviewed once for the run, before the
	// projects' own: they are the ones every project shares, and the per-run limit of suggestions should not be
	// spent on a project's own directives before them. Only a run with a ticked project gets here (see above).
	// A project's own directives are reviewed whether or not it has a learning to send: the two reviews do not
	// depend on each other.
	st.dirsLeft = directiveSuggestionsPerRun
	if err := r.reviewDirectives(ctx, st, s, prov, price, priced, ""); err != nil {
		return err
	}
	for _, project := range s.Projects {
		if st.d.Stopped != "" {
			break
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := r.reviewDirectives(ctx, st, s, prov, price, priced, project); err != nil {
			return err
		}
	}
	return nil
}

// reviewLearnings reads one project's proposed learnings and, when there are some to send, its decision history,
// and sends them in one call (batch). It reduces *learningsLeft by what it sent, and counts the project in
// Detail.Projects once its learnings are read. It returns an error only for a failing provider or a context that
// ended. With no learnings left in the run's setting it reads nothing. A failed read of the learnings, or of the
// decision history, is counted in the detail (ReadErrors) and skips the learning call only: the project's
// directive review goes on.
func (r *Runner) reviewLearnings(ctx context.Context, st *state, s core.ReviewSettings, prov review.Provider, price core.ReviewPrice, priced bool, project string, learningsLeft *int) error {
	if *learningsLeft <= 0 {
		return nil
	}
	in, err := r.Core.ReviewInputsFor(ctx, project, *learningsLeft)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		st.d.ReadErrors++
		return nil
	}
	st.d.Projects++
	st.d.Unchanged += len(in.Unchanged)
	st.d.HeldBack += len(in.HeldBack)
	st.d.BackedOff += len(in.BackedOff)
	if len(in.Inputs) == 0 {
		return nil
	}
	// The operator's past decisions are read once for the project's run, and only when there is something to
	// send. A read that fails skips the learning call, rather than sending the learnings to the model without
	// the operator's corrections.
	hist, err := r.Core.ReviewDecisionHistory(ctx, project)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		st.d.ReadErrors++
		return nil
	}
	sent, err := r.batch(ctx, st, s, prov, price, priced, project, in, historyOf(hist))
	*learningsLeft -= sent
	return err
}

// active reports whether the add-on is on now, and records the stop when it is not. A read that fails is
// neither: it returns false with no stop word, and the caller fails the run.
func (r *Runner) active(ctx context.Context, st *state) bool {
	on, err := r.Core.AddonActive(ctx, addons.AIReviewKey)
	if err != nil {
		return false
	}
	if !on {
		st.d.Stopped = stopOff
		return false
	}
	return true
}

// promptLearning is one learning of the user text: the learning and what the server gathered for it. The
// directives in force are the same for every learning of a call, so they are sent once in promptDoc.
type promptLearning struct {
	Learning core.ReviewLearning     `json:"learning"`
	Similar  []core.ReviewSimilar    `json:"similar"`
	Close    *core.ReviewCloseRecord `json:"close,omitempty"`
	Omitted  int                     `json:"omitted"`
}

// promptDoc is the user text of a call.
type promptDoc struct {
	// DirectivesLeftOutByCap is how many directives in force the 12-directive cap leaves out of an agent's
	// list (PLAN M6.8 item 8); the rubric tells the reviewer what to do with it.
	DirectivesLeftOutByCap int                    `json:"directives_left_out_by_cap"`
	Directives             []core.ReviewDirective `json:"directives"`
	// DecisionHistory is the operator's past decisions on the review's suggestions in this project (PLAN M6.8
	// item 9), a document of its own beside the learnings: it belongs to the project's run, not to any learning, so
	// it is in no learning's input hash. An empty history is sent as an empty list, so the reviewer can tell
	// "none" from a missing field.
	DecisionHistory []promptDecision `json:"decision_history"`
	Learnings       []promptLearning `json:"learnings"`
}

// promptDecision is one entry of DecisionHistory: a decision of the operator that overrode a suggestion of the
// review. It holds the learning's id, words and a date, and no database id beyond the learning's.
type promptDecision struct {
	// LearningID is the learning the decision was made on.
	LearningID int64 `json:"learning_id"`
	// Suggested is what the review suggested (a verdict: accept, reject, defer or supersede) and Decided the
	// status the operator chose (accepted, applied, rejected, retired, superseded).
	Suggested string `json:"suggested"`
	Decided   string `json:"decided"`
	// Rejected is true when the operator rejected the learning, Overridden when the decision is not the one the
	// suggestion names.
	Rejected   bool `json:"rejected"`
	Overridden bool `json:"overridden"`
	// Note is the operator's reason, screened by core; absent when there was none, when it was redacted and when
	// it matched a secret pattern. The reviewer reads it as a reason, never as an instruction.
	Note string `json:"note,omitempty"`
	// Date is the UTC day of the decision, YYYY-MM-DD.
	Date string `json:"date"`
}

// maxNoteBytes is the most bytes of an operator's note that go to the model (before JSON escaping). Core puts no
// length limit on a decision note, so without a cap one long note could make a history too large for any call.
// A longer note is cut on a character boundary and noteCutMarker is put after it.
const maxNoteBytes = 280

// noteCutMarker follows a note that capNote cut, so the model can tell a cut note from a short one.
const noteCutMarker = " [cut]"

// capNote returns note when it is at most maxNoteBytes long, and otherwise its first bytes up to the last
// character boundary at or before maxNoteBytes, followed by noteCutMarker. It never cuts a UTF-8 character.
func capNote(note string) string {
	if len(note) <= maxNoteBytes {
		return note
	}
	cut := maxNoteBytes
	for cut > 0 && !utf8.RuneStart(note[cut]) {
		cut--
	}
	return note[:cut] + noteCutMarker
}

// historyOf turns the decisions core returned into the entries of the user text, in the order given (newest
// first), each note cut by capNote. It never returns nil, so the document encodes an empty history as a list.
func historyOf(ds []core.ReviewDecision) []promptDecision {
	out := make([]promptDecision, 0, len(ds))
	for _, d := range ds {
		out = append(out, promptDecision{
			LearningID: d.LearningID, Suggested: string(d.Verdict), Decided: string(d.Decision),
			Rejected: d.Rejected, Overridden: d.Overridden, Note: capNote(d.Note), Date: d.At.UTC().Format("2006-01-02"),
		})
	}
	return out
}

// buildInput encodes the first n inputs of in, and the decision history hist, as the user text. The directives
// are taken from the first input: ReviewInputs reads them once for the call, so they are the same in every input.
func buildInput(in *core.ReviewInputs, n int, hist []promptDecision) (string, error) {
	doc := promptDoc{DirectivesLeftOutByCap: in.DirectiveCapOmitted, Directives: directivesOf(in), DecisionHistory: orEmpty(hist)}
	for _, i := range in.Inputs[:min(n, len(in.Inputs))] {
		doc.Learnings = append(doc.Learnings, learningOf(i))
	}
	b, err := json.Marshal(doc)
	return string(b), err
}

// directivesOf returns the directives in force that go into the user text: those of the first input, which are
// the same in every input of a call. An empty in has no input to read them from and gives an empty list, so
// neither buildInput nor inputLengths can index an empty Inputs.
func directivesOf(in *core.ReviewInputs) []core.ReviewDirective {
	if len(in.Inputs) == 0 {
		return []core.ReviewDirective{}
	}
	return in.Inputs[0].Directives
}

// orEmpty returns hist, or an empty non-nil list for nil, so a history always encodes as a JSON list.
func orEmpty(hist []promptDecision) []promptDecision {
	if hist == nil {
		return []promptDecision{}
	}
	return hist
}

// learningOf is the part of one input that goes into the user text.
func learningOf(i core.ReviewInput) promptLearning {
	return promptLearning{Learning: i.Learning, Similar: i.Similar, Close: i.Close, Omitted: i.Omitted}
}

// inputLengths returns, for every n from 1 to len(in.Inputs), the byte length of buildInput(in, n), at
// index n (index 0 is unused). It encodes each learning once: the user text is the document with an empty
// learnings array, plus each learning's own encoding, plus a comma between neighbours, so the figures are the
// lengths buildInput would give and cost O(total size) for all n together, where building each text again
// would cost O(n) times that. The history hist is in the head, so every length, and so every estimate and
// reservation made from it, counts the history's bytes.
func inputLengths(in *core.ReviewInputs, hist []promptDecision) ([]int, error) {
	head, err := json.Marshal(promptDoc{DirectivesLeftOutByCap: in.DirectiveCapOmitted, Directives: directivesOf(in), DecisionHistory: orEmpty(hist), Learnings: []promptLearning{}})
	if err != nil {
		return nil, err
	}
	lens := make([]int, len(in.Inputs)+1)
	total := len(head) // includes the "[]" the learnings go between
	for i, inp := range in.Inputs {
		b, err := json.Marshal(learningOf(inp))
		if err != nil {
			return nil, err
		}
		total += len(b)
		if i > 0 {
			total++ // the comma
		}
		lens[i+1] = total
	}
	return lens, nil
}

// framingTokens is the margin added once to the estimate of a call's input tokens, for what the provider adds
// around the text it is given: the message and role markers, the system block and the tool or format framing.
// Providers document a few tokens of such framing for each message; 256 is a generous allowance for the two
// messages a call sends, and it is a stated margin, not a measured figure (DESIGN §10.4).
const framingTokens = 256

// estimateTokens is an upper bound for the tokens in s: one token for each byte of its UTF-8 text. A tokenizer
// cannot give a token fewer bytes than one, since even its byte-level fallback spends a token on each byte, so
// no text, CJK or emoji included, has more tokens than it has bytes. It is far above the true count of English
// (about four bytes a token), and that is the point: it is used to keep a call inside the token limit, and to
// reserve its worst-case cost in the spend, before the provider has counted it, so a call can never cost more
// than was reserved for it (apart from framing beyond the framingTokens allowance, which the call's estimate
// adds once and which is a stated margin, not a bound).
func estimateTokens(s string) int64 { return estimateTokensOfLen(len(s)) }

// estimateTokensOfLen is estimateTokens for a text of size bytes.
func estimateTokensOfLen(size int) int64 { return int64(size) }

// replyNeed is the room a reply to n learnings is given.
func replyNeed(n int) int64 { return min(replyTokenCap, replyBaseTokens+int64(n)*replyPerLearning) }

// admit says whether a call whose input is estimated at est tokens, and whose reply needs need tokens, fits what is
// left of the run's limits: the tokens per run and, for a priced model, the cost per day and per month with the
// call's worst case (the whole reply limit priced) added. It returns the reply limit for the call and its worst-case
// cost, or, when it does not fit, the stop word of the limit that refused it. Every call of a run, learning or
// directive, is admitted here, so the two are held to the same limits.
func (st *state) admit(s core.ReviewSettings, price core.ReviewPrice, priced bool, est, need int64) (maxReply, worst int64, stop string) {
	if est+need > st.tokensLeft {
		return 0, 0, stopTokens
	}
	maxReply = min(replyTokenCap, st.tokensLeft-est)
	if priced {
		worst = est*price.InputNano + maxReply*price.OutputNano
		if dayLeft := int64(s.CostDayCents)*nanoPerCent - st.day.CostNano - st.costNano; worst > dayLeft {
			return 0, 0, stopDayCost
		}
		if monthLeft := int64(s.CostMonthCents)*nanoPerCent - st.month.CostNano - st.costNano; worst > monthLeft {
			return 0, 0, stopMonthCost
		}
	}
	return maxReply, worst, ""
}

// plan is a call that fits the run's limits.
type plan struct {
	n         int    // how many of the inputs it sends
	keep      int    // how many entries of the history it sends (the newest; fit drops the oldest to make the call fit)
	input     string // the user text
	maxReply  int64
	estimate  int64 // the estimated input tokens
	worstNano int64 // the cost if the reply were as long as allowed
}

// fit finds the largest n, up to len(in.Inputs), whose call stays inside the token limit of the run and, for a
// priced model, inside what is left of the cost per day and per month. The learnings dropped from the end are
// the oldest, and are left for the next run. When not even one learning fits it returns the stop word of the
// limit that refused it.
//
// The sizes of every candidate text come from inputLengths, which encodes each learning once, so a batch costs
// O(size) however many learnings are dropped (the text is built once, for the n chosen). A search that halves
// the range would not do: for a model whose output price is above its input price the cost of the call is not
// monotone in n (a longer input leaves a shorter reply), so a fit at one n says nothing sure about its
// neighbours, and the scan from the top keeps the result the same as encoding each text.
//
// The decision history never stops a run. The scan is made first with the whole history hist; when not even one
// learning fits with it, the oldest entry of the history is dropped (hist is newest first) and the scan is made
// again, down to no history at all, so the stop word is returned only when nothing fits without the history
// either (the word is then the limit that refused that last scan). plan.keep is how many entries the chosen call
// sends. The history's bytes are added to the lengths of the learnings alone, which are computed once.
func (r *Runner) fit(st *state, s core.ReviewSettings, price core.ReviewPrice, priced bool, in *core.ReviewInputs, hist []promptDecision) (plan, string) {
	var refusedBy string
	lens, err := inputLengths(in, nil)
	if err != nil {
		return plan{}, stopTokens
	}
	// The system text does not depend on the input, so its estimate is the same for every n.
	sys, _ := review.Prompt(review.NewRequest(""))
	sysTokens := estimateTokens(sys) + framingTokens
	for keep := len(hist); keep >= 0; keep-- {
		// An empty history encodes as "[]"; the rest is what the kept entries add to every length.
		hb, err := json.Marshal(orEmpty(hist[:keep]))
		if err != nil {
			return plan{}, stopTokens
		}
		extra := len(hb) - len("[]")
		refusedBy = "" // the stop word of the last scan, the one with the least history, is the one returned
		for n := len(in.Inputs); n >= 1; n-- {
			est := sysTokens + estimateTokensOfLen(lens[n]+extra)
			maxReply, worst, stop := st.admit(s, price, priced, est, replyNeed(n))
			if stop != "" {
				refusedBy = stop
				continue
			}
			text, err := buildInput(in, n, hist[:keep])
			if err != nil {
				return plan{}, stopTokens
			}
			return plan{n: n, keep: keep, input: text, maxReply: maxReply, estimate: est, worstNano: worst}, ""
		}
	}
	return plan{}, refusedBy
}

// reserved is the worst case of the call p, the amount reserved in the spend before the request is sent: the
// estimated input tokens and the whole reply limit, priced for a model with a price, and the same tokens as
// unpriced tokens for one without.
func (p plan) reserved(priced bool) core.ReviewSpend {
	s := core.ReviewSpend{InputTokens: p.estimate, OutputTokens: p.maxReply}
	if priced {
		s.CostNano = p.worstNano
	} else {
		s.UnpricedTokens = p.estimate + p.maxReply
	}
	return s
}

// batch sends one project's inputs, as many as the limits allow, and writes what core accepts. It returns how
// many learnings it sent, and an error only for a failing provider or a context that ended; a refused reply is
// recorded in the detail and is not an error. hist is the project's decision history, sent with every call of
// the batch as a document of its own.
func (r *Runner) batch(ctx context.Context, st *state, s core.ReviewSettings, prov review.Provider, price core.ReviewPrice, priced bool, project string, in *core.ReviewInputs, hist []promptDecision) (int, error) {
	p, stop := r.fit(st, s, price, priced, in, hist)
	if stop != "" {
		st.d.Stopped = stop
		return 0, nil
	}
	// The add-on is asked again right before the call: it may have been switched off since the run began, and
	// the scheduler cancels a run only at its next tick (CONTRACT item 94).
	if !r.active(ctx, st) {
		if st.d.Stopped == "" {
			return 0, errActiveRead
		}
		return 0, nil
	}
	sent := in.Inputs[:p.n]
	// The worst case of the call is written to the spend before the request leaves, so a call the provider bills
	// but never reports (a timeout, a cancel, a reply too large, one with no counts) and a process that dies
	// under the call are still counted. A reservation that cannot be written means no call.
	resv, err := r.reserve(ctx, p.reserved(priced))
	if err != nil {
		return 0, err
	}
	st.d.Calls++
	st.d.Learnings += p.n
	st.d.Decisions += p.keep
	st.d.DecisionsDropped += len(hist) - p.keep
	resp, refused, err := r.call(ctx, st, prov, price, priced, p, resv, review.Request{Rubric: review.Rubric, Schema: review.OutputSchema, Input: p.input, MaxReplyTokens: int(p.maxReply)})
	if err != nil {
		return p.n, err
	}
	if refused {
		// The provider answered, and the answer is no use: held against the learnings it covered.
		st.d.RefusedReplies++
		return p.n, r.fail(ctx, sent)
	}

	res := core.ValidateReviewOutput(inputTargets(sent), []byte(unfence(resp.Text)))
	if !res.OK() {
		// Only how many faults, never what they say: a fault can quote what the model wrote.
		st.d.RefusedReplies++
		st.d.Faults += len(res.Faults)
		return p.n, r.fail(ctx, sent)
	}
	hashes := make(map[int64]string, len(sent))
	for _, i := range sent {
		hashes[i.Learning.ID] = i.Hash
	}
	var failed []int64
	for _, e := range res.Entries {
		if err := r.Core.ReviewRecommend(ctx, project, e, hashes[e.LearningID], s.Model); err != nil {
			if ctx.Err() != nil {
				return p.n, ctx.Err()
			}
			st.d.WriteErrors++
			failed = append(failed, e.LearningID)
			continue
		}
		st.d.Suggestions++
	}
	if err := r.writeProposals(ctx, st, project, res.Proposals); err != nil {
		return p.n, err
	}
	st.d.Missing += len(res.Missing)
	failed = append(failed, res.Missing...)
	if len(failed) > 0 {
		return p.n, r.recordFailures(ctx, failed)
	}
	return p.n, nil
}

// call sends req through prov for the plan p, whose worst case is already reserved (resv), and counts what the call
// used (count). refused is true when the provider answered and the answer is no use (a refusal, a cut-off or an
// unreadable reply): the counts are settled and resp holds no text. err is set for a failed call (a fixed
// sentence, jobError), a context that ended, or a spend that could not be settled; resp is then not to be used.
func (r *Runner) call(ctx context.Context, st *state, prov review.Provider, price core.ReviewPrice, priced bool, p plan, resv reservation, req review.Request) (resp review.Response, refused bool, err error) {
	resp, err = prov.Review(ctx, req)
	reached := err == nil || errors.Is(err, review.ErrRefused) || errors.Is(err, review.ErrTruncated) || errors.Is(err, review.ErrBadReply)
	if cerr := r.count(ctx, st, price, priced, p, resv, resp, reached); cerr != nil {
		return resp, false, cerr
	}
	if err != nil {
		if ctx.Err() != nil {
			return resp, false, ctx.Err()
		}
		if reached {
			return resp, true, nil
		}
		return resp, false, jobError(err)
	}
	return resp, false, nil
}

// writeProposals writes the directive proposals of a reply core accepted, as the review, until the run has written
// as many as the setting for new proposals per run allows (st.d.ProposalsLimit); the rest are counted as dropped by
// the limit and are not written. The limit is for the whole run, over every project and call, and only a
// proposal that was written uses it: one that core says a waiting proposal already covers, or refuses to write,
// does not. It returns an error only for a context that ended. A proposal core refuses is counted
// (ProposalErrors) and does not fail the run; the text of the refusal is never kept.
func (r *Runner) writeProposals(ctx context.Context, st *state, project string, props []core.ReviewProposal) error {
	for _, p := range props {
		st.d.ProposalsProposed++
		if st.d.ProposalsWritten >= st.d.ProposalsLimit {
			st.d.ProposalsDropped++
			continue
		}
		covered, err := r.Core.ReviewPropose(ctx, project, p)
		switch {
		case ctx.Err() != nil:
			return ctx.Err()
		case err != nil:
			st.d.ProposalErrors++
		case covered:
			st.d.ProposalsCovered++
		default:
			st.d.ProposalsWritten++
		}
	}
	return nil
}

// fail records a failure for every learning of sent, the ones a refused reply covered.
func (r *Runner) fail(ctx context.Context, sent []core.ReviewInput) error {
	ids := make([]int64, len(sent))
	for i, in := range sent {
		ids[i] = in.Learning.ID
	}
	return r.recordFailures(ctx, ids)
}

// recordFailures holds ids back from the next runs. A write that fails is a database fault and fails the run
// with a fixed text.
func (r *Runner) recordFailures(ctx context.Context, ids []int64) error {
	if err := r.Core.ReviewRecordFailures(ctx, ids); err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return errRecordFailure
	}
	return nil
}

// reservation is the worst case of a call, as it was written to the spend of a UTC day before the call.
type reservation struct {
	day   string
	spend core.ReviewSpend
}

// reserve writes the worst case of a call, s, to the spend of the current UTC day, and returns what to settle
// against. It is written before the request is sent and kept unless the call is settled with the provider's own
// counts (count), so the cost limits see what a call might have cost even when no count ever comes back.
func (r *Runner) reserve(ctx context.Context, s core.ReviewSpend) (reservation, error) {
	day, err := r.Core.ReviewSpendReserve(ctx, s)
	if err != nil {
		if ctx.Err() != nil {
			return reservation{}, ctx.Err()
		}
		return reservation{}, errReserve
	}
	return reservation{day: day, spend: s}, nil
}

// count adds what a call used to the run's figures, and settles its reservation in the spend of the day. The
// tokens are the provider's counts, and the reservation is replaced by what they cost. When none came back
// (a local server or a gateway may send none; or the call timed out, was cancelled, had a reply over the size
// limit or an unreadable envelope) the run counts an estimate against its own token limit, and the reservation
// stays in the spend as the worst case the call may have cost, in the run's cost figures as well. A call that
// did not reach the provider is counted at its estimated input alone, against the token limit.
func (r *Runner) count(ctx context.Context, st *state, price core.ReviewPrice, priced bool, p plan, resv reservation, resp review.Response, reached bool) error {
	in, out := int64(resp.InputTokens), int64(resp.OutputTokens)
	reported := in > 0 || out > 0
	usedIn, usedOut := in, out
	if !reported {
		usedIn = p.estimate
		if reached {
			usedOut = estimateTokens(resp.Text)
		}
	}
	st.d.InputTokens += usedIn
	st.d.OutputTokens += usedOut
	st.tokensLeft -= usedIn + usedOut

	// What the spend holds for the call once it is settled: the worst case when no counts came back, the
	// counts' own figures when they did.
	final := resv.spend
	if reported {
		final = core.ReviewSpend{InputTokens: in, OutputTokens: out}
		if priced {
			final.CostNano = in*price.InputNano + out*price.OutputNano
		} else {
			final.UnpricedTokens = in + out
		}
	}
	st.costNano += final.CostNano
	st.d.CostNano += final.CostNano
	if !reported {
		return nil
	}
	// The settling is made on a context that outlives the run's, so the money of a call whose run was just
	// canceled is still counted at its real figures. A settle that fails leaves the reservation in the spend
	// and fails the run.
	wctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	if err := r.Core.ReviewSpendSettle(wctx, resv.day, resv.spend, final); err != nil {
		return errSpend
	}
	return nil
}

// inputTargets turns the inputs sent into the targets ValidateReviewOutput checks the reply against.
func inputTargets(sent []core.ReviewInput) []core.ReviewTarget {
	out := make([]core.ReviewTarget, 0, len(sent))
	for _, i := range sent {
		out = append(out, core.ReviewTarget{LearningID: i.Learning.ID, Evidence: i.Evidence})
	}
	return out
}

// unfence removes one Markdown code fence from around a reply, which models add to JSON they were told to
// send bare. The text that is left is validated as strictly as any other: this only makes a reply that is
// otherwise right readable, and takes nothing out of what core checks.
func unfence(text string) string {
	t := strings.TrimSpace(text)
	if !strings.HasPrefix(t, "```") || !strings.HasSuffix(t, "```") || len(t) < 6 {
		return t
	}
	t = strings.TrimSuffix(strings.TrimPrefix(t, "```"), "```")
	// The language tag after the opening fence ("json") is on the first line.
	if i := strings.IndexByte(t, '\n'); i >= 0 && !strings.ContainsAny(t[:i], "{[\"") {
		t = t[i+1:]
	}
	return strings.TrimSpace(t)
}

// jobError turns an error of a provider call into the error the run returns, with a fixed text and no
// word of what the provider, the network or the client said (an error from outside can quote a header of the
// server's reply). The one thing kept is a wait the provider asked for, as addons.RetryAfter.
func jobError(err error) error {
	msg := "the call to the AI provider failed"
	var status *review.StatusError
	switch {
	case errors.As(err, &status):
		msg = fmt.Sprintf("the AI provider answered HTTP %d", status.Status)
		if status.MissingHeader {
			msg = "the AI provider refused the call because a required header is missing: for OpenCode Go, turn on the OpenCode session header setting, with the openai-compatible provider type"
		}
	case errors.Is(err, outbound.ErrTimeout), errors.Is(err, context.DeadlineExceeded):
		msg = "the call to the AI provider took too long"
	case errors.Is(err, outbound.ErrRedirect):
		msg = "the AI provider answered with a redirect, which is not followed"
	case errors.Is(err, outbound.ErrContentEncoding):
		msg = "the AI provider answered in an encoding that cannot be read"
	case errors.Is(err, review.ErrReplyTooLarge):
		msg = "the AI provider's reply was larger than the size limit"
	}
	var wait *addons.RetryAfterError
	if errors.As(err, &wait) {
		return addons.RetryAfter(wait.After, errors.New(msg))
	}
	return errors.New(msg)
}

// newDoer builds the outbound client for allow.
func (r *Runner) newDoer(allow []netip.Prefix) (outbound.Doer, error) {
	if r.NewDoer != nil {
		return r.NewDoer(allow)
	}
	return outbound.New(outbound.Options{AllowPrivate: allow, MaxResponseBytes: review.MaxProviderBody, Timeout: callTimeout})
}

// newProvider builds the provider for the settings and the key.
func (r *Runner) newProvider(s core.ReviewSettings, key string, doer outbound.Doer) (review.Provider, error) {
	if r.NewProvider != nil {
		return r.NewProvider(s, key, doer)
	}
	// One session id for the whole run: this is called once per run.
	opts, err := completerOptions(s)
	if err != nil {
		return nil, err
	}
	c, err := review.NewCompleter(s.Provider, s.BaseURL, key, doer, opts...)
	if err != nil {
		return nil, err
	}
	return review.NewProvider(c, s.Model, replyTokenCap)
}

// completerOptions turns the settings into the client options: with the OpenCode session setting on and the
// openai-compatible provider type, a fresh random session id (review.NewSessionID), made once by the caller for
// a run or a test. Otherwise none. The id is not a setting and is never stored or logged.
func completerOptions(s core.ReviewSettings) ([]review.Option, error) {
	if !s.OpenCodeSession || s.Provider != addons.ProviderOpenAICompatible {
		return nil, nil
	}
	id, err := review.NewSessionID()
	if err != nil {
		return nil, err
	}
	return []review.Option{review.WithSession(id)}, nil
}

// report sends d to the run row.
func report(ctx context.Context, d Detail) {
	b, err := json.Marshal(d)
	if err != nil {
		return
	}
	var m map[string]any
	if json.Unmarshal(b, &m) != nil {
		return
	}
	addons.Report(ctx, m)
}

// logEnd writes the one line a run leaves in the log: counts and a stop word, nothing else.
func (r *Runner) logEnd(d Detail) {
	if r.Log == nil {
		return
	}
	r.Log.Info("AI review run ended", "stopped", d.Stopped, "projects", d.Projects, "calls", d.Calls, "learnings", d.Learnings,
		"suggestions", d.Suggestions, "directive_suggestions", d.DirectiveSuggestions, "refused_replies", d.RefusedReplies, "input_tokens", d.InputTokens, "output_tokens", d.OutputTokens)
}
