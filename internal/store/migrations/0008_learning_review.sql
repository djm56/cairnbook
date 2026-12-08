-- Schema v8: reviewing learnings (#305; CONTRACT §5, §8). Applied once, in its own
-- transaction, by internal/store. Released migrations are never edited; a change is a
-- new numbered file. Every statement adds a column, a table or an index: no row is
-- changed, so the v7 binary still reads the database.

-- learnings.category: an optional short label an agent gives a learning, such as
-- brief-writing, so the operator can filter by it. NULL is no category.
ALTER TABLE learnings ADD COLUMN category TEXT;

-- learnings.deferred_until: set when the operator defers a proposed learning. The
-- learning stays proposed, and is left out of the dashboard's waiting count until this
-- time, the start of a UTC day in the stored form of store/codec.go. Any later
-- decision clears it. NULL is not deferred.
ALTER TABLE learnings ADD COLUMN deferred_until TEXT;

-- learning_recommendations: an agent's suggested decision on a proposed learning, with
-- its reason and what it cites. A newer row replaces an older one as the learning's
-- recommendation, and the older rows are kept. A recommendation never changes the
-- learning's status: only the operator's learning_decide does that. cites is a JSON
-- object: {"directives": [codes], "learnings": [ids], "tasks": [ids]}.
CREATE TABLE learning_recommendations (
    id             INTEGER PRIMARY KEY,
    learning_id    INTEGER NOT NULL REFERENCES learnings(id),
    agent          TEXT NOT NULL,
    verdict        TEXT NOT NULL CHECK (verdict IN ('accept', 'reject', 'defer', 'supersede')),
    superseded_by  INTEGER REFERENCES learnings(id),
    reason         TEXT NOT NULL,
    cites          TEXT NOT NULL DEFAULT '{}',
    created_at     TEXT NOT NULL
);

-- The latest recommendation of each learning: the list reads the highest id per learning.
CREATE INDEX idx_learning_recommendations_learning ON learning_recommendations (learning_id, id);

-- learnings by category, within a project: learning_list's category filter.
CREATE INDEX idx_learnings_project_category ON learnings (project, category, id);
