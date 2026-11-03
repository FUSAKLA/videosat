package importer

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"

	"katalog/internal/db"
	"katalog/internal/importer/titles"
	"katalog/internal/media"
	"katalog/internal/model"
)

// StoreSink writes straight to the database and the media store of the running server.
type StoreSink struct {
	Store  *db.Store
	Media  *media.Manager
	Reload func(context.Context) error // rebuilds the in-memory catalog after a change
}

func (s *StoreSink) Catalog(ctx context.Context) ([]model.Title, error) { return s.Store.LoadAll(ctx) }

func (s *StoreSink) Get(ctx context.Context, id int64) (model.Title, error) {
	t, err := s.Store.GetTitle(ctx, id)
	if err != nil {
		return model.Title{}, err
	}
	return *t, nil
}

// Upload saves an image file as catalog media.
func (s *StoreSink) Upload(ctx context.Context, path, kind string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	mf, err := s.Media.Save(ctx, f, kind)
	if err != nil {
		return "", err
	}
	return mf.File, nil
}

func (s *StoreSink) reload(ctx context.Context) error {
	if s.Reload == nil {
		return nil
	}
	return s.Reload(ctx)
}

func (s *StoreSink) Create(ctx context.Context, t titles.Title, img *Images) (int64, error) {
	if t.Meta != nil && t.Meta.PosterID != 0 {
		t.PosterFile = img.Poster(t.Meta.PosterID)
		t.PreviewFile = img.Preview(t.Meta.PosterID)
	}
	if t.Type == "series" && t.Meta != nil {
		// film_ids follow the episodes across all seasons; assign before the sanitization, which may drop episodes
		n := 0
		for si := range t.Seasons {
			for ei := range t.Seasons[si].Episodes {
				if n < len(t.Meta.FilmIDs) {
					t.Seasons[si].Episodes[ei].PosterFile = img.Poster(t.Meta.FilmIDs[n])
					t.Seasons[si].Episodes[ei].PreviewFile = img.Preview(t.Meta.FilmIDs[n])
				}
				n++
			}
		}
	}
	t.Meta = nil
	titles.SanitizeTitle(&t)
	raw, err := json.Marshal(t)
	if err != nil {
		return 0, err
	}
	var in model.TitleInput // the JSON of a title is the body of POST /api/v1/titles
	if err := json.Unmarshal(raw, &in); err != nil {
		return 0, err
	}
	id, err := s.Store.CreateTitle(ctx, in)
	var dup *db.DuplicateError
	if errors.As(err, &dup) {
		return 0, ErrDuplicate
	}
	if err != nil {
		return 0, err
	}
	return id, s.reload(ctx)
}

func (s *StoreSink) Fill(ctx context.Context, have model.Title, found titles.Title, img *Images) (added []string, err error) {
	var errs []error
	in := have.Input()
	changed := false
	if found.Meta != nil && found.Meta.PosterID != 0 {
		if !hasText(have.PosterFile) {
			if f := img.Poster(found.Meta.PosterID); f != "" {
				in.PosterFile, changed = &f, true
				added = append(added, "poster")
			}
		}
		if !hasText(have.PreviewFile) {
			if f := img.Preview(found.Meta.PosterID); f != "" {
				in.PreviewFile, changed = &f, true
				added = append(added, "preview")
			}
		}
	}
	if !hasText(have.OriginalName) && found.OriginalName != "" {
		in.OriginalName, changed = &found.OriginalName, true
		added = append(added, "original name")
	}
	if !hasText(have.Description) && found.Description != "" {
		in.Description, changed = &found.Description, true
		added = append(added, "description")
	}
	if !hasText(have.Director) && found.Director != "" {
		in.Director, changed = &found.Director, true
		added = append(added, "director")
	}
	if !hasText(have.CsfdURL) && found.CsfdURL != "" {
		in.CsfdURL, in.CsfdPercent, changed = &found.CsfdURL, found.CsfdPercent, true
		added = append(added, "ČSFD link")
	} else if have.CsfdPercent == nil && found.CsfdPercent != nil && hasText(have.CsfdURL) {
		in.CsfdPercent, changed = found.CsfdPercent, true
		added = append(added, "ČSFD rating")
	}
	if len(have.Collections) == 0 && found.Collection != "" { // not again after the collection was taken off on purpose
		in.Collections, changed = []string{found.Collection}, true
		added = append(added, "collection")
	}
	if have.Year == nil && found.Year != nil {
		in.Year, changed = found.Year, true
		added = append(added, "year")
	}
	if have.RuntimeMin == nil && found.RuntimeMin != nil && have.Type == model.TypeFilm {
		in.RuntimeMin, changed = found.RuntimeMin, true
		added = append(added, "runtime")
	}
	if changed {
		errs = append(errs, s.Store.UpdateTitle(ctx, have.ID, in))
	}
	if have.Type == model.TypeSeries && found.Meta != nil {
		eps, epErrs := s.fillEpisodes(ctx, have, found, img)
		added = append(added, eps...)
		errs = append(errs, epErrs...)
	}
	if msg := img.Errors(); msg != "" {
		errs = append(errs, errors.New(msg))
	}
	if len(added) > 0 {
		errs = append(errs, s.reload(ctx))
	}
	return added, errors.Join(errs...)
}

// fillEpisodes adds the images of the existing episodes and creates the missing ones in the existing seasons.
func (s *StoreSink) fillEpisodes(ctx context.Context, have model.Title, found titles.Title, img *Images) (added []string, errs []error) {
	type key struct{ season, number int }
	existing := map[key]model.Episode{}
	seasonID := map[int]int64{}
	for _, se := range have.Seasons {
		seasonID[se.Number] = se.ID
		for _, e := range se.Episodes {
			existing[key{se.Number, e.Number}] = e
		}
	}
	var posters, previews, created int
	n := 0 // film_ids follow the episodes across all seasons
	for _, se := range found.Seasons {
		for _, e := range se.Episodes {
			filmID := 0
			if n < len(found.Meta.FilmIDs) {
				filmID = found.Meta.FilmIDs[n]
			}
			n++
			cur, ok := existing[key{se.Number, e.Number}]
			if !ok {
				sid, haveSeason := seasonID[se.Number]
				if !haveSeason {
					continue // a whole new season is left to the administrator
				}
				num := e.Number
				name := e.Name
				in := model.EpisodeInput{Number: &num, Name: &name, URL: e.URL, RuntimeMin: e.RuntimeMin}
				if f := img.Poster(filmID); f != "" {
					in.PosterFile = &f
				}
				if f := img.Preview(filmID); f != "" {
					in.PreviewFile = &f
				}
				if _, err := s.Store.AddEpisodes(ctx, sid, []model.EpisodeInput{in}, true, false); err != nil {
					errs = append(errs, err)
				} else {
					created++
				}
				continue
			}
			in := cur.Input()
			changed := false
			if !hasText(cur.PosterFile) {
				if f := img.Poster(filmID); f != "" {
					in.PosterFile, changed = &f, true
					posters++
				}
			}
			if !hasText(cur.PreviewFile) {
				if f := img.Preview(filmID); f != "" {
					in.PreviewFile, changed = &f, true
					previews++
				}
			}
			if changed {
				if err := s.Store.UpdateEpisode(ctx, cur.ID, in); err != nil {
					errs = append(errs, err)
				}
			}
		}
	}
	for _, c := range []struct {
		n    int
		what string
	}{{posters, "episode posters"}, {previews, "episode previews"}, {created, "new episodes"}} {
		if c.n > 0 {
			added = append(added, fmt.Sprintf("%d %s", c.n, c.what))
		}
	}
	return added, errs
}

func hasText(s *string) bool { return s != nil && *s != "" }

// MediaWidths returns the width of every media file (to tell the small images of the importer from the ones uploaded by hand).
func (s *StoreSink) MediaWidths(ctx context.Context) (map[string]int, error) {
	all, err := s.Store.ListMedia(ctx)
	if err != nil {
		return nil, err
	}
	out := make(map[string]int, len(all))
	for _, m := range all {
		out[m.File] = m.Width
	}
	return out, nil
}

// SetTMDB remembers the title's page on TMDB and its score.
func (s *StoreSink) SetTMDB(ctx context.Context, id int64, tmdbID, percent int) error {
	if err := s.Store.SetTMDB(ctx, id, tmdbID, percent); err != nil {
		return err
	}
	return s.reload(ctx)
}

// SetTitleImages replaces the poster and/or the preview of a title (an empty name leaves it as it is).
func (s *StoreSink) SetTitleImages(ctx context.Context, id int64, poster, preview string) error {
	t, err := s.Store.GetTitle(ctx, id)
	if err != nil {
		return err
	}
	in := t.Input()
	if poster != "" {
		in.PosterFile = &poster
	}
	if preview != "" {
		in.PreviewFile = &preview
	}
	if err := s.Store.UpdateTitle(ctx, id, in); err != nil {
		return err
	}
	return s.reload(ctx)
}

// SetEpisodeImages replaces the poster and/or the preview of an episode of the title.
func (s *StoreSink) SetEpisodeImages(ctx context.Context, titleID, episodeID int64, poster, preview string) error {
	t, err := s.Store.GetTitle(ctx, titleID)
	if err != nil {
		return err
	}
	for _, se := range t.Seasons {
		for _, e := range se.Episodes {
			if e.ID != episodeID {
				continue
			}
			in := e.Input()
			if poster != "" {
				in.PosterFile = &poster
			}
			if preview != "" {
				in.PreviewFile = &preview
			}
			if err := s.Store.UpdateEpisode(ctx, episodeID, in); err != nil {
				return err
			}
			return s.reload(ctx)
		}
	}
	return db.ErrNotFound
}

// SetTitleURL changes the link of a film; the runtime (minutes) is stored only when the film has none (0 leaves it).
func (s *StoreSink) SetTitleURL(ctx context.Context, id int64, url string, runtime int) error {
	t, err := s.Store.GetTitle(ctx, id)
	if err != nil {
		return err
	}
	in := t.Input()
	in.URL = &url
	if runtime > 0 && in.RuntimeMin == nil {
		in.RuntimeMin = &runtime
	}
	if err := s.Store.UpdateTitle(ctx, id, in); err != nil {
		return err
	}
	return s.reload(ctx)
}

// SetEpisodeURL changes the link of an episode of the title.
func (s *StoreSink) SetEpisodeURL(ctx context.Context, titleID, episodeID int64, url string) error {
	t, err := s.Store.GetTitle(ctx, titleID)
	if err != nil {
		return err
	}
	for _, se := range t.Seasons {
		for _, e := range se.Episodes {
			if e.ID != episodeID {
				continue
			}
			in := e.Input()
			in.URL = url
			if err := s.Store.UpdateEpisode(ctx, episodeID, in); err != nil {
				return err
			}
			return s.reload(ctx)
		}
	}
	return db.ErrNotFound
}

// DropMedia deletes media files that nothing uses any more; the ones still in use are left (that is not an error).
func (s *StoreSink) DropMedia(ctx context.Context, files ...string) {
	for _, f := range files {
		if f != "" {
			_ = s.Media.Delete(ctx, f)
		}
	}
}

// SetEpisodeName renames an episode of the catalog (see EpisodeNamer).
func (s *StoreSink) SetEpisodeName(ctx context.Context, id int64, name string) error {
	ep, err := s.Store.GetEpisode(ctx, id)
	if err != nil {
		return err
	}
	in := ep.Input()
	in.Name = &name
	return s.Store.UpdateEpisode(ctx, id, in)
}
