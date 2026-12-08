package core_test

import (
	"context"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/djm56/cairnbook/internal/core"
	"github.com/djm56/cairnbook/internal/store"
)

// seedProject creates a project row, so a project directive can name it.
func seedProject(t *testing.T, st *store.Store, name string) {
	t.Helper()
	now := time.Now().UTC()
	err := store.EnsureProject(context.Background(), st, store.ProjectRow{
		Name: name, CreatedAt: now, LastSeenAt: now, Settings: `{"parallel_tasks":false}`,
	})
	if err != nil {
		t.Fatalf("seed project %s: %v", name, err)
	}
}

// insertDirective writes a directive row, with the next code, through the
// store, so the read and search tests do not depend on directive_ratify. A
// retired directive gets a retired_at time.
func insertDirective(t *testing.T, st *store.Store, scope, project, agent, title, status string) {
	t.Helper()
	ctx := context.Background()
	now := time.Now().UTC()
	row := store.DirectiveRow{
		Scope: scope, Project: project, Agent: agent, Title: title, Rule: "rule of " + title,
		Status: status, RatifiedBy: "operator", RatifiedAt: &now,
	}
	if status == "retired" {
		row.RetiredAt = &now
	}
	err := st.WithTx(ctx, func(q store.Querier) error {
		code, err := store.NextDirectiveCode(ctx, q)
		if err != nil {
			return err
		}
		row.Code = code
		_, err = store.InsertDirective(ctx, q, row)
		return err
	})
	if err != nil {
		t.Fatalf("insert directive %s: %v", title, err)
	}
}

// directiveTitles returns the titles of ds in order.
func directiveTitles(ds []core.Directive) []string {
	var out []string
	for _, d := range ds {
		out = append(out, d.Title)
	}
	return out
}

// TestDirectiveReadsByScope checks directive_list and task_current's directives
// against the scopes CONTRACT §5 names. The list is ranked (agent, project, then
// global, newest first), holds only active directives, and with an agent set
// narrows the agent-scoped ones to that role. task_current gives the project's
// directives with no task active too, and the agent scope of the caller's role.
func TestDirectiveReadsByScope(t *testing.T) {
	s, st := openLocal(t)
	seedProject(t, st, "acme-api")
	seedProject(t, st, "acme-web")
	insertDirective(t, st, "global", "", "", "global", "active")
	insertDirective(t, st, "project", "acme-api", "", "project-a", "active")
	insertDirective(t, st, "project", "acme-web", "", "project-b", "active")
	insertDirective(t, st, "agent", "", "reviewer", "reviewer-only", "active")
	insertDirective(t, st, "global", "", "", "retired", "retired")
	ctx := agent("acme-api", "main")

	cases := []struct {
		name  string
		agent string
		want  []string
	}{
		{"no agent: every agent scope", "", []string{"reviewer-only", "project-a", "global"}},
		{"main: agent scopes narrowed away", "main", []string{"project-a", "global"}},
		{"reviewer: its own agent scope", "reviewer", []string{"reviewer-only", "project-a", "global"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, err := s.DirectiveList(ctx, core.DirectiveListRequest{Agent: c.agent})
			if err != nil {
				t.Fatal(err)
			}
			if titles := directiveTitles(got.Directives); !slices.Equal(titles, c.want) {
				t.Errorf("directive_list(agent %q) = %v, want %v", c.agent, titles, c.want)
			}
		})
	}

	// With no task active, task_current still answers with the project's
	// directives. It gives the caller's own role's agent scope only: main's,
	// so the reviewer's directive is not listed for a main session.
	cur, err := s.TaskCurrent(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if cur.Task != nil {
		t.Fatalf("TaskCurrent with no task = %s", cur.Task.ID)
	}
	if want := []string{"project-a", "global"}; !slices.Equal(directiveTitles(cur.Directives), want) {
		t.Errorf("TaskCurrent directives = %v, want %v", directiveTitles(cur.Directives), want)
	}
}

// TestLearningListFilters checks learning_list's filters and paging. A status
// other than proposed is set through the store here, so the test does not
// depend on learning_decide.
func TestLearningListFilters(t *testing.T) {
	s, st := openLocal(t)
	seedProject(t, st, "acme-web")
	ctx := agent("acme-api", "main")
	a := mustLearning(ctx, t, s, core.LearningAddRequest{Kind: core.LearningFinding, Title: "a", Body: "b", Target: "reviewer"})
	b := mustLearning(ctx, t, s, core.LearningAddRequest{Kind: core.LearningPattern, Title: "b", Body: "b"})
	c := mustLearning(agent("acme-web", "main"), t, s, core.LearningAddRequest{Kind: core.LearningFinding, Title: "c", Body: "b"})

	// Mark b accepted, the way a later decision would.
	row, err := store.GetLearningAnyProject(context.Background(), st, b.ID)
	if err != nil {
		t.Fatal(err)
	}
	row.Status = string(core.LearningAccepted)
	if err := st.WithTx(context.Background(), func(q store.Querier) error {
		return store.UpdateLearning(context.Background(), q, row)
	}); err != nil {
		t.Fatal(err)
	}

	ids := func(ls []core.Learning) []int64 {
		var out []int64
		for _, l := range ls {
			out = append(out, l.ID)
		}
		return out
	}
	list := func(req core.LearningListRequest) []int64 {
		t.Helper()
		got, err := s.LearningList(ctx, req)
		if err != nil {
			t.Fatalf("LearningList(%+v): %v", req, err)
		}
		return ids(got.Learnings)
	}
	if got := list(core.LearningListRequest{}); !slices.Equal(got, []int64{b.ID, a.ID}) {
		t.Errorf("own project, newest first = %v, want [%d %d]", got, b.ID, a.ID)
	}
	if got := list(core.LearningListRequest{Status: []core.LearningStatus{core.LearningProposed}}); !slices.Equal(got, []int64{a.ID}) {
		t.Errorf("proposed = %v, want [%d]", got, a.ID)
	}
	if got := list(core.LearningListRequest{AllProjects: true, Kind: []core.LearningKind{core.LearningPattern}}); !slices.Equal(got, []int64{b.ID}) {
		t.Errorf("patterns across projects = %v, want [%d]", got, b.ID)
	}
	if got := list(core.LearningListRequest{Target: "reviewer"}); !slices.Equal(got, []int64{a.ID}) {
		t.Errorf("target reviewer = %v, want [%d]", got, a.ID)
	}
	if got := list(core.LearningListRequest{AllProjects: true}); !slices.Equal(got, []int64{c.ID, b.ID, a.ID}) {
		t.Errorf("all projects = %v, want [%d %d %d]", got, c.ID, b.ID, a.ID)
	}

	// Paging one at a time walks the three rows and then stops.
	var walked []int64
	cursor := ""
	for pages := 0; pages < 5; pages++ {
		got, err := s.LearningList(ctx, core.LearningListRequest{AllProjects: true, Limit: 1, Cursor: cursor})
		if err != nil {
			t.Fatal(err)
		}
		walked = append(walked, ids(got.Learnings)...)
		if got.Next == "" {
			break
		}
		cursor = got.Next
	}
	if !slices.Equal(walked, []int64{c.ID, b.ID, a.ID}) {
		t.Errorf("paged walk = %v, want [%d %d %d]", walked, c.ID, b.ID, a.ID)
	}

	for name, req := range map[string]core.LearningListRequest{
		"unknown status":  {Status: []core.LearningStatus{"gossip"}},
		"unknown kind":    {Kind: []core.LearningKind{"rumour"}},
		"bad cursor":      {Cursor: "!!!"},
		"limit too large": {Limit: core.MaxLimit + 1},
	} {
		_, err := s.LearningList(ctx, req)
		if core.KindOf(err) != core.KindInvalid {
			t.Errorf("%s: error %v, want invalid", name, err)
		}
	}
}

// TestTaskCurrentResultShape pins what task_current returns while a task is
// active: the task, its criteria and steps in order, the five newest events with
// the newest first, the project's directives, and the count of other active
// tasks. Six notes are logged, so the answer holds notes 6 to 2 and not note 1.
// The reads run in one snapshot (CONTRACT §9 item 35); this test checks the
// shape of that answer, not the snapshot itself.
func TestTaskCurrentResultShape(t *testing.T) {
	s, st := openLocal(t)
	seedProject(t, st, "acme-api")
	insertDirective(t, st, "global", "", "", "global-rule", "active")
	insertDirective(t, st, "project", "acme-api", "", "project-rule", "active")
	ctx := agent("acme-api", "main")

	res, err := s.TaskStart(ctx, core.TaskStartRequest{
		Title: "t", Goal: "g", Criteria: []string{"c1", "c2"},
		Steps: []core.StepInput{{Title: "one"}, {Title: "two"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	for i := 1; i <= 6; i++ {
		if _, err := s.EventLog(ctx, core.EventLogRequest{TaskID: res.ID, Kind: core.EventNote, Text: fmt.Sprintf("note %d", i)}); err != nil {
			t.Fatal(err)
		}
	}

	cur, err := s.TaskCurrent(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if cur.Task == nil || cur.Task.ID != res.ID {
		t.Fatalf("TaskCurrent task = %+v, want %s", cur.Task, res.ID)
	}
	if cur.OtherActive != 0 {
		t.Errorf("other_active = %d, want 0", cur.OtherActive)
	}
	if len(cur.Criteria) != 2 || cur.Criteria[1].Ord != 2 || cur.Criteria[1].Criterion != "c2" {
		t.Errorf("criteria = %+v, want c1 and c2 in order", cur.Criteria)
	}
	if len(cur.Steps) != 2 || cur.Steps[0].Number != 1 || cur.Steps[0].Title != "one" || cur.Steps[1].Title != "two" {
		t.Errorf("steps = %+v, want one and two in order", cur.Steps)
	}
	var texts []string
	for _, e := range cur.RecentEvents {
		texts = append(texts, e.Text)
	}
	if want := []string{"note 6", "note 5", "note 4", "note 3", "note 2"}; !slices.Equal(texts, want) {
		t.Errorf("recent events = %v, want %v", texts, want)
	}
	if want := []string{"project-rule", "global-rule"}; !slices.Equal(directiveTitles(cur.Directives), want) {
		t.Errorf("directives = %v, want %v", directiveTitles(cur.Directives), want)
	}
}

// TestReadsDoNotMoveLastSeenAt checks that reads leave the project's last_seen_at
// where the last write put it (CONTRACT §1.1, §9 item 38). The Service has no
// read of a project, so the row is read through the store. A write must move the
// time on, or the reads would pass for the wrong reason, so one is made at the
// end.
func TestReadsDoNotMoveLastSeenAt(t *testing.T) {
	s, st := openLocal(t)
	ctx := agent("acme-api", "main")
	lastSeen := func() time.Time {
		t.Helper()
		row, err := store.GetProject(context.Background(), st, "acme-api")
		if err != nil {
			t.Fatal(err)
		}
		return row.LastSeenAt
	}

	res, err := s.TaskStart(ctx, core.TaskStartRequest{Title: "t", Goal: "g", Steps: []core.StepInput{{Title: "one"}}})
	if err != nil {
		t.Fatal(err)
	}
	seen := lastSeen()

	// The sleep puts each later time after the write's, so a read that moved
	// last_seen_at would show.
	time.Sleep(2 * time.Millisecond)
	if _, err := s.TaskCurrent(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := s.TaskGet(ctx, core.TaskGetRequest{ID: res.ID}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.TaskList(ctx, core.TaskListRequest{}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.TaskGet(ctx, core.TaskGetRequest{ID: res.ID, Section: core.SectionEvents}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.DirectiveList(ctx, core.DirectiveListRequest{}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.LearningList(ctx, core.LearningListRequest{}); err != nil {
		t.Fatal(err)
	}
	if got := lastSeen(); !got.Equal(seen) {
		t.Errorf("last_seen_at after reads = %v, want %v: a read moved it", got, seen)
	}

	// A write does move it on, so the check above is not passing for want of a change.
	time.Sleep(2 * time.Millisecond)
	if _, err := s.TaskUpdate(ctx, core.TaskUpdateRequest{ID: res.ID, NextAction: ptr("next")}); err != nil {
		t.Fatal(err)
	}
	if got := lastSeen(); !got.After(seen) {
		t.Errorf("last_seen_at after a write = %v, want later than %v", got, seen)
	}
}

// ptr returns a pointer to v, for optional request fields in this file.
func ptr[V any](v V) *V { return &v }

// mustLearning adds a learning and fails the test on error.
// TestLearningListByTask checks learning_list's task_id filter (#303): only the learnings proposed
// with that task come back, newest first, and an unknown task id lists none.
func TestLearningListByTask(t *testing.T) {
	s, _ := openLocal(t)
	ctx := agent("acme-api", "main")
	res, err := s.TaskStart(ctx, core.TaskStartRequest{Title: "t", Goal: "g", Steps: []core.StepInput{{Title: "one"}}})
	if err != nil {
		t.Fatal(err)
	}
	id := res.ID
	a := mustLearning(ctx, t, s, core.LearningAddRequest{Kind: core.LearningFinding, Title: "a", Body: "b", TaskID: id})
	mustLearning(ctx, t, s, core.LearningAddRequest{Kind: core.LearningPattern, Title: "no task", Body: "b"})
	b := mustLearning(ctx, t, s, core.LearningAddRequest{Kind: core.LearningAgentNote, Title: "b", Body: "b", TaskID: id})
	got, err := s.LearningList(ctx, core.LearningListRequest{TaskID: id})
	if err != nil {
		t.Fatal(err)
	}
	var ids []int64
	for _, l := range got.Learnings {
		ids = append(ids, l.ID)
	}
	if !slices.Equal(ids, []int64{b.ID, a.ID}) {
		t.Errorf("task %s = %v, want [%d %d]", id, ids, b.ID, a.ID)
	}
	none, err := s.LearningList(ctx, core.LearningListRequest{TaskID: "task-20000101-01"})
	if err != nil {
		t.Fatal(err)
	}
	if len(none.Learnings) != 0 {
		t.Errorf("an unknown task lists %d learnings, want none", len(none.Learnings))
	}
}

func mustLearning(ctx context.Context, t *testing.T, s *core.Local, req core.LearningAddRequest) *core.Learning {
	t.Helper()
	l, err := s.LearningAdd(ctx, req)
	if err != nil {
		t.Fatalf("LearningAdd: %v", err)
	}
	return l
}
