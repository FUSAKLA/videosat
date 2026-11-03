package db

import "context"

// MarkWatched remembers that an episode was watched to the end (it counts for the progress of its series).
func (s *Store) MarkWatched(ctx context.Context, titleID, episodeID int64) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO watched_episodes(episode_id, title_id, watched_at)
		SELECT e.id, se.title_id, ? FROM episodes e JOIN seasons se ON se.id = e.season_id WHERE e.id = ? AND se.title_id = ?
		ON CONFLICT(episode_id) DO NOTHING`, now(), episodeID, titleID)
	return err
}

// WatchProgress returns, for every title that was started and not finished, how far the viewer is in percent (1 to 99): a film
// by the remembered position, a series by the share of its episodes that were watched, plus the part of the ones being watched.
func (s *Store) WatchProgress(ctx context.Context) (map[int64]int, error) {
	out := map[int64]int{}

	// films and videos: the remembered position of the title itself
	rows, err := s.db.QueryContext(ctx, `SELECT p.title_id, p.seconds, p.duration FROM play_position p
		JOIN titles t ON t.id = p.title_id WHERE p.episode_id = 0 AND t.type <> 'series' AND p.duration > 0`)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var id int64
		var sec, dur int
		if err := rows.Scan(&id, &sec, &dur); err != nil {
			rows.Close()
			return nil, err
		}
		out[id] = clampPercent(100 * sec / dur)
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}

	// series: watched episodes + the fractions of the episodes that are in progress, over all episodes
	score := map[int64]float64{}
	rows, err = s.db.QueryContext(ctx, `SELECT title_id, COUNT(*) FROM watched_episodes GROUP BY title_id`)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var id int64
		var n int
		if err := rows.Scan(&id, &n); err != nil {
			rows.Close()
			return nil, err
		}
		score[id] += float64(n)
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}
	rows, err = s.db.QueryContext(ctx, `SELECT p.title_id, p.seconds, p.duration FROM play_position p
		JOIN titles t ON t.id = p.title_id WHERE p.episode_id <> 0 AND t.type = 'series' AND p.duration > 0`)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var id int64
		var sec, dur int
		if err := rows.Scan(&id, &sec, &dur); err != nil {
			rows.Close()
			return nil, err
		}
		score[id] += float64(sec) / float64(dur)
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}
	if len(score) == 0 {
		return out, nil
	}
	rows, err = s.db.QueryContext(ctx, `SELECT se.title_id, COUNT(*) FROM episodes e JOIN seasons se ON se.id = e.season_id GROUP BY se.title_id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		var n int
		if err := rows.Scan(&id, &n); err != nil {
			return nil, err
		}
		if sc, ok := score[id]; ok && n > 0 {
			if p := clampPercent(int(100 * sc / float64(n))); p > 0 {
				out[id] = p
			}
		}
	}
	return out, rows.Err()
}

// clampPercent keeps a progress that has started visible (at least 1) and a finished one out of the list (at most 99, the
// position is cleared near the end anyway).
func clampPercent(p int) int {
	switch {
	case p < 1:
		return 0
	case p > 99:
		return 99
	}
	return p
}
