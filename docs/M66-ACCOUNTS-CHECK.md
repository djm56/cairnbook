# Accounts (M6.6): the operator's check

Status as of 2026-12-22: M6.6 was closed by operator decision, and this check was not fully met. **Step 7 was not run**: the operator decided on 2026-12-22 to skip it, which reverses the "required" in this guide's text below. The page checks with JavaScript on (4.1 to 4.11, 4.13 to 4.29 and 5.3 at 320 wide; 4.12 was not run) were run by an agent QA pass with a browser, not by the operator. JavaScript off was a shortened set run by the operator. The operator reported 3.1, 3.2 (the browser sign-in was not reported), 3.4 to 3.9 and the agent-key `200` after the upgrade on a throwaway server, and did not report the `200` at 3.3, 3.10, the browser parts of 3.11 or any of 4.1 to 4.4. An agent pre-check on a throwaway database passed 3.1 to 3.11 and 6.1 to 6.10, but did not run the agent-key `200` calls at 3.3, 3.11 and 6.5, so nobody has a recorded `200` for 3.3. PLAN row E of the Accounts milestone has the full record. This is the operator's run for M6.6 Accounts, phase E: the upgrade
across migration 0012 (back up, upgrade, `cairnbook user add --admin`, sign in, review the keys), the
rollback from the backup, and the pages of phases C and D: password sign-in and the forced change,
the account page, self-service keys, the admin pages for users and keys, and the audit trail. The
automated tests pass on the pull request. `TestUpgradeAcrossAccountsKeepsKeysEndsSessionsAndRollsBack`
in [cmd/cairnbook/upgrade_test.go](../cmd/cairnbook/upgrade_test.go) runs the upgrade with a
synthetic pre-0012 database. This guide covers what that test cannot: the old binary itself, a real
rollback by the old binary, and the pages in a browser.

This guide has the same shape as [M6R1-UI-CHECK.md](M6R1-UI-CHECK.md): numbered checkboxes, exact
commands, a list of what to paste back, and cleanup. It takes about two hours. The operator runs it
and pastes the results back. In every command, `<...>` stands for your own value, typed without the
angle brackets.

## 1. Purpose and scope

**It runs on a throwaway server on your Mac, with a fresh database in a temp folder, and never on
the real server** (operator decision, 2026-12-22). The server listens on `127.0.0.1` only, on port
18788. Nothing here touches `cairnbook-test`, the central server or a real database, except in the
step 7 (required until the operator skipped it on 2026-12-22 for M6.6), which says so before it starts.

It checks three things.

- **The upgrade leg (step 3).** A database made by a build from before migration 0012 is backed up and
  opened by the current build. Every key still works, every web session has ended, and the first
  `user add --admin` gives every key an owner.
- **The rollback leg (step 6).** The old binary restores the backup and serves the old database. This
  is the part of the documented rollback that the automated test cannot run, because no old binary
  exists inside a test. It also shows the wrong order, a restore by the new binary, and how to
  recover from it.
- **The pages (steps 4 and 5).** Each page and form as a person uses it, at desktop width and at 320
  wide, with JavaScript on and then off.

CSRF and origin checks are covered by tests, so this guide does not ask you to forge a request:
`TestEveryAdminPostChecksOriginAndCSRF` in [internal/ui/admin_test.go](../internal/ui/admin_test.go),
`TestAdminFormsRefuseForeignOriginAndBadCSRFOverTheRealServer` in
[internal/server/admin_ui_test.go](../internal/server/admin_ui_test.go), and
`TestSigninPageSetsTheCSRFCookie` in
[internal/ui/signin_password_test.go](../internal/ui/signin_password_test.go).

A failure is a finding. Stop at the failing step, record what you saw, and paste it back as step 10
describes.

## 2. Set up

Two builds are needed side by side: the current build, and a pre-Accounts build. Each is made in its
own folder, so your checkout is not built over and not switched.

All the commands below run from one work folder, `/tmp/cairnbook-m66-check`. It is not under a synced
folder (iCloud Drive, Dropbox), and the system clears `/tmp` when the Mac restarts. Every command
names its paths, so a lost shell loses nothing: open a terminal, run `cd /tmp/cairnbook-m66-check`,
and go on.

- [ ] **2.1 Make the work folder**, with no access for other users:

  ```bash
  mkdir -m 700 /tmp/cairnbook-m66-check
  cd <your cairnbook checkout>
  git fetch origin
  ```

- [ ] **2.2 The pre-Accounts commit.** Migration 0012 was added by commit `a0e1c6f`. The last commit
  before it is `951ec73`, and it holds migrations 0001 to 0011 and no 0012. You can check both:

  ```bash
  git log --oneline -- internal/store/migrations/0012_accounts.sql
  git rev-parse --short a0e1c6f^
  git ls-tree --name-only 951ec73 internal/store/migrations/
  ```

  **You should see** `a0e1c6f feat(store): accounts tables, owned keys and user sessions (M6.6 B)` from
  the first line, `951ec73` from the second, and eleven files from the third, the last of them
  `0011_token_usage.sql`.

- [ ] **2.3 Build the old binary** in its own worktree, from `951ec73`:

  ```bash
  git worktree add --detach /tmp/cairnbook-m66-check/old-src 951ec73
  cd /tmp/cairnbook-m66-check/old-src
  make build
  cp bin/cairnbook /tmp/cairnbook-m66-check/cb-old
  /tmp/cairnbook-m66-check/cb-old version
  ```

  **You should see** a version that ends in `-g951ec73`, such as `cairnbook v0.5.0-rc.1-88-g951ec73`.
  Write it down.

- [ ] **2.4 Build the current binary** in its own worktree. Use `origin/main` once the pull request
  with this guide has merged. Before that, use its branch, `origin/m66-accounts-e`:

  ```bash
  cd <your cairnbook checkout>
  git worktree add --detach /tmp/cairnbook-m66-check/new-src origin/main
  cd /tmp/cairnbook-m66-check/new-src
  make build
  cp bin/cairnbook /tmp/cairnbook-m66-check/cb-new
  /tmp/cairnbook-m66-check/cb-new version
  ```

  **You should see** a version with a different hash from 2.3. Write it down. From here on the two
  binaries are `./cb-old` and `./cb-new` in the work folder, and the commands run from there:

  ```bash
  cd /tmp/cairnbook-m66-check
  ```

- [ ] **2.5 Two terminals and a private window.** Terminal 1 runs the server in the foreground, so
  Ctrl-C stops it. Terminal 2 runs the commands. Keep a second, private browser window ready for
  the checks that need two people signed in at once. In both terminals, the work folder is the
  current folder.

- [ ] **2.6 Where each tab goes.** The throwaway server is at `http://127.0.0.1:18788/ui/signin`. Use
  that name and no other, such as `localhost`, so the origin check and the cookies see one host. The
  page is plain `http`, which is right for a loopback server.

## 3. The upgrade leg (the old binary makes the data, the new one upgrades it)

The run on a real server is [wiki/Upgrade.md](../wiki/Upgrade.md), "Upgrading to Accounts". This step
is the same sequence on the throwaway.

- [ ] **3.1 Make the old database, with the old binary.** Three keys, one of each scope an old server
  has in use. Each prints its key once, on standard output, so each is kept in a file that only you
  can read:

  ```bash
  umask 077
  ./cb-old key add --db work.db --name check-operator --scope operator > check-operator.key
  ./cb-old key add --db work.db --name check-agent --scope agent > check-agent.key
  ./cb-old key add --db work.db --name check-viewer --scope viewer > check-viewer.key
  ./cb-old key list --db work.db
  ```

  **You should see** `cairnbook key add: created work.db` once, then the line "the key is shown once
  above" three times, and a list of three keys with the columns NAME, SCOPE, CREATED, LAST USED and
  REVOKED. The old build has no OWNER column.

- [ ] **3.2 Make a key session, with the old binary.** In terminal 1:

  ```bash
  ./cb-old serve --db work.db --addr 127.0.0.1:18788
  ```

  Expect a `msg=listening` line with `addr=127.0.0.1:18788` and `active_keys=3`. In the browser, open
  `http://127.0.0.1:18788/ui/signin`. The old page has one form, "Paste an operator key or a viewer
  key". In terminal 2, print the key (`cat check-operator.key`), paste it, and sign in. Expect the
  dashboard. **Leave that tab open.** It holds a session made by the old server.

- [ ] **3.3 An agent key works against the old server.** In terminal 2:

  ```bash
  curl -q -sS -o /dev/null -w '%{http_code}\n' -X POST -H 'X-Cairnbook-Project: check' -H 'X-Cairnbook-Agent: main' -H "Authorization: Bearer $(cat check-agent.key)" http://127.0.0.1:18788/v1/agent/task_current
  ```

  Expect `200`. The same call with any other key, such as `-H 'Authorization: Bearer cairnbook_nope'`,
  gives `401`.

- [ ] **3.4 Stop the old server and back up.** Press Ctrl-C in terminal 1; expect a `msg=stopped` line.
  Then, in terminal 2, with the old binary, as the real upgrade does:

  ```bash
  ./cb-old backup --db work.db pre-upgrade.db
  ls -l pre-upgrade.db
  ```

  **You should see** `backed up work.db to pre-upgrade.db`, and the file listed, mode `-rw-------`.
  This file is the rollback point. Step 6 cannot run without it. Do not go on unless it is listed.

- [ ] **3.5 Upgrade, with the new binary.** Any key command opens the database with the migrator, so
  this one upgrades it:

  ```bash
  ./cb-new key list --db work.db
  ```

  **You should see** the same three keys, now with an OWNER column that reads `-` on every row. The
  upgrade alone gives no key an owner. The old binary now refuses the file (step 6 shows this).

- [ ] **3.6 The first admin.** The name is `root`. `--generate` makes a one-time password:

  ```bash
  ./cb-new user add root --db work.db --admin --generate
  ```

  **You should see** the password on standard output, once, and on standard error
  `cairnbook user add: the admin now owns 3 key(s) that had no owner`, then a line saying the admin
  `root` was made and that the one-time password is shown once. Copy the password now. It is good for
  24 hours and one sign-in. Never paste it back.

- [ ] **3.7 Every key has an owner.**

  ```bash
  ./cb-new key list --db work.db
  ./cb-new user list --db work.db
  ```

  **You should see** `root` in the OWNER column of all three keys, and one user, `root`, role `admin`,
  state `enabled`, MUST CHANGE `yes`.

- [ ] **3.8 `key add` now needs an owner.**

  ```bash
  ./cb-new key add --db work.db --name check-extra --scope agent
  ```

  **You should see** `cairnbook key add: a key needs an owner once a user exists: name the owner`, and
  exit status 1 (`echo $?`). With `--owner root` it works, and prints a key. Revoke the extra key
  afterwards, or leave it: `./cb-new key revoke --db work.db --name check-extra`.

- [ ] **3.9 Start the current server.** In terminal 1:

  ```bash
  ./cb-new serve --db work.db --addr 127.0.0.1:18788
  ```

  Expect `msg=listening` with `active_keys=3` or `4`, and no `level=ERROR` line.

- [ ] **3.10 Every web session has ended.** Go back to the tab left open at 3.2 and reload it. Expect the
  new sign-in page, with a username and password form and a "Sign in with a key" form, and not the
  dashboard.

- [ ] **3.11 An old key still works.** Repeat the call of 3.3. Expect `200`: an agent key made before
  the upgrade, from a `client.env` file for instance, works as before. In the browser, use the
  "Sign in with a key" form with the `check-viewer.key` file's key: expect the dashboard (key sign-in
  stays until M8). Sign out. Try the agent key in the same form: expect "This is an agent key. The web
  UI signs in operator and viewer keys."

## 4. The pages, with JavaScript on

Run this at desktop width (about 1440 wide) in the normal window. Step 5 repeats it with JavaScript
off and at 320 wide. The server is the one from 3.9.

### 4a. Password sign-in and the forced change

- [ ] **4.1 Sign in as `root`** with the one-time password of 3.6. Expect the page "Change your
  password", with the note "An administrator set the password you signed in with for one sign-in.
  Choose a new password to go on.", and no "Current password" field.
- [ ] **4.2 A forced session reaches nothing else.** In the address bar, open
  `http://127.0.0.1:18788/ui/tasks`. Expect to be sent back to the change page.
- [ ] **4.3 The password rules.** Try a new password of 11 characters: refused with a message, and
  no change. Try two different entries for "New password" and "New password again": refused with
  "The new password and its confirmation are different." Then give a good one, 12 characters or
  more. Write it down for this run only. Expect to be signed in on the dashboard, with the nav
  showing Account and **Admin**, and "root (admin)" at the foot.
- [ ] **4.4 The one-time password is spent.** Sign out. Sign in as `root` with the one-time password
  again. Expect a refusal on the sign-in page, which says no more than the wrong-password message.
  Then sign in with the new password: the dashboard, with no forced change.

### 4b. The account page

Before 4.5, look at the foot of the nav: it must read `root (admin)`, with no `Key:` in front. 4.5 to 4.9 are
for a password session; a foot that reads `Key: <name> (<scope> scope)` is a key session, which has no Make a
key form and no password link. Sign out and sign in with the username and password first.

- [ ] **4.5 Open Account.** Expect "Your account", "Signed in as root, role admin", a link "Change your
  password", **Your keys** listing `check-operator`, `check-agent` and `check-viewer` (owned by root
  after 3.6), and **Make a key**.
- [ ] **4.6 Change the password.** Use the link. Give a wrong current password: refused. Give the
  right one and a new password: expect "Your password was changed. Your other sessions were ended."
  Sign out and sign in with the new one.
- [ ] **4.7 Make your own key.** Label `laptop`, scope `agent`, "Make key". Expect "Your new key",
  named `root-laptop`, scope `agent`, with the key shown once. Do not reload that page, which would
  make another key. Open Account again from the nav: the key is gone, and `root-laptop` is listed with "never" under Last used. Do not copy the key.
- [ ] **4.8 A label is checked.** Try the label `bad label` (a space): refused with a message that says
  the label is 1 to 31 letters, digits, dots, hyphens or underscores.
- [ ] **4.9 Revoke it.** Press Revoke on `root-laptop`. Expect the row to read "revoked" with a time.

### 4c. A key session is refused on account and admin actions

- [ ] **4.10 Key session on the account page.** In the private window, open the sign-in page, and use
  the "Sign in with a key" form with the operator key (`cat check-operator.key`). Expect the nav foot
  to read `Key: check-operator (operator scope)`. Open Account. Expect "You signed in with a key, and a
  key cannot change an account or make keys", with a link to sign out, and no password form, no "Make
  a key" form and no "Change your password" link (that link is on a password session's page only).
  Type the address `/ui/account/password` into the address bar: a note that a key cannot change a
  password, with a link to sign out, and no form. The nav has **no** Admin item.
- [ ] **4.11 Key session on admin pages.** In the same window, open `/ui/admin/users`, then
  `/ui/admin/keys` and `/ui/admin/events`. Expect each to answer HTTP 403, with "This needs a
  signed-in password session." (Open the browser's Network tab to read the status.) The same holds
  for the viewer key; repeat once with `check-viewer.key`.
- [ ] **4.12 The password sessions of the other roles** are refused on the admin pages too. That
  needs a second user, so it is checked at 4.20.

The POST routes of the account page and the admin pages answer 403 to a key session too. That is
covered by `TestAPIKeyIsRefusedOnEveryAdminAndOwnAccountAction` in `internal/core` and
`TestEveryAdminRouteIsForAnAdminSessionOnly` in `internal/ui`, so this guide does not ask you to send
one by hand.

### 4d. Admin: users

Sign in as `root` in the normal window. Open Admin. Expect three links, Users, Keys and Audit trail,
on every admin page.

- [ ] **4.13 The list.** Users shows `root`, role `admin`, an `enabled` pill, and no "must set a new
  password" pill.
- [ ] **4.14 Make a user.** "Make a user". Username `check-op`, role `operator`, "Make user". Expect
  "User made", the one-time password once, and the line "Do not reload this page". **Do not
  reload.** Copy the password for 4.20. Make two more: `check-view` (viewer) and `check-admin2`
  (admin), and copy each one-time password.
- [ ] **4.15 A name is checked.** Try the username `ab` (too short), then `cairnbook_x` (a key prefix),
  then `check-op` again (taken, in any case: try `CHECK-OP`). Each is refused with a message, and no
  user is made.
- [ ] **4.16 The users list.** Expect all four users. `check-op`, `check-view` and `check-admin2` carry the
  pill "must set a new password".
- [ ] **4.17 Role change.** First, make a session of `check-op` to see the effect: in the private
  window, sign out, sign in as `check-op` with the one-time password, choose a new password, open
  Account, make a key with label `agentkey`, scope `operator`, and another with label `viewkey`,
  scope `viewer`. Back in the normal window, open `check-op`'s page, choose role `viewer`, "Change
  role". Expect "The role was changed. Keys the new role does not allow were revoked, and the user's
  sessions were ended." Open Admin, Keys: `check-op-agentkey` reads revoked, `check-op-viewkey` is
  still live. Reload a page in the private window: expect the sign-in page.
- [ ] **4.18 Disable.** Open `check-view`'s page. Press "Disable user" with the box **not** ticked: expect
  "Tick the box to confirm.", and the user stays enabled. Tick it and press the button: expect "The
  user was disabled. Their keys were revoked and their sessions were ended." and a `disabled` pill.
- [ ] **4.19 Enable.** Press "Enable user" with the box ticked. Expect "The user was enabled. No key or
  session was restored: they sign in and make new keys." and an `enabled` pill.
- [ ] **4.20 A password session of another role.** In the private window, sign in as `check-op`,
  with the password chosen at 4.17. They are a viewer now. Open `/ui/admin/users`. Expect HTTP 403,
  with "This needs an admin." There is no Admin item in the nav. On Account, "Make a key" offers the
  scope `viewer` and no other. Sign out.
- [ ] **4.21 Reset a password.** On `check-op`'s page, "Reset the password": press "Reset password" with
  the box **not** ticked: expect "Tick the box to confirm.". Tick it and press: expect "New one-time
  password", the password once, and the line saying the old password no longer works and how many
  sessions ended. Their keys were not revoked. In the private window, the old password of
  `check-op` is now refused. The new one-time password signs in once, and forces a change.
- [ ] **4.22 A self-reset is refused.** Open `root`'s own page. Expect "This is your own account, and you
  cannot make a one-time password for yourself here", with a link to your account page, and no reset
  form.
- [ ] **4.23 The last admin.** `check-admin2` is an enabled admin too, so `root` could be demoted now.
  Disable `check-admin2` first (box ticked), which leaves `root` the only enabled admin. Then, on
  `root`'s page, try "Change role" to `operator`, and then "Disable user" with the box ticked.
  Expect each to be refused with "the last enabled admin cannot be disabled or demoted: make
  another admin first", HTTP 409, and no change. Then enable `check-admin2` again.

### 4e. Admin: keys

- [ ] **4.24 The list.** Keys lists every key with its owner: the three from the old database owned by
  `root`, `check-op-viewkey` by `check-op`. Revoked keys read "revoked". A card says that moving a
  key does not change its value.
- [ ] **4.25 Revoke.** Press Revoke on `check-agent`. Expect "The key was revoked. It stops working at
  its next call." Repeat the call of 3.3 in terminal 2: expect `401`.
- [ ] **4.26 Move, and its warning.** In the private window, sign in with the viewer key (key sign-in),
  and keep the tab. In the normal window, on `check-viewer`, choose `check-op` in "Move to…" and press
  Move. The menu lists only users the server would accept for that key: not its owner, not a disabled
  user, not a user whose role may not own its scope, not a user who already holds 25 keys. Expect "The key was
  moved. Its value did not change", and the Owner column now reads `check-op`; the key keeps its name
  (`check-viewer`). Reload the private tab: expect the sign-in page, because a move ends the key's open
  sessions. Sign in with the viewer key again: it still works, which is what the warning says.
- [ ] **4.27 A revoked key has no controls.** The row of the key revoked at 4.25 shows "revoked" and no
  Revoke or Move.

### 4f. Admin: the audit trail

- [ ] **4.28 Open Audit trail.** Expect "Every account event, newest first", columns When, Who, Action,
  Target, Address and Detail, and the newest row first. Find, among others: `user.create`,
  `signin.success`, `signin.failure` (from 4.4 and 4.21), `password.change`, `user.role_set`,
  `user.disable`, `user.enable`, `user.password_reset`, `key.create`, `key.revoke`,
  `key.revoke_other`, `key.reassign`, `signin.key_success`, and `keys.claim`, with the Who `server`
  for the last, made by step 3.6. No row shows a password, a key or a hash.
- [ ] **4.29 Paging.** At 20 to a page, by now there are more than 20 events. Expect numbered page links.
  Go to page 2: older rows. Open `/ui/admin/events?page=500`: expect "There is no page 500", with a
  "Go to page 1" link. If fewer than 21 events exist, record "pager not shown".

## 5. JavaScript off, and a phone width

- [ ] **5.1 JavaScript off.** In Chrome: Settings, Privacy and security, Site settings, JavaScript,
  then add `http://127.0.0.1:18788` under "Not allowed to use JavaScript", and reload. Turn it back
  on the same way after 5.2.
- [ ] **5.2 Repeat with JavaScript off.** First, with JavaScript on, make one more user as in 4.14:
  `check-js`, role `admin`. Then turn JavaScript off, and sign in as `check-js` for 4.1 to 4.9 (the
  forced change, the account page, own keys). Then, signed in as `root` with the one-time
  passwords and names of your choice (use fresh names, such as `check-op2`, where a step names a
  user or a key that has already changed state), repeat 4.13 to 4.14, 4.17 to 4.22, 4.24 to 4.26, 4.28
  and 4.29. Skip 4.23. Every form and link works the same. The result goes in the JS-off column of
  step 9.
- [ ] **5.3 A phone width.** With JavaScript on, open the browser's device toolbar and set the width to
  320. Open the sign-in page, Account, Users, a user's page, Keys and Audit trail. Expect no sideways
  scroll on the page itself, every button and field reachable, and a table folded into labelled rows
  where it would not fit. The Move control on the Keys page, which holds a menu and a button in each
  row, is the one most likely to be tight: record how it looks. DESIGN says the 320 layout of the
  admin pages was checked by tests of the markup only, so this is the first time it is seen.

## 6. The rollback leg

This is the rollback of [DEPLOY.md, Upgrade](DEPLOY.md#upgrade), with the old binary. It needs the
`pre-upgrade.db` made at 3.4. **Anything written after 3.4 is lost from the live database** (the users,
the keys made in 4, the audit trail): it stays in the file that `restore` moves aside.

- [ ] **6.1 Stop the server** (Ctrl-C in terminal 1).
- [ ] **6.2 The old binary alone is not enough.** In terminal 2:

  ```bash
  ./cb-old key list --db work.db
  ```

  **You should see**
  `cairnbook key list: open the database: store: migrate work.db: database is at schema version 12, newer than this build (11)`
  and exit status 1. `./cb-old serve --db work.db --addr 127.0.0.1:18788` refuses the same way, with the line starting
  `cairnbook serve: open the database: store: migrate work.db: `.

- [ ] **6.3 Restore the backup with the old binary.** The command asks you to type the database path, so
  run it in a terminal, not from a script:

  ```bash
  ./cb-old restore --db work.db pre-upgrade.db
  ```

  Expect "pre-upgrade.db: verified (integrity ok, schema version 11)" and the prompt "To confirm, type
  the database path exactly as given:". Type `work.db` and press Return. **You should see**
  `restored work.db from pre-upgrade.db; the schema is at version 11`, and `work.db` moved to
  `work.db.pre-restore-<UTC time>` (with a `-shm` file beside it when one existed). Nothing is deleted.
  `ls work.db*` shows them.

- [ ] **6.4 Start the old server on the restored database.** In terminal 1:

  ```bash
  ./cb-old serve --db work.db --addr 127.0.0.1:18788
  ```

  Expect `msg=listening` with `active_keys=3`, and no error.

- [ ] **6.5 The old keys work.** Repeat the call of 3.3 in terminal 2: expect `200`, because the agent key
  was in the backup and is active there. (The key revoked at 4.25 is live again, because the backup
  holds the database as it was before it.) `./cb-old key list --db work.db` lists the three keys,
  with no OWNER column. In the browser, sign in with the operator key: the old one-key page, and the
  dashboard. Reload the tab left open since 3.2: the dashboard, if the session has not expired, since
  the backup holds it, or the sign-in page if it has. Record which.
- [ ] **6.6 No Accounts data is left.** The sign-in page has one form, the key form: no username and
  password, and `/ui/admin/users` is not a user list (an error page, or the sign-in page). The users of
  step 4 are in the moved-aside file, not here.
- [ ] **6.7 Stop the old server** (Ctrl-C).

### The wrong order, and its recovery

This is the mistake [DEPLOY.md](DEPLOY.md#upgrade) warns about: running the restore with the new
binary. It is safe to try, because the backup file is not changed by it. Do it on the same files.

- [ ] **6.8 Restore with the new binary.** Wait a few seconds after 6.3, since the moved-aside file's name
  carries the time to the second and a restore in the same second stops with `the name ... is taken`,
  changing nothing:

  ```bash
  ./cb-new restore --db work.db pre-upgrade.db
  ```

  Type `work.db` at the prompt. **You should see**
  `restored work.db from pre-upgrade.db; the schema is at version 12`: the new binary placed the old
  database and then upgraded it again.

- [ ] **6.9 The old binary refuses it.** `./cb-old key list --db work.db`: the same refusal as 6.2, for the
  reason that the file is at version 12 again.
- [ ] **6.10 Recover.** Wait a few seconds, then run the restore again, with the old binary:

  ```bash
  ./cb-old restore --db work.db pre-upgrade.db
  ```

  Type `work.db`. **You should see** `restored work.db from pre-upgrade.db; the schema is at version 11`.
  `./cb-old key list --db work.db` now lists the three keys. `./cb-old backup --db pre-upgrade.db check.db`
  succeeds too, which shows the backup file is still at version 11.

## 7. The same on a copy of a real pre-Accounts backup (required until skipped on 2026-12-22)

This step was required to finish M6.6 until the operator decided on 2026-12-22 to skip it for M6.6;
it was not run. The procedure below stays usable. It is what PLAN row E calls "a
copy of a real database", and it shows what the throwaway database cannot: your real keys, in your
real number. While the step was required, the check was not complete until the step 7 rows of the
results table were filled in.

**The copy holds real data: projects, tasks, journal text and every key's hash. Keep it on this Mac
only. Do not put it in a synced folder, do not paste any of its content back, and delete it when you
finish (step 8). Use only `127.0.0.1`, never a public address.**

- [ ] **7.1 Choose the backup.** Use the backup that the Accounts upgrade took on the server, before
  the new binary was installed: `/var/backups/cairnbook/pre-upgrade-<UTC time>.db`, made by the
  [DEPLOY.md, Upgrade](DEPLOY.md#upgrade) block. Find it on the server. The backup folder is mode
  0700 and owned by `cairnbook`, so the listing needs `sudo`. `sudo -n` never prompts: if it needs a
  password it fails at once. The command has no `*`, because your own shell would expand that before
  `sudo` runs:

  ```bash
  ssh <user>@<host> 'sudo -n ls -l /var/backups/cairnbook/'
  ```

  If it prints `sudo: a password is required`, run the same listing inside a terminal session,
  where `sudo` can ask: `ssh -t <user>@<host>`, then `sudo ls -l /var/backups/cairnbook/`, then `exit`.

  Take the one made just before the upgrade past migration 0011. The server went through more than
  one upgrade, and each left a `pre-upgrade-*` file: only the one from the Accounts upgrade is
  pre-Accounts. If you cannot tell which it is, stop and ask the maintainer. If `./cb-old key list`
  below refuses the copy with `database is at schema version 12, newer than this build (11)`, that
  is a backup made after the Accounts upgrade: it is the wrong one. Delete `real-copy.db` and try
  the earlier backup. If no pre-Accounts backup remains, stop and tell the maintainer: do not make
  one up, and do not back up the upgraded database and call it pre-Accounts. Mark the 7.1 and
  7.2 to 7.3 rows of the results table `skipped (no pre-Accounts backup)`; the maintainer or
  operator then decides what happens to the milestone.

  Copy it to the work folder on this Mac, mode 600, and prove the copy is whole. A copy that failed
  or stopped partway can still open as a valid database (an empty file opens as an empty one, with
  zero keys and no error), so the copy is checked against the server byte for byte, not by whether
  it opens. Fill in `<user>`, `<host>` and the backup name.

  First, on the server, take the checksum. `sudo -n` never prompts: if it needs a password it fails
  at once, and that failure is the answer. Write the hex string down.

  ```bash
  ssh <user>@<host> 'sudo -n sha256sum /var/backups/cairnbook/pre-upgrade-<UTC time>.db'
  ```

  Then copy it and take the checksum on this Mac. The backup folder on the server is mode 0700 and
  owned by `cairnbook`, so the copy reads it with `sudo -n`:

  This is one chained command, and it must stay in one piece. Everything after the `cd` is inside
  `&&`, so if the `cd` fails nothing else runs and no real data is written outside the work folder:

  ```bash
  cd /tmp/cairnbook-m66-check && { rm -f real-copy.db; (umask 077; ssh <user>@<host> 'sudo -n cat /var/backups/cairnbook/pre-upgrade-<UTC time>.db' > real-copy.db) && [ -s real-copy.db ] && ls -l real-copy.db && shasum -a 256 real-copy.db || { rm -f real-copy.db; echo "COPY FAILED: stop here"; }; } || echo "CD FAILED: stop here, nothing was copied"
  ```

  If it prints `COPY FAILED` or `CD FAILED`, or prints no size and checksum, the copy failed: stop,
  and do not run any later step on it. **Any refusal or failure anywhere in 7.1 also means delete
  `real-copy.db`**: in the work folder, and in your server home folder if you used the fallback below
  (step 8.4 checks both). If it printed `sudo: a password is required`, use the fallback below.
  Otherwise the two hex strings must be identical, and the size from `ls -l` must match the one
  from the server's `ls -l`. **Any difference means delete `real-copy.db` and stop.** Only then:

  ```bash
  chmod 600 real-copy.db
  ./cb-old key list --db real-copy.db
  ```

  Write down how many keys there are. **A count of 0, or any refusal, means stop**, with the one
  exception of the version-12 refusal above (wrong backup: try the earlier one). A real database
  with no keys is not expected: do not carry on with an empty result. (If the copy is older than
  migration 0011, the old binary migrates it up to 0011: that is the copy only, and is fine.)

  **If `sudo -n` needs a password**, make a readable copy on the server, fetch it, and delete it.
  This leaves the file in your server home folder, which holds real data until you delete it. Log in
  with a terminal so `sudo` can ask for the password:

  ```bash
  ssh -t <user>@<host>
  sudo install -m 600 -o "$(id -un)" /var/backups/cairnbook/pre-upgrade-<UTC time>.db ~/real-copy.db || { rm -f ~/real-copy.db; echo "INSTALL FAILED: stop here"; }
  sudo sha256sum /var/backups/cairnbook/pre-upgrade-<UTC time>.db ~/real-copy.db
  ls -l /var/backups/cairnbook/pre-upgrade-<UTC time>.db ~/real-copy.db
  exit
  ```

  `install` only reads the backup and writes `~/real-copy.db`; the live database and the backup folder
  are not touched. The `sha256sum` prints two lines, one for the backup and one for the server copy.
  **The two lines must show the same hex string, and `ls -l` the same size.** Any error from
  `install`, or any difference, means stop: delete `~/real-copy.db` on the server
  (`ssh <user>@<host> 'rm -f ~/real-copy.db'`) and do not fetch it. The backup's hex string is the
  server's checksum for the comparison below. Then fetch the copy, check it as above (size,
  checksum, `COPY FAILED` on any error), and delete the server copy. Again one chained command:

  ```bash
  cd /tmp/cairnbook-m66-check && { rm -f real-copy.db; (umask 077; scp <user>@<host>:real-copy.db real-copy.db) && [ -s real-copy.db ] && ls -l real-copy.db && shasum -a 256 real-copy.db || { rm -f real-copy.db; echo "COPY FAILED: stop here"; }; } || echo "CD FAILED: stop here, nothing was copied"
  ssh <user>@<host> 'rm -f ~/real-copy.db'
  ```

  Delete the server copy whether or not the checksums match, and also after `CD FAILED`. If your SSH user can read the backup
  without `sudo`, `scp` straight from `/var/backups/cairnbook/` and check it the same way.

- [ ] **7.2 Back up the copy, upgrade it and make the admin:**

  ```bash
  ./cb-old backup --db real-copy.db real-copy-pre.db
  ./cb-new key list --db real-copy.db
  ./cb-new user add trial --db real-copy.db --admin --generate
  ./cb-new key list --db real-copy.db
  ```

  Expect, after `user add`, the line "the admin now owns N key(s)" with N the number from 7.1, and
  `trial` in the OWNER column of every key. The revoked keys are included in N.

- [ ] **7.3 Roll back** as in 6.3 on the copy: `./cb-old restore --db real-copy.db real-copy-pre.db`, type
  `real-copy.db`. Expect version 11 and the same key count as 7.1.

## 8. Cleanup

- [ ] **8.1 Stop every server** you started (Ctrl-C), and close the private window and the tabs.
- [ ] **8.2 Turn JavaScript back on** for `http://127.0.0.1:18788` if 5.1 turned it off.
- [ ] **8.3 Remove the worktrees and the work folder.** This deletes the throwaway database, the key
  files and any real-data copy, and cannot be undone:

  ```bash
  cd <your cairnbook checkout>
  git worktree remove --force /tmp/cairnbook-m66-check/old-src
  git worktree remove --force /tmp/cairnbook-m66-check/new-src
  git worktree prune
  rm -r /tmp/cairnbook-m66-check
  ```

  Your checkout is unchanged. Step 7 put real data in the work folder, and this is the step that removes it.
  If 7.1 ever printed `CD FAILED`, or you ran its copy outside the work folder, also check that no stray
  copy is left in the folder you were in: `ls -l real-copy.db ~/real-copy.db`. Delete any that exists.
- [ ] **8.4 Check the server copy is gone**, if you used the `sudo` fallback in 7.1:
  `ssh <user>@<host> 'ls ~/real-copy.db'` must say there is no such file. If it is still there,
  `ssh <user>@<host> 'rm -f ~/real-copy.db'`.

## 9. Results

Fill this in. Result is `pass`, `fail` (say what you saw) or `skipped` (say why). The JS-off column
is step 5.2, the 320 column is step 5.3. The step 7 row was required until the operator
skipped it on 2026-12-22 for M6.6; `skipped` there left the check incomplete.

| Step | What | Result | JS off | 320 wide | Note |
|---|---|---|---|---|---|
| 2.2 to 2.4 | Pre-Accounts commit, both builds | | n/a | n/a | |
| 3.1 to 3.4 | Old database, session, key call, backup | | n/a | n/a | |
| 3.5 to 3.8 | Upgrade, first admin, owners, `key add` | | n/a | n/a | |
| 3.9 to 3.11 | Sessions ended, old keys work | | | | |
| 4.1 to 4.4 | Sign-in, forced change, one-time password spent | | | | |
| 4.5 to 4.9 | Account page, own keys | | | | |
| 4.10 to 4.12 | Key session refused (403) | | | | |
| 4.13 to 4.16 | Users list, make a user | | | | |
| 4.17 to 4.22 | Role, disable, enable, reset, self-reset | | | | |
| 4.23 | Last-admin refusal | | | | |
| 4.24 to 4.27 | Keys: revoke, move | | | | |
| 4.28 to 4.29 | Audit trail, paging | | | | |
| 5.3 | Phone width, every admin page | n/a | n/a | | |
| 6.1 to 6.7 | Rollback with the old binary | | n/a | n/a | |
| 6.8 to 6.10 | Wrong order, recovery | | n/a | n/a | |
| 7.1 | Real pre-Accounts backup found and copied (required until skipped 2026-12-22) | | n/a | n/a | |
| 7.2 to 7.3 | Real copy: upgrade, admin, roll back (required until skipped 2026-12-22) | | n/a | n/a | |

## 10. What to paste back

Paste these, in this order, in one message:

1. The version lines from 2.3 and 2.4.
2. From step 3: the line "the admin now owns N key(s)", the `key list` output of 3.5 and 3.7, and
   the status codes of 3.3 and 3.11.
3. From step 6: the refusal line of 6.2, the "restored" lines of 6.3, 6.8 and 6.10, and which of the two
   results you saw at 6.5.
4. The results table.
5. For every `fail`, the page, what you did, what you saw, and the HTTP status where the browser shows
   it.
6. How the Move control looked at 320 wide (5.3).
7. From step 7 (required until the operator skipped it on 2026-12-22 for M6.6), the key count before and after (a number, nothing else). If no pre-Accounts backup
   remained, say so instead, and stop.

Never paste a key (the `*.key` files), a session cookie, a CSRF value, a password (the one-time
passwords included), or anything from the copy of a real database.
