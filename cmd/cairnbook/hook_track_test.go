package main

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/djm56/cairnbook/internal/identity"
)

// trackProject is serverProject with a track key, or none when track is empty.
func trackProject(t *testing.T, url, track string) string {
	t.Helper()
	dir := agentProject(t)
	content := "project = \"acme-api\"\nserver = \"" + url + "\"\n"
	if track != "" {
		content += "track = \"" + track + "\"\n"
	}
	writeFile(t, dir, ".cairnbook.toml", content)
	return dir
}

// TestResolveTrackLevels checks the track key: missing is nudge, each of the three is taken as written, and any other
// value is an error that still gives nudge, so a hook falls back to the level that blocks nothing (#299).
func TestResolveTrackLevels(t *testing.T) {
	for _, c := range []struct {
		value string
		want  identity.Track
		bad   bool
	}{
		{"", identity.TrackNudge, false},
		{"nudge", identity.TrackNudge, false},
		{"enforce", identity.TrackEnforce, false},
		{"off", identity.TrackOff, false},
		{"strict", identity.TrackNudge, true},
	} {
		dir := trackProject(t, "http://127.0.0.1:1", c.value)
		got, err := identity.ResolveTrack(dir)
		if got != c.want || (err != nil) != c.bad {
			t.Errorf("track %q: got %q, err %v; want %q, error %v", c.value, got, err, c.want, c.bad)
		}
	}
	if got, err := identity.ResolveTrack(t.TempDir()); got != identity.TrackNudge || err != nil {
		t.Errorf("no project file: got %q, %v; want nudge and no error", got, err)
	}
}

// TestPromptSubmitWithNoTaskSaysWorkStartsWithATask checks the nudge with no active task: one paragraph that names the
// project, says work starts with recall and task_start, and says a question needs no task.
func TestPromptSubmitWithNoTaskSaysWorkStartsWithATask(t *testing.T) {
	_, url := newServer(t, nil)
	trackProject(t, url, "")
	code, stdout, stderr := runCmd(t, "hook", "prompt-submit")
	if code != 0 || stderr != "" {
		t.Fatalf("exit %d, stderr %q: want 0 and nothing on stderr", code, stderr)
	}
	for _, want := range []string{"no task is active in acme-api", "call recall with the goal, then task_start", "learning_add", "needs no task", "Pass your own name as agent"} {
		if !strings.Contains(stdout, want) {
			t.Errorf("prompt-submit does not say %q:\n%s", want, stdout)
		}
	}
}

// TestPromptSubmitNamesTheActiveTask checks the nudge with an active task: it names the task and its id, so the prompt's
// work is recorded on it, and it uses CAIRNBOOK_AGENT as the agent name when that is set.
func TestPromptSubmitNamesTheActiveTask(t *testing.T) {
	local, url := newServer(t, nil)
	trackProject(t, url, "nudge")
	id := seedTask(t, local, "acme-api")
	t.Setenv(identity.EnvAgent, "mac2-claude")
	code, stdout, _ := runCmd(t, "hook", "prompt-submit")
	if code != 0 {
		t.Fatalf("exit %d", code)
	}
	for _, want := range []string{`task "Wire the export" (` + id + `) is active in acme-api`, "Record this prompt's work on it", "learning_add", "Use mac2-claude as agent"} {
		if !strings.Contains(stdout, want) {
			t.Errorf("prompt-submit does not say %q:\n%s", want, stdout)
		}
	}
}

// TestTrackHooksAtOffAreQuiet checks track = "off": prompt-submit and pre-tool-use print nothing and make no call.
func TestTrackHooksAtOffAreQuiet(t *testing.T) {
	var seen []string
	_, url := newServer(t, &seen)
	trackProject(t, url, "off")
	for _, event := range []string{"prompt-submit", "pre-tool-use"} {
		code, stdout, stderr := runCmd(t, "hook", event)
		if code != 0 || stdout != "" || stderr != "" {
			t.Errorf("%s at off: exit %d, stdout %q, stderr %q; want 0 and nothing", event, code, stdout, stderr)
		}
	}
	if len(seen) != 0 {
		t.Errorf("the hooks made calls at off: %q", seen)
	}
}

// TestPreToolUseAtNudgeAllows checks the default track: pre-tool-use prints nothing, so the tool runs, and makes no call.
func TestPreToolUseAtNudgeAllows(t *testing.T) {
	var seen []string
	_, url := newServer(t, &seen)
	trackProject(t, url, "")
	code, stdout, stderr := runCmd(t, "hook", "pre-tool-use")
	if code != 0 || stdout != "" || stderr != "" || len(seen) != 0 {
		t.Errorf("exit %d, stdout %q, stderr %q, calls %q; want 0, nothing and no call", code, stdout, stderr, seen)
	}
}

// TestPreToolUseAtEnforceDeniesWithNoTask checks track = "enforce": with no active task the hook prints one PreToolUse
// deny whose reason names task_start; with a task it prints nothing, so the tool runs.
func TestPreToolUseAtEnforceDeniesWithNoTask(t *testing.T) {
	local, url := newServer(t, nil)
	trackProject(t, url, "enforce")
	code, stdout, stderr := runCmd(t, "hook", "pre-tool-use")
	if code != 0 || stderr != "" {
		t.Fatalf("exit %d, stderr %q", code, stderr)
	}
	var d guardDecision
	if err := json.Unmarshal([]byte(stdout), &d); err != nil {
		t.Fatalf("stdout is not JSON: %v\n%s", err, stdout)
	}
	h := d.HookSpecificOutput
	if h.HookEventName != "PreToolUse" || h.PermissionDecision != "deny" || !strings.Contains(h.PermissionDecisionReason, "task_start") {
		t.Errorf("decision %+v, want a PreToolUse deny that names task_start", h)
	}
	if !guardOutputOK([]byte(stdout)) {
		t.Errorf("doctor would not accept the guard's output: %s", stdout)
	}

	seedTask(t, local, "acme-api")
	if code, stdout, _ := runCmd(t, "hook", "pre-tool-use"); code != 0 || stdout != "" {
		t.Errorf("with an active task: exit %d, stdout %q; want 0 and nothing, so the tool runs", code, stdout)
	}
}

// TestTrackHooksFailOpen checks that with no server the track hooks exit 0 and print nothing on stdout, even at
// enforce, so a server that is down never blocks a prompt or an edit.
func TestTrackHooksFailOpen(t *testing.T) {
	trackProject(t, "http://127.0.0.1:1", "enforce")
	for _, event := range []string{"prompt-submit", "pre-tool-use"} {
		code, stdout, stderr := runCmd(t, "hook", event)
		if code != 0 || stdout != "" || stderr == "" {
			t.Errorf("%s with no server: exit %d, stdout %q, stderr %q; want 0, nothing on stdout and the reason on stderr", event, code, stdout, stderr)
		}
	}
}

// TestTrackHooksTakeABadLevelAsNudge checks a track value the hooks cannot read: it is reported on stderr and taken as
// nudge, so pre-tool-use does not block and prompt-submit still nudges.
func TestTrackHooksTakeABadLevelAsNudge(t *testing.T) {
	_, url := newServer(t, nil)
	trackProject(t, url, "strict")
	code, stdout, stderr := runCmd(t, "hook", "pre-tool-use")
	if code != 0 || stdout != "" || !strings.Contains(stderr, `taken as track = "nudge"`) {
		t.Errorf("pre-tool-use: exit %d, stdout %q, stderr %q", code, stdout, stderr)
	}
	if _, stdout, _ := runCmd(t, "hook", "prompt-submit"); !strings.Contains(stdout, "no task is active") {
		t.Errorf("prompt-submit at a bad level does not nudge: %q", stdout)
	}
}
