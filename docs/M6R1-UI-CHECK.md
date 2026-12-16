# Web UI #319 to #324: the operator's check

Status as of 2026-12-14: not run. None of #319 to #324 has been checked in a browser. This is the
operator's run for them: the tasks list filters and paging (#319), learning decision history and the
learning page (#320), the decision dialog (#321), the directives list, page and dialog (#322), the
task page tabs (#323), and the Settings page with auto-refresh (#324). The automated tests,
`TestM3ExitCheck` in [internal/server/ui_actions_test.go](../internal/server/ui_actions_test.go)
among them, pass on the pull request.

This guide has the same shape as [M3-UI-CHECK.md](M3-UI-CHECK.md) and
[M5B-UI-CHECK.md](M5B-UI-CHECK.md): numbered checkboxes, exact commands, a list of what to paste
back, and cleanup and rollback. Where a step is the same as in M3, this guide names the M3 step
instead of repeating it. It takes about an hour and a half. The operator runs it and pastes the
results back.

The machines, the server name (`cairnbook.example.net`), the paths and the keys are those of
M3-UI-CHECK.md: `<operator-key>`, `<agent-key>` and a `<viewer-key>`. In every command, `<...>`
stands for your own value, typed without the angle brackets.

## 1. Purpose and scope

This run checks what the tests cannot see: each new page and control as a person uses it, at
desktop width (about 1440 wide) and at phone width (320 wide), with JavaScript on, and with it off
where a step says so.

**This upgrade changes the database.** Issue #320 adds migration `0010_learning_decisions.sql`,
which the new binary applies when `cairnbook serve` starts. If the server's current binary is older
than migrations 0008 and 0009 as well, those run too. Migrations are one-way. Once the new binary
has started, the old binary cannot open the database: it refuses a database whose schema is newer
than its own build (`migrate` in [internal/store/migrate.go](../internal/store/migrate.go)). So
a rollback is not a binary swap. It is: stop the server, put the old binary back, restore the
backup taken in step 3 with the old binary, then start. **Anything written after the upgrade is lost from the live database** (it stays in
the file `restore` moves aside). Step 14 gives the commands.

This is not the M5b run. M5B-UI-CHECK.md's "no migration" and binary-only rollback statements do
not hold for this binary; see the note at the top of that guide.

A failure here is a finding. Stop at the failing step, record what you saw, and paste it back as
step 16 describes.

## 2. Where to run it first

- [ ] **2.1 Prefer a test server.** [PLAN §3](PLAN.md#milestone-table) names `cairnbook-test` as the
  server for M6's live run. If you have it, run steps 3 to 13 there first, with that server's
  paths, unit and name in place of the ones below. This guide does not describe that server. A
  failure there costs nothing on the central server.
- [ ] **2.2 On the central server, run it only after the pull request has merged**, and only with
  the backup of step 3 written and checked.

## 3. Build, stop and back up (mandatory)

The new binary is built first, while the old server still runs, so the server is down only for
the backup and the install. A failed pull or build changes nothing: the old server is still
running on a database nothing has touched. Stop the check there.

The backup is **the rollback point**. Step 14 cannot run without it. The server is stopped before
the copy is taken, so nothing writes between the copy and the upgrade, as
[DEPLOY.md, "Upgrade"](DEPLOY.md#upgrade) asks. Do not start step 4 until 3.7 has shown the file.

Run the whole of steps 3 and 4 in one shell, because step 3.3 sets `STAMP` and later steps use it.

- [ ] **3.1 Build from the right commit.** The server keeps running through this step.
  - **On the central server: from `main`, at the merge of the pull request that carries #319 to
    #324.** In a checkout:

    ```bash
    git switch main && git pull --ff-only
    ```

  - **On a test server only, before the merge:** from the pull request's branch,
    `m6r1-ui-batch`:

    ```bash
    git fetch origin
    git switch m6r1-ui-batch && git pull --ff-only
    ```

  Then build by route A or route B, as M3-UI-CHECK.md step 3 gives them: `make build` on the
  server, which writes `bin/cairnbook`, or `make push SERVER=<user>@<server>` from the Mac, which
  copies `bin/cairnbook-linux` to `~/cairnbook-linux` on the server and runs its `version` there.
  Route A: run `bin/cairnbook version` in the checkout. Write down the version: it is the nearest
  tag or the short commit the binary was built from ([Binaries](../wiki/Binaries.md)).

- [ ] **3.2 Read the current version** and write it down. It names the binary a rollback goes back
  to:

  ```bash
  /usr/local/bin/cairnbook version
  ```

- [ ] **3.3 Set the stamp** that names the backup and the kept binary:

  ```bash
  STAMP=$(date -u +%Y%m%dT%H%M%SZ)
  ```

- [ ] **3.4 Make the backups directory, if it does not exist**, as M3-UI-CHECK.md step 2.1 does:

  ```bash
  sudo install -d -m 0700 -o cairnbook -g cairnbook /var/backups/cairnbook
  ```

- [ ] **3.5 Stop the server.** It stays stopped until step 4.2 starts it.

  ```bash
  sudo systemctl stop cairnbook
  ```

  If any step fails from here until the new binary first starts at 4.2, the database is untouched:
  only the new binary migrates it, and it has not run yet. A plain restart of the old binary is
  safe. If the `install` line of 4.2 has already run, first put the old binary back with the
  command of 14.2; then start the old server with `sudo systemctl start cairnbook`, and stop the
  check there.

- [ ] **3.6 Back up the database while the server is stopped.** `cairnbook backup` refuses to
  overwrite a file, and opens the database without migrating it:

  ```bash
  sudo -u cairnbook /usr/local/bin/cairnbook backup --db /var/lib/cairnbook/cairnbook.db "/var/backups/cairnbook/pre-m6r1-ui-$STAMP.db"
  ```

- [ ] **3.7 Confirm the file.** It must be non-empty, owned by `cairnbook`, and mode `-rw-------`:

  ```bash
  sudo ls -l "/var/backups/cairnbook/pre-m6r1-ui-$STAMP.db"
  ```

  Write its name down; step 14 names it. Keep it until the upgraded server has run cleanly and
  the check is finished.

## 4. Upgrade

- [ ] **4.1 Keep the old binary.** The server is still stopped from 3.5:

  ```bash
  sudo cp -p /usr/local/bin/cairnbook "/usr/local/bin/cairnbook.prev-$STAMP"
  ```

  Also copy it to the Mac with `scp`, as M3-UI-CHECK.md step 3.1 does. Step 14 needs it.

- [ ] **4.2 Install the new binary, and start.** Route A: run this from inside the checkout of
  3.1, where `bin/cairnbook` is. Route B: use `~/cairnbook-linux` in place of `bin/cairnbook`.

  ```bash
  sudo install -m 0755 bin/cairnbook /usr/local/bin/cairnbook
  sudo systemctl start cairnbook
  ```

  From this moment the database is migrated, and the old binary can no longer open it.

- [ ] **4.3 Check the service, the journal and the version:**

  ```bash
  sudo systemctl is-active cairnbook
  sudo journalctl -u cairnbook -n 30 --no-pager
  /usr/local/bin/cairnbook version
  ```

  `is-active` must print `active`. Expect a `msg=listening` line with `behind_proxy=true`, and no
  line with `level=ERROR`. The version must be the one written down at 3.1. If the unit is not
  running, the migration may have failed: paste the journal lines and go to step 14. Do not work
  round it.

## 5. Before the checks

- [ ] **5.1 Sign in with `<operator-key>`** at `https://cairnbook.example.net/ui/`.
- [ ] **5.2 Make the test data from the Mac,** as M3-UI-CHECK.md steps 7.1 to 7.3 do, in a test
  project named `m6r1-ui-check`: one open task, and three proposed learnings, titled
  "M6R1 check one", "M6R1 check two" and "M6R1 check three".
- [ ] **5.3 Widths and JavaScript.** Each of steps 6 to 11 is run at about 1440 wide and again at
  320 wide (the browser's device toolbar is enough). At 320, expect no sideways scroll on the page
  itself. JavaScript is on unless a step says to turn it off. To turn it off in Chrome: Settings,
  Privacy and security, Site settings, JavaScript, then add the site under "Not allowed to use
  JavaScript", and reload. Turn it back on the same way.

## 6. Tasks list: filters, search, Clear, pager (#319)

- [ ] **6.1 Filters.** Open **Tasks**. Choose `m6r1-ui-check` in Project and press "Filter tasks".
  Expect only that project's tasks. Add a Status and filter again.
- [ ] **6.2 Search.** Type a word from the test task's title in "Search title and goal", in
  capitals, and filter. Expect the task: the search ignores case for ASCII letters. Type two words,
  one from the title and one that is in neither the title nor the goal: expect no match, since a
  task must hold every word. Type `%` alone: expect only tasks whose title or goal holds a `%`, or none, since `%` is
  taken literally and is not a wildcard.
- [ ] **6.3 Clear.** While any filter is set, a "Clear filters" link shows. Press it: the URL is
  `/ui/tasks` and every task shows. With no filter set, the link is gone.
- [ ] **6.4 Pager.** When the filters match more than 20 tasks, numbered page links show at the
  foot. Go to page 2, and check that the filters stay in the URL. Then open
  `/ui/tasks?page=500`: expect "There is no page 500", with a "Go to page 1" link. If no filter
  matches more than 20 tasks, record "pager not shown: fewer than 21 tasks".
- [ ] **6.5 JavaScript off.** Repeat 6.1 to 6.3. Every form and link works the same.

## 7. Learnings list, learning page and history (#320)

- [ ] **7.1 Learnings list.** Open **Learnings**. Filter by Project `m6r1-ui-check`: expect the
  three test learnings. With more than 20 learnings, the pager works as in 6.4. "Clear filters"
  shows while a filter is set.
- [ ] **7.2 Learning page.** Click the title of "M6R1 check one". Expect its page at
  `/ui/learnings/<id>`, with the learning, a **Decisions** section that says "No decision is
  recorded.", and, for the operator, a **Decide** form.
- [ ] **7.3 First decision.** On that page, accept it with a note. Expect **Decisions** to list one
  row: the time, `accepted`, your key's name, and the note.
- [ ] **7.4 A re-decision needs a note.** On the same page, choose Reject. The note's label reads
  "Note, required: say why you are changing the decision". Type a single space as the note and
  submit. Expect the page again with "A decision needs a note: say why the learning is decided
  this way.", and no new row. (The web UI asks a note of every decision; core's own rule, that a
  re-decision needs one, is covered by the tests.) Then give a real note and submit: expect a
  second row, `rejected`, under the first. Both stay.
- [ ] **7.5 Backfilled and inferred rows.** Open the page of a learning that was decided before the
  upgrade (filter the list by Status `accepted` or `applied` in a real project). Expect its row to
  say "recorded before history was kept". On a learning applied by a directive that was ratified
  after its decision, expect also "inferred, and may be wrong: …". Record whether you found each
  kind. If no learning was decided before the upgrade, record "no backfilled row to see".
- [ ] **7.6 JavaScript off.** Repeat 7.2 and 7.3 on "M6R1 check two", accepting it. The page and the
  form work the same.

## 8. Decision verbs and dialog (#321)

- [ ] **8.1 Verbs.** On the learnings list, filtered to `m6r1-ui-check` and Status `proposed`,
  "M6R1 check three" shows its verbs in a row: Accept, Reject, Defer and Supersede. A learning
  that is not proposed shows no verbs on the list.
- [ ] **8.2 The no-JS link.** Turn JavaScript off. Click **Reject** on "M6R1 check three". Expect
  its learning page, with `rejected` already chosen in the Decide form. Go back without deciding,
  and turn JavaScript on.
- [ ] **8.3 The dialog.** Page to a later page of the list first if there is one, or set a filter,
  so the return in 8.5 can be seen. Click **Defer**. Expect one dialog over the page, with the
  status, the note, and the "until" field. Change Decision to `superseded`: the until field hides
  and the superseded-by field shows.
- [ ] **8.4 Esc.** Press Esc. The dialog closes, and focus is back on the Defer link. Open it again
  with Cancel in place of Esc: the same.
- [ ] **8.5 Return to the list.** Open the dialog with **Accept**, give a note, and submit. Expect
  the same list, with the same filters and page in the URL, and "M6R1 check three" gone from the
  `proposed` filter.
- [ ] **8.6 Keys.** With a proposed learning on the list, press `a`, then Esc; `r`, then Esc; `d`,
  then Esc. Each opens the dialog on the card you are in, or the first one. If no proposed learning
  is left, record 8.6 as skipped.

## 9. Directives: compact list, page, dialog, reaffirm and retire (#322)

- [ ] **9.1 Make a throwaway.** Open `/ui/directives/new` and ratify one, as M3-UI-CHECK.md step 7.9
  does, with Project `m6r1-ui-check` and Title `M6R1 check throwaway`.
- [ ] **9.2 Compact list.** Open **Directives**. Each directive is one row: title, code, scope, status
  and review-by day. The rule text is not in the row. With more than 20, the pager shows.
- [ ] **9.3 Directive page.** Turn JavaScript off, and click the throwaway's title. Expect
  `/ui/directives/<code>`, with the whole directive and the reaffirm and retire forms. Turn
  JavaScript on.
- [ ] **9.4 Dialog.** On the list, click the throwaway's code. Expect a dialog with the same detail
  and forms. Esc closes it and focus returns to the link. A click outside the dialog does not close
  it.
- [ ] **9.5 Reaffirm.** In the dialog, change the review-by date and press "Reaffirm". Expect the
  directive's own page, `/ui/directives/<code>`, not the list: the dialog's forms return to the
  directive's page. It shows the new review-by date. Open **Directives**: the row shows it too.
- [ ] **9.6 Retire.** Open the dialog again from the list, tick "Confirm" and press "Retire".
  Expect the directive's own page again, showing it as retired. Then open **Directives**: it has
  left the active list.

## 10. Task page tabs (#323)

- [ ] **10.1 Tabs.** Open the test task. Expect six tabs: Overview, Steps, Journal, Learnings,
  Close and Tokens (the sixth was added by M6.5 8d; [M65-UI-CHECK.md](M65-UI-CHECK.md) checks it).
  Only Overview shows on first load.
- [ ] **10.2 Hash links.** Open the task's URL with `#journal` at the end: the Journal tab opens.
  With `#learnings`: the Learnings tab. Click a tab, and use the arrow keys, Home and End on the
  tab row: the tab changes, and the browser's Back button does not step through tabs.
- [ ] **10.3 The skip link keeps the tab.** Choose the Journal tab. Press Tab from the top of the
  page until "Skip to the page" shows, and press Enter. The Journal tab stays open.
- [ ] **10.4 JavaScript off.** Reload: the six sections stack in order under a row of links, and
  each link jumps to its section.

## 11. Settings and auto-refresh (#324)

- [ ] **11.1 The page.** Open **Settings**. Expect one choice, "Refresh pages", with Off, Every 15
  seconds, Every 30 seconds and Every 60 seconds. Choose Every 15 seconds and press "Save
  settings": expect "Saved.".
- [ ] **11.2 The cookie.** In the Application (or Storage) tab, find the cookie `cb_refresh`, with
  the value `15`, HttpOnly yes, Secure yes, SameSite Lax, and Path `/ui`. Its value is not a secret,
  but report only the attributes.
- [ ] **11.3 Refresh on the three pages only.** Open the dashboard, then the tasks list, then the
  test task on its Journal tab. Each reloads about every 15 seconds, the task staying on Journal.
  Open Learnings, Directives and Settings: none of them reloads.
- [ ] **11.4 Skipped while typing.** On the tasks list, click into the search field and type without
  submitting. It does not reload while the field has focus or holds text you typed.
- [ ] **11.5 Skipped while a dialog is open.** On the dashboard, press Ctrl K (or ⌘ K) and leave the
  search palette, which is a dialog, open for 30 seconds: no reload. Press Esc: the reloads start
  again.
- [ ] **11.6 Skipped while hidden.** On the dashboard, switch to another browser tab for 30 seconds,
  then back. It does not reload at once on return; the next reload comes a full interval later.
- [ ] **11.7 JavaScript off.** Change the choice to Off and save. Expect "Saved." and nothing
  reloads. Turn JavaScript on, and leave the choice at Off.

## 12. Viewer

- [ ] **12.1 Make a viewer key**, or reuse the one from M3, as M3-UI-CHECK.md step 4.2 does.
- [ ] **12.2 Every page loads.** Sign out, sign in with `<viewer-key>`, and open `/ui/`,
  `/ui/tasks`, the test task, `/ui/learnings`, a learning page, `/ui/directives`, the throwaway's
  page, `/ui/projects`, `/ui/projects/m6r1-ui-check/settings`, `/ui/search?q=check` and
  `/ui/settings`. Each loads.
- [ ] **12.3 Every action is refused, except one.** In each page's source, look for `<form`. The
  only `method="post"` form is on `/ui/settings`. Every other form is a filter or search form with
  `method="get"`. The learnings show no verbs and no dialog; the directive page shows no reaffirm
  or retire form. Open `/ui/directives/new`: expect HTTP 403 and "This key is read-only."
- [ ] **12.4 The one exception.** On `/ui/settings`, save a choice: expect "Saved.". This POST sets
  only this browser's `cb_refresh` cookie, and changes nothing on the server. It is the one POST a
  viewer may send (D24, [DESIGN §5.5](DESIGN.md#55-the-web-ui)). **The operator confirmed this
  exception on 2026-12-15.**

## 13. Known limits to look at

These are known, and not findings. Record what you see of each.

- [ ] **13.1 ASCII-only case folding.** If a task's title holds a word with an accented capital,
  such as `École`, search the tasks list for it typed in lower case, `école`. The task does not
  match: only the ASCII letters A to Z are folded. With no such title, record "not tried".
- [ ] **13.2 The bounded directive list.** The list reads directives up to a fixed bound and shows a
  notice, "This list shows only the first …", when it cuts the list short. With few directives
  you will not see it: record "not reached".
- [ ] **13.3 Reaffirm and retire history is not shown.** The throwaway's page shows its current
  review date and state only, not the reaffirm or the retire of step 9.
- [ ] **13.4 Inferred history rows.** An "inferred" row from 7.5 is a deduction from the data, and
  may be wrong (CONTRACT §9 item 62, operator-approved 2026-12-15).

## 14. Rollback

Use this if the upgrade fails or the server does not behave. **Restoring the old binary alone does
not work**: the old binary refuses the migrated database. Put back both the old binary and the
backup from step 3, as [DEPLOY.md, "Upgrade"](DEPLOY.md#upgrade) gives. Anything written after
4.2 is not in the restored database: it stays in the file `restore` moves aside,
`/var/lib/cairnbook/cairnbook.db.pre-restore-<UTC time>`.

`<stamp>` is the `STAMP` of 3.3. If you no longer have it, this lists the names:

```bash
ls /usr/local/bin/cairnbook.prev-* /var/backups/cairnbook/pre-m6r1-ui-*
```

- [ ] **14.1 Stop the service.**

  ```bash
  sudo systemctl stop cairnbook
  ```

- [ ] **14.2 Put back the old binary.** If the server's copy is lost, use the one kept on the Mac at
  4.1. Do this before 14.3: `restore` opens the restored copy with the binary that runs it, and
  that opening migrates it to the binary's schema. Run by the new binary, it would migrate the
  backup to version 10, and the old binary would then refuse it.

  ```bash
  sudo install -m 0755 /usr/local/bin/cairnbook.prev-<stamp> /usr/local/bin/cairnbook
  ```

- [ ] **14.3 Restore the step 3 backup.** Run it from an interactive terminal: the restore asks you
  to type the database path to confirm.

  ```bash
  sudo -u cairnbook /usr/local/bin/cairnbook restore --db /var/lib/cairnbook/cairnbook.db /var/backups/cairnbook/pre-m6r1-ui-<stamp>.db
  ```

- [ ] **14.4 Start the service, and check the journal.**

  ```bash
  sudo systemctl start cairnbook
  sudo journalctl -u cairnbook -n 20 --no-pager
  /usr/local/bin/cairnbook version
  ```

  Expect the version written down at 3.2, and the `msg=listening` line with `behind_proxy=true`.
  Keep the moved-aside database until the restored server checks out, then delete it by hand, as
  DEPLOY.md says.

## 15. Cleanup

- [ ] **15.1 Leave the test learnings and the throwaway** as history. Nothing in the UI removes them.
- [ ] **15.2 Close the test task** on the Mac, and revoke `<viewer-key>` unless you keep it, as
  M3-UI-CHECK.md steps 11.2 and 11.5 do.
- [ ] **15.3 Keep the step 3 backup and the kept binary** until the upgraded server has run
  cleanly. Deleting them is the operator's decision.

## 16. What to paste back

Paste these, in this order, in one message:

1. The version from 3.2 and from 4.3, the `msg=listening` line from 4.3, and any line with
   `level=ERROR`.
2. Where the run took place: the test server, the central server, or both.
3. The status of each step from 3 to 13: done, skipped (with the reason), or failed (with what you
   saw), and for each of steps 6 to 11, anything that differed at 320 wide.
4. From 7.5: whether you saw a backfilled row and an inferred row.
5. From 11.2: the cookie's attributes, not its value.
6. From 12.3 and 12.4: any viewer page with a posting form other than Settings. The Settings
   exception (D24) was confirmed by the operator on 2026-12-15, so it needs no answer.
7. What you saw for each known limit in step 13.
8. If step 14 ran: why, and its journal lines.

Never paste a key, the session cookie, a CSRF value, the server's hostname or anything from the
password manager. M3-UI-CHECK.md step 13 says what to do if one is pasted.
