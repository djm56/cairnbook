package core

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/djm56/cairnbook/internal/addons"
	"github.com/djm56/cairnbook/internal/secretbox"
	"github.com/djm56/cairnbook/internal/store"
)

// Local is the Service over the local SQLite store (DESIGN.md §5.3). It holds
// the rules: caller and project checks, operator-only decisions, status
// transitions, the one-active rule, the close policy, step positions and the
// journal entries that the calls write.
//
// Every method of Service is implemented here, so Local embeds nothing. The
// compile-time check below covers the whole interface.
type Local struct {
	st *store.Store

	// betweenReads is a test seam. When it is set, TaskCurrent calls it inside
	// its read transaction, after the snapshot is taken and before any of its
	// reads: directives, the task, criteria, steps and events. It is nil in
	// production (CONTRACT §9 item 35).
	betweenReads func()

	// clock is a test seam for the server's time. When it is set, now returns
	// its value instead of the wall clock. It is nil in production.
	clock func() time.Time

	// afterKeyCheck is a test seam. When it is set, KeySignIn calls it after its read-transaction
	// check of the key and before its write transaction, so a test can revoke the key or disable
	// its owner in that gap. It is nil in production.
	afterKeyCheck func()

	// acct is the in-memory state of password sign-in, made on first use (see accounts).
	// acctCfg is a test seam read when it is made; it is zero in production.
	acctMu  sync.Mutex
	acct    *accounts
	acctCfg accountsConfig

	// addons is the add-ons registered in this build, and addonsOff says CAIRNBOOK_ADDONS=off forces them
	// all off. Both are set once by SetAddons before the server serves; nil is an empty registry.
	addons    *addons.Registry
	addonsOff bool

	// box seals and opens the provider keys of the add-ons (addon_keys.go). It is set once by SetSecretBox
	// before the server serves; nil is a server with no encryption key, which stores no key and opens none.
	box *secretbox.Box
}

var _ Service = (*Local)(nil)

// NewLocal returns a Service over st. The store must stay open for the life
// of the Service.
func NewLocal(st *store.Store) *Local {
	return &Local{st: st}
}

// now is the server's time for every record. It is UTC (CONTRACT §1.3).
func (l *Local) now() time.Time {
	if l.clock != nil {
		return l.clock().UTC()
	}
	return time.Now().UTC()
}

// callerFor returns the caller in ctx for an agent call. Every agent call needs
// a project (CONTRACT §1.1), reads included, and every write also needs an
// agent. A missing project is the error that names `cairnbook init`. A write that names
// the reserved collector agent is invalid: only usage_report may (CONTRACT §9 item 79), and
// it calls callerForUsage instead. A write that names the AI review's reserved name, in any
// case, is invalid on both paths for now (CONTRACT §9 item 96); the review's own path comes
// with the item that runs it.
func callerFor(ctx context.Context, write bool) (Caller, error) {
	c, err := callerForUsage(ctx, write)
	if err != nil {
		return c, err
	}
	if write && c.Agent == CollectorAgent {
		return c, Invalid("the agent name %q is reserved for the usage collector: give another name", c.Agent)
	}
	return c, nil
}

// callerForUsage is callerFor without the reserved-name refusal. usage_report uses it, since
// the plugin's usage collector writes as CollectorAgent when no agent name is set (CONTRACT
// §1.1, §9 item 79). Every other call goes through callerFor.
//
// Known limit (DESIGN §3.8): the reserved name cannot be kept to the collector. The server
// cannot tell the collector from any other agent or operator key, so any of them may call
// usage_report as CollectorAgent. What is enforced is that no other call takes the name.
func callerForUsage(ctx context.Context, write bool) (Caller, error) {
	c, ok := CallerFrom(ctx)
	if !ok || c.Project == "" {
		return c, ErrNoProject
	}
	if !ValidProjectName(c.Project) {
		return c, Invalid("project name %q is not valid: lowercase letters and digits in hyphen-separated groups, at most 64 characters", c.Project)
	}
	if write && blank(c.Agent) {
		return c, Invalid("this call writes, so the caller needs an agent name")
	}
	// The AI review's name is refused here, so usage_report is held to it too: it is the one
	// call that lets the collector's name through, and no write may take the review's name
	// (CONTRACT §9 item 96). It is refused in any case and, unlike the collector's message,
	// without echoing it.
	if write && isReviewName(c.Agent) {
		return c, Invalid("that agent name is reserved for the AI review: give another name")
	}
	if err := CheckCaller(c); err != nil {
		return c, err
	}
	return c, nil
}

// ensureProject creates the caller's project on its first call and moves
// last_seen_at on to the server's time. Write calls use it, and ensureReadProject
// uses it only to create a project that is new. A read of an existing project
// leaves last_seen_at where the last write put it (CONTRACT §1.1, §9 item 38).
// It runs inside a write transaction. It returns the project's settings, which
// the rules read.
func ensureProject(ctx context.Context, q store.Querier, project string, now time.Time) (ProjectSettings, error) {
	defaults, err := json.Marshal(DefaultSettings())
	if err != nil {
		return ProjectSettings{}, fmt.Errorf("core: encode default settings: %w", err)
	}
	err = store.EnsureProject(ctx, q, store.ProjectRow{
		Name: project, CreatedAt: now, LastSeenAt: now, Settings: string(defaults),
	})
	if err != nil {
		return ProjectSettings{}, err
	}
	row, err := store.GetProject(ctx, q, project)
	if err != nil {
		return ProjectSettings{}, err
	}
	s, err := decodeSettings(row.Settings)
	if err != nil {
		return ProjectSettings{}, fmt.Errorf("core: settings of project %s: %w", project, err)
	}
	return s, nil
}

// ensureReadProject makes sure the caller's project exists before a read. A
// read usually finds the row and writes nothing. Only the first read of a new
// project by any caller who is not a viewer opens a write transaction, whatever
// the role or scope of that caller. A viewer may not create the row: its read of
// a project no agent has written to is not_found, and writes
// nothing (CONTRACT §1.1, §9 item 44). The viewer is the least-trusted scope,
// and the project name comes from the client, so the viewer must not be able to
// mint project rows.
func (l *Local) ensureReadProject(ctx context.Context, c Caller) error {
	_, err := store.GetProject(ctx, l.st, c.Project)
	if err == nil {
		return nil
	}
	if !errors.Is(err, store.ErrNotFound) {
		return err
	}
	if c.Role == RoleViewer {
		return NotFound("project %s does not exist yet: a viewer reads a project after an agent has written to it", c.Project)
	}
	return l.st.WithTx(ctx, func(q store.Querier) error {
		_, err := ensureProject(ctx, q, c.Project, l.now())
		return err
	})
}

// loadTask returns task id, but only when it belongs to project. A task of
// another project is not_found (CONTRACT §1.2). Every rule that reads a child
// table starts here.
func loadTask(ctx context.Context, q store.Querier, project, id string) (store.TaskRow, error) {
	row, err := store.GetTask(ctx, q, project, id)
	if errors.Is(err, store.ErrNotFound) {
		return row, NotFound("task %s not found", id)
	}
	return row, err
}

// refuseTerminal refuses a write to a task that is done, failed or abandoned.
// After one of them every write to the task is refused (CONTRACT §1.5).
func refuseTerminal(row store.TaskRow) error {
	if s := TaskStatus(row.Status); s.Terminal() {
		return Refused("task %s is %s, and a closed task takes no changes", row.ID, s)
	}
	return nil
}

// touchTask writes the task row with a new updated_at. Every write to a task
// counts as an update, so task_list shows the task where it was last changed.
func touchTask(ctx context.Context, q store.Querier, row *store.TaskRow, now time.Time) error {
	row.UpdatedAt = now
	return store.UpdateTask(ctx, q, *row)
}

// journal appends one event to the task's journal. The caller's agent is the
// actor. step is nil for an event about the whole task.
func journal(ctx context.Context, q store.Querier, task store.TaskRow, agent string,
	step *int64, kind EventKind, text string, at time.Time) error {
	_, err := store.InsertEvent(ctx, q, store.EventRow{
		TaskID: task.ID, Project: task.Project, StepID: step, Agent: agent,
		Kind: string(kind), Text: text, OccurredAt: at,
	})
	return err
}

// blank reports whether s has no text once spaces are trimmed. A required
// text field that is blank is invalid.
func blank(s string) bool {
	return strings.TrimSpace(s) == ""
}

// validPriority reports whether p is one of the four priorities.
func validPriority(p Priority) bool {
	switch p {
	case PriorityLow, PriorityNormal, PriorityHigh, PriorityUrgent:
		return true
	}
	return false
}

// validStatus reports whether s is one of the six task statuses.
func validStatus(s TaskStatus) bool {
	switch s {
	case TaskOpen, TaskActive, TaskBlocked, TaskDone, TaskFailed, TaskAbandoned:
		return true
	}
	return false
}

// taskFromRow converts a stored task to the core form. The conversion copies
// fields only; no rule is in it.
func taskFromRow(r store.TaskRow) Task {
	return Task{
		ID: r.ID, Project: r.Project, Title: r.Title, Goal: r.Goal,
		Context: r.Context, Constraints: r.Constraints,
		Status: TaskStatus(r.Status), Priority: Priority(r.Priority),
		Owner: r.Owner, NextAction: r.NextAction, Blockers: r.Blockers,
		OutcomeSummary: r.OutcomeSummary, OpenedAt: r.OpenedAt,
		StartedAt: r.StartedAt, ClosedAt: r.ClosedAt, UpdatedAt: r.UpdatedAt,
	}
}

// taskSummaryFromRow converts a stored task to one line of a task list.
func taskSummaryFromRow(r store.TaskRow) TaskSummary {
	return TaskSummary{
		ID: r.ID, Project: r.Project, Title: r.Title, Status: TaskStatus(r.Status),
		Priority: Priority(r.Priority), UpdatedAt: r.UpdatedAt,
	}
}

// criteriaFromRows converts stored criteria, in ord order.
func criteriaFromRows(rows []store.CriterionRow) []Criterion {
	out := make([]Criterion, 0, len(rows))
	for _, r := range rows {
		out = append(out, Criterion{
			Ord: r.Ord, Criterion: r.Criterion,
			Result: CriterionResult(r.Result), Evidence: r.Evidence,
		})
	}
	return out
}

// filesFromRows converts stored key files or deliverables.
func filesFromRows(rows []store.FileRow) []TaskFile {
	out := make([]TaskFile, 0, len(rows))
	for _, r := range rows {
		out = append(out, TaskFile{Path: r.Path, Role: FileRole(r.Role), Note: r.Note})
	}
	return out
}

// lessonsFromRows converts stored lessons, in ord order.
func lessonsFromRows(rows []store.LessonRow) []Lesson {
	out := make([]Lesson, 0, len(rows))
	for _, r := range rows {
		out = append(out, Lesson{
			Kind: LessonKind(r.Kind), Text: r.Text, Why: r.Why, Correction: r.Correction,
		})
	}
	return out
}

// mistakesFromRows converts stored mistakes, in ord order.
func mistakesFromRows(rows []store.MistakeRow) []Mistake {
	out := make([]Mistake, 0, len(rows))
	for _, r := range rows {
		out = append(out, Mistake{
			Agent: r.Agent, Mistake: r.Mistake, Impact: Impact(r.Impact),
			Correction: r.Correction, Prevention: r.Prevention,
		})
	}
	return out
}

// stepFromRow converts a stored step, with its displayed number.
func stepFromRow(r store.StepRow) Step {
	return Step{
		ID: r.ID, Number: r.Number, TaskID: r.TaskID, Title: r.Title, Agent: r.Agent,
		Status: StepStatus(r.Status), Attempts: r.Attempts, Summary: r.Summary,
		StartedAt: r.StartedAt, EndedAt: r.EndedAt,
	}
}

// stepsFromRows converts stored steps, in display order.
func stepsFromRows(rows []store.StepRow) []Step {
	out := make([]Step, 0, len(rows))
	for _, r := range rows {
		out = append(out, stepFromRow(r))
	}
	return out
}

// eventFromRow converts a stored event. An empty data column is no data.
func eventFromRow(r store.EventRow) Event {
	e := Event{
		ID: r.ID, TaskID: r.TaskID, Project: r.Project, StepID: r.StepID,
		Agent: r.Agent, SessionID: r.SessionID, Kind: EventKind(r.Kind),
		Text: r.Text, OccurredAt: r.OccurredAt,
	}
	if r.Data != "" {
		e.Data = json.RawMessage(r.Data)
	}
	return e
}
