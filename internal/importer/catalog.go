package importer

import (
	"context"
	"fmt"
	"os"
	"sync"
	"time"

	"katalog/internal/importer/prehraj"
	"katalog/internal/model"
)

func fileExists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

// Coverage tells what a wanted title already has in the catalog and what is missing.
type Coverage struct {
	InCatalog  bool     `json:"in_catalog"`
	ID         int64    `json:"id,omitempty"`
	Poster     bool     `json:"poster"`
	Preview    bool     `json:"preview"`
	Runtime    bool     `json:"runtime"`
	PlayURL    bool     `json:"play_url"`
	Episodes   int      `json:"episodes"`
	EpPosters  int      `json:"ep_posters"`
	EpPreviews int      `json:"ep_previews"`
	Missing    []string `json:"missing,omitempty"` // human readable, empty when the title is complete
}

func coverageOf(t model.Title) Coverage {
	c := Coverage{InCatalog: true, ID: t.ID, Poster: hasText(t.PosterFile), Preview: hasText(t.PreviewFile),
		Runtime: t.RuntimeMin != nil, PlayURL: hasText(t.URL)}
	dafEpisodes := 0 // DAFilms has no recording to make a GIF preview from, so these are not counted as missing a preview
	for _, s := range t.Seasons {
		for _, e := range s.Episodes {
			c.Episodes++
			if model.SourceOf(e.URL) == "dafilms" {
				dafEpisodes++
			}
			if hasText(e.PosterFile) {
				c.EpPosters++
			}
			if hasText(e.PreviewFile) {
				c.EpPreviews++
			}
		}
	}
	add := func(missing bool, what string) {
		if missing {
			c.Missing = append(c.Missing, what)
		}
	}
	add(!c.Poster, "plakát")
	onDAFilms := t.Source == "dafilms" || (c.Episodes > 0 && dafEpisodes == c.Episodes)
	add(!c.Preview && !onDAFilms, "preview")
	if t.Type == model.TypeFilm {
		add(!c.Runtime, "délka")
		add(!c.PlayURL, "odkaz")
	} else {
		add(c.Episodes == 0, "díly")
		add(c.Episodes > c.EpPosters, fmt.Sprintf("plakáty dílů (%d/%d)", c.EpPosters, c.Episodes))
		add(c.Episodes-dafEpisodes > c.EpPreviews, fmt.Sprintf("preview dílů (%d/%d)", c.EpPreviews, c.Episodes-dafEpisodes))
	}
	return c
}

// CatalogView is a periodically refreshed copy of what the catalog contains, to compare it with the wanted list.
type CatalogView struct {
	src     Sink
	mu      sync.Mutex
	byKey   map[string]model.Title
	fetched time.Time
	err     error
}

func NewCatalogView(src Sink) *CatalogView {
	return &CatalogView{src: src, byKey: map[string]model.Title{}}
}

func catalogKey(typ, name string) string { return typ + ":" + prehraj.Slug(name) }

// Refresh reloads the catalog.
func (v *CatalogView) Refresh(ctx context.Context) {
	list, err := v.src.Catalog(ctx)
	v.mu.Lock()
	defer v.mu.Unlock()
	v.err = err
	if err != nil {
		return
	}
	v.byKey = make(map[string]model.Title, len(list))
	for _, t := range list {
		v.byKey[catalogKey(t.Type, t.Name)] = t
	}
	v.fetched = time.Now()
}

// Lookup returns the catalog title that corresponds to a wanted one.
func (v *CatalogView) Lookup(w Wanted) (model.Title, bool) {
	v.mu.Lock()
	defer v.mu.Unlock()
	t, ok := v.byKey[catalogKey(w.Kind, w.DisplayName())]
	return t, ok
}

// Coverage describes a wanted title; a title that is not in the catalog has the zero value.
func (v *CatalogView) Coverage(w Wanted) Coverage {
	if t, ok := v.Lookup(w); ok {
		return coverageOf(t)
	}
	return Coverage{}
}

// Status reports when the catalog was read and the last error (empty when fine).
func (v *CatalogView) Status() (fetched time.Time, errMsg string) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.err != nil {
		return v.fetched, v.err.Error()
	}
	return v.fetched, ""
}

func mkdir(dir string) error { return os.MkdirAll(dir, 0o755) }
