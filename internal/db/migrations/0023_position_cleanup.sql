-- play_position.episode_id has no foreign key (0 means a film), so the position of an episode that was deleted stayed behind, was
-- counted in the progress of the series, and could be inherited by a new episode that got the same id. The positions of deleted
-- episodes go now, also when a season or a title takes its episodes with it (the triggers of the cascade fire too).
DELETE FROM play_position WHERE episode_id <> 0 AND episode_id NOT IN (SELECT id FROM episodes);

CREATE TRIGGER episodes_delete_position AFTER DELETE ON episodes
BEGIN
  DELETE FROM play_position WHERE episode_id = OLD.id;
END;
