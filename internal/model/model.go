// Package model obsahuje typy katalogu, validaci a normalizaci.
package model

import "time"

const (
	TypeFilm   = "film"
	TypeSeries = "series"
	TypeVideo  = "video"
)

const (
	KindPoster     = "poster"
	KindPreview    = "preview"
	KindBackground = "background"
)

type Episode struct {
	ID          int64
	Number      int
	Name        *string
	URL         string
	RuntimeMin  *int
	PosterFile  *string
	PreviewFile *string
}

type Season struct {
	ID       int64
	Number   int
	Name     *string
	Episodes []Episode
}

type Title struct {
	ID            int64
	Type          string
	Name          string
	OriginalName  *string
	Description   *string
	Year          *int
	AgeMin        *int
	AudioLang     *string
	IsDubbed      bool
	SubtitleLangs []string
	URL           *string
	Source        string
	RuntimeMin    *int
	CsfdPercent   *int
	CsfdURL       *string
	PosterFile    *string
	PreviewFile   *string
	Director      *string  // directors separated by commas; the first one makes the automatic collection
	Collections   []string // names of the groups the title belongs to (each is one tile in the catalog)
	Pinned        bool     // shown first in the catalog
	LastEpisodeID *int64   // the episode of a series played last (set by playing, not by editing)
	PlayCount     int      // how many times the title was played (set by playing, not by editing)
	TmdbID        *int     // the title on TMDB and its score in percent: set by the importer's lookup, not by editing
	TmdbPercent   *int
	CreatedAt     time.Time
	UpdatedAt     time.Time
	Tags          []string
	Seasons       []Season
}

type MediaFile struct {
	File      string    `json:"file"`
	Kind      string    `json:"kind"`
	Bytes     int64     `json:"bytes"`
	Width     int       `json:"width"`
	Height    int       `json:"height"`
	CreatedAt time.Time `json:"-"`
}

// TitleInput is the body of creating and (after merging with the existing record) updating a title.
type TitleInput struct {
	Type          string        `json:"type"`
	Name          string        `json:"name"`
	OriginalName  *string       `json:"original_name"`
	Description   *string       `json:"description"`
	Year          *int          `json:"year"`
	AgeMin        *int          `json:"age_min"`
	AudioLang     *string       `json:"audio_lang"`
	IsDubbed      bool          `json:"is_dubbed"`
	SubtitleLangs []string      `json:"subtitle_langs"`
	URL           *string       `json:"url"`
	RuntimeMin    *int          `json:"runtime_min"`
	CsfdPercent   *int          `json:"csfd_percent"`
	CsfdURL       *string       `json:"csfd_url"`
	PosterFile    *string       `json:"poster_file"`
	PreviewFile   *string       `json:"preview_file"`
	Director      *string       `json:"director"`
	Collections   []string      `json:"collections"`
	Pinned        bool          `json:"pinned"`
	Tags          []string      `json:"tags"`
	Seasons       []SeasonInput `json:"seasons,omitempty"`
}

type SeasonInput struct {
	Number   *int           `json:"number"`
	Name     *string        `json:"name"`
	Episodes []EpisodeInput `json:"episodes,omitempty"`
}

type EpisodeInput struct {
	Number      *int    `json:"number"`
	Name        *string `json:"name"`
	URL         string  `json:"url"`
	RuntimeMin  *int    `json:"runtime_min"`
	PosterFile  *string `json:"poster_file"`
	PreviewFile *string `json:"preview_file"`
}

// Input converts a stored title back to an input (the basis of the JSON merge on PATCH).
func (t *Title) Input() TitleInput {
	return TitleInput{
		Type: t.Type, Name: t.Name, OriginalName: cp(t.OriginalName), Description: cp(t.Description),
		Year: cp(t.Year), AgeMin: cp(t.AgeMin), AudioLang: cp(t.AudioLang), IsDubbed: t.IsDubbed,
		SubtitleLangs: append([]string(nil), t.SubtitleLangs...), URL: cp(t.URL),
		RuntimeMin: cp(t.RuntimeMin), CsfdPercent: cp(t.CsfdPercent), CsfdURL: cp(t.CsfdURL),
		PosterFile: cp(t.PosterFile), PreviewFile: cp(t.PreviewFile), Director: cp(t.Director), Collections: append([]string(nil), t.Collections...), Pinned: t.Pinned, Tags: append([]string(nil), t.Tags...),
	}
}

func (e *Episode) Input() EpisodeInput {
	n := e.Number
	return EpisodeInput{Number: &n, Name: cp(e.Name), URL: e.URL, RuntimeMin: cp(e.RuntimeMin), PosterFile: cp(e.PosterFile), PreviewFile: cp(e.PreviewFile)}
}

func (s *Season) Input() SeasonInput {
	n := s.Number
	return SeasonInput{Number: &n, Name: cp(s.Name)}
}

func cp[T any](p *T) *T {
	if p == nil {
		return nil
	}
	v := *p
	return &v
}
