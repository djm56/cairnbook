-- Schema v20: the directive review and what the operator's decisions teach it (docs/PLAN.md M6.8 items 7
-- and 9; DESIGN §10.4 and §10.5). Applied once, in its own transaction. Released migrations are never edited;
-- a change is a new numbered file.
--
-- It adds two tables, two nullable columns on existing tables, one nullable column on a table of its own, two
-- indexes, and replaces one trigger. No existing row is changed. The upgrade is one way all the same: a v19
-- binary refuses a v20 database (it is newer than that build), so going back means restoring the backup taken
-- before the upgrade, which loses what was stored here (the directive suggestions, the directive failure
-- records, and the models and recommendation ids recorded since).

-- directive_recommendations: the AI review's suggested decision on an active directive, with its reason and
-- what it cites. It mirrors learning_recommendations (migration 0008): a newer row replaces an older one as
-- the directive's suggestion, and the older rows are kept. A suggestion never changes the directive: only the
-- operator retires, rewrites or ratifies one, by hand, and the review never reaches those calls (CONTRACT
-- item 95).
--   verdict      the four DESIGN §10.5 names: reaffirm (keep it, and renew its review_by), retire (it is no
--                longer wanted), merge (it says what the directive named in merge_into says, so one of the two
--                can go) and reword (keep it, with different words). The reason says which words.
--   merge_into   set when the verdict is merge, and only then: the directive that takes over. It mirrors
--                superseded_by on a learning's suggestion. It may not be the directive itself.
--   reason       the model's text about the directive: free text, so a redact reaches it
--                (internal/store/redact.go).
--   cites        a JSON object, as for a learning's suggestion: {"directives": [codes], "learnings": [ids],
--                "tasks": [ids]}.
--   model        the model that wrote the suggestion, as the add-on's setting named it at call time. NULL when
--                none was recorded. Free of agent text: a name.
--   input_hash   64 lower-case hex characters, SHA-256 of the canonical input the suggestion was made from
--                (the directive's own text plus the evidence), so a later run can skip a directive whose input
--                is unchanged (item 7). A learning keeps its hash in review_inputs because its row is replaced;
--                a directive's newest suggestion is the one the hash belongs to, so it is kept on the row.
--                NULL on a row that was not made by the review. It is a digest: no text of an agent, and the
--                text cannot be read back from it.
CREATE TABLE directive_recommendations (
    id            INTEGER PRIMARY KEY,
    directive_id  INTEGER NOT NULL REFERENCES directives(id),
    agent         TEXT NOT NULL,
    verdict       TEXT NOT NULL CHECK (verdict IN ('reaffirm', 'retire', 'merge', 'reword')),
    merge_into    INTEGER REFERENCES directives(id),
    reason        TEXT NOT NULL,
    cites         TEXT NOT NULL DEFAULT '{}',
    model         TEXT,
    input_hash    TEXT CHECK (input_hash IS NULL OR length(input_hash) = 64),
    created_at    TEXT NOT NULL,
    CHECK ((verdict = 'merge') = (merge_into IS NOT NULL)),
    CHECK (merge_into IS NULL OR merge_into <> directive_id)
);

-- The suggestions of one directive, newest last: the Directives page and the run read the highest id.
CREATE INDEX idx_directive_recommendations_directive ON directive_recommendations (directive_id, id);

-- directive_review_failures: the per-directive failure record, the counterpart of review_failures (migration
-- 0019). Without it a directive whose reply was refused, cut off or left out kept its place at the front of the
-- due list (the most overdue first) and was sent again in every run, taking the run's few suggestion places
-- every time, so the less overdue directives behind it were never reached. A row here holds a directive back
-- until retry_after. The run records one when a reply that covered the directive was refused, was cut off, left
-- it out or could not be written, and removes it when a suggestion is written for the directive (the same
-- transaction as the suggestion). A directive that is retired keeps a stale row, which is harmless: the review
-- reads a row only for an active directive. (Nothing deletes a directive, and the foreign key would refuse it
-- while this row stood.)
--   directive_id    the directive; one row each.
--   failures        how many runs in a row failed to give the directive a suggestion; at least 1.
--   last_failed_at  when the latest one failed, in the stored form of the other times.
--   retry_after     the directive is left out of a run before this time (the back-off).
-- It holds ids, a count and times. No text of an agent, a prompt or a reply.
CREATE TABLE directive_review_failures (
    directive_id   INTEGER PRIMARY KEY REFERENCES directives(id),
    failures       INTEGER NOT NULL CHECK (failures >= 1),
    last_failed_at TEXT NOT NULL,
    retry_after    TEXT NOT NULL
);

-- learning_recommendations.model: the model that wrote an AI review suggestion, so the run history can say
-- which one made it. NULL on every row that exists now, and on every suggestion an agent makes.
ALTER TABLE learning_recommendations ADD COLUMN model TEXT;

-- learning_decisions.recommendation_id: the suggestion the decision answered (item 9). LearningDecide sets it
-- to the learning's newest suggestion, whoever made it, on the learning's first decision and on the first
-- decision after a deferral (the learning was still proposed, so no decision had answered its suggestions).
-- Applying a proposed learning by ratifying a directive proposal is such a decision and sets it the same way.
-- NULL when the learning had no suggestion, on any other re-decision (the earlier decision answered the
-- suggestion), and on every row that exists now, including the backfilled rows of migration 0010. Whose
-- suggestion it was is read through the recommendation's agent, not copied here.
ALTER TABLE learning_decisions ADD COLUMN recommendation_id INTEGER REFERENCES learning_recommendations(id);

-- The decisions by time: the review reads the last 90 days of a project's decisions, and the project is a join
-- away (learnings.project), so the time is the index that bounds the read. Not a partial index on
-- recommendation_id: the review reads each learning's final decision, and a re-decision carries no suggestion id.
-- The per-learning lookups of that read (the newest decision with a suggestion id, the newest that is not a
-- deferral) use idx_learning_decisions_learning of migration 0010.
CREATE INDEX idx_learning_decisions_decided ON learning_decisions (decided_at, id);

-- learning_decisions stays append-only, with the one exception of migration 0013 (a redact may replace a
-- note with the marker). That trigger names every column, so the new one is added to it: without that, a
-- decision whose note had become the marker could have its recommendation_id changed in the same update.
-- store's TestLearningDecisionsTriggerNamesEveryColumn holds the trigger and the table together.
DROP TRIGGER learning_decisions_no_update;

CREATE TRIGGER learning_decisions_no_update BEFORE UPDATE ON learning_decisions
WHEN NOT (
        OLD.note IS NOT NULL
    AND NEW.note IS '[redacted]'
    AND NEW.id IS OLD.id
    AND NEW.learning_id IS OLD.learning_id
    AND NEW.status IS OLD.status
    AND NEW.superseded_by IS OLD.superseded_by
    AND NEW.deferred_until IS OLD.deferred_until
    AND NEW.decided_by IS OLD.decided_by
    AND NEW.decided_at IS OLD.decided_at
    AND NEW.backfilled IS OLD.backfilled
    AND NEW.inferred IS OLD.inferred
    AND NEW.recommendation_id IS OLD.recommendation_id
)
BEGIN
    SELECT RAISE(ABORT, 'learning_decisions is append-only');
END;
