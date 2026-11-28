-- Stored videos that no longer belong to their title (its link changed, so the video is of another recording): the downloader deletes
-- the files and forgets them.
CREATE TABLE local_trash (
  file TEXT PRIMARY KEY
);
