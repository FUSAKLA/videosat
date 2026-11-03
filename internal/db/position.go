package db

import (
	"context"
	"database/sql"
	"errors"
)

// SavePosition remembers where the viewer is in a film (episodeID 0) or an episode, even a few seconds into it (that is how
// "continue" knows the episode was started and not finished). Near the end (last 5 %) or at the very start (second 0) it
// forgets the position instead, so a watched video starts from the beginning again.
func (s *Store) SavePosition(ctx context.Context, titleID, episodeID int64, seconds, duration int) error {
	if seconds < 1 || (duration > 0 && seconds*100 >= duration*95) {
		return s.ClearPosition(ctx, titleID, episodeID)
	}
	_, err := s.db.ExecContext(ctx, `INSERT INTO play_position(title_id, episode_id, seconds, duration, updated_at)
		SELECT id, ?, ?, ?, ? FROM titles WHERE id = ?
		ON CONFLICT(title_id, episode_id) DO UPDATE SET seconds = excluded.seconds, duration = excluded.duration, updated_at = excluded.updated_at`,
		episodeID, seconds, duration, now(), titleID)
	return err
}

// ClearPosition forgets the position.
func (s *Store) ClearPosition(ctx context.Context, titleID, episodeID int64) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM play_position WHERE title_id = ? AND episode_id = ?`, titleID, episodeID)
	return err
}

// Position returns the remembered second (0 when there is none).
func (s *Store) Position(ctx context.Context, titleID, episodeID int64) (int, error) {
	var sec int
	err := s.db.QueryRowContext(ctx, `SELECT seconds FROM play_position WHERE title_id = ? AND episode_id = ?`, titleID, episodeID).Scan(&sec)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil
	}
	return sec, err
}
