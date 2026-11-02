ALTER TABLE titles ADD COLUMN pinned INTEGER NOT NULL DEFAULT 0;           -- shown first in the catalog
ALTER TABLE titles ADD COLUMN last_episode_id INTEGER REFERENCES episodes(id) ON DELETE SET NULL;  -- the episode played last
