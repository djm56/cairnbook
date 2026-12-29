package server

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/djm56/cairnbook/internal/core"
	"github.com/djm56/cairnbook/internal/store"
)

// The tests of #322: the compact directives list and its paging, the directive's own page, the
// action forms that return to it, and the links into it. They run over a listener with the real
// handler, core and store, as the other page tests do. None needs the script: each row is a link,
// and each form a plain POST.

// textBadDirective is the fixed message of a directive address whose code is not valid.
const textBadDirective = "The directive code is not valid."

// directiveSvc returns core over st and an operator's context, for the directives a test adds.
func directiveSvc(st *store.Store) (core.Service, context.Context) {
	return core.NewLocal(st), core.WithCaller(context.Background(), core.Caller{Agent: "ops", Role: core.RoleOperator})
}

// addDirectives ratifies n more global directives, titled "Rule 1" to "Rule n", all due on
// 2028-02-01, so they list after the fixture's D-0001, which is due on 2028-01-01.
func addDirectives(t *testing.T, st *store.Store, n int) {
	t.Helper()
	svc, op := directiveSvc(st)
	for i := 1; i <= n; i++ {
		if _, err := svc.DirectiveRatify(op, core.DirectiveRatifyRequest{
			Scope: core.ScopeGlobal, Title: fmt.Sprintf("Rule %d", i), Rule: "Keep the rule.", ReviewBy: "2028-02-01",
		}); err != nil {
			t.Fatalf("ratify %d: %v", i, err)
		}
	}
}

// TestDirectivesListIsCompactPagedAndFiltered checks the list over a store (#322): 25 directives are
// 20 rows on page 1 and 5 on page 2, each row has its template, the pager keeps the filter and
// shows a way back past the end, the Clear link shows only for the retired list, and a page number
// that is not a whole number is 400.
func TestDirectivesListIsCompactPagedAndFiltered(t *testing.T) {
	st := openStore(t)
	seedPages(t, st, plainText)
	addDirectives(t, st, 24)
	s := startPages(t, st)
	c := noRedirect()

	for who, cookie := range map[string]*http.Cookie{"operator": s.ops, "viewer": s.viewers} {
		resp, body := readPage(t, c, s.base+"/ui/directives", cookie)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("%s: status %d", who, resp.StatusCode)
		}
		if got := strings.Count(body, `<tr class="dir-row `); got != pageSizeForTests {
			t.Errorf("%s: page 1 has %d rows, want %d", who, got, pageSizeForTests)
		}
		if got := strings.Count(body, `<template data-directive="`); got != pageSizeForTests {
			t.Errorf("%s: page 1 has %d templates, want one for each row", who, got)
		}
		for _, want := range []string{
			"Page 1 of 2 · 25 directives", `rel="next"`, `href="/ui/directives/D-0001" data-code="D-0001">D-0001</a>`,
			`<td class="id when" data-label="Review by"><span class="stamp"><span class="date">2028-01-01</span></span></td>`,
		} {
			if !strings.Contains(body, want) {
				t.Errorf("%s: page 1 lacks %q", who, want)
			}
		}
		if strings.Contains(body, "Clear filters") || strings.Contains(body, `rel="prev"`) {
			t.Errorf("%s: the plain first page has a Clear link or a previous link", who)
		}
		if got := strings.Count(body, "A directive rule"); got != 1 {
			t.Errorf("%s: the rule is in the page %d times, want once, in the row's template", who, got)
		}
		if got := strings.Count(body, "<dialog"); got != 1 {
			t.Errorf("%s: %d dialogs, want 1", who, got)
		}
		checkActionForms(t, "/ui/directives as "+who, who, body)
	}

	_, body := readPage(t, c, s.base+"/ui/directives?page=2", s.ops)
	if got := strings.Count(body, `<tr class="dir-row `); got != 5 {
		t.Errorf("page 2 has %d rows, want the last 5", got)
	}
	if !strings.Contains(body, `rel="prev"`) || strings.Contains(body, `rel="next"`) {
		t.Error("page 2 has no previous link, or has a next one")
	}

	resp, body := readPage(t, c, s.base+"/ui/directives?page=9", s.ops)
	if resp.StatusCode != http.StatusOK || !strings.Contains(body, "There is no page 9.") || !strings.Contains(body, `>Go to page 1</a>`) {
		t.Errorf("a page past the end: status %d, or no message or way back", resp.StatusCode)
	}

	// Retire one: it leaves the active list, and the retired list holds it, with a Clear link.
	svc, op := directiveSvc(st)
	if _, err := svc.DirectiveRetire(op, core.DirectiveRetireRequest{Code: "D-0002"}); err != nil {
		t.Fatalf("retire: %v", err)
	}
	_, body = readPage(t, c, s.base+"/ui/directives?state=retired", s.ops)
	for _, want := range []string{
		`<tr class="dir-row dir-retired" id="d-D-0002">`, "Page 1 of 1 · 1 directive", `<a class="button quiet" href="/ui/directives">Clear filters</a>`,
		`<option value="retired" selected>retired</option>`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("the retired list lacks %q", want)
		}
	}
	if strings.Contains(body, `action="/ui/directives/D-0002/retire"`) {
		t.Error("a retired directive has a retire form")
	}
	_, body = readPage(t, c, s.base+"/ui/directives", s.ops)
	if strings.Contains(body, `id="d-D-0002"`) || !strings.Contains(body, "Page 1 of 2 · 24 directives") {
		t.Error("the retired directive is still on the active list")
	}
	_, body = readPage(t, c, s.base+"/ui/directives?state=active", s.ops)
	if strings.Contains(body, "Clear filters") {
		t.Error("state=active is the default, and shows a Clear link")
	}

	for _, path := range []string{"/ui/directives?page=abc", "/ui/directives?page=0", "/ui/directives?page=-1", "/ui/directives?state=pending"} {
		resp, _ := readPage(t, c, s.base+path, s.ops)
		if resp.StatusCode != http.StatusBadRequest {
			t.Errorf("%s: status %d, want 400", path, resp.StatusCode)
		}
		checkPageHeaders(t, path, resp)
	}
}

// pageSizeForTests is how many rows a list page shows: 20, as DESIGN §5.5 gives.
const pageSizeForTests = 20

// TestDirectivesPageNamesWhatTheCapLeavesOut checks the cap section of the directives page over a
// real core and store (M6.8 item 8). Fifteen active global directives leave the three oldest out for
// every project; an operator and a viewer both read the section, with the left-out ones linked to
// their pages and the kept ones absent from it; the section is plain markup, so it works without the
// script; and a viewer gets 403 on every POST of the page's family.
func TestDirectivesPageNamesWhatTheCapLeavesOut(t *testing.T) {
	st := openStore(t)
	seedPages(t, st, plainText)
	addDirectives(t, st, 14) // with the fixture's D-0001, 15 active directives, all global
	s := startPages(t, st)
	c := noRedirect()

	for who, cookie := range map[string]*http.Cookie{"operator": s.ops, "viewer": s.viewers} {
		resp, body := readPage(t, c, s.base+"/ui/directives", cookie)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("%s: status %d, want 200", who, resp.StatusCode)
		}
		start := strings.Index(body, `id="cap-omitted"`)
		end := strings.Index(body, `<form method="get" action="/ui/directives"`)
		if start < 0 || end < start {
			t.Fatalf("%s: the page has no cap section before the filter form", who)
		}
		section := body[start:end]
		for _, want := range []string{
			"Left out by the cap", "3 left out, highest ranked first.", ", no role</h3>",
			`<li><a href="/ui/directives/D-0003">Rule 2</a>`, `<li><a href="/ui/directives/D-0002">Rule 1</a>`,
		} {
			if !strings.Contains(section, want) {
				t.Errorf("%s: the cap section lacks %q", who, want)
			}
		}
		// D-0001 is the fixture's directive, the oldest, so it is the last left out.
		if !strings.Contains(section, `href="/ui/directives/D-0001"`) {
			t.Errorf("%s: the cap section lacks the oldest directive, D-0001", who)
		}
		if strings.Contains(section, "Rule 14") || strings.Contains(section, "D-0015") {
			t.Errorf("%s: the cap section lists a directive the cap keeps", who)
		}
		if strings.Contains(section, "<script") || strings.Contains(section, "<table") || strings.Contains(section, "<form") {
			t.Errorf("%s: the cap section needs the script, or holds a table or a form", who)
		}
		checkActionForms(t, "/ui/directives as "+who, who, body)
	}

	// The retired list is not about the cap, so it has no section.
	if _, body := readPage(t, c, s.base+"/ui/directives?state=retired", s.ops); strings.Contains(body, "Left out by the cap") {
		t.Error("the retired list carries the cap section")
	}

	// A viewer's POST is refused, and nothing changes. The cap section adds no route that writes.
	before := rowCount(t, st, `SELECT COUNT(*) FROM directives WHERE status = 'active'`)
	for _, path := range []string{
		"/ui/directives", "/ui/directives/D-0001/retire", "/ui/directives/D-0001/reaffirm",
		"/ui/directives/proposals/1/decline",
	} {
		resp, body := formAs(t, s.base, path, s.viewers, url.Values{"csrf": {"x"}})
		if resp.StatusCode != http.StatusForbidden || !strings.Contains(body, textReadOnly) {
			t.Errorf("viewer POST %s: status %d, want 403 read_only", path, resp.StatusCode)
		}
	}
	if after := rowCount(t, st, `SELECT COUNT(*) FROM directives WHERE status = 'active'`); after != before {
		t.Errorf("a viewer's POST changed the active directives: %d before, %d after", before, after)
	}

	// With the cap no longer reached the section says so.
	svc, op := directiveSvc(st)
	for _, code := range []string{"D-0001", "D-0002", "D-0003"} {
		if _, err := svc.DirectiveRetire(op, core.DirectiveRetireRequest{Code: code}); err != nil {
			t.Fatalf("retire %s: %v", code, err)
		}
	}
	_, body := readPage(t, c, s.base+"/ui/directives", s.viewers)
	if !strings.Contains(body, "The cap leaves nothing out for any project and role.") {
		t.Error("with twelve active directives the cap section does not say it leaves nothing out")
	}
}

// TestDirectivePageShowsTheDirectiveToEveryRole checks /ui/directives/{code} (#322): every field, the
// two forms for an operator and none for a viewer, a retired directive on the same address, 404 for
// a code with no directive, and 400 with a fixed message for a code that is not valid.
func TestDirectivePageShowsTheDirectiveToEveryRole(t *testing.T) {
	st := openStore(t)
	seedPages(t, st, plainText)
	s := startPages(t, st)
	c := noRedirect()

	for who, cookie := range map[string]*http.Cookie{"operator": s.ops, "viewer": s.viewers} {
		resp, body := readPage(t, c, s.base+"/ui/directives/D-0001", cookie)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("%s: status %d, want 200", who, resp.StatusCode)
		}
		for _, want := range []string{
			`<h1>Ship the reads</h1>`, `<span class="id">D-0001</span>`, `<span class="pill pill-active">active</span>`,
			`<span class="pill pill-kind">global</span>`, `<div class="pre rule">A directive rule</div>`,
			`<dt>Rationale</dt><dd><div class="pre">the why</div></dd>`, `<dt>Review by</dt><dd class="id"><span class="stamp"><span class="date">2028-01-01</span></span></dd>`,
			`<span class="id">ops</span> · <span class="id">`, `<a href="/ui/directives">Directives</a>`,
		} {
			if !strings.Contains(body, want) {
				t.Errorf("%s: the directive's page lacks %q", who, want)
			}
		}
		if strings.Contains(body, "<template") || strings.Contains(body, "<dialog") {
			t.Errorf("%s: the directive's own page carries a template or a dialog", who)
		}
		checkPageHeaders(t, "/ui/directives/D-0001 as "+who, resp)
		checkActionForms(t, "/ui/directives/D-0001 as "+who, who, body)
		forms := strings.Count(body, `action="/ui/directives/D-0001/reaffirm"`) + strings.Count(body, `action="/ui/directives/D-0001/retire"`)
		if (who == "operator") != (forms == 2) || (who == "viewer" && forms != 0) {
			t.Errorf("%s: %d directive forms, want 2 for an operator and none for a viewer", who, forms)
		}
	}

	for _, code := range []string{"D-9999", "D-0042"} {
		for who, cookie := range map[string]*http.Cookie{"operator": s.ops, "viewer": s.viewers} {
			resp, body := readPage(t, c, s.base+"/ui/directives/"+code, cookie)
			if resp.StatusCode != http.StatusNotFound || !strings.Contains(body, textNotFound) {
				t.Errorf("%s %s: status %d, want 404 with the fixed message", code, who, resp.StatusCode)
			}
			checkPageHeaders(t, code, resp)
		}
	}
	for _, code := range []string{"D-1", "d-0001", "D-0001x", "x", "D-", "%3Cscript%3Ealert(1)", "D-0001%22"} {
		resp, body := readPage(t, c, s.base+"/ui/directives/"+code, s.ops)
		if resp.StatusCode != http.StatusBadRequest || !strings.Contains(body, textBadDirective) {
			t.Errorf("%q: status %d, want 400 with the fixed message", code, resp.StatusCode)
		}
		if strings.Contains(strings.ReplaceAll(body, appScript, ""), "<script") || strings.Contains(body, "alert(1)") {
			t.Errorf("%q: the code was repeated on the error page", code)
		}
	}
	// The ratify form is still the literal route, and a viewer still gets 403 on it.
	if resp, _ := readPage(t, c, s.base+"/ui/directives/new", s.viewers); resp.StatusCode != http.StatusForbidden {
		t.Errorf("viewer GET /ui/directives/new: status %d, want 403", resp.StatusCode)
	}

	// A retired directive is read at the same address, with no form for anyone.
	svc, op := directiveSvc(st)
	if _, err := svc.DirectiveRetire(op, core.DirectiveRetireRequest{Code: "D-0001"}); err != nil {
		t.Fatalf("retire: %v", err)
	}
	for who, cookie := range map[string]*http.Cookie{"operator": s.ops, "viewer": s.viewers} {
		resp, body := readPage(t, c, s.base+"/ui/directives/D-0001", cookie)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("%s: a retired directive: status %d, want 200", who, resp.StatusCode)
		}
		for _, want := range []string{`<span class="pill pill-retired">retired</span>`, `<dt>Retired</dt>`, `<a href="/ui/directives?state=retired">retired</a>`} {
			if !strings.Contains(body, want) {
				t.Errorf("%s: a retired directive's page lacks %q", who, want)
			}
		}
		if strings.Contains(body, "<form") {
			t.Errorf("%s: a retired directive's page has a form", who)
		}
	}
}

// TestDirectiveLinksResolveFromTheLearningPage checks the links into a directive (#322): a learning that
// is a source of a directive links to /ui/directives/{code}, the directive's page shows the source
// learning linked back, and the link still resolves once the directive is retired, which the old
// #d-CODE anchor on the active list could not do.
func TestDirectiveLinksResolveFromTheLearningPage(t *testing.T) {
	s, svc, agent, id, _ := reviewFixture(t)
	op := core.WithCaller(agent, core.Caller{Agent: "ops", Role: core.RoleOperator})
	if _, err := svc.LearningDecide(op, core.LearningDecideRequest{ID: id, Status: core.LearningAccepted}); err != nil {
		t.Fatalf("accept: %v", err)
	}
	d, err := svc.DirectiveRatify(op, core.DirectiveRatifyRequest{
		FromLearning: &id, Scope: core.ScopeGlobal, Title: "From the learning", Rule: "Keep the rule.",
	})
	if err != nil {
		t.Fatalf("ratify: %v", err)
	}
	c := noRedirect()
	link := `href="/ui/directives/` + d.Code + `"`
	back := `from learning <a class="id" href="/ui/learnings/` + idText(id) + `">#` + idText(id) + `</a>`

	check := func(stage string) {
		for who, cookie := range map[string]*http.Cookie{"operator": s.ops, "viewer": s.viewers} {
			_, body := readPage(t, c, s.base+"/ui/learnings/"+idText(id), cookie)
			if !strings.Contains(body, link) || strings.Contains(body, "/ui/directives#d-") {
				t.Errorf("%s, %s: the learning's page does not link to the directive's own page", stage, who)
			}
			resp, page := readPage(t, c, s.base+"/ui/directives/"+d.Code, cookie)
			if resp.StatusCode != http.StatusOK || !strings.Contains(page, back) {
				t.Errorf("%s, %s: the directive's page: status %d, or no link back to its source learning", stage, who, resp.StatusCode)
			}
		}
	}
	check("active")
	if _, err := svc.DirectiveRetire(op, core.DirectiveRetireRequest{Code: d.Code}); err != nil {
		t.Fatalf("retire: %v", err)
	}
	check("retired")
}

// TestDirectiveActionsReturnToThePageTheyCameFrom checks from=directive (#322): a reaffirm or a
// retire posted from the directive's page or dialog redirects back to that page, and a failure shows
// that page again at the status of the failure, with the message and the day typed; a from that is
// anything else is ignored and the action goes where it always went, the list.
func TestDirectiveActionsReturnToThePageTheyCameFrom(t *testing.T) {
	st := openStore(t)
	seedPages(t, st, plainText)
	s := startPages(t, st)
	page := "/ui/directives/D-0001"
	csrf := pageCSRF(t, s.base, page, s.ops)
	reaffirm, retire := page+"/reaffirm", page+"/retire"
	from := func(form url.Values) url.Values {
		form.Set("csrf", csrf)
		form.Set("from", "directive")
		return form
	}

	// A refused reaffirm shows the directive's page, keeps the typed day, and writes nothing.
	resp, body := formAs(t, s.base, reaffirm, s.ops, from(url.Values{"review_by": {"2000-01-01"}}))
	if resp.StatusCode != http.StatusBadRequest || !strings.Contains(body, `<h1>Ship the reads</h1>`) ||
		!strings.Contains(body, `<input type="date" name="review_by" value="2000-01-01" required>`) ||
		!strings.Contains(body, `role="alert"`) {
		t.Errorf("a refused reaffirm: status %d; want 400 on the directive's page with the typed day and a message", resp.StatusCode)
	}
	if n := rowCount(t, st, `SELECT COUNT(*) FROM directive_reaffirmations`); n != 0 {
		t.Errorf("a refused reaffirm wrote %d history rows", n)
	}

	resp, _ = formAs(t, s.base, reaffirm, s.ops, from(url.Values{"review_by": {"2100-06-30"}}))
	if resp.StatusCode != http.StatusSeeOther || resp.Header.Get("Location") != page {
		t.Fatalf("reaffirm: status %d, Location %q; want 303 back to %s", resp.StatusCode, resp.Header.Get("Location"), page)
	}
	if got := rowText(t, st, `SELECT review_by FROM directives WHERE code = 'D-0001'`); !strings.HasPrefix(got, "2100-06-30") {
		t.Errorf("review_by after the reaffirm = %s, want 2100-06-30", got)
	}
	_, body = readPage(t, noRedirect(), s.base+page, s.ops)
	if !strings.Contains(body, `<dt>Review by</dt><dd class="id"><span class="stamp"><span class="date">2100-06-30</span></span></dd>`) {
		t.Error("the directive's page does not show the new review day")
	}

	// A retire with no confirm box shows the page again, 400, and retires nothing.
	resp, body = formAs(t, s.base, retire, s.ops, from(url.Values{}))
	if resp.StatusCode != http.StatusBadRequest || !strings.Contains(body, textConfirm) || !strings.Contains(body, `<h1>Ship the reads</h1>`) {
		t.Errorf("a retire without confirm: status %d; want 400 on the directive's page with the message", resp.StatusCode)
	}
	if got := rowText(t, st, `SELECT status FROM directives WHERE code = 'D-0001'`); got != "active" {
		t.Fatalf("D-0001 is %s after an unconfirmed retire, want active", got)
	}

	// A from that is not "directive" is ignored: the action returns to the list, as it always did.
	for _, foreign := range []string{"https://evil.example/", "learning", "/ui/learnings", "//evil.example", "Directive", ""} {
		form := url.Values{"csrf": {csrf}, "from": {foreign}, "review_by": {"2100-07-01"}}
		resp, _ = formAs(t, s.base, reaffirm, s.ops, form)
		if loc := resp.Header.Get("Location"); resp.StatusCode != http.StatusSeeOther || loc != "/ui/directives" {
			t.Errorf("from %q: status %d, Location %q; want 303 to /ui/directives", foreign, resp.StatusCode, loc)
		}
	}

	resp, _ = formAs(t, s.base, retire, s.ops, from(url.Values{"confirm": {"yes"}}))
	if resp.StatusCode != http.StatusSeeOther || resp.Header.Get("Location") != page {
		t.Fatalf("retire: status %d, Location %q; want 303 back to %s", resp.StatusCode, resp.Header.Get("Location"), page)
	}
	if got := rowText(t, st, `SELECT status FROM directives WHERE code = 'D-0001'`); got != "retired" {
		t.Errorf("D-0001 is %s after the confirmed retire, want retired", got)
	}
	// Both refusals of a retired directive show its page: a second retire and a reaffirm are 409.
	for _, p := range []struct {
		path string
		form url.Values
	}{
		{retire, from(url.Values{"confirm": {"yes"}})},
		{reaffirm, from(url.Values{"review_by": {"2100-08-01"}})},
	} {
		resp, body = formAs(t, s.base, p.path, s.ops, p.form)
		if resp.StatusCode != http.StatusConflict || !strings.Contains(body, `<h1>Ship the reads</h1>`) || !strings.Contains(body, "retired") {
			t.Errorf("POST %s on a retired directive: status %d; want 409 on the directive's page", p.path, resp.StatusCode)
		}
	}

	// An action on a code that is not valid, or has no directive, is 404, from the page or not.
	for _, path := range []string{"/ui/directives/D-1/retire", "/ui/directives/D-9999/retire", "/ui/directives/D-9999/reaffirm"} {
		resp, _ = formAs(t, s.base, path, s.ops, from(url.Values{"confirm": {"yes"}, "review_by": {"2100-01-01"}}))
		if resp.StatusCode != http.StatusNotFound {
			t.Errorf("POST %s: status %d, want 404", path, resp.StatusCode)
		}
	}
}

// TestDirectiveListTemplatesAreOnePerRowAndEscaped checks the list over stored markup (#322): each
// row has one template, the title, rule and rationale in the row, the template and the page are
// text, and no raw script, handler or javascript: link reaches the page.
func TestDirectiveListTemplatesAreOnePerRowAndEscaped(t *testing.T) {
	st := openStore(t)
	seedPages(t, st, markupText)
	s := startPages(t, st)
	const escaped = "&lt;script&gt;alert(1)&lt;/script&gt; &#34;quoted&#34; javascript:alert(1)"
	for who, cookie := range map[string]*http.Cookie{"operator": s.ops, "viewer": s.viewers} {
		for _, path := range []string{"/ui/directives", "/ui/directives/D-0001"} {
			_, body := readPage(t, noRedirect(), s.base+path, cookie)
			if strings.Contains(strings.ReplaceAll(body, appScript, ""), "<script") || strings.Contains(body, `href="javascript:`) {
				t.Errorf("%s %s: raw markup or a javascript: link reached the page", path, who)
			}
			// The title and the rule are the same stored text here: the list has it in the row, the
			// template's heading and its rule; the page has it in its heading and its rule.
			want := map[string]int{"/ui/directives": 3, "/ui/directives/D-0001": 2}[path]
			if got := strings.Count(body, escaped); got != want {
				t.Errorf("%s %s: the escaped text is in the page %d times, want %d", path, who, got, want)
			}
		}
		_, body := readPage(t, noRedirect(), s.base+"/ui/directives", cookie)
		if got := strings.Count(body, `<template data-directive="`); got != 1 {
			t.Errorf("%s: %d templates for 1 directive", who, got)
		}
	}
}
