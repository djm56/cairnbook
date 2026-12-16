package ui

import (
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/djm56/cairnbook/internal/auth"
	"github.com/djm56/cairnbook/internal/core"
)

// The price page and the dashboard's token card (DESIGN §5.5, Token usage pages, M6.5 phase 8d). Both
// read through core.Service and add no store, core or API call of their own.

// pathPrices is the model price page. GET shows the table, and POST adds one row (operator only).
const pathPrices = "/ui/prices"

// priceFormID is the id of the add-a-price form, which the link of an unpriced model jumps to.
const priceFormID = "add-price"

// tokenWindowDays is how many UTC days the dashboard's token card covers, ending today.
const tokenWindowDays = 30

// tokenCardLimit is the most groups the card asks for: the most a page may hold (CONTRACT §1.3).
const tokenCardLimit = 100

// priceKeys are the fields of the price form, in the order the form shows them.
var priceKeys = []string{
	"model", "effective_from", "input_price", "output_price", "cache_read_price",
	"cache_write_5m_price", "cache_write_1h_price",
}

// priceRow is one price row of the table, as the page shows it.
type priceRow struct {
	Model, EffectiveFrom                       string
	Input, Output, CacheRead, Write5m, Write1h string
	SetBy, SetAt                               string
}

// unpricedRow is a model with usage and no locked price. Href fills the form's model field and is ""
// for a viewer, who has no form.
type unpricedRow struct {
	Model, Messages, Tokens, Href string
}

// pricesPage is the data of the price page. Operator draws the form, and the Draft fields are its
// values: the day by default, the typed values after a failed POST, or the model of a link.
type pricesPage struct {
	Prices   []priceRow
	Unpriced []unpricedRow
	// First is set on the first page of the table, the only one that lists the unpriced models.
	First    bool
	Next     string
	Operator bool
	Today    string
	Draft    map[string]string
}

// priceRowOf converts a core price row to the page's.
func priceRowOf(p core.ModelPrice) priceRow {
	return priceRow{
		Model: p.Model, EffectiveFrom: p.EffectiveFrom,
		Input: p.InputPrice, Output: p.OutputPrice, CacheRead: p.CacheReadPrice,
		Write5m: p.CacheWrite5mPrice, Write1h: p.CacheWrite1hPrice,
		SetBy: p.SetBy, SetAt: stamp(p.SetAt),
	}
}

// priceFormHref is the address of the price page with the form's model field filled in with model,
// at the form.
func priceFormHref(model string) string {
	return pathPrices + "?model=" + url.QueryEscape(model) + "#" + priceFormID
}

// prices shows the price table: every row newest first, the models with usage and no price, and for an
// operator the form that adds a row. The model query fills the form's model field, cut to the longest
// name core takes and never an error.
func (u *ui) prices(w http.ResponseWriter, r *http.Request, s signedIn) {
	model := truncateRunes(strings.TrimSpace(r.URL.Query().Get("model")), core.MaxModelNameLength)
	u.renderPrices(w, r, s, failed{Draft: map[string]string{"model": model}})
}

// renderPrices answers the price page. f is the failed POST to show, if any: its draft holds what the
// operator typed, and the form shows it in place of the defaults. The table is read from the page's
// own cursor, so a refused form shows the first page.
func (u *ui) renderPrices(w http.ResponseWriter, r *http.Request, s signedIn, f failed) {
	ctx := readerCtx(r, s, "")
	cursor := ""
	if r.Method == http.MethodGet {
		cursor = r.URL.Query().Get("cursor")
	}
	list, err := u.cfg.Service.ModelPriceList(ctx, core.ModelPriceListRequest{Limit: pageSize, Cursor: cursor})
	if err != nil {
		u.pageError(ctx, w, r, s, err)
		return
	}
	operator := s.Key.Scope == auth.ScopeOperator
	today := time.Now().UTC().Format("2006-01-02")
	out := pricesPage{
		First: cursor == "", Next: pageHref(r, pathPrices, list.Next), Operator: operator, Today: today,
		Draft: map[string]string{"effective_from": today},
	}
	// After a failed POST every typed value is shown as typed, an empty day included; otherwise only
	// a value that is set (the model of a link) replaces the default.
	for k, v := range f.Draft {
		if f.active() || v != "" {
			out.Draft[k] = v
		}
	}
	for _, p := range list.Prices {
		out.Prices = append(out.Prices, priceRowOf(p))
	}
	for _, m := range list.Unpriced {
		row := unpricedRow{Model: m.Model, Messages: groupDigits(m.Messages), Tokens: groupDigits(m.Tokens)}
		if operator {
			row.Href = priceFormHref(m.Model)
		}
		out.Unpriced = append(out.Unpriced, row)
	}
	code := http.StatusOK
	if f.active() {
		code = f.Status
	}
	u.render(w, code, "prices", view{Title: "Prices", Nav: u.navFor(ctx, s), Notice: f.Message, Page: out})
}

// pricesSet adds one price row from the form (CONTRACT §8, ModelPriceSet). Success redirects to the
// price page. A refusal re-renders the page with the message and what was typed, at 400 for an invalid
// form and 409 for a refused one. The model is sent as typed, since core refuses a name with a space at
// either end and says so; the day and the prices are trimmed, since a stray space there is not a
// different value.
func (u *ui) pricesSet(w http.ResponseWriter, r *http.Request, s signedIn) {
	f := r.PostForm
	draft := map[string]string{}
	for _, k := range priceKeys {
		draft[k] = f.Get(k)
	}
	again := func(status int, msg string) {
		u.renderPrices(w, r, s, failed{Status: status, Message: msg, Draft: draft})
	}
	req := core.ModelPriceSetRequest{
		Model: f.Get("model"), EffectiveFrom: strings.TrimSpace(f.Get("effective_from")),
		InputPrice: strings.TrimSpace(f.Get("input_price")), OutputPrice: strings.TrimSpace(f.Get("output_price")),
		CacheReadPrice:    strings.TrimSpace(f.Get("cache_read_price")),
		CacheWrite5mPrice: strings.TrimSpace(f.Get("cache_write_5m_price")),
		CacheWrite1hPrice: strings.TrimSpace(f.Get("cache_write_1h_price")),
	}
	if _, err := u.cfg.Service.ModelPriceSet(operatorCtx(r, s), req); err != nil {
		u.failedAction(w, r, s, err, again)
		return
	}
	http.Redirect(w, r, pathPrices, http.StatusSeeOther)
}

// ---- the dashboard's token card ----

// tokensCard is the dashboard card "Tokens, last 30 days": a table of usage by model with a total
// row. Failed is set when the read failed, and the card then says so and nothing else.
type tokensCard struct {
	Failed   bool
	Empty    bool
	Rows     []usageRow
	Total    usageRow
	From, To string
	// Shown and Groups say how many models the table holds of all there are, when it holds fewer.
	Shown, Groups int
	Cut           bool
	// Unpriced is set when any message had no price, so the card links to the price page.
	Unpriced     bool
	UnpricedText string
	PricesHref   string
}

// tokenWindow returns the first and last day of the card's window, as YYYY-MM-DD: the tokenWindowDays
// UTC days ending on the day of now.
func tokenWindow(now time.Time) (from, to string) {
	end := now.UTC()
	return end.AddDate(0, 0, -(tokenWindowDays - 1)).Format("2006-01-02"), end.Format("2006-01-02")
}

// tokenCard reads the usage of the last 30 UTC days grouped by model, in its own call, apart from the
// dashboard's snapshot (DESIGN §5.5). A failed read is logged and shows the card with a one-line
// failure instead of taking the whole page down, since the other figures do not depend on it.
func (u *ui) tokenCard(r *http.Request, s signedIn) *tokensCard {
	from, to := tokenWindow(time.Now())
	sum, err := u.cfg.Service.UsageSummary(readerCtx(r, s, ""), core.UsageSummaryRequest{
		GroupBy: []string{"model"}, From: from, To: to, Limit: tokenCardLimit,
	})
	if err != nil {
		u.log.Error("token card failed", "cause", u.redacted(err))
		return &tokensCard{Failed: true}
	}
	return tokenCardOf(sum, from, to)
}

// tokenCardOf converts a usage summary to the card. The total row is the summary's totals, which cover
// every model and not only the rows of the page.
func tokenCardOf(sum *core.UsageSummary, from, to string) *tokensCard {
	card := &tokensCard{From: from, To: to, PricesHref: pathPrices, Groups: sum.Total, Shown: len(sum.Rows)}
	if sum.Totals.Messages == 0 {
		card.Empty = true
		return card
	}
	for _, row := range sum.Rows {
		label := "(no model)"
		if row.Model != nil {
			label = *row.Model
		}
		card.Rows = append(card.Rows, usageRowOf(label, row.UsageFigures))
		if row.Cost == "" || row.UnpricedMessages > 0 {
			card.Unpriced = true
		}
	}
	card.Total = usageRowOf("Total", sum.Totals)
	card.Cut = sum.Total > len(sum.Rows)
	if sum.Totals.UnpricedMessages > 0 {
		card.Unpriced = true
		card.UnpricedText = groupDigits(sum.Totals.UnpricedMessages)
	}
	return card
}
