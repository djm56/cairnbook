-- Schema v16: the job scheduler (docs/CONTRACT.md §9 items 94 and 98, PLAN M6.8 item 2 cut (b), DESIGN §10.3).
-- Applied once, in its own transaction. Released migrations are never edited; a change is a new numbered file.
--
-- Two new tables and no change to any existing row. The upgrade is one way all the same: a v15 binary
-- refuses a v16 database (it is newer than that build), so going back means restoring the backup taken
-- before the upgrade, which loses what the scheduler recorded here.
--
-- jobs holds one row for each background job of a registered add-on, keyed by the add-on's key (an add-on
-- declares at most one job). The row is made the first time the scheduler sees the add-on active, so an
-- add-on that has never been on has none. It is the schedule and the lock:
--   next_run_at   when the job is next due, in the stored form of the other times. It lives here, not in
--                 memory, so a restart does not lose a run. A run is at least once, not exactly once: a crash, or
--                 an end-of-run write that fails all its tries, leaves the run 'running', and after the lock
--                 lapses the next claim marks it 'abandoned' and runs the job again.
--   paused        1 once the job has failed too many times in a row; a paused job is never started, and
--                 paused_at is the time it was paused (both are set together).
--   failures      how many runs in a row have failed; a run that succeeds sets it back to 0.
--   locked_by     the scheduler that is running the job, and locked_until the time its lock lapses. The
--                 lock is taken and released in a write transaction, so two schedulers, in two processes or
--                 one, never both hold it. A lock that lapsed (the process died mid-run) is taken over.
--   last_*        the most recent run, copied from its job_runs row so a page need not join for it.
-- A row whose key no build registers is kept and ignored, as an addons row is.
CREATE TABLE jobs (
    key              TEXT PRIMARY KEY,
    next_run_at      TEXT NOT NULL,
    paused           INTEGER NOT NULL DEFAULT 0 CHECK (paused IN (0,1)),
    paused_at        TEXT,
    failures         INTEGER NOT NULL DEFAULT 0 CHECK (failures >= 0),
    locked_by        TEXT,
    locked_until     TEXT,
    last_started_at  TEXT,
    last_finished_at TEXT,
    last_result      TEXT CHECK (last_result IS NULL OR last_result IN ('running','ok','error','canceled')),
    last_error       TEXT NOT NULL DEFAULT '',
    CHECK ((locked_by IS NULL) = (locked_until IS NULL)),
    CHECK ((paused = 1) = (paused_at IS NOT NULL))
);

-- job_runs is one row for each run of a job, written when the run starts (result 'running') and completed
-- when it ends. A run found still 'running' by the next claim belongs to a process that died, and is set
-- to 'abandoned'. 'canceled' is a run stopped from outside (the add-on was turned off, or the server
-- stopped); it is not a failure.
--   error         the failure's text, redacted and cut short by the scheduler; '' for no error.
--   duration_ms   how long the run took, set when it ends.
--   run_by        the scheduler that ran it.
--   detail        a JSON object for what a job reports about its run. It is {} now; the AI review (M6.8 item 6)
--                 will put its counts, tokens and cost in it, so no later migration is needed for them.
-- Rows are never pruned yet: a job runs about once a day, so the table grows by about a row a day for each job.
CREATE TABLE job_runs (
    id          INTEGER PRIMARY KEY,
    job_key     TEXT NOT NULL REFERENCES jobs(key),
    started_at  TEXT NOT NULL,
    finished_at TEXT,
    result      TEXT NOT NULL CHECK (result IN ('running','ok','error','canceled','abandoned')),
    error       TEXT NOT NULL DEFAULT '',
    duration_ms INTEGER CHECK (duration_ms IS NULL OR duration_ms >= 0),
    run_by      TEXT NOT NULL,
    detail      TEXT NOT NULL DEFAULT '{}' CHECK (json_valid(detail) AND json_type(detail) = 'object'),
    CHECK ((result = 'running') = (finished_at IS NULL))
);
CREATE INDEX idx_job_runs_job ON job_runs (job_key, id);
