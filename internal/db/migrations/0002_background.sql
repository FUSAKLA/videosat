-- New media kind `background` (the catalog background) and the settings table.
CREATE TABLE media_new (
  file       TEXT PRIMARY KEY,
  kind       TEXT NOT NULL CHECK (kind IN ('poster','preview','background')),
  bytes      INTEGER NOT NULL,
  width      INTEGER NOT NULL,
  height     INTEGER NOT NULL,
  created_at TEXT NOT NULL
);
INSERT INTO media_new SELECT file, kind, bytes, width, height, created_at FROM media;
DROP TABLE media;
ALTER TABLE media_new RENAME TO media;

CREATE TABLE settings (
  key   TEXT PRIMARY KEY,
  value TEXT NOT NULL
);
