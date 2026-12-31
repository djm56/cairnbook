# Decisions

_Status as of 2026-12-31 (main c83967b, schema 19): M5 (Plugin) is current, and its exit check is not yet run. D38 (the rename to Cairnbook) was adopted on 2026-11-27; the repository and module followed on 2026-11-30. The exit checks for M1 (the MCP stdio flow test), M2 (the live run, #19) and M3 (the web UI exit-check test) have passed. M4 (hooks and CLI) passed its /compact hand check by operator ruling, recorded 2026-11-06; sections 4 and 5 of the [hand-check guide](https://github.com/djm56/cairnbook/blob/main/docs/M4-HAND-CHECK.md) have not been run, and #206 was closed on 2026-11-21 with PR #229. Phases 0 to 2 are done. D34 to D37 were adopted on 2026-11-17. Live progress is on the [milestones](https://github.com/djm56/cairnbook/milestones) and the [Cairnbook Roadmap board](https://github.com/djm56/cairnbook/projects)._

D1 to D10 were adopted on 2026-10-27, D11 to D19 on 2026-10-30 (D19 from issue #71), and D20 on 2026-10-31 (operator decision, issue #78). D21 was chosen by Bishop under the operator's veto on 2026-10-31 (issue #109). D22 was adopted on 2026-11-03 (operator decision, issue #72). D23 to D25 were adopted on 2026-11-03 by the operator (D24 from issue #82, D25 from issue #143), and D26 was chosen by Bishop under the operator's veto the same day. D30 and D31 were adopted by the operator on 2026-11-06 (issues #198 and #199). D32 and D33 were adopted by the operator on 2026-11-07 (issues #219 and #220). D34 to D37 were adopted by the operator on 2026-11-17 (D34 and D35 from issues #193 and #206, D37 from issues #20 and #23, and D36 with no issue). D38 was adopted by the operator on 2026-11-27. D43 and D44 were adopted by the operator on 2026-12-15. D45 and D46 were adopted by the operator on 2026-12-22. D47 to D53 were proposed on 2026-12-22. The operator adopted D50, D51 and D53 as written on 2026-12-23, and D47, D48 and D49 as written on 2026-12-24, with their CONTRACT items 93 to 98; D52 was adopted by the operator as written on 2026-12-28. D54 (the FSL-1.1-ALv2 licence) was adopted on 2026-12-24 and D55 (back to MIT, which supersedes D54) on 2026-12-29, and both are listed after D53. All of them sit under the pending heading below, each marked. D27 to D29 are Bishop defaults from the M3 follow-up review. They are pending operator approval and are not yet adopted, so they sit under their own heading below the adopted list. The wording of each adopted decision is in [PLAN.md §8](https://github.com/djm56/cairnbook/blob/main/docs/PLAN.md#8-decisions), and the wording of each pending one is in its source issue. The lines below only name each one. Reopening a decision needs the operator.

## Adopted decisions

- **D1. Vocabulary: "task".** Bishop says mission. Cairnbook says task. [PLAN §8](https://github.com/djm56/cairnbook/blob/main/docs/PLAN.md#8-decisions)
- **D2. Local mode with no daemon.** Superseded by D11. The local database path was cut before it was built. [PLAN §8](https://github.com/djm56/cairnbook/blob/main/docs/PLAN.md#8-decisions)
- **D3. One `learnings` table** for findings, patterns and agent notes. [PLAN §8](https://github.com/djm56/cairnbook/blob/main/docs/PLAN.md#8-decisions)
- **D4. Task ids** take the form `task-YYYYMMDD-NN`, from one daily sequence across projects. [PLAN §8](https://github.com/djm56/cairnbook/blob/main/docs/PLAN.md#8-decisions)
- **D5. Step positions, not step numbers.** Display numbers are computed. [PLAN §8](https://github.com/djm56/cairnbook/blob/main/docs/PLAN.md#8-decisions)
- **D6. One binary, `cairnbook`,** with sub-commands. [PLAN §8](https://github.com/djm56/cairnbook/blob/main/docs/PLAN.md#8-decisions)
- **D7. The project file is `.cairnbook.toml`** at the project root. [PLAN §8](https://github.com/djm56/cairnbook/blob/main/docs/PLAN.md#8-decisions)
- **D8. The review loop waits for the Later set.** Superseded by D17. Version 1 has no scheduled agents. [PLAN §8](https://github.com/djm56/cairnbook/blob/main/docs/PLAN.md#8-decisions)
- **D9. Local marketplace first,** and public only after a review of the plugin's hook text and install guide. [PLAN §8](https://github.com/djm56/cairnbook/blob/main/docs/PLAN.md#8-decisions)
- **D10. Build from the outside in.** Superseded by the M1 to M8 order in PLAN §2 and §3. [PLAN §8](https://github.com/djm56/cairnbook/blob/main/docs/PLAN.md#8-decisions)

## Plan v1 decisions

- **D11. Central server only.** `cairnbook mcp` and the CLI require a `server` in `.cairnbook.toml` or `CAIRNBOOK_SERVER`; there is no local database path for clients. Replaces D2. [PLAN §8](https://github.com/djm56/cairnbook/blob/main/docs/PLAN.md#8-decisions)
- **D12. SQLite stays, behind `Service` and `store`.** Postgres is a second store later, gated by the conformance suite. [PLAN §8](https://github.com/djm56/cairnbook/blob/main/docs/PLAN.md#8-decisions)
- **D13. Three key scopes:** `agent` (tools), `operator` (decisions and ratification) and `viewer` (read-only UI and dashboard). Replaces the two agent and operator scopes and the admin scope in DESIGN §8. [PLAN §8](https://github.com/djm56/cairnbook/blob/main/docs/PLAN.md#8-decisions)
- **D14. Two agent surfaces.** MCP for Claude Code; a CLI over the same HTTP API for every other harness. [PLAN §8](https://github.com/djm56/cairnbook/blob/main/docs/PLAN.md#8-decisions)
- **D15. Hooks on `session-start`, `pre-compact` and `stop`,** installed by `cairnbook enable --agent`. Extends the session-start hook in DESIGN §4.1. [PLAN §8](https://github.com/djm56/cairnbook/blob/main/docs/PLAN.md#8-decisions)
- **D16. Directives capped at 12 per call,** ranked agent, then project, then global, and then newest. Each has a `review_by` date, 90 days by default. [PLAN §8](https://github.com/djm56/cairnbook/blob/main/docs/PLAN.md#8-decisions)
- **D17. No scheduled review agents in v1.** The review loop moves to Later, and the operator reviews proposed findings daily from the UI. Replaces D8. [PLAN §8](https://github.com/djm56/cairnbook/blob/main/docs/PLAN.md#8-decisions)
- **D18. The repository, binary and plugin are named `cairn`,** and the category line is "operating record for coding agents". Replaces "cairn-memory". Superseded by D38. [PLAN §8](https://github.com/djm56/cairnbook/blob/main/docs/PLAN.md#8-decisions)
- **D19. M1 builds no network listener in the shipped binary.** `internal/api` lands in M1 as handlers only. `internal/client` is tested against an in-process `httptest` server, bound to loopback for the life of the test; the shipped binary has no listener. `cairnbook serve` is M2, and the live Claude Code run against it is M2's exit check (issue #71). [PLAN §8](https://github.com/djm56/cairnbook/blob/main/docs/PLAN.md#8-decisions)
- **D20. TLS is optional in `cairnbook serve`.** It takes optional `--tls-cert` and `--tls-key`, and binds loopback by default. It refuses a non-loopback bind without TLS unless `--behind-proxy` is given. [DEPLOY.md](https://github.com/djm56/cairnbook/blob/main/docs/DEPLOY.md) documents both setups. Operator decision, 2026-10-31 (issue #78). [PLAN §8](https://github.com/djm56/cairnbook/blob/main/docs/PLAN.md#8-decisions)
- **D21. The HTTP wire form is strict, and its versions are defined.** A request key must match its field name in case, and a key given twice is refused. A body must be `application/json`. An unknown path is `no_route`, and a missing entity stays `not_found`. DESIGN §5.4 has the versioning rule: upgrade servers before clients, and which changes break a client. `step_add` and `step_update` keep their assignee field on the MCP surface. Chosen by Bishop under the operator's veto, 2026-10-31 (issue #109). [PLAN §8](https://github.com/djm56/cairnbook/blob/main/docs/PLAN.md#8-decisions)
- **D22. `cairnbook export project` is placed in M4 Hooks + CLI.** Operator decision, 2026-11-03 (issue #72). [PLAN §8](https://github.com/djm56/cairnbook/blob/main/docs/PLAN.md#8-decisions)
- **D23. Web UI sign-in.** The key is pasted once on a sign-in page, and the server makes a session with a hashed token and an expiry. The cookie is `HttpOnly` and `SameSite=Strict`, and an agent key is refused at sign-in. Operator decision, 2026-11-03. [PLAN §8](https://github.com/djm56/cairnbook/blob/main/docs/PLAN.md#8-decisions)
- **D24. Viewers see every page,** including proposed learnings, read-only. Operator decision, 2026-11-03 (issue #82). The viewer exception for `POST /ui/settings` (#324), which sets only the refresh cookie, was confirmed by the operator on 2026-12-15. [PLAN §8](https://github.com/djm56/cairnbook/blob/main/docs/PLAN.md#8-decisions)
- **D25. Migration 0005 keeps its backfill.** Every active directive's `review_by` is 90 days after the upgrade. Operator decision, 2026-11-03 (issue #143). [PLAN §8](https://github.com/djm56/cairnbook/blob/main/docs/PLAN.md#8-decisions)
- **D26. Directives are reaffirmed in place.** The directive page reaffirms a directive through a new operator call, `DirectiveReaffirm`, which sets its `review_by` in place and writes a `directive_reaffirmations` row. The code, the rule and the link to the source learning are kept. Retire and ratify still work. Chosen by Bishop under the operator's veto, 2026-11-03. [PLAN §8](https://github.com/djm56/cairnbook/blob/main/docs/PLAN.md#8-decisions)
- **D30. The CLI sends no empty step reference.** The three conformance cases that check the server refuses one stay deferred through the CLI for good; they pass against the local service and over HTTP. Operator decision, 2026-11-06 (issue #198). [PLAN §8](https://github.com/djm56/cairnbook/blob/main/docs/PLAN.md#8-decisions)
- **D31. `cairnbook learning list` lists one project.** The CLI does not offer `all_projects`, and its two cases stay deferred through the CLI for good. Operator decision, 2026-11-06 (issue #199). [PLAN §8](https://github.com/djm56/cairnbook/blob/main/docs/PLAN.md#8-decisions)
- **D32. Agents may log review events.** CONTRACT §9 item 39 is adopted, and item 6 now bars only `started`, `finished` and `close`. Operator decision, 2026-11-07 (issue #219). [PLAN §8](https://github.com/djm56/cairnbook/blob/main/docs/PLAN.md#8-decisions)
- **D33. The CLI carries no viewer role, client name or session.** Its three identity cases stay deferred through the CLI for good. Operator decision, 2026-11-07 (issue #220). [PLAN §8](https://github.com/djm56/cairnbook/blob/main/docs/PLAN.md#8-decisions)
- **D34. The plugin and `cairnbook enable --agent claude-code` are alternatives.** The plugin is the recommended route for Claude Code. Enable detects that the cairnbook plugin is enabled in Claude Code settings, says so, and adds no hooks of its own. The check is built and not released yet. Operator decision, 2026-11-17 (issue #193). [PLAN §8](https://github.com/djm56/cairnbook/blob/main/docs/PLAN.md#8-decisions)
- **D35. The session-start hook no longer asks for `task_current`.** The block already carries the active task, its current step and next action. The skill's task loop step 1 becomes: the session-start block carries the active task; call `task_current` only if the block is missing or you need more. The M4 hand-check rule stays as written. Operator decision, 2026-11-17 (issue #206). [PLAN §8](https://github.com/djm56/cairnbook/blob/main/docs/PLAN.md#8-decisions)
- **D36. The API key lives only in `~/.config/cairn/client.env` or `CAIRN_API_KEY`.** The plugin's `plugin.json` has no `userConfig` `api_key` and no `server`. The server comes from each project's `.cairn.toml`. Operator decision, 2026-11-17. Superseded in its names by D38. [PLAN §8](https://github.com/djm56/cairnbook/blob/main/docs/PLAN.md#8-decisions)
- **D37. `CAIRN_HOME/bin` is dropped.** `cairn-launch` looks for `cairn` on PATH, then in `~/.local/bin`. If it finds neither, it exits non-zero and prints the one-line install command. Operator decision, 2026-11-17 (issues #20 and #23). Superseded in its names by D38. [PLAN §8](https://github.com/djm56/cairnbook/blob/main/docs/PLAN.md#8-decisions)

- **D38. The tool is named Cairnbook.** The binary, MCP server, plugin, marketplace, environment variables (`CAIRNBOOK_*`), project file (`.cairnbook.toml`), key file and caller headers take the new name; the old names are still read when the new ones are missing. The repository and the Go module were renamed to `cairnbook` on 2026-11-30, and the board to Cairnbook Roadmap; GitHub redirects the old URLs. Operator decision, 2026-11-27. [PLAN §8](https://github.com/djm56/cairnbook/blob/main/docs/PLAN.md#8-decisions)

- **D41. Auto-track.** The prompt hook (`cairnbook hook prompt-submit`) and the edit guard (`cairnbook hook pre-tool-use`) join the three hooks. `cairnbook mcp` sends the task loop as its server instructions. `track` in `.cairnbook.toml` is `nudge` (the default: a line on every prompt), `enforce` (also denies a file-changing tool while no task is active) or `off`. Every hook fails open. Operator decision, 2026-12-07 (issue [#299](https://github.com/djm56/cairnbook/issues/299)). [PLAN §8](https://github.com/djm56/cairnbook/blob/main/docs/PLAN.md#8-decisions).

- **D42. Cairnbook starts clean.** Nothing is imported from bishop-memory in v1. M6 is renamed M6 Learnings review, holding the learnings review (#307) and auto-track (#299). The import (#29, #89, #90) moves to Later, with PLAN §5.1 as its design; in M8, bishop-memory is archived with its history in place. Operator decision, 2026-12-08. [PLAN §8](https://github.com/djm56/cairnbook/blob/main/docs/PLAN.md#8-decisions)

- **D43. Token usage is milestone M6.5.** Built after M6 and before M6.6 and M7, in three phases: the store, API and core (8b), the plugin collector (8c) and the web UI (8d). Only counts leave the machine. `usage` is on by default, `harness` holds the client's name, and the collector writes as the reserved name `usage-collector` when no agent name is set. Prices are locked per task: a price added later never changes the cost of a task that has locked that model. Operator decision, 2026-12-15 (issue [#325](https://github.com/djm56/cairnbook/issues/325)). 8b, 8c and 8d are built; the operator's check of the three pages of 8d is still to do. The 8c live run of 2026-12-16 passed its totals-and-resume part; the first session was not sent by the hooks on its own, and the other checks left to 8c are not recorded yet. 8d adds a "Prices" item to the top nav, shown to operators and viewers (operator decision, 2026-12-16). [PLAN §8](https://github.com/djm56/cairnbook/blob/main/docs/PLAN.md#8-decisions)

- **D44. Accounts is milestone M6.6, in v1.** Users with passwords, an admin role that also holds operator powers, keys each owned by a person, and self-service keys. Built after M6.5 and before M7. API-key sign-in stays for a transition and is retired at M8. API keys never reach admin actions, which need a signed-in password session. Operator decision, 2026-12-15 (issue [#330](https://github.com/djm56/cairnbook/issues/330)). Phase B is built ([#341](https://github.com/djm56/cairnbook/issues/341), merged as #348) and phase C is built ([#342](https://github.com/djm56/cairnbook/issues/342), merged as #349), with password sign-in on in the web UI, and phase D is built ([#343](https://github.com/djm56/cairnbook/issues/343), merged as #350), the admin pages; phase E is built (#351, merged 2026-12-22), and M6.6 was closed by operator decision on 2026-12-22 with its exit check not fully met: step 7 (a copy of a real backup) was not run, the JavaScript-on page checks were run by an agent QA pass, not the operator, JavaScript off was a shortened set, no `200` was recorded for 3.3 (the agent key against the old server) or for 6.5 (the agent key after the rollback), and 4.12 was not run (PLAN row E has the record). Two further operator decisions, 2026-12-19: key and user names compare case-folded on every path, and a refused normal password change writes a `signin.failure` row except on a locked, held or missing account, while a refused forced change is silent. Two more, 2026-12-22 (phase D): a key's `last_used_at` is written at most once a minute on every path, and an admin's move of a key ends the key's open web sessions and warns that the key's value is unchanged. [PLAN §8](https://github.com/djm56/cairnbook/blob/main/docs/PLAN.md#8-decisions)
- **D45. No horizontal scrolling in the web UI.** Text wraps onto more lines; a table that cannot fit at its width stacks or drops low-value columns; number columns stay on one line each. No page under `/ui` has a sideways scroll bar at 1440, 1024, 768 or 320 px, with long real data. Replaces the behaviour written only in code, "a table that has not been made to stack scrolls inside its card", and extends WEB-UI-DESIGN's phone-only rule to every width. Operator-approved 2026-12-22; M6.6b builds it. It is built and merged (PR #357, 2026-12-23); the M6.6b exit check was run and met with operator decisions on 2026-12-23 (PLAN's M6.6b section has the record, with what was not run). [PLAN §8](https://github.com/djm56/cairnbook/blob/main/docs/PLAN.md#8-decisions)
- **D46. The order of work after M6.6, and what leaves Later.** M6.6, then M6.6b UI fit and finish, M6.7 Database care, M6.8 Add-ons and AI review, M7, M8, After the pilot, M9 PostgreSQL, Later. The scheduled review and Postgres leave Later. The plan recommends running the outstanding exit checks of M5, M5b, M6, M6.5 and M6.6 before M6.7 starts; that was question 10, answered 2026-12-23: M6.7 starts now and the checks run alongside, not as a gate. The place of After the pilot in the order is also open (question 7, 2026-12-22). The status line and the marker are unchanged. Operator-approved 2026-12-22, with the name M6.6b; M6.6b, M6.7, M6.8 and M9 are now in `.github/roadmap.json` and `.github/labels.json`, and After the pilot stays proposed (PLAN §9, question 7). [PLAN §8](https://github.com/djm56/cairnbook/blob/main/docs/PLAN.md#8-decisions)

To reopen one, open a [decision issue](https://github.com/djm56/cairnbook/issues/new?template=decision.yml). The form asks which decision it touches, the options with their costs, and a recommendation.

## Pending operator approval

- **D27. An operator write to an unknown project is refused.** Core refuses an operator ratify and a settings write that name a project with no row, as `not_found`. Agent writes still create the project. Bishop default, pending operator approval. Source: issue [#164](https://github.com/djm56/cairnbook/issues/164).
- **D28. The shipped unit stays without `--behind-proxy`.** A proxy on the same host adds the flag through the override in `docs/deploy/cairnbook-behind-proxy.conf` (DEPLOY setup (b)). Bishop default, pending operator approval. Source: issue [#168](https://github.com/djm56/cairnbook/issues/168).
- **D29. Restore refuses a stray `-wal` or `-shm` instead of moving it aside.** A restore into a path with no database refuses when one is beside it, and changes nothing. This reverses the M2 behaviour, which moved the file aside. It is already built (`internal/server/restore.go`). Bishop default, pending operator approval. Source: issue [#140](https://github.com/djm56/cairnbook/issues/140).
- **D47. A scheduled AI review that only suggests.** An add-on runs a background job in `cairnbook serve` that reviews proposed learnings and the directives in force, per project, and writes suggestions through the existing core calls under a reserved name. It has no code path to decide a learning or ratify a directive. Replaces part of D17 (no scheduled review agents in v1) and amends DESIGN §7 and CONTRACT §1.1 and item 79 (not rewritten yet: the amendments land with M6.8 item 6). Proposed 2026-12-22; adopted by the operator as written, 2026-12-24; built from M6.8. [PLAN §8](https://github.com/djm56/cairnbook/blob/main/docs/PLAN.md#8-decisions)
- **D48. Learnings may go to an outside AI provider only per project, by opt-in.** Each project starts off. Enabling it shows a notice of what is sent and records the admin who accepted it. Work projects need the employer's approval first, or a local model. Amends the reach of D43's "only counts leave the machine", which stays true of the usage collector. Proposed 2026-12-22; adopted by the operator as written, 2026-12-24; built from M6.8. [PLAN §8](https://github.com/djm56/cairnbook/blob/main/docs/PLAN.md#8-decisions)
- **D49. Add-ons are built in, switched on in Admin.** An add-on is a feature with a switch, compiled into the one binary and registered at start, off by default. No Go `plugin` package and no RPC plugin system now. Only an admin password session may change them; an API key of any scope is refused. PostgreSQL is not an add-on. Proposed 2026-12-22; adopted by the operator as written, 2026-12-24; built from M6.8 item 1. [PLAN §8](https://github.com/djm56/cairnbook/blob/main/docs/PLAN.md#8-decisions)
- **D50. Backup rotation is a CLI command run by cron or a timer.** `cairnbook backup prune`: a dry run by default, a keep policy, its own file-name pattern, and it never removes the newest good copy. It does not run inside `serve`. Replaces nothing: no code removed a database backup before it. Proposed 2026-12-22; adopted by the operator as written, 2026-12-23. Item 1 of M6.7 built it (issue #363, merged in PR #364). [PLAN §8](https://github.com/djm56/cairnbook/blob/main/docs/PLAN.md#8-decisions)
- **D51. Retention: keep everything by default.** Only expired UI sessions and old AI run logs may be deleted automatically. Every other rule is opt-in, with a dry run first, a backup before deletion and an audit row, and only an admin password session may change it. Amends DESIGN §3's "Events are append-only" line for an opt-in rule; that amendment lands with the item that first deletes events, not before. Proposed 2026-12-22; adopted by the operator as written, 2026-12-23 (this also answers PLAN §10 question 5). [PLAN §8](https://github.com/djm56/cairnbook/blob/main/docs/PLAN.md#8-decisions)
- **D52. PostgreSQL is an either/or backend with a dialect layer.** One server uses SQLite or PostgreSQL, chosen at start, never both; SQLite stays the default. The working structure is one store package with a small dialect layer, pointed to by the spike (M9 item 1, merged in PR #390). Amends D12's second sentence. Proposed 2026-12-22; adopted by the operator as written, 2026-12-28 (this also answers PLAN §10 question 6). [PLAN §8](https://github.com/djm56/cairnbook/blob/main/docs/PLAN.md#8-decisions)
- **D53. Redaction and project archive.** An admin password session may redact the agent-written text in a row, and archive a project (hidden, kept in the data). The old text stays readable in the file and in older backups until a cleanup removes it, which is open. Export and delete of a project is not decided. Proposed 2026-12-22; adopted by the operator as written, 2026-12-23. Questions 12 (decision notes) and 13 (clearing old text from the file and backups) are settled when M6.7 item 3 is built, with options and evidence brought to the operator. [PLAN §8](https://github.com/djm56/cairnbook/blob/main/docs/PLAN.md#8-decisions)
- **D54. Cairnbook is licensed FSL-1.1-ALv2.** Superseded by D55. The Functional Source License, Version 1.1, with Apache 2.0 as the future licence, replaced MIT: the source is public and anyone may use, copy, change and self-host it, no one may make it available to others in a commercial product or service that competes with it, and each version becomes Apache 2.0 two years after its release. Copies published before it stayed under MIT. Adopted by the operator, 2026-12-24; merged in PR #377 (2026-12-28; issue #376). [PLAN §8](https://github.com/djm56/cairnbook/blob/main/docs/PLAN.md#8-decisions)
- **D55. Return to the MIT licence.** Supersedes D54. `LICENSE` is the MIT text it held before D54. Copies published under FSL-1.1-ALv2 between the merge of D54 (2026-12-28) and this change keep that licence, and copies published under MIT stay MIT. Adopted by the operator, 2026-12-29; merged in PR #398 (2026-12-29). [PLAN §8](https://github.com/djm56/cairnbook/blob/main/docs/PLAN.md#8-decisions)

## Settled in the contract

[CONTRACT.md §9](https://github.com/djm56/cairnbook/blob/main/docs/CONTRACT.md#9-settled-here-for-review) lists the questions the design left open and how the contract answers them. Items 1 to 11 were approved by the operator on 2026-10-28. Item 12 is deferred to phase 8 ([#41](https://github.com/djm56/cairnbook/issues/41)), which Plan v1 moves to Later. Items 13 and later are Bishop's defaults, written during phase 2 and after. The operator adopted item 39 as D32 on 2026-11-07, approved item 54 on 2026-12-05, and approved items 13 to 30 and 33 to 53 on 2026-12-06, with item 36 in the changed form the operator asked for (a move out of `blocked` keeps its reason). Items 62 and 63 were approved on 2026-12-15, and so were items 64 to 79 (token usage; 8b, 8c and 8d are built, the operator's check of 8d still to do). Items 55 to 61 are pending operator review. Items 31 and 32 were withdrawn and are not listed.

1. Operator calls are part of `Service`
2. The project is needed for reads too
3. `task_start` makes the task active by default
4. `blocked` and `abandoned` need a reason
5. The brief is frozen once any step starts
6. Agents cannot log `started`, `finished` or `close` events
7. Step refs are an object
8. `fail` and `skip` need a summary
9. `missing` uses fixed keys
10. Rows in another project are `not_found`
11. Agent-scoped directives apply in every project
12. Deferred to phase 8 ([#41](https://github.com/djm56/cairnbook/issues/41)), now Later: the step-review rule in project settings

Items 13 to 54, as approved (39 adopted as D32 on 2026-11-07, 54 approved on 2026-12-05 for M5b, #260, and the rest approved on 2026-12-06):

- **13.** `task_update` never opens a task
- **14.** A step ref is one positive value
- **15.** A recorded pending step blocks `step_plan`
- **16.** `search` hides retired directives
- **17.** Same-status `task_update` is refused
- **18.** Recall's word rule
- **19.** Ids and numbers start at 1
- **20.** Every operator call needs a name
- **21.** A directive retires once
- **22.** Learning moves and supersede cycles
- **23.** Settings are required, whole
- **24.** Close from `open`
- **25.** Operator lookups match by id
- **26.** Lessons with a no-lessons reason
- **27.** Close-policy switches
- **28.** Abandon and block journal kinds
- **29.** Skip sets `ended_at`
- **30.** Learnings on a terminal task
- **33.** Event on a pending step
- **34.** A name of only spaces is no name
- **35.** `task_current` is one snapshot
- **36.** A move out of `blocked` writes `unblocked`, with its reason
- **37.** A skip keeps a failure's end time
- **38.** Reads do not move `last_seen_at`
- **39.** A review is an `event_log` entry
- **40.** Request keys are exact, and none is repeated
- **41.** A body is `application/json`
- **42.** An unknown path is `no_route`
- **43.** The key names the role
- **44.** A viewer key does not write
- **45.** Directive cap and ranking
- **46.** Expired directives are left out and counted
- **47.** `review_by` on ratify
- **48.** Directive counts are always present
- **49.** Agent-scoped directives count for the caller's own role
- **50.** The UI reads are operator and viewer reads
- **51.** Dashboard figures
- **52.** Directive reaffirm (D26)
- **53.** The UI's operator name is the key's name
- **54.** Search across projects for the UI needs no project, for the operator and viewer

Items 62 and 63, as approved on 2026-12-15:

- **62.** Decision history and re-decisions (#320). The inferred backfill rows are kept as built.
- **63.** The `task_browse` fields `query`, `offset` and `total` (#319).

Items 64 to 79, token usage (D43, #325), as approved on 2026-12-15 (M6.5; 8b, 8c and 8d are built, the operator's check of 8d still to do):

- **64.** Only counts leave the machine
- **65.** `usage_report` is a batch of 1 to 500, and each record stands alone
- **66.** A message id is reported once, however often it is sent
- **67.** A larger output replaces the counts, and attribution stays
- **68.** The server attributes usage when the report arrives
- **69.** Usage with no active task is kept, unattributed
- **70.** A subagent's usage counts toward the step it ran under
- **71.** `occurred_at` is the one time a client sets
- **72.** Prices are exact, append-only and the operator's; a price date after today (UTC), or earlier than the model's latest price date, is refused (operator-approved 2026-12-15, after #332)
- **73.** Cost is computed when read from the task's locked price
- **74.** A model with no locked price shows no cost
- **75.** The usage reads are UI reads
- **76.** `usage_summary` groups and filters as CONTRACT §8.1 says
- **77.** An agent reports only for its own project
- **78.** A task's price for a model is locked, and never changes (the operator's requirement); a first price for an unpriced model may take any past date and locks (the date rules of item 72 are operator-approved 2026-12-15, after #332)
- **79.** The collector writes as `usage-collector` when no agent name is set
