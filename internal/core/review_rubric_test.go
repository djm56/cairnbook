package core_test

import (
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/djm56/cairnbook/internal/core"
	"github.com/djm56/cairnbook/internal/review"
)

// rubricVerdictLine matches a verdict bullet of the rubric, "- **<word>**: ", and captures the word.
var rubricVerdictLine = regexp.MustCompile(`^- \*\*([a-z]+)\*\*: `)

// TestRubricNamesEveryVerdictOnce checks that the verdict word that starts each line of
// review.Rubric, in order, equals core.Verdicts(): one line for each verdict core accepts, and none
// for a word core rejects. It fails when a verdict is added to or dropped from core.Verdicts
// without the rubric, or the reverse. It checks the words, not the wording of the rules.
//
// It lives here, as an external test of core, so that internal/review imports nothing from core
// (CONTRACT item 95): the dependency runs from this test into both packages, never between them.
func TestRubricNamesEveryVerdictOnce(t *testing.T) {
	var got []core.Suggestion
	for _, line := range strings.Split(review.Rubric, "\n") {
		// Blank lines and edge white space carry no verdict, so they are not a difference. A
		// "- Rule: " line is a rule that is not a verdict.
		if line = strings.TrimSpace(line); line == "" || strings.HasPrefix(line, "- Rule: ") {
			continue
		}
		m := rubricVerdictLine.FindStringSubmatch(line)
		if m == nil {
			t.Fatalf("rubric line %q is not a verdict bullet, \"- **word**: ...\"", line)
		}
		got = append(got, core.Suggestion(m[1]))
	}
	if want := core.Verdicts(); !slices.Equal(got, want) {
		t.Errorf("the rubric names verdicts %v, core accepts %v", got, want)
	}
}
