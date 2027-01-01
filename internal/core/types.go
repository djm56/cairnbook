package core

import (
	"encoding/json"
	"time"
	"unicode/utf8"
)

// The records the Service returns (DESIGN.md §3). JSON names are what an
// MCP client and the HTTP API see. Times are UTC and set by the server.

type TaskStatus string

const (
	TaskOpen      TaskStatus = "open"
	TaskActive    TaskStatus = "active"
	TaskBlocked   TaskStatus = "blocked"
	TaskDone      TaskStatus = "done"
	TaskFailed    TaskStatus = "failed"
	TaskAbandoned TaskStatus = "abandoned"
)

// Terminal reports whether no further change is allowed.
func (s TaskStatus) Terminal() bool {
	return s == TaskDone || s == TaskFailed || s == TaskAbandoned
}

type Priority string

const (
	PriorityLow    Priority = "low"
	PriorityNormal Priority = "normal"
	PriorityHigh   Priority = "high"
	PriorityUrgent Priority = "urgent"
)

type Task struct {
	ID             string     `json:"id"`
	Project        string     `json:"project"`
	Title          string     `json:"title"`
	Goal           string     `json:"goal"`
	Context        string     `json:"context,omitempty"`
	Constraints    string     `json:"constraints,omitempty"`
	Status         TaskStatus `json:"status"`
	Priority       Priority   `json:"priority"`
	Owner          string     `json:"owner,omitempty"`
	NextAction     string     `json:"next_action,omitempty"`
	Blockers       string     `json:"blockers,omitempty"`
	OutcomeSummary string     `json:"outcome_summary,omitempty"`
	OpenedAt       time.Time  `json:"opened_at"`
	StartedAt      *time.Time `json:"started_at,omitempty"`
	ClosedAt       *time.Time `json:"closed_at,omitempty"`
	UpdatedAt      time.Time  `json:"updated_at"`
	// Warnings are notes on the write that returned this task: task_update and task_close set
	// them, when the text written looks like a secret. Every read leaves them out.
	Warnings []Warning `json:"warnings,omitempty"`
}

// TaskSummary is one line of a task list.
type TaskSummary struct {
	ID        string     `json:"id"`
	Project   string     `json:"project"`
	Title     string     `json:"title"`
	Status    TaskStatus `json:"status"`
	Priority  Priority   `json:"priority"`
	UpdatedAt time.Time  `json:"updated_at"`
}

type CriterionResult string

const (
	CriterionMet     CriterionResult = "met"
	CriterionPartial CriterionResult = "partial"
	CriterionUnmet   CriterionResult = "unmet"
	CriterionUnclear CriterionResult = "unclear"
)

// Criterion is one acceptance criterion. Result is empty until close.
type Criterion struct {
	Ord       int             `json:"ord"`
	Criterion string          `json:"criterion"`
	Result    CriterionResult `json:"result,omitempty"`
	Evidence  string          `json:"evidence,omitempty"`
}

type FileRole string

const (
	FileKey         FileRole = "key"
	FileDeliverable FileRole = "deliverable"
)

type TaskFile struct {
	Path string   `json:"path"`
	Role FileRole `json:"role,omitempty"` // set by the server from where the file was given
	Note string   `json:"note,omitempty"`
}

type LessonKind string

const (
	LessonWrongAssumption LessonKind = "wrong-assumption"
	LessonReuse           LessonKind = "reuse"
	LessonSimilarTask     LessonKind = "similar-task"
)

type Lesson struct {
	Kind       LessonKind `json:"kind"`
	Text       string     `json:"text"`
	Why        string     `json:"why,omitempty"`
	Correction string     `json:"correction,omitempty"`
}

type Impact string

const (
	ImpactLow  Impact = "low"
	ImpactMed  Impact = "med"
	ImpactHigh Impact = "high"
)

type Mistake struct {
	Agent      string `json:"agent"`
	Mistake    string `json:"mistake"`
	Impact     Impact `json:"impact"`
	Correction string `json:"correction,omitempty"`
	Prevention string `json:"prevention,omitempty"`
}

type StepStatus string

const (
	StepPending StepStatus = "pending"
	StepActive  StepStatus = "active"
	StepDone    StepStatus = "done"
	StepFailed  StepStatus = "failed"
	StepSkipped StepStatus = "skipped"
)

// Step is one planned piece of a task. Number is the displayed position,
// computed from the order each time; ID never changes (DESIGN.md §3.2).
type Step struct {
	ID        int64      `json:"id"`
	Number    int        `json:"number"`
	TaskID    string     `json:"task_id"`
	Title     string     `json:"title"`
	Agent     string     `json:"agent,omitempty"`
	Status    StepStatus `json:"status"`
	Attempts  int        `json:"attempts"`
	Summary   string     `json:"summary,omitempty"`
	StartedAt *time.Time `json:"started_at,omitempty"`
	EndedAt   *time.Time `json:"ended_at,omitempty"`
	// Warnings are notes on the write that returned this step (step_add, step_update), when
	// the text written looks like a secret. Every read leaves them out.
	Warnings []Warning `json:"warnings,omitempty"`
}

type EventKind string

const (
	EventNote      EventKind = "note"
	EventStarted   EventKind = "started"
	EventFinished  EventKind = "finished"
	EventBlocked   EventKind = "blocked"
	EventUnblocked EventKind = "unblocked"
	EventHandoff   EventKind = "handoff"
	EventDecision  EventKind = "decision"
	EventReview    EventKind = "review"
	EventClose     EventKind = "close"
	EventCustom    EventKind = "custom"
)

// AgentLoggable reports whether an agent may log this kind with event_log.
// started, finished and close are written by the calls they record. A review
// is logged by an agent with its verdict and counts in data (CONTRACT §4).
func (k EventKind) AgentLoggable() bool {
	switch k {
	case EventNote, EventBlocked, EventUnblocked, EventHandoff, EventDecision, EventReview, EventCustom:
		return true
	}
	return false
}

type Event struct {
	ID         int64           `json:"id"`
	TaskID     string          `json:"task_id"`
	Project    string          `json:"project"`
	StepID     *int64          `json:"step_id,omitempty"`
	Agent      string          `json:"agent"`
	SessionID  string          `json:"session_id,omitempty"`
	Kind       EventKind       `json:"kind"`
	Text       string          `json:"text"`
	Data       json.RawMessage `json:"data,omitempty"`
	OccurredAt time.Time       `json:"occurred_at"`
	// Warnings are notes on the event_log write that returned this event, when its text looks
	// like a secret. Every read leaves them out, and nothing stores them.
	Warnings []Warning `json:"warnings,omitempty"`
}

type Verdict string

const (
	VerdictApproved    Verdict = "approved"
	VerdictNotApproved Verdict = "not-approved"
)

type LearningKind string

const (
	LearningFinding   LearningKind = "finding"
	LearningPattern   LearningKind = "pattern"
	LearningAgentNote LearningKind = "agent-note"
)

type LearningStatus string

const (
	LearningProposed   LearningStatus = "proposed"
	LearningAccepted   LearningStatus = "accepted"
	LearningRejected   LearningStatus = "rejected"
	LearningApplied    LearningStatus = "applied"
	LearningRetired    LearningStatus = "retired"
	LearningSuperseded LearningStatus = "superseded"
)

// LearningDeferred is a decision, not a status: learning_decide with it keeps the learning
// proposed and sets deferred_until (#305, CONTRACT §8). No learning is stored with it.
const LearningDeferred LearningStatus = "deferred"

// Suggestion is an agent's suggested decision on a proposed learning (#305). It is not a
// review event's Verdict.
type Suggestion string

const (
	SuggestAccept    Suggestion = "accept"
	SuggestReject    Suggestion = "reject"
	SuggestDefer     Suggestion = "defer"
	SuggestSupersede Suggestion = "supersede"
)

// Verdicts returns every Suggestion a recommendation may carry, in the order the review rubric
// lists them. It is the one list validSuggestion checks against, so a verdict added here is
// accepted by core and, through TestRubricNamesEveryVerdictOnce in core's external tests (the
// package core_test in this folder), must be given a rubric line. The slice is new on each call;
// changing it changes nothing in core.
func Verdicts() []Suggestion {
	return []Suggestion{SuggestAccept, SuggestReject, SuggestSupersede, SuggestDefer}
}

// Cites names what a recommendation rests on: directive codes, learning ids and task ids.
type Cites struct {
	Directives []string `json:"directives,omitempty"`
	Learnings  []int64  `json:"learnings,omitempty"`
	Tasks      []string `json:"tasks,omitempty"`
}

// Recommendation is the newest suggested decision an agent made on a learning (#305). It
// never changes the learning's status: only the operator's learning_decide does.
type Recommendation struct {
	Verdict      Suggestion `json:"verdict"`
	SupersededBy *int64     `json:"superseded_by,omitempty"`
	Reason       string     `json:"reason"`
	Cites        Cites      `json:"cites"`
	Agent        string     `json:"agent"`
	At           time.Time  `json:"at"`
}

type Learning struct {
	ID           int64          `json:"id"`
	Project      string         `json:"project"`
	TaskID       string         `json:"task_id,omitempty"`
	Agent        string         `json:"agent"`
	Kind         LearningKind   `json:"kind"`
	Title        string         `json:"title"`
	Body         string         `json:"body"`
	Target       string         `json:"target,omitempty"`
	Rationale    string         `json:"rationale,omitempty"`
	Example      string         `json:"example,omitempty"`
	Status       LearningStatus `json:"status"`
	SupersededBy *int64         `json:"superseded_by,omitempty"`
	DecidedBy    string         `json:"decided_by,omitempty"`
	DecidedAt    *time.Time     `json:"decided_at,omitempty"`
	DecisionNote string         `json:"decision_note,omitempty"`
	CreatedAt    time.Time      `json:"created_at"`
	// Category is the agent's optional label (#305).
	Category string `json:"category,omitempty"`
	// DeferredUntil is set while an operator's deferral lasts: the learning stays proposed
	// and is left out of the dashboard's waiting count until then (#305).
	DeferredUntil *time.Time `json:"deferred_until,omitempty"`
	// Recommendation is the newest suggested decision, on the reads that return it:
	// learning_list and learning_recommend (#305).
	Recommendation *Recommendation `json:"recommendation,omitempty"`
	// History is every decision the operator made on the learning, oldest first (#320, CONTRACT
	// §9 item 62). It is returned by learning_decide, and by learning_list when the request names
	// an id; every other read leaves it out.
	History []LearningDecision `json:"history,omitempty"`
	// SourceOf holds the codes of the directives this learning is a source of: it is the
	// source_learning of the directive, or evidence of the proposal the directive was ratified
	// from. It is returned with History, and never changes a directive (#320).
	SourceOf []string `json:"source_of,omitempty"`
	// Warnings are notes on the write that returned this learning (learning_add,
	// learning_recommend), when the text written looks like a secret. Every read leaves them
	// out. A learning that matches is also held back from the AI review (HeldBack).
	Warnings []Warning `json:"warnings,omitempty"`
}

// LearningDecision is one decision of the operator on a learning, kept in its history (#320).
// Status is what was decided: any status learning_decide sets, or deferred, which keeps the
// learning proposed. Backfilled marks a row migration 0010 wrote when history began. Those rows
// hold the decision in the learning's own columns at that time and nothing earlier: one row from
// those columns, and, where a directive's ratification applied, or is taken to have applied, that decision, a second, applied row
// from the directive's ratifier and ratification time. Inferred marks a
// backfilled row that is a deduction, not a record: both rows (accepted, then applied by the
// directive) of an applied learning that a directive proposal ratified after its decision cites.
// The columns cannot tell that from a learning applied by hand which the ratification then left
// alone (CONTRACT §9 item 62).
type LearningDecision struct {
	Status        LearningStatus `json:"status"`
	Note          string         `json:"note,omitempty"`
	SupersededBy  *int64         `json:"superseded_by,omitempty"`
	DeferredUntil *time.Time     `json:"deferred_until,omitempty"`
	DecidedBy     string         `json:"decided_by"`
	DecidedAt     time.Time      `json:"decided_at"`
	Backfilled    bool           `json:"backfilled,omitempty"`
	Inferred      bool           `json:"inferred,omitempty"`
}

type DirectiveScope string

const (
	ScopeGlobal  DirectiveScope = "global"
	ScopeProject DirectiveScope = "project"
	ScopeAgent   DirectiveScope = "agent"
)

type DirectiveStatus string

const (
	DirectiveActive  DirectiveStatus = "active"
	DirectiveRetired DirectiveStatus = "retired"
)

type Directive struct {
	ID             int64           `json:"id"`
	Code           string          `json:"code"` // D-0001
	Scope          DirectiveScope  `json:"scope"`
	Project        string          `json:"project,omitempty"` // set only for scope project
	Agent          string          `json:"agent,omitempty"`   // set only for scope agent: a role name
	Title          string          `json:"title"`
	AppliesWhen    string          `json:"applies_when,omitempty"`
	Rule           string          `json:"rule"`
	Rationale      string          `json:"rationale,omitempty"`
	ReviewerCheck  string          `json:"reviewer_check,omitempty"`
	Example        string          `json:"example,omitempty"`
	Status         DirectiveStatus `json:"status"`
	SourceLearning *int64          `json:"source_learning,omitempty"`
	SourceProposal *int64          `json:"source_proposal,omitempty"` // #306
	RatifiedBy     string          `json:"ratified_by"`
	RatifiedAt     time.Time       `json:"ratified_at"`
	RetiredAt      *time.Time      `json:"retired_at,omitempty"`
	// ReviewBy is the time the directive is due for review (decision D16). It is
	// set on every active directive; a directive past it is expired.
	ReviewBy *time.Time `json:"review_by,omitempty"`
}

// ProposalStatus is where a directive proposal stands (#306).
type ProposalStatus string

const (
	ProposalProposed ProposalStatus = "proposed"
	ProposalRatified ProposalStatus = "ratified"
	ProposalDeclined ProposalStatus = "declined"
)

// DirectiveBudget is the length, in characters, a directive should stay within: the sum of
// its title, applies_when, rule, rationale, reviewer_check and example. task_current and
// recall give an agent up to DirectiveCap directives, so 12 at this length are about 9,600
// characters, within the 10,000 a client takes from a hook. It is advice: nothing is
// refused for passing it (#306).
const DirectiveBudget = 800

// DirectiveLength is the length DirectiveBudget measures, in characters (runes).
func DirectiveLength(title, appliesWhen, rule, rationale, reviewerCheck, example string) int {
	n := 0
	for _, s := range []string{title, appliesWhen, rule, rationale, reviewerCheck, example} {
		n += utf8.RuneCountInString(s)
	}
	return n
}

// Evidence is what a directive proposal comes from: learnings, and tasks whose close
// lessons say the same (#306).
type Evidence struct {
	Learnings []int64  `json:"learnings,omitempty"`
	Tasks     []string `json:"tasks,omitempty"`
}

// DirectiveProposal is a directive an agent drafted for the operator to ratify or decline
// (#306). Directive is the code it became once ratified. Length is DirectiveLength of its
// fields, and Budget is DirectiveBudget.
type DirectiveProposal struct {
	ID            int64          `json:"id"`
	Project       string         `json:"project"`
	Agent         string         `json:"agent"`
	Scope         DirectiveScope `json:"scope"`
	Role          string         `json:"role,omitempty"`
	Title         string         `json:"title"`
	AppliesWhen   string         `json:"applies_when,omitempty"`
	Rule          string         `json:"rule"`
	Rationale     string         `json:"rationale,omitempty"`
	ReviewerCheck string         `json:"reviewer_check,omitempty"`
	Example       string         `json:"example,omitempty"`
	Evidence      Evidence       `json:"evidence"`
	Status        ProposalStatus `json:"status"`
	Directive     string         `json:"directive,omitempty"`
	DecidedBy     string         `json:"decided_by,omitempty"`
	DecidedAt     *time.Time     `json:"decided_at,omitempty"`
	DecisionNote  string         `json:"decision_note,omitempty"`
	CreatedAt     time.Time      `json:"created_at"`
	Length        int            `json:"length"`
	Budget        int            `json:"budget"`
	// Warnings are notes on the directive_propose write that returned this proposal, when its
	// text looks like a secret. Every read leaves them out.
	Warnings []Warning `json:"warnings,omitempty"`
}

// BrowsedDirective is a directive as directive_browse lists it (CONTRACT §8.1). It has
// the fields of Directive. Expired is set on an active directive whose review_by is
// before now. Only directive_browse sets it: directive_list leaves expired directives
// out and counts them instead.
type BrowsedDirective struct {
	Directive
	Expired bool `json:"expired,omitempty"`
	// Recommendation is the newest decision the AI review suggested on an active directive, when it made one
	// (PLAN M6.8 item 7), unless the operator has reaffirmed the directive since: a suggestion made before the
	// directive's newest reaffirmation is not carried. It changes nothing about the directive: only the operator's
	// calls do.
	Recommendation *DirectiveRecommendation `json:"recommendation,omitempty"`
}

// DirectiveRecommendation is the newest suggested decision on a directive, as directive_browse carries it
// (DESIGN §10.5). Verdict is one of DirectiveSuggestions. MergeInto is the code of the directive that takes over,
// set for the verdict merge only. Model is the model name the suggestion was made with, when one was stored. It
// never changes the directive's status.
type DirectiveRecommendation struct {
	Verdict   DirectiveSuggestion `json:"verdict"`
	MergeInto string              `json:"merge_into,omitempty"`
	Reason    string              `json:"reason"`
	Cites     Cites               `json:"cites"`
	Agent     string              `json:"agent"`
	Model     string              `json:"model,omitempty"`
	At        time.Time           `json:"at"`
}

// ClosePolicy is what task_close requires (DESIGN.md §3.7). Each field turns
// one requirement on; DefaultSettings turns them all on.
type ClosePolicy struct {
	RequireSummary         bool `json:"require_summary"`
	RequireCriteriaResults bool `json:"require_criteria_results"`
	RequireLessons         bool `json:"require_lessons"`
	RequireMistakes        bool `json:"require_mistakes"`
	RequireNoActiveSteps   bool `json:"require_no_active_steps"`
}

type ProjectSettings struct {
	ParallelTasks bool        `json:"parallel_tasks"`
	ClosePolicy   ClosePolicy `json:"close_policy"`
}

// DefaultSettings are a new project's settings.
func DefaultSettings() ProjectSettings {
	return ProjectSettings{
		ClosePolicy: ClosePolicy{
			RequireSummary:         true,
			RequireCriteriaResults: true,
			RequireLessons:         true,
			RequireMistakes:        true,
			RequireNoActiveSteps:   true,
		},
	}
}

// decodeSettings reads a stored settings object. Every reader of the column uses it,
// project_list and the close rules alike, so the settings the UI shows are the ones the
// close policy enforces (DESIGN §3.6). The object is decoded onto DefaultSettings: a switch
// it leaves out keeps its default, and '{}', the column default, reads as the defaults
// (CONTRACT §8.1). A value that is a JSON string, number or array, or malformed, is an
// error. A JSON null is not an error: it leaves DefaultSettings in place, which is the
// same as '{}'.
func decodeSettings(raw string) (ProjectSettings, error) {
	s := DefaultSettings()
	if err := json.Unmarshal([]byte(raw), &s); err != nil {
		return ProjectSettings{}, err
	}
	return s, nil
}

// Project is created on its first agent call; nothing registers it first.
type Project struct {
	Name        string          `json:"name"`
	DisplayName string          `json:"display_name,omitempty"`
	Settings    ProjectSettings `json:"settings"`
	CreatedAt   time.Time       `json:"created_at"`
	LastSeenAt  time.Time       `json:"last_seen_at"`
	// Archived is true for an archived project (CONTRACT §9 item 107). A project list never holds
	// one; a read of a project by name does, with this set.
	Archived bool `json:"archived,omitempty"`
}
