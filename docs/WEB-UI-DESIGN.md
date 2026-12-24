# Cairnbook — Web UI design

**Status as of 2026-12-05: the rules for milestone M5b (D39, D40). Built so far: the foundation (#254), with the tokens, fonts, the shell with the blaze and the base styles every page wears; the sign-in page (#255); the dashboard with the first elevation profile (#256); the tasks list and task page with the step trail (#257); the learnings, directives and ratify pages (#258); the projects pages with their on/off switches (#259); and search, the help panels, the product-word tooltips and `app.js` (#260). The exit check is the operator's run in [M5B-UI-CHECK.md](M5B-UI-CHECK.md) (#261).**

These rules say how the web UI looks and behaves from M5b. They are Carbon 3 (Trailhead), from the Cairnbook Carbon design system, applied to a working tool. Every M5b pull request is reviewed against them. [DESIGN.md §5.5](DESIGN.md#55-the-web-ui) remains the contract for routes, sessions, headers and messages; nothing here changes a route, a rule or a message.

## Sources

- **Tokens:** the design system's `tokens.json`, copied into the repository. The copy is `internal/ui/tokens/tokens.json`. `internal/ui/static/tokens.css` is generated from it with `go generate ./internal/ui/...`, never edited by hand, and a test fails when it is out of date.
- **Screens:** the clickable web UI prototype, which follows the M3 pages one to one. Where the prototype and DESIGN.md differ, DESIGN.md wins.
- **Fonts:** Fraunces, Geist and Geist Mono, under the SIL Open Font License. The upright faces are embedded in `internal/ui/static/fonts/`, with their licence texts beside them.
- **Pictures:** the haze set, embedded as WebP.

Nothing is loaded from another host.

## Ground and colour

- **The page is fog.** Use `cb-paper` everywhere. Content sits on white cards (`cb-surface`) with the `cb-shadow-1` hairline.
- **The warm `cb-haze` panel** is only for sign-in, empty states and help. No gradients.
- **One accent: Carbon blue, `cb-carbon`.** Use it for links, the primary button, the blaze, the current item and chart lines.
- **Tints have one meaning each:**
  - lilac (`cb-lilac-wash`, `cb-lilac-ink`) is `proposed`;
  - peach (`cb-peach-wash`, `cb-peach-ink`) is "waiting on you";
  - `cb-mist` is a second chart series.
- **Red, `cb-margin`, is only for blocked, refused and expired.** It is never used for "current". Red text is `cb-margin-deep`.
- **Status is always a word in a pill**, never colour alone. A status is written as the product stores it: `active`, `proposed`, `expired`.
- **Every text pair meets 4.5:1 contrast.**

## Type

- **Fraunces** is for page titles, section titles and big figures only. Use the light weights (360 to 420) with `font-variation-settings: "SOFT" 50`, in sentence case, tracked -0.02em. Never bold, and never inside a list, a table or a form.
- **Geist** is for everything people work with: card titles, lists, tables, buttons and forms.
- **Geist Mono** is for ids, codes, times, counts in tables and chart labels.

## Shape and depth

- **Corners:**
  - 8px for controls;
  - 12px for nav items and wells;
  - 16px for cards and charts;
  - 20px for pictures;
  - full pills for buttons and tags.
- **Shadows:**
  - Cards rest on `cb-shadow-1`.
  - Hovered linked cards and tooltips rise to `cb-shadow-2`.
  - Dialogs, the help drawer and the palette sit on `cb-shadow-3`.

## Wayfinding

- **The blaze is a 4×18 Carbon bar.** It marks the one current thing: the nav item, the selected row, the current step. It is drawn from `aria-current`, so it needs no script.
- **The cairn glyph marks steps and milestones:** done grey, current Carbon, planned pale. It is the only pictogram. Elsewhere use words, or a mono `→` or `×`.
- **Charts are elevation profiles:**
  - one measure per chart;
  - a smooth line, with cairns at points that matter;
  - mono labels;
  - drawn on the server as SVG, by `elevation` in `internal/ui/chart.go`.
  
  No bar charts, no donuts, no two measures on one axis. Every chart also states its figures as text.

## Pictures

- **The haze pictures appear on sign-in, empty states and help**, never under data.
- **Text sits on the sky**, in `cb-ink`.
- **Pictures are never tinted, overlaid or edited.** A new picture comes from the design system's renderer.

## Words

- **Use the product's own words:** task, step, event, journal, finding, pattern, agent note, directive, recall, operator, viewer, agent, key scope.
- **"You" is the operator.** The UI never says "I".
- **Plain, short, sentence case.** Buttons are verbs: "Ratify directive", "Retire", "Sign in". No exclamation marks.
- **Error and refusal texts are DESIGN.md's, unchanged.** For example: "The key was not accepted."

## Help and the script (D40)

| Feature | Without the script | With `app.js` |
|---|---|---|
| Search and jump | The search page, `/ui/search`, from the nav | The `⌘K` / `Ctrl K` palette, which submits to `/ui/search` |
| Page help | A `<details>` panel at the foot of each page | The `?` key opens the same help as a drawer |
| Product words | A dotted underline, with a CSS tooltip on hover and focus | Keyboard support and placement |
| Decision dialog (#321) | Accept, Reject, Defer and Supersede are links to the learning's page, `/ui/learnings/{id}?decide=…#decide`, whose form starts on that choice and posts back to the list the link came from | A click opens one `<dialog>` (`showModal`) holding the same form: status, note, and the superseded-by or until field for its choice. A plain POST; Esc and Cancel close it and focus returns to the link |
| Directive dialog (#322) | The code and title of each row of `/ui/directives` are links to the directive's page, `/ui/directives/{code}`, which shows the directive in full, with the reaffirm and retire forms for an operator | A click opens one `<dialog>` (`showModal`) holding the same detail, copied from a `<template>` the row already carries in the page, with the same forms as plain POSTs. Esc and Close close it and focus returns to the link; a click on the backdrop does not close it |
| Task tabs (#323) | The task page's six sections, `#overview`, `#steps`, `#journal`, `#learnings`, `#close` and `#tokens`, stack in that order under a nav of in-page links to each | The nav becomes a tab list (`role="tablist"`, `tab`, `aria-selected`, `aria-controls`) and the sections tab panels, only the selected one shown by `hidden`. The URL hash picks the tab on load and on `hashchange`; a hash that names an element inside a panel, such as `#learning-12`, selects that panel and scrolls to it. A click or an arrow key writes the hash with `history.replaceState`, so no history entry is added. Arrow Left and Right, Home and End move between tabs; Tab moves into the panel. A hash that names an element outside every panel, such as the skip link's `#main`, leaves the selection alone; only a first load with no tab chosen falls back to Overview. The selected tab is underlined in Carbon |
| Auto-refresh (#324) | The settings page, `/ui/settings`, has one choice, "Refresh pages": Off, 15, 30 or 60 seconds. It is a per-browser preference in the `cb_refresh` cookie, so an operator and a viewer both have it. Off is the default. Without the script nothing refreshes | On the dashboard, the tasks list and a task page only, the server draws `data-refresh` on `<body>` from the cookie, and the script calls `location.reload()` on that interval. The URL and its hash are kept, so a task tab stays. A tick is skipped, and the next one scheduled, while a field has focus, a field differs from its default, a dialog is open or the page is hidden. A hidden page pauses the timer, and showing it again starts a full interval, so it never reloads at once. The script never reads the cookie, and animates nothing |
| Motion | None needed | None beyond CSS |

The script never fetches, never writes storage, and never sends a request a form could not send. The tests render every page and check that each link and form works without it.

## Motion

- **One ease:** `cubic-bezier(.22,1,.36,1)`.
- **Buttons** step up 1px and press.
- **Linked cards** lift 2px.
- **Chart lines** may trace once, in CSS.
- **Nothing moves under `prefers-reduced-motion`.**

## Layout

- **Desktop:** a nav column, then content in one width system. Content fills the width beside the nav; free text keeps `--cb-measure`.
- **Phone:** the nav becomes a top bar. A table becomes stacked rows with their labels (`table.stack`, a `data-label` on each cell) when its own box is too narrow, on a phone or not (see "No horizontal scrolling at any width" below). No sideways scroll at any width.
- **One primary action per screen.** The viewer sees the same layout with no action forms (D24).

*Note, 2026-12-22 (built, M6.6b item 3):* PLAN D45 widened "No sideways scroll at 320px" to every width, and the Phone line above
now says so. The rule is "No horizontal scrolling at any width" below.

## Rules for forms, Admin pages and wide data (M6.6b)

*Operator-approved 2026-12-22 (D45, D46). Built in M6.6b: the no-scroll rule in item 3 (merged, PR #357), the form,
card and section-nav rules in items 1 and 2 (merged, PR #359, 634556a), and the leftovers of item 4 (the key-session label, the
Move menu, the key-cell gap and the project settings button; merged, PR #361, eeb305e). A browser check of PR #359 in Chromium,
at 1440, 1024, 768 and 320px, found the Admin cards, section nav and audit detail as written and the form spacing as written
except the row gap of a wrapped row form, which was 8 to 12px (build 518a1e4); the row-gap rule below is the fix. A re-check
of the fix in Chromium (build 63e019e, same four widths) found the row gap of wrapped or stacked row forms at 16px: the Tasks,
Learnings and project learnings filters (Learnings at 1440px too), a user's Disable and Reset forms, the Keys Move form at 416px
and narrower, and Directives Decline. The `.dir-actions` gap is 16px too, but its Reaffirm to Retire boundary was not shown,
since no active or expired directive existed in the test data. One-line layouts keep their column gaps and alignment, the Move
form stays on one line from 417px, and no page checked scrolls sideways (Tasks, Learnings, Directives, Admin users, a user and
Keys); sign-in, Make a user, Change password, Settings and Prices still have gaps of 16px or more. Firefox and Safari were
not checked, and no run with JavaScript off was done. The tests below read the templates and the stylesheet and drive no
browser.*

- **Forms: one spacing rule, set by how the label is written.** All of it is in the "Forms" block of `app.css`; no page sets its
  own label margin.
  - A label that **wraps** its field (`<label>Title <input></label>`) carries the gap below it in its own bottom margin
    (`--cb-space-4`), and the field's top margin (`--cb-space-1`) is the small gap under the label's text. This is the form
    the filter rows, the decision forms, the ratify form and the price form use.
  - A label that sits **above** its field (`<label for="x">` then `<input id="x">`, siblings in the form) is close to
    it: `label[for]` has no bottom margin, so only the field's top margin separates them. The gap to what follows is set on
    what follows: a label or a button that comes right after a field, or after its `p.hint`, gets `margin-top: --cb-space-4`
    (`form:not(.inline-form) > field + label, button`). A hint belongs to the field above it and sits `--cb-space-1` under it.
    The fields must be direct children of the form, and the button must follow a field or a hint. This is the form of Make a key,
    Make a user, Change role, Change your password and both sign-in forms.
  - A form laid out as a row (`.inline-form`, `.inline-form.move`, `.filter`, `.search-form`) is a flex or grid box and sets
    its own gaps; a page that needs another label margin is a row form, never a one-off override (the sign-in form's
    `.gate-form label { margin-bottom: 0 }` was the cause of its missing gaps, and is gone). **Its row gap is `--cb-space-4`:**
    when the items wrap or stack, the space from one line to the next (a field, or its hint, to the next label or the button) is
    at least 16px, the same as in any other form. Only the column gap, between items on one line, may be smaller
    (`.inline-form` 12px, `.inline-form.move` 8px). Labels in a row form have no margin, so the `gap` is all the space there is;
    the first value of `gap` is the row gap. Before this, `.filter` had 12px and `.inline-form` 8px, which a browser check
    measured on the Tasks and Learnings filters and on the Disable, Reset password, Move and Decline forms. The boundary
    between two forms stacked in one box is in scope too: `.dir-actions` (the Reaffirm and Retire forms of a directive, and
    the ratify button and Decline form of the directives page) is a grid with the same `--cb-space-4` row gap.
  - Why: before this, `label` carried the bottom margin whatever its shape, so with sibling labels the 16px fell between a
    label and its own field, the next label sat flush under the previous field, and the last field touched its button (read
    from the CSS; the failure was never measured in a browser).
  - Acceptance: on every page with a form the gap from the last field to its button is at least `--cb-space-4`, at desktop and
    at 320px, with and without the script. The rules are at the top level of the stylesheet, with no media query and no class
    that a script sets. `TestFormSpacingIsOneSharedRule` (`internal/ui/forms_cards_test.go`) fails when a `label for` is not
    followed by its field, when a field of such a form is not a direct child, when a button does not follow a field or a
    hint, when the shared rules are missing or weaker than `--cb-space-4`, when a page sets a label margin of its own, and when
    a row form (`.filter`, `.inline-form`, `.inline-form.move`, `.search-form`, `.dir-actions`) lacks a top-level rule with a
    row gap, or when any rule that names one of those classes (a compound selector, a selector list, or a rule inside a media
    query) sets a row gap that is not `var(--cb-space-4)` or larger.
    - **What it reads.** Each rule's declaration block is read the way CSS cascades one block: every `row-gap` and every
      `gap` declaration counts (the row gap is a `row-gap` value, or the first value of `gap`), the last one wins, and one
      flagged `!important` beats any that is not. A property name may be in any case and have space before the colon
      (`GAP : 8px`). So `row-gap: var(--cb-space-4); gap: 8px` is read as 8px, and fails. The value must be exactly
      `var(--cb-space-4)` or a larger step such as `var(--cb-space-5)`; `0`, `8px`, `calc(...)`, `normal`, a custom property (`var(--x)`) and a `var()` with a
      fallback (`var(--cb-space-4, 8px)`) all fail, even where the page would render 16px. `TestRowGapReadsTheLastDeclarationLikeCSS`
      holds the reader.
    - **Which rules it judges.** Every rule in any context (top level, or inside `@media`, `@container` or `@supports`) whose
      selector holds one of the five class names as a whole class name, and that sets a row gap, is judged alone. A selector part
      that is exactly one of the five classes, at the top level, must set a gap: a second such rule that sets none
      (`.filter { color: red }`) fails with "sets no gap", although it does no harm.
    - **What it cannot see.** It reads the source, not a browser, and it judges the declared value, not the distance on screen:
      a margin or padding on the items, or a line height, changes the distance. It does not compute which of two rules wins
      (specificity, order, `@layer`), so it is blind where the winning rule does not name a checked class. It does not see a
      rule that names the form by another class it carries (`form.filter.tasks-filter` is seen, a rule on `.tasks-filter` alone
      is not), by tag, id or attribute (`form#x`, `[class~="filter"]`), by `*`, or by nesting (`&`); a gap set by an inline
      `style` attribute, by script, or in another stylesheet; or whether a row actually wraps. A label above its field is checked
      only in the forms of the templates (`<label for=` in a form that is not `.inline-form`); forms built in Go are not read.
- **Cards: a page's content sits on a card.** Every table, facts list and form of an Admin page, and the form of the password
  page, is inside a `<section class="card">` with its own `h2` (`aria-labelledby`), as the "Your keys" section of the
  account page is. A heading row with an action beside it (Admin > Users: "Make a user") is a `.card-head`: the title and
  its note on the left, the action on the right, wrapping on a narrow screen. A card ends flush: the last fact list, table or
  pager in it has no bottom margin. `TestAdminPagesAreCardsUnderASectionNav` fails on a table, facts list or form of an
  Admin page, or of the password page, outside a `section.card`. A form's own button sits inside the card with the form
  (Settings: "Save settings"), after the last field with the gap above. A project's settings page is one form over two cards
  (Settings, Close policy); its button is the last thing in the second card, not a paragraph below them, where it was 63px from
  the field. A switch row ends in its own bottom padding (`--cb-space-3`), so the button's top margin is `--cb-space-4` minus that
  (`.settings .card > .switch-row + button`), which puts it 16px below the control. `TestProjectSettingsButtonSitsInTheLastCard`
  holds the place and the arithmetic; the 16px itself is arithmetic from the CSS, not measured in a browser.
- **Section nav: the Admin links, a white block, the current page drawn from `aria-current`.** The `admin-nav` template
  (`layout.html`) draws one plain link for each Admin page under the page title: Users, Keys, Audit trail. `.admin-nav` is a
  `--cb-surface` block with the card shadow, and its links are 2.375rem rows like the main nav's. The current link, from
  `aria-current="page"`, has the Carbon wash, Carbon text and a 3px Carbon underline, so it is not told by colour alone and needs
  no script (see Wayfinding). The row wraps, so the later Add-ons and System pages are one more link each in the template. The
  links are not buttons.
- **A row of controls in a table cell stays on one line.** The Move form of Admin > Keys (`.inline-form.move`) is a two-column
  grid, the owner menu in the flexible column and its button after it; a menu is `width: 100%`, which in a flex row took the whole
  line and sent the button below it. Under 26rem (416px) the two sit one above the other, since a stacked value column is
  then about 140px. The Revoke and Move forms of one key sit in a `.cell-items.forms` box. When they stack, the Move form is
  `--cb-space-4` (16px) under Revoke: the box's row gap is `--cb-space-4`, and the menu's own top margin, which added 4px to the
  old 8px gap (12px in all), is 0 there, since its label is hidden. Side by side they are still `--cb-space-2` apart, and a
  `.cell-items` box with no form (pills, a figure and its note) keeps its plain gap. `TestStackedKeyFormsAreOneSpaceFourApart`
  holds the rules; the pixel figure is arithmetic from the CSS, not measured.
- **The Move menu offers only owners the server accepts (M6.6b item 4).** Each live key's menu lists the users core's
  `KeyReassign` would take for that key: enabled, not already the key's owner, a role whose creation matrix allows the key's scope
  (`core.AllowedKeyScopes`), and fewer than 25 unrevoked keys (`maxActiveKeysPerOwner` in `internal/ui/admin_keys.go`, which
  repeats core's unexported `maxActiveOwnKeys`, since core is not changed here). The list is the page's own reading of the
  user and key lists, so it can be stale: core checks every rule again on the post and answers a refusal with its own message.
  A key that nobody can take has no menu: its cell says "No other user can take this key" and keeps Revoke.
  `TestMoveMenuAgreesWithKeyReassign` puts every key and user to the real core and fails if the menu and `KeyReassign` disagree,
  which is how a change to core's cap or matrix shows up here. A key keeps its name when it moves (operator decision, 2026-12-23):
  the Admin > Keys page and the Account page say so, and the Owner column is where the current owner reads.
- **The nav foot names the session (M6.6b item 4).** A password session reads `name (role)`; a key session reads
  `Key: <name> (<scope> scope)`, such as `Key: ci (operator scope)`, so a key's name is not taken for a person's. The foot does not
  show the key's owner: the session holds the owner's id, not the name, and the page makes no extra read for it. The wording is in
  `layout.html`, set by `navView.Key`; `TestNavFootSaysWhenTheSessionIsAKey` holds it on the dashboard, Account and the password page.
- **The audit trail's Detail is read, not dumped.** The store writes `{}` for an event with no detail, so the page maps `{}`
  and an empty detail to "none"; a flat JSON object of text, numbers and booleans is shown as sorted `name: value` pairs
  (`role: operator`); anything else is shown as stored. Nothing is stored or changed, and the template escapes it
  (`auditDetail` in `internal/ui/admin_keys.go`, `TestAuditDetailIsReadable`).
- **No horizontal scrolling at any width (D45).** *Adopted 2026-12-22 (operator-approved); built in M6.6b item 3 (merged, PR #357). A browser check in Chromium at 1440, 1024, 768 and 320px, against the code as of PR #357's last commit, found no sideways scroll. A second check of PR #359 (items 1, 2 and 5, before its merge), in Chromium at the same four widths, found no sideways scroll on any page covered; an audit action such as `password.change` stayed whole at 1360 to 1440px; the dashboard's by-model table switched between table and stacked at a viewport of about 1705px; and the four stamped dates stayed whole where shown ("Earliest review due" was not shown, since no active directive existed). Firefox and Safari were not checked, and no run with JavaScript off was done. Two known limits, listed under "Known limits" below, are the exceptions to "no page scrolls sideways".*
  - **Text wraps onto more lines.** `main` and the nav column set `overflow-wrap: anywhere`, so a long unbroken token (a
    120-character step name, a key, a long model name) breaks instead of widening its box. A name or id cell (`td.id`) wraps like
    any text, above a 12-character floor (below). A status pill (`.pill`) wraps too ("locked until 2026-11-03 10:00 UTC" on two lines), never wider than its box.
    A pill, a date cell (`td.when`) and a cell that holds one fixed word (`td.short`: the dashboard's Priority, a key's
    scope on the Account and Admin keys pages, a user's role on Admin users, an audit action such as `password.change`) use
    `overflow-wrap: break-word`, not `anywhere`: with `anywhere` a cell's narrowest width is one character, so a long task
    title squeezed the Status and Priority columns until "active" showed as "acti" / "ve". With `break-word` the narrowest
    width is the longest word. A pill is an inline-block, so outside a table a token wider than the pill breaks at the
    pill's edge; as an inline-flex box its text was a flex item that could not shrink below its longest word, and
    overflowed. Inside a table cell a long token in a pill would not break: a percentage `max-width` does not limit what
    the pill adds to its column's narrowest width, so the column would widen instead. So a pill in a table holds only a
    short fixed word (a status, a priority, a state, met or unmet), or a date or a scope through its template, and free
    text goes in a `span.name`; `TestATablePillHoldsAFixedWord` fails on any other value in a table pill. A name of any
    length inside a pill (a directive's agent or project, printed by the `scope` template in `layout.html`) sits in a
    `span.name` that breaks anywhere, so in a table it never sets the column's narrowest width, while "agent" and "project"
    stay whole. The title, name and id cells keep `anywhere`, so a long token in them cannot widen the table.
    *Short words never split (operator decision, 2026-12-23).* `anywhere` alone let automatic table layout squeeze a
    name or id cell to one character: on the Account keys table, for boxes of about 577 to 660px, "operator" showed as
    "operat" / "or" and the key name "qaagent" split too (QA re-verify 1 of M6.6b item 3), and on Admin > Audit trail,
    at viewport widths of about 1374 to 1430px, "password.change" showed as "password.chang" / "e". Two rules close it. A
    cell that prints a fixed word is `td.short`; `TestShortWordCellsAreMarked` lists those values, file by file
    (a key's scope, a user's role, a priority, an audit action: the 18 names core writes, the longest
    `signin.failures_suppressed`, about 218px held whole), and fails if one is printed in a cell without the class. A
    name or id cell (`td.id` that is neither `.when` nor `.short`) carries a floor, `min-width: 12ch` on its content box
    (about 101px), so a name, or a piece of one between hyphens, of up to 12 characters is not split by the table layout
    ("qaagent", "donovan-" / "laptop"); a longer unbroken piece may still break. That a name does not split was seen in
    Chromium only (HeadlessChrome 159); Firefox and Safari were not checked. The floor is on the content box so a flush
    card's 24px edge padding does not eat into it. `TestUnstackedTablesFitTheirBox` counts the floor and each fixed
    word, so a table that could fit only by splitting one fails. A fixed word wider than a stacked value on a 320px
    screen (an audit action over about 17 characters) still breaks there (`break-word`), and never overflows. The title
    and free-text cells have no floor: a long text has the most room to give.
  - **Figures and days keep their shape.** A figure or cost (`td.num`) holds one line (`white-space: nowrap`, tabular
    figures); only its muted note ("+ 2 with no price") may wrap. A date or time is printed by the `stamp` template in
    `layout.html`, which puts the day ("2026-12-22") in a `span.date` held on one line, so it never splits at a hyphen, and
    lets the time and "UTC" wrap after it. The whole stamp sits in one `span.stamp`, so a stacked cell keeps one value.
    Only the day is held, about 84px in the mono cells: holding the whole "2026-12-22 10:00 UTC" (about 190px) on one line
    made the Account keys table, with two of them, wider than its box for boxes of about 577 to 606px. The `stamp` template
    prints every date a page shows as text, in a table or not: every date cell, the "locked until", "deferred until",
    "until" and "revoked" texts, and the dates in the facts lists, journals and notes (a task's Opened to Updated, a
    directive's Ratified, Review by and Retired, a decision's or suggestion's time, a project's Created and Last seen,
    a one-time password's expiry, a user's Made date, a proposal's created date, and the "Earliest review due" day on the
    dashboard and the directives page). A date in a form field's value is not printed text and is left as it is. A header (`th`) never
    splits a word. A table whose kept-whole pieces cannot fit stacks.
    *Why the day is held:* Chromium breaks after a hyphen that sits between a letter or digit and a digit, as in
    "1234-5678", so a long URL can wrap. Its source says so (`text_break_iterator.cc`, `ShouldBreakFast`); the default of
    Unicode line breaking (UAX #14, rule LB25) does not break there. QA saw "2026-" / "12-22" in HeadlessChrome 159, in a
    `td.when` cell whose `overflow-wrap: normal` did apply. Firefox and Safari were not checked; holding the day costs
    nothing in a browser that does not break there.
  - **An unstacked table is never wider than its box.** A table that is still a table is at least as wide as the sum of
    what its cells keep whole. `TestUnstackedTablesFitTheirBox` adds that up for every table from the templates (the
    wider of each header's longest word and each cell's widest kept-whole piece, plus padding) and checks it against the
    width at which the table's box stacks. The widths are estimates from the fonts, set on the high side; the browser
    run measures. A figure is budgeted 11 characters ("123,456,789"), except in the price rows, whose figures are
    prices of at most 8 ("10000.00", the store's cap).
  - **A table stacks by the width of its own box, not the viewport.** Every table sits in a `div.fit`, which is a CSS
    container, and carries `class="stack"` and a `data-label` on each cell except the lead one (`td.lead`, the row's name). When the box is 36rem
    (576px) wide or less, each row becomes a block with its cells under their labels. A table of six to nine columns that carry
    figures or forms (Tokens by step, prices, keys, the audit trail) sits in
    `div.fit.wide` and stacks at 64rem (1024px) or less. That includes the dashboard's eight-column "Tokens, last 30 days"
    table (the model, Messages, Input, Output, Cache read, Cache write 5m, Cache write 1h, Cost), which has no price text or
    date: it needs about 956px (Cache read at 15 characters, as the total row can reach; the model cell at its 12-character
    floor), so it stays a table at 64rem and above. The operator asked for this on 2026-12-23, after PR #361 merged, from a
    laptop screenshot (a card box of about 1250px, which had stacked); it replaces the earlier 2026-12-23 decision that put
    the dashboard table in `.fit.wider` (M6.6b item 5). The task page's by-model table, which also holds a model name
    of any length and a locked-price text, sits in `div.fit.wider` and stacks at 80rem (1280px) or less (operator decision,
    2026-12-23). That ten-column
    table needs seven figure columns of about 700px, a date of about 110px, and a name and a price text of about 190px
    each; at 64rem the name got about 110px and ran to 16 lines. Only that one table uses `.fit.wider`. The stacking rules are
    written four times in `app.css` (the three `@container` blocks and the fallback below), the same declarations with a
    different box prefix; `TestStackingBlocksMatch` fails when they drift apart. The same table has
    different room beside the nav at 1024px, full width at 1440px, and in the dashboard's narrow column, which is why the
    query is on the box.
  - **No column is dropped.** Stacking keeps every column on the page, so nothing needs a second place to be reached. A new
    table follows the same shape; a table that would rather drop a column must say here where that column stays reachable.
  - **Never a scroll.** No table sits in an `overflow-x: auto` wrapper (the `.scroll` class is gone), and no rule sets
    `overflow-x: auto` or `scroll` on a table, a table part or a `.fit` box. Browsers without container queries (before
    Safari 16, Chrome 105 or Firefox 110) cannot measure the box, so a `@supports not (container-type: inline-size)` block
    gives them a fallback: every `.stack` table stacks at a viewport of 52rem (832px) or less, and shows as
    a table above that. This is not the behaviour from before D45, because the `.scroll` wrapper is gone (see "Known limits").
  - **A cell with several items.** A stacked cell is a grid of the label and the value, so a cell that holds more than one
    element (a figure and its note, several pills, a form and another) wraps them in one `.cell-items` box; the box stays
    one grid item. Without it the second item falls under the label column.
  - **Side padding in a flush card.** A stacked cell in a flush card carries the card's side padding above the phone width
    only; on a phone the card is padded already. The rule is scoped to "not a phone" inside the stacking block, never a
    reset under "a phone": a reset would apply to a table that has not stacked and would outrank the red inset of an expired
    directive row.
  - **Known limits.** Two cases can still widen the page, and the rule does not claim otherwise:
    1. In a browser without container queries (before Safari 16, Chrome 105 or Firefox 110), above 52rem, any table can be
       wider than its card and widen the page, because the fallback cannot measure the box: a `.fit.wide` or `.fit.wider`
       table can (the worst case is the ten-column by-model table, which needs about 80rem), and so can a plain `.fit` table (the
       review of M6.6b item 3 found the Account keys table too wide at viewport widths of about 833 to 900px). Below 52rem the
       fallback stacks every table. It is not fixed: stacking every table at every width would change how each flush card looks,
       and that needs a check in a browser without container queries.
    2. With JavaScript off, an open tooltip near the right edge can widen the page while it is open. `.tip` is `left: 0` and
       `width: max-content`, and only `app.js` sets `tip-left`.
  - Acceptance: at 1440, 1024, 768 and 320px, with long real data (a 120-character step name, a long task title, a long model
    name and the locked-price text), in a browser with container queries and with JavaScript on, no page under `/ui` scrolls sideways, on the page or inside a card. Tests in
    `internal/ui/no_scroll_test.go` fail on `class="scroll"`, on a `<table>` outside a `.fit` box, on `overflow-x: auto` or
    `scroll` on a table rule, on `white-space: nowrap` anywhere but `td.num` and `.date`, on a date printed without the
    `stamp` template, on a pill that uses `overflow-wrap: anywhere` or is not an inline-block, on a scope pill without the
    `scope` template, on stacking blocks that differ, on an unstacked table whose kept-whole pieces add up to more than
    its stacking width, on a fixed word printed in a cell that is not `td.short`, on a missing name-cell floor, and on a
    task by-model table outside `.fit.wider`, or the dashboard's tokens table outside `.fit.wide`; a browser run is the rest. The date scan
    finds a date by its cell (`td.when`), by the word "until" or "revoked" before it, or by a field name that
    `isDateField` lists (a name ending in `At` or `Until`, `ReviewBy`, `ReaffirmBy`, `Expires`, `When`, `Created`,
    `OldestReview`); a date printed under another name, in another cell, is not found, and the name goes in `isDateField`.

## Not in this design

- Dark mode.
- The browser key pages, browser key creation and first-run setup. The prototype shows them as proposals; each is its own issue in Later.
