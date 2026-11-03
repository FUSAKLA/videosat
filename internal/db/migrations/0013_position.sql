-- Where the viewer stopped in a film (episode_id 0) or an episode; the player continues from there.
CREATE TABLE play_position (
  title_id   INTEGER NOT NULL REFERENCES titles(id) ON DELETE CASCADE,
  episode_id INTEGER NOT NULL DEFAULT 0,
  seconds    INTEGER NOT NULL,
  duration   INTEGER NOT NULL DEFAULT 0,
  updated_at TEXT NOT NULL,
  PRIMARY KEY (title_id, episode_id)
);
