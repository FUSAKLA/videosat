package pages

import (
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"

	"golang.org/x/text/collate"
	"golang.org/x/text/language"

	"katalog/internal/catalog"
	"katalog/internal/db"
	"katalog/internal/model"
)

// state is the catalog state in the URL: type, dur, tag (repeatable), lang, page.
type state struct {
	Type, Dur, Lang, Q, View string
	Collection               string // only the titles of this collection
	Tags                     []string
	Page                     int
}

func parseState(v url.Values) state {
	st := state{Type: v.Get("type"), Dur: v.Get("dur"), Lang: v.Get("lang"), Q: cleanQuery(v.Get("q")), Collection: cleanQuery(v.Get("collection")), View: parseView(v.Get("view")), Page: 1}
	switch st.Type {
	case model.TypeFilm, model.TypeSeries, model.TypeVideo:
	default:
		st.Type = ""
	}
	if _, ok := model.ParseBand(st.Dur); !ok {
		st.Dur = ""
	}
	for _, t := range v["tag"] {
		if n := model.NormalizeTag(t); n != "" && !slices.Contains(st.Tags, n) {
			st.Tags = append(st.Tags, n)
		}
	}
	if n, err := strconv.Atoi(v.Get("page")); err == nil && n > 1 {
		st.Page = n
	}
	return st
}

const viewList = "list"

// parseView returns "list" or "" (tiles, the default; not in the URL).
func parseView(v string) string {
	if v == viewList {
		return viewList
	}
	return ""
}

// viewButtons are the Tiles / List switches; href(view) builds a link with the same state.
func viewButtons(current string, href func(view string) string) []Btn {
	return []Btn{
		{Label: "Dlaždice", Icon: "grid", Href: href(""), On: current == ""},
		{Label: "Seznam", Icon: "list", Href: href(viewList), On: current == viewList},
	}
}

func cleanQuery(q string) string {
	q = strings.Join(strings.Fields(q), " ")
	if r := []rune(q); len(r) > maxQueryLen {
		q = string(r[:maxQueryLen])
	}
	return q
}

func (s state) with(change func(*state)) state {
	s.Tags = slices.Clone(s.Tags)
	change(&s)
	return s
}

// values builds the query without empty values; page 1 is omitted.
func (s state) values(withPage bool) url.Values {
	v := url.Values{}
	if s.Type != "" {
		v.Set("type", s.Type)
	}
	if s.Dur != "" {
		v.Set("dur", s.Dur)
	}
	for _, t := range s.Tags {
		v.Add("tag", t)
	}
	if s.Lang != "" {
		v.Set("lang", s.Lang)
	}
	if s.Q != "" {
		v.Set("q", s.Q)
	}
	if s.Collection != "" {
		v.Set("collection", s.Collection)
	}
	if s.View != "" {
		v.Set("view", s.View)
	}
	if withPage && s.Page > 1 {
		v.Set("page", strconv.Itoa(s.Page))
	}
	return v
}

func (s state) query() catalog.Query {
	return catalog.Query{Type: s.Type, Dur: s.Dur, Lang: s.Lang, Tags: s.Tags, Q: s.Q, Collection: s.Collection, Sort: "-played", PinnedFirst: true}
}

func (s state) filtered() bool {
	return s.Type != "" || s.Dur != "" || s.Lang != "" || s.Q != "" || s.Collection != "" || len(s.Tags) > 0
}

func (s state) href() string { return catalogHref(s.values(true)) }

func catalogHref(v url.Values) string {
	if q := v.Encode(); q != "" {
		return "/?" + q
	}
	return "/"
}

// backHref is the link back to the catalog according to the from parameter (the encoded catalog query).
func backHref(from string) string {
	v, _ := url.ParseQuery(from)
	return catalogHref(v)
}

type tileView struct {
	Src                           Src
	External                      bool   // episode: the whole tile goes straight to playing
	Strip                         string // strip over the image: "Seriál · 14 dílů", "Díl"
	Name, Detail, Play, PlayLabel string
	Poster, Preview               string
	Meta, Color                   string
	Length                        string // the runtime, shown over the image (top left); GridMeta is Meta without it
	GridMeta                      string
	Badge                         *Badge
	Pinned                        bool
}

// searchData is the search field shared by the pages (the form submits to the catalog).
type searchData struct {
	Q          string
	ClearQuery string      // link that cancels only the search
	Hidden     [][2]string // the other filters the search keeps
}

type catalogPageData struct {
	common
	searchData
	Count       string
	Collection  string // the open collection (its name is the heading)
	CollBack    string // link out of the collection
	TagChips    []Btn
	MoreTags    Btn
	HasMoreTags bool
	Durs        []Btn
	Reset       Btn
	List        bool
	Views       []Btn
	Tiles       []tileView
	GridClass   string
	Pager       Pager
	Message     string // state instead of the grid (empty catalog, nothing found)
	MessageBtn  *Btn
}

var (
	durOptions = [][2]string{{"short", "do 30 min"}, {"long", "nad 30 min"}}
)

// toggled returns the new filter value: choosing the same value again cancels the filter (a chip with ✕).
func toggled(current, value string) string {
	if current == value {
		return ""
	}
	return value
}

func (p *Pages) catalogPage(w http.ResponseWriter, r *http.Request) {
	st := parseState(r.URL.Query())
	firstPage := st.Page == 1
	snap := p.Catalog.Snapshot()
	items := snap.List(st.query())
	hits := snap.EpisodeHits(st.query()) // only when searching, always after the titles
	rows := singleRows(items)
	if st.Q == "" && st.Collection == "" { // the titles of a collection are one tile; searching and an open collection show them one by one
		rows = groupRows(items)
	}
	total := len(rows) + len(hits)
	c := p.common("Katalog")
	perPage := c.perPage(GridCols * GridRows)
	if st.View == viewList {
		perPage = c.perPage(ListRows)
	}
	cur, pages, from, to := paginate(total, perPage, st.Page)
	st.Page = cur
	if st.Q != "" && firstPage && total > 0 { // only successful searches, only the first page (not paging)
		if err := p.Store.RecordSearch(r.Context(), st.Q); err != nil {
			p.Log.Warn("search history", "error", err)
		}
	}

	d := catalogPageData{common: c, List: st.View == viewList}
	d.addScript("/js/suggest.js")
	d.addScript("/js/marquee.js")
	d.Views = viewButtons(st.View, func(v string) string { return st.with(func(s *state) { s.View, s.Page = v, 1 }).href() })
	d.GridClass = "cols-" + strconv.Itoa(GridCols) + " rows-" + strconv.Itoa(GridRows)
	if d.List {
		d.GridClass = "rows-" + strconv.Itoa(ListRows)
	}
	for _, o := range durOptions {
		d.Durs = append(d.Durs, Btn{Label: o[1], Class: "filter", On: st.Dur == o[0], Href: st.with(func(s *state) { s.Dur, s.Page = toggled(st.Dur, o[0]), 1 }).href()})
	}
	pickHref := func(kind string) string {
		return "/pick.html?" + url.Values{"kind": {kind}, "from": {st.values(true).Encode()}}.Encode()
	}
	d.Q = st.Q
	d.Count = itemsLabel(total)
	if st.Collection != "" {
		d.Collection, d.CollBack = st.Collection, st.with(func(s *state) { s.Collection, s.Page = "", 1 }).href()
		if len(items) > 0 {
			d.Collection = items[0].CollectionNamed(st.Collection)
		}
	}
	d.TagChips, d.HasMoreTags = p.tagChips(st, snap)
	d.MoreTags = Btn{Label: "Další ▸", Class: "filter", Href: pickHref("tag")}
	if st.Q != "" {
		d.ClearQuery = st.with(func(s *state) { s.Q, s.Page = "", 1 }).href()
	}
	for key, vals := range st.with(func(s *state) { s.Q = "" }).values(false) {
		for _, v := range vals {
			d.Hidden = append(d.Hidden, [2]string{key, v})
		}
	}
	slices.SortFunc(d.Hidden, func(a, b [2]string) int { return strings.Compare(a[0]+a[1], b[0]+b[1]) })
	d.Reset = Btn{Label: "✕", Title: "Zrušit filtry", Href: "/", Disabled: !st.filtered(), Class: "icon btn-reset"}

	from2 := st.values(true).Encode()
	for i := from; i < to; i++ {
		var t tileView
		switch {
		case i >= len(rows):
			t = episodeTile(hits[i-len(rows)])
		case rows[i].coll != "":
			t = collectionTile(rows[i], st)
		default:
			t = p.tile(rows[i].it, st.Dur, st.View, from2)
		}
		if t.Preview != "" {
			d.addScript("/js/preview.js")
		}
		d.Tiles = append(d.Tiles, t)
	}
	switch {
	case total == 0 && st.filtered():
		d.Message, d.MessageBtn = "Nic nenalezeno", &Btn{Label: "Zrušit filtry a hledání", Href: "/"}
	case total == 0:
		d.Message = "Katalog je zatím prázdný. Obsah se přidává v administraci."
	}
	d.Pager = newPager(cur, pages, func(page int) string { return st.with(func(s *state) { s.Page = page }).href() }).withOff(c.scroll())
	p.render(w, http.StatusOK, "catalog.html", d)
}

// titleSource: the source of a film from its link, of a series from the link of its first episode.
func titleSource(it *catalog.Item) string {
	if it.URL != nil {
		return it.Source
	}
	for _, se := range it.Seasons {
		for _, e := range se.Episodes {
			return model.SourceOf(e.URL)
		}
	}
	return model.SourceOther
}

// episodeTile is the tile of an episode found by a search; it goes straight to playing.
// playHref is the link that remembers the episode as played and then goes to the original site.
func playHref(episodeID int64) string { return "/play?e=" + strconv.FormatInt(episodeID, 10) }

// playTitleHref plays a film or a video through the server, which counts the play.
func playTitleHref(titleID int64) string { return "/play?t=" + strconv.FormatInt(titleID, 10) }

// playPage records the episode as the last played of its series and redirects to the original site.
// playPage counts a play and redirects to the original site: an episode (?e=) or a film / video (?t=).
func (p *Pages) playPage(w http.ResponseWriter, r *http.Request) {
	var target string
	var mark func() error
	if tid, _ := strconv.ParseInt(r.URL.Query().Get("t"), 10, 64); tid != 0 {
		if it := p.Catalog.Snapshot().Get(tid); it != nil && it.Type != model.TypeSeries && it.PlayURL != nil {
			target, mark = *it.PlayURL, func() error { return p.Store.MarkTitlePlayed(r.Context(), tid) }
		}
	} else {
		id, _ := strconv.ParseInt(r.URL.Query().Get("e"), 10, 64)
		if _, ep := p.Catalog.Snapshot().Episode(id); ep != nil {
			target, mark = ep.URL, func() error { return p.Store.MarkPlayed(r.Context(), id) }
		}
	}
	if target == "" {
		p.render(w, http.StatusNotFound, "title_missing.html", titlePageData{common: p.common("Katalog"), Back: "/"})
		return
	}
	if err := mark(); err != nil {
		p.Log.Warn("mark played", "url", r.URL.RawQuery, "error", err) // playing matters more than the mark
	} else if err := p.Reload(r.Context()); err != nil {
		p.Log.Warn("reload after play", "error", err)
	}
	w.Header().Set("Cache-Control", "no-store")
	http.Redirect(w, r, target, http.StatusFound)
}

func episodeTile(h catalog.EpisodeHit) tileView {
	v := tileView{
		External: true, Strip: "Díl", Src: sourceOf(model.SourceOf(h.Episode.URL)), Name: h.Name, Detail: playHref(h.Episode.ID), Color: colorClass(h.Name),
		Meta:   joinParts("Díl · "+h.Item.Name, runtimeLabel(h.Episode.RuntimeMin)),
		Length: runtimeLabel(h.Episode.RuntimeMin), GridMeta: "Díl · " + h.Item.Name,
	}
	switch {
	case h.Episode.PosterFile != nil:
		v.Poster = "/media/" + *h.Episode.PosterFile
	case h.Item.PosterFile != nil:
		v.Poster = "/media/" + *h.Item.PosterFile
	}
	if h.Episode.PreviewFile != nil && v.Poster != "" {
		v.Preview = "/media/" + *h.Episode.PreviewFile
	}
	return v
}

// maxTagChips is generous: the CSS hides the chips that do not fit on one row.
const maxTagChips = 30

// tagChips are the most frequent tags as toggle chips (AND); selected ones are always shown.
func (p *Pages) tagChips(st state, snap *catalog.Snapshot) ([]Btn, bool) {
	// Stable set and order: the most frequent tags in the whole catalog (not by the current filter), sorted by
	// count so that the chips do not shift after a click. A tag without results is only dimmed.
	all := snap.Facets(catalog.Query{}).Tags
	slices.SortFunc(all, func(a, b catalog.Facet) int {
		if a.Count != b.Count {
			return b.Count - a.Count
		}
		return strings.Compare(a.Value, b.Value)
	})
	shown := map[string]bool{}
	var names []string
	for _, f := range all {
		if len(names) < maxTagChips {
			shown[f.Value], names = true, append(names, f.Value)
		}
	}
	for _, t := range st.Tags { // a selected tag outside the most frequent ones is appended at the end
		if !shown[t] {
			shown[t], names = true, append(names, t)
		}
	}
	head := names[:min(len(names), maxTagChips)]

	counts := map[string]int{}
	for _, f := range snap.Facets(st.query()).Tags {
		counts[f.Value] = f.Count
	}
	var chips []Btn
	for _, name := range names {
		on := slices.Contains(st.Tags, name)
		chips = append(chips, Btn{Label: name, Class: "filter", On: on, Disabled: !on && counts[name] == 0, Href: st.with(func(s *state) {
			s.Page = 1
			if on {
				s.Tags = slices.DeleteFunc(s.Tags, func(t string) bool { return t == name })
			} else {
				s.Tags = append(s.Tags, name)
			}
		}).href()})
	}
	return chips, len(all) > len(head)
}

func (p *Pages) tile(it *catalog.Item, dur, view, from string) tileView {
	v := tileView{
		Name: it.Name, Color: colorClass(it.Name), Badge: csfdBadge(it.CsfdPercent), Pinned: it.Pinned,
		Detail: "/title.html?" + titleValues(it.ID, "", dur, 0, from, view).Encode(),
		Meta:   tileMeta(it, true),
	}
	v.GridMeta = v.Meta
	if it.Type != model.TypeSeries {
		v.Length, v.GridMeta = runtimeLabel(it.RuntimeMin), tileMeta(it, false)
	}
	v.Src = sourceOf(titleSource(it))
	if it.Type == model.TypeSeries {
		v.Strip = "Seriál"
		if it.EpisodeCount > 0 {
			v.Strip = joinParts("Seriál", partsLabel(it.EpisodeCount))
		}
	}
	if it.PosterFile != nil {
		v.Poster = "/media/" + *it.PosterFile
		if it.PreviewFile != nil {
			v.Preview = "/media/" + *it.PreviewFile
		}
	}
	switch {
	case it.Type == model.TypeSeries && it.EpisodeCount > 0:
		v.Play = "/api/v1/titles/" + strconv.FormatInt(it.ID, 10) + "/random-episode"
		if dur != "" {
			v.Play += "?dur=" + url.QueryEscape(dur)
		}
		v.PlayLabel = "Přehrát náhodný díl: " + it.Name
	case it.PlayURL != nil:
		v.Play, v.PlayLabel = playTitleHref(it.ID), "Přehrát: "+it.Name
	}
	return v
}

func tileMeta(it *catalog.Item, withLength bool) string {
	size := ""
	if withLength {
		size = runtimeLabel(it.RuntimeMin)
	}
	if it.Type == model.TypeSeries {
		size = seasonsLabel(it.SeasonCount)
	}
	if it.Type == model.TypeSeries { // the type is conveyed by the strip over the image
		return joinParts(size, langChip(it.AudioLang, it.IsDubbed), ageLabel(it.AgeMin))
	}
	return joinParts(typeLabel(it.Type), size, langChip(it.AudioLang, it.IsDubbed), ageLabel(it.AgeMin))
}

func titleValues(id int64, season, dur string, page int, from, view string) url.Values {
	v := url.Values{"id": {strconv.FormatInt(id, 10)}}
	if view != "" {
		v.Set("view", view)
	}
	if season != "" {
		v.Set("season", season)
	}
	if dur != "" {
		v.Set("dur", dur)
	}
	if page > 1 {
		v.Set("page", strconv.Itoa(page))
	}
	if from != "" {
		v.Set("from", from)
	}
	return v
}

// ---- tag and language picker ----

type chipView struct {
	Label string
	Count int
	Href  string
	On    bool
	Zero  bool
}

type pickPageData struct {
	common
	GridClass   string
	Heading     string
	Back        string
	Chips       []chipView
	Pager       Pager
	Clear, Done Btn
	Message     string
}

var czCollator = struct {
	sync.Mutex
	c *collate.Collator
}{c: collate.New(language.Czech)}

func czLess(a, b string) bool {
	czCollator.Lock()
	defer czCollator.Unlock()
	return czCollator.c.CompareString(a, b) < 0
}

func (p *Pages) pickPage(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	kind := "tag"
	if q.Get("kind") == "lang" {
		kind = "lang"
	}
	from := q.Get("from")
	fromVals, _ := url.ParseQuery(from)
	base := parseState(fromVals)
	// the selection lives in the page state (URL): s=1 means an explicitly given selection (even an empty one)
	var selected []string
	if q.Get("s") == "1" {
		selected = q["sel"]
	} else if kind == "tag" {
		selected = base.Tags
	} else if base.Lang != "" {
		selected = []string{base.Lang}
	}
	page, _ := strconv.Atoi(q.Get("p"))

	facets := p.Catalog.Snapshot().Facets(base.with(func(s *state) { s.Page = 1 }).query())
	list := facets.Tags
	if kind == "lang" {
		list = facets.Languages
	}
	label := func(f catalog.Facet) string {
		if kind == "lang" {
			return langName(f.Value)
		}
		return f.Value
	}
	slices.SortFunc(list, func(a, b catalog.Facet) int {
		switch {
		case czLess(label(a), label(b)):
			return -1
		case czLess(label(b), label(a)):
			return 1
		}
		return 0
	})

	c := p.common("Výběr – Katalog")
	cur, pages, from0, to := paginate(len(list), c.perPage(PickerPerPage), page)
	pickURL := func(sel []string, pg int) string {
		v := url.Values{"kind": {kind}, "from": {from}, "s": {"1"}}
		for _, s := range sel {
			v.Add("sel", s)
		}
		if pg > 1 {
			v.Set("p", strconv.Itoa(pg))
		}
		return "/pick.html?" + v.Encode()
	}
	toggled := func(val string) []string {
		on := slices.Contains(selected, val)
		switch {
		case on:
			return slices.DeleteFunc(slices.Clone(selected), func(s string) bool { return s == val })
		case kind == "lang":
			return []string{val}
		}
		return append(slices.Clone(selected), val)
	}

	d := pickPageData{common: c, Back: backHref(from), GridClass: "cols-" + strconv.Itoa(PickerCols) + " rows-" + strconv.Itoa(PickerRows)}
	d.Heading = "Štítky"
	if kind == "lang" {
		d.Heading = "Jazyk"
	}
	for _, f := range list[from0:to] {
		on := slices.Contains(selected, f.Value)
		d.Chips = append(d.Chips, chipView{Label: label(f), Count: f.Count, On: on, Zero: f.Count == 0 && !on, Href: pickURL(toggled(f.Value), cur)})
	}
	if len(list) == 0 {
		d.Message = "Zatím nejsou žádné položky"
	}
	d.Pager = newPager(cur, pages, func(pg int) string { return pickURL(selected, pg) }).withOff(c.scroll())
	d.Clear = Btn{Label: "Vymazat", Href: pickURL(nil, 1)}
	done := base.with(func(s *state) {
		s.Page = 1
		if kind == "tag" {
			s.Tags = selected
		} else {
			s.Lang = ""
			if len(selected) > 0 {
				s.Lang = selected[0]
			}
		}
	})
	d.Done = Btn{Label: "Hotovo", Href: done.href()}
	p.render(w, http.StatusOK, "pick.html", d)
}

// ---- detail titulu ----

type episodeView struct {
	Name, Meta, URL, Poster, Preview, Color string
	Length, GridMeta                        string // see tileView
	No                                      int
	Src                                     Src
	Last                                    bool // the episode played last
}

type titlePageData struct {
	common
	searchData
	Back        string
	Name        string
	Poster      string
	Color       string
	PlayURL     string
	ImagePlays  bool
	Line        string
	Subtitles   string
	Src         Src
	Badge       *Badge
	CsfdURL     string
	TmdbURL     string // the title's page on TMDB (empty until the importer has found it)
	TmdbBadge   *Badge
	Description string
	TagsLine    string
	ID          int64
	Pinned      bool
	Here        string // this page (where the pin button returns to)
	// series
	Seasons     []Btn
	NextSeasons Btn
	MoreSeasons bool
	Durs        []Btn
	Views       []Btn
	Episodes    []episodeView
	List        bool
	GridClass   string
	Pager       Pager
	NoSeasons   bool
	NoEpisodes  bool
}

// pinPage pins or unpins a title from its detail and returns to the page it was sent from.
func (p *Pages) pinPage(w http.ResponseWriter, r *http.Request) {
	id, _ := strconv.ParseInt(r.PostFormValue("id"), 10, 64)
	if err := p.Store.SetPinned(r.Context(), id, r.PostFormValue("pinned") == "1"); err != nil {
		if errors.Is(err, db.ErrNotFound) {
			p.render(w, http.StatusNotFound, "title_missing.html", titlePageData{common: p.common("Katalog"), Back: "/"})
			return
		}
		p.Log.Error("pin", "title", id, "error", err)
		http.Error(w, "Interní chyba serveru.", http.StatusInternalServerError)
		return
	}
	if err := p.Reload(r.Context()); err != nil {
		p.Log.Warn("reload after pin", "error", err)
	}
	back := r.PostFormValue("back")
	if !strings.HasPrefix(back, "/title.html?") { // only back to a detail, never anywhere else
		back = "/title.html?id=" + strconv.FormatInt(id, 10)
	}
	http.Redirect(w, r, back, http.StatusSeeOther)
}

func (p *Pages) titlePage(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	id, _ := strconv.ParseInt(q.Get("id"), 10, 64)
	from, dur := q.Get("from"), q.Get("dur")
	if _, ok := model.ParseBand(dur); !ok {
		dur = ""
	}
	it := p.Catalog.Snapshot().Get(id)
	d := titlePageData{common: p.common("Katalog"), Back: backHref(from)}
	if it == nil {
		p.render(w, http.StatusNotFound, "title_missing.html", d)
		return
	}
	d.Title = it.Name + " – Katalog"
	d.Name, d.Color = it.Name, colorClass(it.Name)
	d.ID, d.Pinned, d.Here = it.ID, it.Pinned, r.URL.RequestURI()
	if it.PosterFile != nil {
		d.Poster = "/media/" + *it.PosterFile
	}
	d.Badge = csfdBadge(it.CsfdPercent)
	if it.TmdbID != nil {
		d.TmdbURL, d.TmdbBadge = tmdbLink(it)
	}
	d.Src = sourceOf(titleSource(it))
	if it.CsfdURL != nil {
		d.CsfdURL = *it.CsfdURL
	}
	if it.Description != nil {
		d.Description = *it.Description
	}
	year := ""
	if it.Year != nil {
		year = strconv.Itoa(*it.Year)
	}
	lang := ""
	if it.AudioLang != nil {
		lang = langAdj(*it.AudioLang)
		if it.IsDubbed {
			lang += " (dabing)"
		}
	}

	if it.Type != model.TypeSeries {
		d.Line = joinParts(year, runtimeLabel(it.RuntimeMin), ageLabel(it.AgeMin), lang, directorLabel(it))
		var subs []string
		for _, l := range it.SubtitleLangs {
			subs = append(subs, langAdj(l))
		}
		if len(subs) > 0 {
			d.Subtitles = "Titulky: " + joinParts(subs...)
		}
		if len(it.Tags) > 0 {
			d.TagsLine = "Štítky: " + joinParts(it.Tags...)
		}
		if it.URL != nil {
			d.PlayURL = playTitleHref(it.ID)
		}
		d.ImagePlays = DetailImagePlays
		p.render(w, http.StatusOK, "title_film.html", d)
		return
	}

	d.Line = joinParts(year, seasonsLabel(it.SeasonCount), episodesLabel(it.EpisodeCount), strings.Join(it.Tags, ", "), ageLabel(it.AgeMin), lang, directorLabel(it))
	if len(it.Seasons) == 0 {
		d.NoSeasons = true
		p.render(w, http.StatusOK, "title_series.html", d)
		return
	}

	// season: empty = all seasons
	curSeason := q.Get("season")
	curIdx := -1
	for i, se := range it.Seasons {
		if strconv.Itoa(se.Number) == curSeason {
			curIdx = i
		}
	}
	if curIdx < 0 {
		curSeason = ""
	}
	view := parseView(q.Get("view"))
	href := func(season string, page int, dur string, view string) string {
		return "/title.html?" + titleValues(id, season, dur, page, from, view).Encode()
	}

	// season chips: "All seasons" + a window of up to SeasonsPerRow seasons that contains the current one
	group, groups := max(curIdx, 0)/SeasonsPerRow, (len(it.Seasons)+SeasonsPerRow-1)/SeasonsPerRow
	d.Seasons = append(d.Seasons, Btn{Label: "Všechny řady", Class: "filter", On: curSeason == "", Href: href("", 1, dur, view)})
	for i := group * SeasonsPerRow; i < min(len(it.Seasons), (group+1)*SeasonsPerRow); i++ {
		n := strconv.Itoa(it.Seasons[i].Number)
		d.Seasons = append(d.Seasons, Btn{Label: n + ". řada", Class: "filter", On: n == curSeason, Href: href(n, 1, dur, view)})
	}
	nextFirst := strconv.Itoa(it.Seasons[((group+1)%groups)*SeasonsPerRow].Number)
	d.NextSeasons = Btn{Label: "další ▸", Href: href(nextFirst, 1, dur, view)}
	d.MoreSeasons = groups > 1
	if dur != "" { // duration filter from the catalog: a chip with ✕ cancels it
		for _, o := range durOptions {
			if o[0] == dur {
				d.Durs = append(d.Durs, Btn{Label: "Délka: " + o[1] + " ✕", On: true, Href: href(curSeason, 1, "", view)})
			}
		}
	}
	d.Views = viewButtons(view, func(v string) string { return href(curSeason, 1, dur, v) })

	d.addScript("/js/marquee.js")
	band, _ := model.ParseBand(dur)
	var eps []episodeView
	lastAt := -1
	for si, se := range it.Seasons {
		if curIdx >= 0 && si != curIdx {
			continue
		}
		for _, e := range se.Episodes {
			if dur != "" && model.BandOf(e.RuntimeMin)&band == 0 {
				continue
			}
			name := "Díl " + strconv.Itoa(e.Number)
			if e.Name != nil {
				if n := trimSeriesName(it.Name, *e.Name); n != "" {
					name = n
				}
			}
			ev := episodeView{No: e.Number, Name: name, URL: playHref(e.ID), Last: it.LastEpisodeID != nil && *it.LastEpisodeID == e.ID, Color: colorClass(name), Src: sourceOf(model.SourceOf(e.URL)),
				Meta:   joinParts(strconv.Itoa(se.Number)+". řada", "díl "+strconv.Itoa(e.Number), runtimeLabel(e.RuntimeMin)),
				Length: runtimeLabel(e.RuntimeMin), GridMeta: joinParts(strconv.Itoa(se.Number)+". řada", "díl "+strconv.Itoa(e.Number))}
			switch { // the episode's own image, otherwise the series image
			case e.PosterFile != nil:
				ev.Poster = "/media/" + *e.PosterFile
			case it.PosterFile != nil:
				ev.Poster = "/media/" + *it.PosterFile
			}
			if e.PreviewFile != nil && ev.Poster != "" {
				ev.Preview = "/media/" + *e.PreviewFile
				d.addScript("/js/preview.js")
			}
			if ev.Last {
				lastAt = len(eps)
			}
			eps = append(eps, ev)
		}
	}
	perPage := d.perPage(EpisodeCols * EpisodeRows)
	d.GridClass = "cols-" + strconv.Itoa(EpisodeCols) + " rows-" + strconv.Itoa(EpisodeRows) + " wide"
	if d.List = view == viewList; d.List {
		perPage = d.perPage(EpisodeListRows)
		d.GridClass = "rows-" + strconv.Itoa(EpisodeListRows)
	}
	pg, _ := strconv.Atoi(q.Get("page"))
	if q.Get("page") == "" && lastAt >= 0 { // opening the series: the page with the episode played last
		pg = lastAt/perPage + 1
	}
	page, pages, f, t := paginate(len(eps), perPage, pg)
	d.Episodes, d.NoEpisodes = eps[f:t], len(eps) == 0
	d.Pager = newPager(page, pages, func(n int) string { return href(curSeason, n, dur, view) }).withOff(d.scroll())
	p.render(w, http.StatusOK, "title_series.html", d)
}

// trimSeriesName removes the series name from the start of an episode name ("Pan Karton - Zima" -> "Zima"): on the
// series page it only hides the real name. Empty result: the name is only the series name (or nothing is left of it).
func trimSeriesName(series, episode string) string {
	fs, fe := []rune(model.Fold(series)), []rune(model.Fold(episode))
	orig := []rune(episode)
	if len(fs) == 0 || len(fe) != len(orig) || len(fe) < len(fs) || string(fe[:len(fs)]) != string(fs) {
		return episode
	}
	rest := orig[len(fs):]
	if len(rest) > 0 && !strings.ContainsRune(" -–—:.,", rest[0]) {
		return episode // the series name is only the start of a longer word
	}
	return strings.Trim(string(rest), " -–—:.,")
}

// catalogRow is a row of the catalog: one title, or all the titles of a collection (coll is the collection name).
type catalogRow struct {
	it      *catalog.Item
	coll    string
	members []*catalog.Item
}

func singleRows(items []*catalog.Item) []catalogRow {
	rows := make([]catalogRow, len(items))
	for i, it := range items {
		rows[i] = catalogRow{it: it}
	}
	return rows
}

// groupRows replaces the titles of a collection with one row at the place of the first of them.
func groupRows(items []*catalog.Item) []catalogRow {
	var rows []catalogRow
	at := map[string]int{}
	for _, it := range items {
		names := it.CollectionNames()
		if len(names) == 0 {
			rows = append(rows, catalogRow{it: it})
		}
		for _, name := range names { // a title in several collections is a member of each
			key := model.Fold(name)
			if i, ok := at[key]; ok {
				rows[i].members = append(rows[i].members, it)
				continue
			}
			at[key] = len(rows)
			rows = append(rows, catalogRow{it: it, coll: name, members: []*catalog.Item{it}})
		}
	}
	return rows
}

// collectionTile is the tile of a collection: it opens the catalog limited to it.
func collectionTile(r catalogRow, st state) tileView {
	v := tileView{
		Name: r.coll, Color: colorClass(r.coll), Strip: "Kolekce", Meta: itemsLabel(len(r.members)),
		Detail: st.with(func(s *state) { s.Collection, s.Page = r.coll, 1 }).href(),
	}
	for _, it := range r.members {
		if it.PosterFile != nil {
			v.Poster = "/media/" + *it.PosterFile
			break
		}
	}
	return v
}

func directorLabel(it *catalog.Item) string {
	if it.Director == nil || strings.TrimSpace(*it.Director) == "" {
		return ""
	}
	return "Režie: " + strings.TrimSpace(*it.Director)
}

// tmdbLink returns the address of the title on TMDB and the badge with its score (nil without a score).
func tmdbLink(it *catalog.Item) (string, *Badge) {
	kind := "movie"
	if it.Type == model.TypeSeries {
		kind = "tv"
	}
	url := "https://www.themoviedb.org/" + kind + "/" + strconv.Itoa(*it.TmdbID)
	if it.TmdbPercent == nil {
		return url, nil
	}
	b := csfdBadge(it.TmdbPercent)
	b.Text = fmt.Sprintf("TMDB %d %%", *it.TmdbPercent)
	return url, b
}
