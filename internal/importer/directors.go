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
func (p *Pipeline) lookupDirector(w Wanted, t *titles.Title) {
	if p.tmdb == nil || t.Director != "" {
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
		return
	}
	t.Director = strings.Join(res.Directors, ", ")
	if t.Year == nil && res.Year != 0 {
		t.Year = &res.Year
	}
	p.log.Infof("director of %q: %s", w.DisplayName(), t.Director)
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
		if hasText(t.Director) || (t.Type != model.TypeFilm && t.Type != model.TypeSeries) {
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
		found := titles.Title{Director: strings.Join(res.Directors, ", ")}
		if res.Year != 0 {
			found.Year = &res.Year
		}
		if _, err := s.p.sink.Fill(ctx, t, found, NewImages(ctx, s.p.uploader(), "")); err != nil {
			failed++
			s.log.Warnf("director of %q: %v", t.Name, err)
			continue
		}
		filled++
		s.log.Infof("director of %q: %s", t.Name, found.Director)
	}
	s.log.Infof("directors: %d filled, %d unsure, %d not found, %d failed", filled, unsure, none, failed)
	s.p.catalog.Refresh(ctx)
}
