package core

import (
	"context"
	"encoding/json"
	"errors"
	"regexp"
	"slices"
	"unicode/utf8"

	"github.com/djm56/cairnbook/internal/store"
)

// validLearningKind reports whether k is one of the three learning kinds.
func validLearningKind(k LearningKind) bool {
	switch k {
	case LearningFinding, LearningPattern, LearningAgentNote:
		return true
	}
	return false
}

// validLearningStatus reports whether s is one of the six learning statuses.
func validLearningStatus(s LearningStatus) bool {
	switch s {
	case LearningProposed, LearningAccepted, LearningRejected, LearningApplied,
		LearningRetired, LearningSuperseded:
		return true
	}
	return false
}

// learningFromRow converts a stored learning to the core form. The conversion
// copies fields only; no rule is in it.
func learningFromRow(r store.LearningRow) Learning {
	return Learning{
		ID: r.ID, Project: r.Project, TaskID: r.TaskID, Agent: r.Agent,
		Kind: LearningKind(r.Kind), Title: r.Title, Body: r.Body, Target: r.Target,
		Rationale: r.Rationale, Example: r.Example, Status: LearningStatus(r.Status),
		SupersededBy: r.SupersededBy, DecidedBy: r.DecidedBy, DecidedAt: r.DecidedAt,
		DecisionNote: r.DecisionNote, CreatedAt: r.CreatedAt,
		Category: r.Category, DeferredUntil: r.DeferredUntil,
	}
}

// The bounds of a learning's category and of a recommendation (#305).
const (
	maxCategoryRunes = 40
	maxReasonRunes   = 2000
	maxCites         = 20
)

// categoryPattern is the form of a category: lower case words of letters and digits, joined
// by single hyphens, such as brief-writing.
var categoryPattern = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)

// taskIDPattern is the form of a task id, as task_start makes them: task-20261207-06.
var taskIDPattern = regexp.MustCompile(`^task-[0-9]{8}-[0-9]{2,}$`)

// checkCategory returns invalid for a category of the wrong form, and nil for "" or a good one.
func checkCategory(c string) error {
	if c == "" {
		return nil
	}
	if utf8.RuneCountInString(c) > maxCategoryRunes || !categoryPattern.MatchString(c) {
		return Invalid("category %q is not one: use lower case words joined by hyphens, %d characters at most, such as brief-writing", c, maxCategoryRunes)
	}
	return nil
}

// validSuggestion reports whether v is one of the suggested decisions Verdicts lists.
func validSuggestion(v Suggestion) bool {
	return slices.Contains(Verdicts(), v)
}

// recommendationFromRow converts a stored recommendation. A cites value that does not parse is
// read as no cites: it was written by this package, so that would be a fault in the data, and the
// recommendation's verdict and reason still stand.
func recommendationFromRow(r store.RecommendationRow) *Recommendation {
	out := &Recommendation{
		Verdict: Suggestion(r.Verdict), SupersededBy: r.SupersededBy, Reason: r.Reason,
		Agent: r.Agent, At: r.CreatedAt,
	}
	_ = json.Unmarshal([]byte(r.Cites), &out.Cites)
	return out
}

// withRecommendations sets the newest recommendation on each learning of ls that has one.
func withRecommendations(ctx context.Context, q store.Querier, ls []Learning) error {
	ids := make([]int64, 0, len(ls))
	for _, l := range ls {
		ids = append(ids, l.ID)
	}
	recs, err := store.LatestRecommendations(ctx, q, ids)
	if err != nil {
		return err
	}
	for i := range ls {
		if r, ok := recs[ls[i].ID]; ok {
			ls[i].Recommendation = recommendationFromRow(r)
		}
	}
	return nil
}

// LearningRecommend records an agent's suggested decision on a proposed learning of its own
// project (#305, CONTRACT §5). It never changes the learning's status: only the operator's
// learning_decide does. A newer recommendation replaces the older one as the learning's, and
// the older one is kept. It returns the learning with the new recommendation.
func (l *Local) LearningRecommend(ctx context.Context, req LearningRecommendRequest) (*Learning, error) {
	c, err := callerFor(ctx, true)
	if err != nil {
		return nil, err
	}
	return l.recommend(ctx, c, req, "", "", true)
}

// recommend is LearningRecommend for the caller c, which the two entry points make: callerFor for an agent
// (which refuses the AI review's reserved name), and ReviewRecommend for the AI review's own run. Every check
// is here, so a suggestion of the review is held to the same rules as an agent's. When inputHash is not empty
// the hash of the input the suggestion was made from is stored in the same transaction (SetReviewInput), so a
// suggestion and the hash that makes the next run skip it are written together or not at all. model, when not
// empty, is stored on the recommendation as the model that wrote it (migration 0020): the review passes its
// setting, an agent passes "". touchProject says whether the write counts as the project being seen
// (ensureProject): an agent's does, the review's does not, since the review is not an agent at work in the
// project.
func (l *Local) recommend(ctx context.Context, c Caller, req LearningRecommendRequest, inputHash, model string, touchProject bool) (*Learning, error) {
	switch {
	case !validSuggestion(req.Verdict):
		return nil, Invalid("unknown verdict %q: use accept, reject, defer or supersede", req.Verdict)
	case req.Verdict == SuggestSupersede && req.SupersededBy == nil:
		return nil, Invalid("a supersede verdict needs superseded_by: the learning that replaces this one")
	case req.Verdict != SuggestSupersede && req.SupersededBy != nil:
		return nil, Invalid("superseded_by is set only with the verdict supersede")
	case req.SupersededBy != nil && *req.SupersededBy == req.ID:
		return nil, Invalid("a learning cannot be superseded by itself")
	case blank(req.Reason):
		return nil, Invalid("a recommendation needs a reason: say why, and cite what it rests on")
	case utf8.RuneCountInString(req.Reason) > maxReasonRunes:
		return nil, Invalid("the reason is %d characters: keep it to %d", utf8.RuneCountInString(req.Reason), maxReasonRunes)
	}
	if err := checkCites(req.Cites); err != nil {
		return nil, err
	}
	cites, err := json.Marshal(req.Cites)
	if err != nil {
		return nil, err
	}
	var out Learning
	err = l.st.WithTx(ctx, func(q store.Querier) error {
		now := l.now()
		if touchProject {
			if _, err := ensureProject(ctx, q, c.Project, now); err != nil {
				return err
			}
		}
		row, err := store.GetLearning(ctx, q, c.Project, req.ID)
		if errors.Is(err, store.ErrNotFound) {
			return NotFound("learning %d not found in project %s", req.ID, c.Project)
		}
		if err != nil {
			return err
		}
		if row.Status != string(LearningProposed) {
			return Refused("learning %d is %s: only a proposed learning takes a recommendation", row.ID, row.Status)
		}
		if req.SupersededBy != nil {
			if _, err := store.GetLearning(ctx, q, c.Project, *req.SupersededBy); errors.Is(err, store.ErrNotFound) {
				return NotFound("superseded_by names learning %d, which is not in project %s", *req.SupersededBy, c.Project)
			} else if err != nil {
				return err
			}
		}
		rec := store.RecommendationRow{
			LearningID: row.ID, Agent: c.Agent, Verdict: string(req.Verdict),
			SupersededBy: req.SupersededBy, Reason: req.Reason, Cites: string(cites), Model: model, CreatedAt: now,
		}
		if rec.ID, err = store.InsertRecommendation(ctx, q, rec); err != nil {
			return err
		}
		if inputHash != "" {
			if err := store.SetReviewInput(ctx, q, row.ID, inputHash, rec.ID, now); err != nil {
				return err
			}
			// An answered learning no longer waits out a back-off.
			if err := store.ClearReviewFailures(ctx, q, []int64{row.ID}); err != nil {
				return err
			}
		}
		out = learningFromRow(row)
		out.Recommendation = recommendationFromRow(rec)
		return nil
	})
	if err != nil {
		return nil, err
	}
	out.Warnings = secretWarnings(textField{"reason", req.Reason})
	return &out, nil
}

// checkCites returns invalid when cites names a directive code, a learning id or a task id of the
// wrong form, or more than maxCites of any one. What it names is not looked up: a cite is the
// agent's evidence, and the operator follows it.
func checkCites(c Cites) error {
	if len(c.Directives) > maxCites || len(c.Learnings) > maxCites || len(c.Tasks) > maxCites {
		return Invalid("cites names more than %d of one kind: cite what the recommendation rests on", maxCites)
	}
	for _, d := range c.Directives {
		if !ValidDirectiveCode(d) {
			return Invalid("cites.directives: %q is not a directive code, such as D-0001", d)
		}
	}
	for _, id := range c.Learnings {
		if id < 1 {
			return Invalid("cites.learnings: %d is not a learning id", id)
		}
	}
	for _, t := range c.Tasks {
		if !taskIDPattern.MatchString(t) {
			return Invalid("cites.tasks: %q is not a task id, such as task-20261207-06", t)
		}
	}
	return nil
}

// LearningAdd records a finding, pattern or agent note. It is always proposed:
// no agent call changes its status (CONTRACT §5). The returned learning carries a warning for
// each field whose text looks like a secret; the learning is stored all the same. A task_id, when given, must
// name a task of the caller's project. A learning is not refused on a closed
// task, because CONTRACT §1.5 lists the writes a closed task refuses and
// learnings are not among them.
func (l *Local) LearningAdd(ctx context.Context, req LearningAddRequest) (*Learning, error) {
	c, err := callerFor(ctx, true)
	if err != nil {
		return nil, err
	}
	if !validLearningKind(req.Kind) {
		return nil, Invalid("unknown learning kind %q: use finding, pattern or agent-note", req.Kind)
	}
	if blank(req.Title) {
		return nil, Invalid("a learning needs a title")
	}
	if blank(req.Body) {
		return nil, Invalid("a learning needs a body")
	}
	if err := checkCategory(req.Category); err != nil {
		return nil, err
	}
	var out Learning
	err = l.st.WithTx(ctx, func(q store.Querier) error {
		now := l.now()
		if _, err := ensureProject(ctx, q, c.Project, now); err != nil {
			return err
		}
		if req.TaskID != "" {
			if _, err := loadTask(ctx, q, c.Project, req.TaskID); err != nil {
				return err
			}
		}
		row := store.LearningRow{
			Project: c.Project, TaskID: req.TaskID, Agent: c.Agent,
			Kind: string(req.Kind), Title: req.Title, Body: req.Body,
			Target: req.Target, Rationale: req.Rationale, Example: req.Example,
			Status: string(LearningProposed), CreatedAt: now, Category: req.Category,
		}
		id, err := store.InsertLearning(ctx, q, row)
		if err != nil {
			return err
		}
		row.ID = id
		out = learningFromRow(row)
		return nil
	})
	if err != nil {
		return nil, err
	}
	// The learning is stored as written. The check only warns (and HeldBack keeps it from the
	// AI review); it runs after the commit so a refusal never depends on it.
	out.Warnings = learningWarnings(out)
	return &out, nil
}

// LearningList returns learnings, newest first, one page at a time. Only the
// caller's project is listed unless AllProjects is set. Status and kind are
// lists, and an empty list means every value.
//
// An operator or a viewer that sets AllProjects needs no project and creates no
// project row: it reads across projects, for the web UI's learnings page (CONTRACT
// §9 item 50). Every other caller, an agent included, is read as before.
//
// Three optional fields are additive (#320, CONTRACT §9 item 62). Offset pages by position in
// place of a cursor, and with it the answer carries Total; both together are invalid. ID lists
// the one learning with that id, with its History and SourceOf. A request that leaves them out is
// answered as before.
func (l *Local) LearningList(ctx context.Context, req LearningListRequest) (*LearningList, error) {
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
		if !validLearningStatus(s) {
			return nil, Invalid("unknown learning status %q", s)
		}
		statuses = append(statuses, string(s))
	}
	kinds := make([]string, 0, len(req.Kind))
	for _, k := range req.Kind {
		if !validLearningKind(k) {
			return nil, Invalid("unknown learning kind %q: use finding, pattern or agent-note", k)
		}
		kinds = append(kinds, string(k))
	}
	if err := checkCategory(req.Category); err != nil {
		return nil, err
	}
	if req.ID < 0 {
		return nil, Invalid("id must be 1 or more")
	}
	if req.Offset != nil && req.Cursor != "" {
		return nil, Invalid("offset and cursor cannot be used together: send one or the other")
	}
	offset := 0
	if req.Offset != nil {
		if *req.Offset < 0 {
			return nil, Invalid("offset must be 0 or more")
		}
		offset = *req.Offset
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
	filter := store.LearningFilter{
		Project: c.Project, AllProjects: req.AllProjects, Statuses: statuses,
		Kinds: kinds, Target: req.Target, TaskID: req.TaskID, Category: req.Category,
		Deferred: req.Deferred, Now: l.now(), ID: req.ID, Before: before, Offset: offset, Limit: size,
	}
	out := &LearningList{Learnings: []Learning{}}
	// One read transaction, so the total, the page, the recommendations and the history are one
	// snapshot, and a write between them cannot make a page disagree with its total.
	err = l.st.WithReadTx(ctx, func(q store.Querier) error {
		if req.Offset != nil {
			total, err := store.CountLearnings(ctx, q, filter)
			if err != nil {
				return err
			}
			out.Total = &total
		}
		rows, more, err := store.ListLearnings(ctx, q, filter)
		if err != nil {
			return err
		}
		for _, r := range rows {
			out.Learnings = append(out.Learnings, learningFromRow(r))
		}
		if err := withRecommendations(ctx, q, out.Learnings); err != nil {
			return err
		}
		if req.ID != 0 {
			for i := range out.Learnings {
				if err := withHistory(ctx, q, &out.Learnings[i]); err != nil {
					return err
				}
			}
		}
		if more && len(rows) > 0 {
			out.Next = encodeCursor(rows[len(rows)-1].ID)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// decisionFromRow converts a stored decision to the core form. It copies fields only.
func decisionFromRow(r store.LearningDecisionRow) LearningDecision {
	return LearningDecision{
		Status: LearningStatus(r.Status), Note: r.Note, SupersededBy: r.SupersededBy,
		DeferredUntil: r.DeferredUntil, DecidedBy: r.DecidedBy, DecidedAt: r.DecidedAt,
		Backfilled: r.Backfilled, Inferred: r.Inferred,
	}
}

// withHistory sets the decision history of l, oldest first, and the codes of the directives it is a
// source of (#320). A learning with neither keeps both fields empty, which the wire leaves out.
//
// Read function: call it inside the transaction of the read or the write it belongs to.
func withHistory(ctx context.Context, q store.Querier, l *Learning) error {
	rows, err := store.ListLearningDecisions(ctx, q, l.ID)
	if err != nil {
		return err
	}
	for _, r := range rows {
		l.History = append(l.History, decisionFromRow(r))
	}
	if l.SourceOf, err = store.SourceDirectiveCodes(ctx, q, l.ID); err != nil {
		return err
	}
	return nil
}
