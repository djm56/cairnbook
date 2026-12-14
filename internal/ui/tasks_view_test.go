package ui

import (
	"bytes"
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
	if want := `<td class="id"><a href="/ui/tasks?project=acme-api">acme-api</a></td>`; !strings.Contains(body, want) {
		t.Errorf("the dashboard lacks %q", want)
	}
	if want := `<td class="id">bad name</td>`; !strings.Contains(body, want) {
		t.Errorf("the dashboard lacks plain text %q", want)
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
