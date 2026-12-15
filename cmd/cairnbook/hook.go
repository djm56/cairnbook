package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"runtime/debug"
	"time"

	"github.com/djm56/cairnbook/internal/cli"
	"github.com/djm56/cairnbook/internal/core"
	"github.com/djm56/cairnbook/internal/identity"
)

// hookTimeout bounds the one call a hook makes. A hook that waits on a server that does not answer holds
// up the session or the turn, so it gives up well before the client's default of 30 seconds. It is a
// variable so a test can wait on a server that never answers, rather than the real five seconds.
var hookTimeout = 5 * time.Second

// hookWriter writes what one hook prints for the active task it has read. It writes nothing when it has
// nothing to say. It returns an error when what it would print cannot be built, and then the hook prints
// nothing.
type hookWriter func(w io.Writer, t *target, cur *core.TaskCurrent) error

// runHook is the sub-command `cairnbook hook <event>`: the output a client's hook reads (DESIGN.md §4.1 and
// §5.2). session-start and pre-compact print the same block. stop prints a warning only when a step is
// active with no summary (D15). post-close asks the agent that closed a task to suggest decisions on the
// proposed learnings its work touched (#312). usage reports the token counts of a session's transcript to the
// server (M6.5, 8c); it is the one hook that writes.
func runHook(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		fmt.Fprintln(stderr, "cairnbook hook: name the event, as cairnbook hook session-start")
		return 2
	}
	switch args[0] {
	case "session-start", "pre-compact":
		return runContextHook(args[0], "no context added", args[1:], stdout, stderr, writeContextBlock)
	case "stop":
		return runContextHook(args[0], "no warning given", args[1:], stdout, stderr, writeStepWarning)
	case "prompt-submit":
		return runTrackHook(args[0], "no context added", identity.TrackNudge, args[1:], stdout, stderr, writePromptNudge)
	case "pre-tool-use":
		return runTrackHook(args[0], "the tool is allowed", identity.TrackEnforce, args[1:], stdout, stderr, writeEditGuard)
	case "post-close":
		return runCloseHook(args[1:], hookStdin, stdout, stderr)
	case "usage":
		return runUsageHook(args[1:], hookStdin, stdout, stderr)
	}
	fmt.Fprintf(stderr, "cairnbook hook: unknown event %q: use session-start, pre-compact, stop, prompt-submit, pre-tool-use, post-close or usage\n", args[0])
	return 2
}

// runContextHook is the path the events share. It takes no arguments, makes one read of the active task,
// and hands the answer to write, which prints what the event prints.
//
// Once its arguments are right, it exits 0 whatever happens after. A hook that fails the session, or the
// turn, is worse than a missing line. So when the project or the server is not there, or does not answer,
// nothing is printed on stdout and the reason goes to stderr. A panic is the same: it is reported on
// stderr, and the client carries on. It writes nothing: its one call is a read.
//
// nothing is the phrase the stderr messages give for what was not written: "no context added" for an
// event that adds a block, "no warning given" for stop. It is named per event so the message is true
// of the event it came from.
func runContextHook(event, nothing string, args []string, stdout, stderr io.Writer, write hookWriter) (code int) {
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
	wd, err := workDir()
	if err != nil {
		fmt.Fprintf(stderr, "cairnbook hook %s: %s: the working directory: %v\n", event, nothing, err)
		return 0
	}
	t, err := dial(wd, hookTimeout)
	if err != nil {
		fmt.Fprintf(stderr, "cairnbook hook %s: %s: %s\n", event, nothing, reason(err))
		return 0
	}
	cur, err := currentFor(t)
	if err != nil {
		fmt.Fprintf(stderr, "cairnbook hook %s: %s: %s\n", event, nothing, reason(err))
		return 0
	}
	// The output is built whole and written once, so a fault cannot leave part of it on stdout.
	var out bytes.Buffer
	if err := write(&out, t, cur); err != nil {
		fmt.Fprintf(stderr, "cairnbook hook %s: %s: %v\n", event, nothing, err)
		return 0
	}
	_, _ = stdout.Write(out.Bytes())
	return 0
}

// runTrackHook is the path of the hooks that the project's track level turns on (#299): prompt-submit from
// nudge up, pre-tool-use only at enforce. The level is read from the project file before any call, so a level
// below least costs no server call: the hook prints nothing and exits 0. A track key the hook cannot read is
// reported on stderr and taken as nudge, so a fault never blocks a tool. Past that check it is
// runContextHook, which fails open in the same way.
func runTrackHook(event, nothing string, least identity.Track, args []string, stdout, stderr io.Writer, write hookWriter) int {
	if len(args) > 0 {
		fmt.Fprintf(stderr, "cairnbook hook %s: takes no arguments, got %q\n", event, args)
		return 2
	}
	wd, err := workDir()
	if err != nil {
		fmt.Fprintf(stderr, "cairnbook hook %s: %s: the working directory: %v\n", event, nothing, err)
		return 0
	}
	track, err := identity.ResolveTrack(wd)
	if err != nil {
		fmt.Fprintf(stderr, "cairnbook hook %s: %s; taken as track = \"nudge\"\n", event, reason(err))
	}
	if !trackAtLeast(track, least) {
		return 0
	}
	return runContextHook(event, nothing, nil, stdout, stderr, write)
}

// trackAtLeast reports whether level turns on a hook that needs least: off < nudge < enforce.
func trackAtLeast(level, least identity.Track) bool {
	rank := map[identity.Track]int{identity.TrackOff: 0, identity.TrackNudge: 1, identity.TrackEnforce: 2}
	return rank[level] >= rank[least]
}

// agentRule is the sentence the track hooks end with: the name to pass as agent. CAIRNBOOK_AGENT names it
// when it is set and valid; otherwise the agent passes its own, since the server stores what it is given.
func agentRule(t *target) string {
	if t.role != "" {
		return fmt.Sprintf("Use %s as agent on every Cairnbook write.", t.role)
	}
	return "Pass your own name as agent on every Cairnbook write."
}

// writePromptNudge is what prompt-submit prints: one paragraph that Claude Code adds to the context of every
// prompt. With no active task it says that work starts with a task; with one, it names the task and its
// current step, so the prompt's work is recorded on it.
func writePromptNudge(w io.Writer, t *target, cur *core.TaskCurrent) error {
	if cur.Task == nil {
		fmt.Fprintf(w, "Cairnbook: no task is active in %s. If this prompt asks for work (a change to files, or more than one step), call recall with the goal, then task_start, before you begin; start and finish each step with step_update, propose findings and patterns with learning_add (one fact each, still true after the task), and close the task with task_close. A question that changes nothing needs no task. %s\n",
			t.project.Name, agentRule(t))
		return nil
	}
	task := cur.Task
	step := ""
	if s := cli.CurrentStep(cur.Steps); s != nil {
		step = fmt.Sprintf(", at step %d of %d, \"%s\" (%s)", s.Number, len(cur.Steps), cli.Plain(s.Title), cli.Plain(string(s.Status)))
	}
	fmt.Fprintf(w, "Cairnbook: task \"%s\" (%s) is active in %s%s. Record this prompt's work on it: add a step with step_add if none fits, start and finish it with step_update, propose what the next agent should know with learning_add (one fact each, still true after the task), and close the task with task_close when its goal is met. If this prompt starts unrelated work, say so and ask before closing that task. %s\n",
		cli.Plain(task.Title), cli.Plain(task.ID), t.project.Name, step, agentRule(t))
	return nil
}

// guardDecision is the PreToolUse answer that denies a tool call, with the reason Claude reads.
type guardDecision struct {
	HookSpecificOutput struct {
		HookEventName            string `json:"hookEventName"`
		PermissionDecision       string `json:"permissionDecision"`
		PermissionDecisionReason string `json:"permissionDecisionReason"`
	} `json:"hookSpecificOutput"`
}

// writeEditGuard is what pre-tool-use prints at track = "enforce": a denial while the project has no active
// task, naming the calls that open one, and nothing when a task is active, so the tool runs as usual.
func writeEditGuard(w io.Writer, t *target, cur *core.TaskCurrent) error {
	if cur.Task != nil {
		return nil
	}
	var d guardDecision
	d.HookSpecificOutput.HookEventName = "PreToolUse"
	d.HookSpecificOutput.PermissionDecision = "deny"
	d.HookSpecificOutput.PermissionDecisionReason = fmt.Sprintf("Cairnbook: no task is active in %s, and its .cairnbook.toml sets track = \"enforce\". Call recall with the goal, then task_start, then make this change again. %s",
		t.project.Name, agentRule(t))
	b, err := json.Marshal(d)
	if err != nil {
		return err
	}
	_, err = w.Write(append(b, '\n'))
	return err
}

// writeContextBlock is what session-start and pre-compact print: the session-start block for the active
// task, with the role the counts were read for. It cannot fail.
func writeContextBlock(w io.Writer, t *target, cur *core.TaskCurrent) error {
	writeSessionStart(w, t.project.Name, cur, t.role, t.roleRefused)
	return nil
}

// writeStepWarning is what stop prints: the warning for an active step with no summary, as one JSON object
// with a systemMessage, and nothing otherwise.
func writeStepWarning(w io.Writer, _ *target, cur *core.TaskCurrent) error {
	return cli.StepWarning(w, cur)
}

// writeSessionStart writes the session-start block for cur, with the hook's closing line. The block is
// the one cli.SessionStart writes, which prime writes too, so the two cannot drift.
func writeSessionStart(w io.Writer, project string, cur *core.TaskCurrent, role string, refused bool) {
	cli.SessionStart(w, project, cur, role, refused, cli.HookPointer, cli.HookOmittedCall)
}
