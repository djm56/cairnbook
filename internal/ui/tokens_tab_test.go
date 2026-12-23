package ui

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/djm56/cairnbook/internal/core"
)

// tokensTaskID is the task the handler tests read.
const tokensTaskID = "task-20261205-01"

// tokenService is a core with one project and one task, and a usage summary for each group_by of the
// tokens tab. It records every usage_summary request.
type tokenService struct {
	stubService
	byStep, byModel *core.UsageSummary
	// failOn, when set to "step" or "model", makes the read grouped that way fail.
	failOn string
	reqs   []core.UsageSummaryRequest
}

// ProjectList answers with the one project.
func (tokenService) ProjectList(context.Context, core.ProjectListRequest) (*core.ProjectList, error) {
	return &core.ProjectList{Projects: []core.Project{{Name: "acme-api"}}}, nil
}

// TaskGet answers with one open task.
func (tokenService) TaskGet(context.Context, core.TaskGetRequest) (*core.TaskDetail, error) {
	return &core.TaskDetail{Task: core.Task{
		ID: tokensTaskID, Project: "acme-api", Title: "A task", Status: core.TaskActive, Priority: core.PriorityHigh,
	}}, nil
}

// LearningList answers with no learning.
func (tokenService) LearningList(context.Context, core.LearningListRequest) (*core.LearningList, error) {
	return &core.LearningList{}, nil
}

// UsageSummary records the request and answers with the summary of its group_by, or fails when failOn
// names that group_by.
func (s *tokenService) UsageSummary(_ context.Context, req core.UsageSummaryRequest) (*core.UsageSummary, error) {
	s.reqs = append(s.reqs, req)
	group := req.GroupBy[0]
	if group == s.failOn {
		return nil, errors.New("boom at /secret/path")
	}
	if group == "step" {
		return s.byStep, nil
	}
	return s.byModel, nil
}

// i64p returns a pointer to n.
func i64p(n int64) *int64 { return &n }

// fixtureTaskSummaries is a task's usage: two steps and a row with no step, one priced model with a lock
// and one with no price. The totals carry 3 unpriced messages.
func fixtureTaskSummaries() (byStep, byModel *core.UsageSummary) {
	totals := core.UsageFigures{
		Messages: 13, InputTokens: 1230, OutputTokens: 3440, CacheReadTokens: 5600000,
		CacheWrite5mTokens: 7, CacheWrite1hTokens: 8, Cost: "412.318807500", UnpricedMessages: 3,
	}
	byStep = &core.UsageSummary{Currency: "USD", Total: 3, Totals: totals, Rows: []core.UsageSummaryRow{
		{StepID: i64p(11), StepNumber: i64p(1), StepTitle: strp("Plan <it>"), UsageFigures: core.UsageFigures{
			Messages: 4, InputTokens: 400, OutputTokens: 500, Cost: "0.000400000",
		}},
		{StepID: i64p(12), StepNumber: i64p(2), StepTitle: strp("Build"), UsageFigures: core.UsageFigures{
			Messages: 6, InputTokens: 800, OutputTokens: 2900, CacheReadTokens: 5600000, Cost: "412.318767500", UnpricedMessages: 1,
		}},
		{UsageFigures: core.UsageFigures{Messages: 3, InputTokens: 30, OutputTokens: 40, UnpricedMessages: 3}},
	}}
	lock := &core.LockedPrice{
		PriceID: 2, InputPrice: "5.00", OutputPrice: "25.00", CacheReadPrice: "0.50", CacheWrite5mPrice: "6.25",
		CacheWrite1hPrice: "10.00", LockedAt: time.Date(2026, 12, 10, 8, 30, 0, 0, time.UTC),
	}
	byModel = &core.UsageSummary{Currency: "USD", Total: 2, Totals: totals, Rows: []core.UsageSummaryRow{
		{Model: strp("claude-opus"), Price: lock, UsageFigures: core.UsageFigures{
			Messages: 10, InputTokens: 1200, OutputTokens: 3400, CacheReadTokens: 5600000,
			CacheWrite5mTokens: 7, CacheWrite1hTokens: 8, Cost: "412.318807500",
		}},
		{Model: strp("new-model<b>"), UsageFigures: core.UsageFigures{
			Messages: 3, InputTokens: 30, OutputTokens: 40, UnpricedMessages: 3,
		}},
	}}
	return byStep, byModel
}

// tokensSection renders the task page for a role over the two summaries and returns the tokens section.
func tokensSection(t *testing.T, byStep, byModel *core.UsageSummary, role string) string {
	t.Helper()
	page := closedTaskPage()
	page.Tokens = tokensTabOf(byStep, byModel, role == "operator")
	body := renderPage(t, "task", view{Title: "t", Nav: &navView{Name: "n", Role: role}, Page: page})
	checkD40(t, role+" task page", body)
	return sectionOf(t, body, "tokens")
}

// TestTokensTabShowsBothTablesWithTheirFigures checks the by-step table (number and title, the row for
// tokens with no step), the by-model table, every count, the costs, the total row and the total cost.
func TestTokensTabShowsBothTablesWithTheirFigures(t *testing.T) {
	byStep, byModel := fixtureTaskSummaries()
	sec := tokensSection(t, byStep, byModel, "viewer")
	for _, want := range []string{
		"<h3>By step</h3>", "<h3>By model</h3>", `<div class="fit wide"><table class="stack">`,
		// A figure's cell holds the line (td.num is nowrap); the label's cell is a plain id cell, so it wraps (D45).
		`<td class="num" data-label="Cache read">5,600,000</td>`, `<td class="id lead">1 · Plan &lt;it&gt;</td>`,
		"<th>Step</th>", "<th>Model</th>", "<th>Cache write 5m</th>",
		"1 · Plan &lt;it&gt;", "2 · Build", noStepLabel, "5,600,000", "1,200",
		"$0.0004", "$412.3188", "+ 1 with no price",
		"new-model&lt;b&gt;", "<strong>Total</strong>",
		`Total cost: <strong class="id">$412.3188</strong>`,
		"3 messages have no price, so the total cost counts only the priced ones.",
	} {
		if !strings.Contains(sec, want) {
			t.Errorf("the tokens section lacks %q", want)
		}
	}
	if strings.Contains(sec, "new-model<b>") || strings.Contains(sec, "Plan <it>") {
		t.Error("a name is not escaped")
	}
	if n := strings.Count(sec, `<table class="stack">`); n != 2 {
		t.Errorf("%d tables, want 2", n)
	}
	if strings.Contains(sec, "scroll") {
		t.Error("the tokens section holds a scroll wrapper (D45)")
	}
	// The row with no step has no price at all: it says so in place of a cost and shows no dollar sign.
	row := sec[strings.Index(sec, noStepLabel):]
	row = row[:strings.Index(row, "</tr>")]
	if !strings.Contains(row, "no price") || strings.Contains(row, "$") {
		t.Errorf("the unpriced row does not say no price in place of a cost: %s", row)
	}
}

// TestTokensTabShowsTheLockedPriceAndItsDate checks the by-model table's locked price (all five prices)
// and lock day, and "no price" for a model that is not locked.
func TestTokensTabShowsTheLockedPriceAndItsDate(t *testing.T) {
	byStep, byModel := fixtureTaskSummaries()
	sec := tokensSection(t, byStep, byModel, "operator")
	at := strings.Index(sec, "<h3>By model</h3>")
	models := sec[at:]
	for _, want := range []string{
		"Locked price, USD per million tokens", "Locked on",
		"input 5.00, output 25.00, cache read 0.50, cache write 5m 6.25, cache write 1h 10.00", ">2026-12-10<",
	} {
		if !strings.Contains(models, want) {
			t.Errorf("the by-model table lacks %q", want)
		}
	}
	unlocked := models[strings.Index(models, "new-model"):]
	unlocked = unlocked[:strings.Index(unlocked, "</tr>")]
	if !strings.Contains(unlocked, `data-label="Locked price">no price<`) || strings.Contains(unlocked, "2026-") {
		t.Errorf("an unlocked model's row does not say no price: %s", unlocked)
	}
	if strings.Contains(sec[:at], "Locked price") {
		t.Error("the by-step table shows a locked price")
	}
}

// TestTokensTabPriceLinkIsForAnOperatorOnly checks that an operator's "no price" links to the price page
// (the by-model one with the model filled in) and a viewer sees the words and no link.
func TestTokensTabPriceLinkIsForAnOperatorOnly(t *testing.T) {
	byStep, byModel := fixtureTaskSummaries()
	op := tokensSection(t, byStep, byModel, "operator")
	for _, want := range []string{
		`<a href="/ui/prices">no price</a>`, `<a href="/ui/prices?model=new-model%3Cb%3E#add-price">no price</a>`,
	} {
		if !strings.Contains(op, want) {
			t.Errorf("the operator's tab lacks %q", want)
		}
	}
	viewer := tokensSection(t, byStep, byModel, "viewer")
	if strings.Contains(viewer, "/ui/prices") || strings.Contains(viewer, "<a ") || strings.Contains(viewer, "<form") {
		t.Errorf("a viewer's tab links to the price page: %s", viewer)
	}
	if !strings.Contains(viewer, "no price") || !strings.Contains(viewer, "$412.3188") {
		t.Error("a viewer does not see tokens and cost")
	}
}

// TestTokensTabWithEveryMessagePricedHasNoUnpricedLine checks that the "messages have no price" line and
// the words "no price" are left out when every message had a price.
func TestTokensTabWithEveryMessagePricedHasNoUnpricedLine(t *testing.T) {
	byStep, byModel := fixtureTaskSummaries()
	byStep.Rows, byStep.Total = byStep.Rows[:1], 1
	byModel.Rows, byModel.Total = byModel.Rows[:1], 1
	byModel.Totals.UnpricedMessages = 0
	sec := tokensSection(t, byStep, byModel, "operator")
	if strings.Contains(sec, "have no price") || strings.Contains(sec, ">no price<") {
		t.Errorf("an all-priced tab talks of a missing price: %s", sec)
	}
	if !strings.Contains(sec, `Total cost: <strong class="id">$412.3188</strong>`) {
		t.Error("the total cost is missing")
	}
}

// TestTokensTabWithNoUsageSaysSo checks the one-line empty state and that no table is drawn.
func TestTokensTabWithNoUsageSaysSo(t *testing.T) {
	empty := &core.UsageSummary{Currency: "USD", Rows: []core.UsageSummaryRow{}}
	sec := tokensSection(t, empty, empty, "viewer")
	if !strings.Contains(sec, "No token usage was reported for this task.") || strings.Contains(sec, "<table") {
		t.Errorf("an empty tab is not a single line: %s", sec)
	}
}

// TestTokensTabSaysWhenATableIsCut checks the line that says a table holds fewer groups than there are,
// while the total row still counts every one.
func TestTokensTabSaysWhenATableIsCut(t *testing.T) {
	byStep, byModel := fixtureTaskSummaries()
	byStep.Total, byModel.Total = 250, 120
	sec := tokensSection(t, byStep, byModel, "viewer")
	for _, want := range []string{
		"The first 3 of 250 steps. The total row counts every step.",
		"The first 2 of 120 models. The total row counts every model.",
	} {
		if !strings.Contains(sec, want) {
			t.Errorf("the tab lacks %q", want)
		}
	}
}

// TestTokensTabIsTheSixthSectionOfTheLivePage checks the handler: the page carries the tokens section
// after close, and the two reads are for the task, grouped by step and by model, at the most a page may
// hold, with no day range.
func TestTokensTabIsTheSixthSectionOfTheLivePage(t *testing.T) {
	byStep, byModel := fixtureTaskSummaries()
	for _, operator := range []bool{false, true} {
		svc := &tokenService{byStep: byStep, byModel: byModel}
		hr := priceHarness(t, svc)
		key := hr.viewKey
		if operator {
			key = hr.opKey
		}
		rec := hr.do(http.MethodGet, "/ui/p/acme-api/tasks/"+tokensTaskID, "", hr.signIn(key, nil), nil)
		if rec.status() != http.StatusOK {
			t.Fatalf("status %d: %s", rec.status(), rec.body.String())
		}
		checkHeaders(t, "task page", rec, false)
		body := rec.body.String()
		checkD40(t, "task page", body)
		closeAt := strings.Index(body, `<section id="close"`)
		tokensAt := strings.Index(body, `<section id="tokens" class="tab-panel"`)
		if closeAt < 0 || tokensAt < closeAt {
			t.Errorf("the tokens section is not after close: close %d, tokens %d", closeAt, tokensAt)
		}
		if !strings.Contains(body, "$412.3188") || !strings.Contains(body, "2026-12-10") {
			t.Error("the page lacks the cost or the lock day")
		}
		if len(svc.reqs) != 2 {
			t.Fatalf("%d usage_summary reads, want 2", len(svc.reqs))
		}
		for i, group := range []string{"step", "model"} {
			got := svc.reqs[i]
			if got.TaskID != tokensTaskID || got.Project != "acme-api" || len(got.GroupBy) != 1 ||
				got.GroupBy[0] != group || got.Limit != 100 || got.From != "" || got.To != "" {
				t.Errorf("read %d is %+v, want task %s in project acme-api grouped by %s with limit 100 and no days", i, got, tokensTaskID, group)
			}
		}
		link := strings.Contains(sectionOf(t, body, "tokens"), `<a href="/ui/prices`)
		if link != operator {
			t.Errorf("operator %v: the price link is present: %v", operator, link)
		}
	}
}

// TestTokensTabFailedReadShowsOneLineAndTheRestStands checks that a failed usage read, whichever of the
// two fails, gives a one-line note without the cause and the rest of the task page still renders.
func TestTokensTabFailedReadShowsOneLineAndTheRestStands(t *testing.T) {
	byStep, byModel := fixtureTaskSummaries()
	for _, failOn := range []string{"step", "model"} {
		svc := &tokenService{byStep: byStep, byModel: byModel, failOn: failOn}
		hr := priceHarness(t, svc)
		rec := hr.do(http.MethodGet, "/ui/p/acme-api/tasks/"+tokensTaskID, "", hr.signIn(hr.viewKey, nil), nil)
		if rec.status() != http.StatusOK {
			t.Fatalf("%s: status %d: a failed token read took the page down", failOn, rec.status())
		}
		body := rec.body.String()
		if strings.Contains(body, "/secret/path") || !strings.Contains(body, "A task") {
			t.Errorf("%s: the page shows the cause or lost its other sections", failOn)
		}
		sec := sectionOf(t, body, "tokens")
		if !strings.Contains(sec, "could not be read") || strings.Contains(sec, "<table") {
			t.Errorf("%s: a failed read is not one line: %s", failOn, sec)
		}
	}
}
