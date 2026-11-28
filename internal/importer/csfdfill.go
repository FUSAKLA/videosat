package importer

import (
	"context"
	"strings"

	"videosat/internal/importer/titles"
	"videosat/internal/model"
)

// fillFromCSFD completes the titles that are linked to their page on ČSFD with what the page says: the description, the year,
// the director and the rating. It is the first source of the metadata, TMDB fills in what is still missing. What a title
// already has is never replaced. It returns how many titles got something.
func (s *Service) fillFromCSFD(ctx context.Context, scope []model.Title) int {
	filled := 0
	for _, t := range scope {
		if ctx.Err() != nil {
			break
		}
		if t.Type != model.TypeFilm && t.Type != model.TypeSeries || t.CsfdURL == nil || !csfdLink(*t.CsfdURL) || s.p.csfd == nil {
			continue
		}
		if hasText(t.Description) && t.Year != nil && hasText(t.Director) && hasText(t.Country) && t.CsfdPercent != nil {
			continue // nothing to add, the page is not read
		}
		show, err := s.p.csfd.Title(ctx, *t.CsfdURL)
		if err != nil {
			s.log.Warnf("metadata of %q from ČSFD: %v", t.Name, err)
			continue
		}
		found := titles.Title{Description: show.Description, Director: strings.Join(show.Directors, ", "), Country: show.Country, CsfdURL: show.URL}
		if show.Year != 0 {
			found.Year = &show.Year
		}
		if show.Rating != 0 {
			found.CsfdPercent = &show.Rating
		}
		added, err := s.p.sink.Fill(ctx, t, found, NewImages(ctx, s.p.uploader(), ""))
		if err != nil {
			s.log.Warnf("metadata of %q from ČSFD: %v", t.Name, err)
			continue
		}
		if len(added) > 0 {
			filled++
			s.log.Infof("ČSFD data of %q: %s", t.Name, strings.Join(added, ", "))
		}
	}
	if filled > 0 {
		s.p.catalog.Refresh(ctx)
	}
	return filled
}
