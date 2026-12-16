package ui

import (
	"net/http"
	"strconv"

	"github.com/djm56/cairnbook/internal/auth"
	"github.com/djm56/cairnbook/internal/core"
)

// The task page's tokens tab (DESIGN §5.5, Token usage pages, M6.5 phase 8d): the task's usage by step
// and by model. It reads through core.Service's usage_summary and adds no store, core or API call.

// taskTokenLimit is the most groups each of the tab's two reads asks for: the most a page may hold
// (CONTRACT §1.3). A task with more steps or models than that shows the first ones and says so.
const taskTokenLimit = 100

// noStepLabel is the label of the row for tokens that are not tied to a step.
const noStepLabel = "(not tied to a step)"

// lockView is the price a task locked for a model, as the by-model table shows it: the five prices in
// US dollars for a million tokens, and the UTC day the lock was made.
type lockView struct {
	Input, Output, CacheRead, Write5m, Write1h string
	On                                         string
}

// tokenRow is one row of a tab table: the figures, the link a "no price" cost carries (set for an
// operator only), and, in the by-model table, the locked price, nil when the task has none.
type tokenRow struct {
	usageRow
	Href string
	Lock *lockView
}

// tokensTab is the data of the tab. Failed is set when either read failed, and the tab then says so and
// nothing else. HasUsage is set when the task has any usage; without it (the zero value) the tab says
// the task has none, so a page with no data is never drawn as tables of nothing. A table is cut when the task has more groups
// than a page holds, and says how many of how many it shows; the total row and the total cost are
// from the summary's totals, which count every group.
type tokensTab struct {
	Failed, HasUsage bool
	Steps, Models    []tokenRow
	Total            usageRow
	StepsCut         bool
	ModelsCut        bool
	StepsShown       int
	StepsGroups      int
	ModelsShown      int
	ModelsGroups     int
	// UnpricedText is how many messages had no price, "" when none lacked one.
	UnpricedText string
	// PricesHref is the link to the price page for an operator, "" for a viewer, who has no price form.
	PricesHref string
}

// tokensTab reads the usage of task id in project, once grouped by step and once by model, each in its
// own call. A failed read is logged and gives a tab that says so, since the rest of the task page does
// not depend on it. Only an operator gets links to the price page.
func (u *ui) tokensTab(r *http.Request, s signedIn, project, id string) tokensTab {
	ctx := readerCtx(r, s, project)
	// Project is set so the task is looked up inside the read transaction with its project checked, and
	// never through the any-project lookup that only recall may use.
	req := core.UsageSummaryRequest{TaskID: id, Project: project, Limit: taskTokenLimit}
	req.GroupBy = []string{"step"}
	bySteps, err := u.cfg.Service.UsageSummary(ctx, req)
	if err != nil {
		u.log.Error("task tokens failed", "cause", u.redacted(err))
		return tokensTab{Failed: true}
	}
	req.GroupBy = []string{"model"}
	byModel, err := u.cfg.Service.UsageSummary(ctx, req)
	if err != nil {
		u.log.Error("task tokens failed", "cause", u.redacted(err))
		return tokensTab{Failed: true}
	}
	return tokensTabOf(bySteps, byModel, s.Key.Scope == auth.ScopeOperator)
}

// tokensTabOf converts the two summaries to the tab. operator says whether to link a row with no price
// to the price page.
func tokensTabOf(bySteps, byModel *core.UsageSummary, operator bool) tokensTab {
	tab := tokensTab{}
	if byModel.Totals.Messages == 0 && bySteps.Totals.Messages == 0 {
		return tab
	}
	tab.HasUsage = true
	href := ""
	if operator {
		href = pathPrices
		tab.PricesHref = pathPrices
	}
	for _, row := range bySteps.Rows {
		label := noStepLabel
		if row.StepID != nil {
			label = "(removed step)"
			if row.StepNumber != nil {
				label = strconv.FormatInt(*row.StepNumber, 10)
				if row.StepTitle != nil {
					label += " · " + *row.StepTitle
				}
			}
		}
		tab.Steps = append(tab.Steps, tokenRow{usageRow: usageRowOf(label, row.UsageFigures), Href: href})
	}
	for _, row := range byModel.Rows {
		label, rowHref := "(no model)", href
		if row.Model != nil {
			label = *row.Model
			if operator {
				// The link fills the price form's model field, so the operator adds the price at once.
				rowHref = priceFormHref(label)
			}
		}
		m := tokenRow{usageRow: usageRowOf(label, row.UsageFigures), Href: rowHref}
		if p := row.Price; p != nil {
			m.Lock = &lockView{
				Input: p.InputPrice, Output: p.OutputPrice, CacheRead: p.CacheReadPrice,
				Write5m: p.CacheWrite5mPrice, Write1h: p.CacheWrite1hPrice,
				On: p.LockedAt.UTC().Format("2006-01-02"),
			}
		}
		tab.Models = append(tab.Models, m)
	}
	// Both reads cover the same messages, so either summary's totals are the task's.
	tab.Total = usageRowOf("Total", byModel.Totals)
	tab.StepsShown, tab.StepsGroups = len(bySteps.Rows), bySteps.Total
	tab.StepsCut = bySteps.Total > len(bySteps.Rows)
	tab.ModelsShown, tab.ModelsGroups = len(byModel.Rows), byModel.Total
	tab.ModelsCut = byModel.Total > len(byModel.Rows)
	if byModel.Totals.UnpricedMessages > 0 {
		tab.UnpricedText = groupDigits(byModel.Totals.UnpricedMessages)
	}
	return tab
}
