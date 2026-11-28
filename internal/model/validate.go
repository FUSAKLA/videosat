package model

import (
	"fmt"
	"net/url"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/runes"
	"golang.org/x/text/transform"
	"golang.org/x/text/unicode/norm"
)

const (
	MaxTags       = 20
	maxURLLen     = 2000
	maxNameLen    = 200
	maxDescLen    = 2000
	maxTagLen     = 40
	maxNumber     = 9999
	maxRuntime    = 600
	maxResolution = 8640 // the height of a picture in pixels (8K is 4320)
	SourceOther   = "other"
)

var langRe = regexp.MustCompile(`^[a-z]{2}$`)

// FieldErrors maps a field name to a Czech error description.
type FieldErrors map[string]string

func (e FieldErrors) Error() string {
	return fmt.Sprintf("neplatná data (%d polí)", len(e))
}

// Err returns nil if there are no errors (avoids the nil-map-in-error-interface trap).
func (e FieldErrors) Err() error {
	if len(e) == 0 {
		return nil
	}
	return e
}

// NormalizeTag trims, collapses whitespace and lowercases.
func NormalizeTag(s string) string {
	return strings.ToLower(strings.Join(strings.Fields(s), " "))
}

// Fold converts text to lowercase without diacritics (for search).
func Fold(s string) string {
	t := transform.Chain(norm.NFD, runes.Remove(runes.In(unicode.Mn)), norm.NFC)
	out, _, err := transform.String(t, strings.ToLower(s))
	if err != nil {
		return strings.ToLower(s)
	}
	return out
}

// IsPrehrajHost tells whether the host is prehraj.to (the same service is also on prehrajto.cz) or one of their subdomains.
func IsPrehrajHost(h string) bool {
	h = strings.ToLower(h)
	for _, d := range []string{"prehraj.to", "prehrajto.cz"} {
		if h == d || strings.HasSuffix(h, "."+d) {
			return true
		}
	}
	return false
}

// SourceOf derives the video source from the URL host.
func SourceOf(rawURL string) string {
	u, err := url.Parse(rawURL)
	if err != nil {
		return SourceOther
	}
	h := strings.ToLower(u.Hostname())
	switch {
	case IsPrehrajHost(h):
		return "prehrajto"
	case h == "dafilms.cz" || h == "dafilms.com" || strings.HasSuffix(h, ".dafilms.cz") || strings.HasSuffix(h, ".dafilms.com"):
		return "dafilms"
	}
	return SourceOther
}

func trimPtr(p *string) *string {
	if p == nil {
		return nil
	}
	v := strings.TrimSpace(*p)
	if v == "" {
		return nil
	}
	return &v
}

func normList(in []string, norm func(string) string) []string {
	seen := map[string]bool{}
	out := []string{}
	for _, s := range in {
		s = norm(s)
		if s == "" || seen[s] {
			continue
		}
		seen[s] = true
		out = append(out, s)
	}
	return out
}

// Normalize trims texts, turns empty optional values into nil, normalizes tags and languages.
func (in *TitleInput) Normalize() {
	in.Name = strings.TrimSpace(in.Name)
	in.OriginalName = trimPtr(in.OriginalName)
	in.Description = trimPtr(in.Description)
	in.AudioLang = trimPtr(in.AudioLang)
	if in.AudioLang != nil {
		l := strings.ToLower(*in.AudioLang)
		in.AudioLang = &l
	}
	in.URL = trimPtr(in.URL)
	in.CsfdURL = trimPtr(in.CsfdURL)
	in.Collections = normList(in.Collections, func(s string) string { return strings.Join(strings.Fields(s), " ") })
	in.Director = trimPtr(in.Director)
	in.Country = trimPtr(in.Country)
	in.PosterFile = trimPtr(in.PosterFile)
	in.PreviewFile = trimPtr(in.PreviewFile)
	in.Tags = normList(in.Tags, NormalizeTag)
	in.SubtitleLangs = normList(in.SubtitleLangs, func(s string) string { return strings.ToLower(strings.TrimSpace(s)) })
	for i := range in.Seasons {
		in.Seasons[i].Normalize()
	}
}

func (s *SeasonInput) Normalize() {
	s.Name = trimPtr(s.Name)
	for i := range s.Episodes {
		s.Episodes[i].Normalize()
	}
}

func (e *EpisodeInput) Normalize() {
	e.Name = trimPtr(e.Name)
	e.URL = strings.TrimSpace(e.URL)
	e.PosterFile = trimPtr(e.PosterFile)
	e.PreviewFile = trimPtr(e.PreviewFile)
}

func validURL(s string) bool {
	if len(s) > maxURLLen {
		return false
	}
	u, err := url.Parse(s)
	return err == nil && (u.Scheme == "http" || u.Scheme == "https") && u.Host != ""
}

func inRange(p *int, lo, hi int) bool { return p == nil || (*p >= lo && *p <= hi) }

// Validate checks the rules from the design (section 5.1). It expects an already normalized input.
func (in *TitleInput) Validate() FieldErrors {
	fe := FieldErrors{}
	switch in.Type {
	case TypeFilm, TypeSeries, TypeVideo:
	default:
		fe["type"] = "musí být film, series nebo video"
	}
	if n := utf8.RuneCountInString(in.Name); n < 1 || n > maxNameLen {
		fe["name"] = "povinné, 1 až 200 znaků"
	}
	if in.Description != nil && utf8.RuneCountInString(*in.Description) > maxDescLen {
		fe["description"] = "nejvýše 2000 znaků"
	}
	if !inRange(in.Year, 1880, 2100) {
		fe["year"] = "musí být 1880–2100"
	}
	if !inRange(in.AgeMin, 0, 18) {
		fe["age_min"] = "musí být 0–18"
	}
	if in.AudioLang != nil && !langRe.MatchString(*in.AudioLang) {
		fe["audio_lang"] = "musí být dvoupísmenný kód jazyka (např. cs)"
	}
	for _, l := range in.SubtitleLangs {
		if !langRe.MatchString(l) {
			fe["subtitle_langs"] = "každý jazyk musí být dvoupísmenný kód (např. cs)"
		}
	}
	if !inRange(in.CsfdPercent, 0, 100) {
		fe["csfd_percent"] = "musí být 0–100"
	}
	if in.Country != nil && len([]rune(*in.Country)) > 100 {
		fe["country"] = "nejvýš 100 znaků"
	}
	if in.Director != nil && len([]rune(*in.Director)) > 200 {
		fe["director"] = "nejvýše 200 znaků"
	}
	for _, c := range in.Collections {
		if len([]rune(c)) > 100 {
			fe["collections"] = "každá kolekce nejvýše 100 znaků"
		}
	}
	if in.CsfdURL != nil && !validURL(*in.CsfdURL) {
		fe["csfd_url"] = "musí být adresa http nebo https"
	}
	if !inRange(in.RuntimeMin, 1, maxRuntime) {
		fe["runtime_min"] = "musí být 1–600"
	}
	if !inRange(in.Resolution, 1, maxResolution) {
		fe["resolution"] = "musí být 1–8640"
	}
	if len(in.Tags) > MaxTags {
		fe["tags"] = "nejvýše 20 štítků"
	}
	for _, t := range in.Tags {
		if utf8.RuneCountInString(t) > maxTagLen {
			fe["tags"] = "štítek může mít nejvýše 40 znaků"
		}
	}
	switch in.Type {
	case TypeSeries:
		if in.URL != nil {
			fe["url"] = "u seriálu se neuvádí (odkazy jsou u epizod)"
		}
		if in.RuntimeMin != nil {
			fe["runtime_min"] = "u seriálu se neuvádí (délka je u epizod)"
		}
	case TypeFilm, TypeVideo:
		if in.URL == nil {
			fe["url"] = "povinné"
		} else if !validURL(*in.URL) {
			fe["url"] = "musí být adresa http nebo https (do 2000 znaků)"
		}
		if len(in.Seasons) > 0 {
			fe["seasons"] = "řady mohou mít jen seriály"
		}
	}
	seenSeason := map[int]bool{}
	for i, s := range in.Seasons {
		prefix := fmt.Sprintf("seasons[%d]", i)
		s.validate(prefix, fe)
		if s.Number != nil {
			if seenSeason[*s.Number] {
				fe[prefix+".number"] = "číslo řady se opakuje"
			}
			seenSeason[*s.Number] = true
		}
	}
	return fe
}

func (s *SeasonInput) Validate() FieldErrors {
	fe := FieldErrors{}
	s.validate("", fe)
	return fe
}

func (s *SeasonInput) validate(prefix string, fe FieldErrors) {
	key := func(f string) string {
		if prefix == "" {
			return f
		}
		return prefix + "." + f
	}
	if !inRange(s.Number, 1, maxNumber) {
		fe[key("number")] = "musí být 1–9999"
	}
	if s.Name != nil && utf8.RuneCountInString(*s.Name) > maxNameLen {
		fe[key("name")] = "nejvýše 200 znaků"
	}
	seen := map[int]bool{}
	for i, e := range s.Episodes {
		e.validate(key(fmt.Sprintf("episodes[%d]", i)), fe)
		if e.Number != nil {
			if seen[*e.Number] {
				fe[key(fmt.Sprintf("episodes[%d].number", i))] = "číslo epizody se opakuje"
			}
			seen[*e.Number] = true
		}
	}
}

func (e *EpisodeInput) Validate() FieldErrors {
	fe := FieldErrors{}
	e.validate("", fe)
	return fe
}

func (e *EpisodeInput) validate(prefix string, fe FieldErrors) {
	key := func(f string) string {
		if prefix == "" {
			return f
		}
		return prefix + "." + f
	}
	if !inRange(e.Number, 1, maxNumber) {
		fe[key("number")] = "musí být 1–9999"
	}
	if e.Name != nil && utf8.RuneCountInString(*e.Name) > maxNameLen {
		fe[key("name")] = "nejvýše 200 znaků"
	}
	if e.URL == "" { // an episode without a source (known by its name only) is fine
	} else if !validURL(e.URL) {
		fe[key("url")] = "musí být adresa http nebo https (do 2000 znaků)"
	}
	if !inRange(e.RuntimeMin, 1, maxRuntime) {
		fe[key("runtime_min")] = "musí být 1–600"
	}
	if !inRange(e.Resolution, 1, maxResolution) {
		fe[key("resolution")] = "musí být 1–8640"
	}
}
