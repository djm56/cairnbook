package reviewrun

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/djm56/cairnbook/internal/addons"
	"github.com/djm56/cairnbook/internal/core"
	"github.com/djm56/cairnbook/internal/review"
)

// The directive review of a run (PLAN M6.8 item 7), tested over the fake Core and the fake Provider of run_test.go.

// dirDoc makes a directive as the model is given it.
func dirDoc(code string) core.ReviewDirectiveDoc {
	return core.ReviewDirectiveDoc{Code: code, Scope: core.ScopeGlobal, Title: "title of " + code, Rule: "rule of " + code, ReviewBy: "2027-01-05"}
}

// dirInputsOf makes the inputs of one reach: the due codes, each with its own hash, and one more directive in
// force, D-0099, that is not due and is a target to merge into.
func dirInputsOf(due ...string) *core.ReviewDirectiveInputs {
	in := &core.ReviewDirectiveInputs{InForce: []core.ReviewDirectiveDoc{dirDoc("D-0099")}}
	for i, c := range due {
		in.InForce = append(in.InForce, dirDoc(c))
		in.Due = append(in.Due, core.ReviewDirectiveDue{Code: c, Hash: hashOf(int64(1000 + i))})
	}
	return in
}

// dirAnswers is a reply to a directive call: an entry with verdict for every code of to_review. The entry is
// changed by edit when it is not nil.
func dirAnswers(verdict string, edit func(e map[string]any)) func(int, review.Request) (review.Response, error) {
	return func(_ int, req review.Request) (review.Response, error) {
		var doc directivePromptDoc
		if err := json.Unmarshal([]byte(req.Input), &doc); err != nil {
			return review.Response{}, err
		}
		entries := []map[string]any{}
		for _, c := range doc.ToReview {
			e := map[string]any{"code": c, "verdict": verdict, "reason": "a reason", "cites": map[string]any{"directives": []string{}}}
			if edit != nil {
				edit(e)
			}
			entries = append(entries, e)
		}
		b, _ := json.Marshal(map[string]any{"entries": entries})
		return review.Response{Text: string(b), InputTokens: 1000, OutputTokens: 100}, nil
	}
}

// routed answers a directive call with dir and any other call with acceptAll.
func routed(dir func(int, review.Request) (review.Response, error)) func(int, review.Request) (review.Response, error) {
	return func(n int, req review.Request) (review.Response, error) {
		if req.Directives {
			return dir(n, req)
		}
		return acceptAll(n, req)
	}
}

// directiveRequests returns the requests of the run that reviewed directives.
func directiveRequests(r *rig) []review.Request {
	var out []review.Request
	for _, q := range r.prov.reqs {
		if q.Directives {
			out = append(out, q)
		}
	}
	return out
}

// TestRunSuggestsOnDueDirectivesAndOnlySuggests (7.1, 7.2): a run with one ticked project makes a call for the global
// directives, one for the project's learnings and one for the project's directives; each suggestion is written as a
// directive suggestion with the hash of its input and the model; the request carries the directive rubric and schema
// and the directive framing; and the only writes the Core is asked for are the suggestion and the learning suggestion
// (the Core interface has no call that retires, reaffirms or rewords a directive, and a test scans the sources).
func TestRunSuggestsOnDueDirectivesAndOnlySuggests(t *testing.T) {
	r := newRig(t, goodSettings("alpha"), map[string][]core.ReviewInput{"alpha": inputsFor(1)}, routed(dirAnswers("reaffirm", nil)))
	r.fc.dirInputs = map[string]*core.ReviewDirectiveInputs{"": dirInputsOf("D-0001"), "alpha": dirInputsOf("D-0002")}
	err, d := r.do()
	if err != nil {
		t.Fatal(err)
	}
	if r.prov.calls != 3 || d.Calls != 3 || d.DirectiveCalls != 2 || d.DirectivesSent != 2 || d.DirectiveSuggestions != 2 || d.Suggestions != 1 {
		t.Fatalf("%d calls, detail %+v; want 3 calls (2 for directives), 2 directives sent, 2 directive suggestions, 1 learning suggestion", r.prov.calls, d)
	}
	if !slices.Equal(r.fc.dirReads, []string{"", "alpha"}) {
		t.Errorf("directives read for %q, want the run-wide reach first, then the project", r.fc.dirReads)
	}
	want := []recordedDirective{
		{"", core.ReviewDirectiveEntry{Code: "D-0001", Verdict: core.SuggestReaffirm, Reason: "a reason", Cites: core.Cites{Directives: []string{}, Learnings: []int64{}, Tasks: []string{}}}, hashOf(1000), "a-model"},
		{"alpha", core.ReviewDirectiveEntry{Code: "D-0002", Verdict: core.SuggestReaffirm, Reason: "a reason", Cites: core.Cites{Directives: []string{}, Learnings: []int64{}, Tasks: []string{}}}, hashOf(1000), "a-model"},
	}
	if fmt.Sprintf("%+v", r.fc.dirRecs) != fmt.Sprintf("%+v", want) {
		t.Errorf("suggestions written:\n%+v\nwant:\n%+v", r.fc.dirRecs, want)
	}
	for _, q := range directiveRequests(r) {
		if q.Rubric != review.DirectiveRubric || q.Schema != review.DirectiveOutputSchema {
			t.Error("a directive call does not carry the directive rubric and schema")
		}
		sys, _ := review.Prompt(q)
		if !strings.Contains(sys, "directives in force") || strings.Contains(sys, "proposed learnings") {
			t.Errorf("the system text of a directive call is not framed for directives: %.80s", sys)
		}
	}
	// The learning call is the same as before: its own rubric, schema and framing.
	for _, q := range r.prov.reqs {
		if !q.Directives && (q.Rubric != review.Rubric || q.Schema != review.OutputSchema) {
			t.Error("the learning call does not carry the learning rubric and schema")
		}
	}
}

// TestDirectiveCallForAProjectWithNoLearnings (7.4): a ticked project with no learning to send still gets its
// directive call, with no decision history read, and is counted as read once.
func TestDirectiveCallForAProjectWithNoLearnings(t *testing.T) {
	r := newRig(t, goodSettings("alpha"), nil, routed(dirAnswers("retire", nil)))
	r.fc.dirInputs = map[string]*core.ReviewDirectiveInputs{"alpha": dirInputsOf("D-0002")}
	err, d := r.do()
	if err != nil || r.prov.calls != 1 || d.Projects != 1 || d.Learnings != 0 || d.DirectiveSuggestions != 1 {
		t.Fatalf("err %v, %d calls, detail %+v; want one directive call for a project with no learning", err, r.prov.calls, d)
	}
	if len(r.fc.histReads) != 0 {
		t.Errorf("the history was read for %v, want no read: a directive call sends none", r.fc.histReads)
	}
	if strings.Contains(r.prov.reqs[0].Input, "decision_history") || strings.Contains(r.prov.reqs[0].Input, "learnings") {
		t.Errorf("a directive call carries learning text or history: %s", r.prov.reqs[0].Input)
	}
}

// TestGlobalDirectivesAreReviewedOncePerRun (7.4): with three ticked projects the run-wide reach is read and sent
// once, and each project's own reach once; agent directives go with the global ones (core's reach, tested there).
func TestGlobalDirectivesAreReviewedOncePerRun(t *testing.T) {
	r := newRig(t, goodSettings("alpha", "beta", "gamma"), nil, routed(dirAnswers("reaffirm", nil)))
	r.fc.dirInputs = map[string]*core.ReviewDirectiveInputs{"": dirInputsOf("D-0001")}
	err, d := r.do()
	if err != nil || r.prov.calls != 1 || d.DirectiveCalls != 1 || len(r.fc.dirRecs) != 1 || r.fc.dirRecs[0].project != "" {
		t.Fatalf("err %v, %d calls, detail %+v, suggestions %+v; want one run-wide call", err, r.prov.calls, d, r.fc.dirRecs)
	}
	if !slices.Equal(r.fc.dirReads, []string{"", "alpha", "beta", "gamma"}) {
		t.Errorf("directives read for %q, want the run-wide reach once and each project once", r.fc.dirReads)
	}
	if d.Projects != 3 {
		t.Errorf("projects = %d, want 3 (each project's learnings read once)", d.Projects)
	}
}

// TestNoTickedProjectMakesNoDirectiveCall (7.4): with no project ticked the run reads no directive and makes no call,
// even though global directives are due.
func TestNoTickedProjectMakesNoDirectiveCall(t *testing.T) {
	r := newRig(t, goodSettings(), nil, routed(dirAnswers("reaffirm", nil)))
	r.fc.dirInputs = map[string]*core.ReviewDirectiveInputs{"": dirInputsOf("D-0001")}
	err, d := r.do()
	if err != nil || r.prov.calls != 0 || d.Stopped != stopNoProjects || len(r.fc.dirReads) != 0 {
		t.Errorf("err %v, %d calls, reads %v, detail %+v; want no call and no read", err, r.prov.calls, r.fc.dirReads, d)
	}
}

// TestDirectiveSuggestionsAreCappedOverTheWholeRun (7.5): five suggestions at most over the global call and every
// project; a call sends only what is left of the cap, the directives left out are counted, and a reach with nothing
// left makes no call.
func TestDirectiveSuggestionsAreCappedOverTheWholeRun(t *testing.T) {
	r := newRig(t, goodSettings("alpha", "beta"), nil, routed(dirAnswers("reaffirm", nil)))
	r.fc.dirInputs = map[string]*core.ReviewDirectiveInputs{
		"": dirInputsOf("D-0001", "D-0002", "D-0003"), "alpha": dirInputsOf("D-0011", "D-0012", "D-0013", "D-0014"), "beta": dirInputsOf("D-0021", "D-0022"),
	}
	err, d := r.do()
	if err != nil {
		t.Fatal(err)
	}
	if d.DirectiveSuggestions != 5 || len(r.fc.dirRecs) != 5 || d.DirectiveCalls != 2 || d.DirectivesSent != 5 || d.DirectivesCapped != 4 {
		t.Fatalf("detail %+v; want 5 suggestions in 2 calls and 4 directives capped (2 of alpha, 2 of beta)", d)
	}
	qs := directiveRequests(r)
	var second directivePromptDoc
	if err := json.Unmarshal([]byte(qs[1].Input), &second); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(second.ToReview, []string{"D-0011", "D-0012"}) {
		t.Errorf("the second call sent %v, want the two that the cap leaves room for, the most overdue first", second.ToReview)
	}
}

// TestDirectiveCountsOfUnchangedAndHeldBackPassThrough (7.5): what core leaves out of the inputs is counted in the
// detail, and a reach with nothing due makes no call.
func TestDirectiveCountsOfUnchangedAndHeldBackPassThrough(t *testing.T) {
	r := newRig(t, goodSettings("alpha"), nil, routed(dirAnswers("reaffirm", nil)))
	in := dirInputsOf()
	in.Unchanged, in.HeldBack, in.BackedOff = 2, 1, 3
	r.fc.dirInputs = map[string]*core.ReviewDirectiveInputs{"": in, "alpha": in}
	err, d := r.do()
	if err != nil || r.prov.calls != 0 || d.DirectivesUnchanged != 4 || d.DirectivesHeldBack != 2 || d.DirectivesBackedOff != 6 {
		t.Errorf("err %v, %d calls, detail %+v; want no call and the counts of both reaches added", err, r.prov.calls, d)
	}
}

// TestDirectiveReplyCoreRefusesWritesNothing: each reply below breaks a rule of core's check; the run writes no
// suggestion, counts one refused reply and the faults, records no learning failure, and the row holds no text.
func TestDirectiveReplyCoreRefusesWritesNothing(t *testing.T) {
	cases := map[string]func(e map[string]any){
		"a verdict outside the set":        func(e map[string]any) { e["verdict"] = "delete" },
		"a code that was not sent":         func(e map[string]any) { e["code"] = "D-0500" },
		"a merge into the directive":       func(e map[string]any) { e["verdict"], e["merge_into"] = "merge", e["code"] },
		"a merge into a code not given":    func(e map[string]any) { e["verdict"], e["merge_into"] = "merge", "D-0500" },
		"a merge with no target":           func(e map[string]any) { e["verdict"] = "merge" },
		"a target with another verdict":    func(e map[string]any) { e["merge_into"] = "D-0099" },
		"a cite outside the evidence":      func(e map[string]any) { e["cites"] = map[string]any{"directives": []string{"D-0500"}} },
		"a blank reason":                   func(e map[string]any) { e["reason"] = "  " },
		"a reason over the bound":          func(e map[string]any) { e["reason"] = strings.Repeat("x", core.MaxReasonRunes+1) },
		"a field the schema does not have": func(e map[string]any) { e["learning_id"] = 3 },
	}
	for name, edit := range cases {
		t.Run(name, func(t *testing.T) {
			r := newRig(t, goodSettings("alpha"), nil, routed(dirAnswers("reaffirm", edit)))
			r.fc.dirInputs = map[string]*core.ReviewDirectiveInputs{"": dirInputsOf("D-0001")}
			err, d := r.do()
			if err != nil || len(r.fc.dirRecs) != 0 || d.RefusedReplies != 1 || d.Faults < 1 || d.DirectiveSuggestions != 0 || len(r.fc.failures) != 0 {
				t.Errorf("err %v, suggestions %+v, failures %v, detail %+v; want nothing written and one refused reply", err, r.fc.dirRecs, r.fc.failures, d)
			}
		})
	}
	t.Run("a reply that is not JSON, or has a second document", func(t *testing.T) {
		for _, text := range []string{"not json", `{"entries":[]} {"entries":[]}`, `{"entries":null}`, `{}`} {
			r := newRig(t, goodSettings("alpha"), nil, routed(func(int, review.Request) (review.Response, error) {
				return review.Response{Text: text, InputTokens: 10, OutputTokens: 5}, nil
			}))
			r.fc.dirInputs = map[string]*core.ReviewDirectiveInputs{"": dirInputsOf("D-0001")}
			if err, d := r.do(); err != nil || d.RefusedReplies != 1 || len(r.fc.dirRecs) != 0 {
				t.Errorf("reply %q: err %v, detail %+v; want a refused reply and no write", text, err, d)
			}
		}
	})
}

// TestDirectiveReplyThatLeavesADirectiveOutIsCountedAndTheRestWritten: a valid reply that answers one of two
// directives writes that one and counts the other as missing; a duplicate code refuses the reply whole.
func TestDirectiveReplyThatLeavesADirectiveOutIsCountedAndTheRestWritten(t *testing.T) {
	answerFirst := func(n int, req review.Request) (review.Response, error) {
		resp, err := dirAnswers("reword", nil)(n, req)
		var out struct {
			Entries []json.RawMessage `json:"entries"`
		}
		_ = json.Unmarshal([]byte(resp.Text), &out)
		b, _ := json.Marshal(map[string]any{"entries": out.Entries[:1]})
		resp.Text = string(b)
		return resp, err
	}
	r := newRig(t, goodSettings("alpha"), nil, routed(answerFirst))
	r.fc.dirInputs = map[string]*core.ReviewDirectiveInputs{"": dirInputsOf("D-0001", "D-0002")}
	err, d := r.do()
	if err != nil || d.DirectiveSuggestions != 1 || d.DirectivesMissing != 1 || d.RefusedReplies != 0 {
		t.Errorf("err %v, detail %+v; want one suggestion and one missing", err, d)
	}

	twice := func(n int, req review.Request) (review.Response, error) {
		resp, err := dirAnswers("reword", nil)(n, req)
		var out struct {
			Entries []json.RawMessage `json:"entries"`
		}
		_ = json.Unmarshal([]byte(resp.Text), &out)
		b, _ := json.Marshal(map[string]any{"entries": []json.RawMessage{out.Entries[0], out.Entries[0]}})
		resp.Text = string(b)
		return resp, err
	}
	r = newRig(t, goodSettings("alpha"), nil, routed(twice))
	r.fc.dirInputs = map[string]*core.ReviewDirectiveInputs{"": dirInputsOf("D-0001", "D-0002")}
	if err, d := r.do(); err != nil || d.RefusedReplies != 1 || len(r.fc.dirRecs) != 0 {
		t.Errorf("a duplicate entry: err %v, detail %+v; want the reply refused whole", err, d)
	}
}

// TestDirectiveMergeIntoAnotherDirectiveInTheInputIsWritten: the verdict merge with a target that is in the input
// and is not the directive reaches the Core with the target's code.
func TestDirectiveMergeIntoAnotherDirectiveInTheInputIsWritten(t *testing.T) {
	merge := dirAnswers("merge", func(e map[string]any) {
		e["merge_into"] = "D-0099"
		e["cites"] = map[string]any{"directives": []string{"D-0099"}}
	})
	r := newRig(t, goodSettings("alpha"), nil, routed(merge))
	r.fc.dirInputs = map[string]*core.ReviewDirectiveInputs{"": dirInputsOf("D-0001")}
	err, d := r.do()
	if err != nil || d.DirectiveSuggestions != 1 || r.fc.dirRecs[0].entry.MergeInto != "D-0099" || r.fc.dirRecs[0].entry.Verdict != core.SuggestMerge {
		t.Errorf("err %v, detail %+v, written %+v; want a merge into D-0099", err, d, r.fc.dirRecs)
	}
}

// TestDirectiveSuggestionCoreRefusesIsCountedAndDoesNotUseTheCap: a write core refuses is a write error and does not
// spend the run's five.
func TestDirectiveSuggestionCoreRefusesIsCountedAndDoesNotUseTheCap(t *testing.T) {
	r := newRig(t, goodSettings("alpha"), nil, routed(dirAnswers("reaffirm", nil)))
	r.fc.dirInputs = map[string]*core.ReviewDirectiveInputs{"": dirInputsOf("D-0001", "D-0002")}
	r.fc.dirFailWrite = map[string]bool{"D-0001": true}
	err, d := r.do()
	if err != nil || d.DirectiveWriteErrors != 1 || d.DirectiveSuggestions != 1 {
		t.Errorf("err %v, detail %+v; want one write error and one suggestion", err, d)
	}
}

// TestDirectiveReadFailureSkipsThatCallOnly: a reach whose directives cannot be read is counted and skipped, with a
// fixed sentence at most, and the learning call and the other reach go on.
func TestDirectiveReadFailureSkipsThatCallOnly(t *testing.T) {
	r := newRig(t, goodSettings("alpha"), map[string][]core.ReviewInput{"alpha": inputsFor(1)}, routed(dirAnswers("reaffirm", nil)))
	r.fc.dirErr = errors.New("database said SECRETDBTEXT")
	err, d := r.do()
	if err != nil || d.ReadErrors != 2 || d.Suggestions != 1 || r.prov.calls != 1 {
		t.Errorf("err %v, detail %+v, %d calls; want 2 read errors and the learning call made", err, d, r.prov.calls)
	}
}

// TestDirectiveReviewSurvivesAFailedHistoryRead (W4.3, W4.4): a history that cannot be read skips the project's
// learning call, as before, and not its directive call; and a project that makes both calls counts its history
// once, in the learning call (the directive call sends none).
func TestDirectiveReviewSurvivesAFailedHistoryRead(t *testing.T) {
	r := newRig(t, goodSettings("alpha"), map[string][]core.ReviewInput{"alpha": inputsFor(1)}, routed(dirAnswers("reaffirm", nil)))
	r.fc.histErr = errors.New("database said SECRETDBTEXT")
	r.fc.dirInputs = map[string]*core.ReviewDirectiveInputs{"alpha": dirInputsOf("D-0002")}
	err, d := r.do()
	if err != nil || d.ReadErrors != 1 || d.Suggestions != 0 || d.DirectiveSuggestions != 1 || r.prov.calls != 1 {
		t.Errorf("err %v, detail %+v, %d calls; want the learning call skipped and the directive call made", err, d, r.prov.calls)
	}

	r = newRig(t, goodSettings("alpha"), map[string][]core.ReviewInput{"alpha": inputsFor(1, 2)}, routed(dirAnswers("reaffirm", nil)))
	r.fc.history = map[string][]core.ReviewDecision{"alpha": {
		historyFor(41, core.SuggestAccept, core.LearningRejected, "", 20), historyFor(40, core.SuggestReject, core.LearningAccepted, "", 5),
	}}
	r.fc.dirInputs = map[string]*core.ReviewDirectiveInputs{"alpha": dirInputsOf("D-0002")}
	err, d = r.do()
	if err != nil || r.prov.calls != 2 || d.Decisions != 2 || d.DecisionsDropped != 0 {
		t.Errorf("err %v, detail %+v, %d calls; want 2 calls and the 2 history entries counted once", err, d, r.prov.calls)
	}
	if !slices.Equal(r.fc.histReads, []string{"alpha"}) {
		t.Errorf("history read for %v, want once", r.fc.histReads)
	}
}

// TestDirectivePathIsSafeWithNothingToSend (W4.2): the builders and the fit take an empty input without panicking,
// for the learning path and the directive path alike.
func TestDirectivePathIsSafeWithNothingToSend(t *testing.T) {
	empty := &core.ReviewInputs{}
	if text, err := buildInput(empty, 0, nil); err != nil || !strings.Contains(text, `"directives":[]`) || !strings.Contains(text, `"learnings":null`) {
		t.Errorf("buildInput of nothing = %q, %v", text, err)
	}
	if lens, err := inputLengths(empty, nil); err != nil || len(lens) != 1 {
		t.Errorf("inputLengths of nothing = %v, %v; want only the unused slot", lens, err)
	}
	none := &core.ReviewDirectiveInputs{}
	text, err := buildDirectiveInput(none, 3)
	if err != nil || text != `{"directives_left_out_by_cap":0,"directives_in_force":[],"to_review":[]}` {
		t.Errorf("buildDirectiveInput of nothing = %q, %v", text, err)
	}
	r := &Runner{}
	if p, stop := r.fitDirectives(&state{tokensLeft: 1 << 30}, core.ReviewSettings{}, core.ReviewPrice{}, false, none, 5); p.n != 0 || stop != "" {
		t.Errorf("fit of nothing = %+v, %q; want nothing and no stop", p, stop)
	}
	// And a run whose reaches have nothing due makes no call.
	rg := newRig(t, goodSettings("alpha"), nil, nil)
	rg.fc.dirInputs = map[string]*core.ReviewDirectiveInputs{"": none, "alpha": {InForce: []core.ReviewDirectiveDoc{dirDoc("D-0001")}}}
	if err, _ := rg.do(); err != nil || rg.prov.calls != 0 {
		t.Errorf("err %v, %d calls; want no call with nothing due", err, rg.prov.calls)
	}
}

// TestDirectiveCallIsHeldToTheTokenAndCostLimits: the estimate and reservation of a directive call are those of a
// learning call (the system text, the margin and the user text), a call that does not fit the token limit or the
// day's cost is not made and is skipped without stopping the run, and the counts of a settled call are in the run's
// totals.
func TestDirectiveCallIsHeldToTheTokenAndCostLimits(t *testing.T) {
	price := core.ReviewPrice{InputNano: 3000, OutputNano: 15000}
	newDirRig := func(s core.ReviewSettings) *rig {
		r := newRig(t, s, nil, routed(dirAnswers("reaffirm", nil)))
		r.fc.dirInputs = map[string]*core.ReviewDirectiveInputs{"": dirInputsOf("D-0001")}
		return r
	}

	r := newDirRig(goodSettings("alpha"))
	r.fc.price, r.fc.priced = price, true
	err, d := r.do()
	if err != nil || r.prov.calls != 1 || len(r.fc.reserves) != 1 {
		t.Fatalf("err %v, %d calls, %d reservations; want one of each", err, r.prov.calls, len(r.fc.reserves))
	}
	if want := reservedWorstCase(r.prov.reqs[0], true, price); r.fc.reserves[0] != want {
		t.Errorf("reserved %+v, want the worst case %+v", r.fc.reserves[0], want)
	}
	if wantCost := int64(1000*3000 + 100*15000); d.InputTokens != 1000 || d.OutputTokens != 100 || d.CostNano != wantCost || r.fc.ledger.CostNano != wantCost {
		t.Errorf("detail %+v, ledger %+v; want the provider's counts priced and settled", d, r.fc.ledger)
	}

	// The token limit: one token too few for the reply room. The call is skipped and the run is not stopped.
	tight := goodSettings("alpha")
	tight.TokensPerRun = int(r.fc.reserves[0].InputTokens + replyNeed(1) - 1)
	r = newDirRig(tight)
	if err, d := r.do(); err != nil || r.prov.calls != 0 || d.Stopped != "" || d.DirectiveCallsSkipped != 1 || len(r.fc.reserves) != 0 {
		t.Errorf("at the token limit: err %v, %d calls, detail %+v; want no call, the call counted as skipped and no stop word", err, r.prov.calls, d)
	}
	// The cost limit of the day: the same.
	day := goodSettings("alpha")
	day.CostDayCents = 1
	r = newDirRig(day)
	r.fc.price, r.fc.priced = price, true
	if err, d := r.do(); err != nil || r.prov.calls != 0 || d.Stopped != "" || d.DirectiveCallsSkipped != 1 {
		t.Errorf("at the day's limit: err %v, %d calls, detail %+v; want no call, the call counted as skipped and no stop word", err, r.prov.calls, d)
	}
	// The add-on switched off before the directive call: no call.
	r = newDirRig(goodSettings("alpha"))
	r.fc.activeFn = func(n int) bool { return n < 2 }
	if err, d := r.do(); err != nil || r.prov.calls != 0 || d.Stopped != stopOff {
		t.Errorf("with the add-on off: err %v, %d calls, detail %+v; want no call and %s", err, r.prov.calls, d, stopOff)
	}
}

// TestDirectiveCallKeepsTheReservationWhenNoCountsReturn: a provider that reports no counts leaves the worst case in
// the spend, as for a learning call, and a reply that is cut off is a refused reply.
func TestDirectiveCallKeepsTheReservationWhenNoCountsReturn(t *testing.T) {
	r := newRig(t, goodSettings("alpha"), nil, func(int, review.Request) (review.Response, error) {
		return review.Response{}, review.ErrTruncated
	})
	r.fc.dirInputs = map[string]*core.ReviewDirectiveInputs{"": dirInputsOf("D-0001")}
	err, d := r.do()
	if err != nil || d.RefusedReplies != 1 || len(r.fc.settles) != 0 || r.fc.ledger != r.fc.reserves[0] {
		t.Errorf("err %v, detail %+v, settles %v; want a refused reply with the reservation kept", err, d, r.fc.settles)
	}
}

// TestDirectiveReviewLeavesNoDirectiveTextInTheRowTheLogOrAnError: the directive's text, its code, the reply's text
// and a provider error's text are in no field of the detail, no log line and no returned error.
func TestDirectiveReviewLeavesNoDirectiveTextInTheRowTheLogOrAnError(t *testing.T) {
	const titleMarker, replyMarker, bodyMarker = "DIRTITLEMARKER", "DIRREPLYMARKER", "PROVIDERBODYMARKER"
	in := dirInputsOf("D-0042")
	in.InForce[1].Title = titleMarker
	in.InForce[1].Rule = titleMarker
	for name, reply := range map[string]func(int, review.Request) (review.Response, error){
		"a good reply": routed(dirAnswers("reword", func(e map[string]any) { e["reason"] = replyMarker })),
		"a refused reply": func(int, review.Request) (review.Response, error) {
			return review.Response{Text: replyMarker + titleMarker, InputTokens: 1, OutputTokens: 1}, nil
		},
		"a failing call": func(int, review.Request) (review.Response, error) {
			return review.Response{}, fmt.Errorf("boom %s", bodyMarker)
		},
	} {
		t.Run(name, func(t *testing.T) {
			r := newRig(t, goodSettings("alpha"), nil, reply)
			r.fc.dirInputs = map[string]*core.ReviewDirectiveInputs{"": in}
			var logs strings.Builder
			r.run.Log = newTextLogger(&logs)
			err, d := r.do()
			b, _ := json.Marshal(d)
			text := string(b) + logs.String()
			if err != nil {
				text += err.Error()
			}
			for _, m := range []string{titleMarker, replyMarker, bodyMarker, "D-0042", "a-model"} {
				if strings.Contains(text, m) {
					t.Errorf("the row, the log or the error holds %q: %s", m, text)
				}
			}
		})
	}
}

// TestDirectiveCallThatDoesNotFitNeverStopsTheLearningReview: a directive call too large for the run's token limit
// is skipped and counted, for the run-wide reach and for a project's, and the project's learning call is made
// and its suggestion written, with no stop word. This is the behaviour the learning review depends on: before it, the
// first directive call that did not fit set the stop word and no learning was reviewed in any later run either.
func TestDirectiveCallThatDoesNotFitNeverStopsTheLearningReview(t *testing.T) {
	big := dirInputsOf("D-0001")
	big.InForce[1].Rule = strings.Repeat("x", 30000)
	s := goodSettings("alpha")
	s.TokensPerRun = 12000 // room for one small learning call, not for 30000 bytes of directive
	r := newRig(t, s, map[string][]core.ReviewInput{"alpha": inputsFor(1)}, routed(dirAnswers("reaffirm", nil)))
	r.fc.dirInputs = map[string]*core.ReviewDirectiveInputs{"": big, "alpha": big}
	err, d := r.do()
	if err != nil || d.Stopped != "" || d.DirectiveCallsSkipped != 2 || d.DirectiveCalls != 0 || d.Suggestions != 1 || d.Calls != 1 || d.DirectivesLeftOutByFit != 2 || d.DirectiveCallsNotReached != 0 {
		t.Fatalf("err %v, detail %+v; want both directive calls skipped (2 directives left out by fit), the learning call made, one suggestion and no stop word", err, d)
	}
	if len(r.fc.recs) != 1 || len(r.fc.dirRecs) != 0 {
		t.Errorf("written: %d learning suggestions and %d directive ones, want 1 and 0", len(r.fc.recs), len(r.fc.dirRecs))
	}
}

// TestDirectivesFittingDropsAreCounted: when fitting drops directives from the end of a call that is still made,
// the run row counts them (directives_left_out_by_fit), so they are not silently missing from the run's figures.
func TestDirectivesFittingDropsAreCounted(t *testing.T) {
	in := dirInputsOf("D-0001", "D-0002")
	s := goodSettings("alpha")
	p1, stop := (&Runner{}).fitDirectives(&state{tokensLeft: 1 << 40}, s, core.ReviewPrice{}, false, in, 1)
	if stop != "" || p1.n != 1 {
		t.Fatalf("fit for one directive: stop %q, n %d", stop, p1.n)
	}
	// Room for the call with one directive and its reply, and for no more: the second directive is dropped.
	s.TokensPerRun = int(p1.estimate + replyNeed(1) + 10)
	r := newRig(t, s, nil, routed(dirAnswers("reaffirm", nil)))
	r.fc.dirInputs = map[string]*core.ReviewDirectiveInputs{"": in}
	err, d := r.do()
	if err != nil || d.DirectiveCalls != 1 || d.DirectivesSent != 1 || d.DirectivesLeftOutByFit != 1 || d.DirectiveCallsSkipped != 0 {
		t.Errorf("err %v, detail %+v; want one call sending one directive and one directive left out by fit", err, d)
	}
}

// minTokensPerRun returns the least the Tokens per run setting allows.
func minTokensPerRun() int {
	for _, s := range addons.AIReview().Settings {
		if s.Key == addons.SettingTokensPerRun {
			return s.Min
		}
	}
	return 0
}

// TestLearningCallsAreNotCrowdedOutByDirectiveCalls: at the least the Tokens per run setting allows, with directives
// due, the learning call is made first and the run is not stopped, even when a directive call that fits would use
// (as the provider reports it) enough tokens to leave too little for the learning call had it come first. A directive
// call that does not fit what the learning call left is skipped and counted, and sets no stop word.
func TestLearningCallsAreNotCrowdedOutByDirectiveCalls(t *testing.T) {
	floor := minTokensPerRun()
	ins := func() map[string][]core.ReviewInput {
		in := inputsFor(1)
		in[0].Directives = nil
		return map[string][]core.ReviewInput{"alpha": in}
	}
	s := goodSettings("alpha")
	s.TokensPerRun = floor

	// A directive call that fits and reports a large use (5000 input tokens): with the old order the learning call
	// that followed would have had 10000-5100 tokens and not fit; now it comes first.
	heavyDirective := func(n int, req review.Request) (review.Response, error) {
		resp, err := routed(dirAnswers("reaffirm", nil))(n, req)
		if req.Directives {
			resp.InputTokens = 5000
		}
		return resp, err
	}
	r := newRig(t, s, ins(), heavyDirective)
	r.fc.dirInputs = map[string]*core.ReviewDirectiveInputs{"alpha": dirInputsOf("D-0002")}
	err, d := r.do()
	if err != nil || d.Stopped != "" || d.Suggestions != 1 || d.DirectiveSuggestions != 1 || d.DirectiveCallsSkipped != 0 || r.prov.calls != 2 {
		t.Fatalf("err %v, %d calls, detail %+v; want the learning call and the directive call made, and no stop word", err, r.prov.calls, d)
	}
	if r.prov.reqs[0].Directives || !r.prov.reqs[1].Directives {
		t.Error("the directive call was made before the learning call")
	}

	// A learning call that uses most of the run (6000 input tokens) leaves no room for the directive call: the
	// directive call is skipped and counted, the learning suggestion is kept, and no stop word is set.
	heavyLearning := func(n int, req review.Request) (review.Response, error) {
		resp, err := routed(dirAnswers("reaffirm", nil))(n, req)
		if !req.Directives {
			resp.InputTokens = 6000
		}
		return resp, err
	}
	r = newRig(t, s, ins(), heavyLearning)
	r.fc.dirInputs = map[string]*core.ReviewDirectiveInputs{"": dirInputsOf("D-0001"), "alpha": dirInputsOf("D-0002")}
	err, d = r.do()
	if err != nil || d.Stopped != "" || d.Suggestions != 1 || d.DirectiveCalls != 0 || d.DirectiveCallsSkipped != 2 || r.prov.calls != 1 || len(r.fc.dirRecs) != 0 {
		t.Fatalf("err %v, %d calls, detail %+v; want one learning call, both directive calls skipped and counted, and no stop word", err, r.prov.calls, d)
	}
}

// TestARunThatStoppedMakesNoDirectiveCall: a run that a limit stopped in the learning calls reads and sends no
// directive, and the run row says the directive review was not reached (directive_calls_not_reached, 1), so a
// learning backlog that keeps hitting the limit cannot starve the directive review unseen. A run that reached the
// directive review, even one that skipped its calls, reports 0.
func TestARunThatStoppedMakesNoDirectiveCall(t *testing.T) {
	s := goodSettings("alpha")
	s.TokensPerRun = 1000 // below the setting's Min, as an earlier saved value may be: no learning call fits
	in := inputsFor(1)
	in[0].Directives = nil
	r := newRig(t, s, map[string][]core.ReviewInput{"alpha": in}, routed(dirAnswers("reaffirm", nil)))
	r.fc.dirInputs = map[string]*core.ReviewDirectiveInputs{"": dirInputsOf("D-0001"), "alpha": dirInputsOf("D-0002")}
	err, d := r.do()
	if err != nil || d.Stopped != stopTokens || r.prov.calls != 0 || len(r.fc.dirReads) != 0 {
		t.Errorf("err %v, %d calls, reads %v, detail %+v; want the stop %s, no call and no directive read", err, r.prov.calls, r.fc.dirReads, d, stopTokens)
	}
	if d.DirectiveCallsNotReached != 1 || d.DirectiveCallsSkipped != 0 || d.DirectivesLeftOutByFit != 0 {
		t.Errorf("detail %+v; want directive_calls_not_reached 1 and no other directive count", d)
	}
}

// TestDirectiveContextIsCapped: a reach with 31 directives in force sends 12 of them: the two under review, whatever
// their codes, then the others by their review_by day with the ones that have none last; the request says how many were
// left out, the run row counts them, and a reply that cites or merges into a directive that was left out is refused.
func TestDirectiveContextIsCapped(t *testing.T) {
	newIn := func() *core.ReviewDirectiveInputs {
		in := dirInputsOf("D-0090", "D-0091") // in force: D-0099 (2027-01-05) and the two due
		for i := 0; i < 28; i++ {
			d := dirDoc("D-" + strconv.Itoa(100+i))
			d.ReviewBy = "2027-03-01"
			if i >= 9 {
				d.ReviewBy = ""
			}
			in.InForce = append(in.InForce, d)
		}
		return in
	}
	r := newRig(t, goodSettings("alpha"), nil, routed(dirAnswers("reaffirm", nil)))
	r.fc.dirInputs = map[string]*core.ReviewDirectiveInputs{"": newIn()}
	err, d := r.do()
	if err != nil || d.DirectiveCalls != 1 || d.DirectiveSuggestions != 2 || d.DirectiveContextLeftOut != 19 {
		t.Fatalf("err %v, detail %+v; want one call, two suggestions and 19 directives left out of 31", err, d)
	}
	var doc directivePromptDoc
	if err := json.Unmarshal([]byte(directiveRequests(r)[0].Input), &doc); err != nil {
		t.Fatal(err)
	}
	var codes []string
	for _, f := range doc.DirectivesInForce {
		codes = append(codes, f.Code)
		if f.ReviewBy == "" {
			t.Errorf("%s has no review_by and was sent while directives with one were left out", f.Code)
		}
	}
	if len(codes) != directiveContextCap || doc.DirectivesLeftOutByCap != 19 || !slices.Contains(codes, "D-0090") || !slices.Contains(codes, "D-0091") || !slices.IsSorted(codes) {
		t.Errorf("in force %v, left out %d; want %d sorted codes with both directives under review and 19 left out", codes, doc.DirectivesLeftOutByCap, directiveContextCap)
	}

	// A code the model was not shown is no evidence, cited or merged into.
	for name, edit := range map[string]func(e map[string]any){
		"a cite":       func(e map[string]any) { e["cites"] = map[string]any{"directives": []string{"D-0127"}} },
		"a merge into": func(e map[string]any) { e["verdict"], e["merge_into"] = "merge", "D-0127" },
	} {
		r = newRig(t, goodSettings("alpha"), nil, routed(dirAnswers("reaffirm", edit)))
		r.fc.dirInputs = map[string]*core.ReviewDirectiveInputs{"": newIn()}
		if err, d := r.do(); err != nil || d.RefusedReplies != 1 || len(r.fc.dirRecs) != 0 {
			t.Errorf("%s of a directive left out: err %v, detail %+v; want the reply refused", name, err, d)
		}
	}
}

// TestDirectiveFailuresAreRecordedForTheDirectivesOfAFailedReply: a reply core refuses, one the provider cut off,
// the directive a valid reply leaves out, and a suggestion core refuses to write each record a failure for those
// directives only, by code, through ReviewDirectiveRecordFailures and not through the learnings' call; a good reply
// and a failing provider call record none.
func TestDirectiveFailuresAreRecordedForTheDirectivesOfAFailedReply(t *testing.T) {
	answerFirst := func(n int, req review.Request) (review.Response, error) {
		resp, err := dirAnswers("reword", nil)(n, req)
		var out struct {
			Entries []json.RawMessage `json:"entries"`
		}
		_ = json.Unmarshal([]byte(resp.Text), &out)
		b, _ := json.Marshal(map[string]any{"entries": out.Entries[:1]})
		resp.Text = string(b)
		return resp, err
	}
	cases := []struct {
		name   string
		reply  func(int, review.Request) (review.Response, error)
		fail   map[string]bool
		want   [][]string
		failed bool
	}{
		{"a reply core refuses", dirAnswers("delete", nil), nil, [][]string{{"D-0001", "D-0002"}}, false},
		{"a reply cut off", func(int, review.Request) (review.Response, error) { return review.Response{}, review.ErrTruncated }, nil, [][]string{{"D-0001", "D-0002"}}, false},
		{"a directive left out", answerFirst, nil, [][]string{{"D-0002"}}, false},
		{"a suggestion core refuses", dirAnswers("reaffirm", nil), map[string]bool{"D-0001": true}, [][]string{{"D-0001"}}, false},
		{"a good reply", dirAnswers("reaffirm", nil), nil, nil, false},
		{"a failing provider", func(int, review.Request) (review.Response, error) { return review.Response{}, errors.New("boom") }, nil, nil, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			r := newRig(t, goodSettings("alpha"), nil, routed(c.reply))
			r.fc.dirInputs = map[string]*core.ReviewDirectiveInputs{"": dirInputsOf("D-0001", "D-0002")}
			r.fc.dirFailWrite = c.fail
			err, _ := r.do()
			if (err != nil) != c.failed {
				t.Errorf("err %v, want failed = %v", err, c.failed)
			}
			if fmt.Sprint(r.fc.dirFailures) != fmt.Sprint(c.want) {
				t.Errorf("failures recorded %v, want %v", r.fc.dirFailures, c.want)
			}
			if len(r.fc.failures) != 0 {
				t.Errorf("learning failures recorded %v; a directive call records none", r.fc.failures)
			}
		})
	}
}

// TestFailureThatCannotBeRecordedFailsTheRunWithAFixedSentence: a write of the failure record that fails, for a
// directive reply or for a learning reply, is a database fault: the run ends with errRecordFailure, a fixed sentence
// that holds nothing of the error and is not the settings sentence (the settings were read).
func TestFailureThatCannotBeRecordedFailsTheRunWithAFixedSentence(t *testing.T) {
	check := func(name string, err error) {
		t.Helper()
		if !errors.Is(err, errRecordFailure) || errors.Is(err, errSettings) || strings.Contains(err.Error(), "SECRETDBTEXT") || strings.Contains(err.Error(), "settings") {
			t.Errorf("%s: err %v, want the fixed sentence errRecordFailure and not the settings one", name, err)
		}
	}
	r := newRig(t, goodSettings("alpha"), nil, routed(dirAnswers("delete", nil)))
	r.fc.dirInputs = map[string]*core.ReviewDirectiveInputs{"": dirInputsOf("D-0001")}
	r.fc.dirFailuresErr = errors.New("database said SECRETDBTEXT")
	err, _ := r.do()
	check("a directive reply", err)

	r = newRig(t, goodSettings("alpha"), map[string][]core.ReviewInput{"alpha": inputsFor(1)}, func(int, review.Request) (review.Response, error) {
		return review.Response{Text: "not json", InputTokens: 10, OutputTokens: 5}, nil
	})
	r.fc.failuresErr = errors.New("database said SECRETDBTEXT")
	err, _ = r.do()
	check("a learning reply", err)
}
