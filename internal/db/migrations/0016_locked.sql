ALTER TABLE titles ADD COLUMN locked INTEGER NOT NULL DEFAULT 0;  -- the importer leaves a locked title alone: no episodes added, no links, images or metadata changed
