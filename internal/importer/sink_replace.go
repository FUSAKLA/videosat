package importer

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"videosat/internal/db"
	"videosat/internal/importer/prehraj"
	"videosat/internal/importer/titles"
	"videosat/internal/model"
)

// SetImportSpec keeps the description of the import with the title (see SpecStore).
func (s *StoreSink) SetImportSpec(ctx context.Context, id int64, spec string) error {
	return s.Store.SetImportSpec(ctx, id, spec)
}

// ImportSpec is the description of the import the title came from ("" when none).
func (s *StoreSink) ImportSpec(ctx context.Context, id int64) (string, error) {
	return s.Store.ImportSpec(ctx, id)
}

// imageMadeByImporter tells whether a poster is one the importer made from a snapshot (or none at all): a wider one was chosen by the
// owner or came from TMDB or ČSFD, and a reimport keeps it.
func imageMadeByImporter(file *string, widths map[string]int) bool {
	return !hasText(file) || widths[*file] <= importerImage
}

// Replace puts the recordings a reimport found into the title (see Replacer). A film gets the new link, the length of the recording and
// the images made from it (a wide poster stays). A series matches the episodes by season and number: an episode gets the new link, length
// and images, and a real name when it only has a made-up one; new episodes and seasons are added; episodes the search did not find stay
// and are listed. What the title lacks besides is completed as by an import.
func (s *StoreSink) Replace(ctx context.Context, id int64, found titles.Title, img *Images) (changed, notes, dropped []string, err error) {
	widths, err := s.MediaWidths(ctx)
	if err != nil {
		return nil, nil, nil, err
	}
	have, err := s.Store.GetTitle(ctx, id)
	if err != nil {
		return nil, nil, nil, err
	}
	var poster, preview string
	if found.Meta != nil && found.Meta.PosterID != 0 {
		if imageMadeByImporter(have.PosterFile, widths) {
			poster = img.Poster(found.Meta.PosterID)
		}
		preview = img.Preview(found.Meta.PosterID)
	}
	var errs []error
	errs = append(errs, s.Store.ModifyTitle(ctx, id, func(cur model.Title, in *model.TitleInput) bool {
		var c []string
		if cur.Type == model.TypeFilm && found.URL != "" && (cur.URL == nil || *cur.URL != found.URL) {
			in.URL = &found.URL
			c = append(c, "link")
			if found.RuntimeMin != nil { // the length of the new recording
				in.RuntimeMin = found.RuntimeMin
			}
			in.Resolution = found.Resolution // of the new recording (nil when it was not read)
		}
		if poster != "" && imageMadeByImporter(cur.PosterFile, widths) {
			if hasText(cur.PosterFile) {
				dropped = append(dropped, *cur.PosterFile)
			}
			in.PosterFile = &poster
			c = append(c, "poster")
		}
		if preview != "" && (cur.PreviewFile == nil || *cur.PreviewFile != preview) {
			if hasText(cur.PreviewFile) {
				dropped = append(dropped, *cur.PreviewFile)
			}
			in.PreviewFile = &preview
			c = append(c, "preview")
		}
		// the rest only completes: the poster and the preview are decided above
		probe := cur
		probe.PosterFile, probe.PreviewFile = in.PosterFile, in.PreviewFile
		c = append(c, fillTitle(probe, found, "", "", in)...)
		changed = c
		return len(c) > 0
	}))
	if have.Type == model.TypeSeries && found.Meta != nil {
		eps, epNotes, epDropped, epErrs := s.replaceEpisodes(ctx, have, found, img, widths)
		changed = append(changed, eps...)
		notes = append(notes, epNotes...)
		dropped = append(dropped, epDropped...)
		errs = append(errs, epErrs...)
	}
	s.DropUnused(ctx, img)
	if len(changed) > 0 {
		errs = append(errs, s.reload(ctx))
	}
	return changed, notes, dropped, errors.Join(errs...)
}

func (s *StoreSink) replaceEpisodes(ctx context.Context, have *model.Title, found titles.Title, img *Images, widths map[string]int) (changed, notes, dropped []string, errs []error) {
	type key struct{ season, number int }
	existing := map[key]model.Episode{}
	seasonID := map[int]int64{}
	for _, se := range have.Seasons {
		seasonID[se.Number] = se.ID
		for _, e := range se.Episodes {
			existing[key{se.Number, e.Number}] = e
		}
	}
	seen := map[key]bool{}
	var relinked, added, replacedSeasons int
	var clash []string
	realIn := map[int]int{} // season -> how many of its episodes have a recording
	for _, se := range have.Seasons {
		for _, e := range se.Episodes {
			if !e.Missing() {
				realIn[se.Number]++
			}
		}
	}
	newSeasons := map[int][]model.EpisodeInput{}
	var newOrder []int
	n := 0
	for _, se := range found.Seasons {
		for _, e := range se.Episodes {
			filmID := 0
			if n < len(found.Meta.FilmIDs) {
				filmID = found.Meta.FilmIDs[n]
			}
			n++
			if sid, ok := seasonID[se.Number]; e.Compilation && ok {
				// the video of a whole season, and the title has the season: it replaces the season when that has recordings for less than 80 %
				// of its episodes, and is otherwise only reported
				total := found.Meta.SeasonTotals[se.Number]
				for _, old := range have.Seasons {
					if old.Number != se.Number {
						continue
					}
					for _, oe := range old.Episodes {
						seen[key{se.Number, oe.Number}] = true
					}
				}
				if total <= 0 || realIn[se.Number]*100 >= total*80 {
					notes = append(notes, fmt.Sprintf("season %d: found the video of the whole season, the title's season is nearly complete (%d of %d), not replaced", se.Number, realIn[se.Number], total))
					continue
				}
				num, name := e.Number, e.Name
				in := model.EpisodeInput{Number: &num, Name: &name, URL: e.URL, RuntimeMin: e.RuntimeMin, Resolution: e.Resolution}
				if f := img.Poster(filmID); f != "" {
					in.PosterFile = &f
				}
				if f := img.Preview(filmID); f != "" {
					in.PreviewFile = &f
				}
				var old []string
				for _, oldSeason := range have.Seasons {
					if oldSeason.Number == se.Number {
						for _, oe := range oldSeason.Episodes {
							for _, f := range []*string{oe.PosterFile, oe.PreviewFile} {
								if hasText(f) {
									old = append(old, *f)
								}
							}
						}
					}
				}
				if err := s.Store.DeleteSeason(ctx, sid); err != nil {
					errs = append(errs, err)
				} else if _, err := s.Store.AddSeason(ctx, have.ID, model.SeasonInput{Number: &se.Number, Episodes: []model.EpisodeInput{in}}); err != nil {
					errs = append(errs, err)
				} else {
					replacedSeasons++
					dropped = append(dropped, old...)
				}
				continue
			}
			k := key{se.Number, e.Number}
			seen[k] = true
			cur, ok := existing[k]
			if !ok {
				num, name := e.Number, e.Name
				in := model.EpisodeInput{Number: &num, Name: &name, URL: e.URL, RuntimeMin: e.RuntimeMin, Resolution: e.Resolution}
				if f := img.Poster(filmID); f != "" {
					in.PosterFile = &f
				}
				if f := img.Preview(filmID); f != "" {
					in.PreviewFile = &f
				}
				if sid, ok := seasonID[se.Number]; ok {
					if _, err := s.Store.AddEpisodes(ctx, sid, []model.EpisodeInput{in}, false, false); err != nil {
						clash = append(clash, fmt.Sprintf("%s (%v)", code(se.Number, e.Number), err))
					} else {
						added++
					}
				} else {
					if newSeasons[se.Number] == nil {
						newOrder = append(newOrder, se.Number)
					}
					newSeasons[se.Number] = append(newSeasons[se.Number], in)
				}
				continue
			}
			var poster, preview string
			if imageMadeByImporter(cur.PosterFile, widths) {
				poster = img.Poster(filmID)
			}
			preview = img.Preview(filmID)
			did := false
			err := s.Store.ModifyEpisode(ctx, cur.ID, func(now model.Episode, in *model.EpisodeInput) bool {
				changedOne := false
				if e.URL != "" && now.URL != e.URL {
					in.URL, changedOne = e.URL, true
					if e.RuntimeMin != nil {
						in.RuntimeMin = e.RuntimeMin
					}
					in.Resolution = e.Resolution
				}
				if (now.Name == nil || fallbackName(*now.Name) || prehraj.LooksLikeFileName(*now.Name)) && e.Name != "" && !fallbackName(e.Name) {
					in.Name, changedOne = &e.Name, true
				}
				if poster != "" && imageMadeByImporter(now.PosterFile, widths) && (now.PosterFile == nil || *now.PosterFile != poster) {
					if hasText(now.PosterFile) {
						dropped = append(dropped, *now.PosterFile)
					}
					in.PosterFile, changedOne = &poster, true
				}
				if preview != "" && (now.PreviewFile == nil || *now.PreviewFile != preview) {
					if hasText(now.PreviewFile) {
						dropped = append(dropped, *now.PreviewFile)
					}
					in.PreviewFile, changedOne = &preview, true
				}
				did = changedOne
				return changedOne
			})
			var dup *db.DuplicateError
			switch {
			case errors.As(err, &dup):
				clash = append(clash, fmt.Sprintf("%s (the recording is the link of %q)", code(se.Number, e.Number), dup.Existing.Name))
			case err != nil:
				errs = append(errs, fmt.Errorf("episode %s: %w", code(se.Number, e.Number), err))
			case did:
				relinked++
			}
		}
	}
	for _, num := range newOrder {
		eps := newSeasons[num]
		number := num
		if _, err := s.Store.AddSeason(ctx, have.ID, model.SeasonInput{Number: &number, Episodes: eps}); err != nil {
			clash = append(clash, fmt.Sprintf("season %d (%v)", num, err))
		} else {
			added += len(eps)
		}
	}
	// the names the reimport found, by episode: an old episode it did not find whose name it found under another number is a copy of
	// that one (a release numbered through the seasons), and goes; so does an episode known by name only whose name another one has
	foundAt := map[string]string{}
	for _, se := range found.Seasons {
		for _, e := range se.Episodes {
			if !fallbackName(e.Name) && !e.Compilation {
				foundAt[e.Name] = code(se.Number, e.Number)
			}
		}
	}
	sameAs := func(name, self string) string {
		for n, at := range foundAt {
			if at != self && sameEpisodeName(n, name) {
				return at
			}
		}
		for _, se := range have.Seasons {
			for _, o := range se.Episodes {
				c := code(se.Number, o.Number)
				if c != self && !o.Missing() && o.Name != nil && !fallbackName(*o.Name) && sameEpisodeName(*o.Name, name) {
					return c
				}
			}
		}
		return ""
	}
	var kept, removed []string
	for _, se := range have.Seasons {
		for _, e := range se.Episodes {
			c := code(se.Number, e.Number)
			if seen[key{se.Number, e.Number}] {
				continue
			}
			if e.Name != nil && !fallbackName(*e.Name) {
				if at := sameAs(*e.Name, c); at != "" && (e.Missing() || foundHas(foundAt, at)) {
					if err := s.Store.DeleteEpisode(ctx, e.ID); err != nil {
						errs = append(errs, fmt.Errorf("episode %s: %w", c, err))
					} else {
						removed = append(removed, c+"="+at)
						for _, f := range []*string{e.PosterFile, e.PreviewFile} {
							if hasText(f) {
								dropped = append(dropped, *f)
							}
						}
						continue
					}
				}
			}
			kept = append(kept, c)
		}
	}
	if len(removed) > 0 {
		changed = append(changed, fmt.Sprintf("%d copies of episodes removed", len(removed)))
		notes = append(notes, "copies of episodes the title has under another number, removed (undo the reimport to get them back): "+strings.Join(removed, ", "))
	}
	if relinked > 0 {
		changed = append(changed, fmt.Sprintf("%d episodes", relinked))
	}
	if added > 0 {
		changed = append(changed, fmt.Sprintf("%d new episodes", added))
	}
	if replacedSeasons > 0 {
		changed = append(changed, fmt.Sprintf("%d seasons replaced by the video of the whole season", replacedSeasons))
	}
	if len(kept) > 0 {
		notes = append(notes, "the new search did not find them, kept as they were: "+strings.Join(kept, ", "))
	}
	if len(clash) > 0 {
		notes = append(notes, "not changed: "+strings.Join(clash, ", "))
	}
	return changed, notes, dropped, errs
}

// Restore puts the title back as the snapshot has it (see Restorer): the episodes and seasons the snapshot does not have go, the ones it
// has get their link, name, length and images back (or are added again), and the fields of the title are the snapshot's (the lock stays
// as it is now). It returns the images the title used before and does not use after, for the caller to delete.
func (s *StoreSink) Restore(ctx context.Context, snap model.Title) ([]string, error) {
	cur, err := s.Store.GetTitle(ctx, snap.ID)
	if err != nil {
		return nil, err
	}
	before := mediaOf(*cur)
	type key struct{ season, number int }
	want := map[key]model.Episode{}
	wantSeason := map[int]bool{}
	for _, se := range snap.Seasons {
		wantSeason[se.Number] = true
		for _, e := range se.Episodes {
			want[key{se.Number, e.Number}] = e
		}
	}
	have := map[key]model.Episode{}
	seasonID := map[int]int64{}
	var errs []error
	// what the snapshot does not have goes; an episode whose link changes loses it first (a link is in one episode only)
	for _, se := range cur.Seasons {
		if !wantSeason[se.Number] {
			errs = append(errs, s.Store.DeleteSeason(ctx, se.ID))
			continue
		}
		seasonID[se.Number] = se.ID
		for _, e := range se.Episodes {
			k := key{se.Number, e.Number}
			old, ok := want[k]
			if !ok {
				errs = append(errs, s.Store.DeleteEpisode(ctx, e.ID))
				continue
			}
			have[k] = e
			if e.URL != old.URL && e.URL != "" {
				in := e.Input()
				in.URL = ""
				errs = append(errs, s.Store.UpdateEpisode(ctx, e.ID, in))
			}
		}
	}
	for _, se := range snap.Seasons {
		sid, ok := seasonID[se.Number]
		if !ok {
			num := se.Number
			in := model.SeasonInput{Number: &num, Name: se.Name}
			for _, e := range se.Episodes {
				in.Episodes = append(in.Episodes, e.Input())
			}
			if _, err := s.Store.AddSeason(ctx, snap.ID, in); err != nil {
				errs = append(errs, fmt.Errorf("season %d: %w", se.Number, err))
			}
			continue
		}
		for _, e := range se.Episodes {
			if now, ok := have[key{se.Number, e.Number}]; ok {
				errs = append(errs, s.Store.UpdateEpisode(ctx, now.ID, e.Input()))
			} else if _, err := s.Store.AddEpisodes(ctx, sid, []model.EpisodeInput{e.Input()}, false, false); err != nil {
				errs = append(errs, fmt.Errorf("episode %s: %w", code(se.Number, e.Number), err))
			}
		}
	}
	in := snap.Input()
	in.Locked = cur.Locked
	errs = append(errs, s.Store.UpdateTitle(ctx, snap.ID, in))
	errs = append(errs, s.reload(ctx))
	after := map[string]bool{}
	if now, err := s.Store.GetTitle(ctx, snap.ID); err == nil {
		for _, f := range mediaOf(*now) {
			after[f] = true
		}
	}
	var unused []string
	for _, f := range before {
		if !after[f] {
			unused = append(unused, f)
		}
	}
	return unused, errors.Join(errs...)
}

// mediaOf lists the images a title uses (its own and its episodes').
func mediaOf(t model.Title) []string {
	var out []string
	add := func(f *string) {
		if hasText(f) {
			out = append(out, *f)
		}
	}
	add(t.PosterFile)
	add(t.PreviewFile)
	for _, se := range t.Seasons {
		for _, e := range se.Episodes {
			add(e.PosterFile)
			add(e.PreviewFile)
		}
	}
	return out
}

// foundHas tells whether the reimport found an episode of the code.
func foundHas(foundAt map[string]string, at string) bool {
	for _, c := range foundAt {
		if c == at {
			return true
		}
	}
	return false
}

// DeleteEpisodes deletes the episodes of the codes ("1x05") from the title, and a season left with no episode (see EpisodeDeleter). It
// returns the codes deleted and the images they used, for the caller to delete when nothing needs them.
func (s *StoreSink) DeleteEpisodes(ctx context.Context, titleID int64, codes []string) (deleted, unused []string, err error) {
	t, err := s.Store.GetTitle(ctx, titleID)
	if err != nil {
		return nil, nil, err
	}
	want := map[string]bool{}
	for _, c := range codes {
		want[c] = true
	}
	var errs []error
	for _, se := range t.Seasons {
		left := len(se.Episodes)
		for _, e := range se.Episodes {
			c := code(se.Number, e.Number)
			if !want[c] {
				continue
			}
			if err := s.Store.DeleteEpisode(ctx, e.ID); err != nil {
				errs = append(errs, fmt.Errorf("episode %s: %w", c, err))
				continue
			}
			left--
			deleted = append(deleted, c)
			for _, f := range []*string{e.PosterFile, e.PreviewFile} {
				if hasText(f) {
					unused = append(unused, *f)
				}
			}
		}
		if left == 0 && len(se.Episodes) > 0 {
			errs = append(errs, s.Store.DeleteSeason(ctx, se.ID))
		}
	}
	if len(deleted) > 0 {
		errs = append(errs, s.reload(ctx))
	}
	return deleted, unused, errors.Join(errs...)
}
