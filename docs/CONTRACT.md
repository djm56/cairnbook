# Cairnbook — Contract

**Status as of 2026-12-15.** Items 1–11 of §9 are operator-approved (2026-10-28,
phase 1 exit). Item 12 is deferred by the operator. Item 39 is adopted as D32
(operator decision, 2026-11-07). Item 54 is operator-approved (2026-12-05), and
items 13–30 and 33–53 are operator-approved (2026-12-06), item 36 in the changed
form the operator asked for. Items 31 and 32 are withdrawn. Items 55–61 (#305,
#306) are pending operator review. Item 62 is operator-approved (2026-12-15), and
item 63 (#319) is added and operator-approved the same day. Items 64–79 (#325, 8a),
which follow item 63, with `usage_report` (§4), `ModelPriceSet` (§8),
`model_price_list` and `usage_summary` (§8.1), are operator-approved (2026-12-15).
The store, core and HTTP side of them is built (M6.5, 8b), and so is the plugin
collector (8c); the web UI (8d) is built too, with the operator's check of its three pages still to do. Items 78 and 79 were added at the sign-off: the per-task
price lock, and the collector's reserved agent name. Items 80–92 (M6.6 Accounts, phase A,
D44) were **approved by the operator on 2026-12-15 (M6.6 phase A)** and are **built** in M6.6
phases B to E (B merged as #348, C as #349, D as #350, E as #351); the tests are named in the phase-E paragraph before item 80.
Items 93–107 were proposed on 2026-12-22. Items 100–107 were adopted on 2026-12-23 (with D50, D51 and D53), and items 100–102 are built (PR #364), item 103 is built (PR #366), and items 104–107 are built (PR #371, merged 2026-12-24). Items 93–98 were adopted on 2026-12-24 (with D47, D48 and D49); item 93 is built (PR #375), the reservation of item 96 is built, item 94 is built (the scheduler half in PR #385, the check before each outbound call in PR #408, merged 2026-12-31), item 97's validation is built (PR #395), item 98 is built in part (PR #404, merged: the ticks, the kept tick and the `addon.settings` audit row; PR #408, merged 2026-12-31: the skip of a project that is off and the run check; not the per-project record of the notice), and item 95 is built for the learning suggestions (PR #408; not the directive proposals); item 99 (the readiness URL) is superseded by item 108. Item 108 was proposed 2026-12-23 with the build of M6.7 items 4 and 5, adopted by the operator 2026-12-24 and is built (PR #372). Items 109 (the secret warnings, PR #380), 110 (`directive_browse` names the directives the cap leaves out, PR #388) and 111 (the AI review's input holds no text that matches a secret pattern, and an input it has already answered is not sent again; proposed, built and merged in PR #401) are built and merged, proposed, and not adopted.
*Corrected 2026-12-22: the sentence on items 80–92 read "nothing in them is built"; the rest
of this header is as of 2026-12-15.*
`core.Local` passes every case in `internal/conformance` (117 as of
2026-12-08), and none is deferred. The Go form is `internal/core` (`Service`,
request and result types, errors). The conformance suite checks the behaviour
described here.

> **Plan v1 (2026-10-30).** The agent tool surface is 13 tools plus the read
> tools `recall` and `search` (15 names; see [DESIGN.md](DESIGN.md) §4). M1
> removed `note_put`, `note_get`, `review_record` and `event_list` from this
> contract, `internal/core` and `internal/conformance`, in one change (#66, #67): `event_list`
> folds into `task_get` with `section=events`, and a review is recorded as a
> `review` event through `event_log` (§4, §9 item 39). CLI equivalents per tool are in
> `internal/cli`, built in M4. In M2, the directive cap (12 per call, ranked,
> decision D16) and `review_by` are built, and documented on `task_current`,
> `directive_list`, `recall` and `DirectiveRatify`.

This document covers every tool in [DESIGN.md](DESIGN.md) §4, plus the
operator calls behind the web UI and the CLI. Field names are the JSON names
an MCP client sees. The MCP adapter (M1) maps each tool's arguments to
one request type, and each result back, without adding rules.

§9 lists what this contract settles that DESIGN.md left open. Items 1–11 are
operator-approved (2026-10-28), item 12 is deferred, item 39 is adopted (D32,
2026-11-07), item 54 is operator-approved (2026-12-05), items 13–30 and 33–53
are operator-approved (2026-12-06), item 36 as changed, items 62 and 63 on
2026-12-15, items 64–79 on 2026-12-15 (8b, 8c and 8d, the UI, are built; the operator's check of 8d is still to do), and items 55–61 pending operator
review. Items 31 and 32 are withdrawn.

## 1. Conventions

### 1.1 Caller

Every call runs as a **caller**: project, agent, optional session and
client, and a role. The adapter sets it; request types do not carry it.

- **Project.** Required for every agent call, reads included. Absent →
  `invalid`, with a message that names `cairnbook init`. A name is lowercase
  letters and digits in hyphen-separated groups, at most 64 characters
  (`acme-api`). A project row is created on its first call. Each write call
  moves the project's `last_seen_at` on to the server's time. A read does not,
  and creates the row only when the project has none, and only for an agent or an
  operator: a viewer's read of such a project is `not_found` and writes no row (§9
  items 38 and 44).
- **Agent.** Required for every write (each tool marked *write* below). It is
  stored on the rows the call creates: `agent`, `reviewer`, `created_by`. The
  reads `task_current` and `recall` take it too, as the caller's role, which names
  its agent-scoped directives (§2, §6, §9 item 49). A name
  of only spaces counts as no name, and is `invalid`. A name with a control
  character, or a space at either end, is `invalid` on every call, reads
  included. A client name and a session name of that kind are `invalid` too, on
  every call: the HTTP form cannot carry any of them unchanged, so each is refused,
  not trimmed. The message names the field. On the MCP surface the adapter
  takes it from the `agent` argument of each call (DESIGN §4). A read that
  leaves `agent` out runs as the session's agent, `CAIRNBOOK_AGENT` when the
  process that serves MCP has it, and as no agent when it does not. A write never
  falls back: it stores the `agent` it passes (#218). There is one named exception
  (operator-approved 2026-12-15; the server accepts the name since 8b, and the collector hook is built in 8c): the plugin's usage collector, which is a hook
  and not an agent, writes as the reserved name `usage-collector` when `CAIRNBOOK_AGENT`
  is unset (`usage_report`, §4; §9 item 79).
  *Note, 2026-12-22 (proposed; not built):* PLAN D47 proposes a
  second named exception, the reserved name `ai-review` (§9 item 96). The text above
  stays as written. *Dated note, 2026-12-24: D47 was adopted by the operator as written, and
  item 96 was adopted the same day. The name is now reserved (M6.8 item 6, cut a): no key name or
  username may equal it, and every write that names it as the agent is `invalid` on every path
  today, `usage_report` included, since nothing writes as the AI review yet. The text above is
  kept as written; the review's own way of writing under the name lands with the item that runs
  it.*
- **Role.** `agent`, `operator` or `viewer`. The MCP adapter always uses
  `agent`. The server derives the role from the API key's scope, never from the
  request: `viewer` reads and does not write (§1.2, `read_only`). Operator calls
  (§8) refuse any other role.
  *M1 exception, replaced (2026-10-30; replaced 2026-10-31):* M1's
  `api.UnauthenticatedHeaderCaller` took the role from the `X-Cairnbook-Role` header,
  safe only while no listener existed (D19). The key-scope resolver
  (`api.KeyCaller`) replaces it for every served call. The reach guard keeps the
  header caller out of non-test code (DESIGN §5.4).
  *Approved by the operator on 2026-12-15 (M6.6 phase A); built (M6.6 phases B to D):* a user adds the role
  `admin`, which holds every operator power. A key never has it: the resolver gives
  a key's caller `agent`, `operator` or `viewer` only, and `admin` comes from a
  signed-in password session alone. A caller also records how it signed in,
  `password_session` or `key`. §9 items 80 and 81.

### 1.2 Errors

A failure the caller can act on has a kind and a message:

| Kind | Meaning |
|---|---|
| `invalid` | The request is malformed: a required field is empty, a value is unknown, there is no project or agent. Fix the request. |
| `not_found` | The task, step, learning or directive does not exist. For an agent call, that means **in the caller's project**: another project's rows are not found, not forbidden. An operator call (§8) finds its row by id or code in any project. An operator call that names a project with no row (§8) is also `not_found`. |
| `refused` | Well formed, but a rule forbids it now: a status transition, a second active task, the close policy. `task_close` adds `missing`. *Approved by the operator on 2026-12-15 (M6.6 phase A, item 82); built (M6.6 phase C):* `KeySignIn` returns it for every key it refuses, a malformed one included, with the messages of DESIGN §5.5. |
| `operator_only` | An operator call made without the operator role, or a UI read of §8.1 made with an agent key. |
| `no_route` | Wire form only (DESIGN §5.4): the path is not a call. The message says to check the server base URL. Answered `404`. Core never returns it. |
| `unsupported_media_type` | Wire form only (DESIGN §5.4): the body is not `application/json`. Answered `415`. Core never returns it. |
| `unauthenticated` | Wire form only (DESIGN §5.4): the API key is missing, malformed, unknown or revoked. Answered `401`, and the answer does not echo the header. Core never returns it. *Approved by the operator on 2026-12-15 (M6.6 phase A, item 82); built (M6.6 phases B to D); the one exception:* core's `UserSignIn` returns it, with the one fixed message, for every refused sign-in; the UI answers it `401`. This allows core to return `unauthenticated` for that call only, and adds no new kind, since a refused sign-in is an authentication failure and the wire form already answers that kind `401`. |
| `read_only` | Wire form only (DESIGN §5.4): a write made with a viewer key. Answered `403`. Core never sees the write. |
| `session_required` | *Approved by the operator on 2026-12-15 (M6.6 phase A, item 81); built (M6.6 phases B to D).* An admin or own-account action made with an API key, of any scope. Answered `403`. |
| `admin_only` | *Approved by the operator on 2026-12-15 (M6.6 phase A, item 81); built (M6.6 phases B to D).* An admin action made from a password session whose user is not an admin. Answered `403`. |

Checks run in this order, so a request with several faults gets the first
one: caller → request shape (`invalid`) → existence (`not_found`) → rules
(`refused`). *Approved by the operator on 2026-12-15 (M6.6 phase A, item 81); built (M6.6 phases B to D):* for an admin or own-account call,
`session_required` and then `admin_only` come before every other check, the caller
check included. Any other error is an internal failure. On the wire, the key
comes first (`unauthenticated`), then a viewer's write (`read_only`), then an
agent's call on an operator route (`operator_only`), and then the request shape.
The role gates are answered before the body is read, so a body of the wrong
shape from a lower role gets the role's refusal, not `400` or `415`.

### 1.3 Time, ids, lists

- Every time is UTC, set by the server. No request carries a timestamp.
- Task ids are `task-YYYYMMDD-NN`. The sequence is daily and global across
  projects (D4), and allocation is atomic.
- Directive codes are `D-0001`, global and sequential.
- **Paged calls** take `limit` (0 means the call's default; the maximum is
  100, and more is `invalid`) and `cursor` (empty for the first page, then
  the previous result's `next`). An empty `next` means it is the last page.
  A cursor is opaque.
- **Numbered paging** is optional and only some paged calls offer it (today
  `task_browse`, §8.1, and `learning_list`, §5; operator-approved 2026-12-15, built in 8b: `usage_summary`, §8.1, which pages by number
  only, below). Such a call takes `offset` (0 or more: how many items to
  skip) in place of `cursor`; a request that sends both is `invalid`, and the
  message names both. Its answer carries `total`, the number of items that match
  the request's filters, whatever page it asked for. An `offset` past the end is
  an empty page and not an error. A call that does not offer these fields is
  unchanged, and a call that does offer them behaves as before when they are
  left out. `task_browse` always carries `total` (§9 item 63); `learning_list` carries it only
  when the request sent an `offset`, so an agent's list is the size it was
  (§9 item 62).
- **Exception (operator-approved 2026-12-15, built in M6.5, 8b): `usage_summary` pages by number alone.** It takes
  `limit` and `offset` and no `cursor`, always carries `total`, and a `cursor` key is an unknown key and
  `invalid`. The rest of this section's rules for numbered paging hold. See §9 item 76.
- In results, empty optional fields are left out.

### 1.4 Steps

A step is named by a **step ref**: `{"number": 3}` is the step shown as 3
now, and `{"id": 412}` is the step whose id is 412. Ids and numbers start at
1; give exactly one, or the call is `invalid`. So is `{}`, in every call that
takes a ref. Number 0 names
no step: it is valid only as `after` in `step_add`, where it means before the
first step (§3). Numbers are computed from the order each time and change
when steps are inserted. Ids never change.

### 1.5 Task status

```
task_start (queue)                  task_start
        │                                │
        ▼                                ▼
        open ──── task_update ─────────► active ◄──── task_update ────► blocked
        │                                │ task_close                   │ task_close
        │                                ▼                              ▼
        │                                done | failed                  done | failed
        └──────── task_update(abandoned) from open, active, blocked
```

- `task_update` may set `active`, `blocked` or `abandoned`. No move goes into
  `open` except `task_start` with `queue`. `done` and `failed` come only from
  `task_close`. Asking for the status a task already has is `refused`, and the
  call changes nothing.
- `blocked` and `abandoned` need a `reason`, which is written to the journal.
  A move to `blocked` writes a `blocked` event, and a move from `blocked` to
  `active` writes an `unblocked` event. A reason is optional for that move; one
  that is given is written into the event as `Unblocked: <reason>`, and without
  one the text is `Unblocked`. Each event is written in the same transaction as
  its move (§9 item 36).
- `done`, `failed` and `abandoned` are terminal. After them, every write to
  the task is `refused`: update, steps, events and close.
- **One active task per project**, unless the project's settings allow
  parallel tasks. Making a second task active (`task_start` or `task_update`)
  is `refused`. `blocked` does not count as active.

## 2. Task tools

### `task_current` — read

The first call of a session.

**In:** `agent` (optional): the caller's role, which names its agent-scoped
directives (§9 item 49). Without it, the caller's own agent is used (over
MCP, the session's `CAIRNBOOK_AGENT`, §1.1), and with neither, no agent-scoped
directive is listed.
**Out:** `task` (null when no task is active), `criteria`, `steps`,
`recent_events` (newest first, at most 5), `directives` (those that apply
to the project and to the caller's role, ranked and capped at 12, as §5
gives them for that role), `expired` and `omitted` (the directive counts, §5), and `other_active`
(when parallel tasks are on and more than one is active, `task` is the one
started last). The answer is one consistent snapshot: every part is read from
the same state of the project (§9 item 35).

```json
{"task": {"id": "task-20261027-03", "project": "acme-api", "title": "Add rate limit",
  "goal": "Requests over 100/min get 429.", "status": "active", "priority": "normal",
  "next_action": "write the test", "opened_at": "…", "updated_at": "…"},
 "criteria": [{"ord": 1, "criterion": "429 after 100 requests"}],
 "steps": [{"id": 41, "number": 1, "title": "Write test", "status": "active", "attempts": 1}],
 "recent_events": [{"id": 9, "kind": "started", "text": "Step 1 started", "agent": "main", "occurred_at": "…"}],
 "directives": [{"code": "D-0004", "scope": "global", "title": "Test first", "rule": "…", "review_by": "…"}],
 "expired": 0, "omitted": 0}
```

### `task_start` — write

**In:** `title`, `goal` (required); `context`, `constraints`; `priority`
(`low|normal|high|urgent`, default `normal`); `criteria` (list of strings,
numbered 1…n); `key_files` (`[{path, note}]`); `steps` (`[{title, agent}]`);
`queue` (true → the task is created `open` instead of `active`).
**Out:** `id`, `status`, `steps`.
**Errors:** `invalid` for a missing title or goal or an unknown priority;
`refused` when another task is active and parallel tasks are off.

```json
{"title": "Add rate limit", "goal": "Requests over 100/min get 429.",
 "criteria": ["429 after 100 requests", "Limit configurable"],
 "steps": [{"title": "Write test"}, {"title": "Implement"}]}
→ {"id": "task-20261027-03", "status": "active", "steps": [{"id": 41, "number": 1, …}, …]}
```

### `task_get` — read

**In:** `id`; `section`: `brief`, `steps`, `events` or `close`. Empty
returns all of them. For `events` only, `limit` (default 20, maximum 100),
`cursor` and `step` (a ref, to keep one step's events) page and filter the
journal, as `event_list` did.
**Out:** `task`, always. `brief` adds `criteria` and `key_files`. `steps`
adds `steps`. `events` adds `events`, newest first, one page, and `next` when
more follow. Empty adds every section, with `events` as the last 20 and no
`next`. `close` adds `criteria` with results, `lessons`, `no_lessons_reason`,
`mistakes` and `deliverables`.
**Errors:** `not_found`. `invalid` for a bad `limit`, `cursor` or `step`, or
for any of those three with a section other than `events`.

### `task_list` — read, paged

**In:** `status` (a list; empty means all), `limit` (default 20), `cursor`.
**Out:** `tasks` (`[{id, project, title, status, priority, updated_at}]`,
most recently updated first), `next`. Only the caller's project.

### `task_update` — write

**In:** `id`; any of `status`, `reason`, `priority`, `owner`, `next_action`,
`blockers`; the brief fields `title`, `goal`, `context`, `constraints`,
`criteria`, `key_files`. Only the fields given change. A list given replaces
the whole list.
**Out:** the task.
**Errors:** `invalid` for `done` or `failed`, an unknown value, or `blocked`
or `abandoned` without a reason. `not_found`. `refused` for a terminal
task, a transition not in §1.5, a second active task, or a brief edit after
any step has started.

### `task_close` — write

**In:** `id`; `outcome` (`done|failed`); `summary`; `criteria`
(`[{ord, result: met|partial|unmet|unclear, evidence}]`); `lessons`
(`[{kind: wrong-assumption|reuse|similar-task, text, why, correction}]`);
`no_lessons_reason`; `mistakes` (`[{agent, mistake, impact: low|med|high,
correction, prevention}]`); `deliverables` (`[{path, note}]`).

**Absent is not empty.** `"mistakes": []` says "no mistakes". Leaving
`mistakes` out says nothing, and the policy refuses it. The same holds for
`lessons`, which may be `[]` only with a `no_lessons_reason`.

**Out:** the closed task (`status` is the outcome, and `closed_at` is set).
A `close` event is written.

**Errors:** `invalid` for an outcome other than `done`/`failed`, an unknown
enum value, or a result for a criterion number the task does not have.
`not_found`. `refused` when the task is terminal, when it is `open` (start it
first), or when the project's close policy is not met. The refusal lists every
unmet item in `missing`,
using these keys:

| Key | Unmet when (default policy: all on) |
|---|---|
| `outcome` | no outcome (always required) |
| `summary` | no summary |
| `criteria` | a criterion has no result |
| `lessons` | `lessons` absent, or empty with no `no_lessons_reason` |
| `mistakes` | `mistakes` absent |
| `active_steps` | a step is still `active` |

```json
{"kind": "refused", "message": "close policy not met: summary, lessons, mistakes",
 "missing": ["summary", "lessons", "mistakes"]}
```

A refused close changes nothing. Supply the missing items and call again.

**Pending steps do not block a close.** `task_close`, with outcome `done` or `failed`, is allowed while
steps are still `pending`. Only an `active` step blocks it, whatever the outcome (`active_steps`, from
`closeMissing` in `internal/core/local_close.go`, under the `require_no_active_steps`
switch). A close over pending steps is recorded as such: the steps keep their
`pending` status, and the close event reads `Closed as done` or `Closed as failed`. `cairnbook export task` prints
every step with its status, so the open plan items show in the export.

## 3. Step tools

All three are writes, and are `refused` on a terminal task.

### `step_plan`

**In:** `task_id`, `steps` (`[{title, agent}]`).
**Out:** `steps`, the whole list.
Every `pending` step is removed. Steps in any other status are kept in
their order, and the new steps follow the last kept step.

A `pending` step that an event (a review is one) refers to cannot be removed, so
the call is `refused` and changes nothing. The refusal names each such step.
The way out: skip each such step with `step_update` (`skip`, with a summary),
then plan again. A skipped step is kept.

### `step_add`

**In:** `task_id`, `title`, `agent`; `after`, a step ref. On the MCP surface the
step's `agent` is `assignee`, since `agent` there is the caller (DESIGN §4).
Left out, the step goes at the end. `{"number": 0}` puts it before the first
step.
**Out:** the step, with its number.
No other step's id changes. Display numbers after it move up by one.

### `step_update`

**In:** `task_id`, `step` (a ref), `action`, `summary`, `agent`
(reassigns the step). On the MCP surface the reassigning field is `assignee`,
since `agent` there is the caller (DESIGN §4).

| Action | From | To | Also |
|---|---|---|---|
| `start` | `pending`, `failed` | `active` | `attempts` +1; `started_at`; a `started` event. The task must be `active`. |
| `finish` | `active` | `done` | `summary` required; `ended_at`; a `finished` event |
| `fail` | `active` | `failed` | `summary` required; `ended_at`; a `note` event |
| `skip` | `pending`, `failed` | `skipped` | `summary` required (the reason); `ended_at`, unless the step already has one (§9 item 37); a `note` event |

**Errors:** `invalid` for a bad ref, an unknown action, or a missing
summary. `not_found`. `refused` for any other transition, or `start` when
the task is not `active`.

## 4. Journal

### `event_log` — write

**In:** `task_id`; `step` (a ref, optional); `kind`; `text` (required);
`data` (a JSON object, optional).
An agent may log `note`, `blocked`, `unblocked`, `handoff`, `decision`,
`review` and `custom`. `started`, `finished` and `close` are written by the
calls they record, and are `invalid` here. `unblocked` is also written by
`task_update` (§1.5), and an agent may log it too.

A `review` needs `data`, a JSON object of the form
`{"verdict": "approved" | "not-approved", "critical": n, "warnings": n}`,
where each count is 0 or more (§9 item 39). The three keys are matched
exactly, in lower case, and the object has no other key: a key in another
case, an extra key (such as `summary`), a key given twice, a `null` in place
of the object or of any of the three values, a missing field, a malformed
value, a verdict outside those two, or a negative count is `invalid`, and the
message names the fix. Extra keys are refused, not kept, so nothing rides
along unread. The step is optional, and may be in any status.
**Out:** the event, with `occurred_at` set by the server.
There is no call that edits or deletes an event.

### `usage_report` — write (operator-approved 2026-12-15, #325, 8b; built in M6.5, 8b)

**Operator-approved 2026-12-15 (D43). Built in 8b: store, core and HTTP; the collector that calls it is built in 8c.** An agent call that is not an MCP tool: the plugin's
`cairnbook hook usage` makes it through the client (DESIGN §4.1). It reports the token counts of model messages,
and nothing else (§9 item 64).

**In:** `records`, a list of 1 to 500 usage records. Each record has:

- `message_id`, `model`, `session_id`: required text, each at most 200 bytes (UTF-8, as encoded), with no control
  character and no space at either end.
- `agent_id`, `agent_type`: optional text, with the same limits. A subagent's record has them; the main session's
  does not.
- `input_tokens`, `output_tokens`, `cache_read_tokens`, `cache_write_5m_tokens`, `cache_write_1h_tokens`: whole
  numbers from 0 to 1,000,000,000. A count left out is 0.
- `occurred_at`: required, the message's own time as an RFC 3339 time (§9 item 71), at most 64 bytes as encoded. The
  limit is checked before the time is parsed, since Go's parser accepts a fraction of any length.

A record has no task, step, project or agent field: the server attributes the usage (§9 items 68 and 69), the
project is the caller's, and the agent is the caller's (§1.1). The one exception to §1.1's rule that a write never
falls back to a default name: when the collector has no `CAIRNBOOK_AGENT`, it writes as the reserved name
`usage-collector` (§9 item 79). The stored `harness` is the caller's client name (`claude-code`, `opencode`), not
the agent's. Any other key, in the request or in a record, is
`invalid` (§9 item 40), as is a field of the wrong JSON type.

Each record is checked on its own (§9 item 65). A record that breaks a rule above, in any field, is **rejected**:
it is not written, and it does not stop the other records of the call.

**Out:** `accepted` (records that made a new row), `updated` (records that replaced the counts of an existing row,
§9 item 67), `ignored` (the held ones that changed nothing, §9 items 66 and 77) and `rejected` (records that broke
a rule). The four are always present, and add up to the number of records sent. `errors` is left out when nothing
was rejected. Otherwise it lists the first 20 rejected records, each `{index, field, reason}`: `index` is the
record's position in the request, from 0; `field` names the field; `reason` is a fixed sentence of the server's
("is required", "is longer than 200 bytes", "is longer than 64 bytes", "has a control character", "has a space at an end", "is not from 0
to 1000000000", "is not an RFC 3339 time"). It never carries any of the record's content. `rejected` is the full
count, so it can be larger than the list. `task_id` and `step_id` name what this call's new rows were attributed
to, and are left out when the call made no new row or the rows are unattributed.
**Errors:** `invalid` only for a request that is malformed as a whole: bad JSON, an unknown key, a field of the
wrong JSON type, no records, more than 500, or a body over the 1 MiB cap (DESIGN §5.4). Nothing is written then.
A record that is merely bad is `rejected`, never `invalid`. On the wire a viewer key is `read_only`, before the
body is read. There is no `not_found` or `refused`: no task need exist.

The call is a write, so it needs the caller's `agent`, moves the project's `last_seen_at` and creates the
project's row when it has none (§1.1). The records that pass are written in one transaction. If the database
fails, the transaction is rolled back and the call fails with an error, so none of its records is half written.

## 5. Learnings and directives

### `learning_add` — write

**In:** `kind` (`finding|pattern|agent-note`), `title`, `body` (required);
`task_id`, `target`, `rationale`, `example`, `category` (§9 item 57).
**Out:** the learning, always with status `proposed`. No agent call changes
it.
**Errors:** `invalid`; `not_found` for an unknown `task_id`.

### `learning_list` — read, paged

**In:** `status`, `kind` (lists; empty means all); `all_projects` (by
default only the caller's project; for the operator and viewer roles with
`all_projects`, no project is needed, see item 50); `target`; `task_id` (only
the learnings proposed with that task, #303); `category` (§9 item 57);
`deferred` (true: only proposed learnings deferred past now; false: none of
those; absent: no filter; §9 item 56); `limit` (default 20); `cursor`;
`offset` (optional; 0 or more; used instead of `cursor`, see §1.3); `id`
(optional; 1 or more: only the learning with that id, §9 item 62).
**Out:** `learnings`, newest first, and `next`. Each learning carries its
`category` and `deferred_until` when set, and its newest `recommendation`
(below) when an agent has made one. With `offset` the answer carries `total`,
the number of learnings that match the filters, counted in the same snapshot as
the page. With `id`, the learning also carries `history` and `source_of`:
`history` lists every decision the operator made on it, oldest first, each
`{status, note, superseded_by, deferred_until, decided_by, decided_at,
backfilled, inferred}`, where `status` may be `deferred`, `backfilled` marks a
row written when history began, and `inferred` marks a backfilled row that is a
deduction the data cannot confirm (§9 item 62); and `source_of` lists the codes of the directives it
is a source of. A learning with none leaves the field out. All three fields are
additive: a request without them is answered as before (§9 item 62).
**Errors:** `invalid` also for a negative `offset` or `id`, or an `offset` sent
with a `cursor`.

### `learning_recommend` — write

**In:** `id`, `verdict` (`accept|reject|defer|supersede`), `reason` (required,
at most 2000 characters); `superseded_by` (required for `supersede`, and only
for it); `cites`, an object of `directives` (codes), `learnings` (ids) and
`tasks` (ids), at most 20 in all.
**Out:** the learning, with this suggestion as its `recommendation`:
`verdict`, `superseded_by`, `reason`, `cites`, `agent` and `at`.
**Errors:** `invalid` for a bad verdict, a missing reason, a `superseded_by`
with any other verdict or one naming this learning, or bad cites; `not_found`
for a learning outside the caller's project, or an unknown `superseded_by`;
`refused` for a learning that is not `proposed`.
The status does not change: only `LearningDecide` changes it (§9 item 55).

### `directive_list` — read

**In:** `agent` (a role name, optional).
**Out:** `directives`, `expired` and `omitted`. The list holds active
directives only: every `global` one, the `project` ones for the caller's
project, and `agent` ones. With `agent` set, the `agent` ones are limited to
that role. With `agent` empty, all of them are included: this is the explicit
listing of every role, and it is the one read that asks for it (§9 item 49).

The list is ranked: `agent` directives first, then `project`, then `global`,
and newest first by `ratified_at` within each scope. The id breaks a tie. At
most 12 come back (`DirectiveCap` in `internal/core`). A directive whose
`review_by` is before now is **expired**: it is left out and counted in
`expired`. The applicable directives beyond the cap are counted in `omitted`.
Both counts are always present, and are 0 when there is nothing to count.
Retired directives are neither listed nor counted.

### `directive_propose` — write

**In:** `scope` (`global|project|agent`), `title`, `rule` (required);
`role` (required for scope `agent`, and only for it); `applies_when`,
`rationale`, `reviewer_check`, `example`; `evidence`, an object of
`learnings` (ids) and `tasks` (ids), at least one and at most 20 in all.
**Out:** the proposal: its fields, `project` (the caller's), `agent`,
`evidence`, `status` `proposed`, `created_at`, `length` and `budget`.
`length` is the characters (runes) of `title`, `applies_when`, `rule`,
`rationale`, `reviewer_check` and `example` together; `budget` is 800
(`DirectiveBudget`). A proposal over the budget is stored all the same.
**Errors:** `invalid` for a bad scope or role, a blank title or rule, no
evidence, more than 20, an id of the wrong form, or one named twice;
`not_found` for a learning or task outside the caller's project; `refused`
for a learning that is `rejected`, `retired` or `superseded`.
Only the operator ratifies or declines it (§8, §9 item 59).

### `directive_proposal_list` — read, paged

**In:** `status` (list of `proposed|ratified|declined`; empty means all);
`all_projects` (as for `learning_list`: the operator and viewer roles need no
project with it); `limit` (default 20); `cursor`.
**Out:** `proposals`, newest first, and `next`. A ratified proposal names its
`directive` code; a decided one has `decided_by` and `decided_at`, and a
declined one its `decision_note`.

## 6. Recall and search

### `recall` — read

**In:** `goal` (required); `agent` (the caller's role: its agent-scoped
directives are the ones listed, §9 item 49; with it empty the caller's own
agent is used, over MCP the session's `CAIRNBOOK_AGENT` (§1.1), and with
neither, no agent-scoped directive is listed); `limit`
per list (default 5).
**Out:** `directives` (those that apply to the caller's project and role,
ranked and capped as in `directive_list`, with the same `expired` and `omitted`
counts),
plus `lessons`, `mistakes` and `tasks` from **every project**, best match to
the goal first. Each lesson and mistake carries its `task_id` and `project`.

### `search` — read, paged

**In:** `query` (required; plain text, never query syntax: quotes,
operators and brackets are matched as words, and never cause an error);
`kinds` (`task|event|learning|directive|note|lesson|mistake`; empty means
all); `all_projects` (for the operator and viewer roles, no project is
needed, see item 54); `limit` (default 10); `cursor`.
**Out:** `hits` (`[{kind, id, project, task_id, title, snippet}]`, best
match first), and `next`. Global directives are found from every project.
A retired directive is not a hit: it is not listed by
`directive_list`, `recall` or `task_current`, and search does not list it
either. An **expired** directive (§5) is still a hit: search does not use the
capped set, and it has no `expired` count. So a lapsed rule can be found, then
reaffirmed by retiring it and ratifying it again (§8). Only the three reads leave
it out, and `TestSearchStillFindsAnExpiredDirective` pins that. A `note` hit comes only from a row written before the M1 change that
removed notes.
No call reads a note, so such a hit has its snippet and no call to open it.

## 7. Notes

Cut from v1: `note_put` and `note_get` are removed. A long brief goes in the
task's `context`.

## 8. Operator calls

These are not MCP tools, and never will be. The web UI (M3) and the
CLI reach them. Each one refuses a caller without the operator role
(`operator_only`) before any other check. The reads of §8.1 are not operator
calls: a viewer key may make them, and an agent key may not. Operators act across projects, so
these calls do not need the caller's project. Every call needs the operator's
name, which the caller carries as its agent; a call without one is `invalid`.
`LearningDecide` and `DirectiveRatify` record the name (`decided_by`,
`ratified_by`). `DirectiveRetire` and `ProjectSettingsSet` store no name, and
refuse a nameless call all the same.

| Call | In | Does |
|---|---|---|
| `LearningDecide` | `id`, `status` (any but `proposed`, or `deferred`), `superseded_by` (required for `superseded`), `note` (required when the learning is not `proposed`), `until` (for `deferred` only) | Sets the status, `decided_by`, `decided_at` and `decision_note`, and appends the decision to the learning's history in the same transaction, a deferral included. A decision on a learning that is not `proposed` is a re-decision: without a non-blank `note` it is `invalid`, and nothing is written. The first decision of a proposed learning needs no note, as before. The result carries the learning's `history` and `source_of` (§5, §9 item 62). A `superseded_by` that leads back to this learning, directly or through a chain of superseded learnings, is `refused`, since it would close a cycle. `deferred` is not a stored status: the learning stays `proposed` and `deferred_until` is set to `until`, a `YYYY-MM-DD` day in UTC after today (else `invalid`), or 30 days from today without it. Only a `proposed` learning may be deferred, else `refused`. Any other decision clears `deferred_until` (§9 item 56). |
| `DirectiveRatify` | `scope`, `project` (scope project), `agent` (scope agent), `title`, `rule` (required), `applies_when`, `rationale`, `reviewer_check`, `example`, `from_learning`, `review_by` | Creates an active directive with the next code. `review_by` is an optional calendar day, `YYYY-MM-DD` in UTC. The directive is expired from 00:00 UTC of that day, so it is due at the start of the named day, not after it; it must be after today, else `invalid`. Without it, `review_by` is 90 days after ratification (§9 item 47). With `from_learning`, that learning must be `accepted` (otherwise `refused`), and it becomes `applied`. With `from_proposal` (not with `from_learning`, else `invalid`), that proposal must be `proposed` (else `refused`; unknown is `not_found`): the directive records it as `source_proposal`, the proposal becomes `ratified` with the directive, and each learning of its evidence that is `proposed` or `accepted` becomes `applied`. The fields are the ones sent, which the operator may have edited (§9 item 60). |
| `DirectiveProposalDecline` | `id`, `note` (required) | Sets a `proposed` proposal `declined`, with `decided_by`, `decided_at` and the note. The learnings it cites do not change. A blank note is `invalid`, an unknown id `not_found`, and a proposal already decided `refused` (§9 item 60). |
| `DirectiveRetire` | `code` | Sets `retired`, and `retired_at`. A `code` of the wrong form (not `D-` and four or more digits) is `invalid`, as for `DirectiveReaffirm`; a well-formed code with no row is `not_found`. A directive retires once: a second call for the same code is `refused`, and the first time stands. Retired directives are no longer listed. |
| `DirectiveReaffirm` | `code`, `review_by` (optional) | Sets the `review_by` of an active directive, in place. Its rule and code do not change. A retired directive is `refused`. The rules are below. |
| `ProjectSettingsSet` | `project`, `display_name`, `settings` (`parallel_tasks`, `close_policy`) | Replaces the project's settings, all of them: `settings` is required and must give every switch. An object with no `settings`, or missing any one switch, is `invalid`, and the message names the missing switch. The close policy has one switch per row of the table in §2 (`task_close`), except `outcome`, which is always required. A project with no row is `not_found` (see below). |
| `ModelPriceSet` | `model`, `effective_from` (optional), `input_price`, `output_price`, `cache_read_price`, `cache_write_5m_price`, `cache_write_1h_price` | Operator-approved 2026-12-15 (D43); built in 8b (store, core and HTTP), and in 8d the price page that calls it. Appends one row to the model price table and returns it, with `set_by` (the operator's name) and `set_at`. In the same transaction it completes what the new row completes (§9 item 78): a lock, to the row just added, for every task that has usage of this model and no lock for it, and the `price_id`, set to the row just added, of every usage row of this model that has no task and no `price_id`. The row just added is taken even if its day is in the past. `model` is text of at most 200 characters, with no control character and no space at either end. It need not have usage yet. `effective_from` is a `YYYY-MM-DD` day in UTC, today by default; today or a past day is allowed. A day after today (UTC, by server time) is `invalid`, with the fixed reason "effective_from must not be after today (UTC)". This is a v1 limit, operator-approved 2026-12-15 (after #332): a vendor's price change is entered on the day it takes effect, so every price row is in force when it is added. For a model that already has a price row, a day earlier than that model's latest `effective_from` is `invalid`, with the fixed reason "effective_from must not be earlier than the latest price date for this model"; a day equal to it is allowed. A model with no price row may take any past day, which is how earlier unpriced usage is priced (§9 items 72 and 78). Each price is decimal text in US dollars for a million tokens, from 0 to 10000, with at most three decimal places: `"3.75"`, `"0.30"`. All five are required, since a missing price would read as free. A value with a fourth decimal place is `invalid`, never rounded. Core stores each as an integer count of nano-dollars for one token (DESIGN §3.8). The call never changes or deletes a row, and a second row for the same model and day wins over the first for a lock made after it (§9 items 72 and 78); it never changes a lock already made. Errors: `operator_only`; `invalid` for a missing name, a bad `model`, a bad day (a day after today, or earlier than the model's latest price day, included), or a missing or bad price. |

**These two operator calls do not create a project (M3, issue #164).** `DirectiveRatify`
with scope `project`, and `ProjectSettingsSet`, name a project. When that project has no
row, the call is `not_found`, with the message "There is no project named …. A project is
created by its first agent call: check the name.", and it writes nothing. A misspelt
name therefore never becomes a project through either call. The row comes from the
project's first agent call (§1.1), and every agent write still creates it, as before. The
web UI checks the project before these two calls (DESIGN §5.5). That check only chooses
the page's response, so a UI user sees the same refusal and the same page as before.

The exception is a read, not these calls. An operator-role caller on an agent read route
with a project still creates the row when the project has none (`ensureReadProject` in
`internal/core/local.go`), as an agent's read does. A viewer's read does not (§1.1). This
is unchanged.

**Extending a directive in M2.** `DirectiveRatify` on an active directive is not a
call: every ratify makes a new directive with the next code. There is no call that
changes the `review_by` of an active directive. The route is `DirectiveRetire` of
the old code, then `DirectiveRatify` with the `review_by` wanted. The new code
does not keep the old one's `source_learning`. The M3 UI may edit `review_by`
(DESIGN §3.4). From M3 the call below does that in place, and the route above
still works.

**Reaffirming a directive (M3, D26).** `DirectiveReaffirm` sets the `review_by` of
an active directive, in place. It takes `code`, and `review_by`, a `YYYY-MM-DD`
calendar day in UTC. The day must be after today, else `invalid`, and the rule
is the one `DirectiveRatify` gives. Without it, `review_by` is 90 days after
today. The directive is expired from 00:00 UTC of that day, as for ratify. The
call returns the directive. Its code, scope, rule, `source_learning` and
`ratified_by` do not change. It writes one `directive_reaffirmations` row in the
same transaction: the previous and new `review_by`, the operator's name, and the
time. An expired directive is reaffirmed like any other, and a directive may be
reaffirmed more than once, each time recorded. Errors: `operator_only`; `invalid`
for a missing name, a bad `code` or a bad `review_by`; `not_found` for an unknown
code; `refused` for a retired directive. A retired directive is ratified again as
a new code, not reaffirmed.

**Upgrade to schema 5.** Migration 0005 gives every active directive a `review_by`
90 days after the upgrade runs, whatever its `ratified_at`. No directive is
expired by the upgrade. Retired directives keep no `review_by`.

## 8.1 Reads for the web UI

The web UI needs four reads that no agent read gives it: the project list with
each project's settings, the tasks of every project, the directives of every
state, and the dashboard figures. These four are the reads of this section.
Item 50 adds a fifth call with the same role rule, `learning_list` with
`all_projects` (§5), so the family is five calls in all. Operator-approved 2026-12-15 (built in M6.5, 8b):
item 75 adds two more, `model_price_list` and `usage_summary`, below, so the family is
seven. They are reads, and
they follow these rules (§9 item 50). They are not operator calls: a viewer may make them, and item 50
gives them their own role rule. Their wire routes sit under `/v1/operator/` for
grouping only, and M3 mounts them (DESIGN §5.4, 2026-11-03). The role rule decides
who may call them, not the path. No MCP tool exposes them.

- A caller with the `operator` or the `viewer` role may make them. A caller with
  the `agent` role is refused with `operator_only`, checked before anything else,
  in the order operator calls use.
- They need no project. They read across projects, and create no project row.
- Each reads one snapshot of the database, as `task_current` does (§9 item 35).
- A paged read takes `limit` and `cursor` as §1.3 gives them. Operator-approved 2026-12-15 (built in 8b): `usage_summary` is the one
  exception. It takes `limit` and `offset` and no `cursor` (§1.3, §9 item 76).

### `project_list` — read

**In:** `project` (optional; one project's name, exact); `limit` (default 20);
`cursor`.
**Out:** `projects`, ordered by name, each `{name, display_name, created_at,
last_seen_at, settings}`, where `settings` has the shape `ProjectSettingsSet`
takes (`parallel_tasks`, `close_policy`); and `next`. A stored settings value of
`'{}'`, the column default, is read as the defaults of `DefaultSettings`:
`parallel_tasks` false, and every close-policy switch on. The same holds for a switch
that a stored object leaves out, and the close rules of `task_close` read a stored value
in the same way, so the settings shown here are the ones enforced (DESIGN §3.6).
A project that an admin has archived (item 107) is **not** in the list. A read that names it
(`project`) still returns it, with `archived: true`; the field is absent for any other project.
**Errors:** `operator_only` for an agent caller. `invalid` for a bad `project`
name, `limit` or `cursor`. `not_found` when `project` names no row.

### `task_browse` — read

**In:** `project` (optional; an exact name); `status` (a list; empty means all);
`query` (optional; at most 200 characters); `limit` (default 20); `cursor`;
`offset` (optional; 0 or more; used instead of `cursor`, see §1.3);
`include_archived` (optional; true or false, default false; see below).
**Out:** `tasks`, each `{id, project, title, status, priority, updated_at}`, most
recently updated first, with `id` descending breaking a tie (as `running.tasks` of
`dashboard` breaks its tie); `next`; and `total`, the number of tasks that match
`project`, `status` and `query`, counted in the same snapshot as the page. Tasks of every
project are listed, or only the named project's when `project` is given. Without `project`,
the tasks of an archived project (item 107) are left out of the list and of `total`, unless
`include_archived` is true; with `project`, the project's tasks are listed whether or not it is
archived, and `include_archived` changes nothing. A database with no archived project answers as before.
`query` is split on white space, and a task matches when every word appears
in its title or its goal, as a substring (so a word's start matches), ignoring case.
There is no typo tolerance, and `%` and `_` match themselves. A `query` that is blank
is no filter. Case is ignored for ASCII letters only. `offset`, `query` and `total`
are additive: a request without `offset` and `query` answers as before, with
`total` added (§9 item 63).
**Errors:** `operator_only`. `invalid` for a bad name, status, `limit`,
`cursor`, a `query` of more than 200 characters, a negative `offset`, or an `offset`
sent with a `cursor`. `not_found` when `project` names no row.

### `directive_browse` — read

**In:** `state` (`active` or `retired`; default `active`); `limit` (default 20);
`cursor`; `include_cap` (default false; asks for the cap view below).
**Out:** `directives`, and `next`. Each directive has the fields `directive_list`
gives it, and `retired_at` when retired. An active directive that is expired (item 46)
carries `expired: true`. That is a flag on the directive, not a
count. An active directive carries `recommendation` when the AI review has a suggestion on it
(M6.8 item 7): the newest one, with `verdict` (`reaffirm`, `retire`, `merge` or `reword`), `merge_into`
(the code of the directive it would merge into, for `merge`), `reason`, `cites` (`directives`), `agent`,
`model` (left out when none was stored) and `at`. It is read only: it changes no directive, and an
operator reaffirms or retires with the calls that already exist. Ordering: `active` by `review_by`
ascending, then `code`; `retired` by `retired_at` descending, then `code`.
Unlike `directive_list`, nothing is capped and nothing is left out. Every
directive of the state is listed, expired ones included.
**Cap view.** A request with `include_cap` set, for the first page of the `active` list (no `cursor`),
also gets `cap_omitted`: one group for each project and role that the 12-directive cap leaves
directives out for, and for each project the listing of `directive_list` with no agent (§9 item
110). A group has `project`, `agent` (the role, left out for a caller whose role has no
agent-scoped directive of its own), `all_roles` (true for the listing with no agent, where every role's
agent-scoped directives compete for the slots; `agent` is then left out) and `omitted`, the left-out
directives in rank order, each with `code`, `title`, `scope`, and `project` or `agent` when its scope
sets one. A project and role the cap leaves nothing out of has no group, and `cap_omitted` is left
out when there is none. A request without `include_cap`, a later page and the `retired` list never
carry it; the view costs a store read for each project and role, so only a caller that shows it asks.
**Errors:** `operator_only`. `invalid` for a bad `state`, `limit` or `cursor`.

### `dashboard` — read

**In:** nothing.
**Out:**

```json
{"running": {"count": 2, "tasks": [{"id": "…", "project": "…", "title": "…", "status": "active", "priority": "normal", "updated_at": "…"}]},
 "waiting": {"proposed_learnings": 3, "blocked_tasks": 1, "expired_directives": 0},
 "quality_30d": {"closed": 9, "done": 7, "criteria_met": 20, "criteria_total": 24, "high_impact_mistakes": 1},
 "monthly": [{"month": "2026-06", "closed": 4, "done": 3, "high_impact_mistakes": 0, "directives_ratified": 1}],
 "directives": {"active": 11, "expired": 0, "oldest_review_by": "2027-01-12", "oldest_age_days": 140}}
```

`monthly` has six entries, oldest first. `oldest_review_by` and
`oldest_age_days` are left out when there is no active directive.

**Errors:** `operator_only`.

**The figures (operator-approved 2026-12-06; §9 item 51).** "Now" is
the server's time when the read starts. A day is a whole UTC day, and an age is
whole days, rounded down.

- `running.count` is the number of tasks with status `active`, in every project that is not
  archived (item 107). `running.tasks` is the first 20 of them, most recently updated first, with `id`
  descending breaking a tie. Parallel tasks can make the count higher than one per
  project.
- `waiting.proposed_learnings` is the number of learnings with status `proposed`,
  in every project, leaving out those deferred past now (§9 item 56).
  `waiting.proposed_directives` is the number of directive proposals with
  status `proposed`, in every project (§9 item 59). `waiting.blocked_tasks` is the number of tasks with status
  `blocked`, in every project that is not archived. `waiting.expired_directives` is the number of
  active directives that are expired (item 46).
- `quality_30d` covers the tasks with status `done` or `failed` whose `closed_at`
  is in the window `[now − 30 days, now)`: the lower bound is inclusive, so a task
  closed exactly 30 days ago counts, and the upper bound is exclusive. `closed`
  counts them. `done` counts those with status `done`. Status is the outcome
  (§2, `task_close`), so no other field is read for it. `criteria_met` counts the criterion results of `met` among all
  the criterion results recorded at those closes, and `criteria_total` counts
  every criterion result recorded at them. `high_impact_mistakes` counts the
  mistakes with impact `high` recorded at those closes.
- `monthly` covers the six UTC calendar months ending with the current one. A
  month runs from 00:00 UTC on its first day, inclusive, to 00:00 UTC of the next
  month, exclusive. The tasks in a month are those whose `closed_at` falls in it:
  `closed` counts them, `done` counts those with status `done`, as above, and `high_impact_mistakes` counts the
  mistakes with impact `high` recorded at their closes. `directives_ratified`
  counts the directives ratified in the month, by `ratified_at`, retired ones
  included.
- `directives.active` counts the directives with status `active`, expired ones
  included. `directives.expired` counts those that are expired (item 46).
  `oldest_review_by` is the earliest `review_by` among the active directives, as
  a day. `oldest_age_days` is the whole days from the `ratified_at` of the active
  directive ratified earliest, to now.

The UI shows a rate as its count over its base, and a percentage beside it when
the base is not zero. The read returns the counts only.

### `model_price_list` — read (operator-approved 2026-12-15, #325, 8b; built in M6.5, 8b)

**Operator-approved 2026-12-15 (D43). Built in 8b: store, core and HTTP; the price page that reads it is built in 8d.** A UI read with the role rule of this section
(§9 item 75).

**In:** `model` (optional; an exact name); `limit` (default 20); `cursor`.
**Out:** `prices`, newest first (by `set_at`, then id descending), each `{id, model, effective_from,
input_price, output_price, cache_read_price, cache_write_5m_price, cache_write_1h_price, set_by, set_at}`, with
the prices as decimal text in US dollars for a million tokens, as `ModelPriceSet` takes them; `next`; and
`unpriced`, on the first page only (an empty `cursor`): the models that have at least one message with no locked
price (§9 items 74 and 78), most messages first, at most 50, each `{model, messages, tokens}`, where `tokens` is the sum
of the five counts. A `model` filter limits `prices` and `unpriced` to that name.
**Errors:** `operator_only`. `invalid` for a bad `model`, `limit` or `cursor`.

### `usage_summary` — read (operator-approved 2026-12-15, #325, 8b; built in M6.5, 8b)

**Operator-approved 2026-12-15 (D43). Built in 8b: store, core and HTTP; the pages that read it are built in 8d.** A UI read with the role rule of this section
(§9 items 75 and 76). Token counts and cost, grouped. Cost comes from each task's locked prices (§9 item 78).

**In:**

- `project`: optional, an exact name. Without it, every project.
- `task_id`: optional. Only that task's usage.
- `from`, `to`: optional `YYYY-MM-DD` days in UTC, both inclusive, matched to the UTC day of each message's
  `occurred_at`. A `from` after `to` is `invalid`.
- `group_by`: a list of one to three of `task`, `step`, `model`, `harness`, `agent_type` and `day`, none repeated.
  Left out, it is `["model"]`.
- `limit` (default 20) and `offset` (0 or more), the numbered paging of §1.3.

**Out:** `currency` (always `"USD"`); `rows`; `totals`; `total`, the number of groups, counted in the same snapshot
as the page. Each row has one field for each key of `group_by`, then the figures:

```json
{"currency": "USD",
 "rows": [{"model": "claude-opus-5-5", "messages": 825, "input_tokens": 1664, "output_tokens": 670560,
           "cache_read_tokens": 131780347, "cache_write_5m_tokens": 2340788, "cache_write_1h_tokens": 1246889,
           "cost": "412.318807500", "unpriced_messages": 0},
          {"model": "claude-haiku-5-5", "messages": 383, "input_tokens": 794, "output_tokens": 321297,
           "cache_read_tokens": 15960680, "cache_write_5m_tokens": 3048466, "cache_write_1h_tokens": 0,
           "unpriced_messages": 383}],
 "totals": {"messages": 1208, "input_tokens": 2458, "output_tokens": 991857, "cache_read_tokens": 147741027,
            "cache_write_5m_tokens": 5389254, "cache_write_1h_tokens": 1246889,
            "cost": "412.318807500", "unpriced_messages": 383},
 "total": 2}
```

(The counts in the example are the spike's real ones; the prices behind the cost are invented for the example.
The cost of a row is the sum over its messages of their counts times the task's locked price for the model, or, for
a message with no task, the price its own `price_id` names: never a price chosen by `occurred_at`.)

- A group key's field is the value: `task_id`; `step_id`, `step_number` and `step_title` for `step` (the number is
  the one the task shows now); `model`; `harness`; `agent_type`; `day`, a `YYYY-MM-DD` UTC day. A row whose value
  is null has no such field: a row with no `task_id` is the usage with no task, and a row with no `step_id` is the
  usage with no step (§9 item 69), and a row with no `agent_type` is the main session's. Grouping by `step`
  alone names each step's `task_id` too, since a step belongs to one task.
- `price` (the design's choice of shape): a row grouped by `model` and by `task` (or by `model` with a `task_id`
  filter) carries `price`, the task's locked price for that model: `{price_id, input_price, output_price,
  cache_read_price, cache_write_5m_price, cache_write_1h_price, locked_at}`, with the prices as decimal text in US
  dollars for a million tokens, as `model_price_list` gives them. It is left out when the model has no lock yet, and
  on any other grouping, where one row can hold messages of more than one locked price (§9 item 78). The Tokens tab
  reads it (DESIGN §5.5).
- `cost` is the exact cost of the group's priced messages, in US dollars, as decimal text with nine decimal places
  (§9 items 73 and 78). `unpriced_messages` is how many of the group's messages had no locked price. A group with
  no priced message has no `cost`, so it is never read as zero (§9 item 74). A group with some of each has the
  cost of the priced part, and a reader sees that from `unpriced_messages`.
- `totals` has the same figures over every message that matches the filters, not only the page's groups.
- Order: by each key of `group_by` in the order given, ascending, except `day`, which is newest first. A null
  sorts last. A tie cannot occur, since a row is one distinct combination of keys.

The counts, the groups and the locked prices are read in one snapshot (§9 item 35). The read creates no project
row.
**Errors:** `operator_only`. `invalid` for a bad `project`, `task_id`, day, `group_by` or `limit`, a negative
`offset`, or a `to` before a `from`. `not_found` when `project` names no row, or `task_id` names no task
(or one that is not in `project`).

## 9. Settled here, for review

Each item answers a question that DESIGN.md left open. Items 1–11 are
operator-approved (2026-10-28), item 12 is deferred, and item 39 is adopted
(D32, 2026-11-07), and item 54 is operator-approved (2026-12-05). Items 13–30
and 33–53 are operator-approved (2026-12-06), item 36 as changed, and each is
marked so. Items 31 and 32 are withdrawn. From item 13 on, an item is
checked by a conformance case unless it is marked `(core test only)`, where
only a core test checks it. An item with no check of its own is marked
`(not tested)`. No item is marked so today.

1. **Operator calls are part of `Service`** (§8), refused unless the role is
   operator. Without them, the suite could not test the rule "agents cannot
   decide". The MCP adapter does not expose them.
2. **The project is needed for reads too.** DESIGN §2.1 says writes. With
   reads included, there is one rule and no hidden default.
3. **`task_start` makes the task active by default.** `queue: true` creates
   it `open`. A second active task is refused, not queued silently.
4. **`blocked` and `abandoned` need a reason.** `abandoned` is set through
   `task_update`, and `task_close` covers only `done` and `failed`.
5. **The brief is frozen once any step starts.** DESIGN says "before work
   starts". This is the precise form.
6. **Agents cannot log `started`, `finished` or `close` events.** The calls
   they record write them, so the journal cannot claim work that the step table
   does not show. A `review` is not barred: see item 39 (D32, 2026-11-07).
7. **Step refs are an object.** `{"number": n}` or `{"id": n}`, never a
   bare integer, which could mean either.
8. **`fail` and `skip` need a summary.** A failed attempt with no reason
   teaches nothing.
9. **`missing` uses fixed keys** (§2, `task_close`), so a client can act on
   them without parsing the message.
10. **Rows in another project are `not_found`.** `learning_list`, `search`
    and `recall` read across projects only on request (`all_projects`), or
    by design (`recall`).
11. **Agent-scoped directives apply in every project.** DESIGN §3.4 has no
    project on an agent-scoped directive.
12. **Deferred:** the "step-review rule" in project settings is not defined
    here. The operator deferred it to phase 8 (#41); Plan v1 moves it to Later, and DESIGN §3.6 no
    longer lists it.
13. **`task_update` never opens a task (2026-10-29).** No
    `task_update` moves a task into `open`. Only `task_start` with `queue`
    creates one (§1.5). *Operator-approved (2026-12-06).*
14. **A step ref is one positive value (2026-10-29).** A ref names
    a step by an id or a number, never both. `{}` is `invalid` in every call
    that takes a ref. `{"number": 0}` is valid only as `step_add`'s `after`,
    where it means before the first step (§1.4, §3). *Operator-approved (2026-12-06).*
15. **A recorded pending step blocks `step_plan` (2026-10-29).** A
    pending step with an event (a review is one) is not removed. The call is
    `refused` and changes nothing. The refusal names each such step, in
    display order, and the way out is to skip each of them and plan again
    (§3). *Operator-approved (2026-12-06).*
16. **`search` hides retired directives (2026-10-29).** A retired
    directive is not a `search` hit, as it is not listed by `directive_list`,
    `recall` or `task_current` (§6). *Operator-approved (2026-12-06).*
17. **Same-status `task_update` is refused (2026-10-29).** Asking
    for the status a task already has is `refused`, and the call changes
    nothing, so a reason sent with it is not dropped without a word (§1.5).
    *Operator-approved (2026-12-06).*
18. **Recall's word rule (2026-10-29).** `recall` keeps the words of
    a goal that can name its subject, and drops the stop words. In a goal that
    mixes cases, it keeps upper-case short words (`JWT`, `SQL`, `TLS`, `CLI`)
    and words with a digit (`v2`). In a goal written wholly in capitals, it
    keeps only words of four or more letters and words with a digit, so
    `ADD RATE LIMIT TO API` matches on `RATE` and `LIMIT`. In any other goal, a
    word under four letters is kept if it has a digit or is unchanged by
    upper-casing, so `JWT` is kept and `fix` is dropped. In that branch, a word
    in an uncased script (CJK, for one) is unchanged by upper-casing, so it is
    kept. A word of one character is never kept.
    *Operator-approved (2026-12-06).*
    (core test only)
19. **Ids and numbers start at 1 (2026-10-29).** `{"id": 0, "number":
    1}` is `invalid`, and so is any id or number below 1, except number 0 as
    `step_add`'s `after`, where it means before the first step (§1.4, §3). Give
    exactly one (§1.4).
    *Operator-approved (2026-12-06).*
20. **Every operator call needs a name (2026-10-29).** A call with
    no operator name is `invalid`. `LearningDecide` and `DirectiveRatify`
    record the name (`decided_by`, `ratified_by`). `DirectiveRetire` and
    `ProjectSettingsSet` store none, and refuse a nameless call all the same
    (§8). *Operator-approved (2026-12-06).*
21. **A directive retires once (2026-10-29).** A second
    `directive_retire` of the same code is `refused` (§8). The first retirement
    time stands (core test only). *Operator-approved (2026-12-06).*
22. **Learning moves and supersede cycles (2026-10-29).**
    `learning_decide` may set any status except `proposed`, from any current
    status. A `superseded_by` that leads back to the learning being decided,
    directly or through a chain of superseded learnings, is `refused`, since
    the links would form a cycle (§8). *Operator-approved (2026-12-06).*
23. **Settings are required, whole (2026-10-29).** `project_settings_set`
    with no `settings`, or with `settings` missing any one switch, is `invalid`.
    The call replaces the whole object, and an omitted switch would otherwise
    read as off (§8). *Operator-approved (2026-12-06).*
24. **Close from `open` (2026-10-29).** `task_close` of an open
    task is `refused`: the task must be started first (§1.5, §2). *Operator-approved (2026-12-06).* (core test only)
25. **Operator lookups match by id (2026-10-29).** An operator
    call finds its learning or directive by id or code in any project. Only
    agent calls are limited to the caller's project (§1.2, §8). *Operator-approved (2026-12-06).*
26. **Lessons with a no-lessons reason (2026-10-29).** A close
    that has lessons and a `no_lessons_reason` stores the reason as given. It
    is neither refused nor dropped (§2). *Operator-approved (2026-12-06).*
27. **Close-policy switches (2026-10-29).** The close policy has
    one switch per row of the §2 table, except `outcome`, which is always
    required (§8). *Operator-approved (2026-12-06).*
28. **Abandon and block journal kinds (2026-10-29).** `task_update` to
    `abandoned` writes a `decision` event, and to `blocked` a `blocked` event,
    each with the reason given (§1.5). *Operator-approved (2026-12-06).* (core test only)
29. **Skip sets `ended_at` (2026-10-29).** A `skip` step update sets the step's
    `ended_at` (§3). *Operator-approved (2026-12-06).*
30. **Learnings on a terminal task (2026-10-29).** `learning_add` is
    allowed on a `done`, `failed` or `abandoned` task. §1.5 refuses the task's
    own writes (update, steps, events and close), and it is not among them. *Operator-approved (2026-12-06).*
31. **`note_put` shape (2026-10-29), withdrawn 2026-10-30.** `note_put` is cut
    from v1 (§7), so this item no longer applies. Giving `id` with `task_id` was
    to be `invalid`, and so was a blank title or body.
32. **`review_record` on any step (2026-10-29), withdrawn 2026-10-30.**
    `review_record` is cut from v1 (§4), so this item no longer applies.
33. **Event on a pending step (2026-10-29).** `event_log` may name a pending
    step (§4). *Operator-approved (2026-12-06).*
34. **A name of only spaces is no name (2026-10-29).** An agent write whose
    agent name is only spaces is `invalid`, as one with no name is (§1.1). So is
    an operator call whose name is only spaces (§8). The agent case is
    `identity/blank_agent_refused`; the operator case is
    `identity/operator_blank_name_refused`. *Operator-approved (2026-12-06).*
35. **`task_current` is one snapshot (2026-10-30).** The reads behind
    `task_current` (the task, its criteria, its steps, its last five events and
    the project's directives) run in one read transaction. The answer is one
    consistent state of the project: a write that lands during the call is seen
    by all of it or by none (§2). *Operator-approved (2026-12-06).*
    (core test only)
    `TestTaskCurrentReadsOneSnapshot` in `internal/core` checks it. The store
    test `TestWithReadTxIsSnapshot` pins what a read transaction gives.
36. **A move out of `blocked` writes `unblocked` (2026-10-30).** A
    `task_update` from `blocked` to `active` writes an `unblocked` event, in
    the same transaction as the move. A move to `blocked` writes its `blocked`
    event as before (§1.5, §4). A reason is optional for the move out of
    `blocked`; one that is given is trimmed and written into the event as
    `Unblocked: <reason>`, and without one the text is `Unblocked`. Until
    2026-12-06 the reason was not written; the operator asked for it to be kept.
    *Operator-approved as changed (2026-12-06).*
37. **A skip keeps a failure's end time (2026-10-30).** A `skip` step update
    sets the step's `ended_at` only when the step has none. A step skipped from
    `failed` keeps the `ended_at` its failure set, and a step skipped from
    `pending` gets one now (§3). Item 29 holds for the pending case. *Operator-approved (2026-12-06).*
38. **Reads do not move `last_seen_at` (2026-10-30).** Each write call moves
    the project's `last_seen_at` on, and a read leaves it where the last write
    put it. A read creates the project only when the project does not yet exist
    (§1.1). *Operator-approved (2026-12-06).* (core test only)
39. **A review is an `event_log` entry (2026-10-30).** An agent records a review
    with `event_log` of kind `review`, and the event's `data` holds the verdict
    and counts: `{"verdict": "approved" | "not-approved", "critical": n,
    "warnings": n}`, each count 0 or more (§4). A missing or malformed field, a
    verdict outside the two values, or a negative count is `invalid`, and the
    message names the fix. The step is optional and may be in any status
    (item 33). The reviewer is the calling agent. Item 6 was amended to match
    (D32). `review_record` is cut from v1 (§4), so the review event is the only
    record of a review. A review event recorded before M1 has no `data`, since
    it was written by `review_record`. A reader of review events must tolerate
    one with no data. *Adopted: operator decision, 2026-11-07 (D32, issue #219).*
40. **Request keys are exact, and none is repeated (2026-10-31).** A request
    key must be written as its field is named, in the same case: `{"Title": "x"}`
    is `invalid`, and so is a key given twice, at any level. An unknown key stays
    `invalid` too. Free-form event data takes any key case, but a repeated key in
    it is `invalid`. A review's data keeps its own rule (§4, item 39). The check
    is on the wire, where `encoding/json` would otherwise accept both (DESIGN
    §5.4). *Operator-approved (2026-12-06).* (api test only)
41. **A body is `application/json` (2026-10-31).** A request with content must
    carry `Content-Type: application/json`. A parameter such as `charset` is
    accepted. Any other type, or none, is refused with the kind
    `unsupported_media_type` (`415`), a wire kind (§1.2). A body that is empty or
    only white space needs no type. *Operator-approved (2026-12-06).*
    (api test only)
42. **An unknown path is `no_route` (2026-10-31).** A path that is no call is
    `404` with the kind `no_route`, and its message names the server base URL to
    check. A missing task or step stays `not_found`. The client returns
    `no_route` as a `core.Error` whose message names the base URL it was given
    (DESIGN §5.4). *Operator-approved (2026-12-06).* (api and client
    tests only)
43. **The key names the role (2026-10-31).** The role comes from the API key's
    scope, and `X-Cairnbook-Role` is not read (DESIGN §5.4, issue #110). A key that
    is missing, malformed, unknown or revoked is `401`, kind `unauthenticated`,
    and the answer does not echo the header (§1.2). *Operator-approved (2026-12-06).* (api test only)
44. **A viewer key does not write (2026-10-31).** A write route answers `403`,
    kind `read_only`, for a viewer key, before the body is read. Operator routes
    are write routes, so a viewer on one gets `read_only`. An agent key on an
    operator route still gets `operator_only` (§8), also before the body is read.
    The reads of §8.1 are not writes, and item 50 sets their rule (amended
    2026-11-03).
    A viewer's read of a project that has no row is `not_found`, and writes no
    row, so a viewer key cannot create a project. An agent's first read of the
    project still creates it (§1.1). *Operator-approved (2026-12-06).* Tests: api, core
    and conformance.

45. **Directive cap and ranking (2026-10-31).** `task_current`, `directive_list`
    and `recall` return at most 12 directives each (`DirectiveCap`). They are
    ranked: agent-scoped first, then project, then global, and newest first by
    `ratified_at` within each scope, the id breaking a tie (§2, §5, §6). Decision
    D16. *Operator-approved (2026-12-06).*
46. **Expired directives are left out and counted (2026-10-31).** A directive
    whose `review_by` is before now is not returned by the three reads. Each
    read counts such directives in `expired`. A retired directive is neither
    returned nor counted (§5). *Operator-approved (2026-12-06).*
    (core test only: the conformance suite cannot move the clock.)
47. **review_by on ratify (2026-10-31).** `DirectiveRatify` takes an optional
    `review_by`, a `YYYY-MM-DD` calendar day in UTC that must be after today,
    else `invalid`. The directive expires at 00:00 UTC of that day: the day is
    the point it is due, not the end of it. So a `review_by` of tomorrow is live
    until tomorrow's midnight, and today is refused. Without it, the directive is
    due 90 days after ratification (§8). Decision D16. *Operator-approved (2026-12-06).*
48. **Directive counts are always present (2026-10-31).** The `expired` and
    `omitted` fields are in every result of the three reads, at 0 when there is
    nothing to count, so a reader never has to tell absent from zero (§5).
    *Operator-approved (2026-12-06).*
49. **Agent-scoped directives count for the caller's own role (2026-10-31).**
    `task_current` and `recall` list the agent-scoped directives of the caller's
    role only: the `agent` the call names (`recall` falls back to the caller's
    own), and none when there is no role. An empty role is no role, not every
    role. A reviewer's directives therefore cannot fill the cap of a main
    session. `directive_list` is the one read that lists every role when `agent`
    is empty, and that stays so: it is the explicit listing. *Operator-approved (2026-12-06).* (core and
    conformance tests)
50. **The UI reads are operator and viewer reads (2026-11-03).**
    `project_list`, `task_browse`, `directive_browse` and `dashboard` (§8.1) are
    open to the `operator` and `viewer` roles, and refuse the `agent` role with
    `operator_only`. They take no project, and create no project row. Each reads
    one snapshot. For the same two roles, `learning_list` with `all_projects` set
    needs no project and creates no row, so the UI's cross-project learnings page
    can read through it (§5, DESIGN §5.5). An agent's `learning_list` is
    unchanged. This amends item 44: these reads are not writes, and these five
    calls are the only reads of that family. *Operator-approved (2026-12-06).*
51. **Dashboard figures (2026-11-03).** Each figure of `dashboard` is defined in
    §8.1 as written there: what it counts, which rows, and over what window. The
    figures are read from one snapshot (item 35), and "now" is the server's time
    at the start of the read. The read takes an injectable clock, so a core test
    can set "now" at the edges of each window. *Operator-approved (2026-12-06).* (core test only: the conformance suite cannot move the clock.)
52. **Directive reaffirm (2026-11-03, D26).** `DirectiveReaffirm` changes only
    `review_by`, in place, of an active directive, and writes a
    `directive_reaffirmations` row in the same transaction. A retired directive
    is `refused`. This amends the M2 statement in §8 that no call changes the
    `review_by` of an active directive. The code, rule and source learning stay.
    On the wire it is `/v1/operator/directive_reaffirm` (DESIGN §5.4). It is a write
    route for an operator key: a viewer key is refused with `read_only`, and an agent key
    with `operator_only`, as the other operator calls are.
    *Operator-approved (2026-12-06).*
53. **The UI's operator name is the key's name (2026-11-03).** An operator call
    made from the web UI passes the signed-in key's name, from `api_keys.name`,
    as the caller's agent. The browser supplies no name. The name is what
    `decided_by`, `ratified_by` and `reaffirmed_by` record (§8). *Operator-approved (2026-12-06).*
54. **Search across projects for the UI (2026-12-05, M5b #260).** For the
    `operator` and `viewer` roles, `search` with `all_projects` set needs no
    project and creates no row, as `learning_list` does under item 50, so the
    web UI's search page (DESIGN §5.5, `/ui/search`) can read through it. An
    agent's `search` is unchanged, and a search without `all_projects` still
    needs a project. *Operator-approved (2026-12-05).*
55. **Suggested decisions on learnings (2026-12-08, #305).** An agent may
    suggest a decision on a proposed learning of its own project with
    `learning_recommend` (§5): accept, reject, defer, or supersede by another
    learning, with a reason and the directives, learnings and tasks it rests on.
    Each suggestion is a new row in `learning_recommendations`, so the history
    is kept; `learning_list` shows the newest. A suggestion never changes the
    status: the operator still decides with `LearningDecide`, and the web UI's
    decide form starts on the newest suggestion with its reason as the note.
    *Pending operator review.*
56. **Deferring a learning (2026-12-08, #305).** `LearningDecide` with status
    `deferred` keeps the learning `proposed` and sets `deferred_until`, by
    default 30 days from today. It is a decision, not a stored status, so the
    learnings table and its CHECK constraint are unchanged. A deferred learning
    is left out of `waiting.proposed_learnings` and of the UI's proposed list
    until its day, and `learning_list` with `deferred` true lists those set
    aside. On its day it is proposed again with nothing more to do. Any other
    decision clears `deferred_until`. *Pending operator review.*
57. **A learning's category (2026-12-08, #305).** `learning_add` takes an
    optional `category`: lowercase letters and digits in words joined by
    hyphens, at most 40 characters, such as `ui-tables`. `learning_list`
    filters by it, and the UI links each category to its list. It groups
    related learnings; it is not a closed list. *Pending operator review.*
58. **No confidence score (2026-12-08, #305).** A learning carries no
    confidence figure. What a suggestion rests on is its `cites`, which the
    operator can open, not a number the agent chose. *Pending operator review.*
59. **Directive proposals (2026-12-08, #306).** An agent drafts a directive
    with `directive_propose` (§5) when two or more learnings, or close lessons
    of different tasks, say one thing. A proposal has the ratify fields, the
    scope it suggests (with `role` for scope `agent`), and its evidence: learning
    ids and task ids of the caller's project, at least one. Proposals are
    listed with `directive_proposal_list` and counted in
    `waiting.proposed_directives`. *Pending operator review.*
60. **Ratifying or declining a proposal (2026-12-08, #306).** The operator
    ratifies a proposal through `DirectiveRatify` with `from_proposal`, sending
    the fields as edited, or declines it with `DirectiveProposalDecline` and a
    required note. Ratifying applies each evidence learning still `proposed` or
    `accepted`, with a decision note naming the directive, and leaves any
    other alone. Declining changes no learning. A proposal is decided once.
    *Pending operator review.*
61. **The length budget (2026-12-08, #306).** A directive should stay within
    800 characters across its six text fields: `task_current` and `recall`
    return up to 12 directives, and 12 × 800 is about 9,600 characters, within
    the 10,000 a client takes from a hook. A proposal reports `length` and
    `budget`, and the web UI's ratify form measures it as the operator edits.
    Past the budget it warns; nothing is refused. *Pending operator review.*
62. **Decision history and re-decisions (2026-12-14, #320).** Every
    `LearningDecide`, a deferral included, appends a row to `learning_decisions`
    in the same transaction as the change to the learning: the status decided
    (`deferred` for a deferral), the note, `superseded_by`, `deferred_until`, who
    and when. Nothing updates or deletes such a row, and the database refuses it.
    Migration 0010 backfills the history of each learning that already had a
    decision on record (`decided_at` set), and every row it writes is marked
    `backfilled`. The table is append-only, so a backfilled row states only what
    the data supports. Before v10 these paths wrote a learning's status or its
    decision columns (`decided_by`, `decided_at`, `decision_note`):

    | Path (versions) | `status` | Decision columns | `superseded_by` | `deferred_until` |
    |---|---|---|---|---|
    | `LearningAdd` (all) | `proposed` | none | none | none |
    | `LearningDecide` (all; any status but `proposed`, from any status) | the status decided | the operator, now, the note | the replacement, or none | none (v8 on) |
    | deferral (v8 on; `proposed` only) | stays `proposed` | the operator, now, the note | unchanged | the day |
    | `DirectiveRatify` with `from_learning` (all; `accepted` only) | `applied` | unchanged: the acceptance | unchanged | unchanged |
    | ratify `from_proposal`, a `proposed` learning (v9) | `applied` | the ratifier, the ratification time, `Applied in <code>, ratified from directive proposal <id>.` | unchanged | none |
    | ratify `from_proposal`, an `accepted` learning (v9) | `applied` | unchanged: the acceptance | unchanged | unchanged |
    | ratify `from_proposal`, any other status (v9) | unchanged | unchanged | unchanged | unchanged |

    So the columns hold the last write that set them, at `decided_at` (T). A
    `proposed` learning with a decision was deferred: one `deferred` row. An
    `accepted`, `rejected`, `retired` or `superseded` learning was decided so by
    `LearningDecide` and nothing changed it after: one row from its columns. An
    `applied` learning is told apart by its directives. (a) It is the
    `source_learning` of a directive ratified at or after T (the earliest is the
    one): that directive needed it accepted, so the write at T was the
    acceptance. Two rows: `accepted`, from its columns, then `applied`, with the
    directive's ratifier and ratification time and the note `Applied in <code>`
    (the decider is empty when the directive records no ratifier). (b) Otherwise,
    take the earliest directive ratified at or after T from a proposal whose
    `evidence_learnings` names it. Ratified at T exactly: the ratification moved
    it from `proposed` and wrote its columns in the same transaction, so its one
    `applied` row from them is a record. Ratified after T: the data fits two
    histories. Either the write at T accepted it and that ratification applied
    it, or the write at T applied it by hand and that ratification, finding it
    applied, left it alone (a proposal may cite an applied learning). The backfill
    writes the first, as two rows that are both marked `inferred`: `accepted`, from
    its columns, then `applied`, from the directive's ratifier and time, with the
    note `Applied in <code>, ratified from directive proposal <id>.`. A directive
    ratified before T is never the one: it says nothing about the decision at T.
    (c) Neither: it was applied through `LearningDecide`, and keeps its one row.
    No other row is `inferred`, and the learning page says of an `inferred` row
    that it may be wrong because the learning may have been applied by hand
    before the directive was ratified. The backfill never claims a decision
    earlier than T: `LearningDecide` overwrote it, and a ratification from a
    proposal overwrote a deferral, so a learning's backfilled history begins at
    T. Times are compared as stored text, which is fixed width, so text order
    is time order. Two separate calls at the same nanosecond would read as one
    ratification. From migration 0010 on,
    `DirectiveRatify` appends an `applied` row in its own transaction: with
    `from_learning`, for the source learning, by the operator, with the note
    `Applied in <code>`; with `from_proposal`, for each learning it moves to
    `applied`, with the note it writes to the learning (`Applied in <code>,
    ratified from directive proposal <id>.`). What it writes to the learning row
    is unchanged. A learning moves between statuses as before (item
    22), and deferring is still only for a `proposed` learning (item 56). New: a
    decision on a learning that is not `proposed` is a re-decision, and needs a
    non-blank `note`, else `invalid`; the first decision needs none. `learning_list`
    with `id` returns the learning with its `history`, oldest first, and `source_of`,
    the codes of the directives it is a source of, either as `source_learning` or as
    evidence of the proposal the directive was ratified from; and with `offset` it
    carries `total` (§1.3, §5). A decision on a source learning never changes the
    directive. The MCP `learning_list` tool takes the new optional `id` and `offset`
    and, for an `id`, returns `history` (each row with `backfilled` and
    `inferred`) and `source_of`; a request without them is answered as before.
    The other MCP tools, the agent calls and the first decision of a proposed
    learning are unchanged. The backfill is checked by a store test, and the
    display of a backfilled row by a core test: the suite cannot make a row from
    before the migration. The operator kept the inferred rows as built, with no
    new status (2026-12-15). *Operator-approved (2026-12-15).*
63. **The `task_browse` fields `query`, `offset` and `total` (2026-12-15, #319).**
    `task_browse` (§8.1) takes two optional fields, `query` and `offset`, and
    always returns `total`. They are additive: a request without them answers as
    before, with `total` added.
    - `query` is split on white space. A task matches when every word appears in
      its title or its goal, as a substring, so a word's start matches. Case is
      ignored for ASCII letters only, and there is no typo tolerance. `%` and `_`
      match themselves. A blank `query` is no filter. A `query` of more than 200
      characters is `invalid`.
    - `offset` is 0 or more: how many tasks to skip, in the order of the list
      (most recently updated first, `id` descending breaking a tie). It is sent
      in place of `cursor` (§1.3), and a request with both is `invalid`. A
      negative `offset` is `invalid`. An `offset` past the end is an empty page,
      not an error. A request with `offset` still gets `next`, as before: the
      cursor of the page's last task.
    - `total` is the number of tasks that match `project`, `status` and `query`,
      counted in the same snapshot as the page. It is returned whatever page the
      request asked for.
    *Operator-approved (2026-12-15).*

Items 64–79 are the token usage design of #325, phase 8a. Each is operator-approved
(2026-12-15). Their store, core and HTTP side is built (M6.5, 8b), and so are the collector (8c) and the UI (8d); the operator's check of the 8d pages is still to do.
They follow item 63. Items 78 and 79 were
added at the sign-off. The conformance cases for
8b will check each of them. DESIGN §3.8 holds the store and the arithmetic, and
DESIGN §9 holds the operator's answers each item depends on.

64. **Only counts leave the machine (2026-12-15, #325).** `usage_report` carries
    a message id, a model name, five token counts, the message's own time, a
    session id and, for a subagent, an agent id and an agent type. It carries no
    transcript text, path, prompt, reply, or tool input or output. The request
    type has no field for them, and an unknown key is `invalid` (item 40). The
    server stores only what the call carries and what it adds itself (the
    project, the harness, the task and step, `recorded_at`, `recorded_by`). The
    harness is the caller's client name (`claude-code`, `opencode`), not the agent's
    name (DESIGN §9 question 7). *Operator-approved (2026-12-15).*
65. **`usage_report` is a batch of 1 to 500, and each record stands alone
    (2026-12-15, #325).** It is an agent call and not an MCP tool (§4). The call
    is `invalid` only when the request as a whole is malformed: bad JSON, an
    unknown key, a field of the wrong JSON type, no records, more than 500, or a
    body over the 1 MiB cap. Nothing is written then. Past that, every record is
    checked on its own. A record that breaks a field rule (§4: a missing or
    over-long or odd text field, a count out of range, a time that is not RFC
    3339) is refused alone, counted in `rejected` and listed in `errors` (up to
    20, each `{index, field, reason}`, no record content). The records that pass
    are written, in one transaction, which is rolled back whole if the database
    fails. This is why one bad line in a transcript cannot stop the lines after
    it from being recorded. The limits on text are in bytes, and a body of 500
    records at the limits is about 1.2 MB, over the cap, so a client sizes its
    batches by encoded bytes as well as by count (DESIGN §4.1 keeps each under
    512 KiB). A viewer key is refused with `read_only` before the body is read,
    as for every write (item 44). *Operator-approved (2026-12-15).*
66. **A message id is reported once, however often it is sent (2026-12-15,
    #325).** The key is the message id alone: it is unique over every project and
    every session. A report of an id the store already holds makes no new row.
    Sending the same call twice gives `accepted` 0 the second time. An id that
    appears twice in one call is handled in the order given, as if sent in two
    calls. This makes the collector's retry safe: it re-sends a batch whenever it
    is not sure the server received it. A copy of an id under a new session (a
    resumed or forked session) is the same id, so it is never counted twice; phase 8c
    checks that against a real resumed session before it relies on this (DESIGN §9
    question 11). *Operator-approved (2026-12-15).*
67. **A larger output replaces the counts, and attribution stays (2026-12-15,
    #325).** When a record repeats a held id of the caller's project and its
    `output_tokens` is larger than the held row's, the row's five counts are all
    replaced by the record's, and the call counts it `updated`. When the output is
    equal or smaller, nothing changes and the call counts it `ignored`, so the
    earlier one wins a tie. A held id of another project is always `ignored`,
    whatever its counts (item 77); one project never changes another's counts. This
    is the reader's rule for a reply written as it streamed (TOKENS-SPIKE.md,
    section 4). The row's task, step, model, session, agent id, agent type,
    harness, `occurred_at`, `recorded_at`, `recorded_by` and `price_id` never change.
    *Operator-approved (2026-12-15).*
68. **The server attributes usage when the report arrives (2026-12-15, #325).**
    A new row gets the task and step as they are at that moment, in the same
    transaction. The task is the project's active task, as `task_current` finds it:
    the one started last when parallel tasks are on. The step is that task's
    `active` step, the one started last if there are several. A `pending` step is
    not current here. The record names neither. Nothing attributes a row again
    later, so a message reported after its step was finished stays with the task
    alone or with the step then active (the fifth hook registration, on
    `PreToolUse` for `step_update` and `task_close`, narrows this: DESIGN §9
    question 8). The session and the agent of the report are not used to pick the
    task. That is a known limit, accepted by the operator for v1: with parallel
    tasks on, two sessions at once send their usage to the task started last, so
    the other task reads too low (DESIGN §9 question 10; revisit if parallel
    tasks are common). *Operator-approved (2026-12-15).*
69. **Usage with no active task is kept, unattributed (2026-12-15, #325).** With
    no active task, a new row has no `task_id` and no `step_id`. With an active
    task and no active step, it has the task and no step. Summaries show these as
    rows with no `task_id` or no `step_id` (§8.1). Dropping such rows, or holding
    them for the next task, was the operator's choice: they are kept (DESIGN §9
    question 4). *Operator-approved (2026-12-15).*
70. **A subagent's usage counts toward the step it ran under (2026-12-15,
    #325).** A record with an `agent_id` is attributed as any other record is:
    to the active task and step. The row keeps `agent_id` and `agent_type`, and
    `usage_summary` groups by `agent_type`, so a step's cost can be shown split by
    agent type. It rolls up to the parent's active step (DESIGN §9 question 3).
    *Operator-approved (2026-12-15).*
71. **`occurred_at` is the one time a client sets (2026-12-15, #325).** §1.3 says
    no request carries a time. A usage record does: the message's own time, copied
    from the transcript, as an RFC 3339 time. Core stores it in UTC, in the stored
    form of `store/codec.go`. It decides only which day a message is grouped
    under; it no longer picks a price (item 78). It does not decide the task or step, and it
    does not set `recorded_at`, which is the server's time. A time that does not
    parse is a rejected record (item 65), not an invalid call. A time far in the future is not refused, since a client's
    clock may be wrong and one such record must not block the rest. *Operator-approved
    (2026-12-15).*
72. **Prices are exact, append-only and the operator's (2026-12-15, #325).**
    `ModelPriceSet` appends a row and nothing changes or deletes one; the database
    refuses both. Each price is stored as an integer count of nano-dollars for one
    token, from decimal text of US dollars for a million tokens with at most three
    decimal places (§8). Two rows for one model and one day are both kept, and the
    later one wins for a lock made after it (item 78). An `effective_from` after
    today (UTC) is `invalid` in v1, so every row is in force when it is added
    (operator-approved 2026-12-15, after #332). Two consequences follow. Usage
    reported on a vendor's price-change day, before the new row is entered, keeps
    the old price for good, since a lock or `price_id` never changes (item 78).
    Dates are UTC days, so an operator ahead of UTC cannot enter their local date
    just after midnight, and must wait for the UTC day. For a model that already
    has a price row, an `effective_from` earlier than that model's latest
    `effective_from` is `invalid` too, with the fixed reason "effective_from must
    not be earlier than the latest price date for this model" (operator-approved
    2026-12-15, after #332). A model with no price row may take any past day,
    since that is how earlier unpriced usage is priced. A day equal to the latest
    is allowed (the same-day rule above). Every call needs the
    operator's name (item 20), recorded as
    `set_by`. USD only; model names match exactly (DESIGN §9 question 2).
    *Operator-approved (2026-12-15).*
73. **Cost is computed when read from the task's locked price, and never stored
    (2026-12-15, #325).** For a message of a task, the price is the task's locked
    price for the message's exact model name (item 78). For a message with no
    task, it is the price its own `price_id` names. No price is chosen by
    `occurred_at` or by the day of the read. Cost is the sum of each count times its
    price. The
    5 minute and 1 hour cache-write counts are priced by their own prices, and
    the total of cache writes is not priced on top. `usage_summary` returns it
    exact, in nano-dollars written as US dollars with nine decimal places. One
    message's cost fits `int64`, but a sum of many at the limits does not, and
    SQLite's `SUM` raises "integer overflow" rather than wrap. So a read sums the
    five counts in SQL for each group, model and locked price, and the store
    multiplies and adds the products in Go with `math/big`: no cost is ever
    summed in SQL, and an overflow cannot break a read or give a wrong figure
    (DESIGN §3.8). If a count sum itself ever overflowed, which needs about 9
    billion messages at the limit, the read answers `internal`. A new
    price row never changes the cost of a task that has already locked that model.
    *Operator-approved (2026-12-15).*
74. **A model with no locked price shows no cost (2026-12-15, #325).** A message whose
    model has no locked price (its task has no lock for the model, or, with no
    task, its row has no `price_id`) is counted in `unpriced_messages` and adds nothing
    to `cost`. A group with no priced message has no `cost` field, so it is never
    shown as zero, and the UI says "no price". `model_price_list` names the models
    that have such messages. The unpriced model is locked, and its no-task rows
    priced, when a price for it is added (item 78). Model names match exactly (DESIGN §9 question 2).
    *Operator-approved (2026-12-15).*
75. **The usage reads are UI reads (2026-12-15, #325).** `model_price_list` and
    `usage_summary` (§8.1) have the role rule of item 50: an operator or a viewer
    may make them and an agent key is refused with `operator_only`. They take no
    project, create no project row, and read one snapshot (item 35). Neither is an
    MCP tool, and no agent read of usage exists in v1. The family of UI reads is
    seven calls, not five. A viewer sees cost as an operator does (DESIGN §9
    question 6). *Operator-approved (2026-12-15).*
76. **`usage_summary` groups and filters as §8.1 says (2026-12-15, #325).** Up to
    three keys from `task`, `step`, `model`, `harness`, `agent_type` and `day`, in
    the order given, none repeated, `["model"]` by default. Filters are `project`,
    `task_id` and a day range `from` to `to`, both inclusive, by the UTC day of
    `occurred_at`. It pages by number alone: `limit` and `offset`, no `cursor`,
    and `total` always present. That departs from §1.3, which lets a paged call
    take a `cursor`, and from §8.1, which gives every paged read `limit` and
    `cursor`; both now name this exception. `totals` cover every match.
    *Operator-approved (2026-12-15).*
77. **An agent reports only for its own project (2026-12-15, #325).** The record
    has no project: a new row's project is the caller's, and its task and step come
    from that project. The task must be in the caller's project and the step must
    belong to that task (a trigger refuses any other pairing; DESIGN §3.8 says the
    same). A record whose message id is held by another project is counted
    `ignored`. It is not moved, and the answer does not say whose it was. `ignored`
    against `accepted` does reveal that the id exists somewhere, in this project or
    another: it shows existence and never the owner. *Operator-approved (2026-12-15).*
78. **A task's price for a model is locked, and never changes (2026-12-15, #325;
    the operator's requirement).** The operator asked that pricing be locked per task,
    so a later change of pricing, or a new model, never changes a price already
    used. The operator's requirement is the rule that a lock never changes and that
    prices never apply retroactively. The moment of the lock, the handling of an
    unpriced model, the per-row `price_id` for usage with no task and the absence
    of a re-lock are the shape the orchestrator proposed to the operator on
    2026-12-15, open to change by the operator.
    The table and its columns are the design's choice (DESIGN §3.8). The refusal of
    a future `effective_from`, and of a backdated row older than the model's latest
    (item 72), are operator-approved (2026-12-15, after #332).
    - The server makes a lock for a task and a model the first time usage of that
      model is attributed to the task, in the same transaction as the row. Where
      the model has prices, the lock is to the price in force at report time: the
      latest price row of the model with `effective_from` on or before the UTC day
      of the server's time, the highest id when two share a day. A lock has the
      task, the model, the price row, `locked_at` and `locked_by`, and there is one
      for each task and model. The unique (task, model) and the store's immediate
      write lock make that one lock under racing reports: the second report finds
      the lock and uses it (a test in 8b).
    - A model with no price has no lock, and shows "no price" (item 74). The lock
      is made when `ModelPriceSet` adds a price row for that model, in the same
      transaction, for every task that has usage of the model and no lock for it,
      and the same row is set as the `price_id` of every usage row of that model
      that has no task and no `price_id`. The lock takes the row just added, even
      if its `effective_from` is in the past: a model with no price row may take
      any past day, and a model that has one may not go earlier than its latest
      row (item 72). A future `effective_from` is refused (item 72), so every row is
      in force when it is added and no lock waits for a day to come.
    - A lock is never updated or deleted, and the database refuses both. A task's
      cost for a model always uses its locked price, whatever price rows are
      added later. Price rows stay append-only (item 72).
    - Usage with no task locks per row. The row stores the `price_id` in force when
      it was first recorded, or, if the model had no price, the row added for its
      model afterwards (above). Once set it never changes.
    - **No re-lock in v1.** A wrong price is corrected by adding a new price row.
      It affects only tasks and rows that lock after it. A task that locked to the
      wrong price keeps it. This is a stated limit.
    - `occurred_at` is used only for the day a message is grouped under.
    *Operator-approved (2026-12-15).*
79. **The collector writes as `usage-collector` when no agent name is set
    (2026-12-15, #325).** §1.1 says a write never falls back to a default agent
    name. The plugin's usage collector is a hook, not an agent, and it must work
    with no setup. When `CAIRNBOOK_AGENT` is set and valid, `usage_report` uses it.
    When it is not, the collector sends the reserved name `usage-collector`. This is
    the one named exception to §1.1, and it covers `usage_report` from the
    collector only. `usage-collector` is reserved: any other write that names it as the
    agent is `invalid`. It is stored in `recorded_by`. The server's
    no-guess rule is otherwise unchanged. *Operator-approved (2026-12-15).*
    *Note, 2026-12-22 (proposed; not built):* PLAN D47 proposes a
    second named exception, `ai-review` (item 96), so "the one named exception" above would
    read two. The text of this item stays as written. *Dated note, 2026-12-24: D47 was adopted
    by the operator as written, and item 96 was adopted the same day. The reserved name is built
    (M6.8 item 6, cut a): `ai-review` is refused as the agent of every write, `usage_report`
    included, in any case. The collector's exception is unchanged.*

Items 80 to 92 are M6.6 Accounts (D44, issue #330), phase A. The design is DESIGN §5.6 and §8. The operator's
answers are PLAN §3, Accounts milestone. Every item is *Approved by the operator on 2026-12-15 (M6.6 phase A).*
**Status after phase B (#341):** the store, core and server-command parts of items 80 to 91 are built and tested in
`internal/core`, `internal/store`, `internal/server` and `cmd/cairnbook`; the items' *not built* labels below are kept
as written and read as: not built for the UI and the HTTP form, which phases C and D add. (As of 2026-12-22 these labels read built; see the phase-E paragraph.) None is checked by a
conformance case, because none of the calls is a `core.Service` call; the server commands of item 90 are checked by CLI
tests (`cmd/cairnbook/user_test.go`, `key_test.go`). Each item says what its case will check.
**Status after phase C (#342):** password sign-in is on in the real server. The web UI has the sign-in page (the password
form and the key form, which posts to its own route), `GET /ui/account`, `POST /ui/account/password` (normal and forced),
and `POST /ui/account/keys` and `POST /ui/account/keys/{id}/revoke` for a user's own keys, so the UI and HTTP parts of
items 80 to 86 and 89 that concern a person's own account are built and tested in `internal/server`. `KeySignIn` (item 82)
is built and writes `signin.key_success`.
**Status after phase D:** the admin calls of item 81 are built and tested in `internal/core` (`UserList`, `KeyListAll`,
`KeyRevokeAny`, `KeyReassign` and `AccountEventList` in this phase; the user calls `UserCreate`, `UserDisable`,
`UserEnable`, `UserRoleSet` and `UserPasswordReset` in phase B), and the `/ui/admin` pages of items 80, 81, 86, 87, 88
and 89 are built and tested in `internal/ui` and `internal/server`. None is a `Service` call or has a `/v1/` route: the
UI reaches them through `core.AdminAccounts`. The *not built* labels of these items now read: built, except where an
item names a part that belongs to phase E (the upgrade, item 91).
**Status after phase E (#351) and the correction of 2026-12-22:** every *not built* label of items 80 to 90 and 92, and the
ones in §1.1 and §1.2, now reads built, as each item's marking says. The check is by the tests named in the phase notes
above; they passed in a full `go test -count=1 ./...` run of the repository on 2026-12-22. They
are in `internal/core` (`signin_flow_test.go`, `signin_race_test.go`, `signin_throttle_test.go`,
`account_*_test.go`), `internal/auth` (`session_test.go`, `password_test.go`, `onetime_test.go`:
`TestOneTimePasswordShape`, `TestOneTimePasswordIsFlat`), `internal/store` (`accounts_test.go`,
`account_admin_test.go`), `internal/ui`, `internal/server` and `cmd/cairnbook` (`user_test.go`, `key_test.go`,
`key_add_test.go`, `upgrade_test.go`). Item 92 states limits, and
the behaviour it describes is built.

Two operator decisions of 2026-12-19, taken in phase B: **key names and usernames compare case-folded on every path**,
`key add` included, so a key and a user, or two keys, that differ only in case clash (items 80 and 86); and **a refused
normal password change writes a `signin.failure` row** (outcome `wrong`, `via` `password_change`, the user as actor and
target) through the shared failure budget, except on a locked, held or missing account (which writes no row and moves no
counter), while **a refused forced change is silent**
(items 85 and 89; DESIGN §5.6.8).

80. **Users and roles.** *Approved by the operator on 2026-12-15 (M6.6 phase A); built (M6.6 phases B to D).* A user has a username, one role
    (`admin`, `operator` or `viewer`) and an enabled or disabled state. A username is 3 to 32 ASCII letters, digits,
    dots, hyphens or underscores, starting with a letter or digit, compared case-folded; `Ana` and `ana` collide; it
    may not be `usage-collector` or `ai-review` (item 96) and may not equal a key name, and a key name may not equal a username. `admin` holds
    every operator power (a call that requires `operator` admits `admin`). A user is disabled, never deleted. A key
    scope is still `agent`, `operator` or `viewer`; no key is `admin`. Checked by: names that collide, a name equal to a
    key name, a reserved name, an admin passing an `operator_only` call, a key of each scope never resolving to
    `admin` (DESIGN §5.6.1).
81. **Admin actions need a password session (rule 13).** *Approved by the operator on 2026-12-15 (M6.6 phase A); built (M6.6 phases B to D).*
    The admin actions are `UserCreate`, `UserDisable`, `UserEnable`, `UserRoleSet`, `UserPasswordReset`, `UserList`,
    `KeyListAll`, `KeyRevokeAny`, `KeyReassign` and `AccountEventList`, and, from M6.7 item 3 (items 104 and 107),
    `RedactFind`, `RedactApply`, `RedactCheckpoint`, `ProjectAdminList`, `ProjectArchive` and `ProjectUnarchive`, and,
    from M6.8 item 1 (item 93), `AddonList`, `AddonSet` and `AddonSettingsSet`.
    The own-account actions are `PasswordChange`,
    `OwnKeyCreate`, `OwnKeyList` and `OwnKeyRevoke`. All are `core.Service` calls with no `/v1/` route. A call from a
    caller that signed in with a key, of any scope, is `session_required`, an owner who is an admin included. A
    password session that is not an admin's is `admin_only` on an admin action. Both checks come before every other
    check (§1.2). Checked by: a table that runs every call of both lists as a key of each scope, a key session of each
    scope, an operator, a viewer and an admin session; and the same for each `/ui/admin` and `/ui/account` route
    (DESIGN §5.6.8).
82. **The signed-in forms.** *Approved by the operator on 2026-12-15 (M6.6 phase A); built (M6.6 phases B to D).* `UserSignIn(username, password,
    remote address)` returns the user and a session, or one error: kind `unauthenticated`, message "The username or
    password was not accepted.", for an unknown, malformed, disabled, locked, held or wrong-password sign-in alike, and for an
    expired or used one-time password; it takes the same time to within noise because every outcome runs one argon2id
    verification at the current cost or more (against a dummy hash when there is no usable account or the one-time password
    has expired or been used, which "verifies no more", and a verification
    against a stale hash, one with lower parameters than the current ones, is followed by a dummy hash at the current
    parameters, so no failure costs less than the current cost). It never says which. `UserSignIn` is the one call
    core answers with kind `unauthenticated` (§1.2). **A session is made only if, inside the session transaction
    (`BEGIN IMMEDIATE`), the user row is read again and still has the hash that was verified (the stored hash
    string equals the verified one), the user is enabled, the user is not locked, the user is not held, and, for a
    one-time password, the
    conditional update of item 87, which carries the same hash condition, changes exactly one row; otherwise no
    session is made, nothing is consumed, and the answer is the one error. A refusal there does not add to the count of
    failures in a row (item 85): its verification passed.** The verification before that
    transaction decides nothing alone. An over-throttle sign-in
    is a separate `429` answer of the wire and UI forms, before any hashing. `KeySignIn(key)` is the transition path for an
    `operator` or `viewer` key and makes a key session; **every refused key, a malformed one included,** is kind
    `refused`, with the messages of DESIGN §5.5 (§1.2). Both end the session the browser already held and make a new
    token. A refusal at the session transaction writes its failure in a **separate transaction** after the first is
    rolled back, and the in-memory throttle slot is released only after a commit. Checked by: the three failures'
    answers equal, a hash run for each, a stale hash re-hashed after a good
    sign-in, a new token on each sign-in, **and the reset race, through one test hook called after the first decision
    and before the session transaction (a no-op in the server): an admin reset, a password change, a disable, or a
    write of `locked_until` or `held_at` that commits in the hook gives that sign-in no session, for a normal password and for a
    one-time one, and leaves a new one-time password unconsumed**, and a refusal there still writes its failure row
    (DESIGN §5.6.4).
83. **Passwords.** *Approved by the operator on 2026-12-15 (M6.6 phase A); built (M6.6 phases B to D).* A password is at least 12 Unicode code
    points and at most 128 bytes of UTF-8, is not the username (case-folded), is not trimmed or normalised, and is
    not checked against any list of breached passwords. A break of the rule is `invalid`, with the fixed reason
    ("at least 12 characters", "at most 128 bytes", "not the username"), and nothing is hashed. It is stored as an
    argon2id hash: 19456 KiB, 2 passes, 1 lane, 16-byte salt, 32-byte tag, with the parameters in columns beside it. At most
    `min(4, CPUs)` hashes run at once and at most 32 wait, at most 4 of them for any one gate (DESIGN §5.6.2,
    §5.6.6). **One lock order: the account's gate, then a hash slot, then the database write transaction; a gate or a
    slot is never taken inside a transaction, and every hash (a verification, a re-hash, a password change's new hash, a
    reset's or a create's one-time password) is computed before the transaction that stores it opens.** Checked by: the length edges, a creation by
    each path (first admin command, admin create, reset) that finds no account with an empty password, the username
    or a short fixed list of common defaults.
84. **Sessions.** *Approved by the operator on 2026-12-15 (M6.6 phase A); built (M6.6 phases B to D).* A user session lives 12 hours absolute and
    2 hours idle, and ends at once, with its row deleted in the same transaction, on a password change (all but the
    rotated one), a reset, a disable and a role change; a key session ends when its key is revoked, its owner disabled,
    or its scope is no longer `operator` or `viewer`. The role of a user session is read from the user each request.
    A session in the forced-change state (item 87) reaches only the password change. Checked by a fake clock for the
    lifetimes and a test for each ending (DESIGN §5.6.5).
85. **Lockout.** *Approved by the operator on 2026-12-15 (M6.6 phase A); built (M6.6 phases B to D).* From the 5th consecutive failure an
    account is locked for 30 s, 1, 2, 4 and 8 minutes for the 6th to 9th, and 15 minutes for the 10th and after. A
    failure while locked is refused without checking the password and does not move the count or the end. A good
    sign-in, and 24 hours without a failure, set the count to 0. A wrong current password on `PasswordChange` counts. The
    count moves for every failure of an account that is neither locked nor held, a disabled account's included.
    **Attempts on one name run one at a time (a gate, in memory, one of a fixed 1 024 selected by a keyed hash of the
    folded typed name, whether or not an account has that name, taken before the account's row is read and given back
    after the outcome is committed; at most 4 wait for one gate, and the next is `503`), so each reads the lock the one
    before it wrote; exactly one attempt passes a lock's expiry.** At most 20
    failed sign-ins for one address in 15 minutes, an attempt counted when it is checked, before hashing, and released
    on success; an IPv6 address counts by its /64, and by its /48 once 8 of that /48's /64s hold live entries; when the
    table of 10 000 addresses is full of live entries a new address, the owner's included, is refused `429` with no
    password checked, and none is evicted (about 11 requests a second from 10 000 addresses keep it full; one /48
    cannot alone; a restart does not end it); later attempts are throttled before hashing. **The lock and the hold are
    two different things.** The **lock** above is time-based and ends by itself; there is **no way to stop an attacker
    who knows a username from keeping the account locked**: one request every 15 minutes relocks it, one address can do
    so for about 20 accounts, and the owner's correct password is refused meanwhile, **whatever the client's address
    (there is no pass for an address with no recent failures, in any form; operator answer to question 7, 2026-12-15)**.
    **The hold** (operator's choice of option B for question 8, 2026-12-15, which amends answer 6, "never a permanent
    lock", for this case; NIST SP 800-63B-4 §3.2.2): after **100 failed password attempts in a row** on an account
    (`run_failed_count`: failed real verifications, a wrong password or a wrong current password on `PasswordChange`; not a
    refusal made without checking the password (an unknown name, a bad shape, a disabled, locked or held account, an
    expired or used one-time password), and not a refusal at the session transaction of item 82) the account
    is put on hold (`held_at`), and a `lockout.hold` event is written. A good sign-in sets the count to 0; **time
    never does**. **A hold is lifted only by a password reset**, from the admin page (`UserPasswordReset`) or with
    `cairnbook user reset-password`, which sets a new one-time password (item 87), clears `held_at` and every lockout
    counter in the same transaction. **`user unlock` and the passing of time do not lift a hold**; `unlock` clears only
    the timed lock. A held account's answer is the one error of item 82, without checking the password and in the
    time of any failure, and a failure while held moves no counter. An attacker can force a hold (about 23 hours of one
    request every 15 minutes) and the owner stays refused after it has gone until a reset. A locked
    account's answer is the one error of item 82. The recovery that works during an attack is `user add --admin` under a
    username nobody knows yet (DESIGN §5.6.6). Checked with a
    fake clock, including requests sent at the same moment from one address, requests for one account sent
    together at a lock's expiry (one real guess), an IPv6 /64, a /48 with nine /64s, and a full table (DESIGN §5.6.6);
    and for the hold: the 100th failure in a row holds the account and a correct password is then refused until a
    password reset (not `unlock`, not time); 99 failures, a good sign-in and 99 more do not hold it; 24 hours without
    a failure clears the lock's count and not the count in a row; `reset-password` and the page's reset lift the hold
    and `unlock` does not; a held account answers byte for byte and in time as a wrong password; a refusal without
    a verification (a lock, a hold, an unknown name, a refusal at the session transaction) does not move the count; a
    lock's behaviour does not depend on the client's address having no failures.
86. **Key ownership and the creation matrix.** *Approved by the operator on 2026-12-15 (M6.6 phase A); built (M6.6 phases B to D).* Every key has
    an owner once a user exists. A user makes keys for themselves only. Allowed scopes by owner role: `admin` and
    `operator`, `agent`, `operator` and `viewer`; `viewer`, `viewer` only; anything else is `refused`. The stored name is
    `<username>-<label>` (a label is 1 to 31 letters, digits, dots, hyphens or underscores), unique for good, and a
    user holds at most 25 active keys. A key is shown once, in the answer that makes it. `KeyReassign` moves a key to
    another owner and applies the matrix to the new owner's role. A move ends the key's open UI sessions in the same
    transaction (the key's value does not change, so the previous holder can still call with it and can sign in to the
    UI again with it), and is refused for a revoked key and for a new owner who already holds 25 active keys. A disable revokes all of the owner's keys; a role
    change revokes the keys the new role does not allow; a key whose owner is disabled is refused at its call. Checked by
    each role and scope, the name rules, the cap, a reassign that breaks the matrix, and a call with a key after its
    owner is disabled (DESIGN §5.6.3).
87. **Reset and the one-time password.** *Approved by the operator on 2026-12-15 (M6.6 phase A); built (M6.6 phases B to D).* `UserPasswordReset`
    (and a user made by an admin) generates a one-time password of 20 characters from the 31 symbols
    `23456789ABCDEFGHJKMNPQRSTUVWXYZ` (about 99 bits, uniform by rejection sampling of `crypto/rand` bytes) and returns it once,
    in that answer, to the admin, in groups of five. It is stored only as an argon2id hash of its canonical form, the
    20 upper-case symbols with no hyphens. For this value only, the typed sign-in value is upper-cased and
    its spaces and hyphens removed before it is verified. It is valid for 24 hours and for one sign-in, consumed by
    `UPDATE users SET temp_consumed_at = ? WHERE id = ? AND password_hash = ? AND temp_consumed_at IS NULL AND
    temp_expires_at > ?` (the hash is the one verified) in the same transaction as the
    session, and the sign-in goes on only if exactly one row changed: this update is one of the conditions
    that decide the session (item 82), and nothing is decided before that transaction. It sets `must_change`, clears the lockout counters and lifts a hold (item 85),
    ends the user's sessions and revokes no key. The sign-in with it opens a session that can only set a new password,
    asking for no current one; a second sign-in with it, or one after 24 hours, is refused with the error of item 82. An
    admin cannot reset their own password with the call; the server command can reset anyone. Checked by one sign-in
    that works and a second that does not, an expiry with a fake clock, a session that reaches nothing but the
    change, the alphabet and length (31 symbols, none of `0 O 1 I L`) and a flat distribution over many draws, the
    same value typed in lower case, with spaces or with hyphens, **a race: two sign-ins with the same one-time
    password at the same moment give exactly one session and one refusal**, and **a second race: an admin reset that
    commits after a sign-in with the old one-time password has been verified and before its session transaction gives
    that sign-in no session and leaves the new one-time password unconsumed, so the new one signs in once** (DESIGN
    §5.6.7).
88. **The last admin.** *Approved by the operator on 2026-12-15 (M6.6 phase A); built (M6.6 phases B to D).* `UserDisable` and `UserRoleSet` are
    `refused` when they would leave no enabled admin, counted in the same `BEGIN IMMEDIATE` transaction as the write, so two
    at once cannot both pass. Checked, including a race of two demotions (DESIGN §5.6.8).
89. **Audit events.** *Approved by the operator on 2026-12-15 (M6.6 phase A); built (M6.6 phases B to D).* Every admin action, a password sign-in
    success and failure (a failure during a lock or a hold included, with outcome `locked` or `held`), a key sign-in, a lockout (`lockout.start`) and a hold (`lockout.hold`), a password
    change, a user's own key create and revoke, and a server command's key create (`key add`) and revoke (`key revoke`,
    actor `server`) writes one
    row to the append-only `account_events`, in the transaction of its cause (a failure's row in the failure's own
    transaction with its counter, a refusal at the session transaction included), with the actor, the key's id for a call
    made with a key (the actor then being the key's owner), the target, the client address and a small detail that never
    holds a password, key, hash or typed username. An unknown name's failure event names nobody. The database
    refuses to change or delete a row. `AccountEventList` reads them, admin only, paged by number. The actions are the
    table of DESIGN §5.6.9. Failure rows have two budgets: at most 30 `signin.failure` rows a minute for failures
    against existing accounts and 10 for unknown names; the rest are counted and one `signin.failures_suppressed` row
    for each kind that overflowed records the count, and, for existing accounts, the count for each target (the
    largest 20; a target outside them, which can hold 1 to 4 failures and so is not locked, is counted only in the rest).
    Checked by one case for each action, by a flood of unknown names that leaves the budget for existing
    accounts whole, and by a flood of failures that writes no more than the bounds.
90. **Server commands.** *Approved by the operator on 2026-12-15 (M6.6 phase A); built (M6.6 phase B).* `cairnbook user add [--admin]
    [--role operator|viewer] [--generate|--password-stdin] <username>`, `user list`, `user unlock <username>`,
    `user reset-password <username>`, and `key add --owner <username>` (with `key list` showing the owner). `user unlock`
    clears the timed lock only, and `user reset-password` also lifts a hold (item 85); `user list` shows a held account. They act on the
    database named by `--db` and are not reachable over the network. A password is never a flag or an argument. The
    only password any prints is a one-time one, once on standard output, with a warning on standard error. No error repeats
    an argument. `key add` without `--owner` is refused once a user exists. Each writes its event with the actor
    `server`, `key add` and `key revoke` as `key.create` and `key.revoke` (item 89). Exit codes follow DESIGN §5.2.2. Checked by CLI tests (DESIGN §5.6.11).
    *Built in phase B (#341):* the commands and their tests are in `cmd/cairnbook/user.go`, `key.go` and
    `user_test.go`. `user add` reads one line piped in with `--password-stdin` (an empty line is refused) or makes a
    one-time password with `--generate`. A terminal is refused for `--password-stdin`, so a password is never typed
    and shown (operator decision, 2026-12-19; DESIGN §5.6.11, As built). A refused name or password creates no database.
91. **Existing keys at the upgrade.** *Approved by the operator on 2026-12-15 (M6.6 phase A); built and merged (#351, 2026-12-22); the check on a copy of a real database was not run, by operator decision, 2026-12-22.* The migration changes no
    key and ends every UI session. `cairnbook user add --admin` assigns every key with no owner, revoked ones too, to
    the new admin in the same transaction, and writes one `keys.claim` event with the count; afterwards no key has an
    empty owner, and an agent key from a `client.env` made before the upgrade still works. Checked on a copy of a real
    database, and rolled back from the backup (DESIGN §5.6.11; PLAN §3, phase E).
92. **Stated limits of v1.** *Approved by the operator on 2026-12-15 (M6.6 phase A); stands as written; the behaviour it describes is built (items 82, 85 and 89).* No second factor (TOTP, SSO and
    OIDC come later, operator answer 9), no breached-password check, no email, no self-registration, no user deletion, no
    password expiry. A known username can be kept locked for as long as an attacker likes, with one request every 15
    minutes, and the owner's correct password is refused meanwhile, from any address (item 85; DESIGN §5.6.6, question 7,
    answered NO). The total of guesses against one account is limited to 100 in a row by a hold (NIST SP 800-63B-4
    §3.2.2; the operator chose option B of question 8 on 2026-12-15, which amends answer 6); the cost is that an
    attacker can force a hold, about 23 hours of one request every 15 minutes, and only a password reset lifts it,
    from the admin page or with `cairnbook user reset-password`, never `unlock` or time. The table of addresses can be
    kept full by about 11 requests a second from 10 000 addresses, and a full table refuses every new address, the
    owner's included, until the source is blocked; a restart does not end it. Attempts on one name run one at a time,
    so a busy name makes the owner wait; at most 4 wait for one gate and the next is `503`, which takes 20 requests a
    second (900 IPv4 addresses) to cause for one name, and a full queue of 32 answers `503` to everyone, which takes
    about c × 20 a second (c × 900 addresses, c = min(4, CPUs): 900 on one CPU, 3 600 at four or more), the cost of saturating hashing with or without the gate (DESIGN §5.6.13). A stale hash
    that fails takes one stale verification longer than an unknown name. Failure rows beyond their budgets (30 a
    minute against existing accounts, 10 for unknown names) are counted, not written, so an attack over many accounts
    can hide the exact rows of one, which the summary row's per-target counts and `lockout.start` still show. API-key sign-in stays until M8 (answer 1), then its route is removed. The journal and other
    tables keep the name a call claims; only `account_events` names the person (DESIGN §5.6.13, question 2).

Items 93 to 107 were proposed 2026-12-22. They come from PLAN D47 to D53 and the milestones M6.6b to M9,
and DESIGN §8.1 and §10. Each is the rule a conformance case, or a core, store or CLI test, would check once it is built.
**Items 100 to 107 were adopted 2026-12-23**, when the operator adopted PLAN D50, D51 and D53 as written; items 100 to 102
are built (PR #364, M6.7 item 1), item 103 is built (PR #366, M6.7 item 2), and items 104 to 107 are built (PR #371, issue #370, M6.7 item 3, merged 2026-12-24). Item 108 was proposed 2026-12-23, adopted by the operator 2026-12-24 and is built (PR #372, M6.7 items 4 and 5).
**Items 93 to 98 were adopted 2026-12-24**, when the operator adopted PLAN D47, D48 and D49 and the wording of these six items as written; item 93 is built (PR #375, M6.8 item 1), the reservation of item 96 is built (M6.8 item 6, cut a), item 94 is built (the scheduler half in PR #385, the check before each outbound call in PR #408, merged 2026-12-31), item 97's validation is built (PR #395), item 98 is built in part (PR #404, merged: the ticks, the kept tick and the `addon.settings` audit row; PR #408, merged 2026-12-31: the skip of a project that is off and the run check; not the per-project record of the notice), and item 95 is built for the learning suggestions (PR #408; the directive proposals, cut (e), are not). They come from D47 (items 94 to 97), D48 (item 98) and D49 (items 93 and 94).
**Item 99 is superseded by item 108** (the operator's decision of 2026-12-24): it came from PLAN D50 and M6.7 item 4, not from D47 to D49, and item 108 is the readiness rule as adopted and built.
Item 95 is marked as built for the learning suggestions (PR #408; the directive proposals are not built), and item 98 as built in part, with what is built named in each; items 94 and 97 are marked as built. The amendments they call for are not written yet and land with the items that build them. The amendments item 96 calls for were made when its reservation was built: §1.1, Agent and item 79 carry a dated note, and item 80 names `ai-review`. Item 81 (its closed list of admin actions) was widened by item 93 (built, PR #375) and by item 104,
which is adopted and built; and the `project_list` read (its own section, "`project_list` — read") stops returning an archived project (item 107, adopted). The amendments that items 93, 104 and 107 call for were made when they were built.
One thing is left open on purpose, so no item states it: what PostgreSQL must pass (M9: the same suite, so no new item
yet). Questions 12 and 13 were answered on 2026-12-23 and are in items 105 and 106. Question 14 (redact covers
`reviews.summary`), the wording of item 105 and the rules for an archived project were decided by the operator on 2026-12-24
and are in items 105, 106 and 107. The rule of M6.6b that no page scrolls sideways is a rendering rule and is not in this file; CONTRACT states no
rendering rule today, so it is proposed in `docs/WEB-UI-DESIGN.md`.

93. **Add-on routes need an admin password session.** *Adopted 2026-12-24; built in PR #375 (M6.8 item 1). See PLAN D49.*
    Every add-on call and route, to see or to change an add-on or its settings, is an admin action in the sense of item 81.
    A call from a caller that signed in with a key, of any scope, an admin's key included, is `session_required`; a
    password session that is not an admin's is `admin_only`; both checks come before every other check (§1.2). Checked by
    the table of item 81 run over every add-on call and route.
    Built as three `core` calls, `AddonList`, `AddonSet` and `AddonSettingsSet`, with no `/v1/` route, and four `/ui/admin`
    routes (`GET /ui/admin/addons` and `POST` of `/ui/admin/addons/{key}/enable`, `/disable` and `/settings`). Each call
    reads the caller again inside its transaction before it checks the add-on's key, the `CAIRNBOOK_ADDONS=off` refusal
    or any value, so a user demoted since the session was read gets `admin_only` whatever else is wrong with the call.
    Each change writes an `account_events` row (`addon.enable`, `addon.disable` or `addon.settings`) that names the
    add-on and, for a settings change, the names of the settings that changed, and never a setting's value.
    *Amended 2026-12-28 in PR #394 (merged 2026-12-29):* the three provider-key calls of PLAN M6.8 item 3, `AddonKeySet`, `AddonKeyClear` and `AddonKeyStatus` (DESIGN §8.1),
    are add-on calls in this sense and are in the same table of item 81; their audit actions are `addon.key_set` and
    `addon.key_clear`, which name the add-on and never the key. Whether the key's write-only rule needs an item of its
    own is proposed in the pull request of item 3, not decided here.
    *Amended 2026-12-29 in PR #404 (merged as 14c33c8):* two more `/ui/admin` routes carry the provider-key form, `POST
    /ui/admin/addons/{key}/key` (`AddonKeySet`) and `POST /ui/admin/addons/{key}/key/clear` (`AddonKeyClear`), so
    there are seven `/ui/admin` add-on routes in all at that time, counting the resume-job route of PR #403 below (the page, enable,
    disable, settings, key, key/clear and resume-job); both sit behind the same admin password-session check as the other routes.
    *Amended 2026-12-29 in PR #403 (merged as a74f5cd):* the paused-job calls of PLAN M6.8 item 2, `AddonJobsPaused` and
    `AddonJobResume` (DESIGN §10.3), are add-on calls in this sense and are in the same table of item 81. They are built
    with one more `/ui/admin` route, `POST /ui/admin/addons/{key}/resume-job`; the resume writes an `account_events` row,
    `addon.job_resume`, which names the add-on and the job and nothing else.
    *Amended 2026-12-31 in PR #418 (M6.8 item 10; wording only, no change to the rule):* one more `/ui/admin` route,
    `POST /ui/admin/addons/{key}/test` (DESIGN §10.4), runs the AI review's "Test connection". It sits behind the same
    admin password-session check as the other routes (a key of any scope is `session_required`, a password session that is not an
    admin's is `admin_only`), so there are eight `/ui/admin` add-on routes in all (the page, enable, disable, settings,
    key, key/clear, resume-job and test). It makes no outbound call while the add-on is not active (item 94).
    *Amended 2026-12-31 in PR #419 (M6.8 item 6, cut (f); wording only, no change to the rule):* one more `/ui/admin`
    route, `GET /ui/admin/ai-review/runs` (DESIGN §10.4), is the AI review's run history page. It sits behind the same
    admin password-session check (a key of any scope is `session_required`, a password session that is not an admin's is
    `admin_only`), so there are nine `/ui/admin` routes for add-ons in all, the eight above and this one, and 29 routes
    in the `/ui/admin` table with the System page.
94. **An add-on that is off makes no outbound call.** *Adopted 2026-12-24; the scheduler half is built (PR #385: the scheduler starts a job only while its add-on is active and cancels a run at its next tick after the turn-off); the check before each outbound call is built in the review's job (M6.8 item 6 cut (d), PR #408, merged 2026-12-31: `AddonActive` is read before every provider call), and is tested in two places: in `internal/reviewrun` with a fake core and provider (add-on off at the start, and off after the first call, no further call) and, in `internal/server`, over the real core, store and scheduler with the real provider client over a recording outbound client: the add-on is switched off while the first request is under way, and no second request reaches the client, then or at later ticks. See PLAN D47 and D49.*
    An add-on is off until an admin turns it on. While it is off, the server makes no outbound network call for it, its
    job does not run, and its data is kept. The AI review is one such add-on. Checked with a fake outbound client that
    records every call: a started server with the add-on off, a run triggered by the clock, and a turn-off in the middle
    of a run each leave the record empty from then on.
95. **The AI review never changes a status.** *Adopted 2026-12-24; built for the learning suggestions in M6.8 item 6 cut (d) (PR #408, merged 2026-12-31): the run writes only through `core.Local.ReviewRecommend`, its `Core` interface has no call that decides a learning or ratifies a directive, and a test scans its sources for both names; the directive proposals this item also names are built in cut (e) (PR #420), which adds `core.Local.ReviewPropose` as a second write and no call that ratifies one, under the same scan. See PLAN D47.*
    A run of the AI review writes suggestions only (for example `LearningRecommend` and `DirectivePropose`, under the reserved name of item
    96; the directive review of DESIGN §10.5 writes through `core.Local.ReviewDirectiveRecommend`, built in M6.8 item 7, under
    the same scan, and it is also a suggestion path). It never decides a learning and never ratifies a directive: after any run, every learning has the status it had
    before, and no directive's status was changed by it. No code path of the review reaches `LearningDecide`
    or `DirectiveRatify`. Checked by a run with a fake provider over learnings and directives of each status, and by a
    test that fails if the review's package can call either.
96. **The reserved name `ai-review`.** *Adopted 2026-12-24; the reservation is built (M6.8 item 6, cut a), and so is what runs the review under the name (the review run, cut (d), PR #408, merged 2026-12-31, which writes through `core.Local.ReviewRecommend`). See PLAN D47.* The name
    `ai-review` is reserved for the AI review, a second named exception to §1.1 beside `usage-collector` (item 79).
    No key name and no username may equal it, compared case-folded, as for `usage-collector` in item 80; the refusal is
    `invalid` and does not echo the name. A write by any other caller that names `ai-review` as its agent is `invalid`,
    as item 79 says for `usage-collector`. (PLAN says only that no human key or username can take the name; the write
    refusal is the same rule as item 79, and the operator adopted it with this item on 2026-12-24.) Checked by a key add, a key made by a user, a
    user add and a write naming the agent, each with the name in lower and upper case.
    *Built 2026-12-24 (M6.8 item 6, cut a).* Four things in the wording differ from the built rule, and the built rule is what
    the tests pin. (1) Item 80 reserves `usage-collector` for usernames only, and a key may still be named so; `ai-review` is
    reserved for key names as well, as this item says. (2) A key a user makes is named `<username>-<label>`, and a username has
    at least 3 characters, so that path cannot produce `ai-review` (the shortest is `abc-x`); it needs no rule of its own, and
    the user add and the key add are the two refusals. (3) The write refusal folds case (`AI-REVIEW` is refused), where the
    collector's name is compared exactly. (4) The write refusal sits in the caller check that `usage_report` and every other
    agent call share, and in the operator-name check, so `usage_report` is refused too (it is the one call that lets a reserved
    name through, and only the collector's). *Built 2026-12-30, merged 2026-12-31 (cut (d), PR #408):* the review's own ways of writing under the name are `core.Local.ReviewRecommend` and, from cut (e) (PR #420), `core.Local.ReviewPropose` (a directive proposal), both server-internal calls with no caller check that no request, key or agent can reach; `LearningRecommend` still refuses the name.
97. **AI review output is validated before anything is written.** *Adopted 2026-12-24; the validation is built (`core.ValidateReviewOutput`, M6.8 item 6 cut c, PR #395, a re-land of #392, issue #391); the run of cut (d) (PR #408, merged 2026-12-31) writes from it, and writes nothing from a refused reply; cut (e) (PR #420) adds the directive proposals to what it validates and writes, under the same rule (a proposal that cites an id outside the supplied input, or holds more than 800 characters, refuses the whole reply), with the wording below unchanged. See PLAN D47.*
    Core validates the model's output and does not trust the provider's schema enforcement alone. An entry that names an
    id that does not exist, an id outside the evidence the server supplied for that learning, or a reason over 2000
    runes (the `LearningRecommend` cap, `maxReasonRunes`) is refused, and nothing from that output is written: no
    suggestion, no proposal, no status change. Checked with a fake provider that returns each fault in turn, and one
    that returns valid output for the same input, which writes one suggestion for each eligible learning.
    *The directive review (M6.8 item 7) is held to the same rule by `core.ValidateReviewDirectiveOutput`: an unknown or
    repeated code, a verdict outside reaffirm, retire, merge and reword, a blank reason or one over 2000 runes, a cite
    outside the directives supplied, or a merge target that is missing, is the directive itself or is outside the supplied
    directives (or a target given with another verdict) refuses the whole reply, and nothing is written.*
98. **A project's AI review is off until enabled, and enabling it records the admin.** *Adopted 2026-12-24; built in part in PR #404 (merged as 14c33c8). Built there: a project is off until an admin ticks it, a project made later starts off, a tick is kept when the add-on is turned off and on again (`AddonSet` changes only the switch), and a change to the project list writes an `addon.settings` audit row that names the admin and the settings changed and never a value. Built in cut (d), PR #408 (merged 2026-12-31): the review skipping a project that is off (it asks core for a ticked project's inputs only) and a run check over three ticked projects and a fourth that is not ticked (`internal/server`). Not built: the record of the admin who accepted the notice for each project (it needs a migration; the audit row names the admin and the time of each change to the list, not which project). See PLAN D48.*
    A project is off until an admin ticks it, and a new project starts off. A project's tick is kept when the add-on is
    turned off and on again: turning the add-on on does not reset any project to off. The review sends
    nothing from a project that is off, and skips it. Enabling a project is an add-on change (item 93) and records the admin who
    accepted the notice of what is sent, and the change writes an `account_events` row that holds no secret (PLAN D49; DESIGN §10.3). Checked by a run over three projects of which one is enabled: only that one is read and sent, and the
    row names the admin.
    *Amended 2026-12-29 in PR #404 (merged as 14c33c8):* the operator ruled on the reading of this item. The built
    behaviour stands, and the first sentence above is the rule: the earlier wording, that every project that exists when the
    add-on is turned on has the AI review off, would have reset the ticks at each turn-on, and it is replaced.
99. **The readiness URL.** *Superseded 2026-12-24 by item 108, which the operator adopted and which is built (PR #372). Proposed 2026-12-22 from PLAN D50 and M6.7 item 4; the text below is kept as it was proposed, and item 108 is the rule.*
    `/healthz` is unchanged: a fixed `{"status":"ok"}` that does not touch the database. A separate readiness URL reads
    the database and answers success only when it can; an unreadable database makes it answer a failure
    status, so a monitor can watch it. Its path, whether it needs a sign-in, and the exact body are not decided here and
    are for the build to propose. Checked by a server over a readable database (success), over one made unreadable
    (failure) and by `/healthz` answering the same in both cases.
100. **`backup prune` never removes the newest good copy.** *Adopted 2026-12-23; built in PR #364. See PLAN D50.*
    Before it deletes any older copy, `cairnbook backup prune` opens the newest matching copy, read-only, and runs an integrity check.
    If that fails, it deletes nothing and exits with an error. Whatever the keep policy says, the newest good copy is kept.
    Checked on a folder whose newest copy is good, and on one whose newest copy is damaged (nothing deleted).
101. **`backup prune` touches only matching names.** *Adopted 2026-12-23; built in PR #364. See PLAN D50.*
    The command defines the file-name pattern it trusts: a regular file named `cairnbook-YYYYMMDDTHHMMSSZ.db` with a real UTC
    date and time. A file that does not match, and the
    hidden `.cairnbook-backup-*` staging folders a killed backup leaves, are never deleted, listed as deleted, or
    counted by the keep policy. `pre-upgrade-*` copies are not in the pattern: they are removed by hand. Checked on a
    fixture folder holding matching copies, other files and a staging folder: exactly the expected set remains.
102. **`backup prune` is a dry run by default.** *Adopted 2026-12-23; built in PR #364. See PLAN D50.*
    Without the apply flag it reports what it would delete and changes nothing. It is a command run by cron or a timer and
    never runs inside `serve`. Checked by a fixture folder and a run without the flag, which leaves every file.
103. **`db status` is read-only.** *Adopted 2026-12-23; built (PR #366, issue #365). See PLAN M6.7 item 2.*
    `cairnbook db status` reports file size, WAL size, free pages, rows per table and the oldest row. It writes
    nothing: no row, no compaction, and it leaves the database as it found it. Checked by comparing a database before
    and after a run.
    What it leaves depends on what sits beside the file, in three states:
    - Neither a `-wal` nor a `-shm` (server stopped). It reads the file alone, read-only and immutable, and creates nothing:
      the folder and the `.db` are the same after the run.
    - Both present (server running). It reads through the WAL, read-only and not immutable, so it counts commits not yet
      checkpointed. It creates no file, and the `.db` and the `-wal` are unchanged; the `-shm`, which holds the readers'
      marks, may change.
    - Only one present (a crashed server's leftover). It reads through the WAL, and SQLite creates the missing one of the
      two and leaves it behind. The `.db` is unchanged, and so is a `-wal` that was there.
    Immutable is never used when a `-wal` or `-shm` exists. A `-wal` or `-shm` that appears during a read of the file alone,
    or a `.db` that is replaced, or looks written during it (a changed size, modification time or, on Unix, change time),
    discards the results and the command exits 1, with "changed during the run: run it again", also when the read itself failed.
    A symbolic link at `--db`, or at its `-wal` or `-shm`, is refused (exit 1), since SQLite names the `-wal` and `-shm`
    from the link's target. On Unix a database file with more than one hard link is refused too, since a second name for a
    live database has no `-wal` beside it. It refuses a database file the running user does not own.
    Two limits stay open. The owner check and the open are both by name, so a swap between them is narrowed by the look
    after the read and not closed. And "looks written" is limited by the resolution of the file system's timestamps: a write
    in the same tick as the one before it (about 1 to 10 ms on Linux, 1 s on some file systems), or a stale attribute cache
    on a network file system, can go unseen. Off Unix there is no change time to compare.
    Checked in each state by hashing the `.db`, `-wal` and `-shm` and listing the folder before and after a run, with the
    created file asserted by name in the third state.
104. **Redact needs an admin password session.** *Adopted 2026-12-23; built (PR #371, issue #370). See PLAN D53 and D44.*
    The redact action (`RedactFind`, `RedactApply`, `RedactCheckpoint`, and the routes under `/ui/admin/redact`) is an
    admin action in the sense of item 81: a key of any scope is `session_required`, a password
    session that is not an admin's is `admin_only`, before any other check. Checked by the table of item 81, run over
    the redact calls (`internal/core/account_rule13_test.go`) and by the route walks of the UI and the server over the real route table.
105. **The audit row of a redact never repeats the text.** *Adopted 2026-12-23; built (PR #371, issue #370). See PLAN D53.
    Wording adopted by the operator 2026-12-24: one audit record per changed field.*
    A redact writes one `text.redact` row to `account_events` **for each field it changes** (one audit record per changed
    field, so that each place is named), in the transaction of the change. It names the table, the row
    reference and the column, the admin and the time. It never holds the text that was replaced, nor any part of it.
    The same holds for every error and every log line of the call, and for the page that answers: a refusal names the
    table, row and column and never the text. Checked by
    redacting a known string in each table of item 106 and reading every column of the audit row
    (`internal/core/redact_test.go`).
106. **The application never returns redacted text, in every covered table.** *Adopted 2026-12-23; built (PR #371, issue #370). See PLAN D53.*
    A redact replaces the text in a field and keeps the row and its id. The covered tables are `tasks`, `events`,
    `learnings`, `notes`, `directives`, `task_lessons`, `task_mistakes`, `steps`, `task_criteria`, `task_files` (path and
    note), `learning_recommendations`, `directive_proposals`, `reviews` (its `summary`, PLAN §10 question 14, answered by the
    operator 2026-12-24) and, by the narrow exception of PLAN §10 question 12
    (answered 2026-12-23), `learning_decisions` (its note, which a redact replaces whole). The text is replaced as a literal,
    case-sensitive substring. After a redact, no page, search, export or API call
    returns the old text, and a search for it finds nothing in the indexed tables. A text of several lines is matched
    with its line breaks as CRLF, as LF or as a lone CR, whichever the stored value holds; a stored value that mixes
    styles inside the one secret is not matched (the page can say that no field holds it: search for a part that sits on
    one line). A text of any length is refused, with nothing written, as "the marker would leave it in place" when the end of
    `[redacted]` plus the text that follows would make the text again. In a JSON column (`events.data`) the text is replaced inside the strings and keys,
    and the value is written out again, which also sorts its object keys, drops spaces between tokens, turns an invalid
    UTF-8 byte into U+FFFD and turns a number, `true`, `false` or `null` that holds the text into the string
    `[redacted]` (an object that names a key twice keeps both keys, in the order written, and nothing is sorted); a
    text that runs across the JSON syntax is refused with the field named and nothing written (a secret made only of
    syntax characters then has no route in the application: a direct edit with the server stopped, after a backup, which is stated and
    not solved, DESIGN §10.2). The file claim is narrower than the application claim and holds under these
    conditions (PLAN §10, question 13, answered 2026-12-23): the old text is in neither the `.db`, the `-wal` nor a
    backup made after the redact, for a database made by this version, and for one upgraded from an earlier version
    **after the compaction of DEPLOY "Redacting a secret"**; before that compaction, free pages of a file that was in
    use before the upgrade may still hold it, and every earlier backup does. Checked for each covered table by redacting
    a known string and querying every call and route that can return that table
    (`internal/store/redact_test.go`, `redact_forms_test.go`, `redact_json_test.go`, `redact_json_scalar_test.go`, `redact_upgrade_test.go`,
    `internal/core/redact_test.go`, `internal/server/admin_data_ui_test.go`).
107. **A project archive hides and keeps.** *Adopted 2026-12-23; built (PR #371, issue #370). See PLAN D53.*
    An archived project is absent from the navigation and from every list of projects (the web UI's menu and Projects
    page, and the `project_list` read without a name, which the API and the CLI use), and every row of it stays in the
    data: nothing is deleted, and its tasks, learnings and directives are unchanged. A read that names it still returns
    it, with `archived: true`. Archive and unarchive are admin actions (item 81), and each writes an account event
    (`project.archive`, `project.unarchive`) naming the project. **Decided by the operator 2026-12-24:** archive is a
    view filter, not a lock. An archived project still accepts writes from an agent, and a direct address to it still
    opens. Its tasks are left out of the task lists that span projects by default (`task_browse` with no project, and the
    dashboard's running list and its running and blocked counts; its closed-task figures are history and still count them); a list of one named project still shows them, and
    `task_browse` takes `include_archived: true` to keep them in a list across projects. The Search page (the `search` call with `all_projects`) still finds them; the Tasks page's title-and-goal filter goes through the task browse and does not. Checked
    by archiving a project with data and reading `project_list`, the navigation, the task lists, search and the row counts
    before and after
    (`internal/core/project_archive_test.go`, `internal/core/archived_tasks_test.go`, `internal/server/admin_data_ui_test.go`).
108. **`/readyz` is open, tells no secret, and fails with 503; Admin > System is for an admin.** *Adopted by the operator 2026-12-24 (proposed 2026-12-23 with the build); built in PR #372 (M6.7 items 4 and 5). See item 99 and PLAN M6.7 items 4 and 5.*
    This settles the three points item 99 left to the build. The readiness URL is `GET /readyz`. It needs no key and no
    session, like `/healthz`, so a monitor can poll it. A POST is 405. Its body is the status alone,
    `{"status":"ready"}` or `{"status":"not_ready"}`; it names no check and gives no check's state. The status is 200 when no
    check is `fail` and 503 otherwise; a check that is `not_configured` (the backup, when no backup folder is set; the disk,
    when `--disk-min-free 0` turns it off) or `unknown` (the disk, where free space is not read) never fails it. The
    anonymous body holds no check name or state, path, size, time, version or error
    text, and the response is `Cache-Control: no-store`. The results are cached for 30 seconds, so the URL cannot be used to
    read the disk or the database at will. The state of each check, and the reason a check failed, are shown only on the
    dashboard and Admin > System: the reason to an admin only, and every signed-in user sees the fixed title of a failed
    check on the dashboard and nothing else.
    **Admin > System** (`GET /ui/admin/system`) is read-only and follows item 81: a key of any scope is `session_required`,
    a password session that is not an admin's is `admin_only`, and no session is the redirect to sign-in. The page names the
    backend (`sqlite`) as configuration, never as a switch. The server only reads the backup folder and never writes to it.
    Checked by a server over each state of each check (the status code, and a body that is the status word alone), by the
    body of a failing server searched for any check name or state, path, time, size and version, by the table of item 81, which walks every `/ui/admin` route including the System
    route in two places. The server's walk, over the real core and store, checks no session, an `Authorization` header
    alone, an operator's and a viewer's key session, an operator's and a viewer's password session, and an admin's
    (answered). The UI's walk, over a fake readiness source, checks those and also a session row that names an agent key and
    a forced-change session. It is also checked by a database read that never returns (the answer is 503, not the last
    "ready"), and by the dashboard of an admin, an operator, a viewer and a key session. A probe of the database, the
    backup folder, the disk or the file sizes is limited to 5 seconds, and a result is never served as ready once it is
    older than the cache time plus two such limits while a refresh is running.
109. **A write that looks like it holds a secret still succeeds, and its answer carries `warnings`.** *Proposed 2026-12-24 (the operator chose "warn and hold back" for M6.8 item 5); built and merged (PR #380, issue #378). Not adopted: the operator adopts it, or sends it back.* See PLAN M6.8 item 5 and DESIGN §8.1.
    Every agent write that takes free text is checked, after it commits, for text that looks like a credential: `task_start`,
    `task_update`, `task_close`, `step_plan`, `step_add`, `step_update`, `event_log`, `learning_add`, `learning_recommend` and
    `directive_propose`. A match changes nothing: the call succeeds, the text is stored as written, and no status, error kind or
    HTTP code differs. The result gains one optional key, `warnings`, a list on `Task`, `Step`, `Event`, `Learning`,
    `DirectiveProposal`, the `task_start` result and the `step_plan` result. Each warning is
    `{"code": "possible_secret", "field": <where>, "kind": <what it looks like>, "message": <text>}`. `field` is the request's own
    name, with a list item numbered from 1 (`body`, `goal`, `lessons[2].why`, `steps[1].title`). `kind` is one of
    `private-key`, `aws-access-key-id`, `github-token`, `slack-token`, `anthropic-api-key`, `openai-api-key`, `google-api-key`,
    `stripe-secret-key`, `jwt` and `cairnbook-api-key`. The key is left out when there is no warning, so an answer to a clean write
    is as it was. There is one warning for each field and kind, and at most 20 to a call. A warning never holds the matched text,
    a part of it or its position; it is not stored, writes no journal row and no `account_events` row, and no read returns one.
    A learning whose title, body, target, rationale or example matches is held back from the AI review (PLAN M6.8 item 6): the
    answer is computed from the stored text, not from a flag, so it needs no schema change. The check is a net. It misses secrets
    with no fixed shape and it matches text that is not one; Admin > Redact (item 104) is the remedy for a real leak.
    Checked by a true positive and a near miss for each pattern (`internal/secrets/secrets_test.go`), by every write path
    returning the warning and still writing, with no event added and the value absent from the warning, and by a clean write
    returning no `warnings` key (`internal/core/secret_check_test.go`), by the HTTP API, MCP and the served server with a log
    that holds none of the value (`internal/api`, `internal/mcp` and `internal/server` `secret_warning_test.go`), by the CLI
    printing the warning to stderr in the human form and carrying it in `--json` (`internal/cli/warnings_test.go`), and by the
    hold-back keeping a clean learning and excluding a matching one (`internal/core/secret_check_test.go`).
110. **`directive_browse` names the directives the cap leaves out.** *Proposed; built and merged (M6.8 item 8, PR #388, issue #387). Not adopted: the operator adopts it, or sends it back. Numbered 109 on the branch, and renumbered 110 when item 109 (the secret check) merged first. See PLAN D16.*
    The 12-directive cap (D16) and its ranking do not change. The first page of the active list of `directive_browse`,
    for a request with `include_cap`, carries `cap_omitted`, the directives the cap leaves out for each project and role
    (§8.1), so an operator or viewer can see which rules an agent does not read. The groups are computed by the same
    function the three capped reads use, so they are exactly what those reads leave out: the same ranking, the same
    expired directives set aside first. The roles are the ones that have an agent-scoped directive, plus the empty role,
    plus for each project an all-roles group (`all_roles`), the listing of `directive_list` with no agent, which pulls every
    role's agent directives into the competition; the projects are the ones not archived. The view is opt-in
    (`include_cap`, default false) because it costs a store read for each project and role; the Directives list page asks
    for it and the directive's own page and a failed form's re-render do not. The
    field is additive: a client that does not read it answers as before. It is a read of the operator route, so an agent
    key is refused as before and a viewer reads it. No table and no migration. Checked by a project and role over the cap
    and one within it, in rank order and against what `task_current` leaves out (`internal/core/local_directives_test.go`),
    and by the Directives page for an operator and a viewer, with a viewer's POST refused
    (`internal/server/ui_directive_page_test.go`).
111. **The AI review's input holds no text that matches a secret pattern, and an input it has already answered is not sent again.** *Proposed; built and merged in PR #401 (M6.8 item 6, cut b). Not adopted: the operator adopts it, or sends it back. See PLAN M6.8 items 5 and 6, and DESIGN §10.4.*
    For each project the server builds the review's input itself: the proposed, non-deferred learnings, each with the active
    directives in force for the project, similar accepted or applied learnings of the project found by search, and the
    source task's close record. A learning whose own text (title, body, target, rationale, example) matches a secret pattern (item 109) is held back and is not put to the review. Every other piece of free text
    in the input is checked with the same detector, and text that matches is left out: the learning's category is blanked, a similar learning is dropped as the learning is, and a
    directive, a lesson, a mistake or a criterion is dropped whole (every free-text field counts, the agent names of a directive and of a mistake included), a summary or a note blanked; only a count of what was left out is kept.
    Not checked, because it is not free text: ids and codes, and the kind, status, scope, outcome, result and impact values, which the server checks against a fixed list when it writes them.
    At most 20 inputs are returned per call, newest learning first. The cap bounds what is returned, not the work: a learning that is already answered is built and hashed in full before it is skipped, inside the call's one read transaction, and takes no slot, so a call can build every proposed learning of the project. A learning whose run failed or was refused keeps no hash and is returned again on every call. The similar learnings are the best matches among the accepted and applied ones, listed by id.
    The input is hashed (SHA-256 of its canonical JSON), and the hash is stored in `review_inputs` (migration 0018) with the
    review's suggestion it belongs to. A learning is not put to the review again while the hash computed now equals the stored one, and is
    put again when its evidence has changed or no suggestion was made. The hash is a digest and holds no text. This is
    server-internal: no route, tool or Service call reads or writes it, and no agent key can reach it. Checked by a fake secret in each free-text field
    of each kind of text gathered, one field at a time, absent from the input with the clean text beside it kept (and a test that walks the input type by reflection, through struct, slice, array, pointer and map fields and into embedded structs, takes a string kind, a byte slice or a type that writes its own JSON or text as text, and fails when a field that can hold text is added without a case or an exemption, when a case or exemption matches no field, when a field is an interface, or when the walk finds no text or misses a known screened field; it checks types, not values), by a learning skipped after a suggestion is
    recorded and put again after a new directive or a change to the close record (`internal/core/review_evidence_test.go`,
    `internal/core/review_evidence_screen_test.go`), and by the migration on a copy of a v17
    database (`internal/store/review_inputs_test.go`).
