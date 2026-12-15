# M5b web UI: exit check on the central server

> **Note, 2026-12-14 (#320).** This guide was written for the M5b-era binary, and its text below is
> kept as history. Its statements that M5b adds no migration (sections 1 and 2) and that a rollback
> is the binary alone (section 10) hold only for that binary. From migration 0010
> (`0010_learning_decisions.sql`, #320) on, a binary built from `main` migrates the database, the
> old binary refuses it afterwards, and a rollback needs the backup: stop the server, put the old
> binary back, restore the backup with the old binary, then start, as
> [DEPLOY.md, "Upgrade"](DEPLOY.md#upgrade) gives. The restore must be run by the old binary,
> because `restore` migrates the copy it opens to the schema of the binary that runs it. Step 3.2's
> "build it from `main`" therefore builds such a binary once #320 has merged. The viewer wording
> below (a viewer "gets 403 on every action", and step 8.2's "no `method="post"`") is also M5b's:
> from #324, `POST /ui/settings`, which sets only the browser's refresh cookie, is the one action a
> viewer may send (D24, confirmed by the operator 2026-12-15). The operator's run for #319 to #324
> is [M6R1-UI-CHECK.md](M6R1-UI-CHECK.md).

Status as of 2026-12-05: not run. This is the exit check of M5b ([PLAN §3](PLAN.md#milestone-table)):
the operator runs the M3 flow on the central server in the Carbon 3 UI, at desktop and phone
width, once with JavaScript on and once with it off. A viewer key sees every page and gets 403
on every action. The automated half, `TestM3ExitCheck` in
[internal/server/ui_actions_test.go](../internal/server/ui_actions_test.go), passes unchanged
on every M5b pull request.

This guide has the same shape as [M3-UI-CHECK.md](M3-UI-CHECK.md): numbered checkboxes, exact
commands, a list of what to paste back, and cleanup and rollback. Where a step is the same as
in M3, this guide names the M3 step instead of repeating it. It takes about an hour and a half.
The operator runs it and pastes the results back.

The machines, the server name (`cairnbook.example.net`), the paths and the keys are those of
M3-UI-CHECK.md: `<operator-key>`, `<agent-key>` and a `<viewer-key>`. In every command,
`<...>` stands for your own value, typed without the angle brackets.

## 1. Purpose and scope

M5b changes how every page looks and adds three things: the search page `/ui/search`, a help
panel at the foot of each page, and one script, `/ui/static/app.js` (D40). It adds no
migration, so the upgrade is a binary swap. It changes one rule in core: an operator's or a
viewer's search across projects needs no project (CONTRACT §9 item 54).

This run checks what the tests cannot see:

- the pages as a person reads them, at 1440 and 390 wide, against the prototype's same screen;
- the M3 flow done by hand in the new pages, with the script on and with it off;
- the new Content-Security-Policy as a browser receives it, through the real proxy;
- the palette, the help drawer and the tooltips in a real browser.

A failure here is a finding. Stop at the failing step, record what you saw, and paste it back
as step 11 describes.

## 2. Back up

M5b adds no migration, so the old binary can still read the database after the upgrade. Take
a backup all the same, as DEPLOY.md asks before every upgrade.

- [ ] **2.1 Back up the database** with the server running, as
  [Operations, Backup](../wiki/Operations.md#backup) shows:

  ```bash
  sudo -u cairnbook /usr/local/bin/cairnbook backup --db /var/lib/cairnbook/cairnbook.db "/var/backups/cairnbook/cairnbook-$(date -u +%Y%m%dT%H%M%SZ).db"
  ```

- [ ] **2.2 Confirm the file** is non-empty and owned by `cairnbook`, and write its name down.

## 3. Upgrade

- [ ] **3.1 Keep the old binary**, as M3-UI-CHECK.md step 3.1 does.
- [ ] **3.2 Install the new binary and restart**, as M3-UI-CHECK.md step 3.2 does. Build it
  from `main` once every M5b pull request has merged.
- [ ] **3.3 Check the journal and the version**, as M3-UI-CHECK.md steps 3.4 and 3.5 do. Expect
  a `msg=listening` line with `behind_proxy=true`, and no line with `level=ERROR`.

## 4. Headers

- [ ] **4.1 Sign in with `<operator-key>`** at `https://cairnbook.example.net/ui/`.
- [ ] **4.2 Read the headers of `/ui/`** in the Network tab, as M3-UI-CHECK.md step 6.1 does:

  | Header | Expected | Yes or no |
  |--------|----------|-----------|
  | `Content-Security-Policy` | `default-src 'none'; script-src 'self'; style-src 'self'; img-src 'self'; font-src 'self'; form-action 'self'; frame-ancestors 'none'; base-uri 'none'` | |
  | `X-Content-Type-Options` | `nosniff` | |
  | `Referrer-Policy` | `same-origin` | |
  | `Cache-Control` | `no-store` | |
  | `Strict-Transport-Security` | absent behind the proxy | |

- [ ] **4.3 Check the files load.** In the Network tab, `tokens.css`, `app.css`, `app.js`, the
  three fonts and `mark.svg` are each 200 from the server itself. Nothing is loaded from
  another host. The Console shows no CSP error.

## 5. The M3 flow at desktop width, script on

Set the window to about 1440 wide. Keep the prototype open beside it to compare each screen.

- [ ] **5.1 Run M3-UI-CHECK.md step 7** (7.1 to 7.9) in a new test project named
  `m5b-ui-check`: a task with a proposed learning, the baseline count, the decision, the
  ratified directive seen in a new session, and a throwaway directive reaffirmed and retired.
- [ ] **5.2 Look at each page against the prototype** as you go. For each, note anything that
  differs: the dashboard, tasks, a task, learnings, directives, ratify, projects, a project's
  settings, and search. Expect:
  - Fraunces only for titles and big figures; Geist for working text; Geist Mono for ids;
  - one blue accent, with the blaze on the current nav item and on the current step;
  - lilac `proposed`, peach "waiting on you", and red only for blocked, refused and expired;
  - every status written as a word in a pill.
- [ ] **5.3 Search.** Open **Search** in the nav, search for a word from the test learning, and
  open its hit. Then tick one kind and search again.
- [ ] **5.4 The script.** On any page:
  - press Ctrl K (or ⌘ K), type a word, and press Enter: the search page opens with that word;
  - press `?`: the page's help opens as a drawer at the side, and Esc closes it;
  - point at a dotted word (on the directives page, *scope*): its tooltip shows, and Tab to
    it then Esc hides it.

## 6. The same at phone width

- [ ] **6.1 Set the window to 390 wide** (the browser's device toolbar is enough), and open
  every page of step 5.2 again.
- [ ] **6.2 Expect** the nav as a top bar, no sideways scroll on any page, the tasks list and
  the criteria as stacked rows with their labels, and the task page's side column above its
  steps.
- [ ] **6.3 Decide one more learning at this width.** Record a second proposed learning from
  the Mac, as in M3-UI-CHECK.md step 7.3, and reject it with a note.

## 7. JavaScript off

- [ ] **7.1 Turn JavaScript off** for the server's site. In Chrome: Settings, Privacy and
  security, Site settings, JavaScript, then add the site under "Not allowed to use
  JavaScript". Reload `/ui/`.
- [ ] **7.2 Run the flow again without the script**, at desktop width: decide a third
  learning, ratify a throwaway directive and retire it, and change one project setting and
  change it back. Every form must work.
- [ ] **7.3 Search and help without the script.** The search page works from the nav. Ctrl K
  and `?` do nothing, which is expected. The help panel at the foot of each page opens and
  closes on click, and the dotted words still show their tooltips on hover and focus.
- [ ] **7.4 Turn JavaScript back on** for the site.

## 8. Viewer

- [ ] **8.1 Make a viewer key**, or reuse the one from M3, as M3-UI-CHECK.md step 4.2 does.
- [ ] **8.2 Sign in with `<viewer-key>`**, and open every page of M3-UI-CHECK.md step 8.3 with
  `m5b-ui-check` as the project, and `/ui/search?q=<a word>`. In each page's source, the only
  `<form` is a filter or search form with `method="get"`. There is no `method="post"`, and no
  `csrf` field. The project settings show each switch as a word, `on` or `off`, with no form.
- [ ] **8.3 Refusal.** Open `/ui/directives/new`. Expect HTTP 403 and "This key is read-only."
  The tests check the 403 on every action route (the viewer sweep in `TestM3ExitCheck`); this step
  checks it through the proxy.

## 9. Cleanup

- [ ] **9.1 Retire the test directives** that are still active, as the operator.
- [ ] **9.2 Leave the test learnings** as history.
- [ ] **9.3 Close the test task** on the Mac, and revoke `<viewer-key>` unless you keep it, as
  M3-UI-CHECK.md steps 11.2 and 11.5 do.

## 10. Rollback

M5b adds no migration, so a rollback is the binary alone: stop the service, put back the
binary kept at 3.1, and start it, as M3-UI-CHECK.md steps 12.1, 12.2 and 12.4 do. Restore the
step 2 backup only if the database itself is damaged, as step 12.3 does.

## 11. What to paste back

Paste these, in this order, in one message:

1. The `msg=listening` line from 3.3, any line with `level=ERROR`, and the version.
2. The header table from 4.2, and whether 4.3 showed any file from another host or any CSP
   error.
3. The status of each step from 2 to 9: done, skipped (with the reason), or failed (with what
   you saw).
4. From 5.2 and 6.1: each page that differs from the prototype, and how.
5. From 5.4: whether the palette, the drawer and the tooltips worked.
6. From 6.2: any page that scrolled sideways at 390.
7. From step 7: whether every form worked with JavaScript off.
8. From step 8: whether any viewer page had a posting form, and the status of 8.3.

Never paste a key, a cookie, a CSRF value, the server's hostname or anything from the password
manager. M3-UI-CHECK.md step 13 says what to do if one is pasted.
