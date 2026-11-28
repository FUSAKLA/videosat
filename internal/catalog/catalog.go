// Package catalog holds the in-memory snapshot of the catalog: filters, facets, sorting and search.
package catalog

import (
	"bytes"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync/atomic"

	"golang.org/x/text/collate"
	"golang.org/x/text/language"

	"videosat/internal/model"
)

type Item struct {
	model.Title
	SeasonCount  int
	EpisodeCount int     // the episodes that can be played
	MissingCount int     // the episodes known by their name only (no recording yet)
	PlayURL      *string // film/video: link to play; nil for a series (random episode via the API)
	search       string
	words        []string // the words of the name and the original name (folded): what a fuzzy search compares
	nameF, origF string   // the name and the original name without diacritics and letter case (for the relevance of a search)
	sortKey      []byte
	tagSet       map[string]struct{}
	bands        uint8
	colls        []collRef // the collections the title is shown in: its own, otherwise the director's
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
	byEp  map[int64]epRef
	auto  map[string]int // collections made from directors
}

// collRef is a collection of a title: the name and the folded name (for comparing).
type collRef struct{ name, key string }

// epRef locates an episode in the snapshot.
type epRef struct {
	item *Item
	ep   model.Episode
}

// Settings are the catalog settings held together with the snapshot (reads never wait for SQL).
type Settings struct {
	Theme      string
	Paging     string // pages | scroll
	TileCols   int    // tiles in a row of the catalog
	UIScale    int    // size of the text and the controls in percent
	CollApart  bool   // the titles of a collection are listed on their own as well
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
	c.settings.Store(&Settings{Theme: "dark", Paging: "pages", TileCols: 7, UIScale: 100})
	return c
}

func (c *Catalog) Settings() Settings     { return *c.settings.Load() }
func (c *Catalog) SetSettings(s Settings) { c.settings.Store(&s) }

func (c *Catalog) Snapshot() *Snapshot { return c.cur.Load() }
func (c *Catalog) Replace(s *Snapshot) { c.cur.Store(s) }

func Build(titles []model.Title) *Snapshot {
	col := collate.New(language.Czech)
	var buf collate.Buffer
	s := &Snapshot{byID: make(map[int64]*Item, len(titles)), byEp: map[int64]epRef{}}
	for _, t := range titles {
		it := &Item{Title: t, tagSet: make(map[string]struct{}, len(t.Tags)), bands: t.Bands()}
		it.nameF, it.origF = model.Fold(t.Name), model.Fold(deref(t.OriginalName))
		it.words = foldedWords(it.nameF + " " + it.origF + " " + model.Fold(strings.Join(t.Collections, " ")) + " " + model.Fold(deref(t.Director)))
		it.search = model.Fold(t.Name + " " + deref(t.OriginalName) + " " + deref(t.Description) + " " + strings.Join(t.Collections, " ") + " " + deref(t.Director) + " " + deref(t.Country) + " " + strings.Join(t.Tags, " "))
		for _, c := range t.Collections {
			it.colls = append(it.colls, collRef{c, model.Fold(c)})
		}
		it.sortKey = append([]byte(nil), col.KeyFromString(&buf, t.Name)...)
		for _, tag := range t.Tags {
			it.tagSet[tag] = struct{}{}
		}
		for _, se := range t.Seasons {
			for _, e := range se.Episodes {
				if e.Missing() { // known by its name only: nothing to play, nothing to suggest
					it.MissingCount++
					continue
				}
				name := "Díl " + strconv.Itoa(e.Number)
				if e.Name != nil {
					name = *e.Name
				}
				s.byEp[e.ID] = epRef{it, e}
				it.eps = append(it.eps, epEntry{folded: model.Fold(name), name: name, ep: e})
			}
		}
		it.SeasonCount = len(t.Seasons)
		it.PlayURL = t.URL
		for _, se := range t.Seasons {
			it.EpisodeCount += len(se.Episodes)
		}
		it.EpisodeCount -= it.MissingCount // only the episodes that can be played count
		s.items = append(s.items, it)
		s.byID[t.ID] = it
	}
	s.assignDirectorCollections()
	return s
}

// MinDirectorTitles is how many titles a director needs (without a collection of their own) to get a collection.
const MinDirectorTitles = 3

// FirstDirector returns the first of the comma separated directors.
func FirstDirector(directors *string) string {
	first, _, _ := strings.Cut(deref(directors), ",")
	return strings.TrimSpace(first)
}

// assignDirectorCollections makes a collection of the titles of a director who has at least MinDirectorTitles of them
// that are not in a collection of their own.
func (s *Snapshot) assignDirectorCollections() {
	byDirector := map[string][]*Item{}
	for _, it := range s.items {
		if len(it.colls) > 0 {
			continue
		}
		if d := FirstDirector(it.Director); d != "" {
			key := model.Fold(d)
			byDirector[key] = append(byDirector[key], it)
		}
	}
	s.auto = map[string]int{}
	for _, items := range byDirector {
		if len(items) >= MinDirectorTitles {
			name := FirstDirector(items[0].Director) // one spelling for the whole collection
			s.auto[name] = len(items)
			for _, it := range items {
				it.colls = []collRef{{name, model.Fold(name)}}
			}
		}
	}
}

// AutoCollections returns the collections made automatically from directors (name and number of titles), sorted by name.
func (s *Snapshot) AutoCollections() []Facet {
	out := make([]Facet, 0, len(s.auto))
	for n, c := range s.auto {
		out = append(out, Facet{Value: n, Count: c})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Value < out[j].Value })
	return out
}

// CollectionNames are the collections the title is shown in.
func (it *Item) CollectionNames() []string {
	out := make([]string, len(it.colls))
	for i, c := range it.colls {
		out[i] = c.name
	}
	return out
}

// CollectionNamed returns the spelling of the title's collection that matches name (compared without diacritics and
// letter case), empty if there is none.
func (it *Item) CollectionNamed(name string) string {
	key := model.Fold(name)
	for _, c := range it.colls {
		if c.key == key {
			return c.name
		}
	}
	return ""
}

func deref(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}

func (s *Snapshot) Get(id int64) *Item { return s.byID[id] }

// Episode returns an episode and its series (nil: unknown id).
func (s *Snapshot) Episode(id int64) (*Item, *model.Episode) {
	r, ok := s.byEp[id]
	if !ok {
		return nil, nil
	}
	return r.item, &r.ep
}

func (s *Snapshot) Len() int { return len(s.items) }

type Query struct {
	Type   string
	Types  []string // any of these types (when set, Type is not used)
	Unseen bool     // only the titles that were not seen yet
	Fuzzy  bool     // the search tolerates typing mistakes (it only compares the names, not the descriptions)
	Tags   []string
	Lang   string
	Dur    string
	Q      string
	Sort   string
	// Collection limits the list to one collection (compared without diacritics and letter case).
	Collection string
	// PinnedFirst puts the pinned titles before the others (each group in the Sort order).
	PinnedFirst bool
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
	if q.Collection != "" && it.CollectionNamed(q.Collection) == "" {
		return false
	}
	if skip != dimType && len(q.Types) > 0 && !slices.Contains(q.Types, it.Type) {
		return false
	}
	if skip != dimType && len(q.Types) == 0 && q.Type != "" && it.Type != q.Type {
		return false
	}
	if q.Unseen && it.Seen {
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
	if folded != "" {
		if q.Fuzzy {
			return fuzzyMatch(it, foldedWords(folded))
		}
		if !contains(it.search, folded) {
			return false
		}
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
	sortItems(out, q.Sort, q.PinnedFirst)
	return out
}

func sortItems(items []*Item, mode string, pinnedFirst bool) {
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
		if pinnedFirst && a.Pinned != b.Pinned {
			return a.Pinned
		}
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
		case "-played":
			if a.PlayCount != b.PlayCount {
				return a.PlayCount > b.PlayCount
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

// SortForCatalog puts the titles in the order of the catalog: the pinned ones first, then the ones that are being watched (neither new nor
// finished: watch is the progress in percent by the id of the title), then by how many times they were played, and the rest in the
// order the list already has (alphabetical). The sort is stable.
func SortForCatalog(items []*Item, watch map[int64]int) {
	partly := func(it *Item) bool { w := watch[it.ID]; return w > 0 && w < 100 }
	slices.SortStableFunc(items, func(a, b *Item) int {
		switch {
		case a.Pinned != b.Pinned:
			if a.Pinned {
				return -1
			}
			return 1
		case partly(a) != partly(b):
			if partly(a) {
				return -1
			}
			return 1
		case a.PlayCount != b.PlayCount:
			return b.PlayCount - a.PlayCount
		}
		return 0
	})
}

// NameKeys are the keys that sort the names in the Czech alphabet (compare them with bytes.Compare).
func NameKeys(names []string) [][]byte {
	col := collate.New(language.Czech)
	var buf collate.Buffer
	out := make([][]byte, len(names))
	for i, n := range names {
		out[i] = append([]byte(nil), col.KeyFromString(&buf, n)...)
	}
	return out
}

// foldedWords splits a folded text into its words (letters and digits).
func foldedWords(s string) []string {
	return strings.FieldsFunc(s, func(r rune) bool { return !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9') })
}

// maxEdits is how many mistakes (a letter more, less, other or swapped) a word of n letters may have and still be taken for the searched one.
func maxEdits(n int) int {
	switch {
	case n < 4:
		return 0
	case n < 9:
		return 1
	}
	return 2
}

// editDistance is the number of edits that turn a into b (insert, delete, change, swap of two neighbours).
func editDistance(a, b string) int {
	ra, rb := []rune(a), []rune(b)
	d := make([][]int, len(ra)+1)
	for i := range d {
		d[i] = make([]int, len(rb)+1)
		d[i][0] = i
	}
	for j := range d[0] {
		d[0][j] = j
	}
	for i := 1; i <= len(ra); i++ {
		for j := 1; j <= len(rb); j++ {
			cost := 1
			if ra[i-1] == rb[j-1] {
				cost = 0
			}
			d[i][j] = min(d[i-1][j]+1, d[i][j-1]+1, d[i-1][j-1]+cost)
			if i > 1 && j > 1 && ra[i-1] == rb[j-2] && ra[i-2] == rb[j-1] {
				d[i][j] = min(d[i][j], d[i-2][j-2]+1)
			}
		}
	}
	return d[len(ra)][len(rb)]
}

// fuzzyMatch tells whether every word of the search (folded) is like a word of the title or the beginning of one: a typing mistake
// ("muninci" for "Mumínci") or a half written word still finds it.
func fuzzyMatch(it *Item, qwords []string) bool {
	for _, q := range qwords {
		n := len([]rune(q))
		ok := false
		for _, w := range it.words {
			rw := []rune(w)
			head := w
			if len(rw) > n { // the beginning of the word as long as the search
				head = string(rw[:n])
			}
			if editDistance(q, w) <= maxEdits(n) || editDistance(q, head) <= maxEdits(n) {
				ok = true
				break
			}
		}
		if !ok {
			return false
		}
	}
	return len(qwords) > 0
}

// wordStart tells whether the folded text starts with q or has a word that does.
func wordStart(text, q string) bool {
	if text == "" || q == "" {
		return false
	}
	if strings.HasPrefix(text, q) {
		return true
	}
	return strings.Contains(text, " "+q) || strings.Contains(text, "-"+q) || strings.Contains(text, "("+q)
}

// relevance says how well a title matches the searched text (folded): 0 the name begins with it, 1 a word of the name does, 2 the
// original name begins with it (or a word of it), 3 it is in the name, 4 in the original name, 5 only somewhere else (the description,
// the director, the tags…).
func relevance(it *Item, q string) int {
	switch {
	case strings.HasPrefix(it.nameF, q):
		return 0
	case wordStart(it.nameF, q):
		return 1
	case wordStart(it.origF, q):
		return 2
	case strings.Contains(it.nameF, q):
		return 3
	case strings.Contains(it.origF, q):
		return 4
	}
	return 5
}

// SortByRelevance orders the titles by how well they match the searched text: the name before the original name before the rest
// of the text. Titles that match equally well keep the order they have (the order of the catalog). The sort is stable.
func SortByRelevance(items []*Item, q string) {
	f := model.Fold(strings.TrimSpace(q))
	if f == "" {
		return
	}
	rank := make(map[*Item]int, len(items))
	for _, it := range items {
		rank[it] = relevance(it, f)
	}
	slices.SortStableFunc(items, func(a, b *Item) int { return rank[a] - rank[b] })
}

// Suggest returns at most limit matches (ignoring diacritics and letter case): the titles in the order of the catalog
// (the better match of the name first, then SortForCatalog; watch is the progress of the titles, may be nil), then the episodes.
func (s *Snapshot) Suggest(q string, limit int, watch map[int64]int) []Suggestion {
	f := model.Fold(strings.TrimSpace(q))
	if f == "" || limit <= 0 {
		return nil
	}
	var titles []*Item
	for _, it := range s.items {
		if contains(it.search, f) {
			titles = append(titles, it)
		}
	}
	if len(titles) == 0 { // nothing exact: the titles that are like what was typed (a mistake in it)
		qw := foldedWords(f)
		for _, it := range s.items {
			if fuzzyMatch(it, qw) {
				titles = append(titles, it)
			}
		}
	}
	sortItems(titles, "name", false)
	SortForCatalog(titles, watch)
	SortByRelevance(titles, q)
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

// Collections returns the names of the collections in use (sorted, one spelling per name).
func (s *Snapshot) Collections() []string {
	seen := map[string]string{}
	for _, it := range s.items {
		for _, c := range it.colls {
			if _, ok := seen[c.key]; !ok {
				seen[c.key] = c.name
			}
		}
	}
	out := make([]string, 0, len(seen))
	for _, c := range seen {
		out = append(out, c)
	}
	sort.Strings(out)
	return out
}
