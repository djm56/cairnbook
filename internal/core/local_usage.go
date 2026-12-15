package core

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/djm56/cairnbook/internal/store"
)

// usageDayLayout is the form of a price's effective_from and of a day filter: a UTC calendar
// day, YYYY-MM-DD.
const usageDayLayout = "2006-01-02"

// The fixed reasons of a rejected usage record (CONTRACT §4). They never carry the record's
// content.
const (
	reasonRequired  = "is required"
	reasonTextLong  = "is longer than 200 bytes"
	reasonTimeLong  = "is longer than 64 bytes"
	reasonControl   = "has a control character"
	reasonEdgeSpace = "has a space at an end"
	reasonCount     = "is not from 0 to 1000000000"
	reasonTime      = "is not an RFC 3339 time"
)

// usageGroupKeys are the keys usage_summary groups by, in the order the contract names them.
var usageGroupKeys = []string{store.GroupTask, store.GroupStep, store.GroupModel, store.GroupHarness, store.GroupAgentType, store.GroupDay}

// UsageReport records the usage of a batch of model messages (CONTRACT §4, §9 items 64 to 70,
// 77 to 79). The call is invalid only when the request as a whole is malformed: no records,
// more than MaxUsageRecords, or an encoded size over MaxUsageReportBytes. Past that each record
// is checked on its own, with the fixed reasons of the contract, and a record that breaks a
// rule is rejected and counted, never written, without stopping the others. The records that
// pass are written in one transaction, so a database failure leaves none of them half written.
//
// Core does every per-field check, and the checks are a superset of the store's table rules,
// so the store never rejects a record core passed. The caller is an agent with a project and a
// name, as for any write; the name may be CollectorAgent, which no other write may use. The
// caller's client name is stored as the harness, and the project row is created when it has
// none and its last_seen_at moves on, as for any write.
func (l *Local) UsageReport(ctx context.Context, req UsageReportRequest) (*UsageReportResult, error) {
	c, err := callerForUsage(ctx, true)
	if err != nil {
		return nil, err
	}
	switch n := len(req.Records); {
	case n == 0:
		return nil, Invalid("usage_report needs records: send 1 to %d", MaxUsageRecords)
	case n > MaxUsageRecords:
		return nil, Invalid("usage_report takes at most %d records, got %d: send the rest in another call", MaxUsageRecords, n)
	}
	// Over HTTP the wire form has already refused a body over its cap, and measuring the decoded
	// request again could refuse a body it accepted (Go's encoder writes < as six bytes, and
	// replaces invalid UTF-8), so core skips the check then. A call made in process has no body:
	// the size of the request as the Go client would encode it is checked here.
	if !wireBodyChecked(ctx) {
		raw, err := json.Marshal(req)
		if err != nil {
			return nil, fmt.Errorf("core: encode usage_report: %w", err)
		}
		if len(raw) > MaxUsageReportBytes {
			return nil, Invalid("usage_report is %d bytes as encoded, over the limit of %d: send fewer records in a call", len(raw), MaxUsageReportBytes)
		}
	}

	out := &UsageReportResult{}
	valid := make([]store.UsageRecord, 0, len(req.Records))
	for i, rec := range req.Records {
		sr, field, reason := checkUsageRecord(rec)
		if field != "" {
			out.Rejected++
			if len(out.Errors) < MaxUsageErrors {
				out.Errors = append(out.Errors, UsageRecordError{Index: i, Field: field, Reason: reason})
			}
			continue
		}
		valid = append(valid, sr)
	}

	err = l.st.WithTx(ctx, func(q store.Querier) error {
		if _, err := ensureProject(ctx, q, c.Project, l.now()); err != nil {
			return err
		}
		res, err := store.RecordUsage(ctx, q, store.UsageReport{
			Project: c.Project, Harness: c.Client, RecordedBy: c.Project + ":" + c.Agent,
			Clock: l.now, Records: valid,
		})
		if err != nil {
			return err
		}
		// Core's checks include the store's, so a record the store rejects is a fault in core.
		// The error rolls the transaction back, so no row of this call is left.
		if res.Rejected != 0 {
			return fmt.Errorf("core: usage_report: the store rejected %d record(s) that core passed", res.Rejected)
		}
		out.Accepted, out.Updated, out.Ignored = res.Accepted, res.Updated, res.Ignored
		out.TaskID, out.StepID = res.TaskID, res.StepID
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// checkUsageRecord checks one record against the field rules of CONTRACT §4, in the order the
// contract lists the fields, and returns the store's form of it. The first rule broken
// decides the answer: field is its name and reason the fixed sentence, and field is "" for a
// record that passes. The rules are a superset of the store's own (a non-empty required text,
// counts in range, a time that is set), and the time must also stay inside years 1 to 9999
// once converted to UTC, so the stored form keeps its fixed width.
func checkUsageRecord(r UsageRecord) (rec store.UsageRecord, field, reason string) {
	for _, t := range []struct {
		field, value string
		required     bool
	}{
		{"message_id", r.MessageID, true}, {"model", r.Model, true}, {"session_id", r.SessionID, true},
		{"agent_id", r.AgentID, false}, {"agent_type", r.AgentType, false},
	} {
		if why := usageTextFault(t.value, t.required); why != "" {
			return rec, t.field, why
		}
	}
	var counts [5]int64
	for i, n := range []struct {
		field string
		value Count
	}{
		{"input_tokens", r.InputTokens}, {"output_tokens", r.OutputTokens}, {"cache_read_tokens", r.CacheReadTokens},
		{"cache_write_5m_tokens", r.CacheWrite5mTokens}, {"cache_write_1h_tokens", r.CacheWrite1hTokens},
	} {
		v, ok := n.value.Value()
		if !ok {
			return rec, n.field, reasonCount
		}
		counts[i] = v
	}
	switch {
	case r.OccurredAt == "":
		return rec, "occurred_at", reasonRequired
	case len(r.OccurredAt) > MaxUsageTimeBytes:
		// Checked before the parse: Go's parser accepts a fraction of any length.
		return rec, "occurred_at", reasonTimeLong
	}
	at, err := time.Parse(time.RFC3339, r.OccurredAt)
	if utc := at.UTC(); err != nil || utc.IsZero() || utc.Year() < 1 || utc.Year() > 9999 {
		return rec, "occurred_at", reasonTime
	}
	return store.UsageRecord{
		MessageID: r.MessageID, Model: r.Model, SessionID: r.SessionID, AgentID: r.AgentID, AgentType: r.AgentType,
		Counts: store.UsageCounts{
			Input: counts[0], Output: counts[1], CacheRead: counts[2],
			CacheWrite5m: counts[3], CacheWrite1h: counts[4],
		},
		OccurredAt: at.UTC(),
	}, "", ""
}

// usageTextFault returns the fixed reason a usage text field breaks, or "" when it passes. A
// required field must not be empty, and an optional one may be. A field is at most
// MaxUsageTextBytes bytes as encoded, holds no control character, and has no space at either end.
func usageTextFault(s string, required bool) string {
	switch {
	case s == "":
		if required {
			return reasonRequired
		}
		return ""
	case len(s) > MaxUsageTextBytes:
		return reasonTextLong
	case strings.IndexFunc(s, unicode.IsControl) >= 0:
		return reasonControl
	case strings.TrimSpace(s) != s:
		return reasonEdgeSpace
	}
	return ""
}

// ModelPriceSet appends one price row for a model and returns it, with set_by (the operator's
// name) and set_at (CONTRACT §8, §9 items 72 and 78). In the same transaction it locks, to the
// row just added, every task that has usage of the model and no lock for it, and prices the
// no-task usage of the model that has no price yet. The call never changes or deletes a row.
//
// The model, the five prices and effective_from are checked first, so a refused call writes
// nothing. An effective_from after today (UTC, by the server's clock inside the write
// transaction) is invalid, and so is one earlier than the latest effective_from the model
// already has; a model with no price may take any past day. Both carry the fixed reasons of the
// contract. A price is decimal text with at most three decimal places and is never rounded.
func (l *Local) ModelPriceSet(ctx context.Context, req ModelPriceSetRequest) (*ModelPrice, error) {
	c, err := operatorFor(ctx)
	if err != nil {
		return nil, err
	}
	if err := checkModelName("model", req.Model, true); err != nil {
		return nil, err
	}
	if req.EffectiveFrom != "" {
		if err := checkDay("effective_from", req.EffectiveFrom); err != nil {
			return nil, err
		}
	}
	var price store.PriceNano
	for _, p := range []struct {
		field, text string
		into        *int64
	}{
		{"input_price", req.InputPrice, &price.Input}, {"output_price", req.OutputPrice, &price.Output},
		{"cache_read_price", req.CacheReadPrice, &price.CacheRead},
		{"cache_write_5m_price", req.CacheWrite5mPrice, &price.CacheWrite5m},
		{"cache_write_1h_price", req.CacheWrite1hPrice, &price.CacheWrite1h},
	} {
		nano, err := parsePrice(p.field, p.text)
		if err != nil {
			return nil, err
		}
		*p.into = nano
	}

	var out ModelPrice
	err = l.st.WithTx(ctx, func(q store.Querier) error {
		// "Today" is the day of the clock inside the transaction, so a call that waited for the
		// write lock does not use a stale day.
		day := req.EffectiveFrom
		if day == "" {
			day = l.now().Format(usageDayLayout)
		}
		added, err := store.AddModelPrice(ctx, q, store.ModelPriceRow{
			Model: req.Model, EffectiveFrom: day, Price: price, SetBy: c.Agent,
		}, l.now)
		switch {
		case errors.Is(err, store.ErrPriceInFuture):
			return Invalid("%s", store.ErrPriceInFuture.Error())
		case errors.Is(err, store.ErrPriceBackdated):
			return Invalid("%s", store.ErrPriceBackdated.Error())
		case err != nil:
			return err
		}
		out = priceFromRow(added.Price)
		return nil
	})
	if err != nil {
		return nil, err
	}
	return &out, nil
}

// ModelPriceList returns the price rows, newest first, one page at a time, and on the first
// page the models that have messages with no locked price (CONTRACT §8.1, model_price_list).
// req.Model limits both to one exact name. The page and the unpriced list are read in one
// snapshot, and the call creates no project row.
func (l *Local) ModelPriceList(ctx context.Context, req ModelPriceListRequest) (*ModelPriceList, error) {
	if _, err := readerFor(ctx); err != nil {
		return nil, err
	}
	if err := checkModelName("model", req.Model, false); err != nil {
		return nil, err
	}
	size, err := pageSize(req.Limit, 20)
	if err != nil {
		return nil, err
	}
	after, err := decodePriceCursor(req.Cursor)
	if err != nil {
		return nil, err
	}
	out := &ModelPriceList{Prices: []ModelPrice{}}
	err = l.st.WithReadTx(ctx, func(q store.Querier) error {
		rows, more, err := store.ListModelPrices(ctx, q, req.Model, after, size)
		if err != nil {
			return err
		}
		for _, r := range rows {
			out.Prices = append(out.Prices, priceFromRow(r))
		}
		if more && len(rows) > 0 {
			last := rows[len(rows)-1]
			out.Next = encodePriceCursor(store.ModelPriceKey{SetAt: last.SetAt, ID: last.ID})
		}
		if req.Cursor != "" {
			return nil
		}
		unpriced, err := store.UnpricedModels(ctx, q, req.Model, MaxUnpricedModels)
		if err != nil {
			return err
		}
		for _, u := range unpriced {
			out.Unpriced = append(out.Unpriced, UnpricedModel{Model: u.Model, Messages: u.Messages, Tokens: u.Tokens})
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// UsageSummary returns token counts and cost, grouped (CONTRACT §8.1, usage_summary; §9 items 73
// to 76). Cost comes from each task's locked price, or for a message with no task from the price
// its own price_id names, and is text in US dollars with nine decimal places. A group with no
// priced message has no cost. The counts, groups and locked prices are read in one snapshot,
// and the call creates no project row.
//
// The request is checked before anything is read: a bad project name, task id, day, group_by,
// limit or a negative offset is invalid, and so is a from after a to. A project with no row, or
// a task that is not there (or not in the project), is not_found. An offset past the end is an
// empty page, and an offset above MaxUsageSummaryOffset is read as that one.
func (l *Local) UsageSummary(ctx context.Context, req UsageSummaryRequest) (*UsageSummary, error) {
	if _, err := readerFor(ctx); err != nil {
		return nil, err
	}
	if req.Project != "" && !ValidProjectName(req.Project) {
		return nil, Invalid("project name %q is not valid: lowercase letters and digits in hyphen-separated groups, at most 64 characters", req.Project)
	}
	if req.TaskID != "" && !taskIDPattern.MatchString(req.TaskID) {
		return nil, Invalid("task_id %q is not a task id: it looks like task-20261207-06", req.TaskID)
	}
	for _, d := range []struct{ field, value string }{{"from", req.From}, {"to", req.To}} {
		if d.value != "" {
			if err := checkDay(d.field, d.value); err != nil {
				return nil, err
			}
		}
	}
	// A YYYY-MM-DD day sorts as text in day order, so the strings compare as the days do.
	if req.From != "" && req.To != "" && req.From > req.To {
		return nil, Invalid("from %s is after to %s: give a range that runs forward", req.From, req.To)
	}
	group, err := checkGroupBy(req.GroupBy)
	if err != nil {
		return nil, err
	}
	size, err := pageSize(req.Limit, 20)
	if err != nil {
		return nil, err
	}
	if req.Offset < 0 {
		return nil, Invalid("offset must be 0 or more")
	}
	offset := min(req.Offset, MaxUsageSummaryOffset)

	out := &UsageSummary{Currency: UsageCurrency, Rows: []UsageSummaryRow{}}
	err = l.st.WithReadTx(ctx, func(q store.Querier) error {
		if req.Project != "" {
			if _, err := store.GetProject(ctx, q, req.Project); errors.Is(err, store.ErrNotFound) {
				return NotFound("project %s not found", req.Project)
			} else if err != nil {
				return err
			}
		}
		if req.TaskID != "" {
			var err error
			if req.Project != "" {
				_, err = store.GetTask(ctx, q, req.Project, req.TaskID)
			} else {
				_, err = store.GetTaskAnyProject(ctx, q, req.TaskID)
			}
			if errors.Is(err, store.ErrNotFound) {
				return NotFound("task %s not found", req.TaskID)
			} else if err != nil {
				return err
			}
		}
		res, err := store.UsageSummary(ctx, q, store.UsageFilter{
			Project: req.Project, TaskID: req.TaskID, From: req.From, To: req.To,
			GroupBy: group, Limit: size, Offset: offset,
		})
		if err != nil {
			return err
		}
		for _, r := range res.Rows {
			out.Rows = append(out.Rows, summaryRowFromStore(r))
		}
		out.Totals = figuresFromStore(res.Totals)
		out.Total = res.Total
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// checkGroupBy returns the keys usage_summary groups by: the request's, or the one key model
// when it names none. It must name one to three of the keys, none twice.
func checkGroupBy(keys []string) ([]string, error) {
	if len(keys) == 0 {
		return []string{store.GroupModel}, nil
	}
	if len(keys) > 3 {
		return nil, Invalid("group_by has %d keys: give one to three of %s", len(keys), strings.Join(usageGroupKeys, ", "))
	}
	for i, k := range keys {
		if !slices.Contains(usageGroupKeys, k) {
			return nil, Invalid("group_by key %q is unknown: use %s", k, strings.Join(usageGroupKeys, ", "))
		}
		if slices.Contains(keys[:i], k) {
			return nil, Invalid("group_by names %q twice: name each key once", k)
		}
	}
	return slices.Clone(keys), nil
}

// checkModelName refuses a model name that is empty (when required), longer than
// MaxModelNameLength characters, holds a control character, or has a space at either end
// (CONTRACT §8, ModelPriceSet). The message names the field and never repeats the name.
func checkModelName(field, s string, required bool) error {
	switch {
	case s == "":
		if required {
			return Invalid("%s is required: give the exact model name", field)
		}
	case utf8.RuneCountInString(s) > MaxModelNameLength:
		return Invalid("%s is longer than %d characters", field, MaxModelNameLength)
	case strings.IndexFunc(s, unicode.IsControl) >= 0:
		return Invalid("%s has a control character", field)
	case strings.TrimSpace(s) != s:
		return Invalid("%s has a space at either end", field)
	}
	return nil
}

// checkDay refuses a value that is not a YYYY-MM-DD calendar day.
func checkDay(field, s string) error {
	if t, err := time.Parse(usageDayLayout, s); err != nil || t.Format(usageDayLayout) != s {
		return Invalid("%s %q is not a day: give YYYY-MM-DD, a day in UTC", field, s)
	}
	return nil
}

// parsePrice reads a price written as decimal text in US dollars for a million tokens and
// returns it as nano-US dollars for one token, which is the same number times 1,000. The text is
// digits with an optional point and at least one digit after it, from 0 to 10000, with at most
// three decimal places. A fourth decimal place is refused and never rounded. An empty price is
// refused, since a missing price would read as free.
func parsePrice(field, s string) (int64, error) {
	if s == "" {
		return 0, Invalid("%s is required: give it in US dollars for a million tokens, such as 3.75. A missing price would read as free", field)
	}
	whole, frac, hasPoint := strings.Cut(s, ".")
	if !asciiDigits(whole) || (hasPoint && !asciiDigits(frac)) {
		return 0, Invalid("%s is not a decimal number: write digits with an optional point, such as 3.75", field)
	}
	if len(frac) > 3 {
		return 0, Invalid("%s has more than three decimal places: give at most three. A price is never rounded", field)
	}
	// Leading zeros do not count, so a long run of them cannot hide a value out of range or
	// overflow the conversion.
	digits := strings.TrimLeft(whole, "0")
	if len(digits) > 5 {
		return 0, priceTooHigh(field)
	}
	var nano int64
	if digits != "" {
		w, err := strconv.ParseInt(digits, 10, 64)
		if err != nil {
			return 0, Invalid("%s is not a decimal number: write digits with an optional point, such as 3.75", field)
		}
		nano = w * 1000
	}
	if frac != "" {
		f, err := strconv.ParseInt(frac+strings.Repeat("0", 3-len(frac)), 10, 64)
		if err != nil {
			return 0, Invalid("%s is not a decimal number: write digits with an optional point, such as 3.75", field)
		}
		nano += f
	}
	if nano > store.MaxPriceNano {
		return 0, priceTooHigh(field)
	}
	return nano, nil
}

// priceTooHigh is the refusal of a price above the most a price may be, 10000 US dollars for a
// million tokens.
func priceTooHigh(field string) error {
	return Invalid("%s is above %d: a price is from 0 to %d US dollars for a million tokens",
		field, store.MaxPriceNano/1000, store.MaxPriceNano/1000)
}

// asciiDigits reports whether s is one or more of the digits 0 to 9, and nothing else.
func asciiDigits(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}
