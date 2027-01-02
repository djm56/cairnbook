package ui

import (
	"net/http"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/djm56/cairnbook/internal/core"
)

// The AI review's run history page and the label on its suggestions (PLAN M6.8 item 6 cut (f)), over the fake
// admin calls. The refusal of a key session and of another role on the page's route is walked by
// TestEveryAdminRouteIsForAnAdminSessionOnly, which reads the route table, and over the real server by
// TestAdminRoutesAreForAnAdminSessionOverTheRealServer; the real core is checked in internal/core.

// reviewRunsFixture is a page of three runs: a finished priced run that stopped at the token limit, a failed
// run with no price, and one still running.
func reviewRunsFixture() *core.ReviewRunPage {
	start := time.Date(2026, 12, 30, 3, 0, 0, 0, time.UTC)
	end := start.Add(95 * time.Second)
	took := 95 * time.Second
	return &core.ReviewRunPage{
		Page: 1, PerPage: core.ReviewRunsPerPage, Total: 3,
		Runs: []core.ReviewRunInfo{
			{ID: 3, StartedAt: start.Add(48 * time.Hour), Result: "running"},
			{ID: 2, StartedAt: start.Add(24 * time.Hour), FinishedAt: &end, Duration: &took, Result: "error", Learnings: 4, DirectivesSent: 1, InputTokens: 50, OutputTokens: 7},
			{
				ID: 1, StartedAt: start, FinishedAt: &end, Duration: &took, Result: "ok", Stopped: "token_limit",
				Learnings: 9, Suggestions: 7, RefusedReplies: 1, Missing: 1, WriteErrors: 2, ReadErrors: 3,
				ProposalsWritten: 2, ProposalErrors: 1,
				DirectiveCalls: 2, DirectivesSent: 3, DirectiveSuggestions: 2, DirectiveWriteErrors: 1, DirectivesMissing: 2,
				InputTokens: 1200, OutputTokens: 340, Priced: true, CostNano: 12_345_000,
			},
		},
	}
}

// TestReviewRunsPageShowsCountsAndNoText: the page lists each run with its times, outcome, counts, tokens and
// cost; a priced run shows its cost in dollars, an unpriced one "none"; a stop word shows as words; the card
// of the AI review links to the page and another add-on's card does not. A run that wrote directive proposals
// shows them after its suggestions ("7 + 2 proposals") and counts the proposals core refused in Failed; a run
// with none shows the suggestions alone. The directive review's figures are shown beside the learning ones and
// never added into them: "9 + 3 directives" sent, "7 + 2 directive suggestions" written, and the directive
// suggestions core refused to write, and the directives a valid reply left out, in Failed.
func TestReviewRunsPageShowsCountsAndNoText(t *testing.T) {
	hr, fa := adminHarness(t)
	admin := adminSession(hr)
	fa.reviewRuns = reviewRunsFixture()
	rec := hr.do(http.MethodGet, pathAdminReviewRuns, "", admin, nil)
	b := rec.body.String()
	if rec.status() != http.StatusOK {
		t.Fatalf("status %d", rec.status())
	}
	for _, want := range []string{
		"<h1>AI review runs</h1>", `<a href="/ui/admin/addons" aria-current="page">Add-ons</a>`, "3 runs",
		"2026-12-30", "1m35s", `<span class="pill pill-on">completed</span>`, "stopped at the tokens-per-run limit",
		`data-label="Learnings sent">9<span class="muted"> + 3 directives</span><`, `data-label="Learnings sent">4<span class="muted"> + 1 directive</span><`,
		`data-label="Suggestions written">7<span class="muted"> + 2 directive suggestions</span><span class="muted"> + 2 proposals</span><`, `data-label="Suggestions written">0<`, `data-label="Refused replies">1<`,
		`data-label="Other failures">10<`, "1200 in, 340 out", "$0.0123", `<span class="pill pill-blocked">failed</span>`,
		`data-label="Cost">none<`, `<span class="pill pill-off">running</span>`,
	} {
		if !strings.Contains(b, want) {
			t.Errorf("the page lacks %q", want)
		}
	}
	if len(fa.reviewRunReqs) != 1 || fa.reviewRunReqs[0].Page != 1 {
		t.Errorf("core was asked for %+v, want page 1", fa.reviewRunReqs)
	}

	fa.addonList = &core.AddonListResult{Addons: []core.AddonInfo{reviewAddon(true, true, core.KeySet, "1234"), {Key: "plain", Name: "Plain add-on"}}}
	if b := hr.do(http.MethodGet, pathAdminAddons, "", admin, nil).body.String(); strings.Count(b, `href="/ui/admin/ai-review/runs"`) != 1 {
		t.Error("the AI review's card does not link to the run history exactly once, or another card does")
	}
}

// TestReviewRunsPageShowsDirectiveReviewNotReached: a run that a limit stopped in its learning calls shows "+ no
// directive review" in its Sent cell, in a .muted span; a run that reached the directive review does not.
func TestReviewRunsPageShowsDirectiveReviewNotReached(t *testing.T) {
	hr, fa := adminHarness(t)
	start := time.Date(2026, 12, 30, 3, 0, 0, 0, time.UTC)
	fa.reviewRuns = &core.ReviewRunPage{Page: 1, PerPage: core.ReviewRunsPerPage, Total: 2, Runs: []core.ReviewRunInfo{
		{ID: 2, StartedAt: start.Add(time.Hour), Result: "ok", Stopped: "token_limit", Learnings: 3, DirectiveCallsNotReached: 1},
		{ID: 1, StartedAt: start, Result: "ok", Learnings: 3, DirectivesSent: 1},
	}}
	b := hr.do(http.MethodGet, pathAdminReviewRuns, "", adminSession(hr), nil).body.String()
	if !strings.Contains(b, `data-label="Learnings sent">3<span class="muted"> + no directive review</span><`) {
		t.Error("the run that never reached the directive review does not say so")
	}
	if strings.Count(b, "+ no directive review</span>") != 1 {
		t.Error("the note is shown for a run that reached the directive review, or more than once")
	}
}

// TestReviewRunsPageKeepsNumberCellsToFigures: a td.num cell is one line (td.num is nowrap), so any words in it must
// sit in a .muted span, which is allowed to wrap; outside the spans the cell holds only its figure. Without this a
// long "+ n directive suggestions + n proposals" would overflow the cell at 320 px.
func TestReviewRunsPageKeepsNumberCellsToFigures(t *testing.T) {
	hr, fa := adminHarness(t)
	fa.reviewRuns = reviewRunsFixture()
	b := hr.do(http.MethodGet, pathAdminReviewRuns, "", adminSession(hr), nil).body.String()
	cells := regexp.MustCompile(`<td class="num"[^>]*>(.*?)</td>`).FindAllStringSubmatch(b, -1)
	if len(cells) == 0 {
		t.Fatal("the page has no td.num cell; the test reads nothing")
	}
	spans := regexp.MustCompile(`<span class="muted">[^<]*</span>`)
	sawWords := false
	for _, c := range cells {
		if spans.MatchString(c[1]) {
			sawWords = true
		}
		if rest := spans.ReplaceAllString(c[1], ""); strings.Trim(rest, "0123456789") != "" {
			t.Errorf("a td.num cell holds text outside a .muted span: %q", c[1])
		}
	}
	if !sawWords {
		t.Error("no td.num cell holds a .muted note; the fixture no longer shows the directive and proposal text")
	}
}

// TestReviewRunsPageWordsAreFixed: a result or a stop word this build does not know is shown as a fixed word
// and never as the stored text, so nothing odd in a row reaches the page.
func TestReviewRunsPageWordsAreFixed(t *testing.T) {
	hr, fa := adminHarness(t)
	admin := adminSession(hr)
	fa.reviewRuns = &core.ReviewRunPage{Page: 1, PerPage: core.ReviewRunsPerPage, Total: 1, Runs: []core.ReviewRunInfo{
		{ID: 1, StartedAt: time.Date(2026, 12, 30, 3, 0, 0, 0, time.UTC), Result: "<script>x</script>", Stopped: "<b>made up</b>"},
	}}
	b := hr.do(http.MethodGet, pathAdminReviewRuns, "", admin, nil).body.String()
	if strings.Contains(b, "script>x") || strings.Contains(b, "made up") || !strings.Contains(b, `pill-off">unknown<`) {
		t.Errorf("a stored word reached the page, or the fixed word is missing")
	}
}

// TestReviewStopTextCoversEveryStopWord: every word core lets through as a stop word has a sentence on the page,
// and the page has no sentence for a word core would drop. Without this, a word known to core and missing here
// would show a run that stopped with no reason.
func TestReviewStopTextCoversEveryStopWord(t *testing.T) {
	words := core.ReviewStopWords()
	for _, w := range words {
		if reviewStopText[w] == "" {
			t.Errorf("core reads the stop word %q and reviewStopText has no sentence for it", w)
		}
	}
	if len(reviewStopText) != len(words) {
		t.Errorf("reviewStopText has %d sentences and core reads %d stop words; the two lists must match", len(reviewStopText), len(words))
	}
}

// TestReviewRunsPageEmptyPagedAndBadPage: with no run the page says so; with more runs than a page it has a
// pager that keeps the address plain; a page past the end offers a way back; a page that is not a whole number
// from 1 up is 400 and core is not asked; a failure of core is its own kind of answer.
func TestReviewRunsPageEmptyPagedAndBadPage(t *testing.T) {
	hr, fa := adminHarness(t)
	admin := adminSession(hr)
	if b := hr.do(http.MethodGet, pathAdminReviewRuns, "", admin, nil).body.String(); !strings.Contains(b, "The AI review has not run yet.") {
		t.Error("an empty history does not say so")
	}

	fa.reviewRuns = &core.ReviewRunPage{Page: 2, PerPage: core.ReviewRunsPerPage, Total: 45, Runs: reviewRunsFixture().Runs[:1]}
	b := hr.do(http.MethodGet, pathAdminReviewRuns+"?page=2", "", admin, nil).body.String()
	for _, want := range []string{"45 runs", `href="/ui/admin/ai-review/runs"`, `href="/ui/admin/ai-review/runs?page=3"`} {
		if !strings.Contains(b, want) {
			t.Errorf("page 2 of 3 lacks %q", want)
		}
	}
	if got := fa.reviewRunReqs[len(fa.reviewRunReqs)-1].Page; got != 2 {
		t.Errorf("core was asked for page %d, want 2", got)
	}

	fa.reviewRuns = &core.ReviewRunPage{Page: 9, PerPage: core.ReviewRunsPerPage, Total: 45}
	if b := hr.do(http.MethodGet, pathAdminReviewRuns+"?page=9", "", admin, nil).body.String(); !strings.Contains(b, "There is no page 9.") || !strings.Contains(b, "Go to page 1") {
		t.Error("a page past the end does not say so or offer page 1")
	}

	asked := len(fa.reviewRunReqs)
	for _, q := range []string{"?page=0", "?page=-1", "?page=x", "?page=100001"} {
		if rec := hr.do(http.MethodGet, pathAdminReviewRuns+q, "", admin, nil); rec.status() != http.StatusBadRequest || !strings.Contains(rec.body.String(), msgBadPage) {
			t.Errorf("%s: status %d, want 400", q, rec.status())
		}
	}
	if len(fa.reviewRunReqs) != asked {
		t.Error("a bad page number reached core")
	}

	fa.reviewRuns, fa.reviewRunsErr = nil, core.AdminOnly("no")
	if rec := hr.do(http.MethodGet, pathAdminReviewRuns, "", admin, nil); rec.status() != http.StatusForbidden || !strings.Contains(rec.body.String(), msgAdminOnly) {
		t.Errorf("an admin_only answer from core: status %d, want 403", rec.status())
	}
}
