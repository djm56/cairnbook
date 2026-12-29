# CLI reference

_Status as of 2026-11-06: M5 (Plugin) is current. M4's exit check passed by operator ruling; sections 4 and 5 of the [hand-check guide](https://github.com/djm56/cairnbook/blob/main/docs/M4-HAND-CHECK.md) are not run. Checked against the code at 8b651da, and against the help text the binary prints._

The verbs of the `cairnbook` binary, one line each, as `cairnbook help` lists them. The sections below give each verb's synopsis, its flags, its environment and its exit codes. The flags are the ones `cairnbook <verb> --help` prints. Where the help is silent, this page says so.

<!-- The table between the markers is read by cmd/cairnbook/docs_drift_test.go. Keep the markers, and keep the first column as one verb name in backticks. -->
<!-- cairnbook-cli-verbs:begin -->
| Verb | Summary |
|------|---------|
| `version` | Print the cairnbook version |
| `help` | List the sub-commands |
| `mcp` | Serve the MCP tools over stdio, through the Cairnbook server |
| `init` | Write .cairnbook.toml: the project name and the server |
| `export` | Print a task, or the project's tasks, as Markdown: export task [id] or export project |
| `hook` | Output for a client hook: session-start, pre-compact or stop |
| `enable` | Install a client's hooks into the project: enable --agent claude-code [--dry-run] |
| `status` | Show the server, the project and the active task |
| `task` | Read or write a task: task current\|get\|list\|start\|update\|close, each with --json |
| `step` | Add, update or plan the steps of a task: step add\|update\|plan, each with --json |
| `event` | Log an event on a task: event log, with --json |
| `learning` | Propose, list or recommend on learnings: learning add\|list\|recommend, each with --json |
| `directive` | List or propose directives: directive list\|propose\|proposals, each with --json |
| `recall` | What applies to a goal: recall --goal text [--agent role], with --json |
| `search` | Full-text search of tasks, events, learnings, directives and notes: search --query text, with --json |
| `prime` | The session-start view for an agent with only a shell: prime [--agent role], with --json |
| `doctor` | Check the project file, the server and the connection; changes nothing |
| `serve` | Run the Cairnbook server: serve --db <file> [--addr host:port] |
| `key` | Make, list and revoke API keys: key add\|list\|revoke --db <file> |
| `user` | Make, list, unlock and reset users: user add\|list\|unlock\|reset-password --db <file> |
| `backup` | Copy the server's database to a new file: backup --db <file> <out> |
| `db` | Report on the server's database, read-only: db status --db <file> |
| `restore` | Replace the server's database from a backup, after a typed confirmation: restore --db <file> <backup> |
<!-- cairnbook-cli-verbs:end -->

The table has 23 rows, one for each entry in the binary's dispatch table: 21 verbs, plus `help` and `version`. `import` is deferred to Later (D42) and is not a verb: `cairnbook import` is an unknown command.

## Conventions

- **Usage.** `cairnbook <verb> [subcommand] [flags]`. A verb group such as `task` or `step` takes no `--help` of its own. Its subcommand does: `cairnbook task get --help`.
- **Help.** `cairnbook help`, `cairnbook -h`, `cairnbook -help` and `cairnbook --help` print the list of verbs and the exit-code table, to stdout, and exit 0. With no arguments, the same text goes to stderr and the exit is 2.
- **Unknown command.** A message on stderr, the list of verbs, and exit 2.
- **`--agent`.** On the verbs that take it, it names the caller. When it is left out, `CAIRNBOOK_AGENT` is used. `directive list` does not read `CAIRNBOOK_AGENT`: it lists every role unless `--agent` is given. A write needs an agent name. On the CLI, a write with no name is refused before any call, with exit 2 and the message on stderr: `<verb>: no agent name: give --agent <name>, or set CAIRNBOOK_AGENT to one`. Over MCP the same case is an `invalid` refusal (exit 3 where a verb reports it), and the adapter asks for the `agent` argument instead.
- **Text from standard input.** A text flag given the value `-` reads standard input, for example `--summary -`. `task start`, `task update`, `task close`, `step plan`, `step add` and `search` take their long text this way.
- **JSON from standard input.** `--json-input` reads one JSON object from standard input. It is on `task start`, `task update`, `task close` and `step plan`. A list left out of the object is absent. On `task update`, a list given replaces the whole list.
- **Lists.** A list with nothing in it prints `no <items>`, such as `no tasks`, `no directives` or `no learnings`. That is not an error, and the exit is 0.
- **Paging.** Verbs with `--cursor` take the value that a previous page printed as its next cursor. Page sizes are in each verb's section.

### Environment variables

These are the environment variables the verbs read directly. [Install-Local](Install-Local) explains how to set them.

| Variable | Read by | Meaning |
|---|---|---|
| `CAIRNBOOK_PROJECT` | Every project-scoped verb | The project name. It wins over `.cairnbook.toml` |
| `CAIRNBOOK_SERVER` | Every verb that calls the server | The server's base URL. It wins over the `server` line of `.cairnbook.toml` |
| `CAIRNBOOK_API_KEY` | Every verb that calls the server | The API key. Read before `~/.config/cairnbook/client.env` |
| `CAIRNBOOK_AGENT` | `task current`, `recall`, `prime`, `status`, `hook session-start`, `mcp` (its reads only), and every write verb | The caller's name, when `--agent` is left out. `status` and the session-start hook use it only to count the directives for that role. A value with a control character, or a space at either end, is refused by every verb with exit 2, reads included, even when `--agent` is given. The message says to fix or unset it |
| `CAIRNBOOK_ADDONS` | `serve` | Set to `off` (any case, surrounding spaces ignored), it turns every add-on off, for recovery: Admin > Add-ons shows them forced off and refuses a change. Any other non-empty value is logged and ignored. [Web-UI, Admin](Web-UI#admin) |
| `CLAUDE_PROJECT_DIR` | Any verb that looks for `.cairnbook.toml`, and `init` | The directory to search from, and where `init` writes `.cairnbook.toml` |

`serve` also reads `CREDENTIALS_DIRECTORY`, which systemd sets for a unit with `LoadCredential=`, to find the credential `cairnbook-secret-key` when `--secret-key-file` is not given. Two more are read indirectly. `HOME` gives the path of `~/.config/cairnbook/client.env`, and the cache folder of `enable`'s backups on macOS. `XDG_CACHE_HOME`, on Linux, moves that cache folder: `enable` uses it when it is set, and `~/.cache` when it is not. `XDG_CONFIG_HOME` is not read.

### Exit codes

The verbs that take `--json` exit with the code of the error kind of a failed call. A script can tell a refusal from a missing row.

| Exit | Kind | Meaning |
|---|---|---|
| 0 | none | Success |
| 1 | none, or `internal` | A failure with no kind: an internal failure of the server, or one raised on this machine |
| 2 | none | A usage error, refused before any call, such as `--limit` out of range or empty `--data`. The message is on stderr, with no JSON even with `--json`. Like 3, the request must be fixed |
| 3 | `invalid` | The request is malformed, such as malformed `--data`, a value is unknown, or there is no project. A missing agent name on the CLI is exit 2, not this. A script that treats only 3 as bad input should treat 2 as bad input too |
| 4 | `not_found` | The task, step, learning or directive is not in the caller's project |
| 5 | `refused` | A rule forbids the call now: a status move, the close policy, a second active task, or a change to a closed task |
| 6 | `operator_only` | An operator call without the operator role |
| 7 | `no_route` | The path is not a call. The server URL is probably wrong. A 404 from something that is not a Cairnbook server, such as a proxy's page, is this too |
| 8 | `unsupported_media_type` | The request body is not `application/json` |
| 9 | `unauthenticated` | The API key is missing, malformed, unknown or revoked (401) |
| 10 | `read_only` | A write made with a viewer key (403) |

The codes 3 to 10 apply to the verbs `task`, `step`, `event`, `learning`, `directive`, `recall`, `search` and `prime`. The other verbs exit 1 on a failure and 2 on a usage error. `doctor` exits 0 when no line fails and 1 when one does. `serve` exits 0 when a signal stops it, and 1 when it cannot start or stop.

Example, from a shell, with a task whose close policy is not yet met:

```bash
cairnbook task close task-20261106-01 --outcome done --json --agent main
echo $?
```

A close is a write, so it needs the caller's name: `--agent main` here, or `CAIRNBOOK_AGENT=main` in the environment. Without one the command exits 2 and prints the usage message on stderr, with no JSON.

**You should see** `{"error":{"kind":"refused","message":"close policy not met: summary, lessons, mistakes","missing":["summary","lessons","mistakes"]}}` on stdout, nothing on stderr, and then `5`.

### `--json`

- With `--json`, a successful call prints the result as one line of JSON on stdout. It is the object the MCP tool returns, so the shape is the one in [MCP-Tools](MCP-Tools).
- With `--json`, a failed call prints the HTTP API's error body as one line on stdout, and nothing on stderr: for example `{"error":{"kind":"not_found","message":"task task-20261106-09 not found"}}`. `missing` appears only for a refused close.
- A usage error (exit 2) prints its message on stderr, with no JSON, even when `--json` is given. `cairnbook --help` says so too, so a script must read stderr for it.
- Without `--json`, the output is a short text form, not JSON.
- A write whose text looks like a key, a token or a private key still succeeds, with exit 0. In the text form each warning is a `warning: ...` line on stderr after the result, so stdout is as it was; with `--json` the warnings are the `warnings` list inside the one object on stdout and nothing goes to stderr. A warning names the field and the kind of key, never the text. The check is a pattern check and misses things; Admin > Redact is the remedy for a real leak. Built in [PR #380](https://github.com/djm56/cairnbook/pull/380), not yet merged; the list is proposed as CONTRACT item 109.

## Verbs

### `version`

```bash
cairnbook version
```

Prints `cairnbook <version>`. `cairnbook -v` and `cairnbook --version` do the same. See [Binaries](Binaries) for the version strings.

### `help`

```bash
cairnbook help
```

Prints the list of verbs and the exit-code table. Exit 0.

### `mcp`

```bash
cairnbook mcp
```

Serves the MCP tools over stdio. It is started by an MCP client, not by hand. It takes no arguments: `cairnbook mcp --help` is a usage error, exit 2.

It needs a server (`CAIRNBOOK_SERVER` or `.cairnbook.toml`) and a key (`CAIRNBOOK_API_KEY` or `client.env`). Without either it refuses to start and exits 1, with `invalid: no server` or `invalid: no API key`. With a server and a key but no project, it starts, and every call is refused with the reason.

The tools are in [MCP-Tools](MCP-Tools).

### `init`

```bash
cairnbook init --project <name> --server <url>
```

| Flag | Required | Meaning |
|---|---|---|
| `--project <name>` | yes | The project name, such as `acme-api`. Lowercase letters and digits, in hyphen-separated groups, at most 64 characters |
| `--server <url>` | yes | The server's URL, such as `https://cairnbook.lan:8788`. It must not carry a user name or a password |

Writes `.cairnbook.toml` in the project directory: `CLAUDE_PROJECT_DIR` when it is set, otherwise the working directory. It never changes a value it finds: a `.cairnbook.toml` here or in a folder above with the same project and server exits 0 with nothing changed, and one with other values exits 1. When `CLAUDE_PROJECT_DIR` is set, it exits 1 if the working directory is outside it, or if either directory cannot be resolved. It refuses a server URL with a user name or a password, since the file is committed. In a folder that holds the old `.cairn.toml` and no `.cairnbook.toml`, it exits 1 without writing anything and names the rename to make first. It does not contact the server. Missing flags are a usage error, exit 2.

The help says the file is written whole or not at all where the filesystem has hard links, and directly where it does not. Issue #200 is open on the wording.

### `export`

```bash
cairnbook export task [id]
cairnbook export project
```

- `export task` prints one task as Markdown on stdout: its brief, its steps, its events and its close. Without an id it exports the active task. With no active task it exits 1 and says to give an id.
- `export project` prints every task of the project, open and closed, in the same form, and says so when there are none.

Both read through the server. An argument that is not an id, or a second argument to `export project`, is a usage error, exit 2.

### `hook`

```bash
cairnbook hook session-start
cairnbook hook pre-compact
cairnbook hook stop
cairnbook hook prompt-submit
cairnbook hook pre-tool-use
cairnbook hook post-close
```

Output for a client's hook. Claude Code runs these; you run them by hand only to see what they print. They never block a session: a hook exits 0 even when there is nothing to say.

- `session-start` prints the active task, its steps and its directives, as a block of text. With no project it prints `no context added` and exits 0.
- `pre-compact` prints the same block. In Claude Code, the output of this hook is not added to the agent's context. [Connecting-Agents](Connecting-Agents) explains the hooks.
- `stop` prints a warning only when a step of the active task is active with no summary. Otherwise it prints nothing.
- `prompt-submit` prints one paragraph for Claude Code to add to the prompt: the active task and its current step, or that work starts with `recall` and `task_start`. It prints nothing when `.cairnbook.toml` sets `track = "off"` (D41).
- `pre-tool-use` prints a PreToolUse deny when `.cairnbook.toml` sets `track = "enforce"` and no task is active. At any other level it reads only the project file, makes no call and prints nothing. A `track` value that is not `nudge`, `enforce` or `off` is reported on stderr and taken as `nudge`.
- `post-close` reads Claude Code's PostToolUse event for `task_close` on stdin. When the task it names is closed, it lists the project's proposed learnings that are not deferred, have no suggested decision and were not proposed with that task, up to 10 and a count of the rest. It prints them as PostToolUse `additionalContext`, asking the agent to call `learning_recommend` on each one its work touched, citing the task. With none waiting, or a task still open, it prints nothing. When `.cairnbook.toml` sets `review = "manual"`, it reads only the project file, makes no call and prints nothing; a `review` value that is not `auto` or `manual` is reported on stderr and taken as `auto` (#312).

`hook --help` is an unknown event, exit 2.

### `enable`

```bash
cairnbook enable --agent claude-code [--dry-run]
cairnbook enable --agent opencode [--dry-run]
cairnbook enable --agent pi [--dry-run]
```

| Flag | Required | Meaning |
|---|---|---|
| `--agent <name>` | yes | `claude-code`, `opencode` or `pi`. The last two are EXPERIMENTAL |
| `--dry-run` | no | Print what would be added, and write nothing |

What each one writes is in [Connecting-Agents](Connecting-Agents#what-enable-writes). In short: `claude-code` adds six hooks to `.claude/settings.local.json` and keeps the rest of the file. It writes no MCP entry. Before it rewrites a file, it copies the original to the user's cache directory, and prints the path. A file that is not plain JSON is refused and left as it is. If the cairnbook plugin is enabled in Claude Code settings, `claude-code` names the file that enables it, adds no hooks, writes nothing and exits 0. Any other agent name is a usage error, exit 2.

Which settings file counts for the plugin: enable reads the project's `.claude/settings.local.json`, then its `.claude/settings.json`, then the user's `~/.claude/settings.json`. The narrowest of those files that holds a `cairnbook@<marketplace>` key with a true or false value in `enabledPlugins` decides. So a `false` in the local file overrides a `true` in the user's file, and the other files are not read for that key.

`enable` warns when `cairnbook` is not on the PATH of its own shell, because the hooks run `cairnbook` by name.

### `status`

```bash
cairnbook status
```

Prints the project, the server and the active task, or `task none active`. It takes no arguments. With no project it exits 1 and says how to set one.

### `task`

```bash
cairnbook task current [--agent <role>] [--json]
cairnbook task get <id> [--section brief|steps|events|close] [--limit <n>] [--cursor <c>] [--step <n> | --step-id <id>] [--json]
cairnbook task list [--status <s>]... [--limit <n>] [--cursor <c>] [--json]
cairnbook task start --title <t> --goal <g> [--context <c>] [--constraints <c>] [--priority <p>] [--queue] [--json-input] [--agent <a>] [--json]
cairnbook task update <id> [--status active|blocked|abandoned] [--reason <r>] [--priority <p>] [--owner <o>] [--next-action <n>] [--blockers <b>] [--title <t>] [--goal <g>] [--context <c>] [--constraints <c>] [--json-input] [--agent <a>] [--json]
cairnbook task close <id> --outcome done|failed [--summary <s>] [--no-lessons-reason <r>] [--json-input] [--agent <a>] [--json]
```

| Subcommand | What it does | Flags |
|---|---|---|
| `current` | The active task, its steps, recent events and directives | `--agent` (default `CAIRNBOOK_AGENT`), `--json` |
| `get` | One task in full, or one section of it | `--section` (`brief`, `steps`, `events` or `close`; empty for all), `--limit` (events only: 20 by default, 100 at most), `--cursor` (events only), `--step` (events only, by number), `--step-id` (events only, by id), `--json` |
| `list` | Recent tasks, most recently updated first | `--status` (repeat for more: `open`, `active`, `blocked`, `done`, `failed`, `abandoned`; empty lists all), `--limit` (20 by default, 100 at most), `--cursor`, `--json` |
| `start` | Start a task. It is active unless `--queue` is given | `--title` and `--goal` (required), `--context`, `--constraints`, `--priority` (`low`, `normal`, `high` or `urgent`; `normal` by default), `--queue`, `--json-input`, `--agent`, `--json` |
| `update` | Change a task. Only the flags given change | `--status` (`active`, `blocked` or `abandoned`), `--reason` (required for `blocked` and `abandoned`; optional when moving from `blocked` to `active`, where it goes into the `unblocked` event), `--priority`, `--owner`, `--next-action`, `--blockers`, the brief flags `--title`, `--goal`, `--context` and `--constraints` (only before any step starts), `--json-input`, `--agent`, `--json` |
| `close` | Close a task as `done` or `failed` | `--outcome` (required), `--summary`, `--no-lessons-reason`, `--json-input`, `--agent`, `--json` |

Notes:

- `task start --json-input` reads `criteria`, `key_files` and `steps` from standard input, as one JSON object.
- `task update --json-input` reads `criteria` and `key_files`. A list given replaces the whole list.
- `task close --json-input` reads `criteria`, `lessons`, `mistakes` and `deliverables`. A close needs what the project's close policy asks for: a summary, lessons or a `--no-lessons-reason`, and mistakes, which may be `[]`. A refused close exits 5 and names what is missing.
- `task update --status` cannot set `done` or `failed`. A task closes with `task close`.
- `task get <id>` with no id is a usage error: `name one task id`.

Example:

```bash
cairnbook task start --title "Add the export flag" --goal "The export command takes a format flag." --agent main --json
```

**You should see** one line of JSON, `{"id":"task-YYYYMMDD-NN","status":"active"}`.

### `step`

```bash
cairnbook step add <task-id> --title <t> [--after <n> | --after-id <id>] [--assignee <a>] [--agent <a>] [--json]
cairnbook step update <task-id> <number> --action start|finish|fail|skip [--summary <s>] [--assignee <a>] [--agent <a>] [--json]
cairnbook step update <task-id> --step-id <id> --action start|finish|fail|skip [--summary <s>] [--assignee <a>] [--agent <a>] [--json]
cairnbook step plan <task-id> --json-input [--agent <a>] [--json]
```

| Subcommand | What it does | Flags |
|---|---|---|
| `add` | Insert a step | `--title` (required), `--after` (a step number; `0` puts it first), `--after-id`, `--assignee`, `--agent`, `--json`. Left out, it goes last |
| `update` | Start, finish, fail or skip a step | `--action` (required: `start`, `finish`, `fail` or `skip`), `--summary` (needed for `finish`, `fail` and `skip`), `--step-id`, `--assignee`, `--agent`, `--json` |
| `plan` | Replace the task's pending steps | `--json-input` (required), `--agent`, `--json` |

Notes:

- `step update` takes the step by its number, as a positional argument, or by `--step-id`. Give one or the other. The number is positional, so `step update --help` lists the flags only. The usage line is in the error message, and in this table.
- `step plan --json-input` reads `{"steps":[{"title":"...","agent":"..."}]}` from standard input. `agent` is optional.

Example:

```bash
cairnbook step update task-20261106-01 1 --action finish --summary "The flag is added" --agent hicks
```

### `event`

```bash
cairnbook event log <task-id> --kind note|blocked|unblocked|handoff|decision|review|custom --text <t> [--step <n> | --step-id <id>] [--data <json>] [--agent <a>] [--json]
```

| Flag | Required | Meaning |
|---|---|---|
| `--kind` | yes | `note`, `blocked`, `unblocked`, `handoff`, `decision`, `review` or `custom`. The server writes the others itself |
| `--text` | yes | What happened. `-` reads standard input |
| `--step`, `--step-id` | no | The step the event is about. Left out, it is about the task |
| `--data` | for `review` | A JSON object. A review needs `verdict` (`approved` or `not-approved`), `critical` and `warnings`. `-` reads standard input |
| `--agent`, `--json` | no | As for the other write verbs |

### `learning`

```bash
cairnbook learning add --kind finding|pattern|agent-note --title <t> --body <b> [--target <t>] [--rationale <r>] [--example <e>] [--category <c>] [--task-id <id>] [--agent <a>] [--json]
cairnbook learning list [--status <s>]... [--kind <k>]... [--target <t>] [--task-id <id>] [--category <c>] [--deferred true|false] [--limit <n>] [--cursor <c>] [--json]
cairnbook learning recommend --id <n> --verdict accept|reject|defer|supersede --reason <r>|- [--superseded-by <n>] [--cite-directive <code>]... [--cite-learning <n>]... [--cite-task <id>]... [--agent <a>] [--json]
```

| Subcommand | What it does | Flags |
|---|---|---|
| `add` | Propose a learning. It is stored as `proposed` | `--kind` (required), `--title` and `--body` (required), `--target`, `--rationale`, `--example`, `--category` (lowercase words joined by hyphens, such as `ui-tables`), `--task-id`, `--agent`, `--json` |
| `list` | The learnings of this project, each with its newest suggested decision | `--status` (repeat: `proposed`, `accepted`, `rejected`, `applied`, `retired` or `superseded`), `--kind` (repeat: `finding`, `pattern` or `agent-note`), `--target`, `--task-id`, `--category`, `--deferred` (`true`: only those the operator deferred, until their day; `false`: leave them out), `--limit` (20 by default, 100 at most), `--cursor`, `--json` |
| `recommend` | Suggest a decision on a proposed learning. The status does not change | `--id` and `--verdict` (required), `--reason` (required; `-` reads it from stdin), `--superseded-by` (required for `supersede`, only with it), `--cite-directive`, `--cite-learning` and `--cite-task` (repeat), `--agent`, `--json` |

`learning list` lists one project. It has no `--all-projects` flag, by decision D31. The MCP tool `learning_list` does take `all_projects`.

Accepting, rejecting, deferring or superseding a learning is an operator decision, and is made in the web UI. The CLI cannot do it; `learning recommend` only suggests one, and the web UI's decide form starts on the newest suggestion.

### `directive`

```bash
cairnbook directive list [--agent <role>] [--json]
cairnbook directive propose --scope global|project|agent [--role <r>] --title <t> --rule <r> [--applies-when <w>] [--rationale <r>] [--reviewer-check <c>] [--example <e>] [--evidence-learning <n>]... [--evidence-task <id>]... [--agent <a>] [--json]
cairnbook directive proposals [--status proposed|ratified|declined]... [--limit <n>] [--cursor <c>] [--json]
```

`directive list` lists the directives that apply to this project, ranked agent, project, global, at most 12. It does not read `CAIRNBOOK_AGENT`. Without `--agent` it lists every role's agent-scoped directives. Directives are ratified in the web UI, not here.

`directive propose` drafts a directive from its evidence, the learnings and tasks it comes from, for the operator to ratify or decline in the web UI (MCP `directive_propose`). `--role` is for `--scope agent` only. Give at least one `--evidence-learning` or `--evidence-task`. The text form prints the proposal with its length against the budget of 800 characters. A proposal over the budget is kept.

`directive proposals` lists this project's directive proposals, newest first, with the directive each became or the note it was declined with (MCP `directive_proposal_list`).

### `recall`

```bash
cairnbook recall --goal <text> [--agent <role>] [--limit <n>] [--json]
```

| Flag | Required | Meaning |
|---|---|---|
| `--goal` | yes | What the task is for, in a sentence. `-` reads standard input |
| `--agent` | no | The caller's role. It names the agent-scoped directives. Left out, `CAIRNBOOK_AGENT` is used |
| `--limit` | no | Items per list: 5 by default, 100 at most |
| `--json` | no | One line of JSON |

Prints the directives that apply, the lessons and mistakes from past tasks, and similar tasks. A goal with no word that can match gives directives only.

### `search`

```bash
cairnbook search --query <text> [--kind <k>]... [--all-projects] [--limit <n>] [--cursor <c>] [--json]
```

| Flag | Meaning |
|---|---|
| `--query` | Required. The text to find: plain words, which no operator reads as syntax. `-` reads standard input |
| `--kind` | Repeat for more: `task`, `event`, `learning`, `directive`, `note`, `lesson` or `mistake`. Left out searches all of them |
| `--all-projects` | Search every project, not only this one |
| `--limit` | Hits per page: 10 by default, 100 at most |
| `--cursor` | The next value from the last page |
| `--json` | One line of JSON |

### `prime`

```bash
cairnbook prime [--agent <role>] [--json]
```

The session-start view, for an agent that has only a shell. It is the same content as the session-start hook. With no project it exits 3.

### `doctor`

```bash
cairnbook doctor [--agent claude-code|opencode|pi]
```

Checks the binary, the project file, the server and the connection, and changes no project data. It prints one line for each check:

| Line | What it checks |
|---|---|
| `binary` | The running binary and its version |
| `project` | The project file, or `CAIRNBOOK_PROJECT` |
| `server` | The server URL |
| `key` | The key, from `CAIRNBOOK_API_KEY` or `client.env` |
| `reach` | Whether the server answers as a Cairnbook server and accepts the key. This call sends no project. It sets the key's last-used time, at most once a minute |

With `--agent claude-code`, it also lists the Cairnbook hooks in the Claude Code settings files, and runs each hook once against the server. The first read of a project the server has not seen creates the project's row, as the hooks do. When the cairnbook plugin is enabled in one of them, a hook that no settings file holds is checked in the plugin's installed `hooks/hooks.json`, found through Claude Code's `~/.claude/plugins/installed_plugins.json` (or under `CLAUDE_CODE_PLUGIN_CACHE_DIR`). It is ok when that file carries the hook, and a warning when it does not, or when the file cannot be read, as with a plugin loaded by `--plugin-dir`, which is not recorded there. When the plugin is enabled and a cairnbook hook is also in one of the settings files, the `plugin` line warns that each hook would run twice, and names each file that holds one: the project's files and the user's `~/.claude/settings.json`. Remove those entries. With `--agent opencode` or `--agent pi`, it reports whether the registration and the instructions that `enable` writes are in place. Both of those are EXPERIMENTAL.

Exit 0 when no line fails, 1 when one does. [Checks](Checks) explains the operator check, `scripts/smoke-check.sh`, which runs `doctor` too.

### `serve`

```bash
cairnbook serve --db <file> [--addr <host:port>] [--tls-cert <pem> --tls-key <pem>] [--behind-proxy] [--backup-dir <folder>] [--backup-max-age <time>] [--disk-min-free <size>] [--secret-key-file <file>]
```

| Flag | Default | Meaning |
|---|---|---|
| `--db <file>` | none, required | The SQLite file. It is created when it does not exist |
| `--addr <host:port>` | `127.0.0.1:8788` | The address to listen on. Loopback by default |
| `--tls-cert <pem>` | none | The certificate file. Give it with `--tls-key` |
| `--tls-key <pem>` | none | The private key file. Give it with `--tls-cert` |
| `--behind-proxy` | off | A proxy in front terminates TLS, so a non-loopback address needs no certificate files |
| `--backup-dir <folder>` | none | The folder that holds the backup copies. The server reads it to find the newest `cairnbook-<UTC stamp>.db`, and never writes to it. With it, `/readyz` and the dashboard warn when that copy is too old or missing. Without it, the backup is not monitored |
| `--backup-max-age <time>` | `36h` | How old the newest copy may be before the backup check fails, such as `36h` or `48h`. It must be positive. Used only with `--backup-dir` |
| `--disk-min-free <size>` | `1GiB` | The free space on the database's disk under which the disk check fails, such as `1GiB` or `512MiB`. `0` turns the check off (it then shows `not_configured`). Free space is read on Linux, macOS, FreeBSD and OpenBSD; elsewhere the check is `unknown` and never fails |
| `--secret-key-file <file>` | none | The file that holds the key an add-on's provider API key is encrypted with: 64 hex characters (`openssl rand -hex 32`), mode `0600` or `0400`, owned by the service user. The server **refuses to start** when group or others can read it or it does not hold a key. A file that does not exist is not fatal: the server starts, logs a warning, and an add-on that holds a provider key stays off. Without the flag it uses the systemd credential `cairnbook-secret-key` in `$CREDENTIALS_DIRECTORY` when there is one; with neither, no provider key can be stored. [Deploy, Provider key](https://github.com/djm56/cairnbook/blob/main/docs/DEPLOY.md#provider-key) |

The server refuses a non-loopback address unless it has TLS files or `--behind-proxy`, and unless it has at least one active key. A loopback server with no key starts, and refuses every call with 401 until a key exists. The server runs the migrations on start. `GET /healthz` says the process is alive; `GET /readyz` says it is ready, and needs no key ([Operations](Operations#health-checks)). [Install-Server](Install-Server) gives the steps, and [Upgrade](Upgrade) gives the schema rules.

It has no configuration file: the flags are the settings. It logs one `listening` line at start, with `tls=`, `behind_proxy=`, `active_keys=` and `backup_dir=`. It stops on Ctrl-C or a signal, and exits 0 then.

### `key`

```bash
cairnbook key add --db <file> --name <name> --scope agent|operator|viewer [--owner <username>]
cairnbook key list --db <file>
cairnbook key revoke --db <file> --name <name>
```

| Subcommand | What it does |
|---|---|
| `add` | Makes a key and prints it once, on stdout. Creates the database if it does not exist, at mode 0600. With `--owner` the key belongs to that user, and its scope must be one the owner's role allows. Once any user exists, `--owner` is required |
| `list` | Lists the keys: name, scope, owner, created, last used and revoked, in UTC. It needs the database to exist |
| `revoke` | Ends a key at its next call. A revoked name is never reused |

Notes:

- The key is shown once. The database keeps only its SHA-256 hash. If stdout cannot take the key, the key is revoked, and the command exits 1.
- `key add` creates the database when it is absent and says so on stderr. A refusal only the database can judge, such as an unknown `--owner` or a scope the owner's role does not allow, can leave that new, empty database file behind. The message names the file. It holds no key and no user, and can be removed if the database was not wanted.
- Key names and user names compare without regard to case, so `Alpha` and `alpha` clash, and a key and a user that differ only in case clash. `key revoke` takes the stored name exactly.
- `key list` and `key revoke`, like `key add`, open the database with the migrator. On a database from an older build, they upgrade it. See [Upgrade](Upgrade).
- The key's scope decides the role: `agent` for the MCP tools and the verbs, `operator` for decisions and ratification, and `viewer` for read-only access. [Operations](Operations) has the table.

### `user`

```bash
cairnbook user add <username> --db <file> (--admin | --role admin|operator|viewer) (--password-stdin | --generate)
cairnbook user list --db <file>
cairnbook user unlock <username> --db <file>
cairnbook user reset-password <username> --db <file>
```

| Subcommand | What it does |
|---|---|
| `add` | Makes a user. Give exactly one of `--password-stdin` (reads one line piped in on standard input; a terminal is refused, so a password is never shown as it is typed) and `--generate` (makes a one-time password, which the first sign-in must change). `--admin` makes an admin, who takes every key that has no owner. Creates the database if it does not exist |
| `list` | Lists the users: name, role, enabled or disabled, the end of a timed lock, held or not, and whether a password change is forced. It never shows a hash. It needs the database to exist |
| `unlock` | Clears the timed lock. It does not lift a hold |
| `reset-password` | Makes a new one-time password, prints it once, ends the user's sessions, and lifts a hold and every lockout counter |

Notes:

- These run on the server host against the server's database and are not reachable over the network. Each writes its audit event with the actor `server`.
- A password is never a flag or an argument. The only password any of them prints is a one-time one, once, on stdout, with a warning on stderr. An empty line on standard input is refused, and never turned into a generated password.
- A user made here signs in on the web UI with the username and password (M6.6 phase C). A user made with `--generate` must set a new password at the first sign-in. Key sign-in still works beside it, until M8.
- `user add` checks the name, the password and the role before it opens the database, so a bad one creates no file.
- No error repeats an argument. Exit codes: 0 done, 1 refused, 2 usage.

### `backup`

```bash
cairnbook backup --db <file> <out>
```

Writes a consistent copy of the server's database to `<out>`, a new file at mode 0600. It works while the server runs. It refuses a file that already exists, and never writes over one. It needs a filesystem with hard links, and says so when it does not have one. It opens the database without migrating it, so the copy keeps its schema. A killed backup can leave a hidden `.cairnbook-backup-*` folder beside `<out>`, which you remove by hand.

[Operations](Operations) covers the schedule and the checks.

### `backup prune`

```bash
cairnbook backup prune [--apply] [--keep-daily N] [--keep-weekly N] [--keep-monthly N] <dir>
```

Applies a keep policy to the backup copies in `<dir>`. Without `--apply` it is a dry run: it lists each copy as `KEEP` or `DELETE` with the reason and deletes nothing.

- **Which files.** Only regular files named `cairnbook-YYYYMMDDTHHMMSSZ.db`. The time is read from the name. Links, folders, `pre-upgrade-*` copies, `-wal` and `-shm` files and any other name are never touched.
- **Policy.** The newest copy of each of the `--keep-daily` (default 7) latest UTC days, `--keep-weekly` (4) latest ISO weeks and `--keep-monthly` (6) latest months that have copies, and always the newest copy. All three at 0 is refused.
- **Checks first.** The newest copy must open and pass `PRAGMA integrity_check`, or nothing is deleted. `<dir>` must be owned by you and not writable by group or others.
- Exit codes: 0 done, 1 refused or a delete failed, 2 usage.

`cairnbook backup --db <file> prune` still writes a backup to a file named `prune`: the sub-command is the first word only.

### `db status`

```bash
cairnbook db status --db <file>
```

Reports on the server's database and writes nothing to it, so it is safe to run while `cairnbook serve` runs. Run it as the user that owns the file, for example `sudo -u cairnbook cairnbook db status --db /var/lib/cairnbook/cairnbook.db`. It prints plain text, no JSON:

- **The file.** Its path and size, the size of its `-wal` (or `none`), the page size, the page count, the free pages, and the schema version.
- **Every table.** The row count and the oldest row: the earliest value of the table's creation-time column (`created_at`, `occurred_at`, `opened_at` and so on). A table with no such column shows `—`. FTS5 virtual tables, their shadow tables and `sqlite_` tables are left out, and the last line of the output names them.
- **How it reads.** With a `-wal` or `-shm` beside the file, it reads through the WAL, so commits the server has not yet checkpointed are counted. With neither, it reads the file alone and creates nothing. With both, it creates nothing and leaves the `.db` and `-wal` as they were (the `-shm` holds the readers' marks and may change). If only one of the two is there, as a crashed server can leave it, SQLite creates the missing one and leaves it behind; the `.db` is unchanged. It never checkpoints, vacuums or changes the file. If a `-wal` or `-shm` appears during a file-alone read, or the file is replaced or looks written during it (a different size, modification time or, on Unix, change time), it prints nothing about the tables, exits 1 and asks you to run it again, also when the read itself failed. That check cannot see a write in the same tick of the file system's clock as the one before it (a few milliseconds, or a second on some file systems).
- **Refusals.** The common ones: a symbolic link at `--db` (point it at the database file itself), on Unix a file with more than one hard link (refused at every name, the server's own included, since the count belongs to the file: keep the path the server is started with, its `--db`, and remove the other names, never the server's own path; `find <folder> -samefile <db>` lists the names in a folder), a missing file, a file that is not a Cairnbook database, a schema newer than this build, and a file the running user does not own (run it as the service user, not as root). Any other failure to open or read the file (a malformed database, an I/O error, a busy lock) also exits 1, as does a report that cannot be written to the output, which may then be cut short.
- Exit codes: 0 done, 1 refused or failed, 2 usage (no `--db`, an unknown sub-command, or an extra argument).

[Operations](Operations) shows when to run it.

### `restore`

```bash
cairnbook restore --db <file> <backup>
```

Replaces the database at `<file>` with the backup, after you confirm.

- **Interactive only.** Standard input must be a terminal. A pipe or a script is refused, and nothing changes.
- **Confirmation.** You type the database path. There is no flag to skip it.
- **Checks first.** The backup is opened and checked for its schema version and integrity. A backup from a newer build is refused.
- **Nothing is deleted.** The database's `-wal` is folded in, the database is moved to `<file>.pre-restore-<UTC time>`, and a `-shm` is moved beside it. Every move is printed.
- **Stop the server first.** The restore checks for a running server when it can read the database. It cannot always do so, so stop `cairnbook serve` yourself.
- **Stray files refuse.** A `-wal` or `-shm` beside a path with no database refuses the restore, and nothing changes.

[Upgrade](Upgrade) has the rollback that uses it. [DEPLOY.md, Restore](https://github.com/djm56/cairnbook/blob/main/docs/DEPLOY.md#restore) has the full steps.
