package ui

import (
	"html/template"
	"net/http"
	"strings"
	"testing"
)

// TestStaticFilesAreServedWithTheirTypes checks the embedded files under /ui/static/ (DESIGN
// §5.5, Routes): each is served with its type and the headers of every answer, and needs no
// session.
func TestStaticFilesAreServedWithTheirTypes(t *testing.T) {
	hr := newHarness(t, false, false)
	cases := []struct{ path, ctype, contains string }{
		{"/ui/static/app.css", "text/css; charset=utf-8", "var(--cb-carbon)"},
		{"/ui/static/tokens.css", "text/css; charset=utf-8", "--cb-paper: #f2f1ec;"},
		{"/ui/static/fonts/fraunces-latin-full-normal.woff2", "font/woff2", "wOF2"},
		{"/ui/static/fonts/geist-latin-wght-normal.woff2", "font/woff2", "wOF2"},
		{"/ui/static/fonts/geist-mono-latin-wght-normal.woff2", "font/woff2", "wOF2"},
		{"/ui/static/img/mark.svg", "image/svg+xml", "<svg"},
		{"/ui/static/img/haze-hero.webp", "image/webp", "WEBP"},
	}
	for _, c := range cases {
		rec := hr.do(http.MethodGet, c.path, "", nil, nil)
		if rec.status() != http.StatusOK {
			t.Errorf("%s: status %d, want 200", c.path, rec.status())
			continue
		}
		if got := rec.Header().Get("Content-Type"); got != c.ctype {
			t.Errorf("%s: Content-Type = %q, want %q", c.path, got, c.ctype)
		}
		if !strings.Contains(rec.body.String(), c.contains) {
			t.Errorf("%s: the body is not the embedded file", c.path)
		}
		checkHeaders(t, c.path, rec, false)
	}
}

// TestStaticRefusesWhatIsNotAnEmbeddedFile checks that only the embedded files are served: an
// unknown name, a directory, a licence text, a path that climbs, and a kind of file not
// listed are each 404.
func TestStaticRefusesWhatIsNotAnEmbeddedFile(t *testing.T) {
	hr := newHarness(t, false, false)
	for _, p := range []string{
		"/ui/static/nope.css",
		"/ui/static/fonts",
		"/ui/static/fonts/",
		"/ui/static/fonts/OFL-geist.txt",
		"/ui/static/../templates/layout.html",
		"/ui/static/%2e%2e/templates/layout.html",
		"/ui/static/fonts/..%2fapp.css",
		"/ui/static/app.css/",
		"/ui/static/nope.js",
	} {
		rec := hr.do(http.MethodGet, p, "", nil, nil)
		if s := rec.status(); s != http.StatusNotFound && s != http.StatusMovedPermanently && s != http.StatusTemporaryRedirect {
			t.Errorf("%s: status %d, want 404 (or the mux's clean-path redirect)", p, s)
		}
		if strings.Contains(rec.body.String(), "{{define") {
			t.Errorf("%s: served a template", p)
		}
	}
}

// TestPagesLoadTheCarbonStylesheetsAndMarkTheCurrentItem checks the layout: both stylesheets in
// order, the mark, no inline style or script, and the blaze (aria-current) on the one nav item
// the page belongs to. It renders the pages the harness's fake service can serve;
// TestEveryPageHasANavSection covers the rest.
func TestPagesLoadTheCarbonStylesheetsAndMarkTheCurrentItem(t *testing.T) {
	hr := newHarness(t, false, false)
	cookie := hr.signIn(hr.opKey, nil)
	cases := []struct{ path, current string }{
		{"/ui/", "/ui/"},
		{"/ui/directives/new", "/ui/directives"},
		{"/ui/projects", "/ui/projects"},
	}
	for _, c := range cases {
		body := hr.do(http.MethodGet, c.path, "", cookie, nil).body.String()
		tok, app := strings.Index(body, `href="/ui/static/tokens.css"`), strings.Index(body, `href="/ui/static/app.css"`)
		if tok < 0 || app < 0 || tok > app {
			t.Errorf("%s: tokens.css then app.css are not both linked in order", c.path)
		}
		if !strings.Contains(body, `src="/ui/static/img/mark.svg"`) {
			t.Errorf("%s: no mark", c.path)
		}
		if strings.Count(body, `aria-current="page"`) != 1 {
			t.Errorf("%s: %d items marked current, want 1", c.path, strings.Count(body, `aria-current="page"`))
		}
		if !strings.Contains(body, `<a href="`+c.current+`" aria-current="page">`) {
			t.Errorf("%s: the current item is not %s", c.path, c.current)
		}
		if strings.Count(body, appScriptTag) != 1 {
			t.Errorf("%s: the page does not load app.js once", c.path)
		}
		for _, bad := range []string{" style=", "<style", "<script", " onclick=", " onload="} {
			if strings.Contains(strings.ReplaceAll(body, appScriptTag, ""), bad) {
				t.Errorf("%s: the page carries %q", c.path, bad)
			}
		}
	}
	signin := hr.do(http.MethodGet, "/ui/signin", "", nil, nil).body.String()
	if strings.Contains(signin, "aria-current") || !strings.Contains(signin, `href="/ui/static/tokens.css"`) {
		t.Error("the sign-in page marks a nav item or lacks tokens.css")
	}
}

// TestEveryPageHasANavSection checks that every signed-in page marks a nav item, and that each
// section names an item the layout links to.
func TestEveryPageHasANavSection(t *testing.T) {
	layout, err := templateFiles.ReadFile("templates/layout.html")
	if err != nil {
		t.Fatal(err)
	}
	for name := range pages {
		sec, ok := sections[name]
		// The sign-in and error pages have no header. The password change page belongs to the
		// account, which has no nav item yet.
		if name == "signin" || name == "error" || name == "account_password" {
			if ok {
				t.Errorf("page %s marks the nav item %q, want none", name, sec)
			}
			continue
		}
		if !ok {
			t.Errorf("page %s marks no nav item", name)
			continue
		}
		if !strings.Contains(string(layout), `eq $.Section "`+sec+`"`) {
			t.Errorf("page %s: the layout has no nav item for section %q", name, sec)
		}
	}
}

// TestSignInIsTheGate checks the sign-in page (#255): the haze picture and the form share the
// screen with no header and no nav, the key field is empty, and each refusal keeps its
// fixed text, marks the field and shows no part of the key that was typed.
func TestSignInIsTheGate(t *testing.T) {
	hr := newHarness(t, false, false)
	page := hr.do(http.MethodGet, "/ui/signin", "", nil, nil).body.String()
	for _, want := range []string{
		`<body class="gate">`,
		`src="/ui/static/img/haze-hero.webp" alt=""`,
		`<label for="key">API key</label>`,
		`id="key" name="key"`,
		`<button class="large" type="submit">Sign in</button>`,
	} {
		if !strings.Contains(page, want) {
			t.Errorf("the sign-in page lacks %q", want)
		}
	}
	for _, bad := range []string{"<header", "<nav", "aria-invalid", `role="alert"`, " style=", "<script"} {
		if strings.Contains(page, bad) {
			t.Errorf("the sign-in page carries %q", bad)
		}
	}
	cases := []struct{ key, msg string }{
		{hr.agentKey, msgAgentKey},
		{"cairnbook_notakey", msgKeyRefused},
	}
	for _, c := range cases {
		rec := hr.do(http.MethodPost, "/ui/signin", "key="+c.key, nil, hr.signInHeaders())
		body := rec.body.String()
		if rec.status() != http.StatusUnauthorized {
			t.Errorf("status %d, want 401", rec.status())
		}
		if !strings.Contains(body, `<p class="error" role="alert">`+template.HTMLEscapeString(c.msg)+`</p>`) {
			t.Errorf("the refusal %q is not shown", c.msg)
		}
		if !strings.Contains(body, `aria-invalid="true"`) || strings.Contains(body, c.key) {
			t.Errorf("the refused form does not mark the field, or shows the key")
		}
	}
}
