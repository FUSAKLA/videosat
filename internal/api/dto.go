package api

import (
	"videosat/internal/catalog"
	"videosat/internal/model"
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
	URL         *string `json:"url"` // null: known by its name only, no recording yet
	Missing     bool    `json:"missing"`
	RuntimeMin  *int    `json:"runtime_min"`
	Resolution  *int    `json:"resolution"` // the height of the picture in pixels, null = not known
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
	Resolution    *int        `json:"resolution"` // film/video: the height of the picture of the recording in pixels, null = not known
	Source        string      `json:"source"`
	CsfdURL       *string     `json:"csfd_url"`
	PosterFile    *string     `json:"poster_file"`
	PreviewFile   *string     `json:"preview_file"`
	Collections   []string    `json:"collections"`
	Director      *string     `json:"director"`
	Country       *string     `json:"country"`
	Seen          bool        `json:"seen"`
	Locked        bool        `json:"locked"` // the importer leaves the title alone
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
	var u *string
	if !e.Missing() {
		u = &e.URL
	}
	return episodeDTO{ID: e.ID, Number: e.Number, Name: e.Name, URL: u, Missing: e.Missing(), RuntimeMin: e.RuntimeMin, Resolution: e.Resolution,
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
		SubtitleLangs: it.SubtitleLangs, URL: it.URL, Resolution: it.Resolution, Source: it.Source, CsfdURL: it.CsfdURL,
		PosterFile: it.PosterFile, PreviewFile: it.PreviewFile, Collections: nonNil(it.Collections), Director: it.Director, Country: it.Country, Seen: it.Seen, Locked: it.Locked, LastEpisodeID: it.LastEpisodeID, Seasons: make([]seasonDTO, len(it.Seasons)),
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
