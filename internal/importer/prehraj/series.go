package prehraj

import (
	"fmt"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"
	"videosat/internal/importer/titles"
)

// Want is the request for one title: what to look for on prehraj.to and how to describe the result.
type Want struct {
	Name       string   `json:"name" yaml:"name,omitempty"`             // the name to search for
	Title      string   `json:"title,omitempty" yaml:"title,omitempty"` // the displayed name in the catalog (default: Name)
	Kind       string   `json:"kind" yaml:"kind,omitempty"`             // series | film
	Aka        []string `json:"aka,omitempty" yaml:"aka,omitempty"`     // other names to search for
	Exclude    []string `json:"exclude,omitempty" yaml:"exclude,omitempty"`
	Tags       []string `json:"tags,omitempty" yaml:"tags,omitempty"`
	Collection string   `json:"collection,omitempty" yaml:"collection,omitempty"` // the group the title belongs to in the catalog
	Lang       string   `json:"lang,omitempty" yaml:"lang,omitempty"`             // audio language (ISO 639-1), default cs, "-" for none
	Desc       string   `json:"desc,omitempty" yaml:"desc,omitempty"`
	Year       int      `json:"year,omitempty" yaml:"year,omitempty"`
	Age        int      `json:"age,omitempty" yaml:"age,omitempty"`
	Dub        bool     `json:"dub,omitempty" yaml:"dub,omitempty"`                   // prefer and mark as dubbed
	Eps        string   `json:"eps,omitempty" yaml:"eps,omitempty"`                   // series: the episode counts of the seasons ("26,26") or "auto" (default)
	MinMin     int      `json:"min_min,omitempty" yaml:"min_min,omitempty"`           // film: the shortest recording in minutes (default 40); series: the shortest episode (default none)
	TMDB       int      `json:"tmdb,omitempty" yaml:"tmdb,omitempty"`                 // the id on themoviedb.org (with Kind it says which film or series is meant)
	Link       string   `json:"link,omitempty" yaml:"link,omitempty"`                 // the page the entry was made from (TMDB or ČSFD), so the source of every title is known
	CSFD       int      `json:"csfd_percent,omitempty" yaml:"csfd_percent,omitempty"` // the rating on ČSFD when the entry was made, percent
	EpMin      int      `json:"ep_min,omitempty" yaml:"ep_min,omitempty"`             // series: the usual length of an episode in minutes (from ČSFD or TMDB); recordings far from it are not episodes
	EpLen      int      `json:"ep_len,omitempty" yaml:"ep_len,omitempty"`             // series: the length of an episode a database gives, minutes; only to choose among the copies of an episode (a cut one goes last), never to leave one out
	Expect     []int    `json:"expect,omitempty" yaml:"expect,omitempty"`             // series: how many episodes the seasons have, as a database says (only a yardstick, see Eps for what is searched)
	// Accepted is what the owner marked as "ignore" in the review: episode codes ("1x08") that are missing or oddly numbered and
	// "unnumbered" (the episodes have no numbers in their names). It is not reported again. It is kept apart from the entry (see accepted.go).
	Accepted []string `json:"accepted,omitempty" yaml:"accepted,omitempty"`
	// Recording is the prehraj.to page of the recording to take (a film): the search is skipped. For what the site's search does not list.
	Recording string `json:"recording,omitempty" yaml:"recording,omitempty"`
	// Reject are the recordings (pages on prehraj.to) the owner refused for this title: they are never chosen.
	Reject []string `json:"reject,omitempty" yaml:"reject,omitempty"`
	// Picks are the recordings the owner chose for episodes of a series ("1x05" -> page): each is the only copy of its episode, whatever
	// its name or length (a compilation of several short episodes can be one episode of the catalog).
	Picks map[string]string `json:"picks,omitempty" yaml:"picks,omitempty"`
	// RunMin is the length of a film in minutes as a database gives it (ČSFD, TMDB): a recording much longer is another film or a
	// version with more in it, not this one. 0 = unknown.
	RunMin int `json:"run_min,omitempty" yaml:"run_min,omitempty"`
	// EpNames are the names of the episodes a database (ČSFD, TMDB) knows, by season and number. Set by the importer for one search, never
	// stored: an episode that the numbers did not find is looked up by its name, which works whatever the recordings are numbered like.
	EpNames map[Episode]string `json:"-" yaml:"-"`
	// Progress, when set, is told how the search of a series goes (the episode being looked up, how many were found; total 0 = not known).
	Progress func(detail string, done, total int) `json:"-" yaml:"-"`
	// EpNamesFn gives EpNames when they are needed (only a series with a gap asks, so ČSFD is not read for nothing).
	EpNamesFn func() map[Episode]string `json:"-" yaml:"-"`
}

// Found is the outcome of a search: the title for the catalog, the review report and the recordings whose images it needs
// (in the order of Meta.FilmIDs).
type Found struct {
	Title      titles.Title
	Report     string
	Recordings []Result
	// Candidates are recordings the owner may want instead (a film: the chosen one and the next best; a series: the recordings of
	// another length than an episode), shown in the review.
	Candidates []Candidate
}

// Candidate is a recording offered to the owner in the review.
type Candidate struct {
	URL    string  `json:"url"`
	Title  string  `json:"title"`
	Dur    int     `json:"duration_sec,omitempty"`
	MB     float64 `json:"size_mb,omitempty"`
	Why    string  `json:"why"` // chosen | alternative | other_length | other_season | other_year | too_short | too_long
	Chosen bool    `json:"chosen,omitempty"`
}

func candidate(r Result, why string) Candidate {
	return Candidate{URL: r.URL, Title: r.Title, Dur: r.Dur, MB: r.MB, Why: why, Chosen: why == "chosen"}
}

// maxCandidates is how many candidates a search offers.
const maxCandidates = 8

// NotFoundError is a search that found nothing it could take; Candidates are what came close (a film of another length, the recordings
// of a series that are not episodes), for the owner to pick from.
type NotFoundError struct {
	Msg        string
	Candidates []Candidate
}

func (e *NotFoundError) Error() string { return e.Msg }

// rejected tells whether the owner refused the recording for this title.
func (c *Want) rejected(r Result) bool { return slices.Contains(c.Reject, r.URL) }

func (w Want) build(typ string) outTitle {
	display := w.Title
	if display == "" {
		display = w.Name
	}
	lang := w.Lang
	switch lang {
	case "":
		lang = "cs"
	case "-": // the language is deliberately left empty (e.g. a series without dialogue)
		lang = ""
	}
	t := outTitle{Type: typ, Name: display, Description: w.Desc, Year: intPtr(w.Year), AgeMin: intPtr(w.Age),
		AudioLang: lang, IsDubbed: w.Dub, Tags: w.Tags, Collection: w.Collection}
	if strings.Contains(strings.ToLower(w.Link), "csfd.cz/") { // the catalog links the title to its page on ČSFD
		t.CsfdURL, t.CsfdPercent = w.Link, intPtr(w.CSFD)
	}
	return t
}

// ExpectedCounts says how many episodes the seasons of a series are expected to have: the counts given in Eps, or what a
// database said (Expect); nil when nothing is known.
func (w Want) ExpectedCounts() []int {
	if w.Eps != "" {
		if counts, auto, err := parseEps(w.Eps); err == nil && !auto && len(counts) > 0 {
			return counts
		}
	}
	return w.Expect
}

// parseEps converts "26,26" to the episode counts of the seasons; "auto" means find out the count by searching (auto = true).
func parseEps(s string) (counts []int, auto bool, err error) {
	if s == "" {
		return nil, false, nil
	}
	if strings.EqualFold(strings.TrimSpace(s), "auto") {
		return nil, true, nil
	}
	for _, p := range strings.Split(s, ",") {
		n, err := strconv.Atoi(strings.TrimSpace(p))
		if err != nil || n < 1 {
			return nil, false, fmt.Errorf("-eps: %q is neither a positive number nor auto", p)
		}
		counts = append(counts, n)
	}
	return counts, false, nil
}

// filmSearchPages is how many result pages are read for a film (the film may not be on the first page of a popular name).
const filmSearchPages = 3

// maxSearchPages is how many result pages of the plain name search are read for a series.
const maxSearchPages = 8

// Series finds the recordings of a series and picks the best one for every episode.
func Series(c *Client, cf Want) (*Found, error) {
	eps := cf.Eps
	if eps == "" {
		eps = "auto"
	}
	expected, auto, err := parseEps(eps)
	if err != nil {
		return nil, err
	}
	names := searchNames(cf)
	c.debugf("series %q: searching for %q, episode counts %v (found out by searching: %v), usual length %d min", cf.Name, names, expected, auto, cf.EpMin)
	pool := map[string]Result{}   // link -> recording
	odd := map[string]Result{}    // recordings of the series whose length is not the one of an episode (compilations?): shown, not used
	oddWhy := map[string]string{} // why a recording of odd is not used, when it is not its length
	var pickedURLs []string
	for _, u := range cf.Picks {
		pickedURLs = append(pickedURLs, u)
	}
	var consider func(rs []Result)
	collect := func(q string, pages int) error {
		rs, err := c.SearchPagesWhile(q, pages, func(r Result) bool { return cf.accepts(r.Title, names) })
		if err != nil {
			return nil // a failed query only means fewer candidates
		}
		consider(rs)
		return nil
	}
	consider = func(rs []Result) {
		for _, r := range rs {
			if cf.rejected(r) || slices.Contains(pickedURLs, r.URL) {
				continue // refused by the owner, or chosen for an episode below
			}
			if _, ok := pool[r.URL]; ok {
				continue
			}
			if cf.MinMin > 0 && r.Dur < cf.MinMin*60 {
				continue
			}
			if why := cf.yearProblem(r); why != "" {
				c.debugf("  left out %q: %s", r.Title, why)
				continue
			}
			if !cf.plausibleEpisode(r) { // the length is not the one of an episode: maybe a compilation, the owner decides
				if cf.accepts(r.Title, names) && !reBad.MatchString(r.Title) && !slices.Contains(cf.Accepted, r.URL) {
					if _, ok := odd[r.URL]; !ok {
						c.debugf("  another length %q (%s): offered, not used", r.Title, fmtDur(r.Dur))
					}
					odd[r.URL] = r
					if cf.yearLate(r) { // a year long after the series: most likely a remake, offered last and not in the note
						oddWhy[r.URL] = "other_year"
					}
				}
				continue
			}
			if cf.accepts(r.Title, names) {
				pool[r.URL] = r
				if ep, ok := parseEpisodeIn(names, r.Title); ok {
					c.debugf("  taken %q (%s) as %dx%02d", r.Title, fmtDur(r.Dur), ep.Season, ep.Number)
				} else {
					c.debugf("  taken %q (%s), no episode number in it", r.Title, fmtDur(r.Dur))
				}
			}
		}
	}
	// web looks a query up in the web search instead of the search of the site, when the site would make us wait for its budget
	// (the pages the web search finds are read outside the budget); false when it did not (no web search, or no need to wait)
	webMisses := 0 // web searches for episodes in a row that found nothing
	web := func(q string) bool {
		if c.Web == nil || c.searchWait() < webWhenWait || c.searchCached(q) {
			return false // no web search, no wait, or the site's answer is in the cache already (free and at once)
		}
		if webMisses >= webGiveUp {
			return false // it found nothing for the last episodes: the web does not know this series, the credits are spared
		}
		c.debugf("%q: the web search instead of waiting %v for the budget of the site", q, c.searchWait().Round(time.Second))
		consider(c.webCandidates(q, 4))
		return true
	}
	for _, n := range names {
		if !queryable(n) {
			c.debugf("series %q: %q is not searched for (not in the Latin script, the site has hardly anything named so)", cf.Name, n)
			continue
		}
		if cf.Year > 0 { // the year first (it finds the recordings of a name that other titles have too), then always the plain name:
			// the recordings of episodes often have no year, and one release with it says nothing of the others ("Krysáci 2008" found
			// five, while most episodes are "Krysáci 05. díl …")
			_ = collect(n+" "+strconv.Itoa(cf.Year), maxSearchPages)
		}
		_ = collect(n, maxSearchPages) // a series has many recordings, the site lists only a few per page
	}
	// the name the episodes are looked up by: the one most recordings of the series are named with
	qn := primaryName(pool, names)
	c.debugf("series %q: the episodes are looked up as %q", cf.Name, qn)
	if c.Web != nil { // one web search for the whole series: the recordings the search of the site does not list (or lists late)
		consider(c.webCandidates(qn, 8))
	}
	collect1 := func(q string) error { return collect(q, 1) }
	// the suggestions of the search box (free) tell which episodes the site has: suggestKnows is whether they know the series at all
	suggestKnows := false
	if c.SuggestOn {
		if names0, err := c.Suggest(qn); err == nil {
			for _, n := range names0 {
				suggestKnows = suggestKnows || matchesName(qn, n)
			}
		}
		c.debugf("series %q: the suggestions know it: %v", cf.Name, suggestKnows)
	}
	// learnVariant takes a spelling of the name the suggestions have ("pipi dlouha puncocha 11" for "Pipi dlouhá punčoška"): the
	// recordings named so are then taken as well. Only a name that differs a letter or two in a long word counts.
	learnVariant := func(suggestion string) {
		n := len(words(qn))
		w := words(suggestion)
		if len(w) < n {
			return
		}
		variant := strings.Join(w[:n], " ")
		if matchesName(qn, variant) || !matchesNameApprox(qn, variant) {
			return
		}
		for _, have := range names {
			if wordsOf(have) == variant {
				return
			}
		}
		names = append(names, variant)
		c.debugf("series %q: the suggestions spell it %q, recordings named so are taken too", cf.Name, variant)
	}
	// suggested looks the episode up in the suggestions. They hold the names of recordings and also what people searched for, so they
	// are trusted one way only: phrase is the name of a recording of the episode (longer than a query of it), to search for exactly
	// that; known says the suggestions mention the episode at all. An episode they do not mention is still searched for (with the
	// usual query), only the fallback query forms are left out for it.
	suggested := func(ep Episode) (phrase string, known bool) {
		if !suggestKnows {
			return "", true
		}
		for _, q := range []string{fmt.Sprintf("%s s%02de%02d", qn, ep.Season, ep.Number), fmt.Sprintf("%s %d", qn, ep.Number)} {
			list, err := c.Suggest(q)
			if err != nil {
				return "", true // without the suggestions everything is tried, as before
			}
			for _, n := range list {
				learnVariant(n)
				if got, ok := parseEpisodeIn(names, n); ok && got == ep && cf.accepts(n, names) {
					if len(words(n)) > len(words(q)) {
						return n, true
					}
					known = true
				}
			}
		}
		return "", known
	}
	// ask looks an episode up: in the web search first when the site would make us wait, on the site when that did not find it
	ask := func(q string, ep Episode) {
		if copies(pool, names, ep) == 0 && web(q) { // the web search only for an episode that has no copy at all
			if copies(pool, names, ep) > 0 {
				webMisses = 0
				return
			}
			if webMisses++; webMisses == webGiveUp {
				c.debugf("series %q: the web search found nothing %d times in a row, not used for the other episodes", cf.Name, webGiveUp)
			}
		}
		_ = collect1(q)
	}
	expectedTotal := 0
	for _, n := range expected {
		expectedTotal += n
	}
	foundSoFar := func() int { // the episodes the pool has (a rough count for the progress)
		seen := map[Episode]bool{}
		for _, r := range pool {
			if ep, ok := parseEpisodeIn(names, r.Title); ok {
				seen[ep] = true
			}
		}
		return len(seen)
	}
	tell := func(ep Episode) {
		if cf.Progress != nil {
			cf.Progress(fmt.Sprintf("looking up %dx%02d", ep.Season, ep.Number), foundSoFar(), expectedTotal)
		}
	}
	// look up the missing episodes one by one; with -eps auto it stops after three consecutive misses
	const maxSeasons, maxEpisodes = 12, 300
	// some series have named episodes without any number ("Series - Episode name - CZ dabing"): then there is nothing to look up
	namedMode := !anyNumbered(pool, names) && len(namedEpisodes(pool, names, cf.Name)) >= 3
	// a whole season with one query: the search of the site takes "pingu s02" for the start of "Pingu S02E16" and lists the season
	// (24 of 26 episodes of one release on the first page, measured), where the episodes one by one would cost a query each
	if !namedMode && usesSxE(pool) {
		seasons := len(expected)
		if seasons == 0 {
			seasons = len(cf.Expect)
		}
		for si := 0; si < maxSeasons && (seasons == 0 || si < seasons); si++ {
			count := 0
			if si < len(expected) {
				count = expected[si]
			} else if si < len(cf.Expect) {
				count = cf.Expect[si]
			}
			missing := 0
			for e := 1; e <= count; e++ {
				if !have(pool, names, Episode{si + 1, e}) {
					missing++
				}
			}
			if count > 0 && missing < 2 {
				continue // (nearly) all there: the episodes one by one are cheaper
			}
			before := lastInPool(pool, names, si+1)
			tell(Episode{si + 1, 1})
			_ = collect(fmt.Sprintf("%s s%02d", qn, si+1), maxSearchPages)
			c.debugf("season %d: the query of the whole season, %d of %d episodes missing before it", si+1, missing, count)
			if seasons == 0 && before == 0 && lastInPool(pool, names, si+1) == 0 {
				break // the count of seasons is not known and the site has none of this one: the end
			}
		}
	}
	nStyle := dominantStyle(pool) == "n" // the main release numbers the episodes alone ("Krysáci 05. díl"): asked so
	for si := 0; si < maxSeasons && !namedMode; si++ {
		count := 0
		if si < len(expected) {
			count = expected[si]
		} else if !auto {
			break
		}
		// the yardstick: the counts given, or what a database says (Expect); without either the search finds out where it ends
		limit := count
		if limit == 0 && len(cf.Expect) > 0 {
			if si >= len(cf.Expect) {
				c.debugf("season %d: a database knows %d seasons, the recordings of more are another series", si+1, len(cf.Expect))
				break
			}
			limit = cf.Expect[si]
		}
		misses, found, fbMisses := 0, 0, 0
		for e := 1; e <= maxEpisodes && (limit == 0 || e <= limit); e++ {
			ep := Episode{si + 1, e}
			tell(ep)
			// an episode is queried when it is missing; with a given episode count also while it has a single copy (a choice of the
			// dubbing and the quality), not when the search found it in more copies already: every query costs the budget of the search
			n := copies(pool, names, ep)
			if n > 0 && !(!auto && count > 0 && n < 2) {
				c.debugf("%dx%02d: %d copies found already, not searched", ep.Season, ep.Number, n)
			}
			if n == 0 || (!auto && count > 0 && n < 2) {
				phrase, known := suggested(ep)
				if n > 0 {
					// the name of one recording finds that one: for an episode that has a copy, the usual query brings more to choose from
					phrase = ""
				}
				c.debugf("%dx%02d: %d copies so far; suggested name %q, mentioned in the suggestions: %v", ep.Season, ep.Number, n, phrase, known)
				if phrase != "" { // the suggestions know a recording of it: search for its name
					ask(phrase, ep)
				}
				if nStyle && si == 0 && (phrase == "" || !have(pool, names, ep)) {
					ask(fmt.Sprintf("%s %d", qn, e), ep)
				}
				if (phrase == "" || !have(pool, names, ep)) && !(nStyle && have(pool, names, ep)) {
					ask(fmt.Sprintf("%s S%02dE%02d", qn, si+1, e), ep)
					// fallback query forms only when the SxExx marker is not used in the recordings at all (saves queries), not
					// when the suggestions do not know the episode, and not any more after they found nothing a few times in a row
					if !have(pool, names, ep) && si == 0 && !usesSxE(pool) {
						switch {
						case !known:
							c.debugf("%dx%02d: the other forms of the query left out (the suggestions do not mention it)", ep.Season, ep.Number)
						case fbMisses >= 3:
							c.debugf("%dx%02d: the other forms of the query left out (they found nothing three times in a row)", ep.Season, ep.Number)
						}
					}
					if known && !have(pool, names, ep) && si == 0 && !usesSxE(pool) && fbMisses < 3 {
						ask(fmt.Sprintf("%s %d. díl", qn, e), ep)
						if !have(pool, names, ep) {
							ask(fmt.Sprintf("%s %d", qn, e), ep)
						}
						if have(pool, names, ep) {
							fbMisses = 0
						} else {
							fbMisses++
						}
					}
				}
			}
			if have(pool, names, ep) {
				found, misses = found+1, 0
			} else if misses++; limit == 0 && misses >= 3 && e > lastInPool(pool, names, si+1) {
				c.debugf("season %d: stopped at episode %d after 3 misses in a row past the last one the site has (the count of episodes is not known)", si+1, e)
				break
			} else if limit > 0 && misses >= 5 && e > lastInPool(pool, names, si+1) {
				// a database knows more episodes, but none past this one is on the site: the rest would be queried for nothing
				c.debugf("season %d: stopped at episode %d of %d after 5 misses past %dx%02d, the last one the site has", si+1, e, limit, si+1, lastInPool(pool, names, si+1))
				break
			}
		}
		if limit == 0 && found == 0 {
			c.debugf("season %d: nothing found, the end of the series", si+1)
			break // a season without a single episode: the end
		}
	}
	if auto {
		expected = nil // the real count is derived from the found episodes
	}

	groups := map[Episode][]Result{}
	var unparsed []Result
	for _, r := range pool {
		if reNotEpisode.MatchString(r.Title) {
			unparsed = append(unparsed, r) // a whole series or a feature film
		} else if ep, ok := parseEpisodeIn(names, r.Title); ok && ep.Number >= 1 && !reBad.MatchString(r.Title) { // E00 is a special, the catalog numbers from 1
			if !auto && !withinExpected(expected, ep) {
				unparsed = append(unparsed, r) // most likely another series with a similar name ("Bob a Bobek na cestách")
				continue
			}
			groups[ep] = append(groups[ep], r)
		} else {
			unparsed = append(unparsed, r)
		}
	}
	custom := map[Episode]string{} // names of episodes recognized by name
	if namedMode {
		named := namedEpisodes(pool, names, cf.Name)
		var ks []string
		for k := range named {
			ks = append(ks, k)
		}
		sort.Strings(ks)
		for i, k := range ks {
			ep := Episode{1, i + 1}
			groups[ep], custom[ep] = named[k].Copies, named[k].Name
		}
	}
	var releaseNotes []string
	if !namedMode && (len(cf.EpNames) > 0 || cf.EpNamesFn != nil) {
		if cf.EpNames == nil {
			cf.EpNames = cf.EpNamesFn() // asked once: the names tell the numbering of the releases and find what the numbers did not
		}
		releaseNotes = remapByNames(c, cf, names, groups)
		preferNamed(c, cf, names, groups, pool)
		findMissingByName(c, cf, names, groups)
	}

	if len(cf.Expect) > 0 { // a season a database does not know is of another series of the name: offered, not used
		for ep, rs := range groups {
			if ep.Season > len(cf.Expect) {
				for _, r := range rs {
					odd[r.URL], oddWhy[r.URL] = r, "other_season"
				}
				delete(groups, ep)
				c.debugf("%dx%02d: a database knows %d seasons, its %d recordings are offered, not used", ep.Season, ep.Number, len(cf.Expect), len(rs))
			}
		}
	}
	var pickNotes []string
	for code, u := range cf.Picks { // the owner's choice wins over anything the search found for the episode
		ep, ok := parseCode(code)
		if !ok {
			pickNotes = append(pickNotes, fmt.Sprintf("vybraná nahrávka pro %q: není to kód dílu", code))
			continue
		}
		r, err := c.RecordingFromPage(u)
		if err != nil {
			pickNotes = append(pickNotes, fmt.Sprintf("vybraná nahrávka pro %s (%s): %v", code, u, err))
			continue
		}
		groups[ep] = []Result{r}
		c.debugf("%s: the owner's choice %q", code, r.Title)
	}
	// a season whose own episodes were found only in part, and of which the site has the video of the whole season: that one video
	// stands for the season (named so), as the episodes alone would leave holes
	compiled := map[int]bool{}
	totals := map[int]int{} // of the seasons in compiled: how many episodes they have
	var compileNotes []string
	if counts := cf.ExpectedCounts(); len(counts) > 0 && cf.EpMin > 0 {
		for s := 1; s <= len(counts); s++ {
			total := counts[s-1]
			if total < 2 {
				continue
			}
			found := 0
			for ep := range groups {
				if ep.Season == s {
					found++
				}
			}
			if found*100 >= total*seasonVideoBelow {
				continue // the episodes are (nearly) all there
			}
			var cand []Result
			for u, r := range odd {
				if oddWhy[u] != "" {
					continue
				}
				if ep, ok := parseEpisodeIn(names, r.Title); ok && ep.Season == s && fitsSeasonVideo(r.Dur, total, cf.EpMin) {
					cand = append(cand, r)
				}
			}
			if len(cand) == 0 {
				continue
			}
			best := rank(cand, cf.Dub, czechWanted(cf), 0)[0]
			for ep := range groups {
				if ep.Season == s {
					delete(groups, ep)
				}
			}
			first := Episode{s, 1}
			groups[first] = []Result{best}
			custom[first] = fmt.Sprintf("%d. řada (celá, %d dílů)", s, total)
			compiled[s] = true
			totals[s] = total
			delete(odd, best.URL)
			compileNotes = append(compileNotes, fmt.Sprintf("season %d: %d of %d episodes found, replaced by one video of the whole season", s, found, total))
			c.debugf("season %d: %d of %d episodes found; the video of the whole season %q (%s) stands for it", s, found, total, best.Title, fmtDur(best.Dur))
		}
	}
	var keys []Episode
	for k := range groups {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool {
		if keys[i].Season != keys[j].Season {
			return keys[i].Season < keys[j].Season
		}
		return keys[i].Number < keys[j].Number
	})

	t := cf.build("series")
	t.Meta = &outMeta{Confidence: "high", Review: append(append(pickNotes, compileNotes...), releaseNotes...)}
	if len(totals) > 0 {
		t.Meta.SeasonTotals = totals
	}
	if namedMode && !slices.Contains(cf.Accepted, AcceptedUnnumbered) {
		t.Meta.Review = append(t.Meta.Review, UnnumberedReview)
	}
	var chosen []Result
	var lowCodes []string
	var report strings.Builder
	fmt.Fprintf(&report, "# %s: recordings chosen from prehraj.to\n\nThe choice is a heuristic (dubbing, quality, size, duration equal to the other copies). Review it.\n\n", cf.Name)
	seasons := map[int]*outSeason{}
	main := mainReleases(groups, cf, compiled)
	for season, key := range main {
		c.debugf("season %d: the main release is %q, the others only fill its gaps", season, key)
	}
	for _, k := range keys {
		ranked := rankWithin(groups[k], main[k.Season], cf, episodeSec(cf, compiled[k.Season]))
		best := ranked[0]
		c.debugf("%dx%02d: chose %q (%s, %.0f MB) of %d copies", k.Season, k.Number, best.Title, fmtDur(best.Dur), best.MB, len(ranked))
		s := seasons[k.Season]
		if s == nil {
			s = &outSeason{Number: k.Season}
			seasons[k.Season] = s
			t.Seasons = append(t.Seasons, outSeason{})
		}
		name := episodeName(names, best.Title, k)
		if cn, ok := custom[k]; ok {
			name = cn
		}
		for _, r := range ranked { // the chosen recording may not carry the episode name; take it from the best copy that has it
			if hasRealName(name, k) {
				break
			}
			name = episodeName(names, r.Title, k)
		}
		s.Episodes = append(s.Episodes, outEpisode{Number: k.Number, Name: name, URL: best.URL, RuntimeMin: minutes(best.Dur), Compilation: compiled[k.Season] && k.Number == 1})
		t.Meta.FilmIDs = append(t.Meta.FilmIDs, best.ID)
		if t.Meta.PosterID == 0 {
			t.Meta.PosterID = best.ID
		}
		chosen = append(chosen, best)
		if lowRes(best) {
			lowCodes = append(lowCodes, fmt.Sprintf("%dx%02d", k.Season, k.Number))
		}
		fmt.Fprintf(&report, "## %dx%02d %s\n", k.Season, k.Number, name)
		for i, r := range ranked {
			mark := "  "
			if i == 0 {
				mark = "✓ "
			}
			fmt.Fprintf(&report, "- %s%s  (%s, %.0f MB)  %s  %s\n", mark, r.Title, fmtDur(r.Dur), r.MB, flag2(reDub.MatchString(r.Title), "dubbed?"), r.URL)
		}
		report.WriteString("\n")
	}
	if len(lowCodes) > 0 { // not a reason for a review: the catalog shows the resolution of every episode
		c.debugf("series %q: chosen recordings with a small picture: %s", cf.Name, strings.Join(lowCodes, ", "))
	}
	genericNames(seasons)
	// build seasons in the right order (map -> slice)
	t.Seasons = nil
	var sn []int
	for n := range seasons {
		sn = append(sn, n)
	}
	sort.Ints(sn)
	for _, n := range sn {
		t.Seasons = append(t.Seasons, *seasons[n])
	}

	if auto {
		expected = countsFromGroups(groups)
	}
	missing := withoutAccepted(missingEpisodes(expected, groups), cf.Accepted)
	missing = withoutSeasons(missing, compiled) // a season of one video has no holes
	if len(missing) > 0 {
		t.Meta.Confidence = "low"
		t.Meta.Review = append(t.Meta.Review, "chybí díly: "+strings.Join(missing, ", "))
		fmt.Fprintf(&report, "## Missing episodes\n%s\n\n", strings.Join(missing, ", "))
	}
	ownOdd := map[string]Result{} // the recordings of another length that may be of this series (not of a remake or of a season it has not)
	for u, r := range odd {
		if oddWhy[u] == "" {
			ownOdd[u] = r
		}
	}
	if len(ownOdd) > 0 {
		t.Meta.Review = append(t.Meta.Review, oddNote(ownOdd))
	}
	if len(odd) > 0 {
		fmt.Fprintf(&report, "## Recordings of another length than an episode (compilations?, not used)\n")
		for _, r := range sortedResults(odd) {
			fmt.Fprintf(&report, "- %s  (%s)  %s\n", r.Title, fmtDur(r.Dur), r.URL)
		}
	}
	if len(unparsed) > 0 {
		fmt.Fprintf(&report, "## Recordings without a recognized episode (not used)\n")
		for _, r := range unparsed {
			fmt.Fprintf(&report, "- %s  (%s)  %s\n", r.Title, fmtDur(r.Dur), r.URL)
		}
	}
	var cands []Candidate
	oddList := sortedResults(odd)
	sort.SliceStable(oddList, func(i, j int) bool { return oddWhy[oddList[i].URL] == "" && oddWhy[oddList[j].URL] != "" }) // those of this series first
	for _, r := range oddList {
		if len(cands) == maxCandidates {
			break
		}
		why := oddWhy[r.URL]
		if why == "" {
			why = "other_length"
		}
		cands = append(cands, candidate(r, why))
	}
	if len(keys) == 0 {
		return nil, &NotFoundError{Msg: fmt.Sprintf("no episode of the series %q found", cf.Name), Candidates: cands}
	}
	if auto && len(keys) < 2 { // a single hit is most likely something else that only mentions the name ("Zdraví na talíři: Rumcajs")
		return nil, fmt.Errorf("only one episode of the series %q found (%s), probably not the series; give -eps to take it anyway", cf.Name, chosenTitle(groups, keys[0]))
	}
	return &Found{Title: t, Report: report.String(), Recordings: chosen, Candidates: cands}, nil
}

// parseCode reads an episode code ("1x05", "S01E05").
func parseCode(code string) (Episode, bool) {
	m := reCodeAny.FindStringSubmatch(strings.ToLower(strings.TrimSpace(code)))
	if m == nil {
		return Episode{}, false
	}
	se, _ := strconv.Atoi(m[1] + m[3])
	ep, _ := strconv.Atoi(m[2] + m[4])
	if se < 1 || ep < 1 {
		return Episode{}, false
	}
	return Episode{se, ep}, true
}

var reCodeAny = regexp.MustCompile(`^(?:(\d{1,2})x(\d{1,3})|s(\d{1,2})e(\d{1,3}))$`)

// withinExpected tells whether an episode fits the given episode counts of the seasons (expected[0] is season 1). Without counts
// everything fits. Season 1 is only checked for existing at all, because recordings are often numbered through the whole series
// there (S01E39 of three seasons of 13); the other seasons have their own numbering, so a higher number is not theirs.
func withinExpected(expected []int, ep Episode) bool {
	if len(expected) == 0 {
		return true
	}
	if ep.Season < 1 || ep.Season > len(expected) {
		return false
	}
	return ep.Season == 1 || expected[ep.Season-1] == 0 || ep.Number <= expected[ep.Season-1]
}

// czechWanted says whether the audio of the title should be Czech (the default; "-" means no language, another code another language).
func czechWanted(cf Want) bool { return cf.Lang == "" || cf.Lang == "cs" }

// filmWebQueries are what the web search is asked for a film: the name with the year, then the name.
func filmWebQueries(cf Want) []string {
	var qs []string
	if cf.Year > 0 {
		qs = append(qs, fmt.Sprintf("%s %d", cf.Name, cf.Year))
	}
	return append(qs, cf.Name) // the web search is limited to prehraj.to (see Client.Web), the site needs no word in the query
}

// maxNameLookups bounds how many missing episodes of one series are looked up by name in one search (each costs a request).
const maxNameLookups = 12

// findMissingByName looks up the episodes a database knows (cf.EpNames) and the numbers did not find: by the name of the episode on
// the site's search and, when there is a web search, on the pages it finds. A recording counts when its name has the whole
// name of the episode and the series. This is what finds "Boty pro Kvapníka – YouTube" or "Jsou v nesnázích" when the numbering is odd.
func findMissingByName(c *Client, cf Want, names []string, groups map[Episode][]Result) {
	var miss []Episode
	if cf.EpNames == nil && cf.EpNamesFn != nil {
		cf.EpNames = cf.EpNamesFn()
	}
	var have []string // the names of the recordings the episodes have: an episode whose name one of them has is there (numbered otherwise)
	for _, rs := range groups {
		for _, r := range rs {
			have = append(have, " "+wordsOf(r.Title)+" ")
		}
	}
	inHave := func(name string) bool {
		w := " " + wordsOf(name) + " "
		for _, h := range have {
			if strings.Contains(h, w) {
				return true
			}
		}
		return false
	}
	for ep, n := range cf.EpNames {
		if _, ok := groups[ep]; !ok && wordsOf(n) != "" && !inHave(n) {
			miss = append(miss, ep)
		}
	}
	sort.Slice(miss, func(i, j int) bool {
		if miss[i].Season != miss[j].Season {
			return miss[i].Season < miss[j].Season
		}
		return miss[i].Number < miss[j].Number
	})
	if len(miss) > maxNameLookups {
		miss = miss[:maxNameLookups]
	}
	used := map[string]bool{} // a recording one episode has is not another one (the 14th of a season numbered through is the 2x01 of a database)
	for _, rs := range groups {
		for _, r := range rs {
			used[r.URL] = true
		}
	}
	for _, ep := range miss {
		name := cf.EpNames[ep]
		var got []Result
		if rs, err := c.SearchPages(names[0]+" "+name, 1); err == nil {
			got = byEpisodeName(cf, names, name, rs)
		}
		if len(got) == 0 && c.Web != nil {
			got = byEpisodeName(cf, names, name, c.webCandidates(names[0]+" "+name, 4))
		}
		got = slices.DeleteFunc(got, func(r Result) bool { return used[r.URL] })
		if len(got) > 0 {
			groups[ep] = got
			for _, r := range got {
				used[r.URL] = true
			}
		}
	}
}

// byEpisodeName keeps the recordings of the series whose name has all the words of the episode name in a row.
func byEpisodeName(cf Want, names []string, episode string, rs []Result) []Result {
	want := " " + wordsOf(episode) + " "
	var out []Result
	for _, r := range rs {
		if !strings.Contains(" "+wordsOf(r.Title)+" ", want) {
			continue
		}
		if cf.accepts(r.Title, names) && !reBad.MatchString(r.Title) && !reNotEpisode.MatchString(r.Title) && cf.plausibleEpisode(r) {
			out = append(out, r)
		}
	}
	return out
}

// minSharedName is how many episodes of a series may share a name before it is taken for a leftover of the file names
// (the uploader, the language, the series itself) and not for an episode name.
const minSharedName = 3

// genericNames gives the episodes that share a name with at least minSharedName others back the name "Díl N".
func genericNames(seasons map[int]*outSeason) {
	count := map[string]int{}
	for _, s := range seasons {
		for _, e := range s.Episodes {
			count[fold(e.Name)]++
		}
	}
	for _, s := range seasons {
		for i, e := range s.Episodes {
			if count[fold(e.Name)] >= minSharedName && !strings.HasPrefix(e.Name, "Díl ") {
				s.Episodes[i].Name = fmt.Sprintf("Díl %d", e.Number)
			}
		}
	}
}

func chosenTitle(groups map[Episode][]Result, k Episode) string {
	if rs := groups[k]; len(rs) > 0 {
		return rs[0].Title
	}
	return ""
}

func flag2(ok bool, s string) string {
	if ok {
		return s
	}
	return ""
}

// seasonVideoBelow: the video of a whole season stands for a season when fewer than this percentage of its episodes were found.
const seasonVideoBelow = 80

// fitsSeasonVideo says whether a recording of this length (seconds) can be the whole season of this many episodes of the usual length
// (minutes): from 0.6 to 1.5 times the sum.
func fitsSeasonVideo(dur, episodes, epMin int) bool {
	sum := float64(episodes * epMin * 60)
	return float64(dur) >= 0.6*sum && float64(dur) <= 1.5*sum
}

// withoutSeasons drops the codes ("2x05") of the given seasons from the list.
func withoutSeasons(codes []string, seasons map[int]bool) []string {
	var out []string
	for _, c := range codes {
		if se, _, ok := strings.Cut(c, "x"); ok {
			if n, err := strconv.Atoi(se); err == nil && seasons[n] {
				continue
			}
		}
		out = append(out, c)
	}
	return out
}

// webGiveUp is how many web searches for episodes in a row may find nothing before the web search is left out for the rest of the series.
const webGiveUp = 5

// webWhenWait: when the next search of the site would wait at least this long for the budget, a query of an episode goes to the web
// search instead (it costs credits of Firecrawl, not time).
const webWhenWait = 10 * time.Second

// copies is how many recordings of the episode the pool has.
func copies(pool map[string]Result, names []string, e Episode) int {
	n := 0
	for _, r := range pool {
		if ep, ok := parseEpisodeIn(names, r.Title); ok && ep == e && !reBad.MatchString(r.Title) {
			n++
		}
	}
	return n
}

// lastInPool is the highest number of an episode of the season the pool has (0 for none).
func lastInPool(pool map[string]Result, names []string, season int) int {
	last := 0
	for _, r := range pool {
		if ep, ok := parseEpisodeIn(names, r.Title); ok && ep.Season == season && !reBad.MatchString(r.Title) {
			last = max(last, ep.Number)
		}
	}
	return last
}

func have(pool map[string]Result, names []string, e Episode) bool {
	for _, r := range pool {
		if ep, ok := parseEpisodeIn(names, r.Title); ok && ep == e && !reBad.MatchString(r.Title) {
			return true
		}
	}
	return false
}

// UnnumberedReview is the note of an import whose episodes have no numbers in the names of the recordings (see namedEpisodes).
const UnnumberedReview = "díly nemají čísla v názvech, pořadí je podle abecedy; zkontroluj, že nechybí nebo nepřebývá díl"

// AcceptedUnnumbered is the marker in Want.Accepted for "the episodes have no numbers in their names, the order is alphabetical".
const AcceptedUnnumbered = "unnumbered"

// LowResNote starts the review note of the chosen recordings with a small picture (below 720 p, by the name or the size per minute).
// The recordings are used all the same: it is only that the owner knows and may look for a better copy later.
const LowResNote = "nízké rozlišení"

// AcceptedLowRes is the marker in Want.Accepted for "the low resolution is fine".
const AcceptedLowRes = "lowres"

// lowRes tells whether the picture of the recording is known to be smaller than 720 p.
func lowRes(r Result) bool {
	h := resolution(r)
	return h > 0 && h < 720
}

// withoutAccepted drops the episode codes the owner has accepted as missing.
func withoutAccepted(codes, accepted []string) []string {
	if len(accepted) == 0 {
		return codes
	}
	var out []string
	for _, c := range codes {
		if !slices.Contains(accepted, c) {
			out = append(out, c)
		}
	}
	return out
}

func missingEpisodes(expected []int, groups map[Episode][]Result) []string {
	var out []string
	for si, count := range expected {
		for e := 1; e <= count; e++ {
			if _, ok := groups[Episode{si + 1, e}]; !ok {
				out = append(out, fmt.Sprintf("%dx%02d", si+1, e))
			}
		}
	}
	return out
}

// Film finds the best recording of a film (by name match, dubbing, quality and duration).
func Film(c *Client, cf Want) (*Found, error) {
	minMin := cf.MinMin
	if minMin == 0 {
		minMin = 40
	}
	names := searchNames(cf)
	pool := map[string]Result{}
	var rej rejected
	if c.Debugf != nil {
		rej.log = c.debugf
	}
	var all []Result        // everything the searches returned, for the approximate pass
	if cf.Recording != "" { // the owner gave the page of the recording: nothing is searched
		r, err := c.RecordingFromPage(cf.Recording)
		if err != nil {
			return nil, fmt.Errorf("film %q: the recording %s: %w", cf.Name, cf.Recording, err)
		}
		pool[r.URL] = r
		names = nil
	}
	for _, n := range names { // (no names: the recording was given)
		if !queryable(n) {
			continue // not in the Latin script: the site has hardly anything named so
		}
		if cf.Year > 0 { // with the year first: it keeps other films of the same short name out; without it only when that finds nothing
			if rs, err := c.SearchPages(n+" "+strconv.Itoa(cf.Year), filmSearchPages); err == nil {
				before := len(pool)
				addMatching(&cf, pool, rs, names, minMin, &rej)
				all = append(all, rs...)
				if len(pool) > before {
					continue
				}
			}
		}
		rs, err := c.SearchPages(n, filmSearchPages)
		if err != nil {
			return nil, err
		}
		addMatching(&cf, pool, rs, names, minMin, &rej)
		all = append(all, rs...)
	}
	c.debugf("film %q: searched for %q, %s, %d suitable", cf.Name, names, rej, len(pool))
	approx := false
	if len(pool) == 0 { // nothing by name: accept a recording whose words are only spelled a little differently (Kiriku / Kirikou)
		for _, r := range all {
			if r.Dur >= minMin*60 && !cf.rejected(r) && !reBad.MatchString(r.Title) && !reEpisodeMark.MatchString(r.Title) && cf.acceptsApprox(r.Title, names) && cf.sameFilm(r.Title, names) {
				pool[r.URL], approx = r, true
				c.debugf("film %q: %q taken by an approximate name", cf.Name, r.Title)
			}
		}
	}
	if len(pool) == 0 && c.Web != nil { // the search of the site lists little ("Anděl Páně 2" is not on it): the web search finds the pages
		for _, q := range filmWebQueries(cf) {
			c.debugf("film %q: nothing on the site, the web search for %q", cf.Name, q)
			addMatching(&cf, pool, c.webCandidates(q, 4), names, minMin, &rej)
			if len(pool) > 0 {
				break
			}
		}
	}
	var list []Result
	for _, r := range pool {
		list = append(list, r)
	}
	if len(list) == 0 {
		var cands []Candidate
		for _, r := range rej.near {
			if len(cands) == maxCandidates {
				break
			}
			why := "too_short"
			if r.Dur >= minMin*60 {
				why = "too_long"
			}
			cands = append(cands, candidate(r, why))
		}
		return nil, &NotFoundError{Msg: fmt.Sprintf("film %q: nothing suitable found (%s; duration ≥ %d min; searched: %s)", cf.Name, rej, minMin, strings.Join(names, ", ")), Candidates: cands}
	}
	ranked := rank(list, cf.Dub, czechWanted(cf), cf.RunMin*60)
	best := ranked[0]
	for i, r := range ranked {
		c.debugf("film %q: %d. %q (%s, %.0f MB)", cf.Name, i+1, r.Title, fmtDur(r.Dur), r.MB)
	}
	t := cf.build("film")
	t.URL, t.RuntimeMin = best.URL, minutes(best.Dur)
	t.Meta = &outMeta{Confidence: "single", FilmIDs: []int{best.ID}, PosterID: best.ID}
	if approx {
		t.Meta.Review = append(t.Meta.Review, "nahrávka byla nalezena podle přibližného názvu, zkontroluj, že je to správný film")
	}
	if czechWanted(cf) && langTier(best.Title) == 2 {
		t.Meta.Review = append(t.Meta.Review, "vybraná nahrávka vypadá jako jiný jazyk (EN, SK nebo jen české titulky), zkontroluj jazyk")
	}
	if cf.Dub && !reDub.MatchString(best.Title) {
		t.Meta.Review = append(t.Meta.Review, "vybraná nahrávka nemá v názvu označený dabing, zkontroluj jazyk")
	}
	if lowRes(best) { // not a reason for a review: the catalog shows the resolution
		c.debugf("film %q: the chosen recording has a small picture", cf.Name)
	}
	var rep strings.Builder
	fmt.Fprintf(&rep, "# %s: candidates from prehraj.to\n\n", cf.Name)
	for i, r := range ranked {
		mark := "  "
		if i == 0 {
			mark = "✓ "
		}
		fmt.Fprintf(&rep, "- %s%s  (%s, %.0f MB)  %s  %s\n", mark, r.Title, fmtDur(r.Dur), r.MB, flag2(reDub.MatchString(r.Title), "dubbed?"), r.URL)
	}
	cands := []Candidate{candidate(best, "chosen")}
	for _, r := range ranked[1:] {
		if len(cands) == maxCandidates {
			break
		}
		cands = append(cands, candidate(r, "alternative"))
	}
	for _, r := range rej.near {
		if len(cands) == maxCandidates {
			break
		}
		cands = append(cands, candidate(r, map[bool]string{true: "too_short", false: "too_long"}[r.Dur < minMin*60]))
	}
	return &Found{Title: t, Report: rep.String(), Recordings: []Result{best}, Candidates: cands}, nil
}

// Episode lengths are taken from this share of the usual one to this multiple of it. A recording outside is not thrown away: it is
// offered in the review as "another length" (a compilation, a double episode, an episode of another series of the same name with
// longer episodes), for the owner to assign by hand.
const (
	minEpisodeShare = 0.6
	maxEpisodeMulti = 1.6
)

// maxOddLinks is how many links of the recordings of another length the note lists (all are in the report).
const maxOddLinks = 10

// OddNote starts the review note of the recordings of another length than an episode; the links follow it.
const OddNote = "recordings of another length than an episode (compilations?), not used: "

// oddNote lists the recordings of another length for the owner: a season is often kept as a few long compilations, so such a
// recording may be just what the owner wants, but it is not given an episode number by a guess.
func oddNote(odd map[string]Result) string {
	var links []string
	for _, r := range sortedResults(odd) {
		if len(links) == maxOddLinks {
			break
		}
		links = append(links, r.URL)
	}
	note := OddNote + strings.Join(links, " ")
	if len(odd) > maxOddLinks {
		note += fmt.Sprintf(" (and %d more in the report)", len(odd)-maxOddLinks)
	}
	return note
}

func sortedResults(m map[string]Result) []Result {
	out := make([]Result, 0, len(m))
	for _, r := range m {
		out = append(out, r)
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i].Title < out[j].Title || (out[i].Title == out[j].Title && out[i].URL < out[j].URL)
	})
	return out
}

// lateYears is how long after the start of a series a year in the name of a recording still may be its own (reruns, DVDs).
const lateYears = 20

// yearLate tells whether a recording names a year long after the series began ("Anna zo Zeleného domu (2018)" for the anime of 1979).
func (c *Want) yearLate(r Result) bool {
	if c.Year <= 0 {
		return false
	}
	for _, y := range reYearIn.FindAllString(r.Title, -1) {
		if n, _ := strconv.Atoi(y); n > c.Year+lateYears {
			return true
		}
	}
	return false
}

// plausibleYear rejects a recording that names a year before the series began (another, older series of the same name). A year after
// it is no sign of another series: classics are named after their release on DVD or a rerun ("Ferda Mravenec 01x01 2005" of 1984);
// a remake with longer episodes is told apart by the length instead.
func (c *Want) plausibleYear(r Result) bool { return c.yearProblem(r) == "" }

// yearProblem says what is wrong with the year a recording names ("" when nothing).
func (c *Want) yearProblem(r Result) string {
	if c.Year <= 0 {
		return ""
	}
	for _, y := range reYearIn.FindAllString(r.Title, -1) {
		if n, _ := strconv.Atoi(y); n < c.Year-1 {
			return fmt.Sprintf("it names %d, before the series began (%d)", n, c.Year)
		}
	}
	return ""
}

// plausibleEpisode rejects a recording that cannot be an episode of the wanted series: it names a year before the series
// began (another, older series of the same name), or it is much longer or shorter than the usual episode.
func (c *Want) plausibleEpisode(r Result) bool {
	if !c.plausibleYear(r) {
		return false
	}
	if c.EpMin > 0 && r.Dur > 0 {
		usual := float64(c.EpMin * 60)
		if d := float64(r.Dur); d < usual*minEpisodeShare || d > usual*maxEpisodeMulti {
			return false
		}
	}
	return true
}

// queryable tells whether a name is worth a search on the site: it has a letter of the Latin script ("赤毛のアン" has none, and
// costs a search of the budget for nothing).
func queryable(name string) bool {
	for _, r := range name {
		if unicode.Is(unicode.Latin, r) {
			return true
		}
	}
	return false
}

// primaryName is the name most recordings of the pool are named with (the first queryable name when none matched): the episodes are
// looked up by it, as are the suggestions and the web search.
func primaryName(pool map[string]Result, names []string) string {
	best, most := "", -1
	for _, n := range names {
		if !queryable(n) {
			continue
		}
		hits := 0
		for _, r := range pool {
			if matchesName(n, r.Title) {
				hits++
			}
		}
		if hits > most {
			best, most = n, hits
		}
	}
	if best == "" && len(names) > 0 {
		best = names[0]
	}
	return best
}

// searchNames are the names to search for: the name and the other names, except an alternative of one short word
// ("Poli" for "Robocar Poli" would match "Na bitevním poli").
func searchNames(cf Want) []string {
	var names []string
	add := func(n string) {
		n = strings.TrimSpace(n)
		if n == "" {
			return
		}
		for _, have := range names {
			if wordsOf(have) == wordsOf(n) {
				return
			}
		}
		names = append(names, n)
	}
	add(cf.Title) // the name in the catalog (Czech): most uploads here are named so
	add(cf.Name)
	for _, a := range cf.Aka {
		if w := words(a); len(w) == 1 && len([]rune(w[0])) < 5 {
			continue
		}
		add(a)
	}
	add(nameFromLink(cf.Link)) // the page the entry was made from names the title as the database does ("O hajném Robátkovi a jelenu Větrníkovi")
	return names
}

var reLinkSlug = regexp.MustCompile(`/(?:film|tv|movie)/\d+-([a-z0-9-]+)`)

// nameFromLink reads the title from the address of a ČSFD or TMDB page ("…/film/215369-o-hajnem-robatkovi-a-jelenu-vetrnikovi/"):
// the words without diacritics, which the search of the site takes as well as the spelled ones.
func nameFromLink(link string) string {
	if m := reLinkSlug.FindStringSubmatch(strings.ToLower(link)); m != nil {
		return strings.ReplaceAll(m[1], "-", " ")
	}
	return ""
}

// maxRuntimeShare is how much longer than the length a database gives a recording of a film may be (percent): an extended cut is
// accepted, another film with the same short name is not.
const maxRuntimeShare = 125

// rejected counts why the search results of a film were not taken (to say so when nothing is found).
type rejected struct {
	seen, short, long, bad, name int
	near                         []Result // the recordings with the right name and a wrong length (candidates for the owner)
	log                          func(format string, args ...any)
}

// out notes why a result was not taken (a debug line).
func (r *rejected) out(res Result, why string) {
	if r.log != nil {
		r.log("  left out %q (%s): %s", res.Title, fmtDur(res.Dur), why)
	}
}

func (r rejected) String() string {
	return fmt.Sprintf("%d results, %d too short, %d too long, %d trailers etc., %d with another name", r.seen, r.short, r.long, r.bad, r.name)
}

// reEpisodeMark: an episode of a series ("Alice in Borderland S02E08"), never a film, even when it has the wanted words.
var reEpisodeMark = regexp.MustCompile(`(?i)\bs\d{1,2}\s*e\d{1,3}\b|\b\d{1,2}x\d{2,3}\b`)

func addMatching(cf *Want, pool map[string]Result, rs []Result, names []string, minMin int, rej *rejected) {
	for _, r := range rs {
		rej.seen++
		if cf.rejected(r) {
			rej.out(r, "refused by the owner")
			continue
		}
		nameOK := cf.accepts(r.Title, names) && cf.sameFilm(r.Title, names) && !reBad.MatchString(r.Title) && !reEpisodeMark.MatchString(r.Title)
		if nameOK && (r.Dur < minMin*60 || cf.RunMin > 0 && r.Dur*100 > cf.RunMin*60*maxRuntimeShare) && !containsURL(rej.near, r.URL) {
			rej.near = append(rej.near, r)
		}
		switch {
		case r.Dur < minMin*60:
			rej.out(r, fmt.Sprintf("shorter than %d min", minMin))
			rej.short++
		case cf.RunMin > 0 && r.Dur*100 > cf.RunMin*60*maxRuntimeShare:
			rej.out(r, fmt.Sprintf("much longer than the %d min a database gives", cf.RunMin))
			rej.long++
		case reBad.MatchString(r.Title) || reEpisodeMark.MatchString(r.Title):
			rej.out(r, "a trailer, a part or an episode")
			rej.bad++
		case !cf.accepts(r.Title, names):
			rej.out(r, "another name (or an excluded word)")
			rej.name++
		case !cf.sameFilm(r.Title, names):
			rej.out(r, "another film of the name (another year, a sequel number)")
			rej.name++
		default:
			if rej.log != nil {
				rej.log("  taken %q (%s, %.0f MB)", r.Title, fmtDur(r.Dur), r.MB)
			}
			pool[r.URL] = r
		}
	}
}

func containsURL(rs []Result, u string) bool {
	for _, r := range rs {
		if r.URL == u {
			return true
		}
	}
	return false
}

// accepts: the recording matches one of the searched names and contains no excluded word.
func (c *Want) accepts(title string, names []string) bool {
	ft := fold(title)
	for _, x := range c.Exclude {
		if strings.Contains(ft, fold(x)) {
			return false
		}
	}
	for _, n := range names {
		if matchesName(n, title) {
			return true
		}
	}
	return false
}

// sameFilm rejects a recording that has the wanted words but is another film: a different year in its name, or a sequel
// number right after the name ("Mimoni 2" is not "Mimoni").
func (c *Want) sameFilm(title string, names []string) bool {
	if c.Year > 0 {
		// recordings are dated a year off now and then, but a name of one word ("Akt") is on other films as well: the year must be the right one
		tolerance := 1
		if len(words(c.Name)) <= 1 {
			tolerance = 0
		}
		for _, y := range reYearIn.FindAllString(title, -1) {
			if n, _ := strconv.Atoi(y); n < c.Year-tolerance || n > c.Year+tolerance {
				return false
			}
		}
	}
	tw := words(title)
	for _, n := range names {
		nw := words(n)
		if len(nw) == 0 {
			continue
		}
	scan:
		for i := 0; i+len(nw) < len(tw); i++ {
			for j, w := range nw {
				if tw[i+j] != w {
					continue scan
				}
			}
			if next := tw[i+len(nw)]; len(next) == 1 && next >= "2" && next <= "9" {
				return false
			}
		}
	}
	return true
}

// acceptsApprox is accepts with words that may differ by a letter or two; a year in the recording name must be the wanted one.
func (c *Want) acceptsApprox(title string, names []string) bool {
	ft := fold(title)
	for _, x := range c.Exclude {
		if strings.Contains(ft, fold(x)) {
			return false
		}
	}
	if y := reYearIn.FindString(title); y != "" && c.Year > 0 && y != strconv.Itoa(c.Year) {
		return false
	}
	for _, n := range names {
		if matchesNameApprox(n, title) {
			return true
		}
	}
	return false
}

// countsFromGroups derives the episode counts of the seasons from the highest found number (so a gap can be found).
func countsFromGroups(groups map[Episode][]Result) []int {
	var out []int
	for ep := range groups {
		for len(out) < ep.Season {
			out = append(out, 0)
		}
		if ep.Season >= 1 && ep.Number > out[ep.Season-1] {
			out[ep.Season-1] = ep.Number
		}
	}
	return out
}

// usesSxE: at least one found recording has a season and episode marker in its name (S01E05 or 1x05).
func usesSxE(pool map[string]Result) bool {
	for _, r := range pool {
		if reSxE.MatchString(r.Title) || reNxM.MatchString(r.Title) {
			return true
		}
	}
	return false
}

var (
	// compilations and the like are not episodes
	reCompilation = regexp.MustCompile(`(?i)(?:^|[^\p{L}])(?:kompilace|mix|bundle|top|nejlepší|nejlepsi|celý|cely|film|minut|best of|sestřih|sestrih)(?:$|[^\p{L}])`)
	// what follows the episode name in a recording name: ", animovaná pohádka pro děti, česky"
	reTail       = regexp.MustCompile(`(?i)\s*[-–,(]\s*(?:cz|cs|česky|cesky|dabing|animovan\w*|kreslen\w*)\b.*$`)
	reOnlyNumber = regexp.MustCompile(`^\d+$`)
)

type namedEpisode struct {
	Name   string
	Copies []Result
}

// anyNumbered tells whether any recording in the pool has a recognizable episode number.
func anyNumbered(pool map[string]Result, names []string) bool {
	for _, r := range pool {
		if _, ok := parseEpisodeIn(names, r.Title); ok && !reBad.MatchString(r.Title) {
			return true
		}
	}
	return false
}

// namedEpisodes groups the recordings of a series whose episodes have names instead of numbers by that name (copies of
// one episode end up together). Compilations, whole films and recordings without a name of their own are left out.
func namedEpisodes(pool map[string]Result, names []string, series string) map[string]namedEpisode {
	out := map[string]namedEpisode{}
	for _, r := range pool {
		if _, ok := parseEpisodeIn(names, r.Title); ok || reBad.MatchString(r.Title) || reCompilation.MatchString(r.Title) {
			continue
		}
		name := strings.Trim(reTail.ReplaceAllString(episodeName(names, r.Title, Episode{}), ""), " -–.,")
		if name == "" || name == "Díl 0" || strings.HasPrefix(fold(name), "animovan") || strings.HasPrefix(fold(name), "kreslen") || reOnlyNumber.MatchString(name) || fold(name) == fold(series) {
			continue
		}
		e := out[fold(name)]
		e.Name = name
		e.Copies = append(e.Copies, r)
		out[fold(name)] = e
	}
	return out
}

// dominantStyle is the kind of the episode marker of the release with the most episodes in the pool: "se" (S01E05), "nx" (1x05), "n"
// (a bare number, "Krysáci 05. díl") or "" when no recording has a marker.
func dominantStyle(pool map[string]Result) string {
	eps := map[string]map[string]bool{} // release -> the recordings of it (by the number in the marker)
	for _, r := range pool {
		key := releaseKey(r.Title)
		if strings.SplitN(key, "|", 3)[1] == "none" {
			continue
		}
		if eps[key] == nil {
			eps[key] = map[string]bool{}
		}
		eps[key][r.URL] = true
	}
	best, bestKey := 0, ""
	for key, set := range eps {
		if len(set) > best || len(set) == best && key < bestKey {
			best, bestKey = len(set), key
		}
	}
	if bestKey == "" {
		return ""
	}
	return strings.SplitN(bestKey, "|", 3)[1]
}

// episodeSec is the length an episode should have, seconds (0 = not known, or the season is one video of the whole season).
func episodeSec(cf Want, wholeSeason bool) int {
	if wholeSeason {
		return 0
	}
	if cf.EpLen > 0 {
		return cf.EpLen * 60
	}
	return cf.EpMin * 60
}
