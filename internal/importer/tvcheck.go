package importer

import (
	"fmt"
	"regexp"
	"strings"

	"katalog/internal/importer/prehraj"
	"katalog/internal/importer/titles"
	"katalog/internal/importer/tmdb"
	"katalog/internal/model"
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
			if c, ok := seasons[se.Number]; ok && e.Number > c {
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
			notes = append(notes, fmt.Sprintf("season %d left out: %s has %d seasons and the recording of season %d is probably numbered differently", se.Number, source, last, se.Number))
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
			if fallbackName(e.Name) {
				if nm, err := client.EpisodeNames(p.ctx, tm.ID, se.Number); err == nil {
					names[se.Number] = nm
				}
				break
			}
		}
	}
	notes := applyShow(j, "TMDB", seasons, names)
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
			if !fallbackName(e.Name) {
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
	for _, n := range notes {
		p.log.Warnf("%s: %s", j.w.DisplayName(), n)
	}
	if j.title.Meta != nil {
		j.title.Meta.Review = append(j.title.Meta.Review, notes...)
	}
}
