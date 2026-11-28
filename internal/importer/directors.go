package importer

import (
	"context"
	"errors"
	"strings"

	"videosat/internal/importer/firecrawl"
	"videosat/internal/importer/titles"
	"videosat/internal/importer/tmdb"
	"videosat/internal/model"
)

// lookupDirector adds the director (and the year, when the title has none) to a title that is about to be imported. Only a
// single sure match counts; otherwise the title stays without one and the log says why.
func (p *Pipeline) lookupDirector(w Wanted, t *titles.Title) (res tmdb.Result) {
	client := p.tmdb.Load()
	if client == nil {
		return
	}
	year := w.Year
	if year == 0 && t.Year != nil {
		year = *t.Year
	}
	names := append([]string{w.DisplayName(), w.Name, t.Name}, w.Aka...)
	var err error
	if w.TMDB != 0 { // the entry was made from a TMDB page: no guessing by the name
		res, err = lookupByID(p.ctx, client, t.Type == model.TypeSeries, w.TMDB)
	} else {
		res, err = client.Find(p.ctx, tmdb.Query{Series: t.Type == model.TypeSeries, Names: names, Year: year})
	}
	if err != nil {
		p.log.Warnf("director of %q: %v", w.DisplayName(), err)
		return tmdb.Result{}
	}
	if t.Director == "" {
		t.Director = strings.Join(res.Directors, ", ")
	}
	if t.Year == nil && res.Year != 0 {
		t.Year = &res.Year
	}
	if t.Description == "" {
		t.Description = res.Overview
	}
	t.OriginalName = originalNameIfDifferent(t.Name, res.OriginalName)
	p.log.Infof("TMDB data of %q: director %q, description %t", w.DisplayName(), t.Director, t.Description != "")
	return res
}

// searchNamesOf are the names a title is looked up by on TMDB: its name, its original name, and for a series the short form of a
// long name ("Arabela se vrací" for "Arabela se vrací aneb Rumburak králem Říše pohádek"), which TMDB finds where it does not
// find the long one. A film gets no short form, "Doraemon" would match every film of the series.
func searchNamesOf(t model.Title) []string {
	names := []string{t.Name}
	if t.OriginalName != nil {
		names = append(names, *t.OriginalName)
	}
	if t.Type != model.TypeSeries {
		return names
	}
	for _, n := range append([]string(nil), names...) {
		if i := strings.Index(n, " aneb "); i > 2 {
			names = append(names, strings.TrimSpace(n[:i]))
		}
	}
	return names
}

// lookupByID is Find for a title whose TMDB page is known.
func lookupByID(ctx context.Context, c *tmdb.Client, series bool, id int) (tmdb.Result, error) {
	info, err := c.Lookup(ctx, series, id)
	if err != nil {
		return tmdb.Result{}, err
	}
	return tmdb.Result{ID: id, Directors: info.Directors, Year: info.Year, Rating: info.Rating, Overview: info.Overview, OriginalName: info.OriginalName}, nil
}

// TMDBStore is implemented by a sink that remembers where a title is on TMDB.
type TMDBStore interface {
	SetTMDB(ctx context.Context, id int64, tmdbID, percent int) error
}

func (p *Pipeline) rememberTMDB(id int64, res tmdb.Result) {
	if res.ID == 0 || id == 0 {
		return
	}
	if st, ok := p.sink.(TMDBStore); ok {
		if err := st.SetTMDB(p.ctx, id, res.ID, res.Rating); err != nil {
			p.log.Warnf("TMDB id of title %d: %v", id, err)
		}
	}
}

// originalNameIfDifferent returns the original title only when it says something the name does not (not the same words).
func originalNameIfDifferent(name, original string) string {
	if strings.EqualFold(strings.TrimSpace(name), strings.TrimSpace(original)) {
		return ""
	}
	return strings.TrimSpace(original)
}

// CanLookupDirectors tells whether a TMDB key is set.
func (s *Service) CanLookupDirectors() bool { return s.p.tmdb.Load() != nil }

// SetFirecrawlKey replaces the Firecrawl key while the importer runs; an empty key switches the web search off.
func (s *Service) SetFirecrawlKey(key string) {
	if key == "" {
		s.p.fc.Store(nil)
		return
	}
	s.p.fc.Store(firecrawl.New(key))
	s.p.fcPaused.Store(0) // a new key may have credits
}

// SetTMDBKey replaces the TMDB key while the importer runs; an empty key switches the lookups off.
func (s *Service) SetTMDBKey(key string) {
	if key == "" {
		s.p.tmdb.Store(nil)
		return
	}
	s.p.tmdb.Store(tmdb.New(key))
}

// LookupDirectors fills in the missing directors of the titles in the catalog (in the background). It returns false when
// the lookup is switched off or already running.
func (s *Service) LookupDirectors() bool {
	client := s.p.tmdb.Load()
	if client == nil || !s.lookingUp.CompareAndSwap(false, true) {
		return false
	}
	go func() {
		defer s.lookingUp.Store(false)
		s.lookUpAll(s.p.ctx)
	}()
	return true
}

func (s *Service) lookUpAll(ctx context.Context) {
	all, err := s.p.sink.Catalog(ctx)
	if err != nil {
		s.log.Errorf("directors: %v", err)
		return
	}
	s.lookUpTitles(ctx, all)
}

// lookUpTitles looks up the missing directors of the given titles.
func (s *Service) lookUpTitles(ctx context.Context, all []model.Title) {
	client := s.p.tmdb.Load()
	if client == nil {
		return
	}
	var filled, unsure, none, failed int
	for _, t := range all {
		if ctx.Err() != nil {
			return
		}
		if t.Type != model.TypeFilm && t.Type != model.TypeSeries {
			continue
		}
		hasCSFD := t.CsfdURL != nil && csfdLink(*t.CsfdURL)
		linked := t.TmdbID != nil || hasCSFD // ČSFD is the first source, TMDB only the backup
		if hasText(t.Director) && hasText(t.Description) && hasText(t.Country) && t.Year != nil && linked && (hasText(t.OriginalName) || t.TmdbID == nil) {
			continue
		}
		year := 0
		if t.Year != nil {
			year = *t.Year
		}
		names := searchNamesOf(t)
		var res tmdb.Result
		var err error
		if t.TmdbID != nil { // the title is linked to its page on TMDB: no guessing by the name
			res, err = lookupByID(ctx, client, t.Type == model.TypeSeries, *t.TmdbID)
		} else {
			res, err = client.Find(ctx, tmdb.Query{Series: t.Type == model.TypeSeries, Names: names, Year: year})
		}
		switch {
		case errors.Is(err, tmdb.ErrAmbiguous):
			unsure++
			if hasCSFD {
				s.log.Infof("director of %q: more than one match on TMDB, the link to ČSFD is enough", t.Name)
				continue
			}
			s.log.Warnf("director of %q: more than one match on TMDB, set it by hand", t.Name)
			noteReview(ctx, "na TMDB je víc shod, nastav údaje ručně")
			continue
		case errors.Is(err, tmdb.ErrNoMatch):
			none++
			if hasCSFD { // one source is enough: a title with a page on ČSFD is not a problem for TMDB not knowing it
				s.log.Infof("director of %q: not found on TMDB, the link to ČSFD is enough", t.Name)
				continue
			}
			s.log.Warnf("director of %q: not found on TMDB", t.Name)
			noteReview(ctx, "na TMDB nenalezeno")
			continue
		case err != nil:
			failed++
			s.log.Warnf("director of %q: %v", t.Name, err)
			noteFail(ctx, "TMDB: %v", err)
			if strings.Contains(err.Error(), "refused the key") {
				return
			}
			continue
		}
		found := titles.Title{Director: strings.Join(res.Directors, ", "), Description: res.Overview, OriginalName: originalNameIfDifferent(t.Name, res.OriginalName)}
		if res.Year != 0 {
			found.Year = &res.Year
		}
		if !hasText(t.Country) { // the countries of origin are on the page of the title on TMDB, not in the search result
			if d, derr := client.Details(ctx, res.ID, t.Type == model.TypeSeries); derr == nil {
				found.Country = tmdb.CountryNames(d.Countries)
			}
		}
		if _, err := s.p.sink.Fill(ctx, t, found, NewImages(ctx, s.p.uploader(), "")); err != nil {
			failed++
			s.log.Warnf("director of %q: %v", t.Name, err)
			noteFail(ctx, "saving: %v", err)
			continue
		}
		if st, ok := s.p.sink.(TMDBStore); ok {
			_ = st.SetTMDB(ctx, t.ID, res.ID, res.Rating)
		}
		filled++
		s.log.Infof("TMDB data of %q: director %q, description %t", t.Name, found.Director, found.Description != "")
	}
	s.log.Infof("directors: %d filled, %d unsure, %d not found, %d failed", filled, unsure, none, failed)
	s.p.catalog.Refresh(ctx)
}
