# Web UI

_Status as of 2026-12-08: the M5b design (Carbon 3, D39 and D40) is on `main` and on the central server; the operator's check ([M5B-UI-CHECK.md](https://github.com/djm56/cairnbook/blob/main/docs/M5B-UI-CHECK.md)) is next. As of 2026-12-14, this page also describes #319 to #324: the tasks list filters and paging, learning decision history and the learning page, the decision dialog, the directives list, page and dialog, the task tabs, and Settings. They are in review, not on the central server, and not yet checked in a browser; their check is [M6R1-UI-CHECK.md](https://github.com/djm56/cairnbook/blob/main/docs/M6R1-UI-CHECK.md). The screenshots come from a demo server with sample projects, `acme-web` and `acme-api`, and predate #319 to #324._

`cairnbook serve` serves the web UI at `/ui/`, from the same process and address as the API. The design is in [DESIGN.md §5.5](https://github.com/djm56/cairnbook/blob/main/docs/DESIGN.md#55-the-web-ui) and [WEB-UI-DESIGN.md](https://github.com/djm56/cairnbook/blob/main/docs/WEB-UI-DESIGN.md).

## Signing in

Open `/ui/` and sign in with a username and a password. A server admin makes the first user with `cairnbook user add --admin` on the server ([Operations](Operations)). A user's role sets what they may do:

- An **operator** sees every page and makes every change: deciding on learnings, ratifying and retiring directives, and project settings.
- A **viewer** sees every page and is refused every action. The forms are not shown, with two exceptions: the Settings page's refresh choice, which saves only this browser's cookie ([Settings](#settings)), confirmed by the operator on 2026-12-15; and the viewer's own password change and own `viewer` keys on the account page ([Account](#account)).
- An **admin** holds the operator's powers too.

**The key form (a transition).** The sign-in page still has a key form, which posts to its own route, `POST /ui/signin/key`. Paste an operator or viewer key there. An agent key is refused. The key form is kept until M8, when it is retired. A key session has the role of its key's scope, and it cannot change a password or make or revoke keys.

Neither the password nor the key is kept in the browser; a session cookie is. Make a viewer key with `cairnbook key add --name NAME --scope viewer --owner USERNAME` ([Operations](Operations)), or make one yourself on the account page.

### Account

A signed-in user's own page is at `/ui/account`. It has:

- **Change password.** Give the current password and the new one twice. A right change ends the user's other sessions. A user whose password was set by an admin's reset, or by `--generate`, must change it at the first sign-in, and is sent to the change form first; that forced change takes no current password.
- **Own keys.** Give a label and a scope that the user's role allows, and the page shows the new key once, and never again. The list shows only the user's own keys, and each has a revoke button. A revoked key is refused at its next call.

A key session sees a note to sign in with a password instead. Both forms have a CSRF check, and the sign-in forms share a per-address throttle. The design is in [DESIGN.md §5.6](https://github.com/djm56/cairnbook/blob/main/docs/DESIGN.md).

### Admin

An admin signed in with a password sees an **Admin** item in the top nav, with three pages. Nobody else reaches them: an operator or viewer session gets `403`, and so does a session made with a key, of any scope, since admin actions need a password session.

- **Users** (`/ui/admin/users`). Every user, with a link to each and a form to make a user (a name and a role). A new user, and a user whose password is reset, gets a one-time password, shown once on the page that makes it and never again; give it to the user, who has 24 hours to sign in with it, once, and must then set a new password. On a user's page an admin changes the role, disables or enables the user, or resets the password, which also lifts a hold or a lock on the account. A disable, an enable and a reset each need a ticked box; a role change does not. A disable revokes the user's keys; a role change revokes the keys the new role does not allow; both end the user's sessions. The last enabled admin cannot be disabled or demoted, and an admin cannot reset their own password here: use the account page.
- **Keys** (`/ui/admin/keys`). Every key with its owner, its last-used time and whether it is revoked. An admin revokes any key, or moves one to another user's name, as far as that user's role allows. A move does not change the key's value: whoever held it can still use it, and can sign in to the UI with it again, and what they then do is recorded against the new owner. A move ends the key's open web sessions. To cut the previous holder off, revoke the key and make a new one.
- **Projects** (`/ui/admin/projects`). Every project, archived ones included, each with an Archive button (it needs a ticked box) or an Unarchive button. An archived project is hidden from the project menu and lists and is kept whole. Its tasks leave the Tasks page unless the project is named in the address (`/ui/tasks?project=<name>`).
- **Redact** (`/ui/admin/redact`). Find text that should not have been stored, tick the places, and replace it with `[redacted]`. [Operations, Redacting a secret](Operations#redacting-a-secret) has the steps and what it does not reach (old backups, a file used before the upgrade).
- **Add-ons** (`/ui/admin/addons`). The features built into the server, each off until you turn it on, with its description, whether it makes network calls, its background job, an on and off switch, and a form for its settings if it has any. The page shows whether each is on and **active** (an add-on that is on but whose stored provider key cannot be opened is "on, not active: needs key"). This version has one built in, the **AI review**, off until you turn it on: its settings form, the projects it may read (each off until ticked, with a privacy notice) and a write-only provider key form (shown as `not_set`, `set` or `needs_key`, with the last four characters) are on its card. Its job, "Review run", is shown on the card; it makes calls to the provider only while the add-on is on (PR #408, merged 2026-12-31). Turning an add-on off keeps its settings and data. Started with `CAIRNBOOK_ADDONS=off`, the server shows every add-on as forced off and refuses a change; [DEPLOY.md, Add-ons](https://github.com/djm56/cairnbook/blob/main/docs/DEPLOY.md#add-ons) says how to set it. Every change is in the audit trail, with no setting's value in it.
- **Audit trail** (`/ui/admin/events`). Every account event, newest first, 20 to a page, redacts and archives included.

The pages work without JavaScript, and every form has a CSRF check. The phone-width layout of these three pages is checked by tests of the markup and the CSS rules only; it has not yet been checked in a browser.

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

Every task of the projects that are not archived, newest first, filtered by project and status, and searched by words. The tasks of an archived project are left out unless the project is named: open `/ui/tasks?project=<name>`, or use the [Search](#search) page, which still finds them (this page's title-and-goal box does not). Above the list:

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

What agents propose to keep, per project or across all of them, filtered by status, kind, category and project. The list pages 20 to a page, and a Clear link shows while a filter is set. Each proposed learning shows the newest suggested decision, and an operator's decide form that starts on it. A learning's Task link opens its task at that learning. A proposed learning whose text looks like a key, a token or a private key carries a **held back from AI review** pill: the AI review (M6.8, whose review run is built, PR #408) will not read it. The mark is computed from the text each time, and it is a pattern check, so it misses secrets and can mark text that is not one. If the secret is real, rotate it and use Admin > Redact. Built in [PR #380](https://github.com/djm56/cairnbook/pull/380), merged. [Learnings-Review](Learnings-Review) covers the whole review, with screenshots.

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
