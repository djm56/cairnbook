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
- **Phone:** the nav becomes a top bar, and tables become stacked rows with their labels (`table.stack`, a `data-label` on each cell). No sideways scroll at 320px.
- **One primary action per screen.** The viewer sees the same layout with no action forms (D24).

## Not in this design

- Dark mode.
- The browser key pages, browser key creation and first-run setup. The prototype shows them as proposals; each is its own issue in Later.
