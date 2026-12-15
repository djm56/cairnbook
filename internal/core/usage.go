package core

import (
	"context"
	"fmt"
	"math/big"
	"time"

	"github.com/djm56/cairnbook/internal/store"
)

// Token usage and prices: the request and result types of usage_report (CONTRACT §4),
// ModelPriceSet (§8), model_price_list and usage_summary (§8.1). docs/CONTRACT.md §9 items
// 64 to 79 and docs/DESIGN.md §3.8 hold the rules; validation lives in local_usage.go.

// CollectorAgent is the reserved agent name of the plugin's usage collector (CONTRACT §9 item
// 79). usage_report accepts it as the caller's agent. Every other write that names it is
// invalid, so no agent or operator can pass as the collector.
const CollectorAgent = "usage-collector"

// The limits of usage_report (CONTRACT §4). The text limits are in bytes, as encoded.
const (
	// MaxUsageRecords is the most records one usage_report call carries.
	MaxUsageRecords = 500
	// MaxUsageReportBytes is the largest usage_report request, as the JSON the Go client would
	// send. It is the 1 MiB body cap of the wire form (api.MaxBodyBytes, a test keeps the two
	// equal). Over HTTP the wire form holds the body to the cap and core does not measure it again
	// (WithWireBodyChecked). A call made in process is measured here as the Go client encodes it,
	// which writes <, > and & as six bytes each, so it is refused where that client's body would
	// be. A client that does not escape them may send a body the wire accepts and the Go client
	// would not.
	MaxUsageReportBytes = 1 << 20
	// MaxUsageTextBytes is the longest message id, model, session id, agent id or agent type.
	MaxUsageTextBytes = 200
	// MaxUsageTimeBytes is the longest occurred_at, checked before it is parsed.
	MaxUsageTimeBytes = 64
	// MaxUsageCount is the largest token count of one kind in a record.
	MaxUsageCount = store.MaxUsageCount
	// MaxUsageErrors is how many rejected records a result lists in Errors.
	MaxUsageErrors = 20
)

// The limits of the price calls and of usage_summary.
const (
	// MaxModelNameLength is the longest model name ModelPriceSet and model_price_list take, in
	// characters (CONTRACT §8, ModelPriceSet).
	MaxModelNameLength = 200
	// MaxUnpricedModels is how many models the unpriced list of model_price_list names.
	MaxUnpricedModels = 50
	// MaxUsageSummaryOffset is the largest offset usage_summary uses. A larger one is read as
	// this one: both are past the last group, which is an empty page and not an error (CONTRACT
	// §1.3). The bound keeps offset plus limit from overflowing in the store. A database never
	// holds this many usage rows, so no group is skipped by it.
	MaxUsageSummaryOffset = 1<<31 - 1
	// UsageCurrency is the only currency of a cost (CONTRACT §8.1).
	UsageCurrency = "USD"
)

// UsageRecord is one message's usage as a client reports it (CONTRACT §4): ids, a model, five
// token counts and the message's own time. It has no field for text, a path, a task, a step or
// a project, and an unknown key is invalid on the wire (CONTRACT §9 items 64 and 77). A count
// left out is 0. OccurredAt is an RFC 3339 time, as text so that a time that does not parse
// rejects this record alone and not the whole call (CONTRACT §9 item 65).
type UsageRecord struct {
	MessageID          string `json:"message_id"`
	Model              string `json:"model"`
	SessionID          string `json:"session_id"`
	AgentID            string `json:"agent_id,omitempty"`
	AgentType          string `json:"agent_type,omitempty"`
	InputTokens        Count  `json:"input_tokens,omitzero"`
	OutputTokens       Count  `json:"output_tokens,omitzero"`
	CacheReadTokens    Count  `json:"cache_read_tokens,omitzero"`
	CacheWrite5mTokens Count  `json:"cache_write_5m_tokens,omitzero"`
	CacheWrite1hTokens Count  `json:"cache_write_1h_tokens,omitzero"`
	OccurredAt         string `json:"occurred_at"`
}

// wireBodyKey marks a context whose request body the wire form has already held to its size cap.
type wireBodyKey struct{}

// WithWireBodyChecked returns ctx marked as carrying a request whose body the API layer read
// under its cap (api.MaxBodyBytes). UsageReport then skips its own size check, so a body the wire
// accepted is never refused by core. Only the API layer sets it; a call made in process does not,
// and UsageReport measures it instead.
func WithWireBodyChecked(ctx context.Context) context.Context {
	return context.WithValue(ctx, wireBodyKey{}, true)
}

// wireBodyChecked reports whether ctx carries the mark of WithWireBodyChecked.
func wireBodyChecked(ctx context.Context) bool {
	ok, _ := ctx.Value(wireBodyKey{}).(bool)
	return ok
}

// UsageReportRequest is a batch of 1 to MaxUsageRecords usage records (CONTRACT §4). Each
// record stands alone: a bad one is rejected and the rest are written.
type UsageReportRequest struct {
	Records []UsageRecord `json:"records"`
}

// UsageRecordError says why one record was rejected: its position in the request, from 0, the
// field that broke a rule, and a fixed sentence of the server's. It never carries the record's
// content (CONTRACT §4).
type UsageRecordError struct {
	Index  int    `json:"index"`
	Field  string `json:"field"`
	Reason string `json:"reason"`
}

// UsageReportResult is what usage_report did (CONTRACT §4). The four counts always appear and
// add up to the number of records sent. Errors lists the first MaxUsageErrors rejected records,
// and is left out when none was rejected. TaskID and StepID name what this call's new rows were
// attributed to, and are left out when the call made no new row or the rows are unattributed.
type UsageReportResult struct {
	Accepted int                `json:"accepted"`
	Updated  int                `json:"updated"`
	Ignored  int                `json:"ignored"`
	Rejected int                `json:"rejected"`
	Errors   []UsageRecordError `json:"errors,omitempty"`
	TaskID   string             `json:"task_id,omitempty"`
	StepID   *int64             `json:"step_id,omitempty"`
}

// ModelPriceSetRequest adds one price row for a model (CONTRACT §8, ModelPriceSet). The five
// prices are decimal text in US dollars for a million tokens, from 0 to 10000 with at most
// three decimal places: "3.75", "0.30". All five are required, since a missing price would read
// as free. EffectiveFrom is a YYYY-MM-DD day in UTC, today when empty.
type ModelPriceSetRequest struct {
	Model             string `json:"model"`
	EffectiveFrom     string `json:"effective_from,omitempty"`
	InputPrice        string `json:"input_price"`
	OutputPrice       string `json:"output_price"`
	CacheReadPrice    string `json:"cache_read_price"`
	CacheWrite5mPrice string `json:"cache_write_5m_price"`
	CacheWrite1hPrice string `json:"cache_write_1h_price"`
}

// ModelPrice is one price row: what ModelPriceSet returns, and what model_price_list lists. The
// prices are decimal text in US dollars for a million tokens, as ModelPriceSet takes them.
type ModelPrice struct {
	ID                int64     `json:"id"`
	Model             string    `json:"model"`
	EffectiveFrom     string    `json:"effective_from"`
	InputPrice        string    `json:"input_price"`
	OutputPrice       string    `json:"output_price"`
	CacheReadPrice    string    `json:"cache_read_price"`
	CacheWrite5mPrice string    `json:"cache_write_5m_price"`
	CacheWrite1hPrice string    `json:"cache_write_1h_price"`
	SetBy             string    `json:"set_by"`
	SetAt             time.Time `json:"set_at"`
}

// ModelPriceListRequest asks for price rows, newest first. Model, when set, limits the list and
// the unpriced models to that exact name.
type ModelPriceListRequest struct {
	Model  string `json:"model,omitempty"`
	Limit  int    `json:"limit,omitempty"` // default 20
	Cursor string `json:"cursor,omitempty"`
}

// UnpricedModel is a model with at least one message that has no locked price: how many
// messages, and the sum of their five counts (CONTRACT §8.1, model_price_list).
type UnpricedModel struct {
	Model    string `json:"model"`
	Messages int64  `json:"messages"`
	Tokens   int64  `json:"tokens"`
}

// ModelPriceList is a page of price rows, newest first (by set_at, then id, descending).
// Unpriced is on the first page only, and is left out when no model lacks a price.
type ModelPriceList struct {
	Prices   []ModelPrice    `json:"prices"`
	Next     string          `json:"next,omitempty"`
	Unpriced []UnpricedModel `json:"unpriced,omitempty"`
}

// UsageSummaryRequest asks for token counts and cost, grouped (CONTRACT §8.1, usage_summary).
// Project and TaskID narrow the usage; From and To are inclusive YYYY-MM-DD UTC days matched
// to the UTC day of each message's occurred_at. GroupBy is one to three of task, step, model,
// harness, agent_type and day, none repeated, and is ["model"] when empty. The call pages by
// number alone: Limit (default 20) and Offset (0 or more), with no cursor.
type UsageSummaryRequest struct {
	Project string   `json:"project,omitempty"`
	TaskID  string   `json:"task_id,omitempty"`
	From    string   `json:"from,omitempty"`
	To      string   `json:"to,omitempty"`
	GroupBy []string `json:"group_by,omitempty"`
	Limit   int      `json:"limit,omitempty"`
	Offset  int      `json:"offset,omitempty"`
}

// UsageFigures is the counts and cost of a set of messages. Cost is US dollars as decimal text
// with nine decimal places, and is left out when no message of the set has a locked price, so a
// group with no price is never read as free. UnpricedMessages is how many messages had none.
type UsageFigures struct {
	Messages           int64  `json:"messages"`
	InputTokens        int64  `json:"input_tokens"`
	OutputTokens       int64  `json:"output_tokens"`
	CacheReadTokens    int64  `json:"cache_read_tokens"`
	CacheWrite5mTokens int64  `json:"cache_write_5m_tokens"`
	CacheWrite1hTokens int64  `json:"cache_write_1h_tokens"`
	Cost               string `json:"cost,omitempty"`
	UnpricedMessages   int64  `json:"unpriced_messages"`
}

// LockedPrice is the price a task locked for a model: the price row, the five prices as
// ModelPrice gives them, and when the lock was made (CONTRACT §8.1, usage_summary).
type LockedPrice struct {
	PriceID           int64     `json:"price_id"`
	InputPrice        string    `json:"input_price"`
	OutputPrice       string    `json:"output_price"`
	CacheReadPrice    string    `json:"cache_read_price"`
	CacheWrite5mPrice string    `json:"cache_write_5m_price"`
	CacheWrite1hPrice string    `json:"cache_write_1h_price"`
	LockedAt          time.Time `json:"locked_at"`
}

// UsageSummaryRow is one group of a summary. It has a field for each key of group_by, and a
// field whose value is null is left out: a row with no task_id is the usage with no task, one
// with no step_id the usage with no step, and one with no agent_type the main session's. A step
// key names step_id, step_number (the number the task shows now) and step_title, and the step's
// task_id too. Price is set only on a row grouped by model and by task, or by model with a
// task filter, whose task has a lock for the model.
type UsageSummaryRow struct {
	TaskID     *string `json:"task_id,omitempty"`
	StepID     *int64  `json:"step_id,omitempty"`
	StepNumber *int64  `json:"step_number,omitempty"`
	StepTitle  *string `json:"step_title,omitempty"`
	Model      *string `json:"model,omitempty"`
	Harness    *string `json:"harness,omitempty"`
	AgentType  *string `json:"agent_type,omitempty"`
	Day        *string `json:"day,omitempty"`
	UsageFigures
	Price *LockedPrice `json:"price,omitempty"`
}

// UsageSummary is a page of groups, the figures over every message that matches the filters,
// and the number of groups in all, counted in the same snapshot as the page.
type UsageSummary struct {
	Currency string            `json:"currency"`
	Rows     []UsageSummaryRow `json:"rows"`
	Totals   UsageFigures      `json:"totals"`
	Total    int               `json:"total"`
}

// formatPrice writes a price held as nano-US dollars for one token as US dollars for a million
// tokens: nano divided by 1,000, with two decimal places and a third only when it is not zero
// ("3.75", "0.30", "1.005"). Every price with up to three decimal places comes back as it was
// written, up to a trailing zero.
func formatPrice(nano int64) string {
	whole, frac := nano/1000, nano%1000
	if frac%10 == 0 {
		return fmt.Sprintf("%d.%02d", whole, frac/10)
	}
	return fmt.Sprintf("%d.%03d", whole, frac)
}

// formatNanoUSD writes a cost held as nano-US dollars as US dollars with nine decimal places
// ("412.318807500"). The cost is a big integer, so it is exact whatever its size. n is never
// negative.
func formatNanoUSD(n *big.Int) string {
	whole, frac := new(big.Int).QuoRem(n, big.NewInt(1_000_000_000), new(big.Int))
	return fmt.Sprintf("%s.%09d", whole.String(), frac.Int64())
}

// priceFromRow converts a stored price row to the core form.
func priceFromRow(r store.ModelPriceRow) ModelPrice {
	return ModelPrice{
		ID: r.ID, Model: r.Model, EffectiveFrom: r.EffectiveFrom,
		InputPrice: formatPrice(r.Price.Input), OutputPrice: formatPrice(r.Price.Output),
		CacheReadPrice: formatPrice(r.Price.CacheRead), CacheWrite5mPrice: formatPrice(r.Price.CacheWrite5m),
		CacheWrite1hPrice: formatPrice(r.Price.CacheWrite1h), SetBy: r.SetBy, SetAt: r.SetAt,
	}
}

// figuresFromStore converts the store's figures: the counts as they are, and the cost, when
// there is one, as US dollars text.
func figuresFromStore(f store.UsageFigures) UsageFigures {
	out := UsageFigures{
		Messages: f.Messages, InputTokens: f.Counts.Input, OutputTokens: f.Counts.Output,
		CacheReadTokens: f.Counts.CacheRead, CacheWrite5mTokens: f.Counts.CacheWrite5m,
		CacheWrite1hTokens: f.Counts.CacheWrite1h, UnpricedMessages: f.UnpricedMessages,
	}
	if f.CostNano != nil {
		out.Cost = formatNanoUSD(f.CostNano)
	}
	return out
}

// summaryRowFromStore converts one group of the store's summary.
func summaryRowFromStore(r store.UsageRow) UsageSummaryRow {
	out := UsageSummaryRow{
		TaskID: r.Key.TaskID, StepID: r.Key.StepID, StepNumber: r.Key.StepNumber, StepTitle: r.Key.StepTitle,
		Model: r.Key.Model, Harness: r.Key.Harness, AgentType: r.Key.AgentType, Day: r.Key.Day,
		UsageFigures: figuresFromStore(r.UsageFigures),
	}
	if p := r.Price; p != nil {
		out.Price = &LockedPrice{
			PriceID: p.PriceID, InputPrice: formatPrice(p.Price.Input), OutputPrice: formatPrice(p.Price.Output),
			CacheReadPrice: formatPrice(p.Price.CacheRead), CacheWrite5mPrice: formatPrice(p.Price.CacheWrite5m),
			CacheWrite1hPrice: formatPrice(p.Price.CacheWrite1h), LockedAt: p.LockedAt,
		}
	}
	return out
}
