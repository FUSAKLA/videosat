// Package csfd reads the pages of films, series and their seasons on ČSFD (csfd.cz). ČSFD has no API, so this reads the HTML
// of the pages that the owner points to with a link, one page at a time, with a pause and under its own name. It never uses
// the search of the site (its robots.txt forbids it), only the pages /film/<id>-<slug>/….
package csfd

import (
	"context"
	"errors"
	"fmt"
	"html"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// ErrNotPage means that the address is not a page of a film or a series on ČSFD.
var ErrNotPage = errors.New("not an address of a film or series on csfd.cz")

// ErrNoData means that the page was read but does not look like a page of a film or series (the site changed?).
var ErrNoData = errors.New("the ČSFD page has no title")

// Season is a season as the page of the series lists it.
type Season struct {
	Number   int
	URL      string
	Year     int
	Episodes int // how many episodes the series page says the season has
}

// Show is a film or a series.
type Show struct {
	ID          int
	URL         string // https://www.csfd.cz/film/<id>-<slug>/
	Series      bool
	Name        string
	OtherNames  []string
	Year        int // the first year
	Runtime     int // minutes: the length of a film; of a series the whole length of all its episodes; 0 = unknown
	EpisodeMin  int // series: the usual length of an episode ("Minutáž: 9 min"); 0 = unknown
	Country     string
	Genres      []string
	Directors   []string
	Description string
	Rating      int // percent, 0 = not rated
	Tags        []string
	// Pictures are the addresses of the pictures of the page (og:image), the stills of the film (landscape) before the poster.
	Pictures []string
	Seasons  []Season
	// Episodes are the episodes of a series that has no list of seasons (one season): the page lists them with "(E01)".
	Episodes []Episode
}

// Episode is an episode on the page of a season.
type Episode struct {
	Season, Number int
	Name           string
	URL            string
}

var (
	rePage     = regexp.MustCompile(`(?i)^(?:https?://)?(?:www\.)?csfd\.cz/film/(\d+)-([a-z0-9-]+)`)
	reH1       = regexp.MustCompile(`(?s)<h1[^>]*>(.*?)</h1>`)
	reType     = regexp.MustCompile(`(?s)<span class="type">\((.*?)\)</span>`)
	reNames    = regexp.MustCompile(`(?s)<ul class="film-names">(.*?)</ul>`)
	reLI       = regexp.MustCompile(`(?s)<li[^>]*>(.*?)</li>`)
	reGenres   = regexp.MustCompile(`(?s)<div class="genres">(.*?)</div>`)
	reOrigin   = regexp.MustCompile(`(?s)<div class="origin">(.*?)</div>`)
	reRating   = regexp.MustCompile(`(?s)<div class="film-rating-average[^"]*">\s*(\d+)\s*%`)
	rePlot     = regexp.MustCompile(`(?s)<div class="plot-full[^"]*">(.*?)</div>`)
	reTags     = regexp.MustCompile(`(?s)<div class="updated-box-content updated-box-content-tags">(.*?)</div>`)
	reAnchor   = regexp.MustCompile(`(?s)<a [^>]*>(.*?)</a>`)
	reLDType   = regexp.MustCompile(`"@type"\s*:\s*"(Movie|TVSeries|TVEpisode|TVSeason)"`)
	reLDDir    = regexp.MustCompile(`(?s)"director"\s*:\s*\[(.*?)\]`)
	reLDName   = regexp.MustCompile(`"name"\s*:\s*"((?:[^"\\]|\\.)*)"`)
	reList     = regexp.MustCompile(`(?s)<div class="film-episodes-list">(.*?)</ul>`)
	reItem     = regexp.MustCompile(`(?s)<li>\s*<h3 class="film-title-inline">(.*?)</h3>\s*</li>`)
	reItemLink = regexp.MustCompile(`(?s)<a href="([^"]+)" class="film-title-name">(.*?)</a>`)
	reSeasonNo = regexp.MustCompile(`(?i)S[ée]rie\s+(\d+)`)
	reCount    = regexp.MustCompile(`(\d+)\s+epizod`)
	reSxE      = regexp.MustCompile(`\(S(\d+)E(\d+)\)`)
	reE        = regexp.MustCompile(`\(E(\d+)\)`)
	reMinutage = regexp.MustCompile(`(?i)Minutáž:\s*(\d+)\s*min`)
	reHours    = regexp.MustCompile(`(?:(\d+)\s*h)?\s*(\d+)\s*min`)
	reYear     = regexp.MustCompile(`\b(19|20)\d{2}\b`)
	reTags2    = regexp.MustCompile(`<[^>]+>`)
	reBlock    = regexp.MustCompile(`(?i)</?(?:p|br|div|li|ul|h\d|tr|td)\b[^>]*>`)
	// reMore matches the "more / less" buttons and the source of a text ("(Česká televize)"), which are not part of it
	reMore = regexp.MustCompile(`(?s)<(?:span|em) class="span-more-small"[^>]*>.*?</(?:span|em)>`)
)

// ParsePageURL reads the id and the canonical address from an address of a ČSFD page of a film or a series.
func ParsePageURL(s string) (id int, canonical string, err error) {
	m := rePage.FindStringSubmatch(strings.TrimSpace(s))
	if m == nil {
		return 0, "", fmt.Errorf("%q: %w", s, ErrNotPage)
	}
	id, _ = strconv.Atoi(m[1])
	return id, "https://www.csfd.cz/film/" + m[1] + "-" + strings.ToLower(m[2]) + "/", nil
}

// text takes the tags away and tidies the white space: tags inside a line ("<a>…</a>)") join the text around them, the
// ones that break a line separate it.
func text(s string) string {
	s = reMore.ReplaceAllString(s, "")
	s = reBlock.ReplaceAllString(s, " ")
	s = reTags2.ReplaceAllString(s, "")
	return strings.Join(strings.Fields(html.UnescapeString(s)), " ")
}

func anchors(block string) []string {
	var out []string
	for _, m := range reAnchor.FindAllStringSubmatch(block, -1) {
		if t := text(m[1]); t != "" {
			out = append(out, t)
		}
	}
	return out
}

var (
	reOGImage = regexp.MustCompile(`<meta property="og:image" content="([^"]+)"`)
	reLDImage = regexp.MustCompile(`"image":"([^"]+)"`)
	reWidth   = regexp.MustCompile(`/cache/resized/w\d+/`)
)

// pictureWidth is the width the pictures are taken in (the server makes w420, w936 and others of every picture).
const pictureWidth = "/cache/resized/w936/"

// pictures lists the pictures of the page: the stills ("/photos/", landscape, fit the 16:9 tiles) first, then the poster. A title
// without a picture names the logo of the site (og:image) or an empty-image.svg, which are not pictures of the title: only what
// lies in the film images is taken.
func pictures(page string) []string {
	var stills, posters []string
	seen := map[string]bool{}
	add := func(raw string) {
		u := html.UnescapeString(strings.ReplaceAll(raw, `\/`, "/"))
		if strings.HasPrefix(u, "//") {
			u = "https:" + u
		}
		if !strings.HasPrefix(u, "https://") || !strings.Contains(u, "/files/images/film/") {
			return
		}
		u = reWidth.ReplaceAllString(u, pictureWidth)
		if seen[u] {
			return
		}
		seen[u] = true
		if strings.Contains(u, "/photos/") {
			stills = append(stills, u)
		} else {
			posters = append(posters, u)
		}
	}
	for _, m := range reOGImage.FindAllStringSubmatch(page, -1) {
		add(m[1])
	}
	for _, m := range reLDImage.FindAllStringSubmatch(page, -1) {
		add(m[1])
	}
	return append(stills, posters...)
}

// ParseTitle reads the page of a film or a series (the overview page); pageURL is where it was read from.
func ParseTitle(page []byte, pageURL string) (Show, error) {
	s := string(page)
	id, canonical, err := ParsePageURL(pageURL)
	if err != nil {
		return Show{}, err
	}
	sh := Show{ID: id, URL: canonical}
	m := reH1.FindStringSubmatch(s)
	if m == nil || text(m[1]) == "" {
		return Show{}, ErrNoData
	}
	sh.Name = text(m[1])
	if t := reType.FindStringSubmatch(s); t != nil && strings.Contains(strings.ToLower(text(t[1])), "seri") {
		sh.Series = true
	}
	if t := reLDType.FindStringSubmatch(s); t != nil && t[1] == "TVSeries" {
		sh.Series = true
	}
	if n := reNames.FindStringSubmatch(s); n != nil {
		seen := map[string]bool{sh.Name: true}
		for _, li := range reLI.FindAllStringSubmatch(n[1], -1) {
			if name := text(li[1]); name != "" && !seen[name] { // the same name is listed for every country that uses it
				seen[name] = true
				sh.OtherNames = append(sh.OtherNames, name)
			}
		}
	}
	if g := reGenres.FindStringSubmatch(s); g != nil {
		for _, part := range strings.Split(text(strings.ReplaceAll(g[1], `<span class="bullet"></span>`, "|")), "|") {
			if p := strings.TrimSpace(part); p != "" {
				sh.Genres = append(sh.Genres, p)
			}
		}
	}
	if o := reOrigin.FindStringSubmatch(s); o != nil {
		parts := strings.Split(text(strings.ReplaceAll(o[1], `<span class="bullet"></span>`, "|")), "|")
		if len(parts) > 0 {
			sh.Country = strings.TrimSpace(parts[0])
		}
		if y := reYear.FindString(o[1]); y != "" {
			sh.Year, _ = strconv.Atoi(y)
		}
		if m := reMinutage.FindStringSubmatch(text(o[1])); m != nil {
			sh.EpisodeMin, _ = strconv.Atoi(m[1])
		}
		// "104 min" or "1 h 57 min (Minutáž: 9 min)": the length before the bracket
		if len(parts) > 0 {
			last := parts[len(parts)-1]
			if i := strings.Index(last, "("); i >= 0 && !strings.Contains(last[:i], "min") {
				last = last[i:]
			} else if i >= 0 {
				last = last[:i]
			}
			if m := reHours.FindStringSubmatch(last); m != nil {
				h, _ := strconv.Atoi(m[1])
				min, _ := strconv.Atoi(m[2])
				sh.Runtime = h*60 + min
			}
		}
	}
	if sh.Year == 0 {
		if y := reYear.FindString(ldDateCreated(s)); y != "" {
			sh.Year, _ = strconv.Atoi(y)
		}
	}
	if r := reRating.FindStringSubmatch(s); r != nil {
		sh.Rating, _ = strconv.Atoi(r[1])
	}
	if p := rePlot.FindStringSubmatch(s); p != nil {
		sh.Description = text(p[1])
	}
	if t := reTags.FindStringSubmatch(s); t != nil {
		sh.Tags = anchors(t[1])
	}
	if d := reLDDir.FindStringSubmatch(s); d != nil {
		for _, n := range reLDName.FindAllStringSubmatch(d[1], -1) {
			sh.Directors = append(sh.Directors, html.UnescapeString(strings.ReplaceAll(n[1], `\"`, `"`)))
		}
	}
	sh.Pictures = pictures(s)
	if l := reList.FindStringSubmatch(s); l != nil && sh.Series {
		sh.Seasons = parseSeasons(l[1])
		if len(sh.Seasons) == 0 {
			sh.Episodes = parseEpisodesE(l[1])
		}
	}
	return sh, nil
}

func ldDateCreated(s string) string {
	if m := regexp.MustCompile(`"dateCreated"\s*:\s*"([^"]*)"`).FindStringSubmatch(s); m != nil {
		return m[1]
	}
	return ""
}

// parseSeasons reads the list of seasons of the series page: "Série 1 • 2024 • 7 epizod". Some series name their seasons instead of
// numbering them ("Závodníci z ostrova Berk • 2012 • 20 epizod"): a season is then numbered by its place in the list, which is the
// order they were aired in. An item without a count of episodes is an episode (a series of one season lists those), not a season.
func parseSeasons(list string) []Season {
	var out []Season
	for _, it := range reItem.FindAllStringSubmatch(list, -1) {
		link := reItemLink.FindStringSubmatch(it[1])
		if link == nil {
			continue
		}
		info := ""
		if i := strings.Index(it[1], "film-title-info"); i >= 0 {
			info = text(strings.ReplaceAll(it[1][i:], `<span class="bullet"></span>`, " | "))
		}
		se := Season{URL: absolute(link[1])}
		if sn := reSeasonNo.FindStringSubmatch(text(link[2])); sn != nil {
			se.Number, _ = strconv.Atoi(sn[1])
		} else if reCount.MatchString(info) && !reSxE.MatchString(text(link[2])) && !reE.MatchString(text(link[2])) {
			se.Number = len(out) + 1 // a named season
		} else {
			continue
		}
		if c := reCount.FindStringSubmatch(info); c != nil {
			se.Episodes, _ = strconv.Atoi(c[1])
		}
		if y := reYear.FindString(info); y != "" {
			se.Year, _ = strconv.Atoi(y)
		}
		out = append(out, se)
	}
	return out
}

// absolute makes an address of a ČSFD page complete: the pages link to each other with "/film/…" or with the whole address.
func absolute(link string) string {
	link = html.UnescapeString(strings.TrimSpace(link))
	switch {
	case strings.HasPrefix(link, "//"):
		return "https:" + link
	case strings.HasPrefix(link, "/"):
		return "https://www.csfd.cz" + link
	}
	return link
}

// parseEpisodesE reads the episodes listed on the page of a series with one season: "Jak pejsek s kočičkou myli podlahu (E01)".
func parseEpisodesE(list string) []Episode {
	var out []Episode
	for _, it := range reItem.FindAllStringSubmatch(list, -1) {
		link := reItemLink.FindStringSubmatch(it[1])
		code := reE.FindStringSubmatch(text(it[1]))
		if link == nil || code == nil {
			continue
		}
		e := Episode{Season: 1, Name: text(link[2]), URL: absolute(link[1])}
		e.Number, _ = strconv.Atoi(code[1])
		out = append(out, e)
	}
	return out
}

// ParseSeason reads the page of a season: the episodes with their names and numbers.
func ParseSeason(page []byte) ([]Episode, error) {
	s := string(page)
	l := reList.FindStringSubmatch(s)
	if l == nil {
		return nil, ErrNoData
	}
	var out []Episode
	for _, it := range reItem.FindAllStringSubmatch(l[1], -1) {
		link := reItemLink.FindStringSubmatch(it[1])
		code := reSxE.FindStringSubmatch(text(it[1]))
		if link == nil || code == nil {
			continue
		}
		e := Episode{Name: text(link[2]), URL: absolute(link[1])}
		e.Season, _ = strconv.Atoi(code[1])
		e.Number, _ = strconv.Atoi(code[2])
		out = append(out, e)
	}
	if len(out) == 0 {
		return nil, ErrNoData
	}
	return out, nil
}

// Client fetches the pages. It is polite: one request at a time, a pause between the requests, its own User-Agent, and only
// the addresses of film pages.
type Client struct {
	HTTP      *http.Client
	Pause     time.Duration // the wait before every request
	UserAgent string
}

// NewClient makes a client with the usual pause.
func NewClient() *Client {
	return &Client{HTTP: &http.Client{Timeout: 20 * time.Second}, Pause: 2 * time.Second, UserAgent: "videosat-home (personal film catalogue; reads single pages the owner links to)"}
}

const maxPageBytes = 4 << 20

// allowed says whether the address is a page that robots.txt of ČSFD lets any client read: a page of a film, without the
// query parts that are forbidden.
func allowed(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" && u.Scheme != "http" {
		return false
	}
	host := strings.ToLower(u.Hostname())
	return (host == "www.csfd.cz" || host == "csfd.cz") && strings.HasPrefix(u.Path, "/film/") && u.RawQuery == ""
}

func (c *Client) fetch(ctx context.Context, raw string) ([]byte, error) {
	if !allowed(raw) {
		return nil, fmt.Errorf("%q: %w", raw, ErrNotPage)
	}
	if c.Pause > 0 {
		select {
		case <-time.After(c.Pause):
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, raw, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", c.UserAgent)
	req.Header.Set("Accept", "text/html")
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("ČSFD: HTTP %d", resp.StatusCode)
	}
	return io.ReadAll(io.LimitReader(resp.Body, maxPageBytes))
}

// Title reads the page of a film or a series.
func (c *Client) Title(ctx context.Context, pageURL string) (Show, error) {
	_, canonical, err := ParsePageURL(pageURL)
	if err != nil {
		return Show{}, err
	}
	b, err := c.fetch(ctx, canonical)
	if err != nil {
		return Show{}, err
	}
	return ParseTitle(b, canonical)
}

// Season reads the page of a season of a series.
func (c *Client) Season(ctx context.Context, seasonURL string) ([]Episode, error) {
	b, err := c.fetch(ctx, seasonURL)
	if err != nil {
		return nil, err
	}
	return ParseSeason(b)
}
