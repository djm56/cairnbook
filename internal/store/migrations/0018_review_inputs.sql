-- Schema v18: the input hash of the AI review (docs/PLAN.md M6.8 item 6, cut (b); DESIGN §10.4). Applied
-- once, in its own transaction. Released migrations are never edited; a change is a new numbered file.
--
-- One new table and no change to any existing row. The upgrade is one way all the same: a v17 binary
-- refuses a v18 database (it is newer than that build), so going back means restoring the backup taken
-- before the upgrade, which loses what was stored here (only hashes, which the next review run makes again).
--
-- review_inputs holds, for each learning, the hash of the input the AI review last made a suggestion from:
-- the learning's own text plus the evidence the server gathered for it (active directives, similar
-- accepted or applied learnings, the source task's close record). A later run computes the hash again and
-- skips the learning when it is equal, so a learning whose evidence has not changed is not sent to the
-- model twice. No existing column can hold it: a recommendation row is the model's output (a verdict, a
-- reason and cites), and the hash is of its input.
--   learning_id        the learning; one row each, replaced when a new suggestion is made.
--   input_hash         64 lower-case hex characters, SHA-256 of the canonical input. It is a digest: it holds
--                      no text of an agent and the text cannot be read back from it.
--   recommendation_id  the AI review's suggestion the hash belongs to, so the pair is checkable.
--   recorded_at        in the stored form of the other times.
CREATE TABLE review_inputs (
    learning_id       INTEGER PRIMARY KEY REFERENCES learnings(id),
    input_hash        TEXT NOT NULL CHECK (length(input_hash) = 64),
    recommendation_id INTEGER NOT NULL REFERENCES learning_recommendations(id),
    recorded_at       TEXT NOT NULL
);
