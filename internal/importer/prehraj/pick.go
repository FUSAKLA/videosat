package prehraj

import (
	"fmt"
	"math"
	"regexp"
	"slices"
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

// Fold is the name in lower case without diacritics, for comparing names.
func Fold(s string) string { return fold(s) }

var (
	reSxE       = regexp.MustCompile(`(?i)(?:^|[^\p{L}\p{N}])s(\d{1,2})[\s._]{0,2}e(\d{1,3})(?:[^\p{L}\p{N}]|$)`)
	reSxEParen  = regexp.MustCompile(`(?i)\bs(\d{1,2})\s*e\s*\((\d{1,3})\)`) // "Mumínci S02E (2)"
	reHashNum   = regexp.MustCompile(`(?:^|\s)#\s?(\d{1,3})\b`)              // "Méďové na cestách #10"
	reTitleN    = regexp.MustCompile(`(?i)[._ -]title\s?(\d{1,3})\b`)        // DVD tracks: "41-Vydrysek-Ocem-zpiva-reka.Title13"
	reNxM       = regexp.MustCompile(`(?:^|[^\p{L}\p{N}])(\d{1,2})x(\d{1,3})(?:[^\p{L}\p{N}]|$)`)
	reDil       = regexp.MustCompile(`(?i)\b(\d{1,3})\.\s*díl\b|\bdíl\s*(\d{1,3})\b`)
	reLeadNum   = regexp.MustCompile(`^\s*\(?(\d{1,3})\)?\s*(?:[.\-–)]\s|\.\p{L})`)
	reLeadStrip = regexp.MustCompile(`^\s*\(?\d{1,3}\)?\s*[.\-–)]\s*`)
	reTrailYear = regexp.MustCompile(`\s+(?:19|20)\d{2}$`)
	reParenNum  = regexp.MustCompile(`\((\d{1,3})\)`)
	// reBareE: "Dasenka.E02.Jak.uvidela.svet", an episode number with E and no season; it must stand between separators.
	reBareE = regexp.MustCompile(`(?i)(?:^|[\s._\-\[(])e(\d{1,3})(?:[\s._\-\])]|$)`)
	// reSxERange: a recording of several episodes in a row ("S01E18-E20").
	reSxERange = regexp.MustCompile(`(?i)(?:^|[^\p{L}\p{N}])s(\d{1,2})\s*e(\d{1,3})\s*-\s*e(\d{1,3})(?:[^\p{L}\p{N}]|$)`)
	// reAfterParen: "(Series name)-04-episode-name": the number sits between hyphens right after the bracketed series name.
	reAfterParen = regexp.MustCompile(`\)[-_ ]+(\d{1,3})[-_ ]+\p{L}`)
	reLeadParen  = regexp.MustCompile(`^\s*\([^)]*\)[-_ ]*(?:\d{1,3}[-_ ]+)?`)
	reNoise      = regexp.MustCompile(`(?i)(?:x26[45]|xvid)[ -]+[A-Za-z]+\b|\b(s\d{1,2}\s*e\d{1,3}|\d{1,2}x\d{1,3}|\d{3,4}p|cs|cz|czech|dabing|dab|dvbt|dvb-t|hd|hdtv|avi|mpg|mp4|mkv|romin|webrip|dvdrip|tv[ _.-]?seri[aá]l|tvrip|x26[45]|h\.?26[45]|xvid|divx|blu-?ray|brrip|bdrip|czdab|dd\d(?:[ .]\d)?|\d{3,4}x\d{3,4}|by\s+ugare)\b|\(romin\)|\[[^\]]*\]|_`)
	reDub        = regexp.MustCompile(`(?i)\b(cs|cz|dabing|dab|cesky|česky)\b|cz[ _-]?dab|dvbt_cz`)
	reQuality    = regexp.MustCompile(`(?i)\b(\d{3,4})p\b`)
	// reForeign: a mark of another audio language in the name of a recording ("EN", "SK dabing", "slovensky").
	reForeign = regexp.MustCompile(`(?i)(?:^|[^\p{L}\p{N}])(?:en|eng|english|sk|slovak|slovensky|slovenský|slovenské)(?:[^\p{L}\p{N}]|$)`)
	// reSubs: "CZ titulky": the sound is not Czech, only the subtitles are.
	reSubs    = regexp.MustCompile(`(?i)(?:cs|cz|česk\w*|cesk\w*)[ _.\-]*(?:titulk\w*|tit\b|subs?\b)|titulk\w*`)
	reDots    = regexp.MustCompile(`(\p{L})\.(\p{L})`)
	reLeadTag = regexp.MustCompile(`(?i)^\s*(?:cz|cs|czech)[ ._-]+`)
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
	if m := reHashNum.FindStringSubmatch(title); m != nil {
		return Episode{1, atoi(m[1])}, true
	}
	if m := reLeadNum.FindStringSubmatch(title); m != nil {
		return Episode{1, atoi(m[1])}, true
	}
	if m := reParenNum.FindStringSubmatch(title); m != nil {
		return Episode{1, atoi(m[1])}, true
	}
	if m := reAfterParen.FindStringSubmatch(title); m != nil {
		return Episode{1, atoi(m[1])}, true
	}
	if m := reBareE.FindStringSubmatch(title); m != nil {
		return Episode{1, atoi(m[1])}, true
	}
	return Episode{}, false
}

// reAfterName: the episode number right after the series name ("Kubula a Kuba Kubikula 05 Barbucha jde strasit Randu",
// "… 5. Barbucha…", "Večerníček - … - 02 S Barbuchou…"): one to three digits, then a separator and a word (so "720p" or a year is not one).
var reAfterName = regexp.MustCompile(`^\s*(\d{1,3})\s+([a-z]+)`)

// notAnEpisodeUnit: a number followed by one of these is an amount ("54 minut", "5 hodin", "3 serie"), not an episode.
var notAnEpisodeUnit = map[string]bool{"min": true, "minut": true, "minuty": true, "hodin": true, "hodiny": true, "h": true, "dil": true, "dilu": true,
	"serie": true, "rada": true, "rady": true, "let": true, "rok": true, "roku": true, "cz": true, "mb": true, "gb": true, "fps": true, "p": true}

// parseEpisodeIn is parseEpisode that also reads the number that follows one of the series names (phrases) in the recording name.
// The names are what the series is searched under, so the number is an episode of that series, not of a similarly named film.
func parseEpisodeIn(phrases []string, title string) (Episode, bool) {
	if ep, ok := parseEpisode(title); ok {
		return ep, true
	}
	t := wordsOf(title)
	for _, ph := range phrases {
		f := wordsOf(ph)
		if f == "" {
			continue
		}
		// whole words: "vceli medvidci 12 rohaty" has the name, "vceli medvidcina" would not
		if i := strings.Index(" "+t, " "+f+" "); i >= 0 {
			if m := reAfterName.FindStringSubmatch(t[i+len(f):]); m != nil && !notAnEpisodeUnit[m[2]] {
				return Episode{1, atoi(m[1])}, true
			}
		}
	}
	return Episode{}, false
}

// wordsOf folds a name to lower case words without diacritics, any punctuation (hyphens, dots, brackets) being a space:
// "Vceli-medvidci-12-Rohaty" and "Včelí medvídci 12 Rohatý" become the same words.
func wordsOf(s string) string {
	return strings.Join(strings.FieldsFunc(fold(s), func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) }), " ")
}

func atoi(s string) int { n, _ := strconv.Atoi(s); return n }

// matchesName checks that all words of the searched name are in the recording name.
//
// A word is looked for as a part of a word of the recording ("Krtek" is in "Krtečkovi" only when spelled alike, "Mimoni" in "Mimoni:
// Padouch"), except the shortest ones: a word of one or two letters that is not a small word of the language ("m", "h", "ox") must be a
// whole word, or it would be in almost every name. A name of single letters is an initialism ("M*A*S*H", "S.O.S."): the recording has
// the letters one after another ("M A S H", "M.A.S.H.") or joined ("MASH").
func matchesName(name, title string) bool {
	nameWords := words(name)
	if len(nameWords) == 0 {
		return true
	}
	t := fold(title)
	tw := words(title)
	if len(nameWords) >= 2 && allSingleLetters(nameWords) {
		joined := strings.Join(nameWords, "")
		return slices.Contains(tw, joined) || containsRun(tw, nameWords)
	}
	for _, w := range nameWords {
		if len([]rune(w)) <= 2 && !smallWords[w] {
			if !slices.Contains(tw, w) {
				return false
			}
			continue
		}
		// punctuation is not part of a word: "Mimoni: Padouch" must match "Mimoni - Padouch přichází"
		if !strings.Contains(t, w) {
			return false
		}
	}
	return true
}

func allSingleLetters(ws []string) bool {
	for _, w := range ws {
		if len([]rune(w)) != 1 {
			return false
		}
	}
	return true
}

// containsRun tells whether the words of the recording have the given words one right after another.
func containsRun(tw, run []string) bool {
	for i := 0; i+len(run) <= len(tw); i++ {
		if slices.Equal(tw[i:i+len(run)], run) {
			return true
		}
	}
	return false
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
	if m := reSxERange.FindStringSubmatch(title); m != nil && atoi(m[3]) > atoi(m[2]) {
		return fmt.Sprintf("Díly %d–%d", atoi(m[2]), atoi(m[3])) // the importer reads the range back as covering all of them
	}
	if reAfterParen.MatchString(title) { // "(Series name)-04-episode-name": the bracket and the number are not the name
		title = reLeadParen.ReplaceAllString(title, "")
	}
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
	s = reBareE.ReplaceAllString(s, " ")
	s = reNxM.ReplaceAllString(s, " ")
	s = reDil.ReplaceAllString(s, " ")
	s = reParenNum.ReplaceAllString(s, " ")
	s = reNoise.ReplaceAllString(s, " ")
	s = strings.Join(strings.Fields(s), " ")
	s = strings.Trim(s, " -–.()[]:,")
	if t := reTrailYear.ReplaceAllString(s, ""); t != "" {
		s = t
	}
	s = StripJunk(s)
	if s == "" || regexp.MustCompile(`^\d+$`).MatchString(s) {
		return fmt.Sprintf("Díl %d", ep.Number)
	}
	if r := []rune(s); unicode.IsLower(r[0]) { // a slug ("jak-pan-kotrc-…") has no capitals
		r[0] = unicode.ToUpper(r[0])
		s = string(r)
	}
	return sentenceCase(s) + part
}

// score rates a candidate: quality, dubbing, size (a quality proxy) and agreement with the median duration.
func score(r Result, medianSec int) float64 {
	s := math.Log10(math.Max(r.MB, 1))
	if m := reQuality.FindStringSubmatch(r.Title); m != nil {
		switch atoi(m[1]) {
		case 1080, 1440, 2160:
			s += 1.5
		case 720:
			s += 1
		}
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

// langTier orders the recordings by language for a Czech audience: 0 = marked Czech and without an English or Slovak mark,
// 1 = no language marked, 2 = another language marked (also together with Czech) or only Czech subtitles.
func langTier(title string) int {
	foreign := reForeign.MatchString(title) || reSubs.MatchString(title)
	cz := reDub.MatchString(title) && !reSubs.MatchString(title)
	switch {
	case cz && !foreign:
		return 0
	case !cz && !foreign:
		return 1
	}
	return 2
}

var reResWord = regexp.MustCompile(`(?i)\b(4k|uhd|fhd|full ?hd|hd|sd)\b`)

// resolution is the height of the picture in pixels as far as the name or the size tells (0 = unknown).
func resolution(r Result) int {
	if m := reQuality.FindStringSubmatch(r.Title); m != nil {
		return atoi(m[1])
	}
	if m := reResWord.FindStringSubmatch(r.Title); m != nil {
		switch strings.ToLower(strings.ReplaceAll(m[1], " ", "")) {
		case "4k", "uhd":
			return 2160
		case "fhd", "fullhd":
			return 1080
		case "hd":
			return 720
		default:
			return 480
		}
	}
	if r.Dur > 0 && r.MB > 0 { // no mark: the size per minute says it roughly
		switch perMin := r.MB / (float64(r.Dur) / 60); {
		case perMin >= 250:
			return 2160
		case perMin >= 45:
			return 1080
		case perMin >= 22:
			return 720
		}
		return 480
	}
	return 0
}

// rank puts the best recording first: first those that are not a mistake (a trailer, another length than the copies), then by
// language (czech: Czech without EN/SK, then no language marked, then the rest), then by the larger picture, then by size and quality.
//
// knownSec is the length the recordings should have as a database gives it (seconds, 0 = not known): a copy much shorter or longer is
// a cut one or another thing, and goes after the copies of the right length. Without it the copies are compared with each other.
func rank(rs []Result, wantDub, czech bool, knownSec int) []Result {
	med := medianDur(rs)
	if knownSec > 0 {
		med = knownSec
	}
	type keyed struct {
		r    Result
		bad  bool
		tier int
		res  int
		q    float64
	}
	ks := make([]keyed, len(rs))
	for i, r := range rs {
		k := keyed{r: r, res: resolution(r), q: score(r, med)}
		k.bad = reBad.MatchString(r.Title) || (med > 0 && math.Abs(float64(r.Dur-med))/float64(med) > 0.25)
		if czech || wantDub {
			k.tier = langTier(r.Title)
		}
		ks[i] = k
	}
	sort.SliceStable(ks, func(i, j int) bool {
		a, b := ks[i], ks[j]
		switch {
		case a.bad != b.bad:
			return !a.bad
		case a.tier != b.tier:
			return a.tier < b.tier
		case a.res != b.res:
			return a.res > b.res
		}
		return a.q > b.q
	})
	out := make([]Result, len(ks))
	for i, k := range ks {
		out[i] = k.r
	}
	return out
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

// reJunkWord is a word that some uploaders put before the name of the episode: a number (a running count, the episodes in the pack),
// a year, a resolution ("Červený trpaslík S01E05 (06) 1988 CZ dabing 1080p FHD Sebevědomí a Mindrák").
var reJunkWord = regexp.MustCompile(`(?i)^(?:\(?\d{1,4}\)?|(?:19|20)\d{2}|fhd|uhd|4k|sd|hd|\d{3,4}p)$`)

// reJunkStrong is a junk word that is never the start of a name (a year or a resolution, not a bare number).
var reJunkStrong = regexp.MustCompile(`(?i)^(?:(?:19|20)\d{2}|fhd|uhd|4k|sd|hd|\d{3,4}p)$`)

// reTrailJunk is a word that some uploaders put after the name of the episode: a mark of the language of the audio or the subtitles
// and their own signature ("Timeslides EN byDejv", "Šaman by_UgarE"). A signature is "by" glued to a capital or an underscore,
// so a Czech word ("bydlí") is not one.
var reTrailJunk = regexp.MustCompile(`^(?:(?i:en|eng|cz|cs|sk|tit|titulky|dabing|dab)|by[A-Z_][A-Za-z0-9_]*|\(by[ _]?[A-Za-z0-9_]+\)?)$`)

// StripJunk drops the junk words at the start and at the end of an episode name ("06 1988 FHD Sebevědomí a Mindrák" -> "Sebevědomí
// a Mindrák", "Timeslides EN byDejv" -> "Timeslides"). A single number at the start stays ("101 dalmatinů"): the words there go only
// when there are two of them or one is a year or a resolution. A name is always left.
func StripJunk(name string) string {
	words := strings.Fields(name)
	n, strong := 0, false
	for n < len(words)-1 && reJunkWord.MatchString(words[n]) {
		strong = strong || reJunkStrong.MatchString(words[n])
		n++
	}
	if n == 1 && !strong {
		n = 0
	}
	words = words[n:]
	end := len(words)
	for end > 1 && reTrailJunk.MatchString(words[end-1]) {
		end--
	}
	if n == 0 && end == len(words) {
		return name
	}
	return strings.Join(words[:end], " ")
}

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
