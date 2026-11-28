-- The height of the picture (px) of a recording: of a film (titles) and of an episode. NULL = not known (a recording that was not looked at).
ALTER TABLE titles ADD COLUMN resolution INTEGER;
ALTER TABLE episodes ADD COLUMN resolution INTEGER;
