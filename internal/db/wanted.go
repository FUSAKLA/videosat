package db

import "context"

// WantedRow is one entry of the importer's wanted list; the importer owns the format of Spec.
type WantedRow struct {
	Key  string
	Spec string
}

// ListWanted returns the wanted list in the order it was entered.
func (s *Store) ListWanted(ctx context.Context) ([]WantedRow, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT key, spec FROM wanted ORDER BY position, key`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []WantedRow
	for rows.Next() {
		var r WantedRow
		if err := rows.Scan(&r.Key, &r.Spec); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// SaveWanted adds an entry or replaces the entry with the same key (it keeps its place in the list).
// A changed key (a renamed title) is passed as oldKey so the entry is replaced instead of duplicated.
func (s *Store) SaveWanted(ctx context.Context, oldKey string, r WantedRow) error {
	if oldKey == "" {
		oldKey = r.Key
	}
	res, err := s.db.ExecContext(ctx, `UPDATE wanted SET key = ?, spec = ? WHERE key = ?`, r.Key, r.Spec, oldKey)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n > 0 {
		return nil
	}
	_, err = s.db.ExecContext(ctx, `INSERT INTO wanted(key, spec, position, created_at)
		VALUES (?, ?, COALESCE((SELECT MAX(position) FROM wanted), 0) + 1, ?)`, r.Key, r.Spec, now())
	return err
}

// DeleteWanted removes the entry; a missing one is not an error.
func (s *Store) DeleteWanted(ctx context.Context, key string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM wanted WHERE key = ?`, key)
	return err
}
