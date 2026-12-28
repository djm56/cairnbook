package core

import "encoding/json"

// Request and result types, one pair per call. docs/CONTRACT.md documents
// each field's rules; validation lives in the Service implementation.
//
// Paged calls take Limit (0 means the call's default; the maximum is
// MaxLimit) and Cursor (empty for the first page; afterwards the Next value
// of the previous result). An empty Next means there is no further page.

const MaxLimit = 100

// StepRef names a step by its ID or by its displayed Number. Exactly one is
// set. The fields are pointers so that "not given" (nil) and a given zero
// differ: {} is invalid everywhere, while {"number": 0} is allowed only as
// StepAddRequest.After, meaning "before the first step" (CONTRACT §1.4, §3).
// Build a ref with IDRef or NumberRef.
type StepRef struct {
	ID     *int64 `json:"id,omitempty"`
	Number *int   `json:"number,omitempty"`
}

// IDRef returns a ref to the step with the given id.
func IDRef(id int64) StepRef { return StepRef{ID: &id} }

// NumberRef returns a ref to the step shown as n. NumberRef(0) is only valid
// as StepAddRequest.After.
func NumberRef(n int) StepRef { return StepRef{Number: &n} }

// StepInput is one step of a plan.
type StepInput struct {
	Title string `json:"title"`
	Agent string `json:"agent,omitempty"`
}

// ---- task_current ----

// TaskCurrent is the active task, or Task nil when none is active.
type TaskCurrent struct {
	Task         *Task       `json:"task"`
	Criteria     []Criterion `json:"criteria,omitempty"`
	Steps        []Step      `json:"steps,omitempty"`
	RecentEvents []Event     `json:"recent_events,omitempty"` // newest first, at most 5
	Directives   []Directive `json:"directives,omitempty"`    // that apply to the project, ranked, at most DirectiveCap
	Expired      int         `json:"expired"`                 // applicable directives past review_by, left out
	Omitted      int         `json:"omitted"`                 // applicable directives beyond the cap, left out
	// OtherActive counts further active tasks when the project allows
	// parallel tasks. Task is then the one started most recently.
	OtherActive int `json:"other_active,omitempty"`
}

// ---- task_start ----

type TaskStartRequest struct {
	Title       string      `json:"title"`
	Goal        string      `json:"goal"`
	Context     string      `json:"context,omitempty"`
	Constraints string      `json:"constraints,omitempty"`
	Priority    Priority    `json:"priority,omitempty"` // default normal
	Criteria    []string    `json:"criteria,omitempty"`
	KeyFiles    []TaskFile  `json:"key_files,omitempty"`
	Steps       []StepInput `json:"steps,omitempty"`
	// Queue creates the task open instead of active.
	Queue bool `json:"queue,omitempty"`
}

type TaskStartResult struct {
	ID     string     `json:"id"`
	Status TaskStatus `json:"status"`
	Steps  []Step     `json:"steps,omitempty"`
	// Warnings are notes on the brief and plan just written, when their text looks like a secret.
	Warnings []Warning `json:"warnings,omitempty"`
}

// ---- task_get ----

type TaskSection string

const (
	SectionAll    TaskSection = ""
	SectionBrief  TaskSection = "brief"
	SectionSteps  TaskSection = "steps"
	SectionEvents TaskSection = "events"
	SectionClose  TaskSection = "close"
)

// TaskGetRequest asks for one task, or one section of it. Limit, Cursor and
// Step page and filter the events section only. With any other section they
// are invalid (CONTRACT §2).
type TaskGetRequest struct {
	ID      string      `json:"id"`
	Section TaskSection `json:"section,omitempty"`
	Limit   int         `json:"limit,omitempty"`  // section events: default 20
	Cursor  string      `json:"cursor,omitempty"` // section events
	Step    *StepRef    `json:"step,omitempty"`   // section events: one step's events
}

// TaskDetail is one task. Task is always set; the other fields are filled
// for the requested section only (all of them for SectionAll).
type TaskDetail struct {
	Task            Task        `json:"task"`
	Criteria        []Criterion `json:"criteria,omitempty"`  // brief, close
	KeyFiles        []TaskFile  `json:"key_files,omitempty"` // brief
	Steps           []Step      `json:"steps,omitempty"`     // steps
	Events          []Event     `json:"events,omitempty"`    // events: newest first; 20 unless paged
	Next            string      `json:"next,omitempty"`      // events: cursor of the next page
	Lessons         []Lesson    `json:"lessons,omitempty"`   // close
	NoLessonsReason string      `json:"no_lessons_reason,omitempty"`
	Mistakes        []Mistake   `json:"mistakes,omitempty"`     // close
	Deliverables    []TaskFile  `json:"deliverables,omitempty"` // close
}

// MarshalJSON writes a TaskDetail with the tags above, except for events. The
// events key is written whenever the call read the events section, even as [],
// because omitempty would drop an empty list. The other sections keep omitempty,
// so a brief has no events key. A nil Events is not read, and is left out.
func (d TaskDetail) MarshalJSON() ([]byte, error) {
	type plain TaskDetail // the same fields, without this method
	var events *[]Event
	if d.Events != nil {
		events = &d.Events
	}
	return json.Marshal(struct {
		plain
		Events *[]Event `json:"events,omitempty"`
	}{plain: plain(d), Events: events})
}

// ---- task_list ----

type TaskListRequest struct {
	Status []TaskStatus `json:"status,omitempty"` // empty means all
	Limit  int          `json:"limit,omitempty"`  // default 20
	Cursor string       `json:"cursor,omitempty"`
}

type TaskList struct {
	Tasks []TaskSummary `json:"tasks"` // most recently updated first
	Next  string        `json:"next,omitempty"`
}

// ---- task_update ----

// TaskUpdateRequest changes the fields that are set. Title, Goal, Context,
// Constraints, Criteria and KeyFiles are the brief and may change only
// until the first step starts.
type TaskUpdateRequest struct {
	ID         string      `json:"id"`
	Status     *TaskStatus `json:"status,omitempty"` // open, active, blocked or abandoned
	Reason     string      `json:"reason,omitempty"` // required for blocked and abandoned; optional from blocked to active
	Priority   *Priority   `json:"priority,omitempty"`
	Owner      *string     `json:"owner,omitempty"`
	NextAction *string     `json:"next_action,omitempty"`
	Blockers   *string     `json:"blockers,omitempty"`

	Title       *string     `json:"title,omitempty"`
	Goal        *string     `json:"goal,omitempty"`
	Context     *string     `json:"context,omitempty"`
	Constraints *string     `json:"constraints,omitempty"`
	Criteria    *[]string   `json:"criteria,omitempty"`
	KeyFiles    *[]TaskFile `json:"key_files,omitempty"`
}

// ---- task_close ----

type CriterionOutcome struct {
	Ord      int             `json:"ord"`
	Result   CriterionResult `json:"result"`
	Evidence string          `json:"evidence,omitempty"`
}

// TaskCloseRequest closes a task. Lessons and Mistakes distinguish absent
// (nil: not supplied) from empty (supplied, nothing to record); the close
// policy treats them differently, so encoders must not drop empty lists.
type TaskCloseRequest struct {
	ID              string             `json:"id"`
	Outcome         TaskStatus         `json:"outcome"` // done or failed
	Summary         string             `json:"summary"`
	Criteria        []CriterionOutcome `json:"criteria"`
	Lessons         []Lesson           `json:"lessons"`
	NoLessonsReason string             `json:"no_lessons_reason,omitempty"`
	Mistakes        []Mistake          `json:"mistakes"`
	Deliverables    []TaskFile         `json:"deliverables,omitempty"`
}

// The keys a refused task_close lists in Error.Missing.
const (
	MissingOutcome     = "outcome"
	MissingSummary     = "summary"
	MissingCriteria    = "criteria"
	MissingLessons     = "lessons"
	MissingMistakes    = "mistakes"
	MissingActiveSteps = "active_steps"
)

// ---- step_plan, step_add, step_update ----

type StepPlanRequest struct {
	TaskID string      `json:"task_id"`
	Steps  []StepInput `json:"steps"`
}

type StepList struct {
	Steps []Step `json:"steps"`
	// Warnings are notes on the plan just written, when a step title looks like a secret.
	Warnings []Warning `json:"warnings,omitempty"`
}

type StepAddRequest struct {
	TaskID string   `json:"task_id"`
	After  *StepRef `json:"after,omitempty"` // nil appends at the end
	Title  string   `json:"title"`
	Agent  string   `json:"agent,omitempty"`
}

type StepAction string

const (
	StepStart  StepAction = "start"
	StepFinish StepAction = "finish"
	StepFail   StepAction = "fail"
	StepSkip   StepAction = "skip"
)

type StepUpdateRequest struct {
	TaskID  string     `json:"task_id"`
	Step    StepRef    `json:"step"`
	Action  StepAction `json:"action"`
	Summary string     `json:"summary,omitempty"` // required for finish, fail and skip
	Agent   *string    `json:"agent,omitempty"`   // reassign the step
}

// ---- event_log ----

type EventLogRequest struct {
	TaskID string          `json:"task_id"`
	Step   *StepRef        `json:"step,omitempty"`
	Kind   EventKind       `json:"kind"`
	Text   string          `json:"text"`
	Data   json.RawMessage `json:"data,omitempty"` // a JSON object, if set
}

// ---- learning_add, learning_list ----

type LearningAddRequest struct {
	TaskID    string       `json:"task_id,omitempty"`
	Kind      LearningKind `json:"kind"`
	Title     string       `json:"title"`
	Body      string       `json:"body"`
	Target    string       `json:"target,omitempty"`
	Rationale string       `json:"rationale,omitempty"`
	Example   string       `json:"example,omitempty"`
	// Category is an optional short label, lower case words joined by hyphens, such as
	// brief-writing (#305).
	Category string `json:"category,omitempty"`
}

type LearningListRequest struct {
	Status []LearningStatus `json:"status,omitempty"` // empty means all
	Kind   []LearningKind   `json:"kind,omitempty"`   // empty means all
	// AllProjects lists every project's learnings; otherwise only the
	// caller's.
	AllProjects bool   `json:"all_projects,omitempty"`
	Target      string `json:"target,omitempty"`
	// TaskID lists only the learnings proposed with this task_id (#303).
	TaskID string `json:"task_id,omitempty"`
	// Category lists only the learnings with this category (#305).
	Category string `json:"category,omitempty"`
	// Deferred, when set, lists only the learnings deferred past now (true), or only
	// those that are not (false) (#305).
	Deferred *bool  `json:"deferred,omitempty"`
	Limit    int    `json:"limit,omitempty"`  // default 20
	Cursor   string `json:"cursor,omitempty"` // exclusive with offset
	// ID, when set, lists only the learning with that id, and each learning comes back with its
	// History and SourceOf (#320). It is 1 or more; 0 is no filter.
	ID int64 `json:"id,omitempty"`
	// Offset, when set, skips that many learnings instead of resuming at a Cursor, and the
	// answer carries Total. A request that sets both is invalid (#320). 0 or more.
	Offset *int `json:"offset,omitempty"`
}

// LearningList is a page of learnings, newest first. Total is set when the request sent an
// offset: the number of learnings that match its filters, whatever page it asked for, counted in
// the same snapshot as the page (#320). Without an offset it is left out, as before.
type LearningList struct {
	Learnings []Learning `json:"learnings"` // newest first
	Next      string     `json:"next,omitempty"`
	Total     *int       `json:"total,omitempty"`
}

// ---- directive_list ----

type DirectiveListRequest struct {
	// Agent narrows the result to directives for this role, plus the
	// global and project ones. Empty returns global and project directives
	// and every agent-scoped one.
	Agent string `json:"agent,omitempty"`
}

type DirectiveList struct {
	Directives []Directive `json:"directives"` // ranked: agent, project, global; newest first; at most DirectiveCap
	Expired    int         `json:"expired"`    // applicable directives past review_by, left out
	Omitted    int         `json:"omitted"`    // applicable directives beyond the cap, left out
}

// ---- recall ----

type RecallRequest struct {
	Goal  string `json:"goal"`
	Agent string `json:"agent,omitempty"` // narrows directives as in directive_list
	Limit int    `json:"limit,omitempty"` // per list; default 5
}

type LessonHit struct {
	TaskID  string `json:"task_id"`
	Project string `json:"project"`
	Lesson
}

type MistakeHit struct {
	TaskID  string `json:"task_id"`
	Project string `json:"project"`
	Mistake
}

// RecallResult answers "what should I know before this task". Directives
// are those that apply to the caller's project; lessons, mistakes and tasks
// come from every project, best match first.
type RecallResult struct {
	Directives []Directive   `json:"directives"` // ranked and capped as directive_list
	Expired    int           `json:"expired"`    // applicable directives past review_by, left out
	Omitted    int           `json:"omitted"`    // applicable directives beyond the cap, left out
	Lessons    []LessonHit   `json:"lessons"`
	Mistakes   []MistakeHit  `json:"mistakes"`
	Tasks      []TaskSummary `json:"tasks"`
}

// ---- search ----

type HitKind string

const (
	HitTask      HitKind = "task"
	HitEvent     HitKind = "event"
	HitLearning  HitKind = "learning"
	HitDirective HitKind = "directive"
	HitNote      HitKind = "note"
	HitLesson    HitKind = "lesson"
	HitMistake   HitKind = "mistake"
)

type SearchRequest struct {
	Query       string    `json:"query"`
	Kinds       []HitKind `json:"kinds,omitempty"` // empty means all
	AllProjects bool      `json:"all_projects,omitempty"`
	Limit       int       `json:"limit,omitempty"` // default 10
	Cursor      string    `json:"cursor,omitempty"`
}

type SearchHit struct {
	Kind    HitKind `json:"kind"`
	ID      string  `json:"id"` // the task id, the code of a directive, or a row id
	Project string  `json:"project,omitempty"`
	TaskID  string  `json:"task_id,omitempty"`
	Title   string  `json:"title"`
	Snippet string  `json:"snippet"`
}

type SearchResult struct {
	Hits []SearchHit `json:"hits"` // best match first
	Next string      `json:"next,omitempty"`
}

// ---- the web UI's reads (CONTRACT §8.1) ----
//
// An operator or a viewer may make these, and they need no project. They list across
// projects and create no project row. The dashboard figures are defined in CONTRACT §8.1.

// ProjectListRequest asks for projects in name order. Project, when set, names one
// project exactly, and the answer is that project or not_found.
type ProjectListRequest struct {
	Project string `json:"project,omitempty"`
	Limit   int    `json:"limit,omitempty"` // default 20
	Cursor  string `json:"cursor,omitempty"`
}

// ProjectList is a page of projects, ordered by name.
type ProjectList struct {
	Projects []Project `json:"projects"`
	Next     string    `json:"next,omitempty"`
}

// MaxTaskQueryLength is the longest Query a TaskBrowseRequest may carry, in characters
// (runes). A longer one is invalid.
const MaxTaskQueryLength = 200

// TaskBrowseRequest asks for tasks of every project, or of Project when it is set.
// Status is a list, and empty means every status.
//
// Query keeps the tasks that match it: it is split on white space, and a task matches when
// every word appears in its title or its goal, ignoring case. Offset, when set, skips that
// many tasks instead of resuming at a Cursor; a request that sets both is invalid. Both
// are optional, and a request without them behaves as it did before they were added.
//
// A list across projects leaves out the tasks of archived projects unless IncludeArchived is
// true. With Project set, the project's tasks list whether or not it is archived, and
// IncludeArchived changes nothing.
type TaskBrowseRequest struct {
	Project         string       `json:"project,omitempty"`
	Status          []TaskStatus `json:"status,omitempty"`
	Query           string       `json:"query,omitempty"`            // at most MaxTaskQueryLength characters
	Limit           int          `json:"limit,omitempty"`            // default 20
	Cursor          string       `json:"cursor,omitempty"`           // exclusive with offset
	Offset          *int         `json:"offset,omitempty"`           // exclusive with cursor; 0 or more
	IncludeArchived bool         `json:"include_archived,omitempty"` // across projects: keep archived projects' tasks
}

// TaskBrowse is a page of tasks, most recently updated first. Total is the number of tasks
// that match the request's filters, whatever page it asked for.
type TaskBrowse struct {
	Tasks []TaskSummary `json:"tasks"`
	Next  string        `json:"next,omitempty"`
	Total int           `json:"total"`
}

// DirectiveBrowseRequest asks for the directives of one state, every one of them and
// none capped. State is active (the default) or retired.
//
// IncludeCap asks for the cap view (DirectiveBrowse.CapOmitted). It is off by default
// because the view costs a store read for each project and role; only the Directives
// list page asks for it.
type DirectiveBrowseRequest struct {
	State      DirectiveStatus `json:"state,omitempty"`
	Limit      int             `json:"limit,omitempty"` // default 20
	Cursor     string          `json:"cursor,omitempty"`
	IncludeCap bool            `json:"include_cap,omitempty"`
}

// DirectiveBrowse is a page of directives in the order of their state.
//
// CapOmitted is set only when the request had IncludeCap, on the first page of the active
// list (a request with no cursor), and lists, for each project and role that has any, the
// active directives the cap of DirectiveCap leaves out of directive_list, task_current and
// recall, and for each project the listing of directive_list with no agent (CONTRACT §9
// item 110). A project and role the cap leaves nothing out of has no group.
type DirectiveBrowse struct {
	Directives []BrowsedDirective  `json:"directives"`
	Next       string              `json:"next,omitempty"`
	CapOmitted []DirectiveCapGroup `json:"cap_omitted,omitempty"`
}

// DirectiveCapGroup is the directives the cap leaves out for one project and one role.
// Agent is the role, or empty for a caller whose role has no agent-scoped directive of
// its own. AllRoles is set instead for the listing of directive_list with no agent, where
// every role's agent-scoped directives compete for the slots; Agent is then empty too, so
// AllRoles is what tells that group from the no-role one. Omitted is in rank order, the
// highest ranked first, and is never empty.
type DirectiveCapGroup struct {
	Project  string         `json:"project"`
	Agent    string         `json:"agent,omitempty"`
	AllRoles bool           `json:"all_roles,omitempty"`
	Omitted  []DirectiveRef `json:"omitted"`
}

// DirectiveRef names a directive without its text: enough to list it and link to it.
type DirectiveRef struct {
	Code    string         `json:"code"`
	Title   string         `json:"title"`
	Scope   DirectiveScope `json:"scope"`
	Project string         `json:"project,omitempty"` // set only for scope project
	Agent   string         `json:"agent,omitempty"`   // set only for scope agent
}

// Dashboard is the figures of the web UI's dashboard (CONTRACT §8.1, §9 item 51). Every
// figure is read from one snapshot, at the server's time when the read starts.
type Dashboard struct {
	Running    DashboardRunning    `json:"running"`
	Waiting    DashboardWaiting    `json:"waiting"`
	Quality    DashboardQuality    `json:"quality_30d"`
	Monthly    []DashboardMonth    `json:"monthly"` // six UTC months, oldest first
	Directives DashboardDirectives `json:"directives"`
}

// DashboardRunning is the active tasks: their number, and the first DashboardRunningLimit
// of them, most recently updated first.
type DashboardRunning struct {
	Count int           `json:"count"`
	Tasks []TaskSummary `json:"tasks"`
}

// DashboardWaiting counts what waits for the operator.
type DashboardWaiting struct {
	ProposedLearnings int `json:"proposed_learnings"`
	BlockedTasks      int `json:"blocked_tasks"`
	ExpiredDirectives int `json:"expired_directives"`
	// ProposedDirectives is the number of directive proposals still waiting (#306).
	ProposedDirectives int `json:"proposed_directives"`
}

// DashboardQuality is the tasks closed in the 30 days before now (done or failed), with
// the criteria and high-impact mistakes recorded at those closes.
type DashboardQuality struct {
	Closed             int `json:"closed"`
	Done               int `json:"done"`
	CriteriaMet        int `json:"criteria_met"`
	CriteriaTotal      int `json:"criteria_total"`
	HighImpactMistakes int `json:"high_impact_mistakes"`
}

// DashboardMonth is one UTC calendar month of the dashboard's history.
type DashboardMonth struct {
	Month              string `json:"month"` // YYYY-MM
	Closed             int    `json:"closed"`
	Done               int    `json:"done"`
	HighImpactMistakes int    `json:"high_impact_mistakes"`
	DirectivesRatified int    `json:"directives_ratified"`
}

// DashboardDirectives counts the directives. OldestReviewBy and OldestAgeDays are left
// out when no directive is active. OldestAgeDays is a pointer so that an age of zero is
// still written.
type DashboardDirectives struct {
	Active         int    `json:"active"`
	Expired        int    `json:"expired"`
	OldestReviewBy string `json:"oldest_review_by,omitempty"` // YYYY-MM-DD
	OldestAgeDays  *int   `json:"oldest_age_days,omitempty"`
}

// ---- operator calls ----

type LearningDecideRequest struct {
	ID           int64          `json:"id"`
	Status       LearningStatus `json:"status"`                  // anything but proposed, or deferred
	SupersededBy *int64         `json:"superseded_by,omitempty"` // required for superseded
	Note         string         `json:"note,omitempty"`
	// Until is the day a deferral ends, YYYY-MM-DD in UTC, for status deferred only. It must
	// be after today; empty is DeferDays from today (#305).
	Until string `json:"until,omitempty"`
}

// LearningRecommendRequest is an agent's suggested decision on a proposed learning of its
// project (#305). It never changes the learning's status.
type LearningRecommendRequest struct {
	ID           int64      `json:"id"`
	Verdict      Suggestion `json:"verdict"`
	SupersededBy *int64     `json:"superseded_by,omitempty"` // required for supersede
	Reason       string     `json:"reason"`
	Cites        Cites      `json:"cites,omitempty"`
}

// DirectiveRatifyRequest creates an active directive. When FromLearning is
// set, that learning must be accepted, and becomes applied.
type DirectiveRatifyRequest struct {
	FromLearning *int64 `json:"from_learning,omitempty"`
	// FromProposal names the directive proposal this ratifies (#306). The fields above and
	// below are the directive as ratified, which the operator may have edited. Not with
	// FromLearning.
	FromProposal  *int64         `json:"from_proposal,omitempty"`
	Scope         DirectiveScope `json:"scope"`
	Project       string         `json:"project,omitempty"` // required for scope project
	Agent         string         `json:"agent,omitempty"`   // required for scope agent
	Title         string         `json:"title"`
	AppliesWhen   string         `json:"applies_when,omitempty"`
	Rule          string         `json:"rule"`
	Rationale     string         `json:"rationale,omitempty"`
	ReviewerCheck string         `json:"reviewer_check,omitempty"`
	Example       string         `json:"example,omitempty"`
	// ReviewBy is a calendar day, YYYY-MM-DD in UTC. The directive is expired from
	// 00:00 UTC of that day, so it is due at the start of the day, not after it. It
	// must be after today. Empty means 90 days from ratification.
	ReviewBy string `json:"review_by,omitempty"`
}

// DirectiveProposeRequest is an agent's draft of a directive from a group of evidence (#306).
// The fields are the ratify fields; Role is the agent role for scope agent. Evidence names
// the learnings and tasks the rule comes from, at least one.
type DirectiveProposeRequest struct {
	Scope         DirectiveScope `json:"scope"`
	Role          string         `json:"role,omitempty"`
	Title         string         `json:"title"`
	AppliesWhen   string         `json:"applies_when,omitempty"`
	Rule          string         `json:"rule"`
	Rationale     string         `json:"rationale,omitempty"`
	ReviewerCheck string         `json:"reviewer_check,omitempty"`
	Example       string         `json:"example,omitempty"`
	Evidence      Evidence       `json:"evidence"`
}

// DirectiveProposalListRequest lists directive proposals, newest first (#306). An empty
// Status lists every status. AllProjects is as for learning_list.
type DirectiveProposalListRequest struct {
	Status      []ProposalStatus `json:"status,omitempty"`
	AllProjects bool             `json:"all_projects,omitempty"`
	Limit       int              `json:"limit,omitempty"`
	Cursor      string           `json:"cursor,omitempty"`
}

// DirectiveProposalList is a page of directive proposals.
type DirectiveProposalList struct {
	Proposals []DirectiveProposal `json:"proposals"`
	Next      string              `json:"next,omitempty"`
}

// DirectiveProposalDeclineRequest declines a directive proposal with the operator's note,
// which is required (#306).
type DirectiveProposalDeclineRequest struct {
	ID   int64  `json:"id"`
	Note string `json:"note"`
}

type DirectiveRetireRequest struct {
	Code string `json:"code"`
}

// DirectiveReaffirmRequest moves the review_by of an active directive, in place (CONTRACT
// §8). ReviewBy is a YYYY-MM-DD day in UTC, after today. Empty means DirectiveReviewDays
// from now.
type DirectiveReaffirmRequest struct {
	Code     string `json:"code"`
	ReviewBy string `json:"review_by,omitempty"`
}

// ProjectSettingsRequest replaces a project's settings. The call replaces the
// whole object, so Settings must give every switch: a nil Settings, or one with
// any switch left nil, is invalid rather than read as off (CONTRACT §8, §9 item 23).
type ProjectSettingsRequest struct {
	Project     string         `json:"project"`
	DisplayName *string        `json:"display_name,omitempty"`
	Settings    *SettingsInput `json:"settings,omitempty"`
}

// SettingsInput is a project's settings as a call gives them. It mirrors
// ProjectSettings with a pointer on every switch, so a switch the call leaves
// out is nil and can be told from one set to false.
type SettingsInput struct {
	ParallelTasks *bool             `json:"parallel_tasks"`
	ClosePolicy   *ClosePolicyInput `json:"close_policy"`
}

// ClosePolicyInput mirrors ClosePolicy with a pointer on every switch.
type ClosePolicyInput struct {
	RequireSummary         *bool `json:"require_summary"`
	RequireCriteriaResults *bool `json:"require_criteria_results"`
	RequireLessons         *bool `json:"require_lessons"`
	RequireMistakes        *bool `json:"require_mistakes"`
	RequireNoActiveSteps   *bool `json:"require_no_active_steps"`
}

// AsInput gives s as a complete SettingsInput, with every switch set. Callers
// use it to send a whole object, such as DefaultSettings with one switch changed.
func (s ProjectSettings) AsInput() *SettingsInput {
	cp := s.ClosePolicy
	return &SettingsInput{
		ParallelTasks: &s.ParallelTasks,
		ClosePolicy: &ClosePolicyInput{
			RequireSummary:         &cp.RequireSummary,
			RequireCriteriaResults: &cp.RequireCriteriaResults,
			RequireLessons:         &cp.RequireLessons,
			RequireMistakes:        &cp.RequireMistakes,
			RequireNoActiveSteps:   &cp.RequireNoActiveSteps,
		},
	}
}

// complete returns in as ProjectSettings when every switch is given. Otherwise
// it returns the JSON names of the switches that are missing, and the settings
// returned must not be used. A nil in has every switch missing.
func (in *SettingsInput) complete() (ProjectSettings, []string) {
	var s ProjectSettings
	if in == nil {
		return s, []string{"parallel_tasks", "close_policy"}
	}
	var missing []string
	if in.ParallelTasks == nil {
		missing = append(missing, "parallel_tasks")
	} else {
		s.ParallelTasks = *in.ParallelTasks
	}
	if in.ClosePolicy == nil {
		return s, append(missing, "close_policy")
	}
	cp := in.ClosePolicy
	switches := []struct {
		name string
		in   *bool
		out  *bool
	}{
		{"close_policy.require_summary", cp.RequireSummary, &s.ClosePolicy.RequireSummary},
		{"close_policy.require_criteria_results", cp.RequireCriteriaResults, &s.ClosePolicy.RequireCriteriaResults},
		{"close_policy.require_lessons", cp.RequireLessons, &s.ClosePolicy.RequireLessons},
		{"close_policy.require_mistakes", cp.RequireMistakes, &s.ClosePolicy.RequireMistakes},
		{"close_policy.require_no_active_steps", cp.RequireNoActiveSteps, &s.ClosePolicy.RequireNoActiveSteps},
	}
	for _, sw := range switches {
		if sw.in == nil {
			missing = append(missing, sw.name)
			continue
		}
		*sw.out = *sw.in
	}
	return s, missing
}
