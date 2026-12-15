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
-- deferred_until is set for 'deferred' only. backfilled is 1 on every row migration 0010
-- writes, so it is recognisable as recorded before history was kept. Those rows hold a
-- learning's decision at T (its decided_at, see the backfill below) and nothing earlier: one row
-- from the learning's columns (decision_note, decided_by, decided_at, superseded_by, deferred_until), and, in the from_learning
-- case and case B, a second row, applied, from the directive's code, ratifier and ratified_at.
-- Each row's time is when that decision or ratification was made. inferred is 1 on
-- a backfilled row that is a deduction and not a record: the data fits it, and fits another
-- history too (see case B of the backfill below). Only the migration sets it, and a row of the
-- code's own never does.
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

-- Backfill. A row here is permanent (the table is append-only), so it states only what the data
-- supports. What it can support follows from every path before v10 that wrote a learning's status
-- or its decision columns (decided_by, decided_at, decision_note), superseded_by or deferred_until.
-- Migrations 0001-0009 wrote no learnings row, and the store had one writer (UpdateLearning), so
-- these are all of them:
--
--   path (versions)                     status          decision columns                superseded_by  deferred_until
--   LearningAdd (all)                   proposed        none                            none           none
--   LearningDecide (all; any status     the status      the operator, now, the note     the replacement none (v8+)
--     but proposed, from any status)      decided                                       or none
--   learningDefer (v8+; proposed only)  stays proposed  the operator, now, the note     unchanged      the day
--   DirectiveRatify from_learning       applied         unchanged: the acceptance       unchanged      unchanged
--     (all; accepted only)
--   ratifyProposal, proposed learning   applied         ratifier, ratified_at, "Applied unchanged      none
--     (v9)                                              in <code>, ratified from
--                                                       directive proposal <id>."
--   ratifyProposal, accepted (v9)       applied         unchanged: the acceptance       unchanged      unchanged
--   ratifyProposal, any other (v9)      unchanged       unchanged                       unchanged      unchanged
--
-- The decision columns therefore always hold the last write that set them, at decided_at, call it
-- T. Only LearningDecide sets accepted, rejected, retired or superseded, and no other path moves a
-- learning out of those, except an accepted one to applied. Only learningDefer leaves a proposed
-- learning with a decision. So:
--   proposed, no decided_at                 no decision: no row;
--   proposed, decided_at set                deferred by learningDefer: one deferred row, a record;
--   accepted, rejected, retired, superseded LearningDecide made it: one row from the columns, a record;
--   applied                                 the write at T was LearningDecide(accepted), then a
--                                           ratification applied it; LearningDecide(applied); or
--                                           ratifyProposal's rewrite. The directives tell which:
--     (from_learning) a directive with source_learning = the learning, ratified at or after T. It
--       needed the learning accepted, and nothing makes a learning accepted without writing T, so the
--       write at T was the acceptance and that directive applied it. Two rows, records: accepted from
--       the columns, then applied from the directive's ratifier and time, with the note
--       "Applied in <code>". The earliest such directive is the one; a second could not have found
--       the learning accepted.
--     else, the earliest directive ratified at or after T from a proposal whose evidence_learnings
--       names the learning:
--       case A, ratified_at equals T: the ratification moved it from proposed and wrote the columns
--         in the same transaction, with the same time. One applied row from the columns, a record;
--       case B, ratified_at is later than T: the columns cannot tell two histories apart. Either the
--         write at T accepted it and this directive applied it, or the write at T applied it by hand
--         and this directive, finding it applied, left it alone (a proposal may cite an applied
--         learning). The backfill writes the first history, both rows marked inferred: accepted from
--         the columns, then applied from the directive's ratifier and time, with the note "Applied in
--         <code>, ratified from directive proposal <id>.". A directive ratified before T is never
--         chosen: it was ratified before the learning's current decision, so it says nothing about it;
--     neither: the write at T was LearningDecide(applied), since an acceptance would have needed one
--       of those directives to apply it. One applied row from the columns, a record.
--
-- What the backfill never claims: any decision before the one at T. LearningDecide overwrote it, and
-- a proposal's rewrite overwrote a deferral, so nothing is left to read it from. Each learning's
-- history starts at T, and every backfilled row says it was recorded before history was kept.
--
-- The comparisons are text: every time is stored in one fixed-width UTC form (codec.go timeLayout),
-- so text order is time order. Case A's equality is exact because DirectiveRatify passes one clock
-- reading to the directive and to the learnings it rewrites. Two separate calls landing on the same
-- nanosecond would be read as one, and are taken not to happen.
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
-- Case B above: the applied learnings, not in ratified, whose first proposal directive ratified at
-- or after their decision came strictly after it. The guard ratified_at >= decided_at is inside the
-- choice, as in ratified, so a directive ratified before the decision cannot be chosen and hide a
-- later one (an earlier ratification that skipped the learning says nothing about its decision at
-- T). Choosing the earliest at or after T lets case A's directive win over a later one that skipped
-- the learning, and the strict < below then drops case A.
proposal_applied AS (
    SELECT l.id AS learning_id, d.code AS code, d.source_proposal AS proposal_id,
           d.ratified_by AS ratified_by, d.ratified_at AS ratified_at
      FROM learnings l
      JOIN directives d ON d.id = (SELECT d2.id FROM directives d2
                                    JOIN directive_proposals p ON p.id = d2.source_proposal
                                   WHERE d2.ratified_at IS NOT NULL
                                     AND d2.ratified_at >= l.decided_at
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
    -- Case B's applied row is a deduction as much as its accepted row: in the other history the
    -- directive applied nothing. So it is inferred too.
    SELECT learning_id, 'applied',
           'Applied in ' || code || ', ratified from directive proposal ' || proposal_id || '.',
           NULL, NULL, COALESCE(ratified_by, ''), ratified_at, 1, 1
      FROM proposal_applied
  )
 -- Ids follow decided_at, so oldest first is id order across learnings. A learning with two rows
 -- needs its accepted row first. In case B that holds on decided_at alone: proposal_applied keeps
 -- only a directive ratified strictly after the decision, so the two rows never share a time. In the
 -- from_learning case the guard is >=, so the two may share one in principle, and part (0 for the
 -- row from the columns, 1 for the row from the directive) keeps accepted before applied.
 ORDER BY decided_at, learning_id, part;
