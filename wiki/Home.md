# Cairnbook

_Status as of 2026-12-08: M5 (Plugin) is current. The M5b web UI (Carbon 3) is built and runs on the central server; the operator's check is next. The learnings review is on `main`: suggested decisions, deferral, directive proposals and the at-close review (#305, #306, #312). The exit checks for M1, M2 and M3 have passed, and M4's passed by operator ruling on 2026-11-06. Live progress is on the [milestones](https://github.com/djm56/cairnbook/milestones) and the [Cairnbook Roadmap board](https://github.com/djm56/cairnbook/projects)._

Cairnbook is an operating record for coding agents. An agent records the task it is on, the steps it takes, what happened and what it learned. The next agent reads that back before it starts. An operator turns the best lessons into rules that every agent follows.

A cairn is a pile of stones left on a trail for whoever comes next: each stone rests on the ones before it. Cairnbook keeps that kind of record for each task, so what came before supports what comes after.

## What Cairnbook does

- **Task state.** The current task, its brief, its steps and a journal. A new session continues where the last one stopped.
- **Learning.** Agents propose findings, patterns and notes about agents. Agents suggest a decision on each, at close or on request; the operator accepts, rejects or defers it. Where two or more say one thing, an agent drafts a directive and the operator ratifies it: a rule agents read before they work. See [Learnings-Review](Learnings-Review).
- **Recall.** Before a task starts, Cairnbook returns the directives, lessons and similar past tasks that apply.
- **Review.** A web UI to follow tasks, decide on learnings and ratify directives. See [Web-UI](Web-UI). Scheduled review agents are optional and come later. A per-project AI review that only suggests is placed in M6.8 (the order was adopted 2026-12-22; the review's design, D47, was adopted 2026-12-24); the add-on registry, the secret check, the scheduler and the review run itself (PR #408, merged 2026-12-31) are built; the directive proposals are not (see the [Roadmap](Roadmap)).

![The dashboard](https://raw.githubusercontent.com/djm56/cairnbook/main/docs/images/ui/dashboard.png)

Cairnbook is one binary, `cairnbook`. It uses SQLite with full-text search. Clients talk to one central server, `cairnbook serve`, over HTTP with an API key. The operator decides: agents can only propose.

## Start here

Pick the goal you have.

| Goal | Read |
|---|---|
| Try Cairnbook on your own machine | [Quick-Start](Quick-Start), then [Install-Local](Install-Local) for each step in detail |
| Run a server that other machines reach | [Install-Server](Install-Server) |
| Upgrade a server or a local install that is already running | [Upgrade](Upgrade) |
| Install the Claude Code plugin, the recommended route for Claude Code | [Install-Plugin](Install-Plugin) |
| Connect Claude Code, opencode or pi | [Connecting-Agents](Connecting-Agents) |
| See the web UI, or decide on learnings and directives | [Web-UI](Web-UI), [Learnings-Review](Learnings-Review) |
| Check that an install works, or find out why a check failed | [Checks](Checks), and [Troubleshooting](Troubleshooting) |
| Look up a command, flag, tool or exit code | [CLI-Reference](CLI-Reference), [MCP-Tools](MCP-Tools), [Binaries](Binaries) |
| Work on the code | [Getting-Started](Getting-Started) |

## Where each topic lives

| Topic | Page |
|---|---|
| Building the binary, and the Makefile targets | [Binaries](Binaries) |
| Keys, roles, backup, restore and logs | [Operations](Operations) |
| What each `cairnbook` command does, and its exit codes | [CLI-Reference](CLI-Reference) |
| What each MCP tool takes and returns | [MCP-Tools](MCP-Tools) |
| How the design fits together | [Architecture](Architecture) |
| The milestones and their exit checks | [Roadmap](Roadmap) |
| The adopted and pending decisions | [Decisions](Decisions) |
| How issues, pull requests and the wiki are run | [How-We-Work](How-We-Work) |
| The terms Cairnbook uses | [Glossary](Glossary) |

The design and the contract are in the repository. This wiki summarises them, and says where each rule comes from. Where a page and a document differ, the document is the authority: [DESIGN.md](https://github.com/djm56/cairnbook/blob/main/docs/DESIGN.md) says what Cairnbook is, [CONTRACT.md](https://github.com/djm56/cairnbook/blob/main/docs/CONTRACT.md) says what each tool does, and [PLAN.md](https://github.com/djm56/cairnbook/blob/main/docs/PLAN.md) gives the milestones and their exit checks. The rules for contributors are in [CONTRIBUTING.md](https://github.com/djm56/cairnbook/blob/main/CONTRIBUTING.md).

## Status

- **Phases 0 to 2:** done, and their exit checks passed.
- **M1, Server-mode MCP:** exit check passed (MCP stdio flow test, recorded 2026-11-03).
- **M2, Server:** exit check passed on 2026-11-02 (live run, #19).
- **M3, Web UI and dashboard:** exit check passed (web UI exit-check test, recorded 2026-11-03).
- **M4, Hooks and CLI:** exit check passed by operator ruling (the /compact hand check, recorded 2026-11-06). Sections 4 and 5 of the guide are not run, and #206 (the hook text) was open under M5 and closed 2026-11-21 with PR #229.
- **M5, Plugin:** current. The Claude Code plugin (0.7.4) is on `main` and is the recommended route for Claude Code. [Connecting-Agents](Connecting-Agents) describes the route without it.
- **M5b, Web UI: Carbon 3:** built, and running on the central server. The operator's check ([M5B-UI-CHECK.md](https://github.com/djm56/cairnbook/blob/main/docs/M5B-UI-CHECK.md)) is next.
- **M6, Learnings review (#307, #299):** built and on `main`. The operator's live run is next. See [Learnings-Review](Learnings-Review).
- **M6.6b, M6.7, M6.8 and M9:** adopted into the build order by the operator on 2026-12-22 (D45, D46). M6.6b has items 1 to 5 built and merged (items 1, 2, 3 and 5, then item 4 in PR #361, merge eeb305e, issue #360) and its exit check is met with operator decisions (2026-12-23; PLAN's M6.6b section has the record, with what was not run); M6.6b closed on 2026-12-23. M6.7 Database care has items 1 to 6 built and merged (PR #364, #366, #371, #372 and #368, 2026-12-23 to 2026-12-24); its exit check is not met (the warnings bullet has no evidence, the redact bullet has only Go tests behind it, and the prune-and-restore bullet lacks a prune run with `--apply` and a pasted restore of the newest copy; PLAN's M6.7 section has the record), and the operator closed it on 2026-12-30 with the check not met. M6.8 has items 1, 2 (all three cuts), 3, 4 and 5, 6(a), 6(b), 6(c), 6(d) (the review run, PR #408, merged 2026-12-31, and its follow-up, PR #415, merged 2026-12-31), the daily schedule (PR #411, merged 2026-12-30), the first cut of item 10 and the Directives page part of item 8 built and merged; M9 has its spike (item 1, PR #390) merged and the backend is not built. See the [Roadmap](Roadmap) for the pull requests. **After the pilot** is still proposed and awaits the operator. See the [Roadmap](Roadmap).
- **M7, M8 and Later:** planned. The import from bishop-memory is in Later (D42): Cairnbook starts clean. See the [Roadmap](Roadmap).

## Pages

- [Web-UI](Web-UI): every page of the web UI, with screenshots.
- [Learnings-Review](Learnings-Review): how learnings become directives, from proposal to ratifying.
- [Quick-Start](Quick-Start): the shortest correct path on one machine, with a "you should see" line for each step.
- [Install-Local](Install-Local): the developer install in detail: prerequisites, files, environment variables and checks.
- [Install-Server](Install-Server): a server other machines reach, with TLS by files or behind a proxy.
- [Upgrade](Upgrade): upgrading a running server or a local install, and rolling back.
- [Binaries](Binaries): every Makefile target, version strings, supported systems and where the binary goes.
- [CLI-Reference](CLI-Reference): the 19 verbs of `cairnbook`, plus `help` and `version`, with their flags, environment and exit codes.
- [MCP-Tools](MCP-Tools): the 18 tools `cairnbook mcp` serves, one section each.
- [Install-Plugin](Install-Plugin): installing the Claude Code plugin from a marketplace or a local checkout, checking it, and recording a first task.
- [Connecting-Agents](Connecting-Agents): Claude Code, opencode (experimental), pi (experimental), and the hooks.
- [Operations](Operations): keys and roles, backup, restore, logs and common tasks.
- [Checks](Checks): the checks an operator can run, what each means, and the CI workflows.
- [Troubleshooting](Troubleshooting): symptoms, their causes and their fixes.
- [Architecture](Architecture): the shape of the design, with links into DESIGN.md.
- [Roadmap](Roadmap): the milestones M1 to M8 (with M6.5 and M6.6), the adopted M6.6b, M6.7, M6.8 and M9, the proposed After the pilot, and Later, with their exit checks and status.
- [Decisions](Decisions): the adopted decisions, and the ones still waiting for the operator.
- [How-We-Work](How-We-Work): issues, branches, pull requests, CI, labels and the board.
- [Glossary](Glossary): the terms Cairnbook uses.
- [Getting-Started](Getting-Started): for contributors: the source, the build and the checks.
