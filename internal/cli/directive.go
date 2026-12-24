package cli

import (
	"fmt"
	"io"
	"strconv"
	"strings"

	"github.com/djm56/cairnbook/internal/core"
)

// Directive is the sub-command `cairnbook directive`: the binding rules that apply to a project, for a
// person or an agent with only a shell (issue #87). Its verb is list, which reads them through
// directive_list (CONTRACT §5). It takes --json, which writes the result as one line of JSON: the
// object the MCP tool returns, with the same field names.
//
// The text form is a summary. It prints each directive's code, scope, title and rule, then the
// expired and omitted counts when they are not zero. It leaves out a directive's applies-when,
// rationale, reviewer check, example, ratification and review date, which --json keeps.
//
// Exit codes: 0 when the answer was printed, the code of the error kind when the open or the call
// failed (ExitCodeFor), 2 for a usage error.
func Directive(open Opener, args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		fmt.Fprintln(stderr, "cairnbook directive: name what to do: cairnbook directive list|propose|proposals")
		return 2
	}
	verb, rest := args[0], args[1:]
	switch verb {
	case "list":
		return directiveList(open, rest, stdout, stderr)
	case "propose":
		return directivePropose(open, rest, stdout, stderr)
	case "proposals":
		return directiveProposals(open, rest, stdout, stderr)
	}
	fmt.Fprintf(stderr, "cairnbook directive: unknown verb %q: use cairnbook directive list|propose|proposals\n", verb)
	return 2
}

// directiveList is `cairnbook directive list [--agent role] [--json]`: the directives that apply to the
// project, ranked agent, project, then global, at most 12 (CONTRACT §5, directive_list). --agent
// narrows the agent-scoped directives to one role. It is not read from the CAIRNBOOK_AGENT variable: an
// empty agent is the explicit listing of every role, and a variable that narrowed it would make that
// listing impossible while the variable is set.
func directiveList(open Opener, args []string, stdout, stderr io.Writer) int {
	const verb = "cairnbook directive list"
	fl, asJSON := newFlags(verb)
	agent := fl.String("agent", "", "a role name, such as <a-role>; narrows the agent-scoped directives to it; leave it out to list every role")
	pos, code, done := parse(fl, args, stdout, stderr)
	if done {
		return code
	}
	if len(pos) > 0 {
		fmt.Fprintf(stderr, "%s: takes no positional argument, got %q\n", verb, pos)
		return 2
	}
	if given(fl, "agent") {
		if strings.TrimSpace(*agent) == "" {
			fmt.Fprintf(stderr, "%s: --agent must name a role; leave it out to list every role\n", verb)
			return 2
		}
		if err := core.CheckCaller(core.Caller{Agent: *agent}); err != nil {
			fmt.Fprintf(stderr, "%s: the name from --agent is refused: %s\n", verb, Reason(err))
			return 2
		}
	}
	s, err := open()
	if err != nil {
		return fail(stdout, stderr, verb, *asJSON, err)
	}
	list, err := s.Svc.DirectiveList(s.Ctx, core.DirectiveListRequest{Agent: *agent})
	if err != nil {
		return fail(stdout, stderr, verb, *asJSON, err)
	}
	if *asJSON {
		return writeJSON(stdout, stderr, verb, list)
	}
	writeDirectiveList(stdout, list)
	return 0
}

// writeDirectiveList prints the summary of a directive list: each directive's code, scope and title,
// then its rule on the next line, then the expired and omitted counts when they are not zero. The title
// and the rule go through Plain, so each is capped to one line, as recall's lesson, mistake and task lines
// are. With no directive it prints the empty-list line (emptyLine), and the counts still follow.
func writeDirectiveList(w io.Writer, list *core.DirectiveList) {
	if len(list.Directives) == 0 {
		fmt.Fprintln(w, emptyLine("directives"))
	}
	for _, d := range list.Directives {
		fmt.Fprintf(w, "  %s  %s  %s\n", FoldLine(d.Code), scopeLabel(d), Plain(d.Title))
		if rule := Plain(d.Rule); rule != "" {
			fmt.Fprintf(w, "          %s\n", rule)
		}
	}
	if list.Expired > 0 {
		fmt.Fprintf(w, "expired     %d past review_by, left out\n", list.Expired)
	}
	if list.Omitted > 0 {
		fmt.Fprintf(w, "omitted     %d beyond the cap of %d\n", list.Omitted, core.DirectiveCap)
	}
}

// directivePropose is `cairnbook directive propose --scope s [--role r] --title t --rule r
// [--applies-when w] [--rationale r] [--reviewer-check c] [--example e] [--evidence-learning id]...
// [--evidence-task id]... --agent a [--json]`: a directive drafted from its evidence, for the operator to
// ratify or decline (#306, directive_propose).
func directivePropose(open Opener, args []string, stdout, stderr io.Writer) int {
	const verb = "cairnbook directive propose"
	const example = "cairnbook directive propose --scope project --title t --rule r --evidence-learning 6 --evidence-learning 9"
	fl, asJSON := newFlags(verb)
	agent := fl.String("agent", "", agentHelp)
	scope := fl.String("scope", "", "global, project (this project) or agent (one role)")
	role := fl.String("role", "", "for --scope agent: the role it applies to")
	title := fl.String("title", "", "a short title")
	appliesWhen := fl.String("applies-when", "", "when the rule applies")
	rule := fl.String("rule", "", "the rule, as an instruction")
	rationale := fl.String("rationale", "", "why, naming the evidence")
	reviewerCheck := fl.String("reviewer-check", "", "how a reviewer checks it was followed")
	ex := fl.String("example", "", "a short example")
	learnings := listFlag[string]{name: "evidence-learning"}
	fl.Var(&learnings, "evidence-learning", "a learning it comes from, by its id; repeat for more")
	tasks := listFlag[string]{name: "evidence-task"}
	fl.Var(&tasks, "evidence-task", "a task whose lessons it comes from, by its id; repeat for more")
	pos, code, done := parse(fl, args, stdout, stderr)
	if done {
		return code
	}
	if len(pos) > 0 {
		fmt.Fprintf(stderr, "%s: takes no positional argument, got %q\n", verb, pos)
		return 2
	}
	if !given(fl, "scope") || !given(fl, "title") || !given(fl, "rule") {
		fmt.Fprintf(stderr, "%s: --scope, --title and --rule are required: %s\n", verb, example)
		return 2
	}
	name, ok := agentName(fl, *agent, true, verb, stderr)
	if !ok {
		return 2
	}
	req := core.DirectiveProposeRequest{
		Scope: core.DirectiveScope(*scope), Role: *role, Title: *title, AppliesWhen: *appliesWhen,
		Rule: *rule, Rationale: *rationale, ReviewerCheck: *reviewerCheck, Example: *ex,
		Evidence: core.Evidence{Tasks: tasks.vals},
	}
	for _, v := range learnings.vals {
		n, err := strconv.ParseInt(v, 10, 64)
		if err != nil || n < 1 {
			fmt.Fprintf(stderr, "%s: --evidence-learning takes a learning id, a whole number, not %q\n", verb, v)
			return 2
		}
		req.Evidence.Learnings = append(req.Evidence.Learnings, n)
	}
	s, err := open()
	if err != nil {
		return fail(stdout, stderr, verb, *asJSON, err)
	}
	p, err := s.Svc.DirectivePropose(withAgent(s.Ctx, name), req)
	if err != nil {
		return fail(stdout, stderr, verb, *asJSON, err)
	}
	if *asJSON {
		return writeJSON(stdout, stderr, verb, p)
	}
	writeProposalLine(stdout, *p)
	writeWarnings(stderr, p.Warnings)
	return 0
}

// directiveProposals is `cairnbook directive proposals [--status s]... [--limit n] [--cursor c]
// [--json]`: the project's directive proposals, newest first (#306, directive_proposal_list). It lists
// one project, as learning list does.
func directiveProposals(open Opener, args []string, stdout, stderr io.Writer) int {
	const verb = "cairnbook directive proposals"
	fl, asJSON := newFlags(verb)
	statuses := listFlag[string]{name: "status"}
	fl.Var(&statuses, "status", "proposed, ratified or declined; repeat for more; leave it out to list all")
	limit := fl.Int("limit", 0, "page size, 20 by default, 100 at most")
	cursor := fl.String("cursor", "", "the next value of the last page")
	pos, code, done := parse(fl, args, stdout, stderr)
	if done {
		return code
	}
	if len(pos) > 0 {
		fmt.Fprintf(stderr, "%s: takes no positional argument, got %q\n", verb, pos)
		return 2
	}
	req := core.DirectiveProposalListRequest{Limit: *limit, Cursor: *cursor}
	for _, st := range statuses.vals {
		req.Status = append(req.Status, core.ProposalStatus(st))
	}
	s, err := open()
	if err != nil {
		return fail(stdout, stderr, verb, *asJSON, err)
	}
	list, err := s.Svc.DirectiveProposalList(s.Ctx, req)
	if err != nil {
		return fail(stdout, stderr, verb, *asJSON, err)
	}
	if *asJSON {
		return writeJSON(stdout, stderr, verb, list)
	}
	if len(list.Proposals) == 0 {
		fmt.Fprintln(stdout, emptyLine("proposals"))
	}
	for _, p := range list.Proposals {
		writeProposalLine(stdout, p)
	}
	if list.Next != "" {
		fmt.Fprintf(stdout, "next        %s\n", list.Next)
	}
	return 0
}

// writeProposalLine prints one proposal: its id, status, scope, title and length against the budget,
// then its rule, and the directive it became or the note it was declined with.
func writeProposalLine(w io.Writer, p core.DirectiveProposal) {
	fmt.Fprintf(w, "  %d  %s  %s  %s  (%d/%d characters)\n", p.ID, Plain(string(p.Status)), Plain(string(p.Scope)),
		Plain(p.Title), p.Length, p.Budget)
	if rule := Plain(p.Rule); rule != "" {
		fmt.Fprintf(w, "          %s\n", rule)
	}
	if p.Directive != "" {
		fmt.Fprintf(w, "          ratified as %s\n", FoldLine(p.Directive))
	}
	if note := Plain(p.DecisionNote); note != "" && p.Status == core.ProposalDeclined {
		fmt.Fprintf(w, "          declined: %s\n", note)
	}
}
