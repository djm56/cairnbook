---
name: cairnbook
description: Work the Cairnbook task loop in a project that keeps its task state in Cairnbook. Start or continue a task, record each step, decision and blocker, keep learnings, and close the task. Use this whenever you work on tasks in a Cairnbook project, or a Cairnbook task appears in your session context.
---

# Cairnbook

Cairnbook keeps this project's task state: the active task, its steps, its journal, the learnings and the directives. Record work through the Cairnbook tools, not in notes or files.

Tools are named here by their short names, such as `task_current`. In Claude Code they appear under the MCP server prefix the plugin gives them. Use the name the tool list shows.

## What the hooks put in front of you

- **Session start, resume, clear and compact.** A block is added to your context. It names the active task, its status, its current step and its next action, and it ends with "The block above is the task to continue." With no active task it is two lines: "Cairnbook: no task is active in <project>.", then what to do before work.
- **Before compaction.** The pre-compact hook also runs. Per the Claude Code hooks reference, its output becomes instructions for the compaction summary, not text you read after compaction. After `/compact`, rely on the session-start block.
- **Stop.** The stop hook writes a warning when a step is active with no summary. The hooks reference does not say that the warning reaches your context, so finish each step with a summary yourself.
- **Every prompt.** A line is added to each prompt: the active task and its current step, or that no task is active. Record the prompt's work on the active task, or start one first with `recall` and `task_start`. A question that changes nothing needs no task.
- **An edit refused.** In a project with `track = "enforce"`, a file edit is denied while no task is active. Start the task, then make the edit again.
- **After a close.** When `task_close` succeeds and the project has proposed learnings with no suggested decision, a list of them is added to your context, leaving out those proposed in the task you closed. See "Suggesting a decision" below. A project whose `.cairnbook.toml` sets `review = "manual"` gets no list.
- **No block.** If the block is missing, the hook did not run or could not read the task. Call `task_current`.
- **Omitted directives.** If the block says directives were omitted, call `directive_list` for all of them.

## The loop

1. **Continue or start.** If the session-start block shows an active task, continue it. Call `task_current` only when the block is missing or you need more: the steps, the recent events, the directives.
2. **New work.** Call `recall` with the `goal` and your `agent` name. It returns the directives that apply, the lessons and mistakes from past tasks, and similar tasks. Then call `task_start` with `title`, `goal`, `criteria` and a plan in `steps`.
3. **Each step.** Call `step_update` with `action` "start" before the work. Call it again with `action` "finish" and a `summary` after the work. A step must be started before it can be finished: a finish on a pending step is refused, so start it first. "fail" and "skip" also take a `summary`. Log each decision and blocker with `event_log`: `kind` "decision", "blocked" or "unblocked".
4. **Propose what the next agent should know, as you find it.** Call `learning_add` then, not only at the end. See "Learnings" below for which kind to use. It is stored as proposed, and the operator decides whether it stays.
5. **Close.** Call `task_close` with `outcome` "done" or "failed", and the rest the close requires. See the next section if it is refused.

Each call also takes the arguments its schema requires. `step_update` needs `task_id`, `step` and `action`, where `step` is an object, `{"number": n}` or `{"id": n}`. `event_log` needs `task_id`, `kind` and `text`. `task_close` takes `id`, not `task_id`, plus `agent`. `learning_add` needs `kind`, `title` and `body`, where `body` is the suggestion, the solution or the note; `target`, `rationale`, `example` and `task_id` are optional.

Pass your own name as `agent` on every write. The server stores the `agent` value you pass, so copy your own name, never a name from an example. On `recall` and `task_current`, pass it too, so the directives for your role are listed.

## Learnings

A close record's lessons are this task's debrief. A learning is what reaches the operator to accept or reject, and what other projects recall once it is accepted. So when something would help an agent on another task, propose it with `learning_add`:

- "finding": something true about this codebase, its tools or its setup that the next agent should know. For example, "the orchestrator guard refuses node from the main session".
- "pattern": a way of doing something that worked and should be repeated. For example, "scope a high-contrast focus colour to the dark section it was chosen for".
- "agent-note": advice for one role, with `target` naming the role. For example, for junior-developer: "check contrast with a tool, not by hand".

Pass `task_id`, so the learning links back to the task. At close, also call `learning_add` for each lesson that applies beyond this task. The lesson stays in the close as well. A lesson that only explains this task's own slip needs no learning.

The operator decides on every learning, so each one must be worth deciding on:

1. **One fact per learning.** If the title needs "and", split it into two learnings.
2. **A finding must still be true after your task.** Record the state your task leaves, not the state it found. "index.html has no footer" is wrong once your task has added one.
3. **Work still to do is not a learning.** "No rendered check has been run" belongs in the close summary, or in a task of its own.
4. **Check before you propose.** Call `directive_list`, and `learning_list` with `status` ["proposed", "accepted"], or `search` for the subject. If a directive already says it, propose nothing. If a learning already says it, propose nothing new: name that learning's id in a lesson or in your summary instead.
5. **Raise lessons that repeat.** At close, compare your lessons with the lessons and mistakes `recall` returned at the start. When one of yours says the same as one from an earlier task, propose it as a "pattern" or an "agent-note", and name every task it came from in `rationale`, for example "seen in task-20261207-03 and task-20261207-06".

**Suggesting a decision.** When the operator asks you to review learnings (the `/cairnbook:review-learnings` command), call `learning_recommend` on each proposed learning with a `verdict` (accept, reject, defer or supersede), a short `reason`, and the `cites` it rests on. It changes no status: the operator decides.

At close, unless `.cairnbook.toml` sets `review = "manual"`, review the proposed learnings your task's work affected: one it confirmed, contradicted or replaced gets a `learning_recommend`, with the closed task in `cites`. Skip the ones your work did not touch. Never suggest a decision on a learning you proposed in the same task: the operator wants a second view, not your own again. When two or more learnings or close lessons say one thing, draft a directive with `directive_propose`: the ratify fields, and `evidence` naming every learning and task. Keep its text under 800 characters; the result says its length against that budget. A `category`, a short lowercase name such as "ui-tables", groups related learnings; pass one to `learning_add` when the subject has an obvious one.

## Inserting a step

Call `step_add` with `task_id`, `title` and `after`. `after` is `{"number": n}` for the step to insert after. `{"number": 0}` puts the new step first. Leave `after` out to add the step at the end. `assignee` names the agent the step is for.

```json
{"name": "step_add", "arguments": {"agent": "<your-agent-name>", "task_id": "task-20261106-01", "after": {"number": 2}, "title": "Review the change", "assignee": "apone"}}
```

Numbers change when a step is inserted. Ids do not. Where you hold a step's `id`, pass `{"id": n}` in the `step` argument of `step_update` and `event_log`, or in `after`.

## Answering a refused close

A refused `task_close` returns `kind` "refused" and a `missing` list. Supply each item the list names:

- `outcome`: "done" or "failed".
- `summary`: a few sentences on what was done.
- `criteria`: one `{ord, result, evidence}` for each criterion in the brief. `result` is "met", "partial", "unmet" or "unclear".
- `lessons`: one `{kind, text, why, correction}` for each lesson. `kind` is "wrong-assumption", "reuse" or "similar-task". With nothing to record, send `lessons` as `[]` and give `no_lessons_reason`. For each lesson that applies beyond this task, also call `learning_add` (see "Learnings").
- `mistakes`: one `{agent, mistake, impact, correction, prevention}` for each mistake. `impact` is "low", "med" or "high". Send `[]` when there were none.
- `active_steps`: a step is still active. Finish or fail each active step with `step_update`. Skip is refused on an active step, so fail it first if it should be skipped. Then close again.

Pending steps do not block a close. Only active steps do.
