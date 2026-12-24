# Cairnbook

An operating record for coding agents. Agents record the task they are on, the steps
they take, what happened and what they learned. The next agent reads that
back before it starts. An operator turns the best lessons into rules that
every agent follows.

A cairn is a pile of stones left on a trail for whoever comes next: each stone
rests on the ones before it. Cairnbook keeps that kind of record for each task,
so what came before supports what comes after.

<!-- cairn-milestone: M5 -->

> **Status as of 2026-12-08:** M5 (Plugin) is current. The M5b web UI (Carbon 3) is built and runs on the central server; the operator's check is next. The learnings review is on `main`: suggested decisions, deferral, directive proposals and the at-close review (#305, #306, #312). The exit checks for M1, M2 and M3 have passed, and M4's passed by operator ruling on 2026-11-06. Live progress is on the
> [milestones](https://github.com/djm56/cairnbook/milestones)
> and the [Cairnbook Roadmap board](https://github.com/djm56/cairnbook/projects).
>
> Read [docs/DESIGN.md](docs/DESIGN.md) for what Cairnbook is, and
> [docs/PLAN.md](docs/PLAN.md) for the build order. Cairnbook replaces
> [bishop-memory](https://github.com/djm56/bishop-memory), which keeps
> running until the move is done.

At-a-glance progress (offline): [PROGRESS.md](PROGRESS.md). Quick install and update for a test server: [QUICK-INSTALL](docs/QUICK-INSTALL.md) and [QUICK-UPDATE](docs/QUICK-UPDATE.md).

[![CI](https://github.com/djm56/cairnbook/actions/workflows/ci.yml/badge.svg)](https://github.com/djm56/cairnbook/actions/workflows/ci.yml)

## What it does

- **Task state.** The current task, its brief, its plan, its steps and a
  journal. A new session continues where the last one stopped.
- **Learning.** Agents propose findings, patterns and notes about agents
  as they work. When an agent closes a task, it is asked to suggest a
  decision on the waiting learnings its work touched. The operator accepts,
  rejects or defers each one. Where two or more say one thing, an agent drafts
  a **directive**, and the operator ratifies it: a rule agents read before
  they work, in one project or all of them.
- **Recall.** Before a task starts, Cairnbook returns the directives, lessons and
  similar past tasks that apply.
- **Review.** A web UI to follow tasks, decide on learnings and ratify
  directives, with every suggestion and its evidence beside the decision.

![The Cairnbook dashboard: running tasks, and the learnings and directives waiting on the operator](docs/images/ui/dashboard.png)

| Deciding on learnings | Ratifying a proposed directive |
|---|---|
| ![A learning with an agent's suggestion to defer, and the decide form starting on it](docs/images/ui/learnings-review.png) | ![A directive proposal with its evidence and length](docs/images/ui/directives-proposed.png) |

The screenshots come from a demo server with sample projects. Every page is on the wiki's
[Web-UI](https://github.com/djm56/cairnbook/wiki/Web-UI) page, and the review from proposal to
directive is on [Learnings-Review](https://github.com/djm56/cairnbook/wiki/Learnings-Review).

It works with any agent harness. Claude Code connects through MCP and hooks; OpenCode,
pi and others connect through the CLI, over the same HTTP API. One binary, `cairnbook`, is
the MCP server, the CLI, the hook helper and the server. The database is the source of
truth, and the operator decides: agents only propose.

## Quick start

Each step, with what you should see, is on the wiki's
[Quick-Start](https://github.com/djm56/cairnbook/wiki/Quick-Start) page. In brief, on one
machine, with Go 1.26 or later:

```bash
git clone https://github.com/djm56/cairnbook.git
cd cairnbook
make build
mkdir -p ~/.local/bin
install -m 0755 bin/cairnbook ~/.local/bin/cairnbook
mkdir -p ~/cairnbook-data
cairnbook serve --db ~/cairnbook-data/cairnbook.db                              # in a second terminal, left running
cairnbook key add --db ~/cairnbook-data/cairnbook.db --name laptop --scope agent  # copy the key it prints, now
mkdir -p -m 700 ~/.config/cairnbook && chmod 700 ~/.config/cairnbook
printf 'API key: ' >&2; read -rs K; echo >&2                         # type the key you copied; it is not echoed
(umask 077 && printf 'CAIRNBOOK_API_KEY=%s\n' "$K" > ~/.config/cairnbook/client.env); unset K
cairnbook init --project my-project --server http://127.0.0.1:8788      # in your project folder
cairnbook enable --agent claude-code
claude mcp add cairnbook -- "$(command -v cairnbook)" mcp
cairnbook doctor
```

The block stores the key in `~/.config/cairnbook/client.env` before `cairnbook doctor` runs, as the
Quick-Start gives it. `cairnbook doctor` should show five lines, each `ok`.

`.cairnbook.toml` is committed to the project. It names the project and the server, and `server` is
required (D11). The API key does not go in this file, and neither does a user name or password in
the server URL.

```toml
project = "acme-api"
server = "https://cairnbook.lan:8788"
# track = "nudge"   # how hard the hooks steer work to a task: nudge (the default), enforce or off
# review = "auto"   # ask the closing agent to suggest decisions on waiting learnings: auto (the default) or manual
```

For Claude Code, the plugin is the recommended route. It brings the MCP server and the hooks from one install, so the `enable` and `claude mcp add` lines above are not needed. Claude Code 2.1.275 or later (the version the [Claude Code plugin docs](https://code.claude.com/docs/en/discover-plugins) give for `--marketplace`) installs it from GitHub in one line: `/plugin install cairnbook --marketplace djm56/cairnbook`. [Install-Plugin](https://github.com/djm56/cairnbook/wiki/Install-Plugin) has the steps, and a route from a local checkout for developing the plugin. Use the plugin or the lines above, not both.
The tool was named Cairn until 2026-11-27, when it became Cairnbook (decision D38). The
repository and the Go module were renamed to `cairnbook` on 2026-11-30, and GitHub redirects
the old `cairn-memory` URLs. An install made under the old name keeps working, and so does an API key issued under it
(prefix `cairn_`); new keys start with `cairnbook_`. See
[Upgrade](https://github.com/djm56/cairnbook/wiki/Upgrade#from-cairn-to-cairnbook).

## Where to read next

Each procedure is on the wiki. The wiki is canonical for how to do a thing; the repository
docs are canonical for the design.

| Page | Read it for |
|---|---|
| [Quick-Start](https://github.com/djm56/cairnbook/wiki/Quick-Start) | One machine, from a clone to a working client, step by step |
| [Install-Plugin](https://github.com/djm56/cairnbook/wiki/Install-Plugin) | The Claude Code plugin: install it, check it, and record a first task |
| [Install-Local](https://github.com/djm56/cairnbook/wiki/Install-Local) | A developer machine: the files, the PATH, the key and the hooks |
| [Install-Server](https://github.com/djm56/cairnbook/wiki/Install-Server) | A server that other machines reach, under systemd, with TLS or behind a proxy |
| [Upgrade](https://github.com/djm56/cairnbook/wiki/Upgrade) | Upgrading a server or a local install, the backup before it, and the rollback |
| [Binaries](https://github.com/djm56/cairnbook/wiki/Binaries) | Where the builds come from, and what the version strings mean |
| [Web-UI](https://github.com/djm56/cairnbook/wiki/Web-UI) | Every page of the web UI, with screenshots |
| [Learnings-Review](https://github.com/djm56/cairnbook/wiki/Learnings-Review) | How learnings become directives: suggestions, the at-close review, deciding, proposals and ratifying |
| [MCP-Tools](https://github.com/djm56/cairnbook/wiki/MCP-Tools) | The 18 MCP tools: what each takes, returns and refuses |
| [CLI-Reference](https://github.com/djm56/cairnbook/wiki/CLI-Reference) | Every verb, its flags, its environment variables and its exit codes |
| [Checks](https://github.com/djm56/cairnbook/wiki/Checks) | `cairnbook doctor` and the operator check, `scripts/smoke-check.sh` |
| [Operations](https://github.com/djm56/cairnbook/wiki/Operations) | Keys and roles, backups, logs and certificates for a running server |
| [Troubleshooting](https://github.com/djm56/cairnbook/wiki/Troubleshooting) | The messages you are likely to see, why, and what to do |

## Using the CLI

The CLI is for an agent with only a shell, or a harness without MCP. Each verb calls
the server over HTTP with the key from `CAIRNBOOK_API_KEY` or `~/.config/cairnbook/client.env`,
and needs `server` in `.cairnbook.toml` or `CAIRNBOOK_SERVER`, as `cairnbook mcp` does. The verbs
that take `--json` write, on one line, the object the MCP tool returns. The full list of
verbs is in [CLI-Reference](https://github.com/djm56/cairnbook/wiki/CLI-Reference).
`cairnbook export project` prints every task of the project as Markdown on stdout; redirect it to a file to keep it.

`--agent` names the calling agent. The write verbs, `task current`, `recall`, `prime`,
`status` and `hook session-start` take it from `CAIRNBOOK_AGENT` when the flag is left out.
`status` and the session-start hook use it only to count the directives for that role.
`directive list` does not read `CAIRNBOOK_AGENT`, so it lists every role unless `--agent` is
given. A write with no agent name is refused on the CLI with exit 2. A malformed
`CAIRNBOOK_AGENT` is refused by every verb with exit 2, reads included.

**Hooks.** `cairnbook enable --agent claude-code` adds six hooks to the project's
`.claude/settings.local.json`: `session-start`, `pre-compact`, `stop`, and, from D41,
`prompt-submit` and `pre-tool-use`, which steer every prompt to a task, and
`post-close`, which asks the agent that closed a task to suggest decisions on the
proposed learnings its work touched (#312). `review = "manual"` in
`.cairnbook.toml` turns that off. `track` in
`.cairnbook.toml` sets how hard: `nudge` (the default), `enforce` or `off`. It keeps every
other entry, and copies the original file to `cairnbook/backups/<project>` in the user's
cache directory, outside the project, before it writes. `--dry-run` writes nothing.
`enable` writes hooks only. It does not register the MCP server. That is done by the M5
plugin, or by hand with `claude mcp add cairnbook -- "$(command -v cairnbook)" mcp`, which uses
the absolute path of the binary. The Claude Code plugin is the recommended route, and it is on `main`.
When the plugin is enabled in Claude Code settings, `enable` says so and adds no hooks (D34). That
check is built and not released yet.

In Claude Code, the session-start hook is what is meant to carry a task across `/compact`.
Its matcher names `compact`, so it runs again after compaction, and its output is added
to the agent's context. The M4 hand check of that carry, [docs/M4-HAND-CHECK.md](docs/M4-HAND-CHECK.md)
section 3, was run on 2026-11-06 and passed by operator ruling. The agent also called
`task_current` after the compact, and the hook text of that run asked for that call, which the guide's
rule counts as not run. On 2026-11-17 the operator decided that the hook text stops asking for it
(D35). That change is built and not released yet (#206). The pre-compact hook is installed. The hooks reference says its stdout becomes instructions for the compaction summary; that is not confirmed in a live session (#26). [DESIGN.md §4.1](docs/DESIGN.md#41-session-start) has the
design.

**OpenCode and pi (EXPERIMENTAL).** `cairnbook enable --agent opencode` and `--agent pi` register
the MCP server in the client's own config and write the task-loop instructions into the
project. Neither client has hooks, and neither path has been confirmed by a real run of the
client. The steps are in [Connecting-Agents](https://github.com/djm56/cairnbook/wiki/Connecting-Agents).

**Exit codes.** A failed call of the verbs that take `--json` exits with the code of its error
kind, so a script can tell a refusal from a missing row. The table is in
[CLI-Reference](https://github.com/djm56/cairnbook/wiki/CLI-Reference#exit-codes).

## Running the server

`cairnbook serve` is the server, and the only listener in the binary. It keeps its data in the
SQLite file named by `--db`, which is created if it does not exist. It listens on loopback at
`127.0.0.1:8788` unless `--addr` says otherwise. An address other than loopback needs TLS, by
`--tls-cert` and `--tls-key`, or `--behind-proxy` when a proxy in front of the server terminates
TLS. It also needs at least one active API key. A loopback server with no key starts, and refuses
every call until one exists. `GET /healthz` answers a liveness check without a key. The bind rules
are in [DESIGN.md §5.3](docs/DESIGN.md#53-the-server). The setup for a server that other machines
reach is in [Install-Server](https://github.com/djm56/cairnbook/wiki/Install-Server) and
[docs/DEPLOY.md](docs/DEPLOY.md).

### Making keys

```bash
cairnbook key add    --db ./cairnbook.db --name ci --scope agent
cairnbook key list   --db ./cairnbook.db
cairnbook key revoke --db ./cairnbook.db --name ci
```

`--scope` is `agent` for the MCP tools, `operator` for decisions and ratification, or `viewer`
for read-only access. `key add` prints the key once, on stdout. Store it then: nothing shows it
again. The database keeps only its hash. `key add` creates the database when it does not exist,
owner-only, and says so on stderr. `key revoke` ends the key at its next call, and a revoked name
is not reused. `key list` and `key revoke` need a database that exists.

`key add`, `key list`, `key revoke`, `user add`, `user list`, `user unlock` and `user reset-password`
open the database with the same migrator as `serve`. A newer binary therefore upgrades an older
database when you run any of them, even `key list` and `user list`, which only read. Only `backup`
opens a database without migrating it. `restore` checks the backup without migrating it, then
migrates the copy it places to the schema of the binary that runs it, so run a rollback restore
with the old binary. Run the other commands with the new binary once
you are ready to upgrade, and take the backup first ([Upgrade](https://github.com/djm56/cairnbook/wiki/Upgrade)).

### Backup and restore

```bash
cairnbook backup  --db ./cairnbook.db ./cairnbook-backup.db
cairnbook restore --db ./cairnbook.db ./cairnbook-backup.db
```

`backup` writes a consistent copy to a new file, owner-only, while the server runs. It refuses a
file that already exists. `restore` checks the backup first (it opens, passes SQLite's integrity
check, and is not from a newer build). For a database it can read, it refuses while the database is
open. For a file it cannot read, no check for a running server is possible, so stop `cairnbook serve`
before you confirm, whichever path it takes. It then asks you to type the database path at a
terminal, and there is no flag to skip that. A restore from a pipe or a script is refused.

**Pre-restore files are kept.** A restore never deletes anything. Before it moves the database, it
folds the database's `-wal` into the file and switches the file out of WAL mode, so the database file
alone holds all the state the server last saw. Then it moves the database to `<db>.pre-restore-<UTC
time>`. A `-shm` beside it is moved too, to the same name with `-shm` added, and every move is printed.
A file that cannot be read as a database is moved as it is, with no checkpoint, and the output says so.
Keep the kept files until you have checked the restored server, and delete them yourself when you are
sure.

**If a restore fails.** A restore that stops after its first move says where the database before it is,
and the steps that put it back. The files to put back are the ones the restore printed as moved. To put
them back: stop `cairnbook serve`, move any file now at `<db>` aside, then run `mv <db>.pre-restore-<UTC
time> <db>`, and for a `-shm` the same with `-shm` added to both names. A server that finds no database at
its path, with a `<db>.pre-restore-*` file beside it, refuses to start and says so: that is an interrupted
restore, and it does not create an empty database over it. Put the files back as above, then start the
server. To start a new, empty database instead, check those files, move every one of them out of the folder
yourself, and start the server again: nothing is deleted. A restore into a path with no database also refuses
while a `-wal` or `-shm` is beside it; move those out by hand, then run the restore again.

The rules and the order of the steps are in [DESIGN.md §5.2](docs/DESIGN.md#52-commands). This section is
the one copy of the restore-failure steps, which DEPLOY.md, DESIGN.md and [Operations](https://github.com/djm56/cairnbook/wiki/Operations)
refer to.

## Setting up a client

A client sends its key with every call. Give it in the environment, or in a file only you can read.
[Quick-Start](https://github.com/djm56/cairnbook/wiki/Quick-Start) step 4 and
[Install-Local](https://github.com/djm56/cairnbook/wiki/Install-Local) give the commands. `CAIRNBOOK_API_KEY`
is read first. A `client.env` that any other user can read or write is refused, and the client says
`chmod 600`. The client does not follow a redirect, so the key is never sent to a second address.
`cairnbook doctor` reports where the key was found, and whether the server accepted it. It warns when a key
would go over plain `http` to a host that is not loopback, and it never prints the key.

## Web UI

`cairnbook serve` also serves a web UI at `/ui/`, from the same process and address as the API. Open it in a
browser and sign in with a username and password (made with `cairnbook user add`), or paste an operator key or a
viewer key on the sign-in page's key form, which is kept for a transition. An agent key is refused there. A
viewer key reads every page and is refused every action. Operator keys make the changes. The pages are the
dashboard, tasks, learnings, directives, projects and search; [Web-UI](https://github.com/djm56/cairnbook/wiki/Web-UI)
shows each one. The design is in
[DESIGN.md §5.5](docs/DESIGN.md#55-the-web-ui). The proxy, cookie and rate-limit rules for a server that
other machines reach are in [docs/DEPLOY.md](docs/DEPLOY.md). A hand check of the UI through a real proxy
is in [docs/M3-UI-CHECK.md](docs/M3-UI-CHECK.md).

## Documentation

| Document | What it covers |
|---|---|
| [The wiki](https://github.com/djm56/cairnbook/wiki) | The procedures: install, upgrade, operate, and the reference pages. Published from `wiki/` |
| [docs/DESIGN.md](docs/DESIGN.md) | Concepts, data model, the MCP tools, architecture, clients, security |
| [docs/DEPLOY.md](docs/DEPLOY.md) | Running `cairnbook serve` for other machines: TLS, a proxy, the systemd unit, keys, backup, upgrade |
| [docs/M2-LIVE-RUN.md](docs/M2-LIVE-RUN.md) | The M2 live run on a second machine: the checklist and what to report back |
| [docs/M4-HAND-CHECK.md](docs/M4-HAND-CHECK.md) | The M4 hand check: the `/compact` check on Claude Code, and the OpenCode and pi checks |
| [docs/M5B-UI-CHECK.md](docs/M5B-UI-CHECK.md) | The M5b web UI exit check, run on the central server |
| [docs/M6R1-UI-CHECK.md](docs/M6R1-UI-CHECK.md) | The operator's check of the web UI changes #319 to #324 (M6 review 1) |
| [docs/M65-UI-CHECK.md](docs/M65-UI-CHECK.md) | The operator's check of the three token usage pages (M6.5 phase 8d) |
| [docs/M66-ACCOUNTS-CHECK.md](docs/M66-ACCOUNTS-CHECK.md) | The operator's check of M6.6 Accounts: sign-in, the account and admin pages, the upgrade and its rollback, on a throwaway server on your own machine |
| [docs/CONTRACT.md](docs/CONTRACT.md) | Every tool's inputs, outputs, errors and rules; the operator calls |
| [docs/PLAN.md](docs/PLAN.md) | Build order: milestones M1 to M8 (with M6.5 and M6.6) and Later with exit checks, what is guided by bishop-memory, migration, decisions |
| [CHANGELOG.md](CHANGELOG.md) | What changed, by pull request, under Unreleased |
| [CONTRIBUTING.md](CONTRIBUTING.md) | Building, the checks CI runs, the review rule, and keeping the docs current |

## Project management

- [Wiki](https://github.com/djm56/cairnbook/wiki): summaries and how the work is run.
- [Milestones](https://github.com/djm56/cairnbook/milestones): one per milestone, M1 to M8 (with M5b, M6.5 and M6.6) and Later, beside the closed Phase 0 to 2 milestones and the empty Phase 9 and Phase 10 ones.
- [Issues](https://github.com/djm56/cairnbook/issues): the work, from forms.
- [Projects](https://github.com/djm56/cairnbook/projects): the board that tracks each issue.
- [CHANGELOG.md](CHANGELOG.md): what each pull request changed.

## Written up

Why Cairnbook exists and how it's being built: [the Building Cairn series](https://maidens.co.za/cairnbook/?mtm_campaign=github-readme&mtm_kwd=cairnbook#series).

## Licence

Cairnbook is source-available under the
[Functional Source License, Version 1.1, with an Apache 2.0 future licence](LICENSE)
(FSL-1.1-ALv2). In plain words:

- You may use, copy, change and self-host it, including at work.
- You may not make it available to others in a commercial product or service that
  competes with it, meaning one that substitutes for it or offers the same or
  substantially similar functionality, hosted or not.
- Each version becomes Apache 2.0 two years after its release.

Copies published before this change stay under MIT. The full terms are in
[LICENSE](LICENSE); see [fsl.software](https://fsl.software) for the licence and its
background.

## Contributing

See [CONTRIBUTING.md](CONTRIBUTING.md).
