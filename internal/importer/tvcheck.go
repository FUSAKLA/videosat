package importer

import (
	"fmt"
	"regexp"
	"slices"
	"strings"

	"videosat/internal/importer/prehraj"
	"videosat/internal/importer/titles"
	"videosat/internal/importer/tmdb"
	"videosat/internal/model"
)

// maxStraySeasonEpisodes is the most episodes a season may have to be taken for a mistake when TMDB does not know it.
const maxStraySeasonEpisodes = 2

var reFallbackName = regexp.MustCompile(`^Díl \d+$`)

// fallbackName tells whether the episode only has the name made up from its number.
func fallbackName(name string) bool { return name == "" || reFallbackName.MatchString(name) }

// applyShow checks the found series against what a database (source: TMDB or ČSFD) says about it (seasons: season -> episode count; names: season ->
// episode -> Czech name):
//   - a season numbered beyond the last season of the database that holds only a recording or two is a mistake in the numbering
//     ("S20E57" of a series with three seasons): it is left out together with its recordings;
//   - an episode that only has the name "Díl N" gets the name from TMDB;
//   - an episode numbered above the count of its season is only reported, TMDB may be incomplete.
//
// It returns what it did and found, for the log and the review notes.
func applyShow(j *job, source string, seasons map[int]int, names map[int]map[int]string) (notes []string) {
	last := 0
	for n := range seasons {
		last = max(last, n)
	}
	if last == 0 {
		return nil
	}
	t := &j.title
	if renumberByNames(j, names) { // done and right: only for the log, it is not something for the owner to check
		j.info = append(j.info, fmt.Sprintf("the recordings have no numbers: matched to the episodes %s lists by their names and numbered by them", source))
	}
	total := 0 // all the episodes the database knows: a number up to it is fine in a season numbered through the series
	for _, n := range seasons {
		total += n
	}
	keepShape := j.catalogSeasons > 0 && j.catalogSeasons != last
	if keepShape {
		j.info = append(j.info, fmt.Sprintf("the title has %d seasons in the catalog, %s %d: the numbering of the recordings is kept", j.catalogSeasons, source, last))
	} else if renumberAbsolute(t, seasons) {
		notes = append(notes, fmt.Sprintf("díly byly číslované průběžně přes celý seriál, zdroj %s je dělí do %d řad: přečíslováno", source, last))
	}
	var kept []titles.Season
	var ids []int
	var recs []prehraj.Result
	i := 0 // position of the episode in Meta.FilmIDs and j.recs, which follow the episodes
	for _, se := range t.Seasons {
		stray := se.Number > last && len(se.Episodes) <= maxStraySeasonEpisodes
		var eps []titles.Episode
		for _, e := range se.Episodes {
			pos := i
			i++
			if stray {
				continue
			}
			if nm := names[se.Number][e.Number]; nm != "" && fallbackName(e.Name) {
				e.Name = nm
			}
			if c, ok := seasons[se.Number]; ok && e.Number > c && !(keepShape && e.Number <= total) && !slices.Contains(j.w.Accepted, code(se.Number, e.Number)) {
				notes = append(notes, fmt.Sprintf("episode %dx%02d is numbered above the %d episodes %s has in the season", se.Number, e.Number, c, source))
			}
			eps = append(eps, e)
			if t.Meta != nil && pos < len(t.Meta.FilmIDs) {
				ids = append(ids, t.Meta.FilmIDs[pos])
			}
			if pos < len(j.recs) {
				recs = append(recs, j.recs[pos])
			}
		}
		if stray {
			notes = append(notes, fmt.Sprintf("%d. řada vynechána: zdroj %s má řad: %d, a nahrávka %d. řady je nejspíš číslovaná jinak", se.Number, source, last, se.Number))
			continue
		}
		kept = append(kept, titles.Season{Number: se.Number, Episodes: eps})
	}
	t.Seasons, j.recs = kept, recs
	if t.Meta != nil {
		t.Meta.FilmIDs = ids
	}
	return notes
}

// renumberAbsolute turns a series whose recordings are numbered through all its seasons (S01E01 … S01E39 for three seasons of 13) into
// the seasons the database knows. It only acts when everything sits in season 1, the database has several seasons and the highest
// number fits their total tightly, so a series with its own numbering is left alone.
func renumberAbsolute(t *titles.Title, counts map[int]int) bool {
	if len(t.Seasons) != 1 || t.Seasons[0].Number != 1 || len(counts) < 2 {
		return false
	}
	total, top := 0, 0
	for n := 1; n <= len(counts); n++ {
		if counts[n] <= 0 {
			return false
		}
		total += counts[n]
	}
	for _, e := range t.Seasons[0].Episodes {
		top = max(top, e.Number)
	}
	if top <= counts[1] || top > total || top*10 < total*9 {
		return false
	}
	bySeason := map[int][]titles.Episode{}
	for _, e := range t.Seasons[0].Episodes {
		n, season := e.Number, 1
		for counts[season] > 0 && n > counts[season] {
			n -= counts[season]
			season++
		}
		e.Number = n
		bySeason[season] = append(bySeason[season], e)
	}
	t.Seasons = nil
	for n := 1; n <= len(counts); n++ {
		if eps := bySeason[n]; len(eps) > 0 {
			t.Seasons = append(t.Seasons, titles.Season{Number: n, Episodes: eps})
		}
	}
	return true
}

// checkAgainstTMDB applies applyTMDBShow to a series found on prehraj.to that is about to be imported. Without TMDB (no key,
// no sure match, an error) nothing changes.
func (p *Pipeline) checkAgainstTMDB(j *job, tm tmdb.Result) {
	client := p.tmdb.Load()
	if client == nil || tm.ID == 0 || j.title.Type != model.TypeSeries || j.source != sourcePrehraj {
		return
	}
	seasons, err := client.Seasons(p.ctx, tm.ID)
	if err != nil {
		p.log.Warnf("seasons of %q on TMDB: %v", j.w.DisplayName(), err)
		return
	}
	names := map[int]map[int]string{}
	for _, se := range j.title.Seasons {
		if _, ok := seasons[se.Number]; !ok {
			continue
		}
		for _, e := range se.Episodes {
			if fallbackName(e.Name) || unnumbered(j) {
				if nm, err := client.EpisodeNames(p.ctx, tm.ID, se.Number); err == nil {
					names[se.Number] = nm
				}
				break
			}
		}
	}
	notes := applyShow(j, "TMDB", seasons, names)
	for _, n := range j.info {
		p.log.Infof("%s: %s", j.w.DisplayName(), n)
	}
	for _, n := range notes {
		p.log.Warnf("%s: %s", j.w.DisplayName(), n)
	}
	if j.title.Meta != nil {
		j.title.Meta.Review = append(j.title.Meta.Review, notes...)
	}
}

// csfdLink tells whether the entry was made from a page on ČSFD.
func csfdLink(link string) bool { return strings.Contains(strings.ToLower(link), "csfd.cz/film/") }

// checkAgainstCSFD does for a series made from a ČSFD page what checkAgainstTMDB does for TMDB: the seasons that ČSFD does not
// have are left out and the episodes without a name get the one from the page of their season. ČSFD says what the Czech
// audience calls the episodes, so it is read first. Nothing changes when the pages cannot be read.
func (p *Pipeline) checkAgainstCSFD(j *job) {
	if j.title.Type != model.TypeSeries || j.source != sourcePrehraj || !csfdLink(j.w.Link) || p.csfd == nil {
		return
	}
	show, err := p.csfd.Title(p.ctx, j.w.Link)
	if err != nil {
		p.log.Warnf("seasons of %q on ČSFD: %v", j.w.DisplayName(), err)
		return
	}
	seasons := map[int]int{}
	names := map[int]map[int]string{}
	if len(show.Seasons) == 0 && len(show.Episodes) > 0 { // one season, the episodes are listed on the page itself
		seasons[1], names[1] = len(show.Episodes), map[int]string{}
		for _, e := range show.Episodes {
			names[1][e.Number] = e.Name
		}
		notes := applyShow(j, "ČSFD", seasons, names)
		for _, n := range j.info {
			p.log.Infof("%s: %s", j.w.DisplayName(), n)
		}
		for _, n := range notes {
			p.log.Warnf("%s: %s", j.w.DisplayName(), n)
		}
		if j.title.Meta != nil {
			j.title.Meta.Review = append(j.title.Meta.Review, notes...)
		}
		return
	}
	if len(show.Seasons) == 0 {
		return
	}
	for _, se := range show.Seasons {
		seasons[se.Number] = se.Episodes
	}
	for _, se := range j.title.Seasons {
		url := ""
		for _, c := range show.Seasons {
			if c.Number == se.Number {
				url = c.URL
			}
		}
		if url == "" {
			continue
		}
		for _, e := range se.Episodes {
			if !fallbackName(e.Name) && !unnumbered(j) {
				continue
			}
			eps, err := p.csfd.Season(p.ctx, url)
			if err != nil {
				p.log.Warnf("season %d of %q on ČSFD: %v", se.Number, j.w.DisplayName(), err)
				break
			}
			names[se.Number] = map[int]string{}
			for _, ep := range eps {
				if ep.Season == se.Number {
					names[se.Number][ep.Number] = ep.Name
				}
			}
			break
		}
	}
	notes := applyShow(j, "ČSFD", seasons, names)
	for _, n := range j.info {
		p.log.Infof("%s: %s", j.w.DisplayName(), n)
	}
	for _, n := range notes {
		p.log.Warnf("%s: %s", j.w.DisplayName(), n)
	}
	if j.title.Meta != nil {
		j.title.Meta.Review = append(j.title.Meta.Review, notes...)
	}
}

// unnumbered tells whether the recordings of the series have no numbers in their names (the order is only alphabetical).
func unnumbered(j *job) bool {
	return j.title.Meta != nil && slices.Contains(j.title.Meta.Review, prehraj.UnnumberedReview)
}

// minNameScore is how alike a recording and an episode name have to be to be taken for the same episode (0..1).
const minNameScore = 0.6

// nameWords are the words of a name without diacritics, letter case, punctuation and the words of the series name.
func nameWords(name string, skip map[string]bool) []string {
	var out []string
	for _, w := range strings.FieldsFunc(model.Fold(name), func(r rune) bool { return !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9') }) {
		if !skip[w] {
			out = append(out, w)
		}
	}
	return out
}

// nameScore says how alike two lists of words are: the same words in the same order 1, one inside the other 0.9, else the share of the
// words they have in common.
func nameScore(a, b []string) float64 {
	if len(a) == 0 || len(b) == 0 {
		return 0
	}
	ja, jb := strings.Join(a, " "), strings.Join(b, " ")
	switch {
	case ja == jb:
		return 1
	case len(ja) >= 4 && len(jb) >= 4 && (strings.Contains(ja, jb) || strings.Contains(jb, ja)):
		return 0.9
	}
	common := 0
	for _, w := range a {
		if slices.Contains(b, w) {
			common++
		}
	}
	return float64(common) / float64(len(a)+len(b)-common)
}

// renumberByNames numbers the episodes of a series whose recordings have no numbers by the list of episodes a database gives (names:
// season -> episode -> name): every episode has to be matched to a different episode of the list, otherwise nothing changes and the
// alphabetical order stays for the owner to look at. The recordings, the ids of the films and the episodes keep their order together.
func renumberByNames(j *job, names map[int]map[int]string) bool {
	t := &j.title
	if !unnumbered(j) || len(t.Seasons) != 1 || t.Seasons[0].Number != 1 || len(names[1]) == 0 {
		return false
	}
	eps := t.Seasons[0].Episodes
	skip := map[string]bool{}
	for _, w := range nameWords(j.w.DisplayName(), nil) {
		skip[w] = true
	}
	type cand struct {
		number int
		score  float64
	}
	pick := make([]cand, len(eps))
	taken := map[int]int{} // the number of the list -> the episode that has it
	for i, e := range eps {
		have := nameWords(e.Name, skip)
		best := cand{}
		for n, nm := range names[1] {
			if s := nameScore(have, nameWords(nm, skip)); s > best.score || s == best.score && s > 0 && n < best.number {
				best = cand{n, s}
			}
		}
		if best.score < minNameScore {
			return false // one that does not match: the list and the recordings are not the same series
		}
		if prev, dup := taken[best.number]; dup && prev != i {
			return false // two recordings for one episode of the list: the owner decides
		}
		taken[best.number], pick[i] = i, best
	}
	order := make([]int, len(eps))
	for i := range order {
		order[i] = i
	}
	slices.SortFunc(order, func(a, b int) int { return pick[a].number - pick[b].number })
	renumbered := make([]titles.Episode, len(eps))
	var ids []int
	var recs []prehraj.Result
	for k, i := range order {
		e := eps[i]
		e.Number = pick[i].number
		renumbered[k] = e
		if t.Meta != nil && i < len(t.Meta.FilmIDs) {
			ids = append(ids, t.Meta.FilmIDs[i])
		}
		if i < len(j.recs) {
			recs = append(recs, j.recs[i])
		}
	}
	t.Seasons[0].Episodes = renumbered
	if t.Meta != nil {
		t.Meta.FilmIDs = ids
		t.Meta.Review = slices.DeleteFunc(t.Meta.Review, func(r string) bool { return r == prehraj.UnnumberedReview })
	}
	if len(recs) == len(j.recs) {
		j.recs = recs
	}
	return true
}
