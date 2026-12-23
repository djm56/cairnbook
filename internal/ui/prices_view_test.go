package ui

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/djm56/cairnbook/internal/core"
)

// priceService is a core with a fixed price list and usage summary. It records the price a POST
// adds, the caller of that call, and the usage_summary request of the dashboard.
type priceService struct {
	stubService
	list    *core.ModelPriceList
	summary *core.UsageSummary
	// setErr, when set, is what ModelPriceSet answers.
	setErr error
	// sumErr, when set, is what UsageSummary answers.
	sumErr error
	// listErr, when set, is what ModelPriceList answers.
	listErr error

	sets    []core.ModelPriceSetRequest
	setBy   core.Caller
	listReq []core.ModelPriceListRequest
	sumReq  []core.UsageSummaryRequest
}

// ModelPriceList records the request and answers with listErr or the fixed list.
func (p *priceService) ModelPriceList(_ context.Context, req core.ModelPriceListRequest) (*core.ModelPriceList, error) {
	p.listReq = append(p.listReq, req)
	if p.listErr != nil {
		return nil, p.listErr
	}
	return p.list, nil
}

// ModelPriceSet records the call and its caller, and answers with setErr or the row it was given.
func (p *priceService) ModelPriceSet(ctx context.Context, req core.ModelPriceSetRequest) (*core.ModelPrice, error) {
	p.sets = append(p.sets, req)
	p.setBy, _ = core.CallerFrom(ctx)
	if p.setErr != nil {
		return nil, p.setErr
	}
	return &core.ModelPrice{ID: 1, Model: req.Model, EffectiveFrom: req.EffectiveFrom}, nil
}

// UsageSummary records the request and answers with the fixed summary.
func (p *priceService) UsageSummary(_ context.Context, req core.UsageSummaryRequest) (*core.UsageSummary, error) {
	p.sumReq = append(p.sumReq, req)
	if p.sumErr != nil {
		return nil, p.sumErr
	}
	return p.summary, nil
}

// strp returns a pointer to s.
func strp(s string) *string { return &s }

// fixturePrices is a list with two rows of one model, newest first, and one model with no price.
func fixturePrices() *core.ModelPriceList {
	at := time.Date(2026, 12, 10, 8, 30, 0, 0, time.UTC)
	return &core.ModelPriceList{
		Prices: []core.ModelPrice{
			{ID: 2, Model: "claude-opus", EffectiveFrom: "2026-12-10", InputPrice: "5.00", OutputPrice: "25.00",
				CacheReadPrice: "0.50", CacheWrite5mPrice: "6.25", CacheWrite1hPrice: "10.00", SetBy: "ops", SetAt: at},
			{ID: 1, Model: "claude-opus", EffectiveFrom: "2026-11-01", InputPrice: "15.00", OutputPrice: "75.00",
				CacheReadPrice: "1.50", CacheWrite5mPrice: "18.75", CacheWrite1hPrice: "30.00", SetBy: "ops", SetAt: at.AddDate(0, -1, 0)},
		},
		Unpriced: []core.UnpricedModel{{Model: "new-model<b>", Messages: 1234, Tokens: 5678901}},
	}
}

// priceHarness is a harness whose UI reads through svc.
func priceHarness(t *testing.T, svc core.Service) *harness {
	t.Helper()
	hr := newHarness(t, false, false)
	hr.cfg.Service = svc
	hr.h = New(hr.cfg)
	hr.u = newUI(hr.cfg)
	return hr
}

// postPrices posts the form values to /ui/prices as a same-origin form with the session's CSRF value.
func postPrices(hr *harness, cookie *http.Cookie, vals url.Values) *recorder {
	vals.Set("csrf", csrfFor(cookie))
	return hr.do(http.MethodPost, "/ui/prices", vals.Encode(), cookie, map[string]string{"Origin": hr.origin()})
}

// checkD40 fails the test when a page body carries what D40 bars: an inline style, an inline script,
// a script that is not a file, or a fetch.
func checkD40(t *testing.T, label, body string) {
	t.Helper()
	for _, bad := range []string{"style=", "<script>", "fetch(", "onclick=", "javascript:"} {
		if strings.Contains(body, bad) {
			t.Errorf("%s: the page holds %q", label, bad)
		}
	}
}

// TestPricesPageForAViewerHasTheTableAndNoForm checks the table, newest first, the unpriced models with
// their totals, the D40 headers, and that a viewer sees no form and no link to fill one.
func TestPricesPageForAViewerHasTheTableAndNoForm(t *testing.T) {
	svc := &priceService{list: fixturePrices()}
	hr := priceHarness(t, svc)
	cookie := hr.signIn(hr.viewKey, nil)
	rec := hr.do(http.MethodGet, "/ui/prices", "", cookie, nil)
	if rec.status() != http.StatusOK {
		t.Fatalf("status %d: %s", rec.status(), rec.body.String())
	}
	checkHeaders(t, "viewer prices", rec, false)
	body := rec.body.String()
	checkD40(t, "viewer prices", body)
	if strings.Contains(body, "<form") || strings.Contains(body, `name="csrf"`) || strings.Contains(body, "Add a price") {
		t.Error("a viewer's price page carries the form")
	}
	if strings.Contains(body, "#add-price") {
		t.Error("a viewer's unpriced model links to a form that is not there")
	}
	newest, older := strings.Index(body, "2026-12-10"), strings.Index(body, "2026-11-01")
	if newest < 0 || older < 0 || newest > older {
		t.Errorf("the rows are not newest first: 2026-12-10 at %d, 2026-11-01 at %d", newest, older)
	}
	for _, want := range []string{
		`<table class="stack">`, ">25.00<", ">0.50<", ">6.25<", ">10.00<", `<span class="date">2026-12-10</span> 08:30 UTC`,
		"new-model&lt;b&gt;", "5,678,901", "1,234", "Models with no price",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("the page lacks %q", want)
		}
	}
	if strings.Contains(body, "new-model<b>") {
		t.Error("a model name is not escaped")
	}
	if len(svc.listReq) != 1 || svc.listReq[0].Limit != pageSize || svc.listReq[0].Cursor != "" {
		t.Errorf("model_price_list request %+v, want the first page at the page size", svc.listReq)
	}
}

// TestPricesPageForAnOperatorHasTheFormAndItsWording checks the form's fields, the day's default and
// bound, the model link of an unpriced model, and every sentence DESIGN requires of the form.
func TestPricesPageForAnOperatorHasTheFormAndItsWording(t *testing.T) {
	hr := priceHarness(t, &priceService{list: fixturePrices()})
	cookie := hr.signIn(hr.opKey, nil)
	rec := hr.do(http.MethodGet, "/ui/prices", "", cookie, nil)
	if rec.status() != http.StatusOK {
		t.Fatalf("status %d", rec.status())
	}
	checkHeaders(t, "operator prices", rec, false)
	body := rec.body.String()
	checkD40(t, "operator prices", body)
	today := time.Now().UTC().Format("2006-01-02")
	for _, want := range []string{
		`method="post" action="/ui/prices"`, `name="csrf" value="` + csrfFor(cookie) + `"`,
		`name="model"`, `name="effective_from" value="` + today + `" max="` + today + `"`,
		`name="input_price"`, `name="output_price"`, `name="cache_read_price"`,
		`name="cache_write_5m_price"`, `name="cache_write_1h_price"`,
		"A row cannot be edited or deleted. A mistake is corrected by adding a row.",
		"A new row is used by tasks that lock a price after it. It never changes the cost of a task that has already locked that model.",
		"never after today (UTC)", "never earlier than that model's latest price day",
		"A model with no price may take any past day.",
		`href="/ui/prices?model=new-model%3Cb%3E#add-price"`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("the operator's page lacks %q", want)
		}
	}
}

// TestPricesPageModelQueryFillsTheField checks that the model query fills the form's field, escaped,
// and that an over-long value is cut and not refused.
func TestPricesPageModelQueryFillsTheField(t *testing.T) {
	hr := priceHarness(t, &priceService{list: fixturePrices()})
	cookie := hr.signIn(hr.opKey, nil)
	rec := hr.do(http.MethodGet, "/ui/prices?model="+url.QueryEscape(`x"><i>`), "", cookie, nil)
	if !strings.Contains(rec.body.String(), `name="model" value="x&#34;&gt;&lt;i&gt;"`) {
		t.Errorf("the model field is not filled and escaped: %s", rec.body.String())
	}
	rec = hr.do(http.MethodGet, "/ui/prices?model="+strings.Repeat("m", 500), "", cookie, nil)
	if rec.status() != http.StatusOK || !strings.Contains(rec.body.String(), `value="`+strings.Repeat("m", 200)+`"`) {
		t.Errorf("a long model is not cut to 200: status %d", rec.status())
	}
}

// TestPricesPagePagesByCursor checks that the page passes its cursor to core, links to the next page
// with it, and leaves the unpriced models to the first page.
func TestPricesPagePagesByCursor(t *testing.T) {
	list := fixturePrices()
	list.Next = "abc"
	svc := &priceService{list: list}
	hr := priceHarness(t, svc)
	cookie := hr.signIn(hr.viewKey, nil)
	body := hr.do(http.MethodGet, "/ui/prices", "", cookie, nil).body.String()
	if !strings.Contains(body, `href="/ui/prices?cursor=abc"`) {
		t.Errorf("no link to the next page: %s", body)
	}
	hr.do(http.MethodGet, "/ui/prices?cursor=abc", "", cookie, nil)
	if got := svc.listReq[len(svc.listReq)-1].Cursor; got != "abc" {
		t.Errorf("the cursor sent to core is %q, want abc", got)
	}
	list.Unpriced = nil
	list.Next = ""
	later := hr.do(http.MethodGet, "/ui/prices?cursor=abc", "", cookie, nil).body.String()
	if strings.Contains(later, "Models with no price") {
		t.Error("a later page lists the unpriced models")
	}
}

// TestPricesPostByAViewerIs403 checks that a viewer's POST is refused with 403 and calls nothing.
func TestPricesPostByAViewerIs403(t *testing.T) {
	svc := &priceService{list: fixturePrices()}
	hr := priceHarness(t, svc)
	cookie := hr.signIn(hr.viewKey, nil)
	rec := postPrices(hr, cookie, url.Values{"model": {"m"}, "input_price": {"1"}})
	if rec.status() != http.StatusForbidden || !strings.Contains(rec.body.String(), msgReadOnly) {
		t.Errorf("viewer POST: status %d, want 403 read-only", rec.status())
	}
	checkHeaders(t, "viewer POST", rec, false)
	if len(svc.sets) != 0 {
		t.Error("a viewer's POST reached core")
	}
}

// TestPricesPostNeedsTheCSRFValue checks that an operator's POST with a wrong CSRF value is refused.
func TestPricesPostNeedsTheCSRFValue(t *testing.T) {
	svc := &priceService{list: fixturePrices()}
	hr := priceHarness(t, svc)
	cookie := hr.signIn(hr.opKey, nil)
	rec := hr.do(http.MethodPost, "/ui/prices", "model=m&csrf=wrong", cookie, map[string]string{"Origin": hr.origin()})
	if rec.status() != http.StatusForbidden || len(svc.sets) != 0 {
		t.Errorf("status %d with %d calls, want 403 and none", rec.status(), len(svc.sets))
	}
}

// TestPricesPostByAnOperatorAddsARowAndRedirects checks the call core gets, in the operator's name,
// and the redirect with the D40 headers.
func TestPricesPostByAnOperatorAddsARowAndRedirects(t *testing.T) {
	svc := &priceService{list: fixturePrices()}
	hr := priceHarness(t, svc)
	cookie := hr.signIn(hr.opKey, nil)
	rec := postPrices(hr, cookie, url.Values{
		"model": {"claude-opus"}, "effective_from": {" 2026-12-12 "}, "input_price": {" 5.00"},
		"output_price": {"25.00"}, "cache_read_price": {"0.50"}, "cache_write_5m_price": {"6.25"},
		"cache_write_1h_price": {"10.000"},
	})
	if rec.status() != http.StatusSeeOther || rec.Header().Get("Location") != "/ui/prices" {
		t.Fatalf("status %d to %q, want 303 to /ui/prices", rec.status(), rec.Header().Get("Location"))
	}
	checkHeaders(t, "operator POST", rec, false)
	want := core.ModelPriceSetRequest{
		Model: "claude-opus", EffectiveFrom: "2026-12-12", InputPrice: "5.00", OutputPrice: "25.00",
		CacheReadPrice: "0.50", CacheWrite5mPrice: "6.25", CacheWrite1hPrice: "10.000",
	}
	if len(svc.sets) != 1 || svc.sets[0] != want {
		t.Errorf("core got %+v, want %+v", svc.sets, want)
	}
	if svc.setBy.Agent != "ops" || svc.setBy.Role != core.RoleOperator {
		t.Errorf("the call was made by %+v, want the operator key's name and role", svc.setBy)
	}
}

// TestPricesPostRefusedShowsTheMessageAndWhatWasTyped checks a refused form: the page again at 400 for
// an invalid one and 409 for a refused one, with core's message, the typed values (escaped), the
// headers, and no redirect.
func TestPricesPostRefusedShowsTheMessageAndWhatWasTyped(t *testing.T) {
	for _, c := range []struct {
		err    error
		status int
	}{
		{core.Invalid("effective_from 2027-01-01 is after today"), http.StatusBadRequest},
		{core.Refused("a price for this model already starts later"), http.StatusConflict},
	} {
		svc := &priceService{list: fixturePrices(), setErr: c.err}
		hr := priceHarness(t, svc)
		cookie := hr.signIn(hr.opKey, nil)
		rec := postPrices(hr, cookie, url.Values{
			"model": {`m"x`}, "effective_from": {"2027-01-01"}, "input_price": {"1.5"}, "output_price": {"2"},
			"cache_read_price": {"3"}, "cache_write_5m_price": {"4"}, "cache_write_1h_price": {"5.123"},
		})
		if rec.status() != c.status || rec.Header().Get("Location") != "" {
			t.Fatalf("%v: status %d, location %q, want %d and none", c.err, rec.status(), rec.Header().Get("Location"), c.status)
		}
		checkHeaders(t, "refused POST", rec, false)
		body := rec.body.String()
		checkD40(t, "refused POST", body)
		for _, want := range []string{
			coreMessage(c.err), `value="m&#34;x"`, `name="effective_from" value="2027-01-01"`,
			`name="input_price" value="1.5"`, `name="cache_write_1h_price" value="5.123"`,
			`class="error" role="alert"`, "claude-opus",
		} {
			if !strings.Contains(body, want) {
				t.Errorf("%v: the page lacks %q", c.err, want)
			}
		}
	}
}

// TestPricesPostFailureOfCoreIsInternal checks that an error that is not the form's own is "internal
// error" and shows no cause.
func TestPricesPostFailureOfCoreIsInternal(t *testing.T) {
	svc := &priceService{list: fixturePrices(), setErr: errors.New("database is locked at /secret/path")}
	hr := priceHarness(t, svc)
	cookie := hr.signIn(hr.opKey, nil)
	rec := postPrices(hr, cookie, url.Values{"model": {"m"}})
	if rec.status() != http.StatusInternalServerError || strings.Contains(rec.body.String(), "/secret/path") {
		t.Errorf("status %d, body %q: want 500 and no cause", rec.status(), rec.body.String())
	}
}

// TestPricesPageBadCursorIs400 checks that a cursor core refuses as invalid is a 400 with core's message.
func TestPricesPageBadCursorIs400(t *testing.T) {
	svc := &priceService{list: fixturePrices(), listErr: core.Invalid("cursor is not valid")}
	hr := priceHarness(t, svc)
	cookie := hr.signIn(hr.viewKey, nil)
	rec := hr.do(http.MethodGet, "/ui/prices?cursor=%25%25", "", cookie, nil)
	if rec.status() != http.StatusBadRequest || !strings.Contains(rec.body.String(), "cursor is not valid") {
		t.Errorf("status %d, body %q: want 400 with core's message", rec.status(), rec.body.String())
	}
	checkHeaders(t, "bad cursor", rec, false)
}

// TestPricesPageListFailureIsInternal checks that a list read that fails for any other reason is the
// error page at 500 with no cause shown.
func TestPricesPageListFailureIsInternal(t *testing.T) {
	svc := &priceService{list: fixturePrices(), listErr: errors.New("database is locked at /secret/path")}
	hr := priceHarness(t, svc)
	rec := hr.do(http.MethodGet, "/ui/prices", "", hr.signIn(hr.viewKey, nil), nil)
	if rec.status() != http.StatusInternalServerError || strings.Contains(rec.body.String(), "/secret/path") {
		t.Errorf("status %d, body %q: want 500 and no cause", rec.status(), rec.body.String())
	}
	checkHeaders(t, "list failure", rec, false)
}

// TestPricesPostRefusedThenListFailureIsInternal checks a refused form whose re-render cannot read the
// list: the answer is the error page at 500 (not the form's 400), with no cause and no typed values.
func TestPricesPostRefusedThenListFailureIsInternal(t *testing.T) {
	svc := &priceService{
		list: fixturePrices(), setErr: core.Invalid("effective_from is after today"),
		listErr: errors.New("database is locked at /secret/path"),
	}
	hr := priceHarness(t, svc)
	rec := postPrices(hr, hr.signIn(hr.opKey, nil), url.Values{"model": {"m"}})
	if rec.status() != http.StatusInternalServerError || strings.Contains(rec.body.String(), "/secret/path") {
		t.Errorf("status %d, body %q: want 500 and no cause", rec.status(), rec.body.String())
	}
	if len(svc.sets) != 1 || len(svc.listReq) != 1 {
		t.Errorf("%d sets and %d list reads, want 1 and 1", len(svc.sets), len(svc.listReq))
	}
}

// TestPricesNavItemIsLinkedAndMarkedForEveryRole checks the Prices item of the top nav: present for a
// viewer and an operator, and the one item marked current on the price page.
func TestPricesNavItemIsLinkedAndMarkedForEveryRole(t *testing.T) {
	hr := priceHarness(t, &priceService{list: fixturePrices()})
	for _, key := range []string{hr.viewKey, hr.opKey} {
		cookie := hr.signIn(key, nil)
		body := hr.do(http.MethodGet, "/ui/prices", "", cookie, nil).body.String()
		if !strings.Contains(body, `<a href="/ui/prices" aria-current="page">Prices</a>`) {
			t.Error("the price page does not mark its Prices nav item")
		}
		if strings.Count(body, `aria-current="page"`) != 1 {
			t.Errorf("%d items marked current, want 1", strings.Count(body, `aria-current="page"`))
		}
	}
}

// fixtureSummary is a usage summary of one priced model and one with no price.
func fixtureSummary() *core.UsageSummary {
	return &core.UsageSummary{
		Currency: "USD", Total: 2,
		Rows: []core.UsageSummaryRow{
			{Model: strp("claude-opus"), UsageFigures: core.UsageFigures{
				Messages: 10, InputTokens: 1200, OutputTokens: 3400, CacheReadTokens: 5600000,
				CacheWrite5mTokens: 7, CacheWrite1hTokens: 8, Cost: "412.318807500",
			}},
			{Model: strp("new-model"), UsageFigures: core.UsageFigures{
				Messages: 3, InputTokens: 30, OutputTokens: 40, UnpricedMessages: 3,
			}},
		},
		Totals: core.UsageFigures{
			Messages: 13, InputTokens: 1230, OutputTokens: 3440, CacheReadTokens: 5600000,
			CacheWrite5mTokens: 7, CacheWrite1hTokens: 8, Cost: "412.318807500", UnpricedMessages: 3,
		},
	}
}

// dashboardBody signs in with key and returns the dashboard page and the service it read through.
func dashboardBody(t *testing.T, svc *priceService, operator bool) string {
	t.Helper()
	hr := priceHarness(t, svc)
	key := hr.viewKey
	if operator {
		key = hr.opKey
	}
	rec := hr.do(http.MethodGet, "/ui/", "", hr.signIn(key, nil), nil)
	if rec.status() != http.StatusOK {
		t.Fatalf("dashboard status %d: %s", rec.status(), rec.body.String())
	}
	checkHeaders(t, "dashboard", rec, false)
	checkD40(t, "dashboard", rec.body.String())
	return rec.body.String()
}

// TestDashboardTokenCardShowsPricedAndUnpricedRows checks the card: the heading, its place after the
// waiting figures, each count and cost, "no price" for the unpriced model, the total row, and the link
// to the price page.
func TestDashboardTokenCardShowsPricedAndUnpricedRows(t *testing.T) {
	svc := &priceService{summary: fixtureSummary()}
	body := dashboardBody(t, svc, false)
	for _, want := range []string{
		"Tokens, last 30 days", `<table class="stack">`, "claude-opus", "5,600,000", "1,200",
		"$412.3188", "no price", "Total", "13", "1,230", "3 messages have no price",
		`<a href="/ui/prices">Model prices</a>`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("the dashboard lacks %q", want)
		}
	}
	waiting, card := strings.Index(body, `id="waiting"`), strings.Index(body, `id="tokens"`)
	months := strings.Index(body, `id="months"`)
	if waiting < 0 || card < waiting || months < card {
		t.Errorf("the card is not between the waiting figures and the rest: waiting %d, card %d, months %d", waiting, card, months)
	}
	row := body[strings.Index(body, "new-model"):]
	row = row[:strings.Index(row, "</tr>")]
	if !strings.Contains(row, "no price") || strings.Contains(row, "$") {
		t.Errorf("the unpriced row does not say no price in place of a cost: %s", row)
	}
}

// TestDashboardTokenCardAsksForThirtyUTCDaysByModel checks the read: grouped by model, the 30 days
// ending today, and the most a page may hold.
func TestDashboardTokenCardAsksForThirtyUTCDaysByModel(t *testing.T) {
	svc := &priceService{summary: fixtureSummary()}
	// The day may turn between the two clock reads, so either day of the two is today.
	before := time.Now().UTC().Format("2006-01-02")
	dashboardBody(t, svc, true)
	after := time.Now().UTC().Format("2006-01-02")
	if len(svc.sumReq) != 1 {
		t.Fatalf("%d usage_summary reads, want 1", len(svc.sumReq))
	}
	got := svc.sumReq[0]
	if got.To != before && got.To != after {
		t.Errorf("to = %q, want today (%s)", got.To, after)
	}
	if len(got.GroupBy) != 1 || got.GroupBy[0] != "model" || got.Limit != 100 || got.Project != "" || got.TaskID != "" {
		t.Errorf("request %+v, want group_by model, limit 100 and no project or task", got)
	}
	f, _ := time.Parse("2006-01-02", got.From)
	e, _ := time.Parse("2006-01-02", got.To)
	if days := int(e.Sub(f).Hours()/24) + 1; days != 30 {
		t.Errorf("the window is %d days (%s to %s), want 30", days, got.From, got.To)
	}
}

// TestTokenWindowIsThirtyUTCDaysEndingToday pins the window at fixed times, including one that is
// still the previous day in UTC.
func TestTokenWindowIsThirtyUTCDaysEndingToday(t *testing.T) {
	for _, c := range []struct {
		now      time.Time
		from, to string
	}{
		{time.Date(2026, 12, 16, 0, 0, 0, 0, time.UTC), "2026-11-17", "2026-12-16"},
		{time.Date(2026, 12, 16, 23, 59, 0, 0, time.UTC), "2026-11-17", "2026-12-16"},
		{time.Date(2026, 12, 16, 1, 0, 0, 0, time.FixedZone("x", 2*3600)), "2026-11-16", "2026-12-15"},
		{time.Date(2027, 1, 5, 12, 0, 0, 0, time.UTC), "2026-12-07", "2027-01-05"},
	} {
		from, to := tokenWindow(c.now)
		if from != c.from || to != c.to {
			t.Errorf("tokenWindow(%v) = %s to %s, want %s to %s", c.now, from, to, c.from, c.to)
		}
	}
}

// TestDashboardTokenCardWithEveryModelPricedHasNoPriceLink checks that the link to the price page and
// the words "no price" are drawn only when some model lacks one.
func TestDashboardTokenCardWithEveryModelPricedHasNoPriceLink(t *testing.T) {
	sum := fixtureSummary()
	sum.Rows = sum.Rows[:1]
	sum.Total = 1
	sum.Totals.UnpricedMessages = 0
	body := dashboardBody(t, &priceService{summary: sum}, false)
	// The top nav always links to the page, so the card's own link is what is checked.
	if strings.Contains(body, `<a href="/ui/prices">Model prices</a>`) || strings.Contains(body, "no price") {
		t.Error("an all-priced card links to the prices or says no price")
	}
	if !strings.Contains(body, "$412.3188") {
		t.Error("the priced row has no cost")
	}
}

// TestDashboardTokenCardWithNoUsageSaysSo checks the empty card, and that its read failing leaves the
// rest of the dashboard standing with a one-line note and no cause.
func TestDashboardTokenCardWithNoUsageSaysSo(t *testing.T) {
	empty := &core.UsageSummary{Currency: "USD", Rows: []core.UsageSummaryRow{}}
	body := dashboardBody(t, &priceService{summary: empty}, false)
	if !strings.Contains(body, "No token usage was reported") || strings.Contains(body, "<th>Model</th>") {
		t.Error("an empty card is not a single line")
	}
	body = dashboardBody(t, &priceService{sumErr: errors.New("boom at /secret/path")}, false)
	if !strings.Contains(body, "could not be read") || strings.Contains(body, "/secret/path") || !strings.Contains(body, "Waiting") {
		t.Error("a failed read takes the page down or shows its cause")
	}
}

// TestDashboardTokenCardSaysWhenItIsCut checks the line that says the table holds fewer models than
// there are, while the total row still counts every one.
func TestDashboardTokenCardSaysWhenItIsCut(t *testing.T) {
	sum := fixtureSummary()
	sum.Total = 250
	body := dashboardBody(t, &priceService{summary: sum}, false)
	if !strings.Contains(body, "The first 2 of 250 models.") {
		t.Error("a cut table does not say so")
	}
}

// TestDashboardTokenCardEscapesModelNames checks that a stored model name is text.
func TestDashboardTokenCardEscapesModelNames(t *testing.T) {
	sum := fixtureSummary()
	sum.Rows[0].Model = strp("<script>alert(1)</script>")
	body := dashboardBody(t, &priceService{summary: sum}, false)
	if strings.Contains(body, "<script>alert") || !strings.Contains(body, "&lt;script&gt;alert(1)") {
		t.Error("a model name is not escaped")
	}
}

// TestFormatCost checks the cost's rounding to four places, the mark for a cost too small to show, and
// that text that is not a cost is returned as it came.
func TestFormatCost(t *testing.T) {
	for in, want := range map[string]string{
		"412.318807500":                   "412.3188",
		"0.000000000":                     "0.0000",
		"0.000049999":                     "<0.0001",
		"0.000050000":                     "0.0001",
		"0.999950000":                     "1.0000",
		"123456789012345678901.000000001": "123456789012345678901.0000",
		"":                                "",
		"3.5":                             "3.5",
		"-1.000000000":                    "-1.000000000",
	} {
		if got := formatCost(in); got != want {
			t.Errorf("formatCost(%q) = %q, want %q", in, got, want)
		}
	}
}

// TestGroupDigits checks the thousands separator.
func TestGroupDigits(t *testing.T) {
	for in, want := range map[int64]string{0: "0", 999: "999", 1000: "1,000", 1234567: "1,234,567", -4500: "-4,500"} {
		if got := groupDigits(in); got != want {
			t.Errorf("groupDigits(%d) = %q, want %q", in, got, want)
		}
	}
}
