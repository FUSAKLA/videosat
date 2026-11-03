package importer

import (
	"context"
	"errors"
	"net/http"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"katalog/internal/db"
	"katalog/internal/importer/prehraj"
	"katalog/internal/importer/titles"
	"katalog/internal/model"
	"katalog/internal/tasks"
)

func taskService(t *testing.T, sink *fakeSink) *Service {
	t.Helper()
	p, _ := newTestPipeline(t, sink)
	dir := t.TempDir()
	tm, err := tasks.New(filepath.Join(dir, "tasks.json"), nil)
	require.NoError(t, err)
	s := &Service{p: p, log: p.log, dir: dir, rescan: loadRescan(filepath.Join(dir, "rescan.json")), tasks: tm}
	s.linkCheck = func(_ context.Context, _ *http.Client, link string) (bool, string) {
		return strings.HasSuffix(link, "/gone"), "page does not exist (HTTP 404)"
	}
	s.registerTasks(TaskWorkers{})
	return s
}

func runTasks(t *testing.T, s *Service) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { s.tasks.Run(ctx); close(done) }()
	require.Eventually(t, func() bool { return s.tasks.Pending() == 0 }, 5*time.Second, 10*time.Millisecond)
	cancel()
	<-done
}

func TestSuccessfulLinkCheckDisappearsAndBrokenOneStaysWithTheReason(t *testing.T) {
	s := taskService(t, &fakeSink{catalog: []model.Title{
		{ID: 1, Type: model.TypeFilm, Name: "Fine", URL: ptr("https://example.org/ok")},
		{ID: 2, Type: model.TypeSeries, Name: "Series", Seasons: []model.Season{{Number: 1, Episodes: []model.Episode{
			{ID: 10, Number: 1, URL: "https://example.org/e1"}, {ID: 11, Number: 2, URL: "https://example.org/gone"}}}}},
	}})
	n, err := s.EnqueueTasks(context.Background(), []string{TaskLinks}, nil)
	require.NoError(t, err)
	assert.Equal(t, 2, n)
	again, _ := s.EnqueueTasks(context.Background(), []string{TaskLinks}, []int64{1})
	assert.Zero(t, again, "the same task is not queued twice")

	runTasks(t, s)
	list := s.Tasks()
	require.Len(t, list, 1, "the title with working links is gone from the queue")
	assert.Equal(t, TaskLinks+":2", list[0].ID)
	assert.Equal(t, "failed", list[0].Status)
	assert.Equal(t, int64(2), list[0].TitleID)
	assert.Equal(t, "Series", list[0].Label)
	assert.Contains(t, list[0].Detail, "https://example.org/gone")
	assert.Contains(t, list[0].Detail, "HTTP 404")

	// dismissing removes it; trying again queues it (and it fails again for the same reason)
	require.Equal(t, 1, s.RetryTasks([]string{TaskLinks + ":2"}))
	runTasks(t, s)
	require.Len(t, s.Tasks(), 1)
	assert.Equal(t, 1, s.DismissTasks([]string{TaskLinks + ":2"}))
	assert.Empty(t, s.Tasks())
}

func TestMetadataTaskNeedsATMDBKeyAndOnlyTheSelectedTitlesAreQueued(t *testing.T) {
	titles := []model.Title{{ID: 1, Type: model.TypeFilm, Name: "A"}, {ID: 2, Type: model.TypeFilm, Name: "B"}}
	s := taskService(t, &fakeSink{catalog: titles})
	n, err := s.EnqueueTasks(context.Background(), []string{TaskMetadata}, []int64{2})
	require.NoError(t, err)
	assert.Equal(t, 1, n)
	runTasks(t, s)
	list := s.Tasks()
	require.Len(t, list, 1)
	assert.Equal(t, TaskMetadata+":2", list[0].ID)
	assert.Equal(t, "failed", list[0].Status)
	assert.Equal(t, "no TMDB key is set", list[0].Detail, "a failure the owner can act on, not a silent success")
	assert.Equal(t, strconv.Itoa(2), strings.TrimPrefix(list[0].ID, TaskMetadata+":"))
}

// linkSink records the links that the task switches.
type linkSink struct {
	fakeSink
	titleURL map[int64]string
	runtime  map[int64]int
	epURL    map[int64]string
	dup      map[string]string // url -> the title that already has it
}

func newLinkSink(titles ...model.Title) *linkSink {
	return &linkSink{fakeSink: fakeSink{catalog: titles}, titleURL: map[int64]string{}, runtime: map[int64]int{}, epURL: map[int64]string{}, dup: map[string]string{}}
}

func (l *linkSink) Get(_ context.Context, id int64) (model.Title, error) {
	for _, t := range l.catalog {
		if t.ID == id {
			return t, nil
		}
	}
	return model.Title{}, assert.AnError
}

func (l *linkSink) SetTitleURL(_ context.Context, id int64, url string, runtime int) error {
	if name, ok := l.dup[url]; ok {
		return &db.DuplicateError{Existing: db.Existing{Name: name}}
	}
	l.titleURL[id], l.runtime[id] = url, runtime
	return nil
}

func (l *linkSink) SetEpisodeURL(_ context.Context, _, episodeID int64, url string) error {
	if name, ok := l.dup[url]; ok {
		return &db.DuplicateError{Existing: db.Existing{Name: name}}
	}
	l.epURL[episodeID] = url
	return nil
}

func foundFilm(url string, review ...string) *prehraj.Found {
	n := 84
	return &prehraj.Found{Title: titles.Title{URL: url, RuntimeMin: &n, Meta: &titles.Meta{Confidence: "single", Review: review}}}
}

func TestFindOnPrehrajSwitchesASureFilmAndLeavesTheRestForADecision(t *testing.T) {
	dafilms := ptr("https://dafilms.cz/film/1")
	sink := newLinkSink(
		model.Title{ID: 1, Type: model.TypeFilm, Name: "Sure", URL: dafilms},
		model.Title{ID: 2, Type: model.TypeFilm, Name: "Approximate", URL: dafilms},
		model.Title{ID: 3, Type: model.TypeFilm, Name: "Missing", URL: dafilms},
		model.Title{ID: 4, Type: model.TypeFilm, Name: "Already", URL: ptr("https://prehraj.to/x/aaaaaaaaaaaa")},
		model.Title{ID: 5, Type: model.TypeFilm, Name: "Clash", URL: dafilms},
		model.Title{ID: 6, Type: model.TypeFilm, Name: "Down", URL: dafilms},
	)
	sink.dup["https://prehraj.to/clash/cccccccccccc"] = "Other film"
	s := taskService(t, &sink.fakeSink)
	s.p.sink = sink
	s.findFilm = func(w prehraj.Want) (*prehraj.Found, error) {
		switch w.Name {
		case "Sure":
			return foundFilm("https://prehraj.to/sure/aaaaaaaaaaaa"), nil
		case "Approximate":
			return foundFilm("https://prehraj.to/approx/bbbbbbbbbbbb", "matched by an approximate name"), nil
		case "Clash":
			return foundFilm("https://prehraj.to/clash/cccccccccccc"), nil
		case "Down":
			return nil, errors.New("prehraj.to: HTTP 503")
		}
		return nil, errors.New(`film "Missing": nothing suitable found`)
	}
	n, err := s.EnqueueTasks(context.Background(), []string{TaskPrehraj}, nil)
	require.NoError(t, err)
	assert.Equal(t, 6, n)
	runTasks(t, s)

	assert.Equal(t, "https://prehraj.to/sure/aaaaaaaaaaaa", sink.titleURL[1], "a sure match is switched")
	assert.Equal(t, 84, sink.runtime[1], "and the length is taken over when the film had none")
	assert.NotContains(t, sink.titleURL, int64(2), "an unsure match is not switched")
	assert.NotContains(t, sink.titleURL, int64(4), "a film that is on prehraj.to already is not searched")

	byID := map[string]TaskView{}
	for _, v := range s.Tasks() {
		byID[v.ID] = v
	}
	require.Len(t, byID, 4, "the switched one and the one that needed nothing are gone")
	assert.Equal(t, "review", byID["prehraj:2"].Status)
	assert.Contains(t, byID["prehraj:2"].Detail, "approximate name")
	assert.Contains(t, byID["prehraj:2"].Detail, "https://prehraj.to/approx/bbbbbbbbbbbb", "the candidate is shown for a decision")
	assert.Equal(t, "review", byID["prehraj:3"].Status)
	assert.Equal(t, "not found on prehraj.to", byID["prehraj:3"].Detail)
	assert.Equal(t, "review", byID["prehraj:5"].Status)
	assert.Contains(t, byID["prehraj:5"].Detail, "Other film")
	assert.Equal(t, "failed", byID["prehraj:6"].Status, "a failure of the site is a failure, not a missing film")
}

func TestFindOnPrehrajSwitchesTheEpisodesThatPrehrajHasAndListsTheRest(t *testing.T) {
	series := model.Title{ID: 7, Type: model.TypeSeries, Name: "Series", Seasons: []model.Season{{Number: 1, Episodes: []model.Episode{
		{ID: 70, Number: 1, URL: "https://dafilms.cz/e/1"}, {ID: 71, Number: 2, URL: "https://dafilms.cz/e/2"},
		{ID: 72, Number: 3, URL: "https://prehraj.to/e/cccccccccccc"}}}}}
	sink := newLinkSink(series)
	s := taskService(t, &sink.fakeSink)
	s.p.sink = sink
	s.findSeries = func(prehraj.Want) (*prehraj.Found, error) {
		return &prehraj.Found{Title: titles.Title{Meta: &titles.Meta{Confidence: "high"}, Seasons: []titles.Season{{Number: 1, Episodes: []titles.Episode{
			{Number: 1, URL: "https://prehraj.to/e/aaaaaaaaaaaa"}}}}}}, nil // episode 2 is not there
	}
	n, _ := s.EnqueueTasks(context.Background(), []string{TaskPrehraj}, nil)
	require.Equal(t, 1, n)
	runTasks(t, s)

	assert.Equal(t, map[int64]string{70: "https://prehraj.to/e/aaaaaaaaaaaa"}, sink.epURL, "only the episode that prehraj.to has")
	list := s.Tasks()
	require.Len(t, list, 1)
	assert.Equal(t, "review", list[0].Status)
	assert.Equal(t, "not on prehraj.to, still on DAFilms: 1x02", list[0].Detail)

	// an unsure series match switches nothing
	s.findSeries = func(prehraj.Want) (*prehraj.Found, error) {
		return &prehraj.Found{Title: titles.Title{Meta: &titles.Meta{Confidence: "low"}}}, nil
	}
	sink.epURL = map[int64]string{}
	require.Equal(t, 1, s.RetryTasks([]string{"prehraj:7"}))
	runTasks(t, s)
	assert.Empty(t, sink.epURL)
	assert.Contains(t, s.Tasks()[0].Detail, "unsure match, nothing was switched")
}

type legacyWanted struct{ rows []db.WantedRow }

func (l *legacyWanted) ListWanted(context.Context) ([]db.WantedRow, error) {
	return append([]db.WantedRow(nil), l.rows...), nil // a copy, as the database gives
}
func (l *legacyWanted) SaveWanted(context.Context, string, db.WantedRow) error { return nil }
func (l *legacyWanted) DeleteWanted(_ context.Context, key string) error {
	for i, r := range l.rows {
		if r.Key == key {
			l.rows = append(l.rows[:i], l.rows[i+1:]...)
			break
		}
	}
	return nil
}

func TestImportsAreTasksAndOnlyFailedOnesStay(t *testing.T) {
	s := taskService(t, &fakeSink{})
	outcomes := map[string]Outcome{
		"film:done":      {Status: statusDone, TitleID: 1},
		"film:duplicate": {Status: statusDuplicate},
		"film:missing":   {Status: statusNotFound, Detail: `film "Missing": nothing suitable found`},
		"film:broken":    {Status: statusError, Detail: "disk full"},
		"film:unsure":    {Status: statusDone, Notes: []string{"the recording was matched by an approximate name"}},
	}
	var fresh []bool
	s.runImport = func(_ context.Context, w Wanted, f bool) (Outcome, bool) {
		fresh = append(fresh, f)
		return outcomes[w.Key()], true
	}
	for _, n := range []string{"Done", "Duplicate", "Missing", "Broken", "Unsure"} {
		_, queued, err := s.EnqueueImport(film(n))
		require.NoError(t, err)
		require.True(t, queued)
	}
	_, queued, _ := s.EnqueueImport(film("Done"))
	assert.False(t, queued, "the same title is not queued twice")
	_, _, err := s.EnqueueImport(Wanted{Want: prehraj.Want{Name: "X", Kind: "video"}})
	assert.Error(t, err, "an invalid description is refused")

	runTasks(t, s)
	byKey := map[string]ImportView{}
	for _, v := range s.ImportViews() {
		byKey[v.Key] = v
	}
	require.Len(t, byKey, 3, "what was imported is gone, it is in the catalog")
	assert.Equal(t, tasks.Failed, byKey["film:missing"].Status)
	assert.Contains(t, byKey["film:missing"].Detail, "nothing suitable found")
	assert.Equal(t, tasks.Failed, byKey["film:broken"].Status)
	assert.Equal(t, "disk full", byKey["film:broken"].Detail)
	assert.Equal(t, tasks.Review, byKey["film:unsure"].Status, "imported, but it needs a look")
	assert.Contains(t, byKey["film:unsure"].Detail, "approximate name")
	assert.NotContains(t, fresh, true, "the first attempt uses the cache of the search pages")

	// a second attempt searches again without the cache; the description can be edited first
	w, ok := s.WantedOf("film:missing")
	require.True(t, ok)
	w.Name = "Missing Film"
	w.Year = 2001
	saved, err := s.ReplaceImport("film:missing", w)
	require.NoError(t, err)
	assert.Equal(t, "film:missing-film", saved.Key())
	_, still := s.WantedOf("film:missing")
	assert.False(t, still, "the old key is gone")
	outcomes["film:missing-film"] = Outcome{Status: statusDone}
	runTasks(t, s)
	_, still = s.WantedOf("film:missing-film")
	assert.False(t, still, "it was imported this time")

	require.Equal(t, 1, s.RetryTasks([]string{"import:film:broken"}))
	fresh = nil
	runTasks(t, s)
	assert.Equal(t, []bool{true}, fresh, "the second attempt of a failed title searches without the cache")

	text, err := s.ExportYAML()
	require.NoError(t, err)
	assert.Contains(t, text, "name: Broken")
	assert.NotContains(t, text, "Done")
}

func TestImportYAMLQueuesEverythingOrNothing(t *testing.T) {
	s := taskService(t, &fakeSink{})
	s.runImport = func(context.Context, Wanted, bool) (Outcome, bool) {
		return Outcome{Status: statusNotFound, Detail: "x"}, true
	}
	n, err := s.ImportYAML("- {name: Totoro, kind: film, year: 1988}\n- {name: Shaun, kind: series}\n")
	require.NoError(t, err)
	assert.Equal(t, 2, n)
	_, err = s.ImportYAML("- {name: Fine, kind: film}\n- {name: Bad, kind: nonsense}\n")
	assert.Error(t, err)
	assert.Len(t, s.ImportViews(), 2, "an invalid list queues nothing")
}

func TestTheOldWantedListIsTurnedIntoTasksOnce(t *testing.T) {
	sink := &fakeSink{catalog: []model.Title{{ID: 7, Type: model.TypeFilm, Name: "Already"}}}
	s := taskService(t, sink)
	legacy := &legacyWanted{rows: []db.WantedRow{
		{Key: "film:already", Spec: `{"name":"Already","kind":"film"}`},
		{Key: "film:new", Spec: `{"name":"New","kind":"film","year":2020}`},
		{Key: "film:broken", Spec: `not json`},
	}}
	s.legacy = legacy
	s.migrateWanted(context.Background())

	views := s.ImportViews()
	require.Len(t, views, 1, "what the catalog has already is not queued")
	assert.Equal(t, "film:new", views[0].Key)
	assert.Equal(t, 2020, views[0].Year)
	assert.Empty(t, legacy.rows, "the old list is gone")
	s.migrateWanted(context.Background())
	assert.Len(t, s.ImportViews(), 1, "nothing happens a second time")
}
