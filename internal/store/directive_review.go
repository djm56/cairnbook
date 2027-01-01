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

// answeredAgrees is the SQL condition, over the aliases d (learning_decisions) and r
// (learning_recommendations), that the decision is the one the suggestion's verdict names. A verdict
// the CHECK of migration 0008 does not allow would give 0, so it reads as an override.
const answeredAgrees = `CASE r.verdict
	WHEN 'accept' THEN d.status IN ('accepted', 'applied')
	WHEN 'reject' THEN d.status = 'rejected'
	WHEN 'defer' THEN d.status = 'deferred'
	WHEN 'supersede' THEN d.status = 'superseded'
	ELSE 0 END`

// ListAnsweredDecisions returns the decisions of project's learnings that answered a suggestion of
// agent, decided at or after since, that overrode it (the decision is not the one the verdict names), newest
// first, at most limit of them (migration 0020, PLAN M6.8 item 9). Three things are left out:
//   - a decision that agreed with the suggestion, a rejection of a suggestion to reject included: it is no
//     correction of the model, so a rejection is in only when the suggestion was another verdict;
//   - a deferral: it is not a decision for the history, so a suggestion that was only deferred is not in it;
//   - a decision that a later one on the same suggestion replaced (a deferral and then a decision, or two
//     decisions), so one suggestion is at most one row and uses at most one of the limit's places.
//
// A decision that answered no suggestion or one of another agent is left out too. limit must be at least 1.
//
// A note that a redact replaced with RedactMarker is returned as empty: the decision is kept and the
// note is not. The learning's own text is not read.
//
// Read function: call it on s, or inside a transaction.
func ListAnsweredDecisions(ctx context.Context, q Querier, project, agent string, since time.Time, limit int) ([]AnsweredDecisionRow, error) {
	if limit < 1 {
		return nil, fmt.Errorf("store: list answered decisions: limit %d is below 1", limit)
	}
	rows, err := q.QueryContext(ctx, `SELECT d.id, d.learning_id, d.recommendation_id, d.status, r.verdict,
			(d.status = 'rejected'), NOT (`+answeredAgrees+`), d.note, d.decided_at
		FROM learning_decisions d
		JOIN learnings l ON l.id = d.learning_id
		JOIN learning_recommendations r ON r.id = d.recommendation_id
		WHERE d.recommendation_id IS NOT NULL AND d.decided_at >= ? AND l.project = ? AND r.agent = ?
		  AND d.status <> 'deferred' AND NOT (`+answeredAgrees+`)
			  AND NOT EXISTS (SELECT 1 FROM learning_decisions d2
				WHERE d2.recommendation_id = d.recommendation_id AND d2.status <> 'deferred' AND d2.id > d.id)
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
