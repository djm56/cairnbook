package server

import (
	"context"
	"encoding/json"
	"fmt"
	"net/netip"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/djm56/cairnbook/internal/addons"
	"github.com/djm56/cairnbook/internal/core"
	"github.com/djm56/cairnbook/internal/outbound"
	"github.com/djm56/cairnbook/internal/review"
	"github.com/djm56/cairnbook/internal/reviewrun"
	"github.com/djm56/cairnbook/internal/store"
)

// The AI review's run over the real core and store, through the real scheduler, with a fake provider that makes
// no network call (PLAN M6.8 item 6 cut (d), the exit check). The unit tests of the run are in
// internal/reviewrun; these show that the pieces fit: the job runs from the schedule, its detail reaches the run
// row, suggestions are written as the review and change no status, and a second run after a restart sends
// nothing again.

// reviewRig is a database, the production registry with the review job bound to a fake provider, a core over
// them and a scheduler on a fake clock.
type reviewRig struct {
	t     *testing.T
	path  string
	st    *store.Store
	local *core.Local
	reg   *addons.Registry
	clock *fakeClock
	log   *syncBuffer

	mu    sync.Mutex
	calls int
	// reply decides what the provider says to call n of a request (acceptAllLearnings when nil).
	reply func(n int, input string) (review.Response, error)
}

// newReviewRig builds the rig with the add-on on, a local base URL (so no key is needed), a model, every hour,
// and the projects given ticked. Settings in over replace the defaults of the rig.
func newReviewRig(t *testing.T, over map[string]any, ticked ...string) *reviewRig {
	t.Helper()
	r := &reviewRig{t: t, clock: &fakeClock{t: schedT0}, log: &syncBuffer{}, path: filepath.Join(t.TempDir(), "cairnbook.db")}
	r.st = r.open()
	r.reg = addons.Builtin()
	r.local = core.NewLocal(r.st)
	r.local.SetAddons(r.reg, false)
	runner := &reviewrun.Runner{
		Core:    r.local,
		NewDoer: func([]netip.Prefix) (outbound.Doer, error) { return nil, nil },
		NewProvider: func(core.ReviewSettings, string, outbound.Doer) (review.Provider, error) {
			return providerFunc(r.provide), nil
		},
	}
	if err := runner.Bind(r.reg); err != nil {
		t.Fatal(err)
	}
	settings := map[string]any{
		"provider": "openai-compatible", "base-url": "http://127.0.0.1:11434/v1", "model": "local-model", "every-hours": 1,
		"projects": strings.Join(ticked, ","), "learnings-per-run": 50, "proposals-per-run": 3, "tokens-per-run": 200000,
		"cost-per-day-cents": 100, "cost-per-month-cents": 1000, "allowed-ranges": "",
	}
	for k, v := range over {
		settings[k] = v
	}
	text, err := json.Marshal(settings)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if err := r.st.WithTx(ctx, func(q store.Querier) error {
		return store.SetAddon(ctx, q, store.AddonRow{Key: addons.AIReviewKey, Enabled: true, Settings: string(text), UpdatedAt: r.clock.Now()})
	}); err != nil {
		t.Fatal(err)
	}
	return r
}

// providerFunc is a review.Provider made of a function.
type providerFunc func(ctx context.Context, req review.Request) (review.Response, error)

// Review calls f.
func (f providerFunc) Review(ctx context.Context, req review.Request) (review.Response, error) {
	return f(ctx, req)
}

// provide is the fake provider: it counts the call and answers with reply.
func (r *reviewRig) provide(_ context.Context, req review.Request) (review.Response, error) {
	r.mu.Lock()
	r.calls++
	n := r.calls
	reply := r.reply
	r.mu.Unlock()
	if reply == nil {
		reply = acceptAllLearnings
	}
	return reply(n, req.Input)
}

// providerCalls is how many calls the fake provider has had.
func (r *reviewRig) providerCalls() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.calls
}

// open opens the rig's database file, a new handle each time, as a restart would.
func (r *reviewRig) open() *store.Store {
	r.t.Helper()
	st, err := store.Open(r.path)
	if err != nil {
		r.t.Fatal(err)
	}
	r.t.Cleanup(func() { st.Close() })
	return st
}

// scheduler returns a scheduler over the rig's current store, on the fake clock.
func (r *reviewRig) scheduler() *Scheduler {
	return NewScheduler(r.st, r.local, r.reg, testLogger(r.log), SchedulerConfig{Clock: r.clock.Now, Owner: "a"})
}

// restart closes the store, opens the file again and builds a new core and a new scheduler over it, the way a
// restarted server would, and returns the scheduler. The fake provider and its call count carry over.
func (r *reviewRig) restart() *Scheduler {
	r.t.Helper()
	if err := r.st.Close(); err != nil {
		r.t.Fatal(err)
	}
	r.st = r.open()
	r.local = core.NewLocal(r.st)
	r.local.SetAddons(r.reg, false)
	runner := &reviewrun.Runner{
		Core:    r.local,
		NewDoer: func([]netip.Prefix) (outbound.Doer, error) { return nil, nil },
		NewProvider: func(core.ReviewSettings, string, outbound.Doer) (review.Provider, error) {
			return providerFunc(r.provide), nil
		},
	}
	if err := runner.Bind(r.reg); err != nil {
		r.t.Fatal(err)
	}
	return r.scheduler()
}

// learn adds a proposed learning to project as an agent and returns its id.
func (r *reviewRig) learn(project, title string) int64 {
	r.t.Helper()
	ctx := core.WithCaller(context.Background(), core.Caller{Project: project, Agent: "main", Role: core.RoleAgent})
	l, err := r.local.LearningAdd(ctx, core.LearningAddRequest{Kind: core.LearningFinding, Title: title, Body: "body of " + title})
	if err != nil {
		r.t.Fatal(err)
	}
	return l.ID
}

// recommendations counts the recommendations of agent in the database, by learning id.
func (r *reviewRig) recommendations(agent string) map[int64]int {
	r.t.Helper()
	rows, err := r.st.QueryContext(context.Background(), `SELECT learning_id, COUNT(*) FROM learning_recommendations WHERE agent = ? GROUP BY learning_id`, agent)
	if err != nil {
		r.t.Fatal(err)
	}
	defer rows.Close()
	out := map[int64]int{}
	for rows.Next() {
		var id int64
		var n int
		if err := rows.Scan(&id, &n); err != nil {
			r.t.Fatal(err)
		}
		out[id] = n
	}
	return out
}

// notProposed counts the learnings whose status is anything but proposed.
func (r *reviewRig) notProposed() int {
	r.t.Helper()
	var n int
	if err := r.st.QueryRowContext(context.Background(), `SELECT COUNT(*) FROM learnings WHERE status <> 'proposed'`).Scan(&n); err != nil {
		r.t.Fatal(err)
	}
	return n
}

// lastRun returns the newest run row of the review job.
func (r *reviewRig) lastRun() store.JobRunRow {
	r.t.Helper()
	runs, err := store.ListJobRuns(context.Background(), r.st, addons.AIReviewKey, 1)
	if err != nil || len(runs) != 1 {
		r.t.Fatalf("runs = %v, %v; want one", runs, err)
	}
	return runs[0]
}

// dueAndRun moves the fake clock one interval on, so the job is due, and runs one tick of s and waits for it.
func (r *reviewRig) dueAndRun(s *Scheduler) {
	r.clock.Advance(time.Hour)
	runDue(s)
}

// acceptAllLearnings answers an accept for every learning of the user text.
func acceptAllLearnings(_ int, input string) (review.Response, error) {
	var doc struct {
		Learnings []struct {
			Learning struct {
				ID int64 `json:"id"`
			} `json:"learning"`
		} `json:"learnings"`
	}
	if err := json.Unmarshal([]byte(input), &doc); err != nil {
		return review.Response{}, err
	}
	entries := []map[string]any{}
	for _, l := range doc.Learnings {
		entries = append(entries, map[string]any{
			"learning_id": l.Learning.ID, "verdict": "accept", "reason": "one fact, still true",
			"cites": map[string]any{"directives": []string{}, "learnings": []int64{}, "tasks": []string{}},
		})
	}
	b, _ := json.Marshal(map[string]any{"entries": entries})
	return review.Response{Text: string(b), InputTokens: 800, OutputTokens: 120}, nil
}

// TestReviewRunOverThreeProjectsGivesEveryLearningOneSuggestionAndChangesNoStatus is the exit check of M6.8 over
// the real core and the real scheduler with a fake provider: three ticked projects with two learnings each get
// one suggestion each, written as ai-review; a fourth project that is not ticked is not sent; no status changes;
// the run row holds the counts and none of the text; and after a restart the next run sends nothing, since no
// learning's input has changed.
func TestReviewRunOverThreeProjectsGivesEveryLearningOneSuggestionAndChangesNoStatus(t *testing.T) {
	r := newReviewRig(t, nil, "alpha", "beta", "gamma")
	var ids []int64
	for _, p := range []string{"alpha", "beta", "gamma"} {
		ids = append(ids, r.learn(p, "first of "+p), r.learn(p, "second of "+p))
	}
	untouched := r.learn("delta", "secret-title of an unticked project")
	s := r.scheduler()

	runDue(s) // first sight: due one interval on
	if r.providerCalls() != 0 {
		t.Fatalf("%d calls at first sight, want none", r.providerCalls())
	}
	r.dueAndRun(s)
	if r.providerCalls() != 3 {
		t.Fatalf("%d provider calls, want one for each of the 3 ticked projects", r.providerCalls())
	}
	got := r.recommendations(core.ReviewAgent)
	for _, id := range ids {
		if got[id] != 1 {
			t.Errorf("learning %d has %d suggestions of the review, want 1", id, got[id])
		}
	}
	if got[untouched] != 0 || len(got) != 6 {
		t.Errorf("suggestions = %v, want exactly the 6 learnings of the ticked projects", got)
	}
	if n := r.notProposed(); n != 0 {
		t.Errorf("%d learnings are not proposed: the review changed a status", n)
	}
	run := r.lastRun()
	if run.Result != store.JobOK || run.Error != "" {
		t.Fatalf("run = %+v, want ok", run)
	}
	var d reviewrun.Detail
	if err := json.Unmarshal([]byte(run.Detail), &d); err != nil {
		t.Fatal(err)
	}
	if d.Projects != 3 || d.Calls != 3 || d.Learnings != 6 || d.Suggestions != 6 || d.InputTokens != 2400 || d.OutputTokens != 360 {
		t.Errorf("run detail = %s", run.Detail)
	}
	if strings.Contains(run.Detail, "first of") || strings.Contains(run.Detail, "secret-title") || strings.Contains(run.Detail, "body of") {
		t.Errorf("the run row holds text of a learning: %s", run.Detail)
	}
	// The day's spend is recorded, for the cost limits.
	day, month, err := r.local.ReviewSpendTotals(context.Background())
	if err != nil || day.InputTokens != 2400 || month.InputTokens != 2400 || day.UnpricedTokens != 2760 {
		t.Errorf("spend = day %+v, month %+v, %v; want 2400 input tokens and 2760 unpriced", day, month, err)
	}

	// A restart: a new handle on the file, a new core and a new scheduler. Nothing changed, so nothing is sent.
	s2 := r.restart()
	r.dueAndRun(s2)
	if r.providerCalls() != 3 {
		t.Errorf("%d provider calls after the restart run, want still 3: every input is unchanged", r.providerCalls())
	}
	if err := json.Unmarshal([]byte(r.lastRun().Detail), &d); err != nil || d.Calls != 0 || d.Unchanged != 6 || d.Suggestions != 0 {
		t.Errorf("second run detail = %s, %v; want 6 unchanged and no call", r.lastRun().Detail, err)
	}
	if n := len(r.recommendations(core.ReviewAgent)); n != 6 {
		t.Errorf("%d learnings have a suggestion, want still 6", n)
	}
}

// TestReviewRunWritesDirectiveProposalsUnderTheLimitAndSkipsACoveredGroup runs cut (e) over the real core: a
// reply with four valid proposals over three learnings of one project and a limit of 2. The first is written as
// ai-review and waits for the operator; the second cites the same learnings, so the waiting proposal covers it and
// it is skipped without using the limit; the third is written; the fourth is dropped by the limit. The run row
// counts each, no directive exists, and no learning changed status.
func TestReviewRunWritesDirectiveProposalsUnderTheLimitAndSkipsACoveredGroup(t *testing.T) {
	r := newReviewRig(t, map[string]any{"proposals-per-run": 2}, "alpha")
	a, b, c := r.learn("alpha", "one"), r.learn("alpha", "two"), r.learn("alpha", "three")
	proposal := func(title string, ids ...int64) map[string]any {
		return map[string]any{
			"scope": "project", "title": title, "applies_when": "Before merging", "rule": "Do the thing.",
			"rationale": "Learnings said so.", "reviewer_check": "It was done.",
			"evidence": map[string]any{"learnings": ids, "tasks": []string{}},
		}
	}
	r.reply = func(n int, input string) (review.Response, error) {
		resp, err := acceptAllLearnings(n, input)
		if err != nil {
			return resp, err
		}
		var out map[string]any
		if err := json.Unmarshal([]byte(resp.Text), &out); err != nil {
			return resp, err
		}
		out["directive_proposals"] = []map[string]any{
			proposal("first", a, b), proposal("same group", a, b), proposal("third", b, c), proposal("dropped", a, c),
		}
		text, _ := json.Marshal(out)
		resp.Text = string(text)
		return resp, nil
	}
	s := r.scheduler()
	runDue(s)
	r.dueAndRun(s)

	rows, err := r.st.QueryContext(context.Background(), `SELECT title, agent, status FROM directive_proposals ORDER BY id`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var got []string
	for rows.Next() {
		var title, agent, status string
		if err := rows.Scan(&title, &agent, &status); err != nil {
			t.Fatal(err)
		}
		got = append(got, title+"/"+agent+"/"+status)
	}
	if want := []string{"first/" + core.ReviewAgent + "/proposed", "third/" + core.ReviewAgent + "/proposed"}; strings.Join(got, ",") != strings.Join(want, ",") {
		t.Errorf("proposals = %v, want %v", got, want)
	}
	var d reviewrun.Detail
	if err := json.Unmarshal([]byte(r.lastRun().Detail), &d); err != nil {
		t.Fatal(err)
	}
	if d.ProposalsLimit != 2 || d.ProposalsProposed != 4 || d.ProposalsWritten != 2 || d.ProposalsCovered != 1 || d.ProposalsDropped != 1 || d.ProposalErrors != 0 {
		t.Errorf("run detail = %s", r.lastRun().Detail)
	}
	var directives int
	if err := r.st.QueryRowContext(context.Background(), `SELECT COUNT(*) FROM directives`).Scan(&directives); err != nil || directives != 0 {
		t.Errorf("%d directives, %v: the review ratified something", directives, err)
	}
	if n := r.notProposed(); n != 0 {
		t.Errorf("%d learnings are not proposed: the review changed a status", n)
	}
}

// TestReviewRunWithTheAddonOffMakesNoCall: with the add-on switched off the scheduler starts no run and the
// provider is never called, however long the clock runs on.
func TestReviewRunWithTheAddonOffMakesNoCall(t *testing.T) {
	r := newReviewRig(t, nil, "alpha")
	r.learn("alpha", "a learning")
	ctx := context.Background()
	if err := r.st.WithTx(ctx, func(q store.Querier) error {
		return store.SetAddon(ctx, q, store.AddonRow{Key: addons.AIReviewKey, Enabled: false, Settings: "{}", UpdatedAt: r.clock.Now()})
	}); err != nil {
		t.Fatal(err)
	}
	s := r.scheduler()
	for i := 0; i < 5; i++ {
		r.dueAndRun(s)
	}
	if r.providerCalls() != 0 {
		t.Errorf("%d provider calls with the add-on off, want none", r.providerCalls())
	}
}

// switchOffDoer is an outbound.Doer that records every request and answers it as the Messages API would. When
// it is given a switch, the first request it answers also switches the add-on off, which is what an admin who
// turns it off while a run is under way does.
type switchOffDoer struct {
	mu         sync.Mutex
	reqs       []outbound.Request
	afterFirst func()
}

// Do records req, answers an accept for every learning in its text, and runs the switch after the first.
func (d *switchOffDoer) Do(_ context.Context, req outbound.Request) (*outbound.Response, error) {
	d.mu.Lock()
	d.reqs = append(d.reqs, req)
	first := len(d.reqs) == 1
	d.mu.Unlock()
	var body struct {
		Messages []struct {
			Content string `json:"content"`
		} `json:"messages"`
	}
	if err := json.Unmarshal(req.Body, &body); err != nil || len(body.Messages) == 0 {
		return &outbound.Response{StatusCode: 400}, nil
	}
	reply, err := acceptAllLearnings(1, body.Messages[0].Content)
	if err != nil {
		return nil, err
	}
	out, _ := json.Marshal(map[string]any{
		"content":     []map[string]any{{"type": "text", "text": reply.Text}},
		"stop_reason": "end_turn",
		"usage":       map[string]any{"input_tokens": 500, "output_tokens": 50},
	})
	if first && d.afterFirst != nil {
		d.afterFirst()
	}
	return &outbound.Response{StatusCode: 200, Body: out}, nil
}

// requests returns a copy of what the Doer has been asked.
func (d *switchOffDoer) requests() []outbound.Request {
	d.mu.Lock()
	defer d.mu.Unlock()
	return append([]outbound.Request(nil), d.reqs...)
}

// TestReviewRunSwitchedOffMidRunSendsNoFurtherRequest is the check of CONTRACT item 94 over the real core,
// store and scheduler, with the real provider client over a recording outbound Doer: with two projects ticked,
// the add-on is switched off while the first project's request is under way, and no second request reaches the
// Doer, then or at any later tick. The first project's reply is still written, the run row says why it ended
// early, and the spend of the one call is recorded at its reported counts.
func TestReviewRunSwitchedOffMidRunSendsNoFurtherRequest(t *testing.T) {
	r := newReviewRig(t, map[string]any{"provider": "anthropic", "base-url": "http://127.0.0.1:11434"}, "alpha", "beta")
	first, second := r.learn("alpha", "first of alpha"), r.learn("beta", "first of beta")

	doer := &switchOffDoer{}
	doer.afterFirst = func() {
		ctx := context.Background()
		if err := r.st.WithTx(ctx, func(q store.Querier) error {
			return store.SetAddon(ctx, q, store.AddonRow{Key: addons.AIReviewKey, Enabled: false, Settings: "{}", UpdatedAt: r.clock.Now()})
		}); err != nil {
			t.Error(err)
		}
	}
	// The real provider client, over the recording Doer: no fake Provider.
	runner := &reviewrun.Runner{Core: r.local, NewDoer: func([]netip.Prefix) (outbound.Doer, error) { return doer, nil }}
	if err := runner.Bind(r.reg); err != nil {
		t.Fatal(err)
	}
	s := r.scheduler()
	runDue(s) // first sight: due one interval on
	r.dueAndRun(s)

	reqs := doer.requests()
	if len(reqs) != 1 {
		t.Fatalf("%d outbound requests, want exactly the one that was under way when the add-on was switched off", len(reqs))
	}
	if !strings.HasSuffix(reqs[0].URL, "/v1/messages") || strings.Contains(string(reqs[0].Body), "first of beta") {
		t.Errorf("the request went to %s and held the second project's learning, or not the first's", reqs[0].URL)
	}
	got := r.recommendations(core.ReviewAgent)
	if got[first] != 1 || got[second] != 0 {
		t.Errorf("suggestions = %v, want one for the first project's learning and none for the second's", got)
	}
	run := r.lastRun()
	var d reviewrun.Detail
	if err := json.Unmarshal([]byte(run.Detail), &d); err != nil || run.Result != store.JobOK || d.Stopped != "add_on_off" || d.Calls != 1 || d.Projects != 2 {
		t.Errorf("run = %+v, detail %s, %v; want ok, one call and the stop add_on_off", run, run.Detail, err)
	}
	if day, _, err := r.local.ReviewSpendTotals(context.Background()); err != nil || day.InputTokens != 500 || day.OutputTokens != 50 {
		t.Errorf("spend = %+v, %v; want the one call at its reported 500 and 50 tokens", day, err)
	}

	// Later ticks, with the add-on still off, start no run and send nothing.
	for i := 0; i < 3; i++ {
		r.dueAndRun(s)
	}
	if n := len(doer.requests()); n != 1 {
		t.Errorf("%d outbound requests after later ticks, want still 1", n)
	}
}

// TestAFailingLearningDoesNotStarveTheOlderOnes: with room for two learnings a run, four learnings and a
// provider that spoils the first call, the two newest are held back after the failure, and the next run reaches
// the two older ones instead of the same two again.
func TestAFailingLearningDoesNotStarveTheOlderOnes(t *testing.T) {
	r := newReviewRig(t, map[string]any{"learnings-per-run": 2}, "alpha")
	oldest, older := r.learn("alpha", "oldest"), r.learn("alpha", "older")
	newer, newest := r.learn("alpha", "newer"), r.learn("alpha", "newest")
	r.reply = func(n int, input string) (review.Response, error) {
		if n == 1 {
			return review.Response{Text: "I would rather not.", InputTokens: 100, OutputTokens: 5}, nil
		}
		return acceptAllLearnings(n, input)
	}
	s := r.scheduler()
	runDue(s)
	r.dueAndRun(s)
	if got := r.recommendations(core.ReviewAgent); len(got) != 0 {
		t.Fatalf("suggestions after a spoiled reply = %v, want none written", got)
	}
	var d reviewrun.Detail
	if err := json.Unmarshal([]byte(r.lastRun().Detail), &d); err != nil || d.RefusedReplies != 1 || d.Learnings != 2 {
		t.Fatalf("first run detail = %s, %v; want one refused reply over 2 learnings", r.lastRun().Detail, err)
	}

	r.dueAndRun(s)
	got := r.recommendations(core.ReviewAgent)
	if got[oldest] != 1 || got[older] != 1 || got[newer] != 0 || got[newest] != 0 {
		t.Errorf("suggestions after the second run = %v, want the two older learnings answered and the two newest still held back", got)
	}
	if err := json.Unmarshal([]byte(r.lastRun().Detail), &d); err != nil || d.BackedOff != 2 || d.Suggestions != 2 {
		t.Errorf("second run detail = %s, %v; want 2 backed off and 2 suggestions", r.lastRun().Detail, err)
	}
}

// TestReviewRunWithNoKeyAndAnInternetURLFailsWithAFixedSentence: the default URL and no key stored is a failed
// run with a fixed sentence and no call, so the scheduler backs off and, after repeated failures, pauses it and
// the dashboard says why.
func TestReviewRunWithNoKeyAndAnInternetURLFailsWithAFixedSentence(t *testing.T) {
	r := newReviewRig(t, map[string]any{"provider": "anthropic", "base-url": "https://api.anthropic.com"}, "alpha")
	r.learn("alpha", "a learning")
	s := r.scheduler()
	runDue(s)
	r.dueAndRun(s)
	run := r.lastRun()
	if run.Result != store.JobError || !strings.Contains(run.Error, "no provider key stored") || r.providerCalls() != 0 {
		t.Errorf("run = %+v, calls %d; want an error that says no key is stored, and no call", run, r.providerCalls())
	}
	var d reviewrun.Detail
	if err := json.Unmarshal([]byte(run.Detail), &d); err != nil || d.Calls != 0 || fmt.Sprint(d.Projects) != "0" {
		t.Errorf("detail = %s, %v; want nothing read or sent", run.Detail, err)
	}
}

// TestReviewScheduleFollowsTheSetting: the interval between runs is the Run every setting, read each time one is
// scheduled, so a change applies from the next run.
func TestReviewScheduleFollowsTheSetting(t *testing.T) {
	r := newReviewRig(t, map[string]any{"every-hours": 6}, "alpha")
	r.learn("alpha", "a learning")
	s := r.scheduler()
	runDue(s) // first sight: due in 6 hours
	row, err := store.GetJob(context.Background(), r.st, addons.AIReviewKey)
	if err != nil || !row.NextRunAt.Equal(schedT0.Add(6*time.Hour)) {
		t.Fatalf("job row = %+v, %v; want the first run due 6 hours on", row, err)
	}
	r.clock.Advance(6 * time.Hour)
	runDue(s)
	row, err = store.GetJob(context.Background(), r.st, addons.AIReviewKey)
	if err != nil || !row.NextRunAt.Equal(schedT0.Add(12*time.Hour)) || r.providerCalls() != 1 {
		t.Errorf("job row = %+v, %v, calls %d; want a run and the next due 6 hours later", row, err, r.providerCalls())
	}
}
