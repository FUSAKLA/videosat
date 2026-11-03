ALTER TABLE titles ADD COLUMN tmdb_id INTEGER;       -- the film / series on TMDB (set by the importer, not by editing)
ALTER TABLE titles ADD COLUMN tmdb_percent INTEGER;  -- TMDB user score as a percentage (vote_average * 10)
