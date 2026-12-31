package core

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/djm56/cairnbook/internal/store"
)

// maxEvidence is the most learnings and tasks one directive proposal may cite, in all.
const maxEvidence = 20

// DirectivePropose records an agent's draft of a directive (#306; CONTRACT §5). It checks the
// fields as DirectiveRatify does, with Role for scope agent, and needs evidence: learnings of
// the caller's project that are not rejected, retired or superseded, and tasks of the caller's
// project. A proposal past DirectiveBudget is kept: Length and Budget say so.
func (l *Local) DirectivePropose(ctx context.Context, req DirectiveProposeRequest) (*DirectiveProposal, error) {
	c, err := callerFor(ctx, true)
	if err != nil {
		return nil, err
	}
	return l.propose(ctx, c, req, true)
}

// propose is DirectivePropose for the caller c, which the caller of propose has already judged. touchProject
// says whether the write counts as the project being seen (ensureProject): an agent's does, the AI review's does
// not, since the review is not an agent at work in the project (see recommend).
func (l *Local) propose(ctx context.Context, c Caller, req DirectiveProposeRequest, touchProject bool) (*DirectiveProposal, error) {
	switch req.Scope {
	case ScopeGlobal, ScopeProject:
		if req.Role != "" {
			return nil, Invalid("role is only for scope agent: give no role")
		}
	case ScopeAgent:
		if blank(req.Role) {
			return nil, Invalid("an agent directive needs the role it applies to: give role")
		}
	default:
		return nil, Invalid("unknown scope %q: use global, project or agent", req.Scope)
	}
	if blank(req.Title) {
		return nil, Invalid("a directive proposal needs a title")
	}
	if blank(req.Rule) {
		return nil, Invalid("a directive proposal needs a rule")
	}
	if err := checkEvidence(req.Evidence); err != nil {
		return nil, err
	}
	learnings, err := json.Marshal(nonNilIDs(req.Evidence.Learnings))
	if err != nil {
		return nil, err
	}
	tasks, err := json.Marshal(nonNilStrings(req.Evidence.Tasks))
	if err != nil {
		return nil, err
	}
	var out DirectiveProposal
	err = l.st.WithTx(ctx, func(q store.Querier) error {
		now := l.now()
		if touchProject {
			if _, err := ensureProject(ctx, q, c.Project, now); err != nil {
				return err
			}
		}
		for _, id := range req.Evidence.Learnings {
			row, err := store.GetLearning(ctx, q, c.Project, id)
			if errors.Is(err, store.ErrNotFound) {
				return NotFound("evidence names learning %d, which is not in project %s", id, c.Project)
			}
			if err != nil {
				return err
			}
			switch LearningStatus(row.Status) {
			case LearningRejected, LearningRetired, LearningSuperseded:
				return Refused("evidence names learning %d, which is %s: cite only learnings that still stand", id, row.Status)
			}
		}
		for _, id := range req.Evidence.Tasks {
			if _, err := store.GetTask(ctx, q, c.Project, id); errors.Is(err, store.ErrNotFound) {
				return NotFound("evidence names task %s, which is not in project %s", id, c.Project)
			} else if err != nil {
				return err
			}
		}
		row := store.ProposalRow{
			Project: c.Project, Agent: c.Agent, Scope: string(req.Scope), Role: req.Role,
			Title: req.Title, AppliesWhen: req.AppliesWhen, Rule: req.Rule,
			Rationale: req.Rationale, ReviewerCheck: req.ReviewerCheck, Example: req.Example,
			EvidenceLearnings: string(learnings), EvidenceTasks: string(tasks),
			Status: string(ProposalProposed), CreatedAt: now,
		}
		if row.ID, err = store.InsertProposal(ctx, q, row); err != nil {
			return err
		}
		p, err := proposalFromRow(ctx, q, row)
		out = p
		return err
	})
	if err != nil {
		return nil, err
	}
	out.Warnings = secretWarnings(
		textField{"title", req.Title}, textField{"applies_when", req.AppliesWhen}, textField{"rule", req.Rule},
		textField{"rationale", req.Rationale}, textField{"reviewer_check", req.ReviewerCheck}, textField{"example", req.Example})
	return &out, nil
}

// DirectiveProposalList lists directive proposals, newest first (#306). An agent lists its
// project's, or every project's with all_projects; an operator or viewer with all_projects
// needs no project, as for learning_list (CONTRACT §9 item 50).
func (l *Local) DirectiveProposalList(ctx context.Context, req DirectiveProposalListRequest) (*DirectiveProposalList, error) {
	c, crossProject := CallerFrom(ctx)
	crossProject = crossProject && req.AllProjects && isReader(c.Role)
	if !crossProject {
		var err error
		if c, err = callerFor(ctx, false); err != nil {
			return nil, err
		}
	}
	statuses := make([]string, 0, len(req.Status))
	for _, s := range req.Status {
		if !validProposalStatus(s) {
			return nil, Invalid("unknown proposal status %q: use proposed, ratified or declined", s)
		}
		statuses = append(statuses, string(s))
	}
	size, err := pageSize(req.Limit, 20)
	if err != nil {
		return nil, err
	}
	before, err := decodeCursor(req.Cursor)
	if err != nil {
		return nil, err
	}
	if !crossProject {
		if err := l.ensureReadProject(ctx, c); err != nil {
			return nil, err
		}
	}
	rows, more, err := store.ListProposals(ctx, l.st, store.ProposalFilter{
		Project: c.Project, AllProjects: req.AllProjects, Statuses: statuses, Before: before, Limit: size,
	})
	if err != nil {
		return nil, err
	}
	out := &DirectiveProposalList{Proposals: []DirectiveProposal{}}
	for _, r := range rows {
		p, err := proposalFromRow(ctx, l.st, r)
		if err != nil {
			return nil, err
		}
		out.Proposals = append(out.Proposals, p)
	}
	if more && len(rows) > 0 {
		out.Next = encodeCursor(rows[len(rows)-1].ID)
	}
	return out, nil
}

// DirectiveProposalDecline declines a proposed directive proposal with the operator's note
// (#306; CONTRACT §8). The note is required. The learnings it cites do not change.
func (l *Local) DirectiveProposalDecline(ctx context.Context, req DirectiveProposalDeclineRequest) (*DirectiveProposal, error) {
	c, err := operatorFor(ctx)
	if err != nil {
		return nil, err
	}
	if blank(req.Note) {
		return nil, Invalid("declining a proposal needs a note: say why, for the agent that proposed it")
	}
	var out DirectiveProposal
	err = l.st.WithTx(ctx, func(q store.Querier) error {
		row, err := store.GetProposal(ctx, q, req.ID)
		if errors.Is(err, store.ErrNotFound) {
			return NotFound("directive proposal %d not found", req.ID)
		}
		if err != nil {
			return err
		}
		if row.Status != string(ProposalProposed) {
			return Refused("directive proposal %d is %s: only a proposed one can be declined", row.ID, row.Status)
		}
		now := l.now()
		row.Status = string(ProposalDeclined)
		row.DecidedBy, row.DecidedAt, row.DecisionNote = c.Agent, &now, req.Note
		if err := store.DecideProposal(ctx, q, row); err != nil {
			return err
		}
		out, err = proposalFromRow(ctx, q, row)
		return err
	})
	if err != nil {
		return nil, err
	}
	return &out, nil
}

// ratifyProposal marks proposal id ratified as directive (its row id directiveID, code code)
// inside DirectiveRatify's transaction, and makes each learning of its evidence that is
// proposed or accepted applied (#306), appending an applied row to its decision history (#320). A
// learning decided otherwise since is left alone.
func ratifyProposal(ctx context.Context, q store.Querier, row store.ProposalRow, directiveID int64, code, operator string, now time.Time) error {
	row.Status = string(ProposalRatified)
	row.DirectiveID = &directiveID
	row.DecidedBy, row.DecidedAt = operator, &now
	if err := store.DecideProposal(ctx, q, row); err != nil {
		return err
	}
	var ids []int64
	if err := json.Unmarshal([]byte(row.EvidenceLearnings), &ids); err != nil {
		return fmt.Errorf("directive proposal %d: evidence learnings: %w", row.ID, err)
	}
	for _, id := range ids {
		lrn, err := store.GetLearningAnyProject(ctx, q, id)
		if errors.Is(err, store.ErrNotFound) {
			continue
		}
		if err != nil {
			return err
		}
		note := fmt.Sprintf("Applied in %s, ratified from directive proposal %d.", code, row.ID)
		wasProposed := false
		switch LearningStatus(lrn.Status) {
		case LearningProposed:
			wasProposed = true
			lrn.DecidedBy, lrn.DecidedAt = operator, &now
			lrn.DecisionNote = note
			lrn.DeferredUntil = nil
		case LearningAccepted:
		default:
			continue
		}
		lrn.Status = string(LearningApplied)
		if err := store.UpdateLearning(ctx, q, lrn); err != nil {
			return err
		}
		// The application is a decision: it goes in the history, in this transaction.
		if wasProposed {
			// The learning's first decision (or the first after a deferral): appendDecision records
			// the newest suggestion it answered, by the rule LearningDecide uses. lrn holds the
			// values set above, so the history and the row agree.
			if err := appendDecision(ctx, q, lrn, LearningApplied, true); err != nil {
				return err
			}
			continue
		}
		// An accepted learning keeps its acceptance in its own columns, so the row is built from
		// the values above and not read back from lrn. Its earlier decision answered the
		// suggestion, so this one records none.
		if _, err := store.InsertLearningDecision(ctx, q, store.LearningDecisionRow{
			LearningID: lrn.ID, Status: string(LearningApplied), Note: note,
			DecidedBy: operator, DecidedAt: now,
		}); err != nil {
			return err
		}
	}
	return nil
}

// checkEvidence returns invalid when evidence is empty, names more than maxEvidence, or names a
// learning id or task id of the wrong form, or the same one twice.
func checkEvidence(e Evidence) error {
	n := len(e.Learnings) + len(e.Tasks)
	if n == 0 {
		return Invalid("a directive proposal needs evidence: the learnings or tasks the rule comes from")
	}
	if n > maxEvidence {
		return Invalid("evidence names %d learnings and tasks: cite at most %d", n, maxEvidence)
	}
	seen := map[int64]bool{}
	for _, id := range e.Learnings {
		if id < 1 {
			return Invalid("evidence.learnings: %d is not a learning id", id)
		}
		if seen[id] {
			return Invalid("evidence.learnings names learning %d twice", id)
		}
		seen[id] = true
	}
	tasks := map[string]bool{}
	for _, t := range e.Tasks {
		if !taskIDPattern.MatchString(t) {
			return Invalid("evidence.tasks: %q is not a task id, such as task-20261207-06", t)
		}
		if tasks[t] {
			return Invalid("evidence.tasks names task %s twice", t)
		}
		tasks[t] = true
	}
	return nil
}

func validProposalStatus(s ProposalStatus) bool {
	return s == ProposalProposed || s == ProposalRatified || s == ProposalDeclined
}

// proposalFromRow converts a stored proposal, looking up the code of the directive it became.
func proposalFromRow(ctx context.Context, q store.Querier, r store.ProposalRow) (DirectiveProposal, error) {
	p := DirectiveProposal{
		ID: r.ID, Project: r.Project, Agent: r.Agent, Scope: DirectiveScope(r.Scope), Role: r.Role,
		Title: r.Title, AppliesWhen: r.AppliesWhen, Rule: r.Rule, Rationale: r.Rationale,
		ReviewerCheck: r.ReviewerCheck, Example: r.Example, Status: ProposalStatus(r.Status),
		DecidedBy: r.DecidedBy, DecidedAt: r.DecidedAt, DecisionNote: r.DecisionNote,
		CreatedAt: r.CreatedAt, Budget: DirectiveBudget,
		Length: DirectiveLength(r.Title, r.AppliesWhen, r.Rule, r.Rationale, r.ReviewerCheck, r.Example),
	}
	if err := json.Unmarshal([]byte(r.EvidenceLearnings), &p.Evidence.Learnings); err != nil {
		return p, fmt.Errorf("directive proposal %d: evidence learnings: %w", r.ID, err)
	}
	if err := json.Unmarshal([]byte(r.EvidenceTasks), &p.Evidence.Tasks); err != nil {
		return p, fmt.Errorf("directive proposal %d: evidence tasks: %w", r.ID, err)
	}
	if r.DirectiveID != nil {
		d, err := store.GetDirectiveByID(ctx, q, *r.DirectiveID)
		if err != nil {
			return p, err
		}
		p.Directive = d.Code
	}
	return p, nil
}

func nonNilIDs(v []int64) []int64 {
	if v == nil {
		return []int64{}
	}
	return v
}

func nonNilStrings(v []string) []string {
	if v == nil {
		return []string{}
	}
	return v
}
