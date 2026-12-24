package review

import (
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/djm56/cairnbook/internal/core"
)

// commandFile is the plugin command that carries the rubric for an agent in a session, relative
// to this package.
const commandFile = "../../plugins/claude-code/commands/review-learnings.md"

// verdictLine matches a verdict bullet, "- **<word>**: ", and captures the word.
var verdictLine = regexp.MustCompile(`^- \*\*([a-z]+)\*\*: `)

// trimmedLines splits text into lines with the white space at each edge removed and the empty
// lines dropped, so the plugin's indentation under a numbered step does not count as a difference.
func trimmedLines(text string) []string {
	var out []string
	for _, line := range strings.Split(text, "\n") {
		if line = strings.TrimSpace(line); line != "" {
			out = append(out, line)
		}
	}
	return out
}

// containsRun reports whether run appears in lines as consecutive entries.
func containsRun(lines, run []string) bool {
	for i := 0; i+len(run) <= len(lines); i++ {
		if slices.Equal(lines[i:i+len(run)], run) {
			return true
		}
	}
	return false
}

// verdictLines returns the lines of lines that have the verdict-bullet shape, in order.
func verdictLines(lines []string) []string {
	var out []string
	for _, line := range lines {
		if verdictLine.MatchString(line) {
			out = append(out, line)
		}
	}
	return out
}

// readCommand returns the plugin command's lines, trimmed and without the empty ones.
func readCommand(t *testing.T) []string {
	t.Helper()
	raw, err := os.ReadFile(commandFile)
	if err != nil {
		t.Fatal(err)
	}
	return trimmedLines(string(raw))
}

// TestRubricIsInThePluginCommand checks that the plugin's /review-learnings command carries
// every line of Rubric, in order and word for word (indentation aside), as consecutive lines.
// It fails when a rubric line is edited in one copy only. It does not check the rest of the
// command; TestPluginHasNoOtherVerdictLine covers a verdict bullet added to the command alone.
func TestRubricIsInThePluginCommand(t *testing.T) {
	rubric := trimmedLines(Rubric)
	if len(rubric) == 0 {
		t.Fatal("the rubric is empty")
	}
	if !containsRun(readCommand(t), rubric) {
		t.Errorf("%s does not carry the rubric of internal/review/rubric.md word for word:\n%s", commandFile, Rubric)
	}
}

// TestPluginHasNoOtherVerdictLine checks that the verdict bullets anywhere in the plugin command
// are exactly the rubric's lines, in order, so a verdict bullet added to the command alone (after
// the rubric or elsewhere in the file) fails. It reads only lines of the "- **word**: " shape; a
// rule written in another shape is not checked.
func TestPluginHasNoOtherVerdictLine(t *testing.T) {
	got := verdictLines(readCommand(t))
	want := trimmedLines(Rubric)
	if !slices.Equal(got, want) {
		t.Errorf("the verdict bullets in %s differ from rubric.md\ncommand:\n%s\nrubric:\n%s",
			commandFile, strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

// TestRubricNamesEveryVerdictOnce checks that the verdict word that starts each rubric line, in
// order, equals core.Verdicts(): one line for each verdict core accepts, and none for a word core
// rejects. It fails when a verdict is added to or dropped from core.Verdicts without the rubric,
// or the reverse. It checks the words, not the wording of the rules.
func TestRubricNamesEveryVerdictOnce(t *testing.T) {
	var got []core.Suggestion
	for _, line := range trimmedLines(Rubric) {
		m := verdictLine.FindStringSubmatch(line)
		if m == nil {
			t.Fatalf("rubric line %q is not a verdict bullet, \"- **word**: ...\"", line)
		}
		got = append(got, core.Suggestion(m[1]))
	}
	if want := core.Verdicts(); !slices.Equal(got, want) {
		t.Errorf("the rubric names verdicts %v, core accepts %v", got, want)
	}
}
