package reviewrun

import (
	"context"
	"encoding/json"

	"github.com/djm56/cairnbook/internal/core"
	"github.com/djm56/cairnbook/internal/review"
)

// The directive review of a run (PLAN M6.8 item 7, DESIGN §10.5): a call that puts the due directives in force to
// the model and writes what core accepts as suggestions. It suggests only. The one write it makes is
// Core.ReviewDirectiveRecommend, which adds a row of directive_recommendations and changes no directive.

// directivePromptDoc is the user text of a directive call: every active directive of the call's reach that the
// model may read and cite (the same for every directive of the call), and the codes to judge. It holds no
// learning and no decision history: the history is about the learnings of a project and is not sent here.
type directivePromptDoc struct {
	DirectivesInForce []core.ReviewDirectiveDoc `json:"directives_in_force"`
	ToReview          []string                  `json:"to_review"`
}

// buildDirectiveInput encodes the first n due directives of in as the user text, with every directive in force.
// An n above the number due is cut to it, and an empty in encodes as two empty lists, so it cannot panic.
func buildDirectiveInput(in *core.ReviewDirectiveInputs, n int) (string, error) {
	n = min(max(n, 0), len(in.Due))
	doc := directivePromptDoc{DirectivesInForce: in.InForce, ToReview: make([]string, 0, n)}
	if doc.DirectivesInForce == nil {
		doc.DirectivesInForce = []core.ReviewDirectiveDoc{}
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
// when none fits. The reply room is replyNeed(n): an entry of a directive review is the size of a learning's.
// There is no history to drop: a directive call sends none.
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
// The whole-response rule holds as on the learning path: a reply core refuses writes nothing and is counted
// (RefusedReplies, Faults). Unlike a learning, a directive has no back-off record, so a directive whose reply was
// refused is put to the model again in the next run; the token and cost limits bound that.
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
	n := min(len(in.Due), max(st.dirsLeft, 0))
	st.d.DirectivesCapped += len(in.Due) - n
	if n == 0 {
		return nil
	}
	p, stop := r.fitDirectives(st, s, price, priced, in, n)
	if stop != "" {
		st.d.Stopped = stop
		return nil
	}
	if p.n == 0 {
		return nil
	}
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
	if refused {
		st.d.RefusedReplies++
		return nil
	}

	sent := in.Due[:p.n]
	evidence := in.Codes()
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
		return nil
	}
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
			continue
		}
		st.d.DirectiveSuggestions++
		st.dirsLeft--
	}
	st.d.DirectivesMissing += len(res.Missing)
	return nil
}
