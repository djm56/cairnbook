package server

import (
	"net/http"
	"strings"
	"testing"
)

// TestLearningsPagesShowCloseLessons checks the section the learnings pages gain (#299): the lessons and mistakes
// of the latest closed tasks, read from their close records, each linking to its task's close record. Both the
// project's page and the all-projects page show it, to an operator and to a viewer.
func TestLearningsPagesShowCloseLessons(t *testing.T) {
	st := openStore(t)
	f := seedPages(t, st, plainText)
	s := startPages(t, st)
	for _, path := range []string{"/ui/p/acme-api/learnings", "/ui/learnings"} {
		for role, c := range map[string]*http.Cookie{"operator": s.ops, "viewer": s.viewers} {
			_, body := readPage(t, noRedirect(), s.base+path, c)
			for _, want := range []string{
				`<h2 id="closes">Lessons from closed tasks</h2>`,
				plainText.lesson,
				"a slip",
				`/ui/p/acme-api/tasks/` + f.closedID + `#close`,
			} {
				if !strings.Contains(body, want) {
					t.Errorf("%s as %s lacks %q", path, role, want)
				}
			}
		}
	}
}

// TestTasksListCountsCloseLessons checks that a closed task's row names its lesson and mistake counts, and that an
// open task's row names none (#299).
func TestTasksListCountsCloseLessons(t *testing.T) {
	st := openStore(t)
	seedPages(t, st, plainText)
	s := startPages(t, st)
	_, body := readPage(t, noRedirect(), s.base+"/ui/tasks", s.ops)
	if got := strings.Count(body, "1 lesson · 1 mistake"); got != 1 {
		t.Errorf("the count line appears %d times, want once, on the closed task's row", got)
	}
}

// TestClosedTaskShowsItsCloseRecordFirst checks the task page (#299): a closed task puts its close record above
// the journal and names its counts in the header, with a link to it; an open task keeps the close record last.
func TestClosedTaskShowsItsCloseRecordFirst(t *testing.T) {
	st := openStore(t)
	f := seedPages(t, st, plainText)
	s := startPages(t, st)

	_, body := readPage(t, noRedirect(), s.base+"/ui/p/acme-api/tasks/"+f.closedID, s.ops)
	if !strings.Contains(body, `<a href="#close">Close record: 1 lesson · 1 mistake</a>`) {
		t.Error("the closed task's header does not link to its close record with the counts")
	}
	if c, j := strings.Index(body, `id="close"`), strings.Index(body, `id="journal"`); c < 0 || j < 0 || c > j {
		t.Errorf("closed task: close record at %d, journal at %d; want the close record first", c, j)
	}
	if n := strings.Count(body, `id="close"`); n != 1 {
		t.Errorf("closed task: %d close records, want one", n)
	}

	_, body = readPage(t, noRedirect(), s.base+"/ui/p/acme-api/tasks/"+f.activeID, s.ops)
	if c, j := strings.Index(body, `id="close"`), strings.Index(body, `id="journal"`); c < 0 || j < 0 || c < j {
		t.Errorf("open task: close record at %d, journal at %d; want the close record last", c, j)
	}
	if strings.Contains(body, "Close record: ") {
		t.Error("an open task's header names close counts")
	}
}
