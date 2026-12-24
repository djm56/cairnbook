-- Schema v15: add-ons (docs/CONTRACT.md §9 item 93, PLAN M6.8 item 1 and D49, DESIGN §10.3). Applied
-- once, in its own transaction. Released migrations are never edited; a change is a new numbered file.
--
-- One new table, no change to any existing row. An add-on is compiled into the binary and registered at
-- start (internal/addons); this table holds only what an admin chose about it. A row is written the first
-- time an admin turns an add-on on or saves its settings, so an add-on with no row is off: off is the default.
-- The change is one way all the same: a v14 binary refuses a v15 database (it is newer than that build),
-- so going back means restoring the backup taken before the upgrade, which loses what was chosen here.
--
-- key is the add-on's key as the binary registers it. A row whose key no build registers is kept, ignored
-- and reported (it is not an error): the add-on may have been removed from this build or not yet added.
-- Turning an add-on off sets enabled to 0 and keeps the row and its settings.
-- settings is a JSON object of the add-on's non-secret settings; a secret is never stored here.
-- updated_by is the admin who last changed the row, and updated_at is in the stored form of the other times.
CREATE TABLE addons (
    key        TEXT PRIMARY KEY,
    enabled    INTEGER NOT NULL DEFAULT 0 CHECK (enabled IN (0,1)),
    settings   TEXT NOT NULL DEFAULT '{}' CHECK (json_valid(settings) AND json_type(settings) = 'object'),
    updated_by INTEGER REFERENCES users(id),
    updated_at TEXT NOT NULL
);
