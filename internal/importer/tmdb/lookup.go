package tmdb

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strconv"
	"strings"
)

// reURL finds the kind and the id in the address of a TMDB page ("https://www.themoviedb.org/tv/66222-mikulasovy-patalie/seasons").
var reURL = regexp.MustCompile(`(?i)(?:themoviedb\.org/|^\s*)(movie|tv)[/:](\d+)`)

// ErrNotRef means that the text is not an address of a film or a series on TMDB.
var ErrNotRef = errors.New("not an address of a film or series on themoviedb.org")

// ParseRef reads a TMDB page address (also "tv/66222" or "movie:603") and returns whether it is a series, and the id.
func ParseRef(ref string) (series bool, id int, err error) {
	m := reURL.FindStringSubmatch(ref)
	if m == nil {
		return false, 0, fmt.Errorf("%q: %w", ref, ErrNotRef)
	}
	id, _ = strconv.Atoi(m[2])
	return strings.EqualFold(m[1], "tv"), id, nil
}

// Info is what the catalog needs to know about one film or series.
type Info struct {
	ID           int
	Series       bool
	Name         string // the Czech name (the original one when TMDB has no Czech)
	OriginalName string
	Aliases      []string // the other names that recordings may have: the original and the Czech and Slovak alternatives
	Year         int
	Overview     string
	Directors    []string    // the creators of a series
	Rating       int         // user score in percent, 0 = none
	Runtime      int         // film: minutes, 0 = unknown
	EpisodeMin   int         // series: the usual length of an episode in minutes, 0 = unknown
	Seasons      map[int]int // series: season number -> episode count, without specials
	Genres       []string
}

// Lookup loads the film or series with the id.
func (c *Client) Lookup(ctx context.Context, series bool, id int) (Info, error) {
	kind, extra := "movie", "alternative_titles,credits"
	if series {
		kind, extra = "tv", "alternative_titles"
	}
	var d struct {
		Title          string  `json:"title"`
		OriginalTitle  string  `json:"original_title"`
		Name           string  `json:"name"`
		OriginalName   string  `json:"original_name"`
		Overview       string  `json:"overview"`
		ReleaseDate    string  `json:"release_date"`
		FirstAirDate   string  `json:"first_air_date"`
		Runtime        int     `json:"runtime"`
		EpisodeRunTime []int   `json:"episode_run_time"`
		VoteAverage    float64 `json:"vote_average"`
		VoteCount      int     `json:"vote_count"`
		Genres         []struct {
			Name string `json:"name"`
		} `json:"genres"`
		CreatedBy []struct {
			Name string `json:"name"`
		} `json:"created_by"`
		Seasons []struct {
			Number       int `json:"season_number"`
			EpisodeCount int `json:"episode_count"`
		} `json:"seasons"`
		Alt struct {
			Titles  []altTitle `json:"titles"`  // films
			Results []altTitle `json:"results"` // series
		} `json:"alternative_titles"`
		Credits struct {
			Crew []struct {
				Name string `json:"name"`
				Job  string `json:"job"`
			} `json:"crew"`
		} `json:"credits"`
	}
	params := url.Values{"language": {"cs-CZ"}, "append_to_response": {extra}}
	if err := c.get(ctx, "/"+kind+"/"+strconv.Itoa(id), params, &d); err != nil {
		if strings.Contains(err.Error(), "HTTP 404") {
			return Info{}, ErrNoMatch
		}
		return Info{}, err
	}
	out := Info{ID: id, Series: series, Overview: strings.TrimSpace(d.Overview), Runtime: d.Runtime}
	out.Name, out.OriginalName = firstNonEmpty(d.Title, d.Name), firstNonEmpty(d.OriginalTitle, d.OriginalName)
	if d.VoteCount > 0 {
		out.Rating = int(d.VoteAverage*10 + 0.5)
	}
	date := firstNonEmpty(d.ReleaseDate, d.FirstAirDate)
	if len(date) >= 4 {
		out.Year, _ = strconv.Atoi(date[:4])
	}
	for _, g := range d.Genres {
		out.Genres = append(out.Genres, g.Name)
	}
	if series {
		if len(d.EpisodeRunTime) > 0 {
			out.EpisodeMin = d.EpisodeRunTime[0]
		}
		for _, m := range d.CreatedBy {
			out.Directors = appendUnique(out.Directors, m.Name)
		}
		out.Seasons = map[int]int{}
		for _, s := range d.Seasons {
			if s.Number > 0 {
				out.Seasons[s.Number] = s.EpisodeCount
			}
		}
	} else {
		for _, m := range d.Credits.Crew {
			if m.Job == "Director" {
				out.Directors = appendUnique(out.Directors, m.Name)
			}
		}
	}
	// the names a recording may have: the original and what the Czech and Slovak markets call it
	seen := map[string]bool{norm(out.Name): true}
	add := func(s string) {
		if k := norm(s); k != "" && !seen[k] && len(out.Aliases) < 6 {
			seen[k] = true
			out.Aliases = append(out.Aliases, strings.TrimSpace(s))
		}
	}
	add(out.OriginalName)
	for _, a := range append(d.Alt.Titles, d.Alt.Results...) {
		if a.Region == "CZ" || a.Region == "SK" {
			add(a.Title)
		}
	}
	if out.Name == "" {
		return Info{}, errors.New("TMDB returned no name")
	}
	return out, nil
}

type altTitle struct {
	Region string `json:"iso_3166_1"`
	Title  string `json:"title"`
}

func firstNonEmpty(s ...string) string {
	for _, x := range s {
		if strings.TrimSpace(x) != "" {
			return strings.TrimSpace(x)
		}
	}
	return ""
}

// Suggestion is one hit of the search: enough to tell the right film or series apart from the others of the same name.
type Suggestion struct {
	ID           int    `json:"id"`
	Kind         string `json:"kind"` // film | series
	Name         string `json:"name"`
	OriginalName string `json:"original_name,omitempty"`
	Year         int    `json:"year,omitempty"`
	Overview     string `json:"overview,omitempty"`
	Poster       string `json:"poster,omitempty"` // a small picture
	URL          string `json:"url"`
}

const maxSuggestions = 8

// Search looks films and series up by what the person has typed so far (the people of TMDB are left out).
func (c *Client) Search(ctx context.Context, query string) ([]Suggestion, error) {
	query = strings.TrimSpace(query)
	if len([]rune(query)) < 2 {
		return []Suggestion{}, nil
	}
	var page struct {
		Results []struct {
			ID            int    `json:"id"`
			MediaType     string `json:"media_type"`
			Title         string `json:"title"`
			OriginalTitle string `json:"original_title"`
			Name          string `json:"name"`
			OriginalName  string `json:"original_name"`
			ReleaseDate   string `json:"release_date"`
			FirstAirDate  string `json:"first_air_date"`
			Overview      string `json:"overview"`
			PosterPath    string `json:"poster_path"`
		} `json:"results"`
	}
	params := url.Values{"query": {query}, "language": {"cs-CZ"}, "include_adult": {"false"}}
	if err := c.get(ctx, "/search/multi", params, &page); err != nil {
		return nil, err
	}
	base := c.ImageBase
	if base == "" {
		base = imageBase
	}
	out := []Suggestion{}
	for _, r := range page.Results {
		if r.MediaType != "movie" && r.MediaType != "tv" || len(out) >= maxSuggestions {
			continue
		}
		s := Suggestion{ID: r.ID, Kind: "film", Name: firstNonEmpty(r.Title, r.Name), OriginalName: firstNonEmpty(r.OriginalTitle, r.OriginalName), Overview: shorten(r.Overview, 200)}
		path := "movie"
		if r.MediaType == "tv" {
			s.Kind, path = "series", "tv"
		}
		if d := firstNonEmpty(r.ReleaseDate, r.FirstAirDate); len(d) >= 4 {
			s.Year, _ = strconv.Atoi(d[:4])
		}
		if s.OriginalName == s.Name {
			s.OriginalName = ""
		}
		if r.PosterPath != "" {
			s.Poster = base + "/w92" + r.PosterPath
		}
		s.URL = "https://www.themoviedb.org/" + path + "/" + strconv.Itoa(r.ID)
		out = append(out, s)
	}
	return out, nil
}

func shorten(s string, n int) string {
	s = strings.TrimSpace(s)
	if r := []rune(s); len(r) > n {
		return strings.TrimSpace(string(r[:n])) + "…"
	}
	return s
}

// EpisodeInfo is an episode of a season as TMDB knows it.
type EpisodeInfo struct {
	Name    string
	Runtime int // minutes, 0 = unknown
}

// SeasonEpisodes returns the episodes of a season with their Czech names and lengths (episode number -> info). Episodes
// whose name TMDB only made up ("Epizoda 5", "3. epizoda") are left out.
func (c *Client) SeasonEpisodes(ctx context.Context, id, season int) (map[int]EpisodeInfo, error) {
	return c.seasonEpisodes(ctx, id, season, "cs-CZ")
}

// SeasonEpisodesEnglish is SeasonEpisodes with the English names: what many recordings are named by, so a name of the catalog can be
// recognized as the English name of its episode (and the number of the episode as the right one).
func (c *Client) SeasonEpisodesEnglish(ctx context.Context, id, season int) (map[int]EpisodeInfo, error) {
	return c.seasonEpisodes(ctx, id, season, "en-US")
}

func (c *Client) seasonEpisodes(ctx context.Context, id, season int, language string) (map[int]EpisodeInfo, error) {
	var sn struct {
		Episodes []struct {
			Number  int    `json:"episode_number"`
			Name    string `json:"name"`
			Runtime int    `json:"runtime"`
		} `json:"episodes"`
	}
	if err := c.get(ctx, "/tv/"+strconv.Itoa(id)+"/season/"+strconv.Itoa(season), url.Values{"language": {language}}, &sn); err != nil {
		return nil, err
	}
	out := map[int]EpisodeInfo{}
	for _, e := range sn.Episodes {
		if n := strings.TrimSpace(e.Name); n != "" && !reGeneric.MatchString(n) {
			out[e.Number] = EpisodeInfo{Name: n, Runtime: e.Runtime}
		}
	}
	return out, nil
}

// MatchID finds the one film or series the query means and returns its id, whether or not TMDB knows its creators or has a
// description (Find insists on one of them). ErrNoMatch and ErrAmbiguous are the expected outcomes.
func (c *Client) MatchID(ctx context.Context, q Query) (int, error) {
	cand, err := c.match(ctx, q)
	if err != nil {
		return 0, err
	}
	return cand.ID, nil
}
