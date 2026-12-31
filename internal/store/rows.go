package store

import "time"

// The row types below mirror the tables in docs/DESIGN.md §3, one per table.
//
// They are not core's types. store cannot import core: core implements its
// rules over the store, so an import the other way is a cycle. The rows also
// hold storage forms that core's types do not: times are time.Time here but
// fixed-width text in the database; a nullable text column is "" in Go; a
// step's Number is computed by the query and ignored on write. Core converts
// between the two. The conversion is a field copy, with no rule in it.
//
// Conventions shared by every row:
//   - an empty string in a nullable text column is SQL NULL, both ways;
//   - a nullable time or id is a pointer, nil for NULL;
//   - enum columns are plain strings. The schema's CHECK constraints refuse an
//     unknown value, and core validates before it writes.

// ProjectRow is one row of projects (DESIGN §3.6). Settings is the JSON the
// caller passes in; the store does not read it. ArchivedAt is when an admin archived the project
// (migration 0014), nil for a project that is not archived; EnsureProject and UpdateProject never
// write it, only SetProjectArchived does.
type ProjectRow struct {
	Name        string
	DisplayName string
	CreatedAt   time.Time
	LastSeenAt  time.Time
	Settings    string
	ArchivedAt  *time.Time
}

// SessionRow is one row of sessions (DESIGN §3.6).
type SessionRow struct {
	ID         string
	Project    string
	Client     string
	Agent      string
	StartedAt  time.Time
	LastSeenAt time.Time
}

// TaskRow is one row of tasks (DESIGN §3.1).
type TaskRow struct {
	ID              string
	Project         string
	Title           string
	Goal            string
	Context         string
	Constraints     string
	Status          string
	Priority        string
	Owner           string
	NextAction      string
	Blockers        string
	OutcomeSummary  string
	NoLessonsReason string
	OpenedAt        time.Time
	StartedAt       *time.Time
	ClosedAt        *time.Time
	UpdatedAt       time.Time
}

// CriterionRow is one row of task_criteria. Result is "" until close.
type CriterionRow struct {
	TaskID    string
	Ord       int
	Criterion string
	Result    string
	Evidence  string
}

// FileRow is one row of task_files. Role is "key" or "deliverable"; the two
// roles share the table and are replaced separately.
type FileRow struct {
	TaskID string
	Role   string
	Ord    int
	Path   string
	Note   string
}

// LessonRow is one row of task_lessons, written at close.
type LessonRow struct {
	TaskID     string
	Ord        int
	Kind       string
	Text       string
	Why        string
	Correction string
}

// MistakeRow is one row of task_mistakes, written at close.
type MistakeRow struct {
	TaskID     string
	Ord        int
	Agent      string
	Mistake    string
	Impact     string
	Correction string
	Prevention string
}

// StepRow is one row of steps (DESIGN §3.2). Number is the displayed position,
// computed by the query that returns the row. It is zero on a row being
// written and is never stored.
type StepRow struct {
	ID        int64
	TaskID    string
	Number    int
	Position  float64
	Title     string
	Agent     string
	Status    string
	Attempts  int
	Summary   string
	StartedAt *time.Time
	EndedAt   *time.Time
}

// EventRow is one row of events (DESIGN §3.3). Data is the JSON text the
// caller passes in, or "" for none.
type EventRow struct {
	ID         int64
	TaskID     string
	Project    string
	StepID     *int64
	Agent      string
	SessionID  string
	Kind       string
	Text       string
	Data       string
	OccurredAt time.Time
}

// ReviewRow is one row of reviews (DESIGN §3.3).
type ReviewRow struct {
	ID        int64
	TaskID    string
	StepID    int64
	Reviewer  string
	Verdict   string
	Critical  int
	Warnings  int
	Summary   string
	CreatedAt time.Time
}

// LearningRow is one row of learnings (DESIGN §3.4).
type LearningRow struct {
	ID           int64
	Project      string
	TaskID       string
	Agent        string
	Kind         string
	Title        string
	Body         string
	Target       string
	Rationale    string
	Example      string
	Status       string
	SupersededBy *int64
	DecidedBy    string
	DecidedAt    *time.Time
	DecisionNote string
	CreatedAt    time.Time
	// Category is the agent's optional label, and DeferredUntil the end of an operator's
	// deferral (#305). Both are empty or nil when not set.
	Category      string
	DeferredUntil *time.Time
}

// RecommendationRow is one row of learning_recommendations (#305): an agent's suggested
// decision on a learning. Cites is the stored JSON object. Model is the model that wrote an AI
// review suggestion (migration 0020), and empty for any other and for a row from before it.
type RecommendationRow struct {
	ID           int64
	LearningID   int64
	Agent        string
	Verdict      string
	SupersededBy *int64
	Reason       string
	Cites        string
	Model        string
	CreatedAt    time.Time
}

// DirectiveRecommendationRow is one row of directive_recommendations (migration 0020): an agent's
// suggested decision on an active directive. Verdict is reaffirm, retire, merge or reword. MergeInto
// is set for merge only, and names the directive that takes over. Cites is the stored JSON object.
// Model is the model that wrote it, and InputHash the digest of the input it was made from; both are
// empty when none was recorded.
type DirectiveRecommendationRow struct {
	ID          int64
	DirectiveID int64
	Agent       string
	Verdict     string
	MergeInto   *int64
	Reason      string
	Cites       string
	Model       string
	InputHash   string
	CreatedAt   time.Time
}

// AnsweredDecisionRow is one decision that answered a suggestion of the AI review, as the review
// reads it back (migration 0020, PLAN M6.8 item 9): the decision's id and status, the suggestion it
// answered and that suggestion's verdict. Rejected is true when the decision is a rejection, and
// Overridden when the decision is not the one the verdict names (accept is agreed by accepted or
// applied, reject by rejected, defer by deferred, supersede by superseded). Note is the operator's note,
// and empty when there was none or when a redact replaced it with the marker.
type AnsweredDecisionRow struct {
	DecisionID       int64
	LearningID       int64
	RecommendationID int64
	Status           string
	Verdict          string
	Rejected         bool
	Overridden       bool
	Note             string
	DecidedAt        time.Time
}

// LearningDecisionRow is one row of learning_decisions (#320): one decision of the operator on a
// learning, kept after a later decision overwrites the learning's own columns. Status is the
// decision made, which may be "deferred". DeferredUntil is set for a deferral only. Backfilled is
// set on every row migration 0010 wrote, before history was kept: one row from the learning's
// columns, and, in the from_learning case and case B of the migration, a second, applied row from
// the directive's code, ratifier and ratified_at.
// Inferred is set, by that migration only, on a backfilled row that is a deduction: both rows of an
// applied learning that a directive proposal ratified after its decision cites (case B of the
// migration). InsertLearningDecision does not write it.
// RecommendationID is the learning_recommendations row the decision answered (migration 0020), or nil
// when it answered none.
type LearningDecisionRow struct {
	ID               int64
	LearningID       int64
	Status           string
	Note             string
	SupersededBy     *int64
	DeferredUntil    *time.Time
	DecidedBy        string
	DecidedAt        time.Time
	Backfilled       bool
	Inferred         bool
	RecommendationID *int64
}

// ReaffirmationRow is one row of directive_reaffirmations (CONTRACT §8, D26): one call of
// DirectiveReaffirm, with the review_by the directive had before and after it.
type ReaffirmationRow struct {
	DirectiveID      int64
	PreviousReviewBy time.Time
	ReviewBy         time.Time
	ReaffirmedBy     string
	ReaffirmedAt     time.Time
}

// DirectiveRow is one row of directives (DESIGN §3.4). Project is "" unless the
// scope is project; Agent is "" unless the scope is agent.
type DirectiveRow struct {
	ID             int64
	Code           string
	Scope          string
	Project        string
	Agent          string
	Title          string
	AppliesWhen    string
	Rule           string
	Rationale      string
	ReviewerCheck  string
	Example        string
	Status         string
	SourceLearning *int64
	RatifiedBy     string
	RatifiedAt     *time.Time
	RetiredAt      *time.Time
	ReviewBy       *time.Time // nil only on a retired row from before schema v5
	SourceProposal *int64     // the directive proposal it was ratified from (#306)
}

// ProposalRow is one row of directive_proposals (#306). EvidenceLearnings and EvidenceTasks
// are the stored JSON arrays. DirectiveID is set once the proposal is ratified.
type ProposalRow struct {
	ID                                int64
	Project, Agent, Scope, Role       string
	Title, AppliesWhen, Rule          string
	Rationale, ReviewerCheck, Example string
	EvidenceLearnings, EvidenceTasks  string
	Status                            string
	DirectiveID                       *int64
	DecidedBy, DecisionNote           string
	DecidedAt                         *time.Time
	CreatedAt                         time.Time
}

// NoteRow is one row of notes (DESIGN §3.5). TaskID is "" for a note that is
// not attached to a task.
type NoteRow struct {
	ID        int64
	TaskID    string
	Project   string
	Title     string
	Body      string
	CreatedBy string
	UpdatedAt time.Time
}

// SearchRow is one hit from search_index. Ref is the source key as text: a row
// id, a directive code's row id, or "task-id/ord" for a lesson or a mistake.
// Snippet is an excerpt with the matched words in square brackets.
type SearchRow struct {
	Kind    string
	Ref     string
	Project string
	TaskID  string
	Title   string
	Snippet string
}

// APIKeyNew is an API key to add (DESIGN §3.6, §8). Hash is the SHA-256 hex of
// the key's plaintext, from auth.HashKey: the plaintext itself never reaches the
// store. Scope is one of agent, operator or viewer, and the schema refuses any
// other value. OwnerID is the id of the user who owns the key (DESIGN §5.6.3), or 0
// for a key with no owner, which is stored as NULL; the schema refuses an id that
// names no user.
type APIKeyNew struct {
	Name      string
	Hash      string
	Scope     string
	OwnerID   int64
	CreatedAt time.Time
}

// APIKeyInfo is one row of api_keys as the store returns it. It carries no hash:
// nothing outside the store reads one back (DESIGN §8). LastUsedAt and RevokedAt
// are nil for NULL. OwnerID is the owning user's id, or 0 for a key with no owner
// (DESIGN §5.6.3), and OwnerDisabled is true when that owner is disabled, so the
// resolver can refuse the key (DESIGN §5.6.10, last paragraph).
type APIKeyInfo struct {
	ID            int64
	Name          string
	Scope         string
	OwnerID       int64
	OwnerDisabled bool
	CreatedAt     time.Time
	LastUsedAt    *time.Time
	RevokedAt     *time.Time
}
