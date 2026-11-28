-- The list of titles the importer should find (what we want in the catalog). The importer keeps the fields in spec (JSON),
-- the database only keeps them in order and unique by key.
CREATE TABLE wanted (
  key        TEXT PRIMARY KEY,     -- kind + slug of the displayed name
  spec       TEXT NOT NULL,        -- JSON of the entry (name, kind, aka, tags, ...)
  position   INTEGER NOT NULL,
  created_at TEXT NOT NULL
);
CREATE INDEX ix_wanted_position ON wanted(position);
