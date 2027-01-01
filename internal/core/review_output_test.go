package core_test

import (
	"context"
	"encoding/json"
	"errors"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/djm56/cairnbook/internal/core"
	"github.com/djm56/cairnbook/internal/review"
)

// reviewTargets are the learnings put to the review in these tests. Learning 1 has evidence of
// every kind; learning 2 has other evidence, so a cite that is only in learning 1's is refused
// for learning 2.
func reviewTargets() []core.ReviewTarget {
	return []core.ReviewTarget{
		{LearningID: 1, Evidence: core.ReviewEvidence{
			Directives: []string{"D-0001"}, Learnings: []int64{7, 8}, Tasks: []string{"task-20261201-01"}}},
		{LearningID: 2, Evidence: core.ReviewEvidence{
			Directives: []string{"D-0002"}, Learnings: []int64{9}, Tasks: []string{"task-20261202-01"}}},
	}
}

// goodEntry is a valid entry for learning 1; a test changes one field of it.
func goodEntry() review.Entry {
	return review.Entry{
		LearningID: 1, Verdict: "accept", Reason: "One fact, still true.",
		Cites: review.Cites{Directives: []string{"D-0001"}, Learnings: []int64{7}, Tasks: []string{"task-20261201-01"}},
	}
}

// otherEntry is a valid entry for learning 2.
func otherEntry() review.Entry {
	return review.Entry{
		LearningID: 2, Verdict: "defer", Reason: "Only later work will show it.",
		Cites: review.Cites{Directives: []string{"D-0002"}},
	}
}

// reviewJSON encodes entries as the provider would return them. A nil list in cites is sent as
// [] and not null, since the schema requires all three lists to be present.
func reviewJSON(t *testing.T, entries ...review.Entry) []byte {
	t.Helper()
	entries = slices.Clone(entries)
	for i := range entries {
		c := &entries[i].Cites
		if c.Directives == nil {
			c.Directives = []string{}
		}
		if c.Learnings == nil {
			c.Learnings = []int64{}
		}
		if c.Tasks == nil {
			c.Tasks = []string{}
		}
	}
	if entries == nil {
		entries = []review.Entry{}
	}
	b, err := json.Marshal(review.Output{Entries: entries})
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// int64p returns a pointer to v.
func int64p(v int64) *int64 { return &v }

// TestValidateReviewOutputAcceptsValidOutput checks an all-valid reply: both entries come back
// with their fields as sent, and no fault and nothing missing.
func TestValidateReviewOutputAcceptsValidOutput(t *testing.T) {
	sup := goodEntry()
	sup.Verdict, sup.SupersededBy = "supersede", int64p(8)
	res := core.ValidateReviewOutput(reviewTargets(), reviewJSON(t, sup, otherEntry()))
	if !res.OK() || len(res.Faults) != 0 || len(res.Missing) != 0 {
		t.Fatalf("a valid reply was refused or short: %+v", res)
	}
	if len(res.Entries) != 2 {
		t.Fatalf("got %d entries, want 2", len(res.Entries))
	}
	e := res.Entries[0]
	if e.LearningID != 1 || e.Verdict != core.SuggestSupersede || e.SupersededBy == nil || *e.SupersededBy != 8 ||
		!slices.Equal(e.Cites.Learnings, []int64{7}) || !slices.Equal(e.Cites.Directives, []string{"D-0001"}) ||
		!slices.Equal(e.Cites.Tasks, []string{"task-20261201-01"}) || e.Reason != sup.Reason {
		t.Errorf("entry came back changed: %+v", e)
	}
}

// TestValidateReviewOutputRefusesEachFault checks that each rule refuses a reply that breaks it,
// and that the one fault names the learning and says why. Every case changes one thing in an
// otherwise valid entry, so a case that passes for the wrong reason cannot hide behind another
// fault.
func TestValidateReviewOutputRefusesEachFault(t *testing.T) {
	long := strings.Repeat("a", core.MaxReasonRunes+1)
	cases := []struct {
		name    string
		change  func(e *review.Entry)
		wantID  int64
		wantMsg string
	}{
		{"unknown learning id", func(e *review.Entry) { e.LearningID = 99 }, 99, "not one of the learnings"},
		{"verdict outside Verdicts", func(e *review.Entry) { e.Verdict = "approve" }, 1, "verdict"},
		{"empty verdict", func(e *review.Entry) { e.Verdict = "" }, 1, "verdict"},
		{"blank reason", func(e *review.Entry) { e.Reason = "  " }, 1, "blank"},
		{"reason over the cap", func(e *review.Entry) { e.Reason = long }, 1, "the most accepted is"},
		{"directive not in the evidence", func(e *review.Entry) { e.Cites.Directives = []string{"D-0002"} }, 1, "directive D-0002"},
		{"learning not in the evidence", func(e *review.Entry) { e.Cites.Learnings = []int64{9} }, 1, "learning 9"},
		{"task not in the evidence", func(e *review.Entry) { e.Cites.Tasks = []string{"task-20261202-01"} }, 1, "task task-20261202-01"},
		{"malformed cited task", func(e *review.Entry) { e.Cites.Tasks = []string{"later"} }, 1, "cites"},
		{"supersede without superseded_by", func(e *review.Entry) { e.Verdict = "supersede" }, 1, "missing"},
		{"superseded_by not in the evidence", func(e *review.Entry) { e.Verdict, e.SupersededBy = "supersede", int64p(9) }, 1, "superseded_by names learning 9"},
		{"superseded by itself", func(e *review.Entry) { e.Verdict, e.SupersededBy = "supersede", int64p(1) }, 1, "itself"},
		{"superseded_by with another verdict", func(e *review.Entry) { e.SupersededBy = int64p(7) }, 1, "other than supersede"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			e := goodEntry()
			c.change(&e)
			res := core.ValidateReviewOutput(reviewTargets(), reviewJSON(t, e))
			if res.OK() || len(res.Entries) != 0 {
				t.Fatalf("the reply was accepted: %+v", res)
			}
			if len(res.Faults) != 1 || res.Faults[0].LearningID != c.wantID || !strings.Contains(res.Faults[0].Message, c.wantMsg) {
				t.Errorf("faults %+v, want one for learning %d containing %q", res.Faults, c.wantID, c.wantMsg)
			}
		})
	}
}

// TestValidateReviewOutputCountsReasonInRunes checks that the reason cap counts runes and not
// bytes: 2000 three-byte runes pass, and 2001 do not.
func TestValidateReviewOutputCountsReasonInRunes(t *testing.T) {
	e := goodEntry()
	e.Reason = strings.Repeat("é", core.MaxReasonRunes)
	if res := core.ValidateReviewOutput(reviewTargets(), reviewJSON(t, e)); !res.OK() {
		t.Errorf("a reason of exactly %d runes was refused: %+v", core.MaxReasonRunes, res.Faults)
	}
	e.Reason += "é"
	if res := core.ValidateReviewOutput(reviewTargets(), reviewJSON(t, e)); res.OK() {
		t.Errorf("a reason of %d runes was accepted", core.MaxReasonRunes+1)
	}
}

// TestValidateReviewOutputRefusesDuplicateEntries checks that a second entry for a learning is a
// fault, and that the whole reply is refused with it.
func TestValidateReviewOutputRefusesDuplicateEntries(t *testing.T) {
	res := core.ValidateReviewOutput(reviewTargets(), reviewJSON(t, goodEntry(), otherEntry(), goodEntry()))
	if res.OK() || len(res.Entries) != 0 {
		t.Fatalf("a reply with a duplicate was accepted: %+v", res)
	}
	if len(res.Faults) != 1 || res.Faults[0].LearningID != 1 || !strings.Contains(res.Faults[0].Message, "second entry") {
		t.Errorf("faults %+v, want one duplicate fault for learning 1", res.Faults)
	}
}

// TestValidateReviewOutputRefusesMalformedJSON checks replies that are not one JSON document of
// the schema's shape. Each is refused as a whole, with a fault that names no learning.
func TestValidateReviewOutputRefusesMalformedJSON(t *testing.T) {
	good := string(reviewJSON(t, goodEntry()))
	for name, raw := range map[string]string{
		"empty":            "",
		"not json":         "here are my suggestions",
		"truncated":        good[:len(good)-5],
		"a bare array":     "[]",
		"trailing data":    good + good,
		"unknown field":    `{"entries":[],"extra":1}`,
		"wrong field type": `{"entries":[{"learning_id":"1"}]}`,
		"a fractional id":  `{"entries":[{"learning_id":1.5}]}`,
		// A valid reply padded with white space past the cap: with the cap removed it would be
		// accepted, so this case fails if the cap goes. The message check is in
		// TestValidateReviewOutputRefusesAReplyOverTheCap.
		"over the size cap": good + strings.Repeat(" ", 1<<20),
		"null":              "null",
		"empty object":      "{}",
		"null entries":      `{"entries":null}`,
	} {
		t.Run(name, func(t *testing.T) {
			res := core.ValidateReviewOutput(reviewTargets(), []byte(raw))
			if res.OK() || len(res.Entries) != 0 || len(res.Faults) != 1 || res.Faults[0].LearningID != 0 {
				t.Errorf("got %+v, want one fault for the whole reply", res)
			}
		})
	}
}

// TestValidateReviewOutputRefusesAReplyOverTheCap checks the size cap by itself: a reply that is
// valid in every other way, padded past 1 MiB, is refused with the size fault.
func TestValidateReviewOutputRefusesAReplyOverTheCap(t *testing.T) {
	padded := reviewJSON(t, goodEntry(), otherEntry())
	if res := core.ValidateReviewOutput(reviewTargets(), padded); !res.OK() {
		t.Fatalf("the unpadded reply was refused: %+v", res)
	}
	padded = append(padded, strings.Repeat(" ", 1<<20)...)
	res := core.ValidateReviewOutput(reviewTargets(), padded)
	if res.OK() || len(res.Faults) != 1 || !strings.Contains(res.Faults[0].Message, "bytes: the most accepted is") {
		t.Errorf("got %+v, want the size fault", res)
	}
}

// TestValidateReviewOutputRefusesMissingFields checks the schema's required fields: a missing or
// null entries array, and an entry with no learning_id, verdict, reason or cites, or a cites with
// no list. superseded_by is optional: absent and null both mean none.
func TestValidateReviewOutputRefusesMissingFields(t *testing.T) {
	cases := map[string]string{
		"no cites":       `{"entries":[{"learning_id":1,"verdict":"accept","reason":"r"}]}`,
		"null cites":     `{"entries":[{"learning_id":1,"verdict":"accept","reason":"r","cites":null}]}`,
		"cites no tasks": `{"entries":[{"learning_id":1,"verdict":"accept","reason":"r","cites":{"directives":[],"learnings":[]}}]}`,
		"no learning_id": `{"entries":[{"verdict":"accept","reason":"r","cites":{"directives":[],"learnings":[],"tasks":[]}}]}`,
		"no verdict":     `{"entries":[{"learning_id":1,"reason":"r","cites":{"directives":[],"learnings":[],"tasks":[]}}]}`,
		"no reason":      `{"entries":[{"learning_id":1,"verdict":"accept","cites":{"directives":[],"learnings":[],"tasks":[]}}]}`,
	}
	for name, raw := range cases {
		t.Run(name, func(t *testing.T) {
			res := core.ValidateReviewOutput(reviewTargets(), []byte(raw))
			if res.OK() || len(res.Entries) != 0 || len(res.Faults) != 1 || !strings.Contains(res.Faults[0].Message, " no ") {
				t.Errorf("got %+v, want one missing-field fault", res)
			}
		})
	}
	// superseded_by absent is accepted for a verdict other than supersede.
	ok := `{"entries":[{"learning_id":1,"verdict":"accept","reason":"r","cites":{"directives":[],"learnings":[],"tasks":[]}}]}`
	if res := core.ValidateReviewOutput(reviewTargets(), []byte(ok)); !res.OK() || len(res.Entries) != 1 {
		t.Errorf("an entry without superseded_by was refused: %+v", res)
	}
}

// TestValidateReviewOutputRefusesAPartlyValidReply pins the whole-response rule: one good entry
// beside one bad one gives no entry at all, and the fault list names only the bad one. The
// same reply without the bad entry is accepted, so the refusal is not for the good entry.
func TestValidateReviewOutputRefusesAPartlyValidReply(t *testing.T) {
	bad := otherEntry()
	bad.Cites.Directives = []string{"D-0001"} // in learning 1's evidence, not learning 2's
	res := core.ValidateReviewOutput(reviewTargets(), reviewJSON(t, goodEntry(), bad))
	if res.OK() || len(res.Entries) != 0 {
		t.Fatalf("a partly valid reply gave entries: %+v", res)
	}
	if len(res.Faults) != 1 || res.Faults[0].LearningID != 2 {
		t.Errorf("faults %+v, want one for learning 2 only", res.Faults)
	}
	if res := core.ValidateReviewOutput(reviewTargets(), reviewJSON(t, goodEntry(), otherEntry())); !res.OK() || len(res.Entries) != 2 {
		t.Errorf("the reply without the bad entry was refused: %+v", res)
	}
}

// TestValidateReviewOutputListsEveryFault checks that a reply with two bad entries lists both, so
// a run records everything the model got wrong, not the first thing.
func TestValidateReviewOutputListsEveryFault(t *testing.T) {
	a, b := goodEntry(), otherEntry()
	a.Verdict, b.Reason = "approve", ""
	res := core.ValidateReviewOutput(reviewTargets(), reviewJSON(t, a, b))
	if len(res.Faults) != 2 {
		t.Errorf("got %d faults, want 2: %+v", len(res.Faults), res.Faults)
	}
}

// TestValidateReviewOutputReportsMissingEntries checks that a reply that skips a learning is
// accepted for the rest, and names the skipped one in Missing, which is not a fault.
func TestValidateReviewOutputReportsMissingEntries(t *testing.T) {
	res := core.ValidateReviewOutput(reviewTargets(), reviewJSON(t, goodEntry()))
	if !res.OK() || len(res.Entries) != 1 || !slices.Equal(res.Missing, []int64{2}) {
		t.Errorf("got %+v, want one entry and learning 2 missing", res)
	}
}

// TestValidateReviewOutputNeverEchoesLongText checks that a fault does not carry a long string
// the model wrote, on every path that repeats one: a verdict, a cited directive code, a cited
// task id, and the JSON decoder's message about an unknown key. Each is 5000 characters long.
func TestValidateReviewOutputNeverEchoesLongText(t *testing.T) {
	long := strings.Repeat("x", 5000)
	cases := map[string][]byte{}
	verdict := goodEntry()
	verdict.Verdict = long
	cases["verdict"] = reviewJSON(t, verdict)
	// A code and a task id with a valid shape and no upper length: they pass the cite format
	// check and reach the evidence check, which repeats them.
	directive := goodEntry()
	directive.Cites.Directives = []string{"D-" + strings.Repeat("1", 5000)}
	cases["directive code"] = reviewJSON(t, directive)
	task := goodEntry()
	task.Cites.Tasks = []string{"task-20261201-" + strings.Repeat("1", 5000)}
	cases["task id"] = reviewJSON(t, task)
	cases["unknown key"] = []byte(`{"entries":[],"` + long + `":1}`)
	for name, raw := range cases {
		t.Run(name, func(t *testing.T) {
			res := core.ValidateReviewOutput(reviewTargets(), raw)
			if len(res.Faults) != 1 || len(res.Faults[0].Message) > 400 {
				t.Fatalf("faults %+v, want one short fault", res.Faults)
			}
			if strings.Count(res.Faults[0].Message, "x") > 250 || strings.Count(res.Faults[0].Message, "1") > 250 {
				t.Errorf("fault message repeats long text: %d bytes", len(res.Faults[0].Message))
			}
		})
	}
}

// fakeProvider is a review.Provider that makes no call: it records the request and returns a
// canned reply or error.
type fakeProvider struct {
	reply string
	err   error
	got   []review.Request
}

// Review records req and returns the canned reply.
func (f *fakeProvider) Review(_ context.Context, req review.Request) (review.Response, error) {
	f.got = append(f.got, req)
	return review.Response{Text: f.reply}, f.err
}

// TestFakeProviderRoundTrip runs the path a later cut will: build a request, hand it to a
// provider, validate the reply in core. The fake checks that the provider is given the rubric
// and the schema, and core's validation decides what is accepted, with no help from the provider.
func TestFakeProviderRoundTrip(t *testing.T) {
	var p review.Provider = &fakeProvider{reply: string(reviewJSON(t, goodEntry(), otherEntry()))}
	resp, err := p.Review(context.Background(), review.NewRequest(`{"learnings":[1,2]}`))
	if err != nil {
		t.Fatal(err)
	}
	got := p.(*fakeProvider).got
	if len(got) != 1 || got[0].Rubric != review.Rubric || got[0].Schema != review.OutputSchema || got[0].Input != `{"learnings":[1,2]}` {
		t.Errorf("the provider was given %+v", got)
	}
	if res := core.ValidateReviewOutput(reviewTargets(), []byte(resp.Text)); !res.OK() || len(res.Entries) != 2 {
		t.Errorf("a valid reply from the fake was refused: %+v", res)
	}

	// The same provider, now returning a reply that breaks the schema its request carried:
	// core refuses it, though the request asked for the schema.
	bad := goodEntry()
	bad.Reason = strings.Repeat("a", core.MaxReasonRunes+1)
	p = &fakeProvider{reply: string(reviewJSON(t, bad))}
	resp, _ = p.Review(context.Background(), review.NewRequest("{}"))
	if res := core.ValidateReviewOutput(reviewTargets(), []byte(resp.Text)); res.OK() {
		t.Errorf("a reply that breaks the schema was accepted despite the request carrying it")
	}
}

// TestFakeProviderErrorIsTheCallersToHandle checks the interface's one error path: a failed call
// returns an error and an empty reply, which core would refuse as malformed if it were passed on.
func TestFakeProviderErrorIsTheCallersToHandle(t *testing.T) {
	boom := errors.New("provider down")
	var p review.Provider = &fakeProvider{err: boom}
	resp, err := p.Review(context.Background(), review.NewRequest("{}"))
	if !errors.Is(err, boom) {
		t.Fatalf("error %v, want %v", err, boom)
	}
	if res := core.ValidateReviewOutput(reviewTargets(), []byte(resp.Text)); res.OK() {
		t.Error("an empty reply was accepted")
	}
}

// goodProposal is a valid directive proposal. Its evidence spans both targets, so it also shows that a group may
// cite what was supplied for any learning of the call: learnings 1 and 2 are the targets, 7 is in the evidence of
// target 1, and the two tasks are one from each target.
func goodProposal() review.Proposal {
	return review.Proposal{
		Scope: "project", Title: "Run the race detector", AppliesWhen: "Before merging a change to a store", Rule: "Run go test -race before you merge.",
		Rationale: "Learnings 1 and 2 both found a race late.", ReviewerCheck: "The PR says the race run passed.",
		Evidence: review.ProposalEvidence{Learnings: []int64{1, 2, 7}, Tasks: []string{"task-20261201-01", "task-20261202-01"}},
	}
}

// proposalReply encodes a reply with the valid entry for learning 1 and the proposals given.
func proposalReply(t *testing.T, ps ...review.Proposal) []byte {
	t.Helper()
	e := goodEntry()
	b, err := json.Marshal(review.Output{Entries: []review.Entry{e}, DirectiveProposals: ps})
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// TestValidateReviewOutputAcceptsAValidProposal checks that a proposal comes back with its fields as sent, beside
// the entries, with no fault; and that a reply with no proposals (absent, null or empty) is accepted with none.
func TestValidateReviewOutputAcceptsAValidProposal(t *testing.T) {
	res := core.ValidateReviewOutput(reviewTargets(), proposalReply(t, goodProposal()))
	if !res.OK() || len(res.Entries) != 1 || len(res.Proposals) != 1 {
		t.Fatalf("a valid proposal was refused or lost: %+v", res)
	}
	got, want := res.Proposals[0], goodProposal()
	if got.Scope != core.ScopeProject || got.Title != want.Title || got.AppliesWhen != want.AppliesWhen || got.Rule != want.Rule ||
		got.Rationale != want.Rationale || got.ReviewerCheck != want.ReviewerCheck || got.Role != "" ||
		!slices.Equal(got.Evidence.Learnings, want.Evidence.Learnings) || !slices.Equal(got.Evidence.Tasks, want.Evidence.Tasks) {
		t.Errorf("proposal came back changed: %+v", got)
	}
	e := `"entries":[{"learning_id":1,"verdict":"accept","reason":"r","cites":{"directives":[],"learnings":[],"tasks":[]}}]`
	for name, raw := range map[string]string{
		"absent": `{` + e + `}`, "null": `{` + e + `,"directive_proposals":null}`, "empty": `{` + e + `,"directive_proposals":[]}`,
	} {
		if res := core.ValidateReviewOutput(reviewTargets(), []byte(raw)); !res.OK() || len(res.Proposals) != 0 || len(res.Entries) != 1 {
			t.Errorf("%s directive_proposals: got %+v, want the entry and no proposal", name, res)
		}
	}
	agent := goodProposal()
	agent.Scope, agent.Role = "agent", "reviewer"
	if res := core.ValidateReviewOutput(reviewTargets(), proposalReply(t, agent)); !res.OK() || res.Proposals[0].Role != "reviewer" {
		t.Errorf("an agent proposal with a role was refused: %+v", res)
	}
}

// TestValidateReviewOutputRefusesEachProposalFault checks that each rule on a proposal refuses a reply that breaks
// it, with one fault that names the proposal and says why, and no entry or proposal accepted: the good entry
// beside it is refused too (CONTRACT item 97). Every case changes one thing in a valid proposal.
func TestValidateReviewOutputRefusesEachProposalFault(t *testing.T) {
	// The budget counts five fields, the example never being drafted: a rule of exactly the budget passes (below).
	over := strings.Repeat("r", core.DirectiveBudget)
	cases := []struct {
		name    string
		change  func(p *review.Proposal)
		wantMsg string
	}{
		{"unknown scope", func(p *review.Proposal) { p.Scope = "everywhere" }, "scope"},
		{"role with scope project", func(p *review.Proposal) { p.Role = "reviewer" }, "only for scope agent"},
		{"agent without a role", func(p *review.Proposal) { p.Scope = "agent" }, "needs the role"},
		{"role over the cap", func(p *review.Proposal) { p.Scope, p.Role = "agent", strings.Repeat("a", core.MaxProposalRoleRunes+1) }, "the most accepted is"},
		{"blank title", func(p *review.Proposal) { p.Title = " " }, "title is blank"},
		{"blank rule", func(p *review.Proposal) { p.Rule = "" }, "rule is blank"},
		{"text over the budget", func(p *review.Proposal) { p.Rule = over }, "the most accepted is 800"},
		{"no evidence", func(p *review.Proposal) {
			p.Evidence = review.ProposalEvidence{Learnings: []int64{}, Tasks: []string{}}
		}, "needs evidence"},
		{"evidence over 20", func(p *review.Proposal) {
			p.Evidence.Learnings = []int64{}
			for i := int64(1); i <= 21; i++ {
				p.Evidence.Learnings = append(p.Evidence.Learnings, i)
			}
		}, "at most 20"},
		{"evidence names a learning twice", func(p *review.Proposal) { p.Evidence.Learnings = []int64{1, 1} }, "twice"},
		{"malformed task id", func(p *review.Proposal) { p.Evidence.Tasks = []string{"later"} }, "not a task id"},
		{"learning not in the input", func(p *review.Proposal) { p.Evidence.Learnings = []int64{1, 99} }, "learning 99"},
		{"learning of no target's evidence", func(p *review.Proposal) { p.Evidence.Learnings = []int64{1, 10} }, "learning 10"},
		{"task not in the input", func(p *review.Proposal) { p.Evidence.Tasks = []string{"task-20261203-01"} }, "task task-20261203-01"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			p := goodProposal()
			c.change(&p)
			res := core.ValidateReviewOutput(reviewTargets(), proposalReply(t, p))
			if res.OK() || len(res.Entries) != 0 || len(res.Proposals) != 0 {
				t.Fatalf("the reply was accepted: %+v", res)
			}
			if len(res.Faults) != 1 || res.Faults[0].LearningID != 0 ||
				!strings.HasPrefix(res.Faults[0].Message, "directive proposal 1: ") || !strings.Contains(res.Faults[0].Message, c.wantMsg) {
				t.Errorf("faults %+v, want one for directive proposal 1 containing %q", res.Faults, c.wantMsg)
			}
		})
	}
	// The same proposal with a rule that fills the budget exactly is accepted, so the budget case above fails for
	// the length and for nothing else.
	p := goodProposal()
	p.Title, p.AppliesWhen, p.Rationale, p.ReviewerCheck = "t", "", "", ""
	p.Rule = strings.Repeat("r", core.DirectiveBudget-1)
	if res := core.ValidateReviewOutput(reviewTargets(), proposalReply(t, p)); !res.OK() {
		t.Errorf("a proposal of exactly %d characters was refused: %+v", core.DirectiveBudget, res.Faults)
	}
}

// TestValidateReviewOutputRefusesAReplyWithOneBadProposal checks the whole-response rule for proposals: a good
// proposal beside a bad one gives no proposal and no entry, and the fault names the second proposal only.
func TestValidateReviewOutputRefusesAReplyWithOneBadProposal(t *testing.T) {
	bad := goodProposal()
	bad.Evidence.Learnings = []int64{99}
	res := core.ValidateReviewOutput(reviewTargets(), proposalReply(t, goodProposal(), bad))
	if res.OK() || len(res.Entries) != 0 || len(res.Proposals) != 0 {
		t.Fatalf("a partly valid reply gave something: %+v", res)
	}
	if len(res.Faults) != 1 || !strings.HasPrefix(res.Faults[0].Message, "directive proposal 2: ") {
		t.Errorf("faults %+v, want one for directive proposal 2", res.Faults)
	}
}

// TestValidateReviewOutputRefusesACiteOfAHistoryOnlyLearning: the decision history names learnings that are in
// none of the input's evidence (a decided learning is not put to the review again), and the rubric tells the model
// they are context only. A cite of one, in an entry or in a directive proposal, is outside the supplied evidence, so
// the whole reply is refused with nothing accepted; this is the rule that the rubric's sentence on history ids
// rests on.
func TestValidateReviewOutputRefusesACiteOfAHistoryOnlyLearning(t *testing.T) {
	const historyOnly = 55 // a learning id that reviewTargets does not have in any evidence
	entry := goodEntry()
	entry.Cites.Learnings = []int64{historyOnly}
	res := core.ValidateReviewOutput(reviewTargets(), reviewJSON(t, entry))
	if res.OK() || len(res.Entries) != 0 || len(res.Faults) != 1 || !strings.Contains(res.Faults[0].Message, "learning 55") {
		t.Errorf("an entry citing a history-only learning: %+v, want the whole reply refused with one fault on learning 55", res)
	}
	p := goodProposal()
	p.Evidence.Learnings = []int64{1, historyOnly}
	res = core.ValidateReviewOutput(reviewTargets(), proposalReply(t, p))
	if res.OK() || len(res.Entries) != 0 || len(res.Proposals) != 0 || len(res.Faults) != 1 || !strings.Contains(res.Faults[0].Message, "learning 55") {
		t.Errorf("a proposal citing a history-only learning: %+v, want the whole reply refused with one fault on learning 55", res)
	}
}

// TestValidateReviewOutputRefusesMissingProposalFields checks the schema's required fields of a proposal: each
// key, and each list of evidence, absent or null, is a fault. role is optional.
func TestValidateReviewOutputRefusesMissingProposalFields(t *testing.T) {
	e := `"entries":[]`
	full := map[string]string{
		"scope": `"project"`, "title": `"t"`, "applies_when": `"a"`, "rule": `"r"`, "rationale": `"y"`, "reviewer_check": `"c"`,
		"evidence": `{"learnings":[1],"tasks":[]}`,
	}
	build := func(skip, evidence string) string {
		var parts []string
		for k, v := range full {
			if k == skip {
				continue
			}
			if k == "evidence" && evidence != "" {
				v = evidence
			}
			parts = append(parts, `"`+k+`":`+v)
		}
		return `{` + e + `,"directive_proposals":[{` + strings.Join(parts, ",") + `}]}`
	}
	if res := core.ValidateReviewOutput(reviewTargets(), []byte(build("", ""))); !res.OK() || len(res.Proposals) != 1 {
		t.Fatalf("the complete proposal was refused: %+v", res)
	}
	for k := range full {
		t.Run("no "+k, func(t *testing.T) {
			res := core.ValidateReviewOutput(reviewTargets(), []byte(build(k, "")))
			if res.OK() || len(res.Faults) != 1 || !strings.Contains(res.Faults[0].Message, "has no "+k) {
				t.Errorf("got %+v, want one missing-field fault for %s", res, k)
			}
		})
	}
	for name, ev := range map[string]string{
		"evidence no tasks": `{"learnings":[1]}`, "evidence null learnings": `{"learnings":null,"tasks":[]}`, "evidence null": `null`,
	} {
		t.Run(name, func(t *testing.T) {
			if res := core.ValidateReviewOutput(reviewTargets(), []byte(build("", ev))); res.OK() || len(res.Faults) != 1 {
				t.Errorf("got %+v, want one fault", res)
			}
		})
	}
	// An unknown key of a proposal refuses the reply as a whole, as for an entry.
	bad := strings.Replace(build("", ""), `"scope"`, `"example":"x","scope"`, 1)
	if res := core.ValidateReviewOutput(reviewTargets(), []byte(bad)); res.OK() || len(res.Faults) != 1 || res.Faults[0].LearningID != 0 {
		t.Errorf("a proposal with an unknown field was accepted: %+v", res)
	}
}

// reasonRule matches the rubric's rule that gives the reason length, and captures the number.
var reasonRule = regexp.MustCompile(`(?m)^- Rule: .*at most ([0-9]+) characters`)

// TestRubricAndSchemaAgreeWithCore ties the two pieces of review text to core: the length in the
// rubric's rule and in the schema equals core.MaxReasonRunes, the schema's verdict enum equals
// core.Verdicts() in order. internal/review cannot import core, so the check sits here (CONTRACT
// item 95). It fails when a number or a verdict is changed in one place only.
func TestRubricAndSchemaAgreeWithCore(t *testing.T) {
	m := reasonRule.FindStringSubmatch(review.Rubric)
	if m == nil {
		t.Fatal("the rubric has no rule that gives the reason length")
	}
	if n, _ := strconv.Atoi(m[1]); n != core.MaxReasonRunes {
		t.Errorf("the rubric says %d characters, core's cap is %d runes", n, core.MaxReasonRunes)
	}
	var s struct {
		Defs struct {
			Entry struct {
				Properties struct {
					Verdict struct {
						Enum []core.Suggestion `json:"enum"`
					} `json:"verdict"`
					Reason struct {
						MaxLength int `json:"maxLength"`
					} `json:"reason"`
				} `json:"properties"`
			} `json:"entry"`
		} `json:"$defs"`
	}
	if err := json.Unmarshal([]byte(review.OutputSchema), &s); err != nil {
		t.Fatal(err)
	}
	p := s.Defs.Entry.Properties
	if !slices.Equal(p.Verdict.Enum, core.Verdicts()) {
		t.Errorf("the schema's verdicts are %v, core accepts %v", p.Verdict.Enum, core.Verdicts())
	}
	if p.Reason.MaxLength != core.MaxReasonRunes {
		t.Errorf("the schema's maxLength is %d, core's cap is %d", p.Reason.MaxLength, core.MaxReasonRunes)
	}
}

// budgetRule and evidenceRule match the rubric's rules that give the text budget of a directive proposal and the
// most evidence it may cite, and capture the number.
var (
	budgetRule   = regexp.MustCompile(`(?m)^- Rule: a directive proposal's title,.*at most ([0-9]+) characters together`)
	evidenceRule = regexp.MustCompile(`(?m)^- Rule: a directive proposal has the scope.*at most ([0-9]+) in all`)
)

// TestRubricAndSchemaAgreeWithCoreOnProposals ties the directive-proposal rules to core: the rubric's text budget
// equals core.DirectiveBudget and its evidence limit equals core.MaxProposalEvidence, the schema's scope list
// equals the scopes DirectivePropose takes, and its role length equals core.MaxProposalRoleRunes. It fails when
// a number or a scope is changed in one place only.
func TestRubricAndSchemaAgreeWithCoreOnProposals(t *testing.T) {
	for _, c := range []struct {
		name string
		re   *regexp.Regexp
		want int
	}{
		{"text budget", budgetRule, core.DirectiveBudget},
		{"evidence limit", evidenceRule, core.MaxProposalEvidence},
	} {
		m := c.re.FindStringSubmatch(review.Rubric)
		if m == nil {
			t.Errorf("the rubric has no rule that gives the proposal's %s", c.name)
			continue
		}
		if n, _ := strconv.Atoi(m[1]); n != c.want {
			t.Errorf("the rubric says %d for the %s, core's is %d", n, c.name, c.want)
		}
	}
	var s struct {
		Defs struct {
			Proposal struct {
				Properties struct {
					Scope struct {
						Enum []core.DirectiveScope `json:"enum"`
					} `json:"scope"`
					Role struct {
						MaxLength int `json:"maxLength"`
					} `json:"role"`
				} `json:"properties"`
			} `json:"proposal"`
		} `json:"$defs"`
	}
	if err := json.Unmarshal([]byte(review.OutputSchema), &s); err != nil {
		t.Fatal(err)
	}
	p := s.Defs.Proposal.Properties
	if want := []core.DirectiveScope{core.ScopeProject, core.ScopeGlobal, core.ScopeAgent}; !slices.Equal(p.Scope.Enum, want) {
		t.Errorf("the schema's scopes are %v, core accepts %v", p.Scope.Enum, want)
	}
	if p.Role.MaxLength != core.MaxProposalRoleRunes {
		t.Errorf("the schema's role maxLength is %d, core's cap is %d", p.Role.MaxLength, core.MaxProposalRoleRunes)
	}
}
