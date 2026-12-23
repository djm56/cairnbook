-- Schema v14: a project can be archived (docs/CONTRACT.md §9 item 107, PLAN M6.7 item 3). Applied
-- once, in its own transaction. Released migrations are never edited; a change is a new numbered file.
--
-- archived_at is the UTC time an admin archived the project, in the stored form of the other times,
-- or NULL for a project that is not archived (every existing row). An archived project is hidden from
-- the project lists and the navigation; no row of it is changed, moved or deleted, and unarchiving
-- sets the column back to NULL. This is a separate file from 0013 (the redact) on purpose: the two
-- changes have nothing in common, and 0013 had already been pushed for review when this one was made.
-- The column is nullable with no default, so SQLite adds it without rewriting the table.
ALTER TABLE projects ADD COLUMN archived_at TEXT;
