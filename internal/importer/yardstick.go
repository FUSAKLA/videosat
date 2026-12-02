package importer

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	"videosat/internal/importer/serialzone"
	"videosat/internal/model"
)

// fillYardstick gives the search of a series the episode counts of its seasons and the usual length of an episode when the wanted
// entry lacks them: only an entry made from a link has them (FromLink), a reimport or a completion of a title made from the catalog
// does not, and without them the search neither knows where a season ends nor which recordings are too long or too short to be an
// episode. ČSFD (the page the title links to) is asked first, then TMDB, then SerialZone. The counts go to Expect, the yardstick, never to Eps (what
// is searched): a database may number the episodes otherwise than the recordings. Nothing changes when neither can be read.
func (p *Pipeline) fillYardstick(w *Wanted) {
	if w.Kind != "series" {
		return
	}
	from := "given"
	if len(w.ExpectedCounts()) == 0 || w.EpMin == 0 {
		from = p.yardstickFromDatabases(w)
	}
	if w.EpLen == 0 {
		w.EpLen = w.EpMin // the length a database gives, before the catalog has a say: it ranks the copies (a cut one last)
	}
	if have, ok := p.current(*w); ok && have.Type == model.TypeSeries {
		var why string
		w.Expect, w.EpMin, why = catalogYardstick(have, w.Expect, w.EpMin)
		if why != "" {
			from += ", " + why
		}
	}
	p.log.Debugf("%s: episode counts %v (%s), usual length %d min", w.DisplayName(), w.ExpectedCounts(), from, w.EpMin)
}

// yardstickFromDatabases fills what the entry lacks of the counts and the usual length from ČSFD, then from TMDB; it returns where the
// counts came from ("" when from neither).
func (p *Pipeline) yardstickFromDatabases(w *Wanted) (from string) {
	needCounts := len(w.ExpectedCounts()) == 0
	if csfdLink(w.Link) && p.csfd != nil {
		if show, err := p.csfd.Title(p.ctx, w.Link); err != nil {
			p.log.Warnf("%s: the episode counts on ČSFD: %v", w.DisplayName(), err)
		} else if show.Series {
			if needCounts {
				if counts := countsOf(seasonCounts(show.Seasons)); len(counts) > 0 {
					w.Expect, needCounts, from = counts, false, "ČSFD"
				} else if len(show.Seasons) == 0 && len(show.Episodes) > 0 { // one season, the episodes are listed on the page itself
					w.Expect, needCounts, from = []int{len(show.Episodes)}, false, "ČSFD"
				}
			}
			if w.EpMin == 0 && show.EpisodeMin > 0 {
				w.EpMin = show.EpisodeMin
			}
		}
	}
	if (needCounts || w.EpMin == 0) && w.TMDB > 0 {
		if client := p.tmdb.Load(); client != nil {
			if info, err := client.Lookup(p.ctx, true, w.TMDB); err != nil {
				p.log.Warnf("%s: the episode counts on TMDB: %v", w.DisplayName(), err)
			} else {
				if counts := tmdbSeasonCounts(info.Seasons); needCounts && len(counts) > 0 {
					w.Expect, from = counts, "TMDB"
				}
				if w.EpMin == 0 && info.EpisodeMin > 0 {
					w.EpMin = info.EpisodeMin
				}
			}
		}
	}
	if needCounts || w.EpMin == 0 { // neither knows: the list of SerialZone has the seasons, their episodes and their length
		if list, ok := p.serialZoneList(*w); ok {
			if counts := listCounts(list); needCounts && len(counts) > 0 {
				w.Expect, from = counts, "SerialZone"
			}
			if w.EpMin == 0 && list.EpisodeMin > 0 {
				w.EpMin = list.EpisodeMin
			}
		}
	}
	return from
}

// listCounts gives the episode counts of the seasons of a list of SerialZone (the highest number of each season), nil when the seasons
// are not numbered 1, 2, 3….
func listCounts(list serialzone.List) []int {
	last := map[int]int{}
	for _, e := range list.Episodes {
		last[e.Season] = max(last[e.Season], e.Number)
	}
	var counts []int
	for s := 1; s <= len(last); s++ {
		if last[s] == 0 {
			return nil
		}
		counts = append(counts, last[s])
	}
	return counts
}

// catalogYardstick fits the yardstick of a database to the title the catalog has, which the owner may have put together otherwise
// (two seasons of what a database calls one, compilations, halves of episodes). The usual length is the one of the title's episodes
// when they are all about as long (none is out of 0.6–1.6 times the median), and none when they are not; the counts of the database
// are kept only when it has as many seasons as the title. Measured on the catalog (the search benchmark): without it a reimport loses
// the episodes of the titles the owner shaped, with the database alone it loses the second season of Maxipes Fík and the
// compilations of Bořek stavitel.
func catalogYardstick(have model.Title, expect []int, epMin int) ([]int, int, string) {
	var lens []int
	seasons := 0
	for _, se := range have.Seasons {
		real := 0
		for _, e := range se.Episodes {
			if e.Missing() {
				continue
			}
			real++
			if e.RuntimeMin != nil && *e.RuntimeMin > 0 {
				lens = append(lens, *e.RuntimeMin)
			}
		}
		if real > 0 {
			seasons++
		}
	}
	var why []string
	if len(lens) > 0 {
		m := median(lens)
		if slices.Min(lens) < m*6/10 || slices.Max(lens) > m*16/10 {
			m = 0
		}
		if m != epMin {
			why = append(why, fmt.Sprintf("the length %d min from the catalog", m))
		}
		epMin = m
	}
	if seasons > 0 && len(expect) > 0 && len(expect) != seasons {
		why = append(why, fmt.Sprintf("the counts left out, the catalog has %d seasons", seasons))
		expect = nil
	}
	return expect, epMin, strings.Join(why, ", ")
}

// countsOf reads "7,6" (see seasonCounts); nil for "".
func countsOf(s string) []int {
	if s == "" {
		return nil
	}
	var out []int
	for _, part := range strings.Split(s, ",") {
		n, err := strconv.Atoi(part)
		if err != nil || n < 1 {
			return nil
		}
		out = append(out, n)
	}
	return out
}

// seasonsWithRecordings counts the seasons of a title that have an episode with a recording (not only names).
func seasonsWithRecordings(t model.Title) int {
	n := 0
	for _, se := range t.Seasons {
		for _, e := range se.Episodes {
			if !e.Missing() {
				n++
				break
			}
		}
	}
	return n
}
