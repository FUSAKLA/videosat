package importer

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"videosat/internal/db"
	"videosat/internal/importer/prehraj"
	"videosat/internal/model"
	"videosat/internal/tasks"
)

func taskService(t *testing.T, sink *fakeSink) *Service {
	t.Helper()
	p, _ := newTestPipeline(t, sink)
	dir := t.TempDir()
	tm, err := tasks.New(filepath.Join(dir, "tasks.json"), nil)
	require.NoError(t, err)
	s := &Service{p: p, log: p.log, dir: dir, rescan: loadRescan(filepath.Join(dir, "rescan.json")), tasks: tm,
		accepted: loadAccepted(filepath.Join(dir, "accepted.json"))}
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
	assert.Equal(t, "review", list[0].Status, "a dead link is a thing to look at, not a failed task")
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

func TestUpdateWithoutAMetadataSourceSaysSoAndOnlyTheSelectedTitlesAreQueued(t *testing.T) {
	titles := []model.Title{{ID: 1, Type: model.TypeFilm, Name: "A"}, {ID: 2, Type: model.TypeFilm, Name: "B"}}
	s := taskService(t, &fakeSink{catalog: titles})
	n, err := s.EnqueueTasks(context.Background(), []string{TaskMetadata, TaskImages}, []int64{2}) // the old names are one update
	require.NoError(t, err)
	assert.Equal(t, 1, n)
	runTasks(t, s)
	list := s.Tasks()
	require.Len(t, list, 1)
	assert.Equal(t, TaskUpdate+":2", list[0].ID)
	assert.Equal(t, "review", list[0].Status)
	assert.Contains(t, list[0].Detail, "není nastavený klíč TMDB", "something the owner can act on, not a silent success")
	assert.Equal(t, strconv.Itoa(2), strings.TrimPrefix(list[0].ID, TaskUpdate+":"))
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
	var mu sync.Mutex // the imports run several at a time
	s.runImport = func(_ context.Context, w Wanted, f bool) (Outcome, bool) {
		mu.Lock()
		defer mu.Unlock()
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

func TestAnImportThatIsInTheCatalogHasTheIdOfItsTitle(t *testing.T) {
	s := taskService(t, &fakeSink{catalog: []model.Title{{ID: 7, Type: model.TypeFilm, Name: "Unsure", CsfdURL: ptr("https://www.csfd.cz/film/1-x/"), TmdbID: iptr(603), Tags: []string{"klasika"}, Collections: []string{"Matrix"}}}})
	s.p.catalog.Refresh(context.Background())
	s.runImport = func(_ context.Context, w Wanted, _ bool) (Outcome, bool) {
		return Outcome{Status: statusDone, Notes: []string{"check this"}}, true // a review: the task stays in the queue
	}
	for _, n := range []string{"Unsure", "Other"} {
		_, _, err := s.EnqueueImport(film(n))
		require.NoError(t, err)
	}
	runTasks(t, s)
	got := map[string]int64{}
	for _, v := range s.Tasks() {
		got[v.Label] = v.TitleID
	}
	assert.Equal(t, int64(7), got["Unsure"], "the row links to the title that is in the catalog")
	assert.Zero(t, got["Other"], "a title that is not there has nothing to link to")
	for _, v := range s.Tasks() {
		assert.Equal(t, "https://prehraj.to/hledej/"+v.Label, v.SearchURL, "the search on prehraj.to with the name")
		if v.Label == "Unsure" {
			assert.Equal(t, "https://www.csfd.cz/film/1-x/", v.CsfdURL)
			assert.Equal(t, "https://www.themoviedb.org/movie/603", v.TmdbURL)
			assert.Equal(t, []string{"klasika"}, v.Tags, "the tags and the collections of the title")
			assert.Equal(t, []string{"Matrix"}, v.Collections)
		} else {
			assert.Empty(t, v.CsfdURL)
		}
	}
}

func iptr(n int) *int { return &n }

func TestRunsOfTheImagesHaveTheirOwnDirectory(t *testing.T) {
	s := &Service{dir: t.TempDir()}
	a, cleanA, err := s.workDir()
	require.NoError(t, err)
	b, cleanB, err := s.workDir()
	require.NoError(t, err)
	assert.NotEqual(t, a, b)
	cleanA() // the end of one run
	_, err = os.Stat(b)
	assert.NoError(t, err, "does not take the directory of the run that is still going")
	cleanB()
	_, err = os.Stat(b)
	assert.True(t, os.IsNotExist(err))
}

func TestLockStopsTheImportAndTheReimportButNotTheOtherUpdates(t *testing.T) {
	sink := &fakeSink{catalog: []model.Title{
		{ID: 1, Type: model.TypeFilm, Name: "Free", URL: ptr("https://example.org/a")},
		{ID: 2, Type: model.TypeFilm, Name: "Locked", URL: ptr("https://example.org/b"), Locked: true},
	}}
	s := taskService(t, sink)
	n, err := s.EnqueueTasks(context.Background(), []string{TaskLinks, TaskUpdate}, nil)
	require.NoError(t, err)
	assert.Equal(t, 4, n, "the check of the links and the update go on for a locked title")
	n, err = s.EnqueueTasks(context.Background(), []string{TaskReimport}, []int64{1, 2})
	require.NoError(t, err)
	assert.Equal(t, 1, n, "the reimport leaves the locked title alone")

	// the import of a locked title is not searched at all and leaves the queue
	s.p.catalog.Refresh(context.Background())
	called := false
	s.runImport = func(context.Context, Wanted, bool) (Outcome, bool) {
		called = true
		return Outcome{Status: statusDone}, true
	}
	payload, err := json.Marshal(film("Locked"))
	require.NoError(t, err)
	res := s.importHandler(context.Background(), tasks.Task{Payload: payload})
	assert.NoError(t, res.Err)
	assert.Empty(t, res.Review)
	assert.False(t, called, "a locked title is neither searched nor imported")
	payload, _ = json.Marshal(film("Free"))
	s.importHandler(context.Background(), tasks.Task{Payload: payload})
	assert.True(t, called, "an unlocked title is imported as before")
}

// lockSink remembers the titles that were locked and deleted.
type lockSink struct {
	*fakeSink
	locked  map[int64]bool
	deleted []int64
}

func (l *lockSink) SetLocked(_ context.Context, id int64, v bool) error {
	l.locked[id] = v
	return nil
}

func (l *lockSink) DeleteTitle(_ context.Context, id int64) error {
	l.deleted = append(l.deleted, id)
	return nil
}

func reviewService(t *testing.T, catalog []model.Title, out Outcome) (*Service, *lockSink) {
	t.Helper()
	base := &fakeSink{catalog: catalog}
	ls := &lockSink{fakeSink: base, locked: map[int64]bool{}}
	s := taskService(t, base)
	s.p.sink = ls
	s.p.catalog.Refresh(context.Background())
	s.runImport = func(context.Context, Wanted, bool) (Outcome, bool) { return out, true }
	return s, ls
}

func TestAcceptingAReviewRemembersItAndLocksNothing(t *testing.T) {
	s, ls := reviewService(t, []model.Title{{ID: 7, Type: model.TypeFilm, Name: "Unsure"}},
		Outcome{Status: statusDone, TitleID: 7, Notes: []string{"chybí díly: 1x08"}})
	_, _, err := s.EnqueueImport(film("Unsure"))
	require.NoError(t, err)
	runTasks(t, s)
	require.Len(t, s.tasks.List(), 1)
	assert.Equal(t, 1, s.AcceptTasks([]string{"import:film:unsure"}))
	assert.Empty(t, s.tasks.List())
	assert.Empty(t, ls.locked, "accepting does not lock: the title keeps getting updates")
	assert.Empty(t, ls.deleted)
	assert.Equal(t, []string{"1x08"}, s.accepted.Of("film:unsure"), "what was reported is not reported again")
}

func TestDismissingATaskOnlyRemovesIt(t *testing.T) {
	s, ls := reviewService(t, []model.Title{{ID: 7, Type: model.TypeFilm, Name: "Unsure"}},
		Outcome{Status: statusDone, TitleID: 7, Created: true, Notes: []string{"chybí díly: 1x08"}})
	_, _, err := s.EnqueueImport(film("Unsure"))
	require.NoError(t, err)
	runTasks(t, s)
	require.True(t, s.DismissImport("film:unsure"))
	assert.Empty(t, ls.locked)
	assert.Empty(t, ls.deleted)
	assert.Empty(t, s.accepted.Of("film:unsure"))
}

func TestDiscardingAnImportDeletesTheTitleItMadeUnlessItIsLocked(t *testing.T) {
	catalog := []model.Title{{ID: 7, Type: model.TypeFilm, Name: "Made"}, {ID: 8, Type: model.TypeFilm, Name: "Had"}, {ID: 9, Type: model.TypeFilm, Name: "Kept"}}
	s, ls := reviewService(t, catalog, Outcome{})
	outs := map[string]Outcome{
		"Made": {Status: statusDone, TitleID: 7, Created: true, Notes: []string{"unsure"}},
		"Had":  {Status: statusDone, TitleID: 8, Notes: []string{"unsure"}}, // completed, not made by the import
		"Kept": {Status: statusDone, TitleID: 9, Created: true, Notes: []string{"unsure"}},
	}
	s.runImport = func(_ context.Context, w Wanted, _ bool) (Outcome, bool) { return outs[w.Name], true }
	for _, n := range []string{"Made", "Had", "Kept"} {
		_, _, err := s.EnqueueImport(film(n))
		require.NoError(t, err)
	}
	runTasks(t, s)
	require.Len(t, s.tasks.List(), 3)
	ls.catalog[2].Locked = true // the owner locked "Kept" after its import: the owner took it over
	res, err := s.DiscardTasks(context.Background(), []string{"import:film:made", "import:film:had", "import:film:kept"})
	require.NoError(t, err)
	assert.Equal(t, []int64{7}, ls.deleted, "only the title the import made goes")
	assert.Equal(t, []string{"Made"}, res.Deleted)
	assert.Equal(t, []string{"Kept"}, res.Kept, "a locked title stays")
	assert.Empty(t, ls.locked)
	assert.Empty(t, s.tasks.List())
}

func TestRetryOfAnImportThatMadeATitleStartsOverWithoutIt(t *testing.T) {
	s, ls := reviewService(t, []model.Title{{ID: 7, Type: model.TypeFilm, Name: "Wrong"}},
		Outcome{Status: statusDone, TitleID: 7, Created: true, Notes: []string{"unsure"}})
	_, _, err := s.EnqueueImport(film("Wrong"))
	require.NoError(t, err)
	runTasks(t, s)
	task, ok := s.tasks.Get("import:film:wrong")
	require.True(t, ok)
	assert.True(t, task.Created)
	assert.Equal(t, int64(7), task.TitleID)
	require.Equal(t, 1, s.RetryTasks([]string{"import:film:wrong"}))
	runTasks(t, s)
	assert.Equal(t, []int64{7}, ls.deleted, "the title of the first run is deleted before the import runs again")
}

func TestWantForUsesTheLengthInTheCatalogAsTheUpperBound(t *testing.T) {
	run := 95
	w := wantFor(model.Title{Type: model.TypeFilm, Name: "Akt", RuntimeMin: &run})
	assert.Equal(t, 95, w.RunMin)
}

func TestAudioNoteChecksOnlyTheChosenRecordingAndOnlyWhenTheTagsSayItIsNotCzech(t *testing.T) {
	assert.Equal(t, []string{"cs", "sk"}, parseAudioLangs("cze\nslo\nund\n\ncze\n"), "distinct codes, undefined ones left out")
	assert.Empty(t, parseAudioLangs("und\n\n"))
	assert.Equal(t, "en", langCode("ENG"))

	p, _ := newTestPipeline(t, &fakeSink{})
	czech := prehraj.Want{Name: "Zog", Kind: "film"}
	rec := prehraj.Result{URL: "https://prehraj.to/zog/aaaaaaaaaaaa"}
	for langs, want := range map[string]bool{"sk": true, "sk,en": true, "cs,sk": false, "cs": false, "": false} {
		var got []string
		if langs != "" {
			got = strings.Split(langs, ",")
		}
		p.langs = func(string) []string { return got }
		note := p.audioNote(czech, rec)
		assert.Equal(t, want, note != "", "tags %q", langs)
	}
	p.langs = func(string) []string { return []string{"en"} }
	assert.Empty(t, p.audioNote(prehraj.Want{Name: "X", Kind: "film", Lang: "en"}, rec), "an English title is not checked for Czech")
	p.langs = func(string) []string { return []string{"sk"} }
	assert.Contains(t, p.audioNote(czech, rec), "tagged sk")
}

func TestRegularLinkCheckIsDueOnlyWhenTheLastOneIsOld(t *testing.T) {
	s := taskService(t, &fakeSink{})
	now := time.Now()
	assert.True(t, s.linkCheckDue(now), "never checked: due")
	s.enqueueLinkCheck(context.Background())
	assert.False(t, s.linkCheckDue(now), "just checked: not due")
	assert.False(t, s.linkCheckDue(now.Add(23*time.Hour)))
	assert.True(t, s.linkCheckDue(now.Add(25*time.Hour)), "a day later: due again")
	s.linkEvery = -1
	assert.False(t, s.linkCheckDue(now.Add(1000*time.Hour)), "negative: never by itself")
	s.linkEvery = time.Hour
	assert.True(t, s.linkCheckDue(now.Add(2*time.Hour)), "the interval can be set")
}

func TestAttentionCountsTheTasksToCheckAndTheFailedOnes(t *testing.T) {
	s := taskService(t, &fakeSink{catalog: []model.Title{
		{ID: 1, Type: model.TypeFilm, Name: "Fine", URL: ptr("https://example.org/ok")},
		{ID: 2, Type: model.TypeFilm, Name: "Dead", URL: ptr("https://example.org/gone")},
	}})
	review, failed := s.Attention()
	assert.Zero(t, review+failed, "an empty queue has nothing to look at")

	s.attAt = time.Time{} // the count is kept for a moment: forget it
	_, err := s.EnqueueTasks(context.Background(), []string{TaskLinks}, nil)
	require.NoError(t, err)
	s.runImport = func(context.Context, Wanted, bool) (Outcome, bool) {
		return Outcome{Status: statusError, Detail: "boom"}, true // a failed import
	}
	_, _, err = s.EnqueueImport(film("Broken"))
	require.NoError(t, err)
	runTasks(t, s)

	s.attAt = time.Time{}
	review, failed = s.Attention()
	assert.Equal(t, 1, review, "the dead link is to check")
	assert.Equal(t, 1, failed, "the failed import")
	again1, again2 := s.Attention()
	assert.Equal(t, []int{1, 1}, []int{again1, again2}, "a second reading within a moment gives the kept numbers")
}

func TestOldTasksBecomeTheActionsThatReplacedThem(t *testing.T) {
	s := taskService(t, &fakeSink{catalog: []model.Title{{ID: 1, Type: model.TypeSeries, Name: "Pavouk Lukáš"}, {ID: 2, Type: model.TypeFilm, Name: "Film", URL: ptr("https://example.org/f")}}})
	s.tasks.Register(taskPrehraj, "old", 1, nil) // the list of an older version
	s.tasks.Register(TaskImages, "old", 1, nil)
	require.True(t, s.tasks.Enqueue(taskPrehraj, "1", "Pavouk Lukáš"))
	require.True(t, s.tasks.Enqueue(TaskImages, "2", "Film"))
	s.registerTasks(TaskWorkers{})
	s.convertOldTasks(context.Background())
	var kinds []string
	for _, v := range s.Tasks() {
		kinds = append(kinds, v.ID)
		if v.Kind == TaskImport {
			assert.True(t, v.Reimport, "find on prehraj.to is a reimport now")
			assert.Equal(t, int64(1), v.TitleID)
		}
	}
	assert.ElementsMatch(t, []string{"import:series:pavouk-lukas", "update:2"}, kinds)
}

func TestAcceptedNoteIsNotReportedAgain(t *testing.T) {
	ctx, n := withNotes(context.Background())
	n.skip = []string{"not found on TMDB"}
	noteReview(ctx, "not found on TMDB")
	assert.Empty(t, n.result().Review, "what the owner accepted is skipped")
	noteReview(ctx, "something new")
	assert.Equal(t, "something new", n.result().Review)
}
