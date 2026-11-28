package dafilms

import (
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"videosat/internal/importer/titles"
)

// The catalog structures are shared with the other sources.
type (
	Episode = titles.Episode
	Season  = titles.Season
	Meta    = titles.Meta
	Title   = titles.Title
)

var (
	reColon    = regexp.MustCompile(`^(.+?)\s*[:–—]\s+(.+)$`)
	reTrailNum = regexp.MustCompile(`^(.+?)\s+(\d{1,4})$`)
	reDil      = regexp.MustCompile(`(?i)\b(?:díl|dil|epizoda|část|cast)\s*(\d{1,4})\b`)
)

type member struct {
	f      Film
	epNum  int // 0 = unknown
	epName string
}

type bucket struct {
	key        string
	display    string
	confidence string
	members    []member
}

// splitTitle splits a name into the series base and the episode number/name.
func splitTitle(name string) (base string, ep member) {
	ep.epName = name
	if m := reColon.FindStringSubmatch(name); m != nil {
		base = strings.TrimSpace(m[1])
		ep.epName = strings.TrimSpace(m[2])
		if d := reDil.FindStringSubmatch(m[2]); d != nil {
			ep.epNum, _ = strconv.Atoi(d[1])
		}
		return
	}
	if m := reTrailNum.FindStringSubmatch(name); m != nil {
		base = strings.TrimSpace(m[1])
		ep.epNum, _ = strconv.Atoi(m[2])
		ep.epName = "Díl " + m[2]
		return
	}
	return name, ep
}

// DefaultMinSeries is the smallest number of episodes for a group of the same name to be a series (more than 3).
// Smaller groups (e.g. the two films "Ovečka Shaun ve filmu" and "Farmageddon") stay standalone films.
const DefaultMinSeries = 4

// GroupFilms clusters films into series by a common part of the name; a group with fewer than minSeries episodes
// falls apart into standalone films. overrides: film ID -> series name (such a series is created
// always); an empty string = a standalone film.
func GroupFilms(films []Film, overrides map[int]string, minSeries int) []Title {
	byKey := map[string]*bucket{}
	var order []string
	add := func(key, display, conf string, m member) {
		b := byKey[key]
		if b == nil {
			b = &bucket{key: key, display: display, confidence: conf}
			byKey[key] = b
			order = append(order, key)
		}
		b.members = append(b.members, m)
	}

	var singles []Film
	for _, f := range films {
		if f.Skipped != "" {
			continue
		}
		if ov, ok := overrides[f.ID]; ok {
			if ov == "" {
				singles = append(singles, f)
				continue
			}
			_, m := splitTitle(f.Name)
			m.f = f
			add("ov:"+fold(ov), ov, "high", m)
			continue
		}
		base, m := splitTitle(f.Name)
		m.f = f
		add("b:"+fold(base), base, "high", m)
	}

	// Standalone films (a single member of a group) we try to join by a common word prefix.
	var lone []*bucket
	var finalOrder []string
	for _, k := range order {
		b := byKey[k]
		if len(b.members) == 1 && !strings.HasPrefix(k, "ov:") {
			lone = append(lone, b)
		} else {
			finalOrder = append(finalOrder, k)
		}
	}
	for _, f := range singles {
		b := &bucket{key: "s:" + strconv.Itoa(f.ID), display: f.Name, confidence: "single", members: []member{{f: f, epName: f.Name}}}
		byKey[b.key] = b
		finalOrder = append(finalOrder, b.key)
	}
	for _, grp := range prefixClusters(lone) {
		if len(grp) == 1 {
			grp[0].confidence = "single"
			finalOrder = append(finalOrder, grp[0].key)
			continue
		}
		prefix := commonWordPrefix(grp)
		nb := &bucket{key: "p:" + fold(prefix), display: prefix, confidence: "low"}
		for _, b := range grp {
			nb.members = append(nb.members, b.members...)
		}
		byKey[nb.key] = nb
		finalOrder = append(finalOrder, nb.key)
	}

	var out []Title
	for _, k := range finalOrder {
		b := byKey[k]
		if len(b.members) > 1 && len(b.members) < minSeries && !strings.HasPrefix(k, "ov:") {
			for _, m := range b.members { // a group too small: standalone films
				out = append(out, buildTitle(&bucket{key: "s:" + strconv.Itoa(m.f.ID), display: m.f.Name, confidence: "single",
					members: []member{{f: m.f, epName: m.f.Name}}}))
			}
			continue
		}
		out = append(out, buildTitle(b))
	}
	sort.SliceStable(out, func(i, j int) bool { return fold(out[i].Name) < fold(out[j].Name) })
	return out
}

func words(s string) []string { return strings.Fields(fold(s)) }

// prefixClusters joins buckets that share at least two words or one
// word longer than 4 characters (e.g. "Krtek ...") at the beginning of the name.
func prefixClusters(bs []*bucket) [][]*bucket {
	used := make([]bool, len(bs))
	var out [][]*bucket
	for i := range bs {
		if used[i] {
			continue
		}
		grp := []*bucket{bs[i]}
		used[i] = true
		for j := i + 1; j < len(bs); j++ {
			if used[j] {
				continue
			}
			if sharedPrefixLen(words(bs[i].display), words(bs[j].display)) > 0 {
				grp = append(grp, bs[j])
				used[j] = true
			}
		}
		out = append(out, grp)
	}
	return out
}

// sharedPrefixLen returns the number of common leading words if it is enough; otherwise 0.
func sharedPrefixLen(a, b []string) int {
	n := 0
	for n < len(a) && n < len(b) && a[n] == b[n] {
		n++
	}
	if n >= 2 || n == 1 && len([]rune(a[0])) >= 5 {
		return n
	}
	return 0
}

func commonWordPrefix(grp []*bucket) string {
	first := strings.Fields(grp[0].display)
	n := len(first)
	for _, b := range grp[1:] {
		w := strings.Fields(b.display)
		k := 0
		for k < n && k < len(w) && fold(first[k]) == fold(w[k]) {
			k++
		}
		n = k
	}
	// Dangling conjunctions and prepositions at the end ("Krtek a") do not belong to the series name.
	for n > 1 && connectors[fold(first[n-1])] {
		n--
	}
	return strings.Join(first[:n], " ")
}

var connectors = map[string]bool{
	"a": true, "i": true, "v": true, "ve": true, "s": true, "se": true, "z": true, "ze": true,
	"k": true, "ke": true, "na": true, "o": true, "u": true, "do": true, "od": true, "pro": true,
	"the": true, "and": true, "of": true,
}

func ptr(n int) *int {
	if n == 0 {
		return nil
	}
	return &n
}

func clip(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n])
}

func buildTitle(b *bucket) Title {
	ms := b.members
	if len(ms) == 1 {
		f := ms[0].f
		t := Title{
			Type: "film", Name: clip(f.Name, 200), Description: clip(f.Description, 2000),
			Year: ptr(f.Year), AgeMin: agePtr(f.AgeMin), AudioLang: f.AudioLang, URL: f.URL,
			RuntimeMin: ptr(f.RuntimeMin), Tags: genreTags(f), Director: clip(strings.Join(f.Directors, ", "), 200),
			Meta: &Meta{Confidence: "single", FilmIDs: []int{f.ID}, PosterID: f.ID, Review: f.Review},
		}
		return t
	}

	// Episode order: by the number in the name, otherwise naturally by name.
	numbered := true
	seen := map[int]bool{}
	for _, m := range ms {
		if m.epNum == 0 || seen[m.epNum] {
			numbered = false
			break
		}
		seen[m.epNum] = true
	}
	sort.SliceStable(ms, func(i, j int) bool {
		if numbered {
			return ms[i].epNum < ms[j].epNum
		}
		return naturalLess(ms[i].f.Name, ms[j].f.Name)
	})

	t := Title{Type: "series", Name: clip(b.display, 200), Meta: &Meta{Confidence: b.confidence}}
	season := Season{Number: 1}
	year, age := 0, 0
	langs := map[string]int{}
	missing := map[string]int{}
	for i, m := range ms {
		f := m.f
		ep := Episode{Name: clip(m.epName, 200), URL: f.URL, RuntimeMin: ptr(f.RuntimeMin)}
		if numbered {
			ep.Number = m.epNum
		} else {
			ep.Number = i + 1
		}
		season.Episodes = append(season.Episodes, ep)
		t.Meta.FilmIDs = append(t.Meta.FilmIDs, f.ID)
		for _, field := range f.Review {
			missing[field]++
		}
		if f.Year != 0 && (year == 0 || f.Year < year) {
			year = f.Year
		}
		if f.AgeMin != 0 && (age == 0 || f.AgeMin < age) {
			age = f.AgeMin
		}
		if f.AudioLang != "" {
			langs[f.AudioLang]++
		}
		if t.Description == "" && f.Description != "" {
			t.Description = clip(f.Description, 2000)
		}
		if t.Director == "" && len(f.Directors) > 0 {
			t.Director = clip(strings.Join(f.Directors, ", "), 200)
		}
		if t.Meta.PosterID == 0 && f.ImageURL != "" {
			t.Meta.PosterID = f.ID
		}
	}
	t.Seasons = []Season{season}
	t.Meta.Review = append(t.Meta.Review, missingNotes(missing)...)
	for _, m := range ms {
		t.Tags = append(t.Tags, genreTags(m.f)...)
	}
	t.Tags = uniqueStrings(t.Tags)
	t.Year, t.AgeMin = ptr(year), agePtr(age)
	best, bn := "", 0
	for l, n := range langs {
		if n > bn || n == bn && l < best {
			best, bn = l, n
		}
	}
	t.AudioLang = best
	if b.confidence == "low" {
		t.Meta.Review = append(t.Meta.Review, "grouping")
	}
	return t
}

func agePtr(n int) *int { return ptr(n) }

// missingNotes turns the per-episode "field not found" marks into one note per field ("24× audio_lang not found").
func missingNotes(counts map[string]int) []string {
	var out []string
	for field, n := range counts {
		out = append(out, fmt.Sprintf("%d× %s not found", n, field))
	}
	sort.Strings(out)
	return out
}

var reDigits = regexp.MustCompile(`\d+`)

// naturalLess compares names so that "Díl 2" goes before "Díl 10".
func naturalLess(a, b string) bool {
	a, b = fold(a), fold(b)
	for a != "" && b != "" {
		la, lb := reDigits.FindStringIndex(a), reDigits.FindStringIndex(b)
		if la == nil || lb == nil || la[0] != 0 || lb[0] != 0 {
			break
		}
		na, _ := strconv.Atoi(a[:la[1]])
		nb, _ := strconv.Atoi(b[:lb[1]])
		if na != nb {
			return na < nb
		}
		a, b = a[la[1]:], b[lb[1]:]
	}
	// a non-numeric part: compare by the numbers inside
	ia, ib := reDigits.FindStringIndex(a), reDigits.FindStringIndex(b)
	if ia != nil && ib != nil && ia[0] == ib[0] && a[:ia[0]] == b[:ib[0]] {
		na, _ := strconv.Atoi(a[ia[0]:ia[1]])
		nb, _ := strconv.Atoi(b[ib[0]:ib[1]])
		if na != nb {
			return na < nb
		}
	}
	return a < b
}

func uniqueStrings(s []string) []string {
	var out []string
	for _, v := range s {
		out = appendUnique(out, v)
	}
	return out
}
