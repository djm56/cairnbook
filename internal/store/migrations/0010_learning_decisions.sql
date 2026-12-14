-- Schema v10: the history of a learning's decisions (#320; CONTRACT §8, §9 item 62). Applied
-- once, in its own transaction, by internal/store. Released migrations are never edited; a
-- change is a new numbered file. The statements add a table, an index and two triggers, and
-- copy rows into the new table: no existing row is changed, so the v9 binary still reads the
-- database.

-- learning_decisions: one row for each decision the operator made on a learning, appended in
-- the same transaction as the change to the learning. The learnings row holds the newest
-- decision only (decided_by, decided_at, decision_note), and a later decision overwrites it, so
-- this table is where the earlier ones are kept. Oldest first is id order.
--
-- status is the decision made. It is any status learning_decide may set, or 'deferred', which
-- is a decision and not a stored status: a deferred learning stays proposed (#305).
-- deferred_until is set for 'deferred' only. backfilled is 1 on a row that migration 0010
-- wrote from the learning's columns, so it is recognisable as recorded before history was
-- kept: it holds the newest decision only, and its time is when that was made.
CREATE TABLE learning_decisions (
    id              INTEGER PRIMARY KEY,
    learning_id     INTEGER NOT NULL REFERENCES learnings(id),
    status          TEXT NOT NULL CHECK (status IN ('accepted', 'rejected', 'applied', 'retired', 'superseded', 'deferred')),
    note            TEXT,
    superseded_by   INTEGER REFERENCES learnings(id),
    deferred_until  TEXT,
    decided_by      TEXT NOT NULL,
    decided_at      TEXT NOT NULL,
    backfilled      INTEGER NOT NULL DEFAULT 0 CHECK (backfilled IN (0, 1))
);

-- The history of one learning, oldest first: the learning page reads by learning_id.
CREATE INDEX idx_learning_decisions_learning ON learning_decisions (learning_id, id);

-- The history is append-only: nothing edits or deletes a row, and the database refuses it, so a
-- later change to the code cannot lose a decision quietly.
CREATE TRIGGER learning_decisions_no_update BEFORE UPDATE ON learning_decisions
BEGIN
    SELECT RAISE(ABORT, 'learning_decisions is append-only');
END;

CREATE TRIGGER learning_decisions_no_delete BEFORE DELETE ON learning_decisions
BEGIN
    SELECT RAISE(ABORT, 'learning_decisions is append-only');
END;

-- Backfill: one row for each learning that has a decision on record (decided_at is set), taken
-- from its current columns and marked backfilled. A learning that is proposed with a decision
-- on record was deferred, the one decision that leaves it proposed, so its row says deferred.
-- Rows go in by decided_at then id, so ids follow the time of the decisions.
INSERT INTO learning_decisions
    (learning_id, status, note, superseded_by, deferred_until, decided_by, decided_at, backfilled)
SELECT id,
       CASE WHEN status = 'proposed' THEN 'deferred' ELSE status END,
       decision_note,
       superseded_by,
       CASE WHEN status = 'proposed' THEN deferred_until ELSE NULL END,
       COALESCE(decided_by, ''),
       decided_at,
       1
  FROM learnings
 WHERE decided_at IS NOT NULL
 ORDER BY decided_at, id;
