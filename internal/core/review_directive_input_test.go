package core_test

import (
	"context"
	"encoding/json"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/djm56/cairnbook/internal/core"
	"github.com/djm56/cairnbook/internal/review"
	"github.com/djm56/cairnbook/internal/store"
)

// The directive review's input and the check of its reply (M6.8 item 7; review_directive_input.go and
// review_directive_output.go).

// reviewNow is the time the directive review tests read the database at. The directives are ratified on
// 2026-12-01 and the clock is then moved here, so a review_by in the past can be set with a date of the future.
var reviewNow = time.Date(2027, 1, 1, 12, 0, 0, 0, time.UTC)

// dueFixture is a database whose directives have these review_by days, read at reviewNow (the window is to 15 January,
// 12:00 UTC, and a review_by is stored as the start of its day):
//
//	D-0001 global 2026-12-10 (expired)      D-0002 global 2027-01-10 (within the window)
//	D-0003 global 2027-01-15 (at its edge)  D-0004 global 2027-01-20 (not due)
//	D-0005 project alpha 2027-01-05 (due)   D-0006 agent developer 2026-12-15 (expired)
//	D-0007 project beta 2026-12-20 (expired) D-0008 global 2027-01-05, retired
//	D-0009 global, the default 90 days (not due)
func dueFixture(t *testing.T) (*core.Local, *store.Store) {
	t.Helper()
	s, st := reviewLocal(t)
	seedProject(t, st, projA)
	seedProject(t, st, projB)
	s.SetClock(func() time.Time { return time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC) })
	for _, r := range []core.DirectiveRatifyRequest{
		{Scope: core.ScopeGlobal, ReviewBy: "2026-12-10"},
		{Scope: core.ScopeGlobal, ReviewBy: "2027-01-10"},
		{Scope: core.ScopeGlobal, ReviewBy: "2027-01-15"},
		{Scope: core.ScopeGlobal, ReviewBy: "2027-01-20"},
		{Scope: core.ScopeProject, Project: projA, ReviewBy: "2027-01-05"},
		{Scope: core.ScopeAgent, Agent: "developer", ReviewBy: "2026-12-15"},
		{Scope: core.ScopeProject, Project: projB, ReviewBy: "2026-12-20"},
		{Scope: core.ScopeGlobal, ReviewBy: "2027-01-05"},
		{Scope: core.ScopeGlobal},
	} {
		r.Title, r.Rule = "title", "rule"
		must(s.DirectiveRatify(opCtx(), r))(t)
	}
	must(s.DirectiveRetire(opCtx(), core.DirectiveRetireRequest{Code: "D-0008"}))(t)
	s.SetClock(func() time.Time { return reviewNow })
	return s, st
}

// dueCodes returns the codes of the directives to review in in.
func dueCodes(in *core.ReviewDirectiveInputs) []string {
	out := []string{}
	for _, d := range in.Due {
		out = append(out, d.Code)
	}
	return out
}

// TestReviewDirectiveInputsPicksTheDirectivesDueInEachReach (7.3, 7.4): the expired directives and those within 14
// days of review_by are due, the most overdue first; one later than that, a retired one and one with the default date
// are not; the run-wide reach holds the global and agent directives and a project's reach its own, and each reach reads
// the global and agent ones as context to merge into.
func TestReviewDirectiveInputsPicksTheDirectivesDueInEachReach(t *testing.T) {
	ctx := context.Background()
	s, _ := dueFixture(t)

	global := must(s.ReviewDirectiveInputs(ctx, ""))(t)
	if want := []string{"D-0001", "D-0006", "D-0002", "D-0003"}; !slices.Equal(dueCodes(global), want) {
		t.Errorf("due in the run-wide reach = %v, want %v", dueCodes(global), want)
	}
	if want := []string{"D-0001", "D-0002", "D-0003", "D-0004", "D-0006", "D-0009"}; !slices.Equal(global.Codes(), want) {
		t.Errorf("in force in the run-wide reach = %v, want %v", global.Codes(), want)
	}
	alpha := must(s.ReviewDirectiveInputs(ctx, projA))(t)
	if want := []string{"D-0005"}; !slices.Equal(dueCodes(alpha), want) {
		t.Errorf("due for %s = %v, want %v", projA, dueCodes(alpha), want)
	}
	if want := []string{"D-0001", "D-0002", "D-0003", "D-0004", "D-0005", "D-0006", "D-0009"}; !slices.Equal(alpha.Codes(), want) {
		t.Errorf("in force for %s = %v, want %v", projA, alpha.Codes(), want)
	}
	beta := must(s.ReviewDirectiveInputs(ctx, projB))(t)
	if want := []string{"D-0007"}; !slices.Equal(dueCodes(beta), want) {
		t.Errorf("due for %s = %v, want %v", projB, dueCodes(beta), want)
	}
	for _, d := range beta.InForce {
		if d.Code == "D-0005" {
			t.Errorf("a directive of %s is in the input for %s", projA, projB)
		}
	}
	// A project with no directive of its own has none due and reads the global ones as context.
	none := must(s.ReviewDirectiveInputs(ctx, "gamma"))(t)
	if len(none.Due) != 0 || len(none.InForce) != len(global.InForce) {
		t.Errorf("a project with no directive: %d due, %d in force; want none due and the %d of the run-wide reach", len(none.Due), len(none.InForce), len(global.InForce))
	}
	// What the model is given for a directive: its text and review_by day, and a hash of 64 hex characters that
	// differs from directive to directive.
	hashes := map[string]bool{}
	for _, d := range global.Due {
		if !regexp.MustCompile(`^[0-9a-f]{64}$`).MatchString(d.Hash) || hashes[d.Hash] {
			t.Errorf("hash %q of %s is not 64 hex characters or is not its own", d.Hash, d.Code)
		}
		hashes[d.Hash] = true
	}
	if d := global.InForce[0]; d.Code != "D-0001" || d.Title != "title" || d.Rule != "rule" || d.ReviewBy != "2026-12-10" || d.Scope != core.ScopeGlobal {
		t.Errorf("first directive in force = %+v", d)
	}
	if core.KindOf(errOf(s.ReviewDirectiveInputs(ctx, "Not A Name"))) != core.KindInvalid {
		t.Error("a bad project name was not refused")
	}
}

// errOf returns the error of a call that returns a value and an error.
func errOf[T any](_ T, err error) error { return err }

// TestReviewDirectiveInputsSkipsWhatIsUnchangedByHash (7.5, 7.1): a directive whose newest suggestion is the review's
// and carries the hash of its input now is left out and counted; a suggestion with another hash, or none, does not
// skip it; a change to any directive of the reach gives every directive a new hash and puts them back; a retired
// directive is no longer reviewed. Writing suggestions changes no directive.
func TestReviewDirectiveInputsSkipsWhatIsUnchangedByHash(t *testing.T) {
	ctx := context.Background()
	s, st := dueFixture(t)
	snapshot := func() []store.DirectiveRow {
		var rows []store.DirectiveRow
		for i := 1; i <= 9; i++ {
			rows = append(rows, must(store.GetDirectiveByCode(ctx, st, "D-000"+strconv.Itoa(i)))(t))
		}
		return rows
	}
	before := snapshot()

	in := must(s.ReviewDirectiveInputs(ctx, ""))(t)
	suggest := func(code, hash string) {
		t.Helper()
		e := core.ReviewDirectiveEntry{Code: code, Verdict: core.SuggestReaffirm, Reason: "r"}
		if err := s.ReviewDirectiveRecommend(ctx, "", e, hash, "a-model"); err != nil {
			t.Fatal(err)
		}
	}
	suggest("D-0001", in.Due[0].Hash)          // the hash of its input now
	suggest("D-0006", strings.Repeat("a", 64)) // another hash
	suggest("D-0002", "")                      // none
	again := must(s.ReviewDirectiveInputs(ctx, ""))(t)
	if want := []string{"D-0006", "D-0002", "D-0003"}; !slices.Equal(dueCodes(again), want) || again.Unchanged != 1 {
		t.Errorf("after the suggestions: due %v, unchanged %d; want %v and 1", dueCodes(again), again.Unchanged, want)
	}
	if !reflect.DeepEqual(before, snapshot()) {
		t.Error("a directive changed after a suggestion was written")
	}

	// A neighbour is reaffirmed: the input of every directive is new, so D-0001 is due again.
	must(s.DirectiveReaffirm(opCtx(), core.DirectiveReaffirmRequest{Code: "D-0004", ReviewBy: "2027-06-01"}))(t)
	changed := must(s.ReviewDirectiveInputs(ctx, ""))(t)
	if changed.Unchanged != 0 || !slices.Contains(dueCodes(changed), "D-0001") {
		t.Errorf("after a neighbour changed: due %v, unchanged %d; want D-0001 due again and none unchanged", dueCodes(changed), changed.Unchanged)
	}

	// A retired directive is not reviewed.
	must(s.DirectiveRetire(opCtx(), core.DirectiveRetireRequest{Code: "D-0001"}))(t)
	retired := must(s.ReviewDirectiveInputs(ctx, ""))(t)
	if slices.Contains(dueCodes(retired), "D-0001") || slices.Contains(retired.Codes(), "D-0001") {
		t.Errorf("a retired directive is in the input: due %v", dueCodes(retired))
	}
}

// TestReviewDirectiveInputsLeavesOutDirectivesThatMatchASecretPattern: a due directive whose text matches a secret
// pattern is held back and counted, is not in what the model reads, and the clean ones beside it are.
func TestReviewDirectiveInputsLeavesOutDirectivesThatMatchASecretPattern(t *testing.T) {
	ctx := context.Background()
	s, _ := dueFixture(t)
	s.SetClock(func() time.Time { return time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC) })
	tok := fakeToken("c")
	must(s.DirectiveRatify(opCtx(), core.DirectiveRatifyRequest{Scope: core.ScopeGlobal, Title: "leaky", Rule: "use " + tok, ReviewBy: "2026-12-20"}))(t)
	s.SetClock(func() time.Time { return reviewNow })

	in := must(s.ReviewDirectiveInputs(ctx, ""))(t)
	b, _ := json.Marshal(in)
	if strings.Contains(string(b), tok[:12]) || in.HeldBack != 1 || slices.Contains(in.Codes(), "D-0010") || slices.Contains(dueCodes(in), "D-0010") {
		t.Errorf("held back %d; the directive is in the input: %s", in.HeldBack, b)
	}
	if !slices.Contains(dueCodes(in), "D-0001") {
		t.Errorf("the clean directives were dropped with it: %v", dueCodes(in))
	}
}

// TestDirectiveBrowseCarriesTheNewestSuggestion (UI read): an active directive with a suggestion carries the
// newest one, with its verdict, merge target as a code, reason, cites, agent, model and time; one with none carries
// none; a retired directive carries none.
func TestDirectiveBrowseCarriesTheNewestSuggestion(t *testing.T) {
	ctx := context.Background()
	s, _ := dueFixture(t)
	older := core.ReviewDirectiveEntry{Code: "D-0002", Verdict: core.SuggestReword, Reason: "too vague"}
	newer := core.ReviewDirectiveEntry{Code: "D-0002", Verdict: core.SuggestMerge, MergeInto: "D-0001", Reason: "says the same", Cites: core.Cites{Directives: []string{"D-0001"}}}
	for _, e := range []core.ReviewDirectiveEntry{older, newer} {
		if err := s.ReviewDirectiveRecommend(ctx, "", e, "", "a-model"); err != nil {
			t.Fatal(err)
		}
	}
	page := must(s.DirectiveBrowse(opCtx(), core.DirectiveBrowseRequest{State: core.DirectiveActive, Limit: 50}))(t)
	var withRec, without int
	for _, b := range page.Directives {
		switch {
		case b.Code == "D-0002" && b.Recommendation != nil:
			r := b.Recommendation
			if r.Verdict != core.SuggestMerge || r.MergeInto != "D-0001" || r.Reason != "says the same" || r.Agent != core.ReviewAgent ||
				r.Model != "a-model" || !slices.Equal(r.Cites.Directives, []string{"D-0001"}) || !r.At.Equal(reviewNow) {
				t.Errorf("the suggestion = %+v", r)
			}
			withRec++
		case b.Recommendation != nil:
			t.Errorf("directive %s carries a suggestion it was not given", b.Code)
		default:
			without++
		}
	}
	if withRec != 1 || without != 7 {
		t.Errorf("%d directives with a suggestion and %d without; want 1 and 7", withRec, without)
	}
	retired := must(s.DirectiveBrowse(opCtx(), core.DirectiveBrowseRequest{State: core.DirectiveRetired, Limit: 50}))(t)
	for _, b := range retired.Directives {
		if b.Recommendation != nil {
			t.Errorf("a retired directive carries a suggestion: %+v", b)
		}
	}
}

// directiveTargets is the targets the reply checks below are made against: D-0001 and D-0002 were put to the review,
// with D-0001, D-0002 and D-0099 in the evidence.
func directiveTargets() []core.ReviewDirectiveTarget {
	ev := []string{"D-0001", "D-0002", "D-0099"}
	return []core.ReviewDirectiveTarget{{Code: "D-0001", Evidence: ev}, {Code: "D-0002", Evidence: ev}}
}

// TestValidateReviewDirectiveOutput: a good reply gives its entries in order and lists the target it left out; every
// rule of the check refuses the whole reply, and the fault never makes the run write a good entry beside a bad one.
func TestValidateReviewDirectiveOutput(t *testing.T) {
	good := `{"entries":[
		{"code":"D-0001","verdict":"merge","merge_into":"D-0099","reason":"says the same","cites":{"directives":["D-0099"]}}]}`
	res := core.ValidateReviewDirectiveOutput(directiveTargets(), []byte(good))
	if !res.OK() || len(res.Entries) != 1 || res.Entries[0].MergeInto != "D-0099" || res.Entries[0].Verdict != core.SuggestMerge ||
		!slices.Equal(res.Entries[0].Cites.Directives, []string{"D-0099"}) || !slices.Equal(res.Missing, []string{"D-0002"}) {
		t.Fatalf("a good reply: %+v", res)
	}
	if res := core.ValidateReviewDirectiveOutput(directiveTargets(), []byte(`{"entries":[]}`)); !res.OK() || len(res.Missing) != 2 {
		t.Errorf("an empty entries array: %+v, want accepted with both missing", res)
	}

	entry := func(fields string) string {
		return `{"entries":[{"code":"D-0001","verdict":"reaffirm","reason":"r","cites":{"directives":[]}` + fields + `}]}`
	}
	cases := map[string]string{
		"not JSON":                    `nope`,
		"two documents":               good + good,
		"no entries":                  `{}`,
		"null entries":                `{"entries":null}`,
		"an unknown field":            entry(`,"extra":1`),
		"an unknown key of the reply": `{"entries":[],"directive_proposals":[]}`,
		"no code":                     `{"entries":[{"verdict":"reaffirm","reason":"r","cites":{"directives":[]}}]}`,
		"no verdict":                  `{"entries":[{"code":"D-0001","reason":"r","cites":{"directives":[]}}]}`,
		"no reason":                   `{"entries":[{"code":"D-0001","verdict":"reaffirm","cites":{"directives":[]}}]}`,
		"no cites":                    `{"entries":[{"code":"D-0001","verdict":"reaffirm","reason":"r"}]}`,
		"null cites directives":       `{"entries":[{"code":"D-0001","verdict":"reaffirm","reason":"r","cites":{"directives":null}}]}`,
		"an unknown code":             strings.Replace(entry(""), "D-0001", "D-0002x", 1),
		"a code not put to review":    strings.Replace(entry(""), "D-0001", "D-0099", 1),
		"a learning verdict":          strings.Replace(entry(""), "reaffirm", "accept", 1),
		"a blank reason":              strings.Replace(entry(""), `"r"`, `" "`, 1),
		"a long reason":               strings.Replace(entry(""), `"r"`, `"`+strings.Repeat("x", core.MaxReasonRunes+1)+`"`, 1),
		"a cite that is not a code":   strings.Replace(entry(""), `"directives":[]`, `"directives":["one"]`, 1),
		"a cite outside the evidence": strings.Replace(entry(""), `"directives":[]`, `"directives":["D-0500"]`, 1),
		"a cited learning":            strings.Replace(entry(""), `"directives":[]`, `"directives":[],"learnings":[3]`, 1),
		"a merge with no target":      strings.Replace(entry(""), "reaffirm", "merge", 1),
		"a merge into itself":         strings.Replace(entry(`,"merge_into":"D-0001"`), "reaffirm", "merge", 1),
		"a merge into a stranger":     strings.Replace(entry(`,"merge_into":"D-0500"`), "reaffirm", "merge", 1),
		"a merge into a non-code":     strings.Replace(entry(`,"merge_into":"x"`), "reaffirm", "merge", 1),
		"a target with no merge":      entry(`,"merge_into":"D-0099"`),
		"the same code twice":         `{"entries":[` + strings.Repeat(`{"code":"D-0001","verdict":"reaffirm","reason":"r","cites":{"directives":[]}},`, 1) + `{"code":"D-0001","verdict":"retire","reason":"r","cites":{"directives":[]}}]}`,
		"a good entry beside a bad":   `{"entries":[{"code":"D-0001","verdict":"reaffirm","reason":"r","cites":{"directives":[]}},{"code":"D-0002","verdict":"delete","reason":"r","cites":{"directives":[]}}]}`,
		"a reply over the size":       `{"entries":[],"pad":"` + strings.Repeat("x", 1<<20) + `"}`,
	}
	for name, raw := range cases {
		t.Run(name, func(t *testing.T) {
			res := core.ValidateReviewDirectiveOutput(directiveTargets(), []byte(raw))
			if res.OK() || len(res.Entries) != 0 || len(res.Faults) < 1 {
				t.Errorf("got %+v, want the whole reply refused with no entry", res)
			}
		})
	}
	// A null merge_into is the same as none for a verdict that is not merge.
	null := strings.Replace(entry(`,"merge_into":null`), "reaffirm", "reaffirm", 1)
	if res := core.ValidateReviewDirectiveOutput(directiveTargets(), []byte(null)); !res.OK() {
		t.Errorf("a null merge_into: %+v, want accepted", res)
	}
}

// TestDirectiveRubricAndSchemaAgreeWithCore: the verdict words of the directive rubric, in order, and the schema's verdict
// enum equal core.DirectiveSuggestions(); the length in the rubric's rule and in the schema is core's reason cap; the
// schema's properties are the json fields of the types the reply is read into, with merge_into the only optional one.
func TestDirectiveRubricAndSchemaAgreeWithCore(t *testing.T) {
	var got []core.DirectiveSuggestion
	for _, line := range strings.Split(review.DirectiveRubric, "\n") {
		if line = strings.TrimSpace(line); line == "" || strings.HasPrefix(line, "- Rule: ") {
			continue
		}
		m := rubricVerdictLine.FindStringSubmatch(line)
		if m == nil {
			t.Fatalf("directive rubric line %q is not a verdict bullet", line)
		}
		got = append(got, core.DirectiveSuggestion(m[1]))
	}
	if want := core.DirectiveSuggestions(); !slices.Equal(got, want) {
		t.Errorf("the directive rubric names verdicts %v, core accepts %v", got, want)
	}
	m := reasonRule.FindStringSubmatch(review.DirectiveRubric)
	if m == nil {
		t.Fatal("the directive rubric has no rule that gives the reason length")
	}
	if n, _ := strconv.Atoi(m[1]); n != core.MaxReasonRunes {
		t.Errorf("the directive rubric says %d characters, core's cap is %d runes", n, core.MaxReasonRunes)
	}

	type object struct {
		Required   []string                   `json:"required"`
		Properties map[string]json.RawMessage `json:"properties"`
	}
	var s struct {
		object
		Defs struct {
			Entry object `json:"entry"`
		} `json:"$defs"`
	}
	if err := json.Unmarshal([]byte(review.DirectiveOutputSchema), &s); err != nil {
		t.Fatal(err)
	}
	var verdict struct {
		Enum []core.DirectiveSuggestion `json:"enum"`
	}
	var reason struct {
		MaxLength int `json:"maxLength"`
	}
	var cites object
	props := s.Defs.Entry.Properties
	for key, into := range map[string]any{"verdict": &verdict, "reason": &reason, "cites": &cites} {
		if err := json.Unmarshal(props[key], into); err != nil {
			t.Fatalf("schema property %s: %v", key, err)
		}
	}
	if !slices.Equal(verdict.Enum, core.DirectiveSuggestions()) {
		t.Errorf("the schema's verdicts are %v, core accepts %v", verdict.Enum, core.DirectiveSuggestions())
	}
	if reason.MaxLength != core.MaxReasonRunes {
		t.Errorf("the schema's maxLength is %d, core's cap is %d", reason.MaxLength, core.MaxReasonRunes)
	}
	tags := func(v any) []string {
		var out []string
		typ := reflect.TypeOf(v)
		for i := 0; i < typ.NumField(); i++ {
			if name, _, _ := strings.Cut(typ.Field(i).Tag.Get("json"), ","); name != "" {
				out = append(out, name)
			}
		}
		slices.Sort(out)
		return out
	}
	names := func(o object) []string {
		var out []string
		for k := range o.Properties {
			out = append(out, k)
		}
		slices.Sort(out)
		return out
	}
	if !slices.Equal(names(s.object), tags(review.DirectiveOutput{})) || !slices.Equal(names(s.Defs.Entry), tags(review.DirectiveEntry{})) ||
		!slices.Equal(names(cites), tags(review.DirectiveCites{})) {
		t.Errorf("the schema's properties are not the json fields of review.DirectiveOutput, DirectiveEntry and DirectiveCites")
	}
	slices.Sort(s.Defs.Entry.Required)
	if want := []string{"cites", "code", "reason", "verdict"}; !slices.Equal(s.Defs.Entry.Required, want) {
		t.Errorf("required fields of an entry = %v, want %v (merge_into is optional)", s.Defs.Entry.Required, want)
	}
}
