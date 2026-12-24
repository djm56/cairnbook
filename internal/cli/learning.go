package cli

import (
	"fmt"
	"io"
	"strconv"
	"strings"

	"github.com/djm56/cairnbook/internal/core"
)

// Learning is the sub-command `cairnbook learning`: the proposals a project keeps, for a person or an
// agent with only a shell (issue #87). Its verbs are add, which proposes one through learning_add,
// and list, which reads them through learning_list (CONTRACT §5). Each takes --json, which writes
// the result as one line of JSON: the object the MCP tool of the same name returns, with the same
// field names.
//
// The text form of add prints every field the learning holds, each folded to one line. The text
// form of list is a summary: one line per learning, with its id, status, kind, title and target.
// --json is the whole object.
//
// Exit codes: 0 when the answer was printed, the code of the error kind when the open or the call
// failed (ExitCodeFor), 2 for a usage error.
func Learning(open Opener, args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		fmt.Fprintln(stderr, "cairnbook learning: name what to do: cairnbook learning add|list|recommend")
		return 2
	}
	verb, rest := args[0], args[1:]
	switch verb {
	case "add":
		return learningAdd(open, rest, stdin, stdout, stderr)
	case "list":
		return learningList(open, rest, stdout, stderr)
	case "recommend":
		return learningRecommend(open, rest, stdin, stdout, stderr)
	}
	fmt.Fprintf(stderr, "cairnbook learning: unknown verb %q: use cairnbook learning add|list|recommend\n", verb)
	return 2
}

// learningKinds are the kinds a learning may have (CONTRACT §5). The check is made here, before
// the project is resolved, so a kind outside them is a usage error and not a refused call.
var learningKinds = []core.LearningKind{core.LearningFinding, core.LearningPattern, core.LearningAgentNote}

// learningAdd is `cairnbook learning add --kind k --title t --body b [--task-id id] [--target t]
// [--rationale r] [--example e] --agent a [--json]`: one proposal, stored as proposed (CONTRACT §5,
// learning_add). The kind, the title and the body are required; --title, --body, --target,
// --rationale and --example each take - to read standard input. The agent is --agent, or the
// CAIRNBOOK_AGENT variable.
func learningAdd(open Opener, args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	const verb = "cairnbook learning add"
	fl, asJSON := newFlags(verb)
	agent := fl.String("agent", "", agentHelp)
	kind := fl.String("kind", "", "finding, pattern or agent-note")
	title := fl.String("title", "", "a short title; - reads standard input")
	body := fl.String("body", "", "the suggestion, the solution or the note; - reads standard input")
	taskID := fl.String("task-id", "", "the task the learning came from, by its id")
	target := fl.String("target", "", "what it would change: a file, a rule or an agent; - reads standard input")
	rationale := fl.String("rationale", "", "why it is proposed; - reads standard input")
	example := fl.String("example", "", "an example; - reads standard input")
	category := fl.String("category", "", "an optional label: lower case words joined by hyphens, such as brief-writing")
	pos, code, done := parse(fl, args, stdout, stderr)
	if done {
		return code
	}
	if len(pos) > 0 {
		fmt.Fprintf(stderr, "%s: takes no positional argument, got %q: give the task with --task-id\n", verb, pos)
		return 2
	}
	if !validLearningKind(*kind) {
		fmt.Fprintf(stderr, "%s: --kind must be finding, pattern or agent-note: cairnbook learning add --kind finding --title t --body b\n", verb)
		return 2
	}
	if !given(fl, "title") {
		fmt.Fprintf(stderr, "%s: --title is required: cairnbook learning add --kind finding --title t --body b\n", verb)
		return 2
	}
	if !given(fl, "body") {
		fmt.Fprintf(stderr, "%s: --body is required: cairnbook learning add --kind finding --title t --body b\n", verb)
		return 2
	}
	name, ok := agentName(fl, *agent, true, verb, stderr)
	if !ok {
		return 2
	}
	in := &inputs{stdin: stdin}
	req := core.LearningAddRequest{TaskID: *taskID, Kind: core.LearningKind(*kind), Category: *category}
	var err error
	if req.Title, err = in.text("title", *title); err != nil {
		return usageErr(stderr, verb, err)
	}
	if req.Body, err = in.text("body", *body); err != nil {
		return usageErr(stderr, verb, err)
	}
	if req.Target, err = in.text("target", *target); err != nil {
		return usageErr(stderr, verb, err)
	}
	if req.Rationale, err = in.text("rationale", *rationale); err != nil {
		return usageErr(stderr, verb, err)
	}
	if req.Example, err = in.text("example", *example); err != nil {
		return usageErr(stderr, verb, err)
	}
	s, err := open()
	if err != nil {
		return fail(stdout, stderr, verb, *asJSON, err)
	}
	l, err := s.Svc.LearningAdd(withAgent(s.Ctx, name), req)
	if err != nil {
		return fail(stdout, stderr, verb, *asJSON, err)
	}
	if *asJSON {
		return writeJSON(stdout, stderr, verb, l)
	}
	writeLearning(stdout, l)
	writeWarnings(stderr, l.Warnings)
	return 0
}

// learningList is `cairnbook learning list [--status s]... [--kind k]... [--target t] [--limit n]
// [--cursor c] [--json]`: the project's learnings, newest first (CONTRACT §5, learning_list). --status
// and --kind may each be given more than once; left out, every status or kind is listed. A --kind that
// is not one of the three learning kinds is a usage error, as it is for learning add, so it exits 2
// before the call. A --status is judged by the server. The list is the caller's project only: the
// all_projects argument is not offered here, as a deliberate scope choice for the CLI, which lists one
// project at a time. It is not a role gate: an agent with a project can read every project's learnings
// through the server.
func learningList(open Opener, args []string, stdout, stderr io.Writer) int {
	const verb = "cairnbook learning list"
	fl, asJSON := newFlags(verb)
	statuses := listFlag[core.LearningStatus]{name: "status"}
	fl.Var(&statuses, "status", "a status to list: proposed, accepted, rejected, applied, retired or superseded; repeat for more; leave it out to list all")
	kinds := listFlag[core.LearningKind]{name: "kind"}
	fl.Var(&kinds, "kind", "a kind to list: finding, pattern or agent-note; repeat for more; leave it out to list all")
	target := fl.String("target", "", "only the learnings with this target")
	task := fl.String("task-id", "", "only the learnings proposed with this task id")
	category := fl.String("category", "", "only the learnings with this category")
	deferred := fl.String("deferred", "", "true lists only the learnings the operator deferred; false leaves them out")
	limit := fl.Int("limit", 0, "the page size: 20 by default, 100 at most; leave it out for the default")
	cursor := fl.String("cursor", "", "the next value from the last page")
	pos, code, done := parse(fl, args, stdout, stderr)
	if done {
		return code
	}
	if limitUsage(fl, verb, *limit, stderr) {
		return 2
	}
	if len(pos) > 0 {
		fmt.Fprintf(stderr, "%s: takes no positional argument, got %q\n", verb, pos)
		return 2
	}
	for _, k := range kinds.vals {
		if !validLearningKind(string(k)) {
			fmt.Fprintf(stderr, "%s: --kind must be finding, pattern or agent-note, not %q: cairnbook learning list --kind finding\n", verb, k)
			return 2
		}
	}
	req := core.LearningListRequest{
		Status: statuses.vals, Kind: kinds.vals, Target: *target, TaskID: *task, Category: *category, Limit: *limit, Cursor: *cursor,
	}
	if given(fl, "deferred") {
		v, err := strconv.ParseBool(*deferred)
		if err != nil {
			fmt.Fprintf(stderr, "%s: --deferred is true or false, not %q\n", verb, *deferred)
			return 2
		}
		req.Deferred = &v
	}
	s, err := open()
	if err != nil {
		return fail(stdout, stderr, verb, *asJSON, err)
	}
	list, err := s.Svc.LearningList(s.Ctx, req)
	if err != nil {
		return fail(stdout, stderr, verb, *asJSON, err)
	}
	if *asJSON {
		return writeJSON(stdout, stderr, verb, list)
	}
	writeLearningList(stdout, list)
	return 0
}

// validLearningKind reports whether kind is one a learning may have.
func validLearningKind(kind string) bool {
	for _, k := range learningKinds {
		if string(k) == kind {
			return true
		}
	}
	return false
}

// listFlag collects a repeatable flag into a list of named values, such as learning statuses. Its
// empty value is refused, since leaving the flag out is how a person lists every value. Whether a
// value is a real one is the server's to say, so each is passed on as it is written, except where the
// verb checks its own kinds before the call. name is the flag's name, for that message.
type listFlag[T ~string] struct {
	name string
	vals []T
}

// String returns the values given so far, comma separated. The flag package calls it.
func (f *listFlag[T]) String() string {
	parts := make([]string, 0, len(f.vals))
	for _, v := range f.vals {
		parts = append(parts, string(v))
	}
	return strings.Join(parts, ",")
}

// Set adds one value. An empty value is refused: leave the flag out to list all.
func (f *listFlag[T]) Set(v string) error {
	if strings.TrimSpace(v) == "" {
		return fmt.Errorf("a %s must be named; leave --%s out for all", f.name, f.name)
	}
	f.vals = append(f.vals, T(v))
	return nil
}

// writeLearning prints one learning with every field it holds, one labelled line each, as a person
// reads it. The fields left empty are not printed. Every text is folded to one line.
func writeLearning(w io.Writer, l *core.Learning) {
	fmt.Fprintf(w, "learning    %d  %s  %s  %s\n", l.ID, FoldLine(string(l.Status)), FoldLine(string(l.Kind)), FoldLine(l.Title))
	field(w, "project", l.Project)
	field(w, "task", l.TaskID)
	field(w, "agent", l.Agent)
	field(w, "target", l.Target)
	field(w, "body", l.Body)
	field(w, "rationale", l.Rationale)
	field(w, "example", l.Example)
	field(w, "category", l.Category)
	if l.DeferredUntil != nil {
		fmt.Fprintf(w, "%-11s %s\n", "deferred", l.DeferredUntil.UTC().Format("2006-01-02"))
	}
	if r := l.Recommendation; r != nil {
		line := string(r.Verdict)
		if r.SupersededBy != nil {
			line += fmt.Sprintf(" by %d", *r.SupersededBy)
		}
		field(w, "suggested", line+", by "+r.Agent)
		field(w, "reason", r.Reason)
	}
	fmt.Fprintf(w, "%-11s %s\n", "created", stamp(l.CreatedAt))
}

// learningRecommend is `cairnbook learning recommend --id n --verdict v --reason r [--superseded-by n]
// [--cite-directive code]... [--cite-learning id]... [--cite-task id]... --agent a [--json]`: a
// suggested decision on a proposed learning of the project (#305, learning_recommend). The status does
// not change. --reason takes - to read standard input.
func learningRecommend(open Opener, args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	const verb = "cairnbook learning recommend"
	const example = "cairnbook learning recommend --id 7 --verdict accept --reason r"
	fl, asJSON := newFlags(verb)
	agent := fl.String("agent", "", agentHelp)
	id := fl.Int64("id", 0, "the id of a proposed learning in this project")
	verdict := fl.String("verdict", "", "accept, reject, defer or supersede")
	reason := fl.String("reason", "", "why, naming what it rests on; - reads standard input")
	supersededBy := fl.Int64("superseded-by", 0, "for supersede: the learning that replaces this one")
	dirs := listFlag[string]{name: "cite-directive"}
	fl.Var(&dirs, "cite-directive", "a directive the reason rests on, such as D-0001; repeat for more")
	tasks := listFlag[string]{name: "cite-task"}
	fl.Var(&tasks, "cite-task", "a task the reason rests on, by its id; repeat for more")
	learnings := listFlag[string]{name: "cite-learning"}
	fl.Var(&learnings, "cite-learning", "a learning the reason rests on, by its id; repeat for more")
	pos, code, done := parse(fl, args, stdout, stderr)
	if done {
		return code
	}
	if len(pos) > 0 {
		fmt.Fprintf(stderr, "%s: takes no positional argument, got %q: give the learning with --id\n", verb, pos)
		return 2
	}
	if *id < 1 {
		fmt.Fprintf(stderr, "%s: --id is required, a learning id: %s\n", verb, example)
		return 2
	}
	if !given(fl, "verdict") || !given(fl, "reason") {
		fmt.Fprintf(stderr, "%s: --verdict and --reason are required: %s\n", verb, example)
		return 2
	}
	name, ok := agentName(fl, *agent, true, verb, stderr)
	if !ok {
		return 2
	}
	req := core.LearningRecommendRequest{ID: *id, Verdict: core.Suggestion(*verdict)}
	if given(fl, "superseded-by") {
		v := *supersededBy
		req.SupersededBy = &v
	}
	var err error
	if req.Reason, err = (&inputs{stdin: stdin}).text("reason", *reason); err != nil {
		return usageErr(stderr, verb, err)
	}
	req.Cites.Directives = dirs.vals
	req.Cites.Tasks = tasks.vals
	for _, v := range learnings.vals {
		n, err := strconv.ParseInt(v, 10, 64)
		if err != nil || n < 1 {
			fmt.Fprintf(stderr, "%s: --cite-learning takes a learning id, a whole number, not %q\n", verb, v)
			return 2
		}
		req.Cites.Learnings = append(req.Cites.Learnings, n)
	}
	s, err := open()
	if err != nil {
		return fail(stdout, stderr, verb, *asJSON, err)
	}
	l, err := s.Svc.LearningRecommend(withAgent(s.Ctx, name), req)
	if err != nil {
		return fail(stdout, stderr, verb, *asJSON, err)
	}
	if *asJSON {
		return writeJSON(stdout, stderr, verb, l)
	}
	writeLearning(stdout, l)
	writeWarnings(stderr, l.Warnings)
	return 0
}

// writeLearningList prints one line per learning, newest first: its id, status, kind, title, and
// the target when it has one. It is a summary; the fields it leaves out are in --json. The cursor of
// the next page follows when there is one. With no learning it prints the empty-list line (emptyLine).
func writeLearningList(w io.Writer, list *core.LearningList) {
	if len(list.Learnings) == 0 {
		fmt.Fprintln(w, emptyLine("learnings"))
	}
	for _, l := range list.Learnings {
		line := fmt.Sprintf("%d  %s  %s  %s", l.ID, Plain(string(l.Status)), Plain(string(l.Kind)), Plain(l.Title))
		if t := Plain(l.Target); t != "" {
			line += "  target " + t
		}
		fmt.Fprintln(w, line)
	}
	if list.Next != "" {
		fmt.Fprintf(w, "more learnings: pass --cursor %s to read the next page\n", FoldLine(list.Next))
	}
}
