package prehraj

import (
	"io"
	"net/http"
	"strings"
	"testing"
)

func TestEpisodeRangeAndParenNumber(t *testing.T) {
	if got := episodeName([]string{"Lucas the Spider"}, "Lucas the Spider S01E18-E20", Episode{1, 18}); got != "Díly 18–20" {
		t.Errorf("range name = %q", got)
	}
	title := "(O hajném Robátkovi a jelenu Větrníkovi)-04-jak-pan-kotrc-natrhal-josefce-svatebni-kytku"
	ep, ok := parseEpisode(title)
	if !ok || ep.Number != 4 {
		t.Errorf("parseEpisode = %v %v", ep, ok)
	}
	if got := episodeName([]string{"Hajný Robátko"}, title, ep); got != "Jak pan kotrc natrhal josefce svatebni kytku" {
		t.Errorf("name = %q", got)
	}
}

func TestWithinExpected(t *testing.T) {
	exp := []int{13, 13, 13}
	for ep, want := range map[Episode]bool{
		{1, 39}: true, // numbered through the whole series
		{2, 13}: true,
		{3, 14}: false, // another series with a similar name
		{4, 1}:  false, // a season the database does not have
		{0, 1}:  false,
	} {
		if got := withinExpected(exp, ep); got != want {
			t.Errorf("withinExpected(%v) = %v, want %v", ep, got, want)
		}
	}
	if !withinExpected(nil, Episode{7, 99}) {
		t.Error("without counts everything fits")
	}
}

func TestParseEpisodeIn(t *testing.T) {
	names := []string{"Kubula a Kuba Kubikula"}
	for title, want := range map[string]Episode{
		"Kubula a Kuba Kubikula 05 Barbucha jde strasit Randu byDejv":                           {1, 5},
		"Kubula a Kuba Kubikula 5. Barbucha jde strasit Randu":                                  {1, 5},
		"Kubula a Kuba Kubikula 3. Ve Vareckach a Hrncich":                                      {1, 3},
		"Večerníček - Kubula a Kuba Kubikula  -  02 S Barbuchou po světě (1986) CS by Telefilm": {1, 2},
		"Kubula a Kuba Kubikula 03 Ve Vařečkách a Hrncích [1986] CS, večerníček telefilm":       {1, 3},
		"Kubula a Kuba Kubikula - S1E1 Za Časů Ušatých Čepic CS":                                {1, 1},
		"(kubula-a-kuba-kubikula)-03-ve-vareckach-a-hrncich 85 DVBT_CZ-(romin)":                 {1, 3},
		"CZ_Kubula_a_Kuba_Kubikula_S02E16_Chmeli.avi":                                           {2, 16}, // an underscore is no word boundary for \b
		"Kubula_a_Kuba_Kubikula_s02e16_dvdrip.xvid.avi":                                         {2, 16},
	} {
		got, ok := parseEpisodeIn(names, title)
		if !ok || got != want {
			t.Errorf("parseEpisodeIn(%q) = %v %v, want %v", title, got, ok, want)
		}
	}
	for _, title := range []string{
		"Kubula a Kuba Kubikula byDejv",  // the whole series
		"Kubula a Kuba Kubikula 1986 CS", // a year is not an episode
		"Kubula a Kuba Kubikula 720p CS", // nor a resolution
		"KUBULA A KUBA KUBIKULA.mp4",
		"Pohádky 05 Něco jiného", // another name
	} {
		if got, ok := parseEpisodeIn(names, title); ok {
			t.Errorf("parseEpisodeIn(%q) = %v, want none", title, got)
		}
	}
}

type pageTransport struct{ body string }

func (p pageTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(p.body)), Header: http.Header{}, Request: r}, nil
}

func TestRecordingFromPage(t *testing.T) {
	page := `<meta property="og:title" content="2026_Andel Pane 2 (2016) CZ komedie - online ke zhlédnutí a stažení - Přehraj.to">
<meta itemprop="duration" content="01:35:18" /><span>776.83 MB</span>`
	c := NewClient(0, "")
	c.HTTP = &http.Client{Transport: pageTransport{page}}
	r, err := c.RecordingFromPage("https://prehrajto.cz/2026-andel-pane-2-2016-cz-komedie/7832d83c8062cf5b")
	if err != nil {
		t.Fatal(err)
	}
	if r.URL != "https://prehraj.to/2026-andel-pane-2-2016-cz-komedie/7832d83c8062cf5b" || r.Title != "2026_Andel Pane 2 (2016) CZ komedie" ||
		r.Dur != 95*60+18 || r.MB < 776 || r.MB > 777 || r.ID == 0 || !strings.HasSuffix(r.Thumb, "/7/8/3/2/d/8/7832d83c8062cf5b/1.jpg") {
		t.Errorf("recording = %+v", r)
	}
	for _, bad := range []string{"https://example.org/x/7832d83c8062cf5b", "https://prehraj.to/hledej/abc", "not a url"} {
		if _, err := c.RecordingFromPage(bad); err == nil {
			t.Errorf("%q should be refused", bad)
		}
	}
	// a given recording skips the search: Film takes it as the only candidate, even with a length the search would refuse
	f, err := Film(c, Want{Name: "Anděl Páně 2", Kind: "film", Year: 2016, MinMin: 120, Recording: "https://prehrajto.cz/2026-andel-pane-2-2016-cz-komedie/7832d83c8062cf5b"})
	if err != nil || f.Title.URL != r.URL {
		t.Errorf("Film = %v, %v", f, err)
	}
}

func TestBareEpisodeNumber(t *testing.T) {
	for title, want := range map[string]int{
		"Dasenka.E02.Jak.uvidela.svet":            2,
		"Dášeňka E05 Mnoho vody uteklo CZ Dabing": 5,
		"o-loupeznikovi-rumcajsovi-e04-cz-dabing": 4,
	} {
		if ep, ok := parseEpisode(title); !ok || ep.Number != want {
			t.Errorf("parseEpisode(%q) = %v %v, want %d", title, ep, ok, want)
		}
	}
	for _, title := range []string{"Dasenka CZ", "Hotel Eden 2010", "Jak Se Mach Vratili"} {
		if ep, ok := parseEpisode(title); ok {
			t.Errorf("parseEpisode(%q) = %v, want none", title, ep)
		}
	}
	if got := episodeName([]string{"Dášeňka"}, "Dasenka.E02.Jak.uvidela.svet", Episode{1, 2}); got != "Jak uvidela svet" {
		t.Errorf("name = %q", got)
	}
}

func TestSearchNamesTakeTheNameFromTheLink(t *testing.T) {
	names := searchNames(Want{Name: "Hajný Robátko", Link: "https://www.csfd.cz/film/215369-o-hajnem-robatkovi-a-jelenu-vetrnikovi/"})
	if len(names) != 2 || names[1] != "o hajnem robatkovi a jelenu vetrnikovi" {
		t.Errorf("names = %q", names)
	}
	// the same words (with or without diacritics) are not queried twice
	names = searchNames(Want{Name: "Pingu", Aka: []string{"pingu"}, Link: "https://www.csfd.cz/film/210378-pingu/"})
	if len(names) != 1 {
		t.Errorf("names = %q", names)
	}
}

func TestMissingEpisodeIsFoundByItsNameAndAFilmByTheWebSearch(t *testing.T) {
	cf := Want{Name: "Včelí medvídci", Kind: "series"}
	names := searchNames(cf)
	rs := []Result{
		{Title: "Včelí medvídci - Boty pro Kvapníka - YouTube", Dur: 540, URL: "u1"},
		{Title: "Včelí medvídci - Splašený", Dur: 520, URL: "u2"},
		{Title: "Boty pro Kvapníka (jiný seriál)", Dur: 540, URL: "u3"},
	}
	got := byEpisodeName(cf, names, "Boty pro Kvapníka", rs)
	if len(got) != 1 || got[0].URL != "u1" {
		t.Errorf("by name = %v", got)
	}
	// findMissingByName fills only what is missing, by the names the importer gave
	groups := map[Episode][]Result{{1, 1}: {{URL: "have"}}}
	c := NewClient(0, "")
	c.Web = func(q string) []string { return nil }
	cf.EpNames = map[Episode]string{{1, 1}: "Zlobivý"} // present: nothing is searched for it
	findMissingByName(c, cf, names, groups)
	if len(groups) != 1 {
		t.Errorf("groups = %v", groups)
	}
	// a film the search of the site does not list is taken from the page the web search finds
	page := `<meta property="og:title" content="2026_Andel Pane 2 (2016) CZ komedie - online ke zhlédnutí a stažení - Přehraj.to">
<meta itemprop="duration" content="01:35:18" /><span>776.83 MB</span>`
	c = NewClient(0, "")
	c.HTTP = &http.Client{Transport: pageTransport{page}}
	c.Web = func(q string) []string {
		return []string{"https://prehrajto.cz/2026-andel-pane-2-2016-cz-komedie/7832d83c8062cf5b"}
	}
	// the search of the site finds nothing (every page is this one, without results): the film comes from the web search
	f, err := Film(c, Want{Name: "Anděl Páně 2", Kind: "film", Year: 2016, MinMin: 60})
	if err != nil || f.Title.URL != "https://prehraj.to/2026-andel-pane-2-2016-cz-komedie/7832d83c8062cf5b" {
		t.Errorf("Film = %v, %v", f, err)
	}
	c.Web = nil
	if _, err := Film(c, Want{Name: "Anděl Páně 2", Kind: "film", Year: 2016, MinMin: 60}); err == nil {
		t.Error("without the web search nothing is found")
	}
}

func TestFilmGuardsAgainstAnotherFilmWithTheSameShortName(t *testing.T) {
	cf := Want{Name: "Akt", Kind: "film", Year: 1997, MinMin: 60, RunMin: 100}
	names := searchNames(cf)
	pool := map[string]Result{}
	var rej rejected
	addMatching(&cf, pool, []Result{
		{URL: "wrong-year", Title: "Akt 1998 1080p CZ dabing", Dur: 100 * 60},   // a name of one word: the year must be exact
		{URL: "too-long", Title: "Akt 1997 extended", Dur: 140 * 60},            // 140 min against 100: another film
		{URL: "ok", Title: "Jára Cimrman, Akt - 1997", Dur: 103 * 60},           // the right one
		{URL: "extended", Title: "Akt (1997) prodloužená verze", Dur: 125 * 60}, // an extended cut is fine
	}, names, cf.MinMin, &rej)
	if _, ok := pool["ok"]; !ok || pool["extended"].URL == "" || pool["wrong-year"].URL != "" || pool["too-long"].URL != "" {
		t.Errorf("pool = %v, rejected: %v", pool, rej)
	}
	// a longer name keeps the tolerance of a year
	cf2 := Want{Name: "Posel z Liptákova", Kind: "film", Year: 1997}
	if !cf2.sameFilm("Posel z Liptákova (1998)", searchNames(cf2)) {
		t.Error("a year off by one is fine for a longer name")
	}
}

// queryTransport answers a search with one result when the query has the year and with an empty page otherwise, and remembers the queries.
type queryTransport struct {
	seen *[]string
}

func (q queryTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	*q.seen = append(*q.seen, r.URL.Path)
	body := "<html></html>"
	if strings.Contains(r.URL.Path, "2016") && !strings.Contains(r.URL.RawQuery, "page=2") {
		body = `<div class="video__picture--container" data-video-id="7"><a href="/andel-pane-2-2016-cz/7832d83c8062cf5b" title="Anděl Páně 2 (2016) CZ"></a> 01:35:18 700 MB</div>`
	}
	return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body)), Header: http.Header{}, Request: r}, nil
}

func TestFilmSearchesWithTheYearFirstAndWithoutItOnlyWhenThatFindsNothing(t *testing.T) {
	var seen []string
	c := NewClient(0, "")
	c.HTTP = &http.Client{Transport: queryTransport{&seen}}
	f, err := Film(c, Want{Name: "Anděl Páně 2", Kind: "film", Year: 2016, MinMin: 60})
	if err != nil || f.Title.URL != "https://prehraj.to/andel-pane-2-2016-cz/7832d83c8062cf5b" {
		t.Fatalf("Film = %v, %v", f, err)
	}
	for _, p := range seen {
		if !strings.Contains(p, "2016") {
			t.Errorf("the year found it, nothing should be searched without it: %v", seen)
		}
	}
	// the year finds nothing (another year in the recording): the name alone is searched after it
	seen = nil
	_, _ = Film(c, Want{Name: "Kubula", Kind: "film", Year: 1986, MinMin: 5})
	if len(seen) < 2 || !strings.Contains(seen[0], "1986") || strings.Contains(seen[len(seen)-1], "1986") {
		t.Errorf("queries = %v", seen)
	}
}

func TestRankPrefersCzechWithoutEnglishOrSlovakThenNoLanguageThenTheRest(t *testing.T) {
	rs := []Result{
		{Title: "Gruffalo 2009 EN 1080p", MB: 2000, Dur: 1600},
		{Title: "Gruffalo 2009 SK dabing 1080p", MB: 2100, Dur: 1600},
		{Title: "Gruffalo 2009 CZ SK EN 1080p", MB: 2500, Dur: 1600}, // Czech, but with other languages
		{Title: "Gruffalo 2009 CS 720p", MB: 900, Dur: 1600},
		{Title: "Gruffalo 2009 1080p", MB: 2200, Dur: 1600}, // no language marked
		{Title: "Gruffalo 2009 CS 1080p", MB: 1800, Dur: 1600},
		{Title: "Gruffalo 2009 CZ titulky 1080p", MB: 2300, Dur: 1600}, // Czech subtitles only
	}
	got := rank(rs, false, true, 0)
	var order []string
	for _, r := range got {
		order = append(order, r.Title)
	}
	want := []string{
		"Gruffalo 2009 CS 1080p", // Czech only, the larger picture first
		"Gruffalo 2009 CS 720p",
		"Gruffalo 2009 1080p",          // then no language marked
		"Gruffalo 2009 CZ SK EN 1080p", // then the rest, by the picture and the size
	}
	for i, w := range want {
		if order[i] != w {
			t.Fatalf("order = %q, want %q first", order, want)
		}
	}
	for _, r := range got[4:] {
		if langTier(r.Title) != 2 {
			t.Errorf("%q should come last", r.Title)
		}
	}
	// without a wish for Czech the language is not looked at: the larger picture wins
	if rank(rs, false, false, 0)[0].Title != "Gruffalo 2009 CZ SK EN 1080p" {
		t.Errorf("another language wanted: %q", rank(rs, false, false, 0)[0].Title)
	}
}

func TestLangTierAndResolution(t *testing.T) {
	for title, want := range map[string]int{
		"Film CS": 0, "Film CZ dabing 1080p": 0, "Film 1080p": 1, "Film EN": 2, "Film CZ SK": 2, "Film CZ titulky": 2, "Film CZ-tit": 2, "Film 2012 CZ tit 1080p": 2, "Film SK dabing": 2, "Film slovensky": 2,
	} {
		if got := langTier(title); got != want {
			t.Errorf("langTier(%q) = %d, want %d", title, got, want)
		}
	}
	for r, want := range map[Result]int{
		{Title: "Film 1080p"}:                1080,
		{Title: "Film 4K CZ"}:                2160,
		{Title: "Film FHD"}:                  1080,
		{Title: "Film", MB: 4000, Dur: 5400}: 720, // 44 MB per minute: not yet a full HD
		{Title: "Film", MB: 7000, Dur: 5400}: 1080,
		{Title: "Film", MB: 700, Dur: 5400}:  480,
		{Title: "Film"}:                      0,
	} {
		if got := resolution(r); got != want {
			t.Errorf("resolution(%+v) = %d, want %d", r, got, want)
		}
	}
}

func TestLowResIsKnownByTheNameOrBySizePerMinute(t *testing.T) {
	if !lowRes(Result{Title: "Chuggington S1E2 CS", Dur: 603, MB: 53}) {
		t.Error("5 MB a minute is a small picture")
	}
	if !lowRes(Result{Title: "Film 480p", Dur: 5400, MB: 4000}) {
		t.Error("480p")
	}
	if lowRes(Result{Title: "Film 1080p", Dur: 5400, MB: 400}) {
		t.Error("1080p")
	}
	if lowRes(Result{Title: "Film"}) {
		t.Error("unknown is not low")
	}
}

func TestRankPutsACutCopyLastWhenTheLengthIsKnown(t *testing.T) {
	rs := []Result{
		{URL: "a", Title: "Ferda Mravenec 01x07 TV serial 1984 CZ 1080p", Dur: 651, MB: 139}, // cut: 10:51 of 24:30
		{URL: "b", Title: "Ferda Mravenec - S1E7 Jak dostal koník nový domek CS", Dur: 1473, MB: 170},
	}
	if got := rank(rs, false, true, 24*60); got[0].URL != "b" {
		t.Errorf("the copy of the length of the episode first: %q", got[0].Title)
	}
}
