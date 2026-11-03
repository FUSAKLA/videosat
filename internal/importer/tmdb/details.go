package tmdb

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"strconv"
)

// Details is what TMDB knows about a title beyond the search result.
type Details struct {
	Runtime     int      // minutes: the length of a film, the usual length of an episode of a series; 0 = unknown
	Countries   []string // ISO 3166-1 codes of the countries of origin (production countries of a film)
	BackdropURL string   // the 16:9 picture, 1280 px wide ("" when there is none)
	PosterURL   string   // the portrait poster, 780 px wide ("" when there is none)
}

// maxImageBytes bounds a downloaded picture.
const maxImageBytes = 10 << 20

// Details reads the page of a title that Find or Backdrop matched (id is Result.ID).
func (c *Client) Details(ctx context.Context, id int, series bool) (Details, error) {
	kind := "movie"
	if series {
		kind = "tv"
	}
	var in struct {
		Runtime        int   `json:"runtime"`
		EpisodeRunTime []int `json:"episode_run_time"`
		Production     []struct {
			Code string `json:"iso_3166_1"`
		} `json:"production_countries"`
		Origin       []string `json:"origin_country"`
		BackdropPath string   `json:"backdrop_path"`
		PosterPath   string   `json:"poster_path"`
	}
	if err := c.get(ctx, "/"+kind+"/"+strconv.Itoa(id), map[string][]string{"language": {"cs-CZ"}}, &in); err != nil {
		return Details{}, err
	}
	d := Details{Runtime: in.Runtime}
	if d.Runtime == 0 && len(in.EpisodeRunTime) > 0 {
		d.Runtime = in.EpisodeRunTime[0]
	}
	for _, code := range in.Origin {
		d.Countries = appendUnique(d.Countries, code)
	}
	for _, p := range in.Production {
		d.Countries = appendUnique(d.Countries, p.Code)
	}
	base := c.ImageBase
	if base == "" {
		base = imageBase
	}
	if in.BackdropPath != "" {
		d.BackdropURL = base + "/w1280" + in.BackdropPath
	}
	if in.PosterPath != "" {
		d.PosterURL = base + "/w780" + in.PosterPath
	}
	return d, nil
}

// Download fetches a picture of TMDB (the image host needs no key).
func (c *Client) Download(ctx context.Context, url string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("TMDB image: HTTP %d", resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxImageBytes+1))
	if err != nil {
		return nil, err
	}
	if len(data) > maxImageBytes {
		return nil, fmt.Errorf("TMDB image is larger than %d MB", maxImageBytes>>20)
	}
	return data, nil
}
