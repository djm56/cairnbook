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

*From M6.6 on, this order was replaced on 2026-12-22 by the adopted order below (D46).*

M6 was the import from bishop-memory until 2026-12-08. The import moved to
Later, and M6 now holds the learnings review and auto-track (D42).

M6.5 Token usage (#325, D43) and M6.6 Accounts (#330, D44) were approved by the operator on 2026-12-15, in this
order. M6.6 is built in its five phases: phase B (the users store, core sign-in, the account actions and the server commands) is built, and phase C (the web sign-in, the account page and self-service keys) is built, with password sign-in on in the server; phase D (the admin pages) is built and merged (#350); phase E (the upgrade test, the upgrade guide, the operator check guide and the reset confirm box) is built and merged (#351, 2026-12-22), and M6.6 was closed by operator decision on 2026-12-22 with its exit check not fully met: step 7 of the check guide was not run, the JavaScript-on page checks were run by an agent QA pass, not the operator, JavaScript off was a shortened set, no `200` was recorded for 3.3 (the agent key against the old server) or for 6.5 (the agent key after the rollback), and 4.12 was not run (see row E of the Accounts milestone below). M6.5 is built: phases 8b (the store, API and core), 8c (the plugin collector) and 8d (the web UI); the operator's check of the three pages of 8d is still to do, after the merge. M6.5 holds the three token phases 8b, 8c and 8d. M6.6 holds the five Accounts phases
A to E, and its phase A (design) may run alongside M6.5's build. Neither is part of M6's exit check. M5b stays
outside the order, as D39 set it.

**Adopted order (operator-approved 2026-12-22, D46; D45 to D53 in §8).** The
operator asked on 2026-12-22 for a tidier UI, a scheduled AI review of learnings
and directives, add-ons, care of the SQLite database, and PostgreSQL. The operator
adopted D46, the order below, on 2026-12-22. None of the new milestones is built.
*Dated note, 2026-12-22: until then the order above was the adopted one and this
order was proposed. "After the pilot" stays proposed, because question 7 of §10 is
open. D47 to D53 and the other open questions stay proposed.* *Dated note, 2026-12-23:
the operator then adopted D50, D51 and D53 as written, and answered question 5 (by D51)
and question 10; D47 to D49, D52 and the other open questions stay proposed.* *Dated note,
2026-12-24: the operator adopted D47, D48 and D49 as written, adopted CONTRACT items 93 to 98 (item 99 is
superseded by item 108), and answered questions 2, 3 and 4. D52 and the other open questions (1, 6, 7, 9
and 11, and item 11 of M6.8) stay proposed or open.* *Dated note, 2026-12-28: the operator
adopted D52 (PostgreSQL) as written and answered question 6; item 11 of M6.8 was accepted the same day, to be
built at the end of M6.8. Questions 1, 7, 9 and 11 stay open.*

```
M6.6 Accounts → M6.6b UI fit and finish → M6.7 Database care
  → M6.8 Add-ons and AI review → M7 Pilot → M8 Roll-out
  → After the pilot → M9 PostgreSQL → Later
```

- **What changes.** Three milestones sit between M6.6 and M7 (M6.6b, M6.7, M6.8).
  "After the pilot" and M9 sit after M8. This moves the scheduled review loop and
  Postgres out of Later, whose row says "Opened only after M8". The scheduled
  review also replaces part of D17 (see D47). The enterprise, multi-client idea
  stays parked: no workspace or tenant concept is planned or added to the schema.
- **Why this order.** M6.6b is small and its pages (Admin, Account, Tasks) are the
  ones the operator uses every day. M6.7 protects the data before the pilot
  writes more of it. M6.8 clears the review backlog (59 proposed learnings were
  reported waiting on 2026-12-22, a live figure not checked here) and helps M7's "every finding decided within 48 hours".
  Postgres needs a stable schema and real use first, so it follows M8.
- **Risk, stated plainly.** M5, M5b, M6 and M6.5 have no passed exit check, and
  M6.6 was closed by operator decision on 2026-12-22 with its exit check not fully
  met (§3, row E). M5b is outside the build order (D39). Building four more
  milestones on top of checks nobody has passed means a fault found later in M5 to
  M6.6 is found under more code. **Recommendation: the operator runs the
  outstanding checks before M6.7 starts.** The pages M6.6b changes (Tokens, Admin,
  Account) are the ones the M6.5 8d and M6.6 checks look at, so run those two
  after M6.6b and check each page once. The other checks can run now. Whether to
  run them first was open question 10 in §10; **the operator answered on 2026-12-23:
  start M6.7 now, and the outstanding exit checks run alongside, not as a gate.** The
  risk above stands.
- **The status line and marker do not move.** They stay at M5 until M5's exit
  check passes (§9). `scripts/check-docs.sh` line 90 accepts only M1 to M8, M6.5,
  M6.6 and Later as a marker value, so it must also accept the new names before the
  marker can ever name one.

The Plan v1 order replaces the phase order adopted as D10 on 2026-10-27 (see §8).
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
| M6.6 Accounts | New (#330, D44, operator-approved 2026-12-15) | **Operator-approved 2026-12-15 (D44); phase B built (#341, merged as #348), phase C built (#342, merged as #349), phase D built (#343, merged as #350) and phase E built (#351, merged 2026-12-22 as 0dce707). M6.6 is closed by operator decision on 2026-12-22; the exit check was not fully met: step 7 (the upgrade and rollback of a copy of a real database) was not run, the JavaScript-on page checks were run by an agent QA pass, not the operator, JavaScript off was a shortened set, no `200` was recorded for 3.3 (the agent key against the old server) or for 6.5 (the agent key after the rollback), and 4.12 was not run (row E has the record).** Users with passwords, an admin role, keys each owned by a person, and self-service keys, in five phases A to E, detailed under Accounts milestone below: A design and sign-off, B store and core, C UI sign-in and self-service keys, D admin pages, E migration and operator check. API-key sign-in stays for a transition and is retired at M8. Phase A may run alongside M6.5's build | Each phase's exit check passes (below): the design signed off in writing; users, roles, owned keys and the audit trail in the store; sign-in, session and self-service keys in the UI, with CSRF and origin checks on every form; admin pages; an API key of any scope refused on every admin route; the upgrade run on a copy of a real database and rolled back from the backup; and the operator's own run of the check guide, with JavaScript on and off |
| M6.6b UI fit and finish | New (D45, D46; **operator-approved 2026-12-22; items 1 to 5 built, exit check met with operator decisions on 2026-12-23: items 1, 2, 3 and 5 merged (PR #357, e4684ca, and PR #359, 634556a, both 2026-12-23), item 4 merged in PR #361 (merge eeb305e, issue #360); the evidence and the operator's decisions are in the M6.6b section below; M6.6b closed 2026-12-23**) | Form spacing, Admin pages in cards with a section nav, the M6.6 QA follow-ups, and no horizontal scrolling on any page. Detail: M6.6b section below | At 1440, 1024, 768 and 320 px, with long real data, no page under `/ui` has a sideways scroll bar; the gap from the last field to its button is at least `--cb-space-4`; every Admin page's content is in a card; the current Admin section is visible |
| M6.7 Database care | New (D46; **order adopted 2026-12-22; items 1 to 6 are built and merged, and M6.7 was closed by the operator on 2026-12-30 with the exit check not met: the warnings bullet has no evidence, the redact bullet has only Go tests behind it, and the prune-and-restore bullet lacks a prune run with `--apply` and a pasted restore of the newest copy, and these checks are still unrun after the close; the off-site copy and restore drill (item 6) were deferred by the operator on 2026-12-24 and are not part of the exit check; the record is in the M6.7 section below**; D50, D51 and D53 adopted 2026-12-23; item 1, `backup prune`, is merged (PR #364); item 2, `db status`, is merged (PR #366); item 3, redact and archive, is merged (PR #371; issue #370); items 4 and 5 are merged (PR #372; issue #369); item 6 is merged (PR #368; issue #367)) | Backup rotation, `db status`, redact and archive, a readiness check with dashboard warnings, Admin > System, and an off-site backup and restore drill. Detail: M6.7 section below | Backup prune leaves exactly the expected set in a fixture folder and a restore of the newest copy works; a redacted secret is found by no page, search, export or API call; a stopped backup job, a full disk and an unreadable database each raise a warning |
| M6.8 Add-ons and AI review | New (D46; **order adopted 2026-12-22; D47 to D49 adopted 2026-12-24; items 1, 2(a), 2(b), 2(c), 3, 4, 5, 6(a), 6(b), 6(c), 6(d), 10 (first cut and the daily schedule) and the Directives page part of 8 are merged (PRs #375, #384, #385, #403, #394, #383, #380, #401, #395, #408, #404, #411 and #388; main 3c3dd4a, schema 19, 2026-12-31); the review clean-up is merged (PR #396, 55ea85d); the licence is MIT again (D55, PR #398, 48e22f7; D54's FSL-1.1-ALv2 of PR #377 is superseded); the rest of items 2 to 11 are not built**) | A built-in add-on registry switched on in Admin; the scheduled per-project AI review of learnings and directives as its first add-on, suggestions only. Detail: M6.8 section below | With a fake provider in CI, a run over three projects gives every eligible learning one valid suggestion and changes no status; with the add-on off no outbound call is made; an API key of any scope is refused on every add-on route; a live run on `cairnbook-test` that the operator works through |
| M6.9 Project skills | New (D56; *Proposed 2026-12-31, awaiting the operator; not built*) | Versioned procedure documents, per project or global, that agents propose edits to and the operator ratifies, loaded by `recall` only when relevant. Proposed calls `skill_list` and `skill_get`, an optional `cairnbook skills sync`, and a size budget. Detail: M6.9 section below | A skill goes from proposal to ratified version 1 and then version 2 by the operator's decision, each version keeping its proposer, ratifier, date and cited tasks; `recall` for a matching task returns the skill's title and when-to-use within the budget; a proposed text that matches a secret pattern is refused and nothing is stored; no API key of any scope can ratify, edit, decline or roll back, only a password session with the operator or admin role in the web UI (question 21); a rollback to version 1 restores its text and keeps version 2 in the history |
| M7 Pilot | New | One pilot project, two developers, one operator; daily review of findings; weekly look at the dashboard with a teammate | Two weeks of real tasks; every finding decided within 48 hours; five directives ratified; a teammate can answer 'what is running' from the dashboard alone |
| M8 Roll-out | Cut-over (§5.3) | `.cairnbook.toml` in every active project; operator keys to the people who rule on findings, viewer keys to the people who only read; harnesses move between tasks; bishop-memory read-only, then archived, with its history left there (D42) | No harness writes to bishop-memory; backups verified by a restore to a scratch server |
| After the pilot | New (D46, D51; *Proposed 2026-12-22, awaiting the operator; not built; its place is open question 7*) | Compaction, retention rules, global directives drawn from several projects, optional key expiry. Recommended as a small milestone after M8, not part of M8. Detail: After the pilot section below | On a copy of the live database, prune reports what it would remove and changes nothing without the apply flag; after an applied run conformance passes, task and cost totals are unchanged, search finds no deleted row and the file is smaller |
| M9 PostgreSQL | New (D46; **order adopted 2026-12-22; item 1, the spike, is merged (PR #390); the backend is not built**; D52 adopted 2026-12-28) | A second backend, chosen at start, one per server; a dialect layer in one store package, proved by a spike first. Detail: M9 section below | The conformance suite passes on both backends, including over HTTP; two processes creating tasks at once never share an id; a copy of the live SQLite database moves to Postgres with matching counts and hashes; an existing SQLite user sees no change |
| Later | Phases 8–10, Postgres | Scheduled review loop; per-harness plugins; public releases; Postgres store; documentation ingestion; the optional import from bishop-memory (§5, D42). *Operator-approved 2026-12-22 (D46): the scheduled review (as M6.8) and Postgres (as M9) leave this row. Classify and grade, per-harness plugins, public releases, documentation ingestion, vectors and the bishop-memory import stay.* | Opened only after M8 |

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

**Status (heading kept so its anchor stays valid): phases A to E are built and merged (E as #351, 2026-12-22). M6.6 is closed by operator decision on 2026-12-22; the exit check was not fully met: guide step 7 (the upgrade and rollback of a copy of a real pre-Accounts backup) was not run, the JavaScript-on page checks were run by an agent QA pass, not the operator, JavaScript off was a shortened set, no `200` was recorded for 3.3 (the agent key against the old server) or for 6.5 (the agent key after the rollback), and 4.12 was not run (row E has the record). The real server went through migration 0012 on 2026-12-19 and was upgraded at the phase C (2026-12-21), D and E (2026-12-22) merges, without a rollback.** The heading's "not built" is its original wording, from when the milestone was approved.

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
| E. Migration and operator check | **Built (#351, merged 2026-12-22 as 0dce707). M6.6 is closed by operator decision on 2026-12-22; the exit check was not fully met: guide step 7 was not run, the JavaScript-on page checks were run by an agent QA pass, not the operator, JavaScript off was a shortened set, no `200` was recorded for 3.3 (the agent key against the old server) or for 6.5 (the agent key after the rollback), and 4.12 was not run (results below).** Delivered: the upgrade test `cmd/cairnbook/upgrade_test.go` (a pre-0012 database upgraded, the first admin, the keys, the session purge, and two halves of the rollback: the backup is still the pre-0012 database, and a restore by the current binary migrates the copy back to version 12; the rollback with the old binary is not run by the test, since no old binary exists inside a test, and is step 6 of the check guide); the admin password reset now needs a ticked confirm box on the form, and a reset without it gets `400`; the "Upgrading to Accounts" section of `wiki/Upgrade.md` and DEPLOY's note on restoring with the old binary; and the check guide. Results of the exit check, all on 2026-12-22, and who ran what. (1) The operator's own run, on a throwaway server. Reported: 3.1, three keys; 3.2, the old server started (the browser sign-in was not reported); 3.4, the backup; 3.5, the upgrade; 3.6 and 3.7, every key owned by the first admin; 3.8, refused; 3.9, the new server listening; and the agent-key call after the upgrade (part of 3.11), which gave `200`. Not reported: the `200` at 3.3, against the old server (only the key's last-used time, set while the old server ran, is indirect evidence); 3.10, the old session ended; the browser parts of 3.11; and any of 4.1 to 4.4. (2) JavaScript off, a shortened set by the operator, reported "all good": with JavaScript on, the operator first made an admin user; then, with JavaScript off, the forced change, making and revoking an own key, a user's disable (unticked, then ticked), enable, reset (unticked, then ticked) and role change, a key move and revoke, and audit-trail paging. (3) An agent pre-check on a throwaway database: 3.1 to 3.11 and 6.1 to 6.10 passed, with 3.10 checked with curl; the agent-key `200` calls at 3.3, 3.11 and 6.5 were not run, because a deny rule blocks agents from reading key files, and the bad-key `401` was run. (4) An agent QA browser pass with JavaScript on: 4.1 to 4.11, 4.13 to 4.29 and the 320-wide check 5.3 passed with no defect found; 4.12 was not run. So nobody has a recorded `200` for 3.3, the agent key against the old server. Not run: guide step 7, the upgrade and rollback of a copy of a real pre-Accounts backup. The operator decided on 2026-12-22 to skip it, which reverses that morning's decision that it was required. So the exit-check item "the upgrade runs on a copy of a real database and rolls back from the backup" was not met, and M6.6 is closed by operator decision with that item not run. The real server went through migration 0012 on 2026-12-19 and was upgraded at the phase C (2026-12-21), D and E (2026-12-22) merges, without a rollback. Follow-ups from the QA, not done: a key session is not clearly labelled (the nav foot shows the key's name); the Keys page's "Move to…" menu offers owners that the server refuses (`409`); a moved key keeps its old owner's name; guide 4.10 asks for a password-change link that a key session's page does not have; and the guide needs a cue before 4.5 to check that the nav foot reads `root (admin)`. The original scope follows. One-way schema change, so a backup comes first. An upgrade guide in the style of [wiki/Upgrade.md](../wiki/Upgrade.md), with the steps in this order: back up, upgrade, run `cairnbook user add --admin`, sign in, review the keys. Existing keys, including agent keys deployed in `client.env` files and the operator and viewer keys, keep working through the upgrade; the first `cairnbook user add --admin` assigns every key without an owner to that admin, who can then reassign or revoke them (question 5), so no ownerless key survives it. Existing key sessions end at the upgrade (DESIGN §5.6.14 item 1, §5.6.10). An operator check guide, in the style of [M6R1-UI-CHECK.md](M6R1-UI-CHECK.md); it is [M66-ACCOUNTS-CHECK.md](M66-ACCOUNTS-CHECK.md), and the upgrade guide is the "Upgrading to Accounts" section of [wiki/Upgrade.md](../wiki/Upgrade.md) | The upgrade runs on a copy of a real database and rolls back from the backup; after the first admin is created no key has an empty owner, and an agent key taken from a `client.env` made before the upgrade still works; the operator runs the check guide on a test server, once with JavaScript on and once off, and every item passes; every UI session ends at the upgrade |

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

### M6.6b UI fit and finish (operator-approved 2026-12-22, built, exit check met)

**Operator-approved 2026-12-22 (D45, D46), and the name (question 8 of §10).** The
name follows M5b's precedent (a letter after the milestone it follows). It sits after
M6.6 and before M6.7 (D45, D46). The facts below were read from `main` at `60dc436`
(the merge of #352); "not measured" means the check needs a browser.

- **Goal.** Forms have even spacing, the Admin pages look like the rest of the
  site, and no page under `/ui` scrolls sideways at any width.
- **Status (2026-12-23).** Operator-approved on 2026-12-22; items 1 to 5 are built, and
  the exit check is met (the evidence is below). Items 1, 2, 3 and 5 are merged: item 3
  (no horizontal scrolling) in PR #357 (merge e4684ca) and items 1, 2 and 5 in PR #359
  (merge 634556a, issue #358), both on 2026-12-23. Item 4 (the M6.6 QA follow-ups and the
  leftovers of the review of items 1, 2 and 5) is merged in PR #361 (merge eeb305e, issue
  #360), and M6.6b closed on 2026-12-23. Nothing here changes core, the store or the API. The
  "met" record stands with the two known limits in WEB-UI-DESIGN: in a browser without
  container queries, above 52rem, a table can still widen the page; and with JavaScript
  off, an open tooltip near the right edge can. WEB-UI-DESIGN limits its own acceptance
  to a browser with container queries and with JavaScript on. The record is "met with
  operator decisions": three decisions (below) and the operator's check, reported without
  a page-by-page result.
  - **Agent browser check, 2026-12-23, 10:34 to 10:51 UTC.** Playwright driving Chromium,
    JavaScript on, against a throwaway local server built from item 4's commit f1873e8.
    It was seeded through the CLI, API and forms with long data: a 62-character project
    name, a 132-character task title holding a 63-character unbroken token, a
    142-character step name, a 127-character model name, key names up to 64 characters, a
    key moved between owners, and a user's "locked until" sign-in lock. Each page was
    checked at 1440, 1024, 768 and 320 px: sign-in, dashboard, tasks, two task pages with
    all six tabs each (Overview, Steps, Journal, Learnings, Tokens, Close), directives, a
    single directive's page, ratify, learnings, a learning, project learnings, prices,
    projects, project settings, search, settings, account, change password, and Admin
    users, a user's page, Make a user, Keys and the audit trail. Results: no page or card
    scrolls sideways at any of the four widths; on every form whose button sits below its
    field, the gap from the last field to the button is at least 16px (`--cb-space-4`);
    every Admin table is in a card and the current Admin section is shown; number cells
    stay on one line; the Tokens tab's "Locked price" line wraps inside its card at every
    width; a user's "locked until" lock on Admin > Users fits at every width. The item 4
    checks passed: the key session's foot, the Move menus offering only acceptable users,
    the moved key's owner, the keep-name notes, Revoke and Move 16px apart when stacked,
    and project settings' "Save settings" 16px below its control, inside the last card.
    Not verified in that run: JavaScript off, the "no other user can take this key"
    sentence (no seeded key was without an acceptable user, so it never appeared; the unit
    test covers it), submitting a move, cross-site links, an automated accessibility check,
    and Firefox and Safari.
  - **The operator, 2026-12-23,** ran the JavaScript-off check on the same local server (the
    operator confirmed this when asked), in Chrome, at full width and with the window dragged narrow (the exact width was not
    reported). The checklist was the form pages: sign-in, the tasks filter, the directives
    filter and Decline, the D-0001 page's Reaffirm and Retire, the learnings filter, prices,
    search, settings, project settings, account (Make a key), change password, and on Admin,
    Make a user, a user's page and Keys. No forms were submitted (the operator confirmed
    this when asked). The operator reported "happy and fully tested". No page-by-page
    result was reported. The JavaScript-off part of the first exit bullet, at 320 px,
    therefore rests on the operator's report of a narrowed window, whose width was not
    reported.
  - **Operator decisions, 2026-12-23.** (1) On Admin > Keys the Move menu and its button sit
    side by side 8px apart; this is accepted, since the 16px rule is for a button below its
    field. (2) The exit check's "locked-price text" counts as met: both candidate texts
    were checked (the Tokens tab's "Locked price" line and the user's "locked until"
    lock). (3) The Admin section menu and the "Help on this page" panel sitting outside
    the cards meets "every Admin page's content is inside a card".
  - **The two test bullets of the exit check** are covered in `internal/ui` and pass in
    CI on PR #361 (all four checks passed at 537a256): `TestNoTemplateWrapsATableInAScroll` (no `class="scroll"`),
    `TestStylesheetNeverScrollsATable` (no `overflow-x: auto` on a table),
    `TestAdminPagesAreCardsUnderASectionNav` (no Admin table outside a card), and
    `TestTokensTabShowsBothTablesWithTheirFigures`, whose `class="scroll"` assertion on the
    Tokens tab is now an assertion that no scroll wrapper is there.
  - **Not run by anyone:** Firefox and Safari (the agent used Chromium, the operator
    Chrome); submitting a Move in the browser (the agent did not, and the operator
    submitted no forms). **Not run in the agent check and not reported by the operator:**
    an automated accessibility check; cross-site links. Not reported: the operator's
    exact narrow width and a page-by-page result.
- **Exit check.**
  - On every page with a form, the gap from the last field to its button is at
    least `--cb-space-4`, at desktop and 320 px wide, with JavaScript on and off.
  - Every Admin page's content is inside a card, and the current Admin section is
    visible.
  - At 1440, 1024, 768 and 320 px, with long real data (a 120-character step
    name, a long task title, a long model name and the locked-price text), no page
    under `/ui` has a horizontal scroll bar, on the page or inside any card.
  - Number columns stay on one line each and never force a scroll.
  - A UI test fails if a template uses `class="scroll"` or a rule sets
    `overflow-x: auto` on a table, and a test checks that no Admin table sits outside
    a card.
  - The existing UI tests pass, with `internal/ui/tokens_tab_test.go:109` changed,
    since it asserts `class="scroll"` on the Tokens tab.
- **Next action.** M6.6b is closed: item 4 merged in PR #361 (merge eeb305e, issue #360) on
  2026-12-23. The next milestone is M6.7 Database care.

**Items, each about one pull request.** Items 1, 2, 3 and 5 are merged (#357 and #359); item
4 is merged in PR #361 (merge eeb305e, issue #360). The "today" descriptions in items 1 and 2
below are the code at `60dc436`, before items 1, 2 and 5 were built.

1. **Form spacing.** One shared rule for forms whose labels and fields are
   siblings, with one gap before the action button. Fix the cause, not each page.
   In `internal/ui/static/app.css`, `label` carries the bottom margin
   (`--cb-space-4`, line 132) and inputs a small top margin (`--cb-space-1`, lines
   133–134); `button` has no top margin (145–152). With sibling labels the margin
   falls between a label and its own field, and nothing separates the last field
   from the button, so the gap is 0 by the CSS (not measured). The same CSS puts
   a label about 20 px above its own field and the next label flush under the
   previous field, so the spacing is wrong on both sides. Pages: `account.html`
   (Make a key), `admin_user_new.html` (Make a user), `admin_user.html` (Change
   role), `account_password.html` (Change password, where "New password" also
   touches the input above) and `signin.html` (`.gate-form label` sets the margin
   to 0, `app.css:328`; read from the CSS, not measured).
2. **Admin cards and section nav.**
   - Put each Admin table, the facts list in `admin_user.html` and the form in
     `account_password.html` in a card, as the "Your keys" section of
     `account.html` does. Today `admin_users.html:4`, `admin_keys.html:8` and
     `admin_events.html:4` hold the table in a bare `div.scroll` directly under
     `main`, and `main > section, .card` (`app.css:91-97`) styles neither.
   - Put the Admin links in a white block as a section nav, with a visible current
     state drawn from `aria-current`. The template already sets it
     (`layout.html:174-178`); no CSS rule styles it for `.admin-nav` (`app.css:417`).
     Leave room for the later Add-ons and System pages.
   - Layout details: the Move select and button on Admin > Keys wrap onto separate lines
     (`admin_keys.html:15-22`; plausible from the CSS, not measured); "Make a user"
     sits inline in the introduction (`admin_users.html:3`); "Save settings" sits
     outside its card (`settings.html:12`); the audit trail prints the stored detail
     as raw JSON (`admin_events.html:7`), and whether `{}` is stored, so that "none"
     never shows, is not yet checked against the writers.
3. **No horizontal scrolling.** The operator asked on
   2026-12-22: "on many of the tasks I dont ever want horizontal scrole it must use
   more than one line of text I just need it to fit in better". The rule: text
   wraps onto more lines; a table that cannot fit at its width stacks or drops
   low-value columns instead of scrolling; number columns stay on one line each.
   What the code does today:
   - There are 10 uses of `class="scroll"` in 7 templates: `admin_users`,
     `admin_keys`, `admin_events`, `account` (1 each), `dashboard` (2, one a plain
     table), `prices` (2) and `task` (2, the Tokens panel's "By step" at line 145
     and "By model" at line 154). `.scroll { overflow-x: auto; }` is `app.css:220`.
   - `td.id { white-space: nowrap; }` (`app.css:265`) holds most data cells, so a
     long step name or the locked-price text never wraps at desktop widths.
   - `.stack` changes a table's layout only at or under 52 rem (832 px,
     `app.css:516`, rules 537–546). At 1024 and 1440 px every `.stack` table is an
     ordinary table, so `nowrap` plus `.scroll` is what runs, and 120 characters in
     a step name give a scroll bar. At 768 px the table stacks. `.stack` tables with
     no wrapper (`tasks.html:11`, `directives.html:46`, `task.html:30`) and the
     plain table at `dashboard.html:61` have nothing to scroll, so a long cell can
     widen the card or the page (not measured).
   - At or under 52 rem, `table:not(.stack) { display: block; overflow-x: auto; }`
     with `nowrap` cells (`app.css:533-535`, comment "A table that has not been
     made to stack scrolls inside its card") makes the plain tables scroll on a
     phone. `.pill` is `nowrap` (`app.css:237`), and "locked until <time>" is long.
   - The responsive break is one value, so the build must decide what a table does
     between 832 px and its natural width: stack earlier, or drop low-value
     columns.
   - **What this replaces.** No numbered decision states the old behaviour. It lives
     in `app.css:533-535` and `.scroll` (`app.css:220`), in the assertion at
     `tokens_tab_test.go:109`, and in the scope of WEB-UI-DESIGN's "No sideways
     scroll at 320px" (line 99), which D45 widens to every width.
     `docs/DESIGN.md` (lines 1677, 1725, 1795 and 2631) repeats the 320 px wording.
4. **The M6.6 QA follow-ups and a correction to the M6.6 close note.** These are on the same pages.
   - A key session is not clearly labelled: the nav foot shows the key's name.
   - The Keys page's "Move to…" menu offers owners the server refuses (`409`).
   - A moved key keeps its old owner's name.
   - Check guide 4.10 asks for a password-change link that a key session's page
     does not have.
   - The guide needs a cue before 4.5 to check that the nav foot reads
     `root (admin)`.
   - Close note: the short headline forms of the M6.6 close name the missing `200` at
     guide 3.3 but omit that none was recorded at guide 6.5 either (§3, row E:
     the agent pre-check did not run the call, and the operator's report does not
     list it).

   **Built (2026-12-23, PR #361, issue #360).** The nav foot of a key session
   reads `Key: <name> (<scope> scope)`. The Move menu lists the users `KeyReassign`
   would accept for that key (enabled, not the owner, a role the creation matrix allows
   for the key's scope, fewer than 25 unrevoked keys), from `core.AllowedKeyScopes` and
   a repeated cap of 25 that a test holds against core; a key nobody can take has no
   menu and says so. A moved key keeps its name (operator decision, 2026-12-23): the
   Admin > Keys and Account pages say so, and the Owner column shows the current owner.
   Guide 4.10 and the cue before 4.5 are corrected, and the short forms of the close
   note name 6.5. The same pull request carries the leftovers of the review of items 1,
   2 and 5: the project settings button inside its card, the key cell's stacked gap, the
   row-gap reader of the spacing test, and the final newline of `app.css`. The browser
   check of the exit check was run afterwards (see the Status above).
5. **WEB-UI-DESIGN rules.** Write the form-layout, card, section-nav and no-scroll
   rules into `docs/WEB-UI-DESIGN.md`, so new pages follow them. Land this with
   items 1 to 3, not after.

**Detail.** The pages checked once: the operator's M6.5 8d check (Tokens, Prices,
dashboard card) and the M6.6 check guide both look at pages this milestone
changes, so run them after it (see §2).

### M6.7 Database care (order adopted 2026-12-22, built, closed 2026-12-30 by operator decision, exit check not met)

**Order adopted 2026-12-22 (D46).** D50, D51 and D53 were adopted by the operator as
written on 2026-12-23 (§8). D53's questions 12 and 13 are settled when item 3 is built, with
options and evidence brought to the operator. "Clean the database" means three jobs. Only the first, and the safe parts of the others,
come before the pilot.

- **Goal.** The data is protected before the pilot writes more of it: old backups
  rotate, a leaked secret can be removed, and someone is told when something stops
  working.
- **Closed (2026-12-30).** The operator closed the GitHub milestone M6.7 (#19) on 2026-12-30
  by decision, with the exit check **not met**. The checks still unrun are the ones listed
  under Status below: the three warnings, a redact run on the operator's database, and a prune
  run with `--apply` and a restore of the newest copy. The off-site copy and restore drill
  (item 6) are deferred, not part of the exit check (deferred on 2026-12-24).
- **Status (2026-12-24).** Its place in the order is adopted (D46). D50, D51 and D53 are
  adopted (2026-12-23). All six items are built and merged, and the exit check is **not met
  yet**. Its third bullet (the three warnings) has no operator evidence at all. Its second
  bullet (a redacted secret is found nowhere) rests on Go tests and has not been run on the
  operator's database. Its first bullet has the prune fixture as a Go test, and a restore of
  the newest copy only as the compaction restore the operator reported (no output pasted); a
  prune run with `--apply` was not reported. The off-site copy and the restore drill (item 6)
  have not been run either, and the operator deferred them to later on 2026-12-24; they are not
  part of the exit check. As of 2026-12-24 M6.7 was not closed, and its open exit checks ran
  alongside M6.8 and were not a gate (see question 10, §10); it was closed on 2026-12-30 (see
  Closed above). Item 1, `backup prune`, is merged
  (PR #364, issue #363, 2026-12-23). Item 2, `db status`, is merged (PR #366, issue #365,
  2026-12-23). Item 3, redact and archive, is merged (PR #371, issue #370, 2026-12-24,
  merge 9dedb5c). Items 4 and 5, the readiness check, the dashboard warnings and Admin > System,
  are merged (PR #372, issue #369, merge e452c25). Item 6, the off-site copy and the restore
  drill, is merged (PR #368, issue #367; documents only, so the procedure itself is what the
  operator still has to run).
  - **Exit check record, 2026-12-24.** Built from what the operator ran on the operator's
    server and what the operator reported. Where output was pasted it is said so; where it
    was only reported, it is said so. Nothing is recorded as passed that this evidence does
    not cover, and the check as a whole is not recorded as met.
    - **Item 1, `backup prune`.** 2026-12-23, operator, server: the upgrade to the build with
      item 1, the prune dry run, and the backup cron (02:30 server time) and the prune cron (02:45
      server time) put in `/etc/cron.d/cairnbook-backup`. 2026-12-24, operator, server, output
      pasted: the backup folder holds the nightly `cairnbook-20261224T003001Z.db`, which is
      the cron's name form. Not reported: the result of a prune run with `--apply`, or of the
      prune cron's first run. The first exit bullet's fixture-folder test is a Go test
      (`internal/server/prune_test.go`); its result in CI was not re-read for this record.
    - **Item 2, `db status`.** 2026-12-23, operator, server: `db status` exit 0 as the
      service user, reading through the WAL; a run as root was refused, exit 1.
    - **Item 3, redact and archive.** 2026-12-24, operator, server: the upgrade to build
      `v0.5.0-rc.1-227-g9dedb5c` (which has PR #371), at about 07:38 UTC, with the pre-upgrade
      backup made first; then `/healthz` `{"status":"ok"}` and `/readyz`
      `{"status":"ready"}` with 200, output pasted. The compaction: the `compact-*.db` backup
      was made and verified (integrity ok, schema version 14), output pasted. The first
      restore attempt, pasted, was refused with `no confirmation was given; nothing was moved or
      deleted; the -wal may have been folded into the database, which changes no data`, and
      moved nothing (that refusal comes only from an empty line or the end of input; a
      non-empty line that is not the path gives "the path typed does not match"; what the
      shell did after the refusal was not pasted); the operator
      reported afterwards that the compaction restore completed and the redact upgrade page
      was finished, with no output of the completed restore pasted. **Not run: a redact of a
      real secret**, the byte check of DEPLOY, and the retirement of old backups. The
      second exit bullet (a redacted secret is found by no page, search, export or API call,
      and is in neither the `.db`, the `-wal` nor a later backup) rests on the Go tests in
      `internal/store/redact_test.go` and `redact_upgrade_test.go`; no one has run it on the
      operator's database.
    - **Items 4 and 5, readiness, warnings and Admin > System.** 2026-12-24, operator,
      server: the same upgrade (build `v0.5.0-rc.1-227-g9dedb5c` has PR #372), `/readyz` 200
      `{"status":"ready"}`, output pasted. Reported, no output pasted: `--backup-dir` added to
      the unit; Admin > System shows the backup check `ok`; the rest of the readiness upgrade
      page (the Uptime Kuma monitors) done. **Not reported:** any warning raised. The third
      exit bullet (a stopped backup job, a full disk and an unreadable database each raise a
      warning) has no operator evidence for a failing state; only the `ok` state of the backup
      check was reported. The folder-permission note, which DEPLOY says was reasoned and not
      tested on a real unit, is supported only by that report (no pasted output).
    - **Item 6, off-site copy and restore drill.** **Not run**, and **deferred by the operator
      on 2026-12-24** ("the offsite backup I would like to test later … move ahead"): the
      off-site copy (age and rclone) and the restore drill. The restore of a backup onto the live path was run once
      for the compaction (above), which is not the drill.
    - **Not run yet, in short:** the off-site copy, the restore drill, a redact of a real
      secret, and the retirement of old backups. Until the first two have been run and
      recorded, the first exit bullet's "a restore of the newest copy works" is covered only
      by the compaction restore the operator reported, and M8's "backups verified by a restore
      to a scratch server" is still open.
- **Exit check.**
  - `cairnbook backup prune` leaves exactly the expected set in a fixture folder
    (files that do not match its name pattern, and the hidden `.cairnbook-backup-*`
    staging folders, are left alone), and a restore of the newest copy works.
  - A redacted secret is found by no page, search, export or API call, in any table
    redact covers (`learning_decisions` included, question 12 in §10, and `reviews.summary`,
    question 14 in §10). That is about
    what the application returns. A second check is about the file: after a redact, the
    secret is in neither the `.db`, the `-wal` nor a backup made afterwards, on a
    database made new and on one upgraded from v12 with the compaction of DESIGN §10.2
    (`internal/store/redact_test.go` and `redact_upgrade_test.go`).
  - A stopped backup job, a full disk and an unreadable database each raise a
    warning.
- **Next action.** To record the exit check, the operator (1) sees each of the three
  warnings on a scratch copy, run on a scratch machine and never the live server. DEPLOY.md,
  "Restore drill", is the rule and the procedure: the copy carries the live accounts, so
  the scratch `serve` accepts the live passwords and keys, and it is bound to
  `127.0.0.1` only, with no proxy and no tunnel, on a machine other people cannot reach. Make
  the copy on the live server **as the service user**, in a folder only that user can read
  (`sudo -u cairnbook mkdir -m 0700 /var/backups/cairnbook/scratch-<stamp>`, then
  `sudo -u cairnbook /usr/local/bin/cairnbook backup --db /var/lib/cairnbook/cairnbook.db
  /var/backups/cairnbook/scratch-<stamp>/scratch-copy.db`; the copy is new, so the live file is only
  read). The folder and its parent are 0700 and owned by `cairnbook`, so an ordinary login (an
  `scp`) cannot read the copy. Bring it to the scratch machine with one transfer that stages no
  readable copy: on the scratch machine, `mkdir -m 0700 drill && cd drill` (as DEPLOY.md's drill
  does; every file below is made inside `drill`), then
  `ssh <live host> sudo -u cairnbook cat /var/backups/cairnbook/scratch-<stamp>/scratch-copy.db >
  scratch-copy.db`. A non-zero exit from `ssh` means the file is partial: delete it and run the
  stream again. (`sudo -u cairnbook cat` can read the 0700 folder. ssh has no terminal for a
  password, and `ssh -t` is no fix, since it would mix the prompt into the stream and turn line
  endings into CRLF, which breaks a binary file. So the login needs passwordless sudo. If it
  has that already, nothing more is needed. If you add a sudoers rule only for this, such as
  `cat` under the backups folder with a wildcard, know that the wildcard also matches `/` and
  `..`, so that login can then read anything the `cairnbook` user can, the live database
  included: add it only for the check and remove it right after.) Make no
  intermediate copy on the live host, such as a `sudo cp` into a home folder or `/tmp`: it
  would be a second copy of the live accounts, outside every list of copies to retire. Then
  **remove the folder on the live server at once** (`sudo rm -r
  /var/backups/cairnbook/scratch-<stamp>`): a copy left there holds the live accounts and, after a
  redact, the old text, and is on DEPLOY.md's list of copies to retire. Still in `drill` on the
  scratch machine, restore it to `./scratch.db` and run
  `cairnbook serve --addr 127.0.0.1:18080 --db ./scratch.db` (Restore drill, steps 3 and 5),
  and open `http://127.0.0.1:18080/ui/` in a browser on that machine. Run it with
  `--backup-dir` set to an empty folder made in `drill` (`mkdir empty-backups`, then
  `--backup-dir ./empty-backups`; the backup check fails: no copy found), then with
  `--disk-min-free 100TiB` (the disk check fails: free space is under the floor), and read
  `/readyz` (503 `not_ready`; the results are cached for 30 seconds) and the dashboard or
  Admin > System each time. An unreadable database cannot be produced by a method the code
  supports: `serve` opens the database at start and keeps its connections, so it does not start
  on an unreadable file and a file changed afterwards may not be seen. That state is covered
  only by the Go tests (`internal/server/readiness_test.go`) and is left for the operator to
  decide. (2) Runs a redact of a real secret if one needs it, and the byte check, on the
  operator's database. If no real secret ever needs redacting, the redact bullet closes on a
  scratch run instead, all on the scratch machine and the scratch copy made above: plant a test
  secret (a made-up string, never a real one) as a note on an **open** task of the copy (a note on
  a done or abandoned task is refused; pick an open one, or start one on the scratch server first,
  with `cairnbook task start --queue --title <t> --goal <g> --agent <a>`), with
  `cairnbook event log <task-id> --kind note --text '<made-up string>'` against the scratch `serve`
  (it needs `CAIRNBOOK_SERVER=http://127.0.0.1:18080`, the project, an agent name and a key; the copy
  carries the live keys, and DEPLOY.md, "Keys", says how to add one to the copy alone),
  redact the string through Admin > Redact on the scratch server, stop the scratch server, and run
  DEPLOY.md's byte check ("The byte check", under Old backups and redaction) on the scratch
  `.db` and its `-wal`, if one is there, and on a backup of the scratch copy taken after the redact
  (`cairnbook backup --db ./scratch.db ./after-redact.db`, in `drill`). The byte check is a `grep` of a file for the lines of a text file, so it
  works on any file, a scratch copy included.
  `0` on each closes the bullet's file check on that run; the application check (no page,
  search, export or API call returns it) is made on the same scratch server before it is
  stopped. (3) Runs `backup prune --apply` and a restore of the newest copy **to a scratch
  path on the scratch machine, never over the live database** (**copy, not move**, the newest
  `cairnbook-<stamp>.db` into `drill` with the same `ssh ... sudo -u cairnbook cat` stream,
  naming that file in `/var/backups/cairnbook` and redirecting to `> cairnbook-<stamp>.db` inside
  `drill`; the original stays in place, because the local copies are the only backups until the
  off-site copy runs. Then, in `drill`,
  `cairnbook restore --db ./restore-check.db ./cairnbook-<stamp>.db`, as DEPLOY.md's restore
  drill does, typing the path at the prompt), and pastes the output. When all three are done, the
  operator goes up one folder (`cd ..`) and removes `drill` from the scratch machine
  (`rm -r drill`, Restore drill, step 6); the `.db` files and the `-wal` and `-shm` beside them
  are all inside it, so no copy of the live accounts stays there. The
  off-site copy and the restore drill (DEPLOY.md, "Off-site copy" and "Restore drill", M6.7
  item 6) were **deferred by the operator on 2026-12-24** ("the offsite backup I would like to
  test later … move ahead"). They and the retirement of the old backups by the DEPLOY
  procedure are still to run, but they are not the exit check. Then the operator reports, so
  the exit check can be recorded; as of 2026-12-24 M6.7 stayed open until then, and its open
  checks ran alongside M6.8 and were not a gate (the operator closed M6.7 on 2026-12-30 with
  these checks unrun), following how question 10 treated the older checks
  (answered 2026-12-23, §10). Question 14 (`reviews.summary`), the archive rules (DESIGN §10.2) and the
  wording of CONTRACT item 105 were decided by the operator on 2026-12-24.

**Items, each about one pull request.**

1. **Backup rotation.** *Built and merged (PR #364, issue #363, 2026-12-23): the
   pattern is exactly `cairnbook-YYYYMMDDTHHMMSSZ.db`, `pre-upgrade-*` copies are not in it,
   and `docs/DEPLOY.md` no longer says "Nothing deletes old copies"; the facts below are
   those read before it was built.* `cairnbook backup prune`: a dry run by default; a
   keep policy such as 7 daily, 4 weekly and 6 monthly; verify the newest copy
   opens and passes an integrity check before any older copy is deleted; never
   remove the newest good copy. **It must define its own file-name pattern.** The
   binary imposes no name: `cairnbook backup` takes any new path
   (`cmd/cairnbook/backup.go:15-17`). The names are only convention:
   `cairnbook-$(date -u +%Y%m%dT%H%M%SZ).db` (`docs/DEPLOY.md:606`,
   `wiki/Operations.md:79`) and `pre-upgrade-$STAMP.db` (`docs/DEPLOY.md:690`). The
   prune touches only the pattern it names, and the build decides whether the
   `pre-upgrade-` copies are in it. Run it from cron or a systemd timer (D50): the
   unit has `ProtectSystem=strict` and `ReadWritePaths=/var/lib/cairnbook`
   (`docs/deploy/cairnbook.service:33,37`), so the server cannot write to
   `/var/backups/cairnbook`, and `internal/server/backup.go` says a backup is never
   made from `serve`. Nothing prunes database backups today: a search of the
   non-test Go code in `cmd/cairnbook` and `internal/` for `prune` and `os.Remove`
   found no code that removes a backup copy (the one `prune` hit about the sign-in
   failure table, `internal/core/signin_budget.go:14`, is unrelated; the `os.Remove`
   calls clean temporary and staging files), and DEPLOY.md says "Nothing deletes old
   copies. Prune them yourself" (`docs/DEPLOY.md:627-628`).
2. **`cairnbook db status`.** *Built and merged (PR #366, issue #365, 2026-12-23).* Read-only: file size,
   WAL size, free pages, rows per table, oldest row. No compaction here. It reads through
   the WAL when a `-wal` or `-shm` sits beside the file, and as the file alone, immutable,
   when neither does, because SQLite's read-only open of a WAL database with no `-wal`
   creates an empty `-wal` and a `-shm` and leaves them (operator decision, 2026-12-23).
   It refuses a file the running user does not own a symbolic link at `--db`, and (on Unix) a file with more than one hard link. DESIGN §10.1 and CONTRACT item 103 have the rules.
3. **Redact and archive.** *Built and merged (PR #371, issue #370, 2026-12-24); the text below is
   what was planned, and DESIGN §10.2 and CONTRACT items 104 to 107 say what was built.* Nothing could remove a leaked secret or an unwanted
   project before it. The only deletes in non-test code are `ui_sessions`, pending
   `steps`, and the replace-on-write rows `task_criteria`, `task_files`,
   `task_lessons` and `task_mistakes` (re-closing a task rewrites its lessons and
   mistakes, so close records are never pruned but are not append-only). An
   agent's secret therefore stays in its table, the search index and every backup.
   - **Redact:** admin password session only; replaces the text, updates the search
     index (the sync triggers run on update), keeps the row and its id, and writes
     an `account_events` row that does not repeat the text. It covers every table that
     holds agent-written text: `tasks`, `events`, `learnings`, `notes`, `directives`,
     `task_lessons`, `task_mistakes`, `steps`, `task_criteria`, `task_files` (path and
     note), `learning_recommendations` and `directive_proposals`.
     **`learning_decisions` was the exception:** a trigger
     refused UPDATE (migration 0010). The operator answered "Narrow exception" (question 12
     in §10): migration 0013 allows the one update that makes a note the marker.
   - **Old text left in the file.** The application stops returning the text at once, but
     it stays readable in the file until a cleanup removes it: in the FTS5 index shadow
     tables (SQL can read them) and in the core free space (WAL frames, the pre-redact
     page, free blocks in the page). Every backup taken before the cleanup holds it too.
     The operator answered "Secure-delete both" (question 13 in §10): the FTS5
     `secure-delete` option and `PRAGMA secure_delete` on every connection, with an index
     rebuild in migration 0013 and a `wal_checkpoint(TRUNCATE)` after a redact (DESIGN §10.2).
   - **Archive:** a project is hidden from the nav and the project lists and kept in the data
     (migration 0014, Admin > Projects). The operator decided on 2026-12-24 that archive is a
     view filter, not a lock: agents still write to it, its tasks leave the task lists that
     span projects by default, and search still finds them (DESIGN §10.2).
   - **Not in this milestone: export and delete of a project.** It would meet
     the tables whose triggers refuse deletion (`learning_decisions`,
     `model_prices`, `task_price_locks`, `account_events`; migrations 0010 to
     0012), so it needs its own decision first (open question in §10).
   - A written procedure for old backups that still hold the secret: [DEPLOY.md, Old backups
     and redaction](DEPLOY.md#old-backups-and-redaction).
4. **Readiness and warnings.** *Merged in PR #372 (issue #369; built 2026-12-23).* `/healthz` stays the liveness check: a fixed
   `{"status":"ok"}` that does not touch the database (`internal/server/handler.go:186-196`).
   Add a readiness check that reads the database, and dashboard warnings for: last
   good backup too old and disk space low. ("Last review failed or overdue" and
   "budget reached" arrive with M6.8.) A first version is one URL that fails when
   something is wrong, which the operator's Uptime Kuma can watch. How the server
   learns when a backup last succeeded needs a design: cron runs the backup as a
   separate process, and the unit cannot write to the backup folder. The working
   position is the modification time of the newest matching file in a configured
   folder. Under the unit as written no unit change should be needed: `ProtectSystem=strict`
   (`docs/deploy/cairnbook.service:33`) makes the file system read-only but does not
   hide it, so the service user can read a folder such as `/var/backups/cairnbook`
   if the folder's permissions allow it. `ProtectHome=yes` (line 34) matters only if
   the folder is under `/home`. The build checks this on a real unit and adds a note
   to DEPLOY.md about the folder's permissions (not tested here).
   As built: `GET /readyz`, open without a key, 200 or 503, with a body that is the status
   word alone (`{"status":"ready"}` or `{"status":"not_ready"}`; CONTRACT item 108, adopted 2026-12-24).
   The state of each check (`database`, `backup`, `disk`) is on the dashboard and Admin > System;
   `--backup-dir`, `--backup-max-age` (36h) and `--disk-min-free` (1GiB) are the new `serve`
   flags; the results are cached for 30 seconds; a failed check is a dashboard warning for
   every signed-in user, with its reason for an admin. The folder note is in DEPLOY.md and
   says the permissions reasoning is **not tested on a real unit**.
5. **Admin > System.** *Merged in PR #372 (issue #369; built 2026-12-23).* A read-only page: version, backend, database size, last
   backup, readiness. Later items add the last review run and the retention
   summary. The backend is server configuration shown here, never a switch (D49,
   D52).
6. **Off-site copy and restore drill.** `cairnbook restore --db <file>
   <backup>` exists (`cmd/cairnbook/restore.go:28`). Write an encrypted off-site
   copy and a restore drill procedure in DEPLOY.md and the wiki. M8's exit check
   ("backups verified by a restore to a scratch server") already needs it and has
   no written procedure. *Documented in PR #368, merged (issue #367).*

**Detail.** Facts about SQLite that shape the later compaction (After the pilot):
`VACUUM` rewrites the file, needs spare disk and blocks writers, so it is a
maintenance command and never a request handler. `db status` can come now because
it only reads.

### M6.8 Add-ons and AI review (order adopted 2026-12-22; items 1 to 5 merged, and parts of 6, 8 and 10)

**Order adopted 2026-12-22 (D46).** D47, D48 and D49 were adopted by the operator as written
on 2026-12-24 (§8), with questions 2, 3 and 4 of §10 answered the same day. The review would deliver part of epic #30 (the operator named it on 2026-12-22 as the issue this work belongs to; not checked here). Classify
and grade stay in Later.

- **Goal.** An admin can switch features on from the web UI, and the first one,
  an AI review, drafts suggestions on proposed learnings and on the directives in
  force, for the operator to decide.
- **Status (2026-12-31).** Its place in the order is adopted (D46), and so are D47, D48 and
  D49 (2026-12-24), and CONTRACT items 93 to 98, their contract wording, the same day. Item 1, the
  add-on registry, is merged (PR #375, issue #374, merge 4982998, 2026-12-24): it makes CONTRACT item 93 true,
  and no add-on was registered in the production build then. Merged by 2026-12-29 (main 48e22f7, schema 17),
  each by merge commit: item 2(a), the outbound client (PR #384, issue #381); item 2(b), the job scheduler
  (PR #385, issue #379, migration 0016); item 3, provider key storage (PR #394, issue #393, migration 0017);
  item 4, the shared rubric, and item 6(a), the reserved `ai-review` name (PR #383); item 5, the secret check
  (PR #380, issue #378, CONTRACT item 109, proposed); item 6(c), the review output schema (PR #395, a re-land of
  #392, issue #391, CONTRACT item 97); and the Directives page part of item 8 (PR #388, issue #387,
  CONTRACT item 110, proposed). The review clean-up is merged (PR #396, 55ea85d). The licence is MIT again (D55, PR #398, 48e22f7; D54's FSL-1.1-ALv2 of PR #377 is superseded). Item 2(c) is merged (PR #403, a74f5cd). Item 6(b) is built and merged (PR #401, 3e45666, migration 0018, schema 18). Item 6(d), the provider clients and the run, is built and merged (PR #408, 3c3dd4a, 2026-12-31, issue #407, migration 0019, schema 19, plugin 0.7.2). The daily schedule of item 10 is merged (PR #411, 5d59c4c, 2026-12-30). Item 10's
  first cut, which registers the AI review and holds the clearing of the key on a changed URL (the part of item 2,
  cut (c), that #403 left to the item that adds a base-URL setting), is built and merged (PR #404, 14c33c8). The rest of
  items 6 to 11 are not built. The operator accepted item 11 (bulk decisions and the duplicate check) on
  2026-12-28, to be built at the end of M6.8.
  Open still: question 1 (the scope of M7) and question 7 (After the pilot). D52 (Postgres) is adopted
  and question 6 is answered (2026-12-28).
- **Exit check.**
  - With a fake provider in CI, a run over three projects gives every eligible
    learning one valid suggestion, changes no status, survives a restart, never
    overlaps and stops at its budget.
  - Invalid model output writes nothing.
  - With the add-on off, no outbound call is made.
  - An API key of any scope is refused on every add-on route (D44, rule 13).
  - No code path from the review reaches `LearningDecide` or `DirectiveRatify`
    (a test).
  - In a live run on `cairnbook-test`, the operator works through one night's
    suggestions and records how many they agreed with.
- **Next action.** Items 2(c), 6(b), 6(d) and 10 first cut (#403, #401, #408 and #404) are merged. Build the rest of item 6 (cuts (e) and (f)), items 7 and 9, the rest of item 10 (its daily schedule is built and merged, PR #411; "Test connection", "Run now" and the run history are not),
  and last item 11. The questions that blocked them are answered
  (outside provider: yes, opt-in per project; key location: a file outside the database,
  0600, or a systemd credential; budget: $1 a day and $10 a month to start).

**The hard rule: it only suggests.** The review never decides a learning, never
ratifies a directive, and has no code path to `LearningDecide` or `DirectiveRatify`.

**Items, each about one pull request unless the item says it is cut into more.**

1. **Add-on registry.** A feature with a switch, compiled in and registered at
   start (D49). Each add-on declares a key, a name, a description, a settings
   schema, whether it makes network calls, its background job if any, and its
   Admin panel. An `addons` table (migration 0015, the next free number after 0014): key, enabled, settings, updated
   by, updated at. An unknown key is ignored and reported, not fatal. Off by
   default; turning one off stops its job's later starts, not a run already under way, and keeps its data. Only an admin
   password session may see or change it. Every change writes an `account_events`
   row with secrets left out. `CAIRNBOOK_ADDONS=off` disables all add-ons, for
   recovery. The Admin > Add-ons page.
   **Built and merged (PR #375, issue #374, merge 4982998, 2026-12-24).** `internal/addons` (the registry, with the
   settings schema, the job declaration and `ForcedOff`), migration 0015, `Local.AddonList`,
   `AddonSet` and `AddonSettingsSet`, and the page with four routes. When this item merged, production
   registered no add-on (`addons.Builtin()` was empty), so the page said "No add-ons are built in yet"; a test
   registers its own. Item 10 has since registered the AI review. A job is only declared (`addons.Job`): the scheduler is item 2 cut (b), and the add-on's `Active` flag
   (on, and not forced off) is what it tests before it starts one. The three
   audit actions are `addon.enable`, `addon.disable` and `addon.settings`. `serve` reads
   `CAIRNBOOK_ADDONS` (the one Cairnbook environment variable it reads) and, set to `off`, shows every add-on as
   forced off, refuses a switch and a settings change, and says so on the page and in the log.
2. **Outbound client and background job.** The server makes no outbound call today
   and has no job scheduler. The only timer is the sign-in failure summary
   (`internal/server/handler.go:93-101`); the sessions sweep runs from requests; and the
   only HTTP clients in non-test code are in `internal/client` and `cmd/cairnbook`. A job in
   `cairnbook serve` wakes, takes a single-run lock and writes a run row. It never
   runs inside a request (the write timeout is 30 s, `handler.go:24`). `next_run_at`
   lives in the database, so a restart does not lose a run (a run is at least once, see cut (b) below); after
   downtime it runs once and does not catch up; runs do not overlap (see cut (b) below); it backs off on
   errors, honours `Retry-After`, and pauses after repeated failures with a notice
   on the dashboard. The outbound client requires HTTPS except for loopback or an
   explicitly allowed private address, follows no redirects (`internal/client`
   already refuses them, `client.go:86`), blocks link-local and cloud-metadata
   addresses after DNS resolution, and caps response size and time. Changing the
   base URL clears the stored key, so a saved key cannot be sent to a new host.
   *This item is larger than one pull request. Cut: (a) the outbound client, with
   the HTTPS, redirect, address and size rules and tests against a local test
   server; (b) the job scheduler, with the single-run lock, the run row, restart and
   back-off behaviour; (c) the dashboard notice and the cleared key on a changed URL.*
   **Cut (b), the job scheduler, is built and merged (PR #385, issue #379, 2026-12-29); (c) is built and merged (PR #403, issue #400, described below), except that the cleared key on a changed URL is built and merged in PR #404 (with item 10's first cut, below), and (a), merged in PR #384, is described in the paragraph after this one.**
   `Scheduler` in `internal/server/scheduler.go`, started by `cairnbook serve` (inside `buildHandler`) and stopped
   with it, and migration 0016 (`jobs`, `job_runs`; one way). It wakes every 30 seconds. A job runs only when
   its add-on is active when the run starts, asked through `Local.AddonActive`, which shares one expression with `AddonList`'s
   `Active` (`addonActive`) and needs no admin session. `next_run_at` and the lock are in the database; the
   lock is one row update in a write transaction, so two schedulers or two ticks never overlap, as long as a job
   returns when its context ends (the run limit is 30 minutes); the lock lapses after that limit plus a minute,
   so a dead process does not hold it for good, but it is not renewed (no heartbeat), and the clocks of the
   processes must agree to within that minute. A run is at least once: a crash, or an end-of-run write that
   fails its three tries, can repeat a run once after the lock lapses. A job seen
   for the first time is due at `Cadence.Next(now)` of a `Job.CadenceNow` read: one interval later (`addons.Job.Every`, 24 hours when 0, or the
   schedule setting), or the next time of day for a daily schedule; after downtime it runs
   once and is due at the next scheduled time after that run. A failure backs off 1, 2, 4, 8 minutes (cap one hour),
   waits at least the job's `addons.RetryAfter` (cap 24 hours), and the fifth failure in a row pauses the job:
   `jobs.paused` is set, and (in cut (b)) nothing resumed it; cut (c) below adds that. A run still under way when its add-on is turned off is
   cancelled at the next tick and recorded `canceled` (not a failure), and one under way at shutdown is cancelled
   and recorded the same way; a shutdown cancel keeps the due time, a turn-off cancel sets it to the next scheduled
   time after the run ended, and a due job whose add-on is off has its due time moved to the next scheduled time from
   now at each tick, so turning it back on waits for it. The schedule is read at each tick, and a stored due
   time later than the schedule now in force could set is pulled in (`store.PullInJob`: not for a paused, running
   or failing job), so a change to a sooner schedule applies within a tick; a change to a later one applies after
   the one run due at the old time. If the add-on goes off and on between two ticks, with no run under way,
   no tick sees it off and a due job may start at once. The cancel comes at the next
   tick, so a run can make calls for up to 30 seconds after the turn-off: **a job that makes outbound calls
   (cut (a)'s client, and item 6) must check `AddonActive` before each call.** The text of a failed run's error
   is stored with Cairnbook keys and `Bearer` tokens removed (in cut (c), also anything the `internal/secrets`
   patterns find), so a job must never put a prompt, a response
   body or a provider key in it (the `addons.Job.Run` comment says so). Each run writes a `job_runs` row, which has a
   `detail` JSON object for the counts, tokens and cost of item 6. On main, production registers one add-on and its job: the AI review (item 10, first cut, PR #404, merged,
   which declared no job then; PR #408, merged, declares the review job, which the server binds at start, item 6
   cut (d)), so that job runs while the add-on is on and an admin has ticked a project. (`addons.Builtin()` was
   empty before PR #404.)
   A job whose schedule cannot be read is not started, and the scheduler logs it at Warn (at most once an hour
   per add-on, even across a good read) and at Info, once per Warn, when it can be read again. The scheduler's header cited CONTRACT item 98, which it does not implement; the
   citation is now item 94 only.
   **Cut (c), the paused-job notice, the resume and the pruning, is built and merged (PR #403, a74f5cd, issue #400).
   No migration.** An admin's dashboard shows a notice for each paused job (add-on, job, failures in a
   row, when it paused, and the stored error text, which is masked with the `internal/secrets` patterns again on
   the way out), linking to that add-on's card on Admin > Add-ons. The card has a "Resume job" button:
   `POST /ui/admin/addons/{key}/resume-job`, behind `adminForm` (admin password session, origin and CSRF checks), calling
   `Local.AddonJobResume`, which clears `paused`, `paused_at` and `failures`, sets the next run to `Job.NextAt(now)` (the due time
   a newly switched-on job gets: one interval from now for an every-hours job, so the admin can fix the cause first,
   and the next daily time, which can be minutes away, for a daily one), keeps the last error text
   and writes one `addon.job_resume` account event holding the add-on key and the job name only. It is refused (409) while
   `CAIRNBOOK_ADDONS=off`, for an add-on with no job and for a job that is not paused; `Local.AddonJobsPaused` lists
   the paused jobs. Both calls are admin calls under rule 13: an API key of any scope is `session_required`.
   Old `job_runs` rows are pruned from the scheduler tick, at most once an hour, 1000 rows at a time: a finished
   run goes when it started more than 90 days ago (`DefaultKeepFor`) or is not among the newest 100 of its job
   (`DefaultKeepRuns`); a run still `running` is never pruned, and the `jobs` rows are kept. The failed run's stored
   text now also has anything the secret patterns find replaced by `<redacted: kind>`, before the 500-byte cut.
   This cut does not do the cleared key on a changed base URL: no add-on has a base-URL setting yet, so that
   stays with the item that adds one (item 10's first cut, PR #404, merged, is that item).
   **Cut (a) is built and merged (PR #384, issue #381, 2026-12-28).**
   `internal/outbound` has `Client.Do` and the `Doer` interface a caller takes, so a test can
   fake it. HTTPS is required, except to loopback and to a private address in the
   `Options.AllowPrivate` list (empty by default; each prefix must lie inside 10.0.0.0/8,
   172.16.0.0/12, 192.168.0.0/16, 100.64.0.0/10 or fc00::/7; the admin setting comes with item 10).
   A redirect is an error. The address is checked after resolution, in the dialer, on the
   address that is dialled (a second check runs in the dialer's `ControlContext`), and one bad address
   in an answer refuses the whole answer. Link-local, cloud-metadata (169.254.169.254,
   fd00:ec2::254, 100.100.100.200, 168.63.129.16), unspecified, multicast and reserved
   addresses are always refused, an allow list cannot reach them, and a private address is refused
   unless allowed. A well-known NAT64 address (64:ff9b::/96) is judged by the IPv4 address it
   carries and gets no allowance; every address in the local-use prefix 64:ff9b:1::/48 is refused
   as reserved (D3, 2026-12-28). The response size and the whole call have limits (defaults 4 MiB
   and 60 s, both set by the caller); the size limit counts decompressed bytes, because the client
   drops a caller's `Accept-Encoding` and `Range` headers and refuses a response that still names
   a content encoding other than identity (D4, 2026-12-28); a `HEAD` answer has no body, so neither
   applies to it. And an error never holds a body, a header value, a URL's query or a
   key. No code calls it yet. **Who checks `AddonActive`:** the scheduler does not guard each outbound
   call. It tests the flag when a run starts and cancels a run at the next tick after the add-on goes
   off (`internal/server/scheduler.go`), so a run can still make calls for up to 30 seconds. The job
   (item 6's run) must check `AddonActive` before each provider call, and CONTRACT item 94's "no call
   while off" is therefore tested on the job with a fake `Doer` that records calls. The client cannot
   do it: it knows nothing about add-ons and refuses that role (`internal/outbound/client.go:28-30`).
   A job that gets a `Retry-After` header reads it from `Response.Header` and returns it as
   `addons.RetryAfter`. **Left for (c) and item 10:** the dashboard notice and a way to resume a paused job.
   Where the key comes from is item 3 (merged, below). The admin setting that fills `AllowPrivate` is the AI
   review's `allowed-ranges` setting (item 10, first cut, PR #404, merged). Clearing the key when the base
   URL changes is built with the AI review's settings (item 10, first cut, PR #404, merged):
   `AddonSettingsSet` deletes the key in the same save and writes an `addon.key_clear` event, and the base URL
   is checked against the allowed ranges of the same save.
3. **Provider key storage.** Backups contain the database, so a plain-text key
   would be in every backup. Encrypt it with a key held outside the database (a
   0600 file or a systemd credential), or support supplying the key by environment
   or file only, which stores nothing. After a restore without the encryption key
   the add-on turns off and asks for the key again. The key is write-only: shown
   afterwards as set or not set, with the last four characters. Logs never hold the
   key, the prompt or the response body.
   **Built and merged (PR #394, issue #393, migration 0017, 2026-12-29).**
4. **Shared rubric.** The rules in `plugins/claude-code/commands/review-learnings.md`
   must not be copied into Go and left to drift. `go:embed` cannot reach a parent
   folder, and no `go:embed` site reads `plugins/` today, so the source lives in a
   Go package folder (for example `internal/review/`), with a test that reads the
   plugin command file and checks the two agree. *Built and merged (PR #383, 2026-12-28):
   the four verdict lines are `internal/review/rubric.md`, embedded with `go:embed`, and
   the test fails unless the plugin command carries them word for word, and fails if the
   command has any other verdict bullet. The four lines are the verdict rules only. The
   command also holds rules the server review needs (what makes a learning redundant, the
   reason length, citing only what was read, and the directive-proposal rules); they are not
   in `rubric.md` yet, and item 6 adds them there, with a test, as each cut needs them.*
5. **Secret pattern check, before the first live run.** The server redacts
   Cairnbook's own keys from logs (`handler.go:198-206`) but nothing checks
   learnings or close records for other secrets. Add one pattern check for common
   keys, tokens and private keys: warn when an agent writes one, and hold back any
   learning that matches from the AI review. Pattern checks miss things, and the
   docs say so.
   **Built and merged (PR #380, issue #378, 2026-12-28).** The operator chose "warn and hold back" on
   2026-12-24. `internal/secrets` finds ten kinds (a PEM private key header, AWS access key ids,
   GitHub, Slack, Anthropic, OpenAI, Google and Stripe keys, JWTs and Cairnbook's own keys) and returns
   a kind and a byte range, never the text. Core checks the free text of every agent write after it
   commits (`task_start`, `task_update`, `task_close`, `step_plan`, `step_add`, `step_update`,
   `event_log`, `learning_add`, `learning_recommend`, `directive_propose`). The write succeeds, and the
   answer carries a `warnings` list that names the field and the kind and never the value, so the API,
   MCP and the CLI (which prints it to stderr) all get it. The list is proposed as CONTRACT item 109.
   `core.HeldBack` and `core.SplitHeldBack` hold back a learning whose title, body, target, rationale
   or example matches; they are computed from the text, so there is no column and no migration, and
   item 6 must build its input through one of them. The Learnings page marks a held-back proposed
   learning. Not covered: close records of a task are not read by `HeldBack` (item 6 gathers them as
   evidence and must check them, and any other agent-written text it gathers, with `secrets.Scan` or
   `secrets.Contains` itself; the requirement is in item 6's evidence bullet and cut (b)), and a secret with no
   fixed shape is missed. Admin > Redact is the remedy for a real leak.
6. **Per-project learnings review.** The scheduler needs a caller with no key.
   `callerFor(ctx, true)` (`internal/core/local_learnings.go:114`) reads the
   project and agent from the request context, and only `usage-collector` is
   reserved (`internal/core/account_policy.go:70`). A reserved name such as
   `ai-review` needs the same reservation, so that no human key can be named it.
   The run checks `AddonActive` before each provider call (item 2, cut b), and decides again, for the stored
   `error` text of `jobs` and `job_runs` as well as for `detail`, whether any of it can hold agent text, or
   whether the scheduler's redaction must be widened first.
   Per project, one at a time (`LearningRecommend` and `DirectivePropose` are
   scoped to the caller's project, and another project's id is `not_found`, so
   per-project works under today's rules):
   - list proposed, non-deferred learnings with no current suggestion from this
     reviewer;
   - the server gathers the evidence itself: active directives, similar accepted or
     applied learnings through search, and the source task's close record; the model
     gets it as input, with no tools, and cannot browse. Any agent-written text gathered
     as evidence (the close record, a recommendation's `reason`, any other) is checked
     with `secrets.Contains` or `secrets.Scan`, and text that matches is left out of
     the input, as `HeldBack` does for a learning;
   - ask for output matching a JSON schema, one entry per learning (verdict,
     reason, cited ids, superseded-by id); core validates everything and rejects
     unknown ids, ids not in the supplied evidence and over-long reasons (cap 2000
     runes, `local_learnings.go:48`), and never trusts provider-side schema
     enforcement alone;
   - write suggestions through the existing core calls under the reserved name; a
     learning must be `proposed` (`local_learnings.go:152`);
   - skip a learning whose evidence has not changed since its last suggestion
     (a stored hash of the input);
   - draft directive proposals from lessons repeated in the project
     (`DirectivePropose`: at most 20 evidence items, `local_proposals.go:14`; 800
     character budget);
   - record counts, tokens, cost, duration and errors on the run row.
   A run history page, and a label on each suggestion that shows it came from the AI
   review and which model.
   *This item is larger than one pull request. Cut: (a) the reserved `ai-review`
   name in core, with its tests; (b) evidence gathering and the input hash, which
checks every piece of agent-written text it gathers with `secrets.Contains` or
`secrets.Scan` and leaves matching text out of the input; (c) the
   output schema and its validation in core, with a fake provider; (d) writing
   suggestions through the core calls and the run rows, and setting the batch size
   from the learnings-per-run setting (cut (b)'s `ReviewInputs` returns at most 20
   inputs per call, newest first, and takes no limit of its own, so (d) must pass the
   setting in or replace the constant; a learning whose run failed or was refused keeps
   no hash and takes a slot on every call, so (d) must handle that, for example with a
   retry back-off or a per-learning failure record, or the newest failing learnings can
   keep the older ones from being reached); (e) directive proposals from
   repeated lessons; (f) the run history page and the label. Each cut is its own
   review.*
   *Where the review's rules come from.* The review's rules come from `internal/review`
   (item 4), in every cut. A rule a cut needs from
   `review-learnings.md` (redundancy, reason length, cite only what you read, the
   directive-proposal rules) is added to `rubric.md` and to its drift test, and is never
   copied into Go. Cut (e) needs the directive-proposal rules of step 5 of the command, and the
   evidence and output-schema cuts need the rules on what to cite and how long a reason may be.
   *Cut (a) is built and merged (PR #383, 2026-12-28): `ai-review` is refused as a username, a
   key name, and the agent of every write (CONTRACT item 96 lists what differs from its wording).*
   *Cut (b) is built and merged (PR #401, 3e45666): `core.Local.ReviewInputs` lists a project's proposed,
   non-deferred learnings, drops the held-back ones (`SplitHeldBack`), gathers each one's evidence
   (directives in force, similar accepted or applied learnings, the source task's close record), leaves
   out any gathered text that matches a secret pattern, and hashes the input; the hash is stored by
   migration 0018 (`review_inputs`, one way), so an unchanged learning is skipped. No provider call, no
   suggestion written, no UI. CONTRACT item 111 is proposed; DESIGN §10.4 describes it.*
   *Cut (c) is built and merged (PR #395, a re-land of #392, issue #391, 2026-12-29): `core.ValidateReviewOutput` refuses a reply as a whole when any entry or the JSON is bad (CONTRACT item 97), and the rules on citing and reason length are in `rubric.md`.*
   *Cut (d) part 1, the provider clients, is built and merged (PR #408, 3c3dd4a, issue #407, 2026-12-31): `review.Completer`
   with an Anthropic Messages client and an OpenAI-compatible Chat Completions client in
   `internal/review/provider.go`, sending only through `outbound.Doer`, with the key in the provider's auth header
   alone and in no error, and a 429 or 503 with `Retry-After` mapped to `addons.RetryAfter`; DESIGN §10.4 says
   what is sent and how the base URL joins the path. Tested against a fake server. No job, no suggestion
   written, no migration.*
   *Cut (d) part 2, the run, is built and merged in the same PR #408 (3c3dd4a, issue #407, 2026-12-31): `internal/reviewrun`
   adapts the client to `review.Provider`, runs from the scheduler every N hours or once a day (the schedule is
   read in one place, `Job.Schedule`, over `addons.ScheduleFromValues`, and the scheduler reads it through `Job.CadenceNow`), makes no call with the add-on off and checks `AddonActive` before each call, reads
   and sends only the ticked projects, takes its batch size from `learnings-per-run`, validates every reply
   through `core.ValidateReviewOutput` (a refused reply writes nothing), and writes one suggestion for each
   learning as `ai-review` through `core.Local.ReviewRecommend`, changing no status. A run does not start without
   a stored key unless the base URL is a local server. A learning whose reply failed is backed off (migration
   0019 `review_run`, **one way**: `review_failures`, and `review_spend` for the add-on's spend by UTC day, which
   is where its usage is recorded and not in `token_usage`). Tokens per run and, for a priced model, cost per day
   and per month stop the run; a model with no price has the token limit alone, and the run row says so. The
   run row holds counts only. **Not built, and not buildable here:** the limit on new directive proposals per run
   is carried to the run row but cannot be enforced, since the output schema has no proposal until cut (e);
   this is a gap between item 8's wording and the schema, not a conflict with the code, and cut (e) closes it.
   DESIGN §10.4, "The run", describes it all.*
7. **Directive review.** A second pass in each run that flags directives that
   say the same as another or contradict one, are close to or past `review_by`, are
   contradicted by newer accepted learnings or close records, or are too vague to
   check or over the 800-character budget. It suggests reaffirm, retire, merge or
   reword, with a reason and citations; the operator decides. There is no
   suggestion record for directives today (the tables are `learning_recommendations`,
   `directive_proposals`, `directive_reaffirmations` and `learning_decisions`), so
   this needs a new table, a core call, a CONTRACT item and a place on the
   Directives page.
8. **The 12-directive cap.** Calls return at most 12 directives, ranked agent,
   then project, then global, newest first (`internal/core/local_directives.go:78-95,
   137-140`; D16). The count of omitted directives already exists
   (`DirectiveList.Omitted`, `:163`) but not which ones. Show on the Directives page
   which active directives are left out, per project and role; give the reviewer the
   count and have it prefer merging or retiring to adding; limit new proposals per
   run. Do not raise the cap as the fix: D16 set it on purpose. *The Directives page part
   (which directives are left out, per project and role) is built and merged (PR #388, issue #387, 2026-12-29); it adds
   `cap_omitted` to `directive_browse` (CONTRACT §9 item 110, proposed). The reviewer's share of
   this item is built and merged in PR #408 (3c3dd4a, 2026-12-31), except the limit on new proposals: the input carries
   `directives_left_out_by_cap` (`ReviewInputs.DirectiveCapOmitted`, the count over every role), and `rubric.md`
   and the plugin command (0.7.2) have a rule to prefer merging or retiring to adding when it is above 0. The
   per-run proposal limit is read and shown on the run row, and is enforced when cut (e) of item 6 adds
   proposals to the output.*
9. **Learn from the operator's decisions.** Give the reviewer the operator's
   recent rejections and overrides for the same project, with their notes, so it does
   not repeat refused suggestions. Record agree or override for each suggestion from
   the first run; the build checks what `learning_decisions` already records.
10. **Settings, limits and cost.** The add-on's settings in Admin > Add-ons > AI
    review: enabled (off by default); provider type (`anthropic` Messages API or
    `openai-compatible` Chat Completions, which also covers gateways and local
    servers such as Ollama); base URL; API key; model, with a "Test connection"
    button; schedule (every N hours, or daily at a time with a named time zone;
    default 24 hours); scope (opt-in per project, a new project starts off, with
    "select all"); limits (learnings per run, new directive proposals per run, tokens
    per run, cost per day and per month); "Run now", which starts a background run and
    returns to the run page. Cost is priced through the existing `model_prices` table
    where possible. `token_usage` requires a project, a session id and a unique
    message id (`0011_token_usage.sql:81-83`), so the build decides how the add-on's
    own usage is recorded. A model with no price has no cost cap: fall back to the
    token cap and say so. Anthropic's Batches API (50% of the standard price, up to
    24 hours, not eligible for zero data retention) is a later option, not part of the
    first version. The settings list also holds the allowed private address ranges (empty by
    default; each inside 10.0.0.0/8, 172.16.0.0/12, 192.168.0.0/16, 100.64.0.0/10 or fc00::/7),
    which fill `outbound.Options.AllowPrivate` (item 2a).
    *This item is larger than one pull request. First cut: built and merged in PR #404 (issue #402, 14c33c8).* It registers the add-on (off by default, network calls declared, **no job and no provider call**, so
    Admin > Add-ons now lists it in production), its settings schema with every value checked in core (provider
    type, base URL, model, run every N hours, the opted-in projects, the three per-run limits, cost per day and
    per month in US cents with defaults $1 and $10, and the allowed private ranges, read by
    `outbound.ParseAllowPrivate`), the per-project opt-in (a project is off until ticked, "select all", D48's
    notice shown), the write-only provider key form, and the Active display. **Deferred:** "Test connection",
    "Run now" and the run history page (cut (d) of item 6 is built and merged in PR #408, but it builds the scheduled run
    only; these three are still not built, and "Run now" needs a route and the page);
    and a per-project record of the admin who accepted the notice (CONTRACT item 98), which needs a migration: the
    audit row of a change to the project list names the admin and the time, not the project.
    *Daily schedule: built and merged (PR #411, 5d59c4c, 2026-12-30; no migration).* The schedule is a choice, `every-hours` (the default,
    24 hours) or `daily` at `HH:MM` in a named time zone (default `UTC`); core checks the time of day and loads
    the zone with `time.LoadLocation`, and refuses a bad value. The job model gains `Job.Daily` and `Job.Next`,
    which the scheduler used for every due time (cut (d) of item 6 replaces its calls by `Job.CadenceNow` and
    `Cadence.Next`, which read the saved schedule first; `Job.NextAt` is the two in one call, and only the admin's
    resume uses it); a time a clock change skips runs once at the jump, and a
    time shown twice runs once (DESIGN §10.3). The zone database is compiled in (`time/tzdata`, about 400 KB, measured on 2026-12-30 for linux/amd64), so a
    zone name loads on a host with no zoneinfo. Cut (d) of item 6 (PR #408) reads the saved schedule: the job
    reports it through `Job.Schedule` (`addons.ScheduleFromValues` over the stored values), and `Job.CadenceNow`
    with `Cadence.Next` is the one due-time calculation. No CONTRACT item changes.
11. **Bulk decisions and a duplicate check.** Assessed under "Other improvements" in
    §10; the operator accepted them on 2026-12-28, to be built at the end of M6.8, as two more items.
    Not built.

**Detail.** M6.8 is the largest of the new milestones. Items 1 to 3 deliver the
add-on switch with no AI in it. If M6.8 runs long the operator can split it after
item 3. Cross-project grouping (a global directive drafted from lessons in several
projects) is not in M6.8: it needs a contract change, a server-internal call that
takes evidence as (project, id) pairs without widening what agent keys can do, and
sits in After the pilot. The privacy position is D48: learnings and close records
go to an outside provider only for projects that opt in, after a notice is shown and
the accepting admin is recorded. The shown notice and the list of what is sent are
documented.

### M6.9 Project skills (proposed 2026-12-31, awaiting the operator; not built)

*Proposed 2026-12-31, awaiting the operator.* D56. The operator raised the idea on 2026-12-31:
documents of procedures that belong to a project, that are created and improved over time, are
kept in Cairnbook and are used for later tasks. Nothing here is built, and no CONTRACT item is
written for it: contract items come when it is built.

- **Why M6.9.** The decimal labels M6.5 to M6.8 are the work between M6 and M7, and this is
  one more of the same kind, placed after M6.8 and before M7 Pilot. It follows M6.8 because it
  uses what M6.8 builds: the secret check (item 5), the add-on registry, and, as a later add-on
  use, the AI review. It stays out of M7 so the pilot does not test a new kind of instruction
  at the same time as the first real use. The operator may move it (question 15 below).
- **Goal.** A procedure that works ("how we upgrade this server", "how to add a migration in
  this repo") is written once, kept with its history, improved by what later tasks learn, and
  put in front of an agent only when the task needs it, with the operator deciding every change.
- **Status (2026-12-31).** Proposed; not built.
- **Exit check.** In a live run on `cairnbook-test`, the operator ratifies a proposed skill and
  then a proposed edit to it. Each version keeps its proposer, its ratifier, the date, and the
  tasks and learnings it cites. `recall` for a matching goal returns the skill's title and
  when-to-use within the budget, and not its full text. A proposed text that matches a secret
  pattern is refused, and nothing is stored. An API key of any scope is refused on ratify, edit,
  decline and rollback, which a password session with the operator or admin role does in the web UI
  (question 21). A rollback to version 1 restores its text and keeps version 2 in the history.
- **Next action.** The operator answers questions 15 to 21 in §10 and adopts or rejects D56.
  Nothing is built before that.

**What a skill is.** A procedure document, longer than a learning or a directive, held for one
project or for all of them (question 16). It has a title, a short when-to-use line that `recall`
matches on, the body, and a version number. Every version records who proposed it, who ratified
it, when, and the tasks and learnings it cites. The three kinds of stored guidance differ:

| Kind | Holds | Size | When it reaches an agent |
| --- | --- | --- | --- |
| Learning | One fact | A few sentences | When `recall` or search finds it, once accepted |
| Directive | One short rule | About 800 characters, a budget that only warns (#306, CONTRACT item 61) | Always, at most 12 per call (D16) |
| Skill (proposed) | A procedure, with steps and checks | A size budget, open to decision (question 17) | Only when its when-to-use line matches the task |

**How a skill changes.**

1. An agent proposes a new skill, or an edit to one, at task close or when a lesson applies. The
   proposal cites the tasks and learnings behind it, as a directive proposal cites its evidence.
2. The operator ratifies, edits or declines each proposal. Ratifying makes the next version.
   Nothing changes a skill's text without that decision, made in the web UI in a password session
   with the operator or admin role (question 21). Agents only propose, through an agent-key call.
3. Every version is kept. A rollback makes an earlier version the current one by a new
   version row; it deletes nothing.
4. The M6.8 AI review may later draft the merge of accepted learnings into a skill's text. This
   is an add-on use that comes after the first cut, it only suggests, and it is a proposal like
   any other (question 19). Whether skills take over any directive use is question 20.

**Delivery.**

- `recall` at task start returns the skills that match the goal, by title and when-to-use line,
  within a budget, as it returns directives today. The full text is fetched on demand.
- Two MCP calls are proposed, `skill_list` and `skill_get`, and so is an agent-side
  `skill_propose`. These names are proposals, and nothing about them is adopted.
- An optional `cairnbook skills sync` is proposed to write the ratified skills as `SKILL.md` files
  for tools that read skills from disk. It writes only ratified text, never a proposal, and the
  format is question 18.

**Safety.** Agent-written text becomes instructions for later agents, so a skill is a larger
version of the risk named in §7 as prompt injection and memory poisoning: one bad edit steers
every task that loads the skill. The proposed rules:

- The operator ratifies every change. No path changes a skill without it. Ratifying, editing,
  declining and rolling back a skill need a password session in the web UI, with the
  operator or admin role, plus the usual CSRF and origin checks (question 21). No API key of any
  scope can do any of them, and a UI session signed in with a key does not count. This is
  stricter than directives today: `DirectiveRatify` has a key-authenticated route
  (`/operator/directive_ratify`), so an operator key can ratify a directive now (CONTRACT
  section 8, DESIGN section 5.4). Admin actions are already session-only (D44).
  The reason for the difference is that a skill is long instruction text loaded into later tasks.
- The secret check (`secrets.Contains` and `secrets.Scan`, M6.8 item 5) runs on every proposed
  text. A text that matches is refused: the proposal call fails and nothing is stored, so it
  never reaches ratification or any AI review. This differs from learnings, where the write
  succeeds with a `warnings` list and the learning is only kept out of AI review input.
  Requirement: the skills tables must be added to the Admin > Redact table list (D53) and to
  its guard test when they are built.
- A size budget per skill, proposed and open to decision (question 17), so a skill stays
  readable and cannot crowd out the task.
- Prompt injection is a named risk. A proposal may quote text a tool returned, a web page or an
  issue, and that text could carry instructions. The operator sees the proposal's text and its
  cited sources before ratifying, and a skill never loads from a source the operator did not
  ratify.
- A skill is shown to the agent as ratified project guidance, with its version, so an agent can
  say which version it followed in the task record.

**Items, each about one pull request (proposed).**

1. The store, core and contract: skills, their versions and proposals, the secret check and
   the size budget on every proposed text. A migration, which is one way, so it needs a backup
   and an upgrade page like any other.
2. The web UI: a Skills page with proposals, ratify, edit, decline, history and rollback.
3. `recall` and the MCP calls: matching skills in `recall` within the budget, `skill_list`,
   `skill_get`, `skill_propose`.
4. The plugin: the skill text says when to propose a skill edit (at task close, or when a lesson
   applies) and to check `skill_list` first.
5. Optional: `cairnbook skills sync`, then the AI review drafting merges (questions 18 and 19).

### After the pilot (proposed 2026-12-22, awaiting the operator; not built)

*Proposed 2026-12-22, awaiting the operator.* D46, D51. Real use shows what is worth
cleaning, so these wait for the pilot.

- **Goal.** Shrink and tidy the database only where real data shows it is worth it,
  with nothing deleted that the operator did not choose.
- **Status (2026-12-22).** Proposed; not built.
- **Exit check.** On a copy of the live database, prune reports what it would remove
  and changes nothing without the apply flag. After an applied run, conformance
  passes, task and cost totals are unchanged, search returns no hit for a deleted row,
  and the file is smaller.
- **Next action.** The operator decides where this sits (open question 7 in §10) and
  D51. The first issue is `cairnbook db compact` (item 1).
- **Where it sits: recommendation.** A small milestone after M8, not part of M8. M8's
  exit check is about the cut-over (no harness writes to bishop-memory, backups
  verified by a restore); code that deletes rows would mix that risk into it. It also
  needs the volumes M8 produces, and the operator's choice of which retention rules to
  turn on.

**Items, each about one pull request.**

1. **Compaction.** `cairnbook db compact`, a maintenance command run with the
   server stopped or at a quiet time. SQLite facts: deleting rows does not shrink the
   file, `VACUUM` does; `VACUUM` rewrites the file, needs spare disk space and blocks
   writers; in WAL mode the file shrinks only after a checkpoint; moving an existing
   database to `auto_vacuum=INCREMENTAL` needs one full `VACUUM`, and the
   recommendation is not to (open to decision). Include `PRAGMA optimize` and the FTS5
   `optimize` command. The same umask and exclusive-open concerns as `backup` apply
   (`internal/store/backup.go:152,183`).
2. **Retention.** The default is keep everything: this product is a memory, and
   automatic deletion is the risky part (D51). A rule per table says whether it may
   be pruned, after how long, what is lost and what references it. Starting position:
   - Never pruned: learnings, directives, decisions, proposals, prices, price locks,
     `account_events` (a retention period needs its own decision), close records,
     lessons and mistakes.
   - Candidates, opt-in: journal `events` of tasks closed long ago (export first, then
     prune); `token_usage` (roll up to daily totals, then prune raw rows; totals must not
     change, and the rows have no delete trigger, unlike the four append-only tables;
     `price_id` references must stay valid); superseded recommendations; the agent
     `sessions` table (migration 0001, never pruned).
   - Allowed to delete automatically (D51): expired UI sessions and old AI run logs.
   - Requirements: off by default, a dry run first, a backup before any deletion,
     batched deletes, an audit row, a read-only summary on Admin > System, and only an
     admin password session may change a retention setting.
   - **Expired sessions today.** They are not deleted at password sign-in. A key
     sign-in deletes them (`internal/core/signin_key.go:95`, and
     `internal/auth/session.go:203`), and every session check runs an hourly sweep
     (`session.go:332-339`, called at 246 and 250). Password sign-in
     (`internal/core/signin.go`, `sessionPhase`, then `internal/store/user_sessions.go`)
     does not, so the comment at `session.go:24-25` ("A sign-in always cleans up") is
     true for key sign-in only. Open question 9 in §10.
3. **Search index and bulk deletes.** DESIGN §3.5 says update and delete find a
   search row by scanning the index (`docs/DESIGN.md:343-345`), so a bulk prune will be
   slow. Measure it on a copy of the live database, and plan a drop-and-rebuild of the
   index for large runs.
4. **Global directives from several projects.** A server-internal call that accepts
   evidence as (project, id) pairs, without widening what agent keys can do; the
   AI review's second stage.
5. **Key expiry.** Keys can be revoked but have no expiry date (`0004_api_keys.sql`
   columns: id, name, hash, scope, created_at, last_used_at, revoked_at; `owner_id` from
   0012). Plan an optional expiry and a notice for keys unused for 90 days.
6. **Notifications.** Send the M6.7 item 4 warnings by webhook or email, as a second add-on.

### M9 PostgreSQL (order adopted 2026-12-22, not built)

**Order adopted 2026-12-22 (D46).** D52 adopted by the operator as written, 2026-12-28
(operator decision, 2026-12-28). The operator asked for this to be looked into
thoroughly.

- **Goal.** A server can run on PostgreSQL instead of SQLite, chosen at start, one
  backend per server, with SQLite still the default.
- **Status (2026-12-29).** Its place in the order is adopted (D46) and so is D52 (2026-12-28, with
  question 6 answered); the spike (item 1) is merged (PR #390, 2026-12-29) as code reading and a compiled
  prototype, and points to Option 1;
  its five database tests are not run yet (see "Spike result" below). Items 2 to 7 are
  not built. It is more work than "After v1" said before 2026-12-22 (see below).
- **Exit check.**
  - The conformance suite passes on both backends, including over HTTP.
  - Two processes creating tasks at once never share an id.
  - A copy of the live SQLite database moves to Postgres with matching counts and
    hashes, and a scripted flow gives the same results on both.
  - Backup and restore for Postgres are documented and rehearsed.
  - An existing SQLite user sees no change.
- **Next action.** Item 2, the dialect layer and baseline, starting with its cut (a),
  placeholder rebinding in the `Querier`, and cut (b), `RETURNING id`. Both can land on
  SQLite alone. Before item 2 starts, run the spike's Postgres tests once against a real
  server (see "Spike result", "Not run").
- **Why, honestly.** At the current size SQLite is not the bottleneck. Postgres is for
  teams that already run it, managed backups, and more than one server process later.
  Never write to both at once: that adds a second source of truth and a class of
  partial failures for no gain. Moving between them is a one-off copy.

**Items, each about one pull request unless the item says it is cut into more.**

1. **Spike.** Settle the structure on three functions: `AllocateTaskID`, `Search` and
   `ListLearnings`. Do not adopt an ORM. *Done 2026-12-28 and merged in PR #390 as code reading and a compiled
   prototype, which points to Option 1; the five database tests are written and not run
   yet. The prototype is kept behind the `pgspike` build tag; see "Spike result" below.*
2. **Dialect layer and baseline.** Placeholders rebound in the `Querier`, `RETURNING id`
   in place of `LastInsertId`, a Postgres baseline migration equal to the current SQLite
   schema in its own folder (later migrations exist in both with the same number, checked
   in CI), an advisory lock while migrating. Driver: `pgx` v5 through `database/sql`; it is
   pure Go, so the no-C-toolchain rule holds.
   *This item is larger than one pull request. Cut: (a) placeholder rebinding in the
   `Querier`; (b) `RETURNING id` at the 12 `LastInsertId` sites, which SQLite also
   supports, so it can land first; (c) the Postgres baseline migration and the CI
   check that later migrations match; (d) the advisory lock while migrating.*
3. **Locking.** `WithTx` takes one transaction-level advisory lock, which keeps the
   single-writer behaviour every existing rule was written against. Relax it later, rule by
   rule, with tests. `WithReadTx` needs Repeatable Read, read only.
4. **Search and guards.** `tsvector` with a GIN index, `ts_rank`, `ts_headline` with the
   `simple` configuration; conformance checks which rows match, not their order;
   `ts_headline` runs only on the page returned, keeps `[` and `]` as markers, and its
   output is still escaped. The 15 guard triggers become PL/pgSQL.
   *This item is larger than one pull request. Cut: (a) search, with the `tsvector`
   index, ranking, headlines and the conformance cases; (b) the 15 guard triggers,
   in as many pull requests as the review needs, grouped by table.*
5. **Configuration and CLI.** `CAIRNBOOK_DATABASE_URL` or a file, so the password is not
   in the process list; never print the URL; require TLS for a non-local host unless
   overridden. `key`, `user`, `backup` and `restore` (and `serve`) take `--db`; each accepts
   a Postgres target or refuses clearly.
6. **Copy command.** `cairnbook db copy --from … --to …`, offline, into an empty target;
   keeps ids, resets sequences, rebuilds search, and verifies row counts and content hashes
   per table; the source is never changed.
7. **CI and docs.** Store tests and the whole conformance suite against both backends, on
   the oldest and newest Postgres versions chosen. Several server processes stay out of
   scope for the first version (sign-in throttling and gates are held in memory and the
   scheduler needs one leader), and the docs say so.

**Detail: what the code shows (checked at `60dc436`).**

| Area | Found in the code | On Postgres |
| --- | --- | --- |
| Coupling | Core uses the concrete `*store.Store` and package-level functions: 454 lines in non-test `internal/core` mention `store.` (counted by line, over 26 files) | A second package needs a large interface first (the options below) |
| Placeholders | `?` throughout | `$1`, `$2` |
| New ids | `LastInsertId` at 12 insert sites | Not supported. `RETURNING id`, which SQLite also supports |
| Write locking | `_txlock=immediate` (`internal/store/store.go:36`) makes every write transaction serial. `AllocateTaskID` (`tasks.go:185-194`) and `NextDirectiveCode` (`directives.go:56-63`) read a counter and then insert | Read Committed lets two writers read the same maximum, which breaks both, and possibly the one-active-task, last-admin and sign-in guards. Duplicates are pre-checked inside the serial write transaction; no code checks a constraint error code |
| Snapshots | `WithReadTx` (`querier.go:94`), 17 non-test call sites, relies on WAL snapshots | Repeatable Read, read only |
| Search | One FTS5 table (`0001:199`) with 21 sync triggers, `MATCH`, `snippet()`, `rank` | `tsvector` with a GIN index, `ts_rank`, `ts_headline` |
| Guards | 15 other triggers, all `RAISE(ABORT, …)` (36 triggers in all) | PL/pgSQL trigger functions |
| JSON | `json_each` at `usage.go:1008`, `learnings.go:294` and in migration 0010 (line 133) | `jsonb_array_elements` or arrays |
| Null comparison | `IS ?` in `users.go:287-288` (three uses, a compare-and-set update) | `IS NOT DISTINCT FROM` |
| Text order | ISO timestamps and task id ranges compared as text | `COLLATE "C"`, or results depend on the server's locale |
| Null order | Nulls sort first ascending | Nulls sort last. Check every `ORDER BY` |
| Types | One `REAL` column, `steps.position` (`0001:95`); `INTEGER` ids and counts | `double precision` and `bigint` |
| Errors | Only BUSY, NOTADB and CORRUPT result codes are read (`store.go:114-126`, `backup.go:24-25,241`) | Map SQLSTATE codes where used. The larger risk is the reliance on one serial writer, above |
| Backup and restore | `VACUUM INTO` (`internal/store/backup.go:102`), file locks, `PRAGMA integrity_check` (`backup.go:108-113`), and raw `sql.Open("sqlite", …)` at `backup.go:51,152,183` | `pg_dump` or managed backups |
| CLI | `key`, `user`, `backup`, `restore` and `serve` open the file named by `--db` | Accept a Postgres target or refuse clearly |

**Two structures; Option 1 chosen by the spike, 2026-12-28.**

- **Option 1 (chosen): one store package with a small dialect layer.** Shared
  queries stay single-source. Placeholders are rebound in the `Querier`, and only search,
  locking, JSON, backup and migrations have two versions.
- **Option 2: a store interface with two full packages.** Cleaner separation, but every
  query is written, tested and fixed twice.

**Spike result (2026-12-28).** Verdict: **Option 1**, as a working verdict: it rests on
code reading, a compiled prototype and the rebind test, and the five database tests have
not run. D12's wording is amended by D52 as written if those tests pass; the "If the
spike picks Option 2" clause then does not apply.

- **What was built.** A prototype of the Postgres side of the three functions, in
  `internal/store/pgspike.go` and `pgspike_test.go`, behind the `pgspike` build tag. The
  shipped binary does not link pgx, and no SQLite code or test was edited;
  `golang.org/x/sync` does move version (see "Dependency change"). Driver:
  `github.com/jackc/pgx/v5/stdlib` through `database/sql`; pure Go; no ORM. The tag was
  chosen, over a separate folder or module, so that the prototype can use the package's
  own unexported helpers and row types, which is the point of Option 1. It is a
  throw-away: item 2 builds the real layer, and may delete or reuse the file. (The
  default binary does not link pgx; see "Dependency change" below for the one version
  change that does reach it.)
- **Cost of Option 1, measured.**

  | Function | Shape on Postgres (tests written, not yet run; see "Not run") | Lines for Postgres |
  | --- | --- | --- |
  | `AllocateTaskID` | The shared function is called unchanged through a rebinding `Querier`, on a schema with `COLLATE "C"` ids. It needs the write lock (below). | 0 |
  | `ListLearnings` | Called unchanged, with its filters, keyset and offset paging, and the text comparison of `deferred_until`. | 0 |
  | `Search` | Needs its own version: `tsvector`, per-word `plainto_tsquery` joined with `&&` or `\|\|`, `ts_rank`, `ts_headline` on the returned page only. | about 100 (75 in the SQLite version); about 10 of them are checks that move into one shared function |
  | Dialect layer | `rebind` (placeholders, skipping quoted literals), a `pgQuerier` wrapper, `WithTx` with one advisory lock, `WithReadTx` at Repeatable Read, read only. | about 115 with comments |
  | Schema for the three functions | Four tables, one `tsvector` column with a GIN index, one PL/pgSQL sync trigger (21 are needed). | about 70 |

  So, on the code as written and read (no query has run on Postgres), two of the three
  functions look as if they need no change of their own, and the third needs one new
  function of about its own size. The prototype is 336 lines of code and schema,
  and 387 of tests.
- **Cost of Option 2, estimated from the code.** The store holds about 150 exported
  functions in 25 non-test files, 7,250 lines. Option 2 puts all of that behind an
  interface, then writes, tests and fixes it a second time, and core's 454 `store.`
  lines move to the interface first. The spike found nothing that Option 1 could not do
  and Option 2 could.
- **Obstacles found, and how each resolved.**
  - **Placeholders.** `?` to `$n` is a short pure function in the `Querier` wrapper. The
    wrapper must skip quoted literals; the store holds no `?` in an identifier, comment
    or jsonb operator, and a Postgres-only query must not use the jsonb `?` operator.
  - **`RETURNING id`.** None of the three functions calls `LastInsertId`; the test
    helpers use `RETURNING id`. It remains item 2 cut (b), at the 12 sites.
  - **Locking.** Without a lock two Read Committed transactions read the same maximum and
    the second insert fails on the primary key. The prototype has a test written to show
    this, and a test of 20 concurrent writers through `WithTx` (one transaction-level
    advisory lock) that should all get distinct ids. Both are in the set not yet run.
    Item 3's design rests on them.
  - **Search.** FTS5 against `tsvector` is the one place a function needs two versions.
    The word-by-word `plainto_tsquery` keeps the rule that no word is read as query
    syntax. Rank and snippet text differ from FTS5, as item 4 already says, and so does
    the way words are split (see "Known conformance risk" below).
  - **Text order.** The prototype schema declares ids and ISO times as `TEXT COLLATE "C"`,
    so that the range on task ids and the comparison on `deferred_until` need no change.
    A baseline must do the same for every such column.
  - **`IS ?`.** Still item 2 or 4 work: `users.go:287-288` needs `IS NOT DISTINCT FROM`
    and has no shared form. Not part of the three functions, so not prototyped.
- **Differs from the table above.**
  - `ON CONFLICT (...) DO UPDATE ... excluded` is used at `addons.go:77` and
    `projects.go:21,86`. Postgres takes the same form, so these are not obstacles.
  - `t.rowid` is used at `redact.go:673` and `ORDER BY rank, rowid` in `search.go`. The
    table does not list `rowid`; Postgres has none. Use the primary key (as the
    prototype's `search_index.id` does) for the order; the redact walk needs a key.
  - The shared functions already build `IN (...)` lists with `placeholders(n)`, which
    should work with the rebind unchanged (read, and covered by `TestRebind`).
  - **Other SQLite-only constructs, found by reading `redact.go:662-673`** (the redact
    find, M6.7 item 3). Not prototyped; each needs work in item 2 or 4, and the list is
    a checklist, not a count of every one in the store:

    | SQLite | Where | Postgres | State |
    | --- | --- | --- | --- |
    | `rowid` | `redact.go:673`, `ORDER BY rank, rowid` in `search.go` | A primary key | Needs work: the redact walk needs a key per table |
    | `instr(x, y) > 0` | `redact.go:662-664` (JSON columns), `redact.go:667` (other columns) | `position(y in x) > 0` (or `strpos(x, y) > 0`) | Direct, but check the case and collation rules |
    | `json_valid(x)` | `redact.go:662` | `x IS JSON` from Postgres 16 (none before); on `jsonb` columns the check is not needed | Needs work: decide whether the JSON columns become `jsonb` |
    | `json_tree(x)` with `j.type`, `j.atom`, `j.key` | `redact.go:663-664` | `jsonb_path_query(x, 'strict $.**')` or a recursive walk over `jsonb_each` | Needs work: the redact find reads text, numbers and keys inside JSON, which has no one-line match |
    | `j.type = 'text'` (the type of a JSON value) | `redact.go:663` | `jsonb_typeof(v) = 'string'` on the value | Needs work, with `json_tree` above |
    | `typeof(j.key) = 'text'` (a key is text for an object member and an integer for an array element) | `redact.go:664` | No test: a walk over `jsonb_each` reaches only object members, whose keys are always text, and array elements come from `jsonb_array_elements`, which has no key. `jsonb_typeof` does not apply, since a key is not a JSON value | Needs work, with `json_tree` above |
    | `CASE WHEN json_valid(x) THEN EXISTS (...) ELSE 0 END` mixes a boolean and an integer | `redact.go:662-664` | `ELSE FALSE`: Postgres needs one type in every CASE branch and refuses `boolean` with `integer` | Needs work: small, but it fails on Postgres as written |
  - **Known conformance risk, search tokenising (not remedied in the prototype).**
    Item 4 compares which rows match. The two engines split text differently:
    - Postgres's default parser, which `to_tsvector('simple', ...)` uses, keeps a host
      name, file name, email address or URL as one token (`store.go` is one token,
      for example). FTS5's `unicode61` tokenizer splits on punctuation, so a
      search for `store` finds `store.go` on SQLite and misses it on Postgres.
    - A word made only of punctuation (`&`) gives an empty `plainto_tsquery`. In an
      all-words search `SearchPG` joins it with `&&`, and an empty part is dropped
      quietly, so the search matches as if the word were not typed. What FTS5 does
      with the same word is not checked here; item 4's cases must record it.
    - Possible remedies, to be chosen and tested in item 4 (none is in the code): a
      custom text search configuration with a parser that splits on punctuation;
      splitting on non-alphanumerics before `to_tsvector` (in the trigger and in
      `pgTsQuery`, the same way both times, for example with
      `regexp_split_to_array(text, '[^[:alnum:]]+')`); or declaring the difference and
      writing the conformance cases to avoid it. Each remedy must change both the
      indexed text and the query, or searches will miss rows. Conformance cases to add
      whichever is chosen: `store` against `store.go`, a punctuation-only word, and a
      mixed query such as `store &`.
- **Effect on items 2 to 7.**
  - Item 2 starts from a tested rebind and a `pgQuerier` shape; its cuts (a) and (b) stay
    as written, and (a) can land on SQLite first with a test of the rewrite.
  - Item 3 stands as written (one advisory lock in `WithTx`, Repeatable Read read only
    for `WithReadTx`), pending the tests above on a real server.
  - Item 4 has a written pattern for search, compiled but never run (`SearchPG` has
    not run on Postgres). Add the SQLite-only constructs in the list under "Differs
    from the table above" to its list, and keep the 21 sync triggers in cut (b). Item 4's
    conformance cases must include the tokeniser cases under "Known conformance risk"
    above.
  - Items 5 to 7 are unaffected; the CLI and copy work depend on item 2 only.
- **Dependency change.** `go.mod` gains `github.com/jackc/pgx/v5` and its modules
  (`pgpassfile`, `pgservicefile`, `puddle/v2`, `x/text`), and `golang.org/x/sync` moves from
  0.24.0 to 0.25.0, forced by `x/crypto` and then `x/text`. No pgx package is in the
  default build's dependency list (`go list -deps ./cmd/...`), so the shipped binary
  does not link pgx. The `x/sync` bump
  is a version change in a module the default build does use (through the MCP SDK's
  `errgroup`); item 2 will import pgx unconditionally and so will carry the larger
  change.
- **Not run.** No Postgres server was available to the spike, and none was installed.
  The Postgres tests run when `CAIRNBOOK_TEST_PG_URL` names a test database and skip
  otherwise; each test works in its own schema and drops it. The prototype compiles and
  vets with the tag, and the rebind test and the open-path test (no connection detail in an
  error), neither of which needs a server, pass; the five database tests have not been run. The verdict rests on reading the code, the compile
  and the rebind test, so it is a working verdict until those five pass on a real server.
  The claims about locking and search behaviour in this section are what the tests are
  written to show, not results.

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

*Operator-approved 2026-12-22 (D46); D50, D51 and D53 adopted 2026-12-23; D47, D48 and D49 adopted 2026-12-24; D52 adopted 2026-12-28.* With the adopted order, v1
also holds M6.6b UI fit and finish, M6.7 Database care and M6.8 Add-ons and
AI review (per-project suggestions on learnings and directives, never decisions). The
Deferred column then reads: classify and grade (Later); global directives from several
projects, compaction, retention and key expiry (After the pilot, still proposed); and the
Postgres store (M9), after roll-out. Vectors, graph and documentation ingestion stay in Later.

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
  **Corrected 2026-12-22: that was too optimistic.** The sentence above stays as the
  record. The code shows more work, and the working plan is M9 (its place in the order
  adopted 2026-12-22, D46; D52 adopted 2026-12-28; the table is under M9 in §3):
  - Core uses the concrete `*store.Store` and package-level functions: 454 lines in
    non-test `internal/core` mention `store.`. A second package needs a large interface
    first.
  - SQL uses `?` placeholders, `LastInsertId` at 12 insert sites, `json_each` at two
    query sites and in migration 0010, `IS ?` in `users.go`, and text comparison of
    ISO timestamps and task ids. Each needs a Postgres form.
  - `_txlock=immediate` makes every write transaction serial. Under Postgres's default
    Read Committed, `AllocateTaskID` and `NextDirectiveCode` can hand out the same
    value, and the one-active-task, last-admin and sign-in guards may break.
  - Search is one FTS5 table with 21 sync triggers; 15 more triggers use
    `RAISE(ABORT, …)`. Both are rewritten (`tsvector`, PL/pgSQL).
  - Backup, restore and the `key`, `user`, `backup`, `restore` and `serve` commands
    open a file named by `--db`.
  - Two structures: **Option 1** (the working position), one store package with a
    small dialect layer; **Option 2**, a store interface with two full packages. A
    spike on `AllocateTaskID`, `Search` and `ListLearnings` decides.
- **Vectors and graph.** Both sit behind `Search` and `recall`; the agent tools
  do not change. pgvector for embeddings; recursive queries or a graph extension
  for links between tasks, learnings and directives.
- **Documentation ingestion.** A `documents` table and a `cairnbook ingest` command.
  Documents are read-only knowledge, kept separate from agent-written learnings
  so the trust boundary stays clear.
- **Scheduled review loop (Later).** Classify, process and grade as
  recommendations only, once the daily human review is routine and the
  dashboard shows the backlog is stable. *Operator-approved 2026-12-22 (D46): the
  per-project review of learnings and directives moves out of Later into M6.8 (the
  review's design is D47, adopted 2026-12-24). Classify and grade stay here.*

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
- **Unchecked exit checks (added 2026-12-22).** M5, M5b, M6 and M6.5 have no passed
  exit check, and M6.6 was closed by operator decision on 2026-12-22 with its exit check
  not fully met (§3, row E). New milestones built on top mean a fault found later in
  them is found under more code. *Proposed mitigation, awaiting the operator: run the
  outstanding checks before M6.7 starts (§2, D46).*
- **Data leaves the machine for an AI provider (proposed 2026-12-22).** Today the server
  calls nobody, and D43's "only counts leave the machine" is about the usage collector
  in the plugin. The AI review would send learnings and close records to a third party.
  That is a new kind of exposure, and a work project may need its employer's approval
  first, or a local model. *Proposed mitigation: opt-in per project, a notice before
  enabling, the accepting admin recorded, and a documented list of what is sent (D48).*
- **Prompt injection and memory poisoning (proposed 2026-12-22).** Learnings are written
  by agents and may carry text from untrusted sources. OWASP's AI Agent Security Cheat
  Sheet lists memory poisoning as a key risk. *Proposed mitigation: treat learnings as
  data and delimit them, give the model no tools, validate its output in core, and keep
  the operator's decision as the gate (D47).*
- **Secret storage in backups (proposed 2026-12-22).** Backups hold the database, so a
  provider key stored in it is in every backup, and so is any secret an agent recorded.
  *Proposed mitigation: encrypt the key with a key held outside the database or supply it
  by environment or file only (D47); an admin-only redact action and a procedure for old
  backups (D53).*
- **Outbound requests from the server (SSRF) (proposed 2026-12-22).** An admin-set URL
  makes the server request it. *Proposed mitigation: HTTPS except for loopback or an
  allowed private address, no redirects, link-local and metadata addresses blocked after
  DNS resolution, capped size and time, and a changed URL clears the stored key (D47).*
- **The 12-directive cap squeezes directives out (proposed 2026-12-22).** If the review
  leads to many new directives, older and global ones drop out of what agents see
  (D16). *Proposed mitigation: show what is left out, have the reviewer prefer merging
  and retiring, limit proposals per run, and do not raise the cap (M6.8 item 8).*
- **Automatic deletion in a memory product (proposed 2026-12-22).** The product is a
  memory, so deletion is the risky part. *Proposed mitigation: keep everything by
  default; only expired sessions and old AI run logs are deleted automatically, and every
  other rule is opt-in with a dry run and a backup first (D51).*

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

**Adopted 2026-12-22: D45 and D46.** Each entry says what it replaces and why. They come
from the operator's requests of 2026-12-22 and the research behind them; the facts were
checked against `main` at `60dc436`. They were proposed first and the operator adopted
both on 2026-12-22, with the name M6.6b (question 8 of §10).

- **D45 (adopted, operator-approved 2026-12-22). No horizontal scrolling in the web UI.**
  Text wraps onto more lines; a table that cannot fit at its width stacks,
  or drops low-value columns; number columns stay on one line each and never force a
  scroll. A page under `/ui` has no sideways scroll bar at 1440, 1024, 768 or 320 px,
  with long real data, and a UI test fails on `class="scroll"` or an `overflow-x: auto`
  rule on a table. *Replaces* the behaviour written only in code: "A table that has not
  been made to stack scrolls inside its card" (`internal/ui/static/app.css:533-535`)
  and `.scroll { overflow-x: auto; }` (line 220); the assertion at
  `internal/ui/tokens_tab_test.go:109` changes with it. *Extends* WEB-UI-DESIGN's
  "No sideways scroll at 320px" (line 99, phone only) to every width. No numbered
  decision states the old behaviour. *Why: the operator does not want to scroll
  sideways on task pages ("it must use more than one line of text"), and `.stack`
  changes a table only at or under 832 px, so every wider table with a long cell
  scrolls.*
- **D46 (adopted, operator-approved 2026-12-22). The order of work after M6.6, and what
  leaves Later.** M6.6 → M6.6b UI fit and finish → M6.7 Database care → M6.8
  Add-ons and AI review → M7 → M8 → After the pilot → M9 PostgreSQL → Later. The
  scheduled review and Postgres leave Later, which says "Opened only after M8". The
  plan recommends running the outstanding exit checks of M5, M5b, M6, M6.5 and M6.6
  before M6.7 starts; that was question 10, answered 2026-12-23: M6.7 starts now and the
  checks run alongside, not as a gate. The place of After the pilot in
  the order is also open (question 7, 2026-12-22). The status line and marker are
  unchanged (§9). *Replaces* the order in §2 and
  the "Opened only after M8" condition on those two items in the Later row. *Why: the
  pilot writes data that should already be protected and its backlog reviewed; none of
  M5, M5b, M6, M6.5 and M6.6 has a passed exit check (M6.6 was closed by operator
  decision with its check not fully met, §3), and more code on top raises the cost of
  finding a fault.*

**Proposed 2026-12-22: D47 to D53.** *Dated note, 2026-12-23: the
operator adopted D50, D51 and D53 as written; each says so below.* *Dated note, 2026-12-24:
the operator adopted D47, D48 and D49 as written; each says so below. D52 (PostgreSQL) stayed
proposed that day.* *Dated note, 2026-12-28: the operator adopted D52 as written, and answered question 6
of §10; D52 says so below. Nothing else changed.* Each entry says what it replaces and why. The facts were checked against `main` at
`60dc436`. Each is short; the milestone sections in §3 hold the detail.

- **D47. A scheduled AI review that only suggests. *Proposed 2026-12-22; adopted by the
  operator as written, 2026-12-24.*** An add-on (D49) runs a background job in `cairnbook serve` that reviews
  proposed learnings and the directives in force, per project, and writes suggestions
  through the existing core calls under a reserved name such as `ai-review`. It has no
  code path to `LearningDecide` or `DirectiveRatify` (tested); the operator decides.
  *Replaces part of D17* ("No scheduled review agents in v1 … the operator reviews
  proposed findings daily from the UI. Replaces D8 (already deferred). Why: token cost
  and oversight"). D17's two reasons are answered: **cost** by a budget cap (tokens per
  run, cost per day and per month; the figures are open question 4 in §10) and
  **oversight** by "suggestions only, no path to decide or ratify", with the operator's
  daily review unchanged. D8 is already superseded by D17 and stays so. *Amends
  DESIGN §7* ("The runner is engine-neutral: any client that can run an agent with the
  review-loop MCP profile can drive it") so that the runner may also be the server,
  driven by a timer; "the agents never change a finding's status" stays and gains the
  test. *Also amends DESIGN §7's heading and opening line* ("## 7. Review loop (optional,
  later)", "Written fresh after the core is in use, guided by bishop-memory (PLAN.md,
  Later)"): the review would be built before the pilot, not later. *Amends CONTRACT
  §1.1* (`docs/CONTRACT.md:74`: "There is one named exception", meaning the reserved
  name `usage-collector`) and *§9 item 79* (`docs/CONTRACT.md:1406-1407`: "This is the one named exception
  to §1.1"): a reserved `ai-review` name is a second named exception, written under the
  server's own reservation, and item 79's wording would say two. *Dated note, 2026-12-24:
  D47 is adopted, but none of these amendments is written yet. Each lands with the item that
  builds it: the reserved name, with CONTRACT §1.1 and item 79, in M6.8 item 6 (cut a), and the
  DESIGN §7 wording with the item that first runs the review as the server (M6.8 item 6).
  Until then the texts it amends stand as they are.*
  The provider key is stored encrypted with a key held outside the database, or
  supplied by environment or file only, and never logged. Classify and grade stay in
  Later. *Why: the operator wants the backlog reviewed across all projects without
  starting a session; the pieces (`learning_recommend`, `directive_propose`, the pages
  where the operator agrees or overrides) already exist.*
- **D48. Learnings may go to an outside AI provider only per project, by opt-in.
  *Proposed 2026-12-22; adopted by the operator as written, 2026-12-24.*** Each project starts off. Enabling it
  shows a notice of what is sent (learnings and close records, never the provider key),
  records the admin who accepted it, and is documented. Work projects need the
  employer's approval first, or a local model through an `openai-compatible` URL.
  Learnings that match a secret pattern are held back (M6.8 item 5). *Amends the reach of
  D43's* "Only counts leave the machine": D43 is about the usage collector and stays
  true of it; the server has made no outbound call at all until now, and this is the
  first thing that sends text off the host. *Why: sending text to a third party is a
  privacy change the operator, not a default, should make for each project.*
- **D49. Add-ons are built in, switched on in Admin. *Proposed 2026-12-22; adopted by the
  operator as written, 2026-12-24.*** An add-on is a feature with a switch, compiled into the one binary and
  registered at start. No Go `plugin` package: host and plugin must be built with the
  same toolchain, build tags and dependency versions, which does not suit a shipped
  binary. No RPC plugin system now; it is an option if third parties ever write
  add-ons. Off by default; off stops the job and keeps the data; an unknown key is
  ignored and reported; `CAIRNBOOK_ADDONS=off` disables all for recovery. Only an admin
  password session may see or change them, and an API key of any scope is refused
  (D44, rule 13). Every change writes an `account_events` row without secrets.
  **PostgreSQL is not an add-on**: the switch would live in the database it chooses.
  The backend is server configuration, shown read-only on Admin > System. *Replaces:
  nothing numbered. Why: the operator wants features such as the AI review switched on
  from Admin, without running code uploaded at run time.*
- **D50. Backup rotation is a CLI command run by cron or a timer.
  *Proposed 2026-12-22; adopted by the operator as written, 2026-12-23.*** `cairnbook backup prune`: a dry run
  by default, a keep policy such as 7 daily, 4 weekly and 6 monthly, its own file-name
  pattern (the binary sets none), and it never removes the newest good copy and verifies
  one before deleting older ones. It does not run inside `serve`. *Replaces: nothing
  (a search of non-test Go code in `cmd/cairnbook` and `internal/` for `prune` and
  `os.Remove` found no code that removes a database backup, and `docs/DEPLOY.md:627-628` says
  "Nothing deletes old copies"). Why: the systemd unit has
  `ProtectSystem=strict` and `ReadWritePaths=/var/lib/cairnbook`, so the server cannot
  write to the backup folder, and `internal/server/backup.go` says a backup is never
  made from `serve`.*
- **D51. Retention: keep everything by default. *Proposed 2026-12-22; adopted by the
  operator as written, 2026-12-23.*** Only expired UI sessions and old AI run logs may be deleted
  automatically. Every other rule (journal events of long-closed tasks, raw
  `token_usage` rows after a roll-up, superseded recommendations) is opt-in, with a dry
  run first, a backup before deletion, batched deletes, an audit row and a read-only
  summary on Admin > System, and only an admin password session may change it. Learnings,
  directives, decisions, proposals, prices, price locks, close records and
  `account_events` are never pruned in this plan. *Amends DESIGN §3* (`docs/DESIGN.md:249`:
  "Events are append-only. There is no update or delete tool."): an opt-in rule may
  delete journal `events` of long-closed tasks, after an export, so the line would no
  longer hold without exception. DESIGN §3 is not edited yet: the amendment lands with
  the item that first deletes events. No retention rule is adopted by this decision; the
  default stays keep everything. *Replaces nothing else; DESIGN §3.8 already
  keeps every `token_usage` row in v1 and revisits at about a million rows. Why: this
  product is a memory, so automatic deletion is the risky part.*
- **D52. PostgreSQL is an either/or backend with a dialect layer. *Proposed
  2026-12-22; adopted by the operator as written, 2026-12-28 (operator decision, 2026-12-28).
  The spike (M9 item 1, merged in PR #390) points to Option 1, so the amendment to D12 below
  applies once the spike's database tests pass; they have not run yet.*** One server uses SQLite or PostgreSQL, chosen at
  start, never both at once; SQLite stays the default; moving between them is a one-off
  `cairnbook db copy`. The working structure is one store package with a small dialect
  layer (Option 1 in §3, M9), confirmed or reversed by a spike. *Amends D12.* D12 reads:
  "SQLite stays, behind `Service` and `store`. Postgres is a second `store` package
  later, gated by the conformance suite." What changes is the second sentence: Postgres
  is a second backend inside the same `store` package behind a dialect layer, and the
  conformance suite gates both backends. If the spike picks Option 2, D12's wording
  stands. *Why: the code is coupled to the concrete store (454 lines in core), and
  writing every query twice costs more than rebinding placeholders.*
- **D53. Redaction and project archive. *Proposed 2026-12-22; adopted by the operator
  as written, 2026-12-23. Questions 12 and 13 were answered the same day, at the build of
  M6.7 item 3 ("Narrow exception" and "Secure-delete both"); see §10.***
  An admin password session may redact the agent-written text in a row of any table that
  holds it (`tasks`, `events`, `learnings`, `notes`, `directives`, `task_lessons`,
  `task_mistakes`, `steps`, `task_criteria`, `task_files`, `learning_recommendations`,
  `directive_proposals`, and the `summary` of `reviews`, question 14, answered 2026-12-24):
  the text is replaced, what a query returns from the search
  index follows, the row and its id stay, and the audit row does not repeat the text.
  `learning_decisions` is covered by a narrow exception to its trigger (question 12, answered
  2026-12-23). The old text stays readable in the file (FTS5 index shadow tables, core
  free space and WAL) until the cleanup of question 13 (answered 2026-12-23: secure-delete on
  both, with an index rebuild and a checkpoint) has removed it, and every backup taken before
  that cleanup holds it. A project may be archived (hidden from the nav and the project lists,
  kept in the data; its tasks leave the cross-project task lists by default, and agents still write to it, as the
  operator decided on 2026-12-24). Export and delete of a project is not decided here: it meets the four tables
  whose triggers refuse deletion and needs its own decision. *Amends DESIGN §3*
  (`docs/DESIGN.md:249`: "Events are append-only. There is no update or delete tool."):
  redacting event text is an update of an event row, so the line would need an
  exception for the admin redact action. DESIGN §3 is not edited yet: the amendment lands
  with item 3, which is the first to use it. *Replaces nothing else: no
  code deletes or redacts a learning, event, task or project today. Why: an agent that
  records a password or key leaves it in its table, the search index and every backup.*

**Adopted 2026-12-24: D54.** The entry below is not part of the proposal above ("D47 to D53");
it was decided on its own.

- **D54 (adopted, operator decision 2026-12-24; superseded by D55 (2026-12-29)). Cairnbook is licensed FSL-1.1-ALv2.**
  The Functional Source License, Version 1.1, with Apache 2.0 as the future licence,
  replaces MIT. The source is public, anyone may use, copy, change and self-host it, no one
  may make it available to others in a commercial product or service that competes with it
  (one that substitutes for it or offers the same or substantially similar functionality,
  hosted or not; `LICENSE` has the exact terms), and each version becomes Apache 2.0
  two years after its release. The product was not launched and had no other users, so the
  change was made before release. Copies published before it stay under MIT. The other form,
  FSL-1.1-MIT, was not chosen. *Amends the MIT licence of Phase 0 (§3).*

**Adopted 2026-12-29: D55.** It supersedes D54 and was decided on its own.

- **D55. Return to the MIT licence. *Adopted 2026-12-29 by the operator.***
  Cairnbook is licensed under the MIT licence again, as in Phase 0 (§3). `LICENSE` is the MIT
  text it held before D54. D54 is superseded; its text stays above as history. Copies published
  under FSL-1.1-ALv2 between the merge of D54 (PR #377, 2026-12-28) and this change keep that
  licence, and copies published under MIT stay MIT. *Supersedes D54. Why: the operator
  decided on 2026-12-29 to return the project to MIT. No further reason was given.*

**Proposed 2026-12-31: D56.** It is decided on its own and awaits the operator.

- **D56. Project skills: ratified, versioned procedure documents. *Proposed 2026-12-31,
  awaiting the operator; not built.*** A skill is a procedure document, per project or global
  (question 16), with versions that each record the proposer, the ratifier, the date and the
  tasks and learnings cited. An agent may propose a new skill or an edit; only the operator
  ratifies, edits, declines or rolls back, in the web UI in a password session with the operator or admin
  role, and no API key of any scope can (question 21). Every proposed text passes the secret
  check and is refused, with nothing stored, if it matches. Each skill has a size budget
  (question 17). `recall` returns a matching skill by title and
  when-to-use line, and the full text is fetched by `skill_get`. Every version is kept, and a
  rollback adds a version. The milestone is M6.9, after M6.8 and before M7. *Amends nothing
  adopted: directives (D16) keep their cap of 12, and the 800-character warning budget (#306, CONTRACT item 61, pending operator review) is unchanged, and learnings
  keep one fact each. Whether skills replace any directive use is question 20.* *Why: a procedure is too long for a directive and more than one fact for a
  learning; the same lesson would otherwise be rediscovered by each agent.*

## 9. Project management

- **Milestones** are the rows of the milestone table in §3: M1 to M8, M5b, M6.5,
  M6.6, M6.6b, M6.7, M6.8, M6.9, M9, After the pilot, and Later. Each has a GitHub milestone of the same name, with two exceptions. After the pilot has no GitHub milestone: question 7 stays open, which the operator confirmed on 2026-12-22. M6.9 has none either, as it is proposed and awaits the operator (question 15). M6.6b, M6.7, M6.8 and M9 have theirs (GitHub milestones #18 to #21, made by `bootstrap.sh --apply`). M5b runs beside M5
  and is outside the build order for the status line (D39). M6.5 and M6.6 are in
  the build order, between M6 and M7 (D43, D44); the GitHub milestones and
  roadmap issues for them exist (milestones #16 and #17), created by
  `scripts/github/bootstrap.sh --apply`. Phases 0 to 2 are
  history; their milestones and labels stay as they are. *Operator-approved 2026-12-22
  (D46): the rows M6.6b, M6.7, M6.8 and M9 were added to `.github/roadmap.json` on
  adoption, with their labels `m6.6b`, `m6.7`, `m6.8` and `m9` in `.github/labels.json`,
  in the lower-case form of `m5b`. Their GitHub milestones (#18 to #21) and labels exist;
  `bootstrap.sh --apply` created the four milestones and the
  four labels, and it never edits a milestone that already exists, so the description of the
  existing Later milestone on GitHub needs a hand edit to match the new text in
  `.github/roadmap.json`. The row After the pilot stays out of both
  files, as proposed, until the operator answers question 7 of §10. `bootstrap.sh` takes
  milestone titles from `.github/roadmap.json` with no name pattern, so it needs no
  change; `check-docs.sh` line 90 does, but only before the marker names one of them.*
- **`.github/roadmap.json`** holds copies of each milestone's exit check, and
  the issues that §3 and the Plan v1 issue list name. Change §3 and
  roadmap.json together. *2026-12-22: the rule now applies only to After the pilot, and since 2026-12-31 to M6.9 as well. A §3 row marked proposed
  and awaiting the operator stays out of `.github/roadmap.json` and `.github/labels.json`
  until it is adopted, because `bootstrap.sh --apply` creates every milestone and label
  those files name and never changes or removes one afterwards. The four rows M6.6b,
  M6.7, M6.8 and M9 were added on adoption of D46 (2026-12-22).*
- **Milestone shape.** Each milestone is written Quick read first (Goal, Status,
  Exit check, Next action), then the detail, in PROGRESS.md and in its GitHub
  milestone description. The milestone descriptions in `.github/roadmap.json`
  should carry the same shape when that file is next edited; this is not yet
  done.
- **Board, labels and bootstrap.** The labels (`m1` to `m8`, `m5b`, `m6.5`,
  `m6.6`, `m6.6b`, `m6.7`, `m6.8`, `m9`, `later`; the new ones follow the lower-case form of `m5b`), the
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

**Proposed 2026-12-22.** The questions behind D45 to D53. Each
has a working position the plan is written around, and says what it blocks. Question 8
was answered on 2026-12-22 (D45, D46 adopted the same day). On 2026-12-23 question 5 was
answered by D51 and question 10 directly; questions 12 and 13 were answered the same day,
at the build of M6.7 item 3; question 14 was raised at that build and answered on 2026-12-24;
questions 2, 3 and 4 were answered on 2026-12-24; the others are not answered (1, 6, 7, 9
and 11 stay open).

- [ ] **1. What goes before the pilot?** Working position: the outstanding exit
  checks, the UI fixes, backup rotation, secret removal, alerts and the per-project AI
  review; the rest after. *Blocks:* the scope of M7. Still open on 2026-12-22: D46
adopted the order in §2 but not this scope.
- [x] **2. May learnings go to an outside AI provider?** **Answered 2026-12-24:** "Yes,
  opt-in per project". Each project starts off. Work projects need the employer's approval
  first, or a local model. *Was blocking:* the first live run of M6.8 and the privacy item (D48).
- [x] **3. Where is the key that encrypts the stored provider key?** **Answered
  2026-12-24:** "A file outside the database", readable only by the service user (0600), or
  a systemd credential. *Was blocking:* M6.8 item 3, the provider key storage (D47).
- [x] **4. What is the default budget?** **Answered 2026-12-24:** "$1 a day and $10 a
  month to start", to revise after two weeks of real figures. *Was blocking:* M6.8
  item 10, the limits (D47).
- [x] **5. What may be deleted automatically?** **Answered 2026-12-23 by D51:** keep
  everything by default; only expired web sessions and old AI run logs are deleted
  automatically. Every other rule is opt-in, with a dry run, a backup and an audit row.
  Learnings, directives and decisions are never deleted. *Was blocking:* After the pilot,
  retention, and D51.
- [x] **6. What is the Postgres structure?** **Answered 2026-12-28:** one store package
  with a small dialect layer (Option 1), pointed to by the M9 item 1 spike; D52 adopted the
  same day, and D12's second sentence is amended as D52 says once the spike's Postgres
  tests pass. They are still to be run on a real server (M9 section, "Not run"), so
  this is a working answer until then. *Was blocking:* M9 after
  the spike (D52, and the wording of D12).
- [ ] **7. Where does "After the pilot" sit?** Working position: a small milestone after
  M8, not part of M8, for the reasons in its section (M8 is about the cut-over;
  deleting code should not share its risk; it needs M8's volumes). *Blocks:* the GitHub
  milestone and its name.
- [x] **8. The name M6.6b "UI fit and finish".** **Answered 2026-12-22:** the name is
  "M6.6b UI fit and finish", following M5b's precedent. The label `m6.6b` and the roadmap
  entry are added. Still to do before the marker could name it: the `check-docs.sh`
  change (line 90).
- [ ] **9. The session sweep.** The true state (the code, 2026-12-22): password sign-in
  does not delete expired UI sessions; key sign-in does; an hourly sweep from any
  session check covers both (§3, After the pilot, item 2). The comment at
  `internal/auth/session.go:24-25` says "A sign-in always cleans up", which holds for key
  sign-in only. Working position: correct the comment and change no behaviour, since the
  hourly sweep already removes them. *Blocks:* nothing large; it sizes the retention
  item for sessions.
- [x] **10. Run the outstanding exit checks before M6.7?** **Answered 2026-12-23:** "Start
  M6.7 now; the outstanding exit checks run alongside, not as a gate." The checks are those
  of M5, M5b, M6, M6.5 and M6.6; they are still not passed, and the risk in §2 stands.
  *Was blocking:* the start of M6.7 (D46).
- [ ] **11. How does a project delete meet the append-only tables?** Not decided.
  `learning_decisions`, `model_prices`, `task_price_locks` and `account_events` refuse
  deletion by trigger. M6.7 ships archive and redact only. *Blocks:* any project export
  and delete (D53).
- [x] **12. How does redact meet `learning_decisions`?** **Answered 2026-12-23:** "Narrow
  exception". A trigger refused every UPDATE of the table (migration 0010), so a secret in
  a decision note could not be redacted. Migration 0013 replaces the trigger with one that
  allows exactly one shape of update: the note held text and becomes the marker
  `[redacted]`, and every other column is unchanged. Every other change is still refused.
  A redact replaces the whole note (a trigger cannot know which part to keep). Built in
  PR #371 (issue #370, merged 2026-12-24). *Was blocking:* the redact exit check for that table.
- [x] **13. How is the old text removed from the file after a redact?** **Answered
  2026-12-23:** "Secure-delete both". The FTS5 `secure-delete` option is set on
  `search_index` and `PRAGMA secure_delete=ON` is set on every connection, so a delete or
  an update made from then on overwrites what it frees. Neither reaches text freed before
  they were on, so migration 0013 also rebuilds the index, and a redact runs a best-effort
  `wal_checkpoint(TRUNCATE)` afterwards (and an upgrade that applies a migration runs one
  too). The free space of before the upgrade needs a compaction, a backup restored as the
  live file (DESIGN §10.2 gives the measured steps). *Was blocking:* what the redact exit
  check may claim about the file.
- [x] **14. Does redact cover `reviews.summary`?** **Answered 2026-12-24 by the operator:**
  yes. The `reviews` table holds a summary that an agent wrote, and a secret in it must be
  removable like any other. `reviews.summary` is on the redact list (one entry, and CONTRACT
  item 106 names it); the guard test that fails when a table is neither covered nor named as
  left out now finds `reviews` covered. Raised at the build of M6.7 item 3 (2026-12-23).
  *Was blocking:* nothing; the exit check now includes it.

**Proposed 2026-12-31.** The questions behind D56 (M6.9 Project skills). Each has a working
position the plan is written around. None is answered.

- [ ] **15. Where does M6.9 sit?** Working position: after M6.8 and before M7, because it
  uses M6.8's secret check and add-on registry. The other choice is after the pilot, so the
  pilot runs on directives and learnings alone. *Blocks:* the GitHub milestone and its name.
- [ ] **16. Global or per project?** Working position: per project first, with a global scope
  added only when two projects need the same skill, as directives have three scopes (D16).
  *Blocks:* the store design.
- [ ] **17. What is the size budget of a skill?** Working position: a hard limit well above
  a directive's 800 characters and low enough to read at once, for example 8,000 characters,
  checked when a proposal is made, so a proposal over it is refused. This differs from
  directives, whose 800-character budget (CONTRACT item 61) only warns and refuses nothing. The
  other choice is a warning only, as for directives. The number is a guess and wants real
  procedures to size it. *Blocks:* the proposal check and the `recall` budget.
- [ ] **18. What format does `cairnbook skills sync` write?** Working position: one folder
  per skill holding `SKILL.md` with a `name` and a `description` in its front matter (the
  description is the when-to-use line), ratified text only. *Blocks:* item 5 only; the rest does
  not need it.
- [ ] **19. Does the AI review draft skill edits in v1?** Working position: no. The first cut
  is agent proposals only; the review's drafting of merges is a later use of the M6.8
  add-on, suggestions only, and sends skill text to an outside provider, so question 2's
  opt-in covers it first. *Blocks:* nothing in the first cut.
- [ ] **20. Do skills replace any directive use?** Working position: no. A directive stays
  a short rule that is always loaded, and a skill is loaded when relevant. A directive that is
  really a procedure is a candidate to move, by an operator decision, one at a time. *Blocks:*
  the plugin skill text and any change to the directive cap.
- [ ] **21. Who may ratify a skill?** Working position: ratifying, editing, declining and
  rolling back a skill need a password session in the web UI, with the operator or admin
  role, plus the usual CSRF and origin checks. No API key of any scope can, unlike directives
  today, where an operator key can ratify (`/operator/directive_ratify`, CONTRACT section 8 and
  DESIGN section 5.4),
  because a skill is long instruction text loaded into later tasks. Agents only propose,
  through an agent-key call. The open choices are whether skills should instead match
  directives, and whether an operator session is enough or an admin session is required.
  *Blocks:* the ratify routes and the Skills page access rules.

**Other improvements, assessed 2026-12-22 (proposed, awaiting the operator).** Each is
placed in a milestone or rejected, with a reason. Not all are worth adding. *Dated note,
2026-12-28: the operator accepted the two M6.8 entries below (bulk decisions and the duplicate
check, item 11 of M6.8), to be built at the end of M6.8; the other entries stay proposed.*

- **Bulk decisions: M6.8.** Apply several agreed suggestions at once with one note, an
  operator-only action; each learning still gets its own decision row. The server held 59
  proposed learnings on 2026-12-22 (reported, not checked here), and the AI review will add
  suggestions faster than one-by-one decisions clear them. It is a new core call and
  CONTRACT item, about one pull request. If M6.8 overruns, it moves to After the pilot
  before anything else does.
- **Duplicate check when a learning is added: M6.8, last item.** Return similar existing
  learnings so the agent can cite one instead of adding another. It uses the search that
  exists and reduces the backlog at the source. It is read-only and small. Defer it if
  M6.8 grows.
- **Notifications (webhook or email): After the pilot.** The M6.7 item 4 warnings by webhook or
  email, as a second add-on. It needs the outbound client and the SSRF rules M6.8 builds,
  and the operator already runs Uptime Kuma on the readiness URL (M6.7), which is enough
  for a first version.
- **Admin > System page: M6.7.** Read-only: version, backend, database size, last
  backup, readiness; the last review run and the retention summary are added by the
  milestones that produce them. It shows the facts the other M6.7 items create.
- **Binding a key to a list of projects: reject for now.** Today any valid key may
  claim any project (DESIGN §8). Binding would change authorisation in core and
  CONTRACT, and it is close to the parked enterprise, multi-client idea (no tenant or
  workspace concept is planned). Reconsider if the pilot shows a key claiming the
  wrong project, and plan it then with the keys' owners (D44).
- **Two-factor sign-in and SSO: reject for now.** Deferred by D44 (answer 9: TOTP, SSO
  and OIDC later). Leave deferred unless the pilot asks for it.
