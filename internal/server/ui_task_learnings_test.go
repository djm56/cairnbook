package server

import (
	"net/http"
	"strings"
	"testing"
)

// TestLearningsPagesShowOnlyLearnings checks that the learnings pages list learnings and no close lessons (#303):
// the "Lessons from closed tasks" section of #299 is gone, for an operator and for a viewer.
func TestLearningsPagesShowOnlyLearnings(t *testing.T) {
	st := openStore(t)
	seedPages(t, st, plainText)
	s := startPages(t, st)
	for _, path := range []string{"/ui/p/acme-api/learnings?status=all", "/ui/learnings?status=all"} {
		for role, c := range map[string]*http.Cookie{"operator": s.ops, "viewer": s.viewers} {
			_, body := readPage(t, noRedirect(), s.base+path, c)
			if strings.Contains(body, "Lessons from closed tasks") || strings.Contains(body, "a slip") {
				t.Errorf("%s as %s still shows close lessons", path, role)
			}
			if !strings.Contains(body, plainText.body) {
				t.Errorf("%s as %s lacks the learning", path, role)
			}
		}
	}
}

// TestDecideFormChoosesNothing checks that a proposed learning's decide form starts with no decision chosen, and
// refuses to submit until one is (#303).
func TestDecideFormChoosesNothing(t *testing.T) {
	st := openStore(t)
	seedPages(t, st, plainText)
	s := startPages(t, st)
	_, body := readPage(t, noRedirect(), s.base+"/ui/p/acme-api/learnings", s.ops)
	for _, want := range []string{
		`<select name="status" required>`,
		`<option value="" selected disabled>Choose a decision</option>`,
		`<option value="accepted">accepted</option>`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("the decide form lacks %q", want)
		}
	}
}

// TestTasksListCounts checks a task row's count line: a closed task names its lesson, mistake and learning counts,
// and an open task with none names nothing. A count of zero is left out (#299, #303).
func TestTasksListCounts(t *testing.T) {
	st := openStore(t)
	seedPages(t, st, plainText)
	s := startPages(t, st)
	_, body := readPage(t, noRedirect(), s.base+"/ui/tasks", s.ops)
	// Each count is its own link into the task page (#318), once, on the closed task's row.
	for _, want := range []string{`#lessons">1 lesson</a>`, `#mistakes">1 mistake</a>`, `#learnings">1 learning</a>`} {
		if got := strings.Count(body, want); got != 1 {
			t.Errorf("%q appears %d times, want once, on the closed task's row", want, got)
		}
	}
	if strings.Contains(body, " 0 ") || strings.Contains(body, "0 mistakes") || strings.Contains(body, "0 learnings") {
		t.Error("a count of zero is shown")
	}
}

// TestClosedTaskLinksToItsCloseRecord checks the task page (#299, #323): a closed task names its counts in the
// header, with a link to its close record; an open task has no such link. Since #323 the five sections keep one
// order, journal before close, for a closed task and an open one, so the close record no longer moves.
func TestClosedTaskLinksToItsCloseRecord(t *testing.T) {
	st := openStore(t)
	f := seedPages(t, st, plainText)
	s := startPages(t, st)

	_, body := readPage(t, noRedirect(), s.base+"/ui/p/acme-api/tasks/"+f.closedID, s.ops)
	if !strings.Contains(body, `<a href="#close">Close record: 1 lesson · 1 mistake</a>`) {
		t.Error("the closed task's header does not link to its close record with the counts")
	}
	if c, j := strings.Index(body, `id="close"`), strings.Index(body, `id="journal"`); c < 0 || j < 0 || c < j {
		t.Errorf("closed task: close record at %d, journal at %d; want the close section after the journal", c, j)
	}
	if n := strings.Count(body, `id="close"`); n != 1 {
		t.Errorf("closed task: %d close records, want one", n)
	}

	_, body = readPage(t, noRedirect(), s.base+"/ui/p/acme-api/tasks/"+f.activeID, s.ops)
	if c, j := strings.Index(body, `id="close"`), strings.Index(body, `id="journal"`); c < 0 || j < 0 || c < j {
		t.Errorf("open task: close record at %d, journal at %d; want the close record last", c, j)
	}
	if strings.Contains(body, "Close record") && strings.Contains(body, `href="#close"`) {
		t.Error("an open task's header links to a close record")
	}
}

// TestTaskPageListsItsLearnings checks the task page's "Learnings from this task" list (#303): the closed task
// lists the learning proposed with it, linked to the learning on its project's page and counted in the header, to
// an operator and to a viewer. Since #323 the Learnings section is always there, before Close; the open task, with
// no learning, says so and lists none.
func TestTaskPageListsItsLearnings(t *testing.T) {
	st := openStore(t)
	f := seedPages(t, st, plainText)
	s := startPages(t, st)
	for role, c := range map[string]*http.Cookie{"operator": s.ops, "viewer": s.viewers} {
		_, body := readPage(t, noRedirect(), s.base+"/ui/p/acme-api/tasks/"+f.closedID, c)
		for _, want := range []string{
			`<h3>Learnings from this task</h3>`,
			`<a href="#learnings">1 learning</a>`,
			`href="/ui/p/acme-api/learnings?status=proposed#l-`,
		} {
			if !strings.Contains(body, want) {
				t.Errorf("closed task as %s lacks %q", role, want)
			}
		}
		if cl, l := strings.Index(body, `id="close"`), strings.Index(body, `id="learnings"`); cl < 0 || l > cl {
			t.Errorf("closed task as %s: learnings at %d, close record at %d; want the learnings before it", role, l, cl)
		}
	}
	_, body := readPage(t, noRedirect(), s.base+"/ui/p/acme-api/tasks/"+f.activeID, s.ops)
	if strings.Contains(body, `id="learning-`) || !strings.Contains(body, "No learning was proposed with this task.") {
		t.Error("the open task, with no learning, lists a learning or does not say there is none")
	}
}
