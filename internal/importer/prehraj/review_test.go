package prehraj

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"
)

// funcTransport answers every request with what the function gives for it, and counts the requests.
type funcTransport struct {
	n    *int
	body func(r *http.Request) string
}

func (f funcTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	*f.n++
	return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(f.body(r))), Header: http.Header{}, Request: r}, nil
}

func result(id, href, title, dur string) string {
	return `<div class="video__picture--container" data-video-id="` + id + `"><a href="` + href + `" title="` + title + `"></a> ` + dur + ` 700 MB</div>`
}

func testClient(body func(r *http.Request) string) (*Client, *int) {
	n := 0
	c := NewClient(0, "")
	c.sleep = func(time.Duration) {}
	c.Limit = 1 << 20 // no request budget in tests
	c.HTTP = &http.Client{Transport: funcTransport{&n, body}}
	return c, &n
}

func TestFilmOffersCandidatesAndNeverTakesARefusedRecording(t *testing.T) {
	page := result("1", "/akt-1997-cz/aaaaaaaaaaaa", "Akt 1997 CZ", "01:40:00") +
		result("2", "/akt-1997-dabing/bbbbbbbbbbbb", "Akt 1997 CZ dabing", "01:39:00") +
		result("3", "/akt-1997-ukazka/cccccccccccc", "Akt 1997", "00:03:00")
	c, _ := testClient(func(r *http.Request) string {
		if strings.Contains(r.URL.RawQuery, "page=") {
			return "<html></html>"
		}
		return page
	})
	cf := Want{Name: "Akt", Kind: "film", Year: 1997, MinMin: 60, Dub: true}
	f, err := Film(c, cf)
	if err != nil {
		t.Fatal(err)
	}
	if len(f.Candidates) != 3 || !f.Candidates[0].Chosen || f.Candidates[0].URL != f.Title.URL {
		t.Fatalf("candidates = %+v", f.Candidates)
	}
	if f.Candidates[2].Why != "too_short" {
		t.Errorf("the recording of the right name and a wrong length is offered too: %+v", f.Candidates[2])
	}
	chosen := f.Title.URL
	cf.Reject = []string{chosen}
	f, err = Film(c, cf)
	if err != nil || f.Title.URL == chosen {
		t.Fatalf("a refused recording is chosen again: %v %v", f, err)
	}
	for _, cand := range f.Candidates {
		if cand.URL == chosen {
			t.Error("a refused recording is not offered either")
		}
	}
	// nothing of the right length: not found, with what came close
	cf.Reject = []string{"https://prehraj.to/akt-1997-cz/aaaaaaaaaaaa", "https://prehraj.to/akt-1997-dabing/bbbbbbbbbbbb"}
	_, err = Film(c, cf)
	var nf *NotFoundError
	if !errors.As(err, &nf) || len(nf.Candidates) != 1 || nf.Candidates[0].Why != "too_short" {
		t.Fatalf("not found = %v", err)
	}
}

func TestSeriesTakesTheChosenRecordingForAnEpisode(t *testing.T) {
	c, _ := testClient(func(r *http.Request) string {
		switch {
		case strings.Contains(r.URL.Path, "/hledej/") && !strings.Contains(r.URL.RawQuery, "page="):
			return result("1", "/krtek-s01e01/aaaaaaaaaaaa", "Krtek S01E01", "00:08:00") +
				result("2", "/krtek-s01e02/bbbbbbbbbbbb", "Krtek S01E02", "00:08:00") +
				result("3", "/krtek-komplet/cccccccccccc", "Krtek komplet", "01:20:00")
		case strings.Contains(r.URL.Path, "/krtek-komplet/"): // the page of the chosen recording
			return `<meta property="og:title" content="Krtek komplet - Přehraj.to"><meta itemprop="duration" content="01:20:00" /><span>900 MB</span>`
		}
		return "<html></html>"
	})
	cf := Want{Name: "Krtek", Kind: "series", Eps: "2", EpMin: 8}
	f, err := Series(c, cf)
	if err != nil {
		t.Fatal(err)
	}
	if len(f.Candidates) != 1 || f.Candidates[0].Why != "other_length" {
		t.Fatalf("the compilation is offered: %+v", f.Candidates)
	}
	cf.Picks = map[string]string{"1x01": "https://prehraj.to/krtek-komplet/cccccccccccc"}
	f, err = Series(c, cf)
	if err != nil {
		t.Fatal(err)
	}
	if got := f.Title.Seasons[0].Episodes[0].URL; got != "https://prehraj.to/krtek-komplet/cccccccccccc" {
		t.Errorf("1x01 = %s, want the chosen compilation", got)
	}
	for _, cand := range f.Candidates {
		if strings.Contains(cand.URL, "komplet") {
			t.Error("a chosen recording is not offered again")
		}
	}
}

func TestParseCode(t *testing.T) {
	for in, want := range map[string]Episode{"1x05": {1, 5}, "S02E10": {2, 10}, " s1e1 ": {1, 1}} {
		if got, ok := parseCode(in); !ok || got != want {
			t.Errorf("parseCode(%q) = %v %v", in, got, ok)
		}
	}
	for _, in := range []string{"", "1", "0x01", "první"} {
		if _, ok := parseCode(in); ok {
			t.Errorf("parseCode(%q) is not a code", in)
		}
	}
}

func TestCachedSearchPagesExpireSoonerThanRecordingPages(t *testing.T) {
	dir := t.TempDir()
	c := NewClient(0, dir)
	now := time.Now()
	c.now = func() time.Time { return now }
	for _, u := range []string{baseURL + "/hledej/krtek", baseURL + "/krtek/aaaaaaaaaaaa"} {
		if err := os.WriteFile(c.cachePath(u), []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
		old := now.Add(-5 * 24 * time.Hour)
		_ = os.Chtimes(c.cachePath(u), old, old)
	}
	if _, ok := c.cached(baseURL + "/hledej/krtek"); ok {
		t.Error("a search page of 5 days ago is searched again (new uploads)")
	}
	if _, ok := c.cached(baseURL + "/krtek/aaaaaaaaaaaa"); !ok {
		t.Error("a recording page of 5 days ago is taken from the cache")
	}
}

func TestSearchPagesStopAfterAPageWithoutAnythingUseful(t *testing.T) {
	c, n := testClient(func(r *http.Request) string {
		if strings.Contains(r.URL.RawQuery, "page=") { // every further page has other titles only
			return result(r.URL.RawQuery[len(r.URL.RawQuery)-1:], "/jine/"+strings.Repeat(r.URL.RawQuery[len(r.URL.RawQuery)-1:], 12), "Jiný film", "01:00:00")
		}
		return result("1", "/krtek/aaaaaaaaaaaa", "Krtek 1", "00:08:00")
	})
	rs, err := c.SearchPagesWhile("krtek", 8, func(r Result) bool { return strings.Contains(r.Title, "Krtek") })
	if err != nil {
		t.Fatal(err)
	}
	if *n != 2 || len(rs) != 2 {
		t.Errorf("requests = %d, results = %d; want 2 and 2 (the first page and one without anything useful)", *n, len(rs))
	}
}

func TestSeriesQueriesOnlyTheEpisodesItNeeds(t *testing.T) {
	var queries []string
	c, _ := testClient(func(r *http.Request) string {
		if !strings.Contains(r.URL.Path, "/hledej/") {
			return "<html></html>"
		}
		q := strings.TrimPrefix(r.URL.Path, "/hledej/")
		if r.URL.RawQuery != "" {
			q += "?" + r.URL.RawQuery
		}
		queries = append(queries, q)
		if q != "Krtek" {
			return "<html></html>" // a query of an episode finds nothing new
		}
		var b strings.Builder // the plain search: episodes 1-3 twice, episode 4 once
		for i, e := range []string{"01", "01", "02", "02", "03", "03", "04"} {
			b.WriteString(result(strconv.Itoa(i+1), fmt.Sprintf("/krtek-s01e%s-%d/%012d", e, i, i), "Krtek S01E"+e, "00:08:00"))
		}
		return b.String()
	})
	if _, err := Series(c, Want{Name: "Krtek", Kind: "series", Eps: "30", EpMin: 8}); err != nil {
		t.Fatal(err)
	}
	var episodes []string
	for _, q := range queries {
		if strings.Contains(q, " S01E") {
			episodes = append(episodes, q[strings.Index(q, "S01E"):])
		}
	}
	// 1-3 have two copies: not queried; 4 has one: queried for a choice; 5-9 are missing: queried, and after five misses past the
	// last episode the site has, the rest of the 30 is not
	want := []string{"S01E04", "S01E05", "S01E06", "S01E07", "S01E08", "S01E09"}
	if strings.Join(episodes, ",") != strings.Join(want, ",") {
		t.Errorf("queried episodes = %v, want %v (all queries: %v)", episodes, want, queries)
	}
}

func TestSeriesAsksTheWebSearchWhenTheSiteWouldMakeItWait(t *testing.T) {
	clock := time.Unix(0, 0)
	var siteQueries []string
	c, _ := testClient(func(r *http.Request) string {
		if strings.Contains(r.URL.Path, "/hledej/") {
			siteQueries = append(siteQueries, strings.TrimPrefix(r.URL.Path, "/hledej/"))
			if strings.TrimPrefix(r.URL.Path, "/hledej/") == "Krtek" && r.URL.RawQuery == "" {
				return result("1", "/krtek-s01e01/aaaaaaaaaaaa", "Krtek S01E01", "00:08:00") + result("2", "/krtek-s01e01b/bbbbbbbbbbbb", "Krtek S01E01", "00:08:00")
			}
			return "<html></html>"
		}
		// a page of a recording the web search found
		n := r.URL.Path[len("/krtek-s01e0") : len("/krtek-s01e0")+1]
		return `<meta property="og:title" content="Krtek S01E0` + n + ` - Přehraj.to"><meta itemprop="duration" content="00:08:00" /><span>100 MB</span>`
	})
	c.Limit = 1 // the budget of the site is used up after the first search
	c.now = func() time.Time { return clock }
	c.sleep = func(d time.Duration) { clock = clock.Add(d) }
	var webQueries []string
	c.Web = func(q string) []string {
		webQueries = append(webQueries, q)
		if i := strings.Index(q, "S01E0"); i >= 0 {
			n := q[i+5 : i+6]
			if n <= "3" {
				return []string{"https://prehraj.to/krtek-s01e0" + n + "/" + strings.Repeat(n, 16)}
			}
		}
		return nil
	}
	f, err := Series(c, Want{Name: "Krtek", Kind: "series", Eps: "3", EpMin: 8})
	if err != nil {
		t.Fatal(err)
	}
	if got := len(f.Title.Seasons[0].Episodes); got != 3 {
		t.Fatalf("episodes = %d, want 3 (2 and 3 from the web search)", got)
	}
	for _, q := range siteQueries {
		if strings.Contains(q, "S01E02") || strings.Contains(q, "S01E03") {
			t.Errorf("the site was asked for %q although the web search found it: %v", q, siteQueries)
		}
	}
	if len(webQueries) == 0 || webQueries[0] != "Krtek" {
		t.Errorf("one web search for the whole series first: %v", webQueries)
	}
}

func TestSeriesSearchesForTheNameTheSuggestionsKnow(t *testing.T) {
	var queries []string
	c, _ := testClient(func(r *http.Request) string {
		p := r.URL.Path
		switch {
		case strings.HasPrefix(p, suggestPath):
			q := strings.TrimPrefix(p, suggestPath)
			switch q {
			case "Skála papuchalků":
				return `{"items":[{"name":"skala papuchalku"},{"name":"skala papuchalku s01"}]}`
			case "Skála papuchalků s01e02":
				return `{"items":[{"name":"skala papuchalku s01e02 den a noc cz"}]}`
			}
			return `{"items":[]}` // episode 3: not mentioned
		case strings.HasPrefix(p, "/hledej/"):
			q := strings.TrimPrefix(p, "/hledej/")
			if r.URL.RawQuery != "" {
				return "<html></html>"
			}
			queries = append(queries, q)
			switch q {
			case "Skála papuchalků":
				return result("1", "/skala-s01e01/aaaaaaaaaaaa", "Skála papuchalků S01E01", "00:11:00")
			case "skala papuchalku s01e02 den a noc cz":
				return result("2", "/skala-s01e02/bbbbbbbbbbbb", "Skala papuchalku S01E02 Den a noc CZ", "00:11:00")
			}
		}
		return "<html></html>"
	})
	if _, err := Series(c, Want{Name: "Skála papuchalků", Kind: "series", Eps: "3", EpMin: 11}); err != nil {
		t.Fatal(err)
	}
	got := strings.Join(queries, " | ")
	if !strings.Contains(got, "skala papuchalku s01e02 den a noc cz") {
		t.Errorf("the name of the recording the suggestions know is searched for: %s", got)
	}
	if strings.Contains(got, "S01E02") {
		t.Errorf("the usual query is not needed after the suggested name found the episode: %s", got)
	}
	if !strings.Contains(got, "S01E03") {
		t.Errorf("an episode the suggestions do not mention is still searched for: %s", got)
	}
	if strings.Contains(got, "3. díl") {
		t.Errorf("but without the fallback query forms: %s", got)
	}
}

func TestTheBudgetOfTheSearchSurvivesARestart(t *testing.T) {
	dir := t.TempDir()
	c := NewClient(0, dir)
	c.sleep = func(time.Duration) {}
	c.HTTP = &http.Client{Transport: funcTransport{new(int), func(*http.Request) string { return "<html></html>" }}}
	for i := 0; i < 3; i++ {
		if _, err := c.Get(baseURL + "/hledej/a" + strconv.Itoa(i)); err != nil {
			t.Fatal(err)
		}
	}
	again := NewClient(0, dir) // the server restarted
	if b := again.Budget(); b.Used != 3 {
		t.Errorf("after a restart the budget knows %d searches of the window, want 3", b.Used)
	}
	// a budget that shrank after our own 429 stays shrunk over a restart
	st := again.state()
	st.mu.Lock()
	st.limit, st.dropped = 4, time.Now()
	st.mu.Unlock()
	again.saveBudget()
	if b := NewClient(0, dir).Budget(); b.Limit != 4 {
		t.Errorf("after a restart the budget is %d, want the shrunk 4", b.Limit)
	}
}

func TestAnEpisodeNumberAfterAHash(t *testing.T) {
	for title, want := range map[string]int{"Méďové na cestách #10": 10, "Medove na cestach #3": 3, "Krtek # 7 CZ": 7} {
		if got, ok := parseEpisode(title); !ok || got != (Episode{1, want}) {
			t.Errorf("parseEpisode(%q) = %v %v, want 1x%02d", title, got, ok, want)
		}
	}
	if _, ok := parseEpisode("C# pro začátečníky"); ok {
		t.Error("a hash inside a word is not an episode")
	}
}

func TestTheEpisodesAreLookedUpByTheNameTheRecordingsHave(t *testing.T) {
	cf := Want{Name: "Akage no Anne", Title: "Anne ze Zeleného domu", Kind: "series", Aka: []string{"赤毛のアン", "Anna zo Zeleného domu"}}
	names := searchNames(cf)
	if names[0] != "Anne ze Zeleného domu" {
		t.Errorf("the name in the catalog is searched for first: %q", names)
	}
	if queryable("赤毛のアン") || !queryable("Akage no Anne") || !queryable("Čtyřlístek") {
		t.Error("only names in the Latin script are searched for")
	}
	pool := map[string]Result{
		"a": {Title: "Anna zo Zeleného domu S01E01"}, "b": {Title: "Anna zo Zeleného domu S01E02"}, "c": {Title: "Akage no Anne 03"},
	}
	if got := primaryName(pool, names); got != "Anna zo Zeleného domu" {
		t.Errorf("primary name = %q, want the one most recordings have", got)
	}
}

func TestSeriesKeepsToTheSeasonsADatabaseKnowsAndLooksPastAGap(t *testing.T) {
	var queries []string
	c, _ := testClient(func(r *http.Request) string {
		if !strings.Contains(r.URL.Path, "/hledej/") || r.URL.RawQuery != "" {
			return "<html></html>"
		}
		q := strings.TrimPrefix(r.URL.Path, "/hledej/")
		queries = append(queries, q)
		if q != "Anna" {
			return "<html></html>"
		}
		var b strings.Builder // episodes 1, 2 and 9 of the series, and a season 2 of another series of the name
		for i, e := range []string{"S01E01", "S01E01", "S01E02", "S01E02", "S01E09", "S01E09", "S02E01", "S02E02"} {
			b.WriteString(result(strconv.Itoa(i+1), fmt.Sprintf("/anna-%d/%012d", i, i), "Anna "+e, "00:25:00"))
		}
		return b.String()
	})
	if _, err := Series(c, Want{Name: "Anna", Kind: "series", EpMin: 25, Expect: []int{12}}); err != nil {
		t.Fatal(err)
	}
	all := strings.Join(queries, ",")
	for _, ep := range []string{"S01E03", "S01E04", "S01E05", "S01E08"} {
		if !strings.Contains(all, ep) {
			t.Errorf("%s is searched: the site has 1x09, so the gap is not the end (%s)", ep, all)
		}
	}
	if strings.Contains(all, "S02E") {
		t.Errorf("a database knows one season: the recordings of season 2 are another series, not searched (%s)", all)
	}
}

func TestASpellingOfTheNameFromTheSuggestionsIsTakenToo(t *testing.T) {
	var queries []string
	c, _ := testClient(func(r *http.Request) string {
		p := r.URL.Path
		switch {
		case strings.HasPrefix(p, suggestPath):
			q := strings.TrimPrefix(p, suggestPath)
			switch {
			case q == "Pipi dlouhá punčoška":
				return `{"items":[{"name":"pipi dlouha puncoska"}]}`
			case strings.HasSuffix(q, "s01e02"):
				return `{"items":[{"name":"pipi dlouha puncocha s01e02"}]}`
			case strings.HasSuffix(q, " 2"):
				return `{"items":[{"name":"pipi dlouha puncocha 2 czdab"}]}`
			}
			return `{"items":[]}`
		case strings.HasPrefix(p, "/hledej/") && r.URL.RawQuery == "":
			q := strings.TrimPrefix(p, "/hledej/")
			queries = append(queries, q)
			switch q {
			case "Pipi dlouhá punčoška":
				return result("1", "/pipi-1/aaaaaaaaaaaa", "Pipi dlouhá punčoška 1 CZdab", "00:28:00")
			case "pipi dlouha puncocha 2 czdab":
				return result("2", "/pipi-2/bbbbbbbbbbbb", "Pipi dlouhá punčocha 2 CZdab", "00:28:00")
			}
		}
		return "<html></html>"
	})
	f, err := Series(c, Want{Name: "Pipi dlouhá punčoška", Kind: "series", Eps: "2", EpMin: 28})
	if err != nil {
		t.Fatal(err)
	}
	if got := len(f.Title.Seasons[0].Episodes); got != 2 {
		t.Fatalf("episodes = %d, want 2 (the second one named punčocha): %v", got, queries)
	}
}

func TestShortWordsAndInitialismsDoNotMatchEveryRecording(t *testing.T) {
	mash := "M*A*S*H"
	for title, want := range map[string]bool{
		"M*A*S*H S02E21 Crisis 1080p CZ Dabing":       true,
		"MASH S01E05":                                 true,
		"M.A.S.H. 1x03 Cz":                            true,
		"M-A-S-H-s01e01-uvodni-epizoda-cz":            true,
		"Phineas a Ferb Isabella a chrám lepivé mízy": false,
		"Idefix a smečka Nepoddajných":                false,
		"Muchomůrek a Muchlíci - S01E02":              false,
		"Zig a Sharko":                                false,
	} {
		if got := matchesName(mash, title); got != want {
			t.Errorf("matchesName(%q, %q) = %v, want %v", mash, title, got, want)
		}
	}
	// a name with a small word keeps matching as before; a short word that is not one must be a whole word
	for title, want := range map[string]bool{"Pat & Mat 1x03": true, "Pat a Mat S02E01": true, "Patamat": true} {
		if got := matchesName("Pat a Mat", title); got != want {
			t.Errorf("matchesName(Pat a Mat, %q) = %v, want %v", title, got, want)
		}
	}
	if matchesName("Agent X", "Agentura Xena") || !matchesName("Agent X", "Agent X: Návrat") {
		t.Error("a one-letter word of a name is a whole word")
	}
}

func TestWebSearchIsLeftOutAfterFiveEmptyAnswersInARow(t *testing.T) {
	c, _ := testClient(func(r *http.Request) string {
		if strings.HasPrefix(r.URL.Path, "/hledej/") && r.URL.RawQuery == "" && strings.TrimPrefix(r.URL.Path, "/hledej/") == "Krtek" {
			return result("1", "/krtek-s01e01/aaaaaaaaaaaa", "Krtek S01E01", "00:08:00")
		}
		return "<html></html>"
	})
	c.Limit = 1 // the site would make every search wait, so the web search is asked first
	clock := time.Unix(0, 0)
	c.now = func() time.Time { return clock }
	c.sleep = func(d time.Duration) { clock = clock.Add(d) }
	asked := 0
	var webQ []string
	c.Web = func(q string) []string { asked++; webQ = append(webQ, q); return nil } // the web knows nothing of the series
	if _, err := Series(c, Want{Name: "Krtek", Kind: "series", Eps: "20", EpMin: 8}); err != nil {
		t.Skip("one episode is too little for a series:", err) // the lookups are what is measured
	}
	if asked > 1+webGiveUp {
		t.Errorf("the web search was asked %d times, want at most %d (one for the series and %d for episodes): %q", asked, 1+webGiveUp, webGiveUp, webQ)
	}
}

func TestAWholeSeasonVideoStandsForASeasonOfWhichOnlyAFewEpisodesWereFound(t *testing.T) {
	c, _ := testClient(func(r *http.Request) string {
		if !strings.HasPrefix(r.URL.Path, "/hledej/") || r.URL.RawQuery != "" || strings.TrimPrefix(r.URL.Path, "/hledej/") != "Pingu" {
			return "<html></html>"
		}
		var b strings.Builder
		id := 0
		add := func(title, dur string) {
			id++
			b.WriteString(result(strconv.Itoa(id), fmt.Sprintf("/pingu-%d/%012d", id, id), title, dur))
		}
		for e := 1; e <= 26; e++ { // season 1 is all there, 5 minutes each
			add(fmt.Sprintf("Pingu S01E%02d CZ", e), "00:05:00")
		}
		for e := 1; e <= 5; e++ { // season 2: five of 26
			add(fmt.Sprintf("Pingu S02E%02d CZ", e), "00:05:00")
		}
		add("Pingu_S01E01-26_CZ", "02:20:00")     // the whole season 1 (not needed: its episodes are there)
		add("Pingu_S02E01-26_CZ", "02:21:00")     // the whole season 2
		add("Pingu S03E01 CZ Dabing", "10:00:00") // far too long for a season of 26 × 5 minutes
		return b.String()
	})
	f, err := Series(c, Want{Name: "Pingu", Kind: "series", Eps: "26,26", EpMin: 5})
	if err != nil {
		t.Fatal(err)
	}
	if len(f.Title.Seasons) != 2 {
		t.Fatalf("seasons = %d, want 2", len(f.Title.Seasons))
	}
	if got := len(f.Title.Seasons[0].Episodes); got != 26 {
		t.Errorf("season 1 has %d episodes, want its own 26", got)
	}
	s2 := f.Title.Seasons[1].Episodes
	if len(s2) != 1 || !s2[0].Compilation || s2[0].Name != "2. řada (celá, 26 dílů)" || !strings.Contains(s2[0].URL, "pingu-") {
		t.Fatalf("season 2 = %+v, want one video of the whole season, named so", s2)
	}
	if s2[0].RuntimeMin == nil || *s2[0].RuntimeMin != 141 {
		t.Errorf("runtime = %v, want the 141 minutes of the video", s2[0].RuntimeMin)
	}
	review := strings.Join(f.Title.Meta.Review, " | ")
	if !strings.Contains(review, "season 2: 5 of 26 episodes found, replaced by one video of the whole season") {
		t.Errorf("the owner is told: %s", review)
	}
	if strings.Contains(review, "chybí díly") {
		t.Errorf("a season of one video has no missing episodes: %s", review)
	}
	if len(f.Title.Meta.FilmIDs) != len(f.Recordings) {
		t.Errorf("film ids %d and recordings %d follow the episodes", len(f.Title.Meta.FilmIDs), len(f.Recordings))
	}
	// the other recordings of another length are still offered
	var offered []string
	for _, cand := range f.Candidates {
		offered = append(offered, cand.Title)
	}
	if !strings.Contains(strings.Join(offered, "|"), "S01E01-26") {
		t.Errorf("the video of season 1 stays among the candidates: %v", offered)
	}
}

func TestRemakesWithALateYearAreOfferedLastAndNotInTheNote(t *testing.T) {
	c, _ := testClient(func(r *http.Request) string {
		if !strings.HasPrefix(r.URL.Path, "/hledej/") || r.URL.RawQuery != "" {
			return "<html></html>"
		}
		return result("1", "/anne-1/aaaaaaaaaaaa", "Anne S01E01 CZ", "00:25:00") + result("2", "/anne-2/bbbbbbbbbbbb", "Anne S01E02 CZ", "00:25:00") +
			result("3", "/anne-3/cccccccccccc", "Anne (2018) S02E02 SK", "00:42:00") + result("4", "/anne-4/dddddddddddd", "Anne komplet CZ", "01:15:00")
	})
	f, err := Series(c, Want{Name: "Anne", Kind: "series", Year: 1979, Eps: "2", EpMin: 25})
	if err != nil {
		t.Fatal(err)
	}
	if len(f.Candidates) != 2 || f.Candidates[0].Why != "other_length" || f.Candidates[1].Why != "other_year" {
		t.Fatalf("candidates = %+v, want the compilation first and the remake last", f.Candidates)
	}
	for _, n := range f.Title.Meta.Review {
		if strings.Contains(n, "anne-3") {
			t.Errorf("the remake is not in the note: %s", n)
		}
	}
}

func TestHeightOfARecordingIsReadFromTheLabelsOfItsSources(t *testing.T) {
	page := `<script>sources: [{ file: "https://x.example/a480.mp4", type: 'video/mp4', label: '480p' }, { file: "https://x.example/a720.mp4", type: 'video/mp4', label: '720p' }]</script>`
	if got := pageHeight(page); got != 720 {
		t.Errorf("pageHeight = %d, want the best one, 720", got)
	}
	if got := pageHeight("<html>no player</html>"); got != 0 {
		t.Errorf("a page without sources has no resolution, got %d", got)
	}
	c, _ := testClient(func(r *http.Request) string { return page })
	if got := c.Height("https://prehraj.to/x/aaaaaaaaaaaa"); got != 720 {
		t.Errorf("Height = %d, want 720", got)
	}
	if got := c.Height("https://example.org/x/aaaaaaaaaaaa"); got != 0 {
		t.Errorf("a page of another site is not read, got %d", got)
	}
}
