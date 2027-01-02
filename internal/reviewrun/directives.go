package reviewrun

import (
	"context"
	"encoding/json"
	"slices"
	"strings"

	"github.com/djm56/cairnbook/internal/core"
	"github.com/djm56/cairnbook/internal/review"
)

// The directive review of a run (PLAN M6.8 item 7, DESIGN §10.5): a call that puts the due directives in force to
// the model and writes what core accepts as suggestions. It suggests only. The one write it makes is
// Core.ReviewDirectiveRecommend, which adds a row of directive_recommendations and changes no directive.

// directiveContextCap is the most directives in force a directive call puts in front of the model, as the learning
// path gives an agent at most 12 (core.DirectiveCap). The directives sent for review are always in, so the cap
// applies to the others: they are added, the soonest review_by first, until the call holds this many. Without
// a cap, an install with many directives would make every directive call as large as all of them together.
const directiveContextCap = 12

// directivePromptDoc is the user text of a directive call: the active directives of the call's reach that the
// model may read and cite (the same for every directive of the call; see directiveContext for which), how many
// were left out of the list, and the codes to judge. It holds no learning and no decision history: the history
// is about the learnings of a project and is not sent here.
type directivePromptDoc struct {
	// DirectivesLeftOutByCap is how many directives in force directiveContextCap leaves out of the list; the
	// rubric tells the reviewer what to do with it.
	DirectivesLeftOutByCap int                       `json:"directives_left_out_by_cap"`
	DirectivesInForce      []core.ReviewDirectiveDoc `json:"directives_in_force"`
	ToReview               []string                  `json:"to_review"`
}

// directiveContext returns the directives in force that go into a call that sends the first n due directives of
// in, by code: those n, then the others of in.InForce in the order of their review_by day (a directive with none
// last, then by code), until the list holds directiveContextCap. The directives that go first are the ones closest
// to review, which are the ones most likely to say the same as a directive under review. An n above the number due
// is cut to it. The codes of the result are the evidence a reply may cite and merge into.
func directiveContext(in *core.ReviewDirectiveInputs, n int) []core.ReviewDirectiveDoc {
	n = min(max(n, 0), len(in.Due))
	sent := make(map[string]bool, n)
	for _, d := range in.Due[:n] {
		sent[d.Code] = true
	}
	out := make([]core.ReviewDirectiveDoc, 0, min(len(in.InForce), max(directiveContextCap, n)))
	var others []core.ReviewDirectiveDoc
	for _, d := range in.InForce {
		if sent[d.Code] {
			out = append(out, d)
		} else {
			others = append(others, d)
		}
	}
	slices.SortStableFunc(others, func(a, b core.ReviewDirectiveDoc) int {
		if (a.ReviewBy == "") != (b.ReviewBy == "") {
			if a.ReviewBy == "" {
				return 1
			}
			return -1
		}
		if c := strings.Compare(a.ReviewBy, b.ReviewBy); c != 0 {
			return c
		}
		return strings.Compare(a.Code, b.Code)
	})
	out = append(out, others[:min(max(directiveContextCap-len(out), 0), len(others))]...)
	slices.SortStableFunc(out, func(a, b core.ReviewDirectiveDoc) int { return strings.Compare(a.Code, b.Code) })
	return out
}

// buildDirectiveInput encodes the first n due directives of in as the user text, with the directives in force
// that directiveContext picks. An n above the number due is cut to it, and an empty in encodes as empty lists, so it
// cannot panic.
func buildDirectiveInput(in *core.ReviewDirectiveInputs, n int) (string, error) {
	n = min(max(n, 0), len(in.Due))
	ctxDocs := directiveContext(in, n)
	doc := directivePromptDoc{
		DirectivesLeftOutByCap: len(in.InForce) - len(ctxDocs), DirectivesInForce: ctxDocs, ToReview: make([]string, 0, n),
	}
	for _, d := range in.Due[:n] {
		doc.ToReview = append(doc.ToReview, d.Code)
	}
	b, err := json.Marshal(doc)
	return string(b), err
}

// fitDirectives finds the largest n, up to limit, whose directive call stays inside what is left of the run's
// limits (admit, the same check a learning call passes). The directives dropped from the end are the least
// overdue, and are left for the next run. It returns the stop word of the limit that refused even one directive
// when none fits: the caller skips that call and does not stop the run, so the learning calls still run. The
// reply room is replyNeed(n): an entry of a directive review is the size of a learning's. There is no history
// to drop: a directive call sends none, and the directives in force are capped by directiveContext.
func (r *Runner) fitDirectives(st *state, s core.ReviewSettings, price core.ReviewPrice, priced bool, in *core.ReviewDirectiveInputs, limit int) (plan, string) {
	limit = min(limit, len(in.Due))
	sys, _ := review.Prompt(review.NewDirectiveRequest(""))
	sysTokens := estimateTokens(sys) + framingTokens
	refusedBy := ""
	for n := limit; n >= 1; n-- {
		text, err := buildDirectiveInput(in, n)
		if err != nil {
			return plan{}, stopTokens
		}
		est := sysTokens + estimateTokens(text)
		maxReply, worst, stop := st.admit(s, price, priced, est, replyNeed(n))
		if stop != "" {
			refusedBy = stop
			continue
		}
		return plan{n: n, input: text, maxReply: maxReply, estimate: est, worstNano: worst}, ""
	}
	return plan{}, refusedBy
}

// reviewDirectives runs the directive review for one reach: project, or "" for the global and agent directives.
// It reads the reach's due directives, leaves out those the per-run limit has no room for, and makes one call for
// the rest that fit. With nothing due it makes no call. A failed read is counted (ReadErrors) and skips this call
// only. It does not count the project in Detail.Projects, which counts the projects whose learnings were read.
//
// The directive review runs after the learning review of every ticked project (Runner.run), on what the run's
// token and cost limits have left, so it can never take budget from a learning call. A call that does not fit what
// is left is skipped, not the run: it is counted in DirectiveCallsSkipped and sets no stop word. The directive
// review is the extra, and must not take the learning review's place.
//
// The whole-response rule holds as on the learning path: a reply core refuses writes nothing and is counted
// (RefusedReplies, Faults). The directives such a reply covered, a directive a valid reply left out and a
// suggestion core refused to write are recorded as failures (ReviewDirectiveRecordFailures), which hold them
// back for the same wait a failing learning gets: without it the same most overdue directives would be sent
// again in every run and take the run's five suggestions every time.
//
// It returns an error only for a failing provider, a spend that could not be recorded, or a context that ended.
func (r *Runner) reviewDirectives(ctx context.Context, st *state, s core.ReviewSettings, prov review.Provider, price core.ReviewPrice, priced bool, project string) error {
	in, err := r.Core.ReviewDirectiveInputs(ctx, project)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		st.d.ReadErrors++
		return nil
	}
	st.d.DirectivesUnchanged += in.Unchanged
	st.d.DirectivesHeldBack += in.HeldBack
	st.d.DirectivesBackedOff += in.BackedOff
	n := min(len(in.Due), max(st.dirsLeft, 0))
	st.d.DirectivesCapped += len(in.Due) - n
	if n == 0 {
		return nil
	}
	p, stop := r.fitDirectives(st, s, price, priced, in, n)
	if stop != "" {
		// No directive fits: the call is skipped, and every directive it would have sent is left for the next run.
		st.d.DirectiveCallsSkipped++
		st.d.DirectivesLeftOutByFit += n
		return nil
	}
	if p.n == 0 {
		return nil
	}
	// The directives fitting dropped from the end of the call (the least overdue) are left for the next run.
	st.d.DirectivesLeftOutByFit += n - p.n
	ctxDocs := directiveContext(in, p.n)
	st.d.DirectiveContextLeftOut += len(in.InForce) - len(ctxDocs)
	// The add-on is asked again right before the call, as for a learning call (CONTRACT item 94).
	if !r.active(ctx, st) {
		if st.d.Stopped == "" {
			return errActiveRead
		}
		return nil
	}
	resv, err := r.reserve(ctx, p.reserved(priced))
	if err != nil {
		return err
	}
	st.d.Calls++
	st.d.DirectiveCalls++
	st.d.DirectivesSent += p.n
	resp, refused, err := r.call(ctx, st, prov, price, priced, p, resv, review.Request{
		Directives: true, Rubric: review.DirectiveRubric, Schema: review.DirectiveOutputSchema, Input: p.input, MaxReplyTokens: int(p.maxReply),
	})
	if err != nil {
		return err
	}
	sent := in.Due[:p.n]
	codes := make([]string, len(sent))
	for i, d := range sent {
		codes[i] = d.Code
	}
	if refused {
		// The provider answered, and the answer is no use: held against the directives it covered.
		st.d.RefusedReplies++
		return r.failDirectives(ctx, codes)
	}

	// The evidence is the directives the model was given, the capped list, and no other.
	evidence := make([]string, len(ctxDocs))
	for i, d := range ctxDocs {
		evidence[i] = d.Code
	}
	targets := make([]core.ReviewDirectiveTarget, len(sent))
	hashes := make(map[string]string, len(sent))
	for i, d := range sent {
		targets[i] = core.ReviewDirectiveTarget{Code: d.Code, Evidence: evidence}
		hashes[d.Code] = d.Hash
	}
	res := core.ValidateReviewDirectiveOutput(targets, []byte(unfence(resp.Text)))
	if !res.OK() {
		// Only how many faults, never what they say: a fault can quote what the model wrote.
		st.d.RefusedReplies++
		st.d.Faults += len(res.Faults)
		return r.failDirectives(ctx, codes)
	}
	var failed []string
	for _, e := range res.Entries {
		// p.n was at most st.dirsLeft when the call was made and an entry is for one directive sent, so the
		// limit cannot be passed here; the check is the guard if that ever changes.
		if st.dirsLeft <= 0 {
			st.d.DirectivesCapped++
			continue
		}
		if err := r.Core.ReviewDirectiveRecommend(ctx, project, e, hashes[e.Code], s.Model); err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			st.d.DirectiveWriteErrors++
			failed = append(failed, e.Code)
			continue
		}
		st.d.DirectiveSuggestions++
		st.dirsLeft--
	}
	st.d.DirectivesMissing += len(res.Missing)
	return r.failDirectives(ctx, append(failed, res.Missing...))
}

// failDirectives records a failure for each directive of codes, the ones a refused reply covered, a valid reply
// left out or core refused to write a suggestion for. With none it writes nothing. A write that fails is a
// database fault and fails the run with a fixed text, as recordFailures does for a learning.
func (r *Runner) failDirectives(ctx context.Context, codes []string) error {
	if len(codes) == 0 {
		return nil
	}
	if err := r.Core.ReviewDirectiveRecordFailures(ctx, codes); err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return errRecordFailure
	}
	return nil
}
