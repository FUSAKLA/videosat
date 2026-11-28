// Package tmdb looks up the director of a film (or the creator of a series) on The Movie Database. A result is returned only
// when exactly one title matches by name (and by year, when it is known), so a wrong person is never written to the catalog.
package tmdb

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"videosat/internal/model"
)

const defaultBase = "https://api.themoviedb.org/3"

// imageBase is where the pictures are (the size is part of the path: w1280 is 1280 px wide).
const imageBase = "https://image.tmdb.org/t/p"

var (
	// ErrNoMatch means that nothing on TMDB matches the name (and year).
	ErrNoMatch = errors.New("no match")
	// ErrAmbiguous means that more than one title matches, so the choice is left to a person.
	ErrAmbiguous = errors.New("more than one match")
)

// Query describes the title to look up.
type Query struct {
	Series bool     // a series (its creators are returned), otherwise a film (its directors)
	Names  []string // the name in the catalog, the original name, other names
	Year   int      // 0 = unknown
}

// Result is what was found.
type Result struct {
	ID           int
	Directors    []string
	Year         int
	Rating       int    // user score in percent, 0 = none
	Overview     string // the description in Czech (empty when TMDB has none)
	OriginalName string // the original title
}

// Client talks to the TMDB API.
type Client struct {
	Key  string // an API key (v3) or a read access token (v4, starts with "eyJ")
	Base string // default https://api.themoviedb.org/3
	// ImageBase is where the pictures are (default https://image.tmdb.org/t/p).
	ImageBase string
	HTTP      *http.Client
	// Pause is the wait before every request (TMDB allows dozens per second; this is only politeness).
	Pause time.Duration
}

func New(key string) *Client {
	return &Client{Key: key, HTTP: &http.Client{Timeout: 20 * time.Second}, Pause: 150 * time.Millisecond}
}

func (c *Client) get(ctx context.Context, path string, params url.Values, out any) error {
	base := c.Base
	if base == "" {
		base = defaultBase
	}
	if params == nil {
		params = url.Values{}
	}
	bearer := strings.HasPrefix(c.Key, "eyJ")
	if !bearer {
		params.Set("api_key", c.Key)
	}
	req, err := http.NewRequestWithContext(ctx, "GET", base+path+"?"+params.Encode(), nil)
	if err != nil {
		return err
	}
	if bearer {
		req.Header.Set("Authorization", "Bearer "+c.Key)
	}
	req.Header.Set("Accept", "application/json")
	if c.Pause > 0 {
		select {
		case <-time.After(c.Pause):
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusUnauthorized {
		return errors.New("TMDB refused the key (HTTP 401)")
	}
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("TMDB: HTTP %d", resp.StatusCode)
	}
	return json.NewDecoder(resp.Body).Decode(out)
}

type candidate struct {
	ID            int     `json:"id"`
	Title         string  `json:"title"`
	OriginalTitle string  `json:"original_title"`
	Name          string  `json:"name"`
	OriginalName  string  `json:"original_name"`
	ReleaseDate   string  `json:"release_date"`
	FirstAirDate  string  `json:"first_air_date"`
	BackdropPath  string  `json:"backdrop_path"`
	Overview      string  `json:"overview"`
	VoteAverage   float64 `json:"vote_average"`
	VoteCount     int     `json:"vote_count"`
}

func (c candidate) names() []string {
	return []string{c.Title, c.OriginalTitle, c.Name, c.OriginalName}
}

func (c candidate) year() int {
	d := c.ReleaseDate
	if d == "" {
		d = c.FirstAirDate
	}
	if len(d) < 4 {
		return 0
	}
	y, _ := strconv.Atoi(d[:4])
	return y
}

// norm compares names without diacritics, letter case and punctuation.
func norm(s string) string {
	var b strings.Builder
	space := true
	for _, r := range model.Fold(s) {
		if r >= 'a' && r <= 'z' || r >= '0' && r <= '9' {
			b.WriteRune(r)
			space = false
		} else if !space {
			b.WriteByte(' ')
			space = true
		}
	}
	return strings.TrimSpace(b.String())
}

func sameName(c candidate, want map[string]bool) bool {
	for _, n := range c.names() {
		if n != "" && want[norm(n)] {
			return true
		}
	}
	return false
}

// match finds the one title the query means. ErrNoMatch and ErrAmbiguous are expected outcomes, other errors are failures of the
// service.
func (c *Client) match(ctx context.Context, q Query) (candidate, error) {
	kind := "movie"
	if q.Series {
		kind = "tv"
	}
	want := map[string]bool{}
	for _, n := range q.Names {
		if k := norm(n); k != "" {
			want[k] = true
		}
	}
	if len(want) == 0 {
		return candidate{}, ErrNoMatch
	}
	found := map[int]candidate{}
	for _, n := range q.Names {
		if strings.TrimSpace(n) == "" {
			continue
		}
		var page struct {
			Results []candidate `json:"results"`
		}
		params := url.Values{"query": {n}, "language": {"cs-CZ"}, "include_adult": {"false"}}
		if err := c.get(ctx, "/search/"+kind, params, &page); err != nil {
			return candidate{}, err
		}
		for _, cand := range page.Results {
			if !sameName(cand, want) {
				continue
			}
			if y := cand.year(); q.Year != 0 && (y == 0 || y < q.Year-1 || y > q.Year+1) {
				continue
			}
			found[cand.ID] = cand
		}
	}
	switch len(found) {
	case 0:
		return candidate{}, ErrNoMatch
	case 1:
	default:
		return candidate{}, ErrAmbiguous
	}
	var cand candidate
	for _, cand = range found {
	}
	return cand, nil
}

// Backdrop returns the address of the backdrop (a 16:9 picture, width 1280 px; the media library shrinks it to the poster limit) of the title, ErrNoMatch when there is none.
func (c *Client) Backdrop(ctx context.Context, q Query) (string, error) {
	cand, err := c.match(ctx, q)
	if err != nil {
		return "", err
	}
	if cand.BackdropPath == "" {
		return "", ErrNoMatch
	}
	base := c.ImageBase
	if base == "" {
		base = imageBase
	}
	return base + "/w1280" + cand.BackdropPath, nil
}

// Find looks the title up and returns its directors (the creators of a series). ErrNoMatch and ErrAmbiguous are expected
// outcomes, other errors are failures of the service.
func (c *Client) Find(ctx context.Context, q Query) (Result, error) {
	cand, err := c.match(ctx, q)
	if err != nil {
		return Result{}, err
	}
	credits := "movie"
	if q.Series {
		credits = "tv"
	}
	var dirs []string
	if q.Series {
		dirs, err = c.creators(ctx, cand.ID)
	} else {
		dirs, err = c.directors(ctx, cand.ID, credits)
	}
	if err != nil {
		return Result{}, err
	}
	orig := cand.OriginalTitle
	if q.Series {
		orig = cand.OriginalName
	}
	rating := 0
	if cand.VoteCount > 0 {
		rating = int(cand.VoteAverage*10 + 0.5)
	}
	res := Result{Rating: rating, ID: cand.ID, Directors: dirs, Year: cand.year(), Overview: strings.TrimSpace(cand.Overview), OriginalName: strings.TrimSpace(orig)}
	if len(dirs) == 0 && res.Overview == "" {
		return Result{}, ErrNoMatch
	}
	return res, nil
}

func (c *Client) directors(ctx context.Context, id int, kind string) ([]string, error) {
	var cr struct {
		Crew []struct {
			Name string `json:"name"`
			Job  string `json:"job"`
		} `json:"crew"`
	}
	if err := c.get(ctx, "/"+kind+"/"+strconv.Itoa(id)+"/credits", nil, &cr); err != nil {
		return nil, err
	}
	var out []string
	for _, m := range cr.Crew {
		if m.Job == "Director" {
			out = appendUnique(out, m.Name)
		}
	}
	return out, nil
}

func (c *Client) creators(ctx context.Context, id int) ([]string, error) {
	var tv struct {
		CreatedBy []struct {
			Name string `json:"name"`
		} `json:"created_by"`
	}
	if err := c.get(ctx, "/tv/"+strconv.Itoa(id), nil, &tv); err != nil {
		return nil, err
	}
	var out []string
	for _, m := range tv.CreatedBy {
		out = appendUnique(out, m.Name)
	}
	return out, nil
}

// Seasons returns the number of episodes of every season of the series (season number -> count); the specials (season 0)
// are left out. It tells how many seasons and episodes a series has, so a recording numbered outside of it is a mistake.
func (c *Client) Seasons(ctx context.Context, id int) (map[int]int, error) {
	var tv struct {
		Seasons []struct {
			Number       int `json:"season_number"`
			EpisodeCount int `json:"episode_count"`
		} `json:"seasons"`
	}
	if err := c.get(ctx, "/tv/"+strconv.Itoa(id), url.Values{"language": {"cs-CZ"}}, &tv); err != nil {
		return nil, err
	}
	out := map[int]int{}
	for _, s := range tv.Seasons {
		if s.Number > 0 {
			out[s.Number] = s.EpisodeCount
		}
	}
	return out, nil
}

// reGeneric matches the names TMDB makes up when it has no real one ("Epizoda 5", "Episode 5").
var reGeneric = regexp.MustCompile(`(?i)^\s*((epizoda|episode|díl|dil)\s*\d*|\d+\.\s*(epizoda|díl))\s*$`)

// EpisodeNames returns the Czech names of the episodes of a season (episode number -> name). Episodes without a real name
// are left out.
func (c *Client) EpisodeNames(ctx context.Context, id, season int) (map[int]string, error) {
	var sn struct {
		Episodes []struct {
			Number int    `json:"episode_number"`
			Name   string `json:"name"`
		} `json:"episodes"`
	}
	if err := c.get(ctx, "/tv/"+strconv.Itoa(id)+"/season/"+strconv.Itoa(season), url.Values{"language": {"cs-CZ"}}, &sn); err != nil {
		return nil, err
	}
	out := map[int]string{}
	for _, e := range sn.Episodes {
		if n := strings.TrimSpace(e.Name); n != "" && !reGeneric.MatchString(n) {
			out[e.Number] = n
		}
	}
	return out, nil
}

func appendUnique(list []string, s string) []string {
	s = strings.TrimSpace(s)
	if s == "" {
		return list
	}
	for _, x := range list {
		if x == s {
			return list
		}
	}
	return append(list, s)
}
