package core

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/djm56/cairnbook/internal/store"
)

// operatorFor returns the caller of an operator call (CONTRACT §8). The role is
// checked first, before anything else in the call: a caller without the
// operator role is operator_only, whatever else is wrong with the request. The
// operator's name is then required on every operator call (CONTRACT §8). Two
// calls record the name on the row they change, decided_by and ratified_by. The
// other two, DirectiveRetire and ProjectSettingsSet, store no name, so for them
// the rule is uniform rather than recorded. Operator calls need no project: they
// act across projects.
func operatorFor(ctx context.Context) (Caller, error) {
	c, ok := CallerFrom(ctx)
	// An admin holds every operator power (CONTRACT §9 item 80), so the operator calls admit it.
	if !ok || (c.Role != RoleOperator && c.Role != RoleAdmin) {
		return c, OperatorOnly("this call is an operator decision, and only an operator may make it")
	}
	if blank(c.Agent) {
		return c, Invalid("an operator call needs the operator's name")
	}
	// An operator call is a write, so the collector's reserved name is refused here as it is
	// for an agent write (CONTRACT §9 item 79).
	if c.Agent == CollectorAgent {
		return c, Invalid("the name %q is reserved for the usage collector: give the operator another name", c.Agent)
	}
	if isReviewName(c.Agent) {
		return c, Invalid("that name is reserved for the AI review: give the operator another name")
	}
	return c, nil
}

// requireOperatorProject refuses an operator call that names a project with no row. A
// directive of project scope and a project's settings both name the project, and the
// database refuses a name with no row. An operator call does not create the row: a
// misspelt name would otherwise become a project, so the project must exist already,
// through an agent's first call (CONTRACT §8). The message is the one the web UI gives
// for the same case (DESIGN §5.5).
//
// Read function: it writes nothing, and may run inside or outside WithTx.
func requireOperatorProject(ctx context.Context, q store.Querier, project string) error {
	_, err := store.GetProject(ctx, q, project)
	if errors.Is(err, store.ErrNotFound) {
		return NotFound("There is no project named %s. A project is created by its first agent call: check the name.", project)
	}
	return err
}

// LearningDecide records the operator's decision on a learning: its status,
// who decided and when, and the note (CONTRACT §8). A superseded learning names
// the learning that replaces it, and only that status takes one. The links may
// not close a cycle: a learning cannot be superseded, directly or through a
// chain, by a learning that is superseded by it (refused).
//
// Every decision, a deferral included, appends a row to the learning's history in the same
// transaction, and the learning comes back with its History and SourceOf (#320). A decision on a
// learning that is no longer proposed is a re-decision, and it needs a note: without one it is
// invalid. The first decision of a proposed learning needs none, as before.
func (l *Local) LearningDecide(ctx context.Context, req LearningDecideRequest) (*Learning, error) {
	c, err := operatorFor(ctx)
	if err != nil {
		return nil, err
	}
	if req.Status == LearningDeferred {
		return l.learningDefer(ctx, c, req)
	}
	switch {
	case req.Until != "":
		return nil, Invalid("until is set only when the status is deferred")
	case req.Status == LearningProposed:
		return nil, Invalid("a decision cannot return a learning to proposed")
	case !validLearningStatus(req.Status):
		return nil, Invalid("unknown learning status %q", req.Status)
	case req.Status == LearningSuperseded && req.SupersededBy == nil:
		return nil, Invalid("a superseded learning needs superseded_by: the learning that replaces it")
	case req.Status != LearningSuperseded && req.SupersededBy != nil:
		return nil, Invalid("superseded_by is set only when the status is superseded")
	case req.SupersededBy != nil && *req.SupersededBy == req.ID:
		return nil, Invalid("a learning cannot be superseded by itself")
	}

	var out Learning
	err = l.st.WithTx(ctx, func(q store.Querier) error {
		row, err := store.GetLearningAnyProject(ctx, q, req.ID)
		if errors.Is(err, store.ErrNotFound) {
			return NotFound("learning %d not found", req.ID)
		}
		if err != nil {
			return err
		}
		// A re-decision, a decision on a learning that is not proposed any more, overwrites the
		// decision on the row, so it must say why. The history keeps the earlier one (#320).
		if LearningStatus(row.Status) != LearningProposed && blank(req.Note) {
			return Invalid("learning %d is %s: a new decision on it needs a note that says why", row.ID, row.Status)
		}
		if req.SupersededBy != nil {
			if _, err := store.GetLearningAnyProject(ctx, q, *req.SupersededBy); errors.Is(err, store.ErrNotFound) {
				return NotFound("superseded_by names learning %d, which does not exist", *req.SupersededBy)
			} else if err != nil {
				return err
			}
			cycle, err := supersedeReaches(ctx, q, *req.SupersededBy, req.ID)
			if err != nil {
				return err
			}
			if cycle {
				return Refused("learning %d cannot be superseded by %d: %d is superseded by %d, directly or through a chain, so the links would make a cycle",
					req.ID, *req.SupersededBy, *req.SupersededBy, req.ID)
			}
		}
		now := l.now()
		wasProposed := row.Status == string(LearningProposed)
		row.Status = string(req.Status)
		row.SupersededBy = req.SupersededBy
		row.DecidedBy = c.Agent
		row.DecidedAt = &now
		row.DecisionNote = req.Note
		// A decision ends any deferral (#305).
		row.DeferredUntil = nil
		if err := store.UpdateLearning(ctx, q, row); err != nil {
			return err
		}
		if err := appendDecision(ctx, q, row, req.Status, wasProposed); err != nil {
			return err
		}
		out = learningFromRow(row)
		return withHistory(ctx, q, &out)
	})
	if err != nil {
		return nil, err
	}
	return &out, nil
}

// DeferDays is how long a deferral lasts when learning_decide with status deferred names no
// until (#305).
const DeferDays = 30

// learningDefer defers a proposed learning (#305, CONTRACT §8): it stays proposed, and
// deferred_until is set to the start of the until day in UTC, or DeferDays from now. The
// decision fields record who deferred it, when and why. A learning that is not proposed is
// refused, since there is nothing to put off. Deferring again moves the day.
func (l *Local) learningDefer(ctx context.Context, c Caller, req LearningDecideRequest) (*Learning, error) {
	if req.SupersededBy != nil {
		return nil, Invalid("superseded_by is set only when the status is superseded")
	}
	var until *time.Time
	if req.Until != "" {
		day, err := time.Parse(reviewByLayout, req.Until)
		if err != nil {
			return nil, Invalid("until %q is not a date: give YYYY-MM-DD, a day in UTC", req.Until)
		}
		until = &day
	}
	var out Learning
	err := l.st.WithTx(ctx, func(q store.Querier) error {
		row, err := store.GetLearningAnyProject(ctx, q, req.ID)
		if errors.Is(err, store.ErrNotFound) {
			return NotFound("learning %d not found", req.ID)
		}
		if err != nil {
			return err
		}
		if row.Status != string(LearningProposed) {
			return Refused("learning %d is %s: only a proposed learning is deferred", row.ID, row.Status)
		}
		now := l.now()
		end := now.AddDate(0, 0, DeferDays)
		if until != nil {
			if !until.After(now) {
				return Invalid("until %s is not in the future: give a day after today", req.Until)
			}
			end = *until
		}
		row.DeferredUntil = &end
		row.DecidedBy = c.Agent
		row.DecidedAt = &now
		row.DecisionNote = req.Note
		if err := store.UpdateLearning(ctx, q, row); err != nil {
			return err
		}
		if err := appendDecision(ctx, q, row, LearningDeferred, true); err != nil {
			return err
		}
		out = learningFromRow(row)
		return withHistory(ctx, q, &out)
	})
	if err != nil {
		return nil, err
	}
	return &out, nil
}

// appendDecision adds the decision just written to row to the learning's history, in the same
// transaction as the change to the learning (#320). status is the decision made: row.Status for
// an ordinary decision, or deferred, which leaves the learning proposed. The decision fields
// are read from row, so the history and the row cannot disagree.
//
// answers says whether the decision answers a suggestion: true when the learning was proposed
// before it (its first decision, or a deferral), because only a proposed learning takes a
// recommendation, so the suggestions it has were not answered by an earlier decision. The row then
// records the newest recommendation of the learning, whoever made it, as the one it answered
// (migration 0020), or none when there is no recommendation. A re-decision records none.
//
// Write function: call it inside the transaction that wrote row.
func appendDecision(ctx context.Context, q store.Querier, row store.LearningRow, status LearningStatus, answers bool) error {
	d := store.LearningDecisionRow{
		LearningID: row.ID, Status: string(status), Note: row.DecisionNote,
		SupersededBy: row.SupersededBy, DeferredUntil: row.DeferredUntil,
		DecidedBy: row.DecidedBy, DecidedAt: *row.DecidedAt,
	}
	if answers {
		recs, err := store.LatestRecommendations(ctx, q, []int64{row.ID})
		if err != nil {
			return err
		}
		if rec, ok := recs[row.ID]; ok {
			d.RecommendationID = &rec.ID
		}
	}
	_, err := store.InsertLearningDecision(ctx, q, d)
	return err
}

// supersedeReaches reports whether learning from is superseded by learning to,
// directly or through a chain of superseded_by links. LearningDecide calls it
// with the learning named as the replacement as from, and the learning being
// decided as to. If the replacement already leads back to the decided learning,
// linking the decided learning to it would close a cycle. The walk stops at a
// learning with no link or at an id with no row, and it keeps a set of the
// learnings it has seen, so a cycle already in the data cannot loop it.
//
// Read function: call it inside the transaction that writes the link.
func supersedeReaches(ctx context.Context, q store.Querier, from, to int64) (bool, error) {
	seen := map[int64]bool{}
	cur := from
	for !seen[cur] {
		seen[cur] = true
		row, err := store.GetLearningAnyProject(ctx, q, cur)
		if errors.Is(err, store.ErrNotFound) {
			// A chain that ends at no row cannot lead back to to.
			return false, nil
		}
		if err != nil {
			return false, err
		}
		if row.SupersededBy == nil {
			return false, nil
		}
		if *row.SupersededBy == to {
			return true, nil
		}
		cur = *row.SupersededBy
	}
	return false, nil
}

// DirectiveRatify creates an active directive with the next code (CONTRACT §8).
// Its scope names what it applies to: a global directive has no project or
// agent, a project directive names a valid project that already has a row (refused
// as not_found otherwise, and no row is created), and an agent directive names a
// role. With FromLearning, the learning must be accepted, and it becomes applied in
// the same transaction. Each learning it applies, the source learning or an evidence
// learning of FromProposal, also gets an applied row in its decision history, in that
// transaction (#320).
func (l *Local) DirectiveRatify(ctx context.Context, req DirectiveRatifyRequest) (*Directive, error) {
	c, err := operatorFor(ctx)
	if err != nil {
		return nil, err
	}
	switch req.Scope {
	case ScopeGlobal:
		if req.Project != "" || req.Agent != "" {
			return nil, Invalid("a global directive applies to every project and agent: give no project or agent")
		}
	case ScopeProject:
		if !ValidProjectName(req.Project) {
			return nil, Invalid("a project directive needs a valid project name: %q is not one", req.Project)
		}
		if req.Agent != "" {
			return nil, Invalid("a project directive is not scoped to an agent: give no agent")
		}
	case ScopeAgent:
		if blank(req.Agent) {
			return nil, Invalid("an agent directive needs the role name it applies to")
		}
		if req.Project != "" {
			return nil, Invalid("an agent directive applies in every project: give no project")
		}
	default:
		return nil, Invalid("unknown scope %q: use global, project or agent", req.Scope)
	}
	if req.FromLearning != nil && req.FromProposal != nil {
		return nil, Invalid("give from_learning or from_proposal, not both")
	}
	if blank(req.Title) {
		return nil, Invalid("a directive needs a title")
	}
	if blank(req.Rule) {
		return nil, Invalid("a directive needs a rule")
	}
	// An explicit review_by is a UTC calendar day. Its form is checked here; that
	// it is still in the future is checked against the clock inside the transaction.
	var explicitReviewBy *time.Time
	if req.ReviewBy != "" {
		day, err := time.Parse(reviewByLayout, req.ReviewBy)
		if err != nil {
			return nil, Invalid("review_by %q is not a date: give YYYY-MM-DD, a day in UTC", req.ReviewBy)
		}
		explicitReviewBy = &day
	}

	var out Directive
	err = l.st.WithTx(ctx, func(q store.Querier) error {
		now := l.now()
		// The source learning, when from_learning is given: its application goes in the decision
		// history once the directive's code is known.
		var appliedLearning int64
		// Default is DirectiveReviewDays after ratification (decision D16). An
		// explicit day must be after now, so a past or same-day date is refused.
		reviewBy := now.AddDate(0, 0, DirectiveReviewDays)
		if explicitReviewBy != nil {
			if !explicitReviewBy.After(now) {
				return Invalid("review_by %s is not in the future: give a day after today", req.ReviewBy)
			}
			reviewBy = *explicitReviewBy
		}
		if req.Scope == ScopeProject {
			if err := requireOperatorProject(ctx, q, req.Project); err != nil {
				return err
			}
		}
		if req.FromLearning != nil {
			lrn, err := store.GetLearningAnyProject(ctx, q, *req.FromLearning)
			if errors.Is(err, store.ErrNotFound) {
				return NotFound("learning %d not found", *req.FromLearning)
			}
			if err != nil {
				return err
			}
			if lrn.Status != string(LearningAccepted) {
				return Refused("learning %d is %s: only an accepted learning becomes a directive", lrn.ID, lrn.Status)
			}
			lrn.Status = string(LearningApplied)
			if err := store.UpdateLearning(ctx, q, lrn); err != nil {
				return err
			}
			appliedLearning = lrn.ID
		}
		var proposal *store.ProposalRow
		if req.FromProposal != nil {
			p, err := store.GetProposal(ctx, q, *req.FromProposal)
			if errors.Is(err, store.ErrNotFound) {
				return NotFound("directive proposal %d not found", *req.FromProposal)
			}
			if err != nil {
				return err
			}
			if p.Status != string(ProposalProposed) {
				return Refused("directive proposal %d is %s: only a proposed one can be ratified", p.ID, p.Status)
			}
			proposal = &p
		}
		code, err := store.NextDirectiveCode(ctx, q)
		if err != nil {
			return err
		}
		if appliedLearning != 0 {
			// Only the status changed on the learning, so its columns still describe the acceptance:
			// the history row is built here, not read from them.
			if _, err := store.InsertLearningDecision(ctx, q, store.LearningDecisionRow{
				LearningID: appliedLearning, Status: string(LearningApplied),
				Note: "Applied in " + code, DecidedBy: c.Agent, DecidedAt: now,
			}); err != nil {
				return err
			}
		}
		row := store.DirectiveRow{
			Code: code, Scope: string(req.Scope), Title: req.Title,
			AppliesWhen: req.AppliesWhen, Rule: req.Rule, Rationale: req.Rationale,
			ReviewerCheck: req.ReviewerCheck, Example: req.Example,
			Status: string(DirectiveActive), RatifiedBy: c.Agent, RatifiedAt: &now,
			ReviewBy: &reviewBy,
		}
		switch req.Scope {
		case ScopeProject:
			row.Project = req.Project
		case ScopeAgent:
			row.Agent = req.Agent
		}
		if req.FromLearning != nil {
			id := *req.FromLearning
			row.SourceLearning = &id
		}
		if proposal != nil {
			row.SourceProposal = &proposal.ID
		}
		id, err := store.InsertDirective(ctx, q, row)
		if err != nil {
			return err
		}
		row.ID = id
		if proposal != nil {
			if err := ratifyProposal(ctx, q, *proposal, id, code, c.Agent, now); err != nil {
				return err
			}
		}
		out = directiveFromRow(row)
		return nil
	})
	if err != nil {
		return nil, err
	}
	return &out, nil
}

// DirectiveRetire retires a directive by its code (CONTRACT §8). A code of the wrong
// form is invalid, as DirectiveReaffirm gives it; a well-formed code with no row is
// not_found. A retired directive is no longer listed, recalled or found by search. A
// directive that is already retired is refused: the retirement happened once, and its
// time is kept.
func (l *Local) DirectiveRetire(ctx context.Context, req DirectiveRetireRequest) (*Directive, error) {
	if _, err := operatorFor(ctx); err != nil {
		return nil, err
	}
	if err := checkDirectiveCode(req.Code); err != nil {
		return nil, err
	}

	var out Directive
	err := l.st.WithTx(ctx, func(q store.Querier) error {
		row, err := store.GetDirectiveByCode(ctx, q, req.Code)
		if errors.Is(err, store.ErrNotFound) {
			return NotFound("directive %s not found", req.Code)
		}
		if err != nil {
			return err
		}
		if row.Status == string(DirectiveRetired) {
			return Refused("directive %s is already retired", row.Code)
		}
		now := l.now()
		if err := store.UpdateDirectiveStatus(ctx, q, row.Code, string(DirectiveRetired), &now); err != nil {
			return err
		}
		row.Status = string(DirectiveRetired)
		row.RetiredAt = &now
		out = directiveFromRow(row)
		return nil
	})
	if err != nil {
		return nil, err
	}
	return &out, nil
}

// DirectiveReaffirm moves the review_by of an active directive, in place (CONTRACT §8,
// decision D26). The code, scope, rule, source learning and ratification are unchanged.
// One row of directive_reaffirmations is written in the same transaction, with the
// previous and the new day, the operator's name and the time. A retired directive is
// refused: it is ratified again as a new code. An expired directive is reaffirmed like any
// other. An empty review_by means DirectiveReviewDays from now, as ratify gives it.
func (l *Local) DirectiveReaffirm(ctx context.Context, req DirectiveReaffirmRequest) (*Directive, error) {
	c, err := operatorFor(ctx)
	if err != nil {
		return nil, err
	}
	if err := checkDirectiveCode(req.Code); err != nil {
		return nil, err
	}
	var explicit *time.Time
	if req.ReviewBy != "" {
		day, err := time.Parse(reviewByLayout, req.ReviewBy)
		if err != nil {
			return nil, Invalid("review_by %q is not a date: give YYYY-MM-DD, a day in UTC", req.ReviewBy)
		}
		explicit = &day
	}

	var out Directive
	err = l.st.WithTx(ctx, func(q store.Querier) error {
		row, err := store.GetDirectiveByCode(ctx, q, req.Code)
		if errors.Is(err, store.ErrNotFound) {
			return NotFound("directive %s not found", req.Code)
		}
		if err != nil {
			return err
		}
		if row.Status == string(DirectiveRetired) {
			return Refused("directive %s is retired: a retired directive is ratified again as a new code, not reaffirmed", row.Code)
		}
		// An active directive always has a review_by: migration 0005 gave one to each, and
		// ratify sets one. A missing one is a fault in the store, not a caller's error.
		if row.ReviewBy == nil {
			return errors.New("active directive " + row.Code + " has no review_by")
		}
		now := l.now()
		reviewBy := now.AddDate(0, 0, DirectiveReviewDays)
		if explicit != nil {
			if !explicit.After(now) {
				return Invalid("review_by %s is not in the future: give a day after today", req.ReviewBy)
			}
			reviewBy = *explicit
		}
		previous := *row.ReviewBy
		if err := store.UpdateDirectiveReviewBy(ctx, q, row.Code, reviewBy); err != nil {
			return err
		}
		if err := store.InsertDirectiveReaffirmation(ctx, q, store.ReaffirmationRow{
			DirectiveID: row.ID, PreviousReviewBy: previous, ReviewBy: reviewBy,
			ReaffirmedBy: c.Agent, ReaffirmedAt: now,
		}); err != nil {
			return err
		}
		row.ReviewBy = &reviewBy
		out = directiveFromRow(row)
		return nil
	})
	if err != nil {
		return nil, err
	}
	return &out, nil
}

// ProjectSettingsSet replaces a project's settings: parallel tasks and the
// close policy (CONTRACT §8). A project with no row is not_found: the call does not
// create one, so a misspelt name cannot become a project. A nil display name leaves
// the stored one as it is. Settings must be given whole: an omitted object, or one
// missing any switch, is invalid, since the call replaces the whole of it.
func (l *Local) ProjectSettingsSet(ctx context.Context, req ProjectSettingsRequest) (*Project, error) {
	if _, err := operatorFor(ctx); err != nil {
		return nil, err
	}
	if !ValidProjectName(req.Project) {
		return nil, Invalid("a project needs a valid name: %q is not one", req.Project)
	}
	if req.Settings == nil {
		return nil, Invalid("project_settings_set needs settings: the call replaces the whole object, so give all of it")
	}
	settings, missing := req.Settings.complete()
	if len(missing) > 0 {
		return nil, Invalid("project_settings_set needs every switch: missing %s", strings.Join(missing, ", "))
	}
	raw, err := json.Marshal(settings)
	if err != nil {
		return nil, err
	}

	var out Project
	err = l.st.WithTx(ctx, func(q store.Querier) error {
		if err := requireOperatorProject(ctx, q, req.Project); err != nil {
			return err
		}
		row, err := store.GetProject(ctx, q, req.Project)
		if err != nil {
			return err
		}
		row.Settings = string(raw)
		if req.DisplayName != nil {
			row.DisplayName = *req.DisplayName
		}
		if err := store.UpdateProject(ctx, q, row); err != nil {
			return err
		}
		out = Project{
			Name: row.Name, DisplayName: row.DisplayName, Settings: settings,
			CreatedAt: row.CreatedAt, LastSeenAt: row.LastSeenAt,
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return &out, nil
}
