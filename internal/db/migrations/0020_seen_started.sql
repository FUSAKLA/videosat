-- A title that is being watched has been seen: the ones that have a remembered position or watched episodes get the mark.
UPDATE titles SET seen = 1
 WHERE id IN (SELECT title_id FROM play_position) OR id IN (SELECT title_id FROM watched_episodes);
