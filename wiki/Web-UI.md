# Web UI

_Status as of 2026-12-08: the M5b design (Carbon 3, D39 and D40) is on `main` and on the central server; the operator's check ([M5B-UI-CHECK.md](https://github.com/djm56/cairnbook/blob/main/docs/M5B-UI-CHECK.md)) is next. As of 2026-12-14, this page also describes #319 to #324: the tasks list filters and paging, learning decision history and the learning page, the decision dialog, the directives list, page and dialog, the task tabs, and Settings. They are in review, not on the central server, and not yet checked in a browser; their check is [M6R1-UI-CHECK.md](https://github.com/djm56/cairnbook/blob/main/docs/M6R1-UI-CHECK.md). The screenshots come from a demo server with sample projects, `acme-web` and `acme-api`, and predate #319 to #324._

`cairnbook serve` serves the web UI at `/ui/`, from the same process and address as the API. The design is in [DESIGN.md §5.5](https://github.com/djm56/cairnbook/blob/main/docs/DESIGN.md#55-the-web-ui) and [WEB-UI-DESIGN.md](https://github.com/djm56/cairnbook/blob/main/docs/WEB-UI-DESIGN.md).

## Signing in

Open `/ui/` and paste a key:

- An **operator** key sees every page and makes every change: deciding on learnings, ratifying and retiring directives, and project settings.
- A **viewer** key sees every page and is refused every action. The forms are not shown, with one exception, confirmed by the operator on 2026-12-15: the Settings page's refresh choice, which saves only this browser's cookie ([Settings](#settings)).
- An **agent** key is refused.

The key is not kept in the browser; a session cookie is. Make a viewer key with `cairnbook key add --name NAME --scope viewer` ([Operations](Operations)).

Every page works without JavaScript. With it, these extras are added:

- **Ctrl K** or **⌘ K** opens a search palette.
- **?** opens the help on the page.
- Terms with a dotted underline show a tooltip.
- A learning's decision verbs, and a directive's code or title, open a dialog over the page ([Learnings](#learnings), [Directive page and dialog](#directive-page-and-dialog)).
- A task page's sections become tabs ([Tasks](#tasks)).
- The dashboard, the tasks list and a task page reload on the interval chosen in [Settings](#settings).

The pages also work at phone width, and every link below works without JavaScript.

On a desktop the content fills the width beside the nav column. The sign-in page is split into a picture and a form. An error page keeps the narrower width only when it is shown without the signed-in header, such as the page a signed-in user gets when a form could not be verified. Free text in cards, such as a brief, a journal entry or a close summary, keeps a readable line length; tables and code examples use the full width.

## Dashboard

What is waiting on you, and how the work is going. The top band counts:

- running tasks;
- proposed learnings, leaving out the deferred ones;
- proposed directives;
- blocked tasks;
- expired directives.

The ones waiting on you are tinted. A running task's project links to that project's tasks. With the script on, the dashboard reloads on the interval set in [Settings](#settings). Below the band:

- **Six months:** tasks closed as done, by month. A cairn marks each month in which a directive was ratified. The table under it gives every figure.
- **The last 30 days:** the share of criteria met, and the closes and high-impact mistakes.
- **Tokens, last 30 days:** a table of token use and cost by model, with a total row. A model with no price says "no price" in place of a cost. Built in M6.5 8d.

The **Prices** item in the nav, at `/ui/prices`, lists each model's price rows, newest first, and the models that have usage but no price. An operator adds a row there; a viewer sees the table and no form. Operators and viewers both see the nav item. Built in M6.5 8d; the operator's check of these pages is [M65-UI-CHECK.md](https://github.com/djm56/cairnbook/blob/main/docs/M65-UI-CHECK.md), still to do.

![The dashboard: six proposed learnings and one proposed directive waiting](https://raw.githubusercontent.com/djm56/cairnbook/main/docs/images/ui/dashboard.png)

## Tasks

Every task, newest first, filtered by project and status, and searched by words. Above the list:

- a project select and a status select;
- a search box, `q`: a task matches when its title or goal holds every word typed, ignoring case for ASCII letters only. `%` and `_` match themselves;
- a Clear link, shown while any filter is set.

The list pages 20 to a page, with numbered links at the foot. A page past the end says so, with a link back to page 1. Each row's project links to the tasks list for that project. Each row names the counts of its close record: lessons, mistakes and learnings. A count of zero is left out. Each count links to its section of the task page.

![The tasks list](https://raw.githubusercontent.com/djm56/cairnbook/main/docs/images/ui/tasks.png)

A task's page has six tabs, in this order:

- **Overview:** the brief (goal, criteria and key files), the "Facts" panel, and the next action;
- **Steps:** with the current one marked;
- **Journal:** newest first;
- **Learnings:** the learnings proposed with the task, then the lessons and mistakes of its close record;
- **Close:** the outcome, summary and deliverables of a closed task;
- **Tokens:** the task's token use by step and by model, with the cost, the price the task locked for each model and the day it was locked. Built in M6.5 8d; the operator's check of it is still to do.

Without JavaScript the six sections stack under a nav of links to each. With the script the nav is a row of tabs. The URL's hash picks the tab, so a link to `#journal` opens the Journal tab. A click, or the arrow keys, Home and End, switches tabs and does not add a history entry.

![An active task: step 2 of 4, with a note in the journal](https://raw.githubusercontent.com/djm56/cairnbook/main/docs/images/ui/task-active.png)

A closed task's **close record** is spread over three tabs. The Close tab holds the outcome, the summary and the deliverables. The Learnings tab holds **Learnings from this task**, each linked to its project's Learnings page, then the lessons and mistakes. The criteria results are in the brief, on the Overview tab.

The header links to the close record, with its lesson and mistake counts, and, when the task has learnings, to the Learnings tab with their count. Its project name links to that project's tasks. Each learning in "Learnings from this task" has its own anchor, and a learning's Task link on the learnings page opens at it. The closed-task screenshot is on [Learnings-Review](Learnings-Review#1-agents-propose-learnings).

## Learnings

What agents propose to keep, per project or across all of them, filtered by status, kind, category and project. The list pages 20 to a page, and a Clear link shows while a filter is set. Each proposed learning shows the newest suggested decision, and an operator's decide form that starts on it. A learning's Task link opens its task at that learning. [Learnings-Review](Learnings-Review) covers the whole review, with screenshots.

For an operator, a learning's verbs show in a row: **Accept**, **Reject**, **Defer** and **Supersede**. On the lists they show only on a proposed learning. On a learning's own page they show whatever its status, with no verb for the status it already has, and **Defer** only while it is proposed. A viewer sees none.

- **Without JavaScript**, each verb is a link to the learning's page, with the decision already chosen.
- **With the script**, a click opens one dialog over the page with the decide form: the status, a note, the superseded-by field for Supersede or the until field for Defer, and the warning when the learning is a source of a directive. Esc or Cancel closes it, and focus returns to the link. The a, r and d keys open it on a card.

A decision returns to the list it came from, with its filters and page.

### Learning page

Click a learning's title to open its page. It shows the learning, then **Decisions**: every decision made on it, oldest first, each with who decided, when, its status, its note, and the learning that superseded it. A deferral shows its day. A decision recorded before history was kept shows the latest decision made then, and the directive that applied it.

An operator decides again from the form on this page. A decision on a learning that is not proposed needs a note that says why; the earlier decisions stay in the list. A learning is deferred only while it is proposed.

A row marked "inferred" is a deduction. It may be wrong, because a learning can have been applied by hand before a directive was ratified. A learning that is the source of a directive says so, and a decision on it does not change the directive.

## Directives

The rules agents read before they start. The page shows:

- the active and expired counts;
- the earliest review date;
- the drafts agents have proposed, under "Proposed".

The directives list is one row for each directive: its code, title, scope, state and review-by day. It pages 20 to a page, and a Clear link shows while a filter is set. A notice says when the list has been cut short. The rule itself is not in the row.

"Ratify a directive" opens an empty ratify form. "Open in the ratify form" opens one filled from a draft. The form has a length meter against an 800-character budget. An operator can retire a directive; the form asks for a confirm tick first.

### Directive page and dialog

The code or the title of a directive opens its page, `/ui/directives/{code}`. It shows the directive in full, whether it is active, expired or retired, with its source: a learning, which links to its page, or a proposal. An operator sees the reaffirm form, with a review-by date, and the retire form on a directive that is not retired. Retiring is final; to keep a rule, reaffirm it instead. The page does not yet show the history of reaffirmations and retirements.

With the script, a click on the code or the title opens the same detail in a dialog, with the same forms. Esc or Close closes it, and focus returns to the link. A click outside the dialog does not close it, so a date you have typed is not lost. Without the script the link opens the page.

![The Directives page after ratifying D-0001 from a proposal](https://raw.githubusercontent.com/djm56/cairnbook/main/docs/images/ui/directives.png)

## Projects

Each project as a card, counting the close-policy switches it has on. A project is created by its first agent call. Its settings page (operator only) sets:

- the display name;
- whether parallel tasks are allowed;
- the five close-policy switches.

## Settings

Settings, at `/ui/settings`, is for this browser only. It has one choice, **Refresh pages**: Off (the default), 15, 30 or 60 seconds. The choice is kept in a cookie called `cb_refresh`, not on the server, so another browser keeps its own. Operators and viewers both have it (for viewers, confirmed by the operator on 2026-12-15), and signing out leaves it as it is. Saving says "Saved."

With the script on, these pages reload on the chosen interval:

- the dashboard;
- the tasks list;
- a task page.

Other pages never reload. A reload keeps the page's URL and hash, so the task tab you are on stays open.

A reload is skipped, and the next interval tried, while:

- a field on the page has focus, or differs from its default;
- a dialog is open;
- the page is hidden. A hidden page waits, and when it is shown again a full interval runs before the next reload.

Without the script, the choice still saves and nothing reloads.

## Search

Every task, event, learning, directive, note, lesson and mistake, across projects, with full-text matching. Tick kinds to narrow it.

![Search for "contrast": a learning and a task](https://raw.githubusercontent.com/djm56/cairnbook/main/docs/images/ui/search.png)

## On a phone

The navigation moves to the top as rows of links, and the panels stack.

<img src="https://raw.githubusercontent.com/djm56/cairnbook/main/docs/images/ui/dashboard-phone.png" alt="The dashboard at phone width" width="320">

## For a server other machines reach

The proxy, cookie and rate-limit rules are in [DEPLOY.md](https://github.com/djm56/cairnbook/blob/main/docs/DEPLOY.md) and [Install-Server](Install-Server).
