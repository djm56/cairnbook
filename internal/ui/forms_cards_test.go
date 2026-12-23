package ui

import (
	"regexp"
	"strconv"
	"strings"
	"testing"
)

// The tests in this file hold two rules of M6.6b (docs/WEB-UI-DESIGN.md, "Forms" and "Cards and section
// nav"): the space in a form is one shared rule, and every Admin page's content sits in a card under a
// section nav. Like no_scroll_test.go they read the embedded templates and the embedded stylesheet, so a
// page or a rule added later is judged too. They check the source. A render at desktop width and at 320 px
// is a browser's job, and none was driven for these.

// htmlTag matches one opening or closing tag. Template actions between tags are plain text to it, which is
// right for these templates: an action sits between tags or inside an attribute value, and no attribute
// value holds a ">".
var htmlTag = regexp.MustCompile(`<(/?)([a-zA-Z][a-zA-Z0-9]*)([^>]*)>`)

// voidElements are the tags that never have a closing tag.
var voidElements = map[string]bool{"input": true, "br": true, "hr": true, "img": true, "meta": true, "link": true}

// element is a child of a form, or of another element: its tag name, its attribute text, and the text
// between its opening and closing tags ("" for a void element).
type element struct{ name, attrs, inner string }

// attr returns the value of the attribute name in the element's attribute text, and whether it is there.
func (e element) attr(name string) (string, bool) {
	m := regexp.MustCompile(`(?:^|\s)` + name + `(?:="([^"]*)")?(?:\s|/|$)`).FindStringSubmatch(e.attrs)
	if m == nil {
		return "", false
	}
	return m[1], true
}

// hasClass reports whether the element's class attribute holds the word class.
func (e element) hasClass(class string) bool {
	v, _ := e.attr("class")
	for _, w := range strings.Fields(v) {
		if w == class {
			return true
		}
	}
	return false
}

// topLevel returns the elements that are direct children of body, in order. A tag that is closed by no
// matching tag ends the scan of that element at the end of body.
func topLevel(body string) []element {
	var out []element
	depth, from := 0, 0
	var cur element
	for _, m := range htmlTag.FindAllStringSubmatchIndex(body, -1) {
		closing := body[m[2]:m[3]] == "/"
		name := strings.ToLower(body[m[4]:m[5]])
		switch {
		case closing:
			if depth > 0 {
				if depth--; depth == 0 {
					cur.inner = body[from:m[0]]
					out = append(out, cur)
				}
			}
		case voidElements[name]:
			if depth == 0 {
				out = append(out, element{name: name, attrs: body[m[6]:m[7]]})
			}
		default:
			if depth == 0 {
				cur, from = element{name: name, attrs: body[m[6]:m[7]]}, m[1]
			}
			depth++
		}
	}
	return out
}

// isField reports whether e is a visible form field: an input that is not hidden, a select or a textarea.
func isField(e element) bool {
	switch e.name {
	case "select", "textarea":
		return true
	case "input":
		v, _ := e.attr("type")
		return v != "hidden"
	}
	return false
}

// spaceToken returns the n of the first var(--cb-space-n) in a declaration block, or -1.
func spaceToken(body string) int {
	m := regexp.MustCompile(`var\(--cb-space-(\d+)\)`).FindStringSubmatch(body)
	if m == nil {
		return -1
	}
	n, _ := strconv.Atoi(m[1])
	return n
}

// rowGap returns the row gap a declaration block sets, and whether it sets one: the value of `row-gap`
// if present, else the first value of `gap`. (`column-gap` is not matched: the pattern needs the name to
// start after a `;`, a space or the start of the block.)
func rowGap(body string) (string, bool) {
	if m := regexp.MustCompile(`(?:^|[;\s])row-gap:\s*([^;]*)`).FindStringSubmatch(body); m != nil {
		return strings.TrimSpace(m[1]), true
	}
	m := regexp.MustCompile(`(?:^|[;\s])gap:\s*([^;]*)`).FindStringSubmatch(body)
	if m == nil {
		return "", false
	}
	// The first value is up to the first space outside a var(...) call.
	v, depth := strings.TrimSpace(m[1]), 0
	for i, c := range v {
		switch {
		case c == '(':
			depth++
		case c == ')':
			depth--
		case c == ' ' && depth == 0:
			return v[:i], true
		}
	}
	return v, true
}

// rowGapOK reports whether a row gap value is var(--cb-space-n) with n of 4 or more.
func rowGapOK(v string) bool {
	m := regexp.MustCompile(`^var\(--cb-space-(\d+)\)$`).FindStringSubmatch(v)
	if m == nil {
		return false
	}
	n, _ := strconv.Atoi(m[1])
	return n >= 4
}

// namesClass reports whether the selector holds one of the classes in checked (keys like ".filter")
// as a whole class name, in a compound selector or after a combinator.
func namesClass(selector string, checked map[string]bool) bool {
	for _, m := range regexp.MustCompile(`\.[\w-]+`).FindAllString(selector, -1) {
		if _, ok := checked[m]; ok {
			return true
		}
	}
	return false
}

// TestFormSpacingIsOneSharedRule holds M6.6b item 1: the gap from the last field of a form to its button is
// at least --cb-space-4, and a label sits close above its own field, on every page, from one rule in
// app.css and not a patch for each page. It reads the stylesheet for the rule and the templates for the
// shape the rule needs, then checks every form of the templates against both:
//
//   - A label written `<label for="x">` is a sibling of its field, `<input id="x">`, which follows it
//     directly, and the label holds text only. app.css gives `label[for]` no bottom margin, so the field's
//     small top margin is the whole gap under the label, and the rule for what follows a field adds
//     --cb-space-4 above the next label or the button.
//   - Such a form has its fields as direct children of the form, because the rule reads `form > field +
//     label` and `form > field + button`; a field in a wrapper would get no gap. Its button follows a
//     field or a hint, never anything else.
//   - A label that wraps its field has the gap in its own bottom margin, so the base `label` rule must
//     keep at least --cb-space-4.
//   - The rules are at the top level of the stylesheet: no media query and no class set by a script, so they
//     hold at desktop width and at 320 px, with JavaScript on or off. No page sets its own label margin
//     (the sign-in form's `.gate-form label { margin-bottom: 0 }` was the cause of its missing gaps);
//     only the row forms (.filter, .inline-form, .seg), whose labels are flex items, do.
func TestFormSpacingIsOneSharedRule(t *testing.T) {
	var base, forLabel, sibling *ctxRule
	rules := readCSSRulesWithContext(t)
	for i, r := range rules {
		if len(r.context) != 0 {
			continue
		}
		switch {
		case r.selector == "label":
			base = &rules[i]
		case r.selector == "label[for]":
			forLabel = &rules[i]
		case strings.HasPrefix(r.selector, "form:not(.inline-form) >"):
			sibling = &rules[i]
		}
	}
	if base == nil || spaceToken(base.body) < 4 || !strings.Contains(base.body, "margin: 0 0 var(--cb-space-") {
		t.Errorf("the base `label` rule must keep a bottom margin of at least --cb-space-4 for a label that wraps its field: %+v", base)
	}
	if forLabel == nil || !strings.Contains(forLabel.body, "margin-bottom: 0") {
		t.Errorf("app.css has no `label[for] { margin-bottom: 0 }`, so a label above its own field is not close to it: %+v", forLabel)
	}
	if sibling == nil {
		t.Fatal("app.css has no `form:not(.inline-form) > field + label, button` rule: the gap after a field is missing")
	}
	for _, want := range []string{"input:not([type=\"hidden\"])", "select", "textarea", ".hint", "label", "button"} {
		if !strings.Contains(sibling.selector, want) {
			t.Errorf("the form gap rule %q does not name %s", sibling.selector, want)
		}
	}
	if !strings.Contains(sibling.body, "margin-top") || spaceToken(sibling.body) < 4 {
		t.Errorf("the form gap rule must set margin-top to at least --cb-space-4: %s", sibling.body)
	}
	rowLabel := regexp.MustCompile(`^\.[\w-]+ label$`)
	for _, r := range rules {
		for _, one := range strings.Split(r.selector, ",") {
			one = strings.TrimSpace(one)
			if rowLabel.MatchString(one) && strings.Contains(r.body, "margin") {
				switch one {
				case ".filter label", ".inline-form label", ".seg label":
				default:
					t.Errorf("app.css sets a margin on %q: a page does not set its own label margin, the shared form rule does (row forms %s are the exception)", one, ".filter, .inline-form and .seg")
				}
			}
		}
	}

	// A row form wraps or stacks, and the space between its lines is its row gap: `row-gap` if the rule
	// sets one, else the first value of `gap` (one value sets both). It must be at least --cb-space-4, or a
	// wrapped field sits closer to the next label or button than in any other form. `.dir-actions` is in
	// the list because it stacks forms, and the boundary between two stacked forms is a field above a
	// label. Labels in these forms have no margin, so the gap is all the space there is. The column gap,
	// between items on one line, is not judged.
	//
	// Two scans: every checked class needs a top-level rule that sets the row gap, and EVERY rule that
	// names a checked class in its selector list (compound selectors such as `.inline-form.move` or
	// `.a .filter`, and rules inside media queries too) is judged, so a later override with a smaller or
	// literal row gap fails. A row gap that is not var(--cb-space-4) or larger, such as `0`, `8px` or
	// `calc(...)`, fails: the stylesheet has to use the token.
	rowForms := map[string]bool{".filter": false, ".inline-form": false, ".inline-form.move": false, ".search-form": false, ".dir-actions": false}
	for _, r := range rules {
		val, found := rowGap(r.body)
		for _, one := range strings.Split(r.selector, ",") {
			one = strings.TrimSpace(one)
			if _, ok := rowForms[one]; ok && len(r.context) == 0 {
				if !found {
					t.Errorf("%s sets no `gap`, so its row gap is 0: set it to at least --cb-space-4", one)
				} else {
					rowForms[one] = true
				}
			}
			if !found || !namesClass(one, rowForms) {
				continue
			}
			if !rowGapOK(val) {
				t.Errorf("%q (context %v) has a row gap of `%s`: it must be var(--cb-space-4) or larger", one, r.context, val)
			}
		}
	}
	for sel, seen := range rowForms {
		if !seen {
			t.Errorf("app.css has no top-level `%s` rule with a gap: the row gap rule is not being read", sel)
		}
	}

	siblingForms, siblingLabels := 0, 0
	for name, body := range readTemplates(t) {
		for _, f := range regexp.MustCompile(`(?s)<form\b([^>]*)>(.*?)</form>`).FindAllStringSubmatch(body, -1) {
			form := element{name: "form", attrs: f[1], inner: f[2]}
			if !strings.Contains(form.inner, "<label for=") || form.hasClass("inline-form") {
				continue
			}
			siblingForms++
			kids := topLevel(form.inner)
			fields := 0
			for _, k := range kids {
				if isField(k) {
					fields++
				}
			}
			if all := len(regexp.MustCompile(`<(?:select|textarea)\b|<input\b[^>]*>`).FindAllString(form.inner, -1)); all != fields+strings.Count(form.inner, `type="hidden"`) {
				t.Errorf("%s: a form with `label for` has a field that is not a direct child of the form, so the gap rule cannot reach it", name)
			}
			for i, k := range kids {
				switch {
				case k.name == "label" && strings.Contains(k.attrs, "for="):
					siblingLabels++
					id, _ := k.attr("for")
					if strings.Contains(k.inner, "<") {
						t.Errorf("%s: <label for=%q> holds an element: a label above its field holds text only", name, id)
					}
					if i+1 >= len(kids) || !isField(kids[i+1]) {
						t.Errorf("%s: <label for=%q> is not followed directly by its field", name, id)
					} else if got, _ := kids[i+1].attr("id"); got != id {
						t.Errorf("%s: <label for=%q> is followed by a field with id %q", name, id, got)
					}
				case k.name == "button":
					if i == 0 || !(isField(kids[i-1]) || kids[i-1].name == "p" && kids[i-1].hasClass("hint")) {
						t.Errorf("%s: a button does not follow a field or its hint directly, so it gets no gap above it", name)
					}
				}
			}
		}
	}
	// The shape the rule needs, on the pages M6.6b item 1 names: Make a key, Make a user, Change role,
	// Change password, and the sign-in forms (three: a password form and a key form, or one key form).
	if siblingForms < 6 || siblingLabels < 10 {
		t.Errorf("found %d forms with `label for` and %d such labels, want at least 6 and 10: the scan is not reading the templates", siblingForms, siblingLabels)
	}
}

// TestAdminPagesAreCardsUnderASectionNav holds M6.6b item 2. Every Admin page, and the password page, has
// its tables, its facts lists and its forms inside a `<section class="card">`, as the Account keys section
// is; an Admin page draws the "admin-nav" section nav under its title, a white block whose current page is
// marked by aria-current and drawn by the stylesheet, not by colour alone; and the nav is not made of
// buttons. The Admin > Keys page's Move form is the grid that keeps its menu and button on one line.
func TestAdminPagesAreCardsUnderASectionNav(t *testing.T) {
	section := regexp.MustCompile(`<section\b[^>]*>|</section>`)
	content := regexp.MustCompile(`<table\b|<dl class="facts"|<form\b`)
	checked, navs := 0, 0
	for name, body := range readTemplates(t) {
		if !strings.HasPrefix(name, "templates/admin_") && name != "templates/account_password.html" {
			continue
		}
		if strings.HasPrefix(name, "templates/admin_") {
			navs++
			if !strings.Contains(body, `{{template "admin-nav" "`) {
				t.Errorf("%s: an Admin page has no section nav (the admin-nav template)", name)
			}
		}
		var open []bool // one entry for each section still open: is it a card
		last := 0
		for _, loc := range section.FindAllStringIndex(body, -1) {
			checkCards(t, name, body[last:loc[0]], content, open, &checked)
			tag := body[loc[0]:loc[1]]
			if tag == "</section>" {
				if len(open) > 0 {
					open = open[:len(open)-1]
				}
			} else {
				open = append(open, cardClass.MatchString(tag))
			}
			last = loc[1]
		}
		checkCards(t, name, body[last:], content, open, &checked)
	}
	if checked < 10 || navs != 5 {
		t.Errorf("checked %d tables, facts lists and forms on %d Admin pages, want at least 10 on 5: the scan is not reading the templates", checked, navs)
	}

	layout := readTemplates(t)["templates/layout.html"]
	nav := layout[strings.Index(layout, `{{define "admin-nav"}}`):]
	nav = nav[:strings.Index(nav, "</nav>")]
	if strings.Contains(nav, `class="button`) || strings.Count(nav, `aria-current="page"`) != 3 || strings.Count(nav, "<a ") != 3 {
		t.Errorf("the admin-nav define must be three plain links, each with aria-current when current, no buttons:\n%s", nav)
	}
	want := map[string]string{
		".admin-nav":                        "background: var(--cb-surface)",
		`.admin-nav a[aria-current="page"]`: "box-shadow: inset 0 -3px 0 var(--cb-carbon)",
		".inline-form.move":                 "display: grid",
	}
	for _, r := range readCSSRulesWithContext(t) {
		if len(r.context) != 0 {
			continue
		}
		if frag, ok := want[r.selector]; ok {
			if !strings.Contains(r.body, frag) {
				t.Errorf("app.css rule %s lacks %q: %s", r.selector, frag, strings.TrimSpace(r.body))
			}
			delete(want, r.selector)
		}
	}
	for sel := range want {
		t.Errorf("app.css has no %s rule", sel)
	}
	if keys := readTemplates(t)["templates/admin_keys.html"]; !strings.Contains(keys, `class="inline-form move"`) {
		t.Error(`the Move form of Admin > Keys is not class="inline-form move"`)
	}
}

// cardClass matches a tag whose class list holds card (the stylesheet draws `.card` as a card).
var cardClass = regexp.MustCompile(`class="[^"]*\bcard\b`)

// checkCards reports each table, facts list or form in text that is not inside an open card, and counts
// them in n. open holds, for each section open at that point, whether it is a card.
func checkCards(t *testing.T, name, text string, content *regexp.Regexp, open []bool, n *int) {
	t.Helper()
	for _, m := range content.FindAllString(text, -1) {
		*n++
		inCard := false
		for _, c := range open {
			inCard = inCard || c
		}
		if !inCard {
			t.Errorf("%s: a %s sits outside a <section class=\"card\"> (M6.6b item 2)", name, strings.TrimPrefix(m, "<"))
		}
	}
}

// TestAuditDetailIsReadable holds the audit trail's Detail column: no event shows "{}" (the store writes
// that for an event with no detail), a flat JSON object reads as sorted "name: value" pairs, and anything
// else is shown as it was stored, never dropped or reshaped.
func TestAuditDetailIsReadable(t *testing.T) {
	for _, c := range []struct{ in, want string }{
		{"", ""},
		{"{}", ""},
		{" {} ", ""},
		{`{"role":"operator"}`, "role: operator"},
		{`{"outcome":"wrong_password","attempts":3}`, "attempts: 3, outcome: wrong_password"},
		{`{"minute":"2026-12-22T10:00","suppressed":12,"held":true}`, "held: true, minute: 2026-12-22T10:00, suppressed: 12"},
		{`{"id":12345678901234567890}`, "id: 12345678901234567890"},
		{`{"a":{"b":1}}`, `{"a":{"b":1}}`},
		{`{"a":null}`, `{"a":null}`},
		{`{"a":[1]}`, `{"a":[1]}`},
		{`[1,2]`, `[1,2]`},
		{`not json`, `not json`},
		{`{"a":1} {"b":2}`, `{"a":1} {"b":2}`},
	} {
		if got := auditDetail(c.in); got != c.want {
			t.Errorf("auditDetail(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}
