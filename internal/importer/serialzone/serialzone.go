// Package serialzone reads the list of episodes of a series on SerialZone (serialzone.cz): the Czech names of the episodes by season,
// for the series whose episodes neither ČSFD nor TMDB list. It reads one page per series, the address made of the name of the series
// ("/serial/ferda-mravenec/epizody/"); nothing is searched.
package serialzone

import (
	"context"
	"errors"
	"fmt"
	"html"
	"io"
	"net/http"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

// ErrNotFound means SerialZone has no series of that address, or it is another series (its year does not fit).
var ErrNotFound = errors.New("not on SerialZone")

// List is the list of episodes of a series.
type List struct {
	Episodes   []Episode
	EpisodeMin int // the usual length of an episode in minutes (the length of the seasons by the count of their episodes), 0 = not known
}

// Episode is an episode in the list.
type Episode struct {
	Season, Number int
	Name           string
}

// Client fetches the pages, politely: a pause before every request and its own User-Agent.
type Client struct {
	HTTP      *http.Client
	Base      string        // https://www.serialzone.cz (replaced in tests)
	Pause     time.Duration // the wait before every request
	UserAgent string
}

// NewClient makes a client with the usual pause.
func NewClient() *Client {
	return &Client{HTTP: &http.Client{Timeout: 20 * time.Second}, Base: "https://www.serialzone.cz", Pause: 2 * time.Second,
		UserAgent: "videosat-home (personal film catalogue; reads the list of episodes of a series the owner imports)"}
}

const maxPageBytes = 4 << 20

// Episodes reads the list of episodes of the series whose address is slug ("ferda-mravenec"). With year (the first year of the series,
// 0 = not known) a list whose episodes were first aired more than two years away from it is another series of the name (ErrNotFound).
func (c *Client) Episodes(ctx context.Context, slug string, year int) (List, error) {
	if slug == "" || strings.ContainsAny(slug, "/?#") {
		return List{}, ErrNotFound
	}
	if c.Pause > 0 {
		select {
		case <-time.After(c.Pause):
		case <-ctx.Done():
			return List{}, ctx.Err()
		}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.Base+"/serial/"+slug+"/epizody/", nil)
	if err != nil {
		return List{}, err
	}
	req.Header.Set("User-Agent", c.UserAgent)
	req.Header.Set("Accept", "text/html")
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return List{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		return List{}, ErrNotFound
	}
	if resp.StatusCode != http.StatusOK {
		return List{}, fmt.Errorf("SerialZone: HTTP %d", resp.StatusCode)
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, maxPageBytes))
	if err != nil {
		return List{}, err
	}
	page := string(b)
	eps := Parse(page)
	if len(eps) == 0 {
		return List{}, ErrNotFound
	}
	if year > 0 {
		if first := firstYear(page); first > 0 && (first < year-2 || first > year+2) {
			return List{}, fmt.Errorf("%s (first aired %d, not %d): %w", slug, first, year, ErrNotFound)
		}
	}
	return List{Episodes: eps, EpisodeMin: episodeMin(page, eps)}, nil
}

// reSeasonLength is the length of a season in its head: `<div class="sn2">1.</div>série</div><div …>~ 10 hod. 50 min.</div>`
var reSeasonLength = regexp.MustCompile(`(?s)class="sn2">\s*(\d+)\.\s*</div>.{0,200}?~\s*(?:(\d+)\s*hod\.)?\s*(?:(\d+)\s*min\.)?`)

// episodeMin is the median of the lengths of the seasons divided by the counts of their episodes (0 = the page gives no length).
func episodeMin(page string, eps []Episode) int {
	count := map[int]int{}
	for _, e := range eps {
		count[e.Season]++
	}
	var per []int
	for _, m := range reSeasonLength.FindAllStringSubmatch(page, -1) {
		season, _ := strconv.Atoi(m[1])
		h, _ := strconv.Atoi(m[2])
		mins, _ := strconv.Atoi(m[3])
		if total := h*60 + mins; total > 0 && count[season] > 0 {
			per = append(per, (total+count[season]/2)/count[season])
		}
	}
	if len(per) == 0 {
		return 0
	}
	sort.Ints(per)
	return per[len(per)/2]
}

var (
	// reRow is an episode of the list: `<span class="sunr" title="">01&times;01</span> Jak se Beruška topila <span class="font12">(…)`
	reRow = regexp.MustCompile(`(?s)<span class="sunr"[^>]*>\s*(\d{1,3})\s*(?:&times;|×|x)\s*(\d{1,4})\s*</span>(.*?)(?:<span|</h2>)`)
	// reAired is the first airing of an episode: "Původní premiéra: v roce 1984", or the date of the list ("19.&nbsp;10.&nbsp;2016")
	reAired = regexp.MustCompile(`v roce ((?:19|20)\d{2})`)
	reTags  = regexp.MustCompile(`<[^>]+>`)
)

// Parse reads the episodes of a page of the list of episodes.
func Parse(page string) []Episode {
	var out []Episode
	seen := map[[2]int]bool{}
	for _, m := range reRow.FindAllStringSubmatch(page, -1) {
		season, _ := strconv.Atoi(m[1])
		number, _ := strconv.Atoi(m[2])
		name := strings.Join(strings.Fields(html.UnescapeString(reTags.ReplaceAllString(m[3], " "))), " ")
		key := [2]int{season, number}
		if season < 1 || number < 1 || name == "" || seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, Episode{Season: season, Number: number, Name: name})
	}
	return out
}

// firstYear is the earliest year an episode of the list was first aired (0 = the page does not say).
func firstYear(page string) int {
	first := 0
	for _, m := range reAired.FindAllStringSubmatch(page, -1) {
		if y, _ := strconv.Atoi(m[1]); first == 0 || y < first {
			first = y
		}
	}
	return first
}
