package ui

import (
	"strings"
	"testing"
	"time"

	"github.com/djm56/cairnbook/internal/core"
)

// The label on a suggestion written by the reserved agent ai-review (PLAN M6.8 item 6 cut (f)): the list and the
// learning's own page both draw it, a suggestion of any other agent has none, and the agent's name and reason are
// still escaped. The recommendation row stores no model, so no model is shown (see suggestionView).

// suggestionFrom is the view of a proposed learning's newest suggestion, written by agent.
func suggestionFrom(agent, reason string) *suggestionView {
	return suggestionOf(core.Learning{
		ID: 7, Project: "acme-api", Status: core.LearningProposed,
		Recommendation: &core.Recommendation{
			Verdict: core.SuggestAccept, Reason: reason, Agent: agent, At: time.Date(2026, 12, 30, 3, 0, 0, 0, time.UTC),
		},
	})
}

// TestAIReviewSuggestionIsLabelledOnTheListAndThePage: ai-review's suggestion carries the label in the list and
// on the learning's page, once each; another agent's has none, and an agent whose name only holds the reserved
// one is not taken for it.
func TestAIReviewSuggestionIsLabelledOnTheListAndThePage(t *testing.T) {
	const label = `<span class="pill pill-kind">AI review</span>`
	for _, c := range []struct {
		agent string
		want  int
	}{{core.ReviewAgent, 1}, {"claude-main", 0}, {"ai-review-bot", 0}, {"<ai-review>", 0}} {
		list := decideListPage()
		list.Learnings[0].Suggestion = suggestionFrom(c.agent, "A reason.")
		page := learningViewPage()
		page.Learning.Suggestion = suggestionFrom(c.agent, "A reason.")
		for name, body := range map[string]string{
			"list":          renderPage(t, "learnings", view{Title: "Learnings", Nav: &navView{}, Page: list}),
			"learning page": renderPage(t, "learning", view{Title: "Learning 4", Nav: &navView{}, Page: page}),
		} {
			if got := strings.Count(body, label); got != c.want {
				t.Errorf("agent %q on the %s: the label appears %d times, want %d", c.agent, name, got, c.want)
			}
			if !strings.Contains(body, "suggests accept") {
				t.Errorf("agent %q on the %s: the suggestion itself is missing", c.agent, name)
			}
		}
	}
}

// TestAIReviewSuggestionTextIsStillEscaped: the reason of a labelled suggestion and the name of an agent are drawn
// as text.
func TestAIReviewSuggestionTextIsStillEscaped(t *testing.T) {
	page := learningViewPage()
	page.Learning.Suggestion = suggestionFrom(core.ReviewAgent, `<script>alert(1)</script>`)
	body := renderPage(t, "learning", view{Title: "Learning 4", Nav: &navView{}, Page: page})
	if strings.Contains(body, "<script>alert") || !strings.Contains(body, "&lt;script&gt;alert(1)&lt;/script&gt;") {
		t.Error("the reason of a labelled suggestion was not escaped")
	}
}
