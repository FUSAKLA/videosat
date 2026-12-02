package prehraj

import (
	"fmt"
	"math"
	"regexp"
	"sort"
	"strings"
)

// A release is a set of recordings of a series that one uploader named one way ("Pingu S01E01 CZ", "Bob a Bobek - 55 na Měsíci
// (by UgarE)"). Its recordings share the numbering: when the names of some of its episodes show it numbers otherwise than a database
// (the episodes of two series one after another, a season split in two), the rest of it is numbered so too. Recordings of different
// releases must not be mixed by their numbers alone.

// releaseKey describes the release of a recording: the words before the episode marker (the name the uploader gave the series, e.g.
// "bob a bobek na cestach" against "bob a bobek"), the kind of the marker (S01E05, 1x05, a bare number) and the marks after it that do
// not change from episode to episode (the language, the resolution, the uploader's signature).
func releaseKey(title string) string {
	ws := words(title)
	marker, style := -1, ""
	for i, w := range ws {
		switch {
		case reKeySxE.MatchString(w):
			marker, style = i, "se"
		case reKeyNxM.MatchString(w):
			marker, style = i, "nx"
		case reKeyNum.MatchString(w) && i > 0:
			marker, style = i, "n"
		}
		if marker >= 0 {
			break
		}
	}
	if marker < 0 {
		return "|none|"
	}
	var tags []string
	seen := map[string]bool{}
	for _, w := range ws[marker+1:] {
		if reKeyTag.MatchString(w) && !seen[w] {
			seen[w] = true
			tags = append(tags, w)
		}
	}
	for _, m := range reKeySignature.FindAllStringSubmatch(title, -1) {
		if w := wordsOf(m[1]); w != "" && !seen[w] {
			seen[w] = true
			tags = append(tags, w)
		}
	}
	sort.Strings(tags)
	return strings.Join(ws[:marker], " ") + "|" + style + "|" + strings.Join(tags, " ")
}

var (
	reKeySxE = regexp.MustCompile(`^s\d{1,2}e\d{1,3}$`)
	reKeyNxM = regexp.MustCompile(`^\d{1,2}x\d{1,3}$`)
	reKeyNum = regexp.MustCompile(`^\d{1,3}$`)
	reKeyTag = regexp.MustCompile(`^(?:cz|cs|sk|en|eng|dabing|dab|czdab|skdab|titulky|tit|\d{3,4}p|fhd|hd|uhd|4k|mkv|avi|mp4|webrip|web|dl|dvdrip|tvrip|dvbt|x264|x265|hevc)$`)
	// reKeySignature: the uploader's signature, in brackets ("(KATIKAA)", "(TUTA)") or glued to "by" ("by_UgarE", "byDejv")
	reKeySignature = regexp.MustCompile(`\(([A-Za-z][A-Za-z0-9_]{2,})\)|\bby[ _]?([A-Z][A-Za-z0-9_]+)`)
)

// nameIndex finds the episode a recording is of by the name of the episode a database gives, whatever the recording is numbered.
type nameIndex struct {
	names []indexedName
}

type indexedName struct {
	words string // the name in words without diacritics
	ep    Episode
}

// newNameIndex indexes the names that tell an episode apart: not one that several episodes share, not one that is only a number or a
// generic word, and not one whose words are all in the name of the series (it would be in every recording).
func newNameIndex(epNames map[Episode]string, series []string) *nameIndex {
	count := map[string]int{}
	for _, n := range epNames {
		count[wordsOf(n)]++
	}
	seriesWords := map[string]bool{}
	for _, s := range series {
		for _, w := range words(s) {
			seriesWords[w] = true
		}
	}
	ix := &nameIndex{}
	for ep, n := range epNames {
		w := wordsOf(n)
		if count[w] != 1 || len(w) < 4 || reGenericName.MatchString(w) {
			continue
		}
		own := false
		for _, x := range strings.Fields(w) {
			own = own || !seriesWords[x]
		}
		if own {
			ix.names = append(ix.names, indexedName{w, ep})
		}
	}
	sort.Slice(ix.names, func(i, j int) bool { return len(ix.names[i].words) > len(ix.names[j].words) }) // the longest name first
	return ix
}

var reGenericName = regexp.MustCompile(`^(?:dil|epizoda|episode|cast|pilot|\d+)(?: \d+)?$`)

// episodeOf returns the episode whose name the episode name of the recording has (the longest such name); the name of the recording
// is what is left of its title without the series and the marks (see episodeName), so the name of the series is not matched.
func (ix *nameIndex) episodeOf(epName string) (Episode, bool) {
	have := " " + wordsOf(epName) + " "
	if strings.TrimSpace(have) == "" {
		return Episode{}, false
	}
	for _, n := range ix.names {
		if strings.Contains(have, " "+n.words+" ") {
			return n.ep, true
		}
	}
	return Episode{}, false
}

// releaseStats is how the named episodes of one release agree with the database.
type releaseStats struct {
	example         string
	total, named    int // recordings, and the names of episodes among them (see distinctNames)
	names           []string
	matched, agrees int // recordings whose name a database has, and those of them numbered as the database numbers them
}

// remapByNames moves the recordings to the episodes their names say (a name of the database in the name of the recording is a
// stronger sign than the number) and leaves out the releases of another series: those whose named recordings match no name of the
// database while the other releases match some. The recordings without a name that the database has stay where their number put them,
// unless their release is shifted against the database by one steady offset, which they then take too. It returns notes for the owner.
func remapByNames(c *Client, cf Want, names []string, groups map[Episode][]Result) []string {
	epNames := cf.EpNames
	if epNames == nil && cf.EpNamesFn != nil {
		epNames = cf.EpNamesFn()
	}
	if len(epNames) < 3 {
		return nil
	}
	ix := newNameIndex(epNames, names)
	if len(ix.names) < 3 {
		return nil
	}
	type placed struct {
		r       Result
		at      Episode // where its number put it
		to      Episode // where its name puts it
		byName  bool    // its name says another episode than its number
		agrees  bool    // its name says the episode its number does
		name    string
		release string
	}
	order := absoluteOrder(epNames)
	last := map[int]int{}
	for ep := range epNames {
		last[ep.Season] = max(last[ep.Season], ep.Number)
	}
	through := func(ep Episode) int { // the episode counted through the seasons of the database, whatever its number in the season
		n := ep.Number
		for s := 1; s < ep.Season; s++ {
			n += last[s]
		}
		return n
	}
	var all []placed
	stats := map[string]*releaseStats{}
	for at, rs := range groups {
		for _, r := range rs {
			p := placed{r: r, at: at, to: at, release: releaseKey(r.Title)}
			st := stats[p.release]
			if st == nil {
				st = &releaseStats{example: r.Title}
				stats[p.release] = st
			}
			st.total++
			if n := episodeName(names, r.Title, at); hasRealName(n, at) {
				p.name = wordsOf(n)
				st.names = append(st.names, p.name)
				if ep, ok := ix.episodeOf(n); ok {
					st.matched++
					if ep == at || through(at) == order[ep] {
						st.agrees++ // the same episode; numbered through the seasons it stays as the release numbers it (the catalog has it so)
						p.agrees = true
					} else {
						p.to, p.byName = ep, true
					}
				}
			}
			all = append(all, p)
		}
	}
	matchedAll := 0
	for _, st := range stats {
		matchedAll += st.matched
		st.named = distinctNames(st.names)
	}
	if matchedAll < 3 {
		return nil // the recordings do not carry the names of the database (another language, no names): nothing to tell
	}
	// the steady offset of a release against the database, in episodes counted through the seasons; ok when all its matched agree on it
	offset := map[string]int{}
	steady := map[string]bool{}
	for key := range stats {
		first, consistent := true, true
		for _, p := range all {
			if p.release != key || !p.byName && !p.agrees {
				continue
			}
			a, b := through(p.at), through(p.at) // one that agrees is off by nothing
			if p.byName {
				var ok bool
				if b, ok = order[p.to]; !ok {
					consistent = false
					break
				}
			}
			if first {
				offset[key], first = b-a, false
			} else if offset[key] != b-a {
				consistent = false
				break
			}
		}
		steady[key] = !first && consistent && stats[key].matched >= 2
	}
	byOrder := map[int]Episode{}
	for ep, n := range order {
		byOrder[n] = ep
	}
	foreign := otherSeries(stats, names)
	var left []string
	moved := 0
	for k := range groups {
		delete(groups, k)
	}
	for _, p := range all {
		switch {
		case foreign[p.release]:
			continue // another series of a similar name (see otherSeries)
		case p.byName:
			if p.to != p.at {
				moved++
				c.debugf("  %q: its name is the one of %dx%02d, moved from %dx%02d", p.r.Title, p.to.Season, p.to.Number, p.at.Season, p.at.Number)
			}
		case steady[p.release] && offset[p.release] != 0:
			if ep, ok := byOrder[through(p.at)+offset[p.release]]; ok {
				p.to = ep
				moved++
				c.debugf("  %q: its release is %+d episodes off the database, moved from %dx%02d to %dx%02d", p.r.Title, offset[p.release], p.at.Season, p.at.Number, ep.Season, ep.Number)
			}
		}
		groups[p.to] = append(groups[p.to], p.r)
	}
	var keys []string
	for key := range foreign {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		st := stats[key]
		c.debugf("release %q (%d recordings, e.g. %q): none of its %d named episodes has a name the database knows, another series, left out", key, st.total, st.example, st.named)
		left = append(left, fmt.Sprintf("%q (%d)", st.example, st.total))
	}
	var notes []string
	if len(left) > 0 {
		notes = append(notes, "nahrávky jiného seriálu (jména dílů nesedí s databází), nepoužité: "+strings.Join(left, ", "))
	}
	if moved > 0 {
		c.debugf("series %q: %d recordings moved to the episodes their names say", cf.Name, moved)
	}
	return notes
}

// absoluteOrder numbers the episodes the database knows through the seasons (1x01 = 1, the first episode of season 2 follows the last
// of season 1); the count of a season is the highest number it has a name for.
func absoluteOrder(epNames map[Episode]string) map[Episode]int {
	last := map[int]int{}
	maxSeason := 0
	for ep := range epNames {
		last[ep.Season] = max(last[ep.Season], ep.Number)
		maxSeason = max(maxSeason, ep.Season)
	}
	out := map[Episode]int{}
	n := 0
	for s := 1; s <= maxSeason; s++ {
		for e := 1; e <= last[s]; e++ {
			n++
			out[Episode{s, e}] = n
		}
	}
	return out
}

// distinctNames counts the names that only one recording of a release has: a word that many have is a signature of the uploader
// ("CZ_Pingu_S04E09_Chmeli.avi") or a mark, not the name of an episode. Copies of one episode in a release may share its name, so a
// name that a few recordings have still counts once.
func distinctNames(names []string) int {
	count := map[string]int{}
	for _, n := range names {
		count[n]++
	}
	limit := max(3, len(names)/10)
	n := 0
	for name, c := range count {
		if c <= limit && reLetters.MatchString(name) {
			n++
		}
	}
	return n
}

// reLetters: a word of three letters at least (a name of an episode, not a number or a mark).
var reLetters = regexp.MustCompile(`[a-z]{3,}`)

// otherSeries picks the releases that are another series of a similar name. The names of its episodes alone do not tell it: they may be
// in another language ("TaleSpin S01E21 A Bad Reflection on You" of Letohrátky) or translated otherwise, and a release may carry a name on
// a few of its recordings only ("Šmoulové S02E10 ByDejvy", 25 names on 1162 recordings). So a release is left out only when none of its
// named episodes has a name of the database (at least three named, and most of its recordings named), and the name it gives the series
// is another one: longer than every name searched for that it starts with ("jak vycvicit draky zavod na hreben" of "Jak vycvičit
// draky"), or the start of the name of a release whose names the database has ("bob a bobek" against "bob a bobek na cestach"). A release
// named exactly as the title (or one of its other names) is always the title; recordings without an episode marker are no release.
func otherSeries(stats map[string]*releaseStats, names []string) map[string]bool {
	searched := map[string]bool{}
	for _, n := range names {
		searched[wordsOf(n)] = true
	}
	prefixOf := func(key string) string { return strings.SplitN(key, "|", 2)[0] }
	startsWith := func(long, short string) bool {
		return short != "" && long != short && strings.HasPrefix(long+" ", short+" ")
	}
	out := map[string]bool{}
	for key, st := range stats {
		prefix := prefixOf(key)
		if st.matched > 0 || st.named < 3 || st.named*2 < st.total || strings.Contains(key, "|none|") || prefix == "" {
			continue
		}
		shorter := false // a release with a longer name of the series has the names of the database: this one is the other series
		for other, ost := range stats {
			if ost.matched > 0 && startsWith(prefixOf(other), prefix) {
				shorter = true
			}
		}
		longer := false // the name of the series in it goes on past a name searched for
		for n := range searched {
			longer = longer || startsWith(prefix, n)
		}
		if shorter || longer && !searched[prefix] {
			out[key] = true
		}
	}
	return out
}

// maxNamedLookups is how many episodes one search looks up by their names at most (see preferNamed).
const maxNamedLookups = 40

// minNamedEpisodes is how many episodes must have a recording with their name before the others are looked up by the name: fewer say
// the uploaders of the series do not write the names, and the queries would find nothing.
const minNamedEpisodes = 3

// preferNamed makes the name of an episode count more than a number. A recording that has the name of its episode (as the database
// names it) in its own name is that episode for sure; one with a number only may be another (a release numbered otherwise, "Ferda
// Mravenec 01x07 TV serial 1984 CZ", where the names and the order do not fit the content). So an episode that has recordings with its
// name takes only those; when the site has recordings with names (some episodes have them), the episodes without one are looked up by
// the name, and keep the numbered recordings only when that finds nothing. A series whose recordings carry no names stays as the
// numbers put it, without a query more.
func preferNamed(c *Client, cf Want, names []string, groups map[Episode][]Result, pool map[string]Result) {
	if len(cf.EpNames) == 0 {
		return
	}
	verified := func(ep Episode, rs []Result) []Result {
		var out []Result
		for _, r := range rs {
			if hasEpisodeName(r.Title, cf.EpNames[ep]) {
				out = append(out, r)
			}
		}
		return out
	}
	eps := make([]Episode, 0, len(cf.EpNames))
	named := 0 // the episodes whose name some recording found has, numbered or not ("Ferda mravenec - Jak Ferda sloužil u potápnice")
	for ep, name := range cf.EpNames {
		eps = append(eps, ep)
		for _, r := range pool {
			if hasEpisodeName(r.Title, name) {
				named++
				break
			}
		}
	}
	sort.Slice(eps, func(i, j int) bool {
		if eps[i].Season != eps[j].Season {
			return eps[i].Season < eps[j].Season
		}
		return eps[i].Number < eps[j].Number
	})
	used := map[string]bool{} // a recording one episode has is not another one
	var titles []string       // the names of all the recordings found: a name one of them has needs no query
	for _, rs := range groups {
		for _, r := range rs {
			used[r.URL] = true
			titles = append(titles, r.Title)
		}
	}
	somewhere := func(name string) bool {
		for _, t := range titles {
			if hasEpisodeName(t, name) {
				return true
			}
		}
		return false
	}
	lookups, byName := 0, 0
	for _, ep := range eps {
		name := cf.EpNames[ep]
		if v := verified(ep, groups[ep]); len(v) > 0 {
			if len(v) < len(groups[ep]) {
				c.debugf("%dx%02d: %d of its %d recordings have its name %q, only they are taken", ep.Season, ep.Number, len(v), len(groups[ep]), name)
			}
			groups[ep] = v
			continue
		}
		if named < minNamedEpisodes || lookups >= maxNamedLookups || somewhere(name) {
			continue // no names on the site, enough queries, or a recording has the name already (numbered through the seasons)
		}
		q := names[0] + " " + name
		if !c.searchCached(q) {
			lookups++ // what the cache has costs nothing: a search run again goes on where the last one stopped
		}
		rs, err := c.SearchPages(q, 1)
		if err != nil {
			continue
		}
		var got []Result
		for _, r := range rs {
			if hasEpisodeName(r.Title, name) && !used[r.URL] && cf.accepts(r.Title, names) && !reBad.MatchString(r.Title) && !reNotEpisode.MatchString(r.Title) &&
				cf.plausibleEpisode(r) && !cf.rejected(r) {
				got = append(got, r)
				used[r.URL] = true
			}
		}
		if len(got) > 0 {
			c.debugf("%dx%02d %q: found by its name (%d recordings), the numbered ones left out", ep.Season, ep.Number, name, len(got))
			groups[ep] = got
			byName++
		}
	}
	if lookups > 0 {
		c.debugf("series %q: %d episodes had recordings with their names, %d more found by the name of %d looked up", cf.Name, named, byName, lookups)
	}
}

// hasEpisodeName tells whether the name of a recording has the name of the episode: its words in a row, or the first five of a long
// name (uploaders shorten them).
func hasEpisodeName(title, episode string) bool {
	w := strings.Fields(wordsOf(episode))
	if len(w) == 0 {
		return false
	}
	if len(w) > 5 {
		w = w[:5]
	}
	return strings.Contains(" "+wordsOf(title)+" ", " "+strings.Join(w, " ")+" ")
}

// mainReleases picks the main release of every season: the one that has the most of its episodes (at least two and half of the episodes
// found), of the better language and picture when two have as many. The episodes are taken from it, so a season is one release (the
// same picture, the same names, one numbering), and the others only fill its gaps. A season of one video and recordings without an
// episode marker have none.
func mainReleases(groups map[Episode][]Result, cf Want, whole map[int]bool) map[int]string {
	cover := map[int]map[string]map[int]bool{} // season -> release -> its episodes
	best := map[int]map[string]Result{}        // season -> release -> a recording of it (for the language and the picture)
	found := map[int]int{}
	for ep, rs := range groups {
		found[ep.Season]++
		for _, r := range rs {
			key := releaseKey(r.Title)
			if strings.Contains(key, "|none|") || whole[ep.Season] {
				continue
			}
			if cover[ep.Season] == nil {
				cover[ep.Season], best[ep.Season] = map[string]map[int]bool{}, map[string]Result{}
			}
			if cover[ep.Season][key] == nil {
				cover[ep.Season][key] = map[int]bool{}
			}
			cover[ep.Season][key][ep.Number] = true
			if b, ok := best[ep.Season][key]; !ok || resolution(r) > resolution(b) {
				best[ep.Season][key] = r
			}
		}
	}
	czech := czechWanted(cf)
	out := map[int]string{}
	for season, rels := range cover {
		var pick string
		for key, eps := range rels {
			if len(eps) < 2 || len(eps)*2 < found[season] {
				continue
			}
			if pick == "" || better(len(eps), best[season][key], len(rels[pick]), best[season][pick], key, pick, czech || cf.Dub) {
				pick = key
			}
		}
		if pick != "" {
			out[season] = pick
		}
	}
	return out
}

// better tells whether release a (n episodes, recording ra) is a better main release than b: more episodes, then the language, then the
// picture, then the name of the release (so the choice is the same every time).
func better(na int, ra Result, nb int, rb Result, ka, kb string, lang bool) bool {
	if na != nb {
		return na > nb
	}
	if lang {
		if ta, tb := langTier(ra.Title), langTier(rb.Title); ta != tb {
			return ta < tb
		}
	}
	if pa, pb := resolution(ra), resolution(rb); pa != pb {
		return pa > pb
	}
	return ka < kb
}

// rankWithin ranks the copies of an episode with the copies of the main release of its season first, when one of them has the length
// of the episode (a cut copy of the main release does not win over a whole one of another); the others follow as rank orders them.
func rankWithin(rs []Result, main string, cf Want, knownSec int) []Result {
	ranked := rank(rs, cf.Dub, czechWanted(cf), knownSec)
	if main == "" {
		return ranked
	}
	var own, rest []Result
	for _, r := range ranked {
		if releaseKey(r.Title) == main {
			own = append(own, r)
		} else {
			rest = append(rest, r)
		}
	}
	if len(own) == 0 || len(rest) == 0 {
		return ranked
	}
	ref := knownSec
	if ref == 0 {
		ref = medianDur(rs)
	}
	if ref > 0 && math.Abs(float64(own[0].Dur-ref))/float64(ref) > 0.25 {
		return ranked // the copy of the main release is cut or another thing
	}
	return append(own, rest...)
}
