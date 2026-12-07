package conformance

import (
	"os"
	"os/exec"
	"strings"
	"testing"

	"github.com/djm56/cairnbook/internal/core"
)

// runnerChild names the runner scenario a child test process runs. The parent sets it, runs this test
// binary again on TestRunnerChild alone, and reads the child's exit and output: a run that RunWith fails
// cannot be observed from inside the same test without failing that test.
const runnerChild = "CAIRNBOOK_CONFORMANCE_RUNNER_CHILD"

// runnerScenarios are the stub runs the child process makes, by name. Each is runCases, the loop RunWith
// calls, over one stub case.
var runnerScenarios = map[string]func(t *testing.T){
	// The case fails for a reason its deferral names, so the run passes and the case is skipped.
	"matched": func(t *testing.T) {
		runCases(t, []Case{{Name: "stub/fails", Run: func(t T, _ core.Service) { t.Errorf("the known gap") }}},
			stubService, map[string]Deferral{"stub/fails": {Reason: "not built", Match: []string{"known gap"}}})
	},
	// The case fails for a reason its deferral does not name, so the run fails.
	"unmatched": func(t *testing.T) {
		runCases(t, []Case{{Name: "stub/fails", Run: func(t T, _ core.Service) {
			t.Errorf("the known gap")
			t.Errorf("a different fault")
		}}}, stubService, map[string]Deferral{"stub/fails": {Reason: "not built", Match: []string{"known gap"}}})
	},
	// The deferral names no failure at all, so the run fails even though the case fails as expected.
	"empty-match": func(t *testing.T) {
		runCases(t, []Case{{Name: "stub/fails", Run: func(t T, _ core.Service) { t.Errorf("the known gap") }}},
			stubService, map[string]Deferral{"stub/fails": {Reason: "not built"}})
	},
}

func stubService(*testing.T) core.Service { return core.Unimplemented{} }

// TestRunnerChild runs one scenario of runnerScenarios when the parent asks for it, and does nothing in a
// normal run.
func TestRunnerChild(t *testing.T) {
	name := os.Getenv(runnerChild)
	if name == "" {
		t.Skip("run only as the child of TestRunWithFailsOnAnUnmatchedFailure")
	}
	run, ok := runnerScenarios[name]
	if !ok {
		t.Fatalf("no runner scenario %q", name)
	}
	run(t)
}

// runScenario runs the scenario in a child test process and returns whether the child passed, with its
// output.
func runScenario(t *testing.T, name string) (bool, string) {
	t.Helper()
	cmd := exec.Command(os.Args[0], "-test.run=^TestRunnerChild$", "-test.v")
	cmd.Env = append(os.Environ(), runnerChild+"="+name)
	out, err := cmd.CombinedOutput()
	if err != nil {
		if _, isExit := err.(*exec.ExitError); !isExit {
			t.Fatalf("run the child for %q: %v", name, err)
		}
	}
	return err == nil, string(out)
}

// TestRunWithFailsOnAnUnmatchedFailure checks the loop in RunWith end to end (#196): a deferred case that
// fails for a reason its deferral does not name fails the run, and so does a deferral with no match. A
// case that fails only the way its deferral says passes the run as a skip, so the child can pass at all.
func TestRunWithFailsOnAnUnmatchedFailure(t *testing.T) {
	if os.Getenv(runnerChild) != "" {
		t.Skip("the child runs TestRunnerChild only")
	}
	if passed, out := runScenario(t, "matched"); !passed || !strings.Contains(out, "deferred: not built") {
		t.Errorf("a deferred case failing as its match says: passed %v, want a pass with the case skipped; output:\n%s", passed, out)
	}
	if passed, out := runScenario(t, "unmatched"); passed || !strings.Contains(out, "fails for another reason") || !strings.Contains(out, "a different fault") {
		t.Errorf("a deferred case failing for another reason: passed %v, want the run failed naming the fault; output:\n%s", passed, out)
	} else if strings.Contains(out, "names (\"[known gap]\"): the known gap") {
		t.Errorf("the failure its deferral names was reported as another reason; output:\n%s", out)
	}
	if passed, out := runScenario(t, "empty-match"); passed || !strings.Contains(out, "names no failure it must match") {
		t.Errorf("a deferral with no match: passed %v, want the run failed for the empty match; output:\n%s", passed, out)
	}
}
