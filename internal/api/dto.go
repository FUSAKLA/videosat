package api

import (
	"katalog/internal/catalog"
	"katalog/internal/model"
)

type titleSummary struct {
	ID           int64    `json:"id"`
	Type         string   `json:"type"`
	Name         string   `json:"name"`
	Year         *int     `json:"year"`
	AgeMin       *int     `json:"age_min"`
	AudioLang    *string  `json:"audio_lang"`
	IsDubbed     bool     `json:"is_dubbed"`
	CsfdPercent  *int     `json:"csfd_percent"`
	RuntimeMin   *int     `json:"runtime_min"`
	SeasonCount  int      `json:"season_count"`
	EpisodeCount int      `json:"episode_count"`
	PosterURL    *string  `json:"poster_url"`
	PreviewURL   *string  `json:"preview_url"`
	PlayURL      *string  `json:"play_url"` // film/video; a series uses /titles/{id}/random-episode
	Tags         []string `json:"tags"`
	Pinned       bool     `json:"pinned"`
}

type episodeDTO struct {
	ID          int64   `json:"id"`
	Number      int     `json:"number"`
	Name        *string `json:"name"`
	URL         string  `json:"url"`
	RuntimeMin  *int    `json:"runtime_min"`
	PosterFile  *string `json:"poster_file"`
	PosterURL   *string `json:"poster_url"`
	PreviewFile *string `json:"preview_file"`
	PreviewURL  *string `json:"preview_url"`
}

type seasonDTO struct {
	ID       int64        `json:"id"`
	Number   int          `json:"number"`
	Name     *string      `json:"name"`
	Episodes []episodeDTO `json:"episodes"`
}

type titleDetail struct {
	titleSummary
	OriginalName  *string     `json:"original_name"`
	Description   *string     `json:"description"`
	SubtitleLangs []string    `json:"subtitle_langs"`
	URL           *string     `json:"url"`
	Source        string      `json:"source"`
	CsfdURL       *string     `json:"csfd_url"`
	PosterFile    *string     `json:"poster_file"`
	PreviewFile   *string     `json:"preview_file"`
	Collections   []string    `json:"collections"`
	Director      *string     `json:"director"`
	LastEpisodeID *int64      `json:"last_episode_id"`
	Seasons       []seasonDTO `json:"seasons"`
}

func mediaURL(file *string) *string {
	if file == nil {
		return nil
	}
	u := "/media/" + *file
	return &u
}

func summaryOf(it *catalog.Item) titleSummary {
	return titleSummary{
		ID: it.ID, Type: it.Type, Name: it.Name, Year: it.Year, AgeMin: it.AgeMin, AudioLang: it.AudioLang,
		IsDubbed: it.IsDubbed, CsfdPercent: it.CsfdPercent, RuntimeMin: it.RuntimeMin,
		SeasonCount: it.SeasonCount, EpisodeCount: it.EpisodeCount,
		PosterURL: mediaURL(it.PosterFile), PreviewURL: mediaURL(it.PreviewFile), PlayURL: it.PlayURL, Tags: it.Tags, Pinned: it.Pinned,
	}
}

func episodeOf(e model.Episode) episodeDTO {
	return episodeDTO{ID: e.ID, Number: e.Number, Name: e.Name, URL: e.URL, RuntimeMin: e.RuntimeMin,
		PosterFile: e.PosterFile, PosterURL: mediaURL(e.PosterFile), PreviewFile: e.PreviewFile, PreviewURL: mediaURL(e.PreviewFile)}
}

func seasonOf(s model.Season) seasonDTO {
	d := seasonDTO{ID: s.ID, Number: s.Number, Name: s.Name, Episodes: make([]episodeDTO, len(s.Episodes))}
	for i, e := range s.Episodes {
		d.Episodes[i] = episodeOf(e)
	}
	return d
}

func detailOf(it *catalog.Item) titleDetail {
	d := titleDetail{
		titleSummary: summaryOf(it), OriginalName: it.OriginalName, Description: it.Description,
		SubtitleLangs: it.SubtitleLangs, URL: it.URL, Source: it.Source, CsfdURL: it.CsfdURL,
		PosterFile: it.PosterFile, PreviewFile: it.PreviewFile, Collections: nonNil(it.Collections), Director: it.Director, LastEpisodeID: it.LastEpisodeID, Seasons: make([]seasonDTO, len(it.Seasons)),
	}
	for i, s := range it.Seasons {
		d.Seasons[i] = seasonOf(s)
	}
	return d
}

func nonNil(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}
