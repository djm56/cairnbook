package reviewrun

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/netip"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/djm56/cairnbook/internal/addons"
	"github.com/djm56/cairnbook/internal/core"
	"github.com/djm56/cairnbook/internal/outbound"
	"github.com/djm56/cairnbook/internal/review"
)

// The run is tested against a fake Core, which makes no database call, and a fake Provider, which makes no
// network call. A run over the real core and store, through the real scheduler, is in internal/server.

// recorded is one suggestion the fake Core was asked to write.
type recorded struct {
	project string
	entry   core.ReviewEntry
	hash    string
}

// proposed is one directive proposal the fake Core was asked to write.
type proposed struct {
	project string
	p       core.ReviewProposal
}

// recordedDirective is one suggestion on a directive the fake Core was asked to write.
type recordedDirective struct {
	project string
	entry   core.ReviewDirectiveEntry
	hash    string
	model   string
}

// fakeCore is a Core held in memory. The fields are what the test sets; the slices are what the run did.
type fakeCore struct {
	mu sync.Mutex

	// activeFn, when set, answers AddonActive given how many times it has been asked (1 for the first).
	activeFn func(n int) bool
	asked    int

	settings  core.ReviewSettings
	key       string
	keyStored bool
	// inputs holds each project's inputs; a project not in it has none.
	inputs map[string][]core.ReviewInput
	// capOmitted is the directive-cap count every project reports.
	capOmitted int
	// history holds each project's decision history; histErr, when set, fails every read of it.
	history map[string][]core.ReviewDecision
	histErr error
	// histReads lists the projects ReviewDecisionHistory was asked for.
	histReads  []string
	day, month core.ReviewSpend
	price      core.ReviewPrice
	priced     bool
	failWrite  map[int64]bool
	// refuseProposal and coveredProposal name, by title, the proposals ReviewPropose refuses and reports covered.
	refuseProposal, coveredProposal map[string]bool

	// dirInputs holds the directive inputs of each reach ("" is the global and agent one); a reach not in it has
	// none due. dirErr, when set, fails every read of them. dirReads lists the reaches asked for, dirRecs the
	// directive suggestions written and dirFailWrite the codes ReviewDirectiveRecommend refuses.
	dirInputs    map[string]*core.ReviewDirectiveInputs
	dirErr       error
	dirReads     []string
	dirRecs      []recordedDirective
	dirFailWrite map[string]bool
	// dirFailures lists the codes of each ReviewDirectiveRecordFailures call; dirFailuresErr, when set, fails it.
	dirFailures    [][]string
	dirFailuresErr error

	read     []string   // the projects ReviewInputsFor was asked for
	limits   []int      // the limit of each ReviewInputsFor
	recs     []recorded // suggestions written
	models   []string   // the model each suggestion was written with, in the order of recs
	props    []proposed // directive proposals written
	failures [][]int64  // each ReviewRecordFailures call
	// failuresErr, when set, fails every ReviewRecordFailures call.
	failuresErr error
	// ledger is the spend as the database would hold it: every reservation, adjusted by every settle. A later
	// ReviewSpendTotals adds it to day and month, as a later run reads what an earlier one left.
	ledger    core.ReviewSpend
	reserves  []core.ReviewSpend // each ReviewSpendReserve
	settles   []settleCall       // each ReviewSpendSettle
	reserveFn func(n int) error  // when set, fails the nth reservation (1 for the first) with the error it returns
}

// settleCall is one ReviewSpendSettle.
type settleCall struct {
	day              string
	reserved, actual core.ReviewSpend
}

// AddonActive answers from activeFn, or true.
func (f *fakeCore) AddonActive(context.Context, string) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.asked++
	if f.activeFn != nil {
		return f.activeFn(f.asked), nil
	}
	return true, nil
}

// ReviewSettings returns the test's settings.
func (f *fakeCore) ReviewSettings(context.Context) (core.ReviewSettings, error) {
	return f.settings, nil
}

// ReviewSchedule returns the test's schedule: its interval, or its daily time.
func (f *fakeCore) ReviewSchedule(context.Context) (time.Duration, *addons.DailyAt, error) {
	return f.settings.Every, f.settings.Daily, nil
}

// ReviewProviderKey returns the test's key.
func (f *fakeCore) ReviewProviderKey(context.Context) (string, bool, error) {
	return f.key, f.keyStored, nil
}

// ReviewInputsFor returns the project's inputs cut to limit, and records the call.
func (f *fakeCore) ReviewInputsFor(_ context.Context, project string, limit int) (*core.ReviewInputs, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.read = append(f.read, project)
	f.limits = append(f.limits, limit)
	all := f.inputs[project]
	if len(all) > limit {
		all = all[:limit]
	}
	return &core.ReviewInputs{Inputs: append([]core.ReviewInput(nil), all...), DirectiveCapOmitted: f.capOmitted}, nil
}

// ReviewDecisionHistory returns the project's history, and records the call.
func (f *fakeCore) ReviewDecisionHistory(_ context.Context, project string) ([]core.ReviewDecision, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.histReads = append(f.histReads, project)
	return f.history[project], f.histErr
}

// ReviewRecommend records the suggestion, or refuses it when the test says so.
func (f *fakeCore) ReviewRecommend(_ context.Context, project string, e core.ReviewEntry, hash, model string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.failWrite[e.LearningID] {
		return core.Refused("the test refuses learning %d", e.LearningID)
	}
	f.models = append(f.models, model)
	f.recs = append(f.recs, recorded{project, e, hash})
	return nil
}

// ReviewDirectiveInputs returns the reach's directive inputs (a copy, so the run cannot change the test's), and
// records the call.
func (f *fakeCore) ReviewDirectiveInputs(_ context.Context, project string) (*core.ReviewDirectiveInputs, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.dirReads = append(f.dirReads, project)
	if f.dirErr != nil {
		return nil, f.dirErr
	}
	in, ok := f.dirInputs[project]
	if !ok {
		return &core.ReviewDirectiveInputs{InForce: []core.ReviewDirectiveDoc{}}, nil
	}
	cp := *in
	cp.Due = append([]core.ReviewDirectiveDue(nil), in.Due...)
	return &cp, nil
}

// ReviewDirectiveRecommend records the suggestion, or refuses it when the test says so.
func (f *fakeCore) ReviewDirectiveRecommend(_ context.Context, project string, e core.ReviewDirectiveEntry, hash, model string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.dirFailWrite[e.Code] {
		return core.Refused("the test refuses directive %s", e.Code)
	}
	f.dirRecs = append(f.dirRecs, recordedDirective{project, e, hash, model})
	return nil
}

// ReviewDirectiveRecordFailures records the call, or fails it when the test says so.
func (f *fakeCore) ReviewDirectiveRecordFailures(_ context.Context, codes []string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.dirFailures = append(f.dirFailures, append([]string(nil), codes...))
	return f.dirFailuresErr
}

// ReviewPropose records the proposal, or says it is covered or refuses it when the test says so. The covered and
// refused proposals are told by their title.
func (f *fakeCore) ReviewPropose(_ context.Context, project string, p core.ReviewProposal) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.refuseProposal[p.Title] {
		return false, core.Refused("the test refuses proposal %s", p.Title)
	}
	if f.coveredProposal[p.Title] {
		return true, nil
	}
	f.props = append(f.props, proposed{project, p})
	return false, nil
}

// ReviewRecordFailures records the call.
func (f *fakeCore) ReviewRecordFailures(_ context.Context, ids []int64) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.failures = append(f.failures, append([]int64(nil), ids...))
	return f.failuresErr
}

// addSpend returns a plus b.
func addSpend(a, b core.ReviewSpend) core.ReviewSpend {
	return core.ReviewSpend{
		InputTokens: a.InputTokens + b.InputTokens, OutputTokens: a.OutputTokens + b.OutputTokens,
		CostNano: a.CostNano + b.CostNano, UnpricedTokens: a.UnpricedTokens + b.UnpricedTokens,
	}
}

// ReviewSpendTotals returns the test's totals plus what has been reserved and settled.
func (f *fakeCore) ReviewSpendTotals(context.Context) (core.ReviewSpend, core.ReviewSpend, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return addSpend(f.day, f.ledger), addSpend(f.month, f.ledger), nil
}

// fakeDay is the UTC day the fake's reservations are made on.
const fakeDay = "2026-12-30"

// ReviewSpendReserve records the reservation in the ledger.
func (f *fakeCore) ReviewSpendReserve(_ context.Context, s core.ReviewSpend) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.reserves = append(f.reserves, s)
	if f.reserveFn != nil {
		if err := f.reserveFn(len(f.reserves)); err != nil {
			return "", err
		}
	}
	f.ledger = addSpend(f.ledger, s)
	return fakeDay, nil
}

// ReviewSpendSettle replaces the reservation by the actual figures in the ledger.
func (f *fakeCore) ReviewSpendSettle(_ context.Context, day string, reserved, actual core.ReviewSpend) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.settles = append(f.settles, settleCall{day, reserved, actual})
	f.ledger = addSpend(f.ledger, core.ReviewSpend{
		InputTokens: actual.InputTokens - reserved.InputTokens, OutputTokens: actual.OutputTokens - reserved.OutputTokens,
		CostNano: actual.CostNano - reserved.CostNano, UnpricedTokens: actual.UnpricedTokens - reserved.UnpricedTokens,
	})
	return nil
}

// ReviewModelPrice returns the test's price.
func (f *fakeCore) ReviewModelPrice(context.Context, string) (core.ReviewPrice, bool, error) {
	return f.price, f.priced, nil
}

// fakeProvider is a review.Provider that makes no network call. reply says what each call returns, given the
// number of the call (1 for the first) and the request.
type fakeProvider struct {
	mu    sync.Mutex
	calls int
	reqs  []review.Request
	reply func(n int, req review.Request) (review.Response, error)
}

// Review records the request and answers as reply says.
func (p *fakeProvider) Review(_ context.Context, req review.Request) (review.Response, error) {
	p.mu.Lock()
	p.calls++
	n := p.calls
	p.reqs = append(p.reqs, req)
	p.mu.Unlock()
	return p.reply(n, req)
}

// nopDoer is an outbound.Doer that is never used: the fake provider makes the calls.
type nopDoer struct{}

// Do fails the test that reaches it by returning an error.
func (nopDoer) Do(context.Context, outbound.Request) (*outbound.Response, error) {
	return nil, errors.New("nopDoer was called")
}

// hashOf gives learning id a stored-hash-shaped input hash.
func hashOf(id int64) string { return fmt.Sprintf("%064x", id) }

// inputsFor makes one ReviewInput for each id.
func inputsFor(ids ...int64) []core.ReviewInput {
	var out []core.ReviewInput
	for _, id := range ids {
		out = append(out, core.ReviewInput{
			Learning:   core.ReviewLearning{ID: id, Kind: core.LearningFinding, Title: fmt.Sprintf("learning %d", id), Body: "body"},
			Directives: []core.ReviewDirective{{Code: "D-0001", Scope: core.ScopeGlobal, Title: "t", Rule: "r"}},
			Similar:    []core.ReviewSimilar{},
			Hash:       hashOf(id),
			Evidence:   core.ReviewEvidence{Directives: []string{"D-0001"}},
		})
	}
	return out
}

// goodSettings are settings that let a run go ahead against an anthropic-style provider with a key: three
// projects ticked, a model named, roomy limits.
func goodSettings(projects ...string) core.ReviewSettings {
	return core.ReviewSettings{
		Provider: addons.ProviderAnthropic, BaseURL: "https://api.anthropic.com", Model: "a-model", EveryHours: 24, Every: 24 * time.Hour,
		Projects: projects, LearningsPerRun: 50, ProposalsPerRun: 3, TokensPerRun: 200000, CostDayCents: 100, CostMonthCents: 1000,
	}
}

// acceptAll is a reply that gives every learning of the request an accept entry.
func acceptAll(_ int, req review.Request) (review.Response, error) {
	var doc promptDoc
	if err := json.Unmarshal([]byte(req.Input), &doc); err != nil {
		return review.Response{}, err
	}
	var entries []map[string]any
	for _, l := range doc.Learnings {
		entries = append(entries, map[string]any{
			"learning_id": l.Learning.ID, "verdict": "accept", "reason": "one fact, still true",
			"cites": map[string]any{"directives": []string{}, "learnings": []int64{}, "tasks": []string{}},
		})
	}
	b, _ := json.Marshal(map[string]any{"entries": entries})
	return review.Response{Text: string(b), InputTokens: 1000, OutputTokens: 100}, nil
}

// rig is a Runner over a fake Core and a fake Provider.
type rig struct {
	t    *testing.T
	fc   *fakeCore
	prov *fakeProvider
	run  *Runner
	// provKey is the key the provider was built with.
	provKey string
	built   int
}

// newRig makes a rig whose provider answers with reply (acceptAll when nil), with the key stored.
func newRig(t *testing.T, s core.ReviewSettings, inputs map[string][]core.ReviewInput, reply func(int, review.Request) (review.Response, error)) *rig {
	t.Helper()
	if reply == nil {
		reply = acceptAll
	}
	r := &rig{t: t, fc: &fakeCore{settings: s, inputs: inputs, key: "the-provider-key-1234", keyStored: true}, prov: &fakeProvider{reply: reply}}
	r.run = &Runner{
		Core:    r.fc,
		NewDoer: func([]netip.Prefix) (outbound.Doer, error) { return nopDoer{}, nil },
		NewProvider: func(_ core.ReviewSettings, key string, _ outbound.Doer) (review.Provider, error) {
			r.built++
			r.provKey = key
			return r.prov, nil
		},
	}
	return r
}

// do runs the job with a Reporter in its context and returns its error and the detail it reported.
func (r *rig) do() (error, Detail) {
	r.t.Helper()
	ctx, rep := addons.WithReporter(context.Background())
	err := r.run.Run(ctx)
	var d Detail
	if jerr := json.Unmarshal([]byte(rep.Detail()), &d); jerr != nil {
		r.t.Fatalf("the reported detail is not a Detail: %v: %s", jerr, rep.Detail())
	}
	return err, d
}

// TestRunGivesEveryLearningOfEveryTickedProjectOneSuggestion: three ticked projects, two learnings each, a fake
// provider that answers well: one call for each project, six suggestions written as the review with the hash
// of the input each was made from, and the run row says so. This is the exit check's run over three projects;
// the Core a run holds has no call that changes a status.
func TestRunGivesEveryLearningOfEveryTickedProjectOneSuggestion(t *testing.T) {
	r := newRig(t, goodSettings("alpha", "beta", "gamma"), map[string][]core.ReviewInput{
		"alpha": inputsFor(1, 2), "beta": inputsFor(3, 4), "gamma": inputsFor(5, 6),
	}, nil)
	err, d := r.do()
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if r.prov.calls != 3 || len(r.fc.recs) != 6 {
		t.Fatalf("%d calls and %d suggestions, want 3 and 6", r.prov.calls, len(r.fc.recs))
	}
	for _, rec := range r.fc.recs {
		wantProject := map[int64]string{1: "alpha", 2: "alpha", 3: "beta", 4: "beta", 5: "gamma", 6: "gamma"}[rec.entry.LearningID]
		if rec.project != wantProject || rec.hash != hashOf(rec.entry.LearningID) || rec.entry.Verdict != core.SuggestAccept {
			t.Errorf("suggestion %+v: want project %s, the learning's own hash and an accept", rec, wantProject)
		}
	}
	if d.Projects != 3 || d.Calls != 3 || d.Learnings != 6 || d.Suggestions != 6 || d.RefusedReplies != 0 || d.Stopped != "" ||
		d.InputTokens != 3000 || d.OutputTokens != 300 || d.CostLimits != "token_limit_only" {
		t.Errorf("detail = %+v", d)
	}
	if r.provKey != "the-provider-key-1234" {
		t.Error("the provider was not built with the stored key")
	}
	if len(r.fc.failures) != 0 {
		t.Errorf("failures recorded for a good run: %v", r.fc.failures)
	}
	// Each suggestion carries the model setting the call was made with.
	if len(r.fc.models) != 6 {
		t.Fatalf("%d models recorded, want 6", len(r.fc.models))
	}
	for _, m := range r.fc.models {
		if m != "a-model" {
			t.Errorf("a suggestion was written with the model %q, want the setting's a-model", m)
		}
	}
}

// TestRunReadsOnlyTheProjectsTicked: a project that is not in the settings is never asked for, so its
// learnings are never read, and none is sent.
func TestRunReadsOnlyTheProjectsTicked(t *testing.T) {
	r := newRig(t, goodSettings("alpha"), map[string][]core.ReviewInput{"alpha": inputsFor(1), "beta": inputsFor(2), "gamma": inputsFor(3)}, nil)
	if err, _ := r.do(); err != nil {
		t.Fatal(err)
	}
	if len(r.fc.read) != 1 || r.fc.read[0] != "alpha" {
		t.Errorf("projects read = %v, want only alpha", r.fc.read)
	}
	for _, req := range r.prov.reqs {
		if strings.Contains(req.Input, "learning 2") || strings.Contains(req.Input, "learning 3") {
			t.Error("a learning of a project that is not ticked was sent")
		}
	}
}

// TestRunWithTheAddonOffMakesNoCall: with the add-on off, the run reads nothing, builds no client and sends
// nothing, and says why in its row; it is not a failure.
func TestRunWithTheAddonOffMakesNoCall(t *testing.T) {
	r := newRig(t, goodSettings("alpha"), map[string][]core.ReviewInput{"alpha": inputsFor(1)}, nil)
	r.fc.activeFn = func(int) bool { return false }
	err, d := r.do()
	if err != nil {
		t.Fatalf("an add-on that is off is not a failed run: %v", err)
	}
	if r.prov.calls != 0 || r.built != 0 || len(r.fc.read) != 0 || d.Stopped != stopOff || d.Calls != 0 {
		t.Errorf("calls %d, clients built %d, projects read %v, detail %+v; want none and the stop %q", r.prov.calls, r.built, r.fc.read, d, stopOff)
	}
}

// TestRunSwitchedOffMidRunMakesNoFurtherCall: the add-on is on at the start and for the first call, and off
// after it: the second project is read but not sent, and the run ends without an error.
func TestRunSwitchedOffMidRunMakesNoFurtherCall(t *testing.T) {
	r := newRig(t, goodSettings("alpha", "beta", "gamma"), map[string][]core.ReviewInput{
		"alpha": inputsFor(1), "beta": inputsFor(2), "gamma": inputsFor(3),
	}, nil)
	// The run asks once at its start and once before each call: on for the first two, then off.
	r.fc.activeFn = func(n int) bool { return n <= 2 }
	err, d := r.do()
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if r.prov.calls != 1 || d.Calls != 1 || d.Suggestions != 1 || d.Stopped != stopOff {
		t.Errorf("calls %d, detail %+v; want one call, one suggestion and the stop %q", r.prov.calls, d, stopOff)
	}
}

// TestRunRefusedReplyWritesNothingAndHoldsTheLearningsBack: a reply that is not JSON, one that cites or names
// what was not given, one the provider refused and one cut off each write nothing, record a failure for every
// learning they covered, and are counted; the spend of the ones the provider answered is counted too.
func TestRunRefusedReplyWritesNothingAndHoldsTheLearningsBack(t *testing.T) {
	for _, c := range []struct {
		name      string
		resp      review.Response
		err       error
		wantSpend bool
	}{
		{"not JSON", review.Response{Text: "I cannot do that.", InputTokens: 100, OutputTokens: 5}, nil, true},
		{"an unknown learning", review.Response{Text: `{"entries":[{"learning_id":77,"verdict":"accept","reason":"r","cites":{"directives":[],"learnings":[],"tasks":[]}}]}`, InputTokens: 100, OutputTokens: 5}, nil, true},
		{"a cite that was not given", review.Response{Text: `{"entries":[{"learning_id":1,"verdict":"accept","reason":"r","cites":{"directives":["D-0999"],"learnings":[],"tasks":[]}},{"learning_id":2,"verdict":"accept","reason":"r","cites":{"directives":[],"learnings":[],"tasks":[]}}]}`, InputTokens: 100, OutputTokens: 5}, nil, true},
		{"an extra field, as a proposal would be", review.Response{Text: `{"entries":[],"proposals":[{"title":"t"}]}`, InputTokens: 100, OutputTokens: 5}, nil, true},
		{"refused by the provider", review.Response{InputTokens: 100, OutputTokens: 5}, review.ErrRefused, true},
		{"cut off", review.Response{InputTokens: 100, OutputTokens: 5}, review.ErrTruncated, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			r := newRig(t, goodSettings("alpha"), map[string][]core.ReviewInput{"alpha": inputsFor(1, 2)},
				func(int, review.Request) (review.Response, error) { return c.resp, c.err })
			err, d := r.do()
			if err != nil {
				t.Fatalf("a refused reply is not a failed run: %v", err)
			}
			if len(r.fc.recs) != 0 || d.Suggestions != 0 || d.RefusedReplies != 1 {
				t.Errorf("suggestions written %d, detail %+v; want none and one refused reply", len(r.fc.recs), d)
			}
			if len(r.fc.failures) != 1 || len(r.fc.failures[0]) != 2 {
				t.Errorf("failures = %v, want one call holding both learnings back", r.fc.failures)
			}
			if c.wantSpend && (len(r.fc.settles) != 1 || r.fc.ledger.InputTokens != 100 || r.fc.ledger.OutputTokens != 5) {
				t.Errorf("spend = %+v after %d settles, want the 100 input and 5 output tokens of the call, settled", r.fc.ledger, len(r.fc.settles))
			}
		})
	}
}

// TestRunLeavesOutLearningsAValidReplyDidNotAnswer: a valid reply that covers one of two learnings writes
// that one and holds the other back, and says how many it left out.
func TestRunLeavesOutLearningsAValidReplyDidNotAnswer(t *testing.T) {
	r := newRig(t, goodSettings("alpha"), map[string][]core.ReviewInput{"alpha": inputsFor(1, 2)},
		func(n int, req review.Request) (review.Response, error) {
			text := `{"entries":[{"learning_id":2,"verdict":"defer","reason":"later","cites":{"directives":[],"learnings":[],"tasks":[]}}]}`
			return review.Response{Text: text, InputTokens: 10, OutputTokens: 5}, nil
		})
	err, d := r.do()
	if err != nil || len(r.fc.recs) != 1 || r.fc.recs[0].entry.LearningID != 2 || d.Missing != 1 || d.Suggestions != 1 {
		t.Fatalf("err %v, suggestions %+v, detail %+v; want learning 2 written and one missing", err, r.fc.recs, d)
	}
	if len(r.fc.failures) != 1 || len(r.fc.failures[0]) != 1 || r.fc.failures[0][0] != 1 {
		t.Errorf("failures = %v, want learning 1 held back", r.fc.failures)
	}
}

// TestRunCountsASuggestionCoreRefusedAsAFailure: when core refuses to write one suggestion, the run counts it,
// holds that learning back and writes the others.
func TestRunCountsASuggestionCoreRefusedAsAFailure(t *testing.T) {
	r := newRig(t, goodSettings("alpha"), map[string][]core.ReviewInput{"alpha": inputsFor(1, 2)}, nil)
	r.fc.failWrite = map[int64]bool{1: true}
	err, d := r.do()
	if err != nil || len(r.fc.recs) != 1 || r.fc.recs[0].entry.LearningID != 2 || d.WriteErrors != 1 || d.Suggestions != 1 {
		t.Fatalf("err %v, suggestions %+v, detail %+v", err, r.fc.recs, d)
	}
	if len(r.fc.failures) != 1 || r.fc.failures[0][0] != 1 {
		t.Errorf("failures = %v, want learning 1", r.fc.failures)
	}
}

// TestRunBatchSizeFollowsTheSetting: the learnings-per-run setting is what each project is asked for, less what
// earlier projects used, and the run stops asking when it is used up.
func TestRunBatchSizeFollowsTheSetting(t *testing.T) {
	s := goodSettings("alpha", "beta", "gamma")
	s.LearningsPerRun = 5
	r := newRig(t, s, map[string][]core.ReviewInput{
		"alpha": inputsFor(1, 2, 3), "beta": inputsFor(4, 5, 6, 7), "gamma": inputsFor(8),
	}, nil)
	err, d := r.do()
	if err != nil {
		t.Fatal(err)
	}
	if fmt := r.fc.limits; len(fmt) != 2 || fmt[0] != 5 || fmt[1] != 2 {
		t.Errorf("limits asked for = %v, want [5 2]: gamma is never read once the 5 are used", fmt)
	}
	if d.Learnings != 5 || d.Suggestions != 5 || d.Projects != 2 {
		t.Errorf("detail = %+v, want 5 learnings over 2 projects", d)
	}
}

// TestRunStopsBeforeTheTokenLimit: a limit that cannot hold even one learning stops the run before any call; a
// limit that holds the first call but not the second sends the first and stops, with its suggestions kept.
func TestRunStopsBeforeTheTokenLimit(t *testing.T) {
	t.Run("not even one call", func(t *testing.T) {
		s := goodSettings("alpha")
		s.TokensPerRun = 1000 // below the setting's Min now; a value saved earlier is read as saved and stops the run cleanly
		big := inputsFor(1)
		big[0].Learning.Body = strings.Repeat("a long body ", 400)
		r := newRig(t, s, map[string][]core.ReviewInput{"alpha": big}, nil)
		err, d := r.do()
		if err != nil || r.prov.calls != 0 || d.Stopped != stopTokens {
			t.Errorf("err %v, calls %d, detail %+v; want no call and the stop %q", err, r.prov.calls, d, stopTokens)
		}
	})
	t.Run("the second call does not fit", func(t *testing.T) {
		s := goodSettings("alpha", "beta")
		// The estimate counts a byte as a token (and the system text is some 2 KB of bytes), so the limit is
		// well above what the provider will report for the first call.
		s.TokensPerRun = 8000
		r := newRig(t, s, map[string][]core.ReviewInput{"alpha": inputsFor(1), "beta": inputsFor(2)},
			func(n int, req review.Request) (review.Response, error) {
				resp, err := acceptAll(n, req)
				resp.InputTokens, resp.OutputTokens = 6000, 200 // the first call uses most of the run's tokens
				return resp, err
			})
		err, d := r.do()
		if err != nil || r.prov.calls != 1 || len(r.fc.recs) != 1 || d.Stopped != stopTokens || d.InputTokens != 6000 {
			t.Errorf("err %v, calls %d, suggestions %d, detail %+v; want one call kept and the stop %q", err, r.prov.calls, len(r.fc.recs), d, stopTokens)
		}
	})
	t.Run("the reply is given only what is left", func(t *testing.T) {
		s := goodSettings("alpha")
		s.TokensPerRun = 8000
		r := newRig(t, s, map[string][]core.ReviewInput{"alpha": inputsFor(1)}, nil)
		if err, _ := r.do(); err != nil {
			t.Fatal(err)
		}
		if got := r.prov.reqs[0].MaxReplyTokens; got <= 0 || got > 8000 {
			t.Errorf("MaxReplyTokens = %d, want above 0 and no more than the 8000 of the run", got)
		}
	})
	t.Run("a batch is cut to fit", func(t *testing.T) {
		s := goodSettings("alpha")
		s.TokensPerRun = 7800 // a rule for the decision history took some 750 bytes of the system text: it was 7000
		in := inputsFor(1, 2, 3, 4, 5, 6)
		for i := range in {
			in[i].Learning.Body = strings.Repeat("some text ", 100)
		}
		r := newRig(t, s, map[string][]core.ReviewInput{"alpha": in}, nil)
		err, d := r.do()
		if err != nil || d.Calls != 1 || d.Learnings < 1 || d.Learnings >= 6 {
			t.Errorf("err %v, detail %+v; want one call with fewer than the 6 learnings", err, d)
		}
	})
}

// TestTokensPerRunMinimumHoldsOneCall: the least the Tokens per run setting allows is enough for one call with one
// learning. The smallest worst-case reservation of a call is the system text (the rubric included) and the user
// text, one token a byte each, plus framingTokens, plus the room a reply to one learning is given (replyNeed(1),
// which is also the reply limit the run sends when the run's limit is that tight). The test logs the figure and
// fails when the setting's Min is below it, or when a run at Min makes no call.
func TestTokensPerRunMinimumHoldsOneCall(t *testing.T) {
	var floor int64
	for _, s := range addons.AIReview().Settings {
		if s.Key == addons.SettingTokensPerRun {
			floor = int64(s.Min)
		}
	}
	for name, mutate := range map[string]func(*core.ReviewInput){
		"the test fixture": func(*core.ReviewInput) {},
		"no directive":     func(i *core.ReviewInput) { i.Directives = nil },
	} {
		in := &core.ReviewInputs{Inputs: inputsFor(1)}
		mutate(&in.Inputs[0])
		p, stop := (&Runner{}).fit(&state{tokensLeft: 1 << 40}, goodSettings("alpha"), core.ReviewPrice{}, false, in, nil)
		if stop != "" || p.n != 1 {
			t.Fatalf("%s: fit stopped (%q) or sent %d learnings", name, stop, p.n)
		}
		sys, _ := review.Prompt(review.NewRequest(""))
		need := p.estimate + replyNeed(1)
		t.Logf("%s: system %d bytes + framing %d + user %d bytes + reply %d = %d tokens reserved at the least; Min is %d",
			name, len(sys), framingTokens, len(p.input), replyNeed(1), need, floor)
		if need > floor {
			t.Errorf("%s: one call needs %d tokens and the setting's Min is %d", name, need, floor)
		}
	}
	s := goodSettings("alpha")
	s.TokensPerRun = int(floor)
	in := inputsFor(1)
	in[0].Directives = nil
	r := newRig(t, s, map[string][]core.ReviewInput{"alpha": in}, nil)
	if err, d := r.do(); err != nil || r.prov.calls != 1 || d.Stopped != "" {
		t.Errorf("a run at the setting's Min: err %v, calls %d, detail %+v; want one call and no stop", err, r.prov.calls, d)
	}
}

// fitByEncodingEach is the first form of fit, kept as the reference: it encodes the first n inputs afresh for
// each n from the top down, so it is exact and O(n squared) in bytes. fit must choose what this chooses.
func fitByEncodingEach(r *Runner, st *state, s core.ReviewSettings, price core.ReviewPrice, priced bool, in *core.ReviewInputs, hist []promptDecision) (plan, string) {
	var refusedBy string
	for n := len(in.Inputs); n >= 1; n-- {
		text, err := buildInput(in, n, hist)
		if err != nil {
			return plan{}, stopTokens
		}
		sys, _ := review.Prompt(review.NewRequest(text))
		est := estimateTokens(sys) + framingTokens + estimateTokens(text)
		need := replyNeed(n)
		if est+need > st.tokensLeft {
			refusedBy = stopTokens
			continue
		}
		maxReply := min(replyTokenCap, st.tokensLeft-est)
		worst := int64(0)
		if priced {
			worst = est*price.InputNano + maxReply*price.OutputNano
			if dayLeft := int64(s.CostDayCents)*nanoPerCent - st.day.CostNano - st.costNano; worst > dayLeft {
				refusedBy = stopDayCost
				continue
			}
			if monthLeft := int64(s.CostMonthCents)*nanoPerCent - st.month.CostNano - st.costNano; worst > monthLeft {
				refusedBy = stopMonthCost
				continue
			}
		}
		return plan{n: n, keep: len(hist), input: text, maxReply: maxReply, estimate: est, worstNano: worst}, ""
	}
	return plan{}, refusedBy
}

// TestFitChoosesWhatEncodingEachBatchChoosesAndEncodesLess: over a batch of 600 learnings of uneven size, with
// directives, similar learnings and a close record, under token limits tight enough to drop most of them and
// under cost limits (an unpriced model, an output price above the input price and one below), fit chooses the
// same n, text, reply limit and worst case as the reference that encodes every prefix afresh; and the lengths it
// works from are the length of the text buildInput gives, for every n.
func TestFitChoosesWhatEncodingEachBatchChoosesAndEncodesLess(t *testing.T) {
	in := &core.ReviewInputs{DirectiveCapOmitted: 3}
	for i := int64(1); i <= 600; i++ {
		x := inputsFor(i)[0]
		x.Learning.Body = strings.Repeat("a fact about the code, ", int(i%17)+1)
		x.Learning.Title = fmt.Sprintf("title %d with \"quotes\" and <angle> & more", i)
		x.Similar = []core.ReviewSimilar{}
		if i%5 == 0 {
			x.Omitted = int(i % 4)
		}
		in.Inputs = append(in.Inputs, x)
	}
	// A history with a note that needs escaping is part of every length.
	hist := historyOf([]core.ReviewDecision{{LearningID: 7, Verdict: core.SuggestAccept, Decision: core.LearningRejected, Rejected: true, Overridden: true, Note: "too \"narrow\" <b> & more", At: time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)}})
	lens, err := inputLengths(in, hist)
	if err != nil {
		t.Fatal(err)
	}
	for n := 1; n <= len(in.Inputs); n++ {
		text, err := buildInput(in, n, hist)
		if err != nil || lens[n] != len(text) {
			t.Fatalf("n=%d: length %d, buildInput gives %d (%v)", n, lens[n], len(text), err)
		}
	}

	r := &Runner{}
	for _, c := range []struct {
		name   string
		left   int64
		priced bool
		price  core.ReviewPrice
		day    int // cents a day
	}{
		{"unpriced, 20000 tokens", 20000, false, core.ReviewPrice{}, 0},
		{"unpriced, 60000 tokens", 60000, false, core.ReviewPrice{}, 0},
		{"unpriced, room for all", 5_000_000, false, core.ReviewPrice{}, 0},
		{"unpriced, too tight for one", 900, false, core.ReviewPrice{}, 0},
		{"output dearer than input, cost drops most", 200000, true, core.ReviewPrice{InputNano: 3000, OutputNano: 15000}, 28},
		{"output dearer than input, cost drops some", 200000, true, core.ReviewPrice{InputNano: 3000, OutputNano: 15000}, 30},
		{"output dearer than input, token and cost", 30000, true, core.ReviewPrice{InputNano: 3000, OutputNano: 15000}, 20},
		{"output cheaper than input", 200000, true, core.ReviewPrice{InputNano: 15000, OutputNano: 3000}, 10},
	} {
		t.Run(c.name, func(t *testing.T) {
			s := goodSettings("alpha")
			s.CostDayCents, s.CostMonthCents = c.day, 100000
			st := &state{tokensLeft: c.left}
			got, gotStop := r.fit(st, s, c.price, c.priced, in, hist)
			want, wantStop := fitByEncodingEach(r, st, s, c.price, c.priced, in, hist)
			if got != want || gotStop != wantStop {
				t.Errorf("fit chose n=%d (stop %q), the reference n=%d (stop %q); the plans differ: %+v vs %+v", got.n, gotStop, want.n, wantStop, got, want)
			}
			if wantStop == "" && want.n >= len(in.Inputs) && c.left < 5_000_000 {
				t.Errorf("the case drops nothing (n=%d), so it does not test the dropping", want.n)
			}
		})
	}
}

// TestRunCostLimitsForAPricedModel: a model with a price is held to the cost per day and per month: a call whose
// worst case would pass the day's limit, or the month's, is not made, the cost of a call that is made is counted
// at the price, and the day and the month already spent count against the limit.
func TestRunCostLimitsForAPricedModel(t *testing.T) {
	price := core.ReviewPrice{InputNano: 3000, OutputNano: 15000} // $3 and $15 per million tokens
	one := map[string][]core.ReviewInput{"alpha": inputsFor(1)}

	t.Run("a call within the limits is made and priced", func(t *testing.T) {
		r := newRig(t, goodSettings("alpha"), one, nil)
		r.fc.price, r.fc.priced = price, true
		err, d := r.do()
		wantCost := int64(1000*3000 + 100*15000)
		if err != nil || d.Calls != 1 || d.CostNano != wantCost || d.CostLimits != "priced" {
			t.Fatalf("err %v, detail %+v; want a priced call costing %d", err, d, wantCost)
		}
		if r.fc.ledger.CostNano != wantCost || r.fc.ledger.UnpricedTokens != 0 {
			t.Errorf("spend = %+v, want the cost counted and no unpriced tokens", r.fc.ledger)
		}
	})
	t.Run("the day's limit", func(t *testing.T) {
		s := goodSettings("alpha")
		s.CostDayCents = 1 // one cent: 10,000,000 nano
		r := newRig(t, s, one, nil)
		r.fc.price, r.fc.priced = price, true
		err, d := r.do()
		if err != nil || r.prov.calls != 0 || d.Stopped != stopDayCost {
			t.Errorf("err %v, calls %d, detail %+v; want no call and the stop %q", err, r.prov.calls, d, stopDayCost)
		}
	})
	t.Run("what the day has already spent counts", func(t *testing.T) {
		s := goodSettings("alpha") // 100 cents a day: 1,000,000,000 nano
		r := newRig(t, s, one, nil)
		r.fc.price, r.fc.priced = price, true
		r.fc.day = core.ReviewSpend{CostNano: 999_000_000}
		err, d := r.do()
		if err != nil || r.prov.calls != 0 || d.Stopped != stopDayCost {
			t.Errorf("err %v, calls %d, detail %+v; want no call and the stop %q", err, r.prov.calls, d, stopDayCost)
		}
	})
	t.Run("the month's limit", func(t *testing.T) {
		s := goodSettings("alpha") // 1000 cents a month: 10,000,000,000 nano
		r := newRig(t, s, one, nil)
		r.fc.price, r.fc.priced = price, true
		r.fc.month = core.ReviewSpend{CostNano: 9_999_000_000}
		err, d := r.do()
		if err != nil || r.prov.calls != 0 || d.Stopped != stopMonthCost {
			t.Errorf("err %v, calls %d, detail %+v; want no call and the stop %q", err, r.prov.calls, d, stopMonthCost)
		}
	})
	t.Run("the first call's cost counts toward the second", func(t *testing.T) {
		s := goodSettings("alpha", "beta")
		s.CostDayCents = 100
		r := newRig(t, s, map[string][]core.ReviewInput{"alpha": inputsFor(1), "beta": inputsFor(2)},
			func(n int, req review.Request) (review.Response, error) {
				resp, err := acceptAll(n, req)
				// At $8 per million input tokens and $15 per million output tokens this call costs
				// $0.815 of the day's dollar, and the next one's worst case is above what is left.
				resp.InputTokens, resp.OutputTokens = 100000, 1000
				return resp, err
			})
		r.fc.price, r.fc.priced = core.ReviewPrice{InputNano: 8000, OutputNano: 15000}, true
		err, d := r.do()
		if err != nil || d.Calls != 1 || d.Stopped != stopDayCost {
			t.Errorf("err %v, detail %+v; want the second call stopped by the day's limit", err, d)
		}
	})
}

// TestRunHoldsAModelWithNoPriceToTheTokenLimitAlone: with no price there is no cost to cap, so the day's and
// month's limits do not stop the run however much is shown as spent; the run row says only the token limit
// held it, and the tokens are recorded as unpriced.
func TestRunHoldsAModelWithNoPriceToTheTokenLimitAlone(t *testing.T) {
	r := newRig(t, goodSettings("alpha"), map[string][]core.ReviewInput{"alpha": inputsFor(1)}, nil)
	r.fc.day = core.ReviewSpend{CostNano: 1 << 50}
	r.fc.month = core.ReviewSpend{CostNano: 1 << 50}
	err, d := r.do()
	if err != nil || d.Calls != 1 || d.CostLimits != "token_limit_only" || d.CostNano != 0 {
		t.Fatalf("err %v, detail %+v; want the call made, unpriced", err, d)
	}
	if r.fc.ledger.UnpricedTokens != 1100 || r.fc.ledger.CostNano != 0 {
		t.Errorf("spend = %+v, want 1100 unpriced tokens and no cost", r.fc.ledger)
	}
}

// TestTheReservationBoundsTheWorstTokenizerOnNonASCIIText: for CJK, emoji and mixed text, where a third of a
// byte is far below the true count of tokens, a provider that reports the worst a tokenizer can do (one token
// for each byte of the system and user text, plus the framing margin, and a reply as long as the limit it was
// given) settles to no more than the reservation: the settle never records more than was reserved, so one call
// cannot pass a cost limit because of the estimate.
func TestTheReservationBoundsTheWorstTokenizerOnNonASCIIText(t *testing.T) {
	price := core.ReviewPrice{InputNano: 3000, OutputNano: 15000}
	for name, body := range map[string]string{
		"CJK":   strings.Repeat("日本語のテキストと中文的文本", 80),
		"emoji": strings.Repeat("😀🎉🚀🧪", 350),
		"mixed": strings.Repeat("ok 日本 😀 ", 120),
	} {
		t.Run(name, func(t *testing.T) {
			in := inputsFor(1)
			in[0].Learning.Body = body
			var reported int
			r := newRig(t, goodSettings("alpha"), map[string][]core.ReviewInput{"alpha": in},
				func(n int, req review.Request) (review.Response, error) {
					resp, err := acceptAll(n, req)
					sys, _ := review.Prompt(req)
					reported = len(sys) + len(req.Input) + framingTokens
					resp.InputTokens, resp.OutputTokens = reported, req.MaxReplyTokens
					return resp, err
				})
			r.fc.price, r.fc.priced = price, true
			if err, d := r.do(); err != nil || d.Calls != 1 {
				t.Fatalf("err %v, detail %+v; want one call", err, d)
			}
			if len(r.fc.reserves) != 1 || len(r.fc.settles) != 1 {
				t.Fatalf("reserves %+v, settles %+v; want one of each", r.fc.reserves, r.fc.settles)
			}
			resv, got := r.fc.reserves[0], r.fc.ledger
			if int64(reported) > resv.InputTokens || got.InputTokens > resv.InputTokens || got.OutputTokens > resv.OutputTokens || got.CostNano > resv.CostNano {
				t.Errorf("a tokenizer that spends a token on every byte reported %d input tokens; the reservation %+v is below what was settled, %+v", reported, resv, got)
			}
		})
	}
}

// TestRunCountsAnEstimateWhenTheProviderReportsNoTokens: a local server that reports no counts is held to the
// token limit by an estimate, and its reservation, the worst case, stays in the spend and is never settled.
func TestRunCountsAnEstimateWhenTheProviderReportsNoTokens(t *testing.T) {
	r := newRig(t, goodSettings("alpha"), map[string][]core.ReviewInput{"alpha": inputsFor(1)},
		func(n int, req review.Request) (review.Response, error) {
			resp, err := acceptAll(n, req)
			resp.InputTokens, resp.OutputTokens = 0, 0
			return resp, err
		})
	err, d := r.do()
	if err != nil || d.InputTokens == 0 || d.OutputTokens == 0 {
		t.Fatalf("err %v, detail %+v; want estimated counts in the run", err, d)
	}
	if len(r.fc.reserves) != 1 || len(r.fc.settles) != 0 || r.fc.ledger != r.fc.reserves[0] {
		t.Errorf("reserves %+v, settles %+v, spend %+v; want the one reservation kept as the spend", r.fc.reserves, r.fc.settles, r.fc.ledger)
	}
}

// reservedWorstCase is the reservation a call to an unpriced or priced model makes, rebuilt from the request the
// provider got: the input estimate of its system and user text, and the reply limit it was given.
func reservedWorstCase(req review.Request, priced bool, price core.ReviewPrice) core.ReviewSpend {
	sys, _ := review.Prompt(req)
	est := estimateTokens(sys) + framingTokens + estimateTokens(req.Input)
	out := int64(req.MaxReplyTokens)
	s := core.ReviewSpend{InputTokens: est, OutputTokens: out}
	if priced {
		s.CostNano = est*price.InputNano + out*price.OutputNano
	} else {
		s.UnpricedTokens = est + out
	}
	return s
}

// TestRunReservesTheWorstCaseBeforeTheCallAndKeepsItWhenNoCountsReturn: before the request leaves the spend
// already holds the call's worst case (the input estimate and the whole reply limit, priced or as unpriced
// tokens); a call that returns no counts by any road (no usage, a timeout, a cancel, a reply over the size
// limit, an envelope that is not the documented one) leaves that worst case in the spend and settles nothing;
// and a call whose counts return replaces it with them.
func TestRunReservesTheWorstCaseBeforeTheCallAndKeepsItWhenNoCountsReturn(t *testing.T) {
	price := core.ReviewPrice{InputNano: 3000, OutputNano: 15000}
	for _, priced := range []bool{false, true} {
		for _, c := range []struct {
			name string
			resp review.Response
			err  error
			// keeps says the reservation stays as the spend; otherwise the counts replace it.
			keeps bool
		}{
			{"no usage in a good reply", review.Response{Text: `{"entries":[]}`}, nil, true},
			{"a timeout", review.Response{}, fmt.Errorf("%w: slow", outbound.ErrTimeout), true},
			{"a deadline", review.Response{}, context.DeadlineExceeded, true},
			{"a reply too large", review.Response{}, review.ErrReplyTooLarge, true},
			{"an envelope that is not the documented one", review.Response{}, review.ErrBadReply, true},
			{"the counts come back", review.Response{Text: `{"entries":[]}`, InputTokens: 120, OutputTokens: 9}, nil, false},
		} {
			t.Run(fmt.Sprintf("priced=%v/%s", priced, c.name), func(t *testing.T) {
				var r *rig
				var seen core.ReviewSpend
				r = newRig(t, goodSettings("alpha"), map[string][]core.ReviewInput{"alpha": inputsFor(1)},
					func(_ int, req review.Request) (review.Response, error) {
						r.fc.mu.Lock()
						seen = r.fc.ledger // what the spend holds when the request is made
						r.fc.mu.Unlock()
						if want := reservedWorstCase(req, priced, price); seen != want {
							t.Errorf("when the request was made the spend was %+v, want the worst case %+v", seen, want)
						}
						return c.resp, c.err
					})
				r.fc.price, r.fc.priced = price, priced
				_, _ = r.do() // a failing call is the run's error; what matters here is the spend
				if len(r.fc.reserves) != 1 {
					t.Fatalf("%d reservations, want 1", len(r.fc.reserves))
				}
				if c.keeps {
					if len(r.fc.settles) != 0 || r.fc.ledger != seen {
						t.Errorf("settles %+v, spend %+v; want no settle and the worst case %+v kept", r.fc.settles, r.fc.ledger, seen)
					}
					return
				}
				want := core.ReviewSpend{InputTokens: 120, OutputTokens: 9, UnpricedTokens: 129}
				if priced {
					want = core.ReviewSpend{InputTokens: 120, OutputTokens: 9, CostNano: 120*3000 + 9*15000}
				}
				if len(r.fc.settles) != 1 || r.fc.settles[0].day != fakeDay || r.fc.settles[0].reserved != seen || r.fc.ledger != want {
					t.Errorf("settles %+v, spend %+v; want one settle of the reservation, and the counts %+v as the spend", r.fc.settles, r.fc.ledger, want)
				}
			})
		}
	}
}

// TestRunKeepsTheReservationWhenTheRunIsCancelledUnderTheCall: a run cancelled while a call is under way and
// that returns no counts keeps the worst case, and a reported count is still settled although the run's context
// is done (the settle is made on a context that outlives it).
func TestRunKeepsTheReservationWhenTheRunIsCancelledUnderTheCall(t *testing.T) {
	for _, reports := range []bool{false, true} {
		t.Run(fmt.Sprintf("counts=%v", reports), func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			r := newRig(t, goodSettings("alpha"), map[string][]core.ReviewInput{"alpha": inputsFor(1)},
				func(int, review.Request) (review.Response, error) {
					cancel() // the add-on was switched off, or the server is shutting down
					if reports {
						return review.Response{Text: "x", InputTokens: 50, OutputTokens: 2}, ctx.Err()
					}
					return review.Response{}, ctx.Err()
				})
			if err := r.run.Run(ctx); !errors.Is(err, context.Canceled) {
				t.Fatalf("Run = %v, want the cancel", err)
			}
			if reports {
				if len(r.fc.settles) != 1 || r.fc.ledger.InputTokens != 50 || r.fc.ledger.OutputTokens != 2 {
					t.Errorf("settles %+v, spend %+v; want the counts settled", r.fc.settles, r.fc.ledger)
				}
				return
			}
			if len(r.fc.settles) != 0 || len(r.fc.reserves) != 1 || r.fc.ledger != r.fc.reserves[0] {
				t.Errorf("settles %+v, spend %+v; want the worst case kept", r.fc.settles, r.fc.ledger)
			}
		})
	}
}

// TestRunMakesNoCallWhenTheReservationCannotBeWritten: with the spend unwritable the run stops with a fixed
// error before the request, so a call is never made that could not be counted.
func TestRunMakesNoCallWhenTheReservationCannotBeWritten(t *testing.T) {
	r := newRig(t, goodSettings("alpha"), map[string][]core.ReviewInput{"alpha": inputsFor(1)}, nil)
	r.fc.reserveFn = func(int) error { return errors.New("disk full SECRETMARKER") }
	err, d := r.do()
	if !errors.Is(err, errReserve) || r.prov.calls != 0 || d.Calls != 0 {
		t.Errorf("err %v, calls %d, detail %+v; want errReserve and no call", err, r.prov.calls, d)
	}
}

// TestRunsLimitsSeeTheReservedSpendOnTheNextCall: spend that was reserved and never settled (a call with no
// counts, or an earlier run that died) counts against the day's and the month's limit on the next call, in the
// same run and in the next one.
func TestRunsLimitsSeeTheReservedSpendOnTheNextCall(t *testing.T) {
	price := core.ReviewPrice{InputNano: 3000, OutputNano: 15000}
	noCounts := func(n int, req review.Request) (review.Response, error) {
		resp, err := acceptAll(n, req)
		resp.InputTokens, resp.OutputTokens = 0, 0
		return resp, err
	}
	for _, c := range []struct {
		name string
		set  func(*core.ReviewSettings, int64)
		want string
	}{
		{"day", func(s *core.ReviewSettings, worst int64) { s.CostDayCents = int(worst/nanoPerCent) + 1 }, stopDayCost},
		{"month", func(s *core.ReviewSettings, worst int64) {
			s.CostDayCents = 1000
			s.CostMonthCents = int(worst/nanoPerCent) + 1
		}, stopMonthCost},
	} {
		t.Run(c.name+" within one run", func(t *testing.T) {
			// First find what one call reserves, then set the limit just above it: the first call fits, a
			// second would not if the first's reservation counts.
			probe := newRig(t, goodSettings("alpha"), map[string][]core.ReviewInput{"alpha": inputsFor(1)}, noCounts)
			probe.fc.price, probe.fc.priced = price, true
			if err, _ := probe.do(); err != nil {
				t.Fatal(err)
			}
			worst := probe.fc.reserves[0].CostNano
			s := goodSettings("alpha", "beta")
			c.set(&s, worst)
			r := newRig(t, s, map[string][]core.ReviewInput{"alpha": inputsFor(1), "beta": inputsFor(2)}, noCounts)
			r.fc.price, r.fc.priced = price, true
			err, d := r.do()
			if err != nil || d.Calls != 1 || d.Stopped != c.want {
				t.Errorf("err %v, detail %+v; want one call and the stop %q", err, d, c.want)
			}
		})
		t.Run(c.name+" in the next run", func(t *testing.T) {
			probe := newRig(t, goodSettings("alpha"), map[string][]core.ReviewInput{"alpha": inputsFor(1)}, noCounts)
			probe.fc.price, probe.fc.priced = price, true
			if err, _ := probe.do(); err != nil {
				t.Fatal(err)
			}
			worst := probe.fc.reserves[0].CostNano
			s := goodSettings("alpha")
			c.set(&s, worst)
			r := newRig(t, s, map[string][]core.ReviewInput{"alpha": inputsFor(1)}, noCounts)
			r.fc.price, r.fc.priced = price, true
			if err, d := r.do(); err != nil || d.Calls != 1 {
				t.Fatalf("the first run: err %v, detail %+v; want one call", err, d)
			}
			// The reservation the first run left is in the totals the second run reads.
			r.prov.calls = 0
			err, d := r.do()
			if err != nil || r.prov.calls != 0 || d.Stopped != c.want {
				t.Errorf("the next run: err %v, calls %d, detail %+v; want no call and the stop %q", err, r.prov.calls, d, c.want)
			}
		})
	}
}

// TestRunWithNoKeyMakesNoCallUnlessTheServerIsLocal: with no key stored, a run of the default provider URL, a
// named host and a private address outside the allowed ranges ends in a fixed error with no call and no client
// built; a loopback address, localhost and a private address inside an allowed range go ahead without a key.
// With a key stored the key is given to the provider and the run goes ahead anywhere.
func TestRunWithNoKeyMakesNoCallUnlessTheServerIsLocal(t *testing.T) {
	for _, c := range []struct {
		name, url, ranges string
		stored            bool
		wantRun           bool
	}{
		{"the default anthropic URL, no key", "https://api.anthropic.com", "", false, false},
		{"a named host, no key", "https://ollama.lan/v1", "", false, false},
		{"a private address outside the ranges, no key", "http://10.1.2.3:8080", "", false, false},
		{"a private address in another range, no key", "http://192.168.1.5:8080", "10.0.0.0/8", false, false},
		{"loopback, no key", "http://127.0.0.1:11434/v1", "", false, true},
		{"localhost, no key", "http://localhost:11434", "", false, true},
		{"an address inside an allowed range, no key", "http://10.1.2.3:8080", "10.0.0.0/8", false, true},
		{"the default anthropic URL, a key", "https://api.anthropic.com", "", true, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			s := goodSettings("alpha")
			s.BaseURL, s.AllowedRanges = c.url, c.ranges
			r := newRig(t, s, map[string][]core.ReviewInput{"alpha": inputsFor(1)}, nil)
			r.fc.keyStored = c.stored
			if !c.stored {
				r.fc.key = ""
			}
			err, d := r.do()
			if c.wantRun {
				if err != nil || r.prov.calls != 1 || d.Suggestions != 1 {
					t.Errorf("err %v, calls %d, detail %+v; want the run to go ahead", err, r.prov.calls, d)
				}
				if c.stored && r.provKey != "the-provider-key-1234" || !c.stored && r.provKey != "" {
					t.Errorf("the provider was built with key %q", r.provKey)
				}
				return
			}
			if !errors.Is(err, errNoKey) || r.prov.calls != 0 || r.built != 0 || len(r.fc.read) != 0 {
				t.Errorf("err %v, calls %d, clients built %d, projects read %v; want errNoKey and nothing sent or read", err, r.prov.calls, r.built, r.fc.read)
			}
		})
	}
}

// TestRunSetupFaultsAreFixedErrorsWithNoCall: no model named is an error, no project ticked is not (and needs
// no model or key), and neither makes a call.
func TestRunSetupFaultsAreFixedErrorsWithNoCall(t *testing.T) {
	s := goodSettings("alpha")
	s.Model = " "
	r := newRig(t, s, map[string][]core.ReviewInput{"alpha": inputsFor(1)}, nil)
	if err, _ := r.do(); !errors.Is(err, errNoModel) || r.prov.calls != 0 {
		t.Errorf("no model: error %v, calls %d; want errNoModel and no call", err, r.prov.calls)
	}

	s = goodSettings()
	s.Model = ""
	r = newRig(t, s, nil, nil)
	r.fc.keyStored, r.fc.key = false, ""
	err, d := r.do()
	if err != nil || d.Stopped != stopNoProjects || r.prov.calls != 0 || d.ProposalsLimit != 3 {
		t.Errorf("no project ticked: error %v, detail %+v; want a run that did nothing and says why", err, d)
	}
}

// TestRunReportsTheProposalLimitAndWritesNoProposalWhenTheReplyHasNone: the limit on new directive proposals is
// carried to the row, and a reply with no proposal writes none and counts none.
func TestRunReportsTheProposalLimitAndWritesNoProposalWhenTheReplyHasNone(t *testing.T) {
	s := goodSettings("alpha")
	s.ProposalsPerRun = 7
	r := newRig(t, s, map[string][]core.ReviewInput{"alpha": inputsFor(1)}, nil)
	err, d := r.do()
	if err != nil || d.ProposalsLimit != 7 || d.ProposalsProposed != 0 || d.ProposalsWritten != 0 || len(r.fc.props) != 0 {
		t.Errorf("err %v, detail %+v; want a limit of 7 and no proposal", err, d)
	}
}

// proposalJSON is the directive proposal a fake provider returns: a valid one titled title that cites learnings.
func proposalJSON(title string, learnings ...int64) map[string]any {
	return map[string]any{
		"scope": "project", "title": title, "applies_when": "Before merging", "rule": "Do the thing.",
		"rationale": "Learnings said so.", "reviewer_check": "It was done.",
		"evidence": map[string]any{"learnings": learnings, "tasks": []string{}},
	}
}

// replyWithProposals is acceptAll plus the proposals that propose(learning ids of the request) returns.
func replyWithProposals(propose func(ids []int64) []map[string]any) func(int, review.Request) (review.Response, error) {
	return func(n int, req review.Request) (review.Response, error) {
		resp, err := acceptAll(n, req)
		if err != nil {
			return resp, err
		}
		var doc promptDoc
		if err := json.Unmarshal([]byte(req.Input), &doc); err != nil {
			return resp, err
		}
		var ids []int64
		for _, l := range doc.Learnings {
			ids = append(ids, l.Learning.ID)
		}
		var out map[string]any
		if err := json.Unmarshal([]byte(resp.Text), &out); err != nil {
			return resp, err
		}
		out["directive_proposals"] = propose(ids)
		b, _ := json.Marshal(out)
		resp.Text = string(b)
		return resp, nil
	}
}

// TestRunWritesAValidProposalAsAProposalOfTheProject: a reply with a valid proposal over the two learnings of the
// input has it written for the ticked project, with the suggestions, and the row counts it.
func TestRunWritesAValidProposalAsAProposalOfTheProject(t *testing.T) {
	r := newRig(t, goodSettings("alpha"), map[string][]core.ReviewInput{"alpha": inputsFor(1, 2)},
		replyWithProposals(func(ids []int64) []map[string]any { return []map[string]any{proposalJSON("group", ids...)} }))
	err, d := r.do()
	if err != nil {
		t.Fatal(err)
	}
	if len(r.fc.props) != 1 || r.fc.props[0].project != "alpha" || r.fc.props[0].p.Title != "group" ||
		len(r.fc.props[0].p.Evidence.Learnings) != 2 || len(r.fc.recs) != 2 {
		t.Fatalf("proposals %+v, suggestions %d; want one proposal of alpha over two learnings and two suggestions", r.fc.props, len(r.fc.recs))
	}
	if d.ProposalsProposed != 1 || d.ProposalsWritten != 1 || d.ProposalsDropped != 0 || d.ProposalsCovered != 0 || d.ProposalErrors != 0 ||
		d.Suggestions != 2 || d.RefusedReplies != 0 {
		t.Errorf("detail = %+v", d)
	}
}

// TestRunRefusesAReplyWhoseProposalCitesWhatWasNotInTheInput: a proposal that names learning 99, which the model
// was not given, refuses the whole reply: no proposal and no suggestion is written, the learnings are held back,
// and the row says only how many faults.
func TestRunRefusesAReplyWhoseProposalCitesWhatWasNotInTheInput(t *testing.T) {
	r := newRig(t, goodSettings("alpha"), map[string][]core.ReviewInput{"alpha": inputsFor(1, 2)},
		replyWithProposals(func(ids []int64) []map[string]any {
			return []map[string]any{proposalJSON("good", ids...), proposalJSON("bad", 1, 99)}
		}))
	err, d := r.do()
	if err != nil {
		t.Fatal(err)
	}
	if len(r.fc.props) != 0 || len(r.fc.recs) != 0 || d.RefusedReplies != 1 || d.Faults != 1 || d.ProposalsProposed != 0 || d.ProposalsWritten != 0 {
		t.Errorf("proposals %d, suggestions %d, detail %+v; want a refused reply and nothing written", len(r.fc.props), len(r.fc.recs), d)
	}
	if len(r.fc.failures) != 1 {
		t.Errorf("failures = %v, want the two learnings held back", r.fc.failures)
	}
}

// TestRunEnforcesTheProposalLimitOverTheWholeRun: five valid proposals in one reply with a limit of 2 write the
// first two and drop three, and the row counts all of it. The limit is for the run, not the call: two projects with
// two proposals each and a limit of 3 write three and drop one. A limit of 0 writes none.
func TestRunEnforcesTheProposalLimitOverTheWholeRun(t *testing.T) {
	titles := func(names ...string) func(ids []int64) []map[string]any {
		return func(ids []int64) []map[string]any {
			var out []map[string]any
			for _, n := range names {
				out = append(out, proposalJSON(n, ids...))
			}
			return out
		}
	}
	for _, c := range []struct {
		name                           string
		limit                          int
		projects                       []string
		titles                         []string
		wantWritten, wantDropped, want int
	}{
		{"five in one reply, limit 2", 2, []string{"alpha"}, []string{"p1", "p2", "p3", "p4", "p5"}, 2, 3, 5},
		{"two projects, limit 3", 3, []string{"alpha", "beta"}, []string{"p1", "p2"}, 3, 1, 4},
		{"limit 0", 0, []string{"alpha"}, []string{"p1", "p2"}, 0, 2, 2},
		{"under the limit", 5, []string{"alpha"}, []string{"p1", "p2"}, 2, 0, 2},
	} {
		t.Run(c.name, func(t *testing.T) {
			s := goodSettings(c.projects...)
			s.ProposalsPerRun = c.limit
			inputs := map[string][]core.ReviewInput{"alpha": inputsFor(1, 2), "beta": inputsFor(3, 4)}
			r := newRig(t, s, inputs, replyWithProposals(titles(c.titles...)))
			err, d := r.do()
			if err != nil {
				t.Fatal(err)
			}
			if len(r.fc.props) != c.wantWritten || d.ProposalsWritten != c.wantWritten || d.ProposalsDropped != c.wantDropped ||
				d.ProposalsProposed != c.want || d.ProposalsLimit != c.limit {
				t.Errorf("written %d, detail %+v; want %d written, %d dropped, %d proposed", len(r.fc.props), d, c.wantWritten, c.wantDropped, c.want)
			}
			// The first ones in the model's order are the ones kept.
			if len(r.fc.props) > 0 && r.fc.props[0].p.Title != "p1" {
				t.Errorf("first proposal written is %q, want p1", r.fc.props[0].p.Title)
			}
			// The suggestions are written whatever the limit says.
			if want := 2 * len(c.projects); len(r.fc.recs) != want {
				t.Errorf("%d suggestions, want %d", len(r.fc.recs), want)
			}
		})
	}
}

// TestRunCountsACoveredAndARefusedProposalWithoutSpendingTheLimit: a proposal core says a waiting proposal covers,
// and one core refuses to write, are counted as such and use none of the limit, so a later proposal is still
// written; the refusal does not fail the run and its text is not kept.
func TestRunCountsACoveredAndARefusedProposalWithoutSpendingTheLimit(t *testing.T) {
	s := goodSettings("alpha")
	s.ProposalsPerRun = 1
	r := newRig(t, s, map[string][]core.ReviewInput{"alpha": inputsFor(1, 2)},
		replyWithProposals(func(ids []int64) []map[string]any {
			return []map[string]any{proposalJSON("covered", ids...), proposalJSON("refused", ids...), proposalJSON("new", ids...), proposalJSON("late", ids...)}
		}))
	r.fc.coveredProposal = map[string]bool{"covered": true}
	r.fc.refuseProposal = map[string]bool{"refused": true}
	err, d := r.do()
	if err != nil {
		t.Fatalf("a proposal core refused failed the run: %v", err)
	}
	if len(r.fc.props) != 1 || r.fc.props[0].p.Title != "new" {
		t.Fatalf("written = %+v, want only new", r.fc.props)
	}
	if d.ProposalsProposed != 4 || d.ProposalsWritten != 1 || d.ProposalsCovered != 1 || d.ProposalErrors != 1 || d.ProposalsDropped != 1 {
		t.Errorf("detail = %+v; want 4 proposed: 1 written, 1 covered, 1 error, 1 dropped", d)
	}
}

// TestRunGivesTheReviewerTheCapCountAndTheDirectivesOnce: the user text holds the number of directives the
// cap leaves out, the directives of the project once, and every learning with its evidence; the system text holds
// the rubric with its rule on the cap.
func TestRunGivesTheReviewerTheCapCountAndTheDirectivesOnce(t *testing.T) {
	r := newRig(t, goodSettings("alpha"), map[string][]core.ReviewInput{"alpha": inputsFor(1, 2)}, nil)
	r.fc.capOmitted = 4
	if err, _ := r.do(); err != nil {
		t.Fatal(err)
	}
	var doc promptDoc
	if err := json.Unmarshal([]byte(r.prov.reqs[0].Input), &doc); err != nil {
		t.Fatal(err)
	}
	if doc.DirectivesLeftOutByCap != 4 || len(doc.Directives) != 1 || len(doc.Learnings) != 2 {
		t.Errorf("user text = %+v, want a cap count of 4, one directive and two learnings", doc)
	}
	if n := strings.Count(r.prov.reqs[0].Input, `"D-0001"`); n != 1 {
		t.Errorf("the directive is in the user text %d times, want once", n)
	}
	if !strings.Contains(r.prov.reqs[0].Rubric, "the 12-directive cap leaves out") || r.prov.reqs[0].Schema != review.OutputSchema {
		t.Error("the request does not carry the rubric with its rule on the cap, and the schema")
	}
}

// historyFor makes a core.ReviewDecision for the tests of the history document.
func historyFor(learning int64, verdict core.Suggestion, decided core.LearningStatus, note string, day int) core.ReviewDecision {
	return core.ReviewDecision{
		DecisionID: learning + 1000, LearningID: learning, RecommendationID: learning + 2000, Decision: decided, Verdict: verdict,
		Rejected: decided == core.LearningRejected, Overridden: true, Note: note, At: time.Date(2026, 12, day, 9, 30, 0, 0, time.UTC),
	}
}

// TestRunSendsTheDecisionHistoryOnceAProjectAsADocumentOfItsOwn: the history of a project is read once for its run
// and reaches the provider request as its own key of the user text, beside the learnings and in none of them; what
// an entry says is the learning id, the suggestion, the decision, the two flags, the note and the UTC date, and no
// database id; a project with no history gets an empty list; the run row holds the count and no text.
func TestRunSendsTheDecisionHistoryOnceAProjectAsADocumentOfItsOwn(t *testing.T) {
	const noteMarker = "OPERATORNOTEMARKER"
	r := newRig(t, goodSettings("alpha", "beta"), map[string][]core.ReviewInput{"alpha": inputsFor(1, 2), "beta": inputsFor(3)}, nil)
	r.fc.history = map[string][]core.ReviewDecision{"alpha": {
		historyFor(41, core.SuggestAccept, core.LearningRejected, noteMarker+" too narrow", 20),
		historyFor(40, core.SuggestReject, core.LearningAccepted, "", 5),
	}}
	var logs strings.Builder
	r.run.Log = newTextLogger(&logs)
	err, d := r.do()
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(r.fc.histReads, []string{"alpha", "beta"}) {
		t.Errorf("the history was read for %v, want once for each project, in order", r.fc.histReads)
	}
	if len(r.prov.reqs) != 2 {
		t.Fatalf("%d calls, want 2", len(r.prov.reqs))
	}
	var doc promptDoc
	if err := json.Unmarshal([]byte(r.prov.reqs[0].Input), &doc); err != nil {
		t.Fatal(err)
	}
	want := []promptDecision{
		{LearningID: 41, Suggested: "accept", Decided: "rejected", Rejected: true, Overridden: true, Note: noteMarker + " too narrow", Date: "2026-12-20"},
		{LearningID: 40, Suggested: "reject", Decided: "accepted", Overridden: true, Date: "2026-12-05"},
	}
	if !slices.Equal(doc.DecisionHistory, want) {
		t.Errorf("history in the request = %+v, want %+v", doc.DecisionHistory, want)
	}
	// It is a key of the document's own, and not inside any learning.
	var raw map[string]json.RawMessage
	if err := json.Unmarshal([]byte(r.prov.reqs[0].Input), &raw); err != nil {
		t.Fatal(err)
	}
	if _, ok := raw["decision_history"]; !ok || len(doc.Learnings) != 2 {
		t.Errorf("keys of the user text = %v, want decision_history beside learnings", raw)
	}
	if strings.Contains(string(raw["learnings"]), "decision_history") || strings.Contains(string(raw["learnings"]), noteMarker) {
		t.Errorf("the history is inside a learning: %s", raw["learnings"])
	}
	if strings.Count(r.prov.reqs[0].Input, noteMarker) != 1 {
		t.Errorf("the note is not in the text once: %s", r.prov.reqs[0].Input)
	}
	for _, id := range []string{"1040", "1041", "2040", "2041"} { // the decision and suggestion ids of the fixture
		if strings.Contains(r.prov.reqs[0].Input, id) {
			t.Errorf("the database id %s is in the text: %s", id, r.prov.reqs[0].Input)
		}
	}
	// A project with no history: an empty list, not a missing field and not null.
	if !strings.Contains(r.prov.reqs[1].Input, `"decision_history":[]`) {
		t.Errorf("the request of a project with no history has no empty list: %s", r.prov.reqs[1].Input)
	}
	// The row and the log hold the count and none of the text.
	b, _ := json.Marshal(d)
	if d.Decisions != 2 || strings.Contains(string(b), noteMarker) || strings.Contains(logs.String(), noteMarker) {
		t.Errorf("detail %s, log %q: want a count of 2 and no note", b, logs.String())
	}
	// The hashes the suggestions were written with are the learnings' own: the history is in none of them.
	for _, rec := range r.fc.recs {
		if rec.hash != hashOf(rec.entry.LearningID) {
			t.Errorf("suggestion on %d written with hash %s, want the learning's own", rec.entry.LearningID, rec.hash)
		}
	}
}

// TestRunReadsNoHistoryWhenThereIsNothingToSend: a project with no learning to send costs no history read, and a
// history that cannot be read skips its project (counted as a read error) with no call and no error text.
func TestRunReadsNoHistoryWhenThereIsNothingToSend(t *testing.T) {
	r := newRig(t, goodSettings("alpha", "beta"), map[string][]core.ReviewInput{"beta": inputsFor(3)}, nil)
	if err, _ := r.do(); err != nil || !slices.Equal(r.fc.histReads, []string{"beta"}) {
		t.Errorf("err %v, history read for %v; want no error and beta only", err, r.fc.histReads)
	}

	r = newRig(t, goodSettings("alpha"), map[string][]core.ReviewInput{"alpha": inputsFor(1)}, nil)
	r.fc.histErr = errors.New("database said SECRETDBTEXT")
	err, d := r.do()
	if err != nil || d.ReadErrors != 1 || r.prov.calls != 0 || d.Decisions != 0 {
		t.Errorf("a failing history read: err %v, detail %+v, %d calls; want a read error, no call", err, d, r.prov.calls)
	}
}

// TestRunCountsTheHistoryInTheTokenLimitAndTheReservation: the estimate of a call, its reservation and so the cost
// limits include the history's bytes, and a call that fits without the history is refused by the token limit
// with it.
func TestRunCountsTheHistoryInTheTokenLimitAndTheReservation(t *testing.T) {
	hist := []core.ReviewDecision{historyFor(9, core.SuggestAccept, core.LearningRejected, strings.Repeat("a long reason. ", 40), 3)}
	inputs := map[string][]core.ReviewInput{"alpha": inputsFor(1)}

	plain := newRig(t, goodSettings("alpha"), inputs, nil)
	if err, _ := plain.do(); err != nil {
		t.Fatal(err)
	}
	with := newRig(t, goodSettings("alpha"), inputs, nil)
	with.fc.history = map[string][]core.ReviewDecision{"alpha": hist}
	if err, _ := with.do(); err != nil {
		t.Fatal(err)
	}
	extra := int64(len(with.prov.reqs[0].Input) - len(plain.prov.reqs[0].Input))
	if extra < maxNoteBytes { // the note of 600 bytes is cut to maxNoteBytes
		t.Fatalf("the history adds %d bytes to the request, want its cut note at least", extra)
	}
	if got := with.fc.reserves[0].InputTokens - plain.fc.reserves[0].InputTokens; got != extra {
		t.Errorf("the reserved input tokens grew by %d, want the %d bytes of the history", got, extra)
	}

	// A limit that holds the call without the history and not with it.
	tight := goodSettings("alpha")
	tight.TokensPerRun = int(plain.fc.reserves[0].InputTokens + replyNeed(1))
	r := newRig(t, tight, inputs, nil)
	if err, d := r.do(); err != nil || r.prov.calls != 1 || d.Stopped != "" {
		t.Fatalf("at the exact limit with no history: err %v, %d calls, stopped %q; want the call made", err, r.prov.calls, d.Stopped)
	}
	// With the history the call does not fit, and the history is dropped to make it fit: it is never the reason a
	// run stops.
	r = newRig(t, tight, inputs, nil)
	r.fc.history = map[string][]core.ReviewDecision{"alpha": hist}
	if err, d := r.do(); err != nil || r.prov.calls != 1 || d.Stopped != "" || d.Decisions != 0 || d.DecisionsDropped != 1 {
		t.Errorf("at the same limit with the history: err %v, %d calls, detail %+v; want the call made with the history dropped", err, r.prov.calls, d)
	}
	if strings.Contains(r.prov.reqs[0].Input, "a long reason") {
		t.Errorf("the dropped history is in the request: %s", r.prov.reqs[0].Input)
	}
	// With nothing that fits even without the history, the stop is still the token limit.
	none := goodSettings("alpha")
	none.TokensPerRun = int(plain.fc.reserves[0].InputTokens) // less than the reply room needs
	r = newRig(t, none, inputs, nil)
	r.fc.history = map[string][]core.ReviewDecision{"alpha": hist}
	if err, d := r.do(); err != nil || r.prov.calls != 0 || d.Stopped != stopTokens {
		t.Errorf("a limit that holds no call: err %v, %d calls, stopped %q; want no call and %s", err, r.prov.calls, d.Stopped, stopTokens)
	}
}

// TestCapNoteCutsOnACharacterBoundary: a note of at most maxNoteBytes is sent as it is, and a longer one is cut
// at a character boundary at or before maxNoteBytes with the marker after it, whatever the characters' width.
func TestCapNoteCutsOnACharacterBoundary(t *testing.T) {
	short := strings.Repeat("a", maxNoteBytes)
	if got := capNote(short); got != short {
		t.Errorf("a note of %d bytes was changed to %d bytes", len(short), len(got))
	}
	for name, unit := range map[string]string{"ascii": "a", "two-byte": "é", "three-byte": "語", "four-byte": "😀"} {
		note := strings.Repeat(unit, maxNoteBytes+1) // longer than the cap for every width
		got := capNote(note)
		body, ok := strings.CutSuffix(got, noteCutMarker)
		if !ok || len(body) > maxNoteBytes || len(body) < maxNoteBytes-len(unit) || !utf8.ValidString(got) || !strings.HasPrefix(note, body) {
			t.Errorf("%s: cut to %d bytes (%q ...), want a valid prefix of up to %d bytes and the marker", name, len(got), got[:min(len(got), 12)], maxNoteBytes)
		}
	}
	if got := capNote(short + "b"); got != short+noteCutMarker {
		t.Errorf("a note one byte over the cap = %d bytes, want the cap and the marker", len(got))
	}
}

// fullHistory is a history of core.ReviewDecisionLimit entries, each with a note of more than maxNoteBytes of
// characters that JSON escapes at six bytes each (the worst case of an entry), newest first.
func fullHistory() []core.ReviewDecision {
	note := strings.Repeat("<", 2*maxNoteBytes)
	out := make([]core.ReviewDecision, 0, core.ReviewDecisionLimit)
	for i := 0; i < core.ReviewDecisionLimit; i++ {
		out = append(out, historyFor(int64(100+i), core.SuggestAccept, core.LearningRejected, note, 20-i%15))
	}
	return out
}

// TestFullHistoryDoesNotStopARunAtTheMinimum: a project with a full history of 20 entries with notes of the
// greatest length sent never stops a run at the setting's Min: fit drops the oldest entries until the call fits,
// and the run makes its call, counting the entries dropped; it is the same through fit, with the plan's keep
// below the length of the history.
func TestFullHistoryDoesNotStopARunAtTheMinimum(t *testing.T) {
	var floor int64
	for _, s := range addons.AIReview().Settings {
		if s.Key == addons.SettingTokensPerRun {
			floor = int64(s.Min)
		}
	}
	hist := historyOf(fullHistory())
	if len(hist) != core.ReviewDecisionLimit {
		t.Fatalf("history of %d entries, want %d", len(hist), core.ReviewDecisionLimit)
	}
	for _, h := range hist {
		if !strings.HasSuffix(h.Note, noteCutMarker) || len(h.Note) > maxNoteBytes+len(noteCutMarker) {
			t.Fatalf("a note of %d bytes in the history: %q ...", len(h.Note), h.Note[:10])
		}
	}

	// The whole history is bigger than the room at the Min, so fit has to drop entries.
	in := &core.ReviewInputs{Inputs: inputsFor(1)}
	in.Inputs[0].Directives = nil
	p, stop := (&Runner{}).fit(&state{tokensLeft: floor}, goodSettings("alpha"), core.ReviewPrice{}, false, in, hist)
	if stop != "" || p.n != 1 || p.keep >= len(hist) {
		t.Fatalf("fit at the Min with a full history: stop %q, n %d, keep %d of %d; want one learning and fewer entries", stop, p.n, p.keep, len(hist))
	}
	var doc promptDoc
	if err := json.Unmarshal([]byte(p.input), &doc); err != nil || len(doc.DecisionHistory) != p.keep {
		t.Fatalf("the text has %d history entries, %v; want keep %d", len(doc.DecisionHistory), err, p.keep)
	}
	// The entries kept are the newest: the oldest were dropped.
	if !slices.Equal(doc.DecisionHistory, hist[:p.keep]) {
		t.Error("the history kept is not the newest entries in order")
	}
	// One more entry would not have fitted.
	if p.keep < len(hist) {
		if more, _ := (&Runner{}).fit(&state{tokensLeft: floor}, goodSettings("alpha"), core.ReviewPrice{}, false, in, hist[:p.keep+1]); more.keep != p.keep {
			t.Errorf("with %d entries offered fit kept %d, want %d (the most that fit)", p.keep+1, more.keep, p.keep)
		}
	}

	// The run itself, at the Min.
	s := goodSettings("alpha")
	s.TokensPerRun = int(floor)
	ins := inputsFor(1)
	ins[0].Directives = nil
	r := newRig(t, s, map[string][]core.ReviewInput{"alpha": ins}, nil)
	r.fc.history = map[string][]core.ReviewDecision{"alpha": fullHistory()}
	err, d := r.do()
	if err != nil || r.prov.calls != 1 || d.Stopped != "" {
		t.Fatalf("a run at the Min with a full history: err %v, calls %d, detail %+v; want one call and no stop", err, r.prov.calls, d)
	}
	if d.Decisions+d.DecisionsDropped != core.ReviewDecisionLimit || d.DecisionsDropped < 1 {
		t.Errorf("detail %+v: want the entries sent and dropped to add up to %d, with some dropped", d, core.ReviewDecisionLimit)
	}
	b, _ := json.Marshal(d)
	if strings.Contains(string(b), "cut") {
		t.Errorf("the run row holds text: %s", b)
	}
}

// TestRunRowAndErrorsHoldNoPromptReplyKeyOrProviderText: with a key, learnings and a reply that hold marker
// strings, and errors that quote the provider, nothing the run reports, returns or logs holds any marker; an
// error is one of the fixed sentences, and a wait the provider asked for survives.
func TestRunRowAndErrorsHoldNoPromptReplyKeyOrProviderText(t *testing.T) {
	const keyMarker, bodyMarker, replyMarker, titleMarker = "KEYMARKER-1234", "PROVIDERBODYMARKER", "REPLYMARKER", "TITLEMARKER"
	markers := []string{keyMarker, bodyMarker, replyMarker, titleMarker, "Content-Encoding"}
	in := inputsFor(1, 2)
	in[0].Learning.Title = titleMarker

	providerErrors := map[string]error{
		"a transport error": fmt.Errorf("review: provider anthropic call failed: boom %s Content-Encoding: x", bodyMarker),
		"a status error":    &review.StatusError{Provider: "anthropic", Status: 500},
		"a wait":            addons.RetryAfter(90*time.Second, &review.StatusError{Provider: "anthropic", Status: 429}),
		"a timeout":         fmt.Errorf("%w: %s", outbound.ErrTimeout, bodyMarker),
		"an encoding":       fmt.Errorf("%w %q", outbound.ErrContentEncoding, bodyMarker),
	}
	for name, perr := range providerErrors {
		t.Run(name, func(t *testing.T) {
			r := newRig(t, goodSettings("alpha"), map[string][]core.ReviewInput{"alpha": in},
				func(int, review.Request) (review.Response, error) { return review.Response{}, perr })
			r.fc.key = keyMarker
			var logs strings.Builder
			r.run.Log = newTextLogger(&logs)
			err, d := r.do()
			if err == nil {
				t.Fatal("a failing provider did not fail the run")
			}
			b, _ := json.Marshal(d)
			for _, text := range []string{err.Error(), string(b), logs.String()} {
				for _, m := range markers {
					if strings.Contains(text, m) {
						t.Errorf("%q holds the marker %q", text, m)
					}
				}
			}
			if len(r.fc.failures) != 0 {
				t.Errorf("a transport failure recorded failures %v for the learnings", r.fc.failures)
			}
			var ra *addons.RetryAfterError
			if name == "a wait" && (!errors.As(err, &ra) || ra.After != 90*time.Second || !strings.Contains(err.Error(), "HTTP 429")) {
				t.Errorf("error = %v, want the 90 second wait and a fixed sentence", err)
			}
		})
	}

	// A refused reply that quotes the learning's own words back, and a good one.
	r := newRig(t, goodSettings("alpha"), map[string][]core.ReviewInput{"alpha": in},
		func(int, review.Request) (review.Response, error) {
			return review.Response{Text: replyMarker + titleMarker, InputTokens: 10, OutputTokens: 5}, nil
		})
	r.fc.key = keyMarker
	var logs strings.Builder
	r.run.Log = newTextLogger(&logs)
	err, d := r.do()
	b, _ := json.Marshal(d)
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range markers {
		if strings.Contains(string(b), m) || strings.Contains(logs.String(), m) {
			t.Errorf("the row or the log of a refused reply holds the marker %q: %s %s", m, b, logs.String())
		}
	}
}

// TestDetailHoldsOnlyCountsAndFixedWords: every field of Detail is a number, a flag or one of the fixed words,
// so the row cannot hold text from outside by its type.
func TestDetailHoldsOnlyCountsAndFixedWords(t *testing.T) {
	b, err := json.Marshal(Detail{Stopped: stopTokens, CostLimits: "priced"})
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatal(err)
	}
	for k, v := range m {
		switch v.(type) {
		case float64:
		case string:
			if k != "stopped" && k != "cost_limits" {
				t.Errorf("field %s is a string: only the stop word and the cost-limits word may be", k)
			}
		default:
			t.Errorf("field %s is a %T: only numbers and the two fixed words may be", k, v)
		}
	}
}

// TestUnfenceTakesOffOneCodeFenceOnly: a fence with or without a language tag is removed, bare JSON and text
// that only mentions a fence are left, so core validates what the model wrote.
func TestUnfenceTakesOffOneCodeFenceOnly(t *testing.T) {
	for _, c := range []struct{ in, want string }{
		{"{\"entries\":[]}", "{\"entries\":[]}"},
		{"  {\"entries\":[]}\n", "{\"entries\":[]}"},
		{"```json\n{\"entries\":[]}\n```", "{\"entries\":[]}"},
		{"```\n{\"entries\":[]}\n```\n", "{\"entries\":[]}"},
		{"```{\"entries\":[]}```", "{\"entries\":[]}"},
		{"Here you go:\n```json\n{}\n```", "Here you go:\n```json\n{}\n```"},
		{"``` ```", ""},
		{"```", "```"},
	} {
		if got := unfence(c.in); got != c.want {
			t.Errorf("unfence(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

// TestBindGivesTheAddonItsJobAndTheSchedule: after Bind the registry's AI review has a Run and a Schedule that
// reads the interval from core, and a registry without the add-on is refused.
func TestBindGivesTheAddonItsJobAndTheSchedule(t *testing.T) {
	fc := &fakeCore{settings: goodSettings("alpha")}
	fc.settings.EveryHours, fc.settings.Every = 6, 6*time.Hour
	r := &Runner{Core: fc}
	reg := addons.Builtin()
	if err := r.Bind(reg); err != nil {
		t.Fatal(err)
	}
	a, _ := reg.Get(addons.AIReviewKey)
	from := time.Date(2026, 12, 30, 10, 0, 0, 0, time.UTC)
	if a.Job == nil || a.Job.Run == nil || !a.Job.NextAt(context.Background(), from).Equal(from.Add(6*time.Hour)) {
		t.Errorf("job after Bind = %+v, want a Run and a due time 6h on", a.Job)
	}
	// A daily schedule in the settings is what the job reads next: the scheduler needs no other door.
	fc.settings.Every, fc.settings.Daily = 0, &addons.DailyAt{Minute: 3 * 60, Zone: time.UTC}
	if got, want := a.Job.NextAt(context.Background(), from), time.Date(2026, 12, 31, 3, 0, 0, 0, time.UTC); !got.Equal(want) {
		t.Errorf("job due time on a daily schedule = %v, want %v", got, want)
	}
	if err := r.Bind(addons.NewRegistry()); err == nil {
		t.Error("Bind accepted a registry with no AI review")
	}
}

// recordingDoer is an outbound.Doer that records every call and answers with a fixed Messages API reply.
type recordingDoer struct {
	mu    sync.Mutex
	calls []outbound.Request
}

// Do records req and answers a good reply for the first learning of its body.
func (d *recordingDoer) Do(_ context.Context, req outbound.Request) (*outbound.Response, error) {
	d.mu.Lock()
	d.calls = append(d.calls, req)
	d.mu.Unlock()
	var body struct {
		Messages []struct {
			Content string `json:"content"`
		} `json:"messages"`
	}
	if err := json.Unmarshal(req.Body, &body); err != nil || len(body.Messages) == 0 {
		return &outbound.Response{StatusCode: http.StatusBadRequest}, nil
	}
	reply, _ := acceptAll(1, review.Request{Input: body.Messages[0].Content})
	out, _ := json.Marshal(map[string]any{
		"content":     []map[string]any{{"type": "text", "text": reply.Text}},
		"stop_reason": "end_turn",
		"usage":       map[string]any{"input_tokens": 500, "output_tokens": 50},
	})
	return &outbound.Response{StatusCode: http.StatusOK, Body: out}, nil
}

// TestRunThroughTheRealClientSendsNothingWhileOffAndTheKeyOnlyInItsHeader: with the real provider client over a
// recording Doer, an add-on that is off causes no outbound request at all; with it on, the request goes to the
// Messages API path with the key in x-api-key and nowhere in the body or the URL, and the suggestions are
// written from the reply.
func TestRunThroughTheRealClientSendsNothingWhileOffAndTheKeyOnlyInItsHeader(t *testing.T) {
	doer := &recordingDoer{}
	fc := &fakeCore{settings: goodSettings("alpha"), inputs: map[string][]core.ReviewInput{"alpha": inputsFor(1, 2)}, key: "the-provider-key-1234", keyStored: true}
	r := &Runner{Core: fc, NewDoer: func([]netip.Prefix) (outbound.Doer, error) { return doer, nil }}

	fc.activeFn = func(int) bool { return false }
	if err := r.Run(context.Background()); err != nil || len(doer.calls) != 0 {
		t.Fatalf("with the add-on off: error %v, %d outbound requests; want none", err, len(doer.calls))
	}

	fc.activeFn = nil
	ctx, rep := addons.WithReporter(context.Background())
	if err := r.Run(ctx); err != nil {
		t.Fatal(err)
	}
	if len(doer.calls) != 1 || len(fc.recs) != 2 {
		t.Fatalf("%d outbound requests and %d suggestions, want 1 and 2", len(doer.calls), len(fc.recs))
	}
	req := doer.calls[0]
	if req.URL != "https://api.anthropic.com/v1/messages" || req.Header.Get("x-api-key") != "the-provider-key-1234" {
		t.Errorf("request to %s with x-api-key %q", req.URL, req.Header.Get("x-api-key"))
	}
	if strings.Contains(string(req.Body), "the-provider-key-1234") || strings.Contains(req.URL, "the-provider-key") || strings.Contains(rep.Detail(), "the-provider-key") {
		t.Error("the key is in the body, the URL or the run row")
	}
}

// TestRunsSourceHasNoPathToADecision: no source file of this package (tests aside) names a call that decides a
// learning or ratifies a directive, or imports a package that serves a request, so the run can only suggest
// (CONTRACT item 95). The Core interface is the compile-time half: it has no such method.
func TestRunsSourceHasNoPathToADecision(t *testing.T) {
	forbidden := []string{"LearningDecide", "DirectiveRatify", "DirectiveProposalDecline", "LearningRetire", "internal/api", "internal/ui", "internal/server"}
	for _, text := range sourcesOfThisPackage(t) {
		for _, f := range forbidden {
			if strings.Contains(text.body, f) {
				t.Errorf("%s mentions %s", text.name, f)
			}
		}
	}
}
