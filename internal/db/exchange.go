package db

import (
	"context"
	"database/sql"
	"errors"

	"videosat/internal/model"
)

// ImportTx is the set of writes of a catalog import. All of them run in one transaction (Store.Import): when one fails, nothing
// of the import stays in the database.
type ImportTx struct {
	ctx context.Context
	tx  *sql.Tx
}

// Import runs fn in one transaction; an error from fn rolls everything back.
func (s *Store) Import(ctx context.Context, fn func(*ImportTx) error) error {
	return s.inTx(ctx, func(tx *sql.Tx) error { return fn(&ImportTx{ctx: ctx, tx: tx}) })
}

// CreateTitle creates a title with its seasons and episodes.
func (t *ImportTx) CreateTitle(in model.TitleInput) (int64, error) {
	return createTitle(t.ctx, t.tx, in)
}

// UpdateTitle stores the full (merged) fields of a title; its seasons are not touched.
func (t *ImportTx) UpdateTitle(id int64, in model.TitleInput) error {
	return updateTitle(t.ctx, t.tx, id, in)
}

// SetTMDB sets the title's page on TMDB and its score (the importer's lookup does it too, editing does not).
func (t *ImportTx) SetTMDB(id int64, tmdbID, percent *int) error {
	_, err := t.tx.ExecContext(t.ctx, `UPDATE titles SET tmdb_id = ?, tmdb_percent = ? WHERE id = ?`, nint(tmdbID), nint(percent), id)
	return err
}

// AddSeason adds a season (with its episodes) to a title.
func (t *ImportTx) AddSeason(titleID int64, si model.SeasonInput) (int64, error) {
	si.Normalize()
	if err := si.Validate().Err(); err != nil {
		return 0, err
	}
	return insertSeason(t.ctx, t.tx, titleID, si)
}

// SetSeasonName renames a season.
func (t *ImportTx) SetSeasonName(seasonID int64, name *string) error {
	_, err := t.tx.ExecContext(t.ctx, `UPDATE seasons SET name = ? WHERE id = ?`, nstr(name), seasonID)
	return err
}

// AddEpisode adds an episode with the given number to a season.
func (t *ImportTx) AddEpisode(seasonID int64, ei model.EpisodeInput) (int64, error) {
	ei.Normalize()
	if err := ei.Validate().Err(); err != nil {
		return 0, err
	}
	if ei.Number == nil {
		return 0, model.FieldErrors{"number": "povinné"}
	}
	if ex, err := findURL(t.ctx, t.tx, ei.URL, 0, 0); err != nil {
		return 0, err
	} else if ex != nil {
		return 0, dupError(ex)
	}
	var titleID int64
	if err := t.tx.QueryRowContext(t.ctx, `SELECT title_id FROM seasons WHERE id = ?`, seasonID).Scan(&titleID); errors.Is(err, sql.ErrNoRows) {
		return 0, ErrNotFound
	} else if err != nil {
		return 0, err
	}
	res, err := t.tx.ExecContext(t.ctx, `INSERT INTO episodes(season_id, number, name, url, runtime_min, resolution) VALUES (?,?,?,?,?,?)`,
		seasonID, *ei.Number, nstr(ei.Name), storedURL(ei.URL, seasonID, *ei.Number), nint(ei.RuntimeMin), nint(ei.Resolution))
	if err != nil {
		return 0, err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return 0, err
	}
	return id, syncDownloads(t.ctx, t.tx, titleID)
}

// UpdateEpisode stores the full (merged) fields of an episode.
func (t *ImportTx) UpdateEpisode(id int64, ei model.EpisodeInput) error {
	return updateEpisode(t.ctx, t.tx, id, ei)
}
