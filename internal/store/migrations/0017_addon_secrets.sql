-- Schema v17: the provider key of an add-on, stored encrypted (docs/PLAN.md M6.8 item 3, DESIGN §8.1 and
-- §10.3). Applied once, in its own transaction. Released migrations are never edited; a change is a new
-- numbered file.
--
-- One new table and no change to any existing row. The upgrade is one way all the same: a v16 binary
-- refuses a v17 database (it is newer than that build), so going back means restoring the backup taken
-- before the upgrade, which loses what was stored here.
--
-- addon_secrets holds at most one secret for each add-on, the API key of the provider it calls. A backup
-- holds the whole database, so the key is never stored in clear text:
--   ciphertext  the key sealed with AES-256-GCM (internal/secretbox): a format byte, a 12-byte random nonce
--               and the ciphertext with its tag, authenticated for this add-on's key so that a value copied
--               to another row does not open. The encryption key is NOT in the database: it is a file
--               readable only by the service user, or a systemd credential (DEPLOY.md, Provider key).
--               After a restore onto a host without that key the value cannot be opened, the add-on is held
--               off and reported as needing the key again.
--   last4       the last four characters of the key, in clear text, for a key of 16 characters or more, and ''
--               for a shorter one. It is stored, not worked out on read, so the status can show it when the
--               ciphertext cannot be opened. It is the only part of the key kept in the clear, and it is what
--               the page shows afterwards anyway.
--   updated_by  the admin who last set the key; updated_at is in the stored form of the other times.
-- A row whose add-on no build registers is kept and ignored, as an addons row is. There is no foreign key to
-- addons: a key may be set before the add-on has a row there. Clearing the key deletes the row.
CREATE TABLE addon_secrets (
    addon_key  TEXT PRIMARY KEY,
    ciphertext BLOB NOT NULL CHECK (length(ciphertext) > 0),
    last4      TEXT NOT NULL DEFAULT '' CHECK (length(last4) <= 4),
    updated_by INTEGER REFERENCES users(id),
    updated_at TEXT NOT NULL
);
