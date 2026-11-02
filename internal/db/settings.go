package db

import (
	"context"
	"database/sql"
	"errors"

	"katalog/internal/model"
)

const (
	keyBackground = "background_file"
	keyTheme      = "theme"
	DefaultTheme  = "dark"
	keyPaging     = "paging"
	DefaultPaging = "pages"
)

// Pagings are the allowed ways of browsing long lists: pages (buttons) or scroll.
var Pagings = map[string]bool{"pages": true, "scroll": true}

// Paging returns the way lists are browsed (default pages).
func (s *Store) Paging(ctx context.Context) (string, error) {
	var v string
	err := s.db.QueryRowContext(ctx, `SELECT value FROM settings WHERE key = ?`, keyPaging).Scan(&v)
	if errors.Is(err, sql.ErrNoRows) {
		return DefaultPaging, nil
	}
	return v, err
}

func (s *Store) SetPaging(ctx context.Context, paging string) error {
	if !Pagings[paging] {
		return model.FieldErrors{"paging": "musí být pages nebo scroll"}
	}
	_, err := s.db.ExecContext(ctx, `INSERT INTO settings(key, value) VALUES (?, ?)
		ON CONFLICT(key) DO UPDATE SET value = excluded.value`, keyPaging, paging)
	return err
}

// Themes are the allowed catalog themes.
var Themes = map[string]bool{"dark": true, "light": true}

// Theme returns the catalog theme (default dark).
func (s *Store) Theme(ctx context.Context) (string, error) {
	var v string
	err := s.db.QueryRowContext(ctx, `SELECT value FROM settings WHERE key = ?`, keyTheme).Scan(&v)
	if errors.Is(err, sql.ErrNoRows) {
		return DefaultTheme, nil
	}
	return v, err
}

func (s *Store) SetTheme(ctx context.Context, theme string) error {
	if !Themes[theme] {
		return model.FieldErrors{"theme": "musí být dark nebo light"}
	}
	_, err := s.db.ExecContext(ctx, `INSERT INTO settings(key, value) VALUES (?, ?)
		ON CONFLICT(key) DO UPDATE SET value = excluded.value`, keyTheme, theme)
	return err
}

// Background returns the catalog background file (nil if not set).
func (s *Store) Background(ctx context.Context) (*string, error) {
	var v string
	err := s.db.QueryRowContext(ctx, `SELECT value FROM settings WHERE key = ?`, keyBackground).Scan(&v)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &v, nil
}

// SetBackground sets the background to an existing file of kind background; nil removes it.
func (s *Store) SetBackground(ctx context.Context, file *string) error {
	return s.inTx(ctx, func(tx *sql.Tx) error {
		if file == nil {
			_, err := tx.ExecContext(ctx, `DELETE FROM settings WHERE key = ?`, keyBackground)
			return err
		}
		fe := model.FieldErrors{}
		if err := checkMedia(ctx, tx, fe, "background_file", file, model.KindBackground); err != nil {
			return err
		}
		if err := fe.Err(); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `INSERT INTO settings(key, value) VALUES (?, ?)
			ON CONFLICT(key) DO UPDATE SET value = excluded.value`, keyBackground, *file)
		return err
	})
}
