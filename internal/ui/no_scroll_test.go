package ui

import (
	"io/fs"
	"regexp"
	"strings"
	"testing"
)

// The tests in this file hold the rule of PLAN D45: no page under /ui scrolls sideways, at any width.
// They read the embedded templates and the embedded stylesheet, never a hand-kept list of pages, so a
// page or a rule added later is judged too. They check the source; a render at 1440, 1024, 768 and 320 px
// with long data is the QA step's job, because it needs a browser.

// scrollClass matches class="scroll", or a class list that holds the word, in a template.
var scrollClass = regexp.MustCompile(`class="[^"]*\bscroll\b`)

// fitBox matches the end of the wrapper every table must sit in (the box a table's stacking is
// measured against: a `.fit` or `.fit.wide` div).
var fitBox = regexp.MustCompile(`<div class="fit(?: wide)?">$`)

// readTemplates returns each embedded template's name and text.
func readTemplates(t *testing.T) map[string]string {
	t.Helper()
	files, err := fs.Glob(templateFiles, "templates/*.html")
	if err != nil || len(files) == 0 {
		t.Fatalf("no embedded templates (%v)", err)
	}
	out := make(map[string]string, len(files))
	for _, name := range files {
		b, err := fs.ReadFile(templateFiles, name)
		if err != nil {
			t.Fatal(err)
		}
		out[name] = string(b)
	}
	return out
}

// cssRule is one innermost rule of the stylesheet: its selector text and its declarations.
type cssRule struct{ selector, body string }

// readCSSRules returns every innermost rule of app.css, with comments removed. A rule inside an
// @media or @container block is returned on its own, without the at-rule header. The reader is a
// regular expression, enough for this file's flat rules, not a CSS parser.
func readCSSRules(t *testing.T) []cssRule {
	t.Helper()
	b, err := fs.ReadFile(staticFiles, "static/app.css")
	if err != nil {
		t.Fatal(err)
	}
	css := regexp.MustCompile(`(?s)/\*.*?\*/`).ReplaceAllString(string(b), "")
	var rules []cssRule
	for _, m := range regexp.MustCompile(`([^{}]*)\{([^{}]*)\}`).FindAllStringSubmatch(css, -1) {
		rules = append(rules, cssRule{selector: strings.TrimSpace(m[1]), body: m[2]})
	}
	if len(rules) < 100 {
		t.Fatalf("read %d rules from app.css, want many more: the reader is broken", len(rules))
	}
	return rules
}

// tableSelector matches a selector that styles a table, its parts, the old scroll wrapper or the new
// fit box: the element names as words, and the classes .scroll, .fit and .stack.
var tableSelector = regexp.MustCompile(`(^|[^\w.#-])(table|thead|tbody|tr|td|th)\b|\.(scroll|fit|stack)\b`)

// TestNoTemplateWrapsATableInAScroll fails if any template uses class="scroll" (D45). The Tokens tab
// held two of them before M6.6b item 3.
func TestNoTemplateWrapsATableInAScroll(t *testing.T) {
	for name, body := range readTemplates(t) {
		if scrollClass.MatchString(body) {
			t.Errorf("%s uses class=\"scroll\": a table never scrolls, it stacks (D45)", name)
		}
	}
}

// TestEveryTableSitsInAFitBox fails for a <table> that is not the direct child of a .fit box. The
// stacking rules in app.css are written against that box (`.fit > table.stack`), so a table outside one
// would neither stack nor wrap, and could widen its card.
func TestEveryTableSitsInAFitBox(t *testing.T) {
	tables := 0
	for name, body := range readTemplates(t) {
		for at := 0; ; {
			i := strings.Index(body[at:], "<table")
			if i < 0 {
				break
			}
			i += at
			at = i + len("<table")
			tables++
			if !fitBox.MatchString(body[:i]) {
				t.Errorf("%s: a <table> is not directly inside <div class=\"fit\"> or <div class=\"fit wide\">", name)
			}
			if !strings.HasPrefix(body[i:], `<table class="stack">`) {
				t.Errorf("%s: a <table> is not class=\"stack\", so it cannot stack (D45)", name)
			}
		}
	}
	if tables < 10 {
		t.Errorf("found %d tables, want at least 10: the scan is not reading the templates", tables)
	}
}

// TestStylesheetNeverScrollsATable fails if app.css sets overflow-x or overflow to auto, scroll or
// overlay on a rule that styles a table, a table part, .scroll, .fit or .stack (D45), or still has a
// .scroll rule at all. Scrolling a sidebar or a dialog (overflow-y, or a selector that is none of
// those) stays allowed.
func TestStylesheetNeverScrollsATable(t *testing.T) {
	scrolls := regexp.MustCompile(`overflow(-x)?\s*:\s*(auto|scroll|overlay)`)
	for _, r := range readCSSRules(t) {
		if regexp.MustCompile(`\.scroll\b`).MatchString(r.selector) {
			t.Errorf("app.css still has a .scroll rule: %s { %s }", r.selector, strings.TrimSpace(r.body))
		}
		if tableSelector.MatchString(r.selector) && scrolls.MatchString(r.body) {
			t.Errorf("app.css lets a table scroll: %s { %s } (D45)", r.selector, strings.TrimSpace(r.body))
		}
	}
}

// TestOnlyFigureCellsAreKeptOnOneLine fails if a rule other than td.num (and the visually hidden
// helper) sets white-space: nowrap on a table cell, a name or id, a pill or a table (D45: text wraps,
// only a figure holds the line), and checks that td.num does set it, which is what lets a number
// column keep one line while its table stacks rather than scrolls.
func TestOnlyFigureCellsAreKeptOnOneLine(t *testing.T) {
	nowrap := regexp.MustCompile(`white-space\s*:\s*nowrap`)
	idOrPill := regexp.MustCompile(`\.(id|pill|lead|when)\b`)
	figureRule := false
	for _, r := range readCSSRules(t) {
		if !nowrap.MatchString(r.body) {
			continue
		}
		switch {
		case r.selector == "td.num":
			figureRule = true
		case r.selector == ".visually-hidden":
		case tableSelector.MatchString(r.selector) || idOrPill.MatchString(r.selector):
			t.Errorf("app.css holds a line with nowrap on %s (D45: only td.num may)", r.selector)
		}
	}
	if !figureRule {
		t.Error("app.css has no `td.num { white-space: nowrap }` rule, so a number column may break")
	}
}

// TestLongNamesWrapInTheTokensTables renders the Tokens tab with a 120-character step name and
// model name, no spaces in either, and checks they sit in plain wrapping cells (td.id, not td.num),
// that every figure sits in a td.num, and that the tab holds no scroll wrapper.
func TestLongNamesWrapInTheTokensTables(t *testing.T) {
	long := strings.Repeat("a", 120)
	byStep, byModel := fixtureTaskSummaries()
	byStep.Rows[1].StepTitle = strp(long)
	byModel.Rows[0].Model = strp(long + "-model")
	sec := tokensSection(t, byStep, byModel, "operator")
	for _, want := range []string{
		`<td class="id lead">2 · ` + long + `</td>`,
		`<td class="id lead">` + long + `-model</td>`,
		`<td class="num" data-label="Messages">10</td>`,
		`<td class="num" data-label="Cache read">5,600,000</td>`,
		`<td class="id when" data-label="Locked on">2026-12-10</td>`,
	} {
		if !strings.Contains(sec, want) {
			t.Errorf("the tokens tab lacks %q", want)
		}
	}
	if strings.Contains(sec, "scroll") {
		t.Error("the tokens tab holds a scroll wrapper")
	}
	// A figure is never in an id cell: every messages, input, output and cache cell is td.num.
	for _, label := range []string{"Messages", "Input", "Output", "Cache read", "Cache write 5m", "Cache write 1h"} {
		if strings.Contains(sec, `<td class="id" data-label="`+label+`"`) {
			t.Errorf("a %q cell is class id, not num", label)
		}
	}
}
