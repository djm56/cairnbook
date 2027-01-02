package core

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/djm56/cairnbook/internal/store"
)

// What the AI review reads to suggest on directives in force (PLAN M6.8 item 7, DESIGN §10.5). Like the
// other calls of the run, ReviewDirectiveInputs is not a Service call, has no route and checks no caller.

const (
	// ReviewDirectiveWindowDays is how close to its review_by a directive is put to the review: one whose day has
	// passed, or falls within this many days from now, is due. A directive with no review_by is never due.
	ReviewDirectiveWindowDays = 14
	// reviewDirectiveInputVersion is written in front of the canonical input before it is hashed, as
	// reviewInputVersion is for a learning: a change to the shape of the input changes every stored hash on purpose.
	reviewDirectiveInputVersion = "cairnbook-review-directive-input-v1"
)

// ReviewDirectiveDoc is one active directive as the model is given it in a directive review: the fields of
// ReviewDirective and its review_by day (YYYY-MM-DD, UTC), which is what makes a directive due.
type ReviewDirectiveDoc struct {
	Code          string         `json:"code"`
	Scope         DirectiveScope `json:"scope"`
	Agent         string         `json:"agent,omitempty"`
	Title         string         `json:"title"`
	AppliesWhen   string         `json:"applies_when,omitempty"`
	Rule          string         `json:"rule"`
	Rationale     string         `json:"rationale,omitempty"`
	ReviewerCheck string         `json:"reviewer_check,omitempty"`
	Example       string         `json:"example,omitempty"`
	ReviewBy      string         `json:"review_by,omitempty"`
}

// ReviewDirectiveDue is one directive to put to the review: its code, the date it is due by (for ordering, not
// sent on its own) and the hash of what the model is given for it.
type ReviewDirectiveDue struct {
	Code     string
	ReviewBy time.Time
	Hash     string
}

// ReviewDirectiveInputs is what ReviewDirectiveInputs found for one call of the directive review.
type ReviewDirectiveInputs struct {
	// InForce holds every active directive of the reach of the call whose text matches no secret pattern, expired
	// ones included, by code. It is what the run can choose from, not what the model is given: the run sends the
	// directives under review and then the others, at most 12 in all, so the model is given a subset of InForce,
	// and the codes of that subset are the only ones a reply may cite or merge into.
	InForce []ReviewDirectiveDoc
	// Due holds the directives to review, the most overdue first, then by code: due, not held back, not
	// unchanged and not backed off. Each is also in InForce.
	Due []ReviewDirectiveDue
	// Unchanged counts due directives left out because the review already made a suggestion from this same input.
	Unchanged int
	// HeldBack counts due directives left out because their own text matches a secret pattern.
	HeldBack int
	// BackedOff counts due directives left out because an earlier failure is still being waited out
	// (ReviewDirectiveRecordFailures, migration 0020).
	BackedOff int
}

// Codes returns the codes of InForce. They are not the evidence of a call: the run sends at most 12 directives in
// force, and a reply may cite only those it sent (the run builds each target's Evidence from them).
func (in ReviewDirectiveInputs) Codes() []string {
	out := make([]string, len(in.InForce))
	for i, d := range in.InForce {
		out[i] = d.Code
	}
	return out
}

// ReviewDirectiveInputs builds the AI review's input for the directives of one reach. It reads, and writes
// nothing, makes no provider call and writes no suggestion.
//
// project names the call as it does for ReviewDirectiveRecommend: a project, for that project's own directives,
// or "" for the global and agent directives, which belong to no project and are reviewed once for the run. The
// agent directives go with the global ones because they apply in every project, so no project's call is the right
// home for them.
//
// The directives the model is given (InForce) are the active directives of the reach plus the global and agent
// ones, because a project's directive may merge into a global one that says the same. Every one is checked with
// secrets.Contains and one that matches is left out, so the model never reads it. A directive is due when it is in
// the reach of the call, has a review_by, and that day is before now plus ReviewDirectiveWindowDays (an expired one
// is due). A due directive that was left out for a secret is counted in HeldBack and not reviewed.
//
// Each due directive is hashed over everything the model is given for it: the directive's code and the whole
// InForce list. So a change to any directive of the call gives every due directive a new hash and puts them to the
// review again: the review reads the directives against each other (a merge, a contradiction), so a changed
// neighbour is new input. A directive whose newest suggestion is the AI review's and carries the same hash is
// Unchanged and left out. A due directive whose earlier reply failed (ReviewDirectiveRecordFailures) and whose
// back-off has not passed is left out as well and counted in BackedOff, so it takes no place in the call.
//
// It checks no caller: it is for the server's own review run.
//
// Read function: it opens its own read transaction.
func (l *Local) ReviewDirectiveInputs(ctx context.Context, project string) (*ReviewDirectiveInputs, error) {
	if project != "" && !ValidProjectName(project) {
		return nil, Invalid("project %q is not a project name: give a project, or no project for the global and agent directives", project)
	}
	out := &ReviewDirectiveInputs{InForce: []ReviewDirectiveDoc{}}
	now := l.now()
	horizon := now.AddDate(0, 0, ReviewDirectiveWindowDays)
	err := l.st.WithReadTx(ctx, func(q store.Querier) error {
		rows, err := store.ListActiveDirectives(ctx, q, project, "", true)
		if err != nil {
			return err
		}
		slices.SortFunc(rows, func(a, b store.DirectiveRow) int { return strings.Compare(a.Code, b.Code) })
		var due []store.DirectiveRow
		for _, r := range rows {
			isDue := reviewReaches(r, project) && r.ReviewBy != nil && !r.ReviewBy.After(horizon)
			var s screen
			if !s.clean(r.Agent, r.Title, r.AppliesWhen, r.Rule, r.Rationale, r.ReviewerCheck, r.Example) {
				if isDue {
					out.HeldBack++
				}
				continue
			}
			doc := ReviewDirectiveDoc{
				Code: r.Code, Scope: DirectiveScope(r.Scope), Agent: r.Agent, Title: r.Title, AppliesWhen: r.AppliesWhen,
				Rule: r.Rule, Rationale: r.Rationale, ReviewerCheck: r.ReviewerCheck, Example: r.Example,
			}
			if r.ReviewBy != nil {
				doc.ReviewBy = r.ReviewBy.UTC().Format(reviewByLayout)
			}
			out.InForce = append(out.InForce, doc)
			if isDue {
				due = append(due, r)
			}
		}
		if len(due) == 0 {
			return nil
		}
		inForce, err := json.Marshal(out.InForce)
		if err != nil {
			return fmt.Errorf("core: hash directive review input: %w", err)
		}
		ids := make([]int64, len(due))
		for i, r := range due {
			ids[i] = r.ID
		}
		latest, err := store.LatestDirectiveRecommendations(ctx, q, ids)
		if err != nil {
			return err
		}
		failures, err := store.DirectiveReviewFailures(ctx, q, ids)
		if err != nil {
			return err
		}
		for _, r := range due {
			h := reviewDirectiveHash(r.Code, inForce)
			if rec, ok := latest[r.ID]; ok && rec.Agent == ReviewAgent && rec.InputHash == h {
				out.Unchanged++
				continue
			}
			// A directive whose last reply failed waits out its back-off, whatever its input: it takes no place in
			// the call, so the directives behind it are reached.
			if f, ok := failures[r.ID]; ok && f.RetryAfter.After(now) {
				out.BackedOff++
				continue
			}
			out.Due = append(out.Due, ReviewDirectiveDue{Code: r.Code, ReviewBy: *r.ReviewBy, Hash: h})
		}
		slices.SortFunc(out.Due, func(a, b ReviewDirectiveDue) int {
			if c := a.ReviewBy.Compare(b.ReviewBy); c != 0 {
				return c
			}
			return strings.Compare(a.Code, b.Code)
		})
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// reviewDirectiveHash returns the SHA-256 of what the model is given for the directive code, as 64 lower-case hex
// characters: the version, the code and the JSON of the whole InForce list (which holds the directive's own text).
func reviewDirectiveHash(code string, inForceJSON []byte) string {
	h := sha256.New()
	h.Write([]byte(reviewDirectiveInputVersion + "\n" + code + "\n"))
	h.Write(inForceJSON)
	return hex.EncodeToString(h.Sum(nil))
}
