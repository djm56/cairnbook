package reviewrun

import (
	"encoding/json"
	"go/ast"
	"go/parser"
	"go/token"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/djm56/cairnbook/internal/core"
)

// stopConstants reads run.go and returns the value of every top-level string constant whose name is "stop" and an
// upper-case letter onward (stopOff, stopTokens, ...). It reads the source rather than a list written here, so a
// stop constant added to run.go is found without anyone editing this test.
func stopConstants(t *testing.T) []string {
	t.Helper()
	f, err := parser.ParseFile(token.NewFileSet(), "run.go", nil, 0)
	if err != nil {
		t.Fatalf("run.go does not parse: %v", err)
	}
	var out []string
	for _, decl := range f.Decls {
		gd, ok := decl.(*ast.GenDecl)
		if !ok || gd.Tok != token.CONST {
			continue
		}
		for _, spec := range gd.Specs {
			vs := spec.(*ast.ValueSpec)
			for i, name := range vs.Names {
				rest, found := strings.CutPrefix(name.Name, "stop")
				if !found || rest == "" || rest[0] < 'A' || rest[0] > 'Z' {
					continue
				}
				lit, ok := vs.Values[i].(*ast.BasicLit)
				if !ok || lit.Kind != token.STRING {
					t.Fatalf("%s is not a string literal; the history cannot be checked against it", name.Name)
				}
				v, err := strconv.Unquote(lit.Value)
				if err != nil {
					t.Fatalf("%s: %v", name.Name, err)
				}
				out = append(out, v)
			}
		}
	}
	return out
}

// TestStopWordsAreTheOnesTheRunHistoryReads: the run history (core.ReviewRunList) shows a stop word only when it
// is one of core.ReviewStopWords, so a word added here and not there would vanish from the page. The words come
// from the stop constants of run.go, read from its source, and are held to the same set.
func TestStopWordsAreTheOnesTheRunHistoryReads(t *testing.T) {
	mine := stopConstants(t)
	if len(mine) == 0 {
		t.Fatal("no stop constants found in run.go; the test's reading of the source is wrong")
	}
	theirs := core.ReviewStopWords()
	slices.Sort(mine)
	slices.Sort(theirs)
	if !slices.Equal(mine, theirs) {
		t.Errorf("the run's stop words are %v and the history reads %v; keep core's reviewStopWords the same", mine, theirs)
	}
}

// TestRunHistoryReadsEveryCountOfDetail: a Detail with every count non-zero (each a distinct value), marshaled as
// the run reports it, comes out of core's decoder with each count the history shows: the learning counts, the
// tokens and cost, the directive proposals written and refused, and six counts of the directive review (its calls,
// the directives sent, the suggestions written, the writes core refused, the directives a valid reply left out and
// the not-reached flag), which the history shows beside the learning figures so that no total mixes the two. The
// counts the history does not show (Faults, Unchanged, HeldBack, BackedOff, Decisions, DecisionsDropped,
// ProposalsLimit, ProposalsProposed, ProposalsDropped and ProposalsCovered, and the other seven counts of the
// directive review) are filled in too and
// must not leak into any field. A JSON tag changed on
// one side only would give a zero here instead of a silently blank column on the page.
func TestRunHistoryReadsEveryCountOfDetail(t *testing.T) {
	d := Detail{
		Stopped: stopTokens, Projects: 2, Calls: 3, Learnings: 4, Suggestions: 5,
		RefusedReplies: 6, Faults: 7, Missing: 8, WriteErrors: 9, ReadErrors: 10,
		Unchanged: 11, HeldBack: 12, BackedOff: 13,
		InputTokens: 14, OutputTokens: 15, CostNano: 16, CostLimits: "priced",
		ProposalsLimit: 17, ProposalsProposed: 18, ProposalsWritten: 19, ProposalsDropped: 20, ProposalsCovered: 21,
		ProposalErrors: 22,
		DirectiveCalls: 23, DirectivesSent: 24, DirectiveSuggestions: 25, DirectivesUnchanged: 26, DirectivesHeldBack: 27,
		DirectivesCapped: 28, DirectivesMissing: 29, DirectiveWriteErrors: 30,
		DirectivesBackedOff: 31, DirectiveCallsSkipped: 32, DirectiveContextLeftOut: 33, DirectivesLeftOutByFit: 36,
		// A flag, 0 or 1: core clamps it to 1, so it cannot take a distinct value like the others.
		DirectiveCallsNotReached: 1,
		Decisions:                34, DecisionsDropped: 35,
	}
	b, err := json.Marshal(d)
	if err != nil {
		t.Fatal(err)
	}
	got := core.DecodeReviewRunDetail(string(b))
	want := core.ReviewRunInfo{
		Stopped: stopTokens, Projects: 2, Calls: 3, Learnings: 4, Suggestions: 5,
		RefusedReplies: 6, Missing: 8, WriteErrors: 9, ReadErrors: 10,
		ProposalsWritten: 19, ProposalErrors: 22,
		DirectiveCalls: 23, DirectivesSent: 24, DirectiveSuggestions: 25, DirectiveWriteErrors: 30, DirectivesMissing: 29,
		DirectiveCallsNotReached: 1,
		InputTokens:              14, OutputTokens: 15, Priced: true, CostNano: 16,
	}
	if got != want {
		t.Errorf("the history decoded %+v from a full Detail, want %+v", got, want)
	}
}
