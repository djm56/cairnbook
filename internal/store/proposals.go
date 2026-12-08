package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
)

// proposalColumns is the column list of every directive proposal read, in scanProposal's
// order (#306).
const proposalColumns = `id, project, agent, scope, role, title, applies_when, rule, rationale,
	reviewer_check, example, evidence_learnings, evidence_tasks, status, directive_id,
	decided_by, decided_at, decision_note, created_at`

// scanProposal reads one row in proposalColumns order.
func scanProposal(r rowScanner) (ProposalRow, error) {
	var p ProposalRow
	var role, appliesWhen, rationale, reviewerCheck, example, decidedBy, decidedAt, note sql.NullString
	var directiveID sql.NullInt64
	var created string
	err := r.Scan(&p.ID, &p.Project, &p.Agent, &p.Scope, &role, &p.Title, &appliesWhen, &p.Rule,
		&rationale, &reviewerCheck, &example, &p.EvidenceLearnings, &p.EvidenceTasks, &p.Status,
		&directiveID, &decidedBy, &decidedAt, &note, &created)
	if err != nil {
		return p, err
	}
	p.Role = nullString(role)
	p.AppliesWhen = nullString(appliesWhen)
	p.Rationale = nullString(rationale)
	p.ReviewerCheck = nullString(reviewerCheck)
	p.Example = nullString(example)
	p.DecidedBy = nullString(decidedBy)
	p.DecisionNote = nullString(note)
	if directiveID.Valid {
		v := directiveID.Int64
		p.DirectiveID = &v
	}
	if p.DecidedAt, err = nullTime(decidedAt); err != nil {
		return p, err
	}
	if p.CreatedAt, err = parseTime(created); err != nil {
		return p, err
	}
	return p, nil
}

// InsertProposal records a directive proposal and returns its id (#306).
//
// Write function: call it inside a transaction.
func InsertProposal(ctx context.Context, q Querier, p ProposalRow) (int64, error) {
	res, err := q.ExecContext(ctx, `INSERT INTO directive_proposals
		(project, agent, scope, role, title, applies_when, rule, rationale, reviewer_check,
		 example, evidence_learnings, evidence_tasks, status, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		p.Project, p.Agent, p.Scope, textOrNil(p.Role), p.Title, textOrNil(p.AppliesWhen), p.Rule,
		textOrNil(p.Rationale), textOrNil(p.ReviewerCheck), textOrNil(p.Example),
		p.EvidenceLearnings, p.EvidenceTasks, p.Status, formatTime(p.CreatedAt))
	if err != nil {
		return 0, fmt.Errorf("store: insert directive proposal: %w", err)
	}
	id, err := res.LastInsertId()
	if err != nil {
		return 0, fmt.Errorf("store: insert directive proposal: last id: %w", err)
	}
	return id, nil
}

// GetProposal returns directive proposal id, whatever its project. It returns ErrNotFound
// (wrapped) when there is none.
//
// Read function: call it on s, or inside a transaction.
func GetProposal(ctx context.Context, q Querier, id int64) (ProposalRow, error) {
	row := q.QueryRowContext(ctx, `SELECT `+proposalColumns+` FROM directive_proposals WHERE id = ?`, id)
	p, err := scanProposal(row)
	if errors.Is(err, sql.ErrNoRows) {
		return p, fmt.Errorf("store: directive proposal %d: %w", id, ErrNotFound)
	}
	if err != nil {
		return p, fmt.Errorf("store: get directive proposal %d: %w", id, err)
	}
	return p, nil
}

// DecideProposal records the decision on a proposal: its status, the directive it became
// (on ratify), the operator's name, the time and the note.
//
// Write function: call it inside a transaction.
func DecideProposal(ctx context.Context, q Querier, p ProposalRow) error {
	_, err := q.ExecContext(ctx, `UPDATE directive_proposals SET status = ?, directive_id = ?,
		decided_by = ?, decided_at = ?, decision_note = ? WHERE id = ?`,
		p.Status, p.DirectiveID, textOrNil(p.DecidedBy), timeOrNil(p.DecidedAt),
		textOrNil(p.DecisionNote), p.ID)
	if err != nil {
		return fmt.Errorf("store: decide directive proposal %d: %w", p.ID, err)
	}
	return nil
}

// ProposalFilter narrows ListProposals. Project is ignored when AllProjects is set; an empty
// Statuses lists every status. Before is the cursor: only ids below it.
type ProposalFilter struct {
	Project     string
	AllProjects bool
	Statuses    []string
	Before      *int64
	Limit       int
}

// ListProposals returns directive proposals, newest first, and whether there are more.
//
// Read function: call it on s.
func ListProposals(ctx context.Context, q Querier, f ProposalFilter) ([]ProposalRow, bool, error) {
	if f.Limit < 1 {
		return nil, false, fmt.Errorf("store: list directive proposals: limit %d is below 1", f.Limit)
	}
	query := `SELECT ` + proposalColumns + ` FROM directive_proposals WHERE 1 = 1`
	var args []any
	if !f.AllProjects {
		query += ` AND project = ?`
		args = append(args, f.Project)
	}
	if len(f.Statuses) > 0 {
		query += ` AND status IN (` + placeholders(len(f.Statuses)) + `)`
		for _, s := range f.Statuses {
			args = append(args, s)
		}
	}
	if f.Before != nil {
		query += ` AND id < ?`
		args = append(args, *f.Before)
	}
	query += ` ORDER BY id DESC LIMIT ?`
	args = append(args, f.Limit+1)
	rows, err := q.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, false, fmt.Errorf("store: list directive proposals: %w", err)
	}
	defer rows.Close()
	var out []ProposalRow
	for rows.Next() {
		p, err := scanProposal(rows)
		if err != nil {
			return nil, false, fmt.Errorf("store: list directive proposals: %w", err)
		}
		out = append(out, p)
	}
	if err := rows.Err(); err != nil {
		return nil, false, fmt.Errorf("store: list directive proposals: %w", err)
	}
	more := len(out) > f.Limit
	if more {
		out = out[:f.Limit]
	}
	return out, more, nil
}

// CountProposedDirectives is the number of directive proposals still waiting on the
// operator, in every project: the dashboard's waiting.proposed_directives (#306).
//
// Read function: call it on s, or inside a transaction.
func CountProposedDirectives(ctx context.Context, q Querier) (int, error) {
	var n int
	if err := q.QueryRowContext(ctx, `SELECT COUNT(*) FROM directive_proposals WHERE status = 'proposed'`).Scan(&n); err != nil {
		return 0, fmt.Errorf("store: count proposed directives: %w", err)
	}
	return n, nil
}
