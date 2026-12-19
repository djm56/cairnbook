-- Schema v12: accounts (#341, M6.6 phase B; docs/DESIGN.md §5.6.10, docs/CONTRACT.md §9 items 80-92).
-- Applied once, in its own transaction, by internal/store. Released migrations are never edited; a
-- change is a new numbered file. The statements add the users table and the account_events trail,
-- give api_keys an owner, and rebuild ui_sessions so a session may belong to a user or to a key.
-- The change is one way: DROP TABLE ui_sessions ends every web UI session at the upgrade (key
-- sessions do not carry over, DESIGN §5.6.10), and a v11 binary cannot read a v12 database, so going
-- back means restoring the backup taken before the upgrade (DESIGN §5.6.11). No key is changed and
-- no owner_id is filled: that is the first `cairnbook user add --admin`'s work.
-- Every timestamp is in the stored form of store/codec.go.

-- users: a person. username is shown as typed; username_fold is its ASCII lower case, which is what
-- must be unique, so Ana and ana collide. The password is an argon2id PHC string, and its three
-- parameters are kept as integers beside it so a stale hash is found with a query (DESIGN §5.6.2).
-- A user is disabled, never deleted. temp_expires_at is set while the stored hash is a one-time
-- password (DESIGN §5.6.7). failed_count, last_failed_at and locked_until are the timed lock;
-- run_failed_count and held_at are the hold, which only a password reset lifts (DESIGN §5.6.6).
CREATE TABLE users (
    id                INTEGER PRIMARY KEY,
    username          TEXT NOT NULL,
    username_fold     TEXT NOT NULL UNIQUE,
    password_hash     TEXT NOT NULL,
    hash_memory_kib   INTEGER NOT NULL,
    hash_iterations   INTEGER NOT NULL,
    hash_parallelism  INTEGER NOT NULL,
    role              TEXT NOT NULL CHECK (role IN ('admin','operator','viewer')),
    disabled_at       TEXT,
    must_change       INTEGER NOT NULL DEFAULT 0 CHECK (must_change IN (0,1)),
    temp_expires_at   TEXT,
    temp_consumed_at  TEXT,
    failed_count      INTEGER NOT NULL DEFAULT 0,
    last_failed_at    TEXT,
    locked_until      TEXT,
    run_failed_count  INTEGER NOT NULL DEFAULT 0,
    held_at           TEXT,
    created_by        INTEGER REFERENCES users(id),
    created_at        TEXT NOT NULL,
    updated_at        TEXT NOT NULL,
    password_changed_at TEXT NOT NULL
);

-- A key's owner. Null for a key made before the first admin exists; the first `user add --admin`
-- assigns every such key, revoked ones too.
ALTER TABLE api_keys ADD COLUMN owner_id INTEGER REFERENCES users(id);
CREATE INDEX api_keys_owner_id ON api_keys(owner_id);

-- ui_sessions is rebuilt: key_id becomes nullable and user_id is new. A row belongs to exactly one
-- of the two, a key session (the transition, retired at M8) or a user session (DESIGN §5.6.5).
DROP TABLE ui_sessions;
CREATE TABLE ui_sessions (
    token_hash    TEXT PRIMARY KEY,
    key_id        INTEGER REFERENCES api_keys(id),
    user_id       INTEGER REFERENCES users(id),
    created_at    TEXT NOT NULL,
    expires_at    TEXT NOT NULL,
    last_seen_at  TEXT NOT NULL,
    CHECK ((key_id IS NULL) <> (user_id IS NULL))
);
CREATE INDEX ui_sessions_expires_at ON ui_sessions(expires_at);
CREATE INDEX ui_sessions_last_seen_at ON ui_sessions(last_seen_at);
CREATE INDEX ui_sessions_key_id ON ui_sessions(key_id);
CREATE INDEX ui_sessions_user_id ON ui_sessions(user_id);

-- account_events: the audit trail of accounts (DESIGN §5.6.9). Append-only: the triggers below
-- refuse UPDATE and DELETE, as the price locks of migration 0011 do. detail is small JSON that
-- never holds a password, a key, a hash or a username typed at sign-in.
CREATE TABLE account_events (
    id             INTEGER PRIMARY KEY,
    occurred_at    TEXT NOT NULL,
    actor_kind     TEXT NOT NULL CHECK (actor_kind IN ('user','server','anonymous')),
    actor_user_id  INTEGER REFERENCES users(id),
    via_key_id     INTEGER REFERENCES api_keys(id),
    action         TEXT NOT NULL,
    target_user_id INTEGER REFERENCES users(id),
    target_key_id  INTEGER REFERENCES api_keys(id),
    remote_addr    TEXT,
    detail         TEXT NOT NULL DEFAULT '{}'
);

CREATE TRIGGER account_events_no_update BEFORE UPDATE ON account_events
BEGIN
    SELECT RAISE(ABORT, 'account_events is append-only');
END;

CREATE TRIGGER account_events_no_delete BEFORE DELETE ON account_events
BEGIN
    SELECT RAISE(ABORT, 'account_events is append-only');
END;

CREATE INDEX account_events_occurred_at ON account_events(occurred_at);
