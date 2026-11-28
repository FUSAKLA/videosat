package prehraj

import (
	"fmt"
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
	var foreign []string
	moved := 0
	for k := range groups {
		delete(groups, k)
	}
	for _, p := range all {
		st := stats[p.release]
		switch {
		case st.matched == 0 && st.named >= 3:
			continue // its episodes have names, none of them the database knows: another series of a similar name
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
	for key, st := range stats {
		if st.matched == 0 && st.named >= 3 {
			keys = append(keys, key)
		}
	}
	sort.Strings(keys)
	for _, key := range keys {
		st := stats[key]
		c.debugf("release %q (%d recordings, e.g. %q): none of its %d named episodes has a name the database knows, another series, left out", key, st.total, st.example, st.named)
		foreign = append(foreign, fmt.Sprintf("%q (%d)", st.example, st.total))
	}
	var notes []string
	if len(foreign) > 0 {
		notes = append(notes, "nahrávky jiného seriálu (jména dílů nesedí s databází), nepoužité: "+strings.Join(foreign, ", "))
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
