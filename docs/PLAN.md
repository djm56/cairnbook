# Cairnbook — Build Plan

<!-- cairn-milestone: M5 -->

**Status as of 2026-11-06: M5 (Plugin) is current, and the exit checks for M1 (the MCP stdio flow test), M2 (the live run, #19) and M3 (the web UI exit-check test) have passed. M4's exit check passed by operator ruling on 2026-11-06: the /compact hand check, section 3 of [M4-HAND-CHECK.md](M4-HAND-CHECK.md), was run and passed. Sections 4 and 5 of that guide (OpenCode and pi) are not run, and #206 is open. Phases 0 to 2 are done, and
their exit checks passed. Plan v1 replaces phases 3 to 10 with the milestones in
§3. Live progress is on the
[milestones](https://github.com/djm56/cairnbook/milestones) and the
[Cairnbook Roadmap board](https://github.com/djm56/cairnbook/projects).
The rule for this line is in §9.**

What Cairnbook is and how it works is in [DESIGN.md](DESIGN.md).

## 1. Where this comes from

Cairnbook replaces [bishop-memory](https://github.com/djm56/bishop-memory) (a local
bishop-memory checkout). bishop-memory works, and it holds the
operator's history: missions, findings, directives and grades. It was built
around one harness, Bishop, and around one idea: the harness writes Markdown
files and the service imports them.

Two plans in bishop-memory led here:

- `docs/plans/HARNESS-PORTABILITY-PLAN.md` set out to make bishop-memory work
  with other harnesses. Its inventory (§2) found the core generic and the
  Bishop coupling at the edges: the importer, the reconciler, the Markdown
  parsers, the MCP adapter's names, and the harness-side hooks.
- `docs/plans/MEMORY-PLUGIN-PLAN.md` (2026-10-27) proposed a third mode where
  state lives only in the service, shipped as a plugin. Once state lives in
  the service, the importer, the parsers and the reconciler are not needed.

Removing those edges from bishop-memory while it stays compatible with the live
Bishop harnesses would cost more than building the core again, cleanly, and
writing the parts that are already good fresh, guided by bishop-memory. That is
this plan.

### 1.1 What is guided by bishop-memory, and what is not

From bishop-memory, by size (non-test lines at `4c170b6`):

| bishop-memory | Lines | In Cairnbook |
|---|---|---|
| `internal/importer` (Markdown → rows) | 1,863 | **Dropped.** Agents write through tools |
| `internal/debrief`, `criteria`, `review` (heading and verdict parsers) | 1,016 | **Dropped.** The same data arrives as tool fields; the parsers' test cases become validation cases |
| `scripts/reconcile-memory.py`, `export-decisions.py`, `push-memory.py` | ~2,300 | **Dropped** |
| Harness hooks and connect script (bishop-harness) | ~1,200 | **Dropped** |
| `internal/store` (SQLite, migrations, FTS) | 929 | **Written fresh**, guided by bishop-memory (for reference: `internal/store/sqlite.go`, `migrate.go`, `db/schema.sql`), with typed queries for every table |
| `internal/api` (HTTP) | 7,726 | **Written fresh in part**, guided by bishop-memory. Handlers become thin over `core`; inline SQL moves to `store` |
| `cmd/mcpd` (MCP adapter) | 2,090 | **Rewritten** over the `Service` interface; the HTTP-error and output-shaping helpers are written fresh, guided by `cmd/mcpd/main.go` |
| `internal/auth`, `middleware`, `config` | 588 | **Written fresh**, guided by bishop-memory (for reference: `internal/auth/keys.go`) |
| `internal/ui` (HUD, triage, crew, performance pages) | 92 + HTML | **Written fresh** after the core, guided by bishop-memory, with Bishop words removed |
| Triage and grading (routes, `triage-run.sh`, agents, skills) | large | **Written fresh later**, guided by bishop-memory, as the optional review loop |
| Test suites, mutation harness (`scripts/mutate.py`, `check_mutants.py`) | large | **Guided by** bishop-memory's tests. Mutation testing: phase 2 uses Gremlins (`make mutation`), a Bishop default awaiting the operator's ratification. bishop-memory's harness (`scripts/mutate.py`, `check_mutants.py`) is the reference only |

So roughly 6,000 lines of ingestion code and 1,200 lines of hooks go away, and
the rest is written fresh, guided by bishop-memory, and the tests are written
fresh too, guided by bishop-memory's tests.

## 2. Build order

Phases 0–2 are done. Plan v1 (2026-10-30) replaces the phase list with eight
milestones and a Later set, in this order. Each milestone ends with an exit
check a reviewer can run (§3). On 2026-12-15 the operator added M6.5 and M6.6
between M6 and M7.

```
M1 Server-mode MCP → M2 Server → M3 Web UI + dashboard → M4 Hooks + CLI
  → M5 Plugin → M6 Learnings review → M6.5 Token usage → M6.6 Accounts
  → M7 Pilot → M8 Roll-out → Later
```

M6 was the import from bishop-memory until 2026-12-08. The import moved to
Later, and M6 now holds the learnings review and auto-track (D42).

M6.5 Token usage (#325, D43) and M6.6 Accounts (#330, D44) were approved by the operator on 2026-12-15, in this
order. M6.6 is partly built: phase B (the users store, core sign-in, the account actions and the server commands) is built, and phase C (the web sign-in, the account page and self-service keys) is built, with password sign-in on in the server; phase D (the admin pages) is built and merged (#350); phase E (the upgrade test, the upgrade guide, the operator check guide and the reset confirm box) is built and merged (#351, 2026-12-22), and M6.6 was closed by operator decision on 2026-12-22 with its exit check not fully met: step 7 of the check guide was not run, the JavaScript-on page checks were run by an agent QA pass, not the operator, JavaScript off was a shortened set, no `200` was recorded for 3.3 (the agent key against the old server), and 4.12 was not run (see row E of the Accounts milestone below). M6.5 is built: phases 8b (the store, API and core), 8c (the plugin collector) and 8d (the web UI); the operator's check of the three pages of 8d is still to do, after the merge. M6.5 holds the three token phases 8b, 8c and 8d. M6.6 holds the five Accounts phases
A to E, and its phase A (design) may run alongside M6.5's build. Neither is part of M6's exit check. M5b stays
outside the order, as D39 set it.

This order replaces the phase order adopted as D10 on 2026-10-27 (see §8).
Bishop's crew pack (bishop-harness) is deferred until after roll-out (see
Scope of v1, §3).

## 3. Milestones

Phases 0–2 are done and stay here as history. Plan v1 replaces phases 3–7 with
milestones M1, M2, M3, M5 and M6, adds M4, M7 and M8, and moves phases 8–10 to
Later. On 2026-12-15 the operator added M6.5 Token usage and M6.6 Accounts, between
M6 and M7. Each
milestone has work and an exit check a reviewer can run. The milestone table
is under the heading Milestone table, below Phase 2.

### Phase 0 — Skeleton

**Work.** Go module `github.com/djm56/cairnbook`, Go 1.26. `cmd/cairnbook` with
the sub-command frame and `cairnbook version`. Makefile (`build`, `test`, `vet`,
`fmt`, `run`). CI on pull requests: `go vet`, `go test -race`, `gofmt` check.
MIT licence (as bishop-memory). `CONTRIBUTING.md` with the rules in §6.
`.gitignore` for `bin/`, `dist/`, `*.db`.

**Exit.** `make test` passes in CI on an empty suite; `bin/cairnbook version`
prints a version from `git describe`.

### Phase 1 — Contract

**Work.** `internal/core`: the `Service` interface, the request and result
types for every tool in DESIGN.md §4, and the error kinds (not found,
refused by policy, invalid, operator only). `docs/CONTRACT.md`: each tool's
inputs, outputs, errors and an example. `internal/conformance`: a test suite
that takes any `Service` and checks the behaviour, including:

- a whole task: start with a brief and plan, step through it, log events,
  record a review, add a learning, be refused at close with the missing items
  listed, close;
- inserting a step between two others without renumbering;
- refusing every write without a project;
- refusing every operator-only change through the agent interface;
- events are append-only and timestamps are the server's;
- `task_current` returns the one active task, and nothing when none is.

The suite cannot pass yet; it runs against a stub that fails every call.

**Exit.** `CONTRACT.md` covers every tool in DESIGN.md §4. The conformance
suite compiles and reports every case as failing against the stub. Review of
the contract by the operator before phase 2 starts.

### Phase 2 — Core and local store

**Work.** `internal/store`: schema v1 (DESIGN.md §3) as numbered migrations,
WAL mode, busy timeout, FTS5 index and its triggers. Typed query functions
for every table. `internal/core`: the `Service` implementation over the
store, holding every rule: status transitions, the close policy, step
positions, task-id allocation in one transaction, operator-only changes.
`internal/identity`: project resolution from `CAIRNBOOK_PROJECT` and
`.cairnbook.toml` (DESIGN.md §2.1).

Guided by bishop-memory, for reference: `internal/store/sqlite.go` and
`migrate.go`, the FTS setup from `db/schema.sql`, and the allocator's daily
sequence from `internal/api/allocate.go`.

**Exit.** The conformance suite passes against the local `Service`. Two
processes writing the same database at once allocate distinct task ids
(a test). `go test -race` is clean.

### Milestone table

Plan v1 (2026-10-30). Milestones M1, M2, M3, M5 and M6 carry the work of
phases 3–7 forward; M4, M7 and M8 are new; phases 8–10 and Postgres sit in
Later. Each exit check is
the only thing that moves the status line (§9).

| Milestone | Was | Work | Exit check |
| --- | --- | --- | --- |
| M1 Server-mode MCP | Phase 3 | `internal/mcp` over `internal/client`; `cairnbook mcp` refuses to start without a server; 13 tools plus recall and search (Scope of v1); `cairnbook init` writes `project` and `server`; `cairnbook status`, `doctor`, `export task`, `cairnbook hook session-start`; compact, paged output; MCP stdio test. `internal/api` lands here as handlers only, with no network listener in the shipped binary and no `cairnbook serve`; `internal/client` is tested against an in-process `httptest` server (D19). The directive cap and `review_by` land in M2 | An MCP stdio test drives a small task flow through `cairnbook mcp` → `internal/client` → `internal/api` → `core` against the in-process server; `cairnbook export task` prints the result. The live Claude Code run against `cairnbook serve` on another machine is M2's exit check (#19) |
| M2 Server | Phase 5 | `cairnbook serve`: the network listener over the `internal/api` handlers built in M1, TLS by files or proxy, loopback default, body caps beyond the 1 MiB handler cap that M1 already applies, `/healthz`; keys with `agent`, `operator`, `viewer` scopes; `cairnbook key add/list/revoke`; `cairnbook backup` to a path; systemd unit in `docs/`; directive cap (12 per call, ranked) and `review_by` (D16) | Conformance suite passes over HTTP; agent key refused on operator routes; viewer key refused on every write (tests); M1 flow works with `server` set; the live Claude Code run of a small task against `cairnbook serve` on another machine (#19), and `cairnbook export task` prints it |
| M3 Web UI + dashboard | Phase 6 | Tasks, Learnings (accept, reject, supersede with note), Directives (ratify, scope, `review_by`, retire), Projects (close policy, parallel tasks); Dashboard: running now, waiting on you, quality (30 days), improving (by month), active directive count and oldest age | The operator sees a proposed finding, accepts it, ratifies a directive, and `task_current` returns it next session; a viewer key sees every page and gets 403 on every action (amended 2026-12-14, #324: `POST /ui/settings`, which sets only the browser's refresh cookie, is the one exception, confirmed by the operator 2026-12-15; D24) |
| M4 Hooks + CLI | New | `cairnbook hook pre-compact` and `stop`; `cairnbook enable --agent claude-code` (OpenCode and Pi files embedded but marked experimental); `cairnbook doctor --agent`; `cairnbook export project`; `internal/cli`: `task`, `step`, `event`, `learning`, `directive`, `recall`, `search`, `prime` with `--json`; conformance suite runs through the CLI | On Claude Code a task started before `/compact` continues correctly after it with no user prompt beyond one neutral `continue` ([M4-HAND-CHECK.md](M4-HAND-CHECK.md) step 3.8); an agent with only bash completes and closes a task through the CLI |
| M5 Plugin | Phase 4 | `plugins/claude-code/`, skill text with the task loop and the hook reminders, `/cairnbook:init`, `/cairnbook:status`, `cairnbook-launch`, local marketplace, `claude plugin validate` in CI, internal install guide with confirmed tool names | A new developer on a clean machine installs and records a task in 10 minutes from the guide, with no other instruction file |
| M5b Web UI: Carbon 3 | New (D39) | Restyle every M3 page in Carbon 3 (Trailhead), the design in the Cairnbook Carbon design system and its clickable prototype: Carbon 3 tokens, embedded fonts and haze pictures, dashboard charts drawn on the server as SVG, a server-side search page `/ui/search`, and one first-party script for the `⌘K` palette, the `?` help drawer and tooltips (D40); the rules in [WEB-UI-DESIGN.md](WEB-UI-DESIGN.md). No store or API change; the one core and CONTRACT change is §9 item 54, which lets `search` with `all_projects` run for the operator and viewer with no project, for the search page (#260). Runs beside M5 and closes before M7 | The M3 exit-check test passes unchanged; the operator runs the M3 flow on the central server in the new UI, at desktop and phone width, once with JavaScript on and once with it off; a viewer key sees every page and gets 403 on every action (amended 2026-12-14, #324: `POST /ui/settings`, which sets only the browser's refresh cookie, is the one exception, confirmed by the operator 2026-12-15; D24); every page passes the header tests with the new CSP |
| M6 Learnings review | Phase 7, renamed (D42) | Suggested decisions on proposed learnings, deferral and categories, directive proposals with a length budget, and the at-close review (#307: #303 to #306, #312); auto-track, with the `track` setting and the prompt and edit hooks (#299, D41). The import from bishop-memory moved to Later (D42) | In a live run on `cairnbook-test`, the operator works through the proposed learnings by agreeing with or overriding each suggestion, and ratifies one directive drafted from a repeated lesson (#307); with the plugin installed and `track` left at `nudge`, a plain prompt that changes a file records a Cairnbook task without being asked (#299) |
| M6.5 Token usage | New (#325, D43, operator-approved 2026-12-15) | **Operator-approved 2026-12-15 (D43). 8b (store, core and HTTP), 8c (the plugin collector) and 8d (the web UI) are built; the operator's check of the three pages of 8d is still to do, so 8d's exit check is not fully met yet.** Three phases, built in order, detailed under Token usage milestone below: 8b the store, API and core (migration 0011 with `token_usage`, `model_prices` and `task_price_locks`; `usage_report`, `ModelPriceSet`, `model_price_list` and `usage_summary`; CONTRACT §9 items 64 to 79 and DESIGN §3.8); 8c the plugin collector (`cairnbook hook usage` on five registrations, the `usage` setting, offset files); 8d the web UI (the `tokens` tab, the dashboard card, `/ui/prices`). Prices are locked per task (item 78). Outside M6's exit check | The conformance suite passes in process and over HTTP with the cases of 8b, including the price lock; the hook tests of 8c pass, and a live run on `cairnbook-test` gives server totals for one session equal to `tokenscan`'s for the same transcript and its subagents, to the token, with a real resumed session checked for repeated message ids; the UI tests of 8d pass and the operator checks the three pages at desktop and 320 wide, with JavaScript on and off. The price-lock test: a price added after a task's lock leaves that task's cost unchanged, and a task that locks after it uses it; a future `effective_from` is refused (a v1 limit, operator-approved 2026-12-15); a backdated row older than the model's latest is refused; a first price for an unpriced model with a past date is accepted and locks. Migration 0011 is tried on a copy of the live database, after a backup, with the server stopped; `go test -race` is clean |
| M6.6 Accounts | New (#330, D44, operator-approved 2026-12-15) | **Operator-approved 2026-12-15 (D44); phase B built (#341, merged as #348), phase C built (#342, merged as #349), phase D built (#343, merged as #350) and phase E built (#351, merged 2026-12-22 as 0dce707). M6.6 is closed by operator decision on 2026-12-22; the exit check was not fully met: step 7 (the upgrade and rollback of a copy of a real database) was not run, the JavaScript-on page checks were run by an agent QA pass, not the operator, JavaScript off was a shortened set, no `200` was recorded for 3.3 (the agent key against the old server), and 4.12 was not run (row E has the record).** Users with passwords, an admin role, keys each owned by a person, and self-service keys, in five phases A to E, detailed under Accounts milestone below: A design and sign-off, B store and core, C UI sign-in and self-service keys, D admin pages, E migration and operator check. API-key sign-in stays for a transition and is retired at M8. Phase A may run alongside M6.5's build | Each phase's exit check passes (below): the design signed off in writing; users, roles, owned keys and the audit trail in the store; sign-in, session and self-service keys in the UI, with CSRF and origin checks on every form; admin pages; an API key of any scope refused on every admin route; the upgrade run on a copy of a real database and rolled back from the backup; and the operator's own run of the check guide, with JavaScript on and off |
| M7 Pilot | New | One pilot project, two developers, one operator; daily review of findings; weekly look at the dashboard with a teammate | Two weeks of real tasks; every finding decided within 48 hours; five directives ratified; a teammate can answer 'what is running' from the dashboard alone |
| M8 Roll-out | Cut-over (§5.3) | `.cairnbook.toml` in every active project; operator keys to the people who rule on findings, viewer keys to the people who only read; harnesses move between tasks; bishop-memory read-only, then archived, with its history left there (D42) | No harness writes to bishop-memory; backups verified by a restore to a scratch server |
| Later | Phases 8–10, Postgres | Scheduled review loop; per-harness plugins; public releases; Postgres store; documentation ingestion; the optional import from bishop-memory (§5, D42) | Opened only after M8 |

### Token usage milestone (M6.5; operator-approved 2026-12-15, built, 8d operator check pending)

**Operator-approved 2026-12-15 (D43).** Milestone M6.5, issue #325, built after M6 and before M6.6 and M7. The
design is DESIGN §3.8, §4.1, §5.5, §6.1 and §8, with CONTRACT §9 items 64 to 79; DESIGN §9 records the operator's
answers. These milestones do not move the status line or the `cairn-milestone` marker, which follow §9's rule (M5 is current today).
Three phases, in order:

| Phase | Work | Exit check |
| --- | --- | --- |
| 8b. Store, API, core | Migration 0011 with `token_usage`, `model_prices` and `task_price_locks`; core's `usage_report`, `ModelPriceSet`, `model_price_list` and `usage_summary`; their routes in `internal/api` and methods in `internal/client`; CONTRACT §4, §8, §8.1 and §9 items 64 to 79 and DESIGN §3.8, made final; conformance cases for each item. No plugin, UI or MCP change | The conformance suite passes in process and over HTTP with the new cases: a re-sent batch gives no new row (item 66); a larger output replaces the counts and leaves the attribution (item 67); usage is attributed to the active task and step at report time, and is unattributed with none (items 68 and 69); a batch over 500, an `occurred_at` over 64 bytes (rejected alone), a malformed request and a viewer's report are refused, and one bad record is rejected alone while the others are written, with `rejected` and `errors` set (item 65); a project cannot move another's row, and a larger output reported from another project is `ignored` and leaves the counts as they were (item 77); cost is computed from the task's locked price and a model with no price shows no cost (items 73, 74 and 78); the price lock holds: a price added after a task's lock leaves that task's cost unchanged, a task that locks after it uses it, a model with no price is locked when its first price is added, and an unattributed row keeps the price it was recorded with (item 78); an unpriced no-task row gets its `price_id` when a price for its model is added; a first price for an unpriced model with a past date is accepted and locks an unpriced task to the row just added; a backdated row older than the model's latest `effective_from` is refused as `invalid` and writes no row, while a row on the same day is accepted; a future `effective_from` is refused as `invalid` and writes no row (items 72 and 78); a refused `ModelPriceSet` leaves unpriced tasks with no lock and the `price_id` of no-task rows null (item 78); two racing reports of one task and model make one lock (item 78); the collector's name is `usage-collector` when no agent name is set, and no other write may use it (item 79); an agent key is refused on the reads, a viewer key passes them and is refused `ModelPriceSet` (items 72 and 75). Migration 0011 is tried on a copy of the live database, after a backup, with the server stopped; `go test -race` is clean |
| 8c. Plugin collector | **Built. The live run on 2026-12-16 passed the totals-and-resume part of the exit check below: the server's totals equal `tokenscan`'s to the token over all three sessions of a check project, and on the subagent's own `agent_type` row; and a resumed session, which appends to the same transcript, was not counted twice (29 to 30 messages, one new reply). Open: the first session was not sent by the hooks on its own (its counts matched once a `Stop` event was fed to `cairnbook hook usage` by hand; the cause is not known), and the other checks DESIGN §9 leaves to 8c are not recorded yet, so the exit check as a whole is not met.** `cairnbook hook usage`, with its offset files and the `usage` key of `.cairnbook.toml` (default `on`); registered in `plugins/claude-code/hooks/hooks.json` for `Stop`, `SubagentStop`, `PreCompact` and `SessionEnd`, and for `PreToolUse` on `step_update` and `task_close` (DESIGN §4.1; §9 question 8), in `cairnbook enable` and in `cairnbook doctor --agent`; the plugin's checks updated; `harness` is the client name. Needs 8b on the server. No server or UI change | Tests for the hook: a first read sends every message once; a second run sends nothing new; the offset is saved after each batch the server answers, and a failed call leaves it at the last answered batch; a rejected record is not sent again; batches stay under 512 KiB; a time over 64 bytes and a single record over the batch limit are each dropped and counted, never sent; `internal/transcript` records carry `EndOffset`, tested on a file of interleaved ids where a later duplicate has a larger output (the offset stays at the first line's end); a replaced or shortened file restarts at 0; no transcript text, path or tool data is in any request body (the test reads the body); a failing server, a bad event and a panic exit 0 with nothing on stdout; `usage = "off"` makes no call and reads no transcript; with no `CAIRNBOOK_AGENT` the call is made as `usage-collector`; the run stays under one second. A live run on `cairnbook-test`: the totals the server shows for one session equal `tokenscan`'s for the same transcript and its subagents, to the token; a real resumed session is checked, and a copied message id is not counted twice (DESIGN §9 question 11); the other checks DESIGN §9 leaves to 8c are done and recorded |
| 8d. Web UI | **Built (#339); the operator's check of the three pages is still to do, after the merge, so the exit check is not fully met yet.** The sixth task-page tab `tokens`, which shows each model's locked price and the date it was locked; the dashboard's "Tokens, last 30 days" card; `/ui/prices` with its form (DESIGN §5.5, Token usage pages); and a "Prices" item in the top nav, shown to operators and viewers (operator decision, 2026-12-16). Cost is shown to four decimals, rounded half up, with `<0.0001` for a cost that is not zero but rounds to zero, so rows rounded one by one can differ from the rounded total; a partly priced row says "+ N with no price"; a token card whose read fails shows one line and the dashboard still renders; the card's total row is the summary's totals; a refused price POST whose re-render cannot read the price list answers with the error page, and the typed values are lost. Needs 8b, and 8c for real data. No store or API change | The UI tests pass: the tab and its order; both tables; the locked price and lock date per model; the "no price" wording; the dashboard card; `/ui/prices` adds a row for an operator and shows none of its form to a viewer, whose POST is `403`; every answer carries the D40 headers; every page and the form work with JavaScript off; no sideways scroll at 320 px. The operator checks the three pages at desktop and 320 wide, with JavaScript on and off, on a server that holds usage from 8c, and the totals agree with the live run of 8c. The hand-check guide is [M65-UI-CHECK.md](M65-UI-CHECK.md) |

### Accounts milestone (M6.6; operator-approved 2026-12-15, not built)

**Status (heading kept so its anchor stays valid): phases A to E are built and merged (E as #351, 2026-12-22). M6.6 is closed by operator decision on 2026-12-22; the exit check was not fully met: guide step 7 (the upgrade and rollback of a copy of a real pre-Accounts backup) was not run, the JavaScript-on page checks were run by an agent QA pass, not the operator, JavaScript off was a shortened set, no `200` was recorded for 3.3 (the agent key against the old server), and 4.12 was not run (row E has the record). The real server went through migration 0012 on 2026-12-19 and was upgraded at the phase C (2026-12-21), D and E (2026-12-22) merges, without a rollback.** The heading's "not built" is its original wording, from when the milestone was approved.

**Operator-approved 2026-12-15 (D44).** Milestone M6.6, issue #330, in v1 (answer 10), built after M6.5 and before
M7 Pilot (answer 11). Its phase A (design) may run alongside M6.5's build. The twelve questions are answered
below, with one more rule, 13, added from issue #330. This milestone does not move the status line or the `cairn-milestone` marker, which follow §9's rule (M5 is current today). Phase A designs the change; the design is written (DESIGN §5.6, §8, CONTRACT items 80–92) and the operator signed it off in writing on
2026-12-15. Phase A is done. Phase B is built (#341, merged as #348), phase C is built (#342, merged as #349), with password sign-in on in the real server, phase D is built (#343, merged as #350), and phase E is built (#351, merged 2026-12-22).

**Accounts: users, sign-in and self-service keys.** Today a person signs in to
the web UI by pasting an API key on the sign-in page (D23, [DESIGN.md
§5.5](DESIGN.md#55-the-web-ui)). The key is shared by whoever holds it, its
scope (`agent`, `operator` or `viewer`, D13, [DESIGN.md §8](DESIGN.md#8-security))
is the only role there is, and an operator makes every key with `cairnbook key
add` on the server. The audit trail records the name a call claims, not the key
that made it (DESIGN §8). This milestone adds people as users: a username and a
password, a central admin who creates users, and keys that each user makes,
names and revokes for their own machines. A pilot with several people needs to
know who did what, and to end one person's access without touching anyone
else's.

Five phases, in order. Each has an exit check a reviewer can run.

| Phase | Work | Exit check |
| --- | --- | --- |
| A. Design and sign-off | DESIGN and CONTRACT changes for users, sessions, keys, the admin role and security (DESIGN §5.5 and §8, CONTRACT's role rules), carrying the operator's answers below, rule 13 included | DESIGN.md and CONTRACT.md describe the whole change and the operator has signed the design off in writing; the answers below are carried into it. The design settles each of these, and the exit check fails if one is missing: the rule that an API key, of any scope, never reaches an admin action, which needs a signed-in password session (answer 13); the argon2id parameters, the re-hash rule on sign-in, and a cap on concurrent hashing and on password length; one error and one timing for unknown user and wrong password, with a dummy hash; the lockout policy (question 6) and the recovery path; session identifier rotation at sign-in, and what ends a session (password change, disable, role change); CSRF and origin checks on the sign-in form and every new form; password change by the user, which needs the current password; how a reset password reaches the user, and that it works once (question 7); the audit events and their attribution to a key's owner; the last-admin rule; the role-to-scope matrix (question 4); existing keys at the upgrade (question 5); user session lifetimes (question 8) |
| B. Store and core | **Built (#341, merged as #348); the web did not accept a password until phase C.** Delivered: migration 0012 (the `users`, `account_events` and `ui_sessions` tables, and `api_keys.owner_id`; one-way, so the upgrade needs a backup, and it ends every web session); the store layer; core password sign-in (`UserSignIn`) with the per-name gate, the hash slots, the per-address throttle, lockout, the hold and the failure-row budgets, **off in the real server until phase C wires it**; the account actions (create, password change, reset, unlock, disable, enable, role change, own and server key create and revoke, the last-admin rule); and the server commands `user add`, `user list`, `user unlock`, `user reset-password` and `key add --owner`, with `key list` showing the owner. Operator decisions taken in this phase: question 9 answer (a); key and user names compare case-folded on every path (2026-12-19); a refused normal password change writes a `signin.failure` row except on a locked, held or missing account, and a refused forced change is silent (2026-12-19). The conformance cases for the new commands are CLI tests, since the commands are not `Service` calls. Not delivered here, and left to C: the real server's wiring of password sign-in, the password forms, and the two checks in C's exit check. The original scope follows. A `users` table: unique case-folded username, argon2id password hash with its parameters stored beside it, role, disabled flag, `created_by`, timestamps. The first admin is created only by a server command, `cairnbook user add --admin`, so no default password exists. Password sign-in in `core`, with the parameters and caps the design sets: a stale hash is re-hashed after a good sign-in, concurrent hashing is bounded, and a password has a maximum length. An unknown username is checked against a dummy hash and returns the same error as a wrong password. Sign-in rate limit and lockout per the policy chosen in question 6, with a server command to clear a lockout and to reset a password, so a locked-out admin can recover. A new session identifier at every sign-in. A user's sessions end when the password changes, the user is disabled, or the role changes. The last enabled admin cannot be disabled or demoted. Audit events for admin actions, sign-in success and failure, lockouts, password changes, and a user's own key create and revoke. `ui_sessions` keyed by user, not by key, per answer 1: key sign-in stays for a transition (retired at M8), so sessions carry a user or a key, and the design covers both; a key session never reaches an admin action (answer 13) | Conformance and store tests pass: sign-in with a right and a wrong password; unknown user and wrong password return the same error, and both run a hash; case-folded names collide; sessions end on password change, on disable and on role change; a stale hash is re-hashed after a good sign-in; the lockout engages after the set number of failures, then a right password signs in once the lockout period has passed (a test with a fake clock) or after the server command clears it; the last enabled admin cannot be disabled or demoted; every admin action, sign-in success and failure, lockout, password change and own-key create or revoke writes an audit event naming the user, and a call made with a key is attributed to the key's owner; every creation path (first admin command, admin create, reset) either requires a supplied password or generates a random one, and a test creates a user by each path and finds no account that signs in with an empty password, the username, or a fixed list of common defaults; and the tests the design adds (DESIGN §5.6.2, §5.6.3, §5.6.4 (the CSRF text, step 2 and step 7), §5.6.6, §5.6.8, §5.6.9, §5.6.11): the sign-in CSRF cookie is set and checked; the per-address throttle answers `429` before any hashing; `account_events` is append-only, so the database refuses to change or delete a row; the hash concurrency cap and the password length cap hold; `key add --owner` works and is refused without one once a user exists; a key whose owner is disabled is refused; a session is made only if, inside the session transaction, the user row still has the verified hash, is enabled, is not locked and is not held (a reset, a password change, a disable or a write of the lock or the hold, made in a test hook between a sign-in's verification and its session transaction, gives that sign-in no session, for a normal and for a one-time password, leaves a new one-time password unconsumed, and still writes the refusal's failure row in a separate transaction); the per-name gate (one of 1 024, taken for every typed name) lets requests for one name sent together make one real guess at a lock's expiry, answers `503` to a fifth waiter for one gate, and makes a name that does not exist wait as one that does; the one lock order (gate, hash slot, database transaction) holds, with every hash computed before its transaction opens, for sign-in, password change and reset; with 8 live /64 entries of one /48, a 9th /64 of that /48 gets no entry of its own and counts against one entry for the /48, with the same limit of 20; the address table holds at most 10 000 addresses, and when every entry holds a live failure an address not in the table is refused `429` with no password checked and nothing is evicted, while an address already in the table is unaffected; the two failure-row budgets hold (30 a minute against existing accounts, 10 for unknown names, the excess counted and not written), and after an overflowing minute one `signin.failures_suppressed` row is written for each kind that overflowed; the address a request comes from is the connection's address unless the server runs with `--behind-proxy`, so without the flag a client's `X-Forwarded-For` is ignored, and with it the last `X-Forwarded-For` entry is used, one proxy assumed (question 1 of DESIGN §5.6), and `docs/DEPLOY.md` says that the proxy must set or overwrite `X-Forwarded-For`, never pass a client's value through, and that exactly one proxy must sit in front of the server; during a timed lock, and during a hold, a password change by the owner is refused with the same answer as a wrong current password, the current-password check being made against the dummy hash (DESIGN §5.6.8, question 9, answer (a): the owner cannot change their password while the account is locked; the real check, (b), was rejected); and the hold, built here (answers of 2026-12-15, question 8 option B): the 100th failure in a row holds the account (`run_failed_count`, `held_at`) and a correct password is refused until a password reset; 99 failures, a good sign-in and 99 more do not hold it; 24 hours without a failure leaves `run_failed_count` and clears `failed_count`, so the passing of time alone never lifts a hold; `unlock` leaves a hold (and `run_failed_count`), and clears only the timed lock; `cairnbook user reset-password` lifts a hold; a refusal made without checking the password (a lock, a hold, an unknown name, a disabled account, an expired or used one-time password), or at the session transaction, does not move `run_failed_count`, while the failures of a disabled account and of an expired or used one-time password still move `failed_count` (a lock's and a hold's move neither); a held account writes `lockout.hold`, is indistinguishable from a wrong password in answer and time; and there is no clean-address pass: a correct password from an address with no recent failures is refused during a lock and during a hold |
| C. UI sign-in and self-service keys | **Built (#342, merged as #349); password sign-in is on in the real server.** The sign-in page, the account page, password change (normal and forced), self-service keys and the `signin.key_success` event. The original scope follows. A sign-in page with username and password (and the key field too, kept for a transition by answer 1, until M8). A CSRF token and an origin check on the sign-in form and on every new form, so login CSRF is covered. A user changes their own password, giving the current one. Each user creates, names, lists and revokes their own keys, each shown once. A key's scope must be allowed for its owner's role by the matrix in question 4. `api_keys` gain an owner | UI tests: a user signs in and makes a key; the key is shown once and never again; a user sees and revokes only their own keys; for each role, creating a key with a scope the matrix allows works and one it does not allow is refused; a revoked key is refused at its next call; a form post with no token or a foreign origin is refused, the sign-in form included; a password change with a wrong current password is refused, and with the right one ends the user's other sessions; a key session gets `403` on every account write; the sign-in page's key form posts to its own route; the key form, on its own route, is covered by the per-address throttle as DESIGN §5.6.6 says (`429` before any work once the window is full); a viewer may post only its own password change and `viewer` keys (question 5 of DESIGN §5.6); **and two items from phase B's review, both settled in phase C, before password sign-in is switched on in the real server:** (W-A) the throttle's `nextExpiry` was not lowered by `release()`, so a full table could refuse a new address while it held an expired entry: `release()` now lowers it, and `TestReleaseKeepsNextExpiryALowerBound` covers it; (W-B) the power of the timing test under `-race` was unverified: `TestTimingComparisonSeesASkippedHash` makes one refusal skip its hash, runs the same comparison as `TestRefusalsTakeTheSameTime`, and requires it to report that case out of bounds, with the race detector on |
| D. Admin pages | **Built (#343, merged as #350).** Core: `UserList`, `KeyListAll`, `KeyRevokeAny`, `KeyReassign` and `AccountEventList` (the user actions were built in phase B), reached by the UI through `core.AdminAccounts`. UI and server: `/ui/admin/users`, `/ui/admin/users/new`, `/ui/admin/users/{id}` with its role, disable, enable and reset forms, `/ui/admin/keys` with revoke and move, and `/ui/admin/events` (the audit trail, 20 to a page), with an "Admin" item in the nav for admins. Two operator decisions of 2026-12-22: `last_used_at` is written at most once a minute per key by one conditional `UPDATE` on every path (a sign-in by key included); and an admin's move of a key ends the key's open UI sessions in the same transaction, refuses a revoked key and a new owner at 25 keys, and the page warns that the key's value is unchanged, so the previous holder can still call with it and sign in again (DESIGN §5.6.3, "Moving a key"). The original scope follows. An admin creates and disables users, resets a password, changes a role, and sees and revokes any key. A reset sets a generated password, shown once to the admin, to pass on as question 7 sets; it forces a change at the next sign-in and is refused after that change or after its expiry. A role change or a disable revokes the user's keys the new role does not allow (all of them, for a disable) and ends the user's sessions. The last enabled admin cannot be disabled or demoted | UI tests: only an admin reaches the pages (an operator or viewer session gets 403, and an API key of any scope, presented at the sign-in or on any admin route, is refused, D23 and answer 13: admin actions need a password session); each action works and writes its audit event; a disabled user's sessions and keys stop working at the next request; after a role change, keys outside the new role are refused and the user's sessions are ended, while allowed keys still work; a reset password works for one sign-in only, the user must then set a new one, and the old one is refused; disabling or demoting the last enabled admin is refused; an admin cannot reset their own password on the page; a reassign respects the matrix; the one-time password is shown once; the reset page lifts a hold; and two races: two sign-ins with the same one-time password at the same moment give exactly one session, and an admin reset that lands after a sign-in with the old one-time password was verified and before its session transaction gives that sign-in no session and leaves the new one-time password unconsumed (the conditional update, with its hash condition, of DESIGN §5.6.7). **How each item is tested (built):** admin-only pages and the refusal of an API key of any scope: `TestEveryAdminRouteIsForAnAdminSessionOnly` (UI), `TestAdminRoutesAreForAnAdminSessionOverTheRealServer` (server), `TestAPIKeyIsRefusedOnEveryAdminAndOwnAccountAction` (core); each action works and writes its audit event: `TestAdminActionsWriteTheirEventsOverTheRealServer` (server), with the answers of each route in `TestUserActionAnswers`, `TestMakeUserAnswers` and `TestKeyActionAnswers` (UI); a disabled user's sessions and keys stop: `TestDisabledUsersSessionsAndKeysStopOverTheRealServer` (server); a role change: `TestRoleChangeOverTheRealServer` (server); a reset password works for one sign-in only, then forces a change, and the old one is refused: `TestResetPasswordOverTheRealServer` and `TestExpiredResetPasswordIsRefusedOverTheRealServer` (server), `TestOneTimePasswordWorksOnceAndInEveryForm` (core); the last enabled admin: `TestLastEnabledAdminOverTheRealServer` (server); an admin cannot reset their own password on the page: `TestAResetShowsItsPasswordOnceAndRefusesSelf` (UI), `TestAdminCannotResetOwnPasswordOverTheRealServer` (server); a reassign respects the matrix: `TestKeyReassignAppliesTheMatrixToTheNewOwner` (core), `TestReassignOverTheRealServerRespectsTheMatrix` (server); a move ends the key's sessions: `TestKeyReassignEndsTheKeysOpenSessions` (core); the one-time password is shown once: `TestAUserIsMadeAndItsPasswordShownOnce` (UI), `TestOneTimePasswordIsShownOnceOverTheRealServer` (server); the reset lifts a hold: `TestResetLiftsAHoldAndClearsEveryCounter` (core), `TestResetPasswordOverTheRealServer` (server); CSRF and origin on every admin form: `TestEveryAdminPostChecksOriginAndCSRF` (UI), `TestAdminFormsRefuseForeignOriginAndBadCSRFOverTheRealServer` (server); `last_used_at` once a minute on every path: `TestKeyLastUsedAtIsWrittenOncePerMinuteAcrossPaths` (server). **The two races are tested at core level only.** Race 1 (a one-time password consumed by another writer between a sign-in's verification and its session transaction) is tested in `TestTwoSignInsWithOneOneTimePasswordGiveOneSession` through its after-verify hook, which consumes the password the way another process would. The concurrent half of that test, two sign-ins sent together, is ordered by the per-name gate, so it shows one-time use and not the race. Race 2 (a reset that lands between a sign-in's verification and its session transaction gives that sign-in no session and leaves the new password unconsumed) is tested in `TestSessionTransactionDecides`, case "reset, one-time password". The server test `TestTwoSignInsWithOneOneTimePasswordGiveOneSessionOverTheRealServer` is likewise serialised by the per-name gate, so it shows one-time use over the real server, not the race. Not done: no browser render at 320 px (the layout is covered by tests of the markup and the CSS rules, not by a render), and the route walk reads the source rather than driving a browser |
| E. Migration and operator check | **Built (#351, merged 2026-12-22 as 0dce707). M6.6 is closed by operator decision on 2026-12-22; the exit check was not fully met: guide step 7 was not run, the JavaScript-on page checks were run by an agent QA pass, not the operator, JavaScript off was a shortened set, no `200` was recorded for 3.3 (the agent key against the old server), and 4.12 was not run (results below).** Delivered: the upgrade test `cmd/cairnbook/upgrade_test.go` (a pre-0012 database upgraded, the first admin, the keys, the session purge, and two halves of the rollback: the backup is still the pre-0012 database, and a restore by the current binary migrates the copy back to version 12; the rollback with the old binary is not run by the test, since no old binary exists inside a test, and is step 6 of the check guide); the admin password reset now needs a ticked confirm box on the form, and a reset without it gets `400`; the "Upgrading to Accounts" section of `wiki/Upgrade.md` and DEPLOY's note on restoring with the old binary; and the check guide. Results of the exit check, all on 2026-12-22, and who ran what. (1) The operator's own run, on a throwaway server. Reported: 3.1, three keys; 3.2, the old server started (the browser sign-in was not reported); 3.4, the backup; 3.5, the upgrade; 3.6 and 3.7, every key owned by the first admin; 3.8, refused; 3.9, the new server listening; and the agent-key call after the upgrade (part of 3.11), which gave `200`. Not reported: the `200` at 3.3, against the old server (only the key's last-used time, set while the old server ran, is indirect evidence); 3.10, the old session ended; the browser parts of 3.11; and any of 4.1 to 4.4. (2) JavaScript off, a shortened set by the operator, reported "all good": with JavaScript on, the operator first made an admin user; then, with JavaScript off, the forced change, making and revoking an own key, a user's disable (unticked, then ticked), enable, reset (unticked, then ticked) and role change, a key move and revoke, and audit-trail paging. (3) An agent pre-check on a throwaway database: 3.1 to 3.11 and 6.1 to 6.10 passed, with 3.10 checked with curl; the agent-key `200` calls at 3.3, 3.11 and 6.5 were not run, because a deny rule blocks agents from reading key files, and the bad-key `401` was run. (4) An agent QA browser pass with JavaScript on: 4.1 to 4.11, 4.13 to 4.29 and the 320-wide check 5.3 passed with no defect found; 4.12 was not run. So nobody has a recorded `200` for 3.3, the agent key against the old server. Not run: guide step 7, the upgrade and rollback of a copy of a real pre-Accounts backup. The operator decided on 2026-12-22 to skip it, which reverses that morning's decision that it was required. So the exit-check item "the upgrade runs on a copy of a real database and rolls back from the backup" was not met, and M6.6 is closed by operator decision with that item not run. The real server went through migration 0012 on 2026-12-19 and was upgraded at the phase C (2026-12-21), D and E (2026-12-22) merges, without a rollback. Follow-ups from the QA, not done: a key session is not clearly labelled (the nav foot shows the key's name); the Keys page's "Move to…" menu offers owners that the server refuses (`409`); a moved key keeps its old owner's name; guide 4.10 asks for a password-change link that a key session's page does not have; and the guide needs a cue before 4.5 to check that the nav foot reads `root (admin)`. The original scope follows. One-way schema change, so a backup comes first. An upgrade guide in the style of [wiki/Upgrade.md](../wiki/Upgrade.md), with the steps in this order: back up, upgrade, run `cairnbook user add --admin`, sign in, review the keys. Existing keys, including agent keys deployed in `client.env` files and the operator and viewer keys, keep working through the upgrade; the first `cairnbook user add --admin` assigns every key without an owner to that admin, who can then reassign or revoke them (question 5), so no ownerless key survives it. Existing key sessions end at the upgrade (DESIGN §5.6.14 item 1, §5.6.10). An operator check guide, in the style of [M6R1-UI-CHECK.md](M6R1-UI-CHECK.md); it is [M66-ACCOUNTS-CHECK.md](M66-ACCOUNTS-CHECK.md), and the upgrade guide is the "Upgrading to Accounts" section of [wiki/Upgrade.md](../wiki/Upgrade.md) | The upgrade runs on a copy of a real database and rolls back from the backup; after the first admin is created no key has an empty owner, and an agent key taken from a `client.env` made before the upgrade still works; the operator runs the check guide on a test server, once with JavaScript on and once off, and every item passes; every UI session ends at the upgrade |

**The operator's answers (2026-12-15).** The operator accepted every
recommendation, and added rule 13. The question numbers are kept, since the phases
above refer to them.

1. **API-key sign-in for the UI once passwords exist.** Kept for a transition,
   and retired at M8 Roll-out, so no one is locked out at the upgrade and the
   shared-key path does not stay for good. Phases B, C and E are written
   subject to this answer.
2. **Admin.** A separate role that also holds operator powers.
3. **Agent keys.** Every key has an owner, so every call traces to a person and
   disabling a user ends their keys.
4. **Which key scopes each role may create.** The matrix: admin and operator may
   create `agent`, `operator` and `viewer` keys; viewer may create `viewer` keys
   only. A role change or a disable revokes keys outside the new role and ends
   the user's sessions (Phase D).
5. **Existing keys at the upgrade.** Every existing key is assigned to the first
   admin when `cairnbook user add --admin` is run, who can reassign or revoke
   them, so agent keys in `client.env` files keep working and no ownerless key
   survives.
6. **Lockout policy.** A per-account delay that grows with failures, plus a
   per-IP throttle; never a permanent lock. A server command clears a lockout or
   resets a password, as the recovery path. **Amended 2026-12-15 (DESIGN §5.6,
   question 8, option B):** a time-based lock still never lasts for good, but after
   100 failed password attempts in a row an account is put on hold, and only a
   password reset lifts a hold, from the admin page or with `cairnbook user
   reset-password`; `unlock` and the passing of time do not.
7. **Reset password.** A generated one-time password, shown once to the admin,
   valid for 24 hours and one sign-in, forcing a change at that sign-in.
8. **User session lifetimes.** 12 hours absolute and 2 hours idle. This also
   approves the DESIGN §5.5 values for user sessions.
9. **Two-factor sign-in.** TOTP, SSO and OIDC later, not in this milestone.
10. **Accounts is in v1 scope.** §7, the §3 preface and the Scope of v1 table
    now include it.
11. **Where the milestone sits.** M6 → M6.5 Token usage → M6.6 Accounts → M7
    Pilot. Phase A (design) may run alongside M6.5's build.
12. **Password policy.** A minimum of 12 characters; no breached-password check
    in v1.
13. **API keys never reach admin actions (new, from issue #330).** The user,
    role, password-reset and key-of-others actions need a signed-in password
    session. An API key, of any scope, is refused on every admin route. Phase A
    must carry this rule into the design, and phases A and D check it.

**Design notes for phases B to E (phase A, signed off by the operator on 2026-12-15).** The design is in DESIGN
§5.6 and §8 and CONTRACT §9 items 80 to 92. It left the rows above as they were, and found gaps in the exit checks
of phases B to E. Those gaps, the hold tests the operator's answers added included, were folded into the phase B to
E rows on 2026-12-18, at the start of phase B, before its build began (DESIGN §5.6.2, §5.6.3, §5.6.4, §5.6.6, §5.6.7,
§5.6.8, §5.6.9, §5.6.11). **The operator answered the nine questions on 2026-12-15 (question 7 no, question 8 option B,
question 9 (a)), and phase B builds the hold:** after 100 failed password attempts in a row an account is put on hold
(`run_failed_count`, `held_at`; a good sign-in resets the count and time never does), a hold is lifted only by a
password reset, from the admin page (phase D) or with `cairnbook user reset-password` (`unlock` and time do not lift
it, and `unlock` clears only the timed lock), a held account answers as a wrong password and writes `lockout.hold`,
and there is no clean-address pass. Question 1's answer (the last `X-Forwarded-For` entry, one proxy assumed) is for
phase B's address handling, and phase B also changes `docs/DEPLOY.md`. Question 9 (may a locked account's owner
change their password) was answered (a): the owner cannot, because the current-password check of a locked account goes against the dummy hash and is refused, as a held account's is. Phase B builds the text of DESIGN §5.6.8 as written. The nine questions,
with the operator's answers of 2026-12-15, are at the end of DESIGN §5.6.

### Scope of v1

V1 is what the pilot on one project needs, and nothing that only a product
needs.

| In v1 | Cut from v1 | Deferred (after roll-out) |
| --- | --- | --- |
| Tasks: brief, criteria, steps, journal, close policy (as built) | Local no-server mode | Scheduled classify, process, grade (Later) |
| Learnings proposed by agents; accept, reject, supersede by operators | `note_put` / `note_get` (long briefs go in `context`) | Per-harness plugins beyond the CLI (Later) |
| Directives: global, project, agent scope; cap of 12 per call and `review_by` (both M2) | `review_record` and the reviews table (a `review` event carries verdict and counts until a crew needs more) | Public releases, Homebrew, public marketplace (Later) |
| `recall` and `search` over tasks, learnings, directives | Path-scoped directives | Postgres store, vectors, graph, documentation ingestion |
| HTTP API, API keys with `agent` / `operator` / `viewer` scopes, TLS, body caps, `/healthz` | OKF export | Bishop crew pack (bishop-harness repo) |
| Web UI: Tasks, Learnings, Directives, Projects, Dashboard | Multi-organisation, SSO, hosting | |
| MCP adapter (server mode) and CLI with `--json` | | |
| Hooks: session-start, pre-compact, stop; `cairnbook enable --agent` | | |
| `cairnbook init`, `status`, `doctor`, `key`, `backup`, `export task`, `export project` | | |
| Token usage: counts and cost for each task, step, model and harness, with prices locked per task (M6.5, D43) | | |
| Accounts: users with passwords, an admin role, keys each owned by a person, self-service keys (M6.6, D44, answer 10) | | |
| | | Import from bishop-memory (Later, D42) |

Tool surface after the cuts: `task_current`, `task_start`, `task_get`,
`task_list`, `task_update`, `task_close`, `step_plan`, `step_add`,
`step_update`, `event_log`, `learning_add`, `learning_list`, `directive_list`,
plus `recall` and `search` as read tools. `event_list` folds into `task_get`
with `section: events`. That is 13 tools plus the read tools `recall` and
`search` (15 names).

### After v1

Nothing here is built now, and none of it is a commitment. Three habits during
v1 keep each of these cheap.

- **Postgres store.** All SQL stays in `internal/store`; `Search(query, filters)`
  is one store function; migrations are numbered SQL per backend; timestamps
  stay ISO text. A `store/postgres` package then passes the same conformance
  suite, and `cairnbook serve --db postgres://…` is the only user-visible change.
- **Vectors and graph.** Both sit behind `Search` and `recall`; the agent tools
  do not change. pgvector for embeddings; recursive queries or a graph extension
  for links between tasks, learnings and directives.
- **Documentation ingestion.** A `documents` table and a `cairnbook ingest` command.
  Documents are read-only knowledge, kept separate from agent-written learnings
  so the trust boundary stays clear.
- **Scheduled review loop (Later).** Classify, process and grade as
  recommendations only, once the daily human review is routine and the
  dashboard shows the backlog is stable.

## 4. What Bishop needs from Cairnbook

Bishop's crew pack is bishop-harness's work, not this repository's. Cairnbook
must provide, by M5:

- every operation Bishop's lifecycle uses: brief, plan, steps with
  attempts and assignees, reviews with verdicts, journal, findings, patterns,
  agent notes, directives by agent role, close with lessons and mistakes;
- a close policy strong enough to replace `completion-gate.sh` (DESIGN.md
  §3.7);
- directive scope `agent`, so a rule can target the reviewer role only;
- tool names confirmed live, so the crew's `tools:` lines can name them.

What bishop-harness then does, for the record: drop its `state/`,
`missions/`, `findings/` and `reference/` folders, the state-continuity and
completion-gate hooks, the reconciler wrapper and the connect script; rewrite
its lifecycle doctrine in terms of Cairnbook's tools; become a plugin that
depends on `cairnbook`; keep `workspace/` for scratch and QA evidence, and keep
`qa-guard.sh` as a plugin hook scoped to Ripley.

## 5. Migration from bishop-memory

Deferred (D42). Cairnbook starts clean, and nothing is imported in v1. The
mapping below stays as the design for an import, if the operator asks for one
later.

### 5.1 Mapping

| bishop-memory | Cairnbook |
|---|---|
| `harnesses.name`, `missions.harness` | `projects.name`, `tasks.project` |
| `missions` | `tasks`: id kept as it is; status `not-started`→`open`, `in-progress`→`active`, `blocked`→`blocked`, `complete`+`done`→`done`, `complete`+`failed`→`failed` |
| `documents` of kind `brief` | `tasks.goal` and `context` where they can be found, and the whole brief as a note |
| `documents` of kind `debrief` | a note; the structured parts come from the tables below |
| `mission_steps` | `steps`: `position` from the step number (`7a` sorts after `7`); status mapped |
| `flight_recorder` | `events`: kind from the event word (`step-sync`→`finished`, `blocked`→`blocked`, others→`note` with the word kept in `data`) |
| `mission_criteria` | `task_criteria` |
| `mission_lessons` | `task_lessons` (`similar-mission`→`similar-task`, `reuse-step`→`reuse`) |
| `agent_mistakes` | `task_mistakes` |
| `mission_deliverables` | `task_files` with role `deliverable` |
| `findings` | `learnings` kind `finding`; `approved`→`accepted`, other statuses kept |
| `patterns` | `learnings` kind `pattern` |
| `service_records` | `learnings` kind `agent-note` |
| `directives` | `directives`, scope `global` unless the source names a harness |
| review verdicts, parsed at import from reviewer steps' notes and summaries with bishop-memory's `internal/review` rules (it stores no review table) | `review` events (M6); the reviews table is cut from v1 |
| `mission_grades`, triage tables | carried in Later, when those tables exist |
| `crew` | not carried; agent names live on rows |
| workspace documents | not carried; scratch stays where it is |

### 5.2 Coexistence

bishop-memory and the live harnesses keep running unchanged while Cairnbook is
built. Nothing in this plan writes to bishop-memory's database or to any
harness. The import reads a copy.

### 5.3 Cut-over

The cut-over is milestone M8 (Roll-out). Before it:

1. A new test project uses Cairnbook from M2, once `cairnbook serve` runs (D19).
2. No history is imported (D42). bishop-memory keeps its history, read-only
   after cut-over, and Cairnbook starts clean.

In M8:

3. Each harness moves when its crew pack or instructions are ready, between
   missions, never during one. bishop-memory stays read-only for that harness
   afterwards.
4. bishop-memory's nightly classify, process and grade runs are switched off.
   Not before: they must not break while any harness still writes to
   bishop-memory.
5. bishop-memory is archived when no harness writes to it.

Rollback at any step: the harness goes back to its bishop-memory
configuration. Tasks recorded in Cairnbook in the meantime can be exported as
Markdown with `cairnbook export`.

## 6. Engineering rules

From what went well and badly in bishop-memory:

- **Rules live in `core`.** A rule enforced in a handler, a hook or a doctrine
  file is a rule that a second path will miss. The conformance suite is the
  gate.
- **No SQL in handlers.** bishop-memory's handlers carry inline SQL, and its
  typed store was left as a placeholder. Cairnbook starts with the store typed.
- **Every tool result is read by a model.** Keep it small, paged and
  readable. Test the size of `task_current` on a large task.
- **Tests before code for each tool**, through the conformance suite.
- **Mutation testing**: phase 2 uses Gremlins (`make mutation`) on `core` and
  `store`. A Bishop default, awaiting the operator's ratification; bishop-memory's
  harness was the reference only.
- **No silent defaults for identity.** A missing project is an error that
  says how to fix it.
- **Docs are dated.** Status lines carry a date, and claims carry evidence,
  as in bishop-memory's plans.

## 7. Risks

- **Rebuilding more than needed.** Version 1 is the scope of M1 to M8 in §3, with
  M6.5 and M6.6 between M6 and M7: a
  central server, the web UI and dashboard, hooks and the CLI, the plugin, the
  learnings review, token usage, accounts, and the pilot and roll-out. The import is Later (D42). The review loop is Later. Anything not in
  DESIGN.md §4 waits for a reason.
- **Losing hard-won behaviour.** bishop-memory's tests encode bugs already
  found: the mission-id extraction rule, the unknown-status warning, the
  N/A grade, the FK guards in grade rebuilds. Later work, the import included,
  goes through those tests and carry each one that still applies.
- **Two systems at once.** Until cut-over the operator watches two services.
  Keep the overlap short by moving harnesses soon after the pilot (M7).
- **Plugin facts change.** Tool naming for plugin servers and the subagent
  wildcard form are inferred, not documented. M5 confirms them live. Re-read
  the Claude Code plugin pages before M5 and before any public release (Later).
- **Concurrency on one database.** Several processes on one SQLite file are
  safe in WAL mode, but busy errors must surface as a retry, not a lost write.
  Phase 2 tests it. Local mode, which first raised this, is cut by D11.

## 8. Decisions

**Adopted 2026-10-27 by the operator: D1–D10, each as recommended.** D10's
order was the phase order that §2 and §3 then gave. Plan v1 (2026-10-30)
replaces that order with the milestones in §2 and §3. D11–D18 come from Plan
v1's decisions table, D19 from issue #71, D20 from issue #78 and D21 from issue
#109, D22 from issue #72, D23 to D25 from the operator's decisions of
2026-11-03 (D24 from issue #82, D25 from issue #143), and D26 from Bishop under
the operator's veto, the same day.

- **D1. Vocabulary: "task".** Bishop says mission; Cairnbook says task, which
  every harness understands. Bishop's doctrine can keep its word.
  *Recommended.*
- **D2. Local mode with no daemon.** `cairnbook mcp` opens a local SQLite file
  when no server is configured. The alternative is always running
  `cairnbook serve`. *Recommended: local mode, because it makes the first install
  one step.* **Superseded by D11** (Plan v1, 2026-10-30); kept as the record.
- **D3. One `learnings` table** for findings, patterns and agent notes, with
  a `kind`. The alternative is three tables, as in bishop-memory.
  *Recommended: one table; they share a lifecycle and the review page.*
- **D4. Task ids `task-YYYYMMDD-NN`**, a global daily sequence as in
  bishop-memory, so ids stay unique across projects and imported mission ids
  keep their own form. *Recommended.*
- **D5. Step positions, not step numbers.** Display numbers are computed.
  *Recommended.*
- **D6. One binary `cairnbook`** with sub-commands, rather than separate server
  and adapter binaries. *Recommended.*
- **D7. The project file is `.cairnbook.toml`** at the project root.
  *Recommended.*
- **D8. The review loop waits for phase 8.** Version 1 has no scheduled
  agents. *Recommended.* **Superseded by D17** (Plan v1, 2026-10-30); kept as
  the record.
- **D9. Local marketplace first**, public after a review of the plugin's
  hook text and install guide. *Recommended.*
- **D10. Build from the outside in**, in the order in §2: contract, core,
  MCP, plugin, server, UI, migration, review loop. *Recommended; confirmed
  by the operator 2026-10-27.* **Superseded by the M1–M8 order in §2**
  (Plan v1, 2026-10-30); kept as the record.

Plan v1 (2026-10-30) adds D11–D18. Each row names what it replaces and why.
D2, D8 and D10 are marked superseded above; the other rows replace something
that is not a numbered decision here, and the table says what.

**Adopted 2026-10-30 by the operator (Plan v1): D11–D18.**

- **D11. Central server only.** `cairnbook mcp` and the CLI require a `server` in
  `.cairnbook.toml` or `CAIRNBOOK_SERVER`; no local database path for clients.
  *Replaces D2 (local mode). Why: one place to look and back up; one backend to
  test; the first users are a team, not one developer.*
- **D12. SQLite stays, behind `Service` and `store`.** Postgres is a second
  `store` package later, gated by the conformance suite. *Replaces: nothing.
  Why: already built and passing; vectors and graph are not v1.*
- **D13. Three key scopes:** `agent` (tools), `operator` (decisions,
  ratification), `viewer` (read-only UI and dashboard). *Replaces DESIGN.md §8's
  two agent and operator scopes plus admin. Why: some people need to look
  without being able to change anything.*
- **D14. Two agent surfaces.** MCP for Claude Code; a CLI over the same HTTP API
  for every other harness. *Replaces: nothing. Why: no per-harness plugin work
  in v1; bash is enough.*
- **D15. Hooks on `session-start`, `pre-compact` and `stop`,** installed by
  `cairnbook enable --agent`. *Replaces DESIGN.md §4.1, session-start only. Why: a
  task loop must survive compaction.*
- **D16. Directives returned per call are capped at 12,** ranked agent >
  project > global, then newest. Each has a `review_by` date, 90 days by
  default. *Replaces: nothing. Why: instruction-following degrades as rules pile
  up; a cap forces retirement.*
- **D17. No scheduled review agents in v1.** The review loop moves to Later; the
  operator reviews proposed findings daily from the UI. *Replaces D8 (already
  deferred). Why: token cost and oversight; the UI is the loop.*
- **D18. Repo, binary and plugin are named `cairn`.** Superseded by D38. The category line is
  "operating record for coding agents". *Replaces "cairn-memory". Why: "memory"
  invites the wrong comparison and hides task state and directives.*

**Adopted 2026-10-30 by the operator (issue #71): D19.**

- **D19. M1 builds no network listener in the shipped binary.** `internal/api` lands in M1 as
  handlers only (decode, call `core`, encode). `internal/client` is tested
  against an in-process `httptest` server, bound to loopback for the life of
  the test; the shipped binary has no listener. `cairnbook serve` (the listener, TLS,
  keys and scopes) is M2, and the live Claude Code run against `cairnbook serve` on
  another machine moves to M2's exit check (#19). M1's exit check is an MCP
  stdio test over that in-process server. *Replaces the M1 exit check against
  a live `cairnbook serve`, which M2 builds (§10). Why: a server reachable from
  another machine with no keys or TLS must never exist, even briefly, so the
  shipped M1 binary has no listener.*

**Adopted 2026-10-31 by the operator (issue #78): D20.**

- **D20. TLS is optional in `cairnbook serve`.** `cairnbook serve` takes optional
  `--tls-cert` and `--tls-key`. It binds loopback by default. It refuses a
  non-loopback bind without TLS unless `--behind-proxy` is given, so a proxy
  that terminates TLS is a choice the operator makes, not a default. [DEPLOY.md](DEPLOY.md)
  documents both setups. *Answers the open question in §10 on TLS.*

**Chosen by Bishop under the operator's veto, 2026-10-31 (issue #109): D21.**

- **D21. The HTTP wire form is strict, and its versions are defined.** A request
  key must match its field name in case, and a key given twice is refused. A
  body with content must be `application/json`. A path that is no call is
  `no_route`, a `404`. A missing entity stays `not_found`. DESIGN §5.4 states
  the versioning rule: upgrade servers before clients, and what counts as a
  breaking change. `step_add` and `step_update` keep their assignee field on the
  MCP surface, as CONTRACT §3 names it. *Replaces the unsettled form that M1
  left open (issue #109).*

**Operator decision, 2026-11-03 (issue #72): D22.**

- **D22. `cairnbook export project` is placed in M4 Hooks + CLI.** Operator decision,
  2026-11-03 (issue #72).

**Operator decision, 2026-11-03: D23.**

- **D23. Web UI sign-in.** The key is pasted once, on a sign-in page. The server
  creates a session: a random token, stored only as its hash, with an expiry. The
  browser holds a cookie that is `HttpOnly` and `SameSite=Strict`, and `Secure`
  whenever the server serves TLS or runs with `--behind-proxy`. The session's role
  comes from the key's scope, and an agent key is refused at sign-in. Every form
  that writes carries a CSRF token. Pages are rendered on the server with
  `html/template` and need no JavaScript, and every page is sent with security
  headers. The key is never stored in the browser, and revoking a key ends its
  sessions at their next request. [DESIGN.md §5.5](DESIGN.md#55-the-web-ui)
  gives the detail.

**Operator decision, 2026-11-03 (issue #82): D24.**

- **D24. Viewers see every page.** A viewer sees every page of the web UI,
  including proposed learnings, read-only. Answers the open question in §10 on
  viewers.

**Operator decision, 2026-11-03 (issue #143): D25.**

- **D25. Migration 0005 keeps its backfill.** Every active directive's `review_by`
  is 90 days after the upgrade runs, not after its ratification, so the upgrade
  expires no directive. [CONTRACT.md §8](CONTRACT.md#8-operator-calls) gives the
  upgrade note.

**Chosen by Bishop under the operator's veto, 2026-11-03: D26.**

- **D26. Directives are reaffirmed in place.** The directive page reaffirms a
  directive through a new operator call, `DirectiveReaffirm`, which sets its
  `review_by` in place and writes a `directive_reaffirmations` row. It does not retire and ratify
  again. The code, the rule and the link to the source learning are kept. Each
  reason is in [DESIGN.md §5.5](DESIGN.md#55-the-web-ui), and the call is in
  [CONTRACT.md §8](CONTRACT.md#8-operator-calls). *Replaces: retire and ratify
  as the way to reaffirm. That route still works.*

**Operator decision, 2026-11-06: D30 and D31.**

- **D30. The CLI sends no empty step reference.** An absent `--after` means last
  and an absent `--step` means the task, so no flag carries an empty reference.
  The three conformance cases that check the server refuses one
  (`step/empty_ref_is_invalid`, `event/step_refs_must_name_a_step` and
  `task_get/bad_paging_refused`) stay deferred through the CLI for good. They
  pass against the local service and over HTTP (issue #198).
- **D31. `cairnbook learning list` lists one project.** The CLI does not offer
  `all_projects`; operators read across projects in the web UI or over MCP. The
  cases `learning/operator_decides` and `web/learning_all_projects_for_readers`
  stay deferred through the CLI for good (issue #199).

**Operator decision, 2026-11-07: D32 and D33.**

- **D32. Agents may log review events.** CONTRACT §9 item 39 is adopted, and
  item 6 now bars only `started`, `finished` and `close` (issue #219).
- **D33. The CLI carries no viewer role, client name or session.** The cases
  `identity/viewer_first_read_is_not_found`, `identity/client_name_refused` and
  `identity/session_name_refused` stay deferred through the CLI for good.
  Changing that would change the CLI's identity model, which is a larger
  decision (issue #220).

**Operator decision, 2026-11-17: D34 to D37.**

- **D34. The plugin and `cairnbook enable --agent claude-code` are alternatives.**
  The Claude Code plugin is the recommended route for Claude Code.
  `cairnbook enable --agent claude-code` checks whether the cairnbook plugin is enabled
  in Claude Code settings. If it is, enable says so and does not add its own
  hooks. Otherwise it behaves as §4.1 and §5 describe. The check is built and
  not released yet (issue #193).
- **D35. The session-start hook no longer asks for `task_current`.** The block
  already carries the active task, its current step and its next action, so
  the hook text drops the call. The skill's task loop step 1 becomes: the
  session-start block carries the active task; call `task_current` only if the
  block is missing or you need more. The M4 hand-check rule stays as written
  (issue #206).
- **D36. The API key lives only in `~/.config/cairn/client.env` or
  `CAIRN_API_KEY`.** The plugin's `plugin.json` has no `userConfig` `api_key` and
  no `server`. The server comes from each project's `.cairn.toml`. DESIGN §6.1
  is amended to match. Superseded in its names by D38.
- **D37. `CAIRN_HOME/bin` is dropped.** `cairn-launch` looks for `cairn` on PATH,
  then in `~/.local/bin`. If it finds neither, it exits non-zero and prints the
  one-line install command. Epic #20 and issue #23 get decision comments when
  the M5 pull request is opened. Superseded in its names by D38.

**Operator decision, 2026-11-27: D38.**

- **D38. The tool is named Cairnbook.** The binary, the MCP server, the Claude
  Code plugin and its marketplace are `cairnbook`; the environment variables are
  `CAIRNBOOK_*`; the project file is `.cairnbook.toml`; the key file is
  `~/.config/cairnbook/client.env`; the caller headers are `X-Cairnbook-*`. The
  old names are still read when the new ones are missing, so an install made
  before the rename keeps working (wiki Upgrade). API keys issued under the old
  name (prefix `cairn_`) keep working, since the stored hash is of the whole key;
  new keys are issued with prefix `cairnbook_`. The repository and the Go
  module keep `cairn-memory` until the operator renames the repository to
  `cairnbook`. The `cairn-roadmap` and `cairn-milestone` markers keep their
  names, since the bootstrap script finds issues and milestones by them, and so
  does the Cairn Memory Roadmap board until the operator renames it. The
  picture stays: a cairn is stones stacked on stones, so what came before
  supports what comes after. *Replaces the names in D18, and answers #98 and
  #99. Why: another project already uses the name cairn-memory.*
- **D38, done 2026-11-30.** The repository is `djm56/cairnbook`, the Go module
  is `github.com/djm56/cairnbook`, and the board is the Cairnbook Roadmap.
  GitHub redirects the old `cairn-memory` URLs. The `cairn-roadmap` and
  `cairn-milestone` markers keep their names.

**Operator decisions, 2026-12-04: D39 and D40.**

- **D39. The Carbon 3 web UI is milestone M5b, run beside M5.** M5b restyles
  the M3 web UI in Carbon 3 (Trailhead). It changes `internal/ui`, its embedded
  static files, the `/ui/` headers and the docs, and nothing in core, the
  store, the API or CONTRACT.md. It may run while M5's exit check waits, and it
  closes before M7, so the pilot uses the new UI. M5b is outside the build
  order of §9: the status line and the `cairn-milestone` marker keep naming M5
  until M5's exit check passes, and M5b's progress is on its own GitHub
  milestone. The browser key pages, browser key creation and first-run setup
  that the prototype also shows are not part of M5b; each is its own issue in
  Later. *Why: the pilot uses the web UI every day, and the port needs no new
  behaviour.*
- **D40. The web UI may load one first-party script.** `/ui/static/app.js`,
  embedded like the stylesheet, adds the `⌘K` palette, the `?` help drawer,
  tooltips and motion. It never fetches, never writes browser storage, and
  never sends a request a form could not send: the palette submits to
  `/ui/search`. Every page and every action works with the script off, and the
  tests check the no-script path. The Content-Security-Policy gains
  `script-src 'self'` and `font-src 'self'`; inline script, `eval`,
  `connect-src` and other hosts stay refused. *Replaces "needs no JavaScript"
  in DESIGN §5.5 from M5b. Why: the help and the palette make the UI easier to
  learn, and progressive enhancement keeps the no-script guarantees.*

**Operator decision, 2026-12-07: D41.**

- **D41. Auto-track: the hooks steer every session to record its work as a
  Cairnbook task (#299).** Two hooks join D15's three, in the plugin and in
  `cairnbook enable`: `UserPromptSubmit` runs `cairnbook hook prompt-submit`,
  and `PreToolUse`, matched on `Write|Edit|MultiEdit|NotebookEdit`, runs
  `cairnbook hook pre-tool-use`. `cairnbook mcp` sends the task loop as its
  server instructions, and the session-start block with no task says what to do
  before work. The `track` key of `.cairnbook.toml` sets the level per
  project:
  - `nudge`, the default, adds one line to every prompt: the active task, or
    that work starts with `recall` and `task_start`;
  - `enforce` also denies a file-changing tool while no task is active;
  - `off` keeps both hooks quiet.
  
  Every hook fails open: a slow or unreachable server, or a bad `track` value,
  never blocks a prompt or a tool. Blocking the `Stop` hook waits until its
  loop guard is confirmed. Built in M6. *Why: a plain prompt with the plugin
  installed often did no Cairnbook work, since the skill only suggests the loop.*

**Operator decision, 2026-12-08: D42.**

- **D42. Cairnbook starts clean; the bishop-memory import moves to Later.**
  Nothing is imported from bishop-memory in v1. M6 is renamed M6 Learnings
  review and holds the work it already carried: the learnings review (#307)
  and auto-track (#299, D41). The import epic (#29) and its issues (#89, #90)
  move to Later, and the mapping in §5.1 stays as their design. In M8,
  bishop-memory is set read-only and archived with its history in place.
  *Why: the operator wants Cairnbook to be a clean environment; the history may
  be imported at a later stage.*

**Operator decisions, 2026-12-14 and 2026-12-15: D43 and D44 (adopted).**

- **D43 (adopted, operator decision 2026-12-15, #325, 8a). Token usage is milestone
  M6.5, built in three phases.** On 2026-12-14 the operator decided that token
  tracking is not part of M6's exit check. The 8a spike (issue #325,
  [TOKENS-SPIKE.md](TOKENS-SPIKE.md)) showed the plugin's hooks can count tokens
  from the Claude Code transcript, once for each message id, and send counts only.
  The design is DESIGN §3.8, §4.1, §5.5 and §9, and CONTRACT §4, §8, §8.1 and §9
  items 64 to 79. The build is M6.5, after M6 and before M6.6 and M7, in phases 8b
  (store, API, core), 8c (plugin collector) and 8d (web UI), in that order, each
  with its exit check (§3). Only counts leave the machine: never transcript text, a
  path, a prompt, or tool data. Cost comes from an operator-edited price table.
  The operator's answers to the fourteen questions of DESIGN §9: `usage` is on by
  default; USD only, exact model names; a subagent's usage counts toward its
  parent's active step, split by agent type; usage with no task is kept as
  "unattributed"; every row is kept in v1 (revisit at about a million rows); a
  viewer sees tokens and cost; `harness` holds the client's name, not the agent's;
  a fifth hook registration on `PreToolUse` for `step_update` and `task_close`; the
  collector writes as the reserved name `usage-collector` when `CAIRNBOOK_AGENT`
  is unset, the one named exception to CONTRACT §1.1; two sessions at once is an
  accepted limit in v1; phase 8c checks a real resumed session before relying on
  message-id de-duplication; the offset is a small file on the machine; clocks as
  drafted; `server_tool_use` and the `api-request` and `cost-state` lines are not
  priced in v1. **The price lock (the operator's requirement, 2026-12-15):**
  pricing may change and new models appear, so the price is locked per task and
  associated with it, and a later change never changes a price already used. A
  task's price for a model is locked the first time usage of that model is
  attributed to it (or, with no price then, when a price is first added); a lock
  never changes; usage with no task keeps the price it was recorded with; there
  is no re-lock in v1, so a wrong price is corrected by a new price row that
  affects only later locks. This replaces the first draft's cost at read time
  from the price in force at the message's time. The moment of the lock, the
  handling of an unpriced model, the per-row price for usage with no task and the
  absence of a re-lock are the shape the orchestrator proposed to the operator on
  2026-12-15, open to change by the operator. The table
  (`task_price_locks`) and its columns are the design's choice. The refusal of a
  future `effective_from` (a v1 limit: a vendor's price change is entered on its
  day) and of a backdated row older than the model's latest are operator-approved
  (2026-12-15, after #332). 8b is built (PR #334), 8c is built, and 8d is built, with the operator's check of its three pages still to do (see §3). The status line and the `cairn-milestone` marker
  are not moved by these items and follow §9's rule.
  *Why: the operator wants token use and cost per task, step, harness and model,
  without any transcript text leaving the machine, and costs that do not move
  when prices do.*
- **D44 (adopted, operator decision 2026-12-15, #330). People, not shared keys:
  users with passwords, and keys they own. Milestone M6.6 Accounts.** The web UI
  signs a person in with a username and password, and an admin creates the users.
  Each user makes, names and revokes their own API keys, and the scopes a key may
  have depend on its owner's role by a matrix. The milestone and its five phases
  are in §3, Accounts milestone. The operator's answers (§3, questions 1 to 12,
  all as recommended, and rule 13): API-key sign-in stays for a transition and is
  retired at M8; admin is a separate role that also holds operator powers; every
  key has an owner; admin and operator may create `agent`, `operator` and
  `viewer` keys and viewer `viewer` keys only; existing keys go to the first admin
  at `cairnbook user add --admin`; a growing per-account delay plus a per-IP
  throttle, never a permanent lock but for a hold after 100 failures in a row that only a
  password reset lifts, from the admin page or with `cairnbook user reset-password` (amended 2026-12-15), with a server command to clear a lock; a reset is
  a generated one-time password, shown once to the admin, valid 24 hours and one
  sign-in, with a forced change; sessions last 12 hours absolute and 2 hours idle;
  TOTP, SSO and OIDC later; Accounts is in v1; the order is M6, M6.5, M6.6, M7,
  and phase A may run alongside M6.5's build; passwords are at least 12
  characters, with no breached-password check in v1; and, new from issue #330,
  API keys never reach admin actions, which need a signed-in password session.
  *Why: an audited multi-user pilot needs to know which person did what, and to
  end one person's access alone; shared keys cannot do either. Changes: D23's
  key-based UI sign-in (the key is pasted once on the sign-in page) is replaced by
  password sign-in, with the key path kept for a transition until M8. D13's three
  scopes stay for keys.*

## 9. Project management

- **Milestones** are the rows of the milestone table in §3: M1 to M8, M5b, M6.5,
  M6.6, and Later. Each has a GitHub milestone of the same name. M5b runs beside M5
  and is outside the build order for the status line (D39). M6.5 and M6.6 are in
  the build order, between M6 and M7 (D43, D44); the GitHub milestones and
  roadmap issues for them are created by `scripts/github/bootstrap.sh --apply`,
  which the operator runs. Phases 0 to 2 are
  history; their milestones and labels stay as they are.
- **`.github/roadmap.json`** holds copies of each milestone's exit check, and
  the issues that §3 and the Plan v1 issue list name. Change §3 and
  roadmap.json together.
- **Milestone shape.** Each milestone is written Quick read first (Goal, Status,
  Exit check, Next action), then the detail, in PROGRESS.md and in its GitHub
  milestone description. The milestone descriptions in `.github/roadmap.json`
  should carry the same shape when that file is next edited; this is not yet
  done.
- **Board, labels and bootstrap.** The labels (`m1` to `m8`, `m5b`, `m6.5`,
  `m6.6`, `later`; the new two follow the lower-case form of `m5b`), the
  Projects board and the roadmap issues are set up by
  `scripts/github/bootstrap.sh`. It is a dry run by default. `--apply` fills
  what is missing and never changes what a person set. The operator runs
  `--apply`.
- **Wiki.** The GitHub wiki is published from `wiki/` in this repository.
- **Status.** The status line appears in README.md, in this file, in
  docs/DESIGN.md, and at the top of each `wiki/*.md` content page. The
  `cairn-milestone` marker appears in README.md and in this file, and
  `scripts/check-docs.sh` checks that the two agree. docs/CONTRACT.md's line
  states the contract's own state (draft or approved), not a milestone. The
  status lines and the marker name only the milestone that is current, and
  whether its exit check has passed. The current milestone is the lowest
  milestone in build order whose exit check is not recorded as passed. The
  status lines and the marker change together, and only when a milestone's exit
  check passes, so they cannot go stale between exits. They never carry pull
  request numbers or merge state. Live progress (pull requests, issues, merges)
  is on the [milestones](https://github.com/djm56/cairnbook/milestones) and
  the [Cairnbook Roadmap
  board](https://github.com/djm56/cairnbook/projects).
- **Progress mirror.** [PROGRESS.md](../PROGRESS.md) at the repository root is
  the offline mirror of live progress. GitHub stays the place for live progress:
  the milestones, the issues and the board. A pull request that closes an issue,
  passes an exit check, records a decision or opens a milestone updates
  PROGRESS.md in the same pull request. If the two disagree, GitHub wins
  and PROGRESS.md is fixed. The status line and the marker are not part of this
  mirror and keep the rule above.

## 10. Open questions

- [ ] Pilot project and the two developers (M7).
- [x] Accounts milestone (D44): the twelve questions in [§3, Accounts
  milestone](#accounts-milestone-m66-operator-approved-2026-12-15-not-built).
  **Answered 2026-12-15 (D44):** all as recommended; it is in v1 and sits before
  M7 (M6.6); API keys never reach admin actions (rule 13).
- [x] Token usage (D43): the fourteen questions of DESIGN §9. **Answered
  2026-12-15 (D43):** as recorded there, with the per-task price lock added; M6.5.
- [ ] A second operator besides the first, so that daily review does not
  depend on one person.
- [x] Does the proxy in front of the server terminate TLS, or does `cairnbook serve`
  carry certificates? **Answered 2026-10-31 (D20, #78):** both. `cairnbook serve`
  carries optional certificates, and refuses a non-loopback bind without TLS
  unless `--behind-proxy` is given.
- [x] Do viewers see proposed learnings, or only ratified directives?
  **Answered 2026-11-03 (D24, #82):** viewers see every page, proposed learnings
  included, read-only.
- [x] Keep one name, or give the tool a separate internal name? **Answered
  2026-11-27 (D38):** one name, Cairnbook.
- [x] Rename now (one PR, before M1) or after M8? **Answered 2026-11-27 (D38):**
  the tool is renamed to Cairnbook before the M7 pilot. The repository and the
  Go module follow when the operator renames the repository.
- [x] M1's exit check runs against `cairnbook serve`, which M2 builds. Does M1 move
  `internal/client` and a serve skeleton into M1, or does it test against an
  in-process test server? **Answered 2026-10-30 (D19, #71):** M1 tests against
  an in-process `httptest` server. M1 adds no listener to the shipped binary and no `cairnbook serve`. The
  live run against `cairnbook serve` on another machine moves to M2's exit check (#19).
