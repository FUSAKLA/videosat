package db

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"syscall"

	"videosat/internal/model"
)

type TagCount struct {
	ID    int64  `json:"id"`
	Name  string `json:"name"`
	Count int    `json:"count"`
}

func (s *Store) ListTags(ctx context.Context) ([]TagCount, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT t.id, t.name, COUNT(x.title_id) FROM tags t
		LEFT JOIN title_tags x ON x.tag_id = t.id GROUP BY t.id ORDER BY t.name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []TagCount{}
	for rows.Next() {
		var t TagCount
		if err := rows.Scan(&t.ID, &t.Name, &t.Count); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// RenameTag renames a tag; a match with an existing tag is a merge.
func (s *Store) RenameTag(ctx context.Context, id int64, name string) error {
	name = model.NormalizeTag(name)
	if n := len([]rune(name)); n < 1 || n > 40 {
		return model.FieldErrors{"name": "povinné, 1 až 40 znaků"}
	}
	return s.inTx(ctx, func(tx *sql.Tx) error {
		var cur string
		if err := tx.QueryRowContext(ctx, `SELECT name FROM tags WHERE id = ?`, id).Scan(&cur); errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		} else if err != nil {
			return err
		}
		var otherID int64
		err := tx.QueryRowContext(ctx, `SELECT id FROM tags WHERE name = ? AND id <> ?`, name, id).Scan(&otherID)
		switch {
		case errors.Is(err, sql.ErrNoRows):
			_, err = tx.ExecContext(ctx, `UPDATE tags SET name = ? WHERE id = ?`, name, id)
			return err
		case err != nil:
			return err
		}
		if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO title_tags(title_id, tag_id) SELECT title_id, ? FROM title_tags WHERE tag_id = ?`, otherID, id); err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `DELETE FROM tags WHERE id = ?`, id)
		return err
	})
}

func (s *Store) DeleteTag(ctx context.Context, id int64) error {
	return s.deleteByID(ctx, `DELETE FROM tags WHERE id = ?`, id)
}

// AddMedia records a media file.
func (s *Store) AddMedia(ctx context.Context, m model.MediaFile) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO media(file, kind, bytes, width, height, created_at) VALUES (?,?,?,?,?,?)`,
		m.File, m.Kind, m.Bytes, m.Width, m.Height, now())
	return err
}

type MediaUse struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
}

type MediaInfo struct {
	model.MediaFile
	UsedBy []MediaUse `json:"used_by"`
}

func (s *Store) usage(ctx context.Context) (map[string][]MediaUse, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, name, poster_file, preview_file FROM titles
		WHERE poster_file IS NOT NULL OR preview_file IS NOT NULL ORDER BY name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	use := map[string][]MediaUse{}
	for rows.Next() {
		var u MediaUse
		var poster, preview sql.NullString
		if err := rows.Scan(&u.ID, &u.Name, &poster, &preview); err != nil {
			return nil, err
		}
		for _, f := range []sql.NullString{poster, preview} {
			if f.Valid {
				use[f.String] = append(use[f.String], u)
			}
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	erows, err := s.db.QueryContext(ctx, `SELECT t.id, t.name, e.number, e.poster_file, e.preview_file FROM episodes e
		JOIN seasons s ON s.id = e.season_id JOIN titles t ON t.id = s.title_id
		WHERE e.poster_file IS NOT NULL OR e.preview_file IS NOT NULL ORDER BY t.name, e.number`)
	if err != nil {
		return nil, err
	}
	defer erows.Close()
	for erows.Next() {
		var u MediaUse
		var number int
		var poster, preview sql.NullString
		if err := erows.Scan(&u.ID, &u.Name, &number, &poster, &preview); err != nil {
			return nil, err
		}
		u.Name += " (epizoda " + strconv.Itoa(number) + ")"
		for _, f := range []sql.NullString{poster, preview} {
			if f.Valid {
				use[f.String] = append(use[f.String], u)
			}
		}
	}
	if err := erows.Err(); err != nil {
		return nil, err
	}
	if bg, err := s.Background(ctx); err != nil {
		return nil, err
	} else if bg != nil {
		use[*bg] = append(use[*bg], MediaUse{Name: "Pozadí katalogu"})
	}
	return use, nil
}

func (s *Store) ListMedia(ctx context.Context) ([]MediaInfo, error) {
	use, err := s.usage(ctx)
	if err != nil {
		return nil, err
	}
	rows, err := s.db.QueryContext(ctx, `SELECT file, kind, bytes, width, height FROM media ORDER BY created_at DESC, file`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []MediaInfo{}
	for rows.Next() {
		var m MediaInfo
		if err := rows.Scan(&m.File, &m.Kind, &m.Bytes, &m.Width, &m.Height); err != nil {
			return nil, err
		}
		m.UsedBy = use[m.File]
		if m.UsedBy == nil {
			m.UsedBy = []MediaUse{}
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// DeleteMedia removes the record if nobody uses it (the caller deletes the file).
func (s *Store) DeleteMedia(ctx context.Context, file string) error {
	use, err := s.usage(ctx)
	if err != nil {
		return err
	}
	if u := use[file]; len(u) > 0 {
		names := make([]string, len(u))
		for i := range u {
			names[i] = u[i].Name
		}
		return &InUseError{UsedBy: names}
	}
	res, err := s.db.ExecContext(ctx, `DELETE FROM media WHERE file = ?`, file)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

type Stats struct {
	Titles     int   `json:"titles"`
	MediaFiles int   `json:"media_files"`
	MediaBytes int64 `json:"media_bytes"`
	DiskFree   int64 `json:"disk_free_bytes"`
}

func (s *Store) Stats(ctx context.Context, dataDir string) (Stats, error) {
	var st Stats
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM titles`).Scan(&st.Titles); err != nil {
		return st, err
	}
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*), COALESCE(SUM(bytes), 0) FROM media`).Scan(&st.MediaFiles, &st.MediaBytes); err != nil {
		return st, err
	}
	var fs syscall.Statfs_t
	if err := syscall.Statfs(dataDir, &fs); err != nil {
		return st, fmt.Errorf("free disk space: %w", err)
	}
	st.DiskFree = int64(fs.Bavail) * int64(fs.Bsize)
	return st, nil
}

// AddToCollection puts the titles into a collection (the ones that are in it already stay as they are).
func (s *Store) AddToCollection(ctx context.Context, ids []int64, name string) error {
	name = strings.Join(strings.Fields(name), " ")
	if name == "" {
		return model.FieldErrors{"collection": "povinné"}
	}
	if len([]rune(name)) > 100 {
		return model.FieldErrors{"collection": "nejvýše 100 znaků"}
	}
	return s.inTx(ctx, func(tx *sql.Tx) error {
		for _, id := range ids {
			if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO title_collections(title_id, name) SELECT id, ? FROM titles WHERE id = ?`, name, id); err != nil {
				return err
			}
		}
		return nil
	})
}

// RemoveFromCollection takes one title out of a collection.
func (s *Store) RemoveFromCollection(ctx context.Context, id int64, name string) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM title_collections WHERE title_id = ? AND name = ?`, id, name)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// AddTagToTitles puts a tag (a new or an existing one) on the titles.
func (s *Store) AddTagToTitles(ctx context.Context, ids []int64, name string) error {
	name = model.NormalizeTag(name)
	if n := len([]rune(name)); n < 1 || n > 40 {
		return model.FieldErrors{"tag": "povinné, 1 až 40 znaků"}
	}
	return s.inTx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO tags(name) VALUES (?)`, name); err != nil {
			return err
		}
		for _, id := range ids {
			if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO title_tags(title_id, tag_id) SELECT ?, t.id FROM tags t, titles x WHERE t.name = ? AND x.id = ?`, id, name, id); err != nil {
				return err
			}
		}
		return nil
	})
}

// RemoveTagFromTitle takes a tag off one title; a tag nobody has any more is deleted.
func (s *Store) RemoveTagFromTitle(ctx context.Context, id int64, name string) error {
	return s.inTx(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, `DELETE FROM title_tags WHERE title_id = ? AND tag_id IN (SELECT id FROM tags WHERE name = ?)`, id, name)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return ErrNotFound
		}
		_, err = tx.ExecContext(ctx, `DELETE FROM tags WHERE id NOT IN (SELECT tag_id FROM title_tags)`)
		return err
	})
}

// RenameTagByName renames a tag everywhere; a match with an existing tag is a merge.
func (s *Store) RenameTagByName(ctx context.Context, from, to string) error {
	var id int64
	if err := s.db.QueryRowContext(ctx, `SELECT id FROM tags WHERE name = ?`, from).Scan(&id); errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	} else if err != nil {
		return err
	}
	return s.RenameTag(ctx, id, to)
}

// RenameCollection renames a collection for all its titles; a match with an existing one is a merge.
func (s *Store) RenameCollection(ctx context.Context, from, to string) error {
	to = strings.Join(strings.Fields(to), " ")
	if to == "" || len([]rune(to)) > 100 {
		return model.FieldErrors{"collection": "povinné, nejvýše 100 znaků"}
	}
	return s.inTx(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, `UPDATE OR IGNORE title_collections SET name = ? WHERE name = ?`, to, from)
		if err != nil {
			return err
		}
		n, _ := res.RowsAffected()
		// titles that were in both stay in the target only
		res, err = tx.ExecContext(ctx, `DELETE FROM title_collections WHERE name = ?`, from)
		if err != nil {
			return err
		}
		m, _ := res.RowsAffected()
		if n+m == 0 {
			return ErrNotFound
		}
		return nil
	})
}
