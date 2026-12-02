package importer

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"strings"

	"videosat/internal/importer/csfd"
	"videosat/internal/importer/prehraj"
	"videosat/internal/importer/serialzone"
	"videosat/internal/importer/tmdb"
)

var (
	// ErrNoTMDB means that a link was given but there is no TMDB key to read it with.
	ErrNoTMDB = errors.New("TMDB key is not set")
	// ErrNotOnTMDB means that the address is right but TMDB has no such film or series.
	ErrNotOnTMDB = errors.New("no such title on TMDB")
	// ErrNotOnCSFD means that the address leads to ČSFD but not to a page of a film or series.
	ErrNotOnCSFD = errors.New("not a page of a film or series on ČSFD")
)

// csfdReader reads the pages of ČSFD.
// episodeLister reads the list of episodes of a series by the address of its page made of its name (SerialZone).
type episodeLister interface {
	Episodes(ctx context.Context, slug string, year int) (serialzone.List, error)
}

type csfdReader interface {
	Title(ctx context.Context, pageURL string) (csfd.Show, error)
	Season(ctx context.Context, seasonURL string) ([]csfd.Episode, error)
}

// IsLink tells whether the text is an address of a page (and not the name of a title).
func IsLink(s string) bool {
	s = strings.TrimSpace(s)
	return strings.HasPrefix(s, "http://") || strings.HasPrefix(s, "https://") || strings.HasPrefix(strings.ToLower(s), "themoviedb.org/")
}

// tmdbLink is the canonical address of a film or a series on TMDB.
func tmdbLink(series bool, id int) string {
	kind := "movie"
	if series {
		kind = "tv"
	}
	return fmt.Sprintf("https://www.themoviedb.org/%s/%d", kind, id)
}

// FromLink makes the wanted entry from the address of the title's page (TMDB). The name, the kind, the year and the other
// names come from the page, so the title is searched for by what it really is called, and the entry remembers the link.
func (s *Service) FromLink(ctx context.Context, link string) (Wanted, error) {
	link = strings.TrimSpace(link)
	if u, err := url.Parse(link); err == nil && strings.Contains(strings.ToLower(u.Host), "csfd.cz") {
		return s.fromCSFD(ctx, link)
	}
	series, id, err := tmdb.ParseRef(link)
	if err != nil {
		return Wanted{}, err
	}
	client := s.p.tmdb.Load()
	if client == nil {
		return Wanted{}, ErrNoTMDB
	}
	info, err := client.Lookup(ctx, series, id)
	if err != nil {
		if errors.Is(err, tmdb.ErrNoMatch) {
			return Wanted{}, fmt.Errorf("%s: %w", link, ErrNotOnTMDB)
		}
		return Wanted{}, fmt.Errorf("%s: %w", link, err)
	}
	kind := "film"
	if series {
		kind = "series"
	}
	w := Wanted{Want: prehraj.Want{Name: info.Name, Kind: kind, Aka: info.Aliases, Year: info.Year, TMDB: id, Link: tmdbLink(series, id)}}
	if series {
		w.Expect, w.EpMin = tmdbSeasonCounts(info.Seasons), info.EpisodeMin
	} else if info.Runtime > 0 {
		w.MinMin, w.RunMin = max(1, info.Runtime*minRuntimeShare/100), info.Runtime
	}
	return w, nil
}

// minRuntimeShare is how much of the length ČSFD gives a recording of a film must have (percent).
const minRuntimeShare = 60

// fromCSFD makes the entry from the page of a film or a series on ČSFD: the name and the other names, the kind, the year, the
// description and the rating come from the page, and for a series the numbers of episodes of its seasons (so the importer
// knows what to look for).
func (s *Service) fromCSFD(ctx context.Context, link string) (Wanted, error) {
	if _, _, err := csfd.ParsePageURL(link); err != nil {
		return Wanted{}, fmt.Errorf("%s: %w", link, ErrNotOnCSFD)
	}
	show, err := s.p.csfd.Title(ctx, link)
	if err != nil {
		return Wanted{}, fmt.Errorf("%s: %w", link, err)
	}
	w := Wanted{Want: prehraj.Want{Name: show.Name, Kind: "film", Aka: show.OtherNames, Year: show.Year, Link: show.URL, Desc: show.Description, CSFD: show.Rating}}
	if show.Series {
		w.Kind, w.Eps, w.EpMin = "series", seasonCounts(show.Seasons), show.EpisodeMin
		if w.Eps == "" && len(show.Episodes) > 0 { // one season, the episodes are listed on the page itself
			w.Eps = strconv.Itoa(len(show.Episodes))
		}
	} else if show.Runtime > 0 {
		w.MinMin, w.RunMin = max(1, show.Runtime*minRuntimeShare/100), show.Runtime // a recording much shorter than the film is a cut or a trailer, much longer another film
	}
	return w, nil
}

// seasonCounts gives "7,6" for the seasons 1 and 2 with 7 and 6 episodes; "" (find out by searching) when the seasons are not
// known, are not numbered 1, 2, 3… or one of them has no episodes listed.
func seasonCounts(seasons []csfd.Season) string {
	var counts []string
	for i, se := range seasons {
		if se.Number != i+1 || se.Episodes < 1 {
			return ""
		}
		counts = append(counts, strconv.Itoa(se.Episodes))
	}
	return strings.Join(counts, ",")
}

// tmdbSeasonCounts turns the seasons of TMDB (season -> episodes) to the counts from season 1, nil when they are not numbered
// 1, 2, 3… or a season has no episodes.
func tmdbSeasonCounts(seasons map[int]int) []int {
	var counts []int
	for n := 1; n <= len(seasons); n++ {
		if seasons[n] < 1 {
			return nil
		}
		counts = append(counts, seasons[n])
	}
	return counts
}

// LinkResult is the outcome of one line of the list of links.
type LinkResult struct {
	Line  string `json:"line"`
	Key   string `json:"key,omitempty"`
	Name  string `json:"name,omitempty"`
	Error string `json:"error,omitempty"`
	Err   error  `json:"-"` // the error itself, for telling the kinds apart
}

// AddLines queues an import for every line of a list: an address of a page is read (FromLink), anything else is the name of a
// film ("(seriál)" at the end marks a series). The lines that failed are reported and the rest is still queued. There is no
// separate wanted list any more, so queue only stays for the callers: adding is queueing.
func (s *Service) AddLines(ctx context.Context, text string, queue bool) []LinkResult {
	var out []LinkResult
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		var w Wanted
		var err error
		if IsLink(line) {
			w, err = s.FromLink(ctx, line)
		} else {
			w = NameLine(line)
		}
		if err == nil {
			w, _, err = s.EnqueueImport(w)
		}
		if err != nil {
			out = append(out, LinkResult{Line: line, Error: err.Error(), Err: err})
			continue
		}
		out = append(out, LinkResult{Line: line, Key: w.Key(), Name: w.DisplayName()})
	}
	return out
}

// NameLine reads "Name" (a film) or "Name (seriál)" (a series).
func NameLine(line string) Wanted {
	line, kind := strings.TrimSpace(line), "film"
	for _, m := range []struct{ suffix, kind string }{{"(seriál)", "series"}, {"(serial)", "series"}, {"(film)", "film"}} {
		if strings.HasSuffix(strings.ToLower(line), m.suffix) {
			return Wanted{Want: prehraj.Want{Name: strings.TrimSpace(line[:len(line)-len(m.suffix)]), Kind: m.kind}}
		}
	}
	return Wanted{Want: prehraj.Want{Name: line, Kind: kind}}
}

// SearchTMDB looks films and series up on TMDB by the typed text, so a person (or an agent) can find the link to add.
func (s *Service) SearchTMDB(ctx context.Context, q string) ([]tmdb.Suggestion, error) {
	client := s.p.tmdb.Load()
	if client == nil {
		return nil, ErrNoTMDB
	}
	return client.Search(ctx, q)
}
