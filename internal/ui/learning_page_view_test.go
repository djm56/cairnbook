package ui

import (
	"strings"
	"testing"
	"time"

	"github.com/djm56/cairnbook/internal/core"
)

// TestHistoryRowsKeepCoreOrderAndLinks checks the conversion of a decision history (#320): the order
// core gives (oldest first) is kept, a superseded_by becomes a link to the learning's own page, a
// deferral keeps its day, a backfilled row stays marked, and the time is the UI's stamp.
func TestHistoryRowsKeepCoreOrderAndLinks(t *testing.T) {
	by, until := int64(12), time.Date(2027, 1, 2, 0, 0, 0, 0, time.UTC)
	at := time.Date(2026, 12, 1, 9, 30, 0, 0, time.UTC)
	rows := historyRowsOf([]core.LearningDecision{
		{Status: core.LearningAccepted, Note: "first", DecidedBy: "ops", DecidedAt: at, Backfilled: true},
		{Status: core.LearningSuperseded, Note: "second", SupersededBy: &by, DecidedBy: "ops", DecidedAt: at.Add(time.Hour)},
		{Status: core.LearningDeferred, DeferredUntil: &until, DecidedBy: "ops", DecidedAt: at.Add(2 * time.Hour)},
	})
	if len(rows) != 3 || rows[0].Note != "first" || rows[1].Note != "second" || rows[2].Status != "deferred" {
		t.Fatalf("rows = %+v, want the three in the order given", rows)
	}
	if !rows[0].Backfilled || rows[1].Backfilled {
		t.Errorf("backfilled = %v, %v; want true then false", rows[0].Backfilled, rows[1].Backfilled)
	}
	if rows[1].SupersededBy != "#12" || rows[1].SupersededHref != "/ui/learnings/12" {
		t.Errorf("superseded = %q %q, want #12 linked to /ui/learnings/12", rows[1].SupersededBy, rows[1].SupersededHref)
	}
	if rows[2].DeferredUntil != "2027-01-02" || rows[0].DeferredUntil != "" {
		t.Errorf("deferred_until = %q and %q, want the day on the deferral only", rows[2].DeferredUntil, rows[0].DeferredUntil)
	}
	if rows[0].DecidedAt != "2026-12-01 09:30 UTC" {
		t.Errorf("decided at = %q, want the UI's stamp", rows[0].DecidedAt)
	}
}

// TestDirectiveLinksOfLinksOnlyValidCodes checks that a source directive's code is linked to the
// directive's own page (#322), and that a code that is not of the form D-0001 is shown without a link.
func TestDirectiveLinksOfLinksOnlyValidCodes(t *testing.T) {
	got := directiveLinksOf([]string{"D-0007", "x\"><script>"})
	if got[0].Href != "/ui/directives/D-0007" || got[1].Href != "" || got[1].Code != "x\"><script>" {
		t.Errorf("links = %+v, want D-0007 linked and the odd code left unlinked", got)
	}
}

// learningViewPage is a page of a decided learning for the template tests.
func learningViewPage() learningPage {
	return learningPage{
		Learning: learningRow{ID: 4, Project: "acme-api", Kind: "finding", Title: "A title", Body: "A body", Status: "accepted", PageHref: "/ui/learnings/4"},
		ListHref: "/ui/learnings?status=accepted",
		History: []decisionRow{
			{Status: "accepted", DecidedBy: "", DecidedAt: "2026-12-01 09:30 UTC", Note: "from before", Backfilled: true},
			{Status: "rejected", DecidedBy: "ops", DecidedAt: "2026-12-02 09:30 UTC", Note: "<b>now</b>"},
		},
	}
}

// TestLearningTemplateShowsBackfilledRowAndEscapesNotes checks the history list (#320): a row recorded
// before history was kept says so, once, and a row with no name says that; a note with markup is
// text; and a learning with no history says no decision is recorded.
func TestLearningTemplateShowsBackfilledRowAndEscapesNotes(t *testing.T) {
	body := renderPage(t, "learning", view{Title: "Learning 4", Nav: &navView{}, Page: learningViewPage()})
	for want, n := range map[string]int{
		`<span class="muted">recorded before history was kept</span>`: 1,
		`<span class="id">name not recorded</span>`:                   1,
		`<span class="id">ops</span>`:                                 1,
		`<div class="pre">&lt;b&gt;now&lt;/b&gt;</div>`:               1,
		`<span class="pill pill-rejected">rejected</span>`:            1,
		`<li>`: 2,
	} {
		if got := strings.Count(body, want); got != n {
			t.Errorf("%s: %d, want %d", want, got, n)
		}
	}
	if strings.Index(body, "from before") > strings.Index(body, "&lt;b&gt;now") {
		t.Error("the history is not in the order given")
	}
	if strings.Contains(body, "<b>now</b>") {
		t.Error("the note's markup reached the page unescaped")
	}
	// The note names the doubt rather than stating the deduction as fact (CONTRACT §9 item 62).
	const inferred = `inferred, and may be wrong: the learning may instead have been applied by hand before the directive was ratified`
	if strings.Contains(body, inferred) {
		t.Error("a row that is not inferred carries the inferred note")
	}
	deduced := learningViewPage()
	deduced.History[0].Inferred = true
	if got := strings.Count(renderPage(t, "learning", view{Title: "Learning 4", Nav: &navView{}, Page: deduced}), inferred); got != 1 {
		t.Errorf("inferred note appears %d times, want once, on the inferred row", got)
	}
	empty := learningViewPage()
	empty.History = nil
	if body := renderPage(t, "learning", view{Title: "Learning 4", Nav: &navView{}, Page: empty}); !strings.Contains(body, "No decision is recorded.") {
		t.Error("a learning with no history does not say so")
	}
}

// TestLearningTemplateWarnsOnceAndGivesTheViewerNoForm checks where the source warning shows: inside
// the form for an operator, on the page for a viewer, once either way, with the sentence the
// design gives and the directive's code linked. The viewer's page has no form and no csrf field.
func TestLearningTemplateWarnsOnceAndGivesTheViewerNoForm(t *testing.T) {
	const sentence = `This learning is a source of directive <a class="id" href="/ui/directives/D-0003">D-0003</a>. Changing its decision does not change the directive.`
	sources := []directiveLink{{Code: "D-0003", Href: "/ui/directives/D-0003"}}

	viewer := learningViewPage()
	viewer.Sources = sources
	vb := renderPage(t, "learning", view{Title: "Learning 4", Nav: &navView{}, Page: viewer})
	if strings.Count(vb, sentence) != 1 || strings.Contains(vb, "<form") || strings.Contains(vb, `name="csrf"`) {
		t.Errorf("viewer's page: warning %d times, form or csrf present; want once and no form", strings.Count(vb, sentence))
	}

	op := viewer
	op.Operator = true
	op.Decide = &decideForm{ID: 4, Action: "/ui/learnings/4/decide", CSRF: "tok", FromPage: true, Redecision: true, NoDefer: true, Sources: sources}
	ob := renderPage(t, "learning", view{Title: "Learning 4", Nav: &navView{CSRF: "tok", Operator: true}, Page: op})
	form, warn := strings.Index(ob, `<form method="post"`), strings.Index(ob, sentence)
	if strings.Count(ob, sentence) != 1 || form < 0 || warn < form {
		t.Errorf("operator's page: warning %d times at %d, form at %d; want once inside the form", strings.Count(ob, sentence), warn, form)
	}
	for _, want := range []string{
		`<input type="hidden" name="csrf" value="tok">`, `<input type="hidden" name="from" value="learning">`,
		`Decide again`, `say why you are changing the decision`, `<textarea name="note" rows="2" required>`,
	} {
		if !strings.Contains(ob, want) {
			t.Errorf("operator's re-decision form lacks %q", want)
		}
	}
	if strings.Contains(ob, `value="deferred"`) || strings.Contains(ob, `name="until"`) {
		t.Error("a re-decision form offers Defer")
	}
	if !strings.Contains(ob, `name="superseded_by"`) {
		t.Error("the form has no superseded_by field")
	}
}

// TestLearningsListTemplateFiltersAndPager checks the list across projects (#320): Clear shows only
// when a filter is set, the project select shows only with options, the category keeps its value,
// and the pager draws its numbers; a page past the end links back to page 1 and an empty list says so.
func TestLearningsListTemplateFiltersAndPager(t *testing.T) {
	links := pageHrefFunc("/ui/learnings", map[string][]string{"kind": {"finding"}})
	base := learningsPage{
		AllProjects: true, FormAction: "/ui/learnings", ClearHref: "/ui/learnings", Category: "ui-tables",
		ProjectOptions: optionsOf("acme-api", "All projects", "", "acme-api", "acme-web"),
		StatusOptions:  optionsOf("proposed", "", "proposed", "all"),
		KindOptions:    optionsOf("finding", "any kind", "", "finding"),
		Learnings:      []learningRow{{ID: 1, Kind: "finding", Title: "One", Status: "proposed", PageHref: "/ui/learnings/1"}},
		Pager:          newPager(2, 41, pageSize, "learning", "learnings", links), Requested: 2,
	}
	plain := renderPage(t, "learnings", view{Title: "Learnings", Nav: &navView{}, Page: base})
	if strings.Contains(plain, "Clear filters") {
		t.Error("an unfiltered list shows the Clear link")
	}
	for _, want := range []string{
		`<option value="acme-api" selected>acme-api</option>`, `name="category" value="ui-tables"`,
		`<h2 id="l-1"><a href="/ui/learnings/1">One</a></h2>`, `Page 2 of 3 · 41 learnings`,
		`href="/ui/learnings?kind=finding&amp;page=3" rel="next"`, `href="/ui/learnings?kind=finding" rel="prev"`,
	} {
		if !strings.Contains(plain, want) {
			t.Errorf("the list lacks %q", want)
		}
	}
	filtered := base
	filtered.Filtered = true
	if body := renderPage(t, "learnings", view{Title: "Learnings", Nav: &navView{}, Page: filtered}); !strings.Contains(body, `<a class="button quiet" href="/ui/learnings">Clear filters</a>`) {
		t.Error("a filtered list has no Clear link")
	}
	own := base
	own.AllProjects, own.Project, own.ProjectOptions, own.FormAction = false, "acme-api", nil, "/ui/p/acme-api/learnings"
	if body := renderPage(t, "learnings", view{Title: "Learnings", Nav: &navView{}, Page: own}); strings.Contains(body, `name="project"`) {
		t.Error("a project's own page carries a project select")
	}

	past := learningsPage{AllProjects: true, FormAction: "/ui/learnings", Requested: 9, PastEnd: true,
		Pager: newPager(9, 41, pageSize, "learning", "learnings", pageHrefFunc("/ui/learnings", nil))}
	if body := renderPage(t, "learnings", view{Title: "Learnings", Nav: &navView{}, Page: past}); !strings.Contains(body, `There is no page 9. These filters match 41 learnings, on 3 pages.`) ||
		!strings.Contains(body, `<a class="button quiet" href="/ui/learnings">Go to page 1</a>`) {
		t.Error("a page past the end has no message or no way back")
	}
	none := learningsPage{AllProjects: true, FormAction: "/ui/learnings"}
	if body := renderPage(t, "learnings", view{Title: "Learnings", Nav: &navView{}, Page: none}); !strings.Contains(body, "No learning matches these filters.") {
		t.Error("an empty list does not say so")
	}
}
