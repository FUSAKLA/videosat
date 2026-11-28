package pages

import (
	"fmt"
	"strings"
)

// plural picks the form according to the Czech rule: 1, 2–4, 5 and more.
func plural(n int, one, few, many string) string {
	switch {
	case n == 1:
		return one
	case n >= 2 && n <= 4:
		return few
	}
	return many
}

func seasonsLabel(n int) string { return fmt.Sprintf("%d %s", n, plural(n, "řada", "řady", "řad")) }
func partsLabel(n int) string   { return fmt.Sprintf("%d %s", n, plural(n, "díl", "díly", "dílů")) }
func episodesLabel(n int) string {
	return fmt.Sprintf("%d %s", n, plural(n, "epizoda", "epizody", "epizod"))
}

func itemsLabel(n int) string {
	return fmt.Sprintf("%d %s", n, plural(n, "položka", "položky", "položek"))
}

func runtimeLabel(min *int) string {
	if min == nil {
		return ""
	}
	return fmt.Sprintf("%d min", *min)
}

// resolutionLabel is the resolution of a recording as people say it ("720p"), empty when it is not known.
func resolutionLabel(height *int) string {
	if height == nil || *height <= 0 {
		return ""
	}
	return fmt.Sprintf("%dp", *height)
}

func typeLabel(t string) string {
	switch t {
	case "film":
		return "Film"
	case "series":
		return "Seriál"
	case "video":
		return "Video"
	}
	return t
}

var langNames = map[string]string{"cs": "Čeština", "sk": "Slovenština", "en": "Angličtina", "de": "Němčina"}

// langName is the label of a language in the picker; an unknown code in uppercase.
func langName(code string) string {
	if n, ok := langNames[code]; ok {
		return n
	}
	return strings.ToUpper(code)
}

// langAdj is the language in lowercase for the info line (čeština, angličtina…).
func langAdj(code string) string {
	if n, ok := langNames[code]; ok {
		return strings.ToLower(n)
	}
	return strings.ToUpper(code)
}

// langChip is the language abbreviation in a tile: CZ, with dubbing "CZ dabing".
func langChip(code *string, dubbed bool) string {
	if code == nil {
		return ""
	}
	short := strings.ToUpper(*code)
	if *code == "cs" {
		short = "CZ"
	}
	return short // whether it is dubbed is not said: the language is enough
}

func ageLabel(age *int) string {
	if age == nil {
		return ""
	}
	return fmt.Sprintf("%d+", *age)
}

// Badge is the ČSFD badge.
// Short is the short form for tiles (without the word ČSFD).
type Badge struct{ Text, Short, Class string }

// csfdBadge: green from 70, yellow 40–69, grey up to 39; nil without a rating.
func csfdBadge(percent *int) *Badge {
	if percent == nil {
		return nil
	}
	cls := "low"
	switch {
	case *percent >= 70:
		cls = "good"
	case *percent >= 40:
		cls = "mid"
	}
	return &Badge{Text: fmt.Sprintf("ČSFD %d %%", *percent), Short: fmt.Sprintf("%d %%", *percent), Class: cls}
}

// hues is the number of hueN classes in catalog.css (30° apart).
const hues = 12

// colorClass picks a stable hue (class hueN in CSS) from the name for a fallback tile.
func colorClass(name string) string {
	h := 0
	for _, r := range name {
		h = (h*31 + int(r)) % hues
	}
	return fmt.Sprintf("hue%d", h)
}

func joinParts(parts ...string) string {
	var out []string
	for _, p := range parts {
		if p != "" {
			out = append(out, p)
		}
	}
	return strings.Join(out, " · ")
}

func intStr(p *int) string {
	if p == nil {
		return ""
	}
	return fmt.Sprint(*p)
}

// Src is the video source (DAFilms, přehraj.to) as a small badge; empty for other sources.
type Src struct{ Key, Short, Label string }

// sourceOf converts the source key (from model.SourceOf) to a badge; "other" and unknown have no badge.
func sourceOf(key string) Src {
	switch key {
	case "dafilms":
		return Src{Key: "dafilms", Short: "dafilms", Label: "DAFilms"}
	case "prehrajto":
		return Src{Key: "prehrajto", Short: "přehraj.to", Label: "přehraj.to"}
	}
	return Src{}
}
