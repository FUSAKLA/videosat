package db

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"

	"videosat/internal/model"
)

func nextNumber(ctx context.Context, q execer, query string, id int64) (int, error) {
	var max sql.NullInt64
	if err := q.QueryRowContext(ctx, query, id).Scan(&max); err != nil {
		return 0, err
	}
	return int(max.Int64) + 1, nil
}

// checkEpisodeMedia verifies that the episode's media files exist and returns field error descriptions.
func checkEpisodeMedia(ctx context.Context, q execer, ei *model.EpisodeInput) (model.FieldErrors, error) {
	fe := model.FieldErrors{}
	if err := checkMedia(ctx, q, fe, "poster_file", ei.PosterFile, model.KindPoster); err != nil {
		return nil, err
	}
	if err := checkMedia(ctx, q, fe, "preview_file", ei.PreviewFile, model.KindPreview); err != nil {
		return nil, err
	}
	return fe, nil
}

// insertSeason inserts a season including nested episodes (the number is computed when omitted).
func insertSeason(ctx context.Context, tx *sql.Tx, titleID int64, si model.SeasonInput) (int64, error) {
	var number int
	if si.Number != nil {
		number = *si.Number
		var n int
		if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM seasons WHERE title_id = ? AND number = ?`, titleID, number).Scan(&n); err != nil {
			return 0, err
		}
		if n > 0 {
			return 0, model.FieldErrors{"number": "řada s tímto číslem už existuje"}
		}
	} else {
		var err error
		if number, err = nextNumber(ctx, tx, `SELECT MAX(number) FROM seasons WHERE title_id = ?`, titleID); err != nil {
			return 0, err
		}
	}
	res, err := tx.ExecContext(ctx, `INSERT INTO seasons(title_id, number, name) VALUES (?,?,?)`, titleID, number, nstr(si.Name))
	if err != nil {
		return 0, err
	}
	sid, err := res.LastInsertId()
	if err != nil {
		return 0, err
	}
	for i, ei := range si.Episodes {
		n := 0
		if ei.Number != nil {
			n = *ei.Number
		}
		if n == 0 {
			if n, err = nextNumber(ctx, tx, `SELECT MAX(number) FROM episodes WHERE season_id = ?`, sid); err != nil {
				return 0, err
			}
		}
		if ex, err := findURL(ctx, tx, ei.URL, 0, 0); err != nil {
			return 0, err
		} else if ex != nil {
			return 0, dupError(ex)
		}
		if fe, err := checkEpisodeMedia(ctx, tx, &ei); err != nil {
			return 0, err
		} else if err := fe.Err(); err != nil {
			return 0, err
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO episodes(season_id, number, name, url, runtime_min, resolution, poster_file, preview_file) VALUES (?,?,?,?,?,?,?,?)`,
			sid, n, nstr(ei.Name), storedURL(ei.URL, sid, n), nint(ei.RuntimeMin), nint(ei.Resolution), nstr(ei.PosterFile), nstr(ei.PreviewFile)); err != nil {
			return 0, fmt.Errorf("epizoda %d: %w", i, err)
		}
	}
	return sid, nil
}

// AddSeason adds a season to a series.
func (s *Store) AddSeason(ctx context.Context, titleID int64, si model.SeasonInput) (int64, error) {
	si.Normalize()
	if err := si.Validate().Err(); err != nil {
		return 0, err
	}
	var sid int64
	err := s.inTx(ctx, func(tx *sql.Tx) error {
		var typ string
		if err := tx.QueryRowContext(ctx, `SELECT type FROM titles WHERE id = ?`, titleID).Scan(&typ); errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		} else if err != nil {
			return err
		}
		if typ != model.TypeSeries {
			return model.FieldErrors{"type": "řady lze přidávat jen k seriálu"}
		}
		var err error
		if sid, err = insertSeason(ctx, tx, titleID, si); err != nil {
			return err
		}
		return syncDownloads(ctx, tx, titleID)
	})
	return sid, err
}

func (s *Store) GetSeason(ctx context.Context, id int64) (*model.Season, int64, error) {
	var se model.Season
	var titleID int64
	var name sql.NullString
	err := s.db.QueryRowContext(ctx, `SELECT id, title_id, number, name FROM seasons WHERE id = ?`, id).Scan(&se.ID, &titleID, &se.Number, &name)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, 0, ErrNotFound
	}
	if err != nil {
		return nil, 0, err
	}
	se.Name = fromStr(name)
	return &se, titleID, nil
}

// UpdateSeason stores the full (merged) season input.
func (s *Store) UpdateSeason(ctx context.Context, id int64, si model.SeasonInput) error {
	si.Normalize()
	si.Episodes = nil
	if err := si.Validate().Err(); err != nil {
		return err
	}
	if si.Number == nil {
		return model.FieldErrors{"number": "povinné"}
	}
	return s.inTx(ctx, func(tx *sql.Tx) error {
		var titleID int64
		if err := tx.QueryRowContext(ctx, `SELECT title_id FROM seasons WHERE id = ?`, id).Scan(&titleID); errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		} else if err != nil {
			return err
		}
		var n int
		if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM seasons WHERE title_id = ? AND number = ? AND id <> ?`, titleID, *si.Number, id).Scan(&n); err != nil {
			return err
		}
		if n > 0 {
			return model.FieldErrors{"number": "řada s tímto číslem už existuje"}
		}
		_, err := tx.ExecContext(ctx, `UPDATE seasons SET number = ?, name = ? WHERE id = ?`, *si.Number, nstr(si.Name), id)
		return err
	})
}

func (s *Store) DeleteSeason(ctx context.Context, id int64) error {
	return s.deleteByID(ctx, `DELETE FROM seasons WHERE id = ?`, id)
}

// BulkResult is the response of a bulk episode insert. Conflicts and Errors are filled only for dryRun.
type BulkResult struct {
	Created   []model.Episode `json:"created"`
	Skipped   []Conflict      `json:"skipped"`
	Conflicts []Conflict      `json:"conflicts,omitempty"`
	Errors    []RowError      `json:"errors,omitempty"`
}

// errDryRun rolls the transaction back after a trial run.
var errDryRun = errors.New("dry run")

// AddEpisodes inserts episodes into a season in one transaction. On an error or a duplicate
// (without skipDuplicates) nothing is written and a *BulkError is returned. With dryRun nothing is ever written
// and the result contains all found conflicts and errors (the basis for a preview before saving).
func (s *Store) AddEpisodes(ctx context.Context, seasonID int64, eps []model.EpisodeInput, skipDuplicates, dryRun bool) (*BulkResult, error) {
	res := &BulkResult{Created: []model.Episode{}, Skipped: []Conflict{}}
	bulk := &BulkError{Conflicts: []Conflict{}, Errors: []RowError{}}
	err := s.inTx(ctx, func(tx *sql.Tx) error {
		var titleID int64
		if err := tx.QueryRowContext(ctx, `SELECT title_id FROM seasons WHERE id = ?`, seasonID).Scan(&titleID); errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		} else if err != nil {
			return err
		}
		var max sql.NullInt64
		if err := tx.QueryRowContext(ctx, `SELECT MAX(number) FROM episodes WHERE season_id = ?`, seasonID).Scan(&max); err != nil {
			return err
		}
		next := int(max.Int64) + 1
		used := map[int]bool{}
		rows, err := tx.QueryContext(ctx, `SELECT number FROM episodes WHERE season_id = ?`, seasonID)
		if err != nil {
			return err
		}
		for rows.Next() {
			var n int
			if err := rows.Scan(&n); err != nil {
				rows.Close()
				return err
			}
			used[n] = true
		}
		rows.Close()

		for i, ei := range eps {
			ei.Normalize()
			if fe := ei.Validate(); len(fe) > 0 {
				for f, m := range fe {
					bulk.Errors = append(bulk.Errors, RowError{Index: i, Field: f, Message: m})
				}
				continue
			}
			if fe, err := checkEpisodeMedia(ctx, tx, &ei); err != nil {
				return err
			} else if len(fe) > 0 {
				for f, m := range fe {
					bulk.Errors = append(bulk.Errors, RowError{Index: i, Field: f, Message: m})
				}
				continue
			}
			ex, err := findURL(ctx, tx, ei.URL, 0, 0)
			if err != nil {
				return err
			}
			if ex != nil {
				bulk.Conflicts = append(bulk.Conflicts, Conflict{Index: i, Existing: *ex})
				res.Skipped = append(res.Skipped, Conflict{Index: i, Existing: *ex})
				continue
			}
			number := next
			if ei.Number != nil {
				number = *ei.Number
			}
			if used[number] {
				bulk.Errors = append(bulk.Errors, RowError{Index: i, Field: "number", Message: "epizoda s tímto číslem už v řadě je"})
				continue
			}
			used[number] = true
			if number >= next {
				next = number + 1
			}
			r, err := tx.ExecContext(ctx, `INSERT INTO episodes(season_id, number, name, url, runtime_min, resolution, poster_file, preview_file) VALUES (?,?,?,?,?,?,?,?)`,
				seasonID, number, nstr(ei.Name), storedURL(ei.URL, seasonID, number), nint(ei.RuntimeMin), nint(ei.Resolution), nstr(ei.PosterFile), nstr(ei.PreviewFile))
			if err != nil {
				return err
			}
			id, _ := r.LastInsertId()
			res.Created = append(res.Created, model.Episode{ID: id, Number: number, Name: ei.Name, URL: ei.URL, RuntimeMin: ei.RuntimeMin, PosterFile: ei.PosterFile, PreviewFile: ei.PreviewFile})
		}
		if dryRun {
			return errDryRun
		}
		if len(bulk.Errors) > 0 || (len(bulk.Conflicts) > 0 && !skipDuplicates) {
			return bulk
		}
		return syncDownloads(ctx, tx, titleID)
	})
	if errors.Is(err, errDryRun) {
		res.Conflicts, res.Errors = bulk.Conflicts, bulk.Errors
		return res, nil
	}
	if err != nil {
		return nil, err
	}
	return res, nil
}

func (s *Store) GetEpisode(ctx context.Context, id int64) (*model.Episode, error) {
	return getEpisode(ctx, s.db, id)
}

func getEpisode(ctx context.Context, q execer, id int64) (*model.Episode, error) {
	var ep model.Episode
	var name, poster, preview sql.NullString
	var runtime, resolution sql.NullInt64
	err := q.QueryRowContext(ctx, `SELECT id, number, name, url, runtime_min, resolution, poster_file, preview_file FROM episodes WHERE id = ?`, id).
		Scan(&ep.ID, &ep.Number, &name, &ep.URL, &runtime, &resolution, &poster, &preview)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	ep.URL = episodeURL(ep.URL)
	ep.Name, ep.RuntimeMin, ep.Resolution = fromStr(name), fromInt(runtime), fromInt(resolution)
	ep.PosterFile, ep.PreviewFile = fromStr(poster), fromStr(preview)
	return &ep, nil
}

// UpdateEpisode stores the full (merged) episode input. An occupied number is swapped
// (for the ↑ ↓ buttons in the administration).
func (s *Store) UpdateEpisode(ctx context.Context, id int64, ei model.EpisodeInput) error {
	return s.inTx(ctx, func(tx *sql.Tx) error { return updateEpisode(ctx, tx, id, ei) })
}

// ModifyEpisode changes an episode in one transaction, like ModifyTitle: change gets the episode as it is stored now and its input
// to edit, and returns whether it changed anything.
func (s *Store) ModifyEpisode(ctx context.Context, id int64, change func(cur model.Episode, in *model.EpisodeInput) bool) error {
	return s.inTx(ctx, func(tx *sql.Tx) error {
		cur, err := getEpisode(ctx, tx, id)
		if err != nil {
			return err
		}
		in := cur.Input()
		if !change(*cur, &in) {
			return nil
		}
		return updateEpisode(ctx, tx, id, in)
	})
}

func updateEpisode(ctx context.Context, tx *sql.Tx, id int64, ei model.EpisodeInput) error {
	ei.Normalize()
	if err := ei.Validate().Err(); err != nil {
		return err
	}
	if ei.Number == nil {
		return model.FieldErrors{"number": "povinné"}
	}
	var seasonID, titleID int64
	var oldNumber int
	var oldURL string
	var oldResolution sql.NullInt64
	if err := tx.QueryRowContext(ctx, `SELECT e.season_id, e.number, e.url, s.title_id, e.resolution FROM episodes e JOIN seasons s ON s.id = e.season_id WHERE e.id = ?`, id).Scan(&seasonID, &oldNumber, &oldURL, &titleID, &oldResolution); errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	} else if err != nil {
		return err
	}
	if ex, err := findURL(ctx, tx, ei.URL, 0, id); err != nil {
		return err
	} else if ex != nil {
		return dupError(ex)
	}
	if fe, err := checkEpisodeMedia(ctx, tx, &ei); err != nil {
		return err
	} else if err := fe.Err(); err != nil {
		return err
	}
	if *ei.Number != oldNumber {
		var otherID int64
		err := tx.QueryRowContext(ctx, `SELECT id FROM episodes WHERE season_id = ? AND number = ?`, seasonID, *ei.Number).Scan(&otherID)
		switch {
		case err == nil:
			if _, err := tx.ExecContext(ctx, `UPDATE episodes SET number = -number WHERE id = ?`, otherID); err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, `UPDATE episodes SET number = ? WHERE id = ?`, *ei.Number, id); err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, `UPDATE episodes SET number = ? WHERE id = ?`, oldNumber, otherID); err != nil {
				return err
			}
		case !errors.Is(err, sql.ErrNoRows):
			return err
		}
	}
	resolution := ei.Resolution
	if ei.URL != episodeURL(oldURL) && sameInt(resolution, fromInt(oldResolution)) {
		resolution = nil // another recording: what is known of the old one is not its resolution
	}
	if _, err := tx.ExecContext(ctx, `UPDATE episodes SET number = ?, name = ?, url = ?, runtime_min = ?, resolution = ?, poster_file = ?, preview_file = ? WHERE id = ?`,
		*ei.Number, nstr(ei.Name), storedURL(ei.URL, seasonID, *ei.Number), nint(ei.RuntimeMin), nint(resolution), nstr(ei.PosterFile), nstr(ei.PreviewFile), id); err != nil {
		return err
	}
	if ei.URL != episodeURL(oldURL) {
		return relinkedVideo(ctx, tx, titleID, id)
	}
	return nil
}

func (s *Store) DeleteEpisode(ctx context.Context, id int64) error {
	return s.deleteByID(ctx, `DELETE FROM episodes WHERE id = ?`, id)
}

// EpisodeOwner returns the title and season the episode belongs to.
func (s *Store) EpisodeOwner(ctx context.Context, id int64) (titleID, seasonID int64, err error) {
	err = s.db.QueryRowContext(ctx, `SELECT s.title_id, s.id FROM episodes e JOIN seasons s ON s.id = e.season_id WHERE e.id = ?`, id).Scan(&titleID, &seasonID)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, 0, ErrNotFound
	}
	return titleID, seasonID, err
}

// An episode without a source (known by its name only) is stored with a placeholder in the unique url column, so that no table
// has to be rebuilt; storedURL makes the placeholder and episodeURL turns it back into the empty URL of the model.
const missingPrefix = "missing:"

func storedURL(u string, seasonID int64, number int) string {
	if u != "" {
		return u
	}
	return fmt.Sprintf("%s%d:%d", missingPrefix, seasonID, number)
}

func episodeURL(stored string) string {
	if strings.HasPrefix(stored, missingPrefix) {
		return ""
	}
	return stored
}

// sameInt tells whether two optional numbers are the same (both unknown, or equal).
func sameInt(a, b *int) bool { return a == nil && b == nil || a != nil && b != nil && *a == *b }
