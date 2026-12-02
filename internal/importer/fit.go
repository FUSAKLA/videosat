package importer

import (
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"videosat/internal/importer/prehraj"
	"videosat/internal/importer/titles"
	"videosat/internal/model"
)

// keepWhatFits trims a found series to what the title of the catalog can take, before anything is downloaded. Series are often put
// together by hand (a season of a few long compilations where ČSFD, TMDB and the recordings know many short episodes, an old and a
// new series mixed), so the number of an episode decides little:
//   - an episode of the catalog gets images only from the recording it links to (the same link), never from another one; one that has
//     all its images is dropped (nothing to add), and so is another copy of an episode the catalog has (nothing to do either);
//   - a new episode (a number the season does not have) goes only to a season that looks like the found one: no episode of it in the
//     catalog is much longer or shorter than the found episode of its number, or than the usual found episode (a compilation). A season
//     that does not, or a season the catalog does not have, gets nothing.
//
// What is left out and new is returned as notes for the owner; what the owner accepted earlier is left out without a note. A film
// keeps its recording only when the title lacks an image.
func keepWhatFits(j *job, have model.Title) (notes []string) {
	t := &j.title
	needTitleImages := !hasText(have.PosterFile) || !hasText(have.PreviewFile)
	posterID := 0
	if t.Meta != nil {
		posterID = t.Meta.PosterID
	}
	if have.Type != model.TypeSeries || t.Type != model.TypeSeries {
		if !needTitleImages {
			j.recs = nil
		}
		return nil
	}
	type key struct{ season, number int }
	foundLen := map[key]int{}      // the length of the found episodes, minutes
	foundSeason := map[int][]int{} // season -> lengths of its found episodes
	for _, se := range t.Seasons {
		for _, e := range se.Episodes {
			if e.RuntimeMin != nil && *e.RuntimeMin > 0 {
				foundLen[key{se.Number, e.Number}] = *e.RuntimeMin
				foundSeason[se.Number] = append(foundSeason[se.Number], *e.RuntimeMin)
			}
		}
	}
	byURL := map[string]model.Episode{}
	numbers := map[key]bool{}
	missingAt := map[key]bool{} // episodes known by name only: a found recording of one of them is welcome
	fits := map[int]bool{}      // season of the catalog -> it looks like the found one
	real := map[int]int{}       // season of the catalog -> how many of its episodes have a recording
	for _, se := range have.Seasons {
		fits[se.Number] = true
		usual := median(foundSeason[se.Number])
		for _, e := range se.Episodes {
			if e.Missing() {
				missingAt[key{se.Number, e.Number}] = true
				continue
			}
			byURL[e.URL] = e
			real[se.Number]++
			numbers[key{se.Number, e.Number}] = true
			if e.RuntimeMin == nil || *e.RuntimeMin <= 0 {
				continue
			}
			mine := *e.RuntimeMin
			if f, ok := foundLen[key{se.Number, e.Number}]; ok && !similarLength(mine, f) {
				fits[se.Number] = false
			} else if usual > 0 && !similarLength(mine, usual) {
				fits[se.Number] = false
			}
		}
	}
	counts := j.w.ExpectedCounts()
	var noSeason, handmade, videoKept, sameName []string
	var kept []titles.Season
	var ids []int
	var recs []prehraj.Result
	i := 0 // position in Meta.FilmIDs and j.recs, which follow the episodes
	for _, se := range t.Seasons {
		var eps []titles.Episode
		for _, e := range se.Episodes {
			pos := i
			i++
			filmID := 0
			if t.Meta != nil && pos < len(t.Meta.FilmIDs) {
				filmID = t.Meta.FilmIDs[pos]
			}
			c := code(se.Number, e.Number)
			keep := false
			// a new episode whose name the title has under another number is that episode (a release numbered through the seasons,
			// "15. Jak varili sipkovy caj" of the 3x02 of the title): not added again
			if _, inCatalog := byURL[e.URL]; !inCatalog && !numbers[key{se.Number, e.Number}] && !missingAt[key{se.Number, e.Number}] {
				if at := nameInTitle(have, e.Name); at != "" && at != c {
					sameName = append(sameName, c+"="+at)
					continue
				}
			}
			if _, known := fits[se.Number]; e.Compilation && known && real[se.Number] == 0 {
				keep = true // the season of the title has only names of episodes: the video of the whole season replaces them (see fillEpisodes)
			} else if e.Compilation && known {
				// the video of a whole season, and the title has the season with episodes of its own: they are not replaced here
				videoKept = append(videoKept, strconv.Itoa(se.Number))
			} else if missingAt[key{se.Number, e.Number}] && e.URL != "" { // the recording of an episode the catalog only knows by name
				keep = true
			} else if cur, ok := byURL[e.URL]; ok { // the episode is in the catalog: only its images can be added
				keep = !hasText(cur.PosterFile) || (!hasText(cur.PreviewFile) && model.SourceOf(cur.URL) != "dafilms")
				if keep && !numbers[key{se.Number, e.Number}] {
					keep = false // the catalog has it under another number: Fill matches by number, so it is left alone
				}
			} else if numbers[key{se.Number, e.Number}] {
				// another copy of an episode the catalog has: nothing to do
			} else if ok, known := fits[se.Number]; !known {
				if se.Number >= 1 && se.Number <= len(counts) {
					keep = true // a season a database knows and the title has not: it is added
				} else if !slices.Contains(j.w.Accepted, c) {
					noSeason = append(noSeason, c)
				}
			} else if !ok {
				if !slices.Contains(j.w.Accepted, c) {
					handmade = append(handmade, c)
				}
			} else {
				keep = true // a new episode of a season that looks like the found one
			}
			if !keep && !(needTitleImages && filmID != 0 && filmID == posterID) {
				continue
			}
			if !keep { // only the source of the title's image: no episode is made of it
				e.URL = ""
			}
			eps = append(eps, e)
			ids = append(ids, filmID)
			if pos < len(j.recs) {
				recs = append(recs, j.recs[pos])
			}
		}
		if len(eps) > 0 {
			kept = append(kept, titles.Season{Number: se.Number, Episodes: eps})
		}
	}
	t.Seasons, j.recs = dropUnlinked(kept, &ids, recs)
	if t.Meta != nil {
		t.Meta.FilmIDs = ids
	}
	if len(noSeason) > 0 {
		notes = append(notes, "found, but the catalog does not have their season, not added: "+strings.Join(noSeason, ", "))
	}
	if len(videoKept) > 0 {
		notes = append(notes, "season "+strings.Join(videoKept, ", ")+": found the video of the whole season, the title has the season with its own episodes, not replaced (a reimport replaces it when they are incomplete)")
	}
	if len(sameName) > 0 {
		j.info = append(j.info, "found under another number, the title has them already (by their names), not added: "+strings.Join(sameName, ", "))
	}
	if len(handmade) > 0 {
		notes = append(notes, "found, but their season in the catalog has episodes of another length (compilations, put together by hand?), not added: "+strings.Join(handmade, ", "))
	}
	return notes
}

// similarLength tells whether two lengths (minutes) can be the same episode: within 0.6–1.6 times (as the search takes an episode).
func similarLength(a, b int) bool {
	return float64(a) >= 0.6*float64(b) && float64(a) <= 1.6*float64(b)
}

func median(xs []int) int {
	if len(xs) == 0 {
		return 0
	}
	s := slices.Clone(xs)
	slices.Sort(s)
	return s[len(s)/2]
}

// withoutWhatTheTitleHas drops from the notes of an import the missing episodes the title of the catalog has (a search that did not find
// an episode again says nothing about a title that has it): from "chybí díly: …" and from "… (missing …)"; a note left empty goes.
func withoutWhatTheTitleHas(notes []string, have model.Title) []string {
	present := map[string]bool{}
	for _, se := range have.Seasons {
		for _, e := range se.Episodes {
			present[code(se.Number, e.Number)] = true
		}
	}
	var out []string
	for _, n := range notes {
		if m := reNumberedNote.FindStringSubmatch(n); m != nil && strings.HasPrefix(n, "episode ") {
			if mm := reCode.FindStringSubmatch(m[1]); mm != nil {
				se, _ := strconv.Atoi(mm[1])
				ep, _ := strconv.Atoi(mm[2])
				if present[code(se, ep)] {
					continue // numbered above what a database has, but the title has it already
				}
			}
		}
		n2, keep := n, true
		for _, re := range []*regexp.Regexp{reMissingList, reMissingParen} {
			n2 = re.ReplaceAllStringFunc(n2, func(m string) string {
				sub := re.FindStringSubmatch(m)
				var left []string
				for _, c := range reCode.FindAllString(sub[2], -1) {
					if mm := reCode.FindStringSubmatch(c); mm != nil {
						se, _ := strconv.Atoi(mm[1])
						ep, _ := strconv.Atoi(mm[2])
						if !present[code(se, ep)] {
							left = append(left, code(se, ep))
						}
					}
				}
				if len(left) == 0 {
					keep = false
					return ""
				}
				return sub[1] + strings.Join(left, ", ") + sub[3]
			})
		}
		if keep {
			out = append(out, n2)
		}
	}
	return out
}

var (
	reMissingList  = regexp.MustCompile(`(chybí díly: )([^;]*)()`)
	reMissingParen = regexp.MustCompile(`(\(missing )([^)]*)(\))`)
)

// dropUnlinked takes the episodes that only carried the image of the title (no link) out of the seasons, but keeps their recording,
// so the image is downloaded; the film ids then follow the episodes that stay, and the image is looked up by PosterID alone.
func dropUnlinked(seasons []titles.Season, ids *[]int, recs []prehraj.Result) ([]titles.Season, []prehraj.Result) {
	var out []titles.Season
	var keptIDs []int
	i := 0
	for _, se := range seasons {
		var eps []titles.Episode
		for _, e := range se.Episodes {
			if e.URL != "" {
				eps = append(eps, e)
				keptIDs = append(keptIDs, (*ids)[i])
			}
			i++
		}
		if len(eps) > 0 {
			out = append(out, titles.Season{Number: se.Number, Episodes: eps})
		}
	}
	*ids = keptIDs
	return out, recs
}

// sameEpisodeName tells whether two names of episodes are the same episode: the same words (without diacritics, the numbers before the
// name left out), or the words of the shorter one all in the longer one ("15. Jak varili sipkovy caj" of "Jak Křemílek a Vochomůrka
// vařili šípkový čaj"). A short name (fewer than three words) has to be the same: two words are in many names.
func sameEpisodeName(a, b string) bool {
	wa, wb := epNameWords(a), epNameWords(b)
	if len(wa) == 0 || len(wb) == 0 {
		return false
	}
	if strings.Join(wa, " ") == strings.Join(wb, " ") {
		return true
	}
	if len(wa) > len(wb) {
		wa, wb = wb, wa
	}
	if len(wa) < 3 {
		return false
	}
	set := map[string]bool{}
	for _, w := range wb {
		set[w] = true
	}
	for _, w := range wa {
		if !set[w] {
			return false
		}
	}
	return true
}

// epNameWords are the words of a name of an episode without diacritics, the numbers before it left out ("15.", "Díl 3").
func epNameWords(name string) []string {
	ws := strings.FieldsFunc(prehraj.Fold(name), func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) })
	for len(ws) > 0 && (isNumber(ws[0]) || ws[0] == "dil") {
		ws = ws[1:]
	}
	return ws
}

func isNumber(s string) bool {
	_, err := strconv.Atoi(s)
	return err == nil
}

// nameInTitle returns the code of the episode of the title (with a recording, or known by name) that has the name, "" when none has.
func nameInTitle(have model.Title, name string) string {
	if fallbackName(name) {
		return ""
	}
	for _, se := range have.Seasons {
		for _, e := range se.Episodes {
			if e.Name != nil && !fallbackName(*e.Name) && sameEpisodeName(*e.Name, name) {
				return code(se.Number, e.Number)
			}
		}
	}
	return ""
}
