# Quick install: a central Cairnbook server for testing (macOS)

_Status as of 2026-11-11, checked against main at time of writing. Not run end to end when this was written._

This is the fast path, for copying and pasting. Use it only on a Mac with no Cairnbook install. If `~/.config/cairnbook/client.env` or `~/cairnbook-data/cairnbook.db` already exists, use [QUICK-UPDATE.md](QUICK-UPDATE.md) instead.

Replace these placeholders before you paste: `<repo>` is your cairnbook checkout, `<project>` is the project folder, and `<name>` is the project name (lowercase letters, digits and single hyphens, at most 64 characters).

The wiki is the full reference and owns the procedure: [Install-Local](../wiki/Install-Local.md), [Install-Server](../wiki/Install-Server.md) (Linux systemd, TLS and proxies), [Quick-Start](../wiki/Quick-Start.md), [Connecting-Agents](../wiki/Connecting-Agents.md) and [Checks](../wiki/Checks.md). To update later, see [QUICK-UPDATE.md](QUICK-UPDATE.md).

The repo ships no launchd unit and no release binaries. You build `cairnbook` from source and run `cairnbook serve` by hand, in a terminal. Go 1.26 is required (`go.mod` declares `go 1.26.0` and `toolchain go1.26.10`). Use two terminals: one runs the server, the other runs everything else.

## 1. Build and install

Clone the repo first if you have no checkout. Then, in `<repo>`:

```bash
cd <repo>
git switch main && git pull --ff-only
make build && bin/cairnbook version
```

Expect `cairnbook` followed by a short commit hash. If the hash ends in `-dirty`, stop: the checkout has local changes, so deal with them before you go on. Build with `make build`, not `go build`, which prints `cairnbook dev`.

```bash
mkdir -p ~/.local/bin && install -m 0755 bin/cairnbook ~/.local/bin/cairnbook
command -v cairnbook
```

`command -v cairnbook` prints a path. If it prints nothing, add `~/.local/bin` to your PATH.

## 2. Keys and the client file

Run the two key lines first. Each key prints once: copy the laptop key. The operator line is optional, and its key prints once too: copy it as well, since it is the key you sign in to the web UI with. If either `key add` fails, stop. A name is never reused, so a second run with `laptop` fails too.

```bash
mkdir -p ~/cairnbook-data
cairnbook key add --db ~/cairnbook-data/cairnbook.db --name laptop --scope agent
cairnbook key add --db ~/cairnbook-data/cairnbook.db --name ops --scope operator
```

Then store the key. Paste this block on its own, not together with the lines above or below it: `read -rs` takes the next line you type or paste as the key. At the prompt, paste the laptop key.

```bash
mkdir -p -m 700 ~/.config/cairnbook && chmod 700 ~/.config/cairnbook
printf 'API key: ' >&2; read -rs K; echo >&2
[ -n "$K" ] && (umask 077 && set -C && printf 'CAIRNBOOK_API_KEY=%s\n' "$K" > ~/.config/cairnbook/client.env) || echo 'STOP: client.env not written' >&2; unset K
ls -l ~/.config/cairnbook/client.env
```

The write refuses to overwrite an existing file and refuses an empty paste, and then prints `STOP: client.env not written`. If it prints `cannot overwrite existing file` (bash) or `file exists` (zsh), stop. A `client.env` already holds a working key, and pasting over it would replace that key. If the paste was empty, nothing is written: run the block again and paste. The `ls` line should show `-rw-------`.

The key stays in `client.env`. Do not put it in `.cairnbook.toml` or in an MCP entry.

## 3. Start the server

In the second terminal, run the server and leave it running. Ctrl-C in that terminal stops it.

```bash
cairnbook serve --db ~/cairnbook-data/cairnbook.db
```

It listens on 127.0.0.1:8788 by default. Back in the first terminal, check it. Expect `{"status":"ok"}`.

```bash
curl -sS http://127.0.0.1:8788/healthz
```

Web UI: open `http://127.0.0.1:8788/ui/signin` and sign in with the operator key. An agent key is refused there.

## 4. Point a project at it

```bash
cd <project>
cairnbook init --project <name> --server http://127.0.0.1:8788
cairnbook doctor
```

`cairnbook doctor` prints five lines. Each should say ok.

## 5. Connect Claude Code

From the project folder. The first line only prints what it would change; the second writes `.claude/settings.local.json`.

```bash
cairnbook enable --agent claude-code --dry-run && cairnbook enable --agent claude-code
claude mcp add cairnbook -- "$(command -v cairnbook)" mcp
cairnbook doctor --agent claude-code
```

`claude mcp add` without `--scope` adds the entry for this project only (local scope). For every project, use user scope instead: see [Connecting-Agents](../wiki/Connecting-Agents.md). The syntax comes from `claude mcp add --help`; this line was not run end to end.

Restart Claude Code in the project folder.

## 6. Operator check

From the project folder, with the server running:

```bash
CAIRNBOOK_API_KEY="$(sed -n 's/^CAIRNBOOK_API_KEY=//p' ~/.config/cairnbook/client.env)" <repo>/scripts/smoke-check.sh --server http://127.0.0.1:8788
```

Expect seven `PASS` lines and `smoke-check: 7 passed, 0 failed, 0 skipped`. The doctor line needs a project folder. [Checks](../wiki/Checks.md) says what each line proves.
