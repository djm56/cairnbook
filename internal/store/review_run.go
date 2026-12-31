package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"
)

// The run state of the AI review (migration 0019, PLAN M6.8 item 6 cut (d), DESIGN §10.4): the failure record
// of a learning, the spend of each UTC day, and the price of a model on a day. Core holds the rules (the
// back-off, the limits); these functions only read and write the rows.

// ReviewFailureRow is one row of review_failures: a learning the AI review failed to answer, how many runs in
// a row, when the latest failed, and the time before which a run leaves it out.
type ReviewFailureRow struct {
	LearningID   int64
	Failures     int
	LastFailedAt time.Time
	RetryAfter   time.Time
}

// ReviewFailures returns the failure row of each learning in ids that has one, by learning id. A learning with
// none is not in the map; an empty ids gives an empty map.
//
// Read function: call it on s, or inside a transaction.
func ReviewFailures(ctx context.Context, q Querier, ids []int64) (map[int64]ReviewFailureRow, error) {
	out := map[int64]ReviewFailureRow{}
	if len(ids) == 0 {
		return out, nil
	}
	args := make([]any, len(ids))
	for i, id := range ids {
		args[i] = id
	}
	rows, err := q.QueryContext(ctx, `SELECT learning_id, failures, last_failed_at, retry_after FROM review_failures
		WHERE learning_id IN (`+placeholders(len(ids))+`)`, args...)
	if err != nil {
		return nil, fmt.Errorf("store: review failures: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var r ReviewFailureRow
		var last, retry string
		if err := rows.Scan(&r.LearningID, &r.Failures, &last, &retry); err != nil {
			return nil, fmt.Errorf("store: review failures: %w", err)
		}
		if r.LastFailedAt, err = parseTime(last); err != nil {
			return nil, fmt.Errorf("store: review failure of learning %d last_failed_at: %w", r.LearningID, err)
		}
		if r.RetryAfter, err = parseTime(retry); err != nil {
			return nil, fmt.Errorf("store: review failure of learning %d retry_after: %w", r.LearningID, err)
		}
		out[r.LearningID] = r
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("store: review failures: %w", err)
	}
	return out, nil
}

// SetReviewFailure stores r as the failure record of its learning, replacing the row there. The learning must
// exist (the foreign key is on) and Failures must be at least 1.
//
// Write function: call it through WithTx.
func SetReviewFailure(ctx context.Context, q Querier, r ReviewFailureRow) error {
	_, err := q.ExecContext(ctx, `INSERT INTO review_failures (learning_id, failures, last_failed_at, retry_after)
		VALUES (?, ?, ?, ?)
		ON CONFLICT(learning_id) DO UPDATE SET failures = excluded.failures,
			last_failed_at = excluded.last_failed_at, retry_after = excluded.retry_after`,
		r.LearningID, r.Failures, formatTime(r.LastFailedAt), formatTime(r.RetryAfter))
	if err != nil {
		return fmt.Errorf("store: set review failure of learning %d: %w", r.LearningID, err)
	}
	return nil
}

// ClearReviewFailures removes the failure record of each learning in ids. A learning with none is skipped.
//
// Write function: call it through WithTx.
func ClearReviewFailures(ctx context.Context, q Querier, ids []int64) error {
	if len(ids) == 0 {
		return nil
	}
	args := make([]any, len(ids))
	for i, id := range ids {
		args[i] = id
	}
	if _, err := q.ExecContext(ctx, `DELETE FROM review_failures WHERE learning_id IN (`+placeholders(len(ids))+`)`, args...); err != nil {
		return fmt.Errorf("store: clear review failures: %w", err)
	}
	return nil
}

// ReviewSpend is the sum of the AI review's spend over some days. CostNano is in nano-US dollars and counts
// only the calls whose model had a price; UnpricedTokens is the tokens of those that had none.
type ReviewSpend struct {
	InputTokens    int64
	OutputTokens   int64
	CostNano       int64
	UnpricedTokens int64
}

// AddReviewSpend adds s to the spend of the UTC day (YYYY-MM-DD), making the row when the day has none.
//
// Write function: call it through WithTx.
func AddReviewSpend(ctx context.Context, q Querier, day string, s ReviewSpend) error {
	if _, err := time.Parse(dayLayout, day); err != nil || len(day) != len(dayLayout) {
		return fmt.Errorf("store: add review spend: %q is not a day, YYYY-MM-DD", day)
	}
	_, err := q.ExecContext(ctx, `INSERT INTO review_spend (day, input_tokens, output_tokens, cost_nano, unpriced_tokens)
		VALUES (?, ?, ?, ?, ?)
		ON CONFLICT(day) DO UPDATE SET input_tokens = input_tokens + excluded.input_tokens,
			output_tokens = output_tokens + excluded.output_tokens, cost_nano = cost_nano + excluded.cost_nano,
			unpriced_tokens = unpriced_tokens + excluded.unpriced_tokens`,
		day, s.InputTokens, s.OutputTokens, s.CostNano, s.UnpricedTokens)
	if err != nil {
		return fmt.Errorf("store: add review spend: %w", err)
	}
	return nil
}

// AdjustReviewSpend adds delta, whose fields may be negative, to the row of the UTC day (YYYY-MM-DD). It is how a
// reservation made with AddReviewSpend is replaced by the real figures: the delta is real minus reserved. It
// never makes a row: a day with none is an error, and so is a sum below zero (the column CHECKs refuse it). An
// UPDATE is used because an INSERT ... ON CONFLICT checks the new row alone, before the sum, and would refuse
// a negative field.
//
// Write function: call it through WithTx.
func AdjustReviewSpend(ctx context.Context, q Querier, day string, delta ReviewSpend) error {
	if _, err := time.Parse(dayLayout, day); err != nil || len(day) != len(dayLayout) {
		return fmt.Errorf("store: adjust review spend: %q is not a day, YYYY-MM-DD", day)
	}
	res, err := q.ExecContext(ctx, `UPDATE review_spend SET input_tokens = input_tokens + ?, output_tokens = output_tokens + ?,
		cost_nano = cost_nano + ?, unpriced_tokens = unpriced_tokens + ? WHERE day = ?`,
		delta.InputTokens, delta.OutputTokens, delta.CostNano, delta.UnpricedTokens, day)
	if err != nil {
		return fmt.Errorf("store: adjust review spend: %w", err)
	}
	if n, err := res.RowsAffected(); err != nil || n != 1 {
		return fmt.Errorf("store: adjust review spend: no spend row for %s", day)
	}
	return nil
}

// ReviewSpendBetween returns the spend summed over the UTC days from through to, both included, as
// YYYY-MM-DD. A range with no row is zero.
//
// Read function: call it on s, or inside a transaction.
func ReviewSpendBetween(ctx context.Context, q Querier, from, to string) (ReviewSpend, error) {
	var out ReviewSpend
	err := q.QueryRowContext(ctx, `SELECT COALESCE(SUM(input_tokens), 0), COALESCE(SUM(output_tokens), 0),
		COALESCE(SUM(cost_nano), 0), COALESCE(SUM(unpriced_tokens), 0)
		FROM review_spend WHERE day >= ? AND day <= ?`, from, to).
		Scan(&out.InputTokens, &out.OutputTokens, &out.CostNano, &out.UnpricedTokens)
	if err != nil {
		return ReviewSpend{}, fmt.Errorf("store: review spend: %w", err)
	}
	return out, nil
}

// ModelPriceInForce returns the price of model on the UTC day (YYYY-MM-DD): the row of model_prices with the
// latest effective_from on or before day, the highest id on a tie. The bool is false when the model has no
// price on or before that day; a model with no price is not an error.
//
// Read function: call it on s, or inside a transaction.
func ModelPriceInForce(ctx context.Context, q Querier, model, day string) (PriceNano, bool, error) {
	var p PriceNano
	err := q.QueryRowContext(ctx, `SELECT input_price, output_price, cache_read_price, cache_write_5m_price, cache_write_1h_price
		FROM model_prices WHERE model = ? AND effective_from <= ? ORDER BY effective_from DESC, id DESC LIMIT 1`, model, day).
		Scan(&p.Input, &p.Output, &p.CacheRead, &p.CacheWrite5m, &p.CacheWrite1h)
	if errors.Is(err, sql.ErrNoRows) {
		return PriceNano{}, false, nil
	}
	if err != nil {
		return PriceNano{}, false, fmt.Errorf("store: price of a model: %w", err)
	}
	return p, true, nil
}
