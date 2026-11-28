package importer

import (
	"context"

	"videosat/internal/importer/prehraj"
	"videosat/internal/model"
)

// ResolutionStore is implemented by a sink that can note the resolution of a recording (StoreSink does).
type ResolutionStore interface {
	// the address is the one the height was read from: the note is made only while the title (the episode) still has it
	SetTitleResolution(ctx context.Context, id int64, url string, height int) error
	SetEpisodeResolution(ctx context.Context, episodeID int64, url string, height int) error
}

// fillResolutionsOf notes the resolution (the height of the picture) of the recordings of the titles that have none yet, as the pages of
// the recordings say. Only recordings on prehraj.to have a page to read; the pages have no limit of requests, only a pause between them.
func (s *Service) fillResolutionsOf(ctx context.Context, scope []model.Title) {
	store, ok := s.p.sink.(ResolutionStore)
	if !ok {
		return
	}
	height := func(link string) (h int) {
		s.p.withPrehraj(false, func(c *prehraj.Client) { h = c.Height(link) })
		return h
	}
	noted := 0
	for _, t := range scope {
		if ctx.Err() != nil {
			break
		}
		if t.Type == model.TypeFilm || t.Type == model.TypeVideo {
			if t.Resolution == nil && t.URL != nil && model.SourceOf(*t.URL) == "prehrajto" {
				if h := height(*t.URL); h > 0 {
					if err := store.SetTitleResolution(ctx, t.ID, *t.URL, h); err != nil {
						s.log.Warnf("resolution of %q: %v", t.Name, err)
					} else {
						noted++
					}
				}
			}
			continue
		}
		for _, se := range t.Seasons {
			for _, e := range se.Episodes {
				if ctx.Err() != nil {
					break
				}
				if e.Missing() || e.Resolution != nil || model.SourceOf(e.URL) != "prehrajto" {
					continue
				}
				if h := height(e.URL); h > 0 {
					if err := store.SetEpisodeResolution(ctx, e.ID, e.URL, h); err != nil {
						s.log.Warnf("resolution of an episode of %q: %v", t.Name, err)
					} else {
						noted++
					}
				}
			}
		}
	}
	if noted > 0 {
		s.log.Infof("resolution: noted for %d recordings", noted)
		if r, ok := s.p.sink.(interface{ ReloadAll(context.Context) error }); ok {
			if err := r.ReloadAll(ctx); err != nil {
				s.log.Warnf("resolution: the catalog was not reloaded: %v", err)
			}
		}
		s.p.catalog.Refresh(ctx)
	}
}
