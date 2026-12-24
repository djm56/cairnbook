package ui

import (
	"strings"
	"testing"

	"github.com/djm56/cairnbook/internal/core"
)

// TestLearningTaskLinkOpensAtTheLearning checks #318: the Task link of a learning opens the
// task page at that learning's id.
func TestLearningTaskLinkOpensAtTheLearning(t *testing.T) {
	l := core.Learning{ID: 9, Project: "acme-api", TaskID: "task-20261205-01", Status: core.LearningProposed}
	row := learningRowOf(l)
	want := "/ui/p/acme-api/tasks/task-20261205-01#learning-9"
	if row.TaskHref != want {
		t.Fatalf("TaskHref = %q, want %q", row.TaskHref, want)
	}
	body := renderPage(t, "learnings", view{Title: "Learnings", Nav: &navView{CSRF: "c"},
		Page: learningsPage{AllProjects: true, Learnings: []learningRow{row}}})
	if !strings.Contains(body, `<a href="`+want+`">task-20261205-01</a>`) {
		t.Errorf("the learnings page lacks the task link %q", want)
	}
}

// TestLearningWithASecretIsMarkedHeldBack checks the hold-back mark (M6.8 item 5): a proposed
// learning whose text looks like a secret carries the pill "held back from AI review", a clean one
// and an already decided one do not. The learning's own page carries the pill too.
func TestLearningWithASecretIsMarkedHeldBack(t *testing.T) {
	// Built from pieces, so no line of the source is a whole credential.
	leaky := "token gh" + "p_" + strings.Repeat("q", 36)
	rows := []learningRow{
		learningRowOf(core.Learning{ID: 1, Project: "acme-api", Kind: core.LearningFinding, Title: "leaky", Body: leaky, Status: core.LearningProposed}),
		learningRowOf(core.Learning{ID: 2, Project: "acme-api", Kind: core.LearningFinding, Title: "clean", Body: "plain", Status: core.LearningProposed}),
		learningRowOf(core.Learning{ID: 3, Project: "acme-api", Kind: core.LearningFinding, Title: "decided", Body: leaky, Status: core.LearningAccepted}),
	}
	if !rows[0].HeldBack || rows[1].HeldBack || rows[2].HeldBack {
		t.Fatalf("HeldBack = %v %v %v, want true false false", rows[0].HeldBack, rows[1].HeldBack, rows[2].HeldBack)
	}
	body := renderPage(t, "learnings", view{Title: "Learnings", Nav: &navView{CSRF: "c"}, Page: learningsPage{AllProjects: true, Learnings: rows}})
	if n := strings.Count(body, `held back from AI review</span>`); n != 1 {
		t.Errorf("the page has %d held-back pills, want 1", n)
	}
	page := renderPage(t, "learning", view{Title: "Learning", Nav: &navView{CSRF: "c"}, Page: learningPage{Learning: rows[0]}})
	if !strings.Contains(page, `held back from AI review</span>`) {
		t.Errorf("the learning's own page lacks the held-back pill")
	}
}

// TestLearningsShowStatusAsAWord checks the learnings page (#258): each learning a card with its
// status and kind as words in pills, proposed in lilac, and the decide form, with its required
// note, only on a proposed learning for an operator.
func TestLearningsShowStatusAsAWord(t *testing.T) {
	page := learningsPage{AllProjects: true, Operator: true, Learnings: []learningRow{
		{ID: 7, Project: "acme-api", Kind: "finding", Title: "Proposed one", Status: "proposed",
			Decide: &decideForm{ID: 7, Status: "accepted", Action: "/ui/learnings/7/decide"}},
		{ID: 8, Project: "acme-api", Kind: "pattern", Title: "Accepted one", Status: "accepted", Ratifiable: true},
	}}
	body := renderPage(t, "learnings", view{Title: "Learnings", Nav: &navView{CSRF: "c"}, Page: page})
	for want, n := range map[string]int{
		`<span class="pill pill-proposed">proposed</span>`:                    1,
		`<span class="pill pill-accepted">accepted</span>`:                    1,
		`<span class="pill pill-kind">finding</span>`:                         1,
		`<form method="post" action="/ui/learnings/7/decide" class="decide">`: 1,
		`<textarea name="note" rows="2" required>`:                            1,
		`href="/ui/directives/new?from_learning=8"`:                           1,
		`<article class="card entry"`:                                         2,
	} {
		if got := strings.Count(body, want); got != n {
			t.Errorf("%s: %d, want %d", want, got, n)
		}
	}
}

// TestExpiredDirectiveIsFlaggedInRed checks the directives page (#258): an expired directive
// carries the word expired in the red pill and the red edge; an active one carries neither; a
// viewer's page has no action form and no ratify link. Since #322 the list is a table of rows, and
// each row's detail, with its pill again and its two forms, is in a <template> beside it, so a pill
// shows twice a directive: in the row and in its template.
func TestExpiredDirectiveIsFlaggedInRed(t *testing.T) {
	rows := []directiveRow{
		{Code: "D-0001", Href: "/ui/directives/D-0001", Scope: "global", State: "expired", Title: "Old rule", Rule: "r", Actions: true, CSRF: "c"},
		{Code: "D-0002", Href: "/ui/directives/D-0002", Scope: "project acme-api", State: "active", Title: "New rule", Rule: "r", Actions: true, CSRF: "c"},
	}
	op := renderPage(t, "directives", view{Title: "Directives", Nav: &navView{CSRF: "c"},
		Page: directivesPage{Operator: true, Expired: 1, Active: 2, Directives: rows}})
	for want, n := range map[string]int{
		`<span class="pill pill-expired">expired</span>`: 2,
		`<tr class="dir-row dir-expired"`:                1,
		`<span class="pill pill-active">active</span>`:   2,
		`<div class="figure alert">`:                     1,
		`method="post"`:                                  4,
		`href="/ui/directives/new"`:                      1,
	} {
		if got := strings.Count(op, want); got != n {
			t.Errorf("operator: %s: %d, want %d", want, got, n)
		}
	}
	for i := range rows {
		rows[i].Actions = false
	}
	viewer := renderPage(t, "directives", view{Title: "Directives", Nav: &navView{},
		Page: directivesPage{Expired: 1, Active: 2, Directives: rows}})
	for _, bad := range []string{`method="post"`, `name="csrf"`, `href="/ui/directives/new"`} {
		if strings.Contains(viewer, bad) {
			t.Errorf("a viewer's directives page carries %q", bad)
		}
	}
}
