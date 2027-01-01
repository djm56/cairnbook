package ui

import (
	"fmt"
	"html/template"
	"io/fs"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/djm56/cairnbook/internal/auth"
	"github.com/djm56/cairnbook/internal/core"
)

// The tests in this file hold the rule of PLAN D45: no page under /ui scrolls sideways, at any width.
// They read the embedded templates and the embedded stylesheet, never a hand-kept list of pages, so a
// page or a rule added later is judged too. They check the source; a render at 1440, 1024, 768 and 320 px
// with long data is the QA step's job, because it needs a browser.

// scrollClass matches class="scroll", or a class list that holds the word, in a template.
var scrollClass = regexp.MustCompile(`class="[^"]*\bscroll\b`)

// fitBox matches the end of the wrapper every table must sit in (the box a table's stacking is
// measured against: a `.fit`, `.fit.wide` or `.fit.wider` div).
var fitBox = regexp.MustCompile(`<div class="fit(?: wider?)?">$`)

// fitWide matches the end of a `.fit.wide` wrapper, the box of the dashboard's "Tokens, last 30 days" table.
var fitWide = regexp.MustCompile(`<div class="fit wide">$`)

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

// ctxRule is a cssRule with the at-rule headers that enclose it, outermost first, such as
// ["@container (max-width: 36rem)", "@media not all and (max-width: 52rem)"].
type ctxRule struct {
	cssRule
	context []string
}

// readCSSRulesWithContext returns every innermost rule of app.css with its enclosing at-rules. It
// walks the braces with a stack, so nesting of any depth (@supports > @media, @container > @media) is
// kept; the flat reader above drops that. Comments are removed first; app.css has no brace in a string.
func readCSSRulesWithContext(t *testing.T) []ctxRule {
	t.Helper()
	b, err := fs.ReadFile(staticFiles, "static/app.css")
	if err != nil {
		t.Fatal(err)
	}
	css := regexp.MustCompile(`(?s)/\*.*?\*/`).ReplaceAllString(string(b), "")
	var (
		out   []ctxRule
		stack []string // every open block's header
		start int      // where the text after the last brace begins
	)
	for i := 0; i < len(css); i++ {
		switch css[i] {
		case '{':
			stack = append(stack, strings.TrimSpace(css[start:i]))
			start = i + 1
		case '}':
			if len(stack) == 0 {
				t.Fatalf("app.css has an unmatched } at byte %d", i)
			}
			header := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			if !strings.HasPrefix(header, "@") { // a style rule: the text since its { is the body
				out = append(out, ctxRule{cssRule{header, css[start:i]}, append([]string(nil), stack...)})
			}
			start = i + 1
		}
	}
	if len(stack) != 0 {
		t.Fatalf("app.css has %d unclosed blocks", len(stack))
	}
	return out
}

// identRun returns the length of the identifier (letters, digits, - and _) that starts s.
func identRun(s string) int {
	n := 0
	for n < len(s) && (s[n] == '-' || s[n] == '_' || s[n] >= '0' && s[n] <= '9' || s[n] >= 'a' && s[n] <= 'z' || s[n] >= 'A' && s[n] <= 'Z') {
		n++
	}
	return n
}

// closeParen returns the index of the ) that closes the ( at s[open], or len(s) if there is none.
func closeParen(s string, open int) int {
	for depth, i := 0, open; i < len(s); i++ {
		switch s[i] {
		case '(':
			depth++
		case ')':
			if depth--; depth == 0 {
				return i
			}
		}
	}
	return len(s)
}

// maxSpecificity returns the highest specificity among the comma-separated selectors of list.
func maxSpecificity(list string) [3]int {
	var best [3]int
	depth, from := 0, 0
	for i := 0; i <= len(list); i++ {
		if i < len(list) {
			switch list[i] {
			case '(', '[':
				depth++
			case ')', ']':
				depth--
			}
			if list[i] != ',' || depth > 0 {
				continue
			}
		}
		one := specificity(strings.TrimSpace(list[from:i]))
		if one[0] > best[0] || one[0] == best[0] && (one[1] > best[1] || one[1] == best[1] && one[2] > best[2]) {
			best = one
		}
		from = i + 1
	}
	return best
}

// specificity returns the (ids, classes+attributes+pseudo-classes, elements+pseudo-elements) of a single
// selector, by the CSS rules: a class, an attribute and a pseudo-class count in the middle place; a type
// and a pseudo-element in the last; `*` and combinators count for nothing; :not(), :is() and :has() count
// as their most specific argument; :where() counts as zero. It reads this stylesheet's selectors, not
// all of CSS (an `of S` argument of :nth-child is not read).
func specificity(sel string) [3]int {
	var s [3]int
	add := func(p [3]int) {
		for i := range s {
			s[i] += p[i]
		}
	}
	atStart := true // a type selector can only start a compound selector
	for i := 0; i < len(sel); {
		switch c := sel[i]; {
		case c == '#':
			s[0]++
			i += 1 + identRun(sel[i+1:])
			atStart = false
		case c == '.':
			s[1]++
			i += 1 + identRun(sel[i+1:])
			atStart = false
		case c == '[':
			s[1]++
			end := strings.IndexByte(sel[i:], ']')
			if end < 0 {
				return s
			}
			i += end + 1
			atStart = false
		case c == ':' && strings.HasPrefix(sel[i:], "::"):
			s[2]++
			i += 2 + identRun(sel[i+2:])
			if i < len(sel) && sel[i] == '(' {
				i = closeParen(sel, i) + 1
			}
			atStart = false
		case c == ':':
			name := sel[i+1 : i+1+identRun(sel[i+1:])]
			i += 1 + len(name)
			arg := ""
			if i < len(sel) && sel[i] == '(' {
				end := closeParen(sel, i)
				arg = sel[i+1 : min(end, len(sel))]
				i = end + 1
			}
			switch name {
			case "where":
			case "not", "is", "matches", "has":
				add(maxSpecificity(arg))
			case "before", "after", "first-line", "first-letter": // the one-colon spelling of a pseudo-element
				s[2]++
			default:
				s[1]++
			}
			atStart = false
		case c == '*':
			i++
			atStart = false
		case atStart && identRun(sel[i:]) > 0:
			s[2]++
			i += identRun(sel[i:])
			atStart = false
		case c == ' ' || c == '>' || c == '+' || c == '~' || c == '\t' || c == '\n':
			atStart = true
			i++
		default:
			i++
		}
	}
	return s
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

// TestOnlyFiguresAndDaysAreKeptOnOneLine fails if a rule other than td.num, .date (the day of a date,
// "2026-12-22") and the visually hidden helper sets white-space: nowrap on a table cell, a name or id, a
// pill, a date cell or a table (D45: text wraps; only a figure and a day hold the line), and checks that
// td.num and .date do set it. A td.when cell must not: a whole "2026-12-22 10:00 UTC" on one line made
// the Account keys table wider than its box (review of M6.6b item 3, C1).
func TestOnlyFiguresAndDaysAreKeptOnOneLine(t *testing.T) {
	nowrap := regexp.MustCompile(`white-space\s*:\s*nowrap`)
	idOrPill := regexp.MustCompile(`\.(id|pill|lead|when|stamp|name)\b`)
	figureRule, dayRule := false, false
	for _, r := range readCSSRules(t) {
		if !nowrap.MatchString(r.body) {
			continue
		}
		switch {
		case r.selector == "td.num":
			figureRule = true
		case r.selector == ".date":
			dayRule = true
		case r.selector == ".visually-hidden":
		case tableSelector.MatchString(r.selector) || idOrPill.MatchString(r.selector):
			t.Errorf("app.css holds a line with nowrap on %s (D45: only td.num and .date may)", r.selector)
		}
	}
	if !figureRule {
		t.Error("app.css has no `td.num { white-space: nowrap }` rule, so a number column may break")
	}
	if !dayRule {
		t.Error("app.css has no `.date { white-space: nowrap }` rule, so a day may break at its hyphen")
	}
}

// overflowWraps returns the overflow-wrap value app.css gives each top-level selector, one entry for
// each selector of a comma-separated list.
func overflowWraps(t *testing.T) map[string]string {
	t.Helper()
	wrap := regexp.MustCompile(`overflow-wrap\s*:\s*([\w-]+)`)
	got := map[string]string{}
	for _, r := range readCSSRulesWithContext(t) {
		if len(r.context) != 0 {
			continue
		}
		if m := wrap.FindStringSubmatch(r.body); m != nil {
			for _, one := range strings.Split(r.selector, ",") {
				got[strings.TrimSpace(one)] = m[1]
			}
		}
	}
	return got
}

// TestPillsAndShortCellsNeverBreakAWord fails if a pill, a date cell or a cell that holds only short
// words can be broken inside an ordinary word, or if a pill cannot break a token wider than its box.
// With `overflow-wrap: anywhere` a cell's narrowest width is one character, so automatic table layout
// squeezed the Status and Priority columns to give the room to a long task title, and "active" showed
// as "acti" / "ve" (QA, M6.6b item 3). `break-word` keeps the longest word as the narrowest width and
// still breaks a token wider than the box, but only in a block container: in an inline-flex pill the
// text is a flex item whose minimum width is its longest word, so the token overflowed (review W1).
// In a table cell the token widens the column instead of breaking, so a table pill holds only a short
// fixed word (TestATablePillHoldsAFixedWord). A name of any length in a pill sits in a .name span that
// breaks anywhere. Also checks that the
// long-token cells keep `anywhere`, so a 130-character title cannot widen its table.
func TestPillsAndShortCellsNeverBreakAWord(t *testing.T) {
	got := overflowWraps(t)
	for _, sel := range []string{".pill", "td.short", "td.when"} {
		if got[sel] != "break-word" {
			t.Errorf("%s has overflow-wrap %q, want break-word: `anywhere` would let a table squeeze it to one letter wide", sel, got[sel])
		}
	}
	for _, sel := range []string{"td", ".pill .name"} {
		if got[sel] != "anywhere" {
			t.Errorf("%s has overflow-wrap %q, want anywhere: a long name must break rather than widen its table", sel, got[sel])
		}
	}
	display := regexp.MustCompile(`(?:^|;)\s*display\s*:\s*([\w-]+)`)
	pill := ""
	for _, r := range readCSSRulesWithContext(t) {
		if r.selector == ".pill" && len(r.context) == 0 {
			if m := display.FindStringSubmatch(r.body); m != nil {
				pill = m[1]
			}
		}
	}
	if pill != "inline-block" {
		t.Errorf(".pill is display %q, want inline-block: in a flex or grid pill a token longer than the pill overflows it instead of breaking", pill)
	}
	// The directive scope pills print the name through the "scope" template, which puts it in .name.
	tpls := readTemplates(t)
	for _, name := range []string{"templates/directives.html", "templates/layout.html"} {
		if !strings.Contains(tpls[name], `<span class="pill pill-kind">{{template "scope" .Scope}}</span>`) {
			t.Errorf("%s prints a directive scope pill without the scope template, so a long agent name cannot break", name)
		}
	}
	long := strings.Repeat("x", 120)
	for _, c := range []struct{ in, want string }{
		{"global", "global"},
		{"agent " + long, `agent <span class="name">` + long + `</span>`},
		{"project acme-api", `project <span class="name">acme-api</span>`},
		{"agent", "agent"},
		{"project ", "project "},
	} {
		if got := renderDefine(t, "scope", c.in); got != c.want {
			t.Errorf("scope %q = %q, want %q", c.in, got, c.want)
		}
	}
}

// renderDefine executes one define of layout.html with data and returns what it printed.
func renderDefine(t *testing.T, name string, data any) string {
	t.Helper()
	tm := template.Must(template.ParseFS(templateFiles, "templates/layout.html"))
	var b strings.Builder
	if err := tm.ExecuteTemplate(&b, name, data); err != nil {
		t.Fatalf("define %q: %v", name, err)
	}
	return b.String()
}

// TestADateKeepsItsDayOnOneLine pins how a date or a time is printed: the "stamp" template puts the day
// ("2026-12-22") in a span.date that app.css keeps on one line, and the rest ("10:00 UTC") after it, all
// in one span.stamp so a stacked cell (a grid) holds one value. Every date a template prints as text goes
// through it, in a table or not, as far as three scans can find one: a date cell (td.when), a value after
// the word "until" or "revoked", and a field whose name isDateField lists. A date printed under a name
// that is not listed, in a cell that is not td.when, is not found: add the name to isDateField when a
// page gets one. A date in a form field's value="…" is not printed text and is left as it is.
//
// What is known about the hyphen: Chromium breaks after a hyphen between a letter or digit and a digit,
// as in "1234-5678" (text_break_iterator.cc, ShouldBreakFast), which the default of UAX #14 (LB25) does
// not. QA saw "2026-" / "12-22" in HeadlessChrome 159, in a cell whose `overflow-wrap: normal` applied.
// Other engines were not checked.
func TestADateKeepsItsDayOnOneLine(t *testing.T) {
	for _, c := range []struct{ in, want string }{
		{"2026-12-22 10:00 UTC", `<span class="stamp"><span class="date">2026-12-22</span> 10:00 UTC</span>`},
		{"2026-12-22 10:00:05 UTC", `<span class="stamp"><span class="date">2026-12-22</span> 10:00:05 UTC</span>`},
		{"2026-12-22", `<span class="stamp"><span class="date">2026-12-22</span></span>`},
		{"never", "never"},
		{"", ""},
		{"2026-12", "2026-12"},
		{"20261222 x", "20261222 x"},
		{"1234-56-8é", "1234-56-8é"}, // the first ten bytes are not ten characters: printed whole, never cut mid-character
		{"<b>-<i>-<u>", "&lt;b&gt;-&lt;i&gt;-&lt;u&gt;"},
	} {
		if got := renderDefine(t, "stamp", c.in); got != c.want {
			t.Errorf("stamp %q = %q, want %q", c.in, got, c.want)
		}
	}
	for _, r := range readCSSRulesWithContext(t) {
		if strings.Contains(r.selector, "td.when") && strings.Contains(r.body, "white-space") {
			t.Errorf("app.css sets white-space on a date cell (%s { %s }): only the day is held on one line", r.selector, strings.TrimSpace(r.body))
		}
	}
	// A value printed bare bypasses the stamp template. Three scans, each a different way to find a date:
	// by the cell it is in (td.when), by the word before it ("until", "revoked", with or without tags
	// between, as in `until <span class="id">{{.}}`), and by the name of the field (isDateField), in or
	// out of a table, printed directly ({{.OpenedAt}}) or inside a with block ({{with .StartedAt}}…{{.}}).
	cell := regexp.MustCompile(`(?s)<td class="[^"]*\bwhen\b[^"]*"[^>]*>(.*?)</td>`)
	bare := regexp.MustCompile(`\{\{\s*[.$][\w.]*\s*\}\}`) // {{.X}}, {{.}}, {{$k.X}}: a value printed as it is
	afterWord := regexp.MustCompile(`\b(?:until|revoked) (?:<[^>]*>)*\{\{([^}]*)\}\}`)
	field := regexp.MustCompile(`\{\{\s*[.$][\w.]*?(\w*)\s*\}\}`) // group 1: the last field name, "" for {{.}}
	withField := regexp.MustCompile(`\{\{with [.$][\w.]*?(\w+)\}\}`)
	blockEnd := regexp.MustCompile(`\{\{(?:end|else)\}\}`)
	cells, fields := 0, 0
	for name, body := range readTemplates(t) {
		for _, m := range cell.FindAllStringSubmatch(body, -1) {
			cells++
			if bare.MatchString(m[1]) {
				t.Errorf("%s: a date cell prints a value without the stamp template: %s", name, m[1])
			}
		}
		for _, m := range afterWord.FindAllStringSubmatch(body, -1) {
			if !strings.HasPrefix(m[1], `template "stamp"`) {
				t.Errorf("%s: %q prints a value without the stamp template", name, m[0])
			}
		}
		for _, m := range field.FindAllStringSubmatchIndex(body, -1) {
			if !isDateField(body[m[2]:m[3]]) || strings.HasSuffix(body[:m[0]], `="`) {
				continue // not a date, or a form field's value="…", which is not printed text
			}
			fields++
			t.Errorf("%s: %s prints a date without the stamp template", name, body[m[0]:m[1]])
		}
		for _, m := range withField.FindAllStringSubmatchIndex(body, -1) {
			if !isDateField(body[m[2]:m[3]]) {
				continue
			}
			fields++
			inner := body[m[1]:]
			if e := blockEnd.FindStringIndex(inner); e != nil {
				inner = inner[:e[0]]
			}
			if bare.MatchString(inner) {
				t.Errorf("%s: %s…%s prints a date without the stamp template", name, body[m[0]:m[1]], inner)
			}
		}
		fields += strings.Count(body, `{{template "stamp" .`)
	}
	if cells < 12 {
		t.Errorf("found %d date cells, want at least 12: the scan is not reading the templates", cells)
	}
	if fields < 30 {
		t.Errorf("found %d dates in the templates, want at least 30: the scan is not reading them", fields)
	}
}

// isDateField reports whether a template field of this name holds a date or a time, by the names the
// page structs use: a name ending in "At" (OpenedAt, At), an "until" (DeferredUntil, LockedUntil), a
// directive's ReviewBy or ReaffirmBy, a one-time password's Expires, an audit event's When, a row's
// Created (a user's, a key's, a proposal's), or the dashboard's and directives page's OldestReview (a
// "YYYY-MM-DD" day). AppliesWhen ends in "When" but is a directive's text, so it is matched by its whole
// name, not a suffix. A page field that holds a struct, not a date, must not use one of these names: the
// account and make-a-user pages call the key or user just made NewKey and NewUser for that reason.
func isDateField(name string) bool {
	switch name {
	case "ReviewBy", "ReaffirmBy", "Expires", "When", "Created", "OldestReview":
		return true
	}
	return strings.HasSuffix(name, "At") || strings.HasSuffix(name, "Until")
}

// TestByModelTableStacksSooner fails if the task's by-model table (a model name of any length, a
// locked-price text, seven figure columns, ten in all) is not in a `.fit.wider` box, or app.css does not
// stack that box at a larger width than `.fit.wide` (QA, M6.6b item 3: at 1427 to 1440 px the name got
// about 110px and ran to 16 lines). Only that table uses `.fit.wider`. The dashboard's "Tokens, last 30
// days" table has eight columns and no price text or date, so it is in `.fit.wide` (operator decision of
// 2026-12-23, from a laptop screenshot, after PR #361; it had been put in `.fit.wider`). Every other
// table stays in `.fit` or `.fit.wide`.
func TestByModelTableStacksSooner(t *testing.T) {
	tpls := readTemplates(t)
	task := tpls["templates/task.html"]
	i := strings.Index(task, "<h3>By model</h3>")
	if i < 0 {
		t.Fatal("task.html has no By model heading")
	}
	if !strings.HasPrefix(task[i:], "<h3>By model</h3>\n<div class=\"fit wider\"><table class=\"stack\">") {
		t.Error("the task's by-model table is not in <div class=\"fit wider\">")
	}
	dash := tpls["templates/dashboard.html"]
	j := strings.Index(dash, "<h2 id=\"tokens\">Tokens, last 30 days</h2>")
	if j < 0 {
		t.Fatal("dashboard.html has no \"Tokens, last 30 days\" heading")
	}
	if k := strings.Index(dash[j:], "<table"); k < 0 || !fitWide.MatchString(dash[j:j+k]) {
		t.Error("the dashboard's tokens table is not in <div class=\"fit wide\">")
	}
	if n := strings.Count(strings.Join(mapValues(tpls), "\n"), `class="fit wider"`); n != 1 {
		t.Errorf("%d tables use .fit.wider, want the task's by-model one only", n)
	}
	widths := map[string]string{}
	for _, r := range readCSSRulesWithContext(t) {
		for _, kind := range []string{"wide", "wider"} {
			if r.selector == ".fit."+kind+" > .stack td" {
				m := regexp.MustCompile(`@container \(max-width: (\d+)rem\)`).FindStringSubmatch(strings.Join(r.context, " | "))
				if m == nil {
					t.Fatalf("the .fit.%s stacking rule is not in a @container block", kind)
				}
				widths[kind] = m[1]
			}
		}
	}
	if widths["wide"] != "64" || widths["wider"] != "80" {
		t.Errorf("stacking widths wide=%srem wider=%srem, want 64 and 80", widths["wide"], widths["wider"])
	}
}

// mapValues returns the values of m, in no order.
func mapValues(m map[string]string) []string {
	out := make([]string, 0, len(m))
	for _, v := range m {
		out = append(out, v)
	}
	return out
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
		`<td class="id when" data-label="Locked on"><span class="stamp"><span class="date">2026-12-10</span></span></td>`,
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

// TestCostCellKeepsFigureAndNoteInOneBox renders the Tokens tab, which has a partly priced row, and checks
// that the figure and the "+ N with no price" note share one .cell-items box. A stacked cell is a
// two-column grid, so a note beside its figure as a separate grid item would drop under the label
// column. It also reads the templates, so the dashboard's copy of the cell is judged too.
func TestCostCellKeepsFigureAndNoteInOneBox(t *testing.T) {
	byStep, byModel := fixtureTaskSummaries()
	sec := tokensSection(t, byStep, byModel, "operator")
	box := regexp.MustCompile(`<td class="num" data-label="Cost"><span class="cell-items"><span>\$[^<]*</span><span class="muted">\+ \d+ with no price</span></span></td>`)
	if !box.MatchString(sec) {
		t.Error("the tokens tab has no Cost cell with its figure and its no-price note in one .cell-items box")
	}
	// In every template, a "with no price" note sits in a cell, or the tokcost define, that has the box.
	notes := 0
	for name, body := range readTemplates(t) {
		for at := 0; ; {
			i := strings.Index(body[at:], `with no price</span>`)
			if i < 0 {
				break
			}
			i += at
			at = i + 1
			notes++
			from := strings.LastIndex(body[:i], "<td")
			if d := strings.LastIndex(body[:i], "{{define"); d > from {
				from = d
			}
			if from < 0 || !strings.Contains(body[from:i], `class="cell-items"`) {
				t.Errorf("%s: a \"with no price\" note is not in a .cell-items box with its figure", name)
			}
		}
	}
	if notes < 2 {
		t.Errorf("found %d no-price notes in the templates, want at least 2: the scan is not reading them", notes)
	}
}

// TestSpecificity checks specificity against values worked out by hand from the CSS rules, including
// the selectors the review of M6.6b item 3 found miscounted.
func TestSpecificity(t *testing.T) {
	for _, c := range []struct {
		sel  string
		want [3]int
	}{
		{".term:hover .tip", [3]int{0, 3, 0}},
		{"td.lead:first-child", [3]int{0, 2, 1}},
		{".scope-card:has(a.x)", [3]int{0, 2, 1}},
		{".scope-card:has(.a .b)", [3]int{0, 3, 0}},
		{"a.pager-num:hover", [3]int{0, 2, 1}},
		{"td::before", [3]int{0, 0, 2}},
		{".help:not([open])", [3]int{0, 2, 0}},
		{".stack tr.dir-expired > td:first-child", [3]int{0, 3, 2}},
		{".flush .fit > .stack td", [3]int{0, 3, 1}},
		{"a:is(.x, #y)", [3]int{1, 0, 1}},
		{".a:where(.b, #c)", [3]int{0, 1, 0}},
		{"input[type=\"search\"]:focus-visible", [3]int{0, 2, 1}},
		{"*", [3]int{0, 0, 0}},
		{"main > section", [3]int{0, 0, 2}},
		{".a:not(.b, #c) > p::first-line", [3]int{1, 1, 2}},
	} {
		if got := specificity(c.sel); got != c.want {
			t.Errorf("specificity(%q) = %v, want %v", c.sel, got, c.want)
		}
	}
}

// TestStackedCellPaddingResetsAreScoped fails if a rule that sets the side padding of a cell inside a
// `.fit`, `.stack` or `.flush` box can apply to a table that has not stacked, or can outrank the red
// inset of an expired row (C1 of the review of M6.6b item 3). A rule that names `.fit` or `.stack` must
// sit in a stacking `@container` block, in the `@supports not (container-type...)` fallback (which
// stacks by the viewport), or be the inset itself. A rule that names only `.flush` is the flush card's
// own cell padding and applies to every table in it, so it may sit anywhere. Wherever a rule applies at
// phone width it must be strictly weaker than the inset: at a tie, source order decides.
func TestStackedCellPaddingResetsAreScoped(t *testing.T) {
	const insetSel = ".stack tr.dir-expired > td:first-child"
	side := regexp.MustCompile(`padding(-left|-right|-inline[\w-]*)?\s*:`)
	cell := regexp.MustCompile(`\.(fit|stack|flush)\b.*\btd\b`)
	stackedBox := regexp.MustCompile(`\.(fit|stack)\b`)
	less := func(a, b [3]int) bool { // a is strictly weaker than b: a tie is not enough
		for i := range a {
			if a[i] != b[i] {
				return a[i] < b[i]
			}
		}
		return false
	}
	inset := specificity(insetSel)
	sawInset, sawStacked := false, false
	for _, r := range readCSSRulesWithContext(t) {
		if r.selector == insetSel {
			sawInset = true
			continue
		}
		if !cell.MatchString(r.selector) || !side.MatchString(r.body) {
			continue
		}
		ctx := strings.Join(r.context, " | ")
		scoped := strings.Contains(ctx, "@container") || strings.Contains(ctx, "@supports not (container-type")
		if !scoped && stackedBox.MatchString(r.selector) {
			t.Errorf("a padding rule on a cell in a .fit or .stack box can apply to an unstacked table: %s { %s } in [%s]", r.selector, strings.TrimSpace(r.body), ctx)
			continue
		}
		if scoped {
			sawStacked = true
		}
		if strings.Contains(ctx, "not all and (max-width: 52rem)") {
			continue // applies only above the phone width, where the inset does not
		}
		for _, one := range strings.Split(r.selector, ",") {
			if !less(specificity(strings.TrimSpace(one)), inset) {
				t.Errorf("%q is not weaker than the expired-row inset %q at phone width, so it could remove the inset", strings.TrimSpace(one), insetSel)
			}
		}
	}
	if !sawInset {
		t.Errorf("app.css has no %q rule: the red edge of an expired row would sit on the text", insetSel)
	}
	if !sawStacked {
		t.Error("found no padding rule on a stacked cell inside a stacking block: the scan is not reading the stylesheet")
	}
}

// TestStackingHasAFallbackForOldBrowsers fails if app.css has no `@supports not (container-type...)`
// block that stacks .stack tables by the viewport (W3): a browser with no container queries would
// otherwise show a ten-column table at 320 px, with nowrap figures, and overflow.
func TestStackingHasAFallbackForOldBrowsers(t *testing.T) {
	found := false
	for _, r := range readCSSRulesWithContext(t) {
		ctx := strings.Join(r.context, " | ")
		if strings.Contains(ctx, "@supports not (container-type: inline-size)") &&
			strings.Contains(ctx, "@media (max-width: 52rem)") &&
			strings.HasPrefix(r.selector, ".fit > .stack td") && strings.Contains(r.body, "display: grid") {
			found = true
		}
	}
	if !found {
		t.Error("app.css has no @supports-not-container-queries fallback that stacks .stack cells at 52rem or less")
	}
}

// stackingBlocks names the four blocks of app.css that hold the stacking rules, by the outermost at-rule
// of each, with the box prefix every selector in that block must use.
var stackingBlocks = []struct{ header, prefix string }{
	{"@container (max-width: 36rem)", ".fit >"},
	{"@container (max-width: 64rem)", ".fit.wide >"},
	{"@container (max-width: 80rem)", ".fit.wider >"},
	{"@supports not (container-type: inline-size)", ".fit >"},
}

// TestStackingBlocksMatch fails if the four copies of the stacking rules drift apart (W2 of the review
// of M6.6b item 3): once the box prefix (.fit, .fit.wide, .fit.wider) is set aside, each block must hold
// the same selectors with the same declarations, in the same order. Every selector in a block must use
// that block's prefix, and only the three @container blocks hold the flush-padding rule: the fallback
// stacks at 52rem or less, where the card is padded already.
func TestStackingBlocksMatch(t *testing.T) {
	space := regexp.MustCompile(`\s+`)
	norm := func(s string) string { return strings.TrimSpace(space.ReplaceAllString(s, " ")) }
	unprefix := strings.NewReplacer(".fit.wider >", ".fit >", ".fit.wide >", ".fit >")
	rules := make([][]string, len(stackingBlocks))
	flush := make([]int, len(stackingBlocks))
	for _, r := range readCSSRulesWithContext(t) {
		for i, b := range stackingBlocks {
			if len(r.context) == 0 || r.context[0] != b.header {
				continue
			}
			for _, one := range strings.Split(r.selector, ",") {
				if !strings.Contains(one, b.prefix) {
					t.Errorf("[%s] %q does not use the box prefix %q", b.header, strings.TrimSpace(one), b.prefix)
				}
			}
			if strings.Contains(strings.Join(r.context, " | "), "not all and (max-width: 52rem)") {
				flush[i]++
				continue
			}
			rules[i] = append(rules[i], norm(unprefix.Replace(r.selector))+" { "+norm(r.body)+" }")
		}
	}
	if len(rules[0]) < 8 {
		t.Fatalf("found %d rules in the 36rem block, want 8 or more: the scan is not reading it", len(rules[0]))
	}
	for i, b := range stackingBlocks[1:] {
		got := rules[i+1]
		for j := 0; j < max(len(got), len(rules[0])); j++ {
			want, have := "(none)", "(none)"
			if j < len(rules[0]) {
				want = rules[0][j]
			}
			if j < len(got) {
				have = got[j]
			}
			if want != have {
				t.Errorf("[%s] rule %d is %q, but the 36rem block has %q: change all four blocks together", b.header, j+1, have, want)
				break
			}
		}
	}
	if want := []int{1, 1, 1, 0}; fmt.Sprint(flush) != fmt.Sprint(want) {
		t.Errorf("flush-padding rules per block %v, want %v", flush, want)
	}
}

// Estimated widths, in CSS px, for TestUnstackedTablesFitTheirBox. They come from the fonts and tokens
// app.css uses, and lean high on purpose, so the test errs toward a table that stacks too soon rather
// than one that overflows. They are a bound for the source; the QA browser run is the measurement.
const (
	monoCh      = 8.4  // one character of Geist Mono at 14px (td.id, td.num, .id): 0.6em, every glyph alike
	sans12Ch    = 7.8  // one character of Geist at 12px (a header, a pill): 0.65em, above a lowercase average
	sans14Ch    = 9.1  // one character of Geist at 14px (td.short)
	buttonCh    = 9.75 // one character of a button's 15px Geist
	cellPad     = 24   // a cell's side padding, 12px a side
	flushPad    = 24   // a flush card's first and last cells carry 24px a side, not 12; counted for every table
	pillPad     = 16   // a pill's side padding, 8px a side
	buttonPad   = 34   // a button's side padding, 16px a side, and its 1px border
	dayChars    = 10   // "2026-12-22", the part a .date span holds
	stampChars  = 23   // "2026-12-22 10:00:05 UTC", the longest stamp, if a whole stamp were held on one line
	figureChars = 11   // the widest figure budgeted for: "123,456,789" or "$12,345.67"
	wordChars   = 10   // the longest word a template value puts in a pill: "superseded"; also a td.short value not in shortCellWords
	scopeChars  = 7    // "project", the longest word the scope template keeps whole
	phoneValue  = 144  // a stacked value column at 320px: 320 - 2x16 (main) - 2x16 (card) - 104 (6.5rem label) - 8 (gap)
	priceChars  = 8    // the widest price a price row prints: "10000.00" or "9999.999" (store.MaxPriceNano; core's TestParseAndFormatPrice)
)

// tableFigureChars narrows figureChars for a table whose figures are bounded by the store: the price
// rows hold only prices, never a token count. A table not listed here is budgeted figureChars. A key is
// the template and the table's first two headers, "file: first, second", not its position in the file.
var tableFigureChars = map[string]int{
	"templates/prices.html: Model, Effective from": priceChars,
}

// cellBudget holds the kept-whole widths, in px, that depend on app.css or on the table: the piece a
// date keeps whole (dayPx), the floor of a name or id cell (floorPx), and the widest figure (figurePx).
// file is the template the table is in, which keys the fixed words of a td.short cell (shortCellWords).
type cellBudget struct {
	dayPx, floorPx, figurePx float64
	file                     string
}

var (
	tableBox    = regexp.MustCompile(`(?s)<div class="(fit(?: wider?)?)"><table class="stack">(.*?)</table>`)
	thText      = regexp.MustCompile(`<th>([^<]*)</th>`)
	tdCell      = regexp.MustCompile(`(?s)<td([^>]*)>(.*?)</td>`)
	elseCells   = regexp.MustCompile(`(?s)\{\{else\}\}.*?\{\{end\}\}`)
	buttonText  = regexp.MustCompile(`(?s)<button[^>]*>(.*?)</button>`)
	hiddenSpan  = regexp.MustCompile(`(?s)<span class="visually-hidden">.*?</span>`)
	anyTag      = regexp.MustCompile(`<[^>]*>`)
	control     = regexp.MustCompile(`\{\{-?\s*(?:if|else|end|with|range|template "tokcost")\b[^}]*\}\}`)
	stampCall   = regexp.MustCompile(`\{\{template "stamp"[^}]*\}\}`)
	scopeCall   = regexp.MustCompile(`\{\{template "scope"[^}]*\}\}`)
	valuePrint  = regexp.MustCompile(`\{\{[^}]*\}\}`)
	classOf     = regexp.MustCompile(`class="([^"]*)"`)
	containerRe = regexp.MustCompile(`@container \(max-width: (\d+)rem\)`)
)

// longestWord returns the length in characters of the longest space-separated word of text, after its
// tags are removed.
func longestWord(text string) int {
	n := 0
	for _, w := range strings.Fields(anyTag.ReplaceAllString(text, " ")) {
		n = max(n, len([]rune(w)))
	}
	return n
}

// pillTexts returns the content of each pill in a cell: the text between the pill's opening tag and its
// closing </span> or </a>, nested spans included.
func pillTexts(content string) []string {
	var out []string
	for at := 0; ; {
		i := strings.Index(content[at:], `class="pill`)
		if i < 0 {
			return out
		}
		gt := strings.IndexByte(content[at+i:], '>')
		if gt < 0 {
			return out
		}
		from := at + i + gt + 1
		depth, j := 1, from
		for ; j < len(content) && depth > 0; j++ {
			switch {
			case strings.HasPrefix(content[j:], "<span"):
				depth++
			case strings.HasPrefix(content[j:], "</span>"), strings.HasPrefix(content[j:], "</a>"):
				depth--
			}
		}
		out = append(out, content[from:max(from, j-1)])
		at = j
	}
}

// keyScopeWords are the three scopes a key can have, as a key's Scope prints.
var keyScopeWords = []string{string(auth.ScopeAgent), string(auth.ScopeOperator), string(auth.ScopeViewer)}

// priorityWords are the four priorities a task can have, as its Priority prints.
var priorityWords = []string{string(core.PriorityLow), string(core.PriorityNormal), string(core.PriorityHigh), string(core.PriorityUrgent)}

// auditActionWords are the actions of the audit trail: every name core writes with an account event, read
// from the emit and insertDetail calls of internal/core on the day this list was written (account_*.go,
// signin*.go). It is a hand-kept list, not a scan: an action core adds later prints in the same
// td.short cell whether or not it is listed here, and it is budgeted only if it is added. The longest,
// "signin.failures_suppressed", is 26 characters, so an Action cell keeps about 218px whole.
var auditActionWords = []string{
	"signin.success", "signin.key_success", "signin.failure", "signin.failures_suppressed",
	"lockout.start", "lockout.hold", "password.change",
	"key.create", "key.revoke", "key.revoke_other", "key.reassign", "keys.claim",
	"user.create", "user.password_reset", "user.unlock", "user.disable", "user.enable", "user.role_set",
}

// shortCellWords lists every value a template prints as the text of a td cell (outside a pill) that is
// one fixed word, with the words it can be. Each key is "file: {{value}}", as in tablePillValues, because
// the same expression can mean different things in two templates ({{.Scope}} is a key's scope in one page
// and a directive's scope, in a pill, in another). Such a cell must be td.short, so its narrowest width
// is its longest word and a table never squeezes "operator" into "operat" / "or" (QA re-verify 1 of
// M6.6b item 3) or "password.change" into "password.chang" / "e" (QA, M6.6b item 3, at 1374 to 1430px);
// TestShortWordCellsAreMarked holds that, and TestUnstackedTablesFitTheirBox budgets the longest word.
// Adding a value here is a claim that it prints only these words. A user's roles are those of
// userRoles (admin.go); auth keeps the names unexported (internal/auth/session.go).
var shortCellWords = map[string][]string{
	"templates/account.html: {{.Scope}}":       keyScopeWords,
	"templates/admin_keys.html: {{$k.Scope}}":  keyScopeWords,
	"templates/admin_users.html: {{.Role}}":    userRoles,
	"templates/admin_events.html: {{.Action}}": auditActionWords,
	"templates/dashboard.html: {{.Priority}}":  priorityWords,
}

// cellText returns the text a cell prints outside its pills, with tags and control actions removed, so
// the value actions left are the ones printed straight into the cell.
func cellText(content string) string {
	for _, p := range pillTexts(content) {
		content = strings.Replace(content, p, "", 1)
	}
	return control.ReplaceAllString(anyTag.ReplaceAllString(content, " "), "")
}

// shortWordChars returns the length in characters of the longest fixed word a td.short cell of the
// template file can print, from shortCellWords, or wordChars for a value not listed there
// (TestShortWordCellsAreMarked fails on it).
func shortWordChars(file, content string) int {
	n := 0
	for _, v := range valuePrint.FindAllString(cellText(content), -1) {
		words, ok := shortCellWords[file+": "+v]
		if !ok {
			return wordChars
		}
		for _, w := range words {
			n = max(n, len([]rune(w)))
		}
	}
	return max(n, longestWord(valuePrint.ReplaceAllString(cellText(content), "")))
}

// keptWhole estimates, in px, the widest piece of a cell that no line break may split, its padding not
// included: a figure in td.num (b.figurePx), a button's label, a pill's longest word, a day held by
// .date (b.dayPx), a word of a td.short or td.when cell, or the floor (b.floorPx) a name or id cell
// (td.id that is neither .when nor .short) keeps so a name up to that width is never split. A cell with
// none of these breaks anywhere, so it keeps one character. Inputs and selects are left out: a
// percentage width makes them shrink to fit.
//
// It returns two values. all is the widest piece of every kind, for the table's column sum. phone is the
// widest piece left after the cell's one breakable word (the fixed word of a td.short cell, the plain
// words of a td.when cell: both break-word) is set aside, for the 320px check: that word may split on a
// phone, but a button, a pill, a figure or a day in the same cell may not be wider than a stacked value.
func keptWhole(class, content string, b cellBudget) (all, phone float64) {
	dayPx := b.dayPx
	all, phone = monoCh, monoCh
	keep := func(px float64) { all, phone = max(all, px), max(phone, px) }
	keepWord := func(px float64) { all = max(all, px) } // breaks when it must, so not in phone
	classes := " " + class + " "
	if strings.Contains(classes, " num ") {
		keep(b.figurePx)
	}
	for _, m := range buttonText.FindAllStringSubmatch(content, -1) {
		label := strings.TrimSpace(anyTag.ReplaceAllString(hiddenSpan.ReplaceAllString(m[1], ""), ""))
		keep(float64(len([]rune(label)))*buttonCh + buttonPad)
	}
	for _, p := range pillTexts(content) {
		if stampCall.MatchString(p) {
			keep(dayPx + pillPad)
		}
		p = stampCall.ReplaceAllString(p, "")
		p = scopeCall.ReplaceAllString(p, strings.Repeat("w", scopeChars))
		p = control.ReplaceAllString(p, "")
		p = valuePrint.ReplaceAllString(p, strings.Repeat("w", wordChars))
		keep(float64(longestWord(p))*sans12Ch + pillPad)
	}
	if stampCall.MatchString(content) {
		keep(dayPx)
	}
	if strings.Contains(classes, " short ") {
		ch := sans14Ch
		if strings.Contains(classes, " id ") {
			ch = monoCh
		}
		keepWord(float64(shortWordChars(b.file, content)) * ch)
	}
	if strings.Contains(classes, " id ") && !strings.Contains(classes, " when ") && !strings.Contains(classes, " short ") {
		keep(b.floorPx)
	}
	if strings.Contains(classes, " when ") { // "never", "not set": break-word keeps each word
		keepWord(float64(longestWord(valuePrint.ReplaceAllString(content, ""))) * monoCh)
	}
	return all, phone
}

// TestUnstackedTablesFitTheirBox fails if a table, while it is still a table, can be wider than its box
// (C1 of the review of M6.6b item 3: the Account keys table kept two whole stamps of about 190px each on
// one line and overran its card for boxes of about 577 to 606px). For each table in the templates it
// adds up, column by column, the wider of the header's longest word and the widest piece any cell keeps
// whole (keptWhole), plus the padding, and checks the sum against the width at which its box stacks,
// read from app.css. The sum is an estimate (see the constants above), set high. It also checks that
// every kept-whole piece fits a stacked value column on a 320px screen. A name or id cell counts its
// floor (the min-width of `td.id:not(.when, .short)`, read from app.css) and a td.short cell its longest
// fixed word, so a table that could only fit by splitting a short word or an ordinary name fails here
// (QA re-verify 1 of M6.6b item 3: "operator" and "qaagent" split in the Account keys table).
func TestUnstackedTablesFitTheirBox(t *testing.T) {
	stackAt := map[string]float64{}
	dayPx, floorPx := dayChars*monoCh, 0.0
	floorRe := regexp.MustCompile(`min-width:\s*(\d+)ch`)
	for _, r := range readCSSRulesWithContext(t) {
		if r.selector == "td.id:not(.when, .short)" && len(r.context) == 0 {
			if m := floorRe.FindStringSubmatch(r.body); m != nil && strings.Contains(r.body, "box-sizing: content-box") {
				n, _ := strconv.Atoi(m[1])
				floorPx = float64(n) * monoCh
			}
		}
		for kind, sel := range map[string]string{"fit": ".fit > .stack td", "fit wide": ".fit.wide > .stack td", "fit wider": ".fit.wider > .stack td"} {
			if r.selector != sel {
				continue
			}
			if m := containerRe.FindStringSubmatch(strings.Join(r.context, " | ")); m != nil {
				rem, _ := strconv.Atoi(m[1])
				stackAt[kind] = float64(rem * 16)
			}
		}
		if strings.Contains(r.selector, "td.when") && strings.Contains(r.body, "nowrap") {
			dayPx = stampChars * monoCh // a whole stamp is held on one line
		}
	}
	if len(stackAt) != 3 {
		t.Fatalf("read the stacking widths %v from app.css, want three box kinds", stackAt)
	}
	if floorPx < 8*monoCh {
		t.Fatalf("app.css has no `td.id:not(.when, .short) { box-sizing: content-box; min-width: <n>ch }` of 8ch or more (read %.0fpx): a name cell can be squeezed until a short name splits", floorPx)
	}
	tables, usedFigures := 0, map[string]bool{}
	for name, body := range readTemplates(t) {
		for n, loc := range tableBox.FindAllStringSubmatchIndex(body, -1) {
			m := []string{body[loc[0]:loc[1]], body[loc[2]:loc[3]], body[loc[4]:loc[5]]}
			tables++
			where := fmt.Sprintf("%s, table %d", name, n+1)
			budget := cellBudget{dayPx: dayPx, floorPx: floorPx, figurePx: figureChars * monoCh, file: name}
			var cols []float64
			var heads []string
			for _, h := range thText.FindAllStringSubmatch(m[2], -1) {
				cols = append(cols, float64(longestWord(h[1]))*sans12Ch+cellPad)
				heads = append(heads, h[1])
			}
			// A table's figure budget is keyed by its file and its first two headers, so adding a table
			// above it does not move the budget onto another one.
			figureKey := name + ": " + strings.Join(heads[:min(2, len(heads))], ", ")
			if chars, ok := tableFigureChars[figureKey]; ok {
				budget.figurePx = float64(chars) * monoCh
				usedFigures[figureKey] = true
			}
			at := strings.Index(m[2], "<tbody>")
			if at < 0 || len(cols) == 0 {
				t.Errorf("%s: no header or no <tbody>: the scan is not reading it", where)
				continue
			}
			for _, row := range strings.Split(m[2][at:], "<tr")[1:] {
				row = elseCells.ReplaceAllStringFunc(row, func(s string) string {
					if strings.Contains(s, "<td") {
						return "" // the other branch of a row's cells; the first is measured
					}
					return s
				})
				cells := tdCell.FindAllStringSubmatch(row, -1)
				if len(cells) != len(cols) {
					t.Errorf("%s: a row has %d cells and the header %d: the scan is not reading it", where, len(cells), len(cols))
					continue
				}
				for i, c := range cells {
					class := ""
					if cm := classOf.FindStringSubmatch(c[1]); cm != nil {
						class = cm[1]
					}
					piece, phonePiece := keptWhole(class, c[2], budget)
					// A td.short or td.when cell breaks a word wider than its box (break-word), so a long
					// fixed word, such as an audit action, may split on a phone; it never overflows. Only
					// that word is left out of this check: any other piece the cell keeps whole counts.
					if phonePiece > phoneValue {
						t.Errorf("%s, column %d: a piece of about %.0fpx is kept whole, wider than a stacked value on a 320px screen (%dpx)", where, i+1, phonePiece, phoneValue)
					}
					cols[i] = max(cols[i], piece+cellPad)
				}
			}
			// Only a flush card's first and last cells carry the wider edge padding, so a table in any other
			// card is not charged it.
			sum := 0.0
			if inFlushCard(body[:loc[0]]) {
				sum = flushPad
			}
			for _, w := range cols {
				sum += w
			}
			if box := stackAt[m[1]]; sum > box {
				t.Errorf("%s (.%s): its columns need about %.0fpx unstacked, more than the %.0fpx at which its box stacks, so it can overrun its card: hold less on one line, or stack it sooner", where, strings.ReplaceAll(m[1], " ", "."), sum, box)
			} else {
				t.Logf("%s (.%s): about %.0fpx of %.0fpx", where, strings.ReplaceAll(m[1], " ", "."), sum, box)
			}
		}
	}
	if tables < 14 {
		t.Errorf("measured %d tables, want 14: the scan is not reading the templates", tables)
	}
	for where := range tableFigureChars {
		if !usedFigures[where] {
			t.Errorf("tableFigureChars names %q, which is not a table: remove it, or the tables moved", where)
		}
	}
}

// sectionEdge matches a <section> opening tag or a </section>; flushClass matches class="…flush…".
var (
	sectionEdge = regexp.MustCompile(`<section\b[^>]*>|</section>`)
	flushClass  = regexp.MustCompile(`class="[^"]*\bflush\b`)
)

// inFlushCard reports whether the text before a table leaves it inside a `<section class="…flush…">`
// card: the innermost section opened and not yet closed has the class flush. A table with no section
// around it, or in a plain card, is not in one.
func inFlushCard(before string) bool {
	var open []bool // one entry for each section still open: is it a flush one
	for _, tag := range sectionEdge.FindAllString(before, -1) {
		switch {
		case tag == "</section>":
			if len(open) > 0 {
				open = open[:len(open)-1]
			}
		default:
			open = append(open, flushClass.MatchString(tag))
		}
	}
	return len(open) > 0 && open[len(open)-1]
}

// tablePillValues lists every value a template may print inside a pill in a table cell, with what it
// holds. Each is a fixed word of at most wordChars characters, or goes through a template that keeps
// only a short piece whole ("stamp": the day; "scope": "agent" or "project", the name breaking anywhere).
// A key is the action as written, or "file: action" where the action alone ({{.}}) says nothing.
var tablePillValues = map[string]string{
	`{{.Status}}`:                 "a task's or learning's status word",
	`{{.Priority}}`:               "a task's priority word",
	`{{.State}}`:                  "a directive's state word",
	`{{template "stamp" .}}`:      "a date: only its day is kept whole",
	`{{template "scope" .Scope}}`: "a directive's scope: the name is in a span.name that breaks anywhere",
	`templates/task.html: {{.}}`:  "a criterion's .Result, met or unmet",
	// directiveSuggestionView.Verdict (pages.go): core.DirectiveSuggestions, reaffirm, retire, merge or reword.
	`templates/directives.html: {{.Verdict}}`: "an AI review suggestion's verdict, one of four fixed words of at most eight characters",
	// reviewResultText (admin_review_runs.go) holds the words: running, completed, failed, canceled, abandoned, unknown.
	`templates/admin_review_runs.html: {{.Result}}`: "a run's outcome, one of six fixed words of at most nine characters",
}

// TestATablePillHoldsAFixedWord fails if a pill inside a table cell prints a value not in
// tablePillValues (review of M6.6b item 3, W2). A pill uses `overflow-wrap: break-word`, so in a table
// its longest word sets the column's narrowest width: a percentage max-width does not limit that. A
// pill in a table therefore holds a short fixed word, and TestUnstackedTablesFitTheirBox budgets
// wordChars for it. Free text (a name, a title, an agent) belongs in a .name span or a cell that
// breaks anywhere. Adding a value here is a claim that it is such a word.
func TestATablePillHoldsAFixedWord(t *testing.T) {
	pills, used := 0, map[string]bool{}
	for name, body := range readTemplates(t) {
		for _, m := range tableBox.FindAllStringSubmatch(body, -1) {
			for _, c := range tdCell.FindAllStringSubmatch(m[2], -1) {
				for _, p := range pillTexts(c[2]) {
					pills++
					for _, v := range valuePrint.FindAllString(control.ReplaceAllString(p, ""), -1) {
						switch {
						case tablePillValues[name+": "+v] != "":
							used[name+": "+v] = true
						case tablePillValues[v] != "":
							used[v] = true
						default:
							t.Errorf("%s: a pill in a table prints %s, which is not a fixed short word in tablePillValues: put free text in a .name span, or outside the pill", name, v)
						}
					}
				}
			}
		}
	}
	for v := range tablePillValues {
		if !used[v] {
			t.Errorf("tablePillValues lists %s, which no pill in a table prints: remove it, or the scan is not reading the templates", v)
		}
	}
	t.Logf("checked %d pills in tables", pills)
}

// TestShortWordCellsAreMarked fails if a table cell prints a fixed word from shortCellWords in a cell
// that is not td.short, or if a td.short cell prints a value not listed there (QA re-verify 1 of M6.6b
// item 3). An unmarked td.id cell breaks anywhere above its 12ch floor only, but a plain td breaks
// anywhere at all, and either is a guess about the word: td.short states it, so its narrowest width is
// its longest word ("operator") and TestUnstackedTablesFitTheirBox budgets that word, in the cell's font.
// A value is judged by its file and its text ("file: {{value}}"), so the same expression in another page
// is not taken for a fixed word. It also fails if a listed word holds a space, since td.short keeps one
// word whole and a phrase would be budgeted as its longest word only.
func TestShortWordCellsAreMarked(t *testing.T) {
	cells, used := 0, map[string]bool{}
	for name, body := range readTemplates(t) {
		for _, m := range tableBox.FindAllStringSubmatch(body, -1) {
			for _, c := range tdCell.FindAllStringSubmatch(m[2], -1) {
				class := ""
				if cm := classOf.FindStringSubmatch(c[1]); cm != nil {
					class = " " + cm[1] + " "
				}
				short := strings.Contains(class, " short ")
				for _, v := range valuePrint.FindAllString(cellText(c[2]), -1) {
					key := name + ": " + v
					_, fixed := shortCellWords[key]
					used[key] = used[key] || fixed
					switch {
					case fixed && !short:
						t.Errorf("%s: a cell (class %q) prints the fixed word %s but is not td.short, so a narrow table can split it mid-word: add class short", name, strings.TrimSpace(class), v)
					case !fixed && short:
						t.Errorf("%s: a td.short cell prints %s, which is not a fixed word in shortCellWords: list it there with its words, or drop the class", name, v)
					case fixed:
						cells++
					}
				}
			}
		}
	}
	for v, words := range shortCellWords {
		if !used[v] {
			t.Errorf("shortCellWords lists %s, which no table cell prints outside a pill: remove it, or the scan is not reading the templates", v)
		}
		for _, w := range words {
			if strings.ContainsAny(w, " \t") || w == "" {
				t.Errorf("shortCellWords: %q is not one word", w)
			}
		}
	}
	t.Logf("checked %d fixed-word cells", cells)
}
