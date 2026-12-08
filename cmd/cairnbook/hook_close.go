package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"runtime/debug"
	"strings"

	"github.com/djm56/cairnbook/internal/cli"
	"github.com/djm56/cairnbook/internal/core"
	"github.com/djm56/cairnbook/internal/identity"
)

// hookStdin is what post-close reads the client's event from. It is a variable so a test can hand it an event.
var hookStdin io.Reader = os.Stdin

// closeReviewShown is how many learnings post-close names. The rest are counted, so the block stays short.
const closeReviewShown = 10

// closeReviewPages bounds how many pages of proposed learnings post-close reads, at 100 a page. A project with
// more waits on the operator's review, not on one closing agent.
const closeReviewPages = 5

// closeEvent is the part of Claude Code's PostToolUse event that post-close reads: the id task_close was given.
type closeEvent struct {
	ToolInput struct {
		ID string `json:"id"`
	} `json:"tool_input"`
}

// closeContext is the PostToolUse answer that adds text to the agent's context.
type closeContext struct {
	HookSpecificOutput struct {
		HookEventName     string `json:"hookEventName"`
		AdditionalContext string `json:"additionalContext"`
	} `json:"hookSpecificOutput"`
}

// runCloseHook is `cairnbook hook post-close` (#312): the at-close review. Claude Code runs it after task_close
// returns. It reads the task id from the event on stdin, checks that the task is closed, and lists the project's
// proposed learnings that are not deferred, have no suggested decision, and were not proposed with that task. When
// some are left, it asks the agent to suggest a decision on each one its work touched, citing the task.
//
// review = "manual" in .cairnbook.toml turns it off: it reads only the project file, makes no call and prints
// nothing. A review value it cannot read is reported on stderr and taken as "auto".
//
// It fails open like the other hooks: once its arguments are right it exits 0, and anything that goes wrong (no
// event, no project, no server, a close that did not happen, a panic) prints nothing on stdout and the reason on
// stderr. Its calls are reads.
func runCloseHook(args []string, stdin io.Reader, stdout, stderr io.Writer) (code int) {
	const event, nothing = "post-close", "no review asked"
	if len(args) > 0 {
		fmt.Fprintf(stderr, "cairnbook hook %s: takes no arguments, got %q\n", event, args)
		return 2
	}
	defer func() {
		if p := recover(); p != nil {
			fmt.Fprintf(stderr, "cairnbook hook %s: %s: an internal fault: %v\n%s", event, nothing, p, debug.Stack())
			code = 0
		}
	}()
	fail := func(format string, a ...any) int {
		fmt.Fprintf(stderr, "cairnbook hook %s: %s: %s\n", event, nothing, fmt.Sprintf(format, a...))
		return 0
	}
	wd, err := workDir()
	if err != nil {
		return fail("the working directory: %v", err)
	}
	review, err := identity.ResolveReview(wd)
	if err != nil {
		fmt.Fprintf(stderr, "cairnbook hook %s: %s; taken as review = \"auto\"\n", event, reason(err))
	}
	if review == identity.ReviewManual {
		return 0
	}
	raw, err := io.ReadAll(io.LimitReader(stdin, 1<<20))
	if err != nil {
		return fail("reading the event: %v", err)
	}
	var ev closeEvent
	if err := json.Unmarshal(raw, &ev); err != nil {
		return fail("the event is not JSON: %v", err)
	}
	id := strings.TrimSpace(ev.ToolInput.ID)
	if id == "" {
		return fail("the event names no task id")
	}
	t, err := dial(wd, hookTimeout)
	if err != nil {
		return fail("%s", reason(err))
	}
	d, err := t.svc.TaskGet(t.ctx, core.TaskGetRequest{ID: id, Section: core.SectionBrief})
	if err != nil {
		return fail("%s", reason(err))
	}
	if !d.Task.Status.Terminal() {
		return fail("task %s is %s, not closed", cli.Plain(id), cli.Plain(string(d.Task.Status)))
	}
	waiting, err := unsuggested(t, id)
	if err != nil {
		return fail("%s", reason(err))
	}
	if len(waiting) == 0 {
		return 0
	}
	var out bytes.Buffer
	if err := writeCloseReview(&out, t, id, waiting); err != nil {
		return fail("%v", err)
	}
	_, _ = stdout.Write(out.Bytes())
	return 0
}

// unsuggested lists the project's proposed learnings, newest first, that are not deferred, have no suggested
// decision, and were not proposed with the task closed.
func unsuggested(t *target, closed string) ([]core.Learning, error) {
	notDeferred := false
	req := core.LearningListRequest{Status: []core.LearningStatus{core.LearningProposed}, Deferred: &notDeferred, Limit: 100}
	var out []core.Learning
	for range closeReviewPages {
		page, err := t.svc.LearningList(t.ctx, req)
		if err != nil {
			return nil, err
		}
		for _, l := range page.Learnings {
			if l.Recommendation == nil && l.TaskID != closed {
				out = append(out, l)
			}
		}
		if page.Next == "" {
			break
		}
		req.Cursor = page.Next
	}
	return out, nil
}

// writeCloseReview writes the PostToolUse answer: the learnings waiting, at most closeReviewShown of them, and the
// rule for suggesting a decision at close.
func writeCloseReview(w io.Writer, t *target, task string, waiting []core.Learning) error {
	var b strings.Builder
	n := len(waiting)
	noun := "learnings have"
	if n == 1 {
		noun = "learning has"
	}
	fmt.Fprintf(&b, "Cairnbook: task %s is closed. %d proposed %s no suggested decision in %s:\n", cli.Plain(task), n, noun, t.project.Name)
	for i, l := range waiting {
		if i == closeReviewShown {
			fmt.Fprintf(&b, "- and %d more (learning_list with status proposed)\n", n-closeReviewShown)
			break
		}
		fmt.Fprintf(&b, "- #%d %s: %s\n", l.ID, cli.Plain(string(l.Kind)), cli.Plain(l.Title))
	}
	fmt.Fprintf(&b, "For each one this task's work confirmed, contradicted or replaced, call learning_recommend: accept, reject, defer, or supersede by another, with the reason, and cite task %s. Skip the ones your work did not touch. Never suggest a decision on a learning proposed in this task. %s",
		cli.Plain(task), agentRule(t))
	var c closeContext
	c.HookSpecificOutput.HookEventName = "PostToolUse"
	c.HookSpecificOutput.AdditionalContext = b.String()
	enc, err := json.Marshal(c)
	if err != nil {
		return err
	}
	_, err = w.Write(append(enc, '\n'))
	return err
}
