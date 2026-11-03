ALTER TABLE titles ADD COLUMN download INTEGER NOT NULL DEFAULT 0;  -- the owner wants the video stored locally (set by hand, not by the importer)

-- One row per downloadable video: a film (episode_id NULL) or an episode of a series.
CREATE TABLE local_videos (
  id         INTEGER PRIMARY KEY,
  title_id   INTEGER NOT NULL REFERENCES titles(id) ON DELETE CASCADE,
  episode_id INTEGER REFERENCES episodes(id) ON DELETE CASCADE,
  status     TEXT NOT NULL DEFAULT 'queued' CHECK (status IN ('queued','downloading','done','failed')),
  file       TEXT,                       -- the file in the video directory, named by the server
  bytes      INTEGER NOT NULL DEFAULT 0, -- downloaded so far, the full size when done
  total      INTEGER NOT NULL DEFAULT 0, -- expected size, 0 when unknown yet
  error      TEXT,
  updated_at TEXT NOT NULL
);
CREATE UNIQUE INDEX ux_local_videos_film ON local_videos(title_id) WHERE episode_id IS NULL;
CREATE UNIQUE INDEX ux_local_videos_episode ON local_videos(episode_id) WHERE episode_id IS NOT NULL;
