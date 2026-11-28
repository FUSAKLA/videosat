ALTER TABLE titles ADD COLUMN seen INTEGER NOT NULL DEFAULT 0;  -- the owner has seen it (set by watching it to the end or by hand; apart from the progress)
