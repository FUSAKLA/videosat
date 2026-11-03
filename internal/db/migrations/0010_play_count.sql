ALTER TABLE titles ADD COLUMN play_count INTEGER NOT NULL DEFAULT 0;  -- how many times the title was played (an episode of a series counts for the series); sorts the catalog
