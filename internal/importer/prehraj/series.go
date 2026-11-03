package prehraj

import (
	"fmt"
	"katalog/internal/importer/titles"
	"regexp"
	"sort"
	"strconv"
	"strings"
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
	Dub        bool     `json:"dub,omitempty" yaml:"dub,omitempty"`         // prefer and mark as dubbed
	Eps        string   `json:"eps,omitempty" yaml:"eps,omitempty"`         // series: the episode counts of the seasons ("26,26") or "auto" (default)
	MinMin     int      `json:"min_min,omitempty" yaml:"min_min,omitempty"` // film: the shortest recording in minutes (default 40); series: the shortest episode (default none)
}

// Found is the outcome of a search: the title for the catalog, the review report and the recordings whose images it needs
// (in the order of Meta.FilmIDs).
type Found struct {
	Title      titles.Title
	Report     string
	Recordings []Result
}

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
	return outTitle{Type: typ, Name: display, Description: w.Desc, Year: intPtr(w.Year), AgeMin: intPtr(w.Age),
		AudioLang: lang, IsDubbed: w.Dub, Tags: w.Tags, Collection: w.Collection}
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
	pool := map[string]Result{} // link -> recording
	collect := func(q string, pages int) error {
		rs, err := c.SearchPages(q, pages)
		if err != nil {
			return nil // a failed query only means fewer candidates
		}
		for _, r := range rs {
			if cf.MinMin > 0 && r.Dur < cf.MinMin*60 {
				continue
			}
			if cf.accepts(r.Title, names) {
				pool[r.URL] = r
			}
		}
		return nil
	}
	for _, n := range names {
		_ = collect(n, maxSearchPages) // a series has many recordings, the site lists only a few per page
	}
	collect1 := func(q string) error { return collect(q, 1) }
	// look up the missing episodes one by one; with -eps auto it stops after three consecutive misses
	const maxSeasons, maxEpisodes = 12, 300
	// some series have named episodes without any number ("Series - Episode name - CZ dabing"): then there is nothing to look up
	namedMode := !anyNumbered(pool) && len(namedEpisodes(pool, names, cf.Name)) >= 3
	for si := 0; si < maxSeasons && !namedMode; si++ {
		count := 0
		if si < len(expected) {
			count = expected[si]
		} else if !auto {
			break
		}
		misses, found := 0, 0
		for e := 1; e <= maxEpisodes && (count == 0 || e <= count); e++ {
			ep := Episode{si + 1, e}
			// with a given episode count every episode is queried (even a found one): copies with the episode name and more to choose from are added
			if !have(pool, ep) || (!auto && count > 0) {
				_ = collect1(fmt.Sprintf("%s S%02dE%02d", cf.Name, si+1, e))
			}
			// fallback query forms only when the SxExx marker is not used in the recordings at all (saves queries)
			if !have(pool, ep) && si == 0 && !usesSxE(pool) {
				_ = collect1(fmt.Sprintf("%s %d. díl", cf.Name, e))
				if !have(pool, ep) {
					_ = collect1(fmt.Sprintf("%s %d", cf.Name, e))
				}
			}
			if have(pool, ep) {
				found, misses = found+1, 0
			} else if misses++; count == 0 && misses >= 3 {
				break
			}
		}
		if count == 0 && found == 0 {
			break // a season without a single episode: the end
		}
	}
	if auto {
		expected = nil // the real count is derived from the found episodes
	}

	groups := map[Episode][]Result{}
	var unparsed []Result
	for _, r := range pool {
		if ep, ok := parseEpisode(r.Title); ok && !reBad.MatchString(r.Title) {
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
	t.Meta = &outMeta{Confidence: "high"}
	if namedMode {
		t.Meta.Review = append(t.Meta.Review, "díly nemají čísla v názvech, pořadí je podle abecedy; zkontroluj, že nechybí nebo nepřebývá díl")
	}
	var chosen []Result
	var report strings.Builder
	fmt.Fprintf(&report, "# %s: recordings chosen from prehraj.to\n\nThe choice is a heuristic (dubbing, quality, size, duration equal to the other copies). Review it.\n\n", cf.Name)
	seasons := map[int]*outSeason{}
	for _, k := range keys {
		ranked := rank(groups[k], cf.Dub)
		best := ranked[0]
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
		s.Episodes = append(s.Episodes, outEpisode{Number: k.Number, Name: name, URL: best.URL, RuntimeMin: minutes(best.Dur)})
		t.Meta.FilmIDs = append(t.Meta.FilmIDs, best.ID)
		if t.Meta.PosterID == 0 {
			t.Meta.PosterID = best.ID
		}
		chosen = append(chosen, best)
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
	missing := missingEpisodes(expected, groups)
	if len(missing) > 0 {
		t.Meta.Confidence = "low"
		t.Meta.Review = append(t.Meta.Review, "chybí díly: "+strings.Join(missing, ", "))
		fmt.Fprintf(&report, "## Missing episodes\n%s\n\n", strings.Join(missing, ", "))
	}
	if len(unparsed) > 0 {
		fmt.Fprintf(&report, "## Recordings without a recognized episode (not used)\n")
		for _, r := range unparsed {
			fmt.Fprintf(&report, "- %s  (%s)  %s\n", r.Title, fmtDur(r.Dur), r.URL)
		}
	}
	if len(keys) == 0 {
		return nil, fmt.Errorf("no episode of the series %q found", cf.Name)
	}
	if auto && len(keys) < 2 { // a single hit is most likely something else that only mentions the name ("Zdraví na talíři: Rumcajs")
		return nil, fmt.Errorf("only one episode of the series %q found (%s), probably not the series; give -eps to take it anyway", cf.Name, chosenTitle(groups, keys[0]))
	}
	return &Found{Title: t, Report: report.String(), Recordings: chosen}, nil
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

func have(pool map[string]Result, e Episode) bool {
	for _, r := range pool {
		if ep, ok := parseEpisode(r.Title); ok && ep == e && !reBad.MatchString(r.Title) {
			return true
		}
	}
	return false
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
	var all []Result // everything the searches returned, for the approximate pass
	for i, n := range names {
		if cf.Year > 0 && i == 0 {
			if rs, err := c.SearchPages(n+" "+strconv.Itoa(cf.Year), filmSearchPages); err == nil {
				addMatching(&cf, pool, rs, names, minMin, &rej)
				all = append(all, rs...)
			}
		}
		rs, err := c.SearchPages(n, filmSearchPages)
		if err != nil {
			return nil, err
		}
		addMatching(&cf, pool, rs, names, minMin, &rej)
		all = append(all, rs...)
	}
	approx := false
	if len(pool) == 0 { // nothing by name: accept a recording whose words are only spelled a little differently (Kiriku / Kirikou)
		for _, r := range all {
			if r.Dur >= minMin*60 && !reBad.MatchString(r.Title) && cf.acceptsApprox(r.Title, names) && cf.sameFilm(r.Title, names) {
				pool[r.URL], approx = r, true
			}
		}
	}
	var list []Result
	for _, r := range pool {
		list = append(list, r)
	}
	if len(list) == 0 {
		return nil, fmt.Errorf("film %q: nothing suitable found (%s; duration ≥ %d min; searched: %s)", cf.Name, rej, minMin, strings.Join(names, ", "))
	}
	ranked := rank(list, cf.Dub)
	best := ranked[0]
	t := cf.build("film")
	t.URL, t.RuntimeMin = best.URL, minutes(best.Dur)
	t.Meta = &outMeta{Confidence: "single", FilmIDs: []int{best.ID}, PosterID: best.ID}
	if approx {
		t.Meta.Review = append(t.Meta.Review, "the recording was matched by an approximate name, check that it is the right film")
	}
	if cf.Dub && !reDub.MatchString(best.Title) {
		t.Meta.Review = append(t.Meta.Review, "the chosen recording has no dubbing mark in its name, check the language")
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
	return &Found{Title: t, Report: rep.String(), Recordings: []Result{best}}, nil
}

// searchNames are the names to search for: the name and the other names, except an alternative of one short word
// ("Poli" for "Robocar Poli" would match "Na bitevním poli").
func searchNames(cf Want) []string {
	names := []string{cf.Name}
	for _, a := range cf.Aka {
		if w := words(a); len(w) == 1 && len([]rune(w[0])) < 5 {
			continue
		}
		names = append(names, a)
	}
	return names
}

// rejected counts why the search results of a film were not taken (to say so when nothing is found).
type rejected struct{ seen, short, bad, name int }

func (r rejected) String() string {
	return fmt.Sprintf("%d results, %d too short, %d trailers etc., %d with another name", r.seen, r.short, r.bad, r.name)
}

func addMatching(cf *Want, pool map[string]Result, rs []Result, names []string, minMin int, rej *rejected) {
	for _, r := range rs {
		rej.seen++
		switch {
		case r.Dur < minMin*60:
			rej.short++
		case reBad.MatchString(r.Title):
			rej.bad++
		case !cf.accepts(r.Title, names) || !cf.sameFilm(r.Title, names):
			rej.name++
		default:
			pool[r.URL] = r
		}
	}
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
		for _, y := range reYearIn.FindAllString(title, -1) {
			if n, _ := strconv.Atoi(y); n < c.Year-1 || n > c.Year+1 {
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
func anyNumbered(pool map[string]Result) bool {
	for _, r := range pool {
		if _, ok := parseEpisode(r.Title); ok && !reBad.MatchString(r.Title) {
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
		if _, ok := parseEpisode(r.Title); ok || reBad.MatchString(r.Title) || reCompilation.MatchString(r.Title) {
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
