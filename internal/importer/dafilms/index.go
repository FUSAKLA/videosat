// Package dafilms reads the Junior section of dafilms.cz (listing, film pages, ČSFD genres), groups the films into catalog
// titles and downloads their images. Everything fetched is cached on disk, so repeating a run does not burden the web.
package dafilms

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"videosat/internal/importer/titles"
)

const (
	// JuniorList is the listing of the Junior section.
	JuniorList = "https://dafilms.cz/junior/film?junior=LP"
	maxPages   = 60
)

// Index is the DAFilms Junior catalog: the films with their details, grouped into titles.
type Index struct {
	Films  []Film
	Titles []Title

	fetch *Fetcher
}

// Options configures LoadIndex.
type Options struct {
	Ctx       context.Context // cancels the crawl (default: never)
	Dir       string          // working directory; the cache is Dir/cache
	Delay     time.Duration
	MinSeries int // the smallest group that becomes a series (DefaultMinSeries when 0)
	Progress  func(format string, args ...any)
}

func (o Options) progress(format string, args ...any) {
	if o.Progress != nil {
		o.Progress(format, args...)
	}
}

// LoadIndex crawls the listing, the film pages and the ČSFD pages (from the cache when they were already fetched) and groups the films.
func LoadIndex(o Options) (*Index, error) {
	if o.Ctx == nil {
		o.Ctx = context.Background()
	}
	if o.MinSeries == 0 {
		o.MinSeries = DefaultMinSeries
	}
	if err := os.MkdirAll(o.Dir, 0o755); err != nil {
		return nil, err
	}
	f := NewFetcher(o.Delay, filepath.Join(o.Dir, "cache"), false)

	refs, order, err := crawlListing(o.Ctx, f, JuniorList)
	if err != nil {
		return nil, err
	}
	o.progress("DAFilms: %d films in the listing, reading the pages", len(order))
	var films []Film
	for _, id := range order {
		if err := o.Ctx.Err(); err != nil {
			return nil, err
		}
		r := refs[id]
		body, err := f.Get(r.URL)
		if err != nil {
			o.progress("DAFilms: skipping %s: %v", r.URL, err)
			continue
		}
		film := parseFilm(body, r.URL)
		film.ID = id
		film.Skipped = skipReason(film.Name)
		films = append(films, film)
	}
	var infos []CsfdInfo
	for _, film := range films {
		if err := o.Ctx.Err(); err != nil {
			return nil, err
		}
		if film.CsfdURL == "" || film.Skipped != "" {
			continue
		}
		body, err := f.Get(film.CsfdURL)
		if err != nil {
			o.progress("ČSFD: skipping %s: %v", film.CsfdURL, err)
			continue
		}
		infos = append(infos, parseCsfd(body, film.ID, film.CsfdURL))
	}
	mergeCsfd(films, infos)

	overrides := map[int]string{}
	if raw := map[string]string{}; titles.ReadJSON(filepath.Join(o.Dir, "overrides.json"), &raw) == nil {
		for k, v := range raw {
			if id, err := strconv.Atoi(k); err == nil {
				overrides[id] = v
			}
		}
	}
	ts := GroupFilms(films, overrides, o.MinSeries)
	for i := range ts {
		ts[i].Tags = uniqueStrings(ts[i].Tags) // no marker tag of its own: where a title comes from is `source`, not a label
	}
	return &Index{Films: films, Titles: ts, fetch: f}, nil
}

// crawlListing walks the pages of a listing and returns the film references in order of appearance.
func crawlListing(ctx context.Context, f *Fetcher, base string) (map[int]FilmRef, []int, error) {
	refs := map[int]FilmRef{}
	var order []int
	for page := 1; page <= maxPages; page++ {
		if err := ctx.Err(); err != nil {
			return nil, nil, err
		}
		u := base
		if page > 1 {
			sep := "?"
			if strings.Contains(base, "?") {
				sep = "&"
			}
			u = base + sep + "page=" + strconv.Itoa(page)
		}
		body, err := f.Get(u)
		if err != nil {
			if isNotFound(err) {
				break
			}
			return nil, nil, err
		}
		news := 0
		for _, r := range parseListing(body, u) {
			if _, ok := refs[r.ID]; !ok {
				refs[r.ID] = r
				order = append(order, r.ID)
				news++
			}
		}
		if news == 0 {
			break
		}
	}
	return refs, order, nil
}

// Find returns the title whose name equals one of the names (ignoring case and diacritics).
func (ix *Index) Find(names ...string) (Title, bool) {
	for _, t := range ix.Titles {
		for _, n := range names {
			if fold(strings.TrimSpace(t.Name)) == fold(strings.TrimSpace(n)) {
				return t, true
			}
		}
	}
	return Title{}, false
}

// Poster downloads the image of a film and shrinks it to the limits of the API.
func (ix *Index) Poster(filmID int) ([]byte, error) {
	for _, f := range ix.Films {
		if f.ID == filmID {
			data, err := ix.fetch.Get(f.ImageURL)
			if err != nil {
				return nil, err
			}
			return shrinkPoster(data)
		}
	}
	return nil, fmt.Errorf("film %d is not in the index", filmID)
}

// PosterIDs returns the IDs of the films whose images a title needs.
func PosterIDs(t titles.Title) []int { return posterIDs(t) }
