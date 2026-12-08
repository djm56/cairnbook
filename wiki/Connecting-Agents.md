# Connecting agents

_Status as of 2026-11-24: M5 (Plugin) is current. The Claude Code plugin is merged to `main` (PR #229, 2026-11-21); [Install-Plugin](Install-Plugin) covers it. As of 2026-11-06, M4's exit check passed by operator ruling; sections 4 and 5 of the [hand-check guide](https://github.com/djm56/cairnbook/blob/main/docs/M4-HAND-CHECK.md) are not run. #206 closed with PR #229 on 2026-11-21. Checked against the code at 8b651da. The Claude Code commands were checked against the `claude` CLI, version 2.1.311, and not run end to end._

An agent reaches Cairnbook in one of two ways. Clients that speak MCP connect to `cairnbook mcp`, which talks to the server. Agents with only a shell use the `cairnbook` command-line verbs. Each client below says which it uses.

| Client | Status | Reaches Cairnbook through | Hooks |
|---|---|---|---|
| Claude Code | Supported. The plugin is the recommended route, and it is on `main`. The route without it is below | `cairnbook mcp`, from the plugin, or registered by hand | Yes, three: from the plugin, or installed by `cairnbook enable` |
| opencode | EXPERIMENTAL. No real run has confirmed it | `cairnbook mcp`, registered by `cairnbook enable` | No |
| pi | EXPERIMENTAL. No real run has confirmed it | `cairnbook mcp`, registered by `cairnbook enable` | No |
| Any agent with a shell | Supported | The CLI verbs, [CLI-Reference](CLI-Reference) | Not applicable |

## Before you connect any client

- **A server** that the client machine can reach, and a **project** with a `.cairnbook.toml` that names it. [Install-Local](Install-Local) covers both.
- **One agent key for each client.** Make it on the server with `cairnbook key add --scope agent`, and give it to the client. Do not share one key between clients: revoking it stops all of them at once. [Operations](Operations) covers keys.
- **`cairnbook` on the PATH** of the client's shell and of the client itself. The hooks and the MCP entry both run `cairnbook` by name, unless you give the full path.
- **The key on the client,** in `~/.config/cairnbook/client.env`, not in the MCP entry. A key written into an MCP entry or a settings file is written to disk in that file.

## Claude Code

Claude Code connects in three steps: the hooks, the MCP entry and the check. These steps are the route without the plugin. The Claude Code plugin is the recommended route (D34), and [Install-Plugin](Install-Plugin) covers it. Use one route or the other, not both.

### Step 1: the hooks

From the project folder:

```bash
cairnbook enable --agent claude-code --dry-run
cairnbook enable --agent claude-code
```

`--dry-run` prints the hooks that would be added, and writes nothing. The real run adds them to `.claude/settings.local.json` in the project, and keeps every other entry in that file. Before it rewrites a file, it copies the original to the user's cache folder and prints the path.

The hooks:

| Event | Matcher | Command | What it does in Claude Code |
|---|---|---|---|
| `SessionStart` | `startup\|resume\|clear\|compact` | `cairnbook hook session-start` | Prints the active task, its steps and its directives. After `/compact`, the output is added to the agent's context. This is what carries a task across compaction |
| `PreCompact` | none | `cairnbook hook pre-compact` | Prints the same block. The hooks reference says Claude Code uses this output as instructions for the compaction summary. That is not confirmed in a live session (issue #26). It is installed for the design (D15), and the operator decides whether to keep it |
| `Stop` | none | `cairnbook hook stop` | Prints a warning when a step of the active task is active with no summary. Otherwise it prints nothing |
| `UserPromptSubmit` | none | `cairnbook hook prompt-submit` | Adds one paragraph to every prompt: the active task and its current step, or that work starts with `recall` and `task_start`. Quiet at `track = "off"` (D41) |
| `PreToolUse` | `Write\|Edit\|MultiEdit\|NotebookEdit` | `cairnbook hook pre-tool-use` | At `track = "enforce"` only, denies the edit while no task is active, and tells Claude to start one. Otherwise it prints nothing and makes no call (D41) |
| `PostToolUse` | `mcp__(plugin_cairnbook_)?cairnbook__task_close` | `cairnbook hook post-close` | After a task closes, lists the project's proposed learnings with no suggested decision, leaving out those proposed in that task, and asks Claude to call `learning_recommend` on each one its work touched. Prints nothing when none are waiting, or when `.cairnbook.toml` sets `review = "manual"` (#312) |

A hook never blocks the session. It exits 0 even when it has nothing to say. The one block a hook can make is the `enforce` edit guard, and it too lets the edit go ahead when the server cannot be read.

Set how strongly the hooks steer Claude with `track` in `.cairnbook.toml` (D41):

```toml
track = "nudge"   # the default: a line on every prompt; nothing is blocked
# track = "enforce"   # also denies Write, Edit, MultiEdit and NotebookEdit while no task is active
# track = "off"       # the prompt and edit hooks stay quiet
```

Set when learnings are reviewed with `review` in the same file (#312):

```toml
review = "auto"     # the default: after each close, the agent is asked to suggest decisions on the waiting learnings its work touched
# review = "manual"   # no review at close; run /cairnbook:review-learnings when you want one
```

Every hook fails open: if the server is slow or down, the prompt and the edit go ahead.

### Step 2: the MCP entry

`enable` does not register the MCP server. Register it with Claude Code:

```bash
claude mcp add cairnbook -- "$(command -v cairnbook)" mcp
claude mcp list
claude mcp get cairnbook
```

This uses Claude Code's default scope, `--scope local`, as Quick-Start and the README do: the entry applies to this project, for you only. Add `--scope user` after `add` to make it available in every project. `--scope project` writes a `.mcp.json` into the project, which holds the absolute path of your binary: do not commit that file. The `--` separates the command from its options. The path is the one `command -v cairnbook` prints, which is absolute, so Claude Code does not depend on the PATH to start it.

`claude mcp add --help` in Claude Code 2.1.311 gives this syntax. The commands were not run end to end against Cairnbook when this page was written.

`cairnbook mcp` finds the server and the key the same way every other command does. It finds `.cairnbook.toml` from `CLAUDE_PROJECT_DIR` when Claude Code sets it, and from its working directory otherwise. How Claude Code sets these for an MCP server is the M5 check (see [Checks](Checks)), and this page does not claim it.

### Step 3: the check

```bash
cairnbook doctor --agent claude-code
```

This lists the hooks in the Claude Code settings files and runs each hook once against the server, so the output shows what each hook would print. The first read of a project the server has not seen creates the project's row. `doctor` warns when a hook is not installed, and tells you to run `cairnbook enable --agent claude-code`. When the cairnbook plugin is enabled in one of the Claude Code settings files it reads, a hook that is not installed there is looked up in the plugin's installed `hooks/hooks.json`: ok when that file carries it, a warning when it does not or cannot be read. A plugin loaded with `--plugin-dir` is not recorded as installed, so with it `doctor` warns that it could not read the plugin's hooks.

Restart Claude Code in the project after you change its MCP entry or its hooks.

### What is verified about `/compact`

The `SessionStart` hook carries a task across `/compact`. The M4 hand check, section 3, was run on 2026-11-06 with a task started before `/compact` and continued after it. It passed by operator ruling. In that run the hook's output asked the agent to call `task_current` for the brief, and the agent made that call, which the guide's own rule counts against the check. The operator ruled it a pass. On 2026-11-17 the operator decided that the hook text should stop asking for that call (D35, issue #206), because the block already carries the active task, its current step and its next action. That change is built and not released yet, so a binary from before it still asks for the call. The M4 rule itself is unchanged.

Sections 4 and 5 of the guide, for opencode and pi, have not been run.

## Agents with only a shell

An agent that cannot use MCP calls the CLI verbs. Set `CAIRNBOOK_AGENT` to the agent's role, so the write verbs know the caller:

```bash
export CAIRNBOOK_AGENT=main
cairnbook prime
cairnbook task start --title "Add the export flag" --goal "The export command takes a format flag." --json
cairnbook step add <task-id> --title "Write the change"
cairnbook step update <task-id> 1 --action start
cairnbook step update <task-id> 1 --action finish --summary "Written and tested"
echo '{"lessons":[],"mistakes":[]}' | cairnbook task close <task-id> --outcome done --summary "Done" --no-lessons-reason "Nothing new" --json-input
```

`<task-id>` is the `id` that `task start --json` prints. The last command reads its lessons and mistakes as one JSON object from standard input. An empty `lessons` list needs `--no-lessons-reason`, and `mistakes` may be `[]`. Which of these a close needs depends on the project's close policy: the refusal names what is missing. The verbs and their flags are in [CLI-Reference](CLI-Reference).

`cairnbook prime` prints the session-start view, the same content as the session-start hook, for an agent that will not run hooks. The M4 check passed for this path by its automated exit test: an agent with only bash completes and closes a task through the CLI.

## opencode (EXPERIMENTAL)

```bash
cairnbook enable --agent opencode --dry-run
cairnbook enable --agent opencode
cairnbook doctor --agent opencode
```

`enable --agent opencode` writes into the project:

- `opencode.json`, with the Cairnbook MCP server under `mcp`:

  ```json
  "mcp": {"cairnbook": {"type": "local", "command": ["cairnbook", "mcp"], "timeout": 30000}}
  ```

- `.cairnbook/instructions.md`, which holds the task loop for the agent, and is listed in the `instructions` of `opencode.json`.

It refuses when an `opencode.jsonc` exists. An `opencode.json` that is not plain JSON, such as one with comments, is refused as well. The instruction file is replaced when it differs from Cairnbook's text, but only when it starts with Cairnbook's marker line. A file without the marker is yours, and is left as it is.

No real OpenCode run has confirmed that OpenCode reads `.cairnbook/instructions.md` from that path. Every line `enable` prints says EXPERIMENTAL.

## pi (EXPERIMENTAL)

```bash
cairnbook enable --agent pi --dry-run
cairnbook enable --agent pi
cairnbook doctor --agent pi
```

`enable --agent pi` writes into the project:

- `.pi/mcp.json`, with the Cairnbook MCP server:

  ```json
  "mcpServers": {"cairnbook": {"command": "cairnbook", "args": ["mcp"], "exposure": "direct"}}
  ```

- A block in `AGENTS.md`, between two marker lines, with the task loop. Text outside the block is never changed. A block Cairnbook wrote earlier is updated to the current text. Any other marker text in `AGENTS.md` is refused, and you fix the markers by hand.

pi reads `.pi/mcp.json` only after the project is trusted. No real pi run has confirmed the file, the marker block or the exposure setting. Every line `enable` prints says EXPERIMENTAL.

## What `enable` writes

`cairnbook enable --agent <name>` is the one command that writes client configuration. The table gives each target.

| Agent | Writes | Does not write |
|---|---|---|
| `claude-code` | Three hooks in `.claude/settings.local.json`. From M5, not written when the cairnbook plugin is enabled in Claude Code settings (D34; that check is built and not released yet) | An MCP entry. Register it with `claude mcp add` (above) |
| `opencode` (EXPERIMENTAL) | The Cairnbook server in `opencode.json` under `mcp`, the instruction file `.cairnbook/instructions.md`, and its listing in `instructions` | The key. The key comes from the environment or `client.env` |
| `pi` (EXPERIMENTAL) | The Cairnbook server in `.pi/mcp.json`, and the task-loop block in `AGENTS.md` | The key |

Every `enable` run with `--dry-run` writes nothing and says so. Every run that changes a file copies the original first, to the user's cache folder, and prints where the copy is. Nothing removes those copies. `enable` also warns when `cairnbook` is not on the PATH of its shell.

## Keys for clients

Give each client its own agent key, made on the server:

```bash
cairnbook key add --db <file> --name <client-name> --scope agent
```

The client reads the key from `CAIRNBOOK_API_KEY` or from `~/.config/cairnbook/client.env`, as [Install-Local](Install-Local) describes. An agent key makes the 18 tools' calls and the CLI's verbs, and it cannot reach the operator routes. A viewer key can call the eight read tools and nothing else. An operator key can make every agent call, and also makes the decisions in the web UI. Use an agent key for an agent.
