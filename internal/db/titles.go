package db

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"

	"videosat/internal/model"
)

type execer interface {
	ExecContext(ctx context.Context, q string, args ...any) (sql.Result, error)
	QueryContext(ctx context.Context, q string, args ...any) (*sql.Rows, error)
	QueryRowContext(ctx context.Context, q string, args ...any) *sql.Row
}

func now() string { return time.Now().UTC().Format(time.RFC3339) }

func parseTime(s string) time.Time {
	t, _ := time.Parse(time.RFC3339, s)
	return t
}

func nstr(p *string) any {
	if p == nil {
		return nil
	}
	return *p
}

func nint(p *int) any {
	if p == nil {
		return nil
	}
	return *p
}

func fromStr(n sql.NullString) *string {
	if !n.Valid {
		return nil
	}
	return &n.String
}

func fromInt(n sql.NullInt64) *int {
	if !n.Valid {
		return nil
	}
	v := int(n.Int64)
	return &v
}

func splitLangs(s sql.NullString) []string {
	if !s.Valid || s.String == "" {
		return []string{}
	}
	return strings.Split(s.String, ",")
}

// inTx runs fn in a transaction; an error from fn rolls the transaction back.
func (s *Store) inTx(ctx context.Context, fn func(tx *sql.Tx) error) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	if err := fn(tx); err != nil {
		tx.Rollback()
		return err
	}
	return tx.Commit()
}

// findURL looks for a URL across titles and episodes.
func findURL(ctx context.Context, q execer, u string, exceptTitle, exceptEpisode int64) (*Existing, error) {
	if u == "" { // an episode without a source is not a duplicate of another one
		return nil, nil
	}
	var ex Existing
	err := q.QueryRowContext(ctx, `SELECT id, type, name, id FROM titles WHERE url = ? AND id <> ?`, u, exceptTitle).
		Scan(&ex.ID, &ex.Type, &ex.Name, &ex.TitleID)
	if err == nil {
		return &ex, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return nil, err
	}
	var epName sql.NullString
	err = q.QueryRowContext(ctx, `SELECT e.id, e.name, t.id, t.name FROM episodes e
		JOIN seasons s ON s.id = e.season_id JOIN titles t ON t.id = s.title_id
		WHERE e.url = ? AND e.id <> ?`, u, exceptEpisode).Scan(&ex.ID, &epName, &ex.TitleID, &ex.Name)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	ex.Type = "episode"
	if epName.Valid {
		ex.Name += " – " + epName.String
	}
	return &ex, nil
}

func checkMedia(ctx context.Context, q execer, fe model.FieldErrors, field string, file *string, kind string) error {
	if file == nil {
		return nil
	}
	var n int
	if err := q.QueryRowContext(ctx, `SELECT COUNT(*) FROM media WHERE file = ? AND kind = ?`, *file, kind).Scan(&n); err != nil {
		return err
	}
	if n == 0 {
		fe[field] = "soubor neexistuje v médiích nebo má jiný druh"
	}
	return nil
}

func setTags(ctx context.Context, tx *sql.Tx, titleID int64, tags []string) error {
	if _, err := tx.ExecContext(ctx, `DELETE FROM title_tags WHERE title_id = ?`, titleID); err != nil {
		return err
	}
	for _, t := range tags {
		if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO tags(name) VALUES (?)`, t); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO title_tags(title_id, tag_id) SELECT ?, id FROM tags WHERE name = ?`, titleID, t); err != nil {
			return err
		}
	}
	return nil
}

func setCollections(ctx context.Context, tx *sql.Tx, titleID int64, names []string) error {
	if _, err := tx.ExecContext(ctx, `DELETE FROM title_collections WHERE title_id = ?`, titleID); err != nil {
		return err
	}
	for _, n := range names {
		if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO title_collections(title_id, name) VALUES (?, ?)`, titleID, n); err != nil {
			return err
		}
	}
	return nil
}

func dupError(ex *Existing) error { return &DuplicateError{Existing: *ex} }

func titleArgs(in *model.TitleInput) []any {
	var source any
	if in.URL != nil {
		source = model.SourceOf(*in.URL)
	} else {
		source = model.SourceOther
	}
	return []any{in.Type, in.Name, nstr(in.OriginalName), nstr(in.Description), nint(in.Year), nint(in.AgeMin),
		nstr(in.AudioLang), in.IsDubbed, strings.Join(in.SubtitleLangs, ","), nstr(in.URL), source,
		nint(in.RuntimeMin), nint(in.Resolution), nint(in.CsfdPercent), nstr(in.CsfdURL), nstr(in.PosterFile), nstr(in.PreviewFile), nstr(in.Director), nstr(in.Country), in.Pinned, in.Locked}
}

// CreateTitle creates a title (for a series with nested seasons and episodes) atomically.
func (s *Store) CreateTitle(ctx context.Context, in model.TitleInput) (int64, error) {
	var id int64
	err := s.inTx(ctx, func(tx *sql.Tx) (err error) {
		id, err = createTitle(ctx, tx, in)
		return err
	})
	return id, err
}

func createTitle(ctx context.Context, tx *sql.Tx, in model.TitleInput) (int64, error) {
	in.Normalize()
	fe := in.Validate()
	if err := checkMedia(ctx, tx, fe, "poster_file", in.PosterFile, model.KindPoster); err != nil {
		return 0, err
	}
	if err := checkMedia(ctx, tx, fe, "preview_file", in.PreviewFile, model.KindPreview); err != nil {
		return 0, err
	}
	if err := fe.Err(); err != nil {
		return 0, err
	}
	if in.URL != nil {
		if ex, err := findURL(ctx, tx, *in.URL, 0, 0); err != nil {
			return 0, err
		} else if ex != nil {
			return 0, dupError(ex)
		}
	}
	ts := now()
	args := append(titleArgs(&in), ts, ts)
	res, err := tx.ExecContext(ctx, `INSERT INTO titles(type, name, original_name, description, year, age_min,
		audio_lang, is_dubbed, subtitle_langs, url, source, runtime_min, resolution, csfd_percent, csfd_url, poster_file,
		preview_file, director, country, pinned, locked, created_at, updated_at) VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`, args...)
	if err != nil {
		return 0, err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return 0, err
	}
	if err := setTags(ctx, tx, id, in.Tags); err != nil {
		return 0, err
	}
	if err := setCollections(ctx, tx, id, in.Collections); err != nil {
		return 0, err
	}
	for _, si := range in.Seasons {
		if _, err := insertSeason(ctx, tx, id, si); err != nil {
			return 0, err
		}
	}
	return id, nil
}

// UpdateTitle stores the full (already merged) input. The type does not change.
func (s *Store) UpdateTitle(ctx context.Context, id int64, in model.TitleInput) error {
	return s.inTx(ctx, func(tx *sql.Tx) error { return updateTitle(ctx, tx, id, in) })
}

// ModifyTitle changes a title in one transaction: change gets the title as it is stored now and its input to edit, and returns
// whether it changed anything. Unlike a read followed by UpdateTitle, nothing that changed in between is written back
// (the importer and the owner may change the same title at the same time).
func (s *Store) ModifyTitle(ctx context.Context, id int64, change func(cur model.Title, in *model.TitleInput) bool) error {
	return s.inTx(ctx, func(tx *sql.Tx) error {
		cur, err := getTitle(ctx, tx, id)
		if err != nil {
			return err
		}
		in := cur.Input()
		if !change(*cur, &in) {
			return nil
		}
		return updateTitle(ctx, tx, id, in)
	})
}

func updateTitle(ctx context.Context, tx *sql.Tx, id int64, in model.TitleInput) error {
	in.Normalize()
	in.Seasons = nil
	fe := in.Validate()
	var typ string
	var oldURL sql.NullString
	var oldResolution sql.NullInt64
	if err := tx.QueryRowContext(ctx, `SELECT type, url, resolution FROM titles WHERE id = ?`, id).Scan(&typ, &oldURL, &oldResolution); errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	} else if err != nil {
		return err
	}
	if typ != in.Type {
		fe["type"] = "typ se po vytvoření nemění"
	}
	if err := checkMedia(ctx, tx, fe, "poster_file", in.PosterFile, model.KindPoster); err != nil {
		return err
	}
	if err := checkMedia(ctx, tx, fe, "preview_file", in.PreviewFile, model.KindPreview); err != nil {
		return err
	}
	if err := fe.Err(); err != nil {
		return err
	}
	if in.URL != nil {
		if ex, err := findURL(ctx, tx, *in.URL, id, 0); err != nil {
			return err
		} else if ex != nil {
			return dupError(ex)
		}
	}
	if oldURL.Valid && in.URL != nil && *in.URL != oldURL.String && sameInt(in.Resolution, fromInt(oldResolution)) {
		in.Resolution = nil // another recording: what is known of the old one is not its resolution
	}
	args := append(titleArgs(&in), now(), id)
	if _, err := tx.ExecContext(ctx, `UPDATE titles SET type=?, name=?, original_name=?, description=?, year=?,
		age_min=?, audio_lang=?, is_dubbed=?, subtitle_langs=?, url=?, source=?, runtime_min=?, resolution=?, csfd_percent=?,
		csfd_url=?, poster_file=?, preview_file=?, director=?, country=?, pinned=?, locked=?, updated_at=? WHERE id=?`, args...); err != nil {
		return err
	}
	if err := setTags(ctx, tx, id, in.Tags); err != nil {
		return err
	}
	if err := setCollections(ctx, tx, id, in.Collections); err != nil {
		return err
	}
	if oldURL.Valid && in.URL != nil && *in.URL != oldURL.String {
		if err := relinkedVideo(ctx, tx, id, 0); err != nil {
			return err
		}
	}
	return syncDownloads(ctx, tx, id)
}

func (s *Store) DeleteTitle(ctx context.Context, id int64) error {
	return s.deleteByID(ctx, `DELETE FROM titles WHERE id = ?`, id)
}

func (s *Store) deleteByID(ctx context.Context, q string, id int64) error {
	res, err := s.db.ExecContext(ctx, q, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// GetTitle returns one title with seasons, episodes and tags.
func (s *Store) GetTitle(ctx context.Context, id int64) (*model.Title, error) {
	return getTitle(ctx, s.db, id)
}

func getTitle(ctx context.Context, q execer, id int64) (*model.Title, error) {
	all, err := load(ctx, q, id)
	if err != nil {
		return nil, err
	}
	if len(all) == 0 {
		return nil, ErrNotFound
	}
	return &all[0], nil
}

// LoadAll loads the whole catalog (the basis of the in-memory snapshot).
func (s *Store) LoadAll(ctx context.Context) ([]model.Title, error) { return load(ctx, s.db, 0) }

// load reads the titles (all, or the one with onlyID) through q: the database, or a transaction that is open (the store has a single
// connection, so a read inside a transaction must go through it).
func load(ctx context.Context, q execer, onlyID int64) ([]model.Title, error) {
	where, args := "", []any(nil)
	if onlyID != 0 {
		where, args = " WHERE id = ?", []any{onlyID}
	}
	rows, err := q.QueryContext(ctx, `SELECT id, type, name, original_name, description, year, age_min, audio_lang,
		is_dubbed, subtitle_langs, url, source, runtime_min, resolution, csfd_percent, csfd_url, poster_file, preview_file,
		director, country, pinned, seen, locked, last_episode_id, play_count, tmdb_id, tmdb_percent, created_at, updated_at FROM titles`+where+` ORDER BY id`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var titles []model.Title
	byID := map[int64]int{}
	for rows.Next() {
		var t model.Title
		var orig, desc, lang, subs, u, csfdURL, poster, preview, director, country sql.NullString
		var year, age, runtime, resolution, csfd, lastEp, tmdbID, tmdbPct sql.NullInt64
		var created, updated string
		if err := rows.Scan(&t.ID, &t.Type, &t.Name, &orig, &desc, &year, &age, &lang, &t.IsDubbed, &subs, &u,
			&t.Source, &runtime, &resolution, &csfd, &csfdURL, &poster, &preview, &director, &country, &t.Pinned, &t.Seen, &t.Locked, &lastEp, &t.PlayCount, &tmdbID, &tmdbPct, &created, &updated); err != nil {
			return nil, err
		}
		t.OriginalName, t.Description, t.AudioLang, t.URL = fromStr(orig), fromStr(desc), fromStr(lang), fromStr(u)
		t.CsfdURL, t.PosterFile, t.PreviewFile = fromStr(csfdURL), fromStr(poster), fromStr(preview)
		t.Director = fromStr(director)
		t.Country = fromStr(country)
		t.Year, t.AgeMin, t.RuntimeMin, t.CsfdPercent = fromInt(year), fromInt(age), fromInt(runtime), fromInt(csfd)
		t.Resolution = fromInt(resolution)
		t.TmdbID, t.TmdbPercent = fromInt(tmdbID), fromInt(tmdbPct)
		t.SubtitleLangs = splitLangs(subs)
		if lastEp.Valid {
			t.LastEpisodeID = &lastEp.Int64
		}
		t.CreatedAt, t.UpdatedAt = parseTime(created), parseTime(updated)
		t.Tags = []string{}
		t.Collections = []string{}
		t.Seasons = []model.Season{}
		byID[t.ID] = len(titles)
		titles = append(titles, t)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	rows.Close()

	filter := ""
	if onlyID != 0 {
		filter = " AND x.title_id = ?"
	}
	trows, err := q.QueryContext(ctx, `SELECT x.title_id, t.name FROM title_tags x JOIN tags t ON t.id = x.tag_id
		WHERE 1=1`+filter+` ORDER BY t.name`, args...)
	if err != nil {
		return nil, err
	}
	defer trows.Close()
	for trows.Next() {
		var tid int64
		var name string
		if err := trows.Scan(&tid, &name); err != nil {
			return nil, err
		}
		if i, ok := byID[tid]; ok {
			titles[i].Tags = append(titles[i].Tags, name)
		}
	}
	if err := trows.Err(); err != nil {
		return nil, err
	}
	trows.Close()

	crows, err := q.QueryContext(ctx, `SELECT title_id, name FROM title_collections x WHERE 1=1`+filter+` ORDER BY name COLLATE NOCASE`, args...)
	if err != nil {
		return nil, err
	}
	defer crows.Close()
	for crows.Next() {
		var tid int64
		var name string
		if err := crows.Scan(&tid, &name); err != nil {
			return nil, err
		}
		if i, ok := byID[tid]; ok {
			titles[i].Collections = append(titles[i].Collections, name)
		}
	}
	if err := crows.Err(); err != nil {
		return nil, err
	}
	crows.Close()

	filter = ""
	if onlyID != 0 {
		filter = " WHERE s.title_id = ?"
	}
	srows, err := q.QueryContext(ctx, `SELECT s.id, s.title_id, s.number, s.name FROM seasons s`+filter+
		` ORDER BY s.title_id, s.number`, args...)
	if err != nil {
		return nil, err
	}
	defer srows.Close()
	seasonIdx := map[int64][2]int{}
	for srows.Next() {
		var se model.Season
		var tid int64
		var name sql.NullString
		if err := srows.Scan(&se.ID, &tid, &se.Number, &name); err != nil {
			return nil, err
		}
		se.Name = fromStr(name)
		se.Episodes = []model.Episode{}
		i, ok := byID[tid]
		if !ok {
			continue
		}
		seasonIdx[se.ID] = [2]int{i, len(titles[i].Seasons)}
		titles[i].Seasons = append(titles[i].Seasons, se)
	}
	if err := srows.Err(); err != nil {
		return nil, err
	}
	srows.Close()

	erows, err := q.QueryContext(ctx, `SELECT e.id, e.season_id, e.number, e.name, e.url, e.runtime_min, e.resolution, e.poster_file, e.preview_file FROM episodes e
		JOIN seasons s ON s.id = e.season_id`+filter+
		` ORDER BY e.season_id, e.number`, args...)
	if err != nil {
		return nil, err
	}
	defer erows.Close()
	for erows.Next() {
		var ep model.Episode
		var sid int64
		var name, poster, preview sql.NullString
		var runtime, resolution sql.NullInt64
		if err := erows.Scan(&ep.ID, &sid, &ep.Number, &name, &ep.URL, &runtime, &resolution, &poster, &preview); err != nil {
			return nil, err
		}
		ep.URL = episodeURL(ep.URL)
		ep.Name, ep.RuntimeMin, ep.Resolution = fromStr(name), fromInt(runtime), fromInt(resolution)
		ep.PosterFile, ep.PreviewFile = fromStr(poster), fromStr(preview)
		if idx, ok := seasonIdx[sid]; ok {
			se := &titles[idx[0]].Seasons[idx[1]]
			se.Episodes = append(se.Episodes, ep)
		}
	}
	return titles, erows.Err()
}

// MarkPlayed remembers the episode as the one its series was played at last and counts the play. An unknown episode is ErrNotFound.
func (s *Store) MarkPlayed(ctx context.Context, episodeID int64) error {
	res, err := s.db.ExecContext(ctx, `UPDATE titles SET last_episode_id = ?, play_count = play_count + 1 WHERE id =
		(SELECT s.title_id FROM episodes e JOIN seasons s ON s.id = e.season_id WHERE e.id = ?)`, episodeID, episodeID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// MarkTitlePlayed counts a play of a film or a video. An unknown title (or a series, which counts by episode) is ErrNotFound.
func (s *Store) MarkTitlePlayed(ctx context.Context, id int64) error {
	res, err := s.db.ExecContext(ctx, `UPDATE titles SET play_count = play_count + 1 WHERE id = ? AND type <> 'series'`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// SetPinned pins or unpins a title (the rest of the title stays as it is).
// SetTMDB remembers the title's page on TMDB and its score (percent 0 = no score yet). Not part of editing: the importer sets it.
func (s *Store) SetTMDB(ctx context.Context, id int64, tmdbID, percent int) error {
	var pct any
	if percent > 0 {
		pct = percent
	}
	var tid any // 0 removes the link
	if tmdbID > 0 {
		tid = tmdbID
	}
	res, err := s.db.ExecContext(ctx, `UPDATE titles SET tmdb_id = ?, tmdb_percent = ? WHERE id = ?`, tid, pct, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// SetLocked locks a title against the importer or unlocks it (the rest of the title stays as it is).
func (s *Store) SetLocked(ctx context.Context, id int64, locked bool) error {
	res, err := s.db.ExecContext(ctx, `UPDATE titles SET locked = ? WHERE id = ?`, locked, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *Store) SetPinned(ctx context.Context, id int64, pinned bool) error {
	res, err := s.db.ExecContext(ctx, `UPDATE titles SET pinned = ? WHERE id = ?`, pinned, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// SetImportSpec remembers the description of the import the title came from (see migration 0017); "" forgets it.
func (s *Store) SetImportSpec(ctx context.Context, id int64, spec string) error {
	var v any
	if spec != "" {
		v = spec
	}
	res, err := s.db.ExecContext(ctx, `UPDATE titles SET import_spec = ? WHERE id = ?`, v, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// ImportSpec returns the description of the import the title came from ("" when there is none).
func (s *Store) ImportSpec(ctx context.Context, id int64) (string, error) {
	var spec sql.NullString
	err := s.db.QueryRowContext(ctx, `SELECT import_spec FROM titles WHERE id = ?`, id).Scan(&spec)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrNotFound
	}
	return spec.String, err
}
