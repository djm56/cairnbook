package store

import (
	"context"
	"database/sql"
	"fmt"
	"time"
)

// InsertDirectiveRecommendation writes a suggested decision on a directive and returns its id
// (migration 0020). The newest row is the directive's suggestion; older rows are kept. MergeInto is set
// for the verdict merge and only then, and may not be the directive itself: the database refuses
// anything else. Model and InputHash are stored when not empty; a hash is 64 characters.
//
// Write function: call it through WithTx.
func InsertDirectiveRecommendation(ctx context.Context, q Querier, r DirectiveRecommendationRow) (int64, error) {
	res, err := q.ExecContext(ctx, `INSERT INTO directive_recommendations
		(directive_id, agent, verdict, merge_into, reason, cites, model, input_hash, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		r.DirectiveID, r.Agent, r.Verdict, r.MergeInto, r.Reason, r.Cites,
		textOrNil(r.Model), textOrNil(r.InputHash), formatTime(r.CreatedAt))
	if err != nil {
		return 0, fmt.Errorf("store: insert directive recommendation: %w", err)
	}
	id, err := res.LastInsertId()
	if err != nil {
		return 0, fmt.Errorf("store: insert directive recommendation: last id: %w", err)
	}
	return id, nil
}

// directiveRecommendationColumns is the column list of every directive recommendation read, in
// scanDirectiveRecommendation's order.
const directiveRecommendationColumns = `id, directive_id, agent, verdict, merge_into, reason, cites,
	model, input_hash, created_at`

// scanDirectiveRecommendation reads one row in directiveRecommendationColumns order.
func scanDirectiveRecommendation(r rowScanner) (DirectiveRecommendationRow, error) {
	var d DirectiveRecommendationRow
	var mergeInto sql.NullInt64
	var model, hash sql.NullString
	var created string
	if err := r.Scan(&d.ID, &d.DirectiveID, &d.Agent, &d.Verdict, &mergeInto, &d.Reason, &d.Cites,
		&model, &hash, &created); err != nil {
		return d, err
	}
	if mergeInto.Valid {
		v := mergeInto.Int64
		d.MergeInto = &v
	}
	d.Model = nullString(model)
	d.InputHash = nullString(hash)
	var err error
	if d.CreatedAt, err = parseTime(created); err != nil {
		return d, fmt.Errorf("directive recommendation %d created_at: %w", d.ID, err)
	}
	return d, nil
}

// LatestDirectiveRecommendations returns the newest suggestion of each directive in ids that has one,
// by directive id (migration 0020). An empty ids gives an empty map. The row's InputHash is the digest
// the review compares to decide whether a directive has changed since.
//
// Read function: call it on s, or inside a transaction.
func LatestDirectiveRecommendations(ctx context.Context, q Querier, ids []int64) (map[int64]DirectiveRecommendationRow, error) {
	out := map[int64]DirectiveRecommendationRow{}
	if len(ids) == 0 {
		return out, nil
	}
	args := make([]any, len(ids))
	for i, id := range ids {
		args[i] = id
	}
	rows, err := q.QueryContext(ctx, `SELECT `+directiveRecommendationColumns+` FROM directive_recommendations
		WHERE directive_id IN (`+placeholders(len(ids))+`)
		AND id = (SELECT MAX(id) FROM directive_recommendations r2 WHERE r2.directive_id = directive_recommendations.directive_id)`, args...)
	if err != nil {
		return nil, fmt.Errorf("store: latest directive recommendations: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		r, err := scanDirectiveRecommendation(rows)
		if err != nil {
			return nil, fmt.Errorf("store: latest directive recommendations: %w", err)
		}
		out[r.DirectiveID] = r
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("store: latest directive recommendations: %w", err)
	}
	return out, nil
}

// ListDirectiveRecommendations returns the suggestions made on directive directiveID, newest first, at
// most limit of them (migration 0020). limit must be at least 1. A directive with none gives an empty
// list.
//
// Read function: call it on s, or inside a transaction.
func ListDirectiveRecommendations(ctx context.Context, q Querier, directiveID int64, limit int) ([]DirectiveRecommendationRow, error) {
	if limit < 1 {
		return nil, fmt.Errorf("store: list directive recommendations: limit %d is below 1", limit)
	}
	rows, err := q.QueryContext(ctx, `SELECT `+directiveRecommendationColumns+` FROM directive_recommendations
		WHERE directive_id = ? ORDER BY id DESC LIMIT ?`, directiveID, limit)
	if err != nil {
		return nil, fmt.Errorf("store: recommendations of directive %d: %w", directiveID, err)
	}
	defer rows.Close()
	var out []DirectiveRecommendationRow
	for rows.Next() {
		r, err := scanDirectiveRecommendation(rows)
		if err != nil {
			return nil, fmt.Errorf("store: recommendations of directive %d: %w", directiveID, err)
		}
		out = append(out, r)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("store: recommendations of directive %d: %w", directiveID, err)
	}
	return out, nil
}

// DirectiveFailureRow is one row of directive_review_failures (migration 0020): a directive the AI review failed to
// answer, how many runs in a row, when the latest failed, and the time before which a run leaves it out. It is
// ReviewFailureRow's counterpart for directives.
type DirectiveFailureRow struct {
	DirectiveID  int64
	Failures     int
	LastFailedAt time.Time
	RetryAfter   time.Time
}

// DirectiveReviewFailures returns the failure row of each directive in ids that has one, by directive id. A
// directive with none is not in the map; an empty ids gives an empty map.
//
// Read function: call it on s, or inside a transaction.
func DirectiveReviewFailures(ctx context.Context, q Querier, ids []int64) (map[int64]DirectiveFailureRow, error) {
	out := map[int64]DirectiveFailureRow{}
	if len(ids) == 0 {
		return out, nil
	}
	args := make([]any, len(ids))
	for i, id := range ids {
		args[i] = id
	}
	rows, err := q.QueryContext(ctx, `SELECT directive_id, failures, last_failed_at, retry_after FROM directive_review_failures
		WHERE directive_id IN (`+placeholders(len(ids))+`)`, args...)
	if err != nil {
		return nil, fmt.Errorf("store: directive review failures: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var r DirectiveFailureRow
		var last, retry string
		if err := rows.Scan(&r.DirectiveID, &r.Failures, &last, &retry); err != nil {
			return nil, fmt.Errorf("store: directive review failures: %w", err)
		}
		if r.LastFailedAt, err = parseTime(last); err != nil {
			return nil, fmt.Errorf("store: directive review failure of directive %d last_failed_at: %w", r.DirectiveID, err)
		}
		if r.RetryAfter, err = parseTime(retry); err != nil {
			return nil, fmt.Errorf("store: directive review failure of directive %d retry_after: %w", r.DirectiveID, err)
		}
		out[r.DirectiveID] = r
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("store: directive review failures: %w", err)
	}
	return out, nil
}

// SetDirectiveReviewFailure stores r as the failure record of its directive, replacing the row there. The directive
// must exist (the foreign key is on) and Failures must be at least 1.
//
// Write function: call it through WithTx.
func SetDirectiveReviewFailure(ctx context.Context, q Querier, r DirectiveFailureRow) error {
	_, err := q.ExecContext(ctx, `INSERT INTO directive_review_failures (directive_id, failures, last_failed_at, retry_after)
		VALUES (?, ?, ?, ?)
		ON CONFLICT(directive_id) DO UPDATE SET failures = excluded.failures,
			last_failed_at = excluded.last_failed_at, retry_after = excluded.retry_after`,
		r.DirectiveID, r.Failures, formatTime(r.LastFailedAt), formatTime(r.RetryAfter))
	if err != nil {
		return fmt.Errorf("store: set directive review failure of directive %d: %w", r.DirectiveID, err)
	}
	return nil
}

// ClearDirectiveReviewFailures removes the failure record of each directive in ids. A directive with none is
// skipped.
//
// Write function: call it through WithTx.
func ClearDirectiveReviewFailures(ctx context.Context, q Querier, ids []int64) error {
	if len(ids) == 0 {
		return nil
	}
	args := make([]any, len(ids))
	for i, id := range ids {
		args[i] = id
	}
	if _, err := q.ExecContext(ctx, `DELETE FROM directive_review_failures WHERE directive_id IN (`+placeholders(len(ids))+`)`, args...); err != nil {
		return fmt.Errorf("store: clear directive review failures: %w", err)
	}
	return nil
}

// answeredAgrees is the SQL condition, over the aliases d (learning_decisions) and r
// (learning_recommendations), that the decision is the one the suggestion's verdict names. A verdict
// the CHECK of migration 0008 does not allow would give 0, so it reads as an override.
const answeredAgrees = `CASE r.verdict
	WHEN 'accept' THEN d.status IN ('accepted', 'applied')
	WHEN 'reject' THEN d.status = 'rejected'
	WHEN 'defer' THEN d.status = 'deferred'
	WHEN 'supersede' THEN d.status = 'superseded'
	ELSE 0 END`

// ListAnsweredDecisions returns, for each learning of project whose decisions answered a suggestion of agent,
// the learning's final decision when it overrode that suggestion (the decision is not the one the verdict
// names), decided at or after since, newest first, at most limit of them (migration 0020, PLAN M6.8 item 9).
//
// The rule is per learning, whether or not the later decisions carry a suggestion id (LearningDecide writes none
// on a re-decision, so the id alone cannot link a re-decision to the suggestion):
//   - the final decision is the learning's newest decision that is not a deferral (a deferral is not a decision
//     for the history, so a learning that was only deferred is not in it);
//   - the suggestion it is judged against is the one named by the learning's newest decision row that carries a
//     suggestion id (a first decision or a deferral, which is where LearningDecide sets it); that suggestion
//     must be one of agent, and the final decision must not be older than that row;
//   - the learning is in when the final decision is not the one the verdict names, and out when it is: a
//     rejection of a suggestion to reject agrees, so it is no correction of the model. So an override that was
//     re-decided into an agreement is out, and an agreement re-decided into an override is in;
//   - the window (since) and the limit apply to the final decision's decided_at, and a learning is one row and
//     uses at most one of the limit's places.
//
// A learning whose decisions answered no suggestion, or one of another agent, is left out. limit must be at
// least 1. The row carries the final decision's id, status, note and time, and the id of the suggestion.
//
// A note that a redact replaced with RedactMarker is returned as empty: the decision is kept and the
// note is not. The learning's own text is not read.
//
// Read function: call it on s, or inside a transaction.
func ListAnsweredDecisions(ctx context.Context, q Querier, project, agent string, since time.Time, limit int) ([]AnsweredDecisionRow, error) {
	if limit < 1 {
		return nil, fmt.Errorf("store: list answered decisions: limit %d is below 1", limit)
	}
	// d is the final decision, a the newest row of the learning that carries a suggestion id, and r that
	// suggestion. The window is on d.decided_at, so idx_learning_decisions_decided (migration 0020) bounds the
	// read; the two correlated lookups use idx_learning_decisions_learning (learning_id, id).
	rows, err := q.QueryContext(ctx, `SELECT d.id, d.learning_id, a.recommendation_id, d.status, r.verdict,
			(d.status = 'rejected'), NOT (`+answeredAgrees+`), d.note, d.decided_at
		FROM learning_decisions d
		JOIN learnings l ON l.id = d.learning_id
		JOIN learning_decisions a ON a.id = (SELECT MAX(a2.id) FROM learning_decisions a2
			WHERE a2.learning_id = d.learning_id AND a2.recommendation_id IS NOT NULL)
		JOIN learning_recommendations r ON r.id = a.recommendation_id
		WHERE d.decided_at >= ? AND l.project = ? AND r.agent = ?
		  AND d.status <> 'deferred' AND d.id >= a.id
		  AND d.id = (SELECT MAX(d2.id) FROM learning_decisions d2
			WHERE d2.learning_id = d.learning_id AND d2.status <> 'deferred')
		  AND NOT (`+answeredAgrees+`)
		ORDER BY d.decided_at DESC, d.id DESC LIMIT ?`, formatTime(since), project, agent, limit)
	if err != nil {
		return nil, fmt.Errorf("store: answered decisions of project %s: %w", project, err)
	}
	defer rows.Close()
	var out []AnsweredDecisionRow
	for rows.Next() {
		var a AnsweredDecisionRow
		var note sql.NullString
		var at string
		if err := rows.Scan(&a.DecisionID, &a.LearningID, &a.RecommendationID, &a.Status, &a.Verdict,
			&a.Rejected, &a.Overridden, &note, &at); err != nil {
			return nil, fmt.Errorf("store: answered decisions of project %s: %w", project, err)
		}
		if a.Note = nullString(note); a.Note == RedactMarker {
			a.Note = ""
		}
		if a.DecidedAt, err = parseTime(at); err != nil {
			return nil, fmt.Errorf("store: decision %d decided_at: %w", a.DecisionID, err)
		}
		out = append(out, a)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("store: answered decisions of project %s: %w", project, err)
	}
	return out, nil
}
