# Web UI, token usage (M6.5 8d): the operator's check

Status as of 2026-12-16: not run. The three pages of M6.5 phase 8d (issue #339) are built and their
automated tests pass on the pull request, but none has been checked in a browser. The pages are the
`tokens` tab of the task page, the dashboard card "Tokens, last 30 days", and `/ui/prices` with its
form. The top nav also has a "Prices" item, which both operators and viewers see (operator decision,
2026-12-16). This is the operator's run. It is what meets the last part of 8d's exit check in
[PLAN §3](PLAN.md#milestone-table): the three pages at desktop and 320 wide, with JavaScript on and
off, on a server that holds usage from 8c, with totals that agree with the live run of 8c.

This guide has the same shape as [M3-UI-CHECK.md](M3-UI-CHECK.md) and
[M6R1-UI-CHECK.md](M6R1-UI-CHECK.md): numbered checkboxes, a list of what to paste back, and
cleanup. Where a step is the same as in those guides, this guide names it instead of repeating it.
It takes about an hour. The operator runs it and pastes the results back.

The machines, the server name (`cairnbook.example.net`), the paths and the keys are those of
M3-UI-CHECK.md: `<operator-key>`, `<agent-key>` and a `<viewer-key>`. In every command, `<...>`
stands for your own value, typed without the angle brackets.

## 1. Purpose and scope

This run checks what the tests cannot see: each page as a person uses it, at desktop width (about
1440 wide) and at phone width (320 wide), with JavaScript on and with it off, as an operator and as
a viewer. It also checks that the figures are the real ones: the totals the pages show agree with
what the 8c live run found.

Nothing here changes a stored price except step 6.4, which adds one row to the price table. **A
price row cannot be edited or deleted**: a mistake is corrected by adding a row. Do step 6.4 only
on the test server, or on a model you are willing to price.

This build adds no migration of its own. Migration 0011 came with 8b. A server that already ran the
8c live check has it. A server older than 8b would apply it when this binary starts, and that is
one-way: take the backup and read the rollback in [M6R1-UI-CHECK.md](M6R1-UI-CHECK.md) steps 3 and
14 and [DEPLOY.md, "Upgrade"](DEPLOY.md#upgrade) before you start, and use their commands.

A failure here is a finding. Stop at the failing step, record what you saw, and paste it back as
step 10 describes.

## 2. Where to run it

- [ ] **2.1 Use the test server that holds 8c usage.** [PLAN §3](PLAN.md#milestone-table) names
  `cairnbook-test`. It needs the build of this pull request (after the merge: `main`), and it must
  hold token usage reported by the 8c collector, from at least one session. With no usage, the
  pages show their empty states only, and steps 3 to 6 cannot be checked.
- [ ] **2.2 On the central server, run it only after the pull request has merged**, with a backup
  taken first, as the note in step 1 says.
- [ ] **2.3 Build and start the new binary** by the route of M3-UI-CHECK.md step 3, as M6R1-UI-CHECK.md
  steps 3 and 4 do, then check the service, the journal (no line with `level=ERROR`) and
  `cairnbook version`. Write the version down.

## 3. Before the checks

- [ ] **3.1 Sign in with `<operator-key>`** at `https://cairnbook.example.net/ui/`.
- [ ] **3.2 Find a task with usage.** Open **Tasks** and pick a task that ran with the 8c collector
  on, ideally one whose session used a subagent. Write down its id. Note whether it has steps with
  usage, and whether some usage is not tied to a step.
- [ ] **3.3 Find the 8c figures.** Have the numbers from the 8c live run to hand, from `tokenscan`:
  the five counts for the one session and over all the sessions of the check project.
- [ ] **3.4 Widths and JavaScript.** Each of steps 4 to 7 is run at about 1440 wide and again at 320
  wide (the browser's device toolbar is enough). At 320, expect no sideways scroll on the page
  itself: a wide table scrolls inside its own box, or its rows stack under their labels. JavaScript
  is on unless a step says to turn it off. To turn it off in Chrome: Settings, Privacy and security,
  Site settings, JavaScript, then add the site under "Not allowed to use JavaScript", and reload.
  Turn it back on the same way.

## 4. The task page, Tokens tab

- [ ] **4.1 Tabs.** Open the task. Expect six tabs, in this order: Overview, Steps, Journal,
  Learnings, Close and Tokens. Only Overview shows on first load.
- [ ] **4.2 Open the tab by its hash.** Open the task's URL with `#tokens` at the end: the Tokens
  tab opens. Click another tab and back, and use the arrow keys, Home and End on the tab row. The
  browser's Back button does not step through tabs.
- [ ] **4.3 The two tables.** On Tokens, expect a line "Total cost" and two tables, "By step" and
  "By model". Each has the columns Messages, Input, Output, Cache read, Cache write 5m, Cache write
  1h and Cost, and a Total row. The by-step table has one row for each step that has usage, labelled
  with the step's number and title, and a row "(not tied to a step)" if some usage has no step. The
  by-model table has a row for each model.
- [ ] **4.4 Locked price and date.** In the by-model table, each priced model shows the five
  prices it locked for this task (input, output, cache read, cache write 5m, cache write 1h; US
  dollars for a million tokens) and "Locked on", a day. A model with no price says "no price" in
  the price column and in Cost.
- [ ] **4.5 Cost wording.** A cost has a dollar sign and four decimals. A cost that is not zero but
  too small for four decimals shows `<0.0001`. A row where only some messages had a price shows the
  cost and "+ N with no price". When any message had no price, a line under "Total cost" says how
  many, and that the total counts only the priced ones. A row with no price at all shows "no price"
  and never `$0.0000`.
- [ ] **4.6 Totals agree.** Add the by-model rows' Messages and each count: they equal the Total
  row, and the Total row equals the by-step table's Total row. Record the Total row's five counts.
- [ ] **4.7 Operator link.** As operator, a "no price" in Cost is a link to the prices page. On the
  by-model table it opens the form with the model's name filled in.
- [ ] **4.8 A task with no usage.** Open a task that has none. Expect Tokens to say "No token usage
  was reported for this task." in one line, and no table.
- [ ] **4.9 JavaScript off.** Reload with JavaScript off: the six sections stack in order under a row
  of links, each link jumps to its section, and the Tokens tables show.

## 5. The dashboard card

- [ ] **5.1 The card.** Open **Dashboard**. After the row of figures at the top, expect a card
  "Tokens, last 30 days" with a table by model: Messages, the five counts and Cost, and a Total row.
  The window is the 30 UTC days ending today, and the card names its first and last day.
- [ ] **5.2 Wording.** A model with no price says "no price". If any message had none, the card says
  how many and links to "Model prices". If every model is priced, there is no such link.
- [ ] **5.3 Totals agree with 8c.** If the card's days cover the 8c check, its Total row for the check
  project's models is no less than the figures from 3.3. Record whether it agrees where the
  window and the project allow, and say why when it cannot be compared (other projects' usage is in
  the card).
- [ ] **5.4 The rest of the dashboard stands.** The figures, the six-month chart and the last-30-days
  panel are all present.
- [ ] **5.5 JavaScript off.** Repeat 5.1 and 5.2. The card and its link work the same.

## 6. Prices: the nav item, the page and the form

- [ ] **6.1 The nav item.** The top nav has "Prices". As operator, click it: you reach `/ui/prices`,
  and the item is marked as the current page.
- [ ] **6.2 The table.** The page lists every price row, newest first: model, the day it takes
  effect, the five prices, who set it and when. Under it, "Models with no price" lists each model
  that has usage and no price, with its messages and tokens. If there is none, it says "Every model
  with usage has a price.": record "no unpriced model".
- [ ] **6.3 The form (operator).** The page shows an "Add a price" form with an "Add price" button: model, the day (today by
  default), and the five prices. It says that a row cannot be edited or deleted, that a new row is
  used by tasks that lock a price after it and never changes a task that has already locked that
  model, and both rules for the day.
- [ ] **6.4 Add a price for a model that has none.** On the test server, click an unpriced model's
  name in "Models with no price". Expect the form with the model filled in. Give a past day and the
  five prices, and submit. Expect the price page again with a new row at the top. Then open a task
  that used that model, on its Tokens tab: its cost now shows, the "no price" for that model is gone,
  and its price and a "Locked on" day show. Open the dashboard: the card's row for that model shows
  a cost too. If there is no unpriced model, record "not tried: every model is priced".
- [ ] **6.5 A refused form.** Submit the form again for the same model with a day earlier than the row
  you just added. Expect the page again with a message that says why, and what you typed still in
  the fields. The browser itself asks for the model and the five prices before it sends the form,
  so leaving one empty shows the browser's own prompt and sends nothing.
- [ ] **6.6 Prices lock per task.** Step 6.4 gave a model its first price, so no older task can
  have locked that model at another price, and this page cannot show a price lock changing nothing.
  The lock is covered by the 8b conformance cases (the price-lock test in PLAN §3, M6.5). Record
  "covered by the 8b conformance cases".
- [ ] **6.7 JavaScript off.** Repeat 6.2 and 6.4 with JavaScript off. The form, the links and the
  messages work the same.

## 7. Viewer

- [ ] **7.1 Make a viewer key**, or reuse the one from M3, as M3-UI-CHECK.md step 4.2 does.
- [ ] **7.2 The pages load.** Sign out, sign in with `<viewer-key>`, and open the dashboard, the
  task from 3.2 on its Tokens tab, and `/ui/prices`. The nav shows "Prices", and each page loads.
- [ ] **7.3 Tokens and cost, no price form.** The viewer's Tokens tab and card show the same tokens
  and costs as the operator's. A "no price" is plain text, not a link. `/ui/prices` shows the table
  and the models with no price, and no form: in the page source there is no `<form` and nothing links to
  `#add-price`. The model names under "Models with no price" are not links.
- [ ] **7.4 The refusal.** A viewer's POST to `/ui/prices` is `403` with "This key is read-only."
  The tests check it (`TestPricesPostByAViewerIs403`), and a browser has no form to send it from. If
  you want to see it, use the viewer's session in a request tool, and expect `403`. Otherwise record
  "covered by the tests".

## 8. Headers

- [ ] **8.1 Read the headers** of `/ui/prices` and of the task page in the Network tab, as
  M3-UI-CHECK.md step 6.1 does. Expect the Content Security Policy, `X-Content-Type-Options` and
  `Referrer-Policy` to be the same as on the other pages, and no inline script or style in the
  page source of the three pages.

## 9. Cleanup

- [ ] **9.1 Leave the price row you added** as history. Nothing in the UI removes it.
- [ ] **9.2 Revoke `<viewer-key>`** unless you keep it, as M3-UI-CHECK.md step 11.2 does.

## 10. What to paste back

Paste these, in this order, in one message:

1. The version from 2.3, and any line with `level=ERROR`.
2. Where the run took place: the test server, the central server, or both.
3. The status of each step from 4 to 8: done, skipped (with the reason), or failed (with what you
   saw), and for each of steps 4 to 7, anything that differed at 320 wide or with JavaScript off.
4. From 4.6: the Total row's five counts for the task, and from 3.3 the `tokenscan` figures they
   should match, with whether they agree to the token.
5. From 5.3: whether the card agrees with the 8c figures, or why it cannot be compared.
6. From 6.4: whether you added a price, and whether the cost appeared on the tab and the card.
7. Any viewer page with a form other than the filters.

Never paste a key, the session cookie, a CSRF value, the server's hostname or anything from the
password manager. M3-UI-CHECK.md step 13 says what to do if one is pasted.
