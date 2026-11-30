-- Lets the server refuse changes from pages that are out of date. An import
-- reuses ids, so ids and timestamps alone cannot tell.

-- A new random value on every save of a trip, imports included.
ALTER TABLE trips ADD COLUMN revision TEXT NOT NULL DEFAULT '';
UPDATE trips SET revision = lower(hex(randomblob(16)));

-- A single row whose token changes on every import. It is part of the refs of
-- hand-added towns, which are numbered by row id. Empty until the first import,
-- so that existing refs stay as they are.
CREATE TABLE data_generation (
    id    INTEGER PRIMARY KEY CHECK (id = 1),
    token TEXT    NOT NULL
);
INSERT INTO data_generation (id, token) VALUES (1, '');
