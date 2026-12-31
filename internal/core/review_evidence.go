package core

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/djm56/cairnbook/internal/secrets"
	"github.com/djm56/cairnbook/internal/store"
)

// The bounds of the evidence gathered for one learning (M6.8 item 6, cut (b)).
const (
	// maxSimilarLearnings is the most similar accepted or applied learnings put in one input.
	maxSimilarLearnings = 5
	// similarSearchLimit is how many search hits are read to find those. The search itself keeps only
	// accepted and applied learnings (store.SearchFilter.LearningStatuses), so no hit is lost to a proposed
	// or rejected learning; the extra hits are for the learning itself and for those held back for a secret.
	similarSearchLimit = 25
	// maxReviewBatch is the most inputs one ReviewInputs call returns, which bounds what a review run is
	// given, not the work of the call. A learning that is Unchanged is built and hashed in full (a search,
	// and up to 25 GetLearning calls) before it is skipped, and it takes no slot, so in a project where
	// most proposed learnings already have a stored hash one call walks them all in one read transaction.
	// The learnings are taken newest first, as ReviewInputs lists them, and the rest are left for the
	// next call.
	maxReviewBatch = 20
	// maxSimilarWords is the most words of a learning's title the similarity search is given.
	maxSimilarWords = 12
	// reviewInputVersion is written in front of the canonical input before it is hashed. A change to the
	// shape of the input changes it, so that every stored hash then differs on purpose.
	reviewInputVersion = "cairnbook-review-input-v1"
)

// reviewHashPattern is the form of a stored input hash: 64 lower-case hex characters.
var reviewHashPattern = regexp.MustCompile(`^[0-9a-f]{64}$`)

// ReviewLearning is the learning put to the review, as the model is given it: the fields the review
// reads, and nothing that changes without changing the learning (no time, no status history).
type ReviewLearning struct {
	ID        int64        `json:"id"`
	TaskID    string       `json:"task_id,omitempty"`
	Kind      LearningKind `json:"kind"`
	Title     string       `json:"title"`
	Body      string       `json:"body"`
	Target    string       `json:"target,omitempty"`
	Rationale string       `json:"rationale,omitempty"`
	Example   string       `json:"example,omitempty"`
	Category  string       `json:"category,omitempty"`
}

// ReviewDirective is one active directive in force for the project, as the model is given it.
type ReviewDirective struct {
	Code          string         `json:"code"`
	Scope         DirectiveScope `json:"scope"`
	Agent         string         `json:"agent,omitempty"`
	Title         string         `json:"title"`
	AppliesWhen   string         `json:"applies_when,omitempty"`
	Rule          string         `json:"rule"`
	Rationale     string         `json:"rationale,omitempty"`
	ReviewerCheck string         `json:"reviewer_check,omitempty"`
	Example       string         `json:"example,omitempty"`
}

// ReviewSimilar is one accepted or applied learning of the project found by search, as the model is
// given it. DecisionNote is the operator's note on the decision.
type ReviewSimilar struct {
	ID           int64          `json:"id"`
	Kind         LearningKind   `json:"kind"`
	Status       LearningStatus `json:"status"`
	Title        string         `json:"title"`
	Body         string         `json:"body"`
	Target       string         `json:"target,omitempty"`
	Rationale    string         `json:"rationale,omitempty"`
	Example      string         `json:"example,omitempty"`
	DecisionNote string         `json:"decision_note,omitempty"`
}

// ReviewCriterion is one acceptance criterion of the source task with what the close recorded for it.
type ReviewCriterion struct {
	Criterion string          `json:"criterion"`
	Result    CriterionResult `json:"result,omitempty"`
	Evidence  string          `json:"evidence,omitempty"`
}

// ReviewCloseRecord is the close record of the learning's source task: the outcome, the summary, the
// criteria with their results, and the lessons and mistakes. A field, or an item of a list, whose text
// matches a secret pattern is not in it (see ReviewInput.Omitted).
type ReviewCloseRecord struct {
	TaskID          string            `json:"task_id"`
	Outcome         TaskStatus        `json:"outcome"`
	Summary         string            `json:"summary,omitempty"`
	NoLessonsReason string            `json:"no_lessons_reason,omitempty"`
	Criteria        []ReviewCriterion `json:"criteria,omitempty"`
	Lessons         []Lesson          `json:"lessons,omitempty"`
	Mistakes        []Mistake         `json:"mistakes,omitempty"`
}

// ReviewInput is everything the AI review is given for one learning: the learning, and the evidence the
// server gathered for it. The model gets this and nothing else, with no tools, so it cannot browse.
//
// Every piece of free text in it has passed the secret pattern check (secrets.Contains): the learning's
// title, body, target, rationale and example through SplitHeldBack, its category and each piece of
// evidence (every free-text field of a directive, a similar learning, a criterion, a lesson and a
// mistake, the agent names included) one by one. Text that matched is not here; Omitted counts the
// fields and items left out, and never says which or why in more detail. What is not screened is not
// free text: ids, codes, and the kind, status, scope, outcome, result and impact values, each of which
// the server checks against a fixed list when it is written.
//
// Hash is the SHA-256 of the input as the model gets it. Evidence names the ids ValidateReviewOutput
// accepts as cites for this learning: the codes of Directives, the ids of Similar, and the source task's
// id when Close is set. Neither is part of the hashed JSON.
type ReviewInput struct {
	Learning   ReviewLearning     `json:"learning"`
	Directives []ReviewDirective  `json:"directives"`
	Similar    []ReviewSimilar    `json:"similar"`
	Close      *ReviewCloseRecord `json:"close,omitempty"`
	Omitted    int                `json:"omitted"`

	Hash     string         `json:"-"`
	Evidence ReviewEvidence `json:"-"`
}

// ReviewInputs is what ReviewInputs found for one project.
type ReviewInputs struct {
	// Inputs holds one input for each learning to put to the review, newest learning first.
	Inputs []ReviewInput
	// HeldBack lists the learnings left out because their own text matched a secret pattern (HeldBack).
	HeldBack []int64
	// Unchanged lists the learnings left out because the AI review already made a suggestion from this
	// same input: the stored hash equals the hash computed now.
	Unchanged []int64
	// BackedOff lists the learnings left out because an earlier run failed to answer them and their
	// back-off has not passed (migration 0019; ReviewRecordFailures). They take no slot.
	BackedOff []int64
	// DirectiveCapOmitted is how many of the project's directives in force the 12-directive cap leaves out
	// of an agent's listing with no role named (the same count as DirectiveList.Omitted for that listing, and
	// the size of the omitted groups of directive_browse, CONTRACT item 110). The run gives it to the
	// reviewer (PLAN M6.8 item 8). It is about the project as a whole, not about a learning, and it is not in
	// the hash of any input: a directive ratified or retired changes it, and that alone must not send
	// every learning of the project to the provider again.
	DirectiveCapOmitted int
}

// Targets returns the learnings of in with the evidence supplied for each, the form
// ValidateReviewOutput takes. The later cut that calls the provider checks the reply against it.
func (in ReviewInputs) Targets() []ReviewTarget {
	out := make([]ReviewTarget, 0, len(in.Inputs))
	for _, i := range in.Inputs {
		out = append(out, ReviewTarget{LearningID: i.Learning.ID, Evidence: i.Evidence})
	}
	return out
}

// ReviewInputs builds the AI review's input for one project (M6.8 item 6, cut (b); DESIGN §10.4). It
// reads, and writes nothing, makes no provider call and writes no suggestion.
//
// The learnings considered are those of project that are proposed and not deferred. Of those:
//   - a learning whose own text matches a secret pattern is held back (SplitHeldBack) and listed in
//     HeldBack, and nothing about it is gathered;
//   - for each other learning the server gathers its evidence itself, in one read transaction: the active
//     directives in force for the project (every role's, expired ones left out, and not cut at the
//     12 an agent is given), at most five similar accepted or applied learnings of the project found by
//     the existing search on the learning's title (listed by id), and the close record of its source task when that
//     task is done or failed;
//   - every piece of agent-written text gathered is checked with secrets.Contains, and text that
//     matches is left out: a similar learning goes through HeldBack like the learning itself, and a
//     directive, a lesson, a mistake or a criterion is dropped whole, a summary, a note or the
//     learning's category blanked.
//     ReviewInput.Omitted counts what was left out;
//   - the input is hashed (ReviewInput.Hash). A learning is skipped, and listed in Unchanged, when the
//     hash stored for it (RecordReviewInput, written with an AI review suggestion) equals the hash now.
//
// So a learning "has no current suggestion from the AI review" when the review never made one, or
// when its evidence has changed since: a suggestion made from the input as it is now is current, and it
// is left alone until something it was made from changes. A learning the review has not made a
// suggestion for keeps no hash, so a run that is refused or fails puts it to the review again.
//
// At most maxReviewBatch inputs are returned per call, newest learning first; ReviewInputsFor takes the
// batch size as an argument. The cap bounds the inputs returned, not the work: an Unchanged learning is built
// and hashed in full before it is skipped, so a call can build every proposed learning of the project in its
// one read transaction. The learnings after the last one returned are not looked at; the next call reaches
// them once the earlier ones have a stored hash. Unchanged and BackedOff learnings do not count toward the
// cap. A learning whose run failed or was refused keeps no hash, but the run records a failure for it
// (ReviewRecordFailures, migration 0019), and the call leaves it out, in BackedOff, until its back-off has
// passed, so it cannot hold a slot against the older learnings for good. The read transaction is per call.
//
// It takes the project as an argument and checks no caller: it is for the server's own review run, which
// is not a Service call and has no route. The learnings are read in the project given and no other.
func (l *Local) ReviewInputs(ctx context.Context, project string) (*ReviewInputs, error) {
	return l.reviewInputs(ctx, project, maxReviewBatch)
}

// ReviewInputsFor is ReviewInputs with the batch size passed in: at most limit inputs are returned, newest
// learning first. The review run passes what is left of its learnings-per-run setting. limit must be at least 1
// (invalid otherwise) and is not capped here: the setting's own range (1 to 500) is the bound.
func (l *Local) ReviewInputsFor(ctx context.Context, project string, limit int) (*ReviewInputs, error) {
	if limit < 1 {
		return nil, Invalid("a review batch holds at least 1 learning")
	}
	return l.reviewInputs(ctx, project, limit)
}

// reviewInputs is ReviewInputs with the batch size as an argument: at most limit inputs are returned.
func (l *Local) reviewInputs(ctx context.Context, project string, limit int) (*ReviewInputs, error) {
	if blank(project) {
		return nil, Invalid("a project is required")
	}
	out := &ReviewInputs{}
	err := l.st.WithReadTx(ctx, func(q store.Querier) error {
		candidates, err := proposedLearnings(ctx, q, project, l.now())
		if err != nil {
			return err
		}
		kept, held := SplitHeldBack(candidates)
		for _, h := range held {
			out.HeldBack = append(out.HeldBack, h.ID)
		}
		if len(kept) == 0 {
			return nil
		}
		ids := make([]int64, len(kept))
		for i, k := range kept {
			ids[i] = k.ID
		}
		stored, err := store.ReviewInputHashes(ctx, q, ids)
		if err != nil {
			return err
		}
		now := l.now()
		failed, err := store.ReviewFailures(ctx, q, ids)
		if err != nil {
			return err
		}
		dirs, dirsOmitted, capOmitted, err := reviewDirectives(ctx, q, project, now)
		if err != nil {
			return err
		}
		out.DirectiveCapOmitted = capOmitted
		closes := map[string]closeResult{}
		for _, k := range kept {
			if len(out.Inputs) >= limit {
				break
			}
			// A learning an earlier run failed to answer waits out its back-off before it is built or sent
			// again, and takes no slot meanwhile.
			if f, ok := failed[k.ID]; ok && f.RetryAfter.After(now) {
				out.BackedOff = append(out.BackedOff, k.ID)
				continue
			}
			// SplitHeldBack does not read the category, so it is screened here.
			var own screen
			in := ReviewInput{
				Learning: ReviewLearning{
					ID: k.ID, TaskID: k.TaskID, Kind: k.Kind, Title: k.Title, Body: k.Body, Target: k.Target,
					Rationale: k.Rationale, Example: k.Example, Category: own.field(k.Category),
				},
				Directives: dirs,
				Omitted:    dirsOmitted + own.omitted,
			}
			if in.Similar, err = similarLearnings(ctx, q, project, k, &in.Omitted); err != nil {
				return err
			}
			if k.TaskID != "" {
				c, ok := closes[k.TaskID]
				if !ok {
					if c.record, c.omitted, err = reviewCloseRecord(ctx, q, project, k.TaskID); err != nil {
						return err
					}
					closes[k.TaskID] = c
				}
				in.Close = c.record
				in.Omitted += c.omitted
			}
			in.Evidence = evidenceOf(in)
			if in.Hash, err = in.hash(); err != nil {
				return err
			}
			if h, ok := stored[k.ID]; ok && h == in.Hash {
				out.Unchanged = append(out.Unchanged, k.ID)
				continue
			}
			out.Inputs = append(out.Inputs, in)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// RecordReviewInput stores hash as the input the AI review made its newest suggestion on learningID
// from, so that a later ReviewInputs call skips the learning while its input is unchanged. The review run does
// not call it: ReviewRecommend stores the hash in the transaction that writes the suggestion, so the two cannot
// part. It stays for a suggestion written by another route, and is held to the same rules.
//
// It is refused (and writes nothing) when the learning is not in project (not_found), is not proposed,
// or when its newest recommendation is not the AI review's: the hash belongs to a suggestion of
// ReviewAgent, and a newer one from another agent means the review's is no longer the learning's. hash
// must be 64 lower-case hex characters (invalid). Like ReviewInputs it checks no caller.
//
// Write function: it opens its own transaction.
func (l *Local) RecordReviewInput(ctx context.Context, project string, learningID int64, hash string) error {
	if blank(project) {
		return Invalid("a project is required")
	}
	if !reviewHashPattern.MatchString(hash) {
		return Invalid("an input hash is 64 lower-case hex characters")
	}
	return l.st.WithTx(ctx, func(q store.Querier) error {
		row, err := store.GetLearning(ctx, q, project, learningID)
		if errors.Is(err, store.ErrNotFound) {
			return NotFound("learning %d not found in project %s", learningID, project)
		}
		if err != nil {
			return err
		}
		if row.Status != string(LearningProposed) {
			return Refused("learning %d is %s: only a proposed learning keeps a review input", row.ID, row.Status)
		}
		recs, err := store.LatestRecommendations(ctx, q, []int64{row.ID})
		if err != nil {
			return err
		}
		rec, ok := recs[row.ID]
		if !ok || rec.Agent != ReviewAgent {
			return Refused("the newest recommendation of learning %d is not the AI review's: no input hash is kept for it", row.ID)
		}
		return store.SetReviewInput(ctx, q, row.ID, hash, rec.ID, l.now())
	})
}

// closeResult is the close record gathered for a task and the number of items left out of it, kept so
// that learnings of one task read it once.
type closeResult struct {
	record  *ReviewCloseRecord
	omitted int
}

// proposedLearnings returns every proposed learning of project that is not deferred past now, newest
// first, read a page at a time.
//
// Read function: call it inside a transaction.
func proposedLearnings(ctx context.Context, q store.Querier, project string, now time.Time) ([]Learning, error) {
	notDeferred := false
	var out []Learning
	var before *int64
	for {
		rows, more, err := store.ListLearnings(ctx, q, store.LearningFilter{
			Project: project, Statuses: []string{string(LearningProposed)}, Deferred: &notDeferred,
			Now: now, Before: before, Limit: MaxLimit,
		})
		if err != nil {
			return nil, err
		}
		for _, r := range rows {
			out = append(out, learningFromRow(r))
		}
		if !more || len(rows) == 0 {
			return out, nil
		}
		last := rows[len(rows)-1].ID
		before = &last
	}
}

// screen counts the pieces of text left out of an input for matching a secret pattern, and decides
// each one. It keeps no text and no position: only how many.
type screen struct{ omitted int }

// clean reports whether none of the texts matches a secret pattern. When one does it counts one piece
// left out, however many of the texts match, so a dropped item is counted once.
func (s *screen) clean(texts ...string) bool {
	for _, t := range texts {
		if secrets.Contains(t) {
			s.omitted++
			return false
		}
	}
	return true
}

// field returns text when it is clean, and "" with one piece counted as left out when it is not.
func (s *screen) field(text string) string {
	if !s.clean(text) {
		return ""
	}
	return text
}

// reviewDirectives returns the active directives in force for project, every role's, expired ones left
// out, sorted by code, with those whose text matches a secret pattern dropped, and how many were. The
// 12-directive cap of an agent's call does not apply: the review reads them all. The third result is how many
// of them that cap leaves out of the listing with no role named (ReviewInputs.DirectiveCapOmitted); it counts
// before the secret screen, since the cap does not.
//
// Read function: call it inside a transaction.
func reviewDirectives(ctx context.Context, q store.Querier, project string, now time.Time) ([]ReviewDirective, int, int, error) {
	set, err := directivesFor(ctx, q, project, "", true, now)
	if err != nil {
		return nil, 0, 0, err
	}
	all := append(slices.Clone(set.Directives), set.OmittedList...)
	slices.SortFunc(all, func(a, b Directive) int { return strings.Compare(a.Code, b.Code) })
	var s screen
	out := []ReviewDirective{}
	for _, d := range all {
		if !s.clean(d.Agent, d.Title, d.AppliesWhen, d.Rule, d.Rationale, d.ReviewerCheck, d.Example) {
			continue
		}
		out = append(out, ReviewDirective{
			Code: d.Code, Scope: d.Scope, Agent: d.Agent, Title: d.Title, AppliesWhen: d.AppliesWhen,
			Rule: d.Rule, Rationale: d.Rationale, ReviewerCheck: d.ReviewerCheck, Example: d.Example,
		})
	}
	return out, s.omitted, set.Omitted, nil
}

// similarLearnings finds up to maxSimilarLearnings accepted or applied learnings of project that are like
// l, through the existing search (the words of l's title, any of them), listed by id. The search keeps
// only accepted and applied learnings, so the best matches among those are taken. l itself is
// never one. A candidate whose text matches a secret pattern (HeldBack), or whose decision note does, is
// dealt with as the learning is: the learning is left out, the note blanked, and *omitted counts it.
//
// Read function: call it inside a transaction.
func similarLearnings(ctx context.Context, q store.Querier, project string, l Learning, omitted *int) ([]ReviewSimilar, error) {
	out := []ReviewSimilar{}
	words := goalWords(l.Title)
	if len(words) > maxSimilarWords {
		words = words[:maxSimilarWords]
	}
	if len(words) == 0 {
		return out, nil
	}
	rows, _, err := store.Search(ctx, q, store.SearchFilter{
		Query: strings.Join(words, " "), Kinds: []string{string(HitLearning)}, Project: project,
		Any: true, Limit: similarSearchLimit,
		LearningStatuses: []string{string(LearningAccepted), string(LearningApplied)},
	})
	if err != nil {
		return nil, err
	}
	s := screen{}
	for _, row := range rows {
		if len(out) == maxSimilarLearnings {
			break
		}
		id, err := strconv.ParseInt(row.Ref, 10, 64)
		if err != nil {
			return nil, fmt.Errorf("core: search hit for a learning has ref %q: %w", row.Ref, err)
		}
		if id == l.ID {
			continue
		}
		r, err := store.GetLearning(ctx, q, project, id)
		if errors.Is(err, store.ErrNotFound) {
			continue
		}
		if err != nil {
			return nil, err
		}
		// The search already kept only these statuses; this is the guard if a learning was decided between
		// the search and the read.
		if st := LearningStatus(r.Status); st != LearningAccepted && st != LearningApplied {
			continue
		}
		c := learningFromRow(r)
		if HeldBack(c) {
			s.omitted++
			continue
		}
		out = append(out, ReviewSimilar{
			ID: c.ID, Kind: c.Kind, Status: c.Status, Title: c.Title, Body: c.Body, Target: c.Target,
			Rationale: c.Rationale, Example: c.Example, DecisionNote: s.field(c.DecisionNote),
		})
	}
	*omitted += s.omitted
	// The best matches are kept by rank, but they are listed by id. bm25 rank moves when an unrelated
	// learning is written, so the order of the hits can change while the set stays the same; listing
	// by id keeps the hash following the set and not the order.
	slices.SortFunc(out, func(a, b ReviewSimilar) int { return cmp.Compare(a.ID, b.ID) })
	return out, nil
}

// reviewCloseRecord returns the close record of task taskID of project, and how many fields and items
// were left out of it for matching a secret pattern. It returns nil when the task is not found in
// project, or is not done or failed (an abandoned or open task has no close record).
//
// Read function: call it inside a transaction.
func reviewCloseRecord(ctx context.Context, q store.Querier, project, taskID string) (*ReviewCloseRecord, int, error) {
	row, err := store.GetTask(ctx, q, project, taskID)
	if errors.Is(err, store.ErrNotFound) {
		return nil, 0, nil
	}
	if err != nil {
		return nil, 0, err
	}
	if st := TaskStatus(row.Status); st != TaskDone && st != TaskFailed {
		return nil, 0, nil
	}
	crit, err := store.ListCriteria(ctx, q, row.ID)
	if err != nil {
		return nil, 0, err
	}
	lessons, err := store.ListLessons(ctx, q, row.ID)
	if err != nil {
		return nil, 0, err
	}
	mistakes, err := store.ListMistakes(ctx, q, row.ID)
	if err != nil {
		return nil, 0, err
	}
	var s screen
	rec := &ReviewCloseRecord{
		TaskID: row.ID, Outcome: TaskStatus(row.Status),
		Summary: s.field(row.OutcomeSummary), NoLessonsReason: s.field(row.NoLessonsReason),
	}
	for _, c := range criteriaFromRows(crit) {
		if s.clean(c.Criterion, c.Evidence) {
			rec.Criteria = append(rec.Criteria, ReviewCriterion{Criterion: c.Criterion, Result: c.Result, Evidence: c.Evidence})
		}
	}
	for _, x := range lessonsFromRows(lessons) {
		if s.clean(x.Text, x.Why, x.Correction) {
			rec.Lessons = append(rec.Lessons, x)
		}
	}
	for _, m := range mistakesFromRows(mistakes) {
		// Every free-text field of Mistake is listed, Agent included: the whole struct goes in the input.
		if s.clean(m.Agent, m.Mistake, m.Correction, m.Prevention) {
			rec.Mistakes = append(rec.Mistakes, m)
		}
	}
	return rec, s.omitted, nil
}

// evidenceOf lists the ids a reply may cite for in: the codes of its directives, the ids of its similar
// learnings, and its source task when the close record is in it.
func evidenceOf(in ReviewInput) ReviewEvidence {
	ev := ReviewEvidence{}
	for _, d := range in.Directives {
		ev.Directives = append(ev.Directives, d.Code)
	}
	for _, s := range in.Similar {
		ev.Learnings = append(ev.Learnings, s.ID)
	}
	if in.Close != nil {
		ev.Tasks = append(ev.Tasks, in.Close.TaskID)
	}
	return ev
}

// hash returns the SHA-256 of in as the model gets it, as 64 lower-case hex characters. The input is
// marshalled as JSON, whose struct fields have a fixed order and which holds no map, so the same input
// gives the same bytes on every run; reviewInputVersion goes in front. Hash and Evidence are not in
// the JSON. The lists are in a fixed order too (directives by code, similar learnings by id).
func (in ReviewInput) hash() (string, error) {
	b, err := json.Marshal(in)
	if err != nil {
		return "", fmt.Errorf("core: hash review input: %w", err)
	}
	sum := sha256.Sum256(append([]byte(reviewInputVersion+"\n"), b...))
	return hex.EncodeToString(sum[:]), nil
}
