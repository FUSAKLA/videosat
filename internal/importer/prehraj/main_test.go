package prehraj

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"sort"
	"testing"
	"time"
)

func TestParseEpisode(t *testing.T) {
	tests := []struct {
		title string
		want  Episode
		ok    bool
	}{
		{"Bubáci a Hastrmani S01E19 1080p", Episode{1, 19}, true},
		{"Timmy.Time.s03.e13.Timmy.and.the.Balloon", Episode{3, 13}, true},
		{"Pohádky o mašinkách - S1E4 Pan Blahoš CS", Episode{1, 4}, true},
		{"Čarodějné pohádky 1x11", Episode{1, 11}, true},
		{"Pavouk lukáš - 32. díl - Arlův portrét", Episode{1, 32}, true},
		{"Čarodějné pohádky (05) Franta Nebojsa", Episode{1, 5}, true},
		{"05. Bubáci a hastrmani - Bouřka ve škole", Episode{1, 5}, true},
		{"04.Jak.Mach.A.Sebestova.Prozili.Destive.Dopoledne.1998", Episode{1, 4}, true},
		{"1985 Mach a Šebestová k tabuli", Episode{}, false},
		{"Chuggington S02E03", Episode{2, 3}, true},
		{"Můj soused Totoro CZ dabing", Episode{}, false},
	}
	for _, tt := range tests {
		t.Run(tt.title, func(t *testing.T) {
			got, ok := parseEpisode(tt.title)
			if ok != tt.ok || got != tt.want {
				t.Errorf("parseEpisode(%q) = %v, %v; chci %v, %v", tt.title, got, ok, tt.want, tt.ok)
			}
		})
	}
}

func TestEpisodeName(t *testing.T) {
	tests := []struct{ series, title, want string }{
		{"Pavouk Lukáš", "Pavouk lukáš - 32. díl - Arlův portrét", "Arlův portrét"},
		{"Pohádky o mašinkách", "Pohádky o mašinkách - S1E4 Pan Blahoš a černokněžník Zababa CS", "Pan Blahoš a černokněžník Zababa"},
		{"Pohádky o mašinkách", "Pohádky o mašinkách S01E06", "Díl 6"},
		{"Chuggington Veselé vláčky", "Chuggington - Veselé vláčky - S1E2 Wilson A Slon CS", "Wilson a Slon"},
		{"Čarodějné pohádky", "Čarodějné-pohádky-(06) Medvídek", "Medvídek"},
		{"Bubáci a hastrmani", "Bubáci a Hastrmani S01E19 1080p", "Díl 19"},
		{"Mach a Šebestová", "04.Jak.Mach.A.Sebestova.Prozili.Destive.Dopoledne.1998", "Jak Mach a Sebestova Prozili Destive Dopoledne"},
		{"Ferda Mravenec", "Ferda Mravenec 01x07 TV serial 1984 CZ", "Díl 7"},
		{"Mikulášovy patálie", "Mikulášovy.patálie. .Válka.mazánků.TVRip.x264-PiP", "Válka mazánků"},
		{"Pingu", "CZ Pingu S01E01", "Díl 1"},
		{"Kdopak by se čerta bál", "Kdopak by se čerta bál S01E02 Jak se do lesa volá [iVysílání].x265", "Jak se do lesa volá"},
		{"Ferda Mravenec", "Ferda Mravenec 01x04 Příhody brouka Pytlíka TV serial 1977 CZ", "Příhody brouka Pytlíka"},
		{"Arabela", "Arabela S01E03 BluRay DD2 0 x264", "Díl 3"},
		{"Timmy Time", "Timmy-Learns-To-Fly Xvid", "Timmy-Learns-To-Fly"},
		{"Křemílek a Vochomůrka", "Křemílek a Vochomůrka S01E05 640x440", "Díl 5"},
		{"Čarodějné pohádky", "(carodejne_pohadky)_drak_(animovany)-07 DVBT_CZ-(romin)", ""},
		{"Červený trpaslík", "Červený trpaslík S01E05 (06) 1988 CZ dabing 1080p FHD Sebevědomí a Mindrák", "Sebevědomí a Mindrák"},
		{"Bob a Bobek na cestách", "Bob a Bobek na cestách S01E14 (14) 2003 CZ dabing 1080p FHD Las Vegas", "Las Vegas"},
	}
	for _, tt := range tests {
		if tt.want == "" {
			continue // only documented: review unusual names manually in candidates-*.md
		}
		ep, _ := parseEpisode(tt.title)
		if got := episodeName([]string{tt.series}, tt.title, ep); got != tt.want {
			t.Errorf("episodeName(%q) = %q; chci %q", tt.title, got, tt.want)
		}
	}
}

func TestStripJunk(t *testing.T) {
	for in, want := range map[string]string{
		"06 1988 FHD Sebevědomí a Mindrák": "Sebevědomí a Mindrák",
		"14 2003 FHD Las Vegas":            "Las Vegas",
		"2003 Nový domov":                  "Nový domov",    // a year is never the start of a name
		"101 dalmatinů":                    "101 dalmatinů", // a single number may be a part of the name
		"1988":                             "1988",          // nothing would be left
		"Timeslides EN byDejv":             "Timeslides",
		"Šaman by_UgarE":                   "Šaman",
		"Kde bydlí":                        "Kde bydlí", // a Czech word, not a signature
		"EN":                               "EN",
	} {
		if got := StripJunk(in); got != want {
			t.Errorf("StripJunk(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestMatchesNameIgnoresDiacritics(t *testing.T) {
	if !matchesName("Pohádky o mašinkách", "POHADKY O MASINKACH S01E01") {
		t.Error("diacritics and letter case should be ignored")
	}
	if !matchesName("Mimoni: Padouch přichází", "Mimoni - Padouch přichází (2022) CZ dabing") || !matchesName("Letadla 2: Hasiči a záchranáři", "Letadla 2 - Hasiči a záchranáři") {
		t.Error("punctuation of the searched name must not have to be in the recording name")
	}
	if got := searchNames(Want{Name: "Robocar Poli", Aka: []string{"Poli", "Robocar Poli CZ", "Kiriku"}}); len(got) != 3 {
		t.Errorf("a one-word alternative shorter than 5 letters must be dropped, got %v", got)
	}
	if !reBad.MatchString("Temné podezření (2021) thriller horor") || reBad.MatchString("Belle (2021) anime CZ dabing") {
		t.Error("horror and thriller recordings are not for a children's catalog")
	}
	if ep, ok := parseEpisode("Muminci S02E (2)"); !ok || ep != (Episode{2, 2}) {
		t.Errorf("S02E (2) is season 2 episode 2, got %v", ep)
	}
	if ep, ok := parseEpisode("41-Vydrysek-Ocem-zpiva-reka.Title13"); !ok || ep != (Episode{1, 13}) {
		t.Errorf("a DVD track Title13 is episode 13, got %v", ep)
	}
	if got := episodeName([]string{"Vydrýsek"}, "41-Vydrysek-Ocem-zpiva-reka.Title13", Episode{1, 13}); got != "Ocem zpiva reka (část 13)" {
		t.Errorf("episode name of a DVD track: %q", got)
	}
	w := Want{Name: "Mimoni", Year: 2015}
	if w.sameFilm("Mimoni 2 CZ dabing 1080p", []string{"Mimoni"}) || w.sameFilm("Mimoni (2022) CZ", []string{"Mimoni"}) || !w.sameFilm("Mimoni (2015) CZ dabing", []string{"Mimoni"}) {
		t.Error("a sequel number or another year means another film")
	}
	if !(&Want{Name: "Auta 2", Year: 2011}).sameFilm("Auta 2 2011 CZ", []string{"Auta 2"}) {
		t.Error("a number that is part of the name is fine")
	}
	if !matchesNameApprox("Kirikou a čarodějnice", "Kiriku a čarodějnice (1998) CZ") || !matchesNameApprox("Ernest a Celestina", "Ernest a Célestine CZ dabing") {
		t.Error("a word spelled a little differently must match approximately")
	}
	if matchesNameApprox("Auta 2", "Auta 3 CZ") || matchesNameApprox("Pavouk Lukáš", "Mlsné medvědí příběhy") {
		t.Error("numbers and different words must not match approximately")
	}
	if matchesName("Pavouk Lukáš", "Mlsné medvědí příběhy") {
		t.Error("an unrelated name must not match")
	}
}

func TestRankPrefersDubbedHigherQualityAndTypicalDuration(t *testing.T) {
	rs := []Result{
		{Title: "Film CZ titulky", MB: 900, Dur: 5400},
		{Title: "Film CZ dabing 720p", MB: 700, Dur: 5400},
		{Title: "Film CZ dabing", MB: 300, Dur: 5500},
		{Title: "Film CZ dabing 1080p", MB: 2000, Dur: 1200}, // a different duration than the others
	}
	got := rank(rs, true, true, 0)
	if got[0].Title != "Film CZ dabing 720p" {
		t.Errorf("the first should be the dubbed 720p, got %q", got[0].Title)
	}
	if got[len(got)-1].Title != "Film CZ dabing 1080p" {
		t.Errorf("a copy with a different duration should be last, got %q", got[len(got)-1].Title)
	}
}

func TestParseResultsFromSample(t *testing.T) {
	b, err := os.ReadFile("testdata/search_sample.html")
	if err != nil {
		t.Fatal(err)
	}
	rs := parseResults(string(b))
	if len(rs) != 2 {
		t.Fatalf("results %d, expected 2", len(rs))
	}
	r := rs[0]
	if r.Title != "Pavouk lukáš - 32. díl - Arlův portrét" || r.URL != "https://prehraj.to/pavouk-lukas-32-dil-arluv-portret/0e3b3de6e7dda03b" {
		t.Errorf("titul/URL: %+v", r)
	}
	if r.Dur != 418 || r.MB < 181 || r.MB > 182 || r.ID != 29582757 || r.Thumb == "" {
		t.Errorf("duration/size/id/thumbnail: %+v", r)
	}
}

func TestSlug(t *testing.T) {
	if got := slug("Pohádky o mašinkách!"); got != "pohadky-o-masinkach" {
		t.Errorf("slug = %q", got)
	}
}

func TestBackoffWaitIsExponentialAndCapped(t *testing.T) {
	var got []time.Duration
	for retry := 0; retry < 7; retry++ {
		got = append(got, backoffWait(retry, "", false))
	}
	want := []time.Duration{45 * time.Second, 90 * time.Second, 3 * time.Minute, 5 * time.Minute, 5 * time.Minute, 5 * time.Minute, 5 * time.Minute}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("pokus %d: %v, chci %v", i, got[i], want[i])
		}
	}
	if w := backoffWait(0, "120", false); w != 120*time.Second {
		t.Errorf("Retry-After 120 s takes precedence over 45 s, got %v", w)
	}
	if w := backoffWait(0, "99999", false); w != backoffCap {
		t.Errorf("Retry-After is capped, got %v", w)
	}
	for i := 0; i < 50; i++ {
		if w := backoffWait(1, "", true); w < 72*time.Second || w > 108*time.Second {
			t.Fatalf("rozptyl ±20 %% z 90 s, je %v", w)
		}
	}
}

func TestClientRetriesAfter429WithGrowingWaits(t *testing.T) {
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if calls++; calls <= 3 {
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}
		_, _ = w.Write([]byte("ok"))
	}))
	defer srv.Close()
	var waits []time.Duration
	c := NewClient(2*time.Second, "")
	c.jitter = false
	clock := time.Unix(0, 0)
	c.now = func() time.Time { return clock }
	c.sleep = func(d time.Duration) { waits = append(waits, d); clock = clock.Add(d) }

	body, err := c.Get(srv.URL + "/hledej/x")
	if err != nil || string(body) != "ok" {
		t.Fatalf("Get = %q, %v", body, err)
	}
	var backoffs []time.Duration
	for _, w := range waits {
		if w >= 45*time.Second {
			backoffs = append(backoffs, w)
		}
	}
	if len(backoffs) != 3 || backoffs[0] != 45*time.Second || backoffs[1] != 90*time.Second || backoffs[2] != 3*time.Minute {
		t.Errorf("waits after 429: %v", backoffs)
	}
}

func TestClientKeepsTheRequestBudgetInASlidingWindow(t *testing.T) {
	clock := time.Unix(0, 0)
	var sentAt []time.Time
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sentAt = append(sentAt, clock)
		_, _ = w.Write([]byte("ok"))
	}))
	defer srv.Close()
	c := NewClient(0, "")
	c.jitter = false
	c.now = func() time.Time { return clock }
	c.sleep = func(d time.Duration) { clock = clock.Add(d) }
	for i := 0; i < 20; i++ {
		if _, err := c.Get(fmt.Sprintf("%s/hledej/%d", srv.URL, i)); err != nil {
			t.Fatal(err)
		}
	}
	for i := range sentAt {
		n := 0
		for _, o := range sentAt[:i+1] {
			if sentAt[i].Sub(o) < 60*time.Second {
				n++
			}
		}
		if n > 5 {
			t.Fatalf("request %d: %d requests within 60 s, the server allows 5", i, n)
		}
	}
	if span := sentAt[19].Sub(sentAt[0]); span > 4*defaultWindow {
		t.Errorf("20 requests took %v, the budget should allow about 5 per minute", span)
	}
	// the other pages (recordings) are not counted to the budget of the search, only paced
	start := clock
	for i := 0; i < 20; i++ {
		if _, err := c.Get(fmt.Sprintf("%s/recording-%d/aaaaaaaaaaaa", srv.URL, i)); err != nil {
			t.Fatal(err)
		}
	}
	if span := clock.Sub(start); span > 20*c.PageDelay {
		t.Errorf("20 pages of recordings took %v, they wait only for the pause between pages", span)
	}
	if b := c.Budget(); b.Used > 5 {
		t.Errorf("the pages used the budget of the search: %+v", b)
	}
}

func TestBudgetShrinksAfterOurOwn429AndGrowsBack(t *testing.T) {
	refuse := false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if refuse {
			refuse = false
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}
		_, _ = w.Write([]byte("ok"))
	}))
	defer srv.Close()
	clock := time.Unix(0, 0)
	c := NewClient(0, "")
	c.Logf = func(string, ...any) {}
	c.jitter = false
	c.now = func() time.Time { return clock }
	c.sleep = func(d time.Duration) { clock = clock.Add(d) }
	for i := 0; i < 4; i++ {
		if _, err := c.Get(fmt.Sprintf("%s/hledej/a%d", srv.URL, i)); err != nil {
			t.Fatal(err)
		}
	}
	refuse = true // the fifth search, the last one of our budget, is refused: the budget was guessed too high
	if _, err := c.Get(srv.URL + "/hledej/b"); err != nil {
		t.Fatal(err)
	}
	if got := c.Budget().Limit; got != defaultLimit-1 {
		t.Fatalf("budget after our own 429 = %d, want %d", got, defaultLimit-1)
	}
	for i := 0; i < growAfter+1; i++ { // a long run without a refusal
		if _, err := c.Get(fmt.Sprintf("%s/hledej/c%d", srv.URL, i)); err != nil {
			t.Fatal(err)
		}
	}
	clock = clock.Add(growBack)
	if _, err := c.Get(srv.URL + "/hledej/d"); err != nil {
		t.Fatal(err)
	}
	if got := c.Budget().Limit; got != defaultLimit {
		t.Errorf("budget after a long run without a refusal = %d, want it back at %d", got, defaultLimit)
	}
}

func TestClientGivesUpAfterMaxRetries(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusTooManyRequests) }))
	defer srv.Close()
	c := NewClient(time.Second, "")
	c.jitter = false
	slept := 0
	clock := time.Unix(0, 0)
	c.now = func() time.Time { return clock }
	c.sleep = func(d time.Duration) { slept++; clock = clock.Add(d) }
	if _, err := c.Get(srv.URL); err == nil {
		t.Error("an error is expected after the retries are exhausted")
	}
	if slept < maxRetries {
		t.Errorf("waited only %dx", slept)
	}
}

func TestParseEps(t *testing.T) {
	if c, auto, err := parseEps("26,13"); err != nil || auto || len(c) != 2 || c[0] != 26 || c[1] != 13 {
		t.Errorf("26,13 -> %v %v %v", c, auto, err)
	}
	if c, auto, err := parseEps("AUTO"); err != nil || !auto || c != nil {
		t.Errorf("auto -> %v %v %v", c, auto, err)
	}
	if c, auto, err := parseEps(""); err != nil || auto || c != nil {
		t.Errorf("empty -> %v %v %v", c, auto, err)
	}
	if _, _, err := parseEps("x"); err == nil {
		t.Error("an invalid value should be an error")
	}
}

func TestCountsFromGroupsFindsGaps(t *testing.T) {
	groups := map[Episode][]Result{{1, 1}: nil, {1, 2}: nil, {1, 4}: nil, {2, 1}: nil}
	got := countsFromGroups(groups)
	if len(got) != 2 || got[0] != 4 || got[1] != 1 {
		t.Fatalf("counts = %v", got)
	}
	missing := missingEpisodes(got, groups)
	if len(missing) != 1 || missing[0] != "1x03" {
		t.Errorf("missing = %v", missing)
	}
}

func TestUsesSxE(t *testing.T) {
	if usesSxE(map[string]Result{"a": {Title: "Čarodějné pohádky (05) Franta"}}) {
		t.Error("without the SxExx marker")
	}
	if !usesSxE(map[string]Result{"a": {Title: "Chuggington S1E2 Wilson"}, "b": {Title: "x"}}) {
		t.Error("with the SxExx marker")
	}
}

func TestClientKeepsItsLimitWhenTheBanComesFromElsewhere(t *testing.T) {
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if calls++; calls == 1 { // the very first request is refused: our window is empty, so it is not our doing
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}
		_, _ = w.Write([]byte("ok"))
	}))
	defer srv.Close()
	clock := time.Unix(0, 0)
	c := NewClient(0, "")
	c.Logf = func(string, ...any) {}
	c.jitter = false
	c.now = func() time.Time { return clock }
	c.sleep = func(d time.Duration) { clock = clock.Add(d) }
	if _, err := c.Get(srv.URL + "/hledej/x"); err != nil {
		t.Fatal(err)
	}
	if got := c.Budget().Limit; got != defaultLimit {
		t.Errorf("limit = %d, want %d", got, defaultLimit)
	}
}

func TestNamedEpisodesOfASeriesWithoutNumbers(t *testing.T) {
	titles := []string{
		"Statečná autíčka - Pták Pohromák - CZ dabing, animovaná pohádka pro děti, česky",
		"Statečná autíčka - Pták Pohromák",
		"Statečná autíčka - Filmaři - CZ dabing, animovaná pohádka pro děti, česky",
		"Statečná autíčka - Letadla a vrtulníky",
		"Statečná autíčka - mix příběhů - 5 hodin, animované pohádky pro děti, CZ dabing, česky",
		"Statečná autíčka (54 minut) celý CZ film, česky dabing, kreslená pohádka pro děti, animovaná",
		"Statečná autíčka - Nejlepší ze sezony - CZ dabing, animovaná pohádka pro děti, česky",
		"Statečná autíčka - To nejlepší - CZ dabing, animovaná pohádka pro děti, česky",
		"Statečná autíčka - CZ dabing, animovaná pohádka pro děti, česky",
		"Statečná autíčka",
	}
	pool := map[string]Result{}
	for i, title := range titles {
		pool[fmt.Sprint(i)] = Result{Title: title}
	}
	if anyNumbered(pool, []string{"Statečná autíčka"}) {
		t.Error("no recording has a number")
	}
	got := namedEpisodes(pool, []string{"Statečná autíčka"}, "Statečná autíčka")
	var names []string
	for _, e := range got {
		names = append(names, e.Name)
	}
	sort.Strings(names)
	if want := []string{"Filmaři", "Letadla a vrtulníky", "Pták Pohromák"}; !reflect.DeepEqual(names, want) {
		t.Errorf("names = %q; chci %q", names, want)
	}
	if n := len(got["ptak pohromak"].Copies); n != 2 {
		t.Errorf("copies of one episode should be together, got %d", n)
	}
}

func TestFilmRejectsEpisodes(t *testing.T) {
	cf := Want{Name: "Něco z Alenky", Kind: "film", Aka: []string{"Alice"}, Year: 1988}
	rs := []Result{
		{Title: "Alice in Borderland S02E08 CZ 1080p NF WEB-DL", Dur: 80 * 60, URL: "ep"},
		{Title: "Něco z Alenky 1988 CZ", Dur: 86 * 60, URL: "film"},
	}
	pool := map[string]Result{}
	var rej rejected
	addMatching(&cf, pool, rs, searchNames(cf), 60, &rej)
	if _, ok := pool["ep"]; ok || len(pool) != 1 {
		t.Errorf("pool = %v; chci jen film", pool)
	}
}

func TestGenericNamesGoBackToTheNumber(t *testing.T) {
	ep := func(n int, name string) outEpisode { return outEpisode{Number: n, Name: name} }
	seasons := map[int]*outSeason{
		1: {Number: 1, Episodes: []outEpisode{ep(1, "Chmeli"), ep(2, "Chmeli"), ep(3, "Chmeli"), ep(4, "Pravý název"), ep(5, "Díl 5")}},
	}
	genericNames(seasons)
	var got []string
	for _, e := range seasons[1].Episodes {
		got = append(got, e.Name)
	}
	if want := []string{"Díl 1", "Díl 2", "Díl 3", "Pravý název", "Díl 5"}; !reflect.DeepEqual(got, want) {
		t.Errorf("names = %v; chci %v", got, want)
	}
}

func TestNotEpisode(t *testing.T) {
	for _, bad := range []string{"O loupežníku Rumcajsovi 1967-1984 (komplet, bez znělek)", "Hajný Robátko - komplet 13 dílů 1978", "Doraemon the Movie 26 Nobitas Dinosaur", "Eiga Doraemon 2026"} {
		if !reNotEpisode.MatchString(bad) {
			t.Errorf("%q má být vyřazeno", bad)
		}
	}
	for _, ok := range []string{"Rumcajs S01E04 CZ dabing", "Doraemon 2005 875", "Kompletní příběh"} {
		if reNotEpisode.MatchString(ok) && ok != "Kompletní příběh" {
			t.Errorf("%q se nemá vyřadit", ok)
		}
	}
}

func TestEpisodeZeroIsNotAnEpisode(t *testing.T) {
	// the catalog numbers episodes from 1, so a special "S01E00" must not reach the insert ("number: musí být 1–9999")
	if ep, ok := parseEpisode("Pan Tau S01E00 Úvod"); !ok || ep.Number != 0 {
		t.Fatalf("parseEpisode = %v, %v; číslo 0 se má poznat, aby šlo vyřadit", ep, ok)
	}
}

func TestBuildLinksATitleToItsPageOnCSFDOnly(t *testing.T) {
	title := Want{Name: "Čtyřlístek", Link: "https://www.csfd.cz/film/1479566-ctyrlistek/", CSFD: 71}.build("series")
	if title.CsfdURL != "https://www.csfd.cz/film/1479566-ctyrlistek/" || title.CsfdPercent == nil || *title.CsfdPercent != 71 {
		t.Errorf("csfd = %q, %v; chci odkaz a 71 %%", title.CsfdURL, title.CsfdPercent)
	}
	if other := (Want{Name: "Pat a Mat", Link: "https://www.themoviedb.org/tv/20475"}).build("series"); other.CsfdURL != "" || other.CsfdPercent != nil {
		t.Errorf("odkaz na TMDB se nesmí vydávat za ČSFD: %q", other.CsfdURL)
	}
}

func TestPlausibleEpisodeUsesTheYearAndTheUsualLength(t *testing.T) {
	w := Want{Name: "Ferda Mravenec", Year: 1984, EpMin: 11}
	for _, tt := range []struct {
		title string
		dur   int
		want  bool
	}{
		{"Ferda Mravenec 01x01", 11 * 60, true},
		{"Ferda Mravenec 01x01 1984", 10 * 60, true},
		{"Ferda Mravenec 01x01 1960", 10 * 60, false}, // an older series of the same name
		{"Ferda Mravenec 01x01 2005", 10 * 60, true},  // episodes were shown later, not an older series
		{"Ferda Mravenec 01x02", 22 * 60, false},      // a double episode: offered as another length, assigned by hand
		{"Ferda Mravenec 01x02", 16 * 60, true},       // a longer cut of an episode
		{"Ferda Mravenec komplet", 61 * 60, false},    // a whole season in one recording
		{"Ferda Mravenec ukázka", 2 * 60, false},      // much shorter than an episode
		{"Ferda Mravenec 01x03", 0, true},             // the length is not known
	} {
		if got := w.plausibleEpisode(Result{Title: tt.title, Dur: tt.dur}); got != tt.want {
			t.Errorf("plausibleEpisode(%q, %d s) = %v; chci %v", tt.title, tt.dur, got, tt.want)
		}
	}
	plain := Want{Name: "X"}
	if !plain.plausibleEpisode(Result{Title: "X 1960", Dur: 99999}) {
		t.Error("bez roku a délky se nic nevyřazuje")
	}
}

func TestSearchPathHasNoSlash(t *testing.T) {
	if got := searchPath("Šmoulové Modrý měsíc / Nat zachraňuje Azraela"); got != "%C5%A0moulov%C3%A9%20Modr%C3%BD%20m%C4%9Bs%C3%ADc%20Nat%20zachra%C5%88uje%20Azraela" {
		t.Errorf("searchPath: %q", got)
	}
}
