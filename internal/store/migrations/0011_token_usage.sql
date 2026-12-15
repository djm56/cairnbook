-- Schema v11: token usage and the per-task price lock (#325, M6.5 phase 8b; docs/DESIGN.md §3.8,
-- docs/CONTRACT.md §9 items 64-79). Applied once, in its own transaction, by internal/store.
-- Released migrations are never edited; a change is a new numbered file. The statements add three
-- tables, their indexes and their triggers. No existing table, row or trigger is changed, but a
-- v10 binary cannot read a v11 database, so going back means restoring the backup taken before
-- the upgrade.

-- model_prices: one row for each price the operator set. Append-only: a price is corrected by
-- adding a row, never by editing one, so the cost shown at any past time can be rebuilt.
-- model is the exact model name. effective_from is a UTC calendar day, YYYY-MM-DD, so text order is
-- day order. Each price is an integer count of nano-US dollars for one token, 0 to 10,000,000
-- (CONTRACT §8, ModelPriceSet): exact, and a SUM over them in SQL is never needed, since a read
-- sums the token counts and the store multiplies (DESIGN §3.8). set_by is the operator's name and set_at
-- is server time in the stored form of store/codec.go.
CREATE TABLE model_prices (
    id                    INTEGER PRIMARY KEY,
    model                 TEXT NOT NULL,
    effective_from        TEXT NOT NULL
                            CHECK (effective_from GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9]'),
    input_price           INTEGER NOT NULL CHECK (input_price BETWEEN 0 AND 10000000),
    output_price          INTEGER NOT NULL CHECK (output_price BETWEEN 0 AND 10000000),
    cache_read_price      INTEGER NOT NULL CHECK (cache_read_price BETWEEN 0 AND 10000000),
    cache_write_5m_price  INTEGER NOT NULL CHECK (cache_write_5m_price BETWEEN 0 AND 10000000),
    cache_write_1h_price  INTEGER NOT NULL CHECK (cache_write_1h_price BETWEEN 0 AND 10000000),
    set_by                TEXT NOT NULL,
    set_at                TEXT NOT NULL
);

-- The price in force for a model on a day is the row with the latest effective_from on or before
-- it, the highest id on a tie: this index finds it, and the model's latest price day, in one seek.
CREATE INDEX idx_model_prices_model ON model_prices (model, effective_from, id);

CREATE TRIGGER model_prices_no_update BEFORE UPDATE ON model_prices
BEGIN
    SELECT RAISE(ABORT, 'model_prices is append-only');
END;

CREATE TRIGGER model_prices_no_delete BEFORE DELETE ON model_prices
BEGIN
    SELECT RAISE(ABORT, 'model_prices is append-only');
END;

-- task_price_locks: the price a task uses for a model, for good (the operator's requirement: a
-- later price never changes a price already used). One row for each (task, model), made by the
-- server when usage of the model is first attributed to the task, or, for a model that had no price
-- then, by the ModelPriceSet that adds its first price. Append-only: a lock is never changed or
-- removed, and a wrong lock is not corrected in v1 (DESIGN §3.8, "No re-lock in v1").
-- locked_by is <project>:<agent> of the report that made the lock, or the operator's name when
-- adding a price made it.
CREATE TABLE task_price_locks (
    id         INTEGER PRIMARY KEY,
    task_id    TEXT NOT NULL REFERENCES tasks(id),
    model      TEXT NOT NULL,
    price_id   INTEGER NOT NULL REFERENCES model_prices(id),
    locked_at  TEXT NOT NULL,
    locked_by  TEXT NOT NULL,
    UNIQUE (task_id, model)
);

CREATE INDEX idx_task_price_locks_price ON task_price_locks (price_id);

CREATE TRIGGER task_price_locks_no_update BEFORE UPDATE ON task_price_locks
BEGIN
    SELECT RAISE(ABORT, 'task_price_locks is append-only');
END;

CREATE TRIGGER task_price_locks_no_delete BEFORE DELETE ON task_price_locks
BEGIN
    SELECT RAISE(ABORT, 'task_price_locks is append-only');
END;

-- token_usage: one row for each model message id (CONTRACT §4, usage_report). It holds counts and
-- ids only, never transcript text. message_id is unique over every project and session, so a copy
-- of a message in a resumed session is never a second row. task_id and step_id are set by the
-- server when the id is first reported and never move; both are null for usage with no active task.
-- price_id is set only on a row with no task (it is that row's own price; an attributed row uses
-- its task's lock) and, once set, never changes. Each count is 0 to 1,000,000,000. occurred_at is
-- the message's own time and recorded_at the server's, both in the stored form of store/codec.go.
CREATE TABLE token_usage (
    id                     INTEGER PRIMARY KEY,
    project                TEXT NOT NULL REFERENCES projects(name),
    session_id             TEXT NOT NULL,
    message_id             TEXT NOT NULL UNIQUE,
    model                  TEXT NOT NULL,
    agent_id               TEXT,
    agent_type             TEXT,
    harness                TEXT NOT NULL,
    task_id                TEXT REFERENCES tasks(id),
    step_id                INTEGER REFERENCES steps(id),
    price_id               INTEGER REFERENCES model_prices(id),
    input_tokens           INTEGER NOT NULL CHECK (input_tokens BETWEEN 0 AND 1000000000),
    output_tokens          INTEGER NOT NULL CHECK (output_tokens BETWEEN 0 AND 1000000000),
    cache_read_tokens      INTEGER NOT NULL CHECK (cache_read_tokens BETWEEN 0 AND 1000000000),
    cache_write_5m_tokens  INTEGER NOT NULL CHECK (cache_write_5m_tokens BETWEEN 0 AND 1000000000),
    cache_write_1h_tokens  INTEGER NOT NULL CHECK (cache_write_1h_tokens BETWEEN 0 AND 1000000000),
    occurred_at            TEXT NOT NULL,
    recorded_at            TEXT NOT NULL,
    recorded_by            TEXT NOT NULL,
    CHECK (price_id IS NULL OR task_id IS NULL)
);

CREATE INDEX idx_token_usage_project_time ON token_usage (project, occurred_at);
CREATE INDEX idx_token_usage_task ON token_usage (task_id);
CREATE INDEX idx_token_usage_step ON token_usage (step_id);
CREATE INDEX idx_token_usage_model ON token_usage (model);

-- A row's task must be in the row's project, as migration 0003 does for events. A task that does
-- not exist is left to the foreign key on task_id.
CREATE TRIGGER token_usage_project_matches_task BEFORE INSERT ON token_usage
WHEN NEW.task_id IS NOT NULL
 AND EXISTS (SELECT 1 FROM tasks WHERE id = NEW.task_id AND project IS NOT NEW.project)
BEGIN
    SELECT RAISE(ABORT, 'token usage project differs from the project of its task');
END;

-- A row's step must be one of its task's own steps (CONTRACT §9 item 77). A step with no task is
-- refused too: the step could not be one of the task's.
CREATE TRIGGER token_usage_step_belongs_to_task BEFORE INSERT ON token_usage
WHEN NEW.step_id IS NOT NULL
 AND NOT EXISTS (SELECT 1 FROM steps WHERE id = NEW.step_id AND task_id IS NEW.task_id)
BEGIN
    SELECT RAISE(ABORT, 'token usage step does not belong to the task of the row');
END;

-- What a row is, and where it was attributed, never moves (CONTRACT §9 item 67): only its counts
-- and, once, its price_id may change.
CREATE TRIGGER token_usage_identity_fixed BEFORE UPDATE ON token_usage
WHEN OLD.project IS NOT NEW.project
  OR OLD.session_id IS NOT NEW.session_id
  OR OLD.message_id IS NOT NEW.message_id
  OR OLD.model IS NOT NEW.model
  OR OLD.agent_id IS NOT NEW.agent_id
  OR OLD.agent_type IS NOT NEW.agent_type
  OR OLD.harness IS NOT NEW.harness
  OR OLD.task_id IS NOT NEW.task_id
  OR OLD.step_id IS NOT NEW.step_id
  OR OLD.occurred_at IS NOT NEW.occurred_at
  OR OLD.recorded_at IS NOT NEW.recorded_at
  OR OLD.recorded_by IS NOT NEW.recorded_by
BEGIN
    SELECT RAISE(ABORT, 'token_usage identity and attribution never change');
END;

-- A price_id is set once: it goes from null to a price when the model's first price is added, and
-- never changes after that. (A price_id on a row that has a task is refused by the table's CHECK.)
CREATE TRIGGER token_usage_price_set_once BEFORE UPDATE OF price_id ON token_usage
WHEN OLD.price_id IS NOT NULL AND OLD.price_id IS NOT NEW.price_id
BEGIN
    SELECT RAISE(ABORT, 'token_usage price_id never changes once set');
END;

-- The counts follow "larger output wins" (CONTRACT §9 item 67): they change only when the new
-- output_tokens is larger than the held one, and then all five change together.
CREATE TRIGGER token_usage_larger_output_wins BEFORE UPDATE ON token_usage
WHEN NEW.output_tokens <= OLD.output_tokens
 AND (OLD.input_tokens IS NOT NEW.input_tokens
   OR OLD.output_tokens IS NOT NEW.output_tokens
   OR OLD.cache_read_tokens IS NOT NEW.cache_read_tokens
   OR OLD.cache_write_5m_tokens IS NOT NEW.cache_write_5m_tokens
   OR OLD.cache_write_1h_tokens IS NOT NEW.cache_write_1h_tokens)
BEGIN
    SELECT RAISE(ABORT, 'token_usage counts change only when output_tokens grows');
END;
