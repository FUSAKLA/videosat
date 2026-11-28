-- Positions saved by clicking through a video (less than 5 minutes, or half of a shorter one) are not progress: forget them,
-- and take the seen mark back from the titles that only had those (nothing watched, no play counted).
DELETE FROM play_position
 WHERE seconds < MIN(300, CASE WHEN duration > 0 THEN duration / 2 ELSE 300 END);
UPDATE titles SET seen = 0
 WHERE seen = 1 AND play_count = 0
   AND id NOT IN (SELECT title_id FROM play_position)
   AND id NOT IN (SELECT title_id FROM watched_episodes);
