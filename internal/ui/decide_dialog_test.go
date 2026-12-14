package ui

import (
	"io/fs"
	"strings"
	"testing"

	"github.com/djm56/cairnbook/internal/core"
)

// TestDecideLinksOfProposedAndDecided checks the verbs of a learning (#321): a proposed learning has
// Accept, Reject, Defer and Supersede in that order; a decided one has no Defer and no verb for the
// status it has; each link carries the preselected decision and the return target in its address.
func TestDecideLinksOfProposedAndDecided(t *testing.T) {
	ret := "/ui/learnings?kind=finding&page=2"
	got := decideLinksOf(core.Learning{ID: 7, Status: core.LearningProposed}, ret)
	var verbs []string
	for _, l := range got {
		verbs = append(verbs, l.Verb)
	}
	if strings.Join(verbs, ",") != "Accept,Reject,Defer,Supersede" {
		t.Fatalf("proposed verbs = %v", verbs)
	}
	want := "/ui/learnings/7?decide=rejected&from=%2Fui%2Flearnings%3Fkind%3Dfinding%26page%3D2#decide"
	if got[1].Href != want || got[1].Action != "/ui/learnings/7/decide" || got[1].From != ret || got[1].Current != "proposed" {
		t.Errorf("reject link = %+v, want href %s", got[1], want)
	}

	decided := decideLinksOf(core.Learning{ID: 7, Status: core.LearningAccepted}, "")
	verbs = nil
	for _, l := range decided {
		verbs = append(verbs, l.Verb)
	}
	if strings.Join(verbs, ",") != "Reject,Supersede" {
		t.Errorf("accepted learning's verbs = %v, want Reject and Supersede only", verbs)
	}
	if decided[0].Href != "/ui/learnings/7?decide=rejected#decide" || decided[0].From != "learning" {
		t.Errorf("a link with no return target = %+v, want no from in the address and from=learning", decided[0])
	}
	applied := decideLinksOf(core.Learning{ID: 7, Status: core.LearningApplied}, "")
	if len(applied) != 3 {
		t.Errorf("applied learning has %d verbs, want Accept, Reject and Supersede", len(applied))
	}
}

// TestDecideLinksCarryTheSuggestionAndSources checks that an agent's suggestion starts the note of
// the matching verb only, that only a valid directive code reaches data-sources, and that a decided
// learning's suggestion is not used.
func TestDecideLinksCarryTheSuggestionAndSources(t *testing.T) {
	by := int64(12)
	l := core.Learning{
		ID: 3, Status: core.LearningProposed, SourceOf: []string{"D-0001", "bad code"},
		Recommendation: &core.Recommendation{Verdict: core.SuggestSupersede, Reason: "Newer one exists.", SupersededBy: &by},
	}
	for _, link := range decideLinksOf(l, "/ui/learnings") {
		if link.Sources != "D-0001" {
			t.Errorf("%s: sources %q, want only the valid code", link.Verb, link.Sources)
		}
		if link.Status == "superseded" {
			if link.Note != "Newer one exists." || link.SupersededBy != "12" {
				t.Errorf("supersede link = %+v, want the suggestion's note and id", link)
			}
		} else if link.Note != "" || link.SupersededBy != "" {
			t.Errorf("%s carries the suggestion of another decision: %+v", link.Verb, link)
		}
	}
	l.Status = core.LearningAccepted
	for _, link := range decideLinksOf(l, "") {
		if link.Note != "" {
			t.Errorf("a decided learning's %s link carries a suggested note", link.Verb)
		}
	}
}

// TestReturnTargetAcceptsOnlyLocalLearningLists checks the from value (#321): the two list paths with
// an optional query pass, written again in the one form; everything else gives "", so a decision
// can never redirect off the site or to another page.
func TestReturnTargetAcceptsOnlyLocalLearningLists(t *testing.T) {
	for _, c := range []struct{ raw, want string }{
		{"/ui/learnings", "/ui/learnings"},
		{"/ui/learnings?page=2&kind=finding", "/ui/learnings?kind=finding&page=2"},
		{"/ui/p/acme-api/learnings", "/ui/p/acme-api/learnings"},
		{"/ui/p/acme-api/learnings?status=deferred", "/ui/p/acme-api/learnings?status=deferred"},
		{"/ui/learnings?", "/ui/learnings"},
		{"/ui/learnings?category=a%0d%0aSet-Cookie:x", "/ui/learnings?category=a%0D%0ASet-Cookie%3Ax"},
	} {
		if got := returnTarget(c.raw); got != c.want {
			t.Errorf("returnTarget(%q) = %q, want %q", c.raw, got, c.want)
		}
	}
	for _, raw := range []string{
		"", "learning", "https://evil.example/ui/learnings", "//evil.example/ui/learnings", "/\\evil.example",
		"http://localhost/ui/learnings", "/ui/learnings/7", "/ui/learningsx", "/ui/learnings#x",
		"/ui/learnings\n/x", "/ui/learnings x", "/ui/p/Not Valid/learnings", "/ui/p/a/b/learnings",
		"/ui/p//learnings", "/ui/p/acme-api/tasks", "/ui/directives", "ui/learnings", "/ui/learnings?a=%zz",
		"/ui/learnings\\..\\x", "javascript:alert(1)",
	} {
		if got := returnTarget(raw); got != "" {
			t.Errorf("returnTarget(%q) = %q, want it refused", raw, got)
		}
	}
}

// TestPreselectIgnoresWhatTheFormDoesNotOffer checks ?decide= (#321): a decision the form offers
// is chosen and clears a note that was for another decision, one it does not offer is ignored.
func TestPreselectIgnoresWhatTheFormDoesNotOffer(t *testing.T) {
	d := &decideForm{Status: "deferred", Note: "Wait.", Suggested: true}
	preselect(d, "rejected")
	if d.Status != "rejected" || d.Note != "" || d.Suggested {
		t.Errorf("a different choice = %+v, want rejected with no suggested note", d)
	}
	d = &decideForm{Status: "deferred", Note: "Wait.", Suggested: true}
	preselect(d, "deferred")
	if d.Status != "deferred" || d.Note != "Wait." || !d.Suggested {
		t.Errorf("the suggested choice = %+v, want the suggestion kept", d)
	}
	for _, bad := range []string{"", "applied", "retired", "ACCEPTED", "accepted ", "<script>", "proposed"} {
		d = &decideForm{Note: "n"}
		preselect(d, bad)
		if d.Status != "" || d.Note != "n" {
			t.Errorf("preselect(%q) changed the form: %+v", bad, d)
		}
	}
	d = &decideForm{NoDefer: true}
	preselect(d, "deferred")
	if d.Status != "" {
		t.Error("a form with no Defer preselected deferred")
	}
}

// decideListPage is an operator's list of one proposed learning with its verbs and dialog.
func decideListPage() learningsPage {
	return learningsPage{
		AllProjects: true, Operator: true, FormAction: "/ui/learnings", Dialog: newDecideDialog("tok"),
		Learnings: []learningRow{{
			ID: 7, Kind: "finding", Title: "A title", Status: "proposed", PageHref: "/ui/learnings/7",
			Verbs: decideLinksOf(core.Learning{ID: 7, Status: core.LearningProposed}, "/ui/learnings?page=2"),
		}},
	}
}

// TestLearningsListDrawsLinksAndOneDialogForAnOperator checks the list template (#321): each verb a
// link with its address and data attributes, the dialog once with its fields and csrf, and no
// inline script or handler; a viewer's page has no verb, no dialog and no csrf field.
func TestLearningsListDrawsLinksAndOneDialogForAnOperator(t *testing.T) {
	op := renderPage(t, "learnings", view{Title: "Learnings", Nav: &navView{CSRF: "tok", Operator: true}, Page: decideListPage()})
	for _, c := range []struct {
		want string
		n    int
	}{
		{`<dialog class="decide-dialog" id="decide-dialog"`, 1},
		{`<input type="hidden" name="csrf" value="tok">`, 1},
		{`<a class="button quiet decide-link"`, 4},
		{`>Accept</a>`, 1},
		{`>Reject</a>`, 1},
		{`>Defer</a>`, 1},
		{`>Supersede</a>`, 1},
		{`href="/ui/learnings/7?decide=rejected&amp;from=%2Fui%2Flearnings%3Fpage%3D2#decide"`, 1},
		{`data-decide="deferred" data-id="7" data-action="/ui/learnings/7/decide" data-from="/ui/learnings?page=2" data-current="proposed"`, 1},
		{`<button type="submit">Record decision</button>`, 1},
		{`<button type="button" class="quiet" data-cancel>Cancel</button>`, 1},
		{`<label data-for="superseded" hidden>`, 1},
		{`<label data-for="deferred" hidden>`, 1},
		{`<textarea name="note" rows="3" required></textarea>`, 1},
		{`<input type="date" name="until" value="` + decideListPage().Dialog.Until, 1},
	} {
		if got := strings.Count(op, c.want); got != c.n {
			t.Errorf("operator's list: %s: %d, want %d", c.want, got, c.n)
		}
	}
	if strings.Contains(op, "is a source of directive") {
		t.Error("the dialog carries the source warning text before any link asked for it")
	}

	viewerPage := decideListPage()
	viewerPage.Operator, viewerPage.Dialog = false, nil
	viewerPage.Learnings[0].Verbs = nil
	viewer := renderPage(t, "learnings", view{Title: "Learnings", Nav: &navView{}, Page: viewerPage})
	for _, bad := range []string{"<dialog", "decide-link", `name="csrf"`, `method="post"`} {
		if strings.Contains(viewer, bad) {
			t.Errorf("a viewer's list carries %q", bad)
		}
	}
}

// TestDecideLinksEscapeWhatIsTyped checks that a suggestion's note and a directive code, which are
// text a person or agent wrote, reach the data attributes escaped, and the dialog has no way to
// carry markup.
func TestDecideLinksEscapeWhatIsTyped(t *testing.T) {
	page := decideListPage()
	page.Learnings[0].Verbs = decideLinksOf(core.Learning{
		ID: 7, Status: core.LearningProposed,
		Recommendation: &core.Recommendation{Verdict: core.SuggestReject, Reason: `"><script>alert(1)</script>`},
	}, "/ui/learnings")
	body := renderPage(t, "learnings", view{Title: "Learnings", Nav: &navView{CSRF: "tok", Operator: true}, Page: page})
	if strings.Contains(body, "<script>alert") || strings.Contains(body, `data-note=""><`) {
		t.Error("a suggested note reached an attribute unescaped")
	}
	if !strings.Contains(body, `data-note="&#34;&gt;&lt;script&gt;alert(1)&lt;/script&gt;"`) {
		t.Errorf("the note is not in data-note escaped:\n%s", body)
	}
}

// TestLearningPageHelpDescribesBackfilledRows checks the exact help sentence (#321, review item W-a):
// a decision recorded before history was kept shows the latest decision and, where a directive
// applied it, that directive's, so the old sentence, which said only one, is gone.
func TestLearningPageHelpDescribesBackfilledRows(t *testing.T) {
	body := renderPage(t, "learning", view{Title: "Learning 4", Nav: &navView{}, Page: learningViewPage()})
	const want = "Decisions recorded before history was kept show only the latest decision made then, and the directive that applied it."
	if !strings.Contains(body, want) {
		t.Errorf("the help lacks %q", want)
	}
	if strings.Contains(body, "shows only the latest one made then") {
		t.Error("the help still carries the old sentence")
	}
}

// TestLearningPageDrawsVerbsAndOneDialog checks the learning's own page (#321): an operator has the
// verbs and one dialog, a learning that is a source of a directive has its code on each link, a
// failed decision keeps the list it came from in the form's from field, and a viewer has none of it.
func TestLearningPageDrawsVerbsAndOneDialog(t *testing.T) {
	page := learningViewPage()
	page.Operator = true
	page.Sources = []directiveLink{{Code: "D-0003", Href: "/ui/directives#d-D-0003"}}
	page.Learning.Verbs = decideLinksOf(core.Learning{ID: 4, Status: core.LearningAccepted, SourceOf: []string{"D-0003"}}, "/ui/learnings?status=accepted")
	page.Dialog = newDecideDialog("tok")
	page.Decide = &decideForm{ID: 4, Action: "/ui/learnings/4/decide", CSRF: "tok", FromPage: true, Return: "/ui/learnings?status=accepted", Redecision: true, NoDefer: true}
	body := renderPage(t, "learning", view{Title: "Learning 4", Nav: &navView{CSRF: "tok", Operator: true}, Page: page})
	for _, c := range []struct {
		want string
		n    int
	}{
		{`<dialog class="decide-dialog"`, 1},
		{`data-sources="D-0003"`, 2},
		{`<input type="hidden" name="from" value="/ui/learnings?status=accepted">`, 1},
		{`<input type="hidden" name="from" value="learning">`, 0},
		{`data-decide="deferred"`, 0},
	} {
		if got := strings.Count(body, c.want); got != c.n {
			t.Errorf("operator's page: %s: %d, want %d", c.want, got, c.n)
		}
	}
	if strings.Index(body, "<dialog") < strings.Index(body, `<form method="post" action="/ui/learnings/4/decide"`) {
		t.Error("the dialog comes before the page's own form")
	}

	viewer := renderPage(t, "learning", view{Title: "Learning 4", Nav: &navView{}, Page: learningViewPage()})
	for _, bad := range []string{"<dialog", "decide-link", `name="csrf"`} {
		if strings.Contains(viewer, bad) {
			t.Errorf("a viewer's learning page carries %q", bad)
		}
	}
}

// TestAppScriptHasTheDecisionDialog checks app.js for the parts the design asks for (#321). The
// repository has no JavaScript test runner and D40 adds no toolchain, so these are checks of the
// source, as the script tests of this package already are. The dialog's markup and fields are
// checked on the rendered template above.
func TestAppScriptHasTheDecisionDialog(t *testing.T) {
	b, err := fs.ReadFile(staticFiles, "static/app.js")
	if err != nil {
		t.Fatal(err)
	}
	src := string(b)
	for _, want := range []string{
		`getElementById("decide-dialog")`, `typeof HTMLDialogElement`, `.showModal()`, `a.decide-link`,
		`"data-action"`, `"data-from"`, `"data-current"`, `"data-sources"`, `"data-note"`, `"data-superseded-by"`,
		`[data-for="' + pair[0] + '"]`, `.disabled = !on`, `decisionOpener.focus()`, `"close"`,
		`This learning is a source of directive `,
	} {
		if !strings.Contains(src, want) {
			t.Errorf("app.js lacks %q", want)
		}
	}
}
