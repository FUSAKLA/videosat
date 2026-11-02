// Package catalog holds the in-memory snapshot of the catalog: filters, facets, sorting and search.
package catalog

import (
	"bytes"
	"sort"
	"strconv"
	"strings"
	"sync/atomic"

	"golang.org/x/text/collate"
	"golang.org/x/text/language"

	"katalog/internal/model"
)

type Item struct {
	model.Title
	SeasonCount  int
	EpisodeCount int
	PlayURL      *string // film/video: link to play; nil for a series (random episode via the API)
	search       string
	sortKey      []byte
	tagSet       map[string]struct{}
	bands        uint8
	eps          []epEntry
}

// epEntry is an episode in the suggestions index.
type epEntry struct {
	folded string
	name   string
	ep     model.Episode
}

type Snapshot struct {
	items []*Item
	byID  map[int64]*Item
}

// Settings are the catalog settings held together with the snapshot (reads never wait for SQL).
type Settings struct {
	Theme      string
	Paging     string // pages | scroll
	Background *string
}

// Catalog is an atomically swapped snapshot; reads never wait for SQL.
type Catalog struct {
	cur      atomic.Pointer[Snapshot]
	settings atomic.Pointer[Settings]
}

func New() *Catalog {
	c := &Catalog{}
	c.cur.Store(Build(nil))
	c.settings.Store(&Settings{Theme: "dark", Paging: "pages"})
	return c
}

func (c *Catalog) Settings() Settings     { return *c.settings.Load() }
func (c *Catalog) SetSettings(s Settings) { c.settings.Store(&s) }

func (c *Catalog) Snapshot() *Snapshot { return c.cur.Load() }
func (c *Catalog) Replace(s *Snapshot) { c.cur.Store(s) }

func Build(titles []model.Title) *Snapshot {
	col := collate.New(language.Czech)
	var buf collate.Buffer
	s := &Snapshot{byID: make(map[int64]*Item, len(titles))}
	for _, t := range titles {
		it := &Item{Title: t, tagSet: make(map[string]struct{}, len(t.Tags)), bands: t.Bands()}
		it.search = model.Fold(t.Name + " " + deref(t.OriginalName) + " " + deref(t.Description))
		it.sortKey = append([]byte(nil), col.KeyFromString(&buf, t.Name)...)
		for _, tag := range t.Tags {
			it.tagSet[tag] = struct{}{}
		}
		for _, se := range t.Seasons {
			for _, e := range se.Episodes {
				name := "Díl " + strconv.Itoa(e.Number)
				if e.Name != nil {
					name = *e.Name
				}
				it.eps = append(it.eps, epEntry{folded: model.Fold(name), name: name, ep: e})
			}
		}
		it.SeasonCount = len(t.Seasons)
		it.PlayURL = t.URL
		for _, se := range t.Seasons {
			it.EpisodeCount += len(se.Episodes)
		}
		s.items = append(s.items, it)
		s.byID[t.ID] = it
	}
	return s
}

func deref(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}

func (s *Snapshot) Get(id int64) *Item { return s.byID[id] }
func (s *Snapshot) Len() int           { return len(s.items) }

type Query struct {
	Type string
	Tags []string
	Lang string
	Dur  string
	Q    string
	Sort string
}

type dimension int

const (
	dimNone dimension = iota
	dimType
	dimDur
	dimTag
	dimLang
)

func (q *Query) match(it *Item, skip dimension, folded string, band uint8) bool {
	if skip != dimType && q.Type != "" && it.Type != q.Type {
		return false
	}
	if skip != dimLang && q.Lang != "" && deref(it.AudioLang) != q.Lang {
		return false
	}
	if skip != dimDur && q.Dur != "" && it.bands&band == 0 {
		return false
	}
	if skip != dimTag {
		for _, t := range q.Tags {
			if _, ok := it.tagSet[t]; !ok {
				return false
			}
		}
	}
	if folded != "" && !contains(it.search, folded) {
		return false
	}
	return true
}

func contains(s, sub string) bool { return bytes.Contains([]byte(s), []byte(sub)) }

func (q *Query) prepare() (string, uint8) {
	band, _ := model.ParseBand(q.Dur)
	return model.Fold(q.Q), band
}

// List returns the filtered and sorted titles.
func (s *Snapshot) List(q Query) []*Item {
	folded, band := q.prepare()
	out := []*Item{}
	for _, it := range s.items {
		if q.match(it, dimNone, folded, band) {
			out = append(out, it)
		}
	}
	sortItems(out, q.Sort)
	return out
}

func sortItems(items []*Item, mode string) {
	byName := func(a, b *Item) bool {
		if c := bytes.Compare(a.sortKey, b.sortKey); c != 0 {
			return c < 0
		}
		return a.ID < b.ID
	}
	desc := func(pa, pb *int) (bool, bool) {
		switch {
		case pa == nil && pb == nil:
			return false, false
		case pa == nil:
			return false, true
		case pb == nil:
			return true, true
		case *pa == *pb:
			return false, false
		}
		return *pa > *pb, true
	}
	sort.SliceStable(items, func(i, j int) bool {
		a, b := items[i], items[j]
		switch mode {
		case "-created":
			if !a.CreatedAt.Equal(b.CreatedAt) {
				return a.CreatedAt.After(b.CreatedAt)
			}
			return a.ID > b.ID
		case "-year":
			if r, decided := desc(a.Year, b.Year); decided {
				return r
			}
		case "-csfd":
			if r, decided := desc(a.CsfdPercent, b.CsfdPercent); decided {
				return r
			}
		}
		return byName(a, b)
	})
}

type Facet struct {
	Value string `json:"value"`
	Count int    `json:"count"`
}

type Facets struct {
	Types     []Facet `json:"types"`
	Durations []Facet `json:"durations"`
	Tags      []Facet `json:"tags"`
	Languages []Facet `json:"languages"`
}

// Facets counts the filter values under all active filters except the filter of the given dimension.
func (s *Snapshot) Facets(q Query) Facets {
	folded, band := q.prepare()
	count := func(skip dimension, keys func(*Item) []string, all []string) []Facet {
		counts := map[string]int{}
		for _, k := range all {
			counts[k] = 0
		}
		for _, it := range s.items {
			if !q.match(it, skip, folded, band) {
				continue
			}
			for _, k := range keys(it) {
				counts[k]++
			}
		}
		out := make([]Facet, 0, len(counts))
		for k, n := range counts {
			out = append(out, Facet{k, n})
		}
		sort.Slice(out, func(i, j int) bool { return out[i].Value < out[j].Value })
		return out
	}

	tagNames, langs := map[string]bool{}, map[string]bool{}
	for _, it := range s.items {
		for t := range it.tagSet {
			tagNames[t] = true
		}
		if it.AudioLang != nil {
			langs[*it.AudioLang] = true
		}
	}
	f := Facets{
		Types: count(dimType, func(it *Item) []string { return []string{it.Type} },
			[]string{model.TypeFilm, model.TypeSeries, model.TypeVideo}),
		Tags: count(dimTag, func(it *Item) []string { return it.Tags }, keysOf(tagNames)),
		Languages: count(dimLang, func(it *Item) []string {
			if it.AudioLang == nil {
				return nil
			}
			return []string{*it.AudioLang}
		}, keysOf(langs)),
	}
	durs := count(dimDur, func(it *Item) []string {
		var ks []string
		for _, c := range model.BandCodes {
			b, _ := model.ParseBand(c)
			if it.bands&b != 0 {
				ks = append(ks, c)
			}
		}
		return ks
	}, model.BandCodes)
	// durations in order from the shortest, not alphabetically
	for _, c := range model.BandCodes {
		for _, d := range durs {
			if d.Value == c {
				f.Durations = append(f.Durations, d)
			}
		}
	}
	return f
}

func keysOf(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}

// Suggestion is a suggestions item: a title (Kind "title") or an episode ("episode").
type Suggestion struct {
	Kind     string
	ID       int64 // for an episode the id of the series
	Title    string
	Subtitle string
	Poster   *string
	URL      *string // episode only: the link to play
}

// Suggest returns at most limit matches (ignoring diacritics and letter case): titles first
// (a match at the beginning of the name first), then episodes.
func (s *Snapshot) Suggest(q string, limit int) []Suggestion {
	f := model.Fold(strings.TrimSpace(q))
	if f == "" || limit <= 0 {
		return nil
	}
	var prefix, rest []*Item
	for _, it := range s.items {
		switch {
		case strings.HasPrefix(model.Fold(it.Name), f):
			prefix = append(prefix, it)
		case contains(it.search, f):
			rest = append(rest, it)
		}
	}
	sortItems(prefix, "name")
	sortItems(rest, "name")
	titles := append(prefix, rest...)
	maxTitles := min(len(titles), max(limit-2, (limit+1)/2))
	out := make([]Suggestion, 0, limit)
	for _, it := range titles[:maxTitles] {
		out = append(out, Suggestion{Kind: "title", ID: it.ID, Title: it.Name, Subtitle: typeSubtitle(it), Poster: it.PosterFile})
	}
	for _, it := range s.items {
		for _, e := range it.eps {
			if len(out) >= limit {
				return out
			}
			if !strings.Contains(e.folded, f) {
				continue
			}
			poster := e.ep.PosterFile
			if poster == nil {
				poster = it.PosterFile
			}
			u := e.ep.URL
			out = append(out, Suggestion{Kind: "episode", ID: it.ID, Title: e.name, Subtitle: "Díl · " + it.Name, Poster: poster, URL: &u})
		}
	}
	return out
}

func typeSubtitle(it *Item) string {
	switch it.Type {
	case model.TypeSeries:
		return "Seriál"
	case model.TypeFilm:
		return "Film"
	}
	return "Video"
}

// EpisodeHit is an episode found by a search (shown only after the titles).
type EpisodeHit struct {
	Item    *Item
	Episode model.Episode
	Name    string
}

// EpisodeHits returns the episodes whose name contains the searched text (ignoring diacritics and letter case).
// The other filters apply to the series, the duration to the episode itself. Without search text nothing is returned:
// the default listing shows series only as series.
func (s *Snapshot) EpisodeHits(q Query) []EpisodeHit {
	folded, band := q.prepare()
	if folded == "" {
		return nil
	}
	base := q
	base.Q = ""
	var out []EpisodeHit
	for _, it := range s.List(base) {
		for _, e := range it.eps {
			if !strings.Contains(e.folded, folded) {
				continue
			}
			if q.Dur != "" && model.BandOf(e.ep.RuntimeMin)&band == 0 {
				continue
			}
			out = append(out, EpisodeHit{Item: it, Episode: e.ep, Name: e.name})
		}
	}
	return out
}
