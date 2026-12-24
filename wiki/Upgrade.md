# Upgrade

_Status as of 2026-11-27: M5 (Plugin) is current; the tool is renamed to Cairnbook (D38). M4's exit check passed by operator ruling; sections 4 and 5 of the [hand-check guide](https://github.com/djm56/cairnbook/blob/main/docs/M4-HAND-CHECK.md) are not run. The status above is unchanged, as the plan requires until a milestone's exit check passes. On 2026-12-22 this page was checked against the code at two commits. Everything that describes migration 0012 or Accounts was checked at 81258eb: the section [Upgrading to Accounts](#upgrading-to-accounts-migration-0012) (migration 0012, M6.6 phase E), the migration list in step 6, the paragraph on the commands that migrate under step 6, and the paragraph on migration 0012 in "Can a newer schema run on an older binary?". The rest, including the sections after "Upgrading to Accounts", was checked at f43ee09, which has the rename and the old-prefix key fallback (keys that start `cairn_`) but not migration 0012._

This page upgrades a server that is already running, and a local install. The database schema is the part that needs care. A newer build changes the database when it starts, and an older build refuses to open a database that a newer one has changed. So the rollback path is the pre-upgrade backup, not the old binary alone.

Upgrade the server before its clients. [DESIGN.md §5.4](https://github.com/djm56/cairnbook/blob/main/docs/DESIGN.md#54-the-http-wire-form) gives that rule. The code does not enforce it.

## Quick version: a server under systemd

Run as root, unless a line says `sudo -u cairnbook`. The new binary is the file you downloaded, built or copied in [Install-Server](Install-Server), Part 1. Use its full path. The example below uses `/home/you/cairnbook-linux`, where `you` is your SSH user. A release downloaded with option A is at `/home/you/cairnbook-<version>/cairnbook-<version>-linux-<arch>/cairnbook`.

```bash
STAMP=$(date -u +%Y%m%dT%H%M%SZ)
/usr/local/bin/cairnbook version && \
install -d -m 0700 -o cairnbook -g cairnbook /var/backups/cairnbook && \
systemctl stop cairnbook && \
cp -p /usr/local/bin/cairnbook /usr/local/bin/cairnbook.prev-$STAMP && \
sudo -u cairnbook /usr/local/bin/cairnbook backup --db /var/lib/cairnbook/cairnbook.db /var/backups/cairnbook/pre-upgrade-$STAMP.db && \
ls -l /var/backups/cairnbook/pre-upgrade-$STAMP.db && \
install -m 0755 /home/you/cairnbook-linux /usr/local/bin/cairnbook && \
systemctl start cairnbook
```

**Stop if any line fails.** From `version` to `systemctl start cairnbook` the lines are joined with `&&`, so each one runs only when the one before it succeeded. If any line prints an error, nothing after it has run, and the old binary is still installed. If the error came after the server was stopped, `systemctl start cairnbook` starts the old build again, on a database that no migration has touched. Do not run the `install` line by hand to get past a failed backup.

If `systemctl start cairnbook` fails after the install, the new binary is already in place, so do not install it again. Read the journal, then follow [step 6](#6-start-the-server) for what a failed start means, and [step 9](#9-roll-back) for the rollback.

Then verify:

```bash
/usr/local/bin/cairnbook version
journalctl -u cairnbook -n 20
curl -sS https://<host>:8788/healthz
```

**You should see** the new `cairnbook <hash>` from `version`, a `listening` line in the journal with `tls=` or `behind_proxy=` as before, and `{"status":"ok"}` from `healthz`. For setup (b), use the proxy's address in place of `https://<host>:8788`.

The first line of the block makes `/var/backups/cairnbook`, owned by `cairnbook`, mode 0700. It is the same command as [Operations, Backup](Operations#backup) and [DEPLOY.md, Backup](https://github.com/djm56/cairnbook/blob/main/docs/DEPLOY.md#backup). It runs without `sudo` because the block runs as root. Install-Server, Part 2, makes the folder on a fresh install. Running the line again does not touch the files in it.

## Detailed version

The stamp in step 1 names every file this upgrade makes. Use the same value in every later command, in the same shell.

### 1. Check the current version and set the stamp

The version is the one the binary prints. `/healthz` does not show it.

```bash
STAMP=$(date -u +%Y%m%dT%H%M%SZ)
/usr/local/bin/cairnbook version
/home/you/cairnbook-linux version
```

The first version line is what runs now. The second is the new build. A binary built with a plain `go build` prints `cairnbook dev`. The version strings are in [Binaries](Binaries).

Read the release notes for the new build in the [CHANGELOG](https://github.com/djm56/cairnbook/blob/main/CHANGELOG.md) before you go on. A build can change the schema, the wire form or the commands.

### 2. Make the backup folder and stop the server

```bash
install -d -m 0700 -o cairnbook -g cairnbook /var/backups/cairnbook
systemctl stop cairnbook
```

If the first line prints an error, stop here. The server is still running and nothing has changed.

Stop first, then back up. `cairnbook backup` takes a consistent copy while the server runs, but a write made between a backup taken while the server is up and the stop would be missing from a rollback. A backup taken after the stop holds every write up to the upgrade.

### 3. Keep the previous binary

```bash
cp -p /usr/local/bin/cairnbook /usr/local/bin/cairnbook.prev-$STAMP
```

The name carries the stamp, so running the upgrade again does not overwrite the copy of the build you were running. Keep it under `/usr/local/bin`, not in your home directory. `make push` copies over `~/cairnbook-linux` each time it runs, so the copy in your home directory is not a safe record of the old build.

If this line prints an error, start the server again with `systemctl start cairnbook`, and go no further.

### 4. Back up the database

```bash
sudo -u cairnbook /usr/local/bin/cairnbook backup --db /var/lib/cairnbook/cairnbook.db /var/backups/cairnbook/pre-upgrade-$STAMP.db
ls -l /var/backups/cairnbook/pre-upgrade-$STAMP.db
```

**Gate.** Do not go on unless the backup line printed no error and `ls -l` lists the file. If the backup prints an error, the server is stopped and the database is unchanged. Start the server again with `systemctl start cairnbook`, which runs the old build, and fix the cause before you try again.

`backup` writes a new file at mode 0600, and refuses a name that already exists. It opens the database **without** migrating it, so the copy keeps the schema it had. Keep this file until the new server has run cleanly.

### 5. Install the new binary

Install only after the `ls -l` in step 4 has listed the backup file. The install does not change the database. The first start in step 6 is the first point at which it changes.

```bash
install -m 0755 /home/you/cairnbook-linux /usr/local/bin/cairnbook
```

For a server you built on the server itself, the file is `bin/cairnbook` in the checkout, and the command is `install -m 0755 bin/cairnbook /usr/local/bin/cairnbook`. On a server that received its binary with `make push`, the file is `/home/you/cairnbook-linux`, not `bin/cairnbook`. Use the file you copied.

### 6. Start the server

```bash
systemctl start cairnbook
journalctl -u cairnbook -n 20
```

**The schema changes here.** On start, the server opens the database and applies each migration above the database's current version, in order, each in its own transaction. This build has migrations 0001 to 0012: the schema, indexes and guards, the events project guard, API keys, the directive `review_by` date (with its 90-day backfill), the web UI tables and reads, learning review, directive proposals, learning decisions, token usage, and accounts (migration 0012, which is one-way; see [Upgrading to Accounts](#upgrading-to-accounts-migration-0012)). A database that is already at 12 is opened without a change.

If a migration fails, the migrations before it stay applied, because each one has its own transaction. The server does not start, and the journal names the error. Do not run the new binary further. Roll back, as step 9 shows.

**Key and user commands also migrate.** These commands open the database with the same migrator as `cairnbook serve`: `cairnbook key add`, `key list` and `key revoke`, and `cairnbook user add`, `user list`, `user unlock` and `user reset-password`. Running any of them with a new build against an old database applies the migrations above its version, migration 0012 included, even when the command only reads (`key list`, `user list`). Only `cairnbook backup` opens a database without migrating it, and it refuses a database that a newer build changed. `cairnbook restore` checks the backup it restores without migrating it, but then migrates the copy it places up to the schema of the binary that runs it, so run a rollback restore with the old binary (step 9). Run the commands that migrate with the new binary only when you are ready to upgrade.

### 7. Verify

```bash
/usr/local/bin/cairnbook version
systemctl status cairnbook
journalctl -u cairnbook -n 20
curl -sS https://<host>:8788/healthz
```

Then, from a client that has a key, run `cairnbook doctor`, and [Checks](Checks)' operator check against the server:

```bash
CAIRNBOOK_API_KEY="$(sed -n 's/^CAIRNBOOK_API_KEY=//p' ~/.config/cairnbook/client.env)" \
  <path to the clone>/scripts/smoke-check.sh --server https://<host>:8788
```

**You should see** `active (running)` from `status`, the `listening` line from the journal, `{"status":"ok"}` from `healthz`, and seven `PASS` lines from the check. If `doctor` shows `reach` as `fail`, see [Troubleshooting](Troubleshooting).

Keep `cairnbook.prev-<UTC time>` and the pre-upgrade backup until the new server has run cleanly for as long as you need. `<UTC time>` is the stamp from step 1.

### 8. Upgrade the clients

Each client with a local binary upgrades its own copy. See [Upgrading a local install](#upgrading-a-local-install). A client holds no database, so nothing migrates on a client.

### 9. Roll back

Rolling back needs both the old binary and the pre-upgrade backup. The old binary cannot read the new schema, so it cannot run on the upgraded database. Use the stamp from step 1. If you no longer have it, `ls /usr/local/bin/cairnbook.prev-* /var/backups/cairnbook/pre-upgrade-*` lists the names.

```bash
systemctl stop cairnbook
install -m 0755 /usr/local/bin/cairnbook.prev-<UTC time> /usr/local/bin/cairnbook
```

Then run the restore on its own, and type the database path at its prompt. Paste nothing under the prompt: the restore reads the next line you send as the answer.

```bash
sudo -u cairnbook /usr/local/bin/cairnbook restore --db /var/lib/cairnbook/cairnbook.db /var/backups/cairnbook/pre-upgrade-<UTC time>.db
```

When it has printed what it moved, start the server and read the journal:

```bash
systemctl start cairnbook
journalctl -u cairnbook -n 20
```

`restore` must run from an interactive shell, as the `cairnbook` user, because it asks you to type the database path. A script or a pipe is refused. It stops with `stdin is not a terminal` and changes nothing.

`restore` moves the upgraded database aside to `/var/lib/cairnbook/cairnbook.db.pre-restore-<UTC time>`. It never deletes anything. Anything written after the upgrade is in that file, not in the restored one. Keep it until you have checked the restored server, and delete it yourself.

[DEPLOY.md, Restore](https://github.com/djm56/cairnbook/blob/main/docs/DEPLOY.md#restore) gives the full rules, including what to do when a restore stops partway.

**Run the restore with the old binary, after you put it back.** The order of the lines above is the point. `restore` opens the copy it has placed with the binary that runs it, and that opening migrates the copy up to that binary's schema. So the new binary's `restore` of a pre-upgrade backup places the old database and then upgrades it again. If you swap the order, restoring first and putting the old binary back afterwards, you get an upgraded database, and the old server refuses to start with `database is at schema version N, newer than this build (M)` (the journal line starts `cairnbook serve: open the database: store: migrate <path>: `).

That is recoverable, and the backup file is not changed by it. On a real server the old binary has been started and has failed, and `Restart=on-failure` in the service file makes systemd start it again and again. So stop it first: `systemctl stop cairnbook`. Put the old binary back, if it is not back already, and run the `restore` line again with it. Then `systemctl start cairnbook`, and check with `journalctl -u cairnbook -n 20`. The upgraded database is moved aside as the first restore moved the one before it, the backup is placed again, and the old binary opens it. Wait a few seconds between the two restores: the moved-aside file's name carries the time to the second, and a second restore in the same second stops with `the name ... is taken`, changing nothing.

## Upgrading to Accounts (migration 0012)

_Checked against the code at 81258eb. Run by hand on 2026-12-22 in a throwaway folder on a Mac, with a build of 951ec73 (the last commit before migration 0012) as the old binary, and the build at 81258eb as the new one: `key add` and `key list`, `serve` on 127.0.0.1, a key sign-in by `curl`, `backup`, the upgrade by the new binary, `user add --admin` (with `--password-stdin` and with `--generate`), `key add` with and without `--owner`, `curl` checks of the upgraded server, the old binary's refusal of the upgraded file, its `restore` of the backup and the old server serving it, and the wrong-order restore and its recovery. **Not run:** anything as root or under `sudo` on a server (so the `sudo -u cairnbook` lines, with the real paths under `/var/lib` and `/usr/local/bin`, are checked against the code, not run as written), `systemctl` and `journalctl`, `ssh` and `scp`, any browser step (steps 4 and 5), and step 7 of the check guide, the run on a copy of a real pre-Accounts backup._

This section is for a server that runs a build from before migration 0012 (M6.6, Accounts): users with passwords, an admin role, and keys that each have an owner. The steps above do the upgrade itself. This section adds what is particular to this one, and the order to do it in:

1. **Back up.** Steps 1 to 4 above stop the server, keep the old binary and take the backup. The stamp from step 1 names both files. Write it down somewhere that is not the shell: a shell variable is lost when the shell is. If you lose it, `ls /var/backups/cairnbook/pre-upgrade-*` lists the backups (the stamp is the part of the name between `pre-upgrade-` and `.db`), and `ls /usr/local/bin/cairnbook.prev-*` lists the kept binaries by the same stamp.
2. **Upgrade.** Steps 5 and 6 above install the new binary and start the server. Migration 0012 runs at that first start. It is one-way, so the backup is the way back.
3. **Make the first admin.** Run this on the server, as the service user. The server can keep running:

   ```bash
   sudo -u cairnbook /usr/local/bin/cairnbook user add <name> --db /var/lib/cairnbook/cairnbook.db --admin --generate
   ```

   `<name>` is 3 to 32 letters, digits, dots, hyphens or underscores. The command prints a one-time password on standard output, once, and says on standard error `cairnbook user add: the admin now owns N key(s) that had no owner`. Keep that password until step 4. `--password-stdin` takes a password piped in instead (at least 12 characters, not the username); a terminal is refused.
4. **Sign in.** Open `/ui/signin` on the server (`https://<host>:8788/ui/signin`, or the proxy's address), and sign in with the name and the one-time password. If you used `--generate`, the password is a one-time one, and the page asks for a new password before anything else: at least 12 characters, and not your username. A password given with `--password-stdin` is not one-time: that admin has no forced change and goes straight to the dashboard.
5. **Review the keys.** Open Admin, then Keys (`/ui/admin/keys`). Every key is listed with its owner, and after step 3 each belongs to the admin you made. Revoke those that are no longer used. To give a key to someone else, make them a user (Admin, Users), then use Move on the key. A move does not change the key's value, and the page says so: revoke the key and make a new one to cut the old holder off.

**What happens at the upgrade**

- **Every web session ends.** The session table is replaced. Each person signs in again, with a key (the key form stays on the sign-in page until M8) or, once a user exists, with a password.
- **Every key keeps working.** The migration changes no key, so an agent key in a `client.env` file works before and after, and so do operator and viewer keys. No key has an owner at first.
- **The first `user add --admin` takes every key with no owner**, revoked keys included, in the same transaction that makes the admin. The line it prints names the count. A later `user add --admin` finds none to take.
- **`key add` and owners.** Until a user exists, `cairnbook key add` works with no `--owner`. Once any user exists it is refused without one: `cairnbook key add: a key needs an owner once a user exists: name the owner`. Give `--owner <username>`; the scope must be one the owner's role allows (an admin or an operator: agent, operator or viewer; a viewer: viewer only). So make no user on a server that still mints ownerless keys unless you mean to.
- **`cairnbook key list` shows an Owner column**, with `-` for a key that has none.
- **An agent key cannot sign in to the web.** The sign-in page's key form refuses it, as before.

**Try it first.** Copy the backup to another path, and run the new binary's `cairnbook key list --db <copy>` on the copy. Any key or user command migrates the database it opens, so the copy is upgraded and the live file is not touched. Check every key is there. Do not point this at the live file. [M66-ACCOUNTS-CHECK.md](https://github.com/djm56/cairnbook/blob/main/docs/M66-ACCOUNTS-CHECK.md) is the operator's check of the whole upgrade, the rollback and the Accounts pages, on a throwaway server on a Mac.

**Roll back** with step 9, and read the paragraph there that says the old binary runs the restore. [DEPLOY.md, Upgrade](https://github.com/djm56/cairnbook/blob/main/docs/DEPLOY.md#upgrade) has the same steps in its Accounts upgrade note; the two change together.

## Upgrading to Redact and project archive (migrations 0013 and 0014)

Both migrations run at the first start and are **one-way**: the older binary refuses the database, and the search index is written in a format that SQLite older than 3.42 cannot read. Use the backup steps above first.

- **Rollback** is a restore of the pre-upgrade backup (step 9), which brings back every secret redacted since. Redact again after a second upgrade.
- **Migration 0013 rebuilds the search index.** On a test database it took 211 ms for 44,000 rows in a 35 MB file and 675 ms for a 111 MB file, and wrote a `-wal` of about a tenth of the file (6.1 MB for 61.7 MB), which the server empties at the end of the start. Keep free disk space of at least the size of the database: a full disk makes the migration roll back and the server not start.
- **Migration 0014** adds one column to `projects` and rewrites nothing.
- **Before the first redact on an existing database**, run the compaction in [DEPLOY.md, Redacting a secret](https://github.com/djm56/cairnbook/blob/main/docs/DEPLOY.md#compacting-a-database-that-was-in-use-before-the-upgrade) (stop the server, a backup, a restore of it, start). Without it, free pages from before the upgrade can still hold the old text. [DEPLOY.md, Upgrade](https://github.com/djm56/cairnbook/blob/main/docs/DEPLOY.md#upgrade) has the same note; the two change together.

## Can a newer schema run on an older binary?

**No.** The older build refuses. Its migrator reads the schema version, and when the database is newer than the build it stops with `database is at schema version N, newer than this build (M)`. That check runs on every command that opens the database. It was tested on a copy of a database at version 8, with a build at 7: `cairnbook key list` and `cairnbook key add` both refused, with exit code 1.

`cairnbook backup` and `cairnbook restore` refuse the same database with a slightly different line: `store: <path> is at schema version N, newer than this build (M)`. After an upgrade, take backups with the new binary. The old one cannot take a copy of a newer database.

A backup from a newer build is refused by `restore` too, because `restore` checks the schema version before it moves anything.

So the old binary is never enough on its own. Put it back together with the backup taken before the upgrade, which has the old schema.

**Migration 0012 (Accounts, M6.6 phase B).** It adds the users, account-events and user-session tables and gives every key an owner column. It is one-way, so take the backup first. The steps, in order, and what the upgrade does to sessions and keys, are in [Upgrading to Accounts](#upgrading-to-accounts-migration-0012). [DEPLOY.md, Upgrade](https://github.com/djm56/cairnbook/blob/main/docs/DEPLOY.md#upgrade) has the note too.

## Upgrading a local install

A local install has no server and no database, so there is no migration to think about.

```bash
STAMP=$(date -u +%Y%m%dT%H%M%SZ)
cd cairnbook
git pull
make build
if [ -f ~/.local/bin/cairnbook ]; then cp -p ~/.local/bin/cairnbook ~/.local/bin/cairnbook.prev-$STAMP; fi
mkdir -p ~/.local/bin
install -m 0755 bin/cairnbook ~/.local/bin/cairnbook
cairnbook version
cd ~/my-project   # your project folder, the one with .cairnbook.toml
cairnbook doctor
```

The `cp` line keeps the old binary when there is one. On a first install there is no `~/.local/bin/cairnbook` to keep, so the guard skips the copy.

**You should see** the new hash from `cairnbook version`, and `doctor` with `ok` on each line. Run `doctor` from the project folder, the one that holds `.cairnbook.toml`.

If you also run `cairnbook serve` on this machine, stop it first, back up its database, then start the new build on the same `--db`. The steps are those of the server upgrade above, with your own paths. Back up with `cairnbook backup --db <file> <out>`, and keep the old binary as `cairnbook.prev-<UTC time>` beside the new one.

## From Cairn to Cairnbook

On 2026-11-27 the tool was renamed from Cairn to Cairnbook (decision D38). The old settings and files are still read when the new ones are missing, so an install made under the old name keeps working once you install the new binary. The rows marked No below need action; move to the new names when you can.

| Old | New | Still read? |
|---|---|---|
| `cairn` (the binary) | `cairnbook` | No: install the new binary under its new name |
| `CAIRN_SERVER`, `CAIRN_API_KEY`, `CAIRN_PROJECT`, `CAIRN_AGENT` | `CAIRNBOOK_SERVER`, `CAIRNBOOK_API_KEY`, `CAIRNBOOK_PROJECT`, `CAIRNBOOK_AGENT` | Yes, when the new one is unset or empty |
| `.cairn.toml` | `.cairnbook.toml` | Yes. In each folder the new name is read first, and the nearest folder wins: a `.cairn.toml` in a nearer folder beats a `.cairnbook.toml` further up |
| `~/.config/cairn/client.env`, with a `CAIRN_API_KEY=` line | `~/.config/cairnbook/client.env`, with a `CAIRNBOOK_API_KEY=` line | Yes. The old path is read only when the new file does not exist. Inside a file, a `CAIRNBOOK_API_KEY` line wins over a `CAIRN_API_KEY` line |
| An API key with the prefix `cairn_` | An API key with the prefix `cairnbook_` | Yes: a key issued under the old name keeps working, and new keys start with `cairnbook_` |
| `X-Cairn-*` request headers | `X-Cairnbook-*` | Yes, by the server. An old header is read only when no `X-Cairnbook-*` header of that kind is present, even an empty one |
| MCP server `cairn` (tools `mcp__cairn__*`) | `cairnbook` (tools `mcp__cairnbook__*`) | No: re-register it (below) |
| Plugin `cairn@cairn-memory` | `cairnbook@cairnbook` | No: reinstall it (below) |
| UI cookie `cairn_ui` | `cairnbook_ui` | No: sign in to the web UI again |

**On each machine:**

```bash
cd cairnbook
git pull
make build
install -m 0755 bin/cairnbook ~/.local/bin/cairnbook
mkdir -p -m 700 ~/.config/cairnbook
[ -f ~/.config/cairn/client.env ] && [ ! -f ~/.config/cairnbook/client.env ] && (umask 077 && sed 's/^\(export \)\{0,1\}CAIRN_API_KEY=/CAIRNBOOK_API_KEY=/' ~/.config/cairn/client.env > ~/.config/cairnbook/client.env)
```

Then rename any `CAIRN_*` variables in your shell profile to `CAIRNBOOK_*`. When `cairnbook doctor` passes from a project, check the new key file before you remove anything:

```bash
ls -l ~/.config/cairnbook/client.env
```

**You should see** `-rw-------` on that line. If the file is missing, or the mode is anything else, keep the old key file and check the new one first. Otherwise remove the old binary (`~/.local/bin/cairn`) and the old key file.

**In each project:**

```bash
git mv .cairn.toml .cairnbook.toml
cairnbook enable --agent claude-code
cairnbook doctor --agent claude-code
```

`enable` renames the hooks an older `cairn enable` wrote (`cairn hook ...` becomes `cairnbook hook ...`) in place. For OpenCode and pi it removes the old `cairn` MCP entry only when that entry runs `cairn mcp`, leaves any other server named `cairn` as it is, and registers `cairnbook`. An entry is removed only when its program's base name is exactly `cairn` (a path such as `/opt/bin/cairn` counts; `cairn.exe` and other names do not, so they are left and reported); delete the old `.cairn/` folder, and for pi the old `<!-- cairn:begin` block in `AGENTS.md`, by hand. If you added the server with `claude mcp add`, remove the old entry with `claude mcp remove cairn` and add it again as `cairnbook`. Allow-lists that name `mcp__cairn__*` tools need the new prefix.

**The Claude Code plugin:** uninstall `cairn@cairn-memory`, then install `cairnbook@cairnbook` as [Install-Plugin](Install-Plugin) shows. `enable` and `doctor` warn while the old plugin is still enabled.

**A server:** upgrade the server before its clients, as the top of this page says. A server on this build reads either header, so once it is upgraded the clients can move to the new names in any order. Until then, an older server does not read the `X-Cairnbook-*` headers that a client under the new name sends, so the server comes first.

The systemd unit in `docs/deploy` now runs `/usr/local/bin/cairnbook` as the user `cairnbook` on `/var/lib/cairnbook/cairnbook.db`. An existing server can keep its old unit and paths: install the new binary, point the unit's `ExecStart` at it, and leave `--db` as it is. To move to the new paths, stop the server, take a backup, move the state directory and the database file to their new names, update the unit, and start it again, as in the steps above.

A server still set up under the old names needs a backup before you swap the binary. Run these with the old names: the user `cairn`, the unit `cairn`, and the paths it was set up with. They mirror steps 2 and 4 above:

```bash
STAMP=$(date -u +%Y%m%dT%H%M%SZ)
install -d -m 0700 -o cairn -g cairn /var/backups/cairn && \
systemctl stop cairn && \
sudo -u cairn /usr/local/bin/cairn backup --db /var/lib/cairn/cairn.db /var/backups/cairn/pre-upgrade-$STAMP.db && \
ls -l /var/backups/cairn/pre-upgrade-$STAMP.db
```

**Stop if any line fails.** From `install` to `ls -l` the lines are joined with `&&`, so each one runs only when the one before it succeeded. Install the new binary only after `ls -l` lists the backup file. If any line prints an error, nothing after it has run; if the error came after `systemctl stop cairn`, the server is still stopped, so start the old build again with `systemctl start cairn` and fix the cause first.

## Versions of this page

This page describes two points in the code. Everything that describes migration 0012 or Accounts was checked at 81258eb: the section [Upgrading to Accounts](#upgrading-to-accounts-migration-0012), the migration list in step 6, the paragraph on the commands that migrate under step 6, and the paragraph on migration 0012 under "Can a newer schema run on an older binary?". The rest of the page was checked at f43ee09, which has the rename and the old-prefix key fallback (keys that start `cairn_`) but not migration 0012; its other migrations, commands and refusals are the ones in that build. The two status lines say the same thing. When a newer build changes them, this page changes with the code, in the same pull request.
