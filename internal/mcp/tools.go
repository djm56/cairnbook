package mcp

import (
	"context"
	"encoding/json"

	"github.com/djm56/cairnbook/internal/core"
)

// register adds the sixteen tools of DESIGN.md §4 to s, each one call of svc. The
// eight write tools take the caller's agent as "agent" (CONTRACT §1.1). The step
// tools name the step's assignee "assignee", since "agent" is the caller there.
func register(s *Server, svc core.Service) {
	addTool(s, "task_current",
		"The active task, steps, events, and the directives for this project and your agent (agent arg). Ranked, at most 12; expired and omitted count the rest.", false,
		func(ctx context.Context, _ taskCurrentIn) (any, error) {
			// The agent argument is already the caller's agent (addTool), so the
			// role core lists agent-scoped directives for.
			return svc.TaskCurrent(ctx)
		})

	addTool(s, "task_start",
		"Start a task with its brief and an optional plan. Returns its id. Refused while another task is active, unless the project allows parallel tasks.", true,
		func(ctx context.Context, in taskStartIn) (any, error) {
			return svc.TaskStart(ctx, core.TaskStartRequest{
				Title: in.Title, Goal: in.Goal, Context: in.Context, Constraints: in.Constraints,
				Priority: in.Priority, Criteria: in.Criteria, KeyFiles: in.KeyFiles, Steps: in.Steps, Queue: in.Queue,
			})
		})

	addTool(s, "task_get",
		"One task in full, or one section: brief, steps, events or close. events is the paged journal; limit, cursor and step filter it.", false,
		func(ctx context.Context, in taskGetIn) (any, error) {
			return svc.TaskGet(ctx, core.TaskGetRequest{
				ID: in.ID, Section: in.Section, Limit: in.Limit, Cursor: in.Cursor, Step: in.Step,
			})
		})

	addTool(s, "task_list",
		"Recent tasks in this project, most recently updated first. Filter by status; paged.", false,
		func(ctx context.Context, in taskListIn) (any, error) {
			return svc.TaskList(ctx, core.TaskListRequest{Status: in.Status, Limit: in.Limit, Cursor: in.Cursor})
		})

	addTool(s, "task_update",
		"Change a task's status, priority, owner, next action or blockers, or edit its brief before any step starts. Only the fields given change.", true,
		func(ctx context.Context, in taskUpdateIn) (any, error) {
			return svc.TaskUpdate(ctx, core.TaskUpdateRequest{
				ID: in.ID, Status: in.Status, Reason: in.Reason, Priority: in.Priority, Owner: in.Owner,
				NextAction: in.NextAction, Blockers: in.Blockers, Title: in.Title, Goal: in.Goal,
				Context: in.Context, Constraints: in.Constraints, Criteria: in.Criteria, KeyFiles: in.KeyFiles,
			})
		})

	addTool(s, "task_close",
		"Close a task with its outcome, summary, criteria results, lessons and mistakes. Refused with the list of what is missing.", true,
		func(ctx context.Context, in taskCloseIn) (any, error) {
			return svc.TaskClose(ctx, core.TaskCloseRequest{
				ID: in.ID, Outcome: in.Outcome, Summary: in.Summary, Criteria: in.Criteria, Lessons: in.Lessons,
				NoLessonsReason: in.NoLessonsReason, Mistakes: in.Mistakes, Deliverables: in.Deliverables,
			})
		})

	addTool(s, "step_plan",
		"Replace the task's pending steps with this list. Started steps are kept. A pending step that has an event cannot be removed: skip it first.", true,
		func(ctx context.Context, in stepPlanIn) (any, error) {
			return svc.StepPlan(ctx, core.StepPlanRequest{TaskID: in.TaskID, Steps: in.Steps})
		})

	addTool(s, "step_add",
		"Insert one step after a given step, or at the end of the plan. after number 0 puts it first.", true,
		func(ctx context.Context, in stepAddIn) (any, error) {
			return svc.StepAdd(ctx, core.StepAddRequest{TaskID: in.TaskID, After: in.After, Title: in.Title, Agent: in.Assignee})
		})

	addTool(s, "step_update",
		"Start, finish, fail or skip a step. finish, fail and skip need a summary. assignee reassigns the step.", true,
		func(ctx context.Context, in stepUpdateIn) (any, error) {
			return svc.StepUpdate(ctx, core.StepUpdateRequest{
				TaskID: in.TaskID, Step: in.Step, Action: in.Action, Summary: in.Summary, Agent: in.Assignee,
			})
		})

	addTool(s, "event_log",
		"Append a journal event: note, blocked, unblocked, handoff, decision, review or custom. A review needs data with verdict, critical and warnings.", true,
		func(ctx context.Context, in eventLogIn) (any, error) {
			return svc.EventLog(ctx, core.EventLogRequest{
				TaskID: in.TaskID, Step: in.Step, Kind: in.Kind, Text: in.Text, Data: in.Data,
			})
		})

	addTool(s, "learning_add",
		"Propose a finding, pattern or agent note. It is stored as proposed; the operator decides what happens to it.", true,
		func(ctx context.Context, in learningAddIn) (any, error) {
			return svc.LearningAdd(ctx, core.LearningAddRequest{
				TaskID: in.TaskID, Kind: in.Kind, Title: in.Title, Body: in.Body,
				Target: in.Target, Rationale: in.Rationale, Example: in.Example, Category: in.Category,
			})
		})

	addTool(s, "learning_recommend",
		"Suggest a decision on a proposed learning: accept, reject, defer, or supersede by another. Give the reason and cite what it rests on. The status does not change; the operator decides.", true,
		func(ctx context.Context, in learningRecommendIn) (any, error) {
			return svc.LearningRecommend(ctx, core.LearningRecommendRequest{
				ID: in.ID, Verdict: in.Verdict, SupersededBy: in.SupersededBy, Reason: in.Reason, Cites: in.Cites,
			})
		})

	addTool(s, "learning_list",
		"Learnings in this project by status, kind, target or task, newest first. Set all_projects to see every project. Paged.", false,
		func(ctx context.Context, in learningListIn) (any, error) {
			return svc.LearningList(ctx, core.LearningListRequest{
				Status: in.Status, Kind: in.Kind, AllProjects: in.AllProjects, Target: in.Target, TaskID: in.TaskID, Category: in.Category, Deferred: in.Deferred,
				Limit: in.Limit, Cursor: in.Cursor, ID: in.ID, Offset: in.Offset,
			})
		})

	addTool(s, "directive_list",
		"Directives for this project, ranked agent, project, global; at most 12. expired: past review_by, left out. omitted: beyond the 12. agent: one role, or empty for every role.", false,
		func(ctx context.Context, in directiveListIn) (any, error) {
			return svc.DirectiveList(ctx, core.DirectiveListRequest{Agent: in.Agent})
		})

	addTool(s, "directive_propose",
		"Draft a directive from two or more learnings or tasks that say the same. Cite them as evidence. The operator ratifies or declines it. Keep it under 800 characters.", true,
		func(ctx context.Context, in directiveProposeIn) (any, error) {
			return svc.DirectivePropose(ctx, core.DirectiveProposeRequest{
				Scope: in.Scope, Role: in.Role, Title: in.Title, AppliesWhen: in.AppliesWhen, Rule: in.Rule,
				Rationale: in.Rationale, ReviewerCheck: in.ReviewerCheck, Example: in.Example, Evidence: in.Evidence,
			})
		})

	addTool(s, "directive_proposal_list",
		"Directive proposals in this project, newest first, by status: proposed, ratified or declined. Set all_projects to see every project. Paged.", false,
		func(ctx context.Context, in proposalListIn) (any, error) {
			return svc.DirectiveProposalList(ctx, core.DirectiveProposalListRequest{
				Status: in.Status, AllProjects: in.AllProjects, Limit: in.Limit, Cursor: in.Cursor,
			})
		})

	addTool(s, "recall",
		"For a goal: directives, lessons, mistakes and similar tasks, from all projects. Directives: this project and your agent (agent arg), ranked, at most 12; expired, omitted count the rest.", false,
		func(ctx context.Context, in recallIn) (any, error) {
			return svc.Recall(ctx, core.RecallRequest{Goal: in.Goal, Agent: in.Agent, Limit: in.Limit})
		})

	addTool(s, "search",
		"Full-text search over tasks, events, learnings, directives, lessons and mistakes. Plain words only. Paged.", false,
		func(ctx context.Context, in searchIn) (any, error) {
			return svc.Search(ctx, core.SearchRequest{
				Query: in.Query, Kinds: in.Kinds, AllProjects: in.AllProjects, Limit: in.Limit, Cursor: in.Cursor,
			})
		})
}

// The argument types of the tools. Each field's JSON name is the one CONTRACT
// names; the jsonschema tag is what a model reads as the field's description.
// A field that is absent is nil, or empty, and core reads it the same way it
// reads an absent field of the same request type.

type taskStartIn struct {
	Agent       string           `json:"agent" jsonschema:"the calling agent's own name, such as <your-agent-name>"`
	Title       string           `json:"title" jsonschema:"short name of the task"`
	Goal        string           `json:"goal" jsonschema:"one or two sentences: what done looks like"`
	Context     string           `json:"context,omitempty" jsonschema:"why now, background and links; a long brief goes here"`
	Constraints string           `json:"constraints,omitempty" jsonschema:"what must not change"`
	Priority    core.Priority    `json:"priority,omitempty" jsonschema:"low, normal, high or urgent; normal by default"`
	Criteria    []string         `json:"criteria,omitempty" jsonschema:"acceptance criteria, in order"`
	KeyFiles    []core.TaskFile  `json:"key_files,omitempty" jsonschema:"files the brief names: path and note"`
	Steps       []core.StepInput `json:"steps,omitempty" jsonschema:"the plan: each step has a title and an optional agent"`
	Queue       bool             `json:"queue,omitempty" jsonschema:"true creates the task open instead of active"`
}

// taskCurrentIn is the input of task_current. The agent is the caller's role, which
// names its agent-scoped directives (CONTRACT §2, §9 item 49). It is optional.
type taskCurrentIn struct {
	Agent string `json:"agent,omitempty" jsonschema:"the calling agent's own role, such as <your-role>; names its agent-scoped directives. Without it, the session's CAIRNBOOK_AGENT is used; with neither, none are listed"`
}

type taskGetIn struct {
	ID      string           `json:"id" jsonschema:"the task id, such as task-20261030-01"`
	Section core.TaskSection `json:"section,omitempty" jsonschema:"brief, steps, events or close; empty for all of them"`
	Limit   int              `json:"limit,omitempty" jsonschema:"events only: page size, 20 by default, 100 at most"`
	Cursor  string           `json:"cursor,omitempty" jsonschema:"events only: the next value from the last page"`
	Step    *core.StepRef    `json:"step,omitempty" jsonschema:"events only: one step's events, as {\"number\": n} or {\"id\": n}"`
}

type taskListIn struct {
	Status []core.TaskStatus `json:"status,omitempty" jsonschema:"statuses to list; empty lists all"`
	Limit  int               `json:"limit,omitempty" jsonschema:"page size, 20 by default, 100 at most"`
	Cursor string            `json:"cursor,omitempty" jsonschema:"the next value from the last page"`
}

type taskUpdateIn struct {
	Agent       string           `json:"agent" jsonschema:"the calling agent's own name, such as <your-agent-name>"`
	ID          string           `json:"id" jsonschema:"the task id"`
	Status      *core.TaskStatus `json:"status,omitempty" jsonschema:"open is not allowed here; active, blocked or abandoned"`
	Reason      string           `json:"reason,omitempty" jsonschema:"required for blocked and abandoned; optional when moving from blocked to active. It is written to the journal"`
	Priority    *core.Priority   `json:"priority,omitempty" jsonschema:"low, normal, high or urgent"`
	Owner       *string          `json:"owner,omitempty" jsonschema:"the agent leading the task"`
	NextAction  *string          `json:"next_action,omitempty" jsonschema:"the next thing to do"`
	Blockers    *string          `json:"blockers,omitempty" jsonschema:"what is blocking the task"`
	Title       *string          `json:"title,omitempty" jsonschema:"brief: only before any step starts"`
	Goal        *string          `json:"goal,omitempty" jsonschema:"brief: only before any step starts"`
	Context     *string          `json:"context,omitempty" jsonschema:"brief: only before any step starts"`
	Constraints *string          `json:"constraints,omitempty" jsonschema:"brief: only before any step starts"`
	Criteria    *[]string        `json:"criteria,omitempty" jsonschema:"brief: replaces the whole list"`
	KeyFiles    *[]core.TaskFile `json:"key_files,omitempty" jsonschema:"brief: replaces the whole list"`
}

type taskCloseIn struct {
	Agent           string                  `json:"agent" jsonschema:"the calling agent's own name, such as <your-agent-name>"`
	ID              string                  `json:"id" jsonschema:"the task id"`
	Outcome         core.TaskStatus         `json:"outcome,omitempty" jsonschema:"done or failed"`
	Summary         string                  `json:"summary,omitempty" jsonschema:"what was done, in a few sentences"`
	Criteria        []core.CriterionOutcome `json:"criteria,omitempty" jsonschema:"one result per acceptance criterion: ord, result met, partial, unmet or unclear, evidence"`
	Lessons         []core.Lesson           `json:"lessons,omitempty" jsonschema:"kind wrong-assumption, reuse or similar-task, with text, why and correction; or none with no_lessons_reason"`
	NoLessonsReason string                  `json:"no_lessons_reason,omitempty" jsonschema:"why there are no lessons"`
	Mistakes        []core.Mistake          `json:"mistakes,omitempty" jsonschema:"agent, mistake, impact low, med or high, correction and prevention; send [] for none"`
	Deliverables    []core.TaskFile         `json:"deliverables,omitempty" jsonschema:"files the task produced: path and note"`
}

type stepPlanIn struct {
	Agent  string           `json:"agent" jsonschema:"the calling agent's own name, such as <your-agent-name>"`
	TaskID string           `json:"task_id" jsonschema:"the task id"`
	Steps  []core.StepInput `json:"steps" jsonschema:"the new pending steps: a title and an optional agent each"`
}

type stepAddIn struct {
	Agent    string        `json:"agent" jsonschema:"the calling agent's own name, such as <your-agent-name>"`
	TaskID   string        `json:"task_id" jsonschema:"the task id"`
	After    *core.StepRef `json:"after,omitempty" jsonschema:"the step to insert after, as {\"number\": n} or {\"id\": n}; number 0 means first; absent means last"`
	Title    string        `json:"title" jsonschema:"what the step does"`
	Assignee string        `json:"assignee,omitempty" jsonschema:"the agent the step is for"`
}

type stepUpdateIn struct {
	Agent    string          `json:"agent" jsonschema:"the calling agent's own name, such as <your-agent-name>"`
	TaskID   string          `json:"task_id" jsonschema:"the task id"`
	Step     core.StepRef    `json:"step" jsonschema:"the step, as {\"number\": n} or {\"id\": n}"`
	Action   core.StepAction `json:"action" jsonschema:"start, finish, fail or skip"`
	Summary  string          `json:"summary,omitempty" jsonschema:"the result; needed for finish, fail and skip"`
	Assignee *string         `json:"assignee,omitempty" jsonschema:"reassign the step to this agent"`
}

type eventLogIn struct {
	Agent  string          `json:"agent" jsonschema:"the calling agent's own name, such as <your-agent-name>"`
	TaskID string          `json:"task_id" jsonschema:"the task id"`
	Step   *core.StepRef   `json:"step,omitempty" jsonschema:"the step the event is about, as {\"number\": n} or {\"id\": n}"`
	Kind   core.EventKind  `json:"kind" jsonschema:"note, blocked, unblocked, handoff, decision, review or custom"`
	Text   string          `json:"text" jsonschema:"what happened"`
	Data   json.RawMessage `json:"data,omitempty" jsonschema:"a review needs {\"verdict\": \"approved\" or \"not-approved\", \"critical\": n, \"warnings\": n}"`
}

type learningAddIn struct {
	Agent     string            `json:"agent" jsonschema:"the calling agent's own name, such as <your-agent-name>"`
	TaskID    string            `json:"task_id,omitempty" jsonschema:"the task the learning came from"`
	Kind      core.LearningKind `json:"kind" jsonschema:"finding, pattern or agent-note"`
	Title     string            `json:"title" jsonschema:"short title"`
	Body      string            `json:"body" jsonschema:"the suggestion, the solution or the note"`
	Target    string            `json:"target,omitempty" jsonschema:"what it would change: a file, a rule or an agent"`
	Rationale string            `json:"rationale,omitempty" jsonschema:"why"`
	Example   string            `json:"example,omitempty" jsonschema:"an example"`
	Category  string            `json:"category,omitempty" jsonschema:"an optional label: lower case words joined by hyphens, such as brief-writing"`
}

type learningRecommendIn struct {
	Agent        string          `json:"agent" jsonschema:"the calling agent's own name, such as <your-agent-name>"`
	ID           int64           `json:"id" jsonschema:"the id of a proposed learning in this project"`
	Verdict      core.Suggestion `json:"verdict" jsonschema:"accept, reject, defer or supersede"`
	SupersededBy *int64          `json:"superseded_by,omitempty" jsonschema:"for supersede: the learning that replaces this one"`
	Reason       string          `json:"reason" jsonschema:"why, in a few sentences, naming what it rests on"`
	Cites        core.Cites      `json:"cites,omitempty" jsonschema:"what the reason rests on: directives (codes such as D-0001), learnings (ids) and tasks (ids)"`
}

type learningListIn struct {
	Status      []core.LearningStatus `json:"status,omitempty" jsonschema:"statuses to list; empty lists all"`
	Kind        []core.LearningKind   `json:"kind,omitempty" jsonschema:"kinds to list; empty lists all"`
	AllProjects bool                  `json:"all_projects,omitempty" jsonschema:"true lists every project's learnings"`
	Target      string                `json:"target,omitempty" jsonschema:"only learnings with this target"`
	TaskID      string                `json:"task_id,omitempty" jsonschema:"only learnings proposed with this task_id"`
	Category    string                `json:"category,omitempty" jsonschema:"only learnings with this category"`
	Deferred    *bool                 `json:"deferred,omitempty" jsonschema:"true lists only learnings the operator deferred; false leaves them out"`
	Limit       int                   `json:"limit,omitempty" jsonschema:"page size, 20 by default, 100 at most"`
	Cursor      string                `json:"cursor,omitempty" jsonschema:"the next value from the last page"`
	ID          int64                 `json:"id,omitempty" jsonschema:"only the learning with this id, with its decision history and the directives it is a source of"`
	Offset      *int                  `json:"offset,omitempty" jsonschema:"skip this many learnings instead of resuming at a cursor, and return total; not with cursor"`
}

type directiveProposeIn struct {
	Agent         string              `json:"agent" jsonschema:"the calling agent's own name, such as <your-agent-name>"`
	Scope         core.DirectiveScope `json:"scope" jsonschema:"global, project (this project) or agent (one role)"`
	Role          string              `json:"role,omitempty" jsonschema:"for scope agent: the role it applies to, such as reviewer"`
	Title         string              `json:"title" jsonschema:"a short title"`
	AppliesWhen   string              `json:"applies_when,omitempty" jsonschema:"when the rule applies"`
	Rule          string              `json:"rule" jsonschema:"the rule, as an instruction"`
	Rationale     string              `json:"rationale,omitempty" jsonschema:"why, naming the evidence"`
	ReviewerCheck string              `json:"reviewer_check,omitempty" jsonschema:"how a reviewer checks it was followed"`
	Example       string              `json:"example,omitempty" jsonschema:"a short example"`
	Evidence      core.Evidence       `json:"evidence" jsonschema:"what it comes from: learnings (ids) and tasks (ids), at least one, 20 at most"`
}

type proposalListIn struct {
	Status      []core.ProposalStatus `json:"status,omitempty" jsonschema:"statuses to list: proposed, ratified, declined; empty lists all"`
	AllProjects bool                  `json:"all_projects,omitempty" jsonschema:"true lists every project's proposals"`
	Limit       int                   `json:"limit,omitempty" jsonschema:"page size, 20 by default, 100 at most"`
	Cursor      string                `json:"cursor,omitempty" jsonschema:"the next value of the last page"`
}

type directiveListIn struct {
	Agent string `json:"agent,omitempty" jsonschema:"a role name, such as <a-role>; narrows the agent-scoped directives"`
}

type recallIn struct {
	Goal  string `json:"goal" jsonschema:"what the task is for, in a sentence"`
	Agent string `json:"agent,omitempty" jsonschema:"the caller's role; names its agent-scoped directives. Without it, the session's CAIRNBOOK_AGENT is used; with neither, none are listed"`
	Limit int    `json:"limit,omitempty" jsonschema:"items per list, 5 by default"`
}

type searchIn struct {
	Query       string         `json:"query" jsonschema:"plain words; quotes and operators are matched as words"`
	Kinds       []core.HitKind `json:"kinds,omitempty" jsonschema:"task, event, learning, directive, note, lesson or mistake; empty means all"`
	AllProjects bool           `json:"all_projects,omitempty" jsonschema:"true searches every project"`
	Limit       int            `json:"limit,omitempty" jsonschema:"hits per page, 10 by default, 100 at most"`
	Cursor      string         `json:"cursor,omitempty" jsonschema:"the next value from the last page"`
}
