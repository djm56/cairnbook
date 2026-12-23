package ui

import (
	"bytes"
	"net/url"
	"strings"
	"testing"

	"github.com/djm56/cairnbook/internal/core"
)

// renderPage runs one page's template with v, as render does, and returns the HTML.
func renderPage(t *testing.T, name string, v view) string {
	t.Helper()
	v.Section = sections[name]
	var buf bytes.Buffer
	if err := pages[name].ExecuteTemplate(&buf, "layout", v); err != nil {
		t.Fatalf("render %s: %v", name, err)
	}
	return buf.String()
}

// TestStepGlyphs checks the cairn of each step status: done grey for a step that is over,
// current Carbon for the active one, planned pale for one still to come.
func TestStepGlyphs(t *testing.T) {
	for st, want := range map[core.StepStatus]string{
		core.StepDone: "done", core.StepFailed: "done", core.StepSkipped: "done",
		core.StepActive: "current", core.StepPending: "planned",
	} {
		if got := stepGlyph(st); got != want {
			t.Errorf("stepGlyph(%s) = %s, want %s", st, got, want)
		}
	}
}

// TestTaskTrailMarksTheCurrentStep checks the task page (#257): one cairn a step, the blaze
// (aria-current="step") on the active step only, every status a word in a pill, and the
// criteria as a table that stacks with its labels.
func TestTaskTrailMarksTheCurrentStep(t *testing.T) {
	page := taskPage{
		Project: "acme-api", ID: "task-20261205-01", Title: "A task", Status: "active", Priority: "high",
		OpenedAt: "2026-12-05 09:00", UpdatedAt: "2026-12-05 10:00",
		Steps: []stepRow{
			{Number: 1, Title: "one", Agent: "dev", Status: "done", Glyph: "done"},
			{Number: 2, Title: "two", Agent: "dev", Status: "active", Glyph: "current"},
			{Number: 3, Title: "three", Agent: "dev", Status: "pending", Glyph: "planned"},
		},
		Criteria: []criterionRow{{Ord: 1, Criterion: "it works"}},
		Events:   []eventRow{{At: "2026-12-05 10:00", Kind: "note", Agent: "dev", Text: "<b>kept as text</b>"}},
	}
	body := renderPage(t, "task", view{Title: page.ID, Nav: &navView{Name: "ops", Role: "operator"}, Page: page})
	for want, n := range map[string]int{
		`aria-current="step"`:                          1,
		`src="/ui/static/img/cairn-done.svg"`:          1,
		`src="/ui/static/img/cairn-current.svg"`:       1,
		`src="/ui/static/img/cairn-planned.svg"`:       1,
		`<span class="pill pill-active">active</span>`: 2,
		`<table class="stack">`:                        1,
		`data-label="Result"`:                          1,
		`&lt;b&gt;kept as text&lt;/b&gt;`:              1,
	} {
		if got := strings.Count(body, want); got != n {
			t.Errorf("%s: %d, want %d", want, got, n)
		}
	}
	if !strings.Contains(body, `<li class="trail-step" aria-current="step">`) {
		t.Error("the blaze is not on the active step")
	}
	body = strings.ReplaceAll(body, appScriptTag, "")
	for _, bad := range []string{" style=", "<script"} {
		if strings.Contains(body, bad) {
			t.Errorf("the task page carries %q", bad)
		}
	}
}

// TestTasksListStacksWithLabels checks the tasks list (#257): a row per task with its title
// linked, its id in mono, its status in a pill, and a label on every cell that stacks.
func TestTasksListStacksWithLabels(t *testing.T) {
	page := tasksPage{Tasks: []taskRow{
		{ID: "task-20261205-01", Project: "acme-api", Title: "A task", Status: "blocked", Priority: "high", UpdatedAt: "2026-12-05 10:00", Href: "/ui/p/acme-api/tasks/task-20261205-01"},
	}}
	body := renderPage(t, "tasks", view{Title: "Tasks", Nav: &navView{Name: "ops", Role: "operator"}, Page: page})
	for _, want := range []string{
		`<tr class="task-row">`,
		`<a href="/ui/p/acme-api/tasks/task-20261205-01">A task</a>`,
		`<span class="row-id">task-20261205-01</span>`,
		`<td data-label="Status"><span class="pill pill-blocked">blocked</span></td>`,
		`data-label="Project"`, `data-label="Priority"`, `data-label="Updated"`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("the tasks list lacks %q", want)
		}
	}
}

// TestTasksListLinksProjectAndCounts checks #318: the Project cell links to the tasks list
// filtered by that project, and the counts are separate links into the task page.
func TestTasksListLinksProjectAndCounts(t *testing.T) {
	href := "/ui/p/acme-api/tasks/task-20261205-01"
	page := tasksPage{Tasks: []taskRow{{
		ID: "task-20261205-01", Project: "acme-api", ProjectHref: projectTasksHref("acme-api"),
		Title: "A task", Status: "done", Priority: "high", Href: href,
		Counts: []countLink{
			{Text: "2 lessons", Href: href + "#lessons"},
			{Text: "3 mistakes", Href: href + "#mistakes"},
			{Text: "3 learnings", Href: href + "#learnings"},
		},
	}}}
	body := renderPage(t, "tasks", view{Title: "Tasks", Nav: &navView{Name: "ops", Role: "operator"}, Page: page})
	for _, want := range []string{
		`<td class="id" data-label="Project"><a href="/ui/tasks?project=acme-api">acme-api</a></td>`,
		`<a href="` + href + `#lessons">2 lessons</a>`,
		`<a href="` + href + `#mistakes">3 mistakes</a>`,
		`<a href="` + href + `#learnings">3 learnings</a>`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("the tasks list lacks %q", want)
		}
	}
	if got := projectTasksHref("bad name/"); got != "" {
		t.Errorf("projectTasksHref of an invalid name = %q, want empty", got)
	}
}

// TestCountLinks checks the count links of a task row (#318): the normal case, a zero count
// (text "") left out, no links without a base href, and a trailing text with no anchor ignored.
func TestCountLinks(t *testing.T) {
	base := "/ui/p/acme-api/tasks/task-20261205-01"
	for name, tc := range map[string]struct {
		base  string
		pairs []string
		want  []countLink
	}{
		"normal": {base, []string{"2 lessons", "#lessons", "1 mistake", "#mistakes"},
			[]countLink{{"2 lessons", base + "#lessons"}, {"1 mistake", base + "#mistakes"}}},
		"zero count left out": {base, []string{"", "#lessons", "3 learnings", "#learnings"},
			[]countLink{{"3 learnings", base + "#learnings"}}},
		"empty base":      {"", []string{"2 lessons", "#lessons"}, nil},
		"odd-length list": {base, []string{"2 lessons", "#lessons", "1 mistake"}, []countLink{{"2 lessons", base + "#lessons"}}},
		"no pairs":        {base, nil, nil},
	} {
		got := countLinks(tc.base, tc.pairs...)
		if len(got) != len(tc.want) {
			t.Errorf("%s: %v, want %v", name, got, tc.want)
			continue
		}
		for i := range got {
			if got[i] != tc.want[i] {
				t.Errorf("%s: link %d = %v, want %v", name, i, got[i], tc.want[i])
			}
		}
	}
}

// TestDashboardRunningProjectLink checks #318: the running-tasks table links the project to
// its tasks list, and shows plain text when the row has no ProjectHref.
func TestDashboardRunningProjectLink(t *testing.T) {
	page := dashboardPage{RunningCount: 2, Running: []taskRow{
		{ID: "task-20261205-01", Project: "acme-api", ProjectHref: projectTasksHref("acme-api"), Title: "A", Priority: "high"},
		{ID: "task-20261205-02", Project: "bad name", Title: "B", Priority: "low"},
	}}
	body := renderPage(t, "dashboard", view{Title: "Dashboard", Nav: &navView{Name: "ops", Role: "operator"}, Page: page})
	if want := `<td class="id" data-label="Project"><a href="/ui/tasks?project=acme-api">acme-api</a></td>`; !strings.Contains(body, want) {
		t.Errorf("the dashboard lacks %q", want)
	}
	if want := `<td class="id" data-label="Project">bad name</td>`; !strings.Contains(body, want) {
		t.Errorf("the dashboard lacks plain text %q", want)
	}
}

// filteredTasksPage is a tasks page as the handler builds it for a filter: project acme-api
// selected, status open selected, the search text q, page 2 of 3 of 45 tasks, and one task.
func filteredTasksPage(q string) tasksPage {
	links := url.Values{"project": {"acme-api"}, "status": {"open"}}
	if q != "" {
		links.Set("q", q)
	}
	return tasksPage{
		Project:        "acme-api",
		ProjectOptions: optionsOf("acme-api", "All projects", "", "acme-api", "acme-web"),
		StatusOptions:  optionsOf("open", "any status", "", "open", "active"),
		Query:          q,
		Filtered:       true,
		Pager:          newPager(2, 45, pageSize, "task", "tasks", pageHrefFunc("/ui/tasks", links)),
		Requested:      2,
		Tasks:          []taskRow{{ID: "task-20261205-01", Project: "acme-api", Title: "A task", Status: "open", Priority: "high"}},
	}
}

// TestTasksFormKeepsItsValues checks the filter form of #319: the project select shows the
// project, with All projects first, the status select shows its status, the search field keeps
// the text, and a Clear link to the plain list shows because a filter is set. The search text
// comes back as text: markup in it is escaped, in the field.
func TestTasksFormKeepsItsValues(t *testing.T) {
	body := renderPage(t, "tasks", view{Title: "Tasks", Nav: &navView{Name: "ops", Role: "operator"},
		Page: filteredTasksPage(`<b>"x"</b>`)})
	for _, want := range []string{
		`<form method="get" action="/ui/tasks" class="filter"`,
		`<select name="project"><option value="">All projects</option><option value="acme-api" selected>acme-api</option>`,
		`<option value="open" selected>open</option>`,
		`<input type="search" name="q" value="&lt;b&gt;&#34;x&#34;&lt;/b&gt;" maxlength="200">`,
		`<a class="button quiet" href="/ui/tasks">Clear filters</a>`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("the tasks form lacks %q", want)
		}
	}
	if strings.Contains(body, `<b>"x"</b>`) {
		t.Error("the search text reached the page unescaped")
	}
}

// TestTasksFormHasNoClearLinkWithoutAFilter checks that the Clear link shows only when a
// filter is set.
func TestTasksFormHasNoClearLinkWithoutAFilter(t *testing.T) {
	page := tasksPage{
		ProjectOptions: optionsOf("", "All projects", "", "acme-api"),
		StatusOptions:  optionsOf("", "any status", "", "open"),
	}
	body := renderPage(t, "tasks", view{Title: "Tasks", Nav: &navView{Name: "ops", Role: "operator"}, Page: page})
	if strings.Contains(body, "Clear filters") {
		t.Error("the tasks form offers Clear with no filter set")
	}
	if !strings.Contains(body, "No task matches these filters.") {
		t.Error("an empty list does not say so")
	}
}

// TestTasksPagerRendersAndKeepsFilters checks the pager block on the tasks page: the count in
// words, the nav landmark, the current page marked aria-current and not a link, and every other
// link carrying the filters.
func TestTasksPagerRendersAndKeepsFilters(t *testing.T) {
	body := renderPage(t, "tasks", view{Title: "Tasks", Nav: &navView{Name: "ops", Role: "operator"},
		Page: filteredTasksPage("fix")})
	for _, want := range []string{
		`<p class="pager-count">Page 2 of 3 · 45 tasks</p>`,
		`<nav aria-label="Pages">`,
		`<span class="pager-num" aria-current="page">2</span>`,
		`href="/ui/tasks?project=acme-api&amp;q=fix&amp;status=open"`,
		`href="/ui/tasks?page=3&amp;project=acme-api&amp;q=fix&amp;status=open" rel="next"`,
		`aria-label="Page 3">3</a>`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("the tasks pager lacks %q", want)
		}
	}
	if n := strings.Count(body, `aria-current="page"`); n != 2 {
		// One is the nav item of the tasks section, the other the current page number.
		t.Errorf(`aria-current="page" appears %d times, want 2`, n)
	}
}

// TestTasksPastTheEndLinksBackToPageOne checks that a page past the last shows an empty state
// with a link to page 1, which keeps the filters, and no row of numbers.
func TestTasksPastTheEndLinksBackToPageOne(t *testing.T) {
	page := filteredTasksPage("fix")
	page.Tasks = nil
	page.Requested = 9
	page.Pager = newPager(9, 45, pageSize, "task", "tasks", pageHrefFunc("/ui/tasks", url.Values{"q": {"fix"}}))
	page.PastEnd = true
	body := renderPage(t, "tasks", view{Title: "Tasks", Nav: &navView{Name: "ops", Role: "operator"}, Page: page})
	for _, want := range []string{
		"There is no page 9. These filters match 45 tasks, on 3 pages.",
		`<a class="button quiet" href="/ui/tasks?q=fix">Go to page 1</a>`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("the past-the-end page lacks %q", want)
		}
	}
	if strings.Contains(body, `aria-label="Pages"`) {
		t.Error("a page past the end shows a row of page numbers")
	}
}

// TestPageNumber checks the page parameter: absent is page 1, a whole number from 1 up to the
// bound is itself, and anything else is not ok.
func TestPageNumber(t *testing.T) {
	for v, want := range map[string]int{"": 1, "1": 1, "7": 7, "100000": 100000} {
		if got, ok := pageNumber(v); !ok || got != want {
			t.Errorf("pageNumber(%q) = %d, %v; want %d", v, got, ok, want)
		}
	}
	for _, v := range []string{"0", "-1", "abc", "1.5", "100001", "99999999999999999999", " 2"} {
		if _, ok := pageNumber(v); ok {
			t.Errorf("pageNumber(%q) is ok, want not", v)
		}
	}
}

// TestTruncateRunes checks that the search text is cut by characters, never in the middle of one.
func TestTruncateRunes(t *testing.T) {
	if got := truncateRunes("abc", 5); got != "abc" {
		t.Errorf("short text = %q, want it unchanged", got)
	}
	if got := truncateRunes("héllo wörld", 4); got != "héll" {
		t.Errorf("cut text = %q, want héll", got)
	}
}

// TestTaskPageSectionIds checks #318: lessons, mistakes and each learning have an id the
// tasks and learnings lists link to, and the project name links to its tasks.
func TestTaskPageSectionIds(t *testing.T) {
	page := taskPage{
		Project: "acme-api", ProjectHref: projectTasksHref("acme-api"), ID: "task-20261205-01",
		Title: "A task", Status: "done", Priority: "high", HasClose: true,
		Lessons:   []lessonRow{{Kind: "win", Text: "l"}},
		Mistakes:  []mistakeRow{{Agent: "dev", Mistake: "m", Impact: "low"}},
		Learnings: []learningRow{{ID: 7, Status: "proposed", Kind: "finding", Title: "T", Href: "/x"}},
	}
	body := renderPage(t, "task", view{Title: page.ID, Nav: &navView{Name: "ops", Role: "operator"}, Page: page})
	for _, want := range []string{
		`id="lessons"`, `id="mistakes"`, `id="learning-7"`, `id="learnings"`, `id="close"`,
		`<a href="/ui/tasks?project=acme-api">acme-api</a>`,
	} {
		if n := strings.Count(body, want); n != 1 {
			t.Errorf("%s: %d, want 1", want, n)
		}
	}
}

// closedTaskPage is a closed task that fills every section, for the task tab tests.
func closedTaskPage() taskPage {
	return taskPage{
		Project: "acme-api", ProjectHref: projectTasksHref("acme-api"), ID: "task-20261205-01",
		Title: "A task", Status: "done", Priority: "high", HasClose: true, Goal: "ship it",
		OutcomeSummary: "shipped", NextAction: "none",
		Steps:        []stepRow{{Number: 1, Title: "one", Agent: "dev", Status: "done", Glyph: "done"}},
		Events:       []eventRow{{At: "2026-12-05 10:00", Kind: "note", Agent: "dev", Text: "entry"}},
		Lessons:      []lessonRow{{Kind: "win", Text: "l"}},
		Mistakes:     []mistakeRow{{Agent: "dev", Mistake: "m", Impact: "low"}},
		Deliverables: []fileRow{{Path: "a.go"}},
		Learnings:    []learningRow{{ID: 7, Status: "proposed", Kind: "finding", Title: "T", Href: "/x"}},
	}
}

// sectionOf returns the HTML of the task page section with this id: from its opening tag to the
// next section of the six, or to the end of the page for the last.
func sectionOf(t *testing.T, body, id string) string {
	t.Helper()
	ids := []string{"overview", "steps", "journal", "learnings", "close", "tokens"}
	start := strings.Index(body, `<section id="`+id+`" class="tab-panel"`)
	if start < 0 {
		t.Fatalf("no section %q", id)
	}
	rest := body[start+1:]
	end := len(rest)
	for i, name := range ids {
		if name == id && i+1 < len(ids) {
			if n := strings.Index(rest, `<section id="`+ids[i+1]+`" class="tab-panel"`); n >= 0 {
				end = n
			}
		}
	}
	return rest[:end]
}

// TestTaskPageHasSixSectionsInOrder checks #323 and the tokens tab for a viewer and an operator
// alike (the page holds no action form): six sections with the ids overview, steps, journal,
// learnings, close and tokens, in that order, each labelled by its heading, and a nav of in-page
// links to them in the same order.
func TestTaskPageHasSixSectionsInOrder(t *testing.T) {
	ids := []string{"overview", "steps", "journal", "learnings", "close", "tokens"}
	for _, role := range []string{"viewer", "operator"} {
		body := renderPage(t, "task", view{Title: "t", Nav: &navView{Name: "n", Role: role}, Page: closedTaskPage()})
		last := -1
		for _, id := range ids {
			at := strings.Index(body, `<section id="`+id+`" class="tab-panel" aria-labelledby="`+id+`-heading">`)
			if at < 0 {
				t.Fatalf("%s: no section %q", role, id)
			}
			if at <= last {
				t.Errorf("%s: section %q is out of order", role, id)
			}
			last = at
			if !strings.Contains(body, `<a href="#`+id+`">`) {
				t.Errorf("%s: the nav lacks a link to #%s", role, id)
			}
			if !strings.Contains(body, `<h2 id="`+id+`-heading"`) {
				t.Errorf("%s: section %q has no heading", role, id)
			}
		}
		if n := strings.Count(body, `<nav class="tab-nav" aria-label="Task sections">`); n != 1 {
			t.Errorf("%s: %d tab navs, want 1", role, n)
		}
		if n := strings.Count(body, `class="tab-panel"`); n != 6 {
			t.Errorf("%s: %d sections, want 6", role, n)
		}
		// The nav lists them in the same order as the sections.
		nav := body[strings.Index(body, `<nav class="tab-nav"`):]
		nav = nav[:strings.Index(nav, "</nav>")]
		pos := -1
		for _, id := range ids {
			at := strings.Index(nav, `<a href="#`+id+`">`)
			if at <= pos {
				t.Errorf("%s: the nav link to #%s is missing or out of order", role, id)
			}
			pos = at
		}
	}
}

// TestTaskPageKeepsItsContentInTheRightSection checks that each part of the page sits in its
// section (#323) and that the ids lessons, mistakes and learning-{id} are still there, inside
// Learnings. The close summary and deliverables sit in Close.
func TestTaskPageKeepsItsContentInTheRightSection(t *testing.T) {
	body := renderPage(t, "task", view{Title: "t", Nav: &navView{Name: "n", Role: "operator"}, Page: closedTaskPage()})
	for id, wants := range map[string][]string{
		"overview":  {"ship it", `id="brief"`, "Next action", "Facts"},
		"steps":     {`class="trail"`},
		"journal":   {`class="journal"`, "entry"},
		"learnings": {`id="learning-7"`, `id="lessons"`, `id="mistakes"`},
		"close":     {"Outcome", "Deliverables", "a.go"},
	} {
		sec := sectionOf(t, body, id)
		for _, want := range wants {
			if !strings.Contains(sec, want) {
				t.Errorf("section %s lacks %q", id, want)
			}
		}
	}
	for _, id := range []string{"lessons", "mistakes", "learning-7"} {
		if strings.Contains(sectionOf(t, body, "close"), `id="`+id+`"`) {
			t.Errorf("#%s is in Close, want Learnings", id)
		}
	}
	// An open task has all six sections too, with a close state and no lessons.
	open := closedTaskPage()
	open.HasClose, open.Lessons, open.Mistakes, open.Status = false, nil, nil, "active"
	body = renderPage(t, "task", view{Title: "t", Nav: &navView{Name: "n", Role: "viewer"}, Page: open})
	if !strings.Contains(sectionOf(t, body, "close"), "This task has no close record.") {
		t.Error("an open task's Close section does not say it has no close record")
	}
}
