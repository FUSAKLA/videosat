-- Episodes that were watched to the end; with the remembered positions they give the progress bar of a series in the catalog.
CREATE TABLE watched_episodes (
  episode_id INTEGER PRIMARY KEY REFERENCES episodes(id) ON DELETE CASCADE,
  title_id   INTEGER NOT NULL REFERENCES titles(id) ON DELETE CASCADE,
  watched_at TEXT NOT NULL
);
CREATE INDEX ix_watched_title ON watched_episodes(title_id);
