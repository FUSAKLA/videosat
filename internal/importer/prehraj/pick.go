package prehraj

import (
	"fmt"
	"math"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"unicode"
)

var foldMap = strings.NewReplacer(
	"á", "a", "ä", "a", "č", "c", "ď", "d", "é", "e", "ě", "e", "ë", "e", "í", "i", "ľ", "l", "ĺ", "l",
	"ň", "n", "ó", "o", "ö", "o", "ô", "o", "ř", "r", "š", "s", "ť", "t", "ú", "u", "ů", "u", "ü", "u",
	"ý", "y", "ž", "z",
)

// fold: lowercase without Czech diacritics (for searching and comparing names).
func fold(s string) string { return foldMap.Replace(strings.ToLower(s)) }

var (
	reSxE       = regexp.MustCompile(`(?i)\bs(\d{1,2})\s*e(\d{1,3})\b`)
	reSxEParen  = regexp.MustCompile(`(?i)\bs(\d{1,2})\s*e\s*\((\d{1,3})\)`) // "Mumínci S02E (2)"
	reTitleN    = regexp.MustCompile(`(?i)[._ -]title\s?(\d{1,3})\b`)        // DVD tracks: "41-Vydrysek-Ocem-zpiva-reka.Title13"
	reNxM       = regexp.MustCompile(`\b(\d{1,2})x(\d{1,3})\b`)
	reDil       = regexp.MustCompile(`(?i)\b(\d{1,3})\.\s*díl\b|\bdíl\s*(\d{1,3})\b`)
	reLeadNum   = regexp.MustCompile(`^\s*\(?(\d{1,3})\)?\s*(?:[.\-–)]\s|\.\p{L})`)
	reLeadStrip = regexp.MustCompile(`^\s*\(?\d{1,3}\)?\s*[.\-–)]\s*`)
	reTrailYear = regexp.MustCompile(`\s+(?:19|20)\d{2}$`)
	reParenNum  = regexp.MustCompile(`\((\d{1,3})\)`)
	reNoise     = regexp.MustCompile(`(?i)(?:x26[45]|xvid)[ -]+[A-Za-z]+\b|\b(s\d{1,2}\s*e\d{1,3}|\d{1,2}x\d{1,3}|\d{3,4}p|cs|cz|czech|dabing|dab|dvbt|dvb-t|hd|hdtv|avi|mpg|mp4|mkv|romin|webrip|dvdrip|tv[ _.-]?seri[aá]l|tvrip|x26[45]|h\.?26[45]|xvid|divx|blu-?ray|brrip|bdrip|czdab|dd\d(?:[ .]\d)?|\d{3,4}x\d{3,4}|by\s+ugare)\b|\(romin\)|\[[^\]]*\]|_`)
	reDub       = regexp.MustCompile(`(?i)\b(cs|cz|dabing|dab|cesky|česky)\b|cz[ _-]?dab|dvbt_cz`)
	reQuality   = regexp.MustCompile(`(?i)\b(\d{3,4})p\b`)
	reDots      = regexp.MustCompile(`(\p{L})\.(\p{L})`)
	reLeadTag   = regexp.MustCompile(`(?i)^\s*(?:cz|cs|czech)[ ._-]+`)
	// reNotEpisode: a recording that holds a whole series or a feature film, never one episode of it.
	reNotEpisode = regexp.MustCompile(`(?i)\bkomplet\b|\bcel[áa] s[ée]rie\b|\bcela serie\b|\b\d+\s*d[ií]l[uů]\b|\bthe movie\b|\beiga\b`)
	reBad        = regexp.MustCompile(`(?i)\b(trailer|upoutávka|upoutavka|ukázka|ukazka|sample|making of|rozhovor|kompletní|kompletni|všechny díly|vsechny dily|řada|horor|thriller|erotický|erotika|porno)\b`)
)

// Episode is a recognized episode (season 0 = unknown).
type Episode struct {
	Season, Number int
}

// parseEpisode recognizes the season and episode number from a recording name.
func parseEpisode(title string) (Episode, bool) {
	if m := reSxE.FindStringSubmatch(title); m != nil {
		return Episode{atoi(m[1]), atoi(m[2])}, true
	}
	if m := reSxEParen.FindStringSubmatch(title); m != nil {
		return Episode{atoi(m[1]), atoi(m[2])}, true
	}
	if m := reNxM.FindStringSubmatch(title); m != nil {
		return Episode{atoi(m[1]), atoi(m[2])}, true
	}
	if m := reDil.FindStringSubmatch(title); m != nil {
		n := m[1]
		if n == "" {
			n = m[2]
		}
		return Episode{1, atoi(n)}, true
	}
	if m := reTitleN.FindStringSubmatch(title); m != nil {
		return Episode{1, atoi(m[1])}, true
	}
	if m := reLeadNum.FindStringSubmatch(title); m != nil {
		return Episode{1, atoi(m[1])}, true
	}
	if m := reParenNum.FindStringSubmatch(title); m != nil {
		return Episode{1, atoi(m[1])}, true
	}
	return Episode{}, false
}

func atoi(s string) int { n, _ := strconv.Atoi(s); return n }

// matchesName checks that all words of the searched name are in the recording name.
func matchesName(name, title string) bool {
	t := fold(title)
	// punctuation is not part of a word: "Mimoni: Padouch" must match "Mimoni - Padouch přichází"
	for _, w := range strings.FieldsFunc(fold(name), func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) }) {
		if !strings.Contains(t, w) {
			return false
		}
	}
	return true
}

var smallWords = map[string]bool{"a": true, "i": true, "o": true, "u": true, "s": true, "v": true, "z": true, "k": true, "na": true, "do": true,
	"se": true, "si": true, "je": true, "ve": true, "ze": true, "po": true, "pro": true, "za": true, "od": true, "ke": true, "to": true, "že": true,
	"aby": true, "jak": true, "ale": true, "nebo": true}

// sentenceCase fixes "Every Word Capitalized" (common in recording names): conjunctions and prepositions are lowered.
func sentenceCase(s string) string {
	words := strings.Fields(s)
	if len(words) < 3 {
		return s
	}
	for _, w := range words {
		if r := []rune(w); len(r) > 0 && !(r[0] >= 'A' && r[0] <= 'Z' || strings.ContainsRune("ÁČĎÉĚÍŇÓŘŠŤÚŮÝŽ", r[0])) && len(r) > 2 {
			return s // already written naturally
		}
	}
	for i, w := range words {
		if i > 0 && smallWords[strings.ToLower(w)] {
			words[i] = strings.ToLower(w)
		}
	}
	return strings.Join(words, " ")
}

// hasRealName says whether the episode name is not just the fallback "Díl N".
func hasRealName(name string, ep Episode) bool { return name != fmt.Sprintf("Díl %d", ep.Number) }

func isPunct(w string) bool { return strings.Trim(w, "-–—.:,_") == "" }

// episodeName removes from the recording name the series name (any of the phrases in phrases, only from the start),
// episode numbers and technical markers; the rest is the episode name.
func episodeName(phrases []string, title string, ep Episode) string {
	s := reLeadStrip.ReplaceAllString(reLeadTag.ReplaceAllString(title, ""), "")
	if !strings.Contains(s, " ") && strings.Count(s, ".") >= 2 { // "Jak.Mach.A.Sebestova.1998": dots instead of spaces
		s = strings.ReplaceAll(s, ".", " ")
	}
	if !strings.Contains(s, " ") && strings.Count(s, "-") >= 2 { // "Vydrysek-Ocem-zpiva-reka.Title13": hyphens instead of spaces
		s = strings.NewReplacer("-", " ", ".", " ").Replace(s)
	}
	s = reDots.ReplaceAllString(reDots.ReplaceAllString(s, "$1 $2"), "$1 $2") // "Mikulášovy.patálie.Válka": dots between words
	part := ""
	if m := reTitleN.FindStringSubmatch(s); m != nil { // a DVD track: all have the same name, the number tells them apart
		part, s = " (část "+strconv.Itoa(atoi(m[1]))+")", reTitleN.ReplaceAllString(s, " ")
	}
	for _, ph := range phrases { // "Čarodějné-pohádky-" (spaces replaced by hyphens) -> "Čarodějné pohádky "
		if h := strings.ReplaceAll(ph, " ", "-"); h != ph {
			s = regexp.MustCompile(`(?i)`+regexp.QuoteMeta(h)).ReplaceAllString(s, ph+" ")
		}
	}
	var words []string
	for _, w := range strings.Fields(s) {
		if w = strings.TrimLeft(w, "."); !isPunct(w) {
			words = append(words, w)
		}
	}
	best := 0
	for _, ph := range phrases {
		var pw []string
		for _, w := range strings.Fields(ph) {
			if !isPunct(w) {
				pw = append(pw, w)
			}
		}
		i := 0
		for ; i < len(words) && i < len(pw) && fold(strings.Trim(words[i], ".:,-")) == fold(strings.Trim(pw[i], ".:,-")); i++ {
		}
		if i == len(pw) && i > best {
			best = i
		}
	}
	s = strings.Join(words[best:], " ")
	s = reSxE.ReplaceAllString(s, " ")
	s = reNxM.ReplaceAllString(s, " ")
	s = reDil.ReplaceAllString(s, " ")
	s = reParenNum.ReplaceAllString(s, " ")
	s = reNoise.ReplaceAllString(s, " ")
	s = strings.Join(strings.Fields(s), " ")
	s = strings.Trim(s, " -–.()[]:,")
	if t := reTrailYear.ReplaceAllString(s, ""); t != "" {
		s = t
	}
	if s == "" || regexp.MustCompile(`^\d+$`).MatchString(s) {
		return fmt.Sprintf("Díl %d", ep.Number)
	}
	return sentenceCase(s) + part
}

// score rates a candidate: quality, dubbing, size (a quality proxy) and agreement with the median duration.
func score(r Result, medianSec int, wantDub bool) float64 {
	s := math.Log10(math.Max(r.MB, 1))
	if m := reQuality.FindStringSubmatch(r.Title); m != nil {
		switch atoi(m[1]) {
		case 1080, 1440, 2160:
			s += 1.5
		case 720:
			s += 1
		}
	}
	if wantDub && reDub.MatchString(r.Title) {
		s += 3
	}
	if medianSec > 0 {
		dev := math.Abs(float64(r.Dur-medianSec)) / float64(medianSec)
		if dev > 0.25 {
			s -= 5 // a duration different from the other copies: probably another cut or a mistake
		}
	}
	if reBad.MatchString(r.Title) {
		s -= 10
	}
	return s
}

func medianDur(rs []Result) int {
	var d []int
	for _, r := range rs {
		if r.Dur > 0 {
			d = append(d, r.Dur)
		}
	}
	if len(d) == 0 {
		return 0
	}
	sort.Ints(d)
	return d[len(d)/2]
}

// best picks the best candidate; it returns the ranked list (best first).
func rank(rs []Result, wantDub bool) []Result {
	med := medianDur(rs)
	out := append([]Result(nil), rs...)
	sort.SliceStable(out, func(i, j int) bool { return score(out[i], med, wantDub) > score(out[j], med, wantDub) })
	return out
}

var reYearIn = regexp.MustCompile(`\b(?:19|20)\d{2}\b`)

// words splits a folded name into words (letters and digits only).
func words(s string) []string {
	return strings.FieldsFunc(fold(s), func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) })
}

// matchesNameApprox is matchesName where a word of 5+ letters may differ by one letter (8+ letters: two) from a word of the recording.
// Short words and numbers must be the same, so "Auta 2" does not match "Auta 3".
func matchesNameApprox(name, title string) bool {
	tw := words(title)
	for _, w := range words(name) {
		ok := false
		for _, x := range tw {
			if x == w || (len([]rune(w)) >= 5 && editDistance(w, x) <= maxEdits(w)) {
				ok = true
				break
			}
		}
		if !ok {
			return false
		}
	}
	return true
}

func maxEdits(w string) int {
	if len([]rune(w)) >= 8 {
		return 2
	}
	return 1
}

// editDistance is the Levenshtein distance of two words.
func editDistance(a, b string) int {
	ra, rb := []rune(a), []rune(b)
	prev := make([]int, len(rb)+1)
	for j := range prev {
		prev[j] = j
	}
	for i := 1; i <= len(ra); i++ {
		cur := make([]int, len(rb)+1)
		cur[0] = i
		for j := 1; j <= len(rb); j++ {
			cost := 1
			if ra[i-1] == rb[j-1] {
				cost = 0
			}
			cur[j] = min(prev[j]+1, cur[j-1]+1, prev[j-1]+cost)
		}
		prev = cur
	}
	return prev[len(rb)]
}

// reSlugName matches a name that is a leftover of a file name made of lower-case words and hyphens, cut by a bracket
// ("o-hajnem-robatkovi) 13 jak se pan kotrc").
var reSlugName = regexp.MustCompile(`^[a-z][a-z0-9 -]*\)`)

// LooksLikeFileName tells whether an episode name is a leftover of a file name (a codec, a language mark, an uploader, a
// resolution…) and not a name of the episode.
func LooksLikeFileName(name string) bool {
	return reNoise.MatchString(name) || reSlugName.MatchString(name)
}

// EpisodeCode reads "S01E03" or "1x03" from a recording name or a link: the season and the number of the episode.
func EpisodeCode(s string) (season, number int, ok bool) {
	if m := reSxE.FindStringSubmatch(s); m != nil {
		return atoi(m[1]), atoi(m[2]), true
	}
	if m := reNxM.FindStringSubmatch(s); m != nil {
		return atoi(m[1]), atoi(m[2]), true
	}
	return 0, 0, false
}
