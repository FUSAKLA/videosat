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
		{"Čarodějné pohádky", "(carodejne_pohadky)_drak_(animovany)-07 DVBT_CZ-(romin)", ""},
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
	got := rank(rs, true)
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

	body, err := c.Get(srv.URL)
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
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte("ok")) }))
	defer srv.Close()
	clock := time.Unix(0, 0)
	c := NewClient(0, "")
	c.jitter = false
	c.now = func() time.Time { return clock }
	c.sleep = func(d time.Duration) { clock = clock.Add(d) }
	var sentAt []time.Time
	for i := 0; i < 20; i++ {
		if _, err := c.Get(fmt.Sprintf("%s/%d", srv.URL, i)); err != nil {
			t.Fatal(err)
		}
		sentAt = append(sentAt, c.last)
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
	if _, err := c.Get(srv.URL); err != nil {
		t.Fatal(err)
	}
	if c.Limit != defaultLimit {
		t.Errorf("limit = %d, want %d", c.Limit, defaultLimit)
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
	if anyNumbered(pool) {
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
