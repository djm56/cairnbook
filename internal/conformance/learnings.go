package conformance

import (
	"regexp"
	"slices"
	"strings"

	"github.com/djm56/cairnbook/internal/core"
)

var directiveCode = regexp.MustCompile(`^D-\d{4,}$`)

// directiveTitles returns the titles of ds in order.
func directiveTitles(ds []core.Directive) []string {
	var titles []string
	for _, d := range ds {
		titles = append(titles, d.Title)
	}
	return titles
}

var learningCases = []Case{
	{"learning/decided_again_from_any_status", func(t T, s core.Service) {
		// CONTRACT §9 items 22 and 25: learning_decide may move a decided learning
		// to another status, and an operator finds a learning of another project
		// by its id. Two moves are made: accepted to rejected, then rejected back
		// to accepted.
		l := must(s.LearningAdd(as(projB, "main"), core.LearningAddRequest{Kind: core.LearningFinding, Title: "t", Body: "b"}))(t)
		must(s.LearningDecide(op(), core.LearningDecideRequest{ID: l.ID, Status: core.LearningAccepted}))(t)
		got := must(s.LearningDecide(op(), core.LearningDecideRequest{ID: l.ID, Status: core.LearningRejected, Note: "changed my mind"}))(t)
		if got.Status != core.LearningRejected || got.DecisionNote != "changed my mind" {
			t.Errorf("re-decided learning = %+v", got)
		}
		// A re-decision needs a note (CONTRACT §9 item 62).
		back := must(s.LearningDecide(op(), core.LearningDecideRequest{ID: l.ID, Status: core.LearningAccepted, Note: "after all, yes"}))(t)
		if back.Status != core.LearningAccepted {
			t.Errorf("learning moved back from rejected = %+v", back)
		}
	}},
	{"learning/redecision_needs_a_note", func(t T, s core.Service) {
		// CONTRACT §9 item 62: the first decision of a proposed learning needs no note, as before,
		// but a decision on a learning that is no longer proposed does. A blank or spaces-only
		// note is invalid, and a refused call changes nothing.
		first := must(s.LearningAdd(mainCtx(), core.LearningAddRequest{Kind: core.LearningFinding, Title: "first", Body: "b"}))(t)
		got := must(s.LearningDecide(op(), core.LearningDecideRequest{ID: first.ID, Status: core.LearningAccepted}))(t)
		if got.Status != core.LearningAccepted {
			t.Fatalf("first decision without a note = %+v, want accepted", got)
		}
		for _, note := range []string{"", "   \n"} {
			_, err := s.LearningDecide(op(), core.LearningDecideRequest{ID: first.ID, Status: core.LearningRejected, Note: note})
			wantKind(t, err, core.KindInvalid, "a re-decision with the note "+note)
			if err != nil && !strings.Contains(err.Error(), "note") {
				t.Errorf("the refusal %q does not say a note is needed", err)
			}
		}
		now := must(s.LearningList(mainCtx(), core.LearningListRequest{}))(t)
		if len(now.Learnings) != 1 || now.Learnings[0].Status != core.LearningAccepted {
			t.Errorf("learning after the refused re-decisions = %+v, want still accepted", now.Learnings)
		}
		again := must(s.LearningDecide(op(), core.LearningDecideRequest{ID: first.ID, Status: core.LearningRejected, Note: "the check failed"}))(t)
		if again.Status != core.LearningRejected || again.DecisionNote != "the check failed" {
			t.Errorf("re-decision with a note = %+v", again)
		}
		// A deferral is a first decision too, and needs no note.
		other := must(s.LearningAdd(mainCtx(), core.LearningAddRequest{Kind: core.LearningFinding, Title: "later", Body: "b"}))(t)
		must(s.LearningDecide(op(), core.LearningDecideRequest{ID: other.ID, Status: core.LearningDeferred}))(t)
	}},
	{"learning/decisions_append_to_history", func(t T, s core.Service) {
		// CONTRACT §9 item 62: every decision appends to the learning's history, oldest first,
		// in the same call. An earlier row is never rewritten by a later decision, and a refused
		// call appends nothing.
		l := must(s.LearningAdd(mainCtx(), core.LearningAddRequest{Kind: core.LearningFinding, Title: "t", Body: "b"}))(t)
		must(s.LearningAdd(mainCtx(), core.LearningAddRequest{Kind: core.LearningFinding, Title: "newer", Body: "b"}))(t)
		newer := must(s.LearningList(mainCtx(), core.LearningListRequest{Limit: 1}))(t).Learnings[0]

		one := must(s.LearningDecide(op(), core.LearningDecideRequest{ID: l.ID, Status: core.LearningAccepted, Note: "first"}))(t)
		_, err := s.LearningDecide(op(), core.LearningDecideRequest{ID: l.ID, Status: core.LearningRejected})
		wantKind(t, err, core.KindInvalid, "a re-decision with no note")
		two := must(s.LearningDecide(op(), core.LearningDecideRequest{ID: l.ID, Status: core.LearningSuperseded, SupersededBy: &newer.ID, Note: "second"}))(t)
		three := must(s.LearningDecide(op(), core.LearningDecideRequest{ID: l.ID, Status: core.LearningAccepted, Note: "third"}))(t)

		for _, c := range []struct {
			name string
			got  *core.Learning
			want []string
		}{{"after one", one, []string{"first"}}, {"after two", two, []string{"first", "second"}}, {"after three", three, []string{"first", "second", "third"}}} {
			var notes []string
			for _, h := range c.got.History {
				notes = append(notes, h.Note)
				if h.DecidedBy != operator || h.DecidedAt.IsZero() || h.Backfilled {
					t.Errorf("%s: history row %+v lacks who and when, or is marked backfilled", c.name, h)
				}
			}
			if !slices.Equal(notes, c.want) {
				t.Errorf("%s: history notes = %v, want %v, oldest first", c.name, notes, c.want)
			}
		}
		h := three.History
		if h[0].Status != core.LearningAccepted || h[1].Status != core.LearningSuperseded || h[2].Status != core.LearningAccepted {
			t.Errorf("history statuses = %v, %v, %v; want accepted, superseded, accepted", h[0].Status, h[1].Status, h[2].Status)
		}
		if h[0].SupersededBy != nil || h[1].SupersededBy == nil || *h[1].SupersededBy != newer.ID {
			t.Errorf("history superseded_by = %v, %v; want none, then %d", h[0].SupersededBy, h[1].SupersededBy, newer.ID)
		}
		if three.Status != core.LearningAccepted || three.SupersededBy != nil {
			t.Errorf("the learning's own columns = %+v, want the newest decision only", three)
		}

		// A deferral is one entry of the history, with its day, and leaves the learning proposed.
		d := must(s.LearningAdd(mainCtx(), core.LearningAddRequest{Kind: core.LearningFinding, Title: "d", Body: "b"}))(t)
		deferred := must(s.LearningDecide(op(), core.LearningDecideRequest{ID: d.ID, Status: core.LearningDeferred, Note: "later"}))(t)
		if len(deferred.History) != 1 || deferred.History[0].Status != core.LearningDeferred || deferred.History[0].DeferredUntil == nil {
			t.Errorf("history of a deferral = %+v, want one deferred entry with its day", deferred.History)
		}
		if deferred.Status != core.LearningProposed {
			t.Errorf("a deferred learning is %s, want proposed", deferred.Status)
		}
	}},
	{"learning/decide_is_operator_only_and_adds_no_history_for_agents", func(t T, s core.Service) {
		// CONTRACT §8: an agent still cannot decide, and its refused call leaves no history row.
		l := must(s.LearningAdd(mainCtx(), core.LearningAddRequest{Kind: core.LearningFinding, Title: "t", Body: "b"}))(t)
		_, err := s.LearningDecide(mainCtx(), core.LearningDecideRequest{ID: l.ID, Status: core.LearningAccepted, Note: "n"})
		wantKind(t, err, core.KindOperatorOnly, "learning_decide by an agent")
		must(s.LearningDecide(op(), core.LearningDecideRequest{ID: l.ID, Status: core.LearningAccepted}))(t)
		again := must(s.LearningDecide(op(), core.LearningDecideRequest{ID: l.ID, Status: core.LearningRejected, Note: "n"}))(t)
		if len(again.History) != 2 {
			t.Errorf("history after one refused and two made decisions = %d rows, want 2", len(again.History))
		}
	}},
	{"learning/add_on_done_and_failed_task", func(t T, s core.Service) {
		// CONTRACT §9 item 30: learning_add is allowed on a done or failed task,
		// as on an abandoned one.
		for _, outcome := range []core.TaskStatus{core.TaskDone, core.TaskFailed} {
			res := startTask(t, s, mainCtx(), "t-"+string(outcome))
			req := fullClose(res.ID, 0)
			req.Outcome = outcome
			must(s.TaskClose(mainCtx(), req))(t)
			l := must(s.LearningAdd(mainCtx(), core.LearningAddRequest{TaskID: res.ID, Kind: core.LearningFinding, Title: "t", Body: "b"}))(t)
			if l.TaskID != res.ID {
				t.Errorf("%s task: learning task = %q, want %s", outcome, l.TaskID, res.ID)
			}
		}
	}},
	{"learning/add_on_terminal_task", func(t T, s core.Service) {
		// CONTRACT §9 item 30: learning_add is allowed on an
		// abandoned task. The task's own writes, here an event, are refused.
		res := startTask(t, s, mainCtx(), "t")
		must(s.TaskUpdate(mainCtx(), core.TaskUpdateRequest{ID: res.ID, Status: ptr(core.TaskAbandoned), Reason: "stopped"}))(t)
		l := must(s.LearningAdd(mainCtx(), core.LearningAddRequest{TaskID: res.ID, Kind: core.LearningFinding, Title: "t", Body: "b"}))(t)
		if l.TaskID != res.ID {
			t.Errorf("learning task = %q, want %s", l.TaskID, res.ID)
		}
		_, err := s.EventLog(mainCtx(), core.EventLogRequest{TaskID: res.ID, Kind: core.EventNote, Text: "late"})
		wantKind(t, err, core.KindRefused, "event on an abandoned task")
	}},
	{"learning/add_is_proposed_only", func(t T, s core.Service) {
		for _, k := range []core.LearningKind{core.LearningFinding, core.LearningPattern, core.LearningAgentNote} {
			l := must(s.LearningAdd(mainCtx(), core.LearningAddRequest{Kind: k, Title: string(k), Body: "b"}))(t)
			if l.Status != core.LearningProposed || l.Agent != "main" || l.Project != projA {
				t.Errorf("new %s = %+v", k, l)
			}
		}
		_, err := s.LearningAdd(mainCtx(), core.LearningAddRequest{Kind: "rumour", Title: "t", Body: "b"})
		wantKind(t, err, core.KindInvalid, "unknown learning kind")
		_, err = s.LearningAdd(mainCtx(), core.LearningAddRequest{Kind: core.LearningFinding, Title: "t"})
		wantKind(t, err, core.KindInvalid, "learning without body")
		_, err = s.LearningAdd(mainCtx(), core.LearningAddRequest{Kind: core.LearningFinding, Title: "t", Body: "b", TaskID: "task-19990101-01"})
		wantKind(t, err, core.KindNotFound, "learning for an unknown task")
	}},
	{"learning/operator_decides", func(t T, s core.Service) {
		a := must(s.LearningAdd(mainCtx(), core.LearningAddRequest{Kind: core.LearningFinding, Title: "a", Body: "b", Target: "reviewer"}))(t)
		b := must(s.LearningAdd(mainCtx(), core.LearningAddRequest{Kind: core.LearningFinding, Title: "b", Body: "b"}))(t)
		c := must(s.LearningAdd(as(projB, "main"), core.LearningAddRequest{Kind: core.LearningPattern, Title: "c", Body: "b"}))(t)

		got := must(s.LearningDecide(op(), core.LearningDecideRequest{ID: a.ID, Status: core.LearningAccepted, Note: "good catch"}))(t)
		if got.Status != core.LearningAccepted || got.DecidedBy != operator || got.DecidedAt == nil || got.DecisionNote != "good catch" {
			t.Errorf("accepted learning = %+v", got)
		}
		_, err := s.LearningDecide(op(), core.LearningDecideRequest{ID: b.ID, Status: core.LearningSuperseded})
		wantKind(t, err, core.KindInvalid, "superseded without superseded_by")
		got = must(s.LearningDecide(op(), core.LearningDecideRequest{ID: b.ID, Status: core.LearningSuperseded, SupersededBy: &a.ID}))(t)
		if got.SupersededBy == nil || *got.SupersededBy != a.ID {
			t.Errorf("superseded learning = %+v", got)
		}
		_, err = s.LearningDecide(op(), core.LearningDecideRequest{ID: c.ID, Status: core.LearningProposed})
		wantKind(t, err, core.KindInvalid, "deciding back to proposed")
		_, err = s.LearningDecide(op(), core.LearningDecideRequest{ID: 999999, Status: core.LearningRejected})
		wantKind(t, err, core.KindNotFound, "unknown learning")

		proposed := must(s.LearningList(mainCtx(), core.LearningListRequest{Status: []core.LearningStatus{core.LearningProposed}}))(t)
		if len(proposed.Learnings) != 0 {
			t.Errorf("proposed in %s = %+v, want none (c is in %s)", projA, proposed.Learnings, projB)
		}
		all := must(s.LearningList(mainCtx(), core.LearningListRequest{AllProjects: true}))(t)
		if len(all.Learnings) != 3 {
			t.Errorf("all projects = %d learnings, want 3", len(all.Learnings))
		}
		byTarget := must(s.LearningList(mainCtx(), core.LearningListRequest{Target: "reviewer"}))(t)
		if len(byTarget.Learnings) != 1 || byTarget.Learnings[0].ID != a.ID {
			t.Errorf("by target = %+v", byTarget.Learnings)
		}
		patterns := must(s.LearningList(mainCtx(), core.LearningListRequest{AllProjects: true, Kind: []core.LearningKind{core.LearningPattern}}))(t)
		if len(patterns.Learnings) != 1 || patterns.Learnings[0].ID != c.ID {
			t.Errorf("patterns = %+v", patterns.Learnings)
		}
	}},
	{"learning/supersede_cycle_refused", func(t T, s core.Service) {
		// CONTRACT §8: a learning cannot be superseded, directly or through a
		// chain, by a learning that is superseded by it. Such a call is refused
		// and changes nothing; a link that closes no cycle is still accepted.
		a := must(s.LearningAdd(mainCtx(), core.LearningAddRequest{Kind: core.LearningFinding, Title: "a", Body: "b"}))(t)
		b := must(s.LearningAdd(mainCtx(), core.LearningAddRequest{Kind: core.LearningFinding, Title: "b", Body: "b"}))(t)
		c := must(s.LearningAdd(mainCtx(), core.LearningAddRequest{Kind: core.LearningFinding, Title: "c", Body: "b"}))(t)
		d := must(s.LearningAdd(mainCtx(), core.LearningAddRequest{Kind: core.LearningFinding, Title: "d", Body: "b"}))(t)
		must(s.LearningDecide(op(), core.LearningDecideRequest{ID: b.ID, Status: core.LearningSuperseded, SupersededBy: &a.ID}))(t)
		must(s.LearningDecide(op(), core.LearningDecideRequest{ID: c.ID, Status: core.LearningSuperseded, SupersededBy: &b.ID}))(t)

		// b is superseded by a, so a cannot be superseded by b: a direct cycle.
		_, err := s.LearningDecide(op(), core.LearningDecideRequest{ID: a.ID, Status: core.LearningSuperseded, SupersededBy: &b.ID})
		wantKind(t, err, core.KindRefused, "a superseded by b, which is superseded by a")
		// c leads to b and b to a, so a cannot be superseded by c either.
		_, err = s.LearningDecide(op(), core.LearningDecideRequest{ID: a.ID, Status: core.LearningSuperseded, SupersededBy: &c.ID})
		wantKind(t, err, core.KindRefused, "a superseded by c, through the chain c, b, a")
		// d leads to c, which leads to b and a: no cycle, so this one stands.
		must(s.LearningDecide(op(), core.LearningDecideRequest{ID: d.ID, Status: core.LearningSuperseded, SupersededBy: &c.ID}))(t)

		all := must(s.LearningList(mainCtx(), core.LearningListRequest{}))(t)
		for _, l := range all.Learnings {
			switch l.ID {
			case a.ID:
				if l.Status != core.LearningProposed || l.SupersededBy != nil {
					t.Errorf("a after the refused calls = %+v, want proposed and not superseded", l)
				}
			case d.ID:
				if l.Status != core.LearningSuperseded {
					t.Errorf("d = %+v, want superseded", l)
				}
			}
		}
	}},
	{"directive/scopes_apply", func(t T, s core.Service) {
		ratify := func(req core.DirectiveRatifyRequest) *core.Directive {
			t.Helper()
			d := must(s.DirectiveRatify(op(), req))(t)
			if !directiveCode.MatchString(d.Code) || d.Status != core.DirectiveActive || d.RatifiedBy != operator {
				t.Errorf("ratified directive = %+v", d)
			}
			return d
		}
		seedProject(t, s, projA)
		seedProject(t, s, projB)
		ratify(core.DirectiveRatifyRequest{Scope: core.ScopeGlobal, Title: "global", Rule: "r"})
		ratify(core.DirectiveRatifyRequest{Scope: core.ScopeProject, Project: projA, Title: "project-a", Rule: "r"})
		ratify(core.DirectiveRatifyRequest{Scope: core.ScopeProject, Project: projB, Title: "project-b", Rule: "r"})
		ratify(core.DirectiveRatifyRequest{Scope: core.ScopeAgent, Agent: "reviewer", Title: "reviewer-only", Rule: "r"})
		retired := ratify(core.DirectiveRatifyRequest{Scope: core.ScopeGlobal, Title: "retired", Rule: "r"})
		got := must(s.DirectiveRetire(op(), core.DirectiveRetireRequest{Code: retired.Code}))(t)
		if got.Status != core.DirectiveRetired || got.RetiredAt == nil {
			t.Errorf("retired directive = %+v", got)
		}

		_, err := s.DirectiveRatify(op(), core.DirectiveRatifyRequest{Scope: core.ScopeProject, Title: "t", Rule: "r"})
		wantKind(t, err, core.KindInvalid, "project scope without a project")
		_, err = s.DirectiveRatify(op(), core.DirectiveRatifyRequest{Scope: core.ScopeAgent, Title: "t", Rule: "r"})
		wantKind(t, err, core.KindInvalid, "agent scope without an agent")
		_, err = s.DirectiveRatify(op(), core.DirectiveRatifyRequest{Scope: core.ScopeGlobal, Title: "t"})
		wantKind(t, err, core.KindInvalid, "directive without a rule")

		want := func(req core.DirectiveListRequest, titles ...string) {
			t.Helper()
			ds := must(s.DirectiveList(mainCtx(), req))(t)
			got := directiveTitles(ds.Directives)
			slices.Sort(got)
			slices.Sort(titles)
			if !slices.Equal(got, titles) {
				t.Errorf("directive_list(%+v) in %s = %v, want %v", req, projA, got, titles)
			}
		}
		want(core.DirectiveListRequest{}, "global", "project-a", "reviewer-only")
		want(core.DirectiveListRequest{Agent: "reviewer"}, "global", "project-a", "reviewer-only")
		want(core.DirectiveListRequest{Agent: "main"}, "global", "project-a")

		startTask(t, s, mainCtx(), "t")
		cur := must(s.TaskCurrent(mainCtx()))(t)
		if got := directiveTitles(cur.Directives); !slices.Contains(got, "global") || slices.Contains(got, "project-b") || slices.Contains(got, "retired") {
			t.Errorf("TaskCurrent directives = %v", got)
		}
	}},
	{"directive/operator_retires_other_project", func(t T, s core.Service) {
		// CONTRACT §9 item 25: an operator finds a project-scoped directive of
		// another project by its code. Agent calls in projA could not see it.
		seedProject(t, s, projB)
		d := must(s.DirectiveRatify(op(), core.DirectiveRatifyRequest{Scope: core.ScopeProject, Project: projB, Title: "project-b only", Rule: "r"}))(t)
		got := must(s.DirectiveRetire(op(), core.DirectiveRetireRequest{Code: d.Code}))(t)
		if got.Status != core.DirectiveRetired || got.RetiredAt == nil {
			t.Errorf("retired directive of %s = %+v", projB, got)
		}
	}},
	{"directive/retire_once", func(t T, s core.Service) {
		// CONTRACT §8: a directive retires once. A second directive_retire of
		// the same code is refused, and the directive stays retired.
		d := must(s.DirectiveRatify(op(), core.DirectiveRatifyRequest{Scope: core.ScopeGlobal, Title: "Retire me", Rule: "r"}))(t)
		first := must(s.DirectiveRetire(op(), core.DirectiveRetireRequest{Code: d.Code}))(t)
		if first.Status != core.DirectiveRetired || first.RetiredAt == nil {
			t.Errorf("first retirement = %+v", first)
		}
		_, err := s.DirectiveRetire(op(), core.DirectiveRetireRequest{Code: d.Code})
		wantKind(t, err, core.KindRefused, "second directive_retire of the same code")
		ds := must(s.DirectiveList(mainCtx(), core.DirectiveListRequest{}))(t)
		if titles := directiveTitles(ds.Directives); slices.Contains(titles, "Retire me") {
			t.Errorf("retired directive is still listed: %v", titles)
		}
	}},
	{"directive/from_learning", func(t T, s core.Service) {
		l := must(s.LearningAdd(mainCtx(), core.LearningAddRequest{Kind: core.LearningFinding, Title: "Check redirects", Body: "b"}))(t)
		req := core.DirectiveRatifyRequest{FromLearning: &l.ID, Scope: core.ScopeGlobal, Title: "Check redirects", Rule: "Every redirect has an origin check."}
		_, err := s.DirectiveRatify(op(), req)
		wantKind(t, err, core.KindRefused, "ratifying a proposed learning")
		must(s.LearningDecide(op(), core.LearningDecideRequest{ID: l.ID, Status: core.LearningAccepted}))(t)
		d := must(s.DirectiveRatify(op(), req))(t)
		if d.SourceLearning == nil || *d.SourceLearning != l.ID {
			t.Errorf("directive source = %v, want %d", d.SourceLearning, l.ID)
		}
		after := must(s.LearningList(mainCtx(), core.LearningListRequest{}))(t)
		if len(after.Learnings) != 1 || after.Learnings[0].Status != core.LearningApplied {
			t.Errorf("learning after ratification = %+v, want applied", after.Learnings)
		}
		// The rule reaches another project's next session.
		ds := must(s.DirectiveList(as(projB, "main"), core.DirectiveListRequest{}))(t)
		if len(ds.Directives) != 1 || ds.Directives[0].Code != d.Code {
			t.Errorf("directives in %s = %+v", projB, ds.Directives)
		}
	}},
}

var searchCases = []Case{
	{"recall/across_projects", func(t T, s core.Service) {
		ctxB := as(projB, "main")
		res := must(s.TaskStart(ctxB, core.TaskStartRequest{Title: "Migrate webhook signatures", Goal: "Verify webhook signatures with HMAC-SHA256."}))(t)
		req := fullClose(res.ID, 0)
		req.Lessons = []core.Lesson{{Kind: core.LessonWrongAssumption, Text: "Webhook bodies must be verified before JSON decoding.", Why: "Decoding reorders keys."}}
		req.Mistakes = []core.Mistake{{Agent: "main", Mistake: "Compared webhook signatures with ==", Impact: core.ImpactHigh, Prevention: "Use hmac.Equal"}}
		must(s.TaskClose(ctxB, req))(t)
		must(s.TaskStart(ctxB, core.TaskStartRequest{Title: "Unrelated chore", Goal: "Bump the linter.", Queue: true}))(t)
		must(s.DirectiveRatify(op(), core.DirectiveRatifyRequest{Scope: core.ScopeGlobal, Title: "Constant-time compare", Rule: "Compare secrets with constant-time functions."}))(t)

		got := must(s.Recall(mainCtx(), core.RecallRequest{Goal: "Add webhook signature checks to the API"}))(t)
		if len(got.Lessons) == 0 || got.Lessons[0].TaskID != res.ID || got.Lessons[0].Project != projB {
			t.Errorf("recall lessons = %+v, want the %s lesson from %s", got.Lessons, projB, res.ID)
		}
		if len(got.Mistakes) == 0 || got.Mistakes[0].TaskID != res.ID {
			t.Errorf("recall mistakes = %+v", got.Mistakes)
		}
		if len(got.Tasks) == 0 || got.Tasks[0].ID != res.ID {
			t.Errorf("recall tasks = %+v, want %s first", got.Tasks, res.ID)
		}
		for _, task := range got.Tasks {
			if task.Title == "Unrelated chore" {
				t.Errorf("recall returned an unrelated task")
			}
		}
		if titles := directiveTitles(got.Directives); !slices.Contains(titles, "Constant-time compare") {
			t.Errorf("recall directives = %v", titles)
		}
		_, err := s.Recall(mainCtx(), core.RecallRequest{})
		wantKind(t, err, core.KindInvalid, "recall without a goal")
	}},
	{"search/hides_retired_directives", func(t T, s core.Service) {
		// CONTRACT §6: a retired directive is not a hit, as it is
		// not listed anywhere else. A second, active directive holds the same word,
		// so the search must find that one and only that one. A search that found
		// nothing at all would not pass.
		retired := must(s.DirectiveRatify(op(), core.DirectiveRatifyRequest{Scope: core.ScopeGlobal, Title: "Limit requests", Rule: "Rate limit every endpoint."}))(t)
		active := must(s.DirectiveRatify(op(), core.DirectiveRatifyRequest{Scope: core.ScopeGlobal, Title: "Limit logins", Rule: "Lock an account after five failed logins."}))(t)
		must(s.DirectiveRetire(op(), core.DirectiveRetireRequest{Code: retired.Code}))(t)
		res := must(s.Search(mainCtx(), core.SearchRequest{Query: "limit", Kinds: []core.HitKind{core.HitDirective}}))(t)
		if len(res.Hits) != 1 || res.Hits[0].ID != active.Code {
			t.Errorf("search of limit after a retire = %+v, want exactly the active directive %s", res.Hits, active.Code)
		}
	}},
	{"search/finds_lessons_and_mistakes", func(t T, s core.Service) {
		// CONTRACT §6: lesson and mistake are kinds of search. The rows come from
		// task_close, not from a learning, so they are found only once a close
		// has written them.
		res := must(s.TaskStart(mainCtx(), core.TaskStartRequest{Title: "Tune the pool", Goal: "Pool sizing."}))(t)
		req := fullClose(res.ID, 0)
		req.Lessons = []core.Lesson{{Kind: core.LessonReuse, Text: "The walrus pool needs a warm start.", Why: "Cold starts time out."}}
		req.Mistakes = []core.Mistake{{Agent: "main", Mistake: "Sized the walrus pool by hand", Impact: core.ImpactMed, Prevention: "Measure first"}}
		must(s.TaskClose(mainCtx(), req))(t)

		for kind, want := range map[core.HitKind]string{core.HitLesson: "lesson", core.HitMistake: "mistake"} {
			got := must(s.Search(mainCtx(), core.SearchRequest{Query: "walrus", Kinds: []core.HitKind{kind}}))(t)
			if len(got.Hits) != 1 || got.Hits[0].Kind != kind || got.Hits[0].TaskID != res.ID {
				t.Errorf("search of %s kind = %+v, want one hit on %s", want, got.Hits, res.ID)
			}
		}
	}},
	{"search/finds_each_kind", func(t T, s core.Service) {
		res := must(s.TaskStart(mainCtx(), core.TaskStartRequest{Title: "Tune the zeppelin cache", Goal: "Cache hit rate over 90%."}))(t)
		must(s.EventLog(mainCtx(), core.EventLogRequest{TaskID: res.ID, Kind: core.EventNote, Text: "The quokka endpoint is slow."}))(t)
		must(s.LearningAdd(mainCtx(), core.LearningAddRequest{Kind: core.LearningPattern, Title: "Narwhal batching", Body: "Batch writes."}))(t)
		must(s.DirectiveRatify(op(), core.DirectiveRatifyRequest{Scope: core.ScopeGlobal, Title: "Pangolin rule", Rule: "Never skip the pangolin check."}))(t)

		for word, kind := range map[string]core.HitKind{
			"zeppelin": core.HitTask, "quokka": core.HitEvent, "narwhal": core.HitLearning,
			"pangolin": core.HitDirective,
		} {
			got := must(s.Search(mainCtx(), core.SearchRequest{Query: word}))(t)
			if len(got.Hits) == 0 || got.Hits[0].Kind != kind {
				t.Errorf("search %q = %+v, want a %s first", word, got.Hits, kind)
				continue
			}
			if got.Hits[0].Snippet == "" {
				t.Errorf("search %q hit has no snippet", word)
			}
		}
		only := must(s.Search(mainCtx(), core.SearchRequest{Query: "zeppelin", Kinds: []core.HitKind{core.HitEvent}}))(t)
		if len(only.Hits) != 0 {
			t.Errorf("search limited to events found %+v", only.Hits)
		}
		// Another project's rows need all_projects.
		mine := must(s.Search(as(projB, "main"), core.SearchRequest{Query: "quokka"}))(t)
		if len(mine.Hits) != 0 {
			t.Errorf("search in %s found %s rows: %+v", projB, projA, mine.Hits)
		}
		all := must(s.Search(as(projB, "main"), core.SearchRequest{Query: "quokka", AllProjects: true}))(t)
		if len(all.Hits) == 0 {
			t.Errorf("all_projects search found nothing")
		}
		// A query is text, never syntax: punctuation must not error.
		must(s.Search(mainCtx(), core.SearchRequest{Query: `"unbalanced AND (OR* -`}))(t)
		_, err := s.Search(mainCtx(), core.SearchRequest{})
		wantKind(t, err, core.KindInvalid, "empty query")
	}},
}
