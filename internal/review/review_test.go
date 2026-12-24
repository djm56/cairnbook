package review

import (
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/djm56/cairnbook/internal/core"
)

// commandFile is the plugin command that carries the rubric for an agent in a session, relative
// to this package.
const commandFile = "../../plugins/claude-code/commands/review-learnings.md"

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

// TestRubricIsInThePluginCommand checks that the plugin's /review-learnings command carries
// every line of Rubric, in order and word for word (indentation aside). It fails when either
// copy is edited alone.
func TestRubricIsInThePluginCommand(t *testing.T) {
	raw, err := os.ReadFile(commandFile)
	if err != nil {
		t.Fatal(err)
	}
	rubric := trimmedLines(Rubric)
	if len(rubric) == 0 {
		t.Fatal("the rubric is empty")
	}
	if !containsRun(trimmedLines(string(raw)), rubric) {
		t.Errorf("%s does not carry the rubric of internal/review/rubric.md word for word:\n%s", commandFile, Rubric)
	}
}

// TestRubricNamesEveryVerdictOnce checks that the rubric gives one line to each suggestion
// verdict core accepts, and to nothing else, so a verdict added to or dropped from core cannot
// leave the rubric behind.
func TestRubricNamesEveryVerdictOnce(t *testing.T) {
	want := []core.Suggestion{core.SuggestAccept, core.SuggestReject, core.SuggestSupersede, core.SuggestDefer}
	lines := trimmedLines(Rubric)
	if len(lines) != len(want) {
		t.Fatalf("the rubric has %d lines, want %d (one per verdict)", len(lines), len(want))
	}
	for i, v := range want {
		if prefix := "- **" + string(v) + "**: "; !strings.HasPrefix(lines[i], prefix) {
			t.Errorf("line %d is %q, want it to start %q", i+1, lines[i], prefix)
		}
	}
}
