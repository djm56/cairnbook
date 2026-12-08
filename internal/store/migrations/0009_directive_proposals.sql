-- Schema v9: directive proposals (#306; CONTRACT §5, §8). Applied once, in its own
-- transaction, by internal/store. Released migrations are never edited; a change is a
-- new numbered file. Every statement adds a column, a table or an index: no row is
-- changed, so the v8 binary still reads the database.

-- directive_proposals: a directive an agent drafts from a group of evidence, for the
-- operator to ratify or decline. It has the ratify fields, the scope it suggests
-- (role is the agent role for scope agent), and its evidence as JSON arrays of learning
-- ids and task ids. project is the proposing agent's project. On ratify, directive_id
-- names the directive it became; on decline, decision_note says why. A proposal is
-- decided once.
CREATE TABLE directive_proposals (
    id                 INTEGER PRIMARY KEY,
    project            TEXT NOT NULL REFERENCES projects(name),
    agent              TEXT NOT NULL,
    scope              TEXT NOT NULL CHECK (scope IN ('global', 'project', 'agent')),
    role               TEXT,
    title              TEXT NOT NULL,
    applies_when       TEXT,
    rule               TEXT NOT NULL,
    rationale          TEXT,
    reviewer_check     TEXT,
    example            TEXT,
    evidence_learnings TEXT NOT NULL DEFAULT '[]',
    evidence_tasks     TEXT NOT NULL DEFAULT '[]',
    status             TEXT NOT NULL DEFAULT 'proposed' CHECK (status IN ('proposed', 'ratified', 'declined')),
    directive_id       INTEGER REFERENCES directives(id),
    decided_by         TEXT,
    decided_at         TEXT,
    decision_note      TEXT,
    created_at         TEXT NOT NULL
);

-- Proposals by status, newest first: the directives page and directive_proposal_list.
CREATE INDEX idx_directive_proposals_status ON directive_proposals (status, id);
CREATE INDEX idx_directive_proposals_project ON directive_proposals (project, status, id);

-- directives.source_proposal: the proposal a directive was ratified from. NULL when it
-- was ratified from the form alone or from one learning (source_learning).
ALTER TABLE directives ADD COLUMN source_proposal INTEGER REFERENCES directive_proposals(id);
