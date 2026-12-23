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
// measured against: a `.fit`, `.fit.wide` or `.fit.wider` div).
var fitBox = regexp.MustCompile(`<div class="fit(?: wider?)?">$`)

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

// TestOnlyFigureCellsAreKeptOnOneLine fails if a rule other than td.num and td.when (and the visually
// hidden helper) sets white-space: nowrap on a table cell, a name or id, a pill or a table (D45: text
// wraps, only a figure or a date holds the line), and checks that td.num does set it, which is what lets
// a number column keep one line while its table stacks rather than scrolls.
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
		case r.selector == "td.when": // a date never breaks at a hyphen; see TestDatesAreNotBrokenAtAHyphen
		case r.selector == ".visually-hidden":
		case tableSelector.MatchString(r.selector) || idOrPill.MatchString(r.selector):
			t.Errorf("app.css holds a line with nowrap on %s (D45: only td.num and td.when may)", r.selector)
		}
	}
	if !figureRule {
		t.Error("app.css has no `td.num { white-space: nowrap }` rule, so a number column may break")
	}
}

// TestPillsAndShortCellsNeverBreakAWord fails if a pill, or a cell that holds only short words, can be
// broken inside an ordinary word. With `overflow-wrap: anywhere` a cell's minimum width is one
// character, so automatic table layout squeezed the Status and Priority columns to give the room to a
// long task title, and "active" showed as "acti" / "ve" (QA, M6.6b item 3). `break-word` keeps the
// longest word as the minimum and still breaks a token wider than its box. Also checks that the
// long-token cells keep `anywhere`, so a 130-character title cannot widen its table.
func TestPillsAndShortCellsNeverBreakAWord(t *testing.T) {
	wrap := regexp.MustCompile(`overflow-wrap\s*:\s*([\w-]+)`)
	got := map[string]string{}
	for _, r := range readCSSRules(t) {
		if m := wrap.FindStringSubmatch(r.body); m != nil {
			got[r.selector] = m[1]
		}
	}
	for _, sel := range []string{".pill", "td.short"} {
		if got[sel] != "break-word" {
			t.Errorf("%s has overflow-wrap %q, want break-word: `anywhere` would let a table squeeze it to one letter wide", sel, got[sel])
		}
	}
	if got["td"] != "anywhere" {
		t.Errorf("td has overflow-wrap %q, want anywhere: a long title or name must break rather than widen its table", got["td"])
	}
}

// TestDatesAreNotBrokenAtAHyphen pins the td.when rule: one line while the table is a table, so a date
// is never split at its hyphen ("2026-" / "12-22"), and a reset to normal wrapping in every stacking
// block, so a stacked cell on a phone may wrap between the date, the time and "UTC" instead of
// overflowing. A block that stacked cells without the reset would let a long date widen the page.
func TestDatesAreNotBrokenAtAHyphen(t *testing.T) {
	base := false
	resets := map[string]bool{}
	stackers := map[string]bool{}
	for _, r := range readCSSRulesWithContext(t) {
		ctx := strings.Join(r.context, " | ")
		if r.selector == "td.when" && len(r.context) == 0 {
			base = regexp.MustCompile(`white-space\s*:\s*nowrap`).MatchString(r.body) &&
				regexp.MustCompile(`overflow-wrap\s*:\s*normal`).MatchString(r.body)
		}
		if strings.HasSuffix(r.selector, "td::before") {
			stackers[ctx] = true // a block that stacks cells
		}
		if strings.HasSuffix(r.selector, "td.when") && strings.Contains(r.body, "white-space: normal") {
			resets[ctx] = true
		}
	}
	if !base {
		t.Error("app.css has no `td.when { overflow-wrap: normal; white-space: nowrap }` rule, so a date may break at its hyphen")
	}
	if len(stackers) < 4 {
		t.Errorf("found %d blocks that stack cells, want 4 (36rem, 64rem, 80rem, the @supports fallback): the scan is not reading them", len(stackers))
	}
	for ctx := range stackers {
		if !resets[ctx] {
			t.Errorf("the stacking block [%s] does not reset td.when to white-space: normal, so a stacked date could overflow a phone", ctx)
		}
	}
}

// TestByModelTableStacksSooner fails if the Tokens by-model table (ten columns, a model name of any
// length, a locked-price text) is not in a `.fit.wider` box, or app.css does not stack that box at a
// larger width than `.fit.wide` (QA, M6.6b item 3: at 1427 to 1440 px the name got about 110px and ran
// to 16 lines). The other tables stay in `.fit` or `.fit.wide`.
func TestByModelTableStacksSooner(t *testing.T) {
	task := readTemplates(t)["templates/task.html"]
	i := strings.Index(task, "<h3>By model</h3>")
	if i < 0 {
		t.Fatal("task.html has no By model heading")
	}
	if !strings.HasPrefix(task[i:], "<h3>By model</h3>\n<div class=\"fit wider\"><table class=\"stack\">") {
		t.Error("the by-model table is not in <div class=\"fit wider\">")
	}
	if n := strings.Count(strings.Join(mapValues(readTemplates(t)), "\n"), `class="fit wider"`); n != 1 {
		t.Errorf("%d tables use .fit.wider, want only the by-model one", n)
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
