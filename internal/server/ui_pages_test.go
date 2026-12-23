package server

import (
	"context"
	"errors"
	"fmt"
	"html"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"

	"github.com/djm56/cairnbook/internal/auth"
	"github.com/djm56/cairnbook/internal/core"
	"github.com/djm56/cairnbook/internal/store"
)

// The page tests run the read pages over a listener, the real handler, the real core and a real
// store, so a stored value is written through core and read back by the page. They sit here, not
// in internal/ui, because internal/ui keeps to no store.

// pageCSP is the content security policy of every answer under /ui/ (DESIGN §5.5, Headers).
const pageCSP = "default-src 'none'; script-src 'self'; style-src 'self'; img-src 'self'; font-src 'self'; " +
	"form-action 'self'; frame-ancestors 'none'; base-uri 'none'"

// checkPageHeaders fails the test unless resp carries the security headers of DESIGN §5.5.
func checkPageHeaders(t *testing.T, label string, resp *http.Response) {
	t.Helper()
	want := map[string]string{
		"Content-Security-Policy": pageCSP,
		"X-Content-Type-Options":  "nosniff",
		"Referrer-Policy":         "same-origin",
		"Cache-Control":           "no-store",
	}
	for k, v := range want {
		if got := resp.Header.Get(k); got != v {
			t.Errorf("%s: %s = %q, want %q", label, k, got, v)
		}
	}
}

// readPage sends a GET with cookie, and returns the answer and its body as text.
func readPage(t *testing.T, c *http.Client, target string, cookie *http.Cookie) (*http.Response, string) {
	t.Helper()
	req, err := http.NewRequest(http.MethodGet, target, nil)
	if err != nil {
		t.Fatal(err)
	}
	if cookie != nil {
		req.AddCookie(cookie)
	}
	resp, err := c.Do(req)
	if err != nil {
		t.Fatalf("GET %s: %v", target, err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return resp, string(body)
}

// signInCookie signs key in over the listener at base, and returns the session cookie.
func signInCookie(t *testing.T, base, key string) *http.Cookie {
	t.Helper()
	resp, _ := postForm(t, noRedirect(), base+"/ui/signin", url.Values{"key": {key}},
		map[string]string{"Origin": base})
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("sign-in: status %d, want 303", resp.StatusCode)
	}
	c := uiCookie(resp, "cairnbook_ui")
	if c == nil {
		t.Fatal("sign-in set no session cookie")
	}
	return c
}

// pageText is the text a fixture stores. The plain set is used by most tests; the markup set is
// used by the escaping test.
type pageText struct {
	display, title, goal, body, rule string
	// context and constraints are the brief's fields, evidence is a criterion's, lesson is a
	// lesson's text, and journal is a journal entry's text (#157).
	context, constraints, evidence, lesson, journal string
}

// plainText is the text of the ordinary fixture.
var plainText = pageText{
	display: "Acme API", title: "Ship the reads", goal: "Show the reads",
	body: "A learning body", rule: "A directive rule",
	context: "The context of the brief", constraints: "The constraints",
	evidence: "the run passed", lesson: "A learning body", journal: "The plan was read.",
}

// markupText is the text of the escaping fixture: markup, a quote, and a javascript: URL. Every
// field the fixture writes carries it, so each one is checked for escaping.
var markupText = pageText{
	// Each widened field ends in its own name, so a raw field is named by the check that finds it.
	display:     `<script>alert(1)</script> "quoted" javascript:alert(1)`,
	title:       `<script>alert(1)</script> "quoted" javascript:alert(1)`,
	goal:        `<script>alert(1)</script> "quoted" javascript:alert(1)`,
	body:        `<script>alert(1)</script> "quoted" javascript:alert(1)`,
	rule:        `<script>alert(1)</script> "quoted" javascript:alert(1)`,
	context:     `<script>alert(1)</script> "quoted" javascript:alert(1) field-context`,
	constraints: `<script>alert(1)</script> "quoted" javascript:alert(1) field-constraints`,
	evidence:    `<script>alert(1)</script> "quoted" javascript:alert(1) field-evidence`,
	lesson:      `<script>alert(1)</script> "quoted" javascript:alert(1) field-lesson`,
	journal:     `<script>alert(1)</script> "quoted" javascript:alert(1) field-journal`,
}

// pageFixture is a store seeded through core: two projects, a closed task with a close record,
// an active task with a review in its journal, a proposed learning, and an active directive.
type pageFixture struct {
	closedID string
	activeID string
}

// seedPages writes the fixture into st through core, with the text tx.
func seedPages(t *testing.T, st *store.Store, tx pageText) pageFixture {
	t.Helper()
	svc := core.NewLocal(st)
	ctx := context.Background()
	agentCtx := func(project string) context.Context {
		return core.WithCaller(ctx, core.Caller{Project: project, Agent: "main", Role: core.RoleAgent})
	}
	opCtx := core.WithCaller(ctx, core.Caller{Agent: "ops", Role: core.RoleOperator})

	closed, err := svc.TaskStart(agentCtx("acme-api"), core.TaskStartRequest{
		Title: tx.title, Goal: tx.goal, Context: tx.context, Constraints: tx.constraints,
		Criteria: []string{"the reads answer"}, Steps: []core.StepInput{{Title: "build it"}},
	})
	if err != nil {
		t.Fatalf("task_start: %v", err)
	}
	if _, err := svc.TaskClose(agentCtx("acme-api"), core.TaskCloseRequest{
		ID: closed.ID, Outcome: core.TaskDone, Summary: "Done, with the close record.",
		Criteria: []core.CriterionOutcome{{Ord: 1, Result: core.CriterionMet, Evidence: tx.evidence}},
		Lessons:  []core.Lesson{{Kind: core.LessonReuse, Text: tx.lesson, Why: "it holds"}},
		Mistakes: []core.Mistake{{Agent: "main", Mistake: "a slip", Impact: core.ImpactHigh}},
	}); err != nil {
		t.Fatalf("task_close: %v", err)
	}

	active, err := svc.TaskStart(agentCtx("acme-api"), core.TaskStartRequest{Title: tx.title, Goal: tx.goal})
	if err != nil {
		t.Fatalf("task_start active: %v", err)
	}
	if _, err := svc.EventLog(agentCtx("acme-api"), core.EventLogRequest{
		TaskID: active.ID, Kind: core.EventReview, Text: tx.journal,
		Data: []byte(`{"verdict":"approved","critical":0,"warnings":1}`),
	}); err != nil {
		t.Fatalf("event_log review: %v", err)
	}

	if _, err := svc.TaskStart(agentCtx("acme-web"), core.TaskStartRequest{Title: "A web task", Goal: "g", Queue: true}); err != nil {
		t.Fatalf("task_start web: %v", err)
	}
	if _, err := svc.LearningAdd(agentCtx("acme-api"), core.LearningAddRequest{
		TaskID: closed.ID, Kind: core.LearningFinding, Title: tx.title, Body: tx.body,
		Target: "the target", Rationale: "the rationale", Example: "the example",
	}); err != nil {
		t.Fatalf("learning_add: %v", err)
	}
	if _, err := svc.DirectiveRatify(opCtx, core.DirectiveRatifyRequest{
		Scope: core.ScopeGlobal, Title: tx.title, Rule: tx.rule, Rationale: "the why",
		ReviewBy: "2028-01-01",
	}); err != nil {
		t.Fatalf("directive_ratify: %v", err)
	}
	display := tx.display
	if _, err := svc.ProjectSettingsSet(opCtx, core.ProjectSettingsRequest{
		Project: "acme-api", DisplayName: &display, Settings: core.DefaultSettings().AsInput(),
	}); err != nil {
		t.Fatalf("project_settings_set: %v", err)
	}
	return pageFixture{closedID: closed.ID, activeID: active.ID}
}

// pagePaths is every read page of the fixture, with a query where a page has one.
func pagePaths(f pageFixture) []string {
	return []string{
		"/ui/",
		"/ui/tasks",
		"/ui/tasks?status=done",
		"/ui/p/acme-api/tasks/" + f.closedID,
		"/ui/p/acme-api/tasks/" + f.activeID,
		"/ui/p/acme-api/learnings",
		"/ui/p/acme-api/learnings?status=all",
		"/ui/learnings",
		"/ui/learnings?status=all",
		"/ui/directives",
		"/ui/directives?state=retired",
		"/ui/directives/D-0001",
		"/ui/projects",
		"/ui/projects/acme-api/settings",
	}
}

// pageSessions starts a listener over a store with an operator key and a viewer key, and returns
// the base URL with the two session cookies.
type pageSessions struct {
	base         string
	ops, viewers *http.Cookie
}

// startPages starts the handler over st and signs in one operator and one viewer.
func startPages(t *testing.T, st *store.Store) pageSessions {
	t.Helper()
	base := startServer(t, Handler(st, testLogger(io.Discard)), nil)
	return pageSessions{
		base:    base,
		ops:     signInCookie(t, base, addKey(t, st, "ops", auth.ScopeOperator)),
		viewers: signInCookie(t, base, addKey(t, st, "watch", auth.ScopeViewer)),
	}
}

// checkActionForms checks the forms of one page. Every form names its method, so no form can post
// by default. A viewer's page has no form that posts and no csrf field. An operator's page has
// one csrf field for each form that posts (DESIGN §5.5, Viewer mode, CSRF).
func checkActionForms(t *testing.T, label, role, body string) {
	t.Helper()
	forms := strings.Count(body, "<form")
	gets := strings.Count(body, `method="get"`)
	posts := strings.Count(body, `method="post"`)
	fields := strings.Count(body, `name="csrf"`)
	if forms != gets+posts {
		t.Errorf("%s: %d forms, %d with method=get and %d with method=post", label, forms, gets, posts)
	}
	if role == "viewer" {
		if posts != 0 || fields != 0 {
			t.Errorf("%s: a viewer's page has %d forms that post and %d csrf fields", label, posts, fields)
		}
		return
	}
	if fields != posts {
		t.Errorf("%s: %d forms post but %d carry the csrf field", label, posts, fields)
	}
}

// TestEveryReadPageRendersForOperatorAndViewer checks that each read page answers 200 with the
// signed-in key's name and role in its header, and with the security headers. A viewer's page
// has no form that posts. An operator's forms each carry the csrf field (checkActionForms).
func TestEveryReadPageRendersForOperatorAndViewer(t *testing.T) {
	st := openStore(t)
	f := seedPages(t, st, plainText)
	s := startPages(t, st)
	c := noRedirect()
	for _, path := range pagePaths(f) {
		for _, who := range []struct {
			name, role string
			cookie     *http.Cookie
		}{{"ops", "operator", s.ops}, {"watch", "viewer", s.viewers}} {
			resp, body := readPage(t, c, s.base+path, who.cookie)
			label := path + " as " + who.role
			if resp.StatusCode != http.StatusOK {
				t.Errorf("%s: status %d, want 200", label, resp.StatusCode)
				continue
			}
			if !strings.Contains(body, "Key: "+who.name+" ("+who.role+" scope)") {
				t.Errorf("%s: the header does not name the key and its scope", label)
			}
			checkActionForms(t, label, who.role, body)
			checkPageHeaders(t, label, resp)
		}
	}
}

// TestMissingProjectIs404AndCreatesNoRow checks the project check of DESIGN §5.5 (Choosing a
// project): a project page for a name with no row is 404 for the operator and for the viewer, a
// path part that is not a valid name is 404 too, a task of another project is 404, and no
// request creates a project row.
func TestMissingProjectIs404AndCreatesNoRow(t *testing.T) {
	st := openStore(t)
	f := seedPages(t, st, plainText)
	s := startPages(t, st)
	c := noRedirect()
	paths := []string{
		"/ui/p/nope/learnings",
		"/ui/p/nope/tasks/" + f.closedID,
		"/ui/projects/nope/settings",
		"/ui/tasks?project=nope",
		"/ui/p/Not_Valid/learnings",
		"/ui/projects/Not_Valid/settings",
		"/ui/p/acme-web/tasks/" + f.closedID,
	}
	for _, path := range paths {
		for who, cookie := range map[string]*http.Cookie{"operator": s.ops, "viewer": s.viewers} {
			resp, _ := readPage(t, c, s.base+path, cookie)
			if resp.StatusCode != http.StatusNotFound {
				t.Errorf("%s as %s: status %d, want 404", path, who, resp.StatusCode)
			}
			checkPageHeaders(t, path+" as "+who, resp)
		}
	}
	if _, err := store.GetProject(context.Background(), st, "nope"); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("a GET of a missing project created its row: %v", err)
	}
}

// appScript is the one script tag a signed-in page carries (D40): app.js, from the server.
const appScript = `<script src="/ui/static/app.js" defer></script>`

// TestStoredTextIsEscapedOnEveryPage checks escaping: text with markup, a quote and a javascript:
// URL, stored as a task brief, a learning, a directive and a project's display name, comes back as
// text on every page that shows it. No raw "<script" reaches a page, and no href carries the
// javascript: scheme. A project name cannot carry markup (core.ValidProjectName), so the display
// name stands for the project.
func TestStoredTextIsEscapedOnEveryPage(t *testing.T) {
	st := openStore(t)
	f := seedPages(t, st, markupText)
	s := startPages(t, st)
	c := noRedirect()
	const escaped = "&lt;script&gt;alert(1)&lt;/script&gt;"
	for _, path := range pagePaths(f) {
		if strings.Contains(path, "retired") {
			continue // the retired list holds no fixture row
		}
		for who, cookie := range map[string]*http.Cookie{"operator": s.ops, "viewer": s.viewers} {
			_, body := readPage(t, c, s.base+path, cookie)
			label := path + " as " + who
			if strings.Contains(strings.ReplaceAll(body, appScript, ""), "<script") {
				t.Errorf("%s: a raw <script reached the page", label)
			}
			if strings.Contains(body, `href="javascript:`) || strings.Contains(body, `src="javascript:`) {
				t.Errorf("%s: a javascript: URL reached an attribute", label)
			}
			if !strings.Contains(body, escaped) {
				t.Errorf("%s: the stored markup is not shown escaped", label)
			}
			if !strings.Contains(body, "&#34;quoted&#34;") {
				t.Errorf("%s: the stored quote is not shown escaped", label)
			}
		}
	}
}

// TestEachWidenedFieldIsEscaped checks each field the fixture widened, on the page that shows it.
// TestStoredTextIsEscapedOnEveryPage proves the markup is escaped somewhere; this one proves it for
// each field, so one escaped field cannot hide a raw one. The raw markup must not appear, and the
// escaped form must.
func TestEachWidenedFieldIsEscaped(t *testing.T) {
	st := openStore(t)
	f := seedPages(t, st, markupText)
	s := startPages(t, st)
	c := noRedirect()
	closed := "/ui/p/acme-api/tasks/" + f.closedID
	active := "/ui/p/acme-api/tasks/" + f.activeID
	cases := []struct{ path, field, text string }{
		{closed, "context", markupText.context},
		{closed, "constraints", markupText.constraints},
		{closed, "criterion evidence", markupText.evidence},
		{closed, "lesson text", markupText.lesson},
		{active, "journal text", markupText.journal},
	}
	for _, tc := range cases {
		for who, cookie := range map[string]*http.Cookie{"operator": s.ops, "viewer": s.viewers} {
			_, body := readPage(t, c, s.base+tc.path, cookie)
			label := tc.field + " on " + tc.path + " as " + who
			if strings.Contains(body, tc.text) {
				t.Errorf("%s: the raw markup reached the page", label)
			}
			if want := html.EscapeString(tc.text); !strings.Contains(body, want) {
				t.Errorf("%s: the stored text is not shown escaped as %q", label, want)
			}
		}
	}
}

// TestQueryValueReflectedInAnInvalidMessageIsEscaped checks markup that reaches a core invalid
// message through a query value. The learnings page passes its status filter to core, and core's
// invalid message quotes the value ("unknown learning status %q"), so the markup comes back in the
// message. The page answers 400 with that message, and the markup must show as text, not as markup.
func TestQueryValueReflectedInAnInvalidMessageIsEscaped(t *testing.T) {
	st := openStore(t)
	seedPages(t, st, plainText)
	s := startPages(t, st)
	path := "/ui/learnings?status=" + url.QueryEscape(markupText.title)
	resp, body := readPage(t, noRedirect(), s.base+path, s.ops)
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("%s: status %d, want 400 from core's invalid message", path, resp.StatusCode)
	}
	if !strings.Contains(body, "unknown learning status") {
		t.Fatalf("%s: the page does not carry core's invalid message:\n%s", path, body)
	}
	if strings.Contains(strings.ReplaceAll(body, appScript, ""), "<script") {
		t.Errorf("%s: a raw <script reached the page through the invalid message", path)
	}
	if want := html.EscapeString(fmt.Sprintf("%q", markupText.title)); !strings.Contains(body, want) {
		t.Errorf("%s: the invalid message does not show the query value escaped as %q", path, want)
	}
	checkPageHeaders(t, path, resp)
}

// TestPagingAndInvalidCursorOrPage checks the paging of the lists: the first page holds 20 tasks and a
// next link that carries the cursor, the next link leads to the rest, and a cursor that does not
// decode, a page number that is not a whole number of 1 or more (the learnings lists), or a status
// that is not one, is 400 on every paged page.
func TestPagingAndInvalidCursorOrPage(t *testing.T) {
	st := openStore(t)
	f := seedPages(t, st, plainText)
	svc := core.NewLocal(st)
	web := core.WithCaller(context.Background(), core.Caller{Project: "acme-web", Agent: "main", Role: core.RoleAgent})
	for i := 0; i < 21; i++ {
		if _, err := svc.TaskStart(web, core.TaskStartRequest{
			Title: fmt.Sprintf("bulk %02d", i), Goal: "g", Queue: true,
		}); err != nil {
			t.Fatalf("task_start bulk: %v", err)
		}
	}
	s := startPages(t, st)
	c := noRedirect()

	// 24 tasks in all: the fixture's three and the 21 above. The first page holds 20 of them.
	first, body := readPage(t, c, s.base+"/ui/tasks", s.ops)
	if first.StatusCode != http.StatusOK {
		t.Fatalf("first page: status %d", first.StatusCode)
	}
	// The tasks list pages by number (#319): the next link is /ui/tasks?page=2.
	next := regexp.MustCompile(`<a class="button quiet" href="(/ui/tasks\?page=2)" rel="next">`).FindStringSubmatch(body)
	if next == nil {
		t.Fatal("the first page has no next link")
	}
	if got := strings.Count(body, `<tr class="task-row">`); got != 20 {
		t.Errorf("first page rows = %d, want 20", got)
	}
	second, body2 := readPage(t, c, s.base+next[1], s.ops)
	if second.StatusCode != http.StatusOK {
		t.Fatalf("next page: status %d", second.StatusCode)
	}
	if got := strings.Count(body2, `<tr class="task-row">`); got != 4 {
		t.Errorf("next page rows = %d, want the last 4", got)
	}
	if strings.Contains(body2, `rel="next"`) {
		t.Error("the last page has a next link")
	}

	for _, path := range []string{
		"/ui/tasks?page=abc",
		// The learnings lists page by number from #320, as the tasks list does: a page that is not a
		// whole number is 400, and the lists no longer read a cursor.
		"/ui/learnings?page=abc",
		"/ui/p/acme-api/learnings?page=0",
		"/ui/p/acme-api/tasks/" + f.closedID + "?cursor=zz",
		// The directives list pages by number from #322, as the learnings lists do: it reads no cursor.
		"/ui/directives?page=abc",
		"/ui/directives?page=0",
		"/ui/projects?cursor=zz",
		"/ui/tasks?status=pending",
		"/ui/directives?state=pending",
	} {
		resp, _ := readPage(t, c, s.base+path, s.ops)
		if resp.StatusCode != http.StatusBadRequest {
			t.Errorf("%s: status %d, want 400", path, resp.StatusCode)
		}
		checkPageHeaders(t, path, resp)
	}
}

// TestTasksStatusReadsEveryRepeat checks that /ui/tasks filters on every status in the query,
// as DESIGN §5.5 gives the query as repeatable. The fixture has one open task, one active task
// and one done task. Two statuses name the open and the active one, and not the done one.
func TestTasksStatusReadsEveryRepeat(t *testing.T) {
	st := openStore(t)
	seedPages(t, st, plainText)
	s := startPages(t, st)
	_, body := readPage(t, noRedirect(), s.base+"/ui/tasks?status=open&status=active", s.ops)
	if got := strings.Count(body, `<tr class="task-row">`); got != 2 {
		t.Errorf("status=open&status=active rows = %d, want 2 (the open task and the active one)", got)
	}
	if !strings.Contains(body, "A web task") {
		t.Error("the open task is not listed for status=open&status=active")
	}
	if strings.Contains(body, `<span class="pill pill-done">done</span>`) {
		t.Error("a done task is listed for a filter that names no done status")
	}
}

// TestDashboardFiguresLinkToTheirLists checks that each waiting figure links to the list that
// holds its items (DESIGN §5.5, Pages), and that a rate with no base is left out.
func TestDashboardFiguresLinkToTheirLists(t *testing.T) {
	st := openStore(t)
	seedPages(t, st, plainText)
	s := startPages(t, st)
	_, body := readPage(t, noRedirect(), s.base+"/ui/", s.ops)
	for _, want := range []string{
		`href="/ui/tasks?status=active"`, `href="/ui/learnings"`,
		`href="/ui/tasks?status=blocked"`, `href="/ui/directives"`,
		`<span class="figure-k">Proposed learnings</span><span class="figure-v">1</span>`,
		`<span class="figure-k">Running tasks</span><span class="figure-v">1</span>`,
		`<span class="figure-k">Expired directives</span><span class="figure-v">0</span>`,
		"Criteria met: 1 of 1 (100%)", `<dt>Closed as done</dt><dd class="num">1 (100%)</dd>`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("dashboard lacks %q", want)
		}
	}
}

// TestDirectivePageShowsTheReviewDay checks that the directives page shows the directive's code,
// its scope, its rule and its review day.
func TestDirectivePageShowsTheReviewDay(t *testing.T) {
	st := openStore(t)
	seedPages(t, st, plainText)
	s := startPages(t, st)
	_, body := readPage(t, noRedirect(), s.base+"/ui/directives", s.viewers)
	for _, want := range []string{"D-0001", "A directive rule", `<dt>Review by</dt><dd class="id"><span class="stamp"><span class="date">2028-01-01</span></span></dd>`, `<span class="pill pill-kind">global</span>`} {
		if !strings.Contains(body, want) {
			t.Errorf("directives page lacks %q", want)
		}
	}
}

// TestSearchPageFindsAcrossProjects checks /ui/search (#260): a blank query shows the form
// alone, a query finds the task for an operator and a viewer with the matched word marked, a
// kind narrows the hits, and stored markup in a hit is shown escaped.
func TestSearchPageFindsAcrossProjects(t *testing.T) {
	st := openStore(t)
	seedPages(t, st, plainText)
	s := startPages(t, st)
	c := noRedirect()
	resp, body := readPage(t, c, s.base+"/ui/search", s.viewers)
	if resp.StatusCode != http.StatusOK || !strings.Contains(body, `<form method="get" action="/ui/search"`) || strings.Contains(body, "Nothing matches") {
		t.Errorf("a blank search: status %d, or it searched", resp.StatusCode)
	}
	checkActionForms(t, "/ui/search", "viewer", body)
	for who, cookie := range map[string]*http.Cookie{"operator": s.ops, "viewer": s.viewers} {
		resp, body := readPage(t, c, s.base+"/ui/search?q=reads", cookie)
		if resp.StatusCode != http.StatusOK || !strings.Contains(body, "Ship the") || !strings.Contains(body, "<mark>") {
			t.Errorf("%s: status %d, or the task is not found with its word marked", who, resp.StatusCode)
		}
		checkPageHeaders(t, "/ui/search as "+who, resp)
	}
	_, narrow := readPage(t, c, s.base+"/ui/search?q=reads&kind=directive", s.ops)
	if strings.Contains(narrow, `href="/ui/p/acme-api/tasks/`) {
		t.Error("a search for directives lists a task")
	}

	st2 := openStore(t)
	seedPages(t, st2, markupText)
	s2 := startPages(t, st2)
	_, marked := readPage(t, c, s2.base+"/ui/search?q=alert", s2.ops)
	if strings.Contains(strings.ReplaceAll(marked, appScript, ""), "<script") {
		t.Error("a raw <script reached the search page")
	}
	if !strings.Contains(marked, "&lt;") {
		t.Error("the stored markup is not shown escaped on the search page")
	}
}
