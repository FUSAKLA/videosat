package importer

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"sort"
	"strings"

	"videosat/internal/db"
	"videosat/internal/importer/prehraj"
	"videosat/internal/importer/titles"
	"videosat/internal/media"
	"videosat/internal/model"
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
	in.Collections = splitCollections(t.Collection) // one text in the description of an import, a list in the catalog
	id, err := s.Store.CreateTitle(ctx, in)
	var dup *db.DuplicateError
	if errors.As(err, &dup) {
		return 0, &DuplicateError{ID: dup.Existing.TitleID, Name: dup.Existing.Name}
	}
	if err != nil {
		return 0, err
	}
	return id, s.reload(ctx)
}

// splitCollections turns the collection of an import ("Krtek, Večerníčky") into the names of the catalog.
func splitCollections(text string) []string {
	var out []string
	for _, c := range strings.Split(text, ",") {
		if c = strings.TrimSpace(c); c != "" && !containsFold(out, c) {
			out = append(out, c)
		}
	}
	return out
}

func containsFold(list []string, s string) bool {
	for _, x := range list {
		if strings.EqualFold(strings.TrimSpace(x), strings.TrimSpace(s)) {
			return true
		}
	}
	return false
}

// Fill completes the title with what it lacks. It decides on the title as it is stored at the moment of the write, not on the copy
// the caller has (have only says which images are worth uploading): what changed in between is never written back.
func (s *StoreSink) Fill(ctx context.Context, have model.Title, found titles.Title, img *Images) (added []string, err error) {
	var errs []error
	// the media store writes to the database too, so the images are uploaded before the transaction; one the title got in the
	// meantime makes the upload unused, and DropUnused removes it
	var poster, preview string
	if found.Meta != nil && found.Meta.PosterID != 0 {
		if !hasText(have.PosterFile) {
			poster = img.Poster(found.Meta.PosterID)
		}
		if !hasText(have.PreviewFile) {
			preview = img.Preview(found.Meta.PosterID)
		}
	}
	errs = append(errs, s.Store.ModifyTitle(ctx, have.ID, func(cur model.Title, in *model.TitleInput) bool {
		added = fillTitle(cur, found, poster, preview, in)
		return len(added) > 0
	}))
	if have.Type == model.TypeSeries && found.Meta != nil {
		eps, epErrs := s.fillEpisodes(ctx, have.ID, found, img)
		added = append(added, eps...)
		errs = append(errs, epErrs...)
	}
	if msg := img.Errors(); msg != "" {
		errs = append(errs, errors.New(msg))
	}
	s.DropUnused(ctx, img)
	if len(added) > 0 {
		errs = append(errs, s.reload(ctx))
	}
	return added, errors.Join(errs...)
}

// fillTitle writes into in what the title cur lacks and found has (the images are the uploaded files, "" for none); it returns
// what it added. What the title has is never replaced. The tags and the collections of an import are added to the ones the title
// has: they are what the owner asked for in the import.
func fillTitle(cur model.Title, found titles.Title, poster, preview string, in *model.TitleInput) (added []string) {
	if !hasText(cur.PosterFile) && poster != "" {
		in.PosterFile = &poster
		added = append(added, "poster")
	}
	if !hasText(cur.PreviewFile) && preview != "" {
		in.PreviewFile = &preview
		added = append(added, "preview")
	}
	if !hasText(cur.OriginalName) && found.OriginalName != "" {
		in.OriginalName = &found.OriginalName
		added = append(added, "original name")
	}
	if !hasText(cur.Description) && found.Description != "" {
		in.Description = &found.Description
		added = append(added, "description")
	}
	if !hasText(cur.Director) && found.Director != "" {
		in.Director = &found.Director
		added = append(added, "director")
	}
	if !hasText(cur.Country) && found.Country != "" {
		in.Country = &found.Country
		added = append(added, "country")
	}
	if !hasText(cur.CsfdURL) && found.CsfdURL != "" {
		in.CsfdURL, in.CsfdPercent = &found.CsfdURL, found.CsfdPercent
		added = append(added, "ČSFD link")
	} else if cur.CsfdPercent == nil && found.CsfdPercent != nil && hasText(cur.CsfdURL) {
		in.CsfdPercent = found.CsfdPercent
		added = append(added, "ČSFD rating")
	}
	var colls []string
	for _, c := range splitCollections(found.Collection) {
		if !containsFold(in.Collections, c) {
			in.Collections = append(in.Collections, c)
			colls = append(colls, c)
		}
	}
	if len(colls) > 0 {
		added = append(added, "collection "+strings.Join(colls, ", "))
	}
	var tags []string
	for _, t := range found.Tags {
		if t = strings.TrimSpace(t); t != "" && !containsFold(in.Tags, t) {
			in.Tags = append(in.Tags, t)
			tags = append(tags, t)
		}
	}
	if len(tags) > 0 {
		added = append(added, "tags "+strings.Join(tags, ", "))
	}
	if cur.Year == nil && found.Year != nil {
		in.Year = found.Year
		added = append(added, "year")
	}
	if cur.RuntimeMin == nil && found.RuntimeMin != nil && cur.Type == model.TypeFilm {
		in.RuntimeMin = found.RuntimeMin
		added = append(added, "runtime")
	}
	// the resolution is of the recording: only when the found one is the recording the title has
	if cur.Resolution == nil && found.Resolution != nil && cur.URL != nil && found.URL != "" && *cur.URL == found.URL {
		in.Resolution = found.Resolution
		added = append(added, "resolution")
	}
	return added
}

// fillEpisodes adds the images of the existing episodes and creates the missing ones in the existing seasons. It reads the title
// as it is now; a locked title gets no episodes (the lock keeps the episodes the owner put together).
func (s *StoreSink) fillEpisodes(ctx context.Context, id int64, found titles.Title, img *Images) (added []string, errs []error) {
	have, err := s.Store.GetTitle(ctx, id)
	if err != nil {
		return nil, []error{err}
	}
	type key struct{ season, number int }
	existing := map[key]model.Episode{}
	seasonID := map[int]int64{}
	for _, se := range have.Seasons {
		seasonID[se.Number] = se.ID
		for _, e := range se.Episodes {
			existing[key{se.Number, e.Number}] = e
		}
	}
	var posters, previews, created, sourced int
	realIn := map[int]int{} // season -> how many of its episodes have a recording
	for _, se := range have.Seasons {
		for _, e := range se.Episodes {
			if !e.Missing() {
				realIn[se.Number]++
			}
		}
	}
	newSeasons := map[int][]model.EpisodeInput{} // seasons the title lacks (the pipeline lets through only those a database knows)
	var newOrder []int
	n := 0 // film_ids follow the episodes across all seasons
	for _, se := range found.Seasons {
		for _, e := range se.Episodes {
			filmID := 0
			if n < len(found.Meta.FilmIDs) {
				filmID = found.Meta.FilmIDs[n]
			}
			n++
			if sid, haveSeason := seasonID[se.Number]; e.Compilation && haveSeason && !have.Locked && realIn[se.Number] == 0 {
				// the season of the title has only names of episodes: the video of the whole season stands in for it
				num, name := e.Number, e.Name
				in := model.EpisodeInput{Number: &num, Name: &name, URL: e.URL, RuntimeMin: e.RuntimeMin, Resolution: e.Resolution}
				if f := img.Poster(filmID); f != "" {
					in.PosterFile = &f
				}
				if f := img.Preview(filmID); f != "" {
					in.PreviewFile = &f
				}
				if err := s.Store.DeleteSeason(ctx, sid); err != nil {
					errs = append(errs, err)
				} else if _, err := s.Store.AddSeason(ctx, have.ID, model.SeasonInput{Number: &se.Number, Episodes: []model.EpisodeInput{in}}); err != nil {
					errs = append(errs, err)
				} else {
					created++
				}
				continue
			}
			cur, ok := existing[key{se.Number, e.Number}]
			if !ok {
				sid, haveSeason := seasonID[se.Number]
				if have.Locked {
					continue // a locked title gets nothing
				}
				num := e.Number
				name := e.Name
				in := model.EpisodeInput{Number: &num, Name: &name, URL: e.URL, RuntimeMin: e.RuntimeMin, Resolution: e.Resolution}
				if f := img.Poster(filmID); f != "" {
					in.PosterFile = &f
				}
				if f := img.Preview(filmID); f != "" {
					in.PreviewFile = &f
				}
				if !haveSeason {
					if newSeasons[se.Number] == nil {
						newOrder = append(newOrder, se.Number)
					}
					newSeasons[se.Number] = append(newSeasons[se.Number], in)
					continue
				}
				if _, err := s.Store.AddEpisodes(ctx, sid, []model.EpisodeInput{in}, true, false); err != nil {
					errs = append(errs, err)
				} else {
					created++
				}
				continue
			}
			if cur.Missing() { // known by name only: a found recording becomes its source
				if e.URL == "" || have.Locked {
					continue
				}
				poster, preview := img.Poster(filmID), img.Preview(filmID)
				err := s.Store.ModifyEpisode(ctx, cur.ID, func(now model.Episode, in *model.EpisodeInput) bool {
					if !now.Missing() {
						return false
					}
					in.URL = e.URL
					if in.RuntimeMin == nil {
						in.RuntimeMin = e.RuntimeMin
					}
					in.Resolution = e.Resolution
					if poster != "" && !hasText(in.PosterFile) {
						in.PosterFile = &poster
					}
					if preview != "" && !hasText(in.PreviewFile) {
						in.PreviewFile = &preview
					}
					return true
				})
				if err != nil {
					errs = append(errs, err)
				} else {
					sourced++
				}
				continue
			}
			var poster, preview string
			if !hasText(cur.PosterFile) {
				poster = img.Poster(filmID)
			}
			if !hasText(cur.PreviewFile) {
				preview = img.Preview(filmID)
			}
			fillRes := cur.Resolution == nil && e.Resolution != nil && e.URL == cur.URL // the resolution is of the recording
			if poster == "" && preview == "" && !fillRes {
				continue
			}
			err := s.Store.ModifyEpisode(ctx, cur.ID, func(now model.Episode, in *model.EpisodeInput) bool {
				changed := false
				if fillRes && now.Resolution == nil && now.URL == e.URL {
					in.Resolution, changed = e.Resolution, true
				}
				if poster != "" && !hasText(now.PosterFile) {
					in.PosterFile, changed = &poster, true
					posters++
				}
				if preview != "" && !hasText(now.PreviewFile) {
					in.PreviewFile, changed = &preview, true
					previews++
				}
				return changed
			})
			if err != nil {
				errs = append(errs, err)
			}
		}
	}
	for _, num := range newOrder {
		eps := newSeasons[num]
		number := num
		if _, err := s.Store.AddSeason(ctx, have.ID, model.SeasonInput{Number: &number, Episodes: eps}); err != nil {
			errs = append(errs, fmt.Errorf("season %d: %w", num, err))
		} else {
			created += len(eps)
		}
	}
	for _, c := range []struct {
		n    int
		what string
	}{{posters, "episode posters"}, {previews, "episode previews"}, {created, "new episodes"}, {sourced, "sources of known episodes"}} {
		if c.n > 0 {
			added = append(added, fmt.Sprintf("%d %s", c.n, c.what))
		}
	}
	return added, errs
}

// DropUnused deletes the images the upload stored but nothing uses (the title got its own in the meantime, the episode was left out);
// the ones in use stay.
func (s *StoreSink) DropUnused(ctx context.Context, img *Images) {
	if img != nil {
		s.DropMedia(ctx, img.Files()...)
	}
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
	err := s.Store.ModifyTitle(ctx, id, func(_ model.Title, in *model.TitleInput) bool {
		if poster != "" {
			in.PosterFile = &poster
		}
		if preview != "" {
			in.PreviewFile = &preview
		}
		return poster != "" || preview != ""
	})
	if err != nil {
		return err
	}
	return s.reload(ctx)
}

// modifyEpisodeOf changes an episode that must belong to the title.
func (s *StoreSink) modifyEpisodeOf(ctx context.Context, titleID, episodeID int64, change func(cur model.Episode, in *model.EpisodeInput) bool) error {
	owner, _, err := s.Store.EpisodeOwner(ctx, episodeID)
	if err != nil {
		return err
	}
	if owner != titleID {
		return db.ErrNotFound
	}
	if err := s.Store.ModifyEpisode(ctx, episodeID, change); err != nil {
		return err
	}
	return s.reload(ctx)
}

// SetEpisodeImages replaces the poster and/or the preview of an episode of the title.
func (s *StoreSink) SetEpisodeImages(ctx context.Context, titleID, episodeID int64, poster, preview string) error {
	return s.modifyEpisodeOf(ctx, titleID, episodeID, func(_ model.Episode, in *model.EpisodeInput) bool {
		if poster != "" {
			in.PosterFile = &poster
		}
		if preview != "" {
			in.PreviewFile = &preview
		}
		return poster != "" || preview != ""
	})
}

// SetTitleURL changes the link of a film; the runtime (minutes) is stored only when the film has none (0 leaves it).
func (s *StoreSink) SetTitleURL(ctx context.Context, id int64, url string, runtime int) error {
	err := s.Store.ModifyTitle(ctx, id, func(_ model.Title, in *model.TitleInput) bool {
		in.URL = &url
		if runtime > 0 && in.RuntimeMin == nil {
			in.RuntimeMin = &runtime
		}
		return true
	})
	if err != nil {
		return err
	}
	return s.reload(ctx)
}

// SetEpisodeURL changes the link of an episode of the title.
func (s *StoreSink) SetEpisodeURL(ctx context.Context, titleID, episodeID int64, url string) error {
	return s.modifyEpisodeOf(ctx, titleID, episodeID, func(_ model.Episode, in *model.EpisodeInput) bool {
		in.URL = url
		return true
	})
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
	return s.Store.ModifyEpisode(ctx, id, func(_ model.Episode, in *model.EpisodeInput) bool {
		in.Name = &name
		return true
	})
}

// ReloadAll rebuilds the in-memory catalog (after many changes that did not do it one by one).
func (s *StoreSink) ReloadAll(ctx context.Context) error { return s.reload(ctx) }

// SetTitleResolution notes the resolution of the recording of a film; it never changes one that is noted already. url is the address
// the height was read from: fetching it takes a while, and when the film got another recording meanwhile the height belongs to the
// old one, so it is not noted (a wrong note would also keep the right one from being made, as the field is not empty any more).
func (s *StoreSink) SetTitleResolution(ctx context.Context, id int64, url string, height int) error {
	return s.Store.ModifyTitle(ctx, id, func(cur model.Title, in *model.TitleInput) bool {
		if cur.Resolution != nil || cur.URL == nil || *cur.URL != url {
			return false
		}
		in.Resolution = &height
		return true
	})
}

// SetEpisodeResolution notes the resolution of the recording of an episode, in the same way.
func (s *StoreSink) SetEpisodeResolution(ctx context.Context, episodeID int64, url string, height int) error {
	return s.Store.ModifyEpisode(ctx, episodeID, func(cur model.Episode, in *model.EpisodeInput) bool {
		if cur.Resolution != nil || cur.URL != url {
			return false
		}
		in.Resolution = &height
		return true
	})
}

// DeleteTitle deletes a title (with its seasons and episodes) and the images only it used.
func (s *StoreSink) DeleteTitle(ctx context.Context, id int64) error {
	t, err := s.Store.GetTitle(ctx, id)
	if err != nil {
		return err
	}
	var files []string
	for _, f := range []*string{t.PosterFile, t.PreviewFile} {
		if hasText(f) {
			files = append(files, *f)
		}
	}
	for _, se := range t.Seasons {
		for _, e := range se.Episodes {
			for _, f := range []*string{e.PosterFile, e.PreviewFile} {
				if hasText(f) {
					files = append(files, *f)
				}
			}
		}
	}
	if err := s.Store.DeleteTitle(ctx, id); err != nil {
		return err
	}
	s.DropMedia(ctx, files...)
	return s.reload(ctx)
}

// SetLocked locks a title against the import (or unlocks it); it makes StoreSink a TitleLocker.
func (s *StoreSink) SetLocked(ctx context.Context, id int64, locked bool) error {
	return s.Store.SetLocked(ctx, id, locked)
}

// AddKnown adds the episodes known by name only (no recording yet) to the seasons the title has; a number that is there stays, and a
// locked title gets nothing. It returns how many were added.
func (s *StoreSink) AddKnown(ctx context.Context, id int64, names map[prehraj.Episode]string) (int, error) {
	have, err := s.Store.GetTitle(ctx, id)
	if err != nil {
		return 0, err
	}
	if have.Locked || have.Type != model.TypeSeries {
		return 0, nil
	}
	added := 0
	for _, se := range have.Seasons {
		present := map[int]bool{}
		for _, e := range se.Episodes {
			present[e.Number] = true
		}
		var in []model.EpisodeInput
		for ep, name := range names {
			if ep.Season != se.Number || present[ep.Number] || strings.TrimSpace(name) == "" {
				continue
			}
			if nameInTitle(*have, name) != "" {
				continue // the title has the episode under another number (seasons split otherwise than the database): not twice
			}
			num, nm := ep.Number, name
			in = append(in, model.EpisodeInput{Number: &num, Name: &nm})
		}
		if len(in) == 0 {
			continue
		}
		sort.Slice(in, func(a, b int) bool { return *in[a].Number < *in[b].Number })
		if _, err := s.Store.AddEpisodes(ctx, se.ID, in, true, false); err != nil {
			return added, err
		}
		added += len(in)
	}
	if added > 0 {
		return added, s.reload(ctx)
	}
	return 0, nil
}
