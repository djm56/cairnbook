package server

import (
	"context"
	"fmt"
	"html"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/djm56/cairnbook/internal/core"
	"github.com/djm56/cairnbook/internal/store"
)

// These tests run the tasks list of #319 over a listener, the real handler, core and store: the
// project select, the search, the numbered pager and the way each answers a bad value.

// seedBulkTasks adds n queued tasks to acme-web, titled "bulk 00", "bulk 01" and so on, through
// core, on top of what seedPages wrote.
func seedBulkTasks(t *testing.T, st *store.Store, n int) {
	t.Helper()
	svc := core.NewLocal(st)
	web := core.WithCaller(context.Background(), core.Caller{Project: "acme-web", Agent: "main", Role: core.RoleAgent})
	for i := 0; i < n; i++ {
		if _, err := svc.TaskStart(web, core.TaskStartRequest{
			Title: fmt.Sprintf("bulk %02d", i), Goal: "g", Queue: true,
		}); err != nil {
			t.Fatalf("task_start bulk: %v", err)
		}
	}
}

// TestTasksProjectSelectIsPreselected checks that the project select lists every project after
// All projects, that a ?project= link (the links of #318) selects its project and lists only that
// project's tasks, that Clear shows only when a filter is set, and that the plain list selects
// All projects.
func TestTasksProjectSelectIsPreselected(t *testing.T) {
	st := openStore(t)
	seedPages(t, st, plainText)
	s := startPages(t, st)
	c := noRedirect()

	_, body := readPage(t, c, s.base+"/ui/tasks?project=acme-web", s.ops)
	for _, want := range []string{
		`<option value="">All projects</option>`,
		`<option value="acme-api">acme-api</option>`,
		`<option value="acme-web" selected>acme-web</option>`,
		`<a class="button quiet" href="/ui/tasks">Clear filters</a>`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("?project=acme-web lacks %q", want)
		}
	}
	if got := strings.Count(body, `<tr class="task-row">`); got != 1 {
		t.Errorf("?project=acme-web rows = %d, want 1", got)
	}

	_, body = readPage(t, c, s.base+"/ui/tasks", s.ops)
	if !strings.Contains(body, `<option value="" selected>All projects</option>`) {
		t.Error("the plain list does not select All projects")
	}
	if strings.Contains(body, "Clear filters") {
		t.Error("the plain list offers Clear")
	}
	if got := strings.Count(body, `<tr class="task-row">`); got != 3 {
		t.Errorf("the plain list rows = %d, want 3", got)
	}
}

// TestTasksSearch checks the q search over the page: words match the title or the goal in any
// case, a literal % matches only itself, the form keeps the text, and a text with markup comes
// back escaped, in the field and nowhere raw. A search that matches nothing is an empty list, not
// an error.
func TestTasksSearch(t *testing.T) {
	st := openStore(t)
	seedPages(t, st, plainText)
	svc := core.NewLocal(st)
	api := core.WithCaller(context.Background(), core.Caller{Project: "acme-api", Agent: "main", Role: core.RoleAgent})
	if _, err := svc.TaskStart(api, core.TaskStartRequest{Title: "Save 50% of the time", Goal: "g", Queue: true}); err != nil {
		t.Fatal(err)
	}
	s := startPages(t, st)
	c := noRedirect()

	for query, rows := range map[string]int{
		"web":         1, // the title of the acme-web task
		"WEB task":    1, // case is ignored, and every word must match
		"reads":       2, // the title and goal of the two acme-api fixture tasks, and not the web task
		"50%":         1,
		"%":           1, // a literal percent sign, not every task
		"web reads":   0,
		"nothing-has": 0,
	} {
		resp, body := readPage(t, c, s.base+"/ui/tasks?q="+url.QueryEscape(query), s.ops)
		if resp.StatusCode != http.StatusOK {
			t.Errorf("q=%q: status %d, want 200", query, resp.StatusCode)
		}
		if got := strings.Count(body, `<tr class="task-row">`); got != rows {
			t.Errorf("q=%q rows = %d, want %d", query, got, rows)
		}
		if want := `name="q" value="` + html.EscapeString(query) + `"`; !strings.Contains(body, want) {
			t.Errorf("q=%q: the search field lacks %q", query, want)
		}
		if rows == 0 && !strings.Contains(body, "No task matches these filters.") {
			t.Errorf("q=%q: an empty list does not say so", query)
		}
	}

	markup := `<script>alert(1)</script> "quoted"`
	resp, body := readPage(t, c, s.base+"/ui/tasks?q="+url.QueryEscape(markup), s.ops)
	if resp.StatusCode != http.StatusOK {
		t.Errorf("markup in q: status %d, want 200", resp.StatusCode)
	}
	if strings.Contains(strings.ReplaceAll(body, appScript, ""), "<script") {
		t.Error("a raw <script reached the page through q")
	}
	if !strings.Contains(body, `value="&lt;script&gt;alert(1)&lt;/script&gt; &#34;quoted&#34;"`) {
		t.Error("the markup in q is not shown escaped in the search field")
	}
	checkPageHeaders(t, "q with markup", resp)

	// A text over 200 characters is cut, never answered with an error.
	resp, body = readPage(t, c, s.base+"/ui/tasks?q="+strings.Repeat("a", 500), s.ops)
	if resp.StatusCode != http.StatusOK {
		t.Errorf("a 500 character q: status %d, want 200", resp.StatusCode)
	}
	if !strings.Contains(body, `value="`+strings.Repeat("a", 200)+`"`) || strings.Contains(body, strings.Repeat("a", 201)) {
		t.Error("a long q is not cut to 200 characters")
	}
}

// TestTasksNumberedPaging checks the pager over 24 tasks: 20 on page 1 and 4 on page 2, the
// count in words and "Page N of M", the current number marked aria-current and not a link, a
// page past the end answered 200 with a way back to page 1, a bad page number answered 400, and
// every pager link keeping the filters.
func TestTasksNumberedPaging(t *testing.T) {
	st := openStore(t)
	seedPages(t, st, plainText)
	seedBulkTasks(t, st, 21) // 24 tasks in all
	s := startPages(t, st)
	c := noRedirect()

	_, body := readPage(t, c, s.base+"/ui/tasks", s.ops)
	for _, want := range []string{
		`Page 1 of 2 · 24 tasks`,
		`<nav aria-label="Pages">`,
		`<span class="pager-num" aria-current="page">1</span>`,
		`<a class="pager-num" href="/ui/tasks?page=2" aria-label="Page 2">2</a>`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("page 1 lacks %q", want)
		}
	}
	if got := strings.Count(body, `<tr class="task-row">`); got != 20 {
		t.Errorf("page 1 rows = %d, want 20", got)
	}

	_, body = readPage(t, c, s.base+"/ui/tasks?page=2", s.ops)
	if got := strings.Count(body, `<tr class="task-row">`); got != 4 {
		t.Errorf("page 2 rows = %d, want 4", got)
	}
	for _, want := range []string{
		`Page 2 of 2 · 24 tasks`,
		`<span class="pager-num" aria-current="page">2</span>`,
		`<a class="button quiet" href="/ui/tasks" rel="prev">Previous</a>`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("page 2 lacks %q", want)
		}
	}

	// A page past the end: 200, an empty state, and the way back with the filters kept.
	resp, body := readPage(t, c, s.base+"/ui/tasks?page=9&project=acme-web", s.ops)
	if resp.StatusCode != http.StatusOK {
		t.Errorf("a page past the end: status %d, want 200", resp.StatusCode)
	}
	for _, want := range []string{
		"There is no page 9. These filters match 22 tasks, on 2 pages.",
		`<a class="button quiet" href="/ui/tasks?project=acme-web">Go to page 1</a>`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("a page past the end lacks %q", want)
		}
	}
	if got := strings.Count(body, `<tr class="task-row">`); got != 0 {
		t.Errorf("a page past the end lists %d rows", got)
	}

	// The filters ride along on every pager link.
	_, body = readPage(t, c, s.base+"/ui/tasks?project=acme-web&status=open&q=bulk", s.ops)
	if want := `href="/ui/tasks?page=2&amp;project=acme-web&amp;q=bulk&amp;status=open" rel="next"`; !strings.Contains(body, want) {
		t.Errorf("the next link does not keep the filters, want %q", want)
	}

	for _, path := range []string{"/ui/tasks?page=0", "/ui/tasks?page=-3", "/ui/tasks?page=abc",
		"/ui/tasks?page=99999999999999999999", "/ui/tasks?page=100001"} {
		resp, body := readPage(t, c, s.base+path, s.ops)
		if resp.StatusCode != http.StatusBadRequest {
			t.Errorf("%s: status %d, want 400", path, resp.StatusCode)
		}
		if !strings.Contains(body, "The page number is not valid.") {
			t.Errorf("%s: the page does not say the number is not valid", path)
		}
		checkPageHeaders(t, path, resp)
	}
}
