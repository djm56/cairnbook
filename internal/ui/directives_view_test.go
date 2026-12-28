package ui

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/djm56/cairnbook/internal/core"
)

// The template and view tests of #322: the compact directives list, the directive's own page, the
// dialog's markup and the script's source. The pages over a real core and store are tested in
// internal/server (ui_directive_page_test.go).

// directiveFixtureRows is two operator rows of the list: an active one from a learning, and an
// expired one from a proposal, each with its Href and forms.
func directiveFixtureRows() []directiveRow {
	return []directiveRow{
		{
			Code: "D-0001", Href: "/ui/directives/D-0001", Scope: "global", State: "active",
			Title: "First rule", Rule: "Rule one.", Rationale: "Because.", AppliesWhen: "Always.",
			RatifiedBy: "ops", RatifiedAt: "2026-12-01 09:30 UTC", ReviewBy: "2027-03-01",
			SourceLearning: "7", SourceLearningHref: "/ui/learnings/7",
			Actions: true, CSRF: "tok", ReaffirmBy: "2027-03-01",
		},
		{
			Code: "D-0002", Href: "/ui/directives/D-0002", Scope: "project acme-api", State: "expired",
			Title: "Second rule", Rule: "Rule two.", RatifiedBy: "ops", RatifiedAt: "2026-12-02 09:30 UTC",
			ReviewBy: "2026-12-10", SourceProposal: "5", Actions: true, CSRF: "tok", ReaffirmBy: "2027-03-01",
		},
	}
}

// countCase is one expectation of a rendered page: the text, and how many times it appears.
type countCase struct {
	want string
	n    int
}

// checkCounts fails the test for each case whose text does not appear in body exactly n times.
func checkCounts(t *testing.T, label, body string, cases []countCase) {
	t.Helper()
	for _, c := range cases {
		if got := strings.Count(body, c.want); got != c.n {
			t.Errorf("%s: %s: %d, want %d", label, c.want, got, c.n)
		}
	}
}

// renderDirectivesPage renders the directives page over page, as the operator or a viewer sees it.
func renderDirectivesPage(t *testing.T, operator bool, page directivesPage) string {
	t.Helper()
	nav := &navView{CSRF: "tok", Operator: operator}
	return renderPage(t, "directives", view{Title: "Directives", Nav: nav, Page: page})
}

// TestDirectivesListIsCompactWithOneTemplateAndOneDialog checks the list markup (#322): a table of
// rows with the code, title, scope, status pill and review day, each code and title a link to the
// directive's page; the rule is not in a row but in that row's <template>, once; the dialog is drawn
// once; the old #d-CODE anchor stays on the row; the table stacks with a label on each cell.
func TestDirectivesListIsCompactWithOneTemplateAndOneDialog(t *testing.T) {
	body := renderDirectivesPage(t, true, directivesPage{Operator: true, Active: 1, Expired: 1, Directives: directiveFixtureRows()})
	checkCounts(t, "operator's list", body, []countCase{
		{`<table class="stack">`, 1},
		{`<tr class="dir-row dir-active" id="d-D-0001">`, 1},
		{`<tr class="dir-row dir-expired" id="d-D-0002">`, 1},
		{`<a class="dir-link" href="/ui/directives/D-0001" data-code="D-0001">First rule</a>`, 1},
		{`<a class="dir-link" href="/ui/directives/D-0001" data-code="D-0001">D-0001</a>`, 1},
		{`<a class="dir-link" href="/ui/directives/D-0002" data-code="D-0002">Second rule</a>`, 1},
		{`<td data-label="Scope"><span class="pill pill-kind">project <span class="name">acme-api</span></span></td>`, 1},
		{`<td class="id when" data-label="Review by"><span class="stamp"><span class="date">2026-12-10</span></span></td>`, 1},
		{`<td data-label="Status"><span class="pill pill-expired">expired</span></td>`, 1},
		{`<template data-directive="D-0001"><h2 class="dir-heading">First rule</h2>`, 1},
		{`<template data-directive="D-0002"><h2 class="dir-heading">Second rule</h2>`, 1},
		{`<dialog class="directive-dialog" id="directive-dialog" aria-labelledby="directive-dialog-title">`, 1},
		{`data-close`, 1},
		// The rule is in the template only: a row shows no rule text.
		{`Rule one.`, 1},
		{`Rule two.`, 1},
		// The detail of each row holds its two forms, plain forms that return to the directive's page.
		{`method="post"`, 4},
		{`<input type="hidden" name="csrf" value="tok">`, 4},
		{`<input type="hidden" name="from" value="directive">`, 4},
		{`action="/ui/directives/D-0001/reaffirm"`, 1},
		{`action="/ui/directives/D-0002/retire"`, 1},
	})
	if got := strings.Count(body, "<template"); got != 2 {
		t.Errorf("%d templates, want one for each of the 2 rows", got)
	}
	if got := strings.Count(body, "<dialog"); got != 1 {
		t.Errorf("%d dialogs, want 1", got)
	}
	if strings.Contains(body, `<article class="card dir`) || strings.Contains(body, `class="dirs"`) {
		t.Error("the list still draws a card for each directive")
	}
	if strings.Contains(body, "<script>") || strings.Contains(strings.ReplaceAll(body, appScriptTag, ""), "<script") {
		t.Error("the page carries a script of its own")
	}
}

// TestDirectivesListGivesAViewerTheDetailButNoForm checks D24 on the list: a viewer's rows and
// templates are drawn, and not one form that posts or csrf field.
func TestDirectivesListGivesAViewerTheDetailButNoForm(t *testing.T) {
	rows := directiveFixtureRows()
	for i := range rows {
		rows[i].Actions, rows[i].CSRF = false, ""
	}
	body := renderDirectivesPage(t, false, directivesPage{Directives: rows})
	if got := strings.Count(body, "<template data-directive="); got != 2 {
		t.Errorf("a viewer's list has %d templates, want 2", got)
	}
	for _, bad := range []string{`method="post"`, `name="csrf"`, `name="from"`, ">Reaffirm<", ">Retire<", `href="/ui/directives/new"`} {
		if strings.Contains(body, bad) {
			t.Errorf("a viewer's list carries %q", bad)
		}
	}
}

// TestDirectivesListLeavesOutTheTemplateOfARowWithNoLink checks that a row whose code is not of the
// form D-0001, so has no Href, is a plain row: no link, no template, no dialog target.
func TestDirectivesListLeavesOutTheTemplateOfARowWithNoLink(t *testing.T) {
	rows := []directiveRow{{Code: `x"><b>`, Scope: "global", State: "active", Title: "Odd", Rule: "Never shown."}}
	body := renderDirectivesPage(t, true, directivesPage{Operator: true, Directives: rows})
	if strings.Contains(body, "<template") || strings.Contains(body, "dir-link") || strings.Contains(body, "Never shown.") {
		t.Error("a row with no valid code has a link or a template")
	}
	if strings.Contains(body, `<b>`) {
		t.Error("the odd code reached the page unescaped")
	}
}

// TestDirectivesListEscapesWhatIsStored checks that a title, a rule and a rationale with markup are
// text on the list, in the row and in the template alike, and that the template is drawn once a row.
func TestDirectivesListEscapesWhatIsStored(t *testing.T) {
	rows := directiveFixtureRows()
	rows[0].Title = `<script>alert(1)</script> "t"`
	rows[0].Rule = `"><img src=x onerror=alert(1)>`
	rows[0].Rationale = `<b>why</b>`
	body := renderDirectivesPage(t, true, directivesPage{Operator: true, Directives: rows})
	if strings.Contains(strings.ReplaceAll(body, appScriptTag, ""), "<script") || strings.Contains(body, "<img src=x") || strings.Contains(body, "<b>why") {
		t.Error("stored markup reached the list unescaped")
	}
	for _, want := range []string{
		`&lt;script&gt;alert(1)&lt;/script&gt; &#34;t&#34;`, `&#34;&gt;&lt;img src=x onerror=alert(1)&gt;`, `&lt;b&gt;why&lt;/b&gt;`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("the list lacks the escaped text %q", want)
		}
	}
	if got := strings.Count(body, `<template data-directive="D-0001">`); got != 1 {
		t.Errorf("D-0001 has %d templates, want 1", got)
	}
}

// TestDirectivesListFiltersAndPager checks the list's filter row and paging (#322): the Clear link
// shows only when a filter is set, the pager keeps the state in its links and draws its numbers, a
// page past the end links back to page 1, and an empty list says so.
func TestDirectivesListFiltersAndPager(t *testing.T) {
	links := pageHrefFunc(pathDirectives, url.Values{"state": {"retired"}})
	base := directivesPage{
		State: "retired", StateOptions: optionsOf("retired", "", "active", "retired"),
		Directives: directiveFixtureRows(), Pager: newPager(2, 45, pageSize, "directive", "directives", links), Requested: 2,
	}
	plain := renderDirectivesPage(t, false, base)
	if strings.Contains(plain, "Clear filters") {
		t.Error("an unfiltered list shows the Clear link")
	}
	for _, want := range []string{
		`<option value="retired" selected>retired</option>`, `Page 2 of 3 · 45 directives`,
		`href="/ui/directives?page=3&amp;state=retired" rel="next"`, `href="/ui/directives?state=retired" rel="prev"`,
	} {
		if !strings.Contains(plain, want) {
			t.Errorf("the list lacks %q", want)
		}
	}
	filtered := base
	filtered.Filtered = true
	if body := renderDirectivesPage(t, false, filtered); !strings.Contains(body, `<a class="button quiet" href="/ui/directives">Clear filters</a>`) {
		t.Error("a filtered list has no Clear link")
	}

	past := directivesPage{Requested: 9, PastEnd: true, Pager: newPager(9, 45, pageSize, "directive", "directives", pageHrefFunc(pathDirectives, nil))}
	body := renderDirectivesPage(t, false, past)
	if !strings.Contains(body, `There is no page 9. This list holds 45 directives, on 3 pages.`) ||
		!strings.Contains(body, `<a class="button quiet" href="/ui/directives">Go to page 1</a>`) {
		t.Error("a page past the end has no message or no way back")
	}
	if body := renderDirectivesPage(t, false, directivesPage{}); !strings.Contains(body, "No directive is listed.") {
		t.Error("an empty list does not say so")
	}
}

// endlessDirectives is a core whose directive_browse never runs out: every read returns one
// directive, numbered by the cursor, with a next cursor.
type endlessDirectives struct {
	stubService
	reads int
	// askedCap counts the reads that asked for the cap view (IncludeCap).
	askedCap int
}

// DirectiveBrowse answers one directive, D-0001 for the first read, D-0002 for the second, and so on.
func (e *endlessDirectives) DirectiveBrowse(_ context.Context, req core.DirectiveBrowseRequest) (*core.DirectiveBrowse, error) {
	e.reads++
	if req.IncludeCap {
		e.askedCap++
	}
	n := e.reads
	b := core.BrowsedDirective{}
	b.Code = fmt.Sprintf("D-%04d", n)
	return &core.DirectiveBrowse{Directives: []core.BrowsedDirective{b}, Next: "more"}, nil
}

// TestDirectiveReadSaysWhenItStopsAtItsBound checks the bound of the whole-list read (#322): with a
// low bound, eachDirective reports the truncation, directiveByCode of a code past the bound is an
// error (a 500 through pageError) and not a nil, which would be a false 404, and a code inside the
// bound is still found.
func TestDirectiveReadSaysWhenItStopsAtItsBound(t *testing.T) {
	old := directiveReads
	directiveReads = 3
	t.Cleanup(func() { directiveReads = old })

	svc := &endlessDirectives{}
	u := newUI(Config{Service: svc})
	var seen int
	truncated, err := u.eachDirective(context.Background(), core.DirectiveActive, func(core.BrowsedDirective) bool {
		seen++
		return true
	})
	if err != nil || !truncated || seen != 3 {
		t.Errorf("eachDirective = truncated %v, err %v, saw %d; want true, nil, 3", truncated, err, seen)
	}

	svc.reads = 0
	b, err := u.directiveByCode(context.Background(), "D-0002")
	if err != nil || b == nil || b.Code != "D-0002" {
		t.Errorf("a code inside the bound: %+v, %v", b, err)
	}
	svc.reads = 0
	b, err = u.directiveByCode(context.Background(), "D-0099")
	if b != nil || !errors.Is(err, errDirectivesTruncated) {
		t.Errorf("a code past the bound: %+v, %v; want nil and errDirectivesTruncated", b, err)
	}
	if ce := coreError(err); ce != nil {
		t.Errorf("the truncation is a core error of kind %v, so it would not be a 500", ce.Kind)
	}
}

// TestDirectiveLookupDoesNotAskForTheCapView checks that the walk behind the directive page
// (directiveByCode, eachDirective) never sets IncludeCap, so core skips the cap groups there, and
// that eachDirectiveCap, the list page's walk, sets it on its first read only.
func TestDirectiveLookupDoesNotAskForTheCapView(t *testing.T) {
	old := directiveReads
	directiveReads = 3
	t.Cleanup(func() { directiveReads = old })

	svc := &endlessDirectives{}
	u := newUI(Config{Service: svc})
	if _, err := u.directiveByCode(context.Background(), "D-0099"); !errors.Is(err, errDirectivesTruncated) {
		t.Fatalf("directiveByCode: %v, want errDirectivesTruncated", err)
	}
	if svc.reads == 0 || svc.askedCap != 0 {
		t.Errorf("directiveByCode made %d reads, %d asking for the cap view; want reads and none asking", svc.reads, svc.askedCap)
	}

	svc.reads, svc.askedCap = 0, 0
	var groups []core.DirectiveCapGroup
	if _, err := u.eachDirectiveCap(context.Background(), core.DirectiveActive, &groups, func(core.BrowsedDirective) bool { return true }); err != nil {
		t.Fatal(err)
	}
	if svc.askedCap != 1 || svc.reads < 2 {
		t.Errorf("eachDirectiveCap made %d reads, %d asking for the cap view; want only the first asking", svc.reads, svc.askedCap)
	}
}

// TestDirectivesListNamesATruncatedRead checks the notice a truncated list shows (#322), and that a
// whole list shows none.
func TestDirectivesListNamesATruncatedRead(t *testing.T) {
	body := renderDirectivesPage(t, false, directivesPage{Directives: directiveFixtureRows(), Truncated: 300})
	if !strings.Contains(body, "This list shows only the first 300 directives.") {
		t.Error("a truncated list has no notice")
	}
	if body := renderDirectivesPage(t, false, directivesPage{Directives: directiveFixtureRows()}); strings.Contains(body, "shows only the first") {
		t.Error("a whole list shows the truncation notice")
	}
}

// directivePageFixture is the page of the first fixture row.
func directivePageFixture() directivePage {
	return directivePage{Directive: directiveFixtureRows()[0]}
}

// TestDirectivePageShowsEveryFieldAndTheOperatorsForms checks the directive's own page (#322): the
// code, title, scope, status word, rule, applies-when, rationale, review day, who ratified it and
// when, and the source learning as a link; an operator has the two forms, each posting from=directive
// with the csrf field; a viewer has neither.
func TestDirectivePageShowsEveryFieldAndTheOperatorsForms(t *testing.T) {
	op := renderPage(t, "directive", view{Title: "Directive D-0001", Nav: &navView{CSRF: "tok", Operator: true}, Page: directivePageFixture()})
	checkCounts(t, "operator's page", op, []countCase{
		{`<h1>First rule</h1>`, 1},
		{`<span class="id">D-0001</span><span class="pill pill-active">active</span><span class="pill pill-kind">global</span>`, 1},
		{`<div class="pre rule">Rule one.</div>`, 1},
		{`<dt>Applies when</dt><dd><div class="pre">Always.</div></dd>`, 1},
		{`<dt>Rationale</dt><dd><div class="pre">Because.</div></dd>`, 1},
		{`<dt>Review by</dt><dd class="id"><span class="stamp"><span class="date">2027-03-01</span></span></dd>`, 1},
		{`<span class="id">ops</span> · <span class="id"><span class="stamp"><span class="date">2026-12-01</span> 09:30 UTC</span></span>`, 1},
		{`from learning <a class="id" href="/ui/learnings/7">#7</a>`, 1},
		{`<a href="/ui/directives">Directives</a>`, 1},
		{`action="/ui/directives/D-0001/reaffirm"`, 1},
		{`action="/ui/directives/D-0001/retire"`, 1},
		{`<input type="date" name="review_by" value="2027-03-01" required>`, 1},
		{`<input type="hidden" name="from" value="directive">`, 2},
		{`<input type="hidden" name="csrf" value="tok">`, 2},
		{`<template`, 0},
		{`<dialog`, 0},
	})

	viewerRow := directivePageFixture()
	viewerRow.Directive.Actions, viewerRow.Directive.CSRF = false, ""
	viewer := renderPage(t, "directive", view{Title: "Directive D-0001", Nav: &navView{}, Page: viewerRow})
	for _, bad := range []string{"<form", `name="csrf"`, ">Reaffirm<", ">Retire<"} {
		if strings.Contains(viewer, bad) {
			t.Errorf("a viewer's directive page carries %q", bad)
		}
	}
	if !strings.Contains(viewer, `<div class="pre rule">Rule one.</div>`) {
		t.Error("a viewer's directive page has no rule")
	}
}

// TestDirectivePageSourcesAndRetiredState checks the two sources, a proposal's with no link, and a
// retired directive's page: its retired day, no form, and the crumb back to the retired list.
func TestDirectivePageSourcesAndRetiredState(t *testing.T) {
	prop := directiveFixtureRows()[1]
	body := renderPage(t, "directive", view{Title: "Directive D-0002", Nav: &navView{}, Page: directivePage{Directive: prop}})
	if !strings.Contains(body, `<dt>Source</dt><dd>from proposal 5</dd>`) || strings.Contains(body, "from learning") {
		t.Error("a directive from a proposal does not say so, or says it is from a learning")
	}

	gone := directiveFixtureRows()[0]
	gone.State, gone.RetiredAt, gone.Actions, gone.CSRF = "retired", "2026-12-09 10:00 UTC", false, ""
	body = renderPage(t, "directive", view{Title: "Directive D-0001", Nav: &navView{CSRF: "tok", Operator: true},
		Page: directivePage{Directive: gone, ListHref: "/ui/directives?state=retired"}})
	for _, want := range []string{
		`<span class="pill pill-retired">retired</span>`, `<dt>Retired</dt><dd class="id"><span class="stamp"><span class="date">2026-12-09</span> 10:00 UTC</span></dd>`,
		`<a href="/ui/directives?state=retired">retired</a>`, `class="card dir dir-retired"`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("a retired directive's page lacks %q", want)
		}
	}
	if strings.Contains(body, "<form") {
		t.Error("a retired directive's page has a form")
	}
}

// TestDirectiveRowOfLinksAndStates checks the conversion of a browsed directive (#322): its own
// page and its source learning's page are linked, the expired flag makes the state expired, a
// retired directive is retired whatever its flag, and a code that is not valid gets no link.
func TestDirectiveRowOfLinksAndStates(t *testing.T) {
	src := int64(7)
	review := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	row := directiveRowOf(core.BrowsedDirective{
		Directive: core.Directive{
			Code: "D-0004", Scope: core.ScopeProject, Project: "acme-api", Title: "T", Rule: "R",
			Status: core.DirectiveActive, SourceLearning: &src, ReviewBy: &review,
			RatifiedAt: review, RatifiedBy: "ops",
		},
		Expired: true,
	})
	if row.Href != "/ui/directives/D-0004" || row.SourceLearningHref != "/ui/learnings/7" || row.SourceLearning != "7" {
		t.Errorf("links = %q, %q, %q", row.Href, row.SourceLearningHref, row.SourceLearning)
	}
	if row.State != "expired" || row.Scope != "project acme-api" || row.ReviewBy != "2026-12-01" {
		t.Errorf("row = state %q, scope %q, review %q", row.State, row.Scope, row.ReviewBy)
	}
	retired := directiveRowOf(core.BrowsedDirective{Directive: core.Directive{Code: "D-0004", Scope: core.ScopeAgent, Agent: "reviewer", Status: core.DirectiveRetired}})
	if retired.State != "retired" || retired.Scope != "agent reviewer" {
		t.Errorf("retired row = state %q, scope %q", retired.State, retired.Scope)
	}
	if odd := directiveRowOf(core.BrowsedDirective{Directive: core.Directive{Code: "d-1"}}); odd.Href != "" {
		t.Errorf("an invalid code has the link %q", odd.Href)
	}
}

// TestArmDirectiveGivesFormsToAnOperatorOnAnOpenDirectiveOnly checks who gets the forms (#322): an
// operator, on a directive that is not retired and has a valid link, with the csrf value and the
// day to offer; a viewer, a retired directive and a row with no link get none. A failed reaffirm
// keeps the typed day in that directive's form only.
func TestArmDirectiveGivesFormsToAnOperatorOnAnOpenDirectiveOnly(t *testing.T) {
	op := &navView{Operator: true, CSRF: "tok"}
	row := directiveRow{Code: "D-0001", Href: "/ui/directives/D-0001", State: "active"}
	armDirective(&row, op, failed{})
	if !row.Actions || row.CSRF != "tok" || row.ReaffirmBy != defaultReviewBy() {
		t.Errorf("operator's row = %+v", row)
	}

	typed := failed{Status: http.StatusBadRequest, Target: "D-0001", Draft: map[string]string{"review_by": "2000-01-01"}}
	row = directiveRow{Code: "D-0001", Href: "/ui/directives/D-0001", State: "expired"}
	armDirective(&row, op, typed)
	if row.ReaffirmBy != "2000-01-01" {
		t.Errorf("the failed day = %q, want the typed 2000-01-01", row.ReaffirmBy)
	}
	other := directiveRow{Code: "D-0002", Href: "/ui/directives/D-0002", State: "active"}
	armDirective(&other, op, typed)
	if other.ReaffirmBy != defaultReviewBy() {
		t.Errorf("another directive's form took the typed day: %q", other.ReaffirmBy)
	}

	for _, c := range []struct {
		name string
		nav  *navView
		row  directiveRow
	}{
		{"viewer", &navView{CSRF: "tok"}, directiveRow{Code: "D-0001", Href: "/ui/directives/D-0001", State: "active"}},
		{"retired", op, directiveRow{Code: "D-0001", Href: "/ui/directives/D-0001", State: "retired"}},
		{"no link", op, directiveRow{Code: "bad", State: "active"}},
	} {
		r := c.row
		armDirective(&r, c.nav, failed{})
		if r.Actions || r.CSRF != "" || r.ReaffirmBy != "" {
			t.Errorf("%s: row got forms: %+v", c.name, r)
		}
	}
}

// TestDirectiveRouteIsGetOnlyAndNewStillWins checks the route table (#322): /ui/directives/{code}
// is a GET, and /ui/directives/new, a more specific literal, is still the ratify form.
func TestDirectiveRouteIsGetOnlyAndNewStillWins(t *testing.T) {
	var got []string
	for _, r := range newUI(Config{Service: stubService{}}).routes() {
		if r.pattern == pathDirective {
			got = append(got, r.method)
		}
	}
	if len(got) != 1 || got[0] != http.MethodGet {
		t.Errorf("methods on %s = %v, want GET only", pathDirective, got)
	}
	hr := newHarness(t, false, false)
	cookie := hr.signIn(hr.opKey, nil)
	if rec := hr.do(http.MethodGet, "/ui/directives/new", "", cookie, nil); rec.status() != http.StatusOK ||
		!strings.Contains(rec.body.String(), `action="/ui/directives" class="card ratify"`) {
		t.Errorf("/ui/directives/new: status %d, want the ratify form", rec.status())
	}
}

// TestAppScriptHasTheDirectiveDialogAndNoBackdropClose checks app.js for the parts #322 asks for,
// as the other script tests do, since the repository has no JavaScript runner (D40): the template
// is copied in with cloneNode, the dialog is opened with showModal, focus returns to the link, the
// link is left alone with no HTMLDialogElement, and neither dialog of the page closes on a click on
// its backdrop (review finding W1 of #321: a selection that ends over the backdrop would lose the note).
func TestAppScriptHasTheDirectiveDialogAndNoBackdropClose(t *testing.T) {
	b, err := fs.ReadFile(staticFiles, "static/app.js")
	if err != nil {
		t.Fatal(err)
	}
	src := string(b)
	for _, want := range []string{
		`getElementById("directive-dialog")`, `template[data-directive]`, `"data-directive"`, `a.dir-link`, `"data-code"`,
		`.cloneNode(true)`, `directive.showModal()`, `directiveOpener.focus()`, `typeof HTMLDialogElement`,
		`[data-close]`, `"close"`, `directive-dialog-title`,
	} {
		if !strings.Contains(src, want) {
			t.Errorf("app.js lacks %q", want)
		}
	}
	for _, bad := range []string{`e.target === decision`, `e.target === directive`, `target === decision`, `target === directive`} {
		if strings.Contains(src, bad) {
			t.Errorf("app.js closes a dialog on a backdrop click: it carries %q", bad)
		}
	}
	// The one other dialog, the palette, holds only a search box; it alone may close on its backdrop.
	if got := strings.Count(src, "e.target === "); got != 1 {
		t.Errorf("app.js has %d backdrop checks, want only the palette's", got)
	}
}

// TestDirectivesPageCapSection checks the cap section of the directives page (M6.8 item 8) over
// a view with no core: a card for each project and role, its left-out directives in the order given,
// each linked to its page, a role named or "no role", and the empty sentence when the cap leaves
// nothing out. A viewer's page holds the same section, and it has no form, so it needs no script.
func TestDirectivesPageCapSection(t *testing.T) {
	groups := capGroupViewsOf([]core.DirectiveCapGroup{
		{Project: "acme-api", Omitted: []core.DirectiveRef{
			{Code: "D-0003", Title: "Third", Scope: core.ScopeGlobal},
			{Code: "D-0002", Title: "Second", Scope: core.ScopeProject, Project: "acme-api"},
		}},
		{Project: "acme-api", Agent: "reviewer", Omitted: []core.DirectiveRef{
			{Code: "D-0001", Title: "<b>First</b>", Scope: core.ScopeAgent, Agent: "reviewer"},
		}},
		{Project: "acme-api", AllRoles: true, Omitted: []core.DirectiveRef{
			{Code: "D-0004", Title: "Fourth", Scope: core.ScopeGlobal},
		}},
	})
	for _, operator := range []bool{true, false} {
		body := renderDirectivesPage(t, operator, directivesPage{Operator: operator, ShowCap: true, CapGroups: groups})
		checkCounts(t, fmt.Sprintf("operator=%v", operator), body, []countCase{
			{`<section class="cap-view" aria-labelledby="cap-omitted">`, 1},
			{`<article class="card" aria-labelledby="cap-0">`, 1},
			{`<article class="card" aria-labelledby="cap-1">`, 1},
			{`<span class="name">acme-api</span>, no role</h3>`, 1},
			{`<span class="name">acme-api</span>, role <span class="name">reviewer</span></h3>`, 1},
			{`<span class="name">acme-api</span>, directive_list with no agent</h3>`, 1},
			{`<p class="muted">2 left out, highest ranked first.</p>`, 1},
			{`<li><a href="/ui/directives/D-0003">Third</a> <span class="id">D-0003</span>`, 1},
			{`<li><a href="/ui/directives/D-0001">&lt;b&gt;First&lt;/b&gt;</a>`, 1},
			{`<span class="pill pill-kind">project <span class="name">acme-api</span></span>`, 1},
			{`The cap leaves nothing out`, 0},
		})
		if strings.Index(body, "D-0003") > strings.Index(body, "D-0002") {
			t.Errorf("operator=%v: the left-out directives are not in the order given", operator)
		}
	}
	if body := renderDirectivesPage(t, false, directivesPage{ShowCap: true}); !strings.Contains(body, "The cap leaves nothing out for any project and role.") {
		t.Error("a page whose cap leaves nothing out does not say so")
	}
	if body := renderDirectivesPage(t, false, directivesPage{}); strings.Contains(body, "Left out by the cap") {
		t.Error("a page without ShowCap carries the cap section")
	}
}

// TestCapViewStyleCannotWidenTheCard checks, for the 320 px width, that the cap section's rules set no
// fixed width, no nowrap and no scrolling, and that its markup holds no table or pre-formatted line:
// the card's text wraps (main has overflow-wrap: anywhere) and the list sits inside the card.
func TestCapViewStyleCannotWidenTheCard(t *testing.T) {
	found := 0
	for _, r := range readCSSRules(t) {
		if !strings.Contains(r.selector, "cap-view") && !strings.Contains(r.selector, "cap-list") {
			continue
		}
		found++
		for _, bad := range []string{"width", "nowrap", "overflow", "position"} {
			if strings.Contains(r.body, bad) {
				t.Errorf("%s { %s } sets %s: it could widen a 320 px card", r.selector, strings.TrimSpace(r.body), bad)
			}
		}
	}
	if found < 3 {
		t.Errorf("found %d cap rules in app.css, want the section's rules", found)
	}
	b, err := fs.ReadFile(templateFiles, "templates/directives.html")
	if err != nil {
		t.Fatal(err)
	}
	src := string(b)
	section := src[strings.Index(src, `class="cap-view"`):strings.Index(src, `<form method="get"`)]
	for _, bad := range []string{"<table", "<pre", `class="pre`, "style="} {
		if strings.Contains(section, bad) {
			t.Errorf("the cap section's markup holds %q", bad)
		}
	}
}
