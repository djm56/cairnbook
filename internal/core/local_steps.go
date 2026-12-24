package core

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/djm56/cairnbook/internal/store"
)

// recordedRefusal is the step_plan refusal for pending steps that have events or
// reviews. numbers are their display numbers, in order, and the message names
// each one, so the caller can skip them all before it plans again (CONTRACT §3).
func recordedRefusal(numbers []int) error {
	if len(numbers) == 1 {
		return Refused("step %d has events or reviews, so step_plan cannot remove it: skip the step, then plan again", numbers[0])
	}
	names := make([]string, len(numbers))
	for i, n := range numbers {
		names[i] = fmt.Sprint(n)
	}
	last := len(names) - 1
	list := strings.Join(names[:last], ", ") + " and " + names[last]
	return Refused("steps %s have events or reviews, so step_plan cannot remove them: skip each step, then plan again", list)
}

// checkRef checks the shape of a step ref: exactly one of id and number, each
// positive (CONTRACT §1.4). {} is refused here, as is number 0. StepAdd is the
// one caller that gives number 0 its meaning, before the first step, and it
// checks that case itself before it calls checkRef.
func checkRef(ref StepRef) error {
	switch {
	case ref.ID != nil && ref.Number != nil:
		return Invalid("a step ref names a step by id or by number, not both")
	case ref.ID == nil && ref.Number == nil:
		return Invalid("a step ref needs an id or a number")
	case ref.ID != nil && *ref.ID < 1:
		return Invalid("a step id is a positive number")
	case ref.Number != nil && *ref.Number == 0:
		return Invalid("step numbers start at 1; number 0 is valid only as step_add's after")
	case ref.Number != nil && *ref.Number < 0:
		return Invalid("a step ref cannot be negative")
	}
	return nil
}

// refText names a ref for an error message. Call it on a ref that checkRef
// has passed, so one of the two fields is set.
func refText(ref StepRef) string {
	if ref.ID != nil {
		return fmt.Sprintf("id %d", *ref.ID)
	}
	return fmt.Sprintf("number %d", *ref.Number)
}

// resolveStep returns the step a ref names in task taskID. A step of another
// task, or a number the task does not reach, is not_found. Call it after the
// ref has passed checkRef and after the task has been loaded with loadTask.
//
// Read function: call it inside the transaction that uses the step, or on the
// store for a read that needs no write.
func resolveStep(ctx context.Context, q store.Querier, taskID string, ref StepRef) (store.StepRow, error) {
	var st store.StepRow
	var err error
	// A ref with neither field has nothing to resolve. checkRef refuses it first,
	// but this guard keeps a caller that forgets from dereferencing nil.
	if ref.ID == nil && ref.Number == nil {
		return st, Invalid("a step ref needs an id or a number")
	}
	if ref.ID != nil {
		st, err = store.GetStep(ctx, q, taskID, *ref.ID)
	} else {
		st, err = store.GetStepByNumber(ctx, q, taskID, *ref.Number)
	}
	if errors.Is(err, store.ErrNotFound) {
		return st, NotFound("step %s not found in task %s", refText(ref), taskID)
	}
	return st, err
}

// stepSlot returns the position for a step added to task taskID. A nil after
// adds at the end. before puts the step ahead of the first one. Otherwise the
// step goes just after the step after names, and that step is resolved first.
//
// Read function: the position is only valid inside the transaction that
// inserts the step.
func stepSlot(ctx context.Context, q store.Querier, taskID string, after *StepRef, before bool) (float64, error) {
	switch {
	case after == nil:
		return store.StepPositionLast(ctx, q, taskID)
	case before:
		return store.StepPositionBetween(ctx, q, taskID, nil)
	}
	st, err := resolveStep(ctx, q, taskID, *after)
	if err != nil {
		return 0, err
	}
	return store.StepPositionBetween(ctx, q, taskID, &st.Position)
}

// StepPlan replaces the task's pending steps with the list given. Steps that
// have started are kept in their order, and the new steps follow the last kept
// step (CONTRACT §3). A pending step that an event or a review refers to cannot
// be removed, and the call is refused rather than detach the journal. The
// refusal names each such step.
func (l *Local) StepPlan(ctx context.Context, req StepPlanRequest) (*StepList, error) {
	c, err := callerFor(ctx, true)
	if err != nil {
		return nil, err
	}
	if blank(req.TaskID) {
		return nil, Invalid("a task id is required")
	}
	for _, s := range req.Steps {
		if blank(s.Title) {
			return nil, Invalid("every step needs a title")
		}
	}
	var out StepList
	err = l.st.WithTx(ctx, func(q store.Querier) error {
		now := l.now()
		if _, err := ensureProject(ctx, q, c.Project, now); err != nil {
			return err
		}
		task, err := loadTask(ctx, q, c.Project, req.TaskID)
		if err != nil {
			return err
		}
		if err := refuseTerminal(task); err != nil {
			return err
		}
		steps, err := store.ListSteps(ctx, q, task.ID)
		if err != nil {
			return err
		}
		// One query finds the pending steps with records. The refusal names every
		// one of them, in display order.
		recorded, err := store.PendingStepsWithRecords(ctx, q, task.ID)
		if err != nil {
			return err
		}
		var numbers []int
		for _, s := range steps {
			if slices.Contains(recorded, s.ID) {
				numbers = append(numbers, s.Number)
			}
		}
		if len(numbers) > 0 {
			return recordedRefusal(numbers)
		}
		if _, err := store.DeletePendingSteps(ctx, q, task.ID); err != nil {
			return err
		}
		// After the delete, the last position is that of the last step kept.
		base, err := store.StepPositionLast(ctx, q, task.ID)
		if err != nil {
			return err
		}
		for i, s := range req.Steps {
			_, err := store.InsertStep(ctx, q, store.StepRow{
				TaskID: task.ID, Position: base + float64(i), Title: s.Title, Agent: s.Agent,
				Status: string(StepPending),
			})
			if err != nil {
				return err
			}
		}
		if err := touchTask(ctx, q, &task, now); err != nil {
			return err
		}
		rows, err := store.ListSteps(ctx, q, task.ID)
		if err != nil {
			return err
		}
		out.Steps = stepsFromRows(rows)
		return nil
	})
	if err != nil {
		return nil, err
	}
	out.Warnings = secretWarnings(stepTitleFields(req.Steps)...)
	return &out, nil
}

// stepTitleFields lists the titles of a plan as fields to check, named steps[n].title.
func stepTitleFields(steps []StepInput) []textField {
	fields := make([]textField, 0, len(steps))
	for i, s := range steps {
		fields = append(fields, textField{numbered("steps", i, "title"), s.Title})
	}
	return fields
}

// StepAdd inserts one step. With no after it goes at the end; {"number": 0}
// puts it before the first step. No other step's id changes (CONTRACT §3).
//
// An After of {} is invalid: only {"number": 0} means before the first step.
func (l *Local) StepAdd(ctx context.Context, req StepAddRequest) (*Step, error) {
	c, err := callerFor(ctx, true)
	if err != nil {
		return nil, err
	}
	if blank(req.TaskID) {
		return nil, Invalid("a task id is required")
	}
	if blank(req.Title) {
		return nil, Invalid("a step needs a title")
	}
	before := req.After != nil && req.After.ID == nil && req.After.Number != nil && *req.After.Number == 0
	if req.After != nil && !before {
		if err := checkRef(*req.After); err != nil {
			return nil, err
		}
	}
	var out Step
	err = l.st.WithTx(ctx, func(q store.Querier) error {
		now := l.now()
		if _, err := ensureProject(ctx, q, c.Project, now); err != nil {
			return err
		}
		task, err := loadTask(ctx, q, c.Project, req.TaskID)
		if err != nil {
			return err
		}
		pos, err := stepSlot(ctx, q, task.ID, req.After, before)
		if err != nil {
			return err
		}
		if err := refuseTerminal(task); err != nil {
			return err
		}
		id, err := store.InsertStep(ctx, q, store.StepRow{
			TaskID: task.ID, Position: pos, Title: req.Title, Agent: req.Agent,
			Status: string(StepPending),
		})
		if err != nil {
			return err
		}
		if err := touchTask(ctx, q, &task, now); err != nil {
			return err
		}
		st, err := store.GetStep(ctx, q, task.ID, id)
		if err != nil {
			return err
		}
		out = stepFromRow(st)
		return nil
	})
	if err != nil {
		return nil, err
	}
	out.Warnings = secretWarnings(textField{"title", req.Title})
	return &out, nil
}

// StepUpdate starts, finishes, fails or skips a step, and writes the matching
// event. Start needs an active task. Each action has the source statuses in
// CONTRACT §3. Summary is stored when given, and Agent reassigns the step.
func (l *Local) StepUpdate(ctx context.Context, req StepUpdateRequest) (*Step, error) {
	c, err := callerFor(ctx, true)
	if err != nil {
		return nil, err
	}
	if blank(req.TaskID) {
		return nil, Invalid("a task id is required")
	}
	if err := checkRef(req.Step); err != nil {
		return nil, err
	}
	switch req.Action {
	case StepStart, StepFinish, StepFail, StepSkip:
	default:
		return nil, Invalid("unknown action %q: use start, finish, fail or skip", req.Action)
	}
	if req.Action != StepStart && blank(req.Summary) {
		return nil, Invalid("%s needs a summary", req.Action)
	}
	var out Step
	err = l.st.WithTx(ctx, func(q store.Querier) error {
		now := l.now()
		if _, err := ensureProject(ctx, q, c.Project, now); err != nil {
			return err
		}
		task, err := loadTask(ctx, q, c.Project, req.TaskID)
		if err != nil {
			return err
		}
		st, err := resolveStep(ctx, q, task.ID, req.Step)
		if err != nil {
			return err
		}
		if err := refuseTerminal(task); err != nil {
			return err
		}
		from := StepStatus(st.Status)
		endNow := func() {
			ended := now
			st.EndedAt = &ended
		}
		var kind EventKind
		var text string
		switch req.Action {
		case StepStart:
			if from != StepPending && from != StepFailed {
				return Refused("step %d is %s; only a pending or failed step starts", st.Number, from)
			}
			if TaskStatus(task.Status) != TaskActive {
				return Refused("task %s is %s; a step starts only on an active task", task.ID, task.Status)
			}
			started := now
			st.Status = string(StepActive)
			st.Attempts++
			st.StartedAt = &started
			st.EndedAt = nil
			kind, text = EventStarted, fmt.Sprintf("Step %d started", st.Number)
		case StepFinish:
			if from != StepActive {
				return Refused("step %d is %s; only an active step finishes", st.Number, from)
			}
			st.Status = string(StepDone)
			endNow()
			kind, text = EventFinished, fmt.Sprintf("Step %d finished: %s", st.Number, req.Summary)
		case StepFail:
			if from != StepActive {
				return Refused("step %d is %s; only an active step fails", st.Number, from)
			}
			st.Status = string(StepFailed)
			endNow()
			kind, text = EventNote, fmt.Sprintf("Step %d failed: %s", st.Number, req.Summary)
		case StepSkip:
			if from != StepPending && from != StepFailed {
				return Refused("step %d is %s; only a pending or failed step is skipped", st.Number, from)
			}
			st.Status = string(StepSkipped)
			// A failed step keeps the end time its failure set, so the skip does
			// not move it. A pending step has none, and gets one now (CONTRACT §3,
			// §9 item 37).
			if st.EndedAt == nil {
				endNow()
			}
			kind, text = EventNote, fmt.Sprintf("Step %d skipped: %s", st.Number, req.Summary)
		}
		if !blank(req.Summary) {
			st.Summary = req.Summary
		}
		if req.Agent != nil {
			st.Agent = *req.Agent
		}
		if err := store.UpdateStep(ctx, q, st); err != nil {
			return err
		}
		if err := touchTask(ctx, q, &task, now); err != nil {
			return err
		}
		id := st.ID
		if err := journal(ctx, q, task, c.Agent, &id, kind, text, now); err != nil {
			return err
		}
		out = stepFromRow(st)
		return nil
	})
	if err != nil {
		return nil, err
	}
	out.Warnings = secretWarnings(textField{"summary", req.Summary})
	return &out, nil
}
