package importer

import (
	"context"
	"errors"
	"strings"

	"katalog/internal/importer/titles"
	"katalog/internal/importer/tmdb"
	"katalog/internal/model"
)

// lookupDirector adds the director (and the year, when the title has none) to a title that is about to be imported. Only a
// single sure match counts; otherwise the title stays without one and the log says why.
func (p *Pipeline) lookupDirector(w Wanted, t *titles.Title) (res tmdb.Result) {
	if p.tmdb == nil {
		return
	}
	year := w.Year
	if year == 0 && t.Year != nil {
		year = *t.Year
	}
	names := append([]string{w.DisplayName(), w.Name, t.Name}, w.Aka...)
	res, err := p.tmdb.Find(p.ctx, tmdb.Query{Series: t.Type == model.TypeSeries, Names: names, Year: year})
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
func (s *Service) CanLookupDirectors() bool { return s.p.tmdb != nil }

// LookupDirectors fills in the missing directors of the titles in the catalog (in the background). It returns false when
// the lookup is switched off or already running.
func (s *Service) LookupDirectors() bool {
	if s.p.tmdb == nil || !s.lookingUp.CompareAndSwap(false, true) {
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
	var filled, unsure, none, failed int
	for _, t := range all {
		if ctx.Err() != nil {
			return
		}
		if t.Type != model.TypeFilm && t.Type != model.TypeSeries {
			continue
		}
		if hasText(t.Director) && hasText(t.Description) && hasText(t.OriginalName) && t.Year != nil && t.TmdbID != nil {
			continue
		}
		year := 0
		if t.Year != nil {
			year = *t.Year
		}
		names := []string{t.Name}
		if t.OriginalName != nil {
			names = append(names, *t.OriginalName)
		}
		res, err := s.p.tmdb.Find(ctx, tmdb.Query{Series: t.Type == model.TypeSeries, Names: names, Year: year})
		switch {
		case errors.Is(err, tmdb.ErrAmbiguous):
			unsure++
			s.log.Warnf("director of %q: more than one match on TMDB, set it by hand", t.Name)
			continue
		case errors.Is(err, tmdb.ErrNoMatch):
			none++
			s.log.Warnf("director of %q: not found on TMDB", t.Name)
			continue
		case err != nil:
			failed++
			s.log.Warnf("director of %q: %v", t.Name, err)
			if strings.Contains(err.Error(), "refused the key") {
				return
			}
			continue
		}
		found := titles.Title{Director: strings.Join(res.Directors, ", "), Description: res.Overview, OriginalName: originalNameIfDifferent(t.Name, res.OriginalName)}
		if res.Year != 0 {
			found.Year = &res.Year
		}
		if _, err := s.p.sink.Fill(ctx, t, found, NewImages(ctx, s.p.uploader(), "")); err != nil {
			failed++
			s.log.Warnf("director of %q: %v", t.Name, err)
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
