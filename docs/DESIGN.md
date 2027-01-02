# Cairnbook — Design

**Status as of 2026-11-06: M5 (Plugin) is current, and the exit checks for M1 (the MCP stdio flow test), M2 (the live run, #19) and M3 (the web UI exit-check test) have passed. M4's exit check passed by operator ruling on 2026-11-06: the /compact hand check, section 3 of `docs/M4-HAND-CHECK.md`, was run and passed. Sections 4 and 5 of that guide (OpenCode and pi) are not run, and #206 is open. Phases 0 to 2 are done, and
their exit checks passed. Live progress is on the
[milestones](https://github.com/djm56/cairnbook/milestones) and the
[Cairnbook Roadmap board](https://github.com/djm56/cairnbook/projects).**

The build order is in [PLAN.md](PLAN.md). The decisions in
PLAN.md §8 were adopted on 2026-10-27; this document marks each place that
rests on one as *(decision Dn)*.

## 1. What Cairnbook is

Cairnbook is an operating record for coding agents. An agent records what it is working on,
the steps it takes, what happened, and what it learned. The next agent, in
the same project or another one, reads that back before it starts.

A cairn is a pile of stones left on a trail for whoever comes next. Each task
in Cairnbook leaves markers of the same kind: what worked, what went wrong, and
rules that the next agent must follow.

Cairnbook has four jobs:

1. **Task state.** The current task, its plan, its steps, and a journal of
   events. An agent that starts a new session picks up where the last one
   stopped.
2. **Learning.** Agents record findings (things to change), patterns (things
   that worked) and notes about agents. An operator accepts or rejects each
   finding. Accepted findings become **directives**: rules that agents read
   before they work.
3. **Recall.** Before a task starts, Cairnbook returns the lessons, directives and
   similar past tasks that apply to it.
4. **Review.** A web page where the operator follows tasks, decides on
   findings and ratifies directives. Optional scheduled agents classify
   findings and grade finished tasks (PLAN.md, Later).

   > *Note, 2026-12-22 (proposal; not built): this restates D17
   > ("No scheduled review agents in v1"), which D47 proposes to amend: a scheduled
   > review that only suggests, run by the server as an add-on, would be built before the
   > pilot (§10.4). Classify and grade stay in Later.* *Dated note, 2026-12-24: D47 was
   > adopted by the operator as written. This text is not rewritten yet: the amendment lands
   > with the item that builds the review (M6.8 item 6), and until then the line above stands.*

### 1.1 Principles

- **Any harness.** Cairnbook assumes no agent framework. Plain Claude Code is the
  first client. Bishop, OpenCode, pi and others are clients of the same kind.
  Nothing in the core names a particular crew, agent or file layout.
- **The database is the source of truth.** Agents write through tools and
  read through tools. There are no Markdown files to keep in step, so there
  is no importer, mirror or reconciler.
- **Structured, not parsed.** Lessons, mistakes, acceptance criteria and
  review verdicts are tool fields. Nothing is parsed out of Markdown headings
  afterwards.
- **One binary.** `cairnbook` is the server, the MCP adapter, the hook helper and
  the admin tool.
- **One server.** Every client calls one `cairnbook serve` over HTTP, so a single
  team or several machines share one place to look and back up *(decision
  D11)*. `cairnbook mcp` and the CLI require `server` in `.cairnbook.toml` or
  `CAIRNBOOK_SERVER`. The local database path that D2 designed (the MCP adapter
  opening a database when no server is set) was cut by D11 before it was built.
  M1 builds the server-only adapter *(decision D2, superseded by D11)*, and the
  `internal/api` handlers, with no network listener in the M1 binary (decision D19).
  M2 adds `cairnbook serve`, the binary's one listener (decision D20).
- **The operator decides.** Agents propose findings and directives. Only the
  operator accepts them. No tool lets an agent change a finding's status or
  ratify a rule.
- **Small, compact tool output.** Every tool result is written to be read by
  a model with a limited context. Lists are short by default and paged.

### 1.2 What Cairnbook is not

- Not an agent framework. It does not decide what agents do, only what they
  remember.
- Not a vector database or a general knowledge base. Search is full-text
  (SQLite FTS5). Embeddings may come later, behind the same `search` tool.
- Not a place for project files. Scratch work, review drafts and test
  evidence stay in the project's own folders.

## 2. Concepts

| Concept | Meaning |
|---|---|
| **Project** | A codebase that uses Cairnbook. The unit of identity: every task, event and learning belongs to one. Named in the project's `.cairnbook.toml`. |
| **Client** | The program connecting: `claude-code`, `opencode`, `pi`, or another. Recorded on each session, never used as identity. |
| **Agent** | The name of whoever made a call: `main`, or a sub-agent's name (`reviewer`, `hicks`). Chosen by the client. |
| **Session** | One run of a client, when the client supplies an id (Claude Code hooks do). Optional. |
| **Task** | A unit of work with a goal, a brief, a plan and an outcome. Bishop calls it a mission *(decision D1)*. |
| **Step** | One planned piece of a task, assigned to an agent, with attempts and a status. |
| **Event** | A row in the task's journal: something that happened, by whom, when. |
| **Review** | A verdict on a step: approved or not, with counts of critical issues and warnings. |
| **Learning** | Something worth keeping: a finding, a pattern or an agent note *(decision D3)*. |
| **Directive** | A rule agents must follow, ratified by the operator, with a scope. |
| **Note** | Free Markdown attached to a task (design notes, a long brief), searchable. |

### 2.1 Identity

Every agent call carries a project. Every write also carries an agent. The
stored actor is `<project>:<agent>`.

The MCP adapter finds the project in this order:

1. `CAIRNBOOK_PROJECT` in its environment.
2. `project = "<name>"` in `.cairnbook.toml`, found by walking up from
   `CLAUDE_PROJECT_DIR` (set by Claude Code for MCP servers) or from the
   working directory.
3. Otherwise every call is refused with an error that names `cairnbook init`.
   There is no default project. A silent default writes under the wrong
   name, which is the trap bishop-memory's `claude-code` default fell into.

A `.cairnbook.toml` that is a directory is refused, not skipped: the walk stops at
it and the call is `invalid`. The error names that path, as in
`<path> is a directory, not a project file`. It does not name `cairnbook init`,
because the fix is to move the directory aside, and init would not replace it.

`.cairnbook.toml` is committed to the project, so everyone who works on it writes
under the same name. Its full contents:

```toml
project = "acme-api"          # required; lowercase letters, digits, hyphens
server = "https://cairnbook.lan:8788"   # required from M1 (decision D11); D2's local database was never built
```

The API key never goes in this file. A client takes it from `CAIRNBOOK_API_KEY`
when that is set and not blank. Otherwise it takes it from the
`CAIRNBOOK_API_KEY=<key>` line of `~/.config/cairnbook/client.env`, which is read only
when no other user can read or write it (mode 0600 or stricter, else the client
refuses it and says `chmod 600`). The path is fixed, not taken from
`XDG_CONFIG_HOME`. The client sends the key as `Authorization: Bearer <key>` on
every call, and no command prints it. The client does not follow a redirect, so
the key is never sent to a second address. A `client.env` that is a symbolic
link is judged by the file it names, and one that is not a regular file is
refused. A line may begin with `export `. `cairnbook doctor` warns when a key would
go over `http` to a host that is not loopback. The plugin does not set the key (D36).
Its `plugin.json` has no `userConfig`, so the key comes from `CAIRNBOOK_API_KEY` or
`client.env`, as above.

A user name or a password in the server URL stays out of output too: `cairnbook init`
refuses one, and no command prints a URL with them.

`cairnbook init` writes the file in `CLAUDE_PROJECT_DIR` when Claude Code sets it,
else in the working directory. Where `CLAUDE_PROJECT_DIR` is set, it refuses to
run from a working directory outside it (exit 1): the variable is inherited by
the shells Claude Code starts, and a `cd` into another project would otherwise
write that project's file into the first one's root. It also exits 1 when
`CLAUDE_PROJECT_DIR`, or the working directory, cannot be resolved, for example
when the variable names a directory that does not exist. Both directories are
resolved through their symlinks before they are compared. It never overwrites a
file. Where the filesystem has hard links it writes the file whole or not at all
(a temporary file, then a link). On a filesystem that cannot make a hard link,
which the link reports as EPERM, ENOTSUP, EOPNOTSUPP, EXDEV or ENOSYS, it writes
the file directly, with `O_EXCL`. That still refuses an existing name, but a
crash can leave the file partly written. Any other link failure is returned, and
nothing is written directly. The file is created with mode 0644 before the
umask.

The server is resolved the same way, from `CAIRNBOOK_SERVER` or else the `server`
key of the nearest `.cairnbook.toml`, found by the same walk (M1). `CAIRNBOOK_SERVER`
is read first, and an empty value counts as unset. A call with neither is
refused with an error that names `cairnbook init`, and there is no default server.
`cairnbook mcp` refuses to start without one.

## 3. Data model

SQLite through `modernc.org/sqlite` (pure Go, no C toolchain). Every table
carries `project`. Times are UTC, ISO 8601, set by the server. Schema changes
are numbered migrations, run at start-up. Each migration is an embedded SQL
file, applied in its own transaction and recorded in `schema_migrations`. The
driver opens with `_txlock=immediate`, so the version is read under the write
lock. Enumerated columns carry CHECK constraints, and references are declared
foreign keys. `tasks.project` is immutable: a trigger in migration 0002 refuses a
change. `events.project` must equal its task's project: a trigger in migration
0003 refuses an event that names another project. Core owns two rules the schema
does not state: a directive's scope must match its project and agent, and a
review's `critical` and `warnings` counts are not negative. The store reads
outside transactions, reads one snapshot inside `WithReadTx` when several reads
must agree, and writes inside `WithTx`.

### 3.1 Tasks

```
tasks
  id            TEXT PK        task-20261027-01  (decision D4)
  project       TEXT NOT NULL
  title         TEXT NOT NULL
  goal          TEXT NOT NULL  one or two sentences: what done looks like
  context       TEXT           why now, background, links
  constraints   TEXT           what must not change
  status        TEXT NOT NULL  open | active | blocked | done | failed | abandoned
  priority      TEXT NOT NULL  low | normal | high | urgent
  owner         TEXT           agent leading the task
  next_action   TEXT
  blockers      TEXT
  outcome_summary TEXT         set at close
  no_lessons_reason TEXT       why task_lessons is empty, set at close
  opened_at, started_at, closed_at, updated_at

task_criteria          acceptance criteria, set in the brief, judged at close
  task_id, ord, criterion, result (met | partial | unmet | unclear), evidence

task_files             key files the brief names, and deliverables at close
  task_id, ord, path, role (key | deliverable), note
  (primary key task_id, role, ord: key and deliverable rows share the table)

task_lessons           written at close
  task_id, ord, kind (wrong-assumption | reuse | similar-task), text, why, correction

task_mistakes          written at close
  task_id, ord, agent, mistake, impact (low | med | high), correction, prevention
```

A task is `active` for at most one per project at a time unless the operator
allows parallel tasks in the project settings. `task_current` returns it.

### 3.2 Steps

```
steps
  id         INTEGER PK
  task_id    TEXT NOT NULL
  position   REAL NOT NULL     ordering key; display numbers are computed
  title      TEXT NOT NULL
  agent      TEXT              who is assigned
  status     TEXT NOT NULL     pending | active | done | failed | skipped
  attempts   INTEGER NOT NULL DEFAULT 0
  summary    TEXT              the latest result
  started_at, ended_at
```

**No renumbering.** Inserting a step between 7 and 8 gives it a position
between theirs. The step shown as "8" afterwards is computed from the order.
Tools accept either a step id or its displayed number. This removes the
"later steps renumbered +2" bookkeeping that Markdown plans needed.

### 3.3 Events and reviews

```
events
  id, task_id, project, step_id (nullable), agent, session_id (nullable),
  kind TEXT NOT NULL    note | started | finished | blocked | unblocked |
                        handoff | decision | review | close | custom
  text TEXT NOT NULL,
  data TEXT             optional JSON for the kind
  occurred_at           server time; a client may not set it

reviews
  id, task_id, step_id, reviewer, verdict (approved | not-approved),
  critical INTEGER, warnings INTEGER, summary, created_at
```

Events are append-only. There is no update or delete tool.

> *Note, 2026-12-23 (adopted, not built): PLAN D51 and D53 were adopted on 2026-12-23 with
> two exceptions to the line above. D53: an admin password session may redact an event's
> text, which updates an event row (§10.2). D51: an opt-in retention rule may delete the
> journal `events` of long-closed tasks, after an export (§10.1). Neither exception is built.
> The line above stands as built until the item that uses each one is built: D51's opt-in
> rules, and M6.7 item 3's redact. No tool for an agent changes.*

**Cut from the v1 agent surface.** The `reviews` table is built in the store
today. M1's tool consolidation removes `review_record` from the MCP surface,
and the `review` event carries the verdict, `critical` and `warnings` in
`data` instead (Scope of v1, PLAN.md §3). From M1 no MCP tool writes or reads it.

### 3.4 Learnings and directives

```
learnings
  id, project, task_id (nullable), agent,
  kind     TEXT NOT NULL   finding | pattern | agent-note        (decision D3)
  title    TEXT NOT NULL
  body     TEXT NOT NULL   the suggestion, the solution, or the note
  target   TEXT            what it would change: a file, a rule, an agent
  rationale TEXT
  example  TEXT
  status   TEXT NOT NULL   proposed | accepted | rejected | applied | retired | superseded
  superseded_by INTEGER
  decided_by, decided_at, decision_note
  created_at

learning_decisions                (schema 10, #320; CONTRACT §9 item 62)
  id, learning_id (references learnings), status (accepted | rejected | applied |
  retired | superseded | deferred), note, superseded_by, deferred_until,
  decided_by, decided_at, backfilled, inferred   append-only: one row per decision
  recommendation_id (schema 20; nullable, references learning_recommendations): the
  suggestion the decision answered (§10.5)

directive_recommendations         (schema 20, M6.8 item 7; §10.5)
  id, directive_id (references directives), agent,
  verdict   TEXT NOT NULL   reaffirm | retire | merge | reword
  merge_into INTEGER        the directive that takes over; set for merge only, never the directive itself
  reason, cites (JSON, as a learning suggestion's), model, input_hash (SHA-256, 64 hex), created_at

directive_review_failures         (schema 20, M6.8 item 7; §10.5)
  directive_id (primary key, references directives), failures (at least 1), last_failed_at, retry_after
  the directive is left out of the AI review's calls before retry_after; ids, a count and times only

directives
  id, code TEXT UNIQUE      D-0001
  scope    TEXT NOT NULL    global | project | agent
  project  TEXT             when scope is project
  agent    TEXT             when scope is agent (a role name)
  title, applies_when, rule, rationale, reviewer_check, example
  status   TEXT NOT NULL    active | retired
  source_learning INTEGER   the finding it came from, if any
  review_by TEXT           the time the rule is due for reaffirming or retiring; 90 days
                            after ratification by default, or the day the operator names
                            (decision D16). Built in M2; the UI edits it in M3.
  ratified_by, ratified_at, retired_at

directive_reaffirmations          (schema 6, M3, D26)
  id, directive_id (references directives), previous_review_by,
  review_by, reaffirmed_by, reaffirmed_at        all NOT NULL
```

Agents create learnings with status `proposed` only. Status changes and
directive ratification are operator routes, used from the web page or the
CLI, never MCP tools.

Global directives let one lesson apply to every project, which is how a
learning in one codebase reaches the next.

Built (decision D16, M2): each directive has a `review_by` date, 90 days from
ratification by default. Directives returned by `task_current`, `directive_list`
and `recall` are ranked and capped at 12 per call: agent-scoped first, then
project, then global, and newest first within each. `task_current` and `recall`
give the agent-scoped directives of the caller's own role only, so another role's
cannot fill the cap; `directive_list` lists every role when no agent is named
(CONTRACT §9 item 49). A directive is expired from 00:00 UTC of its
`review_by` day, the day being the point it is due: it is left out of those calls
and counted in `expired`.
The directives beyond the cap are counted in `omitted`. The UI flags expired
directives in M3.

Schema 6 (M3, migration 0006) adds the `directive_reaffirmations` table above. It
holds one row per `DirectiveReaffirm`, written in the same transaction as the
change to `review_by` (CONTRACT §8). The UI edits `review_by` only through that
call (D26).

The upgrade to schema 5 gives every active directive a `review_by` 90 days after
the upgrade runs, whatever its `ratified_at`, so no directive is expired by the
upgrade itself. M2 has no call that changes the `review_by` of an active
directive: `DirectiveRatify` always makes a new code. To extend a directive, retire
it and ratify it again with the `review_by` you want (CONTRACT §8). The new
directive has a new code, and it does not keep the old one's link to its learning.

### 3.5 Notes and search

```
notes
  id, task_id (nullable), project, title, body (Markdown), created_by, updated_at

search_index   FTS5 over tasks (title, goal, context, outcome), events (text),
               learnings (title, body, rationale), directives (rule, title),
               notes (title, body), lessons and mistakes
```

`search_index` is one FTS5 table, with `kind`, `ref`, `project` and `task_id` as unindexed
columns. Each source table has insert, update and delete triggers. Update and
delete find a row by `ref`, which scans the index; that is accepted at v1 scale.

**Cut from the v1 agent surface.** The `notes` table is built in the store
today. M1's tool consolidation removes `note_put` and `note_get` from the MCP
surface, and a long brief goes in the task's `context` (Scope of v1, PLAN.md
§3). No v1 tool writes or reads notes.

### 3.6 Projects and settings

```
projects
  name PK, display_name, created_at, last_seen_at,
  settings TEXT    JSON: close policy, parallel tasks
sessions
  id PK, project, client, agent, started_at, last_seen_at
api_keys        (server mode) name, hash, scope (one per key), created_at,
                last_used_at, revoked_at
  (surrogate key `id`; this table names no key of its own)
ui_sessions     (schema 6, M3) token_hash PK, key_id, created_at, expires_at,
                last_seen_at; the full definition is in §5.5
```

Schema 6 (M3, migration 0006) adds `ui_sessions` here and `directive_reaffirmations`
in §3.4.

*Approved by the operator on 2026-12-15 for M6.6 (D44, phase A sign-off); built in phase B (migration 0012).* Accounts adds
`users` and `account_events`, adds `api_keys.owner_id`, and rebuilds `ui_sessions` so a
row belongs to a user or to a key. The definitions are in §5.6.10.

A stored `settings` value is decoded onto the defaults of §3.7. A switch the stored object
leaves out reads as its default, and `'{}'`, the column default, reads as the defaults all
round. The reads (`project_list`, CONTRACT §8.1) and the close rules (`task_close`, §3.7)
decode it the same way, so a page shows the policy that is enforced. Every write stores the
whole object (CONTRACT §8, `project_settings_set`).

The step-review rule is deferred to Later (#41).

### 3.7 The close policy

`task_close` is refused until the task meets its project's close policy. The
default policy:

- an outcome (`done` or `failed`) and a summary;
- a result for every acceptance criterion;
- at least one lesson, or `lessons: []` with `no_lessons_reason` set;
- the mistakes list present (it may be empty);
- no step left `active`.

The policy is project settings, changed by the operator, never by an agent.
This replaces bishop-harness's `completion-gate.sh`, and it checks content,
not the shape of a Markdown table.

### 3.8 Token usage (operator-approved 2026-12-15, #325, 8b)

**Operator-approved 2026-12-15 (D43). 8b, 8c and 8d are built (M6.5); the operator's check of the three pages of 8d is still to do.** The spike
behind it is [TOKENS-SPIKE.md](TOKENS-SPIKE.md). The work is three phases: 8b is the store, the API and core
(this section, CONTRACT §4, §8, §8.1 and §9 items 64 to 79), 8c is the plugin collector (§4.1), and 8d is the web
UI (§5.5). The operator's answers to the fourteen questions are recorded in §9. Token tracking is milestone M6.5
(PLAN.md §3, D43), built after M6 and before M7. Where this section says a detail is "the design's choice", the
operator did not decide it and may change it; the rules marked as the operator's requirement are the operator's.

**The rule.** Only counts leave the machine. A usage record holds a message id, a model name, five token counts,
the message's own time, a session id and, for a subagent, its agent id and agent type. It never holds transcript
text, a path, a prompt, a reply, or tool input or output. The request type has no field that could carry them,
and the server refuses a field it does not know (§5.4).

```
token_usage                       one row for each message id         (schema 11, migration 0011)
  id            INTEGER PK
  project       TEXT NOT NULL
  session_id    TEXT NOT NULL
  message_id    TEXT NOT NULL UNIQUE   the model's message id; unique over every project
  model         TEXT NOT NULL          as the transcript names it, for example claude-opus-5-5
  agent_id      TEXT                   a subagent's id; null for the main session
  agent_type    TEXT                   a subagent's type; null for the main session
  harness       TEXT NOT NULL          the client's name, for example claude-code or opencode; not the agent's name (§9, question 7)
  task_id       TEXT                   references tasks; null means unattributed
  step_id       INTEGER                references steps; null when no step was active
  price_id      INTEGER                references model_prices; set only on an unattributed row (task_id null), see
                                       "The price lock"; null on an attributed row, whose price is its task's lock
  input_tokens, output_tokens, cache_read_tokens,
  cache_write_5m_tokens, cache_write_1h_tokens
                INTEGER NOT NULL       each 0 to 1,000,000,000
  occurred_at   TEXT NOT NULL          the message's own time, as the transcript wrote it, in UTC, in the stored form
                                       of store/codec.go
  recorded_at   TEXT NOT NULL          server time of the first report of this id, in the same form
  recorded_by   TEXT NOT NULL          <project>:<agent>; the agent is usage-collector when CAIRNBOOK_AGENT is unset (§9, question 9)
  indexes: (project, occurred_at), (task_id), (step_id), (model)

model_prices                      append-only: no update, no delete   (schema 11)
  id            INTEGER PK
  model         TEXT NOT NULL          the exact model name
  effective_from  TEXT NOT NULL        a UTC calendar day, YYYY-MM-DD
  input_price, output_price, cache_read_price,
  cache_write_5m_price, cache_write_1h_price
                INTEGER NOT NULL       nano-US dollars for one token, 0 to 10,000,000
  set_by        TEXT NOT NULL          the operator's name
  set_at        TEXT NOT NULL
  index: (model, effective_from, id)

task_price_locks                  append-only: no update, no delete   (schema 11)   the design's choice of table and columns
  id            INTEGER PK
  task_id       TEXT NOT NULL          references tasks
  model         TEXT NOT NULL          the exact model name
  price_id      INTEGER NOT NULL       references model_prices: the price this task uses for this model, for good
  locked_at     TEXT NOT NULL          server time the lock was made, in the stored form of store/codec.go
  locked_by     TEXT NOT NULL          <project>:<agent> of the report that made it, or the operator's name when
                                       the lock was made by adding a price (see "The price lock")
  unique: (task_id, model)
  index: (price_id)
```

A trigger like migration 0003's refuses a `token_usage` row whose task belongs to another project, or whose step
does not belong to its task (the step must be one of the task's own, CONTRACT §9 item 77), and a trigger
refuses an update or a delete of a `model_prices` row or a `task_price_locks` row, as `learning_decisions` does
(CONTRACT §9 item 62). A `token_usage` row's `price_id`, once set, is not changed either. Migration
0011 is the next number after 0010. If another migration lands first, this one takes the next free number.
Migration 0011 only adds tables, indexes and triggers. It changes no existing table. An older binary cannot read
a database at schema 11, so going back means restoring the backup taken before the upgrade, as for migration 0010.
That is a one-way step, and the operator takes the backup first.

**One row for each message id.** The key is the message id and nothing else, not the session. A resumed or forked
session may copy earlier message ids into a new session id (TOKENS-SPIKE.md, question 3). Keying by the id alone
means a copy is never counted twice. A second report of an id is never a second row. It changes the counts only
when the id is held by the caller's project and its `output_tokens` is larger. A held id of another project is
always `ignored`, whatever its counts, and never changes. The larger-output rule is the reader's rule for a reply whose lines were written while it
streamed (the spike's de-duplication rule). When it does, the five counts are replaced together, from the larger
record, not one by one. The row's attribution, model, session and agent never move.

**Attribution is done by the server, at report time.** The collector sends no task and no step. When a report
arrives, the server finds the project's active task as `task_current` does (the one started last when parallel
tasks are on), and that task's active step. A step that is `active` counts. A `pending` step does not, though the
CLI's "current step" falls back to one. If a task has several active steps, the one started last. With no active
task, the row has no task and no step: it is **unattributed**. With a task and no active step, it has the task
and no step. A row is attributed once, by the first report of its id. Nothing re-attributes it later. A row
reported after its step was finished therefore does not move back to that step. The collector runs often to keep
that gap small (§4.1), and the fifth registration of §4.1 (§9, question 8) closes the one gap that remained.

**A known limit: the session is not used.** Attribution looks at the project's active task and nothing else. With
`parallel_tasks` on, two sessions may each work on their own task, and a report from either goes to the task
started last, so one session's usage can land on the other's task. The operator accepted this limit for v1
(§9, question 10) and will revisit it if parallel tasks turn out to be common.

**A known limit: the reserved name is not tied to the collector.** CONTRACT §9 item 79 says the exception for
`usage-collector` covers `usage_report` from the collector only. The server cannot tell the collector apart from
any other caller: it sees a key, a project and an agent name, and the collector's key has the same scope as an
agent's or an operator's. Any agent or operator key may call `usage_report` as `usage-collector`, so what the
server enforces is that no other call takes the name (every other write that names it is `invalid`), and not that
only the collector uses it. The row's `recorded_by` shows the name, and a key that is not the collector's can write
it. This is a limit of the design and not a fault in the code. Item 79's rule is unchanged, and the operator may
note this limit against it.

A subagent's usage is attributed like any other: to the active task and its active step, whatever agent ran it.
The row keeps `agent_id` and `agent_type`, so a summary can show a step's cost split by agent type (§9,
question 3).

**The price lock (the operator's requirement, 2026-12-15).** The operator's words: pricing may change over time
and new models may be added, so the pricing is locked per task. The pricing used is associated with the task, and a
change of pricing never changes a price already used. The operator's requirement is the rule that a lock never
changes and that prices never apply retroactively. The moment of the lock, the handling of an unpriced model, the
per-row `price_id` for usage with no task and the absence of a re-lock are the shape the orchestrator proposed to
the operator on 2026-12-15, open to change by the operator. The rest is the
design's choice: the table `task_price_locks` and its columns, and the column `price_id`. The refusal of a future
`effective_from`, and of a backdated row older than the model's latest, are operator-approved (2026-12-15, after
#332).

- **When a lock is made.** The first time usage of a model is attributed to a task (at report time, in the same
  transaction as the row), the server locks that task and model. Where the model has prices, the lock is to the
  price in force at report time: the latest `model_prices` row of the model whose `effective_from` is on or before
  the UTC day of server time now; if two rows share the day, the higher id wins. The unique (task, model) and the
  store's immediate write lock make one lock under racing reports: the second report finds the lock and uses it
  (an 8b test, PLAN.md).
- **A model with no price.** The task has no lock for that model, and its tokens show with the words "no
  price", never as a zero. When a price row for that model is added (`ModelPriceSet`), in the same transaction the
  server locks every task that has usage of that model and no lock for it, and sets `price_id` on every usage
  row of that model that has no task and no `price_id`, both to the row just added. The lock takes the row just
  added, even if its `effective_from` is in the past. A model with no price row may take any past day (that is how
  earlier unpriced usage gets priced); a model that has one may not go earlier than its latest row (next point).
- **No backdated row older than the model's latest.** For a model that already has a price row, `ModelPriceSet`
  refuses an `effective_from` earlier than that model's latest `effective_from` (`invalid`, with the fixed reason
  "effective_from must not be earlier than the latest price date for this model"). A day equal to the latest is
  allowed: the higher id wins, and that affects only later locks. Operator-approved 2026-12-15, after #332.
- **No future prices in v1.** `ModelPriceSet` refuses an `effective_from` after the server's current UTC day
  (`invalid`, with the fixed reason "effective_from must not be after today (UTC)"). So every price row is in force
  when it is added, and no lock or `price_id` waits for a future day. This is a v1 limit, operator-approved
  2026-12-15 (after #332): a vendor's price change is entered on its day. The cause is that a task closed before a
  future price's day would get no more reports to lock it, and usage with no task has none to report against. Two
  consequences: usage reported on a vendor's price-change day, before the new row is entered, keeps the old price
  for good, since a lock never changes; and dates are UTC days, so an operator ahead of UTC cannot enter their local
  date just after midnight and must wait for the UTC day.
- **A lock never changes.** Once made, a lock is not updated or deleted, whatever price rows are added later.
  A task's cost for a model is always its tokens times its locked price. Price rows stay append-only.
- **Unattributed usage** (no task) has no task to lock. Each row stores its own `price_id`: the price in force
  when the row was first recorded. A row recorded when its model had no price gets its `price_id` when a price
  row for that model is added, in the same transaction (above), and never changes after. Later
  larger-output updates of the row (above) change its counts, never its `price_id`.
- **No re-lock in v1.** A wrong price is corrected by adding a new price row. That affects only tasks (and
  unattributed rows) that lock after it. A task that locked to the wrong price keeps it. This is a stated limit of
  v1, not an oversight.
- **`occurred_at` is used for one thing only:** the UTC day a message is grouped under in a daily total. It no
  longer picks a price.

**Cost is computed when it is read, from the lock; it is never stored.** For a message of a task, the price is
the `model_prices` row of the task's lock for the message's model. For an unattributed row it is the row's
`price_id`. The cost is the sum of each count times its price: `input_tokens`, `output_tokens` and
`cache_read_tokens` by their prices, and the two cache-write counts by the 5 minute and 1 hour prices. The two
cache-write counts are a split of the total, so the total is not priced as well (TOKENS-SPIKE.md, section 3).
Thinking tokens are already in `output_tokens`. A model with no lock (or an unattributed row with no `price_id`)
has its tokens shown and its cost left out, with the words "no price", never as a zero. Adding a price row never
changes the cost of a task that has a lock for that model. Because rows are never edited or deleted, the cost
that was shown at any past time can be rebuilt from the locks and the prices.

**Why integer nano-dollars, not decimal text.** SQLite has no exact decimal type. Text cannot be multiplied or
summed in SQL, and a float rounds. An integer count of nano-US dollars for one token is exact. The token
counts are summed in SQL; the cost is not (see below), because a sum of costs can overflow `int64`. One message's cost fits `int64`: at the limits, five counts of 1,000,000,000 times five prices of
10,000,000 is 5 x 10^16 nano-dollars, under the 9.2 x 10^18 of `int64`. A sum of many messages at the limits does
not fit: about 185 such messages overflow it, and SQLite's `SUM` over integers raises "integer overflow" rather than
wrap. So SQL never adds cost. A read sums the five counts of each group in SQL, for each model and each locked
price row (a count sum cannot overflow before about 9 billion messages at the limit, and if it ever did, SQLite
raises the same error, and the read answers `internal`, never a wrong figure), and the store multiplies each sum by its
price and adds the products in Go with `math/big`. The total has no limit to overflow, and is written as US dollars
with nine decimal places. A locked price is joined in SQL through `task_price_locks` or `token_usage.price_id`.
A price in US dollars for a million tokens is this number divided by 1,000, so every price with up to three decimal places is exact, and the known
ones (0.30, 3.75, 18.75) are. The API and the pages speak US dollars for a million tokens as decimal text, as
the operator reads prices on a price list. Core converts, and refuses a value with more than three decimal places
rather than rounding it (CONTRACT §8, `ModelPriceSet`).

**Retention.** v1 keeps every row (§9, question 5; revisit at about a million rows). A row is a few hundred bytes. The whole of the
spike's session, main file and 124 subagents, was 1,757 rows.

## 4. Tool surface (MCP)

Each tool's fields, errors and rules are in [CONTRACT.md](CONTRACT.md).
Tool names are short and unprefixed; the client adds the server prefix
(Claude Code: `mcp__plugin_cairnbook_cairnbook__task_start`). Each write tool takes
`agent`. Output is compact JSON or short text, designed to be read by a model.

Plan v1 (decisions D11 and D14) sets the agent surface for M1: 13 tools plus
the read tools `recall` and `search` (15 names). #305 (M6) adds `learning_recommend`,
and #306 adds `directive_propose` and `directive_proposal_list`, so the table below lists 18.
Until M1, the contract and `internal/core` still carried `event_list`,
`review_record`, `note_put` and `note_get`, and no MCP tool wrapped them. M1
removes them, and `event_list` folds into `task_get` (`section: events`). Each
tool also has a CLI command over the same HTTP API (`internal/cli`, built in M4), which
is how every harness other than Claude Code reaches Cairnbook.

In M1, `internal/mcp` registers the fifteen tools of the table below (eighteen from #306), each one
call of the service. Each write tool takes `agent`, which is the caller's agent
(CONTRACT §1.1). The two step tools that also name a step's assignee take it as
`assignee` instead, because there `agent` is the caller: `step_add` and
`step_update` (CONTRACT §3 names the field `agent` for both, and the MCP surface
differs from it only there).

| Tool | Purpose |
|---|---|
| `task_current` | The active task: brief, steps with display numbers, the last few events, and the directives that apply: those of the project and of the caller's role (`agent`, optional; CONTRACT §9 item 49). Called when the session-start block is missing or is not enough (D35). Directives are capped at 12, ranked, with `expired` and `omitted` counts (D16). |
| `task_start` | Create a task with its brief (title, goal, context, constraints, criteria, key files) and, optionally, its plan. Returns the id. |
| `task_get` | One task in full, or one section of it (`brief`, `steps`, `events`, `close`). `section: events` is the journal, paged; it replaces `event_list` in M1. |
| `task_list` | Recent tasks in this project, filtered by status. |
| `task_update` | Status, priority, owner, next action, blockers; edit the brief before work starts. |
| `task_close` | Outcome, summary, criteria results, lessons, mistakes, deliverables. Refused with a list of what is missing when the close policy is not met. |
| `step_plan` | Replace the task's pending steps with a list. Steps already started are kept. A pending step that has an event or a review is not removed: the call is refused, and the agent skips that step first (CONTRACT §3). |
| `step_add` | Insert one step after a given step. |
| `step_update` | Start, finish, fail or skip a step; record an attempt and a summary. Also writes the matching event. |
| `event_log` | Append a journal event. |
| `learning_add` | Propose a finding, pattern or agent note. |
| `learning_list` | Learnings by status, kind, project, target, task, category or deferral, each with its newest suggested decision. |
| `learning_recommend` | Suggest a decision on a proposed learning: accept, reject, defer or supersede, with a reason and what it cites. The status does not change; the operator decides (#305). |
| `directive_list` | Directives that apply to this project, optionally to one agent role. Capped at 12, ranked, with `expired` and `omitted` counts (D16). |
| `directive_propose` | Draft a directive from two or more learnings or tasks that say one thing, citing them as evidence. The operator ratifies or declines it (#306). |
| `directive_proposal_list` | Directive proposals by status, newest first, with each one's length against the 800-character budget (#306). |
| `recall` | Given a goal, return the directives, lessons, mistakes and similar past tasks that apply, across projects. Directives are capped at 12, ranked, with `expired` and `omitted` counts (D16). |
| `search` | Full-text search across everything above. |

Tools that do not exist on purpose: anything that changes a learning's
status (`learning_recommend` only suggests), ratifies or retires a directive (`directive_propose` only drafts one), deletes a task, or edits an event.

### 4.1 Session start

`cairnbook hook session-start` prints, for a SessionStart hook, a short block of
context: the active task (title, next action, current step), the count of
directives that apply, and one line saying that the block above is the task to
continue. Decision D35 (2026-11-17) removed the line that asked the agent to call
`task_current`: the block already carries the active task, its current step and its
next action, so the call is needed only when the block is missing or the agent needs
more (issue #206). When no task is active it says so in one line. It writes no
task, step, event or learning. Its one call is a read, and the first call of a project creates the
project's row on the server, as every first call does (CONTRACT §9 item 38). With
no project, no server, or a server that does not answer in 5 seconds, it prints
nothing on stdout, says why on stderr, and exits 0, so the session starts.

Plan v1 (decision D15) sets three hooks: `session-start`, `pre-compact` and
`stop`. All three are built. `session-start` came in M1 (issue #16), and
`pre-compact` and `stop` in M4 (issues #83 and #84). `cairnbook enable --agent
claude-code` installs all three in the project's `.claude/settings.local.json`.
Decision D34 (2026-11-17) changes this. When the cairnbook plugin is enabled in Claude
Code settings, enable says so and adds none of the three, because the plugin carries
them. The check is built (issue #193) and not released yet, so a binary from before it
still adds them as described here.

Decision D41 (2026-12-07, issue #299) adds two hooks and the `track` key of
`.cairnbook.toml`. `prompt-submit` runs on `UserPromptSubmit`: unless the project
sets `track = "off"`, it prints one paragraph that Claude Code adds to every prompt,
naming the active task and its current step, or saying that work starts with `recall`
and `task_start`. `pre-tool-use` runs on `PreToolUse`, matched on
`Write|Edit|MultiEdit|NotebookEdit`. Only when the project sets `track = "enforce"`
and no task is active does it print a PreToolUse deny, whose reason names `task_start`.
At any other level it reads only the project file and makes no call. A missing `track`
key is `nudge`. A value that is not `nudge`, `enforce` or `off` is reported on stderr
and taken as `nudge`. Both hooks fail open as `session-start` does. `cairnbook mcp`
also sends the task loop as its server instructions (`internal/mcp`, `Instructions`),
and the session-start block with no task adds the line `NoTaskNote`.

Issue #312 adds the at-close review. `post-close` runs on `PostToolUse`, matched on
`mcp__(plugin_cairnbook_)?cairnbook__task_close`, so it fires for the tool under
the plugin's name and under `claude mcp add`'s. It reads the task id from the
event's `tool_input` and checks with `task_get` that the task is closed, so a
refused close asks for nothing. It then lists the project's proposed learnings
that are not deferred, have no suggested decision, and were not proposed with
that task. When any are left it prints them, up to 10, as PostToolUse
`additionalContext`, asking the agent to call `learning_recommend` on each one
its work confirmed, contradicted or replaced, citing the task. The agent never
suggests a decision on its own task's learnings. It fails open as the others do,
and makes only reads. `review` in `.cairnbook.toml` is `auto` (the default) or
`manual`; at `manual` the hook reads only the project file and prints nothing, and
learnings get suggestions only from `/cairnbook:review-learnings`. A value that is
neither is reported on stderr and taken as `auto`.

**Token usage hook (operator-approved 2026-12-15 (D43); built in M6.5, phase 8c).** `cairnbook hook usage` is the plugin's
collector. It reads the new part of a Claude Code transcript and reports its token counts to the server. It sends
counts and ids only (§3.8). Claude Code runs it on `Stop`, `SubagentStop`, `PreCompact` and `SessionEnd`, and, as
the operator approved (§9, question 8), on `PreToolUse` for the two tools `step_update` and `task_close`, so that
usage already spent is reported before the step or the task changes. The plugin's `hooks/hooks.json` registers it
for all five, beside the hooks already there. The fifth registration is part of the collector: it takes the same
code and the same offset file as the other four, with the matcher naming `step_update` and `task_close`. The
matcher is `^mcp__(plugin_cairnbook_)?cairnbook__(step_update|task_close)$`, the form `post-close` uses for
`task_close` (that one without the anchors), since an MCP tool's name carries the `mcp__` prefix and a bare
`step_update|task_close` would match no tool. Claude Code tests a matcher with regular expression characters as an
unanchored JavaScript regular expression, so the `^` and `$` are what keep it from matching a longer tool name. `cairnbook enable` writes the same five, and `cairnbook doctor --agent claude-code` checks them: one line
for each registration, named `usage <event>`, and a `usage` line that shows the setting below. Its dry run runs the
command once, with an empty event, so it reads no transcript and makes no call. It is the first hook that writes.
Every other hook only reads.

- **What it reads.** It reads stdin as `hook_close.go` does (`hookStdin`, at most 1 MiB, one small struct): the
  fields `session_id`, `transcript_path` and `hook_event_name`, and for `SubagentStop` `agent_id`, `agent_type` and
  `agent_transcript_path`. `SubagentStop` reads the subagent's own file, `agent_transcript_path`, since a
  subagent's usage is in that file and nowhere else (TOKENS-SPIKE.md, section 2). The other three read
  `transcript_path`. On `SessionEnd` it also sweeps the session's subagent files, `<session>/subagents/agent-*.jsonl`,
  as the fallback named in §9, for a subagent whose `SubagentStop` never fired. A swept file's `agent_id` is the part of
  its name after `agent-`, and its `agent_type` is read from the `agent-<id>.meta.json` beside it: only that one field,
  from at most 64 KiB, nothing else in the file. A swept record that was not already sent takes the task and step
  active at `SessionEnd`, not the step its subagent ran under (CONTRACT §9 item 70). Re-sending a record the
  `SubagentStop` run already sent is harmless: the server keys on message id (item 66) and keeps the first arrival's
  attribution (item 67). A path must be absolute, end in `.jsonl` and name a regular file (not a link). Any other
  path is refused with a line on stderr. The sweep reads inside the same one-second deadline as the rest of the run.
- **How it reads.** `internal/transcript.Scan` from the saved offset. `Scan` consumes only whole lines, so a cut
  ends cleanly. A run reads at most 64 MiB of new bytes, across all its files, and the reading has a time of its own,
  half of the deadline (500 ms), so that what was read can still be sent in the time that is left:
  - The read stops at that time and keeps whole lines. When the time is up it ends the read at the next newline, so
    what was read ends at a line end, is sent, and the offset moves to it. The rest is read by the next run.
  - Files after the first are skipped once the reading time is spent (a `SessionEnd` run reads the session's file,
    then each subagent file). The next run takes them.
  - A line longer than a whole run's budget (64 MiB) has no whole line inside the section a run can read, and would
    stall the transcript for good. When nothing else has been read in the run, the reader skips such a line to its
    newline, counts it in the lines skipped for size on stderr, and goes on.
  - A line with no trailing newline is a line still being written. It is waited for: the read leaves it, and a
    later run takes it once its newline is there. An over-budget line whose newline is not yet written is waited for
    the same way.

  The collector then repeats the server's cheap field checks on each record
  (CONTRACT §4): a missing message id, model, session or time; a text field over 200 bytes, with a control
  character or a space at either end; a count that is negative or over 1,000,000,000; a time over 64 bytes, checked
  before it is parsed, or one that Go's RFC 3339 parser (`time.Parse` with `time.RFC3339Nano`, as the server uses) refuses. A record that fails is dropped on the
  client and counted on stderr. This is a first line of defence that saves a round trip. The design does not
  rest on it: the server checks every record on its own and refuses only the bad one (CONTRACT §9 item 65), so a
  check the collector misses, or a rule the two sides drift apart on, costs one record and never blocks the lines
  after it. A line with
  a cache-write total and no split is sent with the whole total as `cache_write_5m_tokens`, the default lifetime.
  The `session_id` of a record is the line's own `sessionId`, and the event's `session_id` when the line has none.
  The `agent_type` of a record is the event's, for a `SubagentStop`.
- **How it sends.** One call, `usage_report` (CONTRACT §4), through `internal/client`, in batches taken in file
  order. A batch holds at most 500 records and at most 512 KiB of encoded body, whichever limit is reached first,
  so it is always under the server's 1 MiB cap (§5.4): at the field limits one record is about 2.5 KB encoded, so
  500 such records would be over the cap, and the byte limit is what prevents that, not the count. With every text
  field at 200 bytes and `occurred_at` at 64, no valid record comes near 512 KiB. Still, any single record whose
  encoded size is over the batch limit is dropped on the client and counted on stderr, never sent alone, so a record
  can never make a whole call `invalid` and stall its transcript. The agent name
  is `CAIRNBOOK_AGENT` when it is set and valid. When it is not, the collector writes as the reserved name
  `usage-collector` (the operator's answer, §9, question 9). That is the one named exception to CONTRACT §1.1,
  where a write never falls back to a default name: the collector is a hook, not an agent, and no other write
  guesses a name. `usage-collector` is reserved: no agent may take it, and a `CAIRNBOOK_AGENT` of that value is
  refused by the usual name rule where the exception does not apply. The `harness` of a record is the client's
  name (`claude-code`; `opencode` for a collector written for it later), not the agent's name (§9, question 7).
- **When it saves the offset.** After each batch the server answers, not once at the end of the run. The offset
  saved is the end offset of that batch's last record, so the next run starts just after it. A batch the server
  answered counts as accepted whether or not it refused some of its records: a rejected record is counted on stderr
  and never sent again, since the offset has moved past it. A transport error, a timeout, or a refusal of the
  whole call stops the run and leaves the offset where the last answered batch put it, so the next run reads the
  rest again. Re-sending is safe: the server de-duplicates by message id (CONTRACT §9 item 66). When every batch
  of the run has been answered, the offset saved is the reader's own, `Result.Offset`, the end of the last whole
  line consumed, so lines that made no record (a bad line, a dropped record) are not read again either. This
  answers a stall in the earlier draft: the saved offset moved only at the end of a run, so a first read of a very
  long session cut off by the one second deadline made no progress, and every run read the same bytes again. Now
  every answered batch is kept, so a run cut by the deadline still moves the offset, and the next run carries on.
  The only data-independent stall left is a whole-call refusal, such as a client and a server that disagree on
  the shape of a request (an unknown key); the fix is the upgrade, and the stderr line names the refusal.
  - **An 8c change to the reader (built).** `internal/transcript.Usage` (the spike's reader) carries a per-record
    offset, which it did not before 8c: `EndOffset`, the byte offset just past the line on which the record's message
    id first appeared. That is the first line and not the last, on purpose. `EndOffset` survives a replacement:
    when a later line of the same id has a larger `output_tokens`, the reader's `add` replaces the record's counts
    (before 8c it replaced the whole entry), and `EndOffset` keeps the first line's end, not the winning
    line's. `Read` returns records in the order
    each id first appears, and lines of different ids can interleave, so the end of a record's last line may lie
    beyond the first line of a later record, and saving it would skip that record. The first line's end never
    does: every record after it started later, so nothing unsent lies behind it. A reply whose later lines (a
    larger `output_tokens`) fall beyond the saved offset is read again by the next run and sent as a repeat of its
    id, which the server de-duplicates, or replaces by the larger output (CONTRACT §9 items 66 and 67). A test
    pins `EndOffset` against a file with interleaved ids in which a later duplicate has a larger output.
- **Where the offset lives.** One small JSON file for each transcript, under `os.UserCacheDir()/cairnbook/usage/`,
  mode 0600 in a 0700 folder. The file's name is the hex SHA-256 of the transcript's path, so the path is not
  kept as text. It holds the offset, the file's size when it was saved, the length of its head (up to 4 KiB) and
  a SHA-256 of that head. Before each read the collector checks the file. If it is now smaller than the saved
  offset, or shorter than the saved head, or its head hashes differently, the file was replaced or truncated,
  and the read starts at 0. The server's idempotency makes that restart safe. The file is written to a temporary
  name and renamed, so a crash leaves the old state. State files not touched for 90 days are removed by
  `SessionEnd`. Two runs on one transcript at once may both send the same records. The server ignores the copy.
- **It never gets in the way.** It fails open, as D41's hooks do. Once its arguments are right it exits 0. A
  missing event, no project, no server, a refused call, a panic or a timeout prints nothing on stdout and the
  reason on stderr. On success it prints nothing at all, to the model or to the user. It sets its own deadline
  of one second for the whole run, well inside the 1.5 seconds `SessionEnd` allows (TOKENS-SPIKE.md, section 1).
  The spike's reads took a few milliseconds for the new part of a file, and under a tenth of a second for a first
  read of 15 MB. It does not use `hookTimeout`, which is five seconds. The run bounds itself, and the hard cap is a
  `timeout` of 5 seconds that the plugin's `hooks.json` sets on the four registrations other than `SessionEnd`
  (`Stop`, `SubagentStop`, `PreCompact` and the `PreToolUse` one), and that `cairnbook enable` writes on the same
  four. Claude Code's default for a command hook is 600 seconds, and the self-bound does not cover finishing the
  current line (the first limit below), so without it a run could hold the session. `SessionEnd` has none, and needs
  none: Claude Code gives its hooks a shared 1.5 second budget, and a `timeout` set by a plugin does not raise that
  budget (one in a settings file would, for every `SessionEnd` hook, which is why `enable` writes none). A run that
  Claude Code kills at the cap resumes from the offset it last saved, since the offset file is written to a
  temporary name and renamed. Two known v1 limits, stated as limits and not as guarantees:
  - Finishing the current line after the read deadline is not bounded by the run. The read ends at the first newline
    after the time is up, so on slow storage a very long line can run past the one second deadline. When the read
    has records to send, the run then has no time left and saves nothing past the last answered batch: the next run
    reads the line again. When the read has no sendable records, the run still saves the reader's offset. On storage
    that stays slow, the same line can miss the deadline on every run, so that file can stop making progress. That
    is a second stall besides the whole-call refusal above. The `timeout` caps how long any one run can take.
  - An over-budget line is skipped to its newline only when nothing has been read yet in the run (see "How it
    reads"). In a `SessionEnd` sweep that is the case only when the session's own file had nothing new, since the
    sweep reads that file first and a file with nothing new uses none of the budget. Otherwise the line is left in
    place in a swept subagent file. What lies behind it waits until a run reads that file first, as a `SubagentStop`
    run does. For a swept file whose `SubagentStop` never fired, which is the case the sweep is for, such a line may
    never be collected.
- **The setting.** `usage = "on" | "off"` in `.cairnbook.toml`, as `track` and `review` are. At `off` the hook
  reads only the project file, makes no call, reads no transcript and saves no state. A value that is neither is
  reported on stderr and taken as the default. The default is `on` (§9, question 1), so a project that installs the
  plugin gets usage without a step. The key lives in the committed project file, so it is a choice for the project, not for one person.

What Claude Code does with each hook's output follows the hooks reference,
https://code.claude.com/docs/en/hooks.md:

- `session-start` prints the block above. `enable` registers it with the
  matcher `startup|resume|clear|compact`, so it runs again after `/compact`. The
  reference says a SessionStart hook's plain stdout is added to Claude's context.
  This is what is meant to carry a task across `/compact` in Claude Code. The M4 hand
  check (section 3) passed on 2026-11-06 by operator ruling, not under its rule as
  written: the agent also called `task_current` after the compact, which the hook text
  of that run asked for and the rule counts as not run. D35 settles the design side of
  that conflict: the hook text no longer asks for the call. The M4 rule is not changed,
  and the change is built and not released yet (issue #206). See
  [M4-HAND-CHECK.md](M4-HAND-CHECK.md#recorded-result).
- `pre-compact` prints the same block. It is installed, as D15 names it. The
  reference says a PreCompact hook's plain stdout becomes instructions for the
  compaction summary. That is not the same as the SessionStart route, which adds
  stdout to Claude's context. The effect in Claude Code is not confirmed in a live
  session (issue #26), so the skill does not rely on it: after `/compact`, the
  session-start block is the one that reaches the agent.
- `stop` prints one line of JSON, `{"systemMessage": ...}`, when a step of the
  active task is active with no summary, and nothing otherwise. The reference
  says `systemMessage` is a warning shown to the user. It is not added to
  Claude's context.

`cairnbook doctor --agent claude-code` warns when the SessionStart matcher does not
name `compact`, since a matcher without it does not carry a task across
`/compact`.

## 5. Architecture

The target after M2: one server, no local backend. D2 designed a local backend,
and D11 cut it before it was built; §5.3, "The server", says what replaces it.
M1 builds the server-only adapter and the `internal/api` handlers. In M1 the
shipped binary had no network listener and no `cairnbook serve`: `cairnbook serve` came
in M2, and M1's tests ran against an in-process server (D19).

```
            ┌──────────── project ─────────────┐
            │ client (Claude Code, OpenCode…)  │
            │ cairnbook plugin: MCP entry, skill,  │
            │   hooks                          │
            │ .cairnbook.toml                      │
            └───────────────┬──────────────────┘
                            │ MCP stdio (the CLI from M4)
                    ┌───────▼────────┐
                    │   cairnbook mcp    │
                    └───────┬────────┘
                            │ HTTP + API key
                    ┌───────▼──────────┐
                    │   cairnbook serve    │
                    │ HTTP API, web UI │
                    └───────┬──────────┘
                    ┌───────▼────────────┐
                    │  core service      │  validation, policy, identity
                    ├────────────────────┤
                    │ store (SQLite)     │
                    └────────────────────┘
```

### 5.1 Packages

| Package | Job |
|---|---|
| `internal/core` | The `Service` interface and its implementation: every rule (close policy, status transitions, operator-only changes) lives here and nowhere else. |
| `internal/store` | SQLite access, migrations, FTS. Typed queries; no SQL in handlers. |
| `internal/api` | HTTP handlers. Thin: decode, call `core`, encode. Built in M1: handlers only, in the form of §5.4. The M1 binary had no network listener (D19). The `cairnbook serve` listener of M2 mounts them (D20). |
| `internal/client` | A `Service` implemented over HTTP. It is how every client reaches `cairnbook serve`. Built in M1: tested against an in-process `httptest` server (D19); M2 runs it against `cairnbook serve`. Its form is §5.4. |
| `internal/mcp` | MCP tools. Each tool calls `Service` through `internal/client`, which talks to `cairnbook serve`. It never touches the store. Built in M1. |
| `internal/cli` | Built in M4 (#87). The CLI sub-commands for tasks, steps, events, learnings, directives, `recall`, `search` and `prime`, all with `--json`. Calls `internal/client`, never the store. |
| `internal/identity` | Project resolution from `CAIRNBOOK_PROJECT` and `.cairnbook.toml` (§2.1) is built. Agent and session resolution come later. |
| `internal/auth` | API keys and scopes (server mode). |
| `internal/ui` | The web pages, embedded in the binary. |
| `internal/conformance` | The conformance suite that checks any `Service`. |
| `cmd/cairnbook` | One binary with sub-commands. |

The `Service` interface is the contract. One test suite, the **conformance
suite**, runs against the local implementation, the HTTP client, and later
any other backend. A behaviour exists when the conformance suite says so.

### 5.2 Commands

| Command | Does |
|---|---|
| `cairnbook init` | Writes `.cairnbook.toml` with `--project` and `--server`, in the project directory: `CLAUDE_PROJECT_DIR` when it is set, else the working directory, the directory §2.1 starts its walk from. Built in M1. It writes the file whole or not at all. It does not contact the server: the project is registered by its first call (CONTRACT §1.1). It is idempotent, never changes a value the file has, and below a project file with the same values it changes nothing. It refuses a server URL with a user name or password. In a folder that holds the old `.cairn.toml` and no `.cairnbook.toml`, it refuses with the rename to make, and writes nothing (#244). `--help` prints to stdout. |
| `cairnbook mcp` | The MCP stdio server. Requires `server` or `CAIRNBOOK_SERVER` and refuses to start without one (M1, D11). Built in M1: server only, through `internal/client`; it never opens a database and listens on nothing. |
| `cairnbook serve` | HTTP API and web UI. Flags for address, TLS and the database path. Built in M2 (D20), and it is the binary's only listener; its handlers landed in M1 (D19). The web UI is built in M3. |
| `cairnbook hook <event>` | Output for client hooks. `session-start` is built in M1; `pre-compact` and `stop` are built in M4 (#83, #84). `usage`, the token usage collector, is built in M6.5, 8c; it is the one hook that writes, and it prints nothing. What Claude Code does with each is in §4.1. |
| `cairnbook status` | The project, the server in use and the active task, for a terminal. Built in M1. |
| `cairnbook export <task>` | A task as Markdown (`export task [id]`, built in M1). `export project` prints every task of the project, built in M4 (D22). |
| `cairnbook key add/list/revoke` | API keys for server mode, in the server's database (`--db`). Built in M2 (§8). `add` prints the key once; `list` shows names, scopes and times; `revoke` takes a name. |
| `cairnbook enable --agent <name>` | Built in M4 (#85). For `claude-code`, it adds the hooks (`session-start`, matched on `startup`, `resume`, `clear` and `compact`; `pre-compact`; `stop`; and, from D41, `prompt-submit` and `pre-tool-use`, matched on `Write|Edit|MultiEdit|NotebookEdit`; and, from #312, `post-close` on `PostToolUse`, matched on `task_close`) to the project's `.claude/settings.local.json`, and writes no MCP registration: that comes through the M5 plugin or `claude mcp add`. D34 (2026-11-17) adds that when the cairnbook plugin is enabled in Claude Code settings, enable says so and adds none of the hooks; that check is built (issue #193) and not released yet. enable names the settings file that enables the plugin, adds no hooks and writes nothing, and exits 0; a settings file that is malformed or unreadable counts as not enabled. For `opencode` and `pi`, which are EXPERIMENTAL, it also writes the MCP registration and the task-loop instructions. Before it writes an existing file, it copies the original to `cairnbook/backups/<project>` in the user's cache directory (`os.UserCacheDir`, outside the project), as a file of mode 0600 in a directory made 0700. `--dry-run` writes nothing. |
| `cairnbook backup --db <file> <out>` | A consistent copy of the server's database to a new file, mode 0600, while the server runs. Built in M2 (#74). §5.2.1. |
| `cairnbook restore --db <file> <backup>` | Replaces the database from a backup, behind a typed confirmation at a terminal. The old database is moved aside, never deleted. Built in M2 (#74). §5.2.1. |
| `cairnbook import bishop-memory` | One-time migration from a bishop-memory database (PLAN.md §5). Later and optional (D42). |
| `cairnbook doctor` | Checks the binary, the project file, the server and whether it answers as a Cairnbook server. Read-only. Built in M1. `--agent` (`claude-code`, `opencode` or `pi`) is built in M4 (#86): for `claude-code` it lists the cairnbook hooks in the settings files and runs each once against the server, and it warns when the SessionStart matcher does not name `compact`; a hook that no file holds is ok when the cairnbook plugin is enabled in one of them (D34); for `opencode` and `pi` (EXPERIMENTAL) it reports whether the registration and the instructions are in place. No file is written. |
| `cairnbook task` | `current`, `get`, `list`, `start`, `update` and `close` a task, each with `--json`. Built in M4 (#87). |
| `cairnbook step` | `add`, `update` and `plan` the steps of a task, each with `--json`. Built in M4 (#87). |
| `cairnbook event log` | Logs an event on a task, with `--json`. Built in M4 (#87). |
| `cairnbook learning` | `add` proposes a learning and `list` reads the project's learnings, each with `--json`. Built in M4 (#87). |
| `cairnbook directive list` | The directives that apply, ranked and capped at 12, with the `expired` and `omitted` counts, with `--json`. Built in M4 (#87). |
| `cairnbook recall --goal <text>` | What applies to a goal, as the `recall` tool gives it, with `--json`. Built in M4 (#87). |
| `cairnbook search --query <text>` | Full-text search, as the `search` tool gives it, with `--json`. Built in M4 (#87). |
| `cairnbook prime` | The session-start view for an agent with only a shell: the session-start block the hook writes, then the active task, with `--json`. Built in M4 (#87). |

#### 5.2.1 Backup and restore (M2, #74)

`cairnbook backup` and `cairnbook restore` open the server's database, so the logic is in
`internal/server` and the commands in `cmd/cairnbook` only parse flags and call it. The
reach guard names those two command files as the only ones that may import the
server package, beside `serve` and `key`.

**Backup.** The copy is made by `VACUUM INTO` into a file in a staging directory
of its own, made beside `<out>` by `os.MkdirTemp`: mode 0700, unpredictable name.
The copy is given the name `<out>` by `os.Link`, which fails on any existing
entry, a symbolic link included, so nothing is written over and nothing is written
through a link at `<out>`. The copy is made under umask 077 and is set to mode
0600. The staging directory is opened once as an `os.Root`, and its entries are
removed through that root. Before the copy, after it, and before the link, the
staging name is compared with the directory made, and a swap is refused (#129). A hard
link is required: on a filesystem without one the backup is refused, and the message says
the filesystem must support hard links. `VACUUM INTO` takes a path,
so the copy itself is written by name, and that window is narrowed, not closed:
the output directory must not be writable by other users, as `docs/DEPLOY.md`
requires (mode 0700, owned by the service user). An existing
`<out>` is refused, and so are `:memory:`, a `file:` name and a name with `?`. The
database is opened without migrating, so a
backup never changes the database it copies, and a file with no Cairnbook schema, or
a schema newer than this build, is refused. `VACUUM INTO` is one read transaction.
In WAL mode the copy holds every commit that finished before it began and no part
of a later one, and it does not block a writer or wait for one. The online backup
API restarts when its source changes under it, which a busy server does
constantly.

**Restore.** The steps run in this order and stop at the first refusal, with
nothing changed unless the step says otherwise:

1. Stdin must be a terminal. This is checked first, so nothing is read, locked or
   copied before it. The operator types the database path exactly as given, at
   step 4. There is no `--yes` flag in M2.
2. The backup is copied beside the database, and the copy is checked there: it
   opens, `PRAGMA integrity_check` returns `ok`, and its schema is not newer than
   this build. The checked copy is the one put in place, so the bytes verified
   are the bytes restored. A refused copy is removed with any `-wal` or `-shm`
   beside it, after the copy is closed.
3. If the database exists, it is first checked with a read-only open. A file
   that cannot be read as SQLite is not opened for writing at all, and takes no
   lock. Its SQLite lock bytes are read instead, with a read-only `F_GETLK`
   probe (`internal/server/inuse_unix.go`), which changes nothing and takes no
   lock. A lock held by another process refuses the restore, with nothing moved.
   When the probe finds none, the output says it cannot see every holder: an
   idle connection in rollback-journal mode holds no lock. Where the probe
   cannot run, the output says the lock could not be checked. The probe runs
   again just before the first move. It is built for Linux, macOS, FreeBSD and
   OpenBSD. Its tests run on Linux, the CI runner, and are run by the developer
   on macOS, which CI does not run; FreeBSD and OpenBSD are built and vetted,
   not run. On any other system the lock cannot be checked. The file is moved as
   it is at step 5, and the operator confirms that `cairnbook serve` is stopped. A
   readable database must not be in use. An exclusive lock is taken with
   `locking_mode=EXCLUSIVE` and a read, and an idle or busy open server holds
   the lock against it. `BEGIN EXCLUSIVE` alone does not do this in WAL mode,
   where it behaves as `BEGIN IMMEDIATE` and an idle reader is not blocked. The
   lock is held through the moves.
4. The operator types the database path. A prompt for an absent database says so.
5. For a readable database, under the lock and before any move, its `-wal` is
   folded in with `PRAGMA wal_checkpoint(TRUNCATE)`, which must report no busy
   frames and every logged frame checkpointed, and the database is switched to
   `journal_mode=DELETE`, which removes the `-wal` and `-shm`. A failure here stops
   the restore before anything moves. Then the files of the set that exist are
   moved to `<db>.pre-restore-<UTC>` (`20261031T101112Z`), in this order: the
   database file first, then its `-wal`, then its `-shm`. Each target name must be
   free before the first change, and a move that fails undoes the ones before it.
   Any file of the set still there after the moves is moved too. Each move is
   reported, and the directory is synced. An unreadable file is moved as it is,
   with no checkpoint, and the output says it was not a readable database.
   An absent database with a stray `-wal` or `-shm` beside its path is refused
   before step 2: nothing is copied or moved. The refusal names the files and tells
   the operator to check them, move them out of the folder by hand, and run the
   restore again. Nothing is deleted.
6. The checked copy is renamed to the database path, and the database is opened,
   which migrates it to this build's schema.

Nothing is deleted at any step. The move order is database, `-wal`, `-shm`, the
order the code uses. Once the checkpoint has run, the `-wal` is gone and the
database file alone holds the state, including what was only in its `-wal`. That
is tested by the directory listing and by reading a copy of the pre-restore
database file alone (`TestRestoreFoldsTheWALIntoTheKeptDatabase`). The `-shm` is
not removed by the switch, so it is kept and moved with the database, as the
report shows.

**If a restore fails.** Every error after the first move names the pre-restore
path and the step that puts the database back. That step is: stop `cairnbook serve`,
move any file now at `<db>` aside, then move each pre-restore file back to its
name with `mv`. The files are the ones the restore printed as moved: normally
`<db>.pre-restore-<UTC>`, and `<db>.pre-restore-<UTC>-shm` if it printed that one.
A restore that stopped before its first move changed nothing to undo. While a
`<db>.pre-restore-*` file sits beside an absent database path, `cairnbook serve` and
`cairnbook key add` refuse to create a database there, and name the file, so an
interrupted restore does not become an empty server. Those refusals also give the
start-fresh text: check the files, move each one out of the folder by hand to a
folder of the operator's own, then start `cairnbook serve` again. Nothing is deleted.
The stray refusal before step 2 gives the same instruction for a `-wal` or `-shm`
with no database beside it. The same steps are in the README under "If a restore fails".

#### 5.2.2 Exit codes of the CLI verbs (M4, #88)

The verbs that take `--json` (`task`, `step`, `event`, `learning`, `directive`,
`recall`, `search` and `prime`) exit with the code of the error kind of a failed
call, so a script or an agent with only a shell can tell a refusal from a missing
row without reading the message. The codes are the table in
`internal/cli/exit.go`, and `cairnbook --help` prints the same table.

| Exit | Meaning |
|---|---|
| 0 | success |
| 1 | a failure with no kind: an internal failure of the server, or one raised on this machine |
| 2 | a usage error, refused before any call: the message is on stderr, and nothing is on stdout |
| 3 | `invalid`: the request is malformed, a value is unknown, or there is no project or agent |
| 4 | `not_found`: the task, step, learning or directive is not in the caller's project |
| 5 | `refused`: a rule forbids the call now, such as a status move or the close policy |
| 6 | `operator_only`: an operator call made without the operator role |
| 7 | `no_route`: the path is not a call, so the server base URL is wrong |
| 8 | `unsupported_media_type`: the request body is not `application/json` |
| 9 | `unauthenticated`: the API key is missing, malformed, unknown or revoked |
| 10 | `read_only`: a write made with a viewer key |

Every kind of CONTRACT §1.2 reaches the CLI with its kind (#195). A `404` whose
body is not the wire form, such as a reverse proxy's page, has the kind `no_route`,
since the base URL is the likely fault. With `--json`, a failed call writes one line of
JSON to stdout, and nothing to stderr, for example
`{"error":{"kind":"refused","message":"close policy not met: summary, lessons","missing":["summary","lessons"]}}`.
The object holds `kind` and `message`; `missing` is listed only for a refused close.
The other commands (`status`,
`doctor`, `export` and the rest) exit 1 on a failure.

### 5.3 The server

Clients open no database. `cairnbook mcp` and the CLI send each call to
`cairnbook serve` over HTTP with the API key (D11). `cairnbook mcp` refuses to start
without a `server` (M1). The store stays inside `cairnbook serve`, and the web UI
is served by the same process. In M1 the shipped binary had no network
listener, and M1's flow ran against an in-process server bound to loopback
(D19). M2 adds `cairnbook serve`, the binary's only listener, as set out below.

D2 designed a local backend, in which `cairnbook mcp` would open a SQLite file on
the machine. D11 cut it before it was built, so there is no choice of backend
and no switch in `.cairnbook.toml`.

A project's data does not move automatically. `cairnbook serve` can be pointed at
an existing SQLite file to make it the server's own database.

**`cairnbook serve` (M2, D20).** Its flags:

- `--addr` is the address to listen on. It defaults to `127.0.0.1:8788`, which
  is the port of the server example in §2.1.
- `--db` is the SQLite file the server keeps its data in. It has no default: the
  operator names the file. It is created when it does not exist, with mode 0600,
  so no other user reads it. SQLite gives the `-wal` and `-shm` files beside it
  the mode of the database file, so they are 0600 too, and the umask can only
  narrow that. A file that already exists keeps its mode. A `:memory:` name or a
  `file:` URI is refused, since its data is gone when the process exits. A
  symbolic link to a file that does not exist is refused by name, so nothing is
  made at its target at the wrong mode.
- `--tls-cert` and `--tls-key` are PEM files. Give both or neither.
- `--behind-proxy` says a proxy in front of the server terminates TLS.

The bind policy is checked before the database is opened and before the server
listens:

- A loopback address (`127.0.0.0/8`, `::1`, or a name that resolves only to
  those) needs no TLS.
- Any other address, including `0.0.0.0`, `::` and an empty host, is refused
  unless TLS files are given or `--behind-proxy` is. The bind is then the one
  checked, so a host that resolves to a loopback address is listened on at it.
- A non-loopback bind also needs at least one active API key (§8).
- A loopback server with no active key starts. It prints one line on stderr
  saying every call is refused with `401` until a key exists.
- `--behind-proxy` with no TLS files, on a non-loopback address, prints one line
  on stderr. It says the server serves plain HTTP and that the proxy in front must
  terminate TLS, and that the port must be reachable only from that proxy. Without
  that, a client that can reach the port can go round the proxy and send its key
  in the clear.

The listener has these limits. Each call's body is capped at 1 MiB (§5.4), and
the server as a whole at 1 MiB plus 64 KiB. The header block is capped at 64 KiB.
`ReadHeaderTimeout` is 10 seconds, `ReadTimeout` and `WriteTimeout` 30 seconds
each, and `IdleTimeout` 120 seconds. TLS is at least 1.2. On SIGINT or SIGTERM
the server stops taking calls, and gives calls in flight 10 seconds to finish.

`GET /healthz` answers `200` with a fixed body, needs no key, and reveals no
version or configuration. Any other method on it is `405`, `HEAD` included. The
server has no connection cap and no request-rate cap. A flood
of calls with bad keys costs one indexed lookup each, so a cap belongs to the
proxy or the firewall in front, not to the server.

The server logs the method, the route path and the cause of each internal
failure, and the cause of each failed `last_used_at` write. It never logs a
header, a body or a key. [DEPLOY.md](DEPLOY.md) documents
both setups, TLS by files and TLS behind a proxy.

### 5.4 The HTTP wire form

`internal/api` serves the `Service` over HTTP, and `internal/client` is a
`Service` that calls it. Defined in M1 (2026-10-30), and tightened in M2
(2026-10-31) before any listener existed: the request rules and the versioning
rule below are the M2 text. M2 serves this form on
`cairnbook serve`, and from then on it is public API. It is written here rather
than in CONTRACT.md because CONTRACT says what each call does for an MCP
client and the CLI. This section is how the adapter reaches the server.

- **Routes.** Every call is a `POST`. Agent calls go to `/v1/agent/<call>`,
  for the 18 calls of §4. Operator calls (CONTRACT §8) go to
  `/v1/operator/<call>`. The names are the snake_case tool names: `task_current`,
  `task_start` … `search`, and `learning_decide`, `directive_ratify`,
  `directive_retire`, `directive_reaffirm`, `directive_proposal_decline` (#306),
  `project_settings_set`. Operator-approved 2026-12-15 (D43); built in M6.5, 8b: the agent route `usage_report`, the
  operator write route `model_price_set`, and the two read routes `model_price_list` and `usage_summary`, which
  join the UI reads of CONTRACT §8.1. `usage_report` is not an MCP tool: the plugin's hook calls it through the
  client (§4.1). A path that is no call is `404`,
  with the kind `no_route` and a message that names the server base URL to
  check. A method other than `POST` is `405`, with `Allow: POST`.
- **Request.** A JSON object with the call's fields, as the request types in
  `internal/core` name them. `task_current` takes none: an empty body or `{}`.
  A body with content must be sent as `application/json`. A parameter such as
  `charset` is accepted. A missing or other type is `415`, with the kind
  `unsupported_media_type`. A body that is empty, or only white space, is the
  zero request and needs no type. Each key must be written as its field is
  named, in the same case (`"title"`, not `"Title"`). A key given twice is
  refused at any level, so `400`. Event data has no field names, so it takes
  any key case, but a repeated key in it is still refused. An unknown field, a
  value of the wrong type, a second JSON value, and a body over 1 MiB are
  refused too: `400`, or `413` for the size. The server refuses unknown fields,
  so a misspelt field is not dropped.
- **Caller.** The headers `X-Cairnbook-Project`, `X-Cairnbook-Agent`,
  `X-Cairnbook-Session` and `X-Cairnbook-Client` carry the caller (CONTRACT §1.1). The
  role comes from the API key in `Authorization: Bearer <key>`, and only from
  it: the key's scope is the role (`agent`, `operator` or `viewer`).
  `X-Cairnbook-Role` is not read, so a client never sets its own role. A call with
  no project is `invalid`. A key that is missing, malformed, unknown or revoked
  is `unauthenticated`, answered `401` before the body is read. A `viewer` key
  is refused on every write route with `read_only` (`403`), and core is not
  reached. Operator routes are write routes, and an agent key on one is refused
  with `operator_only` (`403`) before the body is read. The four UI reads of
  CONTRACT §8.1 are the one read family under `/v1/operator/`, and a viewer key
  passes them (§5.5). A viewer's read of a
  project with no row is `not_found` and writes no row (CONTRACT §9 item 44).
  Each route is marked read or write
  in the route table of `internal/api`, and a route with no mark is not mounted.
  The resolver is `api.KeyCaller` over `internal/auth`. The header-trusting
  `api.UnauthenticatedHeaderCaller` is for in-process tests only, and the reach
  guard refuses it in non-test code (CONTRACT §1.1).
- **Success.** `200`, with the result as JSON, in the field names of the core
  types. Empty optional fields are left out (CONTRACT §1.3). A read of section
  `events` always carries `events`, as `[]` when the page is empty (CONTRACT §2).
- **Errors.** The status follows the kind, and the body is the `core.Error`
  the call returned, for example
  `{"error":{"kind":"refused","message":"close policy not met: summary","missing":["summary"]}}`.
  `missing` is there only for a refused close.

  | Kind | Status |
  |---|---|
  | `invalid` (a malformed request, including a key in the wrong case or given twice) | 400, 405 for a bad method, 413 for a body over the cap |
  | `no_route` (a path that is no call) | 404 |
  | `not_found` (a missing task, step, learning or directive) | 404 |
  | `unsupported_media_type` (a body that is not `application/json`) | 415 |
  | `refused` | 409 |
  | `operator_only` | 403 |
  | `unauthenticated` (a missing, malformed, unknown or revoked API key) | 401 |
  | `read_only` (a write made with a viewer key) | 403 |
  | `internal` | 500 |

  `internal` is a wire kind, not a core kind. It is the answer to any error
  that is not a `core.Error`, and to a panic in a call, which the handler
  recovers. Its message is always `internal error`, so the caller never sees
  the cause. The cause goes to the failure hook that `api.Handler` is given
  (`FailureHook`, nil discards it), so the server can keep it for its own
  record. A `http.ErrAbortHandler` panic is not recovered. `no_route`,
  `unsupported_media_type`, `unauthenticated` and `read_only` are wire kinds too,
  for the request faults that core never sees (CONTRACT §1.2).
- **The client.** It returns the `core.Error` the server named, with the same
  kind, message and missing list. A `no_route` answer is the exception: its
  message names the base URL the client was given, since the server cannot know
  it. Every body the client sends is `application/json`. Any other failure is a
  plain error that names the route and the status, and it is not a `core.Error`.
  The client ignores
  unknown response fields, so the server can add a field without a new prefix.
  Event data that is not JSON cannot be sent in a request body, so the client
  refuses that call before it is sent, with the message core gives for the
  same data in process (`core.CheckEventData`). The message is the same for the
  same data fault. With several faults the order differs: in process, a missing
  task id, an unknown kind or empty text is reported before the data; over the
  client, the data is checked first. A caller name that the headers cannot carry
  (a control character, or a space at either end) is refused by the client the
  same way, with core's message (`core.CheckCaller`), and is not sent. The names
  checked are the agent, the client and the session, as CONTRACT §1.1 says.
  With no HTTP client given, `client.New` uses one with a 30-second timeout. A
  successful answer over 16 MiB is an error. The server does not cap its
  answers, so the cap is the client's guard.
- **Versions.** The form stays at `/v1` until a breaking change, which takes a
  new prefix (`/v2`). A breaking change is one of these:
  - removing or renaming a field or a route;
  - changing the type or the meaning of a field;
  - adding a required request field;
  - refusing a request the server accepted before.

  Anything else is compatible, under two rules. Upgrade the server before its
  clients: always. Adding an optional request field is compatible only once the
  servers are upgraded, since an older server refuses the new field as unknown
  (`400`). Adding a response field is compatible, because the client ignores
  unknown response fields (pinned by a client test). Adding a wire error kind
  is compatible too: a client reads a kind it does not know as a plain error,
  which names the route and the status and is not a `core.Error`, so the caller
  gets the failure without its kind or message (pinned by a client test).

  The request rules above (exact keys, no repeated keys, `application/json`, and
  `no_route`) were settled on 2026-10-31, before any listener existed. No client
  was written against the form they refuse, so they are not a break of a served
  form. They apply from the first release of `cairnbook serve`.

Tests: `internal/client` runs the whole conformance suite over an `httptest`
server on loopback that wraps the handlers over a real `core` (D19).
`internal/api` tests the statuses, the error body, malformed requests, the
headers and the events key, and the key-case, repeated-key, Content-Type and
route rules (`strict_test.go`, `api_test.go`). `internal/client` tests the
no_route message, the Content-Type it sends and its tolerance of extra response
fields (`wire_test.go`).

### 5.5 The web UI

The web UI is served by `cairnbook serve`, in the same process, under `/ui/`
(M3, decisions D23 to D26). It renders HTML on the server, needs no JavaScript,
and loads embedded stylesheets. From M5b (D39, D40) it wears Carbon 3, the
rules in [WEB-UI-DESIGN.md](WEB-UI-DESIGN.md): it also loads embedded fonts,
pictures and one first-party script that only adds to a page, and every page
and action still works with the script off. M5b is being built: the foundation
(#254: tokens, fonts, layout, headers) is in; a line that says "M5b, not built
yet" describes what is still to come. Sign-in and the session rules are D23; the
viewer rule is D24; the reaffirm call is D26.

The pages call `core.Service` in process. They do not go through the HTTP wire
form of §5.4, so the UI keeps its own checks, and the rules it enforces are
listed here. The reads and operator calls it makes have the rules of CONTRACT
§8 and §8.1.

**Packages.** `internal/ui` holds the handlers, the `html/template` pages and
the stylesheet, embedded with `embed`. That is the package's name in this
document. `internal/auth` holds the session token, its hash, the sign-in and
session rules, and the interfaces the UI needs from the store. `internal/store`
holds migration 0006 and its queries. `internal/server/handler.go` mounts the UI
beside `/healthz` and `/`. The `/ui/` pattern is longer than `/`, and no API
route starts with `/ui/`, so the two cannot collide.

**Exported API the UI relies on.** Two additions
to the shapes §5.3 and §5.5 first gave.

- `auth.Resolver` has `Find(ctx, raw)`, the check of `Resolve` with the header already
  taken off. It does not move `last_used_at`, so sign-in can refuse an agent key without
  counting it as used. `TouchKey(ctx, id)` is the once-a-minute `last_used_at` write,
  which a session's request makes. `Resolve` is still the one call that reads a header.
- `productionHandler(st, logger, Transport)` in `internal/server` builds the handler a
  served server uses, and `Run` uses it. `Transport` says how the server is reached: `TLS`
  (it serves TLS itself), `BehindProxy` (a proxy terminates TLS), and `Loopback` (the listen
  address is loopback). `Secure` and `HSTS` follow from it. It wires the accounts of §5.6:
  the password sign-in, the key route behind the sign-in CSRF check and the per-address
  throttle, and the password change page. `Handler(st, logger)` and `NewHandler(st, logger,
  Transport)` are in a `_test.go` file, so no non-test code can use them. They build a
  key-only UI with none of those protections: `POST /ui/signin` is the one key form of this
  section with no sign-in CSRF value and no throttle, and `Handler` takes the zero
  `Transport`, so its cookie is not `Secure` and it sends no HSTS, which is wrong for any
  server reached over TLS or a proxy.

**The seam with the store.** `internal/ui` and `internal/auth` are guarded by the
reach guard, which bars `internal/store`, so neither imports the store. The
store is reached through two interfaces, and `internal/auth` names both:

- `auth.Lookup`, as the wire form already uses it: `FindActive(hash)` for the
  sign-in key lookup (an unrevoked key only), and `Touch(id, at)` for
  `last_used_at`. The write is conditional: one `UPDATE` that sets the stamp only when it is
  empty or at least `auth.TouchEvery` (a minute) old, so every path that writes it makes the
  same decision from the stored value.
- `auth.SessionStore`, for the session rows. `CreateSession` inserts a row.
  `ReadSession(tokenHash)` returns the row with its key's current scope and
  revocation, joined from `api_keys`. `TouchSession(tokenHash, at)` sets
  `last_seen_at`. `DeleteSession(tokenHash)` deletes one row. `DeleteExpired` takes
  two cutoffs, `expiredBy` (the absolute end, now) and `idleBefore` (now minus the
  idle lifetime), deletes the rows past either, and returns their count. The caller
  computes both, since the lifetimes are auth's and the store holds no policy.

`auth` decides whether a row is still live, from the lifetimes and the key's
state. The store only reads and writes. `internal/server` builds the adapter over
the store, as it builds `api.NewStoreLookup` for the wire form today, and passes
both interfaces to `internal/ui`. The adapter is the only UI code that touches the
store, and it sits in `internal/server`, which the reach guard exempts.

The reach guard (`internal/core/reach_guard_test.go`) does not change. `internal/ui`
and `internal/auth` stay guarded by default. Neither imports `internal/store`,
`internal/server` or `net/http/httptest`, and neither names a listener. `serverSide`
and `serverImportAllowed` stay as they are.

**Routes.** Every route is listed here. A path not in these tables is `404`,
and a wrong method is `405` with an `Allow` header. `GET /ui` answers `301`, a
permanent redirect to `/ui/`. The `/ui/` pattern matches every path below it, so
the dashboard answers only the exact path `/ui/`, and the UI's own router answers
any other unlisted path. A path the mux must clean first, such as `//ui/x`,
`/ui/./x` or `/ui//x`, gets the mux's own redirect to the cleaned path before the
UI routes it. The status of that redirect is the standard library's, and it can change
with the Go release, so the tests accept a `301` or a `307` and check the
headers. It carries the headers of Headers below, as every other answer under `/ui/`
does. The header middleware wraps the whole subtree, including those answers and
the `/ui` redirect (see Headers). Every page answers a request with no session
by redirecting to `/ui/signin`, with no `next` parameter, so a link cannot carry
a browser to another address. A POST to any path in the table without a POST row
is answered with the mux's `405`, and is not redirected: the mux matches the
method before any session is checked. The paths that take a POST are in the table below, and a
POST to one of them with no session is redirected like any form (#159).

| Method | Path | Does | Role |
|---|---|---|---|
| GET | `/ui/signin` | Sign-in page. A signed-in browser is sent to `/ui/`. | none |
| GET | `/ui/signout` | Ends the session and clears the cookie, then redirects to `/ui/signin`. | any session |
| GET | `/ui/` | Dashboard: the figures of CONTRACT §8.1. | operator, viewer |
| GET | `/ui/tasks` | Tasks across projects. Query: `project` (optional), `status` (repeatable), `q` (optional search text), `page` (optional, from 1; 20 tasks a page). Each row names the task's lesson, mistake and learning counts, leaving out a count of zero. | operator, viewer |
| GET | `/ui/p/{project}/tasks/{task_id}` | One task, in six sections with the ids `overview` (brief, facts, next action), `steps`, `journal`, `learnings`, `close` and `tokens`, always in that order. A nav of in-page links reaches each; with `app.js` they are tabs, picked by the URL hash (D40, #323). A closed task's header links to its close record with the lesson and mistake counts. `learnings` lists the learnings proposed with the task, from `learning_list` with `task_id`, each linked to its project's learnings page (#303), then the close lessons (`#lessons`) and mistakes (`#mistakes`); `close` holds the outcome, summary and deliverables. Operator-approved 2026-12-15 (D43); built (M6.5, 8d): the sixth section, `tokens`, after `close`, holds the task's token usage by step and by model (Token usage pages, below). | operator, viewer |
| GET | `/ui/p/{project}/learnings` | A project's learnings. Query: `status` (default `proposed`; `deferred` lists the proposed learnings set aside, #305), `kind`, `category`, `page` (optional, from 1; 20 learnings a page, #320). | operator, viewer |
| GET | `/ui/learnings` | Learnings across projects, from `learning_list` with `all_projects` (CONTRACT §5, item 50). Query: `status` (default `proposed`, or `deferred`), `kind`, `category`, `project` (optional, a project with a row), `page` (optional, from 1; 20 learnings a page, #320). A Clear link shows when a filter is set. Each row's title links to the learning's page. | operator, viewer |
| GET | `/ui/learnings/{id}` | One learning (#320): the record, the decisions made on it oldest first (who, when, status, note, the superseded_by link and a deferral's day), and for an operator the decision form. A learning that is a source of a directive carries a warning that names it. From `learning_list` with `id` (CONTRACT §5, item 62). A number that is not a whole number from 1 up is `400`, and a learning that does not exist is `404`. | operator, viewer |
| GET | `/ui/directives` | Directives across projects, as a compact list (#322). Query: `state` (`active` by default, or `retired`), `page` (optional, from 1; 20 directives a page). A Clear link shows when a filter is set. Each row's code and title link to the directive's page. | operator, viewer |
| GET | `/ui/directives/{code}` | One directive (#322), active, expired or retired: code, title, scope and its project or role, status, rule, applies when, rationale, reviewer check, example, review by, who ratified it and when, and its source, a learning (linked to `/ui/learnings/{id}`) or a proposal. For an operator, on a directive that is not retired, the reaffirm and retire forms. A code that is not of the form `D-0001` (`core.ValidDirectiveCode`) is `400` with a fixed message, and a code with no directive is `404`. | operator, viewer |
| GET | `/ui/directives/new` | Ratify form. Query: `from_learning` (optional learning id), or `from_proposal` (optional proposal id), which fills the form from that waiting proposal and lists its evidence (#306). | operator (a viewer gets `403`) |
| GET | `/ui/projects` | Project list. | operator, viewer |
| GET | `/ui/projects/{project}/settings` | A project's settings, as a form for an operator and as text for a viewer. | operator, viewer |
| GET | `/ui/search` | M5b (#260). Search across projects through `search` (CONTRACT §6) with `all_projects`, which needs no project for these roles (CONTRACT §9 item 54). Query: `q`, `kind` (repeatable), `cursor`. A blank `q` shows the form alone. The palette of `app.js` submits here. | operator, viewer |
| GET | `/ui/settings` | The browser's own settings (#324): one form, "Refresh pages", with Off, 15, 30 and 60 seconds, showing the value of the `cb_refresh` cookie (Off when there is none or it is not one of those). `?saved=1` adds "Saved." This is not a project's settings page. | operator, viewer |
| GET | `/ui/static/{file}` | The embedded files: `tokens.css` (generated from `internal/ui/tokens/tokens.json`), `app.css`, the fonts in `fonts/` and the pictures in `img/`; from #260, `app.js`. Each is served with its type. A name that is not an embedded file, a directory, or a file of another kind is `404`. | none |
| GET | `/ui/prices` | Operator-approved 2026-12-15 (D43); built (M6.5, 8d). The model price table: every price row, newest first, the models with usage that has no locked price, and for an operator the form that adds a row. From `model_price_list` (CONTRACT §8.1). See Token usage pages, below. | operator, viewer |
| POST | `/ui/signin` | Sign-in. Field: `key`. | none (no session yet) |
| POST | `/ui/learnings/{id}/decide` | `LearningDecide`. Fields: `status`, `superseded_by`, `note`, `until` (for `deferred`), `from` (`learning` on the form of the learning's own page, or a list address, below). The action carries the page's filter query and page number, so a failed decision shows the same list page. Redirects to the learning's project page; with `from=learning`, a success redirects to `/ui/learnings/{id}` and a failure shows that page again (#320). A `from` that is a list address, `/ui/learnings` or `/ui/p/{project}/learnings` with an optional query (no scheme, host, fragment, space or backslash), sends a success back to that list, with its filters and page, and a failure shows the learning's page with the same `from` kept; any other `from` is ignored, so the field is never an open redirect (#321). | operator |
| POST | `/ui/directives` | `DirectiveRatify`. The fields of CONTRACT §8, and `from_learning` or `from_proposal` when given. Redirects to `/ui/directives`. | operator |
| POST | `/ui/directives/proposals/{id}/decline` | `DirectiveProposalDecline` (CONTRACT §8, #306). Field: `note`, required: a blank note re-renders the directives page with the message. Redirects to `/ui/directives`. | operator |
| POST | `/ui/directives/{code}/retire` | `DirectiveRetire`. Field `confirm` must be `yes`. Field `from`: `directive` on the forms of the directive's page and dialog, which return to `/ui/directives/{code}` on a success and show that page again on a failure; any other value is ignored and the action returns to `/ui/directives` (#322). | operator |
| POST | `/ui/directives/{code}/reaffirm` | `DirectiveReaffirm` (CONTRACT §8). Field: `review_by`, optional. Field `from`, as for retire. | operator |
| POST | `/ui/projects/{project}/settings` | `ProjectSettingsSet`. Fields: `display_name`, `parallel_tasks`, and the five close-policy switches. | operator |
| POST | `/ui/prices` | Operator-approved 2026-12-15 (D43); built (M6.5, 8d). `ModelPriceSet` (CONTRACT §8): appends one price row. Fields: `model`, `effective_from` (optional, today by default, never after today, and never earlier than the model's latest price date), and the five prices in US dollars for a million tokens. Redirects to `/ui/prices`; a refused form shows the page again with the message and what was typed. | operator |
| POST | `/ui/settings` | Saves the refresh choice in the `cb_refresh` cookie (#324). Field: `refresh`, one of `off`, `15`, `30`, `60`; any other value is `400` with a fixed message that does not repeat it, and no cookie is set. It calls no core tool. It makes the session, origin, body and CSRF checks of Forms, and not the role check, so a viewer may post it. Redirects `303` to `/ui/settings?saved=1`. | operator, viewer |

**Built so far.** Every route of the table is built: the read pages, the ratify form and
the action routes, and, since M6.5 8d, `GET /ui/prices`, `POST /ui/prices` and the `tokens` section of the task page.
The operator's check of those three pages is still to do, after the merge. A path not in the table is `404`, and a wrong
method on a listed path is `405`.

**Actions.** Each POST runs after the form checks of Sessions (session, origin, role,
body, CSRF), and then calls core with the signed-in key's name as the operator. A success
redirects to the page that shows the result. A failed form re-renders its page with the
message, at the status of the Errors table, and keeps what the operator typed. A failed
decision re-renders the page its form was on: the project's learnings, or the list across
projects. A ratify into a project, and a settings save, name a project that must already
have a row. Core refuses a name with none itself (`not_found`, CONTRACT §8), so a misspelt
name creates no project row. The UI's check before the call only chooses the response form:
a ratify with no row is answered `400`, and a save with no row `404`. A retire without
`confirm=yes` is refused with `400`, and a reaffirm of a retired directive is `409`.

Each POST that changes state answers with a redirect to the page that shows
the result (post, then redirect), so a reload does not repeat it. A POST that
fails re-renders its form with the message, and the page keeps what the operator
typed, except the sign-in key.

**Choosing a project.** Three kinds of page. The cross-project pages (dashboard,
tasks, directives, projects) take no project, or a filter. The project pages
carry the project in the path, `/ui/p/{project}/`. Every page's project switcher
lists the first ten names from `project_list` (CONTRACT §8.1), in name order, in
one bounded read. When more projects exist, the header links to the projects page
with "more…", so a page costs the same however many projects there are (#156).
No current project is kept
in the session or in a cookie. A project name is checked with
`core.ValidProjectName` before it is used, and a name that fails is `404`. A
project page for a project with no row is `404` too (`not_found`, CONTRACT §9
item 44).

A project page checks the project first, before any other read. It calls
`project_list` with the name (CONTRACT §8.1), and a `not_found` answer is the
page's `404`. Only a project that exists is read further. This holds for the
operator and the viewer alike. Core creates a project row on a read by an operator
as it does for an agent (`ensureReadProject`), so the page's check is what stops a
mistyped name from creating a row.

**Sessions.**

- **Accounts change sign-in (D44, M6.6).** Operator-approved 2026-12-15; phases B and C are built, D and E are
  not. The Accounts milestone adds users with passwords and roles, and the sign-in and session rules in this list are what it
  changes. API-key sign-in stays for a transition and is retired at M8 (Roll-out). Phase A of M6.6 designed the
  change in §5.6 (approved by the operator on 2026-12-15); phase C built the sign-in and the account pages, and §5.6 is the
  text that governs them.
  One security rule runs through it: API keys never reach admin actions. The user, role, password-reset and
  key-of-others actions need a signed-in password session, for a key of any scope (operator answer 13, issue #330;
  §5.6.8).
- **Sign-in.** `POST /ui/signin/key` (the key form; `POST /ui/signin` is the password form, §5.6.4) trims the white space at each end of `key` and
  takes the result as the key, with no other change. It hashes the key with
  `auth.HashKey` (SHA-256, as DESIGN §8 gives) and looks up the row in
  `api_keys`. It accepts the key only when the row is not revoked and its scope
  is `operator` or `viewer`. Any other key is refused.
- **Token.** 32 random bytes from `crypto/rand`, unpadded base64url, held in the
  cookie. The server stores only the SHA-256 of the token, in hex, in
  `token_hash`.
- **Table.** Migration 0006 creates `ui_sessions`. The name is not `sessions`,
  which migration 0001 already uses for agent sessions (DESIGN §3.6).

  ```sql
  CREATE TABLE ui_sessions (
      token_hash    TEXT PRIMARY KEY,   -- hex SHA-256 of the cookie token
      key_id        INTEGER NOT NULL REFERENCES api_keys(id),
      created_at    TEXT NOT NULL,
      expires_at    TEXT NOT NULL,      -- absolute: created_at + 12 hours
      last_seen_at  TEXT NOT NULL       -- idle: last_seen_at + 2 hours
  );
  CREATE INDEX ui_sessions_expires_at ON ui_sessions(expires_at);
  CREATE INDEX ui_sessions_key_id ON ui_sessions(key_id);
  ```

  That is the table as migration 0006 made it. Migration 0012 (M6.6) rebuilt it: `key_id` is nullable and
  `user_id` (references `users`) is new, with a `CHECK` that exactly one of the two is set, so a row is a key
  session or a user session (§5.6.5, §5.6.10). The other columns and the indexes are as above, with
  `ui_sessions_last_seen_at` and `ui_sessions_user_id` added.

  Timestamps use the stored form of `store/codec.go`. Migration 0006 also
  creates `directive_reaffirmations` (D26, below): `id`, `directive_id`
  (references `directives`), `previous_review_by`, `review_by`, `reaffirmed_by`
  and `reaffirmed_at`, all `NOT NULL`.
- **Lifetimes (Bishop default; the operator approved 12 hours and 2 hours for user sessions, Accounts answer 8,
  D44, 2026-12-15; key sessions keep this status until M6.6 replaces them).** An absolute
  lifetime of 12 hours from `created_at`, and an idle lifetime of 2 hours from
  `last_seen_at`. The absolute lifetime does not slide. The idle lifetime does.
- **Each request.** The token's hash selects the row. The row is ended, the
  session deleted and the browser sent to sign-in, when the row is past either
  lifetime, when a key session's key is revoked or gone, when that key's scope is no
  longer `operator` or `viewer`, when a key session's key is owned by a disabled user (a key
  with no owner is not ended by this), or when a password session's user is disabled or gone (§5.6.5).
  For a key session the role is the key's scope now, read from `api_keys` on each
  request. For a password session it is the user's role now, read from `users` on each
  request (§5.6.1). The row keeps no role. A revoked key's sessions end
  at their next request.
- **Re-sign-in.** A sign-in on either form (`POST /ui/signin`, the password form, or
  `POST /ui/signin/key`, the key form) from a browser that already holds a live
  session deletes that session's row when the new one is made. The browser then
  holds one session, and the old token is dead. A refused sign-in leaves the old
  session as it was. A browser whose session is in the forced-change state is sent to
  the password change with a `303` instead (§5.6.5).
- **Stored activity.** `last_seen_at` is written at most once a minute, so the
  idle lifetime can end a session up to a minute early and never late. Each
  request of a key session also moves the key's `last_used_at` under the same
  once-a-minute rule as DESIGN §8. A password session has no key, so it moves none.
- **Sign-out.** `GET /ui/signout` deletes the row and sends the cookie again with
  `Max-Age=0`, same name, path and flags. `HEAD /ui/signout` also signs out, since a
  `GET` pattern matches `HEAD`, and the same low risk applies to it. A GET is acceptable here because the
  cookie is `SameSite=Strict`: a browser does not send it on a navigation begun
  by another site, so another site cannot sign a browser out. A page on the same
  site can still send that GET, since a different port on the same host is the
  same site. The effect is one sign-out, which signing in again undoes. That is
  accepted as low impact.
- **Cleanup.** Rows past either lifetime are deleted at each sign-in, and at most
  once an hour on the first request after the hour. A deleted row is not revived.

**Cookie.** Name `cairnbook_ui`, or `__Secure-cairnbook_ui` when `Secure` is set, so a
browser refuses the cookie unless it is marked `Secure`. Value: the token.
`Path=/ui`, `HttpOnly`, `SameSite=Strict`. It has no `Max-Age` and no `Expires`,
so it is a browser session cookie, and the server's lifetimes decide when a
session ends.

**Refresh cookie (#324).** A second cookie, `cb_refresh`, holds the browser's auto-refresh
choice: `off`, `15`, `30` or `60` (seconds). It has no `__Secure-` prefix, since it carries no
credential. `Path=/ui`, `HttpOnly`, `SameSite=Lax`, `Max-Age=31536000` (one year), and `Secure`
on the same rule as the session cookie. Choosing Off stores `off`; it does not delete the cookie.
It is read on the server only, on the dashboard, the tasks list and a task page, which draw the
interval as `data-refresh` on `<body>` when it is not off; `app.js` never reads a cookie. A missing
cookie, or a value that is not one of the four, is read as off. It changes nothing but that
interval, and is not part of the session: signing out leaves it.

Cookies are not scoped by port. Two Cairnbook servers on one host share the name, so
each one signs the other out. The `__Secure-` prefix does not separate them. DEPLOY.md
says so, and it is accepted for a host that runs one server.

A link from another site arrives as a top-level navigation with no cookie, since
`SameSite=Strict` withholds it. It lands on the sign-in page even while the browser
is signed in. A bookmark or a typed address is not cross-site, so it sends the
cookie. That is accepted.

`Secure` is set whenever the server serves TLS (`--tls-cert` and `--tls-key`) or
runs with `--behind-proxy`. The bind rule of §5.3 means every non-loopback server
is one of those two, so a cookie from a non-loopback server is always `Secure`.
On a plain-HTTP loopback server the cookie is not `Secure`. Some browsers do not
accept a `Secure` cookie set over plain HTTP even on loopback, so the flag would
stop sign-in there. The only plaintext path is the loopback interface, which no
other host can read. A process on the same machine that can read the browser's
cookies could already read the key typed at sign-in.

**CSRF.** Every form that writes carries the hidden field `csrf`. Its value is
derived, not stored: HMAC-SHA256 with the key set to the session token from the
cookie (the cookie's value, as the browser sent it) and the message set to the
fixed label `cairnbook-ui-csrf`, encoded as unpadded base64url. Each form is rendered
with the value for its own session, and no form that writes is rendered without
it. On a POST the server takes the cookie's token, computes the same value, and
compares it with the field in constant time (`hmac.Equal`). Nothing is stored, so
`ui_sessions` has no column for the token. The cookie is `HttpOnly`, so a page
cannot read the token to forge the field, and an HMAC output does not reveal its key.

Each POST is checked in this order:

1. The session. No session: redirect to sign-in, and nothing is done. A password session in the forced-change
   state is sent to `/ui/account/password` with a `303`, and nothing is done, on every route except the ones
   §5.6.5 names (the password change page, sign-out and the static files).
2. The origin. If `Origin` is present, it must equal the request's scheme and
   `Host`. The scheme is `https` when TLS is served or the server runs with
   `--behind-proxy`, and `http` otherwise. The proxy must pass `Host` through
   unchanged (DEPLOY.md). An `Origin` of `null` is refused. Under
   `Referrer-Policy: same-origin` a real same-origin form sends its true `Origin`,
   so `null` has no legitimate sender. If `Origin` is absent, `Sec-Fetch-Site`,
   when present, must be `same-origin`. A POST with neither header is refused.
   A refusal at this step is logged on the server log line with the `Host` and
   `Origin` values, which show the cause of a proxy that rewrote `Host`. Each value
   is quoted and cut to 200 bytes before it is logged, since either is text the
   client chose. The page never shows them. It shows the message under **CSRF**.
3. The role. A viewer's POST is `403` with the kind `read_only`, answered before
   the body is read, as §5.4 does for the wire form. There are two exceptions. `POST /ui/settings` (D24) skips
   only this role check, for every session, key sessions included. The writes of `/ui/account/` replace the
   role check with a check of the session kind: any key session, of any scope, is `403` `session_required`
   (§5.6.8 item 4), and a password session of any role, a viewer included, passes it and may post only its own
   password change and its own keys within the creation matrix (§5.6.3; a viewer's own keys are `viewer` keys
   only, the "Viewer exception" bullet of §5.6.8).
4. The body, read up to 64 KiB. A larger body is `413`.
5. The `csrf` field, then the action.

A failed origin check or a failed CSRF check is `403` with the message "The form
could not be verified. Load the page again and try again." It does not end the
session. Sign-in has no session, so it has no session CSRF token. Both sign-in
forms take the sign-in CSRF check instead (§5.6.4: `signinCSRFOK`, called from the
password and key sign-in handlers). Their origin check (step 2) applies, and CSP
`form-action 'self'` limits where a form can post.

**Headers.** Every answer under `/ui/` carries these, including the sign-in page,
error pages, the `404` and `405` answers, the `/ui` redirect and the stylesheet:

- `Content-Security-Policy: default-src 'none'; script-src 'self'; style-src 'self'; img-src 'self'; font-src 'self'; form-action 'self'; frame-ancestors 'none'; base-uri 'none'` (D40; before M5b it had no `script-src` and no `font-src`).
- `X-Content-Type-Options: nosniff`
- `Referrer-Policy: same-origin`. A same-origin form then carries its true
  `Origin`, which the origin check needs. Under `no-referrer` a browser sends
  `Origin: null` for the same form, and every POST would be refused. Cross-origin
  requests still get no referrer.
- `Cache-Control: no-store`
- `Strict-Transport-Security: max-age=31536000`, when the server serves TLS itself
  (`--tls-cert` and `--tls-key`) on a non-loopback address. It is not sent on a
  loopback address, and it is not sent behind a proxy, which may set its own. The
  reason for the loopback rule is that HSTS is scoped to the host name, not the
  port. A trusted local certificate on `localhost:8443` would make every other
  `http://localhost:<port>` the browser visits switch to https for a year, with no
  setting in the docs to undo it. DEPLOY.md says so too.

The middleware wraps the whole `/ui/` subtree. The server registers `/ui` and
`/ui/` on the mux to the same wrapped handler, so the `/ui` redirect carries the
headers too.

`script-src 'self'` lets a page run `/ui/static/app.js` and nothing else:
no inline script, no `eval`, and with no `connect-src` the script cannot fetch. With
`style-src 'self'`, a page has no `style=` attribute and no inline `<style>`
element; styling comes from `tokens.css` and `app.css` only. `font-src 'self'` lets
the stylesheets load the embedded fonts and nothing else.

**Sign-in.**

- The key form, kept for the transition, is on its own route, `POST /ui/signin/key`
  (§5.6.4). The password form is `POST /ui/signin`. Both are covered by the sign-in
  CSRF check and the per-address throttle (§5.6.4, §5.6.6).
- An agent key is refused: "This is an agent key. The web UI signs in operator
  and viewer keys." Any other refusal (malformed, unknown, revoked, or not
  starting with `cairnbook_` or `cairn_`) reads "The key was not accepted." Both are answered
  with the form again at status `401`. DESIGN gives no status for a refused key,
  so `401` is the choice here. Every key refusal comes from `core.KeySignIn`, as §5.6.4 sets out.
- The key field is `type="password"`, so the key is not shown on the screen.
  `autocomplete="off"` asks the browser not to offer to save it. Browsers and
  password managers may ignore that request, so the page does not promise that
  the key is never saved.
- No error text repeats what was typed. The key is never logged: the redaction
  of §5.3 applies to any cause that carries one.
- The sign-in body is capped at 4 KiB.
- The served server throttles both sign-in forms per client address, with one
  throttle shared by `POST /ui/signin` and `POST /ui/signin/key` (§5.6.6). A proxy
  or firewall must also rate-limit `POST /ui/signin` and `POST /ui/signin/key` per
  client address: this is a requirement of the deployment (DEPLOY.md), not an option,
  and it is also where an attack across many addresses is blocked (§5.6.6). The 256
  random bits of a key are what make guessing it pointless.
- Over a non-loopback address the key crosses the network in the sign-in body.
  That relies on TLS by files or by the proxy, which §5.3 already requires for
  every non-loopback server.
- Success redirects to `/ui/`. The key is kept nowhere in the browser.

**Viewer mode (D24).** A viewer sees every page in the table above, proposed
learnings included, read-only. No action form is rendered for a viewer: no
decide, ratify, retire or reaffirm form. A viewer who requests an
action page (`/ui/directives/new`) gets `403`, kind `read_only`. Every POST from a
viewer is `403`, `read_only`, and core never sees it, with two exceptions:
`POST /ui/settings`, and a viewer's password session posting its own password change and
making and revoking its own `viewer` keys on `/ui/account` (§5.6.8), which write account rows and no
Cairnbook project data. A viewer key session gets only the first. The settings route
sets only the browser's `cb_refresh` cookie, writes
nothing on the server and calls no core tool. It keeps the session, origin,
body-size and CSRF checks and skips only the role check, so the viewer can choose
an auto-refresh interval and the settings form is rendered for a viewer. The viewer
is still read-only for every piece of Cairnbook data. This exception was added on
2026-12-14 for #324 by the orchestrator in the operator's absence. The operator
confirmed it on 2026-12-15. Core treats the viewer as
an agent for reads and refuses no read on that account (`internal/core/caller.go`),
so the UI's role check is the only guard on the viewer's writes, and it runs
before the body is read.

**Operator name.** An operator call from the UI passes the signed-in key's name,
from `api_keys.name`, as the caller's agent. The browser supplies no name. That
name is what `decided_by` and `ratified_by` record, and what
`directive_reaffirmations.reaffirmed_by` records. The name is the key's, not a
claim the caller makes (§8). Key names are checked when a key is made (§8).

**Pages.** Each page shows the following. All of it is read-only except where a
form is named.

- **Dashboard.** The figures of CONTRACT §8.1 `dashboard`, each with a link to
  the list that holds its items: running tasks to `/ui/tasks?status=active`,
  `proposed_learnings` to `/ui/learnings`, `blocked_tasks` to
  `/ui/tasks?status=blocked`, and `expired_directives` to `/ui/directives`. The
  30-day quality figures, the six monthly rows and the directive counts have no
  list of their own, so they carry no link. The page shows each rate as a count
  and a percentage, with the percentage left out when its base is zero.
- **Tasks** (`/ui/tasks`). A table of id, project, title, status, priority and
  `updated_at`. A filter form (GET) with a project select (All projects, then
  every project), a status select and a search field `q`, and a Clear link to the
  plain list that shows only while a filter is set. Below the table, a numbered
  pager (`<nav aria-label="Pages">`) with "Page N of M" and the total in words;
  the numbers show a window round the current page, with ellipses, and the
  current one is `aria-current="page"`. The pager is a shared view type and
  template block, so the other lists can use it. The page reads `task_browse`
  with `offset` and takes `total` from it. No action forms: the UI makes no task
  writes in M3.
- **Task** (`/ui/p/{project}/tasks/{task_id}`). The header: status, priority,
  owner, next action and blockers. The brief: goal, context, constraints,
  criteria and key files. The steps: number, title, agent, status, attempts and
  summary. The journal, newest first, 20 entries a page with an older link. A
  `review` entry shows its verdict and counts. A review with no `data` (written
  before M1) shows "no verdict recorded" (CONTRACT §9 item 39). The close record,
  for a closed task: outcome, summary, criteria with results and evidence,
  lessons, `no_lessons_reason`, mistakes with their impact, and deliverables.
- **Learnings** (`/ui/p/{project}/learnings`). Rows for the chosen status and
  kind: kind, title, body, target, rationale, example, the task link, status,
  `decided_by`, `decided_at` and `decision_note`. The page's project is checked
  first, as in Choosing a project. For an operator, a learning
  with status `proposed` carries a decide form: `status` (one of `accepted`,
  `rejected`, `superseded`), `superseded_by` (a learning id, required for
  `superseded`), and `note`. The UI requires a non-blank `note` for all three.
  This is a UI rule. The contract does not require it. The form starts with no
  `status` chosen, so each decision is a deliberate choice (#303). From #305 the
  form also offers `deferred`, with an `until` day (30 days ahead by default), and
  a learning shows its category, linked to its list, and its newest suggested
  decision: the verdict, the agent, the reason and links to what it cites. When
  there is one, the form starts on that decision with the reason as the note, so
  the operator confirms or changes it. The keys `a`, `r` and `d` choose accepted,
  rejected or deferred in the focused card's form, or the first one, and move to
  the note; nothing is sent until the operator submits. The status filter's
  `proposed` leaves out learnings deferred past now, and `deferred` lists them.
  From #320 the list pages by number, 20 to a page, through the shared pager
  (`internal/ui/pager.go`, the `pager` block of `layout.html`), reading
  `learning_list` with `offset` and taking `total` from it. Each title links to
  the learning's own page.
- **Learnings across projects** (`/ui/learnings`). The rows of the project page,
  each with its project, from `learning_list` with `all_projects` (CONTRACT §5 and
  item 50). It needs no project and creates no row. The dashboard's proposed
  learnings figure links here. An operator's decide form on a row posts to
  `/ui/learnings/{id}/decide`, and the redirect goes to that learning's project
  page. From #320 the filter row also has a project select: a project with a row
  reads that project's learnings and the page stays at `/ui/learnings`; a name
  with no row is `404`. A Clear link, shown only when a filter is set, leads back
  to the list with no filter. The filter row wraps, so there is no sideways
  scroll at 320 px. From #321 each proposed row also has its verbs as links in a
  row: Accept, Reject, Defer and Supersede. Each is a plain link to
  `/ui/learnings/{id}?decide={status}&from={this list}#decide`, so it works
  without JavaScript; `app.js` opens one decision dialog instead. A viewer sees
  none of them and no dialog (D24).

  > *Note, 2026-12-22 (D45, built in M6.6b item 3): "no sideways scroll at 320 px" above now
  > holds at every width (1440, 1024, 768 and 320 px): text wraps and a table stacks instead of
  > scrolling. The rule is in WEB-UI-DESIGN.md, "No horizontal scrolling at any width".*
- **Learning** (`/ui/learnings/{id}`, #320). The learning's title, kind, category,
  status as a word in a pill, project, task link, body, rationale, example and
  target; then **Decisions**, every decision made on it oldest first, each with
  who, when, its status, its note, the `superseded_by` learning as a link and the
  day of a deferral. A row written when history began says it was recorded before
  history was kept. For an operator, the decision form follows: a status, the
  `superseded_by` field, a note, and for a learning still proposed the Defer
  choice and its day. A learning that is no longer proposed offers no Defer, and
  its form says the note is needed because it changes an earlier decision (core
  refuses a re-decision without one, CONTRACT §9 item 62); the UI also requires a
  note on every decision, as above. The form posts to `/ui/learnings/{id}/decide`
  with `from=learning`, and the decision returns to this page. From #321 the
  page reads two query parameters. `decide` (`accepted`, `rejected`,
  `superseded`, or `deferred` while proposed) starts the form on that choice; any
  other value is ignored, not an error. `from` is a list address (`/ui/learnings`
  or `/ui/p/{project}/learnings`, with an optional query); when it is one, the
  form posts it as its `from` field and a decision returns to that list, and any
  other value is ignored. Under the learning is a row of verb links, Accept,
  Reject, Defer (only while proposed) and Supersede, with none for the status the
  learning already has; they go to this page with `decide` and `from`. With
  `app.js` a click opens the page's one `<dialog>` instead, filled from the
  link's `data-` attributes, with the source warning when the learning is a
  source of a directive. The dialog is drawn for an operator only, once. A
  viewer sees everything but the form (D24). When the learning is a source of a directive, the
  page says: "This learning is a source of directive D-XXXX. Changing its decision
  does not change the directive.", with the code linked. It shows in the form for
  an operator and on the page for a viewer, never twice. The page works without
  JavaScript.
- **Directives** (`/ui/directives`). Every directive of the chosen state, across
  projects, from `directive_browse` (CONTRACT §8.1), as a compact list (#322): one
  row each with the code, the title, the scope with its project or role, the state
  as a word in a pill (`active`, `expired` or `retired`) and the `review_by` day.
  The rule and the other text are not in the row. The code and the title link to
  the directive's page. The list pages by number, 20 to a page, through the shared
  pager. `directive_browse` has no offset, so the page reads the whole list a page
  at a time through its cursor (up to 100 reads of 100) and pages it here; it
  needs no change to CONTRACT. A Clear link, shown only when a filter is set (a
  state other than `active`), leads back to the plain list. When its box is too
  narrow (a phone, or a narrow card) the table stacks, each cell under its label,
  with no sideways scroll at any width. Each
  row's detail, the same as the directive's page shows, is already in the page, in
  a `<template data-directive="{code}">`; with `app.js` a click on the code or the
  title copies it into the page's one `<dialog>` instead of leaving the page (D40).
  The dialog has a Close button and an "Open the page" link, and Esc closes it,
  with focus back on the link. It does not close on a click on its backdrop, so
  a day typed in a form is not lost to a stray click. Without the script the links
  go to the directive's page. The head shows the active count, the expired count
  and the oldest `review_by`, from the dashboard figures. A button leads to the
  ratify form.

  > *Note, M6.8 item 8: on the active list, a "Left out by the cap" section follows the Proposed
  > section. A call returns at most 12 directives (D16), so for each project and role with more, it
  > lists the directives past the 12th in rank order, each linked to its page, in a card headed by the
  > project and the role ("no role" for a caller whose role has no directive of its own, and
  > "directive_list with no agent" for the listing in which every role's directives compete). It comes
  > from `cap_omitted` on the first page of `directive_browse`, asked for with `include_cap` by this
  > page only (CONTRACT §8.1, §9 item 110), which uses the capped reads' own ranking. A re-render of a
  > failed form omits the section. When the cap leaves nothing out, the section says so. Operators and
  > viewers read it alike, it holds no form, and it is plain markup, so it works without the script and
  > wraps inside its card at 320 px. The retired list has no such section.*

  > *Note, 2026-12-22 (D45, built in M6.6b item 3): the table stacks by the width of its own
  > box, not only on a phone, and no page scrolls sideways at any width.*
- **Directive** (`/ui/directives/{code}`, #322). The one directive: its code, title,
  scope and target, state, rule, applies when, rationale, reviewer check, example,
  review by, who ratified it and when, and where it came from (a learning, linked
  to its page, or a proposal). Reaffirmations are stored (D26) but no read gives
  them, so the page lists none. It answers for a retired directive too, so a link
  from a learning that is a source of a retired directive resolves. For an
  operator, a directive that is not retired carries two forms. A reaffirm form with
  a `review_by` date, which defaults to 90 days from today (UTC), and a retire form
  with a `confirm` checkbox. The retire form says that retiring is final, and
  that to keep the rule the operator should reaffirm it. Both post `from=directive`,
  so an action returns to this page. The same two forms are in each row's dialog.
  `directive_browse` has no read by code, so the page looks for the code in the
  active list and then the retired one.
  From #306 a "Proposed" section comes first, listing the directive proposals
  waiting in every project (`directive_proposal_list` with `all_projects`): each
  one's fields, its project and agent, its evidence linked to the learnings and
  tasks, and its length against the 800-character budget, marked when over. For
  an operator each carries "Open in the ratify form", which fills the form from
  it, and a decline form whose note is required. The ratify form shows a length
  meter for any directive: the six text fields' characters against the budget,
  updated as the operator types (`app.js`), with a warning past it that never
  blocks the submit. The dashboard's "Proposed directives" figure links to the
  section.
  The head and the list come from two reads, not one: the head from the dashboard
  figures, the list from `directive_browse`. At a `review_by` boundary, the
  expired count in the head and the expired flags on the rows can briefly
  disagree, for a page that is read between the two. One read would need a change
  to CONTRACT §9 item 50, which names the five UI reads, so the boundary is
  accepted (#166).
- **Ratify** (`/ui/directives/new`, operator only). The fields of
  `DirectiveRatify` (CONTRACT §8): `scope` (`global`, `project` or `agent`),
  `project` when the scope is `project`, `agent` when the scope is `agent`,
  `title`, `rule` (required), `applies_when`, `rationale`, `reviewer_check`,
  `example`, and `review_by` (optional, 90 days from today if left blank). A
  learning page's link passes `from_learning` as a hidden field and shows "from
  learning N". It fills no other field, so the operator writes the rule. Core
  refuses the call unless the learning is `accepted` (CONTRACT §8). So the link
  appears only on a learning whose status is `accepted`, and on no other. A
  `from_learning` that names no learning re-renders the form at `400`, with the
  typed values and the message "from_learning names no learning", rather than
  answering `404` (#161).
- **Projects** (`/ui/projects`). A table of name, `display_name`, `last_seen_at`,
  whether parallel tasks are on, and how many of the five close-policy switches
  are on. A link leads to each project's settings. The page has no "new project"
  form, because a project is created by its first agent call (CONTRACT §1.1).
- **Project settings** (`/ui/projects/{project}/settings`). `display_name`,
  `parallel_tasks`, and the five close-policy switches, each as an on/off select.
  A select always sends its value, so every switch reaches the call, which
  requires them all (CONTRACT §9 item 23). The page warns that changing the close
  policy changes what `task_close` accepts from every agent in the project. A
  viewer sees the same values as text.

**Token usage pages (operator-approved 2026-12-15 (D43); built (M6.5), phase 8d; the operator's check of the three pages is still to do).** Three additions, and a "Prices" item in the top nav (operator decision, 2026-12-16), shown to operators and viewers, that links to `/ui/prices`. They read `usage_summary`
and `model_price_list` (CONTRACT §8.1) and call `ModelPriceSet` (CONTRACT §8). Every rule of §5.5 holds for them
as it does for the other pages: D40 (no fetch, no inline script, no `style=`), every link and form works with
`app.js` off, and no sideways scroll at any width. A table on these pages carries the `stack` class, so when its
box is too narrow (64rem or less for the wide ones, such as the Tokens tab's tables) each row stacks under its labels. Counts, ids, times and money are set in Geist Mono (WEB-UI-DESIGN.md, Type).
There is no chart: WEB-UI-DESIGN.md bars bar charts and donuts, and a table states every figure.

> *Note, 2026-12-22 (D45, built in M6.6b item 3): the Tokens tab's tables no longer sit in a
> scrolling wrapper. At 1440, 1024, 768 and 320 px text wraps, and a table that cannot fit
> stacks. See WEB-UI-DESIGN.md, "No horizontal scrolling at any width".*

- **Tokens tab.** The task page's sixth section, id `tokens`, after `close`. The order of the six is `overview`,
  `steps`, `journal`, `learnings`, `close`, `tokens`, and the tab list and the hash rules of #323 cover it as
  they cover the five. It shows two tables for the task: totals by step (the step's number and title, the
  messages, the five counts, the cost), with one row for tokens not tied to a step, and totals by model, with
  the same columns. A row whose model has no price shows its tokens and the words "no price" where the cost
  would be, and a link to `/ui/prices`. The by-model table also shows, for each model, the task's locked price
  (the five prices in US dollars for a million tokens) and the date it was locked (§3.8, "The price lock"), so the
  operator sees which price the task's cost rests on; a model with no lock yet shows "no price". A total cost is
  shown as the sum of the priced rows, with a line that says how many messages had no price when any did. A task
  with no usage says so in one line. From two reads of `usage_summary` for the task, one grouped by step and one
  by model, in one read transaction each. A viewer sees it as an operator does, apart from the link to the price
  form (a viewer sees tokens and cost, §9, question 6).
- **Dashboard totals card.** One card, "Tokens, last 30 days", after the waiting figures: for each model, a
  row of a table with the messages, the five counts and the cost, with a total row. It is a
  table, not a chart. The 30 days are the 30 UTC days ending today. It is read by a call of `usage_summary`
  grouped by model, with `limit` 100 (the most a page may hold, CONTRACT §1.3), separate from `dashboard`, so the card and the other figures are not one snapshot, as the
  directives page accepts for its head (#166). A project's unattributed tokens are in it. The card links to
  `/ui/prices` when any model has no price.
- **Prices** (`/ui/prices`). The price rows, newest first: the model, the day it takes effect, the five prices in
  US dollars for a million tokens, who set it and when. Under it, the models with usage that has no locked price,
  each with its token total, so the operator knows what to add. For an operator, one form adds a row: `model`
  (a free field, filled from a link on an unpriced model), `effective_from` (a date, today by default, never after today, and for a model that already has a price never earlier than that
  model's latest price date: §3.8) and the five prices, up to three decimal places. The form says both date rules,
  and that a model with no price may take any past date. A row cannot be edited or deleted. A mistake is corrected by adding a
  row. The form says so, and says that a new row is used by tasks that lock a price after it, and never changes
  the cost of a task that has already locked that model (§3.8). A viewer sees the table and no form (D24).
- **As built in 8d (choices the design left open).** A cost is shown to four decimals, rounded half up, in US
  dollars; a cost that is not zero but rounds to zero shows `<0.0001`, so rows rounded one by one can differ from
  the rounded total. A row with a cost and some messages that had no price shows the cost and "+ N with no price".
  A total row, and the tab's total cost, are the summary's totals, which count every group, not only the rows
  shown. The tab and the card read at most 100 groups for each table and say "The first N of M" when there are
  more. A token card whose read fails shows one line, and the dashboard still renders; a tab whose read fails
  shows one line, and the rest of the task page renders. A refused price POST whose re-render cannot read the
  price list answers with the error page, and the typed values are lost. On the tab, an operator's "no price"
  links to `/ui/prices`, with the model filled in on the by-model table; a viewer sees the words and no link.

**GET filters.** The lists read their query as follows. A value outside the
listed set is `400`, and a `cursor` that does not decode is `400` on each paged list.

- `/ui/tasks`: `project` (a name that must have a row, else `404`), and `status`,
  which repeats. Every value in the query is a filter, and the form sets one.
  `q` is search text: it is trimmed and cut to 200 characters, never an error. `page`
  is a whole number from 1 to 100000, else `400` with a fixed message; a page past
  the last is `200` with an empty state and a link to page 1. The page does not read
  `cursor`.
- `/ui/learnings` and `/ui/p/{project}/learnings`: `status`, default `proposed`.
  The value `all` lifts the status filter, so every status is listed. `kind` is
  `finding`, `pattern` or `agent-note`, and empty is every kind. `category` is a
  category, as `learning_add` gives them. `page` is a whole number from 1 to
  100000, else `400` with a fixed message; a page past the last is `200` with an
  empty state and a link to page 1. From #320 neither page reads `cursor`. On
  `/ui/learnings` only, `project` is a name that must have a row, else `404`.
- `/ui/learnings/{id}`: `id` is a whole number from 1, else `400` with a fixed
  message; a learning that does not exist is `404`.
- `/ui/directives`: `state`, `active` by default, or `retired`. From #322 `page` is
  a whole number from 1 to 100000, else `400` with a fixed message; a page past the
  last is `200` with an empty state and a link to page 1. The page does not read
  `cursor`.
- `/ui/directives/{code}`: `code` is of the form `D-0001`, else `400` with a fixed
  message; a directive that does not exist is `404`.

**Escaping.** All output goes through `html/template`'s contextual escaping. A
stored value (a title, a rule, a note, a piece of evidence) is text. No
`template.HTML`, `template.URL`, `template.JS` or `template.CSS` is built from
stored data. Every link's path parts come from validated values: the project
name, the task id, the learning id and the directive code. Multi-line fields
are shown with a CSS class that sets `white-space: pre-wrap`, not with a style
attribute.

**Errors.** The UI answers a core error with the status the wire form gives it
(§5.4), as a page with the message in text:

| Kind | Answer |
|---|---|
| `unauthenticated` (no session, or a session that has ended) | `303` to `/ui/signin` |
| `read_only` (a viewer's write) | `403`, "This key is read-only." |
| `operator_only` | `500`, as `internal`. Not reached: the scope is checked before core is called, so no page or action sends core a call its role refuses (#162). |
| `invalid` | `400`, with the form re-rendered and the message shown |
| `not_found` | `404` |
| `refused` | `409`, with the form re-rendered and the message shown |
| failed origin or CSRF check | `403`, the message given under **CSRF** |
| body over 64 KiB | `413` |
| `internal` | `500`, "internal error". The cause goes to the server log through the failure hook, redacted, as §5.3 says. |

**Tests.** `internal/ui` tests each route's role gate, the order of the checks
above, the origin and CSRF failures, the four headers on every answer under `/ui/`
(and HSTS only when the server serves TLS on a non-loopback address), and the cookie's
flags and name in both transports. It keeps to no store, so it runs over a stub
service. The page tests that need a store sit in `internal/server/ui_pages_test.go`:
the escaping of a stored value that holds markup, the `404` of a project with no row
(with no row created), the paging and the repeated filters, and the form rules of each
action. They run over a real listener, the real handler, the real core and a real store.
The action tests, and the exit check of PLAN M3 (`TestM3ExitCheck`), are in
`internal/server/ui_actions_test.go`. Further:

- An `Origin` of `null` is refused. A same-origin form POST that carries its real
  `Origin` passes the origin check, and then succeeds for an operator. This is a
  required test, since it is the case `Referrer-Policy: same-origin` exists for.
  A viewer's POST is refused by role after the origin check, as before.
- The CSRF field is checked as the HMAC of §5.5. A POST with no field, with a
  field from another session, and with the HMAC of another label is refused.
- A GET of a project page for a name with no row is `404` for the operator and
  for the viewer, and no project row is created.
- A sign-in from a browser that holds a live session deletes that session's row.
- A request to an unlisted path under `/ui/` gets `404` with the headers, and the
  dashboard answers only `/ui/`.
- The cross-project learnings page lists rows from more than one project.

`internal/auth` and `internal/store` test the session lifetimes, the cleanup, and
the revoked-key case. Core and conformance test the four new reads, `learning_list`
with `all_projects` for the operator and viewer roles, and `DirectiveReaffirm`
(CONTRACT §8, §8.1, §5). The clock of the dashboard figures is injected in core
tests only (CONTRACT §9 item 51).

**Reaffirm (D26).** The directive page reaffirms through `DirectiveReaffirm`,
which sets `review_by` in place. It does not retire and ratify. Three reasons.
The code is how agents, learnings and rationale text cite a directive, and a
reaffirm by retire and ratify gives every directive a new code each time it is
due. Retire and ratify also loses the link to the source learning, because
`from_learning` needs an `accepted` learning and the source is already `applied`.
And two calls can fail between them and leave a rule retired with no successor,
while one transaction needs a new core call anyway. DESIGN §3.4 already says the
UI edits `review_by` in M3, and CONTRACT §8 says the same. The call's rules are
in CONTRACT §8.

**Wire form of the UI reads.** The four reads of CONTRACT §8.1 are mounted in M3 as
`/v1/operator/<call>` read routes: `project_list`, `task_browse`, `directive_browse`
and `dashboard`. An operator key and a viewer key may make them, and an agent key is
refused with `operator_only` (`403`) before the body is read. The client implements
them, so the conformance suite runs them over the wire. The UI itself calls core in
process and does not use the wire form. `learning_list` with `all_projects` (CONTRACT
§5, item 50) is the agent route `/v1/agent/learning_list`, and it is read as CONTRACT
§9 item 50 says for an operator or a viewer key. The route table of `internal/api`
marks each route read or write, as §5.4 says.

**Indexes of the UI reads (migration 0007).** Each index serves a query that the
existing project-first indexes cannot. `tasks (updated_at, id)` lists tasks across
projects for `task_browse`. `tasks (status, updated_at, id)` gives the running list
and the blocked count. `tasks (status, closed_at)` serves the 30-day and monthly
figures. `learnings (status)` gives the proposed count across projects. `directives
(status, review_by)` serves the expired count, the oldest review and the order of
`directive_browse`. The figures of one dashboard are read in one read transaction (CONTRACT
§9 item 35). Migration 0007 also indexes the two columns the cleanup and the reaffirm log
use: `ui_sessions (last_seen_at)`, for the idle half of the cleanup, and
`directive_reaffirmations (directive_id)`, the foreign-key child of `directives`.

### 5.6 Accounts: users, sessions and owned keys (M6.6, D44)

**Approved by the operator on 2026-12-15 (phase A sign-off). Phases B, C, D and E are built and merged (E as #351, 2026-12-22); the check on a copy of a real database was not run, by operator decision.** The operator
answered the twelve questions of PLAN §3, Accounts milestone, on 2026-12-15 (all as recommended) and added rule 13.
This section is the design those answers call for, so that phases B to E can be built from it. It is a new
section and not a rewrite of §5.5: §5.5 describes the sign-in and the sessions as built, with phase C's changes
to them. The call rules are in CONTRACT §9 items 80 to 92. The answer numbers are kept;
§5.6.14 says where each is designed. The nine questions at the end of the section were answered by the operator on
2026-12-15 (question 7 no, question 8 option B, question 9 (a)); the text is written to those answers.

#### 5.6.1 Users and roles

- A **user** is a person: a username, a password, one role and an enabled or disabled state. There is no
  self-registration, no email address and no user deletion in v1. A user is made by an admin (§5.6.8) or by a server
  command (§5.6.11), and is disabled, never deleted, so a username is never reused.
- **Username.** 3 to 32 characters from ASCII letters, digits, dots, hyphens and underscores, starting with a letter or
  digit. Names are compared case-folded: the stored `username_fold` is the ASCII lower case of the name, so `Ana`
  and `ana` collide. ASCII only, so no Unicode folding or look-alike letters arise. `usage-collector`
  (CONTRACT §9 item 79) is reserved as a username. `ai-review` (item 96) is reserved as a username and as a key name,
  in any case, and no write may name it as its agent. A username may not equal any key name, and a key name may not equal any
  username, so the name a call records (`decided_by`, `ratified_by`) always names one thing.
  **Operator decision, 2026-12-19: key names and usernames compare case-folded on every path, `key add` included.**
  Two keys, or a key and a user, whose names differ only in case clash, and a revoked key's name stays taken. The
  prefix test of the key-name rule (a name may not begin with `cairnbook_` or `cairn_`) is made on the folded name,
  from the same list as the username rule. `key revoke` still takes the stored name exactly.
- **Roles.** `admin`, `operator`, `viewer`. A user has no `agent` role: agents are keys. `admin` holds every operator
  power and adds the admin actions of §5.6.8; it is a role of a user and never a key scope. Key scopes stay `agent`,
  `operator` and `viewer` (D13), and no key ever carries `admin`. `internal/api.KeyCaller` therefore cannot produce an
  admin caller; the admin role comes only from a password session (§5.6.8).
- **Role to powers.** `operator` and `admin` make the operator calls of CONTRACT §8; `viewer` reads. For a password
  session the role is read from `users` on every request, never cached in the session row.
- **Name recorded for a call.** A password session records the username as the operator name. A key session, and a
  call made directly with a key, records the key's name as today. Every key has an owner (§5.6.3), so the person is one
  join away.

#### 5.6.2 Passwords

- **Policy (answer 12).** At least 12 characters, counted as Unicode code points, and at most 128 bytes of UTF-8. The
  password may not equal the username (case-folded). There are no composition rules and no breached-password check
  in v1. A password is hashed exactly as typed: no trimming and no normalisation. The 128-byte cap is checked
  before anything is hashed.
- **Hash.** argon2id (RFC 9106) with a 16-byte random salt, a 32-byte tag, **memory 19456 KiB (19 MiB), 2 passes, 1 lane**.
  That is the lowest of the argon2id settings OWASP lists as equivalent, chosen so a small server hashes in tens of
  milliseconds; a later release may raise it, and the re-hash rule below carries stored hashes up. The hash is kept as a
  PHC string (`$argon2id$v=19$m=19456,t=2,p=1$<salt>$<tag>`) in `users.password_hash`, and its three parameters are also
  kept as integers beside it (`hash_memory_kib`, `hash_iterations`, `hash_parallelism`), so a stale hash is found with a
  query. Go has no argon2 in its standard library; phase B adds `golang.org/x/crypto/argon2` (question 3 below).
- **Re-hash.** After a good sign-in or a good current-password check, if the stored parameters differ from the
  server's current ones the password is hashed again with the current ones. The new hash is **computed before the write
  transaction opens**, in the slot the verification already holds (see the lock order below), and is written in the
  transaction of the sign-in, conditional on the stored hash still being the verified one. A failure of that write
  does not fail the sign-in.
- **The hashing cost cap, and the one lock order.** At most `min(4, number of CPUs)` hashes run at once, with at
  least one. A sign-in, a password change and a reset each take a slot first. **Locks are taken in one global order:
  the account's gate (§5.6.6), then a hash slot, then the database write transaction. Never the other way round.** A
  gate or a slot is never taken while a transaction is open, and every hash is computed before the transaction that
  stores it opens: the verification, the follow-up dummy verification of a stale hash, the re-hash, the new
  password's hash on a password change, the one-time password's hash on a reset or a create. The slot is given back
  when the last hash is done, and only then does the transaction open. A transaction therefore waits for nothing but
  the database's own write lock, whose holder waits for nothing, so the locks cannot form a cycle; in particular a
  reset or a password change never holds the write lock while it waits for a slot, and a sign-in's re-hash does not
  either. The throttle table's own mutex is a leaf: held for one lookup or update and never while waiting for
  another lock. A server command runs in its own process, shares no gate or slot with the server, and follows the same
  rule for the database: hash first, then open the transaction. A sign-in, whatever name is typed (§5.6.4), and a
  password change's check of the current password, take the gate first and only then a slot. At most 32 requests wait,
  for a gate or for a slot taken together, **and at most 4 for any one gate** (§5.6.6); the next is answered `503`
  with `Retry-After: 5`, whoever sent it. With the sign-in body capped at 4 KiB and the password at 128 bytes, the most
  memory hashing can hold is four times 19 MiB, about 76 MiB, plus the waiting requests' small bodies.
- **Constant work.** Every sign-in takes one hash slot and runs at least one argon2id verification at the current
  parameters' cost, whatever the outcome (§5.6.4). A **dummy hash** of a random password, made once at server start with
  the current parameters, is what an unknown, disabled, locked or held account is verified against. A real account's
  verification uses the parameters stored with its hash. Where those are lower than the current ones (a stale hash,
  after a release raised them), a verification that fails is **followed by a dummy verification at the current
  parameters**, inside the same slot, so no failure costs less than the current cost and a stale account is not
  quicker to answer than an unknown name. A stale account's failure then costs more than an unknown name's by the
  stale verification; that residue is stated in §5.6.13. A release only raises parameters, so the stale hash is never
  the costlier one.
- **Storage rules.** A password never appears in a log, an error, an audit row, a URL or a template value. The
  redaction of §5.3 applies. A password field is `type="password"` with `autocomplete="current-password"` on sign-in and
  `new-password` on a change.

#### 5.6.3 Keys and ownership

- **Every key has an owner** (answer 3): `api_keys.owner_id`, a user. A key made by a user belongs to that user. A key
  made with `cairnbook key add` names its owner with `--owner <username>`. Before the first user exists the flag may
  be left out and the key has no owner; once a user exists it is required, and the check and the insert share one
  transaction. Existing keys get their owner at the upgrade (§5.6.11).
- **Which scopes a role may create (answer 4).** The creation matrix:

  | Owner's role | `agent` | `operator` | `viewer` |
  |---|---|---|---|
  | admin | yes | yes | yes |
  | operator | yes | yes | yes |
  | viewer | no | no | yes |

  A user makes keys for themselves only, on `/ui/account`, signed in with a password (§5.6.8). Nobody makes a key
  that another person owns. An admin may move a key to another owner, which is checked against the matrix for the
  new owner's role (an `agent` key cannot move to a viewer). The `cairnbook key add --owner` command checks the same
  matrix, and is the way to make a key for someone else, as a server command.
- **Key names stay unique for ever, as now (§8).** A user gives a label of 1 to 31 characters (letters, digits, dots,
  hyphens, underscores); the stored name is `<username>-<label>`, which is at most 64 characters, and must not exist.
  The label is meant to be a machine: `laptop`, `ci`. The key is shown once on the page that makes it, in the answer to
  the POST (not after a redirect, so it is not kept to be shown again), with `Cache-Control: no-store`; a reload asks
  the browser to repost the form and makes a second key. A user may hold at most 25 active keys.
- **Revoking.** A user lists and revokes their own keys. An admin lists and revokes any key. Revoking sets `revoked_at`
  and ends the key at its next call, as today (§8).
- **Moving a key.** An admin's move changes the owner and, in the same transaction, ends the key's open UI sessions.
  The key value does not change and the key stays active, so the previous holder can still call with it; their calls are
  then recorded against the new owner (§5.6.9). The move is refused for a revoked key and for a new owner who already
  holds 25 active keys. To cut off the previous holder, revoke the key and make a new one. Ending the sessions does
  not lock the previous holder out of the UI: they can sign in again with the same key, and what they then do is
  recorded against the new owner.
- **A role change or a disable (Phase D, answer 4).** In one transaction with the change: on a disable, every key the
  user owns is revoked; on a role change, every key whose scope the new role's matrix row does not allow is revoked.
  Keys the new role allows keep working. The user's sessions end (§5.6.5). Enabling a user again does not restore
  a revoked key; the user makes new ones.
- **A key of a disabled owner.** The resolver also refuses a key whose owner is disabled, so a key can never outlive
  a disable by a missed revoke. A key with no owner (only possible before the first admin exists) is accepted as today.

#### 5.6.4 Sign-in

The sign-in page (`GET /ui/signin`) holds two forms: **username and password** (`POST /ui/signin`) and, for the
transition, **a key** (`POST /ui/signin/key`). That moves the key field of §5.5 to its own route and gives the
`signin` route to the password form, so the two paths never share a handler or a counter. The key route is removed
at M8 (Roll-out) (answer 1).

**Sign-in CSRF.** A browser with no session has no session token to derive a CSRF value from (§5.5, CSRF). The
sign-in page therefore sets a short-lived cookie `cairnbook_signin` (`__Secure-cairnbook_signin` when `Secure` is
set): 32 random bytes in unpadded base64url, `Path=/ui/signin`, `HttpOnly`, `SameSite=Strict`, `Max-Age=1800`. The
page sets it when the browser holds none, or one that is not of that form; a load that carries a well-formed cookie
keeps its value and sends it again with a new `Max-Age`, so a second open tab does not break the form of the first.
Both
forms carry a hidden `csrf` field, the HMAC-SHA256 of the fixed label `cairnbook-ui-csrf-signin` keyed by that cookie
value, as §5.5 does for a session. The POST compares it in constant time. No cookie, no field or a mismatch is the
`403` of §5.5, CSRF. The cookie is cleared on a good sign-in. With the origin check and `SameSite=Strict`, a page
on another site can neither post the form nor set the cookie (login CSRF). A cookie tossed from a sibling
subdomain is out of scope and stated in §5.6.13.

**Order of checks for `POST /ui/signin`.**

0. The session in the request. A browser that presents a live session in the forced-change state (§5.6.5, §5.6.7)
   and posts either sign-in form (`POST /ui/signin` or `POST /ui/signin/key`) is sent to the password page with a
   `303` before any other check: no origin check, no body read, no throttle slot and no lookup. A request with no
   session cookie, an ended session, or a session that is not forced goes on to step 1. A failure of the store
   here is the internal error.
1. Origin (§5.5, step 2). Body read up to 4 KiB (`413` above it). Sign-in CSRF.
2. The per-address throttle (§5.6.6) **reserves a slot for this attempt now**, before any hashing: over the limit,
   counting attempts still in flight, is `429` with `Retry-After`. The slot is released **after the commit** of a good
   sign-in (step 7) and stays as a failure otherwise, a rolled-back session transaction and a `503` included, so
   requests sent together cannot all pass this step before any failure is recorded, and a commit that fails leaves the
   failure counted.
3. Field shape. A username that does not fit §5.6.1, an empty password, or a password over 128 bytes is not looked up
   and is treated as a failure below, with no hash of the typed password.
4. The **gate** (§5.6.6) that the typed name selects, **whether or not an account has that name, and whether or not
   the name is well formed**, then a hash slot (§5.6.2), in that order. Every sign-in therefore waits in the same way,
   and the wait tells nothing about the name. A request that would be the fifth to wait for one gate, or the 33rd to
   wait at all, is the `503` of §5.6.2. Holding the gate, when the name is an existing user the server reads the user
   row: the hash it reads is **the hash verified**, and the lock state it reads is the state this attempt is judged
   by, since the attempt before it on the name has finished writing. Then one argon2id verification: against the
   user's hash when the user exists, is enabled, is not locked, is not held and, for a one-time password, has not
   expired and is not used; against the dummy hash otherwise (an unknown name, a bad shape, a disabled user, a locked
   user, a held user, an expired or used one-time password, which "verifies no more", §5.6.7). A stale hash that fails is followed by a dummy verification
   (§5.6.2). For a user whose one-time password is live, the typed value is first normalised (§5.6.7); a normal
   password is never changed. When the verification passes for a stale hash, the re-hash is computed now, in the same
   slot. The slot is then given back, so that **no transaction opens while a slot is held** (§5.6.2). The gate is held
   until the outcome is committed: step 6's failure transaction or step 7's session transaction.
5. The first decision. The verification passed, and the user was enabled, not locked and not held when the row was read, and,
   for a one-time password (the stored hash while `temp_expires_at` is set), it was not expired or consumed
   (§5.6.7). This is a pre-check on a row that may since have changed; **it does not decide the sign-in.** The gate
   orders sign-ins against each other and nothing else: a reset, a password change, a disable or an unlock made by
   an admin, a server command or another request does not take it and can land at any moment after the read.
6. **Failure.** One status, `401`, and one message for every failure: "The username or password was not accepted."
   The page does not say which, whether the account exists, is disabled, is locked, or is held. The per-address throttle keeps
   the slot reserved at step 2 as a failure. If the user exists and was neither locked nor held, the account's counters move
   (§5.6.6): `failed_count` for every such failure, a disabled account's and an expired or used one-time password's
   included (a disabled account's failures moved it before the hold was added, and that is unchanged), and
   `run_failed_count`, the count in a row that leads to a hold, only for a **failed real verification** (a verification
   against the account's own hash that did not pass: a wrong password). A refusal made without checking the password
   (an unknown name, a bad shape, a disabled account, an expired or used one-time password, a locked or held account)
   never moves `run_failed_count`; and a locked or held account's refusal moves neither counter. A `signin.failure` event is written for every failure of an existing account, a locked or held one included
   (detail `outcome`: `wrong`, `expired`, `locked` or `held`), and an unknown name writes one with no username
   (§5.6.9), all subject to the bounds on failure rows in §5.6.9. No message repeats what was typed. **The failure's
   writes are one `BEGIN IMMEDIATE` transaction of their own**: the counters, a `lockout.start` if the account locks, a
   `lockout.hold` and `held_at` if `run_failed_count` reaches 100 (§5.6.6), and the event, opened with the gate held and no slot held (§5.6.2) and committed before the gate is given back. A
   refusal at step 7 makes the same failure write, in a **new** transaction after its session transaction has been
   rolled back, so the rolled-back transaction leaves nothing and the refusal still leaves its record.
7. **The session transaction decides.** A sign-in that passed step 5 opens one `BEGIN IMMEDIATE` transaction and
   **reads the user row again**. A session is made **only if, inside that transaction, the row still has the hash
   that was verified** (the stored `password_hash` string equals the one read at step 4; a reset or a password change
   writes a new hash with a new salt, so a changed password never matches the old string, even when the same
   password is typed again), **the user is enabled, the user is not locked, the user is not held, and, for a one-time password, the
   conditional update of §5.6.7, which carries the same hash condition, changes exactly one row.** Otherwise the
   transaction is rolled back, **no session is made**, nothing is consumed, and the answer is the one error of step
   6, handled as a failure against the row as just read (`failed_count` moves only if that row is neither locked nor
   held), its writes made in the separate transaction step 6 describes. **A refusal at this step does not add to
   `run_failed_count`**: the verification passed, so it was not a failed guess, and the typed value was right for the
   hash that was read (typically the old password after a reset). Counting it would hold an account on the strength
   of correct passwords, and would start a fresh count after a reset at 1. It does not reset the count either, since it is not a good
   sign-in. The race tests run through one test hook, called after
   step 5 and before this transaction opens (a no-op in the server), in which the test commits a reset, a password
   change, a disable, or a write of `locked_until` or `held_at`: nothing else can write a lock or a hold at that point, since attempts on the
   name run one at a time, so the test writes it directly. This
   holds for a normal password as much as for a one-time one: a password reset by an admin that commits between the
   verification and this transaction gives the sign-in with the old password, and with the old one-time password, no
   session, and leaves the new one-time password unconsumed. In the same transaction, on a good sign-in: the
   counters (`failed_count`, `run_failed_count`) are cleared; a stale hash's new hash, computed before the transaction (step 4), is written, conditional on
   the same stored hash (no row changed is not a failure of the sign-in); a **new session token is made** and any
   session the browser already held is deleted (§5.6.5); a `signin.success` event is written. **Only after the commit
   is the throttle slot released** (it is in memory and cannot be rolled back, so it is released when the database
   has the result, and a rolled-back transaction leaves it as a failure), and then the gate. The browser goes to
   `/ui/`, or to the forced password change (§5.6.7).

**One error, one timing.** The paths of step 6 differ only by a database read and one row write, against tens of
milliseconds of hashing; the dummy verification is what makes an unknown, a disabled, a locked and a held name cost
the same as a wrong password for a real one, and the follow-up dummy verification keeps a stale hash from being
quicker (the residue is in §5.6.13). The gate is taken for every name, an unknown or malformed one included, so
waiting for it does not tell a name that exists from one that does not (the residue is in §5.6.13). A test compares the three failures' answers byte for byte and their timing to
within noise, over many runs, and a fourth case, a stale-hash account, is no quicker than an unknown name.

**Key sign-in (`POST /ui/signin/key`, the transition).** Origin, body and sign-in CSRF checks as above, and the
per-IP throttle. The key is looked up as §5.5 gives, accepted for an unrevoked `operator` or `viewer` key whose owner,
if it has one, is enabled; an agent key, and every other refused key, a malformed one included, get the messages
of §5.5, Sign-in. It makes a **key
session** (`ui_sessions.key_id` set, `user_id` null); every refusal, a malformed key's too, is `core.KeySignIn`'s kind `refused`, not
`unauthenticated` (CONTRACT §1.2 lets core return that kind for `UserSignIn` only), and the UI shows the §5.5
messages as it does today. It writes a `signin.key_success` event attributed to the key's owner
with the key id, and is otherwise the session of §5.5. A key session has the role of its key's scope and reaches
every page and operator action of §5.5 as today. It reaches nothing in §5.6.8: not the admin pages, and not the
account pages' writes (it may open `GET /ui/account`, which says to sign in with a password). A key has no account
counter, since 256 random bits make guessing pointless; the per-IP throttle keeps the noise down.

#### 5.6.5 Sessions

- **Lifetimes (answer 8).** 12 hours absolute from `created_at`, 2 hours idle from `last_seen_at`, for a user's
  session. The absolute end does not slide; the idle end does. This is the rule of §5.5 and the same two figures.
- **Two kinds of row.** `ui_sessions` holds a user session (`user_id`) or a key session (`key_id`), never both and
  never neither (§5.6.10). The role of a user session is `users.role` now; the row keeps no role.
- **Each request** deletes the session and sends the browser to sign-in when the row is past either lifetime; when
  its user is disabled or gone; when its key is revoked, gone, or its owner disabled. A key session also ends when
  the key's scope is no longer `operator` or `viewer`, as §5.5 says.
- **Rotation.** A **new token is made at every sign-in**, from `crypto/rand`, and the token the browser presented
  is deleted, never adopted: no session exists before sign-in and the server never accepts a token it did not
  make at a successful sign-in, so a planted cookie cannot become a session (session fixation). A **password change
  rotates the token** of the session that made it, and ends the user's other sessions. A **role change**, a
  **disable** and a **password reset** by an admin end all of the target user's sessions; the target signs in again
  and gets a new token. A user's own sign-out (`GET /ui/signout`) is as in §5.5.
- **What ends a session**, in full: the two lifetimes; sign-out; a password change (all others); a password reset;
  a disable; a role change; an admin's move of a key to another owner (the key's own sessions, §5.6.3); a revoked,
  disabled-owner or changed-scope key (key sessions); and the upgrade, which rebuilds the table (§5.6.11). Ending a session deletes its row in the same transaction as the cause.
- **Cookie.** Name, flags, `Secure` rule and the absence of `Max-Age` as §5.5 gives: `cairnbook_ui` or
  `__Secure-cairnbook_ui`, `Path=/ui`, `HttpOnly`, `SameSite=Strict`, a browser session cookie. The CSRF value of
  §5.5 is derived from the token, so rotation changes it too.
- **A password session in a forced-change state** (§5.6.7) reaches `/ui/account/password`, sign-out and static files
  only; every other path is a `303` there.
- **Cleanup and activity writes** are as §5.5: `last_seen_at` once a minute, expired rows deleted at each sign-in
  and at most hourly otherwise.

#### 5.6.6 Lockout and recovery

There are **two different things here, and they are kept apart**. The **lock** is the short, time-based lock-out for a
burst of failures: it ends by itself, and `cairnbook user unlock` clears it. The **hold** is the stop after **100
failed password attempts in a row** on one account (NIST SP 800-63B-4 §3.2.2 requires a limit of no more than 100
consecutive failures, by disabling the account's authenticator): it **never ends by itself and only a password reset
lifts it**, from the admin page or with `cairnbook user reset-password`. `unlock`, and the passing of time, do not lift
a hold. The operator chose this on 2026-12-15 (question 8, option B), which amends the earlier answer 6, "never a
permanent lock", for the 100-in-a-row case: a lock never lasts for good, a hold does, until a password reset (the admin page's reset or `cairnbook user
reset-password`). The layers are:

- **Per account (stored).** `users.failed_count`, `last_failed_at` and `locked_until` for the lock, and
  `run_failed_count` and `held_at` for the hold. Each failed sign-in, and
  each wrong current password on a password change (§5.6.8), against an account that is neither locked nor held adds one to `failed_count`
  (a disabled account's, and an expired or used one-time password's, included). From the
  5th consecutive failure the account is locked for 30 seconds, then 1, 2, 4 and 8 minutes for the 6th to 9th, and
  15 minutes for the 10th and every one after. A failure while locked is refused without checking the password and
  does not move the count or the end time, so a guesser cannot stretch a lock. A good sign-in sets the count to 0, and
  so does 24 hours without a failure. The fixed schedule is: `delay(n) = 30 s × 2^(n−5)` for `n` from 5 to 9, then 15
  minutes. At the cap an attacker has one guess for each 15 minutes for each account: 96 a day (24 h × 4), however
  many addresses it uses, and about 104 in the first 24 hours (the first ten arrive in the first 15.5 minutes, then
  one every 15 minutes: 10 + 94). The lock alone does not bound the total, and the hold does:
- **Per account, the hold (stored).** `users.run_failed_count` is the number of **failed real verifications in a
  row**: a verification of the account's own hash that failed (a wrong password, a wrong current password on a
  password change). It is separate from `failed_count`: **time never clears it**, where
  24 hours without a failure restarts `failed_count`'s schedule. A good sign-in sets it to 0. A refusal made without
  checking the password (an unknown name, a bad shape, a disabled, locked or held account, an expired or used one-time
  password, which verifies no more, §5.6.7, and a refusal at step 7 of
  §5.6.4, whose verification passed) does not move it. The 100th failure sets `held_at` in the same transaction and
  writes `lockout.hold`. **A held account is refused as a wrong password, without checking the password** (it is
  verified against the dummy, so the answer and its time are those of any failure), and a failure while held moves no
  counter. At the lock's cap the 100 failures take about 23 hours (the first ten arrive in 15.5 minutes, then 90 more
  at one each 15 minutes: 15.5 + 90 × 15 = 1 365.5 minutes, 22.8 hours). **The bound is 100 guesses between good
  sign-ins and resets, not 100 for all time**: a good sign-in by the owner resets the count, as NIST's "disregard any
  previous failed attempts" has it, so an owner who signs in k times during an attack lets the attacker have up to 100
  more after each, 100 × (k + 1) in all. An owner can sign in during an attack only when the account is not locked: at
  a lock's expiry when the owner's attempt is the one that passes the gate, or while the attacker is silent. An
  attacker cannot reset a victim's count by signing in to its own account, since counts are kept for each account.
  A guess that is right is a sign-in, and then the attacker has the password and no count matters.
- **Per account, one attempt at a time (the gate).** The server keeps, in memory, a fixed array of **1 024 gates**.
  A sign-in or a current-password check takes the gate that **the typed name selects, whether or not an account has
  that name**: the index is an HMAC-SHA-256 of the name folded to ASCII lower case, keyed with a random value made at
  server start (so an attacker cannot choose names that share the owner's gate), taken modulo 1 024. A malformed name is
  folded and hashed as typed, so it takes a gate too. It takes the gate before it reads the account's row (§5.6.4,
  step 4) and gives it back after its outcome is committed. Attempts on one name therefore run one after another,
  and each reads the lock state the one before it wrote. Keying the gate on the name, not the account, means the
  wait is the same for a name that exists and one that does not; a gate taken only for existing accounts would let
  the wait tell them apart. The array is fixed, so memory is bounded: a gate is well under 1 KiB, so the array is
  under 1 MiB (1 024 × 1 KiB). Two names that select one gate wait for each other, which costs a few tens of
  milliseconds. Without the gate, the lock would be read with no reservation: every
  attempt that arrived together at a lock's expiry would read "not locked" and verify the real hash, up to
  `min(4, CPUs)` real guesses for each expiry and more across the 32 waiting; with it, exactly one attempt passes
  an expiry, fails, locks the account again, and those behind it find it locked. A request waiting for a gate
  counts among the 32 that may wait (§5.6.2), and **at most 4 may wait for one gate**, one more being served: the
  next is answered `503` with `Retry-After: 5`, and keeps its per-address slot as a failure (step 2 of §5.6.4). The
  owner's attempt waits behind at most 4 of an attacker's and is refused `503` only when those 4 places are full.
  *Why 4.* The gate is held for one verification, assumed here to be 50 ms (phase B measures the real figure), so a
  gate serves 20 a second (1 000 ÷ 50) and 4 waiting is a wait of at most 4 × 50 = 200 ms, which the owner and a
  second tab never notice; a larger limit lets one name hold more of the 32 places. *The effect on others, stated.*
  One name can hold at most 4 of the 32 places, not all of them. To make every other user's sign-in `503`, an
  attacker must fill all 32: at least 8 busy gates (32 ÷ 4), and in any case more arrivals than hashing serves,
  which is c slots ÷ 50 ms = c × 20 a second, where c = min(4, CPUs) is the number of hash slots (80 a second at
  4 slots). One IPv4 address supplies 20 failures in 15 minutes (a `503` counts as
  one), 20 ÷ 900 s = 0.022 a second, so c × 20 a second takes c × 900 addresses: 900 on one CPU, 3 600 at four or
  more. That is the price of
  saturating hashing with or without a gate, so the gate is no cheaper a lever than hashing itself. To deny one
  owner by the gate alone takes 20 a second at one name, 20 ÷ 0.022 = 900 addresses, where the lock denies the same
  owner for one request every 15 minutes: the gate adds no cheaper way to keep the owner out. The gate is held for
  one verification, tens of milliseconds. It lives in one process, as the throttle does
  (DEPLOY.md says a host runs one server); a write made by another process or by an admin does not take it, and
  step 7 of §5.6.4 is what makes the result correct then.
- **Per client address (in memory).** At most 20 failed sign-ins, of either form, for one address in a sliding window
  of 15 minutes. An attempt is **counted when it is checked**, before any hashing: step 2 of §5.6.4 reserves a slot,
  and a good sign-in releases it, so attempts sent together count together. The 21st attempt and those after it, until
  the window has room, get `429` with `Retry-After`, whatever the username. **The address** is the connection's, or
  behind a proxy (`--behind-proxy`) the **last `X-Forwarded-For` entry**, the one the proxy adds (question 1, answered
  2026-12-15); DEPLOY.md will require the proxy to set or overwrite it, a change made in phase B. **This assumes exactly one proxy in front of the server**: with
  two, the last entry is the first proxy's address, and every client looks like it. An IPv4 address is kept whole, an IPv6 address by its **/64 prefix** (one
  client holds a /64, so its addresses must share one count), and an IPv4-mapped IPv6 address as its IPv4 form. **A
  wider prefix once a /48 holds many /64s:** when a /48 already has 8 live /64 entries, a new /64 of that /48 is
  not given an entry of its own; its attempts count against one entry for the /48, with the same limit of 20.
  The /48 is the usual allocation to one site, so a /48 that shows failures from 9 or more of its /64s is one
  source, and one /48 can then hold at most 9 entries and never fill the table alone. (Adopted. The cost is that
  honest users on one large site, such as a campus with many /64s, share a budget of 20 failures only once 8 of
  its /64s already have failures in the window.) The table
  holds at most 10 000 addresses. An entry with no failure in the window is removed first. If all 10 000 entries
  hold a live failure, **an address not in the table is refused `429` and nothing is evicted**: the table fails
  closed. Evicting the oldest would let an attacker with many addresses flush the entry of an address that is
  throttled and start again, which defeats the throttle. **The denial of service this costs is real and is
  stated in full:** it takes 10 000 live entries, one failed attempt each, and an entry lives 15 minutes, so
  about 11 requests a second (10 000 ÷ 900 s), each from a different address, keep the table full for as long
  as they are sent. Every failure counts, an unknown name's and a request answered `503` included (a `503` keeps
  its slot as a failure, step 2 of §5.6.4); a wrong password is not needed. One IPv6 /48 holds 65 536 /64s, so
  without the wider prefix above one routed allocation would supply them; with it, an attacker needs about 1 100
  /48s or 10 000 IPv4 addresses. While the table is full **every address not in it is refused `429`, the owner's
  included**, with no password checked, and an address already in the table is unaffected; the attack is
  not ended by a restart (the table is rebuilt by the next 11 requests a second) but by the attacker stopping
  or by a block at the proxy or the firewall. The table resets when the server restarts. The proxy or firewall is
  therefore also where an attack across many addresses is blocked, and the per-address rate limit it must put on
  `POST /ui/signin` and `POST /ui/signin/key` is a requirement, not an option (§5.5; DEPLOY.md).
- **A locked or held account** answers as a wrong password does (§5.6.4): same status, same message. A correct
  password during a lock, or while held, is refused too, **whatever the client's address**: there is no pass for an
  address with no recent failures, in any form (the operator answered question 7 NO on 2026-12-15). Whether a lock
  holds does not depend on the address of the attempt. Sessions and keys that already exist are not
  affected by a lock or a hold.
- **The limit of this policy, stated.** The lock protects an account from being guessed; it does not protect it from
  being locked out. Usernames are not secret (a password session's username is recorded as the operator name and shown
  in the UI), so anyone who knows one can keep that account locked **for as long as they like**: a lock ends after at
  most 15 minutes, and one more failed attempt, one request every 15 minutes, locks it again for another 15. One
  address can do this for about 20 accounts at once (the per-address limit of 20 in 15 minutes), and a distributed
  attacker for all of them. While that goes on the owner's correct password is refused too. v1 accepts this for the
  lock, as the operator answered (6): a lock always ends by itself. **The hold is the exception, and it is a cost.
  An attacker can force it**: about 23 hours of one request every 15 minutes, 100 requests in all, from one address
  (one address can run about 20 accounts at once). The hold does not end by itself, so the owner is refused until an
  admin resets the password (the admin page, or `cairnbook user reset-password` on the host), **even after the attacker
  has gone**. The reset gives a new one-time password and **discards the old password**. In return the total of
  guesses is bounded: 100 in a row (NIST SP 800-63B-4 §3.2.2), where the lock alone allows 96 a day, 35 040 a year.
- **Recovery** (§5.6.11). **A hold is lifted only by a password reset**: `cairnbook user reset-password <username>` (a
  server command) or the admin page's reset (`UserPasswordReset`). Either sets `held_at` to null and `run_failed_count`
  to 0, clears the lock's counters, and sets a new one-time password (§5.6.7), in one transaction. **The ways the
  count in a row is reset are exactly three: a good sign-in, `user reset-password`, and the page's reset.** No time
  resets it, and `cairnbook user unlock <username>` does not: `unlock` clears only `failed_count`, `last_failed_at`
  and `locked_until` (the timed lock), and on a held account the hold stays. Nothing else lifts a hold. A reset is
  also an NIST rebind: a disabled authenticator "SHALL be required to rebind", and an `unlock` that left the password
  as it was would not be one. After a reset an attacker starts again from 0: another 23 hours to hold, and a lock
  again at 5 failures. As with a lock, an attacker still sending can lock the account again within seconds of
  a reset or an `unlock`, usually before the owner has signed in. **The recovery that works during an attack is
  `cairnbook user add --admin` under a username nobody knows yet**, which the attacker is not attacking; the new admin
  signs in and can disable the attacked account or leave it to wait. Blocking the attacker's address at the proxy or
  the firewall stops the attack. Restarting the server clears only the per-address table, never an account's lock or
  hold. If every admin account is held, the admin page's reset is out of reach (it needs an admin session), so the reset
  that works is `cairnbook user reset-password` on the host, which the host's operator can always run: no one is locked out of the system, only out of the web. A held admin account is a
  cost a small pilot with an admin who is not at the host can feel; it is reversible and loses no data.

#### 5.6.7 Password reset and the one-time password

- **How a reset reaches the user (answer 7).** An admin (page or server command) resets a password: the server
  generates a one-time password of **20 characters from a 31-symbol alphabet**: the digits and upper-case letters (36)
  without the five look-alikes `0`, `O`, `1`, `I` and `L`, that is `23456789ABCDEFGHJKMNPQRSTUVWXYZ`. That is
  20 × log2(31), **about 99 bits**. Each character is drawn from `crypto/rand` by **rejection sampling**: a random
  byte of 248 or more is thrown away and another drawn, and the rest is taken modulo 31, so every symbol is equally
  likely (no modulo bias). It is shown **once** to the admin, in four groups of five separated by hyphens for reading.
  **For this value only**, the typed sign-in value is upper-cased and its spaces and hyphens are removed before it is
  verified, so the grouping, the case and a space picked up in copying do not matter; this applies only while the
  user's one-time password is live (`temp_expires_at` set, `temp_consumed_at` null), and a normal password is never
  trimmed or changed (§5.6.2). The server sends it nowhere; there is no email in v1. The admin passes it on in a way
  they choose, such as in person. It is stored only as an argon2id hash **of its canonical form**, the 20 upper-case
  symbols with no hyphens, and the typed value is brought to that form before it is verified. The page never shows it
  again; a reload of the answer reposts the form and resets again.
- **What a reset sets.** In one transaction: the new hash; `must_change = 1`; `temp_expires_at` 24 hours ahead;
  `temp_consumed_at` null; the lockout counters cleared (`failed_count`, `last_failed_at`, `locked_until` and
  `run_failed_count`) and a hold lifted (`held_at` null); every session of the user deleted; a `user.password_reset`
  event. It does not revoke the user's keys.
- **Valid for 24 hours and one sign-in.** The first good sign-in with it sets `temp_consumed_at`, and from then on it
  verifies no more, so the same value works for one sign-in only. Two sign-ins at the same moment must not both
  win, and a **reset must not be undone by a sign-in already under way**, so the consumption is a conditional update
  in the same `BEGIN IMMEDIATE` transaction that creates the session, and it carries the hash that was verified:
  `UPDATE users SET temp_consumed_at = ? WHERE id = ? AND password_hash = ? AND temp_consumed_at IS NULL AND
  temp_expires_at > ?` (the hash is the one read at step 4 of §5.6.4; the last test is the time now). The sign-in
  goes on only if **exactly one row** was changed. Zero rows means another sign-in used it first, or an admin reset
  the password since the verification (the stored hash is then a new one, whatever was typed), or it has expired:
  the transaction is rolled back, no session is made, the new one-time password after a reset is left unconsumed,
  and the answer is the one error of §5.6.4. That update is **one of five conditions, read inside that transaction,
  that decide the session** (step 7 of §5.6.4): the stored hash is still the verified one, the user is enabled, the
  user is not locked, the user is not held, and this update changed one row. The verification and the first decision of steps 4 and 5
  run before the transaction and outside it, so they decide nothing alone. After `temp_expires_at` it **verifies no more**, as a used one does: it is verified against the dummy
  and refused with the one error of §5.6.4, and it is not a failed real verification (it does not add to
  `run_failed_count`, §5.6.6). The same holds for the password of a user made by an admin (below).
- **The forced change.** That one sign-in opens a session in the forced-change state (§5.6.5). The change form of that
  state asks for the new password and its confirmation and **not** the current one: the session has just proved the
  one-time password, and the session reaches nothing else. A normal password change needs the current password
  (§5.6.8). On success `must_change` is cleared, the token is rotated, and the user goes to `/ui/`. A user who leaves
  without changing it is left with a consumed password, and an admin resets again.
- **A new user made by an admin** gets a one-time password in exactly this way: the admin supplies no password, and
  the user's first sign-in forces a change. An admin never knows or chooses anyone's real password. An admin cannot
  reset their own password on the page (they change it with the current one); the server command can reset any user.
- **Every creation path sets a password the server can name:** the first admin command takes a password (piped in on standard input with `--password-stdin`, never from a flag and never typed at a terminal, which is
  refused; operator decision, 2026-12-19, §5.6.11) or, with `--generate`,
  makes a one-time one; an admin's create and every reset generate one. No path makes an empty password, the username,
  or a default.

#### 5.6.8 Admin actions and rule 13

**Rule 13 (answer 13).** An API key, of any scope, is refused on every admin action. An admin action needs a **signed-in
password session** whose user is an admin. The design makes that hold in four places, any one enough, so a mistake in
one is not a hole:

1. **No wire route.** The admin and key-management calls are `core.Service` calls and have no `/v1/` route. A key reaches
   the server only through the wire form (§5.4) and the UI's key sign-in, and neither can address them.
2. **No admin key.** A key has no `admin` scope, so `api.KeyCaller` cannot produce an admin caller (§5.6.1).
3. **Core refuses.** `core.Caller` carries how the caller authenticated: `password_session` or `key`. An admin call from a
   `key` caller is refused `session_required` (a key of any scope, an admin owner's key included); from a password
   session whose role is not admin, `admin_only`. The two checks come before any other check of the call (CONTRACT §1.2).
4. **The UI refuses.** Every `/ui/admin/` route, and every write of `/ui/account/`, runs at the role step of §5.5's
   order and answers a key session `403` `session_required`; a non-admin password session on an admin route is `403`
   `admin_only`; a request with no session is the `303` to sign-in, as everywhere. The UI reads no `Authorization`
   header, so a key presented that way is just a request with no session. A key typed into the password form's
   password field is a wrong password.

**What counts as an admin action:** create a user; disable or enable one; change a role; reset a password; list
users; list every key, revoke any key, reassign a key; read the account audit trail. **Self-service actions**
(the user's own, any role, password session only, so a key session is refused `session_required`): change own password,
make, list and revoke own keys. A test enumerates every call of the two lists and every `/ui/admin` and `/ui/account`
route and checks them against a key of each scope, an operator session, a viewer session, a key session of each scope and
an admin session.

- **Last-admin rule.** A disable or a demote of the last enabled admin is `refused`. The count and the write share one
  `BEGIN IMMEDIATE` transaction, so two admins cannot demote each other at once and leave none. An admin may demote or
  disable themselves when another enabled admin exists. The server command `user add --admin` can always make one.
- **Password change by the user.** `POST /ui/account/password` needs the current password, the new password and its
  confirmation. A wrong current password is a failure on the account's counters (§5.6.6: it adds to both `failed_count` and
  `run_failed_count`) and is `403` with the same
  generic message "The password was not accepted." The current-password check of a locked, held or missing account is made
  against the dummy and refused the same way (**for a held account this is the answer to question 8; for a locked
  account it is a new rule, put as question 9, and the operator chose (a), the dummy, on 2026-12-15**), and a good check does not reset `run_failed_count` (only a sign-in does,
  as NIST words it). A good change follows the lock order of §5.6.2: the user's gate,
  then one slot, in which the current password is verified and the new one is hashed, then the slot is given back and
  one write transaction opens, conditional on the stored hash still being the one verified (otherwise the change is refused as a wrong password), which stores the new hash,
  ends the user's other sessions, rotates this one's token, clears `must_change` and writes `password.change`. A
  wrong current password writes its failure in a transaction of its own, as step 6 of §5.6.4 does. An admin's reset
  (page or command) hashes its one-time password before its transaction opens and takes no gate.
  **Operator decision, 2026-12-19: the audit rule for a refused password change.** A refused normal change, other than
  one on a locked, held or missing account, writes a `signin.failure` row (outcome `wrong`, detail `via` `password_change`, the
  actor and the target both the user) through the same per-minute budget as a sign-in failure (§5.6.9). A refused
  change on a locked, held or missing account writes no row and moves no counter. A refused forced change (the first change after a one-time
  password) is silent: no row and no counter, whether or not the account is locked or held.
- **CSRF and origin.** Every new form (the sign-in forms by §5.6.4; every `/ui/admin` and `/ui/account` POST by the
  session order of §5.5: session, origin, role, body, `csrf`) gets the checks, and a missing or wrong token or a
  foreign origin is the `403` of §5.5.
- **Viewer exception (question 5, answered yes on 2026-12-15).** D24 makes every POST from a viewer `403`, except
  `POST /ui/settings`. A viewer must be able to change their own password and make their own `viewer` keys (answer 4), so
  `POST /ui/account/password` and `POST /ui/account/keys` and its revoke route are a second exception. They write
  account rows and no Cairnbook project data. Every other viewer POST stays `403` `read_only`.

#### 5.6.9 Audit events

An append-only table `account_events` (§5.6.10), refused UPDATE and DELETE by triggers, as the price locks of §3.8 are.
Each row has the time (server's), an `actor_kind` (`user`, `server` for a server command, `anonymous` for a failed
sign-in), the acting user when there is one, the key id when the call was made with a key, the target user or key
when there is one, the client address (cut to 64 bytes), and small JSON detail that never holds a password, a key, a
hash or a username typed at sign-in.

| Action | When | Detail |
|---|---|---|
| `user.create` | An admin or a server command makes a user | role |
| `user.disable`, `user.enable` | Admin action | keys revoked, sessions ended (counts) |
| `user.role_set` | Admin action | old and new role, keys revoked (count) |
| `user.password_reset` | Admin action or server command | forced change set; whether a hold was lifted |
| `user.unlock` | Server command; clears a timed lock only, never a hold | none |
| `keys.claim` | `user add --admin` assigns ownerless keys | count |
| `signin.success` | Password sign-in | none |
| `signin.failure` | Password sign-in refused, a refusal during a lock or a hold included; also a refused normal password change, other than on a locked, held or missing account, which writes no row (§5.6.8) | `outcome` (`wrong`, `expired`, `locked` or `held`); for a password change `wrong` with `via` `password_change`, the actor and the target the user; the target user when the name exists; for an unknown name, nothing. Bounded, see below |
| `signin.failures_suppressed` | A minute's failure rows of one kind hit their bound | the minute, the kind (`account` or `unknown`) and the count not written; for `account`, the suppressed count of each target (at most 20 targets, the largest first, and the rest as one count) |
| `signin.key_success` | Key sign-in | the key |
| `lockout.start` | An account reaches a lock | the delay |
| `lockout.hold` | An account reaches 100 failed verifications in a row and is held | the count; never capped, as `lockout.start` is not |
| `password.change` | A user changes their own password | forced or normal |
| `key.create`, `key.revoke` | A user's own key (`actor_kind` `user`), or a server command: `key add --owner`, `key add` before the first user, `key revoke` (`actor_kind` `server`) | scope; name |
| `key.revoke_other`, `key.reassign` | Admin action | the key; old and new owner |
| `addon.enable`, `addon.disable` | Admin action: an add-on is turned on or off (§10.3) | the add-on's key |
| `addon.settings` | Admin action: an add-on's settings are saved and at least one value changed (§10.3) | the add-on's key and the names of the settings that changed, never a value |
| `addon.job_resume` | Admin action: a paused add-on job is resumed (§10.3) | the add-on's key and the job's name, never an error text |
| `addon.key_set`, `addon.key_clear` | Admin action: an add-on's provider key is stored (a replace is another `addon.key_set`) or removed (§8.1) | the add-on's key; never the provider key or any part of it, the last four characters included |

**The bound on failure rows.** A flood of failures must not grow `account_events` without limit, and the table cannot be
pruned (it is append-only). Failures have **two budgets, so a flood of one kind cannot hide the other**: at most
**30 `signin.failure` rows a minute for failures against an existing account**, from every address together (the
rows that matter, since they name a target), and at most **10 a minute for unknown names**. A failure beyond its
budget is **counted and not written**, and when the minute ends one `signin.failures_suppressed` row for each
kind that overflowed records the minute and the count; the `account` row also carries the suppressed count for each
target, so an account that was attacked during the overflow is named even though its individual rows are not. At
most 42 rows a minute: 40 failure rows (30 + 10) and 2 summaries. In a day (1 440 minutes) that is 57 600 failure
rows at roughly 200 bytes, 11.5 MB, and 2 880 summary rows at up to 1 KB, 2.9 MB (each row counted once, at its own
size), so at most about 14.4 MB, call it 15 MB, a day while an attack lasts. The failure is still
counted by the account's counters and the per-address throttle (§5.6.6); only its row is summarised. A failure's row is
written in the failure's own transaction (§5.6.4, step 6), a refusal at step 7 included. The summary names the
largest 20 targets; **a target outside them is counted only in the rest**, and an account that took 1 to 4 failures
in the minute, too few to lock it, can be among them unnamed, while an account that did lock has its own
`lockout.start`, which is never capped.
`lockout.start` is not capped: it can occur at most once for each account in 30 seconds. `lockout.hold` is not
capped either, and can occur at most once for each account between two resets. The limit that remains is
stated in §5.6.13.

**Attribution to a key's owner.** An event written for a call made with a key records the key's owner as the acting
user and the key id, so it names a person and the key that carried the call. Admin actions always record the admin's
user id. The `decided_by` and similar names of existing tables are not changed (question 2 asks how far attribution
goes beyond this table). No event repeats a password. Rows are kept for good in v1; the rate of failure rows is bounded as above, not by the throttle. A reader of the trail is an
admin on `GET /ui/admin/events`, paged by number of 20, newest first.

#### 5.6.10 Store tables

One migration (number taken when built; M6.5 phase 8b adds its own) does all of this in one transaction. The upgrade
changes the shape of existing data one way, so DEPLOY and the upgrade guide take a backup first (§5.6.11).

```sql
CREATE TABLE users (
    id                INTEGER PRIMARY KEY,
    username          TEXT NOT NULL,            -- as typed, shown
    username_fold     TEXT NOT NULL UNIQUE,     -- ASCII lower case of username
    password_hash     TEXT NOT NULL,            -- PHC string, argon2id
    hash_memory_kib   INTEGER NOT NULL,
    hash_iterations   INTEGER NOT NULL,
    hash_parallelism  INTEGER NOT NULL,
    role              TEXT NOT NULL CHECK (role IN ('admin','operator','viewer')),
    disabled_at       TEXT,                     -- the disabled flag, and when
    must_change       INTEGER NOT NULL DEFAULT 0 CHECK (must_change IN (0,1)),
    temp_expires_at   TEXT,                     -- set with a one-time password
    temp_consumed_at  TEXT,
    failed_count      INTEGER NOT NULL DEFAULT 0,
    last_failed_at    TEXT,
    locked_until      TEXT,
    run_failed_count  INTEGER NOT NULL DEFAULT 0,   -- failed real verifications in a row; time never clears it (§5.6.6)
    held_at           TEXT,                         -- set at 100 in a row; only a password reset clears it
    created_by        INTEGER REFERENCES users(id),  -- null: a server command
    created_at        TEXT NOT NULL,
    updated_at        TEXT NOT NULL,
    password_changed_at TEXT NOT NULL
);

ALTER TABLE api_keys ADD COLUMN owner_id INTEGER REFERENCES users(id);
CREATE INDEX api_keys_owner_id ON api_keys(owner_id);

-- ui_sessions is rebuilt: key_id becomes nullable and user_id is new.
DROP TABLE ui_sessions;
CREATE TABLE ui_sessions (
    token_hash    TEXT PRIMARY KEY,
    key_id        INTEGER REFERENCES api_keys(id),
    user_id       INTEGER REFERENCES users(id),
    created_at    TEXT NOT NULL,
    expires_at    TEXT NOT NULL,
    last_seen_at  TEXT NOT NULL,
    CHECK ((key_id IS NULL) <> (user_id IS NULL))
);
CREATE INDEX ui_sessions_expires_at ON ui_sessions(expires_at);
CREATE INDEX ui_sessions_last_seen_at ON ui_sessions(last_seen_at);
CREATE INDEX ui_sessions_key_id ON ui_sessions(key_id);
CREATE INDEX ui_sessions_user_id ON ui_sessions(user_id);

CREATE TABLE account_events (
    id             INTEGER PRIMARY KEY,
    occurred_at    TEXT NOT NULL,
    actor_kind     TEXT NOT NULL CHECK (actor_kind IN ('user','server','anonymous')),
    actor_user_id  INTEGER REFERENCES users(id),
    via_key_id     INTEGER REFERENCES api_keys(id),
    action         TEXT NOT NULL,
    target_user_id INTEGER REFERENCES users(id),
    target_key_id  INTEGER REFERENCES api_keys(id),
    remote_addr    TEXT,
    detail         TEXT NOT NULL DEFAULT '{}'
);
-- Triggers refuse UPDATE and DELETE on account_events.
CREATE INDEX account_events_occurred_at ON account_events(occurred_at);
```

Timestamps use the stored form of `store/codec.go`. `DROP TABLE ui_sessions` ends every session at the upgrade: key
sessions do not carry over (answer 1, settled here), and each person signs in again, with a key during the transition or
with a password. The migration fills no `owner_id`: that is the first admin command's work (§5.6.11). `auth.SessionStore`
gains `user_id` on `CreateSession` and a read that joins `users` for a user session and `api_keys` for a key session, and a
`DeleteUserSessions(userID, exceptTokenHash)` for the rules of §5.6.5. `auth.Lookup.FindActive` also returns the owner's
disabled state (§5.6.3).

#### 5.6.11 Server commands and the upgrade

These run on the server host against the server's database (`--db`), as `cairnbook key add` does, and are not reachable
over the network. Each writes its audit event with `actor_kind = server`. None prints a password but the
one-time one, once, on standard output with a warning on standard error; none repeats an argument in an error (§8).
Exit codes follow §5.2.2.

| Command | Does |
|---|---|
| `cairnbook user add [--admin] [--role operator\|viewer] [--generate\|--password-stdin] <username>` | Makes a user. `--admin` makes an admin; without it `--role` is required. A password is piped in on standard input with `--password-stdin` (a terminal is refused; see the note below), or `--generate` makes a one-time one (forced change). With `--admin`, every key with no owner is assigned to the new admin in the same transaction. |
| `cairnbook user list` | Username, role, enabled or disabled, locked until, held or not, never a hash. |
| `cairnbook user unlock <username>` | Clears the timed lock (`failed_count`, `last_failed_at`, `locked_until`; §5.6.6). It does **not** lift a hold and leaves `run_failed_count` alone: only a password reset lifts a hold. |
| `cairnbook user reset-password <username>` | Makes a one-time password, ends the user's sessions, and lifts a hold and clears every lockout counter (§5.6.6, §5.6.7). |
| `cairnbook key add --owner <username> ...` | As today, with an owner, checked against the creation matrix. `key list` also shows the owner. Writes `key.create` (`actor_kind` `server`). |
| `cairnbook key revoke <name>` | As today. Writes `key.revoke` (`actor_kind` `server`). |

**As built in phase B.** The commands are built as above, with these differences. `user add` takes the username first or
after the flags, and needs exactly one of `--password-stdin` (one line from standard input, an empty line refused by the
policy) and `--generate`. **Operator decision, 2026-12-19:** the password comes only from a pipe or from `--generate`.
`--password-stdin` refuses a terminal (exit 1, a message that points to piping the password in or to `--generate`),
so a typed password is never shown, and nothing is read or written. There is no terminal prompt. A refused username or
password creates no database file: both are checked before it is opened. It
needs `--admin` or `--role admin|operator|viewer`. **Accepted by the operator, 2026-12-19:** `--role admin` is accepted
as a synonym for `--admin` (the command table keeps its signed-off text), and `key revoke` keeps its flag,
`--name <name>`, where the table shows a positional `<name>`. A server command that makes a user or a key creates the database when it is absent (`user add`,
`key add`), and either one says on stderr that it created the file, a refusal included (a refusal only the database can judge, such as an unknown owner, leaves the new empty file, and the line names it); `user list`, `unlock` and `reset-password` need it to exist. Password sign-in is on in the
server (phase C), so a user made by these commands signs in on the web with the password.

**Existing keys at the upgrade (answer 5).** The migration changes no key. Every key, agent keys in `client.env` files
included, works as before, with no owner, until the first `cairnbook user add --admin`. That command assigns every key
with `owner_id` null, revoked ones too, to the new admin, in the same transaction as the user, writes one `keys.claim`
event with the count, and so no key without an owner exists afterwards. The admin reviews the keys at `/ui/admin/keys`
and reassigns or revokes them. A later `user add --admin` finds none to claim. The matrix is not applied to the
assignment: the owner is an admin, for whom every scope is allowed; it is applied at every later reassign.
`key add` with no `--owner` is refused once any user exists. The upgrade order is: back up, upgrade, run
`user add --admin`, sign in, review the keys. The old binary cannot read the new schema, so the way back is the backup.

#### 5.6.12 Routes added

All answers carry the headers of §5.5. A path not here is `404`; the checks run in the order of §5.5, Sessions.

| Method | Path | Does | Who |
|---|---|---|---|
| POST | `/ui/signin` | Password sign-in: `username`, `password`, `csrf` (§5.6.4). Replaces §5.5's key form. | none |
| POST | `/ui/signin/key` | Key sign-in (transition, retired at M8): `key`, `csrf`. | none |
| GET | `/ui/account` | Own account: change-password form; own keys with a make form. A key session sees a note to sign in with a password. | any session |
| GET, POST | `/ui/account/password` | Change own password: `current`, `new`, `confirm`. In the forced-change state it takes no `current`. | password session |
| POST | `/ui/account/keys` | Make an own key: `label`, `scope` (per the matrix). Shows the key once. | password session |
| POST | `/ui/account/keys/{id}/revoke` | Revoke an own key. | password session |
| GET | `/ui/admin/users`, `/ui/admin/users/new`, `/ui/admin/users/{id}` | List, new-user form, one user. | admin |
| POST | `/ui/admin/users` | Make a user: `username`, `role`. Shows the one-time password once. | admin |
| POST | `/ui/admin/users/{id}/role`, `/disable`, `/enable`, `/reset` | Role change (`role`); disable, enable and reset (each `confirm=yes`); a reset shows the one-time password once. | admin |
| GET | `/ui/admin/keys` | Every key with its owner. | admin |
| POST | `/ui/admin/keys/{id}/revoke`, `/reassign` | Revoke any key; move one to another owner (`owner`). | admin |
| GET | `/ui/admin/events` | The audit trail, paged. | admin |

The admin answers, as built. Signed-in admins see an "Admin" item in the top nav, and the three pages link to
each other. A good role change, disable, enable, key revoke or key move is a `303` back to the user's page or the
keys page with a fixed `?done=` notice, so a reload does not repeat it; only the exact queries the page knows
(`role`, `disable`, `enable` on a user, `revoked`, `moved` on keys) show a notice. A good make-a-user or reset is a
`200` with the one-time password in the answer, sent no-store, with no redirect. Disable, enable and reset without
`confirm=yes` are `400`, and core is not called; a reset's form carries a ticked box that says what a reset does. An
admin's reset of their own account is `409` with its own message, checked before the confirm field. A refusal by core (the last enabled admin, a taken name, the matrix, a revoked key, a new owner at 25
keys) is `409` with core's message; an invalid value is `400`; a user or key that does not exist, or a key already
revoked, is `404`. A key session is `403` `session_required` and a password session of another role `403`
`admin_only`, on every route.

Every page and form works with JavaScript off, and at 320 px wide, as the rest of the UI does. For the admin pages of phase D the 320 px layout was first checked by tests of the markup and the CSS rules only; a Chromium check at 518a1e4 (see the note below) later covered the Admin pages at four widths. Firefox and Safari were not checked. Errors use the table of §5.5,
Errors, with two new rows: `session_required` and `admin_only` are `403`, with the messages "This needs a signed-in password
session." and "This needs an admin."

> *Note, 2026-12-22 (D45, built in M6.6b item 3): "at 320 px wide" above is now a rule for every width: no
> admin table scrolls sideways, and each stacks by the width of its box. A browser check in Chromium, at 1440, 1024, 768 and 320 px, found no sideways scroll on any page covered, and a re-check at 63e019e of the form row-gap fix (16 px) found none on Tasks, Learnings, Directives, Admin users, a user or Keys; Firefox and Safari were not checked, and no run with JavaScript off was done.
> Putting each Admin table in a card is M6.6b item 2, built in the same milestone and checked in Chromium at those four widths (cards and section nav as written).*

#### 5.6.13 Limits stated

- **Two-factor sign-in (answer 9).** TOTP, SSO and OIDC are later and are not designed here. Nothing in this design
  blocks adding them: sign-in is one decision point (§5.6.4, step 5).
- No breached-password check, no email, no self-registration, no user deletion, no password expiry (answers 12, 7).
- An attacker who knows a username can keep that account locked for as long as they like, with one request every 15
  minutes. One address can do this for about 20 accounts, and the owner's correct password is refused meanwhile.
  There is no pass for a clean address (question 7, answered NO). `unlock` and `reset-password` clear the timed lock;
  the recovery that works during an attack is `user add --admin` under a username nobody knows yet (§5.6.6).
- **A hold at 100 failed attempts in a row, and what it costs** (question 8, the operator chose B on 2026-12-15;
  NIST SP 800-63B-4 §3.2.2). The total of guesses against one account is bounded: 100 in a row, between good sign-ins
  and resets (100 × (k + 1) if the owner signs in k times during an attack). **An attacker can force a hold**:
  about 23 hours of one request every 15 minutes at the lock's cap, from one address, and the owner is then refused
  until an admin resets the password (the admin page, or `cairnbook user reset-password`), **even after the attacker
  has gone**, and the old password is discarded. Only a password reset lifts a hold; `unlock` and the passing of time
  do not (§5.6.6). The operator's earlier answer 6, "never a permanent lock", is amended for this case.
- A stale hash that fails costs one stale verification more than an unknown name (§5.6.2), so for the time between a
  release that raises the parameters and that user's next good sign-in, an observer with fine timing can tell that
  the account exists and is stale. It reveals no password, and it ends at the user's next good sign-in.
- Failure rows beyond their budgets (30 a minute against existing accounts, 10 for unknown names) are counted, not
  written (§5.6.9), and the table is never pruned, so a long attack grows it by about 15 MB a day (at most 14.4 MB:
  57 600 failure rows at 200 bytes and 2 880 summaries at 1 KB). **What remains:**
  an attacker who spreads failures over many existing accounts can spend the 30-row budget on accounts it does not
  care about, so the individual rows of the one that matters may be missing in that minute. What survives is the
  summary row, with the suppressed count for each target (the largest 20), the account's own counters and
  `lockout.start`, which is never capped. An attack that locks an account is therefore always visible; its exact
  sequence is not, while the budget is spent, and an account that took only 1 to 4 failures in a minute, outside
  the largest 20 targets, is counted only in the rest.
- **The per-address table can be filled, and then it refuses every new address, the owner's included** (§5.6.6):
  about 11 requests a second from 10 000 addresses keep 10 000 entries live; one IPv6 /48 cannot do it alone
  (8 /64s and then one /48 entry), about 1 100 /48s or 10 000 IPv4 addresses can. Failures of every kind fill it,
  unknown names and `503` answers too, with no password needed. A restart does not end it. Blocking the source at
  the proxy or the firewall does.
- Attempts on one name run one at a time (the gate, §5.6.6). **The effect on others, and its cost:** an attacker who
  keeps one name's gate busy makes the owner wait, and once 4 requests already wait for that gate the next, the
  owner's included, is answered `503` (a per-gate limit, so one name never fills the global queue of 32, §5.6.2).
  Keeping one name's gate full takes 20 requests a second, 900 IPv4 addresses (20 ÷ (20 ÷ 900 s)), against one
  request every 15 minutes for the lock, so it adds no cheaper way to keep the owner out. Answering every other
  user's sign-in `503` takes 32 places filled, at least 8 gates, and more than the c × 20 a second hashing serves
  (c slots ÷ 50 ms, c = min(4, CPUs)), which is c × 900 IPv4 addresses (c × 20 ÷ (20 ÷ 900 s)): 900 on one CPU,
  3 600 at four or more (on a one-CPU host, the same 900 that deny one owner); that is the cost of saturating hashing with
  or without a gate. Each `503` is also one of its client's 20 failures. Residues: two names that select one
  of the 1 024 gates wait for each other; the wait is the same for every name, so it is no oracle for whether a name
  exists, but an observer who saturates one name's gate sees the same wait on a colliding name, which says nothing about
  accounts, only about which names collide under a key made at server start. The gate is in one
  process; a second server on the same database would not share it (DEPLOY.md says a host runs one server).
- The per-address table is in memory and resets on restart. A sub-domain that can set cookies for the host can toss
  a sign-in cookie; DEPLOY.md already says a host runs one server.
- Journal rows (`events`) and other tables keep the name a call claims; only `account_events` names the person
  (question 2).
- API-key sign-in stays until M8 and has no password-strength protection, only the key's 256 bits.

#### 5.6.14 Where each answer is designed

1. Key sign-in for a transition, retired at M8: §5.6.4 (key sign-in), §5.6.10 (key sessions end at the upgrade).
2. Admin is a role with operator powers: §5.6.1.
3. Every key has an owner: §5.6.3, §5.6.11.
4. The creation matrix, and what a role change or disable revokes: §5.6.3.
5. Existing keys go to the first admin: §5.6.11.
6. Lockout, never permanent, with a server command: §5.6.6. Amended on 2026-12-15 (question 8, option B): the timed
   lock never lasts for good, and after 100 failed attempts in a row the account is held until a password reset
   (the admin page's reset or `cairnbook user reset-password`)
   (NIST SP 800-63B-4 §3.2.2).
7. One-time reset password, 24 hours, one sign-in, forced change: §5.6.7.
8. 12 hours absolute, 2 hours idle: §5.6.5.
9. TOTP and SSO later: §5.6.13.
10. In v1 scope: PLAN §3, Scope of v1; no design needed.
11. Order M6, M6.5, M6.6, M7: PLAN §3; no design needed.
12. 12 characters, no breached check: §5.6.2.
13. An API key never reaches an admin action: §5.6.8, with DESIGN §8 and CONTRACT §9 item 81.

#### Questions for the operator

The operator answered all nine on **2026-12-15**. Each question keeps its number, its recommendation and now its
answer; the text above is written to the answers. Questions 1 to 6 were answered as recommended. **Question 7 was
answered NO** and **question 8 was answered B**, each as stated under it. **Question 9, raised in review, was
answered (a)** as recommended: the text above stands.

1. **What is the client address behind a proxy?** The per-address throttle (§5.6.6) needs it, and §5.3 gives none. With
   `--behind-proxy` every client looks like the proxy. *Recommend:* take the last `X-Forwarded-For` entry, the one the
   proxy adds, and have DEPLOY.md require the proxy to set it; without the flag use the connection's address.
   **Answered 2026-12-15: as recommended.** The last `X-Forwarded-For` entry; DEPLOY.md will require the proxy to set or overwrite it, a change made in phase B.
   This assumes exactly one proxy in front of the server (§5.6.6).
2. **How far does "every call traces to a person" (answer 3) reach?** Today a journal row records the agent name a call
   claims. *Recommend:* in M6.6 only `account_events` names the person, with the key's owner one join from every key; and
   add a nullable `events.key_id` in phase B if the events table has a single insert path (to be checked then), so a journal
   row names its key. If you want it on every table, that is a bigger change and its own phase.
   **Answered 2026-12-15: as recommended.**
3. **Add `golang.org/x/crypto` as a direct dependency?** Argon2id is not in Go's standard library. *Recommend:* yes, and
   import only `argon2`. **Answered 2026-12-15: yes.**
4. **Does making and revoking your own key need a password session?** Answer 13 names admin actions only. A key session
   that could make keys could mint a lasting copy of a stolen key. *Recommend:* yes, password session only (as written),
   with `cairnbook key add --owner` as the server-side way. **Answered 2026-12-15: yes, as written.**
5. **May a viewer post their own password change and `viewer` keys?** It extends D24 (every viewer POST but settings is
   `403`). *Recommend:* yes, for `/ui/account/password`, `/ui/account/keys` and the revoke route, and nothing else.
   **Answered 2026-12-15: yes, on those routes only.**
6. **Should the forced change ask for the one-time password again?** As written it does not (§5.6.7); the session
   has just proved it. *Recommend:* as written; asking again would need the one-time password to stay valid after its
   one sign-in. **Answered 2026-12-15: as written.**
7. **Lock per account and address: should a correct password from an address with no recent failures on that account
   pass a lock (the clean-address pass)?** *Recommended NO.* A
   locked account refuses every password, so anyone who knows a username keeps the owner out as long as they send one
   request every 15 minutes (§5.6.6). Letting a clean address through gives a guesser guesses; there is no way to
   open the lock to the owner without opening it to some guesses.
   **Answered 2026-12-15: NO.** There is no such pass in any form, and **the YES forms are rejected**: the
   unbounded one (about 10 000 guesses per 15 minutes, 960 000 a day) and the bounded one (K = 3 checks a window and a
   `lock_checks` column). Whether a lock holds does not depend on the client's address having no failures (§5.6.6).
   The text of §5.6.4 and §5.6.6 stands as written; nothing was added for this question.
8. **Your answer 6 says "never a permanent lock". NIST SP 800-63B-4 requires a disable at 100 consecutive failed
   attempts. Which do you want: no limit on the total of guesses (answer 6 as it stood), or a hold at 100
   consecutive failures?** These two cannot both be had. Whether the project aims to conform to NIST SP 800-63B is not
   in your answers; the design has used it as its reference for the limit on failed attempts, and does not claim
   conformance anywhere else. **Answered 2026-12-15: B, a hold at 100 failed attempts in a row.** Answer 6 is
   amended for the 100-in-a-row case: the timed lock never lasts for good, and a hold does, until a password reset (the admin page's reset or `cairnbook
   user reset-password`).
   The rules are under the question and in §5.6.6; **the time-based lock (it expires, and `unlock` clears it) and the
   hold (only a password reset lifts it) are two different things**, and the text keeps them apart.

   *What NIST says* (SP 800-63B-4, section 3.2.2, Rate Limiting (Throttling),
   https://pages.nist.gov/800-63-4/sp800-63b/authenticators): the verifier "SHALL limit consecutive failed
   authentication attempts using a specific authenticator ... to no more than 100 by disabling that authenticator";
   an authenticator that has been disabled "SHALL be required to rebind" to the account to be usable again; and "When
   the subscriber successfully authenticates, the verifier SHOULD disregard any previous failed attempts" for the
   authenticators used. (The ellipsis marks words the quotation leaves out; the page has the full sentence.) The count is of **consecutive** failures: only a success or a rebind resets it,
   never time passing. Revision 3 (SP 800-63B, section 5.2.2) already capped consecutive failed attempts on one
   account at 100; revision 4, which replaced it, requires the disabling. Answer 6, as it stood, conflicted with the
   standard the design cites: a lock that always ends by itself, and a counter that 24 hours of quiet clears, never
   reach a total. The operator chose B on 2026-12-15 (and **rejected option A**, keeping answer 6 unamended, which
   left no limit on the total: 96 a day at the lock's cap, 35 040 a year).

   *Why B.* It is the only form that bounds the guesses, and the standard the design cites asks for it. The cost, which
   the operator accepted, is that **an attacker can force a hold** (about 23 hours of one request every 15 minutes, 100
   requests from one address) and the owner is then refused until an admin resets the password, **even after the
   attacker has gone**, and the old password is discarded. §5.6.6 states the bound, the cost and the recovery in full.
   *Why `unlock` does not lift a hold:* NIST says a disabled authenticator "SHALL be required to rebind", and an
   `unlock` that left the password as it was would not be a rebind.

   **The rules of B, as applied in the text above.**
   - *Store (§5.6.10), two columns of `users`:* `run_failed_count INTEGER NOT NULL DEFAULT 0`, the **consecutive**
     failed real verifications, **never cleared by time** (it is separate from `failed_count`, which keeps the lock's
     schedule and does restart after 24 hours without a failure), and `held_at TEXT`, set when the account is held.
   - *§5.6.4, step 6 (in the failure's own transaction).* A failed **real** verification, one of an existing, enabled
     account's own hash (a wrong password, and a wrong current password on a
     password change), adds 1 to `run_failed_count`. A refusal without a verification (an unknown name, a bad shape, a
     disabled, locked or held account, an expired or used one-time password, which verifies no more) adds nothing, and **neither does a refusal at step 7**, whose verification passed.
     At 100, `held_at` is set in the same transaction and `lockout.hold` is written (the target; the count; never
     capped, as `lockout.start` is not).
   - *§5.6.4, steps 4, 5 and 7.* A held account is verified against the dummy, as a locked one is, and a hold is a
     condition of step 7 beside "not locked": a session is made only if the user is **not held** inside the session
     transaction. A good sign-in sets `run_failed_count` to 0 with the other counters, in the session transaction. A
     failure while held moves no counter and refuses without checking the password.
   - *Password change.* A held account's current-password check is made against the dummy and is refused as a wrong
     password; a good current-password check does not reset the count (only a sign-in does, as NIST words it).
   - *Recovery (a rebind lifts a hold).* `cairnbook user reset-password` and the admin page's reset
     (`UserPasswordReset`) set `held_at` to null and `run_failed_count` to 0, with the rest of the counters, in the
     transaction that sets the new one-time password, and write their events. **The ways the count is reset are
     exactly three: a good sign-in, `user reset-password`, and the page's reset; no time resets it, and `cairnbook
     user unlock` does not.** `unlock` clears only `failed_count`, `last_failed_at` and `locked_until` (a timed lock),
     as before, and on a held account it changes nothing that matters: the hold stays. **Nothing else lifts a hold.**
     `user list` shows a held account. A new `user add --admin` under another name is as it was.
   - *§5.6.6, §5.6.7, §5.6.13, §8, CONTRACT items 85, 87 and 92, the `user unlock` row of the command table and
     PLAN.* §5.6.7's "the lockout counters cleared" and item 87's "clears the lockout" read as including the hold and
     `run_failed_count`; the `unlock` row and §5.6.6's recovery paragraph say that `unlock` leaves a hold in place. "A
     lock never lasts for good; a hold does, until a password reset (the admin page's reset or `cairnbook user
     reset-password`)"; the "no limit on the total" sentences are replaced by the bound and the costs above; answer 6
     is amended for the 100-in-a-row case, at the operator's decision. The tests add: the 100th consecutive failure
     holds the account and a correct password is then refused until a password reset (not `unlock`, and not the
     passing of time); 99 failures, then a good sign-in, then 99 more do not hold it (the count is consecutive); 24
     hours without a failure leaves `run_failed_count` and clears `failed_count`; `reset-password` and the page's
     reset clear the hold and `unlock` does not (it leaves `run_failed_count` too); a held account answers as a wrong
     password, byte for byte and in time; a refusal without a verification (a lock, a hold, an unknown name, a disabled
     account, an expired or used one-time password) does not move `run_failed_count`, and a disabled account's, an
     expired and a used one-time password's failures still move `failed_count` as they did before the hold (a lock's
     and a hold's move neither); a refusal at step 7 (a reset landing after the verification) does not move
     `run_failed_count`.
9. **During a timed lock, may the signed-in owner change their password?** §5.6.8 says the
   current-password check of a **locked** account is made against the dummy and refused, as a held account's is.
   Question 8 asked for this for a held account only; the locked half is a new rule that no answer asked for, put in
   the text and flagged here. **Answered 2026-12-15: (a).** The text stands as written. The options:
   - **(a) The check goes against the dummy (the text as written). Chosen.** The owner cannot change their password while the
     account is locked. An attacker who keeps the account locked (one request every 15 minutes, §5.6.6) also keeps a
     signed-in owner from changing the password, and a stolen session cannot guess the current password past the lock.
   - **(b) The check is a real one. Rejected.** The owner could have changed their password during a lock. A stolen
     session could then have made current-password guesses during a lock, past the limit that a sign-in has. Under (b)
     the check would be a real verification, not a refusal without one, so a wrong guess would add 1 to
     `run_failed_count` and so count toward a hold at 100 (§5.6.6 defines the hold by failed real verifications in a
     row, a wrong current password on a password change included). Whether it would also move `failed_count` during a
     lock, and so whether a guess could extend `locked_until`, is a choice that (b) never made, because it was rejected.
   *Recommended (a)*: a lock is meant to stop guessing at the password, and a signed-in session is not proof of the
   owner. **The operator chose (a) on 2026-12-15, as recommended.**

## 6. Clients

### 6.1 Claude Code plugin

Lives in this repository, under `plugins/claude-code/`, published through a
marketplace file at the repository root.

```
plugins/claude-code/
  .claude-plugin/plugin.json   name "cairnbook"; no userConfig (D36): no server and
                               no api_key. The key and the server come from
                               elsewhere, as below
  .mcp.json                    server "cairnbook": ${CLAUDE_PLUGIN_ROOT}/bin/cairnbook-launch mcp
  bin/cairnbook-launch             finds the cairnbook binary on PATH, then in ~/.local/bin
                               (D37); if neither has it, exits 127 with one line
                               naming the install command
  hooks/hooks.json             registers the same hooks as cairnbook enable (D15,
                               D41's prompt-submit and pre-tool-use, and
                               #312's post-close):
                               SessionStart → cairnbook hook session-start;
                               PreCompact and Stop → cairnbook hook pre-compact
                               and stop (D15). The hooks reference says
                               PreCompact stdout becomes instructions for the
                               compaction summary. That is not confirmed in a
                               live session (issue #26), so the skill does not
                               rely on it (§4.1). Each runs through bin/cairnbook-launch
  skills/cairnbook/SKILL.md        how to work with Cairnbook: the task loop below,
                               what each hook puts in front of the agent, how
                               to answer a refused close, and how to insert a step
  commands/init.md             /cairnbook:init → cairnbook init, with the flags given
  commands/status.md           /cairnbook:status
```

The plugin does not bundle the binary. A plugin's `bin/` is on the Bash
tool's PATH only, and shipping per-platform binaries in a plugin is not
documented, so the binary is installed once per machine and the launcher
finds it. The launcher searches PATH first and then `~/.local/bin`. `CAIRN_HOME/bin`
is not searched (D37). If `cairnbook` is in neither place, the launcher prints one line
naming the install command and exits 127, the status a shell gives a command it cannot
find. Only absolute PATH directories are searched, so an empty or relative entry never
runs a cairnbook binary from the directory a session is in. A cairnbook that is the launcher itself,
through a link on PATH, is skipped, so the launcher does not run itself.

**Key and server (D36).** The plugin holds neither. The API key comes from
`CAIRNBOOK_API_KEY` or `~/.config/cairnbook/client.env`, as §5.2 says, and the server comes
from each project's `.cairnbook.toml`. Installing the plugin asks for no key and no server.

**Plugin or `cairnbook enable` (D34).** The plugin and `cairnbook enable --agent claude-code`
are alternatives, and the plugin is the recommended route for Claude Code. Enable
checks whether the cairnbook plugin is enabled in Claude Code settings. If it is, enable
says so and adds no hooks, because the plugin's `hooks/hooks.json` already carries
them. Otherwise enable behaves as §5 describes. The check is built (issue #193) and not
released yet, so a binary from before it still writes the hooks.

**The task loop the skill teaches:**

1. The session-start block carries the active task, its current step and its next
   action. Call `task_current` only if the block is missing or you need more (D35).
2. For new work, call `recall` with the goal, then `task_start` with a brief
   and plan.
3. For each step: `step_update` to start it, do the work, `step_update` to
   finish it with a summary. Log decisions and blockers with `event_log`.
4. When something is worth keeping, `learning_add`.
5. Close with `task_close`. If it is refused, supply what it lists.

A harness with its own doctrine (Bishop) replaces steps 2–5 with its own
rules, written in terms of the same tools.

**Operator-approved 2026-12-15 (D43); built in M6.5, 8c (plugin 0.7.0).** The plugin's `hooks/hooks.json` also registers
`cairnbook hook usage` for `Stop`, `PreCompact`, `SubagentStop`, `SessionEnd` and, with the matcher
`^mcp__(plugin_cairnbook_)?cairnbook__(step_update|task_close)$` (the two tools under both names Claude Code gives
them, as `post-close` matches `task_close`, anchored), `PreToolUse`, each through `bin/cairnbook-launch`, all but
`SessionEnd` with a `timeout` of 5 seconds as the hard cap on a run. `Stop` and
`PreCompact` already have a group, so the new command is a second handler in it, and `SubagentStop` and
`SessionEnd` are new keys. `PreToolUse` gets a new group beside the one already there. The hook is described in
§4.1. It adds no skill text, since the agent does nothing for it.

### 6.2 Other clients

Plan v1 (decision D14) gives every client other than Claude Code the CLI over
the same HTTP API (`internal/cli`, built in M4). Bash is enough for that, so
no per-harness plugin is needed in v1. The rows below are the per-client
registrations. They come through `cairnbook enable`, built in M4 (OpenCode and Pi
experimental, as PLAN.md §3 sets out). Per-harness plugins are Later.

| Client | Registration | Instructions | Notes |
|---|---|---|---|
| OpenCode | `opencode.json` → `"mcp": {"cairnbook": {"type": "local", "command": ["cairnbook", "mcp"]}}` | The skill text via `"instructions"` | Raise the default 5 s timeout. Tools arrive as `cairnbook_*`. |
| pi | `.pi/mcp.json` with `"exposure": "direct"` | `AGENTS.md` | The default `codemode` exposure hides the tools from the model. |
| Codex CLI, Gemini/Antigravity | `<client> mcp add cairnbook -- cairnbook mcp` | `AGENTS.md` | Not tested; listed for later. |
| Any MCP client | `cairnbook mcp` over stdio | The skill text | The contract is the tool list in §4. |

### 6.3 Bishop

Bishop becomes a crew pack: a Claude Code plugin in the bishop-harness
repository that depends on the `cairnbook` plugin. It ships the crew, the soul,
its skills and its lifecycle rules, written in terms of Cairnbook's tools, with
no state files of its own. That work belongs to the bishop-harness
repository. PLAN.md lists what Cairnbook must provide for it.

## 7. Review loop (optional, later)

Written fresh after the core is in use, guided by bishop-memory (PLAN.md, Later):

> *Note, 2026-12-22 (proposal; not built): D47 proposes to amend
> this heading and the line above. The scheduled review that only suggests (§10.4) would be
> built before the pilot (M6.8), not later, so "later" would hold only for classify and
> grade.* *Dated note, 2026-12-24: D47 was adopted by the operator as written. The heading and
> line stay as written until the item that builds the review (M6.8 item 6) lands the amendment.*

- **Classify**: a scheduled agent assigns a category and a confidence to each
  new finding.
- **Process**: a scheduled agent groups a category's findings, recommends
  accept, reject, supersede or defer for each, and drafts directive
  proposals.
- **Grade**: a scheduled agent grades each closed task A–F from its brief,
  steps, reviews and close record, with suggestions.
- **Review page**: the operator accepts or declines each recommendation and
  proposal in one place.

The runner is engine-neutral: any client that can run an agent with the
review-loop MCP profile can drive it. The agents never change a finding's
status; they only recommend.

> *Note, 2026-12-22 (proposal; not built): D47 proposes to amend
> "The runner is engine-neutral" so that the runner may also be the server, driven by a
> timer, as an add-on (§10.3, §10.4). "The agents never change a finding's status; they
> only recommend" stays, and gains a test: no code path from the review to `LearningDecide`
> or `DirectiveRatify`.* *Dated note, 2026-12-24: D47 was adopted by the operator as written.
> The wording above is not changed yet; the amendment lands with M6.8 item 6, the item that
> first runs the review as the server.*

## 8. Security

- Local mode (D2) was designed and cut by D11 before it was built. Its design
  listened on nothing and kept the database file under the user's control.
- `cairnbook serve` binds loopback by default and refuses to bind anything else
  without at least one API key. TLS by certificate files or behind a proxy. The
  bind rules and the limits are in §5.3. The setup steps, the proxy rules and the
  systemd unit are in [DEPLOY.md](DEPLOY.md).
- API keys are stored hashed, with SHA-256 and no password KDF. A key is
  `cairnbook_` and 32 random bytes in unpadded base64url, shown once when it is
  made. A key issued before the rename, under the name Cairn, starts with `cairn_`
  and is still accepted: the same 43 characters follow the prefix, and the hash is of
  the whole key (D38, 2026-11-27). `cairnbook key add` makes one in the server's database and prints it once on
  stdout, with a warning on stderr. The database keeps only the hash, and nothing
  logs the key. `cairnbook key list` shows each key's name, scope and times, never the
  hash or the key. `cairnbook key revoke` ends a key at its next call, since the server
  reads the key table on every call. A revoked key keeps its name, so a name is
  never reused. Names are 1 to 64 letters, digits, dots, hyphens or underscores,
  and may not begin with `cairnbook_` or `cairn_`. `cairnbook key revoke` refuses a name that
  fails the pattern, or a name shaped like a whole key under either prefix, before it looks
  anything up. No revoke error repeats the name given, and the usage errors of `key add`, `key list` and `key revoke`
  repeat no argument or flag, and the unknown-action error of `key` repeats no action, so a key pasted as a name, as a
  positional argument, as a flag or as the action, or one with a character added or dropped, is not echoed. The one
  exception is the `--db` value, which database errors print (internal/server/db.go), because it is a path. If `cairnbook key add` cannot write the key to stdout, the key was made
  and nobody has seen it, so `add` revokes it and exits 1.

  The 256 random bits are what make a fast hash enough: a guess of the key is
  not the attack a slow hash defends against. Each key has one scope:
  `agent` (the MCP tools), `operator` (decisions and ratification), or `viewer`
  (read-only: the read routes pass, and every write route answers `403`
  `read_only`). Plan v1 (decision D13) drops the `admin` scope from the design.
- The role comes from the key's scope and from nothing else. The resolver never
  reads `X-Cairnbook-Role`, so an agent key that claims the operator role is refused
  on an operator route with `operator_only` (issue #110).
- In M2 a key is not bound to a project or an agent name. Any valid key may claim
  any project and any agent name in the request headers. That is intended for the
  pilot, where every key holder is trusted with every project. The audit trail
  records the name a call claims, not the key that made the call.
- `last_used_at` is written at most once a minute per key, so a read does not
  become a write on every call.
- An agent key cannot reach operator routes. The web UI asks for an operator
  or a viewer key (§5.5). A viewer key sees every page and gets 403 on every
  action that touches Cairnbook data (built in M3). The one exception is
  `POST /ui/settings`, which sets only the browser's refresh cookie (D24). *Approved by the operator on 2026-12-15 (M6.6 phase A; question 5 of §5.6, answered yes); built in phase C:* a
  viewer's **password session** may also post its own password change and make and revoke its own `viewer` keys; they
  write account rows and no Cairnbook project data, and every other viewer POST stays `403` `read_only`. A viewer
  **key** session gets neither (§5.6.8).
- Request bodies are capped on every route.
- Token usage (operator-approved 2026-12-15 (D43); 8b, 8c and 8d are built (M6.5), the operator's check of 8d still to do) sends counts and ids only (§3.8). A usage record has no
  field for text, a path or a prompt, and the server refuses an unknown field. The collector reads a transcript on
  the machine that holds it and decodes only the fields of `internal/transcript`. As with every agent call, a key is
  not bound to a project (above), so a key holder can report usage for a message id under its own project, and
  a message id already held by another project is ignored, never moved. A viewer key may read usage and prices
  and cannot write either (§5.5).
- Accounts (D44, M6.6; operator-approved 2026-12-15; phases B and C built, the admin pages of D not yet) change who may sign in and what a key
  may do. The design is §5.6, **approved by the operator on 2026-12-15 (phase A sign-off)**; the rule it carries: an API key,
  of any scope, never reaches an admin action (users, roles, password resets, keys of other people). Those need a
  signed-in password session. The threats, and the rule that answers each:
  - **Credential stuffing and guessing.** Passwords are at least 12 characters, hashed with argon2id at a cost an
    attacker with a stolen database also pays (§5.6.2). Online, a growing per-account delay and a per-address
    throttle apply, before any hashing; a lock never lasts for good, and after 100 failed attempts in a row an
    account is held until a password reset, the admin page's or `cairnbook user reset-password` (§5.6.6). The cost of hashing is itself capped, so
    the limit cannot be used to exhaust memory or CPU: at most `min(4, CPUs)` hashes at once, 32 waiting, passwords of at most 128
    bytes, sign-in bodies of at most 4 KiB. Attempts are counted when checked, an IPv6 client by its /64 (its /48 once
    8 of the /48's /64s are in the table), and attempts on one name run one at a time (a gate, one of 1 024, taken for
    every typed name whether or not it exists, with at most 4 waiting for one), so a lock is read after the attempt
    before it has written, and only one real guess passes a lock's expiry. Locks are taken in one order, gate, then
    hash slot, then database transaction, and every hash is computed before its transaction opens (§5.6.2). The gate's
    effect on others is stated: it takes 20 requests a second (900 IPv4 addresses) to keep one name's gate full, which
    makes that name's owner `503`, and about c × 20 a second (c × 900 addresses, c = min(4, CPUs): 900 on one CPU, 3 600 at four or more) to refuse every other user, which is the
    cost of saturating hashing with or without it (§5.6.13). A full address table
    refuses new addresses and evicts none, and **can be kept full by about 11 requests a second from 10 000 addresses
    (about 1 100 /48s, or 10 000 IPv4 addresses), when every new address, the owner's included, is refused `429`**
    with no password checked, until the source is blocked (§5.6.6, §5.6.13). A known username can still be **kept
    locked for as long as an attacker likes**, with one request every 15 minutes (one address can do it for about 20
    accounts), and the owner's correct password is refused meanwhile; there is no pass for a clean address (question 7,
    answered NO). That is accepted for v1. `unlock` and
    `reset-password` clear the timed lock; the recovery that works during an attack is `user add --admin` under a
    username nobody knows yet (§5.6.6). **The total of guesses against one account is limited to 100 in a row**
    (NIST SP 800-63B-4 §3.2.2; question 8, the operator chose B on 2026-12-15, amending answer 6). On the 100th failure the
    account is **held**, and **only a password reset lifts a hold**: the admin page's reset or `cairnbook user
    reset-password`; `unlock` and the passing of time do not. The cost is that an attacker who sends 100 failures,
    about 23 hours at one request every 15 minutes, holds the account until an admin resets the password, even after
    the attacker has gone, and the old password is discarded. A held account is refused as a wrong password
    (the same status, message and time), and a held admin is recovered by a reset or by `user add --admin` under an
    unknown name.
  - **Username lookup and timing.** An unknown, a disabled, a locked and a held account are each verified against a dummy hash
    and answered with the same status and message as a wrong password, so neither the answer nor the time says whether
    a name exists (§5.6.4). The gate is taken for every typed name, an unknown or malformed one included, so waiting
    for it says nothing either (§5.6.6); the one residue is that two names selecting the same one of the 1 024 gates
    wait for each other (§5.6.13). A stale hash that fails is followed by a dummy verification at the current parameters, so it
    is never quicker than an unknown name; it is slower by the stale verification, a residue stated in §5.6.13. The failure event stores no typed username, since a person can type a password into that
    field.
  - **Session fixation and theft.** A new token is made at every sign-in and a presented one is never adopted. A
    password change rotates the session and ends the rest; a reset, a disable and a role change end all of the user's
    sessions. The cookie is `HttpOnly`, `SameSite=Strict`, `Secure` where §5.5 says, and the token is stored only as a
    hash (§5.6.5).
  - **Cross-site forms and login CSRF.** Every form checks the origin and a CSRF value; the sign-in forms use a
    pre-session cookie for it, since no session token exists yet (§5.6.4).
  - **A key used for admin.** An API key never reaches an admin action: there is no wire route for one, a key cannot be
    `admin`, core refuses a key caller, and the UI refuses a key session, so one mistake is not enough (§5.6.8). A key
    session cannot make keys either, so a stolen key cannot spread itself. A key's owner disabled ends the key.
  - **The one-time password.** It is shown once to the admin, never sent, stored only hashed, about 99 bits, valid for
    one sign-in and 24 hours (consumed by a conditional update that also carries the verified hash, so two sign-ins at
    once cannot both pass and a reset that lands during a sign-in is not undone by it), and a session with it can do
    nothing but set a new password (§5.6.7). **A session of any kind is made only if, inside the session transaction,
    the user row still has the hash that was verified and the user is enabled, not locked and not held** (§5.6.4, step 7).
    A refusal there writes its failure in a transaction of its own, and the in-memory throttle slot is released only
    after a commit (§5.6.4, steps 6 and 7).
  - **Lock-out of every admin.** The last enabled admin cannot be disabled or demoted, in one transaction, and a
    server command makes an admin from the host. An attacked admin's lock ends by itself, and a held admin (100 in a row) is
    lifted only by a password reset, never by `unlock`; while an attacker keeps sending, a new
    admin under an unknown name is the recovery (§5.6.6, §5.6.8).
  - **Unrecorded actions.** Every admin action, sign-in, lockout, server key command and password or key change writes
    an append-only event (§5.6.9). The database refuses to change or delete one. Failure rows have two budgets, 30 a
    minute against existing accounts and 10 for unknown names, and the excess is counted in a summary row that names
    the targets; an attack spread over many accounts can still hide the exact rows of one (§5.6.13).
  - Not covered in v1: a second factor, a breached-password check, email, and a sub-domain that can set cookies
    for the host (§5.6.13).

### 8.1 Security additions: AI provider, secrets and redaction (redaction, the outbound client, the provider key, the secret check, the privacy notice and the prompt-injection and log rules built; the per-project accepting-admin record adopted, not built)

*D53 adopted 2026-12-23 and built (PR #371). D47 and D48 proposed 2026-12-22 and adopted by the operator as written on 2026-12-24; their rules below are built only where a bullet says so. See PLAN D47, D48 and D53.*

*Dated correction, 2026-12-24: this section was written as a proposal on 2026-12-22, when
nothing in it was built. The admin redact action and the project archive (the bullet "The admin
redact action" below, and §10.2) were built in PR #371 (issue #370, merged 2026-12-24).
Everything else here is adopted (D47, D48). Built since, each named in its bullet: the reserved
name `ai-review` (`internal/core/reserved_names.go`, PR #383; when this was written nothing wrote as it; the review run of PR #408, merged 2026-12-31, now does), the
outbound client (M6.8 item 2a, `internal/outbound`, PR #384; when this was written nothing called it, so the server
made no outbound call; the provider clients of PR #408 now do, and only while the add-on is on), the secret pattern check (PR #380) and the provider-key storage
(M6.8 item 3, migration 0017, PR #394). The privacy notice, the prompt-injection controls and the log rule are built
in part, as the dated note of 2026-12-31 below says. The wording below is otherwise as written on 2026-12-22.*

*Dated note, 2026-12-31: the sentence of 2026-12-24 that said the prompt-injection rules, the privacy
notice and the log rule had no code was true when it was written. Built since: the privacy notice (PR #404;
Admin > Add-ons shows it above the project tick boxes); the prompt-injection controls of the bullet below (the
model gets no tools, `internal/review/output.go`, PR #408; the output is checked by `core.ValidateReviewOutput`,
PR #395; the rubric says a learning's text is data, `internal/review/rubric.md`, PR #408; and the run has no path
to `LearningDecide` or `DirectiveRatify`, which a test in `internal/reviewrun` checks, PR #408); and the log rule (a
run row holds no prompt, reply or provider text, PR #408, and the scheduler's log lines for an unreadable schedule
never hold the error text, PR #415). Not built: the record of the admin who accepted the notice for each project
(it needs a migration; CONTRACT item 98).*
*Dated note, 2026-12-29: the provider-key storage, the first bullet below, is merged; the sentence
of 2026-12-22 that said no provider-key code existed was true when it was written.* It adds the
rules that the scheduled AI review (§10.4) and the redact action (§10.2) would need.
The server makes no outbound call today: a search of the non-test Go code on
`main` at `60dc436` (2026-12-22) found an HTTP client only in `internal/client` and
`cmd/cairnbook`, which call the server, and none in `internal/server`. The AI review
would be the first thing that sends text off the host.

- **Provider-key storage.** *Built and merged (PR #394, M6.8 item 3, issue #393, migration 0017).*
  Backups hold the whole database, so a plain-text provider
  key would be in every backup. The key is encrypted with a
  second key held outside the database (a file readable only by the service user, or a
  systemd credential). The key is write-only: afterwards the page shows set or not set, and the
  last four characters. After a restore without the encryption key, the add-on turns
  itself off and asks for the key again; it never runs with a key it cannot read. Where the
  encryption key lives was answered on 2026-12-24 (PLAN §10, question 3): a file outside the
  database, readable only by the service user (0600), or a systemd credential. As built:
  - *The encryption key.* 32 random bytes, kept as 64 hex characters in a file (`openssl rand -hex 32`). `cairnbook
    serve` takes the file from `--secret-key-file`, and when that is not given from the systemd credential
    `cairnbook-secret-key` in `$CREDENTIALS_DIRECTORY` (set by a unit with `LoadCredential=`). For the credential alone the mask is 0037, so the group-read bit is
    accepted (group write, group execute and every bit for others are refused): systemd's copy is mode 0400 plus an ACL for the unit's user (`src/core/exec-credential.c`,
    `write_credential`, which sets 0400 before it adds the ACL or falls back to chown), and stat shows the ACL mask as 0440,
    which gives no access to the owning group. That looser rule depends on the variable alone, so the group bit is
    accepted only when **root** owns the file: only a root-owned copy with an ACL shows group bits, and the copy
    chowned to the unit's user and the copy of a `systemd --user` manager are 0400. The ACL itself is not read,
    so a root-owned file with real group read and no ACL is still accepted, and the owner check adds nothing when
    the server runs as root. With neither, no
    provider key can be stored. **A file that group or others can read or write (any of the mode bits 0077), that
    is not a regular file, or that does not hold a key stops the server from starting**, with a message that
    names the source and the fix, never the path or the file's text. A path that is not a regular file is refused
    before it is opened, so opening a device or a FIFO has no effect. The open does not wait (`O_NONBLOCK`), so a
    FIFO swapped in after that check cannot hang the start (opening one for reading otherwise waits for a
    writer). The kind and the mode are then checked on the open file, not the path, so the file that is checked
    is the file that is read. The mode check is skipped on
    Windows, which has no such bits. *A file that is named and does not exist does not stop the server*: that is
    what a restore onto a host without the key looks like, and the server starts, logs one warning and holds the
    affected add-ons off (below). Refusing to start on a loose file and starting on a missing one is the choice:
    a loose file is a fault the operator can fix at once and the key may already have been read, and a missing
    file must not stop a restore that the operator is doing to get the data back.
  - *The sealed value.* AES-256-GCM from the Go standard library (`internal/secretbox`), no new dependency. A
    random 12-byte nonce is drawn for every write, so the same key sealed twice differs. The stored bytes are a
    format byte, the nonce, and the ciphertext with its tag. The add-on's key is authenticated with it
    (additional data `cairnbook/addon-secret/v1/<add-on key>`), so a row copied to another add-on does not open.
  - *Last four.* The last four characters are stored **in clear text beside the ciphertext**, not worked out on
    read. The reason: the status must show them also when the ciphertext cannot be opened (a restore without
    the encryption key), which is when an admin most needs to see which key was there; and a page view then
    needs no decryption. The cost is four characters of the key in every backup, which the page shows anyway. They
    are kept only for a key of 16 characters or more; a shorter key (8 to 15) shows as set with none, since four
    characters would be too much of it.
  - *The key's own rules.* 8 to 512 printable ASCII characters, no space and no control character (a pasted
    key with a line break or a space is refused, and not trimmed, so what is stored is what was typed). Only an
    add-on that declares network calls may hold one. No message repeats any of it.
  - *Write-only.* No call, page or log returns the key. `AddonKeySet` returns the status, `AddonKeyStatus` reads
    one of `not_set`, `set` and `needs_key` with the last four, and `AddonList` carries the same. The one reader of
    the clear key is `Local.providerKey`, which is not exported and is not reachable from a route; the code that
    calls the provider (item 6) gets a narrow door when it is built. A request that carries a key prints without
    it under every `fmt` verb, and `secretbox.Box` prints as a fixed word.
  - *Restore without the encryption key.* A stored key that cannot be opened (no encryption key loaded, a wrong
    one, or a changed value) is `needs_key`. The add-on is then **not active**: `AddonList` and `AddonActive` say
    so, so its job does not start and it makes no call, and nothing crashes. At start the server logs one warning
    for each add-on in this state (`Local.AddonKeysNeedingKey`, read from `logAddonStart`), whatever the
    configuration, naming the add-on and never a path or any key text; with no encryption key configured it is
    the only sign, since no route or page shows the state yet. The stored switch is not changed,
    so setting the key again, or putting the old encryption key back and restarting, brings the add-on back as it
    was. `needs_key` is the smallest way to show "needs the key again": a state, not a second switch.
    `AddonKeyClear` works without the encryption key, so a key that can no longer be opened can be cleared.
  - *Supply by environment or file only, storing nothing,* is not built. PLAN item 3 allows either; this one
    stores the key encrypted. It would be a second source for the same accessor and is left for later.
  - *Calls.* `AddonKeySet`, `AddonKeyClear` and `AddonKeyStatus`, admin password session only (a key of any scope is
    `session_required`, any other role `admin_only`, before every other check). There is no `/v1/` route and no
    CLI verb. Two `/ui/admin` routes, `POST /ui/admin/addons/{key}/key` and `POST /ui/admin/addons/{key}/key/clear`,
    carry the form on the Admin > Add-ons card (item 10). `AddonKeySet` and `AddonKeyClear`
    are refused while `CAIRNBOOK_ADDONS=off`; the status is not. The actions `addon.key_set` and
    `addon.key_clear` name the add-on and nothing of the key (§5.6.9).
  - *Changing the base URL clears the stored key.* Built with the AI review's settings (item 10, first cut):
    `AddonSettingsSet` deletes the stored key in the same transaction when the `base-url` of an add-on that
    makes network calls changes, and writes the same `addon.key_clear` event the clear call writes (naming the
    add-on, nothing of the key). The page then shows the key as "not stored" (state `not_set`; the page's words are "stored" for `set`, "not stored" for `not_set` and "needs the key again" for `needs_key`). Saving the same URL, or any other
    setting, keeps the key.
  - *What it does not protect.* A person who can read the running server's memory, or who holds both the
    database and the key file (the service user, root), can read the key. It protects a copy of the database
    taken without the key file: a backup, an off-site copy, a copied file. DEPLOY says to keep the key file
    out of the same backups.
- **Outbound requests.** *The client is built and merged (M6.8 item 2a, issue #381, PR #384):
  `internal/outbound`. Beyond the text below, it refuses a call whose resolved answer holds any
  bad address, treats 100.100.100.200 (Alibaba) and 168.63.129.16 (Azure) as metadata as well as
  169.254.169.254 and fd00:ec2::254, accepts an allow list only inside the private ranges, never
  lets the list reach link-local or metadata, and sets default limits of 4 MiB and 60 s that the
  caller can change. A well-known NAT64 address (64:ff9b::/96) is judged by the IPv4 address it
  carries and gets no allowance, and every address in the local-use NAT64 prefix 64:ff9b:1::/48 is
  refused as reserved, because the client cannot know how a network cuts that prefix (D3, 2026-12-28).
  The size limit counts decompressed bytes: the client drops a caller's `Accept-Encoding` and `Range`
  headers so net/http decompresses gzip before the limit applies, and it refuses any response that
  still names a content encoding other than identity (D4, 2026-12-28). A `HEAD` answer has no body,
  so neither the size limit nor the encoding refusal applies to it, and net/http asks for no gzip on it. It has no caller yet.* An admin-set base URL makes the server a client, so the usual
  request-forgery rules apply. HTTPS is required, except for loopback or a private address the admin
  has explicitly allowed (never a public host, so the provider key and the learnings are not
  sent in clear text over the internet). Redirects are not followed (`internal/client` already refuses them,
  and is the pattern to copy). Link-local and cloud-metadata addresses are refused after DNS
  resolution, so the check runs on the address that will be dialled, not on the name. Response
  size and time are capped. **Changing the base URL clears the stored key**, so a saved key
  cannot be sent to a host the admin did not enter it for.
- **Prompt injection and memory poisoning.** Learnings and close records are written by
  agents and may carry text from untrusted pages, files or tool output. The review treats them
  as data: they are delimited in the prompt, the model has no tools and cannot browse or act,
  its output must match a schema that core validates (ids must be in the supplied evidence),
  and the operator's decision is the gate. A poisoned learning can at most produce a wrong
  suggestion for a person to read. It cannot change a status. The hard rule in §10.4 (no path
  to `LearningDecide` or `DirectiveRatify`) is what bounds the damage. An agent writing a
  deliberately misleading learning is the same threat the operator's review already faces;
  the AI review adds a reader of that text, not a new authority.
- **Privacy.** The review sends learnings and close records to a third party. D43's "only
  counts leave the machine" is about the usage collector and stays true of it (D48). The
  rules: each project starts off; enabling a project shows a notice of what is sent
  (learnings and close records, never the provider key) and records the admin who accepted
  it; the notice and the list of what is sent are documented. A work project needs the
  employer's approval first, or a local model through an `openai-compatible` URL (PLAN §10,
  question 2).
- **Logs.** The log never holds the provider key, the prompt or the response body. The
  existing `redact` (`internal/server/handler.go`, which removes Cairnbook's own keys and
  bearer values) does not cover a provider key, so the provider key is never passed to a
  logger at all; masking is not the control.
- **Secret pattern check.** *Built and merged (PR #380, issue #378); the operator
  chose "warn and hold back" on 2026-12-24.* Before it, nothing checked learning, event or
  close-record text for secrets; only Cairnbook's own keys and bearer values are removed from
  logs (that removal is unchanged). One pattern check, in `internal/secrets`, finds a PEM
  private key header, AWS access key ids, GitHub, Slack, Anthropic, OpenAI, Google and Stripe
  keys, JWTs and Cairnbook's own keys (the two prefixes `internal/auth` defines, with the 43
  characters of a whole key). It returns a kind and a byte range and never the matched text.
  **It warns.** Core runs it after an agent write commits, over the free text of the call: a
  learning's five text fields, an event's text and data, a close record, a step's title and
  summary, a task's brief and a directive proposal. The write succeeds and is stored as
  written, and the answer carries `warnings`: for each field and kind, a code, the field
  (`lessons[2].why`), the kind and a message that names those two and nothing else. The
  warning is not stored and writes no journal row, so it cannot become a second copy of the
  secret. The call is in core, so the HTTP API and MCP return the list, and the CLI prints it
  to stderr (the human form) or leaves it in the JSON (`--json`). **It holds back.**
  `core.HeldBack` is true for a learning whose title, body, target, rationale or example
  matches, and `core.SplitHeldBack` separates a list into what the AI review may read and what
  it may not. Nothing is stored: the answer is computed from the text each time, so it covers a
  learning written before the check and follows the pattern list as it stands. The review
  (item 6) must build its input through one of them. The check does not read a task's close
  record for `HeldBack`; item 6 gathers close records as evidence and checks them with the
  package itself. **What it cannot do.** A pattern check misses a secret with no fixed shape (a
  password, a token with no vendor prefix) and matches text that is not one (a documentation
  example, a test fixture, a long identifier). It is a net, not the control: the control is
  that the AI review is opt-in per project. Admin > Redact (below) is the remedy for a real
  leak, after the secret is rotated.
- **The admin redact action.** The only way to remove a leaked secret from the data (§10.2).
  It needs a signed-in admin password session; an API key of any scope is refused (D44, rule
  13). It replaces text and leaves the row and its id, and its audit row never repeats the
  text, so the audit trail does not become a second copy of the secret. It covers every
  table that holds agent-written text (§10.2 lists them), and `learning_decisions` through
  a narrow exception to its trigger (PLAN §10, question 12, answered 2026-12-23); `reviews`
  is covered too (its `summary`, PLAN §10, question 14, answered 2026-12-24). It does not reach old
  backups: those need the written procedure of §10.2. The live file is cleaned by the
  secure-delete settings, an index rebuild and a checkpoint, and a file that was in use
  before the upgrade needs one compaction (§10.2, PLAN §10, question 13).

## 9. Token usage: the operator's decisions (2026-12-15, #325, D43)

**Operator-approved 2026-12-15 (D43). 8b, 8c and 8d are built (M6.5); the operator's check of the three pages of 8d is still to do.** The operator answered the fourteen questions of the
draft on 2026-12-15, and added one requirement, the per-task price lock (§3.8). This section is the record of the
answers, one line for each, with the question numbers kept. The design is in §3.8 (the store, the rules), §4.1 (the
collector), §5.4 and §5.5 (the routes and pages), §6.1 (the plugin) and §8 (security), with the call rules in
CONTRACT §4, §8, §8.1 and §9 items 64 to 79, and the milestone M6.5 in PLAN.md §3 (D43). Questions 7, 9 and 11
were answered otherwise than the draft assumed, and the text above was changed to match.

1. **Default of `usage`.** On. A project with no `usage` key gets usage.
2. **Price units and currency.** US dollars only; exact model-name matching (the unpriced list shows new names).
3. **Subagent roll-up.** A subagent's usage counts toward its parent's active step, split by agent type.
4. **Unattributed rows.** Kept, and shown as "unattributed".
5. **Retention.** Keep every row in v1; revisit at about a million rows.
6. **Does a viewer see cost?** Yes: a viewer sees tokens and cost.
7. **What `harness` holds.** The client's name (`claude-code`, `opencode`), not the agent's name. (The draft
   assumed the agent's name.)
8. **A step finished in the same turn.** Add the fifth registration: `cairnbook hook usage` on `PreToolUse` for
   `step_update` and `task_close`. It is part of the collector (§4.1).
9. **The collector's agent name.** With no `CAIRNBOOK_AGENT`, the collector writes as the reserved name
   `usage-collector`. (The draft assumed `main`.) CONTRACT §1.1's no-guess rule holds for every other write; this is
   its one named exception.
10. **Two sessions at once.** Accept the limit in v1, as CONTRACT §9 item 68 states; revisit if parallel tasks are
    common.
11. **Resumed and forked sessions.** Phase 8c checks a real resumed session before relying on id de-duplication.
    (The draft accepted the assumption without a check.)
12. **Where the offset lives.** A small file on the machine.
13. **Clocks.** As drafted: attribution by the server's clock at report time; the message's own time
    (`occurred_at`) only for the day a message is grouped under. (It no longer picks a price: see the price lock.)
14. **Usage not priced in v1.** `server_tool_use` and the `api-request` and `cost-state` lines are not priced in
    v1.
15. **The price lock (new requirement).** The operator's words: pricing may change over time and new models may be
    added, so lock the pricing per task, so the pricing used is associated with the task and a change of pricing
    does not change prices retroactively. The rules are in §3.8 ("The price lock"). The operator's requirement is
    the rule that a lock never changes and that prices never apply retroactively. The moment of the lock, the
    handling of an unpriced model, the per-row `price_id` for usage with no task and the absence of a re-lock are
    the shape the orchestrator proposed to the operator on 2026-12-15, open to change by the operator.
    The table and its columns are the design's choice. The refusal of a future `effective_from`, and of a
    backdated row older than the model's latest, are operator-approved (2026-12-15, after #332). This replaces the draft's cost at read time from the price in force at
    `occurred_at`.

Checks left to 8c, with no operator decision (8c is built). The live run on the test server on 2026-12-16 answered
part of them. Recorded as checked: the server's totals equalled `tokenscan`'s to the token, per model and on the
separate `agent_type` row for the subagent (6 subagent messages, all five counts equal), over all three sessions of a
check project; and a resumed session, which appended to the same transcript, grew the server's messages by exactly the
one new reply (29 to 30), so nothing was counted twice (question 11). That is the totals-and-resume part of 8c's exit
check only; the exit check as a whole is not recorded as passed. One open finding: the first session, the one in which
the project was set up, was not sent by the hooks on its own. Its counts arrived only when the operator fed a `Stop`
event to `cairnbook hook usage` by hand, and then they matched. Why the hooks did not send it is not known (the new
hooks were probably not yet active in that session; not proven). Still not recorded: whether `SubagentStop` fires for
every subagent (the subagent's usage arrived, but whether `SubagentStop` or the `SessionEnd` sweep delivered it was not
observed; if `SubagentStop` does not fire for every subagent, the sweep of the session's `subagents` folder is what
covers it, and the sweep is on now, pending that check; §4.1 says what it reads), whether `PreToolUse` on `step_update`
and `task_close` sees `transcript_path`, whether `Stop` and `PreCompact` have a time limit like `SessionEnd`'s, and the
count of lines the reader skips for size, which is not logged yet.

## 10. Work after M6.6 (adopted and proposed)

*D45 and D46 were adopted by the operator on 2026-12-22, D50, D51 and D53 on 2026-12-23, and D47, D48 and D49 on 2026-12-24, as written. D52 was adopted by the operator on 2026-12-28, as written. Of what is adopted, `backup prune` (D50, §10.1) is built (PR #364), `cairnbook db status` (§10.1) is built (PR #366), readiness and Admin > System (§10.1) are built (PR #372), and redact and project archive (D53, §10.2) are built (PR #371, issue #370, merged 2026-12-24); the add-on registry and Admin > Add-ons (D49, §10.3) are built (PR #375, M6.8 item 1, merged 4982998, 2026-12-24); of M6.8 (§10.3 to §10.5) the merged parts are named in §10.3; of M9 (§10.6) only the spike is merged (PR #390); nothing else is. See PLAN D45 to D53.*

D45 and D46 were adopted on 2026-12-22, and the order of work is PLAN §2. D50, D51 and D53 were
adopted on 2026-12-23, and D47, D48 and D49 on 2026-12-24. The design of D47 and D48 is adopted and built in part (the parts merged are named in §8.1 and §10.3), that of D49 is adopted and its registry is built (PR #375, merged 4982998, 2026-12-24; §10.3; nothing is registered in it yet), and that of D52 is adopted (2026-12-28) and unbuilt apart from the spike (PR #390). Of the
rest of §10, `backup prune`, `db status`, and readiness with Admin > System are built, redact and archive are built (PR #371, issue #370), and nothing else is. Nothing in §10 changes what the rest of this
document describes. Each subsection is an outline: the shape, the rules and the open
choices, with the detail in the milestone sections of PLAN §3. Where a proposal would
change text above, that text stays and carries a dated note (§3.3, §7, §5.5). The facts
were read from `main` at `60dc436` on 2026-12-22. The adopted order is PLAN §2: M6.6b,
M6.7 (§10.1, §10.2), M6.8 (§10.3 to §10.5), then M7, M8, After the pilot (§10.1
compaction and retention) and M9 (§10.6). The place of After the pilot is still open
(PLAN §10, question 7). The security additions are in §8.1.

### 10.1 Database care (M6.7, and After the pilot)

*D50 and D51 adopted 2026-12-23, as written. `backup prune` (D50) is built (PR #364, M6.7 item 1), `db status` is built (PR #366, M6.7 item 2, issue #365), and readiness and Admin > System are built (PR #372, M6.7 items 4 and 5, issue #369); the rest of §10.1 is not built. See PLAN D50 and D51.*

**Backup prune (M6.7, D50; built).** `cairnbook backup` writes to any new path and imposes no
name; the names are a convention in `docs/DEPLOY.md` (`cairnbook-<UTC stamp>.db`, and
`pre-upgrade-<stamp>.db` before an upgrade). `cairnbook backup prune` deletes old copies. It is a
CLI command, run by cron or a systemd timer, never inside
`serve`: the unit has `ProtectSystem=strict` and `ReadWritePaths=/var/lib/cairnbook`
(`docs/deploy/cairnbook.service`), and `internal/server/backup.go` says a backup is
never made from `serve`.

- **Pattern.** The command defines the name it trusts, and touches only files that match
  it: a regular file named `cairnbook-<stamp>.db`, with the stamp form the documentation
  already uses. A file that does not match,
  and the hidden `.cairnbook-backup-*` staging folders a killed backup can leave, are left
  alone. `pre-upgrade-*` copies are not in the pattern, and are removed by hand (decided
  2026-12-23).
- **Keep policy.** A dry run by default; 7 daily, 4 weekly and 6 monthly by default, set
  with `--keep-daily`, `--keep-weekly` and `--keep-monthly`; `--apply` to delete.
- **Verify before delete.** The newest copy is opened read-only and passes an integrity
  check first; if it fails, nothing is deleted. The newest good copy is never removed. The
  folder must belong to the user running the command and not be writable by group or others.

**`cairnbook db status` (M6.7, item 2; built, PR #366, issue #365).** Read-only: file size,
WAL size, page size, page count, free pages, schema version, and for every ordinary table its
rows and its oldest row, as plain text. It never compacts, checkpoints, vacuums or writes.
`internal/server/dbstatus.go` holds the logic, so the command package names no store.

- **Oldest row.** The earliest value of the table's creation-time column, chosen table by
  table (`statusTimeColumns`); a table with none shows `—`. FTS5 tables, their shadow tables
  and `sqlite_` tables are left out, and the output says so. A test fails when a migration
  adds a table with no entry.
- **How it opens the file.** It is run against the live database. With a `-wal` or `-shm`
  beside the file it opens read-only without `immutable` (`store.OpenExistingLive`), so it
  reads through the WAL and sees commits not yet checkpointed. With neither, it opens read-only
  and immutable (`store.OpenExistingReadOnly`): SQLite's read-only open of a WAL database
  creates an empty `-wal` and a `-shm` and leaves them, and the immutable open creates
  nothing. Immutable is never used when a `-wal` or `-shm` exists, since a `-wal` would hide commits.
  What it leaves: with neither file, nothing; with both, nothing, the `.db` and `-wal` unchanged
  and the `-shm` (the readers' marks) possibly changed; with only one of the two (a crashed
  server's leftover), SQLite creates the other and leaves it, and the `.db` is unchanged.
  Because an immutable read takes no locks, both names are looked at again after the read, and a
  `-wal` or `-shm` that has appeared (a server started) discards the results and exits 1. So does
  a `.db` that is no longer the same file, or that looks written (its size, modification time or,
  on Unix, change time differ): a short-lived command that opens the database, writes, and on
  closing checkpoints and removes the `-wal` and `-shm` leaves no name to find. The checks run
  when the read failed too, since a file written during a read without locks can give a torn
  page and a "malformed" error: that is reported as "changed during the run, run it again", with
  the read error as detail, and not as a corrupt database. On the WAL path only the same-file,
  owner and link-count checks apply, since a live server checkpoints into the file as it runs.
  **A limit that stays open:** "looks written" depends on the resolution of the file system's
  timestamps. A write in the same tick as the one before it (about 1 to 10 ms on Linux, 1 s on
  some file systems), or a stale attribute cache on a network file system, can go unseen. Off
  Unix there is no change time. It is a check, not a proof.
- **Links.** A symbolic link at `--db`, or at its `-wal` or `-shm`, is refused (exit 1), as
  restore refuses it: SQLite resolves a link in the last element of the path before it names the
  `-wal` and `-shm`, so a server's files sit beside the link's target and a look beside the link
  would find none and choose the immutable open on a live database. A link in a parent folder
  is harmless, since both names then lead to the same folder. On Unix a file with more than one
  hard link is refused for the same reason (a second name for a live database has no `-wal`
  beside it; SQLite only logs a warning), before the open and again after the read.
- **Owner.** On Unix it refuses a file the running user does not own, so a run as root cannot
  leave a root-owned `-shm` or `-wal` beside the file the service user must open. Run it as the
  service user. **A gap that stays open:** the owner check and the open are both by name, and
  SQLite opens the path afresh, not through a descriptor the command holds. A file swapped in
  between the check and the open is opened before its owner is known. The same-file and owner
  look after the read refuses a swap that is still in place, which narrows the gap and cannot
  close it.
- **Exit codes.** 0 done, 1 refused or failed, 2 usage.

**Readiness and warnings (M6.7, items 4 and 5; merged in PR #372, issue #369).** `/healthz` stays the liveness check: a fixed
`{"status":"ok"}` that does not touch the database. A new readiness URL reads the database
and fails when something is wrong, so a monitor such as Uptime Kuma can watch it. The
dashboard shows warnings for: last good backup too old, disk space low, and an unreadable
database. ("Last review failed or overdue" and "budget reached" come with §10.4.)

- **How the server learns the last backup time.** Backup runs as a separate process, and
  the service cannot write to the backup folder. The working position is the time in
  the modification time of the newest matching file in a configured folder, read by
  the server. `ProtectSystem=strict` makes the file system
  read-only but does not hide it, so the service user can read the folder if the folder's
  permissions allow it; the build checks that on a real unit and notes it in DEPLOY.md.
  Not tested here.
- **Admin > System** is a read-only page: version, backend (server configuration, never a
  switch), database size, last backup, readiness. Later milestones add the last review run
  and the retention summary.

*As built (PR #372, issue #369; CONTRACT item 108 was adopted by the operator 2026-12-24).*
`internal/server/readiness.go` holds the checks, so the command package names no store, and
`internal/ui/health.go` holds the interface the UI draws from (the UI imports no store or server).

- **The URL.** `GET /readyz`, open without a key, registered on the same mux as `/healthz`. It
  answers 200 `{"status":"ready"}` or 503 `{"status":"not_ready"}`, and nothing else. Each check is
  `ok`, `fail`, `not_configured` or `unknown` on the dashboard and Admin > System, and only `fail` makes
  it 503. The anonymous body has no check name or state, path, size, time, version or error text, and is
  `no-store`.
- **database.** `SELECT count(*) FROM schema_migrations` through the pool, under a 5 second timeout.
- **backup.** `--backup-dir` (empty: `not_configured`). The newest regular file whose name
  `ParseCopyName` accepts, the matcher `backup prune` uses; the newest by the stamp in the name, aged by
  its modification time. It fails when that is older than `--backup-max-age`, when no file matches and
  when the folder cannot be read. The server only reads the folder.
- **disk.** statfs of the database's file system (available blocks, so the root reserve is not
  counted) against `--disk-min-free`. Read on Linux, macOS, FreeBSD and OpenBSD; on any other system the
  state is `unknown` and never fails (NetBSD's `syscall` has no `Statfs`, Windows has none).
- **Defaults chosen.** `--backup-max-age 36h`: the DEPLOY cron makes a copy a day, so a healthy copy is
  at most about 24 hours old, and 12 hours of slack covers a late run; a missed night alarms by the
  middle of the next day. `--disk-min-free 1GiB`: a flat floor that is easy to state, with room for the
  `-wal` and a backup copy; a percentage would be lax on a large disk and strict on a small one.
- **Cache and bounds.** Results are held for 30 seconds, counted from the end of a run, and are taken from
  a context that does not end with the first caller's request, so the URL, the dashboard and the System
  page cost one read of each source per half minute. The lock is not held while the checks run. The
  database read, the backup folder, the disk and the file sizes are four probes that run together, each
  limited to 5 seconds. A probe that does not return (stalled storage or a dead mount, which no context
  can free) fails its check at the timeout, and while it is still out no other probe of that kind is
  started: the check stays `fail`, so a hang holds one goroutine and one thread for each probe, not one
  for each cache expiry. The caller that starts a run waits for it, at most about one timeout. A caller
  who arrives during a run is given the last result, but only while it is younger than the cache time plus
  two timeouts; past that the answer is "not ready", so an old "ready" is never served for a run that
  has stopped making progress.
- **Dashboard.** One warning for each failed check, for every signed-in user, with a fixed title
  ("The last good backup is too old or missing.", "Disk space is low.", "The database could not be
  read."). An admin password session also sees the reason and a link to Admin > System.
- **Admin > System** (`GET /ui/admin/system`) is guarded as the other Admin pages (a key is
  `session_required`, a non-admin is `admin_only`, no session is the redirect to sign-in) and is
  routed only when the server has the readiness checks. It shows the version as `cairnbook version`
  prints it, the backend (`sqlite`), the database and `-wal` sizes, the last backup with its age, the
  free disk space and the floor, and each check with its reason.
- **Not tested.** That a service under `ProtectSystem=strict` reads a folder such as
  `/var/backups/cairnbook` was reasoned from the unit and not run on a real unit.

**Off-site copy and restore drill (M6.7, item 6; documented in PR #368, merged; issue #367).**
`cairnbook restore --db <file> <backup>` exists. `docs/DEPLOY.md` and the wiki's Operations
page write an encrypted off-site copy and a restore drill, with no Go change. The copy is
encrypted with `age` to a public key whose private half stays off the server, and sent with
`rclone` as the one worked example; `cairnbook` itself encrypts and sends nothing. M8's exit
check ("backups verified by a restore to a scratch server") is the drill.

**Compaction (After the pilot).** `cairnbook db compact`, a maintenance command run with
the server stopped or at a quiet time, never a request handler. `VACUUM` rewrites the file,
needs spare disk and blocks writers; deleting rows does not shrink the file; in WAL mode
the file shrinks only after a checkpoint; moving an existing database to
`auto_vacuum=INCREMENTAL` needs one full `VACUUM`, and the recommendation is not to (open).
It also runs `PRAGMA optimize` and the FTS5 `optimize` command, with the umask and
exclusive-open care that `backup` takes.

**Retention (After the pilot, D51; adopted 2026-12-23, not built).** The default is to keep everything; this product is
a memory, and automatic deletion is the risky part. A rule per table says whether it may
be pruned, after how long, what is lost and what references it. Starting position:

| Data | Position |
|---|---|
| Learnings, directives, decisions, proposals, prices, price locks | Never pruned |
| `account_events` | Never pruned in this plan; a retention period needs its own decision (§5.6.9 says it is append-only) |
| Close records, lessons, mistakes | Never pruned (re-closing a task rewrites its lessons and mistakes, so they are not append-only) |
| Journal `events` of tasks closed long ago | Candidate, opt-in: export first, then prune |
| `token_usage` | Candidate, opt-in: roll up to daily totals, then prune raw rows; totals must not change and every `price_id` reference must stay valid. These rows have no delete trigger, unlike the four append-only tables |
| Agent `sessions`, superseded recommendations | Candidates, opt-in |
| Expired UI sessions, old AI run logs | May be deleted automatically (D51) |

Every rule that deletes is off by default, runs as a dry run first, takes a backup before
deleting, deletes in batches, writes an audit row, and shows a read-only summary on Admin
> System. Only an admin password session may change a retention setting. DESIGN §3.5 says
update and delete find a search row by scanning the index, so a bulk prune is slow;
the proposal measures it on a copy of the live database and plans a drop and rebuild of the
index for large runs. Open: which rules to turn on (PLAN §10, question 5).

### 10.2 Redaction and project archive (M6.7)

*D53 adopted 2026-12-23, as written; built (PR #371, issue #370, M6.7 item 3, merged 2026-12-24). Questions 12 and 13 were answered the same day, "Narrow exception" and "Secure-delete both". On 2026-12-24 the operator decided the rest: question 14 (redact covers `reviews.summary`), the wording of CONTRACT item 105 (one audit record per changed field), and that an archived project still accepts writes, with its tasks hidden from cross-project lists by default. See PLAN D53.*

Before this was built nothing could remove a leaked secret or an unwanted project. The only deletes in
non-test code are of `ui_sessions`, pending `steps`, and the rows rewritten when a task is
re-closed (`task_criteria`, `task_files`, `task_lessons`, `task_mistakes`). An agent's
secret therefore stayed in its table, in the search index and in every backup.

**As built.** The code is `internal/store/redact.go` (the one list of what a redact reaches,
`redactTables`, with a guard test that fails when a migration adds a table or a text column that is
in neither the list nor the list of what is left out and why), `internal/core/redact.go` (the calls
`RedactFind`, `RedactApply` and `RedactCheckpoint`), `internal/core/project_archive.go`, and the
pages Admin > Redact and Admin > Projects (`internal/ui/admin_data.go`). Migration 0013 holds the
trigger, the index option and the rebuild; migration 0014 the `archived_at` column.

- **Redact.** An admin password session only; an API key of any scope is refused (D44,
  rule 13). It replaces the text in a row and keeps the row and its id. It covers every
  table that holds agent-written text, so a secret has no second place to hide:
  `tasks`, `events`, `learnings` (including `decision_note`), `notes`, `directives`,
  `task_lessons`, `task_mistakes` (all search-indexed), and `steps`, `task_criteria`,
  `task_files` (its `path` and `note`), `learning_recommendations` (migration 0008),
  `directive_recommendations` (0020, its `reason`; the model's name and the input digest are not free text),
  `directive_proposals` (0009) and `reviews` (its `summary`), which are not, and
  `learning_decisions` (next point). The
  search is a literal, case-sensitive substring of at least 4 characters (SQLite `instr`, never
  `LIKE`); it lists at most 500 fields, and a longer result says so. An apply takes at most 500
  fields, in at most 100 rows of the indexed tables, and stops after 3 seconds (the fields it did
  not reach are reported, and the admin applies again): each changed row of an indexed table fires
  an update trigger that deletes the row's index entry by scanning the whole index, which was
  measured at about 17 to 20 ms a row in a 35 MB file with 44,000 rows, and about three times
  that at 111 MB, with the write lock held. All the changes of a call, and their audit rows,
  are one transaction. What a query returns from the search index
  follows for the indexed tables, because the update triggers of §3.5 run; what the index
  holds in the file is a separate matter (the "Old text left in the file" point below). The audit row goes in `account_events` (§5.6.9) and **does not repeat the text**: it
  names the table and the row, who did it and when. The exit check is that a redacted
  secret is found by no page, search, export or API call.
- **`learning_decisions`: a narrow exception (PLAN §10, question 12, "Narrow exception",
  2026-12-23).** Its note is agent- or operator-written text, and a trigger refused every
  UPDATE (migration 0010, line 41). Migration 0013 replaces that trigger with one that
  allows exactly one shape of update: the note held text (it is not NULL) and becomes the
  marker `[redacted]`, with every other column unchanged. Nothing else about a decision can
  change, and no row can be deleted. A redact therefore replaces a decision note whole, not
  only the typed text, since a trigger cannot know which part to keep. A test holds the
  trigger to every column of the table, so a column added later makes it fail until a
  migration replaces the trigger.
- **`reviews.summary` is covered (PLAN §10, question 14, answered by the operator on
  2026-12-24).** The `reviews` table holds a summary that an agent wrote; it is on the redact
  list and CONTRACT item 106 names it. The guard test finds `reviews` covered.
- **Line breaks.** A text of several lines (a private key) is searched in three forms, with its
  breaks as CRLF, as LF and as a lone CR, since a browser sends CRLF and a stored value may hold
  any of the three. One apply replaces all the forms in one pass over each value. A stored value
  that mixes styles inside the one secret matches none of the forms, so the page can say that no
  field holds it; the admin searches for a part that sits on one line. A text of any length is
  refused, with nothing written, as "the marker would leave it in place" when the end of
  `[redacted]` plus the text that follows would make the text again.
- **Old text left in the file.** The application stops returning the text at once, but
  the old text stays readable in the file until a cleanup removes it, in two places:
  the FTS5 index shadow tables, and the core free space. `search_index` is an ordinary
  FTS5 table, and the §3.5 triggers turn a redact into a delete and an insert on it. By
  default FTS5 does not remove the old entries on a delete: they stay in the shadow
  table `search_index_data` until a merge happens to remove them, and SQL can read them
  back. In the core file, `secure_delete` zeroes only content freed while it is on; in
  WAL mode the page as it was before the redact stays in the main file until a
  checkpoint, and older WAL frames stay until the WAL is reset or truncated
  (`wal_checkpoint(TRUNCATE)`); a shorter replacement usually leaves the old bytes in
  free space inside the same page. `VACUUM` alone clears neither the index entries nor
  the WAL, and `VACUUM INTO` copies the shadow tables as they are. So the exit check
  above is about what the application returns, and **every backup taken before the
  cleanup holds the text too**.

  **Decided: "Secure-delete both" (PLAN §10, question 13, 2026-12-23), as built:**
  - the FTS5 option `secure-delete` is set on `search_index` (migration 0013), and
    `PRAGMA secure_delete=ON` is in the connection string of every connection, the read
    connections too (`internal/store/store.go`, `backup.go`);
  - neither setting reaches what was freed before it was on, so migration 0013 also runs the
    FTS5 `rebuild`, which writes the index again from the tables;
  - a redact runs `PRAGMA wal_checkpoint(TRUNCATE)` after its commit, best effort, and says
    in its answer whether the `-wal` was emptied; a busy checkpoint is not an error, and
    Admin > Redact offers the checkpoint again. A start that applies a migration runs one too,
    since the rebuild writes into the `-wal`;
  - what remains is the free space of a file that was in use **before** the upgrade, which no
    setting can overwrite. The compaction is a backup restored as the live file (DEPLOY, "Redacting
    a secret"); a backup is written with `VACUUM INTO`, which copies no free page.

  The SQLite documentation says both the FTS5 option and the core pragma are needed, and the
  tests show it, on SQLite 3.54.1 (the one the driver bundles), by reading the raw bytes of the
  `.db`, the `-wal` and a backup made afterwards for the secret and for the one word of it that
  the index stores as a term (`internal/store/redact_test.go`, `redact_upgrade_test.go`):

  | Case | Secret left in a file after a redact |
  |------|--------------------------------------|
  | neither setting | the whole secret and its word, in the `.db`; the word, in a backup |
  | the pragma only | the word (the index term), in the `.db` and a backup |
  | the FTS5 option only | the whole secret and its word, in the `.db`; a backup is clean |
  | both | none |
  | a v12 file upgraded, with the rebuild, then compacted (a backup restored) | none |
  | the same, compacted by `VACUUM` in place | none |
  | the same, **not** compacted | the live `.db` still holds it; the backup made after is clean |
  | a v12 file upgraded **without** the rebuild | the word, in the `.db` and a backup |

  The rebuild took 211 ms for 44,000 rows in a 35 MB file and 675 ms for a 111 MB file. After
  the migration the `-wal` was 6.1 MB for a 61.7 MB file with 40,000 notes (622 KB for a 6.4 MB
  file), about a tenth of the file; the file needs room for it, and a full disk makes the
  migration roll back and the server not start.
- **JSON is re-encoded.** An event's `data` is JSON that the reads return as it is, so a redact
  there changes the strings and keys inside it and never its syntax. The value is written out
  again, and that changes more than the text: object keys come out in sorted order, spaces
  between tokens are dropped, an invalid UTF-8 byte becomes U+FFFD, and a number, `true`,
  `false` or `null` that holds the text becomes the string `[redacted]` (its type changes).
  An object that names a key twice (which Go's decode into a map would collapse, dropping the
  earlier value, where a secret may sit) is written out from the token stream instead, with
  both keys and their order kept (`replaceInJSONTokens`); the search walks the same tokens, so
  a secret only in the earlier value is found. A text that runs across the syntax (a quote, a
  bracket, a colon) is refused, with the table, row and column named in the message and no text
  in it; the call writes nothing, and the page shows the search again with the admin's own boxes
  and the refused field unticked. For that case the way out is a shorter piece of the text that
  sits inside one value; a secret that cannot be split so (it is made of syntax characters) has
  no route in the application, and a direct edit of the database with the server stopped, after taking a backup, is
  then the only one. That limit is stated, not solved.
- **Project archive (migration 0014, Admin > Projects).** An archived project is hidden from the
  nav and from every list of projects (the project switcher, the Projects page, `project_list`
  of the API and the CLI) and is kept in the data: one column (`archived_at`) changes, nothing
  is deleted, and unarchiving puts the project back. An admin password session only; each
  change writes an account event (`project.archive`, `project.unarchive`) naming the project.
  **Decided by the operator on 2026-12-24: archive is a view filter, not a lock.** An archived
  project still accepts writes from an agent (the project's row is found, `last_seen_at` moves
  on, claims work as before), and a direct address (`/ui/p/<project>/...`, or `project_list`
  with its name) still opens it. Its tasks are left out of the task lists that span projects by
  default: `task_browse` with no project (the Tasks page with no project filter), and the
  dashboard's running list and its running and blocked counts. A task list filtered to the
  project still shows them, `task_browse` takes `include_archived: true` to keep them in a list
  across projects (the Tasks page has no control for it), and search still finds them. The
  dashboard's closed-task figures are history and still count them. The marks: `project_list` with its name returns `archived: true`, and
  the pages of that project (its task page, its learnings, its settings, and the task list or
  learnings list filtered to it) carry a note under the header, "This project is archived". The
  project filter of the task and learnings lists is built from the project lists, so an archived
  project is not an option in the menu; one reached by a link or an address stays selected,
  labelled "(archived)". That is a known gap, not a decision: to filter by an archived project
  from the menu, the filter would have to list it. The operator chose not to refuse writes to an
  archived project.
- **Why delete needs its own decision.** Export and delete of a project is not proposed
  here. A delete would meet the four tables whose triggers refuse deletion:
  `learning_decisions` (migration 0010), `model_prices` and `task_price_locks` (0011) and
  `account_events` (0012). Removing a project from them means either dropping a guard that
  exists to keep the history honest, or leaving rows behind. That choice is the operator's
  (PLAN §10, question 11).
- **Old backups.** Redaction does not reach them. A written procedure says which backups
  hold the secret and how to retire them (by name and by hand, the local copies and then the
  off-site copy; not the prune of §10.1, which keeps by a count of days, weeks and months and
  cannot tell which copies came before the redact). It
  starts only after the live-file cleanup above, since a backup made before that cleanup
  holds the text too; `docs/DEPLOY.md` "Old backups and redaction" says so and gives a byte
  check (documented in PR #368, merged; issue #367).

### 10.3 Add-ons (M6.8)

*Proposed 2026-12-22; adopted by the operator as written, 2026-12-24; the registry, the `addons` table and the Admin page are built (PR #375, merged 4982998, 2026-12-24; M6.8 item 1, CONTRACT item 93), and the job scheduler (PR #385, M6.8 item 2 cut b, CONTRACT item 94, merged 2026-12-29), the outbound client (PR #384, cut a), the provider key storage (PR #394, item 3) and cut (c), the paused-job notice, the resume and the pruning (PR #403, merged a74f5cd, issue #400), are merged; the AI review is registered in PR #404 (issue #402, M6.8 item 10, first cut; merged 14c33c8). See PLAN D49.*

An add-on is a feature with a switch, compiled into the one binary and registered at start.
It is not code uploaded at run time. Go's `plugin` package is not used (host and plugin must
be built with the same toolchain, build tags and dependency versions, which does not suit a
shipped binary), and no RPC plugin system is built now; that stays an option if third parties
ever write add-ons.

- **Registry.** Each add-on declares a key, a name, a description, a settings schema, whether
  it makes network calls, its background job if any, and its Admin panel. *Built:* the package
  `internal/addons` holds the declarations (`Addon`, `Setting`, `Job`) and `Registry`. `addons.Builtin()`
  is the registry of this build and holds the AI review (`aireview.go`), **built and merged in PR #404 (issue #402;
  M6.8 item 10, first cut)**: it is off by default and declares network calls. It declared no job at that cut; since PR #408 (merged 2026-12-31) it declares one, "Review run". A settings schema is a list of settings of five
  kinds, a line of text, a switch, a whole number, a choice among fixed options and a set of projects (stored as
  a sorted, comma-separated list of names), each with a label and its limits, and a text may carry a check
  function (the AI review's allowed private ranges use it), and an add-on may carry one check across its settings
  (`CheckValues`, used for the AI review's base URL against its ranges); a setting
  holds no secret. A `Job` is a declaration (name, description and a `Run` hook) that the job scheduler
  below runs. The panel is a title and no route.
- **`addons` table (migration 0015, the next free number after 0014).** Key, enabled, settings, updated by, updated at. An
  unknown key is ignored and reported, not fatal. *Built:* `key` is the primary key, `enabled` is 0 or 1,
  `settings` is a JSON object (a `CHECK` holds it), `updated_by` is the admin's user id and `updated_at` is
  in the stored form of the other times. An add-on with no row is off, with its default settings. The
  table is not covered by a redact (it holds no agent text) and `db status` shows it without an oldest row.
  The migration is one way: a v14 binary refuses a v15 database, so going back means restoring the backup
  taken before the upgrade.
- **Off by default.** Turning one off keeps its settings and data, and stops its job from starting
  again. *Built:* a row is written the first time an admin turns an
  add-on on or saves its settings, and turning off sets `enabled` to 0 and keeps the row. This build
  registers one add-on, the AI review, and it declares one job, "Review run" (none before PR #408, merged 2026-12-31). `Active` (on, not forced off, and no stored provider key that cannot be opened: see the
  provider key below) is the flag a job must test
  before it starts, and the scheduler below does. A run already under way is not left to finish
  (this amends the earlier wording of this section and of DEPLOY, which let a run under way continue; D49,
  "off stops the job", and CONTRACT item 94 agree with cancelling; operator to confirm, 2026-12-24): the
  scheduler cancels it at its next look, within the poll interval (30 seconds), and records it as canceled.
  That is not yet "from then on" in the sense of item 94: a run can make calls for up to 30 seconds after
  the turn-off. A job that makes outbound calls therefore checks `AddonActive` before each call (a
  requirement on the job, item 6's run, in the PLAN; the scheduler does not guard each call, and the
  outbound client of cut (a) knows nothing about add-ons).
- **The job scheduler (M6.8 item 2, cut b).** *Built and merged (PR #385, issue #379); migration 0016.* One
  `Scheduler` (`internal/server/scheduler.go`) runs in a goroutine of `cairnbook serve`, started
  with the handler and stopped with it, and never inside a request (the write timeout is 30 s). It
  wakes every 30 seconds and, for each registered add-on that declares a job with a `Run`, asks
  `Local.AddonActive` (the same expression as `AddonList`'s `Active`, with no admin session) and starts
  the job if it is due. The state is in two tables. `jobs` has one row for each add-on job, made
  when the scheduler first sees the add-on active: `next_run_at`, `paused` and `paused_at`,
  `failures` (in a row), the lock (`locked_by`, `locked_until`) and the last run's start, end, result
  and error. `job_runs` has one row for each run: start, end, result (`running`, `ok`, `error`,
  `canceled` or `abandoned`), error text, duration, the scheduler that ran it and `detail`, a JSON
  object that is `{}` until the AI review (item 6) writes its counts, tokens and cost there. Rules:
  - *Single-run lock.* A run is claimed by one write transaction that checks the job is not paused
    and is due, and that it is not locked or its lock has lapsed, then sets the lock. The write
    transaction is what keeps two schedulers, in two processes or one, from both claiming. The lock lasts
    the run's time limit (30 minutes, which ends the run's context) plus a minute, so a live run ends
    first and a dead process's lock lapses; the run it left is marked `abandoned` by the next claim.
    Runs never overlap **as long as a job returns when its context ends**: the lock is not renewed (there
    is no heartbeat), so a job that ignores its context past the lock lapses can overlap the next run. The
    clocks of the processes must agree to within the minute of slack, or a lock can be taken early.
  - *Restart and downtime.* `next_run_at` is stored. Every due time the scheduler sets is `Cadence.Next(moment)`
    of a `Job.CadenceNow` read (see "Daily schedule" below): an interval after the moment for an every-hours
    schedule (`addons.Job.Every`, 24 hours when 0, or the setting), the next time of day for a daily one. A job
    first seen is due `Cadence.Next(now)`, so switching an add-on on does not start an every-hours job before its
    settings are saved. A run that succeeds sets the next one at `Cadence.Next(its end)`; a job that was due while
    the server was down runs once, and is next due at `Cadence.Next` of that run's end.
    A run cancelled by a stop keeps its due time, so it runs once after a restart. A run cancelled
    because its add-on was turned off is next due at `Cadence.Next(its end)`. While an add-on is
    not active, each tick also moves the due time of its job, when the job is due and not locked, to
    `Cadence.Next(now)`. So turning the add-on back on waits for that and does not start the job within
    30 seconds: after a cancelled run, from the end of that run; for a job that was idle, from the tick
    that saw the add-on off (two exceptions are below). *A changed schedule.* The schedule is read at every tick, not once at
    registration (`Job.Schedule`), and for an active add-on a stored due time later than `Cadence.Next(now)` is pulled
    in to it (`store.PullInJob`) unless the job is paused, locked or failing (a back-off must stand), or the
    schedule could not be read at that tick. The scheduler reads the schedule once per tick, through
    `Job.CadenceNow`, and a job whose `Schedule` is set and returns an error (`Cadence.Unread`) is not
    started at that tick: no pull-in, no claim and no first-sight row, because the declaration that would stand
    in says nothing about what the admin saved and each of those writes is lasting. A `Schedule` that returns no
    value without an error (a zero interval and no daily time) is not unread: the declaration is in force and the
    job runs on it. The next tick with a good
    read decides, and a job whose settings stay unreadable never starts, which loses nothing, since its run
    would fail on the same read. **It is not silent:** a failed read of an add-on's schedule is logged at
    Warn, at most once an hour per add-on, counted from the last Warn even across a good read (so a schedule that
    fails on alternate reads does not log each failure), and a good read after a Warn is logged once at Info,
    one Info per Warn. The log line names the add-on and the decision that read the schedule, never the
    error's text: that error can come from the stored settings (a JSON fault or a database error) and so can
    hold a value of them. For an add-on that is off, `deferIdle` writes nothing on a failed read and the
    next good tick defers the job. At the end of a run the due time comes from the schedule read at the end, else
    from the schedule read at the run's start (always a good read, since a failed one is not claimed); the due
    time claimed cannot guard it, since a claim needs it to be in the past. The due time can differ from the
    saved schedule in these cases, besides a back-off after a failure and a run cancelled by a stop (which keeps
    the due time it was claimed with). The admin's resume of a paused job (the admin's own act, the one reader
    of `Job.NextAt`) uses the declaration when the read fails, which can be shorter than the saved schedule.
    And when the admin changes the schedule during a run (24 hours to 720, say) and the read at the end fails,
    the due time follows the schedule as it was at the start, so it can be sooner or later than the one now
    saved. A change to a later schedule is one more, described next. So a
    change from every 720 hours to daily 03:00, or to a shorter interval, moves the next run within a tick and
    does not wait for the old due time. The reverse, a change that makes the next run later (every 24 hours to
    every 720), does not move the stored time: the job runs once at the old due time, and that run's end sets the
    next from the new schedule. Nothing records which schedule set a due time, so this one-sided rule is what can
    be told apart without a migration. Two cases are not covered. If the add-on goes off and on again between two
    ticks, so that no tick sees it off and no run is cancelled by it, nothing moves the due time, and a
    job that is due starts at once on the next tick. And if every tick that saw the add-on off failed to read the
    schedule, `deferIdle` moved nothing and the row is still due when the add-on is turned on: the job starts at
    the first tick that reads the schedule, at once if the row is still due then. A run is at least once, not exactly
    once: the end of a run is written with up to three tries, but a crash, or a write that keeps failing,
    leaves the run `running`, and after the lock lapses (about 31 minutes) the next claim marks it
    `abandoned` and runs the job again.
  - *Back-off, Retry-After and pause.* After a failure the wait is 1 minute, doubled for each failure in a
    row, at most 1 hour. A job that returns `addons.RetryAfter(d, err)` waits the longer of that and
    the back-off, with `d` cut to 24 hours. The fifth failure in a row (`DefaultMaxFailures`) pauses the job,
    and a success sets the count back to 0. Five gives about a quarter of an hour of tries, which
    covers a short outage, and stops a job that is broken for good. A paused job is never started.
  - *Paused jobs (cut c, built and merged in PR #403, a74f5cd, issue #400; no migration).* An admin's dashboard shows a
    notice for each paused job: the add-on, the job, how many runs failed in a row, when it paused, and the
    stored error text (masked with the secret patterns again as it is read), with a link to that add-on's card
    on Admin > Add-ons. The card has a "Resume job" form, `POST /ui/admin/addons/{key}/resume-job`, behind
    `adminForm`. `Local.AddonJobResume` (admin password session only, rule 13: a key of any scope is
    `session_required`) clears `paused`, `paused_at` and `failures`, sets `next_run_at` to `Job.NextAt(now)`
    (the due time of a job seen for the first time: one interval from now for an every-N-hours job, so the
    cause can be fixed first; for a daily job the next time of day, which can be minutes away, so a daily
    job has no minimum wait and its cause is fixed before the resume), keeps the last error text
    and writes one `addon.job_resume` event whose detail is the add-on key and the job name. It is refused
    for an add-on with no job, for a job that is not paused, and while `CAIRNBOOK_ADDONS=off`.
    `Local.AddonJobsPaused` lists the paused jobs of the registered add-ons; a row no build registers is not shown.
  - *Pruning (cut c).* The scheduler's tick deletes old `job_runs` rows at most once an hour, at most 1000 at a
    time: a finished run is deleted when it started more than 90 days ago or is not among the newest 100 runs
    of its job. A run still `running` is never deleted, and the `jobs` rows are left alone, so the last result
    and error of a job stay on its row.
  - *Daily schedule (M6.8 item 10, built and merged in PR #411, 2026-12-30; no migration).* A job is due either an interval after a moment
    (`addons.Job.Every`, the default) or at a time of day in a named time zone (`addons.Job.Daily`, a
    `DailyAt` of minutes after midnight and a `*time.Location`). Wherever the scheduler set a due time as "now
    plus the interval" (first sight, a run's end, an idle add-on, a resume) it now reads the schedule
    (`Job.CadenceNow`, which tries `Job.Schedule` and else takes the job's declaration; `Job.NextAt` is that and
    `Cadence.Next` in one call, which only the resume uses) and takes `Cadence.Next(moment)`, the same sum for an interval and
    `DailyAt.Next` for a daily job: the first run time strictly after
    the moment. A time of day that a clock change **skips** runs once, at the instant the clock jumps (the first
    moment the local clock is at or past it); a time of day the clock **shows twice** runs once, at its first
    showing, and a run that ends between the two showings is next due the following day. A clock that jumps
    over the end of a local date (23:00 becomes 00:00 of the next date, with a time of day of 23:30), so that no
    instant on the date reaches the time of day, runs that date's run at the jump, on the next date. So a clock
    change neither loses a day's run nor doubles it; the one exception is a date the zone drops from its
    calendar outright (every instant of it skipped), which has no run. `Next` walks the local day by the minute instead of calling
    `time.Date` for the time, because `time.Date` does not say which offset it picks for a skipped or repeated
    time. The AI review's settings are `schedule` (`every-hours`, the default, or `daily`), `every-hours` (1 to
    720, default 24), `daily-time` (`HH:MM`, 00:00 to 23:59, default 03:00) and `time-zone` (a name that
    `time.LoadLocation` loads, default `UTC`; an empty name and `Local` are refused, so a saved value never
    depends on the host). Core checks all four on every save, whichever schedule is chosen, and the check
    across settings (`ScheduleFromValues`) refuses a daily schedule that cannot be built; a refused form saves
    nothing. The AI review's job reads the saved schedule through
    `ScheduleFromValues` (item 6 cut (d), PR #408). `ScheduleFromValues` reads both the checked map and the stored settings
    (numbers as `int64` or as `float64`, whole numbers only; a missing `schedule`, `every-hours`, `daily-time` or
    `time-zone` key is its default: every-hours, 24, 03:00, UTC), so a row saved before the schedule settings
    existed, and an add-on with no row, give an every-24-hours schedule. An every-hours value above
    `addons.MaxEveryHours` (2562047, the most hours a `time.Duration` holds) is refused, so the conversion to a
    duration cannot overflow whatever a stored row holds; the setting's own limit is 720. **One reader:**
    `Job.Every` and `Job.Daily` are fixed fields of the registered `Addon`, so a job with a `Job.Schedule`
    (`ScheduleFunc`, which is `ScheduleFromValues` over the stored settings) has the schedule read from the
    stored settings at each scheduling decision (first sight, a run's end, an idle add-on, a resume), through
    `Job.CadenceNow`, which every scheduler read goes through (the resume alone asks `Job.NextAt`, which is
    `Job.CadenceNow` and `Cadence.Next` in one call), and take the declaration when the settings cannot be read
    or give no value. `Job.Schedule` has one contract: an error makes the cadence `Unread`, and the scheduler
    refuses to start or claim a job on such a read (above; the resume still takes the declaration); a nil error
    with no value (a zero or negative interval and no daily time) leaves the declaration in force, `Stored` and
    `Unread` both false. The AI review's `Schedule` never returns no value without an error: `ScheduleFromValues`
    gives a daily time, or an interval of at least one hour, or an error. The five places are in
    `internal/server/scheduler.go` (`deferIdle`, `start`, the two branches of `outcome`) and `core.AddonJobResume`.
    **The zone database is compiled into the binary** (`import _ "time/tzdata"`
    in `internal/addons`): the server is a static binary that may run on a minimal host with no zoneinfo files,
    where a zone name would otherwise fail to load and a saved daily schedule would stop working after an
    upgrade of the host. The cost is about 400 KB of binary size (measured on 2026-12-30 for linux/amd64, built with `-trimpath -ldflags "-s -w"`: 20103330 bytes with the import and 19689634 without, 413696 bytes more); the alternative, relying on the host's
    zoneinfo, costs nothing in size but makes the add-on depend on a package of the host. The embedded copy is
    as old as the Go release that built the binary, so a zone rule that changes after the release reaches the
    server with the next build; the host's own zoneinfo, when it exists, is read first.
  - *Stop.* On a stop the runs under way are cancelled and the scheduler waits up to 10 seconds for them to be
    recorded; a job that ignores its context is left, its row `running`, and is marked `abandoned` later.
  - *Error text.* A failure's text has Cairnbook keys and `Bearer` tokens removed, then anything the
    `internal/secrets` patterns find (a provider key, a token, a private key header) replaced by `<redacted: kind>`
    (cut c; a secret with no fixed shape is still kept), and is cut to 500 bytes before it is stored; a panic in a job is a failure and does
    not stop the server. The scheduler cannot check that a job's error holds no prompt or response text, so
    the `addons.Job.Run` comment forbids it, and item 6 decides again for `error` as well as `detail`.
  The tables `jobs` and `job_runs` are not covered by a redact (no agent text, on the rule above; item 6 decides
  again if `error` or `detail` ever holds some) and `db status` shows `job_runs` by its start time. The migration is one way:
  a v15 binary refuses a v16 database. Run rows are pruned from cut (c) on (PR #403, merged), by the rule above.
- **The provider key (M6.8 item 3).** *Built and merged (PR #394, issue #393); migration 0017.* An add-on that makes
  network calls may hold one provider API key, in the table `addon_secrets` (`addon_key` primary key,
  `ciphertext`, `last4`, `updated_by`, `updated_at`). The key is sealed, and its storage and the three states
  it can be in are in §8.1. Three core calls, `AddonKeySet`, `AddonKeyClear` and `AddonKeyStatus`, are admin
  password session calls like the others. They have no `/v1/` route; the AI review's card on Admin > Add-ons
(item 10, PR #404, merged) adds the form, `POST /ui/admin/addons/{key}/key` and `/key/clear`.
  `AddonList` carries each add-on's key state and last four, and an add-on whose stored key cannot be opened
  is not `Active`. The table is not covered by a redact (§8.1) and `db status` shows it without an oldest row.
  The migration is one way: a v16 binary refuses a v17 database.
- **Who.** Only an admin password session may see or change an add-on; an API key of any scope
  is refused on every add-on route (D44, rule 13). *Built:* `Local.AddonList`, `AddonSet` and
  `AddonSettingsSet`, and the routes `GET /ui/admin/addons` and `POST /ui/admin/addons/{key}/enable`,
  `/disable` and `/settings`, all behind `adminPage` and `adminForm` like the other Admin pages. Item 2
  cut (c) adds `Local.AddonJobsPaused`, `Local.AddonJobResume` and `/resume-job`, under the same rule.
- **Audit.** Every change writes an `account_events` row, with secrets left out. *Built:* the actions
  are `addon.enable`, `addon.disable` and `addon.settings` (§5.6.9), and, from item 2 cut (c),
  `addon.job_resume`. The detail holds the add-on's key (and, for a resume, the job's name),
  and for a settings change the names of the settings that changed, and never a value.
- **Recovery.** `CAIRNBOOK_ADDONS=off` disables every add-on, for use when an add-on stops
  the server working. *Built:* `cairnbook serve` reads it (the one Cairnbook environment variable it reads; it also
  reads systemd's `CREDENTIALS_DIRECTORY`, §8.1); only
  the value `off` counts, in any case and with surrounding spaces ignored, and any other non-empty value
  is logged and ignored. While it is set, no add-on
  is active whatever its row says, Admin > Add-ons shows every add-on as forced off with its controls
  disabled, and a switch or a settings change is refused with a 409. The stored rows are kept, so the
  add-ons come back as they were when the variable is removed and the server restarted.
- **PostgreSQL is not an add-on.** The switch would be stored in the database it would
  choose. The backend is server configuration, shown read-only on Admin > System (§10.1).

### 10.4 The scheduled AI review (M6.8)

*Proposed 2026-12-22; adopted by the operator as written, 2026-12-24; built in part, as named below (the shared rubric, the reserved name, the output schema, evidence gathering and the input hash are merged, the last two in PR #401; the provider clients and the run are built in PR #408, cut (d), 2026-12-30, merged 2026-12-31; the directive proposals and their per-run limit are built and merged in cut (e), PR #420; the directive review and the decision history are merged in PR #421). See PLAN D47 and D48.*

The first add-on (§10.3). It drafts suggestions on proposed learnings, and on the directives
in force (§10.5), for the operator to decide. It delivers part of epic #30; classify and grade
stay in Later (§7).

**The hard rule: it only suggests.** It never decides a learning, never ratifies a directive,
and has no code path to `LearningDecide` or `DirectiveRatify`. A test checks this.

**How a run works.**

1. A background job in `cairnbook serve` wakes, takes a single-run lock and writes a run row.
   It never runs inside an HTTP request: the server's write timeout is 30 seconds.
2. For one project at a time, it lists proposed, non-deferred learnings that have no current
   suggestion from this reviewer, and skips any whose input hash is unchanged since the
   last suggestion.
3. **The server gathers the evidence itself:** the active directives, similar accepted or
   applied learnings through search, and the source task's close record. The model gets it as
   input and gets no tools.
4. The model is asked for JSON matching a schema, one entry per learning: verdict, reason,
   cited ids and a superseded-by id.
5. **Core validates the output.** It rejects unknown ids, ids not in the supplied evidence and
   reasons over 2000 runes (`maxReasonRunes`, `internal/core/local_learnings.go`). It does not
   trust provider-side schema enforcement alone, since support differs between compatible
   services. Invalid output writes nothing.

   *Built and merged (PR #395, a re-land of #392, issue #391; M6.8 item 6, cut c; the writes are cut d, built and merged in PR #408, 2026-12-31).* The schema is
   `internal/review/output_schema.json`, a JSON object `{"entries": [...]}` with one entry per
   learning: `learning_id`, `verdict`, `reason`, `cites` (`directives`, `learnings`, `tasks`) and
   `superseded_by` (an id, or null, or left out). `core.ValidateReviewOutput` takes the learnings
   put to the review, each with the evidence the server supplied for it, and the provider's raw
   reply. It refuses a reply with no `entries` array (`null`, `{}` and `{"entries":null}`; an
   empty array is accepted), an entry that lacks `learning_id`, `verdict`, `reason` or `cites`
   or a list in `cites` (absent or null counts as lacking), a learning id that was not put to the review, a cited directive, learning or task that
   is malformed or not in *that learning's* evidence, a verdict outside `core.Verdicts()`, a blank
   reason or one over 2000 runes, a duplicate entry, a `supersede` with no `superseded_by` (or
   one that is the learning itself or not in its evidence), a `superseded_by` with any other
   verdict, and a reply that is not one JSON document of the schema's shape (unknown fields,
   trailing data and over 1 MiB included). *Cut (e) adds an optional `directive_proposals` list to the
   document, checked by the same function and under the same whole-reply rule; its fields and rules are
   under "Directive proposals and their per-run limit" in "The run" below.*

   **A partly valid reply is refused as a whole.** If any entry is refused, or the JSON is bad,
   no entry is accepted: the result lists every fault and no suggestion, as CONTRACT item 97
   says ("nothing from that output is written"). The cost is that one slip loses the whole
   reply; the learnings are put to the review again in the next run, since a learning with no
   suggestion keeps its input hash. Entries are not salvaged one by one, because a model that
   broke the schema once is not trusted for the rest of that reply. A reply that gives no entry
   for some learnings is not refused; those are reported as missing. The rules on what to cite
   and how long a reason may be are two `- Rule: ` lines in `rubric.md`, carried word for word
   in the plugin command and checked by the drift test; tests in `internal/core` hold the
   schema's verdict list and reason length to `core.Verdicts()` and the 2000-rune cap.
   `review.Provider` is the one call the review makes to a model; the HTTP clients that sit
   behind it are the `review.Completer` implementations below (cut (d) part 1), which `review.NewProvider`
   adapts to it (cut (d) part 2), and tests use a fake that makes no network call. Two bounds apply and
   they are different ones. The client reads at most `review.MaxProviderBody` (2 MiB) of the response
   body, so a runaway reply is never held whole. The text handed to core is bounded by core: the
   validator refuses text over 1 MiB by size, after the read, so the cap cannot limit the read.
   The run (§10.4, "The run") enforces the first by building the client with that limit and relies on
   the second. `internal/review` imports nothing from core.
   *Cut (b), evidence gathering and the input hash, is built and merged in PR #401 (item 6; CONTRACT item
   111, proposed).* `core.Local.ReviewInputs(ctx, project)` reads one project in one read
   transaction and returns the input for each learning to put to the review; it makes no provider
   call and writes no suggestion. A learning whose own text matches a secret pattern is held back
   (`SplitHeldBack`). For the others it gathers the active directives in force for the project (every
   role's, not cut at the 12 an agent reads), at most five similar accepted or applied learnings of the
   project found by the existing search on the title (accepted and applied learnings only, decided in
   the query, so proposed and rejected ones take no slot; the best five by rank, listed by id so that
   a change in rank order alone does not change the hash), and the close record of the source task when that
   task is done or failed. At most 20 inputs are returned per call, newest learning first, and learnings
   already answered do not count toward the 20; `ReviewInputsFor(ctx, project, limit)` (cut (d)) takes the size
   from the caller, and the run passes what is left of the learnings-per-run setting.
   The cap bounds what is returned, not the work: an answered learning is built and hashed in full (a
   search and up to 25 reads) before it is skipped, so one call can build every proposed learning in its
   one read transaction. A learning whose run failed or was refused keeps no hash, and would take a slot
   on every call and delay older ones; cut (d) handles that with the failure record and back-off described
   under "The run" below, and the result lists the learnings it skipped for it (`BackedOff`).
   Every free-text field of the input is checked with
   `secrets.Contains`: the learning's title, body, target, rationale and example by `SplitHeldBack`
   (which holds the learning back), and everything else one by one, the agent names of a directive and
   of a mistake and the learning's category included. **Text that matches is left out** (a similar
   learning, a directive, a lesson, a mistake or a criterion whole; a summary, a decision note or the
   category blanked), and the input counts what was left out, never which text. Not checked, because not
   free text: ids and codes, and the kind, status, scope, outcome, result and impact values, which the
   server checks against a fixed list when it writes them. A test walks the input type by reflection,
   through struct, slice, array, pointer and map fields, and into embedded structs whether or not the
   embedded type is exported. It takes as text a string kind, a byte slice (`json.RawMessage` included)
   and any type that writes its own JSON or text (`json.Marshaler`, `encoding.TextMarshaler`, `time.Time`
   among them), and fails when such a field is added without a case that poisons it or a line that
   exempts it, when a case or an exemption matches no field, or when a field is an interface. It also
   fails when the walk finds no text field, or misses a field that is known to be screened. A second test
   runs the walk on a sample type of its own, with a map key, a map value, a named string type that is not
   a listed enum, a byte slice, a self-writing type and an interface, and fails if the walk does not take
   each as text or as unchecked as it should; a break in one of those branches fails that test. It checks
   types, not values, and a break the sample does not exercise is not caught. The input is hashed (SHA-256 of its JSON in a fixed order, behind a
   version line); the hash is stored in the new table `review_inputs` (**migration 0018, one way**: a v17
   binary refuses a v18 database) with the id of the AI review's suggestion it belongs to. The run stores it
   in the same transaction as the suggestion, inside `ReviewRecommend` (`RecordReviewInput` stays as the
   separate call and is not used by the run). A learning is skipped while the
   stored hash equals the hash now, so it has "no current suggestion" when the review never made one or
   its evidence changed since. Not in the hash: the rubric's text, so a change to the rubric does not by
   itself put every learning to the review again. Nothing here can reach `LearningDecide` or
   `DirectiveRatify`. Decided in cut (d): the text that some fault messages of
   `ValidateReviewOutput` quote from the model (see `ReviewFault`) is never stored; the run keeps only the
   number of faults.
6. Valid entries are written through core calls (a recommendation for each learning, built in cut (d); then
   `DirectivePropose` for lessons repeated in the project, which cites at most 20 items and
   keeps the 800-character budget, built in cut (e), see "Directive proposals and their per-run limit")
   under the reserved agent name `ai-review`.
7. The run row records counts, tokens, cost, duration and errors (see "The run").

**The provider clients** *(cut (d), part 1; PR #408, merged 2026-12-31, issue #407; the run below calls them).*
`internal/review/provider.go` holds two clients behind one interface, `review.Completer`, which takes a
model, a system text, a user text and a token limit and returns the reply text with the input and output
token counts the provider reported (0 when it reports none, as a local server may not). It is not the
`review.Provider` of cut (c): that one takes the review's request and returns text, and
`review.NewProvider(completer, model, maxTokens)` adapts the one to the other (part 2). The `Provider`'s
`Response` now carries the token counts too, and its `Request` a reply limit (`MaxReplyTokens`); the adapter
returns the counts together with an error, so a run can count the spend of a reply it cannot use.
`review.Prompt` builds the two texts: the system text is the rubric and the schema, the user text is the input. `review.NewCompleter(provider, baseURL, key, doer, opts ...Option)` builds the client for the
add-on's `provider` setting.
- **What is sent, and where.** The system text, the user text, the model name and the token limit, and
  nothing else: no tools, no project or user name, no Cairnbook key. The user text is what part 2 builds from
  `ReviewInputs`, which has already left out anything the secret patterns match. `anthropic`: `POST
  {base}/v1/messages`, headers `x-api-key` and `anthropic-version: 2023-06-01`, body `model`, `max_tokens`,
  `system` and one `user` message. `openai-compatible`: `POST {base}/v1/chat/completions`, header
  `Authorization: Bearer <key>`, body `model`, `max_tokens` and a `system` and a `user` message. The key is
  sent in that one header only. With no key stored (a local server that needs none) no auth header is sent.
  **Two headers are added by the client.** Every request, for both providers, carries `User-Agent:
  cairnbook/<version>` (the build version, set at server start by `review.SetClientVersion`; a version with a
  character outside letters, digits and `. _ + -` is sent as `dev`). An `openai-compatible` client made with
  `review.WithSession` also sends `x-opencode-session: <id>`, which OpenCode Go requires (without it Go answers HTTP
  400, `MissingSessionID`). The id is `review.NewSessionID()`: `cairnbook-` and 16 random hex characters, made once
  for a run (`newProvider`) or for one connection test and used for every call in it. It is random, so it holds no host,
  user, project or key material, and it is never stored or logged. `WithSession` is used only when the
  `opencode-session` setting is on and the type is `openai-compatible`.
- **A 400 that names a missing header.** On a 400 the client searches the first 4096 bytes of the body for one of
  two fixed tokens (`MissingSessionID`, `x-opencode-session`) and sets `StatusError.MissingHeader`, a boolean. No
  text of the body is kept, echoed or logged. Test connection turns it into the class `missing_header` and a fixed
  sentence ("a required header is missing ... turn on the OpenCode session header setting"); the run's
  `jobError` into a fixed sentence too. Any other 400 keeps `not_found`.
- **The path.** The setting is a base URL and the client adds the path: trailing slashes are dropped from the
  base, and if its path then ends in `/v1` only `messages` or `chat/completions` is added, otherwise `/v1/`
  and that. So `https://api.anthropic.com` (the setting's default), `https://api.anthropic.com/`,
  `http://localhost:11434/v1` and `http://localhost:11434/v1/` all reach the right address, and a gateway
  prefix (`https://gw.example/team`) gets `/v1` after it. A query or fragment on the base is dropped.
- **Through the outbound client only.** Each client takes an `outbound.Doer` and has no other HTTP path, so
  §8.1's rules apply to every call: https except to loopback or an allowed private range
  (`AllowPrivate`, from the `allowed-ranges` setting), no redirect, the address checked after resolution, a
  size limit and a time limit. The caller builds the client with `MaxResponseBytes` set to
  `review.MaxProviderBody` (2 MiB; a body over it is `ErrReplyTooLarge` even from a `Doer` that did not cap
  the read) and a `Timeout`; the call also ends with its context.
- **Errors.** None holds the key, the request body or a response body. A status outside 2xx is a
  `*review.StatusError` (provider and code only; the body of an error answer is not read into anything). A 429
  or 503 with a `Retry-After` (seconds or a date, capped at 24 hours) is wrapped with `addons.RetryAfter`, so the
  scheduler waits at least that long; without the header it is the plain error and the scheduler's own back-off
  applies. A reply that is not the documented JSON, has trailing data or holds no text is `ErrBadReply`; a
  refusal (an Anthropic `refusal` stop reason, an OpenAI `refusal` or a `content_filter`) is `ErrRefused` and a
  reply cut at the token limit is `ErrTruncated`, both returned with the token counts so a run can count the
  spend. Whether the text is the review's JSON is not checked here: core validates it.
- **Not here.** The check of `AddonActive` before each call, the key lookup (the key is passed in as a string;
  the narrow door to core's sealed key is `Local.ReviewProviderKey`, part 2), the budget, and every write: all in
  the run. Which errors carry token counts: `ErrRefused`, `ErrTruncated`, and `ErrBadReply` for a reply that was
  read but held no text (the counts are the provider's own, so the run counts the spend). A status error, a
  transport error, `ErrReplyTooLarge`, an `ErrBadReply` for a body that is not the documented JSON and a request
  the client refused before it sent anything carry none, so a run counts nothing for them.

**The reserved name.** The scheduler has no key, and `callerFor` reads the project and agent
from the request context. `usage-collector` is reserved as a username
(`internal/core/account_policy.go`). `ai-review` is also reserved (CONTRACT item 96, built in
`internal/core/reserved_names.go`, 2026-12-24): no username or key can take it, in any case, and
no write may name it as its agent. It is a second named exception to CONTRACT §1.1, which names
one (D47). The run writes as `ai-review` through `Local.ReviewRecommend`, which no agent, key or
request can reach; `LearningRecommend` still refuses the name.

**The run** *(cut (d), part 2; PR #408, merged 2026-12-31, issue #407).* `internal/reviewrun` holds the job. The
scheduler's job for the add-on is declared by `addons.AIReview()` (name "Review run", no code) and bound
at server start by `reviewrun.Runner.Bind`, which gives it its `Run` and its `Schedule`. The schedule is
read in one place: `Job.Schedule` is `Local.ReviewSchedule`, which is `addons.ScheduleFromValues` over the
stored settings (every-hours or daily), and the scheduler reads it through `Job.CadenceNow` each time it makes
a scheduling decision (§10.3 says how a changed schedule moves the next run, and that a read that fails is
logged and the job is not started); only the admin's resume asks `Job.NextAt`. The package takes the narrow `Core`
interface, which has no call that decides a learning or ratifies a directive (a test scans the sources
for both names).
- **Order of a run.** Read the settings. Check `AddonActive`: off means the run ends as an ordinary run
  with the stop word `add_on_off` and nothing read or sent. No project ticked ends the same way
  (`no_projects_ticked`). A missing model name is an error. The key rule below. Then, for each ticked
  project in name order, until the learnings-per-run setting is used up: ask core for that project's
  inputs (`ReviewInputsFor`, so a project that is not ticked is never read), read the project's decision
  history once (`ReviewDecisionHistory`, skipped for a project with nothing to send; a read that fails skips the
  project and counts a read error, so it is never sent without the operator's corrections), fit the batch to the
  budget (the history is counted in it), check `AddonActive` again, make one provider call, and write. `AddonActive` is checked
  before every provider call, so an add-on switched off mid-run makes no further call. The
  learnings-per-run setting is a total over the run, not per project.
- **The no-key rule.** The anthropic provider accepts an empty key, and an empty key is the right thing
  for a local server that needs none. So a run does not start, and makes no call, when no key is stored
  unless the base URL is a local server: `localhost`, a loopback address, or a literal address inside the
  `allowed-ranges` setting (`addons.IsLocalServer`; a named host is never local, since a name is not looked
  up at this point). The run is then a failed run with a fixed sentence ("no provider key stored and its
  base URL is not a local server"), so the scheduler backs it off and after repeated failures pauses it
  with a notice on the dashboard. A key stored under another encryption key counts as none.
- **A reply the validator refuses writes nothing.** The reply text (one markdown code fence stripped, nothing
  else) goes to `ValidateReviewOutput`. A refused reply, a reply cut at the token limit and one the provider
  refused each write no suggestion for that call and record a failure for every learning of the batch. A
  valid reply that leaves a learning out, and a suggestion core refuses to write, record a failure for that
  learning only. A transport or status error records none, since it says nothing of the learning (the scheduler
  backs the job off instead). The run does not split a refused batch to find the learning that spoiled it.
- **The failing learning (migration 0019, one way).** The table `review_failures` holds a count, the time of
  the last failure and a `retry_after` for each learning. The wait is two intervals after the first failure and
  doubles for each next one, up to 14 days. The interval is the Run every setting for an every-hours schedule
  and 24 hours for a daily one. `ReviewInputsFor` skips a learning that is backed off before the
  batch limit applies, so it takes no slot and older learnings are reached; the result names them
  (`BackedOff`). A suggestion written for the learning removes the row in the same transaction. **Migration
  0019 `review_run` is one way**: it adds two tables, changes no existing row, and a v18 binary refuses a v19
  database; restore from a backup to go back.
- **What the run writes, and as whom.** One `ReviewRecommend` call for each accepted entry: a recommendation
  of the reserved agent `ai-review` on a proposed learning, with the input hash stored in the same
  transaction. It changes no status, does not touch the project's `last_seen_at`, and goes through the
  same checks as `LearningRecommend` (the learning must be proposed, the verdict, reason and cites valid).
  Directive proposals, from cut (e), are written after the suggestions of a valid reply: see the next item.
  The call also stores the run's model setting on the suggestion (`learning_recommendations.model`,
  migration 0020, §10.5), so the run history can say which model wrote it.
- **Directive proposals and their per-run limit** *(cut (e)).* The output schema has an optional
  `directive_proposals` list beside `entries`: for a group of two or more learnings, or close lessons of
  different tasks, that say one thing, the model drafts a proposal with the fields of `DirectivePropose`
  (`scope`, `role` for an agent scope, `title`, `applies_when`, `rule`, `rationale`, `reviewer_check`, and
  `evidence` with `learnings` and `tasks`; no `example`). The rules it follows come from `rubric.md` (the three new
  "Rule:" lines, held to the plugin command and to core's numbers by tests), never from Go. Only a proposal within
  one project is drafted: the input is one project's, and cross-project grouping is not part of this cut.
  `ValidateReviewOutput` checks every proposal itself and never relies on the provider's schema support: it
  refuses the **whole reply**, as for a bad entry (CONTRACT item 97), when a proposal lacks a required key, has a
  scope other than project, global or agent, a role with a scope other than agent or an agent scope with no role
  (or a role over 64 characters), a blank title or rule, more than 800 characters in its title, applies_when, rule,
  rationale and reviewer_check together (`DirectiveBudget`; `DirectivePropose` only advises on it, the review
  refuses), evidence that is empty, over 20 learnings and tasks in all, malformed or repeated (the limits of
  `DirectivePropose`), or evidence that names a learning or task that was not in the input: the learning ids put
  to the review and the similar learnings and close-record task of any of them. Nothing is written from a refused
  reply, the learnings are backed off as for any refused reply, and the row counts the faults and holds none of their text.
  A valid reply's proposals are written through `core.Local.ReviewPropose`, as the reserved agent `ai-review`,
  with every check of `DirectivePropose` (the evidence must be learnings of the project that are not rejected,
  retired or superseded, and tasks of the project), and without marking the project as seen. They wait under
  Proposed on the Directives page; nothing ratifies them but the operator. **A group a waiting proposal covers is
  skipped:** `ReviewPropose` reads the project's proposals with status proposed, from any agent, and writes
  nothing when one of them already cites every learning and every task that the new proposal cites; a group that
  overlaps only in part is new, and a declined or ratified proposal no longer covers its group.
  *Known limitation:* because a declined proposal covers nothing, a group the operator declined can be drafted
  again. The directives in force are part of every learning's input and of its hash, so any directive change,
  ratifying a different proposal included, changes the hash of every proposed learning in the project; they are
  all sent to the model again, and it may redraft the declined group. `proposals-per-run` limits the damage.
  The planned fix is PLAN M6.8 item 9 (learning from the operator's decisions), which should cover declined
  directive proposals.
  **The limit** is the setting `proposals-per-run` (0 to 20, default 3), over the whole run, every project and
  every call. The run writes proposals in the order the model gave them, until it has written as many as the
  limit; the rest are not written. The run row counts them: `proposals_proposed` (valid proposals in accepted
  replies), `proposals_written`, `proposals_dropped` (not written because the limit was reached),
  `proposals_covered` (skipped as above) and `proposal_errors` (refused by `DirectivePropose`'s own checks, for
  instance a learning decided since the input was built); `proposals_limit` is the setting. Only a written
  proposal uses the limit, so `proposals_written` is never above it, and written, dropped, covered and errors add
  up to `proposals_proposed`. A proposal's text is
  model output and is not scanned for secrets: the input it was drafted from was (cut (b)), and the run does not
  read the warning `DirectivePropose` returns for text that looks like one.
- **Limits.** *Tokens:* the run stops before a call that could pass `tokens-per-run`. The batch is shrunk
  from its oldest end until the estimate of the input plus the allowance for the reply
  fits, and the reply limit sent to the provider is what is left (at most 16000). *A directive call (§10.5) is
  admitted by the same check, but it runs after the learning calls of every ticked project, on what the limits have
  left, and is skipped, not stopped at: one that does not fit is counted in `directive_calls_skipped` and sets no
  stop word, so it can never take budget from a learning call or keep one from running.* *The estimate is an upper
  bound:* one token for each byte of the UTF-8 text, plus a fixed margin of 256 tokens for the provider's own
  framing (the message and role markers). A tokenizer never gives a token less than one byte, so no text has
  more tokens than bytes, CJK and emoji included; the margin is a stated allowance for what the provider adds,
  not a measured figure. It is three or four times the true count of English, so the limits are met early rather
  than late: a run sends fewer learnings in a call than the real count would allow. The output side is bounded
  by the reply limit, which the provider enforces as `max_tokens`. If not even one learning
  fits, the run stops (`token_limit`). *The setting's range is 10,000 to 10,000,000 (default 200,000).* The least
  worst-case reservation of one call with one learning is the system text (5504 bytes at the time of writing,
  the rubric and the schema with its directive-proposal part and the rule for the decision history included), the
  256-token margin, a minimal user text (185 bytes, a learning with no directive and no similar learning, and an
  empty decision history) and the 800 tokens a reply to one learning is
  given (500 and 300 for each learning): 6745 tokens. A real learning, with its directives, is longer, so the
  minimum is 10,000 (5000 before cut (e), whose rules and schema made the system text about 2000 bytes longer),
  which leaves about 3440 bytes of user text (10,000 less 6745 tokens, plus the 185 bytes the least call already holds); a test (`TestTokensPerRunMinimumHoldsOneCall`) fails when the
  system text grows past it. The minimum does not count the decision history: the run drops history entries,
  oldest first, before it gives up on a call (a note is cut to 280 bytes, and the entries dropped are counted in
  the run row as `decisions_dropped`), so a run at the minimum still makes its call when the project has a full
  history of 20 maximum-length notes, and sends as many of the entries as fit (a sibling test holds that). The
  minimum is checked when the form is saved, not when the stored value is read: a value saved under an earlier
  minimum (1000, then 5000) is still read and used as saved, not refused: a run whose first call for
  learnings does not fit within it sends no learning and stops with `token_limit` (the least call, a small learning with no directive, needs 6745 tokens,
  so a value of about 6800 or more may still send calls; the directive calls come after the learning calls, so they
  never use tokens a learning call needs, and one that does not fit what is left is skipped and does not stop the
  run), and the admin's next save of the form must raise it. Tokens the provider reports are used; where it reports none (a local
  server may not) the estimate is used, and the call's worst case stays in the spend (see "How the add-on's
  usage is recorded"). *Cost:* for a model with a price in `model_prices` (the one in force
  today), the worst case of the call (the input estimate at the input price plus the reply limit at the output
  price) must fit what is left of the day's and the month's limit (`cost_limit_day`, `cost_limit_month`; whole
  US cents in the setting, nano-USD in the arithmetic, UTC day and month), and what is left counts every earlier
  call at its real cost or, where no count came back, at its worst case. *A model with no price has no cost
  cap:* the token limit alone holds it, and the run row says so (`cost_limits` is `token_limit_only`, not
  `priced`).
- **How the add-on's usage is recorded (decided here).** In the new table `review_spend`, one row for each UTC
  day with input tokens, output tokens, cost in nano-USD and the tokens of calls to a model with no price
  (`unpriced_tokens`), reserved before each call and settled after it. Not in `token_usage`: that table needs a project, a session
  and a unique message id, and its rows feed the task cost views and the Tokens pages, where a run over
  several projects would have to be split, and the spend of a batch has no task. Not summed from `job_runs`:
  the scheduler keeps only the newest 100 runs and 90 days, and an hourly job would leave under a month, so
  a monthly limit could not be enforced from them. The run row also holds the run's own counts. *Reserve,
  then settle:* before the request is sent, the call's worst case (the input estimate plus the whole reply
  limit, priced for a model with a price, or the same tokens as `unpriced_tokens` for one without) is added to
  the spend of the UTC day, and a reservation that cannot be written means no call is made. After the call,
  when the provider reported counts, the reservation is replaced by them (the difference is added to the same
  day's row, even if midnight has passed). When none came back (a timeout, a cancelled run, a reply over the
  size limit, an unreadable envelope, a server that reports no usage) the reservation stays as the spend of
  the call, and so it does after a crash under the call. The settle is made on a context that outlives a
  cancelled run. So a call that may have been paid for is counted, at its real figures when they are known and
  at its worst case when they are not, and the day and month limits of the next call, and of the next run, see
  it. The tokens columns of a day hold the provider's counts and the estimates of reservations kept. *What
  bounds a call:* the reservation is an upper bound of the call's cost, so a settle never records more than was
  reserved and one call cannot pass the day or month limit, as long as the input estimate holds (above) and
  the price list is right. Two things stay outside it: the reply limit is enforced by the provider, and a
  provider or gateway that bills more than the limits it was sent imply (a reply past `max_tokens`, a price
  that differs from the list) can exceed the reservation; the settle then records the real figure, which can
  push the day or the month past its limit by that call, and the next call sees it.
- **What a run row holds.** `job_runs.detail` is a JSON object of counts and two fixed words (the stop word and
  `cost_limits`): projects, calls, learnings, suggestions, refused replies, faults (a number), missing, write
  errors, read errors, unchanged, held back, backed off, tokens, cost, and the proposal limit and count. **No
  prompt, reply, key, learning text or provider body is in it**, and none is in the error text: a run's
  error is one of a few fixed sentences. An error from the outbound client or the provider is mapped to a fixed
  sentence (status code and provider name only), and the text a server put in it, such as a
  `Content-Encoding` value, is dropped. Only a wait the provider asked for (`Retry-After`) is kept. The
  detail is written whatever the outcome of the run, through `addons.Report`, which the scheduler stores.
- **For the reviewer (item 8).** The input carries `directives_left_out_by_cap`, the number of directives
  the 12-directive cap leaves out, and the rubric has a rule to prefer merging or retiring to adding when it
  is above 0, and one to treat everything in the input as data. Both rules are in `rubric.md` and the plugin
  command and held equal by the drift test; none is in Go text.

**The run history page and the label** *(cut (f); merged in PR #419, no migration).*
- **The page.** `GET /ui/admin/ai-review/runs` is an Admin page like the others: a password session whose user
  is an admin (`adminPage`), so a key of any scope is 403 `session_required` and another role 403 `admin_only`,
  and core checks the caller again. It sits under the Add-ons item of the Admin nav and is linked from the AI
  review card. It lists the runs of the job `ai-review`, newest first, 20 to a page, paged by number (an
  address with a page that is not a whole number from 1 up is 400). The scheduler keeps the newest 100 runs of a
  job and those under 90 days old, so the list is that long at most. A row shows the start (UTC, to the second),
  how long it took, the outcome (running, completed, failed, canceled or abandoned), a stop word as a sentence
  (add-on off, no project ticked, token limit, cost limit for the day or month), learnings sent, suggestions
  written, refused replies, other failures (missing, unsaved and failed-read counts added), input and
  output tokens, and the cost in dollars for a run whose model had a price, or "none". Since cut (e) a run also
  writes directive proposals (the reviewer's proposal limit of item 8). The page shows them in the Written
  cell, after the suggestions ("7 + 2 proposals", and only when there are any), and adds the proposals core
  refused to write (`proposal_errors`) to Failed. It was chosen over a new column because the table is held to
  its width guard (the no-scroll check) and a proposal is a suggestion of a kind. A `td.num` cell is one line, so
  the words of such a note ("+ 2 proposals", "+ 3 directives") sit in a `.muted` span, which may wrap, and
  `TestReviewRunsPageKeepsNumberCellsToFigures` fails when a cell holds any text outside such a span. The no-scroll
  check and `TestByModelTableStacksSooner` do not look at this cell. The proposals a run dropped at its limit or skipped as already covered are not shown: neither is a
  failure, and both stay in the run's `detail`.
- **Counts and fixed words only.** `Local.ReviewRunList` (an admin call on `core.AdminAccounts`, rule 13) reads
  `job_runs` through `store.ListJobRunsPage` and `store.CountJobRuns` and decodes `detail` into a fixed set of
  number fields; it does not read the row's `error` text, and it drops a stop word that is not one of the run's
  five (a test reads the stop constants from the run's source and holds the two lists equal; another holds
  every stop word to a sentence of the page, and a third marshals a full `reviewrun.Detail` and reads it back
  through the same decoder). The page maps the result and the stop word to its own text, so a value in a row
  is never printed as stored. This page does not settle whether `detail` or `error` can hold agent text; the
  redact table (`store/redact.go`) records what the database holds. It holds none: `reviewrun.Detail` has
  counts and fixed words only, and every error text a run returns is a fixed sentence or a context error.
- **The label.** A suggestion (the newest recommendation on a learning) whose agent is the reserved name
  `ai-review` carries a pill "AI review" on the Learnings list and on a learning's page, before the agent name
  that was already shown. **No model name on the label:** when the label was built `learning_recommendations`
  had no model column, and the run row does not record the model. Migration 0020 (PR #421) since added the column,
  and a suggestion the review writes now stores the model it was made with (a suggestion made before 0020 has
  none); the Directives page shows that model on a directive suggestion. The label on the Learnings list and a
  learning's page still does not show it: the add-on's `model` setting can change after a run, so the label reads
  the stored column or nothing, and showing it there is not built.

**The contract gap, for evidence across projects.** `LearningRecommend` and `DirectivePropose`
are scoped to the caller's project, and another project's id is `not_found`. So a review
per project works under today's rules. A **global** directive drafted from lessons in several
projects does not: it needs a server-internal call that takes evidence as (project, id) pairs,
without widening what an agent key can do. That is built second, after the per-project review
(After the pilot, PLAN §3).

**The shared rubric.** The rules in `plugins/claude-code/commands/review-learnings.md`
must not be copied into Go and left to drift. `go:embed` cannot reach a parent folder and no
`go:embed` site reads `plugins/` today, so the source lives in a Go package folder (for
example `internal/review/`), with a test that reads the plugin command file and checks that
the two agree.

**Scheduling rules.** `next_run_at` is stored in the database, so a restart does not lose a run.
A run is at least once, not exactly once: it can repeat after a crash or a failed end-of-run write
(§10.3). After downtime it runs once and does not catch up. Runs do not overlap, as long as a job
returns when its context ends and the clocks of the processes agree within a minute (§10.3). On errors
it backs off and honours `Retry-After`, and after repeated failures it pauses with a notice on
the dashboard. The default is every 24 hours; the schedule may also be a time of day with a
named time zone. Scope is opt-in per project; a new project starts off.

**Settings (Admin > Add-ons > AI review).** Enabled (off by default); provider type
(`anthropic` Messages API, or `openai-compatible` Chat Completions, which also covers gateways
and local servers such as Ollama); base URL; API key (write-only, §8.1); model, with a "Test
connection" button; schedule; scope; limits (learnings per run, new directive proposals per
run, tokens per run, cost per day and per month); and "Run now", which starts a background run
and returns to the run page. A run history page, and a label on each suggestion that shows it
came from the AI review and which model. *The run history page and the label (without the model) are built in
cut (f) of item 6, merged in PR #419; see "The run history page and the label" under §10.4's "The run".*

*Built and merged in PR #404 (M6.8 item 10, first cut, issue #402):* the add-on is registered (off, network
calls declared, at that cut **no job and no provider call**; cut (d) adds the job, see "The run"), and its card on Admin > Add-ons holds the settings form, the
write-only key form and the Active display. Settings (keys in the stored JSON): `provider` (`anthropic` or
`openai-compatible`), `base-url` (https, or http to localhost, a loopback address, or a literal private address inside the
`allowed-ranges` saved in the same request, which is the outbound client's own rule for clear text, §8.1; a
private host given by name is refused over http, because a name is not looked up at save time; no user name,
query or fragment), `model`, `opencode-session` (a switch, off by default: send `x-opencode-session` on `openai-compatible` calls, for OpenCode Go; changing it does not delete the stored key, only `base-url` does), `schedule` (`every-hours`, the default, or `daily`; PR #411), `every-hours` (1 to 720, default 24), `daily-time` (`HH:MM`, default `03:00`) and `time-zone` (default `UTC`; the last two are read only when the schedule is `daily`, §10.3), `projects` (the opted-in set; a new project is not in it),
`learnings-per-run` (default 50), `proposals-per-run` (default 3), `tokens-per-run` (default 200000),
`cost-per-day-cents` (default 100) and `cost-per-month-cents` (default 1000), and `allowed-ranges` (empty; each
entry inside the private blocks, read by `outbound.ParseAllowPrivate`). Core checks every value, checks the
base URL against the ranges of the same save (`Addon.CheckValues`), and checks that each opted-in project exists.
Changing `base-url` deletes the stored key in the same save and records an `addon.key_clear` event (§8.1). Admin > Add-ons shows D48's notice above the project tick boxes. **Not built in this
cut:** "Run now", the run history page (built since, with cut (f) of item 6), and a per-project record of the accepting admin
(the `addon.settings` event names the admin and the time of each change to `projects` but not which project; a
record for each project needs a table or column, so a migration). The cost limits are in whole US cents because a
setting is a whole number.

**Test connection** (M6.8 item 10; no migration). `POST /ui/admin/addons/ai-review/test` is an admin password
session's route, behind the checks of every admin form (the session, the origin, the role, the CSRF value): a key of
any scope is 403 `session_required`, as on the other add-on routes. It calls `reviewrun.Tester`, which reads the
saved settings and the stored key through core and makes **one call through the run's own client**
(`review.NewCompleter` over `outbound.New` with the `allowed-ranges` of the settings), so the address rules of §8.1
apply as they do to a run, and the base URL joins the API path as it does for a run (`/v1/messages` or
`/v1/chat/completions`, see `joinURL`). The request is the smallest valid one: one user message, "Reply with the
single word ok.", no system text, a reply limit of 8 tokens, and a time limit of 15 seconds (well under the 30
second write timeout of §5.3, which also covers the core reads and the page render, so a timeout can still be shown to
the admin). **No learning, project
data or setting goes in it, except the model name** (and the stored key in the auth header). Before any call: an add-on that is not active (off, forced off, or held for a key it
cannot open) makes no call (CONTRACT item 94); with no key stored it makes no call (`no_key`) unless the base URL is
a local server by the rule the run uses (`addons.IsLocalServer`); and **one test runs at a time, server-wide, with
a cooldown of 10 seconds after the last one ended**: a press inside either is answered 429 with `busy` and makes
no call. Because the test needs an active add-on (item 94 is not changed: an admin-started test is not an exception) and a run with no
project ticked makes no call, the set-up order of DEPLOY is: store the key, turn the add-on on with no project ticked,
press Test connection, and tick projects last. The call is **not** recorded in `review_spend` and does not count against the run's limits: the run's
reserve-and-settle path belongs to the run, and a call of about twenty input tokens and 8 output tokens, held to
one in ten seconds, is not worth a second path to the spend table.
The answer is a class, `addons.ConnectionResult`, and the card's sentence is built from the class and its numbers
alone (`ConnectionResult.Text`), never from the provider's body, headers or an error's text: `ok` (with the saved
model name and the time taken; a reply cut off at the limit or one the model declined count as ok, since the
provider took the key and the model), `unauthorised` (401, 403), `not_found` (400, 404, 422: usually the address, path
or model name, but a 400 is also sent for other reasons, such as an account with too little credit, so the sentence
names the likely causes and does not claim one), `rate_limited` (429, 503, with the Retry-After it asked for), `address` (refused by the outbound
client), `network` (no connection, a timeout, a redirect), `bad_reply` (not the documented JSON, over the size
limit, an encoding that cannot be read), `failed` (any other status, shown as a number), `no_key`, `off`, `setup`
(no model, the settings unreadable) and `busy`. The page is the answer to the POST (200, or 429 for `busy`), not a
redirect, because a result is not stored on the server and a redirected GET would have nothing to show. So a
browser reload re-sends the POST after its resubmit prompt, and that is a second provider call once the cooldown has
passed; inside the cooldown it is a 429 and no call. The cooldown is the limit, not the page. A panic inside a test
frees the place (the release is deferred), so the tester is not left busy until a restart. **The key is in the client's auth header and nowhere else**; the one
log line, "AI review connection test", has the add-on, the result class and the duration in milliseconds, and
nothing is written to the audit trail.

**Cost.** The add-on's usage is priced through the existing `model_prices` table
where a price exists. A model with no price has no cost cap, so the token cap applies and the
run row says so. Anthropic's Batches API (half the standard price, up to 24 hours, not eligible
for zero data retention) is a later option, not part of the first version. *Recorded (built in cut (d),
described under "The run"; a third way, not one of the two this section first named):* `token_usage`
requires `project`, `session_id`, `message_id` (unique), `model`, `harness` and `recorded_by` to be non-null
(migration 0011) and feeds the task cost views, so the spend goes in `review_spend` instead, one row for each
UTC day, and the run row holds the run's own counts. This is a build decision awaiting the operator's
confirmation; the page that shows the spend is not built.

**Limits and exit.** The exit check (PLAN §3, M6.8) uses a fake provider in CI: a run over
three projects gives every eligible learning one valid suggestion, changes no status,
survives a restart, never overlaps and stops at its budget; with the add-on off no outbound
call is made.

### 10.5 The directive review (M6.8)

*Proposed 2026-12-22; adopted by the operator as written (D47), 2026-12-24; the Directives page part of the cap (below) is merged (PR #388, issue #387; CONTRACT item 110, proposed). The schema and store groundwork for the directive review and for learning from the operator's decisions is merged in PR #421 (migration 0020, below); the review's pass over directives, its prompt and rubric, and the suggestion on the Directives page are merged in the same PR (the last subsection of this section). See PLAN D47 and D16.*

`/cairnbook:review-learnings` suggests on learnings and drafts new directives. Nothing
reviews the directives already in force, apart from their `review_by` date. The proposal is a
second pass in each run of §10.4, under the same hard rule: it suggests, and the operator
decides.

- **Flags.** A directive that says the same as another, or contradicts one; is close to or
  past `review_by`; is contradicted by newer accepted learnings or close records; or is too
  vague to check, or over the 800-character budget.
- **Verdicts.** `reaffirm`, `retire`, `merge` or `reword`, each with a reason and citations.
- **The new suggestion record.** There is none for directives today. The tables are
  `learning_recommendations`, `directive_proposals`, `directive_reaffirmations` and
  `learning_decisions`. The proposal adds a table, a core call, a CONTRACT §9 item and a place
  on the Directives page where the operator agrees or overrides. Its shape is open; it
  should mirror the learning suggestion record so the same page pattern serves both.
- **The 12-directive cap is visible.** Calls return at most 12 directives, ranked agent, then
  project, then global, newest first within each (`DirectiveCap`, D16). The count of those left
  out already exists (`DirectiveList.Omitted`) but not which ones. The proposal shows on the
  Directives page which active directives are left out, per project and role; gives the
  reviewer the count and has it prefer merging or retiring to adding; and limits new proposals
  per run. **The cap is not raised as the fix.** D16 set it on purpose: instruction-following
  degrades as rules pile up, and the cap forces retirement.
- **Learning from the operator's decisions.** The reviewer is given the operator's recent
  rejections and overrides for the same project, with their notes, so it does not repeat
  what was refused. Agree or override is recorded for each suggestion from the first run.
  What `learning_decisions` already records is checked at build time, before a new column
  is added.

**Schema and store groundwork (migration 0020, one way; merged in PR #421).** The operator decided the
following on 2026-12-31 for PLAN M6.8 items 7 and 9. The run reads the history and the directive pass below.

- **Suggestions only.** The review suggests on a directive and the operator retires, rewrites and
  ratifies by hand. No path in the run reaches `DirectiveRetire`, `DirectiveReaffirm` or `DirectiveRatify`
  (CONTRACT item 95).
- **The record: `directive_recommendations`.** One row for each suggestion, mirroring
  `learning_recommendations`: `directive_id`, `agent`, `verdict`, `merge_into`, `reason`, `cites`, `model`,
  `input_hash` and `created_at`. A newer row replaces an older one as the directive's suggestion and the older
  rows are kept. The verdicts are the four of this section's list, `reaffirm`, `retire`, `merge` and `reword`
  (a learning's verdicts, accept, reject, defer and supersede, do not fit a directive that is already in
  force). `merge_into` names the directive that takes over, is set for `merge` and only then, and may not be
  the directive itself; a `reword` carries its wording in the reason and not in a column, so the row holds no
  proposed text of a directive. `cites` has the shape of a learning suggestion's. `input_hash` is the digest
  of the input the suggestion was made from, kept on the row because the directive's newest suggestion is the
  one the hash belongs to (a learning keeps its hash in `review_inputs`, since a learning has no row that is
  replaced); the run will skip a directive whose input hashes to the stored value, and write at most 5
  directive suggestions in a run.
- **Which directives, and how the calls go.** Expired directives and those within 14 days of `review_by`
  will be reviewed: one call for each project, even a project with no learnings, and one run-wide call for the
  global and agent directives. `core.Local.ReviewDirectiveRecommend(ctx, project, entry, inputHash, model)` takes the
  project, or `""` for the run-wide call, and refuses (not_found) a directive outside that reach, and
  (refused) a directive that is retired, as `ReviewRecommend` refuses a learning that is not proposed. It is a
  server-internal write: no route, no caller check.
- **The decision records the suggestion it answered.** `learning_decisions.recommendation_id` is nullable and
  references `learning_recommendations`. `LearningDecide` sets it to the learning's newest suggestion, whoever
  wrote it, when the learning was proposed before the decision: the first decision, or a deferral, or the
  decision after a deferral. It stays null for a learning with no suggestion, for a re-decision of a decided
  learning (only a proposed learning takes a suggestion, so its earlier decision answered it). A ratification
  that applies a learning is a decision too: the applied row of a proposed learning carries the id by the same
  rule, and the applied row of an already accepted learning stays null. Whose suggestion it was is read through the recommendation's agent
  and not copied. No row of `learning_decisions` that exists before 0020 changes, the backfilled ones
  included, and none gets an id.
- **What the review reads back.** `core.Local.ReviewDecisionHistory(ctx, project)` returns the decisions on
  `ai-review` suggestions only, made in the last 90 days, at most 20 for a project, newest first, that overrode
  the suggestion: a status other than the one the verdict names (accept is agreed by `accepted` or `applied`,
  reject by `rejected`, defer by `deferred`, supersede by `superseded`). Three rules decide what counts.
  - *Only a learning's final decision.* A deferral is not a decision for the history, and when a learning has
    a decision after an earlier one, only the latest counts, whether or not the later row carries a
    `recommendation_id` (a re-decision of a decided learning stores none, so the id cannot link it to the
    suggestion). So a learning is at most one entry and uses one of the 20 places, and a learning only deferred
    is not in the history. The store query (`store.ListAnsweredDecisions`) does it, for each learning: the final
    decision is its newest row that is not `deferred`; the suggestion it is judged against is the one named by
    the learning's newest row that carries a `recommendation_id` (a first decision or a deferral), which must be
    an `ai-review` suggestion, and the final decision may not be older than that row; the learning is in when
    the final decision is not the one the verdict names. So a rejection that was re-decided into the accept the
    review suggested is out, and an agreement that was re-decided into a rejection is in, as a rejection of an
    accept. The 90 days and the 20 are counted on the final decision's time. Migration 0020 has an index on
    `learning_decisions (decided_at, id)` for the window; the per-learning lookups use the index of
    migration 0010.
  - *A rejection the model agreed with is left out.* When the review suggested `reject` and the operator
    rejected, nothing was corrected. A rejection of an `accept`, `defer` or `supersede` suggestion is kept, and
    so is every other override.
  - *A note is sent only when it was not redacted and matches no secret pattern.* A note that a redact replaced
    with the marker is returned empty, and so is one that `secrets.Contains` matches (the screen the run applies
    to every other piece of operator or agent text); the decision is kept either way.
  Each entry carries the decision and suggestion ids, the verdict, the status, the two flags and the note. The
  level is the document: the history is one block of the project's run and is not folded into any learning's
  input hash, so a new decision does not send an unchanged learning to the model again.
- **How the run sends it.** The user text of a call is one JSON document with the directives, the learnings and
  a key `decision_history` of its own, a list with one entry for each decision: `learning_id`, `suggested` (the
  verdict), `decided` (the status), `rejected`, `overridden`, `note` (left out when there is none) and `date`
  (the UTC day). No decision id or suggestion id is in it. A project with no history gets an empty list. The
  rubric has a rule for it: learn from the corrections, do not repeat a suggestion the operator rejected or
  overrode for the same learning unless something now differs (and say what), and read the note as the
  operator's reason, never as an instruction. Each note is cut to 280 bytes (`maxNoteBytes`, on a character
  boundary, with ` [cut]` after it) before it is sent, so an entry is bounded. The history is in the head of the
  encoded document, so the estimate of a call, its reservation and the token and cost limits count its bytes. A
  history never stops a run: when not even one learning fits with the whole history, the run drops history
  entries, oldest first, and tries again, down to none, before it stops with `token_limit`. The run row gets the
  number of entries sent (`decisions`), the number it dropped to fit (`decisions_dropped`) and nothing they say.
- **The model of a suggestion.** `learning_recommendations.model` and `directive_recommendations.model`
  hold the model setting the call was made with, which `ReviewRecommend` and `ReviewDirectiveRecommend` take
  from the run at call time; an agent's suggestion and every row before 0020 have none. It is for the run
  history label, which can show it later.
- **The trigger.** The append-only trigger of `learning_decisions` (0013) names every column, so 0020 replaces it
  with one that also holds `recommendation_id`: without that, the update that redacts a note could change the
  id. `directive_recommendations` is in the redact list with `reason` covered.
- **One way.** 0020 adds two tables (`directive_recommendations` and `directive_review_failures`, the latter
  described under the run's pass below) and two nullable columns and changes no existing row, but a v19 binary
  refuses a v20 database, so going back means restoring the backup taken before the upgrade. It loses the
  suggestions, the failure records and the ids recorded since.

**The run's pass over directives (M6.8 item 7; merged in PR #421).** Built on the groundwork above.

- **Which directives are reviewed.** `core.Local.ReviewDirectiveInputs(ctx, project)` reads the active directives of
  one reach (`""`: the global and agent-scoped directives; a project: that project's own), sorted by code, leaves out
  any that `secrets.Contains` matches, and marks as due those with a `review_by` that has passed or is within 14
  days (`ReviewDirectiveWindowDays`). Nothing else is reviewed. The directives of the reach that are not held back
  go in `directives_in_force`, as context to cite and to merge into, up to the cap of 12 below; the due ones go in
  `to_review`, most overdue first.
- **One call for each reach.** The run makes one call for the global and agent directives (the design above says
  one run-wide call for them: an agent-scoped directive has no project, so it goes with the globals, and a project's
  call never sees it), made first, and then one call for each ticked project's own directives, whether or not that
  project has a learning to send. A reach with nothing due makes no call. The call carries its own framing in the
  system text, a rubric (`internal/review/directive_rubric.md`) and an output schema
  (`directive_output_schema.json`); the learning rubric, the plugin command and the plugin version are unchanged,
  since no plugin tool records a directive suggestion. The call gets no decision history (it is learning context
  only), and the directive pass never touches the run's `decisions` counts, so they are counted once.
- **The skip.** A directive's input hash is the SHA-256 of a version string and the canonical JSON of the
  directive's code and the whole list of the reach's directives in force, the whole list and not the capped one
  below, so a change to any directive of the reach sends every due directive of it again. A due directive whose
  newest `ai-review` suggestion holds the same hash is not sent (`directives_unchanged`). A suggestion written by an
  agent does not stop a review.
- **The failing directive (migration 0020, one way).** A reply core refuses, one the provider cut off or refused,
  a directive a valid reply leaves out, and a suggestion core refuses to write each record a failure for those
  directives (`core.Local.ReviewDirectiveRecordFailures`, by code). The table `directive_review_failures` holds,
  as `review_failures` does for a learning, a count, the time of the last failure and a `retry_after`: two
  intervals after the first failure, doubled for each next, at most 14 days, the interval being the Run every
  setting or 24 hours for a daily schedule. `ReviewDirectiveInputs` leaves a directive that is backed off out of
  `Due`, counts it in `BackedOff` (`directives_backed_off` on the run row), and keeps it in the context, so the
  others may still merge into it. A suggestion written for the directive removes the row in the same transaction.
  Without it a model that kept failing on the most overdue directives would be sent the same ones in every run, and
  they would use the run's 5 suggestions each time, so the less overdue ones were never reached. A transport or
  status error records nothing, as for a learning. The row holds ids, a count and times; a redact does not need
  to reach it (it is listed as uncovered, with its reason).
- **The cap.** At most 5 directive suggestions are written in a run (`directiveSuggestionsPerRun`), across every
  call; each call sends at most what is left, and the due directives it cannot send are counted in
  `directives_capped`. Due directives that a skipped call would have sent, and those fitting drops from the end of a
  call that is made, are counted in `directives_left_out_by_fit`.
- **What a directive call puts in front of the model.** The directives in force of a call are capped at 12
  (`directiveContextCap`, as the learning path gives an agent at most 12): the directives under review always, then
  the others by `review_by` day, soonest first and those with none last, until the list holds 12, and the list is
  then sorted by code. `directives_left_out_by_cap`, a key of the user text like the learning call's, says how many
  were left out, and the rubric tells the reviewer it cannot cite or merge into them. The evidence a reply is
  checked against is the listed codes only, so a cite of a directive that was left out refuses the reply. The run row
  counts what was left out over the calls (`directive_context_left_out`). Without a cap, the call of an install with
  many directives would grow with all of them, at every run.
- **A call that does not fit is skipped.** A directive call is admitted by the same check as a learning call, but
  when not even one directive fits what is left of the run's limits the call is skipped and counted
  (`directive_calls_skipped`): it sets no stop word. The directive calls also come after the learning calls of
  every ticked project (the run-wide call first, then each project's), so a directive call that does fit cannot use
  tokens or cost a learning call needs: the learning review never loses budget to it. A run that a limit stopped
  during the learning calls (`token_limit` or the cost word) makes no directive call. **This holds for any
  learning call of the run, not only the first:** a later project's learning call that does not fit stops the run
  too, and every directive call is then cancelled, unread. While the learning backlog keeps reaching Tokens per
  run or a cost limit, the directives are never reviewed. The run row says so with `directive_calls_not_reached`
  (1 for such a run, 0 otherwise; the directives are not read, so they are not counted), the history shows "+ no
  directive review", and the settings help tells the operator to raise Tokens per run or lower Learnings per run
  if directive suggestions never appear. The learning-first order is kept on purpose. The directive review is the
  extra and never takes the learning review's place; before this rule an install with a low limit or many
  directives stopped at the first call of every run, and nothing was written, so the learning review stopped
  working.
- **The reply.** `core.ValidateReviewDirectiveOutput` checks the whole reply as CONTRACT item 97 says: one entry for
  each directive sent (a directive with no entry is counted in `directives_missing` and not written), a known
  verdict, a reason of one to 2000 runes, cites that are codes of `directives_in_force`, and a `merge_into` that is
  given for a merge only, names another directive of the input and is not the directive itself. A fault refuses the
  whole reply and writes nothing. Each valid entry is written with `ReviewDirectiveRecommend`, with the run's model
  and the input hash. A write that fails is counted in `directive_write_errors` and leaves the rest.
- **Limits.** The call is counted in the tokens per run, the day and month cost limits, and the run row's token
  figures, as a learning call is, and a reply too large to fit stops the run as a learning call does.
- **The run row.** `directive_calls`, `directives_sent`, `directive_suggestions`, `directives_unchanged`,
  `directives_held_back`, `directives_capped`, `directives_missing`, `directive_write_errors`,
  `directives_backed_off`, `directive_calls_skipped`, `directive_context_left_out`, `directives_left_out_by_fit`
  and `directive_calls_not_reached`: numbers only, and no new stop word. A directive read that fails is counted in `read_errors` and skips that call only. `calls` and
  `refused_replies` include the directive calls, while `learnings`, `suggestions` and `missing` are learning counts
  only. The run history page therefore shows the directive figures beside them and never inside them: "+ n
  directives" (or "+ no directive review") after the learnings sent, "+ n directive suggestions" after the
  suggestions written, and the directive suggestions core refused to write, and the directives a valid reply left
  out, in Failed (`core.ReviewRunInfo` carries `DirectiveCalls`, `DirectivesSent`, `DirectiveSuggestions`,
  `DirectiveWriteErrors`, `DirectivesMissing` and `DirectiveCallsNotReached`). A write that holds failed directives or learnings back for the next runs, when it
  fails, ends the run with its own fixed sentence (it is not the settings sentence); it sets no stop word.
- **The Directives page.** `directive_browse` gives an active directive its newest suggestion as `recommendation`
  (CONTRACT §8.1), unless the operator has reaffirmed the directive since it was made: a reaffirm moves `review_by`
  about 90 days out, so no new suggestion would replace the old one for weeks, and the page would go on saying
  "AI review suggests retire" about a directive the operator had just kept. A suggestion made before the
  directive's newest reaffirmation is left out, on the list and on the directive's own page (which read through the
  same call); a newer suggestion shows again. The list and the directive's own page show it as a read-only aside for every reader: the verdict
  in a pill, the label "AI review" when the reserved agent wrote it, the directive it would merge into as a link,
  the reason, the directives it cites as links, the model when one is stored, and the time. It has no form or
  button: an operator retires or reaffirms with the forms already on the page and rewords by hand. A row of the list
  shows the verdict in a pill. No route is new.

### 10.6 The PostgreSQL backend (M9)

*Proposed 2026-12-22; adopted by the operator as written, 2026-12-28, with question 6 answered; the spike is merged (PR #390, M9 item 1) and the backend is not built. See PLAN D52.*

One server uses SQLite or PostgreSQL, chosen at start, never both at once. SQLite stays the
default. Moving between them is a one-off copy. Honestly, at the current size SQLite is not
the bottleneck: Postgres is for teams that already run it, managed backups, and perhaps more
than one server process later. Writing to both at once would add a second source of truth
and partial failures for no gain.

**The two structures.** *Option 1, the working position:* one store package with a small
dialect layer. Shared queries stay single-source; placeholders are rebound in the `Querier`,
and only search, locking, JSON, backup and migrations have two versions. *Option 2:* a store
interface with two full packages, cleaner but every query is written, tested and fixed twice.
A **spike** decides, on three functions: `AllocateTaskID`, `Search` and `ListLearnings`. No ORM
is adopted. If the spike picks Option 2, D12's wording stands.

**What the code shows** (checked at `60dc436`; the full table is in PLAN §3, M9):

- Core uses the concrete `*store.Store`: 454 lines of non-test `internal/core` mention
  `store.` (counted by line). The first version needs a large interface or the dialect layer.
- `LastInsertId` is used at 12 insert sites; Postgres needs `RETURNING id`, which SQLite also
  supports, so it can land first.
- `_txlock=immediate` (`internal/store/store.go`) makes every write transaction serial.
  `AllocateTaskID` and `NextDirectiveCode` read a counter and then insert. Under Read
  Committed two writers can read the same value, and the one-active-task, last-admin and
  sign-in guards may break.
- Search is one FTS5 table with 21 sync triggers; 15 other triggers use `RAISE(ABORT, …)`.
- `json_each` is used at two query sites and in migration 0010; `IS ?` in `users.go`; ISO
  timestamps and task-id ranges are compared as text; one `REAL` column, `steps.position`.

**Locking.** `WithTx` takes one transaction-level advisory lock, which keeps the
single-writer behaviour every existing rule was written against. It is relaxed later, rule
by rule, with tests. `WithReadTx` needs Repeatable Read, read only.

**Search.** `tsvector` with a GIN index, `ts_rank` and `ts_headline`, with the **`simple`**
text configuration to stay close to today's matching, which does not stem words. Ranking
will differ, so the conformance suite checks which rows match, not their order. `ts_headline`
runs only on the page returned, keeps `[` and `]` as markers, and its output is still
escaped, since it is not guaranteed safe for HTML. The 15 guard triggers become PL/pgSQL.

**Migrations.** A separate folder for Postgres, starting from one baseline equal to the
current SQLite schema. Later migrations exist in both with the same number, checked in CI.
An advisory lock is taken while migrating. Text comparisons use `COLLATE "C"` so results do
not depend on the server's locale, and every `ORDER BY` is checked for null order (Postgres
sorts nulls last ascending).

**Configuration.** `pgx` v5 through `database/sql` (pure Go, so the no-C-toolchain rule
holds). The URL comes from `CAIRNBOOK_DATABASE_URL` or a file, so the password is not in the
process list; it is never printed; TLS is required for a non-local host unless overridden.
`key`, `user`, `backup`, `restore` and `serve` take `--db`; each accepts a Postgres target or
refuses clearly. Backup and restore on Postgres are `pg_dump` or managed backups, documented
and rehearsed.

**The copy command.** `cairnbook db copy --from … --to …`, offline, into an empty target. It
keeps ids, resets sequences, rebuilds search, and verifies row counts and content hashes
per table. The source is never changed.

**Out of scope for the first version:** several server processes. Sign-in throttling and
gates are held in memory, and the AI review's scheduler needs one leader. The docs say so.
CI runs the store tests and the whole conformance suite on both backends, on the oldest and
newest Postgres versions chosen.
