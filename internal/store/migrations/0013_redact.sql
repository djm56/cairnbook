-- Schema v13: redact (M6.7 item 3; docs/PLAN.md D53, §10 questions 12 and 13; docs/CONTRACT.md §9 items
-- 104 to 106). Applied once, in its own transaction, by internal/store. Released migrations are never
-- edited; a change is a new numbered file. The statements replace one trigger, set one option of the
-- search index and rebuild the index. No table, column or row of the data changes. The change is
-- one way all the same: a v12 binary refuses a v13 database (it is newer than that build), and the
-- FTS5 index is written in a format that SQLite older than 3.42 cannot read. Going back means
-- restoring the backup taken before the upgrade, which brings back every text redacted since.

-- learning_decisions stays append-only, with one exception: an admin's redact (docs/CONTRACT.md §9
-- item 106) may replace the text of a decision's note with the fixed marker '[redacted]'. The update
-- is allowed only in that one shape: the note held text (it is not NULL) and becomes the marker, and
-- every other column is unchanged. Any other UPDATE is refused with the same message as before: a
-- different note, a verdict, the learning, the decider, the time or the id. DELETE is still refused
-- by learning_decisions_no_delete (migration 0010), which this file does not touch.
-- IS is used for the comparisons because three of the columns may be NULL, and NULL = NULL is not
-- true. The marker is written out here and in store.RedactMarker; a test holds the two together.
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
)
BEGIN
    SELECT RAISE(ABORT, 'learning_decisions is append-only');
END;

-- Secure delete for the search index. SQLite's PRAGMA secure_delete overwrites the content of a
-- deleted row in an ordinary table, but the FTS5 index keeps its words in its own segment records,
-- which the pragma does not reach. This FTS5 option does: when a document is removed from the index,
-- the words it held are erased from the segment instead of only being marked deleted. It is stored in
-- the index's own configuration, so it holds for every connection and every later open. The update
-- triggers of migration 0001 delete a row's index entry and insert a new one, so a redact's change
-- reaches the index through them.
INSERT INTO search_index (search_index, rank) VALUES ('secure-delete', 1);

-- The option is "from now on": an update or delete made before it ran only added delete markers, and
-- the old entries stay in the index's segments until a merge reaches them. A row updated several times
-- before this upgrade therefore has several stale copies of its words, and a redact removes only the
-- current one. Rebuilding the index writes every segment again from the rows as they are now, and the
-- old segments are freed with the option and the connection's secure_delete on, so they are overwritten.
-- It does not clean free space left in other pages by changes made before the upgrade: that needs a
-- VACUUM, which cannot run inside this transaction.
INSERT INTO search_index (search_index) VALUES ('rebuild');
