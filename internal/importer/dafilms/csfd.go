package dafilms

import (
	"regexp"
	"strconv"
	"strings"
	"videosat/internal/importer/titles"
)

const (
	maxAgeMin = 18 // upper bound of age_min in the API
	maxTagLen = titles.MaxTagLen
)

// CsfdInfo is supplementary data from the film page on ČSFD.
type CsfdInfo struct {
	FilmID      int      `json:"film_id"` // ID filmu na DAFilms
	URL         string   `json:"url"`
	Genres      []string `json:"genres,omitempty"`
	RatingPct   int      `json:"rating_pct,omitempty"`
	AgeRestrict string   `json:"age_restriction,omitempty"` // text from the page, e.g. "Mládeži přístupný"
	Review      []string `json:"review,omitempty"`
}

var (
	reCsfdGenres = regexp.MustCompile(`(?is)<div class="genres">(.*?)</div>`)
	reCsfdRating = regexp.MustCompile(`(?is)<div class="film-rating-average">\s*(\d{1,3})\s*%`)
	reCsfdAge    = regexp.MustCompile(`(?is)<div class="age-restriction">(.*?)</div>`)
	reAgeLimit   = regexp.MustCompile(`(?i)\bdo\s+(\d{1,2})\b`)
	reBullet     = regexp.MustCompile(`(?is)<span class="bullet"></span>`)
)

// parseCsfd extracts the genres, rating and age restriction from a film page on ČSFD.
func parseCsfd(body []byte, filmID int, pageURL string) CsfdInfo {
	src := string(body)
	info := CsfdInfo{FilmID: filmID, URL: pageURL}
	if m := reCsfdGenres.FindStringSubmatch(src); m != nil {
		for _, g := range strings.Split(reBullet.ReplaceAllString(m[1], "|"), "|") {
			if g = textOf(g); g != "" {
				info.Genres = appendUnique(info.Genres, g)
			}
		}
	}
	if m := reCsfdRating.FindStringSubmatch(src); m != nil {
		info.RatingPct, _ = strconv.Atoi(m[1])
	}
	if m := reCsfdAge.FindStringSubmatch(src); m != nil {
		info.AgeRestrict = textOf(m[1])
	}
	if len(info.Genres) == 0 {
		info.Review = append(info.Review, "genres")
	}
	if info.RatingPct == 0 {
		info.Review = append(info.Review, "rating_pct")
	}
	return info
}

// csfdAgeMin converts the age restriction text to a minimum age (0 = no restriction or unknown).
func csfdAgeMin(text string) int {
	if m := reAgeLimit.FindStringSubmatch(text); m != nil {
		n, _ := strconv.Atoi(m[1])
		if n <= maxAgeMin {
			return n
		}
	}
	return 0
}

// mergeCsfd adds the genres and age from ČSFD to the films. The age from the DAFilms listings takes precedence.
func mergeCsfd(films []Film, infos []CsfdInfo) {
	byID := make(map[int]CsfdInfo, len(infos))
	for _, in := range infos {
		byID[in.FilmID] = in
	}
	for i := range films {
		in, ok := byID[films[i].ID]
		if !ok {
			continue
		}
		films[i].Genres = in.Genres
		if films[i].AgeMin == 0 {
			films[i].AgeMin = csfdAgeMin(in.AgeRestrict)
		}
	}
}

// genreTags returns the film genres as tags (lowercase, no duplicates, at most maxTagLen characters).
func genreTags(films ...Film) []string {
	var tags []string
	for _, f := range films {
		for _, g := range f.Genres {
			tags = appendUnique(tags, clip(strings.ToLower(strings.TrimSpace(g)), maxTagLen))
		}
	}
	return tags
}
