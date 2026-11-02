-- Episodes have an optional own image and GIF preview (otherwise the series image is used).
ALTER TABLE episodes ADD COLUMN poster_file TEXT;
ALTER TABLE episodes ADD COLUMN preview_file TEXT;
