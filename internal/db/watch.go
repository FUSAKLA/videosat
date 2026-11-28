package db

import (
	"context"
	"database/sql"
	"strings"
)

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
	rows, err = s.db.QueryContext(ctx, `SELECT se.title_id, COUNT(*) FROM episodes e JOIN seasons se ON se.id = e.season_id WHERE e.url NOT LIKE 'missing:%' GROUP BY se.title_id`)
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

// ResetProgress forgets how far the viewer is in the titles: the remembered positions, the watched episodes and the episode played last
// (the series then continues from its first episode). The number of plays stays. It returns how many titles it touched.
func (s *Store) ResetProgress(ctx context.Context, ids ...int64) (int, error) {
	if len(ids) == 0 {
		return 0, nil
	}
	marks := strings.TrimSuffix(strings.Repeat("?,", len(ids)), ",")
	args := make([]any, len(ids))
	for i, id := range ids {
		args[i] = id
	}
	n := 0
	err := s.inTx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `DELETE FROM play_position WHERE title_id IN (`+marks+`)`, args...); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM watched_episodes WHERE title_id IN (`+marks+`)`, args...); err != nil {
			return err
		}
		res, err := tx.ExecContext(ctx, `UPDATE titles SET last_episode_id = NULL WHERE id IN (`+marks+`)`, args...)
		if err != nil {
			return err
		}
		c, _ := res.RowsAffected()
		n = int(c)
		return nil
	})
	return n, err
}

// SeriesWatched tells whether every episode of the series was watched to the end (a series without episodes is not).
func (s *Store) SeriesWatched(ctx context.Context, titleID int64) (bool, error) {
	var total, seen int
	err := s.db.QueryRowContext(ctx, `SELECT
		(SELECT COUNT(*) FROM episodes e JOIN seasons se ON se.id = e.season_id WHERE se.title_id = ? AND e.url NOT LIKE 'missing:%'),
		(SELECT COUNT(*) FROM watched_episodes WHERE title_id = ?)`, titleID, titleID).Scan(&total, &seen)
	return total > 0 && seen >= total, err
}

// SetSeen marks the titles as seen (or not). The progress of a started title is a different thing and stays as it is.
func (s *Store) SetSeen(ctx context.Context, seen bool, ids ...int64) (int, error) {
	if len(ids) == 0 {
		return 0, nil
	}
	marks := strings.TrimSuffix(strings.Repeat("?,", len(ids)), ",")
	args := []any{seen}
	for _, id := range ids {
		args = append(args, id)
	}
	res, err := s.db.ExecContext(ctx, `UPDATE titles SET seen = ? WHERE id IN (`+marks+`)`, args...)
	if err != nil {
		return 0, err
	}
	n, _ := res.RowsAffected()
	return int(n), nil
}
