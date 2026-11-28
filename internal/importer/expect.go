package importer

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"videosat/internal/model"
)

// episodeGaps compares the episodes that exist (have: season -> set of episode numbers) with how many the seasons should have
// (counts: the first element is season 1). It returns how many of the expected episodes exist, how many are expected, and the
// missing ones as "1x3-13, 2x1" (at most maxGapRanges ranges, then "…").
func episodeGaps(have map[int]map[int]bool, counts []int) (found, expected int, missing string) {
	type gap struct{ season, from, to int }
	var gaps []gap
	for i, n := range counts {
		season := i + 1
		expected += n
		for ep := 1; ep <= n; ep++ {
			if have[season][ep] {
				found++
				continue
			}
			if k := len(gaps) - 1; k >= 0 && gaps[k].season == season && gaps[k].to == ep-1 {
				gaps[k].to = ep
			} else {
				gaps = append(gaps, gap{season, ep, ep})
			}
		}
	}
	const maxGapRanges = 5
	var parts []string
	for i, g := range gaps {
		if i == maxGapRanges {
			parts = append(parts, "…")
			break
		}
		if g.from == g.to {
			parts = append(parts, fmt.Sprintf("%dx%d", g.season, g.from))
		} else {
			parts = append(parts, fmt.Sprintf("%dx%d-%d", g.season, g.from, g.to))
		}
	}
	return found, expected, strings.Join(parts, ", ")
}

// reEpisodeRange is the name of a recording of several episodes ("Díly 18–20").
var reEpisodeRange = regexp.MustCompile(`^Díly (\d+)–(\d+)$`)

// haveOf lists the episodes of a catalog title by season.
func haveOf(t model.Title) map[int]map[int]bool {
	have := map[int]map[int]bool{}
	for _, s := range t.Seasons {
		if have[s.Number] == nil {
			have[s.Number] = map[int]bool{}
		}
		for _, e := range s.Episodes {
			have[s.Number][e.Number] = true
			if m := reEpisodeRange.FindStringSubmatch(deref(e.Name)); m != nil { // one recording holds several episodes
				from, _ := strconv.Atoi(m[1])
				to, _ := strconv.Atoi(m[2])
				for n := from; n <= to && n-from < 20; n++ {
					have[s.Number][n] = true
				}
			}
		}
	}
	return have
}

// applyExpectation compares the episodes of a series in the catalog with how many a database says it has, so the list can
// show "34 of 69" and what is missing. Without an expectation (or for a film) nothing changes.
func applyExpectation(c *Coverage, t model.Title, w Wanted) {
	counts := w.ExpectedCounts()
	if t.Type != model.TypeSeries || len(counts) == 0 {
		return
	}
	found, expected, missing := episodeGaps(haveOf(t), counts)
	c.ExpectedEpisodes = expected
	if found == expected {
		return
	}
	// this says more than the plain "díly" that means no episodes at all
	kept := c.Missing[:0:0]
	for _, m := range c.Missing {
		if m != "díly" {
			kept = append(kept, m)
		}
	}
	c.Missing = append(kept, fmt.Sprintf("díly %d z %d (chybí %s)", found, expected, missing))
}

// expectNotes says how complete a found series is compared with the expectation (for the note of the import); a complete one has no note.
func expectNotes(j job) []string {
	counts := j.w.ExpectedCounts()
	if len(counts) == 0 || len(j.title.Seasons) == 0 {
		return nil
	}
	have := acceptedEpisodes(j.w.Accepted) // an episode the owner accepted as missing counts as present
	for _, s := range j.title.Seasons {
		if have[s.Number] == nil {
			have[s.Number] = map[int]bool{}
		}
		for _, e := range s.Episodes {
			have[s.Number][e.Number] = true
		}
	}
	found, expected, missing := episodeGaps(have, counts)
	if found == expected {
		return nil // everything is there: nothing to look at, so the import is not left in the queue for a check
	}
	return []string{fmt.Sprintf("found %d of %d expected episodes (missing %s)", found, expected, missing)}
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}
