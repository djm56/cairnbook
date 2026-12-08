# Learnings review

_Status as of 2026-12-08: built on `main` (#305, #306, #312), in plugin 0.6.0 and the draft release `v0.5.0-rc.1`. The screenshots come from a demo server with sample projects, `acme-web` and `acme-api`._

This page covers how what agents learn becomes rules that every agent follows. Agents propose and suggest. The operator decides. Nothing reaches a directive without the operator.

```
 agent works on a task
        │ learning_add                     (a finding, pattern or agent note)
        ▼
 proposed learning ──── learning_recommend ───► suggestion (accept, reject, defer or supersede)
        │                                         by the closing agent, or by /cairnbook:review-learnings
        │ operator decides on the Learnings page
        ├──► accepted ──┐
        ├──► rejected   │  two or more say one thing:
        ├──► deferred   │  directive_propose ───► directive proposal
        └──► superseded │                              │ operator opens it in the ratify form
                        ▼                              ▼
                   ratified as a directive ◄───────────┘   (its learnings become applied)
                        │
                        ▼
          agents read it at session start and from recall
```

## 1. Agents propose learnings

While an agent works, it proposes what the next agent should know with `learning_add`, giving the `task_id`:

- **finding:** something true about the code, its tools or its setup.
- **pattern:** a way of working to repeat.
- **agent-note:** advice for one role, named in `target`.

A learning can carry a `category`: a short name in lower case words joined by hyphens, such as `ui-theming`. The skill sets quality rules for every learning:

- it holds one fact;
- it must still be true after the task;
- work still to do is not a learning;
- check `directive_list` and `learning_list` first, so nothing already said is proposed again;
- a close lesson that repeats one from an earlier task is proposed as a pattern, naming every task it came from.

A closed task's page lists the learnings proposed with it, under "Learnings from this task".

![A closed task: its steps, its close record and the learnings proposed with it](https://raw.githubusercontent.com/djm56/cairnbook/main/docs/images/ui/task-closed.png)

## 2. Agents suggest a decision

A suggestion is an agent's view on a proposed learning: `accept`, `reject`, `defer`, or `supersede` by another learning. It comes with a reason and what it cites: directives, learnings and tasks. A suggestion never changes a learning's status. Only the operator does that. The tool is `learning_recommend`; the CLI verb is `cairnbook learning recommend`.

Suggestions come from two places:

- **At close (automatic).** After `task_close` succeeds, the plugin's `post-close` hook lists the project's proposed learnings that have no suggestion yet, up to 10. It leaves out the deferred ones and those proposed in the task just closed. The closing agent then calls `learning_recommend` on each one its work confirmed, contradicted or replaced, citing the task. It never suggests on a learning from its own task: the operator wants a second view.
- **On request.** `/cairnbook:review-learnings` in Claude Code reviews every proposed learning in the project, and drafts directive proposals where two or more say one thing.

Turn the at-close review off for one project with `review` in its `.cairnbook.toml`:

```toml
review = "auto"     # the default: the closing agent is asked at every close
# review = "manual"   # no review at close; run /cairnbook:review-learnings when you want one
```

At `manual`, the hook reads only the project file, makes no call and prints nothing. A value that is neither is reported on stderr and taken as `auto`. Other agents (opencode, pi), which have no hooks, get the same rule in the instructions `cairnbook enable` writes for them.

## 3. The operator decides

The Learnings page lists the proposed learnings with the newest suggestion on each. The decide form starts on the suggestion, with its reason as the note, so agreeing takes one click. Change it if you disagree. A note is always required. On a focused form, the keys `a`, `r` and `d` choose accepted, rejected and deferred.

![The Learnings page: a learning with a suggestion to defer, and the decide form starting on it](https://raw.githubusercontent.com/djm56/cairnbook/main/docs/images/ui/learnings-review.png)

| Decision | What it does |
|---|---|
| accepted | Kept. It can be ratified as a directive. |
| rejected | Not kept, with the note saying why. |
| deferred | Stays proposed until a day you choose, 30 days ahead by default. Until then it leaves the proposed list and the dashboard's waiting count, and it is listed under the "deferred" filter. It comes back on its day. |
| superseded | Replaced by another learning, named by its id. |

A learning becomes **applied** when a directive ratified from it, or from a proposal citing it, is made.

The Status filter lists learnings of any other status too, and the deferred ones. The Category box filters by category.

## 4. Agents draft directives

When two or more learnings or close lessons say one thing, an agent drafts a directive with `directive_propose`, or the CLI's `cairnbook directive propose`. A draft carries the fields of the ratify form:

- the scope;
- the title and the rule;
- when it applies;
- the rationale;
- the reviewer check;
- the evidence: every learning and task it rests on.

The result says the draft's length against a budget of 800 characters, since every agent reads every directive. `directive_proposal_list` lists the drafts.

The Directives page lists the waiting drafts under "Proposed", with their evidence linked and their length.

![The Directives page with one proposal waiting](https://raw.githubusercontent.com/djm56/cairnbook/main/docs/images/ui/directives-proposed.png)

## 5. The operator ratifies

"Open in the ratify form" fills the form from the draft. Edit anything, then ratify. The meter under the form counts the text against the 800-character budget, and warns past it without blocking. Ratifying:

- records the proposal on the directive ("from proposal 1");
- makes every evidence learning that is still proposed or accepted **applied**.

To decline a draft, give a note; the learnings it cites are left as they were.

![The ratify form, filled from a proposal, with the length meter](https://raw.githubusercontent.com/djm56/cairnbook/main/docs/images/ui/ratify-from-proposal.png)

The directive is active from then on. Agents read it in the session-start block and from `recall`, until its review date.

![The Directives page after ratifying: D-0001, from proposal 1](https://raw.githubusercontent.com/djm56/cairnbook/main/docs/images/ui/directives.png)

## Who does what

| Step | Agent (agent key) | Operator (operator key) |
|---|---|---|
| Propose a learning | `learning_add` | |
| Suggest a decision | `learning_recommend`, at close or from `/cairnbook:review-learnings` | |
| Decide | | The Learnings page: accept, reject, defer or supersede |
| Draft a directive | `directive_propose` | |
| Ratify or decline | | The Directives page and the ratify form |
| Read the rules | `directive_list`, `recall`, the session-start block | The Directives page |

A viewer key sees every page and every suggestion, with no forms.

## See also

- [Web-UI](Web-UI): every page of the web UI.
- [MCP-Tools](MCP-Tools): `learning_add`, `learning_list`, `learning_recommend`, `directive_propose` and `directive_proposal_list`.
- [Connecting-Agents](Connecting-Agents): the hooks, `track` and `review`.
- [CONTRACT.md §9](https://github.com/djm56/cairnbook/blob/main/docs/CONTRACT.md) items 55 to 61: the rules for suggestions, deferral and proposals.
