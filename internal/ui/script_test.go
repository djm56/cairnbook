package ui

import (
	"io/fs"
	"net/http"
	"regexp"
	"strings"
	"testing"

	"github.com/djm56/cairnbook/internal/core"
)

// appScriptTag is the one script tag a signed-in page carries (D40): app.js, from the server.
const appScriptTag = `<script src="/ui/static/app.js" defer></script>`

// TestNoInlineScriptOrHandlerInAnyTemplate checks every template (#260): the only script is the
// app.js tag in the layout, and no element carries an on* handler or a style attribute, so
// every page works under the CSP with the script off.
func TestNoInlineScriptOrHandlerInAnyTemplate(t *testing.T) {
	handler := regexp.MustCompile(`(?i)\son[a-z]+\s*=`)
	names, err := fs.Glob(templateFiles, "templates/*.html")
	if err != nil || len(names) < 10 {
		t.Fatalf("templates: %v, %d found", err, len(names))
	}
	for _, name := range names {
		b, err := fs.ReadFile(templateFiles, name)
		if err != nil {
			t.Fatal(err)
		}
		src := string(b)
		want := 0
		if name == "templates/layout.html" {
			want = 1
		}
		if got := strings.Count(src, appScriptTag); got != want {
			t.Errorf("%s: %d app.js tags, want %d", name, got, want)
		}
		rest := strings.ReplaceAll(src, appScriptTag, "")
		if strings.Contains(strings.ToLower(rest), "<script") {
			t.Errorf("%s: carries a script other than app.js", name)
		}
		if m := handler.FindString(rest); m != "" {
			t.Errorf("%s: carries an inline handler %q", name, m)
		}
		if strings.Contains(rest, " style=") || strings.Contains(rest, "<style") {
			t.Errorf("%s: carries an inline style", name)
		}
	}
}

// TestAppScriptOnlyAddsToThePage checks app.js against D40: it never fetches, never writes
// storage or cookies, never writes markup from text, and never runs text as code.
func TestAppScriptOnlyAddsToThePage(t *testing.T) {
	b, err := fs.ReadFile(staticFiles, "static/app.js")
	if err != nil {
		t.Fatal(err)
	}
	src := string(b)
	for _, bad := range []string{
		"fetch(", "XMLHttpRequest", "sendBeacon", "WebSocket", "EventSource", "importScripts",
		"localStorage", "sessionStorage", "indexedDB", "document.cookie", "caches.",
		"innerHTML", "outerHTML", "insertAdjacentHTML", "document.write", "eval(", "Function(",
		"method = \"post\"", "method=\"post\"", ".submit(",
	} {
		if strings.Contains(src, bad) {
			t.Errorf("app.js carries %q", bad)
		}
	}
	if !strings.Contains(src, `form.action = "/ui/search"`) || !strings.Contains(src, `form.method = "get"`) {
		t.Error("the palette does not submit a GET to /ui/search")
	}
}

// TestAppScriptHoldsTheTaskTabs checks the task page tabs of app.js (#323) by the strings the
// ARIA tabs pattern and D40 need; there is no JavaScript runner. The no-fetch and no-storage
// rules are checked for the whole script by TestAppScriptOnlyAddsToThePage.
func TestAppScriptHoldsTheTaskTabs(t *testing.T) {
	b, err := fs.ReadFile(staticFiles, "static/app.js")
	if err != nil {
		t.Fatal(err)
	}
	src := string(b)
	for _, want := range []string{
		`"role", "tablist"`, `"role", "tab"`, `"role", "tabpanel"`, `"aria-selected"`, `"aria-controls"`,
		`"aria-labelledby"`, "hashchange", "replaceState", "panel.hidden", "ArrowRight", "ArrowLeft", "Home:", "End:",
	} {
		if !strings.Contains(src, want) {
			t.Errorf("app.js lacks %q", want)
		}
	}
	if strings.Contains(src, "pushState") || strings.Contains(src, "location.hash =") {
		t.Error("app.js adds a history entry for a tab")
	}
}

// TestAppScriptTabsKeepTheirSelectionOnAnyOtherHash pins the fix of review warning W1 on #323: a hash
// that names an element outside every panel, such as the skip link's #main, must not reset the tabs
// to Overview. Only a first load with no tab chosen falls back to the first tab.
func TestAppScriptTabsKeepTheirSelectionOnAnyOtherHash(t *testing.T) {
	b, err := fs.ReadFile(staticFiles, "static/app.js")
	if err != nil {
		t.Fatal(err)
	}
	src := string(b)
	if strings.Contains(src, `selectTab(panel ? panel.id : "")`) {
		t.Error("showHashTab selects Overview for any hash outside a panel")
	}
	for _, want := range []string{"if (panel) selectTab(panel.id);", "else if (!tabChosen()) selectTab(", "var tabChosen"} {
		if !strings.Contains(src, want) {
			t.Errorf("app.js lacks %q", want)
		}
	}
	// The skip link is the case the fix is for: it points outside the five panels.
	layout, err := fs.ReadFile(templateFiles, "templates/layout.html")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(layout), `href="#main"`) {
		t.Error("the layout has no skip link to #main, so this test no longer pins the case")
	}
}

// TestAppScriptKeepsTheTabAndSelectDefaults pins two details of the auto-refresh by strings, as there
// is no JavaScript runner: the tab hash is written back before the reload when the hash names nothing
// inside a panel, and a single select is compared by index so an untouched one cannot block refresh.
func TestAppScriptKeepsTheTabAndSelectDefaults(t *testing.T) {
	b, err := fs.ReadFile(staticFiles, "static/app.js")
	if err != nil {
		t.Fatal(err)
	}
	src := string(b)
	for _, want := range []string{
		"keepTabForReload", "window.location.pathname + window.location.search", "selectedIndex", "el.multiple",
	} {
		if !strings.Contains(src, want) {
			t.Errorf("app.js lacks %q", want)
		}
	}
	if keep, reload := strings.Index(src, "keepTabForReload();"), strings.Index(src, "location.reload()"); keep < 0 || keep > reload {
		t.Error("app.js does not call keepTabForReload before location.reload()")
	}
}

// TestAppScriptHoldsTheAutoRefresh checks the auto-refresh of app.js (#324) by the strings it needs,
// as there is no JavaScript runner: the interval is read from data-refresh and nowhere else, a tick
// reloads, and it waits for typing, a changed field, an open dialog and a hidden page. The no-fetch,
// no-storage and no-cookie rules of D40 are checked for the whole script by
// TestAppScriptOnlyAddsToThePage.
func TestAppScriptHoldsTheAutoRefresh(t *testing.T) {
	b, err := fs.ReadFile(staticFiles, "static/app.js")
	if err != nil {
		t.Fatal(err)
	}
	src := string(b)
	for _, want := range []string{
		`"data-refresh"`, `"15"`, `"30"`, `"60"`, "location.reload()", "setTimeout", "visibilitychange", "document.hidden",
		"document.activeElement", "typing(", "defaultValue", "defaultChecked", "defaultSelected", "dialog[open]",
	} {
		if !strings.Contains(src, want) {
			t.Errorf("app.js lacks %q", want)
		}
	}
	for _, bad := range []string{"setInterval", "fetch(", "localStorage", "document.cookie"} {
		if strings.Contains(src, bad) {
			t.Errorf("app.js carries %q", bad)
		}
	}
}

// TestSnippetMarksTheMatchedWords checks how a snippet is split at the store's square brackets.
func TestSnippetMarksTheMatchedWords(t *testing.T) {
	got := snippetParts("before [match] middle [two] end")
	want := []snippetPart{{"before ", false}, {"match", true}, {" middle ", false}, {"two", true}, {" end", false}}
	if len(got) != len(want) {
		t.Fatalf("parts = %+v", got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("part %d = %+v, want %+v", i, got[i], want[i])
		}
	}
	if p := snippetParts("an [open bracket"); len(p) != 1 || p[0].Hit {
		t.Errorf("an unmatched bracket = %+v", p)
	}
	if snippetParts("") != nil {
		t.Error("an empty snippet has parts")
	}
}

// TestHitOpensItsPage checks the page each kind of hit links to.
func TestHitOpensItsPage(t *testing.T) {
	for _, c := range []struct {
		hit  core.SearchHit
		href string
	}{
		{core.SearchHit{Kind: core.HitTask, ID: "task-20261205-01", Project: "acme-api"}, "/ui/p/acme-api/tasks/task-20261205-01"},
		{core.SearchHit{Kind: core.HitEvent, ID: "9", TaskID: "task-20261205-01", Project: "acme-api"}, "/ui/p/acme-api/tasks/task-20261205-01"},
		{core.SearchHit{Kind: core.HitLearning, ID: "4", Project: "acme-api"}, "/ui/p/acme-api/learnings?status=all"},
		{core.SearchHit{Kind: core.HitDirective, ID: "D-0001"}, "/ui/directives/D-0001"},
		{core.SearchHit{Kind: core.HitDirective, ID: "not-a-code"}, "/ui/directives"},
		{core.SearchHit{Kind: core.HitNote, ID: "2", Project: "Not Valid"}, ""},
	} {
		if got := hitRowOf(c.hit).Href; got != c.href {
			t.Errorf("%s: href %q, want %q", c.hit.Kind, got, c.href)
		}
	}
}

// TestAppScriptIsServedAsJavaScript checks that /ui/static/app.js is served with its type.
func TestAppScriptIsServedAsJavaScript(t *testing.T) {
	hr := newHarness(t, false, false)
	rec := hr.do(http.MethodGet, "/ui/static/app.js", "", nil, nil)
	if rec.status() != http.StatusOK || rec.Header().Get("Content-Type") != "text/javascript; charset=utf-8" {
		t.Errorf("app.js: status %d, type %q", rec.status(), rec.Header().Get("Content-Type"))
	}
}
