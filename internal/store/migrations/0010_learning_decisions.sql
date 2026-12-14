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
-- kept: it holds the newest decision only, and its time is when that was made. inferred is 1 on
-- a backfilled row whose status is a deduction and not a record: the 'accepted' row written for
-- a learning that a directive proposal applied after the learning's own decision (see the
-- backfill below). Only the migration sets it, and a row of the code's own never does.
CREATE TABLE learning_decisions (
    id              INTEGER PRIMARY KEY,
    learning_id     INTEGER NOT NULL REFERENCES learnings(id),
    status          TEXT NOT NULL CHECK (status IN ('accepted', 'rejected', 'applied', 'retired', 'superseded', 'deferred')),
    note            TEXT,
    superseded_by   INTEGER REFERENCES learnings(id),
    deferred_until  TEXT,
    decided_by      TEXT NOT NULL,
    decided_at      TEXT NOT NULL,
    backfilled      INTEGER NOT NULL DEFAULT 0 CHECK (backfilled IN (0, 1)),
    inferred        INTEGER NOT NULL DEFAULT 0 CHECK (inferred IN (0, 1))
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
--
-- One exception, for a learning ratified with from_learning. That ratification set the status to
-- applied and left decided_by, decided_at and decision_note as the operator's acceptance, so for
-- such a learning the columns describe the acceptance, not an application. It is a learning that is
-- applied, is the source_learning of a directive, and was decided no later than that directive was
-- ratified (the earliest such directive is the one). It gets two rows: accepted, from its columns,
-- and applied, from the directive's ratifier and time, with the note "Applied in <code>". An applied
-- learning with no such directive was applied by learning_decide, and keeps its one applied row.
--
-- A second exception, for a learning applied by ratifying a directive proposal. That is an applied
-- learning, not in the first set, whose id is in the evidence_learnings of a proposal that a ratified
-- directive names as source_proposal (the earliest-ratified such directive is the one). Before v10 the
-- ratification rewrote the columns of a learning it moved from proposed, and left those of an
-- accepted one alone. The columns and the directive's ratified_at tell the three cases apart:
--   decided_at equals ratified_at: the proposal moved it from proposed and rewrote the columns,
--     so its one applied row from them is true;
--   decided_at is earlier: it was accepted, and the ratification applied it without touching the
--     columns. Two rows: accepted, from its columns and marked inferred, then applied, from the
--     directive's ratifier and time, with the note "Applied in <code>, ratified from directive
--     proposal <id>.". The accepted status is a deduction: a learning applied by hand before the
--     ratification looks the same, and gets the same two rows;
--   decided_at is later: it was decided again after the ratification, so its one row stays.
--
-- Rows go in by decided_at, then learning id, then accepted before applied, so ids follow the time
-- of the decisions.
WITH ratified AS (
    SELECT l.id AS learning_id, d.code AS code, d.ratified_by AS ratified_by, d.ratified_at AS ratified_at
      FROM learnings l
      JOIN directives d ON d.id = (SELECT d2.id FROM directives d2
                                    WHERE d2.source_learning = l.id
                                      AND d2.ratified_at IS NOT NULL
                                      AND d2.ratified_at >= l.decided_at
                                    ORDER BY d2.ratified_at, d2.id
                                    LIMIT 1)
     WHERE l.status = 'applied' AND l.decided_at IS NOT NULL
),
-- The proposal-applied learnings of the earlier decision (case "earlier" above), with the directive
-- that applied them. The earliest-ratified directive is chosen first and compared after, so a
-- later directive cannot stand in for one that was ratified before the learning's decision.
proposal_applied AS (
    SELECT l.id AS learning_id, d.code AS code, d.source_proposal AS proposal_id,
           d.ratified_by AS ratified_by, d.ratified_at AS ratified_at
      FROM learnings l
      JOIN directives d ON d.id = (SELECT d2.id FROM directives d2
                                    JOIN directive_proposals p ON p.id = d2.source_proposal
                                   WHERE d2.ratified_at IS NOT NULL
                                     AND EXISTS (SELECT 1 FROM json_each(p.evidence_learnings) e
                                                  WHERE e.value = l.id)
                                   ORDER BY d2.ratified_at, d2.id
                                   LIMIT 1)
     WHERE l.status = 'applied' AND l.decided_at IS NOT NULL
       AND l.decided_at < d.ratified_at
       AND l.id NOT IN (SELECT learning_id FROM ratified)
)
INSERT INTO learning_decisions
    (learning_id, status, note, superseded_by, deferred_until, decided_by, decided_at, backfilled, inferred)
SELECT learning_id, status, note, superseded_by, deferred_until, decided_by, decided_at, 1, inferred
  FROM (
    SELECT l.id AS learning_id,
           CASE WHEN l.status = 'proposed' THEN 'deferred'
                WHEN r.learning_id IS NOT NULL OR pa.learning_id IS NOT NULL THEN 'accepted'
                ELSE l.status END AS status,
           l.decision_note AS note,
           l.superseded_by AS superseded_by,
           CASE WHEN l.status = 'proposed' THEN l.deferred_until ELSE NULL END AS deferred_until,
           COALESCE(l.decided_by, '') AS decided_by,
           l.decided_at AS decided_at,
           0 AS part,
           CASE WHEN pa.learning_id IS NOT NULL THEN 1 ELSE 0 END AS inferred
      FROM learnings l
      LEFT JOIN ratified r ON r.learning_id = l.id
      LEFT JOIN proposal_applied pa ON pa.learning_id = l.id
     WHERE l.decided_at IS NOT NULL
    UNION ALL
    SELECT learning_id, 'applied', 'Applied in ' || code, NULL, NULL,
           COALESCE(ratified_by, ''), ratified_at, 1, 0
      FROM ratified
    UNION ALL
    SELECT learning_id, 'applied',
           'Applied in ' || code || ', ratified from directive proposal ' || proposal_id || '.',
           NULL, NULL, COALESCE(ratified_by, ''), ratified_at, 1, 0
      FROM proposal_applied
  )
 ORDER BY decided_at, learning_id, part;
