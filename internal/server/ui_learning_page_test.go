package server

import (
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"

	"github.com/djm56/cairnbook/internal/core"
)

// The tests of #320: the learnings list with its filters and numbered pager, the learning's own
// page with its decision history and its warning, and the decisions made from that page. They run
// over a listener with the real handler, core and store, as the other page tests do.

// decideFromPage posts the decision form of the learning's own page, as a browser does: the
// csrf value of the page, and the hidden from field.
func decideFromPage(t *testing.T, s pageSessions, id int64, status, note string, extra url.Values) (*http.Response, string) {
	t.Helper()
	path := "/ui/learnings/" + idText(id)
	form := url.Values{
		"csrf": {pageCSRF(t, s.base, path, s.ops)}, "from": {"learning"}, "project": {""},
		"status": {status}, "note": {note}, "superseded_by": {""}, "until": {""},
	}
	for k, v := range extra {
		form[k] = v
	}
	return formAs(t, s.base, path+"/decide", s.ops, form)
}

// TestLearningPageShowsTheRecordAndItsHistory checks the page of one learning: the record, then
// every decision oldest first with who, when, status, note and the superseded_by link, and a
// deferral's day. A viewer sees all of it and no form.
func TestLearningPageShowsTheRecordAndItsHistory(t *testing.T) {
	s, svc, agent, id, closedID := reviewFixture(t)
	later, err := svc.LearningAdd(agent, core.LearningAddRequest{Kind: core.LearningPattern, Title: "Replacement", Body: "Newer words."})
	if err != nil {
		t.Fatalf("learning_add: %v", err)
	}
	path := "/ui/learnings/" + idText(id)

	resp, body := decideFromPage(t, s, id, "accepted", "First view.", nil)
	if resp.StatusCode != http.StatusSeeOther || resp.Header.Get("Location") != path {
		t.Fatalf("first decision: status %d, location %q; want 303 back to %s", resp.StatusCode, resp.Header.Get("Location"), path)
	}
	resp, body = decideFromPage(t, s, id, "superseded", "Replaced by the newer one.", url.Values{"superseded_by": {idText(later.ID)}})
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("second decision: status %d: %s", resp.StatusCode, body)
	}

	for who, cookie := range map[string]*http.Cookie{"operator": s.ops, "viewer": s.viewers} {
		resp, body = readPage(t, noRedirect(), s.base+path, cookie)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("%s: status %d", who, resp.StatusCode)
		}
		checkPageHeaders(t, who, resp)
		for _, want := range []string{
			`<h1>` + plainText.title + `</h1>`,
			`<span class="pill pill-superseded">superseded</span>`,
			plainText.body,
			`<a href="/ui/p/acme-api/tasks/` + closedID + `#learning-` + idText(id) + `">` + closedID + `</a>`,
			`<a class="id" href="/ui/learnings/` + idText(later.ID) + `">#` + idText(later.ID) + `</a>`,
			`<div class="pre">First view.</div>`,
			`<div class="pre">Replaced by the newer one.</div>`,
			`<span class="id">ops</span>`,
		} {
			if !strings.Contains(body, want) {
				t.Errorf("%s: the page lacks %q", who, want)
			}
		}
		first, second := strings.Index(body, "First view."), strings.Index(body, "Replaced by the newer one.")
		if first < 0 || second < 0 || first > second {
			t.Errorf("%s: the history is not oldest first (first at %d, second at %d)", who, first, second)
		}
		if got := strings.Count(body, `<li>
<p class="journal-head">`); got != 2 {
			t.Errorf("%s: %d history entries, want 2", who, got)
		}
		checkActionForms(t, "learning page as "+who, who, body)
	}
	_, body = readPage(t, noRedirect(), s.base+path, s.viewers)
	if strings.Contains(body, `class="decide"`) || strings.Contains(body, "Record decision") {
		t.Error("the viewer's learning page carries the decision form")
	}
}

// TestLearningPageDeferralEntry checks a deferral's entry, with its day, and that a decision made
// through the page is not marked as recorded before history was kept. The marked row itself is
// checked on the template in internal/ui, since only a migration writes one.
func TestLearningPageDeferralEntry(t *testing.T) {
	s, _, _, id, _ := reviewFixture(t)
	path := "/ui/learnings/" + idText(id)
	resp, body := decideFromPage(t, s, id, "deferred", "Wait for the release.", url.Values{"until": {"2099-01-02"}})
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("defer: status %d: %s", resp.StatusCode, body)
	}
	_, body = readPage(t, noRedirect(), s.base+path, s.viewers)
	for _, want := range []string{`<span class="pill pill-deferred">deferred</span>`, `until <span class="id"><span class="stamp"><span class="date">2099-01-02</span></span></span>`, "Wait for the release."} {
		if !strings.Contains(body, want) {
			t.Errorf("the deferral's entry lacks %q", want)
		}
	}
	if strings.Contains(body, `<span class="muted">recorded before history was kept</span>`) {
		t.Error("a decision made through the page is marked as recorded before history was kept")
	}
}

// TestLearningPageStatusCodes checks the path: a number that is not a whole number from 1 is 400, a
// learning that does not exist is 404, for an operator and a viewer, and each carries the headers.
func TestLearningPageStatusCodes(t *testing.T) {
	s, _, _, id, _ := reviewFixture(t)
	for _, tc := range []struct {
		path string
		want int
	}{
		{"/ui/learnings/" + idText(id), http.StatusOK},
		{"/ui/learnings/999999", http.StatusNotFound},
		{"/ui/learnings/abc", http.StatusBadRequest},
		{"/ui/learnings/0", http.StatusBadRequest},
		{"/ui/learnings/-4", http.StatusBadRequest},
		{"/ui/learnings/99999999999999999999", http.StatusBadRequest},
	} {
		for who, cookie := range map[string]*http.Cookie{"operator": s.ops, "viewer": s.viewers} {
			resp, body := readPage(t, noRedirect(), s.base+tc.path, cookie)
			if resp.StatusCode != tc.want {
				t.Errorf("%s as %s: status %d, want %d", tc.path, who, resp.StatusCode, tc.want)
			}
			checkPageHeaders(t, tc.path+" as "+who, resp)
			if tc.want == http.StatusBadRequest && !strings.Contains(body, "The learning number is not valid.") {
				t.Errorf("%s as %s: the 400 page lacks its fixed message", tc.path, who)
			}
		}
	}
}

// TestLearningPageDecisionFormRules checks the form of the learning's own page: a proposed learning
// offers Defer and its day, a decided one does not and says why the note is needed, a blank note
// re-renders this page with the typed values at 400, and core's re-decision rule is met by the note.
func TestLearningPageDecisionFormRules(t *testing.T) {
	s, _, _, id, _ := reviewFixture(t)
	path := "/ui/learnings/" + idText(id)
	_, body := readPage(t, noRedirect(), s.base+path, s.ops)
	for _, want := range []string{
		`<form method="post" action="/ui/learnings/` + idText(id) + `/decide" class="decide">`,
		`<input type="hidden" name="from" value="learning">`,
		`<option value="deferred">deferred</option>`, `name="until"`,
		`<textarea name="note" rows="2" required>`, "Your decision",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("a proposed learning's form lacks %q", want)
		}
	}

	// A blank note: the page is shown again at 400 with the typed status kept.
	resp, body := decideFromPage(t, s, id, "rejected", "   ", nil)
	if resp.StatusCode != http.StatusBadRequest || !strings.Contains(body, textNoteNeeded) {
		t.Fatalf("a blank note: status %d, want 400 with the note message", resp.StatusCode)
	}
	if !strings.Contains(body, `<option value="rejected" selected>rejected</option>`) || !strings.Contains(body, `<h1>`+plainText.title+`</h1>`) {
		t.Error("the failed decision does not show the learning page with the typed status")
	}

	if resp, body := decideFromPage(t, s, id, "accepted", "Looks right.", nil); resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("accept: status %d: %s", resp.StatusCode, body)
	}
	_, body = readPage(t, noRedirect(), s.base+path, s.ops)
	for _, want := range []string{"Decide again", "say why you are changing the decision", `<textarea name="note" rows="2" required>`} {
		if !strings.Contains(body, want) {
			t.Errorf("a decided learning's form lacks %q", want)
		}
	}
	// The page's own form is what comes before the decision dialog (#321). The dialog holds every
	// choice, and app.js takes Defer out of it for a learning that is not proposed.
	pageForm := body
	if i := strings.Index(body, "<dialog"); i >= 0 {
		pageForm = body[:i]
	}
	if strings.Contains(pageForm, `<option value="deferred"`) || strings.Contains(pageForm, `name="until"`) {
		t.Error("a decided learning's form offers Defer")
	}
	if strings.Contains(body, `data-decide="deferred"`) {
		t.Error("a decided learning has a Defer button")
	}
	// A decided learning is decided again with a note, and the history keeps both.
	if resp, body := decideFromPage(t, s, id, "rejected", "Checked again.", nil); resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("re-decision: status %d: %s", resp.StatusCode, body)
	}
	_, body = readPage(t, noRedirect(), s.base+path, s.viewers)
	if !strings.Contains(body, "Looks right.") || !strings.Contains(body, "Checked again.") {
		t.Error("the history after a re-decision does not hold both notes")
	}
}

// TestLearningPageEscapesANoteAndTheRecord checks that markup typed as a decision note, and the markup
// stored in the learning, come back as text on the learning page, for both roles.
func TestLearningPageEscapesANoteAndTheRecord(t *testing.T) {
	st := openStore(t)
	seedPages(t, st, markupText)
	s := startPages(t, st)
	id := int64(rowCount(t, st, `SELECT id FROM learnings ORDER BY id LIMIT 1`))
	note := `<img src=x onerror=alert(1)> "quoted" javascript:alert(1)`
	if resp, body := decideFromPage(t, s, id, "accepted", note, nil); resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("decide: status %d: %s", resp.StatusCode, body)
	}
	for who, cookie := range map[string]*http.Cookie{"operator": s.ops, "viewer": s.viewers} {
		_, body := readPage(t, noRedirect(), s.base+"/ui/learnings/"+idText(id), cookie)
		if strings.Contains(strings.ReplaceAll(body, appScript, ""), "<script") || strings.Contains(body, "<img src=x") {
			t.Errorf("%s: raw markup reached the learning page", who)
		}
		if !strings.Contains(body, "&lt;script&gt;alert(1)&lt;/script&gt;") {
			t.Errorf("%s: the stored markup is not shown escaped", who)
		}
		if !strings.Contains(body, "&lt;img src=x onerror=alert(1)&gt;") || !strings.Contains(body, "&#34;quoted&#34;") {
			t.Errorf("%s: the decision note is not shown escaped", who)
		}
		if strings.Contains(body, `href="javascript:`) {
			t.Errorf("%s: a javascript: URL reached an attribute", who)
		}
	}
}

// TestLearningPageWarnsOfAnySourceDirective checks #320: a learning that is a source of a ratified
// directive says so, plainly, with the directive's code linked, for an operator (in the form) and a
// viewer (on the page), and a decision on it leaves the directive as it was.
func TestLearningPageWarnsOfAnySourceDirective(t *testing.T) {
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
	path := "/ui/learnings/" + idText(id)
	want := `This learning is a source of directive <a class="id" href="/ui/directives/` + d.Code + `">` + d.Code +
		`</a>. Changing its decision does not change the directive.`
	for who, cookie := range map[string]*http.Cookie{"operator": s.ops, "viewer": s.viewers} {
		_, body := readPage(t, noRedirect(), s.base+path, cookie)
		if got := strings.Count(body, want); got != 1 {
			t.Errorf("%s: the warning shows %d times, want once", who, got)
		}
	}
	_, body := readPage(t, noRedirect(), s.base+path, s.ops)
	if form, warn := strings.Index(body, `class="decide"`), strings.Index(body, want); form < 0 || warn < form {
		t.Error("the operator's warning is not inside the decision form")
	}

	if resp, body := decideFromPage(t, s, id, "retired", "The rule moved to the wiki.", nil); resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("re-decision: status %d: %s", resp.StatusCode, body)
	}
	_, body = readPage(t, noRedirect(), s.base+"/ui/directives", s.ops)
	if !strings.Contains(body, "From the learning") {
		t.Error("the directive left the active list after a decision on its source")
	}
	// A learning with no directive carries no warning.
	other, err := svc.LearningAdd(agent, core.LearningAddRequest{Kind: core.LearningFinding, Title: "Alone", Body: "b"})
	if err != nil {
		t.Fatal(err)
	}
	_, body = readPage(t, noRedirect(), s.base+"/ui/learnings/"+idText(other.ID), s.ops)
	if strings.Contains(body, "is a source of directive") {
		t.Error("a learning that is a source of no directive carries the warning")
	}
}

// TestLearningsListFiltersClearAndPager checks the list across projects (#320): filters keep their
// values in the form, the Clear link shows only when a filter is set, a project filter reads that
// project, a project with no row is 404, the pager pages by number 20 to a page and its links keep
// the filters, a page past the last has a way back, and each row links to the learning's page.
func TestLearningsListFiltersClearAndPager(t *testing.T) {
	s, svc, agent, id, _ := reviewFixture(t)
	web := core.WithCaller(agent, core.Caller{Project: "acme-web", Agent: "main", Role: core.RoleAgent})
	for i := 0; i < 24; i++ {
		if _, err := svc.LearningAdd(agent, core.LearningAddRequest{
			Kind: core.LearningFinding, Title: fmt.Sprintf("bulk %02d", i), Body: "b", Category: "ui-tables",
		}); err != nil {
			t.Fatalf("learning_add: %v", err)
		}
	}
	if _, err := svc.LearningAdd(web, core.LearningAddRequest{Kind: core.LearningPattern, Title: "Web one", Body: "b"}); err != nil {
		t.Fatalf("learning_add web: %v", err)
	}
	c := noRedirect()
	rows := func(body string) int { return strings.Count(body, `<article class="card entry"`) }

	// No filter: 26 proposed learnings, 20 on page 1, no Clear link, and rows that link to their pages.
	_, body := readPage(t, c, s.base+"/ui/learnings", s.ops)
	if rows(body) != 20 || strings.Contains(body, "Clear filters") {
		t.Errorf("unfiltered page 1: %d rows, clear link %v; want 20 and none", rows(body), strings.Contains(body, "Clear filters"))
	}
	// The fixture learning is the oldest, so it is on page 2; page 1 holds the bulk learnings.
	if !regexp.MustCompile(`<h2 id="l-\d+"><a href="/ui/learnings/\d+">bulk `).MatchString(body) {
		t.Error("a row's title does not link to the learning's page")
	}
	next := regexp.MustCompile(`<a class="button quiet" href="([^"]+)" rel="next">`).FindStringSubmatch(body)
	if next == nil || next[1] != "/ui/learnings?page=2" {
		t.Fatalf("page 1 next link = %v, want /ui/learnings?page=2", next)
	}
	_, body2 := readPage(t, c, s.base+next[1], s.ops)
	if rows(body2) != 6 || strings.Contains(body2, `rel="next"`) {
		t.Errorf("page 2: %d rows, next link %v; want the last 6 and none", rows(body2), strings.Contains(body2, `rel="next"`))
	}
	if !strings.Contains(body2, `href="/ui/learnings/`+idText(id)+`"`) {
		t.Error("the oldest learning is not linked on the last page")
	}

	// Filters: kept in the form, Clear shown, and the pager keeps them.
	_, fb := readPage(t, c, s.base+"/ui/learnings?project=acme-api&status=proposed&kind=finding&category=ui-tables", s.ops)
	for _, want := range []string{
		`<option value="acme-api" selected>acme-api</option>`, `<option value="finding" selected>finding</option>`,
		`name="category" value="ui-tables"`, `<a class="button quiet" href="/ui/learnings">Clear filters</a>`,
		`href="/ui/learnings?category=ui-tables&amp;kind=finding&amp;page=2&amp;project=acme-api"`,
	} {
		if !strings.Contains(fb, want) {
			t.Errorf("the filtered list lacks %q", want)
		}
	}
	if rows(fb) != 20 {
		t.Errorf("filtered page 1 = %d rows, want 20 of the 24 bulk learnings", rows(fb))
	}
	_, wb := readPage(t, c, s.base+"/ui/learnings?project=acme-web&status=all", s.ops)
	if rows(wb) != 1 || !strings.Contains(wb, "Web one") || strings.Contains(wb, "bulk 00") {
		t.Errorf("project filter acme-web: %d rows, want only its one learning", rows(wb))
	}
	_, kb := readPage(t, c, s.base+"/ui/learnings?kind=pattern", s.viewers)
	if rows(kb) != 1 || !strings.Contains(kb, "Web one") {
		t.Errorf("kind filter pattern: %d rows, want the one pattern", rows(kb))
	}
	// A status set to all is a filter too; the default status alone is not.
	_, ab := readPage(t, c, s.base+"/ui/learnings?status=all", s.ops)
	if !strings.Contains(ab, "Clear filters") {
		t.Error("status=all shows no Clear link")
	}

	// A page past the last is 200 with a way back; a bad page is 400; an unknown project is 404.
	resp, past := readPage(t, c, s.base+"/ui/learnings?page=9", s.ops)
	if resp.StatusCode != http.StatusOK || !strings.Contains(past, "There is no page 9.") || !strings.Contains(past, `href="/ui/learnings">Go to page 1`) {
		t.Errorf("a page past the end: status %d, want 200 with a link to page 1", resp.StatusCode)
	}
	for path, want := range map[string]int{
		"/ui/learnings?page=0": http.StatusBadRequest, "/ui/learnings?project=nobody": http.StatusNotFound,
		"/ui/learnings?project=Bad_Name": http.StatusNotFound, "/ui/learnings?kind=gossip": http.StatusBadRequest,
	} {
		if resp, _ := readPage(t, c, s.base+path, s.ops); resp.StatusCode != want {
			t.Errorf("%s: status %d, want %d", path, resp.StatusCode, want)
		}
	}
	// A project's own page pages by number too, and has no project select.
	_, pb := readPage(t, c, s.base+"/ui/p/acme-api/learnings", s.ops)
	if strings.Contains(pb, `<select name="project">`) || !strings.Contains(pb, `href="/ui/p/acme-api/learnings?page=2"`) {
		t.Error("a project's page has a project select, or no link to page 2")
	}
}

// TestFailedDecisionOnAPagedListKeepsItsPage checks that a failed decision from page 2 of a filtered
// list shows that same page again: the form's action carries the filter and the page.
func TestFailedDecisionOnAPagedListKeepsItsPage(t *testing.T) {
	s, svc, agent, id, _ := reviewFixture(t)
	for i := 0; i < 20; i++ {
		if _, err := svc.LearningAdd(agent, core.LearningAddRequest{Kind: core.LearningFinding, Title: fmt.Sprintf("bulk %02d", i), Body: "b"}); err != nil {
			t.Fatalf("learning_add: %v", err)
		}
	}
	_, body := readPage(t, noRedirect(), s.base+"/ui/learnings?kind=finding&page=2", s.ops)
	want := `action="/ui/learnings/` + idText(id) + `/decide?kind=finding&amp;page=2"`
	if !strings.Contains(body, want) {
		t.Fatalf("the form on page 2 does not carry its filter and page; want %s", want)
	}
	csrf := csrfOf(t, body)
	resp, body := formAs(t, s.base, "/ui/learnings/"+idText(id)+"/decide?kind=finding&page=2", s.ops, url.Values{
		"csrf": {csrf}, "project": {""}, "status": {"accepted"}, "note": {""},
	})
	if resp.StatusCode != http.StatusBadRequest || !strings.Contains(body, textNoteNeeded) || !strings.Contains(body, want) {
		t.Errorf("failed decision: status %d; want 400 with the same page 2 form", resp.StatusCode)
	}
}
