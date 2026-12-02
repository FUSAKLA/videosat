package importer

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"videosat/internal/importer/prehraj"
	"videosat/internal/importer/titles"
	"videosat/internal/model"
	"videosat/internal/tasks"
)

func TestStoreSinkReplacePutsTheNewRecordingIntoAFilmAndKeepsWhatTheOwnerSet(t *testing.T) {
	e := newStoreEnv(t)
	ctx := context.Background()
	e.writeImages(t, 11, true, true)
	id, err := e.sink.Create(ctx, titles.Title{Type: "film", Name: "Akt", URL: "https://prehraj.to/wrong/aaaaaaaaaaaa", Tags: []string{"moje"},
		Description: "můj popis", Meta: &titles.Meta{PosterID: 11}}, e.images(t))
	require.NoError(t, err)
	before, _ := e.sink.Get(ctx, id)

	e.writeImages(t, 22, true, true)
	run := 95
	changed, notes, dropped, err := e.sink.Replace(ctx, id, titles.Title{Type: "film", URL: "https://prehraj.to/right/bbbbbbbbbbbb", RuntimeMin: &run,
		Description: "jiný popis", Meta: &titles.Meta{PosterID: 22}}, e.images(t))
	require.NoError(t, err)
	assert.Empty(t, notes)
	assert.Contains(t, changed, "link")
	assert.Contains(t, changed, "poster", "a small poster made from a snapshot is replaced")
	assert.Contains(t, changed, "preview")

	got, _ := e.sink.Get(ctx, id)
	assert.Equal(t, "https://prehraj.to/right/bbbbbbbbbbbb", *got.URL)
	assert.Equal(t, 95, *got.RuntimeMin, "the length of the new recording")
	assert.Equal(t, "můj popis", *got.Description, "what the title has stays")
	assert.Equal(t, []string{"moje"}, got.Tags)
	assert.NotEqual(t, *before.PosterFile, *got.PosterFile)
	assert.NotEqual(t, *before.PreviewFile, *got.PreviewFile)
	assert.ElementsMatch(t, []string{*before.PosterFile, *before.PreviewFile}, dropped, "the old images are given back, kept for an undo")
	e.sink.DropMedia(ctx, dropped...)
	media, _ := e.store.ListMedia(ctx)
	assert.Len(t, media, 2, "the old images go when the reimport cannot be undone any more")
}

func TestStoreSinkReplaceMatchesEpisodesByNumberAndKeepsTheOnesNotFound(t *testing.T) {
	e := newStoreEnv(t)
	ctx := context.Background()
	name := "Krtek a auto"
	id, err := e.store.CreateTitle(ctx, model.TitleInput{Type: "series", Name: "Krtek", Seasons: []model.SeasonInput{{Number: iptr(1), Episodes: []model.EpisodeInput{
		{Number: iptr(1), Name: ptr("Díl 1"), URL: "https://prehraj.to/old/1"},
		{Number: iptr(2), Name: &name, URL: "https://prehraj.to/old/2"},
		{Number: iptr(3), Name: ptr("Díl 3"), URL: "https://prehraj.to/old/3"},
	}}}})
	require.NoError(t, err)
	found := titles.Title{Type: "series", Seasons: []titles.Season{
		{Number: 1, Episodes: []titles.Episode{{Number: 1, Name: "Krtek a kalhotky", URL: "https://prehraj.to/new/1"}, {Number: 2, Name: "Díl 2", URL: "https://prehraj.to/new/2"}}},
		{Number: 2, Episodes: []titles.Episode{{Number: 1, Name: "Krtek v zimě", URL: "https://prehraj.to/new/21"}}},
	}, Meta: &titles.Meta{FilmIDs: []int{1, 2, 3}}}
	changed, notes, _, err := e.sink.Replace(ctx, id, found, e.images(t))
	require.NoError(t, err)
	assert.Contains(t, changed, "2 episodes")
	assert.Contains(t, changed, "1 new episodes", "a season the title did not have is added")
	require.Len(t, notes, 1)
	assert.Contains(t, notes[0], "kept as they were: 1x03")

	got, _ := e.sink.Get(ctx, id)
	require.Len(t, got.Seasons, 2)
	eps := got.Seasons[0].Episodes
	assert.Equal(t, "https://prehraj.to/new/1", eps[0].URL)
	assert.Equal(t, "Krtek a kalhotky", *eps[0].Name, "a made-up name gets the real one")
	assert.Equal(t, "Krtek a auto", *eps[1].Name, "a real name stays")
	assert.Equal(t, "https://prehraj.to/old/3", eps[2].URL, "an episode the search did not find stays")
	spec, err := e.sink.ImportSpec(ctx, id)
	require.NoError(t, err)
	assert.Empty(t, spec)
}

func TestReimportUsesTheKeptDescriptionAndAPickRunsAsAReimport(t *testing.T) {
	e := newStoreEnv(t)
	ctx := context.Background()
	url := "https://prehraj.to/wrong/aaaaaaaaaaaa"
	id, err := e.store.CreateTitle(ctx, model.TitleInput{Type: "film", Name: "Akt", URL: &url})
	require.NoError(t, err)
	w := Wanted{Want: prehraj.Want{Name: "Akt", Kind: "film", Year: 1990, Aka: []string{"The Act"}, Accepted: []string{"1x01"}}}
	require.NoError(t, e.sink.SetImportSpec(ctx, id, w.spec()))

	s := taskService(t, &fakeSink{})
	s.p.sink = e.sink
	var got []Wanted
	s.runImport = func(_ context.Context, w Wanted, _ bool) (Outcome, bool) {
		got = append(got, w)
		return Outcome{Status: statusDone, TitleID: id, Notes: []string{"the recording was matched by an approximate name"},
			Candidates: []prehraj.Candidate{{URL: url, Why: "chosen", Chosen: true}, {URL: "https://prehraj.to/right/bbbbbbbbbbbb", Why: "alternative"}}}, true
	}
	n, err := s.EnqueueTasks(ctx, []string{TaskReimport}, []int64{id})
	require.NoError(t, err)
	require.Equal(t, 1, n)
	runTasks(t, s)
	require.Len(t, got, 1)
	assert.True(t, got[0].Replace)
	assert.Equal(t, id, got[0].TitleID)
	assert.Equal(t, 1990, got[0].Year, "the kept description is searched again")
	assert.Equal(t, []string{"The Act"}, got[0].Aka)

	views := s.Tasks()
	require.Len(t, views, 1)
	v := views[0]
	assert.True(t, v.Reimport)
	assert.Equal(t, "review", v.Status)
	require.Len(t, v.Candidates, 2, "the recordings to choose from are shown in the review")

	// the owner refuses the chosen one: it is never taken again, and the import runs again as a reimport
	require.NoError(t, s.PickRecording(v.ID, url, "", true))
	runTasks(t, s)
	require.Len(t, got, 2)
	assert.Equal(t, []string{url}, got[1].Reject)
	assert.True(t, got[1].Replace)

	// and picks another one
	require.NoError(t, s.PickRecording(v.ID, "https://prehraj.to/right/bbbbbbbbbbbb", "", false))
	runTasks(t, s)
	assert.Equal(t, "https://prehraj.to/right/bbbbbbbbbbbb", got[2].Recording)
}

func TestPickForASeriesNeedsAnEpisodeCode(t *testing.T) {
	s := taskService(t, &fakeSink{})
	s.runImport = func(context.Context, Wanted, bool) (Outcome, bool) {
		return Outcome{Status: statusNotFound, Detail: "no episode found", Candidates: []prehraj.Candidate{{URL: "https://prehraj.to/komplet/1", Why: "other_length"}}}, true
	}
	w := Wanted{Want: prehraj.Want{Name: "Krtek", Kind: "series"}}
	_, _, err := s.EnqueueImport(w)
	require.NoError(t, err)
	runTasks(t, s)
	tid := tasks.ID(TaskImport, w.Key())
	assert.ErrorIs(t, s.PickRecording(tid, "https://prehraj.to/komplet/1", "první", false), ErrBadEpisode)
	require.NoError(t, s.PickRecording(tid, "https://prehraj.to/komplet/1", "S01E01", false))
	tk, _ := s.tasks.Get(tid)
	var got Wanted
	require.NoError(t, json.Unmarshal(tk.Payload, &got))
	assert.Equal(t, map[string]string{"1x01": "https://prehraj.to/komplet/1"}, got.Picks)
	assert.False(t, got.Replace, "nothing was in the catalog: an ordinary import")
}

func TestTheResolutionIsStoredByAnImportAndNotedForWhatWasStoredBefore(t *testing.T) {
	e := newStoreEnv(t)
	ctx := context.Background()
	h720, h480 := 720, 480
	id, err := e.sink.Create(ctx, titles.Title{Type: "series", Name: "Pingu", Seasons: []titles.Season{{Number: 1, Episodes: []titles.Episode{
		{Number: 1, Name: "Díl 1", URL: "https://prehraj.to/p-1/aaaaaaaaaaaa", Resolution: &h720},
		{Number: 2, Name: "Díl 2", URL: "https://prehraj.to/p-2/bbbbbbbbbbbb"}}}}}, e.images(t))
	require.NoError(t, err)
	film, err := e.sink.Create(ctx, titles.Title{Type: "film", Name: "Akt", URL: "https://prehraj.to/akt/cccccccccccc", Resolution: &h480}, e.images(t))
	require.NoError(t, err)
	got, _ := e.sink.Get(ctx, id)
	require.NotNil(t, got.Seasons[0].Episodes[0].Resolution)
	assert.Equal(t, 720, *got.Seasons[0].Episodes[0].Resolution)
	assert.Nil(t, got.Seasons[0].Episodes[1].Resolution, "what was not read stays unknown")
	f, _ := e.sink.Get(ctx, film)
	require.NotNil(t, f.Resolution)
	assert.Equal(t, 480, *f.Resolution)

	// a title stored before the resolution was known: the update reads the pages
	s := taskService(t, &fakeSink{})
	s.p.sink = e.sink
	s.p.ph.PageDelay = 0
	s.p.ph.HTTP = &http.Client{Transport: pageTransport{`label: '1080p'`}}
	s.fillResolutionsOf(ctx, []model.Title{got})
	again, _ := e.sink.Get(ctx, id)
	require.NotNil(t, again.Seasons[0].Episodes[1].Resolution)
	assert.Equal(t, 1080, *again.Seasons[0].Episodes[1].Resolution, "an episode without it gets it from its page")
	assert.Equal(t, 720, *again.Seasons[0].Episodes[0].Resolution, "one that has it is not read again")
}

type pageTransport struct{ body string }

func (p pageTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(p.body)), Header: http.Header{}, Request: r}, nil
}
