package ui

import (
	"strings"
	"testing"
)

// TestProjectSwitchesKeepTheirFields checks the project page (#259): each switch is an on/off
// pair under its own field name with the values on and off, the stored value checked; a viewer
// sees the same values as words in pills and no form.
func TestProjectSwitchesKeepTheirFields(t *testing.T) {
	page := projectPage{Name: "acme-api", Parallel: "off", Operator: true, Switches: []switchRow{
		{Key: "require_summary", Label: "Summary", State: "on", On: true},
		{Key: "require_lessons", Label: "Lessons, or a reason for none", State: "off"},
	}}
	op := renderPage(t, "project", view{Title: "acme-api", Nav: &navView{CSRF: "c"}, Page: page})
	for want, n := range map[string]int{
		`<input type="radio" name="require_summary" value="on" checked>`:  1,
		`<input type="radio" name="require_summary" value="off">`:         1,
		`<input type="radio" name="require_lessons" value="off" checked>`: 1,
		`<input type="radio" name="parallel_tasks" value="off" checked>`:  1,
		`name="display_name"`: 1,
		`method="post"`:       1,
	} {
		if got := strings.Count(op, want); got != n {
			t.Errorf("operator: %s: %d, want %d", want, got, n)
		}
	}
	page.Operator = false
	viewer := renderPage(t, "project", view{Title: "acme-api", Nav: &navView{}, Page: page})
	if strings.Contains(viewer, "<form") || strings.Contains(viewer, `name="csrf"`) {
		t.Error("a viewer's project page carries a form")
	}
	for _, want := range []string{`<span class="pill pill-on">on</span>`, `<span class="pill pill-off">off</span>`} {
		if !strings.Contains(viewer, want) {
			t.Errorf("a viewer's project page lacks %s", want)
		}
	}
}

// TestProjectCardMeter checks that the close-policy meter is filled by class, never by an
// inline style.
func TestProjectCardMeter(t *testing.T) {
	body := renderPage(t, "projects", view{Title: "Projects", Nav: &navView{}, Page: projectsPage{
		Projects: []projectRow{{Name: "acme-api", Parallel: "on", CloseOn: "3 of 5", CloseCount: 3}},
	}})
	if !strings.Contains(body, `class="meter meter-3"`) || strings.Contains(body, "style=") {
		t.Error("the meter is not set by its class")
	}
}
