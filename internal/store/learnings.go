package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"
)

// learningColumns is the column list of every learning read, in scanLearning's
// order.
const learningColumns = `id, project, task_id, agent, kind, title, body, target,
	rationale, example, status, superseded_by, decided_by, decided_at, decision_note, created_at,
	category, deferred_until`

// LearningFilter narrows ListLearnings. Project scopes the list to one project
// unless AllProjects is set (CONTRACT §5). Statuses and Kinds are lists, and
// empty means every value. Target, when set, matches exactly. Before, when set,
// starts the list below that id (keyset paging, newest first). Limit is the page
// size and must be at least 1.
type LearningFilter struct {
	Project     string
	AllProjects bool
	Statuses    []string
	Kinds       []string
	Target      string
	TaskID      string
	// Category, when set, matches exactly (#305).
	Category string
	// Deferred, when set, keeps only the learnings deferred past Now (true), or only those
	// that are not (false). Now is required with it (#305).
	Deferred *bool
	Now      time.Time
	// ID, when set, keeps only the learning with that id (#320).
	ID     int64
	Before *int64
	// Offset skips that many matches, newest first, for a numbered page. It is not used with
	// Before (#320).
	Offset int
	Limit  int
}

// scanLearning reads one row in learningColumns order.
func scanLearning(r rowScanner) (LearningRow, error) {
	var l LearningRow
	var taskID, target, rationale, example, decidedBy, decisionNote, category sql.NullString
	var supersededBy sql.NullInt64
	var decidedAt, deferredUntil sql.NullString
	var created string
	err := r.Scan(&l.ID, &l.Project, &taskID, &l.Agent, &l.Kind, &l.Title, &l.Body,
		&target, &rationale, &example, &l.Status, &supersededBy, &decidedBy,
		&decidedAt, &decisionNote, &created, &category, &deferredUntil)
	if err != nil {
		return l, err
	}
	l.TaskID = nullString(taskID)
	l.Target = nullString(target)
	l.Rationale = nullString(rationale)
	l.Example = nullString(example)
	if supersededBy.Valid {
		v := supersededBy.Int64
		l.SupersededBy = &v
	}
	l.DecidedBy = nullString(decidedBy)
	l.DecisionNote = nullString(decisionNote)
	if l.DecidedAt, err = nullTime(decidedAt); err != nil {
		return l, fmt.Errorf("learning %d decided_at: %w", l.ID, err)
	}
	if l.CreatedAt, err = parseTime(created); err != nil {
		return l, fmt.Errorf("learning %d created_at: %w", l.ID, err)
	}
	l.Category = nullString(category)
	if l.DeferredUntil, err = nullTime(deferredUntil); err != nil {
		return l, fmt.Errorf("learning %d deferred_until: %w", l.ID, err)
	}
	return l, nil
}

// InsertLearning writes a new learning and returns its id. The caller sets the
// status (always proposed for an agent call; CONTRACT §5).
//
// Write function: call it through WithTx.
func InsertLearning(ctx context.Context, q Querier, l LearningRow) (int64, error) {
	res, err := q.ExecContext(ctx, `INSERT INTO learnings
		(project, task_id, agent, kind, title, body, target, rationale, example,
		 status, superseded_by, decided_by, decided_at, decision_note, created_at,
		 category, deferred_until)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		l.Project, textOrNil(l.TaskID), l.Agent, l.Kind, l.Title, l.Body,
		textOrNil(l.Target), textOrNil(l.Rationale), textOrNil(l.Example), l.Status,
		l.SupersededBy, textOrNil(l.DecidedBy), timeOrNil(l.DecidedAt),
		textOrNil(l.DecisionNote), formatTime(l.CreatedAt),
		textOrNil(l.Category), timeOrNil(l.DeferredUntil))
	if err != nil {
		return 0, fmt.Errorf("store: insert learning: %w", err)
	}
	id, err := res.LastInsertId()
	if err != nil {
		return 0, fmt.Errorf("store: insert learning: last id: %w", err)
	}
	return id, nil
}

// GetLearning returns learning id, but only when it belongs to project. A
// learning of another project returns ErrNotFound (wrapped), as CONTRACT §1.2
// requires for agent calls.
//
// Read function: call it on s, outside a transaction.
func GetLearning(ctx context.Context, q Querier, project string, id int64) (LearningRow, error) {
	row := q.QueryRowContext(ctx, `SELECT `+learningColumns+` FROM learnings
		WHERE id = ? AND project = ?`, id, project)
	l, err := scanLearning(row)
	if errors.Is(err, sql.ErrNoRows) {
		return l, fmt.Errorf("store: learning %d: %w", id, ErrNotFound)
	}
	if err != nil {
		return l, fmt.Errorf("store: get learning %d: %w", id, err)
	}
	return l, nil
}

// GetLearningAnyProject returns learning id from whatever project holds it. It
// is for operator calls, which act across projects (CONTRACT §8). Agent calls
// use GetLearning.
//
// Read function: call it on s, outside a transaction.
func GetLearningAnyProject(ctx context.Context, q Querier, id int64) (LearningRow, error) {
	row := q.QueryRowContext(ctx, `SELECT `+learningColumns+` FROM learnings WHERE id = ?`, id)
	l, err := scanLearning(row)
	if errors.Is(err, sql.ErrNoRows) {
		return l, fmt.Errorf("store: learning %d: %w", id, ErrNotFound)
	}
	if err != nil {
		return l, fmt.Errorf("store: get learning %d: %w", id, err)
	}
	return l, nil
}

// UpdateLearning writes the mutable columns of the learning whose id matches l:
// status, superseded_by, decided_by, decided_at, decision_note and deferred_until. Core reads the
// row first, inside the same transaction, and passes the whole row back. The
// match is on id alone, because an operator decision is made across projects.
// It returns ErrNotFound (wrapped) when no row matches. Status changes are
// operator calls only (CONTRACT §8); the store does not check who calls.
//
// Write function: call it through WithTx.
func UpdateLearning(ctx context.Context, q Querier, l LearningRow) error {
	res, err := q.ExecContext(ctx, `UPDATE learnings SET status = ?, superseded_by = ?,
		decided_by = ?, decided_at = ?, decision_note = ?, deferred_until = ? WHERE id = ?`,
		l.Status, l.SupersededBy, textOrNil(l.DecidedBy), timeOrNil(l.DecidedAt),
		textOrNil(l.DecisionNote), timeOrNil(l.DeferredUntil), l.ID)
	if err != nil {
		return fmt.Errorf("store: update learning %d: %w", l.ID, err)
	}
	return requireOneRow(res, fmt.Sprintf("learning %d", l.ID))
}

// learningWhere returns the WHERE condition and its arguments for the filters of f: project,
// id, statuses, kinds, target, task, category and deferral. It leaves out Before, Offset and
// Limit, which are the page's position and not a filter, so ListLearnings and CountLearnings
// agree on what matches. The condition always starts with a true term, so callers can append
// AND terms.
func learningWhere(f LearningFilter) (string, []any) {
	where := `1 = 1`
	var args []any
	if !f.AllProjects {
		where += ` AND project = ?`
		args = append(args, f.Project)
	}
	if f.ID != 0 {
		where += ` AND id = ?`
		args = append(args, f.ID)
	}
	if len(f.Statuses) > 0 {
		where += ` AND status IN (` + placeholders(len(f.Statuses)) + `)`
		for _, s := range f.Statuses {
			args = append(args, s)
		}
	}
	if len(f.Kinds) > 0 {
		where += ` AND kind IN (` + placeholders(len(f.Kinds)) + `)`
		for _, k := range f.Kinds {
			args = append(args, k)
		}
	}
	if f.Target != "" {
		where += ` AND target = ?`
		args = append(args, f.Target)
	}
	if f.TaskID != "" {
		where += ` AND task_id = ?`
		args = append(args, f.TaskID)
	}
	if f.Category != "" {
		where += ` AND category = ?`
		args = append(args, f.Category)
	}
	if f.Deferred != nil {
		if *f.Deferred {
			where += ` AND deferred_until > ?`
		} else {
			where += ` AND (deferred_until IS NULL OR deferred_until <= ?)`
		}
		args = append(args, formatTime(f.Now))
	}
	return where, args
}

// CountLearnings returns how many learnings match the filters of f, whatever page f names: Before,
// Offset and Limit are ignored. It is the total of a numbered page (#320).
//
// Read function: call it on s, or inside the read transaction of the page it counts for.
func CountLearnings(ctx context.Context, q Querier, f LearningFilter) (int, error) {
	where, args := learningWhere(f)
	var n int
	if err := q.QueryRowContext(ctx, `SELECT COUNT(*) FROM learnings WHERE `+where, args...).Scan(&n); err != nil {
		return 0, fmt.Errorf("store: count learnings: %w", err)
	}
	return n, nil
}

// InsertLearningDecision appends one row to a learning's decision history and returns its id
// (#320). Nothing updates or deletes such a row, and the database refuses it. LearningDecide calls
// it in the transaction that changes the learning, so the two cannot differ. RecommendationID, when
// set, names the suggestion the decision answered (migration 0020); it must be a row of
// learning_recommendations.
//
// Write function: call it through WithTx.
func InsertLearningDecision(ctx context.Context, q Querier, d LearningDecisionRow) (int64, error) {
	res, err := q.ExecContext(ctx, `INSERT INTO learning_decisions
		(learning_id, status, note, superseded_by, deferred_until, decided_by, decided_at, backfilled, recommendation_id)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		d.LearningID, d.Status, textOrNil(d.Note), d.SupersededBy, timeOrNil(d.DeferredUntil),
		d.DecidedBy, formatTime(d.DecidedAt), d.Backfilled, d.RecommendationID)
	if err != nil {
		return 0, fmt.Errorf("store: insert decision of learning %d: %w", d.LearningID, err)
	}
	id, err := res.LastInsertId()
	if err != nil {
		return 0, fmt.Errorf("store: insert decision of learning %d: last id: %w", d.LearningID, err)
	}
	return id, nil
}

// ListLearningDecisions returns the decisions made on learning learningID, oldest first (id order).
// A learning with none gives an empty list.
//
// Read function: call it on s, or inside a transaction.
func ListLearningDecisions(ctx context.Context, q Querier, learningID int64) ([]LearningDecisionRow, error) {
	rows, err := q.QueryContext(ctx, `SELECT id, learning_id, status, note, superseded_by,
		deferred_until, decided_by, decided_at, backfilled, inferred, recommendation_id FROM learning_decisions
		WHERE learning_id = ? ORDER BY id`, learningID)
	if err != nil {
		return nil, fmt.Errorf("store: decisions of learning %d: %w", learningID, err)
	}
	defer rows.Close()
	var out []LearningDecisionRow
	for rows.Next() {
		var d LearningDecisionRow
		var note, deferredUntil sql.NullString
		var supersededBy, recommendationID sql.NullInt64
		var decidedAt string
		if err := rows.Scan(&d.ID, &d.LearningID, &d.Status, &note, &supersededBy, &deferredUntil,
			&d.DecidedBy, &decidedAt, &d.Backfilled, &d.Inferred, &recommendationID); err != nil {
			return nil, fmt.Errorf("store: decisions of learning %d: %w", learningID, err)
		}
		d.Note = nullString(note)
		if supersededBy.Valid {
			v := supersededBy.Int64
			d.SupersededBy = &v
		}
		if recommendationID.Valid {
			v := recommendationID.Int64
			d.RecommendationID = &v
		}
		if d.DeferredUntil, err = nullTime(deferredUntil); err != nil {
			return nil, fmt.Errorf("store: decision %d deferred_until: %w", d.ID, err)
		}
		if d.DecidedAt, err = parseTime(decidedAt); err != nil {
			return nil, fmt.Errorf("store: decision %d decided_at: %w", d.ID, err)
		}
		out = append(out, d)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("store: decisions of learning %d: %w", learningID, err)
	}
	return out, nil
}

// SourceDirectiveCodes returns the codes of the directives that learning learningID is a source
// of, in code order (#320). A directive is one when it records the learning as its
// source_learning, or when it was ratified from a directive proposal whose evidence names the
// learning. Retired directives are included: the learning is still where they came from.
//
// Read function: call it on s, or inside a transaction.
func SourceDirectiveCodes(ctx context.Context, q Querier, learningID int64) ([]string, error) {
	rows, err := q.QueryContext(ctx, `SELECT d.code FROM directives d
		WHERE d.source_learning = ?
		   OR EXISTS (SELECT 1 FROM directive_proposals p, json_each(p.evidence_learnings) e
		               WHERE p.id = d.source_proposal AND e.value = ?)
		ORDER BY d.code`, learningID, learningID)
	if err != nil {
		return nil, fmt.Errorf("store: directives sourced from learning %d: %w", learningID, err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var code string
		if err := rows.Scan(&code); err != nil {
			return nil, fmt.Errorf("store: directives sourced from learning %d: %w", learningID, err)
		}
		out = append(out, code)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("store: directives sourced from learning %d: %w", learningID, err)
	}
	return out, nil
}

// ListLearnings returns up to f.Limit learnings that match f, newest first, and
// reports whether more follow. Offset skips that many matches first, for a numbered page; it
// is for a request with no Before (#320).
//
// Read function: call it on s, or inside the read transaction of the page it belongs to.
func ListLearnings(ctx context.Context, q Querier, f LearningFilter) ([]LearningRow, bool, error) {
	if f.Limit < 1 {
		return nil, false, fmt.Errorf("store: list learnings: limit %d is below 1", f.Limit)
	}
	if f.Offset < 0 {
		return nil, false, fmt.Errorf("store: list learnings: offset %d is below 0", f.Offset)
	}
	where, args := learningWhere(f)
	query := `SELECT ` + learningColumns + ` FROM learnings WHERE ` + where
	if f.Before != nil {
		query += ` AND id < ?`
		args = append(args, *f.Before)
	}
	query += ` ORDER BY id DESC LIMIT ?`
	args = append(args, f.Limit+1)
	if f.Offset > 0 {
		query += ` OFFSET ?`
		args = append(args, f.Offset)
	}

	rows, err := q.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, false, fmt.Errorf("store: list learnings: %w", err)
	}
	defer rows.Close()
	var out []LearningRow
	for rows.Next() {
		l, err := scanLearning(rows)
		if err != nil {
			return nil, false, fmt.Errorf("store: list learnings: %w", err)
		}
		out = append(out, l)
	}
	if err := rows.Err(); err != nil {
		return nil, false, fmt.Errorf("store: list learnings: %w", err)
	}
	more := len(out) > f.Limit
	if more {
		out = out[:f.Limit]
	}
	return out, more, nil
}

// InsertRecommendation writes an agent's recommendation on a learning and returns its id
// (#305). The newest row is the learning's recommendation; older rows are kept. Model, when not empty,
// is stored as the model that wrote it (migration 0020); an agent's suggestion leaves it empty.
//
// Write function: call it through WithTx.
func InsertRecommendation(ctx context.Context, q Querier, r RecommendationRow) (int64, error) {
	res, err := q.ExecContext(ctx, `INSERT INTO learning_recommendations
		(learning_id, agent, verdict, superseded_by, reason, cites, model, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		r.LearningID, r.Agent, r.Verdict, r.SupersededBy, r.Reason, r.Cites, textOrNil(r.Model), formatTime(r.CreatedAt))
	if err != nil {
		return 0, fmt.Errorf("store: insert recommendation: %w", err)
	}
	id, err := res.LastInsertId()
	if err != nil {
		return 0, fmt.Errorf("store: insert recommendation: last id: %w", err)
	}
	return id, nil
}

// LatestRecommendations returns the newest recommendation of each learning in ids that has
// one, by learning id (#305). An empty ids gives an empty map.
//
// Read function: call it on s, or inside a transaction.
func LatestRecommendations(ctx context.Context, q Querier, ids []int64) (map[int64]RecommendationRow, error) {
	out := map[int64]RecommendationRow{}
	if len(ids) == 0 {
		return out, nil
	}
	args := make([]any, len(ids))
	for i, id := range ids {
		args[i] = id
	}
	rows, err := q.QueryContext(ctx, `SELECT r.id, r.learning_id, r.agent, r.verdict, r.superseded_by,
		r.reason, r.cites, r.model, r.created_at FROM learning_recommendations r
		WHERE r.learning_id IN (`+placeholders(len(ids))+`)
		AND r.id = (SELECT MAX(id) FROM learning_recommendations WHERE learning_id = r.learning_id)`, args...)
	if err != nil {
		return nil, fmt.Errorf("store: latest recommendations: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var r RecommendationRow
		var supersededBy sql.NullInt64
		var model sql.NullString
		var created string
		if err := rows.Scan(&r.ID, &r.LearningID, &r.Agent, &r.Verdict, &supersededBy, &r.Reason, &r.Cites, &model, &created); err != nil {
			return nil, fmt.Errorf("store: latest recommendations: %w", err)
		}
		r.Model = nullString(model)
		if supersededBy.Valid {
			v := supersededBy.Int64
			r.SupersededBy = &v
		}
		if r.CreatedAt, err = parseTime(created); err != nil {
			return nil, fmt.Errorf("store: recommendation %d created_at: %w", r.ID, err)
		}
		out[r.LearningID] = r
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("store: latest recommendations: %w", err)
	}
	return out, nil
}

// CountWaitingLearnings counts the proposed learnings in every project that are not
// deferred past now: the dashboard's waiting count (#305, CONTRACT §8.1).
//
// Read function: call it on s, or inside a transaction.
func CountWaitingLearnings(ctx context.Context, q Querier, now time.Time) (int, error) {
	var n int
	err := q.QueryRowContext(ctx, `SELECT COUNT(*) FROM learnings WHERE status = 'proposed'
		AND (deferred_until IS NULL OR deferred_until <= ?)`, formatTime(now)).Scan(&n)
	if err != nil {
		return 0, fmt.Errorf("store: count waiting learnings: %w", err)
	}
	return n, nil
}
