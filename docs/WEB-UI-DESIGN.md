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

## Proposed rules for forms, Admin pages and wide data (M6.6b)

*In the scope of M6.6b, operator-approved 2026-12-22; not built. See PLAN D45 / M6.6b.* The form, Admin-card and section-nav rules
below are in the scope of M6.6b, and their final wording is written by M6.6b item 5. The rule
"No horizontal scrolling at any width (D45)" is built (M6.6b item 3). Nothing else in the
sections above changes until M6.6b is built. The facts are those of PLAN M6.6b, read from `internal/ui/static/app.css`
and the templates on `main` at `60dc436`; "not measured" means the check needs a browser.

- **Forms: one spacing rule for label and field siblings.** *In the scope of M6.6b, operator-approved 2026-12-22; final wording written by M6.6b item 5; not built. See PLAN D45 / M6.6b.*
  A label and its field have one shared gap, and the last field has one gap before the action button. The rule is made once
  in the CSS, not page by page. The cause today: `label` carries the bottom margin (`--cb-space-4`, `app.css:132`), inputs a small
  top margin (`--cb-space-1`, `app.css:133-134`), and `button` has none (`app.css:145-152`). With sibling labels the margin falls
  between a label and its own field, and the last field touches the button (by the CSS; not measured). Acceptance: on every page
  with a form the gap from the last field to its button is at least `--cb-space-4`, at desktop and at 320px, with and without the script.
- **Admin cards: each table, facts list and form sits in a card.** *In the scope of M6.6b, operator-approved 2026-12-22; final wording written by M6.6b item 5; not built. See PLAN D45 / M6.6b.*
  Every Admin table, facts list and form is inside a card (`main > section, .card`, `app.css:91`), as the "Your keys" section of
  the account page is. Today the Admin tables sit in a bare `div.fit` under `main`, and the facts list of `admin_user.html` and
  the form of `account_password.html` have no card.
- **Admin section nav: the current page is marked from `aria-current`.** *In the scope of M6.6b, operator-approved 2026-12-22; final wording written by M6.6b item 5; not built. See PLAN D45 / M6.6b.*
  The Admin links are a section nav in a white block, and the current page shows the blaze or an equivalent mark, drawn from
  `aria-current` so it needs no script (see Wayfinding). The template already sets `aria-current` (`layout.html:174-178`); no CSS
  rule styles it for `.admin-nav` (`app.css:417`). Leave room for further pages.
- **No horizontal scrolling at any width (D45).** *Adopted 2026-12-22 (operator-approved); built in M6.6b item 3. The browser check at 1440, 1024, 768 and 320px is still to do. Two known limits, listed under "Known limits" below, are the exceptions to "no page scrolls sideways".*
  - **Text wraps onto more lines.** `main` and the nav column set `overflow-wrap: anywhere`, so a long unbroken token (a
    120-character step name, a key, a long model name) breaks instead of widening its box. A name or id cell (`td.id`) wraps like
    any text, above a 12-character floor (below). A status pill (`.pill`) wraps too ("locked until 2026-11-03 10:00 UTC" on two lines), never wider than its box.
    A pill, a date cell (`td.when`) and a cell that holds one fixed word (`td.short`: the dashboard's Priority, a key's
    scope on the Account and Admin keys pages, a user's role on Admin users) use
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
    "operat" / "or" and the key name "qaagent" split too (QA re-verify 1 of M6.6b item 3). Two rules close it. A cell
    that prints a fixed word is `td.short`; `TestShortWordCellsAreMarked` lists those values (scope, role, priority)
    and fails if one is printed in a cell without the class. A name or id cell (`td.id` that is neither `.when` nor
    `.short`) carries a floor, `min-width: 12ch` on its content box (about 101px), so a name, or a piece of one between
    hyphens, of up to 12 characters is never split ("qaagent", "donovan-" / "laptop"); a longer unbroken piece may
    still break. The floor is on the content box so a flush card's 24px edge padding does not eat into it.
    `TestUnstackedTablesFitTheirBox` counts the floor and each fixed word, so a table that could fit only by splitting
    one fails. The title and free-text cells have no floor: a long text has the most room to give.
  - **Figures and days keep their shape.** A figure or cost (`td.num`) holds one line (`white-space: nowrap`, tabular
    figures); only its muted note ("+ 2 with no price") may wrap. A date or time is printed by the `stamp` template in
    `layout.html`, which puts the day ("2026-12-22") in a `span.date` held on one line, so it never splits at a hyphen, and
    lets the time and "UTC" wrap after it. The whole stamp sits in one `span.stamp`, so a stacked cell keeps one value.
    Only the day is held, about 84px in the mono cells: holding the whole "2026-12-22 10:00 UTC" (about 190px) on one line
    made the Account keys table, with two of them, wider than its box for boxes of about 577 to 606px. The `stamp` template
    prints every date a page shows as text, in a table or not: every date cell, the "locked until", "deferred until",
    "until" and "revoked" texts, and the dates in the facts lists, journals and notes (a task's Opened to Updated, a
    directive's Ratified, Review by and Retired, a decision's or suggestion's time, a project's Created and Last seen,
    a one-time password's expiry). A date in a form field's value is not printed text and is left as it is. A header (`th`) never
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
    figures or forms (Tokens by step, the dashboard's token table, prices, keys, the audit trail) sits in
    `div.fit.wide` and stacks at 64rem (1024px) or less. The ten-column Tokens by-model table, which also holds a model name
    of any length and a locked-price text, sits in `div.fit.wider` and stacks at 80rem (1280px) or less (operator decision,
    2026-12-23). Its seven figure columns need about 700px, its date about 110px, and a name and a price text about 190px
    each; at 64rem the name got about 110px and ran to 16 lines. Only that table uses `.fit.wider`. The stacking rules are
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
    1. In a browser without container queries (before Safari 16, Chrome 105 or Firefox 110), above 52rem, a `.fit.wide` or
       `.fit.wider` table can be wider than its card and widen the page. The worst case is the ten-column by-model table,
       which needs about 80rem. Below 52rem the fallback stacks it.
    2. With JavaScript off, an open tooltip near the right edge can widen the page while it is open. `.tip` is `left: 0` and
       `width: max-content`, and only `app.js` sets `tip-left`.
  - Acceptance: at 1440, 1024, 768 and 320px, with long real data (a 120-character step name, a long task title, a long model
    name and the locked-price text), in a browser with container queries and with JavaScript on, no page under `/ui` scrolls sideways, on the page or inside a card. Tests in
    `internal/ui/no_scroll_test.go` fail on `class="scroll"`, on a `<table>` outside a `.fit` box, on `overflow-x: auto` or
    `scroll` on a table rule, on `white-space: nowrap` anywhere but `td.num` and `.date`, on a date printed without the
    `stamp` template, on a pill that uses `overflow-wrap: anywhere` or is not an inline-block, on a scope pill without the
    `scope` template, on stacking blocks that differ, on an unstacked table whose kept-whole pieces add up to more than
    its stacking width, on a fixed word printed in a cell that is not `td.short`, on a missing name-cell floor, and on a
    by-model table outside `.fit.wider`; a browser run is the rest.

## Not in this design

- Dark mode.
- The browser key pages, browser key creation and first-run setup. The prototype shows them as proposals; each is its own issue in Later.
