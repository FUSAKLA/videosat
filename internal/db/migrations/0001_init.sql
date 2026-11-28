CREATE TABLE titles (
  id            INTEGER PRIMARY KEY,
  type          TEXT NOT NULL CHECK (type IN ('film','series','video')),
  name          TEXT NOT NULL,
  original_name TEXT,
  description   TEXT,
  year          INTEGER,
  age_min       INTEGER CHECK (age_min BETWEEN 0 AND 18),
  audio_lang    TEXT,
  is_dubbed     INTEGER NOT NULL DEFAULT 0,
  subtitle_langs TEXT,
  url           TEXT,
  source        TEXT NOT NULL DEFAULT 'other',
  runtime_min   INTEGER,
  csfd_percent  INTEGER CHECK (csfd_percent BETWEEN 0 AND 100),
  csfd_url      TEXT,
  poster_file   TEXT,
  preview_file  TEXT,
  created_at    TEXT NOT NULL,
  updated_at    TEXT NOT NULL
);
CREATE UNIQUE INDEX ux_titles_url ON titles(url) WHERE url IS NOT NULL;

CREATE TABLE seasons (
  id       INTEGER PRIMARY KEY,
  title_id INTEGER NOT NULL REFERENCES titles(id) ON DELETE CASCADE,
  number   INTEGER NOT NULL,
  name     TEXT,
  UNIQUE (title_id, number)
);

CREATE TABLE episodes (
  id          INTEGER PRIMARY KEY,
  season_id   INTEGER NOT NULL REFERENCES seasons(id) ON DELETE CASCADE,
  number      INTEGER NOT NULL,
  name        TEXT,
  url         TEXT NOT NULL UNIQUE,
  runtime_min INTEGER,
  UNIQUE (season_id, number)
);

CREATE TABLE tags (
  id   INTEGER PRIMARY KEY,
  name TEXT NOT NULL UNIQUE
);

CREATE TABLE title_tags (
  title_id INTEGER NOT NULL REFERENCES titles(id) ON DELETE CASCADE,
  tag_id   INTEGER NOT NULL REFERENCES tags(id) ON DELETE CASCADE,
  PRIMARY KEY (title_id, tag_id)
);

CREATE TABLE media (
  file       TEXT PRIMARY KEY,
  kind       TEXT NOT NULL CHECK (kind IN ('poster','preview')),
  bytes      INTEGER NOT NULL,
  width      INTEGER NOT NULL,
  height     INTEGER NOT NULL,
  created_at TEXT NOT NULL
);
