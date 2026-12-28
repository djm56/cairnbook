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
