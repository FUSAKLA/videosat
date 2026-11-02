package titles

import (
	"fmt"
	"html"
	"net/url"
	"regexp"
	"strings"
	"unicode"
)

// Sanitization: before writing to catalog.json and before sending, the values are adjusted so that they pass
// the validation of the catalog API (see DESIGN.md) and do not look bad (HTML, odd whitespace, quotes
// around the name). A change of form (whitespace, entities) is silent; a dropped or truncated value is returned
// as a note so that it can be reviewed in groups.md.

const (
	// MaxTagLen is the longest tag in the API.
	MaxTagLen  = 40
	maxTagLen  = MaxTagLen
	maxNameLen = 200
	maxDescLen = 2000
	maxTags    = 20
)

var (
	reBlockTag = regexp.MustCompile(`(?i)</?(?:br|p|div|li|ul|ol|h[1-6]|tr)\b[^>]*>`)
	reHTMLTag  = regexp.MustCompile(`</?[a-zA-Z][^>]*>|<!--.*?-->`)
	reLangTag  = regexp.MustCompile(`^[a-z]{2}$`)
	quotePair  = map[rune]rune{'"': '"', '„': '“', '“': '”', '\'': '\'', '‚': '‘', '»': '«', '«': '»'}
)

// cleanLine removes tags and entities, invisible and control characters, collapses whitespace (incl. NBSP) and trims.
func cleanLine(s string) string {
	return strings.Join(strings.Fields(mapRunes(stripMarkup(s, " "))), " ")
}

// cleanMultiline keeps paragraphs (a single line break), otherwise cleans like cleanLine.
func cleanMultiline(s string) string {
	var lines []string
	for _, l := range strings.Split(strings.NewReplacer("\r\n", "\n", "\r", "\n").Replace(stripMarkup(s, "\n")), "\n") {
		if l = strings.Join(strings.Fields(mapRunes(l)), " "); l != "" {
			lines = append(lines, l)
		}
	}
	return strings.Join(lines, "\n")
}

// stripMarkup removes HTML tags (block ones are replaced by a separator, inline ones, e.g. <i>, without replacement) and entities.
func stripMarkup(s string, blockSep string) string {
	s = reBlockTag.ReplaceAllString(s, blockSep)
	s = reHTMLTag.ReplaceAllString(s, "")
	return html.UnescapeString(s)
}

// mapRunes drops zero-width and control characters and turns other whitespace into a space.
func mapRunes(s string) string {
	return strings.Map(func(r rune) rune {
		switch {
		case r == 0x200b || r == 0x200c || r == 0x200d || r == 0xfeff || r == 0xad: // zero width, soft hyphen
			return -1
		case r == '\n' || r == '\t':
			return ' '
		case unicode.IsSpace(r):
			return ' '
		case unicode.IsControl(r):
			return -1
		}
		return r
	}, s)
}

// stripQuotes removes the quotes wrapping the whole name ("Prostě život" -> Prostě život).
func stripQuotes(s string) string {
	r := []rune(s)
	if len(r) < 3 {
		return s
	}
	closing, ok := quotePair[r[0]]
	if !ok || (r[len(r)-1] != closing && r[len(r)-1] != r[0]) {
		return s
	}
	inner := string(r[1 : len(r)-1])
	if strings.ContainsAny(inner, `"„“”'‚‘»«`) {
		return s
	}
	return strings.TrimSpace(inner)
}

// truncate shortens the text to n characters, preferably at a word boundary, and appends "…".
func truncate(s string, n int) (string, bool) {
	r := []rune(s)
	if len(r) <= n {
		return s, false
	}
	cut := string(r[:n-1])
	if i := strings.LastIndexByte(cut, ' '); i > len(cut)*4/5 {
		cut = cut[:i]
	}
	return strings.TrimRight(cut, " ,;:-–—") + "…", true
}

func validHTTPURL(s string) bool {
	u, err := url.Parse(s)
	return err == nil && (u.Scheme == "http" || u.Scheme == "https") && u.Host != "" && len(s) <= 2000
}

func inRange(p *int, lo, hi int) *int {
	if p == nil || *p < lo || *p > hi {
		return nil
	}
	return p
}

// SanitizeTitle adjusts a title in place and returns notes about dropped or truncated values.
func SanitizeTitle(t *Title) []string {
	var notes []string
	note := func(f string, a ...any) { notes = append(notes, fmt.Sprintf(f, a...)) }

	t.Name = stripQuotes(cleanLine(t.Name))
	if t.Name == "" {
		note("prázdný název")
	}
	var cut bool
	if t.Name, cut = truncate(t.Name, maxNameLen); cut {
		note("název zkrácen na %d znaků", maxNameLen)
	}
	if t.Description, cut = truncate(cleanMultiline(t.Description), maxDescLen); cut {
		note("popis zkrácen na %d znaků", maxDescLen)
	}

	t.Tags = sanitizeTags(t.Tags, note)

	if t.Year != nil && inRange(t.Year, 1880, 2100) == nil {
		note("rok %d mimo 1880–2100, vynechán", *t.Year)
		t.Year = nil
	}
	if t.AgeMin != nil && inRange(t.AgeMin, 0, 18) == nil {
		note("věk %d mimo 0–18, vynechán", *t.AgeMin)
		t.AgeMin = nil
	}
	if lang := strings.ToLower(cleanLine(t.AudioLang)); reLangTag.MatchString(lang) {
		t.AudioLang = lang
	} else if lang != "" {
		note("jazyk %q není dvoupísmenný kód, vynechán", t.AudioLang)
		t.AudioLang = ""
	} else {
		t.AudioLang = ""
	}

	if t.Type == "series" {
		t.URL, t.RuntimeMin = "", nil // for a series the link and runtime belong to the episodes
		t.Seasons = sanitizeSeasons(t.Seasons, note)
	} else {
		if t.URL = strings.TrimSpace(t.URL); !validHTTPURL(t.URL) {
			note("neplatný odkaz %q", t.URL)
		}
		if t.RuntimeMin != nil && inRange(t.RuntimeMin, 1, 600) == nil {
			note("délka %d min mimo 1–600, vynechána", *t.RuntimeMin)
			t.RuntimeMin = nil
		}
	}
	return notes
}

func sanitizeTags(in []string, note func(string, ...any)) []string {
	var out []string
	for _, g := range in {
		g = strings.ToLower(cleanLine(g))
		if g == "" {
			continue
		}
		if r := []rune(g); len(r) > maxTagLen {
			note("štítek %q zkrácen na %d znaků", g, maxTagLen)
			g = strings.TrimSpace(string(r[:maxTagLen]))
		}
		out = appendUnique(out, g)
	}
	if len(out) > maxTags {
		note("štítků je %d, ponecháno prvních %d", len(out), maxTags)
		out = out[:maxTags]
	}
	return out
}

func sanitizeSeasons(in []Season, note func(string, ...any)) []Season {
	seen := map[string]bool{}
	var out []Season
	for _, s := range in {
		var eps []Episode
		for _, e := range s.Episodes {
			e.Name, _ = truncate(cleanLine(e.Name), maxNameLen)
			e.URL = strings.TrimSpace(e.URL)
			switch {
			case !validHTTPURL(e.URL):
				note("epizoda %q: neplatný odkaz, vynechána", e.Name)
				continue
			case seen[e.URL]:
				note("epizoda %q: odkaz se opakuje, vynechána", e.Name)
				continue
			}
			seen[e.URL] = true
			if e.RuntimeMin != nil && inRange(e.RuntimeMin, 1, 600) == nil {
				note("epizoda %q: délka %d min mimo 1–600, vynechána", e.Name, *e.RuntimeMin)
				e.RuntimeMin = nil
			}
			if e.Number < 0 || e.Number > 9999 {
				e.Number = 0 // the server computes it
			}
			eps = append(eps, e)
		}
		s.Episodes = eps
		out = append(out, s)
	}
	return out
}

func appendUnique(s []string, v string) []string {
	for _, x := range s {
		if x == v {
			return s
		}
	}
	return append(s, v)
}
