package ui

import (
	"io/fs"
	"regexp"
	"strings"
	"testing"
)

// The tests in this file hold the small layout rules of M6.6b item 4: the project settings button sits in
// a card 16px below its field, the Revoke and Move forms of Admin > Keys are 16px apart when they stack,
// and app.css ends with a newline. Like forms_cards_test.go they read the templates and the stylesheet and
// drive no browser: the pixel figures are the arithmetic of the CSS, to be measured in the exit check.

// cssRuleBody returns the body of the one top-level rule whose selector is exactly selector, failing the
// test if there is not exactly one.
func cssRuleBody(t *testing.T, selector string) string {
	t.Helper()
	var found []string
	for _, r := range readCSSRulesWithContext(t) {
		if len(r.context) == 0 && r.selector == selector {
			found = append(found, r.body)
		}
	}
	if len(found) != 1 {
		t.Fatalf("app.css has %d top-level rules for %q, want 1", len(found), selector)
	}
	return found[0]
}

// TestProjectSettingsButtonSitsInTheLastCard: on /ui/projects/<slug>/settings one form spans two cards, and
// "Save settings" is the last child of the second one, not a paragraph below them (it was 63px from the
// field above it). The rule that spaces it takes the switch row's own bottom padding off --cb-space-4, so
// the button is --cb-space-4 below the control, as the button of /ui/settings is below its field.
func TestProjectSettingsButtonSitsInTheLastCard(t *testing.T) {
	tpl := readTemplates(t)["templates/project.html"]
	form := regexp.MustCompile(`(?s)<form method="post"[^>]*class="settings">(.*?)</form>`).FindStringSubmatch(tpl)
	if form == nil {
		t.Fatal("project.html has no form.settings")
	}
	if strings.Count(form[1], "<section class=\"card\">") != 2 || strings.Contains(form[1], "<p><button") {
		t.Errorf("the project settings form is not two cards with no button outside them:\n%s", form[1])
	}
	lastCard := form[1][strings.LastIndex(form[1], "<section"):]
	if !strings.Contains(lastCard, `<button type="submit">Save settings</button>`+"\n</section>") {
		t.Errorf("Save settings is not the last thing in the last card:\n%s", lastCard)
	}
	if got := strings.Count(tpl, "Save settings"); got != 1 {
		t.Errorf("project.html has %d Save settings buttons, want 1", got)
	}

	rule := regexp.MustCompile(`^margin-top:\s*calc\(var\(--cb-space-(\d+)\) - var\(--cb-space-(\d+)\)\);?$`).
		FindStringSubmatch(strings.TrimSpace(cssRuleBody(t, ".settings .card > .switch-row + button")))
	if rule == nil {
		t.Fatal("the rule for the project settings button is not `margin-top: calc(var(--cb-space-A) - var(--cb-space-B))`")
	}
	pad := regexp.MustCompile(`padding:\s*var\(--cb-space-(\d+)\) 0`).FindStringSubmatch(cssRuleBody(t, ".switch-row"))
	if pad == nil {
		t.Fatal(".switch-row has no `padding: var(--cb-space-N) 0`")
	}
	if rule[1] != "4" || rule[2] != pad[1] {
		t.Errorf("the button's margin is --cb-space-%s minus --cb-space-%s; it must be --cb-space-4 minus the switch row's padding, --cb-space-%s", rule[1], rule[2], pad[1])
	}
	// The same button rule for every other page keeps its place: /ui/settings has its button in a card too.
	if s := readTemplates(t)["templates/settings.html"]; !strings.Contains(s, "</select></label>\n<button type=\"submit\">Save settings</button>\n</section>") {
		t.Error("the button of /ui/settings is no longer the last thing in its card, 16px under its label")
	}
}

// TestStackedKeyFormsAreOneSpaceFourApart: the Revoke and Move forms of one key sit in a `.cell-items.forms`
// box. Its row gap is --cb-space-4, so the Move form is 16px under Revoke when they stack; the select's own
// top margin, which added 4px, is 0 there; and the box's column gap, between the two side by side, is still
// --cb-space-2. A box that holds no form (pills, a figure and its note) keeps its plain gap.
func TestStackedKeyFormsAreOneSpaceFourApart(t *testing.T) {
	if got := cssRuleBody(t, ".cell-items.forms"); strings.TrimSpace(got) != "row-gap: var(--cb-space-4);" {
		t.Errorf(".cell-items.forms must set only `row-gap: var(--cb-space-4)`, so the side-by-side gap is the box's: %s", got)
	}
	if got := cssRuleBody(t, ".cell-items.forms .inline-form.move select"); strings.TrimSpace(got) != "margin-top: 0;" {
		t.Errorf("the Move menu in a .cell-items.forms box must have no top margin: %s", got)
	}
	base := cssRuleBody(t, ".cell-items")
	if g, ok := rowGap(base); !ok || g != "var(--cb-space-2)" {
		t.Errorf(".cell-items must keep `gap: var(--cb-space-2)`, so a box with no form and the side-by-side gap are unchanged; it reads %q", g)
	}
	keys := readTemplates(t)["templates/admin_keys.html"]
	if !strings.Contains(keys, `<div class="cell-items forms"><form method="post" action="{{$k.RevokeAction}}"`) {
		t.Error("the Revoke and Move forms of Admin > Keys are not in one .cell-items.forms box")
	}
	for name, body := range readTemplates(t) {
		if name != "templates/admin_keys.html" && strings.Contains(body, `class="cell-items forms"`) {
			t.Errorf("%s uses .cell-items.forms, which is for the forms of one key's cell", name)
		}
	}
	// The stacked gap is the row gap alone: 16px = --cb-space-4 with no margin added. Check the token's value.
	tokens, err := fs.ReadFile(staticFiles, "static/tokens.css")
	if err != nil {
		t.Fatal(err)
	}
	if !regexp.MustCompile(`--cb-space-4:\s*1rem;`).Match(tokens) {
		t.Error("--cb-space-4 is not 1rem (16px at the default size) in tokens.css")
	}
}

// TestAppCSSEndsWithANewline: app.css had no final newline, which diff tools flag on every later edit.
func TestAppCSSEndsWithANewline(t *testing.T) {
	b, err := fs.ReadFile(staticFiles, "static/app.css")
	if err != nil {
		t.Fatal(err)
	}
	if len(b) == 0 || b[len(b)-1] != '\n' {
		t.Error("app.css does not end with a newline")
	}
}
