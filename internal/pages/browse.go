package pages

import (
	"bytes"
	"context"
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

	"videosat/internal/catalog"
	"videosat/internal/db"
	"videosat/internal/importer/prehraj"
	"videosat/internal/model"
	"videosat/internal/videodl"
)

// state is the catalog state in the URL: type, dur, tag (repeatable), lang, page.
type state struct {
	Dur, Lang, Q, View string
	Unseen             bool     // only what was not seen yet
	Types              []string // the kinds that are on (film, series, video, collection): any of them
	Collection         string   // only the titles of this collection
	Tags               []string
	Page               int
}

// kinds are the types of the titles that are on (the filter of collections is not a type of a title).
func (s state) kinds() []string {
	return slices.DeleteFunc(slices.Clone(s.Types), func(t string) bool { return t == typeCollection })
}

func (s state) hasType(t string) bool { return slices.Contains(s.Types, t) }

// withType turns the type on or off.
func (s state) withType(t string) []string {
	if slices.Contains(s.Types, t) {
		return slices.DeleteFunc(slices.Clone(s.Types), func(x string) bool { return x == t })
	}
	return append(slices.Clone(s.Types), t)
}

func parseState(v url.Values) state {
	st := state{Dur: v.Get("dur"), Lang: v.Get("lang"), Q: cleanQuery(v.Get("q")), Collection: cleanQuery(v.Get("collection")), View: parseView(v.Get("view")), Unseen: v.Get("unseen") == "1", Page: 1}
	for _, t := range v["type"] {
		switch t {
		case model.TypeFilm, model.TypeSeries, model.TypeVideo, typeCollection:
			if !slices.Contains(st.Types, t) {
				st.Types = append(st.Types, t)
			}
		}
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

// typeCollection is the filter that shows only the collections (it is not a type of a title).
const typeCollection = "collection"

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
	s.Types = slices.Clone(s.Types)
	change(&s)
	return s
}

// values builds the query without empty values; page 1 is omitted.
func (s state) values(withPage bool) url.Values {
	v := url.Values{}
	for _, t := range s.Types {
		v.Add("type", t)
	}
	if s.Unseen {
		v.Set("unseen", "1")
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
	return catalog.Query{Types: s.kinds(), Unseen: s.Unseen, Dur: s.Dur, Lang: s.Lang, Tags: s.Tags, Q: s.Q, Collection: s.Collection, Sort: "-played", PinnedFirst: true}
}

func (s state) filtered() bool {
	return len(s.Types) > 0 || s.Unseen || s.Dur != "" || s.Lang != "" || s.Q != "" || s.Collection != "" || len(s.Tags) > 0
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
	Strip, StripInfo, Icon        string // the strip at the bottom of the picture: the kind ("Seriál") and its size ("27 dílů"), the icon of the kind
	Sub                           string // the one line under the name (seasons, language, the score)
	Name, Detail, Play, PlayLabel string
	Poster, Preview               string
	Meta, Color                   string
	Length                        string // the runtime, shown over the image (top left); GridMeta is Meta without it
	GridMeta                      string
	Badge                         *Badge
	Pinned                        bool
	Seen                          bool   // seen already: the mark on the picture
	Type, Range, Lang             string // the columns of the list view: kind, size (length, seasons, items) and language
	Watch                         int    // how far the viewer is, in percent (0 = not started or finished): the thin bar under the image
	Stack                         bool   // a collection: drawn as a pile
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
	Fuzzy       bool // nothing matched exactly: the tiles are the titles that are like the typed text
	Active      int  // how many filters (type, tags, language, duration) are on
	Found, Of   int  // the tiles shown and the tiles of the whole catalog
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
	durOptions  = [][2]string{{"short", "do 30 min"}, {"long", "nad 30 min"}} // the duration filter is still understood in the address
	typeOptions = [][2]string{{model.TypeSeries, "seriály"}, {model.TypeFilm, "filmy"}, {typeCollection, "kolekce"}}
)

// toggled returns the new filter value: choosing the same value again cancels the filter (a chip with ×).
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
	fuzzy := false
	if st.Q != "" && len(items) == 0 && len(snap.EpisodeHits(st.query())) == 0 { // nothing exact: what is like the typed text (a typing mistake)
		q := st.query()
		q.Fuzzy = true
		if items = snap.List(q); len(items) > 0 {
			fuzzy = true
		}
	}
	watch, err := p.Store.WatchProgress(r.Context())
	if err != nil {
		p.Log.Warn("watch progress", "error", err) // the catalog works without the bars
	}
	catalog.SortForCatalog(items, watch)
	catalog.SortByRelevance(items, st.Q) // a search: the name before the original name before the rest of the text
	hits := snap.EpisodeHits(st.query()) // only when searching, always after the titles
	rows := singleRows(items)
	wantColl, kinds := st.hasType(typeCollection), st.kinds()
	if st.Q == "" && st.Collection == "" || wantColl && st.Collection == "" { // the titles of a collection are one tile; searching and an open collection show them one by one
		rows = groupRows(items)
		apart := p.Catalog.Settings().CollApart
		switch {
		case wantColl && len(kinds) > 0:
			rows = allRows(items) // the collections and the titles of the kinds that are on
		case wantColl:
			rows = slices.DeleteFunc(rows, func(r catalogRow) bool { return r.coll == "" }) // only the collections
		case apart && len(kinds) > 0:
			rows = singleRows(items) // a filter by the kind of the title lists the titles, the collections are not of a kind
		case apart:
			rows = allRows(items) // the setting: the tile of a collection and all its titles as well
		}
	}
	if st.Q == "" && st.Collection == "" {
		sortRows(rows, watch, p.Catalog.Settings().CollApart) // the tiles of collections are in the order too, but only a film or a series is "being watched"
	}
	total := len(rows) + len(hits)
	c := p.common("Videosat")
	perPage := c.perPage(c.TileCols * GridRows)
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

	d := catalogPageData{common: c, List: st.View == viewList, Fuzzy: fuzzy}
	d.addScript("/js/suggest.js")
	d.addScript("/js/marquee.js")
	d.addScript("/js/remember.js")
	d.addScript("/js/tags-all.js")
	d.Views = viewButtons(st.View, func(v string) string { return st.with(func(s *state) { s.View, s.Page = v, 1 }).href() })
	d.GridClass = "cols-" + strconv.Itoa(c.TileCols) + " rows-" + strconv.Itoa(GridRows)
	if d.List {
		d.GridClass = "rows-" + strconv.Itoa(ListRows)
	}
	for _, o := range typeOptions {
		d.Durs = append(d.Durs, Btn{Label: o[1], Class: "filter", On: st.hasType(o[0]), Href: st.with(func(s *state) { s.Types, s.Page = st.withType(o[0]), 1 }).href()})
	}
	d.Durs = append(d.Durs, Btn{Label: "nezhlédnuté", Class: "filter", On: st.Unseen, Href: st.with(func(s *state) { s.Unseen, s.Page = !st.Unseen, 1 }).href()}) // only what was not seen yet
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
	d.MoreTags = Btn{Label: "Všechny štítky", Class: "filter tags-toggle", Href: pickHref("tag")} // without scripts the link opens the picker; tags-all.js turns it into the panel
	if st.Q != "" {
		d.ClearQuery = st.with(func(s *state) { s.Q, s.Page = "", 1 }).href()
	}
	for key, vals := range st.with(func(s *state) { s.Q = "" }).values(false) {
		for _, v := range vals {
			d.Hidden = append(d.Hidden, [2]string{key, v})
		}
	}
	slices.SortFunc(d.Hidden, func(a, b [2]string) int { return strings.Compare(a[0]+a[1], b[0]+b[1]) })
	d.Active = len(st.Tags)
	d.Active += len(st.Types)
	if st.Unseen {
		d.Active++
	}
	for _, v := range []string{st.Dur, st.Lang} {
		if v != "" {
			d.Active++
		}
	}
	d.Found, d.Of = total, len(groupRows(snap.List(catalog.Query{})))
	d.Reset = Btn{Label: "", Title: "Zrušit filtry", Href: "/", Disabled: !st.filtered(), Class: "icon btn-reset"} // the cross is drawn by the CSS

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
			t.Watch = watch[rows[i].it.ID]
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

// continueEpisode picks the episode that the ▶ of a series plays: the one played last when it was not finished (its position is
// remembered), otherwise the one after it, and from the start when nothing was played or the series was watched to the end.
// An episode outside the duration band (a filter of the catalog) is skipped when looking for the next one. 0: no episode.
func (p *Pages) continueEpisode(r *http.Request, it *catalog.Item, band uint8, filtered bool) int64 {
	eps := episodeOrder(it)
	if len(eps) == 0 {
		return 0
	}
	fits := func(e model.Episode) bool { return !filtered || model.BandOf(e.RuntimeMin)&band != 0 }
	last := -1
	for i, e := range eps {
		if it.LastEpisodeID != nil && e.ID == *it.LastEpisodeID {
			last = i
		}
	}
	if last >= 0 {
		if sec, err := p.Store.Position(r.Context(), it.ID, eps[last].ID); err != nil {
			p.Log.Warn("position lookup", "error", err)
		} else if sec > 0 {
			return eps[last].ID // not finished: go on where it stopped
		}
		for _, e := range eps[last+1:] {
			if fits(e) {
				return e.ID
			}
		}
	}
	for _, e := range eps { // from the start
		if fits(e) {
			return e.ID
		}
	}
	return eps[0].ID
}

// probeHeader is sent by web/js/takeover.js with its request of a play link: the answer then never counts the play or leaves the site.
const probeHeader = "X-Videosat-Probe"

// playPage counts a play and sends the viewer to the video: the catalog's player when the video is stored locally
// or can be streamed (unless ?orig=1 asks for the original), otherwise the original site.
// An episode is ?e=, a film / video ?t=.
func (p *Pages) playPage(w http.ResponseWriter, r *http.Request) {
	if sid, _ := strconv.ParseInt(r.URL.Query().Get("s"), 10, 64); sid != 0 { // ▶ of a series: continue where the viewer was
		it := p.Catalog.Snapshot().Get(sid)
		var ep int64
		if it != nil && it.Type == model.TypeSeries {
			band, filtered := model.ParseBand(r.URL.Query().Get("dur"))
			ep = p.continueEpisode(r, it, band, filtered)
		}
		if ep == 0 {
			p.render(w, http.StatusNotFound, "title_missing.html", titlePageData{common: p.common("Videosat"), Back: "/"})
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		http.Redirect(w, r, "/play?e="+strconv.FormatInt(ep, 10), http.StatusFound)
		return
	}
	var target, player string
	var titleID, episodeID int64
	var mark func() error
	if tid, _ := strconv.ParseInt(r.URL.Query().Get("t"), 10, 64); tid != 0 {
		if it := p.Catalog.Snapshot().Get(tid); it != nil && it.Type != model.TypeSeries && it.PlayURL != nil {
			target, mark = *it.PlayURL, func() error { return p.Store.MarkTitlePlayed(r.Context(), tid) }
			titleID, player = tid, "/watch?t="+strconv.FormatInt(tid, 10)
		}
	} else {
		id, _ := strconv.ParseInt(r.URL.Query().Get("e"), 10, 64)
		if it, ep := p.Catalog.Snapshot().Episode(id); ep != nil {
			target, mark = ep.URL, func() error {
				// a series that was watched to the end starts again: the new viewing begins with nothing watched
				if done, err := p.Store.SeriesWatched(r.Context(), it.ID); err == nil && done {
					if _, err := p.Store.ResetProgress(r.Context(), it.ID); err != nil {
						p.Log.Warn("resetting the progress of a finished series", "title", it.ID, "error", err)
					}
				}
				return p.Store.MarkPlayed(r.Context(), id)
			}
			titleID, episodeID, player = it.ID, id, "/watch?e="+strconv.FormatInt(id, 10)
		}
	}
	if target == "" {
		p.render(w, http.StatusNotFound, "title_missing.html", titlePageData{common: p.common("Videosat"), Back: "/"})
		return
	}
	viaPlayer := r.URL.Query().Get("orig") == "" && p.playable(r, titleID, episodeID, target)
	if !viaPlayer && r.Header.Get(probeHeader) != "" {
		// the script that opens the player inside the page only asks whether there is a player for this link; there is none, so
		// it opens the link itself. Counting the play here as well would count one click twice.
		w.Header().Set("Cache-Control", "no-store")
		w.WriteHeader(http.StatusNoContent)
		return
	}
	if !viaPlayer { // the original site: there is nothing to measure the playing by, so it counts at once
		if err := mark(); err != nil {
			p.Log.Warn("mark played", "url", r.URL.RawQuery, "error", err) // playing matters more than the mark
		} else if err := p.Reload(r.Context()); err != nil {
			p.Log.Warn("reload after play", "error", err)
		}
	} // in the player it counts after minPlayed of playing (positionPage), so clicking through the videos is not playing them
	if viaPlayer {
		target = player
	}
	w.Header().Set("Cache-Control", "no-store")
	http.Redirect(w, r, target, http.StatusFound)
}

// positionPage remembers where the viewer is (the player reports it every few seconds) and tells the importer and the
// downloader that a video is playing. It answers 204.
func (p *Pages) positionPage(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 4096)
	if err := r.ParseForm(); err != nil {
		http.Error(w, "Neplatný požadavek.", http.StatusBadRequest)
		return
	}
	var titleID, epID int64
	if tid, _ := strconv.ParseInt(r.URL.Query().Get("t"), 10, 64); tid != 0 {
		if it := p.Catalog.Snapshot().Get(tid); it != nil && it.Type != model.TypeSeries {
			titleID = tid
		}
	} else if id, _ := strconv.ParseInt(r.URL.Query().Get("e"), 10, 64); id != 0 {
		if it, ep := p.Catalog.Snapshot().Episode(id); ep != nil {
			titleID, epID = it.ID, id
		}
	}
	if titleID == 0 {
		http.NotFound(w, r)
		return
	}
	p.Playback.Beat()
	sec, _ := strconv.Atoi(r.PostFormValue("s"))
	dur, _ := strconv.Atoi(r.PostFormValue("d"))
	if sec >= 0 && sec < 24*3600 && dur >= 0 && dur < 24*3600 {
		// The viewing counts (the play, the position, the watched episode) after minPlayed of net playing time, so that clicking through
		// the videos is not playing them. A client that does not send the time (p) is taken as having played enough.
		played, hasTime := playedTime(r)
		enough := !hasTime || played >= playedEnough(dur)
		if !enough && played >= carryOnPlayed { // a position that was saved before moves on once the viewer really carries on
			if saved, err := p.Store.Position(r.Context(), titleID, epID); err == nil && saved > 0 {
				enough = true
			}
		}
		if enough {
			if r.PostFormValue("c") == "1" && hasTime && played >= playedEnough(dur) { // the first time it is enough: the play counts
				p.countPlay(r.Context(), titleID, epID)
			}
			if err := p.Store.SavePosition(r.Context(), titleID, epID, sec, dur); err != nil {
				p.Log.Warn("saving the position", "error", err)
			}
			if dur > 0 && sec*100 >= dur*95 { // watched to the end (the end titles do not have to be): the progress is gone, the title is seen
				seen := epID == 0
				if epID != 0 { // an episode counts for the progress of the series, and the series is seen when all of its episodes are
					if err := p.Store.MarkWatched(r.Context(), titleID, epID); err != nil {
						p.Log.Warn("marking the episode watched", "error", err)
					}
					if done, err := p.Store.SeriesWatched(r.Context(), titleID); err == nil && done {
						seen = true
					}
				}
				if seen {
					if _, err := p.Store.SetSeen(r.Context(), true, titleID); err != nil {
						p.Log.Warn("marking the title seen", "error", err)
					} else if err := p.Reload(r.Context()); err != nil {
						p.Log.Warn("reload after seen", "error", err)
					}
				}
			}
		}
	}
	w.WriteHeader(http.StatusNoContent)
}

// storedFile returns the locally stored video of a film (episodeID 0) or an episode, empty when there is none.
func (p *Pages) storedFile(r *http.Request, titleID, episodeID int64) string {
	if !p.videosStored() {
		return ""
	}
	file, err := p.Store.LocalFile(r.Context(), titleID, episodeID)
	if err != nil {
		p.Log.Warn("local video lookup", "title", titleID, "error", err) // the original still plays
	}
	return file
}

// canStream reports whether the recording can be played from its site in the catalog's player.
func (p *Pages) canStream(pageURL string) bool {
	return p.Streamer != nil && p.Streamer.Supports(pageURL)
}

// playable reports whether the catalog's player can show the video: it is stored locally or can be streamed.
func (p *Pages) playable(r *http.Request, titleID, episodeID int64, pageURL string) bool {
	return p.canStream(pageURL) || p.storedFile(r, titleID, episodeID) != ""
}

type watchData struct {
	common
	Name, Kicker     string // the title of the page (the episode or the film) and the line above it (series · season · episode)
	Video            string // address of the video (the stored file or the stream)
	Back             string
	Orig             string // the original on the site of the recording (direct link)
	Poster           string
	PosURL           string // where the player reports the position (/position?t= or ?e=)
	Start            int    // the second to continue from (0 = from the start)
	Thumbs           string // address of the numbered snapshots of the recording (…/<hash>/), empty when there are none
	Prev, Next       string // /play links of the neighbouring episodes of a series (empty at the ends)
	AutoNext         bool   // the next episode opens in the player, so it follows by itself when this one ends
	EpIndex, EpTotal int    // which episode of how many (a series; 0 = a film)
	Stored, Streamed bool
}

// episodeOrder lists the episodes of a series in the order they are watched (by season, then by number).
func episodeOrder(it *catalog.Item) []model.Episode {
	var out []model.Episode
	for _, se := range it.Seasons {
		for _, e := range se.Episodes {
			if !e.Missing() { // an episode without a source is skipped: the next one and the automatic play go past it
				out = append(out, e)
			}
		}
	}
	return out
}

// watchPage plays a video in the catalog's own player: the locally stored file, otherwise a stream from the site.
// What the player cannot show goes to the original.
func (p *Pages) watchPage(w http.ResponseWriter, r *http.Request) {
	missing := func() {
		p.render(w, http.StatusNotFound, "title_missing.html", titlePageData{common: p.common("Videosat"), Back: "/"})
	}
	var it *catalog.Item
	var ep *model.Episode
	if tid, _ := strconv.ParseInt(r.URL.Query().Get("t"), 10, 64); tid != 0 {
		it = p.Catalog.Snapshot().Get(tid)
		if it != nil && (it.Type == model.TypeSeries || it.PlayURL == nil) {
			it = nil
		}
	} else {
		id, _ := strconv.ParseInt(r.URL.Query().Get("e"), 10, 64)
		it, ep = p.Catalog.Snapshot().Episode(id)
	}
	if it == nil {
		missing()
		return
	}
	var epID int64
	d := watchData{common: p.common(it.Name + " – Videosat"), Name: it.Name, Back: "/title.html?id=" + strconv.FormatInt(it.ID, 10)}
	if ep != nil {
		epID, d.Orig = ep.ID, ep.URL
		d.Name = strconv.Itoa(ep.Number) + ". díl"
		if ep.Name != nil {
			if n := trimSeriesName(it.Name, *ep.Name); n != "" {
				d.Name = n
			}
		}
		season := 0
		for _, se := range it.Seasons {
			for _, e := range se.Episodes {
				if e.ID == ep.ID {
					season = se.Number
				}
			}
		}
		d.Kicker = joinParts(it.Name, strconv.Itoa(season)+". řada", strconv.Itoa(ep.Number)+". díl")
	} else {
		d.Orig = *it.PlayURL
	}
	switch file := p.storedFile(r, it.ID, epID); {
	case file != "":
		d.Video, d.Stored = "/video/"+file, true
	case p.canStream(d.Orig):
		src, err := p.Streamer.Source(r.Context(), d.Orig)
		if err != nil {
			p.Log.Warn("streaming: no source, opening the original", "url", d.Orig, "error", err)
			http.Redirect(w, r, d.Orig, http.StatusFound)
			return
		}
		d.Video, d.Streamed = src, true
	default:
		http.Redirect(w, r, d.Orig, http.StatusFound)
		return
	}
	if it.PosterFile != nil {
		d.Poster = "/media/" + *it.PosterFile
	}
	if ep != nil { // previous / next episode of the series
		eps := episodeOrder(it)
		for i, e := range eps {
			if e.ID != ep.ID {
				continue
			}
			d.EpIndex, d.EpTotal = i+1, len(eps)
			if i > 0 {
				d.Prev = playHref(eps[i-1].ID)
			}
			if i+1 < len(eps) {
				n := eps[i+1]
				d.Next = playHref(n.ID)
				d.AutoNext = p.playable(r, it.ID, n.ID, n.URL)
			}
		}
	}
	if ep != nil {
		d.PosURL = "/position?e=" + strconv.FormatInt(ep.ID, 10)
	} else {
		d.PosURL = "/position?t=" + strconv.FormatInt(it.ID, 10)
	}
	if sec, err := p.Store.Position(r.Context(), it.ID, epID); err != nil {
		p.Log.Warn("position lookup", "error", err)
	} else {
		d.Start = sec
	}
	if th := prehraj.ThumbURL(d.Orig); th != "" {
		d.Thumbs = strings.TrimSuffix(th, "1.jpg")
	}
	if d.Stored { // a video stored here has its own snapshots when they were made (ffmpeg), the site's ones are only for its recordings
		if file := strings.TrimPrefix(d.Video, "/video/"); videodl.HasThumbs(p.Videos.Dir(), file) {
			d.Thumbs = "/video-thumbs/" + file + "/"
		}
	}
	d.addScript("/js/player.js")
	w.Header().Set("Cache-Control", "no-store") // the stream address is signed and expires
	p.render(w, http.StatusOK, "watch.html", d)
}

func episodeTile(h catalog.EpisodeHit) tileView {
	v := tileView{
		External: true, Strip: "Díl", StripInfo: runtimeLabel(h.Episode.RuntimeMin), Icon: "episode", Sub: "Díl · " + h.Item.Name, Src: sourceOf(model.SourceOf(h.Episode.URL)), Name: h.Name, Detail: playHref(h.Episode.ID), Color: colorClass(h.Name),
		Meta:   joinParts("Díl · "+h.Item.Name, runtimeLabel(h.Episode.RuntimeMin)),
		Length: runtimeLabel(h.Episode.RuntimeMin), GridMeta: "Díl · " + h.Item.Name,
		Type: "Díl", Range: runtimeLabel(h.Episode.RuntimeMin),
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

// maxTagChips is generous: the CSS hides the chips that do not fit on one row, and tags-all.js lists all of them in a panel.
const maxTagChips = 500

// tagChips are the tags as toggle chips (AND): the selected ones first, then by frequency.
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
	// the selected tags come first, so a tag picked from the panel of all tags is in the visible part of the row; the rest keep the order by count
	shown := map[string]bool{}
	var names []string
	for _, t := range st.Tags {
		if !shown[t] {
			shown[t], names = true, append(names, t)
		}
	}
	for _, f := range all {
		if len(names) < maxTagChips && !shown[f.Value] {
			shown[f.Value], names = true, append(names, f.Value)
		}
	}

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
	return chips, len(all) > 0 // the one "Všechny" button: a link to the paged picker, which tags-all.js turns into the panel of all tags
}

func (p *Pages) tile(it *catalog.Item, dur, view, from string) tileView {
	v := tileView{
		Name: it.Name, Color: colorClass(it.Name), Badge: csfdBadge(it.CsfdPercent), Pinned: it.Pinned, Seen: it.Seen,
		Detail: "/title.html?" + titleValues(it.ID, "", dur, 0, from, view).Encode(),
		Meta:   tileMeta(it, true),
	}
	v.GridMeta = v.Meta
	v.Type, v.Lang = typeLabel(it.Type), langInfo(it)
	v.Strip, v.Icon = typeLabel(it.Type), "film"
	score := ""
	if it.CsfdPercent != nil {
		score = "ČSFD " + strconv.Itoa(*it.CsfdPercent) + " %"
	}
	if it.Type != model.TypeSeries {
		v.StripInfo = runtimeLabel(it.RuntimeMin)
		v.Sub = joinParts(v.Lang, score)
	}
	if it.Type == model.TypeSeries {
		v.Range = seasonsLabel(it.SeasonCount)
	} else {
		v.Range = runtimeLabel(it.RuntimeMin)
	}
	if it.Type != model.TypeSeries {
		v.Length, v.GridMeta = runtimeLabel(it.RuntimeMin), tileMeta(it, false)
	}
	v.Src = sourceOf(titleSource(it))
	if it.Type == model.TypeSeries {
		v.Strip, v.Icon = "Seriál", "series"
		if it.EpisodeCount > 0 {
			v.StripInfo = partsLabel(it.EpisodeCount)
		}
		v.Sub = joinParts(seasonsLabel(it.SeasonCount), v.Lang, score)
	}
	if it.PosterFile != nil {
		v.Poster = "/media/" + *it.PosterFile
		if it.PreviewFile != nil {
			v.Preview = "/media/" + *it.PreviewFile
		}
	}
	switch {
	case it.Type == model.TypeSeries && it.EpisodeCount > 0:
		v.Play = "/play?s=" + strconv.FormatInt(it.ID, 10)
		if dur != "" {
			v.Play += "&dur=" + url.QueryEscape(dur)
		}
		v.PlayLabel = "Pokračovat v seriálu: " + it.Name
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
	if it.Type == model.TypeSeries {
		episodes := ""
		if it.EpisodeCount > 0 {
			episodes = partsLabel(it.EpisodeCount)
		}
		return joinParts(typeLabel(it.Type), size, episodes, langInfo(it), ageLabel(it.AgeMin))
	}
	return joinParts(typeLabel(it.Type), size, langInfo(it), ageLabel(it.AgeMin))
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

	c := p.common("Výběr – Videosat")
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
	Local                                   bool // the video is stored locally
	Off                                     bool // known by its name only: shown grey, nothing to play
	Season                                  int
}

// seasonGroup is a season on the page of a series that shows all its seasons: all its episodes under the heading of the season.
type seasonGroup struct {
	Title, Count string
	Episodes     []episodeView
}

type titlePageData struct {
	common
	searchData
	CanReset    bool // the title was started: the button that forgets how far the viewer is
	Seen        bool // seen already: the button that marks or unmarks it
	Back        string
	Name        string
	Poster      string
	Color       string
	PlayURL     string
	ImagePlays  bool
	Local       bool   // the video is stored locally (the play link opens the player)
	OrigURL     string // the original, offered next to a local video
	Line        string
	Subtitles   string
	Src         Src
	Badge       *Badge
	CsfdURL     string
	TmdbURL     string // the title's page on TMDB (empty until the importer has found it)
	TmdbBadge   *Badge
	Description string
	TagsLine    string
	TagList     []string // the tags of a series as chips under the title
	Director    string   // "Režie: …" of a series
	Count       string   // how many episodes the list shows ("38 epizod")
	EpCols      int      // episode tiles in a row (the grids of the seasons)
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
	// the seasons one under another (all seasons of a series with more of them), the button of the head that continues
	Groups        []seasonGroup
	Continue      string
	ContinueLabel string
}

// pinPage pins or unpins a title from its detail and returns to the page it was sent from.
func (p *Pages) pinPage(w http.ResponseWriter, r *http.Request) {
	id, _ := strconv.ParseInt(r.PostFormValue("id"), 10, 64)
	if err := p.Store.SetPinned(r.Context(), id, r.PostFormValue("pinned") == "1"); err != nil {
		if errors.Is(err, db.ErrNotFound) {
			p.render(w, http.StatusNotFound, "title_missing.html", titlePageData{common: p.common("Videosat"), Back: "/"})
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

// seenPage marks a title as seen or unmarks it (from its detail) and returns to the page it was sent from.
func (p *Pages) seenPage(w http.ResponseWriter, r *http.Request) {
	id, _ := strconv.ParseInt(r.PostFormValue("id"), 10, 64)
	n, err := p.Store.SetSeen(r.Context(), r.PostFormValue("seen") == "1", id)
	if err != nil {
		p.Log.Error("seen", "title", id, "error", err)
		http.Error(w, "Interní chyba serveru.", http.StatusInternalServerError)
		return
	}
	if n > 0 {
		if err := p.Reload(r.Context()); err != nil {
			p.Log.Warn("reload after seen", "error", err)
		}
	}
	back := r.PostFormValue("back")
	if !strings.HasPrefix(back, "/title.html?") { // only back to a detail, never anywhere else
		back = "/title.html?id=" + strconv.FormatInt(id, 10)
	}
	http.Redirect(w, r, back, http.StatusSeeOther)
}

// resetProgressPage forgets how far the viewer is in a title (from its detail) and returns to the page it was sent from.
func (p *Pages) resetProgressPage(w http.ResponseWriter, r *http.Request) {
	id, _ := strconv.ParseInt(r.PostFormValue("id"), 10, 64)
	if _, err := p.Store.ResetProgress(r.Context(), id); err != nil {
		p.Log.Error("reset progress", "title", id, "error", err)
		http.Error(w, "Interní chyba serveru.", http.StatusInternalServerError)
		return
	}
	if err := p.Reload(r.Context()); err != nil {
		p.Log.Warn("reload after reset", "error", err)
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
	d := titlePageData{common: p.common("Videosat"), Back: backHref(from)}
	if it == nil {
		p.render(w, http.StatusNotFound, "title_missing.html", d)
		return
	}
	d.Title = it.Name + " – Videosat"
	d.Name, d.Color = it.Name, colorClass(it.Name)
	d.ID, d.Pinned, d.Seen, d.Here = it.ID, it.Pinned, it.Seen, r.URL.RequestURI()
	if watch, err := p.Store.WatchProgress(r.Context()); err == nil {
		d.CanReset = watch[it.ID] > 0 || it.LastEpisodeID != nil
	}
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
	czech := it.AudioLang != nil && *it.AudioLang == "cs" // the usual case says nothing: the language and the subtitles are only for a title that is not Czech
	if it.AudioLang != nil && !czech {
		lang = langAdj(*it.AudioLang)
	}

	if it.Type != model.TypeSeries {
		d.Line = joinParts(year, countryLabel(it), runtimeLabel(it.RuntimeMin), resolutionLabel(it.Resolution), ageLabel(it.AgeMin), lang, directorLabel(it))
		if czechSubtitles(it) {
			d.Subtitles = "České titulky"
		}
		if len(it.Tags) > 0 {
			d.TagsLine = "Štítky: " + joinParts(it.Tags...)
		}
		if it.URL != nil {
			d.PlayURL = playTitleHref(it.ID)
		}
		d.ImagePlays = DetailImagePlays
		if it.PlayURL != nil {
			d.Local = p.storedFile(r, it.ID, 0) != ""
			if d.Local || p.canStream(*it.PlayURL) { // the play link opens the player, so the original gets its own link
				d.OrigURL = *it.PlayURL
			}
		}
		p.render(w, http.StatusOK, "title_film.html", d)
		return
	}

	d.Line = joinParts(year, countryLabel(it), seasonsLabel(it.SeasonCount), episodesLabel(it.EpisodeCount), ageLabel(it.AgeMin), lang)
	d.TagList, d.Director = it.Tags, directorLabel(it)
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
				d.Durs = append(d.Durs, Btn{Label: "Délka: " + o[1] + " ×", On: true, Href: href(curSeason, 1, "", view)})
			}
		}
	}
	d.Views = viewButtons(view, func(v string) string { return href(curSeason, 1, dur, v) })

	d.addScript("/js/marquee.js")
	d.addScript("/js/more.js")
	d.addScript("/js/intro.js")
	stored := map[int64]bool{} // episodes with a locally stored video
	if p.videosStored() {
		if lv, err := p.Store.ListLocal(r.Context(), it.ID); err != nil {
			p.Log.Warn("local videos", "title", it.ID, "error", err)
		} else {
			for _, v := range lv {
				if v.EpisodeID != nil && v.Status == db.LocalDone {
					stored[*v.EpisodeID] = true
				}
			}
		}
	}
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
			if e.Missing() {
				ev := episodeView{Season: se.Number, No: e.Number, Name: name, Off: true, Color: colorClass(name),
					Meta:   joinParts(strconv.Itoa(se.Number)+". řada", "díl "+strconv.Itoa(e.Number), "zatím bez zdroje"),
					Length: runtimeLabel(e.RuntimeMin), GridMeta: strconv.Itoa(e.Number) + ". díl · zatím bez zdroje"}
				if it.PosterFile != nil {
					ev.Poster = "/media/" + *it.PosterFile
				}
				eps = append(eps, ev)
				continue
			}
			ev := episodeView{Season: se.Number, No: e.Number, Name: name, URL: playHref(e.ID), Last: it.LastEpisodeID != nil && *it.LastEpisodeID == e.ID, Local: stored[e.ID], Color: colorClass(name), Src: sourceOf(model.SourceOf(e.URL)),
				Meta:   joinParts(strconv.Itoa(se.Number)+". řada", "díl "+strconv.Itoa(e.Number), runtimeLabel(e.RuntimeMin)),
				Length: runtimeLabel(e.RuntimeMin), GridMeta: strconv.Itoa(e.Number) + ". díl"}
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
	epCols := d.episodeCols()
	d.EpCols = epCols
	perPage := d.perPage(epCols * EpisodeRows)
	d.GridClass = "cols-" + strconv.Itoa(epCols) + " rows-" + strconv.Itoa(EpisodeRows) + " wide"
	if d.List = view == viewList; d.List {
		perPage = d.perPage(EpisodeListRows)
		d.GridClass = "rows-" + strconv.Itoa(EpisodeListRows)
	}
	d.Count = episodesLabel(len(eps))
	d.Continue, d.ContinueLabel = p.continueButton(r, it)
	if curIdx < 0 && len(it.Seasons) > 1 && !d.List { // all seasons: one under another, the first episodes of each and a link to the whole season
		for _, se := range it.Seasons {
			var inSeason []episodeView
			for _, ev := range eps {
				if ev.Season == se.Number {
					inSeason = append(inSeason, ev)
				}
			}
			if len(inSeason) == 0 {
				continue
			}
			g := seasonGroup{Title: strconv.Itoa(se.Number) + ". řada", Count: episodesLabel(len(inSeason)), Episodes: inSeason}
			d.Groups = append(d.Groups, g)
		}
		d.NoEpisodes = len(d.Groups) == 0
		d.Pager = Pager{Off: true}
		p.render(w, http.StatusOK, "title_series.html", d)
		return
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

// continueButton is the main button of a series: it continues where the viewer was (the label names the episode) or, when
// nothing was played, starts the first one. Empty without episodes.
func (p *Pages) continueButton(r *http.Request, it *catalog.Item) (href, label string) {
	id := p.continueEpisode(r, it, 0, false)
	if id == 0 {
		return "", ""
	}
	for _, e := range episodeOrder(it) {
		if e.ID != id {
			continue
		}
		name := strconv.Itoa(e.Number) + ". díl"
		if e.Name != nil {
			if n := trimSeriesName(it.Name, *e.Name); n != "" {
				name = n
			}
		}
		verb := "Přehrát"
		if it.LastEpisodeID != nil {
			verb = "Pokračovat"
		}
		return playHref(id), verb + " · " + name
	}
	return "", ""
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

// allRows is the tile of every collection (at the place of its first title) and then every title on its own.
func allRows(items []*catalog.Item) []catalogRow {
	first := map[*catalog.Item][]catalogRow{}
	for _, r := range groupRows(items) {
		if r.coll != "" {
			first[r.it] = append(first[r.it], r)
		}
	}
	rows := make([]catalogRow, 0, len(items))
	for _, it := range items {
		rows = append(rows, first[it]...)
		rows = append(rows, catalogRow{it: it})
	}
	return rows
}

// collectionTile is the tile of a collection: it opens the catalog limited to it.
func collectionTile(r catalogRow, st state) tileView {
	v := tileView{
		Name: r.coll, Color: colorClass(r.coll), Strip: "Kolekce", StripInfo: itemsLabel(len(r.members)), Icon: "coll", Meta: itemsLabel(len(r.members)), Stack: true,
		Type: "Kolekce", Range: itemsLabel(len(r.members)),
		Detail: st.with(func(s *state) {
			s.Collection, s.Page = r.coll, 1
			if s.hasType(typeCollection) { // inside a collection its titles are listed, not the collections
				s.Types = s.kinds()
			}
		}).href(),
	}
	if byDirector(r) {
		v.Strip, v.Type, v.Icon = "Režisér", "Režisér", "director"
	}
	for _, it := range r.members {
		if it.PosterFile != nil {
			v.Poster = "/media/" + *it.PosterFile
			break
		}
	}
	return v
}

// byDirector tells that a collection is the work of one director: its name is the director of most of its titles.
func byDirector(r catalogRow) bool {
	n := 0
	for _, it := range r.members {
		if it.Director != nil && model.Fold(strings.TrimSpace(*it.Director)) == model.Fold(r.coll) {
			n++
		}
	}
	return n > 0 && n*2 >= len(r.members)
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

// tileLang is the language on a tile and in the list: Czech (also dubbed) is the usual case and says nothing, so only another
// language is shown.
func tileLang(code *string, dubbed bool) string {
	if code == nil || *code == "cs" {
		return ""
	}
	return langChip(code, dubbed)
}

// countryLabel is the country of origin for the line of the detail ("" without it).
func countryLabel(it *catalog.Item) string {
	if it.Country == nil {
		return ""
	}
	return strings.TrimSpace(*it.Country)
}

// sortRows puts the tiles in the order of the catalog: the pinned ones first, then the films and series that are being watched, then by
// how many times they were played, and the rest alphabetically. A collection is placed like a title of its own: it is pinned when one of its
// titles is (not when the titles of collections are listed apart: the pinned one is then at the top on its own), it has no plays (the plays of its titles do not count), and it is never "being watched" (a started title in it must not move the whole
// collection forward), its name is the collection's.
func sortRows(rows []catalogRow, watch map[int64]int, apart bool) {
	type key struct {
		pinned, partly bool
		plays          int
	}
	keys := make(map[int]key, len(rows)) // by the position the row has now
	names := make([]string, len(rows))
	for i, r := range rows {
		if r.coll == "" {
			w := watch[r.it.ID]
			keys[i], names[i] = key{r.it.Pinned, w > 0 && w < 100, r.it.PlayCount}, r.it.Name
			continue
		}
		k := key{}
		for _, m := range r.members {
			k.pinned = k.pinned || m.Pinned && !apart // the pinned title of a collection that is listed apart is at the top on its own
		}
		keys[i], names[i] = k, r.coll
	}
	nameKeys := catalog.NameKeys(names)
	order := make([]int, len(rows))
	for i := range order {
		order[i] = i
	}
	slices.SortStableFunc(order, func(a, b int) int {
		ka, kb := keys[a], keys[b]
		switch {
		case ka.pinned != kb.pinned:
			if ka.pinned {
				return -1
			}
			return 1
		case ka.partly != kb.partly:
			if ka.partly {
				return -1
			}
			return 1
		case ka.plays != kb.plays:
			return kb.plays - ka.plays
		}
		return bytes.Compare(nameKeys[a], nameKeys[b])
	})
	sorted := make([]catalogRow, len(rows))
	for i, from := range order {
		sorted[i] = rows[from]
	}
	copy(rows, sorted)
}

// czechSubtitles tells that a foreign title has Czech subtitles: the only subtitles that matter, and not for a Czech title or a Slovak one
// (a Slovak recording is understood without them).
func czechSubtitles(it *catalog.Item) bool {
	if it.AudioLang == nil || *it.AudioLang == "cs" || *it.AudioLang == "sk" {
		return false
	}
	return slices.Contains(it.SubtitleLangs, "cs")
}

// langInfo is the language of a title that is not Czech and "+ tit" when it has Czech subtitles ("EN + tit"); "" for a Czech title.
func langInfo(it *catalog.Item) string {
	lang := tileLang(it.AudioLang, it.IsDubbed)
	if lang != "" && czechSubtitles(it) {
		lang += " + tit"
	}
	return lang
}

// minPlayed is how long a video has to be played (net, without the pauses and the jumps) to count as played: shorter videos need half of
// their length.
const minPlayed = 5 * 60

// carryOnPlayed is the net playing time after which an already saved position follows the playback (a shorter look is not progress).
const carryOnPlayed = 60

func playedEnough(duration int) int {
	if duration > 0 {
		return min(minPlayed, duration/2)
	}
	return minPlayed
}

// playedTime is the net seconds of playing that the player reports (p), and whether it reported them.
func playedTime(r *http.Request) (int, bool) {
	v := r.PostFormValue("p")
	if v == "" {
		return 0, false
	}
	n, err := strconv.Atoi(v)
	if err != nil || n < 0 {
		return 0, true
	}
	return min(n, 24*3600), true
}

// countPlay makes the viewing count as a play: the number of plays, the episode played last, and a series that was watched to the end
// starts again from nothing.
func (p *Pages) countPlay(ctx context.Context, titleID, epID int64) {
	var err error
	if epID != 0 {
		if done, derr := p.Store.SeriesWatched(ctx, titleID); derr == nil && done {
			if _, rerr := p.Store.ResetProgress(ctx, titleID); rerr != nil {
				p.Log.Warn("resetting the progress of a finished series", "title", titleID, "error", rerr)
			}
		}
		err = p.Store.MarkPlayed(ctx, epID)
	} else {
		err = p.Store.MarkTitlePlayed(ctx, titleID)
	}
	if err != nil {
		p.Log.Warn("mark played", "title", titleID, "error", err)
		return
	}
	if _, err := p.Store.SetSeen(ctx, true, titleID); err != nil { // watched for long enough: it has been seen (a rewatch of it may be going on)
		p.Log.Warn("marking the title seen", "title", titleID, "error", err)
	}
	if err := p.Reload(ctx); err != nil {
		p.Log.Warn("reload after play", "error", err)
	}
}
