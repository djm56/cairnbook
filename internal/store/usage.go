package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"strings"
	"time"
)

// Token usage and the per-task price lock (docs/DESIGN.md §3.8, docs/CONTRACT.md §4 usage_report,
// §8 ModelPriceSet, model_price_list and usage_summary, §9 items 64 to 79).
//
// The store holds no clock. A write that needs "today" or "now" takes a clock, a function core
// supplies, and calls it once, inside the transaction, after WithTx holds the write lock. Reading
// the time before the lock would let a call that waited for the lock use a stale day: a report
// could miss a price added meanwhile. A test passes a fixed clock and so picks the day, and nothing
// depends on the wall clock near midnight. "Today" is the UTC day of that reading.

// Clock returns the current time. RecordUsage and AddModelPrice call it once, inside the caller's
// write transaction, so the reading is taken after the write lock is held.
type Clock func() time.Time

// dayLayout is the form of a price's effective_from and of a day in a filter: a UTC calendar day.
const dayLayout = "2006-01-02"

// MaxUsageCount is the largest token count of one kind that a usage row may hold (CONTRACT §4).
const MaxUsageCount = 1_000_000_000

// MaxPriceNano is the largest price, in nano-US dollars for one token, that a price row may
// hold: 10,000 US dollars for a million tokens (CONTRACT §8, ModelPriceSet).
const MaxPriceNano = 10_000_000

// ErrPriceInFuture is returned, wrapped, by AddModelPrice for an effective_from after today (UTC).
// Its text is the fixed reason CONTRACT §8 gives, so core can pass it on unchanged.
var ErrPriceInFuture = errors.New("effective_from must not be after today (UTC)")

// ErrPriceBackdated is returned, wrapped, by AddModelPrice for an effective_from earlier than the
// latest effective_from the model already has. Its text is the fixed reason CONTRACT §8 gives.
var ErrPriceBackdated = errors.New("effective_from must not be earlier than the latest price date for this model")

// UsageOutcome is what RecordUsage did with one record, in the words of CONTRACT §4.
type UsageOutcome string

// The four outcomes of a usage record.
const (
	// UsageAccepted: the record made a new row.
	UsageAccepted UsageOutcome = "accepted"
	// UsageUpdated: the record replaced the counts of a row of the caller's project.
	UsageUpdated UsageOutcome = "updated"
	// UsageIgnored: the id is held, and nothing changed.
	UsageIgnored UsageOutcome = "ignored"
	// UsageRejected: the record broke a rule of the table and was not written.
	UsageRejected UsageOutcome = "rejected"
)

// UsageCounts is the five token counts of one message, or the sum of several.
type UsageCounts struct {
	Input        int64
	Output       int64
	CacheRead    int64
	CacheWrite5m int64
	CacheWrite1h int64
}

// inRange reports whether every count is from 0 to MaxUsageCount, the range the table allows.
func (c UsageCounts) inRange() bool {
	for _, n := range []int64{c.Input, c.Output, c.CacheRead, c.CacheWrite5m, c.CacheWrite1h} {
		if n < 0 || n > MaxUsageCount {
			return false
		}
	}
	return true
}

// add returns c plus o, or an error when a count would overflow int64. SQLite raises the same
// error from SUM, so a figure is never wrapped into a wrong one.
func (c UsageCounts) add(o UsageCounts) (UsageCounts, error) {
	var out UsageCounts
	var err error
	if out.Input, err = addInt64(c.Input, o.Input); err != nil {
		return UsageCounts{}, err
	}
	if out.Output, err = addInt64(c.Output, o.Output); err != nil {
		return UsageCounts{}, err
	}
	if out.CacheRead, err = addInt64(c.CacheRead, o.CacheRead); err != nil {
		return UsageCounts{}, err
	}
	if out.CacheWrite5m, err = addInt64(c.CacheWrite5m, o.CacheWrite5m); err != nil {
		return UsageCounts{}, err
	}
	if out.CacheWrite1h, err = addInt64(c.CacheWrite1h, o.CacheWrite1h); err != nil {
		return UsageCounts{}, err
	}
	return out, nil
}

// addInt64 returns a+b, or an error on overflow. Both operands are never negative here.
func addInt64(a, b int64) (int64, error) {
	if a > 1<<63-1-b {
		return 0, errors.New("store: usage sum: integer overflow")
	}
	return a + b, nil
}

// PriceNano is the five prices of a model, each an integer count of nano-US dollars for one token
// (DESIGN §3.8).
type PriceNano struct {
	Input        int64
	Output       int64
	CacheRead    int64
	CacheWrite5m int64
	CacheWrite1h int64
}

// inRange reports whether every price is from 0 to MaxPriceNano, the range the table allows.
func (p PriceNano) inRange() bool {
	for _, n := range []int64{p.Input, p.Output, p.CacheRead, p.CacheWrite5m, p.CacheWrite1h} {
		if n < 0 || n > MaxPriceNano {
			return false
		}
	}
	return true
}

// Cost returns the cost, in nano-US dollars, of counts at price p: each count times its price,
// the two cache-write counts by their own prices, with nothing priced twice. The sum is a
// math/big integer, so it cannot overflow however many messages the counts stand for.
func (p PriceNano) Cost(c UsageCounts) *big.Int {
	total := new(big.Int)
	for _, pair := range [][2]int64{
		{c.Input, p.Input}, {c.Output, p.Output}, {c.CacheRead, p.CacheRead},
		{c.CacheWrite5m, p.CacheWrite5m}, {c.CacheWrite1h, p.CacheWrite1h},
	} {
		total.Add(total, new(big.Int).Mul(big.NewInt(pair[0]), big.NewInt(pair[1])))
	}
	return total
}

// UsageRecord is one message's usage as the caller reports it: ids, a model, five counts and the
// message's own time. It has no field for text, a path, a task or a step (CONTRACT §9 item 64).
type UsageRecord struct {
	MessageID  string
	Model      string
	SessionID  string
	AgentID    string // "" for the main session
	AgentType  string // "" for the main session
	Counts     UsageCounts
	OccurredAt time.Time
}

// valid reports whether the record fits the table: the three required texts are not empty, every
// count is in range, and the time is set. Core checks each field with its own reason (CONTRACT
// §4); this is the store's backstop, so a record that would break a CHECK constraint is rejected
// alone instead of aborting the whole transaction.
func (r UsageRecord) valid() bool {
	return r.MessageID != "" && r.Model != "" && r.SessionID != "" && r.Counts.inRange() && !r.OccurredAt.IsZero()
}

// UsageReport is one usage_report call for RecordUsage.
type UsageReport struct {
	Project    string        // the caller's project; its row must exist (core's EnsureProject)
	Harness    string        // the caller's client name, for example claude-code
	RecordedBy string        // <project>:<agent>
	Clock      Clock         // the server's clock, read once inside the transaction: recorded_at, locked_at and "today" for the price in force
	Records    []UsageRecord // in the order given; an id that repeats is handled as if sent in two calls
}

// UsageResult is what RecordUsage did. Outcomes has one entry for each record, in order. The four
// counts add up to the number of records. TaskID and StepID name what this call's new rows were
// attributed to: TaskID is empty when the call made no new row or the rows are unattributed, and
// StepID is nil when no step was active.
type UsageResult struct {
	Outcomes []UsageOutcome
	Accepted int
	Updated  int
	Ignored  int
	Rejected int
	TaskID   string
	StepID   *int64
}

// RecordUsage writes the records of one usage_report call (CONTRACT §4, §9 items 65 to 70, 77, 78).
//
// A new id makes a row, attributed now: its task is the project's active task (the one started
// last when there are several), and its step that task's active step (the one started last). A
// pending step does not count. With no active task the row has neither. In the same transaction,
// a row with a task gets that task's price lock for its model if the task has none, and a row
// with no task gets the model's price in force as its price_id. The price in force is the latest
// row of the model whose effective_from is on or before today (UTC), the higher id on a tie. A
// model with no such price makes no lock and no price_id: its tokens are unpriced until
// AddModelPrice adds one.
//
// An id already held changes nothing unless it is held by Project and the record's output tokens
// are larger: then all five counts are replaced together, and nothing else about the row moves,
// no lock is made and no price is set. A held id of another project is ignored, whatever its
// counts. A record that fits no row of the table is rejected and not written.
//
// Write function: call it through WithTx, so every row, lock and price_id of the call commits
// together or not at all. The write lock WithTx takes is what makes two racing reports for one
// task and model produce one lock: the second finds the first's. r.Clock is called once, here,
// inside that transaction, so the day used for the price in force is read after the lock is held.
// A nil r.Clock is an error.
func RecordUsage(ctx context.Context, q Querier, r UsageReport) (UsageResult, error) {
	if r.Clock == nil {
		return UsageResult{}, errors.New("store: record usage: clock is required")
	}
	now := r.Clock()
	res := UsageResult{Outcomes: make([]UsageOutcome, 0, len(r.Records))}
	today := now.UTC().Format(dayLayout)
	var attributed bool
	var taskID string
	var stepID *int64
	for i, rec := range r.Records {
		outcome, err := recordOne(ctx, q, r, rec, now, today, &attributed, &taskID, &stepID)
		if err != nil {
			return UsageResult{}, fmt.Errorf("store: record usage %d: %w", i, err)
		}
		res.Outcomes = append(res.Outcomes, outcome)
		switch outcome {
		case UsageAccepted:
			res.Accepted++
		case UsageUpdated:
			res.Updated++
		case UsageIgnored:
			res.Ignored++
		default:
			res.Rejected++
		}
	}
	if res.Accepted > 0 {
		res.TaskID, res.StepID = taskID, stepID
	}
	return res, nil
}

// recordOne handles one record of RecordUsage. attributed, taskID and stepID are the call's
// attribution, looked up when the first new row needs it and reused for the rest, since one
// transaction sees one active task. now is the one clock reading of the call, and today its UTC day.
func recordOne(ctx context.Context, q Querier, r UsageReport, rec UsageRecord, now time.Time, today string,
	attributed *bool, taskID *string, stepID **int64) (UsageOutcome, error) {
	if !rec.valid() {
		return UsageRejected, nil
	}
	var heldProject string
	var heldOutput int64
	err := q.QueryRowContext(ctx, `SELECT project, output_tokens FROM token_usage WHERE message_id = ?`,
		rec.MessageID).Scan(&heldProject, &heldOutput)
	switch {
	case err == nil:
		if heldProject != r.Project || rec.Counts.Output <= heldOutput {
			return UsageIgnored, nil
		}
		_, err := q.ExecContext(ctx, `UPDATE token_usage SET input_tokens = ?, output_tokens = ?,
			cache_read_tokens = ?, cache_write_5m_tokens = ?, cache_write_1h_tokens = ?
			WHERE message_id = ? AND project = ?`,
			rec.Counts.Input, rec.Counts.Output, rec.Counts.CacheRead, rec.Counts.CacheWrite5m,
			rec.Counts.CacheWrite1h, rec.MessageID, r.Project)
		if err != nil {
			return "", fmt.Errorf("update counts: %w", err)
		}
		return UsageUpdated, nil
	case !errors.Is(err, sql.ErrNoRows):
		return "", fmt.Errorf("read held row: %w", err)
	}

	if !*attributed {
		t, s, err := activeAttribution(ctx, q, r.Project)
		if err != nil {
			return "", err
		}
		*attributed, *taskID, *stepID = true, t, s
	}
	var priceID any // set on a row with no task only
	if *taskID == "" {
		id, err := priceInForce(ctx, q, rec.Model, today)
		if err != nil {
			return "", err
		}
		if id != 0 {
			priceID = id
		}
	}
	var step any
	if *stepID != nil {
		step = **stepID
	}
	_, err = q.ExecContext(ctx, `INSERT INTO token_usage
		(project, session_id, message_id, model, agent_id, agent_type, harness, task_id, step_id, price_id,
		 input_tokens, output_tokens, cache_read_tokens, cache_write_5m_tokens, cache_write_1h_tokens,
		 occurred_at, recorded_at, recorded_by)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		r.Project, rec.SessionID, rec.MessageID, rec.Model, textOrNil(rec.AgentID), textOrNil(rec.AgentType),
		r.Harness, textOrNil(*taskID), step, priceID,
		rec.Counts.Input, rec.Counts.Output, rec.Counts.CacheRead, rec.Counts.CacheWrite5m, rec.Counts.CacheWrite1h,
		formatTime(rec.OccurredAt), formatTime(now), r.RecordedBy)
	if err != nil {
		return "", fmt.Errorf("insert row: %w", err)
	}
	if *taskID != "" {
		if err := ensureLock(ctx, q, *taskID, rec.Model, today, r.RecordedBy, now); err != nil {
			return "", err
		}
	}
	return UsageAccepted, nil
}

// activeAttribution returns the project's active task and that task's active step, as a report
// attributes a new row: the task started last (task_current's choice), then its step started last.
// A task is "" when none is active, and a step is nil when the task has no active step.
func activeAttribution(ctx context.Context, q Querier, project string) (string, *int64, error) {
	var taskID string
	err := q.QueryRowContext(ctx, `SELECT id FROM tasks WHERE project = ? AND status = 'active'
		ORDER BY started_at IS NULL, started_at DESC, updated_at DESC, id DESC LIMIT 1`, project).Scan(&taskID)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil, nil
	}
	if err != nil {
		return "", nil, fmt.Errorf("find active task: %w", err)
	}
	var step int64
	err = q.QueryRowContext(ctx, `SELECT id FROM steps WHERE task_id = ? AND status = 'active'
		ORDER BY started_at IS NULL, started_at DESC, position DESC, id DESC LIMIT 1`, taskID).Scan(&step)
	if errors.Is(err, sql.ErrNoRows) {
		return taskID, nil, nil
	}
	if err != nil {
		return "", nil, fmt.Errorf("find active step: %w", err)
	}
	return taskID, &step, nil
}

// priceInForce returns the id of the price row of model in force on day: the latest effective_from
// on or before day, the higher id on a tie. It returns 0 when the model has no such row.
func priceInForce(ctx context.Context, q Querier, model, day string) (int64, error) {
	var id int64
	err := q.QueryRowContext(ctx, `SELECT id FROM model_prices WHERE model = ? AND effective_from <= ?
		ORDER BY effective_from DESC, id DESC LIMIT 1`, model, day).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil
	}
	if err != nil {
		return 0, fmt.Errorf("find price in force for %s: %w", model, err)
	}
	return id, nil
}

// ensureLock makes the lock of (taskID, model) to the price in force on day, unless the task has
// one already or the model has no price. An existing lock is never replaced.
func ensureLock(ctx context.Context, q Querier, taskID, model, day, by string, now time.Time) error {
	var have int
	if err := q.QueryRowContext(ctx, `SELECT COUNT(*) FROM task_price_locks WHERE task_id = ? AND model = ?`,
		taskID, model).Scan(&have); err != nil {
		return fmt.Errorf("read lock of %s: %w", taskID, err)
	}
	if have > 0 {
		return nil
	}
	id, err := priceInForce(ctx, q, model, day)
	if err != nil || id == 0 {
		return err
	}
	if _, err := q.ExecContext(ctx, `INSERT INTO task_price_locks (task_id, model, price_id, locked_at, locked_by)
		VALUES (?, ?, ?, ?, ?)`, taskID, model, id, formatTime(now), by); err != nil {
		return fmt.Errorf("lock %s for %s: %w", taskID, model, err)
	}
	return nil
}

// ModelPriceRow is one row of model_prices. EffectiveFrom is a UTC day, YYYY-MM-DD. SetAt is the
// server time the row was added; AddModelPrice sets it, and a caller's value is ignored.
type ModelPriceRow struct {
	ID            int64
	Model         string
	EffectiveFrom string
	Price         PriceNano
	SetBy         string
	SetAt         time.Time
}

// PriceAdded is what AddModelPrice did: the row it added, how many tasks it locked to that row,
// and how many rows of usage with no task it priced with it.
type PriceAdded struct {
	Price       ModelPriceRow
	TasksLocked int
	RowsPriced  int
}

// AddModelPrice appends a price row for p.Model (CONTRACT §8, ModelPriceSet; §9 items 72 and 78)
// and completes what the row completes, all in the caller's transaction: it locks, to the new row,
// every task that has usage of the model and no lock for it, and sets price_id, to the new row, on
// every usage row of the model that has no task and no price_id. The row is taken even when its
// day is in the past: that is how earlier unpriced usage gets priced. p.ID and p.SetAt are
// ignored: the clock is called once, at the start, inside the caller's transaction, after the write
// lock is held; its reading is the time of the row and of its locks, and gives "today". A nil
// clock is an error.
//
// Both date rules are checked before anything is written, so a refused call leaves no price row,
// no lock and no price_id. A day after today (UTC) returns ErrPriceInFuture. For a model that
// already has a price row, a day earlier than that model's latest effective_from returns
// ErrPriceBackdated; a day equal to it is allowed. A model with no price row may take any past
// day. Both errors are wrapped: match them with errors.Is. The future rule is checked first. A day
// that is not YYYY-MM-DD, a blank model or set_by, or a price outside 0 to MaxPriceNano is an error
// too, but core checks those first, so it is a bug in the caller.
//
// Write function: call it through WithTx.
func AddModelPrice(ctx context.Context, q Querier, p ModelPriceRow, clock Clock) (PriceAdded, error) {
	var zero PriceAdded
	if clock == nil {
		return zero, errors.New("store: add model price: clock is required")
	}
	now := clock()
	if p.Model == "" || p.SetBy == "" {
		return zero, errors.New("store: add model price: model and set_by are required")
	}
	if _, err := time.Parse(dayLayout, p.EffectiveFrom); err != nil || len(p.EffectiveFrom) != len(dayLayout) {
		return zero, fmt.Errorf("store: add model price: effective_from %q is not a YYYY-MM-DD day", p.EffectiveFrom)
	}
	if !p.Price.inRange() {
		return zero, errors.New("store: add model price: a price is outside 0 to 10000000 nano-dollars")
	}
	if p.EffectiveFrom > now.UTC().Format(dayLayout) {
		return zero, fmt.Errorf("store: add model price: %w", ErrPriceInFuture)
	}
	var latest sql.NullString
	if err := q.QueryRowContext(ctx, `SELECT MAX(effective_from) FROM model_prices WHERE model = ?`,
		p.Model).Scan(&latest); err != nil {
		return zero, fmt.Errorf("store: add model price: read latest day of %s: %w", p.Model, err)
	}
	if latest.Valid && p.EffectiveFrom < latest.String {
		return zero, fmt.Errorf("store: add model price: %w", ErrPriceBackdated)
	}

	res, err := q.ExecContext(ctx, `INSERT INTO model_prices
		(model, effective_from, input_price, output_price, cache_read_price, cache_write_5m_price,
		 cache_write_1h_price, set_by, set_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		p.Model, p.EffectiveFrom, p.Price.Input, p.Price.Output, p.Price.CacheRead, p.Price.CacheWrite5m,
		p.Price.CacheWrite1h, p.SetBy, formatTime(now))
	if err != nil {
		return zero, fmt.Errorf("store: add model price: %w", err)
	}
	id, err := res.LastInsertId()
	if err != nil {
		return zero, fmt.Errorf("store: add model price: last id: %w", err)
	}
	p.ID, p.SetAt = id, now.UTC()

	// Lock each task that has usage of this model and no lock for it, to the row just added.
	res, err = q.ExecContext(ctx, `INSERT INTO task_price_locks (task_id, model, price_id, locked_at, locked_by)
		SELECT DISTINCT tu.task_id, tu.model, ?, ?, ? FROM token_usage tu
		 WHERE tu.model = ? AND tu.task_id IS NOT NULL
		   AND NOT EXISTS (SELECT 1 FROM task_price_locks l WHERE l.task_id = tu.task_id AND l.model = tu.model)`,
		id, formatTime(now), p.SetBy, p.Model)
	if err != nil {
		return zero, fmt.Errorf("store: add model price: lock tasks: %w", err)
	}
	locked, err := res.RowsAffected()
	if err != nil {
		return zero, fmt.Errorf("store: add model price: rows affected: %w", err)
	}
	res, err = q.ExecContext(ctx, `UPDATE token_usage SET price_id = ?
		WHERE model = ? AND task_id IS NULL AND price_id IS NULL`, id, p.Model)
	if err != nil {
		return zero, fmt.Errorf("store: add model price: price rows with no task: %w", err)
	}
	priced, err := res.RowsAffected()
	if err != nil {
		return zero, fmt.Errorf("store: add model price: rows affected: %w", err)
	}
	return PriceAdded{Price: p, TasksLocked: int(locked), RowsPriced: int(priced)}, nil
}

// modelPriceColumns is the column list of every price read, in scanModelPrice's order.
const modelPriceColumns = `id, model, effective_from, input_price, output_price, cache_read_price,
	cache_write_5m_price, cache_write_1h_price, set_by, set_at`

// scanModelPrice reads one price row in modelPriceColumns order.
func scanModelPrice(r rowScanner) (ModelPriceRow, error) {
	var p ModelPriceRow
	var setAt string
	if err := r.Scan(&p.ID, &p.Model, &p.EffectiveFrom, &p.Price.Input, &p.Price.Output, &p.Price.CacheRead,
		&p.Price.CacheWrite5m, &p.Price.CacheWrite1h, &p.SetBy, &setAt); err != nil {
		return p, err
	}
	var err error
	if p.SetAt, err = parseTime(setAt); err != nil {
		return p, fmt.Errorf("price %d set_at: %w", p.ID, err)
	}
	return p, nil
}

// GetModelPrice returns price row id, or ErrNotFound (wrapped) when there is none.
//
// Read function: call it on s, or inside a transaction.
func GetModelPrice(ctx context.Context, q Querier, id int64) (ModelPriceRow, error) {
	p, err := scanModelPrice(q.QueryRowContext(ctx, `SELECT `+modelPriceColumns+` FROM model_prices WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return p, fmt.Errorf("store: price %d: %w", id, ErrNotFound)
	}
	if err != nil {
		return p, fmt.Errorf("store: get price %d: %w", id, err)
	}
	return p, nil
}

// ModelPriceKey is the position of a price in ListModelPrices: its set_at and id. Pass the last
// row of one page as the After key of the next.
type ModelPriceKey struct {
	SetAt time.Time
	ID    int64
}

// ListModelPrices returns up to limit price rows, newest first (set_at, then id, descending), and
// reports whether more follow. model, when not empty, limits the list to that exact name. after,
// when set, starts the list below that key (keyset paging). limit must be at least 1.
//
// Read function: call it on s, or inside a read transaction.
func ListModelPrices(ctx context.Context, q Querier, model string, after *ModelPriceKey, limit int) ([]ModelPriceRow, bool, error) {
	if limit < 1 {
		return nil, false, fmt.Errorf("store: list prices: limit %d is below 1", limit)
	}
	query := `SELECT ` + modelPriceColumns + ` FROM model_prices WHERE 1 = 1`
	var args []any
	if model != "" {
		query += ` AND model = ?`
		args = append(args, model)
	}
	if after != nil {
		query += ` AND (set_at, id) < (?, ?)`
		args = append(args, formatTime(after.SetAt), after.ID)
	}
	query += ` ORDER BY set_at DESC, id DESC LIMIT ?`
	args = append(args, limit+1)
	rows, err := q.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, false, fmt.Errorf("store: list prices: %w", err)
	}
	defer rows.Close()
	var out []ModelPriceRow
	for rows.Next() {
		p, err := scanModelPrice(rows)
		if err != nil {
			return nil, false, fmt.Errorf("store: list prices: %w", err)
		}
		out = append(out, p)
	}
	if err := rows.Err(); err != nil {
		return nil, false, fmt.Errorf("store: list prices: %w", err)
	}
	more := len(out) > limit
	if more {
		out = out[:limit]
	}
	return out, more, nil
}

// UnpricedModel is a model with messages that have no locked price: how many messages, and the sum
// of their five counts.
type UnpricedModel struct {
	Model    string
	Messages int64
	Tokens   int64
}

// UnpricedModels returns the models that have at least one message with no locked price (CONTRACT
// §8.1, model_price_list), most messages first and then by name, at most limit of them. A message
// of a task is unpriced when the task has no lock for its model, and a message with no task when
// it has no price_id. model, when not empty, limits the list to that exact name.
//
// Read function: call it on s, or inside a read transaction, so it agrees with ListModelPrices.
func UnpricedModels(ctx context.Context, q Querier, model string, limit int) ([]UnpricedModel, error) {
	if limit < 1 {
		return nil, fmt.Errorf("store: unpriced models: limit %d is below 1", limit)
	}
	query := `SELECT tu.model, COUNT(*),
			SUM(tu.input_tokens + tu.output_tokens + tu.cache_read_tokens + tu.cache_write_5m_tokens + tu.cache_write_1h_tokens)
		FROM token_usage tu
		LEFT JOIN task_price_locks l ON l.task_id = tu.task_id AND l.model = tu.model
		WHERE COALESCE(l.price_id, tu.price_id) IS NULL`
	var args []any
	if model != "" {
		query += ` AND tu.model = ?`
		args = append(args, model)
	}
	query += ` GROUP BY tu.model ORDER BY COUNT(*) DESC, tu.model LIMIT ?`
	args = append(args, limit)
	rows, err := q.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("store: unpriced models: %w", err)
	}
	defer rows.Close()
	var out []UnpricedModel
	for rows.Next() {
		var u UnpricedModel
		if err := rows.Scan(&u.Model, &u.Messages, &u.Tokens); err != nil {
			return nil, fmt.Errorf("store: unpriced models: %w", err)
		}
		out = append(out, u)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("store: unpriced models: %w", err)
	}
	return out, nil
}

// TaskPriceLock is one row of task_price_locks: the price a task uses for a model, for good.
type TaskPriceLock struct {
	TaskID   string
	Model    string
	PriceID  int64
	LockedAt time.Time
	LockedBy string
}

// GetTaskPriceLock returns the lock of (taskID, model), or ErrNotFound (wrapped) when the task has
// none. Core checks the task's project first, with GetTask.
//
// Read function: call it on s, or inside a transaction.
func GetTaskPriceLock(ctx context.Context, q Querier, taskID, model string) (TaskPriceLock, error) {
	var l TaskPriceLock
	var at string
	err := q.QueryRowContext(ctx, `SELECT task_id, model, price_id, locked_at, locked_by
		FROM task_price_locks WHERE task_id = ? AND model = ?`, taskID, model).
		Scan(&l.TaskID, &l.Model, &l.PriceID, &at, &l.LockedBy)
	if errors.Is(err, sql.ErrNoRows) {
		return l, fmt.Errorf("store: price lock of %s for %s: %w", taskID, model, ErrNotFound)
	}
	if err != nil {
		return l, fmt.Errorf("store: get price lock of %s: %w", taskID, err)
	}
	if l.LockedAt, err = parseTime(at); err != nil {
		return l, fmt.Errorf("store: price lock of %s locked_at: %w", taskID, err)
	}
	return l, nil
}

// The group keys of a usage summary (CONTRACT §8.1, usage_summary).
const (
	GroupTask      = "task"
	GroupStep      = "step"
	GroupModel     = "model"
	GroupHarness   = "harness"
	GroupAgentType = "agent_type"
	GroupDay       = "day"
)

// UsageFilter narrows and groups UsageSummary. Project and TaskID, when not empty, limit the
// usage to that exact project and task. From and To, when not empty, are inclusive YYYY-MM-DD
// UTC days, matched to the UTC day of each message's occurred_at. GroupBy is one to three of the
// Group constants, none repeated. Limit is at least 1 and Offset is 0 or more: the page of groups.
// Core checks the project, the task and the days, and a bad group, limit or offset is an error here.
type UsageFilter struct {
	Project string
	TaskID  string
	From    string
	To      string
	GroupBy []string
	Limit   int
	Offset  int
}

// UsageKey holds the value of each group key a row was grouped by. A field is nil when its key was
// not asked for, and also when its value is null: a null TaskID is the usage with no task, a null
// StepID the usage with no step, and a null AgentType the main session's. For the step key,
// StepNumber and StepTitle are the step's number as the task shows it now and its title, and
// TaskID is the step's task (unless the task key was asked for too, where it is that key).
type UsageKey struct {
	TaskID     *string
	StepID     *int64
	StepNumber *int64
	StepTitle  *string
	Model      *string
	Harness    *string
	AgentType  *string
	Day        *string
}

// UsageFigures is the counts and cost of a set of messages. CostNano is the exact cost, in
// nano-US dollars, of the messages that have a locked price, and is nil when none has: a cost is
// never reported as zero for usage with no price. UnpricedMessages is how many messages had none.
type UsageFigures struct {
	Messages         int64
	Counts           UsageCounts
	CostNano         *big.Int
	UnpricedMessages int64
}

// LockedPrice is the price a task locked for a model: the row, and when it was locked.
type LockedPrice struct {
	PriceID  int64
	Price    PriceNano
	LockedAt time.Time
}

// UsageRow is one group of a usage summary. Price is set only on a row grouped by model and by
// task (or by model with a task filter) whose task has a lock for the model: elsewhere one row
// can hold messages of more than one locked price.
type UsageRow struct {
	Key   UsageKey
	Price *LockedPrice
	UsageFigures
}

// UsageSummaryResult is a page of groups, the figures over every message that matches the filter,
// and the number of groups in all.
type UsageSummaryResult struct {
	Rows   []UsageRow
	Totals UsageFigures
	Total  int
}

// usageKeyDef describes how a group key is read: the base columns it adds, and its ORDER BY terms.
type usageKeyDef struct {
	cols  func(hasTask bool) []string // "expr AS alias" selections of the base CTE
	order string                      // ORDER BY terms over the aliases; null sorts last
}

// usageKeys maps each group key to its definition. The aliases are k_task, k_step, k_model,
// k_harness, k_agent_type and k_day. The step's number and title are not columns of the base: they
// are read for the page's step groups only, by fillSteps.
var usageKeys = map[string]usageKeyDef{
	GroupTask: {func(bool) []string { return []string{"tu.task_id AS k_task"} }, "(k_task IS NULL), k_task"},
	GroupStep: {func(hasTask bool) []string {
		// The task comes from the step, so a row with no step has no task either: grouping by step
		// alone makes one group of the rows with no step.
		cols := []string{"tu.step_id AS k_step"}
		if !hasTask {
			cols = append(cols, "st.task_id AS k_task")
		}
		return cols
	}, "(k_step IS NULL), k_step"},
	GroupModel:     {func(bool) []string { return []string{"tu.model AS k_model"} }, "(k_model IS NULL), k_model"},
	GroupHarness:   {func(bool) []string { return []string{"tu.harness AS k_harness"} }, "(k_harness IS NULL), k_harness"},
	GroupAgentType: {func(bool) []string { return []string{"tu.agent_type AS k_agent_type"} }, "(k_agent_type IS NULL), k_agent_type"},
	// occurred_at is stored in UTC in a fixed-width form, so its first ten bytes are the UTC day.
	GroupDay: {func(bool) []string { return []string{"substr(tu.occurred_at, 1, 10) AS k_day"} }, "(k_day IS NULL), k_day DESC"},
}

// usageQuery builds the SQL pieces shared by the summary's three reads for filter f: the WITH
// clause that defines base, the key columns the groups are made of, the ORDER BY of the groups,
// and the arguments of the WITH clause. base has one row for each message, with its key columns,
// the price id it is costed at (pid: its task's lock, or for a message with no task its own
// price_id, never a price chosen by occurred_at), that price's five numbers, and when the task's
// lock was made (null with no lock).
func usageQuery(f UsageFilter) (with string, cols []string, order string, args []any, err error) {
	if n := len(f.GroupBy); n < 1 || n > 3 {
		return "", nil, "", nil, fmt.Errorf("store: usage summary: group_by has %d keys, want 1 to 3", n)
	}
	seen := map[string]bool{}
	hasTask, hasStep := false, false
	for _, g := range f.GroupBy {
		if _, ok := usageKeys[g]; !ok || seen[g] {
			return "", nil, "", nil, fmt.Errorf("store: usage summary: group_by key %q is unknown or repeated", g)
		}
		seen[g] = true
		hasTask = hasTask || g == GroupTask
		hasStep = hasStep || g == GroupStep
	}
	if f.Limit < 1 || f.Offset < 0 {
		return "", nil, "", nil, fmt.Errorf("store: usage summary: limit %d or offset %d out of range", f.Limit, f.Offset)
	}
	var sel, orderTerms []string
	for _, g := range f.GroupBy {
		def := usageKeys[g]
		sel = append(sel, def.cols(hasTask)...)
		orderTerms = append(orderTerms, def.order)
	}
	for _, c := range sel {
		cols = append(cols, c[strings.LastIndex(c, " AS ")+len(" AS "):])
	}
	from := `token_usage tu`
	if hasStep {
		from += ` LEFT JOIN steps st ON st.id = tu.step_id`
	}
	where := `1 = 1`
	if f.Project != "" {
		where += ` AND tu.project = ?`
		args = append(args, f.Project)
	}
	if f.TaskID != "" {
		where += ` AND tu.task_id = ?`
		args = append(args, f.TaskID)
	}
	if f.From != "" {
		where += ` AND substr(tu.occurred_at, 1, 10) >= ?`
		args = append(args, f.From)
	}
	if f.To != "" {
		where += ` AND substr(tu.occurred_at, 1, 10) <= ?`
		args = append(args, f.To)
	}
	keySel := ""
	if len(sel) > 0 {
		keySel = strings.Join(sel, ", ") + ", "
	}
	with = `WITH base AS (SELECT ` + keySel + `COALESCE(l.price_id, tu.price_id) AS pid,
			l.locked_at AS lk_at, mp.input_price AS p_in, mp.output_price AS p_out, mp.cache_read_price AS p_cr,
			mp.cache_write_5m_price AS p_w5, mp.cache_write_1h_price AS p_w1,
			tu.input_tokens AS c_in, tu.output_tokens AS c_out, tu.cache_read_tokens AS c_cr,
			tu.cache_write_5m_tokens AS c_w5, tu.cache_write_1h_tokens AS c_w1
		FROM ` + from + `
		LEFT JOIN task_price_locks l ON l.task_id = tu.task_id AND l.model = tu.model
		LEFT JOIN model_prices mp ON mp.id = COALESCE(l.price_id, tu.price_id)
		WHERE ` + where + `)`
	return with, cols, strings.Join(orderTerms, ", "), args, nil
}

// usageAgg is the aggregate CTE over base for the given key columns: one row for each group and
// price id, with the message count, the five count sums and the price numbers. The prices are
// the same for every row of one pid, so MAX picks them; so is the lock time, for a group that
// holds one task and one model. Cost is never summed in SQL: a sum of
// costs could overflow int64, which SQLite reports as an error (DESIGN §3.8).
func usageAgg(cols []string) string {
	keys := strings.Join(cols, ", ")
	selKeys, groupBy := "", `pid`
	if keys != "" {
		selKeys, groupBy = keys+", ", keys+`, pid`
	}
	return `agg AS (SELECT ` + selKeys + `pid, COUNT(*) AS msgs,
			SUM(c_in) AS s_in, SUM(c_out) AS s_out, SUM(c_cr) AS s_cr, SUM(c_w5) AS s_w5, SUM(c_w1) AS s_w1,
			MAX(p_in) AS m_in, MAX(p_out) AS m_out, MAX(p_cr) AS m_cr, MAX(p_w5) AS m_w5, MAX(p_w1) AS m_w1,
			MAX(lk_at) AS m_lk
		FROM base GROUP BY ` + groupBy + `)`
}

// usageSplit is one row of the aggregate: the sums of the messages of one group costed at one price.
type usageSplit struct {
	msgs   int64
	counts UsageCounts
	price  *PriceNano // nil: no locked price
	pid    int64      // the price row's id; meaningful only when price is not nil
	lockAt *string    // the stored form of the task lock's locked_at; nil when no lock made the price
}

// scanUsageSplit reads the columns after the key columns of an aggregate row: pid, the message
// count, the five sums, the five prices and the lock time.
func scanUsageSplit(r rowScanner, keyDests []any, tail ...any) (usageSplit, error) {
	var pid sql.NullInt64
	var lk sql.NullString
	var s usageSplit
	var p [5]sql.NullInt64
	dests := append([]any{}, keyDests...)
	dests = append(dests, &pid, &s.msgs, &s.counts.Input, &s.counts.Output, &s.counts.CacheRead,
		&s.counts.CacheWrite5m, &s.counts.CacheWrite1h, &p[0], &p[1], &p[2], &p[3], &p[4], &lk)
	dests = append(dests, tail...)
	if err := r.Scan(dests...); err != nil {
		return s, err
	}
	if pid.Valid {
		s.price = &PriceNano{p[0].Int64, p[1].Int64, p[2].Int64, p[3].Int64, p[4].Int64}
		s.pid = pid.Int64
	}
	if lk.Valid {
		s.lockAt = &lk.String
	}
	return s, nil
}

// add folds one split into f: its messages and counts, and its cost when it has a price, or its
// messages into UnpricedMessages when it has none.
func (f *UsageFigures) add(s usageSplit) error {
	var err error
	if f.Messages, err = addInt64(f.Messages, s.msgs); err != nil {
		return err
	}
	if f.Counts, err = f.Counts.add(s.counts); err != nil {
		return err
	}
	if s.price == nil {
		f.UnpricedMessages, err = addInt64(f.UnpricedMessages, s.msgs)
		return err
	}
	if f.CostNano == nil {
		f.CostNano = new(big.Int)
	}
	f.CostNano.Add(f.CostNano, s.price.Cost(s.counts))
	return nil
}

// UsageSummary returns the token counts and cost of the messages that match f, grouped by f.GroupBy
// (CONTRACT §8.1, usage_summary; §9 items 73 to 78). Each message is costed at its task's locked
// price for its model, or, with no task, at its own price_id: never at a price chosen by
// occurred_at or by today. A message with neither is counted in UnpricedMessages and adds nothing
// to the cost, which stays nil when a group has no priced message.
//
// The rows are ordered by each key in the order given, ascending, but day newest first, a null
// last. Rows are paged by f.Limit and f.Offset over the groups; Total is the number of groups, and
// Totals covers every message that matches, not only the page's. SQL sums the five counts for
// each group and price; the cost is multiplied and added here with math/big, so it never overflows.
// A count sum that overflows int64 is an error.
//
// Read function: call it inside WithReadTx, so the counts, the groups and the locked prices are one
// snapshot. It writes nothing.
func UsageSummary(ctx context.Context, q Querier, f UsageFilter) (UsageSummaryResult, error) {
	var out UsageSummaryResult
	with, cols, order, args, err := usageQuery(f)
	if err != nil {
		return out, err
	}

	var total int
	groupCols := strings.Join(cols, ", ")
	if err := q.QueryRowContext(ctx, with+` SELECT COUNT(*) FROM (SELECT 1 FROM base GROUP BY `+groupCols+`)`,
		args...).Scan(&total); err != nil {
		return out, fmt.Errorf("store: usage summary: count groups: %w", err)
	}
	out.Total = total

	// Totals over every matching message: one split for each price.
	rows, err := q.QueryContext(ctx, with+`, `+usageAgg(nil)+` SELECT * FROM agg`, args...)
	if err != nil {
		return out, fmt.Errorf("store: usage summary: totals: %w", err)
	}
	for rows.Next() {
		s, err := scanUsageSplit(rows, nil)
		if err == nil {
			err = out.Totals.add(s)
		}
		if err != nil {
			rows.Close()
			return out, fmt.Errorf("store: usage summary: totals: %w", err)
		}
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil {
		return out, fmt.Errorf("store: usage summary: totals: %w", err)
	}

	// The page: windowed over the groups, so a group's splits stay together.
	pageArgs := append(append([]any{}, args...), f.Offset, f.Offset+f.Limit)
	rows, err = q.QueryContext(ctx, with+`, `+usageAgg(cols)+`
		SELECT * FROM (SELECT agg.*, DENSE_RANK() OVER (ORDER BY `+order+`) AS r FROM agg)
		WHERE r > ? AND r <= ? ORDER BY r, pid`, pageArgs...)
	if err != nil {
		return out, fmt.Errorf("store: usage summary: page: %w", err)
	}
	defer rows.Close()
	hasTask, hasModel, hasStep := false, false, false
	for _, g := range f.GroupBy {
		hasTask, hasModel, hasStep = hasTask || g == GroupTask, hasModel || g == GroupModel, hasStep || g == GroupStep
	}
	var lastRank int64 = -1
	for rows.Next() {
		var key UsageKey
		dests := keyDests(cols, &key)
		var rank int64
		s, err := scanUsageSplit(rows, dests, &rank)
		if err != nil {
			return out, fmt.Errorf("store: usage summary: page: %w", err)
		}
		if rank != lastRank {
			out.Rows = append(out.Rows, UsageRow{Key: key})
			lastRank = rank
		}
		row := &out.Rows[len(out.Rows)-1]
		if err := row.add(s); err != nil {
			return out, fmt.Errorf("store: usage summary: page: %w", err)
		}
		// The price object: a group of one task and one model has one lock, so its split's price
		// is that lock's, and a split with no lock time has none. No task key means usage with no
		// task, which has no lock.
		if s.lockAt != nil && hasModel && row.Key.Model != nil && (f.TaskID != "" || (hasTask && row.Key.TaskID != nil)) {
			at, err := parseTime(*s.lockAt)
			if err != nil {
				return out, fmt.Errorf("store: usage summary: lock time: %w", err)
			}
			row.Price = &LockedPrice{PriceID: s.pid, Price: *s.price, LockedAt: at}
		}
	}
	if err := rows.Err(); err != nil {
		return out, fmt.Errorf("store: usage summary: page: %w", err)
	}
	rows.Close() // release the connection before the step read below, on a one-connection database

	if hasStep {
		if err := fillSteps(ctx, q, out.Rows); err != nil {
			return out, err
		}
	}
	return out, nil
}

// fillSteps sets StepNumber and StepTitle on each row whose key has a step. One query reads them
// for the whole page, so they are computed for the groups shown and never for the totals. A row
// with no step is left as it is: both stay nil. The number is the step's place among its task's
// steps in (position, id) order, as stepRanked in steps.go ranks it. A step id that the query does
// not find is an error, and no row is left with a made-up title and number.
func fillSteps(ctx context.Context, q Querier, rows []UsageRow) error {
	var ids []int64
	for _, r := range rows {
		if r.Key.StepID != nil {
			ids = append(ids, *r.Key.StepID)
		}
	}
	if len(ids) == 0 {
		return nil
	}
	list, err := json.Marshal(ids)
	if err != nil {
		return fmt.Errorf("store: usage summary: step ids: %w", err)
	}
	found, err := q.QueryContext(ctx, `SELECT s.id, s.title,
			(SELECT COUNT(*) FROM steps s2 WHERE s2.task_id = s.task_id
				AND (s2.position < s.position OR (s2.position = s.position AND s2.id <= s.id)))
		FROM steps s WHERE s.id IN (SELECT value FROM json_each(?))`, string(list))
	if err != nil {
		return fmt.Errorf("store: usage summary: steps: %w", err)
	}
	defer found.Close()
	type stepInfo struct {
		title  string
		number int64
	}
	info := map[int64]stepInfo{}
	for found.Next() {
		var id int64
		var si stepInfo
		if err := found.Scan(&id, &si.title, &si.number); err != nil {
			return fmt.Errorf("store: usage summary: steps: %w", err)
		}
		info[id] = si
	}
	if err := found.Err(); err != nil {
		return fmt.Errorf("store: usage summary: steps: %w", err)
	}
	for i := range rows {
		if id := rows[i].Key.StepID; id != nil {
			si, ok := info[*id]
			if !ok {
				// token_usage.step_id is a foreign key, so a missing step means the database is not
				// what the schema says. An error is better than a row showing a blank title and
				// number 0 as if they were real.
				return fmt.Errorf("store: usage summary: step %d has no row", *id)
			}
			title, number := si.title, si.number
			rows[i].Key.StepTitle, rows[i].Key.StepNumber = &title, &number
		}
	}
	return nil
}

// keyDests returns one scan destination for each key column, in order, that fills key. The values
// are read into null-aware holders and copied to key by the closer holders below.
func keyDests(cols []string, key *UsageKey) []any {
	dests := make([]any, 0, len(cols))
	for _, c := range cols {
		switch c {
		case "k_task":
			dests = append(dests, &nullStr{&key.TaskID})
		case "k_step":
			dests = append(dests, &nullInt{&key.StepID})
		case "k_model":
			dests = append(dests, &nullStr{&key.Model})
		case "k_harness":
			dests = append(dests, &nullStr{&key.Harness})
		case "k_agent_type":
			dests = append(dests, &nullStr{&key.AgentType})
		case "k_day":
			dests = append(dests, &nullStr{&key.Day})
		}
	}
	return dests
}

// nullStr scans a nullable text column into a *string field, leaving it nil for NULL.
type nullStr struct{ dst **string }

// Scan implements sql.Scanner.
func (n *nullStr) Scan(v any) error {
	var s sql.NullString
	if err := s.Scan(v); err != nil {
		return err
	}
	if s.Valid {
		*n.dst = &s.String
	}
	return nil
}

// nullInt scans a nullable integer column into a *int64 field, leaving it nil for NULL.
type nullInt struct{ dst **int64 }

// Scan implements sql.Scanner.
func (n *nullInt) Scan(v any) error {
	var i sql.NullInt64
	if err := i.Scan(v); err != nil {
		return err
	}
	if i.Valid {
		*n.dst = &i.Int64
	}
	return nil
}
