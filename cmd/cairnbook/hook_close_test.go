package main

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/djm56/cairnbook/internal/core"
)

// closeHookProject points the commands at the test server for acme-api, and hands post-close an event that names id.
func closeHookProject(t *testing.T, url, id string) {
	t.Helper()
	useDir(t, t.TempDir())
	t.Setenv("CAIRNBOOK_SERVER", url)
	t.Setenv("CAIRNBOOK_PROJECT", "acme-api")
	setCloseEvent(t, `{"hook_event_name":"PostToolUse","tool_name":"mcp__plugin_cairnbook_cairnbook__task_close","tool_input":{"id":"`+id+`","outcome":"done"}}`)
}

// setCloseEvent makes event what post-close reads on stdin, for this test.
func setCloseEvent(t *testing.T, event string) {
	t.Helper()
	old := hookStdin
	hookStdin = strings.NewReader(event)
	t.Cleanup(func() { hookStdin = old })
}

// addLearning proposes a learning in acme-api, with the task when task is not empty, and returns its id.
func addLearning(t *testing.T, local *core.Local, task, title string) int64 {
	t.Helper()
	l, err := local.LearningAdd(callerFor("acme-api"), core.LearningAddRequest{
		TaskID: task, Kind: core.LearningFinding, Title: title, Body: title + ".",
	})
	if err != nil {
		t.Fatalf("learning_add %q: %v", title, err)
	}
	return l.ID
}

// closeReviewText decodes post-close's output and returns the text it adds to the agent's context.
func closeReviewText(t *testing.T, stdout string) string {
	t.Helper()
	var c closeContext
	if err := json.Unmarshal([]byte(stdout), &c); err != nil {
		t.Fatalf("post-close printed %q, not JSON: %v", stdout, err)
	}
	if c.HookSpecificOutput.HookEventName != "PostToolUse" {
		t.Errorf("hookEventName %q, want PostToolUse", c.HookSpecificOutput.HookEventName)
	}
	return c.HookSpecificOutput.AdditionalContext
}

// TestPostCloseNamesTheLearningsWaiting checks the at-close review (#312): after a close, the hook names the proposed
// learnings with no suggestion, and leaves out those proposed with the closed task, those with a suggestion and those
// deferred. It asks for learning_recommend citing the task, and forbids a suggestion on the task's own learnings.
func TestPostCloseNamesTheLearningsWaiting(t *testing.T) {
	local, url := newServer(t, nil)
	earlier := seedClosedTask(t, local, "acme-api", "Earlier task")
	waiting := addLearning(t, local, earlier, "Waiting for a suggestion")
	suggested := addLearning(t, local, earlier, "Already suggested")
	deferred := addLearning(t, local, "", "Deferred by the operator")
	if _, err := local.LearningRecommend(callerFor("acme-api"), core.LearningRecommendRequest{
		ID: suggested, Verdict: core.SuggestAccept, Reason: "Seen again.", Cites: core.Cites{Tasks: []string{earlier}},
	}); err != nil {
		t.Fatalf("learning_recommend: %v", err)
	}
	op := core.WithCaller(context.Background(), core.Caller{Role: core.RoleOperator, Agent: "donovan"})
	if _, err := local.LearningDecide(op, core.LearningDecideRequest{ID: deferred, Status: core.LearningDeferred, Note: "Later."}); err != nil {
		t.Fatalf("defer: %v", err)
	}
	closed := seedClosedTask(t, local, "acme-api", "This task")
	own := addLearning(t, local, closed, "Proposed in this task")
	closeHookProject(t, url, closed)

	code, stdout, stderr := runCmd(t, "hook", "post-close")
	if code != 0 || stderr != "" {
		t.Fatalf("exit %d, stderr %q: want 0 and nothing on stderr", code, stderr)
	}
	text := closeReviewText(t, stdout)
	for _, want := range []string{
		"task " + closed + " is closed. 1 proposed learning has no suggested decision in acme-api:",
		fmt.Sprintf("- #%d finding: Waiting for a suggestion\n", waiting),
		"call learning_recommend", "cite task " + closed, "Never suggest a decision on a learning proposed in this task.",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("the review does not say %q:\n%s", want, text)
		}
	}
	for _, id := range []int64{suggested, deferred, own} {
		if strings.Contains(text, fmt.Sprintf("#%d ", id)) {
			t.Errorf("the review names #%d, which it should leave out:\n%s", id, text)
		}
	}
}

// TestPostCloseCountsPastTen checks that the review names ten learnings and counts the rest.
func TestPostCloseCountsPastTen(t *testing.T) {
	local, url := newServer(t, nil)
	earlier := seedClosedTask(t, local, "acme-api", "Earlier task")
	for i := range 12 {
		addLearning(t, local, earlier, fmt.Sprintf("Finding %d", i))
	}
	closed := seedClosedTask(t, local, "acme-api", "This task")
	closeHookProject(t, url, closed)

	_, stdout, _ := runCmd(t, "hook", "post-close")
	text := closeReviewText(t, stdout)
	if !strings.Contains(text, "12 proposed learnings have") || !strings.Contains(text, "- and 2 more") {
		t.Errorf("the review does not count 12 and name 2 more:\n%s", text)
	}
	if n := strings.Count(text, "\n- #"); n != 10 {
		t.Errorf("the review names %d learnings, want 10:\n%s", n, text)
	}
}

// TestPostCloseIsSilent checks the cases that print nothing and exit 0: nothing waiting, a task that is still open, an
// event that is not JSON or names no task, and no server. Each but the first says why on stderr.
func TestPostCloseIsSilent(t *testing.T) {
	local, url := newServer(t, nil)
	closed := seedClosedTask(t, local, "acme-api", "This task")
	addLearning(t, local, closed, "Proposed in this task")
	open := seedTask(t, local, "acme-api")

	closeHookProject(t, url, closed)
	if code, stdout, stderr := runCmd(t, "hook", "post-close"); code != 0 || stdout != "" || stderr != "" {
		t.Errorf("nothing waiting: exit %d, stdout %q, stderr %q: want 0 and nothing printed", code, stdout, stderr)
	}
	for name, c := range map[string]struct{ event, url, stderr string }{
		"an open task":  {`{"tool_input":{"id":"` + open + `"}}`, url, "is active, not closed"},
		"not JSON":      {`task_close`, url, "the event is not JSON"},
		"no task id":    {`{"tool_input":{}}`, url, "the event names no task id"},
		"no server":     {`{"tool_input":{"id":"` + closed + `"}}`, "http://127.0.0.1:1", "no review asked"},
		"an empty pipe": {``, url, "the event is not JSON"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Setenv("CAIRNBOOK_SERVER", c.url)
			setCloseEvent(t, c.event)
			code, stdout, stderr := runCmd(t, "hook", "post-close")
			if code != 0 || stdout != "" || !strings.Contains(stderr, c.stderr) {
				t.Errorf("exit %d, stdout %q, stderr %q: want 0, nothing on stdout and %q", code, stdout, stderr, c.stderr)
			}
		})
	}
	if code, _, stderr := runCmd(t, "hook", "post-close", "extra"); code != 2 || stderr == "" {
		t.Errorf("post-close extra: exit %d, stderr %q: want 2 and a message", code, stderr)
	}
}
