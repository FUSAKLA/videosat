package importer

import (
	"context"
	"fmt"
	"os"
	"strconv"
	"sync"
	"time"

	"videosat/internal/importer/csfd"
	"videosat/internal/importer/prehraj"
	"videosat/internal/model"
)

func fileExists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

// Coverage tells what a wanted title already has in the catalog and what is missing.
type Coverage struct {
	InCatalog  bool  `json:"in_catalog"`
	ID         int64 `json:"id,omitempty"`
	Poster     bool  `json:"poster"`
	Preview    bool  `json:"preview"`
	Runtime    bool  `json:"runtime"`
	PlayURL    bool  `json:"play_url"`
	Episodes   int   `json:"episodes"`
	EpPosters  int   `json:"ep_posters"`
	EpPreviews int   `json:"ep_previews"`
	// ExpectedEpisodes is how many episodes a database says the series has (0 = not known), to compare with Episodes
	ExpectedEpisodes int      `json:"expected_episodes,omitempty"`
	Missing          []string `json:"missing,omitempty"` // human readable, empty when the title is complete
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
	byLink  map[string]model.Title // by the page on ČSFD or TMDB the title is linked to
	fetched time.Time
	err     error
}

func NewCatalogView(src Sink) *CatalogView {
	return &CatalogView{src: src, byKey: map[string]model.Title{}, byLink: map[string]model.Title{}}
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
	v.byLink = map[string]model.Title{}
	for _, t := range list {
		v.byKey[catalogKey(t.Type, t.Name)] = t
		if t.CsfdURL != nil {
			if k := linkKey(t.Type, *t.CsfdURL, 0); k != "" {
				v.byLink[k] = t
			}
		}
		if t.TmdbID != nil {
			v.byLink[linkKey(t.Type, "", *t.TmdbID)] = t
		}
	}
	v.fetched = time.Now()
}

// ByID returns the catalog title with the id.
func (v *CatalogView) ByID(id int64) (model.Title, bool) {
	v.mu.Lock()
	defer v.mu.Unlock()
	for _, t := range v.byKey {
		if t.ID == id {
			return t, true
		}
	}
	return model.Title{}, false
}

// Lookup returns the catalog title that corresponds to a wanted one.
//
// The title is found by its name, and when the entry was made from a link also by that link: the name on ČSFD or TMDB may
// differ from the one the catalog has ("Kamarád Timmy" and "Timmy Time"), and a second title must not be made for it.
func (v *CatalogView) Lookup(w Wanted) (model.Title, bool) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if t, ok := v.byKey[catalogKey(w.Kind, w.DisplayName())]; ok {
		return t, true
	}
	if k := linkKey(w.Kind, w.Link, w.TMDB); k != "" {
		t, ok := v.byLink[k]
		return t, ok
	}
	return model.Title{}, false
}

// linkKey identifies a title by the page it is linked to: "film:csfd:1479566", "series:tmdb:66222"; "" when there is none.
func linkKey(kind, link string, tmdbID int) string {
	if csfdLink(link) {
		if id, _, err := csfd.ParsePageURL(link); err == nil {
			return kind + ":csfd:" + strconv.Itoa(id)
		}
	}
	if tmdbID != 0 {
		return kind + ":tmdb:" + strconv.Itoa(tmdbID)
	}
	return ""
}

// Coverage describes a wanted title; a title that is not in the catalog has the zero value.
func (v *CatalogView) Coverage(w Wanted) Coverage {
	if t, ok := v.Lookup(w); ok {
		c := coverageOf(t)
		applyExpectation(&c, t, w)
		return c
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
