# Web UI

_Status as of 2026-12-08: the M5b design (Carbon 3, D39 and D40) is on `main` and on the central server; the operator's check ([M5B-UI-CHECK.md](https://github.com/djm56/cairnbook/blob/main/docs/M5B-UI-CHECK.md)) is next. The screenshots come from a demo server with sample projects, `acme-web` and `acme-api`._

`cairnbook serve` serves the web UI at `/ui/`, from the same process and address as the API. The design is in [DESIGN.md §5.5](https://github.com/djm56/cairnbook/blob/main/docs/DESIGN.md#55-the-web-ui) and [WEB-UI-DESIGN.md](https://github.com/djm56/cairnbook/blob/main/docs/WEB-UI-DESIGN.md).

## Signing in

Open `/ui/` and paste a key:

- An **operator** key sees every page and makes every change: deciding on learnings, ratifying and retiring directives, and project settings.
- A **viewer** key sees every page and is refused every action. The forms are not shown.
- An **agent** key is refused.

The key is not kept in the browser; a session cookie is. Make a viewer key with `cairnbook key add --name NAME --scope viewer` ([Operations](Operations)).

Every page works without JavaScript. With it, three extras are added:

- **Ctrl K** or **⌘ K** opens a search palette.
- **?** opens the help on the page.
- Terms with a dotted underline show a tooltip.

The pages also work at phone width, and every link below works without JavaScript.

On a desktop the content fills the width beside the nav column. The sign-in page is split into a picture and a form. An error page keeps the narrower width only when it is shown without the signed-in header, such as the page a signed-in user gets when a form could not be verified. Free text in cards, such as a brief, a journal entry or a close summary, keeps a readable line length; tables and code examples use the full width.

## Dashboard

What is waiting on you, and how the work is going. The top band counts:

- running tasks;
- proposed learnings, leaving out the deferred ones;
- proposed directives;
- blocked tasks;
- expired directives.

The ones waiting on you are tinted. A running task's project links to that project's tasks. Below the band:

- **Six months:** tasks closed as done, by month. A cairn marks each month in which a directive was ratified. The table under it gives every figure.
- **The last 30 days:** the share of criteria met, and the closes and high-impact mistakes.

![The dashboard: six proposed learnings and one proposed directive waiting](https://raw.githubusercontent.com/djm56/cairnbook/main/docs/images/ui/dashboard.png)

## Tasks

Every task, newest first, filtered by project and status. Each row's project links to the tasks list for that project. Each row names the counts of its close record: lessons, mistakes and learnings. A count of zero is left out. Each count links to its section of the task page.

![The tasks list](https://raw.githubusercontent.com/djm56/cairnbook/main/docs/images/ui/tasks.png)

A task's page has:

- its steps, with the current one marked;
- the journal, newest first;
- the brief: goal, criteria and key files;
- a "Facts" panel.

![An active task: step 2 of 4, with a note in the journal](https://raw.githubusercontent.com/djm56/cairnbook/main/docs/images/ui/task-active.png)

A closed task also has:

- its **close record**: the outcome, summary, criteria results, lessons, mistakes and deliverables. It comes before the journal;
- **Learnings from this task**, each linked to its project's Learnings page.

The header links to both, with their counts. Its project name links to that project's tasks. Each learning in "Learnings from this task" has its own anchor, and a learning's Task link on the learnings page opens at it. The closed-task screenshot is on [Learnings-Review](Learnings-Review#1-agents-propose-learnings).

## Learnings

What agents propose to keep, per project or across all of them, filtered by status, kind and category. Each proposed learning shows the newest suggested decision, and an operator's decide form that starts on it. A learning's Task link opens its task at that learning. [Learnings-Review](Learnings-Review) covers the whole review, with screenshots.

## Directives

The rules agents read before they start. The page shows:

- the active and expired counts;
- the earliest review date;
- the drafts agents have proposed, under "Proposed".

"Ratify a directive" opens an empty ratify form. "Open in the ratify form" opens one filled from a draft. The form has a length meter against an 800-character budget. An operator can retire a directive; the form asks for a confirm tick first.

![The Directives page after ratifying D-0001 from a proposal](https://raw.githubusercontent.com/djm56/cairnbook/main/docs/images/ui/directives.png)

## Projects

Each project as a card, counting the close-policy switches it has on. A project is created by its first agent call. Its settings page (operator only) sets:

- the display name;
- whether parallel tasks are allowed;
- the five close-policy switches.

## Search

Every task, event, learning, directive, note, lesson and mistake, across projects, with full-text matching. Tick kinds to narrow it.

![Search for "contrast": a learning and a task](https://raw.githubusercontent.com/djm56/cairnbook/main/docs/images/ui/search.png)

## On a phone

The navigation moves to the top as rows of links, and the panels stack.

<img src="https://raw.githubusercontent.com/djm56/cairnbook/main/docs/images/ui/dashboard-phone.png" alt="The dashboard at phone width" width="320">

## For a server other machines reach

The proxy, cookie and rate-limit rules are in [DEPLOY.md](https://github.com/djm56/cairnbook/blob/main/docs/DEPLOY.md) and [Install-Server](Install-Server).
