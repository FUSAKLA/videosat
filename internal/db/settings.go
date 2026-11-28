package db

import (
	"context"
	"database/sql"
	"errors"
	"slices"
	"strconv"

	"videosat/internal/model"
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

const (
	keyTileCols     = "tile_cols"
	DefaultTileCols = 7
	MinTileCols     = 4
	MaxTileCols     = 8
)

// TileCols is how many tiles a row of the catalog has (fewer = bigger tiles, easier to read from a distance).
func (s *Store) TileCols(ctx context.Context) (int, error) {
	var v string
	err := s.db.QueryRowContext(ctx, `SELECT value FROM settings WHERE key = ?`, keyTileCols).Scan(&v)
	if errors.Is(err, sql.ErrNoRows) {
		return DefaultTileCols, nil
	}
	if err != nil {
		return 0, err
	}
	n, convErr := strconv.Atoi(v)
	if convErr != nil || n < MinTileCols || n > MaxTileCols {
		return DefaultTileCols, nil
	}
	return n, nil
}

func (s *Store) SetTileCols(ctx context.Context, n int) error {
	if n < MinTileCols || n > MaxTileCols {
		return model.FieldErrors{"tile_cols": "musí být od 4 do 8"}
	}
	_, err := s.db.ExecContext(ctx, `INSERT INTO settings(key, value) VALUES (?, ?)
		ON CONFLICT(key) DO UPDATE SET value = excluded.value`, keyTileCols, strconv.Itoa(n))
	return err
}

const (
	keyCollTitles     = "coll_titles"
	CollTitlesGrouped = "grouped" // the titles of a collection are only in its tile
	CollTitlesApart   = "apart"   // the collection has its tile and its titles are shown on their own as well
)

// CollTitles tells how the titles of a collection are listed in the catalog (default grouped).
func (s *Store) CollTitles(ctx context.Context) (string, error) {
	var v string
	err := s.db.QueryRowContext(ctx, `SELECT value FROM settings WHERE key = ?`, keyCollTitles).Scan(&v)
	if errors.Is(err, sql.ErrNoRows) || v != CollTitlesApart {
		return CollTitlesGrouped, nil
	}
	return v, err
}

func (s *Store) SetCollTitles(ctx context.Context, v string) error {
	if v != CollTitlesGrouped && v != CollTitlesApart {
		return model.FieldErrors{"coll_titles": "musí být grouped nebo apart"}
	}
	_, err := s.db.ExecContext(ctx, `INSERT INTO settings(key, value) VALUES (?, ?)
		ON CONFLICT(key) DO UPDATE SET value = excluded.value`, keyCollTitles, v)
	return err
}

const (
	keyUIScale     = "ui_scale"
	DefaultUIScale = 100
)

// UIScales are the allowed sizes of the text and the controls of the catalog, in percent of the normal one.
var UIScales = []int{70, 80, 90, 100, 110, 120}

// UIScale is how big the text and the controls of the catalog are (percent, default 100): a projector far away may need
// something else than the screen of a computer.
func (s *Store) UIScale(ctx context.Context) (int, error) {
	var v string
	err := s.db.QueryRowContext(ctx, `SELECT value FROM settings WHERE key = ?`, keyUIScale).Scan(&v)
	if errors.Is(err, sql.ErrNoRows) {
		return DefaultUIScale, nil
	}
	if err != nil {
		return 0, err
	}
	if n, convErr := strconv.Atoi(v); convErr == nil && slices.Contains(UIScales, n) {
		return n, nil
	}
	return DefaultUIScale, nil
}

func (s *Store) SetUIScale(ctx context.Context, n int) error {
	if !slices.Contains(UIScales, n) {
		return model.FieldErrors{"ui_scale": "musí být 70, 80, 90, 100, 110 nebo 120"}
	}
	_, err := s.db.ExecContext(ctx, `INSERT INTO settings(key, value) VALUES (?, ?)
		ON CONFLICT(key) DO UPDATE SET value = excluded.value`, keyUIScale, strconv.Itoa(n))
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

// SettingsPatch is a change of the appearance settings: only what is set is changed.
type SettingsPatch struct {
	SetBackground bool    // change the background: Background is the file, nil removes it
	Background    *string // the file of the background (a media file of the kind background)
	Theme         *string
	Paging        *string
}

// ApplySettings changes the appearance settings together: everything is checked first and written in one transaction, so a patch
// with one invalid field changes nothing.
func (s *Store) ApplySettings(ctx context.Context, p SettingsPatch) error {
	return s.inTx(ctx, func(tx *sql.Tx) error {
		fe := model.FieldErrors{}
		if p.Theme != nil && !Themes[*p.Theme] {
			fe["theme"] = "musí být dark nebo light"
		}
		if p.Paging != nil && !Pagings[*p.Paging] {
			fe["paging"] = "musí být pages nebo scroll"
		}
		if p.SetBackground && p.Background != nil {
			if err := checkMedia(ctx, tx, fe, "background_file", p.Background, model.KindBackground); err != nil {
				return err
			}
		}
		if err := fe.Err(); err != nil {
			return err
		}
		put := func(key, value string) error {
			_, err := tx.ExecContext(ctx, `INSERT INTO settings(key, value) VALUES (?, ?)
				ON CONFLICT(key) DO UPDATE SET value = excluded.value`, key, value)
			return err
		}
		if p.SetBackground {
			if p.Background == nil {
				if _, err := tx.ExecContext(ctx, `DELETE FROM settings WHERE key = ?`, keyBackground); err != nil {
					return err
				}
			} else if err := put(keyBackground, *p.Background); err != nil {
				return err
			}
		}
		if p.Theme != nil {
			if err := put(keyTheme, *p.Theme); err != nil {
				return err
			}
		}
		if p.Paging != nil {
			if err := put(keyPaging, *p.Paging); err != nil {
				return err
			}
		}
		return nil
	})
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

// Setting returns a stored setting; ok is false when it was never set.
func (s *Store) Setting(ctx context.Context, key string) (value string, ok bool, err error) {
	err = s.db.QueryRowContext(ctx, `SELECT value FROM settings WHERE key = ?`, key).Scan(&value)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}
	return value, err == nil, err
}

// SetSetting stores a setting (replacing the previous value).
func (s *Store) SetSetting(ctx context.Context, key, value string) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO settings(key, value) VALUES (?, ?)
		ON CONFLICT(key) DO UPDATE SET value = excluded.value`, key, value)
	return err
}

// DeleteSetting forgets a setting so that its default applies again.
func (s *Store) DeleteSetting(ctx context.Context, key string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM settings WHERE key = ?`, key)
	return err
}

// Keys of the settings that are edited in the administration (see Settings in the pages).
const (
	SettingVideoDir      = "video_dir"
	SettingVideoDownload = "video_download"
	SettingStream        = "stream"
	SettingTMDBKey       = "tmdb_key"
	SettingFirecrawlKey  = "firecrawl_key"
	SettingAdminOpen     = "admin_open" // "1": the administration needs no login
	SettingAPIOpen       = "api_open"   // "1": the API needs no token
	SettingPINHash       = "admin_pin_hash"
	SettingTokenHash     = "api_token_hash"
)
