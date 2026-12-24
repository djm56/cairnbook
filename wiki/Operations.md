# Operations

_Status as of 2026-11-06: M5 (Plugin) is current. M4's exit check passed by operator ruling; sections 4 and 5 of the [hand-check guide](https://github.com/djm56/cairnbook/blob/main/docs/M4-HAND-CHECK.md) are not run. Checked against the code at 8b651da._

This page is for whoever runs a server: keys and roles, backup, restore, logs, certificates and the common tasks. The steps for setting a server up are in [Install-Server](Install-Server). The upgrade and its rollback are in [Upgrade](Upgrade).

The commands below run on the server as root, unless they say `sudo -u cairnbook`. On a local install, use your own paths and drop the `sudo -u cairnbook`.

## Keys and roles

Every call to the server carries a key. The key's scope decides its role. The role comes from the key, never from the request.

| Scope | Role | What it can do | What it cannot do |
|---|---|---|---|
| `agent` | agent | The 18 MCP tools, and the CLI's verbs. Writes are made with it | The operator decisions, and the web UI's dashboard and browse pages. Those are refused with `operator_only` |
| `operator` | operator | Everything an agent can do. The operator decisions in the web UI: accept, reject or supersede a learning; ratify, retire or reaffirm a directive; change a project's settings | Nothing is refused to it |
| `viewer` | viewer | The seven read tools (`task_current`, `task_get`, `task_list`, `learning_list`, `directive_list`, `recall`, `search`), and every page of the web UI, including proposed learnings | Every write. A write is refused with `read_only`: as a tool error, or as exit 1 in the CLI |

Some facts about keys:

- **The format** is `cairnbook_` followed by 43 characters of base64url. The server makes it from 32 random bytes. A key issued before the rename starts with `cairn_` instead, and is still accepted.
- **Only the hash is stored.** The database keeps the SHA-256 of the key. `key add` prints the key once, and it cannot be shown again. A lost key is replaced, not recovered.
- **Names are never reused.** A revoked name stays taken.
- **Last used** is when the key last made an accepted call or signed in to the web UI. The server writes it at most once a minute for each key, whichever of those uses it, so the time shown can be behind the real last use by up to about 2 minutes.
- **A key has one scope.** For a person who both decides and runs an agent, make two keys.

### Make, list and revoke

```bash
sudo -u cairnbook /usr/local/bin/cairnbook key add --db /var/lib/cairnbook/cairnbook.db --name <name> --scope agent
sudo -u cairnbook /usr/local/bin/cairnbook key list --db /var/lib/cairnbook/cairnbook.db
sudo -u cairnbook /usr/local/bin/cairnbook key revoke --db /var/lib/cairnbook/cairnbook.db --name <name>
```

**You should see** `key list` as a table: `NAME`, `SCOPE`, `CREATED`, `LAST USED` and `REVOKED`, in UTC. A key that has been used shows its last-used time. A revoked key shows the time in the last column.

`key add` writes the key on stdout, and a line on stderr saying it is shown once. Give the key to its client at once. [Install-Local](Install-Local) shows how a client stores it.

### Common key tasks

- **A new client.** Make an agent key with the client's name, and store the key on the client.
- **A new reader, such as a teammate.** Make a viewer key. It can sign in to the web UI and read every page, and it cannot change anything.
- **A rotation.** Make the new key first, switch the client to it, check that the client works, and only then revoke the old one.
- **A lost or leaked key.** Revoke it. It stops at its next call. Make a replacement for the client.
- **Do not revoke the last key of a server that listens beyond loopback.** The server refuses to start with no active key, and `Restart=on-failure` keeps retrying. Make a replacement first.

### The web UI and its sessions

The web UI is at `/ui/` on the server's address, or the proxy's address for setup (b).

- **Sign-in** takes a username and password, made with `cairnbook user add` (a user made with `--generate` must set a new password at the first sign-in). The page also keeps the key form, on its own route, for a transition until M8: it takes an operator key or a viewer key, pasted once, and an agent key is refused with its own message. Both forms share one per-address rate limit.
- **The account page** at `/ui/account` lets a signed-in user change their own password (the current one is needed, and the change ends their other sessions) and make, list and revoke their own keys. A new key is shown once. A key's scope must be one the user's role allows. A key session cannot change a password or make a key.
- **A session** lasts at most 12 hours from sign-in, and ends after 2 hours without a request. Sign out with `/ui/signout`.
- **The cookie** is `cairnbook_ui`. Over TLS, or with `--behind-proxy`, it is `__Secure-cairnbook_ui`, which a browser keeps only for an `https` page.
- **Sign-in rate limit.** The server limits sign-in attempts per address, on both forms, and locks an account after repeated failures. Behind a proxy it needs `--behind-proxy`, and the proxy must set `X-Forwarded-For`. [DEPLOY.md](https://github.com/djm56/cairnbook/blob/main/docs/DEPLOY.md) has the detail.

The decisions are made in the UI, not in the CLI or through MCP:

| Decision | Where |
|---|---|
| Accept, reject or supersede a proposed learning | `/ui/learnings`, or the project's learnings page |
| Ratify a learning into a directive | `/ui/directives/new` |
| Retire a directive | `/ui/directives`, on the directive |
| Reaffirm a directive's review date | `/ui/directives`, on the directive |
| Change a project's close policy or parallel-task setting | `/ui/projects/<project>/settings` |

Finding things and getting help:

- **Search** in the nav, `/ui/search`, finds words in every task, event, learning, directive, note, lesson and mistake across projects. Tick kinds to narrow it.
- **Every page ends with a help panel.** A word with a dotted line shows a short definition when you point at it or move to it with Tab.
- **Keys:** Ctrl K (⌘ K on a Mac) opens a search box from any page; `?` opens the page's help at the side, and Esc closes it. They come from the UI's one script, `/ui/static/app.js`. With JavaScript off, every page and form still works: use Search in the nav and the help panel at the foot of the page.
- **On a phone** the nav becomes a top bar, and the long tables become rows with their labels.

## Backup

`cairnbook backup` makes a consistent copy of the database while the server runs. Each copy is new, at mode 0600, and never overwrites a file.

```bash
sudo -u cairnbook /usr/local/bin/cairnbook backup --db /var/lib/cairnbook/cairnbook.db "/var/backups/cairnbook/cairnbook-$(date -u +%Y%m%dT%H%M%SZ).db"
```

Before the first backup, make the folder, owned by the service user:

```bash
install -d -m 0700 -o cairnbook -g cairnbook /var/backups/cairnbook
```

What `backup` does, and what you must check:

- It copies with `VACUUM INTO` into a folder of its own beside the output, then gives the copy the output's name with a hard link. So the filesystem must support hard links. On one that does not, it fails and says so.
- It refuses an existing name, even one that points nowhere, and writes nothing through it.
- It does not migrate the database, so the copy keeps its schema.
- A killed backup can leave a hidden `.cairnbook-backup-*` folder beside the output, with a partial copy. Check it, then remove it by hand. `backup` does not remove it on the next run.
- **Only `cairnbook backup prune` deletes old copies**, and you schedule it (below). `pre-upgrade-*` copies are never pruned: remove them by hand.
- **Check that a copy restores.** Restore one to a scratch path on another host, not over the live database. A backup you have never restored is not yet a backup.

[DEPLOY.md, Backup](https://github.com/djm56/cairnbook/blob/main/docs/DEPLOY.md#backup) has the cron line and the cautions about the backup folder. Keep the folder owned by `cairnbook` and not writable by other users.

### Pruning old copies

`cairnbook backup prune <dir>` applies a keep policy to the copies in the folder. **Run the dry run by hand first and read it.** It deletes nothing without `--apply`:

```bash
sudo -u cairnbook /usr/local/bin/cairnbook backup prune /var/backups/cairnbook
```

Then add this line to `/etc/cron.d/cairnbook-backup`, after the backup line, to prune at 02:45:

```cron
45 2 * * * cairnbook /usr/local/bin/cairnbook backup prune --apply /var/backups/cairnbook
```

- It keeps the newest copy of each of the 7 latest days, 4 latest weeks and 6 latest months that have copies, and always the newest copy. `--keep-daily`, `--keep-weekly` and `--keep-monthly` change the counts; all three at 0 is refused.
- It touches only regular files named `cairnbook-YYYYMMDDTHHMMSSZ.db`, and reads the time from the name. Links, folders, `-wal` and `-shm` files and every other name are left alone.
- It first checks that the newest copy opens and passes an integrity check. If not, it deletes nothing and exits 1. It also refuses a folder you do not own or that others can write to.

[DEPLOY.md, Pruning old copies](https://github.com/djm56/cairnbook/blob/main/docs/DEPLOY.md#pruning-old-copies) has the full rules.

## Database status

`cairnbook db status` shows how big the database is and what is in it, and never changes the database file. Run it as the service user, while the server runs or stopped:

```bash
sudo -u cairnbook /usr/local/bin/cairnbook db status --db /var/lib/cairnbook/cairnbook.db
```

It prints the file size, the `-wal` size, the page and free-page counts, the schema version, and for each table its row count and oldest row (`—` where a table has no creation time). Use it to see which table is growing, and before and after you clear something out. Do not run it as root: it refuses a database file the running user does not own, so it cannot leave a root-owned file beside the live database. Point `--db` at the database file itself: a symbolic link is refused, and so is a file with more than one hard link, at every name: keep the path the server is started with (its `--db`), remove the other names, and never remove the server's own path. It creates no file beside the database, with two exceptions that leave the `.db` unchanged: if only one of `-wal` and `-shm` is there, as a crashed server can leave it, the missing one is created and left behind, and with the server running the `-shm` (the readers' marks) may change. If a server starts or something writes the file while it runs against a stopped server, it prints nothing about the tables and exits 1: run it again. [CLI reference](CLI-Reference#db-status) has the details.

## Redacting a secret

If a key or a password ends up in a task, a note or an event, an admin can replace it with `[redacted]`. There is no CLI command: it is the **Redact** page under Admin (`/ui/admin/redact`), for an admin signed in with a password (a key of any scope is refused).

1. Type the text and press **Find** (at least 4 characters, matched exactly, capital letters counting). It lists each place that holds the text, with a few words around it. The text goes in the body of a POST, never in an address, and the page is not kept by the browser.
2. Tick the places and press **Redact the ticked fields**. The text becomes `[redacted]` in each; a learning's decision note becomes `[redacted]` whole. Rows and ids stay, and the audit trail gets one row for each field changed, naming the table, row and column and never the text. One apply takes at most 100 rows of the searched tables and stops after about 3 seconds; if the page says some places were not reached, press the button again.
3. Read the answer. If it says the database was in use, press **Empty the log again** when the server is quiet: until the write-ahead log is emptied it may still hold the old text.

A field where the text runs across a quote or a bracket is refused with its place named, and the page shows the search again with your boxes as they were and that field unticked: press the button again for the rest, and redact a shorter piece of the text for the refused one. Text in an event's data is replaced inside the JSON, and the value is written out again (keys sorted, spaces dropped, a number that holds the text becomes the string `[redacted]`); an object that names a key twice keeps both keys, in order. The text may be several lines: its breaks are matched as CRLF, as LF or as a lone CR, whichever the stored value holds, but a stored value that mixes styles inside the one secret is not matched (search for a part on one line), and a text of any length can be refused with "the marker would leave it in place", when the end of `[redacted]` plus the text that follows it in the value would make the text again (redact a shorter part). A secret made only of quotes, colons and brackets cannot be redacted here: edit the database directly with the server stopped, after a backup. The review summary of a task review is covered (the operator decided so on 2026-12-24).

**Old backups still hold the text.** The `pre-upgrade-*` copies, any backup made before the redact, and the `compact-<stamp>.db` copy of [the compaction](https://github.com/djm56/cairnbook/blob/main/docs/DEPLOY.md#compacting-a-database-that-was-in-use-before-the-upgrade) all hold it. Do not delete them yet: until a clean backup made after the redact has been checked, sent off-site and restored in a drill, they may be your only copies. The "Old backups and redaction" bullet under [Off-site copy and restore drill](#off-site-copy-and-restore-drill) (in full, [DEPLOY.md, Old backups and redaction](https://github.com/djm56/cairnbook/blob/main/docs/DEPLOY.md#old-backups-and-redaction)) says when, and in what order, to delete them. A database that was in use before the upgrade to this version also needs one compaction (a backup, restored as the live file) before the file itself is clean: [DEPLOY.md, Redacting a secret](https://github.com/djm56/cairnbook/blob/main/docs/DEPLOY.md#redacting-a-secret) has the steps and the free space they need.

## Archiving a project

Admin, then **Projects** (`/ui/admin/projects`), lists every project with an **Archive** button (tick the box beside it) or, for an archived one, **Unarchive**. An archived project leaves the project menu, the Projects page and the project list of the API; nothing of it is deleted. Archive is a view filter, not a lock (the operator's decision of 2026-12-24): agents can still write to it, and the Search page (`/ui/search`) still finds its tasks, though the Tasks page's title-and-goal filter does not. Its tasks are left out of the task lists that span projects by default (the Tasks page with no project filter, and the dashboard's running list and its running and blocked counts); a task list filtered to the project still shows them. The project's own pages say "This project is archived", and the project filter of the task list keeps it selected, labelled "(archived)", when you arrive from a link; it is not an option in the filter's menu. Each archive and unarchive is in the audit trail.

## Restore

`cairnbook restore` replaces the database, and never deletes anything. The steps are in [Upgrade](Upgrade), where it is the rollback, and in full in [DEPLOY.md, Restore](https://github.com/djm56/cairnbook/blob/main/docs/DEPLOY.md#restore). The points that matter most:

1. **Stop the server first.** `systemctl stop cairnbook`. The restore can check for a running server only in some cases.
2. **Run it from an interactive shell** as the `cairnbook` user. Standard input must be a terminal, and you type the database path to confirm.
3. **The old database is kept** at `/var/lib/cairnbook/cairnbook.db.pre-restore-<UTC time>`. Keep it until the restored server checks out, then delete it yourself.
4. **A stray `-wal` or `-shm`** beside a path with no database refuses the restore. Move those files out by hand, then run it again.
5. **An interrupted restore** leaves the server refusing to start, rather than creating an empty database over it. The restore names the files to put back. The steps are in the README, under "If a restore fails".

## Off-site copy and restore drill

The backups sit on the server, so a lost disk takes them with the database. Send an encrypted copy elsewhere, and prove that a copy restores. [DEPLOY.md](https://github.com/djm56/cairnbook/blob/main/docs/DEPLOY.md) has the steps; in short:

- **Off-site copy** ([DEPLOY.md, Off-site copy](https://github.com/djm56/cairnbook/blob/main/docs/DEPLOY.md#off-site-copy)). Encrypt the newest `cairnbook-*.db` with `age` to a public key, and send it with `rclone` (or any tool) after the 02:45 prune, for example at 03:15. The private key is made on your machine and kept off the server, in a password manager. The server holds the remote's credentials, so limit them at the provider, or the copy does not survive a break-in. A key that only cannot delete is not enough on S3 (it can still overwrite: add versioning with version deletes denied, or object lock). On either backend the key must also be denied every right to change the bucket's protection: on S3, versioning, object lock, retention, legal holds, governance bypass, lifecycle rules and the bucket policy; on B2, `writeBuckets`, the retention and legal-hold capabilities and `bypassGovernance`. A B2 key without `deleteFiles` is otherwise add-only. Keep the daily copies 35 days and the first-of-the-month copies about 13 months. `backup prune` does not touch the off-site side. Check each week that the newest remote copy is from last night and a little larger than the backup.
- **Restore drill** ([DEPLOY.md, Restore drill](https://github.com/djm56/cairnbook/blob/main/docs/DEPLOY.md#restore-drill)). Once a month, on a scratch machine and never the live server: fetch the newest copy, decrypt it, run `cairnbook restore --db <scratch path> <backup>`, compare `cairnbook db status` with the live server (the tables the server only adds to, such as `tasks`, `events` and `learnings`, are at or just below; `ui_sessions`, `steps` and the task criteria, files, lessons and mistakes can differ either way), start `serve` on `127.0.0.1` and check `/healthz`, delete the copy, and record the date. The copy carries the live user accounts and keys, so the scratch server must never be reachable from outside.
- **Old backups and redaction** ([DEPLOY.md, Old backups and redaction](https://github.com/djm56/cairnbook/blob/main/docs/DEPLOY.md#old-backups-and-redaction)). A redact does not reach backups made before it: local, pre-upgrade, compaction (`compact-<stamp>.db`), export and off-site copies from before it still hold the text. A backup made after it is not clean on that account alone: the old text can stay in the search index's hidden tables, which `backup` copies as ordinary data (DESIGN §10.2). `backup` is `VACUUM INTO`: it reads one consistent snapshot, so the committed content of the `-wal` is in the copy, but the `-wal` file itself is not copied, and neither are free pages. Until a server has the file cleanup of M6.7 item 3 (`cairnbook db status` prints a schema version of 13 or later), a post-redact backup may still hold the text, so retire no older copy on its strength. With it, take a new backup after the redact, check it with a byte search (which does not see the search index, so it never replaces the server having the cleanup), send it off-site and run the restore drill on that copy, then delete the copies older than it, local and off-site, or keep them encrypted and name the risk.

## Logs

```bash
sudo journalctl -u cairnbook -n 20
sudo journalctl -u cairnbook -f
```

`journalctl` needs root, or membership of the `systemd-journal` group. Log lines are text, with UTC times. The lines you will look for:

| Line | Meaning |
|---|---|
| `msg=listening addr=... tls=... behind_proxy=... active_keys=N backup_dir=...` | The server started. `backup_dir` is the `--backup-dir` value, empty when the backup is not watched. `active_keys` counts the keys active at start. A key added later is not in it. `cairnbook key list` shows the keys as they are now |
| `no active API key: every call will be refused with 401 until a key exists` | A loopback server started with no key |
| `msg=stopped` | The server stopped cleanly |

The server logs the method, the route and the cause of each internal failure. It never logs a header, a body or a key. A proxy's access log should not log the `Authorization` header either: [DEPLOY.md](https://github.com/djm56/cairnbook/blob/main/docs/DEPLOY.md) gives the proxy configurations.

## Certificates (setup a)

The server reads its certificate once, at start. When the certificate renews, restart the service so the new one is served:

```bash
sudo systemctl restart cairnbook
```

[DEPLOY.md, Setup (a)](https://github.com/djm56/cairnbook/blob/main/docs/DEPLOY.md#setup-a-tls-by-files) has a `certbot` deploy hook that copies the new pair and restarts the service. A restart drops calls in flight for a moment. Clients retry.

A proxy in front (setup b) handles its own certificate. The server does not need a restart for that.

## Health checks

- **`/healthz`** answers `GET` with `{"status":"ok"}`, and needs no key. It shows no version. Use `cairnbook version` on the server for that.
- **`/readyz`** answers `GET`, needs no key, and says whether the server can do its job. It checks the database (a short read), the newest backup (when `--backup-dir` is set) and the free disk space (below `--disk-min-free`, 1 GiB by default). It answers 200 `{"status":"ready"}`, or 503 `{"status":"not_ready"}`, and nothing else: the body names no check and holds no path, size, time or version. A check is `ok`, `fail`, `not_configured` (no backup folder given) or `unknown` (free space not read on this system); only `fail` makes it 503. The state of each check is on the dashboard and Admin > System, not in the answer. The result is held for 30 seconds. Point Uptime Kuma at it, and keep a monitor on `/healthz` too. [DEPLOY.md, Readiness and warnings](https://github.com/djm56/cairnbook/blob/main/docs/DEPLOY.md#readiness-and-warnings) has the flags, the unit line, the folder permissions and the proxy note.
- **The dashboard and Admin > System.** Every signed-in user sees a warning on the dashboard for each failed check: the last good backup too old or missing, disk space low, or the database unreadable. An admin also sees the reason, and **Admin > System** shows the version, the backend (`sqlite`), the sizes of the database and its `-wal`, the last backup and its age, the free disk space and each check with its reason. It is read-only.
- **`cairnbook key list`** shows which keys have been used, and when.
- **The operator check**, `scripts/smoke-check.sh`, runs the client-side checks against the server. [Checks](Checks) explains each line.

## Common tasks

| Task | How |
|---|---|
| Start, stop or look at the service | `sudo systemctl start cairnbook`, `sudo systemctl stop cairnbook`, `sudo systemctl status cairnbook` |
| Read the last log lines | `sudo journalctl -u cairnbook -n 20` |
| See the keys and when they were last used | `sudo -u cairnbook /usr/local/bin/cairnbook key list --db /var/lib/cairnbook/cairnbook.db` |
| Make a key for a client | `key add`, above |
| Revoke a key | `key revoke`, above |
| Back up now | `backup`, above |
| Restore a backup | [Upgrade](Upgrade) for the rollback, and [DEPLOY.md, Restore](https://github.com/djm56/cairnbook/blob/main/docs/DEPLOY.md#restore) |
| Upgrade the binary | [Upgrade](Upgrade) |
| Pick up a renewed certificate | `sudo systemctl restart cairnbook` |
| Clear out old backups | By hand, after you have checked the newest one restores. Nothing does it for you |

## Local install

On a developer machine, the same commands work with your paths. There is no service manager and no `cairnbook` user: stop the server with Ctrl-C in its terminal, and start it again with the same `--db`. The database for a local server is a file in a folder you choose, and it is not in any project folder.
