package cli

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/djm56/cairnbook/internal/core"
	"github.com/djm56/cairnbook/internal/identity"
)

// sampleWarning is a warning as core raises it: a field and a kind, and a message that names
// them and no value.
func sampleWarning() core.Warning {
	return core.Warning{
		Code: core.CodePossibleSecret, Field: "body", Kind: "github-token",
		Message: "body looks like it holds a secret (github-token). It was saved as written.",
	}
}

// TestLearningAddPrintsWarningsToStderr checks the CLI's choice: in the human form a warning is a
// line "warning: ..." on stderr after the result, the result on stdout is unchanged, and the exit
// code is still 0, because the write succeeded.
func TestLearningAddPrintsWarningsToStderr(t *testing.T) {
	t.Setenv(identity.EnvAgent, "")
	want := sampleLearning()
	want.Warnings = []core.Warning{sampleWarning()}
	svc := &fakeLearning{added: &want}
	code, out, errOut, _ := learningRun(svc, strings.NewReader(""),
		"add", "--kind", "finding", "--title", "t", "--body", "b", "--agent", "hicks")
	if code != 0 {
		t.Fatalf("exit %d, want 0: the write succeeded", code)
	}
	if errOut != "warning: "+sampleWarning().Message+"\n" {
		t.Errorf("stderr = %q, want one warning line", errOut)
	}
	if strings.Contains(out, "warning") {
		t.Errorf("stdout holds the warning: %q", out)
	}
}

// TestLearningAddJSONCarriesWarningsAndPrintsNone checks that with --json the warnings are part of
// the one object on stdout, and nothing extra goes to stderr.
func TestLearningAddJSONCarriesWarningsAndPrintsNone(t *testing.T) {
	t.Setenv(identity.EnvAgent, "")
	want := sampleLearning()
	want.Warnings = []core.Warning{sampleWarning()}
	svc := &fakeLearning{added: &want}
	code, out, errOut, _ := learningRun(svc, strings.NewReader(""),
		"add", "--kind", "finding", "--title", "t", "--body", "b", "--agent", "hicks", "--json")
	if code != 0 || errOut != "" || !oneLine(out) {
		t.Fatalf("exit %d, stderr %q, stdout %q", code, errOut, out)
	}
	var got core.Learning
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatal(err)
	}
	if len(got.Warnings) != 1 || got.Warnings[0].Kind != "github-token" {
		t.Errorf("decoded warnings = %+v, want the one the server gave", got.Warnings)
	}
}
