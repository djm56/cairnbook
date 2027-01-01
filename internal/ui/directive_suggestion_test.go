package ui

import (
	"strings"
	"testing"
	"time"

	"github.com/djm56/cairnbook/internal/core"
)

// The AI review's suggestion on a directive, as the Directives list and the directive page show it (M6.8 item 7):
// a read-only aside with no form or button, the same for an operator and a viewer.

// suggestedBrowsed is a browsed directive whose newest suggestion is a merge of it into D-0001, from the AI review.
func suggestedBrowsed(reason string) core.BrowsedDirective {
	review := time.Date(2027, 3, 1, 0, 0, 0, 0, time.UTC)
	return core.BrowsedDirective{
		Directive: core.Directive{
			Code: "D-0002", Scope: core.ScopeGlobal, Title: "Second rule", Rule: "Rule two.", Status: core.DirectiveActive,
			ReviewBy: &review, RatifiedAt: review, RatifiedBy: "ops",
		},
		Recommendation: &core.DirectiveRecommendation{
			Verdict: core.SuggestMerge, MergeInto: "D-0001", Reason: reason, Cites: core.Cites{Directives: []string{"D-0001", "x"}},
			Agent: core.ReviewAgent, Model: "a-model", At: time.Date(2027, 1, 2, 9, 30, 0, 0, time.UTC),
		},
	}
}

// TestDirectiveRowOfCarriesTheSuggestion: the row holds the verdict, the merge target as a link, the cites (a link
// only for a well-formed code), the model, the time and the AI review flag; a directive with none has none, and a
// suggestion of another agent is not labelled as the AI review's.
func TestDirectiveRowOfCarriesTheSuggestion(t *testing.T) {
	row := directiveRowOf(suggestedBrowsed("says the same"))
	s := row.Suggestion
	if s == nil || s.Verdict != "merge" || s.MergeInto != "D-0001" || s.MergeHref != "/ui/directives/D-0001" || s.Reason != "says the same" ||
		s.Agent != core.ReviewAgent || s.Model != "a-model" || !s.AIReview || !strings.HasPrefix(s.At, "2027-01-02") {
		t.Fatalf("suggestion = %+v", s)
	}
	if len(s.Cites) != 2 || s.Cites[0].Href != "/ui/directives/D-0001" || s.Cites[1].Href != "" {
		t.Errorf("cites = %+v, want a link for D-0001 and none for x", s.Cites)
	}
	if none := directiveRowOf(core.BrowsedDirective{Directive: core.Directive{Code: "D-0003"}}); none.Suggestion != nil {
		t.Errorf("a directive with no suggestion has %+v", none.Suggestion)
	}
	other := suggestedBrowsed("r")
	other.Recommendation.Agent = "someone"
	if got := directiveRowOf(other).Suggestion; got == nil || got.AIReview {
		t.Errorf("another agent's suggestion = %+v, want it shown and not labelled as the AI review's", got)
	}
	odd := suggestedBrowsed("r")
	odd.Recommendation.MergeInto = "not a code"
	if got := directiveRowOf(odd).Suggestion; got.MergeHref != "" {
		t.Errorf("a merge target that is not a code has the link %q", got.MergeHref)
	}
}

// TestDirectivePageShowsTheSuggestionAsAReadOnlyAside: the page draws the aside with the verdict pill, the AI review
// pill, the merge target as a link, the reason, the cites, the model and the time; an operator's page has exactly the
// forms it had (reaffirm and retire) and none in the aside; a viewer's page has the aside and no form.
func TestDirectivePageShowsTheSuggestionAsAReadOnlyAside(t *testing.T) {
	row := directiveRowOf(suggestedBrowsed("says the same"))
	op := row
	op.Actions, op.CSRF, op.ReaffirmBy = true, "tok", "2027-03-01"
	opBody := renderPage(t, "directive", view{Title: "Directive D-0002", Nav: &navView{CSRF: "tok", Operator: true}, Page: directivePage{Directive: op}})
	viewerBody := renderPage(t, "directive", view{Title: "Directive D-0002", Nav: &navView{}, Page: directivePage{Directive: row}})

	for label, body := range map[string]string{"operator's page": opBody, "viewer's page": viewerBody} {
		checkCounts(t, label, body, []countCase{
			{`<aside class="suggestion" aria-label="Suggestion on this directive">`, 1},
			{`<span class="pill pill-suggest-merge">suggests merge</span> <span class="pill pill-kind">AI review</span> into <a class="id" href="/ui/directives/D-0001">D-0001</a>`, 1},
			{`<span class="id">a-model</span>`, 1},
			{`<span class="id">ai-review</span>`, 1},
			{`<div class="pre">says the same</div>`, 1},
			{`<p class="cites">Cites <a class="id" href="/ui/directives/D-0001">D-0001</a>, <span class="id">x</span></p>`, 1},
		})
		aside := body[strings.Index(body, "<aside"):strings.Index(body, "</aside>")]
		for _, bad := range []string{"<form", "<button", "<input", `type="submit"`, "csrf"} {
			if strings.Contains(aside, bad) {
				t.Errorf("%s: the aside holds %q", label, bad)
			}
		}
	}
	checkCounts(t, "operator's page", opBody, []countCase{
		{`action="/ui/directives/D-0002/reaffirm"`, 1}, {`action="/ui/directives/D-0002/retire"`, 1}, {`name="from"`, 2},
	})
	for _, bad := range []string{"<form", `name="csrf"`, ">Reaffirm<", ">Retire<"} {
		if strings.Contains(viewerBody, bad) {
			t.Errorf("a viewer's page carries %q", bad)
		}
	}
}

// TestDirectivesListShowsTheSuggestionInTheRowAndItsDialog: each row of a directive with a suggestion carries a pill, and
// its template, the dialog's copy, carries the aside, once; a directive with none has neither. A viewer's list holds no
// form.
func TestDirectivesListShowsTheSuggestionInTheRowAndItsDialog(t *testing.T) {
	rows := []directiveRow{directiveRowOf(suggestedBrowsed("says the same")), directiveFixtureRows()[0]}
	rows[1].Actions, rows[1].CSRF = false, ""
	for _, operator := range []bool{true, false} {
		body := renderDirectivesPage(t, operator, directivesPage{Operator: operator, Directives: rows})
		checkCounts(t, "list", body, []countCase{
			{`<aside class="suggestion"`, 1},
			{`<span class="muted">AI review suggests</span> <span class="pill pill-suggest-merge" title="The AI review suggests this. Open the directive to read why.">merge</span>`, 1},
			{`<div class="pre">says the same</div>`, 1},
		})
		if !operator && strings.Contains(body, `method="post"`) {
			t.Error("a viewer's list holds a form")
		}
	}
}

// TestDirectiveSuggestionEscapesTheReason: the reason is model text, so markup in it is shown as text, and a directive
// with no suggestion draws no aside and no pill.
func TestDirectiveSuggestionEscapesTheReason(t *testing.T) {
	row := directiveRowOf(suggestedBrowsed(`<script>alert(1)</script> & "more"`))
	body := renderPage(t, "directive", view{Title: "Directive D-0002", Nav: &navView{}, Page: directivePage{Directive: row}})
	if strings.Contains(body, "<script>alert(1)") || !strings.Contains(body, "&lt;script&gt;alert(1)&lt;/script&gt; &amp; &#34;more&#34;") {
		t.Errorf("the reason reached the page unescaped or changed: %s", body)
	}
	plain := renderPage(t, "directive", view{Title: "Directive D-0001", Nav: &navView{}, Page: directivePage{Directive: directiveFixtureRows()[0]}})
	if strings.Contains(plain, "<aside") || strings.Contains(plain, "suggests") {
		t.Error("a directive with no suggestion draws an aside or a pill")
	}
}
