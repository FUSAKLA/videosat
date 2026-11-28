package dafilms

import (
	"html"
	"net/url"
	"regexp"
	"strconv"
	"strings"
)

// Film is the data from one film or episode page.
type Film struct {
	ID          int      `json:"id"`
	URL         string   `json:"url"`
	Name        string   `json:"name"`
	Description string   `json:"description,omitempty"`
	ImageURL    string   `json:"image_url,omitempty"`
	Year        int      `json:"year,omitempty"`
	RuntimeMin  int      `json:"runtime_min,omitempty"`
	Directors   []string `json:"directors,omitempty"`
	AudioLang   string   `json:"audio_lang,omitempty"`
	AgeMin      int      `json:"age_min,omitempty"`
	CsfdURL     string   `json:"csfd_url,omitempty"`
	Genres      []string `json:"-"`                 // filled in by group from csfd.json
	Skipped     string   `json:"skipped,omitempty"` // reason for skipping
	Review      []string `json:"review,omitempty"`  // fields that could not be determined
}

var (
	reFilmLink = regexp.MustCompile(`^/(?:junior/)?film/(\d+)-[a-z0-9-]+`)
	reA        = regexp.MustCompile(`(?is)<a\s[^>]*?href\s*=\s*["']([^"']+)["'][^>]*>(.*?)</a>`)
	reMeta     = regexp.MustCompile(`(?is)<meta\s[^>]*>`)
	reAttr     = regexp.MustCompile(`(?is)([a-zA-Z:_-]+)\s*=\s*(?:"([^"]*)"|'([^']*)')`)
	reScript   = regexp.MustCompile(`(?is)<(script|style|noscript)\b.*?</(script|style|noscript)>`)
	reTag      = regexp.MustCompile(`(?s)<[^>]*>`)
	reSpace    = regexp.MustCompile(`\s+`)
	reH1       = regexp.MustCompile(`(?is)<h1[^>]*>(.*?)</h1>`)
	reTitleTag = regexp.MustCompile(`(?is)<title[^>]*>(.*?)</title>`)
	reSuffix   = regexp.MustCompile(`(?i)\s*[|–—-]\s*(?:filmy online\s*[-–—]\s*)?dafilms.*$`)
	reCsfd     = regexp.MustCompile(`^https?://(?:www\.)?csfd\.cz/film/\d+`)
	reRuntime  = regexp.MustCompile(`(\d{1,3})\s*min\b`)
	reYear     = regexp.MustCompile(`\b(19\d\d|20\d\d)\b`)
	reDirector = regexp.MustCompile(`/director/\d+-`)
	reLangLink = regexp.MustCompile(`[?&]f=a-\d+`)
	reID       = regexp.MustCompile(`/film/(\d+)-`)
)

func textOf(s string) string {
	s = reTag.ReplaceAllString(s, " ")
	return strings.TrimSpace(reSpace.ReplaceAllString(html.UnescapeString(s), " "))
}

// FilmRef is a link to a film found in a listing.
type FilmRef struct {
	ID  int    `json:"id"`
	URL string `json:"url"`
}

// parseListing returns the links to the films in a listing in order, without duplicates.
func parseListing(body []byte, pageURL string) []FilmRef {
	base, err := url.Parse(pageURL)
	if err != nil {
		return nil
	}
	seen := map[int]bool{}
	var out []FilmRef
	for _, m := range reA.FindAllStringSubmatch(string(body), -1) {
		u, err := base.Parse(html.UnescapeString(m[1]))
		if err != nil {
			continue
		}
		fm := reFilmLink.FindStringSubmatch(u.Path)
		if fm == nil {
			continue
		}
		id, _ := strconv.Atoi(fm[1])
		if seen[id] {
			continue
		}
		seen[id] = true
		u.Fragment = ""
		out = append(out, FilmRef{ID: id, URL: u.String()})
	}
	return out
}

func metaMap(src string) map[string]string {
	out := map[string]string{}
	for _, tag := range reMeta.FindAllString(src, -1) {
		attrs := map[string]string{}
		for _, a := range reAttr.FindAllStringSubmatch(tag, -1) {
			v := a[2]
			if v == "" {
				v = a[3]
			}
			attrs[strings.ToLower(a[1])] = html.UnescapeString(v)
		}
		key := attrs["property"]
		if key == "" {
			key = attrs["name"]
		}
		if key != "" {
			if _, ok := out[key]; !ok {
				out[key] = attrs["content"]
			}
		}
	}
	return out
}

var langNames = map[string]string{
	"cestina": "cs", "slovenstina": "sk", "anglictina": "en", "nemcina": "de",
	"francouzstina": "fr", "polstina": "pl", "spanelstina": "es", "italstina": "it",
	"rustina": "ru", "madarstina": "hu", "ukrajinstina": "uk",
}

// parseFilm extracts the data from a film page. What is not found is written to Review.
func parseFilm(body []byte, pageURL string) Film {
	src := string(body)
	f := Film{URL: pageURL}
	if m := reID.FindStringSubmatch(pageURL); m != nil {
		f.ID, _ = strconv.Atoi(m[1])
	}
	meta := metaMap(src)

	f.Name = strings.TrimSpace(meta["og:title"])
	if f.Name == "" {
		if m := reH1.FindStringSubmatch(src); m != nil {
			f.Name = textOf(m[1])
		}
	}
	if f.Name == "" {
		if m := reTitleTag.FindStringSubmatch(src); m != nil {
			f.Name = textOf(m[1])
		}
	}
	f.Name = strings.TrimSpace(reSuffix.ReplaceAllString(f.Name, ""))

	f.Description = strings.TrimSpace(meta["og:description"])
	if f.Description == "" {
		f.Description = strings.TrimSpace(meta["description"])
	}
	if img := meta["og:image"]; img != "" && !strings.Contains(img, "empty.png") {
		if base, err := url.Parse(pageURL); err == nil {
			if u, err := base.Parse(img); err == nil {
				f.ImageURL = u.String()
			}
		}
	}

	// Links: directors and the language.
	for _, m := range reA.FindAllStringSubmatch(src, -1) {
		href, txt := html.UnescapeString(m[1]), textOf(m[2])
		switch {
		case f.CsfdURL == "" && reCsfd.MatchString(href):
			f.CsfdURL = reCsfd.FindString(href)
		case reDirector.MatchString(href) && txt != "":
			f.Directors = appendUnique(f.Directors, txt)
		case reLangLink.MatchString(href) && f.AudioLang == "":
			if code, ok := langNames[fold(txt)]; ok {
				f.AudioLang = code
			}
		}
	}

	// Year and runtime from the visible text: we look for the year right before the runtime.
	text := textOf(reScript.ReplaceAllString(src, " "))
	if loc := reRuntime.FindStringSubmatchIndex(text); loc != nil {
		f.RuntimeMin, _ = strconv.Atoi(text[loc[2]:loc[3]])
		from := loc[0] - 80
		if from < 0 {
			from = 0
		}
		if ys := reYear.FindAllString(text[from:loc[0]], -1); len(ys) > 0 {
			f.Year, _ = strconv.Atoi(ys[len(ys)-1])
		}
	}
	if f.Year == 0 {
		if m := reYear.FindString(text); m != "" {
			f.Year, _ = strconv.Atoi(m)
		}
	}

	if f.Name == "" {
		f.Review = append(f.Review, "name")
	}
	if f.RuntimeMin == 0 {
		f.Review = append(f.Review, "runtime_min")
	}
	if f.Year == 0 {
		f.Review = append(f.Review, "year")
	}
	if f.ImageURL == "" {
		f.Review = append(f.Review, "image")
	}
	if f.AudioLang == "" {
		f.Review = append(f.Review, "audio_lang")
	}
	return f
}

func appendUnique(s []string, v string) []string {
	for _, x := range s {
		if x == v {
			return s
		}
	}
	return append(s, v)
}

var foldReplacer = strings.NewReplacer(
	"á", "a", "ä", "a", "č", "c", "ď", "d", "é", "e", "ě", "e", "í", "i", "ĺ", "l",
	"ľ", "l", "ň", "n", "ó", "o", "ô", "o", "ö", "o", "ŕ", "r", "ř", "r", "š", "s",
	"ť", "t", "ú", "u", "ů", "u", "ü", "u", "ý", "y", "ž", "z", "ł", "l", "ą", "a",
	"ę", "e", "ś", "s", "ź", "z", "ż", "z", "ć", "c", "ń", "n",
)

// fold: lowercase without diacritics, a single space.
func fold(s string) string {
	s = foldReplacer.Replace(strings.ToLower(s))
	return strings.TrimSpace(reSpace.ReplaceAllString(s, " "))
}

var reSkip = regexp.MustCompile(`(?i)making[ -]of|junior chats?|rozhovor|behind the scenes|zákulis`)

// skipReason returns the reason for skipping accompanying content, otherwise "".
func skipReason(name string) string {
	if m := reSkip.FindString(name); m != "" {
		return "doprovodný obsah: " + m
	}
	return ""
}
