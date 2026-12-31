-- Schema v19: the run state of the AI review (docs/PLAN.md M6.8 item 6, cut (d), and item 10; DESIGN §10.4).
-- Applied once, in its own transaction. Released migrations are never edited; a change is a new numbered file.
--
-- Two new tables and no change to any existing row. The upgrade is one way all the same: a v18 binary
-- refuses a v19 database (it is newer than that build), so going back means restoring the backup taken
-- before the upgrade, which loses what was stored here (the failure records, which the review makes again,
-- and the spend per day, which the cost limits of the review read: a restore to a v18 copy forgets what the
-- review spent since, so the limits of the first days after it start from zero).
--
-- review_failures is the per-learning failure record. A learning the AI review has made no suggestion for keeps
-- no input hash (review_inputs), so before this table a learning whose run failed or was refused took a slot
-- in every run and could keep the older ones from being reached. A row here holds back a learning until
-- retry_after; the run records one when a reply that covered the learning was refused, was cut off or left
-- it out, and removes it when a suggestion is written. A learning that is decided keeps a stale row,
-- which is harmless: the run reads a row only for a proposed learning, and a later write replaces it. (Nothing
-- deletes a learning, and the foreign key would refuse it while this row stood.)
--   learning_id     the learning; one row each.
--   failures        how many runs in a row failed to give the learning a suggestion; at least 1.
--   last_failed_at  when the latest one failed, in the stored form of the other times.
--   retry_after     the learning is left out of a run before this time (the back-off).
-- It holds ids, a count and times. No text of an agent, a prompt or a reply.
CREATE TABLE review_failures (
    learning_id    INTEGER PRIMARY KEY REFERENCES learnings(id),
    failures       INTEGER NOT NULL CHECK (failures >= 1),
    last_failed_at TEXT NOT NULL,
    retry_after    TEXT NOT NULL
);

-- review_spend is what the AI review has spent, one row for each UTC day it made a call. The cost limits
-- per day and per month (add-on settings) are read from it. It is a table of its own and not a sum over
-- job_runs because the scheduler prunes old run rows (the newest 100 of a job, 90 days), and a run every
-- hour would leave fewer than a month of them. It is not in token_usage either: that table is the agents'
-- usage, needs a project, a session and a unique message id for each row, and feeds the cost shown on tasks;
-- a run of the review is none of those (it reads several projects in one call).
--   day              the UTC day, YYYY-MM-DD.
--   input_tokens     the tokens the provider said it read, summed over the day.
--   output_tokens    the tokens it said it wrote.
--   cost_nano        the cost in nano-US dollars (the unit of model_prices), of the calls whose model had a price
--                    on that day. A call whose model has no price adds nothing here.
--   unpriced_tokens  the input and output tokens of the calls that had no price, so a day of unpriced use is
--                    visible and is held to the token limit alone.
-- It holds counts and a day. No text, no key, no model name.
CREATE TABLE review_spend (
    day             TEXT PRIMARY KEY CHECK (day GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9]'),
    input_tokens    INTEGER NOT NULL DEFAULT 0 CHECK (input_tokens >= 0),
    output_tokens   INTEGER NOT NULL DEFAULT 0 CHECK (output_tokens >= 0),
    cost_nano       INTEGER NOT NULL DEFAULT 0 CHECK (cost_nano >= 0),
    unpriced_tokens INTEGER NOT NULL DEFAULT 0 CHECK (unpriced_tokens >= 0)
);
