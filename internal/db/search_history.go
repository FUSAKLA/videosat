package db

import (
	"context"
	"database/sql"
	"strings"
	"time"

	"videosat/internal/model"
)

const maxSearchHistory = 50

// RecordSearch writes a successful query to the history (the same query is just promoted to the newest).
func (s *Store) RecordSearch(ctx context.Context, q string) error {
	q = strings.Join(strings.Fields(q), " ")
	if q == "" {
		return nil
	}
	used := time.Now().UTC().Format("2006-01-02T15:04:05.000000000Z") // fixed width: sorts as text
	return s.inTx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `INSERT INTO search_history(norm, q, used_at) VALUES (?, ?, ?)
			ON CONFLICT(norm) DO UPDATE SET q = excluded.q, used_at = excluded.used_at`, model.Fold(q), q, used); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `DELETE FROM search_history WHERE norm NOT IN
			(SELECT norm FROM search_history ORDER BY used_at DESC LIMIT ?)`, maxSearchHistory)
		return err
	})
}

// RecentSearches returns the newest queries (newest first).
func (s *Store) RecentSearches(ctx context.Context, limit int) ([]string, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT q FROM search_history ORDER BY used_at DESC LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []string{}
	for rows.Next() {
		var q string
		if err := rows.Scan(&q); err != nil {
			return nil, err
		}
		out = append(out, q)
	}
	return out, rows.Err()
}

// DeleteSearch removes one query from the history (the wording does not have to match in case or diacritics).
func (s *Store) DeleteSearch(ctx context.Context, q string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM search_history WHERE norm = ?`, model.Fold(strings.Join(strings.Fields(q), " ")))
	return err
}

// ClearSearches empties the history.
func (s *Store) ClearSearches(ctx context.Context) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM search_history`)
	return err
}
