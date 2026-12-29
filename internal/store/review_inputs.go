package store

import (
	"context"
	"fmt"
	"time"
)

// ReviewInputHashes returns the stored input hash of each learning in ids that has one, by learning id
// (migration 0018). A learning the AI review has made no suggestion for is not in the map. An empty ids
// gives an empty map.
//
// Read function: call it on s, or inside a transaction.
func ReviewInputHashes(ctx context.Context, q Querier, ids []int64) (map[int64]string, error) {
	out := map[int64]string{}
	if len(ids) == 0 {
		return out, nil
	}
	args := make([]any, len(ids))
	for i, id := range ids {
		args[i] = id
	}
	rows, err := q.QueryContext(ctx, `SELECT learning_id, input_hash FROM review_inputs
		WHERE learning_id IN (`+placeholders(len(ids))+`)`, args...)
	if err != nil {
		return nil, fmt.Errorf("store: review input hashes: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		var hash string
		if err := rows.Scan(&id, &hash); err != nil {
			return nil, fmt.Errorf("store: review input hashes: %w", err)
		}
		out[id] = hash
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("store: review input hashes: %w", err)
	}
	return out, nil
}

// SetReviewInput stores hash as the input the AI review last made a suggestion from for learning
// learningID, and recommendationID as that suggestion, replacing the row there. The learning and the
// recommendation must exist (the foreign keys are on); hash is 64 characters.
//
// Write function: call it through WithTx.
func SetReviewInput(ctx context.Context, q Querier, learningID int64, hash string, recommendationID int64, at time.Time) error {
	_, err := q.ExecContext(ctx, `INSERT INTO review_inputs (learning_id, input_hash, recommendation_id, recorded_at)
		VALUES (?, ?, ?, ?)
		ON CONFLICT(learning_id) DO UPDATE SET input_hash = excluded.input_hash,
			recommendation_id = excluded.recommendation_id, recorded_at = excluded.recorded_at`,
		learningID, hash, recommendationID, formatTime(at))
	if err != nil {
		return fmt.Errorf("store: set review input of learning %d: %w", learningID, err)
	}
	return nil
}
