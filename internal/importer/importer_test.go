package importer

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"videosat/internal/db"
	"videosat/internal/importer/firecrawl"
	"videosat/internal/importer/prehraj"
	"videosat/internal/importer/titles"
	"videosat/internal/importer/tmdb"
	"videosat/internal/model"
)

func film(name string) Wanted { return Wanted{Want: prehraj.Want{Name: name, Kind: "film"}} }

func TestParseWanted(t *testing.T) {
	tests := []struct {
		name    string
		content string
		wantErr bool
	}{
		{"valid film and series", `[{"name":"Totoro","kind":"film"},{"name":"Shaun","kind":"series","source":"prehraj"}]`, false},
		{"yaml list", "- name: Totoro\n  kind: film\n- {name: Shaun, kind: series, tags: [a, b]}\n", false},
		{"entry without a name", `[{"kind":"film"}]`, true},
		{"unknown kind", `[{"name":"X","kind":"video"}]`, true},
		{"unknown source", `[{"name":"X","kind":"film","source":"netflix"}]`, true},
		{"the same title twice", `[{"name":"X","kind":"film"},{"name":"x","kind":"film"}]`, true},
		{"not a list", `{"name":"X"}`, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := parseWanted([]byte(tt.content))
			assert.Equal(t, tt.wantErr, err != nil, "err = %v", err)
		})
	}
}

func TestParseWantedYAMLFields(t *testing.T) {
	list, err := parseWanted([]byte("- {name: Kiki, kind: film, aka: [Kiki's Delivery Service], year: 1989, dub: true, min_min: 60, exclude: [short], source: prehraj}\n"))
	require.NoError(t, err)
	w := list[0]
	assert.Equal(t, "Kiki", w.Name)
	assert.Equal(t, 1989, w.Year)
	assert.True(t, w.Dub)
	assert.Equal(t, 60, w.MinMin)
	assert.Equal(t, "prehraj", w.Source)
	assert.Equal(t, []string{"Kiki's Delivery Service"}, w.Aka)
	assert.Equal(t, []string{"short"}, w.Exclude)
}

// fakeSink records what the pipeline asks the catalog for.
type fakeSink struct {
	catalog   []model.Title
	created   []titles.Title
	filled    []int64
	createErr error
	fillErr   error
}

func (f *fakeSink) Catalog(context.Context) ([]model.Title, error) { return f.catalog, nil }
func (f *fakeSink) Get(_ context.Context, id int64) (model.Title, error) {
	for _, t := range f.catalog {
		if t.ID == id {
			return t, nil
		}
	}
	return model.Title{}, db.ErrNotFound
}
func (f *fakeSink) Create(_ context.Context, t titles.Title, _ *Images) (int64, error) {
	if f.createErr != nil {
		return 0, f.createErr
	}
	f.created = append(f.created, t)
	return 7, nil
}
func (f *fakeSink) Fill(_ context.Context, have model.Title, _ titles.Title, _ *Images) ([]string, error) {
	f.filled = append(f.filled, have.ID)
	return []string{"poster"}, f.fillErr
}

func newTestPipeline(t *testing.T, sink Sink) (*Pipeline, struct{}) {
	t.Helper()
	dir := t.TempDir()
	p := NewPipeline(Config{Dir: dir}, sink, NewLog(10, nil))
	p.sz = nil // no network in tests
	return p, struct{}{}
}

// runJob drives the import stage with one found title, as if the search had just handed it over, and returns the outcome.
func runJob(p *Pipeline, j job) Outcome {
	ch := p.watch(j.w.Key())
	p.waitMu.Lock()
	p.inflight[j.w.Key()] = true
	p.waitMu.Unlock()
	p.pending.Add(1)
	p.importJob(j)
	return <-ch
}

func TestImportJobSetsTheStateFromTheCatalogAnswer(t *testing.T) {
	tests := []struct {
		name       string
		createErr  error
		wantStatus string
	}{
		{"created", nil, statusDone},
		{"duplicate link of an unknown title", ErrDuplicate, statusError},
		{"duplicate link of a title in the catalog", &DuplicateError{ID: 5, Name: "Other name"}, statusDone},
		{"store error", errors.New("disk full"), statusError},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p, _ := newTestPipeline(t, &fakeSink{createErr: tt.createErr, catalog: []model.Title{{ID: 5, Type: model.TypeFilm, Name: "Other name"}}})
			got := runJob(p, job{w: film("Film"), source: sourcePrehraj, title: titles.Title{Type: "film", Name: "Film", URL: "https://prehraj.to/x/1"}})
			assert.Equal(t, tt.wantStatus, got.Status, got.Detail)
			assert.FileExists(t, filepath.Join(p.cfg.Dir, "titles", "film.json"), "the title is saved on disk before it is stored")
		})
	}
}

func TestImportJobCompletesATitleThatIsAlreadyInTheCatalog(t *testing.T) {
	sink := &fakeSink{catalog: []model.Title{{ID: 7, Type: model.TypeFilm, Name: "Film"}}}
	p, _ := newTestPipeline(t, sink)
	p.catalog.Refresh(context.Background())
	got := runJob(p, job{w: film("Film"), source: sourcePrehraj, title: titles.Title{Type: "film", Name: "Film"}})
	assert.Equal(t, statusDone, got.Status)
	assert.Equal(t, int64(7), got.TitleID)
	assert.Equal(t, []int64{7}, sink.filled, "an existing title is completed, not created again")
	assert.Empty(t, sink.created)
}

func TestEnqueueIgnoresAnEntryThatIsBeingWorkedOn(t *testing.T) {
	p, _ := newTestPipeline(t, &fakeSink{})
	w := Wanted{Want: prehraj.Want{Name: "Film", Kind: "film"}, Source: sourcePrehraj}
	assert.True(t, p.enqueue(w, false), "a new entry is queued")
	assert.False(t, p.enqueue(w, true), "an entry in the stages must not be queued twice")
	p.finish(w, Outcome{Status: statusDone})
	p.finish(w, Outcome{Status: statusError}) // a second end does nothing
	assert.True(t, p.enqueue(w, true), "a finished entry can be processed again")
}

func TestSameTitle(t *testing.T) {
	year := func(n int) *int { return &n }
	tests := []struct {
		name string
		w    Wanted
		t    titles.Title
		want bool
	}{
		{"same film", Wanted{Want: prehraj.Want{Kind: "film", Year: 2020, MinMin: 60}}, titles.Title{Type: "film", Year: year(2020), RuntimeMin: year(90)}, true},
		{"a 6 minute short is not a feature film", Wanted{Want: prehraj.Want{Kind: "film", MinMin: 60}}, titles.Title{Type: "film", RuntimeMin: year(6)}, false},
		{"a different year", Wanted{Want: prehraj.Want{Kind: "film", Year: 1989}}, titles.Title{Type: "film", Year: year(2020)}, false},
		{"a series is not a film", Wanted{Want: prehraj.Want{Kind: "film"}}, titles.Title{Type: "series"}, false},
		{"unknown year and length are not a reason to refuse", Wanted{Want: prehraj.Want{Kind: "film", Year: 1989, MinMin: 60}}, titles.Title{Type: "film"}, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) { assert.Equal(t, tt.want, sameTitle(tt.w, tt.t)) })
	}
}

func TestCoverageListsWhatIsMissing(t *testing.T) {
	file := "a.jpg"
	title := model.Title{ID: 1, Type: model.TypeSeries, Name: "S", PosterFile: &file, Seasons: []model.Season{{Episodes: []model.Episode{
		{Number: 1, PosterFile: &file}, {Number: 2}}}}}
	assert.Equal(t, []string{"preview", "plakáty dílů (1/2)", "preview dílů (0/2)"}, coverageOf(title).Missing)
}

// directorSink remembers what Fill was given.
type directorSink struct {
	fakeSink
	found map[int64]titles.Title
}

func (d *directorSink) Fill(_ context.Context, have model.Title, found titles.Title, _ *Images) ([]string, error) {
	if d.found == nil {
		d.found = map[int64]titles.Title{}
	}
	d.found[have.ID] = found
	return []string{"director"}, nil
}

func TestLookUpAllFillsOnlyTheSureDirectorsOfTitlesWithoutOne(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/search/movie" && strings.Contains(r.URL.Query().Get("query"), "moře"):
			_, _ = w.Write([]byte(`{"results":[{"id":1,"title":"Píseň moře","release_date":"2014-12-10"}]}`))
		case r.URL.Path == "/movie/1/credits":
			_, _ = w.Write([]byte(`{"crew":[{"name":"Tomm Moore","job":"Director"}]}`))
		default:
			_, _ = w.Write([]byte(`{"results":[]}`))
		}
	}))
	defer srv.Close()
	sink := &directorSink{fakeSink: fakeSink{catalog: []model.Title{
		{ID: 1, Type: model.TypeFilm, Name: "Píseň moře"},
		{ID: 2, Type: model.TypeFilm, Name: "Má režiséra", Director: ptr("Někdo")},
		{ID: 3, Type: model.TypeFilm, Name: "Neznámý film"},
	}}}
	p, _ := newTestPipeline(t, sink)
	client := tmdb.New("key")
	client.Base, client.Pause = srv.URL, 0
	p.tmdb.Store(client)
	s := &Service{p: p, log: p.log}

	s.lookUpAll(context.Background())

	require.Len(t, sink.found, 1, "only the title without a director that TMDB knows")
	assert.Equal(t, "Tomm Moore", sink.found[1].Director)
	require.NotNil(t, sink.found[1].Year)
	assert.Equal(t, 2014, *sink.found[1].Year)
}

func ptr[T any](v T) *T { return &v }

func TestRescanReportsBrokenLinksAndKeepsTheResultsOfOtherTitles(t *testing.T) {
	sink := &fakeSink{catalog: []model.Title{
		{ID: 1, Type: model.TypeFilm, Name: "Film", URL: ptr("https://example.org/ok")},
		{ID: 2, Type: model.TypeSeries, Name: "Seriál", Seasons: []model.Season{{Number: 1, Episodes: []model.Episode{
			{ID: 10, Number: 1, URL: "https://example.org/e1"}, {ID: 11, Number: 2, URL: "https://example.org/gone"}}}}},
	}}
	p, _ := newTestPipeline(t, sink)
	dir := t.TempDir()
	s := &Service{p: p, log: p.log, dir: dir, rescan: loadRescan(filepath.Join(dir, "rescan.json"))}
	s.linkCheck = func(_ context.Context, _ *http.Client, link string) (bool, string) {
		return strings.HasSuffix(link, "/gone"), "stránka neexistuje (HTTP 404)"
	}
	s.runRescan(context.Background(), RescanOptions{Links: true})
	st := s.RescanStatus()
	require.Len(t, st.Broken, 1)
	assert.Equal(t, BrokenLink{TitleID: 2, Title: "Seriál", Where: "1. řada, díl 2", URL: "https://example.org/gone", Reason: "stránka neexistuje (HTTP 404)"}, st.Broken[0])
	assert.Equal(t, 3, st.Total)
	assert.False(t, st.Finished.IsZero())

	// the result survives a restart, and a rescan of another title keeps it
	s2 := &Service{p: p, log: p.log, dir: dir, rescan: loadRescan(filepath.Join(dir, "rescan.json"))}
	s2.linkCheck = func(context.Context, *http.Client, string) (bool, string) { return false, "" }
	require.Len(t, s2.RescanStatus().Broken, 1)
	s2.runRescan(context.Background(), RescanOptions{TitleIDs: []int64{1}, Links: true})
	require.Len(t, s2.RescanStatus().Broken, 1, "title 2 was not rescanned")
	s2.runRescan(context.Background(), RescanOptions{TitleIDs: []int64{2}, Links: true})
	assert.Empty(t, s2.RescanStatus().Broken, "the link works again")
}

func TestLogFilter(t *testing.T) {
	l := NewLog(10, nil)
	l.Debugf("request budget")
	l.Infof("Pan Tau: searching")
	l.Warnf("Pan Tau: HTTP 500")
	l.Errorf("Mia a Migu: nothing found")
	assert.Len(t, Filter(l.Lines(), "", "", time.Time{}, 0), 4)
	assert.Len(t, Filter(l.Lines(), LevelWarn, "", time.Time{}, 0), 2)
	got := Filter(l.Lines(), LevelInfo, "pan tau", time.Time{}, 0)
	assert.Len(t, got, 2)
	assert.Equal(t, "Pan Tau: HTTP 500", got[1].Text)
	assert.Len(t, Filter(l.Lines(), "", "", time.Time{}, 1), 1)
	assert.Empty(t, Filter(l.Lines(), "", "", time.Now().Add(time.Hour), 0))
}

func TestLogFileHoldsTheHistorySinceStart(t *testing.T) {
	path := filepath.Join(t.TempDir(), "import.log")
	l, err := OpenLog(path, 2, nil)
	require.NoError(t, err)
	l.Infof("one")
	l.Warnf("two")
	l.Errorf("three")
	assert.Len(t, l.Lines(), 2) // the progress page keeps only the last two
	assert.Len(t, l.Search("", "", time.Time{}, 0), 3)
	assert.Len(t, l.Search(LevelWarn, "", time.Time{}, 0), 2)

	l2, err := OpenLog(path, 2, nil) // a restart starts with an empty log
	require.NoError(t, err)
	assert.Empty(t, l2.Search("", "", time.Time{}, 0))
}

func TestApplyTMDBShow(t *testing.T) {
	ep := func(n int, name string) titles.Episode { return titles.Episode{Number: n, Name: name, URL: "u"} }
	j := job{
		title: titles.Title{Type: model.TypeSeries, Seasons: []titles.Season{
			{Number: 1, Episodes: []titles.Episode{ep(1, "Díl 1"), ep(2, "Pravý název"), ep(30, "Díl 30")}},
			{Number: 20, Episodes: []titles.Episode{ep(57, "Díl 57")}},
		}, Meta: &titles.Meta{FilmIDs: []int{10, 11, 12, 13}}},
		recs: []prehraj.Result{{ID: 10}, {ID: 11}, {ID: 12}, {ID: 13}},
	}
	notes := applyShow(&j, "TMDB", map[int]int{1: 26, 2: 26}, map[int]map[int]string{1: {1: "Kartonová zima", 2: "Jiný název", 30: "Nikdy"}})
	require.Len(t, j.title.Seasons, 1, "season 20 is not on TMDB")
	eps := j.title.Seasons[0].Episodes
	assert.Equal(t, "Kartonová zima", eps[0].Name, "the made-up name is replaced")
	assert.Equal(t, "Pravý název", eps[1].Name, "a real name stays")
	assert.Equal(t, []int{10, 11, 12}, j.title.Meta.FilmIDs, "the film ids follow the episodes")
	assert.Equal(t, []int{10, 11, 12}, []int{j.recs[0].ID, j.recs[1].ID, j.recs[2].ID})
	assert.Len(t, j.recs, 3)
	assert.Len(t, notes, 2, "the left out season and the episode above the count")
}

func TestApplyTMDBShowKeepsABigSeasonTMDBDoesNotKnow(t *testing.T) {
	var eps []titles.Episode
	for i := 1; i <= 10; i++ {
		eps = append(eps, titles.Episode{Number: i, Name: "x", URL: "u"})
	}
	j := job{title: titles.Title{Type: model.TypeSeries, Seasons: []titles.Season{{Number: 1, Episodes: eps[:5]}, {Number: 2, Episodes: eps}}}}
	applyShow(&j, "TMDB", map[int]int{1: 40}, nil) // TMDB keeps the whole series in one season
	assert.Len(t, j.title.Seasons, 2)
}

func TestRenumberAbsolute(t *testing.T) {
	mk := func(nums ...int) *titles.Title {
		var eps []titles.Episode
		for _, n := range nums {
			eps = append(eps, titles.Episode{Number: n, Name: "x", URL: "u"})
		}
		return &titles.Title{Seasons: []titles.Season{{Number: 1, Episodes: eps}}}
	}
	tt := mk(1, 13, 14, 26, 34, 39)
	require.True(t, renumberAbsolute(tt, map[int]int{1: 13, 2: 13, 3: 13}))
	require.Len(t, tt.Seasons, 3)
	assert.Equal(t, 1, tt.Seasons[1].Episodes[0].Number, "14 is the first of season 2")
	assert.Equal(t, 13, tt.Seasons[1].Episodes[1].Number)
	assert.Equal(t, 8, tt.Seasons[2].Episodes[0].Number, "34 is the 8th of season 3")
	assert.False(t, renumberAbsolute(mk(1, 2, 70), map[int]int{1: 32, 2: 77}), "the total is far above the highest number")
	assert.False(t, renumberAbsolute(mk(1, 2, 3), map[int]int{1: 13, 2: 13}), "nothing above the first season")
	assert.False(t, renumberAbsolute(mk(1, 40), map[int]int{1: 40}), "one season only")
}

func TestWebSearchSuggestsPagesOnPrehrajWhenTheSiteFoundNothing(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"success":true,"data":{"web":[{"url":"https://prehrajto.cz/dasenka-e01/1","title":"E01"},{"url":"https://example.org/x","title":"other"},{"url":"https://prehrajto.cz/hledej/d","title":"search"}]}}`))
	}))
	defer srv.Close()
	p, _ := newTestPipeline(t, &fakeSink{})
	w := Wanted{Want: prehraj.Want{Name: "Dášeňka", Kind: "series"}}
	assert.Empty(t, p.suggest(w), "without a key there is no web search")
	p.fc.Store(&firecrawl.Client{Key: "k", Base: srv.URL, HTTP: srv.Client()})
	assert.Equal(t, "; web search: https://prehrajto.cz/dasenka-e01/1", p.suggest(w), "only the pages on prehraj.to, not its search pages")
}

func TestWebSearchKeepsTheLimitOfFirecrawlAndBacksOffAfterARefusal(t *testing.T) {
	calls, refuse := 0, false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		if refuse {
			w.Header().Set("Retry-After", "45")
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}
		_, _ = w.Write([]byte(`{"success":true,"data":{"web":[{"url":"https://prehraj.to/a/aaaaaaaaaaaa"}]}}`))
	}))
	defer srv.Close()
	p, _ := newTestPipeline(t, &fakeSink{})
	p.ctx = context.Background()
	p.fc.Store(&firecrawl.Client{Key: "k", Base: srv.URL, HTTP: srv.Client()})
	for i := 0; i < webPerMinute; i++ {
		require.Len(t, p.webPages("krtek"), 1)
	}
	p.fcMu.Lock()
	for i := range p.fcSent { // the slots are taken a while ago: the next one is far away
		p.fcSent[i] = time.Now().Add(-10 * time.Second)
	}
	p.fcMu.Unlock()
	assert.Empty(t, p.webPages("krtek"), "no slot near: not waited for, the search goes to prehraj.to")
	assert.Equal(t, webPerMinute, calls, "the limit of Firecrawl is kept up front")

	p.fcMu.Lock()
	p.fcSent = nil
	p.fcMu.Unlock()
	refuse = true
	assert.Empty(t, p.webPages("krtek"))
	assert.Empty(t, p.webPages("krtek"), "after a refusal the web search waits")
	assert.Equal(t, webPerMinute+1, calls, "not asked again while paused")
	assert.GreaterOrEqual(t, p.fcPaused.Load(), time.Now().Add(40*time.Second).Unix(), "the Retry-After of Firecrawl is kept")
}

func TestDebugLinesDoNotPushTheOthersOut(t *testing.T) {
	l := NewLog(3, nil)
	l.Infof("one")
	for i := 0; i < 50; i++ {
		l.Debugf("request %d", i)
	}
	l.Warnf("two")
	lines := l.Lines()
	var levels []string
	for _, x := range lines {
		if x.Level != LevelDebug {
			levels = append(levels, x.Text)
		}
	}
	assert.Equal(t, []string{"one", "two"}, levels, "the info and the warning stay")
	assert.Len(t, lines, 2+debugKeep*3, "the debug lines are kept apart, the newest of them")
	assert.Equal(t, "two", lines[len(lines)-1].Text, "in the order of time")
}

func TestLogSinceUsesMemoryWhileItHoldsThePeriod(t *testing.T) {
	dir := t.TempDir()
	l, err := OpenLog(filepath.Join(dir, "import.log"), 2, nil)
	require.NoError(t, err)
	l.Infof("old")
	time.Sleep(5 * time.Millisecond)
	cut := time.Now()
	l.Infof("one")
	l.Infof("two")
	l.Infof("three") // memory keeps two: "old" and "one" are only in the file
	texts := func(lines []LogLine) (out []string) {
		for _, x := range lines {
			out = append(out, x.Text)
		}
		return out
	}
	mem := l.Lines()
	assert.Equal(t, []string{"two", "three"}, texts(l.Since(LevelInfo, "", mem[0].At, 0)), "memory holds the period")
	assert.Equal(t, []string{"one", "two", "three"}, texts(l.Since(LevelInfo, "", cut, 0)), "memory does not hold the period: the file")
	assert.Equal(t, []string{"old", "one", "two", "three"}, texts(l.Since(LevelInfo, "", time.Time{}, 0)))
}

func TestTitlesWaitingForTheSearchSayWhereTheyAreInTheLine(t *testing.T) {
	p, _ := newTestPipeline(t, &fakeSink{})
	notes := map[string]string{}
	var mu sync.Mutex
	p.OnProgress = func(w Wanted, status, detail string, _, _ int) {
		mu.Lock()
		notes[w.Name] = status + ": " + detail
		mu.Unlock()
	}
	var ws []Wanted
	for _, n := range []string{"A", "B", "C"} {
		w := Wanted{Want: prehraj.Want{Name: n, Kind: "series"}, Source: sourcePrehraj}
		ws = append(ws, w)
		p.enqueue(w, false)
	}
	assert.Equal(t, "queued: next for the search on prehraj.to", notes["A"])
	assert.Equal(t, "queued: waits for the search on prehraj.to, 1 before it", notes["B"])
	assert.Equal(t, "queued: waits for the search on prehraj.to, 2 before it", notes["C"])

	p.phTaken(ws[0]) // A is being searched: the others move up, but the searched one is still before them
	assert.Equal(t, "queued: waits for the search on prehraj.to, 1 before it", notes["B"])
	assert.Equal(t, "queued: waits for the search on prehraj.to, 2 before it", notes["C"])
	p.phTaken(ws[1]) // B is taken: now it is C that has the one being searched before it
	assert.Equal(t, "queued: waits for the search on prehraj.to, 1 before it", notes["C"])
	p.phIdle()
	assert.Equal(t, "queued: next for the search on prehraj.to", notes["C"])
}
