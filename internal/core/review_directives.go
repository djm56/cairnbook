package core

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"time"
	"unicode/utf8"

	"github.com/djm56/cairnbook/internal/store"
)

// The calls of the AI review's run that belong to the directive review and to learning from the operator's
// decisions (PLAN M6.8 items 7 and 9, DESIGN §10.4 and §10.5). Like the calls in review_run.go, none is a
// Service call, none has a route, and none checks a caller: they are for the server's own run. ReviewDirectiveRecommend
// writes a suggestion and changes no directive; ReviewDecisionHistory reads. Neither retires, rewrites or
// ratifies a directive: the operator does that by hand (CONTRACT item 95).

// DirectiveSuggestion is the AI review's suggested decision on an active directive (DESIGN §10.5): the
// operator reads it and decides. It is not a Verdict of a review event.
type DirectiveSuggestion string

const (
	// SuggestReaffirm says to keep the directive: it still holds, and its review date can be renewed.
	SuggestReaffirm DirectiveSuggestion = "reaffirm"
	// SuggestRetire says the directive is no longer wanted: it is wrong, out of date or never checked.
	SuggestRetire DirectiveSuggestion = "retire"
	// SuggestMerge says the directive and another say the same, so one can go: the other takes over.
	// The suggestion names that other directive (ReviewDirectiveEntry.MergeInto).
	SuggestMerge DirectiveSuggestion = "merge"
	// SuggestReword says to keep the directive and change its words, and the reason says how.
	SuggestReword DirectiveSuggestion = "reword"
)

// DirectiveSuggestions returns every DirectiveSuggestion a directive recommendation may carry, in the order of
// DESIGN §10.5. The slice is new on each call; changing it changes nothing in core.
func DirectiveSuggestions() []DirectiveSuggestion {
	return []DirectiveSuggestion{SuggestReaffirm, SuggestRetire, SuggestMerge, SuggestReword}
}

// validDirectiveSuggestion reports whether v is one of DirectiveSuggestions.
func validDirectiveSuggestion(v DirectiveSuggestion) bool {
	for _, s := range DirectiveSuggestions() {
		if s == v {
			return true
		}
	}
	return false
}

// ReviewDirectiveEntry is one suggestion on a directive, ready for ReviewDirectiveRecommend. Code is the
// directive's code, such as D-0007. MergeInto is the code of the directive that takes over, and is set for the
// verdict merge and only then. Reason and Cites are held to the rules of a learning's suggestion: a reason
// that is not blank and at most maxReasonRunes characters, and cites of the forms checkCites allows.
type ReviewDirectiveEntry struct {
	Code      string
	Verdict   DirectiveSuggestion
	MergeInto string
	Reason    string
	Cites     Cites
}

// reviewReaches reports whether the AI review may read and suggest on directive d in a call for project. A
// call with project "" is the run-wide one and reaches the global and the agent directives, which belong to
// no project. A call for a project reaches that project's own directives only.
func reviewReaches(d store.DirectiveRow, project string) bool {
	if project == "" {
		return DirectiveScope(d.Scope) == ScopeGlobal || DirectiveScope(d.Scope) == ScopeAgent
	}
	return DirectiveScope(d.Scope) == ScopeProject && d.Project == project
}

// ReviewDirectiveRecommend writes the AI review's suggestion for one active directive: a row of
// directive_recommendations under the reserved agent name ReviewAgent. It never changes the directive: only
// the operator's calls do. The newest suggestion of a directive is its current one and older ones are kept.
//
// project names the call: a project, for that project's own directives, or "" for the global and agent
// directives, which the run reviews once and not once for each project. A directive outside that reach is
// not_found, as a learning of another project is for ReviewRecommend. The directive must be active (refused
// otherwise). For the verdict merge, entry.MergeInto must name another active directive: one in the same reach,
// or a global or agent one (a project's directive may merge into a global directive that says the same). For
// every other verdict it must be empty. inputHash, when not empty, is stored on the row as the digest of the
// input the suggestion was made from, so a later run can skip an unchanged directive (64 lower-case hex
// characters, invalid otherwise). model is stored as ReviewRecommend stores it. The directive's failure record
// (ReviewDirectiveRecordFailures), if it has one, is removed in the same transaction.
//
// It checks no caller; the run is the only caller. entry must come from the review's output check: this does
// not re-check that its cites were in the evidence, only their form. What the output check cannot know it does
// re-check, inside the transaction: that the directive is in the call's reach and active, and that merge_into
// exists, is in the reach (or is a global or agent directive) and is active.
//
// Write function: it opens its own transaction.
func (l *Local) ReviewDirectiveRecommend(ctx context.Context, project string, entry ReviewDirectiveEntry, inputHash, model string) error {
	if project != "" && !ValidProjectName(project) {
		return Invalid("project %q is not a project name: give a project, or no project for the global and agent directives", project)
	}
	if inputHash != "" && !reviewHashPattern.MatchString(inputHash) {
		return Invalid("an input hash is 64 lower-case hex characters")
	}
	if err := checkReviewModel(model); err != nil {
		return err
	}
	switch {
	case !ValidDirectiveCode(entry.Code):
		return Invalid("%q is not a directive code, such as D-0001", entry.Code)
	case !validDirectiveSuggestion(entry.Verdict):
		return Invalid("unknown verdict %q: use reaffirm, retire, merge or reword", entry.Verdict)
	case entry.Verdict == SuggestMerge && entry.MergeInto == "":
		return Invalid("a merge verdict needs merge_into: the directive that takes over")
	case entry.Verdict != SuggestMerge && entry.MergeInto != "":
		return Invalid("merge_into is set only with the verdict merge")
	case entry.MergeInto != "" && !ValidDirectiveCode(entry.MergeInto):
		return Invalid("merge_into %q is not a directive code, such as D-0001", entry.MergeInto)
	case entry.MergeInto == entry.Code:
		return Invalid("a directive cannot be merged into itself")
	case blank(entry.Reason):
		return Invalid("a suggestion needs a reason: say why, and cite what it rests on")
	case utf8.RuneCountInString(entry.Reason) > maxReasonRunes:
		return Invalid("the reason is %d characters: keep it to %d", utf8.RuneCountInString(entry.Reason), maxReasonRunes)
	}
	if err := checkCites(entry.Cites); err != nil {
		return err
	}
	cites, err := json.Marshal(entry.Cites)
	if err != nil {
		return err
	}
	return l.st.WithTx(ctx, func(q store.Querier) error {
		d, err := store.GetDirectiveByCode(ctx, q, entry.Code)
		if errors.Is(err, store.ErrNotFound) {
			return NotFound("directive %s not found", entry.Code)
		}
		if err != nil {
			return err
		}
		if !reviewReaches(d, project) {
			return NotFound("directive %s is not one the review of %q reaches", entry.Code, project)
		}
		if DirectiveStatus(d.Status) != DirectiveActive {
			return Refused("directive %s is %s: only an active directive takes a suggestion", d.Code, d.Status)
		}
		row := store.DirectiveRecommendationRow{
			DirectiveID: d.ID, Agent: ReviewAgent, Verdict: string(entry.Verdict), Reason: entry.Reason,
			Cites: string(cites), Model: model, InputHash: inputHash, CreatedAt: l.now(),
		}
		if entry.MergeInto != "" {
			target, err := store.GetDirectiveByCode(ctx, q, entry.MergeInto)
			if errors.Is(err, store.ErrNotFound) {
				return NotFound("merge_into names directive %s, which does not exist", entry.MergeInto)
			}
			if err != nil {
				return err
			}
			if !reviewReaches(target, project) && !reviewReaches(target, "") {
				return NotFound("merge_into names directive %s, which is not one the review of %q reaches", entry.MergeInto, project)
			}
			if DirectiveStatus(target.Status) != DirectiveActive {
				return Refused("merge_into names directive %s, which is %s: only an active directive takes over", target.Code, target.Status)
			}
			row.MergeInto = &target.ID
		}
		if _, err = store.InsertDirectiveRecommendation(ctx, q, row); err != nil {
			return err
		}
		// A suggestion ends the directive's back-off, as it does for a learning.
		return store.ClearDirectiveReviewFailures(ctx, q, []int64{d.ID})
	})
}

// ReviewDirectiveRecordFailures records that a run failed to answer each directive in codes (a reply that was
// refused, was cut off, left the directive out, or a suggestion that could not be written): its failure count goes
// up by one and it is held back from the next runs for reviewBackoff, the wait a failing learning gets. A
// transport failure is not recorded, since it says nothing of the directive. A code that names no active
// directive is skipped: the directive may have been retired since the call was made. An empty list writes
// nothing. It is the counterpart of ReviewRecordFailures.
//
// It checks no caller: it is for the server's own review run. Write function: it opens its own transaction.
func (l *Local) ReviewDirectiveRecordFailures(ctx context.Context, codes []string) error {
	if len(codes) == 0 {
		return nil
	}
	s, err := l.ReviewSettings(ctx)
	if err != nil {
		return err
	}
	every := s.BackoffBase()
	return l.st.WithTx(ctx, func(q store.Querier) error {
		now := l.now()
		var ids []int64
		for _, code := range codes {
			d, err := store.GetDirectiveByCode(ctx, q, code)
			if errors.Is(err, store.ErrNotFound) {
				continue
			}
			if err != nil {
				return err
			}
			// A code named twice counts once.
			if DirectiveStatus(d.Status) == DirectiveActive && !slices.Contains(ids, d.ID) {
				ids = append(ids, d.ID)
			}
		}
		old, err := store.DirectiveReviewFailures(ctx, q, ids)
		if err != nil {
			return err
		}
		for _, id := range ids {
			n := old[id].Failures + 1
			if err := store.SetDirectiveReviewFailure(ctx, q, store.DirectiveFailureRow{
				DirectiveID: id, Failures: n, LastFailedAt: now, RetryAfter: now.Add(reviewBackoff(n, every)),
			}); err != nil {
				return err
			}
		}
		return nil
	})
}

// directiveRecommendationOf converts a stored suggestion to the form directive_browse carries. The merge target
// is looked up by its row id so the suggestion can name its code; a target that cannot be found is left unnamed
// rather than failing the read. Cites that do not decode are left empty for the same reason: the row was written
// by ReviewDirectiveRecommend, which writes them from a Cites value.
//
// Read function: call it inside a transaction.
func directiveRecommendationOf(ctx context.Context, q store.Querier, r store.DirectiveRecommendationRow) (*DirectiveRecommendation, error) {
	out := &DirectiveRecommendation{
		Verdict: DirectiveSuggestion(r.Verdict), Reason: r.Reason, Agent: r.Agent, Model: r.Model, At: r.CreatedAt,
	}
	_ = json.Unmarshal([]byte(r.Cites), &out.Cites)
	if r.MergeInto != nil {
		target, err := store.GetDirectiveByID(ctx, q, *r.MergeInto)
		switch {
		case err == nil:
			out.MergeInto = target.Code
		case !errors.Is(err, store.ErrNotFound):
			return nil, err
		}
	}
	return out, nil
}

// The window and the size of what ReviewDecisionHistory returns (PLAN M6.8 item 9): the decisions of the last
// ReviewDecisionDays days, at most ReviewDecisionLimit of them for a project.
const (
	ReviewDecisionDays  = 90
	ReviewDecisionLimit = 20
)

// ReviewDecision is one decision of the operator that overrode a suggestion of the AI review, as the review
// reads it (item 9). Decision is the status the operator chose and Verdict what the review had suggested.
// Rejected is true for a rejection, and Overridden when the decision is not the one the verdict names (every
// entry of the history is one, since an agreement is left out). Note is the operator's note, empty when there was
// none or when it was redacted (the decision is kept and the note is not). It is the operator's own text: a caller
// that sends it on screens it first.
type ReviewDecision struct {
	DecisionID       int64
	LearningID       int64
	RecommendationID int64
	Decision         LearningStatus
	Verdict          Suggestion
	Rejected         bool
	Overridden       bool
	Note             string
	At               time.Time
}

// ReviewDecisionHistory returns the operator's decisions of the last ReviewDecisionDays days on learnings of
// project that answered a suggestion of the AI review (ReviewAgent) and overrode it, newest first, at most
// ReviewDecisionLimit of them. Only a learning's final decision counts: its newest decision that is not a
// deferral, whether or not that decision carries a suggestion id (a re-decision made through LearningDecide
// carries none, and it is still the final one), judged against the suggestion named by the learning's newest
// decision that carries a suggestion id (a first decision, or one made after a deferral). A deferral is not a
// decision for the history, so a learning that was only deferred is not in it, and a learning is at most one
// entry. So a rejection that was re-decided into the verdict's own status is out, and an agreement that was
// re-decided into an override is in. A final decision that agreed with the suggestion (a rejection of a
// suggestion to reject included, since it corrects nothing), one that answered no suggestion, one that answered
// another agent's (including a learning whose newest suggestion id names another agent's suggestion), and one on
// a learning of another project are not in it. The window and the limit are on the final decision's time. A note
// that is redacted or matches a secret pattern (secrets.Contains, as for every text the run sends) comes back
// empty and the decision stays. The history is read once for the whole run of a project, as a document of its
// own, and is not part of any one learning's input: a new decision does not change a learning's input hash, so
// it does not send an unchanged learning to the model again.
//
// It takes the project as an argument and checks no caller: it is for the server's own review run.
//
// Read function: it opens its own read transaction.
func (l *Local) ReviewDecisionHistory(ctx context.Context, project string) ([]ReviewDecision, error) {
	if blank(project) || !ValidProjectName(project) {
		return nil, Invalid("a project is required")
	}
	since := l.now().AddDate(0, 0, -ReviewDecisionDays)
	var rows []store.AnsweredDecisionRow
	err := l.st.WithReadTx(ctx, func(q store.Querier) error {
		var err error
		rows, err = store.ListAnsweredDecisions(ctx, q, project, ReviewAgent, since, ReviewDecisionLimit)
		return err
	})
	if err != nil {
		return nil, err
	}
	out := make([]ReviewDecision, 0, len(rows))
	var scr screen // the run's own screen (review_evidence.go): the count is not used here
	for _, r := range rows {
		out = append(out, ReviewDecision{
			DecisionID: r.DecisionID, LearningID: r.LearningID, RecommendationID: r.RecommendationID,
			Decision: LearningStatus(r.Status), Verdict: Suggestion(r.Verdict),
			// A note that matches a secret pattern is dropped and the decision kept, as for a redacted note.
			Rejected: r.Rejected, Overridden: r.Overridden, Note: scr.field(r.Note), At: r.DecidedAt,
		})
	}
	return out, nil
}
