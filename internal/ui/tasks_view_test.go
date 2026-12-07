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
