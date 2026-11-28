package prehraj

// The search benchmark replays the search of series over a stored cache of prehraj.to (no network) and compares what it picks with
// the episodes of the catalog, which the owner checked. It is skipped unless BENCH_CACHE (a cache directory, e.g. a copy of the one
// on the server) and BENCH_TITLES (a directory of titles as GET /api/v1/titles/{id} returns them, one {id}.json each) are set:
//
//	BENCH_CACHE=dev-data/prod-cache/cache BENCH_TITLES=/path/to/series go test ./internal/importer/prehraj -run TestSearchBench -v
//
// BENCH_IDS limits it to some titles ("12,39"), BENCH_DEBUG=1 prints the debug log of the search. A request the cache cannot answer
// is counted (it would go to the site) and fails, so the search goes on as if the site found nothing; BENCH_LIVE=1 asks the site
// for it instead (within a budget) and stores it in the cache. BENCH_YARDSTICK=1 gives the search what the importer takes from
// ČSFD (the episode counts, the usual length, the names of the episodes); the pages are read once and kept next to the titles.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	"videosat/internal/importer/csfd"
)

type benchEpisode struct {
	Number     int    `json:"number"`
	Name       string `json:"name"`
	URL        string `json:"url"`
	RuntimeMin *int   `json:"runtime_min"`
}

type benchTitle struct {
	ID           int     `json:"id"`
	Type         string  `json:"type"`
	Name         string  `json:"name"`
	OriginalName *string `json:"original_name"`
	Year         *int    `json:"year"`
	AudioLang    *string `json:"audio_lang"`
	IsDubbed     bool    `json:"is_dubbed"`
	CsfdURL      *string `json:"csfd_url"`
	Locked       bool    `json:"locked"`
	Seasons      []struct {
		Number   int            `json:"number"`
		Episodes []benchEpisode `json:"episodes"`
	} `json:"seasons"`
}

// want is the search a reimport of the title makes when it has no stored import spec (see importer.wantFor).
func (t benchTitle) want() Want {
	w := Want{Name: t.Name, Title: t.Name, Kind: "series", Dub: t.IsDubbed}
	if t.Year != nil {
		w.Year = *t.Year
	}
	if t.OriginalName != nil && strings.TrimSpace(*t.OriginalName) != "" {
		w.Aka = []string{*t.OriginalName}
	}
	if t.AudioLang != nil && *t.AudioLang != "" {
		w.Lang = *t.AudioLang
	}
	if t.CsfdURL != nil {
		w.Link = *t.CsfdURL
	}
	return w
}

// benchMeta is what the importer reads on ČSFD for the search of a series (see importer.fillYardstick and episodeNames).
type benchMeta struct {
	Expect []int             `json:"expect"`
	EpMin  int               `json:"ep_min"`
	Names  map[string]string `json:"names"` // "1x05" -> name
}

// metaOf reads the ČSFD data of the title from dir (csfd-{id}.json), or from ČSFD when it is not there yet.
func metaOf(dir string, t benchTitle) (benchMeta, error) {
	var m benchMeta
	path := filepath.Join(dir, fmt.Sprintf("csfd-%d.json", t.ID))
	if b, err := os.ReadFile(path); err == nil {
		return m, json.Unmarshal(b, &m)
	}
	if t.CsfdURL == nil || !strings.Contains(*t.CsfdURL, "csfd.cz/film/") {
		return m, nil
	}
	ctx := context.Background()
	c := csfd.NewClient()
	show, err := c.Title(ctx, *t.CsfdURL)
	if err != nil {
		return m, err
	}
	m.EpMin = show.EpisodeMin
	m.Names = map[string]string{}
	ok := len(show.Seasons) > 0
	for i, se := range show.Seasons {
		if se.Number != i+1 || se.Episodes < 1 {
			ok = false
		}
		m.Expect = append(m.Expect, se.Episodes)
		eps, err := c.Season(ctx, se.URL)
		if err != nil {
			continue
		}
		for _, e := range eps {
			season := e.Season
			if season == 0 {
				season = se.Number
			}
			m.Names[fmt.Sprintf("%dx%02d", season, e.Number)] = e.Name
		}
	}
	if !ok {
		m.Expect = nil
	}
	if len(show.Seasons) == 0 && len(show.Episodes) > 0 {
		m.Expect = []int{len(show.Episodes)}
	}
	for _, e := range show.Episodes {
		m.Names[fmt.Sprintf("%dx%02d", max(e.Season, 1), e.Number)] = e.Name
	}
	b, _ := json.Marshal(m)
	return m, os.WriteFile(path, b, 0o644)
}

// yardstickFromCatalog is the rule tried for a title the catalog has: the usual length of an episode is the median of its episodes,
// and the counts of the database are taken only when it has as many seasons as the title.
func yardstickFromCatalog(t benchTitle, m benchMeta) ([]int, int) {
	var lens []int
	seasons := 0
	for _, se := range t.Seasons {
		if len(se.Episodes) > 0 {
			seasons++
		}
		for _, e := range se.Episodes {
			if e.RuntimeMin != nil && *e.RuntimeMin > 0 {
				lens = append(lens, *e.RuntimeMin)
			}
		}
	}
	epMin := m.EpMin
	if len(lens) > 0 {
		sort.Ints(lens)
		epMin = lens[len(lens)/2]
		if float64(lens[0]) < 0.6*float64(epMin) || float64(lens[len(lens)-1]) > 1.6*float64(epMin) {
			epMin = 0 // episodes of several lengths (halves, compilations): no length is the one of an episode
		}
	}
	expect := m.Expect
	if seasons > 0 && len(expect) != seasons {
		expect = nil
	}
	return expect, epMin
}

// recordingID is the id of a recording on prehraj.to: the last part of its address (the part before it is only its name).
func recordingID(u string) string {
	u = strings.TrimRight(strings.SplitN(u, "?", 2)[0], "/")
	if !strings.Contains(u, "prehraj") {
		return ""
	}
	return u[strings.LastIndex(u, "/")+1:]
}

// benchLive is the client of BENCH_LIVE, shared by the titles so they share its budget.
var benchLive *Client

type offlineTransport struct{ misses []string }

func (o *offlineTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	o.misses = append(o.misses, r.URL.String())
	return nil, errors.New("offline: not in the cache")
}

type benchScore struct {
	id, truth, found, same, otherCopy, misnumbered, extra, missing int
	searches, searchMisses, suggests, pages                        int
	took                                                           time.Duration
	err                                                            string
	name                                                           string
	locked                                                         bool
	extraCodes, missingCodes, misnumberedCodes                     []string
}

func TestSearchBench(t *testing.T) {
	cacheDir, titlesDir := os.Getenv("BENCH_CACHE"), os.Getenv("BENCH_TITLES")
	if cacheDir == "" || titlesDir == "" {
		t.Skip("BENCH_CACHE and BENCH_TITLES are not set")
	}
	only := map[int]bool{}
	for _, s := range strings.Split(os.Getenv("BENCH_IDS"), ",") {
		if n, err := strconv.Atoi(strings.TrimSpace(s)); err == nil {
			only[n] = true
		}
	}
	files, _ := filepath.Glob(filepath.Join(titlesDir, "*.json"))
	var list []benchTitle
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		var bt benchTitle
		if err := json.Unmarshal(b, &bt); err != nil {
			t.Fatalf("%s: %v", f, err)
		}
		if bt.Type != "series" || (len(only) > 0 && !only[bt.ID]) {
			continue
		}
		list = append(list, bt)
	}
	sort.Slice(list, func(i, j int) bool { return list[i].ID < list[j].ID })
	var scores []benchScore
	for _, bt := range list {
		s := benchOne(t, cacheDir, bt)
		scores = append(scores, s)
		if os.Getenv("BENCH_LIVE") != "" {
			t.Logf("done #%d %s: same %d, copy %d, renum %d, extra %d, missing %d, searches %d (%d asked on the site) in %v", s.id, s.name, s.same,
				s.otherCopy, s.misnumbered, s.extra, s.missing, s.searches, s.searchMisses, s.took.Round(time.Second))
		}
	}
	var sum benchScore
	t.Logf("%-5s %-34s %5s %5s %5s %5s %5s %5s %5s | %4s %4s %4s %4s", "id", "title", "truth", "found", "same", "copy", "renum", "extra", "miss", "srch", "srcM", "sugg", "page")
	for _, s := range scores {
		lock := ""
		if s.locked {
			lock = " L"
		}
		name := s.name + lock
		if len(name) > 34 {
			name = name[:34]
		}
		t.Logf("%-5d %-34s %5d %5d %5d %5d %5d %5d %5d | %4d %4d %4d %4d %s", s.id, name, s.truth, s.found, s.same, s.otherCopy, s.misnumbered, s.extra, s.missing,
			s.searches, s.searchMisses, s.suggests, s.pages, s.err)
		if os.Getenv("BENCH_DETAIL") != "" {
			if len(s.missingCodes) > 0 {
				t.Logf("      missing: %s", strings.Join(s.missingCodes, " "))
			}
			if len(s.extraCodes) > 0 {
				t.Logf("      extra: %s", strings.Join(s.extraCodes, " "))
			}
			if len(s.misnumberedCodes) > 0 {
				t.Logf("      renumbered: %s", strings.Join(s.misnumberedCodes, " "))
			}
		}
		sum.truth += s.truth
		sum.found += s.found
		sum.same += s.same
		sum.otherCopy += s.otherCopy
		sum.misnumbered += s.misnumbered
		sum.extra += s.extra
		sum.missing += s.missing
		sum.searches += s.searches
		sum.searchMisses += s.searchMisses
		sum.suggests += s.suggests
		sum.pages += s.pages
	}
	t.Logf("%-5s %-34s %5d %5d %5d %5d %5d %5d %5d | %4d %4d %4d %4d", "", fmt.Sprintf("TOTAL (%d titles)", len(scores)), sum.truth, sum.found, sum.same, sum.otherCopy,
		sum.misnumbered, sum.extra, sum.missing, sum.searches, sum.searchMisses, sum.suggests, sum.pages)
}

func benchOne(t *testing.T, cacheDir string, bt benchTitle) benchScore {
	s := benchScore{id: bt.ID, name: bt.Name, locked: bt.Locked}
	type key struct{ se, ep int }
	truth := map[key]string{}   // episode -> recording id
	truthAt := map[string]key{} // recording id -> episode
	for _, se := range bt.Seasons {
		for _, e := range se.Episodes {
			if id := recordingID(e.URL); id != "" {
				truth[key{se.Number, e.Number}] = id
				truthAt[id] = key{se.Number, e.Number}
			}
		}
	}
	s.truth = len(truth)
	if s.truth == 0 {
		s.err = "no recordings from prehraj.to"
		return s
	}
	var c *Client
	if os.Getenv("BENCH_LIVE") != "" {
		// what the cache lacks is asked for on the site, within a budget below the site's, and stored in the cache
		if benchLive == nil {
			benchLive = NewClient(0, cacheDir)
			benchLive.Limit, benchLive.Window = 4, 62*time.Second
			benchLive.SearchTTL, benchLive.PageTTL = 0, 0
			benchLive.Logf = func(f string, a ...any) { t.Logf(f, a...) }
		}
		c = benchLive
	} else {
		c = &Client{HTTP: &http.Client{Transport: &offlineTransport{}}, CacheDir: cacheDir, st: &pacer{}, SuggestOn: true, Limit: 1 << 20,
			Window: time.Minute, now: time.Now, Logf: func(string, ...any) {}, sleep: func(time.Duration) {}}
	}
	debug := os.Getenv("BENCH_DEBUG") != ""
	c.Debugf = func(format string, args ...any) {
		line := fmt.Sprintf(format, args...)
		line = strings.TrimPrefix(line, "prehraj.to: ")
		switch {
		case strings.HasPrefix(line, "GET /hledej/"):
			s.searches++
			if !strings.Contains(line, "from the cache") {
				s.searchMisses++
			}
		case strings.HasPrefix(line, "GET "+suggestPath):
			s.suggests++
		case strings.HasPrefix(line, "GET "):
			s.pages++
		}
		if debug {
			t.Logf("[%d] %s", bt.ID, line)
		}
	}
	start := time.Now()
	w := bt.want()
	if os.Getenv("BENCH_YARDSTICK") != "" {
		m, err := metaOf(os.Getenv("BENCH_TITLES"), bt)
		if err != nil {
			t.Logf("#%d: ČSFD: %v", bt.ID, err)
		}
		w.Expect, w.EpMin = m.Expect, m.EpMin
		if os.Getenv("BENCH_YARDSTICK") == "catalog" { // the title of the catalog has a shape of its own: it wins over the database
			w.Expect, w.EpMin = yardstickFromCatalog(bt, m)
		}
		if len(m.Names) > 0 {
			names := map[Episode]string{}
			for k, v := range m.Names {
				var se, ep int
				if _, err := fmt.Sscanf(k, "%dx%d", &se, &ep); err == nil {
					names[Episode{Season: se, Number: ep}] = v
				}
			}
			w.EpNamesFn = func() map[Episode]string { return names }
		}
	}
	f, err := Series(c, w)
	s.took = time.Since(start)
	if err != nil {
		s.err = err.Error()
		if len(s.err) > 60 {
			s.err = s.err[:60]
		}
		s.missing = s.truth
		return s
	}
	found := map[key]string{}
	for _, se := range f.Title.Seasons {
		for _, e := range se.Episodes {
			if id := recordingID(e.URL); id != "" {
				found[key{se.Number, e.Number}] = id
			}
		}
	}
	s.found = len(found)
	code := func(k key) string { return fmt.Sprintf("%dx%02d", k.se, k.ep) }
	for k, id := range found {
		want, ok := truth[k]
		switch {
		case ok && want == id:
			s.same++
		case truthAt[id] != (key{}) && truthAt[id] != k:
			s.misnumbered++ // the owner has this recording as another episode
			s.misnumberedCodes = append(s.misnumberedCodes, code(k)+"="+code(truthAt[id]))
		case ok:
			s.otherCopy++ // another recording of an episode the owner has (maybe the same episode, maybe not)
		default:
			s.extra++
			s.extraCodes = append(s.extraCodes, code(k))
		}
	}
	for k := range truth {
		if _, ok := found[k]; !ok {
			s.missing++
			s.missingCodes = append(s.missingCodes, code(k))
		}
	}
	sort.Strings(s.missingCodes)
	sort.Strings(s.extraCodes)
	sort.Strings(s.misnumberedCodes)
	return s
}
